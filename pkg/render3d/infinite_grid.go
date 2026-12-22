package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidInfiniteGrid is wrapped by errors returned for malformed
// [InfiniteGrid] options.
var ErrInvalidInfiniteGrid = errors.New("render3d: invalid infinite grid")

const (
	// infiniteGridUniformSize is the byte size of InfiniteGridUniform:
	// minor_color (vec4) + major_color (vec4) + x_axis_color (vec4) + z_axis_color (vec4)
	// + grid_params (minor_step, major_step, fade_start, fade_end)
	// + plane_params (y_offset, quad_extent, line_px, axis_px) = 96 bytes.
	infiniteGridUniformSize = 6 * 16
)

// InfiniteGridWGSL renders an analytical fwidth anti-aliased infinite XZ ground
// plane grid with major/minor subdivisions, highlighted X and Z axes, and
// smooth horizon distance and grazing-angle fade.
//
// The vertex stage generates a camera-following world-space quad directly on
// y = y_offset snapped to exact multiples of major_step (no vertex buffer
// required), so both hardware GPUs and NSGo's software rasterizer interpolate
// exact clip-space depth for standard [0, 1] and reversed [1, 0] depth buffers
// without relying on @builtin(frag_depth)
// (https://github.com/nsgo-dev/nsgo/issues/5097), while evaluating fwidth/fract
// in snapped local XZ coordinates to avoid float32 precision loss at large
// world coordinates.
//
// Bind groups:
//   - @group(0) @binding(0): [CameraWGSL] camera uniform block ([CameraBuffer])
//   - @group(1) @binding(0): InfiniteGridUniform
const InfiniteGridWGSL = CameraWGSL + `
struct InfiniteGridUniform {
	minor_color: vec4<f32>,
	major_color: vec4<f32>,
	x_axis_color: vec4<f32>,
	z_axis_color: vec4<f32>,
	grid_params: vec4<f32>,  // x=minor_step, y=major_step, z=fade_start, w=fade_end
	plane_params: vec4<f32>, // x=y_offset, y=quad_extent, z=line_px, w=axis_px
}

@group(1) @binding(0) var<uniform> grid: InfiniteGridUniform;

struct InfiniteGridOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) cam_pos: vec3<f32>,
	@location(2) local_xz: vec2<f32>,
	@location(3) cam_local_xz: vec2<f32>,
}

fn grid_camera_world_pos() -> vec3<f32> {
	if (camera.eye.w > 0.5) {
		return camera.eye.xyz;
	}
	// Rigid view matrix inverse translation: pos = -(R^T * t) for orthographic cameras.
	let t = camera.view[3].xyz;
	return vec3<f32>(
		-dot(camera.view[0].xyz, t),
		-dot(camera.view[1].xyz, t),
		-dot(camera.view[2].xyz, t),
	);
}

fn grid_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn grid_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		grid_srgb_to_linear_ch(rgb.x),
		grid_srgb_to_linear_ch(rgb.y),
		grid_srgb_to_linear_ch(rgb.z),
	);
}

fn grid_coverage(coord: vec2<f32>, step_size: f32, line_px: f32) -> f32 {
	let scaled = coord / max(step_size, 1e-4);
	let deriv = fwidth(scaled);
	let safe_deriv = max(deriv, vec2<f32>(1e-5, 1e-5));
	let dist = abs(fract(scaled - 0.5) - 0.5) / safe_deriv;
	let lw = max(line_px, 0.5);
	let cov_x = (1.0 - min(dist.x / lw, 1.0)) * clamp(1.0 - deriv.x * 0.5, 0.0, 1.0);
	let cov_z = (1.0 - min(dist.y / lw, 1.0)) * clamp(1.0 - deriv.y * 0.5, 0.0, 1.0);
	return max(cov_x, cov_z);
}

fn eval_infinite_grid(in: InfiniteGridOut) -> vec4<f32> {
	let world_xz = in.world_pos.xz;
	let local_xz = in.local_xz;
	let minor_step = grid.grid_params.x;
	let major_step = grid.grid_params.y;
	let fade_start = grid.grid_params.z;
	let fade_end = grid.grid_params.w;
	let line_px = grid.plane_params.z;
	let axis_px = grid.plane_params.w;

	// Evaluate periodic lines in snapped local_xz (centered near 0) so float32
	// fwidth/fract stays crisp even at large camera coordinates.
	let minor_cov = grid_coverage(local_xz, minor_step, line_px);
	let major_cov = grid_coverage(local_xz, major_step, line_px * 1.25);

	let dx = max(fwidth(local_xz.x), 1e-5);
	let dz = max(fwidth(local_xz.y), 1e-5);
	let x_axis_cov = 1.0 - min(abs(world_xz.y) / (dz * axis_px), 1.0);
	let z_axis_cov = 1.0 - min(abs(world_xz.x) / (dx * axis_px), 1.0);

	// Composite minor -> major -> Z axis -> X axis using premultiplied alpha over.
	var rgb = vec3<f32>(0.0, 0.0, 0.0);
	var a: f32 = 0.0;

	let a_minor = minor_cov * grid.minor_color.a;
	if (a_minor > 0.0) {
		rgb = grid.minor_color.rgb * a_minor;
		a = a_minor;
	}
	let a_major = major_cov * grid.major_color.a;
	if (a_major > 0.0) {
		rgb = grid.major_color.rgb * a_major + rgb * (1.0 - a_major);
		a = a_major + a * (1.0 - a_major);
	}
	let a_z = z_axis_cov * grid.z_axis_color.a;
	if (a_z > 0.0) {
		rgb = grid.z_axis_color.rgb * a_z + rgb * (1.0 - a_z);
		a = a_z + a * (1.0 - a_z);
	}
	let a_x = x_axis_cov * grid.x_axis_color.a;
	if (a_x > 0.0) {
		rgb = grid.x_axis_color.rgb * a_x + rgb * (1.0 - a_x);
		a = a_x + a * (1.0 - a_x);
	}

	let horiz_dist = length(local_xz - in.cam_local_xz);
	let dist_fade = 1.0 - smoothstep(fade_start, max(fade_end, fade_start + 1e-3), horiz_dist);

	var view_dir_y: f32 = 1.0;
	if (camera.eye.w > 0.5) {
		let to_cam = vec3<f32>(in.cam_local_xz.x - local_xz.x, in.cam_pos.y - in.world_pos.y, in.cam_local_xz.y - local_xz.y);
		view_dir_y = abs(to_cam.y) / max(length(to_cam), 1e-4);
	} else {
		view_dir_y = abs(camera.eye.y) / max(length(camera.eye.xyz), 1e-4);
	}
	let angle_fade = smoothstep(0.0, 0.08, view_dir_y);

	let final_a = clamp(a * dist_fade * angle_fade, 0.0, 1.0);
	if (final_a < 0.002) {
		discard;
	}
	let straight_rgb = rgb / max(a, 1e-4);
	return vec4<f32>(straight_rgb, final_a);
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> InfiniteGridOut {
	var corner = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		corner = vec2<f32>(1.0, -1.0);
	} else if (vid == 2u) {
		corner = vec2<f32>(1.0, 1.0);
	} else if (vid == 3u) {
		corner = vec2<f32>(-1.0, -1.0);
	} else if (vid == 4u) {
		corner = vec2<f32>(1.0, 1.0);
	} else if (vid == 5u) {
		corner = vec2<f32>(-1.0, 1.0);
	}

	let cam_pos = grid_camera_world_pos();
	let major_step = max(grid.grid_params.y, 1e-4);
	let snapped_xz = floor(cam_pos.xz / major_step) * major_step;
	let extent = max(grid.plane_params.y, abs(cam_pos.y - grid.plane_params.x) * 8.0);
	let local_xz = corner * extent;
	let world_pos = vec3<f32>(
		snapped_xz.x + local_xz.x,
		grid.plane_params.x,
		snapped_xz.y + local_xz.y,
	);

	var out: InfiniteGridOut;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.world_pos = world_pos;
	out.cam_pos = cam_pos;
	out.local_xz = local_xz;
	out.cam_local_xz = cam_pos.xz - snapped_xz;
	return out;
}

@fragment
fn fs_main(in: InfiniteGridOut) -> @location(0) vec4<f32> {
	return eval_infinite_grid(in);
}

@fragment
fn fs_linear(in: InfiniteGridOut) -> @location(0) vec4<f32> {
	let c = eval_infinite_grid(in);
	return vec4<f32>(grid_srgb_to_linear(c.rgb), c.a);
}
`

