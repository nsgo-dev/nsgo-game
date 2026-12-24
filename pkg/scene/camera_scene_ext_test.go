package scene_test

import (
	"cmp"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestParallaxLayersFactorsOffsetsAndDefaults(t *testing.T) {
	cam := &tilemap.Camera{
		X:         100,
		Y:         80,
		Zoom:      2,
		Width:     400,
		Height:    200,
		ShakeSeed: 11,
	}
	cam.Shake(10, 200*time.Millisecond)
	shake := cam.ShakeOffset()
	cx := cam.X + float32(shake.X)
	cy := cam.Y + float32(shake.Y)

	mkSprite := func(x, y float32) *sprite.Batch {
		sp := sprite.NewSprite(testAtlas.Frames["hero"])
		sp.X, sp.Y = x, y
		return &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sp}}
	}

	b0 := mkSprite(10, 10)
	bHalf := mkSprite(20, 20)
	bOne := mkSprite(30, 30)
	bDefault := mkSprite(35, 35)
	bFore := mkSprite(40, 40)

	// 0.0 factor via NewParallaxLayer (fixed against camera translation).
	l0 := scene.NewParallaxLayer("sky", 0, 0, 0)
	l0.AddBatch(b0)

	// 0.5 X, 0.25 Y factor with static OffsetX/OffsetY.
	lHalf := scene.NewLayer("hills", scene.SpaceWorld, 1)
	lHalf.ParallaxX = 0.5
	lHalf.ParallaxY = 0.25
	lHalf.OffsetX = 12
	lHalf.OffsetY = -8
	lHalf.AddBatch(bHalf)

	// 1.0 factor via NewLayer default.
	lOne := scene.NewLayer("world", scene.SpaceWorld, 2)
	lOne.AddBatch(bOne)

	// Struct literal with zero ParallaxX/ParallaxY defaults to 1.0 (backwards-compatible).
	lDefault := &scene.Layer{
		Name:    "literal-world",
		Space:   scene.SpaceWorld,
		Visible: true,
		Order:   3,
	}
	lDefault.AddBatch(bDefault)

	// 1.5 foreground factor via SetParallax on struct literal.
	lFore := &scene.Layer{
		Name:    "foreground",
		Space:   scene.SpaceWorld,
		Visible: true,
		Order:   4,
	}
	lFore.SetParallax(1.5, 1.5)
	lFore.AddBatch(bFore)

	sc := scene.NewScene(cam)
	sc.AddLayer(l0)
	sc.AddLayer(lHalf)
	sc.AddLayer(lOne)
	sc.AddLayer(lDefault)
	sc.AddLayer(lFore)

	app := nsgotest.Start(t, func(cxScope *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "scene",
				Style:  core.Style{Width: core.Pt(400), Height: core.Pt(200)},
				Draw:   func(d *core.Drawing, _ core.Size) { sc.Draw(d) },
			},
			core.Canvas{
				TestID: "hand",
				Style:  core.Style{Width: core.Pt(400), Height: core.Pt(200)},
				Draw: func(d *core.Drawing, _ core.Size) {
					// 0.0 parallax: center + scale, no camera position translate.
					d.Save()
					d.Translate(200, 100)
					d.Scale(2, 2)
					b0.Draw(d)
					d.Restore()

					// 0.5 X, 0.25 Y + Offset(12, -8): translate -(cx*0.5 - 12), -(cy*0.25 - (-8)).
					d.Save()
					d.Translate(200, 100)
					d.Scale(2, 2)
					d.Translate(-(cx*0.5 - 12), -(cy*0.25 + 8))
					bHalf.Draw(d)
					d.Restore()

					// 1.0 parallax (NewLayer default).
					d.Save()
					d.Translate(200, 100)
					d.Scale(2, 2)
					d.Translate(-cx, -cy)
					bOne.Draw(d)
					d.Restore()

					// 1.0 parallax (struct literal default).
					d.Save()
					d.Translate(200, 100)
					d.Scale(2, 2)
					d.Translate(-cx, -cy)
					bDefault.Draw(d)
					d.Restore()

					// 1.5 parallax (foreground).
					d.Save()
					d.Translate(200, 100)
					d.Scale(2, 2)
					d.Translate(-(cx * 1.5), -(cy * 1.5))
					bFore.Draw(d)
					d.Restore()
				},
			},
		}}
	})

	sameOps(t, app.Find("scene").Drawing, app.Find("hand").Drawing)

	// Setting ParallaxX/ParallaxY to 0 on a NewLayer pins it to 0.0 (does not snap back to 1.0).
	pinned := scene.NewLayer("pinned", scene.SpaceWorld, 0)
	pinned.ParallaxX = 0
	pinned.ParallaxY = 0
	pinned.AddBatch(b0)
	scPinned := scene.NewScene(&tilemap.Camera{X: 250, Y: -120, Zoom: 1, Width: 200, Height: 100})
	scPinned.AddLayer(pinned)

	app2 := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "got",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { scPinned.Draw(d) },
			},
			core.Canvas{
				TestID: "want",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					d.Save()
					d.Translate(100, 50)
					b0.Draw(d)
					d.Restore()
				},
			},
		}}
	})
	sameOps(t, app2.Find("got").Drawing, app2.Find("want").Drawing)
}

func TestParallaxHitTestMatchesTransform(t *testing.T) {
	cam := &tilemap.Camera{
		X:      200,
		Y:      100,
		Zoom:   2,
		Width:  400,
		Height: 200,
	}

	// Sprite sits at layer (100, 25), size 16x16 centered at origin (8, 8).
	// On a layer with ParallaxX=0.5, ParallaxY=0.25, OffsetX=10, OffsetY=5:
	// effective cam = (200*0.5 - 10, 100*0.25 - 5) = (90, 20).
	// Sprite center (100, 25) is at (+10, +5) relative to effective cam,
	// so at zoom=2 in 400x200 view it appears at view (200 + 20, 100 + 10) = (220, 110).
	cloud := sprite.NewSprite(testAtlas.Frames["hero"])
	cloud.X, cloud.Y = 100, 25
	cloud.OriginX, cloud.OriginY = 8, 8
	cloudBatch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&cloud}}

	layer := scene.NewParallaxLayer("clouds", 0, 0.5, 0.25)
	layer.OffsetX = 10
	layer.OffsetY = 5
	layer.AddBatch(cloudBatch)

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	// Hit at exact parallax-projected view point (220, 110).
	hit, ok := sc.HitTest(core.Point{X: 220, Y: 110})
	if !ok || hit.Sprite != &cloud || hit.Layer != layer {
		t.Fatalf("HitTest(220, 110) = %+v, %v; want cloud", hit, ok)
	}
	if !(math.Abs(float64(hit.Point.X-100)) <= 1e-3) || !(math.Abs(float64(hit.Point.Y-25)) <= 1e-3) {
		t.Fatalf("hit.Point = %+v, want (100, 25)", hit.Point)
	}

	// Un-parallaxed world position (100, 25) -> cam.WorldToView = (0, 50) must NOT hit!
	if miss, ok := sc.HitTest(cam.WorldToView(core.Point{X: 100, Y: 25})); ok {
		t.Fatalf("un-parallaxed point unexpectedly hit %+v", miss)
	}
}

