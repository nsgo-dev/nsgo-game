package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func opticalTiltedQuadMesh(size float32, tiltRad float32) render3d.Mesh {
	half := size * 0.5
	c := float32(math.Cos(float64(tiltRad)))
	s := float32(math.Sin(float64(tiltRad)))
	n := math3d.Vec3{X: s, Y: 0, Z: c}.Norm()
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half * c, Y: -half, Z: half * s},
			{X: half * c, Y: -half, Z: -half * s},
			{X: half * c, Y: half, Z: -half * s},
			{X: -half * c, Y: half, Z: half * s},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func opticalHalfSplitImage(w, h int, left, right color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetNRGBA(x, y, left)
			} else {
				img.SetNRGBA(x, y, right)
			}
		}
	}
	return img
}

func opticalClampByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v * 255)))
}

func TestOpticalFeaturesValidationAndUniforms(t *testing.T) {
	vol := render3d.DefaultVolumeFeature()
	spec := render3d.DefaultSpecularFeature()
	irid := render3d.DefaultIridescenceFeature()
	disp := render3d.DispersionFeature{Dispersion: 1.5}

	m := render3d.DefaultMaterial()
	if m.Features.Enabled() || m.Features.HasOpticalFeatures() {
		t.Fatal("DefaultMaterial should have no optical features enabled")
	}

	m.Features.Volume = &vol
	m.Features.Specular = &spec
	m.Features.Iridescence = &irid
	m.Features.Dispersion = &disp
	if !m.Features.Enabled() || !m.Features.HasOpticalFeatures() {
		t.Fatal("MaterialFeatures should report Enabled and HasOpticalFeatures when optical blocks are set")
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("valid optical material failed Validate: %v", err)
	}

	// KHR_materials_iridescence allows a minimum thickness above the maximum, which inverts the thickness map.
	inverted := render3d.DefaultMaterial()
	inverted.Features.Iridescence = &render3d.IridescenceFeature{IridescenceFactor: 1, IridescenceThicknessMin: 400, IridescenceThicknessMax: 100}
	if err := inverted.Validate(); err != nil {
		t.Fatalf("inverted iridescence thickness range should be valid: %v", err)
	}

	// Zero AttenuationDistance (infinite) is valid; negative and NaN are rejected.
	zeroDist := render3d.DefaultVolumeFeature()
	zeroDist.AttenuationDistance = 0
	mZero := render3d.DefaultMaterial()
	mZero.Features.Volume = &zeroDist
	if err := mZero.Validate(); err != nil {
		t.Fatalf("zero AttenuationDistance should be valid: %v", err)
	}

	badCases := []struct {
		name string
		edit func(*render3d.Material)
	}{
		{"Volume negative thickness", func(m *render3d.Material) { m.Features.Volume = &render3d.VolumeFeature{ThicknessFactor: -0.1} }},
		{"Volume NaN thickness", func(m *render3d.Material) {
			m.Features.Volume = &render3d.VolumeFeature{ThicknessFactor: float32(math.NaN())}
		}},
		{"Volume negative atten dist", func(m *render3d.Material) {
			m.Features.Volume = &render3d.VolumeFeature{AttenuationDistance: -1}
		}},
		{"Volume NaN atten dist", func(m *render3d.Material) {
			m.Features.Volume = &render3d.VolumeFeature{AttenuationDistance: float32(math.NaN())}
		}},
		{"Volume atten color > 1", func(m *render3d.Material) {
			m.Features.Volume = &render3d.VolumeFeature{AttenuationColor: [3]float32{1.2, 1, 1}}
		}},
		{"Volume IOR < 1", func(m *render3d.Material) {
			m.Features.Volume = &render3d.VolumeFeature{IOR: 0.9}
		}},
		{"Specular factor > 1", func(m *render3d.Material) {
			m.Features.Specular = &render3d.SpecularFeature{SpecularFactor: 1.5}
		}},
		{"Specular negative color", func(m *render3d.Material) {
			m.Features.Specular = &render3d.SpecularFeature{SpecularFactor: 1, SpecularColorFactor: [3]float32{-0.1, 1, 1}}
		}},
		{"Iridescence factor < 0", func(m *render3d.Material) {
			m.Features.Iridescence = &render3d.IridescenceFeature{IridescenceFactor: -0.2}
		}},
		{"Iridescence IOR < 1", func(m *render3d.Material) {
			m.Features.Iridescence = &render3d.IridescenceFeature{IridescenceIOR: 0.8}
		}},
		{"Iridescence negative max", func(m *render3d.Material) {
			m.Features.Iridescence = &render3d.IridescenceFeature{IridescenceThicknessMin: 100, IridescenceThicknessMax: -1}
		}},
		{"Dispersion negative", func(m *render3d.Material) {
			m.Features.Dispersion = &render3d.DispersionFeature{Dispersion: -0.5}
		}},
		{"Dispersion Inf", func(m *render3d.Material) {
			m.Features.Dispersion = &render3d.DispersionFeature{Dispersion: float32(math.Inf(1))}
		}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			bad := render3d.DefaultMaterial()
			tc.edit(&bad)
			if err := bad.Validate(); !errors.Is(err, render3d.ErrInvalidMaterial) {
				t.Fatalf("Validate(%s) = %v, want ErrInvalidMaterial", tc.name, err)
			}
		})
	}

	// Zero-allocation uniform encoding and IEEE NaN/Inf scrubbing.
	var optBuf [render3d.MaterialOpticalUniformSize]byte
	optU := render3d.MaterialOpticalUniform{
		ThicknessFactor:         float32(math.NaN()),
		AttenuationDistance:     float32(math.Inf(1)),
		AttenuationColor:        math3d.Vec3{X: float32(math.NaN()), Y: -1, Z: 2},
		IOR:                     float32(math.Inf(-1)),
		Dispersion:              float32(math.NaN()),
		SpecularFactor:          float32(math.Inf(1)),
		SpecularColorFactor:     math3d.Vec3{X: float32(math.NaN()), Y: 1, Z: 1},
		IridescenceFactor:       float32(math.NaN()),
		IridescenceIOR:          float32(math.NaN()),
		IridescenceThicknessMin: float32(math.NaN()),
		IridescenceThicknessMax: float32(math.NaN()),
	}
	allocs := testing.AllocsPerRun(50, func() {
		_ = optU.Encode(optBuf[:])
	})
	if allocs != 0 {
		t.Errorf("MaterialOpticalUniform.Encode allocs = %v, want 0", allocs)
	}
	for off := 0; off < len(optBuf); off += 4 {
		bits := uint32(optBuf[off]) | uint32(optBuf[off+1])<<8 | uint32(optBuf[off+2])<<16 | uint32(optBuf[off+3])<<24
		v := math.Float32frombits(bits)
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("non-finite float32 %v at byte offset %d after NaN/Inf scrub", v, off)
		}
	}

	fullU := m.OpticalUniforms()
	fullBuf := make([]byte, 0, render3d.OpticalMaterialUniformSize)
	allocs = testing.AllocsPerRun(50, func() {
		fullBuf = fullU.AppendUniformData(fullBuf[:0])
	})
	if allocs != 0 {
		t.Errorf("OpticalMaterialUniforms.AppendUniformData allocs = %v, want 0", allocs)
	}
	if len(fullBuf) != render3d.OpticalMaterialUniformSize {
		t.Fatalf("encoded len = %d, want %d", len(fullBuf), render3d.OpticalMaterialUniformSize)
	}

	// All 16 opt-in WGSL shader variants must compile cleanly.
	for _, lit := range []bool{false, true} {
		for _, trans := range []bool{false, true} {
			for _, linear := range []bool{false, true} {
				for _, srgbTarget := range []bool{false, true} {
					src := render3d.OpticalMaterialShaderWGSL(lit, trans, linear, srgbTarget)
					if _, err := gpu.CompileWGSL(src); err != nil {
						t.Fatalf("OpticalMaterialShaderWGSL(lit=%v trans=%v linear=%v srgb=%v) compile failed: %v", lit, trans, linear, srgbTarget, err)
					}
				}
			}
		}
	}
}

