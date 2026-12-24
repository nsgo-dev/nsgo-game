package render3d_test

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestDepthLayerValidationAndEncoding(t *testing.T) {
	if got := render3d.ClampDepthLayer(float32(math.NaN())); got != 0 {
		t.Fatalf("ClampDepthLayer(NaN) = %v, want 0", got)
	}
	if got := render3d.ClampDepthLayer(float32(math.Copysign(0, -1))); math.Float32bits(got) != 0 {
		t.Fatalf("ClampDepthLayer(-0) bits = %#x, want +0 (0x0)", math.Float32bits(got))
	}
	if got := render3d.ClampDepthLayer(42); got != render3d.MaxDepthLayer {
		t.Fatalf("ClampDepthLayer(42) = %v, want %v", got, render3d.MaxDepthLayer)
	}
	if got := render3d.ClampDepthLayer(-99); got != -render3d.MaxDepthLayer {
		t.Fatalf("ClampDepthLayer(-99) = %v, want %v", got, -render3d.MaxDepthLayer)
	}

	mat := render3d.DefaultMaterial()
	mat.DepthLayer = render3d.MaxDepthLayer + 1
	if err := mat.Validate(); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Fatalf("Material.Validate(>MaxDepthLayer) = %v, want wrapping ErrInvalidMaterial", err)
	}
	mat.DepthLayer = float32(math.NaN())
	if err := mat.Validate(); !errors.Is(err, render3d.ErrInvalidMaterial) {
		t.Fatalf("Material.Validate(NaN) = %v, want wrapping ErrInvalidMaterial", err)
	}
	mat.DepthLayer = 2.5
	if err := mat.Validate(); err != nil {
		t.Fatalf("Material.Validate(2.5): %v", err)
	}
	var matBuf [render3d.MaterialUniformSize]byte
	u := mat.Uniforms()
	u.Encode(matBuf[:])
	if got := math.Float32frombits(binary.LittleEndian.Uint32(matBuf[76:])); got != 2.5 {
		t.Fatalf("MaterialUniforms visibility.w = %v, want 2.5", got)
	}

	unlit := render3d.DefaultUnlitMaterial()
	unlit.DepthLayer = -render3d.MaxDepthLayer - 0.5
	if err := unlit.Validate(); !errors.Is(err, render3d.ErrInvalidUnlitMaterial) {
		t.Fatalf("UnlitMaterial.Validate(<-MaxDepthLayer) = %v, want wrapping ErrInvalidUnlitMaterial", err)
	}
	unlit.DepthLayer = 1.25
	if err := unlit.Validate(); err != nil {
		t.Fatalf("UnlitMaterial.Validate(1.25): %v", err)
	}
	unlitBytes := render3d.AppendUnlitUniforms(nil, unlit)
	if got := math.Float32frombits(binary.LittleEndian.Uint32(unlitBytes[28:])); got != 1.25 {
		t.Fatalf("UnlitUniforms params.w = %v, want 1.25", got)
	}

	pbrDraw := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor:  math3d.Vec3One(),
		DepthLayer: -3,
	})
	var pbrBuf [render3d.PBRDrawUniformSize]byte
	pbrDraw.Encode(pbrBuf[:])
	if got := math.Float32frombits(binary.LittleEndian.Uint32(pbrBuf[188:])); got != -3 {
		t.Fatalf("PBRDrawUniform visibility.w = %v, want -3", got)
	}

	badSlot := render3d.StaticPaletteSlot{DepthLayer: render3d.MaxDepthLayer + 2}
	if err := badSlot.Validate(); !errors.Is(err, render3d.ErrInvalidStaticBatch) {
		t.Fatalf("StaticPaletteSlot.Validate(>MaxDepthLayer) = %v, want wrapping ErrInvalidStaticBatch", err)
	}
	var slotBuf [render3d.StaticPaletteSlotSize]byte
	// Layer 0 preserves exact raw IOR in extra_params.w for backward compatibility.
	render3d.EncodeStaticPaletteSlot(slotBuf[:], render3d.StaticPaletteSlot{
		Material: render3d.PBRMaterial{IOR: 2.42},
	})
	if got := math.Float32frombits(binary.LittleEndian.Uint32(slotBuf[60:])); !(math.Abs(float64(got-2.42)) <= 1e-6) {
		t.Fatalf("EncodeStaticPaletteSlot(DepthLayer=0) extra_params.w = %v, want 2.42", got)
	}
}

