package lightbake

import (
	"image/color"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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

// TestRenderCameraDirectLightMatchesEvaluatePBR checks a plane under one directional light, seen by an orthographic camera at an angle so every pixel has the same view direction, against render3d.EvaluatePBR times intensity times cos(theta): the rasterizer's shading of the same material and light, for a rough dielectric, a metal, a clearcoated plastic and a half-transmissive glass.
func TestRenderCameraDirectLightMatchesEvaluatePBR(t *testing.T) {
	const intensity, theta = 3, 0.6
	toLight := math3d.Vec3{X: -float32(math.Sin(theta)), Z: float32(math.Cos(theta))}
	view := math3d.Vec3{X: 0.5, Y: 0.3, Z: 1}.Norm()
	cam := scene3d.NewOrthographicCamera(view.Scale(5), 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	for name, mat := range map[string]Material{
		"rough dielectric": {BaseColor: math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.25}, Roughness: 1},
		"gold":             {BaseColor: math3d.Vec3{X: 1, Y: 0.77, Z: 0.34}, Metallic: 1, Roughness: 0.3},
		"clearcoat":        {BaseColor: math3d.Vec3{X: 0.6, Y: 0.05, Z: 0.05}, Roughness: 0.6, Clearcoat: 1, ClearcoatRoughness: 0.2},
		"glass":            {BaseColor: math3d.Vec3One(), Roughness: 0.4, Transmission: 0.5, IOR: 1.5},
	} {
		t.Run(name, func(t *testing.T) {
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: mat}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 4, DirectOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			pbr := render3d.PBRMaterial{BaseColor: mat.BaseColor, Metallic: mat.Metallic, Roughness: mat.Roughness, Clearcoat: mat.Clearcoat, ClearcoatRoughness: mat.ClearcoatRoughness, Transmission: mat.Transmission, IOR: mat.IOR}
			want := render3d.EvaluatePBR(math3d.Vec3{Z: 1}, view, toLight, pbr).Scale(float32(intensity * math.Cos(theta)))
			for i, c := range img.Pix {
				if !(relErr(c.X, want.X) <= 1e-4) || !(relErr(c.Y, want.Y) <= 1e-4) || !(relErr(c.Z, want.Z) <= 1e-4) {
					t.Fatalf("pixel %d = %v, want EvaluatePBR's %v", i, c, want)
				}
			}
		})
	}
}

// cornerScene is a floor, a red wall, an emissive panel, a gold and a glass sphere and an area light under a gradient sky, so every lighting path and lobe contributes noise.
func cornerScene() *Scene {
	floor := cameraQuad(2)
	sphere, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		panic(err)
	}
	rotX := math3d.RotateX(-math.Pi / 2)
	rotY := math3d.RotateY(math.Pi / 2)
	return &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: floor, World: rotX, Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}}},
			{Object: "wall", Mesh: floor, World: math3d.Translate(math3d.Vec3{X: -1}).Mul(rotY), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.1, Z: 0.1}}},
			{Object: "lamp", Mesh: cameraQuad(0.3), World: math3d.Translate(math3d.Vec3{Y: 1.5}).Mul(math3d.RotateX(math.Pi / 2)), Material: Material{Emissive: math3d.Vec3{X: 4, Y: 4, Z: 3}, DoubleSided: true}},
			{Object: "gold", Mesh: sphere, World: math3d.Translate(math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.4}).Mul(math3d.Scale(math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6})), Material: Material{BaseColor: math3d.Vec3{X: 1, Y: 0.77, Z: 0.34}, Metallic: 1, Roughness: 0.2, Clearcoat: 0.5}},
			{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{X: -0.4, Y: 0.3, Z: 0.6}).Mul(math3d.Scale(math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6})), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0.1, Transmission: 1, IOR: 1.5}},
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
	if got, err := explicit.normalized(); err != nil || !reflect.DeepEqual(got, explicit) {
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

func TestLensRaysConverge(t *testing.T) {
	for _, cam := range []*scene3d.Camera{scene3d.NewPerspectiveCamera(math3d.Vec3{}, 1, 1, 0.1, 100), scene3d.NewOrthographicCamera(math3d.Vec3{}, 2, 1, 0.1, 100)} {
		d := render3d.DepthOfFieldConfigFromCamera(cam, 4, 2, 6)
		inv, ok := cam.ViewProj().Inverse()
		if !ok {
			t.Fatal("camera inverse")
		}
		o := CameraRenderOptions{Width: 256, Height: 256, DepthOfField: &d}
		lens := newCameraLens(cam, inv, o)
		r := Ray{Origin: cam.Forward().Scale(0.1), Dir: cam.Forward()}
		rng := newTexelRNG(3, 1, 1, 1)
		for range 8 {
			s := lens.sample(r, &rng)
			if s.Origin == r.Origin {
				t.Fatal("no aperture offset")
			}
			point := s.Origin.Add(s.Dir.Scale(3.9 / s.Dir.Dot(cam.Forward())))
			if !(point.Sub(cam.Forward().Scale(4)).Len() <= 1e-5) {
				t.Fatalf("focus point %v", point)
			}
		}
		d.MaxBlurRadius = 0
		if newCameraLens(cam, inv, o).enabled {
			t.Fatal("zero aperture should preserve pinhole rays")
		}
	}
}

// A thin lens blurs a subject at infinity by LensBlur of the frame height, whatever the focus range and max blur say.
func TestLensBlurCalibratesThinLens(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, 1, 1, 0.1, 1e5)
	d := render3d.DepthOfFieldConfigFromCamera(cam, 4, 0.5, 1)
	d.LensBlur = 0.02
	inv, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("camera inverse")
	}
	o := CameraRenderOptions{Width: 128, Height: 128, DepthOfField: &d}
	lens := newCameraLens(cam, inv, o)
	if !lens.enabled {
		t.Fatal("LensBlur should enable the lens")
	}
	const z = 1e4
	fwd := cam.Forward()
	r := Ray{Origin: fwd.Scale(0.1), Dir: fwd}
	pixel := 2 * z * float32(math.Tan(0.5)) / float32(o.Height)
	rng := newTexelRNG(5, 1, 1, 1)
	var widest float32
	for range 256 {
		s := lens.sample(r, &rng)
		hit := s.Origin.Add(s.Dir.Scale((z - s.Origin.Dot(fwd)) / s.Dir.Dot(fwd)))
		widest = max(widest, hit.Sub(fwd.Scale(z)).Len()/pixel)
	}
	if want := d.LensBlur * float32(o.Height); !(widest >= 0.9*want) || !(widest <= want*1.001) {
		t.Fatalf("widest blur at infinity = %v pixels, want just under %v", widest, want)
	}
	d.MaxBlurRadius = 0
	if !newCameraLens(cam, inv, o).enabled {
		t.Fatal("LensBlur with MaxBlurRadius 0 should keep the lens")
	}
}

