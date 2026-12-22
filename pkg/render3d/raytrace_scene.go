package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrRayQueryUnsupported is returned (directly or wrapped) by ray-tracing
// constructors and build helpers when the active [gpu.Device] does not support
// acceleration structures and WGSL ray queries. Callers should inspect it with
// [errors.Is] (or check [SupportsRayTracing] beforehand) and fall back to
// raster shadow maps, [SSRPass], and [SSAOPass].
var ErrRayQueryUnsupported = errors.New("render3d: ray query unsupported on device")

// ErrInvalidRayTracing is wrapped by validation and lifecycle errors returned
// by [RayTracingScene], [RTShadowPass], [RTReflectionPass], [RTAOPass],
// [SVGFDenoiser], and [RayTracingPipeline].
var ErrInvalidRayTracing = errors.New("render3d: invalid ray tracing configuration")

const (
	rayTraceResourceOwner = "raytrace"

	// MaxRTCustomIndex is the maximum 24-bit custom index supported by
	// [gpu.TLASInstance.CustomIndex].
	MaxRTCustomIndex uint32 = 0x00FFFFFF

	// RTInstanceMaskAll makes an instance visible to all 8-bit ray cull masks.
	RTInstanceMaskAll uint8 = 0xFF

	rtDefaultMaxInstances uint32 = 64

	// GPU storage struct strides (std430).
	rtInstanceMetaStride = 80 // 4 x vec4<f32> + 1 x vec4<u32>
	rtVertexStride       = 32 // 8 x f32: pos(3), normal(3), uv(2)
	rtIndexStride        = 4  // 1 x u32

	// Bitflags stored in RTInstanceMeta.geo_info.z.
	rtInstFlagAlphaMask   uint32 = 1 << 0
	rtInstFlagDoubleSided uint32 = 1 << 1
	rtInstFlagHasAlphaMap uint32 = 1 << 2
	rtInstFlagHasGeo      uint32 = 1 << 3
	rtInstFlagNoShadow    uint32 = 1 << 4
	rtInstFlagShadowOnly  uint32 = 1 << 5
	rtInstFlagIndexed     uint32 = 1 << 6

	// Default byte estimate per triangle/instance for BLAS/TLAS memory tracking
	// in render3d.Resources(), since NSGo's gpu.BLAS / gpu.TLAS handles do not
	// expose driver-internal BVH allocation bytes directly.
	rtEstimatedBytesPerBLASTriangle uint64 = 64
	rtEstimatedBytesPerBLASOverhead uint64 = 256
	rtEstimatedBytesPerTLASInstance uint64 = 128
	rtEstimatedBytesPerTLASOverhead uint64 = 256
)

// RayTracingBackend classifies which execution path is active for a device.
type RayTracingBackend uint8

const (
	// RayTracingBackendRasterFallback indicates the device lacks RayQuery (or
	// compute/storage textures required by RT passes) and callers should run
	// raster CSM/SSR/SSAO passes instead.
	RayTracingBackendRasterFallback RayTracingBackend = iota
	// RayTracingBackendSoftwareRayQuery indicates NSGo's software BVH RayQuery
	// backend is active (headless/nsgotest or software GPU).
	RayTracingBackendSoftwareRayQuery
	// RayTracingBackendHardwareRayQuery indicates dedicated hardware RayQuery
	// acceleration (Metal/Vulkan/D3D12) is active.
	RayTracingBackendHardwareRayQuery
)

// String returns a human-readable identifier for b.
func (b RayTracingBackend) String() string {
	switch b {
	case RayTracingBackendRasterFallback:
		return "raster_fallback"
	case RayTracingBackendSoftwareRayQuery:
		return "software_ray_query"
	case RayTracingBackendHardwareRayQuery:
		return "hardware_ray_query"
	default:
		return "unknown"
	}
}

// SupportsRayTracing reports whether dev supports both acceleration-structure
// ray queries ([gpu.Device.SupportsRayQuery]) and the compute/storage-texture
// capabilities needed by [RTShadowPass], [RTReflectionPass], and [RTAOPass].
func SupportsRayTracing(dev *gpu.Device) bool {
	if dev == nil {
		return false
	}
	return dev.SupportsRayQuery() && dev.SupportsCompute() && dev.Features().StorageTextures
}

// SupportsHardwareRayTracing reports whether dev supports dedicated hardware
// ray-query traversal in addition to [SupportsRayTracing].
func SupportsHardwareRayTracing(dev *gpu.Device) bool {
	return SupportsRayTracing(dev) && dev.SupportsHardwareRayQuery()
}

// SelectRayTracingBackend returns the recommended [RayTracingBackend] for dev.
func SelectRayTracingBackend(dev *gpu.Device) RayTracingBackend {
	if !SupportsRayTracing(dev) {
		return RayTracingBackendRasterFallback
	}
	if dev.SupportsHardwareRayQuery() {
		return RayTracingBackendHardwareRayQuery
	}
	return RayTracingBackendSoftwareRayQuery
}

// RTLayerMaskToRayMask maps a 32-bit render3d/scene3d layer or shadow mask into
// the 8-bit visibility mask used by [gpu.TLASInstance.Mask] and WGSL RayDesc.
// A zero mask (or [scene3d.LayerAll]) maps to [RTInstanceMaskAll] (0xFF); layers
// with only bits above bit 7 set map to bit 7 (0x80) so they remain traceable.
func RTLayerMaskToRayMask(layerMask uint32) uint8 {
	if layerMask == 0 || layerMask == scene3d.LayerAll {
		return RTInstanceMaskAll
	}
	low := uint8(layerMask & 0xFF)
	if low == 0 {
		return 0x80
	}
	return low
}

// rtRunInScope executes fn with sc as the active NSGo scope owner when sc is
// non-nil, ensuring Scope.Child, Scope.Cleanup, dev.Create*, and
// trackGPUResource attach to sc rather than an enclosing reactive core.Effect.
func rtRunInScope(sc *core.Scope, fn func()) {
	if sc == nil {
		fn()
		return
	}
	sc.Run(fn)
}

func rtOwnedChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

func rtAlignUp(v, align uint64) uint64 {
	if align <= 1 {
		return v
	}
	rem := v % align
	if rem == 0 {
		return v
	}
	return v + (align - rem)
}

func rtMat4ToTLAS3x4(m math3d.Mat4) [3][4]float32 {
	return [3][4]float32{
		{m[0], m[4], m[8], m[12]},
		{m[1], m[5], m[9], m[13]},
		{m[2], m[6], m[10], m[14]},
	}
}

func rtIsZeroMat4(m math3d.Mat4) bool {
	for _, v := range m {
		if v != 0 {
			return false
		}
	}
	return true
}

func rtNextPow2(n uint32) uint32 {
	if n <= 1 {
		return 1
	}
	v := n - 1
	v |= v >> 1
	v |= v >> 2
	v |= v >> 4
	v |= v >> 8
	v |= v >> 16
	return v + 1
}

// rtAccelTarget is implemented by both [*gpu.Encoder] and [*gpu.Frame].
type rtAccelTarget interface {
	BuildBLAS(blas *gpu.BLAS) error
	RefitBLAS(blas *gpu.BLAS) error
	BuildTLAS(tlas *gpu.TLAS, instances []gpu.TLASInstance) error
	RefitTLAS(tlas *gpu.TLAS, instances []gpu.TLASInstance) error
}

// rtComputeTarget is implemented by both [*gpu.Encoder] and [*gpu.Frame].
type rtComputeTarget interface {
	BeginComputePass() *gpu.ComputePass
}

// RTBLASHandle identifies a bottom-level acceleration structure cached inside a
// [RayTracingScene]. Zero is an invalid handle.
type RTBLASHandle uint32

// RTInstanceID identifies a placed TLAS instance inside a [RayTracingScene].
// Zero is an invalid ID.
type RTInstanceID uint32

// RTAlphaMask stores a 2D single-channel linear alpha mask (values in [0, 255])
// packed into [RayTracingScene]'s shared alpha atlas for WGSL
// rayQueryGetCandidateIntersection cutout confirmation.
type RTAlphaMask struct {
	Width  uint32
	Height uint32
	Alpha  []uint8
}

// Valid reports whether m has positive dimensions and at least Width*Height
// alpha samples.
func (m *RTAlphaMask) Valid() bool {
	if m == nil || m.Width == 0 || m.Height == 0 {
		return false
	}
	need := uint64(m.Width) * uint64(m.Height)
	return uint64(len(m.Alpha)) >= need
}

// RTAlphaMaskFromRGBA extracts the alpha channel (byte index 3 of every 4-byte
// pixel) from a tightly packed RGBA8 buffer.
func RTAlphaMaskFromRGBA(width, height uint32, rgba []byte) *RTAlphaMask {
	if width == 0 || height == 0 {
		return nil
	}
	n := uint64(width) * uint64(height)
	if uint64(len(rgba)) < n*4 {
		return nil
	}
	alpha := make([]uint8, n)
	for i := range n {
		alpha[i] = rgba[i*4+3]
	}
	return &RTAlphaMask{Width: width, Height: height, Alpha: alpha}
}

// RTAlphaMaskFromImage extracts a 2D linear alpha mask from any [image.Image].
func RTAlphaMaskFromImage(img image.Image) *RTAlphaMask {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	alpha := make([]uint8, w*h)
	for y := range h {
		for x := range w {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			alpha[y*w+x] = uint8(a >> 8)
		}
	}
	return &RTAlphaMask{Width: uint32(w), Height: uint32(h), Alpha: alpha}
}

// RTMaterialMeta describes surface shading and cutout metadata stored per TLAS
// instance (indexed via the 24-bit [gpu.TLASInstance.CustomIndex]).
type RTMaterialMeta struct {
	// BaseColor is the linear RGBA base color. An all-zero value defaults to
	// opaque white (1, 1, 1, 1).
	BaseColor [4]float32
	// Emissive is the linear RGB self-emission radiance.
	Emissive [3]float32
	// Metallic is the glTF metallic factor in [0, 1].
	Metallic float32
	// Roughness is the perceptual roughness in [0, 1]. Values <= 0 clamp to
	// 0.04 in shading.
	Roughness float32
	// AlphaMode selects AlphaOpaque, AlphaMask (cutout tested in
	// rayQueryGetCandidateIntersection), or AlphaBlend.
	AlphaMode AlphaMode
	// AlphaCutoff is the cutout threshold for AlphaMask (defaults to 0.5 when
	// <= 0 unless HasAlphaCutoff is true, preserving explicit 0 cutoffs).
	AlphaCutoff float32
	// HasAlphaCutoff indicates AlphaCutoff was explicitly provided (including
	// explicit 0.0) and should not be replaced with the 0.5 default.
	HasAlphaCutoff bool
	// DoubleSided disables back-face culling for the instance.
	DoubleSided bool
	// AlphaMask optionally supplies a 2D cutout alpha mask sampled at the hit
	// triangle's interpolated UV when AlphaMode is [AlphaMask].
	AlphaMask *RTAlphaMask
}

