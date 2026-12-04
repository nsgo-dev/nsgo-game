package anim3d

import (
	"github.com/nsgo-dev/game/pkg/math3d"
	"testing"
)

type lineSpline struct{ n float32 }

func (l lineSpline) Length() float32                       { return l.n }
func (l lineSpline) PointAtDistance(d float32) math3d.Vec3 { return math3d.Vec3{X: d} }
func (l lineSpline) TangentAtDistance(float32) math3d.Vec3 { return math3d.Vec3Right() }
func (l lineSpline) Closed() bool                          { return false }

func TestSolveSplineIKPreservesBoneLengths(t *testing.T) {
	in := []math3d.Vec3{{}, {0, 1, 0}, {0, 3, 0}}
	out := SolveSplineIK(in, lineSpline{10}, 1)
	if len(out) != len(in) || out[0].X != 1 {
		t.Fatalf("out = %+v", out)
	}
	for i := 1; i < len(out); i++ {
		if d := out[i].Sub(out[i-1]).Len(); d < []float32{0, 1, 2}[i]-1e-3 || d > []float32{0, 1, 2}[i]+1e-3 {
			t.Fatalf("bone %d length %g", i, d)
		}
	}
}
