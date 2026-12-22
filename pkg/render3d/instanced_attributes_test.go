package render3d_test

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func instAttrUnitQuad() render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.2, Y: -0.2, Z: 0},
			{X: 0.2, Y: -0.2, Z: 0},
			{X: 0.2, Y: 0.2, Z: 0},
			{X: -0.2, Y: 0.2, Z: 0},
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

func instAttrColoredQuad(c math3d.Vec4) render3d.ColoredMesh {
	n := math3d.Vec3{Z: 1}
	return render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: -0.25, Y: -0.25, Z: 0},
			{X: 0.25, Y: -0.25, Z: 0},
			{X: 0.25, Y: 0.25, Z: 0},
			{X: -0.25, Y: 0.25, Z: 0},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Colors:  []math3d.Vec4{c, c, c, c},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func instAttrNonIndexedTri() render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.2, Y: -0.2, Z: 0},
			{X: 0.2, Y: -0.2, Z: 0},
			{X: 0.0, Y: 0.2, Z: 0},
		},
		Normals: []math3d.Vec3{n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 0.5, Y: 1},
		},
	}
}

func TestInstanceStreamLayoutValidationAndCombining(t *testing.T) {
	// DefaultInstanceStreamLayout must exactly match InstancedMeshLayout.
	def := render3d.DefaultInstanceStreamLayout()
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultInstanceStreamLayout.Validate: %v", err)
	}
	legacy := render3d.InstancedMeshLayout()
	vb := def.VertexBufferLayout()
	if vb.Stride != legacy.Stride || vb.StepMode != gpu.StepInstance || len(vb.Attributes) != len(legacy.Attributes) {
		t.Fatalf("DefaultInstanceStreamLayout mismatch: got %#v want %#v", vb, legacy)
	}
	for i := range legacy.Attributes {
		if vb.Attributes[i] != legacy.Attributes[i] {
			t.Fatalf("attr[%d] = %#v, want %#v", i, vb.Attributes[i], legacy.Attributes[i])
		}
	}

	// PackInstanceStreamLayout computes tightly packed 4-byte aligned offsets.
	packed, err := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Name: "uv_rect", Location: 7, Format: gpu.VertexFloat32x4},
		render3d.InstanceAttributeDesc{Name: "phase", Location: 8, Format: gpu.VertexFloat32},
		render3d.InstanceAttributeDesc{Name: "palette", Location: 9, Format: gpu.VertexUint32},
		render3d.InstanceAttributeDesc{Name: "tint", Location: 10, Format: gpu.VertexUnorm8x4},
	)
	if err != nil {
		t.Fatalf("PackInstanceStreamLayout: %v", err)
	}
	if packed.Stride != 28 {
		t.Fatalf("packed stride = %d, want 28", packed.Stride)
	}
	wantOffs := []uint64{0, 16, 20, 24}
	for i, want := range wantOffs {
		if packed.Attributes[i].Offset != want {
			t.Fatalf("packed attr[%d].Offset = %d, want %d", i, packed.Attributes[i].Offset, want)
		}
	}

	// Invalid single-stream layouts.
	badStreams := []struct {
		name   string
		layout render3d.InstanceStreamLayout
	}{
		{
			name:   "empty attributes",
			layout: render3d.InstanceStreamLayout{Stride: 16},
		},
		{
			name: "zero stride",
			layout: render3d.InstanceStreamLayout{
				Stride:     0,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: 0}},
			},
		},
		{
			name: "stride not multiple of 4",
			layout: render3d.InstanceStreamLayout{
				Stride:     18,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: 0}},
			},
		},
		{
			name: "stride exceeds max 2048",
			layout: render3d.InstanceStreamLayout{
				Stride:     render3d.DefaultMaxVertexBufferArrayStride + 4,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: 0}},
			},
		},
		{
			name: "unsupported format 0",
			layout: render3d.InstanceStreamLayout{
				Stride:     16,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: 0, Offset: 0}},
			},
		},
		{
			name: "unsupported format 255",
			layout: render3d.InstanceStreamLayout{
				Stride:     16,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFormat(255), Offset: 0}},
			},
		},
		{
			name: "unaligned offset",
			layout: render3d.InstanceStreamLayout{
				Stride:     20,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: 2}},
			},
		},
		{
			name: "offset plus size exceeds stride",
			layout: render3d.InstanceStreamLayout{
				Stride:     16,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: 4}},
			},
		},
		{
			name: "offset overflow",
			layout: render3d.InstanceStreamLayout{
				Stride:     16,
				Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: math.MaxUint64 - 4}},
			},
		},
		{
			name: "duplicate location within stream",
			layout: render3d.InstanceStreamLayout{
				Stride: 32,
				Attributes: []render3d.InstanceAttributeDesc{
					{Location: 5, Format: gpu.VertexFloat32x4, Offset: 0},
					{Location: 5, Format: gpu.VertexFloat32x4, Offset: 16},
				},
			},
		},
	}
	for _, tc := range badStreams {
		t.Run("stream/"+tc.name, func(t *testing.T) {
			err := tc.layout.Validate()
			if !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
				t.Fatalf("Validate() = %v, want ErrInvalidInstanceAttribute", err)
			}
		})
	}

	// CombineVertexLayouts rejects mesh-vs-instance and instance-vs-instance collisions,
	// MaxVertexBuffers (> 8), and MaxVertexAttributes (> 16).
	if _, err := render3d.CombineVertexLayouts(render3d.MeshVertexLayout(), render3d.InstanceStreamLayout{
		Stride:     16,
		Attributes: []render3d.InstanceAttributeDesc{{Location: 2, Format: gpu.VertexFloat32x4, Offset: 0}},
	}); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("mesh/instance location collision = %v, want ErrInvalidInstanceAttribute", err)
	}

	if _, err := render3d.CombineVertexLayouts(render3d.ColoredVertexLayout(), render3d.InstanceStreamLayout{
		Stride:     16,
		Attributes: []render3d.InstanceAttributeDesc{{Location: 3, Format: gpu.VertexFloat32x4, Offset: 0}},
	}); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("colored mesh/instance location 3 collision = %v, want ErrInvalidInstanceAttribute", err)
	}

	s1, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x4})
	s2Dup, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x4})
	if _, err := render3d.CombineVertexLayouts(render3d.MeshVertexLayout(), s1, s2Dup); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("instance/instance location collision = %v, want ErrInvalidInstanceAttribute", err)
	}

	// Exceed MaxVertexBuffers (1 mesh + 8 streams = 9 > 8).
	tooManyStreams := make([]render3d.InstanceStreamLayout, 8)
	for i := range tooManyStreams {
		tooManyStreams[i], _ = render3d.PackInstanceStreamLayout(
			render3d.InstanceAttributeDesc{Location: uint32(3 + i), Format: gpu.VertexFloat32},
		)
	}
	if _, err := render3d.CombineVertexLayouts(render3d.MeshVertexLayout(), tooManyStreams...); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("exceed MaxVertexBuffers = %v, want ErrInvalidInstanceAttribute", err)
	}

	// Exceed MaxVertexAttributes (3 mesh + 14 instance = 17 > 16; also caught by @location >= 16).
	var attrs14 []render3d.InstanceAttributeDesc
	for i := range 14 {
		attrs14 = append(attrs14, render3d.InstanceAttributeDesc{Location: uint32(3 + i), Format: gpu.VertexFloat32})
	}
	if _, err := render3d.PackInstanceStreamLayout(attrs14...); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("PackInstanceStreamLayout(14 attrs reaching loc 16) = %v, want ErrInvalidInstanceAttribute", err)
	}
	// Verify CombineVertexLayoutsWithLimits also rejects exceeding a tighter MaxVertexAttributes limit.
	tightStream, err := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32},
		render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32},
		render3d.InstanceAttributeDesc{Location: 5, Format: gpu.VertexFloat32},
	)
	if err != nil {
		t.Fatalf("PackInstanceStreamLayout(tight): %v", err)
	}
	if _, err := render3d.CombineVertexLayoutsWithLimits(gpu.Limits{MaxVertexAttributes: 5}, render3d.MeshVertexLayout(), tightStream); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("exceed tight MaxVertexAttributes(5) = %v, want ErrInvalidInstanceAttribute", err)
	}

	// CustomShaderDesc.Validate wraps both ErrInvalidCustomMaterial and ErrInvalidInstanceAttribute.
	descErr := (render3d.CustomShaderDesc{
		Label:           "bad-inst",
		Language:        render3d.ShaderWGSL,
		Source:          customMatWGSLClip,
		InstanceLayouts: []render3d.InstanceStreamLayout{{Stride: 16, Attributes: []render3d.InstanceAttributeDesc{{Location: 1, Format: gpu.VertexFloat32x4}}}},
	}).Validate()
	if !errors.Is(descErr, render3d.ErrInvalidCustomMaterial) || !errors.Is(descErr, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("CustomShaderDesc.Validate = %v, want ErrInvalidCustomMaterial + ErrInvalidInstanceAttribute", descErr)
	}
}

