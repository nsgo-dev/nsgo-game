package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidDebugLineRenderer is wrapped by errors returned for malformed
// [DebugLineRenderer] options or configurations.
var ErrInvalidDebugLineRenderer = errors.New("render3d: invalid debug line renderer")

// DebugDepthMode selects how [DebugLineRenderer] tests 3D debug lines against
// the scene depth buffer.
type DebugDepthMode uint8

const (
	// DebugDepthTest depth-tests lines against the scene depth buffer
	// (LessEqual for forward-Z, GreaterEqual for reversed-Z) with depth writes off.
	DebugDepthTest DebugDepthMode = iota
	// DebugDepthXRay renders visible segments at full brightness and occluded
	// segments at XRayAlpha (default 0.28) in a second pass using the inverse
	// depth comparison so occluded bones, colliders, and lights stay readable.
	DebugDepthXRay
	// DebugDepthAlways renders lines without depth occlusion (CompareAlways).
	DebugDepthAlways
)

// String returns a human-readable depth mode name.
func (m DebugDepthMode) String() string {
	switch m {
	case DebugDepthTest:
		return "depth-test"
	case DebugDepthXRay:
		return "xray"
	case DebugDepthAlways:
		return "always"
	default:
		return "unknown"
	}
}

const (
	// DebugLineVertexStride is the byte size of one expanded GPU debug line vertex:
	// a_pos (float32x3, 12B) + b_pos (float32x3, 12B) + color (unorm8x4, 4B) + params (float32x3, 12B) = 40 bytes.
	DebugLineVertexStride = 40

	// debugLineUniformSize is the byte size of the DebugLineUniform block:
	// viewport (vec2<f32>) + alpha_scale (f32) + reversed_z (f32) = 16 bytes.
	debugLineUniformSize = 16

	defaultXRayAlpha          float32 = 0.28
	defaultDebugLineCapacity          = 256
	defaultDebugLineParamCap          = 64
	defaultDebugLineViewportW float32 = 1280
	defaultDebugLineViewportH float32 = 720
)

// DebugLineVertexLayout returns the slot-0 per-vertex layout matching
// [AppendDebugLineVertices] and [DebugLineWGSL].
func DebugLineVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   DebugLineVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},  // a_pos
			{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1}, // b_pos
			{Format: gpu.VertexUnorm8x4, Offset: 24, Location: 2},  // sRGB RGBA8 color
			{Format: gpu.VertexFloat32x3, Offset: 28, Location: 3}, // (end_t, side, width_px)
		},
	}
}

// AppendDebugLineVertices encodes lines into packed triangle-list quad vertices
// (6 vertices per valid finite line segment, [DebugLineVertexStride] bytes per
// vertex) and appends them to dst. Expanding lines into screen-space quads in
// the vertex shader preserves per-line width across all backends and avoids
// NSGo's software rasterizer treating TopologyLineList as triangles
// (https://github.com/nsgo-dev/nsgo/issues/5324). It allocates only when dst
// lacks capacity.
func AppendDebugLineVertices(dst []byte, lines []DebugLine, defaultWidth float32) []byte {
	if len(lines) == 0 {
		return dst
	}
	if !finite(defaultWidth) || defaultWidth <= 0 {
		defaultWidth = 1.5
	}
	validCount := 0
	for _, ln := range lines {
		if finite3(ln.A) && finite3(ln.B) {
			validCount++
		}
	}
	if validCount == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, validCount*6*DebugLineVertexStride)
	off := start

	corners := [6][2]float32{
		{0, -1}, {1, -1}, {1, 1},
		{0, -1}, {1, 1}, {0, 1},
	}
	for _, ln := range lines {
		if !finite3(ln.A) || !finite3(ln.B) {
			continue
		}
		w := ln.Width
		if !finite(w) || w <= 0 {
			w = defaultWidth
		}
		c := uint32(ln.Color)
		r8, g8, b8, a8 := byte(c>>24), byte(c>>16), byte(c>>8), byte(c)
		for _, cn := range corners {
			rec := dst[off:]
			off += DebugLineVertexStride
			binary.LittleEndian.PutUint32(rec[0:], math.Float32bits(ln.A.X))
			binary.LittleEndian.PutUint32(rec[4:], math.Float32bits(ln.A.Y))
			binary.LittleEndian.PutUint32(rec[8:], math.Float32bits(ln.A.Z))
			binary.LittleEndian.PutUint32(rec[12:], math.Float32bits(ln.B.X))
			binary.LittleEndian.PutUint32(rec[16:], math.Float32bits(ln.B.Y))
			binary.LittleEndian.PutUint32(rec[20:], math.Float32bits(ln.B.Z))
			rec[24] = r8
			rec[25] = g8
			rec[26] = b8
			rec[27] = a8
			binary.LittleEndian.PutUint32(rec[28:], math.Float32bits(cn[0]))
			binary.LittleEndian.PutUint32(rec[32:], math.Float32bits(cn[1]))
			binary.LittleEndian.PutUint32(rec[36:], math.Float32bits(w))
		}
	}
	return dst[:off]
}