// RTMaterialFromPBR builds an [RTMaterialMeta] from a [Material].
func RTMaterialFromPBR(m Material) RTMaterialMeta {
	return RTMaterialMeta{
		BaseColor:      m.BaseColorFactor,
		Emissive:       m.EmissiveFactor,
		Metallic:       m.MetallicFactor,
		Roughness:      m.RoughnessFactor,
		AlphaMode:      m.AlphaMode,
		AlphaCutoff:    m.AlphaCutoff,
		HasAlphaCutoff: true,
		DoubleSided:    m.DoubleSided,
	}
}

func normalizeRTMaterial(m RTMaterialMeta) RTMaterialMeta {
	if m.BaseColor == ([4]float32{}) {
		m.BaseColor = [4]float32{1, 1, 1, 1}
	}
	for i := range 4 {
		if !finite(m.BaseColor[i]) || m.BaseColor[i] < 0 {
			m.BaseColor[i] = 0
		}
	}
	if m.BaseColor[3] > 1 {
		m.BaseColor[3] = 1
	}
	for i := range 3 {
		if !finite(m.Emissive[i]) || m.Emissive[i] < 0 {
			m.Emissive[i] = 0
		}
	}
	if !finite(m.Metallic) {
		m.Metallic = 0
	}
	m.Metallic = clamp01(m.Metallic)
	if !finite(m.Roughness) {
		m.Roughness = 0.5
	}
	m.Roughness = clamp01(m.Roughness)
	if !validAlphaMode(m.AlphaMode) {
		m.AlphaMode = AlphaOpaque
	}
	if m.AlphaMode == AlphaMask {
		if !finite(m.AlphaCutoff) || m.AlphaCutoff < 0 || (!m.HasAlphaCutoff && m.AlphaCutoff == 0) {
			m.AlphaCutoff = 0.5
		} else if m.AlphaCutoff > 1 {
			m.AlphaCutoff = 1
		}
		m.HasAlphaCutoff = true
	} else {
		m.AlphaCutoff = 0
		m.HasAlphaCutoff = false
	}
	return m
}

func rtMaterialEqual(a, b RTMaterialMeta) bool {
	return a.BaseColor == b.BaseColor &&
		a.Emissive == b.Emissive &&
		a.Metallic == b.Metallic &&
		a.Roughness == b.Roughness &&
		a.AlphaMode == b.AlphaMode &&
		a.AlphaCutoff == b.AlphaCutoff &&
		a.DoubleSided == b.DoubleSided &&
		a.AlphaMask == b.AlphaMask
}

// RTBLASOptions configures [RayTracingScene.RegisterMesh] and
// [RayTracingScene.RegisterGPUMesh].
type RTBLASOptions struct {
	// Label names the BLAS and any owned buffers in GPU capture tools and
	// render3d.Resources().
	Label string
	// Dynamic builds the BLAS with [gpu.AccelBuildAllowUpdate] and
	// [gpu.AccelBuildPreferFastBuild] so skinned or morphed vertices can be
	// updated in place via [RayTracingScene.UpdateBLASMesh] or
	// [RayTracingScene.MarkBLASDirty] and refitted with [gpu.Encoder.RefitBLAS].
	// Static meshes default to [gpu.AccelBuildPreferFastTrace].
	Dynamic bool
	// NonOpaque leaves [gpu.AccelGeometryOpaque] unset on the BLAS geometry.
	// Note that individual TLAS instances can still force opaque or non-opaque
	// behavior regardless of this flag.
	NonOpaque bool
}

// RTInstanceDesc describes one placed instance in a [RayTracingScene].
type RTInstanceDesc struct {
	// BLAS is the handle returned by [RayTracingScene.RegisterMesh] or
	// [RayTracingScene.RegisterGPUMesh].
	BLAS RTBLASHandle
	// Transform is the object-to-world matrix. An all-zero matrix defaults to
	// [math3d.Mat4Identity]. Non-uniform and mirrored transforms are supported.
	Transform math3d.Mat4
	// Material holds the surface albedo, emissive, metallic/roughness, and
	// AlphaMask cutout parameters indexed by this instance's 24-bit CustomIndex.
	Material RTMaterialMeta
	// Layer is the optional 32-bit render layer bitmask used to derive Mask
	// when Mask is zero.
	Layer uint32
	// Mask is the explicit 8-bit TLAS visibility mask. When zero, it is derived
	// from Layer via [RTLayerMaskToRayMask] (defaulting to [RTInstanceMaskAll]).
	Mask uint8
	// ShadowMode controls shadow participation ([ShadowOn], [ShadowOff],
	// [ShadowDoubleSided], [ShadowOnly]).
	ShadowMode ShadowMode
	// CustomTag is an optional user-defined uint32 stored inside the per-instance
	// GPU metadata table alongside the automatically assigned 24-bit CustomIndex.
	CustomTag uint32
}

// RayTracingSceneOptions configures [NewRayTracingScene].
type RayTracingSceneOptions struct {
	// Label prefixes debug labels on GPU resources and render3d.Resources()
	// entries. Defaults to "raytrace".
	Label string
	// MaxInstances sets the initial TLAS instance capacity (defaults to 64 and
	// grows automatically as needed).
	MaxInstances uint32
	// DisableTLASRefit builds the TLAS without [gpu.AccelBuildAllowUpdate],
	// forcing full TLAS rebuilds instead of in-place refits.
	DisableTLASRefit bool
	// PreferFastTrace prefers traversal quality over build speed on the TLAS.
	PreferFastTrace bool
	// Retained opts owned GPU buffers and textures into automatic restoration
	// across device loss where supported.
	Retained bool
}

type rtBLASRecord struct {
	handle      RTBLASHandle
	label       string
	scope       *core.Scope // owns blas + ownedVB + trackIDs
	ibScope     *core.Scope // owns immutable ownedIB + ibTrackID
	blas        *gpu.BLAS
	dynamic     bool
	nonOpaque   bool
	built       bool
	dirty       bool
	usedInFrame bool
	ownedVB     *gpu.Buffer
	ownedIB     *gpu.Buffer
	ibTrackID   uint64
	indexFormat gpu.IndexFormat
	gpuMesh     *GPUMesh
	vertexCount uint32
	indexCount  uint32
	triCount    uint32
	indexed     bool
	// Offsets into RayTracingScene's shared CPU/GPU geometry metadata tables.
	hasGeoData   bool
	vertexOffset uint32 // in RTVertex elements
	indexOffset  uint32 // in uint32 elements
	trackIDs     []uint64
}

type rtInstanceRecord struct {
	id         RTInstanceID
	blas       RTBLASHandle
	transform  math3d.Mat4
	material   RTMaterialMeta
	layer      uint32
	mask       uint8
	shadowMode ShadowMode
	customTag  uint32
	// Cached atlas rect (u0, v0, du, dv) when material.AlphaMask != nil.
	alphaRect   [4]float32
	hasAlphaMap bool
	customIndex uint32
}

type rtRetiredScope struct {
	scope    *core.Scope
	blases   []*gpu.BLAS
	tlases   []*gpu.TLAS
	buffers  []*gpu.Buffer
	textures []*gpu.Texture
	bgs      []*gpu.BindGroup
	trackIDs []uint64
}

func (r *rtRetiredScope) closeAll() {
	for _, bg := range r.bgs {
		if bg != nil {
			_ = bg.Close()
		}
	}
	for _, t := range r.tlases {
		if t != nil {
			_ = t.Close()
		}
	}
	for _, b := range r.blases {
		if b != nil {
			_ = b.Close()
		}
	}
	for _, buf := range r.buffers {
		if buf != nil {
			_ = buf.Close()
		}
	}
	for _, tex := range r.textures {
		if tex != nil {
			_ = tex.Close()
		}
	}
	for _, id := range r.trackIDs {
		untrackGPUResource(id)
	}
	if r.scope != nil {
		r.scope.Dispose()
	}
	*r = rtRetiredScope{}
}

// RayTracingScene manages cached per-mesh [gpu.BLAS] acceleration structures,
// a per-frame [gpu.TLAS] with 24-bit CustomIndex metadata and 8-bit visibility
// masks, shared geometry/material storage buffers, and an alpha-mask cutout
// atlas for WGSL RayQuery passes.
//
// All allocated GPU resources are tracked in [Resources] under the "raytrace"
// owner. Replaced resources are retired safely until [RayTracingScene.BeginFrame]
// or [RayTracingScene.Close] so multi-pass or mid-frame updates within one
// encoder never destroy in-flight GPU objects. [RayTracingScene.Build] never
// calls dev.Submit.
type RayTracingScene struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	retained    bool
	tlasFlags   gpu.AccelBuildFlags
	closed      bool
	usedInFrame bool

	// Shared layout and sampler (owned by baseScope).
	sceneLayout *gpu.BindGroupLayout
	alphaSamp   *gpu.Sampler
	fallbackTex *gpu.Texture
	baseTrack   []uint64

	// Cached BLAS entries.
	nextBLAS RTBLASHandle
	blases   map[RTBLASHandle]*rtBLASRecord

	// Active instances in deterministic insertion order.
	nextInst      RTInstanceID
	instanceOrder []RTInstanceID
	instances     map[RTInstanceID]*rtInstanceRecord

	// Packed CPU staging for shared geometry tables (normals + UVs).
	cpuVertices     []byte // rtVertexStride bytes per vertex
	cpuIndices      []byte // 4 bytes per uint32 index
	deadVertexBytes int
	deadIndexBytes  int
	// geoDirty forces a full upload of both tables (a mesh was appended or the tables were compacted). geoVertDirty lists [start, end) byte ranges of cpuVertices rewritten in place by UpdateBLASMesh, so animating one mesh uploads only its own range.
	geoDirty     bool
	geoVertDirty [][2]int

	// Active GPU resources for TLAS + metadata + geometry + alpha atlas.
	tlasScope       *core.Scope
	tlas            *gpu.TLAS
	tlasTrackID     uint64
	tlasCap         uint32
	tlasBuilt       bool
	tlasBuiltCount  int
	tlasBuiltBLASes []RTBLASHandle
	tlasNeedRebuild bool
	tlasDirty       bool

	instBufScope *core.Scope
	instBuf      *gpu.Buffer
	instBufTrack uint64
	instBufDirty bool

	geoBufScope *core.Scope
	vbBuf       *gpu.Buffer
	vbBufTrack  uint64
	ibBuf       *gpu.Buffer
	ibBufTrack  uint64

	alphaScope        *core.Scope
	alphaAtlas        *gpu.Texture
	alphaTrack        uint64
	alphaDirty        bool
	alphaAtlasW       uint32
	alphaAtlasH       uint32
	alphaAtlasRaw     []byte
	alphaRebuildCount uint64

	bgScope *core.Scope
	sceneBG *gpu.BindGroup
	bgDirty bool

	// Reusable scratch slices to keep steady-state Build zero-allocation.
	scratchTLASInsts []gpu.TLASInstance
	scratchInstBytes []byte

	// Telemetry for the most recent Build call.
	lastBLASBuilds int
	lastBLASRefits int
	lastTLASBuilt  bool
	lastTLASRefit  bool

	retired []rtRetiredScope
}

