package scene3d

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func vec3Close(a, b math3d.Vec3, tol float32) bool {
	return math.Abs(float64(a.X-b.X)) <= float64(tol) &&
		math.Abs(float64(a.Y-b.Y)) <= float64(tol) &&
		math.Abs(float64(a.Z-b.Z)) <= float64(tol)
}

func TestSceneShiftOriginGuards(t *testing.T) {
	var nilScene *Scene
	nilScene.ShiftOrigin(math3d.Vec3{X: 1, Y: 2, Z: 3})

	s := NewScene()
	n := NewNode("box")
	n.SetPosition(math3d.Vec3{X: 5, Y: 6, Z: 7})
	n.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	_ = s.Add(n)

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, d := range []math3d.Vec3{
		{},
		{X: nan},
		{Y: inf},
		{Z: float32(math.Inf(-1))},
	} {
		s.ShiftOrigin(d)
		if n.Local.Pos != (math3d.Vec3{X: 5, Y: 6, Z: 7}) {
			t.Fatalf("invalid delta %v mutated node pos to %v", d, n.Local.Pos)
		}
	}
}

func TestSceneShiftOriginHierarchyBVHRaycastAndFrustum(t *testing.T) {
	const ox float32 = 100_000
	const oz float32 = -100_000

	s := NewScene()

	parent := NewNode("parent")
	parent.SetPosition(math3d.Vec3{X: ox, Y: 2, Z: oz})
	parent.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	_ = s.Add(parent)

	// Nested child with sub-millimeter local offset to prove precision recovery
	// when rebased back to near (0, 0, 0).
	child := NewNode("child")
	child.SetPosition(math3d.Vec3{X: 3.001, Y: 1.5, Z: -2.002})
	child.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
	_ = parent.AddChild(child)

	// Light / probe / camera marker nodes attached to the scene graph.
	lightNode := NewNode("sun_lamp")
	lightNode.SetPosition(math3d.Vec3{X: ox + 10, Y: 20, Z: oz - 5})
	_ = s.Add(lightNode)

	probeNode := NewNode("refl_probe")
	probeNode.SetPosition(math3d.Vec3{X: ox - 6, Y: 3, Z: oz - 4})
	probeNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -5, Y: -5, Z: -5}, Max: math3d.Vec3{X: 5, Y: 5, Z: 5}})
	_ = s.Add(probeNode)

	// Sync BVH and capture handles/IDs prior to rebase.
	s.UpdateTransforms()
	s.SyncBVH()
	parentID, childID := parent.ID(), child.ID()
	parentHandle, childHandle, probeHandle := parent.bvhHandle, child.bvhHandle, probeNode.bvhHandle
	bvhCountBefore := s.BVH().Len()
	bvhHeightBefore := s.BVH().Height()

	// Shift origin by (-100_000, 0, +100_000) in two cumulative steps.
	delta1 := math3d.Vec3{X: -40_000, Y: 10, Z: 60_000}
	delta2 := math3d.Vec3{X: -60_000, Y: -10, Z: 40_000}
	s.ShiftOrigin(delta1)
	s.ShiftOrigin(delta2)

	// Scene root must remain at the local origin so newly added local-space nodes work cleanly.
	if s.Root().Local.Pos != (math3d.Vec3{}) {
		t.Fatalf("Scene.Root().Local.Pos = %v, want (0, 0, 0)", s.Root().Local.Pos)
	}

	// Node IDs, BVH handles, and BVH structure must be preserved in place.
	if parent.ID() != parentID || child.ID() != childID {
		t.Fatalf("node IDs changed across ShiftOrigin")
	}
	if parent.bvhHandle != parentHandle || child.bvhHandle != childHandle || probeNode.bvhHandle != probeHandle {
		t.Fatalf("BVH handles were torn down across ShiftOrigin")
	}
	if !s.BVH().Contains(parentHandle) || !s.BVH().Contains(childHandle) || !s.BVH().Contains(probeHandle) {
		t.Fatalf("BVH lost handles across ShiftOrigin")
	}
	if s.BVH().Len() != bvhCountBefore || s.BVH().Height() != bvhHeightBefore {
		t.Fatalf("BVH structure changed: len=%d->%d height=%d->%d", bvhCountBefore, s.BVH().Len(), bvhHeightBefore, s.BVH().Height())
	}

	// Check exact rebased positions and full precision on nested child.
	if !vec3Close(parent.WorldTransform().Pos, math3d.Vec3{X: 0, Y: 2, Z: 0}, 1e-4) {
		t.Fatalf("parent world pos = %v, want (0, 2, 0)", parent.WorldTransform().Pos)
	}
	if child.Local.Pos != (math3d.Vec3{X: 3.001, Y: 1.5, Z: -2.002}) {
		t.Fatalf("child local pos mutated to %v", child.Local.Pos)
	}
	if !vec3Close(child.WorldTransform().Pos, math3d.Vec3{X: 3.001, Y: 3.5, Z: -2.002}, 1e-4) {
		t.Fatalf("child world pos = %v, want (3.001, 3.5, -2.002)", child.WorldTransform().Pos)
	}
	if !vec3Close(lightNode.WorldTransform().Pos, math3d.Vec3{X: 10, Y: 20, Z: -5}, 1e-4) {
		t.Fatalf("lightNode world pos = %v, want (10, 20, -5)", lightNode.WorldTransform().Pos)
	}
	if !vec3Close(probeNode.WorldTransform().Pos, math3d.Vec3{X: -6, Y: 3, Z: -4}, 1e-4) {
		t.Fatalf("probeNode world pos = %v, want (-6, 3, -4)", probeNode.WorldTransform().Pos)
	}

	// Raycast at rebased coordinates hits exact target; old coordinates miss.
	hit, ok := s.RaycastFirst(math3d.Ray{
		Origin: math3d.Vec3{X: 3.001, Y: 10, Z: -2.002},
		Dir:    math3d.Vec3{Y: -1},
	}, LayerAll)
	if !ok || hit.Node != child {
		t.Fatalf("rebased raycast = (%v, %v), want child", hit.Node, ok)
	}
	if _, oldOK := s.RaycastFirst(math3d.Ray{
		Origin: math3d.Vec3{X: ox + 3, Y: 10, Z: oz - 2},
		Dir:    math3d.Vec3{Y: -1},
	}, LayerAll); oldOK {
		t.Fatalf("raycast at old pre-rebase coordinates unexpectedly hit")
	}

	// Frustum query from a rebased camera sees the rebased nodes.
	cam := NewPerspectiveCamera(math3d.Vec3{X: ox, Y: 5, Z: oz + 12}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	cam.LookAt(math3d.Vec3{X: ox, Y: 2, Z: oz}, math3d.Vec3Up())
	cam.ShiftOrigin(delta1)
	cam.ShiftOrigin(delta2)

	vis := s.CullFrustum(cam.Frustum())
	seenParent, seenChild, seenProbe := false, false, false
	for _, n := range vis {
		switch n {
		case parent:
			seenParent = true
		case child:
			seenChild = true
		case probeNode:
			seenProbe = true
		}
	}
	if !seenParent || !seenChild || !seenProbe {
		t.Fatalf("rebased frustum cull missed nodes: parent=%v child=%v probe=%v", seenParent, seenChild, seenProbe)
	}

	// Adding a new local-space node after ShiftOrigin places it directly in rebased space.
	added := NewNode("newly_spawned")
	added.SetPosition(math3d.Vec3{X: 1, Y: 2, Z: 3})
	_ = s.Add(added)
	if !vec3Close(added.WorldTransform().Pos, math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-5) {
		t.Fatalf("newly added node world pos = %v, want (1, 2, 3)", added.WorldTransform().Pos)
	}
}

