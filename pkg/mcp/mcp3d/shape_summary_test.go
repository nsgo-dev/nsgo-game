//go:build !release

package mcp3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestShapeSummaryTaperedShapes(t *testing.T) {
	tc := physics3d.VerticalTaperedCapsule(physics3d.Vec3{X: 1, Y: 2, Z: 3}, 0.6, 0.2, 2.4)
	gotCap := shapeSummary(physics3d.TaperedCapsuleShape(tc))
	if gotCap.Kind != "tapered_capsule" {
		t.Fatalf("tapered capsule Kind = %q, want tapered_capsule", gotCap.Kind)
	}
	if gotCap.Center == nil || gotCap.A == nil || gotCap.B == nil {
		t.Fatalf("tapered capsule missing geometry fields: %+v", gotCap)
	}
	if !(math.Abs(float64(gotCap.Radius-0.6)) <= 1e-5) {
		t.Fatalf("tapered capsule Radius = %v, want 0.6", gotCap.Radius)
	}
	wantSegH := tc.B.Sub(tc.A).Len()
	if !(math.Abs(float64(gotCap.Height-wantSegH)) <= 1e-5) {
		t.Fatalf("tapered capsule Height = %v, want %v", gotCap.Height, wantSegH)
	}

	cyl := physics3d.VerticalTaperedCylinder(physics3d.Vec3{X: -1, Y: 0, Z: 2}, 0.8, 0.3, 2.0)
	gotCyl := shapeSummary(physics3d.TaperedCylinderShape(cyl))
	if gotCyl.Kind != "tapered_cylinder" {
		t.Fatalf("tapered cylinder Kind = %q, want tapered_cylinder", gotCyl.Kind)
	}
	if gotCyl.Center == nil || gotCyl.A == nil || gotCyl.B == nil {
		t.Fatalf("tapered cylinder missing geometry fields: %+v", gotCyl)
	}
	if !(math.Abs(float64(gotCyl.Radius-0.8)) <= 1e-5) || !(math.Abs(float64(gotCyl.Height-2.0)) <= 1e-5) {
		t.Fatalf("tapered cylinder Radius=%v Height=%v, want 0.8, 2.0", gotCyl.Radius, gotCyl.Height)
	}

	cone := physics3d.VerticalCone(physics3d.Vec3{}, 0.7, 1.8)
	gotCone := shapeSummary(physics3d.TaperedCylinderShape(cone))
	if gotCone.Kind != "tapered_cylinder" || !(math.Abs(float64(gotCone.Radius-0.7)) <= 1e-5) || !(math.Abs(float64(gotCone.Height-1.8)) <= 1e-5) {
		t.Fatalf("cone shapeSummary = %+v, want tapered_cylinder r=0.7 h=1.8", gotCone)
	}
}
