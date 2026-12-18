package spatial_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// walkW is a west-facing frame that draws an east-facing frame's pixels mirrored: untrimmed 16x24, pivot (4, 24), the stored picture 10x20 at (2, 4).
var walkW = sprite.Frame{W: 10, H: 20, OffsetX: 2, OffsetY: 4, Width: 16, Height: 24, PivotX: 4, PivotY: 24, FlipX: true}

func TestSpriteBoundsFollowsTheFramesFlip(t *testing.T) {
	s := sprite.NewSprite(walkW)
	s.X, s.Y = 50, 60
	// The trimmed pixels draw mirrored about the pivot at x 42..52, y 40..60.
	if b := spatial.SpriteBounds(&s); !nearBounds(b, 42, 40, 10, 20) {
		t.Fatalf("SpriteBounds = %+v, want x 42..52, y 40..60", b)
	}
	view := core.Bounds{Size: core.Size{Width: 46, Height: 100}}
	if got := spatial.CullSprites(view, []*sprite.Sprite{&s}, nil); len(got) != 1 {
		t.Fatalf("CullSprites dropped a sprite whose pixels reach x 42..46 of the view")
	}

	// Every combination of frame and sprite flip, with scale and rotation, matches the corners Sprite.Transform draws.
	for _, frameFlip := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		for _, spriteFlip := range [][2]bool{{false, false}, {true, false}, {true, true}} {
			for _, rot := range []float32{0, 0.7} {
				f := walkW
				f.FlipX, f.FlipY = frameFlip[0], frameFlip[1]
				s := sprite.NewSprite(f)
				s.X, s.Y, s.ScaleX, s.ScaleY, s.Rotation = 30, -20, 1.5, -2, rot
				s.FlipX, s.FlipY = spriteFlip[0], spriteFlip[1]
				m := s.Transform()
				minX, minY := math.Inf(1), math.Inf(1)
				maxX, maxY := math.Inf(-1), math.Inf(-1)
				for _, c := range [][2]float32{{2, 4}, {12, 4}, {2, 24}, {12, 24}} {
					x := float64(m.A*c[0] + m.C*c[1] + m.Tx)
					y := float64(m.B*c[0] + m.D*c[1] + m.Ty)
					minX, maxX = min(minX, x), max(maxX, x)
					minY, maxY = min(minY, y), max(maxY, y)
				}
				if b := spatial.SpriteBounds(&s); !nearBounds(b, minX, minY, maxX-minX, maxY-minY) {
					t.Errorf("frame flip %v sprite flip %v rotation %v: SpriteBounds = %+v, want (%v, %v, %v, %v)", frameFlip, spriteFlip, rot, b, minX, minY, maxX-minX, maxY-minY)
				}
			}
		}
	}
}

func nearBounds(b core.Bounds, x, y, w, h float64) bool {
	near := func(a core.Points, b float64) bool { return math.Abs(float64(a)-b) < 1e-3 }
	return near(b.Origin.X, x) && near(b.Origin.Y, y) && near(b.Size.Width, w) && near(b.Size.Height, h)
}
