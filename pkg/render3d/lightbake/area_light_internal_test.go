package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// renderPlaneCenter path-traces the middle of a diffuse plane at z = 0 facing +Z, lit only by lights, through a 1x1 orthographic camera 0.02 m wide, and returns the pixel's radiance. With IOR 1 (F0 = 0) and lights near the view direction, Fresnel and GGX specular vanish, leaving the Lambertian term.
func renderPlaneCenter(t *testing.T, albedo math3d.Vec3, lights []StaticLight, samples int) math3d.Vec3 {
	t.Helper()
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: Material{BaseColor: albedo, Roughness: 1, IOR: 1}}},
		Lights: lights,
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0.5}, 0.02, 1, 0.1, 100)
	img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 1, Height: 1, Samples: samples, DirectOnly: true, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	return img.Pix[0]
}

func relErr(got, want float32) float64 {
	return math.Abs(float64(got-want)) / math.Abs(float64(want))
}

// TestAreaLightFarAlongNormalMatchesPointLight checks the intensity convention render3d.AreaLight documents: a small area light far from a diffuse plane gives the irradiance of a point light of the same intensity times the emitter's cosine.
func TestAreaLightFarAlongNormalMatchesPointLight(t *testing.T) {
	albedo := math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.4}
	const intensity, dist = 30, 6
	pos := math3d.Vec3{Z: dist}
	point := renderPlaneCenter(t, albedo, []StaticLight{{Kind: LightPoint, Position: pos, Color: math3d.Vec3One(), Intensity: intensity}}, 4)
	want := albedo.Scale(intensity / (math.Pi * dist * dist))
	if !(relErr(point.Y, want.Y) <= 1e-4) {
		t.Fatalf("point light radiance %v, want %v", point, want)
	}
	for _, tilt := range []float64{0, 0.7} {
		dir := math3d.Vec3{Y: float32(math.Sin(tilt)), Z: -float32(math.Cos(tilt))}
		area := renderPlaneCenter(t, albedo, []StaticLight{{
			Kind: LightArea, Position: pos, Direction: dir, Right: math3d.Vec3{X: 1},
			Width: 0.1, Height: 0.1, Color: math3d.Vec3One(), Intensity: intensity,
		}}, 64)
		wantArea := point.Scale(float32(math.Cos(tilt)))
		if !(relErr(area.X, wantArea.X) <= 2e-3) || !(relErr(area.Y, wantArea.Y) <= 2e-3) || !(relErr(area.Z, wantArea.Z) <= 2e-3) {
			t.Errorf("tilt %.1f: area light radiance %v, want point light times emitter cosine %v", tilt, area, wantArea)
		}
	}
}

// TestAreaLightNearFieldMatchesFormFactor checks a large area light close above a plane against the exact form factor of a parallel rectangle centered over the point, where the inverse-square approximation no longer holds.
func TestAreaLightNearFieldMatchesFormFactor(t *testing.T) {
	const intensity, size, height = 30, 2.0, 1.0
	albedo := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	got := renderPlaneCenter(t, albedo, []StaticLight{{
		Kind: LightArea, Position: math3d.Vec3{Z: height}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1},
		Width: size, Height: size, Color: math3d.Vec3One(), Intensity: intensity,
	}}, 1<<14)
	// Form factor from a point to a parallel rectangle with a corner above it (sides x, y at height 1), times four quadrants.
	x := size / 2 / height
	y := size / 2 / height
	quadrant := (x/math.Sqrt(1+x*x)*math.Atan(y/math.Sqrt(1+x*x)) + y/math.Sqrt(1+y*y)*math.Atan(x/math.Sqrt(1+y*y))) / (2 * math.Pi)
	formFactor := 4 * quadrant
	radiance := intensity / (size * size)
	// Outgoing diffuse radiance is albedo / pi * irradiance, and irradiance is pi * radiance * form factor.
	want := float32(0.5 * radiance * formFactor)
	if !(relErr(got.Y, want) <= 0.02) {
		t.Fatalf("near-field area light radiance %v, want %v (form factor %.4f) within 2%%", got.Y, want, formFactor)
	}
}

// TestAreaLightIsOneSidedAndRespectsRange checks that a plane behind the emitting face and a plane beyond Range get no light.
func TestAreaLightIsOneSidedAndRespectsRange(t *testing.T) {
	albedo := math3d.Vec3One()
	light := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: 1}, Direction: math3d.Vec3{Z: 1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 10}
	if got := renderPlaneCenter(t, albedo, []StaticLight{light}, 16); got != (math3d.Vec3{}) {
		t.Errorf("plane behind the emitting face = %v, want black", got)
	}
	light.Direction = math3d.Vec3{Z: -1}
	light.Range = 0.9
	if got := renderPlaneCenter(t, albedo, []StaticLight{light}, 16); got != (math3d.Vec3{}) {
		t.Errorf("plane beyond Range = %v, want black", got)
	}
	light.Range = 0
	light.Width = 0
	if got := renderPlaneCenter(t, albedo, []StaticLight{light}, 16); got != (math3d.Vec3{}) {
		t.Errorf("zero-width area light = %v, want black", got)
	}
}
