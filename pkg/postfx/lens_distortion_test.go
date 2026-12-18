package postfx_test

import (
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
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

// lensRow is a 16 by 1 frame of opaque pixels that all differ, so a sample shows which pixel it read.
func lensRow() *image.RGBA {
	frame := image.NewRGBA(image.Rect(0, 0, 16, 1))
	for x := range 16 {
		frame.SetRGBA(x, 0, color.RGBA{uint8(x * 15), uint8(255 - x*15), uint8(x * 7), 255})
	}
	return frame
}

// lensRowReference draws lensRow through LensDistortionEffect at its own size with u.
func lensRowReference(t *testing.T, u core.Uniforms) *image.RGBA {
	t.Helper()
	got, err := postfx.MustCompile(postfx.LensDistortionEffect()).Reference(lensRow(), 16, 1, []core.Uniforms{u})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// lensRowSource is the lensRow pixel the output pixel x samples with k1, k2 and scale, or -1 when it falls outside the frame: the radius is in half-diagonals of the 16 by 1 frame, and the sample point moves from the center by (1 + k1*r^2 + k2*r^4) / scale.
func lensRowSource(k1, k2, scale float64, x int) int {
	dx := float64(x) + 0.5 - 8
	r := math.Abs(dx) / (math.Hypot(16, 1) / 2)
	r2 := r * r
	sx := math.Floor(8 + dx*(1+k1*r2+k2*r2*r2)/scale)
	if sx < 0 || sx >= 16 {
		return -1
	}
	return int(sx)
}

func assertLensRow(t *testing.T, got *image.RGBA, want func(x int) int) {
	t.Helper()
	row := lensRow()
	for x := range 16 {
		var expected color.RGBA
		if src := want(x); src >= 0 {
			expected = row.RGBAAt(src, 0)
		}
		if g := got.RGBAAt(x, 0); g != expected {
			t.Errorf("pixel %d = %v, want %v (source pixel %d)", x, g, expected, want(x))
		}
	}
}

func TestLensDistortionScaleAboveOneZoomsIn(t *testing.T) {
	got := lensRowReference(t, core.Uniforms{"Scale": 2.0})
	// At Scale 2 the left edge's center, 7.5 pixels left of the frame center, samples 3.75 pixels left of it.
	if got.RGBAAt(0, 0) != lensRow().RGBAAt(4, 0) {
		t.Fatalf("Scale 2 pixel 0 = %v, want source pixel 4 %v", got.RGBAAt(0, 0), lensRow().RGBAAt(4, 0))
	}
	assertLensRow(t, got, func(x int) int { return lensRowSource(0, 0, 2, x) })
}

func TestLensDistortionScaleBelowOneZoomsOut(t *testing.T) {
	got := lensRowReference(t, core.Uniforms{"Scale": 0.5})
	if got.RGBAAt(0, 0).A != 0 {
		t.Fatalf("Scale 0.5 pixel 0 = %v, want a transparent sample from outside the frame", got.RGBAAt(0, 0))
	}
	if got.RGBAAt(6, 0) != lensRow().RGBAAt(5, 0) {
		t.Fatalf("Scale 0.5 pixel 6 = %v, want source pixel 5 %v", got.RGBAAt(6, 0), lensRow().RGBAAt(5, 0))
	}
	assertLensRow(t, got, func(x int) int { return lensRowSource(0, 0, 0.5, x) })
}

func TestLensDistortionSamplesRadially(t *testing.T) {
	for _, tc := range []struct {
		name          string
		k1, k2, scale float64
	}{
		{"barrel K1", 0.6, 0, 1},
		{"pincushion K1", -0.5, 0, 1},
		{"K2 alone", 0, 1, 1},
		{"barrel with zoom", 0.6, 0.4, 1.3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := lensRowReference(t, core.Uniforms{"K1": tc.k1, "K2": tc.k2, "Scale": tc.scale})
			assertLensRow(t, got, func(x int) int { return lensRowSource(tc.k1, tc.k2, tc.scale, x) })
			if slices.Equal(got.Pix, lensRow().Pix) {
				t.Fatal("non-zero distortion left the frame unchanged")
			}
		})
	}
}

func TestLensDistortionBoundsItsUniforms(t *testing.T) {
	identity := lensRow()
	for _, tc := range []struct {
		name string
		u    core.Uniforms
		want *image.RGBA
	}{
		{"NaN Scale acts as 1", core.Uniforms{"Scale": math.NaN()}, identity},
		{"zero Scale acts as 1", core.Uniforms{"Scale": 0.0}, identity},
		{"negative Scale acts as 1", core.Uniforms{"Scale": -2.0}, identity},
		{"negative infinite Scale acts as 1", core.Uniforms{"Scale": math.Inf(-1)}, identity},
		{"infinite Scale acts as 16", core.Uniforms{"Scale": math.Inf(1)}, lensRowReference(t, core.Uniforms{"Scale": 16.0})},
		{"tiny Scale acts as 1/16", core.Uniforms{"Scale": 1e-9}, lensRowReference(t, core.Uniforms{"Scale": 1.0 / 16})},
		{"NaN coefficients act as 0", core.Uniforms{"K1": math.NaN(), "K2": math.NaN()}, identity},
		{"infinite K1 acts as 16", core.Uniforms{"K1": math.Inf(1)}, lensRowReference(t, core.Uniforms{"K1": 16.0})},
		{"negative infinite K2 acts as -16", core.Uniforms{"K2": math.Inf(-1)}, lensRowReference(t, core.Uniforms{"K2": -16.0})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := lensRowReference(t, tc.u)
			if !slices.Equal(got.Pix, tc.want.Pix) {
				t.Fatalf("got %v, want %v", got.Pix, tc.want.Pix)
			}
		})
	}
}