func TestCustomMaterialTwoInstancedStreamsEndToEnd(t *testing.T) {
	const (
		width  = 96
		height = 64
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	const twoStreamWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	// Slot 1 (static transforms): mat4x4<f32> across locations 3..6
	@location(3) m0: vec4<f32>,
	@location(4) m1: vec4<f32>,
	@location(5) m2: vec4<f32>,
	@location(6) m3: vec4<f32>,
	// Slot 2 (dynamic per-frame attributes): color/UV-rect + phase/scale
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_phase_scale: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	let model = mat4x4<f32>(in.m0, in.m1, in.m2, in.m3);
	let scaled = vec4<f32>(in.pos * in.inst_phase_scale.x, 1.0);
	var out: VertexOut;
	out.clip = model * scaled;
	out.color = vec4<f32>(in.inst_color.rgb * in.inst_phase_scale.y, 1.0);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(clamp(in.color.rgb * material.gain, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
}
`

	transformLayout, err := render3d.PackInstanceStreamLayout(render3d.Mat4InstanceAttributes(3, 0)...)
	if err != nil {
		t.Fatalf("transformLayout: %v", err)
	}
	dynamicLayout, err := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Name: "color", Location: 7, Format: gpu.VertexFloat32x4},
		render3d.InstanceAttributeDesc{Name: "phase_scale", Location: 8, Format: gpu.VertexFloat32x4},
	)
	if err != nil {
		t.Fatalf("dynamicLayout: %v", err)
	}

	shaderDesc := render3d.CustomShaderDesc{
		Label:    "two-stream-instanced",
		Language: render3d.ShaderWGSL,
		Source:   twoStreamWGSL,
		Params: []render3d.ShaderParamDesc{
			{Name: "gain", Kind: render3d.ParamFloat, Default: float32(1.0)},
		},
		InstanceLayouts: []render3d.InstanceStreamLayout{transformLayout, dynamicLayout},
	}
	// Verify cross-backend compilation check passes with multi-stream instance layouts.
	if err := render3d.CompileCheckDesc(shaderDesc); err != nil {
		t.Fatalf("CompileCheckDesc: %v", err)
	}

	mat, err := render3d.NewCustomMaterial(nil, dev, shaderDesc)
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "unit-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	staticBuf, err := render3d.NewInstancedAttributeBufferWithOptions(nil, dev, transformLayout, render3d.InstancedAttributeBufferOptions{
		Label:    "static-transforms",
		Capacity: 4,
	})
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer(static): %v", err)
	}
	t.Cleanup(func() { _ = staticBuf.Close() })

	dynBuf, err := render3d.NewInstancedAttributeBufferWithOptions(nil, dev, dynamicLayout, render3d.InstancedAttributeBufferOptions{
		Label:    "dynamic-params",
		Capacity: 4,
	})
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer(dynamic): %v", err)
	}
	t.Cleanup(func() { _ = dynBuf.Close() })

	// 2 instances: left at NDC X=-0.5, right at NDC X=+0.5.
	if err := staticBuf.SetMat4Slice(3, []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -0.5, Y: 0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 0.5, Y: 0, Z: 0}),
	}); err != nil {
		t.Fatalf("SetMat4Slice: %v", err)
	}
	if err := dynBuf.SetCount(2); err != nil {
		t.Fatalf("dynBuf.SetCount: %v", err)
	}
	if err := dynBuf.SetVec4Slice(7, []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 1}, // red
		{X: 0, Y: 1, Z: 0, W: 1}, // green
	}); err != nil {
		t.Fatalf("SetVec4Slice(color): %v", err)
	}
	if err := dynBuf.SetVec4Slice(8, []math3d.Vec4{
		{X: 1, Y: 1, Z: 0, W: 0}, // scale=1, brightness=1
		{X: 1, Y: 1, Z: 0, W: 0},
	}); err != nil {
		t.Fatalf("SetVec4Slice(phase): %v", err)
	}

	geom, err := render3d.NewNamedInstancedBufferGeometry(quad,
		render3d.NamedInstanceStream{Name: "transforms", Buffer: staticBuf},
		render3d.NamedInstanceStream{Name: "dynamic", Buffer: dynBuf},
	)
	if err != nil {
		t.Fatalf("NewNamedInstancedBufferGeometry: %v", err)
	}
	if geom.StreamByName("transforms") != staticBuf || geom.StreamByName("dynamic") != dynBuf {
		t.Fatal("StreamByName lookup mismatch")
	}

	renderFrame := func() (left, center, right color.RGBA) {
		if err := geom.Upload(dev); err != nil {
			t.Fatalf("geom.Upload: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		})
		if err := mat.DrawInstancedGeometry(pass, geom); err != nil {
			t.Fatalf("DrawInstancedGeometry: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := sr.Image()
		return img.RGBAAt(width/4, height/2), img.RGBAAt(width/2, height/2), img.RGBAAt(3*width/4, height/2)
	}

	// Frame 1: both buffers upload once.
	l1, c1, r1 := renderFrame()
	if staticBuf.UploadCount() != 1 || dynBuf.UploadCount() != 1 {
		t.Fatalf("frame 1 uploads: static=%d dynamic=%d, want 1, 1", staticBuf.UploadCount(), dynBuf.UploadCount())
	}
	if !customMatNearColor(l1, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3) {
		t.Fatalf("frame 1 left = %v, want red", l1)
	}
	if !customMatNearColor(c1, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 3) {
		t.Fatalf("frame 1 center = %v, want black background", c1)
	}
	if !customMatNearColor(r1, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3) {
		t.Fatalf("frame 1 right = %v, want green", r1)
	}

	// Frame 2: update ONLY the dynamic stream (left -> blue at half brightness, right -> yellow).
	geom.BeginFrame()
	if err := dynBuf.SetVec4(0, 7, math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}); err != nil {
		t.Fatalf("SetVec4(0, color): %v", err)
	}
	if err := dynBuf.SetVec4(0, 8, math3d.Vec4{X: 1, Y: 0.5, Z: 0, W: 0}); err != nil {
		t.Fatalf("SetVec4(0, phase): %v", err)
	}
	if err := dynBuf.SetVec4(1, 7, math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1}); err != nil {
		t.Fatalf("SetVec4(1, color): %v", err)
	}

	l2, _, r2 := renderFrame()
	if staticBuf.UploadCount() != 1 {
		t.Fatalf("frame 2 static UploadCount = %d, want 1 (never re-uploaded)", staticBuf.UploadCount())
	}
	if dynBuf.UploadCount() != 2 {
		t.Fatalf("frame 2 dynamic UploadCount = %d, want 2", dynBuf.UploadCount())
	}
	if !customMatNearColor(l2, color.RGBA{R: 0, G: 0, B: 128, A: 255}, 3) {
		t.Fatalf("frame 2 left = %v, want half-blue", l2)
	}
	if !customMatNearColor(r2, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 3) {
		t.Fatalf("frame 2 right = %v, want yellow", r2)
	}

	// Frame 3: no changes -> 0 GPU uploads, and test direct CustomMaterial.DrawInstanced.
	geom.BeginFrame()
	if err := geom.Upload(dev); err != nil {
		t.Fatalf("frame 3 clean Upload: %v", err)
	}
	if staticBuf.UploadCount() != 1 || dynBuf.UploadCount() != 2 {
		t.Fatalf("frame 3 clean uploads: static=%d dynamic=%d, want 1, 2", staticBuf.UploadCount(), dynBuf.UploadCount())
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstanced(pass, quad, staticBuf, dynBuf); err != nil {
		t.Fatalf("DrawInstanced: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	img := sr.Image()
	if got := img.RGBAAt(3*width/4, height/2); !customMatNearColor(got, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 3) {
		t.Fatalf("frame 3 DrawInstanced right = %v, want yellow", got)
	}
}

func TestInstancedAttributePartialUpdatesAndTypedFormats(t *testing.T) {
	const (
		width  = 128
		height = 32
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Exercise Float32x2 (offset), Float32 (scale), Uint32 (channel selector), Unorm8x4 (tint), Float32x4 (add).
	const typedWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_xy: vec2<f32>,
	@location(4) inst_gain: f32,
	@location(5) inst_mode: u32,
	@location(6) inst_tint: vec4<f32>,
	@location(7) inst_bias: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos.x * 0.8 + in.inst_xy.x, in.pos.y * 2.5 + in.inst_xy.y, 0.0, 1.0);
	var c = in.inst_tint.rgb * in.inst_gain + in.inst_bias.rgb;
	if (in.inst_mode == 1u) {
		c = vec3<f32>(c.b, c.r, c.g); // swizzle to prove Uint32 decoded accurately
	}
	out.color = vec4<f32>(clamp(c, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

	layout, err := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Name: "xy", Location: 3, Format: gpu.VertexFloat32x2},
		render3d.InstanceAttributeDesc{Name: "gain", Location: 4, Format: gpu.VertexFloat32},
		render3d.InstanceAttributeDesc{Name: "mode", Location: 5, Format: gpu.VertexUint32},
		render3d.InstanceAttributeDesc{Name: "tint", Location: 6, Format: gpu.VertexUnorm8x4},
		render3d.InstanceAttributeDesc{Name: "bias", Location: 7, Format: gpu.VertexFloat32x4},
	)
	if err != nil {
		t.Fatalf("PackInstanceStreamLayout: %v", err)
	}
	if layout.Stride != 36 {
		t.Fatalf("layout.Stride = %d, want 36", layout.Stride)
	}

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "typed-attrs",
		Language:        render3d.ShaderWGSL,
		Source:          typedWGSL,
		InstanceLayouts: []render3d.InstanceStreamLayout{layout},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	buf, err := render3d.NewInstancedAttributeBuffer(nil, dev, layout, 4)
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer: %v", err)
	}
	t.Cleanup(func() { _ = buf.Close() })

	if err := buf.SetCount(4); err != nil {
		t.Fatalf("SetCount: %v", err)
	}
	xs := []float32{-0.75, -0.25, 0.25, 0.75}
	colors := []core.Color{
		core.RGB(0xff0000), // red
		core.RGB(0x00ff00), // green
		core.RGB(0x0000ff), // blue -> swizzled to red by mode=1
		core.RGB(0xffffff), // white * 0.5 -> gray
	}
	gains := []float32{1.0, 1.0, 1.0, 0.5}
	modes := []uint32{0, 0, 1, 0}
	for i := range 4 {
		_ = buf.SetVec2(i, 3, math3d.Vec2{X: xs[i], Y: 0})
		_ = buf.SetFloat32(i, 4, gains[i])
		_ = buf.SetUint32(i, 5, modes[i])
		_ = buf.SetColor(i, 6, colors[i])
		_ = buf.SetVec4(i, 7, math3d.Vec4{})
	}
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 1: %v", err)
	}
	if off, sz := buf.LastUploadRange(); off != 0 || sz != 4*layout.Stride {
		t.Fatalf("Upload 1 range = (%d, %d), want (0, %d)", off, sz, 4*layout.Stride)
	}

	draw := func() [4]color.RGBA {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		})
		if err := mat.DrawInstanced(pass, quad, buf); err != nil {
			t.Fatalf("DrawInstanced: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		img := sr.Image()
		return [4]color.RGBA{
			img.RGBAAt(width/8, height/2),
			img.RGBAAt(3*width/8, height/2),
			img.RGBAAt(5*width/8, height/2),
			img.RGBAAt(7*width/8, height/2),
		}
	}

	got1 := draw()
	want1 := [4]color.RGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 255},
		{R: 255, G: 0, B: 0, A: 255}, // blue swizzled by mode=1 -> (b, r, g) = (1, 0, 0)
		{R: 128, G: 128, B: 128, A: 255},
	}
	for i := range 4 {
		if !customMatNearColor(got1[i], want1[i], 3) {
			t.Fatalf("pass 1 inst %d = %v, want %v", i, got1[i], want1[i])
		}
	}

	// Partial update via SetElement on instance 1 ONLY (change green -> cyan via raw bytes).
	buf.BeginFrame()
	rec1 := make([]byte, layout.Stride)
	binary.LittleEndian.PutUint32(rec1[0:], math.Float32bits(xs[1]))
	binary.LittleEndian.PutUint32(rec1[4:], math.Float32bits(0))
	binary.LittleEndian.PutUint32(rec1[8:], math.Float32bits(1.0))
	binary.LittleEndian.PutUint32(rec1[12:], 0)
	rec1[16], rec1[17], rec1[18], rec1[19] = 0, 255, 255, 255
	if err := buf.SetElement(1, rec1); err != nil {
		t.Fatalf("SetElement(1): %v", err)
	}
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 2: %v", err)
	}
	if off, sz := buf.LastUploadRange(); off != layout.Stride || sz != layout.Stride {
		t.Fatalf("partial SetElement upload range = (%d, %d), want (%d, %d)", off, sz, layout.Stride, layout.Stride)
	}

	got2 := draw()
	if !customMatNearColor(got2[0], want1[0], 3) || !customMatNearColor(got2[2], want1[2], 3) || !customMatNearColor(got2[3], want1[3], 3) {
		t.Fatalf("unmodified instances changed after SetElement(1): %v", got2)
	}
	if !customMatNearColor(got2[1], color.RGBA{R: 0, G: 255, B: 255, A: 255}, 3) {
		t.Fatalf("updated instance 1 = %v, want cyan", got2[1])
	}

	// Partial UpdateRange covering instances 2..3.
	buf.BeginFrame()
	rangeBytes := make([]byte, 2*layout.Stride)
	// Instance 2: magenta (mode 0)
	binary.LittleEndian.PutUint32(rangeBytes[0:], math.Float32bits(xs[2]))
	binary.LittleEndian.PutUint32(rangeBytes[8:], math.Float32bits(1.0))
	rangeBytes[16], rangeBytes[17], rangeBytes[18], rangeBytes[19] = 255, 0, 255, 255
	// Instance 3: add bias (0, 0.5, 0) on top of 0 -> half green
	base3 := layout.Stride
	binary.LittleEndian.PutUint32(rangeBytes[base3+0:], math.Float32bits(xs[3]))
	binary.LittleEndian.PutUint32(rangeBytes[base3+8:], math.Float32bits(0.0))
	binary.LittleEndian.PutUint32(rangeBytes[base3+24:], math.Float32bits(0.5))
	if err := buf.UpdateRange(2, rangeBytes); err != nil {
		t.Fatalf("UpdateRange(2): %v", err)
	}
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 3: %v", err)
	}
	if off, sz := buf.LastUploadRange(); off != 2*layout.Stride || sz != 2*layout.Stride {
		t.Fatalf("UpdateRange(2) upload range = (%d, %d), want (%d, %d)", off, sz, 2*layout.Stride, 2*layout.Stride)
	}

	got3 := draw()
	if !customMatNearColor(got3[2], color.RGBA{R: 255, G: 0, B: 255, A: 255}, 3) {
		t.Fatalf("UpdateRange instance 2 = %v, want magenta", got3[2])
	}
	if !customMatNearColor(got3[3], color.RGBA{R: 0, G: 128, B: 0, A: 255}, 3) {
		t.Fatalf("UpdateRange instance 3 = %v, want half-green", got3[3])
	}
}

func TestCustomMaterialColoredAndCustomVertexLayoutWithInstances(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// 1. ColoredVertexLayout (@location(0..3)) + StepInstance stream at @location(4..5).
	const coloredInstWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) vcolor: vec4<f32>,
	@location(4) inst_offset: vec2<f32>,
	@location(5) inst_mul: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos.x + in.inst_offset.x, in.pos.y + in.inst_offset.y, 0.0, 1.0);
	out.color = in.vcolor * in.inst_mul;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	coloredLayout := render3d.ColoredVertexLayout()
	instLayout, err := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x2},
		render3d.InstanceAttributeDesc{Location: 5, Format: gpu.VertexFloat32x4},
	)
	if err != nil {
		t.Fatalf("PackInstanceStreamLayout: %v", err)
	}
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "colored-inst",
		Language:        render3d.ShaderWGSL,
		Source:          coloredInstWGSL,
		VertexLayout:    &coloredLayout,
		InstanceLayouts: []render3d.InstanceStreamLayout{instLayout},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial(colored): %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	cmesh, err := render3d.UploadColoredMesh(nil, dev, instAttrColoredQuad(math3d.Vec4{X: 1, Y: 0.5, Z: 1, W: 1}), render3d.MeshUpload{Label: "colored-quad"})
	if err != nil {
		t.Fatalf("UploadColoredMesh: %v", err)
	}
	t.Cleanup(func() { _ = cmesh.Close() })

	ibuf, err := render3d.NewInstancedAttributeBuffer(nil, dev, instLayout, 2)
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer: %v", err)
	}
	t.Cleanup(func() { _ = ibuf.Close() })

	_ = ibuf.SetCount(2)
	_ = ibuf.SetVec2(0, 4, math3d.Vec2{X: -0.4, Y: 0})
	_ = ibuf.SetVec4(0, 5, math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}) // vcolor(1,0.5,1) * (1,0,0) = (1,0,0)
	_ = ibuf.SetVec2(1, 4, math3d.Vec2{X: 0.4, Y: 0})
	_ = ibuf.SetVec4(1, 5, math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1}) // vcolor(1,0.5,1) * (0,1,0) = (0,0.5,0)
	if err := ibuf.Upload(dev); err != nil {
		t.Fatalf("Upload: %v", err)
	}

	cgeom, err := render3d.NewColoredInstancedBufferGeometry(cmesh, ibuf)
	if err != nil {
		t.Fatalf("NewColoredInstancedBufferGeometry: %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstancedGeometry(pass, cgeom); err != nil {
		t.Fatalf("DrawInstancedGeometry(colored): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	img := sr.Image()
	if got := img.RGBAAt(size*3/10, size/2); !customMatNearColor(got, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3) {
		t.Fatalf("colored inst 0 = %v, want red", got)
	}
	if got := img.RGBAAt(size*7/10, size/2); !customMatNearColor(got, color.RGBA{R: 0, G: 128, B: 0, A: 255}, 3) {
		t.Fatalf("colored inst 1 = %v, want half-green", got)
	}

	// 2. Custom VertexLayout (12-byte pos-only) + BindInstanced.
	const customVertWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) inst_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.color = in.inst_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	customVBLayout := gpu.VertexBufferLayout{
		Stride:   12,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
		},
	}
	customInstLayout, _ := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Location: 1, Format: gpu.VertexFloat32x4},
	)
	customMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "custom-vert-inst",
		Language:        render3d.ShaderWGSL,
		Source:          customVertWGSL,
		VertexLayout:    &customVBLayout,
		InstanceLayouts: []render3d.InstanceStreamLayout{customInstLayout},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial(custom vert): %v", err)
	}
	t.Cleanup(func() { _ = customMat.Close() })

	triData := make([]byte, 3*12)
	verts := [][3]float32{{-0.8, -0.8, 0}, {0.8, -0.8, 0}, {0, 0.8, 0}}
	for i, v := range verts {
		binary.LittleEndian.PutUint32(triData[i*12+0:], math.Float32bits(v[0]))
		binary.LittleEndian.PutUint32(triData[i*12+4:], math.Float32bits(v[1]))
		binary.LittleEndian.PutUint32(triData[i*12+8:], math.Float32bits(v[2]))
	}
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "custom-tri", Usage: gpu.UsageVertex, Data: triData})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	t.Cleanup(func() { _ = vb.Close() })

	cbuf, err := render3d.NewInstancedAttributeBuffer(nil, dev, customInstLayout, 1)
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer(custom): %v", err)
	}
	t.Cleanup(func() { _ = cbuf.Close() })
	_ = cbuf.SetVec4Slice(1, []math3d.Vec4{{X: 0.25, Y: 0.5, Z: 1.0, W: 1.0}})
	if err := cbuf.Upload(dev); err != nil {
		t.Fatalf("cbuf.Upload: %v", err)
	}

	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	n, err := customMat.BindInstanced(pass2, cbuf)
	if err != nil || n != 1 {
		t.Fatalf("BindInstanced = (%d, %v), want (1, nil)", n, err)
	}
	pass2.SetVertexBuffer(0, vb, 0)
	pass2.DrawInstanced(3, n, 0, 0)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if got := sr.Image().RGBAAt(size/2, size/2); !customMatNearColor(got, color.RGBA{R: 64, G: 128, B: 255, A: 255}, 3) {
		t.Fatalf("custom vertex layout pixel = %v, want (64,128,255,255)", got)
	}
}

func TestInstancedAttributeMidEncoderGrowthAndSameEncoderMultiDraw(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	const simpleInstWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_xy: vec2<f32>,
	@location(4) inst_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos.x + in.inst_xy.x, in.pos.y + in.inst_xy.y, 0.0, 1.0);
	out.color = in.inst_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	layout, _ := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x2},
		render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x4},
	)
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "growth-same-encoder",
		Language:        render3d.ShaderWGSL,
		Source:          simpleInstWGSL,
		InstanceLayouts: []render3d.InstanceStreamLayout{layout},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	rt1, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "rt1", Width: size, Height: size, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("CreateRenderTarget 1: %v", err)
	}
	t.Cleanup(func() { _ = rt1.Close() })
	rt2, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "rt2", Width: size, Height: size, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("CreateRenderTarget 2: %v", err)
	}
	t.Cleanup(func() { _ = rt2.Close() })

	baseSummary := render3d.ResourceSummary()

	// Start with capacity 1 to force growth mid-encoder.
	buf, err := render3d.NewInstancedAttributeBuffer(nil, dev, layout, 1)
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer: %v", err)
	}

	// Pass 1 in encoder: 1 red instance at center.
	_ = buf.SetCount(1)
	_ = buf.SetVec2(0, 3, math3d.Vec2{X: 0, Y: 0})
	_ = buf.SetVec4(0, 4, math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1})
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 1: %v", err)
	}

	enc := dev.BeginEncoder()
	p1 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt1.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstanced(p1, quad, buf); err != nil {
		t.Fatalf("DrawInstanced pass 1: %v", err)
	}
	p1.End()

	// Mid-encoder growth (1 -> 3 instances) WITHOUT BeginFrame(): old cap-1 buffer must stay alive!
	_ = buf.SetCount(3)
	_ = buf.SetVec2(0, 3, math3d.Vec2{X: -0.5, Y: 0})
	_ = buf.SetVec4(0, 4, math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1})
	_ = buf.SetVec2(1, 3, math3d.Vec2{X: 0, Y: 0})
	_ = buf.SetVec4(1, 4, math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1})
	_ = buf.SetVec2(2, 3, math3d.Vec2{X: 0.5, Y: 0})
	_ = buf.SetVec4(2, 4, math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1})
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 2 (growth): %v", err)
	}
	if buf.Capacity() < 3 {
		t.Fatalf("Capacity = %d, want >= 3", buf.Capacity())
	}
	// Before BeginFrame(), retired buffer is still alive and tracked.
	if got := render3d.ResourceSummary().BufferCount - baseSummary.BufferCount; got != 2 {
		t.Fatalf("mid-encoder tracked buffer delta = %d, want 2 (active + retired)", got)
	}

	p2 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt2.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstanced(p2, quad, buf); err != nil {
		t.Fatalf("DrawInstanced pass 2: %v", err)
	}
	p2.End()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	// Read back both render targets to prove Pass 1 was NOT clobbered or closed mid-encoder!
	readPixel := func(tex *gpu.Texture, x, y int) color.RGBA {
		var (
			raw  []byte
			rErr error
			done bool
		)
		dev.ReadTexture(tex, gpu.TextureRegion{X: uint32(x), Y: uint32(y), Width: 1, Height: 1}, func(rgba []byte, err error) {
			raw = append([]byte(nil), rgba...)
			rErr = err
			done = true
		})
		if !done {
			t.Fatal("ReadTexture did not complete synchronously on software device")
		}
		if rErr != nil {
			t.Fatalf("ReadTexture: %v", rErr)
		}
		return color.RGBA{R: raw[0], G: raw[1], B: raw[2], A: raw[3]}
	}
	if c := readPixel(rt1.Color, size/2, size/2); !customMatNearColor(c, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3) {
		t.Fatalf("rt1 center = %v, want red (pass 1 intact after mid-encoder growth)", c)
	}
	if c := readPixel(rt2.Color, size/2, size/2); !customMatNearColor(c, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 3) {
		t.Fatalf("rt2 center = %v, want blue", c)
	}

	// BeginFrame flushes retired buffer -> tracked buffer count drops back to 1.
	buf.BeginFrame()
	if got := render3d.ResourceSummary().BufferCount - baseSummary.BufferCount; got != 1 {
		t.Fatalf("post-BeginFrame tracked buffer delta = %d, want 1", got)
	}

	// Now test same-encoder multi-draw WITHOUT growth (capacity already >= 3):
	// Pass 1 draws 1 green instance, Pass 2 updates instance 0 to yellow in same encoder.
	_ = buf.SetCount(1)
	_ = buf.SetVec2(0, 3, math3d.Vec2{X: 0, Y: 0})
	_ = buf.SetVec4(0, 4, math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1})
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 3: %v", err)
	}
	enc2 := dev.BeginEncoder()
	p3 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt1.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstanced(p3, quad, buf); err != nil {
		t.Fatalf("DrawInstanced pass 3: %v", err)
	}
	p3.End()

	_ = buf.SetVec4(0, 4, math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1})
	if err := buf.Upload(dev); err != nil {
		t.Fatalf("Upload 4 (same-encoder no-growth): %v", err)
	}
	p4 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt2.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstanced(p4, quad, buf); err != nil {
		t.Fatalf("DrawInstanced pass 4: %v", err)
	}
	p4.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()

	if c := readPixel(rt1.Color, size/2, size/2); !customMatNearColor(c, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3) {
		t.Fatalf("same-encoder rt1 = %v, want green (not clobbered by pass 4)", c)
	}
	if c := readPixel(rt2.Color, size/2, size/2); !customMatNearColor(c, color.RGBA{R: 255, G: 255, B: 0, A: 255}, 3) {
		t.Fatalf("same-encoder rt2 = %v, want yellow", c)
	}

	// Close releases active and retired buffers with zero resource leaks.
	if err := buf.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := buf.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	afterSummary := render3d.ResourceSummary()
	if afterSummary.BufferCount != baseSummary.BufferCount || afterSummary.BufferBytes != baseSummary.BufferBytes {
		t.Fatalf("resource leak after Close: got %+v, want baseline %+v", afterSummary, baseSummary)
	}
}

func TestInstancedAttributeMismatchedCountsAndRangeDrawing(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	const wgsl = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_xy: vec2<f32>,
	@location(4) inst_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos.x + in.inst_xy.x, in.pos.y + in.inst_xy.y, 0.0, 1.0);
	out.color = in.inst_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	l1, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x2})
	l2, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x4})

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "mismatch-test",
		Language:        render3d.ShaderWGSL,
		Source:          wgsl,
		InstanceLayouts: []render3d.InstanceStreamLayout{l1, l2},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	// Use non-indexed mesh to verify DrawInstanced (non-indexed) path as well.
	tri, err := render3d.UploadMesh(nil, dev, instAttrNonIndexedTri(), render3d.MeshUpload{Label: "tri"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = tri.Close() })

	b1, err := render3d.NewInstancedAttributeBuffer(nil, dev, l1, 4)
	if err != nil {
		t.Fatalf("b1: %v", err)
	}
	t.Cleanup(func() { _ = b1.Close() })
	b2, err := render3d.NewInstancedAttributeBuffer(nil, dev, l2, 4)
	if err != nil {
		t.Fatalf("b2: %v", err)
	}
	t.Cleanup(func() { _ = b2.Close() })

	_ = b1.SetVec2Slice(3, []math3d.Vec2{{X: -0.5}, {X: 0.0}, {X: 0.5}})
	_ = b2.SetVec4Slice(4, []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}})
	_ = b1.Upload(dev)
	_ = b2.Upload(dev)

	geom, err := render3d.NewInstancedBufferGeometry(tri, b1, b2)
	if err != nil {
		t.Fatalf("NewInstancedBufferGeometry: %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	// Mismatched counts must fail Draw, DrawInstanced, and DrawInstancedGeometry.
	if err := geom.Draw(pass); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("geom.Draw(mismatch) = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := mat.DrawInstanced(pass, tri, b1, b2); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("mat.DrawInstanced(mismatch) = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := mat.DrawInstancedGeometry(pass, geom); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("mat.DrawInstancedGeometry(mismatch) = %v, want ErrInvalidInstanceAttribute", err)
	}

	// Wrong stream order / layout mismatch must fail.
	if err := mat.DrawInstanced(pass, tri, b2, b1); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("mat.DrawInstanced(swapped layouts) = %v, want ErrInvalidInstanceAttribute", err)
	}
	// Wrong stream count must fail.
	if err := mat.DrawInstanced(pass, tri, b1); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("mat.DrawInstanced(1 of 2 streams) = %v, want ErrInvalidInstanceAttribute", err)
	}

	// Explicit DrawCount <= min(3, 2) succeeds when StrictCount is false, fails when StrictCount is true,
	// and fails when DrawCount > min(3, 2).
	geom.SetDrawCount(3)
	if err := mat.DrawInstancedGeometry(pass, geom); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("DrawCount(3 > min 2) = %v, want ErrInvalidInstanceAttribute", err)
	}
	geom.SetDrawCount(2)
	geom.SetStrictCount(true)
	if err := mat.DrawInstancedGeometry(pass, geom); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("StrictCount + mismatched streams = %v, want ErrInvalidInstanceAttribute", err)
	}
	geom.SetStrictCount(false)
	// DrawRange out of bounds fails; DrawRange(1, 1) draws ONLY instance 1 (center green triangle).
	if err := mat.DrawInstancedGeometryRange(pass, geom, 1, 2); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("DrawRange(1, 2) > min 2 = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := mat.DrawInstancedGeometryRange(pass, geom, 1, 1); err != nil {
		t.Fatalf("DrawInstancedGeometryRange(1, 1): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	img := sr.Image()
	if got := img.RGBAAt(size/2, size/2); !customMatNearColor(got, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 3) {
		t.Fatalf("DrawRange(1, 1) center = %v, want green", got)
	}
	if got := img.RGBAAt(size/4, size/2); !customMatNearColor(got, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 3) {
		t.Fatalf("DrawRange(1, 1) left = %v, want black (instance 0 not drawn)", got)
	}
}

func TestInstancedAttributeScopeSurvivalAndErrorPaths(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	layout, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x4})

	// Error paths: nil device, disposed scope, negative capacity.
	if _, err := render3d.NewInstancedAttributeBuffer(nil, nil, layout, 4); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil dev = %v, want gpu.ErrDeviceLost", err)
	}
	if _, err := render3d.NewInstancedAttributeBuffer(nil, dev, layout, -1); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("negative cap = %v, want ErrInvalidInstanceAttribute", err)
	}
	// core.Effect scope survival & disposed scope error path:
	// Create & grow inside a reactive cx.Effect owned by outerScope, re-run the
	// effect (disposing its previous transient scope), verify buf survives, then
	// dispose outerScope and verify zero resource leaks.
	baseSummary := render3d.ResourceSummary()
	var (
		outerScope *core.Scope
		deadScope  *core.Scope
		tick       *core.Signal[int]
		buf        *render3d.InstancedAttributeBuffer
		createErr  error
		effectRuns int
	)

	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		deadScope = cx.Child()
		deadScope.Dispose()
		tick = core.NewSignal(cx, 0)
		cx.Effect(func() {
			n := tick.Get()
			effectRuns++
			if createErr != nil {
				return
			}
			if buf == nil {
				buf, createErr = render3d.NewInstancedAttributeBuffer(outerScope, dev, layout, 1)
				if createErr != nil {
					return
				}
			}
			buf.BeginFrame()
			if n == 0 {
				createErr = buf.SetVec4Slice(3, []math3d.Vec4{{X: 1}})
			} else {
				// Trigger growth on re-run inside a fresh reactive Effect scope.
				createErr = buf.SetVec4Slice(3, []math3d.Vec4{{X: 1}, {Y: 1}, {Z: 1}})
			}
			if createErr == nil {
				createErr = buf.Upload(dev)
			}
		})
		return core.View{}
	})

	if _, err := render3d.NewInstancedAttributeBuffer(deadScope, dev, layout, 4); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("disposed scope = %v, want ErrInvalidInstanceAttribute", err)
	}
	if createErr != nil {
		t.Fatalf("create inside Effect: %v", createErr)
	}

	// Re-run effect twice (each run disposes the prior transient Effect scope).
	tick.Set(1)
	if createErr != nil || effectRuns < 2 {
		t.Fatalf("effect re-run 1: err=%v runs=%d", createErr, effectRuns)
	}
	if !buf.Valid() || buf.Capacity() < 3 {
		t.Fatalf("after growth in Effect: valid=%v cap=%d", buf.Valid(), buf.Capacity())
	}
	tick.Set(2)
	if createErr != nil || !buf.Valid() {
		t.Fatalf("after Effect re-run 2 (transient scope disposed): err=%v valid=%v", createErr, buf.Valid())
	}
	buf.BeginFrame()
	if !buf.Valid() {
		t.Fatal("buffer became invalid after BeginFrame")
	}

	// Verify Resources() tracks under owner "instanced_attr".
	found := false
	for _, r := range render3d.Resources() {
		if r.Owner == "instanced_attr" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected instanced_attr entry in render3d.Resources()")
	}

	// Dispose outerScope: buffer becomes invalid and zero resources remain leaked!
	outerScope.Dispose()
	if buf.Valid() {
		t.Fatal("expected buffer to become invalid after outerScope.Dispose()")
	}
	if err := buf.Upload(dev); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("Upload after scope dispose = %v, want ErrInvalidInstanceAttribute", err)
	}
	afterSummary := render3d.ResourceSummary()
	if afterSummary.BufferCount != baseSummary.BufferCount || afterSummary.BufferBytes != baseSummary.BufferBytes {
		t.Fatalf("resource leak after scope dispose: got %+v, want %+v", afterSummary, baseSummary)
	}

	// Lost device error path via nsgotest gpu.View TriggerGPUDeviceLost.
	var (
		viewDev *gpu.Device
		bLost   *render3d.InstancedAttributeBuffer
		lostErr error
	)
	lostApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "inst-attr-lost-view",
			Style:  core.Style{Width: core.Pt(16), Height: core.Pt(16)},
			OnReady: func(d *gpu.Device) {
				viewDev = d
				bLost, lostErr = render3d.NewInstancedAttributeBuffer(cx, d, layout, 2)
			},
			OnFrame: func(frame *gpu.Frame) {
				frame.Submit()
			},
		})
	}, nsgotest.Size(16, 16), nsgotest.ManualFrames())
	if lostErr != nil || viewDev == nil || bLost == nil {
		t.Fatalf("lost view setup: err=%v dev=%v buf=%v", lostErr, viewDev, bLost)
	}
	lostApp.TriggerGPUDeviceLost("id:inst-attr-lost-view", nsgotest.GPULostContextLost, "context lost")
	if _, err := render3d.NewInstancedAttributeBuffer(nil, viewDev, layout, 2); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("lost dev create = %v, want gpu.ErrDeviceLost", err)
	}
	if err := bLost.Upload(viewDev); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("lost dev upload = %v, want gpu.ErrDeviceLost", err)
	}
}

func TestInstancedAttributeZeroAllocSteadyState(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	const wgsl = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.color = in.inst_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	layout, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x4})
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "zero-alloc",
		Language:        render3d.ShaderWGSL,
		Source:          wgsl,
		InstanceLayouts: []render3d.InstanceStreamLayout{layout},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	buf, err := render3d.NewInstancedAttributeBuffer(nil, dev, layout, 8)
	if err != nil {
		t.Fatalf("NewInstancedAttributeBuffer: %v", err)
	}
	t.Cleanup(func() { _ = buf.Close() })

	_ = buf.SetCount(4)
	_ = buf.SetVec4(0, 3, math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1})
	_ = buf.Upload(dev)

	geom, err := render3d.NewInstancedBufferGeometry(quad, buf)
	if err != nil {
		t.Fatalf("NewInstancedBufferGeometry: %v", err)
	}

	raw := make([]byte, layout.Stride)
	// Clean Upload must allocate 0 bytes.
	if allocs := testing.AllocsPerRun(50, func() {
		if err := geom.Upload(dev); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("clean geom.Upload allocs = %v, want 0", allocs)
	}

	// Steady-state CPU mutations (SetVec4, SetElement, UpdateRange, BeginFrame) must allocate 0 bytes.
	if allocs := testing.AllocsPerRun(50, func() {
		buf.BeginFrame()
		_ = buf.SetVec4(1, 3, math3d.Vec4{X: 0.5, Y: 0.25, Z: 0.75, W: 1})
		_ = buf.SetElement(2, raw)
		_ = buf.UpdateRange(3, raw)
	}); allocs != 0 {
		t.Fatalf("steady-state mutations allocs = %v, want 0", allocs)
	}
	_ = buf.Upload(dev)

	// Warm up a render pass and verify DrawInstancedGeometry allocates 0 bytes on steady-state draw calls.
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	for range 64 {
		if err := mat.DrawInstancedGeometry(pass, geom); err != nil {
			t.Fatal(err)
		}
	}
	if allocs := testing.AllocsPerRun(20, func() {
		if err := mat.DrawInstancedGeometry(pass, geom); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("DrawInstancedGeometry allocs = %v, want 0", allocs)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
}

func TestInstancedAttributeReviewRegressions(t *testing.T) {
	// (a) @location >= MaxVertexAttributes rejected on both InstanceStreamLayout and VertexLayout.
	for _, badLoc := range []uint32{render3d.DefaultMaxVertexAttributes, 99999} {
		s := render3d.InstanceStreamLayout{
			Stride:     16,
			Attributes: []render3d.InstanceAttributeDesc{{Location: badLoc, Format: gpu.VertexFloat32x4, Offset: 0}},
		}
		if err := s.Validate(); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
			t.Fatalf("InstanceStreamLayout(loc=%d).Validate = %v, want ErrInvalidInstanceAttribute", badLoc, err)
		}
		badVert := gpu.VertexBufferLayout{
			Stride:     16,
			StepMode:   gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{Location: badLoc, Format: gpu.VertexFloat32x4, Offset: 0}},
		}
		if _, err := render3d.CombineVertexLayouts(badVert); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
			t.Fatalf("CombineVertexLayouts(mesh loc=%d) = %v, want ErrInvalidInstanceAttribute", badLoc, err)
		}
		descErr := (render3d.CustomShaderDesc{
			Label:        "bad-loc",
			Language:     render3d.ShaderWGSL,
			Source:       customMatWGSLClip,
			VertexLayout: &badVert,
		}).Validate()
		if !errors.Is(descErr, render3d.ErrInvalidCustomMaterial) || !errors.Is(descErr, render3d.ErrInvalidInstanceAttribute) {
			t.Fatalf("CustomShaderDesc(mesh loc=%d).Validate = %v, want ErrInvalidCustomMaterial+ErrInvalidInstanceAttribute", badLoc, descErr)
		}
	}

	// (g) ShaderKage rejects InstanceLayouts and non-MeshVertexLayout VertexLayout,
	// while still allowing default (nil) or explicit MeshVertexLayout.
	instStream, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x4})
	if err := (render3d.CustomShaderDesc{
		Label:           "kage-inst",
		Language:        render3d.ShaderKage,
		Source:          customMatKageSurface,
		Params:          customMatKageParams(),
		InstanceLayouts: []render3d.InstanceStreamLayout{instStream},
	}).Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) || !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("ShaderKage with InstanceLayouts = %v, want ErrInvalidCustomMaterial+ErrInvalidInstanceAttribute", err)
	}
	coloredLayout := render3d.ColoredVertexLayout()
	if err := (render3d.CustomShaderDesc{
		Label:        "kage-colored",
		Language:     render3d.ShaderKage,
		Source:       customMatKageSurface,
		Params:       customMatKageParams(),
		VertexLayout: &coloredLayout,
	}).Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) || !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("ShaderKage with ColoredVertexLayout = %v, want ErrInvalidCustomMaterial+ErrInvalidInstanceAttribute", err)
	}
	meshLayout := render3d.MeshVertexLayout()
	if err := (render3d.CustomShaderDesc{
		Label:        "kage-mesh-layout",
		Language:     render3d.ShaderKage,
		Source:       customMatKageSurface,
		Params:       customMatKageParams(),
		VertexLayout: &meshLayout,
	}).Validate(); err != nil {
		t.Fatalf("ShaderKage with MeshVertexLayout = %v, want nil", err)
	}

	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	quad, err := render3d.UploadMesh(nil, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	// (b) CustomMaterial.Draw refuses instanced and non-MeshVertexLayout materials (draws nothing).
	const instOnlyWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos * 4.0, 1.0);
	out.color = in.inst_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(1.0, 0.0, 0.0, 1.0);
}
`
	instMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "inst-refuse-draw",
		Language:        render3d.ShaderWGSL,
		Source:          instOnlyWGSL,
		InstanceLayouts: []render3d.InstanceStreamLayout{instStream},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial(inst): %v", err)
	}
	t.Cleanup(func() { _ = instMat.Close() })

	const coloredOnlyWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) vcolor: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos * 4.0, 1.0);
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(0.0, 1.0, 0.0, 1.0);
}
`
	coloredMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "colored-refuse-draw",
		Language:     render3d.ShaderWGSL,
		Source:       coloredOnlyWGSL,
		VertexLayout: &coloredLayout,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial(colored): %v", err)
	}
	t.Cleanup(func() { _ = coloredMat.Close() })

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x112233)}},
	})
	instMat.Draw(pass, quad)
	coloredMat.Draw(pass, quad)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if got := sr.Image().RGBAAt(size/2, size/2); got != (color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff}) {
		t.Fatalf("Draw on instanced/colored material mutated pixels: got %v, want clear color", got)
	}

	// (c) Un-uploaded SetCount(N > Capacity) draw rejection across all draw entry points.
	smallBuf, err := render3d.NewInstancedAttributeBuffer(nil, dev, instStream, 2)
	if err != nil {
		t.Fatalf("smallBuf: %v", err)
	}
	t.Cleanup(func() { _ = smallBuf.Close() })
	if err := smallBuf.SetCount(5); err != nil {
		t.Fatalf("SetCount(5): %v", err)
	}
	geom, err := render3d.NewInstancedBufferGeometry(quad, smallBuf)
	if err != nil {
		t.Fatalf("NewInstancedBufferGeometry: %v", err)
	}
	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := geom.Draw(pass2); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("geom.Draw before Upload = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := geom.DrawRange(pass2, 1, 2); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("geom.DrawRange([1,3) > cap 2) before Upload = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := instMat.DrawInstanced(pass2, quad, smallBuf); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("DrawInstanced before Upload = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := instMat.DrawInstancedGeometry(pass2, geom); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("DrawInstancedGeometry before Upload = %v, want ErrInvalidInstanceAttribute", err)
	}
	if _, err := instMat.BindInstanced(pass2, smallBuf); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("BindInstanced before Upload = %v, want ErrInvalidInstanceAttribute", err)
	}
	// Once uploaded, capacity grows to >= 5 and draw succeeds.
	if err := smallBuf.Upload(dev); err != nil {
		t.Fatalf("Upload after SetCount(5): %v", err)
	}
	if err := instMat.DrawInstancedGeometry(pass2, geom); err != nil {
		t.Fatalf("DrawInstancedGeometry after Upload: %v", err)
	}
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()

	// (e) SetData/UpdateRange caller slice mutation isolation, SetCount(0) + shrink-then-grow
	// dirty range clamping, typed setter format mismatches, and core.Transparent Unorm8x4 mapping.
	mixLayout, err := render3d.PackInstanceStreamLayout(
		render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x2},
		render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexUnorm8x4},
	)
	if err != nil {
		t.Fatalf("mixLayout: %v", err)
	}
	mixBuf, err := render3d.NewInstancedAttributeBuffer(nil, dev, mixLayout, 4)
	if err != nil {
		t.Fatalf("mixBuf: %v", err)
	}
	t.Cleanup(func() { _ = mixBuf.Close() })

	srcBytes := make([]byte, 2*mixLayout.Stride)
	binary.LittleEndian.PutUint32(srcBytes[0:], math.Float32bits(1.5))
	if err := mixBuf.SetData(srcBytes); err != nil {
		t.Fatalf("SetData: %v", err)
	}
	// Mutating caller slice must not affect mixBuf.Data().
	binary.LittleEndian.PutUint32(srcBytes[0:], math.Float32bits(99.0))
	if got := math.Float32frombits(binary.LittleEndian.Uint32(mixBuf.Data()[0:])); got != 1.5 {
		t.Fatalf("SetData aliased caller slice: got %v, want 1.5", got)
	}
	_ = mixBuf.Upload(dev)
	mixBuf.BeginFrame()

	rangeSlice := make([]byte, mixLayout.Stride)
	binary.LittleEndian.PutUint32(rangeSlice[0:], math.Float32bits(3.25))
	if err := mixBuf.UpdateRange(1, rangeSlice); err != nil {
		t.Fatalf("UpdateRange: %v", err)
	}
	binary.LittleEndian.PutUint32(rangeSlice[0:], math.Float32bits(-7.0))
	if got := math.Float32frombits(binary.LittleEndian.Uint32(mixBuf.Data()[mixLayout.Stride:])); got != 3.25 {
		t.Fatalf("UpdateRange aliased caller slice: got %v, want 3.25", got)
	}

	// Shrink-then-grow dirty range clamping and SetCount(0).
	if err := mixBuf.SetCount(1); err != nil {
		t.Fatalf("SetCount(1): %v", err)
	}
	if mixBuf.Dirty() {
		s, e := mixBuf.DirtyRange()
		t.Fatalf("expected dirty range clamped empty after shrinking past dirty instance 1, got [%d,%d)", s, e)
	}
	if err := mixBuf.SetCount(3); err != nil {
		t.Fatalf("SetCount(3): %v", err)
	}
	if s, e := mixBuf.DirtyRange(); s != int(mixLayout.Stride) || e != int(3*mixLayout.Stride) {
		t.Fatalf("shrink-then-grow DirtyRange = [%d,%d), want [%d,%d)", s, e, mixLayout.Stride, 3*mixLayout.Stride)
	}
	if err := mixBuf.SetCount(0); err != nil {
		t.Fatalf("SetCount(0): %v", err)
	}
	if mixBuf.Dirty() || mixBuf.Count() != 0 {
		t.Fatalf("after SetCount(0): dirty=%v count=%d", mixBuf.Dirty(), mixBuf.Count())
	}

	// Typed setter format mismatch + core.Transparent Unorm8x4 == [0,0,0,0].
	_ = mixBuf.SetCount(2)
	if err := mixBuf.SetVec4(0, 3, math3d.Vec4{}); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("SetVec4 on Float32x2 = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := mixBuf.SetFloat32(0, 4, 1.0); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("SetFloat32 on Unorm8x4 = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := mixBuf.SetMat4(0, 3, math3d.Mat4Identity()); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("SetMat4 on non-mat4 layout = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := mixBuf.SetColor(0, 4, core.Transparent); err != nil {
		t.Fatalf("SetColor(Transparent): %v", err)
	}
	if err := mixBuf.SetColorSlice(4, []core.Color{core.Transparent, core.RGB(0x123456)}); err != nil {
		t.Fatalf("SetColorSlice: %v", err)
	}
	rawMix := mixBuf.Data()
	for b := range 4 {
		if rawMix[8+b] != 0 {
			t.Fatalf("core.Transparent Unorm8x4 byte[%d] = %d, want 0", b, rawMix[8+b])
		}
	}
	if rawMix[mixLayout.Stride+8] != 0x12 || rawMix[mixLayout.Stride+9] != 0x34 || rawMix[mixLayout.Stride+10] != 0x56 || rawMix[mixLayout.Stride+11] != 0xff {
		t.Fatalf("SetColorSlice RGB bytes = %x, want 123456ff", rawMix[mixLayout.Stride+8:mixLayout.Stride+12])
	}

	// (f) Growth doubling clamps cleanly to MaxCapacity / MaxBufferSize instead of overshooting.
	cappedBuf, err := render3d.NewInstancedAttributeBufferWithOptions(nil, dev, instStream, render3d.InstancedAttributeBufferOptions{
		Label:       "capped",
		Capacity:    6,
		MaxCapacity: 10,
	})
	if err != nil {
		t.Fatalf("cappedBuf: %v", err)
	}
	t.Cleanup(func() { _ = cappedBuf.Close() })
	// Growing from 6 to 9 would double to 12 (> 10), so Upload must clamp to 10 and succeed.
	if err := cappedBuf.SetCount(9); err != nil {
		t.Fatalf("cappedBuf.SetCount(9): %v", err)
	}
	if err := cappedBuf.Upload(dev); err != nil {
		t.Fatalf("cappedBuf.Upload(9) failed due to doubling overshoot: %v", err)
	}
	if cappedBuf.Capacity() != 10 {
		t.Fatalf("cappedBuf.Capacity() = %d, want 10 (clamped)", cappedBuf.Capacity())
	}
	if err := cappedBuf.SetCount(11); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("cappedBuf.SetCount(11 > MaxCapacity 10) = %v, want ErrInvalidInstanceAttribute", err)
	}
	// Exceeding real device MaxBufferSize is also rejected cleanly without allocating.
	if maxBuf := dev.Limits().MaxBufferSize; maxBuf > 0 {
		tooBig := int(maxBuf/instStream.Stride) + 1
		if err := smallBuf.SetCount(tooBig); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
			t.Fatalf("SetCount(%d > MaxBufferSize) = %v, want ErrInvalidInstanceAttribute", tooBig, err)
		}
	}

	// (h) Mixed-device InstancedBufferGeometry rejection & unrelated live device Upload rejection.
	srOther := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(srOther.Close)
	otherDev := srOther.Device()
	otherStreamLayout, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x4})
	otherBuf, err := render3d.NewInstancedAttributeBuffer(nil, otherDev, otherStreamLayout, 2)
	if err != nil {
		t.Fatalf("otherBuf: %v", err)
	}
	t.Cleanup(func() { _ = otherBuf.Close() })
	if _, err := render3d.NewInstancedBufferGeometry(quad, smallBuf, otherBuf); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("mixed-device InstancedBufferGeometry = %v, want ErrInvalidInstanceAttribute", err)
	}
	if err := smallBuf.Upload(otherDev); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("Upload with unrelated live device = %v, want gpu.ErrInvalidDescriptor", err)
	}
}

func TestInstancedAttributeRetainedSurvivesDeviceLossAndRestore(t *testing.T) {
	const size = 48
	const wgsl = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos * 4.0, 1.0);
	out.color = in.inst_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	layout, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x4})
	var (
		mesh  *render3d.GPUMesh
		mat   *render3d.CustomMaterial
		ibuf  *render3d.InstancedAttributeBuffer
		geom  *render3d.InstancedBufferGeometry
		curDv *gpu.Device
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "retained-inst-view",
			Style:  core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			OnReady: func(dev *gpu.Device) {
				curDv = dev
				if mesh == nil {
					var err error
					mesh, err = render3d.UploadMesh(cx, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "quad", Retained: true})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
					mat, err = render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
						Label:           "retained-inst-mat",
						Language:        render3d.ShaderWGSL,
						Source:          wgsl,
						Retained:        true,
						InstanceLayouts: []render3d.InstanceStreamLayout{layout},
					})
					if err != nil {
						t.Fatalf("NewCustomMaterial: %v", err)
					}
					ibuf, err = render3d.NewInstancedAttributeBufferWithOptions(cx, dev, layout, render3d.InstancedAttributeBufferOptions{
						Label:    "retained-inst-buf",
						Capacity: 2,
						Retained: true,
					})
					if err != nil {
						t.Fatalf("NewInstancedAttributeBuffer: %v", err)
					}
					_ = ibuf.SetVec4Slice(3, []math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}})
					if err := ibuf.Upload(dev); err != nil {
						t.Fatalf("initial Upload: %v", err)
					}
					geom, err = render3d.NewInstancedBufferGeometry(mesh, ibuf)
					if err != nil {
						t.Fatalf("NewInstancedBufferGeometry: %v", err)
					}
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x000000))
				if err := mat.DrawInstancedGeometry(pass, geom); err != nil {
					t.Errorf("DrawInstancedGeometry: %v", err)
				}
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:retained-inst-view")
	if err != nil {
		t.Fatalf("GPUReadPixels before loss: %v", err)
	}
	wantPixel(t, img, size/2, size/2, color.RGBA{R: 255, G: 0, B: 0, A: 255})

	app.TriggerGPUDeviceLost("id:retained-inst-view", nsgotest.GPULostContextLost, "context lost")
	if ibuf.Valid() {
		t.Fatal("retained InstancedAttributeBuffer still valid while device lost")
	}

	app.RestoreGPUDevice("id:retained-inst-view")
	if !ibuf.Valid() {
		t.Fatal("retained InstancedAttributeBuffer not valid after device restore")
	}
	app.Advance(16 * time.Millisecond)
	img, err = app.GPUReadPixels("id:retained-inst-view")
	if err != nil {
		t.Fatalf("GPUReadPixels after restore: %v", err)
	}
	wantPixel(t, img, size/2, size/2, color.RGBA{R: 255, G: 0, B: 0, A: 255})

	// Updating and uploading (including growth!) on the restored device must rebind cleanly.
	var (
		uploadCalled bool
		uploadErr    error
	)
	app.Post(func() {
		uploadCalled = true
		ibuf.BeginFrame()
		_ = ibuf.SetVec4Slice(3, []math3d.Vec4{
			{X: 0, Y: 1, Z: 0, W: 1},
			{X: 0, Y: 1, Z: 0, W: 1},
			{X: 0, Y: 1, Z: 0, W: 1},
		})
		uploadErr = ibuf.Upload(curDv)
	})
	app.Settle()
	if !uploadCalled {
		t.Fatal("expected post-restore upload callback to execute")
	}
	if uploadErr != nil {
		t.Fatalf("Upload after device restore failed: %v", uploadErr)
	}
	app.Advance(16 * time.Millisecond)
	img, err = app.GPUReadPixels("id:retained-inst-view")
	if err != nil {
		t.Fatalf("GPUReadPixels after post-restore upload: %v", err)
	}
	wantPixel(t, img, size/2, size/2, color.RGBA{R: 0, G: 255, B: 0, A: 255})
}

func TestInstancedAttributeStepRateGreaterThanOne(t *testing.T) {
	const (
		width  = 128
		height = 32
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	const stepRateWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_xy: vec2<f32>,
	@location(4) group_color: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos.x * 0.8 + in.inst_xy.x, in.pos.y * 2.5 + in.inst_xy.y, 0.0, 1.0);
	out.color = in.group_color;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`
	posLayout, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 3, Format: gpu.VertexFloat32x2})
	colorLayout, _ := render3d.PackInstanceStreamLayout(render3d.InstanceAttributeDesc{Location: 4, Format: gpu.VertexFloat32x4})
	colorLayout.StepRate = 2 // 1 color per 2 instances

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:           "steprate-2",
		Language:        render3d.ShaderWGSL,
		Source:          stepRateWGSL,
		InstanceLayouts: []render3d.InstanceStreamLayout{posLayout, colorLayout},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, instAttrUnitQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	posBuf, err := render3d.NewInstancedAttributeBuffer(nil, dev, posLayout, 4)
	if err != nil {
		t.Fatalf("posBuf: %v", err)
	}
	t.Cleanup(func() { _ = posBuf.Close() })
	colBuf, err := render3d.NewInstancedAttributeBuffer(nil, dev, colorLayout, 2)
	if err != nil {
		t.Fatalf("colBuf: %v", err)
	}
	t.Cleanup(func() { _ = colBuf.Close() })

	_ = posBuf.SetVec2Slice(3, []math3d.Vec2{{X: -0.75}, {X: -0.25}, {X: 0.25}, {X: 0.75}})
	_ = colBuf.SetVec4Slice(4, []math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}}) // only 1 element for 4 instances (need ceil(4/2)=2)
	_ = posBuf.Upload(dev)
	_ = colBuf.Upload(dev)

	geom, err := render3d.NewInstancedBufferGeometry(quad, posBuf, colBuf)
	if err != nil {
		t.Fatalf("NewInstancedBufferGeometry: %v", err)
	}
	if _, err := geom.InstanceCount(); !errors.Is(err, render3d.ErrInvalidInstanceAttribute) {
		t.Fatalf("InstanceCount(StepRate=2 with 1 of 2 elements) = %v, want ErrInvalidInstanceAttribute", err)
	}

	// Provide 2 elements for 4 instances -> instances 0,1 red; instances 2,3 blue.
	_ = colBuf.SetVec4Slice(4, []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 0, Y: 0, Z: 1, W: 1},
	})
	_ = colBuf.Upload(dev)

	if n, err := geom.InstanceCount(); err != nil || n != 4 {
		t.Fatalf("InstanceCount(StepRate=2) = (%d, %v), want (4, nil)", n, err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
	})
	if err := mat.DrawInstancedGeometry(pass, geom); err != nil {
		t.Fatalf("DrawInstancedGeometry(StepRate=2): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	img := sr.Image()
	want := [4]color.RGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 0, B: 255, A: 255},
		{R: 0, G: 0, B: 255, A: 255},
	}
	xs := [4]int{width / 8, 3 * width / 8, 5 * width / 8, 7 * width / 8}
	for i := range 4 {
		if got := img.RGBAAt(xs[i], height/2); !customMatNearColor(got, want[i], 3) {
			t.Fatalf("StepRate=2 inst %d = %v, want %v", i, got, want[i])
		}
	}
}

