package render3d

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func Test5255_RGBAUnpremulExactAndInPlace(t *testing.T) {
	// Exhaustive 256x256 (c, a) test for both non-owned copy and owned in-place conversion,
	// including dirty destination buffer to verify zero-alpha pixels are explicitly zeroed.
	src := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			off := src.PixOffset(x, y)
			src.Pix[off+0] = uint8(x)
			src.Pix[off+1] = uint8((x * 13) & 0xff)
			src.Pix[off+2] = uint8(255 - x)
			src.Pix[off+3] = uint8(y)
		}
	}

	dirty := bytes.Repeat([]byte{0xab}, 256*256*4)
	gotCopy := pixelBufferRGBA8Into(dirty, src, src.Bounds(), false)

	ownedImg := image.NewRGBA(src.Bounds())
	copy(ownedImg.Pix, src.Pix)
	gotOwned := pixelBufferRGBA8Into(nil, ownedImg, ownedImg.Bounds(), true)

	if len(gotOwned.Pixels) == 0 || &gotOwned.Pixels[0] != &ownedImg.Pix[0] {
		t.Fatal("expected owned tightly packed *image.RGBA to convert in place without reallocating")
	}

	for y := range 256 {
		for x := range 256 {
			off := (y*256 + x) * 4
			sr, sg, sb, sa := src.Pix[off], src.Pix[off+1], src.Pix[off+2], src.Pix[off+3]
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
			for _, tc := range []struct {
				name string
				px   []byte
			}{
				{"copy", gotCopy.Pixels},
				{"in-place", gotOwned.Pixels},
			} {
				if tc.px[off] != wr || tc.px[off+1] != wg || tc.px[off+2] != wb || tc.px[off+3] != wa {
					t.Fatalf("%s RGBA mismatch at (%d,%d): got (%d,%d,%d,%d), want (%d,%d,%d,%d)",
						tc.name, x, y, tc.px[off], tc.px[off+1], tc.px[off+2], tc.px[off+3], wr, wg, wb, wa)
				}
			}
		}
	}

	// Verify opaque fast path on both full image and non-zero Rect.Min sub-image.
	opaque := image.NewRGBA(image.Rect(3, 5, 35, 29))
	for y := 5; y < 29; y++ {
		for x := 3; x < 35; x++ {
			opaque.SetRGBA(x, y, color.RGBA{R: uint8(x * 7), G: uint8(y * 9), B: uint8(x ^ y), A: 255})
		}
	}
	sub := opaque.SubImage(image.Rect(6, 7, 29, 25))
	gotSub, err := PixelBufferFromImageRGBA8(sub)
	if err != nil {
		t.Fatalf("opaque RGBA sub-image: %v", err)
	}
	if !bytes.Equal(gotSub.Pixels, drawDrawRefRGBA8(sub)) {
		t.Fatal("opaque RGBA sub-image mismatch")
	}
}

