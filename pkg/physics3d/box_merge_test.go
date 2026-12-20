package physics3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestMergeBoxesGreedy3D(t *testing.T) {
	// 1. Solid 4x2x3 block of unit cubes -> merges along X, then Z, then Y into 1 single box.
	var solid []physics3d.Box
	for y := range 2 {
		for z := range 3 {
			for x := range 4 {
				solid = append(solid, physics3d.BoxFromMinMax(
					physics3d.Vec3{X: float32(x), Y: float32(y), Z: float32(z)},
					physics3d.Vec3{X: float32(x + 1), Y: float32(y + 1), Z: float32(z + 1)},
				))
			}
		}
	}
	merged := physics3d.MergeBoxes(solid, 0)
	if len(merged) != 1 {
		t.Fatalf("4x2x3 solid merged into %d boxes, want 1: %+v", len(merged), merged)
	}
	if !approxVec(merged[0].Min(), physics3d.Vec3{X: 0, Y: 0, Z: 0}, 1e-5) ||
		!approxVec(merged[0].Max(), physics3d.Vec3{X: 4, Y: 2, Z: 3}, 1e-5) {
		t.Fatalf("merged solid bounds = [%v, %v], want [(0,0,0), (4,2,3)]", merged[0].Min(), merged[0].Max())
	}

	// 2. Wall with doorway: 3x3 wall missing (1,0,0) and (1,1,0) -> 7 cells merge to 3 boxes.
	var wall []physics3d.Box
	for y := range 3 {
		for x := range 3 {
			if x == 1 && y < 2 {
				continue
			}
			wall = append(wall, physics3d.BoxFromMinMax(
				physics3d.Vec3{X: float32(x), Y: float32(y), Z: 0},
				physics3d.Vec3{X: float32(x + 1), Y: float32(y + 1), Z: 1},
			))
		}
	}
	// Reverse input order to verify determinism.
	rev := make([]physics3d.Box, len(wall))
	for i := range wall {
		rev[i] = wall[len(wall)-1-i]
	}
	m1 := physics3d.MergeBoxes(wall, 0)
	m2 := physics3d.MergeBoxes(rev, 0)
	if len(m1) != 3 {
		t.Fatalf("doorway wall merged into %d boxes, want 3: %+v", len(m1), m1)
	}
	if len(m2) != len(m1) {
		t.Fatalf("order-dependent merge count: %d vs %d", len(m1), len(m2))
	}
	for i := range m1 {
		if m1[i] != m2[i] {
			t.Fatalf("order-dependent merge box[%d]: %+v vs %+v", i, m1[i], m2[i])
		}
	}

	// 3. Floating-point jitter within eps still merges cleanly.
	jitter := []physics3d.Box{
		physics3d.BoxFromMinMax(physics3d.Vec3{X: 0, Y: 0, Z: 0}, physics3d.Vec3{X: 1.0000001, Y: 1, Z: 1}),
		physics3d.BoxFromMinMax(physics3d.Vec3{X: 0.9999999, Y: 0.00001, Z: -0.00001}, physics3d.Vec3{X: 2, Y: 1.00001, Z: 0.99999}),
	}
	mj := physics3d.MergeBoxes(jitter, 1e-4)
	if len(mj) != 1 {
		t.Fatalf("jittered adjacent boxes merged into %d boxes, want 1", len(mj))
	}
}
