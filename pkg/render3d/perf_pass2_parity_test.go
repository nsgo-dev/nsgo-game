package render3d

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand/v2"
	"sort"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func drawDrawRefRGBA8(img image.Image) []byte {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Rect, img, bounds.Min, draw.Src)
	return dst.Pix
}

func TestPass2_PixelBufferRGBA8Parity(t *testing.T) {
	ratios := []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444,
		image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440,
		image.YCbCrSubsampleRatio411,
		image.YCbCrSubsampleRatio410,
	}
	rects := []image.Rectangle{
		image.Rect(0, 0, 16, 16),
		image.Rect(0, 0, 17, 15),
		image.Rect(1, 1, 18, 16),
		image.Rect(-5, -3, 12, 11),
	}

	rng := rand.New(rand.NewPCG(42, 99))

	for _, ratio := range ratios {
		for _, r := range rects {
			img := image.NewYCbCr(r, ratio)
			for i := range img.Y {
				img.Y[i] = byte(rng.Uint32())
			}
			for i := range img.Cb {
				img.Cb[i] = byte(rng.Uint32())
				img.Cr[i] = byte(rng.Uint32())
			}

			// Test full image and odd/even sub-images.
			subRects := []image.Rectangle{r}
			if r.Dx() > 4 && r.Dy() > 4 {
				subRects = append(subRects,
					image.Rect(r.Min.X+1, r.Min.Y+1, r.Max.X-1, r.Max.Y-1),
					image.Rect(r.Min.X+2, r.Min.Y+1, r.Max.X-2, r.Max.Y-2),
				)
			}
			for _, sr := range subRects {
				sub := img.SubImage(sr)
				got, err := PixelBufferFromImageRGBA8(sub)
				if err != nil {
					t.Fatalf("YCbCr ratio=%v rect=%v: %v", ratio, sr, err)
				}
				want := drawDrawRefRGBA8(sub)
				if !bytes.Equal(got.Pixels, want) {
					t.Fatalf("YCbCr mismatch ratio=%v rect=%v", ratio, sr)
				}
			}

			// Test NYCbCrA with alpha plane.
			aImg := image.NewNYCbCrA(r, ratio)
			copy(aImg.Y, img.Y)
			copy(aImg.Cb, img.Cb)
			copy(aImg.Cr, img.Cr)
			for i := range aImg.A {
				aImg.A[i] = byte(rng.Uint32())
			}
			for _, sr := range subRects {
				sub := aImg.SubImage(sr)
				got, err := PixelBufferFromImageRGBA8(sub)
				if err != nil {
					t.Fatalf("NYCbCrA ratio=%v rect=%v: %v", ratio, sr, err)
				}
				want := drawDrawRefRGBA8(sub)
				if !bytes.Equal(got.Pixels, want) {
					t.Fatalf("NYCbCrA mismatch ratio=%v rect=%v", ratio, sr)
				}
			}
		}
	}

	// Test RGBA (exhaustive all (c, a) pairs including 0, 255, and c > a clamping).
	rgba := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			off := rgba.PixOffset(x, y)
			rgba.Pix[off+0] = uint8(x)
			rgba.Pix[off+1] = uint8((x * 7) & 0xff)
			rgba.Pix[off+2] = uint8(255 - x)
			rgba.Pix[off+3] = uint8(y)
		}
	}
	gotRGBA, err := PixelBufferFromImageRGBA8(rgba)
	if err != nil {
		t.Fatalf("RGBA: %v", err)
	}
	// Reference formula matching original pixelBufferRGBA8 RGBA branch.
	for y := range 256 {
		for x := range 256 {
			off := (y*256 + x) * 4
			sr, sg, sb, sa := rgba.Pix[off], rgba.Pix[off+1], rgba.Pix[off+2], rgba.Pix[off+3]
			var wr, wg, wb, wa uint8
			switch sa {
			case 0xff:
				wr, wg, wb, wa = sr, sg, sb, 0xff
			case 0:
			default:
				a := uint32(sa)
				wr = uint8(min(255, (uint32(sr)*0xffff/a)>>8))
				wg = uint8(min(255, (uint32(sg)*0xffff/a)>>8))
				wb = uint8(min(255, (uint32(sb)*0xffff/a)>>8))
				wa = sa
			}
			if gotRGBA.Pixels[off] != wr || gotRGBA.Pixels[off+1] != wg || gotRGBA.Pixels[off+2] != wb || gotRGBA.Pixels[off+3] != wa {
				t.Fatalf("RGBA mismatch at (%d,%d): got (%d,%d,%d,%d) want (%d,%d,%d,%d)",
					x, y, gotRGBA.Pixels[off], gotRGBA.Pixels[off+1], gotRGBA.Pixels[off+2], gotRGBA.Pixels[off+3],
					wr, wg, wb, wa)
			}
		}
	}

	// Test Gray, Gray16, and Paletted (with sub-images).
	gray := image.NewGray(image.Rect(2, 3, 21, 19))
	for i := range gray.Pix {
		gray.Pix[i] = byte(rng.Uint32())
	}
	if got, err := PixelBufferFromImageRGBA8(gray.SubImage(image.Rect(3, 5, 19, 17))); err != nil || !bytes.Equal(got.Pixels, drawDrawRefRGBA8(gray.SubImage(image.Rect(3, 5, 19, 17)))) {
		t.Fatalf("Gray parity failed: err=%v", err)
	}

	gray16 := image.NewGray16(image.Rect(0, 0, 19, 13))
	for i := range gray16.Pix {
		gray16.Pix[i] = byte(rng.Uint32())
	}
	if got, err := PixelBufferFromImageRGBA8(gray16.SubImage(image.Rect(1, 2, 17, 11))); err != nil || !bytes.Equal(got.Pixels, drawDrawRefRGBA8(gray16.SubImage(image.Rect(1, 2, 17, 11)))) {
		t.Fatalf("Gray16 parity failed: err=%v", err)
	}

	pal := make(color.Palette, 256)
	for i := range 256 {
		pal[i] = color.NRGBA{R: uint8(i), G: uint8(255 - i), B: uint8((i * 5) & 0xff), A: uint8((i * 11) & 0xff)}
	}
	pImg := image.NewPaletted(image.Rect(0, 0, 23, 17), pal)
	for i := range pImg.Pix {
		pImg.Pix[i] = byte(rng.Uint32())
	}
	if got, err := PixelBufferFromImageRGBA8(pImg.SubImage(image.Rect(3, 2, 20, 15))); err != nil || !bytes.Equal(got.Pixels, drawDrawRefRGBA8(pImg.SubImage(image.Rect(3, 2, 20, 15)))) {
		t.Fatalf("Paletted parity failed: err=%v", err)
	}
}

func refLinearToSRGBByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	// Exact binary search over linearToSRGBThresh.
	k := sort.Search(255, func(i int) bool { return v < linearToSRGBThresh[i] })
	return uint8(k)
}

func TestPass2_SRGB4KDownsampleBitExact(t *testing.T) {
	ensureSRGBLUTs()

	// Verify linearToSRGBByteFast around every single threshold boundary.
	for k := range 255 {
		th := linearToSRGBThresh[k]
		for _, probe := range []float64{math.Nextafter(th, 0), th, math.Nextafter(th, 1)} {
			got := linearToSRGBByteFast(probe)
			want := refLinearToSRGBByte(probe)
			if got != want {
				t.Fatalf("linearToSRGBByteFast(%g) at k=%d = %d, want %d", probe, k, got, want)
			}
		}
	}

	// Verify 2x2 sRGB box downsample bit-exactness on random + extreme RGBA8 textures.
	rng := rand.New(rand.NewPCG(7, 13))
	w, h := 128, 128
	src := make([]byte, w*h*4)
	for i := range src {
		src[i] = byte(rng.Uint32())
	}
	// Plant extreme 0/1/254/255 combos in first row.
	for dx := range 64 {
		src[dx*8+0] = byte(dx)
		src[dx*8+4] = byte(255 - dx)
		src[w*4+dx*8+0] = byte((dx * 3) & 0xff)
		src[w*4+dx*8+4] = byte((dx * 5) & 0xff)
	}

	got := downsamplePixelsBox(src, w, h, w/2, h/2, 4, true)
	for dy := range h / 2 {
		for dx := range w / 2 {
			i00 := (dy*2*w + dx*2) * 4
			i10 := i00 + 4
			i01 := i00 + w*4
			i11 := i01 + 4
			out := (dy*(w/2) + dx) * 4
			for ch := range 3 {
				avg := (srgbToLinearLUT[src[i00+ch]] + srgbToLinearLUT[src[i10+ch]] + srgbToLinearLUT[src[i01+ch]] + srgbToLinearLUT[src[i11+ch]]) * 0.25
				want := refLinearToSRGBByte(avg)
				if got[out+ch] != want {
					t.Fatalf("sRGB 2x2 mismatch at (%d,%d) ch=%d: got %d want %d", dx, dy, ch, got[out+ch], want)
				}
			}
			wantA := byte((int(src[i00+3]) + int(src[i10+3]) + int(src[i01+3]) + int(src[i11+3]) + 2) >> 2)
			if got[out+3] != wantA {
				t.Fatalf("alpha 2x2 mismatch at (%d,%d): got %d want %d", dx, dy, got[out+3], wantA)
			}
		}
	}
}

