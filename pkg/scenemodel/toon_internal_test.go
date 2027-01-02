package scenemodel

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestToonPipelinesAreLazyAndFollowMirroringAndShading checks that toon parts carry toonPipelineBit next to the unlit and mirrored bits without colliding with them, that no toon pipeline is made for a scene without toon parts or while the shading is not ShadingLit, and that SetShading(ShadingLit) and a newly mirrored toon part make the missing groups.
func TestToonPipelinesAreLazyAndFollowMirroringAndShading(t *testing.T) {
	doc, err := sceneformat.Parse(fmt.Appendf(nil, mirrorPipelineDoc, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatal(err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	mirrorX := built.Objects["mirrorX"]
	mirrorX.SetScale(math3d.Vec3{X: 1, Y: 1, Z: 1})

	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	noToonPipes := func(when string) {
		t.Helper()
		for c, set := range r.toonPipes {
			for id, p := range set {
				if p != nil {
					t.Fatalf("toon pipeline [%d][%d] made %s", c, id, when)
				}
			}
		}
	}
	preparedPipelines(t, r, built)
	noToonPipes("for a scene with no toon part")

	for _, d := range built.Drawables {
		switch d.Object {
		case "plain", "mirrorX":
			d.Parts[0].Material.Shading = MaterialToon
			d.Parts[0].Material.Toon = ToonShading{Bands: 3, Rim: 0.4}
		case "mirrorXZ":
			// Unlit wins over toon shading.
			d.Parts[0].Material.Shading = MaterialToon
			d.Parts[0].Material.Unlit = true
		}
	}
	if err := r.SetShading(ShadingUnlit); err != nil {
		t.Fatalf("SetShading(ShadingUnlit): %v", err)
	}
	ids := preparedPipelines(t, r, built)
	if ids["plain"] != toonPipelineBit || ids["mirrorX"] != toonPipelineBit || ids["mirrorXZ"] != unlitPipeline {
		t.Fatalf("pipelines = %v, want plain and mirrorX %d, mirrorXZ %d", ids, toonPipelineBit, unlitPipeline)
	}
	noToonPipes("while the shading is ShadingUnlit")

	if err := r.SetShading(ShadingLit); err != nil {
		t.Fatalf("SetShading(ShadingLit): %v", err)
	}
	for id := range 4 {
		if r.toonPipes[0][id] == nil {
			t.Fatalf("toon pipeline %d missing after SetShading(ShadingLit)", id)
		}
	}
	for id := lmMirroredPipeline; id < len(r.toonPipes[0]); id++ {
		if r.toonPipes[0][id] != nil {
			t.Fatalf("toon pipeline %d made with no toon part in its group", id)
		}
	}

	mirrorX.SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	ids = preparedPipelines(t, r, built)
	if want := toonPipelineBit | mirroredPipeline; ids["mirrorX"] != want {
		t.Fatalf("mirrorX pipeline = %d, want %d", ids["mirrorX"], want)
	}
	for id := lmMirroredPipeline; id < 2*lmMirroredPipeline; id++ {
		if r.toonPipes[0][id] == nil {
			t.Fatalf("mirrored toon pipeline %d missing after a mirrored toon part was prepared", id)
		}
	}
	for _, p := range r.toonPipes[1] {
		if p != nil {
			t.Fatal("vertex-colored toon pipeline made with no vertex-colored toon part")
		}
	}
}

func TestToonPipelineBitStaysOutOfThePipelineIndexes(t *testing.T) {
	id := toonPipelineBit | mirroredPipeline | 3
	if g := pipelineGroup(id); g != 1 {
		t.Fatalf("pipelineGroup(%d) = %d, want 1", id, g)
	}
	if i := litPipeIndex(id); i != lmMirroredPipeline|3 {
		t.Fatalf("litPipeIndex(%d) = %d, want %d", id, i, lmMirroredPipeline|3)
	}
}

func TestDrawsToonAndPartPipeline(t *testing.T) {
	toon := Material{Shading: MaterialToon, NormalTexture: &Texture{}, NormalScale: 1}
	if !drawsToon(&toon) {
		t.Fatal("drawsToon(toon) = false")
	}
	for name, m := range map[string]Material{
		"pbr":           {},
		"unlit":         {Shading: MaterialToon, Unlit: true},
		"transmissive":  {Shading: MaterialToon, Transmission: 0.5},
		"custom shader": {Shading: MaterialToon, Shader: &CustomShader{}},
	} {
		if drawsToon(&m) {
			t.Fatalf("drawsToon(%s) = true", name)
		}
	}
	p := &Part{Material: toon}
	p.Mesh.Positions = make([]math3d.Vec3, 3)
	p.Mesh.Tangents = make([]math3d.Vec4, 3)
	if got := partPipeline(p); got != toonPipelineBit {
		t.Fatalf("partPipeline(normal-mapped toon) = %d, want %d (toon parts draw without their normal map)", got, toonPipelineBit)
	}
}

func TestToonDrawParams(t *testing.T) {
	f := func(v float32) *float32 { return &v }
	edge := func(threshold float32) uint32 { return uint32(math.Round(float64(threshold+1) / 2 * 65535)) }
	for _, tc := range []struct {
		in       ToonShading
		bands    uint32
		rimUnorm uint32
		edge     uint32
	}{
		{ToonShading{Bands: 4, Rim: 1}, 4, 4095, edge(0.25)},
		{ToonShading{Bands: 0, Rim: 0}, render3d.DefaultToonBands, 0, edge(1.0 / 3)},
		{ToonShading{Bands: -3, Rim: -0.5}, render3d.DefaultToonBands, 0, edge(1.0 / 3)},
		{ToonShading{Bands: 9, Rim: 0.5}, render3d.DefaultToonBands, 2048, edge(1.0 / 3)},
		{ToonShading{Bands: 2, Rim: 2}, 2, 4095, edge(0.5)},
		{ToonShading{Bands: 3, Rim: float32(math.NaN())}, 3, 0, edge(1.0 / 3)},
		{ToonShading{Bands: 3, Rim: float32(math.Inf(-1))}, 3, 0, edge(1.0 / 3)},
		{ToonShading{Bands: 3, Rim: float32(math.Inf(1))}, 3, 4095, edge(1.0 / 3)},
		{ToonShading{Bands: 2, Threshold: f(0)}, 2, 0, 32768},
		{ToonShading{Bands: 2, Threshold: f(-1)}, 2, 0, 0},
		{ToonShading{Bands: 2, Threshold: f(-4)}, 2, 0, 0},
		{ToonShading{Bands: 2, Threshold: f(1)}, 2, 0, edge(0.999)},
		{ToonShading{Bands: 2, Threshold: f(float32(math.NaN()))}, 2, 0, edge(0.5)},
		{ToonShading{Bands: 8, Rim: 1}, 8, 4095, edge(0.125)},
	} {
		for _, keyOnly := range []bool{false, true} {
			tc.in.ShadowColorKeyOnly = keyOnly
			got := toonDrawParams(tc.in)
			if got&7+1 != tc.bands || got&toonKeyOnlyBit != 0 != keyOnly || got>>4&4095 != tc.rimUnorm || got>>16 != tc.edge {
				t.Fatalf("toonDrawParams(%+v) = bands %d key only %v rim %d edge %d, want %d, %v, %d and %d", tc.in, got&7+1, got&toonKeyOnlyBit != 0, got>>4&4095, got>>16, tc.bands, keyOnly, tc.rimUnorm, tc.edge)
			}
		}
	}
	for _, tc := range []struct {
		in   ToonShading
		want [4]float32
	}{
		{ToonShading{}, [4]float32{}},
		{ToonShading{Smoothness: 0.2, ShadowColor: math3d.Vec3{X: 0.25, Y: 0.5, Z: 1}}, [4]float32{0.25, 0.5, 1, 0.2}},
		{ToonShading{Smoothness: 3, ShadowColor: math3d.Vec3{X: -1, Y: float32(math.NaN()), Z: float32(math.Inf(1))}}, [4]float32{0, 0, 0, 0.5}},
		{ToonShading{Smoothness: float32(math.NaN())}, [4]float32{}},
	} {
		if got := toonExtParams(tc.in); got != tc.want {
			t.Fatalf("toonExtParams(%+v) = %v, want %v", tc.in, got, tc.want)
		}
	}
	m := &Material{Shading: MaterialToon, Toon: ToonShading{Bands: 5, Rim: 1, Smoothness: 0.1, ShadowColor: math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.4}}}
	var u render3d.PBRDrawUniform
	out := encodePartDrawUniform(&u, m, nil, make([]byte, sceneDrawUniformSize))
	if got := binary.LittleEndian.Uint32(out[drawOcclusionStrengthOffset:]); got != toonDrawParams(m.Toon) {
		t.Fatalf("encodePartDrawUniform visibility.w = %#x, want %#x", got, toonDrawParams(m.Toon))
	}
	for i, want := range toonExtParams(m.Toon) {
		if got := math.Float32frombits(binary.LittleEndian.Uint32(out[drawExtParamsOffset+4*i:])); got != want {
			t.Fatalf("encodePartDrawUniform ext_params[%d] = %v, want %v", i, got, want)
		}
	}
	// A PBR part keeps its clearcoat, transmission and IOR in ext_params.
	pbr := &Material{Toon: m.Toon}
	u.Clearcoat = 0.75
	out = encodePartDrawUniform(&u, pbr, nil, make([]byte, sceneDrawUniformSize))
	if got := math.Float32frombits(binary.LittleEndian.Uint32(out[drawExtParamsOffset:])); got != 0.75 {
		t.Fatalf("PBR part ext_params.x = %v, want its clearcoat 0.75", got)
	}
}

// TestToonBand pins the CPU reference of the toon shader's banding: the default edges are render3d.ToonQuantizeBand's, a threshold moves the first edge while 1 stays fully lit, smoothness blends across an edge, and a filtered shadow only ever caps the band, thresholded at half visibility, so shadow-map noise above or below it leaves the band alone.
func TestToonBand(t *testing.T) {
	f := func(v float32) *float32 { return &v }
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }
	// Default edges match render3d.ToonQuantizeBand across the range, including N·L below 0.
	for _, bands := range []int{2, 3, 4, 8} {
		for i := -10; i <= 100; i++ {
			ndl := float32(i) / 100
			want := render3d.ToonQuantizeBand(ndl, bands, 0.1)
			if got := toonBand(ToonShading{Bands: bands, Smoothness: 0.1}, ndl, 1); !near(got, want) {
				t.Fatalf("toonBand(bands %d, ndl %v) = %v, want render3d.ToonQuantizeBand's %v", bands, ndl, got, want)
			}
		}
	}
	two := ToonShading{Bands: 2, Threshold: f(0)}
	for _, tc := range []struct {
		ndl, want float32
	}{{-0.5, 0}, {-0.01, 0}, {0.01, 1}, {0.4, 1}, {1, 1}} {
		if got := toonBand(two, tc.ndl, 1); got != tc.want {
			t.Fatalf("toonBand(2 bands, threshold 0, ndl %v) = %v, want %v", tc.ndl, got, tc.want)
		}
	}
	three := ToonShading{Bands: 3, Threshold: f(-0.2)}
	// The first edge moves to -0.2 and the second sits halfway to 1, at 0.4.
	for _, tc := range []struct {
		ndl, want float32
	}{{-0.25, 0}, {-0.15, 0.5}, {0.35, 0.5}, {0.45, 1}, {1, 1}} {
		if got := toonBand(three, tc.ndl, 1); got != tc.want {
			t.Fatalf("toonBand(3 bands, threshold -0.2, ndl %v) = %v, want %v", tc.ndl, got, tc.want)
		}
	}
	// Smoothness blends across the edge instead of stepping.
	soft := ToonShading{Bands: 2, Threshold: f(0), Smoothness: 0.25}
	if lo, mid, hi := toonBand(soft, -0.3, 1), toonBand(soft, 0, 1), toonBand(soft, 0.3, 1); lo != 0 || !near(mid, 0.5) || hi != 1 {
		t.Fatalf("soft edge bands = %v, %v, %v, want 0, 0.5, 1", lo, mid, hi)
	}
	// Shadow visibility caps the band: above about 0.6 it is fully lit, below about 0.4 fully shadowed, whatever N·L is.
	for _, vis := range []float32{0.61, 0.75, 0.9, 1} {
		if got := toonBand(two, 0.8, vis); got != 1 {
			t.Fatalf("toonBand(ndl 0.8, shadow %v) = %v, want 1: shadow-map noise must not cut into a lit band", vis, got)
		}
	}
	for _, vis := range []float32{0, 0.2, 0.39} {
		if got := toonBand(two, 0.8, vis); got != 0 {
			t.Fatalf("toonBand(ndl 0.8, shadow %v) = %v, want 0", vis, got)
		}
	}
	if got := toonBand(two, -0.5, 1); got != 0 {
		t.Fatalf("toonBand(ndl -0.5, lit) = %v, want 0: the shadow cannot brighten a band", got)
	}
	// Smoothness widens the shadow edge too.
	if hard, smooth := toonBand(two, 0.8, 0.35), toonBand(soft, 0.8, 0.35); hard != 0 || !(smooth > 0.1) {
		t.Fatalf("shadow edge at visibility 0.35 = %v hard, %v smooth; want 0 and a blend", hard, smooth)
	}
}

// TestToonTint pins the CPU reference of the toon shader's per-light tint (#3916): every light blends from the shadow color to full at its band, and with ShadowColorKeyOnly only the key light keeps the shadow color's share, so another light adds nothing where its band is 0.
func TestToonTint(t *testing.T) {
	near := func(a, b math3d.Vec3) bool { return a.Sub(b).Len() < 1e-6 }
	shadow := math3d.Vec3{X: 0.6, Y: 0.3, Z: 0.2}
	every := ToonShading{ShadowColor: shadow}
	keyOnly := ToonShading{ShadowColor: shadow, ShadowColorKeyOnly: true}
	for _, band := range []float32{0, 0.25, 1} {
		want := math3d.Vec3{X: 0.6 + 0.4*band, Y: 0.3 + 0.7*band, Z: 0.2 + 0.8*band}
		for _, key := range []bool{false, true} {
			if got := toonTint(every, band, key); !near(got, want) {
				t.Fatalf("toonTint(band %v, key %v) = %v, want %v", band, key, got, want)
			}
		}
		if got := toonTint(keyOnly, band, true); !near(got, want) {
			t.Fatalf("toonTint(key only, band %v, key light) = %v, want %v", band, got, want)
		}
		if got := toonTint(keyOnly, band, false); got != (math3d.Vec3{X: band, Y: band, Z: band}) {
			t.Fatalf("toonTint(key only, band %v, other light) = %v, want its band alone", band, got)
		}
	}
	// A light behind the surface bands to 0, so with ShadowColorKeyOnly it adds nothing.
	if got := toonTint(keyOnly, toonBand(keyOnly, -1, 1), false); got != (math3d.Vec3{}) {
		t.Fatalf("toonTint(key only, light behind) = %v, want none", got)
	}
	// The tint reads the shadow color as the shader receives it, negative and NaN channels as 0.
	odd := ToonShading{ShadowColor: math3d.Vec3{X: -1, Y: float32(math.NaN()), Z: 0.5}}
	if got := toonTint(odd, 0, true); got != (math3d.Vec3{Z: 0.5}) {
		t.Fatalf("toonTint(invalid shadow color, band 0) = %v, want {0 0 0.5}", got)
	}
}

func TestToonShadersCompile(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, colored := range []bool{false, true} {
				src := toonShaderWGSL(fallback, linear, colored)
				if _, err := gpu.CompileWGSL(src); err != nil {
					t.Fatalf("toonShaderWGSL(%v, %v, %v): %v", fallback, linear, colored, err)
				}
				if colored != strings.Contains(src, "texel * max(in.color, vec4<f32>(0.0))") {
					t.Fatalf("toonShaderWGSL(%v, %v, %v) vertex colors = %v", fallback, linear, colored, !colored)
				}
			}
		}
	}
}
