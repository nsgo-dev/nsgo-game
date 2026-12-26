package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidWorldUIPanel is wrapped by errors returned when configuring, resizing, or operating on a [WorldUIPanel].
var ErrInvalidWorldUIPanel = errors.New("render3d: invalid world ui panel")

// WorldUIPanelGroup is the bind group slot reserved for [WorldUIPanel] uniforms, texture, and sampler alongside [CameraGroup] (group 0).
const WorldUIPanelGroup = MaterialGroup

// WorldUIPanelUniformSize is the byte size of the 16-byte-aligned uniform block declared by [WorldUIPanelWGSL] at @group(1) @binding(0).
const WorldUIPanelUniformSize = 192

const (
	// worldUIPanelOffscreenPrefix allocates a disjoint top-4-bit prefix (0xE) for
	// core.OffscreenCanvas IDs produced by WorldUIPanel so they never collide with
	// core.OffscreenImage (0x0) or other subsystems (0x1..0xD).
	worldUIPanelOffscreenPrefix uint64 = uint64(0xE) << 60

	defaultCurvedPanelSegments        = 24
	maxWorldUIPanelSegments           = 256
	worldUIPanelOffBoundsCoord        = -1e6
	defaultWorldUIPanelUniformSlots   = 16
	worldUIPanelUnframedMaxSlots      = 64
	maxWorldUIPanelCachedPipelines    = 8
	worldUIPanelFlatCurvatureArcLimit = 1e-6
)

var nextWorldUIPanelOffscreenID atomic.Uint64

// WorldUIPanelLighting selects how a [WorldUIPanel] surface is shaded in 3D space.
type WorldUIPanelLighting uint8

const (
	// WorldUIPanelUnlit renders the UI texture with exact sRGB UI colors unaffected by scene lighting.
	WorldUIPanelUnlit WorldUIPanelLighting = iota
	// WorldUIPanelPBR shades the UI surface with metallic-roughness PBR lighting (and optional self-emission via EmissiveStrength).
	WorldUIPanelPBR
	// WorldUIPanelEmissive renders a self-illuminated emissive UI screen scaled by EmissiveStrength (default 1 in [WorldUIPanelOptions]).
	WorldUIPanelEmissive
)

// String returns the canonical lowercase name of m ("unlit", "pbr", or "emissive").
func (m WorldUIPanelLighting) String() string {
	switch m {
	case WorldUIPanelPBR:
		return "pbr"
	case WorldUIPanelEmissive:
		return "emissive"
	default:
		return "unlit"
	}
}

func validWorldUIPanelLighting(m WorldUIPanelLighting) bool {
	return m == WorldUIPanelUnlit || m == WorldUIPanelPBR || m == WorldUIPanelEmissive
}

// WorldUIPanelOptions configures [NewWorldUIPanel] (and its alias [NewUIQuad3D]).
type WorldUIPanelOptions struct {
	// Label names GPU resources owned by the panel in capture tools and [Resources].
	Label string

	// Root is a live game UI widget tree (*gamewidget.Root, type-identical to *gameui.Root).
	// At least one of Root or Draw must be non-nil.
	Root *gamewidget.Root
	// Draw optionally records custom 2D drawing operations into the panel surface after Root (or alone when Root is nil).
	Draw func(d *core.Drawing, bounds core.Bounds)
	// Background optionally fills the offscreen UI texture before drawing; zero leaves the surface transparent.
	Background color.RGBA
	// Images optionally resolves core.ImageSource.URI values referenced by DrawImage operations during software rasterization.
	Images map[string]image.Image
	// Rasterizer optionally replaces the default software rasterizer for converting recorded core.Drawing ops into pixels.
	Rasterizer func(d *core.Drawing, width, height int, bg color.RGBA) (image.Image, error)

	// PixelWidth and PixelHeight set the logical 2D UI size in points (both must be > 0).
	PixelWidth  int
	PixelHeight int
	// Scale sets the backing texture pixel scale (pixels per logical point); 0 defaults to 1.
	Scale float32

	// WorldWidth and WorldHeight set the physical 3D panel dimensions in world units (both must be > 0).
	WorldWidth  float32
	WorldHeight float32

	// CylinderRadius, when > 0, bends the panel into a concave cylindrical arc facing local +Z with radius CylinderRadius.
	// Mutually exclusive with a non-zero Curvature.
	CylinderRadius float32
	// Curvature sets signed horizontal curvature (1 / radius in inverse world units): positive curves concavely toward local +Z (cockpit/VR HUD), negative curves convexly away from +Z, and 0 builds a flat quad.
	// Mutually exclusive with a non-zero CylinderRadius.
	Curvature float32
	// Segments sets the horizontal tessellation segment count for curved panels (0 defaults to 24 when curved, 1 when flat; max 256).
	Segments int

	// Pos, Rot, and Scale3D position the panel in world space when Transform and Node are unset.
	// A zero Rot defaults to identity; a zero Scale3D defaults to (1, 1, 1). Negative-determinant (mirrored) scales are rejected.
	Pos     math3d.Vec3
	Rot     math3d.Quat
	Scale3D math3d.Vec3
	// Transform, when non-zero, sets the panel's world transform matrix directly instead of Pos/Rot/Scale3D. Must be finite with positive determinant.
	Transform math3d.Mat4
	// Node, when non-nil, attaches the panel to a scene3d hierarchy so WorldMatrix tracks Node.WorldMatrix().
	Node *scene3d.Node

	// Lighting selects unlit, PBR, or emissive shading (default [WorldUIPanelUnlit]).
	Lighting WorldUIPanelLighting
	// EmissiveStrength scales self-emission (>= 0). Defaults to 1 when Lighting is [WorldUIPanelEmissive] and EmissiveStrength is 0.
	// Call [WorldUIPanel.SetLighting] to fade an emissive panel down to 0 at runtime.
	EmissiveStrength float32
	// Roughness sets the PBR roughness factor in [0, 1] (0 defaults to 0.5 when Lighting is [WorldUIPanelPBR]).
	Roughness float32
	// Metallic sets the PBR metallic factor in [0, 1].
	Metallic float32
	// Tint multiplies the sampled UI color in linear space; zero defaults to opaque white [1, 1, 1, 1].
	Tint [4]float32
	// AlphaMode selects opaque, alpha-masked, or alpha-blended compositing (default [AlphaOpaque]).
	AlphaMode AlphaMode
	// AlphaCutoff sets the discard threshold in [0, 1] for [AlphaMask] (0 defaults to 0.5).
	AlphaCutoff float32
	// DoubleSided disables back-face culling and allows back-face ray hits when true.
	DoubleSided bool
	// DepthLayer biases clip-space depth in [-MaxDepthLayer, MaxDepthLayer] to prevent Z-fighting on walls.
	DepthLayer float32

	// ColorFormat sets the render pass color attachment format for the built-in pipeline (FormatUndefined defaults to dev.SurfaceFormat()).
	ColorFormat gpu.TextureFormat
	// DepthFormat sets the render pass depth attachment format for the built-in pipeline (FormatUndefined disables depth attachment state).
	DepthFormat gpu.TextureFormat
	// DisableDepthTest keeps depth attachment compatibility when DepthFormat is set while disabling depth testing and writes (CompareAlways).
	DisableDepthTest bool
	// ReversedZ selects [gpu.CompareGreater] depth comparison for [1, 0] reversed-Z depth buffers.
	ReversedZ bool
	// LinearOutput outputs unclamped linear radiance without tone mapping or sRGB encoding (for HDR targets).
	LinearOutput bool
	// SampleCount sets the MSAA sample count (0 or 1 = single-sampled).
	SampleCount int
	// Mipmaps generates CPU mipmaps on texture upload and updates (safe inside both Sync and SyncPass).
	Mipmaps bool
	// GPUMipmaps allocates a TextureRenderAttachment mip chain for GPU mipmap regeneration on updates.
	GPUMipmaps bool
	// MaxMipLevels caps mip levels when Mipmaps or GPUMipmaps is enabled (0 = full chain).
	MaxMipLevels uint32
	// Retained keeps CPU copies of GPU resources so NSGo restores them across device loss.
	Retained bool
	// CameraLayout optionally pre-compiles the panel's built-in pipeline during [NewWorldUIPanel].
	CameraLayout *gpu.BindGroupLayout
}

// WorldUIPanelPipelineOptions configures [NewWorldUIPanelPipeline] for sharing one pipeline across multiple panels.
type WorldUIPanelPipelineOptions struct {
	Label            string
	ColorFormat      gpu.TextureFormat
	DepthFormat      gpu.TextureFormat
	DisableDepthTest bool
	ReversedZ        bool
	AlphaMode        AlphaMode
	DoubleSided      bool
	LinearOutput     bool
	SampleCount      int
	Retained         bool
}

// PanelHit describes a 3D ray intersection with a [WorldUIPanel].
type PanelHit struct {
	// T is the ray distance parameter (WorldPoint = ray.Origin + ray.Dir * T).
	T float32
	// WorldPoint is the intersection point in world space.
	WorldPoint math3d.Vec3
	// WorldNormal is the outward front-face unit normal at WorldPoint.
	WorldNormal math3d.Vec3
	// UV holds normalized surface coordinates in [0, 1]^2 with (0, 0) at top-left and (1, 1) at bottom-right.
	UV math3d.Vec2
	// LocalPoint holds the corresponding 2D logical UI point in [0..PixelWidth, 0..PixelHeight].
	LocalPoint core.Point
	// FrontFace is true when the ray struck the front (+Z) face of the panel.
	FrontFace bool
	// Panel is the intersected [WorldUIPanel].
	Panel *WorldUIPanel
}

// WorldUIPanelWGSL is the portable WGSL shader for [WorldUIPanel] supporting unlit, PBR, and emissive modes with dynamic-offset model-matrix uniforms, alpha masking/blending, double-sided normal flipping, depth-layer biasing, and distinct SDR non-sRGB (`fs_main`), SDR sRGB-target (`fs_srgb_target`), and HDR linear (`fs_linear`) fragment entry points.
const WorldUIPanelWGSL = CameraWGSL + `
struct WorldUIPanelUniforms {
	model: mat4x4<f32>,
	normal_mat: mat4x4<f32>,
	tint: vec4<f32>,
	params: vec4<f32>,
	flags: vec4<f32>,
	extra: vec4<f32>,
}

@group(1) @binding(0) var<uniform> panel_u: WorldUIPanelUniforms;
@group(1) @binding(1) var panel_tex: texture_2d<f32>;
@group(1) @binding(2) var panel_samp: sampler;

struct WorldUIPanelVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct WorldUIPanelVertexOut {
	@builtin(position) clip_pos: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

fn wui_apply_depth_layer(clip: vec4<f32>, proj: mat4x4<f32>, layer: f32) -> vec4<f32> {
	if (layer == 0.0 || clip.w <= 0.0 || clip.z < 0.0 || clip.z > clip.w) {
		return clip;
	}
	let clamped = clamp(layer, -16.0, 16.0);
	var dir = -1.0;
	var dz_dd = abs(proj[2][2]);
	if (abs(proj[2][3]) > 0.5) {
		dz_dd = abs(proj[3][2]) / max(clip.w * clip.w, 1e-6);
		if (proj[3][2] > 0.0) {
			dir = 1.0;
		}
	} else if (proj[2][2] > 0.0) {
		dir = 1.0;
	}
	let min_step = select(5.0e-7, max(2.0e-6 * (clip.z / clip.w), 1.0e-9), dir > 0.0);
	let step = min(4.0e-6, max(0.01 * dz_dd, min_step));
	var out = clip;
	out.z = clamp(clip.z + dir * clamped * step * clip.w, 0.0, clip.w);
	return out;
}

@vertex
fn vs_main(in: WorldUIPanelVertexIn) -> WorldUIPanelVertexOut {
	var out: WorldUIPanelVertexOut;
	let wp = panel_u.model * vec4<f32>(in.pos, 1.0);
	out.clip_pos = wui_apply_depth_layer(camera.view_proj * wp, camera.proj, panel_u.extra.x);
	out.world_pos = wp.xyz;
	let wn = (panel_u.normal_mat * vec4<f32>(in.normal, 0.0)).xyz;
	let nlen2 = dot(wn, wn);
	if (nlen2 > 1e-12) {
		out.world_normal = normalize(wn);
	} else {
		out.world_normal = vec3<f32>(0.0, 0.0, 1.0);
	}
	out.uv = in.uv;
	return out;
}

fn wui_linear_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(v, 1.0 / 2.4) - 0.055;
}

fn wui_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		wui_linear_to_srgb_ch(rgb.x),
		wui_linear_to_srgb_ch(rgb.y),
		wui_linear_to_srgb_ch(rgb.z),
	);
}

fn wui_tonemap_reinhard(rgb: vec3<f32>) -> vec3<f32> {
	let c = max(rgb, vec3<f32>(0.0, 0.0, 0.0));
	return c / (c + vec3<f32>(1.0, 1.0, 1.0));
}

// wui_tonemap_emissive_sdr preserves exact linear colors in [0, 1] and monotonically
// compresses HDR excess (> 1) toward white without any brightness cliff at 1.0.
fn wui_tonemap_emissive_sdr(rgb: vec3<f32>) -> vec3<f32> {
	let c = max(rgb, vec3<f32>(0.0, 0.0, 0.0));
	let m = max(c.x, max(c.y, c.z));
	if (m <= 1.0) {
		return c;
	}
	let clamped = min(c, vec3<f32>(1.0, 1.0, 1.0));
	let desat = 1.0 - (1.0 / m);
	return mix(clamped, vec3<f32>(1.0, 1.0, 1.0), desat);
}

fn wui_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn wui_shade_pbr(n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	let l = normalize(vec3<f32>(0.45, 0.80, 0.40));
	let light_col = vec3<f32>(2.4, 2.35, 2.25);
	let ndl = max(dot(n, l), 0.0);
	let ndv = max(dot(n, v), 1e-4);
	let r = max(roughness, 0.045);
	let alpha = r * r;
	let alpha2 = alpha * alpha;
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);

	var direct = vec3<f32>(0.0, 0.0, 0.0);
	if (ndl > 0.0) {
		let h_raw = v + l;
		var h = n;
		if (dot(h_raw, h_raw) > 1e-12) {
			h = normalize(h_raw);
		}
		let ndh = max(dot(n, h), 0.0);
		let vdh = max(dot(v, h), 0.0);
		let pi = 3.14159265359;
		let denom = ndh * ndh * (alpha2 - 1.0) + 1.0;
		let d_term = alpha2 / max(pi * denom * denom, 1e-7);
		let ggx_v = ndl * sqrt(ndv * ndv * (1.0 - alpha2) + alpha2);
		let ggx_l = ndv * sqrt(ndl * ndl * (1.0 - alpha2) + alpha2);
		let vis = 0.5 / max(ggx_v + ggx_l, 1e-5);
		let f_term = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * wui_pow5(1.0 - vdh);
		let spec = f_term * (d_term * vis);
		let diff = (vec3<f32>(1.0, 1.0, 1.0) - f_term) * (1.0 - metallic) * base_color * (1.0 / pi);
		direct = (diff + spec) * light_col * ndl;
	}

	let f_max = max(vec3<f32>(1.0 - r, 1.0 - r, 1.0 - r), f0);
	let f_amb = f0 + (f_max - f0) * wui_pow5(1.0 - ndv);
	let sky_t = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
	let sky_col = vec3<f32>(0.36, 0.42, 0.50);
	let gnd_col = vec3<f32>(0.16, 0.15, 0.14);
	let amb_env = mix(gnd_col, sky_col, sky_t);
	let amb_diff = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic) * base_color * amb_env;
	let refl = reflect(-v, n);
	let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
	let refl_env = mix(gnd_col, sky_col, mix(refl_t, 0.5, alpha));
	let amb_spec = refl_env * f_amb * (1.0 - 0.5 * r);
	return direct + amb_diff + amb_spec;
}

fn wui_eval_frag(in: WorldUIPanelVertexOut, front_facing: bool, tonemap: bool, encode_srgb: bool) -> vec4<f32> {
	let texel = textureSample(panel_tex, panel_samp, in.uv);
	let base = texel * panel_u.tint;

	var out_alpha = 1.0;
	if (panel_u.flags.x > 0.5 && panel_u.flags.x < 1.5) {
		if (base.a < panel_u.flags.y) {
			discard;
		}
		out_alpha = 1.0;
	} else if (panel_u.flags.x >= 1.5) {
		out_alpha = clamp(base.a, 0.0, 1.0);
	}

	let mode = panel_u.params.x;
	let emissive_strength = panel_u.params.y;
	var rgb = base.rgb;
	if (mode > 1.5) {
		// Emissive mode: self-illuminated radiance scaled by emissive_strength.
		rgb = base.rgb * emissive_strength;
		if (tonemap) {
			rgb = wui_tonemap_emissive_sdr(rgb);
		}
	} else if (mode > 0.5) {
		// PBR mode with optional emissive boost.
		var n = vec3<f32>(0.0, 0.0, 1.0);
		if (dot(in.world_normal, in.world_normal) > 1e-12) {
			n = normalize(in.world_normal);
		}
		if (panel_u.flags.z > 0.5 && !front_facing) {
			n = -n;
		}
		let v_raw = camera.eye.xyz - in.world_pos * camera.eye.w;
		var v = vec3<f32>(0.0, 0.0, 1.0);
		if (dot(v_raw, v_raw) > 1e-10) {
			v = normalize(v_raw);
		}
		var lit = wui_shade_pbr(n, v, base.rgb, panel_u.params.w, panel_u.params.z);
		if (emissive_strength > 0.0) {
			lit = lit + base.rgb * emissive_strength;
		}
		if (tonemap) {
			rgb = wui_tonemap_reinhard(lit);
		} else {
			rgb = lit;
		}
	}
	if (encode_srgb) {
		rgb = wui_linear_to_srgb(rgb);
	}
	return vec4<f32>(rgb, out_alpha);
}

@fragment
fn fs_main(in: WorldUIPanelVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let linear_out = panel_u.flags.w > 0.5;
	return wui_eval_frag(in, front_facing, !linear_out, !linear_out);
}

@fragment
fn fs_srgb_target(in: WorldUIPanelVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let linear_out = panel_u.flags.w > 0.5;
	return wui_eval_frag(in, front_facing, !linear_out, false);
}

@fragment
fn fs_linear(in: WorldUIPanelVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	return wui_eval_frag(in, front_facing, false, false);
}
`

func runChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

// WorldUIPanelBindGroupLayout creates the @group(1) bind group layout for [WorldUIPanelWGSL]:
//   - binding 0: dynamic-offset uniform buffer ([WorldUIPanelUniformSize] bytes per slot, vertex & fragment visible)
//   - binding 1: sampled 2D UI texture (fragment visible)
//   - binding 2: linear clamp sampler (fragment visible)
func WorldUIPanelBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidWorldUIPanel)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	runInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.world_ui_panel.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	return layout, err
}

// NewWorldUIPanelPipeline compiles [WorldUIPanelWGSL] and builds a reusable render pipeline for [WorldUIPanel] draws using [MeshVertexLayout] at slot 0, camLayout at [CameraGroup], and panelLayout at [WorldUIPanelGroup].
func NewWorldUIPanelPipeline(cx *core.Scope, dev *gpu.Device, camLayout, panelLayout *gpu.BindGroupLayout, opts WorldUIPanelPipelineOptions) (*gpu.Pipeline, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidWorldUIPanel)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if panelLayout == nil || !panelLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid world ui panel bind group layout"}
	}
	if !validAlphaMode(opts.AlphaMode) {
		return nil, fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidWorldUIPanel, opts.AlphaMode)
	}
	mod, err := compileCachedWGSL(WorldUIPanelWGSL)
	if err != nil {
		return nil, err
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	fragEntry := "fs_main"
	switch {
	case opts.LinearOutput:
		fragEntry = "fs_linear"
	case colorFmt.IsSRGB():
		fragEntry = "fs_srgb_target"
	}
	target := gpu.ColorTargetState{Format: colorFmt}
	if opts.AlphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	label := opts.Label
	if label == "" {
		label = "render3d.world_ui_panel.pipeline"
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{CameraGroup: camLayout, WorldUIPanelGroup: panelLayout},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   ClampSampleCount(dev, opts.SampleCount),
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		if opts.DisableDepthTest {
			desc.DepthStencil = &gpu.DepthStencilState{
				Format:       opts.DepthFormat,
				DepthWrite:   false,
				DepthCompare: gpu.CompareAlways,
			}
		} else {
			desc.DepthStencil = DepthStencilState(opts.DepthFormat, opts.AlphaMode != AlphaBlend, opts.ReversedZ)
		}
	}
	var pipe *gpu.Pipeline
	runInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, desc)
	})
	return pipe, err
}

type worldUIPanelPipelineEntry struct {
	camLayout *gpu.BindGroupLayout
	pipe      *gpu.Pipeline
	scope     *core.Scope
}

type worldUIPanelRetired struct {
	tex       *GPUTexture
	bindGroup *gpu.BindGroup
	mesh      *GPUMesh
	buf       *gpu.Buffer
	trackID   uint64
	pipe      *gpu.Pipeline
	scope     *core.Scope
}

// WorldUIPanel renders an interactive 2D UI tree ([gamewidget.Root], type-identical to *gameui.Root, or a custom [core.Drawing] callback) onto an offscreen [GPUTexture] mapped onto a 3D flat quad or curved cylindrical panel with depth testing, dirty-flag redraw, and 3D ray-to-2D pointer/keyboard interaction.
//
// Create with [NewWorldUIPanel], call [WorldUIPanel.Sync] (outside a pass) or [WorldUIPanel.SyncPass] (inside an active [*gpu.Frame] or [*gpu.Encoder]) once per frame to rasterize and upload only when dirty (0 redraws and 0 GPU uploads on idle frames), and draw with [WorldUIPanel.Draw] or [WorldUIPanel.DrawWithPipeline].
// Call [WorldUIPanel.BeginFrame] once per frame before recording draws to reset the dynamic uniform ring cursor and reclaim resources retired by mid-frame resizes, geometry changes, or ring growth.
// Software clip-batching honors [core.CompositeSourceOver], [core.CompositeLighter], and [core.DrawClear] across [core.DrawClip] boundaries.
type WorldUIPanel struct {
	cx           *core.Scope
	baseScope    *core.Scope
	texScope     *core.Scope
	bgScope      *core.Scope
	uniformScope *core.Scope
	meshScope    *core.Scope
	dev          *gpu.Device
	label        string

	// UI source & rasterization config.
	root       *gamewidget.Root
	drawFn     func(*core.Drawing, core.Bounds)
	background color.RGBA
	images     map[string]image.Image
	rasterizer func(*core.Drawing, int, int, color.RGBA) (image.Image, error)

	// Pixel and physical dimensions.
	pixelW    int
	pixelH    int
	scale     float32
	texW      uint32
	texH      uint32
	worldW    float32
	worldH    float32
	curvature float32 // signed 1/R; >0 concave toward +Z, <0 convex away from +Z, 0 flat
	segments  int

	// Transform state.
	pos        math3d.Vec3
	rot        math3d.Quat
	scale3D    math3d.Vec3
	customXfm  math3d.Mat4
	useCustom  bool
	node       *scene3d.Node
	worldMat   math3d.Mat4
	invWorld   math3d.Mat4
	hasInv     bool
	uniformMod math3d.Mat4

	// Material / pipeline settings.
	lighting         WorldUIPanelLighting
	emissiveStrength float32
	roughness        float32
	metallic         float32
	tint             [4]float32
	alphaMode        AlphaMode
	alphaCutoff      float32
	doubleSided      bool
	depthLayer       float32
	colorFormat      gpu.TextureFormat
	depthFormat      gpu.TextureFormat
	disableDepthTest bool
	reversedZ        bool
	linearOutput     bool
	sampleCount      int
	mipmaps          bool
	gpuMipmaps       bool
	maxMipLevels     uint32
	retained         bool

	// GPU resources.
	layout         *gpu.BindGroupLayout
	sampler        *GPUSampler
	uniformBuf     *gpu.Buffer
	uniformTrackID uint64
	uniformStride  uint32
	uniformCap     uint32
	uniformSlot    uint32
	slotWritten    bool
	frameStarted   bool
	frameResetNext bool
	tex            *GPUTexture
	bindGroup      *gpu.BindGroup
	localMesh      Mesh
	gpuMesh        *GPUMesh
	pipelines      []worldUIPanelPipelineEntry

	// Offscreen drawing snapshot & scratch buffers.
	offscreenID      uint64
	offscreenVersion uint64
	lastOffscreen    *core.OffscreenCanvas
	rgbaScratch      []byte
	uniformScratch   [WorldUIPanelUniformSize]byte

	// Dirty state & counters.
	dirty           bool
	uniformDirty    bool
	laidOut         bool
	generation      uint64
	redrawCount     uint64
	uploadCount     uint64
	pointerInside   bool
	pointerCaptured bool
	touchCaptured   bool
	activeTouchID   int
	lastLocal       core.Point
	focused         bool

	retired []worldUIPanelRetired
	closed  bool
}

// UIQuad3D is an alias for [WorldUIPanel].
type UIQuad3D = WorldUIPanel

// NewUIQuad3D creates a [UIQuad3D] ([WorldUIPanel]).
func NewUIQuad3D(cx *core.Scope, dev *gpu.Device, opts WorldUIPanelOptions) (*UIQuad3D, error) {
	return NewWorldUIPanel(cx, dev, opts)
}

