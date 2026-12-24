package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestReleaseSessionRecordsFrameSummary(t *testing.T) {
	var game *caveRun
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWithHook(cx, func(g *caveRun) { game = g })
	}, caveRunTestMediaOptions())
	app.Advance(time.Second)
	if got := game.Session.Summary(); got.Version != 1 || got.Frames == 0 {
		t.Fatalf("session summary=%+v", got)
	}
}

// TestGameCanvasDrawsTwoPixelsPerGamePixel checks the game canvas draws each virtual pixel with canvasPixelsPerGamePixel canvas pixels per side, stretched to the screen to the nearest pixel, follows the window's size, and leaves the touch controls at the screen's density.
func TestGameCanvasDrawsTwoPixelsPerGamePixel(t *testing.T) {
	phoneSafe := core.Edges{Left: 47, Right: 47, Bottom: 21}
	for _, tc := range []struct {
		name          string
		width, height float32
		env           core.Environment
		// perGamePixel is the canvas pixels per virtual pixel per side.
		perGamePixel float32
	}{
		{name: "retina_desktop_960x540", width: 960, height: 540, env: core.Environment{Idiom: core.IdiomDesktop, PixelRatio: 2}, perGamePixel: canvasPixelsPerGamePixel},
		{name: "landscape_phone_844x390", width: 844, height: 390, env: core.Environment{Idiom: core.IdiomPhone, PixelRatio: 3, SafeArea: phoneSafe}, perGamePixel: canvasPixelsPerGamePixel},
		// A 1x screen at 1.25 points per virtual pixel has fewer pixels than two per virtual pixel, so the canvas keeps the screen's density.
		{name: "small_1x_window_400x225", width: 400, height: 225, env: core.Environment{Idiom: core.IdiomDesktop, PixelRatio: 1}, perGamePixel: 1.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, g := startCaveRun(t, nsgotest.Size(core.Points(tc.width), core.Points(tc.height)), nsgotest.Environment(tc.env))
			startPlaying(t, app, g)

			size := g.currentViewSize()
			pl := g.effectiveViewport(size).Layout(size)
			scale := max(pl.ScaleX, pl.ScaleY)
			if got := app.CanvasScale("id:game-canvas") * scale; !(math.Abs(float64(got-tc.perGamePixel)) <= 0.01) {
				t.Fatalf("game canvas draws %v pixels per virtual pixel at scale %v, want %v", got, scale, tc.perGamePixel)
			}
			if got := app.Find("id:game-canvas").CanvasSampling; got != core.ImageSamplingNearest {
				t.Fatalf("game canvas sampling = %v, want ImageSamplingNearest", got)
			}
			if got := app.CanvasScale("id:touch-canvas"); got != tc.env.PixelRatio {
				t.Fatalf("touch canvas draws %v pixels per point, want the screen's %v", got, tc.env.PixelRatio)
			}
		})
	}

	t.Run("follows_window_size", func(t *testing.T) {
		app, g := startCaveRun(t, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, PixelRatio: 2}))
		startPlaying(t, app, g)
		app.Resize(1920, 1080)
		app.Advance(2 * testFrame)
		// 1920x1080 holds the 320x180 canvas six times over: 12 device pixels per virtual pixel, drawn with 2.
		if got, want := app.CanvasScale("id:game-canvas"), float32(canvasPixelsPerGamePixel)/6; !(math.Abs(float64(got-want)) <= 0.001) {
			t.Fatalf("game canvas draws %v pixels per point at 1920x1080, want %v", got, want)
		}
	})
}

// TestTouchControlsDrawOnTheirOwnCanvas checks the on-screen controls draw on the touch canvas, not the reduced-resolution game canvas, and that touches still reach them through it.
func TestTouchControlsDrawOnTheirOwnCanvas(t *testing.T) {
	app, g := startCaveRun(t, nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, PixelRatio: 3}))
	startPlaying(t, app, g)
	if len(app.Find("id:touch-canvas").Ops) == 0 {
		t.Fatal("the touch canvas drew nothing while playing")
	}
	if !app.Exists("id:touch-jump") {
		t.Fatal("expected the jump control while playing")
	}
	finger := app.Touch("id:game-view", centerOf(controlFrame(t, g, "jump")))
	app.Advance(2 * testFrame)
	if !(g.level.playerBody.VY < 0) {
		t.Fatalf("a touch on the jump button through the touch canvas did not start a jump: VY=%v", g.level.playerBody.VY)
	}
	finger.Lift()

	// Paused, the controls are gone from the touch canvas.
	app.Press("id:pause-btn")
	app.Advance(2 * testFrame)
	if app.Exists("id:touch-jump") {
		t.Fatal("the touch controls still show while paused")
	}
}

