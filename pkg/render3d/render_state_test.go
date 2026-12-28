package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPipelineRenderStateValidationAndDefaults(t *testing.T) {
	var zero render3d.PipelineRenderState
	if !zero.IsZero() {
		t.Fatal("zero PipelineRenderState.IsZero() = false, want true")
	}
	if err := zero.Validate(); err != nil {
		t.Fatalf("zero.Validate() = %v, want nil", err)
	}
	if got := zero.EffectiveColorWriteMask(); got != gpu.ColorWriteAll {
		t.Fatalf("zero.EffectiveColorWriteMask() = %v, want ColorWriteAll", got)
	}
	if zero.UsesBlendConstant() {
		t.Fatal("zero.UsesBlendConstant() = true, want false")
	}

	noColor := render3d.PipelineRenderState{NoColorWrite: true}
	if noColor.IsZero() {
		t.Fatal("NoColorWrite=true reported IsZero")
	}
	if got := noColor.EffectiveColorWriteMask(); got != gpu.ColorWriteNone {
		t.Fatalf("NoColorWrite.EffectiveColorWriteMask() = %v, want ColorWriteNone", got)
	}
	explicitNone := render3d.PipelineRenderState{ColorWriteMask: gpu.ColorWriteNone}
	if got := explicitNone.EffectiveColorWriteMask(); got != gpu.ColorWriteNone {
		t.Fatalf("ColorWriteNone.EffectiveColorWriteMask() = %v, want ColorWriteNone", got)
	}

	// Blend presets and String()
	for _, p := range []struct {
		preset render3d.BlendPreset
		name   string
		nilBS  bool
	}{
		{render3d.BlendPresetDefault, "default", true},
		{render3d.BlendPresetNormal, "normal", false},
		{render3d.BlendPresetAdd, "add", false},
		{render3d.BlendPresetMultiply, "multiply", false},
		{render3d.BlendPresetScreen, "screen", false},
		{render3d.BlendPresetPremultipliedAlpha, "premultiplied_alpha", false},
		{render3d.BlendPresetSubtractive, "subtractive", false},
	} {
		if got := p.preset.String(); got != p.name {
			t.Errorf("BlendPreset(%d).String() = %q, want %q", p.preset, got, p.name)
		}
		if !p.preset.Valid() {
			t.Errorf("BlendPreset(%q).Valid() = false", p.name)
		}
		if (p.preset.BlendState() == nil) != p.nilBS {
			t.Errorf("BlendPreset(%q).BlendState() nil=%v, want %v", p.name, p.preset.BlendState() == nil, p.nilBS)
		}
	}

	// Invalid states
	for _, tc := range []struct {
		name string
		rs   render3d.PipelineRenderState
	}{
		{"invalid ColorWriteMask bits", render3d.PipelineRenderState{ColorWriteMask: 0x80}},
		{"invalid BlendPreset", render3d.PipelineRenderState{BlendPreset: 99}},
		{"invalid Blend.Color.SrcFactor", render3d.PipelineRenderState{Blend: &gpu.BlendState{Color: gpu.BlendComponent{SrcFactor: 99}}}},
		{"invalid Blend.Alpha.Operation", render3d.PipelineRenderState{Blend: &gpu.BlendState{Alpha: gpu.BlendComponent{Operation: 99}}}},
		{"invalid DepthCompare", render3d.PipelineRenderState{DepthCompare: 99}},
		{"NaN DepthBiasSlopeScale", render3d.PipelineRenderState{DepthBiasSlopeScale: float32(math.NaN())}},
		{"Inf DepthBiasClamp", render3d.PipelineRenderState{DepthBiasClamp: float32(math.Inf(1))}},
		{"NaN BlendConstant", render3d.PipelineRenderState{BlendConstant: [4]float32{float32(math.NaN()), 0, 0, 1}}},
		{"invalid Stencil.Front.Compare", render3d.PipelineRenderState{Stencil: render3d.StencilState{Front: gpu.StencilFaceState{Compare: 99}}}},
		{"invalid Stencil.Back.PassOp", render3d.PipelineRenderState{Stencil: render3d.StencilState{Back: gpu.StencilFaceState{PassOp: 99}}}},
	} {
		if err := tc.rs.Validate(); !errors.Is(err, render3d.ErrInvalidRenderState) {
			t.Errorf("%s: Validate() = %v, want wrapping ErrInvalidRenderState", tc.name, err)
		}
	}

	// Clone deep-copies Blend and DepthWrite
	dw := false
	orig := render3d.PipelineRenderState{
		Blend:      gpu.BlendPremultipliedAlpha(),
		DepthWrite: &dw,
	}
	cp := orig.Clone()
	*cp.DepthWrite = true
	cp.Blend.Color.Operation = gpu.BlendReverseSubtract
	if *orig.DepthWrite {
		t.Fatal("Clone shared DepthWrite pointer")
	}
	if orig.Blend.Color.Operation != gpu.BlendAdd {
		t.Fatal("Clone shared Blend pointer")
	}

	// StencilFeature helpers
	outline := render3d.StencilFeature{Mode: render3d.StencilOutline, Color: [4]float32{1, 1, 0, 1}, Thickness: 2}
	maskRS := outline.MaskRenderState(0)
	if maskRS.Stencil.Reference != 1 || maskRS.Stencil.Front.PassOp != gpu.StencilReplace {
		t.Fatalf("MaskRenderState(0) = %+v", maskRS.Stencil)
	}
	passRS := outline.PassRenderState(3)
	if passRS.Stencil.Reference != 3 || passRS.Stencil.Front.Compare != gpu.CompareNotEqual {
		t.Fatalf("Outline PassRenderState(3) = %+v", passRS.Stencil)
	}
	xray := render3d.StencilFeature{Mode: render3d.StencilXRay, Color: [4]float32{0, 1, 1, 0.5}}
	xrayRS := xray.PassRenderState(2)
	if xrayRS.Stencil.Reference != 2 || xrayRS.Stencil.Front.Compare != gpu.CompareEqual || xrayRS.DepthCompare != gpu.CompareGreater || xrayRS.DepthWrite == nil || *xrayRS.DepthWrite {
		t.Fatalf("XRay PassRenderState(2) = %+v", xrayRS)
	}
	xrayRevRS := xray.PassRenderStateForDepth(2, true)
	if xrayRevRS.DepthCompare != gpu.CompareLess {
		t.Fatalf("XRay PassRenderStateForDepth(2, true).DepthCompare = %v, want CompareLess", xrayRevRS.DepthCompare)
	}
	mat := render3d.DefaultMaterial()
	if _, ok := mat.StencilMaskRenderState(1); ok {
		t.Fatal("nil Stencil feature should return ok=false")
	}
	mat.Features.Stencil = &outline
	if rs, ok := mat.StencilMaskRenderState(4); !ok || rs.Stencil.Reference != 4 {
		t.Fatalf("Material.StencilMaskRenderState(4) = %+v, %v", rs, ok)
	}
	if rs, ok := mat.StencilPassRenderState(4); !ok || rs.Stencil.Reference != 4 {
		t.Fatalf("Material.StencilPassRenderState(4) = %+v, %v", rs, ok)
	}
}

