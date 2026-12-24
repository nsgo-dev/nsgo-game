package scenemodel

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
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

func TestOutlineWidthSourceUniformAndWeights(t *testing.T) {
	readF32 := func(b []byte, off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[off:])) }
	var buf [outlineUniformSize]byte
	for _, tc := range []struct {
		name        string
		src         OutlineWidthSource
		vertex, tex float32
		mask        [4]float32
	}{
		{"none", OutlineWidthSource{}, 0, 0, [4]float32{}},
		{"vertex", OutlineWidthSource{VertexChannel: ColorChannelA}, 1, 0, [4]float32{}},
		{"texture_default_red", OutlineWidthSource{Texture: &Texture{}}, 0, 1, [4]float32{1, 0, 0, 0}},
		{"both", OutlineWidthSource{VertexChannel: ColorChannelR, Texture: &Texture{}, TextureChannel: ColorChannelB}, 1, 1, [4]float32{0, 0, 1, 0}},
	} {
		enc := encodeOutlineUniform(buf[:], &Material{OutlineWidth: 2, OutlineColor: math3d.Vec4{W: 1}, OutlineWidthSource: tc.src})
		mask := [4]float32{readF32(enc, 32), readF32(enc, 36), readF32(enc, 40), readF32(enc, 44)}
		if v, tx := readF32(enc, 24), readF32(enc, 28); v != tc.vertex || tx != tc.tex || mask != tc.mask {
			t.Errorf("%s: uniform vertex=%v texture=%v mask=%v, want %v %v %v", tc.name, v, tx, mask, tc.vertex, tc.tex, tc.mask)
		}
	}

	colors := []math3d.Vec4{{W: 1}, {W: 0.25}, {W: -1}, {W: 3}}
	if w := outlineVertexWeights(colors, ColorChannelA, len(colors)); !slices.Equal(w, []float32{1, 0.25, 0, 1}) {
		t.Errorf("outlineVertexWeights = %v, want [1 0.25 0 1]", w)
	}
	if w := outlineVertexWeights(colors, ColorChannelNone, len(colors)); w != nil {
		t.Errorf("outlineVertexWeights without a channel = %v, want nil", w)
	}
	if w := outlineVertexWeights(colors[:2], ColorChannelA, len(colors)); w != nil {
		t.Errorf("outlineVertexWeights with too few colors = %v, want nil", w)
	}

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       make([]math3d.Vec2, 4),
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	out, err := smoothOutlineMesh(quad, []float32{1, 0.5, 0, 0.25})
	if err != nil {
		t.Fatalf("smoothOutlineMesh: %v", err)
	}
	for i, want := range []float32{1, 0.5, 0, 0.25} {
		if got := out.Normals[i].Len(); !(math.Abs(float64(got-want)) <= 1e-6) {
			t.Errorf("normal %d length = %v, want %v", i, got, want)
		}
	}
	if quad.Normals[1].Len() != 1 {
		t.Errorf("smoothOutlineMesh changed its input's normals")
	}
}
