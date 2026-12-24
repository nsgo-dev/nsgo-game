package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestStudioSkyYAMLAndScenemodelEndToEnd(t *testing.T) {
	yamlText := `version: 4
name: studio-lookdev
environment:
  sky:
    kind: studio
    radianceSize: 32
    rotation: [0, 0.5, 0]
    update: automatic
  ambientIntensity: 0
  tonemapping: aces
layers:
  - name: world
    objects:
      - id: sphere
        mesh: sphere
`
	doc, err := sceneformat.Parse([]byte(yamlText))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("sceneformat.Validate: %v", err)
	}
	if doc.Environment == nil || doc.Environment.Sky == nil || doc.Environment.Sky.Kind != sceneformat.SkyStudio {
		t.Fatalf("unexpected parsed sky doc: %+v", doc.Environment)
	}
	if got := doc.Environment.EffectiveIBLIntensity(); got != 1 {
		t.Fatalf("EffectiveIBLIntensity for SkyStudio = %v, want 1", got)
	}

	// YAML encode round-trip preserves sky.kind: studio.
	outBytes, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	roundTrip, err := sceneformat.Parse(outBytes)
	if err != nil {
		t.Fatalf("round-trip Parse: %v", err)
	}
	if roundTrip.Environment.Sky.Kind != sceneformat.SkyStudio || roundTrip.Environment.Sky.RadianceSize != 32 {
		t.Fatalf("round-trip sky mismatch: %+v", roundTrip.Environment.Sky)
	}

	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if built.Environment.SkyKind != sceneformat.SkyStudio {
		t.Fatalf("SkyKind = %q, want %q", built.Environment.SkyKind, sceneformat.SkyStudio)
	}
	if built.Environment.SkyCubemap == nil || built.Environment.SkyCubemap.Size != 32 {
		t.Fatalf("expected 32x32 SkyCubemap, got %v", built.Environment.SkyCubemap)
	}
	if built.Environment.IBLPrefilter == nil || built.Environment.IBLIntensity != 1 {
		t.Fatalf("expected prefiltered studio IBL with intensity 1, got intensity=%v prefilter=%v",
			built.Environment.IBLIntensity, built.Environment.IBLPrefilter != nil)
	}
	upIrr := built.Environment.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})
	if !(upIrr[0] > 0.5) || !(upIrr[1] > 0.5) || !(upIrr[2] > 0.5) {
		t.Fatalf("expected strong neutral studio irradiance on +Y, got %v", upIrr)
	}

	// Make the built sphere glossy metallic so studio IBL drives its reflection directly.
	if len(built.Drawables) > 0 && len(built.Drawables[0].Parts) > 0 {
		built.Drawables[0].Parts[0].Material.Metallic = 1.0
		built.Drawables[0].Parts[0].Material.Roughness = 0.15
	}

	// Render a metallic sphere lit purely by the studio environment with no scene lights.
	const sz = 32
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.studio",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r.SetViewport(sz, sz)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	center := sr.Image().RGBAAt(sz/2, sz/2)
	if center.R < 40 && center.G < 40 && center.B < 40 {
		t.Fatalf("metallic sphere under SkyStudio rendered too dark: %v", center)
	}
}

