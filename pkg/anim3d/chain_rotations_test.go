package anim3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// chainFK returns the positions of a root-to-tip chain of local transforms.
func chainFK(local []math3d.Transform) []math3d.Vec3 {
	out := make([]math3d.Vec3, len(local))
	parent := math3d.TransformIdentity()
	for i, tr := range local {
		parent = parent.Mul(tr)
		out[i] = parent.Pos
	}
	return out
}

func TestSolveChainRotationsPlacesJointsOnTheSolvedPoints(t *testing.T) {
	twist := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7)
	local := []math3d.Transform{
		{Pos: math3d.Vec3{Y: 1}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.2), Scale: math3d.Vec3{X: 2, Y: 2, Z: 2}},
		{Pos: math3d.Vec3{X: 0.5}, Rot: twist, Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		{Pos: math3d.Vec3{X: 0.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		{Pos: math3d.Vec3{X: 0.5}, Rot: twist, Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}},
	}
	goal := math3d.Vec3{X: 0.6, Y: 1.4, Z: 1.2}
	solved := anim3d.SolveFABRIK(chainFK(local), goal, 32, 1e-5)
	before := append([]math3d.Transform(nil), local...)

	rotations := anim3d.SolveChainRotations(local, solved)
	if len(rotations) != len(local) {
		t.Fatalf("len(rotations) = %d, want %d", len(rotations), len(local))
	}
	for i := range local {
		if local[i] != before[i] {
			t.Fatalf("local[%d] mutated: %v, was %v", i, local[i], before[i])
		}
	}
	if rotations[len(rotations)-1] != local[len(local)-1].Rot {
		t.Fatalf("tip rotation = %v, want it unchanged", rotations[len(rotations)-1])
	}
	posed := append([]math3d.Transform(nil), local...)
	for i := range posed {
		posed[i].Rot = rotations[i]
	}
	for i, p := range chainFK(posed) {
		if d := p.Dist(solved[i]); !(d <= 1e-4) {
			t.Fatalf("joint %d at %v, %v from its solved point %v", i, p, d, solved[i])
		}
	}
	if d := chainFK(posed)[len(posed)-1].Dist(goal); !(d <= 1e-3) {
		t.Fatalf("tip is %v from the goal", d)
	}
}

func TestSolveChainRotationsKeepsAnUnmovedChain(t *testing.T) {
	local := []math3d.Transform{
		{Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.4), Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		{Pos: math3d.Vec3{X: 1}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.3), Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		{Pos: math3d.Vec3{X: 1}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}},
	}
	rotations := anim3d.SolveChainRotations(local, chainFK(local))
	for i, q := range rotations {
		if !(q.Dot(local[i].Rot) >= 1-1e-6) && !(q.Dot(local[i].Rot) <= -1+1e-6) {
			t.Fatalf("rotation %d = %v, want the unchanged %v", i, q, local[i].Rot)
		}
	}
	if got := anim3d.SolveChainRotations(local, chainFK(local)[:2]); got != nil {
		t.Fatalf("mismatched lengths = %v, want nil", got)
	}
	if got := anim3d.SolveChainRotations(nil, nil); got != nil {
		t.Fatalf("empty chain = %v, want nil", got)
	}
}
