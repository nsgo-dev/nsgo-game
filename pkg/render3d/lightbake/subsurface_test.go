package lightbake

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// closedBoxMesh builds a watertight axis-aligned closed box centered at the origin with half-extents (hx, hy, hz), outward-facing CCW triangles, vertex normals, UVs and tangents.
func closedBoxMesh(hx, hy, hz float32) render3d.Mesh {
	type face struct {
		n  math3d.Vec3
		t  math3d.Vec4
		p0 math3d.Vec3
		p1 math3d.Vec3
		p2 math3d.Vec3
		p3 math3d.Vec3
	}
	faces := []face{
		// +Z front
		{math3d.Vec3{Z: 1}, math3d.Vec4{X: 1, W: 1},
			math3d.Vec3{X: -hx, Y: -hy, Z: hz}, math3d.Vec3{X: hx, Y: -hy, Z: hz},
			math3d.Vec3{X: hx, Y: hy, Z: hz}, math3d.Vec3{X: -hx, Y: hy, Z: hz}},
		// -Z back
		{math3d.Vec3{Z: -1}, math3d.Vec4{X: -1, W: 1},
			math3d.Vec3{X: hx, Y: -hy, Z: -hz}, math3d.Vec3{X: -hx, Y: -hy, Z: -hz},
			math3d.Vec3{X: -hx, Y: hy, Z: -hz}, math3d.Vec3{X: hx, Y: hy, Z: -hz}},
		// +X right
		{math3d.Vec3{X: 1}, math3d.Vec4{Z: -1, W: 1},
			math3d.Vec3{X: hx, Y: -hy, Z: hz}, math3d.Vec3{X: hx, Y: -hy, Z: -hz},
			math3d.Vec3{X: hx, Y: hy, Z: -hz}, math3d.Vec3{X: hx, Y: hy, Z: hz}},
		// -X left
		{math3d.Vec3{X: -1}, math3d.Vec4{Z: 1, W: 1},
			math3d.Vec3{X: -hx, Y: -hy, Z: -hz}, math3d.Vec3{X: -hx, Y: -hy, Z: hz},
			math3d.Vec3{X: -hx, Y: hy, Z: hz}, math3d.Vec3{X: -hx, Y: hy, Z: -hz}},
		// +Y top
		{math3d.Vec3{Y: 1}, math3d.Vec4{X: 1, W: 1},
			math3d.Vec3{X: -hx, Y: hy, Z: hz}, math3d.Vec3{X: hx, Y: hy, Z: hz},
			math3d.Vec3{X: hx, Y: hy, Z: -hz}, math3d.Vec3{X: -hx, Y: hy, Z: -hz}},
		// -Y bottom
		{math3d.Vec3{Y: -1}, math3d.Vec4{X: 1, W: 1},
			math3d.Vec3{X: -hx, Y: -hy, Z: -hz}, math3d.Vec3{X: hx, Y: -hy, Z: -hz},
			math3d.Vec3{X: hx, Y: -hy, Z: hz}, math3d.Vec3{X: -hx, Y: -hy, Z: hz}},
	}
	positions := make([]math3d.Vec3, 0, len(faces)*4)
	normals := make([]math3d.Vec3, 0, len(faces)*4)
	uvs := make([]math3d.Vec2, 0, len(faces)*4)
	tangents := make([]math3d.Vec4, 0, len(faces)*4)
	indices := make([]uint32, 0, len(faces)*6)
	for _, f := range faces {
		base := uint32(len(positions))
		positions = append(positions, f.p0, f.p1, f.p2, f.p3)
		normals = append(normals, f.n, f.n, f.n, f.n)
		uvs = append(uvs, math3d.Vec2{X: 0, Y: 0}, math3d.Vec2{X: 1, Y: 0}, math3d.Vec2{X: 1, Y: 1}, math3d.Vec2{X: 0, Y: 1})
		tangents = append(tangents, f.t, f.t, f.t, f.t)
		indices = append(indices, base, base+1, base+2, base, base+2, base+3)
	}
	return render3d.Mesh{
		Positions: positions,
		Normals:   normals,
		UVs:       uvs,
		Tangents:  tangents,
		Indices:   indices,
	}
}

func avgImageRadiance(img *CameraImage) math3d.Vec3 {
	if len(img.Pix) == 0 {
		return math3d.Vec3{}
	}
	var sum math3d.Vec3
	for _, c := range img.Pix {
		sum = sum.Add(c)
	}
	return sum.Scale(1 / float32(len(img.Pix)))
}

func assertAllPixelsFiniteNonNegative(t *testing.T, img *CameraImage) {
	t.Helper()
	for i, c := range img.Pix {
		if !isFiniteVec3(c) || !(c.X >= 0) || !(c.Y >= 0) || !(c.Z >= 0) {
			t.Fatalf("pixel %d = %v, want finite non-negative radiance", i, c)
		}
	}
}

func assertImagesBitIdentical(t *testing.T, a, b *CameraImage) {
	t.Helper()
	if a.Width != b.Width || a.Height != b.Height || len(a.Pix) != len(b.Pix) {
		t.Fatalf("image size mismatch: %dx%d vs %dx%d", a.Width, a.Height, b.Width, b.Height)
	}
	for i := range a.Pix {
		ca, cb := a.Pix[i], b.Pix[i]
		if math.Float32bits(ca.X) != math.Float32bits(cb.X) ||
			math.Float32bits(ca.Y) != math.Float32bits(cb.Y) ||
			math.Float32bits(ca.Z) != math.Float32bits(cb.Z) {
			t.Fatalf("pixel %d differs: %v vs %v", i, ca, cb)
		}
	}
}