// DebugLineWGSL is the GPU shader module used by [DebugLineRenderer].
//
// Bind groups:
//   - @group(0) @binding(0): [CameraWGSL] camera uniform block ([CameraBuffer])
//   - @group(1) @binding(0): dynamic-offset DebugLineUniform (viewport, alpha_scale, reversed_z)
const DebugLineWGSL = CameraWGSL + `
struct DebugLineUniform {
	viewport: vec2<f32>,
	alpha_scale: f32,
	reversed_z: f32,
}

@group(1) @binding(0) var<uniform> dbg_params: DebugLineUniform;

struct DebugLineVertexIn {
	@location(0) a_pos: vec3<f32>,
	@location(1) b_pos: vec3<f32>,
	@location(2) color: vec4<f32>,
	@location(3) params: vec3<f32>,
}

struct DebugLineVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

fn dbg_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn dbg_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		dbg_srgb_to_linear_ch(rgb.x),
		dbg_srgb_to_linear_ch(rgb.y),
		dbg_srgb_to_linear_ch(rgb.z),
	);
}

@vertex
fn vs_main(in: DebugLineVertexIn) -> DebugLineVertexOut {
	var out: DebugLineVertexOut;
	out.color = in.color;

	var ca = camera.view_proj * vec4<f32>(in.a_pos, 1.0);
	var cb = camera.view_proj * vec4<f32>(in.b_pos, 1.0);

	// Clip segment against the near plane so segments crossing behind the camera never invert.
	var da = ca.z;
	var db = cb.z;
	if (dbg_params.reversed_z > 0.5) {
		da = ca.w - ca.z;
		db = cb.w - cb.z;
	}
	if (da < 0.0 && db < 0.0) {
		out.clip = vec4<f32>(2.0, 2.0, 2.0, 1.0);
		return out;
	}
	if (da < 0.0) {
		let t = -da / max(db - da, 1e-6);
		ca = mix(ca, cb, t);
	} else if (db < 0.0) {
		let t = -da / min(db - da, -1e-6);
		cb = mix(ca, cb, t);
	}

	let min_w = 1e-5;
	if (ca.w < min_w && cb.w < min_w) {
		out.clip = vec4<f32>(2.0, 2.0, 2.0, 1.0);
		return out;
	}
	if (ca.w < min_w) {
		let t = (min_w - ca.w) / max(cb.w - ca.w, 1e-6);
		ca = mix(ca, cb, t);
	} else if (cb.w < min_w) {
		let t = (min_w - ca.w) / min(cb.w - ca.w, -1e-6);
		cb = mix(ca, cb, t);
	}

	let vp = max(dbg_params.viewport, vec2<f32>(1.0, 1.0));
	let ndc_a = ca.xy / ca.w;
	let ndc_b = cb.xy / cb.w;
	let screen_dir = (ndc_b - ndc_a) * (vp * 0.5);
	let len_sq = dot(screen_dir, screen_dir);
	var perp = vec2<f32>(0.0, 1.0);
	if (len_sq > 1e-8) {
		let dir = screen_dir / sqrt(len_sq);
		perp = vec2<f32>(-dir.y, dir.x);
	}

	var clip = ca;
	if (in.params.x > 0.5) {
		clip = cb;
	}
	let half_w = max(in.params.z, 1.0) * 0.5;
	let offset_ndc = perp * (in.params.y * half_w * 2.0) / vp;
	clip = vec4<f32>(clip.xy + offset_ndc * clip.w, clip.z, clip.w);
	out.clip = clip;
	return out;
}

@fragment
fn fs_main(in: DebugLineVertexOut) -> @location(0) vec4<f32> {
	let a = clamp(in.color.a * dbg_params.alpha_scale, 0.0, 1.0);
	return vec4<f32>(in.color.rgb, a);
}

@fragment
fn fs_linear(in: DebugLineVertexOut) -> @location(0) vec4<f32> {
	let a = clamp(in.color.a * dbg_params.alpha_scale, 0.0, 1.0);
	return vec4<f32>(dbg_srgb_to_linear(in.color.rgb), a);
}
`

