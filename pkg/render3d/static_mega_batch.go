package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Interleaved vertex layout and shader locations for [StaticMegaBatch] vertex pages:
// world-space position (12 B), world-space normal (12 B), UV (8 B), and float32 material palette slot (4 B).
const (
	// StaticBatchVertexStride is the byte size of one pre-transformed static batch vertex (36 bytes).
	StaticBatchVertexStride = 36

	// StaticBatchPositionOffset is the byte offset of the float32x3 world-space position.
	StaticBatchPositionOffset = 0
	// StaticBatchNormalOffset is the byte offset of the float32x3 world-space unit normal.
	StaticBatchNormalOffset = 12
	// StaticBatchUVOffset is the byte offset of the float32x2 texture coordinate.
	StaticBatchUVOffset = 24
	// StaticBatchMaterialSlotOffset is the byte offset of the float32 palette slot index.
	StaticBatchMaterialSlotOffset = 32

	// StaticBatchPositionLocation is the shader @location of the world-space position attribute.
	StaticBatchPositionLocation = 0
	// StaticBatchNormalLocation is the shader @location of the world-space normal attribute.
	StaticBatchNormalLocation = 1
	// StaticBatchUVLocation is the shader @location of the texture coordinate attribute.
	StaticBatchUVLocation = 2
	// StaticBatchMaterialSlotLocation is the shader @location of the float32 material palette slot attribute.
	StaticBatchMaterialSlotLocation = 3
)

// Material palette and mega-buffer page defaults and bounds.
const (
	// StaticPaletteSlotSize is the byte size of one 16-byte-aligned material entry (4 * vec4<f32> = 64 bytes).
	StaticPaletteSlotSize = 64
	// MaxStaticPaletteSlots is the fixed capacity of [StaticMaterialPalette] (1024 * 64 B = 64 KiB, fitting every backend's uniform-buffer binding limit).
	MaxStaticPaletteSlots = 1024
	// StaticPaletteUniformSize is the byte size of the [StaticMaterialPalette] uniform buffer (65536 bytes).
	StaticPaletteUniformSize = MaxStaticPaletteSlots * StaticPaletteSlotSize

	// DefaultStaticMegaPageBytes is the default byte budget per shared vertex or index buffer page (64 MiB).
	DefaultStaticMegaPageBytes = 64 << 20
	// MinStaticMegaPageBytes is the smallest explicit [StaticMegaBatchOptions.PageBytes] accepted (4 KiB).
	MinStaticMegaPageBytes = 4 << 10
	// DefaultStaticCellSize is the default horizontal XZ spatial cell size in world units.
	DefaultStaticCellSize = 48.0

	// StaticPipelineCount is the number of [StaticPipelineKind] buckets in [StaticVisibleSet].
	StaticPipelineCount = 9
)

// ErrInvalidStaticBatch is wrapped by every validation error [BuildStaticMegaBatch] and [NewStaticMaterialPalette] return.
var ErrInvalidStaticBatch = errors.New("render3d: invalid static mega batch")

// StaticPipelineKind classifies the render pipeline bucket a [StaticBatchSource] belongs to.
type StaticPipelineKind uint8

const (
	// StaticPipeOpaque is front-CCW, back-face-culled opaque geometry with depth writes enabled.
	StaticPipeOpaque StaticPipelineKind = iota
	// StaticPipeDoubleSided is double-sided opaque geometry (CullNone) with depth writes enabled.
	StaticPipeDoubleSided
	// StaticPipeAlphaMask is alpha-cutout geometry (discard below cutoff) with depth writes enabled.
	StaticPipeAlphaMask
	// StaticPipeAlphaBlend is straight-alpha translucent geometry with depth writes disabled.
	StaticPipeAlphaBlend
	// StaticPipeAdditive is additive-blended glow/halo geometry with depth writes disabled.
	StaticPipeAdditive
	// StaticPipeCustom0 reserves caller-defined pipeline bucket 0 (for example subsurface foliage or lanterns).
	StaticPipeCustom0
	// StaticPipeCustom1 reserves caller-defined pipeline bucket 1.
	StaticPipeCustom1
	// StaticPipeCustom2 reserves caller-defined pipeline bucket 2.
	StaticPipeCustom2
	// StaticPipeCustom3 reserves caller-defined pipeline bucket 3.
	StaticPipeCustom3
)

// String returns the canonical lowercase name of k.
func (k StaticPipelineKind) String() string {
	switch k {
	case StaticPipeOpaque:
		return "opaque"
	case StaticPipeDoubleSided:
		return "double_sided"
	case StaticPipeAlphaMask:
		return "alpha_mask"
	case StaticPipeAlphaBlend:
		return "alpha_blend"
	case StaticPipeAdditive:
		return "additive"
	case StaticPipeCustom0:
		return "custom0"
	case StaticPipeCustom1:
		return "custom1"
	case StaticPipeCustom2:
		return "custom2"
	case StaticPipeCustom3:
		return "custom3"
	default:
		return "unknown"
	}
}

// StaticBatchFlags stores per-batch culling exemptions and caller-defined tags preserved across spatial merging.
type StaticBatchFlags uint16

const (
	// StaticFlagPinned exempts a batch from CategoryMaxDist, screen-ratio, and OcclusionBuffer culling (landmarks remain visible whenever inside the view frustum).
	StaticFlagPinned StaticBatchFlags = 1 << iota
	// StaticFlagCastShadow marks batches that participate in shadow-map cascades.
	StaticFlagCastShadow
	// StaticFlagSkipOcclusion skips OcclusionBuffer Hi-Z testing while still applying frustum and distance culling (for example wide ground receivers).
	StaticFlagSkipOcclusion
	// StaticFlagUser0 is caller-defined tag bit 0 preserved across batching.
	StaticFlagUser0
	// StaticFlagUser1 is caller-defined tag bit 1 preserved across batching.
	StaticFlagUser1
	// StaticFlagUser2 is caller-defined tag bit 2 preserved across batching.
	StaticFlagUser2
	// StaticFlagUser3 is caller-defined tag bit 3 preserved across batching.
	StaticFlagUser3
)

// StaticTextureKey identifies up to four texture indices (such as base color, emissive, normal, and metallic-roughness; -1 when unbound) shared by a draw batch's bind group.
type StaticTextureKey struct {
	T0 int32
	T1 int32
	T2 int32
	T3 int32
}

