package gamecli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
)

func runPluginCheck(t *testing.T, goRun func(dir string, args []string, stdout, stderr io.Writer) error, args ...string) (int, string, string) {
	t.Helper()
	a, stdout, stderr := newTestApp(t)
	if goRun != nil {
		a.goRun = goRun
	}
	code := run(append([]string{"plugin", "check"}, args...), a)
	return code, stdout.String(), stderr.String()
}

func TestPluginCheckUsageErrors(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{"plugin", "check", "a", "b"},
		{"plugin", "check", "-project", root},
		{"plugin", "check", "-dir", root},
		{"plugin", "check", "-kind", "runtime"},
		{"plugin", "check", "-module", "example.com/x"},
		{"plugin", "check", "-check"},
		{"plugin", "check", "-index", root},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(args, a); code != 2 {
			t.Errorf("game %q: exit %d, want 2: %s", args, code, stderr.String())
		}
	}
}

func TestPluginCheckFilesystemAndModDelegation(t *testing.T) {
	root := t.TempDir()

	// Missing directory.
	if code, _, _ := runPluginCheck(t, nil, filepath.Join(root, "nope")); code != 1 {
		t.Fatalf("missing dir: exit %d, want 1", code)
	}

	// File instead of directory.
	filePath := filepath.Join(root, "plain.txt")
	if err := os.WriteFile(filePath, []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runPluginCheck(t, nil, filePath); code != 1 || !strings.Contains(stderr, "not a directory") {
		t.Fatalf("file path: exit %d: %s", code, stderr)
	}

	// Empty directory without plugin.yaml or mod.yaml.
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runPluginCheck(t, nil, empty); code != 1 || !strings.Contains(stderr, "plugin.yaml") {
		t.Fatalf("empty dir: exit %d: %s", code, stderr)
	}

	// Script mod scaffold delegates to mod check and passes.
	stubGo(t, nil)
	modDir := filepath.Join(root, "glow")
	if code, _, stderr := runPluginNew(t, "-kind", "mod", "-dir", modDir, "glow"); code != 0 {
		t.Fatalf("plugin new -kind mod: exit %d: %s", code, stderr)
	}
	if code, stdout, stderr := runPluginCheck(t, nil, modDir); code != 0 || !strings.Contains(stdout, "ok: com.example.glow") {
		t.Fatalf("plugin check on mod: exit %d, stdout=%q, stderr=%q", code, stdout, stderr)
	}

	// Broken script mod fails via mod check.
	if err := os.Remove(filepath.Join(modDir, "mod.tsx")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runPluginCheck(t, nil, modDir); code != 1 || !strings.Contains(stderr, "mod.tsx") {
		t.Fatalf("broken mod: exit %d, stderr=%q", code, stderr)
	}

	// A Go module directory with mod.yaml but no plugin.yaml does not silently delegate to mod check.
	hybrid := filepath.Join(root, "hybrid")
	writeFiles(t, hybrid, map[string]string{
		"go.mod":   "module example.com/hybrid\n\ngo 1.27.4\n",
		"mod.yaml": "manifestVersion: 1\nid: com.example.hybrid\nname: Hybrid\nversion: 0.1.0\nentry: mod.tsx\n",
		"mod.tsx":  "export {};\n",
	})
	if code, _, stderr := runPluginCheck(t, nil, hybrid); code != 1 || !strings.Contains(stderr, "plugin.yaml") {
		t.Fatalf("hybrid dir: exit %d, stderr=%q", code, stderr)
	}
}

func TestPluginCheckStaticAndProbeValidation(t *testing.T) {
	writePlugin := func(t *testing.T, m manifest.Manifest, goMod string) string {
		t.Helper()
		dir := t.TempDir()
		raw, err := manifest.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{manifest.FileName: string(raw)}
		if goMod != "" {
			files["go.mod"] = goMod
		}
		writeFiles(t, dir, files)
		return dir
	}

	baseManifest := manifest.Manifest{
		ManifestVersion: manifest.ManifestVersion,
		Name:            "healthkit",
		Module:          "example.com/healthkit",
		Engine:          ">=0.4.0 <0.5.0",
		API:             gameplugin.APIVersion,
		Entries: manifest.Entries{
			Runtime: "example.com/healthkit/healthkit",
			Editor:  "example.com/healthkit/healthkiteditor",
		},
		Contributes: &manifest.Contributes{
			Components: []string{"healthkit"},
			Editor: &manifest.EditorContributes{
				Panels:   []string{"overview"},
				Commands: []string{"reset"},
			},
			AgentTools: []string{"plugin.healthkit.reset"},
		},
	}

	stubGoFor := func(mods []goModule, pkgs []goListPkg, probe *pluginProbeResult, cliBuildErr error) func(string, []string, io.Writer, io.Writer) error {
		return func(_ string, args []string, stdout, stderr io.Writer) error {
			switch {
			case len(args) >= 4 && args[0] == "list" && args[1] == "-m":
				enc := json.NewEncoder(stdout)
				for _, m := range mods {
					if err := enc.Encode(m); err != nil {
						return err
					}
				}
				return nil
			case len(args) >= 3 && args[0] == "list" && args[1] == "-e":
				enc := json.NewEncoder(stdout)
				for _, p := range pkgs {
					if err := enc.Encode(p); err != nil {
						return err
					}
				}
				return nil
			case len(args) >= 3 && args[0] == "run":
				if probe == nil {
					io.WriteString(stderr, "compile error: undefined Plugin")
					return errors.New("exit status 1")
				}
				data, err := json.Marshal(probe)
				if err != nil {
					return err
				}
				return os.WriteFile(args[2], data, 0o600)
			case len(args) >= 1 && args[0] == "build":
				if cliBuildErr != nil {
					io.WriteString(stderr, cliBuildErr.Error())
					return cliBuildErr
				}
				return nil
			default:
				return errors.New("unexpected go args: " + strings.Join(args, " "))
			}
		}
	}

	goodMods := []goModule{
		{Path: "example.com/healthkit", Main: true},
		{Path: gameModule, Version: "v0.4.2"},
	}
	goodPkgs := []goListPkg{
		{ImportPath: "example.com/healthkit/healthkit", Name: "healthkit", Deps: []string{"fmt", gamePluginPkgPath}},
		{ImportPath: "example.com/healthkit/healthkiteditor", Name: "healthkiteditor", Deps: []string{editorPkgPath}},
	}
	goodProbe := &pluginProbeResult{
		Runtime: &pluginProbeRuntime{
			Name:       "healthkit",
			Module:     "example.com/healthkit",
			API:        gameplugin.APIVersion,
			Components: []string{"healthkit"},
		},
		Editor: &pluginProbeEditor{
			Name:       "healthkit",
			Module:     "example.com/healthkit",
			API:        gameplugin.APIVersion,
			Panels:     []string{"overview"},
			Commands:   []string{"reset"},
			AgentTools: []string{"plugin.healthkit.reset"},
		},
	}

	t.Run("valid plugin passes with default dot dir", func(t *testing.T) {
		dir := writePlugin(t, baseManifest, "module example.com/healthkit\n\ngo 1.27.4\n")
		t.Chdir(dir)
		code, stdout, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs, goodProbe, nil))
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		if !strings.Contains(stdout, "ok: healthkit (example.com/healthkit)") {
			t.Errorf("stdout = %q", stdout)
		}
	})

	t.Run("missing go.mod", func(t *testing.T) {
		dir := writePlugin(t, baseManifest, "")
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "go.mod: missing") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("module mismatch with go.mod", func(t *testing.T) {
		dir := writePlugin(t, baseManifest, "module example.com/other\n\ngo 1.27.4\n")
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "does not match go.mod module") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("api mismatch", func(t *testing.T) {
		m := baseManifest
		m.API = gameplugin.APIVersion + 1
		dir := writePlugin(t, m, "module example.com/healthkit\n\ngo 1.27.4\n")
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "does not match engine API") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("unsatisfied engine and requires constraints", func(t *testing.T) {
		m := baseManifest
		m.Requires = map[string]string{"example.com/navkit": "^1.0.0"}
		dir := writePlugin(t, m, "module example.com/healthkit\n\ngo 1.27.4\n")
		badMods := []goModule{
			{Path: "example.com/healthkit", Main: true},
			{Path: gameModule, Version: "v0.3.9"},
			{Path: "example.com/navkit", Version: "v0.9.0"},
		}
		code, _, stderr := runPluginCheck(t, stubGoFor(badMods, goodPkgs, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "engine constraint") || !strings.Contains(stderr, "requires example.com/navkit") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("runtime entry importing pkg/editor is refused", func(t *testing.T) {
		dir := writePlugin(t, baseManifest, "module example.com/healthkit\n\ngo 1.27.4\n")
		badPkgs := []goListPkg{
			{ImportPath: "example.com/healthkit/healthkit", Name: "healthkit", Deps: []string{gamePluginPkgPath, editorPkgPath}},
			{ImportPath: "example.com/healthkit/healthkiteditor", Name: "healthkiteditor", Deps: []string{editorPkgPath}},
		}
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, badPkgs, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "must not import the editor") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("runtime entry as package main is refused", func(t *testing.T) {
		dir := writePlugin(t, baseManifest, "module example.com/healthkit\n\ngo 1.27.4\n")
		badPkgs := []goListPkg{
			{ImportPath: "example.com/healthkit/healthkit", Name: "main"},
			{ImportPath: "example.com/healthkit/healthkiteditor", Name: "healthkiteditor"},
		}
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, badPkgs, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "cannot be a runtime entry") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("cli entry must be package main and build", func(t *testing.T) {
		m := baseManifest
		m.Entries.CLI = []manifest.CLIEntry{{Name: "healthkit", Package: "example.com/healthkit/cmd/game-healthkit"}}
		dir := writePlugin(t, m, "module example.com/healthkit\n\ngo 1.27.4\n")

		// Non-main package fails.
		nonMain := append(append([]goListPkg(nil), goodPkgs...), goListPkg{
			ImportPath: "example.com/healthkit/cmd/game-healthkit",
			Name:       "notmain",
		})
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, nonMain, goodProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "must be package main") {
			t.Fatalf("non-main cli: exit %d: %s", code, stderr)
		}

		// Main package build failure is reported.
		mainCLI := append(append([]goListPkg(nil), goodPkgs...), goListPkg{
			ImportPath: "example.com/healthkit/cmd/game-healthkit",
			Name:       "main",
		})
		code, _, stderr = runPluginCheck(t, stubGoFor(goodMods, mainCLI, goodProbe, errors.New("syntax error")), dir)
		if code != 1 || !strings.Contains(stderr, "build failed") {
			t.Fatalf("cli build fail: exit %d: %s", code, stderr)
		}

		// Main package that builds passes.
		code, _, stderr = runPluginCheck(t, stubGoFor(goodMods, mainCLI, goodProbe, nil), dir)
		if code != 0 {
			t.Fatalf("valid cli: exit %d: %s", code, stderr)
		}
	})

	t.Run("contributes without matching entry is refused", func(t *testing.T) {
		m := manifest.Manifest{
			ManifestVersion: manifest.ManifestVersion,
			Name:            "healthkit",
			Module:          "example.com/healthkit",
			Engine:          ">=0.4.0 <0.5.0",
			API:             gameplugin.APIVersion,
			Entries:         manifest.Entries{Runtime: "example.com/healthkit/healthkit"},
			Contributes: &manifest.Contributes{
				Components: []string{"healthkit"},
				Editor:     &manifest.EditorContributes{Panels: []string{"overview"}},
				AgentTools: []string{"plugin.healthkit.reset"},
			},
		}
		dir := writePlugin(t, m, "module example.com/healthkit\n\ngo 1.27.4\n")
		rtProbe := &pluginProbeResult{Runtime: goodProbe.Runtime}
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs[:1], rtProbe, nil), dir)
		if code != 1 || !strings.Contains(stderr, "entries.editor is not set") {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})

	t.Run("probe mismatches in metadata and contributes are reported", func(t *testing.T) {
		dir := writePlugin(t, baseManifest, "module example.com/healthkit\n\ngo 1.27.4\n")
		badProbe := &pluginProbeResult{
			Runtime: &pluginProbeRuntime{
				Name:       "wrong",
				Module:     "example.com/wrong",
				API:        99,
				Components: []string{"other", "other"},
			},
			Editor: &pluginProbeEditor{
				Name:       "wrong",
				Module:     "example.com/wrong",
				API:        99,
				Engine:     ">=0.1.0 <0.2.0",
				Panels:     []string{"ward"},
				Tools:      []string{"admit"},
				Commands:   []string{"heal"},
				AgentTools: []string{"plugin.healthkit.heal"},
			},
		}
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs, badProbe, nil), dir)
		if code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		for _, want := range []string{
			"entries.runtime: Plugin().Name",
			"entries.runtime: Plugin().Module",
			"entries.runtime: Plugin().API",
			"duplicate \"other\"",
			"contributes.components",
			"entries.editor: Plugin().Name",
			"entries.editor: Plugin().Module",
			"entries.editor: Plugin().API",
			"entries.editor: Plugin().Engine",
			"contributes.editor.panels",
			"contributes.editor.tools",
			"contributes.editor.commands",
			"contributes.agentTools",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr missing %q:\n%s", want, stderr)
			}
		}
	})

	t.Run("unsorted yaml contributes matches sorted code contributes", func(t *testing.T) {
		dir := t.TempDir()
		rawYAML := strings.Join([]string{
			"manifestVersion: 1",
			"name: healthkit",
			"module: example.com/healthkit",
			"engine: '>=0.4.0 <0.5.0'",
			"api: 1",
			"entries:",
			"  runtime: example.com/healthkit/healthkit",
			"contributes:",
			"  components: [zeta, alpha]",
			"",
		}, "\n")
		writeFiles(t, dir, map[string]string{
			manifest.FileName: rawYAML,
			"go.mod":          "module example.com/healthkit\n\ngo 1.27.4\n",
		})
		probe := &pluginProbeResult{
			Runtime: &pluginProbeRuntime{
				Name:       "healthkit",
				Module:     "example.com/healthkit",
				API:        gameplugin.APIVersion,
				Components: []string{"alpha", "zeta"},
			},
		}
		code, _, stderr := runPluginCheck(t, stubGoFor(goodMods, goodPkgs[:1], probe, nil), dir)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	})
}

// TestPluginCheckCompiledDriftDetection scaffolds a real plugin, points it at this checkout,
// verifies game plugin check passes, then mutates plugin.yaml and code to prove drift is caught.
func TestPluginCheckCompiledDriftDetection(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a plugin module")
	}
	gameDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	stubGo(t, nil)
	dir := filepath.Join(t.TempDir(), "healthkit")
	if code, _, stderr := runPluginNew(t, "-kind", "both", "-dir", dir, "healthkit"); code != 0 {
		t.Fatalf("plugin new: exit %d: %s", code, stderr)
	}
	pointAtCheckout(t, dir, gameDir)
	env := pluginOfflineEnv()
	offlineRun := func(d string, args []string, stdout, stderr io.Writer) error {
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env = d, env
		cmd.Stdout, cmd.Stderr = stdout, stderr
		return cmd.Run()
	}

	// Clean scaffold passes.
	if code, _, stderr := runPluginCheck(t, offlineRun, dir); code != 0 {
		t.Fatalf("clean scaffold: exit %d: %s", code, stderr)
	}

	// Drift in plugin.yaml contributes.editor.commands is caught.
	origYAML := readFile(t, dir, manifest.FileName)
	driftedYAML := strings.Replace(origYAML, "commands: [reset]", "commands: [heal]", 1)
	if driftedYAML == origYAML {
		t.Fatalf("unexpected plugin.yaml:\n%s", origYAML)
	}
	if err := os.WriteFile(filepath.Join(dir, manifest.FileName), []byte(driftedYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runPluginCheck(t, offlineRun, dir); code != 1 || !strings.Contains(stderr, "contributes.editor.commands") {
		t.Fatalf("drifted contributes: exit %d, stderr=%q", code, stderr)
	}

	// Restore plugin.yaml, then add a CLI entry and confirm it builds and checks green.
	cliDir := filepath.Join(dir, "cmd", "game-healthkit")
	writeFiles(t, cliDir, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	m, err := manifest.Parse([]byte(origYAML))
	if err != nil {
		t.Fatal(err)
	}
	m.Entries.CLI = []manifest.CLIEntry{{Name: "healthkit", Package: "example.com/healthkit/cmd/game-healthkit"}}
	withCLI, err := manifest.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifest.FileName), withCLI, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runPluginCheck(t, offlineRun, dir); code != 0 {
		t.Fatalf("with valid CLI entry: exit %d: %s", code, stderr)
	}
}
