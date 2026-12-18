package render3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// regionCamera returns a perspective camera at z=10 looking at the origin, with and without a top-left quarter region.
func regionCamera() (full, region *scene3d.Camera) {
	full = scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9, 0.1, 100)
	full.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r := *full
	r.Projection.Region = scene3d.ProjectionRegion{MinX: 0, MinY: 0, MaxX: 0.5, MaxY: 0.5}
	return full, &r
}

func TestQueueRegionKeepsFullFrameLOD(t *testing.T) {
	levels := []render3d.LODLevel{
		{MeshID: 200, MinScreenRatio: 0.25},
		{MeshID: 201, MinScreenRatio: 0.08},
		{MeshID: 202},
	}
	// A box in the top-left quarter of the frame at a distance where the full frame picks the middle level; the region's matrix doubles its apparent size.
	item := render3d.DrawItem{ID: 1, PipelineID: 1, MaterialID: 1, MeshID: 999, WorldBounds: unitBoxAt(math3d.Vec3{X: -3, Y: 1.5}, 0.8), LODs: levels}
	full, region := regionCamera()

	var q render3d.Queue
	want := q.Build(full.ViewProj(), full.Pos, []render3d.DrawItem{item})
	if len(want.Opaque) != 1 || want.Opaque[0].MeshID != 201 {
		t.Fatalf("full frame plan = %+v, want one draw of the middle level, mesh 201", want.Opaque)
	}
	if got := q.Build(region.ViewProj(), region.Pos, []render3d.DrawItem{item}); len(got.Opaque) != 1 || got.Opaque[0].MeshID == 201 {
		t.Fatalf("region matrix alone plan = %+v, want a finer level than the full frame's, or the test does not exercise the region", got.Opaque)
	}
	got := q.BuildWithLODViewProj(region.ViewProj(), region.FullViewProj(), region.Pos, []render3d.DrawItem{item}, nil)
	if len(got.Opaque) != 1 || got.Opaque[0].MeshID != want.Opaque[0].MeshID {
		t.Fatalf("region plan with the full-frame LOD matrix = %+v, want mesh %d as in the full frame", got.Opaque, want.Opaque[0].MeshID)
	}

	// An item outside the region is still culled by the region's frustum.
	outside := item
	outside.ID = 2
	outside.WorldBounds = unitBoxAt(math3d.Vec3{X: 3, Y: -1.5}, 0.2)
	if plan := q.BuildWithLODViewProj(region.ViewProj(), region.FullViewProj(), region.Pos, []render3d.DrawItem{outside}, nil); len(plan.Opaque) != 0 {
		t.Fatalf("item outside the region drew %+v, want it culled", plan.Opaque)
	}
}

func TestFitCascadesFromCameraIgnoresRegion(t *testing.T) {
	full, region := regionCamera()
	lightDir := math3d.Vec3{X: -0.3, Y: -1, Z: -0.2}.Norm()
	cfg := render3d.CSMConfig{}
	if got, want := render3d.FitCascadesFromCamera(region, lightDir, cfg), render3d.FitCascadesFromCamera(full, lightDir, cfg); got != want {
		t.Fatalf("cascades with a region = %+v, want the full frame's %+v", got, want)
	}
}
