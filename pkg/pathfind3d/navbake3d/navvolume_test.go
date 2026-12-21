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