func TestRepeatingParallaxTilesCoverViewportAndHitTest(t *testing.T) {
	// Camera at X=260, Y=0, Width=200, Height=100, Zoom=1.
	// With ParallaxX=0.5, effective cam X = 130 -> visible X = [30, 230].
	// With RepeatX=true, RepeatWidth=100 -> tiles col 0 ([0..100)), col 1 ([100..200)), col 2 ([200..300)) cover [30, 230].
	cam := &tilemap.Camera{
		X:      260,
		Y:      50,
		Zoom:   1,
		Width:  200,
		Height: 100,
	}

	cloud := sprite.NewSprite(testAtlas.Frames["hero"])
	cloud.X, cloud.Y = 20, 40 // spans [20..36, 40..56] within each 100-wide period
	batch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&cloud}}

	layer := scene.NewParallaxLayer("sky", 0, 0.5, 1.0)
	layer.RepeatX = true
	layer.RepeatWidth = 100
	layer.AddBatch(batch)

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "scene",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { sc.Draw(d) },
			},
			core.Canvas{
				TestID: "hand",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					d.Save()
					d.Translate(100, 50)
					d.Translate(-130, -50)
					// col 0 (tx = 0): no extra Save/Translate
					batch.Draw(d)
					// col 1 (tx = 100)
					d.Save()
					d.Translate(100, 0)
					batch.Draw(d)
					d.Restore()
					// col 2 (tx = 200)
					d.Save()
					d.Translate(200, 0)
					batch.Draw(d)
					d.Restore()
					d.Restore()
				},
			},
		}}
	})

	sameOps(t, app.Find("scene").Drawing, app.Find("hand").Drawing)

	// HitTest against the repeated copy in col 1 (layer X = 120..136, Y = 40..56):
	// Under pcam (X=130, Y=50, W=200, H=100), layer (128, 48) maps to view (98, 48).
	hit, ok := sc.HitTest(core.Point{X: 98, Y: 48})
	if !ok || hit.Sprite != &cloud {
		t.Fatalf("HitTest on col 1 repeated cloud = %+v, %v; want cloud", hit, ok)
	}
	if !(math.Abs(float64(hit.Point.X-28)) <= 1e-3) || !(math.Abs(float64(hit.Point.Y-48)) <= 1e-3) {
		t.Fatalf("repeated hit local point = %+v, want (28, 48)", hit.Point)
	}

	// HitTest against col 2 (layer X = 220..236, Y = 40..56): layer (224, 48) maps to view (194, 48).
	if hit2, ok := sc.HitTest(core.Point{X: 194, Y: 48}); !ok || hit2.Sprite != &cloud {
		t.Fatalf("HitTest on col 2 repeated cloud = %+v, %v; want cloud", hit2, ok)
	}

	// Empty gap between repeated clouds (layer X = 160 -> view X = 130) misses!
	if miss, ok := sc.HitTest(core.Point{X: 130, Y: 48}); ok {
		t.Fatalf("gap between repeated clouds unexpectedly hit %+v", miss)
	}

	// Verify 2D repeating (both RepeatX and RepeatY) covers negative and positive indices cleanly.
	cam2 := &tilemap.Camera{X: 0, Y: 0, Zoom: 1, Width: 100, Height: 100} // visible [-50..50] x [-50..50]
	l2d := scene.NewParallaxLayer("stars", 0, 1, 1)
	l2d.RepeatX, l2d.RepeatWidth = true, 60  // cols -1, 0
	l2d.RepeatY, l2d.RepeatHeight = true, 60 // rows -1, 0 -> 2x2 = 4 draws
	l2d.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.FillRect(5, 5, 4, 4)
	}))
	sc2 := scene.NewScene(cam2)
	sc2.AddLayer(l2d)

	app2 := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "grid-got",
				Style:  core.Style{Width: core.Pt(100), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { sc2.Draw(d) },
			},
			core.Canvas{
				TestID: "grid-want",
				Style:  core.Style{Width: core.Pt(100), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					d.Save()
					d.Translate(50, 50)
					// row -1, col -1 (-60, -60)
					d.Save().Translate(-60, -60).Save().FillRect(5, 5, 4, 4).Restore().Restore()
					// row -1, col 0 (0, -60)
					d.Save().Translate(0, -60).Save().FillRect(5, 5, 4, 4).Restore().Restore()
					// row 0, col -1 (-60, 0)
					d.Save().Translate(-60, 0).Save().FillRect(5, 5, 4, 4).Restore().Restore()
					// row 0, col 0 (0, 0)
					d.Save().FillRect(5, 5, 4, 4).Restore()
					d.Restore()
				},
			},
		}}
	})
	sameOps(t, app2.Find("grid-got").Drawing, app2.Find("grid-want").Drawing)
}

func TestSplitScreenVerticalHorizontalQuadDrawAndDividers(t *testing.T) {
	origCam := &tilemap.Camera{X: 999, Y: 999, Zoom: 1, Width: 200, Height: 100}
	hero := sprite.NewSprite(testAtlas.Frames["hero"])
	hero.X, hero.Y = 50, 50
	batch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&hero}}

	worldLayer := scene.NewLayer("world", scene.SpaceWorld, 0)
	worldLayer.AddBatch(batch)
	sc := scene.NewScene(origCam)
	sc.AddLayer(worldLayer)

	dividerColor := core.RGB(0xFFFFFF)
	hudColor := core.RGB(0x00FF00)

	// 1. VerticalSplit with independent cameras, per-player HUD, and divider line.
	leftCam := &tilemap.Camera{X: 50, Y: 50, Zoom: 1}
	rightCam := &tilemap.Camera{X: 120, Y: 30, Zoom: 2}
	vSplit := scene.VerticalSplit(core.Size{Width: 200, Height: 100}, leftCam, rightCam)
	vSplit.DividerWidth = 4
	vSplit.DividerColor = dividerColor
	vSplit.Viewports[0].DrawHUD = func(d *core.Drawing, sz core.Size) {
		d.SetFillColor(hudColor).FillRect(2, 2, float32(sz.Width)-4, 8)
	}

	// 2. HorizontalSplit with divider line.
	topCam := &tilemap.Camera{X: 10, Y: 20, Zoom: 1}
	bottomCam := &tilemap.Camera{X: 80, Y: 90, Zoom: 1.5}
	hSplit := scene.HorizontalSplit(core.Size{Width: 200, Height: 100}, topCam, bottomCam)
	hSplit.DividerWidth = 2
	hSplit.DividerColor = dividerColor

	// 3. QuadSplit with 4 cameras and merged vertical + horizontal divider lines.
	quadCams := [4]*tilemap.Camera{
		{X: 0, Y: 0, Zoom: 1},
		{X: 50, Y: 0, Zoom: 1},
		{X: 0, Y: 50, Zoom: 1},
		{X: 50, Y: 50, Zoom: 2},
	}
	qSplit := scene.QuadSplit(core.Size{Width: 200, Height: 100}, quadCams)
	qSplit.DividerWidth = 2
	qSplit.DividerColor = dividerColor

	app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "v-got",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { vSplit.Draw(d, sc) },
			},
			core.Canvas{
				TestID: "v-want",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					// Left viewport: clip (0,0,100,100), cam centered at (50,50), zoom 1, pos (50,50)
					d.Save()
					d.BeginPath().Rect(0, 0, 100, 100).Clip().BeginPath()
					d.Save()
					d.Translate(50, 50)
					d.Translate(-50, -50)
					batch.Draw(d)
					d.Restore()
					d.Save()
					d.SetFillColor(hudColor).FillRect(2, 2, 96, 8)
					d.Restore()
					d.Restore()

					// Right viewport: clip (100,0,100,100), translate (100,0), cam centered at (50,50), zoom 2, pos (120,30)
					d.Save()
					d.BeginPath().Rect(100, 0, 100, 100).Clip().BeginPath()
					d.Translate(100, 0)
					d.Save()
					d.Translate(50, 50)
					d.Scale(2, 2)
					d.Translate(-120, -30)
					batch.Draw(d)
					d.Restore()
					d.Restore()

					// Vertical divider centered on x=100, width 4.
					d.Save()
					d.SetFillColor(dividerColor)
					d.FillRect(98, 0, 4, 100)
					d.Restore()
				},
			},
			core.Canvas{
				TestID: "h-got",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { hSplit.Draw(d, sc) },
			},
			core.Canvas{
				TestID: "h-want",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					// Top viewport: (0,0,200,50)
					d.Save()
					d.BeginPath().Rect(0, 0, 200, 50).Clip().BeginPath()
					d.Save()
					d.Translate(100, 25)
					d.Translate(-10, -20)
					batch.Draw(d)
					d.Restore()
					d.Restore()

					// Bottom viewport: (0,50,200,50)
					d.Save()
					d.BeginPath().Rect(0, 50, 200, 50).Clip().BeginPath()
					d.Translate(0, 50)
					d.Save()
					d.Translate(100, 25)
					d.Scale(1.5, 1.5)
					d.Translate(-80, -90)
					batch.Draw(d)
					d.Restore()
					d.Restore()

					// Horizontal divider centered on y=50, width 2.
					d.Save()
					d.SetFillColor(dividerColor)
					d.FillRect(0, 49, 200, 2)
					d.Restore()
				},
			},
			core.Canvas{
				TestID: "q-got",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { qSplit.Draw(d, sc) },
			},
			core.Canvas{
				TestID: "q-want",
				Style:  core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					origins := [4][2]float32{{0, 0}, {100, 0}, {0, 50}, {100, 50}}
					for i, o := range origins {
						d.Save()
						d.BeginPath().Rect(o[0], o[1], 100, 50).Clip().BeginPath()
						if o[0] != 0 || o[1] != 0 {
							d.Translate(o[0], o[1])
						}
						d.Save()
						d.Translate(50, 25)
						if quadCams[i].Zoom != 1 {
							d.Scale(quadCams[i].Zoom, quadCams[i].Zoom)
						}
						if quadCams[i].X != 0 || quadCams[i].Y != 0 {
							d.Translate(-quadCams[i].X, -quadCams[i].Y)
						}
						batch.Draw(d)
						d.Restore()
						d.Restore()
					}
					d.Save()
					d.SetFillColor(dividerColor)
					d.FillRect(99, 0, 2, 100)
					d.FillRect(0, 49, 200, 2)
					d.Restore()
				},
			},
		}}
	})

	sameOps(t, app.Find("v-got").Drawing, app.Find("v-want").Drawing)
	sameOps(t, app.Find("h-got").Drawing, app.Find("h-want").Drawing)
	sameOps(t, app.Find("q-got").Drawing, app.Find("q-want").Drawing)

	if sc.Camera != origCam {
		t.Fatalf("SplitScreen.Draw did not restore sc.Camera: got %p, want %p", sc.Camera, origCam)
	}
}