func TestRandomWalkSubsurfaceSemiInfiniteSlabReflectance(t *testing.T) {
	// Optically semi-infinite closed slab: top face at z = 0, bottom at z = -200, width 400 (MFP = 0.5 -> 400 MFPs deep).
	slab := closedBoxMesh(200, 200, 100)
	slabWorld := math3d.Translate(math3d.Vec3{Z: -100})
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	for _, albedo := range []float32{0.0, 0.2, 0.5, 0.8, 1.0} {
		t.Run("white_sky_"+formatFloat(albedo), func(t *testing.T) {
			mat := Material{
				BaseColor:  math3d.Vec3{X: albedo, Y: albedo, Z: albedo},
				Roughness:  1,
				IOR:        1, // Index-matched boundary so specular reflection is 0 at normal incidence.
				Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
			}
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
				Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 256, Bounces: 2, Seed: 7,
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
			})
			if err != nil {
				t.Fatal(err)
			}
			assertAllPixelsFiniteNonNegative(t, img)
			got := avgImageRadiance(img)
			if !(got.X <= 1.001) || !(got.Y <= 1.001) || !(got.Z <= 1.001) {
				t.Fatalf("albedo %v created energy: got %v > 1", albedo, got)
			}
			switch albedo {
			case 0:
				if !(got.Len() <= 1e-6) {
					t.Fatalf("albedo 0 gave %v, want 0", got)
				}
			case 1:
				if !(got.X >= 0.90) || !(got.Y >= 0.90) || !(got.Z >= 0.90) {
					t.Fatalf("albedo 1 gave %v, want in [0.90, 1.0]", got)
				}
			default:
				const tol = 0.025
				if !(math.Abs(float64(got.X-albedo)) <= tol) || !(math.Abs(float64(got.Y-albedo)) <= tol) || !(math.Abs(float64(got.Z-albedo)) <= tol) {
					t.Fatalf("albedo %v: measured reflectance %v, want within %v of %v", albedo, got, tol, albedo)
				}
			}
		})
	}

	t.Run("directional_light_and_direct_only", func(t *testing.T) {
		const albedo = float32(0.5)
		mat := Material{
			BaseColor:  math3d.Vec3{X: albedo, Y: albedo, Z: albedo},
			Roughness:  1,
			IOR:        1,
			Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
		}
		// Directional light of intensity pi from +Z gives irradiance pi on z = 0, so a Lambertian reflector of albedo A yields radiance A.
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: math.Pi}},
		}
		for _, directOnly := range []bool{false, true} {
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 256, Bounces: 2, DirectOnly: directOnly, Seed: 11,
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
			})
			if err != nil {
				t.Fatal(err)
			}
			assertAllPixelsFiniteNonNegative(t, img)
			got := avgImageRadiance(img)
			if !(math.Abs(float64(got.X-albedo)) <= 0.025) {
				t.Fatalf("directOnly=%t: measured directional reflectance %v, want ~%v", directOnly, got, albedo)
			}
		}
	})

	t.Run("colored_albedo_and_colored_mfp_spectral_mis", func(t *testing.T) {
		// 10:1 MFP ratio across channels on a semi-infinite slab must still converge to target BaseColor without variance blowup.
		want := math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.2}
		mat := Material{
			BaseColor:  want,
			Roughness:  1,
			IOR:        1,
			Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1.0, 0.3, 0.1}, Radius: 0.5},
		}
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 512, Bounces: 2, Seed: 19,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		got := avgImageRadiance(img)
		if !(math.Abs(float64(got.X-want.X)) <= 0.035) || !(math.Abs(float64(got.Y-want.Y)) <= 0.035) || !(math.Abs(float64(got.Z-want.Z)) <= 0.035) {
			t.Fatalf("colored MFP semi-infinite slab got %v, want ~%v", got, want)
		}
	})

	t.Run("dielectric_ior_energy_conservation", func(t *testing.T) {
		// White dielectric (IOR = 1.5) under unit white sky must never exceed 1.0 radiance.
		mat := Material{
			BaseColor:  math3d.Vec3One(),
			Roughness:  0.4,
			IOR:        1.5,
			Clearcoat:  0.5,
			Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
		}
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 256, Bounces: 2, Seed: 23,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		got := avgImageRadiance(img)
		if !(got.X <= 1.005) || !(got.Y <= 1.005) || !(got.Z <= 1.005) {
			t.Fatalf("white dielectric + clearcoat + SSS created energy: %v > 1", got)
		}
	})
}

