package scenemodel

import (
	"fmt"
	"slices"
	"testing"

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
	for id := mirroredPipeline; id < len(r.pipes[ShadingLit]); id++ {
		if r.pipes[ShadingLit][id] == nil {
			t.Fatalf("mirrored pipeline %d missing after a mirrored part was prepared", id)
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
	for id := mirroredPipeline; id < len(r.pipes[ShadingUnlit]); id++ {
		if r.pipes[ShadingUnlit][id] == nil {
			t.Fatalf("ShadingUnlit mirrored pipeline %d missing", id)
		}
	}
}
