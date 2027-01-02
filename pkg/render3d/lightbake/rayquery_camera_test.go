package lightbake

import (
	"image/color"
	"math"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// cameraParityScene lights a ball of material m, tangents included, on a floor by a lamp, a sun, a point light, an area light and a gradient sky.
func cameraParityScene(t *testing.T, m Material) *Scene {
	t.Helper()
	ball, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	ball.Tangents = make([]math3d.Vec4, len(ball.Positions))
	ball.UV2s = make([]math3d.Vec2, len(ball.Positions))
	for i, n := range ball.Normals {
		tan := math3d.Vec3{Y: 1}.Cross(n)
		if tan.LenSq() < 1e-6 {
			tan = math3d.Vec3{X: 1}
		}
		tan = tan.Norm()
		ball.Tangents[i] = math3d.Vec4{X: tan.X, Y: tan.Y, Z: tan.Z, W: 1}
		ball.UV2s[i] = math3d.Vec2{X: ball.UVs[i].Y * 2, Y: ball.UVs[i].X * 3}
	}
	floor := cameraQuad(3)
	return &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: floor, World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.6}, Roughness: 0.8}},
			{Object: "wall", Mesh: floor, World: math3d.Translate(math3d.Vec3{Z: -1.5}), Material: Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.2, Z: 0.1}, Roughness: 0.6}},
			{Object: "ball", Mesh: ball, World: math3d.Translate(math3d.Vec3{Y: 0.75}).Mul(math3d.Scale(math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5})), Material: m},
			{Object: "lamp", Mesh: cameraQuad(0.4), World: math3d.Translate(math3d.Vec3{X: -1.2, Y: 1.8, Z: 0.4}).Mul(math3d.RotateY(0.9)), Material: Material{Emissive: math3d.Vec3{X: 4, Y: 3, Z: 2}, Roughness: 1, DoubleSided: true}},
		},
		Lights: []StaticLight{
			{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.4, Y: -1, Z: -0.5}.Norm(), Color: math3d.Vec3One(), Intensity: 1.2, Angle: 0.1},
			{Kind: LightPoint, Position: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}, Color: math3d.Vec3{X: 0.6, Y: 0.8, Z: 1}, Intensity: 3},
			{Kind: LightArea, Position: math3d.Vec3{X: 0.5, Y: 2.4, Z: 0.8}, Direction: math3d.Vec3{X: -0.2, Y: -1, Z: -0.3}, Right: math3d.Vec3{X: 1}, Width: 0.8, Height: 0.5, Color: math3d.Vec3One(), Intensity: 4},
		},
		Sky: Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{X: 0.3, Y: 0.5, Z: 0.9}, Horizon: math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6}, Ground: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
	}
}

func cameraParityCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.6, Y: 1.4, Z: 3}, math3d.DegToRad(45), 4.0/3.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{Y: 0.7}, math3d.Vec3Up())
	return cam
}

// parityDevices are the ray-query devices to compare with the CPU: the software renderer, and the machine's own where it has one. The software renderer runs its shaders on one processor and one at a time, so cases that run side by side each take devices of their own.
func parityDevices(t *testing.T) map[string]func(*CameraRenderOptions) {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(func() { sr.Close() })
	devices := map[string]func(*CameraRenderOptions){"software": func(o *CameraRenderOptions) { o.GPUDevice, o.GPUWaiter = sr.Device(), sr }}
	if hw, err := gpu.NewComputeRenderer(); err == nil {
		t.Cleanup(func() { hw.Close() })
		if hw.Device().SupportsRayQuery() && hw.Device().SupportsCompute() {
			devices["hardware"] = func(o *CameraRenderOptions) { o.Hardware, o.HardwareRayQuery = hw, true }
		}
	}
	return devices
}