func Test5255_YCbCrAndNYCbCrAAllSubsamplingAndEdges(t *testing.T) {
	// Verify yCbCrYTab + yCbCrClampTab matches color.YCbCrToRGB across sampled full cube + all extreme corners.
	for _, yv := range []uint8{0, 1, 16, 127, 128, 235, 254, 255} {
		for _, cb := range []uint8{0, 1, 64, 127, 128, 129, 192, 254, 255} {
			for _, cr := range []uint8{0, 1, 64, 127, 128, 129, 192, 254, 255} {
				wr, wg, wb := color.YCbCrToRGB(yv, cb, cr)
				var dst [4]byte
				writeYCbCrPixel(dst[:], yv, cb, cr, 0xff)
				if dst[0] != wr || dst[1] != wg || dst[2] != wb || dst[3] != 0xff {
					t.Fatalf("YCbCr(%d,%d,%d) = %v, want (%d,%d,%d,255)", yv, cb, cr, dst, wr, wg, wb)
				}
			}
		}
	}

	ratios := []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444,
		image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440,
		image.YCbCrSubsampleRatio411,
		image.YCbCrSubsampleRatio410,
	}
	rects := []image.Rectangle{
		image.Rect(0, 0, 1, 1),
		image.Rect(0, 0, 1, 7),
		image.Rect(0, 0, 7, 1),
		image.Rect(0, 0, 16, 16),
		image.Rect(0, 0, 17, 15),
		image.Rect(1, 1, 18, 18),
		image.Rect(1, 2, 16, 15),
		image.Rect(2, 1, 17, 16),
		image.Rect(-5, -3, 12, 11),
	}
	rng := rand.New(rand.NewPCG(5255, 1))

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

			subRects := []image.Rectangle{r}
			if r.Dx() > 4 && r.Dy() > 4 {
				subRects = append(subRects,
					image.Rect(r.Min.X+1, r.Min.Y+1, r.Max.X-1, r.Max.Y-1),
					image.Rect(r.Min.X+1, r.Min.Y+2, r.Max.X-2, r.Max.Y-1),
					image.Rect(r.Min.X+2, r.Min.Y+1, r.Max.X-1, r.Max.Y-2),
				)
			}
			for _, sr := range subRects {
				sub := img.SubImage(sr)
				dirty := bytes.Repeat([]byte{0x55}, sr.Dx()*sr.Dy()*4)
				got := pixelBufferRGBA8Into(dirty, sub, sub.Bounds(), false)
				want := drawDrawRefRGBA8(sub)
				if !bytes.Equal(got.Pixels, want) {
					t.Fatalf("YCbCr mismatch ratio=%v full=%v sub=%v", ratio, r, sr)
				}
			}

			aImg := image.NewNYCbCrA(r, ratio)
			copy(aImg.Y, img.Y)
			copy(aImg.Cb, img.Cb)
			copy(aImg.Cr, img.Cr)
			for i := range aImg.A {
				switch rng.IntN(4) {
				case 0:
					aImg.A[i] = 0
				case 1:
					aImg.A[i] = 255
				default:
					aImg.A[i] = byte(rng.Uint32())
				}
			}
			for _, sr := range subRects {
				sub := aImg.SubImage(sr)
				dirty := bytes.Repeat([]byte{0x55}, sr.Dx()*sr.Dy()*4)
				got := pixelBufferRGBA8Into(dirty, sub, sub.Bounds(), false)
				want := drawDrawRefRGBA8(sub)
				if !bytes.Equal(got.Pixels, want) {
					t.Fatalf("NYCbCrA mismatch ratio=%v full=%v sub=%v", ratio, r, sr)
				}
			}
		}
	}
}

