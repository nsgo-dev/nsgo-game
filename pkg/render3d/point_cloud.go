package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidPointCloud is wrapped by validation and lifecycle errors returned
// by [PointCloud], [UploadPointCloud], [GPUPointCloud], [PointsMaterial], and
// [PointsPipeline].
var ErrInvalidPointCloud = errors.New("render3d: invalid point cloud")

// DefaultPointSize is the default point diameter used when
// [PointsMaterial.Size] is zero (4 screen pixels when SizeAttenuation is false,
// or 4 world units when SizeAttenuation is true).
const DefaultPointSize float32 = 4.0

// Compact 32-byte per-point GPU vertex layout shared by both the instanced
// quad-expansion pipeline (slot 1, StepInstance) and the 1 px hardware
// TopologyPointList fast path (slot 0, StepVertex).
const (
	// PointCloudStride is the byte size of one packed GPU point record:
	// position (12 bytes) + size multiplier (4 bytes) + linear RGBA color (16 bytes).
	PointCloudStride = 32

	PointCloudPosSizeOffset = 0
	PointCloudColorOffset   = 16

	pointQuadVertexStride = 16

	pointsUniformSize          = 144 // mat4(64) + tint(16) + emissive(16) + params(16) + style(16) + extra(16)
	pointsDefaultRingCap       = 64
	pointsMaxUnframedRingCap   = 256
	pointsMaxUnframedRetired   = 16
	pointCloudMaxUnframedRet   = 8
	pointCloudResourceOwner    = "point_cloud"
)

// PointQuadVertexLayout returns the slot-0 per-vertex layout for the shared
// 4-vertex camera-aligned point quad used by [PointsQuadWGSL]:
// @location(0) corner (vec2<f32> in {-0.5, +0.5}) and @location(1) uv (vec2<f32>).
func PointQuadVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   pointQuadVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x2, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x2, Offset: 8, Location: 1},
		},
	}
}

// PointCloudInstanceVertexLayout returns the slot-1 per-instance layout
// matching [GPUPointCloud.Buffer] and [PointsQuadWGSL]:
// @location(2) pos_size (vec4<f32>) and @location(3) color (vec4<f32>, linear RGBA).
func PointCloudInstanceVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   PointCloudStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: PointCloudPosSizeOffset, Location: 2},
			{Format: gpu.VertexFloat32x4, Offset: PointCloudColorOffset, Location: 3},
		},
	}
}

// PointCloudVertexLayout returns the slot-0 per-vertex layout for the 1 px
// hardware [gpu.TopologyPointList] fast path ([PointsListWGSL]):
// @location(0) pos_size (vec4<f32>) and @location(1) color (vec4<f32>, linear RGBA).
func PointCloudVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   PointCloudStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: PointCloudPosSizeOffset, Location: 0},
			{Format: gpu.VertexFloat32x4, Offset: PointCloudColorOffset, Location: 1},
		},
	}
}

// PointCloud holds CPU-side 3D point cloud data ready to upload via
// [UploadPointCloud] or stream into an existing [GPUPointCloud.Update].
//
// Positions is required. Colors (sRGB 8-bit RGBA), LinearColors (linear float32
// RGBA, taking precedence over Colors when non-empty), and Sizes (per-point
// size multiplier applied to [PointsMaterial.Size], defaulting to 1.0 per point
// when empty) are optional.
type PointCloud struct {
	Positions    []math3d.Vec3
	Colors       []color.RGBA
	LinearColors [][4]float32
	Sizes        []float32
}

// NewPointCloud returns a [PointCloud] with the given 3D positions.
func NewPointCloud(positions []math3d.Vec3) PointCloud {
	return PointCloud{Positions: positions}
}

// NewColoredPointCloud returns a [PointCloud] with positions and per-point sRGB
// 8-bit RGBA colors.
func NewColoredPointCloud(positions []math3d.Vec3, colors []color.RGBA) PointCloud {
	return PointCloud{Positions: positions, Colors: colors}
}

// NewLinearColoredPointCloud returns a [PointCloud] with positions and
// per-point linear float32 RGBA colors.
func NewLinearColoredPointCloud(positions []math3d.Vec3, colors [][4]float32) PointCloud {
	return PointCloud{Positions: positions, LinearColors: colors}
}

// Count returns the number of points in c.
func (c PointCloud) Count() int {
	return len(c.Positions)
}

// Bounds returns the axis-aligned bounding box enclosing c's finite positions,
// or [math3d.AABBEmpty] when c has none.
func (c PointCloud) Bounds() math3d.AABB {
	box := math3d.AABBEmpty()
	for _, p := range c.Positions {
		if finite3(p) {
			box = box.ExpandPoint(p)
		}
	}
	return box
}

// Validate checks that c has non-empty finite positions, matching optional
// attribute lengths, finite linear colors, and finite non-negative per-point
// sizes. Every error wraps [ErrInvalidPointCloud].
func (c PointCloud) Validate() error {
	n := len(c.Positions)
	if n == 0 {
		return fmt.Errorf("%w: no positions", ErrInvalidPointCloud)
	}
	if uint64(n) > math.MaxUint32 {
		return fmt.Errorf("%w: %d positions exceed uint32 range", ErrInvalidPointCloud, n)
	}
	for i, p := range c.Positions {
		if !finite3(p) {
			return fmt.Errorf("%w: position %d is not finite", ErrInvalidPointCloud, i)
		}
	}
	if len(c.Colors) != 0 && len(c.Colors) != n {
		return fmt.Errorf("%w: %d colors for %d positions", ErrInvalidPointCloud, len(c.Colors), n)
	}
	if len(c.LinearColors) != 0 && len(c.LinearColors) != n {
		return fmt.Errorf("%w: %d linear colors for %d positions", ErrInvalidPointCloud, len(c.LinearColors), n)
	}
	for i, col := range c.LinearColors {
		if !finite(col[0]) || !finite(col[1]) || !finite(col[2]) || !finite(col[3]) {
			return fmt.Errorf("%w: linear color %d is not finite", ErrInvalidPointCloud, i)
		}
	}
	if len(c.Sizes) != 0 && len(c.Sizes) != n {
		return fmt.Errorf("%w: %d sizes for %d positions", ErrInvalidPointCloud, len(c.Sizes), n)
	}
	for i, s := range c.Sizes {
		if !finite(s) || s < 0 {
			return fmt.Errorf("%w: size %d = %v must be finite and >= 0", ErrInvalidPointCloud, i, s)
		}
	}
	return nil
}

func (c PointCloud) pointLinearColor(i int) [4]float32 {
	if len(c.LinearColors) == len(c.Positions) && i < len(c.LinearColors) {
		return c.LinearColors[i]
	}
	if len(c.Colors) == len(c.Positions) && i < len(c.Colors) {
		col := c.Colors[i]
		return [4]float32{
			srgbToLinear32(float32(col.R) / 255.0),
			srgbToLinear32(float32(col.G) / 255.0),
			srgbToLinear32(float32(col.B) / 255.0),
			float32(col.A) / 255.0,
		}
	}
	return [4]float32{1, 1, 1, 1}
}

func (c PointCloud) pointSize(i int) float32 {
	if len(c.Sizes) == len(c.Positions) && i < len(c.Sizes) {
		return c.Sizes[i]
	}
	return 1.0
}