func TestPass2_AlphaCoverageBitExact(t *testing.T) {
	rng := rand.New(rand.NewPCG(101, 202))
	sizes := [][2]int{{1, 1}, {1, 7}, {7, 1}, {2, 2}, {15, 13}, {32, 32}}
	cutoffs := []float32{0.01, 0.25, 0.5, 128.0 / 255.0, 0.75, 0.99}

	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		px := make([]byte, w*h*4)
		for i := range w * h {
			px[i*4+0] = byte(rng.Uint32())
			px[i*4+1] = byte(rng.Uint32())
			px[i*4+2] = byte(rng.Uint32())
			switch rng.IntN(5) {
			case 0:
				px[i*4+3] = 0
			case 1:
				px[i*4+3] = 255
			default:
				px[i*4+3] = byte(rng.Uint32())
			}
		}
		for _, cutoff := range cutoffs {
			// Reference base coverage using forEachAlphaCell.
			ref := float64(cutoff) * 255
			wantPassing := 0
			forEachAlphaCell(px, w, h, func(cell [4]float64, xs, ys []int) {
				lo, hi := min(cell[0], cell[1], cell[2], cell[3]), max(cell[0], cell[1], cell[2], cell[3])
				switch {
				case hi < ref:
				case lo >= ref:
					wantPassing += len(xs) * len(ys)
				default:
					for _, sy := range ys {
						for _, sx := range xs {
							if blend(cell, coverageWeights[sy][sx]) >= ref {
								wantPassing++
							}
						}
					}
				}
			})

			cov, ok := newAlphaCoverage(px, w, h, 4, cutoff)
			if wantPassing == 0 {
				if ok {
					t.Fatalf("size=%v cutoff=%v: expected ok=false", sz, cutoff)
				}
				continue
			}
			if !ok {
				t.Fatalf("size=%v cutoff=%v: expected ok=true", sz, cutoff)
			}
			wantShare := float64(wantPassing) / float64(w*h*coverageSubsamples*coverageSubsamples)
			if cov.share != wantShare {
				t.Fatalf("size=%v cutoff=%v: share=%v want %v", sz, cutoff, cov.share, wantShare)
			}

			// Verify fitScale matches reference forEachAlphaCell histogram.
			gotScale := cov.fitScale(px, w, h)
			cov.release()

			refHist := make([]int32, coverageBuckets)
			overflow := coverageBuckets - 1
			bucket := func(s float64) int {
				if b := math.Ceil(s * coverageScaleSteps); b < float64(overflow) {
					return int(b)
				}
				return overflow
			}
			forEachAlphaCell(px, w, h, func(cell [4]float64, xs, ys []int) {
				if cell[0] == cell[1] && cell[1] == cell[2] && cell[2] == cell[3] {
					s := math.Inf(1)
					if cell[0] > 0 {
						s = ref / cell[0]
					}
					refHist[bucket(s)] += int32(len(xs) * len(ys))
					return
				}
				knees := newCellKnees(cell)
				for _, sy := range ys {
					for _, sx := range xs {
						refHist[bucket(passScale(cell, coverageWeights[sy][sx], &knees, ref))]++
					}
				}
			})
			for k := 1; k < overflow; k++ {
				refHist[k] += refHist[k-1]
			}
			target := wantShare * float64(w*h*coverageSubsamples*coverageSubsamples)
			dist := func(k int) float64 { return math.Abs(float64(refHist[k]) - target) }
			best := coverageScaleSteps
			bestDist := dist(best)
			above := sort.Search(overflow, func(k int) bool { return float64(refHist[k]) >= target })
			for _, k := range [2]int{above, above - 1} {
				if k >= 0 && k < overflow {
					if d := dist(k); d < bestDist {
						best, bestDist = k, d
					}
				}
			}
			wantScale := float64(best) / coverageScaleSteps
			if gotScale != wantScale {
				t.Fatalf("fitScale size=%v cutoff=%v: got %v want %v", sz, cutoff, gotScale, wantScale)
			}
		}
	}
}

func TestPass2_AppendFullVertexDataColorLUTExact(t *testing.T) {
	ensureSRGBLUTs()
	for i := range 256 {
		want := SRGBToLinearChannel(float32(i) / 255.0)
		if srgbByteToLinearF32LUT[i] != want {
			t.Fatalf("srgbByteToLinearF32LUT[%d] = %g, want %g", i, srgbByteToLinearF32LUT[i], want)
		}
	}
	// Verify fast path and general path produce identical bytes.
	sm := makeBenchSkinnedMesh(16)
	fastBytes := sm.AppendFullVertexData(nil)
	// Force general path by providing sRGB Colors instead of LinearColors (matching white).
	smGen := sm
	smGen.LinearColors = nil
	smGen.Colors = make([]core.Color, len(sm.Positions))
	for i := range smGen.Colors {
		smGen.Colors[i] = core.RGB(0xffffff)
	}
	genBytes := smGen.AppendFullVertexData(nil)
	if !bytes.Equal(fastBytes, genBytes) {
		t.Fatal("AppendFullVertexData fast path and general path produced different bytes for white color")
	}
}