func TestRandomWalkSubsurfaceBacklitThinVsThickAndColor(t *testing.T) {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	// Directional light strictly behind the slab shining toward +Z.
	backLight := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 4}

	renderThickness := func(thickness float32, mat Material) math3d.Vec3 {
		t.Helper()
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object:   "slab",
				Mesh:     closedBoxMesh(5, 5, thickness/2),
				World:    math3d.Mat4Identity(),
				Material: mat,
			}},
			Lights: []StaticLight{backLight},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 128, Bounces: 2, Seed: 5,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		return avgImageRadiance(img)
	}

	neutral := Material{
		BaseColor:  math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Roughness:  1,
		IOR:        1,
		Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
	}
	thin := renderThickness(0.2, neutral)
	thick := renderThickness(2.5, neutral)
	if !(thin.X > 0.25) {
		t.Fatalf("thin backlit slab transmitted too little: %v", thin)
	}
	if !(thin.X > 4*thick.X) {
		t.Fatalf("expected thin slab (%v) to transmit >4x thick slab (%v)", thin, thick)
	}

	// Colored MFP derived from Subsurface.Radius * Subsurface.Color produces warm red translucency.
	warm := Material{
		BaseColor:  math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Roughness:  1,
		IOR:        1,
		Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1.0, 0.2, 0.05}, Radius: 0.5},
	}
	warmRad := renderThickness(0.6, warm)
	if !(warmRad.X > 3*warmRad.Y && warmRad.Y > 3*warmRad.Z && warmRad.X > 0.15) {
		t.Fatalf("colored MFP backlit slab = %v, want strong red > green > blue translucency", warmRad)
	}

	// Explicit Material.SubsurfaceRadius overrides Subsurface.Radius * Subsurface.Color.
	greenMFP := Material{
		BaseColor:        math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Roughness:        1,
		IOR:              1,
		Subsurface:       render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0, 0}, Radius: 0.1},
		SubsurfaceRadius: math3d.Vec3{X: 0.03, Y: 0.6, Z: 0.03},
	}
	greenRad := renderThickness(0.5, greenMFP)
	if !(greenRad.Y > 3*greenRad.X && greenRad.Y > 3*greenRad.Z && greenRad.Y > 0.15) {
		t.Fatalf("explicit SubsurfaceRadius backlit slab = %v, want green-dominant translucency", greenRad)
	}

	// ThicknessTexture scales effective MFP: lower green channel reduces backlit transmission.
	lowThick := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	lowThick.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 32, B: 255, A: 255})
	highThick := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	highThick.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	matLow := neutral
	matLow.ThicknessTexture = lowThick
	matHigh := neutral
	matHigh.ThicknessTexture = highThick
	if rLow, rHigh := renderThickness(0.4, matLow), renderThickness(0.4, matHigh); !(rHigh.X > 2*rLow.X) {
		t.Fatalf("ThicknessTexture scaling: high=%v vs low=%v, want high > 2*low", rHigh, rLow)
	}
}

func TestRandomWalkSubsurfaceAnisotropy(t *testing.T) {
	// 1. Direct phase function mean cosine check: E[dir . sampled] == g.
	rng := newTexelRNG(42, 1, 2, 3)
	inDir := math3d.Vec3{X: 0.3, Y: -0.4, Z: 0.866}.Norm()
	for _, g := range []float32{-0.9, 0, 0.9} {
		const n = 40000
		var sumCos float64
		for range n {
			out := sampleHenyeyGreenstein(inDir, g, rng.float32(), rng.float32())
			if !isFiniteVec3(out) || !(math.Abs(float64(out.Len()-1)) <= 1e-3) {
				t.Fatalf("g=%v produced non-unit direction %v", g, out)
			}
			sumCos += float64(inDir.Dot(out))
		}
		meanCos := sumCos / n
		if !(math.Abs(meanCos-float64(g)) <= 0.015) {
			t.Fatalf("HG g=%v: mean cosine = %.4f, want within 0.015 of %v", g, meanCos, g)
		}
	}

	// 2. Semi-infinite slab reflectance stays close to target albedo across g = -0.9, 0, +0.9.
	slab := closedBoxMesh(200, 200, 100)
	slabWorld := math3d.Translate(math3d.Vec3{Z: -100})
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	const target = float32(0.5)
	for _, g := range []float32{-0.9, 0, 0.9} {
		mat := Material{
			BaseColor:            math3d.Vec3{X: target, Y: target, Z: target},
			Roughness:            1,
			IOR:                  1,
			Subsurface:           render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
			SubsurfaceAnisotropy: g,
		}
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 256, Bounces: 2, Seed: 31,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{MaxSteps: 512},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		got := avgImageRadiance(img)
		if !(got.X <= 1.001) || !(math.Abs(float64(got.X-target)) <= 0.045) {
			t.Fatalf("anisotropy g=%v semi-infinite reflectance = %v, want ~%v", g, got, target)
		}
	}

	// 3. Back-lit slab transmission orders strictly: forward (g=+0.9) > isotropic (g=0) > backward (g=-0.9).
	backLight := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 4}
	transmit := func(g float32) float32 {
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "slab",
				Mesh:   closedBoxMesh(5, 5, 0.4),
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:  math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7},
					Roughness:  1,
					IOR:        1,
					Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.3},
				},
			}},
			Lights: []StaticLight{backLight},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 128, Bounces: 2, Seed: 37,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{Anisotropy: g},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		return avgImageRadiance(img).X
	}
	tBack := transmit(-0.9)
	tIso := transmit(0)
	tFwd := transmit(0.9)
	if !(tFwd > tIso*1.3 && tIso > tBack*1.2) {
		t.Fatalf("anisotropic backlit transmission ordering failed: g=-0.9:%v, g=0:%v, g=+0.9:%v", tBack, tIso, tFwd)
	}
}

