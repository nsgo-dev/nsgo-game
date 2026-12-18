package editor_test

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/godebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestDebugGameRunSpecAndAddress checks the Debug run mode: it passes -debug to game dev, parses Delve's listen announcement out of the game's stderr into GameDebugAddress, and re-announces it for each rebuild.
func TestDebugGameRunSpecAndAddress(t *testing.T) {
	dir := writeRunnableFixtureProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	var specs []editor.RunGameSpec
	ed.RunGameCommand = func(spec editor.RunGameSpec, stdout, stderr io.Writer) (editor.GameProcess, error) {
		specs = append(specs, spec)
		proc := newFakeGameProcess()
		_, _ = io.WriteString(stderr, "API server listening at: 127.0.0.1:41001\n")
		return proc, nil
	}

	if err := ed.DebugGame(); err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 {
		t.Fatalf("%d runs, want 1", len(specs))
	}
	if want := []string{"tool", "game", "dev", "-debug"}; !slices.Equal(specs[0].Args, want) {
		t.Fatalf("args = %v, want %v", specs[0].Args, want)
	}

	waitForCondition(t, 5*time.Second, "Delve address parsed", func() bool {
		return ed.GameDebugAddress() == "127.0.0.1:41001"
	})

	// The address is announced in the Output panel for the IDE to attach to.
	waitForCondition(t, 5*time.Second, "Delve announcement in Output", func() bool {
		for _, entry := range ed.OutputEntries() {
			if strings.Contains(entry.Text, "Delve is listening at 127.0.0.1:41001") {
				return true
			}
		}
		return false
	})

	cfg := ed.DebugAttachConfig()
	for _, want := range []string{`"name": "Attach to game"`, `"port": 41001`, `"debugAdapter": "dlv-dap"`} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("DebugAttachConfig missing %s:\n%s", want, cfg)
		}
	}

	// A non-debug run never reports an address.
	if err := ed.StopGame(); err != nil {
		t.Fatal(err)
	}
	if got := ed.GameDebugAddress(); got != "" {
		t.Fatalf("GameDebugAddress after stop = %q, want empty", got)
	}
	ed.RunGameCommand = func(spec editor.RunGameSpec, stdout, stderr io.Writer) (editor.GameProcess, error) {
		specs = append(specs, spec)
		_, _ = io.WriteString(stderr, "API server listening at: 127.0.0.1:41002\n")
		return newFakeGameProcess(), nil
	}
	if err := ed.RunGame(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := ed.GameDebugAddress(); got != "" {
		t.Fatalf("GameDebugAddress for a non-debug run = %q, want empty", got)
	}
	if slices.Contains(specs[1].Args, "-debug") {
		t.Fatalf("non-debug run args = %v", specs[1].Args)
	}
	if err := ed.StopGame(); err != nil {
		t.Fatal(err)
	}
}

// TestDebugAttachConfigCopyAndVSCodeLaunchFile checks CopyDebugAttachConfig and WriteVSCodeDebugConfig against a running debug session.
func TestDebugAttachConfigCopyAndVSCodeLaunchFile(t *testing.T) {
	dir := writeRunnableFixtureProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	// Without a debug session both actions refuse.
	if err := ed.CopyDebugAttachConfig(); err == nil {
		t.Fatal("CopyDebugAttachConfig without a debug session must fail")
	}
	if err := ed.WriteVSCodeDebugConfig(); err == nil {
		t.Fatal("WriteVSCodeDebugConfig without a debug session must fail")
	}

	var copied string
	ed.WriteClipboard = func(text string) { copied = text }
	ed.RunGameCommand = func(spec editor.RunGameSpec, stdout, stderr io.Writer) (editor.GameProcess, error) {
		_, _ = io.WriteString(stderr, "API server listening at: 127.0.0.1:42345\n")
		return newFakeGameProcess(), nil
	}
	if err := ed.DebugGame(); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 5*time.Second, "Delve address parsed", func() bool {
		return ed.GameDebugAddress() == "127.0.0.1:42345"
	})

	if err := ed.CopyDebugAttachConfig(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(copied, `"port": 42345`) {
		t.Fatalf("copied config = %q", copied)
	}

	if err := ed.WriteVSCodeDebugConfig(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".vscode", "launch.json"))
	if err != nil {
		t.Fatal(err)
	}
	var launch struct {
		Version        string           `json:"version"`
		Configurations []map[string]any `json:"configurations"`
	}
	if err := json.Unmarshal(data, &launch); err != nil {
		t.Fatalf("launch.json does not parse: %v", err)
	}
	if len(launch.Configurations) != 1 || launch.Configurations[0]["name"] != godebug.AttachConfigName {
		t.Fatalf("launch.json configurations = %v", launch.Configurations)
	}
	if launch.Configurations[0]["port"] != float64(42345) {
		t.Fatalf("attach port = %v, want 42345", launch.Configurations[0]["port"])
	}
	if err := ed.StopGame(); err != nil {
		t.Fatal(err)
	}
}