// InfiniteGridOptions configures [NewInfiniteGrid] and [InfiniteGrid.Update].
// Zero fields take sensible defaults.
type InfiniteGridOptions struct {
	Label string
	// MinorStep is the world-space spacing between minor grid lines (default 1.0).
	MinorStep float32
	// MajorEvery is the number of minor cells per major grid line (default 10).
	MajorEvery int
	// MinorColor is the sRGB RGBA color of minor grid lines.
	MinorColor core.Color
	// MajorColor is the sRGB RGBA color of major grid lines.
	MajorColor core.Color
	// XAxisColor is the sRGB RGBA color of the highlighted X axis (z == 0).
	XAxisColor core.Color
	// ZAxisColor is the sRGB RGBA color of the highlighted Z axis (x == 0).
	ZAxisColor core.Color
	// FadeStart is the horizontal distance from the camera where horizon fading begins (default 25.0).
	FadeStart float32
	// FadeEnd is the horizontal distance from the camera where the grid fades out completely (default 100.0).
	FadeEnd float32
	// YOffset is the world-space Y coordinate of the XZ grid plane (default 0.0).
	YOffset float32
	// ReversedZ configures reversed-Z depth testing ([1, 0] depth buffer).
	ReversedZ bool
	// SampleCount sets the MSAA sample count (0 or 1 = non-MSAA).
	SampleCount int
	// ColorFormat sets the color attachment format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing against scene geometry when non-zero.
	DepthFormat gpu.TextureFormat
	// LinearOutput emits linear RGB instead of sRGB (automatically enabled when ColorFormat.IsSRGB()).
	LinearOutput bool
	Retained     bool
}