// checkCameraParity renders scene on the CPU with two seeds and on every device, and fails when a device differs by more than noise explains or does not trace whole paths.
func checkCameraParity(t *testing.T, scene *Scene, edit func(*CameraRenderOptions)) {
	t.Helper()
	opts := CameraRenderOptions{Width: 20, Height: 15, Samples: 32, Bounces: 4, Seed: 11}
	// NSGO_CAMERA_PARITY_SAMPLES measures the paths' bias more closely than a test has time for.
	if n, _ := strconv.Atoi(os.Getenv("NSGO_CAMERA_PARITY_SAMPLES")); n > 0 {
		opts.Samples = n
	}
	if edit != nil {
		edit(&opts)
	}
	render := func(o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, cameraParityCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	cpu := render(opts)
	other := opts
	other.Seed = 911
	second := render(other)
	for name, use := range parityDevices(t) {
		o := opts
		o.Seed = 77
		use(&o)
		img := render(o)
		if img.FallbackReason != "" {
			t.Fatalf("%s: falls back: %s", name, img.FallbackReason)
		}
		var s softLightNoise
		for i, c := range cpu.Pix {
			b, d := second.Pix[i], img.Pix[i]
			// The few pixels along the lamp's edge would otherwise decide everything.
			add := func(c, b, d float32) { s.add(float64(min(c, 1)), float64(min(b, 1)), float64(min(d, 1))) }
			add(c.X, b.X, d.X)
			add(c.Y, b.Y, d.Y)
			add(c.Z, b.Z, d.Z)
		}
		s.check(t, name)
	}
}

// TestRayQueryCameraMaterials holds every lobe and map the camera shader knows to the CPU tracer.
func TestRayQueryCameraMaterials(t *testing.T) {
	rgba := uvTestMap()
	bumps := patternImage(16, func(x, y int) color.NRGBA {
		n := math3d.Vec3{X: float32(0.55 * math.Sin(float64(x)*math.Pi/4)), Y: float32(0.55 * math.Cos(float64(y)*math.Pi/4)), Z: 1}.Norm()
		c := func(v float32) uint8 { return uint8(127.5*v + 128) }
		return color.NRGBA{R: c(n.X), G: c(n.Y), B: c(n.Z), A: 255}
	})
	alpha := patternImage(8, func(x, y int) color.NRGBA { return color.NRGBA{R: 200, G: 160, B: 90, A: uint8(x * 36)} })
	white := math3d.Vec3One()
	gold := math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}
	blue := math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.8}
	for _, c := range []struct {
		name string
		m    Material
	}{
		{"plain", Material{BaseColor: gold, Roughness: 0.4, Metallic: 0.5}},
		{"coat", Material{BaseColor: blue, Roughness: 0.6, Clearcoat: 1, ClearcoatRoughness: 0.15}},
		{"ior", Material{BaseColor: blue, Roughness: 0.3, IOR: 2.2}},
		{"glass", Material{BaseColor: white, Roughness: 0.15, Transmission: 1, IOR: 1.5, AttenuationColor: math3d.Vec3{X: 0.3, Y: 0.8, Z: 0.9}, AttenuationDistance: 0.7}},
		{"part_glass_mapped", Material{BaseColor: white, Roughness: 0.4, Transmission: 0.8, TransmissionTexture: rgba, IOR: 1.4}},
		{"thin_glass", Material{BaseColor: gold, Roughness: 0.2, Transmission: 1, DoubleSided: true}},
		{"sheen", Material{BaseColor: blue, Roughness: 0.8, Sheen: render3d.SheenFeature{Color: [3]float32{0.8, 0.5, 0.4}, Roughness: 0.4}, SheenColorTexture: rgba}},
		{"anisotropy", Material{BaseColor: gold, Metallic: 1, Roughness: 0.3, Anisotropy: render3d.AnisotropyFeature{Strength: 0.7, Rotation: 0.5}}},
		{"subsurface", Material{BaseColor: gold, Roughness: 0.6, Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.5, 0.4}, Radius: 0.4}, SubsurfaceTexture: rgba, ThicknessTexture: rgba}},
		{"thin_subsurface", Material{BaseColor: gold, Roughness: 0.6, DoubleSided: true, Subsurface: render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.8, 0.4}}}},
		{"specular", Material{BaseColor: blue, Roughness: 0.3, Specular: MaterialSpecular{Enabled: true, Factor: 0.8, Color: math3d.Vec3{X: 3, Y: 1, Z: 0.5}}, SpecularTexture: rgba, SpecularColorTexture: rgba}},
		{"specular_glass", Material{BaseColor: white, Roughness: 0.2, Transmission: 1, Specular: MaterialSpecular{Enabled: true, Factor: 0.6, Color: gold}}},
		{"film", Material{BaseColor: blue, Roughness: 0.3, Metallic: 0.4, Iridescence: MaterialIridescence{Factor: 1, IOR: 1.6, ThicknessMinimum: 200, ThicknessMaximum: 500}, IridescenceThicknessTexture: rgba}},
		{"film_glass", Material{BaseColor: white, Roughness: 0.2, Transmission: 1, Iridescence: MaterialIridescence{Factor: 0.8, IOR: 1.4, ThicknessMaximum: 420}}},
		{"maps", Material{BaseColor: white, BaseColorTexture: rgba, Roughness: 0.9, Metallic: 0.8, MetallicRoughnessTexture: rgba, OcclusionTexture: rgba, OcclusionStrength: 0.7, Emissive: math3d.Vec3{X: 0.5, Y: 0.3}, EmissiveTexture: rgba}},
		{"maps_at_their_own_uvs", Material{BaseColor: white, BaseColorTexture: rgba, Roughness: 0.9, Metallic: 0.8, MetallicRoughnessTexture: rgba, Emissive: math3d.Vec3{X: 0.5, Y: 0.3}, EmissiveTexture: rgba,
			SlotUVs: render3d.MaterialSlotUVs{BaseColor: render3d.TextureUV{UVSet: 1}, Emissive: render3d.TextureUV{Transform: render3d.UVTransform{Scale: [2]float32{3, 2}, Rotation: 0.4}}}}},
		{"normal_map", Material{BaseColor: gold, Roughness: 0.35, NormalTexture: bumps, NormalScale: 1, UVTransform: render3d.UVTransform{Scale: [2]float32{4, -3}}}},
		{"normal_mapped_metal", Material{BaseColor: gold, Metallic: 1, Roughness: 0.2, NormalTexture: bumps, NormalScale: 2}},
		{"normal_mapped_glass", Material{BaseColor: white, Transmission: 1, Roughness: 0.2, NormalTexture: bumps, NormalScale: 1}},
		{"normal_mapped_coat", Material{BaseColor: blue, Roughness: 0.5, Clearcoat: 0.8, ClearcoatRoughness: 0.1, NormalTexture: bumps, NormalScale: 1}},
		{"normal_mapped_sheen", Material{BaseColor: blue, Roughness: 0.7, Sheen: render3d.SheenFeature{Color: [3]float32{0.6, 0.6, 0.6}, Roughness: 0.5}, NormalTexture: bumps, NormalScale: 1}},
		{"triplanar", Material{BaseColor: white, BaseColorTexture: rgba, Roughness: 0.5, Triplanar: true, NormalTexture: bumps, NormalScale: 1, UVTransform: render3d.UVTransform{Scale: [2]float32{2, 2}}}},
		{"blended", Material{BaseColor: white, BaseColorTexture: alpha, Alpha: 0.8, AlphaMode: render3d.AlphaBlend, Roughness: 0.5, DoubleSided: true}},
		{"cut_out", Material{BaseColor: white, BaseColorTexture: alpha, Alpha: 1, AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.4, Roughness: 0.5, DoubleSided: true, SlotUVs: render3d.MaterialSlotUVs{BaseColor: render3d.TextureUV{Transform: render3d.UVTransform{Scale: [2]float32{4, 4}}}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkCameraParity(t, cameraParityScene(t, c.m), nil)
		})
	}
}

