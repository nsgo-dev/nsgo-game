package gamecli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func writeFakePluginModule(t *testing.T, manifestYAML string, goFiles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifestYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, goFiles)
	return dir
}

func writePluginTestProject(t *testing.T, gameYAML string) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		project.FileName: gameYAML,
		"go.mod":         "module example.com/mygame\n\ngo 1.27.0\n",
		"main.go":        "package main\n\nfunc main() {}\n",
	})
	return dir
}

func stubPluginGo(mods *[]goModule, onGet func(spec string) error) func(dir string, args []string, stdout, stderr io.Writer) error {
	return func(_ string, args []string, stdout, stderr io.Writer) error {
		if len(args) >= 2 && args[0] == "get" {
			if onGet != nil {
				return onGet(args[1])
			}
			return nil
		}
		if len(args) >= 3 && args[0] == "list" && args[1] == "-m" {
			enc := json.NewEncoder(stdout)
			for _, m := range *mods {
				if err := enc.Encode(m); err != nil {
					return err
				}
			}
			return nil
		}
		return errors.New("unexpected go command: " + strings.Join(args, " "))
	}
}

func TestPluginSyncGoldenFilesAndSelfModuleSkip(t *testing.T) {
	healthDir := writeFakePluginModule(t, `manifestVersion: 1
name: healthkit
module: example.com/healthkit
engine: ">=0.3.0"
api: 1
entries:
  runtime: example.com/healthkit
  editor: example.com/healthkit/editor
`, map[string]string{
		"healthkit.go":     "package healthkit\n",
		"editor/editor.go": "package editor\n",
	})

	navDir := writeFakePluginModule(t, `manifestVersion: 1
name: navkit
module: example.com/navkit
engine: ">=0.3.0"
api: 1
entries:
  runtime: example.com/navkit/runtime
  editor: example.com/navkit/editor
`, map[string]string{
		"runtime/nav.go":   "package navruntime\n",
		"editor/editor.go": "package editor\n",
	})

	dir := writePluginTestProject(t, `version: 2
name: My Game
id: dev.example.mygame
appVersion: 0.1.0
window:
  width: 960
  height: 540
plugins:
  - name: healthkit
    module: example.com/healthkit
  - name: local-hud
    module: example.com/mygame
  - name: navkit
    module: example.com/navkit
`)

	mods := []goModule{
		{Path: "example.com/mygame", Main: true, Dir: dir},
		{Path: gameModule, Version: "v0.4.0"},
		{Path: "example.com/healthkit", Version: "v0.2.0", Dir: healthDir},
		{Path: "example.com/navkit", Version: "v0.1.0", Dir: navDir},
	}

	// Before sync, -check reports missing generated files.
	a, _, stderr := newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "sync", "-check", "-project", dir}, a); code != 1 || !strings.Contains(stderr.String(), pluginsGenFile) {
		t.Fatalf("sync -check before sync: exit %d, stderr=%q", code, stderr.String())
	}

	// Sync writes both files matching golden fixtures exactly.
	a, stdout, stderr := newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "-project", dir, "sync"}, a); code != 0 {
		t.Fatalf("sync: exit %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), pluginsGenFile) || !strings.Contains(stdout.String(), editorPluginsGenFile) {
		t.Errorf("sync stdout = %q", stdout.String())
	}

	wantRuntime := readFile(t, filepath.Join("testdata", "plugin"), "multi_plugins_gen.go.golden")
	wantEditor := readFile(t, filepath.Join("testdata", "plugin"), "multi_editor_plugins_gen.go.golden")
	if got := readFile(t, dir, pluginsGenFile); got != wantRuntime {
		t.Fatalf("plugins_gen.go mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, wantRuntime)
	}
	if got := readFile(t, dir, editorPluginsGenFile); got != wantEditor {
		t.Fatalf("editor_plugins_gen.go mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, wantEditor)
	}

	// After sync, -check exits 0.
	a, _, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "sync", "-check", "-project", dir}, a); code != 0 {
		t.Fatalf("sync -check after sync: exit %d, stderr=%q", code, stderr.String())
	}

	// Empty project sync matches empty golden fixtures.
	emptyDir := writePluginTestProject(t, "version: 2\nname: Empty\nid: dev.example.empty\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")
	a, _, stderr = newTestApp(t)
	if code := run([]string{"plugin", "-project", emptyDir, "sync"}, a); code != 0 {
		t.Fatalf("empty sync: exit %d, stderr=%q", code, stderr.String())
	}
	if got, want := readFile(t, emptyDir, pluginsGenFile), readFile(t, filepath.Join("testdata", "plugin"), "empty_plugins_gen.go.golden"); got != want {
		t.Fatalf("empty plugins_gen.go:\n%s\nwant:\n%s", got, want)
	}
	if got, want := readFile(t, emptyDir, editorPluginsGenFile), readFile(t, filepath.Join("testdata", "plugin"), "empty_editor_plugins_gen.go.golden"); got != want {
		t.Fatalf("empty editor_plugins_gen.go:\n%s\nwant:\n%s", got, want)
	}
}

