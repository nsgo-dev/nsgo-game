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

// Per-instance skinned vertex stream layout constants (bound at vertex slot 1 alongside [FullSkinnedVertexLayout] or [SkinnedVertexLayout] at slot 0).
const (
	// SkinnedInstanceStride is the byte size of one skinned instance record:
	// column-major mat4x4 model (64B) + RGBA8 sRGB color (4B) + uint32x4 bone_meta (16B: .x = boneOffset in joints) = 84 bytes.
	SkinnedInstanceStride = 84

	SkinnedInstanceModelOffset    = 0
	SkinnedInstanceColorOffset    = 64
	SkinnedInstanceBoneMetaOffset = 68

	SkinnedInstanceModelLocation    = 8
	SkinnedInstanceColorLocation    = 12
	SkinnedInstanceBoneMetaLocation = 13

	defaultInstSkinCap         = 16
	defaultInstSkinMult        = 4
	unframedMaxInstSkinRingCap = uint64(unframedMaxBoneRingSlots)
)

// SkinnedInstanceLayout returns the per-instance vertex buffer layout for vertex slot 1 of [InstancedSkinnedMesh] pipelines (locations 8..13, 6 attributes, leaving locations 0..7 for [FullSkinnedVertexLayout] within WebGPU's 16-attribute limit).
func SkinnedInstanceLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   SkinnedInstanceStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset, Location: SkinnedInstanceModelLocation},
			{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset + 16, Location: SkinnedInstanceModelLocation + 1},
			{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset + 32, Location: SkinnedInstanceModelLocation + 2},
			{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset + 48, Location: SkinnedInstanceModelLocation + 3},
			{Format: gpu.VertexUnorm8x4, Offset: SkinnedInstanceColorOffset, Location: SkinnedInstanceColorLocation},
			{Format: gpu.VertexUint32x4, Offset: SkinnedInstanceBoneMetaOffset, Location: SkinnedInstanceBoneMetaLocation},
		},
	}
}

// AppendSkinnedInstanceData appends little-endian per-instance records matching [SkinnedInstanceLayout] to dst. Empty colors default to opaque white; empty boneOffsets default to zero.
func AppendSkinnedInstanceData(dst []byte, transforms []math3d.Mat4, colors []core.Color, boneOffsets []uint32) []byte {
	n := len(transforms)
	if n == 0 {
		return dst
	}
	start := len(dst)
	totalBytes := n * SkinnedInstanceStride
	dst = grow(dst, totalBytes)
	out := dst[start : start+totalBytes]
	_ = out[totalBytes-1]
	hasColors := len(colors) == n
	hasOffsets := len(boneOffsets) == n
	for i := range transforms {
		rec := out[:SkinnedInstanceStride:SkinnedInstanceStride]
		_ = rec[SkinnedInstanceStride-1]
		putMat4(rec[:64:64], &transforms[i])
		c := uint32(0xffffffff)
		if hasColors {
			c = uint32(colors[i])
		}
		rec[SkinnedInstanceColorOffset+0] = byte(c >> 24)
		rec[SkinnedInstanceColorOffset+1] = byte(c >> 16)
		rec[SkinnedInstanceColorOffset+2] = byte(c >> 8)
		rec[SkinnedInstanceColorOffset+3] = byte(c)
		var off uint32
		if hasOffsets {
			off = boneOffsets[i]
		}
		binary.LittleEndian.PutUint32(rec[SkinnedInstanceBoneMetaOffset+0:SkinnedInstanceBoneMetaOffset+4], off)
		binary.LittleEndian.PutUint64(rec[SkinnedInstanceBoneMetaOffset+4:SkinnedInstanceBoneMetaOffset+12], 0)
		binary.LittleEndian.PutUint32(rec[SkinnedInstanceBoneMetaOffset+12:SkinnedInstanceBoneMetaOffset+16], 0)
		out = out[SkinnedInstanceStride:]
	}
	return dst
}

const instancedSkinnedVertexInWGSL = `
struct InstancedSkinnedVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
	@location(5) tangent: vec4<f32>,
	@location(6) color: vec4<f32>,
	@location(7) uv2: vec2<f32>,
	@location(8) model0: vec4<f32>,
	@location(9) model1: vec4<f32>,
	@location(10) model2: vec4<f32>,
	@location(11) model3: vec4<f32>,
	@location(12) inst_color: vec4<f32>,
	@location(13) inst_bone_meta: vec4<u32>,
}
`

const instancedSkinnedSRGBWGSL = `
fn inst_skin_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn inst_skin_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		inst_skin_srgb_to_linear_ch(rgb.x),
		inst_skin_srgb_to_linear_ch(rgb.y),
		inst_skin_srgb_to_linear_ch(rgb.z),
	);
}
`

// InstancedSkinnedMeshWGSL is the ready-to-use unlit WGSL module compiled by [NewInstancedSkinnedMeshPipeline]. It binds [CameraBuffer] at [CameraGroup] (0) and [GPUBoneTexture] at [SkinGroup] (1), skins each instance from its packed bone offset (skin_bones.meta.y + inst_bone_meta.x), transforms by the per-instance model matrix, and multiplies view-aligned normal shading by the instance color.
const InstancedSkinnedMeshWGSL = CameraWGSL + "\n" + BoneTextureWGSL + instancedSkinnedVertexInWGSL + `
struct InstancedSkinnedVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) color: vec4<f32>,
}

@vertex
fn vs_main(in: InstancedSkinnedVertexIn) -> InstancedSkinnedVertexOut {
	var out: InstancedSkinnedVertexOut;
	let inst_model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let bone_off = skin_bones.meta.y + in.inst_bone_meta.x;
	let skin_m = bone_skin_blend_matrix(in.joints, in.weights, bone_off);
	let posed_pos = (skin_m * vec4<f32>(in.pos, 1.0)).xyz;
	let posed_nrm = bone_skin_transform_normal(skin_m, in.normal);
	let world = inst_model * vec4<f32>(posed_pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world = world.xyz;
	out.normal = bone_skin_transform_normal(inst_model, posed_nrm);
	out.color = in.inst_color;
	return out;
}

@fragment
fn fs_main(in: InstancedSkinnedVertexOut) -> @location(0) vec4<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.normal, in.normal) > 1e-12) {
		n = normalize(in.normal);
	}
	let view_vec = camera.eye.xyz - in.world * camera.eye.w;
	var v = vec3<f32>(0.0, 0.0, 1.0);
	if (dot(view_vec, view_vec) > 1e-12) {
		v = normalize(view_vec);
	}
	let ndotl = max(dot(n, v), 0.0);
	let shade = 0.25 + 0.75 * ndotl;
	let base = vec3<f32>(0.55 + 0.25 * n.x, 0.55 + 0.25 * n.y, 0.6 + 0.25 * n.z) * max(in.color.rgb, vec3<f32>(0.0));
	return vec4<f32>(base * shade, max(in.color.a, 0.0));
}
`