// TestRayQueryCameraLights holds the lights of finite size and the narrowed ones, seen by reflection too, to the CPU tracer.
func TestRayQueryCameraLights(t *testing.T) {
	for _, c := range softLightCases() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.8, Z: 0.7}, Metallic: 0.7, Roughness: 0.3})
			c.light.Position = c.light.Position.Add(math3d.Vec3{X: -1.2, Z: 0.5})
			scene.Lights = []StaticLight{c.light}
			checkCameraParity(t, scene, nil)
		})
	}
}

// TestRayQueryCameraOptions holds the ways a camera takes its samples, and the scene a shadow ray sees, to the CPU tracer.
func TestRayQueryCameraOptions(t *testing.T) {
	softSun := func(s *Scene) { s.Sky = softSunSky() }
	m := Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.8, Z: 0.7}, Roughness: 0.4}
	for _, c := range []struct {
		name  string
		edit  func(*CameraRenderOptions)
		scene func(*Scene)
	}{
		{"depth_of_field", func(o *CameraRenderOptions) {
			o.DepthOfField = &render3d.DepthOfFieldConfig{FocusDistance: 1.8, FocusRange: 1, MaxBlurRadius: 2, Near: 0.1, Far: 50}
		}, nil},
		{"bladed_aperture", func(o *CameraRenderOptions) {
			o.DepthOfField = &render3d.DepthOfFieldConfig{FocusDistance: 1.8, FocusRange: 1, MaxBlurRadius: 2, Near: 0.1, Far: 50}
			o.Aperture = CameraAperture{Blades: 5, BladeRotation: 0.3, Ratio: 1.5}
		}, nil},
		{"direct_only", func(o *CameraRenderOptions) { o.DirectOnly = true }, nil},
		{"sobol", func(o *CameraRenderOptions) { o.Sampler = CameraSamplerSobol }, nil},
		{"environment_gradient", func(o *CameraRenderOptions) { o.EnvironmentSampling = true }, nil},
		{"environment", func(o *CameraRenderOptions) { o.EnvironmentSampling = true }, softSun},
		{"environment_direct_only", func(o *CameraRenderOptions) { o.EnvironmentSampling, o.DirectOnly = true, true }, softSun},
		{"environment_past_shadow_flags", func(o *CameraRenderOptions) { o.EnvironmentSampling = true }, func(s *Scene) {
			softSun(s)
			s.Meshes[2].Material.shadow = render3d.ShadowOff
			s.Meshes[1].rays.Hidden = scenemodel.RayCamera
		}},
		{"environment_hidden_from_glossy_rays", func(o *CameraRenderOptions) { o.EnvironmentSampling = true }, func(s *Scene) {
			softSun(s)
			s.Meshes[1].rays.Hidden, s.Meshes[2].rays.Hidden = scenemodel.RayGlossy, scenemodel.RayDiffuse
		}},
		{"environment_portal", func(o *CameraRenderOptions) { o.EnvironmentSampling = true }, func(s *Scene) {
			softSun(s)
			s.Lights = append(s.Lights, StaticLight{Kind: LightArea, Portal: true, Position: math3d.Vec3{X: 0.4, Y: 1.2, Z: 2.2}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 2, Height: 1.6})
		}},
		{"environment_portal_of_an_even_sky", func(o *CameraRenderOptions) { o.EnvironmentSampling = true }, func(s *Scene) {
			s.Sky = Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.6, Y: 0.7, Z: 0.8}}
			s.Lights = append(s.Lights, StaticLight{Kind: LightArea, Portal: true, Shape: render3d.AreaShapeDisk, Position: math3d.Vec3{Y: 2.6}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 2, Height: 1.6})
		}},
		{"clamps", func(o *CameraRenderOptions) { o.ClampDirect, o.ClampIndirect = 0.5, 0.2 }, nil},
		{"clamp_of_the_sky", func(o *CameraRenderOptions) { o.ClampDirect, o.EnvironmentSampling = 0.4, true }, softSun},
		{"filter_glossy", func(o *CameraRenderOptions) { o.FilterGlossy = 2 }, func(s *Scene) {
			s.Meshes[1].Material.Metallic, s.Meshes[1].Material.Roughness = 1, 0.1
			s.Meshes[2].Material.Transmission, s.Meshes[2].Material.Clearcoat, s.Meshes[2].Material.Roughness = 0.6, 0.5, 0.05
		}},
		{"together", func(o *CameraRenderOptions) {
			o.Sampler, o.EnvironmentSampling, o.FilterGlossy, o.ClampIndirect, o.AdaptiveError = CameraSamplerSobol, true, 1, 3, 0.05
		}, softSun},
		{"adaptive", func(o *CameraRenderOptions) { o.AdaptiveError = 0.05 }, nil},
		{"back_faces", func(o *CameraRenderOptions) { o.IgnoreCulling = true }, func(s *Scene) {
			s.Meshes[1].World = s.Meshes[1].World.Mul(math3d.RotateY(math.Pi))
		}},
		{"back_faces_culled_for_the_camera", func(o *CameraRenderOptions) { o.IgnoreCulling, o.CullCamera = true, true }, func(s *Scene) {
			s.Meshes[1].World = s.Meshes[1].World.Mul(math3d.RotateY(math.Pi))
		}},
		{"casts_no_shadow", nil, func(s *Scene) { s.Meshes[2].Material.shadow = render3d.ShadowOff }},
		{"casts_only_a_shadow", nil, func(s *Scene) { s.Meshes[2].Material.shadow = render3d.ShadowOnly }},
		{"hidden_from_the_camera", nil, func(s *Scene) { s.Meshes[2].rays.Hidden = scenemodel.RayCamera }},
		{"hidden_from_reflections_and_shadows", nil, func(s *Scene) { s.Meshes[2].rays.Hidden = scenemodel.RayGlossy | scenemodel.RayShadow }},
		{"hidden_from_diffuse_rays", func(o *CameraRenderOptions) { o.DirectOnly = true }, func(s *Scene) { s.Meshes[2].rays.Hidden = scenemodel.RayDiffuse }},
		{"seen_through_glass_only", nil, func(s *Scene) {
			s.Meshes[1].rays.Hidden = scenemodel.RayCamera | scenemodel.RayDiffuse | scenemodel.RayGlossy
			s.Meshes[2].Material.Transmission, s.Meshes[2].Material.Roughness = 1, 0.1
		}},
		{"lamp_casts_no_shadow", nil, func(s *Scene) {
			s.Meshes[3].rays.Hidden = scenemodel.RayShadow
			s.Lights[1].Radius = 0.3
		}},
		{"many_lights", nil, func(s *Scene) {
			for i := range 12 {
				a := float64(i) * math.Pi / 6
				s.Lights = append(s.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(2 * math.Cos(a)), Y: 1.2, Z: float32(2 * math.Sin(a))}, Color: math3d.Vec3One(), Intensity: 0.4, Radius: float32(i%3) * 0.05})
			}
		}},
		{"many_lights_and_a_sky_glossy_rays_see_past_a_box", func(o *CameraRenderOptions) {
			o.Sampler, o.EnvironmentSampling, o.ClampDirect = CameraSamplerSobol, true, 4
		}, func(s *Scene) {
			softSun(s)
			s.Meshes[1].rays.Hidden = scenemodel.RayGlossy
			for i := range 6 {
				s.Lights = append(s.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i)*0.7 - 2, Y: 1.4, Z: 1.5}, Color: math3d.Vec3One(), Intensity: 0.5})
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			scene := cameraParityScene(t, m)
			if c.scene != nil {
				c.scene(scene)
			}
			checkCameraParity(t, scene, c.edit)
		})
	}
}