func packPointCloud(dst []byte, c PointCloud) ([]byte, float32) {
	n := len(c.Positions)
	need := n * PointCloudStride
	if cap(dst) < need {
		dst = make([]byte, need)
	} else {
		dst = dst[:need]
	}
	var maxSize float32
	if len(c.Sizes) == 0 {
		maxSize = 1.0
	}
	for i, p := range c.Positions {
		sz := c.pointSize(i)
		if sz > maxSize {
			maxSize = sz
		}
		col := c.pointLinearColor(i)
		r := dst[i*PointCloudStride:]
		binary.LittleEndian.PutUint32(r[0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(r[4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(r[8:], math.Float32bits(p.Z))
		binary.LittleEndian.PutUint32(r[12:], math.Float32bits(sz))
		binary.LittleEndian.PutUint32(r[16:], math.Float32bits(col[0]))
		binary.LittleEndian.PutUint32(r[20:], math.Float32bits(col[1]))
		binary.LittleEndian.PutUint32(r[24:], math.Float32bits(col[2]))
		binary.LittleEndian.PutUint32(r[28:], math.Float32bits(col[3]))
	}
	return dst, maxSize
}

// PointCloudUpload configures [UploadPointCloud].
type PointCloudUpload struct {
	// Label names the GPU buffer and render3d.Resources() entries.
	Label string
	// Retained opts the allocated GPU buffer into automatic restoration across
	// GPU device loss.
	Retained bool
}

type gpuPointCloudRetiredBuf struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
}

// GPUPointCloud holds a compact 32-byte-per-point GPU vertex/instance buffer
// uploaded from a [PointCloud]. It supports in-place updates when the new point
// count fits within the current buffer capacity and transparent buffer growth
// with deferred retirement when more points are uploaded via
// [GPUPointCloud.Update].
//
// Use GPUPointCloud from the engine goroutine, like the [gpu.Device] it came from.
type GPUPointCloud struct {
	cx            *core.Scope
	scope         *core.Scope
	bufScope      *core.Scope
	label         string
	retained      bool
	buf           *gpu.Buffer
	trackID       uint64
	count         uint32
	capacity      uint32
	capacityBytes uint64
	maxPointSize  float32
	bounds        math3d.AABB
	scratch       []byte
	retired       []gpuPointCloudRetiredBuf
	frameStarted  bool
	closed        bool
}

// UploadPointCloud validates cloud and uploads its packed 32-byte-per-point GPU
// buffer on dev, scoped to cx. All GPU bytes are tracked in [Resources] under
// owner "point_cloud".
func UploadPointCloud(cx *core.Scope, dev *gpu.Device, cloud PointCloud, opts PointCloudUpload) (*GPUPointCloud, error) {
	if err := cloud.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPointCloud)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.point_cloud"
	}

	data, maxSize := packPointCloud(nil, cloud)
	sc := ownedChildScope(cx)
	bufSc := ownedChildScope(sc)

	g := &GPUPointCloud{
		cx:           cx,
		scope:        sc,
		bufScope:     bufSc,
		label:        label,
		retained:     opts.Retained,
		count:        uint32(len(cloud.Positions)),
		capacity:     uint32(len(cloud.Positions)),
		maxPointSize: maxSize,
		bounds:       cloud.Bounds(),
		scratch:      data,
	}

	var err error
	runInScope(bufSc, func() {
		g.buf, err = dev.CreateBuffer(bufSc, gpu.BufferDesc{
			Label:    label + ".points",
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     data,
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		g.capacityBytes = g.buf.Size()
		g.trackID = trackGPUResource(bufSc, GPUResource{
			Label: label + ".points",
			Kind:  GPUResourceBuffer,
			Bytes: g.buf.Size(),
			Owner: pointCloudResourceOwner,
		})
	})
	if err != nil {
		_ = g.Close()
		return nil, err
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

// Update validates cloud and uploads its points into g. When len(cloud.Positions)
// fits within g's current GPU buffer capacity, Update writes in place via
// dev.WriteBuffer with zero GPU reallocation; otherwise it allocates a larger
// buffer (preserving g's previous buffer on error) and defers closing the old
// buffer until [GPUPointCloud.BeginFrame] or [GPUPointCloud.Close].
//
// Call Update between submitted frames rather than between render passes in the
// same command encoder, because in-place WriteBuffer overwrites the buffer
// contents observed by earlier draws in the same submission. Call
// [GPUPointCloud.BeginFrame] once per frame after submitting commands to release
// buffers retired by growth reallocations.
func (g *GPUPointCloud) Update(dev *gpu.Device, cloud PointCloud) error {
	if g == nil || g.closed {
		return fmt.Errorf("%w: GPUPointCloud is nil or closed", ErrInvalidPointCloud)
	}
	if err := cloud.Validate(); err != nil {
		return err
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if g.cx != nil && g.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidPointCloud)
	}

	data, maxSize := packPointCloud(g.scratch, cloud)
	g.scratch = data
	needBytes := uint64(len(data))

	if g.buf != nil && g.buf.Valid() && needBytes <= g.capacityBytes {
		dev.WriteBuffer(g.buf, 0, data)
		g.count = uint32(len(cloud.Positions))
		g.maxPointSize = maxSize
		g.bounds = cloud.Bounds()
		return nil
	}

	newCap := uint64(g.capacity) * 2
	if newCap < uint64(len(cloud.Positions)) {
		newCap = uint64(len(cloud.Positions))
	}
	if newCap > math.MaxUint32 {
		newCap = math.MaxUint32
	}
	allocBytes := newCap * PointCloudStride

	nextScope := ownedChildScope(g.scope)
	var (
		nextBuf     *gpu.Buffer
		nextTrackID uint64
		err         error
	)
	runInScope(nextScope, func() {
		nextBuf, err = dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    g.label + ".points",
			Size:     allocBytes,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: g.retained,
		})
		if err != nil {
			return
		}
		dev.WriteBuffer(nextBuf, 0, data)
		nextTrackID = trackGPUResource(nextScope, GPUResource{
			Label: g.label + ".points",
			Kind:  GPUResourceBuffer,
			Bytes: nextBuf.Size(),
			Owner: pointCloudResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(nextTrackID)
		if nextBuf != nil {
			_ = nextBuf.Close()
		}
		disposeScope(nextScope)
		return err
	}

	if g.buf != nil || g.trackID != 0 || g.bufScope != nil {
		g.retired = append(g.retired, gpuPointCloudRetiredBuf{
			scope:   g.bufScope,
			buf:     g.buf,
			trackID: g.trackID,
		})
		if !g.frameStarted && len(g.retired) > pointCloudMaxUnframedRet {
			excess := len(g.retired) - pointCloudMaxUnframedRet
			for i := range excess {
				_ = closeGPUPointCloudRetiredBuf(&g.retired[i])
			}
			copy(g.retired, g.retired[excess:])
			clear(g.retired[len(g.retired)-excess:])
			g.retired = g.retired[:len(g.retired)-excess]
		}
	}

	g.bufScope = nextScope
	g.buf = nextBuf
	g.trackID = nextTrackID
	g.count = uint32(len(cloud.Positions))
	g.capacity = uint32(newCap)
	g.capacityBytes = nextBuf.Size()
	g.maxPointSize = maxSize
	g.bounds = cloud.Bounds()
	return nil
}

func closeGPUPointCloudRetiredBuf(r *gpuPointCloudRetiredBuf) error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
		r.buf = nil
	}
	disposeScope(r.scope)
	r.scope = nil
	return err
}

func (g *GPUPointCloud) drainRetired() error {
	var err error
	for i := range g.retired {
		err = errors.Join(err, closeGPUPointCloudRetiredBuf(&g.retired[i]))
	}
	g.retired = g.retired[:0]
	return err
}

// BeginFrame releases any previous GPU point buffers retired by earlier
// growth reallocations in [GPUPointCloud.Update]. Call once per frame after
// submitting the previous frame's commands.
func (g *GPUPointCloud) BeginFrame() {
	if g == nil || g.closed {
		return
	}
	g.frameStarted = true
	_ = g.drainRetired()
}

// MaxPointSize returns the maximum per-point size multiplier in g (1.0 when no
// per-point Sizes were supplied, or 0 for a nil receiver).
func (g *GPUPointCloud) MaxPointSize() float32 {
	if g == nil {
		return 0
	}
	return g.maxPointSize
}

// Buffer returns the packed 32-byte-per-point GPU vertex/instance buffer.
func (g *GPUPointCloud) Buffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.buf
}

// Count returns the number of points currently stored in g.
func (g *GPUPointCloud) Count() uint32 {
	if g == nil {
		return 0
	}
	return g.count
}

// Capacity returns the point capacity of g's current GPU buffer before
// [GPUPointCloud.Update] must reallocate.
func (g *GPUPointCloud) Capacity() uint32 {
	if g == nil {
		return 0
	}
	return g.capacity
}

// Bounds returns the object-space bounding box of the uploaded point cloud.
func (g *GPUPointCloud) Bounds() math3d.AABB {
	if g == nil {
		return math3d.AABBEmpty()
	}
	return g.bounds
}

// ByteSize returns the GPU buffer memory held by g in bytes.
func (g *GPUPointCloud) ByteSize() uint64 {
	if g == nil || g.buf == nil {
		return 0
	}
	return g.buf.Size()
}

// Valid reports whether g's GPU buffer is open and live.
func (g *GPUPointCloud) Valid() bool {
	return g != nil && !g.closed && g.buf.Valid()
}

// Close releases g's GPU buffer and untracks it from [Resources]. Safe to call
// multiple times or on a nil receiver.
func (g *GPUPointCloud) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	g.count = 0
	g.capacity = 0
	g.capacityBytes = 0
	untrackGPUResource(g.trackID)
	g.trackID = 0
	var err error
	err = errors.Join(err, g.drainRetired())
	if g.buf != nil {
		err = errors.Join(err, g.buf.Close())
		g.buf = nil
	}
	disposeScope(g.bufScope)
	g.bufScope = nil
	disposeScope(g.scope)
	g.scope = nil
	g.scratch = nil
	return err
}

// ---------------------------------------------------------------------------
// PointsMaterial
// ---------------------------------------------------------------------------

// PointsMaterial configures how [PointsPipeline] shades and sizes a
// [GPUPointCloud].
//
// Start from [DefaultPointsMaterial] for sensible defaults (white tint, 4 px
// unattenuated square points, AlphaOpaque, alpha cutoff 0.5, depth test and
// depth write enabled).
type PointsMaterial struct {
	// Color is a linear RGBA tint multiplied with per-point color and optional
	// Texture texels. When Color and Emissive are both zero and AlphaMode is
	// AlphaOpaque, Color defaults to opaque white [1, 1, 1, 1].
	Color [4]float32
	// Emissive is an additive linear RGB term added after point-color * Color * texture.
	Emissive [3]float32
	// Size is the point diameter in screen pixels when SizeAttenuation is false,
	// or in world units when SizeAttenuation is true. Zero defaults to
	// [DefaultPointSize].
	Size float32
	// SizeAttenuation scales point diameter inversely with perspective camera
	// distance when true (world-space diameter), or maintains constant
	// screen-space pixel size when false.
	SizeAttenuation bool
	// Texture is an optional 2D sprite texture sampled across each point quad.
	// Nil uses the pipeline's 1x1 opaque white fallback.
	Texture *GPUTexture
	// Sampler is the optional sampler for Texture. Nil uses the pipeline's
	// linear clamp-to-edge default sampler.
	Sampler *GPUSampler
	// AlphaMode selects [AlphaOpaque], [AlphaMask], or [AlphaBlend].
	AlphaMode AlphaMode
	// AlphaCutoff discards fragments whose combined alpha is below AlphaCutoff
	// when AlphaMode is [AlphaMask].
	AlphaCutoff float32
	// CircleDisc shapes each point quad into an inscribed circular disc
	// (discarding quad corners outside radius 0.5).
	CircleDisc bool
	// SoftEdge enables pixel-accurate radial edge anti-aliasing when CircleDisc
	// is true and AlphaMode is [AlphaBlend]. Nil defaults to true for
	// AlphaBlend and false for AlphaOpaque / AlphaMask.
	SoftEdge *bool
	// DepthTest overrides depth testing; nil inherits the pipeline default
	// (enabled unless [PointsPipelineOptions.NoDepthTest] is set).
	DepthTest *bool
	// DepthWrite overrides depth writing; nil defaults to AlphaMode != AlphaBlend
	// (or [PointsPipelineOptions.DepthWrite] when specified).
	DepthWrite *bool
}

// DefaultPointsMaterial returns a [PointsMaterial] with opaque white tint,
// [DefaultPointSize], constant screen-space sizing, [AlphaOpaque], and 0.5
// alpha cutoff.
func DefaultPointsMaterial() PointsMaterial {
	return PointsMaterial{
		Color:       [4]float32{1, 1, 1, 1},
		Size:        DefaultPointSize,
		AlphaMode:   AlphaOpaque,
		AlphaCutoff: 0.5,
	}
}

// EffectiveSize returns m.Size when positive, or [DefaultPointSize] when zero.
func (m PointsMaterial) EffectiveSize() float32 {
	if m.Size <= 0 {
		return DefaultPointSize
	}
	return m.Size
}

// Validate checks that every numeric parameter in m is finite and within range,
// AlphaMode is recognized, and any non-nil Texture or Sampler handle is valid.
// Every error wraps [ErrInvalidPointCloud].
func (m PointsMaterial) Validate() error {
	for i := range 3 {
		if !finite(m.Color[i]) || m.Color[i] < 0 {
			return fmt.Errorf("%w: Color[%d] = %v must be finite and >= 0", ErrInvalidPointCloud, i, m.Color[i])
		}
	}
	if !finite(m.Color[3]) || m.Color[3] < 0 || m.Color[3] > 1 {
		return fmt.Errorf("%w: Color[3] = %v must be finite in [0, 1]", ErrInvalidPointCloud, m.Color[3])
	}
	for i := range 3 {
		if !finite(m.Emissive[i]) || m.Emissive[i] < 0 {
			return fmt.Errorf("%w: Emissive[%d] = %v must be finite and >= 0", ErrInvalidPointCloud, i, m.Emissive[i])
		}
	}
	if !finite(m.Size) || m.Size < 0 {
		return fmt.Errorf("%w: Size = %v must be finite and >= 0", ErrInvalidPointCloud, m.Size)
	}
	if !validAlphaMode(m.AlphaMode) {
		return fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidPointCloud, m.AlphaMode)
	}
	if !finite(m.AlphaCutoff) || m.AlphaCutoff < 0 || m.AlphaCutoff > 1 {
		return fmt.Errorf("%w: AlphaCutoff = %v must be finite in [0, 1]", ErrInvalidPointCloud, m.AlphaCutoff)
	}
	if m.Texture != nil && !m.Texture.Valid() {
		return fmt.Errorf("%w: Texture is not valid", ErrInvalidPointCloud)
	}
	if m.Sampler != nil && !m.Sampler.Valid() {
		return fmt.Errorf("%w: Sampler is not valid", ErrInvalidPointCloud)
	}
	return nil
}