// NewWorldUIPanel validates opts and creates a 3D interactive [WorldUIPanel] on dev, scoped to cx.
//
// Pass a live [*core.Scope] (or nil for standalone/headless usage released via [WorldUIPanel.Close]).
// Invalid dimensions, transforms, or material parameters return an error wrapping [ErrInvalidWorldUIPanel];
// a disposed cx also returns an error wrapping [ErrInvalidWorldUIPanel]; a nil or lost device returns [gpu.ErrDeviceLost].
func NewWorldUIPanel(cx *core.Scope, dev *gpu.Device, opts WorldUIPanelOptions) (*WorldUIPanel, error) {
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidWorldUIPanel)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if opts.Root == nil && opts.Draw == nil {
		return nil, fmt.Errorf("%w: at least one of Root or Draw must be set", ErrInvalidWorldUIPanel)
	}
	scale, texW, texH, err := validatePanelPixelSize(dev, opts.PixelWidth, opts.PixelHeight, opts.Scale)
	if err != nil {
		return nil, err
	}
	if !finite(opts.WorldWidth) || opts.WorldWidth <= 0 || !finite(opts.WorldHeight) || opts.WorldHeight <= 0 {
		return nil, fmt.Errorf("%w: WorldWidth (%v) and WorldHeight (%v) must be finite and positive", ErrInvalidWorldUIPanel, opts.WorldWidth, opts.WorldHeight)
	}
	curvature, segments, err := resolvePanelCurvature(opts.WorldWidth, opts.CylinderRadius, opts.Curvature, opts.Segments)
	if err != nil {
		return nil, err
	}
	if !validWorldUIPanelLighting(opts.Lighting) {
		return nil, fmt.Errorf("%w: invalid Lighting mode %d", ErrInvalidWorldUIPanel, opts.Lighting)
	}
	if !validAlphaMode(opts.AlphaMode) {
		return nil, fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidWorldUIPanel, opts.AlphaMode)
	}
	emissive := opts.EmissiveStrength
	if !finite(emissive) || emissive < 0 {
		return nil, fmt.Errorf("%w: EmissiveStrength (%v) must be finite and >= 0", ErrInvalidWorldUIPanel, emissive)
	}
	if opts.Lighting == WorldUIPanelEmissive && emissive == 0 {
		emissive = 1
	}
	roughness := opts.Roughness
	if !finite(roughness) || roughness < 0 || roughness > 1 {
		return nil, fmt.Errorf("%w: Roughness (%v) must be finite in [0, 1]", ErrInvalidWorldUIPanel, roughness)
	}
	if opts.Lighting == WorldUIPanelPBR && roughness == 0 {
		roughness = 0.5
	}
	metallic := opts.Metallic
	if !finite(metallic) || metallic < 0 || metallic > 1 {
		return nil, fmt.Errorf("%w: Metallic (%v) must be finite in [0, 1]", ErrInvalidWorldUIPanel, metallic)
	}
	alphaCutoff := opts.AlphaCutoff
	if !finite(alphaCutoff) || alphaCutoff < 0 || alphaCutoff > 1 {
		return nil, fmt.Errorf("%w: AlphaCutoff (%v) must be finite in [0, 1]", ErrInvalidWorldUIPanel, alphaCutoff)
	}
	if opts.AlphaMode == AlphaMask && alphaCutoff == 0 {
		alphaCutoff = 0.5
	}
	tint := opts.Tint
	if tint == ([4]float32{}) {
		tint = [4]float32{1, 1, 1, 1}
	}
	for i, c := range tint {
		if !finite(c) || c < 0 {
			return nil, fmt.Errorf("%w: Tint[%d] (%v) must be finite and >= 0", ErrInvalidWorldUIPanel, i, c)
		}
	}
	if !finite(opts.DepthLayer) || opts.DepthLayer < -MaxDepthLayer || opts.DepthLayer > MaxDepthLayer {
		return nil, fmt.Errorf("%w: DepthLayer (%v) must be finite in [%v, %v]", ErrInvalidWorldUIPanel, opts.DepthLayer, -MaxDepthLayer, MaxDepthLayer)
	}
	pos, rot, scale3D, customXfm, useCustom, err := validatePanelTransformOptions(opts.Pos, opts.Rot, opts.Scale3D, opts.Transform)
	if err != nil {
		return nil, err
	}
	if opts.CameraLayout != nil && !opts.CameraLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.world_ui_panel"
	}

	align := uint32(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	uniformStride := ((WorldUIPanelUniformSize + align - 1) / align) * align

	baseScope := runChildScope(cx)
	p := &WorldUIPanel{
		cx:               cx,
		baseScope:        baseScope,
		dev:              dev,
		label:            label,
		root:             opts.Root,
		drawFn:           opts.Draw,
		background:       opts.Background,
		images:           opts.Images,
		rasterizer:       opts.Rasterizer,
		pixelW:           opts.PixelWidth,
		pixelH:           opts.PixelHeight,
		scale:            scale,
		texW:             texW,
		texH:             texH,
		worldW:           opts.WorldWidth,
		worldH:           opts.WorldHeight,
		curvature:        curvature,
		segments:         segments,
		pos:              pos,
		rot:              rot,
		scale3D:          scale3D,
		customXfm:        customXfm,
		useCustom:        useCustom,
		node:             opts.Node,
		lighting:         opts.Lighting,
		emissiveStrength: emissive,
		roughness:        roughness,
		metallic:         metallic,
		tint:             tint,
		alphaMode:        opts.AlphaMode,
		alphaCutoff:      alphaCutoff,
		doubleSided:      opts.DoubleSided,
		depthLayer:       opts.DepthLayer,
		colorFormat:      opts.ColorFormat,
		depthFormat:      opts.DepthFormat,
		disableDepthTest: opts.DisableDepthTest,
		reversedZ:        opts.ReversedZ,
		linearOutput:     opts.LinearOutput,
		sampleCount:      opts.SampleCount,
		mipmaps:          opts.Mipmaps,
		gpuMipmaps:       opts.GPUMipmaps,
		maxMipLevels:     opts.MaxMipLevels,
		retained:         opts.Retained,
		uniformStride:    uniformStride,
		uniformCap:       defaultWorldUIPanelUniformSlots,
		offscreenID:      worldUIPanelOffscreenPrefix | nextWorldUIPanelOffscreenID.Add(1),
		dirty:            true,
		uniformDirty:     true,
		generation:       1,
	}
	p.recomputeWorldMatrix()

	cleanup := func(err error) (*WorldUIPanel, error) {
		_ = p.Close()
		return nil, err
	}

	if p.layout, err = WorldUIPanelBindGroupLayout(baseScope, dev); err != nil {
		return cleanup(err)
	}
	sampOpts := SamplerLinearClamp()
	sampOpts.Label = label + ".sampler"
	sampOpts.Retained = opts.Retained
	runInScope(baseScope, func() {
		p.sampler, err = NewGPUSampler(baseScope, dev, sampOpts)
	})
	if err != nil {
		return cleanup(err)
	}

	p.encodeUniforms(p.worldMat)
	if err := p.allocUniformRing(p.uniformCap, p.uniformScratch[:], false); err != nil {
		return cleanup(err)
	}
	p.uniformMod = p.worldMat
	p.uniformDirty = false
	p.slotWritten = true

	if err := p.allocateTexture(texW, texH, false); err != nil {
		return cleanup(err)
	}
	if err := p.rebuildMesh(false); err != nil {
		return cleanup(err)
	}
	if opts.CameraLayout != nil {
		if _, err := p.EnsurePipeline(opts.CameraLayout); err != nil {
			return cleanup(err)
		}
	}
	if baseScope != nil {
		baseScope.Run(func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func validatePanelPixelSize(dev *gpu.Device, pixelW, pixelH int, scale float32) (effScale float32, texW, texH uint32, err error) {
	if pixelW <= 0 || pixelH <= 0 {
		return 0, 0, 0, fmt.Errorf("%w: PixelWidth (%d) and PixelHeight (%d) must be positive", ErrInvalidWorldUIPanel, pixelW, pixelH)
	}
	if !finite(scale) || scale < 0 {
		return 0, 0, 0, fmt.Errorf("%w: Scale (%v) must be finite and >= 0", ErrInvalidWorldUIPanel, scale)
	}
	if scale == 0 {
		scale = 1
	}
	tw := int64(math.Round(float64(pixelW) * float64(scale)))
	th := int64(math.Round(float64(pixelH) * float64(scale)))
	if tw <= 0 || th <= 0 {
		return 0, 0, 0, fmt.Errorf("%w: scaled texture size %dx%d must be positive", ErrInvalidWorldUIPanel, tw, th)
	}
	maxDim := int64(softraster.MaxSide)
	if dev != nil {
		if lim := int64(dev.Limits().MaxTextureDimension2D); lim > 0 && lim < maxDim {
			maxDim = lim
		}
	}
	if tw > maxDim || th > maxDim || tw*th > int64(softraster.MaxPixels) {
		return 0, 0, 0, fmt.Errorf("%w: backing texture size %dx%d exceeds limit (%d per side, %d pixels)", ErrInvalidWorldUIPanel, tw, th, maxDim, softraster.MaxPixels)
	}
	return scale, uint32(tw), uint32(th), nil
}

func resolvePanelCurvature(worldW, radius, curvature float32, segments int) (float32, int, error) {
	if !finite(radius) || !finite(curvature) {
		return 0, 0, fmt.Errorf("%w: CylinderRadius (%v) and Curvature (%v) must be finite", ErrInvalidWorldUIPanel, radius, curvature)
	}
	if radius < 0 {
		return 0, 0, fmt.Errorf("%w: CylinderRadius (%v) must be >= 0", ErrInvalidWorldUIPanel, radius)
	}
	if radius > 0 && curvature != 0 {
		return 0, 0, fmt.Errorf("%w: set either CylinderRadius or Curvature, not both", ErrInvalidWorldUIPanel)
	}
	if segments < 0 || segments > maxWorldUIPanelSegments {
		return 0, 0, fmt.Errorf("%w: Segments (%d) must be in [0, %d]", ErrInvalidWorldUIPanel, segments, maxWorldUIPanelSegments)
	}
	k := curvature
	if radius > 0 {
		k = 1 / radius
	}
	if k != 0 {
		arc := math.Abs(float64(worldW) * float64(k))
		if arc > 2*math.Pi+1e-4 {
			return 0, 0, fmt.Errorf("%w: cylindrical arc angle %.4f rad exceeds 2*pi (WorldWidth=%g, curvature=%g)", ErrInvalidWorldUIPanel, arc, worldW, k)
		}
		if segments == 0 {
			segments = defaultCurvedPanelSegments
		}
		return k, segments, nil
	}
	if segments == 0 {
		segments = 1
	}
	return 0, segments, nil
}

func validatePanelTransformOptions(pos math3d.Vec3, rot math3d.Quat, scale3D math3d.Vec3, custom math3d.Mat4) (math3d.Vec3, math3d.Quat, math3d.Vec3, math3d.Mat4, bool, error) {
	if custom != (math3d.Mat4{}) {
		if !mat4Finite(custom) {
			return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Transform matrix contains non-finite values", ErrInvalidWorldUIPanel)
		}
		if _, ok := custom.Inverse(); !ok {
			return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Transform matrix is singular", ErrInvalidWorldUIPanel)
		}
		if custom.Det() < 0 {
			return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Transform matrix has negative determinant (mirrored transforms are not supported)", ErrInvalidWorldUIPanel)
		}
		return math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3One(), custom, true, nil
	}
	if !vec3Finite(pos) {
		return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Pos contains non-finite values", ErrInvalidWorldUIPanel)
	}
	if rot == (math3d.Quat{}) {
		rot = math3d.QuatIdentity()
	} else {
		if !finite(rot.X) || !finite(rot.Y) || !finite(rot.Z) || !finite(rot.W) {
			return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Rot contains non-finite values", ErrInvalidWorldUIPanel)
		}
		lenSq := rot.X*rot.X + rot.Y*rot.Y + rot.Z*rot.Z + rot.W*rot.W
		if lenSq <= 1e-12 {
			return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Rot quaternion is degenerate", ErrInvalidWorldUIPanel)
		}
		rot = rot.Norm()
	}
	if scale3D == (math3d.Vec3{}) {
		scale3D = math3d.Vec3One()
	} else if !vec3Finite(scale3D) || scale3D.X == 0 || scale3D.Y == 0 || scale3D.Z == 0 {
		return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Scale3D (%v) must be finite and non-zero on every axis", ErrInvalidWorldUIPanel, scale3D)
	} else if scale3D.X*scale3D.Y*scale3D.Z < 0 {
		return math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{}, math3d.Mat4{}, false, fmt.Errorf("%w: Scale3D (%v) has negative determinant (mirrored transforms are not supported)", ErrInvalidWorldUIPanel, scale3D)
	}
	return pos, rot, scale3D, math3d.Mat4{}, false, nil
}

func vec3Finite(v math3d.Vec3) bool {
	return finite(v.X) && finite(v.Y) && finite(v.Z)
}

func mat4Finite(m math3d.Mat4) bool {
	for _, v := range m {
		if !finite(v) {
			return false
		}
	}
	return true
}

func (p *WorldUIPanel) allocUniformRing(slots uint32, initial []byte, retireOld bool) error {
	ringScope := runChildScope(p.baseScope)
	bufSize := uint64(p.uniformStride) * uint64(slots)
	data := make([]byte, bufSize)
	copy(data, initial)

	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(ringScope, func() {
		buf, err = p.dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    p.label + ".uniforms",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     data,
			Retained: p.retained,
		})
		if err == nil {
			trackID = trackGPUResource(ringScope, GPUResource{
				Label: p.label + ".uniforms",
				Kind:  GPUResourceBuffer,
				Bytes: buf.Size(),
				Owner: "world_ui_panel",
			})
		}
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}

	// Rebuild bind group when a texture is already allocated (e.g. mid-frame ring growth).
	var (
		nextBGScope *core.Scope
		nextBG      *gpu.BindGroup
	)
	if p.tex != nil {
		nextBGScope = runChildScope(p.baseScope)
		runInScope(nextBGScope, func() {
			nextBG, err = p.dev.CreateBindGroupDesc(nextBGScope, gpu.BindGroupDesc{
				Label:  p.label + ".bindgroup",
				Layout: p.layout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: buf, Size: WorldUIPanelUniformSize},
					{Binding: 1, Texture: p.tex.Texture()},
					{Binding: 2, Sampler: p.sampler.Sampler()},
				},
			})
		})
		if err != nil {
			untrackGPUResource(trackID)
			_ = buf.Close()
			disposeScope(nextBGScope)
			disposeScope(ringScope)
			return err
		}
	}

	if retireOld && (p.uniformBuf != nil || p.uniformScope != nil) {
		p.retired = append(p.retired, worldUIPanelRetired{
			buf:     p.uniformBuf,
			trackID: p.uniformTrackID,
			scope:   p.uniformScope,
		})
	}
	p.uniformScope = ringScope
	p.uniformBuf = buf
	p.uniformTrackID = trackID
	p.uniformCap = slots
	p.uniformSlot = 0

	if nextBG != nil {
		if retireOld && (p.bindGroup != nil || p.bgScope != nil) {
			p.retired = append(p.retired, worldUIPanelRetired{
				bindGroup: p.bindGroup,
				scope:     p.bgScope,
			})
		}
		p.bgScope = nextBGScope
		p.bindGroup = nextBG
	}
	return nil
}

func (p *WorldUIPanel) allocateTexture(texW, texH uint32, retireOld bool) error {
	nextTexScope := runChildScope(p.baseScope)
	initPixels := make([]byte, int(texW)*int(texH)*4)
	var (
		tex *GPUTexture
		err error
	)
	runInScope(nextTexScope, func() {
		tex, err = UploadTexturePixels(nextTexScope, p.dev, PixelBuffer{
			Width:  int(texW),
			Height: int(texH),
			Stride: int(texW) * 4,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: initPixels,
		}, TextureUpload{
			Label:        p.label + ".texture",
			SRGB:         true,
			Mipmaps:      p.mipmaps,
			GPUMipmaps:   p.gpuMipmaps,
			MaxMipLevels: p.maxMipLevels,
			Retained:     p.retained,
		})
	})
	if err != nil {
		disposeScope(nextTexScope)
		return err
	}
	setGPUResourceOwner(tex.trackID, "world_ui_panel")

	nextBGScope := runChildScope(p.baseScope)
	var bg *gpu.BindGroup
	runInScope(nextBGScope, func() {
		bg, err = p.dev.CreateBindGroupDesc(nextBGScope, gpu.BindGroupDesc{
			Label:  p.label + ".bindgroup",
			Layout: p.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.uniformBuf, Size: WorldUIPanelUniformSize},
				{Binding: 1, Texture: tex.Texture()},
				{Binding: 2, Sampler: p.sampler.Sampler()},
			},
		})
	})
	if err != nil {
		_ = tex.Close()
		disposeScope(nextBGScope)
		disposeScope(nextTexScope)
		return err
	}
	if retireOld {
		if p.tex != nil || p.texScope != nil {
			p.retired = append(p.retired, worldUIPanelRetired{
				tex:   p.tex,
				scope: p.texScope,
			})
		}
		if p.bindGroup != nil || p.bgScope != nil {
			p.retired = append(p.retired, worldUIPanelRetired{
				bindGroup: p.bindGroup,
				scope:     p.bgScope,
			})
		}
	}
	p.texScope = nextTexScope
	p.tex = tex
	p.bgScope = nextBGScope
	p.bindGroup = bg
	return nil
}