// TestRayQueryCameraNoise holds the noise of a sunlit scene on a device to the CPU's with the same settings, and checks that the Sobol sampler and light sampling of the sky lower it there as they do on the CPU.
func TestRayQueryCameraNoise(t *testing.T) {
	scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.8, Z: 0.7}, Roughness: 0.3})
	scene.Sky, scene.Lights = softSunSky(), scene.Lights[2:]
	noise := func(use func(*CameraRenderOptions), sampler CameraSampler, sky bool) float64 {
		t.Helper()
		var pair [2]*CameraImage
		for i := range pair {
			o := CameraRenderOptions{Width: 20, Height: 15, Samples: 32, Bounces: 3, Seed: uint64(5 + 100*i), Sampler: sampler, EnvironmentSampling: sky}
			if use != nil {
				use(&o)
			}
			img, err := renderSceneCamera(scene, cameraParityCamera(), o)
			if err != nil {
				t.Fatal(err)
			}
			pair[i] = img
		}
		var sum float64
		for i, a := range pair[0].Pix {
			d := float64(min(a.Y, 1) - min(pair[1].Pix[i].Y, 1))
			sum += d * d
		}
		return math.Sqrt(sum / float64(2*len(pair[0].Pix)))
	}
	cpu := noise(nil, CameraSamplerSobol, true)
	for name, use := range parityDevices(t) {
		plain, sobol, both := noise(use, CameraSamplerIndependent, false), noise(use, CameraSamplerSobol, false), noise(use, CameraSamplerSobol, true)
		t.Logf("%s: noise %.5f, %.5f with the Sobol sampler, %.5f with the sky as a light too, %.5f on the CPU", name, plain, sobol, both, cpu)
		if !(sobol <= 0.95*plain) || !(both <= 0.85*sobol) {
			t.Errorf("%s: the settings lower the noise too little", name)
		}
		if !(both <= 1.15*cpu) {
			t.Errorf("%s: noise %.5f, on the CPU %.5f", name, both, cpu)
		}
	}
}

