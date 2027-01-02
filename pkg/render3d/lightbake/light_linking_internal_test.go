package lightbake

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// linkLights returns one light of every kind the tracer samples in its own way, each centered over the origin about height 2 and lighting the floor around it.
func linkLights() map[string]StaticLight {
	down, white := math3d.Vec3{Z: -1}, math3d.Vec3One()
	area := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: 2}, Direction: down, Right: math3d.Vec3{X: 1}, Width: 2, Height: 1.5, Color: white, Intensity: 4, Range: 9}
	disk, narrow := area, area
	disk.Shape, narrow.Spread = render3d.AreaShapeDisk, 1.2
	return map[string]StaticLight{
		"sun":      {Kind: LightDirectional, Direction: down, Color: white, Intensity: 1},
		"soft sun": {Kind: LightDirectional, Direction: down, Angle: 0.2, Color: white, Intensity: 1},
		"point":    pointAt(math3d.Vec3{Z: 2}, 0),
		"sphere":   pointAt(math3d.Vec3{Z: 2}, 0.5),
		"spot":     {Kind: LightSpot, Position: math3d.Vec3{Z: 2}, Direction: down, OuterConeAngle: 1, Color: white, Intensity: 4},
		"area":     area,
		"disk":     disk,
		"narrow":   narrow,
	}
}

// sheet returns a black square of half-size h at height z on layer, which blocks light and reflects none.
func sheet(h, z float32, layer uint32) StaticMesh {
	return StaticMesh{Object: "sheet", Mesh: cameraQuad(h), World: math3d.Translate(math3d.Vec3{Z: z}), Material: Material{Roughness: 1, IOR: 1, DoubleSided: true}, Layer: layer}
}

func glossy() Material {
	return Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.4}
}

// TestLightMaskLightsOnlyItsLayers is issue #4614's first acceptance item in the tracer: of two tiles side by side, a light masked to the second one's layer leaves the first black, by light sampling and by sampled rays that reach the light, and lights the second bit for bit as it does without a mask.
func TestLightMaskLightsOnlyItsLayers(t *testing.T) {
	const w, h = 16, 8
	for name, light := range linkLights() {
		for matName, mat := range map[string]Material{"matte": matteWhite, "glossy": glossy()} {
			for _, direct := range []bool{false, true} {
				tile := func(x float32, layer uint32) StaticMesh {
					return StaticMesh{Object: "tile", Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{X: x}), Material: mat, Layer: layer}
				}
				render := func(mask uint32) *CameraImage {
					l := light
					l.LightMask = mask
					// The first tile leaves its layer at 0, which means the default layer, 1.
					return renderShape(t, &Scene{Meshes: []StaticMesh{tile(-0.5, 0), tile(0.5, 6)}, Lights: []StaticLight{l}}, stripCamera(0, 1, 2, 1), CameraRenderOptions{Width: w, Height: h, Samples: 32, Bounces: 1, DirectOnly: direct})
				}
				all, second := render(0), render(4)
				for i, c := range second.Pix {
					if i%w < w/2 && (c != math3d.Vec3{} || all.Pix[i] == math3d.Vec3{}) {
						t.Fatalf("%s on %s, DirectOnly %v: pixel %d of the masked tile is %v, and %v without a mask", name, matName, direct, i, c, all.Pix[i])
					}
					if i%w >= w/2 && c != all.Pix[i] {
						t.Fatalf("%s on %s, DirectOnly %v: pixel %d of the lit tile is %v, want %v as without a mask", name, matName, direct, i, c, all.Pix[i])
					}
				}
			}
		}
	}
}