func TestRandomWalkSubsurfaceDeterminism(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 1.2, Z: 3.5}, 45, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	scene := &Scene{
		Meshes: []StaticMesh{
			{
				Object: "wax",
				Mesh:   closedBoxMesh(0.7, 0.7, 0.35),
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:            math3d.Vec3{X: 0.85, Y: 0.7, Z: 0.55},
					Roughness:            0.35,
					IOR:                  1.4,
					Subsurface:           render3d.SubsurfaceFeature{Amount: 0.9, Color: [3]float32{1.0, 0.4, 0.15}, Radius: 0.35},
					SubsurfaceAnisotropy: 0.3,
				},
			},
			{
				Object:   "floor",
				Mesh:     cameraQuad(6),
				World:    math3d.Translate(math3d.Vec3{Y: -0.75}).Mul(math3d.RotateX(-math.Pi / 2)),
				Material: Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Roughness: 0.9},
			},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: -0.5, Y: 0.6, Z: -1.8}, Color: math3d.Vec3One(), Intensity: 18},
			{Kind: LightArea, Position: math3d.Vec3{X: 2, Y: 2.5, Z: 2}, Direction: math3d.Vec3{X: -1, Y: -1, Z: -1}.Norm(), Right: math3d.Vec3{X: 1, Z: -1}.Norm(), Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 12},
		},
		Sky: Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.1, Y: 0.12, Z: 0.15}},
	}
	baseOpts := CameraRenderOptions{
		Width: 18, Height: 18, Samples: 16, Bounces: 3, Seed: 12345,
		RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
	}

	o1 := baseOpts
	o1.Workers = 1
	img1, err := renderSceneCamera(scene, cam, o1)
	if err != nil {
		t.Fatal(err)
	}
	img1Repeat, err := renderSceneCamera(scene, cam, o1)
	if err != nil {
		t.Fatal(err)
	}
	o4 := baseOpts
	o4.Workers = 4
	img4, err := renderSceneCamera(scene, cam, o4)
	if err != nil {
		t.Fatal(err)
	}
	assertAllPixelsFiniteNonNegative(t, img1)
	assertImagesBitIdentical(t, img1, img1Repeat)
	assertImagesBitIdentical(t, img1, img4)

	oDiff := baseOpts
	oDiff.Workers = 4
	oDiff.Seed = 99999
	imgDiff, err := renderSceneCamera(scene, cam, oDiff)
	if err != nil {
		t.Fatal(err)
	}
	diffCount := 0
	for i := range img1.Pix {
		if img1.Pix[i] != imgDiff.Pix[i] {
			diffCount++
		}
	}
	if diffCount == 0 {
		t.Fatal("different Seed produced identical pixels")
	}
}

