package sprite_test

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestFrameSubRectUntrimmed(t *testing.T) {
	f := sprite.Frame{Name: "hero", X: 10, Y: 20, W: 32, H: 24, Width: 32, Height: 24}

	sub := f.SubRect(4, 6, 12, 10)
	want := sprite.Frame{Name: "hero", X: 14, Y: 26, W: 12, H: 10, OffsetX: 0, OffsetY: 0, Width: 12, Height: 10}
	if !reflect.DeepEqual(sub, want) {
		t.Fatalf("SubRect = %+v, want %+v", sub, want)
	}

	// Fallback when Width and Height are both 0 (uses W, H as untrimmed bounds).
	noSize := sprite.Frame{Name: "raw", X: 10, Y: 20, W: 32, H: 24}
	subNoSize := noSize.SubRect(4, 6, 12, 10)
	wantNoSize := sprite.Frame{Name: "raw", X: 14, Y: 26, W: 12, H: 10, Width: 12, Height: 10}
	if !reflect.DeepEqual(subNoSize, wantNoSize) {
		t.Fatalf("SubRect (zero Width/Height) = %+v, want %+v", subNoSize, wantNoSize)
	}
}

func TestFrameSubRectTrimmed(t *testing.T) {
	// Trimmed frame: 16x16 untrimmed box with 8x10 pixels placed at offset (4, 3) from atlas (16, 0).
	// Opaque pixels cover [4, 12) x [3, 13) in untrimmed space.
	coin := sprite.Frame{
		Name: "coin", X: 16, Y: 0, W: 8, H: 10,
		OffsetX: 4, OffsetY: 3, Width: 16, Height: 16,
		FlipX: true,
	}

	// Overlapping top-left transparent margin + part of trimmed pixels.
	sub1 := coin.SubRect(2, 1, 10, 10) // [2, 12) x [1, 11) -> pixels [4, 12) x [3, 11)
	want1 := sprite.Frame{
		Name: "coin", X: 16, Y: 0, W: 8, H: 8,
		OffsetX: 2, OffsetY: 2, Width: 10, Height: 10,
		FlipX: true,
	}
	if !reflect.DeepEqual(sub1, want1) {
		t.Fatalf("SubRect overlap = %+v, want %+v", sub1, want1)
	}

	// Wholly inside the trimmed pixel region.
	sub2 := coin.SubRect(6, 5, 4, 4) // [6, 10) x [5, 9)
	want2 := sprite.Frame{
		Name: "coin", X: 18, Y: 2, W: 4, H: 4,
		OffsetX: 0, OffsetY: 0, Width: 4, Height: 4,
		FlipX: true,
	}
	if !reflect.DeepEqual(sub2, want2) {
		t.Fatalf("SubRect interior = %+v, want %+v", sub2, want2)
	}

	// Wholly inside the transparent trimmed margin: keeps clamped Width/Height, W=0 H=0.
	sub3 := coin.SubRect(0, 0, 3, 16)
	want3 := sprite.Frame{
		Name: "coin", X: 0, Y: 0, W: 0, H: 0,
		OffsetX: 0, OffsetY: 0, Width: 3, Height: 16,
		FlipX: true,
	}
	if !reflect.DeepEqual(sub3, want3) {
		t.Fatalf("SubRect margin-only = %+v, want %+v", sub3, want3)
	}
}

