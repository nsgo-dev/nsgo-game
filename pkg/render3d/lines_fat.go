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

// LineCap selects how [FatLinePipeline] shapes the ends of each line segment.
type LineCap uint8

const (
	// LineCapRound draws semicircular caps of radius width/2 around each
	// segment endpoint, which also forms clean rounded joins at shared polyline
	// vertices.
	LineCapRound LineCap = iota
	// LineCapButt cuts each segment cleanly flush at its endpoints.
	LineCapButt
	// LineCapSquare extends each segment by width/2 past its endpoints with flat
	// ends.
	LineCapSquare
)

// String returns a human-readable cap mode name.
func (c LineCap) String() string {
	switch c {
	case LineCapRound:
		return "round"
	case LineCapButt:
		return "butt"
	case LineCapSquare:
		return "square"
	default:
		return fmt.Sprintf("LineCap(%d)", uint8(c))
	}
}

// Vertex layouts for instanced screen-space fat lines ([FatLinePipeline]).
const (
	fatLineQuadStride = 8
	// FatLineInstanceStride is the byte size of one packed segment instance:
	// start_pos_dist (16) + end_pos_dist (16) + start_color (16) + end_color (16).
	FatLineInstanceStride = 64

	fatLineUniformSize = 160 // mat4 (64) + tint (16) + dash (16) + params (16) + style (16) + extra (16) + emissive (16)
)

// FatLineQuadVertexLayout returns the slot-0 per-vertex layout for the shared
// 4-vertex unit segment quad (@location(0) corner: vec2<f32>).
func FatLineQuadVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   fatLineQuadStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x2, Offset: 0, Location: 0},
		},
	}
}

// FatLineInstanceVertexLayout returns the slot-1 per-instance layout matching
// [GPULineMesh.SegmentBuffer] and [FatLineWGSL].
func FatLineInstanceVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   FatLineInstanceStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 1},  // start_pos.xyz, start_dist
			{Format: gpu.VertexFloat32x4, Offset: 16, Location: 2}, // end_pos.xyz, end_dist
			{Format: gpu.VertexFloat32x4, Offset: 32, Location: 3}, // start_color (linear RGBA)
			{Format: gpu.VertexFloat32x4, Offset: 48, Location: 4}, // end_color (linear RGBA)
		},
	}
}