// UnboundStaticTextureKey returns a [StaticTextureKey] with all four slots set to -1.
func UnboundStaticTextureKey() StaticTextureKey {
	return StaticTextureKey{T0: -1, T1: -1, T2: -1, T3: -1}
}

func lessStaticTextureKey(a, b StaticTextureKey) bool {
	if a.T0 != b.T0 {
		return a.T0 < b.T0
	}
	if a.T1 != b.T1 {
		return a.T1 < b.T1
	}
	if a.T2 != b.T2 {
		return a.T2 < b.T2
	}
	return a.T3 < b.T3
}

// StaticBatchVertexLayout returns the 36-byte per-vertex buffer layout for pipelines drawing a [StaticMegaBatch].
func StaticBatchVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   StaticBatchVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: StaticBatchPositionOffset, Location: StaticBatchPositionLocation},
			{Format: gpu.VertexFloat32x3, Offset: StaticBatchNormalOffset, Location: StaticBatchNormalLocation},
			{Format: gpu.VertexFloat32x2, Offset: StaticBatchUVOffset, Location: StaticBatchUVLocation},
			{Format: gpu.VertexFloat32, Offset: StaticBatchMaterialSlotOffset, Location: StaticBatchMaterialSlotLocation},
		},
	}
}

// StaticBatchVertexInWGSL returns a WGSL vertex input struct matching [StaticBatchVertexLayout].
func StaticBatchVertexInWGSL() string {
	return `struct StaticBatchVertexIn {
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) mat_slot: f32,
}
`
}

// StaticPaletteSlot describes one material slot inside a [StaticMaterialPalette].
type StaticPaletteSlot struct {
	Material       PBRMaterial
	AlphaCutoff    float32
	NormalScale    float32
	RawNormalScale bool
	CustomTag      float32
	// DepthLayer shifts clip-space depth in [-MaxDepthLayer, MaxDepthLayer] without altering screen-space XY positions when evaluated with `static_palette_depth_layer` and [DepthLayerWGSL]. When zero, Material.DepthLayer is used.
	DepthLayer float32
}

// EffectiveDepthLayer returns s.DepthLayer when non-zero, or s.Material.DepthLayer otherwise, clamped to [-MaxDepthLayer, MaxDepthLayer].
func (s StaticPaletteSlot) EffectiveDepthLayer() float32 {
	if s.DepthLayer != 0 {
		return ClampDepthLayer(s.DepthLayer)
	}
	return ClampDepthLayer(s.Material.DepthLayer)
}

// Validate checks that every scalar in s is finite and DepthLayer lies within [-MaxDepthLayer, MaxDepthLayer].
func (s StaticPaletteSlot) Validate() error {
	m := s.Material
	if !finite3(m.BaseColor) || !finite(m.Alpha) || !finite(m.Metallic) || !finite(m.Roughness) ||
		!finite3(m.Emissive) || !finite(m.Clearcoat) || !finite(m.ClearcoatRoughness) ||
		!finite(m.Transmission) || !finite(m.IOR) || !finite(m.DepthLayer) || !finite(s.AlphaCutoff) ||
		!finite(s.NormalScale) || !finite(s.CustomTag) || !finite(s.DepthLayer) {
		return fmt.Errorf("%w: non-finite material palette value", ErrInvalidStaticBatch)
	}
	if s.DepthLayer < -MaxDepthLayer || s.DepthLayer > MaxDepthLayer || m.DepthLayer < -MaxDepthLayer || m.DepthLayer > MaxDepthLayer {
		return fmt.Errorf("%w: DepthLayer must lie in [%v, %v]", ErrInvalidStaticBatch, -MaxDepthLayer, MaxDepthLayer)
	}
	return nil
}

// EncodeStaticPaletteSlot writes s into dst[:StaticPaletteSlotSize] in little-endian layout matching [StaticPaletteWGSLAt]. It panics if len(dst) < StaticPaletteSlotSize.
func EncodeStaticPaletteSlot(dst []byte, s StaticPaletteSlot) []byte {
	if len(dst) < StaticPaletteSlotSize {
		panic("render3d: EncodeStaticPaletteSlot: dst shorter than StaticPaletteSlotSize")
	}
	m := s.Material
	alpha := m.Alpha
	if alpha == 0 {
		alpha = 1
	}
	rough := max(clamp01(m.Roughness), minPBRRoughness)
	ccRough := max(clamp01(m.ClearcoatRoughness), minPBRRoughness)
	normScale := s.NormalScale
	if normScale == 0 && !s.RawNormalScale {
		normScale = 1
	}
	if normScale < 0 {
		normScale = 0
	}
	ior := m.IOR
	if ior < 1.0 {
		ior = DefaultMaterialIOR
	}
	if ior > 15.0 {
		ior = 15.0
	}
	qLayer := float32(math.Round(float64(s.EffectiveDepthLayer()) * 16.0))
	packedIORLayer := ior + qLayer*32.0
	put := func(off int, v float32) {
		binary.LittleEndian.PutUint32(dst[off:off+4], math.Float32bits(v))
	}
	// base_color: rgb = linear albedo, w = alpha
	put(0, max(m.BaseColor.X, 0))
	put(4, max(m.BaseColor.Y, 0))
	put(8, max(m.BaseColor.Z, 0))
	put(12, clamp01(alpha))
	// emissive_cutoff: rgb = linear emissive, w = alpha cutoff
	put(16, max(m.Emissive.X, 0))
	put(20, max(m.Emissive.Y, 0))
	put(24, max(m.Emissive.Z, 0))
	put(28, clamp01(s.AlphaCutoff))
	// pbr_params: x = metallic, y = roughness, z = normal scale, w = custom tag
	put(32, clamp01(m.Metallic))
	put(36, rough)
	put(40, normScale)
	put(44, s.CustomTag)
	// extra_params: x = clearcoat, y = clearcoat roughness, z = transmission, w = ior + round(depth_layer * 16) * 32 (equals ior when depth_layer == 0)
	put(48, clamp01(m.Clearcoat))
	put(52, ccRough)
	put(56, clamp01(m.Transmission))
	put(60, packedIORLayer)
	return dst[:StaticPaletteSlotSize]
}

