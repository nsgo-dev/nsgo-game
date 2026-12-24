package scene_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// hiddenFromAccessibility reports whether v or one of its ancestors hides it from assistive technology, which every backend maps from ElementsHidden (aria-hidden on the web).
func hiddenFromAccessibility(v *nsgotest.View) bool {
	for p := v; p != nil; p = p.Parent {
		if p.Props.ElementsHidden {
			return true
		}
	}
	return false
}

func startA11yHost(t *testing.T, opts scene.HostOptions, setup func(mgr *scene.Manager)) (*nsgotest.App, *scene.Manager, *input.Actions) {
	t.Helper()
	var (
		mgr     *scene.Manager
		actions *input.Actions
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		actions = input.NewActions()
		actions.Bind("tap", input.TouchRegion(core.Bounds{Size: core.Size{Width: edgeSize, Height: edgeSize}}))
		mgr = scene.NewManager(cx)
		mgr.Actions = actions
		setup(mgr)
		opts.TestID = "host"
		opts.StageTestID = "stage"
		opts.TransitionTestID = "transition-overlay"
		opts.Style = core.Style{Width: core.Pt(edgeSize), Height: core.Pt(edgeSize)}
		opts.Children = []core.Node{
			core.View{TestID: "hud", Label: "Score 3", Accessible: true, Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: core.Pt(8), Height: core.Pt(8)}},
		}
		return mgr.View(opts)
	}, nsgotest.Size(edgeSize, edgeSize), nsgotest.ManualFrames())
	return app, mgr, actions
}

func TestManagerViewCanvasElementsHiddenHidesHostCanvases(t *testing.T) {
	mixed := &scene.Controller{
		Transparent: true,
		View: func(*core.Scope) core.Node {
			return core.View{TestID: "scene-native", Label: "Pause", Accessible: true, Style: core.Style{Width: core.Pt(8), Height: core.Pt(8)}}
		},
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(edgeNewColor).FillRect(0, 0, 4, 4)
		},
	}
	app, mgr, actions := startA11yHost(t, scene.HostOptions{CanvasElementsHidden: true}, func(mgr *scene.Manager) {
		mgr.Switch(fill2D(edgeOldColor), nil)
		mgr.Push(mixed)
	})

	checkCanvases := func(when string, want int, accessible ...string) {
		t.Helper()
		canvases := findCanvasChildren(app.Find("id:stage"))
		if len(canvases) != want {
			t.Fatalf("%s: host canvases = %d, want %d", when, len(canvases), want)
		}
		// Each canvas hides itself with core.Canvas.ElementsHidden rather than through a wrapping view.
		for _, c := range canvases {
			if !c.Props.ElementsHidden {
				t.Errorf("%s: canvas %q is exposed to assistive technology", when, c.Props.TestID)
			}
		}
		if !app.Find("id:transition-overlay").Props.ElementsHidden {
			t.Errorf("%s: transition overlay is exposed to assistive technology", when)
		}
		for _, id := range append([]string{"id:hud"}, accessible...) {
			if hiddenFromAccessibility(app.Find(id)) {
				t.Errorf("%s: %s is hidden from assistive technology, want it accessible", when, id)
			}
		}
	}
	// The base 2D scene, the mixed scene's canvas and the transition overlay.
	checkCanvases("mounted", 3, "id:scene-native")

	// A scene canvas mounted mid-transition is hidden as well.
	app.Post(func() { mgr.Switch(fill2D(edgeNewColor), scene.Fade(400*time.Millisecond, core.RGB(0x000000))) })
	app.Settle()
	app.Advance(100 * time.Millisecond)
	if !mgr.Transitioning() {
		t.Fatal("fade ended early")
	}
	checkCanvases("mid-transition", 4, "id:scene-native")

	app.Advance(400 * time.Millisecond)
	if mgr.Transitioning() {
		t.Fatal("fade did not finish")
	}
	checkCanvases("after transition", 2)

	// Hiding the canvases leaves the stage's pointer input as it was.
	app.PressAt("id:host", core.Point{X: edgeSize / 2, Y: edgeSize / 2})
	pressed := false
	app.Post(func() {
		actions.Step()
		pressed = actions.JustPressed("tap")
	})
	app.Settle()
	if !pressed {
		t.Fatal("tap on a hidden scene canvas did not reach Manager.Actions")
	}
}

func TestManagerViewSceneCanvasAccessibleByDefault(t *testing.T) {
	app, _, _ := startA11yHost(t, scene.HostOptions{}, func(mgr *scene.Manager) {
		mgr.Switch(fill2D(edgeOldColor), nil)
	})

	canvases := findCanvasChildren(app.Find("id:stage"), "transition-overlay")
	if len(canvases) != 1 {
		t.Fatalf("scene canvases = %d, want 1", len(canvases))
	}
	if hiddenFromAccessibility(canvases[0]) {
		t.Error("scene canvas is hidden from assistive technology without CanvasElementsHidden")
	}
	if canvases[0].Props.Role != core.RoleImage {
		t.Errorf("scene canvas role = %v, want core.RoleImage", canvases[0].Props.Role)
	}
	// The transition overlay only ever repeats the scenes' pixels, so it is never an element.
	if !app.Find("id:transition-overlay").Props.ElementsHidden {
		t.Error("transition overlay is exposed to assistive technology without CanvasElementsHidden")
	}
	if hiddenFromAccessibility(app.Find("id:hud")) {
		t.Error("HostOptions.Children are hidden from assistive technology")
	}
}