// FatLineWGSL implements portable screen-space fat 3D lines (Line2-style) via
// instanced quad expansion in the vertex shader.
//
// Each segment is clipped against the camera near plane in homogeneous clip
// space before perspective division (supporting both standard-Z [0, 1] and
// reversed-Z [1, 0] depth buffers) so endpoints behind the camera never invert
// or explode across the viewport. Degenerate / zero-length screen-space
// segments are guarded against normalize(0). Screen-linear local pixel
// coordinates are reconstructed via perspective un-weighting without relying on
// @interpolate(flat), @interpolate(linear), or @builtin(position).xy, ensuring
// viewport/scissor invariance and full portability across WebGPU, Metal,
// Vulkan, D3D12, GLES3, WebGL 2, and NSGo's software GPU.
const FatLineWGSL = CameraWGSL + `
struct FatLineUniform {
	model: mat4x4<f32>,
	tint: vec4<f32>,     // linear rgb, effective alpha
	dash: vec4<f32>,     // x=dash_size, y=gap_size, z=dash_offset, w=dash_scale
	params: vec4<f32>,   // x=res_x, y=res_y, z=width, w=world_units_flag
	style: vec4<f32>,    // x=cap_mode (0=round,1=butt,2=square), y=aa_flag, z=opaque_flag, w=reversed_z_flag
	extra: vec4<f32>,    // x=alpha_cutoff, y=0, z=0, w=0
	emissive: vec4<f32>, // additive linear rgb, w=0
}

@group(1) @binding(0) var<uniform> fat_line: FatLineUniform;

struct FatLineVertexIn {
	@location(0) corner: vec2<f32>,       // x in {-1, +1} across, y in {0, 1} along
	@location(1) start_pos_dist: vec4<f32>,
	@location(2) end_pos_dist: vec4<f32>,
	@location(3) start_color: vec4<f32>,
	@location(4) end_color: vec4<f32>,
}

struct FatLineVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) col0: vec4<f32>,
	@location(1) col1: vec4<f32>,
	@location(2) screen_uvw: vec3<f32>, // (u_px * w, v_px * w, w) for exact screen-linear recovery
	@location(3) seg_geom: vec4<f32>,   // (hw0, hw1, seg_len_px, 0)
	@location(4) seg_dist_w: vec4<f32>, // (dist0, dist1, norm_iw0, norm_iw1)
}

fn fat_near_signed_dist(c: vec4<f32>, reversed_z: f32) -> f32 {
	if (reversed_z > 0.5) {
		return c.w - c.z;
	}
	return c.z;
}

@vertex
fn vs_main(in: FatLineVertexIn) -> FatLineVertexOut {
	var out: FatLineVertexOut;
	let world0 = fat_line.model * vec4<f32>(in.start_pos_dist.xyz, 1.0);
	let world1 = fat_line.model * vec4<f32>(in.end_pos_dist.xyz, 1.0);
	var c0 = camera.view_proj * world0;
	var c1 = camera.view_proj * world1;
	var col0 = in.start_color;
	var col1 = in.end_color;
	var dist0 = in.start_pos_dist.w;
	var dist1 = in.end_pos_dist.w;

	let rev_z = fat_line.style.w;
	let d0 = fat_near_signed_dist(c0, rev_z);
	let d1 = fat_near_signed_dist(c1, rev_z);

	// Cull segments completely behind the near plane.
	if (d0 < 0.0 && d1 < 0.0) {
		out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
		out.col0 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		out.col1 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		out.screen_uvw = vec3<f32>(0.0, 0.0, 1.0);
		out.seg_geom = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		out.seg_dist_w = vec4<f32>(0.0, 0.0, 1.0, 1.0);
		return out;
	}

	// Clip segment crossing the near plane in clip space before perspective divide.
	if (d0 < 0.0) {
		let t = clamp(-d0 / max(d1 - d0, 1e-6), 0.0, 1.0);
		c0 = mix(c0, c1, t);
		col0 = mix(col0, col1, t);
		dist0 = mix(dist0, dist1, t);
	} else if (d1 < 0.0) {
		let t = clamp(d0 / max(d0 - d1, 1e-6), 0.0, 1.0);
		c1 = mix(c0, c1, t);
		col1 = mix(col0, col1, t);
		dist1 = mix(dist0, dist1, t);
	}

	// Guard against degenerate projections where clip.w <= 0 at or past near.
	let w_eps = 1e-5;
	if (c0.w < w_eps && c1.w < w_eps) {
		out.clip = vec4<f32>(0.0, 0.0, 2.0, 1.0);
		out.col0 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		out.col1 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		out.screen_uvw = vec3<f32>(0.0, 0.0, 1.0);
		out.seg_geom = vec4<f32>(0.0, 0.0, 0.0, 0.0);
		out.seg_dist_w = vec4<f32>(0.0, 0.0, 1.0, 1.0);
		return out;
	}
	if (c0.w < w_eps) {
		let t = clamp((w_eps - c0.w) / max(c1.w - c0.w, 1e-6), 0.0, 1.0);
		c0 = mix(c0, c1, t);
		col0 = mix(col0, col1, t);
		dist0 = mix(dist0, dist1, t);
	} else if (c1.w < w_eps) {
		let t = clamp((c0.w - w_eps) / max(c0.w - c1.w, 1e-6), 0.0, 1.0);
		c1 = mix(c0, c1, t);
		col1 = mix(col0, col1, t);
		dist1 = mix(dist0, dist1, t);
	}

	let res = max(fat_line.params.xy, vec2<f32>(1.0, 1.0));
	let ndc0 = c0.xyz / c0.w;
	let ndc1 = c1.xyz / c1.w;
	let p0 = ndc0.xy * (0.5 * res);
	let p1 = ndc1.xy * (0.5 * res);

	let delta = p1 - p0;
	let seg_len = length(delta);
	var dir = vec2<f32>(1.0, 0.0);
	if (seg_len > 1e-4) {
		dir = delta / seg_len;
	}
	let perp = vec2<f32>(-dir.y, dir.x);

	let width = max(fat_line.params.z, 0.0);
	let max_hw = max(res.x, res.y) * 2.0;
	var hw0 = width * 0.5;
	var hw1 = width * 0.5;
	if (fat_line.params.w > 0.5) {
		// WorldUnits mode: convert world-space diameter to pixels at each endpoint's clip w.
		let proj_y = max(abs(camera.proj[1][1]), 1e-6);
		let scale = width * proj_y * res.y * 0.25;
		hw0 = clamp(scale / max(abs(c0.w), w_eps), 0.0, max_hw);
		hw1 = clamp(scale / max(abs(c1.w), w_eps), 0.0, max_hw);
	} else {
		hw0 = clamp(hw0, 0.0, max_hw);
		hw1 = clamp(hw1, 0.0, max_hw);
	}

	let cap_mode = fat_line.style.x;
	let aa_pad = select(0.0, 1.0, fat_line.style.y > 0.5);

	let is_end = in.corner.y > 0.5;
	let p = select(p0, p1, is_end);
	let c = select(c0, c1, is_end);
	let ndc = select(ndc0, ndc1, is_end);
	let hw = select(hw0, hw1, is_end);

	// Round (0) and Square (2) caps extend by hw + aa_pad; Butt (1) extends only by aa_pad.
	var cap_ext = aa_pad;
	if (cap_mode < 0.5 || cap_mode >= 1.5) {
		cap_ext = hw + aa_pad;
	}

	let along_sign = select(-1.0, 1.0, is_end);
	let offset_px = dir * (along_sign * cap_ext) + perp * (in.corner.x * (hw + aa_pad));
	let vert_px = p + offset_px;
	let rel_px = vert_px - p0;
	let u_px = dot(rel_px, dir);
	let v_px = dot(rel_px, perp);

	// Normalize (1/w0, 1/w1) by their maximum so perspective interpolation stays
	// scale-invariant even for very distant endpoints (w > 1e6) under infinite Reversed-Z.
	let iw0_raw = 1.0 / max(c0.w, w_eps);
	let iw1_raw = 1.0 / max(c1.w, w_eps);
	let iw_max = max(max(iw0_raw, iw1_raw), 1e-30);
	let iw0 = iw0_raw / iw_max;
	let iw1 = iw1_raw / iw_max;

	let out_ndc_xy = ndc.xy + offset_px * (2.0 / res);
	out.clip = vec4<f32>(out_ndc_xy * c.w, c.z, c.w);
	out.col0 = col0;
	out.col1 = col1;
	out.screen_uvw = vec3<f32>(u_px * c.w, v_px * c.w, c.w);
	out.seg_geom = vec4<f32>(hw0, hw1, seg_len, 0.0);
	out.seg_dist_w = vec4<f32>(dist0, dist1, iw0, iw1);
	return out;
}

fn fat_linear_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(max(v, 1e-5), 1.0 / 2.4) - 0.055;
}

fn fat_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		fat_linear_to_srgb_ch(rgb.x),
		fat_linear_to_srgb_ch(rgb.y),
		fat_linear_to_srgb_ch(rgb.z),
	);
}

fn fat_eval(in: FatLineVertexOut) -> vec4<f32> {
	let inv_w = 1.0 / max(abs(in.screen_uvw.z), 1e-6);
	let u = in.screen_uvw.x * inv_w;
	let v = in.screen_uvw.y * inv_w;
	let hw0 = in.seg_geom.x;
	let hw1 = in.seg_geom.y;
	let seg_len = in.seg_geom.z;

	var s = 0.0;
	if (seg_len > 1e-4) {
		s = clamp(u / seg_len, 0.0, 1.0);
	}
	let hw = mix(hw0, hw1, s);

	// Exact perspective-correct 3D parameter t_3d in [0, 1] (clamped on caps).
	let iw0 = in.seg_dist_w.z;
	let iw1 = in.seg_dist_w.w;
	let denom = max((1.0 - s) * iw0 + s * iw1, 1e-6);
	let t_3d = clamp((s * iw1) / denom, 0.0, 1.0);

	if (fat_line.dash.x > 0.0 && fat_line.dash.y > 0.0) {
		let d_arc = mix(in.seg_dist_w.x, in.seg_dist_w.y, t_3d);
		let period = fat_line.dash.x + fat_line.dash.y;
		let scaled_d = d_arc * fat_line.dash.w + fat_line.dash.z;
		let phase = scaled_d - floor(scaled_d / period) * period;
		if (phase > fat_line.dash.x) {
			discard;
		}
	}

	// Signed distance from fragment to capped segment in screen pixels.
	let cap_mode = fat_line.style.x;
	var sdf = 0.0;
	if (cap_mode < 0.5) {
		// Round cap / round join.
		let du = max(max(-u, u - seg_len), 0.0);
		sdf = length(vec2<f32>(du, v)) - hw;
	} else if (cap_mode < 1.5) {
		// Butt cap.
		let du = max(-u, u - seg_len);
		let dv = abs(v) - hw;
		sdf = max(du, dv);
	} else {
		// Square cap.
		let du = max(-u, u - seg_len) - hw;
		let dv = abs(v) - hw;
		sdf = max(du, dv);
	}

	var cov = 0.0;
	if (fat_line.style.y > 0.5) {
		cov = 1.0 - smoothstep(-0.5, 0.5, sdf);
	} else {
		cov = select(0.0, 1.0, sdf <= 0.0);
	}

	let vcol = mix(in.col0, in.col1, t_3d);
	let rgb = max(vcol.rgb * fat_line.tint.rgb + fat_line.emissive.rgb, vec3<f32>(0.0, 0.0, 0.0));
	let base_a = clamp(vcol.a * fat_line.tint.a, 0.0, 1.0);
	if (fat_line.extra.x > 0.0 && base_a < fat_line.extra.x) {
		discard;
	}

	if (fat_line.style.z > 0.5) {
		// Opaque pipeline: hard silhouette cutoff so depth writes stay crisp.
		if (cov < 0.5) {
			discard;
		}
		return vec4<f32>(rgb, 1.0);
	}

	let out_a = base_a * cov;
	if (out_a <= 0.001) {
		discard;
	}
	return vec4<f32>(rgb, out_a);
}

@fragment
fn fs_main(in: FatLineVertexOut) -> @location(0) vec4<f32> {
	let c = fat_eval(in);
	return vec4<f32>(fat_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: FatLineVertexOut) -> @location(0) vec4<f32> {
	return fat_eval(in);
}
`