// TestOutputPanelGoFileLineOpensInExternalEditor checks that a file:line entry naming a Go file opens in the external editor at that line instead of only being selected in the file browser.
func TestOutputPanelGoFileLineOpensInExternalEditor(t *testing.T) {
	dir := writeRunnableFixtureProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	type opened struct {
		file string
		line int
	}
	var got []opened
	ed.OnOpenSourceFile = func(file string, line int) error {
		got = append(got, opened{file, line})
		return nil
	}

	// A project-relative Go path resolves inside the project.
	if err := ed.OpenOutputEntry(editor.OutputEntry{Text: "panic: boom\n\tmain.go:12 +0x4c"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].file != filepath.Join(dir, "main.go") || got[0].line != 12 {
		t.Fatalf("opened = %+v, want %s:12", got, filepath.Join(dir, "main.go"))
	}
	if ed.Status != "Opened main.go:12" {
		t.Fatalf("Status = %q", ed.Status)
	}

	// An absolute path outside the project, as a dependency frame in a stack trace prints it, opens as it is.
	outside := filepath.Join(t.TempDir(), "dep.go")
	if err := ed.OpenOutputEntry(editor.OutputEntry{Text: "\t" + filepath.ToSlash(outside) + ":88"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].file != outside || got[1].line != 88 {
		t.Fatalf("opened = %+v, want %s:88", got, outside)
	}

	// A non-Go file still selects in the file browser.
	if err := ed.OpenOutputEntry(editor.OutputEntry{Text: "game.yaml:2: bad value"}); err != nil {
		t.Fatal(err)
	}
	if ed.SelectedFile != "game.yaml" {
		t.Fatalf("SelectedFile = %q, want game.yaml", ed.SelectedFile)
	}
	if len(got) != 2 {
		t.Fatalf("a non-Go file opened externally: %+v", got)
	}
}

// TestDebugGameCommandAndToolbar checks the Debug Game command's registration, shortcut and toolbar button.
func TestDebugGameCommandAndToolbar(t *testing.T) {
	dir := writeRunnableFixtureProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	var specs []editor.RunGameSpec
	ed.RunGameCommand = func(spec editor.RunGameSpec, stdout, stderr io.Writer) (editor.GameProcess, error) {
		specs = append(specs, spec)
		_, _ = io.WriteString(stderr, "API server listening at: 127.0.0.1:43001\n")
		return newFakeGameProcess(), nil
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	if !app.Exists("id:toolbar-debug") {
		t.Fatal("no toolbar-debug button")
	}

	// The command starts a debug run, and its shortcut is mod+shift+d (F6 stays with focus-region cycling).
	runEditorCommand(t, app, ed, editor.CmdDebugGame)
	if len(specs) != 1 || !slices.Contains(specs[0].Args, "-debug") {
		t.Fatalf("debug run specs = %+v", specs)
	}
	waitForCondition(t, 5*time.Second, "Delve address parsed", func() bool {
		return ed.GameDebugAddress() == "127.0.0.1:43001"
	})
	app.Settle()

	// The status bar shows the Delve address while the debug run is up.
	statusText := allText(app.Find("id:editor-status"))
	if !strings.Contains(statusText, "127.0.0.1:43001") {
		t.Fatalf("status bar missing the Delve address:\n%s", statusText)
	}

	found := false
	for _, cmd := range ed.Commands() {
		if cmd.ID == editor.CmdDebugGame {
			found = true
			if cmd.Shortcut != "mod+shift+d" {
				t.Fatalf("CmdDebugGame shortcut = %q, want mod+shift+d", cmd.Shortcut)
			}
		}
	}
	if !found {
		t.Fatal("CmdDebugGame is not registered")
	}

	// The toolbar shows the Debug button, disabled while the game runs.
	app.Settle()
	if !app.Exists("id:toolbar-debug") {
		t.Fatal("toolbar-debug must stay visible while the game runs")
	}
	if !app.Find("id:toolbar-debug").Props.Disabled {
		t.Fatal("toolbar-debug must be disabled while the game runs")
	}

	if err := ed.StopGame(); err != nil {
		t.Fatal(err)
	}
}
