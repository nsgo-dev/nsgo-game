package lightbake

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestRenderCameraIgnoresCulling looks at a single-sided panel from behind: culled by default, and with IgnoreCulling the same as a double-sided one (#5119).
func TestRenderCameraIgnoresCulling(t *testing.T) {
	sky := math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: -5}, 2, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	scene := func(doubleSided bool) *Scene {
		return &Scene{
			Meshes: []StaticMesh{{Object: "panel", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.3, Z: 0.1}, Emissive: math3d.Vec3{Y: 0.25}, Roughness: 0.6, DoubleSided: doubleSided}}},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{X: 1, Y: 1, Z: -3}, Color: math3d.Vec3One(), Intensity: 40}},
			Sky:    Sky{Enabled: true, SolidColor: sky},
		}
	}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	for _, tc := range []struct {
		name string
		opts CameraRenderOptions
	}{
		{"CPU", CameraRenderOptions{}},
		{"RayQuery", CameraRenderOptions{GPUDevice: sr.Device(), GPUWaiter: sr}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.opts
			o.Width, o.Height, o.Samples, o.Bounces, o.Seed = 8, 8, 4, 2, 3
			for i, c := range renderPaths(t, scene(false), cam, o).Pix {
				if !(c.Sub(sky).Len() <= 1e-5) {
					t.Fatalf("by default pixel %d = %v, want the sky %v behind the culled panel", i, c, sky)
				}
			}
			want := renderPaths(t, scene(true), cam, o).Pix
			o.IgnoreCulling = true
			authored := scene(false)
			got := renderPaths(t, authored, cam, o).Pix
			if !slices.Equal(got, want) {
				t.Errorf("with IgnoreCulling pixels = %v, want those of a double-sided panel %v", got, want)
			}
			if c := got[len(got)/2]; !(c.X > c.Z && c.Y > 0.25) {
				t.Errorf("center pixel = %v, want the panel lit and emitting", c)
			}
			if authored.Meshes[0].Material.DoubleSided {
				t.Error("IgnoreCulling changed the caller's scene")
			}
		})
	}
}

// TestRenderCameraCullsForTheCameraOnly looks at a floor under single-sided panels whose backs face it: with CullCamera they shade it as double-sided ones do, and a camera behind them still sees past them.
func TestRenderCameraCullsForTheCameraOnly(t *testing.T) {
	sky := math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}
	up := math3d.RotateX(-math.Pi / 2)
	scene := func(doubleSided bool) *Scene {
		panel := Material{BaseColor: math3d.Vec3One(), Roughness: 1, DoubleSided: doubleSided}
		glazed := panel
		glazed.AlphaMode, glazed.Alpha = render3d.AlphaBlend, 0.5
		return &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(20), World: up, Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				{Object: "panel", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{X: 2, Y: 2}).Mul(up), Material: panel},
				{Object: "glazed", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{X: 2, Y: 2.5}).Mul(up), Material: glazed},
			},
			// The panels' shadow falls around the origin.
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Y: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 3}},
			Sky:    Sky{Enabled: true, SolidColor: sky},
		}
	}
	above, below := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 1}, 0.5, 1, 0.1, 100), scene3d.NewOrthographicCamera(math3d.Vec3{X: 2, Y: -5}, 0.5, 1, 0.1, 100)
	above.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	below.LookAt(math3d.Vec3{X: 2}, math3d.Vec3{Z: -1})
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	defer sr.Close()
	for _, tc := range []struct {
		name string
		opts CameraRenderOptions
	}{
		{"CPU", CameraRenderOptions{}},
		{"CPU/transparent_bounces", CameraRenderOptions{TransparentBounces: 4}},
		{"RayQuery", CameraRenderOptions{GPUDevice: sr.Device(), GPUWaiter: sr}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.opts
			o.Width, o.Height, o.Samples, o.Bounces, o.Seed = 4, 4, 16, 2, 3
			mean := func(s *Scene, cam *scene3d.Camera, o CameraRenderOptions) (c math3d.Vec3) {
				pix := renderPaths(t, s, cam, o).Pix
				for _, p := range pix {
					c = c.Add(p.Scale(1 / float32(len(pix))))
				}
				return c
			}
			lit, want := mean(scene(false), above, o), mean(scene(true), above, o)
			o.IgnoreCulling, o.CullCamera = true, true
			if got := mean(scene(false), above, o); !(got.Sub(want).Len() <= 1e-5) {
				t.Errorf("under the panels the floor = %v, want %v as under double-sided ones", got, want)
			}
			if !(want.X < 0.7*lit.X) {
				t.Errorf("under double-sided panels the floor = %v, want it well below the %v that culled ones leave", want, lit)
			}
			if got := mean(scene(false), below, o); !(got.Sub(sky).Len() <= 1e-5) {
				t.Errorf("from behind = %v, want the sky %v past every back face", got, sky)
			}
		})
	}
}