// DebugLineRendererOptions configures [NewDebugLineRenderer].
type DebugLineRendererOptions struct {
	Label string
	// ColorFormat sets the color attachment format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing when non-zero (e.g. [gpu.FormatDepth24Plus]).
	DepthFormat gpu.TextureFormat
	// DepthMode selects occluded ([DebugDepthTest]), dimmed X-ray ([DebugDepthXRay]), or always-on-top ([DebugDepthAlways]).
	DepthMode DebugDepthMode
	// XRayAlpha is the alpha multiplier applied to occluded segments in [DebugDepthXRay] mode (default 0.28).
	XRayAlpha float32
	// ReversedZ configures reversed-Z depth comparisons ([1, 0] depth buffer).
	ReversedZ bool
	// SampleCount sets the MSAA sample count (0 or 1 = non-MSAA).
	SampleCount int
	// ViewportWidth and ViewportHeight set the size of the view the lines are drawn into, in the same units as [DebugLine.Width] and [DebugDraw.DefaultWidth]. Zero tracks dev.SurfaceSize() at every draw, which is in physical pixels, so on a HiDPI surface pass the view's size in points (or call [DebugLineRenderer.SetViewport]) to get widths in points.
	ViewportWidth  float32
	ViewportHeight float32
	// Capacity sets the initial segment capacity of the dynamic vertex buffer (<= 0 defaults to 256 segments).
	Capacity int
	// LinearOutput emits linear RGB instead of sRGB (automatically enabled when ColorFormat.IsSRGB()).
	LinearOutput bool
	Retained     bool
}

// DebugLineDrawOptions overrides per-draw pipeline and viewport settings on
// [DebugLineRenderer.DrawWithOptions]. Zero fields inherit from the renderer's
// configured options.
type DebugLineDrawOptions struct {
	ColorFormat    gpu.TextureFormat
	DepthFormat    gpu.TextureFormat
	HasDepthFormat bool
	DepthMode      DebugDepthMode
	HasDepthMode   bool
	ReversedZ      bool
	HasReversedZ   bool
	SampleCount    int
	ViewportWidth  float32
	ViewportHeight float32
	XRayAlpha      float32
	LinearOutput   bool
	HasLinearOut   bool
}

type debugLinePipeKey struct {
	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	sampleCount int
	reversedZ   bool
	depthMode   DebugDepthMode
	linearOut   bool
	xrayPass    bool
}

// DebugLineRenderer uploads [DebugDraw] segments into a dynamic GPU vertex
// buffer and renders them inside a [gpu.RenderPass] with occluded, dimmed
// X-ray, or always-on-top depth testing, supporting both forward-Z and
// reversed-Z depth buffers, MSAA, and multiple draws per encoder via
// dynamic-offset parameter slots.
//
// Call [DebugLineRenderer.BeginFrame] once per frame when issuing multiple
// [DebugLineRenderer.Upload]/[DebugLineRenderer.UploadLines] batches within a
// single command encoder so each upload writes to a distinct vertex sub-range
// and buffers retired by growth are released after submission.
type DebugLineRenderer struct {
	cx          *core.Scope
	dev         *gpu.Device
	camLayout   *gpu.BindGroupLayout
	paramLayout *gpu.BindGroupLayout
	paramBuf    *gpu.Buffer
	paramGroup  *gpu.BindGroup
	paramAlign  uint64
	paramCap    int
	paramNext   int
	shaderMod   *gpu.ShaderModule
	pipelines   map[debugLinePipeKey]*gpu.Pipeline

	vbuf         *gpu.Buffer
	capSegs      int
	vbCursor     uint64 // next free byte offset in vbuf during a BeginFrame() frame
	drawVBOffset uint64 // byte offset in vbuf bound by the next Draw call
	vertCount    uint32
	drawnSinceBF bool
	frameStarted bool

	retiredBufs   []*gpu.Buffer
	retiredGroups []*gpu.BindGroup
	retiredBytes  uint64

	vbTrackID      uint64
	paramTrackID   uint64
	retiredTrackID uint64

	scratch    []byte
	uniformBuf [debugLineUniformSize]byte

	label        string
	colorFormat  gpu.TextureFormat
	depthFormat  gpu.TextureFormat
	depthMode    DebugDepthMode
	xrayAlpha    float32
	reversedZ    bool
	sampleCount  int
	viewportW    float32
	viewportH    float32
	linearOutput bool
	retained     bool
	closed       bool
}

