package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	meshletResourceOwner     = "meshlet"
	meshletCullWorkgroupSize = 64
	meshletCullUniformBytes  = 240
	meshletWorkItemBytes     = 16 // vec4<u32>: (clusterIdx, globalInstIdx, packedBayerInterval, level)
	meshletIndirectStride    = 32 // 8 x u32 (16-byte DrawIndirect + padding, 4-byte aligned)
	meshletIndirectWords     = meshletIndirectStride / 4
	meshletBlockStateWords   = 3 // (maskLo, maskHi, exclusiveOffset) per 64-candidate block
	meshletBlockStateBytes   = meshletBlockStateWords * 4
	meshletDefaultBatchCap   = 16
	meshletDefaultInstCap    = 64
	meshletDefaultQueueCap   = 1024
	meshletDefaultBlockCap   = 64
	meshletFullBayerInterval = uint32(0xffff0000) // lo = 0, hi = 65535 -> [0.0, 1.0)
	meshletFlagReversedZ     = uint32(1 << 0)
	meshletFlagUseHiZ        = uint32(1 << 1)
	meshletFlagNoFrustumCull = uint32(1 << 2)
	meshletFlagBackfaceCull  = uint32(1 << 3)
)

// GPUMeshletAsset holds the GPU vertex, padded cluster-index, and 80-byte
// cluster metadata buffers uploaded from a [MeshletAsset].
type GPUMeshletAsset struct {
	asset          *MeshletAsset
	vertexBuf      *gpu.Buffer
	indexBuf       *gpu.Buffer
	clusterBuf     *gpu.Buffer
	vertexCount    uint32
	clusterCount   uint32
	maxLevel       uint32
	finestTris     uint32
	coarsestTris   uint32
	bounds         math3d.AABB
	storageEnabled bool
	closed         bool
	vbTrackID      uint64
	ibTrackID      uint64
	cbTrackID      uint64
}

// UploadMeshletAsset validates asset and uploads its shared vertex pool,
// 192-index padded cluster table, and 80-byte (5 x vec4<f32>) cluster records
// to dev, scoped to cx.
func UploadMeshletAsset(cx *core.Scope, dev *gpu.Device, asset *MeshletAsset, opts MeshUpload) (*GPUMeshletAsset, error) {
	if err := asset.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}

	hasStorage := dev.Capabilities().Features.StorageBuffers
	vbUsage := gpu.UsageVertex | gpu.UsageCopyDst
	ibUsage := gpu.UsageIndex | gpu.UsageCopyDst
	if hasStorage {
		vbUsage |= gpu.UsageStorage
		ibUsage |= gpu.UsageStorage
	}

	idxBytes := make([]byte, len(asset.PaddedIndices)*4)
	for i, idx := range asset.PaddedIndices {
		binary.LittleEndian.PutUint32(idxBytes[i*4:], idx)
	}

	g := &GPUMeshletAsset{
		asset:          asset,
		vertexCount:    asset.VertexCount,
		clusterCount:   uint32(len(asset.Clusters)),
		maxLevel:       asset.MaxLevel,
		finestTris:     asset.FinestTriangles,
		coarsestTris:   asset.CoarsestTriangles,
		bounds:         asset.Bounds,
		storageEnabled: hasStorage,
	}

	fail := func(err error) (*GPUMeshletAsset, error) {
		_ = g.Close()
		return nil, err
	}

	var err error
	g.vertexBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    bufferLabel(opts.Label, "meshlet_vertices"),
		Size:     uint64(len(asset.VertexBytes)),
		Usage:    vbUsage,
		Retained: opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	dev.WriteBuffer(g.vertexBuf, 0, asset.VertexBytes)
	g.vbTrackID = trackGPUResource(cx, GPUResource{
		Label: bufferLabel(opts.Label, "meshlet_vertices"),
		Kind:  GPUResourceBuffer,
		Bytes: g.vertexBuf.Size(),
		Owner: meshletResourceOwner,
	})

	g.indexBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    bufferLabel(opts.Label, "meshlet_indices"),
		Size:     uint64(len(idxBytes)),
		Usage:    ibUsage,
		Retained: opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	dev.WriteBuffer(g.indexBuf, 0, idxBytes)
	g.ibTrackID = trackGPUResource(cx, GPUResource{
		Label: bufferLabel(opts.Label, "meshlet_indices"),
		Kind:  GPUResourceBuffer,
		Bytes: g.indexBuf.Size(),
		Owner: meshletResourceOwner,
	})

	if hasStorage {
		clusterBytes := packGPUClusters(asset.Clusters)
		g.clusterBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    bufferLabel(opts.Label, "meshlet_clusters"),
			Size:     uint64(len(clusterBytes)),
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: opts.Retained,
		})
		if err != nil {
			return fail(err)
		}
		dev.WriteBuffer(g.clusterBuf, 0, clusterBytes)
		g.cbTrackID = trackGPUResource(cx, GPUResource{
			Label: bufferLabel(opts.Label, "meshlet_clusters"),
			Kind:  GPUResourceBuffer,
			Bytes: g.clusterBuf.Size(),
			Owner: meshletResourceOwner,
		})
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = g.Close()
			})
		})
	}
	return g, nil
}

func packGPUClusters(clusters []MeshletCluster) []byte {
	buf := make([]byte, len(clusters)*MeshletClusterGPUBytes)
	putF := func(off int, v float32) {
		binary.LittleEndian.PutUint32(buf[off:], math.Float32bits(v))
	}
	for i, c := range clusters {
		base := i * MeshletClusterGPUBytes
		// vec4[0]: boundSphere (center.xyz, radius)
		putF(base+0, c.BoundSphere.Center.X)
		putF(base+4, c.BoundSphere.Center.Y)
		putF(base+8, c.BoundSphere.Center.Z)
		putF(base+12, c.BoundSphere.Radius)
		// vec4[1]: normalCone (axis.xyz, cutoff)
		putF(base+16, c.Cone.Axis.X)
		putF(base+20, c.Cone.Axis.Y)
		putF(base+24, c.Cone.Axis.Z)
		putF(base+28, c.Cone.Cutoff)
		// vec4[2]: selfLODSphere (center.xyz, radius)
		putF(base+32, c.SelfLODSphere.Center.X)
		putF(base+36, c.SelfLODSphere.Center.Y)
		putF(base+40, c.SelfLODSphere.Center.Z)
		putF(base+44, c.SelfLODSphere.Radius)
		// vec4[3]: parentLODSphere (center.xyz, radius)
		putF(base+48, c.ParentLODSphere.Center.X)
		putF(base+52, c.ParentLODSphere.Center.Y)
		putF(base+56, c.ParentLODSphere.Center.Z)
		putF(base+60, c.ParentLODSphere.Radius)
		// vec4[4]: (selfError, parentError, f32(materialIndex), f32(level))
		putF(base+64, c.SelfError)
		putF(base+68, c.ParentError)
		putF(base+72, float32(max(c.MaterialIndex, 0)))
		putF(base+76, float32(c.Level))
	}
	return buf
}

// Valid reports whether g holds live GPU buffers.
func (g *GPUMeshletAsset) Valid() bool {
	if g == nil || g.closed || g.vertexBuf == nil || !g.vertexBuf.Valid() || g.indexBuf == nil || !g.indexBuf.Valid() {
		return false
	}
	if g.storageEnabled && (g.clusterBuf == nil || !g.clusterBuf.Valid()) {
		return false
	}
	return true
}

// Asset returns the CPU [MeshletAsset] from which g was uploaded.
func (g *GPUMeshletAsset) Asset() *MeshletAsset {
	if g == nil {
		return nil
	}
	return g.asset
}

// ClusterCount returns the total number of clusters in g across all DAG levels.
func (g *GPUMeshletAsset) ClusterCount() uint32 {
	if g == nil {
		return 0
	}
	return g.clusterCount
}

// VertexCount returns the number of shared vertices in g.
func (g *GPUMeshletAsset) VertexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.vertexCount
}

// MaxLevel returns the maximum hierarchy depth in g.
func (g *GPUMeshletAsset) MaxLevel() uint32 {
	if g == nil {
		return 0
	}
	return g.maxLevel
}

// FinestTriangles returns the full-detail Level-0 triangle count.
func (g *GPUMeshletAsset) FinestTriangles() uint32 {
	if g == nil {
		return 0
	}
	return g.finestTris
}

// CoarsestTriangles returns the root-cut triangle count.
func (g *GPUMeshletAsset) CoarsestTriangles() uint32 {
	if g == nil {
		return 0
	}
	return g.coarsestTris
}

// Bounds returns the object-space bounding box of g.
func (g *GPUMeshletAsset) Bounds() math3d.AABB {
	if g == nil {
		return math3d.AABBEmpty()
	}
	return g.bounds
}

// VertexBuffer returns the 32-byte interleaved vertex buffer.
func (g *GPUMeshletAsset) VertexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.vertexBuf
}

// IndexBuffer returns the uint32 padded cluster index buffer (192 indices/cluster).
func (g *GPUMeshletAsset) IndexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.indexBuf
}

// ClusterBuffer returns the 80-byte/cluster storage buffer (nil when !StorageBuffers).
func (g *GPUMeshletAsset) ClusterBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.clusterBuf
}

// Close releases g's GPU buffers immediately. Safe to call more than once.
func (g *GPUMeshletAsset) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	untrackGPUResource(g.vbTrackID)
	g.vbTrackID = 0
	untrackGPUResource(g.ibTrackID)
	g.ibTrackID = 0
	untrackGPUResource(g.cbTrackID)
	g.cbTrackID = 0

	var err error
	if g.vertexBuf != nil {
		err = errors.Join(err, g.vertexBuf.Close())
		g.vertexBuf = nil
	}
	if g.indexBuf != nil {
		err = errors.Join(err, g.indexBuf.Close())
		g.indexBuf = nil
	}
	if g.clusterBuf != nil {
		err = errors.Join(err, g.clusterBuf.Close())
		g.clusterBuf = nil
	}
	return err
}

// CreateMeshletDrawBindGroupLayout creates the 4-binding read-only storage
// bind-group layout matched by [MeshletVertexPullWGSLForGroup] and
// [MeshletCuller.DrawBindGroup]:
//   - binding 0: meshlet_vertices (StageVertex)
//   - binding 1: meshlet_indices  (StageVertex)
//   - binding 2: meshlet_instances (StageVertex)
//   - binding 3: meshlet_work_queue (StageVertex)
func CreateMeshletDrawBindGroupLayout(cx *core.Scope, dev *gpu.Device, label string, retained bool) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if label == "" {
		label = "render3d.meshlet_draw.layout"
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label,
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
			{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
		},
		Retained: retained,
	})
}