// NewRayTracingScene creates a [RayTracingScene] on dev scoped to cx.
// Returns an error wrapping [ErrRayQueryUnsupported] if dev does not support
// ray queries ([gpu.Device.SupportsRayQuery]).
func NewRayTracingScene(cx *core.Scope, dev *gpu.Device, opts RayTracingSceneOptions) (*RayTracingScene, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrInvalidRayTracing)
	}
	if !dev.SupportsRayQuery() {
		return nil, fmt.Errorf("%w: device does not support acceleration structures and ray queries", ErrRayQueryUnsupported)
	}
	label := opts.Label
	if label == "" {
		label = "raytrace"
	}
	maxInst := opts.MaxInstances
	if maxInst == 0 {
		maxInst = rtDefaultMaxInstances
	}
	if lim := dev.Limits().MaxTLASInstances; lim > 0 && maxInst > lim {
		maxInst = lim
	}
	var tlasFlags gpu.AccelBuildFlags
	if !opts.DisableTLASRefit {
		tlasFlags |= gpu.AccelBuildAllowUpdate
	}
	if opts.PreferFastTrace {
		tlasFlags |= gpu.AccelBuildPreferFastTrace
	} else {
		tlasFlags |= gpu.AccelBuildPreferFastBuild
	}

	s := &RayTracingScene{
		cx:              cx,
		dev:             dev,
		label:           label,
		retained:        opts.Retained,
		tlasFlags:       tlasFlags,
		tlasCap:         maxInst,
		blases:          make(map[RTBLASHandle]*rtBLASRecord, 16),
		instances:       make(map[RTInstanceID]*rtInstanceRecord, maxInst),
		tlasNeedRebuild: true,
		tlasDirty:       true,
		instBufDirty:    true,
		geoDirty:        true,
		bgDirty:         true,
	}

	var initErr error
	s.baseScope = rtOwnedChildScope(cx)
	rtRunInScope(s.baseScope, func() {
		s.sceneLayout, initErr = dev.CreateBindGroupLayoutDesc(s.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".scene_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute | gpu.StageFragment, Type: gpu.BindingAccelerationStructure},
				{Binding: 1, Visibility: gpu.StageCompute | gpu.StageFragment, Type: gpu.BindingStorageRead},
				{Binding: 2, Visibility: gpu.StageCompute | gpu.StageFragment, Type: gpu.BindingStorageRead},
				{Binding: 3, Visibility: gpu.StageCompute | gpu.StageFragment, Type: gpu.BindingStorageRead},
				{Binding: 4, Visibility: gpu.StageCompute | gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageCompute | gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if initErr != nil {
			return
		}
		s.alphaSamp, initErr = dev.CreateSampler(s.baseScope, gpu.SamplerDesc{
			Label:     label + ".alpha_sampler",
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			AddressW:  gpu.AddressClampToEdge,
			MinFilter: gpu.FilterLinear,
			MagFilter: gpu.FilterLinear,
		})
		if initErr != nil {
			return
		}
		s.fallbackTex, initErr = dev.CreateTexture(s.baseScope, gpu.TextureDesc{
			Label:    label + ".alpha_fallback",
			Width:    1,
			Height:   1,
			Format:   gpu.FormatRGBA8Unorm,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: opts.Retained,
		})
		if initErr != nil {
			return
		}
		dev.WriteTextureMip(s.fallbackTex, 0, 0, []byte{255, 255, 255, 255}, 4)
		s.baseTrack = append(s.baseTrack, trackGPUResource(s.baseScope, GPUResource{
			Label:  label + ".alpha_fallback",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  rayTraceResourceOwner,
		}))
		if s.baseScope != nil {
			s.baseScope.Cleanup(func() {
				s.closeInternal(true)
			})
		}
	})
	if initErr != nil {
		_ = s.Close()
		return nil, initErr
	}

	if err := s.allocTLAS(maxInst); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.ensureGeoBuffers(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.ensureInstanceBuffer(1); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// Valid reports whether s is open and its GPU device is live.
func (s *RayTracingScene) Valid() bool {
	return s != nil && !s.closed && s.dev != nil && s.tlas != nil && s.tlas.Valid()
}

// BindGroupLayout returns the @group(0) bind group layout consumed by
// [RTShadowPass], [RTReflectionPass], and [RTAOPass].
func (s *RayTracingScene) BindGroupLayout() *gpu.BindGroupLayout {
	if s == nil {
		return nil
	}
	return s.sceneLayout
}

// BindGroup returns the current @group(0) bind group binding TLAS, instance
// metadata, vertex/index storage buffers, and the alpha cutout atlas.
// Call [RayTracingScene.Build] before reading BindGroup.
func (s *RayTracingScene) BindGroup() *gpu.BindGroup {
	if s == nil {
		return nil
	}
	return s.sceneBG
}

// TLAS returns the current top-level acceleration structure handle.
func (s *RayTracingScene) TLAS() *gpu.TLAS {
	if s == nil {
		return nil
	}
	return s.tlas
}

// BLASCount returns the number of registered BLAS entries.
func (s *RayTracingScene) BLASCount() int {
	if s == nil {
		return 0
	}
	return len(s.blases)
}

// InstanceCount returns the number of active TLAS instances.
func (s *RayTracingScene) InstanceCount() int {
	if s == nil {
		return 0
	}
	return len(s.instanceOrder)
}

// InstanceCustomIndex returns the 24-bit TLAS CustomIndex assigned to id after
// [RayTracingScene.Build], along with whether id exists.
func (s *RayTracingScene) InstanceCustomIndex(id RTInstanceID) (uint32, bool) {
	if s == nil {
		return 0, false
	}
	rec, ok := s.instances[id]
	if !ok {
		return 0, false
	}
	return rec.customIndex, true
}

// LastBLASBuildCount returns how many BLASes were freshly built during the most
// recent [RayTracingScene.Build] call.
func (s *RayTracingScene) LastBLASBuildCount() int {
	if s == nil {
		return 0
	}
	return s.lastBLASBuilds
}

// LastBLASRefitCount returns how many dynamic BLASes were refitted in place
// during the most recent [RayTracingScene.Build] call.
func (s *RayTracingScene) LastBLASRefitCount() int {
	if s == nil {
		return 0
	}
	return s.lastBLASRefits
}

// LastTLASBuilt reports whether the most recent [RayTracingScene.Build]
// performed a full BuildTLAS.
func (s *RayTracingScene) LastTLASBuilt() bool {
	return s != nil && s.lastTLASBuilt
}

// LastTLASRefitted reports whether the most recent [RayTracingScene.Build]
// performed an in-place RefitTLAS.
func (s *RayTracingScene) LastTLASRefitted() bool {
	return s != nil && s.lastTLASRefit
}

// AlphaAtlasRebuildCount returns the cumulative number of times the alpha-mask
// cutout atlas was rebuilt and uploaded.
func (s *RayTracingScene) AlphaAtlasRebuildCount() uint64 {
	if s == nil {
		return 0
	}
	return s.alphaRebuildCount
}

func (s *RayTracingScene) allocTLAS(capacity uint32) error {
	if capacity == 0 {
		capacity = 1
	}
	if lim := s.dev.Limits().MaxTLASInstances; lim > 0 && capacity > lim {
		return fmt.Errorf("%w: TLAS instance count %d exceeds device limit %d", ErrInvalidRayTracing, capacity, lim)
	}
	scope := rtOwnedChildScope(s.baseScope)
	var (
		tlas    *gpu.TLAS
		trackID uint64
		err     error
	)
	rtRunInScope(scope, func() {
		tlas, err = s.dev.CreateTLAS(scope, gpu.TLASDesc{
			Label:        s.label + ".tlas",
			Flags:        s.tlasFlags,
			MaxInstances: capacity,
		})
		if err != nil {
			return
		}
		bytes := rtEstimatedBytesPerTLASOverhead + uint64(capacity)*rtEstimatedBytesPerTLASInstance
		trackID = trackGPUResource(scope, GPUResource{
			Label: s.label + ".tlas",
			Kind:  GPUResourceBuffer,
			Bytes: bytes,
			Owner: rayTraceResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(trackID)
		if tlas != nil {
			_ = tlas.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if s.tlas != nil {
		s.retired = append(s.retired, rtRetiredScope{
			scope:    s.tlasScope,
			tlases:   []*gpu.TLAS{s.tlas},
			trackIDs: []uint64{s.tlasTrackID},
		})
	}
	s.tlasScope = scope
	s.tlas = tlas
	s.tlasTrackID = trackID
	s.tlasCap = capacity
	s.tlasBuilt = false
	s.tlasBuiltCount = 0
	s.tlasBuiltBLASes = nil
	s.tlasNeedRebuild = true
	s.tlasDirty = true
	s.bgDirty = true
	return nil
}

func (s *RayTracingScene) appendCPUGeo(m Mesh) (vOff, iOff uint32, indexed bool) {
	vOff = uint32(len(s.cpuVertices) / rtVertexStride)
	iOff = uint32(len(s.cpuIndices) / rtIndexStride)
	nVerts := len(m.Positions)
	oldV := len(s.cpuVertices)
	s.cpuVertices = append(s.cpuVertices, make([]byte, nVerts*rtVertexStride)...)
	for i := range nVerts {
		off := oldV + i*rtVertexStride
		p := m.Positions[i]
		var n math3d.Vec3
		if i < len(m.Normals) {
			n = m.Normals[i]
		}
		var uv math3d.Vec2
		if i < len(m.UVs) {
			uv = m.UVs[i]
		}
		binary.LittleEndian.PutUint32(s.cpuVertices[off+0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+8:], math.Float32bits(p.Z))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+12:], math.Float32bits(n.X))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+16:], math.Float32bits(n.Y))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+20:], math.Float32bits(n.Z))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+24:], math.Float32bits(uv.X))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+28:], math.Float32bits(uv.Y))
	}
	if len(m.Indices) > 0 {
		indexed = true
		oldI := len(s.cpuIndices)
		s.cpuIndices = append(s.cpuIndices, make([]byte, len(m.Indices)*rtIndexStride)...)
		for i, idx := range m.Indices {
			binary.LittleEndian.PutUint32(s.cpuIndices[oldI+i*rtIndexStride:], idx)
		}
	}
	s.geoDirty = true
	return vOff, iOff, indexed
}