// ---------------------------------------------------------------------------
// WGSL Shaders (Instanced Quad Expansion + 1 px TopologyPointList Fast Path)
// ---------------------------------------------------------------------------

const pointsUniformWGSL = `
struct PointsDrawUniform {
	model: mat4x4<f32>,
	tint: vec4<f32>,     // linear rgb, effective alpha
	emissive: vec4<f32>, // additive linear rgb, w=0
	params: vec4<f32>,   // x=res_x, y=res_y, z=size, w=size_attenuation_flag
	style: vec4<f32>,    // x=alpha_mode (0=opaque,1=mask,2=blend), y=alpha_cutoff, z=circle_disc, w=soft_edge
	extra: vec4<f32>,    // x=reversed_z_flag, y=sw_point_list_flag, z=0, w=0
}

@group(1) @binding(0) var<uniform> pts: PointsDrawUniform;

fn pts_linear_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(max(v, 1e-5), 1.0 / 2.4) - 0.055;
}

fn pts_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		pts_linear_to_srgb_ch(rgb.x),
		pts_linear_to_srgb_ch(rgb.y),
		pts_linear_to_srgb_ch(rgb.z),
	);
}
`

// PointsQuadWGSL implements portable sized 3D point clouds via instanced
// 4-vertex camera-aligned quad expansion across WebGPU, Metal, Vulkan, D3D12,
// GLES3, WebGL 2, and NSGo's software GPU.
//
// Bind groups:
//   - @group(0) @binding(0): [CameraWGSL] camera uniform block
//   - @group(1) @binding(0): dynamic-offset PointsDrawUniform
//   - @group(2) @binding(0..1): 2D sprite texture and sampler
const PointsQuadWGSL = CameraWGSL + pointsUniformWGSL + `
@group(2) @binding(0) var point_tex: texture_2d<f32>;
@group(2) @binding(1) var point_samp: sampler;

struct PointsQuadVertexIn {
	@location(0) corner: vec2<f32>,   // {-0.5, +0.5}
	@location(1) uv: vec2<f32>,       // [0, 1]
	@location(2) pos_size: vec4<f32>, // object pos.xyz, per-point size multiplier
	@location(3) color: vec4<f32>,    // linear RGBA
}

struct PointsQuadVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) local_pos: vec2<f32>, // [-0.5, +0.5]
	@location(3) diam_px: f32,
}

@vertex
fn vs_main(in: PointsQuadVertexIn) -> PointsQuadVertexOut {
	var out: PointsQuadVertexOut;
	out.color = in.color;
	out.uv = in.uv;
	out.local_pos = in.corner;
	out.diam_px = 0.0;

	let eff_size = max(pts.params.z, 0.0) * max(in.pos_size.w, 0.0);
	if (eff_size <= 0.0) {
		out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
		return out;
	}

	let world = pts.model * vec4<f32>(in.pos_size.xyz, 1.0);
	let clip_center = camera.view_proj * world;
	if (clip_center.w <= 1e-5) {
		out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
		return out;
	}
	// Cull points behind the camera near plane in both forward-Z [0,1] and reversed-Z [1,0].
	if (pts.extra.x > 0.5) {
		if (clip_center.z > clip_center.w) {
			out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
			return out;
		}
	} else {
		if (clip_center.z < 0.0) {
			out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
			return out;
		}
	}

	let res = max(pts.params.xy, vec2<f32>(1.0, 1.0));
	var diam_px = eff_size;
	if (pts.extra.y > 0.5) {
		// Software GPU TopologyPointList fallback (nsgo-dev/nsgo#5324):
		// any positive effective size rasterizes as a 1 px point regardless of sub-unit per-point sizes.
		diam_px = 1.15;
	} else if (pts.params.w > 0.5) {
		// Perspective / world-space size attenuation scaled by model scale and projection focal length.
		let c0 = length(pts.model[0].xyz);
		let c1 = length(pts.model[1].xyz);
		let c2 = length(pts.model[2].xyz);
		let model_scale = (c0 + c1 + c2) / 3.0;
		let world_diam = eff_size * model_scale;
		let proj_y = max(abs(camera.proj[1][1]), 1e-6);
		diam_px = (world_diam * proj_y * res.y * 0.5) / max(abs(clip_center.w), 1e-5);
	}
	let max_diam = max(res.x, res.y) * 2.0;
	diam_px = clamp(diam_px, 0.0, max_diam);
	out.diam_px = diam_px;

	let ndc_offset = in.corner * (diam_px * 2.0 / res);
	out.clip = vec4<f32>(clip_center.xy + ndc_offset * clip_center.w, clip_center.z, clip_center.w);
	return out;
}

fn pts_quad_eval(in: PointsQuadVertexOut) -> vec4<f32> {
	// Sample sprite texture in uniform control flow before any fragment discard.
	let texel = textureSample(point_tex, point_samp, in.uv);
	let rgb = max(in.color.rgb * pts.tint.rgb * texel.rgb + pts.emissive.rgb, vec3<f32>(0.0, 0.0, 0.0));
	var alpha = clamp(in.color.a * pts.tint.a * texel.a, 0.0, 1.0);

	if (pts.style.z > 0.5) {
		let r = length(in.local_pos);
		if (pts.style.w > 0.5) {
			let aa = clamp(1.0 / max(in.diam_px, 1.0), 0.001, 0.25);
			let cov = 1.0 - smoothstep(0.5 - aa, 0.5, r);
			alpha = alpha * cov;
			if (alpha <= 0.001) {
				discard;
			}
		} else {
			if (r > 0.5) {
				discard;
			}
		}
	}

	let mode = pts.style.x;
	if (mode > 1.5) {
		// AlphaBlend
		if (alpha <= 0.001) {
			discard;
		}
		return vec4<f32>(rgb, alpha);
	}
	if (mode > 0.5) {
		// AlphaMask
		if (alpha < pts.style.y) {
			discard;
		}
		return vec4<f32>(rgb, 1.0);
	}
	// AlphaOpaque
	return vec4<f32>(rgb, 1.0);
}

@fragment
fn fs_main(in: PointsQuadVertexOut) -> @location(0) vec4<f32> {
	let c = pts_quad_eval(in);
	return vec4<f32>(pts_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: PointsQuadVertexOut) -> @location(0) vec4<f32> {
	return pts_quad_eval(in);
}
`