func TestOpticalCPUReferenceMath(t *testing.T) {
	// 1. Beer-Lambert transmittance.
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}
	emerald := math3d.Vec3{X: 0.2, Y: 0.9, Z: 0.4}
	if got := render3d.BeerLambertAttenuation(emerald, 1.0, 0); got != white {
		t.Fatalf("thickness=0 attenuation = %v, want white", got)
	}
	if got := render3d.BeerLambertAttenuation(emerald, float32(math.Inf(1)), 5.0); got != white {
		t.Fatalf("dist=+Inf attenuation = %v, want white", got)
	}
	if got := render3d.BeerLambertAttenuation(emerald, 0, 5.0); got != white {
		t.Fatalf("dist=0 attenuation = %v, want white", got)
	}
	at1 := render3d.BeerLambertAttenuation(emerald, 1.0, 1.0)
	if !(math.Abs(float64(at1.X-0.2)) <= 1e-5) || !(math.Abs(float64(at1.Y-0.9)) <= 1e-5) || !(math.Abs(float64(at1.Z-0.4)) <= 1e-5) {
		t.Fatalf("thickness=dist attenuation = %v, want %v", at1, emerald)
	}
	at2 := render3d.BeerLambertAttenuation(emerald, 1.0, 2.0)
	if !(math.Abs(float64(at2.X-0.04)) <= 1e-5) || !(math.Abs(float64(at2.Y-0.81)) <= 1e-5) || !(math.Abs(float64(at2.Z-0.16)) <= 1e-5) {
		t.Fatalf("thickness=2*dist attenuation = %v, want (0.04, 0.81, 0.16)", at2)
	}

	// 2. Dielectric specular F0/F90 & energy-conserving diffuse.
	f0, f90 := render3d.DielectricSpecularF0F90(1.5, 0.5, math3d.Vec3{X: 1.0, Y: 0.5, Z: 0.0})
	if !(math.Abs(float64(f90-0.5)) <= 1e-6) {
		t.Fatalf("f90 = %v, want 0.5", f90)
	}
	if !(math.Abs(float64(f0.X-0.02)) <= 1e-5) || !(math.Abs(float64(f0.Y-0.01)) <= 1e-5) || f0.Z != 0 {
		t.Fatalf("f0 = %v, want (0.02, 0.01, 0)", f0)
	}
	n := math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: 0.3, Y: 0.2, Z: 0.93}.Norm()
	l := math3d.Vec3{X: -0.3, Y: -0.2, Z: 0.93}.Norm()
	baseBRDF := render3d.EvaluatePBR(n, v, l, render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.2},
		Metallic:  0,
		Roughness: 0.35,
	})
	optDefaultBRDF := render3d.EvaluateOpticalPBR(n, v, l, render3d.OpticalEvalInput{
		BaseColor:      math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.2},
		Metallic:       0,
		Roughness:      0.35,
		IOR:            1.5,
		SpecularFactor: 1.0,
		SpecularColor:  white,
	})
	if !(baseBRDF.Sub(optDefaultBRDF).Len() <= 1e-4) {
		t.Fatalf("default optical BRDF %v != base EvaluatePBR %v", optDefaultBRDF, baseBRDF)
	}
	matteBRDF := render3d.EvaluateOpticalPBR(n, v, l, render3d.OpticalEvalInput{
		BaseColor:      math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.2},
		Metallic:       0,
		Roughness:      0.35,
		IOR:            1.5,
		SpecularFactor: 0.0,
		SpecularColor:  white,
	})
	wantMatte := math3d.Vec3{X: 0.6 / math.Pi, Y: 0.4 / math.Pi, Z: 0.2 / math.Pi}
	if !(matteBRDF.Sub(wantMatte).Len() <= 1e-5) {
		t.Fatalf("matte (SpecularFactor=0) BRDF = %v, want pure Lambertian %v", matteBRDF, wantMatte)
	}

	// 3. Iridescence (Belcour & Barla 2017): thickness 0 identity + spectral shift across thickness & angle.
	baseF0 := math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}
	if got := render3d.EvalIridescence(1.0, 1.3, 0.8, 0.0, baseF0); got != baseF0 {
		t.Fatalf("EvalIridescence(thickness=0) = %v, want baseF0 %v", got, baseF0)
	}
	ir150 := render3d.EvalIridescence(1.0, 1.6, 0.9, 150, math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8})
	ir320 := render3d.EvalIridescence(1.0, 1.6, 0.9, 320, math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8})
	irGrazing := render3d.EvalIridescence(1.0, 1.6, 0.3, 320, math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8})
	if !(ir150.Sub(ir320).Len() >= 0.1) {
		t.Fatalf("expected strong spectral shift between 150nm (%v) and 320nm (%v)", ir150, ir320)
	}
	if !(ir320.Sub(irGrazing).Len() >= 0.05) {
		t.Fatalf("expected measurable angular shift between cosTheta=0.9 (%v) and cosTheta=0.3 (%v)", ir320, irGrazing)
	}

	// 4. Chromatic dispersion IOR spread.
	r0, g0, b0 := render3d.DispersionIORs(1.5, 0)
	if r0 != 1.5 || g0 != 1.5 || b0 != 1.5 {
		t.Fatalf("DispersionIORs(1.5, 0) = (%v, %v, %v), want all 1.5", r0, g0, b0)
	}
	rD, gD, bD := render3d.DispersionIORs(1.6, 4.0)
	wantHalf := float32((1.6 - 1.0) * 0.025 * 4.0)
	if !(math.Abs(float64(rD-(1.6-wantHalf))) <= 1e-5) || !(math.Abs(float64(gD-1.6)) <= 1e-5) || !(math.Abs(float64(bD-(1.6+wantHalf))) <= 1e-5) {
		t.Fatalf("DispersionIORs(1.6, 4.0) = (%v, %v, %v), want (%v, 1.6, %v)", rD, gD, bD, 1.6-wantHalf, 1.6+wantHalf)
	}
	rClamp, _, _ := render3d.DispersionIORs(1.05, 100.0)
	if rClamp != 1.0 {
		t.Fatalf("DispersionIORs red clamp = %v, want 1.0", rClamp)
	}

	// 5. Screen-space refraction UV offset.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	vp := cam.ViewProj()
	if off := render3d.RefractionUVOffset(math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, 1.5, 0.5, vp); !(off.Len() <= 1e-5) {
		t.Fatalf("head-on refraction offset = %v, want ~0", off)
	}
	tiltedN := math3d.Vec3{X: 0.6, Y: 0, Z: 0.8}.Norm()
	off15 := render3d.RefractionUVOffset(math3d.Vec3Zero(), tiltedN, math3d.Vec3{Z: 1}, 1.5, 0.5, vp)
	off20 := render3d.RefractionUVOffset(math3d.Vec3Zero(), tiltedN, math3d.Vec3{Z: 1}, 2.0, 0.5, vp)
	if !(math.Abs(float64(off15.X)) >= 0.02) {
		t.Fatalf("tilted IOR 1.5 refraction offset = %v, want non-trivial X shift", off15)
	}
	if !(math.Abs(float64(off20.X)) > math.Abs(float64(off15.X))) {
		t.Fatalf("higher IOR offset %v should exceed lower IOR offset %v", off20, off15)
	}
}