// StaticPaletteWGSLAt returns the WGSL uniform declaration and `static_palette_entry`, `static_palette_depth_layer`, and `static_palette_ior` helpers for a [StaticMaterialPalette] bound at (group, binding).
func StaticPaletteWGSLAt(group, binding uint32) string {
	return fmt.Sprintf(`struct StaticPaletteEntry {
	base_color: vec4<f32>,
	emissive_cutoff: vec4<f32>,
	pbr_params: vec4<f32>,
	extra_params: vec4<f32>,
}

struct StaticMaterialPaletteBlock {
	entries: array<StaticPaletteEntry, %d>,
}

@group(%d) @binding(%d) var<uniform> u_static_palette: StaticMaterialPaletteBlock;

fn static_palette_entry(slot: f32) -> StaticPaletteEntry {
	let idx = clamp(i32(slot + 0.5), 0, %d);
	return u_static_palette.entries[idx];
}

fn static_palette_depth_layer(entry: StaticPaletteEntry) -> f32 {
	let q = floor((entry.extra_params.w + 8.0) * 0.03125);
	return clamp(q * 0.0625, -16.0, 16.0);
}

fn static_palette_ior(entry: StaticPaletteEntry) -> f32 {
	let q = floor((entry.extra_params.w + 8.0) * 0.03125);
	return entry.extra_params.w - q * 32.0;
}
`, MaxStaticPaletteSlots, group, binding, MaxStaticPaletteSlots-1)
}

// StaticMaterialPalette manages a 64 KiB uniform buffer holding up to [MaxStaticPaletteSlots] PBR material entries
// indexed by the per-vertex `mat_slot` attribute in a [StaticMegaBatch].
type StaticMaterialPalette struct {
	dev     *gpu.Device
	buf     *gpu.Buffer
	layout  *gpu.BindGroupLayout
	group   *gpu.BindGroup
	count   int
	trackID uint64
	raw     [StaticPaletteUniformSize]byte
}

// NewStaticMaterialPalette validates slots (0 <= len(slots) <= MaxStaticPaletteSlots) and uploads a 64 KiB palette uniform buffer and bind group (binding 0) on dev.
func NewStaticMaterialPalette(cx *core.Scope, dev *gpu.Device, slots []StaticPaletteSlot, retained bool) (*StaticMaterialPalette, error) {
	if len(slots) > MaxStaticPaletteSlots {
		return nil, fmt.Errorf("%w: %d palette slots exceed MaxStaticPaletteSlots (%d)", ErrInvalidStaticBatch, len(slots), MaxStaticPaletteSlots)
	}
	for i, s := range slots {
		if err := s.Validate(); err != nil {
			return nil, fmt.Errorf("slot %d: %w", i, err)
		}
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	p := &StaticMaterialPalette{dev: dev, count: len(slots)}
	p.encodeSlots(slots)
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    "render3d.static_palette",
		Size:     StaticPaletteUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     p.raw[:],
		Retained: retained,
	})
	if err != nil {
		return nil, err
	}
	layout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.static_palette",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
		Retained: retained,
	})
	if err != nil {
		_ = buf.Close()
		return nil, err
	}
	group, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:   "render3d.static_palette",
		Layout:  layout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: StaticPaletteUniformSize}},
	})
	if err != nil {
		_ = layout.Close()
		_ = buf.Close()
		return nil, err
	}
	p.buf = buf
	p.layout = layout
	p.group = group
	p.trackID = trackGPUResource(cx, GPUResource{
		Label: "render3d.static_palette",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "static_palette",
	})
	return p, nil
}

func (p *StaticMaterialPalette) encodeSlots(slots []StaticPaletteSlot) {
	clear(p.raw[:])
	def := StaticPaletteSlot{Material: PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1}, Alpha: 1, Roughness: 1}}
	for i := range MaxStaticPaletteSlots {
		s := def
		if i < len(slots) {
			s = slots[i]
		}
		off := i * StaticPaletteSlotSize
		EncodeStaticPaletteSlot(p.raw[off:off+StaticPaletteSlotSize], s)
	}
}

// Update replaces the palette entries on dev without reallocating the GPU buffer.
func (p *StaticMaterialPalette) Update(dev *gpu.Device, slots []StaticPaletteSlot) error {
	if len(slots) > MaxStaticPaletteSlots {
		return fmt.Errorf("%w: %d palette slots exceed MaxStaticPaletteSlots (%d)", ErrInvalidStaticBatch, len(slots), MaxStaticPaletteSlots)
	}
	for i, s := range slots {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("slot %d: %w", i, err)
		}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: static material palette is not valid"}
	}
	target := dev
	if target == nil {
		target = p.dev
	} else {
		p.dev = dev
	}
	if target == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	p.count = len(slots)
	p.encodeSlots(slots)
	target.WriteBuffer(p.buf, 0, p.raw[:])
	return nil
}

// UpdateSlot updates a single palette entry at index in [0, MaxStaticPaletteSlots).
func (p *StaticMaterialPalette) UpdateSlot(dev *gpu.Device, index int, slot StaticPaletteSlot) error {
	if index < 0 || index >= MaxStaticPaletteSlots {
		return fmt.Errorf("%w: palette index %d out of range [0, %d)", ErrInvalidStaticBatch, index, MaxStaticPaletteSlots)
	}
	if err := slot.Validate(); err != nil {
		return err
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: static material palette is not valid"}
	}
	target := dev
	if target == nil {
		target = p.dev
	} else {
		p.dev = dev
	}
	if target == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	off := index * StaticPaletteSlotSize
	EncodeStaticPaletteSlot(p.raw[off:off+StaticPaletteSlotSize], slot)
	if index >= p.count {
		p.count = index + 1
	}
	target.WriteBuffer(p.buf, uint64(off), p.raw[off:off+StaticPaletteSlotSize])
	return nil
}

// Valid reports whether p's uniform buffer, bind group layout, and bind group are all open and live.
func (p *StaticMaterialPalette) Valid() bool {
	return p != nil && p.buf.Valid() && p.layout.Valid() && p.group.Valid()
}

// Buffer returns the underlying 64 KiB uniform buffer.
func (p *StaticMaterialPalette) Buffer() *gpu.Buffer {
	if p == nil {
		return nil
	}
	return p.buf
}

// Layout returns the single-entry uniform bind group layout (binding 0, vertex + fragment).
func (p *StaticMaterialPalette) Layout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.layout
}

// BindGroup returns the uniform bind group binding Buffer at binding 0.
func (p *StaticMaterialPalette) BindGroup() *gpu.BindGroup {
	if p == nil {
		return nil
	}
	return p.group
}

// Bind binds p's uniform bind group to groupIndex on pass when p is Valid.
func (p *StaticMaterialPalette) Bind(pass *gpu.RenderPass, groupIndex uint32) {
	if pass == nil || !p.Valid() {
		return
	}
	pass.SetBindGroup(groupIndex, p.group)
}