func (s *RayTracingScene) overwriteCPUGeoVertices(vOff uint32, m Mesh) {
	base := int(vOff) * rtVertexStride
	if base+len(m.Positions)*rtVertexStride > len(s.cpuVertices) {
		return
	}
	for i, p := range m.Positions {
		off := base + i*rtVertexStride
		var n math3d.Vec3
		if i < len(m.Normals) {
			n = m.Normals[i]
		}
		var uv math3d.Vec2
		if i < len(m.UVs) {
			uv = m.UVs[i]
		}
		binary.LittleEndian.PutUint32(s.cpuVertices[off+0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+8:], math.Float32bits(p.Z))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+12:], math.Float32bits(n.X))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+16:], math.Float32bits(n.Y))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+20:], math.Float32bits(n.Z))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+24:], math.Float32bits(uv.X))
		binary.LittleEndian.PutUint32(s.cpuVertices[off+28:], math.Float32bits(uv.Y))
	}
	if !s.geoDirty && len(m.Positions) > 0 {
		s.geoVertDirty = append(s.geoVertDirty, [2]int{base, base + len(m.Positions)*rtVertexStride})
	}
}

// RegisterMesh uploads m to GPU buffers owned by s, creates a cached [gpu.BLAS],
// and records its per-vertex normals and UVs in the scene geometry tables for
// reflection shading and AlphaMask cutout lookup.
func (s *RayTracingScene) RegisterMesh(m Mesh, opts RTBLASOptions) (RTBLASHandle, error) {
	if !s.Valid() {
		return 0, fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	if err := m.Validate(); err != nil {
		return 0, err
	}
	label := opts.Label
	if label == "" {
		label = fmt.Sprintf("%s.blas.%d", s.label, s.nextBLAS+1)
	}

	var buildFlags gpu.AccelBuildFlags
	if opts.Dynamic {
		buildFlags = gpu.AccelBuildAllowUpdate | gpu.AccelBuildPreferFastBuild
	} else {
		buildFlags = gpu.AccelBuildPreferFastTrace
	}
	var geomFlags gpu.AccelGeometryFlags
	if !opts.NonOpaque {
		geomFlags = gpu.AccelGeometryOpaque
	}

	vertData := m.AppendVertexData(nil)
	var idxData []byte
	var idxFmt gpu.IndexFormat
	if m.Indexed() {
		idxData = m.AppendIndexData(nil)
		idxFmt = MeshIndexFormat(m)
	}

	scope := rtOwnedChildScope(s.baseScope)
	var ibScope *core.Scope
	if len(idxData) > 0 {
		ibScope = rtOwnedChildScope(s.baseScope)
	}
	var (
		vb, ib   *gpu.Buffer
		ibTrack  uint64
		blas     *gpu.BLAS
		trackIDs []uint64
		err      error
	)
	if len(idxData) > 0 {
		rtRunInScope(ibScope, func() {
			ib, err = s.dev.CreateBuffer(ibScope, gpu.BufferDesc{
				Label:    label + ".indices",
				Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
				Data:     idxData,
				Retained: s.retained,
			})
			if err != nil {
				return
			}
			ibTrack = trackGPUResource(ibScope, GPUResource{
				Label: label + ".indices",
				Kind:  GPUResourceBuffer,
				Bytes: ib.Size(),
				Owner: rayTraceResourceOwner,
			})
		})
	}
	if err == nil {
		rtRunInScope(scope, func() {
			vb, err = s.dev.CreateBuffer(scope, gpu.BufferDesc{
				Label:    label + ".vertices",
				Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
				Data:     vertData,
				Retained: s.retained,
			})
			if err != nil {
				return
			}
			trackIDs = append(trackIDs, trackGPUResource(scope, GPUResource{
				Label: label + ".vertices",
				Kind:  GPUResourceBuffer,
				Bytes: vb.Size(),
				Owner: rayTraceResourceOwner,
			}))

			geom := gpu.BLASTriangleGeometry{
				VertexBuffer: vb,
				VertexOffset: MeshPositionOffset,
				VertexStride: MeshVertexStride,
				VertexCount:  uint32(len(m.Positions)),
				VertexFormat: gpu.VertexFloat32x3,
				Flags:        geomFlags,
			}
			if ib != nil {
				geom.IndexBuffer = ib
				geom.IndexCount = uint32(len(m.Indices))
				geom.IndexFormat = idxFmt
			}

			blas, err = s.dev.CreateBLAS(scope, gpu.BLASDesc{
				Label:      label,
				Flags:      buildFlags,
				Geometries: []gpu.BLASTriangleGeometry{geom},
			})
			if err != nil {
				return
			}
			triCount := uint64(len(m.Positions) / 3)
			if len(m.Indices) > 0 {
				triCount = uint64(len(m.Indices) / 3)
			}
			trackIDs = append(trackIDs, trackGPUResource(scope, GPUResource{
				Label: label,
				Kind:  GPUResourceBuffer,
				Bytes: rtEstimatedBytesPerBLASOverhead + triCount*rtEstimatedBytesPerBLASTriangle,
				Owner: rayTraceResourceOwner,
			}))
		})
	}
	if err != nil {
		for _, id := range trackIDs {
			untrackGPUResource(id)
		}
		untrackGPUResource(ibTrack)
		if blas != nil {
			_ = blas.Close()
		}
		if ib != nil {
			_ = ib.Close()
		}
		if vb != nil {
			_ = vb.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		if ibScope != nil {
			ibScope.Dispose()
		}
		return 0, err
	}

	vOff, iOff, indexed := s.appendCPUGeo(m)
	triCount := uint32(len(m.Positions) / 3)
	if indexed {
		triCount = uint32(len(m.Indices) / 3)
	}

	s.nextBLAS++
	h := s.nextBLAS
	s.blases[h] = &rtBLASRecord{
		handle:       h,
		label:        label,
		scope:        scope,
		ibScope:      ibScope,
		blas:         blas,
		dynamic:      opts.Dynamic,
		nonOpaque:    opts.NonOpaque,
		built:        false,
		dirty:        true,
		ownedVB:      vb,
		ownedIB:      ib,
		ibTrackID:    ibTrack,
		indexFormat:  idxFmt,
		vertexCount:  uint32(len(m.Positions)),
		indexCount:   uint32(len(m.Indices)),
		triCount:     triCount,
		indexed:      indexed,
		hasGeoData:   true,
		vertexOffset: vOff,
		indexOffset:  iOff,
		trackIDs:     trackIDs,
	}
	return h, nil
}

// RegisterGPUMesh creates a cached [gpu.BLAS] directly referencing an existing
// [GPUMesh]'s vertex and index buffers without duplicating GPU geometry memory.
// If cpuMesh is non-nil, its normals and UVs are also copied into the scene
// metadata buffers for exact reflection normals and AlphaMask cutout UVs.
func (s *RayTracingScene) RegisterGPUMesh(mesh *GPUMesh, cpuMesh *Mesh, opts RTBLASOptions) (RTBLASHandle, error) {
	if !s.Valid() {
		return 0, fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	if mesh == nil || !mesh.Valid() {
		return 0, fmt.Errorf("%w: invalid GPUMesh", ErrInvalidRayTracing)
	}
	if cpuMesh != nil {
		if err := cpuMesh.Validate(); err != nil {
			return 0, err
		}
		if uint32(len(cpuMesh.Positions)) != mesh.VertexCount() {
			return 0, fmt.Errorf("%w: cpuMesh vertex count %d does not match GPUMesh %d", ErrInvalidRayTracing, len(cpuMesh.Positions), mesh.VertexCount())
		}
		if cpuMesh.Indexed() != mesh.Indexed() || uint32(len(cpuMesh.Indices)) != mesh.IndexCount() {
			return 0, fmt.Errorf("%w: cpuMesh index topology (indexed=%v count=%d) does not match GPUMesh (indexed=%v count=%d)",
				ErrInvalidRayTracing, cpuMesh.Indexed(), len(cpuMesh.Indices), mesh.Indexed(), mesh.IndexCount())
		}
	}
	label := opts.Label
	if label == "" {
		label = fmt.Sprintf("%s.blas.%d", s.label, s.nextBLAS+1)
	}

	var buildFlags gpu.AccelBuildFlags
	if opts.Dynamic {
		buildFlags = gpu.AccelBuildAllowUpdate | gpu.AccelBuildPreferFastBuild
	} else {
		buildFlags = gpu.AccelBuildPreferFastTrace
	}
	var geomFlags gpu.AccelGeometryFlags
	if !opts.NonOpaque {
		geomFlags = gpu.AccelGeometryOpaque
	}
	geom := gpu.BLASTriangleGeometry{
		VertexBuffer: mesh.VertexBuffer(),
		VertexOffset: MeshPositionOffset,
		VertexStride: MeshVertexStride,
		VertexCount:  mesh.VertexCount(),
		VertexFormat: gpu.VertexFloat32x3,
		Flags:        geomFlags,
	}
	if mesh.Indexed() {
		geom.IndexBuffer = mesh.IndexBuffer()
		geom.IndexCount = mesh.IndexCount()
		geom.IndexFormat = mesh.IndexFormat()
	}

	scope := rtOwnedChildScope(s.baseScope)
	var (
		blas     *gpu.BLAS
		trackIDs []uint64
		err      error
	)
	rtRunInScope(scope, func() {
		blas, err = s.dev.CreateBLAS(scope, gpu.BLASDesc{
			Label:      label,
			Flags:      buildFlags,
			Geometries: []gpu.BLASTriangleGeometry{geom},
		})
		if err != nil {
			return
		}
		triCount := uint64(mesh.Triangles())
		trackIDs = append(trackIDs, trackGPUResource(scope, GPUResource{
			Label: label,
			Kind:  GPUResourceBuffer,
			Bytes: rtEstimatedBytesPerBLASOverhead + triCount*rtEstimatedBytesPerBLASTriangle,
			Owner: rayTraceResourceOwner,
		}))
	})
	if err != nil {
		for _, id := range trackIDs {
			untrackGPUResource(id)
		}
		if blas != nil {
			_ = blas.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return 0, err
	}

	var (
		hasGeo     bool
		vOff, iOff uint32
		indexed    = mesh.Indexed()
	)
	if cpuMesh != nil {
		vOff, iOff, indexed = s.appendCPUGeo(*cpuMesh)
		hasGeo = true
	}

	s.nextBLAS++
	h := s.nextBLAS
	s.blases[h] = &rtBLASRecord{
		handle:       h,
		label:        label,
		scope:        scope,
		blas:         blas,
		dynamic:      opts.Dynamic,
		nonOpaque:    opts.NonOpaque,
		built:        false,
		dirty:        true,
		indexFormat:  mesh.IndexFormat(),
		gpuMesh:      mesh,
		vertexCount:  mesh.VertexCount(),
		indexCount:   mesh.IndexCount(),
		triCount:     mesh.Triangles(),
		indexed:      indexed,
		hasGeoData:   hasGeo,
		vertexOffset: vOff,
		indexOffset:  iOff,
		trackIDs:     trackIDs,
	}
	return h, nil
}

// UpdateBLASMesh writes updated skinned or morphed vertex data into a dynamic
// BLAS registered with [RTBLASOptions.Dynamic] and schedules an in-place
// [gpu.Encoder.RefitBLAS] on the next [RayTracingScene.Build]. If called again
// within the same frame after [RayTracingScene.Build], a fresh vertex buffer
// and BLAS are allocated and the previous ones are retired until [BeginFrame]
// so earlier passes in the same encoder never read overwritten vertex data.
func (s *RayTracingScene) UpdateBLASMesh(handle RTBLASHandle, m Mesh) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	rec, ok := s.blases[handle]
	if !ok {
		return fmt.Errorf("%w: unknown BLAS handle %d", ErrInvalidRayTracing, handle)
	}
	if !rec.dynamic {
		return fmt.Errorf("%w: BLAS %d was not registered with Dynamic=true", ErrInvalidRayTracing, handle)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if uint32(len(m.Positions)) != rec.vertexCount {
		return fmt.Errorf("%w: updated mesh vertex count %d does not match BLAS count %d", ErrInvalidRayTracing, len(m.Positions), rec.vertexCount)
	}
	if m.Indexed() != rec.indexed || uint32(len(m.Indices)) != rec.indexCount {
		return fmt.Errorf("%w: updated mesh index topology (indexed=%v count=%d) does not match BLAS (indexed=%v count=%d)",
			ErrInvalidRayTracing, m.Indexed(), len(m.Indices), rec.indexed, rec.indexCount)
	}

	if s.usedInFrame || rec.usedInFrame {
		// Same-encoder update: allocate a fresh VB and BLAS (retiring the old
		// ones until BeginFrame) so frame.Ops writes cannot clobber vertices
		// needed by an earlier Build/Execute in the same encoder.
		vertData := m.AppendVertexData(nil)
		var geomFlags gpu.AccelGeometryFlags
		if !rec.nonOpaque {
			geomFlags = gpu.AccelGeometryOpaque
		}
		newScope := rtOwnedChildScope(s.baseScope)
		var (
			newVB    *gpu.Buffer
			newBLAS  *gpu.BLAS
			newTrack []uint64
			err      error
		)
		rtRunInScope(newScope, func() {
			newVB, err = s.dev.CreateBuffer(newScope, gpu.BufferDesc{
				Label:    rec.label + ".vertices",
				Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
				Data:     vertData,
				Retained: s.retained,
			})
			if err != nil {
				return
			}
			newTrack = append(newTrack, trackGPUResource(newScope, GPUResource{
				Label: rec.label + ".vertices",
				Kind:  GPUResourceBuffer,
				Bytes: newVB.Size(),
				Owner: rayTraceResourceOwner,
			}))
			geom := gpu.BLASTriangleGeometry{
				VertexBuffer: newVB,
				VertexOffset: MeshPositionOffset,
				VertexStride: MeshVertexStride,
				VertexCount:  rec.vertexCount,
				VertexFormat: gpu.VertexFloat32x3,
				Flags:        geomFlags,
			}
			if rec.indexed {
				if rec.ownedIB != nil {
					geom.IndexBuffer = rec.ownedIB
				} else if rec.gpuMesh != nil {
					geom.IndexBuffer = rec.gpuMesh.IndexBuffer()
				}
				geom.IndexCount = rec.indexCount
				geom.IndexFormat = rec.indexFormat
			}
			newBLAS, err = s.dev.CreateBLAS(newScope, gpu.BLASDesc{
				Label:      rec.label,
				Flags:      gpu.AccelBuildAllowUpdate | gpu.AccelBuildPreferFastBuild,
				Geometries: []gpu.BLASTriangleGeometry{geom},
			})
			if err != nil {
				return
			}
			newTrack = append(newTrack, trackGPUResource(newScope, GPUResource{
				Label: rec.label,
				Kind:  GPUResourceBuffer,
				Bytes: rtEstimatedBytesPerBLASOverhead + uint64(rec.triCount)*rtEstimatedBytesPerBLASTriangle,
				Owner: rayTraceResourceOwner,
			}))
		})
		if err != nil {
			for _, id := range newTrack {
				untrackGPUResource(id)
			}
			if newBLAS != nil {
				_ = newBLAS.Close()
			}
			if newVB != nil {
				_ = newVB.Close()
			}
			if newScope != nil {
				newScope.Dispose()
			}
			return err
		}
		var oldBufs []*gpu.Buffer
		if rec.ownedVB != nil {
			oldBufs = append(oldBufs, rec.ownedVB)
		}
		s.retired = append(s.retired, rtRetiredScope{
			scope:    rec.scope,
			blases:   []*gpu.BLAS{rec.blas},
			buffers:  oldBufs,
			trackIDs: rec.trackIDs,
		})
		rec.scope = newScope
		rec.ownedVB = newVB
		rec.blas = newBLAS
		rec.trackIDs = newTrack
		rec.built = false
		rec.dirty = true
		rec.usedInFrame = false
		s.tlasNeedRebuild = true
		s.tlasDirty = true
	} else {
		if rec.ownedVB != nil {
			data := m.AppendVertexData(nil)
			s.dev.WriteBuffer(rec.ownedVB, 0, data)
		} else if rec.gpuMesh != nil {
			if _, err := rec.gpuMesh.UpdateVertices(s.dev, m, nil); err != nil {
				return err
			}
		}
		rec.dirty = true
		s.tlasDirty = true
	}
	if rec.hasGeoData {
		s.overwriteCPUGeoVertices(rec.vertexOffset, m)
	}
	return nil
}

// MarkBLASDirty flags a dynamic BLAS whose backing vertex buffer was updated
// directly on the GPU (for example by a skinning or morph compute pass) so the
// next [RayTracingScene.Build] records [gpu.Encoder.RefitBLAS] and refreshes
// the TLAS.
func (s *RayTracingScene) MarkBLASDirty(handle RTBLASHandle) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	rec, ok := s.blases[handle]
	if !ok {
		return fmt.Errorf("%w: unknown BLAS handle %d", ErrInvalidRayTracing, handle)
	}
	if !rec.dynamic {
		return fmt.Errorf("%w: BLAS %d was not registered with Dynamic=true", ErrInvalidRayTracing, handle)
	}
	rec.dirty = true
	s.tlasDirty = true
	return nil
}

// RemoveBLAS removes handle from the scene (along with any instances referencing
// it) and retires its GPU BLAS and owned buffers until [RayTracingScene.BeginFrame]
// or [RayTracingScene.Close].
func (s *RayTracingScene) RemoveBLAS(handle RTBLASHandle) {
	if s == nil || s.closed {
		return
	}
	rec, ok := s.blases[handle]
	if !ok {
		return
	}
	delete(s.blases, handle)
	// Remove dependent instances so TLAS never references a retired BLAS.
	for _, id := range slices.Clone(s.instanceOrder) {
		if inst, exists := s.instances[id]; exists && inst.blas == handle {
			s.RemoveInstance(id)
		}
	}
	var bufs []*gpu.Buffer
	if rec.ownedVB != nil {
		bufs = append(bufs, rec.ownedVB)
	}
	s.retired = append(s.retired, rtRetiredScope{
		scope:    rec.scope,
		blases:   []*gpu.BLAS{rec.blas},
		buffers:  bufs,
		trackIDs: rec.trackIDs,
	})
	if rec.ownedIB != nil || rec.ibScope != nil || rec.ibTrackID != 0 {
		var ibs []*gpu.Buffer
		if rec.ownedIB != nil {
			ibs = append(ibs, rec.ownedIB)
		}
		s.retired = append(s.retired, rtRetiredScope{
			scope:    rec.ibScope,
			buffers:  ibs,
			trackIDs: []uint64{rec.ibTrackID},
		})
	}
	if rec.hasGeoData {
		s.deadVertexBytes += int(rec.vertexCount) * rtVertexStride
		s.deadIndexBytes += int(rec.indexCount) * rtIndexStride
		s.compactCPUGeoIfNeeded()
	}
	s.tlasNeedRebuild = true
	s.tlasDirty = true
}

func (s *RayTracingScene) compactCPUGeoIfNeeded() {
	if len(s.blases) == 0 {
		if len(s.cpuVertices) > 0 || len(s.cpuIndices) > 0 {
			s.cpuVertices = s.cpuVertices[:0]
			s.cpuIndices = s.cpuIndices[:0]
			s.deadVertexBytes = 0
			s.deadIndexBytes = 0
			s.geoDirty = true
		}
		return
	}
	needV := len(s.cpuVertices) > 4096 && s.deadVertexBytes*2 >= len(s.cpuVertices)
	needI := len(s.cpuIndices) > 4096 && s.deadIndexBytes*2 >= len(s.cpuIndices)
	if !needV && !needI {
		return
	}
	handles := make([]RTBLASHandle, 0, len(s.blases))
	for h := range s.blases {
		handles = append(handles, h)
	}
	slices.Sort(handles)

	newVerts := make([]byte, 0, max(len(s.cpuVertices)-s.deadVertexBytes, 0))
	newIdxs := make([]byte, 0, max(len(s.cpuIndices)-s.deadIndexBytes, 0))
	for _, h := range handles {
		rec := s.blases[h]
		if !rec.hasGeoData {
			continue
		}
		vStart := int(rec.vertexOffset) * rtVertexStride
		vEnd := vStart + int(rec.vertexCount)*rtVertexStride
		if vEnd <= len(s.cpuVertices) {
			rec.vertexOffset = uint32(len(newVerts) / rtVertexStride)
			newVerts = append(newVerts, s.cpuVertices[vStart:vEnd]...)
		}
		if rec.indexed && rec.indexCount > 0 {
			iStart := int(rec.indexOffset) * rtIndexStride
			iEnd := iStart + int(rec.indexCount)*rtIndexStride
			if iEnd <= len(s.cpuIndices) {
				rec.indexOffset = uint32(len(newIdxs) / rtIndexStride)
				newIdxs = append(newIdxs, s.cpuIndices[iStart:iEnd]...)
			}
		} else {
			rec.indexOffset = uint32(len(newIdxs) / rtIndexStride)
		}
	}
	s.cpuVertices = newVerts
	s.cpuIndices = newIdxs
	s.deadVertexBytes = 0
	s.deadIndexBytes = 0
	s.geoDirty = true
	s.geoVertDirty = s.geoVertDirty[:0]
	s.instBufDirty = true
}

// AddInstance adds a new TLAS instance referencing a registered BLAS.
func (s *RayTracingScene) AddInstance(desc RTInstanceDesc) (RTInstanceID, error) {
	if !s.Valid() {
		return 0, fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	if _, ok := s.blases[desc.BLAS]; !ok {
		return 0, fmt.Errorf("%w: unknown BLAS handle %d", ErrInvalidRayTracing, desc.BLAS)
	}
	tf := desc.Transform
	if rtIsZeroMat4(tf) {
		tf = math3d.Mat4Identity()
	}
	if !finiteMat4(tf) {
		return 0, fmt.Errorf("%w: instance transform contains non-finite value", ErrInvalidRayTracing)
	}
	mask := desc.Mask
	if mask == 0 {
		mask = RTLayerMaskToRayMask(desc.Layer)
	}
	mat := normalizeRTMaterial(desc.Material)
	s.nextInst++
	id := s.nextInst
	rec := &rtInstanceRecord{
		id:         id,
		blas:       desc.BLAS,
		transform:  tf,
		material:   mat,
		layer:      desc.Layer,
		mask:       mask,
		shadowMode: desc.ShadowMode,
		customTag:  desc.CustomTag,
	}
	s.instances[id] = rec
	s.instanceOrder = append(s.instanceOrder, id)
	if mat.AlphaMode == AlphaMask && mat.AlphaMask.Valid() {
		s.alphaDirty = true
	}
	s.tlasNeedRebuild = true
	s.tlasDirty = true
	s.instBufDirty = true
	return id, nil
}

// SetInstanceTransform updates an existing instance's world transform. When no
// instances were added or removed, the next [RayTracingScene.Build] refits the
// TLAS in place with [gpu.Encoder.RefitTLAS].
func (s *RayTracingScene) SetInstanceTransform(id RTInstanceID, transform math3d.Mat4) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	rec, ok := s.instances[id]
	if !ok {
		return fmt.Errorf("%w: unknown instance ID %d", ErrInvalidRayTracing, id)
	}
	if rtIsZeroMat4(transform) {
		transform = math3d.Mat4Identity()
	}
	if !finiteMat4(transform) {
		return fmt.Errorf("%w: instance transform contains non-finite value", ErrInvalidRayTracing)
	}
	if rec.transform != transform {
		rec.transform = transform
		s.tlasDirty = true
	}
	return nil
}

// SetInstanceMaterial updates an existing instance's shading and cutout metadata.
func (s *RayTracingScene) SetInstanceMaterial(id RTInstanceID, mat RTMaterialMeta) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	rec, ok := s.instances[id]
	if !ok {
		return fmt.Errorf("%w: unknown instance ID %d", ErrInvalidRayTracing, id)
	}
	norm := normalizeRTMaterial(mat)
	if rtMaterialEqual(rec.material, norm) {
		return nil
	}
	hadAlpha := rec.material.AlphaMode == AlphaMask && rec.material.AlphaMask.Valid()
	hasAlpha := norm.AlphaMode == AlphaMask && norm.AlphaMask.Valid()
	if hadAlpha != hasAlpha || (hasAlpha && rec.material.AlphaMask != norm.AlphaMask) {
		s.alphaDirty = true
	}
	if rec.material.AlphaMode != norm.AlphaMode || rec.material.DoubleSided != norm.DoubleSided {
		s.tlasDirty = true
	}
	rec.material = norm
	s.instBufDirty = true
	return nil
}

// SetInstanceMask updates an existing instance's 8-bit TLAS visibility mask.
func (s *RayTracingScene) SetInstanceMask(id RTInstanceID, mask uint8) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	rec, ok := s.instances[id]
	if !ok {
		return fmt.Errorf("%w: unknown instance ID %d", ErrInvalidRayTracing, id)
	}
	if rec.mask != mask {
		// Vulkan forbids transitioning TLAS instance masks between 0 (inactive)
		// and non-zero (active) during in-place RefitTLAS.
		if (rec.mask == 0) != (mask == 0) {
			s.tlasNeedRebuild = true
		}
		rec.mask = mask
		s.tlasDirty = true
		s.instBufDirty = true
	}
	return nil
}

// SetInstanceShadowMode updates an existing instance's [ShadowMode].
func (s *RayTracingScene) SetInstanceShadowMode(id RTInstanceID, mode ShadowMode) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	rec, ok := s.instances[id]
	if !ok {
		return fmt.Errorf("%w: unknown instance ID %d", ErrInvalidRayTracing, id)
	}
	if rec.shadowMode != mode {
		rec.shadowMode = mode
		s.tlasDirty = true
		s.instBufDirty = true
	}
	return nil
}

