package scenemodel_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestSoftBodyBridgeZeroOverheadWhenAbsent(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "crate", Mesh: "box"},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	br, err := scenemodel.BuildSoftBodies(built, nil)
	if err != nil {
		t.Fatalf("BuildSoftBodies: %v", err)
	}
	if br.SoftWorld != nil || len(br.BodyList) != 0 {
		t.Fatalf("expected empty bridge when no softBody3d is present, got SoftWorld=%v bodies=%d", br.SoftWorld, len(br.BodyList))
	}
	// Step/Sync/Reset on empty bridge must be safe no-ops.
	br.Step(time.Second / 60)
	br.Sync()
	br.Reset()
}

func TestSoftBodyBridgeAllModesSyncAndReset(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "ball",
					Mesh: "sphere",
					X:    -3, Y: 2.0,
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:               sceneformat.SoftBody3DPressure,
						Mass:               sceneformat.Float32(1.0),
						Pressure:           sceneformat.Float32(1.15),
						PressureCompliance: 1e-5,
						StretchCompliance:  2e-4,
						Restitution:        0.3,
					},
				},
				{
					ID:   "jelly",
					Mesh: "box",
					X:    0, Y: 2.0,
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:              sceneformat.SoftBody3DShapeMatching,
						Mass:              sceneformat.Float32(1.5),
						Stiffness:         sceneformat.Float32(0.35),
						StretchCompliance: 1e-4,
					},
				},
				{
					ID:   "cushion",
					Mesh: "box",
					X:    3, Y: 2.0,
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:              sceneformat.SoftBody3DTetMesh,
						Mass:              sceneformat.Float32(1.2),
						StretchCompliance: 1e-4,
						VolumeCompliance:  1e-5,
					},
				},
				{
					ID:   "banner",
					Mesh: "plane",
					X:    6, Y: 2.5,
					ScaleX: sceneformat.Float32(2.0),
					ScaleZ: sceneformat.Float32(2.0),
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:              sceneformat.SoftBody3DCloth,
						Cols:              4,
						Rows:              4,
						StretchCompliance: 5e-4,
						BreakStretch:      1.25,
						Pins:              []string{"top"},
						MeshSelfContact:   true,
					},
				},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	world := physics3d.NewWorld()
	world.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.5, Z: 20}}),
		physics3d.Vec3{Y: -0.5},
	))

	br, err := scenemodel.BuildSoftBodies(built, world)
	if err != nil {
		t.Fatalf("BuildSoftBodies: %v", err)
	}
	if len(br.BodyList) != 4 {
		t.Fatalf("got %d soft bodies, want 4", len(br.BodyList))
	}

	ball := br.Bodies["ball"]
	jelly := br.Bodies["jelly"]
	cushion := br.Bodies["cushion"]
	banner := br.Bodies["banner"]
	if ball == nil || jelly == nil || cushion == nil || banner == nil {
		t.Fatalf("missing expected soft bodies in map: %v", br.Bodies)
	}
	if ball.PressureConstraint < 0 {
		t.Fatal("pressure soft body missing PressureConstraint index")
	}
	if jelly.ShapeMatchingConstraint < 0 {
		t.Fatal("shapeMatching soft body missing ShapeMatchingConstraint index")
	}
	if banner.Tearable == nil {
		t.Fatal("cloth soft body missing Tearable topology")
	}

	restBallY := ball.Drawable.Parts[0].Mesh.Positions[0].Y
	restJellyY := jelly.Drawable.Parts[0].Mesh.Positions[0].Y
	restCushionY := cushion.Drawable.Parts[0].Mesh.Positions[0].Y

	const dt = time.Second / 60
	for range 60 {
		world.Step(dt)
		br.Step(dt)
	}

	// Verify meshes deformed and synced back into local-space Drawable.Parts[0].Mesh.
	for _, sb := range br.BodyList {
		if sb.Revision() < 60 {
			t.Fatalf("%s revision = %d, want >= 60", sb.Object, sb.Revision())
		}
		m := sb.Drawable.Parts[0].Mesh
		for vi, p := range m.Positions {
			if math.IsNaN(float64(p.X)) || math.IsNaN(float64(p.Y)) || math.IsNaN(float64(p.Z)) {
				t.Fatalf("%s vertex %d is NaN after simulation", sb.Object, vi)
			}
		}
	}
	if ball.Drawable.Parts[0].Mesh.Positions[0].Y == restBallY {
		t.Fatal("ball mesh did not deform/fall after simulation")
	}
	if jelly.Drawable.Parts[0].Mesh.Positions[0].Y == restJellyY {
		t.Fatal("jelly mesh did not deform/fall after simulation")
	}
	if cushion.Drawable.Parts[0].Mesh.Positions[0].Y == restCushionY {
		t.Fatal("cushion mesh did not deform/fall after simulation")
	}

	// Reset must restore rest vertex positions cleanly.
	br.Reset()
	if !(math.Abs(float64(ball.Drawable.Parts[0].Mesh.Positions[0].Y-restBallY)) <= 1e-5) {
		t.Fatalf("ball did not reset to rest pose: got %v want %v", ball.Drawable.Parts[0].Mesh.Positions[0].Y, restBallY)
	}
	if !(math.Abs(float64(cushion.Drawable.Parts[0].Mesh.Positions[0].Y-restCushionY)) <= 1e-5) {
		t.Fatalf("cushion did not reset to rest pose: got %v want %v", cushion.Drawable.Parts[0].Mesh.Positions[0].Y, restCushionY)
	}
}