func Test5255_AllConcreteImageTypesParityAndDirtyBuffer(t *testing.T) {
	rng := rand.New(rand.NewPCG(5255, 2))

	// 1. *image.NRGBA64 (opaque, zero alpha, partial alpha, odd sub-image).
	n64 := image.NewNRGBA64(image.Rect(2, 3, 25, 21))
	for y := 3; y < 21; y++ {
		for x := 2; x < 25; x++ {
			var a uint16
			switch (x + y) % 4 {
			case 0:
				a = 0
			case 1:
				a = 0xffff
			default:
				a = uint16(rng.Uint32() & 0xffff)
			}
			n64.SetNRGBA64(x, y, color.NRGBA64{
				R: uint16(rng.Uint32() & 0xffff),
				G: uint16(rng.Uint32() & 0xffff),
				B: uint16(rng.Uint32() & 0xffff),
				A: a,
			})
		}
	}
	subN64 := n64.SubImage(image.Rect(3, 5, 22, 19))
	gotN64 := pixelBufferRGBA8Into(bytes.Repeat([]byte{0xee}, subN64.Bounds().Dx()*subN64.Bounds().Dy()*4), subN64, subN64.Bounds(), false)
	if !bytes.Equal(gotN64.Pixels, drawDrawRefRGBA8(subN64)) {
		t.Fatal("NRGBA64 sub-image parity failed")
	}

	// 2. *image.RGBA64 (valid premultiplied + opaque + zero alpha + sub-image).
	r64 := image.NewRGBA64(image.Rect(1, 2, 24, 20))
	for y := 2; y < 20; y++ {
		for x := 1; x < 24; x++ {
			var a uint16
			switch (x + y) % 4 {
			case 0:
				a = 0
			case 1:
				a = 0xffff
			default:
				a = uint16(1 + rng.IntN(0xfffe))
			}
			var rr, gg, bb uint16
			if a > 0 {
				rr = uint16(rng.IntN(int(a) + 1))
				gg = uint16(rng.IntN(int(a) + 1))
				bb = uint16(rng.IntN(int(a) + 1))
			}
			r64.SetRGBA64(x, y, color.RGBA64{R: rr, G: gg, B: bb, A: a})
		}
	}
	subR64 := r64.SubImage(image.Rect(4, 3, 21, 18))
	gotR64 := pixelBufferRGBA8Into(bytes.Repeat([]byte{0xee}, subR64.Bounds().Dx()*subR64.Bounds().Dy()*4), subR64, subR64.Bounds(), false)
	if !bytes.Equal(gotR64.Pixels, drawDrawRefRGBA8(subR64)) {
		t.Fatal("RGBA64 sub-image parity failed")
	}

	// 3. *FloatImage (below 0, above 1, zero/partial/opaque alpha, sub-image).
	fi := NewFloatImage(image.Rect(1, 1, 18, 16))
	for y := 1; y < 16; y++ {
		for x := 1; x < 18; x++ {
			i := fi.PixOffset(x, y)
			fi.Pix[i+0] = float32(rng.Float64()*1.4 - 0.2)
			fi.Pix[i+1] = float32(rng.Float64()*1.4 - 0.2)
			fi.Pix[i+2] = float32(rng.Float64()*1.4 - 0.2)
			switch (x + y) % 4 {
			case 0:
				fi.Pix[i+3] = 0
			case 1:
				fi.Pix[i+3] = 1
			default:
				fi.Pix[i+3] = float32(rng.Float64())
			}
		}
	}
	subFI := fi.SubImage(image.Rect(2, 3, 15, 14))
	gotFI := pixelBufferRGBA8Into(bytes.Repeat([]byte{0xee}, subFI.Bounds().Dx()*subFI.Bounds().Dy()*4), subFI, subFI.Bounds(), false)
	if !bytes.Equal(gotFI.Pixels, drawDrawRefRGBA8(subFI)) {
		t.Fatal("FloatImage sub-image parity failed")
	}

	// 4. *image.Paletted with < 256 palette entries, A=0 with non-zero RGB, odd width.
	pal := color.Palette{
		color.NRGBA{R: 200, G: 100, B: 50, A: 0},
		color.NRGBA{R: 12, G: 34, B: 56, A: 255},
		color.NRGBA{R: 120, G: 80, B: 40, A: 128},
		color.RGBA{R: 60, G: 30, B: 15, A: 120},
	}
	pImg := image.NewPaletted(image.Rect(0, 0, 17, 13), pal)
	for i := range pImg.Pix {
		pImg.Pix[i] = byte(rng.IntN(len(pal)))
	}
	subPal := pImg.SubImage(image.Rect(1, 2, 16, 11))
	gotPal := pixelBufferRGBA8Into(bytes.Repeat([]byte{0xee}, subPal.Bounds().Dx()*subPal.Bounds().Dy()*4), subPal, subPal.Bounds(), false)
	if !bytes.Equal(gotPal.Pixels, drawDrawRefRGBA8(subPal)) {
		t.Fatal("Paletted sub-image parity failed")
	}

	// 5. *image.Gray and *image.Gray16 with odd widths.
	gray := image.NewGray(image.Rect(0, 0, 19, 11))
	for i := range gray.Pix {
		gray.Pix[i] = byte(rng.Uint32())
	}
	subGray := gray.SubImage(image.Rect(1, 1, 18, 10))
	gotGray := pixelBufferRGBA8Into(bytes.Repeat([]byte{0xee}, subGray.Bounds().Dx()*subGray.Bounds().Dy()*4), subGray, subGray.Bounds(), false)
	if !bytes.Equal(gotGray.Pixels, drawDrawRefRGBA8(subGray)) {
		t.Fatal("Gray sub-image parity failed")
	}

	gray16 := image.NewGray16(image.Rect(0, 0, 19, 11))
	for i := range gray16.Pix {
		gray16.Pix[i] = byte(rng.Uint32())
	}
	subGray16 := gray16.SubImage(image.Rect(2, 1, 17, 10))
	gotGray16 := pixelBufferRGBA8Into(bytes.Repeat([]byte{0xee}, subGray16.Bounds().Dx()*subGray16.Bounds().Dy()*4), subGray16, subGray16.Bounds(), false)
	if !bytes.Equal(gotGray16.Pixels, drawDrawRefRGBA8(subGray16)) {
		t.Fatal("Gray16 sub-image parity failed")
	}
}