func TestRandomWalkSubsurfaceDefaultOffParity(t *testing.T) {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	mat := Material{
		BaseColor:  math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.4},
		Roughness:  0.6,
		IOR:        1.5,
		Subsurface: render3d.SubsurfaceFeature{Amount: 0.8, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.5},
	}
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "slab", Mesh: closedBoxMesh(4, 4, 0.15), World: math3d.Mat4Identity(), Material: mat}},
		Lights: []StaticLight{
			{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 4},
		},
	}

	off1, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 6, Height: 6, Samples: 16, Bounces: 2, Seed: 1, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	off2, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 6, Height: 6, Samples: 16, Bounces: 2, Seed: 1, Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	assertImagesBitIdentical(t, off1, off2)
	// With random walk OFF, a flat closed box lit strictly from behind has zero curvature wrap and zero back transmission.
	if avg := avgImageRadiance(off1); !(avg.Len() <= 1e-6) {
		t.Fatalf("with RandomWalkSubsurface nil, flat back-lit solid slab = %v, want dark (default wrap parity)", avg)
	}

	on, err := renderSceneCamera(scene, cam, CameraRenderOptions{
		Width: 6, Height: 6, Samples: 32, Bounces: 2, Seed: 1, Workers: 4,
		RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if avg := avgImageRadiance(on); !(avg.X > 0.15) {
		t.Fatalf("with RandomWalkSubsurface enabled, back-lit thin slab = %v, want significant transmission", avg)
	}
}

func TestRandomWalkSubsurfaceEdgeCases(t *testing.T) {
	t.Run("options_validation", func(t *testing.T) {
		nan := float32(math.NaN())
		posInf := float32(math.Inf(1))
		negInf := float32(math.Inf(-1))
		bad := []RandomWalkSubsurfaceOptions{
			{MaxSteps: -1},
			{MaxSteps: MaxSubsurfaceSteps + 1},
			{Anisotropy: -1},
			{Anisotropy: 1},
			{Anisotropy: 1.5},
			{Anisotropy: -1.5},
			{Anisotropy: nan},
			{Anisotropy: posInf},
			{Anisotropy: negInf},
		}
		for i, o := range bad {
			if err := o.Validate(); err == nil {
				t.Errorf("case %d (%+v): Validate() = nil, want error", i, o)
			}
		}
		good := []RandomWalkSubsurfaceOptions{
			{},
			{MaxSteps: 1, Anisotropy: -0.99},
			{MaxSteps: MaxSubsurfaceSteps, Anisotropy: 0.99},
			{MaxSteps: 64, Anisotropy: 0.999},
		}
		for i, o := range good {
			if err := o.Validate(); err != nil {
				t.Errorf("valid case %d (%+v): Validate() = %v", i, o, err)
			}
		}
		// RenderCamera rejects invalid RandomWalkSubsurface options.
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		if _, err := renderSceneCamera(&Scene{}, cam, CameraRenderOptions{
			Width: 2, Height: 2, Samples: 1,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{Anisotropy: 1},
		}); err == nil {
			t.Fatal("renderSceneCamera accepted invalid RandomWalkSubsurfaceOptions")
		}
	})

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	t.Run("non_finite_negative_zero_material_inputs", func(t *testing.T) {
		mats := []Material{
			{BaseColor: math3d.Vec3{X: nan, Y: posInf, Z: negInf}, Subsurface: render3d.SubsurfaceFeature{Amount: nan, Color: [3]float32{nan, posInf, -1}, Radius: nan}, SubsurfaceAnisotropy: nan},
			{BaseColor: math3d.Vec3{X: -1, Y: 0.5, Z: 2.0}, Subsurface: render3d.SubsurfaceFeature{Amount: posInf, Color: [3]float32{-2, 1, posInf}, Radius: posInf}, SubsurfaceAnisotropy: posInf, SubsurfaceRadius: math3d.Vec3{X: nan, Y: -1, Z: posInf}},
			{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Subsurface: render3d.SubsurfaceFeature{Amount: -0.5, Color: [3]float32{1, 1, 1}, Radius: -0.5}, SubsurfaceAnisotropy: negInf},
			{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{0, 0, 0}, Radius: 0.5}},
			{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0}},
		}
		for i, m := range mats {
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "box", Mesh: closedBoxMesh(2, 2, 0.5), World: math3d.Mat4Identity(), Material: m}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 3}},
				Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 16, Bounces: 2, Seed: uint64(i + 1),
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
			})
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			assertAllPixelsFiniteNonNegative(t, img)
		}
	})

	t.Run("huge_radius_exits_straight_through", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "box",
				Mesh:   closedBoxMesh(5, 5, 0.5),
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:  math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
					Roughness:  1,
					IOR:        1,
					Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 1e6},
				},
			}},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: math.Pi}},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 64, Bounces: 2, Seed: 71,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		// With MFP = 1e6 >> thickness = 1, rays cross to the back face with transmittance ~1 and evaluate back light (intensity pi -> radiance ~1).
		if got := avgImageRadiance(img); !(got.X > 0.85 && got.X <= 1.05) {
			t.Fatalf("huge radius backlit box = %v, want ~1.0 straight-through exit", got)
		}
	})

	t.Run("tiny_radius_rapid_local_exit", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "slab",
				Mesh:   closedBoxMesh(20, 20, 10),
				World:  math3d.Translate(math3d.Vec3{Z: -10}),
				Material: Material{
					BaseColor:  math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.2},
					Roughness:  1,
					IOR:        1,
					Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 1e-7},
				},
			}},
			Sky: Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 64, Bounces: 2, Seed: 73,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		got := avgImageRadiance(img)
		if !(math.Abs(float64(got.X-0.6)) <= 0.02) || !(math.Abs(float64(got.Y-0.4)) <= 0.02) || !(math.Abs(float64(got.Z-0.2)) <= 0.02) {
			t.Fatalf("tiny radius (1e-7) reflectance = %v, want ~(0.6, 0.4, 0.2)", got)
		}
	})

	t.Run("open_sheet_and_double_sided", func(t *testing.T) {
		for _, doubleSided := range []bool{false, true} {
			scene := &Scene{
				Meshes: []StaticMesh{{
					Object: "sheet",
					Mesh:   cameraQuad(10),
					World:  math3d.Mat4Identity(),
					Material: Material{
						BaseColor:   math3d.Vec3{X: 0.7, Y: 0.5, Z: 0.3},
						Roughness:   0.8,
						DoubleSided: doubleSided,
						Subsurface:  render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.5, 0.2}, Radius: 0.5},
					},
				}},
				Lights: []StaticLight{
					{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 3},
					{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 3},
				},
				Sky: Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 32, Bounces: 2, Seed: 79,
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{MaxSteps: 64},
			})
			if err != nil {
				t.Fatalf("doubleSided=%t: %v", doubleSided, err)
			}
			assertAllPixelsFiniteNonNegative(t, img)
		}
	})

	t.Run("overlapping_nested_grazing_and_feature_interactions", func(t *testing.T) {
		// Grazing camera angle looking at a box with normal map, clearcoat, overlapping opaque core,
		// colored transmissive pane casting a shadow, and caustics enabled.
		normalImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		normalImg.SetNRGBA(0, 0, color.NRGBA{R: 160, G: 130, B: 230, A: 255})
		thickImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		thickImg.SetNRGBA(0, 0, color.NRGBA{R: 128, G: 128, B: 128, A: 255})

		grazingCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 4, Y: 0.25, Z: 0.25}, 45, 1, 0.1, 100)
		grazingCam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object: "sss_outer",
					Mesh:   closedBoxMesh(1, 1, 1),
					World:  math3d.Mat4Identity(),
					Material: Material{
						BaseColor:        math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5},
						Roughness:        0.4,
						Clearcoat:        0.5,
						NormalTexture:    normalImg,
						NormalScale:      0.5,
						ThicknessTexture: thickImg,
						Subsurface:       render3d.SubsurfaceFeature{Amount: 0.8, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.5},
					},
				},
				{
					Object:   "nested_core",
					Mesh:     closedBoxMesh(0.4, 0.4, 0.4),
					World:    math3d.Mat4Identity(),
					Material: Material{BaseColor: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Metallic: 1, Roughness: 0.3, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5}},
				},
				{
					Object:   "glass_filter",
					Mesh:     closedBoxMesh(2, 2, 0.05),
					World:    math3d.Translate(math3d.Vec3{Y: 2.2}),
					Material: Material{BaseColor: math3d.Vec3{X: 0.2, Y: 0.9, Z: 0.4}, Roughness: 0.05, Transmission: 1, IOR: 1.5},
				},
			},
			Lights: []StaticLight{
				{Kind: LightPoint, Position: math3d.Vec3{Y: 4}, Color: math3d.Vec3One(), Intensity: 30},
			},
			Sky: Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}},
		}
		img, err := renderSceneCamera(scene, grazingCam, CameraRenderOptions{
			Width: 8, Height: 8, Samples: 16, Bounces: 3, Seed: 83,
			TransmissiveShadows:  true,
			Caustics:             &CausticsOptions{Photons: 2000},
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
	})
}

