package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestProbeToolbarDebug(t *testing.T) {
	dir := writeRunnableFixtureProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	t.Logf("toolbar-run exists: %v", app.Exists("id:toolbar-run"))
	t.Logf("toolbar-debug exists: %v", app.Exists("id:toolbar-debug"))
	app.Settle()
	t.Logf("after settle toolbar-run: %v", app.Exists("id:toolbar-run"))
	t.Logf("after settle toolbar-debug: %v", app.Exists("id:toolbar-debug"))
}