func TestApplyDepthLayerProjectionsAndScreenInvariance(t *testing.T) {
	persp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.5, 1000.0)
	view := math3d.LookAt(math3d.Vec3{Z: 5}, math3d.Vec3{}, math3d.Vec3Up())
	vp := persp.Mul(view)

	pt := math3d.Vec4{X: 1.75, Y: -0.85, Z: -15.0, W: 1.0}
	baseClip := vp.MulVec4(pt)

	if got := render3d.ApplyDepthLayer(baseClip, persp, 0); got != baseClip {
		t.Fatalf("ApplyDepthLayer(layer=0) = %v, want exact %v", got, baseClip)
	}
	behind := math3d.Vec4{X: 1, Y: 2, Z: -0.5, W: -3}
	if got := render3d.ApplyDepthLayer(behind, persp, 2); got != behind {
		t.Fatalf("ApplyDepthLayer(clip.W<=0) = %v, want unchanged %v", got, behind)
	}

	// Screen XY and homogeneous W must remain bit-identical across all layers.
	var prevNDCZ float32 = 2.0
	for _, layer := range []float32{-2, -1, 0, 1, 2} {
		c := render3d.ApplyDepthLayer(baseClip, persp, layer)
		if c.X != baseClip.X || c.Y != baseClip.Y || c.W != baseClip.W {
			t.Fatalf("layer %v mutated XY/W: got %v, base %v", layer, c, baseClip)
		}
		ndcZ := c.Z / c.W
		if !(ndcZ < prevNDCZ) {
			t.Fatalf("layer %v NDC Z = %.9f did not strictly decrease from previous %.9f", layer, ndcZ, prevNDCZ)
		}
		prevNDCZ = ndcZ
	}

	// Close-up point (0.6m from camera with near=0.5m): NDC shift per layer is capped at 4e-6 so overlays never poke through nearby objects.
	nearClip := persp.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -0.6, W: 1})
	nearBiased := render3d.ApplyDepthLayer(nearClip, persp, 1)
	nearDeltaNDC := (nearClip.Z - nearBiased.Z) / nearClip.W
	if !(nearDeltaNDC > 0) || !(nearDeltaNDC <= 4.01e-6) {
		t.Fatalf("close-up NDC delta = %g, want in (0, 4.01e-6]", nearDeltaNDC)
	}

	// Far-horizon point (500m from camera): NDC shift per layer stays >= 4.5e-7 (~8 Depth24/Depth32 ULPs after float32 clip.z rounding).
	farClip := persp.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: -500.0, W: 1})
	farBiased := render3d.ApplyDepthLayer(farClip, persp, 1)
	farDeltaNDC := (farClip.Z - farBiased.Z) / farClip.W
	if !(farDeltaNDC >= 4.5e-7) {
		t.Fatalf("far-horizon NDC delta = %g, want >= 4.5e-7", farDeltaNDC)
	}

	// Orthographic projection (clip.W == 1) also separates coplanar layers without shifting XY.
	ortho := math3d.Ortho(-20, 20, -20, 20, 0.1, 200.0)
	orthoClip := ortho.MulVec4(math3d.Vec4{X: 3, Y: -4, Z: -50, W: 1})
	orthoFront := render3d.ApplyDepthLayer(orthoClip, ortho, 1)
	orthoBack := render3d.ApplyDepthLayer(orthoClip, ortho, -1)
	if orthoFront.X != orthoClip.X || orthoFront.Y != orthoClip.Y || orthoFront.W != orthoClip.W {
		t.Fatalf("orthographic ApplyDepthLayer mutated XY/W: %v vs %v", orthoFront, orthoClip)
	}
	if !(orthoFront.Z < orthoClip.Z && orthoClip.Z < orthoBack.Z) {
		t.Fatalf("orthographic Z ordering failed: front=%g base=%g back=%g", orthoFront.Z, orthoClip.Z, orthoBack.Z)
	}
}