func TestPluginSyncRefusesHandWrittenFilesAndDeclarations(t *testing.T) {
	t.Run("hand-written editor_plugins_gen.go", func(t *testing.T) {
		dir := writePluginTestProject(t, "version: 2\nname: Hand\nid: dev.example.hand\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")
		writeFiles(t, dir, map[string]string{
			editorPluginsGenFile: "//go:build gameeditor\n\npackage main\n\nvar editorPlugins = []any{}\n",
		})
		a, _, stderr := newTestApp(t)
		if code := run([]string{"plugin", "-project", dir, "sync"}, a); code != 1 || !strings.Contains(stderr.String(), "hand-written") {
			t.Fatalf("exit %d, stderr=%q", code, stderr.String())
		}
	})

	t.Run("hand-written editorPlugins in editor.go", func(t *testing.T) {
		dir := writePluginTestProject(t, "version: 2\nname: Hand\nid: dev.example.hand\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")
		writeFiles(t, dir, map[string]string{
			"editor.go": "//go:build gameeditor\n\npackage main\n\nvar editorPlugins = []any{}\n",
		})
		a, _, stderr := newTestApp(t)
		if code := run([]string{"plugin", "-project", dir, "sync"}, a); code != 1 || !strings.Contains(stderr.String(), "already declares editorPlugins") {
			t.Fatalf("exit %d, stderr=%q", code, stderr.String())
		}
	})

	t.Run("hand-written Plugins in game.go", func(t *testing.T) {
		dir := writePluginTestProject(t, "version: 2\nname: Hand\nid: dev.example.hand\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")
		writeFiles(t, dir, map[string]string{
			"game.go": "package main\n\nvar Plugins = []any{}\n",
		})
		a, _, stderr := newTestApp(t)
		if code := run([]string{"plugin", "-project", dir, "sync"}, a); code != 1 || !strings.Contains(stderr.String(), "already declares Plugins") {
			t.Fatalf("exit %d, stderr=%q", code, stderr.String())
		}
	})
}