// RemoveInstance removes an instance from the scene.
func (s *RayTracingScene) RemoveInstance(id RTInstanceID) {
	if s == nil || s.closed {
		return
	}
	rec, ok := s.instances[id]
	if !ok {
		return
	}
	if rec.material.AlphaMode == AlphaMask && rec.material.AlphaMask.Valid() {
		s.alphaDirty = true
	}
	delete(s.instances, id)
	for i, oid := range s.instanceOrder {
		if oid == id {
			s.instanceOrder = append(s.instanceOrder[:i], s.instanceOrder[i+1:]...)
			break
		}
	}
	s.tlasNeedRebuild = true
	s.tlasDirty = true
	s.instBufDirty = true
}

// ClearInstances removes all placed instances while keeping cached BLAS entries.
func (s *RayTracingScene) ClearInstances() {
	if s == nil || s.closed || len(s.instanceOrder) == 0 {
		return
	}
	clear(s.instances)
	s.instanceOrder = s.instanceOrder[:0]
	s.alphaDirty = true
	s.tlasNeedRebuild = true
	s.tlasDirty = true
	s.instBufDirty = true
}

func (s *RayTracingScene) ensureGeoBuffers() error {
	vBytes := s.cpuVertices
	if len(vBytes) == 0 {
		vBytes = make([]byte, rtVertexStride)
	}
	iBytes := s.cpuIndices
	if len(iBytes) == 0 {
		iBytes = make([]byte, rtIndexStride)
	}
	anyDirty := s.geoDirty || len(s.geoVertDirty) > 0
	needAlloc := s.vbBuf == nil || s.ibBuf == nil ||
		uint64(len(vBytes)) > s.vbBuf.Size() ||
		uint64(len(iBytes)) > s.ibBuf.Size() ||
		(s.usedInFrame && anyDirty)
	if !needAlloc {
		if s.geoDirty {
			s.dev.WriteBuffer(s.vbBuf, 0, vBytes)
			s.dev.WriteBuffer(s.ibBuf, 0, iBytes)
		} else if len(s.geoVertDirty) > 0 {
			s.flushGeoVertRanges()
		}
		s.geoDirty = false
		s.geoVertDirty = s.geoVertDirty[:0]
		return nil
	}

	vbCap := uint64(len(vBytes))
	if vbCap < 256 {
		vbCap = 256
	}
	ibCap := uint64(len(iBytes))
	if ibCap < 256 {
		ibCap = 256
	}

	scope := rtOwnedChildScope(s.baseScope)
	var (
		vb, ib   *gpu.Buffer
		vt, it   uint64
		allocErr error
	)
	rtRunInScope(scope, func() {
		vb, allocErr = s.dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    s.label + ".rt_vertices",
			Size:     vbCap,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: s.retained,
		})
		if allocErr != nil {
			return
		}
		s.dev.WriteBuffer(vb, 0, vBytes)
		vt = trackGPUResource(scope, GPUResource{
			Label: s.label + ".rt_vertices",
			Kind:  GPUResourceBuffer,
			Bytes: vb.Size(),
			Owner: rayTraceResourceOwner,
		})

		ib, allocErr = s.dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    s.label + ".rt_indices",
			Size:     ibCap,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: s.retained,
		})
		if allocErr != nil {
			return
		}
		s.dev.WriteBuffer(ib, 0, iBytes)
		it = trackGPUResource(scope, GPUResource{
			Label: s.label + ".rt_indices",
			Kind:  GPUResourceBuffer,
			Bytes: ib.Size(),
			Owner: rayTraceResourceOwner,
		})
	})
	if allocErr != nil {
		untrackGPUResource(vt)
		untrackGPUResource(it)
		if vb != nil {
			_ = vb.Close()
		}
		if ib != nil {
			_ = ib.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return allocErr
	}
	if s.vbBuf != nil || s.ibBuf != nil {
		s.retired = append(s.retired, rtRetiredScope{
			scope:    s.geoBufScope,
			buffers:  []*gpu.Buffer{s.vbBuf, s.ibBuf},
			trackIDs: []uint64{s.vbBufTrack, s.ibBufTrack},
		})
	}
	s.geoBufScope = scope
	s.vbBuf = vb
	s.vbBufTrack = vt
	s.ibBuf = ib
	s.ibBufTrack = it
	s.geoDirty = false
	s.geoVertDirty = s.geoVertDirty[:0]
	s.bgDirty = true
	return nil
}

