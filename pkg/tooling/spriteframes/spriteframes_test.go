package spriteframes_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/spriteframes"
)

var (
	green = color.NRGBA{G: 255, A: 255}
	red   = color.NRGBA{R: 220, G: 40, B: 30, A: 255}
)

// filled returns a w by h frame of c.
func filled(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// rect paints r on img with c.
func rect(img *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

// keyedSubject is a 12x12 green-screen frame with a red 6x6 subject at (3, 3), a key-green hole at (5, 5)-(7, 7) enclosed by it, and a ring of green-tinted pixels around it, as a render's anti-aliased edge leaves.
func keyedSubject() *image.NRGBA {
	img := filled(12, 12, green)
	rect(img, image.Rect(2, 2, 10, 10), color.NRGBA{R: 110, G: 200, B: 15, A: 255})
	rect(img, image.Rect(3, 3, 9, 9), red)
	rect(img, image.Rect(5, 5, 7, 7), green)
	return img
}

func TestChromaKeyClearsBackgroundAndEnclosedHoles(t *testing.T) {
	out, err := spriteframes.ChromaKey([]*image.NRGBA{keyedSubject()}, spriteframes.KeyOptions{Color: green, Tolerance: 40, Softness: 120, Despill: 1})
	if err != nil {
		t.Fatal(err)
	}
	f := out[0]
	for _, p := range []image.Point{{0, 0}, {11, 11}, {5, 5}, {6, 6}} {
		if a := f.NRGBAAt(p.X, p.Y).A; a != 0 {
			t.Errorf("key pixel %v alpha %d, want 0", p, a)
		}
	}
	if got := f.NRGBAAt(4, 4); got != red {
		t.Errorf("interior subject pixel = %v, want %v untouched", got, red)
	}
	b := f.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := f.NRGBAAt(x, y)
			if p.A == 0 {
				continue
			}
			if p.G > max(p.R, p.B) {
				t.Errorf("visible pixel (%d, %d) = %v keeps a green halo", x, y, p)
			}
		}
	}
	if ring := f.NRGBAAt(2, 2); ring.A == 0 || ring.A == 255 {
		t.Errorf("edge pixel alpha %d, want a soft edge between 0 and 255", ring.A)
	}
}

func TestChromaKeyWithoutDespillKeepsTint(t *testing.T) {
	out, err := spriteframes.ChromaKey([]*image.NRGBA{keyedSubject()}, spriteframes.KeyOptions{Color: green, Tolerance: 40, Softness: 120})
	if err != nil {
		t.Fatal(err)
	}
	if p := out[0].NRGBAAt(2, 2); p.G != 200 {
		t.Errorf("edge pixel = %v, want its green channel kept without despill", p)
	}
}

// antiAliased is a 40x40 frame on a green screen that brightens from left to right, with a red disc and a slanted purple bar drawn at 4x4 supersampling, so their edges blend with the screen two pixels deep, as a renderer's anti-aliasing leaves them.
func antiAliased() *image.NRGBA {
	const size, ss = 40, 4
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			screen := [3]float64{12 - 12*float64(x)/(size-1), 205 + 50*float64(x)/(size-1), 8}
			var sum [3]float64
			for sy := range ss {
				for sx := range ss {
					fx, fy := float64(x)+(float64(sx)+0.5)/ss, float64(y)+(float64(sy)+0.5)/ss
					c := screen
					switch {
					case (fx-13)*(fx-13)+(fy-20)*(fy-20) < 9*9:
						c = [3]float64{float64(red.R), float64(red.G), float64(red.B)}
					case fx > 25+0.2*fy && fx < 33+0.2*fy && fy > 6.3 && fy < 34.6:
						c = [3]float64{float64(purple.R), float64(purple.G), float64(purple.B)}
					}
					for i := range 3 {
						sum[i] += c[i]
					}
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(math.Round(sum[0] / ss / ss)), G: uint8(math.Round(sum[1] / ss / ss)), B: uint8(math.Round(sum[2] / ss / ss)), A: 255})
		}
	}
	return img
}

var purple = color.NRGBA{R: 120, G: 40, B: 160, A: 255}

