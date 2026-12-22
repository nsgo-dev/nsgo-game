package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const testDepthWriteWGSL = `
struct DepthUniform {
	view_proj: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> cam: DepthUniform;

struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VSIn) -> @builtin(position) vec4<f32> {
	return cam.view_proj * vec4<f32>(in.pos, 1.0);
}
`

// testDepthPatternWGSL writes deterministic non-uniform depth values across
// every pixel (including odd-width/odd-height border columns and rows) so Hi-Z
// min/max reductions can be verified texel-for-texel against CPU reference.
const testDepthPatternWGSL = `
struct PatternParams {
	dims: vec2<f32>,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var<uniform> pat: PatternParams;

struct VSOut {
	@builtin(position) pos: vec4<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VSOut {
	var out: VSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.pos = vec4<f32>(x, y, 0.5, 1.0);
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @builtin(frag_depth) f32 {
	let ix = floor(in.pos.x);
	let iy = floor(in.pos.y);
	let h = fract(sin(ix * 12.9898 + iy * 78.233) * 43758.5453);
	return 0.1 + 0.8 * h;
}
`

// testInstancedColorWGSL draws instanced meshes using MeshVertexLayout (slot 0)
// and InstancedMeshLayout (slot 1), outputting each instance's per-instance
// color so rendered pixels directly identify which instances survived culling.
const testInstancedColorWGSL = `
struct Cam {
	view_proj: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> cam: Cam;

struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) m0: vec4<f32>,
	@location(4) m1: vec4<f32>,
	@location(5) m2: vec4<f32>,
	@location(6) m3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VSIn) -> VSOut {
	let model = mat4x4<f32>(in.m0, in.m1, in.m2, in.m3);
	var out: VSOut;
	out.pos = cam.view_proj * (model * vec4<f32>(in.pos, 1.0));
	out.color = in.color;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

func newCullTestScope(t *testing.T) *core.Scope {
	t.Helper()
	var child *core.Scope
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		child = cx.Child()
		return core.View{}
	})
	return child
}

func readFloat32TextureSync(t *testing.T, dev *gpu.Device, tex *gpu.Texture, mip uint32, w, h uint32) []float32 {
	t.Helper()
	var (
		got  []byte
		rErr error
		done bool
	)
	dev.ReadTexture(tex, gpu.TextureRegion{
		MipLevel: mip,
		Width:    w,
		Height:   h,
	}, func(b []byte, err error) {
		got = append([]byte(nil), b...)
		rErr = err
		done = true
	})
	if !done {
		t.Fatalf("ReadTexture on software device did not complete synchronously")
	}
	if rErr != nil {
		t.Fatalf("ReadTexture(mip=%d, %dx%d): %v", mip, w, h, rErr)
	}
	wantBytes := int(w) * int(h) * 4
	if len(got) != wantBytes {
		t.Fatalf("ReadTexture(mip=%d, %dx%d) returned %d bytes, want %d", mip, w, h, len(got), wantBytes)
	}
	out := make([]float32, int(w)*int(h))
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(got[i*4:]))
	}
	return out
}

func readUint32BufferSync(t *testing.T, dev *gpu.Device, buf *gpu.Buffer, offset, count uint64) []uint32 {
	t.Helper()
	var (
		got  []byte
		rErr error
		done bool
	)
	dev.ReadBuffer(buf, offset, count*4, func(b []byte, err error) {
		got = append([]byte(nil), b...)
		rErr = err
		done = true
	})
	if !done {
		t.Fatalf("ReadBuffer on software device did not complete synchronously")
	}
	if rErr != nil {
		t.Fatalf("ReadBuffer(off=%d, len=%d): %v", offset, count*4, rErr)
	}
	out := make([]uint32, count)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(got[i*4:])
	}
	return out
}

func readRGBA8TextureSync(t *testing.T, dev *gpu.Device, tex *gpu.Texture, w, h uint32) []byte {
	t.Helper()
	var (
		got  []byte
		rErr error
		done bool
	)
	dev.ReadTexture(tex, gpu.TextureRegion{Width: w, Height: h}, func(b []byte, err error) {
		got = append([]byte(nil), b...)
		rErr = err
		done = true
	})
	if !done {
		t.Fatalf("ReadTexture RGBA8 did not complete synchronously")
	}
	if rErr != nil {
		t.Fatalf("ReadTexture RGBA8: %v", rErr)
	}
	return got
}

func makeUnitBoxMesh(indexed bool) Mesh {
	c := []math3d.Vec3{
		{X: -0.5, Y: -0.5, Z: -0.5},
		{X: 0.5, Y: -0.5, Z: -0.5},
		{X: 0.5, Y: 0.5, Z: -0.5},
		{X: -0.5, Y: 0.5, Z: -0.5},
		{X: -0.5, Y: -0.5, Z: 0.5},
		{X: 0.5, Y: -0.5, Z: 0.5},
		{X: 0.5, Y: 0.5, Z: 0.5},
		{X: -0.5, Y: 0.5, Z: 0.5},
	}
	idx := []uint32{
		4, 5, 6, 4, 6, 7, // +Z
		1, 0, 3, 1, 3, 2, // -Z
		5, 1, 2, 5, 2, 6, // +X
		0, 4, 7, 0, 7, 3, // -X
		7, 6, 2, 7, 2, 3, // +Y
		0, 1, 5, 0, 5, 4, // -Y
	}
	if indexed {
		return Mesh{Positions: c, Indices: idx}
	}
	pos := make([]math3d.Vec3, len(idx))
	for i, vi := range idx {
		pos[i] = c[vi]
	}
	return Mesh{Positions: pos}
}

func makeQuadMeshAt(minX, maxX, minY, maxY, z float32) Mesh {
	return Mesh{
		Positions: []math3d.Vec3{
			{X: minX, Y: minY, Z: z},
			{X: maxX, Y: minY, Z: z},
			{X: maxX, Y: maxY, Z: z},
			{X: minX, Y: maxY, Z: z},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func packMat4Bytes(m math3d.Mat4) []byte {
	b := make([]byte, 64)
	for i := range 16 {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(m[i]))
	}
	return b
}

func renderDepthPattern(t *testing.T, dev *gpu.Device, w, h uint32) *gpu.Texture {
	t.Helper()
	depthTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "test.depth.pattern",
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture depth: %v", err)
	}
	mod, err := gpu.CompileWGSL(testDepthPatternWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL depth pattern: %v", err)
	}
	bgl, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	pBytes := make([]byte, 16)
	binary.LittleEndian.PutUint32(pBytes[0:], math.Float32bits(float32(w)))
	binary.LittleEndian.PutUint32(pBytes[4:], math.Float32bits(float32(h)))
	pBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  pBytes,
	})
	if err != nil {
		t.Fatalf("CreateBuffer pattern params: %v", err)
	}
	bg, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout: bgl,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: pBuf},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{bgl},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareAlways,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline depth pattern: %v", err)
	}
	enc := dev.BeginEncoder()
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "pattern-depth",
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	rp.SetViewport(0, 0, float32(w), float32(h), 0, 1)
	rp.SetPipeline(pipe)
	rp.SetBindGroup(0, bg)
	rp.Draw(3, 0)
	rp.End()
	dev.Submit(enc.Finish())
	return depthTex
}

// TestHiZPyramidMatchesCPUReference verifies conservative MAX (forward-Z) and
// MIN (reversed-Z) Hi-Z mip chains across both power-of-two and odd dimensions
// (16x16, 17x13, 5x3, 1x1) on both the compute path and the fragment fallback.
func TestHiZPyramidMatchesCPUReference(t *testing.T) {
	sizes := [][2]uint32{
		{16, 16},
		{17, 13},
		{5, 3},
		{1, 1},
	}
	modes := []struct {
		name     string
		rev      bool
		fragOnly bool
	}{
		{"compute_forwardZ", false, false},
		{"compute_reversedZ", true, false},
		{"fragment_forwardZ", false, true},
		{"fragment_reversedZ", true, true},
	}

	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		sr := gpu.NewSoftwareRenderer(max(int(w), 4), max(int(h), 4), gpu.FormatDepth32Float)
		t.Cleanup(sr.Close)
		dev := sr.Device()
		depthTex := renderDepthPattern(t, dev, w, h)
		baseDepth := readFloat32TextureSync(t, dev, depthTex, 0, w, h)

		for _, mode := range modes {
			t.Run(fmt.Sprintf("%s_%dx%d", mode.name, w, h), func(t *testing.T) {
				sc := newCullTestScope(t)
				defer sc.Dispose()

				hiz, err := NewHiZPyramid(sc, dev, HiZPyramidOptions{
					Label:                 "test.hiz",
					Width:                 w,
					Height:                h,
					ReversedZ:             mode.rev,
					ForceFragmentFallback: mode.fragOnly,
				})
				if err != nil {
					t.Fatalf("NewHiZPyramid: %v", err)
				}
				if mode.fragOnly && !hiz.UsesFragmentFallback() {
					t.Fatalf("expected fragment fallback mode")
				}
				if !mode.fragOnly && !hiz.UsesCompute() {
					t.Fatalf("expected compute mode")
				}

				enc := dev.BeginEncoder()
				if err := hiz.Build(enc, depthTex); err != nil {
					t.Fatalf("HiZPyramid.Build: %v", err)
				}
				dev.Submit(enc.Finish())

				refData := baseDepth
				refW, refH := w, h
				for lvl := range hiz.MipCount() {
					mw, mh := hiz.MipSize(lvl)
					if mw != refW || mh != refH {
						t.Fatalf("mip %d size = %dx%d, want %dx%d", lvl, mw, mh, refW, refH)
					}
					gotMip := readFloat32TextureSync(t, dev, hiz.MipTexture(lvl), 0, mw, mh)
					gotPyr := readFloat32TextureSync(t, dev, hiz.Texture(), lvl, mw, mh)
					for i := range refData {
						if math.Abs(float64(gotMip[i]-refData[i])) > 1e-6 {
							t.Fatalf("mip %d MipTexture[%d] = %g, want %g", lvl, i, gotMip[i], refData[i])
						}
						if math.Abs(float64(gotPyr[i]-refData[i])) > 1e-6 {
							t.Fatalf("mip %d PyramidTex[%d] = %g, want %g", lvl, i, gotPyr[i], refData[i])
						}
					}
					if lvl+1 < hiz.MipCount() {
						refData, refW, refH = reduceHiZLevelCPU(refData, refW, refH, mode.rev)
					}
				}
			})
		}
	}
}

// TestHiZPyramidValidationAndLifecycle verifies descriptor validation (MSAA,
// color format, non-sampled, dim mismatch), Resize + mid-frame retirement,
// disposed scope, lost device, and zero Resources() leaks.
func TestHiZPyramidValidationAndLifecycle(t *testing.T) {
	texBefore, bufBefore := ResourceTotals()

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Disposed scope rejected.
	disposed := newCullTestScope(t)
	disposed.Dispose()
	if _, err := NewHiZPyramid(disposed, dev, HiZPyramidOptions{Width: 16, Height: 16}); !errors.Is(err, ErrInvalidHiZ) {
		t.Fatalf("NewHiZPyramid(disposed) = %v, want ErrInvalidHiZ", err)
	}
	if _, err := NewHiZPyramid(nil, nil, HiZPyramidOptions{Width: 16, Height: 16}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewHiZPyramid(nil dev) = %v, want ErrDeviceLost", err)
	}

	sc := newCullTestScope(t)
	hiz, err := NewHiZPyramid(sc, dev, HiZPyramidOptions{
		Label:  "lifecycle.hiz",
		Width:  16,
		Height: 16,
	})
	if err != nil {
		t.Fatalf("NewHiZPyramid: %v", err)
	}
	if hiz.MipCount() != 5 || hiz.Generation() != 1 || hiz.ByteSize() == 0 {
		t.Fatalf("unexpected initial HiZ state: mips=%d gen=%d bytes=%d", hiz.MipCount(), hiz.Generation(), hiz.ByteSize())
	}

	// Reject color texture.
	colorTex, err := dev.CreateTexture(sc, gpu.TextureDesc{
		Width: 16, Height: 16, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture color: %v", err)
	}
	enc := dev.BeginEncoder()
	if err := hiz.Build(enc, colorTex); !errors.Is(err, ErrInvalidHiZ) {
		t.Fatalf("Build(colorTex) = %v, want ErrInvalidHiZ", err)
	}

	// Reject MSAA depth texture.
	msaaDepth, err := dev.CreateTexture(sc, gpu.TextureDesc{
		Width: 16, Height: 16, SampleCount: 4, Format: gpu.FormatDepth32Float, Usage: gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture msaa depth: %v", err)
	}
	if err := hiz.Build(enc, msaaDepth); !errors.Is(err, ErrInvalidHiZ) {
		t.Fatalf("Build(msaaDepth) = %v, want ErrInvalidHiZ", err)
	}

	// Reject non-sampled depth texture.
	unsampledDepth, err := dev.CreateTexture(sc, gpu.TextureDesc{
		Width: 16, Height: 16, Format: gpu.FormatDepth32Float, Usage: gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture unsampled depth: %v", err)
	}
	if err := hiz.Build(enc, unsampledDepth); !errors.Is(err, ErrInvalidHiZ) {
		t.Fatalf("Build(unsampledDepth) = %v, want ErrInvalidHiZ", err)
	}

	// Reject dimension mismatch.
	depth20, err := dev.CreateTexture(sc, gpu.TextureDesc{
		Width: 20, Height: 12, Format: gpu.FormatDepth32Float, Usage: gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture 20x12 depth: %v", err)
	}
	if err := hiz.Build(enc, depth20); !errors.Is(err, ErrInvalidHiZ) {
		t.Fatalf("Build(wrong size) = %v, want ErrInvalidHiZ", err)
	}

	// Valid Build on 16x16, then mid-frame Resize to 20x12 -> old resources retired until BeginFrame.
	depth16 := renderDepthPattern(t, dev, 16, 16)
	if err := hiz.Build(enc, depth16); err != nil {
		t.Fatalf("Build(depth16): %v", err)
	}
	if err := hiz.Resize(20, 12); err != nil {
		t.Fatalf("Resize(20, 12): %v", err)
	}
	if hiz.Generation() != 2 || hiz.Width() != 20 || hiz.Height() != 12 {
		t.Fatalf("after Resize: gen=%d %dx%d", hiz.Generation(), hiz.Width(), hiz.Height())
	}
	if len(hiz.retiredLevels) == 0 {
		t.Fatalf("expected mid-frame Resize to retire old levels instead of closing mid-encoder")
	}
	dev.Submit(enc.Finish())

	// BeginFrame flushes retired levels cleanly.
	hiz.BeginFrame()
	if len(hiz.retiredLevels) != 0 {
		t.Fatalf("BeginFrame did not flush retiredLevels: %d remaining", len(hiz.retiredLevels))
	}

	// Scope disposal cleans up all tracked resources with zero leaks.
	sc.Dispose()
	if hiz.Valid() {
		t.Fatalf("expected hiz.Valid() == false after scope disposal")
	}
	if err := hiz.Close(); err != nil {
		t.Fatalf("Close after dispose: %v", err)
	}
	texAfter, bufAfter := ResourceTotals()
	if texAfter != texBefore || bufAfter != bufBefore {
		t.Fatalf("Resources() leaked after HiZPyramid disposal: tex %d->%d, buf %d->%d", texBefore, texAfter, bufBefore, bufAfter)
	}
}

// TestGPUMeshIndirectValidation tests DrawIndirect and DrawIndexedIndirect
// descriptor validation for both indexed and non-indexed meshes.
func TestGPUMeshIndirectValidation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()
	sc := newCullTestScope(t)
	defer sc.Dispose()

	idxMesh, err := UploadMesh(sc, dev, makeUnitBoxMesh(true), MeshUpload{Label: "idx-box"})
	if err != nil {
		t.Fatalf("UploadMesh indexed: %v", err)
	}
	nonIdxMesh, err := UploadMesh(sc, dev, makeUnitBoxMesh(false), MeshUpload{Label: "nonidx-box"})
	if err != nil {
		t.Fatalf("UploadMesh non-indexed: %v", err)
	}

	indBuf, err := dev.CreateBuffer(sc, gpu.BufferDesc{
		Size:  32,
		Usage: gpu.UsageIndirect | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer indirect: %v", err)
	}

	enc := dev.BeginEncoder()
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{})

	if err := idxMesh.DrawIndexedIndirect(nil, indBuf, 0); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("DrawIndexedIndirect(nil pass) = %v, want ErrInvalidDescriptor", err)
	}
	if err := nonIdxMesh.DrawIndirect(nil, indBuf, 0); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("DrawIndirect(nil pass) = %v, want ErrInvalidDescriptor", err)
	}
	if err := idxMesh.DrawIndirect(rp, indBuf, 0); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("idxMesh.DrawIndirect = %v, want ErrInvalidDescriptor", err)
	}
	if err := nonIdxMesh.DrawIndexedIndirect(rp, indBuf, 0); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("nonIdxMesh.DrawIndexedIndirect = %v, want ErrInvalidDescriptor", err)
	}
	if err := idxMesh.DrawIndexedIndirect(rp, indBuf, 2); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("unaligned DrawIndexedIndirect = %v, want ErrInvalidDescriptor", err)
	}
	if err := nonIdxMesh.DrawIndirect(rp, indBuf, 2); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("unaligned DrawIndirect = %v, want ErrInvalidDescriptor", err)
	}
	if err := idxMesh.DrawIndexedIndirect(rp, indBuf, 16); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("short DrawIndexedIndirect = %v, want ErrInvalidDescriptor", err)
	}
	if err := nonIdxMesh.DrawIndirect(rp, indBuf, 20); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("short DrawIndirect = %v, want ErrInvalidDescriptor", err)
	}
	rp.End()
	dev.Submit(enc.Finish())

	_ = idxMesh.Close()
	enc2 := dev.BeginEncoder()
	rp2 := enc2.BeginRenderPass(gpu.RenderPassDesc{})
	if err := idxMesh.DrawIndexedIndirect(rp2, indBuf, 0); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("closed idxMesh.DrawIndexedIndirect = %v, want ErrDeviceLost", err)
	}
	rp2.End()
	dev.Submit(enc2.Finish())
}

// TestGPUCullerFrustumAndHiZEndToEnd verifies full GPU-driven frustum + Hi-Z
// occlusion culling + DrawIndexedIndirect rendering across:
//   - forward-Z [0, 1]
//   - finite reversed-Z [1, 0]
//   - infinite reversed-Z [1, 0] (Far = +Inf)
//   - CPU fallback mode (ForceCPUFallback)
func TestGPUCullerFrustumAndHiZEndToEnd(t *testing.T) {
	const W, H uint32 = 64, 64

	cases := []struct {
		name        string
		reversedZ   bool
		infiniteFar bool
		forceCPU    bool
	}{
		{"gpu_forwardZ", false, false, false},
		{"gpu_reversedZ_finite", true, false, false},
		{"gpu_reversedZ_infinite", true, true, false},
		{"cpu_fallback_forwardZ", false, false, true},
		{"cpu_fallback_reversedZ_infinite", true, true, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(int(W), int(H), gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()
			sc := newCullTestScope(t)
			defer sc.Dispose()

			view := math3d.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1}, math3d.Vec3{X: 0, Y: 1, Z: 0})
			var proj math3d.Mat4
			if tc.reversedZ {
				far := float32(100.0)
				if tc.infiniteFar {
					far = float32(math.Inf(1))
				}
				proj = math3d.PerspectiveReversedZO(math3d.DegToRad(60), 1.0, 0.5, far)
			} else {
				proj = math3d.PerspectiveZO(math3d.DegToRad(60), 1.0, 0.5, 100.0)
			}
			vp := proj.Mul(view)

			depthTex, err := dev.CreateTexture(sc, gpu.TextureDesc{
				Width: W, Height: H, Format: gpu.FormatDepth32Float,
				Usage: gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
			})
			if err != nil {
				t.Fatalf("CreateTexture depth: %v", err)
			}
			colorTex, err := dev.CreateTexture(sc, gpu.TextureDesc{
				Width: W, Height: H, Format: gpu.FormatRGBA8Unorm,
				Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc,
			})
			if err != nil {
				t.Fatalf("CreateTexture color: %v", err)
			}

			wallMesh, err := UploadMesh(sc, dev, makeQuadMeshAt(-4, 1, -4, 4, -5), MeshUpload{Label: "wall"})
			if err != nil {
				t.Fatalf("UploadMesh wall: %v", err)
			}
			boxMesh, err := UploadMesh(sc, dev, makeUnitBoxMesh(true), MeshUpload{Label: "box"})
			if err != nil {
				t.Fatalf("UploadMesh box: %v", err)
			}

			camBGL, err := dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform},
				},
			})
			if err != nil {
				t.Fatalf("CreateBindGroupLayoutDesc cam: %v", err)
			}
			camBuf, err := dev.CreateBuffer(sc, gpu.BufferDesc{
				Usage: gpu.UsageUniform | gpu.UsageCopyDst,
				Data:  packMat4Bytes(vp),
			})
			if err != nil {
				t.Fatalf("CreateBuffer cam: %v", err)
			}
			camBG, err := dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
				Layout: camBGL,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: camBuf},
				},
			})
			if err != nil {
				t.Fatalf("CreateBindGroupDesc cam: %v", err)
			}

			depthCmp := gpu.CompareLess
			clearDepth := float32(1.0)
			if tc.reversedZ {
				depthCmp = gpu.CompareGreater
				clearDepth = 0.0
			}

			depthMod, err := gpu.CompileWGSL(testDepthWriteWGSL)
			if err != nil {
				t.Fatalf("CompileWGSL depth: %v", err)
			}
			depthPipe, err := dev.CreatePipeline(sc, gpu.PipelineDesc{
				Vertex:        gpu.ShaderStage{Module: depthMod, EntryPoint: "vs_main"},
				VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
				Layouts:       []*gpu.BindGroupLayout{camBGL},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: depthCmp},
			})
			if err != nil {
				t.Fatalf("CreatePipeline depth: %v", err)
			}

			colorMod, err := gpu.CompileWGSL(testInstancedColorWGSL)
			if err != nil {
				t.Fatalf("CompileWGSL instanced color: %v", err)
			}
			colorPipe, err := dev.CreatePipeline(sc, gpu.PipelineDesc{
				Vertex:        gpu.ShaderStage{Module: colorMod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: colorMod, EntryPoint: "fs_main"},
				VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout(), InstancedMeshLayout()},
				Layouts:       []*gpu.BindGroupLayout{camBGL},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: depthCmp},
			})
			if err != nil {
				t.Fatalf("CreatePipeline color: %v", err)
			}

			hiz, err := NewHiZPyramid(sc, dev, HiZPyramidOptions{
				Label:     "scene.hiz",
				Width:     W,
				Height:    H,
				ReversedZ: tc.reversedZ,
			})
			if err != nil {
				t.Fatalf("NewHiZPyramid: %v", err)
			}
			culler, err := NewGPUCuller(sc, dev, GPUCullerOptions{
				Label:            "scene.culler",
				ForceCPUFallback: tc.forceCPU,
			})
			if err != nil {
				t.Fatalf("NewGPUCuller: %v", err)
			}

			// 8 carefully placed instances:
			//   0: visible in front of wall (-1, 0, -3) -> GREEN
			//   1: visible peeking past wall's right edge (+1.2, 0.6, -7) -> BLUE (edge visible -> MUST survive!)
			//   2: strictly occluded behind wall (-1.5, 0, -10) -> RED (MUST be culled on GPU Hi-Z path!)
			//   3: off-frustum far right (+40, 0, -10) -> culled on both
			//   4: behind camera (0, 0, +10) -> culled on both
			//   5: intersecting near plane at bottom-center (0, -0.35, -0.45, scale 0.3 => Z in [-0.6, -0.3]) -> YELLOW (MUST survive!)
			//   6: very distant object at z = -500 (culled on finite far=100, VISIBLE on infinite reversed-Z!) -> CYAN
			//   7: clearly unoccluded on right side (+2.2, 0, -6) -> MAGENTA
			transforms := []math3d.Mat4{
				math3d.Translate(math3d.Vec3{X: -1.0, Y: 0, Z: -3.0}),
				math3d.Translate(math3d.Vec3{X: 1.2, Y: 0.6, Z: -7.0}),
				math3d.Translate(math3d.Vec3{X: -1.5, Y: 0, Z: -10.0}),
				math3d.Translate(math3d.Vec3{X: 40.0, Y: 0, Z: -10.0}),
				math3d.Translate(math3d.Vec3{X: 0.0, Y: 0, Z: 10.0}),
				math3d.Translate(math3d.Vec3{X: 0.0, Y: -0.35, Z: -0.45}).Mul(math3d.Scale(math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3})),
				math3d.Translate(math3d.Vec3{X: 150.0, Y: 80.0, Z: -500.0}).Mul(math3d.Scale(math3d.Vec3{X: 40, Y: 40, Z: 40})),
				math3d.Translate(math3d.Vec3{X: 2.2, Y: -0.4, Z: -6.0}),
			}
			colors := []core.Color{
				core.RGB(0x00FF00),
				core.RGB(0x0000FF),
				core.RGB(0xFF0000),
				core.RGB(0x888888),
				core.RGB(0x888888),
				core.RGB(0xFFFF00),
				core.RGB(0x00FFFF),
				core.RGB(0xFF00FF),
			}
			mm := MultiMesh{
				Mesh:       boxMesh,
				Transforms: transforms,
				Colors:     colors,
			}

			enc := dev.BeginEncoder()

			dp := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label: "wall-depth-prepass",
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture:      depthTex,
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   clearDepth,
				},
			})
			dp.SetViewport(0, 0, float32(W), float32(H), 0, 1)
			dp.SetPipeline(depthPipe)
			dp.SetBindGroup(0, camBG)
			wallMesh.Draw(dp)
			dp.End()

			if err := hiz.Build(enc, depthTex); err != nil {
				t.Fatalf("hiz.Build: %v", err)
			}

			culled, err := culler.CullMultiMesh(enc, mm, GPUCullOptions{
				ViewProj:  vp,
				ReversedZ: tc.reversedZ,
				HiZ:       hiz,
			})
			if err != nil {
				t.Fatalf("CullMultiMesh: %v", err)
			}
			if tc.forceCPU != culled.HasCPUCount {
				t.Fatalf("HasCPUCount = %v, want %v", culled.HasCPUCount, tc.forceCPU)
			}

			rp := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label: "culled-draw",
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    colorTex,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGB(0x000000),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture:      depthTex,
					DepthLoadOp:  gpu.LoadLoad,
					DepthStoreOp: gpu.StoreStore,
				},
			})
			rp.SetViewport(0, 0, float32(W), float32(H), 0, 1)
			rp.SetPipeline(colorPipe)
			rp.SetBindGroup(0, camBG)
			if err := mm.DrawCulled(rp, culled); err != nil {
				t.Fatalf("MultiMesh.DrawCulled: %v", err)
			}
			rp.End()

			dev.Submit(enc.Finish())
			if err := sr.LastError(); err != nil {
				t.Fatalf("software GPU error: %v", err)
			}

			args := readUint32BufferSync(t, dev, culled.IndirectBuffer, culled.IndirectOffset, 5)
			if args[0] != boxMesh.IndexCount() {
				t.Fatalf("indirect indexCount = %d, want %d", args[0], boxMesh.IndexCount())
			}
			gotCount := args[1]
			gotIndices := readUint32BufferSync(t, dev, culled.VisibleIndicesBuffer, culled.VisibleIndicesOffset, uint64(gotCount))
			slices.Sort(gotIndices)

			var wantIndices []uint32
			if tc.forceCPU {
				wantIndices = []uint32{0, 1, 2, 5, 7}
			} else {
				wantIndices = []uint32{0, 1, 5, 7}
			}
			if tc.infiniteFar {
				wantIndices = append(wantIndices, 6)
				slices.Sort(wantIndices)
			}
			if !slices.Equal(gotIndices, wantIndices) {
				t.Fatalf("visible indices = %v (count=%d), want %v", gotIndices, gotCount, wantIndices)
			}

			pixels := readRGBA8TextureSync(t, dev, colorTex, W, H)
			var sawGreen, sawBlue, sawMagenta, sawYellow, sawCyan, sawRed bool
			for i := 0; i < len(pixels); i += 4 {
				r, g, b := pixels[i], pixels[i+1], pixels[i+2]
				if g > 200 && r < 20 && b < 20 {
					sawGreen = true
				}
				if b > 200 && r < 20 && g < 20 {
					sawBlue = true
				}
				if r > 200 && b > 200 && g < 20 {
					sawMagenta = true
				}
				if r > 200 && g > 200 && b < 20 {
					sawYellow = true
				}
				if g > 200 && b > 200 && r < 20 {
					sawCyan = true
				}
				if r > 200 && g < 20 && b < 20 {
					sawRed = true
				}
			}
			if !sawGreen || !sawBlue || !sawMagenta || !sawYellow {
				t.Fatalf("DrawIndexedIndirect missed expected visible instances: green=%v blue=%v magenta=%v yellow=%v", sawGreen, sawBlue, sawMagenta, sawYellow)
			}
			if tc.infiniteFar && !sawCyan {
				t.Fatalf("DrawIndexedIndirect missed distant cyan instance under infinite reversed-Z")
			}
			if sawRed {
				t.Fatalf("occluded red instance unexpectedly appeared in rendered color buffer")
			}
		})
	}
}

// TestGPUCullerMultiBatchSameEncoderAndGrowth verifies that recording multiple
// cull batches for different cameras and meshes (both indexed and non-indexed)
// into a single encoder — even when mid-frame buffer growth triggers retirement
// — never clobbers uniforms, inputs, compacted outputs, or indirect arguments,
// and that BeginFrame() releases retired resources with zero leaks.
func TestGPUCullerMultiBatchSameEncoderAndGrowth(t *testing.T) {
	texBefore, bufBefore := ResourceTotals()

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()
	sc := newCullTestScope(t)

	idxMesh, err := UploadMesh(sc, dev, makeUnitBoxMesh(true), MeshUpload{Label: "batch-idx"})
	if err != nil {
		t.Fatalf("UploadMesh indexed: %v", err)
	}
	nonIdxMesh, err := UploadMesh(sc, dev, makeUnitBoxMesh(false), MeshUpload{Label: "batch-nonidx"})
	if err != nil {
		t.Fatalf("UploadMesh non-indexed: %v", err)
	}

	culler, err := NewGPUCuller(sc, dev, GPUCullerOptions{
		Label:                "multi.culler",
		InitialCapacity:      2,
		InitialBatchCapacity: 1,
	})
	if err != nil {
		t.Fatalf("NewGPUCuller: %v", err)
	}

	proj := math3d.PerspectiveZO(math3d.DegToRad(60), 1.0, 0.5, 50.0)
	vpA := proj.Mul(math3d.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}))
	vpB := proj.Mul(math3d.LookAt(math3d.Vec3{}, math3d.Vec3{Z: 1}, math3d.Vec3{Y: 1}))

	enc := dev.BeginEncoder()

	resA, err := culler.CullMultiMesh(enc, MultiMesh{
		Mesh: idxMesh,
		Transforms: []math3d.Mat4{
			math3d.Translate(math3d.Vec3{X: -1, Z: -5}),
			math3d.Translate(math3d.Vec3{X: 1, Z: -8}),
			math3d.Translate(math3d.Vec3{X: 0, Z: 10}),
		},
	}, GPUCullOptions{ViewProj: vpA})
	if err != nil {
		t.Fatalf("CullMultiMesh batch A: %v", err)
	}

	resB, err := culler.CullMultiMesh(enc, MultiMesh{
		Mesh: nonIdxMesh,
		Transforms: []math3d.Mat4{
			math3d.Translate(math3d.Vec3{X: 0, Z: 5}),
			math3d.Translate(math3d.Vec3{X: 1, Z: 7}),
			math3d.Translate(math3d.Vec3{X: -1, Z: 9}),
			math3d.Translate(math3d.Vec3{X: 0, Z: -12}),
		},
	}, GPUCullOptions{ViewProj: vpB})
	if err != nil {
		t.Fatalf("CullMultiMesh batch B: %v", err)
	}

	if len(culler.retiredBufs) == 0 {
		t.Fatalf("expected mid-encoder growth to retire Batch A buffers instead of closing them")
	}

	resEmpty, err := culler.CullBounds(enc, nil, GPUIndirectDrawSpec{Mesh: idxMesh}, GPUCullOptions{ViewProj: vpA})
	if err != nil {
		t.Fatalf("CullBounds empty: %v", err)
	}

	dev.Submit(enc.Finish())

	argsA := readUint32BufferSync(t, dev, resA.IndirectBuffer, resA.IndirectOffset, 5)
	if argsA[0] != idxMesh.IndexCount() || argsA[1] != 2 {
		t.Fatalf("batch A indirect args = %v, want [indexCount=%d, instanceCount=2, ...]", argsA, idxMesh.IndexCount())
	}
	argsB := readUint32BufferSync(t, dev, resB.IndirectBuffer, resB.IndirectOffset, 4)
	if argsB[0] != nonIdxMesh.VertexCount() || argsB[1] != 3 {
		t.Fatalf("batch B indirect args = %v, want [vertexCount=%d, instanceCount=3, ...]", argsB, nonIdxMesh.VertexCount())
	}
	argsE := readUint32BufferSync(t, dev, resEmpty.IndirectBuffer, resEmpty.IndirectOffset, 5)
	if argsE[0] != idxMesh.IndexCount() || argsE[1] != 0 {
		t.Fatalf("empty batch indirect args = %v, want [indexCount=%d, instanceCount=0, ...]", argsE, idxMesh.IndexCount())
	}

	culler.BeginFrame()
	if len(culler.retiredBufs) != 0 || len(culler.retiredBGs) != 0 {
		t.Fatalf("BeginFrame did not flush retirements: bufs=%d bgs=%d", len(culler.retiredBufs), len(culler.retiredBGs))
	}

	sc.Dispose()
	if culler.Valid() {
		t.Fatalf("expected culler.Valid() == false after scope disposal")
	}
	if err := culler.Close(); err != nil {
		t.Fatalf("idempotent Close: %v", err)
	}
	texAfter, bufAfter := ResourceTotals()
	if texAfter != texBefore || bufAfter != bufBefore {
		t.Fatalf("Resources() leaked after GPUCuller disposal: tex %d->%d, buf %d->%d", texBefore, texAfter, bufBefore, bufAfter)
	}
}

// TestGPUCullerAndHiZNoGPUComputeAndDeviceLoss runs both HiZPyramid (fragment
// fallback) and GPUCuller (CPU fallback) inside a live headless gpu.View with
// nsgotest.NoGPUCompute(), then triggers device loss and verifies gpu.ErrDeviceLost.
func TestGPUCullerAndHiZNoGPUComputeAndDeviceLoss(t *testing.T) {
	const W, H uint32 = 17, 13
	var (
		devRef      *gpu.Device
		hizRef      *HiZPyramid
		cullerRef   *GPUCuller
		builtHiZ    bool
		culledCount uint32
		frameErr    error
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var (
			depthTex  *gpu.Texture
			boxMesh   *GPUMesh
			colorPipe *gpu.Pipeline
			camBG     *gpu.BindGroup
			vp        math3d.Mat4
		)
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "viewport",
			Style:       core.Style{Width: core.Pt(64), Height: core.Pt(64)},
			DepthFormat: gpu.FormatDepth32Float,
			OnReady: func(dev *gpu.Device) {
				devRef = dev
				if dev.SupportsCompute() {
					frameErr = errors.New("expected NoGPUCompute device")
					return
				}
				var err error
				depthTex, err = dev.CreateTexture(cx, gpu.TextureDesc{
					Width: W, Height: H, Format: gpu.FormatDepth32Float,
					Usage: gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
				})
				if err != nil {
					frameErr = err
					return
				}
				hizRef, err = NewHiZPyramid(cx, dev, HiZPyramidOptions{
					Label:  "nocompute.hiz",
					Width:  W,
					Height: H,
				})
				if err != nil {
					frameErr = err
					return
				}
				if !hizRef.UsesFragmentFallback() {
					frameErr = errors.New("expected HiZPyramid fragment fallback on NoGPUCompute")
					return
				}
				cullerRef, err = NewGPUCuller(cx, dev, GPUCullerOptions{Label: "nocompute.culler"})
				if err != nil {
					frameErr = err
					return
				}
				if !cullerRef.UsesCPUFallback() {
					frameErr = errors.New("expected GPUCuller CPU fallback on NoGPUCompute")
					return
				}
				boxMesh, err = UploadMesh(cx, dev, makeUnitBoxMesh(true), MeshUpload{Label: "nocompute.box"})
				if err != nil {
					frameErr = err
					return
				}
				vp = math3d.PerspectiveZO(math3d.DegToRad(60), 1.0, 0.5, 50.0).Mul(
					math3d.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}),
				)
				camBGL, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
					Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform}},
				})
				if err != nil {
					frameErr = err
					return
				}
				camBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{Usage: gpu.UsageUniform | gpu.UsageCopyDst, Data: packMat4Bytes(vp)})
				if err != nil {
					frameErr = err
					return
				}
				camBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{Layout: camBGL, Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: camBuf}}})
				if err != nil {
					frameErr = err
					return
				}
				mod, err := gpu.CompileWGSL(testInstancedColorWGSL)
				if err != nil {
					frameErr = err
					return
				}
				colorPipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
					Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
					Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
					VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout(), InstancedMeshLayout()},
					Layouts:       []*gpu.BindGroupLayout{camBGL},
					Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
					Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
					DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
				})
				if err != nil {
					frameErr = err
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if frameErr != nil || hizRef == nil || cullerRef == nil {
					return
				}
				hizRef.BeginFrame()
				cullerRef.BeginFrame()

				dp := frame.BeginRenderPass(gpu.RenderPassDesc{
					DepthStencil: &gpu.DepthStencilAttachment{
						Texture: depthTex, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 0.75,
					},
				})
				dp.End()

				if err := hizRef.Build(frame, depthTex); err != nil {
					frameErr = err
					return
				}
				builtHiZ = true

				mm := MultiMesh{
					Mesh: boxMesh,
					Transforms: []math3d.Mat4{
						math3d.Translate(math3d.Vec3{Z: -5}),
						math3d.Translate(math3d.Vec3{X: 100, Z: -5}),
						math3d.Translate(math3d.Vec3{Z: 5}),
					},
					Colors: []core.Color{core.RGB(0x00FF00), core.RGB(0xFF0000), core.RGB(0x0000FF)},
				}
				res, err := cullerRef.CullMultiMesh(frame, mm, GPUCullOptions{ViewProj: vp, HiZ: hizRef})
				if err != nil {
					frameErr = err
					return
				}
				culledCount = res.CPUVisibleCount

				rp := frame.BeginRenderPass(gpu.RenderPassDesc{})
				rp.SetPipeline(colorPipe)
				rp.SetBindGroup(0, camBG)
				if err := res.Draw(rp); err != nil {
					frameErr = err
					return
				}
				rp.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(64, 64), nsgotest.ManualFrames(), nsgotest.NoGPUCompute())

	app.Advance(16 * time.Millisecond)
	if frameErr != nil {
		t.Fatalf("NoGPUCompute frame failed: %v", frameErr)
	}
	if !builtHiZ {
		t.Fatalf("expected HiZPyramid.Build to run on NoGPUCompute frame")
	}
	if culledCount != 1 {
		t.Fatalf("NoGPUCompute culled visible count = %d, want 1", culledCount)
	}

	// Trigger device loss and verify ErrDeviceLost on constructors & operations.
	app.TriggerGPUDeviceLost("id:viewport", nsgotest.GPULostContextLost, "context lost")
	if hizRef.Valid() || cullerRef.Valid() {
		t.Fatalf("expected HiZPyramid and GPUCuller invalid while device is lost")
	}
	if _, err := NewHiZPyramid(nil, devRef, HiZPyramidOptions{Width: 8, Height: 8}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewHiZPyramid(lost dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := NewGPUCuller(nil, devRef, GPUCullerOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewGPUCuller(lost dev) = %v, want ErrDeviceLost", err)
	}
	if err := hizRef.Resize(8, 8); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("hizRef.Resize(lost dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := cullerRef.CullBounds(devRef.BeginEncoder(), nil, GPUIndirectDrawSpec{Count: 3}, GPUCullOptions{ViewProj: math3d.Mat4Identity()}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("cullerRef.CullBounds(lost dev) = %v, want ErrDeviceLost", err)
	}
}

// TestGPUCullerErrorHandling verifies validation errors on invalid options,
// ReversedZ mismatch with HiZPyramid, and disposed scopes.
func TestGPUCullerErrorHandling(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	disposed := newCullTestScope(t)
	disposed.Dispose()
	if _, err := NewGPUCuller(disposed, dev, GPUCullerOptions{}); !errors.Is(err, ErrInvalidGPUCuller) {
		t.Fatalf("NewGPUCuller(disposed) = %v, want ErrInvalidGPUCuller", err)
	}
	if _, err := NewGPUCuller(nil, nil, GPUCullerOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewGPUCuller(nil dev) = %v, want ErrDeviceLost", err)
	}

	sc := newCullTestScope(t)
	defer sc.Dispose()
	culler, err := NewGPUCuller(sc, dev, GPUCullerOptions{})
	if err != nil {
		t.Fatalf("NewGPUCuller: %v", err)
	}
	hiz, err := NewHiZPyramid(sc, dev, HiZPyramidOptions{Width: 16, Height: 16, ReversedZ: true})
	if err != nil {
		t.Fatalf("NewHiZPyramid: %v", err)
	}
	enc := dev.BeginEncoder()

	if _, err := culler.CullBounds(enc, nil, GPUIndirectDrawSpec{Count: 3}, GPUCullOptions{
		ViewProj:  math3d.Mat4Identity(),
		ReversedZ: false,
		HiZ:       hiz,
	}); !errors.Is(err, ErrInvalidGPUCuller) {
		t.Fatalf("mismatched ReversedZ = %v, want ErrInvalidGPUCuller", err)
	}
	if _, err := culler.CullBounds(enc, nil, GPUIndirectDrawSpec{Count: 3}, GPUCullOptions{
		ViewProj:  math3d.Mat4Identity(),
		DepthBias: -0.01,
	}); !errors.Is(err, ErrInvalidGPUCuller) {
		t.Fatalf("negative DepthBias = %v, want ErrInvalidGPUCuller", err)
	}
	nanMat := math3d.Mat4Identity()
	nanMat[0] = float32(math.NaN())
	if _, err := culler.CullBounds(enc, nil, GPUIndirectDrawSpec{Count: 3}, GPUCullOptions{
		ViewProj: nanMat,
	}); !errors.Is(err, ErrInvalidGPUCuller) {
		t.Fatalf("NaN ViewProj = %v, want ErrInvalidGPUCuller", err)
	}
	if _, err := culler.CullBounds(nil, nil, GPUIndirectDrawSpec{Count: 3}, GPUCullOptions{
		ViewProj: math3d.Mat4Identity(),
	}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("nil target = %v, want ErrInvalidDescriptor", err)
	}

	dev.Submit(enc.Finish())
}

// TestGPUCuller2DDispatchAndOddHiZAndNonIndexedIndirect verifies:
//   - 2D compute dispatch when total workgroups exceed maxWGDim (testing the
//     exact 2D invocation flattening formula on the software GPU)
//   - Hi-Z occlusion culling against an odd-dimension (33x25) HiZPyramid
//   - non-indexed GPUMesh.DrawIndirect pixel rendering via MultiMesh.DrawCulled
func TestGPUCuller2DDispatchAndOddHiZAndNonIndexedIndirect(t *testing.T) {
	// Unit-check computeGPUCullDispatch boundary conditions including > 65535*64.
	gx, gy, err := computeGPUCullDispatch(65535*64, 65535)
	if err != nil || gx != 65535 || gy != 1 {
		t.Fatalf("1D max dispatch = (%d, %d, %v), want (65535, 1, nil)", gx, gy, err)
	}
	gx, gy, err = computeGPUCullDispatch(65535*64+1, 65535)
	if err != nil || gx != 65535 || gy != 2 {
		t.Fatalf("2D spillover dispatch = (%d, %d, %v), want (65535, 2, nil)", gx, gy, err)
	}
	if _, _, err := computeGPUCullDispatch(math.MaxUint32, 64); !errors.Is(err, ErrInvalidGPUCuller) {
		t.Fatalf("overflow dispatch err = %v, want ErrInvalidGPUCuller", err)
	}

	const W, H uint32 = 33, 25
	sr := gpu.NewSoftwareRenderer(int(W), int(H), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()
	sc := newCullTestScope(t)
	defer sc.Dispose()

	view := math3d.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1})
	vp := math3d.PerspectiveZO(math3d.DegToRad(60), float32(W)/float32(H), 0.5, 100.0).Mul(view)

	depthTex, err := dev.CreateTexture(sc, gpu.TextureDesc{
		Width: W, Height: H, Format: gpu.FormatDepth32Float,
		Usage: gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture depth: %v", err)
	}
	colorTex, err := dev.CreateTexture(sc, gpu.TextureDesc{
		Width: W, Height: H, Format: gpu.FormatRGBA8Unorm,
		Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture color: %v", err)
	}

	wallMesh, err := UploadMesh(sc, dev, makeQuadMeshAt(-4, 0, -4, 4, -5), MeshUpload{Label: "odd-wall"})
	if err != nil {
		t.Fatalf("UploadMesh wall: %v", err)
	}
	nonIdxBox, err := UploadMesh(sc, dev, makeUnitBoxMesh(false), MeshUpload{Label: "nonidx-box"})
	if err != nil {
		t.Fatalf("UploadMesh non-indexed box: %v", err)
	}

	camBGL, err := dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	camBuf, err := dev.CreateBuffer(sc, gpu.BufferDesc{Usage: gpu.UsageUniform | gpu.UsageCopyDst, Data: packMat4Bytes(vp)})
	if err != nil {
		t.Fatalf("CreateBuffer cam: %v", err)
	}
	camBG, err := dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{Layout: camBGL, Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: camBuf}}})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}

	depthMod, err := gpu.CompileWGSL(testDepthWriteWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL depth: %v", err)
	}
	depthPipe, err := dev.CreatePipeline(sc, gpu.PipelineDesc{
		Vertex:        gpu.ShaderStage{Module: depthMod, EntryPoint: "vs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Layouts:       []*gpu.BindGroupLayout{camBGL},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
	})
	if err != nil {
		t.Fatalf("CreatePipeline depth: %v", err)
	}
	colorMod, err := gpu.CompileWGSL(testInstancedColorWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL color: %v", err)
	}
	colorPipe, err := dev.CreatePipeline(sc, gpu.PipelineDesc{
		Vertex:        gpu.ShaderStage{Module: colorMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: colorMod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout(), InstancedMeshLayout()},
		Layouts:       []*gpu.BindGroupLayout{camBGL},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
	})
	if err != nil {
		t.Fatalf("CreatePipeline color: %v", err)
	}

	hiz, err := NewHiZPyramid(sc, dev, HiZPyramidOptions{Width: W, Height: H})
	if err != nil {
		t.Fatalf("NewHiZPyramid: %v", err)
	}
	culler, err := NewGPUCuller(sc, dev, GPUCullerOptions{})
	if err != nil {
		t.Fatalf("NewGPUCuller: %v", err)
	}
	// Force 2D dispatch (gx=2, gy=2 for 140 items) on the real GPU compute shader.
	culler.maxWGDim = 2

	// Build 140 instances spanning 3 workgroups:
	//   - indices 0..136: occluded behind wall or off-frustum
	//   - index 137: visible on right side (in 3rd workgroup row gy=2!) -> GREEN
	//   - index 138: strictly occluded behind wall -> RED
	//   - index 139: visible peeking past wall's right edge at x=0.1 -> BLUE
	transforms := make([]math3d.Mat4, 140)
	colors := make([]core.Color, 140)
	for i := range 137 {
		transforms[i] = math3d.Translate(math3d.Vec3{X: 100, Y: 0, Z: -10})
		colors[i] = core.RGB(0xFF0000)
	}
	transforms[137] = math3d.Translate(math3d.Vec3{X: 2.0, Y: 0, Z: -6.0})
	colors[137] = core.RGB(0x00FF00)
	transforms[138] = math3d.Translate(math3d.Vec3{X: -2.0, Y: 0, Z: -10.0})
	colors[138] = core.RGB(0xFF0000)
	transforms[139] = math3d.Translate(math3d.Vec3{X: 0.1, Y: 0, Z: -7.0})
	colors[139] = core.RGB(0x0000FF)

	mm := MultiMesh{Mesh: nonIdxBox, Transforms: transforms, Colors: colors}

	enc := dev.BeginEncoder()
	dp := enc.BeginRenderPass(gpu.RenderPassDesc{
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture: depthTex, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0,
		},
	})
	dp.SetViewport(0, 0, float32(W), float32(H), 0, 1)
	dp.SetPipeline(depthPipe)
	dp.SetBindGroup(0, camBG)
	wallMesh.Draw(dp)
	dp.End()

	if err := hiz.Build(enc, depthTex); err != nil {
		t.Fatalf("hiz.Build odd: %v", err)
	}
	culled, err := culler.CullMultiMesh(enc, mm, GPUCullOptions{ViewProj: vp, HiZ: hiz})
	if err != nil {
		t.Fatalf("CullMultiMesh 2D dispatch: %v", err)
	}
	if culled.Indexed {
		t.Fatalf("expected non-indexed DrawIndirect result")
	}

	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: colorTex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture: depthTex, DepthLoadOp: gpu.LoadLoad, DepthStoreOp: gpu.StoreStore,
		},
	})
	rp.SetViewport(0, 0, float32(W), float32(H), 0, 1)
	rp.SetPipeline(colorPipe)
	rp.SetBindGroup(0, camBG)
	if err := mm.DrawCulled(rp, culled); err != nil {
		t.Fatalf("DrawCulled non-indexed: %v", err)
	}
	rp.End()
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software GPU error: %v", err)
	}

	args := readUint32BufferSync(t, dev, culled.IndirectBuffer, culled.IndirectOffset, 4)
	if args[0] != nonIdxBox.VertexCount() || args[1] != 2 {
		t.Fatalf("2D dispatch indirect args = %v, want [vertexCount=%d, instanceCount=2, 0, 0]", args, nonIdxBox.VertexCount())
	}
	gotIdx := readUint32BufferSync(t, dev, culled.VisibleIndicesBuffer, culled.VisibleIndicesOffset, 2)
	slices.Sort(gotIdx)
	if !slices.Equal(gotIdx, []uint32{137, 139}) {
		t.Fatalf("2D dispatch visible indices = %v, want [137 139]", gotIdx)
	}

	pixels := readRGBA8TextureSync(t, dev, colorTex, W, H)
	var sawGreen, sawBlue, sawRed bool
	for i := 0; i < len(pixels); i += 4 {
		r, g, b := pixels[i], pixels[i+1], pixels[i+2]
		if g > 200 && r < 20 && b < 20 {
			sawGreen = true
		}
		if b > 200 && r < 20 && g < 20 {
			sawBlue = true
		}
		if r > 200 && g < 20 && b < 20 {
			sawRed = true
		}
	}
	if !sawGreen || !sawBlue || sawRed {
		t.Fatalf("non-indexed DrawIndirect pixels: green=%v blue=%v red=%v, want true/true/false", sawGreen, sawBlue, sawRed)
	}
}