func TestSkyDocUpdateEveryFrameIncrementalAndAutomatic(t *testing.T) {
	makeScene := func(updateMode string) *scenemodel.Built {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "sky-update-" + updateMode,
			Environment: &sceneformat.EnvironmentDoc{
				AmbientIntensity: sceneformat.Float32(0),
				IBLIntensity:     sceneformat.Float32(1),
				Sky: &sceneformat.SkyDoc{
					Kind:         sceneformat.SkyPhysical,
					RadianceSize: 16,
					SunDiskScale: 1,
					Update:       updateMode,
				},
			},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "sun",
						RotX: -0.9, // sun high in the sky
						Light: &sceneformat.LightDoc{
							Kind:      sceneformat.LightDirectional,
							Color:     "#fff8e8",
							Intensity: sceneformat.Float32(2),
						},
					},
					{
						ID:   "ball",
						Mesh: sceneformat.MeshSphere,
					},
				},
			}},
		}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate(%s): %v", updateMode, err)
		}
		b, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build(%s): %v", updateMode, err)
		}
		if len(b.Drawables) > 0 && len(b.Drawables[0].Parts) > 0 {
			b.Drawables[0].Parts[0].Material.Metallic = 1.0
			b.Drawables[0].Parts[0].Material.Roughness = 0.2
		}
		return b
	}

	t.Run("everyFrame", func(t *testing.T) {
		beforeRes := len(render3d.Resources())
		built := makeScene("everyFrame")
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "test.everyFrame",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(16, 16)

		runFrame := func() {
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
		}

		runFrame()
		st1 := r.SkyIBLStats()
		if !st1.Active || st1.Updates != 1 {
			t.Fatalf("frame 1 SkyIBLStats = %+v, want Active=true Updates=1", st1)
		}
		dayIrr := built.Environment.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})

		// Move the sun below the horizon (night) and render frame 2.
		built.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.9))
		runFrame()
		st2 := r.SkyIBLStats()
		if st2.Updates != 2 {
			t.Fatalf("frame 2 SkyIBLStats = %+v, want Updates=2", st2)
		}
		nightIrr := built.Environment.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})
		if !(dayIrr[0] > nightIrr[0]+0.05) {
			t.Fatalf("expected day irradiance > night irradiance after sun moved, got day=%v night=%v", dayIrr, nightIrr)
		}

		if err := r.Close(); err != nil {
			t.Fatalf("Renderer.Close: %v", err)
		}
		if len(render3d.Resources()) != beforeRes {
			t.Fatalf("GPU resources leaked after Close: got %d, want %d", len(render3d.Resources()), beforeRes)
		}
	})

	t.Run("incremental", func(t *testing.T) {
		beforeRes := len(render3d.Resources())
		built := makeScene("incremental")
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "test.incremental",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(16, 16)

		runFrame := func() {
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
		}

		// Frame 0 seeds the full mip chain so frame 0 has valid IBL.
		runFrame()
		st0 := r.SkyIBLStats()
		totalSlices := uint64(st0.MipLevels) * render3d.ProbeCubeFaceCount
		if st0.Updates != 1 || st0.SlicesRecorded != totalSlices {
			t.Fatalf("seed frame stats = %+v, want Updates=1 SlicesRecorded=%d", st0, totalSlices)
		}

		// Subsequent frames record exactly 1 slice per frame until a full sweep completes.
		for i := uint64(1); i <= totalSlices; i++ {
			runFrame()
			st := r.SkyIBLStats()
			if st.SlicesRecorded != totalSlices+i {
				t.Fatalf("incremental frame %d SlicesRecorded = %d, want %d", i, st.SlicesRecorded, totalSlices+i)
			}
		}
		if st := r.SkyIBLStats(); st.Updates != 2 {
			t.Fatalf("after full incremental sweep Updates = %d, want 2", st.Updates)
		}

		if err := r.Close(); err != nil {
			t.Fatalf("Renderer.Close: %v", err)
		}
		if len(render3d.Resources()) != beforeRes {
			t.Fatalf("GPU resources leaked after Close: got %d, want %d", len(render3d.Resources()), beforeRes)
		}
	})

	t.Run("automatic", func(t *testing.T) {
		built := makeScene("automatic")
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "test.automatic",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(16, 16)

		runFrame := func() {
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
		}

		runFrame()
		s1 := r.SkyIBLStats()
		runFrame()
		s2 := r.SkyIBLStats()
		if s2.Updates != s1.Updates || s2.SlicesRecorded != s1.SlicesRecorded {
			t.Fatalf("automatic mode re-prefiltered clean frame: before=%+v after=%+v", s1, s2)
		}

		// Rotate sun -> automatic mode triggers one rebuild.
		built.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -0.3))
		runFrame()
		s3 := r.SkyIBLStats()
		if s3.Updates != s1.Updates+1 {
			t.Fatalf("automatic mode did not rebuild after sun rotation: before=%+v after=%+v", s1, s3)
		}
	})
}