func TestSplitScreenHitTestAndInputRouting(t *testing.T) {
	origCam := &tilemap.Camera{X: -500, Y: -500}

	// Place 4 distinct targets far apart in world space, one centered in each QuadSplit camera!
	var targets [4]sprite.Sprite
	centers := [4]core.Point{
		{X: 0, Y: 0},
		{X: 500, Y: 0},
		{X: 0, Y: 500},
		{X: 500, Y: 500},
	}
	sprites := make([]*sprite.Sprite, 4)
	for i := range targets {
		targets[i] = sprite.NewSprite(testAtlas.Frames["hero"])
		targets[i].X = float32(centers[i].X)
		targets[i].Y = float32(centers[i].Y)
		targets[i].OriginX, targets[i].OriginY = 8, 8
		sprites[i] = &targets[i]
	}

	batch := &sprite.Batch{Atlas: testAtlas, Sprites: sprites}
	layer := scene.NewLayer("actors", scene.SpaceWorld, 0)
	layer.AddBatch(batch)
	sc := scene.NewScene(origCam)
	sc.AddLayer(layer)

	var cams [4]*tilemap.Camera
	for i := range cams {
		cams[i] = &tilemap.Camera{
			X:    float32(centers[i].X),
			Y:    float32(centers[i].Y),
			Zoom: 1,
		}
	}
	// Make bottom-right zoomed 2x to verify per-viewport zoom during HitTest!
	cams[3].Zoom = 2

	quad := scene.QuadSplit(core.Size{Width: 200, Height: 100}, cams)

	// Center of each quadrant in parent 200x100 view:
	quadViewCenters := [4]core.Point{
		{X: 50, Y: 25},
		{X: 150, Y: 25},
		{X: 50, Y: 75},
		{X: 150, Y: 75},
	}

	for i, vp := range quadViewCenters {
		vi, hit, ok := quad.HitTest(sc, vp)
		if !ok || vi != i || hit.Sprite != &targets[i] {
			t.Fatalf("quad %d HitTest(%+v) = (vi=%d, hit=%+v, ok=%v), want sprite %d", i, vp, vi, hit, ok, i)
		}
		if hit.ViewPoint != vp {
			t.Fatalf("quad %d hit.ViewPoint = %+v, want %+v", i, hit.ViewPoint, vp)
		}
		if hit.Point != centers[i] {
			t.Fatalf("quad %d hit.Point = %+v, want %+v", i, hit.Point, centers[i])
		}
	}

	// Zoom 2x check on quadrant 3: sprite half-width is 8 world pts = 16 view pts -> offset +12 view pts hits!
	// On quadrant 0 (zoom 1x), offset +12 view pts is outside 8-pt half-width -> misses!
	if vi, hit, ok := quad.HitTest(sc, core.Point{X: 162, Y: 75}); !ok || vi != 3 || hit.Sprite != &targets[3] {
		t.Fatalf("quad 3 zoomed edge hit = (vi=%d, hit=%+v, ok=%v), want sprite 3", vi, hit, ok)
	}
	if vi, hit, ok := quad.HitTest(sc, core.Point{X: 62, Y: 25}); ok || vi != 0 || hit != nil {
		t.Fatalf("quad 0 outside sprite = (vi=%d, hit=%+v, ok=%v), want (0, nil, false)", vi, hit, ok)
	}

	// Point outside all viewports returns (-1, nil, false).
	if vi, hit, ok := quad.HitTest(sc, core.Point{X: 250, Y: 25}); ok || vi != -1 || hit != nil {
		t.Fatalf("outside SplitScreen = (vi=%d, hit=%+v, ok=%v), want (-1, nil, false)", vi, hit, ok)
	}

	if sc.Camera != origCam {
		t.Fatalf("SplitScreen.HitTest did not restore sc.Camera")
	}

	// DispatchPress & DispatchTouch via nsgotest on VerticalSplit!
	vSplit := scene.VerticalSplit(core.Size{Width: 200, Height: 100}, cams[0], cams[1])
	var pressed []int
	sc.SetSpriteHit(&targets[0], scene.HitOptions{
		OnPress: func(_ scene.HitResult, _ core.PressEvent) { pressed = append(pressed, 0) },
	})
	sc.SetSpriteHit(&targets[1], scene.HitOptions{
		OnPress: func(_ scene.HitResult, _ core.PressEvent) { pressed = append(pressed, 1) },
	})

	app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID:  "split",
				Style:   core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				OnPress: func(ev core.PressEvent) { vSplit.DispatchPress(sc, ev) },
				Draw:    func(d *core.Drawing, _ core.Size) { vSplit.Draw(d, sc) },
			},
			core.View{
				TestID:  "touch",
				Style:   core.Style{Width: core.Pt(200), Height: core.Pt(100)},
				OnTouch: func(ev core.TouchEvent) { vSplit.DispatchTouch(sc, ev) },
			},
		}}
	})

	// Left half center (50, 50) hits target 0; right half center (150, 50) hits target 1.
	app.PressAt("split", core.Point{X: 50, Y: 50})
	app.PressAt("split", core.Point{X: 150, Y: 50})
	f := app.Touch("touch", core.Point{X: 150, Y: 50})
	f.Lift()

	wantPressed := []int{0, 1, 1}
	if !reflect.DeepEqual(pressed, wantPressed) {
		t.Fatalf("split dispatch pressed = %v, want %v", pressed, wantPressed)
	}
}