// NewDebugLineRenderer creates a GPU [DebugLineRenderer] on dev scoped to cx.
func NewDebugLineRenderer(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, opts DebugLineRendererOptions) (*DebugLineRenderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if opts.DepthMode > DebugDepthAlways {
		return nil, fmt.Errorf("%w: invalid depth mode %d", ErrInvalidDebugLineRenderer, opts.DepthMode)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.debug_lines"
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	xrayAlpha := opts.XRayAlpha
	if !finite(xrayAlpha) || xrayAlpha <= 0 {
		xrayAlpha = defaultXRayAlpha
	} else if xrayAlpha > 1 {
		xrayAlpha = 1
	}
	// A zero viewport tracks dev.SurfaceSize() at each draw (see viewportSize).
	vpW, vpH := opts.ViewportWidth, opts.ViewportHeight
	if !finite(vpW) || vpW <= 0 || !finite(vpH) || vpH <= 0 {
		vpW, vpH = 0, 0
	}
	capSegs := opts.Capacity
	if capSegs <= 0 {
		capSegs = defaultDebugLineCapacity
	}
	sampleCount := opts.SampleCount
	if sampleCount < 1 {
		sampleCount = 1
	}

	paramAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if paramAlign < 256 {
		paramAlign = 256
	}
	// Round up debugLineUniformSize to a multiple of paramAlign.
	paramAlign = ((debugLineUniformSize + paramAlign - 1) / paramAlign) * paramAlign

	mod, err := compileCachedWGSL(DebugLineWGSL)
	if err != nil {
		return nil, err
	}
	paramLayout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + " params",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	})
	if err != nil {
		return nil, err
	}
	paramCap := defaultDebugLineParamCap
	paramBytes := uint64(paramCap) * paramAlign
	paramBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " params",
		Size:     paramBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = paramLayout.Close()
		return nil, err
	}
	paramGroup, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + " params",
		Layout: paramLayout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  paramBuf,
			Size:    debugLineUniformSize,
		}},
	})
	if err != nil {
		_ = paramBuf.Close()
		_ = paramLayout.Close()
		return nil, err
	}
	vbBytes := uint64(capSegs) * 6 * DebugLineVertexStride
	vbuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " vertices",
		Size:     vbBytes,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = paramGroup.Close()
		_ = paramBuf.Close()
		_ = paramLayout.Close()
		return nil, err
	}

	r := &DebugLineRenderer{
		cx:           cx,
		dev:          dev,
		camLayout:    camLayout,
		paramLayout:  paramLayout,
		paramBuf:     paramBuf,
		paramGroup:   paramGroup,
		paramAlign:   paramAlign,
		paramCap:     paramCap,
		shaderMod:    mod,
		pipelines:    make(map[debugLinePipeKey]*gpu.Pipeline, 4),
		vbuf:         vbuf,
		capSegs:      capSegs,
		scratch:      make([]byte, 0, int(vbBytes)),
		label:        label,
		colorFormat:  colorFmt,
		depthFormat:  opts.DepthFormat,
		depthMode:    opts.DepthMode,
		xrayAlpha:    xrayAlpha,
		reversedZ:    opts.ReversedZ,
		sampleCount:  sampleCount,
		viewportW:    vpW,
		viewportH:    vpH,
		linearOutput: opts.LinearOutput,
		retained:     opts.Retained,
	}
	r.vbTrackID = trackGPUResource(cx, GPUResource{
		Label: label + " vertices",
		Kind:  GPUResourceBuffer,
		Bytes: vbBytes,
		Owner: "debug_lines",
	})
	r.paramTrackID = trackGPUResource(cx, GPUResource{
		Label: label + " params",
		Kind:  GPUResourceBuffer,
		Bytes: paramBytes,
		Owner: "debug_lines",
	})

	// Warm the primary pipeline(s) for the configured mode so creation catches invalid descriptors early.
	if _, err := r.pipelineFor(debugLinePipeKey{
		colorFormat: colorFmt,
		depthFormat: opts.DepthFormat,
		sampleCount: sampleCount,
		reversedZ:   opts.ReversedZ,
		depthMode:   opts.DepthMode,
		linearOut:   opts.LinearOutput || colorFmt.IsSRGB(),
		xrayPass:    false,
	}); err != nil {
		_ = r.Close()
		return nil, err
	}
	if opts.DepthMode == DebugDepthXRay && opts.DepthFormat != gpu.FormatUndefined {
		if _, err := r.pipelineFor(debugLinePipeKey{
			colorFormat: colorFmt,
			depthFormat: opts.DepthFormat,
			sampleCount: sampleCount,
			reversedZ:   opts.ReversedZ,
			depthMode:   opts.DepthMode,
			linearOut:   opts.LinearOutput || colorFmt.IsSRGB(),
			xrayPass:    true,
		}); err != nil {
			_ = r.Close()
			return nil, err
		}
	}
	return r, nil
}