// CreateMeshletPaletteDrawBindGroupLayout creates a 5-binding layout combining
// a [StaticMaterialPalette] uniform buffer at binding 0 (StageVertex | StageFragment)
// with the 4 read-only vertex-pulling storage buffers at bindings 1..4 (StageVertex),
// matching [StaticPaletteWGSLAt](group, 0) + [MeshletVertexPullWGSLAt](group, 1).
func CreateMeshletPaletteDrawBindGroupLayout(cx *core.Scope, dev *gpu.Device, label string, retained bool) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if label == "" {
		label = "render3d.meshlet_palette_draw.layout"
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label,
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
			{Binding: 4, Visibility: gpu.StageVertex, Type: gpu.BindingStorageRead},
		},
		Retained: retained,
	})
}

// MeshletVertexPullWGSLForGroup returns WGSL storage bindings at bindings 0..3
// of @group(group) and vertex-pulling helper functions matching
// [CreateMeshletDrawBindGroupLayout].
func MeshletVertexPullWGSLForGroup(group int) string {
	return MeshletVertexPullWGSLAt(group, 0)
}

// MeshletVertexPullWGSLAt returns WGSL storage bindings at bindings
// startBinding..startBinding+3 of @group(group) and vertex-pulling helper
// functions:
//   - meshlet_pull_vertex(vid: u32, iid: u32) -> MeshletPulledVertex
//   - MeshletPulledVertex carries world_pos, world_normal, local_pos, local_normal,
//     uv, color (decoded RGBA8 instance tint), custom (vec4<f32>), cluster_id,
//     instance_id, level, material_index, and bayer_interval.
func MeshletVertexPullWGSLAt(group, startBinding int) string {
	r := strings.NewReplacer(
		"__GROUP__", strconv.Itoa(group),
		"__B0__", strconv.Itoa(startBinding),
		"__B1__", strconv.Itoa(startBinding+1),
		"__B2__", strconv.Itoa(startBinding+2),
		"__B3__", strconv.Itoa(startBinding+3),
	)
	return r.Replace(meshletVertexPullTemplateWGSL)
}

// MeshletDitherWGSL provides hole-free complementary 4x4 Bayer screen-door LOD
// crossfading helpers for fragment shaders rendering [MeshletPulledVertex]:
//   - meshlet_bayer4x4(frag_xy: vec2<f32>) -> f32
//   - meshlet_dither_passes(frag_xy: vec2<f32>, bayer_interval: u32) -> bool
const MeshletDitherWGSL = `
fn meshlet_bayer4x4(frag_xy: vec2<f32>) -> f32 {
	let x = u32(max(frag_xy.x, 0.0)) & 3u;
	let y = u32(max(frag_xy.y, 0.0)) & 3u;
	let idx = y * 4u + x;
	var m: u32 = 0u;
	switch (idx) {
		case 0u:  { m = 0u; }
		case 1u:  { m = 8u; }
		case 2u:  { m = 2u; }
		case 3u:  { m = 10u; }
		case 4u:  { m = 12u; }
		case 5u:  { m = 4u; }
		case 6u:  { m = 14u; }
		case 7u:  { m = 6u; }
		case 8u:  { m = 3u; }
		case 9u:  { m = 11u; }
		case 10u: { m = 1u; }
		case 11u: { m = 9u; }
		case 12u: { m = 15u; }
		case 13u: { m = 7u; }
		case 14u: { m = 13u; }
		default:  { m = 5u; }
	}
	return (f32(m) + 0.5) * (1.0 / 16.0);
}

fn meshlet_dither_passes(frag_xy: vec2<f32>, bayer_interval: u32) -> bool {
	if (bayer_interval == 0xffff0000u) {
		return true;
	}
	let lo = f32(bayer_interval & 0xffffu) * (1.0 / 65535.0);
	let hi = f32((bayer_interval >> 16u) & 0xffffu) * (1.0 / 65535.0);
	if (hi <= lo) {
		return false;
	}
	let b = meshlet_bayer4x4(frag_xy);
	return b >= lo && b < hi;
}
`

const meshletVertexPullTemplateWGSL = `
struct MeshletPulledVertex {
	world_pos: vec3<f32>,
	world_normal: vec3<f32>,
	local_pos: vec3<f32>,
	local_normal: vec3<f32>,
	uv: vec2<f32>,
	color: vec4<f32>,
	custom: vec4<f32>,
	cluster_id: u32,
	instance_id: u32,
	level: u32,
	material_index: u32,
	bayer_interval: u32,
}

@group(__GROUP__) @binding(__B0__) var<storage, read> meshlet_vertices: array<f32>;
@group(__GROUP__) @binding(__B1__) var<storage, read> meshlet_indices: array<u32>;
@group(__GROUP__) @binding(__B2__) var<storage, read> meshlet_instances: array<u32>;
@group(__GROUP__) @binding(__B3__) var<storage, read> meshlet_work_queue: array<vec4<u32>>;

fn meshlet_unpack_rgba8(packed: u32) -> vec4<f32> {
	let r = f32(packed & 0xffu) * (1.0 / 255.0);
	let g = f32((packed >> 8u) & 0xffu) * (1.0 / 255.0);
	let b = f32((packed >> 16u) & 0xffu) * (1.0 / 255.0);
	let a = f32((packed >> 24u) & 0xffu) * (1.0 / 255.0);
	return vec4<f32>(r, g, b, a);
}

fn meshlet_pull_vertex(vid: u32, iid: u32) -> MeshletPulledVertex {
	let item = meshlet_work_queue[iid];
	let cluster_id = item.x;
	let inst_id = item.y;
	let bayer_interval = item.z;
	let level = item.w & 0xffu;
	let mat_idx = item.w >> 8u;

	let global_v = meshlet_indices[cluster_id * 192u + vid];
	let vb = global_v * 8u;
	let lpos = vec3<f32>(meshlet_vertices[vb + 0u], meshlet_vertices[vb + 1u], meshlet_vertices[vb + 2u]);
	let lnorm = vec3<f32>(meshlet_vertices[vb + 3u], meshlet_vertices[vb + 4u], meshlet_vertices[vb + 5u]);
	let uv = vec2<f32>(meshlet_vertices[vb + 6u], meshlet_vertices[vb + 7u]);

	let ib = inst_id * 21u;
	let c0 = vec4<f32>(bitcast<f32>(meshlet_instances[ib + 0u]), bitcast<f32>(meshlet_instances[ib + 1u]), bitcast<f32>(meshlet_instances[ib + 2u]), bitcast<f32>(meshlet_instances[ib + 3u]));
	let c1 = vec4<f32>(bitcast<f32>(meshlet_instances[ib + 4u]), bitcast<f32>(meshlet_instances[ib + 5u]), bitcast<f32>(meshlet_instances[ib + 6u]), bitcast<f32>(meshlet_instances[ib + 7u]));
	let c2 = vec4<f32>(bitcast<f32>(meshlet_instances[ib + 8u]), bitcast<f32>(meshlet_instances[ib + 9u]), bitcast<f32>(meshlet_instances[ib + 10u]), bitcast<f32>(meshlet_instances[ib + 11u]));
	let c3 = vec4<f32>(bitcast<f32>(meshlet_instances[ib + 12u]), bitcast<f32>(meshlet_instances[ib + 13u]), bitcast<f32>(meshlet_instances[ib + 14u]), bitcast<f32>(meshlet_instances[ib + 15u]));
	let model = mat4x4<f32>(c0, c1, c2, c3);
	let color = meshlet_unpack_rgba8(meshlet_instances[ib + 16u]);
	let custom = vec4<f32>(bitcast<f32>(meshlet_instances[ib + 17u]), bitcast<f32>(meshlet_instances[ib + 18u]), bitcast<f32>(meshlet_instances[ib + 19u]), bitcast<f32>(meshlet_instances[ib + 20u]));

	let wpos = (model * vec4<f32>(lpos, 1.0)).xyz;
	let raw_wn = c0.xyz * lnorm.x + c1.xyz * lnorm.y + c2.xyz * lnorm.z;
	let wn_len = length(raw_wn);
	let wnorm = select(vec3<f32>(0.0, 1.0, 0.0), raw_wn / max(wn_len, 1e-12), wn_len > 1e-12);

	var out: MeshletPulledVertex;
	out.world_pos = wpos;
	out.world_normal = wnorm;
	out.local_pos = lpos;
	out.local_normal = lnorm;
	out.uv = uv;
	out.color = color;
	out.custom = custom;
	out.cluster_id = cluster_id;
	out.instance_id = inst_id;
	out.level = level;
	out.material_index = mat_idx;
	out.bayer_interval = bayer_interval;
	return out;
}
`