func TestDepthSortYOrderInterleavingAndHitTest(t *testing.T) {
	// Overlapping sprites at X=10, Y=100 (front), Y=92 (back), Y=96 (mid) — all Z=0,
	// plus a high-Z sprite at Y=20 (Z=1, must still draw AFTER Z=0 sprites!).
	back := sprite.NewSprite(testAtlas.Frames["hero"])
	back.X, back.Y, back.Z = 10, 92, 0 // covers [10..26, 92..108]

	front := sprite.NewSprite(testAtlas.Frames["hero"])
	front.X, front.Y, front.Z = 10, 100, 0 // covers [10..26, 100..116]

	mid := sprite.NewSprite(testAtlas.Frames["hero"])
	mid.X, mid.Y, mid.Z = 10, 96, 0 // covers [10..26, 96..112]

	overlay := sprite.NewSprite(testAtlas.Frames["coin"])
	overlay.X, overlay.Y, overlay.Z = 10, 20, 1 // Z=1 draws after all Z=0 even though Y=20 is smallest

	// Deliberately unsorted slice order: front, overlay, back, mid.
	batch := &sprite.Batch{
		Atlas:   testAtlas,
		Sprites: []*sprite.Sprite{&front, &overlay, &back, &mid},
	}
	origOrder := append([]*sprite.Sprite(nil), batch.Sprites...)

	layer := scene.NewLayer("actors", scene.SpaceScreen, 0)
	layer.DepthSort = scene.SortY
	layer.AddBatch(batch)

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	// Expected draw order: back (Z=0, Y=92), mid (Z=0, Y=96), front (Z=0, Y=100), overlay (Z=1, Y=20).
	expectedBatch := &sprite.Batch{
		Atlas:   testAtlas,
		Sprites: []*sprite.Sprite{&back, &mid, &front, &overlay},
	}

	app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "got",
				Style:  core.Style{Width: core.Pt(100), Height: core.Pt(150)},
				Draw:   func(d *core.Drawing, _ core.Size) { sc.Draw(d) },
			},
			core.Canvas{
				TestID: "want",
				Style:  core.Style{Width: core.Pt(100), Height: core.Pt(150)},
				Draw:   func(d *core.Drawing, _ core.Size) { expectedBatch.Draw(d) },
			},
		}}
	})

	// The layer draws its Y-sorted sprites one at a time and the batch draws them in one DrawAtlas: the same images in the same places.
	gametest.AssertSameImages(t, app.Find("got").Drawing, app.Find("want").Drawing)

	// Verify batch.Sprites slice was NOT mutated.
	if !reflect.DeepEqual(batch.Sprites, origOrder) {
		t.Fatal("SortY Draw mutated Batch.Sprites slice order")
	}

	// Overlap point (15, 104) lies inside back ([92..108]), mid ([96..112]), and front ([100..116]).
	// Front (Y=100, drawn last) MUST win HitTest!
	top, ok := sc.HitTest(core.Point{X: 15, Y: 104})
	if !ok || top.Sprite != &front {
		t.Fatalf("HitTest on Y-sorted overlap = %+v, %v; want front (Y=100)", top, ok)
	}
	all := sc.HitTestAll(core.Point{X: 15, Y: 104})
	if len(all) != 3 || all[0].Sprite != &front || all[1].Sprite != &mid || all[2].Sprite != &back {
		t.Fatalf("HitTestAll on Y-sorted overlap = [%v, %v, %v], want [front, mid, back]",
			all[0].Sprite, all[1].Sprite, all[2].Sprite)
	}

	// Flip to SortNone: slice order [front, back, mid] is preserved (Z=0 ties keep slice order -> mid is drawn last!).
	layer.DepthSort = scene.SortNone
	topNone, ok := sc.HitTest(core.Point{X: 15, Y: 104})
	if !ok || topNone.Sprite != &mid {
		t.Fatalf("HitTest under SortNone = %+v, %v; want mid (last in slice)", topNone, ok)
	}
}

func TestDepthSortInterleavesBatchesAndDrawables(t *testing.T) {
	red := core.RGB(0xFF0000)
	blue := core.RGB(0x0000FF)

	sTop := sprite.NewSprite(testAtlas.Frames["hero"])
	sTop.X, sTop.Y = 20, 20
	sBot := sprite.NewSprite(testAtlas.Frames["hero"])
	sBot.X, sBot.Y = 20, 60
	batchA := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sBot, &sTop}}

	sMid := sprite.NewSprite(testAtlas.Frames["coin"])
	sMid.X, sMid.Y = 20, 40
	batchB := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sMid}}

	d1 := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(red).FillRect(20, 30, 16, 16)
	})
	d1.Y = 30
	d1.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 20, Y: 30}, Size: core.Size{Width: 16, Height: 16}})

	d2 := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(blue).FillRect(20, 50, 16, 16)
	})
	d2.Y = 50
	d2.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 20, Y: 50}, Size: core.Size{Width: 16, Height: 16}})

	layer := scene.NewLayer("mixed", scene.SpaceScreen, 0)
	layer.DepthSort = scene.SortY
	layer.AddBatch(batchA)
	layer.AddDrawable(d2)
	layer.AddBatch(batchB)
	layer.AddDrawable(d1)

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	// Expected painter's order: sTop(20) -> d1(30) -> sMid(40) -> d2(50) -> sBot(60).
	app := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "got",
				Style:  core.Style{Width: core.Pt(100), Height: core.Pt(100)},
				Draw:   func(d *core.Drawing, _ core.Size) { sc.Draw(d) },
			},
			core.Canvas{
				TestID: "want",
				Style:  core.Style{Width: core.Pt(100), Height: core.Pt(100)},
				Draw: func(d *core.Drawing, _ core.Size) {
					(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sTop}}).Draw(d)
					d.Save().SetFillColor(red).FillRect(20, 30, 16, 16).Restore()
					(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sMid}}).Draw(d)
					d.Save().SetFillColor(blue).FillRect(20, 50, 16, 16).Restore()
					(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sBot}}).Draw(d)
				},
			},
		}}
	})
	sameOps(t, app.Find("got").Drawing, app.Find("want").Drawing)

	// At (24, 42): overlaps d1 ([30..46]) and sMid ([40..56]). sMid (Y=40) draws AFTER d1 (Y=30), so sMid wins!
	if hit, ok := sc.HitTest(core.Point{X: 24, Y: 42}); !ok || hit.Sprite != &sMid {
		t.Fatalf("HitTest(24, 42) = %+v, %v; want sMid over d1", hit, ok)
	}
	// At (24, 52): overlaps sMid ([40..56]) and d2 ([50..66]). d2 (Y=50) draws AFTER sMid (Y=40), so d2 wins!
	if hit, ok := sc.HitTest(core.Point{X: 24, Y: 52}); !ok || hit.Drawable != d2 {
		t.Fatalf("HitTest(24, 52) = %+v, %v; want d2 over sMid", hit, ok)
	}
}

