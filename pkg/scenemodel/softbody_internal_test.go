package scenemodel

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSoftBodyRendererUploadsDeformedAndTornMeshes(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", Y: 1, PosZ: 8, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(60), Current: true}},
				{ID: "crate", Mesh: sceneformat.MeshBox, X: -4},
				{
					ID: "ball", Mesh: sceneformat.MeshSphere, X: -1, Y: 1,
					SoftBody3D: &sceneformat.SoftBody3DDoc{Mode: sceneformat.SoftBody3DPressure},
				},
				{
					ID: "banner", Mesh: sceneformat.MeshPlane, X: 2, Y: 2,
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode: sceneformat.SoftBody3DCloth,
						Cols: 4,
						Rows: 4,
						Pins: []string{"top"},
					},
				},
			},
		}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	br, err := BuildSoftBodies(built, nil)
	if err != nil {
		t.Fatalf("BuildSoftBodies: %v", err)
	}
	cam, ok := built.ActiveCamera(128.0 / 96.0)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}

	sr := gpu.NewSoftwareRendererFromConfig(128, 96, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	// Before soft-body parts had a valid mesh key, NewRenderer refused their MeshID as out of range for Built.Meshes.
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "softbody-internal"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(128, 96)

	findPart := func(obj string) *partRecord {
		he := &r.handles[0]
		for i := range he.parts {
			if he.parts[i].drawable.Object == obj {
				return &he.parts[i]
			}
		}
		t.Fatalf("no part record for %q", obj)
		return nil
	}
	ballPR, bannerPR, cratePR := findPart("ball"), findPart("banner"), findPart("crate")
	if ballPR.softBody != br.Bodies["ball"] || bannerPR.softBody != br.Bodies["banner"] {
		t.Fatal("soft-body part records are not linked to their SoftBody")
	}
	if ballPR.meshSlot == cratePR.meshSlot || bannerPR.meshSlot == cratePR.meshSlot || ballPR.meshSlot == bannerPR.meshSlot {
		t.Fatal("soft-body mesh slot is shared with another part")
	}
	crateGPU := r.meshes[cratePR.meshSlot].gpu

	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene t=0: %v", err)
	}
	if r.softBodyUploads != 0 || r.softBodyReuploads != 0 {
		t.Fatalf("uploads at t=0 = %d/%d, want 0/0", r.softBodyUploads, r.softBodyReuploads)
	}

	// The ball falls, so Prepare must rewrite its vertex buffer in place.
	ballGPU := r.meshes[ballPR.meshSlot].gpu
	ballBounds := ballGPU.Bounds()
	for range 30 {
		br.Step(time.Second / 60)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after Step: %v", err)
	}
	if r.softBodyUploads != 2 || r.softBodyReuploads != 0 {
		t.Fatalf("uploads after Step = %d in place, %d new meshes; want 2, 0", r.softBodyUploads, r.softBodyReuploads)
	}
	if r.meshes[ballPR.meshSlot].gpu != ballGPU {
		t.Fatal("ball GPU mesh was replaced; expected an in-place vertex rewrite")
	}
	if got := ballGPU.Bounds(); !(got.Min.Y < ballBounds.Min.Y-0.1) {
		t.Fatalf("ball GPU bounds did not follow the simulation: before %+v after %+v", ballBounds, got)
	}
	if r.meshes[cratePR.meshSlot].gpu != crateGPU {
		t.Fatal("a static part's GPU mesh was replaced")
	}

	// An unchanged revision uploads nothing.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene repeat: %v", err)
	}
	if r.softBodyUploads != 2 || r.softBodyReuploads != 0 {
		t.Fatalf("uploads after unchanged Prepare = %d/%d, want 2/0", r.softBodyUploads, r.softBodyReuploads)
	}

	// Tearing a pinch vertex out of the banner changes its vertex and index counts, which only a new mesh can hold.
	banner := br.Bodies["banner"]
	sw := br.SoftWorld
	sw.TearEdge(banner.Tearable, banner.Grid.Index(2, 1), banner.Grid.Index(2, 2))
	if _, tore := sw.TearEdge(banner.Tearable, banner.Grid.Index(2, 2), banner.Grid.Index(2, 3)); !tore {
		t.Fatal("TearEdge did not tear the banner")
	}
	mesh := &bannerPR.part.Mesh
	mesh.Faces = []uint32{uint32(len(mesh.Indices)/3 + 2)}
	br.Sync()
	if mesh.Faces != nil {
		t.Fatalf("Faces after the tear = %v, want none", mesh.Faces)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after tear: %v", err)
	}
	if r.softBodyReuploads != 1 {
		t.Fatalf("new meshes after tear = %d, want 1", r.softBodyReuploads)
	}
	torn := r.meshes[bannerPR.meshSlot].gpu
	if torn.VertexCount() != uint32(len(mesh.Positions)) || torn.IndexCount() != uint32(len(mesh.Indices)) {
		t.Fatalf("torn banner GPU mesh holds %d vertices and %d indices, CPU mesh %d and %d", torn.VertexCount(), torn.IndexCount(), len(mesh.Positions), len(mesh.Indices))
	}
	if r.meshes[bannerPR.meshSlot].refs != 1 {
		t.Fatalf("torn banner mesh refs = %d, want 1", r.meshes[bannerPR.meshSlot].refs)
	}

	// Reset restores the untorn grid, which again needs a mesh of its own.
	br.Reset()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after Reset: %v", err)
	}
	if r.softBodyReuploads != 2 {
		t.Fatalf("new meshes after Reset = %d, want 2", r.softBodyReuploads)
	}
	rest := r.meshes[bannerPR.meshSlot].gpu
	if rest.VertexCount() != uint32(len(mesh.Positions)) || rest.IndexCount() != uint32(len(mesh.Indices)) {
		t.Fatalf("reset banner GPU mesh holds %d vertices and %d indices, CPU mesh %d and %d", rest.VertexCount(), rest.IndexCount(), len(mesh.Positions), len(mesh.Indices))
	}
}