// BeginFrame marks the start of a new submitted frame: it resets the dynamic
// uniform slot cursor and vertex sub-allocation cursor and releases any GPU
// buffers retired during the previous frame's growth. Call BeginFrame once per
// frame when issuing multiple [DebugLineRenderer.Upload] batches or more than
// 64 draw passes in a single command encoder.
func (r *DebugLineRenderer) BeginFrame() {
	if !r.Valid() {
		return
	}
	r.flushRetired()
	r.paramNext = 0
	r.vbCursor = 0
	r.drawVBOffset = 0
	r.drawnSinceBF = false
	r.frameStarted = true
}

func (r *DebugLineRenderer) retireBuffer(buf *gpu.Buffer, bytes uint64) {
	if buf == nil {
		return
	}
	r.retiredBufs = append(r.retiredBufs, buf)
	r.retiredBytes += bytes
	if r.retiredTrackID == 0 {
		r.retiredTrackID = trackGPUResource(r.cx, GPUResource{
			Label: r.label + " retired",
			Kind:  GPUResourceBuffer,
			Bytes: r.retiredBytes,
			Owner: "debug_lines",
		})
	} else {
		updateGPUResource(r.retiredTrackID, GPUResource{
			Label: r.label + " retired",
			Kind:  GPUResourceBuffer,
			Bytes: r.retiredBytes,
			Owner: "debug_lines",
		})
	}
}

func (r *DebugLineRenderer) flushRetired() error {
	var err error
	for _, g := range r.retiredGroups {
		if g != nil {
			err = errors.Join(err, g.Close())
		}
	}
	r.retiredGroups = r.retiredGroups[:0]
	for _, b := range r.retiredBufs {
		if b != nil {
			err = errors.Join(err, b.Close())
		}
	}
	r.retiredBufs = r.retiredBufs[:0]
	if r.retiredTrackID != 0 {
		untrackGPUResource(r.retiredTrackID)
		r.retiredTrackID = 0
	}
	r.retiredBytes = 0
	return err
}

// Valid reports whether r holds open GPU resources and can be uploaded/drawn.
func (r *DebugLineRenderer) Valid() bool {
	return r != nil && !r.closed && r.dev != nil && r.vbuf.Valid() && r.paramBuf.Valid() && r.paramGroup.Valid()
}

// VertexCount returns the number of expanded GPU vertices currently uploaded.
func (r *DebugLineRenderer) VertexCount() uint32 {
	if r == nil {
		return 0
	}
	return r.vertCount
}

// SegmentCount returns the number of 3D line segments currently uploaded.
func (r *DebugLineRenderer) SegmentCount() int {
	if r == nil {
		return 0
	}
	return int(r.vertCount / 6)
}

// SetViewport sets the size of the view the lines are drawn into, in the same units as [DebugLine.Width] (pass the view's size in points for widths in points). A zero or negative size returns to tracking dev.SurfaceSize() at every draw; non-finite sizes are ignored.
func (r *DebugLineRenderer) SetViewport(width, height float32) {
	if r == nil || !finite(width) || !finite(height) {
		return
	}
	if width <= 0 || height <= 0 {
		width, height = 0, 0
	}
	r.viewportW = width
	r.viewportH = height
}