func TestDepthSortCustomKeysAndSortFunc(t *testing.T) {
	// 1. SortY with isometric SpriteSortKey = sp.X + sp.Y:
	// Sprite A at (50, 10) has iso key 60; Sprite B at (10, 40) has iso key 50.
	// Even though A has smaller Y (10 < 40), its iso key (60 > 50) puts A in FRONT of B!
	a := sprite.NewSprite(testAtlas.Frames["hero"])
	a.X, a.Y = 50, 10
	a.ScaleX, a.ScaleY = 4, 4 // large overlapping boxes [50..114, 10..74]

	b := sprite.NewSprite(testAtlas.Frames["hero"])
	b.X, b.Y = 10, 40
	b.ScaleX, b.ScaleY = 4, 4 // [10..74, 40..104] -> overlaps A on [50..74, 40..74]

	isoBatch := &sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&a, &b}}
	isoLayer := scene.NewLayer("iso", scene.SpaceScreen, 0)
	isoLayer.DepthSort = scene.SortY
	isoLayer.SpriteSortKey = func(sp *sprite.Sprite) float32 {
		return sp.X + sp.Y
	}
	isoLayer.AddBatch(isoBatch)

	scIso := scene.NewScene(nil)
	scIso.AddLayer(isoLayer)

	appIso := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "got",
				Style:  core.Style{Width: core.Pt(120), Height: core.Pt(120)},
				Draw:   func(d *core.Drawing, _ core.Size) { scIso.Draw(d) },
			},
			core.Canvas{
				TestID: "want",
				Style:  core.Style{Width: core.Pt(120), Height: core.Pt(120)},
				Draw: func(d *core.Drawing, _ core.Size) {
					(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&b, &a}}).Draw(d)
				},
			},
		}}
	})
	gametest.AssertSameImages(t, appIso.Find("got").Drawing, appIso.Find("want").Drawing)

	// Overlap (60, 50): A (key 60) is drawn after B (key 50), so A wins HitTest!
	if hit, ok := scIso.HitTest(core.Point{X: 60, Y: 50}); !ok || hit.Sprite != &a {
		t.Fatalf("isometric HitTest(60, 50) = %+v, %v; want A", hit, ok)
	}

	// 2. SortCustom with SortFunc on drawables + SpriteSortKey overriding Sprite.Z:
	var drawLog []string
	dLow := scene.NewDrawable(func(d *core.Drawing) { drawLog = append(drawLog, "low") })
	dLow.Z = 1
	dLow.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 40, Height: 40}})

	dHigh := scene.NewDrawable(func(d *core.Drawing) { drawLog = append(drawLog, "high") })
	dHigh.Z = 10
	dHigh.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 40, Height: 40}})

	customLayer := scene.NewLayer("custom", scene.SpaceScreen, 0)
	customLayer.DepthSort = scene.SortCustom
	// Reverse-Z custom comparator: higher Z draws first, lower Z draws on top!
	customLayer.SortFunc = func(x, y scene.Item) int {
		var xz, yz int
		if x.Drawable != nil {
			xz = x.Drawable.Z
		}
		if y.Drawable != nil {
			yz = y.Drawable.Z
		}
		return cmp.Compare(yz, xz)
	}
	customLayer.AddDrawable(dLow)
	customLayer.AddDrawable(dHigh)

	scCustom := scene.NewScene(nil)
	scCustom.AddLayer(customLayer)

	nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.Canvas{
			TestID: "custom",
			Style:  core.Style{Width: core.Pt(50), Height: core.Pt(50)},
			Draw:   func(d *core.Drawing, _ core.Size) { scCustom.Draw(d) },
		}
	})
	if !reflect.DeepEqual(drawLog, []string{"high", "low"}) {
		t.Fatalf("SortCustom SortFunc draw order = %v, want [high low]", drawLog)
	}
	// HitTest must return dLow (drawn last under custom comparator)!
	if hit, ok := scCustom.HitTest(core.Point{X: 10, Y: 10}); !ok || hit.Drawable != dLow {
		t.Fatalf("SortCustom HitTest = %+v, %v; want dLow", hit, ok)
	}

	// 3. SortCustom with SpriteSortKey overriding Sprite.Z:
	sp1 := sprite.NewSprite(testAtlas.Frames["hero"])
	sp1.X, sp1.Y, sp1.Z = 10, 10, 100 // higher Z, but smaller custom key (X=10)
	sp2 := sprite.NewSprite(testAtlas.Frames["hero"])
	sp2.X, sp2.Y, sp2.Z = 14, 10, 0 // lower Z, but larger custom key (X=14)
	spLayer := scene.NewLayer("custom-sp", scene.SpaceScreen, 0)
	spLayer.DepthSort = scene.SortCustom
	spLayer.SpriteSortKey = func(sp *sprite.Sprite) float32 { return sp.X }
	spLayer.AddBatch(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sp2, &sp1}})

	scSp := scene.NewScene(nil)
	scSp.AddLayer(spLayer)

	appSp := nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "got",
				Style:  core.Style{Width: core.Pt(50), Height: core.Pt(50)},
				Draw:   func(d *core.Drawing, _ core.Size) { scSp.Draw(d) },
			},
			core.Canvas{
				TestID: "want",
				Style:  core.Style{Width: core.Pt(50), Height: core.Pt(50)},
				Draw: func(d *core.Drawing, _ core.Size) {
					// sp1 (X=10) draws first, then sp2 (X=14) draws on top despite lower Z.
					(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sp1}}).Draw(d)
					(&sprite.Batch{Atlas: testAtlas, Sprites: []*sprite.Sprite{&sp2}}).Draw(d)
				},
			},
		}}
	})
	sameOps(t, appSp.Find("got").Drawing, appSp.Find("want").Drawing)

	// Overlap (16, 16): sp2 (drawn last) wins HitTest!
	if hit, ok := scSp.HitTest(core.Point{X: 16, Y: 16}); !ok || hit.Sprite != &sp2 {
		t.Fatalf("SortCustom SpriteSortKey HitTest = %+v, %v; want sp2", hit, ok)
	}

	// 4. SortY with item-level SortKey on Drawables (e.g., custom foot baseline).
	var footLog []string
	tall := scene.NewDrawable(func(_ *core.Drawing) { footLog = append(footLog, "tall") })
	tall.Y = 10 // top is 10, height is 80 -> foot baseline 90
	tall.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 50, Height: 100}})

	short := scene.NewDrawable(func(_ *core.Drawing) { footLog = append(footLog, "short") })
	short.Y = 40 // top is 40, height is 20 -> foot baseline 60
	short.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 50, Height: 100}})

	heights := map[*scene.Drawable]float32{tall: 80, short: 20}
	footLayer := scene.NewLayer("foot", scene.SpaceScreen, 0)
	footLayer.DepthSort = scene.SortY
	footLayer.SortKey = func(it scene.Item) float32 {
		if it.Drawable != nil {
			return it.Drawable.Y + heights[it.Drawable]
		}
		return 0
	}
	footLayer.AddDrawable(tall)
	footLayer.AddDrawable(short)

	scFoot := scene.NewScene(nil)
	scFoot.AddLayer(footLayer)
	nsgotest.Start(t, func(_ *core.Scope) core.Node {
		return core.Canvas{
			TestID: "foot",
			Style:  core.Style{Width: core.Pt(50), Height: core.Pt(100)},
			Draw:   func(d *core.Drawing, _ core.Size) { scFoot.Draw(d) },
		}
	})
	if !reflect.DeepEqual(footLog, []string{"short", "tall"}) {
		t.Fatalf("SortY SortKey foot-baseline order = %v, want [short tall]", footLog)
	}
	if hit, ok := scFoot.HitTest(core.Point{X: 10, Y: 50}); !ok || hit.Drawable != tall {
		t.Fatalf("SortY SortKey HitTest = %+v, %v; want tall", hit, ok)
	}
}

func f32Ptr(v float32) *float32 { return &v }

