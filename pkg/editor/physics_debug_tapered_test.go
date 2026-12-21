package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDrawPhysicsShape3DTapered(t *testing.T) {
	ed := &Editor{
		Camera3D: OrbitCamera3D{
			Target:   [3]float32{0, 0, 0},
			Yaw:      0.5,
			Pitch:    0.3,
			Distance: 8,
		},
	}

	cases := []struct {
		name  string
		shape physics3d.Shape
		want  bool
	}{
		{
			name:  "taperedCapsule",
			shape: physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.6, 0.25, 2.2)),
			want:  true,
		},
		{
			name:  "taperedCylinder",
			shape: physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.7, 0.3, 2.0)),
			want:  true,
		},
		{
			name:  "cone",
			shape: physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 0.8, 2.0)),
			want:  true,
		},
		{
			name:  "degenerateTaperedCapsule",
			shape: physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{}),
			want:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := core.NewDrawing(nil)
			ed.drawPhysicsShape3D(d, sceneformat.PhysicsDebugShape3D{
				Shape:    tc.shape,
				BodyKind: "dynamic",
			}, 640, 360)
			got := len(d.Ops) > 0
			if got != tc.want {
				t.Fatalf("drawPhysicsShape3D(%s) emitted ops=%v (len=%d), want %v", tc.name, got, len(d.Ops), tc.want)
			}
		})
	}
}