func Test5255_EncodedImageZeroCopyAndIsolation(t *testing.T) {
	opaque := makeBenchOpaqueRGBA(37, 29)
	alpha := makeBenchNRGBA(37, 29)
	deep := makeBenchNRGBA64(19, 13)

	var jpgBuf, pngOpaqueBuf, pngAlphaBuf, png16Buf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, opaque, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngOpaqueBuf, opaque); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngAlphaBuf, alpha); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&png16Buf, deep); err != nil {
		t.Fatal(err)
	}

	for name, raw := range map[string][]byte{
		"jpeg":       jpgBuf.Bytes(),
		"png_opaque": pngOpaqueBuf.Bytes(),
		"png_alpha":  pngAlphaBuf.Bytes(),
		"png16":      png16Buf.Bytes(),
	} {
		enc, err := NewEncodedImage(raw)
		if err != nil {
			t.Fatalf("%s NewEncodedImage: %v", name, err)
		}
		refImg, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s image.Decode: %v", name, err)
		}
		want, err := PixelBufferFromImageRGBA8(refImg)
		if err != nil {
			t.Fatalf("%s ref PixelBufferFromImageRGBA8: %v", name, err)
		}

		got1, err := PixelBufferFromImageRGBA8(enc)
		if err != nil {
			t.Fatalf("%s PixelBufferFromImageRGBA8 #1: %v", name, err)
		}
		if !bytes.Equal(got1.Pixels, want.Pixels) {
			t.Fatalf("%s PixelBufferFromImageRGBA8 #1 mismatch", name)
		}

		// Mutate first output and verify a second decode is completely unaffected.
		for i := range got1.Pixels {
			got1.Pixels[i] ^= 0xff
		}
		got2, err := PixelBufferFromImageRGBA8(enc)
		if err != nil {
			t.Fatalf("%s PixelBufferFromImageRGBA8 #2: %v", name, err)
		}
		if !bytes.Equal(got2.Pixels, want.Pixels) {
			t.Fatalf("%s PixelBufferFromImageRGBA8 #2 affected by mutation of #1", name)
		}
	}
}

func refDownsampleBox2D(src []byte, srcW, srcH, dstW, dstH, bpp int, srgb bool) []byte {
	ensureSRGBLUTs()
	dst := make([]byte, dstW*dstH*bpp)
	srcRow := srcW * bpp
	dstRow := dstW * bpp
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for dy := range dstH {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := min(srcH-1, int(math.Ceil(sy1))-1)
		for dx := range dstW {
			sx0 := float64(dx) * scaleX
			sx1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(sx0))
			ix1 := min(srcW-1, int(math.Ceil(sx1))-1)
			var sum [4]float64
			var sumW float64
			for sy := iy0; sy <= iy1; sy++ {
				wy := min(float64(sy+1), sy1) - max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				rOff := sy * srcRow
				for sx := ix0; sx <= ix1; sx++ {
					wx := min(float64(sx+1), sx1) - max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					off := rOff + sx*bpp
					if srgb && bpp == 4 {
						sum[0] += srgbToLinearLUT[src[off+0]] * w
						sum[1] += srgbToLinearLUT[src[off+1]] * w
						sum[2] += srgbToLinearLUT[src[off+2]] * w
						sum[3] += float64(src[off+3]) * w
					} else {
						for ch := range bpp {
							sum[ch] += float64(src[off+ch]) * w
						}
					}
					sumW += w
				}
			}
			invW := 1.0 / sumW
			out := dy*dstRow + dx*bpp
			if srgb && bpp == 4 {
				dst[out+0] = linearToSRGBByteFast(sum[0] * invW)
				dst[out+1] = linearToSRGBByteFast(sum[1] * invW)
				dst[out+2] = linearToSRGBByteFast(sum[2] * invW)
				dst[out+3] = clampByte(int(math.Round(sum[3] * invW)))
			} else {
				for ch := range bpp {
					dst[out+ch] = clampByte(int(math.Round(sum[ch] * invW)))
				}
			}
		}
	}
	return dst
}

