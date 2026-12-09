package lightbake

import (
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

// cameraQuad returns a single-sided quad of half-size h in the plane z = 0 facing +Z.
func cameraQuad(h float32) render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{{X: -h, Y: -h}, {X: h, Y: -h}, {X: h, Y: h}, {X: -h, Y: h}},
		Normals:   []math3d.Vec3{n, n, n, n},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
}

// frontCamera returns an orthographic camera at z = 5 looking down -Z at the origin.
func frontCamera() *scene3d.Camera {
	return scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 100)
}

func TestRenderCameraEmissiveSurfaceRendersItsRadiance(t *testing.T) {
	emissive := math3d.Vec3{X: 2.5, Y: 0.75, Z: 0.125}
	scene := &Scene{Meshes: []StaticMesh{{
		Object:   "panel",
		Mesh:     cameraQuad(10),
		World:    math3d.Mat4Identity(),
		Material: Material{BaseColor: math3d.Vec3One(), Emissive: emissive},
	}}}
	img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: 4})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range img.Pix {
		if c != emissive {
			t.Fatalf("pixel %d = %v, want emissive radiance %v", i, c, emissive)
		}
	}
}

func TestRenderCameraMissReturnsSkyWithoutAmbient(t *testing.T) {
	scene := &Scene{Sky: Sky{
		Enabled:    true,
		SolidColor: math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8},
		Intensity:  1.5,
		Ambient:    math3d.Vec3{X: 1, Y: 1, Z: 1},
	}}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 2, 0.1, 100)
	img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 6, Height: 3, Samples: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}.Scale(1.5)
	for i, c := range img.Pix {
		if c != want {
			t.Fatalf("pixel %d = %v, want sky %v without ambient", i, c, want)
		}
	}
}

// TestRenderCameraDirectLightMatchesLambert checks a diffuse plane under one directional light against the analytic albedo * intensity * cos(theta) / pi, the Lambertian term of the rasterizer's PBR shading.
func TestRenderCameraDirectLightMatchesLambert(t *testing.T) {
	albedo := math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.25}
	const intensity, theta = 3, 0.6
	scene := &Scene{
		Meshes: []StaticMesh{{
			Object:   "plane",
			Mesh:     cameraQuad(10),
			World:    math3d.Mat4Identity(),
			Material: Material{BaseColor: albedo, Roughness: 1},
		}},
		Lights: []StaticLight{{
			Kind:      LightDirectional,
			Direction: math3d.Vec3{X: float32(math.Sin(theta)), Z: -float32(math.Cos(theta))},
			Color:     math3d.Vec3One(),
			Intensity: intensity,
		}},
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(40), 1, 0.1, 100)
	img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 4, DirectOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	k := float32(intensity * math.Cos(theta) / math.Pi)
	want := albedo.Scale(k)
	// With IOR 1 (F0 = 0) and v == l (V·H = 1), GGX specular and Fresnel vanish in render3d.EvaluatePBR, leaving only its Lambertian diffuse term.
	toLight := math3d.Vec3{X: -float32(math.Sin(theta)), Z: float32(math.Cos(theta))}
	pbrDiffuse := render3d.EvaluatePBR(math3d.Vec3{Z: 1}, toLight, toLight, render3d.PBRMaterial{BaseColor: albedo, Roughness: 1, IOR: 1}).Scale(float32(intensity * math.Cos(theta)))
	const tol = 1e-5
	if math.Abs(float64(pbrDiffuse.X-want.X)) > tol || math.Abs(float64(pbrDiffuse.Y-want.Y)) > tol || math.Abs(float64(pbrDiffuse.Z-want.Z)) > tol {
		t.Fatalf("EvaluatePBR diffuse term = %v, want analytic %v within %g", pbrDiffuse, want, tol)
	}
	for i, c := range img.Pix {
		if math.Abs(float64(c.X-want.X)) > tol || math.Abs(float64(c.Y-want.Y)) > tol || math.Abs(float64(c.Z-want.Z)) > tol {
			t.Fatalf("pixel %d = %v, want %v within %g", i, c, want, tol)
		}
	}
}

// cornerScene is a floor, a red wall, an emissive panel and an area light under a gradient sky, so every lighting path contributes noise.
func cornerScene() *Scene {
	floor := cameraQuad(2)
	rotX := math3d.RotateX(-math.Pi / 2)
	rotY := math3d.RotateY(math.Pi / 2)
	return &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: floor, World: rotX, Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}}},
			{Object: "wall", Mesh: floor, World: math3d.Translate(math3d.Vec3{X: -1}).Mul(rotY), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.1, Z: 0.1}}},
			{Object: "lamp", Mesh: cameraQuad(0.3), World: math3d.Translate(math3d.Vec3{Y: 1.5}).Mul(math3d.RotateX(math.Pi / 2)), Material: Material{Emissive: math3d.Vec3{X: 4, Y: 4, Z: 3}, DoubleSided: true}},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: 1, Y: 1, Z: 1}, Color: math3d.Vec3One(), Intensity: 4},
			{Kind: LightArea, Position: math3d.Vec3{X: 0.5, Y: 2, Z: 0.5}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 0.8, Height: 0.5, Color: math3d.Vec3One(), Intensity: 6},
		},
		Sky: Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{X: 0.3, Y: 0.5, Z: 0.9}, Horizon: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Ground: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
	}
}

func cornerCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 1.2, Z: 3}, math3d.DegToRad(50), 4.0/3.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{X: -0.5, Y: 0.3}, math3d.Vec3Up())
	return cam
}

func TestRenderCameraIsDeterministicForAnyWorkers(t *testing.T) {
	opts := CameraRenderOptions{Width: 40, Height: 30, Samples: 4, Bounces: 2, Seed: 7}
	render := func(o CameraRenderOptions) []math3d.Vec3 {
		t.Helper()
		img, err := renderSceneCamera(cornerScene(), cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	opts.Workers = 1
	one := render(opts)
	if again := render(opts); !slices.Equal(one, again) {
		t.Fatal("two renders with the same seed differ")
	}
	opts.Workers = 8
	if eight := render(opts); !slices.Equal(one, eight) {
		t.Fatal("Workers = 1 and Workers = 8 differ")
	}
	opts.Seed = 8
	if other := render(opts); slices.Equal(one, other) {
		t.Fatal("a different seed produced the same image")
	}
	var lit bool
	for _, c := range one {
		if c.X > c.Z && c.X > 0.05 {
			lit = true
			break
		}
	}
	if !lit {
		t.Fatal("expected the red wall to be visible and lit")
	}
}

func TestCameraImageToneMapMatchesApplyToneMap(t *testing.T) {
	radiance := math3d.Vec3{X: 0.9, Y: 0.35, Z: 2.4}
	img := &CameraImage{Width: 3, Height: 2, Pix: slices.Repeat([]math3d.Vec3{radiance}, 6)}
	opts := render3d.ToneMapOptions{Operator: render3d.ToneMapACES, Exposure: 1.5}
	c := render3d.ApplyToneMap(radiance, opts)
	want := color.RGBA{R: unorm8(c.X), G: unorm8(c.Y), B: unorm8(c.Z), A: 255}
	out := img.ToneMap(opts)
	for y := range 2 {
		for x := range 3 {
			if got := out.RGBAAt(x, y); got != want {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
	if got := unorm8(float32(math.NaN())); got != 0 {
		t.Fatalf("unorm8(NaN) = %d, want 0", got)
	}
	if got := unorm8(-1); got != 0 {
		t.Fatalf("unorm8(-1) = %d, want 0", got)
	}
	if got := unorm8(2); got != 255 {
		t.Fatalf("unorm8(2) = %d, want 255", got)
	}
	var nilImg *CameraImage
	if out := nilImg.ToneMap(opts); !out.Bounds().Empty() {
		t.Fatalf("nil CameraImage.ToneMap bounds = %v, want empty", out.Bounds())
	}
}

func TestCameraRenderOptionsNormalized(t *testing.T) {
	got, err := CameraRenderOptions{Width: 3, Height: 2}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if got.Samples != 64 || got.Bounces != 3 || got.Seed != 1 || got.Workers <= 0 {
		t.Fatalf("defaults = %+v", got)
	}
	explicit := CameraRenderOptions{Width: 3, Height: 2, Samples: 5, Bounces: 7, Seed: 9, Workers: 2}
	if got, err := explicit.normalized(); err != nil || got != explicit {
		t.Fatalf("explicit options changed to %+v (err %v)", got, err)
	}
	if got, err := (CameraRenderOptions{Width: 1, Height: 1, Bounces: 5, DirectOnly: true}).normalized(); err != nil || got.Bounces != 0 {
		t.Fatalf("DirectOnly bounces = %d (err %v), want 0", got.Bounces, err)
	}
	for name, o := range map[string]CameraRenderOptions{
		"zero width":       {Height: 2},
		"negative height":  {Width: 2, Height: -1},
		"too wide":         {Width: MaxCameraImageSize + 1, Height: 1},
		"negative samples": {Width: 1, Height: 1, Samples: -1},
		"too many samples": {Width: 1, Height: 1, Samples: MaxCameraSamples + 1},
		"negative bounces": {Width: 1, Height: 1, Bounces: -1},
		"too many bounces": {Width: 1, Height: 1, Bounces: MaxCameraBounces + 1},
	} {
		if _, err := o.normalized(); err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") {
			t.Errorf("%s: err = %v, want a lightbake error", name, err)
		}
	}
	if _, err := renderSceneCamera(&Scene{}, nil, CameraRenderOptions{Width: 1, Height: 1}); err == nil {
		t.Error("nil camera: want error")
	}
}