func TestRenderStateUniformFlagEncoding(t *testing.T) {
	mat := render3d.DefaultMaterial()
	mat.NoFog = true
	mat.NoToneMap = true
	mat.FlatShading = true
	mat.Dithering = true
	mat.Features.AlphaHash = &render3d.AlphaHashFeature{Scale: 1}
	var mBuf [render3d.MaterialUniformSize]byte
	u := mat.Uniforms()
	u.Encode(mBuf[:])
	gotMatFlags := binary.LittleEndian.Uint32(mBuf[72:])
	wantMatFlags := render3d.MaterialFlagAlphaHash | render3d.MaterialFlagNoFog | render3d.MaterialFlagNoToneMap | render3d.MaterialFlagFlatShading | render3d.MaterialFlagDithering
	if gotMatFlags != wantMatFlags {
		t.Fatalf("MaterialUniforms visibility.z = 0x%x, want 0x%x", gotMatFlags, wantMatFlags)
	}

	draw := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor:   math3d.Vec3One(),
		NoFog:       true,
		NoToneMap:   true,
		FlatShading: true,
		Dithering:   true,
	})
	var pBuf [render3d.PBRDrawUniformSize]byte
	draw.Encode(pBuf[:])
	gotVisY := binary.LittleEndian.Uint32(pBuf[180:])
	wantFlags := render3d.DrawFlagNoFog | render3d.DrawFlagNoToneMap | render3d.DrawFlagFlatShading | render3d.DrawFlagDithering
	if wantFlags&render3d.VisibilityNoReceiveShadowBit != 0 {
		t.Fatalf("DrawFlag bits (0x%x) collide with VisibilityNoReceiveShadowBit (0x%x)", wantFlags, render3d.VisibilityNoReceiveShadowBit)
	}
	if gotVisY&wantFlags != wantFlags {
		t.Fatalf("PBRDrawUniform visibility.y = 0x%x, missing flags from 0x%x", gotVisY, wantFlags)
	}
	if gotVisY&render3d.VisibilityNoReceiveShadowBit != 0 {
		t.Fatalf("PBRDrawUniform visibility.y = 0x%x unexpectedly set VisibilityNoReceiveShadowBit", gotVisY)
	}
}

func makeQuadMeshAtZ(cx *core.Scope, dev *gpu.Device, halfW, halfH, z float32) (*render3d.GPUMesh, error) {
	md := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: -halfH, Z: z},
			{X: halfW, Y: -halfH, Z: z},
			{X: halfW, Y: halfH, Z: z},
			{X: -halfW, Y: halfH, Z: z},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	return render3d.UploadMesh(cx, dev, md, render3d.MeshUpload{})
}

func orthoTestCamera() render3d.CameraUniform {
	view := math3d.LookAt(math3d.Vec3{Z: 2}, math3d.Vec3{}, math3d.Vec3Up())
	proj := math3d.Ortho(-1, 1, -1, 1, 0.1, 10)
	return render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{Z: 1, W: 0},
	}
}

// TestRenderStateStencilPortalRender3D verifies ColorWriteNone + StencilReplace mask pass
// followed by CompareEqual draw on render3d (NewMaterialPipeline + CustomMaterial + StencilFeature).
func TestRenderStateStencilPortalRender3D(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24PlusStencil8)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	defer camBuf.Close()
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	defer defaults.Close()

	// Inner portal mask quad (covers center [-0.5, 0.5]) and full-screen quad ([-1, 1]).
	maskQuad, err := makeQuadMeshAtZ(nil, dev, 0.5, 0.5, 0)
	if err != nil {
		t.Fatalf("maskQuad: %v", err)
	}
	defer maskQuad.Close()
	fullQuad, err := makeQuadMeshAtZ(nil, dev, 1.0, 1.0, 0)
	if err != nil {
		t.Fatalf("fullQuad: %v", err)
	}
	defer fullQuad.Close()

	// Mask material: bright green, but ColorWriteNone ensures it writes ONLY to stencil (ref=1).
	maskMatCfg := render3d.DefaultMaterial()
	maskMatCfg.EmissiveFactor = [3]float32{0, 1, 0}
	maskMatCfg.BaseColorFactor = [4]float32{0, 0, 0, 1}
	maskMatCfg.NoToneMap = true
	maskMat, err := render3d.NewGPUMaterial(nil, dev, defaults, maskMatCfg, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("maskMat: %v", err)
	}
	defer maskMat.Close()

	// Portal content material: bright red, drawn full-screen but gated by stencil == 1.
	portalMatCfg := render3d.DefaultMaterial()
	portalMatCfg.EmissiveFactor = [3]float32{1, 0, 0}
	portalMatCfg.BaseColorFactor = [4]float32{0, 0, 0, 1}
	portalMatCfg.NoToneMap = true
	portalMat, err := render3d.NewGPUMaterial(nil, dev, defaults, portalMatCfg, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("portalMat: %v", err)
	}
	defer portalMat.Close()

	dwFalse := false
	maskFace := gpu.StencilFaceState{
		Compare:     gpu.CompareAlways,
		FailOp:      gpu.StencilKeep,
		DepthFailOp: gpu.StencilKeep,
		PassOp:      gpu.StencilReplace,
	}
	maskRS := render3d.PipelineRenderState{
		NoColorWrite: true,
		DepthWrite:   &dwFalse,
		Stencil: render3d.StencilState{
			Front:     maskFace,
			Back:      maskFace,
			ReadMask:  0xFF,
			WriteMask: 0xFF,
			Reference: 1,
		},
	}
	portalFace := gpu.StencilFaceState{
		Compare:     gpu.CompareEqual,
		FailOp:      gpu.StencilKeep,
		DepthFailOp: gpu.StencilKeep,
		PassOp:      gpu.StencilKeep,
	}
	portalRS := render3d.PipelineRenderState{
		DepthCompare: gpu.CompareAlways,
		DepthWrite:   &dwFalse,
		Stencil: render3d.StencilState{
			Front:     portalFace,
			Back:      portalFace,
			ReadMask:  0xFF,
			WriteMask: 0x00,
			Reference: 1,
		},
	}

	maskPipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24PlusStencil8,
		RenderState: maskRS,
	})
	if err != nil {
		t.Fatalf("maskPipe: %v", err)
	}
	defer maskPipe.Close()

	portalPipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24PlusStencil8,
		RenderState: portalRS,
	})
	if err != nil {
		t.Fatalf("portalPipe: %v", err)
	}
	defer portalPipe.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x102030),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:    gpu.LoadClear,
			DepthStoreOp:   gpu.StoreDiscard,
			ClearDepth:     1,
			StencilLoadOp:  gpu.LoadClear,
			StencilStoreOp: gpu.StoreDiscard,
			ClearStencil:   0,
		},
	})
	pass.SetPipeline(maskPipe)
	maskRS.ApplyPassState(pass)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	maskMat.Bind(pass)
	maskQuad.Draw(pass)

	pass.SetPipeline(portalPipe)
	portalRS.ApplyPassState(pass)
	portalMat.Bind(pass)
	fullQuad.Draw(pass)

	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	center := img.RGBAAt(w/2, h/2)
	corner := img.RGBAAt(2, 2)
	if center.R < 240 || center.G > 10 || center.B > 10 {
		t.Fatalf("portal center = %v, want bright red (~255,0,0)", center)
	}
	if corner.R != 0x10 || corner.G != 0x20 || corner.B != 0x30 {
		t.Fatalf("outside portal corner = %v, want clear color (16,32,48)", corner)
	}

	// Verify StencilFeature outline pass via CustomMaterial (auto ApplyPassState in Bind).
	const solidWGSL = `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(0.0, 0.0, 1.0, 1.0); }
`
	feat := render3d.StencilFeature{Mode: render3d.StencilOutline, Color: [4]float32{0, 0, 1, 1}, Thickness: 2}
	outlineMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "stencil.outline",
		Language:     render3d.ShaderWGSL,
		Source:       solidWGSL,
		CameraLayout: camBuf.Layout(),
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24PlusStencil8,
		RenderState:  feat.PassRenderState(1),
	})
	if err != nil {
		t.Fatalf("outlineMat: %v", err)
	}
	defer outlineMat.Close()

	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1,
			StencilLoadOp: gpu.LoadClear, StencilStoreOp: gpu.StoreDiscard, ClearStencil: 0,
		},
	})
	pass2.SetPipeline(maskPipe)
	maskRS.ApplyPassState(pass2)
	pass2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	maskMat.Bind(pass2)
	maskQuad.Draw(pass2)

	outlineMat.Draw(pass2, fullQuad)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("outline pass: %v", err)
	}
	img2 := sr.Image()
	if c := img2.RGBAAt(w/2, h/2); c.R != 0 || c.G != 0 || c.B != 0 {
		t.Fatalf("outline inside stencil mask = %v, want black (0,0,0)", c)
	}
	if c := img2.RGBAAt(2, 2); c.B < 240 || c.R > 10 {
		t.Fatalf("outline outside stencil mask = %v, want bright blue", c)
	}
}

