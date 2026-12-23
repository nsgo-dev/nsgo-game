package sprite_test

import (
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// batchAlphaRow draws a row of white 1x1 sprites tinted with tint, one per alpha, with Batch.Alpha set to batchAlpha, and returns each pixel's alpha.
func batchAlphaRow(t *testing.T, batchAlpha float32, tint core.Color, alphas ...float32) []uint8 {
	t.Helper()
	px := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(px.Pix, []byte{0xff, 0xff, 0xff, 0xff})
	f := sprite.Frame{Name: "f", W: 1, H: 1, Width: 1, Height: 1}
	atlas := &sprite.Atlas{Image: core.ImageSource{Pixels: px}, Frames: map[string]sprite.Frame{"f": f}}
	sprites := make([]*sprite.Sprite, len(alphas))
	for i, a := range alphas {
		s := sprite.NewSprite(f)
		s.X, s.Alpha, s.Tint = float32(i), a, tint
		sprites[i] = &s
	}
	b := &sprite.Batch{Atlas: atlas, Sprites: sprites, Alpha: batchAlpha}
	d := core.NewDrawing(nil)
	b.Draw(d)
	for i, a := range alphas {
		if got := sprites[i].Alpha; got != a && !(math.IsNaN(float64(got)) && math.IsNaN(float64(a))) {
			t.Fatalf("sprite %d: Draw changed Alpha from %v to %v", i, a, got)
		}
	}
	img := gametest.RenderOps(len(alphas), 1, d)
	out := make([]uint8, len(alphas))
	for i := range alphas {
		out[i] = img.RGBAAt(i, 0).A
	}
	return out
}

// TestBatchAlphaFadesEverySprite checks that Batch.Alpha fades an opaque and a faded sprite alike, whether each draws alone or in a DrawAtlas run (#4760).
func TestBatchAlphaFadesEverySprite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		alphas []float32
		want   []uint8
	}{
		{"opaque then faded", []float32{1, 0.9}, []uint8{128, 115}},
		{"runs", []float32{1, 1, 0.9, 0.9}, []uint8{128, 128, 115, 115}},
		{"mixed run", []float32{0.9, 1, 0.9}, []uint8{115, 128, 115}},
		{"run of one", []float32{0.9}, []uint8{115}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := batchAlphaRow(t, 0.5, 0, tc.alphas...)
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("alphas = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestBatchAlphaFadesSpritesDrawnAlone checks Batch.Alpha on sprites that leave DrawAtlas: a tint draws each sprite on its own.
func TestBatchAlphaFadesSpritesDrawnAlone(t *testing.T) {
	got := batchAlphaRow(t, 0.5, core.RGB(0xff0000), 1, 0.9)
	if got[0] != 128 || got[1] != 115 {
		t.Fatalf("alphas = %v, want [128 115]", got)
	}
}

// TestBatchAlphaRange checks that the zero value and values of 1 and above leave the sprites' own Alpha, and that a negative or non-finite Batch.Alpha draws nothing.
func TestBatchAlphaRange(t *testing.T) {
	for _, tc := range []struct {
		alpha float32
		want  []uint8
	}{
		{0, []uint8{255, 229}},
		{1, []uint8{255, 229}},
		{2, []uint8{255, 229}},
		{float32(math.Inf(1)), []uint8{0, 0}},
		{-0.5, []uint8{0, 0}},
		{float32(math.NaN()), []uint8{0, 0}},
	} {
		got := batchAlphaRow(t, tc.alpha, 0, 1, 0.9)
		if got[0] != tc.want[0] || got[1] != tc.want[1] {
			t.Errorf("Batch.Alpha %v: alphas = %v, want %v", tc.alpha, got, tc.want)
		}
	}
}
