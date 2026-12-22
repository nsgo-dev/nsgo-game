package gamecli

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

var exportVerbs = []string{"glb"}

// exportCommand exports a built 3D scene (and optional sampled timeline cutscene) to a binary glTF 2.0 (.glb) asset through scenemodel.ExportGLB.
var exportCommand = &command{
	name:        "export",
	args:        "<glb> <scene.yaml>",
	summary:     "Export a built 3D scene and optional timeline cutscene to a .glb file",
	define:      defineExport,
	prepareArgs: hoistFlags(map[string]bool{"in": true, "o": true, "out": true, "cutscene": true, "fps": true}),
	complete: map[string]completion{
		"":         oneOf(exportVerbs...),
		"o":        filePaths,
		"cutscene": filePaths,
	},
}

func defineExport(a *app, fsFlags *flag.FlagSet) func() error {
	inArg := inFlag(fsFlags, "", "project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod)")
	outArg := outFlag(fsFlags, "", "output .glb `file` (alias for -o)")
	oArg := fsFlags.String("o", "", "output .glb `file` (required)")
	cutsceneArg := fsFlags.String("cutscene", "", "optional timeline cutscene YAML `file` to sample into glTF animation channels")
	fpsArg := fsFlags.Int("fps", 30, "cutscene sampling rate in frames per second (1..240)")

	return func() error {
		if fsFlags.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(exportVerbs, ", "))
		}
		verb, args := fsFlags.Arg(0), fsFlags.Args()[1:]
		if !slices.Contains(exportVerbs, verb) {
			return usagef("unknown verb %q; use %s", verb, strings.Join(exportVerbs, ", "))
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				return usagef("unknown flag %s", arg)
			}
		}

		if *fpsArg < cutscene.MinGLTFExportFPS || *fpsArg > cutscene.MaxGLTFExportFPS {
			return usagef("-fps must be between %d and %d, got %d", cutscene.MinGLTFExportFPS, cutscene.MaxGLTFExportFPS, *fpsArg)
		}

		outPath := strings.TrimSpace(*oArg)
		outAlias := strings.TrimSpace(*outArg)
		if outPath != "" && outAlias != "" && outPath != outAlias {
			return usagef("conflicting -o %q and -out %q", outPath, outAlias)
		}
		if outPath == "" {
			outPath = outAlias
		}
		if outPath == "" {
			return usagef("export glb requires -o <out.glb>")
		}

		switch verb {
		case "glb":
			if len(args) != 1 {
				return usagef("export glb requires <scene.yaml>, got %d arguments", len(args))
			}
			return runExportGLB(a, *inArg, outPath, args[0], strings.TrimSpace(*cutsceneArg), *fpsArg)
		default:
			return usagef("unknown verb %q; use %s", verb, strings.Join(exportVerbs, ", "))
		}
	}
}

func runExportGLB(a *app, inDir, outArg, scenePath, cutscenePath string, fps int) error {
	if !strings.HasSuffix(strings.ToLower(outArg), ".glb") {
		return usagef("output path %q must end with .glb", outArg)
	}

	dir, err := projectDir(inDir)
	if err != nil {
		return err
	}
	relScene, err := exportProjectPath(dir, inDir, scenePath)
	if err != nil {
		return err
	}
	if !fs.ValidPath(relScene) {
		return fmt.Errorf("invalid scene path %q", scenePath)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	sceneData, err := root.ReadFile(relScene)
	if err != nil {
		return err
	}
	doc, err := sceneformat.ParseWith(sceneData, sceneformat.ParseOptions{File: relScene})
	if err != nil {
		return err
	}
	fsys := root.FS()
	resolved := doc
	if doc.RefersToScenes() {
		resolved, err = sceneformat.Resolve(doc, sceneformat.FSScenes{FS: fsys})
		if err != nil {
			return fmt.Errorf("%s: %w", relScene, err)
		}
	}

	sceneRoot := scene3d.NewNode("")
	built, err := scenemodel.BuildWith(resolved, sceneRoot, scenemodel.NewAssets(fsys), scenemodel.BuildOptions{MaterialVariants: true})
	if err != nil {
		return fmt.Errorf("%s: %w", relScene, err)
	}

	var report scenemodel.ExportReport
	exportOpts := scenemodel.ExportOptions{Cameras: true, Report: &report}
	if cutscenePath != "" {
		relCutscene, err := exportProjectPath(dir, inDir, cutscenePath)
		if err != nil {
			return err
		}
		if !fs.ValidPath(relCutscene) {
			return fmt.Errorf("invalid cutscene path %q", cutscenePath)
		}
		csData, err := root.ReadFile(relCutscene)
		if err != nil {
			return err
		}
		cs, err := cutscene.Parse(csData)
		if err != nil {
			return fmt.Errorf("%s: %w", relCutscene, err)
		}
		if cs.Kind != cutscene.KindTimeline {
			return fmt.Errorf("%s: kind is %q; export glb requires a timeline cutscene", relCutscene, cs.Kind)
		}
		csScene := strings.TrimSpace(cs.Scene)
		if csScene == "" {
			return fmt.Errorf("%s: cutscene has no scene: field; expected %q", relCutscene, relScene)
		}
		cleanCSScene := path.Clean(strings.ReplaceAll(csScene, "\\", "/"))
		cleanRelScene := path.Clean(relScene)
		if cleanCSScene != cleanRelScene {
			return fmt.Errorf("%s: cutscene scene %q does not match %q", relCutscene, csScene, relScene)
		}

		player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built: built,
				Doc:   resolved,
			},
			FS:           fsys,
			CutscenePath: relCutscene,
		})
		if err != nil {
			return fmt.Errorf("%s: %w", relCutscene, err)
		}

		anim, err := cutscene.SampleGLTFAnimation(player, built, fps)
		if err != nil {
			return fmt.Errorf("%s: %w", relCutscene, err)
		}
		exportOpts.Animations = []scenemodel.GLBAnimation{anim}
	}

	var buf bytes.Buffer
	if err := scenemodel.ExportGLB(built, &buf, exportOpts); err != nil {
		return fmt.Errorf("%s: %w", relScene, err)
	}
	glbBytes := buf.Bytes()

	out := outArg
	if !filepath.IsAbs(out) {
		out = filepath.Join(dir, out)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, glbBytes, 0o644); err != nil {
		return err
	}

	// A partial export is still a valid asset, so skipped items are warnings and the command succeeds.
	for _, sk := range report.Skipped {
		fmt.Fprintf(a.stderr, "export glb: skipped %s %s", sk.Kind, sk.Target)
		if sk.Detail != "" {
			fmt.Fprintf(a.stderr, ": %s", sk.Detail)
		}
		fmt.Fprintln(a.stderr)
	}
	fmt.Fprintf(a.stdout, "%s: %d bytes\n", out, len(glbBytes))
	return nil
}

// exportProjectPath resolves arg inside project directory dir. When -in is set and arg is
// relative to the project directory rather than the working directory, it falls back to
// resolving arg against dir while still refusing paths that escape dir.
func exportProjectPath(dir, inDir, arg string) (string, error) {
	rel, err := projectPath(dir, arg)
	if err == nil {
		return rel, nil
	}
	if strings.TrimSpace(inDir) != "" && !filepath.IsAbs(arg) {
		if joinedRel, jErr := projectPath(dir, filepath.Join(dir, arg)); jErr == nil {
			return joinedRel, nil
		}
	}
	return "", err
}