func normalizeInfiniteGridOptions(opts InfiniteGridOptions) (InfiniteGridOptions, error) {
	if opts.MinorStep < 0 || !finite(opts.MinorStep) {
		return opts, fmt.Errorf("%w: minor step %v must be finite and non-negative", ErrInvalidInfiniteGrid, opts.MinorStep)
	}
	if opts.MinorStep == 0 {
		opts.MinorStep = 1
	}
	if opts.MajorEvery < 0 {
		return opts, fmt.Errorf("%w: major every %d must be non-negative", ErrInvalidInfiniteGrid, opts.MajorEvery)
	}
	if opts.MajorEvery == 0 {
		opts.MajorEvery = 10
	}
	majorStep := opts.MinorStep * float32(opts.MajorEvery)
	if !finite(majorStep) || majorStep <= 0 {
		return opts, fmt.Errorf("%w: major step (%v * %d) must be finite and positive", ErrInvalidInfiniteGrid, opts.MinorStep, opts.MajorEvery)
	}
	if !finite(opts.FadeStart) || opts.FadeStart < 0 {
		return opts, fmt.Errorf("%w: fade start %v must be finite and non-negative", ErrInvalidInfiniteGrid, opts.FadeStart)
	}
	if !finite(opts.FadeEnd) || opts.FadeEnd < 0 {
		return opts, fmt.Errorf("%w: fade end %v must be finite and non-negative", ErrInvalidInfiniteGrid, opts.FadeEnd)
	}
	if !finite(opts.YOffset) {
		return opts, fmt.Errorf("%w: y offset %v must be finite", ErrInvalidInfiniteGrid, opts.YOffset)
	}
	if opts.FadeStart == 0 && opts.FadeEnd == 0 {
		opts.FadeStart = 25
		opts.FadeEnd = 100
	} else if opts.FadeEnd <= opts.FadeStart {
		opts.FadeEnd = opts.FadeStart + 50
		if !finite(opts.FadeEnd) {
			return opts, fmt.Errorf("%w: fade end overflow for fade start %v", ErrInvalidInfiniteGrid, opts.FadeStart)
		}
	}
	if opts.MinorColor == 0 {
		opts.MinorColor = core.RGBA(0x64748b, 0.35)
	}
	if opts.MajorColor == 0 {
		opts.MajorColor = core.RGBA(0x94a3b8, 0.65)
	}
	if opts.XAxisColor == 0 {
		opts.XAxisColor = core.RGBA(0xef4444, 0.9)
	}
	if opts.ZAxisColor == 0 {
		opts.ZAxisColor = core.RGBA(0x3b82f6, 0.9)
	}
	if opts.SampleCount < 1 {
		opts.SampleCount = 1
	}
	return opts, nil
}