const litPBRInstancedSkinnedPreludeWGSL = CameraWGSL + LightWGSL + pbrDepthLayerHelperWGSL + renderStateHelpersWGSL + "\n" +
	litPBRScalableSkinDrawDeclWGSL + "\n" + instancedSkinnedSRGBWGSL + "\n" +
	scalableSkinEnvWGSL + instancedSkinnedVertexInWGSL + litPBRScalableSkinVertexOutWGSL + `
@vertex
fn vs_main(in: InstancedSkinnedVertexIn) -> ScalablePBRVertexOut {
	var out: ScalablePBRVertexOut;
	let inst_model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let model = pbr_draw.model * inst_model;
	let bone_off = skin_bones.meta.y + in.inst_bone_meta.x;
	let skin_m = bone_skin_blend_matrix(in.joints, in.weights, bone_off);
	let posed_pos = (skin_m * vec4<f32>(in.pos, 1.0)).xyz;
	let posed_nrm = bone_skin_transform_normal(skin_m, in.normal);
	let posed_tan = bone_skin_transform_tangent(skin_m, in.tangent, posed_nrm);
	let world = model * vec4<f32>(posed_pos, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = bone_skin_transform_normal(model, posed_nrm);
	out.world_tangent = bone_skin_transform_tangent(model, posed_tan, out.world_normal);
	out.uv = in.uv * pbr_draw.uv_transform.xy + pbr_draw.uv_transform.zw;
	let inst_linear = vec4<f32>(inst_skin_srgb_to_linear(in.inst_color.rgb), in.inst_color.a);
	out.color = vec4<f32>(in.color.rgb * inst_linear.rgb, in.color.a * inst_linear.a);
	return out;
}
`

// LitPBRInstancedSkinnedWGSL is the full-parity Lit PBR + Directional Shadow + Fog + IBL + skinned normal-map tangent + vertex color WGSL module for [InstancedSkinnedMesh], decoding per-instance sRGB core.Color to linear and computing scale-normalized cofactor/determinant normals for arbitrary instance and bone scales/mirrors.
const LitPBRInstancedSkinnedWGSL = litPBRInstancedSkinnedPreludeWGSL + litPBRScalableSkinFragmentHeadWGSL + `	var out_srgb = linear_to_srgb(fogged);
` + litPBRDitherWGSL + `	return vec4<f32>(out_srgb, base_rgba.a);
}
`

const litPBRInstancedSkinnedLinearWGSL = litPBRInstancedSkinnedPreludeWGSL + litPBRScalableSkinFragmentHeadWGSL + `	return vec4<f32>(fogged, base_rgba.a);
}
`

// InstancedSkinnedShadowDepthWGSL is the depth-only shadow caster vertex shader for [InstancedSkinnedMesh]: @group(0) @binding(0) is ShadowCasterUniform (light_mvp), @group(1) is [GPUBoneTexture]. Entry point: "vs_shadow".
const InstancedSkinnedShadowDepthWGSL = `struct ShadowCasterUniform {
	light_mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> shadow_caster: ShadowCasterUniform;
` + "\n" + BoneTextureWGSL + `
struct InstancedSkinnedShadowIn {
	@location(0) pos: vec3<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
	@location(8) model0: vec4<f32>,
	@location(9) model1: vec4<f32>,
	@location(10) model2: vec4<f32>,
	@location(11) model3: vec4<f32>,
	@location(13) inst_bone_meta: vec4<u32>,
}

@vertex
fn vs_shadow(in: InstancedSkinnedShadowIn) -> @builtin(position) vec4<f32> {
	let inst_model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let bone_off = skin_bones.meta.y + in.inst_bone_meta.x;
	let skinned = bone_skin_position_at(in.pos, in.joints, in.weights, bone_off);
	return shadow_caster.light_mvp * (inst_model * vec4<f32>(skinned, 1.0));
}
`

// MultiSkinnedMesh is the CPU description of an instanced skinned character crowd, pairing per-instance transforms and optional sRGB tint colors with per-instance joint matrix slices (or explicit bone offsets into a shared pose table).
type MultiSkinnedMesh struct {
	Mesh                 *GPUFullSkinnedMesh
	Transforms           []math3d.Mat4
	Colors               []core.Color
	JointMatrices        [][]math3d.Mat4
	BoneOffsets          []uint32
	VisibleInstanceCount int
}

