package editor_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBottomDockDefaultSavedSizeExpandsForProfiler(t *testing.T) {
	layoutPath := filepath.Join(t.TempDir(), "layout.yaml")
	// Simulate a saved layout.yaml whose bottom dock still has the default 140 pt height.
	raw := `version: 1
center:
  axis: horizontal
  sizes: [0, 380]
  children:
    - panels: [viewport]
    - panels: [inspector]
left:
  size: 232
  root:
    panels: [scene_tree]
bottom:
  size: 140
  root:
    panels: [problems]
`
	if err := os.WriteFile(layoutPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	ed.LayoutPath = layoutPath
	if err := ed.LoadLayout(); err != nil {
		t.Fatalf("LoadLayout: %v", err)
	}
	ed.SetProfilerOpen(true)
	lay := ed.DockLayout()
	if lay.Bottom == nil || lay.Bottom.Closed {
		t.Fatalf("expected open bottom dock when Profiler opens, got %+v", lay.Bottom)
	}
	if !(lay.Bottom.Size >= 300) {
		t.Fatalf("bottom dock size with Profiler open = %v, want >= 300 (not stuck at default 140)", lay.Bottom.Size)
	}
}

func TestProfilerPanelScrollsWhenDockIsShort(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	ed.SetProfilerOpen(true)

	// Mount inside full EditorView with a manually resized short 160 pt bottom dock so dockedStyle is active.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 760), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	lay := ed.DockLayout()
	if lay.Bottom == nil {
		t.Fatal("expected bottom dock with Profiler open")
	}
	lay.Bottom.Size = 160
	app.Post(func() { ed.SetDockLayout(lay) })
	app.Settle()

	scroll := app.Find("id:profiler-body-scroll")
	if scroll == nil {
		t.Fatal("expected profiler-body-scroll ScrollView to mount")
	}
	if h := scroll.Bounds().Size.Height; !(h > 0) || !(h <= 160) {
		t.Fatalf("profiler-body-scroll viewport height = %v, want bounded inside 160 pt dock", h)
	}
	chart := app.Find("id:profiler-chart")
	if chart == nil {
		t.Fatal("expected profiler-chart to mount inside profiler-body-scroll")
	}
	if h := chart.Bounds().Size.Height; !(h >= 100) {
		t.Fatalf("profiler-chart height = %v inside short dock, want >= 100 so scrolling reveals the full chart", h)
	}
}
