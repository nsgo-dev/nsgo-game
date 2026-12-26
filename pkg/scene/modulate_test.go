package scene_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func makeTestSpriteAtlas() (*sprite.Atlas, sprite.Frame) {
	f := sprite.Frame{Name: "box", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16}
	a := &sprite.Atlas{
		Image:  core.ImageSource{URI: "test.png"},
		Frames: map[string]sprite.Frame{"box": f},
	}
	return a, f
}

func TestLayerZeroValueDefaultsAndOpacityScaleHelpers(t *testing.T) {
	lit := &scene.Layer{Name: "fg", Visible: true}
	if lit.EffectiveOpacity() != 1 {
		t.Fatalf("struct literal EffectiveOpacity = %v, want 1", lit.EffectiveOpacity())
	}
	if lit.EffectiveScale() != 1 {
		t.Fatalf("struct literal EffectiveScale = %v, want 1", lit.EffectiveScale())
	}
	lit.SetOpacity(0)
	if lit.EffectiveOpacity() != 0 {
		t.Fatalf("after SetOpacity(0), EffectiveOpacity = %v, want 0", lit.EffectiveOpacity())
	}
	lit.SetScale(0)
	if lit.EffectiveScale() != 0 {
		t.Fatalf("after SetScale(0), EffectiveScale = %v, want 0", lit.EffectiveScale())
	}

	nl := scene.NewLayer("world", scene.SpaceWorld, 0)
	if nl.EffectiveOpacity() != 1 || nl.EffectiveScale() != 1 {
		t.Fatalf("NewLayer defaults = (opacity=%v, scale=%v), want (1, 1)", nl.EffectiveOpacity(), nl.EffectiveScale())
	}
	nl.Opacity = 0
	if nl.EffectiveOpacity() != 0 {
		t.Fatalf("NewLayer with Opacity=0 reports %v, want 0", nl.EffectiveOpacity())
	}
}

func TestLayerTintOpacityAndSceneTint(t *testing.T) {
	atlas, frame := makeTestSpriteAtlas()
	sp := sprite.NewSprite(frame)
	sp.X, sp.Y = 20, 30
	sp.Alpha = 0.5
	sp.Tint = core.RGB(0x80ff80)

	layer := scene.NewLayer("world", scene.SpaceScreen, 0)
	layer.Tint = core.RGB(0x8080ff)
	layer.SetOpacity(0.5)
	layer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}})

	// Custom drawable on the same layer to verify tint and opacity propagation.
	drawable := scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 10, 10)
	})
	layer.AddDrawable(drawable)

	sc := scene.NewScene(nil)
	sc.Tint = core.RGB(0xff8080)
	sc.AddLayer(layer)

	d := &core.Drawing{}
	sc.Draw(d)

	// Verify original sprite was not mutated.
	if sp.Alpha != 0.5 || sp.Tint != core.RGB(0x80ff80) {
		t.Fatalf("sprite mutated after Draw: alpha=%v tint=%#08x", sp.Alpha, uint32(sp.Tint))
	}

	// Expected combined tint on sprite:
	// sceneTint(0xff,0x80,0x80) * layerTint(0x80,0x80,0xff) = (0x80,0x40,0x80)
	// * spriteTint(0x80,0xff,0x80) = (0x40,0x40,0x40)
	wantSpriteTint := core.RGB(0x404040)
	foundImg := false
	foundFill := false
	var imgAlpha float32 = 1
	for _, op := range d.Ops {
		if op.Kind == core.DrawAlpha {
			imgAlpha = op.A()
		}
		if op.Kind == core.DrawImage {
			foundImg = true
			if !op.Tinted() || op.Color != wantSpriteTint {
				t.Fatalf("sprite draw tint = (tinted=%v, color=%#08x), want (true, %#08x)", op.Tinted(), uint32(op.Color), uint32(wantSpriteTint))
			}
			if !(math.Abs(float64(imgAlpha-0.25)) <= 1e-4) {
				t.Fatalf("sprite draw alpha = %v, want 0.25", imgAlpha)
			}
		}
		if op.Kind == core.DrawFillColor {
			foundFill = true
			wantDrawableColor := core.RGB(0x804080)
			if op.Color != wantDrawableColor {
				t.Fatalf("drawable fill color = %#08x, want %#08x", uint32(op.Color), uint32(wantDrawableColor))
			}
		}
	}
	if !foundImg || !foundFill {
		t.Fatalf("expected both image (%v) and fill (%v) draw ops", foundImg, foundFill)
	}

	// Transparent non-zero Scene.Tint draws nothing.
	sc.Tint = core.Color(0xff000000)
	d2 := &core.Drawing{}
	sc.Draw(d2)
	if len(d2.Ops) != 0 {
		t.Fatalf("transparent Scene.Tint emitted %d ops, want 0", len(d2.Ops))
	}
}

