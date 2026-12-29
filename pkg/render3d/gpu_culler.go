package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidGPUCuller is wrapped by validation and lifecycle errors returned by
// [NewGPUCuller] and [GPUCuller].
var ErrInvalidGPUCuller = errors.New("render3d: invalid GPU culler")

const (
	// DefaultGPUCullDepthBias is the default conservative depth margin used
	// during Hi-Z occlusion testing when [GPUCullOptions.DepthBias] is zero.
	DefaultGPUCullDepthBias float32 = 1e-4

	gpuCullResourceOwner   = "gpu_culler"
	gpuCullWorkgroupSize   = 64
	gpuCullDefaultMaxWGDim = 65535
	gpuCullUniformByteSize = 240
	gpuCullBoundsStride    = 32 // two vec4<f32>: min.xyz + pad, max.xyz + pad
	gpuCullIndirectStride  = 32 // 8 x u32 (fits 20-byte DrawIndexedIndirect & 16-byte DrawIndirect, 4-byte aligned)
	gpuCullIndirectWords   = gpuCullIndirectStride / 4
	gpuCullInstanceWords   = InstanceStride / 4 // 84 / 4 = 21 u32s
	gpuCullDefaultBatchCap = 16
	gpuCullDefaultItemCap  = 256
	gpuCullFlagReversedZ   = uint32(1 << 0)
	gpuCullFlagUseHiZ      = uint32(1 << 1)
	gpuCullFlagCompactInst = uint32(1 << 2)
	gpuCullFlagIndexed     = uint32(1 << 3)
	gpuCullMinW            = float32(1e-5)
)

// GPUCullerOptions configures [NewGPUCuller].
type GPUCullerOptions struct {
	// Label prefixes debug labels on GPU buffers, pipelines, and
	// render3d.Resources() entries.
	Label string
	// InitialCapacity pre-allocates per-frame bounds/instance arena capacity
	// (defaults to 256 when <= 0).
	InitialCapacity int
	// InitialBatchCapacity pre-allocates per-frame uniform/indirect slot
	// capacity for multi-batch culling within one encoder (defaults to 16 when
	// <= 0).
	InitialBatchCapacity int
	// ForceCPUFallback forces the transparent CPU culling fallback even when
	// dev.SupportsCompute() is true, enabling deterministic testing of the
	// WebGL 2 / GLES 3.0 fallback path on compute-capable devices.
	ForceCPUFallback bool
	// Retained opts allocated GPU resources into automatic restoration across
	// GPU device loss.
	Retained bool
}

// GPUCullOptions configures a single [GPUCuller.CullBounds],
// [GPUCuller.CullMultiMesh], or [GPUCuller.CullInstances] dispatch.
type GPUCullOptions struct {
	// ViewProj is the camera's view-projection matrix (WebGPU/Metal [0, 1] clip
	// depth, either forward-Z or reversed-Z including infinite reversed-Z).
	ViewProj math3d.Mat4
	// ReversedZ selects reversed [1, 0] depth (near -> 1, far -> 0), matching
	// [math3d.PerspectiveReversedZO] and [math3d.OrthoReversedZO].
	ReversedZ bool
	// HiZ optionally enables GPU Hi-Z occlusion culling against a built
	// [HiZPyramid] whose ReversedZ setting matches opts.ReversedZ. Ignored on
	// the CPU fallback path (conservatively keeping frustum-visible items).
	HiZ *HiZPyramid
	// DepthBias adds a conservative margin during Hi-Z depth comparison to
	// guard against floating-point edge popping. Zero defaults to
	// [DefaultGPUCullDepthBias] (1e-4). Negative or non-finite values are
	// rejected.
	DepthBias float32
	// CPUSoftwareOccluder optionally supplies a CPU [OcclusionBuffer] used only
	// when the culler runs on its CPU fallback path.
	CPUSoftwareOccluder *OcclusionBuffer
}

// GPUIndirectDrawSpec configures the static fields of the indirect draw
// command written by [GPUCuller.CullBounds].
type GPUIndirectDrawSpec struct {
	// Indexed selects DrawIndexedIndirect (5 x u32, 20 bytes) when true, or
	// DrawIndirect (4 x u32, 16 bytes) when false.
	Indexed bool
	// Mesh optionally attaches a [GPUMesh] so [GPUCullResult.Draw] can bind and
	// submit it directly. When non-nil and Count == 0, Indexed and Count are
	// inferred automatically from Mesh.
	Mesh *GPUMesh
	// Count is indexCount (when Indexed) or vertexCount (when non-indexed).
	Count uint32
	// FirstElement is firstIndex (when Indexed) or firstVertex (when
	// non-indexed).
	FirstElement uint32
	// BaseVertex is the signed baseVertex offset for DrawIndexedIndirect
	// (ignored when Indexed is false).
	BaseVertex int32
	// FirstInstance is firstInstance written to the indirect draw arguments.
	FirstInstance uint32
}

// GPUCullResult holds the GPU buffers and byte offsets produced by one
// [GPUCuller] cull batch. Every buffer handle remains valid until the next
// [GPUCuller.BeginFrame] (or [GPUCuller.Close]), even if later batches in the
// same encoder grow the culler's internal arenas.
type GPUCullResult struct {
	// Mesh is the mesh associated with the batch (when culled from MultiMesh or
	// supplied via GPUIndirectDrawSpec.Mesh).
	Mesh *GPUMesh
	// IndirectBuffer holds the GPU-written (or CPU-fallback-written)
	// DrawIndexedIndirect (20-byte) or DrawIndirect (16-byte) arguments at
	// IndirectOffset bytes.
	IndirectBuffer *gpu.Buffer
	IndirectOffset uint64
	// Indexed reports whether IndirectBuffer holds DrawIndexedIndirect (true)
	// or DrawIndirect (false) arguments.
	Indexed bool
	// VisibleIndicesBuffer holds the compacted uint32 indices of visible items
	// starting at VisibleIndicesOffset bytes.
	VisibleIndicesBuffer *gpu.Buffer
	VisibleIndicesOffset uint64
	// InstanceBuffer holds the compacted [InstanceStride]-byte per-instance
	// vertex records starting at InstanceOffset bytes (non-nil for
	// CullMultiMesh / CullInstances; nil for bounds-only CullBounds).
	InstanceBuffer *gpu.Buffer
	InstanceOffset uint64
	// MaxInstances is the number of input items tested in this batch.
	MaxInstances uint32
	// CPUVisibleCount holds the exact visible count when HasCPUCount is true
	// (CPU fallback path). On the GPU compute path HasCPUCount is false because
	// culling performs zero CPU readbacks.
	CPUVisibleCount uint32
	HasCPUCount     bool
}

// Valid reports whether r references a live indirect argument buffer.
func (r GPUCullResult) Valid() bool {
	return r.IndirectBuffer != nil && r.IndirectBuffer.Valid()
}

// Draw submits r using r.Mesh on pass. When r.InstanceBuffer is non-nil it
// binds the compacted instance buffer at vertex slot 1 (at r.InstanceOffset)
// before issuing DrawIndexedIndirect or DrawIndirect.
func (r GPUCullResult) Draw(pass *gpu.RenderPass) error {
	return r.DrawMesh(pass, r.Mesh)
}

// DrawMesh submits r using mesh on pass.
func (r GPUCullResult) DrawMesh(pass *gpu.RenderPass, mesh *GPUMesh) error {
	if !r.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPUCullResult"}
	}
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
	}
	if r.Indexed != mesh.Indexed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: GPUCullResult indexed mode does not match GPUMesh"}
	}
	if r.InstanceBuffer != nil {
		return mesh.DrawInstancedIndirect(pass, r.InstanceBuffer, r.InstanceOffset, r.IndirectBuffer, r.IndirectOffset)
	}
	if r.Indexed {
		return mesh.DrawIndexedIndirect(pass, r.IndirectBuffer, r.IndirectOffset)
	}
	return mesh.DrawIndirect(pass, r.IndirectBuffer, r.IndirectOffset)
}

type gpuCullRetiredBuf struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
}