// TestRenderStateBlendingDepthCompareAndBias verifies PremultipliedAlpha, Subtractive,
// custom BlendState + BlendConstant, DepthCompare, and hardware DepthBias across
// built-in and CustomMaterial pipelines.
func TestRenderStateBlendingDepthCompareAndBias(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	defer camBuf.Close()
	quad, err := makeQuadMeshAtZ(nil, dev, 1, 1, 0)
	if err != nil {
		t.Fatalf("quad: %v", err)
	}
	defer quad.Close()

	const colorWGSL = `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> { return material.tint; }
`
	drawCustomBlend := func(t *testing.T, rs render3d.PipelineRenderState, clearHex uint32, tint core.Color) color.RGBA {
		t.Helper()
		cm, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
			Label:        "blend.test",
			Language:     render3d.ShaderWGSL,
			Source:       colorWGSL,
			CameraLayout: camBuf.Layout(),
			Params:       []render3d.ShaderParamDesc{{Name: "tint", Kind: render3d.ParamColor, Default: tint}},
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			RenderState:  rs,
		})
		if err != nil {
			t.Fatalf("NewCustomMaterial: %v", err)
		}
		defer cm.Close()

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		cm.Draw(pass, quad)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image().RGBAAt(w/2, h/2)
	}

	// 1. PremultipliedAlpha: src=(0.5, 0, 0, 0.5) over dst=(0, 0.8, 0, 1) -> (0.5, 0.4, 0, 1)
	pma := drawCustomBlend(t, render3d.PipelineRenderState{
		BlendPreset: render3d.BlendPresetPremultipliedAlpha,
	}, 0x00CC00, core.RGBA(0x800000, 0.5))
	if absDiffU8(pma.R, 128) > 4 || absDiffU8(pma.G, 102) > 4 {
		t.Errorf("PremultipliedAlpha = %v, want ~(128, 102, 0, 255)", pma)
	}

	// 2. Subtractive: dst=(0.8, 0.8, 0.8, 1) - src=(0.5, 0, 0)*1.0 -> ~(0.3, 0.8, 0.8, 1)
	sub := drawCustomBlend(t, render3d.PipelineRenderState{
		BlendPreset: render3d.BlendPresetSubtractive,
	}, 0xCCCCCC, core.RGBA(0x800000, 1.0))
	if absDiffU8(sub.R, 76) > 4 || absDiffU8(sub.G, 204) > 4 || sub.A < 250 {
		t.Errorf("Subtractive = %v, want ~(76, 204, 204, 255)", sub)
	}

	// 3. Custom BlendState + BlendConstant: src*constant + dst*(1-constant) with constant=0.25
	// dst=(0, 0, 200), src=(200, 0, 0) -> (50, 0, 150)
	constBlend := drawCustomBlend(t, render3d.PipelineRenderState{
		Blend: &gpu.BlendState{
			Color: gpu.BlendComponent{SrcFactor: gpu.BlendConstant, DstFactor: gpu.BlendOneMinusConstant, Operation: gpu.BlendAdd},
			Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendZero, Operation: gpu.BlendAdd},
		},
		BlendConstant: [4]float32{0.25, 0.25, 0.25, 1},
	}, 0x0000C8, core.RGBA(0xC80000, 1.0))
	if absDiffU8(constBlend.R, 50) > 4 || absDiffU8(constBlend.B, 150) > 4 {
		t.Errorf("Custom BlendConstant = %v, want ~(50, 0, 150, 255)", constBlend)
	}

	// 4. DepthCompare=CompareGreater + hardware DepthBias on coplanar quads:
	// First quad at z=0 writes red; second coplanar quad at z=0 with negative DepthBias pulls closer and wins CompareLess.
	redMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label: "bias.base", Language: render3d.ShaderWGSL, Source: colorWGSL,
		CameraLayout: camBuf.Layout(),
		Params:       []render3d.ShaderParamDesc{{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xFF0000)}},
		ColorFormat:  gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("redMat: %v", err)
	}
	defer redMat.Close()

	greenBiased, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label: "bias.decal", Language: render3d.ShaderWGSL, Source: colorWGSL,
		CameraLayout: camBuf.Layout(),
		Params:       []render3d.ShaderParamDesc{{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0x00FF00)}},
		ColorFormat:  gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
		RenderState: render3d.PipelineRenderState{
			DepthCompare:        gpu.CompareLessEqual,
			DepthBias:           -2,
			DepthBiasSlopeScale: -1,
		},
	})
	if err != nil {
		t.Fatalf("greenBiased: %v", err)
	}
	defer greenBiased.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	redMat.Draw(pass, quad)
	greenBiased.Draw(pass, quad)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("depth bias pass: %v", err)
	}
	if c := sr.Image().RGBAAt(w/2, h/2); c.G < 240 || c.R > 10 {
		t.Errorf("biased coplanar quad = %v, want green", c)
	}

	// Verify ExtendedMaterialPipelineOptions and LitPBRPipelineOptions accept RenderState cleanly.
	extDefaults, err := render3d.NewExtendedMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewExtendedMaterialDefaults: %v", err)
	}
	defer extDefaults.Close()
	extPipe, err := render3d.NewExtendedMaterialPipeline(nil, dev, camBuf.Layout(), extDefaults.Layout(), render3d.ExtendedMaterialPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		RenderState: render3d.PipelineRenderState{
			BlendPreset:         render3d.BlendPresetPremultipliedAlpha,
			DepthCompare:        gpu.CompareLessEqual,
			DepthBias:           -1,
			DepthBiasSlopeScale: -1,
		},
	})
	if err != nil {
		t.Fatalf("NewExtendedMaterialPipeline with RenderState: %v", err)
	}
	defer extPipe.Close()

	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPULightBuffer: %v", err)
	}
	defer lightBuf.Close()
	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3One()}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	defer drawBuf.Close()
	litPipe, err := render3d.NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		RenderState: render3d.PipelineRenderState{
			BlendPreset:  render3d.BlendPresetSubtractive,
			DepthCompare: gpu.CompareLessEqual,
		},
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions with RenderState: %v", err)
	}
	defer litPipe.Close()
}