// TestLightMaskOnRandomWalkSubsurface checks that the light mask also holds where a random walk leaves the solid.
func TestLightMaskOnRandomWalkSubsurface(t *testing.T) {
	ball, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	light := pointAt(math3d.Vec3{X: 1, Z: 3}, 0.5)
	for _, direct := range []bool{false, true} {
		for _, mask := range []uint32{1, 2} {
			light.LightMask = mask
			scene := &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: ball, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1.4, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Radius: 0.1, Color: [3]float32{1, 1, 1}}}}}, Lights: []StaticLight{light}}
			got := meanY(renderShape(t, scene, stripCamera(0, 2, 0.6, 0.6), CameraRenderOptions{Width: 8, Height: 8, Samples: 16, Bounces: 2, DirectOnly: direct, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}))
			if (got > 0) != (mask == 1) {
				t.Errorf("DirectOnly %v: a ball on layer 1 under a light with mask %d has radiance %v", direct, mask, got)
			}
		}
	}
}

// TestShadowMaskSkipsOccluder is issue #4614's second acceptance item. A black sheet hides every light from the floor under it. A light whose shadow mask leaves the sheet's layer out must light the floor as if the sheet were not there, with light sampling alone and combined with sampled rays, which hit the sheet, and the same light without the mask must add nothing beside it.
func TestShadowMaskSkipsOccluder(t *testing.T) {
	cam := stripCamera(0, 0.4, 0.1, 0.1)
	for name, light := range linkLights() {
		for matName, mat := range map[string]Material{"matte": matteWhite, "glossy": glossy()} {
			for _, direct := range []bool{false, true} {
				opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 64, Bounces: 1, DirectOnly: direct}
				open := renderShape(t, shapeFloor(mat, light), cam, opts)
				masked := light
				masked.ShadowMask = 1
				scene := shapeFloor(mat, light)
				scene.Meshes = append(scene.Meshes, sheet(20, 0.5, 2))
				if got := meanY(renderShape(t, scene, cam, opts)); got != 0 {
					t.Errorf("%s on %s, DirectOnly %v: the sheet lets %v through", name, matName, direct, got)
				}
				scene.Lights = []StaticLight{masked}
				alone := renderShape(t, scene, cam, opts)
				if got, want := meanY(alone), meanY(open); !(want > 0) || !(math.Abs(got/want-1) <= 1e-3) {
					t.Errorf("%s on %s, DirectOnly %v: radiance %.5f under a sheet that casts no shadow, want %.5f", name, matName, direct, got, want)
				}
				// The unmasked light comes second, so the masked one draws the same random numbers for the first hit.
				scene.Lights = []StaticLight{masked, light}
				if got, want := meanY(renderShape(t, scene, cam, opts)), meanY(open); !(math.Abs(got/want-1) <= 0.03) {
					t.Errorf("%s on %s, DirectOnly %v: radiance %.5f under the sheet with a second light it shadows, want %.5f", name, matName, direct, got, want)
				}
			}
		}
	}
}

// TestShadowMaskEstimatorsAgree compares, half in the shadow of a sheet that blocks the light and under one that does not, light sampling alone with light and BSDF sampling combined: the two agree only if both see the same occluders and use each other's true density.
func TestShadowMaskEstimatorsAgree(t *testing.T) {
	for _, name := range []string{"sphere", "area", "disk", "narrow"} {
		light := linkLights()[name]
		light.ShadowMask = 1
		scene := shapeFloor(glossy(), light)
		half := sheet(5, 1, 1)
		half.World = math3d.Translate(math3d.Vec3{X: -5, Z: 1})
		scene.Meshes = append(scene.Meshes, half, sheet(20, 0.5, 2))
		cam := stripCamera(0, 0.4, 0.2, 0.2)
		opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 256, DirectOnly: true}
		direct := meanY(renderShape(t, scene, cam, opts))
		opts.DirectOnly, opts.Bounces = false, 1
		both := meanY(renderShape(t, scene, cam, opts))
		open := meanY(renderShape(t, shapeFloor(glossy(), light), cam, opts))
		t.Logf("%s: light sampling %.5f, combined %.5f, open floor %.5f", name, direct, both, open)
		if !(direct > 0.1*open && direct < 0.9*open) || !(math.Abs(both/direct-1) <= 0.03) {
			t.Errorf("%s: light sampling gives %.5f, light and BSDF sampling %.5f, the open floor %.5f", name, direct, both, open)
		}
	}
}

