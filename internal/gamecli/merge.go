package gamecli

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/scenemerge"
	"github.com/nsgo-dev/nsgo-game/internal/yamlmerge"
	_ "github.com/nsgo-dev/nsgo-game/internal/yamlmerge/allformats"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

const (
	// sceneMergeDriverName is the gitattributes merge driver identifier for NSGo scene files.
	sceneMergeDriverName = scenemerge.DriverName
	// sceneMergeDriverTitle is the human-readable description written to git config.
	sceneMergeDriverTitle = scenemerge.DriverTitle
	// sceneMergeDriverCmd is the command Git invokes with ancestor (%O), current (%A), other (%B) and path (%P).
	sceneMergeDriverCmd = scenemerge.DriverCommand
)

// binaryMediaPatterns are the binary media extensions marked binary in .gitattributes.
var binaryMediaPatterns = scenemerge.BinaryMediaPatterns

// defaultGitAttributesContent returns the canonical .gitattributes written by templates and game merge -setup.
func defaultGitAttributesContent() string {
	return scenemerge.GitAttributesContent
}

// mergeCommand runs the NSGo Git merge drivers (scene, index, and keyed YAML) or registers and checks them in a project's Git config and .gitattributes.
var mergeCommand = &command{
	name:    "merge",
	args:    "<base> <ours> <theirs> [path] | -setup [dir] | -check [dir]",
	summary: "Merge scene, project index, and keyed YAML files structurally for Git, or set up and check the Git merge drivers in a project",
	define:  defineMerge,
	complete: map[string]completion{
		"driver":       oneOf("auto", "scene", "index", "yaml"),
		"conflict-out": filePaths,
		"":             filePaths,
	},
}