// TestMaterialNoFogNoToneMapFlatShadingDitheringRender3D tests per-material NoFog,
// NoToneMap, FlatShading, and Dithering on render3d's Material pipeline.
func TestMaterialNoFogNoToneMapFlatShadingDitheringRender3D(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	defer camBuf.Close()
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	defer defaults.Close()
	fogBuf, err := render3d.NewGPUFogBuffer(nil, dev, render3d.Fog{
		Mode:       render3d.FogLinear,
		Color:      math3d.Vec3{X: 0, Y: 1, Z: 0},
		Start:      0,
		End:        0.01,
		MaxOpacity: 1,
	}, render3d.FogBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUFogBuffer: %v", err)
	}
	defer fogBuf.Close()

	pipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		FogLayout:   fogBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	defer pipe.Close()

	quad, err := makeQuadMeshAtZ(nil, dev, 1, 1, 0)
	if err != nil {
		t.Fatalf("quad: %v", err)
	}
	defer quad.Close()

	renderMat := func(m render3d.Material) color.RGBA {
		gm, err := render3d.NewGPUMaterial(nil, dev, defaults, m, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUMaterial: %v", err)
		}
		defer gm.Close()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		gm.Bind(pass)
		pass.SetBindGroup(render3d.MaterialFogGroup, fogBuf.BindGroup())
		quad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image().RGBAAt(w/2, h/2)
	}

	// 1. Fogged + tone-mapped red emissive -> becomes green fog (~0, 186, 0).
	base := render3d.DefaultMaterial()
	base.BaseColorFactor = [4]float32{0, 0, 0, 1}
	base.EmissiveFactor = [3]float32{1, 0, 0}
	fogged := renderMat(base)
	if fogged.G < 150 || fogged.R > 20 {
		t.Errorf("fogged material = %v, want green fog", fogged)
	}

	// 2. NoFog + tone-mapped red emissive -> Reinhard(1.0)=0.5 -> sRGB ~186 red, 0 green.
	noFog := base
	noFog.NoFog = true
	gotNoFog := renderMat(noFog)
	if absDiffU8(gotNoFog.R, 186) > 8 || gotNoFog.G > 5 {
		t.Errorf("NoFog + tonemapped = %v, want ~(186, 0, 0)", gotNoFog)
	}

	// 3. NoFog + NoToneMap red emissive -> linear 1.0 -> sRGB 255 red!
	noTone := noFog
	noTone.NoToneMap = true
	gotNoTone := renderMat(noTone)
	if gotNoTone.R < 250 || gotNoTone.G > 5 {
		t.Errorf("NoFog + NoToneMap = %v, want ~(255, 0, 0)", gotNoTone)
	}

	// 4. Dithering on a dark linear value renders cleanly without shifting average brightness.
	dith := noTone
	dith.EmissiveFactor = [3]float32{0.05, 0.05, 0.05}
	dith.Dithering = true
	gotDith := renderMat(dith)
	if gotDith.R == 0 {
		t.Errorf("Dithering dark gray = %v, want non-zero", gotDith)
	}

	// 5. FlatShading: quad with deliberately tilted/diverging vertex normals renders uniform face normal when FlatShading=true.
	smoothMesh, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			math3d.Vec3{X: -0.9, Y: 0, Z: 0.4}.Norm(),
			math3d.Vec3{X: 0.9, Y: 0, Z: 0.4}.Norm(),
			math3d.Vec3{X: 0.9, Y: 0, Z: 0.4}.Norm(),
			math3d.Vec3{X: -0.9, Y: 0, Z: 0.4}.Norm(),
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("smoothMesh: %v", err)
	}
	defer smoothMesh.Close()

	renderSmooth := func(flat bool) (left, right color.RGBA) {
		m := render3d.DefaultMaterial()
		m.BaseColorFactor = [4]float32{1, 1, 1, 1}
		m.MetallicFactor = 0
		m.RoughnessFactor = 1
		m.NoFog = true
		m.FlatShading = flat
		gm, err := render3d.NewGPUMaterial(nil, dev, defaults, m, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUMaterial: %v", err)
		}
		defer gm.Close()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		gm.Bind(pass)
		pass.SetBindGroup(render3d.MaterialFogGroup, fogBuf.BindGroup())
		smoothMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		img := sr.Image()
		return img.RGBAAt(w/4, h/2), img.RGBAAt(3*w/4, h/2)
	}

	sL, sR := renderSmooth(false)
	fL, fR := renderSmooth(true)
	if absDiffU8(sL.R, sR.R) < 15 {
		t.Errorf("smooth normals should vary across quad: left=%v right=%v", sL, sR)
	}
	if absDiffU8(fL.R, fR.R) > 3 {
		t.Errorf("FlatShading should be uniform across planar face: left=%v right=%v", fL, fR)
	}
}

// TestRenderStateNoStaleVisibilityZAlphaHashChecks ensures no render3d shader still
// tests `visibility.z > 0u` for AlphaHash (which would falsely trigger alpha-hash
// discard when NoFog/NoToneMap/FlatShading/Dithering bits are set in visibility.z).
func TestRenderStateNoStaleVisibilityZAlphaHashChecks(t *testing.T) {
	for _, path := range []string{
		"material.go",
		"material_ext.go",
		"ibl_hdr.go",
		"material_optical.go",
		"pbr_lightmap.go",
		"pbr_hooks.go",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		if strings.Contains(string(data), "visibility.z > 0u") {
			t.Errorf("%s still contains stale `visibility.z > 0u` check; must mask bit 0 (`(visibility.z & 1u) != 0u`)", path)
		}
	}
	for name, src := range map[string]string{
		"MaterialWGSL":         render3d.MaterialWGSL,
		"ExtendedMaterialWGSL": render3d.ExtendedMaterialWGSL,
		"MaterialIBLWGSL":      render3d.MaterialIBLWGSL,
	} {
		if strings.Contains(src, "visibility.z > 0u") {
			t.Errorf("%s contains stale `visibility.z > 0u` check", name)
		}
	}
}