// TestShadowMaskGlassCountsOnce checks that glass outside a light's shadow mask lets the light through once: the shadow rays carry all of it, so neither the paths that refract through the pane to the light nor the caustic photons that do may add it again.
func TestShadowMaskGlassCountsOnce(t *testing.T) {
	floor := matteWhite
	floor.BaseColor = floor.BaseColor.Scale(0.1)
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	for name, light := range linkLights() {
		light.ShadowMask = 1
		for optName, opts := range map[string]CameraRenderOptions{
			"default":             {},
			"transmissive":        {TransmissiveShadows: true},
			"caustics":            {Caustics: &CausticsOptions{Photons: 2000}},
			"both":                {TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 2000}},
			"both, direct light":  {TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 2000}, DirectOnly: true},
			"random-walk capable": {RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}},
		} {
			opts.Width, opts.Height, opts.Samples, opts.Bounces = 12, 12, 128, 3
			want := meanY(renderShape(t, shapeFloor(floor, light), cam, opts))
			scene := shapeFloor(floor, light)
			pane := glassPane(t)
			pane.Layer = 2
			scene.Meshes = append(scene.Meshes, pane)
			if got := meanY(renderShape(t, scene, cam, opts)); !(want > 0) || !(math.Abs(got/want-1) <= 0.03) {
				t.Errorf("%s, %s: floor radiance %.5f under glass that casts no shadow, want %.5f", name, optName, got, want)
			}
		}
	}
}

// TestLightMaskOnGlass checks that a light which does not illuminate a pane sends no caustic photons through it, and that with TransmissiveShadows its straight shadow rays then carry it, as they do without a caustic map.
func TestLightMaskOnGlass(t *testing.T) {
	floor := matteWhite
	floor.BaseColor = floor.BaseColor.Scale(0.1)
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	light := pointAt(math3d.Vec3{Z: 2}, 0)
	light.LightMask = 1
	// Too faint to measure, this light does send the pane photons, without which there is no caustic map to leave the first light's glass to.
	faint := light
	faint.LightMask, faint.Intensity = 0, 1e-4*light.Intensity
	open := meanY(renderShape(t, shapeFloor(floor, light), cam, CameraRenderOptions{Width: 8, Height: 8, Samples: 16, DirectOnly: true}))
	for _, c := range []struct {
		opts CameraRenderOptions
		want float64
	}{
		{CameraRenderOptions{Caustics: &CausticsOptions{Photons: 2000}}, 0},
		{CameraRenderOptions{Caustics: &CausticsOptions{Photons: 2000}, TransmissiveShadows: true}, open * 0.96 * 0.96},
	} {
		scene := shapeFloor(floor, light, faint)
		pane := glassPane(t)
		pane.Layer = 2
		scene.Meshes = append(scene.Meshes, pane)
		c.opts.Width, c.opts.Height, c.opts.Samples, c.opts.DirectOnly = 8, 8, 16, true
		if got := meanY(renderShape(t, scene, cam, c.opts)); !(math.Abs(got-c.want) <= 0.01*open) {
			t.Errorf("TransmissiveShadows %v: floor radiance %.5f, want %.5f", c.opts.TransmissiveShadows, got, c.want)
		}
	}
}