func TestRandomWalkSubsurfaceGPUParity(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.8, Y: 0.6, Z: 3.2}, 45, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	scene := &Scene{
		Meshes: []StaticMesh{{
			Object: "wax",
			Mesh:   closedBoxMesh(0.7, 0.7, 0.25),
			World:  math3d.Mat4Identity(),
			Material: Material{
				BaseColor:  math3d.Vec3{X: 0.85, Y: 0.65, Z: 0.5},
				Roughness:  0.4,
				IOR:        1.45,
				Subsurface: render3d.SubsurfaceFeature{Amount: 0.9, Color: [3]float32{1, 0.3, 0.1}, Radius: 0.4},
			},
		}},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{Z: -2.0}, Color: math3d.Vec3One(), Intensity: 25},
			{Kind: LightPoint, Position: math3d.Vec3{X: 1.5, Y: 1.5, Z: 2.0}, Color: math3d.Vec3One(), Intensity: 15},
		},
	}

	baseOpts := CameraRenderOptions{
		Width: 16, Height: 16, Samples: 16, Bounces: 2, Seed: 17,
		RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
	}
	cpuImg, err := renderSceneCamera(scene, cam, baseOpts)
	if err != nil {
		t.Fatal(err)
	}
	assertAllPixelsFiniteNonNegative(t, cpuImg)

	for _, tc := range []struct {
		name    string
		shadows bool
		shading bool
	}{
		{"hardware", false, false},
		{"hardware_shadows", true, false},
		{"hardware_shading", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := baseOpts
			o.Hardware = hw
			o.HardwareShadows = tc.shadows
			o.HardwareShading = tc.shading
			gpuImg, err := renderSceneCamera(scene, cam, o)
			if err != nil {
				t.Fatal(err)
			}
			assertAllPixelsFiniteNonNegative(t, gpuImg)
			var total, delta float32
			for i, c := range cpuImg.Pix {
				total += c.Len()
				delta += c.Sub(gpuImg.Pix[i]).Len()
			}
			if !(total > 0 && delta < 0.005*total) {
				t.Fatalf("%s radiance difference %v over %v", tc.name, delta, total)
			}
		})
	}

	t.Run("explicit_subsurface_radius_and_thickness_texture", func(t *testing.T) {
		thickImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		thickImg.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 192, B: 255, A: 255})
		explicitScene := &Scene{
			Meshes: []StaticMesh{{
				Object: "wax_explicit",
				Mesh:   closedBoxMesh(0.7, 0.7, 0.25),
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:        math3d.Vec3{X: 0.85, Y: 0.65, Z: 0.5},
					Roughness:        0.4,
					IOR:              1.45,
					ThicknessTexture: thickImg,
					Subsurface:       render3d.SubsurfaceFeature{Amount: 0.9, Color: [3]float32{0, 0, 0}, Radius: 0},
					SubsurfaceRadius: math3d.Vec3{X: 0.5, Y: 0.15, Z: 0.05},
				},
			}},
			Lights: scene.Lights,
		}
		cpuExplicit, err := renderSceneCamera(explicitScene, cam, baseOpts)
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, cpuExplicit)
		o := baseOpts
		o.Hardware = hw
		o.HardwareShadows = true
		o.HardwareShading = true
		gpuExplicit, err := renderSceneCamera(explicitScene, cam, o)
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, gpuExplicit)
		var total, delta float32
		for i, c := range cpuExplicit.Pix {
			total += c.Len()
			delta += c.Sub(gpuExplicit.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.005*total) {
			t.Fatalf("explicit SubsurfaceRadius+ThicknessTexture GPU parity diff %v over %v", delta, total)
		}
	})
}

func mergeTestMeshes(a, b render3d.Mesh, offsetB math3d.Vec3) render3d.Mesh {
	out := render3d.Mesh{
		Positions: append([]math3d.Vec3(nil), a.Positions...),
		Normals:   append([]math3d.Vec3(nil), a.Normals...),
		UVs:       append([]math3d.Vec2(nil), a.UVs...),
		Tangents:  append([]math3d.Vec4(nil), a.Tangents...),
		Indices:   append([]uint32(nil), a.Indices...),
	}
	base := uint32(len(out.Positions))
	for _, p := range b.Positions {
		out.Positions = append(out.Positions, p.Add(offsetB))
	}
	out.Normals = append(out.Normals, b.Normals...)
	out.UVs = append(out.UVs, b.UVs...)
	if len(out.Tangents) > 0 && len(b.Tangents) == len(b.Positions) {
		out.Tangents = append(out.Tangents, b.Tangents...)
	} else {
		out.Tangents = nil
	}
	for _, idx := range b.Indices {
		out.Indices = append(out.Indices, base+idx)
	}
	return out
}