// FatLinePipelineOptions configures [NewFatLinePipeline].
type FatLinePipelineOptions struct {
	Label        string
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	ReversedZ    bool
	DepthWrite   *bool
	NoDepthTest  bool
	AlphaBlend   bool
	SampleCount  int
	LinearOutput bool
	CameraLayout *gpu.BindGroupLayout
	Retained     bool
}

// FatLineDrawOptions configures a single [FatLinePipeline.Draw] call.
type FatLineDrawOptions struct {
	// Model transforms the line mesh from object space to world space; zero value is identity.
	Model math3d.Mat4
	// Color is a linear RGBA tint multiplied with vertex colors; when Color, Emissive, and Opacity are all zero, Color defaults to opaque white (1, 1, 1, 1).
	Color math3d.Vec4
	// Emissive is an additive linear RGB term added after vertex-color * Color tinting (not multiplied by vertex color).
	Emissive math3d.Vec3
	// Opacity scales alpha in [0, 1]; zero value defaults to 1.0 (pass Opacity: 1 with Color.W: 0 for fully transparent lines).
	Opacity float32
	// AlphaCutoff discards fragments whose combined alpha is below AlphaCutoff when > 0.
	AlphaCutoff float32
	// Width is the line thickness in pixels when WorldUnits is false, or in world units when WorldUnits is true. Values <= 0 default to 1.0.
	Width float32
	// WorldUnits switches Width from constant screen-space pixels to perspective world-space units.
	WorldUnits bool
	// Resolution is the active viewport (width, height) in pixels; non-positive components fall back to dev.SurfaceSize().
	Resolution math3d.Vec2
	// Cap selects segment endcap style ([LineCapRound], [LineCapButt], or [LineCapSquare]).
	Cap LineCap
	// Antialias enables SDF edge anti-aliasing; nil defaults to true when the pipeline uses AlphaBlend and false otherwise.
	Antialias *bool
	// DashSize and GapSize enable cumulative 3D arc-length dashing when both are > 0.
	DashSize float32
	GapSize  float32
	// DashOffset shifts the dash phase along cumulative arc length.
	DashOffset float32
	// DashScale scales vertex arc distance before applying DashSize/GapSize; <= 0 defaults to 1.0.
	DashScale float32
}