// TestRenderStateCustomMaterialMRTAndBlendConstantReset verifies that:
//  1. MRT ColorTargets receive non-zero PipelineRenderState write-mask/blend overrides.
//  2. A CustomMaterial using legacy CustomShaderDesc.Blend with gpu.BlendConstant resets
//     BlendConstant to {0,0,0,0} after a prior draw with a non-zero RenderState.BlendConstant.
func TestRenderStateCustomMaterialMRTAndBlendConstantReset(t *testing.T) {
	const w, h = 16, 16
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.Write(orthoTestCamera())

	const mrtWGSL = `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
struct FragOut { @location(0) c0: vec4<f32>, @location(1) c1: vec4<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> FragOut { var o: FragOut; o.c0 = vec4<f32>(1.0, 0.0, 0.0, 1.0); o.c1 = vec4<f32>(0.0, 1.0, 0.0, 1.0); return o; }
`
	mrtMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "mrt.rs",
		Language:     render3d.ShaderWGSL,
		Source:       mrtWGSL,
		CameraLayout: camBuf.Layout(),
		ColorTargets: []gpu.ColorTargetState{
			{Format: gpu.FormatRGBA8Unorm},
			{Format: gpu.FormatRGBA8Unorm},
		},
		RenderState: render3d.PipelineRenderState{
			NoColorWrite: true,
			BlendPreset:  render3d.BlendPresetPremultipliedAlpha,
		},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial MRT: %v", err)
	}
	defer mrtMat.Close()
	targets := mrtMat.ColorTargets()
	if len(targets) != 2 {
		t.Fatalf("MRT ColorTargets len = %d, want 2", len(targets))
	}
	for i, ct := range targets {
		if ct.WriteMask != gpu.ColorWriteNone {
			t.Errorf("MRT target[%d].WriteMask = %v, want ColorWriteNone", i, ct.WriteMask)
		}
		if ct.Blend == nil || ct.Blend.Color.SrcFactor != gpu.BlendOne || ct.Blend.Color.DstFactor != gpu.BlendOneMinusSrcAlpha {
			t.Errorf("MRT target[%d].Blend = %+v, want PremultipliedAlpha", i, ct.Blend)
		}
	}

	// Draw 1 sets BlendConstant = 0.5; Draw 2 uses legacy CustomShaderDesc.Blend with gpu.BlendConstant
	// and default zero BlendConstant -> must reset constant to 0 instead of inheriting 0.5.
	const solidRedWGSL = `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(1.0, 0.0, 0.0, 1.0); }
`
	constBlend := &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendConstant, DstFactor: gpu.BlendOneMinusConstant, Operation: gpu.BlendAdd},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendZero, Operation: gpu.BlendAdd},
	}
	mat1, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label: "bc.draw1", Language: render3d.ShaderWGSL, Source: solidRedWGSL,
		CameraLayout: camBuf.Layout(), ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
		RenderState: render3d.PipelineRenderState{
			Blend:         constBlend,
			BlendConstant: [4]float32{0.5, 0.5, 0.5, 1},
		},
	})
	if err != nil {
		t.Fatalf("mat1: %v", err)
	}
	defer mat1.Close()
	mat2, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label: "bc.draw2", Language: render3d.ShaderWGSL, Source: solidRedWGSL,
		CameraLayout: camBuf.Layout(), ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
		Blend: constBlend,
	})
	if err != nil {
		t.Fatalf("mat2: %v", err)
	}
	defer mat2.Close()

	quad1, err := makeQuadMeshAtZ(nil, dev, 0.5, 0.5, 0.1)
	if err != nil {
		t.Fatalf("quad1: %v", err)
	}
	defer quad1.Close()
	quad2, err := makeQuadMeshAtZ(nil, dev, 1.0, 1.0, 0.0)
	if err != nil {
		t.Fatalf("quad2: %v", err)
	}
	defer quad2.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x0000FF)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat1.Draw(pass, quad1)
	mat2.Draw(pass, quad2)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	// At corner (outside quad1), quad2 drew with BlendConstant=0 over blue (0,0,255) -> must remain blue (0,0,255), NOT purple!
	corner := sr.Image().RGBAAt(1, 1)
	if corner.R > 4 || corner.B < 250 {
		t.Fatalf("Draw 2 inherited stale BlendConstant: corner = %v, want pure blue (0,0,255)", corner)
	}
}

// TestLitPBRInstancedMorphFlatShadingAndDitheringMatchLitPBR draws the same quad through NewLitPBRInstancedMorphPipeline and NewLitPBRPipelineWithOptions and checks that PBRMaterial.FlatShading and PBRMaterial.Dithering change the instanced-morph output exactly as they change the shared lit PBR path's.
func TestLitPBRInstancedMorphFlatShadingAndDitheringMatchLitPBR(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	sideLight, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{X: -0.6, Z: -0.8}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2}},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer(side): %v", err)
	}
	darkLight, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer(dark): %v", err)
	}
	drawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{Alpha: 1}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}

	// Vertex normals diverge across a planar quad, so smooth shading varies from left to right and flat shading does not.
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals: []math3d.Vec3{
			math3d.Vec3{X: -0.9, Z: 0.4}.Norm(),
			math3d.Vec3{X: 0.9, Z: 0.4}.Norm(),
			math3d.Vec3{X: 0.9, Z: 0.4}.Norm(),
			math3d.Vec3{X: -0.9, Z: 0.4}.Norm(),
		},
		UVs:     []math3d.Vec2{{Y: 1}, {X: 1, Y: 1}, {X: 1}, {}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	refMesh, err := render3d.UploadMesh(sc, dev, quad, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	inst, err := render3d.NewInstancedMorphMesh(sc, dev, render3d.MorphMesh{Base: quad}, render3d.InstancedMorphOptions{})
	if err != nil {
		t.Fatalf("NewInstancedMorphMesh: %v", err)
	}
	if err := inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, []core.Color{core.RGB(0xffffff)}, nil, nil); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("inst.Update: %v", err)
	}
	instPipe, err := render3d.NewLitPBRInstancedMorphPipeline(sc, dev, camBuf.Layout(), sideLight.Layout(), drawBuf.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRInstancedMorphPipeline: %v", err)
	}
	refPipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), sideLight.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}

	render := func(instanced bool, lights *render3d.GPULightBuffer, mat render3d.PBRMaterial) *image.RGBA {
		drawBuf.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lights.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		if instanced {
			pass.SetPipeline(instPipe)
			inst.Draw(pass, render3d.LitPBRMorphGroup)
		} else {
			pass.SetPipeline(refPipe)
			refMesh.Draw(pass)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	lit := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Alpha: 1, Roughness: 1}
	flat := lit
	flat.FlatShading = true
	for _, tc := range []struct {
		name      string
		instanced bool
	}{{"lit_pbr", false}, {"lit_pbr_instanced_morph", true}} {
		smooth := render(tc.instanced, sideLight, lit)
		sL, sR := smooth.RGBAAt(w/4, h/2), smooth.RGBAAt(3*w/4, h/2)
		if absDiffU8(sL.R, sR.R) < 15 {
			t.Errorf("%s smooth shading should vary across the quad: left=%v right=%v", tc.name, sL, sR)
		}
		flatImg := render(tc.instanced, sideLight, flat)
		fL, fR := flatImg.RGBAAt(w/4, h/2), flatImg.RGBAAt(3*w/4, h/2)
		if absDiffU8(fL.R, fR.R) > 3 {
			t.Errorf("%s FlatShading should be uniform across the planar quad: left=%v right=%v", tc.name, fL, fR)
		}
	}
	refFlat := render(false, sideLight, flat).RGBAAt(w/2, h/2)
	instFlat := render(true, sideLight, flat).RGBAAt(w/2, h/2)
	if absDiffU8(refFlat.R, instFlat.R) > 3 || absDiffU8(refFlat.G, instFlat.G) > 3 || absDiffU8(refFlat.B, instFlat.B) > 3 {
		t.Errorf("instanced morph FlatShading = %v, want lit PBR's %v", instFlat, refFlat)
	}

	// A dark emissive gray sits between two 8-bit levels, so the debanding noise moves some pixels to the next level.
	dark := render3d.PBRMaterial{Alpha: 1, Roughness: 1, Emissive: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}}
	dithered := dark
	dithered.Dithering = true
	pixels := func(img *image.RGBA) []color.RGBA {
		out := make([]color.RGBA, 0, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				out = append(out, img.RGBAAt(x, y))
			}
		}
		return out
	}
	refDith := pixels(render(false, darkLight, dithered))
	instPlain := pixels(render(true, darkLight, dark))
	instDith := pixels(render(true, darkLight, dithered))
	changed, mismatched := 0, 0
	for i := range instDith {
		if instDith[i] != instPlain[i] {
			changed++
		}
		if absDiffU8(instDith[i].R, refDith[i].R) > 1 || absDiffU8(instDith[i].G, refDith[i].G) > 1 || absDiffU8(instDith[i].B, refDith[i].B) > 1 {
			mismatched++
		}
	}
	if changed == 0 {
		t.Errorf("instanced morph Dithering left every pixel unchanged")
	}
	if mismatched != 0 {
		t.Errorf("instanced morph Dithering differs from lit PBR's at %d of %d pixels", mismatched, len(instDith))
	}
}

