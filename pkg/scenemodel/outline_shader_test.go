package scenemodel

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

func TestOutlineShaderSamplesBaseAlphaCutoutAndAlphaHash(t *testing.T) {
	for name, shader := range map[string]string{
		"lit":    outlineLitWGSL,
		"linear": outlineLinearWGSL,
		"unlit":  outlineUnlitWGSL,
	} {
		if !strings.Contains(shader, "textureSample(base_tex, base_samp, in.uv)") {
			t.Errorf("%s outline shader does not sample the base-color texture", name)
		}
		if !strings.Contains(shader, "pbr_draw.pbr_params.z") || !strings.Contains(shader, "discard") {
			t.Errorf("%s outline shader does not apply the alpha cutoff", name)
		}
		if !strings.Contains(shader, "pbr_draw.visibility.y & 65536u") || !strings.Contains(shader, "alpha_hash_threshold") {
			t.Errorf("%s outline shader does not honor alpha-hash bit 16", name)
		}
		if !strings.Contains(shader, "pbr_draw.visibility.y & 65535u") {
			t.Errorf("%s outline shader does not mask visibility dissolve to 16 bits", name)
		}
	}
}

func TestOutlineSanitizesNonFiniteAndNegativeValues(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	for _, tc := range []struct {
		name string
		mat  Material
		want bool
	}{
		{"zero_width", Material{OutlineWidth: 0, OutlineColor: math3d.Vec4{W: 1}}, false},
		{"neg_width", Material{OutlineWidth: -2, OutlineColor: math3d.Vec4{W: 1}}, false},
		{"nan_width", Material{OutlineWidth: nan, OutlineColor: math3d.Vec4{W: 1}}, false},
		{"inf_width", Material{OutlineWidth: inf, OutlineColor: math3d.Vec4{W: 1}}, false},
		{"ninf_width", Material{OutlineWidth: ninf, OutlineColor: math3d.Vec4{W: 1}}, false},
		{"zero_alpha", Material{OutlineWidth: 2, OutlineColor: math3d.Vec4{W: 0}}, false},
		{"neg_alpha", Material{OutlineWidth: 2, OutlineColor: math3d.Vec4{W: -0.5}}, false},
		{"nan_alpha", Material{OutlineWidth: 2, OutlineColor: math3d.Vec4{W: nan}}, false},
		{"inf_alpha", Material{OutlineWidth: 2, OutlineColor: math3d.Vec4{W: inf}}, false},
		{"blend_skipped", Material{AlphaMode: render3d.AlphaBlend, OutlineWidth: 2, OutlineColor: math3d.Vec4{W: 1}}, false},
		{"alpha_hash_allowed", Material{AlphaMode: render3d.AlphaOpaque, AlphaHash: true, OutlineWidth: 2, OutlineColor: math3d.Vec4{W: 1}}, true},
		{"cutout_allowed", Material{AlphaMode: render3d.AlphaMask, OutlineWidth: 2, OutlineColor: math3d.Vec4{W: 1}}, true},
	} {
		if got := tc.mat.HasOutline(); got != tc.want {
			t.Errorf("%s: HasOutline() = %v, want %v", tc.name, got, tc.want)
		}
	}

	var buf [outlineUniformSize]byte
	encoded := encodeOutlineUniform(buf[:], &Material{
		OutlineColor:  math3d.Vec4{X: nan, Y: inf, Z: -0.5, W: 2.5},
		OutlineWidth:  inf,
		OutlineScreen: true,
	})
	readF32 := func(off int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(encoded[off:]))
	}
	if r, g, b, a, w, sc := readF32(0), readF32(4), readF32(8), readF32(12), readF32(16), readF32(20); r != 0 || g != 0 || b != 0 || a != 1 || w != 0 || sc != 1 {
		t.Errorf("sanitized outline uniform = (%v, %v, %v, %v, w=%v, screen=%v), want (0, 0, 0, 1, w=0, screen=1)", r, g, b, a, w, sc)
	}
}