// InfiniteGrid renders a GPU shader-based infinite fading XZ ground plane grid
// with analytical fwidth anti-aliasing, highlighted X/Z axes, and depth testing
// against scene geometry.
type InfiniteGrid struct {
	dev     *gpu.Device
	pipe    *gpu.Pipeline
	layout  *gpu.BindGroupLayout
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
	opts    InfiniteGridOptions
	scratch [infiniteGridUniformSize]byte
	closed  bool
}

// NewInfiniteGrid creates a GPU [InfiniteGrid] renderer on dev scoped to cx.
func NewInfiniteGrid(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, opts InfiniteGridOptions) (*InfiniteGrid, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	norm, err := normalizeInfiniteGridOptions(opts)
	if err != nil {
		return nil, err
	}
	label := norm.Label
	if label == "" {
		label = "render3d.infinite_grid"
	}
	norm.Label = label
	colorFmt := norm.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	norm.ColorFormat = colorFmt

	mod, err := compileCachedWGSL(InfiniteGridWGSL)
	if err != nil {
		return nil, err
	}
	layout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + " uniform",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		return nil, err
	}
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " uniform",
		Size:     infiniteGridUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: norm.Retained,
	})
	if err != nil {
		_ = layout.Close()
		return nil, err
	}
	group, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:   label + " uniform",
		Layout:  layout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: infiniteGridUniformSize}},
	})
	if err != nil {
		_ = buf.Close()
		_ = layout.Close()
		return nil, err
	}

	fragEntry := "fs_main"
	if norm.LinearOutput || colorFmt.IsSRGB() {
		fragEntry = "fs_linear"
	}
	desc := gpu.PipelineDesc{
		Label:       label,
		Vertex:      gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:    gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:     []*gpu.BindGroupLayout{camLayout, layout},
		Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:     []gpu.ColorTargetState{{Format: colorFmt, Blend: gpu.BlendAlpha()}},
		SampleCount: norm.SampleCount,
		Retained:    norm.Retained,
	}
	if norm.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       norm.DepthFormat,
			DepthWrite:   false,
			DepthCompare: DepthCompareEqual(norm.ReversedZ),
		}
	}
	pipe, err := dev.CreatePipeline(cx, desc)
	if err != nil {
		_ = group.Close()
		_ = buf.Close()
		_ = layout.Close()
		return nil, err
	}

	g := &InfiniteGrid{
		dev:    dev,
		pipe:   pipe,
		layout: layout,
		buf:    buf,
		group:  group,
		opts:   norm,
	}
	g.trackID = trackGPUResource(cx, GPUResource{
		Label: label + " uniform",
		Kind:  GPUResourceBuffer,
		Bytes: infiniteGridUniformSize,
		Owner: "infinite_grid",
	})
	g.uploadUniform()
	return g, nil
}

func putColorVec4(dst []byte, c core.Color) {
	r, g, b, a := c.Components()
	binary.LittleEndian.PutUint32(dst[0:], math.Float32bits(float32(r)))
	binary.LittleEndian.PutUint32(dst[4:], math.Float32bits(float32(g)))
	binary.LittleEndian.PutUint32(dst[8:], math.Float32bits(float32(b)))
	binary.LittleEndian.PutUint32(dst[12:], math.Float32bits(float32(a)))
}