// TestCoplanarDepthLayerStaticMegaBatch verifies that three strictly coplanar surfaces with distinct StaticPaletteSlot DepthLayer values merge into a single draw call and resolve deterministically without Z-fighting even when higher layers are drawn after lower layers under strict CompareLess, while preserving exact IOR decoding.
func TestCoplanarDepthLayerStaticMegaBatch(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	eye := math3d.Vec3{X: 0, Y: 0, Z: 6}
	view := math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(55), 1.0, 0.5, 500.0)
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.Write(render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{X: eye.X, Y: eye.Y, Z: eye.Z, W: 1},
	})

	pal, err := render3d.NewStaticMaterialPalette(nil, dev, []render3d.StaticPaletteSlot{
		// Slot 0: structural concrete backing (layer -1, red, IOR 1.5).
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 0, Z: 0}, Alpha: 1, IOR: 1.5, DepthLayer: -1}},
		// Slot 1: stone facade cladding (layer 0, green, IOR 1.8).
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0, Y: 1, Z: 0}, Alpha: 1, IOR: 1.8}, DepthLayer: 0},
		// Slot 2: window mullion frame on the exact same Z=0 plane (layer +2, blue, IOR 2.5).
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0, Y: 0, Z: 1}, Alpha: 1, IOR: 2.5}, DepthLayer: 2},
	}, false)
	if err != nil {
		t.Fatalf("NewStaticMaterialPalette: %v", err)
	}
	defer func() { _ = pal.Close() }()

	// Three quads lying on the EXACT same Z = 0 plane:
	// - Large green cladding quad covers [-2.2, 2.2]^2 (drawn BEFORE blue mullion!).
	// - Same-footprint red structural quad covers [-2.2, 2.2]^2 (layer -1, drawn AFTER green cladding, must stay hidden behind green!).
	// - Inner blue mullion quad covers [-0.9, 0.9]^2 (layer +2, drawn LAST under strict CompareLess, must cleanly win center pixels without modifying vertex Z!).
	claddingQuad := staticQuadXY(0, 2.2)
	structureQuad := staticQuadXY(0, 2.2)
	mullionQuad := staticQuadXY(0, 0.9)
	tex := render3d.UnboundStaticTextureKey()
	batch, err := render3d.BuildStaticMegaBatch(nil, dev, []render3d.StaticBatchSource{
		{Mesh: claddingQuad, World: math3d.Mat4Identity(), MaterialSlot: 1, Textures: tex},
		{Mesh: structureQuad, World: math3d.Mat4Identity(), MaterialSlot: 0, Textures: tex},
		{Mesh: mullionQuad, World: math3d.Mat4Identity(), MaterialSlot: 2, Textures: tex},
	}, render3d.StaticMegaBatchOptions{CellX: 64, CellZ: 64})
	if err != nil {
		t.Fatalf("BuildStaticMegaBatch: %v", err)
	}
	defer func() { _ = batch.Close() }()
	if batch.DrawCount() != 1 {
		t.Fatalf("DrawCount = %d, want 1 merged draw across coplanar layered materials", batch.DrawCount())
	}

	wgsl := render3d.CameraWGSL + render3d.DepthLayerWGSL + render3d.StaticBatchVertexInWGSL() + render3d.StaticPaletteWGSLAt(1, 0) + `
struct VSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) col: vec4<f32>,
}

@vertex
fn vs_main(in: StaticBatchVertexIn) -> VSOut {
	var out: VSOut;
	let entry = static_palette_entry(in.mat_slot);
	let raw_clip = camera.view_proj * vec4<f32>(in.world_pos, 1.0);
	out.clip = apply_depth_layer(raw_clip, camera.proj, static_palette_depth_layer(entry));
	// Encode recovered IOR check in alpha: must equal 2.5 on slot 2 and 1.8 on slot 1.
	let ior = static_palette_ior(entry);
	let ior_ok = select(0.2, 1.0, (in.mat_slot > 1.5 && abs(ior - 2.5) < 1e-4) || (in.mat_slot > 0.5 && in.mat_slot < 1.5 && abs(ior - 1.8) < 1e-4) || (in.mat_slot < 0.5 && abs(ior - 1.5) < 1e-4));
	out.col = vec4<f32>(entry.base_color.rgb * ior_ok, 1.0);
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	return in.col;
}
`
	mod, err := gpu.CompileWGSL(wgsl)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "static_depth_layer_test",
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), pal.Layout()},
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.StaticBatchVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pal.Bind(pass, 1)
	var lastVB, lastIB *gpu.Buffer
	for _, d := range batch.Draws() {
		d.Draw(pass, &lastVB, &lastIB)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	// Center pixel (32, 32): blue mullion (layer +2) cleanly wins over green cladding (layer 0) and red backing (layer -1), with exact IOR=2.5 (full 255 blue).
	wantPixel(t, img, size/2, size/2, color.RGBA{R: 0, G: 0, B: 255, A: 255})
	// Outer ring pixel (12, 32): green cladding (layer 0) cleanly wins over red structural backing (layer -1), with exact IOR=1.8 (full 255 green).
	wantPixel(t, img, 12, size/2, color.RGBA{R: 0, G: 255, B: 0, A: 255})
}

