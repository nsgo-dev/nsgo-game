package gamecli

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/gameplugin"
	"github.com/nsgo-dev/game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/game/pkg/modding"
	"github.com/nsgo-dev/game/pkg/project"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

// runPluginNew runs game plugin new with args and returns its exit code and output.
func runPluginNew(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	a, stdout, stderr := newTestApp(t)
	code := run(append([]string{"plugin", "new"}, args...), a)
	return code, stdout.String(), stderr.String()
}

func TestPluginNewWritesEachGoKind(t *testing.T) {
	common := []string{".github/workflows/ci.yml", "README.md", "go.mod", "go.sum", "plugin.yaml"}
	runtimeFiles := []string{"healthkit/healthkit.go", "healthkit/healthkit_test.go"}
	editorFiles := []string{"healthkiteditor/plugin.go", "healthkiteditor/plugin_test.go", "testdata/project/game.yaml", "testdata/project/scenes/main.scene.yaml"}
	for _, c := range []struct {
		kind             string
		files            []string
		entries          manifest.Entries
		components       []string
		command          string
		hasComponentInFx bool
	}{
		{"both", slices.Concat(common, runtimeFiles, editorFiles), manifest.Entries{Runtime: "example.com/healthkit/healthkit", Editor: "example.com/healthkit/healthkiteditor"}, []string{"healthkit"}, "reset", true},
		{"runtime", slices.Concat(common, runtimeFiles), manifest.Entries{Runtime: "example.com/healthkit/healthkit"}, []string{"healthkit"}, "", false},
		{"editor", slices.Concat(common, editorFiles), manifest.Entries{Editor: "example.com/healthkit/healthkiteditor"}, nil, "snap", false},
	} {
		t.Run(c.kind, func(t *testing.T) {
			calls := stubGo(t, nil)
			dir := filepath.Join(t.TempDir(), "healthkit")
			code, stdout, stderr := runPluginNew(t, "-kind", c.kind, "-dir", dir, "healthkit")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			got := listFiles(t, dir)
			want := slices.Clone(c.files)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("files %q, want %q", got, want)
			}
			for _, name := range want {
				if !strings.Contains(stdout, filepath.Join(dir, filepath.FromSlash(name))) {
					t.Errorf("stdout does not name %s:\n%s", name, stdout)
				}
			}
			if wantCalls := [][]string{{dir, "get", "-tool", gameTool + "@" + devVersion}, {dir, "mod", "tidy"}}; !slices.EqualFunc(*calls, wantCalls, slices.Equal) {
				t.Errorf("ran go %q, want %q", *calls, wantCalls)
			}
			if !strings.HasPrefix(readFile(t, dir, "go.mod"), "module example.com/healthkit\n") {
				t.Errorf("go.mod:\n%s", readFile(t, dir, "go.mod"))
			}
			if ci := readFile(t, dir, ".github/workflows/ci.yml"); !strings.Contains(ci, "go tool game plugin check") {
				t.Errorf("ci.yml does not run game plugin check:\n%s", ci)
			}

			m, err := manifest.ParseFS(os.DirFS(dir), ".")
			if err != nil {
				t.Fatal(err)
			}
			if m.Name != "healthkit" || m.Module != "example.com/healthkit" || m.API != gameplugin.APIVersion || m.Entries.Runtime != c.entries.Runtime || m.Entries.Editor != c.entries.Editor || len(m.Entries.CLI) != 0 {
				t.Fatalf("plugin.yaml = %+v", m)
			}
			if _, err := pluginEngine(devVersion, []byte(readFile(t, dir, "go.mod"))); err != nil || !strings.HasPrefix(m.Engine, ">=") {
				t.Fatalf("engine %q: %v", m.Engine, err)
			}
			if !slices.Equal(m.Contributes.Components, c.components) {
				t.Errorf("contributes.components = %v, want %v", m.Contributes.Components, c.components)
			}
			if c.command == "" {
				if m.Contributes.Editor != nil || len(m.Contributes.AgentTools) > 0 {
					t.Errorf("a runtime plugin contributes %+v and %v to the editor", m.Contributes.Editor, m.Contributes.AgentTools)
				}
			} else if e := m.Contributes.Editor; e == nil || !slices.Equal(e.Panels, []string{"overview"}) || !slices.Equal(e.Commands, []string{c.command}) || !slices.Equal(m.Contributes.AgentTools, []string{"plugin.healthkit." + c.command}) {
				t.Errorf("contributes = %+v, editor %+v", m.Contributes, e)
			}
			// plugin.yaml is written as manifest.Encode writes it, so a later Encode changes nothing.
			encoded, err := manifest.Encode(m)
			if err != nil {
				t.Fatal(err)
			}
			if raw := readFile(t, dir, "plugin.yaml"); raw != "# yaml-language-server: $schema="+manifest.SchemaURL+"\n"+string(encoded) {
				t.Errorf("plugin.yaml is not canonical:\n%s", raw)
			}

			if c.command == "" {
				return
			}
			// The fixture project lists the plugin, and both of its files are in the canonical form their packages write.
			gameYAML := readFile(t, dir, "testdata/project/game.yaml")
			f, err := project.Parse([]byte(gameYAML))
			if err != nil {
				t.Fatal(err)
			}
			if p := f.FindPlugin("healthkit"); p == nil || p.Module != "example.com/healthkit" || f.Autoload == nil || f.Autoload.MainScene != "main" {
				t.Fatalf("fixture game.yaml = %+v", f)
			}
			if encoded, err := project.Encode(f); err != nil || string(encoded) != gameYAML {
				t.Errorf("fixture game.yaml is not canonical (%v):\n%s\nwant\n%s", err, gameYAML, encoded)
			}
			scene := readFile(t, dir, "testdata/project/scenes/main.scene.yaml")
			doc, err := sceneformat.Parse([]byte(scene))
			if err != nil {
				t.Fatal(err)
			}
			if encoded, err := sceneformat.Encode(doc); err != nil || string(encoded) != scene {
				t.Errorf("fixture scene is not canonical (%v):\n%s\nwant\n%s", err, scene, encoded)
			}
			if _, has := doc.Layers[0].Objects[0].Components["healthkit"]; has != c.hasComponentInFx {
				t.Errorf("fixture crate has the component: %v, want %v", has, c.hasComponentInFx)
			}
		})
	}
}

