package lightbake

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"

	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

func TestCameraGPU(t *testing.T) {
	if _, err := gpu.CompileWGSL(traceWGSL); err != nil {
		t.Fatal(err)
	}
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	t.Log(hw.Device().Adapter().API)
	scene := cornerScene()
	o := CameraRenderOptions{Width: 83, Height: 53, Samples: 4, Bounces: 2}
	compare := func(t *testing.T, scene *Scene, o CameraRenderOptions) {
		t.Helper()
		cpu, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		o.Hardware = hw
		img, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		var total, delta float32
		for i, c := range cpu.Pix {
			total += c.Len()
			delta += c.Sub(img.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.005*total) {
			t.Fatalf("radiance difference %v over %v", delta, total)
		}
	}

	compare(t, scene, o)
	o.HardwareShadows = true
	compare(t, scene, o)
	o.HardwareShading = true
	compare(t, scene, o)
	t.Run("shadow modes", func(t *testing.T) {
		scene := cornerScene()
		opts := o
		scene.Meshes[3].Material.shadow = render3d.ShadowOnly
		scene.Meshes[4].Material.shadow = render3d.ShadowOff
		opts.Width, opts.Height = 37, 23
		compare(t, scene, opts)
	})
	t.Run("direct lighting", func(t *testing.T) {
		opts := o
		opts.DirectOnly = true
		opts.Bounces = 0
		compare(t, scene, opts)
	})

	t.Run("bounded visibility", func(t *testing.T) {
		receiver := StaticMesh{Object: "receiver", Mesh: cameraQuad(5), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}
		blocker := StaticMesh{Object: "blocker", Mesh: cameraQuad(5), Material: Material{DoubleSided: true, shadow: render3d.ShadowOnly}}
		light := StaticLight{Kind: LightPoint, Position: math3d.Vec3{Z: 2}, Color: math3d.Vec3One(), Intensity: 12}
		for _, tc := range []struct {
			name        string
			z           float32
			masked, lit bool
		}{
			{"between", 1, false, false}, {"beyond", 3, false, true}, {"cutout", 1, true, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := blocker
				b.World = math3d.Translate(math3d.Vec3{Z: tc.z})
				if tc.masked {
					b.Material.AlphaMode = render3d.AlphaMask
					b.Material.AlphaCutoff = 0.5
					b.Material.Alpha = 0.1
				}
				scene := &Scene{Meshes: []StaticMesh{receiver, b}, Lights: []StaticLight{light}}
				img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 5, Height: 3, Samples: 2, DirectOnly: true, Hardware: hw, HardwareShadows: true})
				if err != nil {
					t.Fatal(err)
				}
				for i, c := range img.Pix {
					if (c.Len() > 0.001) != tc.lit {
						t.Fatalf("pixel %d: %v, want lit=%t", i, c, tc.lit)
					}
				}
			})
		}
	})
}

func TestCameraGPUAdaptive(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	scene := cornerScene()
	o := CameraRenderOptions{Width: 19, Height: 11, Samples: 48, Bounces: 1, Hardware: hw, HardwareShadows: true, AdaptiveError: 0.02}
	a, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	if a.SamplePlan == nil || slices.Min(a.SamplePlan.Counts) != 24 || slices.Max(a.SamplePlan.Counts) != 48 {
		t.Fatal("expected both early stops and capped pixels")
	}
	o.SamplePlan = a.SamplePlan
	o.AdaptiveError = 0
	b, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Pix, b.Pix) {
		t.Fatal("GPU replay changed pixel averages")
	}
}