func TestParallaxIgnoreCameraZoomAndRotationDrawAndHitTest(t *testing.T) {
	red := core.RGB(0xff0000)
	bg := core.RGB(0x000000)

	// 1. IgnoreCameraZoom: camera at Zoom=2, X=40, Y=20; ParallaxX=0.5, ParallaxY=0.5 -> pcam=(20, 10).
	// Draw a 16x16 red square centered at layer (20, 10) -> should appear centered at view (50, 50)
	// with size 16x16 (pixels [42..58] x [42..58]), NOT 32x32 ([34..66])!
	cam := &tilemap.Camera{X: 40, Y: 20, Zoom: 2, Width: 100, Height: 100}
	box := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(red).FillRect(12, 2, 16, 16)
	})
	box.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 12, Y: 2}, Size: core.Size{Width: 16, Height: 16}})

	layer := scene.NewParallaxLayer("sky", 0, 0.5, 0.5)
	layer.IgnoreCameraZoom = true
	layer.AddDrawable(box)

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	var d core.Drawing
	sc.Draw(&d)
	img, err := softraster.RenderRGBA(&d, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}
	if px := img.RGBAAt(50, 50); px.R < 200 {
		t.Fatalf("IgnoreCameraZoom center pixel (50,50) = %+v, want red", px)
	}
	if px := img.RGBAAt(44, 50); px.R < 200 {
		t.Fatalf("IgnoreCameraZoom inside 1x pixel (44,50) = %+v, want red", px)
	}
	if px := img.RGBAAt(38, 50); px.R > 20 {
		t.Fatalf("IgnoreCameraZoom outside 1x pixel (38,50) = %+v, want black (would be red if zoomed 2x)", px)
	}
	if hit, ok := sc.HitTest(core.Point{X: 44, Y: 50}); !ok || hit.Drawable != box {
		t.Fatalf("IgnoreCameraZoom HitTest(44,50) = %+v, %v; want hit", hit, ok)
	}
	if hit, ok := sc.HitTest(core.Point{X: 38, Y: 50}); ok {
		t.Fatalf("IgnoreCameraZoom HitTest(38,50) unexpectedly hit %+v (would hit only if zoomed 2x)", hit)
	}

	// 2. IgnoreCameraRotation: camera rotated 45 deg + trauma shake roll; horizontal 40x8 bar centered at (0, 0)
	// must stay horizontal in both rendered pixels and HitTest.
	rotCam := &tilemap.Camera{X: 0, Y: 0, Zoom: 1, Rotation: math.Pi / 4, Width: 100, Height: 100, ShakeSeed: 3}
	rotCam.AddTrauma(0.8)
	// Keep translation shake at 0 so only roll + Rotation apply.
	rotCam.ShakeProfile = tilemap.ShakeProfile{MaxRoll: 0.25, Frequency: 12, Decay: 1.5}
	rotCam.SetTrauma(0.8)

	bar := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(red).FillRect(-20, -4, 40, 8)
	})
	bar.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: -20, Y: -4}, Size: core.Size{Width: 40, Height: 8}})

	rotLayer := scene.NewParallaxLayer("horizon", 0, 1, 1)
	rotLayer.IgnoreCameraRotation = true
	rotLayer.AddDrawable(bar)

	scRot := scene.NewScene(rotCam)
	scRot.AddLayer(rotLayer)

	var dRot core.Drawing
	scRot.Draw(&dRot)
	imgRot, err := softraster.RenderRGBA(&dRot, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA rot: %v", err)
	}
	// Horizontal ends at view (34, 50) and (66, 50) must be red; 45-deg diagonal (62, 38) must be black.
	if px := imgRot.RGBAAt(34, 50); px.R < 200 {
		t.Fatalf("IgnoreCameraRotation horizontal end (34,50) = %+v, want red", px)
	}
	if px := imgRot.RGBAAt(62, 38); px.R > 20 {
		t.Fatalf("IgnoreCameraRotation rotated diagonal (62,38) = %+v, want black", px)
	}
	if hit, ok := scRot.HitTest(core.Point{X: 34, Y: 50}); !ok || hit.Drawable != bar {
		t.Fatalf("IgnoreCameraRotation HitTest(34,50) = %+v, %v; want hit", hit, ok)
	}
	if hit, ok := scRot.HitTest(core.Point{X: 62, Y: 38}); ok {
		t.Fatalf("IgnoreCameraRotation HitTest(62,38) unexpectedly hit %+v", hit)
	}

	// 3. RepeatX with IgnoreCameraZoom covers the full unzoomed viewport even when cam.Zoom = 4.
	repCam := &tilemap.Camera{X: 0, Y: 0, Zoom: 4, Width: 100, Height: 40}
	repLayer := scene.NewParallaxLayer("rep", 0, 1, 1)
	repLayer.IgnoreCameraZoom = true
	repLayer.RepeatX = true
	repLayer.RepeatWidth = 25
	dot := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(red).FillRect(10, -4, 4, 8)
	})
	dot.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 10, Y: -4}, Size: core.Size{Width: 4, Height: 8}})
	repLayer.AddDrawable(dot)
	scRep := scene.NewScene(repCam)
	scRep.AddLayer(repLayer)
	var dRep core.Drawing
	scRep.Draw(&dRep)
	imgRep, err := softraster.RenderRGBA(&dRep, 100, 40, bg)
	if err != nil {
		t.Fatalf("RenderRGBA rep: %v", err)
	}
	// col 1 places dot at x=35..39 -> view x = 50 + 37 = 87 (only visible if unzoomed!)
	if px := imgRep.RGBAAt(87, 20); px.R < 200 {
		t.Fatalf("RepeatX+IgnoreCameraZoom pixel (87,20) = %+v, want red", px)
	}
	if hit, ok := scRep.HitTest(core.Point{X: 87, Y: 20}); !ok || hit.Drawable != dot {
		t.Fatalf("RepeatX+IgnoreCameraZoom HitTest(87,20) = %+v, %v; want hit", hit, ok)
	}
}

func TestParallaxScrollLimitsDrawAndHitTest(t *testing.T) {
	red := core.RGB(0xff0000)
	bg := core.RGB(0x000000)

	// Camera tries to scroll far past [0, 40] on X and [-30, -10] on Y.
	// Layer draws a 10x10 red square centered at (40, -10) -> layer rect [35..45, -15..-5].
	cam := &tilemap.Camera{X: 200, Y: 50, Zoom: 1, Width: 100, Height: 100}
	sq := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(red).FillRect(35, -15, 10, 10)
	})
	sq.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 35, Y: -15}, Size: core.Size{Width: 10, Height: 10}})

	layer := scene.NewParallaxLayer("bg", 0, 1, 1)
	layer.LimitBeginX = f32Ptr(0)
	layer.LimitEndX = f32Ptr(40)
	layer.LimitBeginY = f32Ptr(-30)
	layer.LimitEndY = f32Ptr(-10)
	layer.AddDrawable(sq)

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)

	// Clamped pcam = (40, -10), so square centered at (40, -10) draws at view center (50, 50)!
	var d core.Drawing
	sc.Draw(&d)
	img, err := softraster.RenderRGBA(&d, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA upper clamp: %v", err)
	}
	if px := img.RGBAAt(50, 50); px.R < 200 {
		t.Fatalf("upper-clamped pixel (50,50) = %+v, want red", px)
	}
	if hit, ok := sc.HitTest(core.Point{X: 50, Y: 50}); !ok || hit.Drawable != sq {
		t.Fatalf("upper-clamped HitTest(50,50) = %+v, %v; want hit", hit, ok)
	}

	// Move camera far negative: pcam clamps to lower bounds (0, -30).
	// Square at (40, -10) is offset (+40, +20) from pcam -> view (90, 70)!
	cam.X, cam.Y = -500, -500
	var dLo core.Drawing
	sc.Draw(&dLo)
	imgLo, err := softraster.RenderRGBA(&dLo, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA lower clamp: %v", err)
	}
	if px := imgLo.RGBAAt(90, 70); px.R < 200 {
		t.Fatalf("lower-clamped (0,-30) pixel (90,70) = %+v, want red", px)
	}
	if hit, ok := sc.HitTest(core.Point{X: 90, Y: 70}); !ok || hit.Drawable != sq {
		t.Fatalf("lower-clamped HitTest(90,70) = %+v, %v; want hit", hit, ok)
	}
	if hit, ok := sc.HitTest(core.Point{X: 50, Y: 50}); ok {
		t.Fatalf("lower-clamped HitTest(50,50) unexpectedly hit %+v", hit)
	}

	// One-sided bound (LimitBeginX = 0 only) clamps negative but leaves positive unbounded.
	layer.LimitEndX = nil
	layer.LimitBeginY = nil
	layer.LimitEndY = nil
	cam.X, cam.Y = 80, -10 // pcam = (80, -10) -> square at (40,-10) maps to view (10, 50).
	if hit, ok := sc.HitTest(core.Point{X: 10, Y: 50}); !ok || hit.Drawable != sq {
		t.Fatalf("one-sided unbounded positive HitTest(10,50) = %+v, %v; want hit", hit, ok)
	}
	cam.X, cam.Y = -200, -10 // pcam = (0, -10) -> square at (40,-10) maps to view (90, 50).
	if hit, ok := sc.HitTest(core.Point{X: 90, Y: 50}); !ok || hit.Drawable != sq {
		t.Fatalf("one-sided clamped at 0 HitTest(90,50) = %+v, %v; want hit", hit, ok)
	}
}

