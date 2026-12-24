package scene_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestManagerViewResolutionScale(t *testing.T) {
	const w, h = 40, 30
	draws := 0
	make2D := func(c core.Color) *scene.Controller {
		return &scene.Controller{Draw: func(d *core.Drawing, _ float64) {
			draws++
			d.SetFillColor(c).FillRect(0, 0, w, h)
		}}
	}
	for _, reactive := range []bool{false, true} {
		name := "fixed"
		if reactive {
			name = "reactive"
		}
		t.Run(name, func(t *testing.T) {
			var mgr *scene.Manager
			var scale *core.Signal[float32]
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = scene.NewManager(cx)
				mgr.Switch(make2D(core.RGB(0xff0000)), nil)
				opts := scene.HostOptions{
					StageTestID:      "stage",
					TransitionTestID: "transition-overlay",
					Style:            core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					Children:         []core.Node{core.Canvas{TestID: "hud", Style: core.Style{Width: core.Pt(4), Height: core.Pt(4)}, Draw: func(d *core.Drawing, _ core.Size) { d.FillRect(0, 0, 4, 4) }}},
				}
				if reactive {
					scale = core.NewSignal(cx, float32(0.5))
					opts.ResolutionScaleFunc = scale.Get
					opts.SamplingFunc = func() core.ImageSampling { return core.ImageSamplingNearest }
				} else {
					opts.ResolutionScale = 0.5
					opts.Sampling = core.ImageSamplingNearest
				}
				return mgr.View(opts)
			}, nsgotest.Size(w, h), nsgotest.ManualFrames())

			check := func(when string, d *core.Drawing, resolution float32, sampling core.ImageSampling) {
				t.Helper()
				if d == nil || d.Resolution != resolution || d.Upscale != sampling {
					t.Errorf("%s: drawing %+v, want resolution %v and sampling %v", when, d, resolution, sampling)
				}
			}
			sceneCanvas := func() *core.Drawing {
				t.Helper()
				canvases := findCanvasChildren(app.Find("id:stage"), "transition-overlay")
				if len(canvases) == 0 {
					t.Fatal("no scene canvas")
				}
				return canvases[0].Drawing
			}
			check("scene", sceneCanvas(), 0.5, core.ImageSamplingNearest)
			check("child", app.Find("id:hud").Drawing, 0, 0)
			if reactive {
				before := draws
				app.Post(func() { scale.Set(0.25) })
				app.Settle()
				check("scene after the signal changed", sceneCanvas(), 0.25, core.ImageSamplingNearest)
				if draws != before {
					t.Errorf("the scale change drew the scene %d more times, want the recorded drawing played again", draws-before)
				}
				app.Post(func() { scale.Set(0.5) })
				app.Settle()
			}

			app.Post(func() { mgr.Switch(make2D(core.RGB(0x0000ff)), scene.Slide(200*time.Millisecond, scene.DirectionLeft)) })
			app.Settle()
			app.Advance(100 * time.Millisecond)
			overlay := app.Find("id:transition-overlay")
			if !mgr.Transitioning() || len(overlay.Ops) == 0 {
				t.Fatal("the transition is not drawing on its overlay")
			}
			check("transition overlay", overlay.Drawing, 0.5, core.ImageSamplingNearest)
		})
	}
}
