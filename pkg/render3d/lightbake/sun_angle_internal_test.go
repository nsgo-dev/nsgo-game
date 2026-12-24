package lightbake

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// TestRenderCameraSunAngleSoftensShadowEdge checks that RenderCamera samples a sun's angular diameter too: a floor point 5 cm inside the edge of a roof 2 m above it is fully shadowed by a sun without an angle, and partly lit by one whose cone reaches past the edge (8 degrees spans 2 * 2 * tan(4) = 28 cm there).
func TestRenderCameraSunAngleSoftensShadowEdge(t *testing.T) {
	const intensity = 3
	render := func(angle float32) float32 {
		roof := cameraQuad(5)
		for i := range roof.Positions {
			roof.Positions[i].X = min(roof.Positions[i].X, 0.05)
			roof.Positions[i].Z = 2
		}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1}},
				{Object: "roof", Mesh: roof, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, DoubleSided: true}},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: intensity, Angle: angle}},
		}
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0.5}, 0.002, 1, 0.1, 1)
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 1, Height: 1, Samples: 1024, DirectOnly: true, Seed: 5})
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix[0].Y
	}
	lit := float32(intensity) * invPi
	if got := render(0); got != 0 {
		t.Errorf("sun without angle: shadowed floor radiance %v, want 0", got)
	}
	// The point sits 5 cm in from the edge of a disk 14 cm in radius, so about 28% of the cone clears the roof.
	if got := render(math3d.DegToRad(8)) / lit; !(got >= 0.2) || !(got <= 0.45) {
		t.Errorf("sun with an 8 degree angle: floor gets %.3f of full sun, want about 0.28", got)
	}
}