// SlotCount returns the number of populated slots in p.
func (p *StaticMaterialPalette) SlotCount() int {
	if p == nil {
		return 0
	}
	return p.count
}

// ByteSize returns the GPU byte footprint of p.
func (p *StaticMaterialPalette) ByteSize() uint64 {
	if p == nil || p.buf == nil {
		return 0
	}
	return p.buf.Size()
}

// Close releases p's GPU resources immediately. It is safe to call more than once.
func (p *StaticMaterialPalette) Close() error {
	if p == nil {
		return nil
	}
	untrackGPUResource(p.trackID)
	p.trackID = 0
	var err error
	if p.group != nil {
		err = errors.Join(err, p.group.Close())
		p.group = nil
	}
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
		p.layout = nil
	}
	if p.buf != nil {
		err = errors.Join(err, p.buf.Close())
		p.buf = nil
	}
	return err
}

// StaticBatchSource describes one static mesh primitive instance to pre-transform and merge into a [StaticMegaBatch].
type StaticBatchSource struct {
	Mesh         Mesh
	LocalBounds  math3d.AABB // optional; derived from Mesh.Positions when Empty()
	World        math3d.Mat4 // zero Mat4{} is treated as Mat4Identity()
	MaterialSlot uint16
	Pipeline     StaticPipelineKind
	Category     uint16
	Flags        StaticBatchFlags
	Textures     StaticTextureKey
	CellX        float32 // optional per-source XZ grid size override; <= 0 uses Options.CellX
	CellZ        float32 // optional per-source XZ grid size override; <= 0 uses Options.CellZ
	NoSplit      bool    // when true, keeps this source unsplit in cell (0, 0) instead of partitioning across XZ grid cells
}

// StaticMegaBatchOptions configures [BuildStaticMegaBatch].
type StaticMegaBatchOptions struct {
	Label       string
	PageBytes   int     // max vertex or index bytes per mega-page; <= 0 defaults to DefaultStaticMegaPageBytes (64 MiB)
	CellX       float32 // default horizontal X grid cell size; <= 0 defaults to DefaultStaticCellSize (48 m)
	CellZ       float32 // default horizontal Z grid cell size; <= 0 defaults to CellX
	CellOffsetX float32 // world-space X offset added before floor((x + offsetX) / cellX)
	CellOffsetZ float32 // world-space Z offset added before floor((z + offsetZ) / cellZ)
	// ResolveCoplanar enables automatic coplanar Z-fighting resolution during [BuildStaticMegaBatch]
	// via [ResolveStaticCoplanarConflicts] (promoting closed outward double-sided meshes to opaque,
	// separating self-overlapping same-material coplanar patches, and inferring cross-material
	// [StaticPaletteSlot.DepthLayer] tiers into PaletteSlots).
	ResolveCoplanar bool
	// CoplanarOptions configures coplanar resolution when ResolveCoplanar is true.
	CoplanarOptions CoplanarResolveOptions
	// PaletteSlots is an optional slice of [StaticPaletteSlot] entries updated in-place with
	// inferred cross-material DepthLayer tiers when ResolveCoplanar is true.
	PaletteSlots []StaticPaletteSlot
	// Palette, when non-nil and Valid alongside non-empty PaletteSlots, is automatically updated
	// after coplanar DepthLayer inference.
	Palette  *StaticMaterialPalette
	Retained bool
}

// StaticMegaPage holds one shared vertex buffer and uint32 index buffer page inside a [StaticMegaBatch].
type StaticMegaPage struct {
	VB          *gpu.Buffer
	IB          *gpu.Buffer
	VertexCount uint32
	IndexCount  uint32
	vbTrackID   uint64
	ibTrackID   uint64
}

// StaticBatchDraw is one spatially bucketed, world-space draw range packed inside a [StaticMegaPage].
type StaticBatchDraw struct {
	PageIndex  int
	VB         *gpu.Buffer
	IB         *gpu.Buffer
	FirstIndex uint32
	IndexCount uint32
	TriCount   int
	Bounds     math3d.AABB
	Center     math3d.Vec3
	Radius     float32
	Pipeline   StaticPipelineKind
	Category   uint16
	Flags      StaticBatchFlags
	Textures   StaticTextureKey
	CellX      int32
	CellZ      int32
}

// Draw binds d's mega-page vertex and index buffers only when they differ from *lastVB / *lastIB and records an indexed draw on pass.
func (d *StaticBatchDraw) Draw(pass *gpu.RenderPass, lastVB, lastIB **gpu.Buffer) bool {
	if d == nil || pass == nil || d.IndexCount == 0 || d.VB == nil || d.IB == nil || !d.VB.Valid() || !d.IB.Valid() {
		return false
	}
	if lastVB == nil || *lastVB != d.VB {
		pass.SetVertexBuffer(0, d.VB, 0)
		if lastVB != nil {
			*lastVB = d.VB
		}
	}
	if lastIB == nil || *lastIB != d.IB {
		pass.SetIndexBuffer(d.IB, gpu.IndexUint32, 0)
		if lastIB != nil {
			*lastIB = d.IB
		}
	}
	pass.DrawIndexed(d.IndexCount, d.FirstIndex, 0)
	return true
}

// StaticMegaBatch holds static world-space batches packed into shared mega-buffer pages for low-overhead TBDR rendering and multi-stage culling.
type StaticMegaBatch struct {
	pages      []StaticMegaPage
	draws      []StaticBatchDraw
	totalVerts int
	totalTris  int
	totalBytes uint64
}

type staticBatchKey struct {
	pipe     StaticPipelineKind
	cat      uint16
	flags    StaticBatchFlags
	textures StaticTextureKey
	gx       int32
	gz       int32
	unsplit  bool
}

type staticBatchAcc struct {
	key     staticBatchKey
	vbytes  []byte
	indices []uint32
	vertCnt uint32
	triCnt  int
	wmin    math3d.Vec3
	wmax    math3d.Vec3
}