type gpuCullBGKey struct {
	uniformBuf  *gpu.Buffer
	boundsBuf   *gpu.Buffer
	srcInstBuf  *gpu.Buffer
	dstInstBuf  *gpu.Buffer
	visIdxBuf   *gpu.Buffer
	indirectBuf *gpu.Buffer
	hizTex      *gpu.Texture
}

type gpuCullBGEntry struct {
	key   gpuCullBGKey
	scope *core.Scope
	bg    *gpu.BindGroup
}

// GPUCuller performs frustum and optional [HiZPyramid] occlusion culling in a
// WGSL compute shader, compacting visible instance indices and (for MultiMesh)
// [InstanceStride] instance records via atomicAdd into indirect draw buffers
// with zero CPU readbacks.
//
// When !dev.SupportsCompute() (for example WebGL 2 / GLES 3.0 /
// nsgotest.NoGPUCompute) or [GPUCullerOptions.ForceCPUFallback] is true,
// GPUCuller automatically runs the same frustum culling on the CPU and writes
// the exact same compacted output buffers and indirect draw arguments so
// callers submit draws identically through [GPUCullResult.Draw] or
// [GPUMesh.DrawIndexedIndirect].
//
// Multiple culls (across different cameras, meshes, or Hi-Z pyramids) may be
// recorded into a single [*gpu.Encoder] without uniform or argument clobbering.
// Call [GPUCuller.BeginFrame] at the start of each frame to reset per-frame
// arena cursors and release any buffers or bind groups retired during growth.
// GPUCuller never calls dev.Submit.
type GPUCuller struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	retained    bool
	useCompute  bool
	align       uint64
	maxWGDim    uint32
	closed      bool
	usedInFrame bool

	// Compute pipeline & fixed dummy bindings (compute mode only).
	// Separate read-only (binding 2) and read-write (binding 3) dummy storage
	// buffers prevent WebGPU/D3D11 resource-usage aliasing errors on CullBounds.
	layout          *gpu.BindGroupLayout
	resetPipe       *gpu.ComputePipeline
	cullPipe        *gpu.ComputePipeline
	dummySrcStorage *gpu.Buffer
	dummySrcTrackID uint64
	dummyDstStorage *gpu.Buffer
	dummyDstTrackID uint64
	dummyHiZTex     *gpu.Texture
	dummyHiZID      uint64

	// Per-frame dynamic-offset uniform ring (compute mode only).
	uniformScope   *core.Scope
	uniformBuf     *gpu.Buffer
	uniformTrackID uint64
	uniformCap     uint32
	uniformUsed    uint32

	// Per-frame indirect argument arena (both compute and CPU fallback).
	indirectScope   *core.Scope
	indirectBuf     *gpu.Buffer
	indirectTrackID uint64
	indirectCap     uint32
	indirectUsed    uint32

	// Per-frame world-space AABB input arena (compute mode only).
	boundsScope   *core.Scope
	boundsBuf     *gpu.Buffer
	boundsTrackID uint64
	boundsCap     uint32
	boundsUsed    uint32

	// Per-frame visible indices output arena (both compute and CPU fallback).
	visIdxScope   *core.Scope
	visIdxBuf     *gpu.Buffer
	visIdxTrackID uint64
	visIdxCap     uint32
	visIdxUsed    uint32

	// Per-frame instance input/output arenas (srcInstBuf compute only; dstInstBuf both).
	srcInstScope   *core.Scope
	srcInstBuf     *gpu.Buffer
	srcInstTrackID uint64
	srcInstCap     uint32
	srcInstUsed    uint32

	dstInstScope   *core.Scope
	dstInstBuf     *gpu.Buffer
	dstInstTrackID uint64
	dstInstCap     uint32
	dstInstUsed    uint32

	// Cached bind groups for compute mode; retired safely when buffers grow.
	bgCache []gpuCullBGEntry

	// Deferred retirements flushed in BeginFrame or Close.
	retiredBufs []gpuCullRetiredBuf
	retiredBGs  []gpuCullBGEntry

	// Reusable CPU staging slices (zero steady-state allocations).
	uniformScratch []byte
	boundsScratch  []byte
	instScratch    []byte
	cpuVisIdx      []byte
	cpuDstInst     []byte
	cpuBoundsTmp   []math3d.AABB
}