func TestSoftBodyBridgeTwoWayTrampolineWithPhysicsWorld(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "trampoline",
				Mesh:   "plane",
				Y:      1.0,
				ScaleX: sceneformat.Float32(2.6),
				ScaleZ: sceneformat.Float32(2.6),
				SoftBody3D: &sceneformat.SoftBody3DDoc{
					Mode:              sceneformat.SoftBody3DCloth,
					Cols:              6,
					Rows:              6,
					Mass:              sceneformat.Float32(1.2),
					StretchCompliance: 8e-4,
					Pins:              []string{"top", "bottom", "left", "right"},
				},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	world := physics3d.NewWorld()
	sphere := world.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
		physics3d.Vec3{Y: 2.5},
		1.0,
	))
	sphere.Restitution = 0.25

	br, err := scenemodel.BuildSoftBodies(built, world)
	if err != nil {
		t.Fatalf("BuildSoftBodies: %v", err)
	}

	const dt = time.Second / 60
	rebounded := false
	for range 150 {
		world.Step(dt)
		br.Step(dt)
		if sphere.Pos.Y < 1.4 && sphere.Vel.Y > 0.5 {
			rebounded = true
		}
		if !(sphere.Pos.Y >= -0.5) {
			t.Fatalf("sphere fell through trampoline: Y=%.3f", sphere.Pos.Y)
		}
	}
	if !rebounded {
		t.Fatalf("dynamic rigid sphere did not rebound off scenemodel softBody3d trampoline (final pos=%+v vel=%+v)", sphere.Pos, sphere.Vel)
	}
}