func renderOpticalQuadOffscreen(
	t *testing.T,
	size int,
	mesh render3d.Mesh,
	mat render3d.Material,
	rig render3d.LightRig,
	bgImg *image.NRGBA,
	camPos math3d.Vec3,
	colorFmt gpu.TextureFormat,
	linearOutput bool,
) (*image.RGBA, *scene3d.Camera) {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	optDefs, err := render3d.NewOpticalMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Label: "opt-defs"})
	if err != nil {
		t.Fatalf("NewOpticalMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = optDefs.Close() })

	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "opt-light"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })

	var tb *render3d.TransmissionBackground
	var transLayout *gpu.BindGroupLayout
	if bgImg != nil {
		tb, err = render3d.NewTransmissionBackground(nil, dev, render3d.TransmissionBackgroundOptions{Label: "opt-tb", SRGB: false})
		if err != nil {
			t.Fatalf("NewTransmissionBackground: %v", err)
		}
		t.Cleanup(func() { _ = tb.Close() })
		bgTex, err := render3d.UploadTexture(nil, dev, bgImg, render3d.TextureUpload{Label: "opt-bg", SRGB: false})
		if err != nil {
			t.Fatalf("UploadTexture bg: %v", err)
		}
		t.Cleanup(func() { _ = bgTex.Close() })
		if err := tb.SetTexture(dev, bgTex.Texture(), false); err != nil {
			t.Fatalf("tb.SetTexture: %v", err)
		}
		transLayout = tb.Layout()
	}

	gpuMesh, err := render3d.UploadMesh(nil, dev, mesh, render3d.MeshUpload{Label: "opt-mesh"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })

	gpuMat, err := render3d.NewGPUOpticalMaterial(nil, dev, optDefs, mat, render3d.MaterialUpload{Label: "opt-mat"})
	if err != nil {
		t.Fatalf("NewGPUOpticalMaterial: %v", err)
	}
	t.Cleanup(func() { _ = gpuMat.Close() })

	pipe, err := render3d.NewOpticalMaterialPipeline(nil, dev, camBuf.Layout(), optDefs.Layout(), render3d.OpticalMaterialPipelineOptions{
		ColorFormat:        colorFmt,
		DepthFormat:        gpu.FormatDepth24Plus,
		AlphaMode:          mat.AlphaMode,
		DoubleSided:        mat.DoubleSided,
		LightLayout:        lightBuf.Layout(),
		TransmissionLayout: transLayout,
		LinearOutput:       linearOutput,
	})
	if err != nil {
		t.Fatalf("NewOpticalMaterialPipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	cam := scene3d.NewPerspectiveCamera(camPos, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	var rt *gpu.RenderTarget
	if colorFmt != gpu.FormatUndefined && colorFmt != dev.SurfaceFormat() {
		rt, err = dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "opt-rt",
			Width:       uint32(size),
			Height:      uint32(size),
			ColorFormat: colorFmt,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget: %v", err)
		}
		t.Cleanup(func() { _ = rt.Close() })
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    rt.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      rt.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1,
			},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		gpuMat.Bind(pass)
		pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
		if tb != nil {
			tb.Bind(pass)
		}
		gpuMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return readTextureRGBA(t, dev, rt.Color), cam
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	gpuMat.Bind(pass)
	pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
	if tb != nil {
		tb.Bind(pass)
	}
	gpuMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return sr.Image(), cam
}