// PointsListWGSL implements the 1 px hardware [gpu.TopologyPointList] fast path
// for unattenuated, untextured, non-disc points with effective size <= 1 px.
const PointsListWGSL = CameraWGSL + pointsUniformWGSL + `
struct PointsListVertexIn {
	@location(0) pos_size: vec4<f32>,
	@location(1) color: vec4<f32>,
}

struct PointsListVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: PointsListVertexIn) -> PointsListVertexOut {
	var out: PointsListVertexOut;
	out.color = in.color;
	let eff_size = max(pts.params.z, 0.0) * max(in.pos_size.w, 0.0);
	if (eff_size <= 0.0) {
		out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
		return out;
	}
	let world = pts.model * vec4<f32>(in.pos_size.xyz, 1.0);
	out.clip = camera.view_proj * world;
	return out;
}

fn pts_list_eval(in: PointsListVertexOut) -> vec4<f32> {
	let rgb = max(in.color.rgb * pts.tint.rgb + pts.emissive.rgb, vec3<f32>(0.0, 0.0, 0.0));
	let alpha = clamp(in.color.a * pts.tint.a, 0.0, 1.0);
	let mode = pts.style.x;
	if (mode > 1.5) {
		if (alpha <= 0.001) {
			discard;
		}
		return vec4<f32>(rgb, alpha);
	}
	if (mode > 0.5) {
		if (alpha < pts.style.y) {
			discard;
		}
		return vec4<f32>(rgb, 1.0);
	}
	return vec4<f32>(rgb, 1.0);
}

@fragment
fn fs_main(in: PointsListVertexOut) -> @location(0) vec4<f32> {
	let c = pts_list_eval(in);
	return vec4<f32>(pts_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: PointsListVertexOut) -> @location(0) vec4<f32> {
	return pts_list_eval(in);
}
`