// Validate checks array lengths, finite transforms, and visible instance count.
func (m MultiSkinnedMesh) Validate() error {
	n := len(m.Transforms)
	if len(m.Colors) != 0 && len(m.Colors) != n {
		return fmt.Errorf("%w: MultiSkinnedMesh has %d colors for %d transforms", ErrInvalidSkin, len(m.Colors), n)
	}
	if len(m.JointMatrices) != 0 && len(m.JointMatrices) != n {
		return fmt.Errorf("%w: MultiSkinnedMesh has %d joint matrix slices for %d transforms", ErrInvalidSkin, len(m.JointMatrices), n)
	}
	if len(m.BoneOffsets) != 0 && len(m.BoneOffsets) != n {
		return fmt.Errorf("%w: MultiSkinnedMesh has %d bone offsets for %d transforms", ErrInvalidSkin, len(m.BoneOffsets), n)
	}
	if m.VisibleInstanceCount < 0 {
		return fmt.Errorf("%w: MultiSkinnedMesh visible instance count %d is negative", ErrInvalidSkin, m.VisibleInstanceCount)
	}
	for i := range m.Transforms {
		for k, f := range m.Transforms[i] {
			if !finite(f) {
				return fmt.Errorf("%w: MultiSkinnedMesh instance %d transform[%d] is not finite", ErrInvalidSkin, i, k)
			}
		}
	}
	return nil
}

// Count returns the visible prefix, or len(m.Transforms) when VisibleInstanceCount is zero.
func (m MultiSkinnedMesh) Count() int {
	if m.VisibleInstanceCount > 0 {
		return min(m.VisibleInstanceCount, len(m.Transforms))
	}
	return len(m.Transforms)
}

// InstancedSkinnedOptions configures [NewInstancedSkinnedMesh] and [NewInstancedSkinnedMeshShared].
type InstancedSkinnedOptions struct {
	Label            string
	InstanceCapacity int
	JointCapacity    int
	Retained         bool
}

type stagedSkinInstRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
	cap     uint32
}

func (s *stagedSkinInstRing) close() error {
	if s == nil {
		return nil
	}
	untrackGPUResource(s.trackID)
	s.trackID = 0
	var err error
	if s.buf != nil {
		err = s.buf.Close()
		s.buf = nil
	}
	disposeScope(s.scope)
	s.scope = nil
	return err
}

// InstancedSkinnedMesh draws an animated character crowd in a single GPU instanced draw call. It pairs one immutable [GPUFullSkinnedMesh] (uploaded once, zero per-frame mesh vertex re-uploads) with a ring-suballocated per-instance vertex buffer ([SkinnedInstanceLayout]) and a packed [GPUBoneTexture] storing independent or shared skeleton poses per instance.
//
// Call [InstancedSkinnedMesh.BeginFrame] once per frame to reset ring cursors and release growth allocations retired from prior frames.
type InstancedSkinnedMesh struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	retained   bool
	closed     bool

	mesh      *GPUFullSkinnedMesh
	bones     *GPUBoneTexture
	ownsMesh  bool
	ownsBones bool

	// Per-instance vertex ring buffer (SkinnedInstanceStride = 84 bytes/instance).
	vScope     *core.Scope
	vBuf       *gpu.Buffer
	vTrackID   uint64
	vCap       uint32
	vCursor    uint32
	curVertOff uint64
	curVertEnd uint32
	vScratch   []byte

	transforms  []math3d.Mat4
	colors      []core.Color
	boneOffsets []uint32
	packedMats  []math3d.Mat4
	jointCount  int

	curBoneBG     *gpu.BindGroup
	curBoneDynOff uint32
	hasBoneSnap   bool
	useSharedBone bool
	// curBoneFrame is the bone texture's frameSeq when m took its snapshot: after a later BeginFrame another mesh sharing the texture may reuse the snapshot's slot and rows.
	curBoneFrame uint64

	frameStart    bool
	frameReset    bool
	dirty         bool
	instanceCount uint32
	retired       []retiredBoneObj
}

// NewInstancedSkinnedMesh uploads m once as an immutable [GPUFullSkinnedMesh], creates an owned [GPUBoneTexture], and allocates the per-instance transform/offset ring buffer on dev, scoped to cx.
func NewInstancedSkinnedMesh(cx *core.Scope, dev *gpu.Device, m SkinnedMesh, opts InstancedSkinnedOptions) (*InstancedSkinnedMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if !dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: device does not support FormatRGBA32Float for instanced skinned meshes"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.instanced_skinned"
	}
	baseScope := skinChildScope(cx)
	var (
		gpuMesh *GPUFullSkinnedMesh
		bones   *GPUBoneTexture
		err     error
	)
	skinRunInScope(baseScope, func() {
		gpuMesh, err = UploadFullSkinnedMesh(baseScope, dev, m, MeshUpload{
			Label:    label + ".mesh",
			Retained: opts.Retained,
		})
	})
	if err != nil {
		disposeScope(baseScope)
		return nil, err
	}
	instCap := opts.InstanceCapacity
	if instCap <= 0 {
		instCap = defaultInstSkinCap
	}
	jointCap := opts.JointCapacity
	if jointCap <= 0 {
		jc := m.JointCount
		if jc <= 0 {
			jc = 64
		}
		jointCap = jc * instCap
	}
	skinRunInScope(baseScope, func() {
		bones, err = NewGPUBoneTexture(baseScope, dev, BoneTextureOptions{
			Label:         label + ".bones",
			JointCapacity: jointCap,
			Retained:      opts.Retained,
		})
	})
	if err != nil {
		_ = gpuMesh.Close()
		disposeScope(baseScope)
		return nil, err
	}
	im, err := newInstancedSkinnedMesh(cx, baseScope, dev, gpuMesh, bones, true, true, opts)
	if err != nil {
		return nil, err
	}
	return im, nil
}

// NewInstancedSkinnedMeshShared creates an [InstancedSkinnedMesh] sharing an existing immutable [GPUFullSkinnedMesh] and [GPUBoneTexture]. Closing the returned object does not close mesh or bones.
func NewInstancedSkinnedMeshShared(cx *core.Scope, dev *gpu.Device, mesh *GPUFullSkinnedMesh, bones *GPUBoneTexture, opts InstancedSkinnedOptions) (*InstancedSkinnedMesh, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if mesh == nil || !mesh.Valid() {
		return nil, fmt.Errorf("%w: invalid GPUFullSkinnedMesh", ErrInvalidSkin)
	}
	if bones == nil || !bones.Valid() {
		return nil, fmt.Errorf("%w: invalid GPUBoneTexture", ErrInvalidSkin)
	}
	baseScope := skinChildScope(cx)
	im, err := newInstancedSkinnedMesh(cx, baseScope, dev, mesh, bones, false, false, opts)
	if err != nil {
		disposeScope(baseScope)
		return nil, err
	}
	return im, nil
}

