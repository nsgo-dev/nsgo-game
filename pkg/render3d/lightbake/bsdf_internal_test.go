package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func unitSphere(t *testing.T) render3d.Mesh {
	t.Helper()
	m, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// directionalAlbedo integrates render3d.EvaluatePBR(n, v, l) * n.l over the hemisphere around n = +Z for a view at angle viewTheta from n, with a midpoint rule in cos(theta) refined near the mirror direction.
func directionalAlbedo(mat render3d.PBRMaterial, viewTheta float64) float64 {
	n := math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: float32(math.Sin(viewTheta)), Z: float32(math.Cos(viewTheta))}
	const nTheta, nPhi = 4000, 720
	var sum float64
	for i := range nTheta {
		// Sample theta densely near 0 (where the narrow lobes of a view along n peak) with theta = (pi/2) * s^2.
		s0, s1 := float64(i)/nTheta, float64(i+1)/nTheta
		th0, th1 := math.Pi/2*s0*s0, math.Pi/2*s1*s1
		th := 0.5 * (th0 + th1)
		dCos := math.Cos(th0) - math.Cos(th1)
		for j := range nPhi {
			phi := (float64(j) + 0.5) / nPhi * 2 * math.Pi
			l := math3d.Vec3{X: float32(math.Sin(th) * math.Cos(phi)), Y: float32(math.Sin(th) * math.Sin(phi)), Z: float32(math.Cos(th))}
			f := render3d.EvaluatePBR(n, v, l, mat)
			sum += float64(f.Y) * math.Cos(th) * dCos * (2 * math.Pi / nPhi)
		}
	}
	return sum
}

// TestRenderCameraWhiteFurnaceMetal renders white metal under a uniform white sky with one bounce, so a pixel's radiance is the BRDF's directional albedo, and checks it against a numerical integral of render3d.EvaluatePBR for several roughness values, head-on and at 60 degrees. A flat plane checks the estimator exactly; a sphere, whose facets clip directions near its horizon, checks the center of a sphere is never black and close to the integral.
func TestRenderCameraWhiteFurnaceMetal(t *testing.T) {
	sphere := unitSphere(t)
	for _, tc := range []struct {
		roughness float32
		viewTheta float64
	}{
		{0.1, 0}, {0.3, 0}, {0.6, 0}, {1, 0}, {0.5, math.Pi / 3},
	} {
		mat := Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: tc.roughness}
		want := directionalAlbedo(render3d.PBRMaterial{BaseColor: mat.BaseColor, Metallic: 1, Roughness: tc.roughness}, tc.viewTheta)
		view := math3d.Vec3{X: float32(math.Sin(tc.viewTheta)), Z: float32(math.Cos(tc.viewTheta))}
		render := func(mesh render3d.Mesh, target, view math3d.Vec3) float32 {
			t.Helper()
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "metal", Mesh: mesh, World: math3d.Mat4Identity(), Material: mat}},
				Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
			}
			// An orthographic camera 2 mm wide looking at target along -view.
			cam := scene3d.NewOrthographicCamera(target.Add(view.Scale(3)), 0.002, 1, 0.1, 10)
			cam.LookAt(target, math3d.Vec3Up())
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 1, Height: 1, Samples: 1 << 16, Bounces: 1, Seed: 5})
			if err != nil {
				t.Fatal(err)
			}
			return img.Pix[0].Y
		}
		// The plane faces +Z and is seen along view; the sphere is seen along +Z at the point whose normal is view.
		plane := render(cameraQuad(10), math3d.Vec3{}, view)
		ball := render(sphere, view.Scale(0.5), math3d.Vec3{Z: 1})
		t.Logf("roughness %.1f, view %.0f deg: integral %.4f, plane %.4f, sphere %.4f", tc.roughness, tc.viewTheta*180/math.Pi, want, plane, ball)
		if !(relErr(plane, float32(want)) <= 0.01) {
			t.Errorf("roughness %.1f, view %.0f deg: plane albedo %.4f, want EvaluatePBR's directional albedo %.4f within 1%%", tc.roughness, tc.viewTheta*180/math.Pi, plane, want)
		}
		if !(ball > 0.2) || !(relErr(ball, float32(want)) <= 0.02) {
			t.Errorf("roughness %.1f, view %.0f deg: sphere albedo %.4f, want EvaluatePBR's directional albedo %.4f within 2%%", tc.roughness, tc.viewTheta*180/math.Pi, ball, want)
		}
	}
}

