package gamewidget

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

type filterTestCustom struct {
	events    []PointerEvent
	focusable bool
}

func (f *filterTestCustom) Measure(MeasureContext) core.Size {
	return core.Size{Width: 40, Height: 40}
}
func (f *filterTestCustom) Draw(*core.Drawing, core.Bounds, WidgetState, *Theme) {}
func (f *filterTestCustom) Focusable() bool                                      { return f.focusable }
func (f *filterTestCustom) OnPointer(ev PointerEvent) bool {
	f.events = append(f.events, ev)
	return false
}

func TestScreenPointerFilterBuildAndHitSemantics(t *testing.T) {
	passCustom := &filterTestCustom{}
	ignoreCustom := &filterTestCustom{focusable: true}
	stopCustom := &filterTestCustom{}

	doc := &ScreenDoc{Version: 1, DesignWidth: 200, DesignHeight: 100, Nodes: []ScreenNodeDoc{
		{ID: "stop", Type: NodeContainer, PointerFilter: "stop", Width: 40, Height: 40},
		{ID: "pass", Type: NodeContainer, PointerFilter: "pass", Width: 40, Height: 40, Offset: &ScreenOffsetDoc{X: 50}},
		{ID: "ignore", Type: NodeContainer, PointerFilter: "ignore", Width: 40, Height: 40, Offset: &ScreenOffsetDoc{X: 100}},
		{ID: "pass_custom", Type: NodeCustom, Kind: "pass", PointerFilter: "pass", Width: 40, Height: 40, Offset: &ScreenOffsetDoc{X: 150}},
		{ID: "ignore_custom", Type: NodeCustom, Kind: "ignore", PointerFilter: "ignore", Width: 40, Height: 40, Offset: &ScreenOffsetDoc{Y: 50}},
		{ID: "stop_custom", Type: NodeCustom, Kind: "stop", PointerFilter: "stop", Width: 40, Height: 40, Offset: &ScreenOffsetDoc{X: 50, Y: 50}},
	}}
	built, err := BuildScreen(doc, ScreenBuildOptions{
		Custom: map[string]func(ScreenNodeDoc) CustomWidget{
			"pass":   func(ScreenNodeDoc) CustomWidget { return passCustom },
			"ignore": func(ScreenNodeDoc) CustomWidget { return ignoreCustom },
			"stop":   func(ScreenNodeDoc) CustomWidget { return stopCustom },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	built.Root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 100}})
	if got := built.Widget("pass").(*ScreenCanvas).PointerFilter; got != PointerPass {
		t.Fatalf("pass filter = %v", got)
	}

	// stop container consumes pointer.
	if !built.Root.OnPointerDown(core.Point{X: 10, Y: 10}) {
		t.Fatal("stop container did not consume pointer")
	}
	// pass container reports a HitTest hit, but lets OnPointerDown propagate to the world.
	if built.Root.HitTest(core.Point{X: 60, Y: 10}) != built.Widget("pass") {
		t.Fatal("pass container did not report HitTest hit")
	}
	if built.Root.OnPointerDown(core.Point{X: 60, Y: 10}) {
		t.Fatal("pass container should not consume pointer")
	}
	// ignore container neither hits nor consumes.
	if built.Root.HitTest(core.Point{X: 110, Y: 10}) != nil {
		t.Fatal("ignore container reported a HitTest hit")
	}
	if built.Root.OnPointerDown(core.Point{X: 110, Y: 10}) {
		t.Fatal("ignore container consumed a pointer")
	}
	// pass custom notifies its PointerHandler without consuming.
	if built.Root.OnPointerDown(core.Point{X: 160, Y: 10}) {
		t.Fatal("pass custom should not consume pointer")
	}
	if len(passCustom.events) != 1 || passCustom.events[0].Kind != PointerDown {
		t.Fatalf("pass custom events = %+v, want 1 PointerDown", passCustom.events)
	}
	// ignore custom is skipped completely even when focusable/CustomWidget.
	if built.Root.HitTest(core.Point{X: 10, Y: 60}) != nil {
		t.Fatal("ignore custom reported a HitTest hit")
	}
	if built.Root.OnPointerDown(core.Point{X: 10, Y: 60}) {
		t.Fatal("ignore custom consumed a pointer")
	}
	if len(ignoreCustom.events) != 0 {
		t.Fatalf("ignore custom received events: %+v", ignoreCustom.events)
	}
	// stop custom consumes pointer even when non-focusable and OnPointer returns false.
	if !built.Root.OnPointerDown(core.Point{X: 60, Y: 60}) {
		t.Fatal("stop custom did not consume pointer")
	}
	// disabled custom with pointerFilter must not hit-test.
	sc := built.Widget("stop_custom").(*Custom)
	sc.Disabled = true
	if built.Root.HitTest(core.Point{X: 60, Y: 60}) != nil {
		t.Fatal("disabled custom widget must not hit-test")
	}
	// NaN/Inf points must not hit-test.
	if built.Root.HitTest(core.Point{X: core.Points(math.NaN()), Y: 10}) != nil {
		t.Fatal("NaN point must not hit-test")
	}
}

