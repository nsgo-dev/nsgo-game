package gamecli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"go/build"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/credits"
)

// assetsCommand builds every asset target game.yaml's assets section declares, reading game.yaml through package project, rebuilding only those whose inputs or settings changed. When game.yaml declares dataTables targets, it delegates to the project's own editor command so registered Go row types filter each table by side.
var assetsCommand = &command{
	name:    "assets",
	summary: "Pack atlases, encode textures, convert audio, bake fonts, pack models, filter data tables and generate the manifest from game.yaml, rebuilding only what changed",
	define:  defineAssets,
	complete: map[string]completion{
		"platform": oneOf(project.Platforms...),
	},
}

func defineAssets(a *app, fs *flag.FlagSet) func() error {
	inPath := inFlag(fs, project.FileName, "project file whose assets section declares the targets")
	presetName := fs.String("preset", "", "apply the named export `preset`'s platform and include/exclude asset filters from game.yaml")
	platform := fs.String("platform", "", "apply per-platform image.targets overrides for `platform` (defaults to -preset's platform when -preset is set)")
	jobs := fs.Int("jobs", 0, "how many independent asset targets build at once (0 uses runtime.GOMAXPROCS)")
	force := fs.Bool("force", false, "rebuild every target, even those the cache says are up to date")
	check := fs.Bool("check", false, "list the targets that are out of date without building them, and fail if there are any")
	resources := fs.Bool("resources", false, "write asset outputs into resources/ and emit \"asset:\" URIs in the manifest instead of //go:embed")

	return func() error {
		if fs.NArg() > 0 && fs.Arg(0) == "pipelines" {
			if *force || *check || *resources || *presetName != "" || *platform != "" || *jobs != 0 || *inPath != project.FileName {
				return usagef("cannot combine assets flags with pipelines; pass flags after `game assets pipelines`")
			}
			return runAssetsPipelines(a, fs.Args()[1:])
		}
		if *inPath == "" {
			return usagef("-in is required")
		}
		if fs.NArg() > 0 {
			return usagef("unexpected arguments %q", fs.Args())
		}
		if *force && *check {
			return usagef("-force and -check are mutually exclusive")
		}
		if *jobs < 0 {
			return usagef("-jobs %d must not be negative", *jobs)
		}
		if *platform != "" && !slices.Contains(project.Platforms, *platform) {
			return usagef("-platform %q must be one of %s", *platform, strings.Join(project.Platforms, ", "))
		}
		data, err := os.ReadFile(*inPath)
		if err != nil {
			return err
		}
		f, err := project.Parse(data)
		if err != nil {
			return loaderr.WithFile(err, *inPath)
		}
		if f.Assets == nil {
			return fmt.Errorf("%s has no assets section", *inPath)
		}
		if len(f.Assets.DataTables) > 0 {
			if *presetName != "" || *platform != "" {
				return errors.New("assets: -preset and -platform cannot be combined with dataTables targets (delegated to the project editor)")
			}
			if *jobs > 0 {
				fmt.Fprintln(a.stderr, "assets: note: -jobs is ignored when delegating dataTables targets to the project editor")
			}
			root := filepath.Dir(*inPath)
			run, ok, err := projectEditor(root)
			if err != nil {
				return err
			}
			if ok {
				if err := runOwnEditorAssets(a, root, run, *inPath, *force, *check, *resources); err != nil {
					return err
				}
				if !*check {
					changed, err := writeAssetsResourcesCredits(root, f)
					if err != nil {
						return err
					}
					if changed && manifestScansResources(f.Assets, *resources) {
						return runOwnEditorAssets(a, root, run, *inPath, false, false, *resources)
					}
				}
				return nil
			}
			if p, err := build.ImportDir(filepath.Join(root, "cmd", "editor"), 0); err == nil && p.Name == "main" {
				return fmt.Errorf("assets: %s does not use package editorcmd, so it cannot build dataTables targets", filepath.Join(root, "cmd", "editor"))
			}
			return errors.New("assets: dataTables targets require a project editor command with registered row types; run `game generate editor` and register row types in editorcmd.Options.DataTables")
		}
		effectiveJobs := *jobs
		if effectiveJobs == 0 {
			effectiveJobs = runtime.GOMAXPROCS(0)
		}
		b := &assetbuild.Builder{
			Root:     filepath.Dir(*inPath),
			Audio:    a.audio,
			Version:  assetsToolVersion(),
			Force:    *force,
			Check:    *check,
			Platform: *platform,
			Jobs:     effectiveJobs,
		}
		if *presetName != "" {
			p, ok := f.PresetByName(*presetName)
			if !ok {
				return fmt.Errorf("unknown export preset %q in %s", *presetName, *inPath)
			}
			b.Include = p.Include
			b.Exclude = p.Exclude
			if b.Platform == "" {
				b.Platform = p.Platform
			}
		}
		if *resources {
			b.ResourcesDir = "resources"
		}
		r, err := b.Build(context.Background(), f.Assets)
		if r != nil {
			for _, t := range r.Targets {
				if t.Status != assetbuild.UpToDate {
					fmt.Fprintf(a.stdout, "%s %s\n", t.Status, t.ID)
					if t.Loop != nil {
						fmt.Fprintf(a.stdout, "  loop %v to %v goes into the manifest\n", t.Loop.Start, t.Loop.End)
					}
				}
				for _, w := range t.Warnings {
					fmt.Fprintf(a.stderr, "warning: %s: %s\n", t.ID, w)
				}
			}
			for _, ps := range r.PluginSources {
				fmt.Fprintf(a.stdout, "plugin %s %s\n", ps.Importer, ps.Path)
			}
		}
		if err != nil {
			return err
		}
		if *check {
			if n := r.Count(assetbuild.Stale); n > 0 {
				return fmt.Errorf("%d of %d targets are out of date; rerun game assets", n, len(r.Targets))
			}
			fmt.Fprintf(a.stdout, "%d up to date\n", len(r.Targets))
			return nil
		}
		changed, err := writeAssetsResourcesCredits(b.Root, f)
		if err != nil {
			return err
		}
		if changed && manifestScansResources(f.Assets, *resources) {
			b.Force = false
			if _, err := b.Build(context.Background(), f.Assets); err != nil {
				return err
			}
		}
		fmt.Fprintf(a.stdout, "%d built, %d up to date\n", r.Count(assetbuild.Built), r.Count(assetbuild.UpToDate))
		return nil
	}
}

