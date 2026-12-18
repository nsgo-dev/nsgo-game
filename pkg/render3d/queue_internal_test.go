package render3d

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestLODHistoryEvictsUnseenIDs(t *testing.T) {
	// #546: hysteresis history for transient IDs must not accumulate forever.
	vp := math3d.OrthoNO(-2, 2, -2, 2, 0.1, 100)
	var q Queue
	q.LODHysteresis = 0.1
	levels := []LODLevel{{MeshID: 1, MaxDistance: 10}, {MeshID: 2}}
	item := func(id uint64) DrawItem {
		return DrawItem{ID: id, MeshID: 1, MaterialID: 1, PipelineID: 1,
			WorldBounds: math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -1.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: -0.5}},
			Triangles:   12, Vertices: 8, LODs: levels}
	}
	q.Build(vp, math3d.Vec3Zero(), []DrawItem{item(1), item(2)})
	if len(q.prevLOD) != 2 {
		t.Fatalf("history = %d, want 2", len(q.prevLOD))
	}
	q.Build(vp, math3d.Vec3Zero(), []DrawItem{item(3)})
	if len(q.prevLOD) != 1 {
		t.Fatalf("history after eviction = %d, want 1", len(q.prevLOD))
	}
	if _, ok := q.prevLOD[3]; !ok {
		t.Error("current ID 3 is missing from history")
	}
}

func BenchmarkQueueBuildWithLODViewProj(b *testing.B) {
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 200).Mul(
		math3d.LookAt(math3d.Vec3{Y: 5, Z: 25}, math3d.Vec3Zero(), math3d.Vec3Up()),
	)
	camPos := math3d.Vec3{Y: 5, Z: 25}
	items := make([]DrawItem, 1000)
	for i := range items {
		x := float32((i%20)-10) * 1.2
		y := float32(((i/20)%10)-5) * 1.0
		z := float32(-(i / 200)) * 4.0
		blend := BlendOpaque
		if i%5 == 0 {
			blend = BlendAlphaBlend
		}
		items[i] = DrawItem{
			ID:          uint64(i + 1),
			MeshID:      uint32((i * 7) % 16),
			MaterialID:  uint32((i * 13) % 32),
			PipelineID:  uint32((i * 3) % 4),
			Blend:       blend,
			Transform:   math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z}),
			WorldBounds: math3d.AABB{Min: math3d.Vec3{X: x - 0.5, Y: y - 0.5, Z: z - 0.5}, Max: math3d.Vec3{X: x + 0.5, Y: y + 0.5, Z: z + 0.5}},
			Triangles:   120,
			Vertices:    80,
		}
	}
	var q Queue
	q.BuildWithLODViewProj(vp, vp, camPos, items, nil)
	b.ReportAllocs()
	for b.Loop() {
		q.BuildWithLODViewProj(vp, vp, camPos, items, nil)
	}
}