// flushGeoVertRanges uploads only the merged cpuVertices byte ranges rewritten by UpdateBLASMesh since the last upload.
func (s *RayTracingScene) flushGeoVertRanges() {
	slices.SortFunc(s.geoVertDirty, func(a, b [2]int) int { return a[0] - b[0] })
	start, end := s.geoVertDirty[0][0], s.geoVertDirty[0][1]
	for _, r := range s.geoVertDirty[1:] {
		if r[0] <= end {
			end = max(end, r[1])
			continue
		}
		s.dev.WriteBuffer(s.vbBuf, uint64(start), s.cpuVertices[start:end])
		start, end = r[0], r[1]
	}
	s.dev.WriteBuffer(s.vbBuf, uint64(start), s.cpuVertices[start:end])
}

func (s *RayTracingScene) ensureInstanceBuffer(count int) error {
	if count < 1 {
		count = 1
	}
	needBytes := uint64(count) * rtInstanceMetaStride
	needAlloc := s.instBuf == nil || needBytes > s.instBuf.Size() || (s.usedInFrame && s.instBufDirty)
	if !needAlloc {
		return nil
	}
	capCount := rtNextPow2(uint32(count))
	if capCount < 16 {
		capCount = 16
	}
	bufSize := uint64(capCount) * rtInstanceMetaStride
	scope := rtOwnedChildScope(s.baseScope)
	var (
		buf   *gpu.Buffer
		track uint64
		err   error
	)
	rtRunInScope(scope, func() {
		buf, err = s.dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    s.label + ".instances",
			Size:     bufSize,
			Usage:    gpu.UsageStorage | gpu.UsageCopyDst,
			Retained: s.retained,
		})
		if err != nil {
			return
		}
		track = trackGPUResource(scope, GPUResource{
			Label: s.label + ".instances",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: rayTraceResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(track)
		if buf != nil {
			_ = buf.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if s.instBuf != nil {
		s.retired = append(s.retired, rtRetiredScope{
			scope:    s.instBufScope,
			buffers:  []*gpu.Buffer{s.instBuf},
			trackIDs: []uint64{s.instBufTrack},
		})
	}
	s.instBufScope = scope
	s.instBuf = buf
	s.instBufTrack = track
	s.instBufDirty = true
	s.bgDirty = true
	return nil
}

func (s *RayTracingScene) rebuildAlphaAtlasIfNeeded() error {
	if !s.alphaDirty {
		return nil
	}

	maxDim := s.dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = 4096
	}

	// Collect unique alpha masks referenced by active AlphaMask instances.
	// Each tile receives a 1-texel clamped border gutter on all 4 sides so
	// bilinear filtering never bleeds across neighboring tiles.
	type entry struct {
		mask *RTAlphaMask
		x, y uint32
	}
	var unique []entry
	maskToIdx := make(map[*RTAlphaMask]int)
	var totalW, maxH uint32
	for _, id := range s.instanceOrder {
		inst := s.instances[id]
		if inst.material.AlphaMode != AlphaMask || !inst.material.AlphaMask.Valid() {
			continue
		}
		m := inst.material.AlphaMask
		if _, ok := maskToIdx[m]; !ok {
			paddedW := uint64(m.Width) + 2
			paddedH := uint64(m.Height) + 2
			if paddedW > uint64(maxDim) || paddedH > uint64(maxDim) {
				return fmt.Errorf("%w: alpha mask %dx%d (padded %dx%d) exceeds max texture dimension %d",
					ErrInvalidRayTracing, m.Width, m.Height, paddedW, paddedH, maxDim)
			}
			maskToIdx[m] = len(unique)
			unique = append(unique, entry{mask: m, x: totalW, y: 0})
			totalW += uint32(paddedW)
			if uint32(paddedH) > maxH {
				maxH = uint32(paddedH)
			}
		}
	}

	if len(unique) == 0 {
		for _, id := range s.instanceOrder {
			inst := s.instances[id]
			inst.hasAlphaMap = false
			inst.alphaRect = [4]float32{}
		}
		if s.alphaAtlas != nil {
			s.retired = append(s.retired, rtRetiredScope{
				scope:    s.alphaScope,
				textures: []*gpu.Texture{s.alphaAtlas},
				trackIDs: []uint64{s.alphaTrack},
			})
			s.alphaAtlas = nil
			s.alphaScope = nil
			s.alphaTrack = 0
			s.alphaAtlasW = 0
			s.alphaAtlasH = 0
			s.bgDirty = true
		}
		s.alphaDirty = false
		return nil
	}

	// Shelf-pack when the horizontal strip exceeds maxDim.
	atlasW := totalW
	atlasH := maxH
	if atlasW > maxDim {
		var curX, curY, rowH, usedW uint32
		for i := range unique {
			pw := unique[i].mask.Width + 2
			ph := unique[i].mask.Height + 2
			if curX+pw > maxDim {
				curX = 0
				curY += rowH
				rowH = 0
			}
			unique[i].x = curX
			unique[i].y = curY
			curX += pw
			if curX > usedW {
				usedW = curX
			}
			if ph > rowH {
				rowH = ph
			}
		}
		atlasW = usedW
		atlasH = curY + rowH
	}
	if atlasW > maxDim || atlasH > maxDim {
		return fmt.Errorf("%w: alpha mask atlas %dx%d exceeds max texture dimension %d", ErrInvalidRayTracing, atlasW, atlasH, maxDim)
	}

	rawSize := int(atlasW) * int(atlasH) * 4
	if cap(s.alphaAtlasRaw) < rawSize {
		s.alphaAtlasRaw = make([]byte, rawSize)
	}
	raw := s.alphaAtlasRaw[:rawSize]
	clear(raw)
	for _, e := range unique {
		mw := int(e.mask.Width)
		mh := int(e.mask.Height)
		for py := -1; py <= mh; py++ {
			sy := max(0, min(py, mh-1))
			dstRow := int(e.y+uint32(py+1)) * int(atlasW) * 4
			srcRow := sy * mw
			for px := -1; px <= mw; px++ {
				sx := max(0, min(px, mw-1))
				a := e.mask.Alpha[srcRow+sx]
				di := dstRow + int(e.x+uint32(px+1))*4
				raw[di+0] = 255
				raw[di+1] = 255
				raw[di+2] = 255
				raw[di+3] = a
			}
		}
	}

	needAlloc := s.alphaAtlas == nil || s.alphaAtlasW != atlasW || s.alphaAtlasH != atlasH || s.usedInFrame
	if needAlloc {
		scope := rtOwnedChildScope(s.baseScope)
		var (
			tex   *gpu.Texture
			track uint64
			err   error
		)
		rtRunInScope(scope, func() {
			tex, err = s.dev.CreateTexture(scope, gpu.TextureDesc{
				Label:    s.label + ".alpha_atlas",
				Width:    atlasW,
				Height:   atlasH,
				Format:   gpu.FormatRGBA8Unorm,
				Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
				Retained: s.retained,
			})
			if err != nil {
				return
			}
			track = trackGPUResource(scope, GPUResource{
				Label:  s.label + ".alpha_atlas",
				Kind:   GPUResourceTexture,
				Bytes:  gpu.FormatRGBA8Unorm.ByteSize(atlasW, atlasH),
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  rayTraceResourceOwner,
			})
		})
		if err != nil {
			untrackGPUResource(track)
			if tex != nil {
				_ = tex.Close()
			}
			if scope != nil {
				scope.Dispose()
			}
			return err
		}
		if s.alphaAtlas != nil {
			s.retired = append(s.retired, rtRetiredScope{
				scope:    s.alphaScope,
				textures: []*gpu.Texture{s.alphaAtlas},
				trackIDs: []uint64{s.alphaTrack},
			})
		}
		s.alphaScope = scope
		s.alphaAtlas = tex
		s.alphaTrack = track
		s.alphaAtlasW = atlasW
		s.alphaAtlasH = atlasH
		s.bgDirty = true
	}

	invW := 1.0 / float32(atlasW)
	invH := 1.0 / float32(atlasH)
	for _, id := range s.instanceOrder {
		inst := s.instances[id]
		if inst.material.AlphaMode != AlphaMask || !inst.material.AlphaMask.Valid() {
			inst.hasAlphaMap = false
			inst.alphaRect = [4]float32{}
			continue
		}
		idx := maskToIdx[inst.material.AlphaMask]
		e := unique[idx]
		inst.hasAlphaMap = true
		// Inner rect inset by the 1-texel border gutter on every side.
		inst.alphaRect = [4]float32{
			float32(e.x+1) * invW,
			float32(e.y+1) * invH,
			float32(e.mask.Width) * invW,
			float32(e.mask.Height) * invH,
		}
	}

	s.dev.WriteTextureMip(s.alphaAtlas, 0, 0, raw, atlasW*4)
	s.alphaDirty = false
	s.alphaRebuildCount++
	s.instBufDirty = true
	return nil
}

func (s *RayTracingScene) rebuildSceneBindGroupIfNeeded() error {
	if !s.bgDirty && s.sceneBG != nil && s.sceneBG.Valid() {
		return nil
	}
	alphaTex := s.fallbackTex
	if s.alphaAtlas != nil && s.alphaAtlas.Valid() {
		alphaTex = s.alphaAtlas
	}
	scope := rtOwnedChildScope(s.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	rtRunInScope(scope, func() {
		bg, err = s.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  s.label + ".scene_bg",
			Layout: s.sceneLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, TLAS: s.tlas},
				{Binding: 1, Buffer: s.instBuf},
				{Binding: 2, Buffer: s.vbBuf},
				{Binding: 3, Buffer: s.ibBuf},
				{Binding: 4, Texture: alphaTex},
				{Binding: 5, Sampler: s.alphaSamp},
			},
		})
	})
	if err != nil {
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if s.sceneBG != nil {
		s.retired = append(s.retired, rtRetiredScope{
			scope: s.bgScope,
			bgs:   []*gpu.BindGroup{s.sceneBG},
		})
	}
	s.bgScope = scope
	s.sceneBG = bg
	s.bgDirty = false
	return nil
}

