package render3d_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func gradientImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 5), B: uint8(x + y), A: 255})
		}
	}
	return img
}

// TestEncodedImageConvertsLikeItsPicture checks that a packed picture gives the pixel buffers its decoded picture gives, 16 bits per channel included.
func TestEncodedImageConvertsLikeItsPicture(t *testing.T) {
	var jpg, small, deep bytes.Buffer
	if err := jpeg.Encode(&jpg, gradientImage(33, 17), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&small, gradientImage(9, 5)); err != nil {
		t.Fatal(err)
	}
	wide := image.NewNRGBA64(image.Rect(0, 0, 3, 2))
	wide.SetNRGBA64(1, 1, color.NRGBA64{R: 1234, G: 40000, B: 65535, A: 65535})
	if err := png.Encode(&deep, wide); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"jpeg": jpg.Bytes(), "png": small.Bytes(), "png16": deep.Bytes()} {
		packed, err := render3d.NewEncodedImage(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		plain, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if packed.Bounds() != plain.Bounds() {
			t.Errorf("%s: bounds %v, want %v", name, packed.Bounds(), plain.Bounds())
		}
		if got, want := packed.At(1, 1), plain.At(1, 1); got != want {
			t.Errorf("%s: pixel %v, want %v", name, got, want)
		}
		for conv, f := range map[string]func(image.Image) (render3d.PixelBuffer, error){"exact": render3d.PixelBufferFromImage, "rgba8": render3d.PixelBufferFromImageRGBA8} {
			got, err := f(packed)
			if err != nil {
				t.Fatalf("%s %s: %v", name, conv, err)
			}
			want, _ := f(plain)
			if got.Format != want.Format || got.Width != want.Width || got.Height != want.Height || !bytes.Equal(got.Pixels, want.Pixels) {
				t.Errorf("%s %s: another pixel buffer than the decoded picture's", name, conv)
			}
		}
	}
}

func TestEncodedImageDamaged(t *testing.T) {
	if _, err := render3d.NewEncodedImage([]byte("not a picture")); err == nil {
		t.Error("no error for data that is no picture")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradientImage(40, 40)); err != nil {
		t.Fatal(err)
	}
	cut, err := render3d.NewEncodedImage(buf.Bytes()[:buf.Len()/2])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := render3d.PixelBufferFromImage(cut); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("conversion of a damaged picture returned %v, want ErrInvalidTexture", err)
	}
	if c := cut.At(0, 0); c != (color.NRGBA{}) {
		t.Errorf("pixel of a damaged picture is %v", c)
	}
}
