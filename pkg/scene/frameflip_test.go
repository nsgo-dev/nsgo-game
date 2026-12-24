package scene_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSpriteHitFollowsTheFramesFlip(t *testing.T) {
	// A west-facing frame that draws an east-facing frame's pixels mirrored: untrimmed 16x24, pivot (4, 24).
	walkW := sprite.Frame{W: 10, H: 20, OffsetX: 2, OffsetY: 4, Width: 16, Height: 24, PivotX: 4, PivotY: 24, FlipX: true}
	s := sprite.NewSprite(walkW)
	s.X, s.Y = 50, 60
	// Its untrimmed box draws at x 38..54, mirrored about the pivot.
	if !scene.SpriteContains(&s, core.Point{X: 40, Y: 50}) {
		t.Fatalf("(40, 50) inside the drawn box x 38..54 misses")
	}
	if scene.SpriteContains(&s, core.Point{X: 56, Y: 50}) {
		t.Fatalf("(56, 50) outside the drawn box x 38..54 hits")
	}

	// SpriteToLocal inverts Sprite.Transform for every combination of frame and sprite flip, with scale and rotation.
	for _, frameFlip := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		for _, spriteFlip := range [][2]bool{{false, false}, {true, false}, {true, true}} {
			for _, rot := range []float32{0, 0.7} {
				f := walkW
				f.FlipX, f.FlipY = frameFlip[0], frameFlip[1]
				s := sprite.NewSprite(f)
				s.X, s.Y, s.ScaleX, s.ScaleY, s.Rotation = 30, -20, 1.5, -2, rot
				s.FlipX, s.FlipY = spriteFlip[0], spriteFlip[1]
				m := s.Transform()
				u, v := float32(3), float32(17)
				p := core.Point{X: core.Points(m.A*u + m.C*v + m.Tx), Y: core.Points(m.B*u + m.D*v + m.Ty)}
				got, ok := scene.SpriteToLocal(&s, p)
				if !ok || !(math.Abs(float64(got.X)-3) <= 1e-3) || !(math.Abs(float64(got.Y)-17) <= 1e-3) {
					t.Errorf("frame flip %v sprite flip %v rotation %v: SpriteToLocal = %v, %v, want (3, 17)", frameFlip, spriteFlip, rot, got, ok)
				}
			}
		}
	}
}