func TestCameraGPULighting(t *testing.T) {
	if _, err := gpu.CompileWGSL(lightingWGSL); err != nil {
		t.Fatal(err)
	}
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers || !hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
		t.Skip("adapter lacks storage buffers or half-float targets")
	}
	mat := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.4, Z: 0.1}, Metallic: 0.65, Roughness: 0.35, Clearcoat: 0.6, ClearcoatRoughness: 0.25}
	scene := &Scene{Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(5), Material: mat}}}
	for i := range 6 {
		scene.Lights = append(scene.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i) - 2.5, Y: 1, Z: 3}, Color: math3d.Vec3One(), Intensity: 3})
	}
	opts := CameraRenderOptions{Width: 37, Height: 23, Samples: 4, DirectOnly: true, Hardware: hw, HardwareShadows: true}
	run := func(o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	compare := func(a, b *CameraImage) {
		t.Helper()
		for i, c := range a.Pix {
			if d := c.Sub(b.Pix[i]).Len(); !(d <= 0.002*c.Len()+0.0001) {
				t.Fatalf("pixel %d: %v vs %v", i, c, b.Pix[i])
			}
		}
	}
	before := run(opts)
	opts.HardwareShading = true
	after := run(opts)
	if after.HardwareLightSamples != uint64(6*37*23*4) || before.HardwareReadbacks != 28 || after.HardwareReadbacks != 8 {
		t.Fatalf("samples %d, readbacks %d -> %d", after.HardwareLightSamples, before.HardwareReadbacks, after.HardwareReadbacks)
	}
	compare(before, after)
	cpu := opts
	cpu.Hardware = nil
	compare(run(cpu), after)
	t.Run("microsurface", func(t *testing.T) {
		old := scene
		defer func() { scene = old }()
		plane := old.Meshes[0]
		tangent := math3d.Vec4{X: 1, W: 1}
		plane.Mesh.Tangents = []math3d.Vec4{tangent, tangent, tangent, tangent}
		normal := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		normal.SetNRGBA(0, 0, color.NRGBA{R: 236, G: 132, B: 200, A: 255})
		plane.Material.NormalTexture = normal
		plane.Material.NormalScale = 1
		plane.Material.Roughness = 0.55
		plane.Material.ClearcoatRoughness = 0.5
		plane.Material.IOR = 1.35
		scene = &Scene{Meshes: []StaticMesh{plane}, Lights: slices.Clone(old.Lights)}
		img := run(opts)
		compare(run(cpu), img)
		if img.HardwareLightSamples != 6*37*23*4 || img.HardwareReadbacks != 8 {
			t.Errorf("samples %d, readbacks %d", img.HardwareLightSamples, img.HardwareReadbacks)
		}
		scene.Lights[0].Intensity = 1e10
		compare(run(cpu), run(opts))
		area := StaticLight{Kind: LightArea, Position: math3d.Vec3{X: 1, Z: 2}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 8}
		scene.Lights = []StaticLight{old.Lights[0], area, old.Lights[4], area}
		// Some lanes see the first light, others start their random walk only after the area sample.
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "shade", Mesh: cameraQuad(0.55), World: math3d.Translate(math3d.Vec3{X: -0.8, Y: 0.3, Z: 1}), Material: Material{DoubleSided: true, shadow: render3d.ShadowOnly}})
		compare(run(cpu), run(opts))
		indirect := opts
		indirect.DirectOnly = false
		indirect.Bounces = 1
		ref := indirect
		ref.Hardware = nil
		compare(run(ref), run(indirect))
	})
	scene.Lights[0].Intensity = 1e9
	compare(run(cpu), run(opts))
	scene.Lights[0].Intensity = 2
	for _, tc := range []struct {
		name  string
		apply func(*Material)
	}{
		{"transmission", func(m *Material) { m.Metallic = 0; m.Transmission = 0.7; m.IOR = 1.33 }},
		{"custom IOR", func(m *Material) { m.Metallic = 0; m.IOR = 2.1 }},
		{"brushed", func(m *Material) { m.Anisotropy.Strength = 0.85; m.Anisotropy.Rotation = 0.7 }},
		{"negative anisotropy", func(m *Material) { m.Anisotropy.Strength = -0.6; m.Anisotropy.Rotation = 1.2 }},
		{"sheen", func(m *Material) { m.Sheen.Color = [3]float32{0.6, 0.1, 0.8}; m.Sheen.Roughness = 0.45 }},
		{"layered", func(m *Material) {
			m.Sheen.Color = [3]float32{0.1, 0.2, 0.4}
			m.Sheen.Roughness = 0.7
			m.Anisotropy.Strength = 0.5
			m.Subsurface.Amount = 0.4
			m.Subsurface.Color = [3]float32{1, 0.6, 0.2}
			m.Subsurface.Radius = 1
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mat
			tc.apply(&m)
			scene.Meshes[0].Material = m
			img := run(opts)
			if img.HardwareLightSamples == 0 || img.HardwareReadbacks != 8 {
				t.Fatalf("expected GPU lighting, got %d samples in %d reads", img.HardwareLightSamples, img.HardwareReadbacks)
			}
			compare(run(cpu), img)
		})
	}
	t.Run("backlight", func(t *testing.T) {
		original := scene
		defer func() { scene = original }()
		for _, radius := range []float32{0, 1} {
			m := Material{BaseColor: math3d.Vec3One(), Roughness: 0.8, Subsurface: render3d.SubsurfaceFeature{Amount: 0.9, Color: [3]float32{1, 0.3, 0.2}, Radius: radius}}
			scene = &Scene{Meshes: []StaticMesh{{Object: "thin", Mesh: cameraQuad(4), Material: m}}, Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Z: -2}, Color: math3d.Vec3One(), Intensity: 8}}}
			if !(radius <= 0) {
				// Solid wrap only reaches around the terminator. A light directly behind the sheet must remain dark.
				dark := run(opts)
				compare(run(cpu), dark)
				if dark.Pix[0].Len() != 0 {
					t.Fatalf("solid backlight leaked: %v", dark.Pix[0])
				}
				// The flat sheet has no curvature to wrap by, so a light grazing it from behind leaves it dark too; bent normals curve it enough for a radius of 5 to wrap that light around.
				scene.Lights[0] = StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: 1, Z: 0.3}, Color: math3d.Vec3One(), Intensity: 2}
				dark = run(opts)
				compare(run(cpu), dark)
				if dark.Pix[0].Len() != 0 {
					t.Fatalf("flat solid sheet wrapped: %v", dark.Pix[0])
				}
				scene.Meshes[0].Mesh = bentQuad(4, 0.8)
				scene.Meshes[0].Material.Subsurface.Radius = 5
			}
			img := run(opts)
			if img.HardwareLightSamples == 0 || !(img.Pix[0].X > 0) {
				t.Fatalf("missing transmitted light with radius %v", radius)
			}
			compare(run(cpu), img)
			scene.Meshes = append(scene.Meshes, StaticMesh{Object: "blocker", Mesh: cameraQuad(4), World: math3d.Translate(math3d.Vec3{Z: -0.2}), Material: Material{DoubleSided: true, shadow: render3d.ShadowOnly}})
			dark := run(opts)
			compare(run(cpu), dark)
			if dark.Pix[0].Len() != 0 {
				t.Fatalf("leak with radius %v: %v", radius, dark.Pix[0])
			}
		}
	})
	scene.Meshes[0].Material = mat
	scene.Meshes[0].Material.AlphaMode = render3d.AlphaMask
	scene.Meshes[0].Material.AlphaCutoff = 0.5
	scene.Meshes[0].Material.Alpha = 0.9
	if img := run(opts); img.HardwareLightSamples == 0 {
		t.Fatal("visible mask disabled lighting")
	} else {
		compare(run(cpu), img)
	}
	tex := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		tex.SetNRGBA(i%3, i/3, color.NRGBA{A: uint8(i % 2 * 255)})
	}
	mask := Material{DoubleSided: true, shadow: render3d.ShadowOnly, AlphaMode: render3d.AlphaMask, Alpha: 0.9, AlphaCutoff: 0.5, BaseColorTexture: tex}
	mask.UVTransform.Scale = [2]float32{3, 4}
	mask.UVTransform.Offset = [2]float32{-1.3, -1.7}
	scene = &Scene{Meshes: []StaticMesh{{Object: "receiver", Mesh: cameraQuad(5), Material: mat}, {Object: "mask", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: mask}}, Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Z: 2}, Color: math3d.Vec3One(), Intensity: 12}}}
	for _, nearest := range []bool{false, true} {
		if nearest {
			scene.Meshes[1].Material.Samplers.BaseColor = &render3d.SamplerOptions{MagFilter: gpu.FilterNearest, AddressU: gpu.AddressMirrorRepeat, AddressV: gpu.AddressClampToEdge}
		}
		img := run(opts)
		compare(run(cpu), img)
		lit := 0
		for _, p := range img.Pix {
			if p.X > 0 {
				lit++
			}
		}
		if lit == 0 || lit == len(img.Pix) || img.HardwareLightSamples < 3000 {
			t.Fatalf("nearest %v: lit %d, hardware samples %d", nearest, lit, img.HardwareLightSamples)
		}
	}
	t.Run("projected shadows", func(t *testing.T) {
		caster := &scene.Meshes[1]
		original := *caster
		defer func() { *caster = original }()
		caster.Material.Triplanar = true
		caster.Mesh.UVs = nil
		caster.World = math3d.Translate(math3d.Vec3{Z: 1}).Mul(math3d.RotateZ(0.32)).Mul(math3d.Scale(math3d.Vec3{X: 1.3, Y: 1.1, Z: 0.8}))
		for _, smooth := range []bool{false, true} {
			if smooth {
				caster.Material.UVTransform.Offset = mask.UVTransform.Offset
				caster.Mesh.Normals = []math3d.Vec3{{X: 1}, {Y: 1}, {Z: 1}, {X: -0.5, Y: 0.7, Z: 0.5}}
				caster.Material.Samplers.BaseColor = nil
				caster.Material.VertexColors = true
				caster.Mesh.LinearColors = []math3d.Vec4{{W: 0.5}, {W: 1}, {W: 0.8}, {W: 1}}
			} else {
				// On a flat XY mesh the unused X and Y projections sit exactly on a nearest-texel boundary.
				caster.Material.UVTransform.Offset = [2]float32{}
				caster.Mesh.Normals = nil
			}
			img := run(opts)
			compare(run(cpu), img)
			lit := 0
			for _, p := range img.Pix {
				if p.X > 0 {
					lit++
				}
			}
			if lit == 0 || lit == len(img.Pix) || img.HardwareLightSamples < 3000 {
				t.Errorf("smooth %v: lit %d, hardware samples %d", smooth, lit, img.HardwareLightSamples)
			}
		}
	})
	scene.Meshes[1].Material = mask
	scene.Meshes[1].Material.BaseColorTexture = nil
	scene.Meshes[1].Material.VertexColors = true
	scene.Meshes[1].Mesh.LinearColors = []math3d.Vec4{{}, {W: 1}, {W: 1}, {}}
	gradient := run(opts)
	compare(run(cpu), gradient)
	if gradient.HardwareLightSamples < 3000 {
		t.Fatal("vertex alpha disabled lighting")
	}
	scene.Meshes[1].Material.VertexColors = false
	scene.Meshes[1].Material.Alpha = 0.5
	edge := run(opts)
	compare(run(cpu), edge)
	if edge.HardwareLightSamples != 0 || edge.Pix[0].X != 0 {
		t.Fatal("cutoff equality must block on the host")
	}
	scene.Meshes[1].Material.AlphaMode = render3d.AlphaBlend
	scene.Meshes[1].Material.Alpha = 0.5
	scene.Meshes[1].Material.BaseColorTexture = nil
	scene.Meshes[1].Mesh = cameraQuad(0.25)
	checkBlend := func(t *testing.T) {
		t.Helper()
		img := run(opts)
		compare(run(cpu), img)
		if img.HardwareLightSamples < 3300*uint64(len(scene.Lights)) {
			t.Errorf("only %d hardware samples for blended shadows", img.HardwareLightSamples)
		}
	}
	t.Run("partial blend", checkBlend)
	scene.Meshes[1].Mesh = cameraQuad(1)
	t.Run("full blend", checkBlend)
	second := scene.Meshes[1]
	second.Object = "layer"
	second.World = math3d.Translate(math3d.Vec3{Z: 0.6}).Mul(math3d.RotateZ(0.42))
	second.Material.Alpha = 0.73
	second.Material.BaseColorTexture = tex
	scene.Meshes = append(scene.Meshes, second)
	t.Run("layered blend", checkBlend)
	scene.Meshes[2].Material.Triplanar = true
	scene.Meshes[2].Material.VertexColors = true
	scene.Meshes[2].Mesh.LinearColors = []math3d.Vec4{{W: 0.2}, {W: 1}, {W: 0.7}, {W: 1}}
	t.Run("projected blend", checkBlend)
	// Axis-aligned directions exercise signed zero in the ray hash. Each light must use its own ray bits.
	scene.Lights = append(scene.Lights, StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 2})
	t.Run("mixed lights through blended layers", checkBlend)
	scene.Lights = scene.Lights[:1]
	// A deterministic mask exactly at the cutoff still retries just the affected shading points.
	scene.Meshes = scene.Meshes[:2]
	scene.Meshes[1].Mesh = cameraQuad(0.25)
	scene.Meshes[1].Material.AlphaMode = render3d.AlphaMask
	img := run(opts)
	compare(run(cpu), img)
	if img.HardwareLightSamples == 0 || img.HardwareLightSamples >= 37*23*4 {
		t.Fatalf("expected selective host retry, got %d", img.HardwareLightSamples)
	}
}