func buildWorldUIPanelMesh(worldW, worldH, curvature float32, segments int) Mesh {
	if segments < 1 {
		segments = 1
	}
	cols := segments + 1
	positions := make([]math3d.Vec3, 0, cols*2)
	normals := make([]math3d.Vec3, 0, cols*2)
	uvs := make([]math3d.Vec2, 0, cols*2)
	indices := make([]uint32, 0, segments*6)

	halfH := worldH * 0.5
	w64 := float64(worldW)
	k64 := float64(curvature)
	flat := math.Abs(k64)*w64 < worldUIPanelFlatCurvatureArcLimit

	for i := 0; i <= segments; i++ {
		u := float64(i) / float64(segments)
		var x, z, nx, nz float64
		if flat {
			x = (u - 0.5) * w64
			z = 0
			nx = 0
			nz = 1
		} else {
			theta := (u - 0.5) * w64 * k64
			sn, cs := math.Sincos(theta)
			sh := math.Sin(0.5 * theta)
			x = sn / k64
			// 1 - cos(theta) == 2*sin^2(theta/2) avoids cancellation for small angles.
			z = (2 * sh * sh) / k64
			nx = -sn
			nz = cs
		}
		n := math3d.Vec3{X: float32(nx), Y: 0, Z: float32(nz)}
		// Top vertex (v = 0 -> y = +H/2)
		positions = append(positions, math3d.Vec3{X: float32(x), Y: halfH, Z: float32(z)})
		normals = append(normals, n)
		uvs = append(uvs, math3d.Vec2{X: float32(u), Y: 0})
		// Bottom vertex (v = 1 -> y = -H/2)
		positions = append(positions, math3d.Vec3{X: float32(x), Y: -halfH, Z: float32(z)})
		normals = append(normals, n)
		uvs = append(uvs, math3d.Vec2{X: float32(u), Y: 1})
	}
	for i := 0; i < segments; i++ {
		tl := uint32(i * 2)
		bl := tl + 1
		tr := tl + 2
		br := tl + 3
		// FrontCCW winding facing local +Z (or inward along n(u)).
		indices = append(indices, tl, bl, br, tl, br, tr)
	}
	return Mesh{
		Positions: positions,
		Normals:   normals,
		UVs:       uvs,
		Indices:   indices,
	}
}

func (p *WorldUIPanel) rebuildMesh(retireOld bool) error {
	mesh := buildWorldUIPanelMesh(p.worldW, p.worldH, p.curvature, p.segments)
	nextScope := runChildScope(p.baseScope)
	var (
		gm  *GPUMesh
		err error
	)
	runInScope(nextScope, func() {
		gm, err = UploadMesh(nextScope, p.dev, mesh, MeshUpload{
			Label:    p.label + ".mesh",
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	setGPUResourceOwner(gm.vbTrackID, "world_ui_panel")
	setGPUResourceOwner(gm.ibTrackID, "world_ui_panel")
	if retireOld && (p.gpuMesh != nil || p.meshScope != nil) {
		p.retired = append(p.retired, worldUIPanelRetired{
			mesh:  p.gpuMesh,
			scope: p.meshScope,
		})
	}
	p.meshScope = nextScope
	p.localMesh = mesh
	p.gpuMesh = gm
	return nil
}

func (p *WorldUIPanel) recomputeWorldMatrix() {
	var m math3d.Mat4
	switch {
	case p.node != nil:
		m = p.node.WorldMatrix()
	case p.useCustom:
		m = p.customXfm
	default:
		m = math3d.TRS(p.pos, p.rot, p.scale3D)
	}
	if !mat4Finite(m) {
		// Collapse a non-finite transform to a zero-scale matrix so the GPU stops drawing the panel instead of keeping its last pose; hit tests stay disabled through hasInv.
		p.worldMat = math3d.Mat4{15: 1}
		p.invWorld = math3d.Mat4{}
		p.hasInv = false
		return
	}
	inv, ok := m.Inverse()
	p.worldMat = m
	p.invWorld = inv
	p.hasInv = ok
}

func (p *WorldUIPanel) currentWorldMatrix() (math3d.Mat4, math3d.Mat4, bool) {
	if p.node != nil {
		m := p.node.WorldMatrix()
		if m != p.worldMat {
			p.recomputeWorldMatrix()
		}
	}
	return p.worldMat, p.invWorld, p.hasInv
}

func (p *WorldUIPanel) encodeUniforms(model math3d.Mat4) {
	var normalMat math3d.Mat4
	if inv, ok := model.Inverse(); ok {
		normalMat = inv.Transpose()
	} else {
		normalMat = math3d.Mat4Identity()
	}
	dst := p.uniformScratch[:]
	off := 0
	put := func(v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
		off += 4
	}
	for _, f := range model {
		put(f)
	}
	for _, f := range normalMat {
		put(f)
	}
	put(p.tint[0])
	put(p.tint[1])
	put(p.tint[2])
	put(p.tint[3])

	put(float32(p.lighting))
	put(p.emissiveStrength)
	put(p.roughness)
	put(p.metallic)

	var ds, lin float32
	if p.doubleSided {
		ds = 1
	}
	if p.linearOutput {
		lin = 1
	}
	put(float32(p.alphaMode))
	put(p.alphaCutoff)
	put(ds)
	put(lin)

	put(ClampDepthLayer(p.depthLayer))
	put(0)
	put(0)
	put(0)
}

func (p *WorldUIPanel) syncUniforms() error {
	// A singular world matrix (for example a node scaled to 0) is still written so the GPU collapses the panel like the scene graph does; only hit tests require an inverse.
	m, _, _ := p.currentWorldMatrix()
	if p.frameResetNext && p.uniformSlot == 0 && !p.uniformDirty && m == p.uniformMod {
		p.frameResetNext = false
		return nil
	}
	if !p.frameResetNext && !p.uniformDirty && m == p.uniformMod {
		return nil
	}
	p.encodeUniforms(m)
	switch {
	case p.frameResetNext:
		p.uniformSlot = 0
		p.frameResetNext = false
	case p.slotWritten:
		nextSlot := p.uniformSlot + 1
		if nextSlot >= p.uniformCap {
			if !p.frameStarted && p.uniformCap >= worldUIPanelUnframedMaxSlots {
				p.uniformSlot = 0
			} else {
				newCap := p.uniformCap * 2
				if !p.frameStarted && newCap > worldUIPanelUnframedMaxSlots {
					newCap = worldUIPanelUnframedMaxSlots
				}
				if err := p.allocUniformRing(newCap, p.uniformScratch[:], true); err != nil {
					return err
				}
				p.uniformMod = m
				p.uniformDirty = false
				p.slotWritten = true
				return nil
			}
		} else {
			p.uniformSlot = nextSlot
		}
	}
	p.dev.WriteBuffer(p.uniformBuf, uint64(p.uniformSlot)*uint64(p.uniformStride), p.uniformScratch[:])
	p.uniformMod = m
	p.uniformDirty = false
	p.slotWritten = true
	return nil
}

// Valid reports whether p is open and backed by live GPU resources on a live device.
func (p *WorldUIPanel) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() {
		return false
	}
	if p.cx != nil && p.cx.Disposed() {
		return false
	}
	return p.tex.Valid() && p.gpuMesh.Valid() && p.uniformBuf.Valid() && p.bindGroup.Valid()
}

// BeginFrame resets the dynamic uniform ring cursor for a new frame and releases GPU resources retired by earlier [WorldUIPanel.Resize], [WorldUIPanel.SetWorldSize], [WorldUIPanel.SetCurvature], pipeline eviction, or uniform ring growth.
// Call once per frame before recording draws when mutating panel state across multiple draws or using [WorldUIPanel.SyncPass].
func (p *WorldUIPanel) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.flushRetired()
	p.frameStarted = true
	p.frameResetNext = true
}

func (p *WorldUIPanel) flushRetired() {
	for i := range p.retired {
		r := p.retired[i]
		if r.trackID != 0 {
			untrackGPUResource(r.trackID)
		}
		if r.pipe != nil {
			_ = r.pipe.Close()
		}
		if r.bindGroup != nil {
			_ = r.bindGroup.Close()
		}
		if r.tex != nil {
			_ = r.tex.Close()
		}
		if r.mesh != nil {
			_ = r.mesh.Close()
		}
		if r.buf != nil {
			_ = r.buf.Close()
		}
		disposeScope(r.scope)
	}
	p.retired = p.retired[:0]
}

// Close releases all GPU resources and retired allocations owned by p. It is safe to call on a nil receiver or more than once.
func (p *WorldUIPanel) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.flushRetired()
	untrackGPUResource(p.uniformTrackID)
	p.uniformTrackID = 0

	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for i := range p.pipelines {
		if p.pipelines[i].pipe != nil {
			record(p.pipelines[i].pipe.Close())
		}
		disposeScope(p.pipelines[i].scope)
	}
	p.pipelines = nil
	if p.bindGroup != nil {
		record(p.bindGroup.Close())
		p.bindGroup = nil
	}
	if p.tex != nil {
		record(p.tex.Close())
		p.tex = nil
	}
	if p.gpuMesh != nil {
		record(p.gpuMesh.Close())
		p.gpuMesh = nil
	}
	if p.uniformBuf != nil {
		record(p.uniformBuf.Close())
		p.uniformBuf = nil
	}
	if p.sampler != nil {
		record(p.sampler.Close())
		p.sampler = nil
	}
	if p.layout != nil {
		record(p.layout.Close())
		p.layout = nil
	}
	disposeScope(p.bgScope)
	p.bgScope = nil
	disposeScope(p.texScope)
	p.texScope = nil
	disposeScope(p.uniformScope)
	p.uniformScope = nil
	disposeScope(p.meshScope)
	p.meshScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return first
}

// MarkDirty marks the panel's offscreen UI texture for redraw and upload on the next [WorldUIPanel.Sync] or [WorldUIPanel.SyncPass].
func (p *WorldUIPanel) MarkDirty() {
	if p != nil {
		p.dirty = true
	}
}

// Dirty reports whether a UI redraw and texture upload is pending.
func (p *WorldUIPanel) Dirty() bool {
	return p != nil && p.dirty
}

// RedrawCount returns the total number of times the 2D UI has been rasterized since creation.
func (p *WorldUIPanel) RedrawCount() uint64 {
	if p == nil {
		return 0
	}
	return p.redrawCount
}

// UploadCount returns the total number of times UI pixels have been uploaded to the GPU texture since creation.
func (p *WorldUIPanel) UploadCount() uint64 {
	if p == nil {
		return 0
	}
	return p.uploadCount
}

// Generation returns a monotonically increasing counter that starts at 1 and increments whenever [WorldUIPanel.Texture] switches to a new handle (for example on [WorldUIPanel.Resize]).
func (p *WorldUIPanel) Generation() uint64 {
	if p == nil {
		return 0
	}
	return p.generation
}

// PixelSize returns the logical 2D UI size in points.
func (p *WorldUIPanel) PixelSize() (width, height int) {
	if p == nil {
		return 0, 0
	}
	return p.pixelW, p.pixelH
}

// TextureSize returns the backing GPU texture dimensions in pixels.
func (p *WorldUIPanel) TextureSize() (width, height uint32) {
	if p == nil {
		return 0, 0
	}
	return p.texW, p.texH
}

// Scale returns the backing pixel scale factor (pixels per logical point).
func (p *WorldUIPanel) Scale() float32 {
	if p == nil {
		return 0
	}
	return p.scale
}

// WorldSize returns the physical panel width and height in world units.
func (p *WorldUIPanel) WorldSize() (width, height float32) {
	if p == nil {
		return 0, 0
	}
	return p.worldW, p.worldH
}

// Curvature returns the signed horizontal curvature (1/radius, or 0 for a flat quad).
func (p *WorldUIPanel) Curvature() float32 {
	if p == nil {
		return 0
	}
	return p.curvature
}

// CylinderRadius returns the positive cylinder radius when curved (or 0 for a flat quad).
func (p *WorldUIPanel) CylinderRadius() float32 {
	if p == nil || p.curvature == 0 {
		return 0
	}
	return float32(1 / math.Abs(float64(p.curvature)))
}

// Root returns the attached [*gamewidget.Root] (type-identical to *gameui.Root), or nil.
func (p *WorldUIPanel) Root() *gamewidget.Root {
	if p == nil {
		return nil
	}
	return p.root
}

// Texture returns the panel's live 2D [*GPUTexture], or nil when closed.
func (p *WorldUIPanel) Texture() *GPUTexture {
	if p == nil {
		return nil
	}
	return p.tex
}

// Sampler returns the panel's linear clamp [*GPUSampler], or nil when closed.
func (p *WorldUIPanel) Sampler() *GPUSampler {
	if p == nil {
		return nil
	}
	return p.sampler
}

// GPUMesh returns the panel's local-space quad or curved cylinder [*GPUMesh].
func (p *WorldUIPanel) GPUMesh() *GPUMesh {
	if p == nil {
		return nil
	}
	return p.gpuMesh
}

// LocalMesh returns a defensive copy of the panel's CPU local-space [Mesh].
func (p *WorldUIPanel) LocalMesh() Mesh {
	if p == nil {
		return Mesh{}
	}
	return Mesh{
		Positions: slices.Clone(p.localMesh.Positions),
		Normals:   slices.Clone(p.localMesh.Normals),
		UVs:       slices.Clone(p.localMesh.UVs),
		Indices:   slices.Clone(p.localMesh.Indices),
	}
}

// Layout returns the panel's @group(1) [*gpu.BindGroupLayout].
func (p *WorldUIPanel) Layout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.layout
}

// BindGroup returns the panel's @group(1) [*gpu.BindGroup]. Pair with [WorldUIPanel.DynamicOffset] when binding manually.
func (p *WorldUIPanel) BindGroup() *gpu.BindGroup {
	if p == nil {
		return nil
	}
	return p.bindGroup
}

// DynamicOffset returns the current byte offset into the panel's dynamic uniform ring buffer for binding [WorldUIPanel.BindGroup].
func (p *WorldUIPanel) DynamicOffset() uint32 {
	if p == nil {
		return 0
	}
	return p.uniformSlot * p.uniformStride
}

// OffscreenCanvas returns the latest recorded [*core.OffscreenCanvas] snapshot (in unscaled logical coordinates with Scale set to p.Scale() and a disjoint 0xE-prefixed ID), or nil before the first sync.
func (p *WorldUIPanel) OffscreenCanvas() *core.OffscreenCanvas {
	if p == nil {
		return nil
	}
	return p.lastOffscreen
}

// WorldMatrix returns the panel's current world transform matrix.
func (p *WorldUIPanel) WorldMatrix() math3d.Mat4 {
	if p == nil {
		return math3d.Mat4Identity()
	}
	m, _, _ := p.currentWorldMatrix()
	return m
}

// WorldBounds returns the world-space axis-aligned bounding box around the panel geometry.
func (p *WorldUIPanel) WorldBounds() math3d.AABB {
	if p == nil || len(p.localMesh.Positions) == 0 {
		return math3d.AABBEmpty()
	}
	m, _, _ := p.currentWorldMatrix()
	bb := math3d.AABBEmpty()
	for _, v := range p.localMesh.Positions {
		bb = bb.ExpandPoint(m.TransformPoint(v))
	}
	return bb
}