// BuildStaticMegaBatch pre-transforms sources into world space, groups triangles by (Pipeline, Textures, CellXZ, Category, Flags),
// flips winding on mirrored transforms so back-face culling stays consistent, and packs all batches into shared mega-buffer pages on dev.
func BuildStaticMegaBatch(cx *core.Scope, dev *gpu.Device, sources []StaticBatchSource, opts StaticMegaBatchOptions) (*StaticMegaBatch, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !finite(opts.CellX) || !finite(opts.CellZ) || !finite(opts.CellOffsetX) || !finite(opts.CellOffsetZ) {
		return nil, fmt.Errorf("%w: non-finite batching cell options", ErrInvalidStaticBatch)
	}
	pageBytes := opts.PageBytes
	if pageBytes <= 0 {
		pageBytes = DefaultStaticMegaPageBytes
	} else if pageBytes < MinStaticMegaPageBytes {
		return nil, fmt.Errorf("%w: PageBytes %d is smaller than MinStaticMegaPageBytes (%d)", ErrInvalidStaticBatch, pageBytes, MinStaticMegaPageBytes)
	}
	defCellX := opts.CellX
	if defCellX <= 0 {
		defCellX = DefaultStaticCellSize
	}
	defCellZ := opts.CellZ
	if defCellZ <= 0 {
		defCellZ = defCellX
	}
	label := opts.Label
	if label == "" {
		label = "render3d.static_mega"
	}

	// Validate all sources up front before creating any GPU buffers.
	for i := range sources {
		src := &sources[i]
		if err := src.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("%w: source %d: %v", ErrInvalidStaticBatch, i, err)
		}
		if src.MaterialSlot >= MaxStaticPaletteSlots {
			return nil, fmt.Errorf("%w: source %d MaterialSlot %d >= MaxStaticPaletteSlots (%d)", ErrInvalidStaticBatch, i, src.MaterialSlot, MaxStaticPaletteSlots)
		}
		if src.Pipeline >= StaticPipelineCount {
			return nil, fmt.Errorf("%w: source %d Pipeline %d >= StaticPipelineCount (%d)", ErrInvalidStaticBatch, i, src.Pipeline, StaticPipelineCount)
		}
		if !finite(src.CellX) || !finite(src.CellZ) {
			return nil, fmt.Errorf("%w: source %d has non-finite CellX/CellZ", ErrInvalidStaticBatch, i)
		}
		if src.World != (math3d.Mat4{}) {
			for _, f := range src.World {
				if !finite(f) {
					return nil, fmt.Errorf("%w: source %d has non-finite World matrix", ErrInvalidStaticBatch, i)
				}
			}
		}
	}

	if len(sources) == 0 {
		return &StaticMegaBatch{}, nil
	}

	if opts.ResolveCoplanar {
		for i, s := range opts.PaletteSlots {
			if err := s.Validate(); err != nil {
				return nil, fmt.Errorf("%w: palette slot %d: %v", ErrInvalidStaticBatch, i, err)
			}
		}
		sources = ResolveStaticCoplanarConflicts(sources, opts.PaletteSlots, opts.CoplanarOptions)
		if opts.Palette != nil && opts.Palette.Valid() && len(opts.PaletteSlots) > 0 {
			if err := opts.Palette.Update(dev, opts.PaletteSlots); err != nil {
				return nil, err
			}
		}
	}

	batches := make(map[staticBatchKey]*staticBatchAcc, min(max(len(sources)/2, 16), 1024))
	var remapStamp []uint32
	var remapIdx []uint32
	var curStamp uint32

	appendVert := func(b *staticBatchAcc, wp, wn math3d.Vec3, uv math3d.Vec2, matSlotF float32) uint32 {
		id := b.vertCnt
		b.vertCnt++
		off := len(b.vbytes)
		b.vbytes = grow(b.vbytes, StaticBatchVertexStride)
		raw := b.vbytes[off : off+StaticBatchVertexStride]
		_ = raw[StaticBatchVertexStride-1]
		binary.LittleEndian.PutUint32(raw[StaticBatchPositionOffset+0:], math.Float32bits(wp.X))
		binary.LittleEndian.PutUint32(raw[StaticBatchPositionOffset+4:], math.Float32bits(wp.Y))
		binary.LittleEndian.PutUint32(raw[StaticBatchPositionOffset+8:], math.Float32bits(wp.Z))
		binary.LittleEndian.PutUint32(raw[StaticBatchNormalOffset+0:], math.Float32bits(wn.X))
		binary.LittleEndian.PutUint32(raw[StaticBatchNormalOffset+4:], math.Float32bits(wn.Y))
		binary.LittleEndian.PutUint32(raw[StaticBatchNormalOffset+8:], math.Float32bits(wn.Z))
		binary.LittleEndian.PutUint32(raw[StaticBatchUVOffset+0:], math.Float32bits(uv.X))
		binary.LittleEndian.PutUint32(raw[StaticBatchUVOffset+4:], math.Float32bits(uv.Y))
		binary.LittleEndian.PutUint32(raw[StaticBatchMaterialSlotOffset:], math.Float32bits(matSlotF))
		if wp.X < b.wmin.X {
			b.wmin.X = wp.X
		}
		if wp.Y < b.wmin.Y {
			b.wmin.Y = wp.Y
		}
		if wp.Z < b.wmin.Z {
			b.wmin.Z = wp.Z
		}
		if wp.X > b.wmax.X {
			b.wmax.X = wp.X
		}
		if wp.Y > b.wmax.Y {
			b.wmax.Y = wp.Y
		}
		if wp.Z > b.wmax.Z {
			b.wmax.Z = wp.Z
		}
		return id
	}

	getBatch := func(key staticBatchKey) *staticBatchAcc {
		b := batches[key]
		if b == nil {
			b = &staticBatchAcc{
				key:  key,
				wmin: math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32},
				wmax: math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32},
			}
			batches[key] = b
		}
		return b
	}

	for i := range sources {
		src := &sources[i]
		pos := src.Mesh.Positions
		norms := src.Mesh.Normals
		uvs := src.Mesh.UVs
		idx := src.Mesh.Indices
		hasNorm := len(norms) == len(pos)
		hasUV := len(uvs) == len(pos)

		world := src.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		nm4 := math3d.Mat4Identity()
		if nm, ok := math3d.NormalMatrix(world); ok {
			nm4 = math3d.Mat4{
				nm[0], nm[1], nm[2], 0,
				nm[3], nm[4], nm[5], 0,
				nm[6], nm[7], nm[8], 0,
				0, 0, 0, 1,
			}
		}
		c0 := math3d.Vec3{X: world[0], Y: world[1], Z: world[2]}
		c1 := math3d.Vec3{X: world[4], Y: world[5], Z: world[6]}
		c2 := math3d.Vec3{X: world[8], Y: world[9], Z: world[10]}
		flipWinding := c0.Cross(c1).Dot(c2) < 0

		cellX := float64(src.CellX)
		if cellX <= 0 {
			cellX = float64(defCellX)
		}
		cellZ := float64(src.CellZ)
		if cellZ <= 0 {
			cellZ = float64(defCellZ)
		}
		unsplit := src.NoSplit

		invCX := 1.0 / cellX
		invCZ := 1.0 / cellZ
		offX := float64(opts.CellOffsetX)
		offZ := float64(opts.CellOffsetZ)
		gridCoord := func(x, z float64) (int32, int32) {
			if unsplit {
				return 0, 0
			}
			return int32(math.Floor((x + offX) * invCX)), int32(math.Floor((z + offZ) * invCZ))
		}

		localBounds := src.LocalBounds
		if localBounds.Empty() {
			localBounds = src.Mesh.Bounds()
		}
		worldBounds := localBounds.Transform(world)
		gx0, gz0 := gridCoord(float64(worldBounds.Min.X), float64(worldBounds.Min.Z))
		gx1, gz1 := gridCoord(float64(worldBounds.Max.X), float64(worldBounds.Max.Z))

		if len(remapStamp) < len(pos) {
			remapStamp = make([]uint32, len(pos))
			remapIdx = make([]uint32, len(pos))
		}
		matSlotF := float32(src.MaterialSlot)
		triCount := len(idx) / 3
		if len(idx) == 0 {
			triCount = len(pos) / 3
		}

		addTri := func(key staticBatchKey, i0, i1, i2 uint32, useRemap bool) {
			if flipWinding {
				i1, i2 = i2, i1
			}
			b := getBatch(key)
			verts := [3]uint32{i0, i1, i2}
			var outIdx [3]uint32
			for k, vi := range verts {
				if useRemap && remapStamp[vi] == curStamp {
					outIdx[k] = remapIdx[vi]
					continue
				}
				wp := world.TransformPoint(pos[vi])
				wn := math3d.Vec3{X: 0, Y: 1, Z: 0}
				if hasNorm {
					n := norms[vi]
					tn := math3d.Vec3{
						X: nm4[0]*n.X + nm4[4]*n.Y + nm4[8]*n.Z,
						Y: nm4[1]*n.X + nm4[5]*n.Y + nm4[9]*n.Z,
						Z: nm4[2]*n.X + nm4[6]*n.Y + nm4[10]*n.Z,
					}
					if tn.LenSq() > 1e-12 {
						wn = tn.Norm()
					}
				}
				var uv math3d.Vec2
				if hasUV {
					uv = uvs[vi]
				}
				nid := appendVert(b, wp, wn, uv, matSlotF)
				if useRemap {
					remapStamp[vi] = curStamp
					remapIdx[vi] = nid
				}
				outIdx[k] = nid
			}
			b.indices = append(b.indices, outIdx[0], outIdx[1], outIdx[2])
			b.triCnt++
		}

		if gx0 == gx1 && gz0 == gz1 {
			curStamp++
			if curStamp == 0 {
				clear(remapStamp)
				curStamp = 1
			}
			key := staticBatchKey{
				pipe:     src.Pipeline,
				cat:      src.Category,
				flags:    src.Flags,
				textures: src.Textures,
				gx:       gx0,
				gz:       gz0,
				unsplit:  unsplit,
			}
			for t := range triCount {
				var i0, i1, i2 uint32
				if len(idx) > 0 {
					i0, i1, i2 = idx[t*3], idx[t*3+1], idx[t*3+2]
				} else {
					i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
				}
				addTri(key, i0, i1, i2, len(idx) > 0)
			}
		} else {
			for t := range triCount {
				var i0, i1, i2 uint32
				if len(idx) > 0 {
					i0, i1, i2 = idx[t*3], idx[t*3+1], idx[t*3+2]
				} else {
					i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
				}
				wp0 := world.TransformPoint(pos[i0])
				wp1 := world.TransformPoint(pos[i1])
				wp2 := world.TransformPoint(pos[i2])
				cxp := float64(wp0.X+wp1.X+wp2.X) * (1.0 / 3.0)
				czp := float64(wp0.Z+wp1.Z+wp2.Z) * (1.0 / 3.0)
				gx, gz := gridCoord(cxp, czp)
				key := staticBatchKey{
					pipe:     src.Pipeline,
					cat:      src.Category,
					flags:    src.Flags,
					textures: src.Textures,
					gx:       gx,
					gz:       gz,
					unsplit:  unsplit,
				}
				addTri(key, i0, i1, i2, false)
			}
		}
	}

	keys := make([]staticBatchKey, 0, len(batches))
	for k, b := range batches {
		if b.triCnt > 0 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.pipe != b.pipe {
			return a.pipe < b.pipe
		}
		if a.textures != b.textures {
			return lessStaticTextureKey(a.textures, b.textures)
		}
		if a.unsplit != b.unsplit {
			return !a.unsplit && b.unsplit
		}
		if a.gz != b.gz {
			return a.gz < b.gz
		}
		if a.gx != b.gx {
			return a.gx < b.gx
		}
		if a.cat != b.cat {
			return a.cat < b.cat
		}
		return a.flags < b.flags
	})

	out := &StaticMegaBatch{
		draws: make([]StaticBatchDraw, 0, len(keys)),
	}

	type pendingDraw struct {
		key        staticBatchKey
		acc        *staticBatchAcc
		firstIndex uint32
	}
	var (
		pageVBytes  []byte
		pageIBytes  []byte
		pageVertCnt uint32
		pagePending []pendingDraw
	)

	flushPage := func() error {
		if len(pagePending) == 0 || len(pageVBytes) == 0 || len(pageIBytes) == 0 {
			return nil
		}
		pageIdx := len(out.pages)
		vbLabel := fmt.Sprintf("%s.page_%d.vb", label, pageIdx)
		ibLabel := fmt.Sprintf("%s.page_%d.ib", label, pageIdx)
		vb, err := dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    vbLabel,
			Size:     uint64(len(pageVBytes)),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     pageVBytes,
			Retained: opts.Retained,
		})
		if err != nil {
			return err
		}
		ib, err := dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    ibLabel,
			Size:     uint64(len(pageIBytes)),
			Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
			Data:     pageIBytes,
			Retained: opts.Retained,
		})
		if err != nil {
			_ = vb.Close()
			return err
		}
		vbTrack := trackGPUResource(cx, GPUResource{
			Label: vbLabel,
			Kind:  GPUResourceBuffer,
			Bytes: vb.Size(),
			Owner: "static_mega_batch",
		})
		ibTrack := trackGPUResource(cx, GPUResource{
			Label: ibLabel,
			Kind:  GPUResourceBuffer,
			Bytes: ib.Size(),
			Owner: "static_mega_batch",
		})
		out.pages = append(out.pages, StaticMegaPage{
			VB:          vb,
			IB:          ib,
			VertexCount: pageVertCnt,
			IndexCount:  uint32(len(pageIBytes) / 4),
			vbTrackID:   vbTrack,
			ibTrackID:   ibTrack,
		})
		out.totalBytes += vb.Size() + ib.Size()

		for _, pd := range pagePending {
			b := pd.acc
			k := pd.key
			center := b.wmin.Add(b.wmax).Scale(0.5)
			radius := b.wmax.Sub(b.wmin).Len() * 0.5
			out.draws = append(out.draws, StaticBatchDraw{
				PageIndex:  pageIdx,
				VB:         vb,
				IB:         ib,
				FirstIndex: pd.firstIndex,
				IndexCount: uint32(len(b.indices)),
				TriCount:   b.triCnt,
				Bounds:     math3d.AABB{Min: b.wmin, Max: b.wmax},
				Center:     center,
				Radius:     radius,
				Pipeline:   k.pipe,
				Category:   k.cat,
				Flags:      k.flags,
				Textures:   k.textures,
				CellX:      k.gx,
				CellZ:      k.gz,
			})
		}

		pagePending = pagePending[:0]
		pageVBytes = nil
		pageIBytes = nil
		pageVertCnt = 0
		return nil
	}

	for _, k := range keys {
		b := batches[k]
		needIB := len(b.indices) * 4
		exceedsPage := len(pageVBytes) > 0 && (len(pageVBytes)+len(b.vbytes) > pageBytes ||
			len(pageIBytes)+needIB > pageBytes ||
			uint64(pageVertCnt)+uint64(b.vertCnt) > math.MaxUint32)
		if exceedsPage {
			if err := flushPage(); err != nil {
				_ = out.Close()
				return nil, err
			}
		}
		if pageVBytes == nil {
			pageVBytes = make([]byte, 0, min(pageBytes, max(len(b.vbytes), 64*1024)))
			pageIBytes = make([]byte, 0, min(pageBytes, max(needIB, 32*1024)))
		}
		baseVert := pageVertCnt
		firstIdx := uint32(len(pageIBytes) / 4)
		pageVBytes = append(pageVBytes, b.vbytes...)
		pageVertCnt += b.vertCnt
		off := len(pageIBytes)
		needTotal := off + needIB
		if cap(pageIBytes) < needTotal {
			grown := make([]byte, needTotal, max(cap(pageIBytes)*2, needTotal))
			copy(grown, pageIBytes)
			pageIBytes = grown
		} else {
			pageIBytes = pageIBytes[:needTotal]
		}
		for ii, v := range b.indices {
			binary.LittleEndian.PutUint32(pageIBytes[off+ii*4:off+ii*4+4], baseVert+v)
		}
		out.totalVerts += int(b.vertCnt)
		out.totalTris += b.triCnt
		b.vbytes = nil
		pagePending = append(pagePending, pendingDraw{
			key:        k,
			acc:        b,
			firstIndex: firstIdx,
		})
	}
	if err := flushPage(); err != nil {
		_ = out.Close()
		return nil, err
	}
	return out, nil
}