func TestPluginAddRemoveListAndValidationChecks(t *testing.T) {
	healthDir := writeFakePluginModule(t, `manifestVersion: 1
name: healthkit
module: example.com/healthkit
engine: ">=0.3.0 <1.0.0"
api: 1
entries:
  runtime: example.com/healthkit
  editor: example.com/healthkit/editor
`, map[string]string{
		"healthkit.go":     "package healthkit\n",
		"editor/editor.go": "package editor\n",
	})

	needsHealthDir := writeFakePluginModule(t, `manifestVersion: 1
name: medbay
module: example.com/medbay
engine: ">=0.3.0"
api: 1
entries:
  runtime: example.com/medbay
requires:
  example.com/healthkit: ">=0.2.0"
`, map[string]string{"medbay.go": "package medbay\n"})

	conflictsHealthDir := writeFakePluginModule(t, `manifestVersion: 1
name: alt-health
module: example.com/althealth
engine: ">=0.3.0"
api: 1
entries:
  runtime: example.com/althealth
conflicts: [example.com/healthkit]
`, map[string]string{"althealth.go": "package althealth\n"})

	badEngineDir := writeFakePluginModule(t, `manifestVersion: 1
name: futurekit
module: example.com/futurekit
engine: ">=2.0.0"
api: 1
entries:
  runtime: example.com/futurekit
`, map[string]string{"future.go": "package futurekit\n"})

	badAPIDir := writeFakePluginModule(t, `manifestVersion: 1
name: v2kit
module: example.com/v2kit
engine: ">=0.3.0"
api: 99
entries:
  runtime: example.com/v2kit
`, map[string]string{"v2.go": "package v2kit\n"})

	dir := writePluginTestProject(t, "version: 2\nname: Clinic\nid: dev.example.clinic\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\n")

	mods := []goModule{
		{Path: "example.com/mygame", Main: true, Dir: dir},
		{Path: gameModule, Version: "v0.4.0"},
	}

	catalog := map[string]goModule{
		"example.com/healthkit": {Path: "example.com/healthkit", Version: "v0.2.0", Dir: healthDir},
		"example.com/medbay":    {Path: "example.com/medbay", Version: "v0.1.0", Dir: needsHealthDir},
		"example.com/althealth": {Path: "example.com/althealth", Version: "v0.1.0", Dir: conflictsHealthDir},
		"example.com/futurekit": {Path: "example.com/futurekit", Version: "v0.1.0", Dir: badEngineDir},
		"example.com/v2kit":     {Path: "example.com/v2kit", Version: "v0.1.0", Dir: badAPIDir},
	}

	addStub := func(a *app) *[]string {
		var gotSpecs []string
		a.goRun = stubPluginGo(&mods, func(spec string) error {
			gotSpecs = append(gotSpecs, spec)
			modPath, _, _ := strings.Cut(spec, "@")
			m, ok := catalog[modPath]
			if !ok {
				return errors.New("module not found")
			}
			// Simulate go get updating go.mod and module list.
			if !slices.ContainsFunc(mods, func(x goModule) bool { return x.Path == m.Path }) {
				mods = append(mods, m)
			}
			return nil
		})
		return &gotSpecs
	}

	// Rejects malformed or uninstall version queries before running go get.
	for _, badSpec := range []string{"example.com/healthkit@", "example.com/healthkit@none", "example.com/healthkit@v1@v2", "example.com/healthkit@v1 v2"} {
		a, _, stderr := newTestApp(t)
		addStub(a)
		if code := run([]string{"plugin", "-project", dir, "add", badSpec}, a); code != 2 {
			t.Fatalf("add %q: exit %d, want 2 (stderr=%q)", badSpec, code, stderr.String())
		}
	}

	// Refuses adding medbay before its required dependency healthkit is present.
	a, _, stderr := newTestApp(t)
	addStub(a)
	if code := run([]string{"plugin", "-project", dir, "add", "example.com/medbay@v0.1.0"}, a); code != 1 || !strings.Contains(stderr.String(), "requires example.com/healthkit") {
		t.Fatalf("add missing dep: exit %d, stderr=%q", code, stderr.String())
	}
	// Rollback removed medbay from mods snapshot manually for our fake slice.
	mods = mods[:2]

	// Refuses incompatible engine constraint.
	a, _, stderr = newTestApp(t)
	addStub(a)
	if code := run([]string{"plugin", "-project", dir, "add", "example.com/futurekit"}, a); code != 1 || !strings.Contains(stderr.String(), "engine-unsatisfied") {
		t.Fatalf("add bad engine: exit %d, stderr=%q", code, stderr.String())
	}
	mods = mods[:2]

	// Refuses incompatible API version.
	a, _, stderr = newTestApp(t)
	addStub(a)
	if code := run([]string{"plugin", "-project", dir, "add", "example.com/v2kit"}, a); code != 1 || !strings.Contains(stderr.String(), "api-mismatch") {
		t.Fatalf("add bad api: exit %d, stderr=%q", code, stderr.String())
	}
	mods = mods[:2]

	// Adds healthkit@v0.2.0 successfully and writes game.yaml + generated files.
	a, stdout, stderr := newTestApp(t)
	gotSpecs := addStub(a)
	if code := run([]string{"plugin", "-project", dir, "add", "example.com/healthkit@v0.2.0"}, a); code != 0 {
		t.Fatalf("add healthkit: exit %d, stderr=%q", code, stderr.String())
	}
	if !slices.Equal(*gotSpecs, []string{"example.com/healthkit@v0.2.0"}) {
		t.Errorf("go get specs = %v", *gotSpecs)
	}
	if !strings.Contains(stdout.String(), "added plugin healthkit") {
		t.Errorf("stdout = %q", stdout.String())
	}

	// Now medbay succeeds because healthkit v0.2.0 satisfies >=0.2.0.
	a, _, stderr = newTestApp(t)
	addStub(a)
	if code := run([]string{"plugin", "-project", dir, "add", "example.com/medbay"}, a); code != 0 {
		t.Fatalf("add medbay: exit %d, stderr=%q", code, stderr.String())
	}

	// Conflicting plugin is refused.
	a, _, stderr = newTestApp(t)
	addStub(a)
	if code := run([]string{"plugin", "-project", dir, "add", "example.com/althealth"}, a); code != 1 || !strings.Contains(stderr.String(), "conflicts with enabled plugin") {
		t.Fatalf("add conflicting: exit %d, stderr=%q", code, stderr.String())
	}

	// List prints name, module, version, and problems.
	a, stdout, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "-project", dir, "list"}, a); code != 0 {
		t.Fatalf("list: exit %d, stderr=%q", code, stderr.String())
	}
	listOut := stdout.String()
	for _, want := range []string{"NAME", "MODULE", "VERSION", "PROBLEMS", "healthkit", "example.com/healthkit", "v0.2.0", "medbay", "v0.1.0"} {
		if !strings.Contains(listOut, want) {
			t.Errorf("list output missing %q:\n%s", want, listOut)
		}
	}

	// List surfaces problems (missing from go.mod, api-mismatch, engine-unsatisfied).
	probYAML := `version: 2
name: Clinic
id: dev.example.clinic
appVersion: 0.1.0
window:
  width: 960
  height: 540
plugins:
  - name: local
    module: example.com/mygame
  - name: absent
    module: example.com/absent
  - name: futurekit
    module: example.com/futurekit
  - name: v2kit
    module: example.com/v2kit
`
	probDir := writePluginTestProject(t, probYAML)
	probMods := []goModule{
		{Path: "example.com/mygame", Main: true, Dir: probDir},
		{Path: gameModule, Version: "v0.4.0"},
		{Path: "example.com/futurekit", Version: "v0.1.0", Dir: badEngineDir},
		{Path: "example.com/v2kit", Replace: &goModule{Path: badAPIDir, Dir: badAPIDir}, Dir: badAPIDir},
	}
	a, stdout, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&probMods, nil)
	if code := run([]string{"plugin", "-project", probDir, "list"}, a); code != 0 {
		t.Fatalf("list problems: exit %d, stderr=%q", code, stderr.String())
	}
	for _, want := range []string{"(local)", "missing from go.mod", "engine-unsatisfied", "api-mismatch", "(devel)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("list problems missing %q:\n%s", want, stdout.String())
		}
	}

	// Refuses removing healthkit while medbay still requires it.
	a, _, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "-project", dir, "remove", "healthkit"}, a); code != 1 || !strings.Contains(stderr.String(), "still requires") {
		t.Fatalf("remove required dep healthkit: exit %d, stderr=%q", code, stderr.String())
	}

	// Remove medbay updates game.yaml and regenerates files.
	a, stdout, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "-project", dir, "remove", "medbay"}, a); code != 0 {
		t.Fatalf("remove medbay: exit %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "removed plugin medbay") {
		t.Errorf("remove stdout = %q", stdout.String())
	}
	if strings.Contains(readFile(t, dir, pluginsGenFile), "medbay") {
		t.Fatalf("plugins_gen.go still references removed plugin medbay:\n%s", readFile(t, dir, pluginsGenFile))
	}
}