func (g *InfiniteGrid) uploadUniform() {
	putColorVec4(g.scratch[0:16], g.opts.MinorColor)
	putColorVec4(g.scratch[16:32], g.opts.MajorColor)
	putColorVec4(g.scratch[32:48], g.opts.XAxisColor)
	putColorVec4(g.scratch[48:64], g.opts.ZAxisColor)

	majorStep := g.opts.MinorStep * float32(g.opts.MajorEvery)
	binary.LittleEndian.PutUint32(g.scratch[64:], math.Float32bits(g.opts.MinorStep))
	binary.LittleEndian.PutUint32(g.scratch[68:], math.Float32bits(majorStep))
	binary.LittleEndian.PutUint32(g.scratch[72:], math.Float32bits(g.opts.FadeStart))
	binary.LittleEndian.PutUint32(g.scratch[76:], math.Float32bits(g.opts.FadeEnd))

	quadExtent := max(g.opts.FadeEnd*1.5, 200.0)
	if !finite(quadExtent) {
		quadExtent = 200.0
	}
	binary.LittleEndian.PutUint32(g.scratch[80:], math.Float32bits(g.opts.YOffset))
	binary.LittleEndian.PutUint32(g.scratch[84:], math.Float32bits(quadExtent))
	binary.LittleEndian.PutUint32(g.scratch[88:], math.Float32bits(1.0))
	binary.LittleEndian.PutUint32(g.scratch[92:], math.Float32bits(1.5))

	g.dev.WriteBuffer(g.buf, 0, g.scratch[:])
}

// Valid reports whether g holds open GPU resources and can be drawn.
func (g *InfiniteGrid) Valid() bool {
	return g != nil && !g.closed && g.pipe.Valid() && g.buf.Valid() && g.group.Valid()
}

// Options returns the current normalized [InfiniteGridOptions] of g.
func (g *InfiniteGrid) Options() InfiniteGridOptions {
	if g == nil {
		return InfiniteGridOptions{}
	}
	return g.opts
}

// Update updates the grid's uniform parameters (MinorStep, MajorEvery, colors,
// FadeStart, FadeEnd, YOffset) without recreating pipelines. Pipeline-level
// fields (ColorFormat, DepthFormat, ReversedZ, SampleCount, LinearOutput) remain
// fixed from [NewInfiniteGrid], and an empty Label preserves the existing label.
//
// InfiniteGrid owns a single uniform buffer; calling Update more than once
// before submitting the frame overwrites the uniform data for earlier draws
// of the same InfiniteGrid in that submission. Use separate InfiniteGrid
// instances if one submission must draw distinct grid planes simultaneously.
func (g *InfiniteGrid) Update(opts InfiniteGridOptions) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: invalid infinite grid"}
	}
	norm, err := normalizeInfiniteGridOptions(opts)
	if err != nil {
		return err
	}
	if norm.Label == "" {
		norm.Label = g.opts.Label
	}
	// Preserve pipeline-immutable fields.
	norm.ColorFormat = g.opts.ColorFormat
	norm.DepthFormat = g.opts.DepthFormat
	norm.ReversedZ = g.opts.ReversedZ
	norm.SampleCount = g.opts.SampleCount
	norm.LinearOutput = g.opts.LinearOutput
	norm.Retained = g.opts.Retained
	g.opts = norm
	g.uploadUniform()
	return nil
}

// Draw records the infinite fading XZ grid draw into pass using camGroup at
// [CameraGroup].
func (g *InfiniteGrid) Draw(pass *gpu.RenderPass, camGroup *gpu.BindGroup) {
	if pass == nil || camGroup == nil || !camGroup.Valid() || !g.Valid() {
		return
	}
	pass.SetPipeline(g.pipe)
	pass.SetBindGroup(CameraGroup, camGroup)
	pass.SetBindGroup(1, g.group)
	pass.Draw(6, 0)
}

// Close releases all GPU resources owned by g. Safe to call on nil or more than once.
func (g *InfiniteGrid) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	untrackGPUResource(g.trackID)
	g.trackID = 0
	var err error
	for _, c := range []interface{ Close() error }{g.pipe, g.group, g.buf, g.layout} {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	g.pipe = nil
	g.group = nil
	g.buf = nil
	g.layout = nil
	return err
}