func Test5255_DownsampleBoxSeparableAnd2x2Parity(t *testing.T) {
	rng := rand.New(rand.NewPCG(5255, 3))
	cases := []struct {
		srcW, srcH, dstW, dstH int
	}{
		{32, 32, 16, 16},
		{15, 13, 7, 6},
		{17, 9, 11, 5},
		{33, 1, 16, 1},
		{1, 33, 1, 16},
		{50, 40, 33, 27},
		{100, 75, 64, 48},
	}

	for _, tc := range cases {
		for _, bpp := range []int{1, 2, 4} {
			srgbOpts := []bool{false}
			if bpp == 4 {
				srgbOpts = []bool{false, true}
			}
			src := make([]byte, tc.srcW*tc.srcH*bpp)
			for i := range src {
				src[i] = byte(rng.Uint32())
			}
			for _, srgb := range srgbOpts {
				got := downsamplePixelsBox(src, tc.srcW, tc.srcH, tc.dstW, tc.dstH, bpp, srgb)
				want := refDownsampleBox2D(src, tc.srcW, tc.srcH, tc.dstW, tc.dstH, bpp, srgb)
				maxDiff := 0
				for i := range got {
					d := int(got[i]) - int(want[i])
					if d < 0 {
						d = -d
					}
					if d > maxDiff {
						maxDiff = d
					}
				}
				tol := 1
				if tc.srcW == tc.dstW*2 && tc.srcH == tc.dstH*2 {
					tol = 0
				}
				if maxDiff > tol {
					t.Fatalf("%dx%d -> %dx%d bpp=%d srgb=%v: maxDiff=%d > tol=%d",
						tc.srcW, tc.srcH, tc.dstW, tc.dstH, bpp, srgb, maxDiff, tol)
				}
			}
		}
	}
}

func Test5255_DownsampleFloatBox2x2Parity(t *testing.T) {
	rng := rand.New(rand.NewPCG(5255, 4))
	for _, ch := range []int{1, 4} {
		w, h := 16, 12
		src := make([]float32, w*h*ch)
		for i := range src {
			src[i] = float32(rng.Float64()*4 - 1)
		}
		got := downsampleFloatBox(src, w, h, w/2, h/2, ch)
		for dy := range h / 2 {
			for dx := range w / 2 {
				for c := range ch {
					v00 := float64(src[((dy*2)*w+(dx*2))*ch+c])
					v10 := float64(src[((dy*2)*w+(dx*2+1))*ch+c])
					v01 := float64(src[((dy*2+1)*w+(dx*2))*ch+c])
					v11 := float64(src[((dy*2+1)*w+(dx*2+1))*ch+c])
					want := float32((v00 + v10 + v01 + v11) * 0.25)
					actual := got[(dy*(w/2)+dx)*ch+c]
					if actual != want {
						t.Fatalf("ch=%d (%d,%d) c=%d: got %g want %g", ch, dx, dy, c, actual, want)
					}
				}
			}
		}
	}
}