func newInstancedSkinnedMesh(cx, baseScope *core.Scope, dev *gpu.Device, mesh *GPUFullSkinnedMesh, bones *GPUBoneTexture, ownsMesh, ownsBones bool, opts InstancedSkinnedOptions) (*InstancedSkinnedMesh, error) {
	label := opts.Label
	if label == "" {
		label = "render3d.instanced_skinned"
	}
	instCap := opts.InstanceCapacity
	if instCap <= 0 {
		instCap = defaultInstSkinCap
	}
	m := &InstancedSkinnedMesh{
		ownerScope: cx,
		baseScope:  baseScope,
		dev:        dev,
		label:      label,
		retained:   opts.Retained,
		mesh:       mesh,
		bones:      bones,
		ownsMesh:   ownsMesh,
		ownsBones:  ownsBones,
	}
	ok := false
	defer func() {
		if !ok {
			_ = m.Close()
		}
	}()
	sv, err := m.stageVertexRing(dev, uint64(instCap)*defaultInstSkinMult)
	if err != nil {
		return nil, err
	}
	m.commitVertexRing(sv)

	skinRegisterCleanup(cx, func() {
		_ = m.Close()
	})
	ok = true
	return m, nil
}

func (m *InstancedSkinnedMesh) stageVertexRing(dev *gpu.Device, instCap uint64) (*stagedSkinInstRing, error) {
	if instCap == 0 {
		instCap = 1
	}
	if instCap > math.MaxUint32 || instCap > math.MaxUint64/SkinnedInstanceStride {
		return nil, fmt.Errorf("%w: instanced skinned vertex capacity %d overflows buffer limits", ErrInvalidSkin, instCap)
	}
	bufSize := instCap * SkinnedInstanceStride
	if lim := dev.Limits().MaxBufferSize; lim > 0 && bufSize > lim {
		return nil, fmt.Errorf("%w: instanced skinned vertex ring size %d exceeds MaxBufferSize %d", ErrInvalidSkin, bufSize, lim)
	}
	scope := skinChildScope(m.baseScope)
	var (
		buf *gpu.Buffer
		err error
	)
	skinRunInScope(scope, func() {
		buf, err = dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    m.label + ".instances",
			Size:     bufSize,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: m.retained,
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	trackID := skinTrackInScope(scope, GPUResource{
		Label: m.label + ".instances",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "skin_scalable",
	})
	return &stagedSkinInstRing{scope: scope, buf: buf, trackID: trackID, cap: uint32(instCap)}, nil
}

func (m *InstancedSkinnedMesh) commitVertexRing(s *stagedSkinInstRing) {
	if m.vBuf != nil {
		m.retired = append(m.retired, retiredBoneObj{scope: m.vScope, buf: m.vBuf, trackID: m.vTrackID})
	}
	m.vScope = s.scope
	m.vBuf = s.buf
	m.vTrackID = s.trackID
	m.vCap = s.cap
	m.vCursor = 0
	m.curVertEnd = 0
}

func (m *InstancedSkinnedMesh) flushRetired() error {
	var err error
	for i := range m.retired {
		err = errors.Join(err, m.retired[i].close())
	}
	m.retired = m.retired[:0]
	return err
}

// BeginFrame resets ring cursors for the new frame and releases retired growth allocations from prior frames.
func (m *InstancedSkinnedMesh) BeginFrame() {
	if m == nil || m.closed {
		return
	}
	_ = m.flushRetired()
	if m.ownsBones && m.bones != nil {
		m.bones.BeginFrame()
	}
	m.frameStart = true
	m.frameReset = true
}

// SetInstances validates and stores per-instance transforms, optional sRGB tint colors, and per-instance skeleton joint matrices, packing pose i at boneOffset = i * jointCount. When perInstanceJoints is empty/nil, every instance evaluates identity skinning.
func (m *InstancedSkinnedMesh) SetInstances(transforms []math3d.Mat4, colors []core.Color, perInstanceJoints [][]math3d.Mat4) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced skinned mesh", ErrInvalidSkin)
	}
	n := len(transforms)
	if len(colors) != 0 && len(colors) != n {
		return fmt.Errorf("%w: %d colors for %d instances", ErrInvalidSkin, len(colors), n)
	}
	if len(perInstanceJoints) != 0 && len(perInstanceJoints) != n {
		return fmt.Errorf("%w: %d joint slices for %d instances", ErrInvalidSkin, len(perInstanceJoints), n)
	}
	for i := range transforms {
		if !mat4AllFinite(&transforms[i]) {
			return fmt.Errorf("%w: instance %d transform[%d] is not finite", ErrInvalidSkin, i, firstNonFiniteMat4(&transforms[i]))
		}
	}
	jointCount := 0
	for i, js := range perInstanceJoints {
		if len(js) > MaxBoneTextureJoints {
			return fmt.Errorf("%w: instance %d has %d joints, exceeding MaxBoneTextureJoints (%d)", ErrInvalidSkin, i, len(js), MaxBoneTextureJoints)
		}
		if len(js) > jointCount {
			jointCount = len(js)
		}
		for j := range js {
			if !mat4AllFinite(&js[j]) {
				return fmt.Errorf("%w: instance %d joint %d matrix[%d] is not finite", ErrInvalidSkin, i, j, firstNonFiniteMat4(&js[j]))
			}
		}
	}

	m.transforms = append(m.transforms[:0], transforms...)
	m.colors = resizeColors(m.colors, n)
	if len(colors) == n {
		copy(m.colors, colors)
	} else {
		for i := range m.colors {
			m.colors[i] = core.Color(0xffffffff)
		}
	}
	m.boneOffsets = resizeUint32(m.boneOffsets, n)
	m.jointCount = jointCount
	if jointCount == 0 || n == 0 {
		clear(m.boneOffsets)
		m.packedMats = m.packedMats[:0]
	} else {
		total := n * jointCount
		if cap(m.packedMats) < total {
			m.packedMats = make([]math3d.Mat4, total)
		} else {
			m.packedMats = m.packedMats[:total]
		}
		ident := math3d.Mat4Identity()
		for i := range n {
			base := i * jointCount
			m.boneOffsets[i] = uint32(base)
			src := perInstanceJoints[i]
			copy(m.packedMats[base:base+len(src)], src)
			for j := len(src); j < jointCount; j++ {
				m.packedMats[base+j] = ident
			}
		}
	}
	m.useSharedBone = false
	m.dirty = true
	return nil
}

