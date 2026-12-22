package render3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestQueueSkipFrustumCull(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 50)
	vp := cam.ViewProj()

	box := func(center math3d.Vec3) math3d.AABB {
		half := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
		return math3d.AABB{Min: center.Sub(half), Max: center.Add(half)}
	}

	const (
		layerA uint32 = 1 << 0
		layerB uint32 = 1 << 1
	)

	items := []render3d.DrawItem{
		{
			ID:          1,
			MeshID:      1,
			MaterialID:  1,
			Layer:       layerA,
			Transform:   math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: -5}),
			WorldBounds: box(math3d.Vec3{X: 0, Y: 0, Z: -5}),
			Triangles:   12,
			Vertices:    8,
		},
		{
			ID:          2,
			MeshID:      2,
			MaterialID:  1,
			Layer:       layerA,
			Transform:   math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 100}), // far behind camera
			WorldBounds: box(math3d.Vec3{X: 0, Y: 0, Z: 100}),
			Triangles:   12,
			Vertices:    8,
		},
		{
			ID:              3,
			MeshID:          3,
			MaterialID:      1,
			Layer:           layerA,
			Transform:       math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 100}), // far behind camera, opted out
			WorldBounds:     box(math3d.Vec3{X: 0, Y: 0, Z: 100}),
			SkipFrustumCull: true,
			Triangles:       12,
			Vertices:        8,
		},
		{
			ID:              4,
			MeshID:          4,
			MaterialID:      1,
			Layer:           layerA,
			Transform:       math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: -2}),
			WorldBounds:     math3d.AABBEmpty(), // empty bounds, opted out
			SkipFrustumCull: true,
			Triangles:       24,
			Vertices:        16,
		},
		{
			ID:              5,
			MeshID:          5,
			MaterialID:      1,
			Layer:           layerB, // filtered out when LayerMask == layerA
			Transform:       math3d.Mat4Identity(),
			WorldBounds:     math3d.AABBEmpty(),
			SkipFrustumCull: true,
			Triangles:       12,
			Vertices:        8,
		},
	}

	var q render3d.Queue
	plan := q.Build(vp, cam.Pos, items)
	if plan.Stats.VisibleItems != 4 || plan.Stats.CulledItems != 1 {
		t.Fatalf("Build stats = visible:%d culled:%d, want 4/1", plan.Stats.VisibleItems, plan.Stats.CulledItems)
	}
	if !q.Visible(1) || q.Visible(2) || !q.Visible(3) || !q.Visible(4) || !q.Visible(5) {
		t.Fatalf("unexpected Visible flags: 1=%v 2=%v 3=%v 4=%v 5=%v",
			q.Visible(1), q.Visible(2), q.Visible(3), q.Visible(4), q.Visible(5))
	}
	// Empty-bounds SkipFrustumCull item must have finite DistanceSq and SortDepth.
	for _, d := range plan.Opaque {
		if math.IsNaN(float64(d.DistanceSq)) || math.IsNaN(float64(d.SortDepth)) {
			t.Fatalf("draw ID=%d has NaN distance/sortDepth: distSq=%v sortDepth=%v", d.ID, d.DistanceSq, d.SortDepth)
		}
	}

	// LayerMask still filters SkipFrustumCull items.
	q.LayerMask = layerA
	planA := q.Build(vp, cam.Pos, items)
	if planA.Stats.VisibleItems != 3 || q.Visible(5) {
		t.Fatalf("LayerMask=layerA: visible=%d vis(5)=%v, want 3/false", planA.Stats.VisibleItems, q.Visible(5))
	}

	// BuildShadowCasters keeps SkipFrustumCull casters too.
	casters := q.BuildShadowCasters(vp, layerA, items)
	if len(casters) != 3 {
		t.Fatalf("BuildShadowCasters len = %d, want 3 (IDs 1, 3, 4)", len(casters))
	}

	// Steady-state Build allocates zero times even with SkipFrustumCull + empty bounds.
	q.LayerMask = 0
	_ = q.Build(vp, cam.Pos, items)
	if allocs := testing.AllocsPerRun(20, func() {
		_ = q.Build(vp, cam.Pos, items)
	}); allocs != 0 {
		t.Fatalf("steady-state Queue.Build allocated %v times/op, want 0", allocs)
	}
}

func TestQueueSkipFrustumCullBypassesOcclusionBuffer(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	vp := cam.ViewProj()

	box := func(center math3d.Vec3) math3d.AABB {
		half := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
		return math3d.AABB{Min: center.Sub(half), Max: center.Add(half)}
	}

	// Build a large opaque occluder wall spanning the entire view at z = 0.
	occ := render3d.NewOcclusionBuffer(64, 64)
	occ.Clear()
	wall := render3d.NewBoxOccluder(math3d.AABB{
		Min: math3d.Vec3{X: -20, Y: -20, Z: -0.5},
		Max: math3d.Vec3{X: 20, Y: 20, Z: 0.5},
	}, math3d.Mat4Identity())
	occ.Rasterize(vp, wall)
	occ.BuildPyramid()

	items := []render3d.DrawItem{
		{
			ID:          1,
			MeshID:      1,
			MaterialID:  1,
			Transform:   math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: -10}), // behind occluder wall
			WorldBounds: box(math3d.Vec3{X: 0, Y: 0, Z: -10}),
			Triangles:   12,
			Vertices:    8,
		},
		{
			ID:              2,
			MeshID:          2,
			MaterialID:      1,
			Transform:       math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: -10}), // behind occluder wall, opted out
			WorldBounds:     box(math3d.Vec3{X: 0, Y: 0, Z: -10}),
			SkipFrustumCull: true,
			Triangles:       12,
			Vertices:        8,
		},
		{
			ID:              3,
			MeshID:          3,
			MaterialID:      1,
			Transform:       math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 50}), // behind camera (off-frustum), opted out
			WorldBounds:     box(math3d.Vec3{X: 0, Y: 0, Z: 50}),
			SkipFrustumCull: true,
			Triangles:       12,
			Vertices:        8,
		},
	}

	var q render3d.Queue
	plan := q.BuildWithOcclusion(vp, cam.Pos, items, occ)
	if q.Visible(1) {
		t.Fatal("normal occluded item (ID=1) should be culled by OcclusionBuffer")
	}
	if !q.Visible(2) {
		t.Fatal("SkipFrustumCull item behind occluder wall (ID=2) should survive occlusion culling")
	}
	if !q.Visible(3) {
		t.Fatal("off-frustum SkipFrustumCull item (ID=3) should survive when OcclusionBuffer is active")
	}
	if plan.Stats.VisibleItems != 2 || plan.Stats.Occluded != 1 {
		t.Fatalf("stats = visible:%d occluded:%d, want 2/1", plan.Stats.VisibleItems, plan.Stats.Occluded)
	}
}