func TestLayerTransformScaleRotationDrawAndHitTest(t *testing.T) {
	atlas, frame := makeTestSpriteAtlas()
	sp := sprite.NewSprite(frame)
	sp.X, sp.Y = 10, 0
	sp.OriginX, sp.OriginY = 8, 8

	layer := scene.NewLayer("rot", scene.SpaceScreen, 0)
	layer.OffsetX, layer.OffsetY = 50, 40
	layer.SetScale(2)
	layer.Rotation = float32(math.Pi / 2)
	layer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}})

	sc := scene.NewScene(nil)
	sc.AddLayer(layer)

	// Center of sprite is at local (10, 0):
	// scale(2) -> (20, 0), rotate(+pi/2) -> (0, 20), + offset(50, 40) -> (50, 60).
	hit, ok := sc.HitTest(core.Point{X: 50, Y: 60})
	if !ok || hit.Sprite != &sp {
		t.Fatalf("HitTest(50, 60) = (%v, %v), want sprite hit", hit, ok)
	}
	// Original unrotated point (70, 40) should miss.
	if _, ok := sc.HitTest(core.Point{X: 70, Y: 40}); ok {
		t.Fatal("HitTest(70, 40) unexpectedly hit rotated layer")
	}

	// Verify Draw places the sprite corners centered at (50, 60) with 32x32 extent (16 * scale 2).
	d := &core.Drawing{}
	sc.Draw(d)
	imgs := gametest.ImageDraws(d)
	if len(imgs) != 1 {
		t.Fatalf("ImageDraws = %d, want 1", len(imgs))
	}
	var sumX, sumY float64
	for _, c := range imgs[0].Corners {
		sumX += float64(c.X)
		sumY += float64(c.Y)
	}
	cx, cy := sumX/4, sumY/4
	if !(math.Abs(cx-50) <= 1e-2) || !(math.Abs(cy-60) <= 1e-2) {
		t.Fatalf("drawn sprite center = (%.2f, %.2f), want (50, 60)", cx, cy)
	}

	// Scale 0 hides layer from both Draw and HitTest.
	layer.SetScale(0)
	dZero := &core.Drawing{}
	sc.Draw(dZero)
	if len(dZero.Ops) != 0 {
		t.Fatalf("zero-scale layer drew %d ops, want 0", len(dZero.Ops))
	}
	if _, ok := sc.HitTest(core.Point{X: 50, Y: 60}); ok {
		t.Fatal("zero-scale layer unexpectedly hit")
	}
}