func TestOpticalVolumeBeerLambertAndRefractionGPU(t *testing.T) {
	const size = 64
	quad := opticalTiltedQuadMesh(1.9, 0)
	camPos := math3d.Vec3{Z: 2.2}
	rig := render3d.LightRig{}
	whiteBG := extMatSolidNRGBA(size, size, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	// Case 1: Thin glass (ThicknessFactor=0) vs Thick emerald Beer-Lambert glass vs Infinite attenuation distance.
	baseGlass := func(vol *render3d.VolumeFeature) render3d.Material {
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{1, 1, 1, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 0.05
		m.TransmissionFactor = 1.0
		m.IOR = 1.5
		m.Features.Volume = vol
		return m
	}

	thinVol := render3d.DefaultVolumeFeature()
	thinVol.ThicknessFactor = 0
	thinMat := baseGlass(&thinVol)
	thinImg, cam := renderOpticalQuadOffscreen(t, size, quad, thinMat, rig, whiteBG, camPos, gpu.FormatUndefined, false)
	thinPx := thinImg.RGBAAt(size/2, size/2)

	thickVol := render3d.VolumeFeature{
		ThicknessFactor:     2.0,
		AttenuationDistance: 1.0,
		AttenuationColor:    [3]float32{0.2, 0.9, 0.3},
		IOR:                 1.5,
	}
	thickMat := baseGlass(&thickVol)
	thickImg, _ := renderOpticalQuadOffscreen(t, size, quad, thickMat, rig, whiteBG, camPos, gpu.FormatUndefined, false)
	thickPx := thickImg.RGBAAt(size/2, size/2)

	infVol := render3d.VolumeFeature{
		ThicknessFactor:     2.0,
		AttenuationDistance: float32(math.Inf(1)),
		AttenuationColor:    [3]float32{0.2, 0.9, 0.3},
		IOR:                 1.5,
	}
	infMat := baseGlass(&infVol)
	infImg, _ := renderOpticalQuadOffscreen(t, size, quad, infMat, rig, whiteBG, camPos, gpu.FormatUndefined, false)
	infPx := infImg.RGBAAt(size/2, size/2)

	for _, tc := range []struct {
		name string
		mat  render3d.Material
		got  color.RGBA
	}{
		{"thin", thinMat, thinPx},
		{"thick-emerald", thickMat, thickPx},
		{"infinite-dist", infMat, infPx},
	} {
		cpu := render3d.EvaluateOpticalMaterial(tc.mat, render3d.OpticalMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Normal:          math3d.Vec3{Z: 1},
				ViewDir:         math3d.Vec3{Z: 1},
				FrontFacing:     true,
				BackgroundColor: [3]float32{1, 1, 1},
			},
			WorldPos: math3d.Vec3Zero(),
			ViewProj: cam.ViewProj(),
			ScreenUV: math3d.Vec2{X: 0.5, Y: 0.5},
			LightRig: &rig,
		})
		want := color.RGBA{
			R: opticalClampByte(cpu.SRGB.X),
			G: opticalClampByte(cpu.SRGB.Y),
			B: opticalClampByte(cpu.SRGB.Z),
			A: 255,
		}
		if extMatAbsDiffU8(tc.got.R, want.R) > 3 || extMatAbsDiffU8(tc.got.G, want.G) > 3 || extMatAbsDiffU8(tc.got.B, want.B) > 3 {
			t.Errorf("%s: GPU pixel %v != CPU reference %v (tol 3)", tc.name, tc.got, want)
		}
	}

	if thickPx.G <= thickPx.R+80 || thickPx.G <= thickPx.B+50 {
		t.Errorf("thick emerald glass pixel %v should strongly transmit green over red/blue", thickPx)
	}
	if extMatAbsDiffU8(infPx.R, thinPx.R) > 2 || extMatAbsDiffU8(infPx.G, thinPx.G) > 2 || extMatAbsDiffU8(infPx.B, thinPx.B) > 2 {
		t.Errorf("infinite attenuationDistance pixel %v should match thin glass %v", infPx, thinPx)
	}

	// Case 2: ThicknessTexture modulation (left half G=0 unabsorbed, right half G=255 strongly absorbed).
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	thickTexImg := opticalHalfSplitImage(16, 16, color.NRGBA{R: 0, G: 0, B: 0, A: 255}, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
	thickTex, err := render3d.UploadTexture(nil, dev, thickTexImg, render3d.TextureUpload{Label: "thick-map", SRGB: false})
	if err != nil {
		t.Fatalf("UploadTexture thickness: %v", err)
	}
	t.Cleanup(func() { _ = thickTex.Close() })
	nearSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerOptions{
		MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest,
		AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge,
	})
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	t.Cleanup(func() { _ = nearSamp.Close() })

	camBuf, _ := render3d.NewCameraBuffer(nil, dev)
	t.Cleanup(func() { _ = camBuf.Close() })
	optDefs, _ := render3d.NewOpticalMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	t.Cleanup(func() { _ = optDefs.Close() })
	lightBuf, _ := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	t.Cleanup(func() { _ = lightBuf.Close() })
	tb, _ := render3d.NewTransmissionBackground(nil, dev, render3d.TransmissionBackgroundOptions{})
	t.Cleanup(func() { _ = tb.Close() })
	bgTex, _ := render3d.UploadTexture(nil, dev, whiteBG, render3d.TextureUpload{SRGB: false})
	t.Cleanup(func() { _ = bgTex.Close() })
	_ = tb.SetTexture(dev, bgTex.Texture(), false)
	gpuMesh, _ := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{})
	t.Cleanup(func() { _ = gpuMesh.Close() })
	texVol := render3d.VolumeFeature{
		ThicknessFactor:     2.0,
		ThicknessTexture:    thickTex,
		ThicknessSampler:    nearSamp,
		AttenuationDistance: 1.0,
		AttenuationColor:    [3]float32{0.1, 0.9, 0.2},
		IOR:                 1.5,
	}
	texMat := baseGlass(&texVol)
	gpuMat, err := render3d.NewGPUOpticalMaterial(nil, dev, optDefs, texMat, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUOpticalMaterial(thicknessTex): %v", err)
	}
	t.Cleanup(func() { _ = gpuMat.Close() })
	pipe, err := render3d.NewOpticalMaterialPipeline(nil, dev, camBuf.Layout(), optDefs.Layout(), render3d.OpticalMaterialPipelineOptions{
		DepthFormat:        gpu.FormatDepth24Plus,
		LightLayout:        lightBuf.Layout(),
		TransmissionLayout: tb.Layout(),
	})
	if err != nil {
		t.Fatalf("NewOpticalMaterialPipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	camBuf.WriteCamera(cam)
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	gpuMat.Bind(pass)
	pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
	tb.Bind(pass)
	gpuMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	texOut := sr.Image()
	leftPx := texOut.RGBAAt(size/4, size/2)
	rightPx := texOut.RGBAAt(3*size/4, size/2)
	if leftPx.R < 200 || rightPx.R > 90 || rightPx.G < 180 {
		t.Errorf("ThicknessTexture failed: left(G=0)=%v want ~white, right(G=1)=%v want emerald", leftPx, rightPx)
	}

	// Case 3: Screen-space IOR refraction UV offset on tilted pane over split black/white background.
	tiltedQuad := opticalTiltedQuadMesh(2.4, math3d.DegToRad(35))
	splitBG := opticalHalfSplitImage(size, size, color.NRGBA{R: 0, G: 0, B: 0, A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	refractVol := render3d.VolumeFeature{
		ThicknessFactor:     0.8,
		AttenuationDistance: float32(math.Inf(1)),
		AttenuationColor:    [3]float32{1, 1, 1},
		IOR:                 1.8,
	}
	noRefractVol := render3d.DefaultVolumeFeature()
	noRefractVol.ThicknessFactor = 0
	noRefractImg, _ := renderOpticalQuadOffscreen(t, size, tiltedQuad, baseGlass(&noRefractVol), rig, splitBG, camPos, gpu.FormatUndefined, false)
	refractImg, _ := renderOpticalQuadOffscreen(t, size, tiltedQuad, baseGlass(&refractVol), rig, splitBG, camPos, gpu.FormatUndefined, false)

	// Measure the X column where brightness crosses 50% at row size/2; refraction must shift the split boundary.
	findBoundary := func(img *image.RGBA) int {
		for x := 8; x < size-8; x++ {
			if img.RGBAAt(x, size/2).R > 128 {
				return x
			}
		}
		return -1
	}
	b0 := findBoundary(noRefractImg)
	b1 := findBoundary(refractImg)
	if b0 < 0 || b1 < 0 || b0 == b1 {
		t.Errorf("expected IOR refraction to shift split background boundary: thin=%d refracted=%d", b0, b1)
	}
}

func TestOpticalSpecularGPU(t *testing.T) {
	const size = 48
	quad := opticalTiltedQuadMesh(1.9, 0)
	camPos := math3d.Vec3{X: 0, Y: 0.6, Z: 2.0}
	// Light positioned near mirror reflection direction so specular highlight is prominent at quad center.
	rig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0.6, Z: -2.0}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}

	makeMat := func(ior float32, sf float32, sc [3]float32) render3d.Material {
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{0.2, 0.2, 0.2, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 0.25
		m.IOR = ior
		m.Features.Specular = &render3d.SpecularFeature{
			SpecularFactor:      sf,
			SpecularColorFactor: sc,
		}
		return m
	}

	matteMat := makeMat(1.5, 0.0, [3]float32{1, 1, 1})
	fullMat := makeMat(1.5, 1.0, [3]float32{1, 1, 1})
	redSpecMat := makeMat(2.4, 1.0, [3]float32{1.0, 0.05, 0.05})

	matteImg, cam := renderOpticalQuadOffscreen(t, size, quad, matteMat, rig, nil, camPos, gpu.FormatUndefined, false)
	fullImg, _ := renderOpticalQuadOffscreen(t, size, quad, fullMat, rig, nil, camPos, gpu.FormatUndefined, false)
	redImg, _ := renderOpticalQuadOffscreen(t, size, quad, redSpecMat, rig, nil, camPos, gpu.FormatUndefined, false)

	mattePx := matteImg.RGBAAt(size/2, size/2)
	fullPx := fullImg.RGBAAt(size/2, size/2)
	redPx := redImg.RGBAAt(size/2, size/2)

	vDir := camPos.Norm()
	for _, tc := range []struct {
		name string
		mat  render3d.Material
		got  color.RGBA
	}{
		{"matte", matteMat, mattePx},
		{"full", fullMat, fullPx},
		{"red-tinted", redSpecMat, redPx},
	} {
		cpu := render3d.EvaluateOpticalMaterial(tc.mat, render3d.OpticalMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Normal:      math3d.Vec3{Z: 1},
				ViewDir:     vDir,
				FrontFacing: true,
			},
			WorldPos: math3d.Vec3Zero(),
			ViewProj: cam.ViewProj(),
			LightRig: &rig,
		})
		want := color.RGBA{
			R: opticalClampByte(cpu.SRGB.X),
			G: opticalClampByte(cpu.SRGB.Y),
			B: opticalClampByte(cpu.SRGB.Z),
			A: 255,
		}
		if extMatAbsDiffU8(tc.got.R, want.R) > 3 || extMatAbsDiffU8(tc.got.G, want.G) > 3 || extMatAbsDiffU8(tc.got.B, want.B) > 3 {
			t.Errorf("%s: GPU pixel %v != CPU reference %v (tol 3)", tc.name, tc.got, want)
		}
	}

	if fullPx.R <= mattePx.R+25 {
		t.Errorf("full specular %v should be noticeably brighter than matte %v", fullPx, mattePx)
	}
	if redPx.R <= redPx.G+50 || redPx.R <= redPx.B+50 {
		t.Errorf("red-tinted dielectric specular %v should have strong red highlight over G/B", redPx)
	}
}