func Test5255_UploaderPooledStreamingParityAndRace(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Build varied textures (large enough to exercise pooled staging buckets >= 4 KiB).
	ycbcr := makeBenchYCbCr(64, 64, image.YCbCrSubsampleRatio420)
	rgba := makeBenchRGBA(64, 64)
	opaque := makeBenchOpaqueRGBA(64, 64)
	nrgba := makeBenchNRGBA(64, 64)

	var jpgBuf, pngOpaqueBuf, pngAlphaBuf, png16Buf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, opaque, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngOpaqueBuf, opaque); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngAlphaBuf, nrgba); err != nil {
		t.Fatal(err)
	}
	deep := makeBenchNRGBA64(16, 16)
	if err := png.Encode(&png16Buf, deep); err != nil {
		t.Fatal(err)
	}

	encJPG, err := NewEncodedImage(jpgBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	encPNGOpaque, err := NewEncodedImage(pngOpaqueBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	encPNGAlpha, err := NewEncodedImage(pngAlphaBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	encPNG16, err := NewEncodedImage(png16Buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	u := NewUploader(nil, dev, UploaderOptions{
		BytesPerFrame: 1 << 20,
		ChunkBytes:    16 << 10,
		Workers:       4,
	})
	t.Cleanup(func() { _ = u.Close() })

	// Stream two rounds back-to-back to exercise staging buffer pool reuse across rounds.
	for round := range 2 {
		type item struct {
			name string
			img  image.Image
			opts TextureUpload
		}
		items := []item{
			{"ycbcr_srgb_mips", ycbcr, TextureUpload{SRGB: true, Mipmaps: true}},
			{"rgba_cov_mips", rgba, TextureUpload{SRGB: true, Mipmaps: true, AlphaCoverageCutoff: 0.5}},
			{"enc_jpg_mips", encJPG, TextureUpload{SRGB: true, Mipmaps: true}},
			{"enc_png_opaque_mips", encPNGOpaque, TextureUpload{SRGB: true, Mipmaps: true}},
			{"enc_png_alpha_mips", encPNGAlpha, TextureUpload{SRGB: false, Mipmaps: true}},
			{"enc_png16_float", encPNG16, TextureUpload{Precision: TexturePrecisionFloat, Mipmaps: true}},
		}

		var mu sync.Mutex
		gotTex := make([]*GPUTexture, len(items))
		var cancelHandles []*UploadHandle

		for i, it := range items {
			idx := i
			src := it.img
			opts := it.opts
			u.QueueTexture(
				context.Background(),
				PriorityNormal,
				func(context.Context) (image.Image, error) { return src, nil },
				func(gt *GPUTexture, err error) {
					if err != nil {
						t.Errorf("round %d %s: %v", round, it.name, err)
						return
					}
					mu.Lock()
					gotTex[idx] = gt
					mu.Unlock()
				},
				opts,
			)
		}
		// Queue a couple of canceled jobs in parallel to verify safe pool release on cancel.
		for range 3 {
			h := u.QueueTexture(
				context.Background(),
				PriorityLow,
				func(context.Context) (image.Image, error) { return ycbcr, nil },
				func(*GPUTexture, error) {},
				TextureUpload{SRGB: true, Mipmaps: true},
			)
			cancelHandles = append(cancelHandles, h)
		}
		for _, h := range cancelHandles {
			h.Cancel()
		}

		for u.Pending() > 0 {
			u.Step()
		}

		for i, it := range items {
			gt := gotTex[i]
			if gt == nil {
				t.Fatalf("round %d %s: nil GPUTexture", round, it.name)
			}
			ref, err := UploadTexture(nil, dev, it.img, it.opts)
			if err != nil {
				t.Fatalf("round %d %s ref UploadTexture: %v", round, it.name, err)
			}
			if gt.Width() != ref.Width() || gt.Height() != ref.Height() || gt.MipLevels() != ref.MipLevels() || gt.Format() != ref.Format() || gt.RequestedFormat() != ref.RequestedFormat() {
				t.Fatalf("round %d %s metadata mismatch: got %dx%d mips=%d fmt=%s req=%s, want %dx%d mips=%d fmt=%s req=%s",
					round, it.name,
					gt.Width(), gt.Height(), gt.MipLevels(), gt.Format(), gt.RequestedFormat(),
					ref.Width(), ref.Height(), ref.MipLevels(), ref.Format(), ref.RequestedFormat())
			}

			// Verify pixel parity on mip 0 and mip 1 via GPU readback.
			readMip := func(tex *gpu.Texture, lvl uint32) []byte {
				d := tex.Desc()
				mw, mh := gpu.MipSize(d.Width, d.Height, lvl)
				var out []byte
				var rerr error
				dev.ReadTexture(tex, gpu.TextureRegion{
					MipLevel: lvl,
					Width:    mw,
					Height:   mh,
				}, func(rgba []byte, err error) {
					rerr = err
					out = append([]byte(nil), rgba...)
				})
				sr.WaitIdle()
				if rerr != nil {
					t.Fatalf("round %d %s readback mip %d: %v", round, it.name, lvl, rerr)
				}
				return out
			}
			for lvl := uint32(0); lvl < min(gt.MipLevels(), 2); lvl++ {
				gotPx := readMip(gt.Texture(), lvl)
				wantPx := readMip(ref.Texture(), lvl)
				if !bytes.Equal(gotPx, wantPx) {
					t.Fatalf("round %d %s mip %d pixels differ from UploadTexture", round, it.name, lvl)
				}
			}
			_ = gt.Close()
			_ = ref.Close()
		}
	}
}
