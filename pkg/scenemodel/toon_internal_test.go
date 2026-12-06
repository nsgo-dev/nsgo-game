package scenemodel

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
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
	for _, tc := range []struct {
		in       ToonShading
		bands    uint32
		rimUnorm uint32
	}{
		{ToonShading{Bands: 4, Rim: 1}, 4, 65535},
		{ToonShading{Bands: 0, Rim: 0}, render3d.DefaultToonBands, 0},
		{ToonShading{Bands: -3, Rim: -0.5}, render3d.DefaultToonBands, 0},
		{ToonShading{Bands: 9, Rim: 0.5}, render3d.DefaultToonBands, 32768},
		{ToonShading{Bands: 2, Rim: 2}, 2, 65535},
		{ToonShading{Bands: 3, Rim: float32(math.NaN())}, 3, 0},
		{ToonShading{Bands: 3, Rim: float32(math.Inf(-1))}, 3, 0},
		{ToonShading{Bands: 3, Rim: float32(math.Inf(1))}, 3, 65535},
	} {
		got := toonDrawParams(tc.in)
		if got&0xffff != tc.bands || got>>16 != tc.rimUnorm {
			t.Fatalf("toonDrawParams(%+v) = bands %d rim %d, want %d and %d", tc.in, got&0xffff, got>>16, tc.bands, tc.rimUnorm)
		}
	}
	m := &Material{Shading: MaterialToon, Toon: ToonShading{Bands: 5, Rim: 1}}
	var u render3d.PBRDrawUniform
	out := encodePartDrawUniform(&u, m, make([]byte, render3d.PBRDrawUniformSize))
	if got := binary.LittleEndian.Uint32(out[drawOcclusionStrengthOffset:]); got != toonDrawParams(m.Toon) {
		t.Fatalf("encodePartDrawUniform visibility.w = %#x, want %#x", got, toonDrawParams(m.Toon))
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
				if colored != strings.Contains(src, "texel * in.color") {
					t.Fatalf("toonShaderWGSL(%v, %v, %v) vertex colors = %v", fallback, linear, colored, !colored)
				}
			}
		}
	}
}