// DefaultFatLineDrawOptions returns [FatLineDrawOptions] with an identity
// transform, opaque white tint, 2 px screen-space width, and round caps.
func DefaultFatLineDrawOptions() FatLineDrawOptions {
	return FatLineDrawOptions{
		Model:     math3d.Mat4Identity(),
		Color:     math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Opacity:   1,
		Width:     2,
		Cap:       LineCapRound,
		DashScale: 1,
	}
}

// FatLinePipeline renders portable screen-space fat 3D lines (Line2-style) by
// expanding each segment instance of a [GPULineMesh] into a depth-tested,
// near-plane-clipped screen-space quad in the vertex shader.
type FatLinePipeline struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	retained    bool
	alphaBlend  bool
	reversedZ   bool
	pipe        *gpu.Pipeline
	pipeTrackID uint64
	drawLayout  *gpu.BindGroupLayout

	quadVB      *gpu.Buffer
	quadIB      *gpu.Buffer
	quadVBTrack uint64
	quadIBTrack uint64

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringBG       *gpu.BindGroup
	ringTrackID  uint64
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	frameStarted bool
	retired      []lineRetiredRing

	scratch [fatLineUniformSize]byte
	dynOff  [1]uint32
	closed  bool
}

// NewFatLinePipeline compiles the portable screen-space fat-line pipeline on
// dev, scoped to cx.
func NewFatLinePipeline(cx *core.Scope, dev *gpu.Device, opts FatLinePipelineOptions) (*FatLinePipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLine)
	}
	if opts.CameraLayout == nil || !opts.CameraLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: FatLinePipeline requires a valid CameraLayout"}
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
		label = "render3d.fat_lines"
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((fatLineUniformSize + align - 1) / align) * align

	mod, err := compileCachedWGSL(FatLineWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile fat line shader: %w", ErrInvalidLine, err)
	}

	fragEntry := "fs_main"
	if opts.LinearOutput || colorFmt.IsSRGB() {
		fragEntry = "fs_linear"
	}

	var depthState *gpu.DepthStencilState
	if opts.DepthFormat != gpu.FormatUndefined {
		depthWrite := !opts.AlphaBlend
		if opts.DepthWrite != nil {
			depthWrite = *opts.DepthWrite
		}
		cmp := DepthCompareEqual(opts.ReversedZ)
		if opts.NoDepthTest {
			cmp = gpu.CompareAlways
		}
		depthState = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   depthWrite,
			DepthCompare: cmp,
		}
	}

	target := gpu.ColorTargetState{
		Format:    colorFmt,
		WriteMask: gpu.ColorWriteAll,
	}
	if opts.AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}

	baseScope := ownedChildScope(cx)
	p := &FatLinePipeline{
		cx:         cx,
		baseScope:  baseScope,
		dev:        dev,
		label:      label,
		retained:   opts.Retained,
		alphaBlend: opts.AlphaBlend,
		reversedZ:  opts.ReversedZ,
		ringAlign:  align,
		ringCap:    lineDefaultRingCap,
	}

	fail := func(err error) (*FatLinePipeline, error) {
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

		p.pipe, err = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:    label + ".pipeline",
			Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment: gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
			Layouts:  []*gpu.BindGroupLayout{opts.CameraLayout, p.drawLayout},
			VertexBuffers: []gpu.VertexBufferLayout{
				FatLineQuadVertexLayout(),
				FatLineInstanceVertexLayout(),
			},
			Primitive:    gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil: depthState,
			Targets:      []gpu.ColorTargetState{target},
			SampleCount:  sampleCount,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}
		p.pipeTrackID = trackGPUPipeline(baseScope, label+".pipeline", lineResourceOwner)

		// Shared unit segment quad: corner.x in {-1, +1} (across), corner.y in {0, 1} (along).
		verts := [...]float32{
			-1, 0,
			1, 0,
			1, 1,
			-1, 1,
		}
		vBytes := make([]byte, len(verts)*4)
		for i, f := range verts {
			binary.LittleEndian.PutUint32(vBytes[i*4:], math.Float32bits(f))
		}
		iBytes := make([]byte, 16) // 6 uint16 indices padded to 4-byte boundary
		indices := [...]uint16{0, 1, 2, 0, 2, 3}
		for i, idx := range indices {
			binary.LittleEndian.PutUint16(iBytes[i*2:], idx)
		}

		p.quadVB, err = dev.CreateBuffer(baseScope, gpu.BufferDesc{
			Label:    label + ".quad.vertices",
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     vBytes,
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.quadVBTrack = trackGPUResource(baseScope, GPUResource{
			Label: label + ".quad.vertices",
			Kind:  GPUResourceBuffer,
			Bytes: p.quadVB.Size(),
			Owner: lineResourceOwner,
		})

		p.quadIB, err = dev.CreateBuffer(baseScope, gpu.BufferDesc{
			Label:    label + ".quad.indices",
			Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
			Data:     iBytes,
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.quadIBTrack = trackGPUResource(baseScope, GPUResource{
			Label: label + ".quad.indices",
			Kind:  GPUResourceBuffer,
			Bytes: p.quadIB.Size(),
			Owner: lineResourceOwner,
		})
	})
	if err != nil {
		return fail(err)
	}

	if err := p.allocRing(lineDefaultRingCap, false); err != nil {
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

func (p *FatLinePipeline) allocRing(capSlots int, deferRetire bool) error {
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
				{Binding: 0, Buffer: nextBuf, Size: fatLineUniformSize},
			},
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(nextScope, GPUResource{
			Label: p.label + ".uniforms",
			Kind:  GPUResourceBuffer,
			Bytes: nextBuf.Size(),
			Owner: lineResourceOwner,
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
		old := lineRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			bg:      p.ringBG,
			trackID: p.ringTrackID,
		}
		if deferRetire {
			p.retired = append(p.retired, old)
		} else {
			_ = closeLineRetiredRing(&old)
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

func (p *FatLinePipeline) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeLineRetiredRing(&p.retired[i]))
	}
	p.retired = p.retired[:0]
	return err
}

func (p *FatLinePipeline) allocSlot() (*gpu.BindGroup, uint32, error) {
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= lineMaxUnframedRingCap {
			p.ringCursor = 0
		} else {
			nextCap := p.ringCap * 2
			if nextCap < lineDefaultRingCap {
				nextCap = lineDefaultRingCap
			}
			if err := p.allocRing(nextCap, true); err != nil {
				return nil, 0, err
			}
		}
	}
	off := uint32(uint64(p.ringCursor) * p.ringAlign)
	p.ringCursor++
	return p.ringBG, off, nil
}

// BeginFrame resets the dynamic uniform ring cursor and releases any ring
// buffers retired during earlier mid-encoder growth. Call once per frame after
// submitting the previous frame's commands.
func (p *FatLinePipeline) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// SetDevice updates the active GPU device reference after a device-loss
// restoration (in OnReady) when p was created with Retained: true.
func (p *FatLinePipeline) SetDevice(dev *gpu.Device) {
	if p == nil || p.closed || dev == nil {
		return
	}
	p.dev = dev
}

// Valid reports whether p's pipeline, quad buffers, and uniform ring are live.
func (p *FatLinePipeline) Valid() bool {
	if p == nil || p.closed {
		return false
	}
	return p.pipe.Valid() && p.quadVB.Valid() && p.quadIB.Valid() && p.ringBuf.Valid() && p.ringBG.Valid()
}

// Draw records an instanced screen-space fat-line draw for mesh into pass using
// cameraGroup at [CameraGroup]. Draw never calls dev.Submit.
func (p *FatLinePipeline) Draw(pass *gpu.RenderPass, cameraGroup *gpu.BindGroup, mesh *GPULineMesh, opts FatLineDrawOptions) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: FatLinePipeline is not valid"}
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
	if mesh == nil || !mesh.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPULineMesh"}
	}
	if mesh.segCount == 0 || mesh.segments == nil {
		return nil
	}

	res := opts.Resolution
	if !finite(res.X) || res.X <= 0 || !finite(res.Y) || res.Y <= 0 {
		w, h := p.dev.SurfaceSize()
		if w <= 0 || h <= 0 {
			w, h = 1280, 720
		}
		if !finite(res.X) || res.X <= 0 {
			res.X = float32(w)
		}
		if !finite(res.Y) || res.Y <= 0 {
			res.Y = float32(h)
		}
	}

	ringBG, off, err := p.allocSlot()
	if err != nil {
		return err
	}
	encodeFatLineUniform(p.scratch[:], opts, res, p.alphaBlend, p.reversedZ)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), p.scratch[:])

	p.dynOff[0] = off
	pass.SetPipeline(p.pipe)
	pass.SetBindGroup(CameraGroup, cameraGroup)
	pass.SetBindGroup(1, ringBG, p.dynOff[:]...)
	pass.SetVertexBuffer(0, p.quadVB, 0)
	pass.SetVertexBuffer(1, mesh.segments, 0)
	pass.SetIndexBuffer(p.quadIB, gpu.IndexUint16, 0)
	pass.DrawIndexedInstanced(6, mesh.segCount, 0, 0, 0)
	return nil
}