// TestShadowMaskCausticPassesOccluder checks that a mesh outside a light's shadow mask does not keep caustic photons from the glass behind it.
func TestShadowMaskCausticPassesOccluder(t *testing.T) {
	floor := matteWhite
	floor.BaseColor = floor.BaseColor.Scale(0.1)
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	light := pointAt(math3d.Vec3{Z: 2}, 0)
	light.ShadowMask = 1
	opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 16, DirectOnly: true, Caustics: &CausticsOptions{Photons: 200000}}
	scene := shapeFloor(floor, light)
	scene.Meshes = append(scene.Meshes, glassPane(t))
	// Small enough for the photons to be dense, and wide enough to cover the view.
	scene.Meshes[1].World = math3d.Translate(math3d.Vec3{Z: 0.55}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 0.1}))
	want := meanY(renderShape(t, scene, cam, opts))
	scene.Meshes = append(scene.Meshes, sheet(20, 1, 2))
	if got := meanY(renderShape(t, scene, cam, opts)); !(want > 0) || !(math.Abs(got/want-1) <= 1e-3) {
		t.Errorf("caustic radiance %.5f behind a sheet that casts no shadow, want %.5f", got, want)
	}
}

// linkVariants are the options linking has to work with on the CPU.
func linkVariants() map[string]CameraRenderOptions {
	return map[string]CameraRenderOptions{
		"default":      {},
		"direct":       {DirectOnly: true},
		"transmissive": {TransmissiveShadows: true},
		"caustics":     {TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 2000}},
		"random walk":  {RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}},
	}
}

func linkScene() *Scene {
	s := softLightScene()
	s.Meshes[1].Material.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Radius: 0.3, Color: [3]float32{1, 0.5, 0.3}}
	area := s.Lights[1]
	area.Spread, area.Position = 0, math3d.Vec3{X: 0.9, Y: 1.4, Z: 0.9}
	s.Lights = append(s.Lights, area, StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.4, Y: -1, Z: -0.3}, Angle: 0.1, Color: math3d.Vec3One(), Intensity: 1})
	return s
}

// TestDefaultLightMasksAreByteIdentical checks that masks which hold every mesh's layer, written out or left at 0, change no bit of a render, and that bakes ignore masks and layers.
func TestDefaultLightMasksAreByteIdentical(t *testing.T) {
	explicit := linkScene()
	for i := range explicit.Meshes {
		explicit.Meshes[i].Layer = scene3d.LayerDefault
	}
	for i := range explicit.Lights {
		explicit.Lights[i].LightMask, explicit.Lights[i].ShadowMask = scene3d.LayerAll, 3
	}
	linked := linkScene()
	linked.Meshes[3].Layer = 2
	for i := range linked.Lights {
		linked.Lights[i].LightMask, linked.Lights[i].ShadowMask = 1, 1
	}
	for name, opts := range linkVariants() {
		opts.Width, opts.Height, opts.Samples, opts.Seed = 32, 24, 4, 5
		a := renderShape(t, linkScene(), cornerCamera(), opts)
		if b := renderShape(t, explicit, cornerCamera(), opts); !slices.Equal(a.Pix, b.Pix) {
			t.Errorf("%s: masks that leave nothing out change the render", name)
		}
		if b := renderShape(t, linked, cornerCamera(), opts); slices.Equal(a.Pix, b.Pix) {
			t.Errorf("%s: masks that leave out the gold ball change nothing", name)
		}
	}
	opts := DefaultOptions()
	opts.Resolution, opts.TexelsPerUnit, opts.Samples = 64, 4, 4
	a, err := Bake(linkScene(), opts)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Bake(linked, opts)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a.Atlases {
		if !slices.Equal(a.Atlases[i].Irradiance, b.Atlases[i].Irradiance) {
			t.Errorf("masks change baked atlas %d", i)
		}
	}
}