func TestLayerAutoscrollWrapsWithRepeat(t *testing.T) {
	l := scene.NewParallaxLayer("clouds", 0, 0.5, 0.5)
	l.RepeatX = true
	l.RepeatWidth = 100
	l.RepeatY = true
	l.RepeatHeight = 50
	l.AutoscrollX = -12
	l.AutoscrollY = 30

	// Negative scroll wraps from 0 -> -12 -> 88.
	l.Step(time.Second)
	if !(math.Abs(float64(l.OffsetX-88)) <= 1e-4) {
		t.Fatalf("OffsetX after 1s = %v, want 88", l.OffsetX)
	}
	if !(math.Abs(float64(l.OffsetY-30)) <= 1e-4) {
		t.Fatalf("OffsetY after 1s = %v, want 30", l.OffsetY)
	}

	// Step another 1s: X: 88 - 12 = 76, Y: 30 + 30 = 60 -> wraps to 10.
	l.Step(time.Second)
	if !(math.Abs(float64(l.OffsetX-76)) <= 1e-4) {
		t.Fatalf("OffsetX after 2s = %v, want 76", l.OffsetX)
	}
	if !(math.Abs(float64(l.OffsetY-10)) <= 1e-4) {
		t.Fatalf("OffsetY after 2s = %v, want 10", l.OffsetY)
	}

	// Multi-period step: 10s -> X: 76 - 120 = -44 -> 56; Y: 10 + 300 = 310 -> 10.
	sc := scene.NewScene(nil)
	sc.AddLayer(l)
	sc.Update(10 * time.Second)
	if !(math.Abs(float64(l.OffsetX-56)) <= 1e-3) {
		t.Fatalf("OffsetX after Scene.Update(10s) = %v, want 56", l.OffsetX)
	}
	if !(math.Abs(float64(l.OffsetY-10)) <= 1e-3) {
		t.Fatalf("OffsetY after Scene.Update(10s) = %v, want 10", l.OffsetY)
	}

	// Non-positive dt and NaN/Inf speeds are ignored safely.
	l.Step(0)
	l.Step(-time.Second)
	if !(math.Abs(float64(l.OffsetX-56)) <= 1e-3) {
		t.Fatalf("non-positive dt changed OffsetX to %v", l.OffsetX)
	}
	l.AutoscrollX = float32(math.NaN())
	l.AutoscrollY = float32(math.Inf(1))
	l.Step(time.Second)
	if math.IsNaN(float64(l.OffsetX)) || math.IsInf(float64(l.OffsetY), 0) {
		t.Fatalf("non-finite autoscroll corrupted offsets (%v, %v)", l.OffsetX, l.OffsetY)
	}

	// Zero repeat period does not divide by zero or wrap to NaN.
	l2 := scene.NewLayer("drift", scene.SpaceWorld, 0)
	l2.RepeatX = true
	l2.RepeatWidth = 0
	l2.AutoscrollX = 20
	l2.Step(time.Second)
	if !(math.Abs(float64(l2.OffsetX-20)) <= 1e-4) {
		t.Fatalf("zero RepeatWidth OffsetX = %v, want 20", l2.OffsetX)
	}

	// Huge dt wraps cleanly into [0, RepeatWidth) without float blowup or NaN.
	l3 := scene.NewParallaxLayer("huge", 0, 1, 1)
	l3.RepeatX = true
	l3.RepeatWidth = 100
	l3.AutoscrollX = -12
	l3.Step(100000 * time.Hour)
	if math.IsNaN(float64(l3.OffsetX)) || math.IsInf(float64(l3.OffsetX), 0) || !(l3.OffsetX >= 0) || !(l3.OffsetX < 100) {
		t.Fatalf("huge dt OffsetX = %v, want finite in [0, 100)", l3.OffsetX)
	}
}

func TestLayerScaledRepeatWithZeroZoomCameraAndTransparentTintSentinel(t *testing.T) {
	atlas, frame := makeTestSpriteAtlas()
	sp := sprite.NewSprite(frame)
	sp.X, sp.Y = 10, 10

	// Camera with Zoom == 0 (defaults to 1) viewing 200pt wide; layer Scale == 0.5 shows 400 content points -> 4 repeat tiles of width 100.
	cam := &tilemap.Camera{X: 100, Y: 50, Width: 200, Height: 100}
	layer := scene.NewParallaxLayer("scaled_repeat", 0, 1, 1)
	layer.SetScale(0.5)
	layer.RepeatX = true
	layer.RepeatWidth = 100
	layer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}})

	sc := scene.NewScene(cam)
	sc.AddLayer(layer)
	d := &core.Drawing{}
	sc.Draw(d)
	if imgs := gametest.ImageDraws(d); len(imgs) < 4 {
		t.Fatalf("scaled repeat draws with Zoom=0 camera = %d, want >= 4", len(imgs))
	}

	// Non-zero transparent sprite tint multiplied by orthogonal layer tint must NOT collide with Tint==0 (untinted).
	spHidden := sprite.NewSprite(frame)
	spHidden.Tint = core.Color(0xff000000) // transparent red
	tintedLayer := scene.NewLayer("tinted", scene.SpaceScreen, 0)
	tintedLayer.Tint = core.RGB(0x00ff00) // opaque green -> product RGB=0, A=0
	tintedLayer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&spHidden}})
	sc2 := scene.NewScene(nil)
	sc2.AddLayer(tintedLayer)
	d2 := &core.Drawing{}
	sc2.Draw(d2)
	if imgs := gametest.ImageDraws(d2); len(imgs) != 0 {
		t.Fatalf("transparent sprite tint on tinted layer drew %d images, want 0", len(imgs))
	}
}