// TestCoplanarDepthLayerBuiltInPipelines verifies that LitPBRPipeline, MaterialPipeline, and UnlitPipeline resolve coplanar multi-material Z-fighting via DepthLayer under strict CompareLess without vertex displacement.
func TestCoplanarDepthLayerBuiltInPipelines(t *testing.T) {
	const size = 48
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	eye := math3d.Vec3{Z: 4}
	view := math3d.LookAt(eye, math3d.Vec3{}, math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(50), 1.0, 0.5, 200.0)
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.Write(render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{X: eye.X, Y: eye.Y, Z: eye.Z, W: 1},
	})

	coplanarQuad := staticQuadXY(0, 2.0)
	gpuQuad, err := render3d.UploadMesh(nil, dev, coplanarQuad, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = gpuQuad.Close() }()

	coloredQuad, err := render3d.UploadColoredMesh(nil, dev, render3d.ColoredMesh{
		Positions: coplanarQuad.Positions,
		Normals:   coplanarQuad.Normals,
		UVs:       coplanarQuad.UVs,
		Indices:   coplanarQuad.Indices,
	}, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadColoredMesh: %v", err)
	}
	defer func() { _ = coloredQuad.Close() }()

	t.Run("LitPBR", func(t *testing.T) {
		lights, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 1},
		}, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewGPULightBuffer: %v", err)
		}
		defer func() { _ = lights.Close() }()

		baseDraw, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
			BaseColor:  math3d.Vec3{X: 0.9, Y: 0.1, Z: 0.1},
			Roughness:  1,
			DepthLayer: 0,
		}), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer base: %v", err)
		}
		defer func() { _ = baseDraw.Close() }()

		decalDraw, err := render3d.NewPBRDrawBuffer(nil, dev, baseDraw.Layout(), render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
			BaseColor:  math3d.Vec3{X: 0.1, Y: 0.9, Z: 0.1},
			Roughness:  1,
			DepthLayer: 1,
		}), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer decal: %v", err)
		}
		defer func() { _ = decalDraw.Close() }()

		pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lights.Layout(), baseDraw.Layout(), gpu.FormatDepth24Plus)
		if err != nil {
			t.Fatalf("NewLitPBRPipeline: %v", err)
		}
		defer func() { _ = pipe.Close() }()

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1.0},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lights.BindGroup())
		// Base red drawn FIRST; green coplanar overlay (DepthLayer=1) drawn SECOND under strict CompareLess!
		pass.SetBindGroup(render3d.PBRDrawGroup, baseDraw.BindGroup())
		gpuQuad.Draw(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, decalDraw.BindGroup())
		gpuQuad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()

		c := sr.Image().RGBAAt(size/2, size/2)
		if !(c.G > 180 && c.G > c.R*2) {
			t.Fatalf("LitPBR coplanar DepthLayer=1 did not win over DepthLayer=0: center pixel = %v", c)
		}
	})

	t.Run("MaterialAndUnlit", func(t *testing.T) {
		defs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatalf("NewMaterialDefaults: %v", err)
		}
		defer func() { _ = defs.Close() }()

		mBase := render3d.DefaultMaterial()
		mBase.BaseColorFactor = [4]float32{1, 0, 0, 1}
		mBase.DepthLayer = 0
		gBase, err := render3d.NewGPUMaterial(nil, dev, defs, mBase, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUMaterial base: %v", err)
		}
		defer func() { _ = gBase.Close() }()

		mOverlay := render3d.DefaultMaterial()
		mOverlay.BaseColorFactor = [4]float32{0, 0, 1, 1}
		mOverlay.DepthLayer = 1
		gOverlay, err := render3d.NewGPUMaterial(nil, dev, defs, mOverlay, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUMaterial overlay: %v", err)
		}
		defer func() { _ = gOverlay.Close() }()

		matPipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defs.Layout(), render3d.MaterialPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewMaterialPipeline: %v", err)
		}
		defer func() { _ = matPipe.Close() }()

		drawMatPair := func() color.RGBA {
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1.0},
			})
			pass.SetPipeline(matPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			gBase.Bind(pass)
			gpuQuad.Draw(pass)
			gOverlay.Bind(pass)
			gpuQuad.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return sr.Image().RGBAAt(size/2, size/2)
		}

		if c := drawMatPair(); !(c.B > c.R*2 && c.B > 100) {
			t.Fatalf("Material DepthLayer=1 did not win over DepthLayer=0: pixel = %v", c)
		}
		// Flip overlay behind base via GPUMaterial.Update without rebuilding bind groups or meshes.
		mOverlay.DepthLayer = -1
		if err := gOverlay.Update(dev, mOverlay); err != nil {
			t.Fatalf("GPUMaterial.Update: %v", err)
		}
		if c := drawMatPair(); !(c.R > c.B*2 && c.R > 100) {
			t.Fatalf("Material DepthLayer=-1 was not occluded by DepthLayer=0 after Update: pixel = %v", c)
		}

		uBase := render3d.DefaultUnlitMaterial()
		uBase.BaseColorFactor = [4]float32{1, 0, 0, 1}
		guBase, err := render3d.NewGPUUnlitMaterial(nil, dev, defs, uBase, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUUnlitMaterial base: %v", err)
		}
		defer func() { _ = guBase.Close() }()

		uTop := render3d.DefaultUnlitMaterial()
		uTop.BaseColorFactor = [4]float32{0, 1, 0, 1}
		uTop.DepthLayer = 1
		guTop, err := render3d.NewGPUUnlitMaterial(nil, dev, defs, uTop, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUUnlitMaterial top: %v", err)
		}
		defer func() { _ = guTop.Close() }()

		unlitPipe, err := render3d.NewUnlitPipeline(nil, dev, camBuf.Layout(), defs.UnlitLayout(), render3d.UnlitPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewUnlitPipeline: %v", err)
		}
		defer func() { _ = unlitPipe.Close() }()

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1.0},
		})
		pass.SetPipeline(unlitPipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		guBase.Bind(pass)
		coloredQuad.Draw(pass)
		guTop.Bind(pass)
		coloredQuad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		wantPixel(t, sr.Image(), size/2, size/2, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	})
}

var benchDepthLayerSink math3d.Vec4

func BenchmarkApplyDepthLayer(b *testing.B) {
	proj := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.5, 1000.0)
	clip := proj.MulVec4(math3d.Vec4{X: 2.5, Y: -1.2, Z: -35.0, W: 1.0})
	b.ReportAllocs()
	var acc math3d.Vec4
	for i := range b.N {
		acc = render3d.ApplyDepthLayer(clip, proj, float32((i&3)-1))
	}
	benchDepthLayerSink = acc
}
