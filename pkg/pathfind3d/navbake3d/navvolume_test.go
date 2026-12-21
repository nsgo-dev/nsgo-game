package navbake3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestBakeNavVolumeFromGeometry(t *testing.T) {
	g := &navbake3d.Geometry{}
	const layerWall uint32 = 1 << 0
	const layerIgnored uint32 = 1 << 1

	// Vertical wall on layerWall at X = 8, Y in [0, 10], Z in [0, 16].
	g.AddTriangle(math3d.Vec3{X: 8, Y: 0, Z: 0}, math3d.Vec3{X: 8, Y: 10, Z: 0}, math3d.Vec3{X: 8, Y: 10, Z: 16}, layerWall)
	g.AddTriangle(math3d.Vec3{X: 8, Y: 0, Z: 0}, math3d.Vec3{X: 8, Y: 10, Z: 16}, math3d.Vec3{X: 8, Y: 0, Z: 16}, layerWall)

	// Blocker on layerIgnored directly between start and goal (should be excluded by layerWall mask).
	g.AddTriangle(math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{X: 4, Y: 16, Z: 0}, math3d.Vec3{X: 4, Y: 16, Z: 16}, layerIgnored)
	g.AddTriangle(math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{X: 4, Y: 16, Z: 16}, math3d.Vec3{X: 4, Y: 0, Z: 16}, layerIgnored)

	vol, err := navbake3d.BakeNavVolume(g, pathfind3d.NavVolumeConfig{
		Bounds:      math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}},
		VoxelSize:   1.0,
		AgentRadius: 0.5,
	}, layerWall)
	if err != nil {
		t.Fatalf("BakeNavVolume failed: %v", err)
	}
	if vol.IsFree(math3d.Vec3{X: 8, Y: 5, Z: 8}) {
		t.Fatalf("layerWall geometry must be blocked")
	}
	if !vol.IsFree(math3d.Vec3{X: 4, Y: 5, Z: 8}) {
		t.Fatalf("layerIgnored geometry must remain free")
	}
	path := vol.FindPath(math3d.Vec3{X: 2, Y: 2, Z: 8}, math3d.Vec3{X: 14, Y: 2, Z: 8})
	if len(path) < 3 {
		t.Fatalf("expected 3D flying path over baked wall, got %v", path)
	}
	for i := 0; i+1 < len(path); i++ {
		if hit, blocked := vol.Raycast(path[i], path[i+1]); blocked {
			t.Fatalf("baked path segment %d blocked at %v", i, hit)
		}
	}

	// Auto-derived bounds when cfg.Bounds is zero.
	autoVol, err := navbake3d.BakeNavVolume(g, pathfind3d.NavVolumeConfig{
		VoxelSize:   1.0,
		AgentRadius: 0.5,
	}, layerWall)
	if err != nil {
		t.Fatalf("BakeNavVolume with auto-bounds failed: %v", err)
	}
	if autoVol.Bounds().Empty() || autoVol.IsFree(math3d.Vec3{X: 8, Y: 5, Z: 8}) {
		t.Fatalf("auto-bounds volume invalid: bounds=%v", autoVol.Bounds())
	}
}