func TestSoftBodyBridgeDoesNotAliasSharedPrimitiveMeshes(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "static_box", Mesh: "box", X: -4, Y: 1},
				{
					ID:   "soft_a",
					Mesh: "box",
					X:    0, Y: 2.0,
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:      sceneformat.SoftBody3DShapeMatching,
						Stiffness: sceneformat.Float32(0.35),
					},
				},
				{
					ID:   "soft_b",
					Mesh: "box",
					X:    4, Y: 4.0,
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:             sceneformat.SoftBody3DTetMesh,
						VolumeCompliance: 1e-5,
					},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var staticDraw *scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == "static_box" {
			staticDraw = d
		}
	}
	if staticDraw == nil {
		t.Fatal("missing static_box drawable")
	}
	origStaticPos := append([]float32(nil), staticDraw.Parts[0].Mesh.Positions[0].Y)
	origStaticNorm := staticDraw.Parts[0].Mesh.Normals[0]

	br, err := scenemodel.BuildSoftBodies(built, nil)
	if err != nil {
		t.Fatalf("BuildSoftBodies: %v", err)
	}
	idStatic := staticDraw.Parts[0].MeshID
	idA := br.Bodies["soft_a"].Drawable.Parts[0].MeshID
	idB := br.Bodies["soft_b"].Drawable.Parts[0].MeshID
	if idStatic == idA || idStatic == idB || idA == idB {
		t.Fatalf("expected unique MeshIDs for static and soft boxes, got static=%d soft_a=%d soft_b=%d", idStatic, idA, idB)
	}

	const dt = time.Second / 60
	for range 20 {
		br.Step(dt)
	}
	if staticDraw.Parts[0].Mesh.Positions[0].Y != origStaticPos[0] || staticDraw.Parts[0].Mesh.Normals[0] != origStaticNorm {
		t.Fatalf("static box mesh was mutated by soft-body Sync: posY=%v norm=%+v",
			staticDraw.Parts[0].Mesh.Positions[0].Y, staticDraw.Parts[0].Mesh.Normals[0])
	}
}

func TestSoftBodyBridgeExplicitZeroDefaultsSubstepsAndRestitution(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "cloth",
				Mesh: "plane",
				Y:    1.5,
				SoftBody3D: &sceneformat.SoftBody3DDoc{
					Mode:           sceneformat.SoftBody3DCloth,
					Cols:           2,
					Rows:           2,
					Friction:       sceneformat.Float32(0),
					BendCompliance: sceneformat.Float32(0),
					Restitution:    0.45,
					Substeps:       3,
					Iterations:     2,
					Pins:           []string{"topLeft"},
				},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	br, err := scenemodel.BuildSoftBodies(built, nil)
	if err != nil {
		t.Fatalf("BuildSoftBodies: %v", err)
	}
	sw := br.SoftWorld
	if sw.Substeps != 3 || sw.Iterations != 2 {
		t.Fatalf("expected below-default substeps=3 iterations=2, got substeps=%d iterations=%d", sw.Substeps, sw.Iterations)
	}
	for i, p := range sw.Particles {
		if p.Friction != 0 {
			t.Fatalf("particle %d friction = %v, want explicit 0", i, p.Friction)
		}
		if !(math.Abs(float64(p.Restitution-0.45)) <= 1e-6) {
			t.Fatalf("particle %d restitution = %v, want 0.45", i, p.Restitution)
		}
	}
	for i, b := range sw.Bendings {
		if b.Compliance != 0 {
			t.Fatalf("bending %d compliance = %v, want explicit 0", i, b.Compliance)
		}
	}

	// Tear both vertical center edges to create a pinch split at center vertex (1,1)
	// and verify the duplicated vertex preserves its source UV (0.5, 0.5).
	sb := br.Bodies["cloth"]
	sw.TearEdge(sb.Tearable, sb.Grid.Index(1, 0), sb.Grid.Index(1, 1))
	splits, tore := sw.TearEdge(sb.Tearable, sb.Grid.Index(1, 1), sb.Grid.Index(1, 2))
	if !tore || len(splits) == 0 {
		t.Fatalf("expected pinch split on vertical cut, tore=%v splits=%v", tore, splits)
	}
	br.Sync()
	uvs := sb.Drawable.Parts[0].Mesh.UVs
	if len(uvs) != len(sb.Tearable.Particles) {
		t.Fatalf("UV count %d != particle count %d", len(uvs), len(sb.Tearable.Particles))
	}
	lastUV := uvs[len(uvs)-1]
	if !(math.Abs(float64(lastUV.X-0.5)) <= 1e-5) || !(math.Abs(float64(lastUV.Y-0.5)) <= 1e-5) {
		t.Fatalf("duplicated pinch vertex UV = %+v, want (0.5, 0.5)", lastUV)
	}
	// Reset restores clean rest state without panics.
	br.Reset()
}