func TestFollowViewportSpaceScreenDrawAndHitTest(t *testing.T) {
	red := core.RGB(0xff0000)
	blue := core.RGB(0x0000ff)
	bg := core.RGB(0x000000)

	// Viewport 100x100, camera at (40, 20), Zoom=2.
	// On a FollowViewport SpaceScreen layer with FollowViewportScale=0.5:
	// effective zoom = 2 * 0.5 = 1.0, pcam = (40, 20).
	// A 12x12 red box centered at (50, 30) (rect [44..56, 24..36]) maps to:
	// view = (50 + (50-40)*1, 50 + (30-20)*1) = (60, 60), size 12x12 -> [54..66, 54..66].
	cam := &tilemap.Camera{X: 40, Y: 20, Zoom: 2, Width: 100, Height: 100}

	fvBox := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(red).FillRect(44, 24, 12, 12)
	})
	fvBox.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 44, Y: 24}, Size: core.Size{Width: 12, Height: 12}})

	fvLayer := scene.NewLayer("hud-follow", scene.SpaceScreen, 5)
	fvLayer.FollowViewport = true
	fvLayer.FollowViewportScale = 0.5
	fvLayer.AddDrawable(fvBox)

	// A regular SpaceScreen layer stays fixed in view space at (10..20, 10..20).
	staticBox := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(blue).FillRect(10, 10, 10, 10)
	})
	staticBox.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 10, Height: 10}})
	staticLayer := scene.NewLayer("hud-static", scene.SpaceScreen, 10)
	staticLayer.AddDrawable(staticBox)

	sc := scene.NewScene(cam)
	sc.AddLayer(fvLayer)
	sc.AddLayer(staticLayer)

	var d core.Drawing
	sc.Draw(&d)
	img, err := softraster.RenderRGBA(&d, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA FollowViewport: %v", err)
	}
	if px := img.RGBAAt(60, 60); px.R < 200 {
		t.Fatalf("FollowViewport pixel (60,60) = %+v, want red", px)
	}
	if px := img.RGBAAt(50, 30); px.R > 20 {
		t.Fatalf("FollowViewport un-followed pixel (50,30) = %+v, want black", px)
	}
	if px := img.RGBAAt(15, 15); px.B < 200 {
		t.Fatalf("static SpaceScreen pixel (15,15) = %+v, want blue", px)
	}

	// HitTest matches rendered positions.
	if hit, ok := sc.HitTest(core.Point{X: 60, Y: 60}); !ok || hit.Drawable != fvBox {
		t.Fatalf("FollowViewport HitTest(60,60) = %+v, %v; want fvBox", hit, ok)
	}
	if hit, ok := sc.HitTest(core.Point{X: 50, Y: 30}); ok {
		t.Fatalf("FollowViewport HitTest(50,30) unexpectedly hit %+v", hit)
	}
	if hit, ok := sc.HitTest(core.Point{X: 15, Y: 15}); !ok || hit.Drawable != staticBox {
		t.Fatalf("static SpaceScreen HitTest(15,15) = %+v, %v; want staticBox", hit, ok)
	}

	// FollowViewport with omitted FollowViewportScale (0 -> defaults to 1.0):
	// effective zoom = 2 * 1 = 2.0 -> (50,30) relative to (40,20) = (+10,+10)*2 -> view (70, 70).
	fvLayer.FollowViewportScale = 0
	var dDefault core.Drawing
	sc.Draw(&dDefault)
	imgDef, err := softraster.RenderRGBA(&dDefault, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA FollowViewport default scale: %v", err)
	}
	if px := imgDef.RGBAAt(70, 70); px.R < 200 {
		t.Fatalf("FollowViewport(default scale 1) pixel (70,70) = %+v, want red", px)
	}
	if hit, ok := sc.HitTest(core.Point{X: 70, Y: 70}); !ok || hit.Drawable != fvBox {
		t.Fatalf("FollowViewport(default scale 1) HitTest(70,70) = %+v, %v; want fvBox", hit, ok)
	}

	// DrawLit keeps FollowViewport SpaceScreen layer unlit while preserving its camera transform.
	lightCalls := 0
	var dLit core.Drawing
	sc.DrawLit(&dLit, func(_ *core.Drawing, _ uint32) {
		lightCalls++
	})
	if lightCalls != 0 {
		t.Fatalf("DrawLit invoked drawLight %d times for SpaceScreen-only scene, want 0", lightCalls)
	}
	imgLit, err := softraster.RenderRGBA(&dLit, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA FollowViewport DrawLit: %v", err)
	}
	if px := imgLit.RGBAAt(70, 70); px.R < 200 {
		t.Fatalf("DrawLit FollowViewport pixel (70,70) = %+v, want red", px)
	}

	// BackBufferCopy path preserves FollowViewport transform identically.
	bbc := scene.NewBackBufferCopy(scene.BackBufferCopyViewport)
	bbc.Z = -1
	fvLayer.AddBackBufferCopy(bbc)
	var dBBC core.Drawing
	sc.Draw(&dBBC)
	imgBBC, err := softraster.RenderRGBA(&dBBC, 100, 100, bg)
	if err != nil {
		t.Fatalf("RenderRGBA FollowViewport BackBufferCopy: %v", err)
	}
	if px := imgBBC.RGBAAt(70, 70); px.R < 200 {
		t.Fatalf("BackBufferCopy FollowViewport pixel (70,70) = %+v, want red", px)
	}
}