func TestPluginNewDefaultsAndModKind(t *testing.T) {
	calls := stubGo(t, nil)
	root := t.TempDir()
	t.Chdir(root)
	if code, _, stderr := runPluginNew(t, "my-kit"); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	m, err := manifest.ParseFS(os.DirFS(filepath.Join(root, "my-kit")), ".")
	if err != nil {
		t.Fatal(err)
	}
	if m.Module != "example.com/my-kit" || m.Entries.Runtime != "example.com/my-kit/mykit" || m.Entries.Editor != "example.com/my-kit/mykiteditor" {
		t.Fatalf("plugin.yaml = %+v", m)
	}
	if len(*calls) != 2 {
		t.Fatalf("ran go %q", *calls)
	}

	*calls = nil
	modDir := filepath.Join(root, "mods", "glow")
	if code, _, stderr := runPluginNew(t, "-kind", "mod", "-dir", modDir, "glow"); code != 0 {
		t.Fatalf("mod: exit %d: %s", code, stderr)
	}
	for _, name := range []string{modding.ManifestFile, "mod.tsx", "README.md"} {
		if _, err := os.Stat(filepath.Join(modDir, name)); err != nil {
			t.Errorf("mod kind wrote no %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(modDir, "go.mod")); err == nil {
		t.Error("mod kind wrote a go.mod")
	}
	if len(*calls) != 0 {
		t.Errorf("mod kind ran go %q", *calls)
	}
}

func TestPluginNewRefusesWhatItCannotScaffold(t *testing.T) {
	stubGo(t, nil)
	root := t.TempDir()
	full := filepath.Join(root, "full")
	writeFiles(t, full, map[string]string{"notes.txt": "mine\n"})
	if code, _, stderr := runPluginNew(t, "-dir", full, "healthkit"); code != 1 || !strings.Contains(stderr, "not empty") {
		t.Fatalf("non-empty directory: exit %d: %s", code, stderr)
	}
	if got := listFiles(t, full); !slices.Equal(got, []string{"notes.txt"}) {
		t.Fatalf("wrote into a non-empty directory: %q", got)
	}
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runPluginNew(t, "-kind", "runtime", "-dir", empty, "healthkit"); code != 0 {
		t.Fatalf("empty directory: exit %d: %s", code, stderr)
	}

	for _, args := range [][]string{
		{"Health"},
		{"9lives"},
		{"-dash"},
		{"type"},
		{"editor"},
		{"core"},
		{"main"},
		{"testdata"},
		{"string"},
		{"host"},
		{"overview"},
		{"-kind", "runtime", "doc"},
		{"-kind", "plugin", "healthkit"},
		{"-kind", "mod", "-module", "example.com/glow", "glow"},
		{"-module", "example.com/Bad Path", "healthkit"},
		{"healthkit", "extra"},
		{},
	} {
		dir := filepath.Join(root, "refused")
		if code, _, stderr := runPluginNew(t, append([]string{"-dir", dir}, args...)...); code != 2 {
			t.Errorf("plugin new %q: exit %d, want 2: %s", args, code, stderr)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("plugin new %q wrote %s", args, dir)
		}
	}

	for _, args := range [][]string{
		{"plugin", "new", "-project", root, "healthkit"},
		{"plugin", "new", "-check", "healthkit"},
		{"plugin", "list", "-kind", "runtime"},
		{"plugin", "sync", "-module", "example.com/x", "-dir", root},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(args, a); code != 2 {
			t.Errorf("game %q: exit %d, want 2: %s", args, code, stderr)
		}
	}
}

func TestPluginEngineIsTheMinorSeries(t *testing.T) {
	goMod := []byte("module example.com/x\n\nrequire (\n\tgithub.com/nsgo-dev/game v0.3.1-0.20261201180944-844783a8ced6\n)\n")
	for _, c := range []struct{ version, want string }{
		{"v0.4.2", ">=0.4.0 <0.5.0"},
		{"v1.2.0", ">=1.2.0 <1.3.0"},
		{"v0.5.1-0.20261202000000-0123456789ab", ">=0.5.0 <0.6.0"},
		{"v0.4.0-rc.3.0.20261205010016-a8176e6e6d10", ">=0.4.0-0 <0.5.0"},
		{"v0.4.0", ">=0.4.0 <0.5.0"},
		{devVersion, ">=0.3.0 <0.4.0"},
	} {
		if got, err := pluginEngine(c.version, goMod); err != nil || got != c.want {
			t.Errorf("pluginEngine(%q) = %q, %v; want %q", c.version, got, err, c.want)
		}
	}
	if _, err := pluginEngine(devVersion, []byte("module example.com/x\n")); err == nil {
		t.Error("an engine from a go.mod without the game module")
	}
	// The constraint holds for the version the default template requires, so a scaffold accepts the engine it is built against.
	goMod, err := os.ReadFile(filepath.Join("_templates", "projects", "starter", "go.mod.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	engine, err := pluginEngine(devVersion, goMod)
	if err != nil {
		t.Fatal(err)
	}
	m := gameRequirement.FindSubmatch(goMod)
	if err := checkModuleConstraint(gameModule, goModule{Path: gameModule, Version: string(m[1])}, engine); err != nil {
		t.Fatal(err)
	}
}

// pluginOfflineEnv is the environment the build tests run go in: this checkout's game module and the module cache, without a workspace or a newer toolchain.
func pluginOfflineEnv() []string {
	return append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -mod=mod"))
}

// pointAtCheckout makes the module in dir build against this checkout of the game module, merging its go.sum and downloading the module graph, which with a warm cache only reads the cache.
func pointAtCheckout(t *testing.T, dir, gameDir string, edits ...string) {
	t.Helper()
	goIn(t, dir, pluginOfflineEnv(), append([]string{"mod", "edit", "-replace=" + gameModule + "=" + gameDir}, edits...)...)
	mergeGoSum(t, filepath.Join(dir, "go.sum"), filepath.Join(gameDir, "go.sum"))
	goIn(t, dir, append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -mod=mod")), "mod", "download", "all")
}

// goIn runs go with args in dir and env, failing the test when it fails, and returns its output.
func goIn(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return string(out)
}

// TestPluginNewScaffoldsBuildVetAndTest is the acceptance test of the scaffold: each Go kind, pointed at this checkout of the game module, builds, passes go vet, passes its own tests with no edits and passes game plugin check; the mod kind passes game plugin check and game mod test.
func TestPluginNewScaffoldsBuildVetAndTest(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a module")
	}
	gameDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		kind  string
		tests int
	}{{"both", 6}, {"runtime", 3}, {"editor", 3}} {
		t.Run(c.kind, func(t *testing.T) {
			stubGo(t, nil)
			dir := filepath.Join(t.TempDir(), "healthkit")
			if code, _, stderr := runPluginNew(t, "-kind", c.kind, "-dir", dir, "healthkit"); code != 0 {
				t.Fatalf("plugin new: exit %d: %s", code, stderr)
			}
			pointAtCheckout(t, dir, gameDir)
			env := pluginOfflineEnv()
			goIn(t, dir, env, "build", "./...")
			goIn(t, dir, env, "vet", "./...")
			out := goIn(t, dir, env, "tool", "nsgo", "test", "./...", "-count=1", "-v")
			if n, ok := passedTests([]byte(out)); !ok || n != c.tests {
				t.Errorf("%d tests passed, want %d:\n%s", n, c.tests, out)
			}
			a, stdout, stderr := newTestApp(t)
			a.goRun = func(d string, args []string, outW, errW io.Writer) error {
				cmd := exec.Command("go", args...)
				cmd.Dir, cmd.Env = d, env
				cmd.Stdout, cmd.Stderr = outW, errW
				return cmd.Run()
			}
			if code := run([]string{"plugin", "check", dir}, a); code != 0 {
				t.Fatalf("plugin check: exit %d: %s", code, stderr.String())
			}
			if !strings.Contains(stdout.String(), "ok: healthkit (example.com/healthkit)") {
				t.Errorf("plugin check stdout = %q, want ok line", stdout.String())
			}
		})
	}
	t.Run("mod", func(t *testing.T) {
		stubGo(t, nil)
		dir := filepath.Join(t.TempDir(), "glow")
		if code, _, stderr := runPluginNew(t, "-kind", "mod", "-dir", dir, "glow"); code != 0 {
			t.Fatalf("plugin new -kind mod: exit %d: %s", code, stderr)
		}
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"plugin", "check", dir}, a); code != 0 {
			t.Fatalf("plugin check on mod: exit %d: %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "ok: com.example.glow") {
			t.Errorf("plugin check on mod stdout = %q", stdout.String())
		}
		a, _, stderr = newTestApp(t)
		if code := run([]string{"mod", "test", dir}, a); code != 0 {
			t.Fatalf("mod test on scaffolded mod: exit %d: %s", code, stderr.String())
		}
	})
}

// TestPluginNewAddsToANewGameAndOpensInItsEditor is the end-to-end test of the scaffold: game plugin add takes it into a project game new creates, through a replace to its directory, and the project's own editor builds with it and opens the project with no plugin missing.
func TestPluginNewAddsToANewGameAndOpensInItsEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a project")
	}
	gameDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	stubGo(t, nil)
	pluginDir := filepath.Join(t.TempDir(), "healthkit")
	if code, _, stderr := runPluginNew(t, "-dir", pluginDir, "healthkit"); code != 0 {
		t.Fatalf("plugin new: exit %d: %s", code, stderr)
	}
	projDir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"new", "-module", "example.com/mygame", projDir}, a); code != 0 {
		t.Fatalf("game new: exit %d: %s", code, stderr)
	}
	if code, _, stderr := runGenerate(t, projDir, "editor"); code != 0 {
		t.Fatalf("game generate editor: exit %d: %s", code, stderr)
	}
	pointAtCheckout(t, pluginDir, gameDir)
	pointAtCheckout(t, projDir, gameDir, "-replace=example.com/healthkit="+pluginDir)

	env := pluginOfflineEnv()
	a, _, stderr = newTestApp(t)
	a.goRun = func(d string, args []string, stdout, stderr io.Writer) error {
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env = d, env
		cmd.Stdout, cmd.Stderr = stdout, stderr
		return cmd.Run()
	}
	if code := run([]string{"plugin", "-project", projDir, "add", "example.com/healthkit"}, a); code != 0 {
		t.Fatalf("plugin add: exit %d: %s", code, stderr)
	}
	f, err := project.ReadFS(os.DirFS(projDir))
	if err != nil {
		t.Fatal(err)
	}
	if p := f.FindPlugin("healthkit"); p == nil || p.Module != "example.com/healthkit" {
		t.Fatalf("game.yaml plugins = %+v", f.Plugins)
	}
	if code := run([]string{"plugin", "-project", projDir, "sync", "-check"}, a); code != 0 {
		t.Fatalf("plugin sync -check: exit %d: %s", code, stderr)
	}
	for _, want := range []string{"healthkit.Plugin()", "healthkiteditor.Plugin()"} {
		if gen := readFile(t, projDir, pluginsGenFile) + readFile(t, projDir, editorPluginsGenFile); !strings.Contains(gen, want) {
			t.Errorf("the generated plugin files do not call %s:\n%s", want, gen)
		}
	}

	goIn(t, projDir, env, "vet", ".")
	goIn(t, projDir, env, "vet", "-tags", "gameeditor", ".")
	// The project's editor test opens the project and fails on any plugin game.yaml lists that the editor is built without.
	out := goIn(t, projDir, env, "tool", "nsgo", "test", "-run", "^TestEditorOpensTheProject$", ".", "-tags", "gameeditor", "-count=1", "-v")
	if n, ok := passedTests([]byte(out)); !ok || n != 1 {
		t.Errorf("%d tests passed, want 1:\n%s", n, out)
	}
}
