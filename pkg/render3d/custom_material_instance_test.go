package render3d_test

import (
	"bytes"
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

func TestCustomMaterialInstancesCarryTheirOwnValues(t *testing.T) {
	const size = 16
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:    "shared",
		Language: render3d.ShaderWGSL,
		Source:   customMatWGSLClip,
		Params: []render3d.ShaderParamDesc{
			{Name: "intensity", Kind: render3d.ParamFloat, Default: float32(1.0)},
			{Name: "light_dir", Kind: render3d.ParamVec3, Default: math3d.Vec3{Z: 1}},
			{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xff0000)},
			{Name: "albedo", Kind: render3d.ParamTexture},
		},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	quad, err := render3d.UploadMesh(nil, dev, customMatClipQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	a, err := mat.NewInstance(nil, dev)
	if err != nil {
		t.Fatalf("NewInstance a: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	b, err := mat.NewInstance(nil, dev)
	if err != nil {
		t.Fatalf("NewInstance b: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if a.Material() != mat || !bytes.Equal(a.UniformBytes(), mat.UniformBytes()) || a.ByteSize() != uint64(mat.UniformSize()) {
		t.Fatal("a new instance does not start with its material's values")
	}

	draw := func(d interface {
		Draw(*gpu.RenderPass, *render3d.GPUMesh)
	}) color.RGBA {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		})
		d.Draw(pass, quad)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software device: %v", err)
		}
		return sr.Image().RGBAAt(size/2, size/2)
	}
	sync := func(syncers ...interface{ Sync(*gpu.Device) error }) {
		t.Helper()
		for _, s := range syncers {
			if err := s.Sync(dev); err != nil {
				t.Fatalf("Sync: %v", err)
			}
		}
	}
	red := color.RGBA{R: 255, A: 255}
	green := color.RGBA{G: 255, A: 255}
	halfBlue := color.RGBA{B: 128, A: 255}

	if err := a.SetColor("tint", core.RGB(0x00ff00)); err != nil {
		t.Fatalf("a.SetColor: %v", err)
	}
	sync(mat, a, b)
	if got := draw(a); !customMatNearColor(got, green, 3) {
		t.Fatalf("instance a = %v, want green", got)
	}
	if got := draw(b); !customMatNearColor(got, red, 3) {
		t.Fatalf("instance b = %v, want the material's red", got)
	}
	if got := draw(mat); !customMatNearColor(got, red, 3) {
		t.Fatalf("material = %v, want red: an instance changed it", got)
	}

	// The instances follow the material's texture, while their uniform values stay their own.
	blueTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{0, 0, 255, 255}}, render3d.TextureUpload{Label: "blue"})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	t.Cleanup(func() { _ = blueTex.Close() })
	if err := mat.SetTexture("albedo", blueTex, nil); err != nil {
		t.Fatalf("SetTexture: %v", err)
	}
	if err := b.ApplyMap(map[string]any{"tint": "#ffffff", "intensity": 0.5}); err != nil {
		t.Fatalf("b.ApplyMap: %v", err)
	}
	sync(mat, a, b)
	if got := draw(b); !customMatNearColor(got, halfBlue, 3) {
		t.Fatalf("instance b after texture swap = %v, want half blue", got)
	}
	if got := draw(a); !customMatNearColor(got, color.RGBA{A: 255}, 3) {
		t.Fatalf("instance a after texture swap = %v, want black (green tint on blue)", got)
	}

	// A texture key is refused and leaves every value as it was.
	before := b.UniformBytes()
	if err := b.ApplyMap(map[string]any{"intensity": 1.0, "albedo": blueTex}); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("ApplyMap with a texture: err = %v, want ErrInvalidCustomMaterial", err)
	}
	if !bytes.Equal(before, b.UniformBytes()) {
		t.Fatal("a refused ApplyMap changed the instance's values")
	}
	if err := b.SetFloat("missing", 1); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("SetFloat on an undeclared parameter: err = %v", err)
	}
	if err := b.SetVec2("tint", math3d.Vec2{}); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("SetVec2 on a color parameter: err = %v", err)
	}

	// Reset takes the material's values again; an unchanged instance syncs without allocating.
	b.Reset()
	if !bytes.Equal(b.UniformBytes(), mat.UniformBytes()) {
		t.Fatal("Reset did not copy the material's values")
	}
	sync(b)
	if allocs := testing.AllocsPerRun(20, func() {
		b.Reset()
		_ = b.SetFloat("intensity", 1)
		_ = b.Sync(dev)
	}); allocs != 0 {
		t.Fatalf("steady-state instance update allocated %v times, want 0", allocs)
	}

	if err := a.Close(); err != nil || a.Valid() {
		t.Fatalf("Close: err %v, valid %v", err, a.Valid())
	}
	if err := a.SetFloat("intensity", 1); err == nil {
		t.Fatal("SetFloat on a closed instance succeeded")
	}
	_ = mat.Close()
	if b.Valid() {
		t.Fatal("an instance stayed valid after its material closed")
	}
	if _, err := mat.NewInstance(nil, dev); err == nil {
		t.Fatal("NewInstance of a closed material succeeded")
	}
}

