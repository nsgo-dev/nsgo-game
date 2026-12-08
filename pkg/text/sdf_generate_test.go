package text

import (
	"bytes"
	"math"
	"testing"
)

func generateSDFReference(alpha []uint8, width, height, distanceRange int) []uint8 {
	if width <= 0 || height <= 0 || len(alpha) < width*height {
		return nil
	}
	if distanceRange <= 0 {
		distanceRange = 4
	}
	out := make([]uint8, width*height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			inside := alpha[y*width+x] >= 128
			best := float64(distanceRange)
			for yy := max(0, y-distanceRange); yy < min(height, y+distanceRange+1); yy++ {
				for xx := max(0, x-distanceRange); xx < min(width, x+distanceRange+1); xx++ {
					if (alpha[yy*width+xx] >= 128) != inside {
						d := math.Hypot(float64(xx-x), float64(yy-y))
						if d < best {
							best = d
						}
					}
				}
			}
			var v int
			if inside {
				v = 128 + int((best/float64(distanceRange))*127)
			} else {
				v = 128 - int((best/float64(distanceRange))*127)
			}
			v = min(255, max(0, v))
			out[y*width+x] = uint8(v)
		}
	}
	return out
}

func TestGenerateSDF(t *testing.T) {
	a := []uint8{0, 0, 0, 0, 255, 255, 0, 0, 255, 255, 0, 0, 0, 0, 0, 0}
	s := GenerateSDF(a, 4, 4, 2)
	if len(s) != 16 || s[0] >= 128 || s[1] >= 128 {
		t.Fatalf("%v", s)
	}
	if s[5] <= 128 {
		t.Fatalf("inside distance %d", s[5])
	}
}

func TestGenerateSDFExactParity(t *testing.T) {
	makeRandom := func(w, h int, seed uint32, density uint32) []uint8 {
		buf := make([]uint8, w*h)
		s := seed
		for i := range buf {
			s = s*1664525 + 1013904223
			if (s >> 24) < density {
				buf[i] = 255
			}
		}
		return buf
	}
	makeFilled := func(w, h int, v uint8) []uint8 {
		buf := make([]uint8, w*h)
		for i := range buf {
			buf[i] = v
		}
		return buf
	}
	makeRing := func(w, h int) []uint8 {
		buf := make([]uint8, w*h)
		cx, cy := w/2, h/2
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				d2 := (x-cx)*(x-cx) + (y-cy)*(y-cy)
				if d2 <= 100 && d2 >= 25 {
					buf[y*w+x] = 255
				}
			}
		}
		return buf
	}

	cases := []struct {
		name      string
		alpha     []uint8
		w, h, rng int
	}{
		{"invalid_dims", []uint8{0}, 0, 1, 4},
		{"short_alpha", []uint8{0, 0}, 2, 2, 4},
		{"all_empty_4x4", makeFilled(4, 4, 0), 4, 4, 4},
		{"all_filled_4x4", makeFilled(4, 4, 255), 4, 4, 4},
		{"single_pixel_empty", []uint8{0}, 1, 1, 2},
		{"single_pixel_filled", []uint8{128}, 1, 1, 2},
		{"1x7_row", []uint8{0, 0, 255, 0, 0, 0, 255}, 7, 1, 3},
		{"7x1_col", []uint8{0, 0, 255, 0, 0, 0, 255}, 1, 7, 3},
		{"range_default", makeRandom(16, 16, 1, 80), 16, 16, 0},
		{"range_exceeds_dim", makeRandom(8, 8, 2, 64), 8, 8, 32},
		{"ring_32x32_r8", makeRing(32, 32), 32, 32, 8},
		{"ring_32x32_r16", makeRing(32, 32), 32, 32, 16},
		{"sparse_24x20_r6", makeRandom(24, 20, 3, 20), 24, 20, 6},
		{"dense_20x24_r10", makeRandom(20, 24, 4, 230), 20, 24, 10},
		{"balanced_31x29_r12", makeRandom(31, 29, 5, 128), 31, 29, 12},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := GenerateSDF(tc.alpha, tc.w, tc.h, tc.rng)
			want := generateSDFReference(tc.alpha, tc.w, tc.h, tc.rng)
			if !bytes.Equal(got, want) {
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("mismatch at idx %d (%d,%d): got %d, want %d", i, i%tc.w, i/tc.w, got[i], want[i])
					}
				}
			}
		})
	}
}

func BenchmarkGenerateSDF(b *testing.B) {
	const w, h, distRange = 128, 128, 16
	alpha := make([]uint8, w*h)
	cx, cy, rOuter2, rInner2 := w/2, h/2, 42*42, 20*20
	for y := 0; y < h; y++ {
		dy := y - cy
		for x := 0; x < w; x++ {
			dx := x - cx
			d2 := dx*dx + dy*dy
			if d2 <= rOuter2 && d2 >= rInner2 {
				alpha[y*w+x] = 255
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = GenerateSDF(alpha, w, h, distRange)
	}
}
