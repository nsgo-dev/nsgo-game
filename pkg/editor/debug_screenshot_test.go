package editor_test

import (
	"io"
	"os"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo" // link the test host so -target macos runs windowed and Screenshot captures pixels
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// debugShotFixture stages the runnable fixture project at a fixed neutral path
// so screenshots show no machine-specific directory.
func debugShotFixture(t *testing.T) string {
	t.Helper()
	dir := "/tmp/demo-game"
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	writeFixtureFiles(t, dir, map[string]string{
		"go.mod":             "module example.com/runfixture\n\ngo 1.24\n\ntool example.com/runfixture/cmd/game\n",
		"cmd/game/main.go":   fixtureGameDevToolSource,
		project.FileName:     fixtureProjectYAML,
		project.NSGoFileName: fixtureNSGoYAML,
		"art/actors.json":    fixtureAtlasJSON,
		"scenes/room.scene.yaml": `version: 2
name: Room
layers:
  - name: actors
    objects:
      - id: hero
        sprite:
          atlas: actors
          frame: hero
`,
		"scenes/other.scene.yaml": fixtureCleanOtherScene,
	}, map[string][]byte{
		"art/actors.png": encodeTestPNG(t, 32, 16),
	})
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// TestDebugGameScreenshots captures the Debug toolbar button and the status bar's
// Delve address for the #1437 PR. Not committed; screenshots only exist under
// nsgo test -target macos.
func TestDebugGameScreenshots(t *testing.T) {
	dir := debugShotFixture(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	ed.RunGameCommand = func(spec editor.RunGameSpec, stdout, stderr io.Writer) (editor.GameProcess, error) {
		_, _ = io.WriteString(stderr, "API server listening at: 127.0.0.1:41001\n")
		_, _ = io.WriteString(stdout, "panic: boom\n\n\tmain.go:12 +0x4c\n")
		return newFakeGameProcess(), nil
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Settle()
	app.Screenshot("debug-1437/toolbar-after")

	runEditorCommand(t, app, ed, editor.CmdDebugGame)
	waitForCondition(t, 5*time.Second, "Delve address parsed", func() bool {
		return ed.GameDebugAddress() == "127.0.0.1:41001"
	})
	app.Post(func() { ed.SetOutputPanelOpen(true) })
	app.Settle()
	app.Screenshot("debug-1437/debug-session")
}