// Close releases all GPU resources owned by p and untracks them from
// [Resources]. Safe to call multiple times.
func (p *FatLinePipeline) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	if p.ringBuf != nil || p.ringBG != nil || p.ringTrackID != 0 {
		cur := lineRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			bg:      p.ringBG,
			trackID: p.ringTrackID,
		}
		err = errors.Join(err, closeLineRetiredRing(&cur))
		p.ringScope, p.ringBuf, p.ringBG, p.ringTrackID = nil, nil, nil, 0
	}
	untrackGPUResource(p.pipeTrackID)
	untrackGPUResource(p.quadVBTrack)
	untrackGPUResource(p.quadIBTrack)
	p.pipeTrackID, p.quadVBTrack, p.quadIBTrack = 0, 0, 0
	if p.quadIB != nil {
		err = errors.Join(err, p.quadIB.Close())
		p.quadIB = nil
	}
	if p.quadVB != nil {
		err = errors.Join(err, p.quadVB.Close())
		p.quadVB = nil
	}
	if p.pipe != nil {
		err = errors.Join(err, p.pipe.Close())
		p.pipe = nil
	}
	if p.drawLayout != nil {
		err = errors.Join(err, p.drawLayout.Close())
		p.drawLayout = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

func encodeFatLineUniform(dst []byte, opts FatLineDrawOptions, res math3d.Vec2, alphaBlend, reversedZ bool) {
	model := normalizeLineModel(opts.Model)
	emissive := normalizeLineEmissive(opts.Emissive)
	tint := normalizeLineTint(opts.Color, emissive, opts.Opacity)
	dash := normalizeDashParams(opts.DashSize, opts.GapSize, opts.DashOffset, opts.DashScale)
	width := sanitizeFloat32(opts.Width, 1)
	if width <= 0 {
		width = 1
	}
	var worldFlag float32
	if opts.WorldUnits {
		worldFlag = 1
	}
	capVal := float32(LineCapRound)
	if opts.Cap <= LineCapSquare {
		capVal = float32(opts.Cap)
	}
	aaEnabled := alphaBlend
	if opts.Antialias != nil {
		aaEnabled = *opts.Antialias
	}
	var aaFlag, opaqueFlag, revZFlag float32
	if aaEnabled {
		aaFlag = 1
	}
	if !alphaBlend {
		opaqueFlag = 1
	}
	if reversedZ {
		revZFlag = 1
	}
	cutoff := clamp01(sanitizeNonNeg32(opts.AlphaCutoff))

	off := 0
	put := func(v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
		off += 4
	}
	for _, f := range model {
		put(f)
	}
	put(tint.X)
	put(tint.Y)
	put(tint.Z)
	put(tint.W)
	put(dash[0])
	put(dash[1])
	put(dash[2])
	put(dash[3])
	put(res.X)
	put(res.Y)
	put(width)
	put(worldFlag)
	put(capVal)
	put(aaFlag)
	put(opaqueFlag)
	put(revZFlag)
	put(cutoff)
	put(0)
	put(0)
	put(0)
	put(emissive.X)
	put(emissive.Y)
	put(emissive.Z)
	put(0)
}