func TestBakeReflectionProbeGPUZeroReadTexture(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "probe-gpu-bake",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind: sceneformat.SkyStudio,
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "probe",
				ReflectionProbe: &sceneformat.ReflectionProbeDoc{
					Size:       &[3]float32{6, 6, 6},
					Resolution: 16,
				},
			}},
		}},
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	rt, err := scenemodel.BakeReflectionProbeGPU(nil, dev, built, built.ReflectionProbes[0], scenemodel.ProbeBakeOptions{
		Size: 16,
	})
	if err != nil {
		t.Fatalf("BakeReflectionProbeGPU: %v", err)
	}
	defer func() { _ = rt.Close() }()

	if !rt.Valid() || rt.Size() != 16 || rt.MipLevels() < 4 {
		t.Fatalf("unexpected baked CubeRenderTarget: valid=%v size=%d mips=%d", rt.Valid(), rt.Size(), rt.MipLevels())
	}
	if rt.ColorFormat() != gpu.FormatRGBA16Float {
		t.Fatalf("baked format = %s, want RGBA16Float", rt.ColorFormat())
	}

	var gotSH render3d.IrradianceSH
	var shErr error
	render3d.ReadIrradianceSH(dev, rt, rt.MipLevels()-1, func(sh render3d.IrradianceSH, err error) {
		gotSH = sh
		shErr = err
	})
	sr.WaitIdle()
	if shErr != nil {
		t.Fatalf("ReadIrradianceSH: %v", shErr)
	}
	upIrr := gotSH.Evaluate(math3d.Vec3{Y: 1})
	if !(upIrr[0] > 0.3) || !(upIrr[1] > 0.3) || !(upIrr[2] > 0.3) {
		t.Fatalf("expected studio probe bake to capture overhead irradiance, got %v", upIrr)
	}
}

func TestSkyDocUpdateMultiViewSingleEncoderBeginFrame(t *testing.T) {
	beforeRes := len(render3d.Resources())
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "sky-multiview-beginframe",
		Environment: &sceneformat.EnvironmentDoc{
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1),
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyPhysical,
				RadianceSize: 16,
				SunDiskScale: 1,
				Update:       "everyFrame",
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "sun",
					RotX: -0.9,
					Light: &sceneformat.LightDoc{
						Kind:      sceneformat.LightDirectional,
						Color:     "#fff8e8",
						Intensity: sceneformat.Float32(2),
					},
				},
				{
					ID:   "ball",
					Mesh: sceneformat.MeshSphere,
				},
			},
		}},
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) > 0 && len(built.Drawables[0].Parts) > 0 {
		built.Drawables[0].Parts[0].Material.Metallic = 1.0
		built.Drawables[0].Parts[0].Material.Roughness = 0.2
	}

	const sz = 24
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.multiview",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	cam1 := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
	cam1.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam2 := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.2}, math.Pi/3, 1, 0.1, 100)
	cam2.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r.SetViewport(sz, sz)

	passDesc := gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	}

	// Render two frames, each recording TWO views into ONE single command encoder after r.BeginFrame().
	for frameIdx := 1; frameIdx <= 2; frameIdx++ {
		if frameIdx == 2 {
			built.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -0.4))
		}
		r.BeginFrame()
		enc := dev.BeginEncoder()

		if _, err := r.PrepareScene(cam1); err != nil {
			t.Fatalf("frame %d view 1 PrepareScene: %v", frameIdx, err)
		}
		r.RecordScene(enc, passDesc)

		if _, err := r.PrepareScene(cam2); err != nil {
			t.Fatalf("frame %d view 2 PrepareScene: %v", frameIdx, err)
		}
		r.RecordScene(enc, passDesc)

		dev.Submit(enc.Finish())
		sr.WaitIdle()

		st := r.SkyIBLStats()
		if !st.Active || st.Updates != uint64(frameIdx) {
			t.Fatalf("frame %d multi-view SkyIBLStats = %+v, want Active=true Updates=%d", frameIdx, st, frameIdx)
		}
		px := sr.Image().RGBAAt(sz/2, sz/2)
		if px.R < 20 && px.G < 20 && px.B < 20 {
			t.Fatalf("frame %d multi-view center pixel rendered too dark: %v", frameIdx, px)
		}
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	if len(render3d.Resources()) != beforeRes {
		t.Fatalf("GPU resources leaked after multi-view Close: got %d, want %d", len(render3d.Resources()), beforeRes)
	}
}