// Build records any pending BLAS builds/refits and updates or builds the TLAS
// on target (*gpu.Encoder or *gpu.Frame) without calling dev.Submit.
func (s *RayTracingScene) Build(target any) error {
	if !s.Valid() {
		return fmt.Errorf("%w: scene is closed or device lost", ErrInvalidRayTracing)
	}
	accel, ok := target.(rtAccelTarget)
	if !ok || accel == nil {
		return fmt.Errorf("%w: target must be *gpu.Encoder or *gpu.Frame", ErrInvalidRayTracing)
	}

	s.lastBLASBuilds = 0
	s.lastBLASRefits = 0
	s.lastTLASBuilt = false
	s.lastTLASRefit = false

	// 1. Build or refit any dirty BLAS entries in deterministic handle order.
	var blasRebuilt bool
	if len(s.blases) > 0 {
		handles := make([]RTBLASHandle, 0, len(s.blases))
		for h := range s.blases {
			handles = append(handles, h)
		}
		slices.Sort(handles)
		for _, h := range handles {
			rec := s.blases[h]
			if !rec.built {
				if err := accel.BuildBLAS(rec.blas); err != nil {
					return err
				}
				rec.built = true
				rec.dirty = false
				rec.usedInFrame = true
				s.lastBLASBuilds++
				blasRebuilt = true
			} else if rec.dirty {
				if rec.dynamic {
					if err := accel.RefitBLAS(rec.blas); err != nil {
						return err
					}
					s.lastBLASRefits++
				} else {
					if err := accel.BuildBLAS(rec.blas); err != nil {
						return err
					}
					s.lastBLASBuilds++
					blasRebuilt = true
				}
				rec.dirty = false
				rec.usedInFrame = true
				s.tlasDirty = true
			}
		}
	}

	// 2. Refresh shared geometry buffers and alpha mask atlas.
	if err := s.ensureGeoBuffers(); err != nil {
		return err
	}
	if err := s.rebuildAlphaAtlasIfNeeded(); err != nil {
		return err
	}

	// 3. Ensure TLAS capacity and instance metadata buffer size.
	nInst := len(s.instanceOrder)
	if uint32(nInst) > MaxRTCustomIndex+1 {
		return fmt.Errorf("%w: instance count %d exceeds 24-bit CustomIndex capacity", ErrInvalidRayTracing, nInst)
	}
	if uint32(nInst) > s.tlasCap {
		newCap := rtNextPow2(uint32(nInst))
		if lim := s.dev.Limits().MaxTLASInstances; lim > 0 && newCap > lim {
			newCap = lim
		}
		if err := s.allocTLAS(newCap); err != nil {
			return err
		}
	}
	if err := s.ensureInstanceBuffer(nInst); err != nil {
		return err
	}

	// 4. Pack TLAS instances and per-instance metadata table.
	s.scratchTLASInsts = s.scratchTLASInsts[:0]
	needInstBytes := max(nInst, 1) * rtInstanceMetaStride
	if cap(s.scratchInstBytes) < needInstBytes {
		s.scratchInstBytes = make([]byte, needInstBytes)
	}
	instBytes := s.scratchInstBytes[:needInstBytes]
	clear(instBytes)

	blasSetMatch := len(s.tlasBuiltBLASes) == nInst
	for i, id := range s.instanceOrder {
		inst := s.instances[id]
		blasRec := s.blases[inst.blas]
		inst.customIndex = uint32(i)
		if blasSetMatch && s.tlasBuiltBLASes[i] != inst.blas {
			blasSetMatch = false
		}

		var instFlags gpu.AccelInstanceFlags
		if inst.material.DoubleSided || inst.shadowMode == ShadowDoubleSided {
			instFlags |= gpu.AccelInstanceTriangleCullDisable
		}
		needsCandidateCheck := inst.material.AlphaMode == AlphaMask ||
			inst.shadowMode == ShadowOff ||
			inst.shadowMode == ShadowOnly
		if needsCandidateCheck {
			instFlags |= gpu.AccelInstanceForceNonOpaque
		} else if !blasRec.nonOpaque {
			instFlags |= gpu.AccelInstanceForceOpaque
		}
		blasRec.usedInFrame = true

		s.scratchTLASInsts = append(s.scratchTLASInsts, gpu.TLASInstance{
			BLAS:        blasRec.blas,
			Transform:   rtMat4ToTLAS3x4(inst.transform),
			CustomIndex: inst.customIndex,
			Mask:        inst.mask,
			Flags:       instFlags,
		})

		var metaFlags uint32
		if inst.material.AlphaMode == AlphaMask {
			metaFlags |= rtInstFlagAlphaMask
		}
		if inst.material.DoubleSided || inst.shadowMode == ShadowDoubleSided {
			metaFlags |= rtInstFlagDoubleSided
		}
		if inst.hasAlphaMap {
			metaFlags |= rtInstFlagHasAlphaMap
		}
		if blasRec.hasGeoData {
			metaFlags |= rtInstFlagHasGeo
		}
		if inst.shadowMode == ShadowOff {
			metaFlags |= rtInstFlagNoShadow
		}
		if inst.shadowMode == ShadowOnly {
			metaFlags |= rtInstFlagShadowOnly
		}
		if blasRec.indexed {
			metaFlags |= rtInstFlagIndexed
		}

		off := i * rtInstanceMetaStride
		// vec4 base_color
		binary.LittleEndian.PutUint32(instBytes[off+0:], math.Float32bits(inst.material.BaseColor[0]))
		binary.LittleEndian.PutUint32(instBytes[off+4:], math.Float32bits(inst.material.BaseColor[1]))
		binary.LittleEndian.PutUint32(instBytes[off+8:], math.Float32bits(inst.material.BaseColor[2]))
		binary.LittleEndian.PutUint32(instBytes[off+12:], math.Float32bits(inst.material.BaseColor[3]))
		// vec4 emissive_cutoff (xyz = emissive, w = alpha_cutoff)
		binary.LittleEndian.PutUint32(instBytes[off+16:], math.Float32bits(inst.material.Emissive[0]))
		binary.LittleEndian.PutUint32(instBytes[off+20:], math.Float32bits(inst.material.Emissive[1]))
		binary.LittleEndian.PutUint32(instBytes[off+24:], math.Float32bits(inst.material.Emissive[2]))
		binary.LittleEndian.PutUint32(instBytes[off+28:], math.Float32bits(inst.material.AlphaCutoff))
		// vec4 pbr_params (x = metallic, y = roughness, z = mask, w = 0)
		binary.LittleEndian.PutUint32(instBytes[off+32:], math.Float32bits(inst.material.Metallic))
		binary.LittleEndian.PutUint32(instBytes[off+36:], math.Float32bits(inst.material.Roughness))
		binary.LittleEndian.PutUint32(instBytes[off+40:], math.Float32bits(float32(inst.mask)))
		binary.LittleEndian.PutUint32(instBytes[off+44:], 0)
		// vec4 alpha_rect (u0, v0, du, dv)
		binary.LittleEndian.PutUint32(instBytes[off+48:], math.Float32bits(inst.alphaRect[0]))
		binary.LittleEndian.PutUint32(instBytes[off+52:], math.Float32bits(inst.alphaRect[1]))
		binary.LittleEndian.PutUint32(instBytes[off+56:], math.Float32bits(inst.alphaRect[2]))
		binary.LittleEndian.PutUint32(instBytes[off+60:], math.Float32bits(inst.alphaRect[3]))
		// vec4<u32> geo_info (x = vertex_offset, y = index_offset, z = flags, w = custom_tag)
		binary.LittleEndian.PutUint32(instBytes[off+64:], blasRec.vertexOffset)
		binary.LittleEndian.PutUint32(instBytes[off+68:], blasRec.indexOffset)
		binary.LittleEndian.PutUint32(instBytes[off+72:], metaFlags)
		binary.LittleEndian.PutUint32(instBytes[off+76:], inst.customTag)
	}

	if s.instBufDirty || !s.tlasBuilt {
		s.dev.WriteBuffer(s.instBuf, 0, instBytes)
		s.instBufDirty = false
	}

	// 5. Build or refit TLAS.
	canRefit := s.tlasBuilt &&
		!s.tlasNeedRebuild &&
		!blasRebuilt &&
		(s.tlasFlags&gpu.AccelBuildAllowUpdate != 0) &&
		nInst > 0 &&
		nInst == s.tlasBuiltCount &&
		blasSetMatch

	if !s.tlasBuilt || s.tlasDirty || s.tlasNeedRebuild {
		if canRefit {
			if err := accel.RefitTLAS(s.tlas, s.scratchTLASInsts); err != nil {
				return err
			}
			s.lastTLASRefit = true
		} else {
			if err := accel.BuildTLAS(s.tlas, s.scratchTLASInsts); err != nil {
				return err
			}
			s.tlasBuilt = true
			s.tlasBuiltCount = nInst
			s.tlasBuiltBLASes = s.tlasBuiltBLASes[:0]
			for _, id := range s.instanceOrder {
				s.tlasBuiltBLASes = append(s.tlasBuiltBLASes, s.instances[id].blas)
			}
			s.lastTLASBuilt = true
		}
		s.tlasNeedRebuild = false
		s.tlasDirty = false
	}

	// 6. Rebuild scene bind group if any resource handle changed.
	if err := s.rebuildSceneBindGroupIfNeeded(); err != nil {
		return err
	}
	s.usedInFrame = true
	return nil
}