const meshletCullComputeWGSL = `
struct MeshletCullParams {
	view_proj: mat4x4<f32>,
	planes: array<vec4<f32>, 6>,
	// xyz: camera_pos, w: px_scale (0.5 * proj_scale_y * viewport_height)
	camera_pos_scale: vec4<f32>,
	// x: lod_threshold_px, y: lod_transition, z: depth_bias, w: pad
	lod_params: vec4<f32>,
	// x: total_candidates (inst_count * cluster_count), y: cluster_count, z: src_inst_base, w: queue_base
	counts0: vec4<u32>,
	// x: queue_budget, y: arg_word_base, z: flags, w: dispatch_width
	counts1: vec4<u32>,
	// x: hiz_width, y: hiz_height, z: hiz_mip_count, w: block_word_base
	hiz_info: vec4<u32>,
}

@group(0) @binding(0) var<uniform> params: MeshletCullParams;
@group(0) @binding(1) var<storage, read> clusters: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read> src_instances: array<u32>;
@group(0) @binding(3) var<storage, read_write> work_queue: array<vec4<u32>>;
@group(0) @binding(4) var<storage, read_write> indirect_args: array<atomic<u32>>;
@group(0) @binding(5) var hiz_tex: texture_2d<f32>;
@group(0) @binding(6) var<storage, read_write> wg_state: array<atomic<u32>>;

fn meshlet_popcount32(v_in: u32) -> u32 {
	var v = v_in - ((v_in >> 1u) & 0x55555555u);
	v = (v & 0x33333333u) + ((v >> 2u) & 0x33333333u);
	return (((v + (v >> 4u)) & 0x0f0f0f0fu) * 0x01010101u) >> 24u;
}

fn sphere_frustum_visible(center: vec3<f32>, radius: f32) -> bool {
	if (!(radius >= 0.0)) {
		return false;
	}
	for (var i = 0u; i < 6u; i = i + 1u) {
		let p = params.planes[i];
		let dist = dot(p.xyz, center) + p.w;
		let tol = 1e-5 * (1.0 + abs(p.w));
		if (dist < -radius - tol) {
			return false;
		}
	}
	return true;
}

fn projected_error_px(center: vec3<f32>, radius: f32, world_err: f32) -> f32 {
	if (world_err <= 0.0) {
		return 0.0;
	}
	if (world_err >= 1.5e38) {
		return 3.0e38;
	}
	let d = max(length(center - params.camera_pos_scale.xyz) - radius, 1e-4);
	return (world_err * params.camera_pos_scale.w) / d;
}

fn hiz_box_visible(bmin: vec3<f32>, bmax: vec3<f32>) -> bool {
	let rev = (params.counts1.z & 1u) != 0u;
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

	let bias = params.lod_params.z;
	if (rev) {
		let occ_far = min(min(d00, d10), min(d01, d11));
		return nearest_z + bias >= occ_far;
	}
	let occ_far = max(max(d00, d10), max(d01, d11));
	return nearest_z - bias <= occ_far;
}

fn eval_meshlet_visible(gid: u32) -> bool {
	let cluster_count = params.counts0.y;
	let inst_local = gid / cluster_count;
	let cluster_idx = gid % cluster_count;
	let global_inst = params.counts0.z + inst_local;

	let ib = global_inst * 21u;
	let c0 = vec4<f32>(bitcast<f32>(src_instances[ib + 0u]), bitcast<f32>(src_instances[ib + 1u]), bitcast<f32>(src_instances[ib + 2u]), bitcast<f32>(src_instances[ib + 3u]));
	let c1 = vec4<f32>(bitcast<f32>(src_instances[ib + 4u]), bitcast<f32>(src_instances[ib + 5u]), bitcast<f32>(src_instances[ib + 6u]), bitcast<f32>(src_instances[ib + 7u]));
	let c2 = vec4<f32>(bitcast<f32>(src_instances[ib + 8u]), bitcast<f32>(src_instances[ib + 9u]), bitcast<f32>(src_instances[ib + 10u]), bitcast<f32>(src_instances[ib + 11u]));
	let c3 = vec4<f32>(bitcast<f32>(src_instances[ib + 12u]), bitcast<f32>(src_instances[ib + 13u]), bitcast<f32>(src_instances[ib + 14u]), bitcast<f32>(src_instances[ib + 15u]));
	let model = mat4x4<f32>(c0, c1, c2, c3);

	let sx = length(c0.xyz);
	let sy = length(c1.xyz);
	let sz = length(c2.xyz);
	let max_scale = max(sx, max(sy, sz));
	if (!(max_scale > 0.0)) {
		return false;
	}

	let cb = cluster_idx * 5u;
	let bound_rec = clusters[cb + 0u];
	let cone_rec = clusters[cb + 1u];
	let self_rec = clusters[cb + 2u];
	let parent_rec = clusters[cb + 3u];
	let err_rec = clusters[cb + 4u];

	let self_center = (model * vec4<f32>(self_rec.xyz, 1.0)).xyz;
	let self_radius = self_rec.w * max_scale;
	let parent_center = (model * vec4<f32>(parent_rec.xyz, 1.0)).xyz;
	let parent_radius = parent_rec.w * max_scale;

	let self_err = select(err_rec.x * max_scale, err_rec.x, err_rec.x >= 1.5e38);
	let parent_err = select(err_rec.y * max_scale, err_rec.y, err_rec.y >= 1.5e38);

	let self_proj = projected_error_px(self_center, self_radius, self_err);
	let parent_proj = projected_error_px(parent_center, parent_radius, parent_err);

	let threshold = params.lod_params.x;
	let trans = params.lod_params.y;

	if (trans <= 0.0) {
		if (!(self_proj <= threshold && parent_proj > threshold)) {
			return false;
		}
	} else {
		let band = max(threshold * trans, 1e-5);
		let lo = clamp((self_proj - threshold) / band, 0.0, 1.0);
		let hi = clamp((parent_proj - threshold) / band, 0.0, 1.0);
		if (!(hi > lo)) {
			return false;
		}
		let lo_u = min(u32(round(lo * 65535.0)), 65535u);
		let hi_u = min(u32(round(hi * 65535.0)), 65535u);
		if (hi_u <= lo_u) {
			return false;
		}
	}

	let world_center = (model * vec4<f32>(bound_rec.xyz, 1.0)).xyz;
	let world_radius = bound_rec.w * max_scale;
	let flags = params.counts1.z;

	if ((flags & 4u) == 0u) {
		if (!sphere_frustum_visible(world_center, world_radius)) {
			return false;
		}
	}

	if ((flags & 8u) != 0u && cone_rec.w < 1.0) {
		let min_scale = min(sx, min(sy, sz));
		let det_pos = dot(cross(c0.xyz, c1.xyz), c2.xyz) > 0.0;
		if (min_scale >= max_scale * 0.999 && det_pos) {
			let raw_axis = c0.xyz * cone_rec.x + c1.xyz * cone_rec.y + c2.xyz * cone_rec.z;
			let al = length(raw_axis);
			if (al > 1e-12) {
				let world_axis = raw_axis / al;
				let to_center = world_center - params.camera_pos_scale.xyz;
				let dist = length(to_center);
				if (dist > world_radius && dot(to_center, world_axis) >= cone_rec.w * dist + world_radius) {
					return false;
				}
			}
		}
	}

	if ((flags & 2u) != 0u) {
		let rvec = vec3<f32>(world_radius, world_radius, world_radius);
		if (!hiz_box_visible(world_center - rvec, world_center + rvec)) {
			return false;
		}
	}
	return true;
}

fn build_meshlet_work_item(gid: u32) -> vec4<u32> {
	let cluster_count = params.counts0.y;
	let inst_local = gid / cluster_count;
	let cluster_idx = gid % cluster_count;
	let global_inst = params.counts0.z + inst_local;
	let cb = cluster_idx * 5u;
	let err_rec = clusters[cb + 4u];
	var bayer_interval: u32 = 0xffff0000u;

	let trans = params.lod_params.y;
	if (trans > 0.0) {
		let ib = global_inst * 21u;
		let c0 = vec4<f32>(bitcast<f32>(src_instances[ib + 0u]), bitcast<f32>(src_instances[ib + 1u]), bitcast<f32>(src_instances[ib + 2u]), bitcast<f32>(src_instances[ib + 3u]));
		let c1 = vec4<f32>(bitcast<f32>(src_instances[ib + 4u]), bitcast<f32>(src_instances[ib + 5u]), bitcast<f32>(src_instances[ib + 6u]), bitcast<f32>(src_instances[ib + 7u]));
		let c2 = vec4<f32>(bitcast<f32>(src_instances[ib + 8u]), bitcast<f32>(src_instances[ib + 9u]), bitcast<f32>(src_instances[ib + 10u]), bitcast<f32>(src_instances[ib + 11u]));
		let c3 = vec4<f32>(bitcast<f32>(src_instances[ib + 12u]), bitcast<f32>(src_instances[ib + 13u]), bitcast<f32>(src_instances[ib + 14u]), bitcast<f32>(src_instances[ib + 15u]));
		let model = mat4x4<f32>(c0, c1, c2, c3);
		let max_scale = max(length(c0.xyz), max(length(c1.xyz), length(c2.xyz)));
		let self_rec = clusters[cb + 2u];
		let parent_rec = clusters[cb + 3u];
		let self_center = (model * vec4<f32>(self_rec.xyz, 1.0)).xyz;
		let parent_center = (model * vec4<f32>(parent_rec.xyz, 1.0)).xyz;
		let self_err = select(err_rec.x * max_scale, err_rec.x, err_rec.x >= 1.5e38);
		let parent_err = select(err_rec.y * max_scale, err_rec.y, err_rec.y >= 1.5e38);
		let self_proj = projected_error_px(self_center, self_rec.w * max_scale, self_err);
		let parent_proj = projected_error_px(parent_center, parent_rec.w * max_scale, parent_err);
		let threshold = params.lod_params.x;
		let band = max(threshold * trans, 1e-5);
		let lo = clamp((self_proj - threshold) / band, 0.0, 1.0);
		let hi = clamp((parent_proj - threshold) / band, 0.0, 1.0);
		let lo_u = min(u32(round(lo * 65535.0)), 65535u);
		let hi_u = min(u32(round(hi * 65535.0)), 65535u);
		bayer_interval = lo_u | (hi_u << 16u);
	}

	let mat_idx = u32(max(err_rec.z, 0.0));
	let level = u32(max(err_rec.w, 0.0));
	return vec4<u32>(cluster_idx, global_inst, bayer_interval, (mat_idx << 8u) | (level & 0xffu));
}

@compute @workgroup_size(64, 1, 1)
fn clear_meshlet_blocks(@builtin(global_invocation_id) gid3: vec3<u32>) {
	let block_id = gid3.y * (params.counts1.w * 64u) + gid3.x;
	let num_blocks = (params.counts0.x + 63u) >> 6u;
	if (block_id >= num_blocks) {
		return;
	}
	let sbase = params.hiz_info.w + block_id * 3u;
	atomicStore(&wg_state[sbase + 0u], 0u);
	atomicStore(&wg_state[sbase + 1u], 0u);
	atomicStore(&wg_state[sbase + 2u], 0u);
}

@compute @workgroup_size(64, 1, 1)
fn mark_meshlets(@builtin(global_invocation_id) gid3: vec3<u32>) {
	let gid = gid3.y * (params.counts1.w * 64u) + gid3.x;
	if (gid >= params.counts0.x || params.counts1.x == 0u) {
		return;
	}
	if (!eval_meshlet_visible(gid)) {
		return;
	}
	let block_id = gid >> 6u;
	let lane = gid & 63u;
	let sbase = params.hiz_info.w + block_id * 3u;
	if (lane < 32u) {
		atomicOr(&wg_state[sbase + 0u], 1u << lane);
	} else {
		atomicOr(&wg_state[sbase + 1u], 1u << (lane - 32u));
	}
}

@compute @workgroup_size(1, 1, 1)
fn scan_meshlet_blocks() {
	let num_blocks = (params.counts0.x + 63u) >> 6u;
	let budget = params.counts1.x;
	let sbase0 = params.hiz_info.w;
	var running: u32 = 0u;
	if (budget > 0u) {
		for (var b = 0u; b < num_blocks; b = b + 1u) {
			let sb = sbase0 + b * 3u;
			atomicStore(&wg_state[sb + 2u], min(running, budget));
			if (running < budget) {
				let m0 = atomicLoad(&wg_state[sb + 0u]);
				let m1 = atomicLoad(&wg_state[sb + 1u]);
				running = running + meshlet_popcount32(m0) + meshlet_popcount32(m1);
			}
		}
	}
	let vis_total = min(running, budget);
	let arg_base = params.counts1.y;
	atomicStore(&indirect_args[arg_base + 0u], 192u);
	atomicStore(&indirect_args[arg_base + 1u], vis_total);
	atomicStore(&indirect_args[arg_base + 2u], 0u);
	atomicStore(&indirect_args[arg_base + 3u], params.counts0.w);
}

@compute @workgroup_size(64, 1, 1)
fn scatter_meshlets(@builtin(global_invocation_id) gid3: vec3<u32>) {
	let gid = gid3.y * (params.counts1.w * 64u) + gid3.x;
	if (gid >= params.counts0.x) {
		return;
	}
	let block_id = gid >> 6u;
	let lane = gid & 63u;
	let sbase = params.hiz_info.w + block_id * 3u;
	let m0 = atomicLoad(&wg_state[sbase + 0u]);
	let m1 = atomicLoad(&wg_state[sbase + 1u]);
	var bit_set = false;
	if (lane < 32u) {
		bit_set = (m0 & (1u << lane)) != 0u;
	} else {
		bit_set = (m1 & (1u << (lane - 32u))) != 0u;
	}
	if (!bit_set) {
		return;
	}
	let block_offset = atomicLoad(&wg_state[sbase + 2u]);
	var local_rank: u32 = 0u;
	if (lane < 32u) {
		if (lane > 0u) {
			local_rank = meshlet_popcount32(m0 & ((1u << lane) - 1u));
		}
	} else {
		let hi_lane = lane - 32u;
		local_rank = meshlet_popcount32(m0);
		if (hi_lane > 0u) {
			local_rank = local_rank + meshlet_popcount32(m1 & ((1u << hi_lane) - 1u));
		}
	}
	let slot = block_offset + local_rank;
	if (slot >= params.counts1.x) {
		return;
	}
	work_queue[params.counts0.w + slot] = build_meshlet_work_item(gid);
}
`