func TestOpticalIridescenceGPU(t *testing.T) {
	const size = 48
	quad := opticalTiltedQuadMesh(2.0, 0)
	// Test across thicknesses 150nm, 280nm, 380nm and two view angles (near head-on vs oblique).
	cases := []struct {
		name      string
		thickness float32
		camPos    math3d.Vec3
	}{
		{"150nm-headon", 150, math3d.Vec3{X: 0, Y: 0.3, Z: 2.2}},
		{"280nm-headon", 280, math3d.Vec3{X: 0, Y: 0.3, Z: 2.2}},
		{"380nm-headon", 380, math3d.Vec3{X: 0, Y: 0.3, Z: 2.2}},
		{"320nm-oblique", 320, math3d.Vec3{X: 0, Y: 1.5, Z: 1.2}},
	}

	var results []color.RGBA
	for _, tc := range cases {
		// Place directional light at mirror reflection of camera so specular term dominates and exposes thin-film interference.
		lDir := math3d.Vec3{X: -tc.camPos.X, Y: -tc.camPos.Y, Z: tc.camPos.Z}.Norm()
		rig := render3d.LightRig{
			Directional: []render3d.DirectionalLight{{
				Direction: lDir.Scale(-1),
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 0.45,
			}},
		}
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{0.85, 0.85, 0.85, 1}
		m.MetallicFactor = 1.0
		m.RoughnessFactor = 0.55
		m.Features.Iridescence = &render3d.IridescenceFeature{
			IridescenceFactor:       1.0,
			IridescenceIOR:          1.6,
			IridescenceThicknessMin: tc.thickness,
			IridescenceThicknessMax: tc.thickness,
		}
		img, cam := renderOpticalQuadOffscreen(t, size, quad, m, rig, nil, tc.camPos, gpu.FormatUndefined, false)
		got := img.RGBAAt(size/2, size/2)
		results = append(results, got)

		cpu := render3d.EvaluateOpticalMaterial(m, render3d.OpticalMaterialEvalInput{
			MaterialEvalInput: render3d.MaterialEvalInput{
				Normal:      math3d.Vec3{Z: 1},
				ViewDir:     tc.camPos.Norm(),
				FrontFacing: true,
			},
			WorldPos: math3d.Vec3Zero(),
			ViewProj: cam.ViewProj(),
			LightRig: &rig,
		})
		want := color.RGBA{
			R: opticalClampByte(cpu.SRGB.X),
			G: opticalClampByte(cpu.SRGB.Y),
			B: opticalClampByte(cpu.SRGB.Z),
			A: 255,
		}
		if extMatAbsDiffU8(got.R, want.R) > 4 || extMatAbsDiffU8(got.G, want.G) > 4 || extMatAbsDiffU8(got.B, want.B) > 4 {
			t.Errorf("%s: GPU pixel %v != CPU Belcour-Barla reference %v (tol 4)", tc.name, got, want)
		}
	}

	// Verify spectral hue shift across thicknesses (280nm cool blue-dominant vs 380nm warm red-dominant, and overall shift >= 20).
	diff150_280 := extMatAbsDiffU8(results[0].R, results[1].R) + extMatAbsDiffU8(results[0].G, results[1].G) + extMatAbsDiffU8(results[0].B, results[1].B)
	diff280_380 := extMatAbsDiffU8(results[1].R, results[2].R) + extMatAbsDiffU8(results[1].G, results[2].G) + extMatAbsDiffU8(results[1].B, results[2].B)
	if diff150_280 < 20 || diff280_380 < 25 {
		t.Errorf("iridescence should produce strong spectral shift across 150nm/280nm/380nm: got %v, %v, %v", results[0], results[1], results[2])
	}
	if results[1].B <= results[1].R+15 || results[2].R <= results[2].B+10 {
		t.Errorf("expected blue-to-red hue reversal between 280nm (%v) and 380nm (%v)", results[1], results[2])
	}
}