// SetInstancesWithSharedPoses validates and stores instances that index into a deduplicated set of uniquePoses via poseSlotPerInstance, so crowds can share bone palette slots (boneOffset = poseSlotPerInstance[i] * jointCount).
func (m *InstancedSkinnedMesh) SetInstancesWithSharedPoses(transforms []math3d.Mat4, colors []core.Color, poseSlotPerInstance []uint32, uniquePoses [][]math3d.Mat4) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced skinned mesh", ErrInvalidSkin)
	}
	n := len(transforms)
	if len(colors) != 0 && len(colors) != n {
		return fmt.Errorf("%w: %d colors for %d instances", ErrInvalidSkin, len(colors), n)
	}
	if len(poseSlotPerInstance) != n {
		return fmt.Errorf("%w: %d pose slots for %d instances", ErrInvalidSkin, len(poseSlotPerInstance), n)
	}
	for i := range transforms {
		if !mat4AllFinite(&transforms[i]) {
			return fmt.Errorf("%w: instance %d transform[%d] is not finite", ErrInvalidSkin, i, firstNonFiniteMat4(&transforms[i]))
		}
	}
	jointCount := 0
	for p, js := range uniquePoses {
		if len(js) > MaxBoneTextureJoints {
			return fmt.Errorf("%w: pose %d has %d joints, exceeding MaxBoneTextureJoints (%d)", ErrInvalidSkin, p, len(js), MaxBoneTextureJoints)
		}
		if len(js) > jointCount {
			jointCount = len(js)
		}
		for j := range js {
			if !mat4AllFinite(&js[j]) {
				return fmt.Errorf("%w: pose %d joint %d matrix[%d] is not finite", ErrInvalidSkin, p, j, firstNonFiniteMat4(&js[j]))
			}
		}
	}
	if len(uniquePoses) > 0 {
		for i, slot := range poseSlotPerInstance {
			if int(slot) >= len(uniquePoses) {
				return fmt.Errorf("%w: instance %d pose slot %d out of range [0, %d)", ErrInvalidSkin, i, slot, len(uniquePoses))
			}
		}
	}

	m.transforms = append(m.transforms[:0], transforms...)
	m.colors = resizeColors(m.colors, n)
	if len(colors) == n {
		copy(m.colors, colors)
	} else {
		for i := range m.colors {
			m.colors[i] = core.Color(0xffffffff)
		}
	}
	m.boneOffsets = resizeUint32(m.boneOffsets, n)
	m.jointCount = jointCount
	if jointCount == 0 || len(uniquePoses) == 0 || n == 0 {
		clear(m.boneOffsets)
		m.packedMats = m.packedMats[:0]
	} else {
		total := len(uniquePoses) * jointCount
		if cap(m.packedMats) < total {
			m.packedMats = make([]math3d.Mat4, total)
		} else {
			m.packedMats = m.packedMats[:total]
		}
		ident := math3d.Mat4Identity()
		for p := range uniquePoses {
			base := p * jointCount
			src := uniquePoses[p]
			copy(m.packedMats[base:base+len(src)], src)
			for j := len(src); j < jointCount; j++ {
				m.packedMats[base+j] = ident
			}
		}
		for i, slot := range poseSlotPerInstance {
			m.boneOffsets[i] = slot * uint32(jointCount)
		}
	}
	m.useSharedBone = false
	m.dirty = true
	return nil
}

// SetMultiSkinnedMesh applies the visible prefix described by mm to m. When mm.JointMatrices is empty and mm.BoneOffsets is provided, m binds pre-uploaded poses in its shared [GPUBoneTexture] without overwriting the bone texture.
func (m *InstancedSkinnedMesh) SetMultiSkinnedMesh(mm MultiSkinnedMesh) error {
	if err := mm.Validate(); err != nil {
		return err
	}
	n := mm.Count()
	colors := mm.Colors
	if len(colors) != 0 {
		colors = colors[:n]
	}
	joints := mm.JointMatrices
	if len(joints) != 0 {
		joints = joints[:n]
	}
	if len(joints) == 0 && len(mm.BoneOffsets) != 0 {
		if m == nil || m.closed {
			return fmt.Errorf("%w: nil or closed instanced skinned mesh", ErrInvalidSkin)
		}
		m.transforms = append(m.transforms[:0], mm.Transforms[:n]...)
		m.colors = resizeColors(m.colors, n)
		if len(colors) == n {
			copy(m.colors, colors)
		} else {
			for i := range m.colors {
				m.colors[i] = core.Color(0xffffffff)
			}
		}
		m.boneOffsets = resizeUint32(m.boneOffsets, n)
		copy(m.boneOffsets, mm.BoneOffsets[:n])
		m.packedMats = m.packedMats[:0]
		m.jointCount = 0
		m.useSharedBone = true
		m.hasBoneSnap = false
		m.curBoneBG = nil
		m.curBoneDynOff = 0
		m.dirty = true
		return nil
	}
	if err := m.SetInstances(mm.Transforms[:n], colors, joints); err != nil {
		return err
	}
	if len(mm.BoneOffsets) != 0 {
		if len(m.packedMats) > 0 && m.jointCount > 0 {
			for i, off := range mm.BoneOffsets[:n] {
				if uint64(off)+uint64(m.jointCount) > uint64(len(m.packedMats)) {
					return fmt.Errorf("%w: instance %d bone offset %d exceeds packed matrix count %d for jointCount %d", ErrInvalidSkin, i, off, len(m.packedMats), m.jointCount)
				}
			}
		}
		copy(m.boneOffsets, mm.BoneOffsets[:n])
	}
	return nil
}