func TestCheckReportsStaleGeneratedPluginFiles(t *testing.T) {
	healthDir := writeFakePluginModule(t, `manifestVersion: 1
name: healthkit
module: example.com/healthkit
engine: ">=0.3.0"
api: 1
entries:
  runtime: example.com/healthkit
`, map[string]string{"healthkit.go": "package healthkit\n"})

	dir := writePluginTestProject(t, `version: 2
name: CheckTest
id: dev.example.checktest
appVersion: 0.1.0
window:
  width: 640
  height: 360
plugins:
  - name: healthkit
    module: example.com/healthkit
`)
	mods := []goModule{
		{Path: "example.com/mygame", Main: true, Dir: dir},
		{Path: gameModule, Version: "v0.4.0"},
		{Path: "example.com/healthkit", Version: "v0.1.0", Dir: healthDir},
	}

	// Stale (missing) generated files cause `game check` to fail.
	a, _, stderr := newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"check", dir}, a); code != 1 || !strings.Contains(stderr.String(), "game plugin sync") {
		t.Fatalf("game check with missing generated files: exit %d, stderr=%q", code, stderr.String())
	}

	// Sync fixes it; `game check` now passes.
	a, _, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"plugin", "-project", dir, "sync"}, a); code != 0 {
		t.Fatalf("sync: exit %d, stderr=%q", code, stderr.String())
	}
	a, _, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("game check after sync: exit %d, stderr=%q", code, stderr.String())
	}

	// Turning the plugin off in game.yaml without re-syncing makes generated files stale.
	if err := os.WriteFile(filepath.Join(dir, project.FileName), []byte("version: 2\nname: CheckTest\nid: dev.example.checktest\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	a.goRun = stubPluginGo(&mods, nil)
	if code := run([]string{"check", dir}, a); code != 1 || !strings.Contains(stderr.String(), "out of date") {
		t.Fatalf("game check after disabling plugin without sync: exit %d, stderr=%q", code, stderr.String())
	}
}

func TestPluginSyncEndToEndCompilesWithRealLocalModule(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a project")
	}
	gameDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	// Create a real local plugin Go module with runtime and editor packages.
	pluginDir := filepath.Join(t.TempDir(), "healthkit")
	writeFiles(t, pluginDir, map[string]string{
		"go.mod": "module example.com/healthkit\n\ngo 1.27.0\n\nrequire github.com/nsgo-dev/nsgo-game v0.0.0\n\nreplace github.com/nsgo-dev/nsgo-game => " + filepath.ToSlash(gameDir) + "\n",
		"plugin.yaml": `manifestVersion: 1
name: healthkit
module: example.com/healthkit
engine: ">=0.1.0"
api: 1
entries:
  runtime: example.com/healthkit
  editor: example.com/healthkit/editor
`,
		"healthkit.go": `package healthkit

import "github.com/nsgo-dev/nsgo-game/pkg/gameplugin"

func Plugin() gameplugin.Plugin {
	return gameplugin.Plugin{
		Name:   "healthkit",
		Module: "example.com/healthkit",
		API:    gameplugin.APIVersion,
	}
}
`,
		"editor/editor.go": `package editor

import (
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
)

func Plugin() editor.Plugin {
	return editor.Plugin{
		Name:   "healthkit",
		Module: "example.com/healthkit",
		API:    gameplugin.APIVersion,
	}
}
`,
	})

	// Create a real game project requiring the plugin via replace.
	stubGo(t, nil)
	projDir := filepath.Join(t.TempDir(), "mygame")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"new", "-module", "example.com/mygame", projDir}, a); code != 0 {
		t.Fatalf("game new: exit %d: %s", code, stderr)
	}
	if code, _, stderr := runGenerate(t, projDir, "editor"); code != 0 {
		t.Fatalf("game generate editor: exit %d: %s", code, stderr)
	}

	env := append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -mod=mod"))
	goCmd := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
		}
		return string(out)
	}
	goCmd(projDir, "mod", "edit",
		"-replace="+gameModule+"="+gameDir,
		"-require=example.com/healthkit@v0.0.0",
		"-replace=example.com/healthkit="+pluginDir,
	)
	// game plugin sync runs go list -m -json all, which stats every module in the build graph (its go.mod and version info), and the template's go.mod may require versions this checkout's build never loads. A plain go mod download fetches only what the build needs, so download the whole graph; with a warm cache this reads only the cache.
	mergeGoSum(t, filepath.Join(projDir, "go.sum"), filepath.Join(gameDir, "go.sum"))
	download := exec.Command("go", "mod", "download", "all")
	download.Dir, download.Env = projDir, append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -mod=mod"))
	if out, err := download.CombinedOutput(); err != nil {
		t.Fatalf("go mod download all: %v\n%s", err, out)
	}

	// Enable healthkit in game.yaml and run `game plugin sync` using real go list.
	f, err := project.ReadFS(os.DirFS(projDir))
	if err != nil {
		t.Fatal(err)
	}
	f.Plugins = append(f.Plugins, project.Plugin{Name: "healthkit", Module: "example.com/healthkit"})
	encoded, err := project.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, project.FileName), encoded, 0o644); err != nil {
		t.Fatal(err)
	}

	a, _, stderr = newTestApp(t)
	a.goRun = func(d string, args []string, stdout, stderr io.Writer) error {
		cmd := exec.Command("go", args...)
		cmd.Dir, cmd.Env = d, env
		cmd.Stdout, cmd.Stderr = stdout, stderr
		return cmd.Run()
	}
	if code := run([]string{"plugin", "-project", projDir, "sync"}, a); code != 0 {
		t.Fatalf("plugin sync: exit %d: %s", code, stderr)
	}
	if code := run([]string{"plugin", "-project", projDir, "sync", "-check"}, a); code != 0 {
		t.Fatalf("plugin sync -check: exit %d: %s", code, stderr)
	}

	// Both the game build (referencing Plugins) and the gameeditor build (referencing editorPlugins) compile and vet cleanly!
	exe := filepath.Join(t.TempDir(), "editor")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	goCmd(projDir, "vet", ".")
	goCmd(projDir, "vet", "-tags", "gameeditor", ".")
	goCmd(projDir, "build", "-tags", "gameeditor", "-o", exe, ".")
}