func TestOpticalChromaticDispersionGPU(t *testing.T) {
	const size = 64
	tiltedQuad := opticalTiltedQuadMesh(2.4, math3d.DegToRad(35))
	camPos := math3d.Vec3{Z: 2.2}
	rig := render3d.LightRig{}
	splitBG := opticalHalfSplitImage(size, size, color.NRGBA{R: 0, G: 0, B: 0, A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	makePrism := func(dispersion float32) render3d.Material {
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{1, 1, 1, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 0.05
		m.TransmissionFactor = 1.0
		m.IOR = 1.8
		m.Features.Volume = &render3d.VolumeFeature{
			ThicknessFactor:     0.8,
			AttenuationDistance: float32(math.Inf(1)),
			AttenuationColor:    [3]float32{1, 1, 1},
			IOR:                 1.8,
		}
		if dispersion > 0 {
			m.Features.Dispersion = &render3d.DispersionFeature{Dispersion: dispersion}
		}
		return m
	}

	noDispImg, _ := renderOpticalQuadOffscreen(t, size, tiltedQuad, makePrism(0), rig, splitBG, camPos, gpu.FormatUndefined, false)
	dispImg, _ := renderOpticalQuadOffscreen(t, size, tiltedQuad, makePrism(6.0), rig, splitBG, camPos, gpu.FormatUndefined, false)

	maxChromaNoDisp := 0
	maxChromaDisp := 0
	for x := 8; x < size-8; x++ {
		p0 := noDispImg.RGBAAt(x, size/2)
		c0 := max(extMatAbsDiffU8(p0.R, p0.G), extMatAbsDiffU8(p0.G, p0.B), extMatAbsDiffU8(p0.R, p0.B))
		if c0 > maxChromaNoDisp {
			maxChromaNoDisp = c0
		}
		p1 := dispImg.RGBAAt(x, size/2)
		c1 := max(extMatAbsDiffU8(p1.R, p1.G), extMatAbsDiffU8(p1.G, p1.B), extMatAbsDiffU8(p1.R, p1.B))
		if c1 > maxChromaDisp {
			maxChromaDisp = c1
		}
	}
	if maxChromaNoDisp > 2 {
		t.Errorf("Dispersion=0 should remain achromatic across the step edge, max RGB spread = %d", maxChromaNoDisp)
	}
	if maxChromaDisp < 60 {
		t.Errorf("Dispersion=6.0 should produce a visible RGB chromatic fringe across the refracted step edge, max RGB spread = %d", maxChromaDisp)
	}
}

func TestOpticalMaterialPipelineLifecycleAndSingleGamma(t *testing.T) {
	// 1. Single-gamma check: rendering to FormatRGBA8UnormSRGB must match FormatRGBA8Unorm (no double-gamma).
	const size = 32
	quad := opticalTiltedQuadMesh(1.9, 0)
	camPos := math3d.Vec3{Z: 2.2}
	rig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1.5,
		}},
	}
	m := render3d.DefaultMaterial()
	m.BaseColorFactor = [4]float32{0.5, 0.3, 0.2, 1}
	m.MetallicFactor = 0
	m.RoughnessFactor = 0.5
	m.Features.Specular = &render3d.SpecularFeature{
		SpecularFactor:      0.8,
		SpecularColorFactor: [3]float32{1, 0.9, 0.8},
	}

	unormImg, _ := renderOpticalQuadOffscreen(t, size, quad, m, rig, nil, camPos, gpu.FormatRGBA8Unorm, false)
	srgbImg, _ := renderOpticalQuadOffscreen(t, size, quad, m, rig, nil, camPos, gpu.FormatRGBA8UnormSRGB, false)
	uPx := unormImg.RGBAAt(size/2, size/2)
	sPx := srgbImg.RGBAAt(size/2, size/2)
	if extMatAbsDiffU8(uPx.R, sPx.R) > 3 || extMatAbsDiffU8(uPx.G, sPx.G) > 3 || extMatAbsDiffU8(uPx.B, sPx.B) > 3 {
		t.Errorf("single-gamma mismatch: RGBA8Unorm=%v vs RGBA8UnormSRGB=%v", uPx, sPx)
	}

	// 2. Live headless nsgotest.Start lifecycle with Retained: true, scope disposal, and Update.
	var (
		activeDev *gpu.Device
		camBuf    *render3d.CameraBuffer
		optDefs   *render3d.OpticalMaterialDefaults
		lightBuf  *render3d.GPULightBuffer
		gpuMesh   *render3d.GPUMesh
		gpuMat    *render3d.GPUOpticalMaterial
		pipe      *gpu.Pipeline
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "optical-viewport",
			Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				activeDev = dev
				var err error
				camBuf, err = render3d.NewCameraBuffer(cx, dev)
				if err != nil {
					t.Fatalf("NewCameraBuffer: %v", err)
				}
				if optDefs == nil {
					optDefs, err = render3d.NewOpticalMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Label: "nsgotest-opt", Retained: true})
					if err != nil {
						t.Fatalf("NewOpticalMaterialDefaults: %v", err)
					}
				}
				if lightBuf == nil {
					lightBuf, err = render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{Label: "nsgotest-light", Retained: true})
					if err != nil {
						t.Fatalf("NewLightBuffer: %v", err)
					}
				}
				if gpuMesh == nil {
					gpuMesh, err = render3d.UploadMesh(cx, dev, quad, render3d.MeshUpload{Label: "nsgotest-quad", Retained: true})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
				}
				if gpuMat == nil {
					gpuMat, err = render3d.NewGPUOpticalMaterial(cx, dev, optDefs, m, render3d.MaterialUpload{Label: "nsgotest-mat", Retained: true})
					if err != nil {
						t.Fatalf("NewGPUOpticalMaterial: %v", err)
					}
				}
				pipe, err = render3d.NewOpticalMaterialPipeline(cx, dev, camBuf.Layout(), optDefs.Layout(), render3d.OpticalMaterialPipelineOptions{
					DepthFormat: gpu.FormatDepth24Plus,
					LightLayout: lightBuf.Layout(),
					Retained:    true,
				})
				if err != nil {
					t.Fatalf("NewOpticalMaterialPipeline: %v", err)
				}
				cam := scene3d.NewPerspectiveCamera(camPos, math3d.DegToRad(45), 1, 0.1, 20)
				cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
				camBuf.WriteCamera(cam)
			},
			OnFrame: func(frame *gpu.Frame) {
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x000000))
				pass.ClearDepth(1)
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				gpuMat.Bind(pass)
				pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
				gpuMesh.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)
	pxBeforeImg, err := app.GPUReadPixels("id:optical-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	pxBefore := pxBeforeImg.RGBAAt(size/2, size/2)
	if pxBefore.R < 50 {
		t.Fatalf("expected lit optical quad in nsgotest, got %v", pxBefore)
	}

	// Update optical material in place without rebuilding bind group.
	m2 := m
	m2.Features.Iridescence = &render3d.IridescenceFeature{
		IridescenceFactor:       1.0,
		IridescenceIOR:          1.4,
		IridescenceThicknessMin: 260,
		IridescenceThicknessMax: 260,
	}
	if err := gpuMat.Update(activeDev, m2); err != nil {
		t.Fatalf("GPUOpticalMaterial.Update: %v", err)
	}
	app.Advance(16 * time.Millisecond)
	pxAfterImg, err := app.GPUReadPixels("id:optical-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels after Update: %v", err)
	}
	pxAfter := pxAfterImg.RGBAAt(size/2, size/2)
	if pxAfter == pxBefore {
		t.Errorf("Update with iridescence did not change rendered pixel: before=%v after=%v", pxBefore, pxAfter)
	}
}

func TestOpticalGuardsDisposedScopeLostDeviceAndNilReceivers(t *testing.T) {
	// 1. Nil OpticalMaterialDefaults receiver guards.
	var nilDefs *render3d.OpticalMaterialDefaults
	if nilDefs.Layout() != nil || nilDefs.Base() != nil ||
		nilDefs.WhiteSRGB() != nil || nilDefs.WhiteLinear() != nil ||
		nilDefs.FlatNormal() != nil || nilDefs.Black() != nil ||
		nilDefs.Sampler() != nil || nilDefs.ByteSize() != 0 ||
		nilDefs.Valid() || nilDefs.Close() != nil {
		t.Fatal("nil OpticalMaterialDefaults accessors returned unexpected non-zero values")
	}

	// 2. Disposed scope and lost device rejected by all optical constructors and Update.
	const size = 32
	var (
		lostDev   *gpu.Device
		lostDefs  *render3d.OpticalMaterialDefaults
		lostCam   *render3d.CameraBuffer
		lostMat   *render3d.GPUOpticalMaterial
		deadScope *core.Scope
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		deadScope = cx.Child()
		deadScope.Dispose()
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "optical-lost-viewport",
			Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(d *gpu.Device) {
				lostDev = d
				var err error
				lostCam, err = render3d.NewCameraBuffer(cx, d)
				if err != nil {
					t.Fatalf("NewCameraBuffer: %v", err)
				}
				lostDefs, err = render3d.NewOpticalMaterialDefaults(cx, d, render3d.MaterialDefaultsOptions{Label: "lost-defs", Retained: true})
				if err != nil {
					t.Fatalf("NewOpticalMaterialDefaults: %v", err)
				}
				lostMat, err = render3d.NewGPUOpticalMaterial(cx, d, lostDefs, render3d.DefaultMaterial(), render3d.MaterialUpload{Label: "lost-mat", Retained: true})
				if err != nil {
					t.Fatalf("NewGPUOpticalMaterial: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x000000))
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)

	if _, err := render3d.OpticalMaterialBindGroupLayout(deadScope, lostDev); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Errorf("OpticalMaterialBindGroupLayout(disposed) = %v, want ErrInvalidMaterial", err)
	}
	if _, err := render3d.NewOpticalMaterialDefaults(deadScope, lostDev, render3d.MaterialDefaultsOptions{}); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Errorf("NewOpticalMaterialDefaults(disposed) = %v, want ErrInvalidMaterial", err)
	}
	if _, err := render3d.NewGPUOpticalMaterial(deadScope, lostDev, lostDefs, render3d.DefaultMaterial(), render3d.MaterialUpload{}); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Errorf("NewGPUOpticalMaterial(disposed) = %v, want ErrInvalidMaterial", err)
	}
	if _, err := render3d.NewOpticalMaterialPipeline(deadScope, lostDev, lostCam.Layout(), lostDefs.Layout(), render3d.OpticalMaterialPipelineOptions{}); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Errorf("NewOpticalMaterialPipeline(disposed) = %v, want ErrInvalidMaterial", err)
	}

	app.TriggerGPUDeviceLost("id:optical-lost-viewport", nsgotest.GPULostContextLost, "simulated loss")

	checkDeviceLost := func(name string, err error) {
		t.Helper()
		var ge gpu.Error
		if !errors.As(err, &ge) || ge.Code != gpu.ErrDeviceLost {
			t.Errorf("%s on lost device = %v, want gpu.ErrDeviceLost", name, err)
		}
	}
	var err error
	_, err = render3d.OpticalMaterialBindGroupLayout(nil, lostDev)
	checkDeviceLost("OpticalMaterialBindGroupLayout", err)
	_, err = render3d.NewOpticalMaterialDefaults(nil, lostDev, render3d.MaterialDefaultsOptions{})
	checkDeviceLost("NewOpticalMaterialDefaults", err)
	_, err = render3d.NewGPUOpticalMaterial(nil, lostDev, lostDefs, render3d.DefaultMaterial(), render3d.MaterialUpload{})
	checkDeviceLost("NewGPUOpticalMaterial", err)
	_, err = render3d.NewOpticalMaterialPipeline(nil, lostDev, lostCam.Layout(), lostDefs.Layout(), render3d.OpticalMaterialPipelineOptions{})
	checkDeviceLost("NewOpticalMaterialPipeline", err)
	checkDeviceLost("GPUOpticalMaterial.Update", lostMat.Update(lostDev, render3d.DefaultMaterial()))
}