// SetInstanceTransform updates one instance's world transform and marks m dirty.
func (m *InstancedSkinnedMesh) SetInstanceTransform(index int, transform math3d.Mat4) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced skinned mesh", ErrInvalidSkin)
	}
	if index < 0 || index >= len(m.transforms) {
		return fmt.Errorf("%w: instance index %d out of range [0, %d)", ErrInvalidSkin, index, len(m.transforms))
	}
	for k, f := range transform {
		if !finite(f) {
			return fmt.Errorf("%w: instance %d transform[%d] is not finite", ErrInvalidSkin, index, k)
		}
	}
	if m.transforms[index] == transform {
		return nil
	}
	m.transforms[index] = transform
	m.dirty = true
	return nil
}

// SetInstanceJoints updates the packed joint matrices at instance index's bone slot and marks m dirty.
func (m *InstancedSkinnedMesh) SetInstanceJoints(index int, joints []math3d.Mat4) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced skinned mesh", ErrInvalidSkin)
	}
	if index < 0 || index >= len(m.transforms) {
		return fmt.Errorf("%w: instance index %d out of range [0, %d)", ErrInvalidSkin, index, len(m.transforms))
	}
	if m.jointCount == 0 || len(joints) > m.jointCount {
		return fmt.Errorf("%w: %d joints do not fit instance slot jointCount %d", ErrInvalidSkin, len(joints), m.jointCount)
	}
	for j := range joints {
		for k, f := range joints[j] {
			if !finite(f) {
				return fmt.Errorf("%w: instance %d joint %d matrix[%d] is not finite", ErrInvalidSkin, index, j, k)
			}
		}
	}
	base := int(m.boneOffsets[index])
	if base+m.jointCount > len(m.packedMats) {
		return fmt.Errorf("%w: instance %d bone offset %d out of packed range", ErrInvalidSkin, index, base)
	}
	ident := math3d.Mat4Identity()
	changed := false
	for j := range m.jointCount {
		next := ident
		if j < len(joints) {
			next = joints[j]
		}
		if m.packedMats[base+j] != next {
			m.packedMats[base+j] = next
			changed = true
		}
	}
	if changed {
		m.dirty = true
	}
	return nil
}

// Update uploads pending per-instance transforms, bone offsets, and packed bone matrices into the next isolated ring slices on dev without re-uploading the static base skinned mesh vertex buffer. Never calls dev.Submit.
func (m *InstancedSkinnedMesh) Update(dev *gpu.Device) (bool, error) {
	if m == nil || m.closed {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instanced skinned mesh is nil or closed"}
	}
	if m.ownerScope != nil && m.ownerScope.Disposed() {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instanced skinned mesh scope is disposed"}
	}
	if dev == nil {
		dev = m.dev
	}
	if dev == nil || dev.IsLost() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !m.Valid() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instanced skinned mesh resources are not valid"}
	}
	if !m.dirty {
		return false, nil
	}
	m.dev = dev

	n := uint32(len(m.transforms))
	if n == 0 {
		m.instanceCount = 0
		m.dirty = false
		return true, nil
	}

	vStart := uint64(m.vCursor)
	if m.frameReset {
		vStart = 0
	}

	var stagedV *stagedSkinInstRing
	if vStart+uint64(n) > uint64(m.vCap) {
		unframedCap := uint64(n) * unframedMaxInstSkinRingCap
		if !m.frameStart && uint64(m.vCap) >= unframedCap {
			vStart = 0
		} else {
			newCap := max(uint64(m.vCap)*2, vStart+uint64(n))
			if !m.frameStart && newCap > unframedCap {
				newCap = max(unframedCap, uint64(n))
			}
			sv, err := m.stageVertexRing(dev, newCap)
			if err != nil {
				return false, err
			}
			stagedV = sv
			vStart = 0
		}
	}

	// Upload packed bones before committing vertex ring so a bone upload failure leaves vertex state untouched.
	// packedMats was already validated by SetInstances / SetInstancesWithSharedPoses / SetInstanceJoints.
	if !m.useSharedBone {
		if err := m.bones.updatePackedValidated(dev, m.jointCount, m.packedMats); err != nil {
			_ = stagedV.close()
			return false, err
		}
		m.snapshotBones()
	}

	if stagedV != nil {
		m.commitVertexRing(stagedV)
	}

	m.vScratch = AppendSkinnedInstanceData(m.vScratch[:0], m.transforms, m.colors, m.boneOffsets)
	vOff := vStart * SkinnedInstanceStride
	dev.WriteBuffer(m.vBuf, vOff, m.vScratch)
	m.curVertOff = vOff
	m.vCursor = uint32(vStart) + n
	m.curVertEnd = m.vCursor
	m.frameReset = false
	m.instanceCount = n
	m.dirty = false
	return true, nil
}

func (m *InstancedSkinnedMesh) reserveRingForDraw() {
	if m.frameReset {
		m.frameReset = false
		if m.vCursor < m.curVertEnd {
			m.vCursor = m.curVertEnd
		}
	}
	if m.bones != nil {
		m.bones.MarkBound()
	}
}

// snapshotBones keeps the bind group and dynamic offset of m's latest upload into its bone texture.
func (m *InstancedSkinnedMesh) snapshotBones() {
	m.curBoneBG = m.bones.BindGroup()
	m.curBoneDynOff = m.bones.DynamicOffset()
	m.curBoneFrame = m.bones.frameSeq
	m.hasBoneSnap = true
}