// BeginFrame flushes GPU resources retired by previous resizes, buffer growths,
// or BLAS removals after the prior frame's command buffer has been submitted.
func (s *RayTracingScene) BeginFrame() {
	if s == nil || s.closed {
		return
	}
	s.usedInFrame = false
	for _, rec := range s.blases {
		rec.usedInFrame = false
	}
	for i := range s.retired {
		s.retired[i].closeAll()
	}
	s.retired = s.retired[:0]
}

// Close releases all GPU resources owned by s and untracks all [Resources]
// entries under "raytrace". Safe to call multiple times.
func (s *RayTracingScene) Close() error {
	if s == nil {
		return nil
	}
	s.closeInternal(false)
	return nil
}

func (s *RayTracingScene) closeInternal(fromCleanup bool) {
	if s.closed {
		return
	}
	s.closed = true

	for i := range s.retired {
		s.retired[i].closeAll()
	}
	s.retired = nil

	if s.sceneBG != nil {
		_ = s.sceneBG.Close()
		s.sceneBG = nil
	}
	if s.bgScope != nil && !fromCleanup {
		s.bgScope.Dispose()
		s.bgScope = nil
	}
	if s.tlas != nil {
		_ = s.tlas.Close()
		s.tlas = nil
	}
	untrackGPUResource(s.tlasTrackID)
	s.tlasTrackID = 0
	if s.tlasScope != nil && !fromCleanup {
		s.tlasScope.Dispose()
		s.tlasScope = nil
	}

	for _, rec := range s.blases {
		if rec.blas != nil {
			_ = rec.blas.Close()
		}
		if rec.ownedVB != nil {
			_ = rec.ownedVB.Close()
		}
		if rec.ownedIB != nil {
			_ = rec.ownedIB.Close()
		}
		for _, id := range rec.trackIDs {
			untrackGPUResource(id)
		}
		untrackGPUResource(rec.ibTrackID)
		if rec.scope != nil && !fromCleanup {
			rec.scope.Dispose()
		}
		if rec.ibScope != nil && !fromCleanup {
			rec.ibScope.Dispose()
		}
	}
	clear(s.blases)
	clear(s.instances)
	s.instanceOrder = nil

	if s.instBuf != nil {
		_ = s.instBuf.Close()
		s.instBuf = nil
	}
	untrackGPUResource(s.instBufTrack)
	s.instBufTrack = 0
	if s.instBufScope != nil && !fromCleanup {
		s.instBufScope.Dispose()
		s.instBufScope = nil
	}

	if s.vbBuf != nil {
		_ = s.vbBuf.Close()
		s.vbBuf = nil
	}
	if s.ibBuf != nil {
		_ = s.ibBuf.Close()
		s.ibBuf = nil
	}
	untrackGPUResource(s.vbBufTrack)
	untrackGPUResource(s.ibBufTrack)
	s.vbBufTrack = 0
	s.ibBufTrack = 0
	if s.geoBufScope != nil && !fromCleanup {
		s.geoBufScope.Dispose()
		s.geoBufScope = nil
	}

	if s.alphaAtlas != nil {
		_ = s.alphaAtlas.Close()
		s.alphaAtlas = nil
	}
	untrackGPUResource(s.alphaTrack)
	s.alphaTrack = 0
	if s.alphaScope != nil && !fromCleanup {
		s.alphaScope.Dispose()
		s.alphaScope = nil
	}

	if s.fallbackTex != nil {
		_ = s.fallbackTex.Close()
		s.fallbackTex = nil
	}
	if s.alphaSamp != nil {
		_ = s.alphaSamp.Close()
		s.alphaSamp = nil
	}
	if s.sceneLayout != nil {
		_ = s.sceneLayout.Close()
		s.sceneLayout = nil
	}
	for _, id := range s.baseTrack {
		untrackGPUResource(id)
	}
	s.baseTrack = nil
	if s.baseScope != nil && !fromCleanup {
		s.baseScope.Dispose()
		s.baseScope = nil
	}
}