func TestFrameSubRectClampingAndEdgeCases(t *testing.T) {
	f := sprite.Frame{Name: "tile", X: 8, Y: 12, W: 16, H: 16, OffsetX: 2, OffsetY: 2, Width: 20, Height: 20}

	// Partially out-of-bounds on both negative and positive sides.
	clamped := f.SubRect(-5, -4, 15, 30) // clamped to [0, 10) x [0, 20) -> pixels [2, 10) x [2, 18)
	wantClamped := sprite.Frame{Name: "tile", X: 8, Y: 12, W: 8, H: 16, OffsetX: 2, OffsetY: 2, Width: 10, Height: 20}
	if !reflect.DeepEqual(clamped, wantClamped) {
		t.Fatalf("clamped SubRect = %+v, want %+v", clamped, wantClamped)
	}

	// Completely out-of-bounds and invalid inputs consistently return exact zero Frame{}.
	for _, tc := range []struct {
		name       string
		x, y, w, h float32
	}{
		{"right_outside", 20, 0, 5, 5},
		{"bottom_outside", 0, 25, 5, 5},
		{"left_outside", -10, 0, 5, 5},
		{"zero_w", 0, 0, 0, 10},
		{"zero_h", 0, 0, 10, 0},
		{"neg_w", 2, 2, -4, 4},
		{"neg_h", 2, 2, 4, -4},
		{"nan_x", float32(math.NaN()), 0, 4, 4},
		{"nan_w", 0, 0, float32(math.NaN()), 4},
		{"inf_y", 0, float32(math.Inf(1)), 4, 4},
		{"inf_h", 0, 0, 4, float32(math.Inf(1))},
	} {
		got := f.SubRect(tc.x, tc.y, tc.w, tc.h)
		if !reflect.DeepEqual(got, sprite.Frame{}) {
			t.Errorf("%s: got %+v, want zero Frame{}", tc.name, got)
		}
	}

	// Bottom-right trim margin overlap + chained SubRect(...).SubRect(...) on trimmed frame.
	// f has untrimmed 20x20, trimmed 16x16 at Offset(2, 2) -> pixels cover [2, 18) x [2, 18).
	brOverlap := f.SubRect(10, 12, 10, 8) // [10, 20) x [12, 20) -> pixels [10, 18) x [12, 18)
	wantBR := sprite.Frame{Name: "tile", X: 16, Y: 22, W: 8, H: 6, OffsetX: 0, OffsetY: 0, Width: 10, Height: 8}
	if !reflect.DeepEqual(brOverlap, wantBR) {
		t.Fatalf("bottom-right trim overlap = %+v, want %+v", brOverlap, wantBR)
	}
	// Chained SubRect: first crop [1, 19) x [1, 19) (18x18 with Offset(1,1)), then crop [3, 15) x [4, 14) inside that.
	// Composed rect in original untrimmed coords is [4, 16) x [5, 15).
	chained := f.SubRect(1, 1, 18, 18).SubRect(3, 4, 12, 10)
	direct := f.SubRect(4, 5, 12, 10)
	if !reflect.DeepEqual(chained, direct) {
		t.Fatalf("chained SubRect = %+v, want direct %+v", chained, direct)
	}
	// Chained SubRect with top-left margin preserved across both steps.
	chainedMargin := f.SubRect(0, 0, 10, 10).SubRect(1, 1, 8, 8)
	directMargin := f.SubRect(1, 1, 8, 8)
	if !reflect.DeepEqual(chainedMargin, directMargin) {
		t.Fatalf("chained margin SubRect = %+v, want direct %+v", chainedMargin, directMargin)
	}

	// Empty / NaN source frame never panics.
	if got := (sprite.Frame{}).SubRect(0, 0, 10, 10); got.W != 0 || got.H != 0 {
		t.Fatalf("empty frame SubRect = %+v, want empty", got)
	}
	nanFrame := sprite.Frame{X: float32(math.NaN()), W: 10, H: 10, Width: 10, Height: 10}
	if got := nanFrame.SubRect(0, 0, 5, 5); got.W != 0 || got.H != 0 {
		t.Fatalf("NaN frame SubRect = %+v, want empty", got)
	}
}

func TestFrameSubRectRendersExactTrimmedPixels(t *testing.T) {
	// 16x16 atlas image: place an 8x8 quadrant-colored frame at (4, 4) representing a trimmed 12x12 frame with Offset(2, 2).
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	green := color.RGBA{R: 30, G: 210, B: 30, A: 255}
	blue := color.RGBA{R: 30, G: 60, B: 230, A: 255}
	yellow := color.RGBA{R: 240, G: 220, B: 20, A: 255}
	for y := range 8 {
		for x := range 8 {
			c := red
			switch {
			case x >= 4 && y < 4:
				c = green
			case x < 4 && y >= 4:
				c = blue
			case x >= 4 && y >= 4:
				c = yellow
			}
			img.SetRGBA(4+x, 4+y, c)
		}
	}
	atlas := &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Size: core.Size{Width: 16, Height: 16}},
	}
	full := sprite.Frame{Name: "quad", X: 4, Y: 4, W: 8, H: 8, OffsetX: 2, OffsetY: 2, Width: 12, Height: 12}

	// Crop bottom-right 6x6 of the untrimmed 12x12 box -> [6, 12) x [6, 12).
	// That captures the 4x4 yellow quadrant at Offset(0, 0) inside a 6x6 untrimmed box.
	br := full.SubRect(6, 6, 6, 6)
	s := sprite.NewSprite(br)
	var d core.Drawing
	(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}).Draw(&d)

	out, err := softraster.RenderRGBA(&d, 8, 8, 0)
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}
	if got := out.RGBAAt(2, 2); got != yellow {
		t.Fatalf("pixel (2,2) = %v, want yellow %v", got, yellow)
	}
	if got := out.RGBAAt(5, 5); got.A != 0 {
		t.Fatalf("trimmed border pixel (5,5) = %v, want transparent", got)
	}
}