// refreshSharedBones uploads the poses of m, which shares its bone texture ([NewInstancedSkinnedMeshShared]), again when the texture began a frame since m's last upload, since another mesh's update may since have reused that upload's slot and rows or its bind group was closed.
func (m *InstancedSkinnedMesh) refreshSharedBones() {
	if m.ownsBones || m.useSharedBone || !m.hasBoneSnap {
		return
	}
	if m.curBoneFrame == m.bones.frameSeq && m.curBoneBG != nil && m.curBoneBG.Valid() {
		return
	}
	if err := m.bones.updatePackedValidated(m.dev, m.jointCount, m.packedMats); err != nil {
		m.hasBoneSnap = false
		return
	}
	m.snapshotBones()
}

// Bind binds m's packed [GPUBoneTexture] at group and reserves the active instance vertex and bone ring slices for the current encoder. When multiple crowds share one [GPUBoneTexture] in the same encoder, Bind uses the bind group and dynamic offset snapshotted by m's own Update, uploading m's poses again when the shared texture began a frame since.
func (m *InstancedSkinnedMesh) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !m.Valid() {
		return
	}
	m.refreshSharedBones()
	m.reserveRingForDraw()
	if !m.useSharedBone && m.hasBoneSnap && m.curBoneBG != nil && m.curBoneBG.Valid() {
		pass.SetBindGroup(group, m.curBoneBG, m.curBoneDynOff)
		return
	}
	m.bones.Bind(pass, group)
}

// Draw binds m's packed [GPUBoneTexture] at group, binds the immutable base mesh at slot 0 and the per-instance buffer at slot 1, and issues ONE instanced draw call for all active instances.
func (m *InstancedSkinnedMesh) Draw(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !m.Valid() || m.instanceCount == 0 {
		return
	}
	m.Bind(pass, group)
	m.drawGeometry(pass)
}

// DrawWithGroup binds the immutable base mesh at slot 0 and the per-instance buffer at slot 1 and issues ONE instanced draw call when the caller has already bound a composite draw group (such as [GPUScalableSkinDraw] at [PBRDrawGroup]).
func (m *InstancedSkinnedMesh) DrawWithGroup(pass *gpu.RenderPass) {
	if pass == nil || !m.Valid() || m.instanceCount == 0 {
		return
	}
	m.reserveRingForDraw()
	m.drawGeometry(pass)
}

func (m *InstancedSkinnedMesh) drawGeometry(pass *gpu.RenderPass) {
	m.mesh.Bind(pass)
	pass.SetVertexBuffer(1, m.vBuf, m.curVertOff)
	if m.mesh.Indexed() {
		pass.DrawIndexedInstanced(m.mesh.IndexCount(), m.instanceCount, 0, 0, 0)
		return
	}
	pass.DrawInstanced(m.mesh.VertexCount(), m.instanceCount, 0, 0)
}

// Mesh returns the immutable base [GPUFullSkinnedMesh].
func (m *InstancedSkinnedMesh) Mesh() *GPUFullSkinnedMesh {
	if m == nil {
		return nil
	}
	return m.mesh
}

// BoneTexture returns the packed [GPUBoneTexture].
func (m *InstancedSkinnedMesh) BoneTexture() *GPUBoneTexture {
	if m == nil {
		return nil
	}
	return m.bones
}

// Layout returns the underlying bone texture bind group layout.
func (m *InstancedSkinnedMesh) Layout() *gpu.BindGroupLayout {
	if m == nil || m.bones == nil {
		return nil
	}
	return m.bones.Layout()
}

// BindGroup returns the active bone texture bind group for m's latest uploaded pose slice.
func (m *InstancedSkinnedMesh) BindGroup() *gpu.BindGroup {
	if m == nil || m.bones == nil {
		return nil
	}
	if !m.useSharedBone && m.hasBoneSnap && m.curBoneBG != nil && m.curBoneBG.Valid() {
		return m.curBoneBG
	}
	return m.bones.BindGroup()
}

// DynamicOffset returns the bone texture dynamic uniform offset for m's latest uploaded pose slice.
func (m *InstancedSkinnedMesh) DynamicOffset() uint32 {
	if m == nil || m.bones == nil {
		return 0
	}
	if !m.useSharedBone && m.hasBoneSnap && m.curBoneBG != nil && m.curBoneBG.Valid() {
		return m.curBoneDynOff
	}
	return m.bones.DynamicOffset()
}

// InstanceCount returns the number of active instances uploaded by the latest Update.
func (m *InstancedSkinnedMesh) InstanceCount() uint32 {
	if m == nil {
		return 0
	}
	return m.instanceCount
}

// JointCount returns the per-instance joint count of the latest pose set.
func (m *InstancedSkinnedMesh) JointCount() int {
	if m == nil {
		return 0
	}
	return m.jointCount
}

// ByteSize returns total GPU memory owned by m.
func (m *InstancedSkinnedMesh) ByteSize() uint64 {
	if m == nil || m.closed {
		return 0
	}
	var total uint64
	if m.ownsMesh && m.mesh != nil {
		total += m.mesh.ByteSize()
	}
	if m.ownsBones && m.bones != nil {
		total += m.bones.ByteSize()
	}
	if m.vBuf != nil {
		total += m.vBuf.Size()
	}
	return total
}

// Valid reports whether m and its referenced mesh and bone texture are live.
func (m *InstancedSkinnedMesh) Valid() bool {
	if m == nil || m.closed {
		return false
	}
	return m.mesh != nil && m.mesh.Valid() &&
		m.bones != nil && m.bones.Valid() &&
		m.vBuf != nil && m.vBuf.Valid()
}

