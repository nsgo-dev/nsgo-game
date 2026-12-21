//go:build nsgo_noshader

package scene_test

import (
	"image/color"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDissolveAndShaderTransitionNoShaderFallback(t *testing.T) {
	const w, h = 24, 16
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	drawOld := solidDraw(core.RGB(0xff0000), w, h)
	drawNew := solidDraw(core.RGB(0x0000ff), w, h)
	size := core.Size{Width: w, Height: h}

	for _, tc := range []struct {
		name string
		tr   *scene.Transition
	}{
		{"Dissolve", scene.Dissolve(200*time.Millisecond, nil, 0.2)},
		{"ShaderTransition", scene.ShaderTransition(200*time.Millisecond, nil, nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d0 := core.NewDrawing(nil)
			tc.tr.Draw(d0, size, 0, drawOld, drawNew)
			assertPixelNear(t, renderTransitionDrawing(t, d0, w, h), 12, 8, red, 2, "p=0")

			dMid := core.NewDrawing(nil)
			tc.tr.Draw(dMid, size, 0.5, drawOld, drawNew)
			midPx := renderTransitionDrawing(t, dMid, w, h).RGBAAt(12, 8)
			if midPx.R < 50 || midPx.B < 100 {
				t.Errorf("%s noshader fallback at p=0.5 = %v, want crossfade blend", tc.name, midPx)
			}

			d1 := core.NewDrawing(nil)
			tc.tr.Draw(d1, size, 1, drawOld, drawNew)
			assertPixelNear(t, renderTransitionDrawing(t, d1, w, h), 12, 8, blue, 2, "p=1")

			// Verify Manager.View also completes cleanly under nsgo_noshader.
			var mgr *scene.Manager
			oldC := &scene.Controller{Draw: func(d *core.Drawing, _ float64) { drawOld(d) }}
			newC := &scene.Controller{Draw: func(d *core.Drawing, _ float64) { drawNew(d) }}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = scene.NewManager(cx)
				mgr.Switch(oldC, nil)
				return mgr.View(scene.HostOptions{
					StageTestID:      "stage",
					TransitionTestID: "transition-overlay",
					Style:            core.Style{Width: core.Pt(w), Height: core.Pt(h)},
				})
			}, nsgotest.Size(w, h), nsgotest.ManualFrames())

			app.Post(func() { mgr.Switch(newC, tc.tr) })
			app.Settle()
			app.Advance(100 * time.Millisecond)
			if !mgr.Transitioning() || len(app.Find("id:transition-overlay").Ops) == 0 {
				t.Fatalf("%s Manager.View noshader mid-transition failed", tc.name)
			}
			app.Advance(120 * time.Millisecond)
			if mgr.Transitioning() || mgr.Current() != newC {
				t.Fatalf("%s Manager.View noshader did not complete", tc.name)
			}
		})
	}
}