func TestChromaKeyRemovesAntiAliasedFringe(t *testing.T) {
	out, err := spriteframes.ChromaKey([]*image.NRGBA{antiAliased()}, spriteframes.KeyOptions{Color: green, Tolerance: 56, Softness: 48, Despill: 1})
	if err != nil {
		t.Fatal(err)
	}
	f := out[0]
	soft := 0
	for y := range 40 {
		for x := range 40 {
			p := f.NRGBAAt(x, y)
			switch {
			case p.A == 0:
				if p != (color.NRGBA{}) {
					t.Errorf("transparent pixel (%d, %d) = %v keeps colour that filtering would bleed", x, y, p)
				}
				continue
			case p.A < 255:
				soft++
			}
			if p.G > max(p.R, p.B) {
				t.Errorf("visible pixel (%d, %d) = %v keeps a green fringe", x, y, p)
			}
			// Edges keep their subject's hue: red stays red rather than olive, purple stays purple rather than teal.
			if x < 24 && p.R <= max(p.G, p.B) {
				t.Errorf("red disc edge (%d, %d) = %v lost its hue", x, y, p)
			}
			if x >= 24 && p.B <= max(p.R, p.G) {
				t.Errorf("purple bar edge (%d, %d) = %v lost its hue", x, y, p)
			}
		}
	}
	if soft == 0 {
		t.Error("no partly transparent pixel left, want soft anti-aliased edges")
	}
	if got := f.NRGBAAt(13, 20); got != red {
		t.Errorf("disc centre = %v, want %v untouched", got, red)
	}
}

