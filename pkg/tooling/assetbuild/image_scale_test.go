package assetbuild

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestDownscaleMaxSizeAlphaFringeAndEdgeCases(t *testing.T) {
	t.Run("srgb_transparent_black_no_dark_fringe", func(t *testing.T) {
		// Left half opaque red, right half transparent black (0,0,0,0).
		src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		src.SetNRGBA(1, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		out := downscaleMaxSize(src, 1, true).(*image.NRGBA)
		got := out.NRGBAAt(0, 0)
		if got.R != 255 || got.G != 0 || got.B != 0 || got.A != 128 {
			t.Fatalf("downscaled sRGB pixel = %+v, want {R:255 G:0 B:0 A:128} (no black fringe)", got)
		}
	})

	t.Run("srgb_transparent_white_no_white_fringe", func(t *testing.T) {
		// Left half opaque red, right half transparent white (255,255,255,0).
		src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		src.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
		out := downscaleMaxSize(src, 1, true).(*image.NRGBA)
		got := out.NRGBAAt(0, 0)
		if got.R != 255 || got.G != 0 || got.B != 0 || got.A != 128 {
			t.Fatalf("downscaled sRGB pixel = %+v, want {R:255 G:0 B:0 A:128} (no white fringe)", got)
		}
	})

	t.Run("srgb_fully_transparent_clean_zero", func(t *testing.T) {
		src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := range 4 {
			for x := range 4 {
				src.SetNRGBA(x, y, color.NRGBA{R: 200, G: 100, B: 50, A: 0})
			}
		}
		out := downscaleMaxSize(src, 2, true).(*image.NRGBA)
		for y := range 2 {
			for x := range 2 {
				got := out.NRGBAAt(x, y)
				if got != (color.NRGBA{R: 0, G: 0, B: 0, A: 0}) {
					t.Fatalf("fully transparent pixel (%d,%d) = %+v, want zero", x, y, got)
				}
			}
		}
	})

	t.Run("linear_independent_alpha_channel", func(t *testing.T) {
		// Linear data map (srgb=false): A=0 carries independent data, so RGB averages geometrically.
		src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		src.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
		src.SetNRGBA(1, 0, color.NRGBA{R: 100, G: 200, B: 150, A: 0})
		out := downscaleMaxSize(src, 1, false).(*image.NRGBA)
		got := out.NRGBAAt(0, 0)
		if got != (color.NRGBA{R: 150, G: 150, B: 100, A: 128}) {
			t.Fatalf("linear data pixel = %+v, want {R:150 G:150 B:100 A:128}", got)
		}
	})

	t.Run("extreme_aspect_ratios_clamped_to_at_least_1", func(t *testing.T) {
		wide := image.NewNRGBA(image.Rect(0, 0, 1024, 1))
		wideOut := downscaleMaxSize(wide, 64, true)
		if b := wideOut.Bounds(); b.Dx() != 64 || b.Dy() != 1 {
			t.Fatalf("1024x1 -> %dx%d, want 64x1", b.Dx(), b.Dy())
		}

		tall := image.NewNRGBA(image.Rect(0, 0, 1, 1024))
		tallOut := downscaleMaxSize(tall, 64, true)
		if b := tallOut.Bounds(); b.Dx() != 1 || b.Dy() != 64 {
			t.Fatalf("1x1024 -> %dx%d, want 1x64", b.Dx(), b.Dy())
		}
	})

	t.Run("non_nrgba_inputs_and_nonzero_min_bounds", func(t *testing.T) {
		// *image.RGBA with non-zero Min bounds.
		rgba := image.NewRGBA(image.Rect(5, 7, 37, 23))
		for y := 7; y < 23; y++ {
			for x := 5; x < 37; x++ {
				rgba.SetRGBA(x, y, color.RGBA{R: 20, G: 180, B: 40, A: 255})
			}
		}
		outRGBA := downscaleMaxSize(rgba, 16, true).(*image.NRGBA)
		if b := outRGBA.Bounds(); b.Dx() != 16 || b.Dy() != 8 {
			t.Fatalf("RGBA 32x16 -> %dx%d, want 16x8", b.Dx(), b.Dy())
		}
		if got := outRGBA.NRGBAAt(8, 4); got.G < 175 || got.A != 255 {
			t.Fatalf("RGBA center pixel = %+v, want green opaque", got)
		}

		// JPEG (*image.YCbCr) decoded input.
		var jpgBuf bytes.Buffer
		if err := jpeg.Encode(&jpgBuf, rgba, &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		ycbcr, err := jpeg.Decode(bytes.NewReader(jpgBuf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		outJPG := downscaleMaxSize(ycbcr, 8, true).(*image.NRGBA)
		if b := outJPG.Bounds(); b.Dx() != 8 || b.Dy() != 4 {
			t.Fatalf("YCbCr 32x16 -> %dx%d, want 8x4", b.Dx(), b.Dy())
		}
	})
}