// viewportSize returns the viewport for a draw: the per-draw override, then the size set by [DebugLineRendererOptions] or [DebugLineRenderer.SetViewport], then the device's current surface size.
func (r *DebugLineRenderer) viewportSize(opts DebugLineDrawOptions) (float32, float32) {
	if finite(opts.ViewportWidth) && opts.ViewportWidth > 0 && finite(opts.ViewportHeight) && opts.ViewportHeight > 0 {
		return opts.ViewportWidth, opts.ViewportHeight
	}
	if r.viewportW > 0 && r.viewportH > 0 {
		return r.viewportW, r.viewportH
	}
	if sw, sh := r.dev.SurfaceSize(); sw > 0 && sh > 0 {
		return float32(sw), float32(sh)
	}
	return defaultDebugLineViewportW, defaultDebugLineViewportH
}

// SetDepthMode updates the default [DebugDepthMode] used by [DebugLineRenderer.Draw].
func (r *DebugLineRenderer) SetDepthMode(mode DebugDepthMode) {
	if r == nil || mode > DebugDepthAlways {
		return
	}
	r.depthMode = mode
}

// SetXRayAlpha updates the occluded-segment alpha multiplier for [DebugDepthXRay].
func (r *DebugLineRenderer) SetXRayAlpha(alpha float32) {
	if r == nil || !finite(alpha) || alpha <= 0 {
		return
	}
	if alpha > 1 {
		alpha = 1
	}
	r.xrayAlpha = alpha
}

// SetReversedZ updates whether [DebugLineRenderer.Draw] uses reversed-Z depth comparisons.
func (r *DebugLineRenderer) SetReversedZ(reversedZ bool) {
	if r == nil {
		return
	}
	r.reversedZ = reversedZ
}

// Upload encodes and uploads all lines currently queued in dd.
func (r *DebugLineRenderer) Upload(dd *DebugDraw) error {
	if dd == nil {
		return r.UploadLines(nil, 1.5)
	}
	return r.UploadLines(dd.Lines(), dd.defaultWidth())
}

// UploadLines encodes and uploads lines into r's dynamic GPU vertex buffer,
// growing the buffer automatically when needed. An empty slice clears the draw
// count without writing to the GPU.
//
// When [DebugLineRenderer.BeginFrame] has been called for the current frame,
// consecutive UploadLines calls sub-allocate non-overlapping slices within the
// vertex buffer so earlier [DebugLineRenderer.Draw] calls in the same encoder
// are never clobbered. When growing a buffer already referenced by a draw in
// the current encoder, the replaced buffer is retired safely until the next
// [DebugLineRenderer.BeginFrame] or [DebugLineRenderer.Close].
func (r *DebugLineRenderer) UploadLines(lines []DebugLine, defaultWidth float32) error {
	if !r.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid debug line renderer"}
	}
	r.scratch = AppendDebugLineVertices(r.scratch[:0], lines, defaultWidth)
	if len(r.scratch) == 0 {
		r.vertCount = 0
		return nil
	}
	needBytes := uint64(len(r.scratch))
	needVerts := len(r.scratch) / DebugLineVertexStride
	writeOff := uint64(0)
	if r.frameStarted {
		writeOff = r.vbCursor
	}
	curCapBytes := uint64(r.capSegs) * 6 * DebugLineVertexStride
	if writeOff+needBytes > curCapBytes {
		totalSegs := int((writeOff + needBytes + 6*DebugLineVertexStride - 1) / (6 * DebugLineVertexStride))
		newCap := r.capSegs
		if newCap < 1 {
			newCap = defaultDebugLineCapacity
		}
		for newCap < totalSegs {
			newCap *= 2
		}
		newBytes := uint64(newCap) * 6 * DebugLineVertexStride
		newBuf, err := r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
			Label:    r.label + " vertices",
			Size:     newBytes,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err != nil {
			return err
		}
		oldBuf := r.vbuf
		oldBytes := curCapBytes
		r.vbuf = newBuf
		r.capSegs = newCap
		updateGPUResource(r.vbTrackID, GPUResource{
			Label: r.label + " vertices",
			Kind:  GPUResourceBuffer,
			Bytes: newBytes,
			Owner: "debug_lines",
		})
		if r.drawnSinceBF {
			// Earlier Draw in the same unsubmitted encoder may reference oldBuf: defer close.
			r.retireBuffer(oldBuf, oldBytes)
			writeOff = 0
		} else {
			_ = oldBuf.Close()
			writeOff = 0
		}
	}
	r.dev.WriteBuffer(r.vbuf, writeOff, r.scratch)
	r.drawVBOffset = writeOff
	if r.frameStarted {
		// Align next sub-allocation to 4 bytes (DebugLineVertexStride is already 40).
		r.vbCursor = writeOff + needBytes
	}
	r.vertCount = uint32(needVerts)
	return nil
}