func TestBakeReflectionProbeGPUWithSkyUpdate(t *testing.T) {
	// Place a glossy metallic sphere directly in front of the probe (-Z) with zero direct
	// lights and zero ambient: the sphere is illuminated SOLELY by sky IBL. When sky.update
	// is set, BakeReflectionProbeGPU must prefilter the sky IBL before capturing faces so
	// the baked probe sees a lit metallic sphere instead of a black silhouette.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "probe-gpu-bake-sky-update",
		Environment: &sceneformat.EnvironmentDoc{
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1),
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyStudio,
				RadianceSize: 16,
				Update:       "automatic",
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "metal_sphere",
					Mesh:   sceneformat.MeshSphere,
					PosZ:   -2.0,
					ScaleX: sceneformat.Float32(1.5),
					ScaleY: sceneformat.Float32(1.5),
					ScaleZ: sceneformat.Float32(1.5),
				},
				{
					ID: "probe",
					ReflectionProbe: &sceneformat.ReflectionProbeDoc{
						Size:       &[3]float32{6, 6, 6},
						Resolution: 16,
					},
				},
			},
		}},
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) == 0 || len(built.Drawables[0].Parts) == 0 {
		t.Fatal("expected metallic sphere drawable")
	}
	built.Drawables[0].Parts[0].Material.Metallic = 1.0
	built.Drawables[0].Parts[0].Material.Roughness = 0.2

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	rt, err := scenemodel.BakeReflectionProbeGPU(nil, dev, built, built.ReflectionProbes[0], scenemodel.ProbeBakeOptions{
		Size: 16,
	})
	if err != nil {
		t.Fatalf("BakeReflectionProbeGPU: %v", err)
	}
	defer func() { _ = rt.Close() }()

	// Read the center texel of mip 0 of the -Z face (directly hitting the metallic sphere).
	var raw []byte
	var readErr error
	dev.ReadTexture(rt.ColorTexture(), gpu.TextureRegion{
		MipLevel:   0,
		ArrayLayer: uint32(gpu.CubeFaceNegZ),
		X:          8,
		Y:          8,
		Width:      1,
		Height:     1,
	}, func(data []byte, err error) {
		readErr = err
		raw = append([]byte(nil), data...)
	})
	sr.WaitIdle()
	if readErr != nil {
		t.Fatalf("ReadTexture -Z center: %v", readErr)
	}
	var rgb [3]float32
	if rt.ColorFormat() == gpu.FormatRGBA16Float {
		rgb[0] = render3d.HalfToFloat32(uint16(raw[0]) | uint16(raw[1])<<8)
		rgb[1] = render3d.HalfToFloat32(uint16(raw[2]) | uint16(raw[3])<<8)
		rgb[2] = render3d.HalfToFloat32(uint16(raw[4]) | uint16(raw[5])<<8)
	} else {
		rgb[0] = float32(raw[0]) / 255.0
		rgb[1] = float32(raw[1]) / 255.0
		rgb[2] = float32(raw[2]) / 255.0
	}
	if !(rgb[0] > 0.15) && !(rgb[1] > 0.15) && !(rgb[2] > 0.15) {
		t.Fatalf("baked reflection of sky-IBL-lit metallic sphere on -Z is black/too dark: %v", rgb)
	}
}