// TestRenderCameraGlassSphereInvertsBackground looks through a glass sphere at a backdrop that is red on the left and blue on the right: the sphere acts as a ball lens and shows it swapped, while the backdrop beside the sphere shows it as it is.
func TestRenderCameraGlassSphereInvertsBackground(t *testing.T) {
	half := func(x float32, c math3d.Vec3) StaticMesh {
		return StaticMesh{Object: "backdrop", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{X: x, Z: -3}), Material: Material{Emissive: c}}
	}
	red, blue := math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}
	scene := &Scene{Meshes: []StaticMesh{
		half(-2, red), half(2, blue),
		{Object: "glass", Mesh: unitSphere(t), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: 1.5}},
	}}
	const w, h = 40, 20
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 1, 2, 0.1, 20)
	img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: w, Height: h, Samples: 16, Bounces: 4, Seed: 2})
	if err != nil {
		t.Fatal(err)
	}
	at := func(x float32) math3d.Vec3 {
		s, _, _ := cam.WorldToScreen(math3d.Vec3{X: x}, w, h)
		return img.At(int(s.X), int(s.Y))
	}
	for _, tc := range []struct {
		x       float32
		wantRed bool
		where   string
	}{
		{-0.8, true, "left of the sphere"},
		{0.8, false, "right of the sphere"},
		{-0.2, false, "left half of the sphere"},
		{0.2, true, "right half of the sphere"},
	} {
		c := at(tc.x)
		if isRed := c.X > 2*c.Z; isRed != tc.wantRed || !(c.X+c.Z > 0.3) {
			t.Errorf("%s (x = %.1f) = %v, want %s", tc.where, tc.x, c, map[bool]string{true: "red", false: "blue"}[tc.wantRed])
		}
	}
}

func TestFresnelDielectric(t *testing.T) {
	if f := fresnelDielectric(1, 1.5); !(math.Abs(float64(f-0.04)) <= 1e-4) {
		t.Errorf("normal incidence into glass = %v, want 0.04", f)
	}
	if f := fresnelDielectric(1, 1/1.5); !(math.Abs(float64(f-0.04)) <= 1e-4) {
		t.Errorf("normal incidence out of glass = %v, want 0.04", f)
	}
	// Past the critical angle asin(1/1.5) ~ 41.8 degrees, light inside glass is totally reflected.
	if f := fresnelDielectric(float32(math.Cos(0.8)), 1/1.5); f != 1 {
		t.Errorf("total internal reflection = %v, want 1", f)
	}
	if _, ok := refractDir(math3d.Vec3{X: float32(math.Sin(0.8)), Z: float32(math.Cos(0.8))}, math3d.Vec3{Z: 1}, 1.5); ok {
		t.Error("refractDir past the critical angle: want total internal reflection")
	}
	// Snell: sin(theta_t) = sin(theta_i) / 1.5 entering glass.
	tr, ok := refractDir(math3d.Vec3{X: float32(math.Sin(0.6)), Z: float32(math.Cos(0.6))}, math3d.Vec3{Z: 1}, 1/1.5)
	if !ok || !(math.Abs(float64(-tr.X)-math.Sin(0.6)/1.5) <= 1e-5) || !(tr.Z < 0) {
		t.Errorf("refracted direction %v, want sin(theta_t) = %v going into the surface", tr, math.Sin(0.6)/1.5)
	}
}