func TestCameraGPUTransmissiveShadowsAndCaustics(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	scene := cornerScene()
	base := CameraRenderOptions{
		Width:   32,
		Height:  24,
		Samples: 4,
		Bounces: 2,
		Seed:    7,
		Workers: 2,
	}
	for _, tc := range []struct {
		name  string
		apply func(*CameraRenderOptions)
	}{
		{
			name: "transmissive shadows",
			apply: func(o *CameraRenderOptions) {
				o.TransmissiveShadows = true
			},
		},
		{
			name: "caustics",
			apply: func(o *CameraRenderOptions) {
				o.Caustics = &CausticsOptions{Photons: 12_000}
			},
		},
		{
			name: "transmissive shadows and caustics",
			apply: func(o *CameraRenderOptions) {
				o.TransmissiveShadows = true
				o.Caustics = &CausticsOptions{Photons: 12_000}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cpuOpts := base
			tc.apply(&cpuOpts)
			cpuImg, err := renderSceneCamera(scene, cornerCamera(), cpuOpts)
			if err != nil {
				t.Fatal(err)
			}
			gpuOpts := cpuOpts
			gpuOpts.Hardware = hw
			gpuOpts.HardwareShadows = true
			gpuOpts.HardwareShading = true
			gpuImg, err := renderSceneCamera(scene, cornerCamera(), gpuOpts)
			if err != nil {
				t.Fatal(err)
			}
			var total, delta float32
			for i, c := range cpuImg.Pix {
				total += c.Len()
				delta += c.Sub(gpuImg.Pix[i]).Len()
			}
			if !(total > 0 && delta < 0.01*total) {
				t.Fatalf("GPU vs CPU radiance difference %v over %v (want < 1%%)", delta, total)
			}
		})
	}
}