// TestShadowMaskEquivalentScene checks the linked estimators against the ordinary ones: with masks that leave out only a mesh far from everything, every option must give the image it gives without masks. A sampled ray's lights are then found by a separate search past the occluders, so rounding may move a few rays across a light's edge.
func TestShadowMaskEquivalentScene(t *testing.T) {
	far := sheet(0.01, -500, 2)
	plain, linked := linkScene(), linkScene()
	plain.Meshes, linked.Meshes = append(plain.Meshes, far), append(linked.Meshes, far)
	for i := range linked.Lights {
		linked.Lights[i].LightMask, linked.Lights[i].ShadowMask = 1, 1
	}
	for name, opts := range linkVariants() {
		opts.Width, opts.Height, opts.Samples, opts.Seed = 32, 24, 16, 5
		a, b := renderShape(t, plain, cornerCamera(), opts), renderShape(t, linked, cornerCamera(), opts)
		var total, delta float64
		for i, c := range a.Pix {
			total, delta = total+float64(c.Len()), delta+float64(c.Sub(b.Pix[i]).Len())
		}
		t.Logf("%s: relative difference %.2g", name, delta/total)
		if !(total > 0) || !(delta <= 2e-3*total) {
			t.Errorf("%s: linking that leaves out nothing near changes the image by %.2g", name, delta/total)
		}
	}
}

// TestLinkedLightsAreDeterministic checks linked renders for one worker against many, combined with adaptive sampling and a replay of its sample plan.
func TestLinkedLightsAreDeterministic(t *testing.T) {
	scene := linkScene()
	scene.Meshes[3].Layer, scene.Meshes[4].Layer = 2, 4
	scene.Lights[0].ShadowMask, scene.Lights[1].ShadowMask, scene.Lights[2].LightMask, scene.Lights[3].ShadowMask, scene.Lights[4].LightMask = 1, 3, 5, 5, 3
	opts := CameraRenderOptions{Width: 40, Height: 30, Samples: 32, Seed: 7, Workers: 1, AdaptiveError: 0.3, TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 5000}, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
	one := renderShape(t, scene, cornerCamera(), opts)
	opts.Workers = 8
	many := renderShape(t, scene, cornerCamera(), opts)
	if !slices.Equal(one.Pix, many.Pix) || !slices.Equal(one.SamplePlan.Counts, many.SamplePlan.Counts) {
		t.Error("Workers = 1 and Workers = 8 differ")
	}
	opts.AdaptiveError, opts.SamplePlan = 0, one.SamplePlan
	if replay := renderShape(t, scene, cornerCamera(), opts); !slices.Equal(one.Pix, replay.Pix) {
		t.Error("replaying the adaptive render's sample plan gives a different image")
	}
}

// gpuLinkScene is a glossy floor in two layers under two sheets, lit by lights with light masks and, when shadows is set, shadow masks.
func gpuLinkScene(shadows bool) *Scene {
	mat := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.4, Z: 0.1}, Metallic: 0.5, Roughness: 0.4}
	scene := &Scene{Meshes: []StaticMesh{
		{Object: "left", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: -1}), Material: mat, Layer: 1},
		{Object: "right", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: 1}), Material: mat, Layer: 2},
		sheet(0.3, 1, 4), sheet(0.2, 0.6, 1),
	}, Lights: []StaticLight{linkLights()["point"], linkLights()["sphere"], linkLights()["area"], linkLights()["narrow"]}}
	scene.Lights[0].LightMask, scene.Lights[2].LightMask = 1, 2
	if shadows {
		scene.Lights[0].ShadowMask, scene.Lights[1].ShadowMask, scene.Lights[2].ShadowMask = 3, 4, 3
	}
	return scene
}