func TestCustomMaterialNewInstanceNeedsUniforms(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{Label: "textures-only", Language: render3d.ShaderWGSL, Source: customMatWGSLTextureOnly, Params: []render3d.ShaderParamDesc{{Name: "albedo", Kind: render3d.ParamTexture}}})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	if _, err := mat.NewInstance(nil, dev); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("NewInstance without uniform parameters: err = %v, want ErrInvalidCustomMaterial", err)
	}
	var nilMat *render3d.CustomMaterial
	if _, err := nilMat.NewInstance(nil, dev); err == nil {
		t.Fatal("NewInstance on a nil material succeeded")
	}
}

const customMatWGSLTextureOnly = `
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(2) uv: vec2<f32>) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(pos, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSample(albedo, albedo_sampler, in.uv);
}
`

const customMatWGSLStorageScale = `
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(pos, 1.0);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(palette[0].rgb * material.scale * material.xform[0][0], 1.0);
}
`

func TestCustomMaterialInstanceMatricesAndStorageBuffers(t *testing.T) {
	const size = 16
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:    "storage-instances",
		Language: render3d.ShaderWGSL,
		Source:   customMatWGSLStorageScale,
		Params: []render3d.ShaderParamDesc{
			{Name: "scale", Kind: render3d.ParamFloat, Default: float32(1.0)},
			{Name: "xform", Kind: render3d.ParamMat4, Default: math3d.Mat4Identity()},
			{Name: "palette", Kind: render3d.ParamStorageBuffer},
		},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	quad, err := render3d.UploadMesh(nil, dev, customMatClipQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })
	palette := func(r, g, b float32) *gpu.Buffer {
		t.Helper()
		raw := make([]byte, 16)
		for i, v := range []float32{r, g, b, 1} {
			binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(v))
		}
		buf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "palette", Size: 16, Usage: gpu.UsageStorage | gpu.UsageCopyDst, Data: raw})
		if err != nil {
			t.Fatalf("CreateBuffer: %v", err)
		}
		t.Cleanup(func() { _ = buf.Close() })
		return buf
	}
	red, green := palette(1, 0, 0), palette(0, 1, 0)
	if err := mat.SetStorageBuffer("palette", red); err != nil {
		t.Fatalf("SetStorageBuffer: %v", err)
	}

	inst, err := mat.NewInstance(nil, dev)
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	draw := func(d interface {
		Draw(*gpu.RenderPass, *render3d.GPUMesh)
	}) color.RGBA {
		t.Helper()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		})
		d.Draw(pass, quad)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software device: %v", err)
		}
		return sr.Image().RGBAAt(size/2, size/2)
	}
	sync := func(syncers ...interface{ Sync(*gpu.Device) error }) {
		t.Helper()
		for _, s := range syncers {
			if err := s.Sync(dev); err != nil {
				t.Fatalf("Sync: %v", err)
			}
		}
	}

	// A matrix set on the instance stays the instance's.
	if err := inst.SetMat4("xform", math3d.Scale(math3d.Vec3{X: 0.5, Y: 1, Z: 1})); err != nil {
		t.Fatalf("SetMat4: %v", err)
	}
	if err := inst.SetMat3("xform", math3d.Mat3Identity()); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("SetMat3 on a mat4 parameter: err = %v, want ErrInvalidCustomMaterial", err)
	}
	sync(mat, inst)
	if got := draw(inst); !customMatNearColor(got, color.RGBA{R: 128, A: 255}, 3) {
		t.Fatalf("instance = %v, want half red", got)
	}
	if got := draw(mat); !customMatNearColor(got, color.RGBA{R: 255, A: 255}, 3) {
		t.Fatalf("material = %v, want red: the instance changed it", got)
	}

	// The instance follows the material's storage buffer and refuses one of its own.
	if err := mat.SetStorageBuffer("palette", green); err != nil {
		t.Fatalf("SetStorageBuffer: %v", err)
	}
	sync(mat, inst)
	if got := draw(inst); !customMatNearColor(got, color.RGBA{G: 128, A: 255}, 3) {
		t.Fatalf("instance after the material's storage buffer swap = %v, want half green", got)
	}
	before := inst.UniformBytes()
	if err := inst.ApplyMap(map[string]any{"scale": 0.25, "palette": red}); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("ApplyMap with a storage buffer: err = %v, want ErrInvalidCustomMaterial", err)
	}
	if !bytes.Equal(before, inst.UniformBytes()) {
		t.Fatal("a refused ApplyMap changed the instance's values")
	}

	// ApplyMap on the material sets matrices and storage buffers alike.
	if err := mat.ApplyMap(map[string]any{"xform": math3d.Scale(math3d.Vec3{X: 0.25, Y: 1, Z: 1}), "palette": red}); err != nil {
		t.Fatalf("material ApplyMap: %v", err)
	}
	sync(mat)
	if got := draw(mat); !customMatNearColor(got, color.RGBA{R: 64, A: 255}, 3) {
		t.Fatalf("material after ApplyMap = %v, want quarter red", got)
	}
}
