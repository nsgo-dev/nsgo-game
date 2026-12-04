package postfx_test

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/postfx"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLensDistortionIdentity(t *testing.T) {
	frame := sceneFrame()
	chain := postfx.MustCompile(postfx.LensDistortionEffect())
	got, err := chain.Reference(frame, frame.Rect.Dx(), frame.Rect.Dy(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Pix, frame.Pix) {
		t.Fatal("zero lens distortion changed the frame")
	}
}

func TestLensDistortionSamplesRadially(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 8, 1))
	for x := 0; x < 8; x++ {
		frame.SetRGBA(x, 0, color.RGBA{uint8(x * 30), uint8(255 - x*20), uint8(x * 15), 255})
	}
	chain := postfx.MustCompile(postfx.LensDistortionEffect())
	got, err := chain.Reference(frame, 8, 1, []core.Uniforms{{"K1": 5.0, "Scale": 1.0}})
	if err != nil {
		t.Fatal(err)
	}
	if got.RGBAAt(0, 0).A != 0 {
		t.Fatalf("distortion at the edge = %v, want an outside sample to be transparent", got.RGBAAt(0, 0))
	}
	if got.RGBAAt(2, 0) == frame.RGBAAt(2, 0) {
		t.Fatal("non-zero distortion did not move an off-center sample")
	}
}