func (r *DebugLineRenderer) writeParamSlot(vpW, vpH, alphaScale float32, reversedZ bool) (uint32, error) {
	if r.paramNext >= r.paramCap {
		if r.frameStarted {
			newCap := r.paramCap * 2
			newBytes := uint64(newCap) * r.paramAlign
			newBuf, err := r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
				Label:    r.label + " params",
				Size:     newBytes,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: r.retained,
			})
			if err != nil {
				return 0, err
			}
			newGroup, err := r.dev.CreateBindGroupDesc(r.cx, gpu.BindGroupDesc{
				Label:  r.label + " params",
				Layout: r.paramLayout,
				Entries: []gpu.BindGroupEntry{{
					Binding: 0,
					Buffer:  newBuf,
					Size:    debugLineUniformSize,
				}},
			})
			if err != nil {
				_ = newBuf.Close()
				return 0, err
			}
			oldBytes := uint64(r.paramCap) * r.paramAlign
			r.retiredGroups = append(r.retiredGroups, r.paramGroup)
			r.retireBuffer(r.paramBuf, oldBytes)
			r.paramBuf = newBuf
			r.paramGroup = newGroup
			r.paramCap = newCap
			r.paramNext = 0
			updateGPUResource(r.paramTrackID, GPUResource{
				Label: r.label + " params",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: "debug_lines",
			})
		} else {
			// Ring-cycle slots when caller does not call BeginFrame(), supporting up to
			// defaultDebugLineParamCap (64) distinct draw passes per submitted encoder.
			r.paramNext = 0
		}
	}
	slot := r.paramNext
	r.paramNext++
	offset := uint64(slot) * r.paramAlign

	rev := float32(0)
	if reversedZ {
		rev = 1
	}
	binary.LittleEndian.PutUint32(r.uniformBuf[0:], math.Float32bits(vpW))
	binary.LittleEndian.PutUint32(r.uniformBuf[4:], math.Float32bits(vpH))
	binary.LittleEndian.PutUint32(r.uniformBuf[8:], math.Float32bits(alphaScale))
	binary.LittleEndian.PutUint32(r.uniformBuf[12:], math.Float32bits(rev))
	r.dev.WriteBuffer(r.paramBuf, offset, r.uniformBuf[:])
	return uint32(offset), nil
}