func TestRandomWalkSubsurfacePartialAmount(t *testing.T) {
	slab := closedBoxMesh(200, 200, 100)
	slabWorld := math3d.Translate(math3d.Vec3{Z: -100})
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	want := math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.2}
	mat := Material{
		BaseColor:  want,
		Roughness:  1,
		IOR:        1,
		Subsurface: render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 1, 1}, Radius: 0.5},
	}

	t.Run("white_sky", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 256, Bounces: 2, Seed: 101,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		got := avgImageRadiance(img)
		if !(math.Abs(float64(got.X-want.X)) <= 0.025) || !(math.Abs(float64(got.Y-want.Y)) <= 0.025) || !(math.Abs(float64(got.Z-want.Z)) <= 0.025) {
			t.Fatalf("partial Amount=0.5 white sky reflectance = %v, want ~%v", got, want)
		}
	})

	for _, directOnly := range []bool{false, true} {
		name := "directional_bounces"
		if directOnly {
			name = "directional_direct_only"
		}
		t.Run(name, func(t *testing.T) {
			scene := &Scene{
				Meshes: []StaticMesh{{Object: "slab", Mesh: slab, World: slabWorld, Material: mat}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: math.Pi}},
			}
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 256, Bounces: 2, DirectOnly: directOnly, Seed: 103,
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
			})
			if err != nil {
				t.Fatal(err)
			}
			assertAllPixelsFiniteNonNegative(t, img)
			got := avgImageRadiance(img)
			if !(math.Abs(float64(got.X-want.X)) <= 0.025) || !(math.Abs(float64(got.Y-want.Y)) <= 0.025) || !(math.Abs(float64(got.Z-want.Z)) <= 0.025) {
				t.Fatalf("partial Amount=0.5 directOnly=%t reflectance = %v, want ~%v", directOnly, got, want)
			}
		})
	}
}

func TestRandomWalkSubsurfaceZeroAndExtremeRatioMFP(t *testing.T) {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	thickSlab := closedBoxMesh(200, 200, 100)
	thickWorld := math3d.Translate(math3d.Vec3{Z: -100})
	thinSlab := closedBoxMesh(5, 5, 0.1)

	cases := []struct {
		name string
		ss   render3d.SubsurfaceFeature
		rad  math3d.Vec3
	}{
		{"explicit_zero_gb", render3d.SubsurfaceFeature{Amount: 1}, math3d.Vec3{X: 0.5, Y: 0, Z: 0}},
		{"color_zero_gb", render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0, 0}, Radius: 0.5}, math3d.Vec3{}},
		{"extreme_1e30_ratio", render3d.SubsurfaceFeature{Amount: 1}, math3d.Vec3{X: 0.5, Y: 1e-30, Z: 0}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Thick semi-infinite slab keeps target BaseColor in all channels.
			want := math3d.Vec3{X: 0.6, Y: 0.5, Z: 0.4}
			thickScene := &Scene{
				Meshes: []StaticMesh{{
					Object: "thick", Mesh: thickSlab, World: thickWorld,
					Material: Material{BaseColor: want, Roughness: 1, IOR: 1, Subsurface: tc.ss, SubsurfaceRadius: tc.rad},
				}},
				Sky: Sky{Enabled: true, SolidColor: math3d.Vec3One()},
			}
			thickImg, err := renderSceneCamera(thickScene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 256, Bounces: 2, Seed: 107,
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
			})
			if err != nil {
				t.Fatal(err)
			}
			assertAllPixelsFiniteNonNegative(t, thickImg)
			gotThick := avgImageRadiance(thickImg)
			if !(math.Abs(float64(gotThick.X-want.X)) <= 0.05) || !(math.Abs(float64(gotThick.Y-want.Y)) <= 0.05) || !(math.Abs(float64(gotThick.Z-want.Z)) <= 0.05) {
				t.Fatalf("thick slab = %v, want ~%v", gotThick, want)
			}

			// Back-lit thin slab transmits red strongly while zero/tiny G and B channels stay ~0.
			thinScene := &Scene{
				Meshes: []StaticMesh{{
					Object: "thin", Mesh: thinSlab, World: math3d.Mat4Identity(),
					Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1, IOR: 1, Subsurface: tc.ss, SubsurfaceRadius: tc.rad},
				}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 4}},
			}
			thinImg, err := renderSceneCamera(thinScene, cam, CameraRenderOptions{
				Width: 4, Height: 4, Samples: 128, Bounces: 2, Seed: 109,
				RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
			})
			if err != nil {
				t.Fatal(err)
			}
			assertAllPixelsFiniteNonNegative(t, thinImg)
			gotThin := avgImageRadiance(thinImg)
			if !(gotThin.X > 0.3 && gotThin.Y < 0.005 && gotThin.Z < 0.005) {
				t.Fatalf("backlit thin slab = %v, want R > 0.3 and G,B < 0.005", gotThin)
			}
		})
	}
}