// SetPose sets the panel's world position, orientation, and scale (detaching any Node or custom Transform).
// Updating the transform updates only the GPU uniform buffer and performs 0 UI redraws or texture uploads.
func (p *WorldUIPanel) SetPose(pos math3d.Vec3, rot math3d.Quat, scale3D math3d.Vec3) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: panel is closed", ErrInvalidWorldUIPanel)
	}
	np, nr, ns, _, _, err := validatePanelTransformOptions(pos, rot, scale3D, math3d.Mat4{})
	if err != nil {
		return err
	}
	p.node = nil
	p.useCustom = false
	p.pos = np
	p.rot = nr
	p.scale3D = ns
	p.recomputeWorldMatrix()
	p.uniformDirty = true
	return nil
}

// SetTransform sets the panel's world transform matrix directly (detaching any Node). Must be finite with positive determinant.
// Updating the transform performs 0 UI redraws or texture uploads.
func (p *WorldUIPanel) SetTransform(m math3d.Mat4) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: panel is closed", ErrInvalidWorldUIPanel)
	}
	if !mat4Finite(m) {
		return fmt.Errorf("%w: Transform matrix contains non-finite values", ErrInvalidWorldUIPanel)
	}
	if _, ok := m.Inverse(); !ok {
		return fmt.Errorf("%w: Transform matrix is singular", ErrInvalidWorldUIPanel)
	}
	if m.Det() < 0 {
		return fmt.Errorf("%w: Transform matrix has negative determinant (mirrored transforms are not supported)", ErrInvalidWorldUIPanel)
	}
	p.node = nil
	p.useCustom = true
	p.customXfm = m
	p.recomputeWorldMatrix()
	p.uniformDirty = true
	return nil
}

// SetNode attaches the panel to node so its world transform tracks node.WorldMatrix() (pass nil to detach and keep the last world matrix).
func (p *WorldUIPanel) SetNode(node *scene3d.Node) {
	if p == nil || p.closed {
		return
	}
	if node == nil && p.node != nil {
		m := p.node.WorldMatrix()
		if mat4Finite(m) && m.Det() >= 0 {
			if _, ok := m.Inverse(); ok {
				p.customXfm = m
				p.useCustom = true
			}
		}
	}
	p.node = node
	p.recomputeWorldMatrix()
	p.uniformDirty = true
}

// SetWorldSize updates the physical 3D width and height of the panel, rebuilding only the local mesh without redrawing the UI texture.
func (p *WorldUIPanel) SetWorldSize(width, height float32) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	if !finite(width) || width <= 0 || !finite(height) || height <= 0 {
		return fmt.Errorf("%w: WorldWidth (%v) and WorldHeight (%v) must be finite and positive", ErrInvalidWorldUIPanel, width, height)
	}
	if _, _, err := resolvePanelCurvature(width, 0, p.curvature, p.segments); err != nil {
		return err
	}
	if width == p.worldW && height == p.worldH {
		return nil
	}
	prevW, prevH := p.worldW, p.worldH
	p.worldW, p.worldH = width, height
	if err := p.rebuildMesh(true); err != nil {
		p.worldW, p.worldH = prevW, prevH
		return err
	}
	return nil
}

// SetCurvature updates the panel's signed horizontal curvature (0 = flat quad, >0 = concave toward +Z, <0 = convex away from +Z) and segment count.
func (p *WorldUIPanel) SetCurvature(curvature float32, segments int) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	k, segs, err := resolvePanelCurvature(p.worldW, 0, curvature, segments)
	if err != nil {
		return err
	}
	if k == p.curvature && segs == p.segments {
		return nil
	}
	prevK, prevS := p.curvature, p.segments
	p.curvature, p.segments = k, segs
	if err := p.rebuildMesh(true); err != nil {
		p.curvature, p.segments = prevK, prevS
		return err
	}
	return nil
}

// SetCylinderRadius bends the panel into a concave cylinder of radius (0 flattens back to a quad) with the given horizontal segments.
func (p *WorldUIPanel) SetCylinderRadius(radius float32, segments int) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	k, segs, err := resolvePanelCurvature(p.worldW, radius, 0, segments)
	if err != nil {
		return err
	}
	return p.SetCurvature(k, segs)
}

// Resize changes the logical UI resolution and backing pixel scale.
// When backing pixel dimensions change, a new texture and bind group are allocated in fresh child scopes, the previous ones are retired safely, [WorldUIPanel.Generation] increments, and the panel is marked dirty.
func (p *WorldUIPanel) Resize(pixelW, pixelH int, scale float32) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	effScale, texW, texH, err := validatePanelPixelSize(p.dev, pixelW, pixelH, scale)
	if err != nil {
		return err
	}
	if pixelW == p.pixelW && pixelH == p.pixelH && effScale == p.scale && texW == p.texW && texH == p.texH {
		return nil
	}
	if texW != p.texW || texH != p.texH {
		if err := p.allocateTexture(texW, texH, true); err != nil {
			return err
		}
		p.texW = texW
		p.texH = texH
		p.generation++
	}
	p.pixelW = pixelW
	p.pixelH = pixelH
	p.scale = effScale
	p.laidOut = false
	p.dirty = true
	return nil
}

// SetLighting updates the panel's shading mode and emissive strength without redrawing the UI texture.
// Passing emissiveStrength == 0 is preserved verbatim (allowing emissive panels to fade to black).
func (p *WorldUIPanel) SetLighting(mode WorldUIPanelLighting, emissiveStrength float32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: panel is closed", ErrInvalidWorldUIPanel)
	}
	if !validWorldUIPanelLighting(mode) {
		return fmt.Errorf("%w: invalid Lighting mode %d", ErrInvalidWorldUIPanel, mode)
	}
	if !finite(emissiveStrength) || emissiveStrength < 0 {
		return fmt.Errorf("%w: EmissiveStrength (%v) must be finite and >= 0", ErrInvalidWorldUIPanel, emissiveStrength)
	}
	p.lighting = mode
	p.emissiveStrength = emissiveStrength
	p.uniformDirty = true
	return nil
}

// SetTint updates the linear RGBA tint multiplier without redrawing the UI texture.
func (p *WorldUIPanel) SetTint(tint [4]float32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: panel is closed", ErrInvalidWorldUIPanel)
	}
	for i, c := range tint {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: Tint[%d] (%v) must be finite and >= 0", ErrInvalidWorldUIPanel, i, c)
		}
	}
	p.tint = tint
	p.uniformDirty = true
	return nil
}

// EnsurePipeline compiles and caches the panel's built-in [*gpu.Pipeline] per camLayout (supporting multi-camera / stereo / reflection draws in one encoder without destroying in-flight pipelines).
func (p *WorldUIPanel) EnsurePipeline(camLayout *gpu.BindGroupLayout) (*gpu.Pipeline, error) {
	if !p.Valid() {
		return nil, p.invalidStateErr()
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	// Prune invalid cached pipelines via deferred retirement and look for a cache hit.
	for i := 0; i < len(p.pipelines); i++ {
		e := p.pipelines[i]
		if !e.pipe.Valid() || !e.camLayout.Valid() {
			p.retired = append(p.retired, worldUIPanelRetired{pipe: e.pipe, scope: e.scope})
			p.pipelines = slices.Delete(p.pipelines, i, i+1)
			i--
			continue
		}
		if e.camLayout == camLayout {
			// Move hit to back (MRU).
			if i != len(p.pipelines)-1 {
				p.pipelines = append(slices.Delete(p.pipelines, i, i+1), e)
			}
			return e.pipe, nil
		}
	}
	pipeScope := runChildScope(p.baseScope)
	pipe, err := NewWorldUIPanelPipeline(pipeScope, p.dev, camLayout, p.layout, WorldUIPanelPipelineOptions{
		Label:            p.label + ".pipeline",
		ColorFormat:      p.colorFormat,
		DepthFormat:      p.depthFormat,
		DisableDepthTest: p.disableDepthTest,
		ReversedZ:        p.reversedZ,
		AlphaMode:        p.alphaMode,
		DoubleSided:      p.doubleSided,
		LinearOutput:     p.linearOutput,
		SampleCount:      p.sampleCount,
		Retained:         p.retained,
	})
	if err != nil {
		disposeScope(pipeScope)
		return nil, err
	}
	if len(p.pipelines) >= maxWorldUIPanelCachedPipelines {
		evicted := p.pipelines[0]
		p.pipelines = p.pipelines[1:]
		p.retired = append(p.retired, worldUIPanelRetired{pipe: evicted.pipe, scope: evicted.scope})
	}
	p.pipelines = append(p.pipelines, worldUIPanelPipelineEntry{
		camLayout: camLayout,
		pipe:      pipe,
		scope:     pipeScope,
	})
	return pipe, nil
}

func (p *WorldUIPanel) invalidStateErr() error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: panel is closed", ErrInvalidWorldUIPanel)
	}
	if p.cx != nil && p.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidWorldUIPanel)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	return fmt.Errorf("%w: panel GPU resources are invalid", ErrInvalidWorldUIPanel)
}

func (p *WorldUIPanel) logicalBounds() core.Bounds {
	return core.Bounds{
		Size: core.Size{
			Width:  core.Points(p.pixelW),
			Height: core.Points(p.pixelH),
		},
	}
}

func (p *WorldUIPanel) ensureLayout() {
	if p.root == nil || p.laidOut {
		return
	}
	p.root.Layout(p.logicalBounds())
	p.laidOut = true
}

func (p *WorldUIPanel) recordAndRasterize() (PixelBuffer, error) {
	var logicalDraw core.Drawing
	bounds := p.logicalBounds()
	if p.root != nil {
		p.root.Draw(&logicalDraw, bounds)
		p.laidOut = true
	}
	if p.drawFn != nil {
		p.drawFn(&logicalDraw, bounds)
	}

	// Store the unscaled logical Drawing in OffscreenCanvas (paired with Scale: p.scale)
	// so callers compositing OffscreenCanvas() do not double-scale.
	p.offscreenVersion++
	logicalSnap := logicalDraw
	p.lastOffscreen = &core.OffscreenCanvas{
		ID:      p.offscreenID,
		Version: p.offscreenVersion,
		Size:    bounds.Size,
		Scale:   p.scale,
		Drawing: &logicalSnap,
	}

	rasterDraw := &logicalDraw
	if p.scale != 1 {
		scaledOps := make([]core.DrawOp, 0, len(logicalDraw.Ops)+1)
		scaledOps = append(scaledOps, core.DrawOp{Kind: core.DrawScale, X: p.scale, Y: p.scale})
		scaledOps = append(scaledOps, logicalDraw.Ops...)
		scaled := logicalDraw
		scaled.Ops = scaledOps
		rasterDraw = &scaled
	}

	tw, th := int(p.texW), int(p.texH)
	var img image.Image
	if p.rasterizer != nil {
		var err error
		img, err = p.rasterizer(rasterDraw, tw, th, p.background)
		if err != nil {
			return PixelBuffer{}, err
		}
		if img == nil {
			return PixelBuffer{}, fmt.Errorf("%w: custom rasterizer returned nil image", ErrInvalidWorldUIPanel)
		}
	} else {
		img = rasterizeWorldUIDrawing(tw, th, rasterDraw, p.background, p.images)
	}

	need := tw * th * 4
	if cap(p.rgbaScratch) < need {
		p.rgbaScratch = make([]byte, need)
	} else {
		p.rgbaScratch = p.rgbaScratch[:need]
	}
	if err := convertImageToStraightRGBA8(p.rgbaScratch, img, tw, th); err != nil {
		return PixelBuffer{}, err
	}
	return PixelBuffer{
		Width:  tw,
		Height: th,
		Stride: tw * 4,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: p.rgbaScratch,
	}, nil
}

func convertImageToStraightRGBA8(dst []byte, img image.Image, wantW, wantH int) error {
	b := img.Bounds()
	if b.Dx() != wantW || b.Dy() != wantH {
		return fmt.Errorf("%w: rasterized image %dx%d does not match backing texture %dx%d", ErrInvalidWorldUIPanel, b.Dx(), b.Dy(), wantW, wantH)
	}
	rowBytes := wantW * 4
	switch src := img.(type) {
	case *image.NRGBA:
		for y := range wantH {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(dst[y*rowBytes:(y+1)*rowBytes], src.Pix[sOff:sOff+rowBytes])
		}
		return nil
	case *image.RGBA:
		for y := range wantH {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			dOff := y * rowBytes
			for range wantW {
				sr := src.Pix[sOff+0]
				sg := src.Pix[sOff+1]
				sb := src.Pix[sOff+2]
				sa := src.Pix[sOff+3]
				switch sa {
				case 0xff:
					dst[dOff+0] = sr
					dst[dOff+1] = sg
					dst[dOff+2] = sb
					dst[dOff+3] = 0xff
				case 0:
					dst[dOff+0] = 0
					dst[dOff+1] = 0
					dst[dOff+2] = 0
					dst[dOff+3] = 0
				default:
					a := uint32(sa)
					dst[dOff+0] = uint8(min(255, (uint32(sr)*0xffff/a)>>8))
					dst[dOff+1] = uint8(min(255, (uint32(sg)*0xffff/a)>>8))
					dst[dOff+2] = uint8(min(255, (uint32(sb)*0xffff/a)>>8))
					dst[dOff+3] = sa
				}
				sOff += 4
				dOff += 4
			}
		}
		return nil
	default:
		pb, err := PixelBufferFromImageRGBA8(img)
		if err != nil {
			return err
		}
		copy(dst, pb.Pixels)
		return nil
	}
}

// Sync updates uniforms and, when [WorldUIPanel.Dirty] is true, rasterizes the 2D UI and uploads it to the GPU texture outside an active render pass.
// On idle frames when Dirty is false, Sync performs 0 UI redraws and 0 GPU texture uploads.
func (p *WorldUIPanel) Sync() error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	p.flushRetired()
	if err := p.syncUniforms(); err != nil {
		return err
	}
	if !p.dirty {
		return nil
	}
	buf, err := p.recordAndRasterize()
	if err != nil {
		return err
	}
	if p.mipmaps && !p.gpuMipmaps && p.tex.MipLevels() > 1 {
		// Regenerate CPU mip chain levels 1..N without calling dev.Submit.
		if err := p.tex.UpdatePixels(p.dev, buf); err != nil {
			return err
		}
	} else {
		if err := p.tex.UpdateRegion(p.dev, 0, 0, buf); err != nil {
			return err
		}
	}
	p.redrawCount++
	p.uploadCount++
	p.dirty = false
	return nil
}