// TestTouchCanvasSkipsIdleRedraws checks that touch-canvas stays idle across steady-state frames and redraws when the d-pad, jump button, idle fade, or pause state changes.
func TestTouchCanvasSkipsIdleRedraws(t *testing.T) {
	app, g := startCaveRun(t, nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, PixelRatio: 3}))
	startPlaying(t, app, g)
	app.Advance(2 * testFrame)

	beforeIdle := g.touchDraws
	// Advance 30 idle frames (0.5 s, well before the 4 s idleAfter fade): touch-canvas must not redraw.
	for range 30 {
		app.Advance(testFrame)
	}
	if g.touchDraws != beforeIdle {
		t.Fatalf("touch-canvas redrew %d times across 30 idle frames, want 0", g.touchDraws-beforeIdle)
	}

	// Pressing and releasing the d-pad must redraw touch-canvas.
	dpad := controlFrame(t, g, "move")
	rightEdge := core.Point{X: dpad.Origin.X + dpad.Size.Width*0.8, Y: dpad.Origin.Y + dpad.Size.Height*0.5}
	beforeMove := g.touchDraws
	moveFinger := app.Touch("id:game-view", rightEdge)
	app.Advance(2 * testFrame)
	if g.touchDraws <= beforeMove {
		t.Fatal("pressing the d-pad did not redraw touch-canvas")
	}
	afterMove := g.touchDraws
	moveFinger.Lift()
	app.Advance(2 * testFrame)
	if g.touchDraws <= afterMove {
		t.Fatal("releasing the d-pad did not redraw touch-canvas")
	}

	// Pressing and releasing the jump button must redraw touch-canvas.
	beforeJump := g.touchDraws
	jumpFinger := app.Touch("id:game-view", centerOf(controlFrame(t, g, "jump")))
	app.Advance(2 * testFrame)
	if g.touchDraws <= beforeJump {
		t.Fatal("pressing the jump button did not redraw touch-canvas")
	}
	afterJump := g.touchDraws
	jumpFinger.Lift()
	app.Advance(2 * testFrame)
	if g.touchDraws <= afterJump {
		t.Fatal("releasing the jump button did not redraw touch-canvas")
	}

	// After idleAfter (4 s) + fade duration, the fade must have redrawn and then settled to 0 idle redraws again.
	beforeFade := g.touchDraws
	for range 270 {
		app.Advance(testFrame)
	}
	if g.touchDraws <= beforeFade {
		t.Fatal("idle alpha fade did not redraw touch-canvas")
	}
	afterFade := g.touchDraws
	for range 30 {
		app.Advance(testFrame)
	}
	if g.touchDraws != afterFade {
		t.Fatalf("touch-canvas redrew %d times across 30 post-fade idle frames, want 0", g.touchDraws-afterFade)
	}
}

// TestLevelTilemapBatchesWithDrawAtlas checks that Cave Run enables tilemap atlas batching so a full frame emits batched DrawAtlas calls instead of hundreds of per-tile DrawImage calls.
func TestLevelTilemapBatchesWithDrawAtlas(t *testing.T) {
	l, d, vp := newSwarmLevel(t)
	if !l.tm.AtlasBatching() {
		t.Fatal("expected level tilemap to enable AtlasBatching")
	}
	d.Ops = d.Ops[:0]
	l.draw(d, 0.5, vp)
	var atlasOps, imageOps int
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawAtlas:
			atlasOps++
		case core.DrawImage:
			imageOps++
		}
	}
	if atlasOps == 0 {
		t.Fatal("expected batched DrawAtlas ops in level drawing")
	}
	if imageOps > 20 {
		t.Fatalf("level drawing emitted %d individual DrawImage ops, want <= 20 with tilemap atlas batching enabled", imageOps)
	}
}