func TestCameraControllersDecalsAndBVHShiftOrigin(t *testing.T) {
	delta := math3d.Vec3{X: -100_000, Y: 50, Z: 100_000}
	start := math3d.Vec3{X: 100_005, Y: 10, Z: -99_995}
	want := math3d.Vec3{X: 5, Y: 60, Z: 5}
	dt := time.Second / 60

	// OrbitController with damping enabled must not drift back toward old target.
	orbit := NewOrbitController(start, 10)
	orbit.Damping = 8
	orbit.ShiftOrigin(delta)
	orbit.Step(dt)
	if !vec3Close(orbit.Target, want, 1e-3) {
		t.Fatalf("OrbitController.Target after ShiftOrigin+Step = %v, want %v", orbit.Target, want)
	}

	// ArcballController with damping enabled.
	arc := NewArcballController(start, 10)
	arc.Damping = 8
	arc.ShiftOrigin(delta)
	arc.Step(dt)
	if !vec3Close(arc.Target, want, 1e-3) {
		t.Fatalf("ArcballController.Target after ShiftOrigin+Step = %v, want %v", arc.Target, want)
	}

	// FPSController.
	fps := NewFPSController(start)
	fps.ShiftOrigin(delta)
	if !vec3Close(fps.Pos, want, 1e-3) {
		t.Fatalf("FPSController.Pos = %v, want %v", fps.Pos, want)
	}

	// FlyController with damping enabled.
	fly := NewFreeFlyController(start)
	fly.MoveDamping = 8
	fly.ShiftOrigin(delta)
	fly.Step(dt)
	if !vec3Close(fly.Pos, want, 1e-3) {
		t.Fatalf("FlyController.Pos after ShiftOrigin+Step = %v, want %v", fly.Pos, want)
	}

	// ThirdPersonController.
	tp := NewThirdPersonController()
	tp.Pos = start
	tp.LookTarget = start.Add(math3d.Vec3{Z: -5})
	tp.ShiftOrigin(delta)
	if !vec3Close(tp.Pos, want, 1e-3) || !vec3Close(tp.LookTarget, want.Add(math3d.Vec3{Z: -5}), 1e-3) {
		t.Fatalf("ThirdPersonController shifted to pos=%v look=%v", tp.Pos, tp.LookTarget)
	}

	// Decal & DecalPool.
	d := NewDecal()
	d.Transform.Pos = start
	d.ShiftOrigin(delta)
	if !vec3Close(d.Transform.Pos, want, 1e-3) {
		t.Fatalf("Decal.Transform.Pos = %v, want %v", d.Transform.Pos, want)
	}

	pool := NewDecalPool(4)
	d2 := NewDecal()
	d2.Transform.Pos = start
	h := pool.Spawn(d2)
	pool.ShiftOrigin(delta)
	gotD, ok := pool.Get(h)
	if !ok || !vec3Close(gotD.Transform.Pos, want, 1e-3) {
		t.Fatalf("DecalPool entry = (%v, %v), want %v", gotD.Transform.Pos, ok, want)
	}

	// Standalone BVH.ShiftOrigin.
	bvh := NewBVH()
	bh := bvh.Insert(42, math3d.AABB{
		Min: start.Sub(math3d.Vec3{X: 1, Y: 1, Z: 1}),
		Max: start.Add(math3d.Vec3{X: 1, Y: 1, Z: 1}),
	}, "marker")
	bvh.ShiftOrigin(delta)
	hits := bvh.QueryAABB(math3d.AABB{
		Min: want.Sub(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}),
		Max: want.Add(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}),
	}, nil)
	if len(hits) != 1 || hits[0] != bh {
		t.Fatalf("standalone BVH QueryAABB after ShiftOrigin = %v, want [%v]", hits, bh)
	}
}