func TestSkyDocUpdatePreFrame1MutationSkyHDRSwapAndColorClear(t *testing.T) {
	t.Run("preFrame1SunMutation", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "pre-frame1-sun",
			Environment: &sceneformat.EnvironmentDoc{
				AmbientIntensity: sceneformat.Float32(0),
				IBLIntensity:     sceneformat.Float32(1),
				Sky: &sceneformat.SkyDoc{
					Kind:         sceneformat.SkyPhysical,
					RadianceSize: 16,
					SunDiskScale: 1,
					Update:       "automatic",
				},
			},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "sun",
						RotX: -0.9, // day at Build time
						Light: &sceneformat.LightDoc{
							Kind:      sceneformat.LightDirectional,
							Color:     "#fff8e8",
							Intensity: sceneformat.Float32(2),
						},
					},
					{ID: "ball", Mesh: sceneformat.MeshSphere},
				},
			}},
		}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		buildDayIrr := built.Environment.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})

		// Mutate sun to night AFTER Build and BEFORE frame 1.
		built.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.9))

		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "test.preframe1",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(16, 16)
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()

		frame1NightIrr := built.Environment.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})
		if !(buildDayIrr[0] > frame1NightIrr[0]+0.05) {
			t.Fatalf("expected frame 1 to rebake post-Build sun mutation: buildDay=%v frame1Night=%v", buildDayIrr, frame1NightIrr)
		}
	})

	t.Run("skyHDRSwapTriggersAutomaticRebuild", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "sky-hdr-swap",
			Environment: &sceneformat.EnvironmentDoc{
				AmbientIntensity: sceneformat.Float32(0),
				IBLIntensity:     sceneformat.Float32(1),
				Sky: &sceneformat.SkyDoc{
					Kind:         sceneformat.SkyStudio,
					RadianceSize: 16,
					Update:       "automatic",
				},
			},
			Layers: []sceneformat.LayerDoc{{
				Name:    "world",
				Objects: []sceneformat.ObjectDoc{{ID: "ball", Mesh: sceneformat.MeshSphere}},
			}},
		}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		// Switch to SkyHDR with an initial dim cubemap.
		makeSolid := func(size int, c [3]float32) *render3d.HDRCubemap {
			cm, err := render3d.NewHDRCubemap(size)
			if err != nil {
				t.Fatalf("NewHDRCubemap: %v", err)
			}
			for f := range 6 {
				for i := range cm.Faces[f] {
					cm.Faces[f][i] = c
				}
			}
			return cm
		}
		built.Environment.Doc.Sky.Kind = sceneformat.SkyHDR
		built.Environment.SkyKind = sceneformat.SkyHDR
		built.Environment.SkyCubemap = makeSolid(16, [3]float32{0.2, 0.2, 0.2})

		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "test.hdr_swap",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(16, 16)

		runFrame := func() {
			r.BeginFrame()
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
		}

		runFrame()
		s1 := r.SkyIBLStats()
		runFrame()
		s2 := r.SkyIBLStats()
		if s2.Updates != s1.Updates {
			t.Fatalf("clean SkyHDR frame rebuilt unexpectedly: s1=%+v s2=%+v", s1, s2)
		}

		// Swap SkyCubemap pointer to a bright green cubemap -> automatic mode must rebuild once.
		built.Environment.SkyCubemap = makeSolid(16, [3]float32{0.1, 3.0, 0.1})
		runFrame()
		s3 := r.SkyIBLStats()
		if s3.Updates != s1.Updates+1 {
			t.Fatalf("SkyHDR pointer swap did not trigger automatic rebuild: s1=%+v s3=%+v", s1, s3)
		}
		irr := built.Environment.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})
		if !(irr[1] > irr[0]*5) {
			t.Fatalf("expected green irradiance after SkyHDR swap, got %v", irr)
		}
	})

	t.Run("skyColorMutationUpdatesSkyClearColor", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "sky-color-clear",
			Environment: &sceneformat.EnvironmentDoc{
				AmbientIntensity: sceneformat.Float32(0),
				IBLIntensity:     sceneformat.Float32(1),
				Sky: &sceneformat.SkyDoc{
					Kind:   sceneformat.SkyColor,
					Color:  "#ff0000",
					Update: "automatic",
				},
			},
			Layers: []sceneformat.LayerDoc{{
				Name:    "world",
				Objects: []sceneformat.ObjectDoc{{ID: "ball", Mesh: sceneformat.MeshSphere}},
			}},
		}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		colorChannel := func(c core.Color, shift uint) uint8 { return uint8((uint32(c) >> shift) & 0xff) }
		if colorChannel(built.Environment.SkyClearColor, 24) <= colorChannel(built.Environment.SkyClearColor, 8) {
			t.Fatalf("initial SkyClearColor = 0x%08x, want red-dominant", uint32(built.Environment.SkyClearColor))
		}

		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "test.sky_color",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math.Pi/3, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(16, 16)

		runFrame := func() {
			r.BeginFrame()
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
		}

		runFrame()
		built.Environment.Doc.Sky.Color = "#0000ff"
		runFrame()
		if colorChannel(built.Environment.SkyClearColor, 8) <= colorChannel(built.Environment.SkyClearColor, 24) {
			t.Fatalf("mutated SkyClearColor = 0x%08x, want blue-dominant", uint32(built.Environment.SkyClearColor))
		}
	})
}