func TestSplitScreenCullMaskDrawAndHitTest(t *testing.T) {
	atlas, frame := makeTestSpriteAtlas()

	const (
		maskP1 uint32 = 1 << 0
		maskP2 uint32 = 1 << 1
	)

	mkSprite := func(x, y float32) *sprite.Sprite {
		sp := sprite.NewSprite(frame)
		sp.X, sp.Y = x, y
		return &sp
	}

	sharedSp := mkSprite(10, 10)
	p1Sp := mkSprite(10, 10)
	p2Sp := mkSprite(10, 10)

	sharedLayer := scene.NewLayer("shared", scene.SpaceWorld, 0)
	sharedLayer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{sharedSp}})

	p1Layer := scene.NewLayer("p1_marker", scene.SpaceWorld, 1)
	p1Layer.VisibilityLayers = maskP1
	p1Layer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{p1Sp}})

	p2Layer := scene.NewLayer("p2_marker", scene.SpaceWorld, 2)
	p2Layer.VisibilityLayers = maskP2
	p2Layer.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{p2Sp}})

	cam1 := &tilemap.Camera{X: 50, Y: 50, Zoom: 1}
	cam2 := &tilemap.Camera{X: 50, Y: 50, Zoom: 1}
	sc := scene.NewScene(nil)
	sc.AddLayer(sharedLayer)
	sc.AddLayer(p1Layer)
	sc.AddLayer(p2Layer)

	ss := scene.VerticalSplit(core.Size{Width: 200, Height: 100}, cam1, cam2)
	ss.Viewports[0].CullMask = maskP1
	ss.Viewports[1].CullMask = maskP2

	d := &core.Drawing{}
	ss.Draw(d, sc)

	// Each viewport sees 2 sprites (shared + its own marker) -> 4 image draws total.
	imgs := gametest.ImageDraws(d)
	if len(imgs) != 4 {
		t.Fatalf("ImageDraws across split screen = %d, want 4 (2 per viewport)", len(imgs))
	}
	if sc.CullMask != 0 {
		t.Fatalf("Scene.CullMask not restored after SplitScreen.Draw: got %#x", sc.CullMask)
	}

	// HitTest inside viewport 0 (x=10..26 in world -> view center 50,50 -> sprite at world 10..26 -> view x = 50 + (10-50) = 10..26, y = 10..26).
	vp0, hit0, ok0 := ss.HitTest(sc, core.Point{X: 15, Y: 15})
	if !ok0 || vp0 != 0 || hit0.Layer != p1Layer || hit0.Sprite != p1Sp {
		t.Fatalf("viewport 0 HitTest = (vp=%d, layer=%v, ok=%v), want vp=0 p1_marker", vp0, hit0, ok0)
	}

	// HitTest inside viewport 1 (region starts at X=100, so local (15, 15) is parent (115, 15)).
	vp1, hit1, ok1 := ss.HitTest(sc, core.Point{X: 115, Y: 15})
	if !ok1 || vp1 != 1 || hit1.Layer != p2Layer || hit1.Sprite != p2Sp {
		t.Fatalf("viewport 1 HitTest = (vp=%d, layer=%v, ok=%v), want vp=1 p2_marker", vp1, hit1, ok1)
	}

	// HitTestAll in viewport 0 returns p1_marker then shared (never p2_marker).
	_, hits0 := ss.HitTestAll(sc, core.Point{X: 15, Y: 15})
	if len(hits0) != 2 || hits0[0].Layer != p1Layer || hits0[1].Layer != sharedLayer {
		t.Fatalf("viewport 0 HitTestAll = %+v, want [p1_marker, shared]", hits0)
	}
}