// divergingNormalQuad is a planar quad filling orthoTestCamera's view whose vertex normals lean toward -X on the left and +X on the right, so smooth shading varies across it and FlatShading does not.
func divergingNormalQuad() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals: []math3d.Vec3{
			math3d.Vec3{X: -0.9, Z: 0.4}.Norm(),
			math3d.Vec3{X: 0.9, Z: 0.4}.Norm(),
			math3d.Vec3{X: 0.9, Z: 0.4}.Norm(),
			math3d.Vec3{X: -0.9, Z: 0.4}.Norm(),
		},
		UVs:     []math3d.Vec2{{Y: 1}, {X: 1, Y: 1}, {X: 1}, {}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

// imagePixels copies img's pixels in row-major order.
func imagePixels(img *image.RGBA) []color.RGBA {
	b := img.Bounds()
	out := make([]color.RGBA, 0, b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out = append(out, img.RGBAAt(x, y))
		}
	}
	return out
}

// TestLitPBRShadowFlatShadingAndDitheringMatchLitPBR draws the same quad through the directional-shadow lit PBR pipeline, with an empty shadow map so nothing is occluded, and through the plain lit PBR pipeline, and checks that PBRMaterial.FlatShading and PBRMaterial.Dithering give the same pixels on both.
func TestLitPBRShadowFlatShadingAndDitheringMatchLitPBR(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	lightDir := math3d.Vec3{X: -0.6, Z: -0.8}
	sideLight, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{
		Directional: []render3d.DirectionalLight{{Direction: lightDir, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2}},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer(side): %v", err)
	}
	darkLight, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer(dark): %v", err)
	}
	drawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{Alpha: 1}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	smOpts := render3d.DefaultShadowMapOptions()
	smOpts.Resolution = 64
	sm, err := render3d.NewDirectionalShadowMap(sc, dev, smOpts)
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	smCfg := render3d.DefaultDirectionalShadowConfig()
	smCfg.Direction = lightDir
	smCfg.OrthoSize = 4
	smCfg.DepthRange = 10
	smCfg.Resolution = 64
	if _, err := sm.Update(dev, smCfg); err != nil {
		t.Fatalf("sm.Update: %v", err)
	}
	quad, err := render3d.UploadMesh(sc, dev, divergingNormalQuad(), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	shadowPipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), sideLight.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		ShadowLayout: sm.Layout(),
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions(shadow): %v", err)
	}
	refPipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), sideLight.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}

	render := func(shadowed bool, lights *render3d.GPULightBuffer, mat render3d.PBRMaterial) []color.RGBA {
		drawBuf.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
		enc := dev.BeginEncoder()
		if shadowed {
			sp := sm.BeginShadowPass(dev, enc)
			if sp == nil {
				t.Fatal("BeginShadowPass returned nil")
			}
			sp.End()
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lights.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		if shadowed {
			pass.SetPipeline(shadowPipe)
			pass.SetBindGroup(render3d.ShadowGroup, sm.BindGroup())
		} else {
			pass.SetPipeline(refPipe)
		}
		quad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return imagePixels(sr.Image())
	}
	at := func(px []color.RGBA, x, y int) color.RGBA { return px[y*w+x] }

	lit := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Alpha: 1, Roughness: 1}
	flat := lit
	flat.FlatShading = true
	smooth := render(true, sideLight, lit)
	if absDiffU8(at(smooth, w/4, h/2).R, at(smooth, 3*w/4, h/2).R) < 15 {
		t.Errorf("shadowed smooth shading should vary across the quad: left=%v right=%v", at(smooth, w/4, h/2), at(smooth, 3*w/4, h/2))
	}
	shadowFlat := render(true, sideLight, flat)
	refFlat := render(false, sideLight, flat)
	if l, r := at(shadowFlat, w/4, h/2), at(shadowFlat, 3*w/4, h/2); absDiffU8(l.R, r.R) > 3 {
		t.Errorf("shadowed FlatShading should be uniform across the planar quad: left=%v right=%v", l, r)
	}
	if s, r := at(shadowFlat, w/2, h/2), at(refFlat, w/2, h/2); absDiffU8(s.R, r.R) > 3 || absDiffU8(s.G, r.G) > 3 || absDiffU8(s.B, r.B) > 3 {
		t.Errorf("shadowed FlatShading = %v, want lit PBR's %v", s, r)
	}

	// A dark emissive gray sits between two 8-bit levels, so the debanding noise moves some pixels to the next level.
	dark := render3d.PBRMaterial{Alpha: 1, Roughness: 1, Emissive: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}}
	dithered := dark
	dithered.Dithering = true
	refDith := render(false, darkLight, dithered)
	shadowPlain := render(true, darkLight, dark)
	shadowDith := render(true, darkLight, dithered)
	changed, mismatched := 0, 0
	for i := range shadowDith {
		if shadowDith[i] != shadowPlain[i] {
			changed++
		}
		if absDiffU8(shadowDith[i].R, refDith[i].R) > 1 || absDiffU8(shadowDith[i].G, refDith[i].G) > 1 || absDiffU8(shadowDith[i].B, refDith[i].B) > 1 {
			mismatched++
		}
	}
	if changed == 0 {
		t.Errorf("shadowed Dithering left every pixel unchanged")
	}
	if mismatched != 0 {
		t.Errorf("shadowed Dithering differs from lit PBR's at %d of %d pixels", mismatched, len(shadowDith))
	}
}