// runGit runs git with args in dir and returns its trimmed combined output. A test may replace it.
var runGit = func(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func defineMerge(a *app, fs *flag.FlagSet) func() error {
	driver := fs.String("driver", "auto", "merge driver mode: auto (pick from [path]), scene (nsgo-scene), index (nsgo-index), or yaml (nsgo-yaml)")
	out := outFlag(fs, "", "file to write the merged YAML or conflict report to (default: overwrite <ours> in place, as Git expects)")
	conflictOut := fs.String("conflict-out", "", "file to write the YAML conflict report to instead of overwriting the output file on conflict")
	setup := fs.Bool("setup", false, "register the nsgo-scene, nsgo-index, and nsgo-yaml merge drivers plus the nsgo-scene diff driver in local Git config and ensure .gitattributes has LF, binary media, merge, and diff rules")
	check := fs.Bool("check", false, "verify that every NSGo merge driver and diff driver named in .gitattributes is configured in Git")

	return func() error {
		if *setup && *check {
			return usagef("-setup and -check cannot be combined")
		}
		switch *driver {
		case "auto", "scene", "index", "yaml":
		default:
			return usagef("invalid -driver %q; want auto, scene, index, or yaml", *driver)
		}
		if *setup {
			if *out != "" || *conflictOut != "" || *driver != "auto" {
				return usagef("-setup cannot be combined with -driver, -out, or -conflict-out")
			}
			if fs.NArg() > 1 {
				return usagef("-setup takes at most one directory")
			}
			dir := "."
			if fs.NArg() == 1 {
				dir = fs.Arg(0)
			}
			return setupSceneMergeDriver(dir, a.stdout)
		}
		if *check {
			if *out != "" || *conflictOut != "" || *driver != "auto" {
				return usagef("-check cannot be combined with -driver, -out, or -conflict-out")
			}
			if fs.NArg() > 1 {
				return usagef("-check takes at most one directory")
			}
			dir := "."
			if fs.NArg() == 1 {
				dir = fs.Arg(0)
			}
			return checkSceneMergeDriver(dir, a.stdout)
		}

		if fs.NArg() < 3 || fs.NArg() > 4 {
			return usagef("expected <base> <ours> <theirs> [path]")
		}
		basePath, oursPath, theirsPath := fs.Arg(0), fs.Arg(1), fs.Arg(2)
		targetPath := ""
		if fs.NArg() == 4 {
			targetPath = filepath.ToSlash(fs.Arg(3))
		}

		baseData, err := os.ReadFile(basePath)
		if err != nil {
			return fmt.Errorf("read base %s: %w", basePath, err)
		}
		oursData, err := os.ReadFile(oursPath)
		if err != nil {
			return fmt.Errorf("read ours %s: %w", oursPath, err)
		}
		theirsData, err := os.ReadFile(theirsPath)
		if err != nil {
			return fmt.Errorf("read theirs %s: %w", theirsPath, err)
		}

		dest := oursPath
		if *out != "" {
			dest = *out
		}
		conflictDest := dest
		if *conflictOut != "" {
			conflictDest = *conflictOut
		}

		mode := resolveMergeDriverMode(*driver, targetPath)
		switch mode {
		case "index":
			return runIndexMerge(baseData, oursData, theirsData, targetPath, dest)
		case "yaml":
			return runKeyedYAMLMerge(baseData, oursData, theirsData, targetPath, oursPath, dest, conflictDest, a.stderr)
		default:
			return runSceneMerge(basePath, oursPath, theirsPath, baseData, oursData, theirsData, targetPath, dest, conflictDest, a.stderr)
		}
	}
}

func resolveMergeDriverMode(flagDriver, targetPath string) string {
	if flagDriver != "auto" {
		return flagDriver
	}
	if targetPath == "" {
		return "scene"
	}
	clean := path.Clean(strings.ReplaceAll(targetPath, `\`, "/"))
	if path.Base(clean) == refs.IndexFileName {
		return "index"
	}
	lower := strings.ToLower(clean)
	if strings.HasSuffix(lower, ".scene.yaml") || strings.HasSuffix(lower, ".scene.yml") {
		return "scene"
	}
	if yamlmerge.IsRegisteredPath(clean) {
		return "yaml"
	}
	return "scene"
}

func runSceneMerge(basePath, oursPath, theirsPath string, baseData, oursData, theirsData []byte, scenePath, dest, conflictDest string, stderr io.Writer) error {
	var baseDoc *sceneformat.SceneDoc
	var err error
	if len(bytes.TrimSpace(baseData)) > 0 {
		baseDoc, err = sceneformat.ParseWith(baseData, sceneformat.ParseOptions{File: basePath})
		if err != nil {
			return fmt.Errorf("parse base %s: %w", basePath, err)
		}
	}
	oursDoc, err := sceneformat.ParseWith(oursData, sceneformat.ParseOptions{File: oursPath})
	if err != nil {
		return fmt.Errorf("parse ours %s: %w", oursPath, err)
	}
	theirsDoc, err := sceneformat.ParseWith(theirsData, sceneformat.ParseOptions{File: theirsPath})
	if err != nil {
		return fmt.Errorf("parse theirs %s: %w", theirsPath, err)
	}

	res, err := sceneformat.Merge(baseDoc, oursDoc, theirsDoc)
	if err != nil {
		return err
	}

	if !res.HasConflicts() {
		encoded, err := sceneformat.Encode(res.Doc)
		if err != nil {
			return fmt.Errorf("encode merged scene: %w", err)
		}
		return writeMergeOutput(dest, encoded)
	}

	cdoc := res.ConflictDoc(scenePath)
	encoded, err := sceneformat.EncodeConflict(cdoc)
	if err != nil {
		return fmt.Errorf("encode conflict report: %w", err)
	}
	if err := writeMergeOutput(conflictDest, encoded); err != nil {
		return err
	}
	label := scenePath
	if label == "" {
		label = oursPath
	}
	for _, c := range res.Conflicts {
		fmt.Fprintf(stderr, "game merge: conflict in %s: %s\n", label, c.Summary())
	}
	return fmt.Errorf("%s: %d merge conflict(s); conflict details written to %s", label, len(res.Conflicts), conflictDest)
}

func runIndexMerge(baseData, oursData, theirsData []byte, targetPath, dest string) error {
	var tree fs.FS
	var root *os.Root
	treeDir := "."
	if targetPath != "" {
		clean := path.Clean(strings.ReplaceAll(targetPath, `\`, "/"))
		if fs.ValidPath(clean) {
			treeDir = path.Dir(clean)
		} else {
			treeDir = ""
		}
	}
	if treeDir != "" {
		if r, err := os.OpenRoot(filepath.FromSlash(treeDir)); err == nil {
			root = r
			defer root.Close()
			tree = root.FS()
		}
	}
	merged := refs.ResolveIndexMerge(baseData, oursData, theirsData, tree)
	encoded, err := refs.EncodeIndex(merged)
	if err != nil {
		// Fall back to a minimal valid index so nsgo-index never fails a Git merge.
		encoded, err = refs.EncodeIndex(&refs.Index{Version: refs.IndexVersion})
		if err != nil {
			return err
		}
	}
	return writeMergeOutput(dest, encoded)
}

func runKeyedYAMLMerge(baseData, oursData, theirsData []byte, targetPath, oursPath, dest, conflictDest string, stderr io.Writer) error {
	res, err := yamlmerge.Merge(baseData, oursData, theirsData, targetPath)
	if err != nil {
		return err
	}
	if !res.HasConflicts() {
		return writeMergeOutput(dest, res.Encoded)
	}
	cdoc := yamlMergeConflictDoc(res, targetPath)
	encoded, err := sceneformat.EncodeConflict(cdoc)
	if err != nil {
		return fmt.Errorf("encode conflict report: %w", err)
	}
	if err := writeMergeOutput(conflictDest, encoded); err != nil {
		return err
	}
	label := targetPath
	if label == "" {
		label = oursPath
	}
	for _, c := range cdoc.Conflicts {
		fmt.Fprintf(stderr, "game merge: conflict in %s: %s\n", label, c.Summary())
	}
	return fmt.Errorf("%s: %d merge conflict(s); conflict details written to %s", label, len(cdoc.Conflicts), conflictDest)
}

func yamlMergeConflictDoc(res *yamlmerge.Result, relPath string) *sceneformat.ConflictDoc {
	merged := make([]sceneformat.MergedItem, 0, len(res.Merged))
	for _, m := range res.Merged {
		merged = append(merged, sceneformat.MergedItem{
			Scope:  m.Scope,
			Target: m.Target,
			Side:   m.Side,
			Action: m.Action,
		})
	}
	conflicts := make([]sceneformat.MergeConflict, 0, len(res.Conflicts))
	for _, c := range res.Conflicts {
		conflicts = append(conflicts, sceneformat.MergeConflict{
			Kind:    sceneformat.ConflictKind(c.Kind),
			Scope:   c.Scope,
			Target:  c.Target,
			Field:   c.Field,
			Message: c.Message,
			Base:    c.Base,
			Ours:    c.Ours,
			Theirs:  c.Theirs,
		})
	}
	return &sceneformat.ConflictDoc{
		Version:   sceneformat.ConflictVersion,
		Path:      relPath,
		Merged:    merged,
		Conflicts: conflicts,
	}
}

func writeMergeOutput(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, mode)
}

// checkSceneMergeDriver verifies that every NSGo merge driver named in .gitattributes
// (nsgo-scene, nsgo-index, nsgo-yaml) is configured in Git.
func checkSceneMergeDriver(dir string, stdout io.Writer) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	status, err := scenemerge.Check(dir, runGit)
	if err != nil {
		return err
	}
	if !status.InRepo {
		return fmt.Errorf("%s is not inside a Git repository; run git init and go tool game merge -setup", dir)
	}
	if status.NeedsSetup() {
		fixCmd := "go tool game merge -setup"
		if dir != "." && dir != "" {
			fixCmd += " " + shellWord(dir, runtime.GOOS)
		}
		source := ".gitattributes"
		if status.AttributesPath != "" {
			source = status.AttributesPath
		}
		missing := status.MissingDrivers
		if len(missing) == 0 {
			missing = []string{sceneMergeDriverName}
		}
		if len(missing) == 1 {
			return fmt.Errorf("%s names merge=%s, but git config merge.%s.driver is not set; run: %s", source, missing[0], missing[0], fixCmd)
		}
		keys := make([]string, len(missing))
		for i, name := range missing {
			keys[i] = "merge." + name + ".driver"
		}
		return fmt.Errorf("%s names merge=%s, but git config %s are not set; run: %s", source, strings.Join(missing, ", "), strings.Join(keys, ", "), fixCmd)
	}
	if status.NeedsDiffSetup() {
		fixCmd := "go tool game merge -setup"
		if dir != "." && dir != "" {
			fixCmd += " " + shellWord(dir, runtime.GOOS)
		}
		source := ".gitattributes"
		if status.DiffAttributesPath != "" {
			source = status.DiffAttributesPath
		}
		return fmt.Errorf("%s names diff=%s, but git config diff.%s.command is not set; run: %s", source, sceneMergeDriverName, sceneMergeDriverName, fixCmd)
	}
	if status.DriverConfigured {
		for _, drv := range scenemerge.AllDrivers {
			if cmd, ok := status.ConfiguredDrivers[drv.Name]; ok {
				fmt.Fprintf(stdout, "git merge.%s.driver is configured: %s\n", drv.Name, cmd)
			}
		}
	}
	if status.DiffConfigured {
		fmt.Fprintf(stdout, "git diff.%s.command is configured: %s\n", sceneMergeDriverName, status.DiffCommand)
	}
	if !status.DriverConfigured && !status.DiffConfigured {
		fmt.Fprintf(stdout, "no .gitattributes rule names merge=%s, %s, or %s, or diff=%s\n", scenemerge.DriverName, scenemerge.IndexDriverName, scenemerge.YAMLDriverName, sceneMergeDriverName)
	}
	return nil
}

// setupSceneMergeDriver registers merge.nsgo-scene, merge.nsgo-index, merge.nsgo-yaml,
// and diff.nsgo-scene in the Git repository at dir and ensures .gitattributes routes
// scene, index, and keyed YAML files to them.
func setupSceneMergeDriver(dir string, stdout io.Writer) error {
	if err := configureGitMergeDriver(dir); err != nil {
		return err
	}
	attrPath := filepath.Join(dir, ".gitattributes")
	changed, err := ensureSceneGitAttributes(attrPath)
	if err != nil {
		return err
	}
	if changed {
		fmt.Fprintf(stdout, "updated %s\n", attrPath)
	}
	for _, drv := range scenemerge.AllDrivers {
		fmt.Fprintf(stdout, "configured git merge.%s.driver = %s\n", drv.Name, drv.Command)
	}
	fmt.Fprintf(stdout, "configured git diff.%s.command = %s\n", sceneMergeDriverName, scenemerge.DiffDriverCommand)
	return nil
}

// configureGitMergeDriver writes the NSGo merge and diff drivers into the local Git repository containing dir.
func configureGitMergeDriver(dir string) error {
	return scenemerge.ConfigureDriver(dir, runGit)
}

// ensureSceneGitAttributes ensures path contains LF, binary media, scene, index, and keyed YAML
// merge driver rules without duplicating existing entries.
func ensureSceneGitAttributes(path string) (bool, error) {
	return scenemerge.EnsureGitAttributes(path)
}