// ---------------------------------------------------------------------------
// PointsPipeline
// ---------------------------------------------------------------------------

// PointsPipelineOptions configures [NewPointsPipeline].
type PointsPipelineOptions struct {
	// Label prefixes debug labels on GPU resources and render3d.Resources() entries.
	Label string
	// ColorFormat is the color target texture format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat is the depth attachment texture format; zero disables depth testing/writing.
	DepthFormat gpu.TextureFormat
	// ReversedZ selects reversed [1, 0] depth comparison and near-plane clipping.
	ReversedZ bool
	// DepthWrite sets the default depth-write state when [PointsMaterial.DepthWrite] is nil.
	DepthWrite *bool
	// NoDepthTest disables depth testing by default when [PointsMaterial.DepthTest] is nil.
	NoDepthTest bool
	// AlphaBlend pre-compiles the alpha-blended pipeline variants during
	// [NewPointsPipeline] instead of lazily on first blended draw; per-draw
	// blending is always controlled by [PointsMaterial.AlphaMode].
	AlphaBlend bool
	// SampleCount is the MSAA sample count (1 or 4, clamped to device support).
	SampleCount int
	// LinearOutput outputs linear RGB directly without sRGB encoding (automatically
	// enabled whenever ColorFormat.IsSRGB() is true).
	LinearOutput bool
	// CameraLayout is the @group(0) camera bind group layout (required).
	CameraLayout *gpu.BindGroupLayout
	// Retained opts allocated GPU resources into automatic restoration across GPU device loss.
	Retained bool
}

// PointsDrawOptions configures per-draw transform, viewport resolution, and
// optional sub-range bounds for [PointsPipeline.Draw].
type PointsDrawOptions struct {
	// Model transforms points from object space to world space; zero value is identity.
	Model math3d.Mat4
	// Resolution is the active viewport (width, height) in pixels; non-positive
	// components fall back to dev.SurfaceSize().
	Resolution math3d.Vec2
	// FirstPoint is the starting point index in the cloud (0-based).
	FirstPoint uint32
	// PointCount is the number of points to draw; 0 draws all remaining points
	// starting at FirstPoint.
	PointCount uint32
}

// DefaultPointsDrawOptions returns [PointsDrawOptions] with an identity model
// transform covering the entire point cloud.
func DefaultPointsDrawOptions() PointsDrawOptions {
	return PointsDrawOptions{
		Model: math3d.Mat4Identity(),
	}
}

type pointsPipeKey struct {
	alphaBlend bool
	depthTest  bool
	depthWrite bool
	pointList  bool
}

type pointsPipeEntry struct {
	pipe    *gpu.Pipeline
	trackID uint64
}

type pointsRetiredRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	bg      *gpu.BindGroup
	trackID uint64
}

type pointsTexKey struct {
	tex  *GPUTexture
	samp *GPUSampler
}

type pointsTexBGEntry struct {
	scope *core.Scope
	bg    *gpu.BindGroup
}

// PointsPipeline renders [GPUPointCloud] datasets using instanced 4-vertex
// camera-aligned quad expansion, with an automatic 1 px [gpu.TopologyPointList]
// fast path on hardware GPUs when points are unattenuated, untextured,
// non-circular, and <= 1 px.
//
// PointsPipeline maintains a dynamic-offset uniform ring buffer aligned to
// max(256, dev.Limits().MinUniformBufferAlignment) with monotonic per-draw
// dynamic-offset slots and deferred retirement so multiple draws recorded into
// one encoder never overwrite earlier draws' uniforms and no GPU resource is
// closed mid-encoder during framed rendering. Call [PointsPipeline.BeginFrame]
// once per frame after submitting the previous frame's commands. Draw never
// calls dev.Submit.
//
// Use PointsPipeline from the engine goroutine, like the [gpu.Device] it came from.
type PointsPipeline struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	colorFmt     gpu.TextureFormat
	depthFmt     gpu.TextureFormat
	sampleCount  int
	reversedZ    bool
	linearOutput bool
	noDepthTest  bool
	depthWrite   *bool
	retained     bool

	camLayout  *gpu.BindGroupLayout
	drawLayout *gpu.BindGroupLayout
	texLayout  *gpu.BindGroupLayout

	quadMod *gpu.ShaderModule
	listMod *gpu.ShaderModule

	quadVB      *gpu.Buffer
	quadIB      *gpu.Buffer
	quadVBTrack uint64
	quadIBTrack uint64

	defaultWhite   *GPUTexture
	defaultSampler *GPUSampler
	defaultTexBG   *gpu.BindGroup

	pipes        map[pointsPipeKey]pointsPipeEntry
	retiredPipes []pointsPipeEntry

	texBGs        map[pointsTexKey]pointsTexBGEntry
	retiredTexBGs []pointsTexBGEntry

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringBG       *gpu.BindGroup
	ringTrackID  uint64
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	frameStarted bool
	retiredRings []pointsRetiredRing

	scratch [pointsUniformSize]byte
	dynOff  [1]uint32
	closed  bool
}