func TestLayerCompositingFiltersUnsizedCamPixelSnapAndLitRangeRegressions(t *testing.T) {
	red := core.RGB(0xff0000)
	green := core.RGB(0x00ff00)
	bg := core.RGB(0x000000)

	// 1. Layer.Filters, Layer.Isolate, and Layer.CacheAsTexture with FollowViewport /
	// IgnoreCameraZoom / IgnoreCameraRotation / LimitBegin-End, including an unsized camera
	// exercising cameraAffine(&pcam) in filter.go.
	t.Run("filters_isolate_cache_and_unsized_cam", func(t *testing.T) {
		box := scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(red).FillRect(44, 24, 12, 12)
		})
		box.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 44, Y: 24}, Size: core.Size{Width: 12, Height: 12}})

		// Sized camera: cam=(40, 20), Zoom=2, FollowViewportScale=0.5 -> effZoom=1, box centered at (50,30) -> view (60,60).
		cam := &tilemap.Camera{X: 40, Y: 20, Zoom: 2, Width: 100, Height: 100}
		for _, mode := range []string{"filters", "isolate", "cache"} {
			l := scene.NewLayer("fv-"+mode, scene.SpaceScreen, 0)
			l.FollowViewport = true
			l.FollowViewportScale = 0.5
			l.LimitBeginX = f32Ptr(0)
			l.LimitEndX = f32Ptr(40)
			l.AddDrawable(box)
			switch mode {
			case "filters":
				cm := sprite.IdentityColorMatrix()
				cm[6] = 0.5 // non-identity green scale so ColorMatrixFilter is genuinely active while keeping red intact
				l.Filters = sprite.NewFilterStack(&sprite.ColorMatrixFilter{Matrix: cm})
			case "isolate":
				l.Isolate = true
			case "cache":
				l.CacheAsTexture = true
			}
			sc := scene.NewScene(cam)
			sc.AddLayer(l)

			d := core.NewDrawing(nil)
			sc.Draw(d)
			img := renderTransitionDrawing(t, d, 100, 100)
			if px := img.RGBAAt(60, 60); px.R < 200 {
				t.Fatalf("%s FollowViewport pixel (60,60) = %+v, want red", mode, px)
			}
			if hit, ok := sc.HitTest(core.Point{X: 60, Y: 60}); !ok || hit.Drawable != box {
				t.Fatalf("%s FollowViewport HitTest(60,60) = %+v, %v; want hit", mode, hit, ok)
			}
			l.DisposeFilters()
			l.ReleaseCache()
		}

		// Unsized camera (Width=0, Height=0) exercises cameraAffine(&pcam) in filterCaptureBoundsWithProbe.
		// cam=(0, 0), Zoom=2, IgnoreCameraZoom=true, IgnoreCameraRotation=true, Rotation=pi/4, FollowViewport=true, Scale=1.
		// With unsized cam, world (50, 30) maps directly to view (50, 30).
		unsizedCam := &tilemap.Camera{X: 0, Y: 0, Zoom: 2, Rotation: math.Pi / 4, Width: 0, Height: 0}
		lUnsized := scene.NewLayer("unsized-fv", scene.SpaceScreen, 0)
		lUnsized.FollowViewport = true
		lUnsized.IgnoreCameraZoom = true
		lUnsized.IgnoreCameraRotation = true
		lUnsized.Isolate = true
		lUnsized.AddDrawable(box)
		scU := scene.NewScene(unsizedCam)
		scU.AddLayer(lUnsized)

		dU := core.NewDrawing(nil)
		scU.Draw(dU)
		imgU := renderTransitionDrawing(t, dU, 100, 100)
		if px := imgU.RGBAAt(50, 30); px.R < 200 {
			t.Fatalf("unsized FollowViewport Isolate pixel (50,30) = %+v, want red", px)
		}
		if hit, ok := scU.HitTest(core.Point{X: 50, Y: 30}); !ok || hit.Drawable != box {
			t.Fatalf("unsized FollowViewport HitTest(50,30) = %+v, %v; want hit", hit, ok)
		}
	})

	// 2. FollowViewport: true on a SpaceWorld layer is ignored and keeps ParallaxX/Y.
	t.Run("follow_viewport_ignored_on_space_world", func(t *testing.T) {
		cam := &tilemap.Camera{X: 40, Y: 20, Zoom: 1, Width: 100, Height: 100}
		box := scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(red).FillRect(14, 4, 12, 12) // centered at (20, 10)
		})
		box.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 14, Y: 4}, Size: core.Size{Width: 12, Height: 12}})

		// ParallaxX=0.5, ParallaxY=0.5 -> pcam=(20, 10) -> box at (20,10) draws at view center (50, 50).
		// If FollowViewport had taken over, pcam would be (40, 20) and zoom would be 0.25!
		wLayer := scene.NewParallaxLayer("world", 0, 0.5, 0.5)
		wLayer.FollowViewport = true
		wLayer.FollowViewportScale = 0.25
		wLayer.AddDrawable(box)

		sc := scene.NewScene(cam)
		sc.AddLayer(wLayer)

		var d core.Drawing
		sc.Draw(&d)
		img, err := softraster.RenderRGBA(&d, 100, 100, bg)
		if err != nil {
			t.Fatalf("RenderRGBA: %v", err)
		}
		if px := img.RGBAAt(50, 50); px.R < 200 {
			t.Fatalf("SpaceWorld with FollowViewport=true pixel (50,50) = %+v, want red", px)
		}
		if hit, ok := sc.HitTest(core.Point{X: 50, Y: 50}); !ok || hit.Drawable != box {
			t.Fatalf("SpaceWorld with FollowViewport=true HitTest(50,50) = %+v, %v; want hit", hit, ok)
		}
	})

	// 3. PixelSnap combined with IgnoreCameraZoom / IgnoreCameraRotation / FollowViewport across Draw and HitTest,
	// plus Scene.DrawLitRange keeping FollowViewport SpaceScreen layer unlit.
	t.Run("pixel_snap_and_draw_lit_range", func(t *testing.T) {
		cam := &tilemap.Camera{X: 20.4, Y: 10.6, Zoom: 2, Rotation: math.Pi / 4, Width: 100, Height: 100, PixelSnap: true}

		worldItem := scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(green).FillRect(16, 6, 8, 8) // centered at (20, 10)
		})
		worldItem.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 16, Y: 6}, Size: core.Size{Width: 8, Height: 8}})
		worldLayer := scene.NewParallaxLayer("world", 0, 1, 1)
		worldLayer.IgnoreCameraZoom = true
		worldLayer.IgnoreCameraRotation = true
		worldLayer.AddDrawable(worldItem)

		fvItem := scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(red).FillRect(46, 36, 8, 8) // centered at (50, 40)
		})
		fvItem.Hit = scene.RectHit(core.Bounds{Origin: core.Point{X: 46, Y: 36}, Size: core.Size{Width: 8, Height: 8}})
		fvLayer := scene.NewLayer("hud-fv", scene.SpaceScreen, 10)
		fvLayer.FollowViewport = true
		fvLayer.FollowViewportScale = 0.5
		fvLayer.IgnoreCameraRotation = true
		fvLayer.AddDrawable(fvItem)

		sc := scene.NewScene(cam)
		sc.AddLayer(worldLayer)
		sc.AddLayer(fvLayer)

		// Verify DrawLitRange lights only the SpaceWorld layer (order 0), never the FollowViewport SpaceScreen layer (order 10).
		var litOrders []int
		var d core.Drawing
		sc.DrawLitRange(&d, true, func(_ *core.Drawing, r scene.LitRange) {
			litOrders = append(litOrders, r.Layer)
		})
		if !reflect.DeepEqual(litOrders, []int{0}) {
			t.Fatalf("DrawLitRange lit orders = %v, want [0] only", litOrders)
		}

		img, err := softraster.RenderRGBA(&d, 100, 100, bg)
		if err != nil {
			t.Fatalf("RenderRGBA PixelSnap+DrawLitRange: %v", err)
		}
		// worldLayer: pcam=(20.4, 10.6), Zoom=1, Rot=0, PixelSnap=true -> T_raw=(29.6, 39.4) -> T_snap=(30, 39).
		// worldItem centered at (20,10) -> view (50, 49).
		if px := img.RGBAAt(50, 49); px.G < 200 {
			t.Fatalf("PixelSnap world pixel (50,49) = %+v, want green", px)
		}
		if hit, ok := sc.HitTest(core.Point{X: 50, Y: 49}); !ok || hit.Drawable != worldItem {
			t.Fatalf("PixelSnap world HitTest(50,49) = %+v, %v; want worldItem", hit, ok)
		}
		// fvLayer: pcam=(20.4, 10.6), effZoom=2*0.5=1, Rot=0, PixelSnap=true -> T_snap=(30, 39).
		// fvItem centered at (50,40) -> view (80, 79).
		if px := img.RGBAAt(80, 79); px.R < 200 {
			t.Fatalf("PixelSnap FollowViewport pixel (80,79) = %+v, want red", px)
		}
		if hit, ok := sc.HitTest(core.Point{X: 80, Y: 79}); !ok || hit.Drawable != fvItem {
			t.Fatalf("PixelSnap FollowViewport HitTest(80,79) = %+v, %v; want fvItem", hit, ok)
		}
	})
}