func (r *DebugLineRenderer) pipelineFor(key debugLinePipeKey) (*gpu.Pipeline, error) {
	if p, ok := r.pipelines[key]; ok && p.Valid() {
		return p, nil
	}
	fragEntry := "fs_main"
	if key.linearOut {
		fragEntry = "fs_linear"
	}
	desc := gpu.PipelineDesc{
		Label:         r.label + "." + key.depthMode.String(),
		Vertex:        gpu.ShaderStage{Module: r.shaderMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: r.shaderMod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{r.camLayout, r.paramLayout},
		VertexBuffers: []gpu.VertexBufferLayout{DebugLineVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:       []gpu.ColorTargetState{{Format: key.colorFormat, Blend: gpu.BlendAlpha()}},
		SampleCount:   key.sampleCount,
		Retained:      r.retained,
	}
	if key.depthFormat != gpu.FormatUndefined {
		var cmp gpu.CompareFunc
		switch key.depthMode {
		case DebugDepthAlways:
			cmp = gpu.CompareAlways
		case DebugDepthXRay:
			if key.xrayPass {
				if key.reversedZ {
					cmp = gpu.CompareLess
				} else {
					cmp = gpu.CompareGreater
				}
			} else {
				cmp = DepthCompareEqual(key.reversedZ)
			}
		default: // DebugDepthTest
			cmp = DepthCompareEqual(key.reversedZ)
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       key.depthFormat,
			DepthWrite:   false,
			DepthCompare: cmp,
		}
	}
	p, err := r.dev.CreatePipeline(r.cx, desc)
	if err != nil {
		return nil, err
	}
	r.pipelines[key] = p
	return p, nil
}

// Draw records the uploaded debug lines into pass using r's configured options.
func (r *DebugLineRenderer) Draw(pass *gpu.RenderPass, camGroup *gpu.BindGroup) error {
	return r.DrawWithOptions(pass, camGroup, DebugLineDrawOptions{})
}

// DrawWithOptions records the uploaded debug lines into pass, allowing per-draw
// overrides of format, depth mode, reversed-Z, MSAA sample count, viewport, or
// X-ray alpha with cached pipelines and dynamic-offset parameter slots so
// multiple calls inside one encoder never clobber each other's uniforms.
func (r *DebugLineRenderer) DrawWithOptions(pass *gpu.RenderPass, camGroup *gpu.BindGroup, opts DebugLineDrawOptions) error {
	if pass == nil || camGroup == nil || !camGroup.Valid() || !r.Valid() || r.vertCount == 0 {
		return nil
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = r.colorFormat
	}
	depthFmt := r.depthFormat
	if opts.HasDepthFormat {
		depthFmt = opts.DepthFormat
	}
	depthMode := r.depthMode
	if opts.HasDepthMode {
		if opts.DepthMode > DebugDepthAlways {
			return fmt.Errorf("%w: invalid depth mode %d", ErrInvalidDebugLineRenderer, opts.DepthMode)
		}
		depthMode = opts.DepthMode
	}
	reversedZ := r.reversedZ
	if opts.HasReversedZ {
		reversedZ = opts.ReversedZ
	}
	sampleCount := r.sampleCount
	if opts.SampleCount > 0 {
		sampleCount = opts.SampleCount
	}
	vpW, vpH := r.viewportSize(opts)
	xrayAlpha := r.xrayAlpha
	if finite(opts.XRayAlpha) && opts.XRayAlpha > 0 {
		xrayAlpha = min(opts.XRayAlpha, 1)
	}
	linearOut := r.linearOutput || colorFmt.IsSRGB()
	if opts.HasLinearOut {
		linearOut = opts.LinearOutput || colorFmt.IsSRGB()
	}

	baseKey := debugLinePipeKey{
		colorFormat: colorFmt,
		depthFormat: depthFmt,
		sampleCount: sampleCount,
		reversedZ:   reversedZ,
		depthMode:   depthMode,
		linearOut:   linearOut,
		xrayPass:    false,
	}
	visPipe, err := r.pipelineFor(baseKey)
	if err != nil {
		return err
	}
	visOff, err := r.writeParamSlot(vpW, vpH, 1.0, reversedZ)
	if err != nil {
		return err
	}

	pass.SetPipeline(visPipe)
	pass.SetBindGroup(CameraGroup, camGroup)
	pass.SetBindGroup(1, r.paramGroup, visOff)
	pass.SetVertexBuffer(0, r.vbuf, r.drawVBOffset)
	pass.Draw(r.vertCount, 0)
	r.drawnSinceBF = true

	if depthMode == DebugDepthXRay && depthFmt != gpu.FormatUndefined {
		occKey := baseKey
		occKey.xrayPass = true
		occPipe, err := r.pipelineFor(occKey)
		if err != nil {
			return err
		}
		occOff, err := r.writeParamSlot(vpW, vpH, xrayAlpha, reversedZ)
		if err != nil {
			return err
		}
		pass.SetPipeline(occPipe)
		pass.SetBindGroup(CameraGroup, camGroup)
		pass.SetBindGroup(1, r.paramGroup, occOff)
		pass.SetVertexBuffer(0, r.vbuf, r.drawVBOffset)
		pass.Draw(r.vertCount, 0)
	}
	return nil
}

// Close releases all GPU buffers, bind groups, layouts, cached pipelines, and
// any retired growth buffers owned by r. Safe to call on nil or more than once.
func (r *DebugLineRenderer) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true
	untrackGPUResource(r.vbTrackID)
	untrackGPUResource(r.paramTrackID)
	r.vbTrackID = 0
	r.paramTrackID = 0
	r.vertCount = 0

	err := r.flushRetired()
	for k, p := range r.pipelines {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.pipelines, k)
	}
	for _, c := range []interface{ Close() error }{r.vbuf, r.paramGroup, r.paramBuf, r.paramLayout} {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	r.vbuf = nil
	r.paramGroup = nil
	r.paramBuf = nil
	r.paramLayout = nil
	return err
}