// NewPointsPipeline compiles the instanced point-quad and 1 px point-list
// shaders and allocates the shared quad buffers, fallback sprite texture/sampler,
// initial pipelines, and uniform ring buffer on dev, scoped to cx.
func NewPointsPipeline(cx *core.Scope, dev *gpu.Device, opts PointsPipelineOptions) (*PointsPipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPointCloud)
	}
	if opts.CameraLayout == nil || !opts.CameraLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: PointsPipeline requires a valid CameraLayout"}
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	sampleCount := 1
	if opts.SampleCount > 1 {
		sampleCount = ClampSampleCount(dev, opts.SampleCount)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.points"
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((pointsUniformSize + align - 1) / align) * align

	quadMod, err := compileCachedWGSL(PointsQuadWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile points quad shader: %w", ErrInvalidPointCloud, err)
	}
	listMod, err := compileCachedWGSL(PointsListWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile point list shader: %w", ErrInvalidPointCloud, err)
	}

	var depthWriteCopy *bool
	if opts.DepthWrite != nil {
		v := *opts.DepthWrite
		depthWriteCopy = &v
	}

	baseScope := ownedChildScope(cx)
	p := &PointsPipeline{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		label:        label,
		colorFmt:     colorFmt,
		depthFmt:     opts.DepthFormat,
		sampleCount:  sampleCount,
		reversedZ:    opts.ReversedZ,
		linearOutput: opts.LinearOutput || colorFmt.IsSRGB(),
		noDepthTest:  opts.NoDepthTest,
		depthWrite:   depthWriteCopy,
		retained:     opts.Retained,
		camLayout:    opts.CameraLayout,
		quadMod:      quadMod,
		listMod:      listMod,
		ringAlign:    align,
		ringCap:      pointsDefaultRingCap,
		pipes:        make(map[pointsPipeKey]pointsPipeEntry, 4),
		texBGs:       make(map[pointsTexKey]pointsTexBGEntry, 4),
	}

	fail := func(err error) (*PointsPipeline, error) {
		_ = p.Close()
		return nil, err
	}

	runInScope(baseScope, func() {
		p.drawLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".draw.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:          0,
					Visibility:       gpu.StageVertex | gpu.StageFragment,
					Type:             gpu.BindingUniform,
					HasDynamicOffset: true,
				},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.texLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".tex.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.quadVB, p.quadIB, err = makeUnitQuadBuffers(baseScope, dev, label, opts.Retained)
		if err != nil {
			return
		}
		p.quadVBTrack = trackGPUResource(baseScope, GPUResource{
			Label: label + ".quad.vertices",
			Kind:  GPUResourceBuffer,
			Bytes: p.quadVB.Size(),
			Owner: pointCloudResourceOwner,
		})
		p.quadIBTrack = trackGPUResource(baseScope, GPUResource{
			Label: label + ".quad.indices",
			Kind:  GPUResourceBuffer,
			Bytes: p.quadIB.Size(),
			Owner: pointCloudResourceOwner,
		})

		p.defaultWhite, err = UploadTexturePixels(baseScope, dev, PixelBuffer{
			Width:  1,
			Height: 1,
			Format: gpu.FormatRGBA8UnormSRGB,
			Pixels: []byte{255, 255, 255, 255},
		}, TextureUpload{
			Label:    label + ".default_white",
			SRGB:     true,
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		setGPUResourceOwner(p.defaultWhite.trackID, pointCloudResourceOwner)

		sampOpts := SamplerLinearClamp()
		sampOpts.Label = label + ".default_sampler"
		sampOpts.Retained = opts.Retained
		p.defaultSampler, err = NewGPUSampler(baseScope, dev, sampOpts)
		if err != nil {
			return
		}

		p.defaultTexBG, err = dev.CreateBindGroupDesc(baseScope, gpu.BindGroupDesc{
			Label:  label + ".default_tex.bg",
			Layout: p.texLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: p.defaultWhite.Texture()},
				{Binding: 1, Sampler: p.defaultSampler.Sampler()},
			},
		})
	})
	if err != nil {
		return fail(err)
	}

	if err := p.allocRing(pointsDefaultRingCap, false); err != nil {
		return fail(err)
	}

	// Pre-create the default quad pipeline and 1 px point-list pipeline for the
	// options' initial blend/depth configuration so the first draw incurs zero
	// compilation cost and TopologyPointList descriptors are validated upfront.
	defaultDepthTest := !opts.NoDepthTest
	defaultDepthWrite := !opts.AlphaBlend && defaultDepthTest
	if opts.DepthWrite != nil {
		defaultDepthWrite = *opts.DepthWrite
	}
	if _, err := p.pipelineFor(pointsPipeKey{
		alphaBlend: opts.AlphaBlend,
		depthTest:  defaultDepthTest,
		depthWrite: defaultDepthWrite,
		pointList:  false,
	}); err != nil {
		return fail(err)
	}
	if _, err := p.pipelineFor(pointsPipeKey{
		alphaBlend: opts.AlphaBlend,
		depthTest:  defaultDepthTest,
		depthWrite: defaultDepthWrite,
		pointList:  true,
	}); err != nil {
		return fail(err)
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *PointsPipeline) pipelineFor(key pointsPipeKey) (*gpu.Pipeline, error) {
	if ent, ok := p.pipes[key]; ok {
		if ent.pipe != nil && ent.pipe.Valid() {
			return ent.pipe, nil
		}
		if ent.pipe != nil || ent.trackID != 0 {
			p.retiredPipes = append(p.retiredPipes, ent)
			p.trimUnframedRetired()
		}
		delete(p.pipes, key)
	}

	fragEntry := "fs_main"
	if p.linearOutput {
		fragEntry = "fs_linear"
	}

	var depthState *gpu.DepthStencilState
	if p.depthFmt != gpu.FormatUndefined {
		cmp := DepthCompareEqual(p.reversedZ)
		if !key.depthTest {
			cmp = gpu.CompareAlways
		}
		depthState = &gpu.DepthStencilState{
			Format:       p.depthFmt,
			DepthWrite:   key.depthWrite,
			DepthCompare: cmp,
		}
	}

	target := gpu.ColorTargetState{
		Format:    p.colorFmt,
		WriteMask: gpu.ColorWriteAll,
	}
	if key.alphaBlend {
		target.Blend = gpu.BlendAlpha()
	}

	var desc gpu.PipelineDesc
	if key.pointList {
		desc = gpu.PipelineDesc{
			Label:         p.label + ".point_list",
			Vertex:        gpu.ShaderStage{Module: p.listMod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: p.listMod, EntryPoint: fragEntry},
			Layouts:       []*gpu.BindGroupLayout{p.camLayout, p.drawLayout},
			VertexBuffers: []gpu.VertexBufferLayout{PointCloudVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyPointList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil:  depthState,
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   p.sampleCount,
			Retained:      p.retained,
		}
	} else {
		desc = gpu.PipelineDesc{
			Label:    p.label + ".quad",
			Vertex:   gpu.ShaderStage{Module: p.quadMod, EntryPoint: "vs_main"},
			Fragment: gpu.ShaderStage{Module: p.quadMod, EntryPoint: fragEntry},
			Layouts:  []*gpu.BindGroupLayout{p.camLayout, p.drawLayout, p.texLayout},
			VertexBuffers: []gpu.VertexBufferLayout{
				PointQuadVertexLayout(),
				PointCloudInstanceVertexLayout(),
			},
			Primitive:    gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil: depthState,
			Targets:      []gpu.ColorTargetState{target},
			SampleCount:  p.sampleCount,
			Retained:     p.retained,
		}
	}

	var (
		pipe *gpu.Pipeline
		tid  uint64
		err  error
	)
	runInScope(p.baseScope, func() {
		pipe, err = p.dev.CreatePipeline(p.baseScope, desc)
		if err != nil {
			return
		}
		tid = trackGPUPipeline(p.baseScope, desc.Label, pointCloudResourceOwner)
	})
	if err != nil {
		return nil, err
	}
	p.pipes[key] = pointsPipeEntry{pipe: pipe, trackID: tid}
	return pipe, nil
}

func (p *PointsPipeline) textureBindGroupFor(tex *GPUTexture, samp *GPUSampler) (*gpu.BindGroup, error) {
	if tex == nil && samp == nil {
		return p.defaultTexBG, nil
	}
	if tex == nil {
		tex = p.defaultWhite
	}
	if samp == nil {
		samp = p.defaultSampler
	}
	key := pointsTexKey{tex: tex, samp: samp}
	if ent, ok := p.texBGs[key]; ok {
		if ent.bg != nil && ent.bg.Valid() {
			return ent.bg, nil
		}
		p.retiredTexBGs = append(p.retiredTexBGs, ent)
		delete(p.texBGs, key)
		p.trimUnframedRetired()
	}
	if !p.frameStarted && len(p.texBGs) > pointsMaxUnframedRetired {
		p.pruneInvalidTexBGs()
	}

	bgScope := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(bgScope, func() {
		bg, err = p.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  p.label + ".tex.bg",
			Layout: p.texLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: tex.Texture()},
				{Binding: 1, Sampler: samp.Sampler()},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	p.texBGs[key] = pointsTexBGEntry{scope: bgScope, bg: bg}
	return bg, nil
}

func (p *PointsPipeline) allocRing(capSlots int, deferRetire bool) error {
	nextScope := ownedChildScope(p.baseScope)
	sizeBytes := uint64(capSlots) * p.ringAlign
	var (
		nextBuf *gpu.Buffer
		nextBG  *gpu.BindGroup
		trackID uint64
		err     error
	)
	runInScope(nextScope, func() {
		nextBuf, err = p.dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".uniforms",
			Size:     sizeBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		nextBG, err = p.dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  p.label + ".uniforms.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: nextBuf, Size: pointsUniformSize},
			},
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(nextScope, GPUResource{
			Label: p.label + ".uniforms",
			Kind:  GPUResourceBuffer,
			Bytes: nextBuf.Size(),
			Owner: pointCloudResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(trackID)
		if nextBG != nil {
			_ = nextBG.Close()
		}
		if nextBuf != nil {
			_ = nextBuf.Close()
		}
		disposeScope(nextScope)
		return err
	}

	if p.ringBuf != nil {
		old := pointsRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			bg:      p.ringBG,
			trackID: p.ringTrackID,
		}
		if deferRetire {
			p.retiredRings = append(p.retiredRings, old)
			p.trimUnframedRetired()
		} else {
			_ = closePointsRetiredRing(&old)
		}
	}

	p.ringScope = nextScope
	p.ringBuf = nextBuf
	p.ringBG = nextBG
	p.ringTrackID = trackID
	p.ringCap = capSlots
	p.ringCursor = 0
	return nil
}

func closePointsRetiredRing(r *pointsRetiredRing) error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
		r.bg = nil
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
		r.buf = nil
	}
	disposeScope(r.scope)
	r.scope = nil
	return err
}

func (p *PointsPipeline) drainRetired() error {
	var err error
	for i := range p.retiredRings {
		err = errors.Join(err, closePointsRetiredRing(&p.retiredRings[i]))
	}
	p.retiredRings = p.retiredRings[:0]

	for i := range p.retiredPipes {
		untrackGPUResource(p.retiredPipes[i].trackID)
		p.retiredPipes[i].trackID = 0
		if p.retiredPipes[i].pipe != nil {
			err = errors.Join(err, p.retiredPipes[i].pipe.Close())
			p.retiredPipes[i].pipe = nil
		}
	}
	p.retiredPipes = p.retiredPipes[:0]

	for i := range p.retiredTexBGs {
		if p.retiredTexBGs[i].bg != nil {
			err = errors.Join(err, p.retiredTexBGs[i].bg.Close())
			p.retiredTexBGs[i].bg = nil
		}
		disposeScope(p.retiredTexBGs[i].scope)
		p.retiredTexBGs[i].scope = nil
	}
	p.retiredTexBGs = p.retiredTexBGs[:0]
	return err
}

// trimUnframedRetired bounds retired resource growth strictly when BeginFrame
// has never been called. Once BeginFrame has been called (frameStarted == true),
// nothing is ever closed mid-encoder.
func (p *PointsPipeline) trimUnframedRetired() {
	if p.frameStarted {
		return
	}
	if len(p.retiredRings) > pointsMaxUnframedRetired {
		excess := len(p.retiredRings) - pointsMaxUnframedRetired
		for i := range excess {
			_ = closePointsRetiredRing(&p.retiredRings[i])
		}
		copy(p.retiredRings, p.retiredRings[excess:])
		clear(p.retiredRings[len(p.retiredRings)-excess:])
		p.retiredRings = p.retiredRings[:len(p.retiredRings)-excess]
	}
	if len(p.retiredPipes) > pointsMaxUnframedRetired {
		excess := len(p.retiredPipes) - pointsMaxUnframedRetired
		for i := range excess {
			untrackGPUResource(p.retiredPipes[i].trackID)
			p.retiredPipes[i].trackID = 0
			if p.retiredPipes[i].pipe != nil {
				_ = p.retiredPipes[i].pipe.Close()
				p.retiredPipes[i].pipe = nil
			}
		}
		copy(p.retiredPipes, p.retiredPipes[excess:])
		clear(p.retiredPipes[len(p.retiredPipes)-excess:])
		p.retiredPipes = p.retiredPipes[:len(p.retiredPipes)-excess]
	}
	if len(p.retiredTexBGs) > pointsMaxUnframedRetired {
		excess := len(p.retiredTexBGs) - pointsMaxUnframedRetired
		for i := range excess {
			if p.retiredTexBGs[i].bg != nil {
				_ = p.retiredTexBGs[i].bg.Close()
				p.retiredTexBGs[i].bg = nil
			}
			disposeScope(p.retiredTexBGs[i].scope)
			p.retiredTexBGs[i].scope = nil
		}
		copy(p.retiredTexBGs, p.retiredTexBGs[excess:])
		clear(p.retiredTexBGs[len(p.retiredTexBGs)-excess:])
		p.retiredTexBGs = p.retiredTexBGs[:len(p.retiredTexBGs)-excess]
	}
}

func (p *PointsPipeline) pruneInvalidTexBGs() {
	for k, ent := range p.texBGs {
		if !k.tex.Valid() || !k.samp.Valid() || ent.bg == nil || !ent.bg.Valid() {
			if ent.bg != nil {
				_ = ent.bg.Close()
			}
			disposeScope(ent.scope)
			delete(p.texBGs, k)
		}
	}
}

func (p *PointsPipeline) allocSlot() (*gpu.BindGroup, uint32, error) {
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= pointsMaxUnframedRingCap {
			p.ringCursor = 0
		} else {
			nextCap := p.ringCap * 2
			if nextCap < pointsDefaultRingCap {
				nextCap = pointsDefaultRingCap
			}
			if err := p.allocRing(nextCap, true); err != nil {
				return nil, 0, err
			}
		}
	}
	slot := p.ringCursor
	p.ringCursor++
	return p.ringBG, uint32(uint64(slot) * p.ringAlign), nil
}