// SyncPass updates uniforms and, when [WorldUIPanel.Dirty] is true, rasterizes the 2D UI and uploads it onto target (a [*gpu.Frame] or [*gpu.Encoder]) without calling dev.Submit.
// Safe to call inside live gpu.View OnFrame callbacks. Performs 0 redraws and 0 uploads on idle frames.
func (p *WorldUIPanel) SyncPass(target RenderPassTarget) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if err := p.syncUniforms(); err != nil {
		return err
	}
	if !p.dirty {
		return nil
	}
	buf, err := p.recordAndRasterize()
	if err != nil {
		return err
	}
	if p.mipmaps && !p.gpuMipmaps && p.tex.MipLevels() > 1 {
		// UpdatePixels regenerates CPU mip levels and queues WriteTextureMip without calling dev.Submit.
		if err := p.tex.UpdatePixels(p.dev, buf); err != nil {
			return err
		}
	} else {
		if err := p.tex.UpdateRegionPass(p.dev, target, 0, 0, buf); err != nil {
			return err
		}
	}
	p.redrawCount++
	p.uploadCount++
	p.dirty = false
	return nil
}

// Bind syncs uniforms and binds p's @group(1) uniform/texture/sampler bind group (with its active dynamic uniform offset) on pass.
func (p *WorldUIPanel) Bind(pass *gpu.RenderPass) {
	if !p.Valid() || pass == nil {
		return
	}
	if err := p.syncUniforms(); err != nil {
		return
	}
	pass.SetBindGroup(WorldUIPanelGroup, p.bindGroup, p.uniformSlot*p.uniformStride)
}

// Draw records the panel draw into pass using cam and a per-camera-layout cached built-in pipeline (creating it lazily on the owning scope if needed).
// Draw never calls dev.Submit and never triggers a UI redraw; call [WorldUIPanel.Sync] or [WorldUIPanel.SyncPass] before beginning the render pass.
func (p *WorldUIPanel) Draw(pass *gpu.RenderPass, cam *CameraBuffer) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if cam == nil || cam.Layout() == nil || cam.BindGroup() == nil || !cam.Layout().Valid() || !cam.BindGroup().Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera buffer"}
	}
	pipe, err := p.EnsurePipeline(cam.Layout())
	if err != nil {
		return err
	}
	return p.DrawWithPipeline(pass, pipe, cam.BindGroup())
}

// DrawWithPipeline records the panel draw into pass using a caller-owned pipeline created by [NewWorldUIPanelPipeline] and a camera bind group at [CameraGroup].
// DrawWithPipeline never calls dev.Submit.
func (p *WorldUIPanel) DrawWithPipeline(pass *gpu.RenderPass, pipe *gpu.Pipeline, camBindGroup *gpu.BindGroup) error {
	if !p.Valid() {
		return p.invalidStateErr()
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if pipe == nil || !pipe.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid world ui panel pipeline"}
	}
	if camBindGroup == nil || !camBindGroup.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group"}
	}
	if err := p.syncUniforms(); err != nil {
		return err
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(CameraGroup, camBindGroup)
	pass.SetBindGroup(WorldUIPanelGroup, p.bindGroup, p.uniformSlot*p.uniformStride)
	p.gpuMesh.Draw(pass)
	return nil
}

// Material returns a [Material] descriptor referencing p's live UI texture and sampler for use with custom PBR material pipelines.
func (p *WorldUIPanel) Material() Material {
	m := DefaultMaterial()
	if p == nil {
		return m
	}
	m.BaseColorFactor = p.tint
	m.BaseColorTexture = p.tex
	m.BaseColorSampler = p.sampler
	m.MetallicFactor = p.metallic
	m.RoughnessFactor = p.roughness
	if p.emissiveStrength > 0 {
		m.EmissiveFactor = [3]float32{p.emissiveStrength, p.emissiveStrength, p.emissiveStrength}
		m.EmissiveTexture = p.tex
		m.EmissiveSampler = p.sampler
	}
	m.AlphaMode = p.alphaMode
	m.AlphaCutoff = p.alphaCutoff
	m.DoubleSided = p.doubleSided
	m.DepthLayer = p.depthLayer
	return m
}

// UnlitMaterial returns an [UnlitMaterial] descriptor referencing p's live UI texture and sampler for use with [NewUnlitPipeline].
func (p *WorldUIPanel) UnlitMaterial() UnlitMaterial {
	m := DefaultUnlitMaterial()
	if p == nil {
		return m
	}
	m.BaseColorFactor = p.tint
	m.BaseColorTexture = p.tex
	m.BaseColorSampler = p.sampler
	m.AlphaMode = p.alphaMode
	m.AlphaCutoff = p.alphaCutoff
	m.DoubleSided = p.doubleSided
	m.DepthLayer = p.depthLayer
	return m
}

// HitTest intersects ray with p (flat quad or curved cylinder) and returns the hit distance, world point, surface normal, UV, and logical 2D UI point.
// Back-face hits are rejected when DoubleSided is false; non-finite or zero-direction rays return false.
func (p *WorldUIPanel) HitTest(ray math3d.Ray) (PanelHit, bool) {
	return p.HitTestMax(ray, 0)
}

// HitTestMax intersects ray with p, rejecting hits farther than maxT when maxT > 0.
func (p *WorldUIPanel) HitTestMax(ray math3d.Ray, maxT float32) (PanelHit, bool) {
	if p == nil || p.closed {
		return PanelHit{}, false
	}
	if !validPanelRay(ray) || !finite(maxT) || maxT < 0 {
		return PanelHit{}, false
	}
	world, inv, ok := p.currentWorldMatrix()
	if !ok {
		return PanelHit{}, false
	}
	ro := inv.TransformPoint(ray.Origin)
	rd := inv.TransformDir(ray.Dir)
	if !vec3Finite(ro) || !vec3Finite(rd) {
		return PanelHit{}, false
	}
	if math.Abs(float64(p.curvature))*float64(p.worldW) < worldUIPanelFlatCurvatureArcLimit {
		return p.hitTestFlat(ray, world, ro, rd, maxT)
	}
	return p.hitTestCylinder(ray, world, ro, rd, maxT)
}

// ScreenRayHit casts a ray through (screenX, screenY) of a (viewW, viewH) viewport from cam and intersects it with p.
func (p *WorldUIPanel) ScreenRayHit(cam *scene3d.Camera, screenX, screenY, viewW, viewH, maxT float32) (PanelHit, bool) {
	if p == nil || cam == nil || !finite(screenX) || !finite(screenY) || !finite(viewW) || !finite(viewH) || viewW <= 0 || viewH <= 0 {
		return PanelHit{}, false
	}
	return p.HitTestMax(cam.ScreenRay(screenX, screenY, viewW, viewH), maxT)
}

// PickWorldUIPanel tests ray against all panels and returns the closest hit (smallest T <= maxT when maxT > 0).
func PickWorldUIPanel(ray math3d.Ray, maxT float32, panels ...*WorldUIPanel) (PanelHit, bool) {
	if !validPanelRay(ray) || !finite(maxT) || maxT < 0 {
		return PanelHit{}, false
	}
	best := PanelHit{}
	found := false
	limit := maxT
	for _, panel := range panels {
		if panel == nil {
			continue
		}
		hit, ok := panel.HitTestMax(ray, limit)
		if !ok {
			continue
		}
		if !found || hit.T < best.T {
			best = hit
			found = true
			if hit.T == 0 {
				return best, true
			}
			limit = hit.T
		}
	}
	return best, found
}

func validPanelRay(ray math3d.Ray) bool {
	if !vec3Finite(ray.Origin) || !vec3Finite(ray.Dir) {
		return false
	}
	return ray.Dir.LenSq() > 1e-12
}

func (p *WorldUIPanel) hitTestFlat(ray math3d.Ray, world math3d.Mat4, ro, rd math3d.Vec3, maxT float32) (PanelHit, bool) {
	rdz := float64(rd.Z)
	if math.Abs(rdz) < 1e-9 {
		return PanelHit{}, false
	}
	front := rdz < 0
	if world.Det() < 0 {
		front = !front
	}
	if !front && !p.doubleSided {
		return PanelHit{}, false
	}
	t := -float64(ro.Z) / rdz
	if t < 0 || (maxT > 0 && t > float64(maxT)) {
		return PanelHit{}, false
	}
	lx := float64(ro.X) + t*float64(rd.X)
	ly := float64(ro.Y) + t*float64(rd.Y)
	u := lx/float64(p.worldW) + 0.5
	v := 0.5 - ly/float64(p.worldH)
	const eps = 1e-6
	if u < -eps || u > 1+eps || v < -eps || v > 1+eps {
		return PanelHit{}, false
	}
	u = clampFloat64(u, 0, 1)
	v = clampFloat64(v, 0, 1)
	return p.buildHit(ray, world, t, u, v, math3d.Vec3{Z: 1}, front), true
}

func solveCylinderRoots(k, ox, oz, rx, rz float64) (roots [2]float64, count int) {
	// Curvature-factored cylinder equation (cancels 1/k^2 analytically):
	// k*(ox + t*rx)^2 + k*(oz + t*rz)^2 - 2*(oz + t*rz) = 0
	a := k * (rx*rx + rz*rz)
	b := 2 * (k*(ox*rx+oz*rz) - rz)
	c := k*(ox*ox+oz*oz) - 2*oz

	if math.Abs(a) < 1e-12 {
		if math.Abs(b) < 1e-12 {
			return roots, 0
		}
		roots[0] = -c / b
		return roots, 1
	}
	disc := b*b - 4*a*c
	if disc < 0 {
		return roots, 0
	}
	sqrtDisc := math.Sqrt(disc)
	t0 := (-b - sqrtDisc) / (2 * a)
	t1 := (-b + sqrtDisc) / (2 * a)
	if t0 > t1 {
		t0, t1 = t1, t0
	}
	roots[0], roots[1] = t0, t1
	return roots, 2
}

func (p *WorldUIPanel) hitTestCylinder(ray math3d.Ray, world math3d.Mat4, ro, rd math3d.Vec3, maxT float32) (PanelHit, bool) {
	k := float64(p.curvature)
	sign := 1.0
	if k < 0 {
		sign = -1.0
	}
	absK := math.Abs(k)
	w := float64(p.worldW)
	h := float64(p.worldH)

	ox, oz := float64(ro.X), float64(ro.Z)
	rx, rz := float64(rd.X), float64(rd.Z)
	roots, nRoots := solveCylinderRoots(k, ox, oz, rx, rz)
	if nRoots == 0 {
		return PanelHit{}, false
	}

	mirrored := world.Det() < 0
	const eps = 1e-6
	for i := range nRoots {
		t := roots[i]
		if t < 0 || (maxT > 0 && t > float64(maxT)) {
			continue
		}
		px := ox + t*rx
		py := float64(ro.Y) + t*float64(rd.Y)
		pz := oz + t*rz

		v := 0.5 - py/h
		if v < -eps || v > 1+eps {
			continue
		}
		theta := math.Atan2(absK*px, 1-k*pz)
		u := 0.5 + theta/(w*absK)
		if u < -eps || u > 1+eps {
			continue
		}
		sn, cs := math.Sincos(theta)
		nx := -sign * sn
		nz := cs
		front := rx*nx+rz*nz < 0
		if mirrored {
			front = !front
		}
		if !front && !p.doubleSided {
			continue
		}
		u = clampFloat64(u, 0, 1)
		v = clampFloat64(v, 0, 1)
		return p.buildHit(ray, world, t, u, v, math3d.Vec3{X: float32(nx), Y: 0, Z: float32(nz)}, front), true
	}
	return PanelHit{}, false
}

func (p *WorldUIPanel) buildHit(ray math3d.Ray, world math3d.Mat4, t, u, v float64, localNormal math3d.Vec3, front bool) PanelHit {
	tf := float32(t)
	wp := ray.Origin.Add(ray.Dir.Scale(tf))
	var wn math3d.Vec3
	if inv, ok := world.Inverse(); ok {
		wn = inv.Transpose().TransformDir(localNormal)
	} else {
		wn = world.TransformDir(localNormal)
	}
	if wn.LenSq() > 1e-12 {
		wn = wn.Norm()
	} else {
		wn = math3d.Vec3{Z: 1}
	}
	return PanelHit{
		T:           tf,
		WorldPoint:  wp,
		WorldNormal: wn,
		UV:          math3d.Vec2{X: float32(u), Y: float32(v)},
		LocalPoint: core.Point{
			X: core.Points(u * float64(p.pixelW)),
			Y: core.Points(v * float64(p.pixelH)),
		},
		FrontFace: front,
		Panel:     p,
	}
}

// projectRayUnbounded maps ray onto the panel's unbounded plane or cylinder for drag tracking
// when a captured pointer leaves the panel rectangle.
func (p *WorldUIPanel) projectRayUnbounded(ray math3d.Ray) (core.Point, bool) {
	if !validPanelRay(ray) {
		return core.Point{}, false
	}
	world, inv, ok := p.currentWorldMatrix()
	if !ok {
		return core.Point{}, false
	}
	ro := inv.TransformPoint(ray.Origin)
	rd := inv.TransformDir(ray.Dir)
	if !vec3Finite(ro) || !vec3Finite(rd) {
		return core.Point{}, false
	}
	w := float64(p.worldW)
	h := float64(p.worldH)
	if math.Abs(float64(p.curvature))*w >= worldUIPanelFlatCurvatureArcLimit {
		k := float64(p.curvature)
		absK := math.Abs(k)
		sign := 1.0
		if k < 0 {
			sign = -1.0
		}
		ox, oz := float64(ro.X), float64(ro.Z)
		rx, rz := float64(rd.X), float64(rd.Z)
		mirrored := world.Det() < 0
		roots, nRoots := solveCylinderRoots(k, ox, oz, rx, rz)
		bestT := -1.0
		for i := range nRoots {
			t := roots[i]
			if t < 0 {
				continue
			}
			px := ox + t*rx
			pz := oz + t*rz
			theta := math.Atan2(absK*px, 1-k*pz)
			sn, cs := math.Sincos(theta)
			nx := -sign * sn
			nz := cs
			front := rx*nx+rz*nz < 0
			if mirrored {
				front = !front
			}
			if front || p.doubleSided {
				bestT = t
				break
			}
			if bestT < 0 {
				bestT = t
			}
		}
		if bestT >= 0 {
			px := ox + bestT*rx
			py := float64(ro.Y) + bestT*float64(rd.Y)
			pz := oz + bestT*rz
			theta := math.Atan2(absK*px, 1-k*pz)
			u := 0.5 + theta/(w*absK)
			v := 0.5 - py/h
			return core.Point{
				X: core.Points(u * float64(p.pixelW)),
				Y: core.Points(v * float64(p.pixelH)),
			}, true
		}
		// Ray missed the cylinder silhouette: project onto closest point along ray to cylinder axis.
		denom := rx*rx + rz*rz
		if denom > 1e-12 {
			cz := 1 / k
			tClosest := -(ox*rx + (oz-cz)*rz) / denom
			if tClosest > 0 {
				px := ox + tClosest*rx
				py := float64(ro.Y) + tClosest*float64(rd.Y)
				pz := oz + tClosest*rz
				theta := math.Atan2(absK*px, 1-k*pz)
				u := 0.5 + theta/(w*absK)
				v := 0.5 - py/h
				return core.Point{
					X: core.Points(u * float64(p.pixelW)),
					Y: core.Points(v * float64(p.pixelH)),
				}, true
			}
		}
		return core.Point{}, false
	}

	if math.Abs(float64(rd.Z)) < 1e-9 {
		return core.Point{}, false
	}
	t := -float64(ro.Z) / float64(rd.Z)
	if t < 0 {
		return core.Point{}, false
	}
	lx := float64(ro.X) + t*float64(rd.X)
	ly := float64(ro.Y) + t*float64(rd.Y)
	u := lx/w + 0.5
	v := 0.5 - ly/h
	return core.Point{
		X: core.Points(u * float64(p.pixelW)),
		Y: core.Points(v * float64(p.pixelH)),
	}, true
}