// TestLitPBRIBLFlatShadingAndDitheringMatchCPUReference draws a quad with diverging vertex normals through the image-based-lighting lit PBR pipeline and checks that with PBRMaterial.FlatShading the environment term uses the face normal everywhere, matching LinearToSRGB(EvaluateIBL) at the face normal, and that PBRMaterial.Dithering perturbs the output by at most one 8-bit level.
func TestLitPBRIBLFlatShadingAndDitheringMatchCPUReference(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	env := studioEnvironmentCubemap(16)
	sh, err := render3d.ComputeIrradianceSH(env)
	if err != nil {
		t.Fatalf("ComputeIrradianceSH: %v", err)
	}
	prefCM, err := render3d.PrefilterEnvironment(env, render3d.PrefilterOptions{BaseSize: 16, MipLevels: 4, SampleCount: 24})
	if err != nil {
		t.Fatalf("PrefilterEnvironment: %v", err)
	}
	pref, err := render3d.UploadCubemap(sc, dev, prefCM, render3d.CubemapUpload{})
	if err != nil {
		t.Fatalf("UploadCubemap: %v", err)
	}
	const intensity = 0.9
	iblBuf, err := render3d.NewGPUIBLBuffer(sc, dev, pref, render3d.NewIBLUniform(sh, pref, intensity), render3d.IBLBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUIBLBuffer: %v", err)
	}
	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	lightBuf, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	drawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{Alpha: 1}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	pipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		IBLLayout:   iblBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions(IBL): %v", err)
	}
	quad, err := render3d.UploadMesh(sc, dev, divergingNormalQuad(), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	render := func(mat render3d.PBRMaterial) []color.RGBA {
		drawBuf.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		iblBuf.Bind(pass)
		quad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return imagePixels(sr.Image())
	}
	at := func(px []color.RGBA, x, y int) color.RGBA { return px[y*w+x] }

	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.3, Z: 0.2}, Alpha: 1, Roughness: 0.8}
	smooth := render(mat)
	if l, r := at(smooth, w/4, h/2), at(smooth, 3*w/4, h/2); max(absDiffU8(l.R, r.R), absDiffU8(l.G, r.G), absDiffU8(l.B, r.B)) < 4 {
		t.Errorf("smooth image-based lighting should vary with the diverging vertex normals: left=%v right=%v", l, r)
	}
	flat := mat
	flat.FlatShading = true
	flatImg := render(flat)
	envRGB := render3d.EvaluateIBL(sh, prefCM, intensity, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, [3]float32{mat.BaseColor.X, mat.BaseColor.Y, mat.BaseColor.Z}, mat.Metallic, mat.Roughness, 1)
	srgb := render3d.LinearToSRGB(math3d.Vec3{X: envRGB[0], Y: envRGB[1], Z: envRGB[2]})
	want := [3]uint8{uint8(math.Round(float64(srgb.X) * 255)), uint8(math.Round(float64(srgb.Y) * 255)), uint8(math.Round(float64(srgb.Z) * 255))}
	for _, px := range [][2]int{{w / 4, h / 2}, {w / 2, h / 2}, {3 * w / 4, h / 2}} {
		got := at(flatImg, px[0], px[1])
		if absDiffU8(got.R, want[0]) > 6 || absDiffU8(got.G, want[1]) > 6 || absDiffU8(got.B, want[2]) > 6 {
			t.Errorf("FlatShading IBL pixel %v = %v, want about %v (face normal)", px, got, want)
		}
	}

	dithered := flat
	dithered.Dithering = true
	ditherImg := render(dithered)
	changed := 0
	for i := range ditherImg {
		if ditherImg[i] != flatImg[i] {
			changed++
		}
		if absDiffU8(ditherImg[i].R, flatImg[i].R) > 1 || absDiffU8(ditherImg[i].G, flatImg[i].G) > 1 || absDiffU8(ditherImg[i].B, flatImg[i].B) > 1 {
			t.Fatalf("IBL Dithering moved pixel %d from %v to %v, more than one 8-bit level", i, flatImg[i], ditherImg[i])
		}
	}
	if changed == 0 {
		t.Errorf("IBL Dithering left every pixel unchanged")
	}
}

