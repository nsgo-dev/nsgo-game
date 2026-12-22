package sprite_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSpriteSkewTransformBoundsPointsAndShapes(t *testing.T) {
	frame := sprite.Frame{
		Name:   "box",
		X:      0,
		Y:      0,
		W:      10,
		H:      20,
		Width:  10,
		Height: 20,
		Points: map[string]math2d.Vec2{
			"bottomLeft":  math2d.V2(0, 20),
			"bottomRight": math2d.V2(10, 20),
		},
		Shapes: [][]math2d.Vec2{
			{math2d.V2(0, 0), math2d.V2(10, 0), math2d.V2(10, 20), math2d.V2(0, 20)},
		},
	}

	sp := sprite.NewSprite(frame)
	sp.X, sp.Y = 30, 40
	sp.OriginX, sp.OriginY = 5, 10
	sp.Rotation = 0.25
	sp.ScaleX, sp.ScaleY = 2, 1.5
	sp.SkewX, sp.SkewY = 0.4, -0.15

	if got := sp.Skew(); got != math2d.V2(0.4, -0.15) {
		t.Fatalf("Skew() = %+v, want (0.4, -0.15)", got)
	}

	wantM := math2d.TRSSkew(sp.Pos(), sp.Rotation, sp.Scale(), sp.Skew()).
		Mul(math2d.Translate(-sp.OriginX, -sp.OriginY))
	gotM := sp.Transform()
	if !gotM.ApproxEqual(wantM, 1e-5) {
		t.Fatalf("Transform() = %+v, want %+v", gotM, wantM)
	}

	wantBounds := wantM.TransformRect(math2d.Rect{W: 10, H: 20})
	if gotB := sp.Bounds(); !gotB.ApproxEqual(wantBounds, 1e-4) {
		t.Fatalf("Bounds() = %+v, want %+v", gotB, wantBounds)
	}

	pt, ok := sp.PointWorld("bottomRight")
	if !ok {
		t.Fatal("PointWorld(bottomRight) returned false")
	}
	wantPt := wantM.TransformPoint(math2d.V2(10, 20))
	if !pt.ApproxEqual(wantPt, 1e-5) {
		t.Fatalf("PointWorld(bottomRight) = %+v, want %+v", pt, wantPt)
	}

	shapes := sp.ShapesWorld()
	if len(shapes) != 1 || len(shapes[0]) != 4 {
		t.Fatalf("ShapesWorld len = %d, want 1 quad", len(shapes))
	}
	for i, localPt := range frame.Shapes[0] {
		want := wantM.TransformPoint(localPt)
		if !shapes[0][i].ApproxEqual(want, 1e-5) {
			t.Errorf("ShapesWorld[0][%d] = %+v, want %+v", i, shapes[0][i], want)
		}
	}

	// Non-finite skew returns nil ShapesWorld and draws nothing.
	bad := sp
	bad.SkewX = float32(math.NaN())
	if got := bad.ShapesWorld(); got != nil {
		t.Fatalf("ShapesWorld with NaN skew = %v, want nil", got)
	}
}

func TestSpriteSkewRendersPixelsAndBreaksAtlasBatch(t *testing.T) {
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	atlas := &sprite.Atlas{
		Image: solidImageSource(16, 16, red),
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", W: 16, H: 16, Width: 16, Height: 16},
		},
	}

	// SkewX = pi/6 (30°): +Y tilts toward +X by sin(30°) = 0.5, cos(30°) ≈ 0.866.
	// Local (0..16, 0..16) anchored at (20, 10) maps:
	//   (0, 0)  -> (20, 10)
	//   (16, 0) -> (36, 10)
	//   (0, 16) -> (28, 23.86)
	//   (16,16) -> (44, 23.86)
	sp := sprite.NewSprite(atlas.Frames["box"])
	sp.X, sp.Y = 20, 10
	sp.SkewX = float32(math.Pi / 6)

	counter := &sprite.DrawCounter{}
	batch := &sprite.Batch{
		Atlas:   atlas,
		Sprites: []*sprite.Sprite{&sp},
		Stats:   counter,
	}

	var d core.Drawing
	batch.Draw(&d)

	if counter.AtlasCalls != 0 || counter.SingleCalls != 1 {
		t.Fatalf("skewed batch stats: AtlasCalls=%d SingleCalls=%d, want 0 and 1", counter.AtlasCalls, counter.SingleCalls)
	}
	if counter.Reasons[sprite.BreakSkew] != 1 {
		t.Fatalf("Reasons[BreakSkew] = %d, want 1 (all=%v)", counter.Reasons[sprite.BreakSkew], counter.Reasons)
	}

	img := softraster.RenderOps(64, 40, &d, softraster.Options{})

	// Point inside the top-left of the sheared parallelogram: (24, 12) -> local y≈2.3, x≈2.8 -> RED.
	if got := img.RGBAAt(24, 12); got != red {
		t.Fatalf("pixel (24, 12) = %v, want red %v", got, red)
	}
	// Point inside the shifted bottom-right region: (40, 22) -> local y≈13.86, x≈13.07 -> RED (would be empty without skew!).
	if got := img.RGBAAt(40, 22); got != red {
		t.Fatalf("pixel (40, 22) = %v, want red %v", got, red)
	}
	// Point to the bottom-left of the sheared edge: (22, 22) -> local x = 22 - 20 - 12*tan(30°) < 0 -> TRANSPARENT (would be red without skew!).
	if got := img.RGBAAt(22, 22); got.A != 0 {
		t.Fatalf("pixel (22, 22) = %v, want transparent", got)
	}

	// Verify unskewed sprites still stay on the DrawAtlas fast path.
	u1 := sprite.NewSprite(atlas.Frames["box"])
	u2 := sprite.NewSprite(atlas.Frames["box"])
	u2.X = 20
	fastCounter := &sprite.DrawCounter{}
	fastBatch := &sprite.Batch{
		Atlas:   atlas,
		Sprites: []*sprite.Sprite{&u1, &u2},
		Stats:   fastCounter,
	}
	var fd core.Drawing
	fastBatch.Draw(&fd)
	if fastCounter.AtlasCalls != 1 || fastCounter.AtlasSprites != 2 || fastCounter.SingleCalls != 0 {
		t.Fatalf("unskewed fast path stats = %+v, want 1 AtlasCall with 2 sprites", fastCounter)
	}
}