const gpuCullComputeWGSL = `
struct CullParams {
	view_proj: mat4x4<f32>,
	planes: array<vec4<f32>, 6>,
	// x: item_count, y: bounds_base (in AABBs), z: src_inst_base (in instances), w: dst_inst_base (in instances)
	counts0: vec4<u32>,
	// x: vis_idx_base (in u32s), y: arg_word_base (in u32s), z: draw_count, w: first_element
	counts1: vec4<u32>,
	// x: arg3 (baseVertex or firstInstance), y: first_instance, z: flags, w: dispatch_width
	counts2: vec4<u32>,
	// x: hiz_width, y: hiz_height, z: hiz_mip_count, w: pad
	hiz_info: vec4<u32>,
	// x: depth_bias, y/z/w: pad
	bias_info: vec4<f32>,
}

@group(0) @binding(0) var<uniform> params: CullParams;
@group(0) @binding(1) var<storage, read> bounds: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read> src_instances: array<u32>;
@group(0) @binding(3) var<storage, read_write> dst_instances: array<u32>;
@group(0) @binding(4) var<storage, read_write> visible_indices: array<u32>;
@group(0) @binding(5) var<storage, read_write> indirect_args: array<atomic<u32>>;
@group(0) @binding(6) var hiz_tex: texture_2d<f32>;

@compute @workgroup_size(1, 1, 1)
fn reset_indirect() {
	let base = params.counts1.y;
	let indexed = (params.counts2.z & 8u) != 0u;
	atomicStore(&indirect_args[base + 0u], params.counts1.z);
	atomicStore(&indirect_args[base + 1u], 0u);
	atomicStore(&indirect_args[base + 2u], params.counts1.w);
	atomicStore(&indirect_args[base + 3u], params.counts2.x);
	if (indexed) {
		atomicStore(&indirect_args[base + 4u], params.counts2.y);
	} else {
		atomicStore(&indirect_args[base + 4u], 0u);
	}
}

fn frustum_visible(bmin: vec3<f32>, bmax: vec3<f32>) -> bool {
	if (!(bmin.x <= bmax.x && bmin.y <= bmax.y && bmin.z <= bmax.z)) {
		return false;
	}
	for (var i = 0u; i < 6u; i = i + 1u) {
		let p = params.planes[i];
		let px = select(bmin.x, bmax.x, p.x >= 0.0);
		let py = select(bmin.y, bmax.y, p.y >= 0.0);
		let pz = select(bmin.z, bmax.z, p.z >= 0.0);
		let dist = p.x * px + p.y * py + p.z * pz + p.w;
		let tol = 1e-5 * (1.0 + abs(p.w));
		if (!(dist >= -tol)) {
			return false;
		}
	}
	return true;
}

fn hiz_visible(bmin: vec3<f32>, bmax: vec3<f32>) -> bool {
	let rev = (params.counts2.z & 1u) != 0u;
	var min_u: f32 = 1.0;
	var max_u: f32 = 0.0;
	var min_v: f32 = 1.0;
	var max_v: f32 = 0.0;
	var nearest_z: f32 = select(1.0, 0.0, rev);

	for (var c = 0u; c < 8u; c = c + 1u) {
		let cx = select(bmin.x, bmax.x, (c & 1u) != 0u);
		let cy = select(bmin.y, bmax.y, (c & 2u) != 0u);
		let cz = select(bmin.z, bmax.z, (c & 4u) != 0u);
		let clip = params.view_proj * vec4<f32>(cx, cy, cz, 1.0);

		// Conservatively mark visible if any corner is behind the camera or
		// crosses the near plane so near-clipping boxes are never falsely culled.
		if (clip.w <= 1e-5) {
			return true;
		}
		if (rev) {
			if (clip.z >= clip.w) {
				return true;
			}
		} else {
			if (clip.z <= 0.0) {
				return true;
			}
		}

		let inv_w = 1.0 / clip.w;
		let u = clip.x * inv_w * 0.5 + 0.5;
		let v = 0.5 - clip.y * inv_w * 0.5;
		let z = clamp(clip.z * inv_w, 0.0, 1.0);
		if (!(u == u && v == v && z == z)) {
			return true;
		}

		min_u = min(min_u, u);
		max_u = max(max_u, u);
		min_v = min(min_v, v);
		max_v = max(max_v, v);
		if (rev) {
			nearest_z = max(nearest_z, z);
		} else {
			nearest_z = min(nearest_z, z);
		}
	}

	min_u = clamp(min_u, 0.0, 1.0);
	max_u = clamp(max_u, 0.0, 1.0);
	min_v = clamp(min_v, 0.0, 1.0);
	max_v = clamp(max_v, 0.0, 1.0);

	let hiz_w = params.hiz_info.x;
	let hiz_h = params.hiz_info.y;
	let max_mip = params.hiz_info.z - 1u;

	let px0 = min(u32(floor(min_u * f32(hiz_w))), hiz_w - 1u);
	let px1 = min(u32(floor(max_u * f32(hiz_w))), hiz_w - 1u);
	let py0 = min(u32(floor(min_v * f32(hiz_h))), hiz_h - 1u);
	let py1 = min(u32(floor(max_v * f32(hiz_h))), hiz_h - 1u);

	let span = max(f32(px1 - px0), f32(py1 - py0));
	var mip: u32 = 0u;
	if (span > 1.0) {
		mip = min(u32(ceil(log2(span))), max_mip);
	}

	// Refine mip selection directly against exact integer mip dimensions so
	// odd-sized pyramids never exceed a 2x2 footprint and always choose the
	// tightest conservative level.
	var mw = max(1u, hiz_w >> mip);
	var mh = max(1u, hiz_h >> mip);
	var tx0 = min(u32(floor(min_u * f32(mw))), mw - 1u);
	var tx1 = min(u32(floor(max_u * f32(mw))), mw - 1u);
	var ty0 = min(u32(floor(min_v * f32(mh))), mh - 1u);
	var ty1 = min(u32(floor(max_v * f32(mh))), mh - 1u);

	for (var step = 0u; step < 16u; step = step + 1u) {
		if (((tx1 - tx0) <= 1u && (ty1 - ty0) <= 1u) || mip >= max_mip) {
			break;
		}
		mip = mip + 1u;
		mw = max(1u, hiz_w >> mip);
		mh = max(1u, hiz_h >> mip);
		tx0 = min(u32(floor(min_u * f32(mw))), mw - 1u);
		tx1 = min(u32(floor(max_u * f32(mw))), mw - 1u);
		ty0 = min(u32(floor(min_v * f32(mh))), mh - 1u);
		ty1 = min(u32(floor(max_v * f32(mh))), mh - 1u);
	}

	if (mip > 0u) {
		let pm = mip - 1u;
		let pmw = max(1u, hiz_w >> pm);
		let pmh = max(1u, hiz_h >> pm);
		let ptx0 = min(u32(floor(min_u * f32(pmw))), pmw - 1u);
		let ptx1 = min(u32(floor(max_u * f32(pmw))), pmw - 1u);
		let pty0 = min(u32(floor(min_v * f32(pmh))), pmh - 1u);
		let pty1 = min(u32(floor(max_v * f32(pmh))), pmh - 1u);
		if ((ptx1 - ptx0) <= 1u && (pty1 - pty0) <= 1u) {
			mip = pm;
			tx0 = ptx0;
			tx1 = ptx1;
			ty0 = pty0;
			ty1 = pty1;
		}
	}

	let d00 = textureLoad(hiz_tex, vec2<i32>(i32(tx0), i32(ty0)), i32(mip)).x;
	let d10 = textureLoad(hiz_tex, vec2<i32>(i32(tx1), i32(ty0)), i32(mip)).x;
	let d01 = textureLoad(hiz_tex, vec2<i32>(i32(tx0), i32(ty1)), i32(mip)).x;
	let d11 = textureLoad(hiz_tex, vec2<i32>(i32(tx1), i32(ty1)), i32(mip)).x;
	let bias = params.bias_info.x;

	if (rev) {
		let hiz_min = min(min(d00, d10), min(d01, d11));
		return nearest_z >= hiz_min - bias;
	}
	let hiz_max = max(max(d00, d10), max(d01, d11));
	return nearest_z <= hiz_max + bias;
}

@compute @workgroup_size(64, 1, 1)
fn cull_instances(@builtin(global_invocation_id) gid: vec3<u32>) {
	let idx = gid.y * (params.counts2.w * 64u) + gid.x;
	if (idx >= params.counts0.x) {
		return;
	}

	let b_off = (params.counts0.y + idx) * 2u;
	let bmin = bounds[b_off + 0u].xyz;
	let bmax = bounds[b_off + 1u].xyz;

	if (!frustum_visible(bmin, bmax)) {
		return;
	}
	if ((params.counts2.z & 2u) != 0u) {
		if (!hiz_visible(bmin, bmax)) {
			return;
		}
	}

	let arg_base = params.counts1.y;
	let out_slot = atomicAdd(&indirect_args[arg_base + 1u], 1u);
	visible_indices[params.counts1.x + out_slot] = idx;

	if ((params.counts2.z & 4u) != 0u) {
		let src_word = (params.counts0.z + idx) * 21u;
		let dst_word = (params.counts0.w + out_slot) * 21u;
		for (var w = 0u; w < 21u; w = w + 1u) {
			dst_instances[dst_word + w] = src_instances[src_word + w];
		}
	}
}
`

// NewGPUCuller creates a [GPUCuller] on dev scoped to cx. When
// !dev.SupportsCompute() or opts.ForceCPUFallback is true, the culler runs its
// transparent CPU culling fallback while producing identical GPU indirect draw
// and compacted output buffers.
func NewGPUCuller(cx *core.Scope, dev *gpu.Device, opts GPUCullerOptions) (*GPUCuller, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidGPUCuller)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.gpu_culler"
	}
	itemCap := opts.InitialCapacity
	if itemCap <= 0 {
		itemCap = gpuCullDefaultItemCap
	}
	batchCap := opts.InitialBatchCapacity
	if batchCap <= 0 {
		batchCap = gpuCullDefaultBatchCap
	}

	limits := dev.Limits()
	align := uint64(limits.MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	maxWG := limits.MaxComputeWorkgroupsPerDim
	if maxWG == 0 {
		maxWG = gpuCullDefaultMaxWGDim
	}

	useCompute := !opts.ForceCPUFallback && dev.SupportsCompute() && dev.Capabilities().Features.StorageBuffers

	c := &GPUCuller{
		cx:             cx,
		baseScope:      ownedChildScope(cx),
		dev:            dev,
		label:          label,
		retained:       opts.Retained,
		useCompute:     useCompute,
		align:          align,
		maxWGDim:       maxWG,
		uniformScratch: make([]byte, gpuCullUniformByteSize),
	}

	fail := func(err error) (*GPUCuller, error) {
		_ = c.Close()
		return nil, err
	}

	if useCompute {
		if err := c.initCompute(); err != nil {
			return fail(err)
		}
		if err := c.ensureUniformCapacity(uint32(batchCap)); err != nil {
			return fail(err)
		}
		if err := c.ensureBoundsCapacity(uint32(itemCap)); err != nil {
			return fail(err)
		}
	}
	if err := c.ensureIndirectCapacity(uint32(batchCap)); err != nil {
		return fail(err)
	}
	if err := c.ensureVisIdxCapacity(uint32(itemCap)); err != nil {
		return fail(err)
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = c.Close()
			})
		})
	}
	return c, nil
}