func TestBakeNavVolumeFromPhysicsWorld(t *testing.T) {
	w := physics3d.NewWorld()

	// Large static solid box centered at (8, 8, 8) with half-extents (3, 3, 3): interior MUST be solid blocked!
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 3, Z: 3}}),
		physics3d.Vec3{X: 8, Y: 8, Z: 8},
	))
	// Static sphere centered at (3, 8, 8), radius 1.5.
	w.AddBody(physics3d.NewStaticBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 1.5}),
		physics3d.Vec3{X: 3, Y: 8, Z: 8},
	))
	// Static capsule pillar along (13, 2, 8) -> (13, 14, 8), radius 1.0.
	w.AddBody(physics3d.NewStaticBody(
		physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 1.0, 12.0)),
		physics3d.Vec3{X: 13, Y: 8, Z: 8},
	))
	// Rotated static OBB at (8, 2, 2).
	tilted := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.5, Y: 1.0, Z: 0.5}}),
		physics3d.Vec3{X: 8, Y: 2, Z: 2},
	)
	tilted.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.7)
	w.AddBody(tilted)

	// Dynamic body & trigger: must NOT block NavVolume!
	w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 1, Y: 1, Z: 1},
		1.0,
	))
	trigger := physics3d.NewStaticBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 1.0}),
		physics3d.Vec3{X: 1, Y: 15, Z: 1},
	)
	trigger.IsTrigger = true
	w.AddBody(trigger)

	vol, err := navbake3d.BakeNavVolumeFromPhysicsWorld(w, pathfind3d.NavVolumeConfig{
		Bounds:      math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}},
		VoxelSize:   0.5,
		AgentRadius: 0.25,
	}, 0)
	if err != nil {
		t.Fatalf("BakeNavVolumeFromPhysicsWorld failed: %v", err)
	}

	// Solid interior of box, sphere, capsule, and tilted OBB must be blocked.
	if vol.IsFree(math3d.Vec3{X: 8, Y: 8, Z: 8}) {
		t.Fatalf("static box interior must be solid blocked (not hollow)")
	}
	if vol.IsFree(math3d.Vec3{X: 3, Y: 8, Z: 8}) {
		t.Fatalf("static sphere interior must be blocked")
	}
	if vol.IsFree(math3d.Vec3{X: 13, Y: 8, Z: 8}) {
		t.Fatalf("static capsule interior must be blocked")
	}
	if vol.IsFree(math3d.Vec3{X: 8, Y: 2, Z: 2}) {
		t.Fatalf("rotated static box interior must be blocked")
	}
	// Dynamic and trigger bodies must stay free.
	if !vol.IsFree(math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Fatalf("dynamic body must not block baked NavVolume")
	}
	if !vol.IsFree(math3d.Vec3{X: 1, Y: 15, Z: 1}) {
		t.Fatalf("trigger body must not block baked NavVolume")
	}

	path := vol.FindPath(math3d.Vec3{X: 0.5, Y: 8, Z: 8}, math3d.Vec3{X: 15.5, Y: 8, Z: 8})
	if len(path) < 3 {
		t.Fatalf("expected 3D flying path navigating around sphere, box, and capsule, got %v", path)
	}
	for i := 0; i+1 < len(path); i++ {
		if hit, blocked := vol.Raycast(path[i], path[i+1]); blocked {
			t.Fatalf("physics-baked path segment %d blocked at %v", i, hit)
		}
	}
}

type testBoundedVoxelGrid struct{}

func (testBoundedVoxelGrid) VoxelSize() float32 { return 1.0 }
func (testBoundedVoxelGrid) IsSolid(x, y, z int) bool {
	return x == 2 && y == 2 && z == 2
}
func (testBoundedVoxelGrid) VoxelBounds() (min, max physics3d.Vec3, ok bool) {
	return physics3d.Vec3{X: 2, Y: 2, Z: 2}, physics3d.Vec3{X: 3, Y: 3, Z: 3}, true
}