// TestCameraGPULinkedLights compares linked lights rendered with GPU traversal, shadows and shading against the CPU. Light masks alone keep the GPU lighting batches; shadow masks send lighting back to the CPU.
func TestCameraGPULinkedLights(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers || !hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
		t.Skip("adapter lacks storage buffers or half-float targets")
	}
	for _, shadowMasks := range []bool{false, true} {
		scene := gpuLinkScene(shadowMasks)
		opts := CameraRenderOptions{Width: 31, Height: 19, Samples: 4, Bounces: 2}
		cpu := renderShape(t, scene, frontCamera(), opts)
		opts.Hardware = hw
		for _, set := range []func(){func() {}, func() { opts.HardwareShadows = true }, func() { opts.HardwareShading = true }} {
			set()
			img := renderShape(t, scene, frontCamera(), opts)
			if opts.HardwareShading && (img.HardwareLightSamples > 0) == shadowMasks {
				t.Errorf("shadow masks %v: GPU shading batched %d light samples", shadowMasks, img.HardwareLightSamples)
			}
			for i, c := range cpu.Pix {
				if d := c.Sub(img.Pix[i]).Len(); !(d <= 0.002*c.Len()+0.0001) {
					t.Fatalf("shadow masks %v, GPU shadows %v, GPU shading %v: pixel %d is %v, on the CPU %v", shadowMasks, opts.HardwareShadows, opts.HardwareShading, i, img.Pix[i], c)
				}
			}
		}
	}
}

// TestRayQueryLinkedLightsMatchCPU checks that RenderCamera honours the masks when a RayQuery device only traces its rays.
func TestRayQueryLinkedLightsMatchCPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	scene := gpuLinkScene(true)
	// A device does not trace passes alone, so it gets the CPU's rays.
	opts := CameraRenderOptions{Width: 24, Height: 16, Samples: 4, Bounces: 2, Seed: 9, Passes: PassNormal}
	cpu := renderShape(t, scene, frontCamera(), opts)
	opts.GPUDevice, opts.GPUWaiter = sr.Device(), sr
	img := renderShape(t, scene, frontCamera(), opts)
	if img.HardwareReadbacks == 0 {
		t.Error("RenderCamera did not use the RayQuery device")
	}
	var total, delta float32
	for i, c := range cpu.Pix {
		total, delta = total+c.Len(), delta+c.Sub(img.Pix[i]).Len()
	}
	if !(total > 0 && delta < 0.01*total) {
		t.Errorf("RayQuery RenderCamera differs from the CPU by %v over %v", delta, total)
	}
}

// TestSceneLightMasks checks that a scene's masks and layers reach the tracer, on fur as on meshes.
func TestSceneLightMasks(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n" +
		"      - {id: a, mesh: box}\n" +
		"      - {id: b, mesh: box, layers: 6, fur: {count: 8, length: 0.1}}\n" +
		"      - {id: l, light: {kind: point, lightMask: 2, shadowMask: 5}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	caches := newCameraCaches()
	scene, err := cameraScene(built, frontCamera(), caches)
	if err != nil {
		t.Fatal(err)
	}
	if err := cameraBillboards(scene, built, frontCamera(), CameraPanorama{}, false, caches); err != nil {
		t.Fatal(err)
	}
	if l := scene.Lights[0]; l.LightMask != 2 || l.ShadowMask != 5 {
		t.Errorf("light masks %d and %d, want 2 and 5", l.LightMask, l.ShadowMask)
	}
	strands := 0
	for _, m := range scene.Meshes {
		want := uint32(1)
		if m.Object == "b" {
			want = 6
		}
		if m.Material.strand {
			strands++
		}
		if render3d.EffectiveLayer(m.Layer) != want {
			t.Errorf("object %q (fur %v) is on layer %d, want %d", m.Object, m.Material.strand, m.Layer, want)
		}
	}
	if len(scene.Meshes) != 3 || strands != 1 {
		t.Errorf("scene has %d meshes, %d of them fur, want 3 and 1", len(scene.Meshes), strands)
	}
}

