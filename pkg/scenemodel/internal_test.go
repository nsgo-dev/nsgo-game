package scenemodel

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestTriangleListUnrollsStripsAndFans(t *testing.T) {
	cases := []struct {
		name    string
		mode    gltf.PrimitiveMode
		indices []uint32
		count   int
		want    []uint32
	}{
		{"list keeps indices", gltf.ModeTriangles, []uint32{2, 1, 0}, 3, []uint32{2, 1, 0}},
		{"strip", gltf.ModeTriangleStrip, nil, 5, []uint32{0, 1, 2, 2, 1, 3, 2, 3, 4}},
		{"indexed strip", gltf.ModeTriangleStrip, []uint32{4, 3, 2, 1}, 5, []uint32{4, 3, 2, 2, 3, 1}},
		{"fan", gltf.ModeTriangleFan, nil, 5, []uint32{0, 1, 2, 0, 2, 3, 0, 3, 4}},
	}
	for _, tc := range cases {
		got, err := triangleList(tc.mode, tc.indices, tc.count)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: triangleList = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	if _, err := triangleList(gltf.ModeTriangleFan, nil, 2); err == nil {
		t.Error("a fan of 2 vertices was accepted")
	}
}

func TestFlatShadedGivesFaceNormals(t *testing.T) {
	m := flatShaded(render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}, {X: 1, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 3, 1},
	})
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(m.Positions) != 6 || len(m.Indices) != 0 || m.UVs[4] != (math3d.Vec2{X: 1, Y: 1}) {
		t.Fatalf("flatShaded = %+v, want six unindexed corners keeping their UVs", m)
	}
	for i, want := range []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Y: 1}, {Y: 1}, {Y: 1}} {
		if !m.Normals[i].ApproxEqual(want, 1e-6) {
			t.Errorf("normal %d = %v, want %v", i, m.Normals[i], want)
		}
	}
}

// mirrorPipelineDoc has a plain box, one mirrored in X (determinant negative) and one mirrored in X and Z (determinant positive).
const mirrorPipelineDoc = `version: %d
name: MirrorPipelines
layers:
  - name: level
    objects:
      - id: cam
        "y": 2
        posZ: 6
        rotX: -0.3
        camera:
          current: true
      - id: plain
        x: -2
        mesh: box
      - id: mirrorX
        scaleX: -1
        mesh: box
      - id: mirrorXZ
        x: 2
        scaleX: -1
        scaleZ: -1
        mesh: box
`