// BeginFrame resets the dynamic uniform ring cursor and releases any rings,
// pipelines, or texture bind groups retired during earlier mid-encoder updates.
// Call once per frame after submitting the previous frame's commands.
func (p *PointsPipeline) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
	p.pruneInvalidTexBGs()
}

// SetDevice updates the active GPU device reference after a device-loss
// restoration (in OnReady) when p was created with Retained: true.
func (p *PointsPipeline) SetDevice(dev *gpu.Device) {
	if p == nil || p.closed || dev == nil {
		return
	}
	p.dev = dev
}

// Valid reports whether p's layouts, shared buffers, fallback resources, and
// uniform ring are open and live.
func (p *PointsPipeline) Valid() bool {
	if p == nil || p.closed {
		return false
	}
	return p.camLayout.Valid() &&
		p.drawLayout.Valid() &&
		p.texLayout.Valid() &&
		p.quadVB.Valid() &&
		p.quadIB.Valid() &&
		p.defaultWhite.Valid() &&
		p.defaultSampler.Valid() &&
		p.defaultTexBG.Valid() &&
		p.ringBuf.Valid() &&
		p.ringBG.Valid()
}

// CanUsePointListFastPath reports whether drawing cloud with mat satisfies the
// 1 px hardware [gpu.TopologyPointList] fast-path criteria: unattenuated,
// effective size <= 1 px, no per-point sizes > 1, no CircleDisc, and no sprite
// texture.
func (p *PointsPipeline) CanUsePointListFastPath(cloud *GPUPointCloud, mat PointsMaterial) bool {
	if p == nil || cloud == nil {
		return false
	}
	return !mat.SizeAttenuation &&
		mat.EffectiveSize() <= 1.0 &&
		cloud.maxPointSize <= 1.0 &&
		!mat.CircleDisc &&
		mat.Texture == nil
}