func TestBakeNavVolumeFromPhysicsWorldAllShapesAndExactClearance(t *testing.T) {
	w := physics3d.NewWorld()

	// 1. ShapeConvexHull (centered at (3, 8, 3), box-like hull of radius 1).
	hullPts := []physics3d.Vec3{
		{X: -1, Y: -1, Z: -1}, {X: 1, Y: -1, Z: -1}, {X: 1, Y: 1, Z: -1}, {X: -1, Y: 1, Z: -1},
		{X: -1, Y: -1, Z: 1}, {X: 1, Y: -1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: -1, Y: 1, Z: 1},
	}
	hull, err := physics3d.NewConvexHull(hullPts, 0)
	if err != nil {
		t.Fatalf("NewConvexHull failed: %v", err)
	}
	w.AddBody(physics3d.NewStaticBody(physics3d.ConvexHullShape(hull), physics3d.Vec3{X: 3, Y: 8, Z: 3}))

	// 2. ShapeCylinder centered at (8, 8, 3), radius 1, height 4.
	w.AddBody(physics3d.NewStaticBody(
		physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 1.0, 4.0)),
		physics3d.Vec3{X: 8, Y: 8, Z: 3},
	))

	// 3. ShapeTaperedCapsule centered at (13, 8, 3).
	w.AddBody(physics3d.NewStaticBody(
		physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 1.2, 0.5, 4.0)),
		physics3d.Vec3{X: 13, Y: 8, Z: 3},
	))

	// 4. ShapeTaperedCylinder centered at (3, 8, 13).
	w.AddBody(physics3d.NewStaticBody(
		physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 1.2, 0.4, 4.0)),
		physics3d.Vec3{X: 3, Y: 8, Z: 13},
	))

	// 5. ShapeCompound with one solid child (layer 1), one trigger child (ignored), and one layer-2 child (filtered).
	comp := physics3d.CompoundShape(
		physics3d.CompoundChild{
			Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}),
			Offset: physics3d.Vec3{X: -1, Y: 0, Z: 0},
			Layer:  1,
		},
		physics3d.CompoundChild{
			Shape:   physics3d.SphereShape(physics3d.Sphere{Radius: 1.0}),
			Offset:  physics3d.Vec3{X: 2, Y: 0, Z: 0},
			Trigger: true,
			Layer:   1,
		},
		physics3d.CompoundChild{
			Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}),
			Offset: physics3d.Vec3{X: 0, Y: 3, Z: 0},
			Layer:  2,
		},
	)
	compBody := physics3d.NewStaticBody(comp, physics3d.Vec3{X: 10, Y: 8, Z: 13})
	compBody.Layer = 1
	w.AddBody(compBody)

	// 6. TriMesh, Heightfield, and VoxelCollider.
	tm := physics3d.NewTriMeshCollider(
		[]physics3d.Vec3{{X: 13, Y: 12, Z: 11}, {X: 15, Y: 12, Z: 11}, {X: 15, Y: 12, Z: 15}, {X: 13, Y: 12, Z: 15}},
		[]uint32{0, 1, 2, 0, 2, 3},
	)
	tm.Layer = 1
	w.AddTriMesh(tm)

	heights := make([]float32, 4*4)
	for i := range heights {
		heights[i] = 0.5
	}
	hf := physics3d.NewHeightfieldCollider(4, 4, 1.0, physics3d.Vec3{X: 11, Y: 0, Z: 11}, heights)
	hf.Layer = 1
	w.AddHeightfield(hf)

	vc := physics3d.NewVoxelCollider(testBoundedVoxelGrid{})
	vc.Layer = 1
	w.AddVoxelCollider(vc)

	// 7. Exact face-adjacent clearance test with AgentRadius == 0:
	// Box [6, 8] x [1, 3] x [6, 8] must NOT over-block adjacent voxel [5, 6] x [1, 2] x [6, 7]!
	exactBox := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}),
		physics3d.Vec3{X: 7, Y: 2, Z: 7},
	)
	exactBox.Layer = 1
	w.AddBody(exactBox)

	vol, err := navbake3d.BakeNavVolumeFromPhysicsWorld(w, pathfind3d.NavVolumeConfig{
		Bounds:      math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 16, Y: 16, Z: 16}},
		VoxelSize:   0.5,
		AgentRadius: 0,
	}, 1)
	if err != nil {
		t.Fatalf("BakeNavVolumeFromPhysicsWorld failed: %v", err)
	}

	// Verify all 5 new shapes + trimesh + heightfield + voxel collider block their interiors.
	blockedPts := []struct {
		name string
		pt   math3d.Vec3
	}{
		{"ConvexHull", math3d.Vec3{X: 3, Y: 8, Z: 3}},
		{"Cylinder", math3d.Vec3{X: 8, Y: 8, Z: 3}},
		{"TaperedCapsule", math3d.Vec3{X: 13, Y: 8, Z: 3}},
		{"TaperedCylinder", math3d.Vec3{X: 3, Y: 8, Z: 13}},
		{"CompoundSolidChild", math3d.Vec3{X: 9, Y: 8, Z: 13}},
		{"TriMesh", math3d.Vec3{X: 14, Y: 12.1, Z: 13}},
		{"Heightfield", math3d.Vec3{X: 12.5, Y: 0.5, Z: 12.5}},
		{"VoxelCollider", math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}},
		{"ExactBoxInterior", math3d.Vec3{X: 7, Y: 2, Z: 7}},
	}
	for _, tc := range blockedPts {
		if vol.IsFree(tc.pt) {
			t.Fatalf("%s at %v must be blocked", tc.name, tc.pt)
		}
	}

	// Trigger child, layer-2 child, and face-adjacent voxel outside exactBox must remain FREE.
	freePts := []struct {
		name string
		pt   math3d.Vec3
	}{
		{"CompoundTriggerChild", math3d.Vec3{X: 12, Y: 8, Z: 13}},
		{"CompoundLayer2Child", math3d.Vec3{X: 10, Y: 11, Z: 13}},
		{"FaceAdjacentToExactBox", math3d.Vec3{X: 5.75, Y: 2, Z: 7}},
	}
	for _, tc := range freePts {
		if !vol.IsFree(tc.pt) {
			t.Fatalf("%s at %v must remain free", tc.name, tc.pt)
		}
	}

	// Auto-bounds test + coarse solid early-out test on a huge 32x32x32 static box.
	bigW := physics3d.NewWorld()
	bigW.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 16, Y: 16, Z: 16}}),
		physics3d.Vec3{X: 16, Y: 16, Z: 16},
	))
	bigVol, err := navbake3d.BakeNavVolumeFromPhysicsWorld(bigW, pathfind3d.NavVolumeConfig{
		Bounds:    math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0, Z: 0}, Max: math3d.Vec3{X: 64, Y: 64, Z: 64}},
		VoxelSize: 0.5,
	}, 0)
	if err != nil {
		t.Fatalf("coarse solid BakeNavVolumeFromPhysicsWorld failed: %v", err)
	}
	// With coarse solid early-out, [0,32]^3 inside [0,64]^3 collapses to a SINGLE octree child -> 9 nodes total!
	if bigVol.NodeCount() > 32 {
		t.Fatalf("expected coarse solid early-out (<= 32 nodes), got %d nodes", bigVol.NodeCount())
	}
}