// MeshletCullerOptions configures [NewMeshletCuller].
type MeshletCullerOptions struct {
	// Label prefixes debug labels on GPU buffers, pipelines, and resources.
	Label string
	// InitialInstanceCapacity pre-allocates per-frame instance arena capacity
	// (defaults to 64 when <= 0).
	InitialInstanceCapacity int
	// InitialClusterCapacity pre-allocates per-frame visible-cluster work-queue
	// capacity (defaults to 1024 when <= 0).
	InitialClusterCapacity int
	// InitialBatchCapacity pre-allocates per-frame uniform/indirect slot
	// capacity (defaults to 16 when <= 0).
	InitialBatchCapacity int
	// ForceCPUFallback forces CPU DAG selection and culling even on
	// compute-capable devices (still writing into GPU vertex-pulling arenas
	// when StorageBuffers are supported, enabling pixel-parity verification).
	ForceCPUFallback bool
	// Retained opts GPU resources into restoration across device loss.
	Retained bool
}

// MeshletCullOptions configures one [MeshletCuller.CullSingle],
// [MeshletCuller.CullMulti], or [MeshletCuller.CullPackedInstances] dispatch.
type MeshletCullOptions struct {
	// ViewProj is the camera's view-projection matrix ([0, 1] clip depth).
	ViewProj math3d.Mat4
	// CameraPos is the world-space camera position used for projected screen
	// error and perspective normal-cone culling.
	CameraPos math3d.Vec3
	// ViewportHeight is the render target height in pixels (defaults to 1080 when <= 0).
	ViewportHeight float32
	// ProjScaleY is cot(fovY/2); when <= 0 it is derived from ViewProj.Row(1).XYZ().Len().
	ProjScaleY float32
	// LODThresholdPx is the maximum allowed screen-space geometric error in
	// pixels (defaults to 1.0 when <= 0).
	LODThresholdPx float32
	// LODTransition optionally enables hole-free complementary 4x4 Bayer
	// crossfading across a fractional error band in [0, 1] (0 = hard cut).
	LODTransition float32
	// ReversedZ selects reversed [1, 0] depth for Hi-Z occlusion testing.
	ReversedZ bool
	// HiZ optionally enables GPU Hi-Z occlusion culling against a built [HiZPyramid].
	HiZ *HiZPyramid
	// DepthBias adds a conservative margin during Hi-Z comparison (0 defaults
	// to [DefaultGPUCullDepthBias]).
	DepthBias float32
	// BackfaceCull enables cluster normal-cone backface culling on
	// uniform-scale positive-determinant instances.
	BackfaceCull bool
	// DisableFrustumCull disables 6-plane frustum culling when true.
	DisableFrustumCull bool
	// MaxVisibleClusters optionally caps the work-queue budget allocated for
	// this batch (0 allocates full instanceCount * asset.ClusterCount()).
	MaxVisibleClusters uint32
}

// MeshletFallbackDraw describes one cluster draw range for WebGL 2 / GLES 3.0
// devices without vertex-stage storage buffers.
type MeshletFallbackDraw struct {
	ClusterIndex  uint32
	InstanceIndex uint32
	FirstIndex    uint32
	IndexCount    uint32
	Level         uint32
	BayerInterval uint32
}

// MeshletCullResult holds the GPU indirect arguments and draw bindings produced
// by one [MeshletCuller] dispatch.
type MeshletCullResult struct {
	Asset          *GPUMeshletAsset
	IndirectBuffer *gpu.Buffer
	IndirectOffset uint64
	SrcInstBuffer  *gpu.Buffer
	QueueBuffer    *gpu.Buffer
	QueueOffset    uint32
	QueueBudget    uint32
	// CPUVisibleClusters is populated when HasCPUCount is true (CPU fallback).
	CPUVisibleClusters uint32
	HasCPUCount        bool
	// FallbackDraws is populated when !SupportsVertexPulling() (no StorageBuffers).
	FallbackDraws []MeshletFallbackDraw
	vertexPulling bool
}

// Valid reports whether r is ready for draw submission.
func (r MeshletCullResult) Valid() bool {
	if r.Asset == nil || !r.Asset.Valid() {
		return false
	}
	if r.vertexPulling {
		return r.IndirectBuffer != nil && r.IndirectBuffer.Valid()
	}
	return true
}

// SupportsVertexPulling reports whether r can be submitted as a single
// vertex-pulling [RenderPass.DrawIndirect] call via [MeshletCullResult.Draw].
func (r MeshletCullResult) SupportsVertexPulling() bool {
	return r.vertexPulling
}

// Draw issues a single non-indexed DrawIndirect(192, visibleClusters, 0, queueOffset)
// command on pass. Bind the render pipeline and [MeshletCuller.DrawBindGroup]
// before calling Draw.
func (r MeshletCullResult) Draw(pass *gpu.RenderPass) error {
	if !r.Valid() || !r.vertexPulling {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid vertex-pulling MeshletCullResult"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil RenderPass"}
	}
	return pass.DrawIndirect(r.IndirectBuffer, r.IndirectOffset)
}

type meshletComputeBGKey struct {
	uniformBuf  *gpu.Buffer
	clusterBuf  *gpu.Buffer
	srcInstBuf  *gpu.Buffer
	queueBuf    *gpu.Buffer
	indirectBuf *gpu.Buffer
	blockBuf    *gpu.Buffer
	hizTex      *gpu.Texture
}

type meshletPendingDispatch struct {
	bg                *gpu.BindGroup
	uniformByteOffset uint32
	clearGX, clearGY  uint32
	cullGX, cullGY    uint32
}

type meshletComputeBGEntry struct {
	key   meshletComputeBGKey
	scope *core.Scope
	bg    *gpu.BindGroup
}

type meshletDrawBGKey struct {
	layout     *gpu.BindGroupLayout
	paletteBuf *gpu.Buffer
	vertexBuf  *gpu.Buffer
	indexBuf   *gpu.Buffer
	srcInstBuf *gpu.Buffer
	queueBuf   *gpu.Buffer
}

type meshletDrawBGEntry struct {
	key   meshletDrawBGKey
	scope *core.Scope
	bg    *gpu.BindGroup
}

// MeshletCuller performs GPU-driven DAG LOD cluster selection, frustum culling,
// normal-cone backface culling, and optional [HiZPyramid] occlusion culling,
// compacting all surviving (cluster, instance) pairs across an entire batch
// into a single [RenderPass.DrawIndirect] vertex-pulling command.
type MeshletCuller struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	retained    bool
	hasStorage  bool
	useCompute  bool
	align       uint64
	maxWGDim    uint32
	closed      bool
	usedInFrame bool

	computeLayout *gpu.BindGroupLayout
	clearPipe     *gpu.ComputePipeline
	markPipe      *gpu.ComputePipeline
	scanPipe      *gpu.ComputePipeline
	scatterPipe   *gpu.ComputePipeline
	dummyHiZTex   *gpu.Texture
	dummyHiZID    uint64

	uniformScope   *core.Scope
	uniformBuf     *gpu.Buffer
	uniformTrackID uint64
	uniformCap     uint32
	uniformUsed    uint32

	indirectScope   *core.Scope
	indirectBuf     *gpu.Buffer
	indirectTrackID uint64
	indirectCap     uint32
	indirectUsed    uint32

	srcInstScope   *core.Scope
	srcInstBuf     *gpu.Buffer
	srcInstTrackID uint64
	srcInstCap     uint32
	srcInstUsed    uint32

	queueScope   *core.Scope
	queueBuf     *gpu.Buffer
	queueTrackID uint64
	queueCap     uint32
	queueUsed    uint32

	blockScope   *core.Scope
	blockBuf     *gpu.Buffer
	blockTrackID uint64
	blockCap     uint32
	blockUsed    uint32

	batching          bool
	pendingDispatches []meshletPendingDispatch

	computeBGCache []meshletComputeBGEntry
	drawBGCache    []meshletDrawBGEntry
	retiredBufs    []gpuCullRetiredBuf
	retiredCompBGs []meshletComputeBGEntry
	retiredDrawBGs []meshletDrawBGEntry

	uniformScratch []byte
	instScratch    []byte
	queueScratch   []byte
}