// TestBakesIgnoreCulling bakes a floor under a panel whose back faces it: culled by default, the panel shades the floor like a double-sided one with IgnoreCulling.
func TestBakesIgnoreCulling(t *testing.T) {
	scene := func(doubleSided bool) *Scene {
		return &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: makeQuadMesh(2, 2), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One().Scale(0.7), Roughness: 1}},
				{Object: "panel", Mesh: makeQuadMesh(4, 4), World: math3d.Translate(math3d.Vec3{Y: 1}), Material: Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.2, Z: 0.2}, Emissive: math3d.Vec3{Z: 0.5}, Roughness: 1, DoubleSided: doubleSided}},
			},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Y: 3}, Color: math3d.Vec3One(), Intensity: 50}},
		}
	}
	bounds, counts := math3d.AABB{Min: math3d.Vec3{X: -1, Y: 0.3, Z: -1}, Max: math3d.Vec3{X: 1, Y: 0.7, Z: 1}}, [3]int{2, 2, 2}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"CPU", Options{}},
		{"RayQuery", Options{GPUDevice: sr.Device(), GPUWaiter: sr}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.opts
			o.Resolution, o.TexelsPerUnit, o.Samples, o.Bounces, o.Seed, o.Denoise, o.ProbeSamples = 64, 2, 8, 2, 5, DenoiseNone, 32
			type baked struct {
				texels []math3d.Vec3
				probes []render3d.IrradianceSH
				red    float32
			}
			bake := func(s *Scene, o Options) baked {
				res, err := Bake(s, o)
				if err != nil {
					t.Fatal(err)
				}
				grid, err := BakeLightProbeGrid(res.BVH, s, bounds, counts, o)
				if err != nil {
					t.Fatal(err)
				}
				out := baked{probes: grid.Probes}
				for _, a := range res.Atlases {
					out.texels = append(out.texels, a.Irradiance...)
				}
				for _, p := range grid.Probes {
					out.red += p.Coeff[0][0]
				}
				return out
			}
			culled := bake(scene(false), o)
			want := bake(scene(true), o)
			o.IgnoreCulling = true
			got := bake(scene(false), o)
			if !slices.Equal(got.texels, want.texels) {
				t.Error("with IgnoreCulling the lightmap differs from that of a double-sided panel")
			}
			if !slices.Equal(got.probes, want.probes) {
				t.Error("with IgnoreCulling the light probes differ from those of a double-sided panel")
			}
			if !(culled.red > 0 && got.red < culled.red/2) {
				t.Errorf("probes under the panel gather %v red light, want less than half of the %v that a culled panel lets through", got.red, culled.red)
			}

			_, masks, err := BakeShadowmask(scene(false), []ShadowmaskLight{{ID: "lamp", Light: scene(false).Lights[0]}}, o)
			if err != nil {
				t.Fatal(err)
			}
			_, wantMasks, err := BakeShadowmask(scene(true), []ShadowmaskLight{{ID: "lamp", Light: scene(true).Lights[0]}}, o)
			if err != nil {
				t.Fatal(err)
			}
			if len(masks) == 0 || len(masks) != len(wantMasks) {
				t.Fatalf("got %d shadowmask atlases, want %d", len(masks), len(wantMasks))
			}
			for i := range masks {
				if !slices.Equal(masks[i].Mask, wantMasks[i].Mask) {
					t.Errorf("with IgnoreCulling shadowmask atlas %d differs from that of a double-sided panel", i)
				}
			}
		})
	}
}

// TestIgnoreCullingKeepsSolids checks that meshes that bound a solid still do: glass renders the same, subsurface scattering still walks inside, and probes inside a wall stay invalid.
func TestIgnoreCullingKeepsSolids(t *testing.T) {
	glass := Material{BaseColor: math3d.Vec3One(), Roughness: 0.05, Transmission: 1, IOR: 1.5, AttenuationDistance: 0.5, AttenuationColor: math3d.Vec3{X: 0.9, Y: 0.4, Z: 0.3}}
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "ball", Mesh: unitSphere(t), World: math3d.Mat4Identity(), Material: glass}},
		Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}},
	}
	o := CameraRenderOptions{Width: 16, Height: 8, Samples: 8, Bounces: 4, Seed: 9}
	want := renderPaths(t, scene, frontCamera(), o).Pix
	o.IgnoreCulling = true
	if got := renderPaths(t, scene, frontCamera(), o).Pix; !slices.Equal(got, want) {
		t.Error("IgnoreCulling changed how glass renders")
	}

	skin := Material{Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.5}}
	unculled := (&Scene{Meshes: []StaticMesh{{Material: skin}, {Material: glass}}}).ignoringCulling(false)
	if m := &unculled.Meshes[0].Material; !m.DoubleSided || !materialHasRandomWalkSubsurface(m) {
		t.Error("a subsurface material traced from both sides no longer bounds a solid")
	}
	if !unculled.Meshes[1].Material.DoubleSided {
		t.Error("bakes, which trace glass as an opaque surface, still cull it")
	}

	pillar := &Scene{Meshes: []StaticMesh{{Object: "pillar", Mesh: makeBoxMesh(1, 1, 1), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}}}
	positions := []math3d.Vec3{{}, {X: -4, Y: -4, Z: -4}, {X: 4, Y: -4, Z: -4}, {Y: 4, Z: -4}, {Z: 4}}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	for name, opts := range map[string]Options{"CPU": {}, "RayQuery": {GPUDevice: sr.Device(), GPUWaiter: sr}} {
		opts.ProbeSamples, opts.Bounces, opts.Seed, opts.IgnoreCulling = 16, 1, 7, true
		vol, err := BakeTetrahedralProbes(nil, pillar, positions, TetraProbeBakeOptions{Options: opts, DisableVirtualOffset: true})
		if err != nil {
			t.Fatal(err)
		}
		if p := vol.Probes[0]; !p.Invalid || !(math.Abs(float64(p.BackfaceFraction)-1) < 1e-6) {
			t.Errorf("%s: probe inside the pillar has invalid %v and back-face fraction %v, want true and 1", name, p.Invalid, p.BackfaceFraction)
		}
	}
}
