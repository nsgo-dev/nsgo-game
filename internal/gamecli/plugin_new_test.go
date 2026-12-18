package gamecli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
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
	goMod := []byte("module example.com/x\n\nrequire (\n\tgithub.com/nsgo-dev/nsgo-game v0.3.1-0.20261201180944-844783a8ced6\n)\n")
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

// withEnv returns a copy of base with each KEY=VALUE pair in overrides replacing any existing entry for that key.
func withEnv(base []string, overrides ...string) []string {
	out := slices.Clone(base)
	for _, kv := range overrides {
		k, _, _ := strings.Cut(kv, "=")
		prefix := k + "="
		replaced := false
		for i, existing := range out {
			if strings.HasPrefix(existing, prefix) {
				out[i] = kv
				replaced = true
			}
		}
		if !replaced {
			out = append(out, kv)
		}
	}
	return out
}

// TestPluginAcceptanceEndToEndAllContributionsAndTargets verifies the end-to-end acceptance bar of issue #1266:
// a third-party Go module plugin installs into a fresh project with one `game plugin add` command, contributes
// a runtime component, a runtime system, an editor panel, an editor context action and an editor agent tool,
// and builds for iOS and the web unchanged.
func TestPluginAcceptanceEndToEndAllContributionsAndTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a project")
	}
	gameDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	starterGoMod, err := os.ReadFile(filepath.Join("_templates", "projects", "starter", "go.mod.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	starterGoSum, err := os.ReadFile(filepath.Join("_templates", "projects", "starter", "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	engine, err := pluginEngine(devVersion, starterGoMod)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Author a standalone third-party Go module plugin contributing all five extension points:
	// runtime component + runtime system, and editor panel + context action + agent tool.
	pluginDir := filepath.Join(t.TempDir(), "acceptkit")
	pluginGoMod := strings.Replace(string(starterGoMod), "{{.Module}}", "example.com/acceptkit", 1)
	writeFiles(t, pluginDir, map[string]string{
		"go.mod": pluginGoMod,
		"go.sum": string(starterGoSum),
		"plugin.yaml": fmt.Sprintf(`manifestVersion: 1
name: acceptkit
module: example.com/acceptkit
engine: %q
api: %d
entries:
  runtime: example.com/acceptkit/acceptkit
  editor: example.com/acceptkit/acceptkiteditor
contributes:
  components: [acceptkit]
  editor:
    panels: [overview]
  agentTools: [plugin.acceptkit.boost, plugin.acceptkit.inspect]
`, engine, gameplugin.APIVersion),
		"acceptkit/acceptkit.go": `package acceptkit

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const (
	Name         = "acceptkit"
	Module       = "example.com/acceptkit"
	FieldValue   = "value"
	DefaultValue = 1
	SystemTick   = "acceptkit.tick"
)

type State struct {
	Value int
}

func Type() sceneformat.ComponentType {
	return sceneformat.ComponentType{
		Name: Name,
		Doc:  "A value incremented each tick by acceptkit.tick.",
		Fields: []sceneformat.Field{
			{Name: FieldValue, Kind: sceneformat.FieldInt, Default: DefaultValue, Min: sceneformat.Float64(0), Doc: "Current value."},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			v, ok := fields[FieldValue].(int)
			if !ok {
				return fmt.Errorf("%s: field %q must be int, got %T", Name, FieldValue, fields[FieldValue])
			}
			entities.Set(w, e, State{Value: v})
			return nil
		},
	}
}

func TickSystem(w *entities.World, _ time.Duration) {
	entities.Each1[State](w, func(_ entities.Entity, s *State) bool {
		s.Value++
		return true
	})
}

func Plugin() gameplugin.Plugin {
	return gameplugin.Plugin{
		Name:       Name,
		Module:     Module,
		API:        gameplugin.APIVersion,
		Components: []sceneformat.ComponentType{Type()},
		Systems: []gameplugin.System{
			{Name: SystemTick, Stage: gameplugin.StageUpdate, Fn: TickSystem},
		},
		Codecs: func(w *entities.World) error {
			return entities.RegisterCodec[State](w, Name)
		},
	}
}
`,
		"acceptkiteditor/plugin.go": `package acceptkiteditor

import (
	"encoding/json"
	"fmt"
	"strings"

	"example.com/acceptkit/acceptkit"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	PanelOverview      = "overview"
	ContextActionBoost = "boost"
	AgentToolInspect   = "inspect"
	BoostDelta         = 10
)

func Plugin() editor.Plugin {
	return editor.Plugin{
		Name:   acceptkit.Name,
		Module: acceptkit.Module,
		API:    gameplugin.APIVersion,
		Panels: []editor.Panel{{
			ID:    PanelOverview,
			Title: "AcceptKit",
			Dock:  editor.DockRight,
			View: func(cx *core.Scope, ed *editor.Editor, rev *core.Signal[uint64]) core.Node {
				return core.Text{
					TestID:      "acceptkit-overview",
					Style:       core.Style{FontFamily: core.FontMonospace, FontSize: 12},
					ContentFunc: func() string { _ = rev.Get(); return Summary(ed) },
				}
			},
		}},
		ContextActions: []editor.ContextAction{{
			ID:     ContextActionBoost,
			Label:  "Boost AcceptKit",
			Target: editor.TargetObject,
			Action: editor.AgentEdit,
			Applies: func(ed *editor.Editor, ref editor.ContextRef) bool {
				o, _, _ := ed.FindObject(ref.ObjectID)
				if o == nil {
					return false
				}
				_, ok := o.Components[acceptkit.Name]
				return ok
			},
			Run: func(ed *editor.Editor, ref editor.ContextRef) error {
				v, ok := ed.ComponentField(ref.ObjectID, acceptkit.Name, acceptkit.FieldValue)
				if !ok {
					return fmt.Errorf("%s: %s has no %s component", acceptkit.Name, ref.ObjectID, acceptkit.Name)
				}
				n, ok := v.(int)
				if !ok {
					return fmt.Errorf("%s: unexpected value type %T", acceptkit.Name, v)
				}
				return ed.SetComponentField(ref.ObjectID, acceptkit.Name, acceptkit.FieldValue, n+BoostDelta)
			},
		}},
		AgentTools: []editor.AgentTool{{
			Name:        AgentToolInspect,
			Title:       "Inspect AcceptKit",
			Description: "List objects carrying the acceptkit component and their total value.",
			InputSchema: json.RawMessage("{\"type\":\"object\",\"additionalProperties\":false}"),
			Action:      editor.AgentRead,
			Run: func(ed *editor.Editor, _ json.RawMessage) (editor.AgentResult, error) {
				count, total := totals(ed)
				return editor.AgentResult{
					Text: Summary(ed),
					Structured: map[string]any{
						"count": count,
						"total": total,
					},
				}, nil
			},
		}},
	}
}

func totals(ed *editor.Editor) (count, total int) {
	if ed.Doc == nil {
		return 0, 0
	}
	for _, layer := range ed.Doc.Layers {
		for _, o := range layer.Objects {
			if _, ok := o.Components[acceptkit.Name]; !ok {
				continue
			}
			v, _ := ed.ComponentField(o.ID, acceptkit.Name, acceptkit.FieldValue)
			if n, ok := v.(int); ok {
				total += n
			}
			count++
		}
	}
	return count, total
}

func Summary(ed *editor.Editor) string {
	var rows []string
	if ed.Doc != nil {
		for _, layer := range ed.Doc.Layers {
			for _, o := range layer.Objects {
				if _, ok := o.Components[acceptkit.Name]; !ok {
					continue
				}
				v, _ := ed.ComponentField(o.ID, acceptkit.Name, acceptkit.FieldValue)
				rows = append(rows, fmt.Sprintf("%s %v", o.ID, v))
			}
		}
	}
	if len(rows) == 0 {
		return "none"
	}
	return strings.Join(rows, "\n")
}
`,
	})
	pointAtCheckout(t, pluginDir, gameDir)
	env := pluginOfflineEnv()

	// Validate the third-party plugin module with `game plugin check` (manifest parity + runtime/editor boundary).
	a, stdout, stderr := newTestApp(t)
	a.goRun = func(d string, args []string, outW, errW io.Writer) error {
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env = d, env
		cmd.Stdout, cmd.Stderr = outW, errW
		return cmd.Run()
	}
	if code := run([]string{"plugin", "check", pluginDir}, a); code != 0 {
		t.Fatalf("plugin check: exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ok: acceptkit (example.com/acceptkit)") {
		t.Errorf("plugin check stdout = %q, want ok line", stdout.String())
	}

	// 2. Create a fresh project and install the plugin with one `game plugin add` command.
	stubGo(t, nil)
	projDir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr = newTestApp(t)
	if code := run([]string{"new", "-module", "example.com/mygame", projDir}, a); code != 0 {
		t.Fatalf("game new: exit %d: %s", code, stderr)
	}
	if code, _, stderr := runGenerate(t, projDir, "editor"); code != 0 {
		t.Fatalf("game generate editor: exit %d: %s", code, stderr)
	}
	pointAtCheckout(t, projDir, gameDir, "-replace=example.com/acceptkit="+pluginDir)

	a, _, stderr = newTestApp(t)
	a.goRun = func(d string, args []string, outW, errW io.Writer) error {
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env = d, env
		cmd.Stdout, cmd.Stderr = outW, errW
		return cmd.Run()
	}
	if code := run([]string{"plugin", "-project", projDir, "add", "example.com/acceptkit"}, a); code != 0 {
		t.Fatalf("plugin add: exit %d: %s", code, stderr)
	}
	f, err := project.ReadFS(os.DirFS(projDir))
	if err != nil {
		t.Fatal(err)
	}
	if p := f.FindPlugin("acceptkit"); p == nil || p.Module != "example.com/acceptkit" {
		t.Fatalf("game.yaml plugins = %+v", f.Plugins)
	}
	if code := run([]string{"plugin", "-project", projDir, "sync", "-check"}, a); code != 0 {
		t.Fatalf("plugin sync -check: exit %d: %s", code, stderr)
	}
	if gen := readFile(t, projDir, pluginsGenFile); !strings.Contains(gen, "acceptkit.Plugin()") {
		t.Fatalf("plugins_gen.go does not call acceptkit.Plugin():\n%s", gen)
	}
	if gen := readFile(t, projDir, editorPluginsGenFile); !strings.Contains(gen, "acceptkiteditor.Plugin()") {
		t.Fatalf("editor_plugins_gen.go does not call acceptkiteditor.Plugin():\n%s", gen)
	}

	// 3. Verify the project builds unchanged for web and iOS (with the runtime plugin linked and no editor code).
	checkTargetDeps := func(label string, targetEnv []string) {
		t.Helper()
		depsOut := goIn(t, projDir, targetEnv, "list", "-f", `{{join .Deps "\n"}}`, ".")
		deps := strings.Split(strings.TrimSpace(depsOut), "\n")
		if !slices.Contains(deps, "example.com/acceptkit/acceptkit") {
			t.Fatalf("%s build does not link runtime plugin package example.com/acceptkit/acceptkit", label)
		}
		for _, dep := range deps {
			if dep == "example.com/acceptkit/acceptkiteditor" || dep == editorPkgPath || strings.HasPrefix(dep, editorPkgPath+"/") {
				t.Fatalf("%s build unexpectedly imports editor package %s", label, dep)
			}
		}
	}

	webEnv := withEnv(env, "GOOS=js", "GOARCH=wasm")
	checkTargetDeps("web", webEnv)
	goIn(t, projDir, env, "tool", "nsgo", "check", "-target", "web")
	goIn(t, projDir, webEnv, "build", "-o", filepath.Join(t.TempDir(), "mygame.wasm"), ".")

	iosEnv := withEnv(env, "GOOS=ios", "GOARCH=arm64", "CGO_ENABLED=1")
	checkTargetDeps("ios", iosEnv)
	if runtime.GOOS == "darwin" && exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Run() == nil {
		goIn(t, projDir, env, "tool", "nsgo", "check", "-target", "ios,ios_simulator")
	}

	// 4. Verify all five contributed extension points live in the project's runtime and editor tests.
	writeFiles(t, projDir, map[string]string{
		"scenes/main.scene.yaml": `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Main
layers:
  - name: main
    objects:
      - id: crate
        x: 64
        "y": 64
        components:
          acceptkit:
            value: 5
`,
		"acceptance_runtime_test.go": `package main

import (
	"os"
	"testing"
	"time"

	"example.com/acceptkit/acceptkit"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestInstalledPluginRuntimeContributions(t *testing.T) {
	host := &gameplugin.Host{
		Components: sceneformat.NewComponentRegistry(),
		Scheduler:  entities.NewScheduler(),
	}
	if err := gameplugin.Install(host, Plugins...); err != nil {
		t.Fatalf("gameplugin.Install(Plugins...): %v", err)
	}
	if !host.Has(acceptkit.Name) {
		t.Fatalf("host does not have %s installed", acceptkit.Name)
	}
	raw, err := os.ReadFile("scenes/main.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{File: "scenes/main.scene.yaml", Components: host.Components})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	w1 := entities.NewWorld()
	if err := host.OnWorld(w1); err != nil {
		t.Fatalf("OnWorld: %v", err)
	}
	spawned, err := sceneformat.SpawnEntitiesWith(doc, w1, sceneformat.SpawnOptions{Components: host.Components})
	if err != nil {
		t.Fatalf("SpawnEntitiesWith: %v", err)
	}
	crate := spawned["crate"]
	if s, ok := entities.Get[acceptkit.State](w1, crate); !ok || s.Value != 5 {
		t.Fatalf("initial crate state = %+v, %v; want Value=5", s, ok)
	}

	// Step the scheduler to verify the contributed runtime system runs in StageUpdate.
	host.Scheduler.Step(w1, time.Second/60)
	if s, ok := entities.Get[acceptkit.State](w1, crate); !ok || s.Value != 6 {
		t.Fatalf("crate state after system step = %+v, %v; want Value=6", s, ok)
	}

	// Snapshot and restore into a fresh world to verify the plugin's registered codec.
	snap, err := w1.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	w2 := entities.NewWorld()
	if err := host.OnWorld(w2); err != nil {
		t.Fatalf("OnWorld(w2): %v", err)
	}
	if err := w2.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if s, ok := entities.Get[acceptkit.State](w2, crate); !ok || s.Value != 6 {
		t.Fatalf("restored crate state = %+v, %v; want Value=6", s, ok)
	}
}
`,
		"acceptance_editor_test.go": `//go:build gameeditor

package main

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"example.com/acceptkit/acceptkit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func openProjectEditor(t *testing.T) *editor.Editor {
	t.Helper()
	opts := editorOptions()
	opts.Components = sceneformat.NewComponentRegistry()
	if err := gameplugin.Install(&gameplugin.Host{Components: opts.Components}, Plugins...); err != nil {
		t.Fatalf("install runtime plugin components: %v", err)
	}
	ed, err := editorcmd.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	ed.AgentRunner = editor.AgentRunnerFunc(func(_ context.Context, _ editor.AgentRequest, emit func(editor.AgentEvent)) error {
		if emit != nil {
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		}
		return nil
	})
	t.Cleanup(ed.WaitForProblems)
	t.Cleanup(func() { _ = ed.Close() })
	if err := editorcmd.Open(ed, []string{"."}); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()
	if got := ed.ActivePlugins(); !slices.Equal(got, []string{acceptkit.Name}) {
		t.Fatalf("ActivePlugins = %v, want [%s]", got, acceptkit.Name)
	}
	if probs := ed.PluginProblems(); len(probs) > 0 {
		t.Fatalf("PluginProblems = %v", probs)
	}
	if ed.BuildErr != nil {
		t.Fatalf("BuildErr = %v", ed.BuildErr)
	}
	return ed
}

func TestInstalledPluginEditorContributions(t *testing.T) {
	// Part A: Panel docking + Context Action via right-click context menu + Undo.
	t.Run("panel and context action", func(t *testing.T) {
		ed := openProjectEditor(t)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return editor.EditorView(cx, ed)
		}, nsgotest.Size(1400, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

		if !app.Exists("id:plugin-panel-acceptkit-overview") {
			t.Fatal("plugin panel acceptkit/overview is not docked")
		}
		if got := app.Find("id:acceptkit-overview").Text; got != "crate 5" {
			t.Fatalf("panel overview = %q, want %q", got, "crate 5")
		}

		app.Post(func() {
			ed.SelectObject("crate")
			ed.FrameSelection2D()
		})
		app.Settle()
		app.RightClick("id:editor-viewport")
		if !app.Exists("id:context-menu-plugin-acceptkit-boost") {
			t.Fatal("context action boost missing from object context menu")
		}
		app.Press("id:context-menu-plugin-acceptkit-boost")
		if v, ok := ed.ComponentField("crate", acceptkit.Name, acceptkit.FieldValue); !ok || v != 15 {
			t.Fatalf("crate value after context action = %v (%v), want 15", v, ok)
		}
		if got := app.Find("id:acceptkit-overview").Text; got != "crate 15" {
			t.Fatalf("panel overview after boost = %q, want %q", got, "crate 15")
		}
		app.Key("meta+z")
		if v, ok := ed.ComponentField("crate", acceptkit.Name, acceptkit.FieldValue); !ok || v != 5 {
			t.Fatalf("crate value after undo = %v (%v), want 5", v, ok)
		}
	})

	// Part B: Explicit AgentTool and ContextAction exposed through editormcp.
	t.Run("agent tool via editormcp", func(t *testing.T) {
		ed := openProjectEditor(t)
		if err := ed.SelectPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
			t.Fatal(err)
		}
		var srv *editormcp.Server
		ed.RunHeadless(func() {
			srv = editormcp.New(ed, editormcp.Options{})
		})
		t.Cleanup(func() {
			ed.RunHeadless(func() { _ = srv.Close() })
		})

		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st); err != nil {
			t.Fatal(err)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "acceptance-test"}, nil)
		cs, err := client.Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })

		list, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		toolNames := make([]string, 0, len(list.Tools))
		for _, tool := range list.Tools {
			toolNames = append(toolNames, tool.Name)
		}
		for _, want := range []string{"plugin.acceptkit.inspect", "plugin.acceptkit.boost"} {
			if !slices.Contains(toolNames, want) {
				t.Fatalf("MCP tools missing %s (have %v)", want, toolNames)
			}
		}

		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "plugin.acceptkit.inspect",
			Arguments: map[string]any{},
		})
		if err != nil || res.IsError {
			t.Fatalf("plugin.acceptkit.inspect failed: err=%v res=%+v", err, res)
		}
		structured, ok := res.StructuredContent.(map[string]any)
		if !ok || fmt.Sprint(structured["count"]) != "1" || fmt.Sprint(structured["total"]) != "5" {
			t.Fatalf("inspect structured = %#v, want count=1 total=5", res.StructuredContent)
		}

		boostRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "plugin.acceptkit.boost",
			Arguments: map[string]any{"id": "crate"},
		})
		if err != nil || boostRes.IsError {
			t.Fatalf("plugin.acceptkit.boost failed: err=%v res=%+v", err, boostRes)
		}

		res2, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "plugin.acceptkit.inspect",
			Arguments: map[string]any{},
		})
		if err != nil || res2.IsError {
			t.Fatalf("second plugin.acceptkit.inspect failed: err=%v res=%+v", err, res2)
		}
		structured2, ok := res2.StructuredContent.(map[string]any)
		if !ok || fmt.Sprint(structured2["count"]) != "1" || fmt.Sprint(structured2["total"]) != "15" {
			t.Fatalf("second inspect structured = %#v, want count=1 total=15", res2.StructuredContent)
		}
	})
}
`,
	})

	// Point game.yaml's autoload.mainScene at scenes/main.scene.yaml so the editor opens it automatically.
	f.Autoload = &project.Autoload{
		MainScene: "main",
		Scenes:    []project.Entry{{Name: "main", Path: "scenes/main.scene.yaml"}},
	}
	encoded, err := project.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, project.FileName), encoded, 0o644); err != nil {
		t.Fatal(err)
	}

	rtOut := goIn(t, projDir, env, "tool", "nsgo", "test", "-run", "^TestInstalledPluginRuntimeContributions$", ".", "-count=1", "-v")
	if n, ok := passedTests([]byte(rtOut)); !ok || n != 1 {
		t.Fatalf("%d runtime acceptance tests passed, want 1:\n%s", n, rtOut)
	}

	edOut := goIn(t, projDir, env, "tool", "nsgo", "test", "-run", "^TestInstalledPluginEditorContributions$", ".", "-tags", "gameeditor", "-count=1", "-v")
	if n, ok := passedTests([]byte(edOut)); !ok || n < 1 {
		t.Fatalf("%d editor acceptance tests passed, want >= 1:\n%s", n, edOut)
	}
}