func manifestScansResources(a *project.Assets, resources bool) bool {
	if a == nil || a.Manifest == nil {
		return false
	}
	return resources || path.Clean(a.Manifest.In) == "resources"
}

// writeAssetsResourcesCredits updates resources/credits.yaml from the project's credited assets unless export.credits is set to "beside".
// During development builds, assets without credit sidecars are skipped rather than failing game assets (game release and game credits enforce complete credits).
// It reports whether resources/credits.yaml was created or modified on disk.
func writeAssetsResourcesCredits(root string, f *project.File) (bool, error) {
	if f == nil || f.Assets == nil {
		return false, nil
	}
	if f.Export != nil && f.Export.Credits == project.ExportCreditsBeside {
		return false, nil
	}
	entries, err := credits.Collect(root, f.Assets)
	if err != nil {
		var missing *credits.MissingError
		if !errors.As(err, &missing) {
			return false, err
		}
		if len(entries) == 0 && len(f.Packs) == 0 {
			return false, nil
		}
	}
	entries, err = appendPackCredits(root, f.Packs, entries)
	if err != nil {
		return false, err
	}
	if len(entries) == 0 {
		return false, nil
	}
	target := filepath.Join(root, "resources", credits.ResourcesFileName)
	before, beforeErr := os.ReadFile(target)
	name, err := credits.WriteResourcesYAML(root, f.Name, f.AppVersion, entries)
	if err != nil {
		return false, err
	}
	after, afterErr := os.ReadFile(name)
	if afterErr != nil {
		return false, afterErr
	}
	return beforeErr != nil || !bytes.Equal(before, after), nil
}

// runOwnEditorAssets runs the project in root's own editor command with -assets on inPath so registered data table row types build dataTables targets alongside the other asset targets.
func runOwnEditorAssets(a *app, root string, run []string, inPath string, force, check, resources bool) error {
	absIn, err := filepath.Abs(inPath)
	if err != nil {
		return err
	}
	cmd := append(slices.Clone(run), "-assets", absIn)
	if force {
		cmd = append(cmd, "-force")
	}
	if check {
		cmd = append(cmd, "-assets-check")
	}
	if resources {
		cmd = append(cmd, "-resources")
	}
	if err := a.goRun(root, cmd, a.stdout, a.stderr); err != nil {
		return fmt.Errorf("the project's editor (go %s in %s): %w", strings.Join(run, " "), root, err)
	}
	return nil
}

// assetsToolVersion returns the version of the game layer this command was built from, so upgrading it rebuilds every asset target; it is "(devel)" in a build of the module itself and names the replacement when the module is replaced, unlike toolVersion, which gives the version a new project can require.
func assetsToolVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	if bi.Main.Path == gameModule {
		return bi.Main.Version
	}
	for _, d := range bi.Deps {
		if d.Path == gameModule {
			if d.Replace != nil {
				return d.Replace.Path + "@" + d.Replace.Version
			}
			return d.Version
		}
	}
	return ""
}