// OnRayMove forwards a 3D pointer ray move into the panel's UI tree, updating hover state and continuing any active pointer drag (even while the ray leaves the panel bounds).
// Returns the panel hit (when inside bounds) and whether the UI consumed or tracked the pointer move.
func (p *WorldUIPanel) OnRayMove(ray math3d.Ray, maxT float32) (PanelHit, bool) {
	if p == nil || p.closed || p.root == nil {
		return PanelHit{}, false
	}
	p.ensureLayout()
	hit, ok := p.HitTestMax(ray, maxT)
	if p.pointerCaptured {
		pt := p.lastLocal
		if ok {
			pt = hit.LocalPoint
			p.pointerInside = true
		} else {
			p.pointerInside = false
			if proj, projOK := p.projectRayUnbounded(ray); projOK {
				pt = proj
			}
		}
		p.lastLocal = pt
		_ = p.root.OnPointerMove(pt)
		p.dirty = true
		return hit, true
	}
	if !ok {
		p.OnPointerLeave()
		return PanelHit{}, false
	}
	p.pointerInside = true
	p.lastLocal = hit.LocalPoint
	prevHovered := p.root.Hovered()
	prevPressed := p.root.Pressed()
	prevFocused := p.root.Focused()
	prevTip := p.root.TooltipWidget()
	handled := p.root.OnPointerMove(hit.LocalPoint)
	if handled || p.root.Hovered() != prevHovered || p.root.Pressed() != prevPressed || p.root.Focused() != prevFocused || p.root.TooltipWidget() != prevTip {
		p.dirty = true
	}
	return hit, handled
}

// OnRayDown forwards a 3D pointer button press into the panel's UI tree, capturing the pointer on handled primary button presses so drags continue even if the ray leaves panel bounds.
func (p *WorldUIPanel) OnRayDown(ray math3d.Ray, button core.MouseButton, maxT float32) (PanelHit, bool) {
	if p == nil || p.closed || p.root == nil {
		return PanelHit{}, false
	}
	p.ensureLayout()
	hit, ok := p.HitTestMax(ray, maxT)
	if !ok {
		p.OnPointerLeave()
		return PanelHit{}, false
	}
	p.pointerInside = true
	p.lastLocal = hit.LocalPoint
	prevHovered := p.root.Hovered()
	prevFocused := p.root.Focused()
	handled := p.root.OnMouseDown(core.MouseButtonEvent{
		Button:   button,
		Position: hit.LocalPoint,
	})
	if handled && (button == core.MouseButtonLeft || button == core.MouseButtonNone) {
		p.pointerCaptured = true
	}
	if handled {
		p.focused = true
		p.dirty = true
	} else if p.root.Hovered() != prevHovered || p.root.Focused() != prevFocused {
		p.dirty = true
	}
	return hit, handled
}

// OnRayUp forwards a 3D pointer button release into the panel's UI tree and cleanly releases any active pointer capture.
func (p *WorldUIPanel) OnRayUp(ray math3d.Ray, button core.MouseButton, maxT float32) (PanelHit, bool) {
	if p == nil || p.closed || p.root == nil {
		return PanelHit{}, false
	}
	p.ensureLayout()
	isPrimary := button == core.MouseButtonLeft || button == core.MouseButtonNone
	wasCaptured := p.pointerCaptured
	hit, ok := p.HitTestMax(ray, maxT)
	if !ok && !(wasCaptured && isPrimary) {
		return PanelHit{}, false
	}
	pt := p.lastLocal
	if ok {
		pt = hit.LocalPoint
		p.lastLocal = pt
		p.pointerInside = true
	} else {
		p.pointerInside = false
		if proj, projOK := p.projectRayUnbounded(ray); projOK {
			pt = proj
			p.lastLocal = pt
		}
	}
	if isPrimary {
		p.pointerCaptured = false
	}
	handled := p.root.OnMouseUp(core.MouseButtonEvent{
		Button:   button,
		Position: pt,
	})
	if !p.pointerCaptured && !ok {
		p.root.OnPointerMove(core.Point{X: worldUIPanelOffBoundsCoord, Y: worldUIPanelOffBoundsCoord})
	}
	if handled || (wasCaptured && isPrimary) {
		p.dirty = true
	}
	return hit, handled
}

// OnRayCancel cancels any active pointer press, slider/scroll drag, or touch capture on the panel.
func (p *WorldUIPanel) OnRayCancel() bool {
	if p == nil || p.closed || p.root == nil {
		return false
	}
	wasCaptured := p.pointerCaptured || p.touchCaptured || p.pointerInside
	p.pointerCaptured = false
	p.touchCaptured = false
	p.pointerInside = false
	cancelled := p.root.OnPointerCancel()
	if wasCaptured || cancelled {
		p.dirty = true
		return true
	}
	return false
}

// OnPointerLeave notifies the panel that the 3D pointer left its surface, clearing hover states and pointer tooltips when not captured by an active drag.
func (p *WorldUIPanel) OnPointerLeave() bool {
	if p == nil || p.closed || p.root == nil || p.pointerCaptured {
		return false
	}
	if !p.pointerInside && p.root.Hovered() == nil && p.root.TooltipWidget() == nil {
		return false
	}
	prevHovered := p.root.Hovered()
	prevTip := p.root.TooltipWidget()
	p.pointerInside = false
	p.root.OnPointerMove(core.Point{X: worldUIPanelOffBoundsCoord, Y: worldUIPanelOffBoundsCoord})
	if prevHovered != p.root.Hovered() || prevTip != p.root.TooltipWidget() {
		p.dirty = true
		return true
	}
	return false
}

// OnRayWheel forwards a scroll wheel delta at the 3D ray intersection point into the panel's UI tree.
func (p *WorldUIPanel) OnRayWheel(ray math3d.Ray, delta core.Point, maxT float32) (PanelHit, bool) {
	return p.OnRayWheelEvent(ray, core.WheelEvent{Delta: delta}, maxT)
}

// OnRayWheelEvent forwards a full [core.WheelEvent] (rewriting Position to the hit's logical 2D UI point) into the panel's UI tree.
func (p *WorldUIPanel) OnRayWheelEvent(ray math3d.Ray, ev core.WheelEvent, maxT float32) (PanelHit, bool) {
	if p == nil || p.closed || p.root == nil {
		return PanelHit{}, false
	}
	p.ensureLayout()
	hit, ok := p.HitTestMax(ray, maxT)
	if !ok {
		return PanelHit{}, false
	}
	ev.Position = hit.LocalPoint
	handled := p.root.OnWheel(ev)
	if handled {
		p.dirty = true
	}
	return hit, handled
}

// OnRayTouch forwards a single-finger touch ray event into the panel's UI tree with touch capture across TouchStart/TouchMove/TouchEnd/TouchCancel.
// Secondary TouchStart events are ignored while an active touch holds capture, matching [gamewidget.Root.OnTouch].
func (p *WorldUIPanel) OnRayTouch(ray math3d.Ray, phase core.TouchPhase, touchID int, maxT float32) (PanelHit, bool) {
	if p == nil || p.closed || p.root == nil {
		return PanelHit{}, false
	}
	p.ensureLayout()
	if phase == core.TouchCancel {
		if !p.touchCaptured || touchID != p.activeTouchID {
			return PanelHit{}, false
		}
		p.touchCaptured = false
		handled := p.root.OnTouch(core.TouchEvent{
			Phase:   core.TouchCancel,
			Touches: []core.Touch{{ID: p.activeTouchID, Position: p.lastLocal, Changed: true}},
		})
		if handled {
			p.dirty = true
		}
		return PanelHit{}, handled
	}
	hit, ok := p.HitTestMax(ray, maxT)
	switch phase {
	case core.TouchStart:
		if p.touchCaptured || !ok {
			return PanelHit{}, false
		}
		handled := p.root.OnTouch(core.TouchEvent{
			Phase:   core.TouchStart,
			Touches: []core.Touch{{ID: touchID, Position: hit.LocalPoint, Changed: true}},
		})
		if handled {
			p.touchCaptured = true
			p.activeTouchID = touchID
			p.lastLocal = hit.LocalPoint
			p.focused = true
			p.dirty = true
		}
		return hit, handled
	case core.TouchMove:
		if !p.touchCaptured || touchID != p.activeTouchID {
			return PanelHit{}, false
		}
		pt := p.lastLocal
		if ok {
			pt = hit.LocalPoint
		} else if proj, projOK := p.projectRayUnbounded(ray); projOK {
			pt = proj
		}
		p.lastLocal = pt
		handled := p.root.OnTouch(core.TouchEvent{
			Phase:   core.TouchMove,
			Touches: []core.Touch{{ID: touchID, Position: pt, Changed: true}},
		})
		p.dirty = true
		return hit, handled
	case core.TouchEnd:
		if !p.touchCaptured || touchID != p.activeTouchID {
			return PanelHit{}, false
		}
		pt := p.lastLocal
		if ok {
			pt = hit.LocalPoint
		} else if proj, projOK := p.projectRayUnbounded(ray); projOK {
			pt = proj
		}
		p.touchCaptured = false
		handled := p.root.OnTouch(core.TouchEvent{
			Phase:   core.TouchEnd,
			Touches: []core.Touch{{ID: touchID, Position: pt, Changed: true}},
		})
		p.dirty = true
		return hit, handled
	default:
		return PanelHit{}, false
	}
}

// Focused reports whether p currently holds panel-level keyboard focus.
func (p *WorldUIPanel) Focused() bool {
	return p != nil && p.focused
}

// SetFocused sets panel-level keyboard focus; clearing focus clears any active widget focus inside Root and marks the panel dirty if focus changed.
func (p *WorldUIPanel) SetFocused(focused bool) {
	if p == nil || p.closed {
		return
	}
	if p.focused == focused {
		return
	}
	p.focused = focused
	if !focused && p.root != nil {
		if p.root.Focused() != nil {
			p.root.ClearFocus()
			p.dirty = true
		}
	} else if focused && p.root != nil {
		p.ensureLayout()
		if p.root.Focused() == nil {
			if p.root.FocusNext() {
				p.dirty = true
			}
		}
	}
}

// OnKeyDown forwards a keyboard event into the panel's UI tree and marks the panel dirty if consumed.
func (p *WorldUIPanel) OnKeyDown(ev core.KeyEvent) bool {
	if p == nil || p.closed || p.root == nil {
		return false
	}
	p.ensureLayout()
	handled := p.root.OnKeyDown(ev)
	if handled {
		p.focused = true
		p.dirty = true
	}
	return handled
}

// Step advances time-dependent UI state (scroll inertia, hover/focus tooltip timers, touch long-press, drag return animations) by dt.
// Returns true and marks the panel dirty only when visual UI state changed (idle frames return false and do not mark dirty).
func (p *WorldUIPanel) Step(dt time.Duration) bool {
	if p == nil || p.closed || p.root == nil || dt <= 0 {
		return false
	}
	if p.root.Update(dt) {
		p.dirty = true
		return true
	}
	return false
}