// TestShadowMaskCausticThroughGlassCountsOnce checks light that passes a pane outside the light's shadow mask on its way to another specular mesh: the photons aimed at that mesh pass the pane as if it were not there, so those that refract through the pane onto the mesh must not deposit the same light again.
func TestShadowMaskCausticThroughGlassCountsOnce(t *testing.T) {
	floor := matteWhite
	floor.BaseColor = floor.BaseColor.Scale(0.1)
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	light := pointAt(math3d.Vec3{Z: 2}, 0)
	light.ShadowMask = 1
	opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 16, DirectOnly: true, Caustics: &CausticsOptions{Photons: 200000}}
	pane := func(z float32, layer uint32) StaticMesh {
		p := glassPane(t)
		p.World, p.Layer = math3d.Translate(math3d.Vec3{Z: z}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 0.1})), layer
		return p
	}
	scene := shapeFloor(floor, light)
	scene.Meshes = append(scene.Meshes, pane(0.55, 1))
	want := meanY(renderShape(t, scene, cam, opts))
	scene.Meshes = append(scene.Meshes, pane(1.2, 2))
	if got := meanY(renderShape(t, scene, cam, opts)); !(want > 0) || !(math.Abs(got/want-1) <= 0.05) {
		t.Errorf("caustic radiance %.5f with a second pane that casts no shadow above the first, want %.5f", got, want)
	}
}

// TestExhaustedEmittersHonourLightMask checks that a reflection whose bounces run out collects no light from the lights that do not light the surface it left, with and without TransmissiveShadows, and still collects that of the lights that do.
func TestExhaustedEmittersHonourLightMask(t *testing.T) {
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite, Layer: 2},
			{Object: "pane", Mesh: closedBoxMesh(0.5, 0.5, 0.05), World: math3d.Translate(math3d.Vec3{X: 3, Y: 3, Z: 0.7}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: -1.2, Z: 1.5}, Color: math3d.Vec3One(), Intensity: 4, Radius: 0.3},
			{Kind: LightArea, Position: math3d.Vec3{X: 1.2, Z: 1.5}, Direction: math3d.Vec3{Z: -1}, Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 4, Spread: math3d.DegToRad(100)},
			{Kind: LightArea, Position: math3d.Vec3{Y: 1.2, Z: 1.5}, Direction: math3d.Vec3{Z: -1}, Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 4},
		},
	}
	origin := math3d.Vec3{Z: 0.01}
	for _, transmissive := range []bool{false, true} {
		for i, l := range scene.Lights {
			r := Ray{Origin: origin, Dir: l.Position.Sub(origin).Norm()}
			gather := func(mask uint32) math3d.Vec3 {
				s := *scene
				s.Lights = slices.Clone(scene.Lights)
				s.Lights[i].LightMask = mask
				rt := pathTracer(&s)
				rt.paths = &lightPaths{sampledEmitters: true}
				rt.transmissiveShadows = transmissive
				rt.links = newLightLinks(&s)
				link := linkPath{links: rt.links, layer: rt.links.layer(0), out: math3d.Vec3{Z: 1}}
				link.leave(r.Dir, 0.3, false)
				area, _ := rt.exhaustedEmitters(r, 0.3, nil, &link, nil, nil)
				return area
			}
			if lit, unlit := gather(2), gather(1); !(luminance(lit) > 0) || unlit != (math3d.Vec3{}) {
				t.Errorf("TransmissiveShadows %v, light %d: %v from a light masked to the floor's layer, %v from one masked off it", transmissive, i, lit, unlit)
			}
		}
	}
}