func TestCustomMaterialSurvivesReactiveEffectReruns(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	texA, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{255, 0, 0, 255},
	}, render3d.TextureUpload{Label: "texA"})
	if err != nil {
		t.Fatalf("texA: %v", err)
	}
	t.Cleanup(func() { _ = texA.Close() })
	texB, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{0, 255, 0, 255},
	}, render3d.TextureUpload{Label: "texB"})
	if err != nil {
		t.Fatalf("texB: %v", err)
	}
	t.Cleanup(func() { _ = texB.Close() })

	baseSummary := render3d.ResourceSummary()
	var (
		outerScope *core.Scope
		tick       *core.Signal[int]
		mat        *render3d.CustomMaterial
		effectErr  error
	)
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		tick = core.NewSignal(cx, 0)
		cx.Effect(func() {
			n := tick.Get()
			if effectErr != nil {
				return
			}
			if mat == nil {
				mat, effectErr = render3d.NewCustomMaterial(outerScope, dev, render3d.CustomShaderDesc{
					Label:    "effect-mat",
					Language: render3d.ShaderWGSL,
					Source:   customMatWGSLClip,
					Params:   customMatWGSLParams(),
				})
				if effectErr != nil {
					return
				}
			}
			if n == 1 {
				effectErr = mat.SetTexture("albedo", texA, nil)
			} else if n == 2 {
				effectErr = mat.SetTexture("albedo", texB, nil)
			}
			if effectErr == nil {
				effectErr = mat.Sync(dev)
			}
		})
		return core.View{}
	})
	if effectErr != nil {
		t.Fatalf("initial effect: %v", effectErr)
	}
	tick.Set(1)
	if effectErr != nil || !mat.Valid() {
		t.Fatalf("effect run 1 (bind texA): err=%v valid=%v", effectErr, mat.Valid())
	}
	tick.Set(2)
	if effectErr != nil || !mat.Valid() {
		t.Fatalf("effect run 2 (bind texB): err=%v valid=%v", effectErr, mat.Valid())
	}
	tick.Set(3)
	if effectErr != nil || !mat.Valid() {
		t.Fatalf("effect run 3 (transient scope disposed): err=%v valid=%v", effectErr, mat.Valid())
	}

	outerScope.Dispose()
	if mat.Valid() {
		t.Fatal("expected CustomMaterial invalid after outerScope.Dispose()")
	}
	afterSummary := render3d.ResourceSummary()
	if afterSummary != baseSummary {
		t.Fatalf("resource leak after CustomMaterial outerScope.Dispose(): got %+v, want %+v", afterSummary, baseSummary)
	}
}