func TestOpticalNumericalEdgeCasesCPUAndGPU(t *testing.T) {
	// 1. Beer-Lambert pure color filter (0, 1, 0) at small thickness must have zero red/blue leakage.
	pureGreen := math3d.Vec3{X: 0, Y: 1, Z: 0}
	gotSmall := render3d.BeerLambertAttenuation(pureGreen, 1.0, 0.01)
	if gotSmall.X != 0 || gotSmall.Z != 0 || !(math.Abs(float64(gotSmall.Y-1.0)) <= 1e-6) {
		t.Fatalf("BeerLambertAttenuation((0,1,0), 1, 0.01) = %v, want exact (0, 1, 0)", gotSmall)
	}

	// 2. Huge thickness / attenuationDistance must clamp exponent without pow(1.0, +Inf) NaN.
	gotHuge := render3d.BeerLambertAttenuation(pureGreen, 1e-30, 1e30)
	if math.IsNaN(float64(gotHuge.X)) || math.IsNaN(float64(gotHuge.Y)) || math.IsNaN(float64(gotHuge.Z)) ||
		gotHuge.X != 0 || gotHuge.Z != 0 || !(math.Abs(float64(gotHuge.Y-1.0)) <= 1e-5) {
		t.Fatalf("BeerLambertAttenuation((0,1,0), 1e-30, 1e30) = %v, want finite (0, 1, 0)", gotHuge)
	}

	// 3. Huge thin-film thickness (opd >> 1e5 nm) must not produce cos(+Inf) NaN.
	gotIrid := render3d.EvalIridescence(1.0, 1.5, 0.8, 1e30, math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5})
	if math.IsNaN(float64(gotIrid.X)) || math.IsNaN(float64(gotIrid.Y)) || math.IsNaN(float64(gotIrid.Z)) ||
		math.IsInf(float64(gotIrid.X), 0) || math.IsInf(float64(gotIrid.Y), 0) || math.IsInf(float64(gotIrid.Z), 0) {
		t.Fatalf("EvalIridescence(1e30 nm) = %v, want finite reflectance", gotIrid)
	}

	// 4. NaN viewProj in RefractionUVOffset must return (0, 0), not NaN.
	var nanMat math3d.Mat4
	nanMat[0] = float32(math.NaN())
	nanMat[15] = float32(math.NaN())
	off := render3d.RefractionUVOffset(math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3}, math3d.Vec3{X: 0.5, Y: 0, Z: 0.86}.Norm(), math3d.Vec3{Z: 1}, 1.5, 0.5, nanMat)
	if off != (math3d.Vec2{}) {
		t.Fatalf("RefractionUVOffset(NaN viewProj) = %v, want (0, 0)", off)
	}

	// 5. GPU verification of pure (0, 1, 0) filter at small thickness and huge exponent.
	const size = 32
	quad := opticalTiltedQuadMesh(1.9, 0)
	camPos := math3d.Vec3{Z: 2.2}
	rig := render3d.LightRig{}
	whiteBG := extMatSolidNRGBA(size, size, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	for _, tc := range []struct {
		name      string
		thickness float32
		dist      float32
	}{
		{"small-thickness-pure-filter", 0.01, 1.0},
		{"huge-exponent-no-nan", 1e30, 1e-30},
	} {
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{1, 1, 1, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 0.05
		m.TransmissionFactor = 1.0
		m.IOR = 1.5
		m.Features.Volume = &render3d.VolumeFeature{
			ThicknessFactor:     tc.thickness,
			AttenuationDistance: tc.dist,
			AttenuationColor:    [3]float32{0, 1, 0},
			IOR:                 1.5,
		}
		img, _ := renderOpticalQuadOffscreen(t, size, quad, m, rig, whiteBG, camPos, gpu.FormatUndefined, false)
		px := img.RGBAAt(size/2, size/2)
		if px.R > 2 || px.B > 2 || px.G < 200 {
			t.Errorf("%s: GPU pixel = %v, want pure green (R<=2, G>=200, B<=2)", tc.name, px)
		}
	}
}

func TestOpticalRemainingTextureSlotsAndReversedZGPU(t *testing.T) {
	const size = 64
	quad := opticalTiltedQuadMesh(1.9, 0)

	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	optDefs, err := render3d.NewOpticalMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Label: "slots-defs"})
	if err != nil {
		t.Fatalf("NewOpticalMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = optDefs.Close() })
	gpuMesh, err := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{Label: "slots-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })
	nearSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerOptions{
		MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest,
		AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge,
	})
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	t.Cleanup(func() { _ = nearSamp.Close() })

	renderWithMat := func(m render3d.Material, rig render3d.LightRig, camPos math3d.Vec3, reversedZ bool) *image.RGBA {
		t.Helper()
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer func() { _ = lightBuf.Close() }()
		gpuMat, err := render3d.NewGPUOpticalMaterial(nil, dev, optDefs, m, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUOpticalMaterial: %v", err)
		}
		defer func() { _ = gpuMat.Close() }()
		pipe, err := render3d.NewOpticalMaterialPipeline(nil, dev, camBuf.Layout(), optDefs.Layout(), render3d.OpticalMaterialPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
			LightLayout: lightBuf.Layout(),
			ReversedZ:   reversedZ,
		})
		if err != nil {
			t.Fatalf("NewOpticalMaterialPipeline: %v", err)
		}
		defer func() { _ = pipe.Close() }()

		cam := scene3d.NewPerspectiveCamera(camPos, math3d.DegToRad(45), 1, 0.1, 20)
		if reversedZ {
			cam.Projection = scene3d.PerspectiveReversedProjection(math3d.DegToRad(45), 1, 0.1, 20)
		}
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		camBuf.WriteCamera(cam)

		clearDepth := float32(1)
		if reversedZ {
			clearDepth = 0
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   clearDepth,
			},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		gpuMat.Bind(pass)
		pass.SetBindGroup(render3d.ExtendedLightGroup, lightBuf.BindGroup())
		gpuMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	// Specular camera/light rig placed near reflection vector so specular highlight dominates.
	specCam := math3d.Vec3{X: 0, Y: 0.6, Z: 2.0}
	specRig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0.6, Z: -2.0}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}

	// 1. SpecularTexture (alpha channel: left A=0 matte, right A=255 glossy).
	specTexImg := opticalHalfSplitImage(16, 16, color.NRGBA{R: 255, G: 255, B: 255, A: 0}, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
	specTex, err := render3d.UploadTexture(nil, dev, specTexImg, render3d.TextureUpload{Label: "spec-alpha", SRGB: false})
	if err != nil {
		t.Fatalf("UploadTexture specTex: %v", err)
	}
	t.Cleanup(func() { _ = specTex.Close() })
	mSpecTex := render3d.DefaultMaterial()
	mSpecTex.BaseColorFactor = [4]float32{0.15, 0.15, 0.15, 1}
	mSpecTex.MetallicFactor = 0
	mSpecTex.RoughnessFactor = 0.25
	mSpecTex.IOR = 1.8
	mSpecTex.Features.Specular = &render3d.SpecularFeature{
		SpecularFactor:      1.0,
		SpecularColorFactor: [3]float32{1, 1, 1},
		SpecularTexture:     specTex,
		SpecularSampler:     nearSamp,
	}
	specOut := renderWithMat(mSpecTex, specRig, specCam, false)
	if lPx, rPx := specOut.RGBAAt(size/4, size/2), specOut.RGBAAt(3*size/4, size/2); rPx.R <= lPx.R+25 {
		t.Errorf("SpecularTexture alpha channel failed: left(A=0)=%v right(A=255)=%v", lPx, rPx)
	}

	// 2. SpecularColorTexture (sRGB RGB: left red, right blue).
	specColorImg := opticalHalfSplitImage(16, 16, color.NRGBA{R: 255, G: 10, B: 10, A: 255}, color.NRGBA{R: 10, G: 10, B: 255, A: 255})
	specColorTex, err := render3d.UploadTexture(nil, dev, specColorImg, render3d.TextureUpload{Label: "spec-color", SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture specColorTex: %v", err)
	}
	t.Cleanup(func() { _ = specColorTex.Close() })
	mSpecColor := render3d.DefaultMaterial()
	mSpecColor.BaseColorFactor = [4]float32{0.1, 0.1, 0.1, 1}
	mSpecColor.MetallicFactor = 0
	mSpecColor.RoughnessFactor = 0.25
	mSpecColor.IOR = 2.4
	mSpecColor.Features.Specular = &render3d.SpecularFeature{
		SpecularFactor:       1.0,
		SpecularColorFactor:  [3]float32{1, 1, 1},
		SpecularColorTexture: specColorTex,
		SpecularColorSampler: nearSamp,
	}
	specColorOut := renderWithMat(mSpecColor, specRig, specCam, false)
	if lPx, rPx := specColorOut.RGBAAt(size/4, size/2), specColorOut.RGBAAt(3*size/4, size/2); lPx.R <= lPx.B+30 || rPx.B <= rPx.R+30 {
		t.Errorf("SpecularColorTexture RGB failed: left(red)=%v right(blue)=%v", lPx, rPx)
	}

	// Iridescence rig (mirror direction with moderate intensity so channels stay unsaturated).
	iridCam := math3d.Vec3{X: 0, Y: 0.3, Z: 2.2}
	iridRig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0.3, Z: -2.2}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 0.45,
		}},
	}

	// 3. IridescenceTexture (red channel: left R=0 neutral silver, right R=255 cool-blue 280nm iridescence).
	iridMaskImg := opticalHalfSplitImage(16, 16, color.NRGBA{R: 0, G: 255, B: 255, A: 255}, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	iridMaskTex, err := render3d.UploadTexture(nil, dev, iridMaskImg, render3d.TextureUpload{Label: "irid-mask", SRGB: false})
	if err != nil {
		t.Fatalf("UploadTexture iridMaskTex: %v", err)
	}
	t.Cleanup(func() { _ = iridMaskTex.Close() })
	mIridMask := render3d.DefaultMaterial()
	mIridMask.BaseColorFactor = [4]float32{0.85, 0.85, 0.85, 1}
	mIridMask.MetallicFactor = 1.0
	mIridMask.RoughnessFactor = 0.55
	mIridMask.Features.Iridescence = &render3d.IridescenceFeature{
		IridescenceFactor:       1.0,
		IridescenceIOR:          1.6,
		IridescenceThicknessMin: 280,
		IridescenceThicknessMax: 280,
		IridescenceTexture:      iridMaskTex,
		IridescenceSampler:      nearSamp,
	}
	iridMaskOut := renderWithMat(mIridMask, iridRig, iridCam, false)
	if lPx, rPx := iridMaskOut.RGBAAt(size/4, size/2), iridMaskOut.RGBAAt(3*size/4, size/2); extMatAbsDiffU8(lPx.R, lPx.B) > 2 || rPx.B <= rPx.R+12 {
		t.Errorf("IridescenceTexture R channel failed: left(R=0 achromatic)=%v right(R=255 iridescent)=%v", lPx, rPx)
	}

	// 4. IridescenceThicknessTexture (green channel: left G=0 -> 280nm blue, right G=255 -> 380nm red).
	iridThickImg := opticalHalfSplitImage(16, 16, color.NRGBA{R: 255, G: 0, B: 255, A: 255}, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
	iridThickTex, err := render3d.UploadTexture(nil, dev, iridThickImg, render3d.TextureUpload{Label: "irid-thick", SRGB: false})
	if err != nil {
		t.Fatalf("UploadTexture iridThickTex: %v", err)
	}
	t.Cleanup(func() { _ = iridThickTex.Close() })
	mIridThick := render3d.DefaultMaterial()
	mIridThick.BaseColorFactor = [4]float32{0.85, 0.85, 0.85, 1}
	mIridThick.MetallicFactor = 1.0
	mIridThick.RoughnessFactor = 0.55
	mIridThick.Features.Iridescence = &render3d.IridescenceFeature{
		IridescenceFactor:           1.0,
		IridescenceIOR:              1.6,
		IridescenceThicknessMin:     280,
		IridescenceThicknessMax:     380,
		IridescenceThicknessTexture: iridThickTex,
		IridescenceThicknessSampler: nearSamp,
	}
	iridThickOut := renderWithMat(mIridThick, iridRig, iridCam, false)
	if lPx, rPx := iridThickOut.RGBAAt(size/4, size/2), iridThickOut.RGBAAt(3*size/4, size/2); lPx.B <= lPx.R+12 || rPx.R <= rPx.B+8 {
		t.Errorf("IridescenceThicknessTexture G channel failed: left(280nm blue)=%v right(380nm red)=%v", lPx, rPx)
	}

	// 5. ReversedZ: true optical pipeline renders identically at quad center.
	revOut := renderWithMat(mIridThick, iridRig, iridCam, true)
	if lFwd, lRev := iridThickOut.RGBAAt(size/4, size/2), revOut.RGBAAt(size/4, size/2); extMatAbsDiffU8(lFwd.R, lRev.R) > 2 || extMatAbsDiffU8(lFwd.G, lRev.G) > 2 || extMatAbsDiffU8(lFwd.B, lRev.B) > 2 {
		t.Errorf("ReversedZ optical render %v != forward-Z render %v", lRev, lFwd)
	}
}
