package render3d_test

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestCSMPCFSpacingScalesTapStep checks that CSMConfig.PCFSpacing scales the PCF tap step EncodeUniforms writes (atlas_params.xy) and the CPU reference uses, that zero keeps the one-texel step, and that Validate refuses negative and non-finite spacings.
func TestCSMPCFSpacingScalesTapStep(t *testing.T) {
	view := math3d.LookAt(math3d.Vec3{Y: 2, Z: 5}, math3d.Vec3{}, math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(60), 1, 0.1, 50)
	lightDir := math3d.Vec3{X: 0.3, Y: -1, Z: -0.2}
	const atlasParams = 4*64 + 4*16 + 4*16 // after light_vp, atlas_rect, splits, split_near, light_dir and bias_params
	tapStep := func(spacing float32) (float32, render3d.CSMFrame) {
		cfg := render3d.DefaultCSMConfig()
		cfg.Resolution = 64
		cfg.PCFSpacing = spacing
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate(PCFSpacing %v): %v", spacing, err)
		}
		frame := render3d.FitCascades(view, proj, 0.1, 50, lightDir, cfg)
		var buf [render3d.CSMUniformSize]byte
		frame.EncodeUniforms(buf[:])
		return math.Float32frombits(binary.LittleEndian.Uint32(buf[atlasParams:])), frame
	}
	one, oneFrame := tapStep(0)
	if want := float32(1) / float32(oneFrame.AtlasWidth); one != want {
		t.Fatalf("PCFSpacing 0 tap step = %v, want one texel %v", one, want)
	}
	if got, _ := tapStep(1); got != one {
		t.Fatalf("PCFSpacing 1 tap step = %v, want %v", got, one)
	}
	three, threeFrame := tapStep(3)
	if !(math.Abs(float64(three-3*one)) <= 1e-9) {
		t.Fatalf("PCFSpacing 3 tap step = %v, want %v", three, 3*one)
	}

	// The CPU reference spreads its taps the same way: on a lone occluder texel, wider taps reach it from farther away.
	atlas := render3d.CSMDepthAtlas{Width: int(oneFrame.AtlasWidth), Height: int(oneFrame.AtlasHeight), Depth: make([]float32, oneFrame.AtlasWidth*oneFrame.AtlasHeight)}
	for i := range atlas.Depth {
		atlas.Depth[i] = 1
	}
	c := oneFrame.Cascades[0]
	center := c.Center
	clip := c.LightViewProj.TransformPoint(center)
	u := c.AtlasRect.X + (clip.X*0.5+0.5)*c.AtlasRect.Z
	v := c.AtlasRect.Y + (0.5-clip.Y*0.5)*c.AtlasRect.W
	ox, oy := int(u*float32(atlas.Width))+3, int(v*float32(atlas.Height))
	atlas.Depth[oy*atlas.Width+ox] = 0
	n := lightDir.Neg().Norm()
	depth := -view.TransformPoint(center).Z
	near := render3d.EvaluateCSMShadow(oneFrame, atlas, center, n, depth)
	wide := render3d.EvaluateCSMShadow(threeFrame, atlas, center, n, depth)
	if near != 1 || !(wide < 1) {
		t.Fatalf("visibility next to an occluder 3 texels away: %v with 1-texel taps, %v with 3-texel taps; want 1 and below 1", near, wide)
	}

	for _, bad := range []float32{-1, float32(math.NaN()), float32(math.Inf(1))} {
		cfg := render3d.DefaultCSMConfig()
		cfg.PCFSpacing = bad
		if err := cfg.Validate(); !errors.Is(err, render3d.ErrInvalidCSM) {
			t.Errorf("Validate(PCFSpacing %v) = %v, want ErrInvalidCSM", bad, err)
		}
	}
}