func TestChromaKeyThinLineKeepsHue(t *testing.T) {
	// A one-pixel line half purple, half screen has no interior colour to unmix against, so despill pulls green to the mean of red and blue, not to blue, which would turn it teal.
	src := filled(8, 8, green)
	rect(src, image.Rect(1, 4, 7, 5), color.NRGBA{R: 60, G: 148, B: 80, A: 255})
	out, err := spriteframes.ChromaKey([]*image.NRGBA{src}, spriteframes.KeyOptions{Color: green, Tolerance: 40, Softness: 120, Despill: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := out[0].NRGBAAt(3, 4); got.R != 60 || got.G != 70 || got.B != 80 || got.A == 0 || got.A == 255 {
		t.Fatalf("thin line pixel = %v, want {60 70 80} with a soft alpha", got)
	}
}

func TestChromaKeyKeepsHardEdgedPixelArt(t *testing.T) {
	black := color.NRGBA{A: 255}
	shade := color.NRGBA{R: 200, G: 36, B: 27, A: 255}
	yellow := color.NRGBA{R: 255, G: 255, A: 255}
	src := filled(16, 16, green)
	rect(src, image.Rect(2, 2, 13, 14), black)
	rect(src, image.Rect(3, 3, 14, 13), red)
	rect(src, image.Rect(3, 5, 4, 7), shade)
	rect(src, image.Rect(3, 8, 4, 9), yellow)
	rect(src, image.Rect(7, 7, 9, 9), green)
	for _, width := range []int{0, 1, 3} {
		out, err := spriteframes.ChromaKey([]*image.NRGBA{src}, spriteframes.KeyOptions{Color: green, Tolerance: 40, Softness: 120, Despill: 1, EdgeWidth: width})
		if err != nil {
			t.Fatal(err)
		}
		for y := range 16 {
			for x := range 16 {
				want := src.NRGBAAt(x, y)
				if want == green {
					want = color.NRGBA{}
				}
				if got := out[0].NRGBAAt(x, y); got != want {
					t.Errorf("edge width %d: pixel (%d, %d) = %v, want %v", width, x, y, got, want)
				}
			}
		}
	}
}

func TestChromaKeyRefusesBadDespill(t *testing.T) {
	if _, err := spriteframes.ChromaKey([]*image.NRGBA{filled(1, 1, red)}, spriteframes.KeyOptions{Despill: 1.5}); err == nil {
		t.Fatal("despill 1.5 accepted")
	}
	if _, err := spriteframes.ChromaKey([]*image.NRGBA{filled(1, 1, red)}, spriteframes.KeyOptions{EdgeWidth: -1}); err == nil {
		t.Fatal("edge width -1 accepted")
	}
	if _, err := spriteframes.ChromaKey(nil, spriteframes.KeyOptions{}); err == nil {
		t.Fatal("no frames accepted")
	}
}

// shade is a 4x4 opaque frame of grey v.
func shade(v uint8) *image.NRGBA { return filled(4, 4, color.NRGBA{R: v, G: v, B: v, A: 255}) }

func TestLoopSeamFindsPlantedPair(t *testing.T) {
	// Frames 1 and 5 are nearly the same pose; every other pair differs far more.
	frames := []*image.NRGBA{shade(0), shade(100), shade(140), shade(180), shade(220), shade(102), shade(250)}
	start, end, loop, err := spriteframes.LoopSeam(frames, spriteframes.SeamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if start != 1 || end != 5 {
		t.Fatalf("seam %d..%d, want 1..5", start, end)
	}
	if len(loop) != 4 || loop[0] != frames[1] || loop[3] != frames[4] {
		t.Fatalf("loop = %d frames, want frames 1 to 4", len(loop))
	}
}

func TestLoopSeamDropsDuplicateEnd(t *testing.T) {
	frames := []*image.NRGBA{shade(0), shade(80), shade(160), shade(240), shade(0)}
	start, end, loop, err := spriteframes.LoopSeam(frames, spriteframes.SeamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if start != 0 || end != 4 || len(loop) != 4 {
		t.Fatalf("seam %d..%d with %d frames, want 0..4 with the duplicate end dropped", start, end, len(loop))
	}
}

func TestLoopSeamRespectsBounds(t *testing.T) {
	frames := []*image.NRGBA{shade(0), shade(10), shade(200), shade(220), shade(0)}
	start, end, _, err := spriteframes.LoopSeam(frames, spriteframes.SeamOptions{MaxFrames: 3})
	if err != nil {
		t.Fatal(err)
	}
	if end-start > 3 || end-start < 2 {
		t.Fatalf("seam %d..%d outside 2 to 3 frames", start, end)
	}
	if _, _, _, err := spriteframes.LoopSeam(frames[:2], spriteframes.SeamOptions{}); err == nil {
		t.Fatal("two frames accepted for a loop of at least two")
	}
	if _, _, _, err := spriteframes.LoopSeam([]*image.NRGBA{shade(0), shade(1), filled(2, 2, red)}, spriteframes.SeamOptions{}); err == nil {
		t.Fatal("frames of different sizes accepted")
	}
}

// drifting is a 16x16 transparent frame with a 3x5 subject whose top-left is at (x, y).
func drifting(x, y int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	rect(img, image.Rect(x, y, x+3, y+5), red)
	return img
}

func TestAnchorKeepsDriftingSubjectOnBottomCenter(t *testing.T) {
	frames := []*image.NRGBA{drifting(1, 2), drifting(9, 4), drifting(5, 10)}
	// A wider frame sets the cell width; the narrow subjects must still sit centered on it.
	wide := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	rect(wide, image.Rect(2, 3, 9, 6), red)
	frames = append(frames, wide)
	out, err := spriteframes.Anchor(frames, spriteframes.AnchorBottomCenter)
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range out {
		if f.Bounds() != image.Rect(0, 0, 7, 5) {
			t.Fatalf("frame %d cell %v, want 7x5", i, f.Bounds())
		}
	}
	for i, f := range out[:3] {
		if f.NRGBAAt(2, 4) != red || f.NRGBAAt(4, 4) != red || f.NRGBAAt(1, 4).A != 0 || f.NRGBAAt(5, 4).A != 0 {
			t.Errorf("frame %d subject is not on the bottom center", i)
		}
	}
}

func TestAnchorCenter(t *testing.T) {
	small := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	rect(small, image.Rect(6, 6, 7, 7), red)
	big := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	rect(big, image.Rect(0, 0, 3, 3), red)
	out, err := spriteframes.Anchor([]*image.NRGBA{small, big}, spriteframes.AnchorCenter)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].NRGBAAt(1, 1) != red || alphaCount(out[0]) != 1 {
		t.Fatal("small subject is not centered in the 3x3 cell")
	}
}

func alphaCount(img *image.NRGBA) int {
	n := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			n++
		}
	}
	return n
}

func TestAnchorRefusesEmptyFrameAndUnknownMode(t *testing.T) {
	if _, err := spriteframes.Anchor([]*image.NRGBA{image.NewNRGBA(image.Rect(0, 0, 2, 2))}, spriteframes.AnchorCenter); err == nil {
		t.Fatal("fully transparent frame accepted")
	}
	if _, err := spriteframes.Anchor([]*image.NRGBA{filled(1, 1, red)}, "top-left"); err == nil {
		t.Fatal("unknown anchor accepted")
	}
}

func TestResizeNearestKeepsHardEdges(t *testing.T) {
	src := filled(4, 4, red)
	rect(src, image.Rect(2, 0, 4, 4), green)
	out, err := spriteframes.ResizeNearest([]*image.NRGBA{src}, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].NRGBAAt(0, 0) != red || out[0].NRGBAAt(1, 1) != green {
		t.Fatalf("resized = %v %v, want red then green with no blend", out[0].NRGBAAt(0, 0), out[0].NRGBAAt(1, 1))
	}
	if _, err := spriteframes.ResizeNearest([]*image.NRGBA{src}, 0, 2); err == nil {
		t.Fatal("zero width accepted")
	}
}