func (c *GPUCuller) initCompute() error {
	dev, sc := c.dev, c.baseScope
	var err error
	runInScope(sc, func() {
		c.layout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
			Label: c.label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
				{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
				{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
				{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
				{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
			},
			Retained: c.retained,
		})
		if err != nil {
			return
		}

		var mod *gpu.ShaderModule
		mod, err = gpu.CompileWGSL(gpuCullComputeWGSL)
		if err != nil {
			err = fmt.Errorf("%w: compile compute culler shader: %w", ErrInvalidGPUCuller, err)
			return
		}
		c.resetPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
			Label:    c.label + ".reset",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "reset_indirect"},
			Layouts:  []*gpu.BindGroupLayout{c.layout},
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		c.cullPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
			Label:    c.label + ".cull",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "cull_instances"},
			Layouts:  []*gpu.BindGroupLayout{c.layout},
			Retained: c.retained,
		})
		if err != nil {
			return
		}

		c.dummySrcStorage, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".dummy_src_storage",
			Size:     4,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		c.dummySrcTrackID = trackGPUResource(sc, GPUResource{
			Label: c.label + ".dummy_src_storage",
			Kind:  GPUResourceBuffer,
			Bytes: c.dummySrcStorage.Size(),
			Owner: gpuCullResourceOwner,
		})

		c.dummyDstStorage, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".dummy_dst_storage",
			Size:     4,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		c.dummyDstTrackID = trackGPUResource(sc, GPUResource{
			Label: c.label + ".dummy_dst_storage",
			Kind:  GPUResourceBuffer,
			Bytes: c.dummyDstStorage.Size(),
			Owner: gpuCullResourceOwner,
		})

		dummyFmt := gpu.FormatRGBA8Unorm
		if dev.SupportsFormat(gpu.FormatR32Float) {
			dummyFmt = gpu.FormatR32Float
		}
		c.dummyHiZTex, err = dev.CreateTexture(sc, gpu.TextureDesc{
			Label:     c.label + ".dummy_hiz",
			Dimension: gpu.Dim2D,
			Width:     1,
			Height:    1,
			Layers:    1,
			MipLevels: 1,
			Format:    dummyFmt,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  c.retained,
		})
		if err != nil {
			return
		}
		c.dummyHiZID = trackGPUResource(sc, GPUResource{
			Label:  c.label + ".dummy_hiz",
			Kind:   GPUResourceTexture,
			Bytes:  dummyFmt.ByteSize(1, 1),
			Format: dummyFmt.String(),
			Owner:  gpuCullResourceOwner,
		})
	})
	return err
}

// Valid reports whether c is open, its owning scope is live, and its GPU device
// is not lost.
func (c *GPUCuller) Valid() bool {
	if c == nil || c.closed || c.dev == nil || c.dev.IsLost() {
		return false
	}
	if c.cx != nil && c.cx.Disposed() {
		return false
	}
	return c.indirectBuf != nil && c.indirectBuf.Valid()
}

// UsesCompute reports whether c runs culling on the GPU compute path.
func (c *GPUCuller) UsesCompute() bool {
	return c.Valid() && c.useCompute
}

// UsesCPUFallback reports whether c runs culling on the CPU fallback path.
func (c *GPUCuller) UsesCPUFallback() bool {
	return c.Valid() && !c.useCompute
}

// BeginFrame resets all per-frame arena write cursors and releases any buffers
// or bind groups retired during growth in the prior frame. Call BeginFrame once
// before recording a new frame's culls.
func (c *GPUCuller) BeginFrame() {
	if c == nil || c.closed {
		return
	}
	c.usedInFrame = false
	c.uniformUsed = 0
	c.indirectUsed = 0
	c.boundsUsed = 0
	c.visIdxUsed = 0
	c.srcInstUsed = 0
	c.dstInstUsed = 0
	_ = c.releaseRetired()
	// Prune any cached bind groups whose Hi-Z texture became invalid (e.g. resized or closed).
	kept := c.bgCache[:0]
	for _, e := range c.bgCache {
		if e.bg != nil && e.bg.Valid() && e.key.hizTex != nil && e.key.hizTex.Valid() &&
			e.key.uniformBuf == c.uniformBuf && e.key.boundsBuf == c.boundsBuf &&
			e.key.visIdxBuf == c.visIdxBuf && e.key.indirectBuf == c.indirectBuf {
			kept = append(kept, e)
		} else {
			if e.bg != nil {
				_ = e.bg.Close()
			}
			disposeScope(e.scope)
		}
	}
	clear(c.bgCache[len(kept):])
	c.bgCache = kept
}

func (c *GPUCuller) releaseRetired() error {
	var err error
	for i := range c.retiredBGs {
		if c.retiredBGs[i].bg != nil {
			err = errors.Join(err, c.retiredBGs[i].bg.Close())
		}
		disposeScope(c.retiredBGs[i].scope)
		c.retiredBGs[i] = gpuCullBGEntry{}
	}
	c.retiredBGs = c.retiredBGs[:0]
	for i := range c.retiredBufs {
		r := &c.retiredBufs[i]
		untrackGPUResource(r.trackID)
		if r.buf != nil {
			err = errors.Join(err, r.buf.Close())
		}
		disposeScope(r.scope)
		*r = gpuCullRetiredBuf{}
	}
	c.retiredBufs = c.retiredBufs[:0]
	return err
}

func (c *GPUCuller) retireBuffer(sc *core.Scope, buf *gpu.Buffer, tid uint64) {
	if buf == nil {
		return
	}
	if c.usedInFrame {
		c.retiredBufs = append(c.retiredBufs, gpuCullRetiredBuf{scope: sc, buf: buf, trackID: tid})
		return
	}
	untrackGPUResource(tid)
	_ = buf.Close()
	disposeScope(sc)
}

func (c *GPUCuller) retireAllCachedBGs() {
	if len(c.bgCache) == 0 {
		return
	}
	if c.usedInFrame {
		c.retiredBGs = append(c.retiredBGs, c.bgCache...)
	} else {
		for _, e := range c.bgCache {
			if e.bg != nil {
				_ = e.bg.Close()
			}
			disposeScope(e.scope)
		}
	}
	clear(c.bgCache)
	c.bgCache = c.bgCache[:0]
}

func growCapU32(cur, need uint32) uint32 {
	next := cur * 2
	if next < need {
		next = need
	}
	if next == 0 {
		next = 1
	}
	return next
}

func computeGPUCullDispatch(count, maxWGDim uint32) (gx, gy uint32, err error) {
	if count == 0 {
		return 0, 0, nil
	}
	if maxWGDim == 0 {
		maxWGDim = gpuCullDefaultMaxWGDim
	}
	totalGroups := (uint64(count) + gpuCullWorkgroupSize - 1) / gpuCullWorkgroupSize
	maxWG := uint64(maxWGDim)
	if totalGroups <= maxWG {
		return uint32(totalGroups), 1, nil
	}
	gy64 := (totalGroups + maxWG - 1) / maxWG
	if gy64 > maxWG {
		return 0, 0, fmt.Errorf("%w: item count %d exceeds 2D compute dispatch capacity (%d x %d x %d)", ErrInvalidGPUCuller, count, maxWGDim, maxWGDim, gpuCullWorkgroupSize)
	}
	return maxWGDim, uint32(gy64), nil
}

func (c *GPUCuller) ensureUniformCapacity(need uint32) error {
	if c.uniformBuf != nil && c.uniformBuf.Valid() && need <= c.uniformCap {
		return nil
	}
	nextCap := growCapU32(c.uniformCap, need)
	size := uint64(nextCap) * c.align
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: uniform ring size %d exceeds MaxBufferSize %d", ErrInvalidGPUCuller, size, maxBuf)
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".uniforms",
			Size:     size,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".uniforms",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: gpuCullResourceOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	c.retireAllCachedBGs()
	c.retireBuffer(c.uniformScope, c.uniformBuf, c.uniformTrackID)
	c.uniformScope = sc
	c.uniformBuf = buf
	c.uniformTrackID = tid
	c.uniformCap = nextCap
	c.uniformUsed = 0
	return nil
}

func (c *GPUCuller) ensureIndirectCapacity(need uint32) error {
	if c.indirectBuf != nil && c.indirectBuf.Valid() && need <= c.indirectCap {
		return nil
	}
	nextCap := growCapU32(c.indirectCap, need)
	size := uint64(nextCap) * gpuCullIndirectStride
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: indirect buffer size %d exceeds MaxBufferSize %d", ErrInvalidGPUCuller, size, maxBuf)
	}
	usage := gpu.UsageIndirect | gpu.UsageCopyDst | gpu.UsageCopySrc
	if c.useCompute {
		usage |= gpu.UsageStorage
		if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
			return fmt.Errorf("%w: indirect buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPUCuller, size, maxSB)
		}
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".indirect",
			Size:     size,
			Usage:    usage,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".indirect",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: gpuCullResourceOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	c.retireAllCachedBGs()
	c.retireBuffer(c.indirectScope, c.indirectBuf, c.indirectTrackID)
	c.indirectScope = sc
	c.indirectBuf = buf
	c.indirectTrackID = tid
	c.indirectCap = nextCap
	c.indirectUsed = 0
	return nil
}