// TestScalableSkinnedAndHookedPBRHonorNoFog draws a red emissive quad under full green fog through NewLitPBRScalableSkinnedPipeline and a hooked PBR material with inline fog, and checks that NoFog gives the same pixels as drawing without fog.
func TestScalableSkinnedAndHookedPBRHonorNoFog(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	lightBuf, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	heavyFog := render3d.Fog{Mode: render3d.FogLinear, Color: math3d.Vec3{Y: 1}, Start: 0, End: 0.01, MaxOpacity: 1}
	fogged, err := render3d.NewGPUFogBuffer(sc, dev, heavyFog, render3d.FogBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUFogBuffer(fogged): %v", err)
	}
	clear, err := render3d.NewGPUFogBuffer(sc, dev, render3d.Fog{}, render3d.FogBufferOptions{})
	if err != nil {
		t.Fatalf("NewGPUFogBuffer(clear): %v", err)
	}
	center := func(img *image.RGBA) color.RGBA { return img.RGBAAt(w/2, h/2) }
	near := func(a, b color.RGBA) bool {
		return absDiffU8(a.R, b.R) <= 1 && absDiffU8(a.G, b.G) <= 1 && absDiffU8(a.B, b.B) <= 1
	}

	t.Run("scalable skinned", func(t *testing.T) {
		mesh, err := render3d.UploadFullSkinnedMesh(sc, dev, makeSkinnedQuad(0, 1, 0, 0.9, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}), render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadFullSkinnedMesh: %v", err)
		}
		bones, err := render3d.NewGPUBoneTexture(sc, dev, render3d.BoneTextureOptions{JointCapacity: 4})
		if err != nil {
			t.Fatalf("NewGPUBoneTexture: %v", err)
		}
		drawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{Alpha: 1}), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		skinDraw, err := render3d.NewGPUScalableSkinDraw(sc, dev, drawBuf, bones, render3d.ScalableSkinDrawOptions{})
		if err != nil {
			t.Fatalf("NewGPUScalableSkinDraw: %v", err)
		}
		foggedEnv, err := render3d.NewGPUScalableSkinEnv(sc, dev, render3d.ScalableSkinEnvOptions{Fog: fogged})
		if err != nil {
			t.Fatalf("NewGPUScalableSkinEnv(fogged): %v", err)
		}
		clearEnv, err := render3d.NewGPUScalableSkinEnv(sc, dev, render3d.ScalableSkinEnvOptions{Fog: clear})
		if err != nil {
			t.Fatalf("NewGPUScalableSkinEnv(clear): %v", err)
		}
		pipe, err := render3d.NewLitPBRScalableSkinnedPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), skinDraw.Layout(), foggedEnv.Layout(), render3d.ScalableSkinPipelineOptions{
			DepthFormat: gpu.FormatDepth32Float,
			DoubleSided: true,
		})
		if err != nil {
			t.Fatalf("NewLitPBRScalableSkinnedPipeline: %v", err)
		}
		render := func(env *render3d.GPUScalableSkinEnv, noFog bool) color.RGBA {
			bones.BeginFrame()
			skinDraw.BeginFrame()
			if err := bones.Update(dev, []math3d.Mat4{math3d.Mat4Identity()}); err != nil {
				t.Fatalf("bones.Update: %v", err)
			}
			drawBuf.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{Alpha: 1, Roughness: 1, Emissive: math3d.Vec3{X: 1}, NoFog: noFog}))
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			lightBuf.Bind(pass)
			skinDraw.Bind(pass, render3d.PBRDrawGroup)
			env.Bind(pass, render3d.ScalableSkinEnvGroup)
			mesh.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			return center(sr.Image())
		}
		withFog := render(foggedEnv, false)
		if withFog.G < 200 || withFog.R > 50 {
			t.Fatalf("fogged scalable skinned pixel = %v, want the green fog", withFog)
		}
		noFog, want := render(foggedEnv, true), render(clearEnv, false)
		if !near(noFog, want) || noFog.R < 200 {
			t.Errorf("NoFog scalable skinned pixel = %v, want the unfogged %v", noFog, want)
		}
	})

	t.Run("hooked inline fog", func(t *testing.T) {
		quad, err := render3d.UploadMesh(sc, dev, divergingNormalQuad(), render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		base := render3d.DefaultMaterial()
		base.BaseColorFactor = [4]float32{0, 0, 0, 1}
		base.EmissiveFactor = [3]float32{1, 0, 0}
		base.DoubleSided = true
		mat, err := base.WithHooks(sc, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
			CameraLayout: camBuf.Layout(),
			LightLayout:  lightBuf.Layout(),
			InlineFog:    true,
			DepthFormat:  gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("WithHooks: %v", err)
		}
		render := func(fog render3d.Fog, noFog bool) color.RGBA {
			m := base
			m.NoFog = noFog
			if err := mat.SetMaterial(m); err != nil {
				t.Fatalf("SetMaterial: %v", err)
			}
			mat.BeginFrame()
			if err := mat.SetFog(fog); err != nil {
				t.Fatalf("SetFog: %v", err)
			}
			mat.SetModelMatrix(math3d.Mat4Identity())
			if err := mat.Sync(dev); err != nil {
				t.Fatalf("Sync: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			pass.SetBindGroup(2, lightBuf.BindGroup())
			mat.Draw(pass, quad)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			return center(sr.Image())
		}
		withFog := render(heavyFog, false)
		if withFog.G < 150 || withFog.R > 50 {
			t.Fatalf("fogged hooked PBR pixel = %v, want the green fog", withFog)
		}
		noFog, want := render(heavyFog, true), render(render3d.Fog{}, false)
		if !near(noFog, want) || noFog.R < 100 {
			t.Errorf("NoFog hooked PBR pixel = %v, want the unfogged %v", noFog, want)
		}
	})
}

// TestHookedPBRNoToneMapFlatShadingAndDithering draws through hooked PBR materials and checks Material.NoToneMap (an ACES material then matches a ToneMapNone one), Material.FlatShading (uniform shading across a quad with diverging vertex normals) and Material.Dithering (some pixels move by one 8-bit level, none by more).
func TestHookedPBRNoToneMapFlatShadingAndDithering(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(orthoTestCamera())
	quad, err := render3d.UploadMesh(sc, dev, divergingNormalQuad(), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	newHooked := func(tm render3d.ToneMapOperator) *render3d.HookedPBRMaterial {
		mat, err := render3d.DefaultMaterial().WithHooks(sc, dev, nil, render3d.PBRShaderHooks{}, render3d.HookedPBRMaterialOptions{
			CameraLayout: camBuf.Layout(),
			ToneMap:      tm,
			DepthFormat:  gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("WithHooks(%v): %v", tm, err)
		}
		return mat
	}
	aces, none := newHooked(render3d.ToneMapACES), newHooked(render3d.ToneMapNone)
	render := func(hm *render3d.HookedPBRMaterial, m render3d.Material) []color.RGBA {
		if err := hm.SetMaterial(m); err != nil {
			t.Fatalf("SetMaterial: %v", err)
		}
		hm.BeginFrame()
		hm.SetModelMatrix(math3d.Mat4Identity())
		if err := hm.Sync(dev); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		hm.Draw(pass, quad)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return imagePixels(sr.Image())
	}
	at := func(px []color.RGBA, x, y int) color.RGBA { return px[y*w+x] }
	near := func(a, b color.RGBA, tol uint8) bool {
		return absDiffU8(a.R, b.R) <= tol && absDiffU8(a.G, b.G) <= tol && absDiffU8(a.B, b.B) <= tol
	}

	// NoToneMap: a bright emissive surface tone-maps below white under ACES, and with NoToneMap encodes exactly like the ToneMapNone material.
	bright := render3d.DefaultMaterial()
	bright.BaseColorFactor = [4]float32{0, 0, 0, 1}
	bright.EmissiveFactor = [3]float32{0.6, 0.3, 0.1}
	acesPx := at(render(aces, bright), w/2, h/2)
	nonePx := at(render(none, bright), w/2, h/2)
	if near(acesPx, nonePx, 3) {
		t.Fatalf("ACES pixel %v matches ToneMapNone %v, so the test cannot tell tone mapping apart", acesPx, nonePx)
	}
	noTone := bright
	noTone.NoToneMap = true
	if got := at(render(aces, noTone), w/2, h/2); !near(got, nonePx, 1) {
		t.Errorf("ACES material with NoToneMap = %v, want the ToneMapNone pixel %v", got, nonePx)
	}

	// FlatShading: the diverging vertex normals vary the standalone key light across the quad unless the face normal replaces them.
	lit := render3d.DefaultMaterial()
	lit.BaseColorFactor = [4]float32{1, 1, 1, 1}
	lit.MetallicFactor = 0
	lit.RoughnessFactor = 1
	smooth := render(none, lit)
	if l, r := at(smooth, w/4, h/2), at(smooth, 3*w/4, h/2); near(l, r, 10) {
		t.Errorf("hooked smooth shading should vary across the quad: left=%v right=%v", l, r)
	}
	flat := lit
	flat.FlatShading = true
	flatImg := render(none, flat)
	if l, r := at(flatImg, w/4, h/2), at(flatImg, 3*w/4, h/2); !near(l, r, 3) {
		t.Errorf("hooked FlatShading should be uniform across the planar quad: left=%v right=%v", l, r)
	}

	// Dithering: a dark emissive gray sits between two 8-bit levels.
	dark := render3d.DefaultMaterial()
	dark.BaseColorFactor = [4]float32{0, 0, 0, 1}
	dark.EmissiveFactor = [3]float32{0.05, 0.05, 0.05}
	plain := render(none, dark)
	dithered := dark
	dithered.Dithering = true
	ditherImg := render(none, dithered)
	changed := 0
	for i := range ditherImg {
		if ditherImg[i] != plain[i] {
			changed++
		}
		if !near(ditherImg[i], plain[i], 1) {
			t.Fatalf("hooked Dithering moved pixel %d from %v to %v, more than one 8-bit level", i, plain[i], ditherImg[i])
		}
	}
	if changed == 0 {
		t.Errorf("hooked Dithering left every pixel unchanged")
	}
}