// PointerCaptured reports whether a pointer drag or touch is currently captured by p.
func (p *WorldUIPanel) PointerCaptured() bool {
	return p != nil && (p.pointerCaptured || p.touchCaptured)
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- Clip-aware software rasterization over softraster.RenderOps ---

type clipAffine2D struct {
	a, b, c, d, e, f float64
}

func (m clipAffine2D) mul(n clipAffine2D) clipAffine2D {
	return clipAffine2D{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m clipAffine2D) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

type clipPaintState struct {
	m           clipAffine2D
	alpha       float32
	fillColor   core.Color
	strokeColor core.Color
	lineWidth   float32
	dash        core.DrawOp // The DrawLineDash in effect, whose lengths the drawing it came from holds.
	composite   core.DrawOp // The DrawComposite in effect.
	shadowColor core.Color
	shadowX     float32
	shadowY     float32
	shadowR     float32
	clip        image.Rectangle
}

func (s clipPaintState) emitSetup(dst *[]core.DrawOp) {
	*dst = append(*dst,
		core.DrawOp{
			Kind: core.DrawSetTransform,
			X1:   float32(s.m.a), Y1: float32(s.m.b),
			X2: float32(s.m.c), Y2: float32(s.m.d),
			X: float32(s.m.e), Y: float32(s.m.f),
		},
		core.DrawOp{Kind: core.DrawAlpha, X1: s.alpha},
		core.DrawOp{Kind: core.DrawFillColor, Color: s.fillColor},
		core.DrawOp{Kind: core.DrawStrokeColor, Color: s.strokeColor},
		core.DrawOp{Kind: core.DrawLineWidth, W: s.lineWidth},
		s.composite,
		// Always emit DrawLineDash and DrawShadow (even when solid/zero) so restored state clears any active dash or shadow.
		s.dash,
		core.DrawOp{
			Kind:  core.DrawShadow,
			Color: s.shadowColor,
			X:     s.shadowX,
			Y:     s.shadowY,
			X1:    s.shadowR,
		},
	)
}

func rasterizeWorldUIDrawing(width, height int, d *core.Drawing, bg color.RGBA, images map[string]image.Image) *image.RGBA {
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rectangle{})
	}
	hasClip := false
	for i := range d.Ops {
		if d.Ops[i].Kind == core.DrawClip {
			hasClip = true
			break
		}
	}
	if !hasClip {
		return softraster.RenderOps(width, height, d, softraster.Options{
			Background: bg,
			Images:     images,
		})
	}

	full := image.Rect(0, 0, width, height)
	dst := image.NewRGBA(full)
	if bg != (color.RGBA{}) {
		for y := range height {
			row := dst.Pix[y*dst.Stride:]
			for x := range width {
				off := x * 4
				row[off] = bg.R
				row[off+1] = bg.G
				row[off+2] = bg.B
				row[off+3] = bg.A
			}
		}
	}

	cur := clipPaintState{
		m:           clipAffine2D{a: 1, d: 1},
		alpha:       1,
		fillColor:   core.RGB(0x000000),
		strokeColor: core.RGB(0x000000),
		lineWidth:   1,
		dash:        core.DrawOp{Kind: core.DrawLineDash},
		composite:   core.DrawOp{Kind: core.DrawComposite}, // CompositeSourceOver, the zero CompositeOp.
		clip:        full,
	}
	var stack []clipPaintState
	var pathPts [][2]float64
	var batchOps []core.DrawOp
	batchClip := full
	batchComposite := core.CompositeSourceOver
	batchSaveDepth := 0
	batchHasDraw := false

	flushBatch := func() {
		if !batchHasDraw || batchClip.Empty() {
			batchOps = batchOps[:0]
			batchHasDraw = false
			batchSaveDepth = 0
			return
		}
		layer := softraster.RenderOps(width, height, d.WithOps(batchOps), softraster.Options{Images: images})
		compositeRGBAClipped(dst, layer, batchClip, batchComposite)
		batchOps = batchOps[:0]
		batchHasDraw = false
		batchSaveDepth = 0
	}

	startBatch := func(clip image.Rectangle, comp core.CompositeOp) {
		batchClip = clip
		batchComposite = comp
		batchSaveDepth = 0
		batchOps = batchOps[:0]
		cur.emitSetup(&batchOps)
		batchHasDraw = false
	}
	startBatch(full, cur.composite.Composite())

	for i := range d.Ops {
		op := d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			stack = append(stack, cur)
			batchOps = append(batchOps, op)
			batchSaveDepth++
		case core.DrawRestore:
			prevClip := cur.clip
			prevComp := cur.composite.Composite()
			if n := len(stack); n > 0 {
				cur = stack[n-1]
				stack = stack[:n-1]
			}
			if cur.clip != prevClip || cur.composite.Composite() != prevComp {
				flushBatch()
				startBatch(cur.clip, cur.composite.Composite())
			} else if batchSaveDepth > 0 {
				batchSaveDepth--
				batchOps = append(batchOps, op)
			} else {
				// Outer DrawSave preceded a clip flush; emit the full restored paint/transform state.
				cur.emitSetup(&batchOps)
			}
		case core.DrawTranslate:
			cur.m = cur.m.mul(clipAffine2D{a: 1, d: 1, e: float64(op.X), f: float64(op.Y)})
			batchOps = append(batchOps, op)
		case core.DrawScale:
			cur.m = cur.m.mul(clipAffine2D{a: float64(op.X), d: float64(op.Y)})
			batchOps = append(batchOps, op)
		case core.DrawRotate:
			sn, cs := math.Sincos(float64(op.A()))
			cur.m = cur.m.mul(clipAffine2D{a: cs, b: sn, c: -sn, d: cs})
			batchOps = append(batchOps, op)
		case core.DrawTransform:
			cur.m = cur.m.mul(clipAffine2D{
				a: float64(op.X1), b: float64(op.Y1),
				c: float64(op.X2), d: float64(op.Y2),
				e: float64(op.X), f: float64(op.Y),
			})
			batchOps = append(batchOps, op)
		case core.DrawSetTransform:
			cur.m = clipAffine2D{
				a: float64(op.X1), b: float64(op.Y1),
				c: float64(op.X2), d: float64(op.Y2),
				e: float64(op.X), f: float64(op.Y),
			}
			batchOps = append(batchOps, op)
		case core.DrawAlpha:
			cur.alpha = op.A()
			batchOps = append(batchOps, op)
		case core.DrawFillColor:
			cur.fillColor = op.Color
			batchOps = append(batchOps, op)
		case core.DrawStrokeColor:
			cur.strokeColor = op.Color
			batchOps = append(batchOps, op)
		case core.DrawLineWidth:
			if op.W > 0 {
				cur.lineWidth = op.W
			}
			batchOps = append(batchOps, op)
		case core.DrawLineDash:
			cur.dash = op
			batchOps = append(batchOps, op)
		case core.DrawComposite:
			if op.Composite() != cur.composite.Composite() {
				flushBatch()
				cur.composite = op
				startBatch(cur.clip, cur.composite.Composite())
			}
		case core.DrawShadow:
			cur.shadowColor = op.Color
			cur.shadowX = op.X
			cur.shadowY = op.Y
			cur.shadowR = op.R()
			batchOps = append(batchOps, op)
		case core.DrawBeginPath:
			pathPts = pathPts[:0]
			batchOps = append(batchOps, op)
		case core.DrawRect, core.DrawRoundRect:
			x0, y0 := float64(op.X), float64(op.Y)
			x1, y1 := x0+float64(op.W), y0+float64(op.H)
			ax, ay := cur.m.apply(x0, y0)
			bx, by := cur.m.apply(x1, y0)
			cx, cy := cur.m.apply(x1, y1)
			dx, dy := cur.m.apply(x0, y1)
			pathPts = append(pathPts, [2]float64{ax, ay}, [2]float64{bx, by}, [2]float64{cx, cy}, [2]float64{dx, dy})
			batchOps = append(batchOps, op)
		case core.DrawMoveTo, core.DrawLineTo:
			px, py := cur.m.apply(float64(op.X), float64(op.Y))
			pathPts = append(pathPts, [2]float64{px, py})
			batchOps = append(batchOps, op)
		case core.DrawQuadTo, core.DrawCubicTo:
			// A Bezier curve lies inside the hull of its control points, so their bounding box bounds the curve.
			px, py := cur.m.apply(float64(op.X1), float64(op.Y1))
			pathPts = append(pathPts, [2]float64{px, py})
			if op.Kind == core.DrawCubicTo {
				px, py = cur.m.apply(float64(op.X2), float64(op.Y2))
				pathPts = append(pathPts, [2]float64{px, py})
			}
			px, py = cur.m.apply(float64(op.X), float64(op.Y))
			pathPts = append(pathPts, [2]float64{px, py})
			batchOps = append(batchOps, op)
		case core.DrawArc:
			pathPts = appendArcClipBounds(pathPts, cur.m, float64(op.X), float64(op.Y), float64(op.R()), float64(op.R()), float64(op.A0()), float64(op.A1()), op.CCW())
			batchOps = append(batchOps, op)
		case core.DrawEllipse:
			rx, ry := float64(op.R()), float64(op.RY())
			if ry == 0 {
				ry = rx
			}
			pathPts = appendArcClipBounds(pathPts, cur.m, float64(op.X), float64(op.Y), rx, ry, 0, 2*math.Pi, false)
			batchOps = append(batchOps, op)
		case core.DrawClip:
			flushBatch()
			if len(pathPts) > 0 {
				minX, minY := pathPts[0][0], pathPts[0][1]
				maxX, maxY := minX, minY
				for _, pt := range pathPts[1:] {
					if pt[0] < minX {
						minX = pt[0]
					}
					if pt[1] < minY {
						minY = pt[1]
					}
					if pt[0] > maxX {
						maxX = pt[0]
					}
					if pt[1] > maxY {
						maxY = pt[1]
					}
				}
				r := image.Rect(
					int(math.Floor(minX)),
					int(math.Floor(minY)),
					int(math.Ceil(maxX)),
					int(math.Ceil(maxY)),
				)
				cur.clip = cur.clip.Intersect(r)
			}
			pathPts = pathPts[:0]
			startBatch(cur.clip, cur.composite.Composite())
		case core.DrawClear:
			flushBatch()
			clearClippedRect(dst, cur.clip, cur.m, float64(op.X), float64(op.Y), float64(op.W), float64(op.H))
			startBatch(cur.clip, cur.composite.Composite())
		case core.DrawFill, core.DrawStroke, core.DrawFillText, core.DrawStrokeText, core.DrawImage, core.DrawAtlas, core.DrawVertices:
			batchHasDraw = true
			batchOps = append(batchOps, op)
		default:
			batchOps = append(batchOps, op)
		}
	}
	flushBatch()
	return dst
}

// appendArcClipBounds appends the transformed corners of the local bounding box of the elliptical arc around (cx, cy) from a0 to a1 (sweeping like the canvas arc: clockwise in y-down coordinates unless ccw), exact for axis-aligned transforms and conservative otherwise.
func appendArcClipBounds(pts [][2]float64, m clipAffine2D, cx, cy, rx, ry, a0, a1 float64, ccw bool) [][2]float64 {
	if rx < 0 || ry < 0 || math.IsNaN(rx) || math.IsNaN(ry) || math.IsInf(rx, 0) || math.IsInf(ry, 0) {
		return pts
	}
	const full = 2 * math.Pi
	mod := func(v float64) float64 { return v - full*math.Floor(v/full) }
	var sweep float64
	switch {
	case !ccw && a1-a0 >= full:
		sweep = full
	case !ccw:
		sweep = mod(a1 - a0)
	case a0-a1 >= full:
		sweep = -full
	default:
		sweep = -mod(a0 - a1)
	}
	lo, hi := a0, a0+sweep
	if lo > hi {
		lo, hi = hi, lo
	}
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return pts
	}
	sn, cs := math.Sincos(lo)
	minX, maxX := cx+rx*cs, cx+rx*cs
	minY, maxY := cy+ry*sn, cy+ry*sn
	expand := func(t float64) {
		s, c := math.Sincos(t)
		x, y := cx+rx*c, cy+ry*s
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	expand(hi)
	// Axis extremes sit at multiples of pi/2; a full sweep covers at most five of them.
	for k := math.Ceil(lo / (math.Pi / 2)); k*(math.Pi/2) <= hi && k <= math.Ceil(lo/(math.Pi/2))+4; k++ {
		expand(k * (math.Pi / 2))
	}
	for _, c := range [4][2]float64{{minX, minY}, {maxX, minY}, {maxX, maxY}, {minX, maxY}} {
		px, py := m.apply(c[0], c[1])
		pts = append(pts, [2]float64{px, py})
	}
	return pts
}

func clearClippedRect(dst *image.RGBA, clip image.Rectangle, m clipAffine2D, x, y, w, h float64) {
	if clip.Empty() || w == 0 || h == 0 {
		return
	}
	if w < 0 {
		x += w
		w = -w
	}
	if h < 0 {
		y += h
		h = -h
	}
	ax, ay := m.apply(x, y)
	bx, by := m.apply(x+w, y)
	cx, cy := m.apply(x+w, y+h)
	dx, dy := m.apply(x, y+h)
	minX := min(min(ax, bx), min(cx, dx))
	minY := min(min(ay, by), min(cy, dy))
	maxX := max(max(ax, bx), max(cx, dx))
	maxY := max(max(ay, by), max(cy, dy))
	r := image.Rect(
		int(math.Floor(minX)),
		int(math.Floor(minY)),
		int(math.Ceil(maxX)),
		int(math.Ceil(maxY)),
	).Intersect(clip).Intersect(dst.Bounds())
	if r.Empty() {
		return
	}
	det := m.a*m.d - m.b*m.c
	if math.Abs(det) < 1e-12 {
		return
	}
	invDet := 1 / det
	ia, ib := m.d*invDet, -m.b*invDet
	ic, id := -m.c*invDet, m.a*invDet
	ie, if_ := (m.c*m.f-m.d*m.e)*invDet, (m.b*m.e-m.a*m.f)*invDet
	for py := r.Min.Y; py < r.Max.Y; py++ {
		row := dst.Pix[dst.PixOffset(r.Min.X, py):]
		fy := float64(py) + 0.5
		for px := r.Min.X; px < r.Max.X; px++ {
			fx := float64(px) + 0.5
			lx := ia*fx + ic*fy + ie
			ly := ib*fx + id*fy + if_
			if lx >= x && lx <= x+w && ly >= y && ly <= y+h {
				off := (px - r.Min.X) * 4
				row[off+0] = 0
				row[off+1] = 0
				row[off+2] = 0
				row[off+3] = 0
			}
		}
	}
}

func compositeRGBAClipped(dst, src *image.RGBA, clip image.Rectangle, comp core.CompositeOp) {
	r := clip.Intersect(dst.Bounds()).Intersect(src.Bounds())
	if r.Empty() {
		return
	}
	if comp == core.CompositeLighter {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			sRow := src.Pix[src.PixOffset(r.Min.X, y):]
			dRow := dst.Pix[dst.PixOffset(r.Min.X, y):]
			cols := r.Dx()
			for x := range cols {
				off := x * 4
				sa := uint32(sRow[off+3])
				if sa == 0 && sRow[off+0] == 0 && sRow[off+1] == 0 && sRow[off+2] == 0 {
					continue
				}
				dRow[off+0] = uint8(min(255, uint32(dRow[off+0])+uint32(sRow[off+0])))
				dRow[off+1] = uint8(min(255, uint32(dRow[off+1])+uint32(sRow[off+1])))
				dRow[off+2] = uint8(min(255, uint32(dRow[off+2])+uint32(sRow[off+2])))
				dRow[off+3] = uint8(min(255, uint32(dRow[off+3])+sa))
			}
		}
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		sRow := src.Pix[src.PixOffset(r.Min.X, y):]
		dRow := dst.Pix[dst.PixOffset(r.Min.X, y):]
		cols := r.Dx()
		for x := range cols {
			off := x * 4
			sa := uint32(sRow[off+3])
			if sa == 0 {
				continue
			}
			if sa == 255 {
				dRow[off+0] = sRow[off+0]
				dRow[off+1] = sRow[off+1]
				dRow[off+2] = sRow[off+2]
				dRow[off+3] = 255
				continue
			}
			inv := 255 - sa
			dRow[off+0] = uint8(min(255, uint32(sRow[off+0])+(uint32(dRow[off+0])*inv+127)/255))
			dRow[off+1] = uint8(min(255, uint32(sRow[off+1])+(uint32(dRow[off+1])*inv+127)/255))
			dRow[off+2] = uint8(min(255, uint32(sRow[off+2])+(uint32(dRow[off+2])*inv+127)/255))
			dRow[off+3] = uint8(min(255, sa+(uint32(dRow[off+3])*inv+127)/255))
		}
	}
}