func (c *GPUCuller) ensureBoundsCapacity(need uint32) error {
	if need == 0 {
		need = 1
	}
	if c.boundsBuf != nil && c.boundsBuf.Valid() && need <= c.boundsCap {
		return nil
	}
	nextCap := growCapU32(c.boundsCap, need)
	size := uint64(nextCap) * gpuCullBoundsStride
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: bounds buffer size %d exceeds MaxBufferSize %d", ErrInvalidGPUCuller, size, maxBuf)
	}
	if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
		return fmt.Errorf("%w: bounds buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPUCuller, size, maxSB)
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".bounds",
			Size:     size,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".bounds",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: gpuCullResourceOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	c.retireAllCachedBGs()
	c.retireBuffer(c.boundsScope, c.boundsBuf, c.boundsTrackID)
	c.boundsScope = sc
	c.boundsBuf = buf
	c.boundsTrackID = tid
	c.boundsCap = nextCap
	c.boundsUsed = 0
	return nil
}

func (c *GPUCuller) ensureVisIdxCapacity(need uint32) error {
	if need == 0 {
		need = 1
	}
	if c.visIdxBuf != nil && c.visIdxBuf.Valid() && need <= c.visIdxCap {
		return nil
	}
	nextCap := growCapU32(c.visIdxCap, need)
	size := uint64(nextCap) * 4
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: visible indices buffer size %d exceeds MaxBufferSize %d", ErrInvalidGPUCuller, size, maxBuf)
	}
	usage := gpu.UsageCopyDst | gpu.UsageCopySrc
	if c.useCompute {
		usage |= gpu.UsageStorage
		if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
			return fmt.Errorf("%w: visible indices buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPUCuller, size, maxSB)
		}
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".visible_indices",
			Size:     size,
			Usage:    usage,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".visible_indices",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: gpuCullResourceOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	c.retireAllCachedBGs()
	c.retireBuffer(c.visIdxScope, c.visIdxBuf, c.visIdxTrackID)
	c.visIdxScope = sc
	c.visIdxBuf = buf
	c.visIdxTrackID = tid
	c.visIdxCap = nextCap
	c.visIdxUsed = 0
	return nil
}

func (c *GPUCuller) ensureInstanceCapacity(needSrc, needDst uint32) error {
	if c.useCompute {
		if needSrc == 0 {
			needSrc = 1
		}
		if c.srcInstBuf == nil || !c.srcInstBuf.Valid() || needSrc > c.srcInstCap {
			nextCap := growCapU32(c.srcInstCap, needSrc)
			size := uint64(nextCap) * InstanceStride
			if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
				return fmt.Errorf("%w: source instance buffer size %d exceeds MaxBufferSize %d", ErrInvalidGPUCuller, size, maxBuf)
			}
			if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
				return fmt.Errorf("%w: source instance buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPUCuller, size, maxSB)
			}
			sc := ownedChildScope(c.cx)
			var (
				buf *gpu.Buffer
				tid uint64
				err error
			)
			runInScope(sc, func() {
				buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
					Label:    c.label + ".src_instances",
					Size:     size,
					Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
					Retained: c.retained,
				})
				if err != nil {
					return
				}
				tid = trackGPUResource(sc, GPUResource{
					Label: c.label + ".src_instances",
					Kind:  GPUResourceBuffer,
					Bytes: buf.Size(),
					Owner: gpuCullResourceOwner,
				})
			})
			if err != nil {
				disposeScope(sc)
				return err
			}
			c.retireAllCachedBGs()
			c.retireBuffer(c.srcInstScope, c.srcInstBuf, c.srcInstTrackID)
			c.srcInstScope = sc
			c.srcInstBuf = buf
			c.srcInstTrackID = tid
			c.srcInstCap = nextCap
			c.srcInstUsed = 0
		}
	}
	if needDst == 0 {
		needDst = 1
	}
	if c.dstInstBuf == nil || !c.dstInstBuf.Valid() || needDst > c.dstInstCap {
		nextCap := growCapU32(c.dstInstCap, needDst)
		size := uint64(nextCap) * InstanceStride
		if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
			return fmt.Errorf("%w: compacted instance buffer size %d exceeds MaxBufferSize %d", ErrInvalidGPUCuller, size, maxBuf)
		}
		usage := gpu.UsageVertex | gpu.UsageCopyDst | gpu.UsageCopySrc
		if c.useCompute {
			usage |= gpu.UsageStorage
			if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
				return fmt.Errorf("%w: compacted instance buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPUCuller, size, maxSB)
			}
		}
		sc := ownedChildScope(c.cx)
		var (
			buf *gpu.Buffer
			tid uint64
			err error
		)
		runInScope(sc, func() {
			buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
				Label:    c.label + ".dst_instances",
				Size:     size,
				Usage:    usage,
				Retained: c.retained,
			})
			if err != nil {
				return
			}
			tid = trackGPUResource(sc, GPUResource{
				Label: c.label + ".dst_instances",
				Kind:  GPUResourceBuffer,
				Bytes: buf.Size(),
				Owner: gpuCullResourceOwner,
			})
		})
		if err != nil {
			disposeScope(sc)
			return err
		}
		c.retireAllCachedBGs()
		c.retireBuffer(c.dstInstScope, c.dstInstBuf, c.dstInstTrackID)
		c.dstInstScope = sc
		c.dstInstBuf = buf
		c.dstInstTrackID = tid
		c.dstInstCap = nextCap
		c.dstInstUsed = 0
	}
	return nil
}

func (c *GPUCuller) getComputeBindGroup(srcInst, dstInst *gpu.Buffer, hizTex *gpu.Texture) (*gpu.BindGroup, error) {
	if srcInst == nil {
		srcInst = c.dummySrcStorage
	}
	if dstInst == nil {
		dstInst = c.dummyDstStorage
	}
	if hizTex == nil {
		hizTex = c.dummyHiZTex
	}
	key := gpuCullBGKey{
		uniformBuf:  c.uniformBuf,
		boundsBuf:   c.boundsBuf,
		srcInstBuf:  srcInst,
		dstInstBuf:  dstInst,
		visIdxBuf:   c.visIdxBuf,
		indirectBuf: c.indirectBuf,
		hizTex:      hizTex,
	}
	for i := range c.bgCache {
		if c.bgCache[i].key == key && c.bgCache[i].bg != nil && c.bgCache[i].bg.Valid() {
			return c.bgCache[i].bg, nil
		}
	}
	sc := ownedChildScope(c.cx)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = c.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  c.label + ".bg",
			Layout: c.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: c.uniformBuf, Size: gpuCullUniformByteSize},
				{Binding: 1, Buffer: c.boundsBuf},
				{Binding: 2, Buffer: srcInst},
				{Binding: 3, Buffer: dstInst},
				{Binding: 4, Buffer: c.visIdxBuf},
				{Binding: 5, Buffer: c.indirectBuf},
				{Binding: 6, Texture: hizTex},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	c.bgCache = append(c.bgCache, gpuCullBGEntry{key: key, scope: sc, bg: bg})
	return bg, nil
}