func TestPluginCLIHandlesScriptPluginWithoutModule(t *testing.T) {
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Demo\nid: dev.example.demo\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nplugins:\n  - name: tidy\n"
	if err := os.WriteFile(filepath.Join(dir, project.FileName), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.27.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(dir, "editor", "plugins", "tidy")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "mod.yaml"), []byte("manifestVersion: 2\nid: dev.example.tidy\nname: Tidy\nversion: 1.2.3\ntarget: editor\nentry: plugin.ts\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.ts"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	// plugin list shows script plugin with version and no problems.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"plugin", "-project", dir, "list"}, a); code != 0 {
		t.Fatalf("plugin list exit %d: %s", code, stderr)
	}
	if out := stdout.String(); !strings.Contains(out, "tidy") || !strings.Contains(out, "(script)") || !strings.Contains(out, "1.2.3") || strings.Contains(out, "missing from go.mod") {
		t.Fatalf("plugin list output:\n%s", out)
	}

	// game check does not require generated plugin files for a project with only script plugins.
	if probs := checkPluginSyncForProject(a, dir); len(probs) != 0 {
		t.Fatalf("checkPluginSyncForProject = %v, want nil", probs)
	}

	// plugin sync skips script plugins (no Go imports generated for them).
	a, _, stderr = newTestApp(t)
	if code := run([]string{"plugin", "-project", dir, "sync"}, a); code != 0 {
		t.Fatalf("plugin sync exit %d: %s", code, stderr)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "plugins_gen.go")); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(data), "tidy") {
		t.Fatalf("plugins_gen.go referenced script plugin tidy:\n%s", data)
	}

	// plugin remove removes the script plugin entry from game.yaml cleanly.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"plugin", "-project", dir, "remove", "tidy"}, a); code != 0 {
		t.Fatalf("plugin remove exit %d: %s", code, stderr)
	}
	f, err := project.ReadFS(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Plugins) != 0 {
		t.Fatalf("plugins after remove = %+v, want empty", f.Plugins)
	}
}