// TestRayQueryCameraSamplePlan checks that a device takes the samples a plan asks for and reports the ones adaptive sampling took.
func TestRayQueryCameraSamplePlan(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3One(), Roughness: 0.5})
	opts := CameraRenderOptions{Width: 16, Height: 12, Samples: 64, Bounces: 2, AdaptiveError: 0.1, GPUDevice: sr.Device(), GPUWaiter: sr}
	adaptive, err := renderSceneCamera(scene, cameraParityCamera(), opts)
	if err != nil {
		t.Fatal(err)
	}
	least, most := uint32(math.MaxUint32), uint32(0)
	for _, n := range adaptive.SamplePlan.Counts {
		least, most = min(least, n), max(most, n)
		if n < 24 || n > 64 || (n%8 != 0) {
			t.Fatalf("%d samples in a pixel, want a multiple of 8 within 24..64", n)
		}
	}
	if least == most {
		t.Fatalf("every pixel took %d samples", least)
	}
	opts.AdaptiveError, opts.SamplePlan = 0, adaptive.SamplePlan
	replay, err := renderSceneCamera(scene, cameraParityCamera(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if d := meanDifference(adaptive, replay); !(d <= 1e-6) {
		t.Errorf("a replayed plan differs by %v from the render that made it", d)
	}
}

// TestCameraHardwareWholePaths checks that a scene the camera shader cannot trace renders on the CPU, bit for bit, with the reason, and that one it can says nothing.
func TestCameraHardwareWholePaths(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	glass := Material{BaseColor: math3d.Vec3One(), Roughness: 0.1, Transmission: 1}
	opts := CameraRenderOptions{Width: 12, Height: 9, Samples: 4, Bounces: 3}
	with := opts
	with.GPUDevice, with.GPUWaiter, with.HardwareWholePaths = sr.Device(), sr, true
	render := func(m Material, o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(cameraParityScene(t, m), cameraParityCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	if img := render(glass, with); img.FallbackReason != "" || img.HardwareReadbacks == 0 {
		t.Errorf("glass: fallback %q after %d readbacks, want the device", img.FallbackReason, img.HardwareReadbacks)
	}
	glass.Dispersion = 0.5
	want := "material 2: dispersion"
	img := render(glass, with)
	if img.FallbackReason != want || img.HardwareReadbacks != 0 {
		t.Errorf("dispersive glass: fallback %q after %d readbacks, want %q on the CPU", img.FallbackReason, img.HardwareReadbacks, want)
	}
	assertImagesBitIdentical(t, render(glass, opts), img)
	with.HardwareWholePaths = false
	if img := render(glass, with); img.FallbackReason != want || img.HardwareReadbacks == 0 {
		t.Errorf("dispersive glass without HardwareWholePaths: fallback %q after %d readbacks, want %q and rays on the device", img.FallbackReason, img.HardwareReadbacks, want)
	}
	if img := render(glass, opts); img.FallbackReason != "" {
		t.Errorf("a render without a device gives the reason %q", img.FallbackReason)
	}
	with.HardwareWholePaths = true
	sky := &Scene{Sky: cameraParityScene(t, glass).Sky}
	empty, err := renderSceneCamera(sky, cameraParityCamera(), with)
	if err != nil {
		t.Fatal(err)
	}
	if empty.FallbackReason != "" {
		t.Errorf("a scene with nothing but its sky gives the reason %q", empty.FallbackReason)
	}
	plain, err := renderSceneCamera(sky, cameraParityCamera(), opts)
	if err != nil {
		t.Fatal(err)
	}
	assertImagesBitIdentical(t, plain, empty)
}

// TestNextCameraDispatch checks that dispatches grow and shrink with the time they take, and that a GPU busy with other programs, on which every dispatch is slow, does not shrink them until the render never ends.
func TestNextCameraDispatch(t *testing.T) {
	const n = 1 << 22
	for _, tc := range []struct {
		took time.Duration
		want int
	}{
		{rqCamDispatchTarget, n},
		{rqCamDispatchTarget / 2, 2 * n},
		{rqCamDispatchTarget * 2, n / 2},
		{0, 4 * n},
		{time.Hour, n / 4},
	} {
		if got := nextCameraDispatch(n, tc.took); got != tc.want {
			t.Errorf("after %d samples in %v: %d samples, want %d", n, tc.took, got, tc.want)
		}
	}
	budget := n
	for range 100 {
		budget = nextCameraDispatch(budget, time.Second)
	}
	if budget != rqCamFirstDispatch {
		t.Errorf("after 100 slow dispatches: %d samples, want %d", budget, rqCamFirstDispatch)
	}
}