func validateGPUCullOptions(opts GPUCullOptions) (float32, error) {
	for i := range 16 {
		if !finite(opts.ViewProj[i]) {
			return 0, fmt.Errorf("%w: ViewProj contains non-finite value", ErrInvalidGPUCuller)
		}
	}
	if !finite(opts.DepthBias) || opts.DepthBias < 0 {
		return 0, fmt.Errorf("%w: DepthBias %v must be finite and non-negative", ErrInvalidGPUCuller, opts.DepthBias)
	}
	bias := opts.DepthBias
	if bias == 0 {
		bias = DefaultGPUCullDepthBias
	}
	if opts.HiZ != nil {
		if !opts.HiZ.Valid() {
			return 0, fmt.Errorf("%w: HiZPyramid is not valid", ErrInvalidGPUCuller)
		}
		if opts.HiZ.ReversedZ() != opts.ReversedZ {
			return 0, fmt.Errorf("%w: HiZPyramid ReversedZ (%v) does not match GPUCullOptions.ReversedZ (%v)", ErrInvalidGPUCuller, opts.HiZ.ReversedZ(), opts.ReversedZ)
		}
	}
	if opts.CPUSoftwareOccluder != nil && opts.CPUSoftwareOccluder.ReversedZ != opts.ReversedZ {
		return 0, fmt.Errorf("%w: CPUSoftwareOccluder ReversedZ (%v) does not match GPUCullOptions.ReversedZ (%v)", ErrInvalidGPUCuller, opts.CPUSoftwareOccluder.ReversedZ, opts.ReversedZ)
	}
	return bias, nil
}

func resolveDrawSpec(spec GPUIndirectDrawSpec) (GPUIndirectDrawSpec, error) {
	if spec.Mesh != nil {
		if !spec.Mesh.Valid() {
			return spec, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid GPU mesh"}
		}
		if spec.Count == 0 {
			spec.Indexed = spec.Mesh.Indexed()
			if spec.Indexed {
				spec.Count = spec.Mesh.IndexCount()
			} else {
				spec.Count = spec.Mesh.VertexCount()
			}
		} else if spec.Indexed != spec.Mesh.Indexed() {
			return spec, fmt.Errorf("%w: GPUIndirectDrawSpec.Indexed (%v) does not match Mesh.Indexed (%v)", ErrInvalidGPUCuller, spec.Indexed, spec.Mesh.Indexed())
		}
	}
	return spec, nil
}

// ComputePassTarget is implemented by both [*gpu.Encoder] and [*gpu.Frame],
// allowing [GPUCuller] to record compute culling passes into either a headless
// encoder or a live gpu.View frame without calling dev.Submit.
type ComputePassTarget interface {
	BeginComputePass() *gpu.ComputePass
}

func isNilComputeTarget(t ComputePassTarget) bool {
	if t == nil {
		return true
	}
	switch v := t.(type) {
	case *gpu.Encoder:
		return v == nil
	case *gpu.Frame:
		return v == nil
	default:
		return false
	}
}

// CullBounds tests each world-space AABB in bounds against the 6 frustum planes
// of opts.ViewProj and (when opts.HiZ != nil on the compute path) against the
// Hi-Z pyramid, compacting visible indices into [GPUCullResult.VisibleIndicesBuffer]
// and writing the indirect draw arguments into [GPUCullResult.IndirectBuffer].
func (c *GPUCuller) CullBounds(target ComputePassTarget, bounds []math3d.AABB, draw GPUIndirectDrawSpec, opts GPUCullOptions) (GPUCullResult, error) {
	return c.cullInternal(target, bounds, nil, draw, opts, false)
}