func TestAdaptiveCamera(t *testing.T) {
	scene := cornerScene()
	o := CameraRenderOptions{Width: 36, Height: 24, Samples: 64, Bounces: 2, Workers: 1, AdaptiveError: 0.01}
	render := func() *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	a := render()
	if a.SamplePlan == nil {
		t.Fatal("missing sample plan")
	}
	counts := a.SamplePlan.Counts
	if slices.Min(counts) != 24 || slices.Max(counts) != 64 {
		t.Fatalf("expected both early stops and capped pixels, got %d..%d", slices.Min(counts), slices.Max(counts))
	}
	o.Workers = 4
	b := render()
	if !slices.Equal(a.Pix, b.Pix) || !slices.Equal(counts, b.SamplePlan.Counts) {
		t.Fatal("worker-dependent adaptive image")
	}
	o.AdaptiveError = 0
	o.SamplePlan = a.SamplePlan
	if !slices.Equal(a.Pix, render().Pix) {
		t.Fatal("replay changed pixel averages")
	}
	o.SamplePlan = nil
	o.Samples = 11
	fixed := render()
	o.AdaptiveError = 0.05
	short := render()
	if fixed.SamplePlan != nil || !slices.Equal(fixed.Pix, short.Pix) || slices.Min(short.SamplePlan.Counts) != 11 {
		t.Fatal("short render must keep its exact budget")
	}
}

func TestAdaptiveValidation(t *testing.T) {
	for _, target := range []float64{-1, 1.1, math.NaN(), math.Inf(1)} {
		if _, err := (CameraRenderOptions{Width: 1, Height: 1, AdaptiveError: target}).normalized(); err == nil {
			t.Fatalf("accepted %v", target)
		}
	}
	for _, plan := range []CameraSamplePlan{{1, 2, []uint32{1, 1}}, {2, 1, nil}, {2, 1, []uint32{0, 1}}, {2, 1, []uint32{1, 65}}} {
		if _, err := (CameraRenderOptions{Width: 2, Height: 1, SamplePlan: &plan}).normalized(); err == nil {
			t.Fatalf("accepted %+v", plan)
		}
	}
	if _, err := (CameraRenderOptions{Width: 1, Height: 1, AdaptiveError: 0.05, SamplePlan: &CameraSamplePlan{1, 1, []uint32{1}}}).normalized(); err == nil {
		t.Fatal("accepted simultaneous replay and adaptation")
	}
}

func TestAdaptiveSingleChannelSpike(t *testing.T) {
	var v cameraVariance
	for n := 1; n <= 64; n++ {
		c := math3d.Vec3{Y: 10, Z: 0.0001}
		if n == 19 {
			c.Z = 0.1
		}
		if v.converged(c, n, 0.05) {
			t.Fatalf("stopped at %d despite blue spike", n)
		}
	}
}