// Pages returns the allocated mega-buffer pages in b.
func (b *StaticMegaBatch) Pages() []StaticMegaPage {
	if b == nil {
		return nil
	}
	return b.pages
}

// PageCount returns the number of mega-buffer pages in b.
func (b *StaticMegaBatch) PageCount() int {
	if b == nil {
		return 0
	}
	return len(b.pages)
}

// Draws returns the sorted draw ranges in b.
func (b *StaticMegaBatch) Draws() []StaticBatchDraw {
	if b == nil {
		return nil
	}
	return b.draws
}

// DrawCount returns the number of merged draw ranges in b.
func (b *StaticMegaBatch) DrawCount() int {
	if b == nil {
		return 0
	}
	return len(b.draws)
}

// TotalVertices returns the total pre-transformed vertex count across all pages.
func (b *StaticMegaBatch) TotalVertices() int {
	if b == nil {
		return 0
	}
	return b.totalVerts
}

// TotalTriangles returns the total triangle count across all draws.
func (b *StaticMegaBatch) TotalTriangles() int {
	if b == nil {
		return 0
	}
	return b.totalTris
}

// ByteSize returns the combined GPU vertex and index buffer bytes held by b.
func (b *StaticMegaBatch) ByteSize() uint64 {
	if b == nil {
		return 0
	}
	return b.totalBytes
}