// CullMultiMesh transforms m.Mesh.Bounds() by each visible instance transform
// in m, culls off-frustum and Hi-Z-occluded instances, compacts visible
// [InstanceStride] records into [GPUCullResult.InstanceBuffer] and visible
// indices into [GPUCullResult.VisibleIndicesBuffer], and writes the indirect
// draw arguments for m.Mesh with zero CPU readbacks on the GPU path.
func (c *GPUCuller) CullMultiMesh(target ComputePassTarget, m MultiMesh, opts GPUCullOptions) (GPUCullResult, error) {
	if c == nil || c.closed {
		return GPUCullResult{}, fmt.Errorf("%w: GPUCuller is closed", ErrInvalidGPUCuller)
	}
	if err := m.Validate(); err != nil {
		return GPUCullResult{}, err
	}
	if m.Mesh == nil || !m.Mesh.Valid() {
		return GPUCullResult{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: MultiMesh has nil or invalid Mesh"}
	}
	c.cpuBoundsTmp = m.WorldBounds(c.cpuBoundsTmp[:0])
	c.instScratch = m.appendVisibleInstanceData(c.instScratch[:0])

	draw := GPUIndirectDrawSpec{
		Mesh:    m.Mesh,
		Indexed: m.Mesh.Indexed(),
	}
	if draw.Indexed {
		draw.Count = m.Mesh.IndexCount()
	} else {
		draw.Count = m.Mesh.VertexCount()
	}
	return c.cullInternal(target, c.cpuBoundsTmp, c.instScratch, draw, opts, true)
}

// CullInstances is a convenience wrapper around [GPUCuller.CullMultiMesh] for
// callers holding separate mesh, transform, color, and custom-data slices.
func (c *GPUCuller) CullInstances(target ComputePassTarget, mesh *GPUMesh, transforms []math3d.Mat4, colors []core.Color, custom []math3d.Vec4, opts GPUCullOptions) (GPUCullResult, error) {
	return c.CullMultiMesh(target, MultiMesh{
		Mesh:       mesh,
		Transforms: transforms,
		Colors:     colors,
		CustomData: custom,
	}, opts)
}

func (c *GPUCuller) cullInternal(target ComputePassTarget, bounds []math3d.AABB, packedInstances []byte, draw GPUIndirectDrawSpec, opts GPUCullOptions, compactInstances bool) (GPUCullResult, error) {
	if c == nil || c.closed {
		return GPUCullResult{}, fmt.Errorf("%w: GPUCuller is closed", ErrInvalidGPUCuller)
	}
	if c.dev == nil || c.dev.IsLost() {
		return GPUCullResult{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if c.cx != nil && c.cx.Disposed() {
		return GPUCullResult{}, fmt.Errorf("%w: owning scope is disposed", ErrInvalidGPUCuller)
	}
	if !c.Valid() {
		return GPUCullResult{}, fmt.Errorf("%w: GPUCuller buffers are not valid", ErrInvalidGPUCuller)
	}
	if isNilComputeTarget(target) {
		return GPUCullResult{}, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil compute pass target"}
	}

	bias, err := validateGPUCullOptions(opts)
	if err != nil {
		return GPUCullResult{}, err
	}
	draw, err = resolveDrawSpec(draw)
	if err != nil {
		return GPUCullResult{}, err
	}

	count := uint32(len(bounds))
	var gx, gy uint32
	if c.useCompute && count > 0 {
		gx, gy, err = computeGPUCullDispatch(count, c.maxWGDim)
		if err != nil {
			return GPUCullResult{}, err
		}
	}

	if err := c.ensureIndirectCapacity(c.indirectUsed + 1); err != nil {
		return GPUCullResult{}, err
	}
	argSlot := c.indirectUsed
	c.indirectUsed++
	argByteOffset := uint64(argSlot) * gpuCullIndirectStride

	if err := c.ensureVisIdxCapacity(c.visIdxUsed + max(count, 1)); err != nil {
		return GPUCullResult{}, err
	}
	visIdxBase := c.visIdxUsed
	c.visIdxUsed += max(count, 1)

	var srcInstBase, dstInstBase uint32
	if compactInstances {
		if err := c.ensureInstanceCapacity(c.srcInstUsed+max(count, 1), c.dstInstUsed+max(count, 1)); err != nil {
			return GPUCullResult{}, err
		}
		srcInstBase = c.srcInstUsed
		dstInstBase = c.dstInstUsed
		c.srcInstUsed += max(count, 1)
		c.dstInstUsed += max(count, 1)
	}

	planes := extractCullFrustumPlanes(opts.ViewProj)

	if !c.useCompute {
		c.usedInFrame = true
		return c.cullCPU(bounds, packedInstances, draw, opts, planes, argByteOffset, visIdxBase, dstInstBase, compactInstances)
	}

	if err := c.ensureUniformCapacity(c.uniformUsed + 1); err != nil {
		return GPUCullResult{}, err
	}
	uniformSlot := c.uniformUsed
	c.uniformUsed++

	if err := c.ensureBoundsCapacity(c.boundsUsed + max(count, 1)); err != nil {
		return GPUCullResult{}, err
	}
	boundsBase := c.boundsUsed
	c.boundsUsed += max(count, 1)

	c.usedInFrame = true

	if count > 0 {
		c.boundsScratch = packCullBounds(c.boundsScratch[:0], bounds)
		c.dev.WriteBuffer(c.boundsBuf, uint64(boundsBase)*gpuCullBoundsStride, c.boundsScratch)
		if compactInstances && len(packedInstances) > 0 {
			c.dev.WriteBuffer(c.srcInstBuf, uint64(srcInstBase)*InstanceStride, packedInstances)
		}
	}

	var flags uint32
	if opts.ReversedZ {
		flags |= gpuCullFlagReversedZ
	}
	var hizTex *gpu.Texture
	var hizW, hizH, hizMips uint32
	if opts.HiZ != nil {
		flags |= gpuCullFlagUseHiZ
		hizTex = opts.HiZ.Texture()
		hizW = opts.HiZ.Width()
		hizH = opts.HiZ.Height()
		hizMips = opts.HiZ.MipCount()
	}
	if compactInstances {
		flags |= gpuCullFlagCompactInst
	}
	if draw.Indexed {
		flags |= gpuCullFlagIndexed
	}

	arg3 := draw.FirstInstance
	if draw.Indexed {
		arg3 = uint32(draw.BaseVertex)
	}
	encodeCullUniform(c.uniformScratch, opts.ViewProj, planes,
		count, boundsBase, srcInstBase, dstInstBase,
		visIdxBase, argSlot*gpuCullIndirectWords, draw.Count, draw.FirstElement,
		arg3, draw.FirstInstance, flags, gx,
		hizW, hizH, hizMips, bias,
	)
	uniformByteOffset := uint64(uniformSlot) * c.align
	c.dev.WriteBuffer(c.uniformBuf, uniformByteOffset, c.uniformScratch)

	var srcInstBuf, dstInstBuf *gpu.Buffer
	if compactInstances {
		srcInstBuf = c.srcInstBuf
		dstInstBuf = c.dstInstBuf
	}
	bg, err := c.getComputeBindGroup(srcInstBuf, dstInstBuf, hizTex)
	if err != nil {
		return GPUCullResult{}, err
	}

	// Pass 1: GPU-side reset of the indirect argument slot (instanceCount = 0)
	// in exact pass order so multiple culls in one encoder never collide.
	cpReset := target.BeginComputePass()
	if cpReset == nil {
		return GPUCullResult{}, fmt.Errorf("%w: failed to begin indirect reset compute pass", ErrInvalidGPUCuller)
	}
	cpReset.SetPipeline(c.resetPipe)
	cpReset.SetBindGroup(0, bg, uint32(uniformByteOffset))
	if err := cpReset.Dispatch(1, 1, 1); err != nil {
		cpReset.End()
		return GPUCullResult{}, fmt.Errorf("render3d: GPUCuller reset dispatch failed: %w", err)
	}
	cpReset.End()

	// Pass 2: Frustum + Hi-Z occlusion culling and atomic compaction.
	if count > 0 {
		cpCull := target.BeginComputePass()
		if cpCull == nil {
			return GPUCullResult{}, fmt.Errorf("%w: failed to begin cull compute pass", ErrInvalidGPUCuller)
		}
		cpCull.SetPipeline(c.cullPipe)
		cpCull.SetBindGroup(0, bg, uint32(uniformByteOffset))
		if err := cpCull.Dispatch(gx, gy, 1); err != nil {
			cpCull.End()
			return GPUCullResult{}, fmt.Errorf("render3d: GPUCuller cull dispatch failed: %w", err)
		}
		cpCull.End()
	}

	res := GPUCullResult{
		Mesh:                 draw.Mesh,
		IndirectBuffer:       c.indirectBuf,
		IndirectOffset:       argByteOffset,
		Indexed:              draw.Indexed,
		VisibleIndicesBuffer: c.visIdxBuf,
		VisibleIndicesOffset: uint64(visIdxBase) * 4,
		MaxInstances:         count,
		HasCPUCount:          false,
	}
	if compactInstances {
		res.InstanceBuffer = c.dstInstBuf
		res.InstanceOffset = uint64(dstInstBase) * InstanceStride
	}
	return res, nil
}

func (c *GPUCuller) cullCPU(
	bounds []math3d.AABB,
	packedInstances []byte,
	draw GPUIndirectDrawSpec,
	opts GPUCullOptions,
	planes [6]math3d.Vec4,
	argByteOffset uint64,
	visIdxBase uint32,
	dstInstBase uint32,
	compactInstances bool,
) (GPUCullResult, error) {
	c.cpuVisIdx = c.cpuVisIdx[:0]
	c.cpuDstInst = c.cpuDstInst[:0]
	if need := len(bounds) * 4; cap(c.cpuVisIdx) < need {
		c.cpuVisIdx = make([]byte, 0, need)
	}
	if compactInstances {
		if need := len(bounds) * InstanceStride; cap(c.cpuDstInst) < need {
			c.cpuDstInst = make([]byte, 0, need)
		}
	}

	var negTols [6]float32
	for p := range 6 {
		negTols[p] = -float32(1e-5) * (1 + absf32(planes[p].W))
	}

	var visCount uint32
	for i := range bounds {
		b := bounds[i]
		if !frustumVisibleCPUTols(b, &planes, &negTols) {
			continue
		}
		if opts.CPUSoftwareOccluder != nil && !opts.CPUSoftwareOccluder.TestAABB(b, opts.ViewProj) {
			continue
		}
		c.cpuVisIdx = binary.LittleEndian.AppendUint32(c.cpuVisIdx, uint32(i))
		if compactInstances {
			off := i * InstanceStride
			c.cpuDstInst = append(c.cpuDstInst, packedInstances[off:off+InstanceStride]...)
		}
		visCount++
	}

	var argBytes [gpuCullIndirectStride]byte
	binary.LittleEndian.PutUint32(argBytes[0:], draw.Count)
	binary.LittleEndian.PutUint32(argBytes[4:], visCount)
	binary.LittleEndian.PutUint32(argBytes[8:], draw.FirstElement)
	if draw.Indexed {
		binary.LittleEndian.PutUint32(argBytes[12:], uint32(draw.BaseVertex))
		binary.LittleEndian.PutUint32(argBytes[16:], draw.FirstInstance)
	} else {
		binary.LittleEndian.PutUint32(argBytes[12:], draw.FirstInstance)
	}
	c.dev.WriteBuffer(c.indirectBuf, argByteOffset, argBytes[:])
	if len(c.cpuVisIdx) > 0 {
		c.dev.WriteBuffer(c.visIdxBuf, uint64(visIdxBase)*4, c.cpuVisIdx)
	}
	if compactInstances && len(c.cpuDstInst) > 0 {
		c.dev.WriteBuffer(c.dstInstBuf, uint64(dstInstBase)*InstanceStride, c.cpuDstInst)
	}

	res := GPUCullResult{
		Mesh:                 draw.Mesh,
		IndirectBuffer:       c.indirectBuf,
		IndirectOffset:       argByteOffset,
		Indexed:              draw.Indexed,
		VisibleIndicesBuffer: c.visIdxBuf,
		VisibleIndicesOffset: uint64(visIdxBase) * 4,
		MaxInstances:         uint32(len(bounds)),
		CPUVisibleCount:      visCount,
		HasCPUCount:          true,
	}
	if compactInstances {
		res.InstanceBuffer = c.dstInstBuf
		res.InstanceOffset = uint64(dstInstBase) * InstanceStride
	}
	return res, nil
}

// Close releases all GPU resources (active and retired) owned by c immediately
// rather than waiting for scope disposal. Safe to call more than once.
func (c *GPUCuller) Close() error {
	if c == nil || c.closed {
		return nil
	}
	c.closed = true
	c.usedInFrame = false

	var err error
	err = errors.Join(err, c.releaseRetired())

	for _, e := range c.bgCache {
		if e.bg != nil {
			err = errors.Join(err, e.bg.Close())
		}
		disposeScope(e.scope)
	}
	c.bgCache = nil

	closeBuf := func(sc **core.Scope, b **gpu.Buffer, tid *uint64) {
		untrackGPUResource(*tid)
		*tid = 0
		if *b != nil {
			err = errors.Join(err, (*b).Close())
			*b = nil
		}
		disposeScope(*sc)
		*sc = nil
	}
	closeBuf(&c.uniformScope, &c.uniformBuf, &c.uniformTrackID)
	closeBuf(&c.indirectScope, &c.indirectBuf, &c.indirectTrackID)
	closeBuf(&c.boundsScope, &c.boundsBuf, &c.boundsTrackID)
	closeBuf(&c.visIdxScope, &c.visIdxBuf, &c.visIdxTrackID)
	closeBuf(&c.srcInstScope, &c.srcInstBuf, &c.srcInstTrackID)
	closeBuf(&c.dstInstScope, &c.dstInstBuf, &c.dstInstTrackID)

	untrackGPUResource(c.dummySrcTrackID)
	c.dummySrcTrackID = 0
	if c.dummySrcStorage != nil {
		err = errors.Join(err, c.dummySrcStorage.Close())
		c.dummySrcStorage = nil
	}
	untrackGPUResource(c.dummyDstTrackID)
	c.dummyDstTrackID = 0
	if c.dummyDstStorage != nil {
		err = errors.Join(err, c.dummyDstStorage.Close())
		c.dummyDstStorage = nil
	}
	untrackGPUResource(c.dummyHiZID)
	c.dummyHiZID = 0
	if c.dummyHiZTex != nil {
		err = errors.Join(err, c.dummyHiZTex.Close())
		c.dummyHiZTex = nil
	}
	if c.resetPipe != nil {
		err = errors.Join(err, c.resetPipe.Close())
		c.resetPipe = nil
	}
	if c.cullPipe != nil {
		err = errors.Join(err, c.cullPipe.Close())
		c.cullPipe = nil
	}
	if c.layout != nil {
		err = errors.Join(err, c.layout.Close())
		c.layout = nil
	}
	disposeScope(c.baseScope)
	c.baseScope = nil
	return err
}

// extractCullFrustumPlanes extracts six normalized inward-pointing clip-space
// frustum planes for [0, 1] NDC depth, handling forward-Z, reversed-Z, and
// infinite reversed-Z (where r2 has zero normal and positive D).
func extractCullFrustumPlanes(vp math3d.Mat4) [6]math3d.Vec4 {
	r0 := vp.Row(0)
	r1 := vp.Row(1)
	r2 := vp.Row(2)
	r3 := vp.Row(3)
	raw := [6]math3d.Vec4{
		r3.Add(r0), // Left:   c.x >= -c.w
		r3.Sub(r0), // Right:  c.x <= +c.w
		r3.Add(r1), // Bottom: c.y >= -c.w
		r3.Sub(r1), // Top:    c.y <= +c.w
		r2,         // Near (forward-Z) or Far (reversed-Z; infinite => (0,0,0,near))
		r3.Sub(r2), // Far (forward-Z) or Near (reversed-Z)
	}
	var out [6]math3d.Vec4
	for i, v := range raw {
		l := float32(math.Sqrt(float64(v.X)*float64(v.X) + float64(v.Y)*float64(v.Y) + float64(v.Z)*float64(v.Z)))
		if l < 1e-12 {
			// Degenerate/infinite plane (e.g. infinite reversed-Z far plane r2 = (0,0,0,near)).
			if v.W >= 0 {
				out[i] = math3d.Vec4{W: 1}
			} else {
				out[i] = math3d.Vec4{W: -1}
			}
			continue
		}
		inv := 1.0 / l
		out[i] = math3d.Vec4{X: v.X * inv, Y: v.Y * inv, Z: v.Z * inv, W: v.W * inv}
	}
	return out
}

func frustumVisibleCPUTols(b math3d.AABB, planes *[6]math3d.Vec4, negTols *[6]float32) bool {
	if !finite3(b.Min) || !finite3(b.Max) || b.Empty() {
		return false
	}
	for i := range 6 {
		p := &planes[i]
		px := b.Min.X
		if p.X >= 0 {
			px = b.Max.X
		}
		py := b.Min.Y
		if p.Y >= 0 {
			py = b.Max.Y
		}
		pz := b.Min.Z
		if p.Z >= 0 {
			pz = b.Max.Z
		}
		if p.X*px+p.Y*py+p.Z*pz+p.W < negTols[i] {
			return false
		}
	}
	return true
}

func packCullBounds(dst []byte, bounds []math3d.AABB) []byte {
	n := len(bounds)
	if n == 0 {
		return dst
	}
	start := len(dst)
	totalBytes := n * gpuCullBoundsStride
	dst = grow(dst, totalBytes)
	out := dst[start : start+totalBytes]
	_ = out[totalBytes-1]
	for i := range bounds {
		b := bounds[i]
		rec := out[:gpuCullBoundsStride:gpuCullBoundsStride]
		_ = rec[gpuCullBoundsStride-1]
		bmin, bmax := b.Min, b.Max
		if !finite3(bmin) || !finite3(bmax) || b.Empty() {
			// Sanitize non-finite or empty AABBs to an inverted finite sentinel so
			// WGSL frustum_visible rejects them without NaN/Inf arithmetic or UB.
			bmin = math3d.Vec3{X: 1, Y: 1, Z: 1}
			bmax = math3d.Vec3{X: -1, Y: -1, Z: -1}
		}
		binary.LittleEndian.PutUint32(rec[0:4], math.Float32bits(bmin.X))
		binary.LittleEndian.PutUint32(rec[4:8], math.Float32bits(bmin.Y))
		binary.LittleEndian.PutUint32(rec[8:12], math.Float32bits(bmin.Z))
		binary.LittleEndian.PutUint32(rec[12:16], 0)
		binary.LittleEndian.PutUint32(rec[16:20], math.Float32bits(bmax.X))
		binary.LittleEndian.PutUint32(rec[20:24], math.Float32bits(bmax.Y))
		binary.LittleEndian.PutUint32(rec[24:28], math.Float32bits(bmax.Z))
		binary.LittleEndian.PutUint32(rec[28:32], 0)
		out = out[gpuCullBoundsStride:]
	}
	return dst
}

func encodeCullUniform(
	dst []byte,
	vp math3d.Mat4,
	planes [6]math3d.Vec4,
	itemCount, boundsBase, srcInstBase, dstInstBase uint32,
	visIdxBase, argWordBase, drawCount, firstElem uint32,
	arg3, firstInstance, flags, dispatchWidth uint32,
	hizW, hizH, hizMips uint32,
	depthBias float32,
) {
	clear(dst[:gpuCullUniformByteSize])
	for i := range 16 {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(vp[i]))
	}
	for i := range 6 {
		off := 64 + i*16
		binary.LittleEndian.PutUint32(dst[off+0:], math.Float32bits(planes[i].X))
		binary.LittleEndian.PutUint32(dst[off+4:], math.Float32bits(planes[i].Y))
		binary.LittleEndian.PutUint32(dst[off+8:], math.Float32bits(planes[i].Z))
		binary.LittleEndian.PutUint32(dst[off+12:], math.Float32bits(planes[i].W))
	}
	binary.LittleEndian.PutUint32(dst[160:], itemCount)
	binary.LittleEndian.PutUint32(dst[164:], boundsBase)
	binary.LittleEndian.PutUint32(dst[168:], srcInstBase)
	binary.LittleEndian.PutUint32(dst[172:], dstInstBase)

	binary.LittleEndian.PutUint32(dst[176:], visIdxBase)
	binary.LittleEndian.PutUint32(dst[180:], argWordBase)
	binary.LittleEndian.PutUint32(dst[184:], drawCount)
	binary.LittleEndian.PutUint32(dst[188:], firstElem)

	binary.LittleEndian.PutUint32(dst[192:], arg3)
	binary.LittleEndian.PutUint32(dst[196:], firstInstance)
	binary.LittleEndian.PutUint32(dst[200:], flags)
	binary.LittleEndian.PutUint32(dst[204:], dispatchWidth)

	binary.LittleEndian.PutUint32(dst[208:], hizW)
	binary.LittleEndian.PutUint32(dst[212:], hizH)
	binary.LittleEndian.PutUint32(dst[216:], hizMips)
	binary.LittleEndian.PutUint32(dst[220:], 0)

	binary.LittleEndian.PutUint32(dst[224:], math.Float32bits(depthBias))
}
