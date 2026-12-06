package scenemodel

import (
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
)

func TestComputeEnvelopeWeightsEdgeCases(t *testing.T) {
	// 5 point joints along X = 0, 1, 2, 3, 4; verify boundary underflow, extreme distance, NaN, and top-4 selection.
	segA := [][3]float64{{0, 0, 0}, {1, 0, 0}, {2, 0, 0}, {3, 0, 0}, {4, 0, 0}}
	segB := segA

	t.Run("near_radius_boundary_falls_back_to_nearest_joint", func(t *testing.T) {
		// Vertex just inside radius=1 of joint 4 (x=4) at distance 1 - 1e-16 where smoothstep underflows.
		// Must weight primarily to joint 4, never silently snap to joint 0.
		pos := []math3d.Vec3{{X: 4, Y: float32(math.Nextafter(1.0, 0.0)), Z: 0}}
		js, ws := computeEnvelopeWeights(pos, segA, segB, 1.0)
		if js[0][0] != 4 {
			t.Fatalf("dominant joint = %d, want 4 (joints=%v weights=%v)", js[0][0], js[0], ws[0])
		}
		sum := ws[0].X + ws[0].Y + ws[0].Z + ws[0].W
		if math.Abs(float64(sum-1)) > 1e-4 {
			t.Fatalf("weight sum = %v, want 1", sum)
		}
	})

	t.Run("extreme_distance_avoids_float32_underflow", func(t *testing.T) {
		// At distance 1e25, 1/d^2 = 1e-50 underflows float32 unless scaled in float64 first.
		pos := []math3d.Vec3{{X: 1e25, Y: 0, Z: 0}}
		js, ws := computeEnvelopeWeights(pos, segA, segB, 0.5)
		sum := ws[0].X + ws[0].Y + ws[0].Z + ws[0].W
		if math.IsNaN(float64(sum)) || math.Abs(float64(sum-1)) > 1e-4 {
			t.Fatalf("weight sum = %v, want 1 (joints=%v weights=%v)", sum, js[0], ws[0])
		}
		if ws[0].X <= 0 {
			t.Fatalf("dominant weight = %v, want > 0", ws[0].X)
		}
	})

	t.Run("nan_position_produces_finite_normalized_weights", func(t *testing.T) {
		pos := []math3d.Vec3{{X: float32(math.NaN()), Y: 0, Z: 0}}
		js, ws := computeEnvelopeWeights(pos, segA, segB, 1.0)
		if js[0][0] != 0 || ws[0] != (math3d.Vec4{X: 1}) {
			t.Fatalf("NaN position produced joints=%v weights=%v, want joint 0 weight 1", js[0], ws[0])
		}
	})

	t.Run("top4_tie_breaking_uses_ascending_joint_order", func(t *testing.T) {
		// 6 identical zero-length bones at the origin: top 4 must be [0, 1, 2, 3] with equal 0.25 weights.
		same := make([][3]float64, 6)
		js, ws := computeEnvelopeWeights([]math3d.Vec3{{}}, same, same, 1.0)
		wantJ := [4]uint16{0, 1, 2, 3}
		if js[0] != wantJ {
			t.Fatalf("joints = %v, want %v", js[0], wantJ)
		}
		if math.Abs(float64(ws[0].X-0.25)) > 1e-5 || math.Abs(float64(ws[0].W-0.25)) > 1e-5 {
			t.Fatalf("weights = %v, want [0.25 0.25 0.25 0.25]", ws[0])
		}
	})
}