// Valid reports whether b is non-nil and every allocated mega-buffer page is live.
func (b *StaticMegaBatch) Valid() bool {
	if b == nil {
		return false
	}
	for i := range b.pages {
		p := &b.pages[i]
		if p.VB == nil || !p.VB.Valid() || p.IB == nil || !p.IB.Valid() {
			return false
		}
	}
	return true
}

// Close releases every mega-buffer page immediately. It is safe to call more than once.
func (b *StaticMegaBatch) Close() error {
	if b == nil {
		return nil
	}
	var err error
	for i := range b.pages {
		p := &b.pages[i]
		untrackGPUResource(p.vbTrackID)
		untrackGPUResource(p.ibTrackID)
		p.vbTrackID = 0
		p.ibTrackID = 0
		if p.VB != nil {
			err = errors.Join(err, p.VB.Close())
			p.VB = nil
		}
		if p.IB != nil {
			err = errors.Join(err, p.IB.Close())
			p.IB = nil
		}
	}
	b.pages = nil
	b.draws = nil
	b.totalBytes = 0
	return err
}

// AABBDistanceSq returns the squared Euclidean distance from point p to axis-aligned box b (0 when p lies inside b).
func AABBDistanceSq(p math3d.Vec3, b math3d.AABB) float32 {
	var dx, dy, dz float32
	if p.X < b.Min.X {
		dx = b.Min.X - p.X
	} else if p.X > b.Max.X {
		dx = p.X - b.Max.X
	}
	if p.Y < b.Min.Y {
		dy = b.Min.Y - p.Y
	} else if p.Y > b.Max.Y {
		dy = p.Y - b.Max.Y
	}
	if p.Z < b.Min.Z {
		dz = b.Min.Z - p.Z
	} else if p.Z > b.Max.Z {
		dz = p.Z - b.Max.Z
	}
	return dx*dx + dy*dy + dz*dz
}