// Draw records a depth-tested point cloud draw for cloud into pass using
// cameraGroup at [CameraGroup]. Draw never calls dev.Submit and never closes
// any GPU resource mid-encoder.
func (p *PointsPipeline) Draw(pass *gpu.RenderPass, cameraGroup *gpu.BindGroup, cloud *GPUPointCloud, mat PointsMaterial, opts PointsDrawOptions) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: PointsPipeline is not valid"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if dev := pass.Device(); dev != nil && !dev.IsLost() {
		p.dev = dev
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if cameraGroup == nil || !cameraGroup.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group"}
	}
	if cloud == nil || !cloud.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPUPointCloud"}
	}
	if err := mat.Validate(); err != nil {
		return err
	}

	total := cloud.Count()
	if total == 0 || opts.FirstPoint >= total {
		return nil
	}
	count := opts.PointCount
	if count == 0 || count > total-opts.FirstPoint {
		count = total - opts.FirstPoint
	}

	alphaBlend := mat.AlphaMode == AlphaBlend
	depthTest := !p.noDepthTest
	if mat.DepthTest != nil {
		depthTest = *mat.DepthTest
	}
	depthWrite := !alphaBlend && depthTest
	if p.depthWrite != nil {
		depthWrite = *p.depthWrite
	}
	if mat.DepthWrite != nil {
		depthWrite = *mat.DepthWrite
	}

	fastEligible := p.CanUsePointListFastPath(cloud, mat)
	// Workaround for https://github.com/nsgo-dev/nsgo/issues/5324: NSGo's
	// software GPU backend treats GPUTopologyPointList as triangles. Route
	// 1 px draws on gpu.APISoftware through the quad-expanded path while using
	// native TopologyPointList on all hardware backends.
	usePointList := fastEligible && p.dev.Capabilities().Adapter.API != gpu.APISoftware

	res := opts.Resolution
	if !finite(res.X) || res.X <= 0 || !finite(res.Y) || res.Y <= 0 {
		w, h := p.dev.SurfaceSize()
		if w <= 0 {
			w = 1
		}
		if h <= 0 {
			h = 1
		}
		res = math3d.Vec2{X: float32(w), Y: float32(h)}
	}

	pipe, err := p.pipelineFor(pointsPipeKey{
		alphaBlend: alphaBlend,
		depthTest:  depthTest,
		depthWrite: depthWrite,
		pointList:  usePointList,
	})
	if err != nil {
		return err
	}

	var texBG *gpu.BindGroup
	if !usePointList {
		texBG, err = p.textureBindGroupFor(mat.Texture, mat.Sampler)
		if err != nil {
			return err
		}
	}

	ringBG, off, err := p.allocSlot()
	if err != nil {
		return err
	}

	swPointListFallback := fastEligible && !usePointList
	encodePointsUniform(p.scratch[:], opts.Model, res, mat, p.reversedZ, swPointListFallback)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), p.scratch[:])

	p.dynOff[0] = off
	pass.SetPipeline(pipe)
	pass.SetBindGroup(CameraGroup, cameraGroup)
	pass.SetBindGroup(1, ringBG, p.dynOff[:]...)
	if usePointList {
		pass.SetVertexBuffer(0, cloud.buf, 0)
		pass.Draw(count, opts.FirstPoint)
		return nil
	}
	pass.SetBindGroup(2, texBG)
	pass.SetVertexBuffer(0, p.quadVB, 0)
	pass.SetVertexBuffer(1, cloud.buf, 0)
	pass.SetIndexBuffer(p.quadIB, gpu.IndexUint16, 0)
	pass.DrawIndexedInstanced(6, count, 0, 0, opts.FirstPoint)
	return nil
}

// Close releases all GPU pipelines, buffers, textures, samplers, and bind
// groups owned by p and untracks them from [Resources]. Safe to call multiple
// times or on a nil receiver.
func (p *PointsPipeline) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())

	if p.ringBuf != nil || p.ringBG != nil || p.ringTrackID != 0 {
		cur := pointsRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			bg:      p.ringBG,
			trackID: p.ringTrackID,
		}
		err = errors.Join(err, closePointsRetiredRing(&cur))
		p.ringScope, p.ringBuf, p.ringBG, p.ringTrackID = nil, nil, nil, 0
	}

	for k, ent := range p.pipes {
		untrackGPUResource(ent.trackID)
		if ent.pipe != nil {
			err = errors.Join(err, ent.pipe.Close())
		}
		delete(p.pipes, k)
	}
	for k, ent := range p.texBGs {
		if ent.bg != nil {
			err = errors.Join(err, ent.bg.Close())
		}
		disposeScope(ent.scope)
		delete(p.texBGs, k)
	}

	if p.defaultTexBG != nil {
		err = errors.Join(err, p.defaultTexBG.Close())
		p.defaultTexBG = nil
	}
	if p.defaultSampler != nil {
		err = errors.Join(err, p.defaultSampler.Close())
		p.defaultSampler = nil
	}
	if p.defaultWhite != nil {
		err = errors.Join(err, p.defaultWhite.Close())
		p.defaultWhite = nil
	}

	untrackGPUResource(p.quadVBTrack)
	untrackGPUResource(p.quadIBTrack)
	p.quadVBTrack, p.quadIBTrack = 0, 0
	if p.quadVB != nil {
		err = errors.Join(err, p.quadVB.Close())
		p.quadVB = nil
	}
	if p.quadIB != nil {
		err = errors.Join(err, p.quadIB.Close())
		p.quadIB = nil
	}

	if p.texLayout != nil {
		err = errors.Join(err, p.texLayout.Close())
		p.texLayout = nil
	}
	if p.drawLayout != nil {
		err = errors.Join(err, p.drawLayout.Close())
		p.drawLayout = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

func normalizePointsTint(mat PointsMaterial) [4]float32 {
	col := mat.Color
	if mat.AlphaMode == AlphaOpaque {
		if col == ([4]float32{}) && mat.Emissive == ([3]float32{}) {
			return [4]float32{1, 1, 1, 1}
		}
		return [4]float32{
			sanitizeNonNeg32(col[0]),
			sanitizeNonNeg32(col[1]),
			sanitizeNonNeg32(col[2]),
			1,
		}
	}
	return [4]float32{
		sanitizeNonNeg32(col[0]),
		sanitizeNonNeg32(col[1]),
		sanitizeNonNeg32(col[2]),
		clamp01(sanitizeFloat32(col[3], 1)),
	}
}

func encodePointsUniform(dst []byte, model math3d.Mat4, res math3d.Vec2, mat PointsMaterial, reversedZ, swPointListFallback bool) {
	m := normalizeLineModel(model)
	tint := normalizePointsTint(mat)
	em := [3]float32{
		sanitizeNonNeg32(mat.Emissive[0]),
		sanitizeNonNeg32(mat.Emissive[1]),
		sanitizeNonNeg32(mat.Emissive[2]),
	}
	size := mat.EffectiveSize()
	var attenFlag, discFlag, softFlag, revFlag, swPtFlag float32
	if mat.SizeAttenuation {
		attenFlag = 1
	}
	if mat.CircleDisc {
		discFlag = 1
	}
	soft := mat.AlphaMode == AlphaBlend
	if mat.SoftEdge != nil {
		soft = *mat.SoftEdge
	}
	if soft && mat.CircleDisc {
		softFlag = 1
	}
	if reversedZ {
		revFlag = 1
	}
	if swPointListFallback {
		swPtFlag = 1
	}

	off := 0
	put := func(v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
		off += 4
	}
	for _, f := range m {
		put(f)
	}
	put(tint[0])
	put(tint[1])
	put(tint[2])
	put(tint[3])
	put(em[0])
	put(em[1])
	put(em[2])
	put(0)
	put(res.X)
	put(res.Y)
	put(size)
	put(attenFlag)
	put(float32(mat.AlphaMode))
	put(clamp01(sanitizeNonNeg32(mat.AlphaCutoff)))
	put(discFlag)
	put(softFlag)
	put(revFlag)
	put(swPtFlag)
	put(0)
	put(0)
}
