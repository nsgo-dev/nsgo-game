package scene_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSpriteToLocalAndHitTestWithSkew(t *testing.T) {
	frame := sprite.Frame{
		Name:   "panel",
		X:      0,
		Y:      0,
		W:      20,
		H:      16,
		Width:  20,
		Height: 16,
	}

	for _, flipX := range []bool{false, true} {
		for _, flipY := range []bool{false, true} {
			for _, frameFlipX := range []bool{false, true} {
				f := frame
				f.FlipX = frameFlipX

				sp := sprite.NewSprite(f)
				sp.X, sp.Y = 50, 35
				sp.OriginX, sp.OriginY = 6, 4
				sp.Rotation = 0.35
				sp.ScaleX, sp.ScaleY = 1.8, -1.25
				sp.SkewX, sp.SkewY = 0.45, -0.2
				sp.FlipX, sp.FlipY = flipX, flipY

				m := sp.Transform()
				localSamples := []math2d.Vec2{
					math2d.V2(0, 0),
					math2d.V2(20, 0),
					math2d.V2(0, 16),
					math2d.V2(20, 16),
					math2d.V2(7.5, 11.25),
				}
				for _, lp := range localSamples {
					wp := m.TransformPoint(lp)
					got, ok := scene.SpriteToLocal(&sp, core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)})
					if !ok {
						t.Fatalf("flip=(%v,%v) frameFlipX=%v lp=%+v: SpriteToLocal returned false", flipX, flipY, frameFlipX, lp)
					}
					if !(math.Abs(float64(got.X)-float64(lp.X)) <= 1e-3) || !(math.Abs(float64(got.Y)-float64(lp.Y)) <= 1e-3) {
						t.Fatalf("flip=(%v,%v) frameFlipX=%v: SpriteToLocal = %+v, want %+v", flipX, flipY, frameFlipX, got, lp)
					}
				}
			}
		}
	}

	// Scene.HitTest hits inside a skewed parallelogram and misses the unskewed corner outside it.
	atlas := &sprite.Atlas{
		Image: core.ImageSource{Size: core.Size{Width: 20, Height: 16}},
		Frames: map[string]sprite.Frame{
			"panel": frame,
		},
	}
	sp := sprite.NewSprite(frame)
	sp.X, sp.Y = 40, 20
	sp.SkewX = float32(math.Pi / 4) // 45° skew: (0, 16) -> (40 + 11.31, 20 + 11.31)
	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}

	sc := scene.NewScene(nil)
	layer := sc.AddLayer(scene.NewLayer("ui", scene.SpaceScreen, 0))
	layer.AddBatch(batch)

	insideWorld := sp.Transform().TransformPoint(math2d.V2(10, 8))
	if hit, ok := sc.HitTest(core.Point{X: core.Points(insideWorld.X), Y: core.Points(insideWorld.Y)}); !ok || hit.Sprite != &sp {
		t.Fatalf("HitTest inside skewed sprite = (%v, %v), want sprite hit", hit, ok)
	}
	// Bottom-left of the original unskewed rect (42, 30) is outside the 45°-skewed parallelogram.
	if hit, ok := sc.HitTest(core.Point{X: 42, Y: 30}); ok {
		t.Fatalf("HitTest outside skewed sprite at (42, 30) = %+v, want miss", hit)
	}
	// Shifted bottom-right (62, 30) is inside the 45°-skewed parallelogram.
	if hit, ok := sc.HitTest(core.Point{X: 62, Y: 30}); !ok || hit.Sprite != &sp {
		t.Fatalf("HitTest inside shifted skewed corner (62, 30) = (%v, %v), want hit", hit, ok)
	}

	// Singular skew (skewX = pi/2) and non-finite skew return false safely.
	singular := sp
	singular.SkewX = float32(math.Pi / 2)
	if _, ok := scene.SpriteToLocal(&singular, core.Point{X: 40, Y: 20}); ok {
		t.Fatal("SpriteToLocal on singular skewX=pi/2 returned true, want false")
	}
	bad := sp
	bad.SkewY = float32(math.NaN())
	if _, ok := scene.SpriteToLocal(&bad, core.Point{X: 40, Y: 20}); ok {
		t.Fatal("SpriteToLocal on NaN SkewY returned true, want false")
	}
}