// preparedPipelines prepares r with the scene's camera and returns the PipelineID of each object's part.
func preparedPipelines(t *testing.T, r *Renderer, built *Built) map[string]uint32 {
	t.Helper()
	cam, ok := built.ActiveCamera(4.0 / 3)
	if !ok {
		t.Fatal("no active camera")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	ids := map[string]uint32{}
	for _, it := range r.items {
		if pr := r.partRecordFor(it.ID); pr != nil {
			ids[pr.drawable.Object] = it.PipelineID
		}
	}
	return ids
}

// TestMirroredPartsSelectTheClockwisePipelines checks the pipeline selection for negative scale (#3202): only a determinant below zero selects the mirrored variant, the variants are made on the first mirrored part and never for a scene without one, and changing a node's scale sign at run time switches its pipeline on the next Prepare.
func TestMirroredPartsSelectTheClockwisePipelines(t *testing.T) {
	doc, err := sceneformat.Parse(fmt.Appendf(nil, mirrorPipelineDoc, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatal(err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	mirrorX, mirrorXZ := built.Objects["mirrorX"], built.Objects["mirrorXZ"]
	mirrorX.SetScale(math3d.Vec3{X: 1, Y: 1, Z: 1})

	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	ids := preparedPipelines(t, r, built)
	if ids["plain"] != 0 || ids["mirrorX"] != 0 || ids["mirrorXZ"] != 0 {
		t.Fatalf("pipelines with mirrorX unmirrored = %v, want 0 for every box", ids)
	}
	for id := mirroredPipeline; id < len(r.pipes[ShadingLit]); id++ {
		if r.pipes[ShadingLit][id] != nil || r.pipes[ShadingUnlit][id] != nil {
			t.Fatalf("mirrored pipeline %d made for a scene with no mirrored part", id)
		}
	}

	mirrorX.SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	ids = preparedPipelines(t, r, built)
	if ids["plain"] != 0 || ids["mirrorX"] != mirroredPipeline || ids["mirrorXZ"] != 0 {
		t.Fatalf("pipelines = %v, want only mirrorX on %d", ids, mirroredPipeline)
	}
	for id := mirroredPipeline; id < mirroredPipeline+unlitPipeline; id++ {
		if r.pipes[ShadingLit][id] == nil {
			t.Fatalf("mirrored lit pipeline %d missing after a mirrored part was prepared", id)
		}
	}
	for id := mirroredPipeline + unlitPipeline; id < 2*mirroredPipeline; id++ {
		if r.pipes[ShadingLit][id] != nil {
			t.Fatalf("mirrored unlit-material pipeline %d created eagerly before any unlit part was prepared", id)
		}
	}
	if err := r.SetShading(ShadingUnlit); err != nil {
		t.Fatalf("SetShading(ShadingUnlit): %v", err)
	}
	if r.pipes[ShadingUnlit][mirroredPipeline] == nil {
		t.Fatal("SetShading(ShadingUnlit) left the last plan's mirrored part without an unlit pipeline")
	}

	mirrorX.SetScale(math3d.Vec3{X: 1, Y: 1, Z: 1})
	mirrorXZ.SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	ids = preparedPipelines(t, r, built)
	if ids["mirrorX"] != 0 || ids["mirrorXZ"] != mirroredPipeline {
		t.Fatalf("pipelines after flipping the scales = %v, want mirrorX on 0 and mirrorXZ on %d", ids, mirroredPipeline)
	}

	// An unlit material sets unlitPipeline (4), which combines with mirroredPipeline (8) without colliding.
	for _, d := range built.Drawables {
		if d.Object == "plain" || d.Object == "mirrorXZ" {
			for i := range d.Parts {
				d.Parts[i].Material.Unlit = true
			}
		}
	}
	ids = preparedPipelines(t, r, built)
	if ids["plain"] != unlitPipeline || ids["mirrorXZ"] != unlitPipeline|mirroredPipeline {
		t.Fatalf("unlit pipelines = %v, want plain=%d mirrorXZ=%d", ids, unlitPipeline, unlitPipeline|mirroredPipeline)
	}
	for id := mirroredPipeline; id < 2*mirroredPipeline; id++ {
		if r.pipes[ShadingUnlit][id] == nil {
			t.Fatalf("ShadingUnlit mirrored pipeline %d missing", id)
		}
	}
}

// TestColoredPartsSelectColoredPipelinesLazily verifies acceptance #2: scenes without COLOR_0 compile zero colored pipelines, scenes with COLOR_0 select coloredPipelineBit (and coloredPipelineBit|mirroredPipeline under negative scale) lazily, and SetShading mirrors the created colored variants for the new shading (#3195).
func TestColoredPartsSelectColoredPipelinesLazily(t *testing.T) {
	// 1. Plain scene with no COLOR_0 compiles zero colored pipelines.
	plainDoc, err := sceneformat.Parse(fmt.Appendf(nil, mirrorPipelineDoc, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatal(err)
	}
	plainBuilt, err := Build(plainDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build plain: %v", err)
	}
	srPlain := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(srPlain.Close)
	rPlain, err := NewRenderer(nil, srPlain.Device(), plainBuilt, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer plain: %v", err)
	}
	t.Cleanup(func() { _ = rPlain.Close() })
	_ = preparedPipelines(t, rPlain, plainBuilt)
	for s := range rPlain.coloredPipes {
		for id, p := range rPlain.coloredPipes[s] {
			if p != nil {
				t.Fatalf("colored pipeline [%d][%d] made for a scene with no COLOR_0 parts", s, id)
			}
		}
	}
	for id, p := range rPlain.normalColoredPipes {
		if p != nil {
			t.Fatalf("colored normal-mapped pipeline [%d] made for a scene with no COLOR_0 parts", id)
		}
	}

	// 2. Scene with both a plain box and a colored glTF triangle.
	coloredModel := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes: []gltf.Node{{
			Name:     "Tri",
			Mesh:     0,
			Parent:   -1,
			Skin:     -1,
			Camera:   -1,
			Scale:    math3d.Vec3One(),
			Rotation: math3d.QuatIdentity(),
		}},
		Meshes: []gltf.Mesh{{
			Name: "TriMesh",
			Primitives: []gltf.Primitive{{
				Mode:      gltf.ModeTriangles,
				Material:  -1,
				Positions: []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
				Colors0:   []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}},
			}},
		}},
	}
	mixedYAML := fmt.Sprintf(`version: %d
name: MixedVC
layers:
  - name: level
    objects:
      - id: cam
        posZ: 5
        camera:
          current: true
      - id: plain
        x: -2
        mesh: box
      - id: painted
        x: 2
        model: tri.gltf
`, sceneformat.CurrentVersion)
	mixedDoc, err := sceneformat.Parse([]byte(mixedYAML))
	if err != nil {
		t.Fatal(err)
	}
	resolver := stubModelResolver{"tri.gltf": coloredModel}
	mixedBuilt, err := Build(mixedDoc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build mixed: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), mixedBuilt, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer mixed: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	// Before first Prepare, colored pipelines are still lazy (uncompiled).
	if r.coloredPipes[ShadingLit][0] != nil {
		t.Fatal("colored pipeline compiled eagerly before Prepare")
	}
	ids := preparedPipelines(t, r, mixedBuilt)
	if ids["plain"] != 0 || ids["painted"] != coloredPipelineBit {
		t.Fatalf("pipelines = %v, want plain=0 painted=%d", ids, coloredPipelineBit)
	}
	if r.coloredPipes[ShadingLit][0] == nil || r.coloredPipes[ShadingLit][mirroredPipeline] != nil {
		t.Fatal("expected unmirrored colored lit pipelines only")
	}
	if r.normalColoredPipes[0] != nil || r.normalColoredPipes[litPipeIndex(mirroredPipeline)] != nil {
		t.Fatal("colored normal-mapped pipelines created eagerly before any normal-mapped part was prepared")
	}

	// Flip painted to negative X scale -> selects coloredPipelineBit|mirroredPipeline.
	mixedBuilt.Objects["painted"].SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	ids = preparedPipelines(t, r, mixedBuilt)
	if ids["painted"] != coloredPipelineBit|mirroredPipeline {
		t.Fatalf("mirrored painted pipeline = %d, want %d", ids["painted"], coloredPipelineBit|mirroredPipeline)
	}
	if r.coloredPipes[ShadingLit][mirroredPipeline] == nil {
		t.Fatal("mirrored colored lit pipeline missing after mirrored colored part")
	}
	if r.normalColoredPipes[litPipeIndex(mirroredPipeline)] != nil {
		t.Fatal("mirrored colored normal-mapped pipeline created eagerly before any normal-mapped part was prepared")
	}

	// Switching to ShadingUnlit and auxiliary shadings creates the matching colored and mirrored-colored pipelines.
	for _, sh := range []Shading{ShadingUnlit, ShadingDepth, ShadingNormal, ShadingObjectID} {
		if err := r.SetShading(sh); err != nil {
			t.Fatalf("SetShading(%s): %v", sh, err)
		}
		if r.coloredPipes[sh][0] == nil || r.coloredPipes[sh][mirroredPipeline] == nil {
			t.Fatalf("SetShading(%s) left colored or mirrored-colored pipelines nil", sh)
		}
	}
}

type stubModelResolver map[string]*gltf.Document

func (m stubModelResolver) Model(path string) (*gltf.Document, error) {
	if d, ok := m[path]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("missing %s", path)
}

// TestFeaturePipelineZeroCostAndSelection checks that scenes without rim/backlight/anisotropy never allocate feature layouts or pipelines and keep ShaderWGSL and PBRDrawUniformSize unchanged, while a scene with a feature material routes only the feature part through featurePipeline.
func TestFeaturePipelineZeroCostAndSelection(t *testing.T) {
	if render3d.PBRDrawUniformSize != 224 {
		t.Fatalf("PBRDrawUniformSize = %d, want 224", render3d.PBRDrawUniformSize)
	}
	if strings.Contains(ShaderWGSL, "mat_features") || strings.Contains(ShaderWGSL, "material_tangent_frame") {
		t.Fatal("default ShaderWGSL must not contain feature shader declarations")
	}
	fallbackLit, _, _, _ := sceneShaders(ShadingLit, true, false, false)
	if strings.Contains(fallbackLit, "mat_features") || strings.Contains(fallbackLit, "material_tangent_frame") {
		t.Fatal("default fallbackShaderWGSL must not contain feature shader declarations")
	}

	plainDoc, err := sceneformat.Parse([]byte(`version: 4
name: Plain
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {current: true}
      - id: plain
        mesh: sphere
        material: materials/plain.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/plain.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#888888'\nroughness: 0.6\n")},
		"materials/rim.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#888888'\nroughness: 0.6\nrim:\n  amount: 0.8\n  tint: 0.3\n")},
	}
	plainBuilt, err := Build(plainDoc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	plainR, err := NewRenderer(nil, sr.Device(), plainBuilt, RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plainR.Close() })
	ids := preparedPipelines(t, plainR, plainBuilt)
	if ids["plain"] != 0 {
		t.Fatalf("plain part pipeline = %d, want 0", ids["plain"])
	}
	if plainR.featureTexLayout != nil || plainR.featureNormalTexLayout != nil {
		t.Fatal("plain scene allocated feature layout")
	}
	for i, p := range plainR.featurePipes {
		if p != nil {
			t.Fatalf("plain scene compiled featurePipes[%d]", i)
		}
	}
	for i, p := range plainR.featureColoredPipes {
		if p != nil {
			t.Fatalf("plain scene compiled featureColoredPipes[%d]", i)
		}
	}
	for i, p := range plainR.featureNormalPipes {
		if p != nil {
			t.Fatalf("plain scene compiled featureNormalPipes[%d]", i)
		}
	}
	for i, p := range plainR.featureNormalColoredPipes {
		if p != nil {
			t.Fatalf("plain scene compiled featureNormalColoredPipes[%d]", i)
		}
	}

	mixedDoc, err := sceneformat.Parse([]byte(`version: 4
name: Mixed
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {current: true}
      - id: plain
        x: -1
        mesh: sphere
        material: materials/plain.material.yaml
      - id: rim
        x: 1
        mesh: sphere
        material: materials/rim.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	mixedBuilt, err := Build(mixedDoc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	mixedR, err := NewRenderer(nil, sr.Device(), mixedBuilt, RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mixedR.Close() })
	mixedIDs := preparedPipelines(t, mixedR, mixedBuilt)
	if mixedIDs["plain"] != 0 || mixedIDs["rim"] != featurePipelineBit {
		t.Fatalf("mixed pipelines = %v, want plain=0 and rim=%d", mixedIDs, featurePipelineBit)
	}
	if mixedR.featureTexLayout == nil || mixedR.featurePipes[0] == nil {
		t.Fatal("mixed scene did not lazily create feature layout and pipelines")
	}
	if mixedR.featureNormalTexLayout != nil || mixedR.featureColoredPipes[0] != nil || mixedR.featureNormalPipes[0] != nil || mixedR.featureNormalColoredPipes[0] != nil {
		t.Fatal("mixed scene unexpectedly compiled colored or normal-mapped feature pipelines")
	}

	// Verify toonPipelineBit and featurePipelineBit are distinct and every feature shader variant (including normal-mapped) compiles within the 64 KiB WGSL source limit. The limit is https://github.com/nsgo-dev/nsgo/issues/3308; drop this size check with the stripping workaround once it is fixed.
	if featurePipelineBit == toonPipelineBit || featurePipelineBit&toonPipelineBit != 0 {
		t.Fatalf("featurePipelineBit (%d) collides with toonPipelineBit (%d)", featurePipelineBit, toonPipelineBit)
	}
	for _, tc := range []struct {
		name     string
		fallback bool
		linear   bool
		colored  bool
	}{
		{"storage", false, false, false},
		{"storage_linear", false, true, false},
		{"fallback", true, false, false},
		{"fallback_linear", true, true, false},
		{"colored", false, false, true},
		{"colored_linear", false, true, true},
		{"fallback_colored", true, false, true},
		{"fallback_colored_linear", true, true, true},
	} {
		src, _ := featureLitShader(tc.fallback, tc.linear, tc.colored)
		if len(src) >= 65536 {
			t.Errorf("%s feature shader source is %d bytes, want < 65536", tc.name, len(src))
		}
		if _, err := gpu.CompileWGSL(src); err != nil {
			t.Errorf("%s feature shader failed to compile: %v", tc.name, err)
		}
		nmSrc, err := normalMappedFeaturesWGSL(src, tc.colored)
		if err != nil {
			t.Errorf("%s normalMappedFeaturesWGSL: %v", tc.name, err)
			continue
		}
		if len(nmSrc) >= 65536 {
			t.Errorf("%s normal-mapped feature shader source is %d bytes, want < 65536", tc.name, len(nmSrc))
		}
		if _, err := gpu.CompileWGSL(nmSrc); err != nil {
			t.Errorf("%s normal-mapped feature shader failed to compile: %v", tc.name, err)
		}
	}
}

func BenchmarkNewRenderer(b *testing.B) {
	doc, err := sceneformat.Parse(fmt.Appendf(nil, mirrorPipelineDoc, sceneformat.CurrentVersion))
	if err != nil {
		b.Fatal(err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		b.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	b.ReportAllocs()
	for b.Loop() {
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
		if err != nil {
			b.Fatal(err)
		}
		_ = r.Close()
	}
}