func TestPointerPassPropagatesToUnderlyingWidgetsAndLayers(t *testing.T) {
	underClicks := 0
	underBtn := &Button{Text: "Under", Width: 80, Height: 40, OnClick: func() { underClicks++ }}
	passProbe := &filterTestCustom{}
	passOverlay := &Custom{Impl: passProbe, PointerFilter: PointerPass, Width: 80, Height: 40}
	ignoreProbe := &filterTestCustom{}
	ignoreOverlay := &Custom{Impl: ignoreProbe, PointerFilter: PointerIgnore, Width: 80, Height: 40}

	stack := &Panel{Width: 80, Height: 40, Child: underBtn}
	canvas := &ScreenCanvas{
		Width:  80,
		Height: 40,
		Items: []AnchoredItem{
			{Widget: stack, Anchor: AnchorTopLeft},
			{Widget: passOverlay, Anchor: AnchorTopLeft},
			{Widget: ignoreOverlay, Anchor: AnchorTopLeft},
		},
	}
	root := NewRoot(canvas)
	root.Layout(core.Bounds{Size: core.Size{Width: 80, Height: 40}})

	pt := core.Point{X: 20, Y: 20}
	if !root.OnPointerDown(pt) || !root.OnPointerUp(pt) {
		t.Fatal("underlying button did not receive pass-through click")
	}
	if underClicks != 1 {
		t.Fatalf("underClicks = %d, want 1", underClicks)
	}
	if len(ignoreProbe.events) != 0 {
		t.Fatalf("ignore overlay received events: %+v", ignoreProbe.events)
	}
	if len(passProbe.events) != 2 || passProbe.events[0].Kind != PointerDown || passProbe.events[1].Kind != PointerUp {
		t.Fatalf("pass overlay events = %+v, want Down then Up", passProbe.events)
	}

	// Across Layers: pass container on non-modal overlay lets base layer button receive pointer.
	baseClicks := 0
	baseRoot := NewRoot(&Button{Text: "Base", Width: 80, Height: 40, OnClick: func() { baseClicks++ }})
	overlayRoot := NewRoot(&Panel{Width: 80, Height: 40, PointerFilter: PointerPass})
	layers := NewLayers(baseRoot)
	layers.Push(overlayRoot, LayerOptions{Modal: false})
	layers.Layout(core.Bounds{Size: core.Size{Width: 80, Height: 40}})
	if !layers.OnPointerMove(pt) || !layers.OnPointerDown(pt) || !layers.OnPointerUp(pt) {
		t.Fatal("base layer button did not receive click through pass overlay")
	}
	if baseClicks != 1 {
		t.Fatalf("baseClicks = %d, want 1", baseClicks)
	}
}

func TestScreenPointerFilterRejectsUnknownValue(t *testing.T) {
	for _, bad := range []string{"bubble", "   ", "PASS"} {
		doc := &ScreenDoc{Version: 1, DesignWidth: 100, DesignHeight: 100, Nodes: []ScreenNodeDoc{{ID: "bad", Type: NodeContainer, PointerFilter: bad}}}
		if _, err := BuildScreen(doc, ScreenBuildOptions{}); err == nil {
			t.Fatalf("BuildScreen accepted invalid pointerFilter %q", bad)
		}
	}
}