func TestRandomWalkSubsurfaceSingleSidedCullingAndEmissive(t *testing.T) {
	t.Run("backface_remains_culled", func(t *testing.T) {
		skyColor := math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}
		// Single-sided quad at z = 0 with normal +Z; camera at z = -5 looking toward +Z sees its back face.
		backCam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: -5}, 1, 1, 0.1, 100)
		backCam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "open_sss",
				Mesh:   cameraQuad(10),
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:   math3d.Vec3{X: 0.9, Y: 0.1, Z: 0.1},
					Roughness:   0.8,
					DoubleSided: false,
					Subsurface:  render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
				},
			}},
			Sky: Sky{Enabled: true, SolidColor: skyColor},
		}
		img, err := renderSceneCamera(scene, backCam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 8, Bounces: 2, Seed: 113,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range img.Pix {
			if !(c.Sub(skyColor).Len() <= 1e-5) {
				t.Fatalf("pixel %d = %v, want background sky %v (single-sided SSS back face must stay culled)", i, c, skyColor)
			}
		}
	})

	t.Run("single_sided_emissive_sss_does_not_light_behind", func(t *testing.T) {
		// Receiver at z = -2 facing +Z; single-sided emissive SSS quad at z = 0 also facing +Z (back faces receiver).
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: -1}, 1, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3{Z: -2}, math3d.Vec3Up())
		scene := &Scene{
			Meshes: []StaticMesh{
				{
					Object:   "receiver",
					Mesh:     cameraQuad(10),
					World:    math3d.Translate(math3d.Vec3{Z: -2}),
					Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1},
				},
				{
					Object: "emissive_sss",
					Mesh:   cameraQuad(10),
					World:  math3d.Mat4Identity(),
					Material: Material{
						BaseColor:   math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
						Emissive:    math3d.Vec3{X: 20, Y: 5, Z: 2},
						Roughness:   1,
						DoubleSided: false,
						Subsurface:  render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5},
					},
				},
			},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 32, Bounces: 2, Seed: 127,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if avg := avgImageRadiance(img); !(avg.Len() <= 1e-5) {
			t.Fatalf("receiver behind single-sided emissive SSS quad = %v, want dark", avg)
		}
	})
}

func TestRandomWalkSubsurfaceWorldOffset(t *testing.T) {
	// 5 mm backlit slab translated to X = 200 with MFP = 15 mm (0.015).
	const offsetX = float32(200)
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: offsetX, Z: 5}, 0.5, 0.5, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: offsetX}, math3d.Vec3Up())
	scene := &Scene{
		Meshes: []StaticMesh{{
			Object: "thin_far",
			Mesh:   closedBoxMesh(2, 2, 0.0025),
			World:  math3d.Translate(math3d.Vec3{X: offsetX}),
			Material: Material{
				BaseColor:  math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
				Roughness:  1,
				IOR:        1,
				Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.015},
			},
		}},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 4}},
	}
	imgOn, err := renderSceneCamera(scene, cam, CameraRenderOptions{
		Width: 4, Height: 4, Samples: 128, Bounces: 2, Seed: 131,
		RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertAllPixelsFiniteNonNegative(t, imgOn)
	if got := avgImageRadiance(imgOn); !(got.X > 0.4) {
		t.Fatalf("5 mm backlit slab at X=200 (MFP=15 mm) transmitted %v, want > 0.4", got)
	}
}

func TestRandomWalkSubsurfaceMultiShellSameMesh(t *testing.T) {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	t.Run("open_shell_in_front_of_closed_shell_no_air_teleport", func(t *testing.T) {
		// One StaticMesh containing an open front quad at z = 0 (+Z normal) and a closed box behind at z in [-2, -1].
		// A point light sits in the air gap at z = -0.5 illuminating the closed box's +Z front face.
		// Entering the open quad at z = 0 must NOT accept hitting the front face of the rear box at z = -1 as a valid exit.
		merged := mergeTestMeshes(cameraQuad(5), closedBoxMesh(5, 5, 0.5), math3d.Vec3{Z: -1.5})
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "multi_shell",
				Mesh:   merged,
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:  math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
					Roughness:  1,
					IOR:        1,
					Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 5},
				},
			}},
			Lights: []StaticLight{
				{Kind: LightPoint, Position: math3d.Vec3{Z: -0.5}, Color: math3d.Vec3One(), Intensity: 50},
				{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 10},
			},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 4, Height: 4, Samples: 64, Bounces: 2, Seed: 137,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		if avg := avgImageRadiance(img); !(avg.Len() <= 1e-5) {
			t.Fatalf("open front shell teleported across air to rear shell in same mesh: got %v, want 0", avg)
		}
	})

	t.Run("overlapping_boxes_same_mesh", func(t *testing.T) {
		merged := mergeTestMeshes(closedBoxMesh(1, 1, 0.5), closedBoxMesh(1, 1, 0.5), math3d.Vec3{X: 0.3, Z: -0.25})
		scene := &Scene{
			Meshes: []StaticMesh{{
				Object: "overlap_same",
				Mesh:   merged,
				World:  math3d.Mat4Identity(),
				Material: Material{
					BaseColor:  math3d.Vec3{X: 0.7, Y: 0.5, Z: 0.3},
					Roughness:  0.6,
					IOR:        1.4,
					Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.5, 0.2}, Radius: 0.4},
				},
			}},
			Sky: Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 6, Height: 6, Samples: 32, Bounces: 2, Seed: 139,
			RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertAllPixelsFiniteNonNegative(t, img)
		if avg := avgImageRadiance(img); !(avg.X <= 1.005) || !(avg.Y <= 1.005) || !(avg.Z <= 1.005) {
			t.Fatalf("overlapping same-mesh boxes created energy: %v > 1", avg)
		}
	})
}

func formatFloat(v float32) string {
	switch v {
	case 0:
		return "0.0"
	case 0.2:
		return "0.2"
	case 0.5:
		return "0.5"
	case 0.8:
		return "0.8"
	case 1:
		return "1.0"
	default:
		return "x"
	}
}