// Close releases all GPU resources owned by m and untracks [Resources] entries immediately. Safe to call more than once.
func (m *InstancedSkinnedMesh) Close() error {
	if m == nil || m.closed {
		return nil
	}
	m.closed = true
	m.instanceCount = 0
	m.curBoneBG = nil
	m.curBoneDynOff = 0
	m.hasBoneSnap = false
	var err error
	err = errors.Join(err, m.flushRetired())
	untrackGPUResource(m.vTrackID)
	m.vTrackID = 0
	if m.vBuf != nil {
		err = errors.Join(err, m.vBuf.Close())
		m.vBuf = nil
	}
	disposeScope(m.vScope)
	m.vScope = nil

	if m.ownsBones && m.bones != nil {
		err = errors.Join(err, m.bones.Close())
		m.bones = nil
	}
	if m.ownsMesh && m.mesh != nil {
		err = errors.Join(err, m.mesh.Close())
		m.mesh = nil
	}
	disposeScope(m.baseScope)
	m.baseScope = nil
	return err
}

func resizeColors(s []core.Color, n int) []core.Color {
	if cap(s) < n {
		return make([]core.Color, n)
	}
	return s[:n]
}

func resizeUint32(s []uint32, n int) []uint32 {
	if cap(s) < n {
		return make([]uint32, n)
	}
	return s[:n]
}

// NewInstancedSkinnedMeshPipeline compiles [InstancedSkinnedMeshWGSL] for single-draw-call unlit GPU-skinned crowds using [FullSkinnedVertexLayout] (slot 0) and [SkinnedInstanceLayout] (slot 1), camLayout at [CameraGroup] (0), and boneLayout at [SkinGroup] (1).
func NewInstancedSkinnedMeshPipeline(cx *core.Scope, dev *gpu.Device, camLayout, boneLayout *gpu.BindGroupLayout, opts ScalableSkinPipelineOptions) (*gpu.Pipeline, error) {
	return buildScalableSkinColorPipeline(cx, dev, InstancedSkinnedMeshWGSL, "render3d.instanced_skinned_mesh",
		[]*gpu.BindGroupLayout{camLayout, boneLayout},
		[]gpu.VertexBufferLayout{FullSkinnedVertexLayout(), SkinnedInstanceLayout()}, opts)
}

// NewLitPBRInstancedSkinnedPipeline compiles [LitPBRInstancedSkinnedWGSL] (or its linear variant when opts.LinearOutput is set or the resolved color format is sRGB so hardware sRGB encoding does not double-gamma) for single-draw-call Lit PBR + Shadow + Fog + IBL + normal-map tangent + vertex-color instanced skinned crowds.
func NewLitPBRInstancedSkinnedPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, skinDrawLayout, skinEnvLayout *gpu.BindGroupLayout, opts ScalableSkinPipelineOptions) (*gpu.Pipeline, error) {
	colorFmt := resolveScalableSkinColorFormat(dev, opts.ColorFormat)
	opts.ColorFormat = colorFmt
	src := LitPBRInstancedSkinnedWGSL
	if opts.LinearOutput || colorFmt.IsSRGB() {
		src = litPBRInstancedSkinnedLinearWGSL
	}
	return buildScalableSkinColorPipeline(cx, dev, src, "render3d.lit_pbr_instanced_skinned",
		[]*gpu.BindGroupLayout{camLayout, lightLayout, skinDrawLayout, skinEnvLayout},
		[]gpu.VertexBufferLayout{FullSkinnedVertexLayout(), SkinnedInstanceLayout()}, opts)
}

// NewInstancedSkinnedShadowPipeline compiles [InstancedSkinnedShadowDepthWGSL] for depth-only directional shadow passes of [InstancedSkinnedMesh] crowds in a single instanced draw call.
func NewInstancedSkinnedShadowPipeline(cx *core.Scope, dev *gpu.Device, casterLayout, boneLayout *gpu.BindGroupLayout, opts ScalableSkinShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildScalableSkinShadowPipeline(cx, dev, InstancedSkinnedShadowDepthWGSL, "render3d.instanced_skinned_shadow",
		[]*gpu.BindGroupLayout{casterLayout, boneLayout},
		[]gpu.VertexBufferLayout{
			scalableSkinShadowVertexLayout(true),
			{
				Stride:   SkinnedInstanceStride,
				StepMode: gpu.StepInstance,
				Attributes: []gpu.VertexAttribute{
					{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset, Location: SkinnedInstanceModelLocation},
					{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset + 16, Location: SkinnedInstanceModelLocation + 1},
					{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset + 32, Location: SkinnedInstanceModelLocation + 2},
					{Format: gpu.VertexFloat32x4, Offset: SkinnedInstanceModelOffset + 48, Location: SkinnedInstanceModelLocation + 3},
					{Format: gpu.VertexUint32x4, Offset: SkinnedInstanceBoneMetaOffset, Location: SkinnedInstanceBoneMetaLocation},
				},
			},
		}, opts)
}

// DrawInstancedSkinnedCaster records an [InstancedSkinnedMesh] batch as directional shadow casters in ONE instanced draw call inside an active [DirectionalShadowMap.BeginShadowPass] render pass using pipe (created via [NewInstancedSkinnedShadowPipeline]).
func (s *DirectionalShadowMap) DrawInstancedSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, inst *InstancedSkinnedMesh, model math3d.Mat4) bool {
	if s == nil || pass == nil || s.passDev == nil || !s.Valid() || pipe == nil || !pipe.Valid() || !inst.Valid() || inst.InstanceCount() == 0 {
		return false
	}
	if s.casterSlot >= s.maxCasters {
		return false
	}
	if pipe != s.curPipe {
		pass.SetPipeline(pipe)
		s.curPipe = pipe
	}
	offset := uint64(s.casterSlot) * s.casterAlign
	s.casterSlot++
	mvp := s.uniforms.LightViewProj.Mul(model)
	putMat4(s.casterScratch[:], &mvp)
	s.passDev.WriteBuffer(s.casterBuf, offset, s.casterScratch[:])
	pass.SetBindGroup(0, s.casterBG, uint32(offset))
	inst.Draw(pass, SkinGroup)
	return true
}