// StaticCullParams configures [StaticMegaBatch.FilterVisible].
type StaticCullParams struct {
	ViewProj math3d.Mat4
	Eye      math3d.Vec3
	// FrustumNO opts into [-1, 1] OpenGL clip-Z frustum extraction instead of the default [0, 1] WebGPU/Metal extraction.
	FrustumNO bool
	// CategoryMaxDist optionally culls non-pinned batches by Category when int(Category) < len(CategoryMaxDist),
	// d := CategoryMaxDist[Category] > 0, and AABBDistanceSq(Eye, Bounds) > d^2.
	CategoryMaxDist []float32
	// MinScreenRatio optionally culls non-pinned batches whose projected diameter ratio (2 * Radius / dist) falls below
	// MinScreenRatio beyond MinScreenDist (using VisibleByScreenRatio). When MaxScreenCullRadius > 0, only batches with
	// Radius <= MaxScreenCullRadius are subject to screen-ratio culling.
	MinScreenRatio      float32
	MinScreenDist       float32
	MaxScreenCullRadius float32
	// Occluder optionally performs software Hi-Z occlusion culling against ViewProj on surviving batches without StaticFlagPinned or StaticFlagSkipOcclusion.
	Occluder *OcclusionBuffer
}

// StaticCullStats records draw and triangle counts across each stage of [StaticMegaBatch.FilterVisible].
type StaticCullStats struct {
	TotalDraws          int
	VisibleDraws        int
	VisibleTris         int
	FrustumCulled       int
	DistanceCulled      int
	ScreenSizeCulled    int
	OcclusionCulled     int
	OcclusionCulledTris int
}

// StaticVisibleSet holds reusable per-pipeline draw index slices populated by [StaticMegaBatch.FilterVisible].
type StaticVisibleSet struct {
	ByPipeline [StaticPipelineCount][]int
	Stats      StaticCullStats
}

// Reset clears every pipeline slice in s while retaining underlying slice capacities for zero-allocation reuse.
func (s *StaticVisibleSet) Reset() {
	if s == nil {
		return
	}
	for i := range s.ByPipeline {
		s.ByPipeline[i] = s.ByPipeline[i][:0]
	}
	s.Stats = StaticCullStats{}
}

// DrawsFor returns the visible draw indices into [StaticMegaBatch.Draws] for pipeline k.
func (s *StaticVisibleSet) DrawsFor(k StaticPipelineKind) []int {
	if s == nil || k >= StaticPipelineCount {
		return nil
	}
	return s.ByPipeline[k]
}

// FilterVisible evaluates frustum, per-category AABB distance, projected screen-size ratio, and software Hi-Z occlusion culling
// over b's draws, writing surviving draw indices bucketed by [StaticPipelineKind] into dst (allocating dst if nil).
func (b *StaticMegaBatch) FilterVisible(params StaticCullParams, dst *StaticVisibleSet) *StaticVisibleSet {
	if dst == nil {
		dst = &StaticVisibleSet{}
	} else {
		dst.Reset()
	}
	if b == nil || len(b.draws) == 0 {
		return dst
	}

	var frustum math3d.Frustum
	if params.FrustumNO {
		frustum = math3d.FrustumFromMat4NO(params.ViewProj)
	} else {
		frustum = math3d.FrustumFromMat4(params.ViewProj)
	}
	fc := newFrustumCullerFromFrustum(frustum)

	occ := params.Occluder
	occActive := occ != nil && occ.prepareForView(&params.ViewProj)
	eye := params.Eye
	catMaxDist := params.CategoryMaxDist
	var catMaxDistSqStack [16]float32
	catSqLen := min(len(catMaxDist), len(catMaxDistSqStack))
	for ci := range catSqLen {
		if lim := catMaxDist[ci]; lim > 0 {
			catMaxDistSqStack[ci] = lim * lim
		}
	}
	minRatio := params.MinScreenRatio
	minDist := params.MinScreenDist
	maxScreenR := params.MaxScreenCullRadius
	checkScreen := minRatio > 0
	var invMinRatio float32
	if checkScreen {
		invMinRatio = 1.0 / minRatio
	}
	eyeFinite := finite3(eye)
	screenParamsFinite := finite(minRatio) && finite(minDist)
	effMinDist := max(minDist, float32(0))
	effMinDistSq := effMinDist * effMinDist

	dst.Stats.TotalDraws = len(b.draws)
	for i := range b.draws {
		d := &b.draws[i]
		if !fc.intersectsAABB(d.Bounds) {
			dst.Stats.FrustumCulled++
			continue
		}
		if (d.Flags & StaticFlagPinned) == 0 {
			cat := int(d.Category)
			if cat < catSqLen {
				if limSq := catMaxDistSqStack[cat]; limSq > 0 && AABBDistanceSq(eye, d.Bounds) > limSq {
					dst.Stats.DistanceCulled++
					continue
				}
			} else if cat < len(catMaxDist) {
				if lim := catMaxDist[cat]; lim > 0 && AABBDistanceSq(eye, d.Bounds) > lim*lim {
					dst.Stats.DistanceCulled++
					continue
				}
			}
			if checkScreen && (maxScreenR <= 0 || d.Radius <= maxScreenR) {
				if !eyeFinite || !screenParamsFinite || !finite3(d.Center) || !finite(d.Radius) {
					dst.Stats.ScreenSizeCulled++
					continue
				}
				var maxDistSq float32
				if d.Radius > 0 {
					maxDist := d.Radius * invMinRatio
					if maxDist < effMinDist {
						maxDistSq = effMinDistSq
					} else {
						maxDistSq = maxDist * maxDist
					}
				} else {
					maxDistSq = effMinDistSq
				}
				dx := d.Center.X - eye.X
				dy := d.Center.Y - eye.Y
				dz := d.Center.Z - eye.Z
				if dx*dx+dy*dy+dz*dz > maxDistSq {
					dst.Stats.ScreenSizeCulled++
					continue
				}
			}
			if occActive && (d.Flags&StaticFlagSkipOcclusion) == 0 && !occ.testAABBPrepared(d.Bounds, &params.ViewProj) {
				dst.Stats.OcclusionCulled++
				dst.Stats.OcclusionCulledTris += d.TriCount
				continue
			}
		}
		if d.Pipeline < StaticPipelineCount {
			dst.ByPipeline[d.Pipeline] = append(dst.ByPipeline[d.Pipeline], i)
		}
		dst.Stats.VisibleDraws++
		dst.Stats.VisibleTris += d.TriCount
	}
	return dst
}