// NewMeshletCuller creates a [MeshletCuller] on dev scoped to cx.
func NewMeshletCuller(cx *core.Scope, dev *gpu.Device, opts MeshletCullerOptions) (*MeshletCuller, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.meshlet_culler"
	}
	instCap := opts.InitialInstanceCapacity
	if instCap <= 0 {
		instCap = meshletDefaultInstCap
	}
	queueCap := opts.InitialClusterCapacity
	if queueCap <= 0 {
		queueCap = meshletDefaultQueueCap
	}
	batchCap := opts.InitialBatchCapacity
	if batchCap <= 0 {
		batchCap = meshletDefaultBatchCap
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

	hasStorage := dev.Capabilities().Features.StorageBuffers
	useCompute := !opts.ForceCPUFallback && dev.SupportsCompute() && hasStorage

	c := &MeshletCuller{
		cx:             cx,
		baseScope:      ownedChildScope(cx),
		dev:            dev,
		label:          label,
		retained:       opts.Retained,
		hasStorage:     hasStorage,
		useCompute:     useCompute,
		align:          align,
		maxWGDim:       maxWG,
		uniformScratch: make([]byte, meshletCullUniformBytes),
	}

	fail := func(err error) (*MeshletCuller, error) {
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
		blockInit := max(uint32((queueCap+meshletCullWorkgroupSize-1)/meshletCullWorkgroupSize), meshletDefaultBlockCap)
		if err := c.ensureBlockCapacity(blockInit); err != nil {
			return fail(err)
		}
	}
	if hasStorage {
		if err := c.ensureIndirectCapacity(uint32(batchCap)); err != nil {
			return fail(err)
		}
		if err := c.ensureInstanceCapacity(uint32(instCap)); err != nil {
			return fail(err)
		}
		if err := c.ensureQueueCapacity(uint32(queueCap)); err != nil {
			return fail(err)
		}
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

func (c *MeshletCuller) initCompute() error {
	dev, sc := c.dev, c.baseScope
	var err error
	runInScope(sc, func() {
		c.computeLayout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
			Label: c.label + ".compute_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
				{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
				{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
				{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			},
			Retained: c.retained,
		})
		if err != nil {
			return
		}

		var mod *gpu.ShaderModule
		mod, err = gpu.CompileWGSL(meshletCullComputeWGSL)
		if err != nil {
			err = fmt.Errorf("%w: compile meshlet culler shader: %w", ErrInvalidMeshlet, err)
			return
		}
		c.clearPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
			Label:    c.label + ".clear",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "clear_meshlet_blocks"},
			Layouts:  []*gpu.BindGroupLayout{c.computeLayout},
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		c.markPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
			Label:    c.label + ".mark",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "mark_meshlets"},
			Layouts:  []*gpu.BindGroupLayout{c.computeLayout},
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		c.scanPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
			Label:    c.label + ".scan",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "scan_meshlet_blocks"},
			Layouts:  []*gpu.BindGroupLayout{c.computeLayout},
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		c.scatterPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
			Label:    c.label + ".scatter",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "scatter_meshlets"},
			Layouts:  []*gpu.BindGroupLayout{c.computeLayout},
			Retained: c.retained,
		})
		if err != nil {
			return
		}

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
			Owner:  meshletResourceOwner,
		})
	})
	return err
}

// Valid reports whether c is open and backed by a live GPU device.
func (c *MeshletCuller) Valid() bool {
	if c == nil || c.closed || c.dev == nil || c.dev.IsLost() {
		return false
	}
	if c.cx != nil && c.cx.Disposed() {
		return false
	}
	if c.hasStorage {
		if c.useCompute && (c.blockBuf == nil || !c.blockBuf.Valid()) {
			return false
		}
		return c.indirectBuf != nil && c.indirectBuf.Valid() &&
			c.srcInstBuf != nil && c.srcInstBuf.Valid() &&
			c.queueBuf != nil && c.queueBuf.Valid()
	}
	return true
}

// UsesCompute reports whether c runs DAG selection and culling in a GPU compute pass.
func (c *MeshletCuller) UsesCompute() bool {
	return c.Valid() && c.useCompute
}

// BeginFrame resets per-frame arena write cursors and releases buffers/bind
// groups retired by mid-frame growth in the previous frame.
func (c *MeshletCuller) BeginFrame() {
	if c == nil || c.closed {
		return
	}
	_ = c.releaseRetired()
	c.uniformUsed = 0
	c.indirectUsed = 0
	c.srcInstUsed = 0
	c.queueUsed = 0
	c.blockUsed = 0
	c.usedInFrame = false
	c.batching = false
	c.pendingDispatches = c.pendingDispatches[:0]

	keptComp := c.computeBGCache[:0]
	for _, e := range c.computeBGCache {
		if e.bg != nil && e.bg.Valid() &&
			e.key.clusterBuf.Valid() && e.key.hizTex.Valid() {
			keptComp = append(keptComp, e)
		} else {
			if e.bg != nil {
				_ = e.bg.Close()
			}
			disposeScope(e.scope)
		}
	}
	clear(c.computeBGCache[len(keptComp):])
	c.computeBGCache = keptComp

	keptDraw := c.drawBGCache[:0]
	for _, e := range c.drawBGCache {
		palOK := e.key.paletteBuf == nil || e.key.paletteBuf.Valid()
		if e.bg != nil && e.bg.Valid() && palOK &&
			e.key.layout.Valid() && e.key.vertexBuf.Valid() && e.key.indexBuf.Valid() {
			keptDraw = append(keptDraw, e)
		} else {
			if e.bg != nil {
				_ = e.bg.Close()
			}
			disposeScope(e.scope)
		}
	}
	clear(c.drawBGCache[len(keptDraw):])
	c.drawBGCache = keptDraw
}