func TestSceneShiftOriginRefitsBeforeInsertingQueuedBVHNodes(t *testing.T) {
	const ox float32 = 100_000
	const oz float32 = -100_000
	delta := math3d.Vec3{X: -ox, Y: 0, Z: -oz}

	s := NewScene()
	existing := NewNode("existing")
	existing.SetPosition(math3d.Vec3{X: ox, Y: 0, Z: oz})
	existing.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	_ = s.Add(existing)
	_ = s.BVH()

	// Add a node whose bounds are queued (bvhQueued == true, hasBVH == false)
	// before ShiftOrigin so ShiftOrigin must refit existing leaves BEFORE inserting it.
	queued := NewNode("queued")
	queued.SetPosition(math3d.Vec3{X: ox + 5, Y: 0, Z: oz})
	queued.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}})
	_ = s.Add(queued)
	if queued.hasBVH || !queued.bvhQueued {
		t.Fatalf("expected queued node to have hasBVH=false, bvhQueued=true before ShiftOrigin")
	}

	s.ShiftOrigin(delta)

	if !queued.hasBVH || queued.bvhQueued {
		t.Fatalf("expected queued node to be inserted into BVH cleanly: hasBVH=%v bvhQueued=%v", queued.hasBVH, queued.bvhQueued)
	}
	// Both existing (at 0,0,0) and queued (at 5,0,0) must be hittable by raycasts,
	// and root internal bounds must NOT enclose pre-rebase coordinates (100_000, 0, -100_000).
	if hit, ok := s.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 5, Z: 0}, Dir: math3d.Vec3{Y: -1}}, LayerAll); !ok || hit.Node != existing {
		t.Fatalf("raycast on existing = (%v, %v), want existing", hit.Node, ok)
	}
	if hit, ok := s.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: 5, Y: 5, Z: 0}, Dir: math3d.Vec3{Y: -1}}, LayerAll); !ok || hit.Node != queued {
		t.Fatalf("raycast on queued = (%v, %v), want queued", hit.Node, ok)
	}
	if _, oldOK := s.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: ox, Y: 5, Z: oz}, Dir: math3d.Vec3{Y: -1}}, LayerAll); oldOK {
		t.Fatalf("raycast at stale pre-rebase coordinates unexpectedly hit")
	}
}