// TestSplitLightAndShadowMasks checks that StaticMesh.LightMask and StaticMesh.ShadowMask override Layer independently in RenderCamera (#4864).
func TestSplitLightAndShadowMasks(t *testing.T) {
	// Two tiles on layer 1: left has LightMask=2, right has LightMask=4.
	// An occluder sheet above the left tile has Layer=1, LightMask=1, ShadowMask=8.
	// A light with LightMask=2, ShadowMask=4 must light the left tile unshadowed (since sheet's ShadowMask=8 doesn't match 4)
	// and leave the right tile unlit (since right's LightMask=4 doesn't match 2).
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "left", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: -0.6}), Material: matteWhite, Layer: 1, LightMask: 2},
			{Object: "right", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: 0.6}), Material: matteWhite, Layer: 1, LightMask: 4},
			{Object: "sheet", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: -0.6, Z: 0.5}), Material: Material{BaseColor: math3d.Vec3{}, DoubleSided: true}, Layer: 1, LightMask: 1, ShadowMask: 8},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: -0.6, Z: 2}, Color: math3d.Vec3One(), Intensity: 8, LightMask: 2, ShadowMask: 4},
		},
	}
	links := newLightLinks(scene)
	if links == nil {
		t.Fatal("newLightLinks = nil, want non-nil")
	}
	if !links.illuminates(0, links.layer(0)) {
		t.Error("light should illuminate left tile (LightMask=2)")
	}
	if links.illuminates(0, links.layer(1)) {
		t.Error("light must not illuminate right tile (LightMask=4)")
	}
	if links.blockers(0) != 4 {
		t.Errorf("light blockers = %d, want 4", links.blockers(0))
	}
	if links.shadowLayer(2)&links.blockers(0) != 0 {
		t.Errorf("sheet shadowLayer %d unexpectedly matches light blockers %d", links.shadowLayer(2), links.blockers(0))
	}

	// Verify rayTracer.lightOccluded uses ShadowMask (not Layer or LightMask).
	rt := pathTracer(scene)
	rt.links = links
	shadowRay := Ray{Origin: math3d.Vec3{X: -0.6, Z: 0.01}, Dir: math3d.Vec3{Z: 1}}
	if rt.lightOccluded(0, shadowRay, 0.001, 1.98) {
		t.Fatal("lightOccluded = true for sheet with ShadowMask=8 against light ShadowMask=4, want false")
	}
	blockedScene := *scene
	blockedScene.Meshes = slices.Clone(scene.Meshes)
	blockedScene.Meshes[2].ShadowMask = 4
	rtBlocked := pathTracer(&blockedScene)
	rtBlocked.links = newLightLinks(&blockedScene)
	if !rtBlocked.lightOccluded(0, shadowRay, 0.001, 1.98) {
		t.Fatal("lightOccluded = false for sheet with ShadowMask=4 against light ShadowMask=4, want true")
	}

	// Verify RenderCamera lights the left tile (LightMask=2, unshadowed by ShadowMask=8 sheet) and leaves the right tile (LightMask=4) dark.
	opts := CameraRenderOptions{Width: 16, Height: 8, Samples: 4, DirectOnly: true}
	leftImg := renderShape(t, scene, stripCamera(-0.6, 0.4, 0.2, 0.2), opts)
	rightImg := renderShape(t, scene, stripCamera(0.6, 0.4, 0.2, 0.2), opts)
	if ly, ry := meanY(leftImg), meanY(rightImg); !(ly > 0.1) || ry != 0 {
		t.Fatalf("RenderCamera luminance left=%.4f right=%.4f, want left > 0.1 and right == 0", ly, ry)
	}

	// Verify split-mask transmissive caustic check: a glass pane with LightMask=4 (matching light's ShadowMask=4)
	// but ShadowMask=8 (NOT matching light's ShadowMask=4) must still be carried via shadowLayer, not layer.
	causticScene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite, Layer: 1, LightMask: 2},
			{Object: "pane", Mesh: glassPane(t).Mesh, World: math3d.Translate(math3d.Vec3{Z: 0.55}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 0.1})), Material: glassPane(t).Material, Layer: 1, LightMask: 4, ShadowMask: 8},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{Z: 2}, Color: math3d.Vec3One(), Intensity: 8, LightMask: 2, ShadowMask: 4},
		},
	}
	causticLinks := newLightLinks(causticScene)
	if !causticLinks.carries(0, causticLinks.shadowLayer(1), causticLinks.layer(0)) {
		t.Fatal("caustic pane with ShadowMask=8 should be carried past light ShadowMask=4")
	}
	if causticLinks.carries(0, causticLinks.layer(1), causticLinks.layer(0)) {
		t.Fatal("sanity check: pane LightMask=4 intersects light ShadowMask=4, so using layer instead of shadowLayer would fail")
	}
}