func (c *MeshletCuller) releaseRetired() error {
	var err error
	for i := range c.retiredCompBGs {
		if c.retiredCompBGs[i].bg != nil {
			err = errors.Join(err, c.retiredCompBGs[i].bg.Close())
		}
		disposeScope(c.retiredCompBGs[i].scope)
		c.retiredCompBGs[i] = meshletComputeBGEntry{}
	}
	c.retiredCompBGs = c.retiredCompBGs[:0]

	for i := range c.retiredDrawBGs {
		if c.retiredDrawBGs[i].bg != nil {
			err = errors.Join(err, c.retiredDrawBGs[i].bg.Close())
		}
		disposeScope(c.retiredDrawBGs[i].scope)
		c.retiredDrawBGs[i] = meshletDrawBGEntry{}
	}
	c.retiredDrawBGs = c.retiredDrawBGs[:0]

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

func (c *MeshletCuller) retireBuffer(sc *core.Scope, buf *gpu.Buffer, tid uint64) {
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

func (c *MeshletCuller) retireAllCachedBGs() {
	if len(c.computeBGCache) > 0 {
		if c.usedInFrame {
			c.retiredCompBGs = append(c.retiredCompBGs, c.computeBGCache...)
		} else {
			for _, e := range c.computeBGCache {
				if e.bg != nil {
					_ = e.bg.Close()
				}
				disposeScope(e.scope)
			}
		}
		clear(c.computeBGCache)
		c.computeBGCache = c.computeBGCache[:0]
	}
	if len(c.drawBGCache) > 0 {
		if c.usedInFrame {
			c.retiredDrawBGs = append(c.retiredDrawBGs, c.drawBGCache...)
		} else {
			for _, e := range c.drawBGCache {
				if e.bg != nil {
					_ = e.bg.Close()
				}
				disposeScope(e.scope)
			}
		}
		clear(c.drawBGCache)
		c.drawBGCache = c.drawBGCache[:0]
	}
}

func (c *MeshletCuller) ensureUniformCapacity(need uint32) error {
	if c.uniformBuf != nil && c.uniformBuf.Valid() && need <= c.uniformCap {
		return nil
	}
	nextCap := growCapU32(c.uniformCap, need)
	size := uint64(nextCap) * c.align
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: uniform buffer size %d exceeds MaxBufferSize %d", ErrInvalidMeshlet, size, maxBuf)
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
			Owner: meshletResourceOwner,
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

func (c *MeshletCuller) ensureIndirectCapacity(need uint32) error {
	if c.indirectBuf != nil && c.indirectBuf.Valid() && need <= c.indirectCap {
		return nil
	}
	nextCap := growCapU32(c.indirectCap, need)
	size := uint64(nextCap) * meshletIndirectStride
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: indirect buffer size %d exceeds MaxBufferSize %d", ErrInvalidMeshlet, size, maxBuf)
	}
	usage := gpu.UsageIndirect | gpu.UsageCopyDst | gpu.UsageCopySrc
	if c.useCompute {
		usage |= gpu.UsageStorage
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
			Owner: meshletResourceOwner,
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

func (c *MeshletCuller) ensureInstanceCapacity(need uint32) error {
	if need == 0 {
		need = 1
	}
	if c.srcInstBuf != nil && c.srcInstBuf.Valid() && need <= c.srcInstCap {
		return nil
	}
	nextCap := growCapU32(c.srcInstCap, need)
	size := uint64(nextCap) * InstanceStride
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: instance buffer size %d exceeds MaxBufferSize %d", ErrInvalidMeshlet, size, maxBuf)
	}
	if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
		return fmt.Errorf("%w: instance buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidMeshlet, size, maxSB)
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".instances",
			Size:     size,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".instances",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: meshletResourceOwner,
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
	return nil
}

func (c *MeshletCuller) ensureQueueCapacity(need uint32) error {
	if need == 0 {
		need = 1
	}
	if c.queueBuf != nil && c.queueBuf.Valid() && need <= c.queueCap {
		return nil
	}
	nextCap := growCapU32(c.queueCap, need)
	size := uint64(nextCap) * meshletWorkItemBytes
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: work-queue buffer size %d exceeds MaxBufferSize %d", ErrInvalidMeshlet, size, maxBuf)
	}
	if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
		return fmt.Errorf("%w: work-queue buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidMeshlet, size, maxSB)
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".work_queue",
			Size:     size,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst | gpu.UsageCopySrc,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".work_queue",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: meshletResourceOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	c.retireAllCachedBGs()
	c.retireBuffer(c.queueScope, c.queueBuf, c.queueTrackID)
	c.queueScope = sc
	c.queueBuf = buf
	c.queueTrackID = tid
	c.queueCap = nextCap
	c.queueUsed = 0
	return nil
}

func (c *MeshletCuller) ensureBlockCapacity(need uint32) error {
	if need == 0 {
		need = 1
	}
	if c.blockBuf != nil && c.blockBuf.Valid() && need <= c.blockCap {
		return nil
	}
	nextCap := growCapU32(c.blockCap, need)
	size := uint64(nextCap) * meshletBlockStateBytes
	if maxBuf := c.dev.Limits().MaxBufferSize; maxBuf > 0 && size > maxBuf {
		return fmt.Errorf("%w: block-state buffer size %d exceeds MaxBufferSize %d", ErrInvalidMeshlet, size, maxBuf)
	}
	if maxSB := c.dev.Limits().MaxStorageBufferBindingSize; maxSB > 0 && size > maxSB {
		return fmt.Errorf("%w: block-state buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidMeshlet, size, maxSB)
	}
	sc := ownedChildScope(c.cx)
	var (
		buf *gpu.Buffer
		tid uint64
		err error
	)
	runInScope(sc, func() {
		buf, err = c.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    c.label + ".block_state",
			Size:     size,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: c.retained,
		})
		if err != nil {
			return
		}
		tid = trackGPUResource(sc, GPUResource{
			Label: c.label + ".block_state",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: meshletResourceOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	c.retireAllCachedBGs()
	c.retireBuffer(c.blockScope, c.blockBuf, c.blockTrackID)
	c.blockScope = sc
	c.blockBuf = buf
	c.blockTrackID = tid
	c.blockCap = nextCap
	c.blockUsed = 0
	return nil
}

func (c *MeshletCuller) getComputeBindGroup(clusterBuf *gpu.Buffer, hizTex *gpu.Texture) (*gpu.BindGroup, error) {
	if hizTex == nil {
		hizTex = c.dummyHiZTex
	}
	key := meshletComputeBGKey{
		uniformBuf:  c.uniformBuf,
		clusterBuf:  clusterBuf,
		srcInstBuf:  c.srcInstBuf,
		queueBuf:    c.queueBuf,
		indirectBuf: c.indirectBuf,
		blockBuf:    c.blockBuf,
		hizTex:      hizTex,
	}
	for _, e := range c.computeBGCache {
		if e.key == key && e.bg != nil && e.bg.Valid() {
			return e.bg, nil
		}
	}
	sc := ownedChildScope(c.cx)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = c.dev.CreateBindGroup(sc, c.computeLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: c.uniformBuf, Size: meshletCullUniformBytes},
			{Binding: 1, Buffer: clusterBuf},
			{Binding: 2, Buffer: c.srcInstBuf},
			{Binding: 3, Buffer: c.queueBuf},
			{Binding: 4, Buffer: c.indirectBuf},
			{Binding: 5, Texture: hizTex},
			{Binding: 6, Buffer: c.blockBuf},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	c.computeBGCache = append(c.computeBGCache, meshletComputeBGEntry{key: key, scope: sc, bg: bg})
	return bg, nil
}

func (c *MeshletCuller) drawBindGroupForBuffers(
	asset *GPUMeshletAsset,
	drawLayout *gpu.BindGroupLayout,
	palette *StaticMaterialPalette,
	srcInstBuf, queueBuf *gpu.Buffer,
) (*gpu.BindGroup, error) {
	if !c.Valid() {
		return nil, fmt.Errorf("%w: MeshletCuller is closed or invalid", ErrInvalidMeshlet)
	}
	if !c.hasStorage {
		return nil, fmt.Errorf("%w: device does not support storage buffers for vertex pulling", ErrInvalidMeshlet)
	}
	if asset == nil || !asset.Valid() {
		return nil, fmt.Errorf("%w: invalid GPUMeshletAsset", ErrInvalidMeshlet)
	}
	if drawLayout == nil || !drawLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid draw BindGroupLayout", ErrInvalidMeshlet)
	}
	if srcInstBuf == nil || !srcInstBuf.Valid() || queueBuf == nil || !queueBuf.Valid() {
		return nil, fmt.Errorf("%w: invalid instance or work-queue buffer", ErrInvalidMeshlet)
	}
	var palBuf *gpu.Buffer
	if palette != nil {
		if !palette.Valid() {
			return nil, fmt.Errorf("%w: invalid StaticMaterialPalette", ErrInvalidMeshlet)
		}
		palBuf = palette.Buffer()
	}
	key := meshletDrawBGKey{
		layout:     drawLayout,
		paletteBuf: palBuf,
		vertexBuf:  asset.vertexBuf,
		indexBuf:   asset.indexBuf,
		srcInstBuf: srcInstBuf,
		queueBuf:   queueBuf,
	}
	for _, e := range c.drawBGCache {
		if e.key == key && e.bg != nil && e.bg.Valid() {
			return e.bg, nil
		}
	}
	sc := ownedChildScope(c.cx)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		if palBuf != nil {
			bg, err = c.dev.CreateBindGroup(sc, drawLayout, []gpu.BindGroupEntry{
				{Binding: 0, Buffer: palBuf},
				{Binding: 1, Buffer: asset.vertexBuf},
				{Binding: 2, Buffer: asset.indexBuf},
				{Binding: 3, Buffer: srcInstBuf},
				{Binding: 4, Buffer: queueBuf},
			})
		} else {
			bg, err = c.dev.CreateBindGroup(sc, drawLayout, []gpu.BindGroupEntry{
				{Binding: 0, Buffer: asset.vertexBuf},
				{Binding: 1, Buffer: asset.indexBuf},
				{Binding: 2, Buffer: srcInstBuf},
				{Binding: 3, Buffer: queueBuf},
			})
		}
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	c.drawBGCache = append(c.drawBGCache, meshletDrawBGEntry{key: key, scope: sc, bg: bg})
	return bg, nil
}

// DrawBindGroup returns a cached vertex-pulling [*gpu.BindGroup] for asset and
// drawLayout (created via [CreateMeshletDrawBindGroupLayout]).
func (c *MeshletCuller) DrawBindGroup(asset *GPUMeshletAsset, drawLayout *gpu.BindGroupLayout) (*gpu.BindGroup, error) {
	return c.drawBindGroupForBuffers(asset, drawLayout, nil, c.srcInstBuf, c.queueBuf)
}

// DrawBindGroupWithPalette returns a cached 5-binding [*gpu.BindGroup] pairing
// palette.Buffer() at binding 0 with asset's vertex/index storage buffers and
// c's instance/work-queue arenas at bindings 1..4.
func (c *MeshletCuller) DrawBindGroupWithPalette(
	asset *GPUMeshletAsset,
	drawLayout *gpu.BindGroupLayout,
	palette *StaticMaterialPalette,
) (*gpu.BindGroup, error) {
	if palette == nil {
		return nil, fmt.Errorf("%w: nil StaticMaterialPalette", ErrInvalidMeshlet)
	}
	return c.drawBindGroupForBuffers(asset, drawLayout, palette, c.srcInstBuf, c.queueBuf)
}

// DrawBindGroup returns the vertex-pulling [*gpu.BindGroup] bound to the exact
// instance and work-queue buffers captured when r was produced, remaining safe
// even if later culls in the same frame grow c's arenas.
func (r MeshletCullResult) DrawBindGroup(c *MeshletCuller, drawLayout *gpu.BindGroupLayout) (*gpu.BindGroup, error) {
	return c.drawBindGroupForBuffers(r.Asset, drawLayout, nil, r.SrcInstBuffer, r.QueueBuffer)
}

// DrawBindGroupWithPalette returns the 5-binding palette + vertex-pulling
// [*gpu.BindGroup] bound to the exact instance and work-queue buffers captured
// when r was produced, remaining safe even if later culls grow c's arenas.
func (r MeshletCullResult) DrawBindGroupWithPalette(
	c *MeshletCuller,
	drawLayout *gpu.BindGroupLayout,
	palette *StaticMaterialPalette,
) (*gpu.BindGroup, error) {
	if palette == nil {
		return nil, fmt.Errorf("%w: nil StaticMaterialPalette", ErrInvalidMeshlet)
	}
	return c.drawBindGroupForBuffers(r.Asset, drawLayout, palette, r.SrcInstBuffer, r.QueueBuffer)
}

// CullSingle culls and selects LOD clusters for a single world-transformed
// high-poly [GPUMeshletAsset] with white tint and zero custom data.
func (c *MeshletCuller) CullSingle(
	target ComputePassTarget,
	asset *GPUMeshletAsset,
	model math3d.Mat4,
	opts MeshletCullOptions,
) (MeshletCullResult, error) {
	return c.CullMulti(target, asset, []math3d.Mat4{model}, nil, nil, opts)
}

// CullMulti culls and selects LOD clusters across len(transforms) instances of
// asset in a single GPU compute dispatch, producing a single DrawIndirect result.
// When colors or customData are non-empty, their lengths must match len(transforms).
func (c *MeshletCuller) CullMulti(
	target ComputePassTarget,
	asset *GPUMeshletAsset,
	transforms []math3d.Mat4,
	colors []core.Color,
	customData []math3d.Vec4,
	opts MeshletCullOptions,
) (MeshletCullResult, error) {
	if len(colors) != 0 && len(colors) != len(transforms) {
		return MeshletCullResult{}, fmt.Errorf("%w: %d colors for %d transforms", ErrInvalidMeshlet, len(colors), len(transforms))
	}
	if len(customData) != 0 && len(customData) != len(transforms) {
		return MeshletCullResult{}, fmt.Errorf("%w: %d customData entries for %d transforms", ErrInvalidMeshlet, len(customData), len(transforms))
	}
	c.instScratch = AppendInstanceData(c.instScratch[:0], transforms, colors, customData)
	return c.CullPackedInstances(target, asset, c.instScratch, len(transforms), opts)
}

// BeginBatch defers GPU compute dispatches recorded by subsequent [MeshletCuller.CullSingle],
// [MeshletCuller.CullMulti], and [MeshletCuller.CullPackedInstances] calls so
// [MeshletCuller.FlushBatch] coalesces all batches into 4 compute passes total
// (clear, mark, scan, scatter) rather than 4 passes per batch.
func (c *MeshletCuller) BeginBatch() {
	if c == nil || c.closed {
		return
	}
	c.batching = true
}

// FlushBatch executes all pending GPU compute dispatches queued since [MeshletCuller.BeginBatch]
// in 4 coalesced compute passes on target. It is a no-op when no GPU dispatches are pending.
func (c *MeshletCuller) FlushBatch(target ComputePassTarget) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: MeshletCuller is closed or invalid", ErrInvalidMeshlet)
	}
	c.batching = false
	if len(c.pendingDispatches) == 0 {
		return nil
	}
	jobs := c.pendingDispatches
	c.pendingDispatches = nil
	err := c.executeDispatches(target, jobs)
	c.pendingDispatches = jobs[:0]
	return err
}

func (c *MeshletCuller) executeDispatches(target ComputePassTarget, jobs []meshletPendingDispatch) error {
	if len(jobs) == 0 {
		return nil
	}
	if isNilComputeTarget(target) {
		return fmt.Errorf("%w: nil ComputePassTarget", ErrInvalidMeshlet)
	}
	hasCandidates := false
	for i := range jobs {
		if jobs[i].cullGX > 0 {
			hasCandidates = true
			break
		}
	}
	if hasCandidates {
		cpClear := target.BeginComputePass()
		if cpClear == nil {
			return fmt.Errorf("%w: failed to begin meshlet clear compute pass", ErrInvalidMeshlet)
		}
		cpClear.SetPipeline(c.clearPipe)
		for i := range jobs {
			if jobs[i].clearGX > 0 {
				cpClear.SetBindGroup(0, jobs[i].bg, jobs[i].uniformByteOffset)
				cpClear.Dispatch(jobs[i].clearGX, jobs[i].clearGY, 1)
			}
		}
		cpClear.End()

		cpMark := target.BeginComputePass()
		if cpMark == nil {
			return fmt.Errorf("%w: failed to begin meshlet mark compute pass", ErrInvalidMeshlet)
		}
		cpMark.SetPipeline(c.markPipe)
		for i := range jobs {
			if jobs[i].cullGX > 0 {
				cpMark.SetBindGroup(0, jobs[i].bg, jobs[i].uniformByteOffset)
				cpMark.Dispatch(jobs[i].cullGX, jobs[i].cullGY, 1)
			}
		}
		cpMark.End()
	}

	cpScan := target.BeginComputePass()
	if cpScan == nil {
		return fmt.Errorf("%w: failed to begin meshlet scan compute pass", ErrInvalidMeshlet)
	}
	cpScan.SetPipeline(c.scanPipe)
	for i := range jobs {
		cpScan.SetBindGroup(0, jobs[i].bg, jobs[i].uniformByteOffset)
		cpScan.Dispatch(1, 1, 1)
	}
	cpScan.End()

	if hasCandidates {
		cpScatter := target.BeginComputePass()
		if cpScatter == nil {
			return fmt.Errorf("%w: failed to begin meshlet scatter compute pass", ErrInvalidMeshlet)
		}
		cpScatter.SetPipeline(c.scatterPipe)
		for i := range jobs {
			if jobs[i].cullGX > 0 {
				cpScatter.SetBindGroup(0, jobs[i].bg, jobs[i].uniformByteOffset)
				cpScatter.Dispatch(jobs[i].cullGX, jobs[i].cullGY, 1)
			}
		}
		cpScatter.End()
	}
	return nil
}

// CullPackedInstances culls and selects LOD clusters across instanceCount
// packed 84-byte [InstanceStride] records of asset.
func (c *MeshletCuller) CullPackedInstances(
	target ComputePassTarget,
	asset *GPUMeshletAsset,
	packedInstances []byte,
	instanceCount int,
	opts MeshletCullOptions,
) (MeshletCullResult, error) {
	if !c.Valid() {
		return MeshletCullResult{}, fmt.Errorf("%w: MeshletCuller is closed or invalid", ErrInvalidMeshlet)
	}
	if asset == nil || !asset.Valid() {
		return MeshletCullResult{}, fmt.Errorf("%w: invalid GPUMeshletAsset", ErrInvalidMeshlet)
	}
	if instanceCount < 0 || len(packedInstances) < instanceCount*InstanceStride {
		return MeshletCullResult{}, fmt.Errorf("%w: packedInstances length %d too short for %d instances",
			ErrInvalidMeshlet, len(packedInstances), instanceCount)
	}
	if c.useCompute && !c.batching && isNilComputeTarget(target) {
		return MeshletCullResult{}, fmt.Errorf("%w: nil ComputePassTarget", ErrInvalidMeshlet)
	}
	resolved, err := validateMeshletCullOptions(opts)
	if err != nil {
		return MeshletCullResult{}, err
	}

	totalCand64 := uint64(instanceCount) * uint64(asset.clusterCount)
	if totalCand64 > math.MaxUint32 {
		return MeshletCullResult{}, fmt.Errorf("%w: instance*cluster count %d overflows uint32", ErrInvalidMeshlet, totalCand64)
	}
	totalCand := uint32(totalCand64)
	budget := opts.MaxVisibleClusters
	if budget == 0 || budget > totalCand {
		budget = totalCand
	}

	if !c.hasStorage {
		c.usedInFrame = true
		return c.cullFallbackNoStorage(asset, packedInstances, instanceCount, resolved, budget), nil
	}

	if err := c.ensureIndirectCapacity(c.indirectUsed + 1); err != nil {
		return MeshletCullResult{}, err
	}
	argSlot := c.indirectUsed
	c.indirectUsed++
	argByteOffset := uint64(argSlot) * meshletIndirectStride

	instAlloc := max(uint32(instanceCount), 1)
	if err := c.ensureInstanceCapacity(c.srcInstUsed + instAlloc); err != nil {
		return MeshletCullResult{}, err
	}
	srcInstBase := c.srcInstUsed
	c.srcInstUsed += instAlloc

	queueAlloc := max(budget, 1)
	if err := c.ensureQueueCapacity(c.queueUsed + queueAlloc); err != nil {
		return MeshletCullResult{}, err
	}
	queueBase := c.queueUsed
	c.queueUsed += queueAlloc

	if instanceCount > 0 {
		c.dev.WriteBuffer(c.srcInstBuf, uint64(srcInstBase)*InstanceStride, packedInstances[:instanceCount*InstanceStride])
	}

	if !c.useCompute {
		c.usedInFrame = true
		return c.cullCPUIntoStorage(asset, packedInstances, instanceCount, resolved, srcInstBase, queueBase, budget, argByteOffset), nil
	}

	numBlocks := (totalCand + meshletCullWorkgroupSize - 1) / meshletCullWorkgroupSize
	blockAlloc := max(numBlocks, 1)
	if err := c.ensureBlockCapacity(c.blockUsed + blockAlloc); err != nil {
		return MeshletCullResult{}, err
	}
	blockBase := c.blockUsed
	c.blockUsed += blockAlloc

	var gx, gy, clearGX, clearGY uint32
	if totalCand > 0 && budget > 0 {
		gx, gy, err = computeGPUCullDispatch(totalCand, c.maxWGDim)
		if err != nil {
			return MeshletCullResult{}, err
		}
		clearGX, clearGY, err = computeGPUCullDispatch(numBlocks, c.maxWGDim)
		if err != nil {
			return MeshletCullResult{}, err
		}
	}

	if err := c.ensureUniformCapacity(c.uniformUsed + 1); err != nil {
		return MeshletCullResult{}, err
	}
	uniformSlot := c.uniformUsed
	c.uniformUsed++
	c.usedInFrame = true

	var flags uint32
	if resolved.reversedZ {
		flags |= meshletFlagReversedZ
	}
	var hizTex *gpu.Texture
	var hizW, hizH, hizMips uint32
	if resolved.hiz != nil {
		flags |= meshletFlagUseHiZ
		hizTex = resolved.hiz.Texture()
		hizW = resolved.hiz.Width()
		hizH = resolved.hiz.Height()
		hizMips = resolved.hiz.MipCount()
	}
	if resolved.disableFrustum {
		flags |= meshletFlagNoFrustumCull
	}
	if resolved.backfaceCull {
		flags |= meshletFlagBackfaceCull
	}

	encodeMeshletCullUniform(
		c.uniformScratch,
		resolved,
		totalCand,
		asset.clusterCount,
		srcInstBase,
		queueBase,
		budget,
		argSlot*meshletIndirectWords,
		flags,
		gx,
		hizW, hizH, hizMips,
		blockBase*meshletBlockStateWords,
	)
	uniformByteOffset := uint64(uniformSlot) * c.align
	c.dev.WriteBuffer(c.uniformBuf, uniformByteOffset, c.uniformScratch)

	bg, err := c.getComputeBindGroup(asset.clusterBuf, hizTex)
	if err != nil {
		return MeshletCullResult{}, err
	}

	job := meshletPendingDispatch{
		bg:                bg,
		uniformByteOffset: uint32(uniformByteOffset),
		clearGX:           clearGX,
		clearGY:           clearGY,
		cullGX:            gx,
		cullGY:            gy,
	}
	if c.batching {
		c.pendingDispatches = append(c.pendingDispatches, job)
	} else {
		if err := c.executeDispatches(target, []meshletPendingDispatch{job}); err != nil {
			return MeshletCullResult{}, err
		}
	}

	return MeshletCullResult{
		Asset:          asset,
		IndirectBuffer: c.indirectBuf,
		IndirectOffset: argByteOffset,
		SrcInstBuffer:  c.srcInstBuf,
		QueueBuffer:    c.queueBuf,
		QueueOffset:    queueBase,
		QueueBudget:    budget,
		vertexPulling:  true,
	}, nil
}

type resolvedMeshletCullOpts struct {
	viewProj       math3d.Mat4
	planes         [6]math3d.Vec4
	cameraPos      math3d.Vec3
	pxScale        float32
	thresholdPx    float32
	transition     float32
	depthBias      float32
	reversedZ      bool
	hiz            *HiZPyramid
	backfaceCull   bool
	disableFrustum bool
}

func validateMeshletCullOptions(opts MeshletCullOptions) (resolvedMeshletCullOpts, error) {
	for i := range 16 {
		if !finite(opts.ViewProj[i]) {
			return resolvedMeshletCullOpts{}, fmt.Errorf("%w: ViewProj contains non-finite value", ErrInvalidMeshlet)
		}
	}
	if !finite3(opts.CameraPos) {
		return resolvedMeshletCullOpts{}, fmt.Errorf("%w: CameraPos contains non-finite value", ErrInvalidMeshlet)
	}
	if !finite(opts.ViewportHeight) || opts.ViewportHeight < 0 {
		return resolvedMeshletCullOpts{}, fmt.Errorf("%w: invalid ViewportHeight %v", ErrInvalidMeshlet, opts.ViewportHeight)
	}
	if !finite(opts.ProjScaleY) || opts.ProjScaleY < 0 {
		return resolvedMeshletCullOpts{}, fmt.Errorf("%w: invalid ProjScaleY %v", ErrInvalidMeshlet, opts.ProjScaleY)
	}
	if !finite(opts.LODThresholdPx) || opts.LODThresholdPx < 0 {
		return resolvedMeshletCullOpts{}, fmt.Errorf("%w: invalid LODThresholdPx %v", ErrInvalidMeshlet, opts.LODThresholdPx)
	}
	if !finite(opts.LODTransition) || opts.LODTransition < 0 || opts.LODTransition > 1 {
		return resolvedMeshletCullOpts{}, fmt.Errorf("%w: LODTransition %v must be in [0, 1]", ErrInvalidMeshlet, opts.LODTransition)
	}
	if !finite(opts.DepthBias) || opts.DepthBias < 0 {
		return resolvedMeshletCullOpts{}, fmt.Errorf("%w: DepthBias %v must be finite and non-negative", ErrInvalidMeshlet, opts.DepthBias)
	}
	if opts.HiZ != nil {
		if !opts.HiZ.Valid() {
			return resolvedMeshletCullOpts{}, fmt.Errorf("%w: HiZPyramid is not valid", ErrInvalidMeshlet)
		}
		if opts.HiZ.ReversedZ() != opts.ReversedZ {
			return resolvedMeshletCullOpts{}, fmt.Errorf("%w: HiZPyramid ReversedZ (%v) != ReversedZ (%v)",
				ErrInvalidMeshlet, opts.HiZ.ReversedZ(), opts.ReversedZ)
		}
	}

	vpH := opts.ViewportHeight
	if vpH <= 0 {
		vpH = 1080
	}
	projY := opts.ProjScaleY
	if projY <= 0 {
		projY = opts.ViewProj.Row(1).XYZ().Len()
		if projY <= 0 {
			projY = 1.0
		}
	}
	thresh := opts.LODThresholdPx
	if thresh <= 0 {
		thresh = 1.0
	}
	bias := opts.DepthBias
	if bias == 0 {
		bias = DefaultGPUCullDepthBias
	}

	return resolvedMeshletCullOpts{
		viewProj:       opts.ViewProj,
		planes:         extractCullFrustumPlanes(opts.ViewProj),
		cameraPos:      opts.CameraPos,
		pxScale:        0.5 * max(projY, 1e-4) * max(vpH, 1.0),
		thresholdPx:    thresh,
		transition:     opts.LODTransition,
		depthBias:      bias,
		reversedZ:      opts.ReversedZ,
		hiz:            opts.HiZ,
		backfaceCull:   opts.BackfaceCull,
		disableFrustum: opts.DisableFrustumCull,
	}, nil
}

func encodeMeshletCullUniform(
	dst []byte,
	r resolvedMeshletCullOpts,
	totalCand, clusterCount, srcInstBase, queueBase uint32,
	budget, argWordBase, flags, dispatchWidth uint32,
	hizW, hizH, hizMips, blockWordBase uint32,
) {
	clear(dst[:meshletCullUniformBytes])
	putF := func(off int, v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	putU := func(off int, v uint32) {
		binary.LittleEndian.PutUint32(dst[off:], v)
	}
	for i := range 16 {
		putF(i*4, r.viewProj[i])
	}
	for i := range 6 {
		off := 64 + i*16
		putF(off+0, r.planes[i].X)
		putF(off+4, r.planes[i].Y)
		putF(off+8, r.planes[i].Z)
		putF(off+12, r.planes[i].W)
	}
	putF(160, r.cameraPos.X)
	putF(164, r.cameraPos.Y)
	putF(168, r.cameraPos.Z)
	putF(172, r.pxScale)

	putF(176, r.thresholdPx)
	putF(180, r.transition)
	putF(184, r.depthBias)
	putF(188, 0)

	putU(192, totalCand)
	putU(196, clusterCount)
	putU(200, srcInstBase)
	putU(204, queueBase)

	putU(208, budget)
	putU(212, argWordBase)
	putU(216, flags)
	putU(220, dispatchWidth)

	putU(224, hizW)
	putU(228, hizH)
	putU(232, hizMips)
	putU(236, blockWordBase)
}

func evaluateClusterInstanceCPU(
	cl *MeshletCluster,
	model math3d.Mat4,
	r resolvedMeshletCullOpts,
) (visible bool, bayerInterval uint32) {
	sx := math3d.Vec3{X: model[0], Y: model[1], Z: model[2]}.Len()
	sy := math3d.Vec3{X: model[4], Y: model[5], Z: model[6]}.Len()
	sz := math3d.Vec3{X: model[8], Y: model[9], Z: model[10]}.Len()
	maxScale := max(sx, max(sy, sz))
	if !(maxScale > 0) {
		return false, 0
	}

	selfSphere := transformBoundingSphere(model, maxScale, cl.SelfLODSphere)
	parentSphere := transformBoundingSphere(model, maxScale, cl.ParentLODSphere)
	selfErr := cl.SelfError * maxScale
	if cl.SelfError >= MeshletRootError*0.5 {
		selfErr = cl.SelfError
	}
	parentErr := cl.ParentError * maxScale
	if cl.ParentError >= MeshletRootError*0.5 {
		parentErr = cl.ParentError
	}

	projPx := func(s BoundingSphere, wErr float32) float32 {
		if wErr <= 0 {
			return 0
		}
		if wErr >= 1.5e38 {
			return MeshletRootError
		}
		d := max(s.Center.Sub(r.cameraPos).Len()-s.Radius, 1e-4)
		return (wErr * r.pxScale) / d
	}

	selfProj := projPx(selfSphere, selfErr)
	parentProj := projPx(parentSphere, parentErr)

	bayerInterval = meshletFullBayerInterval
	if r.transition <= 0 {
		if !(selfProj <= r.thresholdPx && parentProj > r.thresholdPx) {
			return false, 0
		}
	} else {
		band := max(r.thresholdPx*r.transition, 1e-5)
		lo := math3d.Clamp((selfProj-r.thresholdPx)/band, 0, 1)
		hi := math3d.Clamp((parentProj-r.thresholdPx)/band, 0, 1)
		if !(hi > lo) {
			return false, 0
		}
		loU := min(uint32(math.Round(float64(lo)*65535.0)), 65535)
		hiU := min(uint32(math.Round(float64(hi)*65535.0)), 65535)
		if hiU <= loU {
			return false, 0
		}
		bayerInterval = loU | (hiU << 16)
	}

	worldBound := transformBoundingSphere(model, maxScale, cl.BoundSphere)
	if !r.disableFrustum && !sphereFrustumVisible(worldBound, r.planes) {
		return false, 0
	}
	if r.backfaceCull && cl.Cone.Cutoff < 1 {
		minScale := min(sx, min(sy, sz))
		if minScale >= maxScale*0.999 && mat3DetPositive(model) {
			worldAxis := transformDirNormalized(model, cl.Cone.Axis)
			if (NormalCone{Axis: worldAxis, Cutoff: cl.Cone.Cutoff}).Backfacing(r.cameraPos, worldBound) {
				return false, 0
			}
		}
	}
	return true, bayerInterval
}

func decodePackedModel(rec []byte) math3d.Mat4 {
	var m math3d.Mat4
	for k := range 16 {
		m[k] = math.Float32frombits(binary.LittleEndian.Uint32(rec[k*4:]))
	}
	return m
}

func (c *MeshletCuller) cullCPUIntoStorage(
	asset *GPUMeshletAsset,
	packedInstances []byte,
	instanceCount int,
	r resolvedMeshletCullOpts,
	srcInstBase, queueBase, budget uint32,
	argByteOffset uint64,
) MeshletCullResult {
	c.queueScratch = c.queueScratch[:0]
	clusters := asset.asset.Clusters
	var visCount uint32

	for inst := 0; inst < instanceCount && visCount < budget; inst++ {
		model := decodePackedModel(packedInstances[inst*InstanceStride:])
		globalInst := srcInstBase + uint32(inst)
		for ci := range clusters {
			if visCount >= budget {
				break
			}
			ok, bayer := evaluateClusterInstanceCPU(&clusters[ci], model, r)
			if !ok {
				continue
			}
			var item [16]byte
			matIdx := uint32(max(clusters[ci].MaterialIndex, 0))
			packedMeta := (matIdx << 8) | (clusters[ci].Level & 0xff)
			binary.LittleEndian.PutUint32(item[0:], uint32(ci))
			binary.LittleEndian.PutUint32(item[4:], globalInst)
			binary.LittleEndian.PutUint32(item[8:], bayer)
			binary.LittleEndian.PutUint32(item[12:], packedMeta)
			c.queueScratch = append(c.queueScratch, item[:]...)
			visCount++
		}
	}

	if len(c.queueScratch) > 0 {
		c.dev.WriteBuffer(c.queueBuf, uint64(queueBase)*meshletWorkItemBytes, c.queueScratch)
	}
	var args [16]byte
	binary.LittleEndian.PutUint32(args[0:], MeshletPaddedVertices)
	binary.LittleEndian.PutUint32(args[4:], visCount)
	binary.LittleEndian.PutUint32(args[8:], 0)
	binary.LittleEndian.PutUint32(args[12:], queueBase)
	c.dev.WriteBuffer(c.indirectBuf, argByteOffset, args[:])

	return MeshletCullResult{
		Asset:              asset,
		IndirectBuffer:     c.indirectBuf,
		IndirectOffset:     argByteOffset,
		SrcInstBuffer:      c.srcInstBuf,
		QueueBuffer:        c.queueBuf,
		QueueOffset:        queueBase,
		QueueBudget:        budget,
		CPUVisibleClusters: visCount,
		HasCPUCount:        true,
		vertexPulling:      true,
	}
}

func (c *MeshletCuller) cullFallbackNoStorage(
	asset *GPUMeshletAsset,
	packedInstances []byte,
	instanceCount int,
	r resolvedMeshletCullOpts,
	budget uint32,
) MeshletCullResult {
	clusters := asset.asset.Clusters
	var draws []MeshletFallbackDraw
	var visCount uint32

	for inst := 0; inst < instanceCount && visCount < budget; inst++ {
		model := decodePackedModel(packedInstances[inst*InstanceStride:])
		for ci := range clusters {
			if visCount >= budget {
				break
			}
			cl := &clusters[ci]
			ok, bayer := evaluateClusterInstanceCPU(cl, model, r)
			if !ok {
				continue
			}
			draws = append(draws, MeshletFallbackDraw{
				ClusterIndex:  uint32(ci),
				InstanceIndex: uint32(inst),
				FirstIndex:    cl.PaddedIndexOffset,
				IndexCount:    cl.TriangleCount * 3,
				Level:         cl.Level,
				BayerInterval: bayer,
			})
			visCount++
		}
	}

	return MeshletCullResult{
		Asset:              asset,
		QueueBudget:        budget,
		CPUVisibleClusters: visCount,
		HasCPUCount:        true,
		FallbackDraws:      draws,
		vertexPulling:      false,
	}
}

// Close releases all GPU resources owned by c immediately. Safe to call more than once.
func (c *MeshletCuller) Close() error {
	if c == nil || c.closed {
		return nil
	}
	c.closed = true
	c.usedInFrame = false

	var err error
	err = errors.Join(err, c.releaseRetired())

	for _, e := range c.computeBGCache {
		if e.bg != nil {
			err = errors.Join(err, e.bg.Close())
		}
		disposeScope(e.scope)
	}
	c.computeBGCache = nil

	for _, e := range c.drawBGCache {
		if e.bg != nil {
			err = errors.Join(err, e.bg.Close())
		}
		disposeScope(e.scope)
	}
	c.drawBGCache = nil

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
	closeBuf(&c.srcInstScope, &c.srcInstBuf, &c.srcInstTrackID)
	closeBuf(&c.queueScope, &c.queueBuf, &c.queueTrackID)
	closeBuf(&c.blockScope, &c.blockBuf, &c.blockTrackID)

	untrackGPUResource(c.dummyHiZID)
	c.dummyHiZID = 0
	if c.dummyHiZTex != nil {
		err = errors.Join(err, c.dummyHiZTex.Close())
		c.dummyHiZTex = nil
	}
	if c.clearPipe != nil {
		err = errors.Join(err, c.clearPipe.Close())
		c.clearPipe = nil
	}
	if c.markPipe != nil {
		err = errors.Join(err, c.markPipe.Close())
		c.markPipe = nil
	}
	if c.scanPipe != nil {
		err = errors.Join(err, c.scanPipe.Close())
		c.scanPipe = nil
	}
	if c.scatterPipe != nil {
		err = errors.Join(err, c.scatterPipe.Close())
		c.scatterPipe = nil
	}
	if c.computeLayout != nil {
		err = errors.Join(err, c.computeLayout.Close())
		c.computeLayout = nil
	}
	disposeScope(c.baseScope)
	c.baseScope = nil
	return err
}
