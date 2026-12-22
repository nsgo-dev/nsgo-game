package render3d_test

import (
	"cmp"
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

func TestQueueRenderOrderAndBatchSplitting(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	vp := cam.ViewProj()

	boxAt := func(z float32) (math3d.Mat4, math3d.AABB) {
		c := math3d.Vec3{Z: z}
		h := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
		return math3d.Translate(c), math3d.AABB{Min: c.Sub(h), Max: c.Add(h)}
	}
	mNear, bNear := boxAt(5)
	mMid, bMid := boxAt(0)
	mFar, bFar := boxAt(-5)

	items := []render3d.DrawItem{
		// Opaque items: same pipeline/material/mesh across RenderOrder tiers -5, 0, 10,
		// plus two items sharing RenderOrder=0 that should batch together.
		{ID: 1, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendOpaque, RenderOrder: 10, Transform: mNear, WorldBounds: bNear, Triangles: 12, Vertices: 8},
		{ID: 2, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendOpaque, RenderOrder: 0, Transform: mFar, WorldBounds: bFar, Triangles: 12, Vertices: 8},
		{ID: 3, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendOpaque, RenderOrder: 0, Transform: mMid, WorldBounds: bMid, Triangles: 12, Vertices: 8},
		{ID: 4, PipelineID: 9, MaterialID: 9, MeshID: 9, Blend: render3d.BlendOpaque, RenderOrder: -5, Transform: mFar, WorldBounds: bFar, Triangles: 12, Vertices: 8},
		// Transparent items: nearer item (ID 10) has RenderOrder -1 so it must draw BEFORE
		// farther RenderOrder 0 items (IDs 11, 12); within RenderOrder 0, back-to-front still applies.
		{ID: 10, PipelineID: 2, MaterialID: 2, MeshID: 2, Blend: render3d.BlendAlphaBlend, RenderOrder: -1, Transform: mNear, WorldBounds: bNear, Triangles: 2, Vertices: 4},
		{ID: 11, PipelineID: 2, MaterialID: 2, MeshID: 2, Blend: render3d.BlendAlphaBlend, RenderOrder: 0, Transform: mMid, WorldBounds: bMid, Triangles: 2, Vertices: 4},
		{ID: 12, PipelineID: 2, MaterialID: 2, MeshID: 2, Blend: render3d.BlendAlphaBlend, RenderOrder: 0, Transform: mFar, WorldBounds: bFar, Triangles: 2, Vertices: 4},
		{ID: 13, PipelineID: 2, MaterialID: 2, MeshID: 2, Blend: render3d.BlendAlphaBlend, RenderOrder: 5, Transform: mFar, WorldBounds: bFar, Triangles: 2, Vertices: 4},
	}

	var q render3d.Queue
	plan := q.Build(vp, cam.Pos, items)

	// Opaque order: ID 4 (order -5), ID 3 (order 0, closer), ID 2 (order 0, farther), ID 1 (order 10).
	wantOpaque := []uint64{4, 3, 2, 1}
	if len(plan.Opaque) != len(wantOpaque) {
		t.Fatalf("Opaque len = %d, want %d", len(plan.Opaque), len(wantOpaque))
	}
	for i, wantID := range wantOpaque {
		if plan.Opaque[i].ID != wantID {
			t.Fatalf("Opaque[%d].ID = %d (RenderOrder=%d), want %d", i, plan.Opaque[i].ID, plan.Opaque[i].RenderOrder, wantID)
		}
	}

	// InstanceBatch must never merge items across different RenderOrder values.
	if len(plan.Batches) != 3 {
		t.Fatalf("Batches len = %d, want 3 (orders -5, 0 [2 instances], 10)", len(plan.Batches))
	}
	if plan.Batches[0].RenderOrder != -5 || len(plan.Batches[0].Transforms) != 1 ||
		plan.Batches[1].RenderOrder != 0 || len(plan.Batches[1].Transforms) != 2 ||
		plan.Batches[2].RenderOrder != 10 || len(plan.Batches[2].Transforms) != 1 {
		t.Fatalf("unexpected batches: %+v", plan.Batches)
	}

	// Transparent order: ID 10 (order -1), ID 12 (order 0, far), ID 11 (order 0, mid), ID 13 (order 5).
	wantTrans := []uint64{10, 12, 11, 13}
	if len(plan.Transparent) != len(wantTrans) {
		t.Fatalf("Transparent len = %d, want %d", len(plan.Transparent), len(wantTrans))
	}
	for i, wantID := range wantTrans {
		if plan.Transparent[i].ID != wantID {
			t.Fatalf("Transparent[%d].ID = %d (RenderOrder=%d), want %d", i, plan.Transparent[i].ID, plan.Transparent[i].RenderOrder, wantID)
		}
	}

	// BuildShadowCasters preserves RenderOrder on ResolvedDraw.
	casters := q.BuildShadowCasters(vp, 0, items)
	if len(casters) != len(items) || casters[0].RenderOrder != 10 || casters[3].RenderOrder != -5 {
		t.Fatalf("BuildShadowCasters did not copy RenderOrder: len=%d first=%d fourth=%d", len(casters), casters[0].RenderOrder, casters[3].RenderOrder)
	}

	// Steady-state Build allocates zero times.
	if allocs := testing.AllocsPerRun(50, func() {
		_ = q.Build(vp, cam.Pos, items)
	}); allocs != 0 {
		t.Fatalf("steady-state Queue.Build with RenderOrder allocated %v times/op, want 0", allocs)
	}
}

func TestQueueCustomSortHooks(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	vp := cam.ViewProj()

	boxAt := func(z float32) (math3d.Mat4, math3d.AABB) {
		c := math3d.Vec3{Z: z}
		h := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
		return math3d.Translate(c), math3d.AABB{Min: c.Sub(h), Max: c.Add(h)}
	}
	mNear, bNear := boxAt(5)
	mMid, bMid := boxAt(0)
	mFar, bFar := boxAt(-5)

	items := []render3d.DrawItem{
		{ID: 1, PipelineID: 3, MaterialID: 3, MeshID: 1, Blend: render3d.BlendOpaque, RenderOrder: 2, Transform: mNear, WorldBounds: bNear},
		{ID: 2, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendOpaque, RenderOrder: 1, Transform: mFar, WorldBounds: bFar},
		{ID: 3, PipelineID: 2, MaterialID: 2, MeshID: 1, Blend: render3d.BlendOpaque, RenderOrder: 3, Transform: mMid, WorldBounds: bMid},
		{ID: 10, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendAlphaBlend, RenderOrder: 1, Transform: mNear, WorldBounds: bNear},
		{ID: 11, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendAlphaBlend, RenderOrder: 2, Transform: mFar, WorldBounds: bFar},
		{ID: 12, PipelineID: 1, MaterialID: 1, MeshID: 1, Blend: render3d.BlendAlphaBlend, RenderOrder: 0, Transform: mMid, WorldBounds: bMid},
	}

	var q render3d.Queue
	// Custom opaque comparator: strict front-to-back by SortDepth ignoring PipelineID and RenderOrder.
	q.OpaqueSort = func(a, b render3d.ResolvedDraw) int {
		return cmp.Compare(a.SortDepth, b.SortDepth)
	}
	// Custom transparent comparator: front-to-back by SortDepth (e.g. under-blending).
	q.TransparentSort = func(a, b render3d.ResolvedDraw) int {
		return cmp.Compare(a.SortDepth, b.SortDepth)
	}

	plan := q.Build(vp, cam.Pos, items)
	wantOpaque := []uint64{1, 3, 2}
	for i, id := range wantOpaque {
		if plan.Opaque[i].ID != id {
			t.Fatalf("custom OpaqueSort[%d].ID = %d, want %d", i, plan.Opaque[i].ID, id)
		}
	}
	wantTrans := []uint64{10, 12, 11}
	for i, id := range wantTrans {
		if plan.Transparent[i].ID != id {
			t.Fatalf("custom TransparentSort[%d].ID = %d, want %d", i, plan.Transparent[i].ID, id)
		}
	}

	// Steady-state Build with custom sort hooks must allocate zero times.
	if allocs := testing.AllocsPerRun(50, func() {
		_ = q.Build(vp, cam.Pos, items)
	}); allocs != 0 {
		t.Fatalf("steady-state Queue.Build with custom sort hooks allocated %v times/op, want 0", allocs)
	}

	// DefaultOpaqueSort / DefaultTransparentSort match nil hook behavior.
	qDefault := render3d.Queue{
		OpaqueSort:      render3d.DefaultOpaqueSort,
		TransparentSort: render3d.DefaultTransparentSort,
	}
	var qNil render3d.Queue
	pDef := qDefault.Build(vp, cam.Pos, items)
	pNil := qNil.Build(vp, cam.Pos, items)
	for i := range pNil.Opaque {
		if pDef.Opaque[i].ID != pNil.Opaque[i].ID {
			t.Fatalf("DefaultOpaqueSort mismatch at %d: %d vs %d", i, pDef.Opaque[i].ID, pNil.Opaque[i].ID)
		}
	}
	for i := range pNil.Transparent {
		if pDef.Transparent[i].ID != pNil.Transparent[i].ID {
			t.Fatalf("DefaultTransparentSort mismatch at %d: %d vs %d", i, pDef.Transparent[i].ID, pNil.Transparent[i].ID)
		}
	}
}
