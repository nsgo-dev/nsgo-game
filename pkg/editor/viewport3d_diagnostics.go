package editor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	diagVertexStride     = 48 // pos(12) + normal(12) + uv0(8) + uv2(8) + aux(8)
	diagCameraUniformLen = 192
	diagModelUniformLen  = 128

	// DefaultLightmapTexelTarget3D is the default target lightmap texel density (texels per world meter)
	// used by Shading3DLightmapTexelDensity when Editor.LightmapTexelTarget3D is <= 0.
	DefaultLightmapTexelTarget3D float32 = 16.0
)

var (
	diagMainModOnce    sync.Once
	diagMainMod        *gpu.ShaderModule
	diagMainModErr     error
	diagResolveModOnce sync.Once
	diagResolveMod     *gpu.ShaderModule
	diagResolveModErr  error
)

func compileDiagMainModule() (*gpu.ShaderModule, error) {
	diagMainModOnce.Do(func() {
		diagMainMod, diagMainModErr = gpu.CompileWGSL(viewport3DDiagWGSL)
	})
	return diagMainMod, diagMainModErr
}

func compileDiagResolveModule() (*gpu.ShaderModule, error) {
	diagResolveModOnce.Do(func() {
		diagResolveMod, diagResolveModErr = gpu.CompileWGSL(viewport3DOverdrawResolveWGSL)
	})
	return diagResolveMod, diagResolveModErr
}

const viewport3DDiagWGSL = `
struct DiagCameraUniform {
	view_proj: mat4x4<f32>,
	view: mat4x4<f32>,
	light_dir: vec4<f32>,   // xyz = unit light travel dir, w = target texels per meter
	csm_splits: vec4<f32>,  // cascade far depths [0..3]
	csm_near: vec4<f32>,    // cascade near depths [0..3]
	csm_params: vec4<f32>,  // x = cascade_count, y = blend_range, z = max_shadow_dist, w = linear_out (1 for sRGB target)
}

struct DiagModelUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> diag_cam: DiagCameraUniform;
@group(1) @binding(0) var<uniform> diag_model: DiagModelUniform;

struct DiagVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv2: vec2<f32>,
	@location(4) aux: vec2<f32>, // x = cpu fallback texels/m (unscaled), y = lightmap tex size
}

struct DiagVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv2: vec2<f32>,
	@location(4) aux: vec2<f32>,
}

fn diag_safe_norm(v: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12) {
		return v / sqrt(l2);
	}
	return vec3<f32>(0.0, 1.0, 0.0);
}

fn diag_srgb_to_linear_ch(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.04045) {
		return x / 12.92;
	}
	return pow((x + 0.055) / 1.055, 2.4);
}

fn diag_encode_out(col: vec3<f32>, to_linear: bool) -> vec3<f32> {
	let c = clamp(col, vec3<f32>(0.0), vec3<f32>(1.0));
	if (!to_linear) {
		return c;
	}
	return vec3<f32>(
		diag_srgb_to_linear_ch(c.x),
		diag_srgb_to_linear_ch(c.y),
		diag_srgb_to_linear_ch(c.z),
	);
}

@vertex
fn vs_diag(in: DiagVertexIn) -> DiagVertexOut {
	var out: DiagVertexOut;
	let world = diag_model.model * vec4<f32>(in.pos, 1.0);
	out.clip = diag_cam.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (diag_model.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv0 = in.uv0;
	out.uv2 = in.uv2;
	let sx = length(diag_model.model[0].xyz);
	let sy = length(diag_model.model[1].xyz);
	let sz = length(diag_model.model[2].xyz);
	let avg_scale = max((sx + sy + sz) * 0.33333334, 1e-4);
	out.aux = vec2<f32>(in.aux.x / avg_scale, max(in.aux.y, 1.0));
	return out;
}

@fragment
fn fs_overdraw_accum(in: DiagVertexOut) -> @location(0) vec4<f32> {
	// Accumulate 1/8 per drawn fragment so RGBA8 cleanly resolves 0..8+ overdraw layers.
	return vec4<f32>(0.125, 0.125, 0.125, 1.0);
}

@fragment
fn fs_uv_checker(in: DiagVertexOut) -> @location(0) vec4<f32> {
	let n = diag_safe_norm(in.world_normal);
	let ldir = diag_safe_norm(-diag_cam.light_dir.xyz);
	let shade = 0.65 + 0.35 * max(dot(n, ldir), 0.0);

	// 8x8 primary checker and 32x32 fine sub-grid over UV0.
	let cell = floor(in.uv0 * 8.0);
	let parity = abs(cell.x + cell.y) - 2.0 * floor(abs(cell.x + cell.y) * 0.5);
	let is_light = select(0.0, 1.0, parity < 0.5);

	let fine = floor(in.uv0 * 32.0);
	let fpar = abs(fine.x + fine.y) - 2.0 * floor(abs(fine.x + fine.y) * 0.5);
	let fine_tint = select(-0.04, 0.04, fpar < 0.5);

	// Local [0, 1) UV coordinate gradient and tile index tint to expose mirroring, seams, and UDIMs.
	let u_frac = fract(in.uv0.x);
	let v_frac = fract(in.uv0.y);
	let tile = floor(in.uv0);
	let tile_par = abs(tile.x + tile.y) - 2.0 * floor(abs(tile.x + tile.y) * 0.5);
	let tile_shift = select(0.0, 0.14, tile_par >= 0.5);

	let grad_col = vec3<f32>(
		clamp(0.18 + 0.72 * u_frac + tile_shift, 0.0, 1.0),
		clamp(0.20 + 0.68 * v_frac, 0.0, 1.0),
		clamp(0.55 - 0.35 * u_frac + tile_shift, 0.0, 1.0),
	);
	let dark_col = grad_col * 0.32;
	let light_col = mix(grad_col, vec3<f32>(0.96, 0.96, 0.96), 0.42);
	var col = mix(dark_col, light_col, is_light) + vec3<f32>(fine_tint, fine_tint, fine_tint);

	// Highlight tile borders along integer UV seams.
	let edge_u = min(u_frac, 1.0 - u_frac);
	let edge_v = min(v_frac, 1.0 - v_frac);
	if (edge_u < 0.018 || edge_v < 0.018) {
		col = vec3<f32>(0.98, 0.92, 0.28);
	}
	return vec4<f32>(diag_encode_out(col * shade, diag_cam.csm_params.w > 0.5), 1.0);
}

fn diag_density_palette(ratio: f32) -> vec3<f32> {
	// Under-density (blue -> cyan) -> ideal 1.0 (green) -> over-density (yellow -> red).
	let c0 = vec3<f32>(0.10, 0.26, 0.88); // <= 0.35x (severe under-density)
	let c1 = vec3<f32>(0.10, 0.74, 0.84); // 0.70x (mild under-density)
	let c2 = vec3<f32>(0.16, 0.84, 0.34); // 1.00x (ideal target density)
	let c3 = vec3<f32>(0.96, 0.84, 0.16); // 1.50x (mild over-density)
	let c4 = vec3<f32>(0.94, 0.16, 0.14); // >= 2.25x (high over-density)
	if (ratio <= 0.35) {
		return c0;
	}
	if (ratio <= 0.70) {
		return mix(c0, c1, clamp((ratio - 0.35) / 0.35, 0.0, 1.0));
	}
	if (ratio <= 1.00) {
		return mix(c1, c2, clamp((ratio - 0.70) / 0.30, 0.0, 1.0));
	}
	if (ratio <= 1.50) {
		return mix(c2, c3, clamp((ratio - 1.00) / 0.50, 0.0, 1.0));
	}
	return mix(c3, c4, clamp((ratio - 1.50) / 0.75, 0.0, 1.0));
}

@fragment
fn fs_texel_density(in: DiagVertexOut) -> @location(0) vec4<f32> {
	let n = diag_safe_norm(in.world_normal);
	let ldir = diag_safe_norm(-diag_cam.light_dir.xyz);
	let shade = 0.62 + 0.38 * max(dot(n, ldir), 0.0);

	let world_fw = length(fwidth(in.world_pos));
	let uv_fw = length(fwidth(in.uv2)) * in.aux.y;
	var texels_per_m = in.aux.x;
	if (world_fw > 1e-5 && uv_fw > 1e-6) {
		texels_per_m = uv_fw / world_fw;
	}
	let target = max(diag_cam.light_dir.w, 1e-3);
	let ratio = texels_per_m / target;
	var col = diag_density_palette(ratio);

	// Subtle lightmap texel checker grid to visualize texel footprints directly.
	let texel_cell = floor(in.uv2 * min(in.aux.y, 128.0));
	let parity = abs(texel_cell.x + texel_cell.y) - 2.0 * floor(abs(texel_cell.x + texel_cell.y) * 0.5);
	let checker = select(0.90, 1.06, parity < 0.5);
	col = diag_encode_out(col * checker * shade, diag_cam.csm_params.w > 0.5);
	return vec4<f32>(col, 1.0);
}

fn diag_cascade_color(idx: i32) -> vec3<f32> {
	if (idx == 0) {
		return vec3<f32>(0.94, 0.24, 0.22); // Cascade 0: red
	}
	if (idx == 1) {
		return vec3<f32>(0.22, 0.84, 0.30); // Cascade 1: green
	}
	if (idx == 2) {
		return vec3<f32>(0.24, 0.50, 0.96); // Cascade 2: blue
	}
	if (idx == 3) {
		return vec3<f32>(0.96, 0.86, 0.20); // Cascade 3: yellow
	}
	return vec3<f32>(0.45, 0.45, 0.48); // Beyond shadow distance: neutral gray
}

@fragment
fn fs_csm_cascades(in: DiagVertexOut) -> @location(0) vec4<f32> {
	let n = diag_safe_norm(in.world_normal);
	let ldir = diag_safe_norm(-diag_cam.light_dir.xyz);
	let ndotl = max(dot(n, ldir), 0.0);
	let shade = 0.35 + 0.65 * ndotl;

	let view_depth = -(diag_cam.view * vec4<f32>(in.world_pos, 1.0)).z;
	let count = i32(clamp(diag_cam.csm_params.x, 1.0, 4.0));
	let blend_frac = clamp(diag_cam.csm_params.y, 0.0, 0.5);
	let max_dist = max(diag_cam.csm_params.z, 1e-4);

	var tint = diag_cascade_color(-1);
	if (view_depth > 0.0 && view_depth < max_dist) {
		var idx: i32 = count - 1;
		var c_near: f32 = diag_cam.csm_near.w;
		var c_far: f32 = diag_cam.csm_splits.w;
		if (count >= 1 && view_depth <= diag_cam.csm_splits.x) {
			idx = 0;
			c_near = diag_cam.csm_near.x;
			c_far = diag_cam.csm_splits.x;
		} else if (count >= 2 && view_depth <= diag_cam.csm_splits.y) {
			idx = 1;
			c_near = diag_cam.csm_near.y;
			c_far = diag_cam.csm_splits.y;
		} else if (count >= 3 && view_depth <= diag_cam.csm_splits.z) {
			idx = 2;
			c_near = diag_cam.csm_near.z;
			c_far = diag_cam.csm_splits.z;
		}
		tint = diag_cascade_color(idx);
		if (blend_frac > 0.0) {
			let span = max(c_far - c_near, 1e-4);
			let blend_dist = max(span * blend_frac, 1e-4);
			let blend_start = c_far - blend_dist;
			if (view_depth > blend_start) {
				let t = clamp((view_depth - blend_start) / blend_dist, 0.0, 1.0);
				if (idx + 1 < count) {
					tint = mix(tint, diag_cascade_color(idx + 1), t);
				} else {
					tint = mix(tint, diag_cascade_color(-1), t);
				}
			}
		}
	}
	return vec4<f32>(diag_encode_out(tint * shade, diag_cam.csm_params.w > 0.5), 1.0);
}
`

const viewport3DOverdrawResolveWGSL = `
@group(0) @binding(0) var overdraw_tex: texture_2d<f32>;
@group(0) @binding(1) var overdraw_samp: sampler;

struct ResolveOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_overdraw_resolve(@builtin(vertex_index) vid: u32) -> ResolveOut {
	var pos = array<vec2<f32>, 3>(
		vec2<f32>(-1.0, -1.0),
		vec2<f32>(3.0, -1.0),
		vec2<f32>(-1.0, 3.0),
	);
	let p = pos[vid];
	var out: ResolveOut;
	out.clip = vec4<f32>(p, 0.0, 1.0);
	out.uv = vec2<f32>(p.x * 0.5 + 0.5, 0.5 - p.y * 0.5);
	return out;
}

fn overdraw_srgb_to_linear_ch(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.04045) {
		return x / 12.92;
	}
	return pow((x + 0.055) / 1.055, 2.4);
}

fn overdraw_heatmap_srgb(uv: vec2<f32>) -> vec3<f32> {
	let accum = textureSampleLevel(overdraw_tex, overdraw_samp, uv, 0.0).r;
	let layers = accum * 8.0;
	if (layers <= 0.01) {
		return vec3<f32>(0.03, 0.04, 0.07);
	}
	// Cold-to-hot heatmap: 1=blue, 2=cyan, 3=green-yellow, 4=orange, 5+=hot red/white.
	let c1 = vec3<f32>(0.10, 0.36, 0.88);
	let c2 = vec3<f32>(0.08, 0.76, 0.72);
	let c3 = vec3<f32>(0.52, 0.88, 0.22);
	let c4 = vec3<f32>(0.98, 0.58, 0.10);
	let c5 = vec3<f32>(0.98, 0.16, 0.12);
	let c6 = vec3<f32>(1.00, 0.92, 0.86);

	var col = c1;
	if (layers <= 1.0) {
		col = mix(vec3<f32>(0.05, 0.14, 0.36), c1, clamp(layers, 0.0, 1.0));
	} else if (layers <= 2.0) {
		col = mix(c1, c2, clamp(layers - 1.0, 0.0, 1.0));
	} else if (layers <= 3.0) {
		col = mix(c2, c3, clamp(layers - 2.0, 0.0, 1.0));
	} else if (layers <= 4.0) {
		col = mix(c3, c4, clamp(layers - 3.0, 0.0, 1.0));
	} else if (layers <= 6.0) {
		col = mix(c4, c5, clamp((layers - 4.0) * 0.5, 0.0, 1.0));
	} else {
		col = mix(c5, c6, clamp((layers - 6.0) * 0.5, 0.0, 1.0));
	}
	return col;
}

@fragment
fn fs_overdraw_resolve(in: ResolveOut) -> @location(0) vec4<f32> {
	return vec4<f32>(overdraw_heatmap_srgb(in.uv), 1.0);
}

@fragment
fn fs_overdraw_resolve_linear(in: ResolveOut) -> @location(0) vec4<f32> {
	let col = overdraw_heatmap_srgb(in.uv);
	return vec4<f32>(
		overdraw_srgb_to_linear_ch(col.x),
		overdraw_srgb_to_linear_ch(col.y),
		overdraw_srgb_to_linear_ch(col.z),
		1.0,
	);
}
`

type diagGPUMesh struct {
	vb          *gpu.Buffer
	ib          *gpu.Buffer
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
	doubleSided bool
	node        *scene3d.Node
	objectID    string
	isTerrain   bool
}

type viewport3DDiagRenderer struct {
	dev *gpu.Device

	camLayout   *gpu.BindGroupLayout
	modelLayout *gpu.BindGroupLayout
	camBuf      *gpu.Buffer
	camGroup    *gpu.BindGroup

	modelBuf    *gpu.Buffer
	modelGroup  *gpu.BindGroup
	modelCap    int
	modelStride uint32

	overdrawAccumBack   *gpu.Pipeline
	overdrawAccumFront  *gpu.Pipeline
	overdrawAccumDouble *gpu.Pipeline
	uvCheckerBack       *gpu.Pipeline
	uvCheckerFront      *gpu.Pipeline
	uvCheckerDouble     *gpu.Pipeline
	texelDensityBack    *gpu.Pipeline
	texelDensityFront   *gpu.Pipeline
	texelDensityDouble  *gpu.Pipeline
	csmCascadesBack     *gpu.Pipeline
	csmCascadesFront    *gpu.Pipeline
	csmCascadesDouble   *gpu.Pipeline
	isSRGB              bool

	resolveLayout   *gpu.BindGroupLayout
	resolveSampler  *gpu.Sampler
	resolvePipeline *gpu.Pipeline
	overdrawRT      *gpu.RenderTarget
	overdrawRTW     int
	overdrawRTH     int
	resolveGroup    *gpu.BindGroup

	sceneSynced    bool
	sceneGen       uint64
	terrainRev     uint64
	drawableMeshes []diagGPUMesh
	terrainMeshes  []diagGPUMesh

	// Two-stage retirement avoids calling .Close() on replaced GPU resources mid-encoder.
	pendingRetire []io.Closer
	readyToClose  []io.Closer
}

func newViewport3DDiagRenderer(dev *gpu.Device) (*viewport3DDiagRenderer, error) {
	return newViewport3DDiagRendererWithFormat(dev, gpu.FormatUndefined)
}

func newViewport3DDiagRendererWithFormat(dev *gpu.Device, colorFmt gpu.TextureFormat) (*viewport3DDiagRenderer, error) {
	if dev == nil {
		return nil, errors.New("editor: nil gpu device")
	}
	stride := uint32(256)
	if lim := dev.Limits(); lim.MinUniformBufferAlignment > stride {
		stride = lim.MinUniformBufferAlignment
	}
	d := &viewport3DDiagRenderer{
		dev:         dev,
		modelStride: stride,
	}
	if err := d.initPipelines(colorFmt); err != nil {
		_ = d.close()
		return nil, err
	}
	return d, nil
}

func (d *viewport3DDiagRenderer) retire(c io.Closer) {
	if c == nil {
		return
	}
	d.pendingRetire = append(d.pendingRetire, c)
}

func (d *viewport3DDiagRenderer) advanceRetirement() {
	for _, c := range d.readyToClose {
		_ = c.Close()
	}
	d.readyToClose = d.readyToClose[:0]
	d.readyToClose, d.pendingRetire = d.pendingRetire, d.readyToClose
}

func (d *viewport3DDiagRenderer) initPipelines(colorFmt gpu.TextureFormat) error {
	mainMod, err := compileDiagMainModule()
	if err != nil {
		return fmt.Errorf("compile diagnostic shader: %w", err)
	}
	resolveMod, err := compileDiagResolveModule()
	if err != nil {
		return fmt.Errorf("compile overdraw resolve shader: %w", err)
	}

	d.camLayout, err = d.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "editor.diag.cam.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		},
	})
	if err != nil {
		return err
	}
	d.modelLayout, err = d.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "editor.diag.model.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
		},
	})
	if err != nil {
		return err
	}
	d.camBuf, err = d.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "editor.diag.cam.buf",
		Size:  diagCameraUniformLen,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		return err
	}
	d.camGroup, err = d.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  "editor.diag.cam.group",
		Layout: d.camLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: d.camBuf, Size: diagCameraUniformLen},
		},
	})
	if err != nil {
		return err
	}

	if colorFmt == gpu.FormatUndefined {
		colorFmt = d.dev.SurfaceFormat()
	}
	if colorFmt == gpu.FormatUndefined {
		colorFmt = gpu.FormatRGBA8Unorm
	}
	d.isSRGB = colorFmt.IsSRGB()

	vbufLayout := gpu.VertexBufferLayout{
		Stride:   diagVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1},
			{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2},
			{Format: gpu.VertexFloat32x2, Offset: 32, Location: 3},
			{Format: gpu.VertexFloat32x2, Offset: 40, Location: 4},
		},
	}

	makeOpaquePipe := func(label, fsEntry string, cull gpu.CullMode) (*gpu.Pipeline, error) {
		return d.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         label,
			Vertex:        gpu.ShaderStage{Module: mainMod, EntryPoint: "vs_diag"},
			Fragment:      gpu.ShaderStage{Module: mainMod, EntryPoint: fsEntry},
			Layouts:       []*gpu.BindGroupLayout{d.camLayout, d.modelLayout},
			VertexBuffers: []gpu.VertexBufferLayout{vbufLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: cull, FrontFace: gpu.FrontCCW},
			DepthStencil: &gpu.DepthStencilState{
				Format:       viewport3DDepthFormat,
				DepthWrite:   true,
				DepthCompare: gpu.CompareLess,
			},
			Targets: []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		})
	}

	addBlend := &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
	}
	makeOverdrawPipe := func(label string, cull gpu.CullMode) (*gpu.Pipeline, error) {
		return d.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         label,
			Vertex:        gpu.ShaderStage{Module: mainMod, EntryPoint: "vs_diag"},
			Fragment:      gpu.ShaderStage{Module: mainMod, EntryPoint: "fs_overdraw_accum"},
			Layouts:       []*gpu.BindGroupLayout{d.camLayout, d.modelLayout},
			VertexBuffers: []gpu.VertexBufferLayout{vbufLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: cull, FrontFace: gpu.FrontCCW},
			DepthStencil: &gpu.DepthStencilState{
				Format:       viewport3DDepthFormat,
				DepthWrite:   false,
				DepthCompare: gpu.CompareAlways,
			},
			Targets: []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, Blend: addBlend, WriteMask: gpu.ColorWriteAll}},
		})
	}

	if d.overdrawAccumBack, err = makeOverdrawPipe("editor.diag.overdraw.back", gpu.CullBack); err != nil {
		return err
	}
	if d.overdrawAccumFront, err = makeOverdrawPipe("editor.diag.overdraw.front", gpu.CullFront); err != nil {
		return err
	}
	if d.overdrawAccumDouble, err = makeOverdrawPipe("editor.diag.overdraw.double", gpu.CullNone); err != nil {
		return err
	}
	if d.uvCheckerBack, err = makeOpaquePipe("editor.diag.uvchecker.back", "fs_uv_checker", gpu.CullBack); err != nil {
		return err
	}
	if d.uvCheckerFront, err = makeOpaquePipe("editor.diag.uvchecker.front", "fs_uv_checker", gpu.CullFront); err != nil {
		return err
	}
	if d.uvCheckerDouble, err = makeOpaquePipe("editor.diag.uvchecker.double", "fs_uv_checker", gpu.CullNone); err != nil {
		return err
	}
	if d.texelDensityBack, err = makeOpaquePipe("editor.diag.texeldensity.back", "fs_texel_density", gpu.CullBack); err != nil {
		return err
	}
	if d.texelDensityFront, err = makeOpaquePipe("editor.diag.texeldensity.front", "fs_texel_density", gpu.CullFront); err != nil {
		return err
	}
	if d.texelDensityDouble, err = makeOpaquePipe("editor.diag.texeldensity.double", "fs_texel_density", gpu.CullNone); err != nil {
		return err
	}
	if d.csmCascadesBack, err = makeOpaquePipe("editor.diag.csm.back", "fs_csm_cascades", gpu.CullBack); err != nil {
		return err
	}
	if d.csmCascadesFront, err = makeOpaquePipe("editor.diag.csm.front", "fs_csm_cascades", gpu.CullFront); err != nil {
		return err
	}
	if d.csmCascadesDouble, err = makeOpaquePipe("editor.diag.csm.double", "fs_csm_cascades", gpu.CullNone); err != nil {
		return err
	}

	d.resolveLayout, err = d.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "editor.diag.overdraw.resolve.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		return err
	}
	d.resolveSampler, err = d.dev.CreateSampler(nil, gpu.SamplerDesc{
		Label:     "editor.diag.overdraw.resolve.sampler",
		MinFilter: gpu.FilterNearest,
		MagFilter: gpu.FilterNearest,
	})
	if err != nil {
		return err
	}
	resolveFS := "fs_overdraw_resolve"
	if d.isSRGB {
		resolveFS = "fs_overdraw_resolve_linear"
	}
	d.resolvePipeline, err = d.dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:     "editor.diag.overdraw.resolve.pipeline",
		Vertex:    gpu.ShaderStage{Module: resolveMod, EntryPoint: "vs_overdraw_resolve"},
		Fragment:  gpu.ShaderStage{Module: resolveMod, EntryPoint: resolveFS},
		Layouts:   []*gpu.BindGroupLayout{d.resolveLayout},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil: &gpu.DepthStencilState{
			Format:       viewport3DDepthFormat,
			DepthWrite:   false,
			DepthCompare: gpu.CompareAlways,
		},
		Targets: []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		return err
	}
	return nil
}

func (d *viewport3DDiagRenderer) ensureModelBuffer(count int) error {
	if count < 1 {
		count = 1
	}
	if d.modelBuf != nil && d.modelCap >= count {
		return nil
	}
	newCap := max(count, 16)
	if d.modelCap > 0 && newCap < d.modelCap*2 {
		newCap = d.modelCap * 2
	}
	buf, err := d.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "editor.diag.model.buf",
		Size:  uint64(newCap) * uint64(d.modelStride),
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		return err
	}
	grp, err := d.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  "editor.diag.model.group",
		Layout: d.modelLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: buf, Size: diagModelUniformLen},
		},
	})
	if err != nil {
		_ = buf.Close()
		return err
	}
	d.retire(d.modelGroup)
	d.retire(d.modelBuf)
	d.modelBuf, d.modelGroup, d.modelCap = buf, grp, newCap
	return nil
}

func (d *viewport3DDiagRenderer) ensureOverdrawTarget(w, h int) error {
	if d.overdrawRT != nil && d.overdrawRT.Color.Valid() && d.overdrawRT.Depth.Valid() && d.overdrawRTW == w && d.overdrawRTH == h && d.resolveGroup != nil {
		return nil
	}
	rt, err := d.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "editor.diag.overdraw.rt",
		Width:       uint32(w),
		Height:      uint32(h),
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: viewport3DDepthFormat,
	})
	if err != nil {
		return fmt.Errorf("overdraw target: %w", err)
	}
	grp, err := d.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  "editor.diag.overdraw.resolve.group",
		Layout: d.resolveLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: rt.Color},
			{Binding: 1, Sampler: d.resolveSampler},
		},
	})
	if err != nil {
		_ = rt.Close()
		return fmt.Errorf("overdraw resolve bind group: %w", err)
	}
	d.retire(d.resolveGroup)
	d.retire(d.overdrawRT)
	d.overdrawRT, d.overdrawRTW, d.overdrawRTH, d.resolveGroup = rt, w, h, grp
	return nil
}

func (d *viewport3DDiagRenderer) retireDrawableMeshes() {
	for i := range d.drawableMeshes {
		d.retire(d.drawableMeshes[i].vb)
		d.retire(d.drawableMeshes[i].ib)
	}
	d.drawableMeshes = d.drawableMeshes[:0]
}

func (d *viewport3DDiagRenderer) retireTerrainMeshes() {
	for i := range d.terrainMeshes {
		d.retire(d.terrainMeshes[i].vb)
		d.retire(d.terrainMeshes[i].ib)
	}
	d.terrainMeshes = d.terrainMeshes[:0]
}

func (d *viewport3DDiagRenderer) syncScene(built *scenemodel.Built, gen uint64, terrainRev uint64) error {
	if built == nil {
		d.retireDrawableMeshes()
		d.retireTerrainMeshes()
		d.sceneSynced = false
		d.sceneGen = gen
		d.terrainRev = terrainRev
		return nil
	}
	rebuildDrawables := !d.sceneSynced || d.sceneGen != gen
	rebuildTerrains := rebuildDrawables || d.terrainRev != terrainRev
	if !rebuildDrawables && !rebuildTerrains {
		return nil
	}

	if rebuildDrawables {
		d.retireDrawableMeshes()
		for _, dr := range built.Drawables {
			if dr == nil || dr.Node == nil || dr.LODLevel() > 0 {
				continue
			}
			for i := range dr.Parts {
				p := &dr.Parts[i]
				if len(p.Mesh.Positions) == 0 {
					continue
				}
				texSize := float32(512)
				var lmUV render3d.UVTransform
				hasLMUV := false
				if p.Lightmap != nil {
					lmUV = p.Lightmap.UVTransform
					hasLMUV = true
					if p.Lightmap.Texture != nil {
						if p.Lightmap.Texture.HDR != nil && p.Lightmap.Texture.HDR.Width > 0 {
							w, h := p.Lightmap.Texture.HDR.Width, p.Lightmap.Texture.HDR.Height
							if h > 0 {
								texSize = float32(math.Sqrt(float64(w) * float64(h)))
							} else {
								texSize = float32(w)
							}
						} else if p.Lightmap.Texture.Image != nil {
							if b := p.Lightmap.Texture.Image.Bounds(); b.Dx() > 0 {
								w, h := b.Dx(), b.Dy()
								if h > 0 {
									texSize = float32(math.Sqrt(float64(w) * float64(h)))
								} else {
									texSize = float32(w)
								}
							}
						}
					}
				}
				gm, err := d.uploadDiagMesh(p.Mesh, lmUV, hasLMUV, texSize, p.Material.DoubleSided, dr.Node, dr.Object, false)
				if err != nil {
					return err
				}
				if gm.vb != nil {
					d.drawableMeshes = append(d.drawableMeshes, gm)
				}
			}
		}
		d.sceneGen = gen
		d.sceneSynced = true
	}

	if rebuildTerrains {
		d.retireTerrainMeshes()
		for _, tr := range built.TerrainList {
			if tr == nil || tr.Heightmap == nil || tr.Node == nil {
				continue
			}
			tm := tr.Heightmap.BuildMesh(0, 0, 0, 0)
			if len(tm.Positions) == 0 || len(tm.Indices) == 0 {
				continue
			}
			m := render3d.Mesh{
				Positions: tm.Positions,
				Normals:   tm.Normals,
				UVs:       tm.UVs,
				Indices:   tm.Indices,
			}
			gm, err := d.uploadDiagMesh(m, render3d.UVTransform{}, false, 512, false, tr.Node, tr.Object, true)
			if err != nil {
				return err
			}
			if gm.vb != nil {
				d.terrainMeshes = append(d.terrainMeshes, gm)
			}
		}
		d.terrainRev = terrainRev
	}
	return nil
}

func (d *viewport3DDiagRenderer) uploadDiagMesh(
	m render3d.Mesh,
	lmUV render3d.UVTransform,
	hasLMUV bool,
	texSize float32,
	doubleSided bool,
	node *scene3d.Node,
	objectID string,
	isTerrain bool,
) (diagGPUMesh, error) {
	n := len(m.Positions)
	if n == 0 {
		return diagGPUMesh{}, nil
	}
	if texSize <= 0 {
		texSize = 512
	}

	// Select UV2 (preferring Mesh.UV2s, falling back to Mesh.UVs) and apply optional lightmap UV transform.
	uv2s := make([]math3d.Vec2, n)
	hasUV2 := len(m.UV2s) == n
	hasUV0 := len(m.UVs) == n
	scaleU, scaleV := float32(1), float32(1)
	offU, offV := float32(0), float32(0)
	if hasLMUV {
		if lmUV.Scale[0] != 0 {
			scaleU = lmUV.Scale[0]
		}
		if lmUV.Scale[1] != 0 {
			scaleV = lmUV.Scale[1]
		}
		offU, offV = lmUV.Offset[0], lmUV.Offset[1]
	}
	for i := range n {
		var uv math3d.Vec2
		if hasUV2 {
			uv = m.UV2s[i]
		} else if hasUV0 {
			uv = m.UVs[i]
		}
		if hasLMUV {
			uv = math3d.Vec2{X: uv.X*scaleU + offU, Y: uv.Y*scaleV + offV}
		}
		uv2s[i] = uv
	}

	// Precompute per-vertex texels-per-meter fallback from triangle UV2 area vs local position area.
	densitySum := make([]float32, n)
	densityCnt := make([]float32, n)
	idxCount := len(m.Indices)
	if idxCount == 0 {
		idxCount = n
	}
	getIdx := func(k int) int {
		if len(m.Indices) == 0 {
			return k
		}
		return int(m.Indices[k])
	}
	for t := 0; t+2 < idxCount; t += 3 {
		i0, i1, i2 := getIdx(t), getIdx(t+1), getIdx(t+2)
		if i0 < 0 || i1 < 0 || i2 < 0 || i0 >= n || i1 >= n || i2 >= n {
			continue
		}
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		e1 := p1.Sub(p0)
		e2 := p2.Sub(p0)
		worldArea := 0.5 * e1.Cross(e2).Len()
		if worldArea <= 1e-8 {
			continue
		}
		u0, u1, u2 := uv2s[i0], uv2s[i1], uv2s[i2]
		du1x, du1y := u1.X-u0.X, u1.Y-u0.Y
		du2x, du2y := u2.X-u0.X, u2.Y-u0.Y
		uvArea := float32(0.5 * math.Abs(float64(du1x*du2y-du1y*du2x)))
		tpm := float32(math.Sqrt(float64(uvArea/worldArea))) * texSize
		if !finite32(tpm) {
			tpm = 0
		}
		densitySum[i0] += tpm
		densityCnt[i0]++
		densitySum[i1] += tpm
		densityCnt[i1]++
		densitySum[i2] += tpm
		densityCnt[i2]++
	}

	vbytes := make([]byte, n*diagVertexStride)
	putF32 := func(off int, v float32) {
		if !finite32(v) {
			v = 0
		}
		binary.LittleEndian.PutUint32(vbytes[off:], math.Float32bits(v))
	}
	for i := range n {
		base := i * diagVertexStride
		p := m.Positions[i]
		putF32(base+0, p.X)
		putF32(base+4, p.Y)
		putF32(base+8, p.Z)
		nm := math3d.Vec3Up()
		if len(m.Normals) == n {
			nm = m.Normals[i]
		}
		putF32(base+12, nm.X)
		putF32(base+16, nm.Y)
		putF32(base+20, nm.Z)
		var uv0 math3d.Vec2
		if hasUV0 {
			uv0 = m.UVs[i]
		}
		putF32(base+24, uv0.X)
		putF32(base+28, uv0.Y)
		putF32(base+32, uv2s[i].X)
		putF32(base+36, uv2s[i].Y)
		var avgTPM float32
		if densityCnt[i] > 0 {
			avgTPM = densitySum[i] / densityCnt[i]
		}
		putF32(base+40, avgTPM)
		putF32(base+44, texSize)
	}

	vb, err := d.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "editor.diag.mesh.vb",
		Size:  uint64(len(vbytes)),
		Usage: gpu.UsageVertex | gpu.UsageCopyDst,
	})
	if err != nil {
		return diagGPUMesh{}, err
	}
	d.dev.WriteBuffer(vb, 0, vbytes)

	var ib *gpu.Buffer
	var idxFmt gpu.IndexFormat
	var indexCount uint32
	if len(m.Indices) > 0 {
		indexCount = uint32(len(m.Indices))
		if m.Uses32BitIndices() {
			idxFmt = gpu.IndexUint32
			ibytes := make([]byte, len(m.Indices)*4)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint32(ibytes[i*4:], idx)
			}
			ib, err = d.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label: "editor.diag.mesh.ib32",
				Size:  uint64(len(ibytes)),
				Usage: gpu.UsageIndex | gpu.UsageCopyDst,
			})
			if err != nil {
				_ = vb.Close()
				return diagGPUMesh{}, err
			}
			d.dev.WriteBuffer(ib, 0, ibytes)
		} else {
			idxFmt = gpu.IndexUint16
			ibytes := make([]byte, ((len(m.Indices)*2+3)/4)*4)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint16(ibytes[i*2:], uint16(idx))
			}
			ib, err = d.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label: "editor.diag.mesh.ib16",
				Size:  uint64(len(ibytes)),
				Usage: gpu.UsageIndex | gpu.UsageCopyDst,
			})
			if err != nil {
				_ = vb.Close()
				return diagGPUMesh{}, err
			}
			d.dev.WriteBuffer(ib, 0, ibytes)
		}
	}

	return diagGPUMesh{
		vb:          vb,
		ib:          ib,
		indexFormat: idxFmt,
		vertexCount: uint32(n),
		indexCount:  indexCount,
		doubleSided: doubleSided,
		node:        node,
		objectID:    objectID,
		isTerrain:   isTerrain,
	}, nil
}

func diagLightDirAndCSM(ed *Editor, built *scenemodel.Built, cam *scene3d.Camera) (lightDir math3d.Vec3, csm render3d.CSMFrame) {
	lightDir = DefaultLights3D().Directional[0].Direction.Norm()
	cfg := render3d.DefaultCSMConfig()
	cfg.DebugCascades = true

	if ed.Lights3D != nil && len(ed.Lights3D.Directional) > 0 {
		dir := ed.Lights3D.Directional[0].Direction
		if dir.LenSq() > 1e-12 {
			lightDir = dir.Norm()
		}
	} else if built != nil {
		for _, l := range built.Lights {
			if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
				continue
			}
			if l.Doc.Kind == "directional" {
				dir := l.Node.WorldMatrix().TransformDir(math3d.Vec3{Z: -1})
				if dir.LenSq() > 1e-12 {
					lightDir = dir.Norm()
				}
				if l.Doc.Shadow.Cascades > 0 && l.Doc.Shadow.Cascades <= render3d.MaxCascades {
					cfg.CascadeCount = l.Doc.Shadow.Cascades
				}
				if l.Doc.Shadow.MaxDistance > 0 {
					cfg.MaxShadowDistance = l.Doc.Shadow.MaxDistance
				}
				break
			}
		}
	}
	csm = render3d.FitCascadesFromCamera(cam, lightDir, cfg)
	return lightDir, csm
}

func (d *viewport3DDiagRenderer) render(
	ed *Editor,
	enc renderPassEncoder,
	built *scenemodel.Built,
	gen uint64,
	cam *scene3d.Camera,
	w, h int,
	mode Shading3D,
) error {
	return d.renderToTarget(ed, enc, built, gen, cam, w, h, mode, nil, nil)
}

func (d *viewport3DDiagRenderer) renderToTarget(
	ed *Editor,
	enc renderPassEncoder,
	built *scenemodel.Built,
	gen uint64,
	cam *scene3d.Camera,
	w, h int,
	mode Shading3D,
	colorTex *gpu.Texture,
	depthTex *gpu.Texture,
) error {
	d.advanceRetirement()
	if err := d.syncScene(built, gen, ed.terrainDiagRev); err != nil {
		return err
	}

	// Collect visible meshes across drawables and terrains, then upload per-draw model uniforms.
	visible := make([]*diagGPUMesh, 0, len(d.drawableMeshes)+len(d.terrainMeshes))
	collectVisible := func(list []diagGPUMesh) {
		for i := range list {
			gm := &list[i]
			if gm.node != nil && (!gm.node.EffectiveVisible() || !gm.node.EffectiveEnabled()) {
				continue
			}
			if gm.objectID != "" && ed.hidden[gm.objectID] {
				continue
			}
			visible = append(visible, gm)
		}
	}
	collectVisible(d.drawableMeshes)
	collectVisible(d.terrainMeshes)

	if err := d.ensureModelBuffer(len(visible)); err != nil {
		return err
	}

	// Upload camera + CSM + texel density uniform.
	lightDir, csm := diagLightDirAndCSM(ed, built, cam)
	texelTarget := ed.LightmapTexelTarget3D
	if !finite32(texelTarget) || texelTarget <= 0 {
		texelTarget = DefaultLightmapTexelTarget3D
	}
	var camData [diagCameraUniformLen]byte
	putMat4 := func(dst []byte, m math3d.Mat4) {
		for i, v := range m {
			binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
		}
	}
	putF32 := func(dst []byte, v float32) {
		if !finite32(v) {
			v = 0
		}
		binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
	}
	view := cam.ViewMatrix()
	vp := cam.ProjMatrix().Mul(view)
	putMat4(camData[0:64], vp)
	putMat4(camData[64:128], view)
	putF32(camData[128:132], lightDir.X)
	putF32(camData[132:136], lightDir.Y)
	putF32(camData[136:140], lightDir.Z)
	putF32(camData[140:144], texelTarget)
	count := min(max(csm.CascadeCount, 1), render3d.MaxCascades)
	for i := range render3d.MaxCascades {
		src := min(i, count-1)
		putF32(camData[144+i*4:148+i*4], csm.Cascades[src].Far)
		putF32(camData[160+i*4:164+i*4], csm.Cascades[src].Near)
	}
	putF32(camData[176:180], float32(count))
	putF32(camData[180:184], csm.Config.CascadeBlendRange)
	putF32(camData[184:188], csm.MaxShadowDistance)
	linearOut := float32(0)
	if d.isSRGB {
		linearOut = 1
	}
	putF32(camData[188:192], linearOut)
	d.dev.WriteBuffer(d.camBuf, 0, camData[:])

	mirrored := make([]bool, len(visible))
	if len(visible) > 0 {
		modelBytes := make([]byte, len(visible)*int(d.modelStride))
		for slot, gm := range visible {
			world := math3d.Mat4Identity()
			if gm.node != nil {
				world = gm.node.WorldMatrix()
			}
			mirrored[slot] = mat4Det3x3(world) < 0
			nmat := world
			if inv, ok := world.Inverse(); ok {
				nmat = inv.Transpose()
			}
			base := slot * int(d.modelStride)
			putMat4(modelBytes[base:base+64], world)
			putMat4(modelBytes[base+64:base+128], nmat)
		}
		d.dev.WriteBuffer(d.modelBuf, 0, modelBytes)
	}

	drawList := func(pass *gpu.RenderPass, backPipe, frontPipe, doublePipe *gpu.Pipeline) {
		var curPipe *gpu.Pipeline
		pass.SetBindGroup(0, d.camGroup)
		for slot, gm := range visible {
			pipe := backPipe
			if gm.doubleSided {
				pipe = doublePipe
			} else if mirrored[slot] {
				pipe = frontPipe
			}
			if pipe != curPipe {
				pass.SetPipeline(pipe)
				curPipe = pipe
			}
			pass.SetBindGroup(1, d.modelGroup, uint32(slot)*d.modelStride)
			pass.SetVertexBuffer(0, gm.vb, 0)
			if gm.ib != nil && gm.indexCount > 0 {
				pass.SetIndexBuffer(gm.ib, gm.indexFormat, 0)
				pass.DrawIndexed(gm.indexCount, 0, 0)
			} else if gm.vertexCount > 0 {
				pass.Draw(gm.vertexCount, 0)
			}
		}
	}

	if mode == Shading3DOverdraw {
		if w <= 0 || h <= 0 {
			return nil
		}
		if err := d.ensureOverdrawTarget(w, h); err != nil {
			return err
		}
		// Pass 1: additive fragment count accumulation into offscreen RGBA8 target.
		accPass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "editor.viewport3d.diag.overdraw.accum",
			ColorAttachments: []gpu.ColorAttachment{{Texture: d.overdrawRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Transparent}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: d.overdrawRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		drawList(accPass, d.overdrawAccumBack, d.overdrawAccumFront, d.overdrawAccumDouble)
		accPass.End()

		// Pass 2: fullscreen heatmap palette resolve onto the target surface.
		resPass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "editor.viewport3d.diag.overdraw.resolve",
			ColorAttachments: []gpu.ColorAttachment{{Texture: colorTex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: ed.background3D()}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: depthTex, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		resPass.SetPipeline(d.resolvePipeline)
		resPass.SetBindGroup(0, d.resolveGroup)
		resPass.Draw(3, 0)
		resPass.End()
		return nil
	}

	var backPipe, frontPipe, doublePipe *gpu.Pipeline
	var passLabel string
	switch mode {
	case Shading3DUVChecker:
		backPipe, frontPipe, doublePipe = d.uvCheckerBack, d.uvCheckerFront, d.uvCheckerDouble
		passLabel = "editor.viewport3d.diag.uvchecker"
	case Shading3DLightmapTexelDensity:
		backPipe, frontPipe, doublePipe = d.texelDensityBack, d.texelDensityFront, d.texelDensityDouble
		passLabel = "editor.viewport3d.diag.texeldensity"
	case Shading3DCSMCascades:
		backPipe, frontPipe, doublePipe = d.csmCascadesBack, d.csmCascadesFront, d.csmCascadesDouble
		passLabel = "editor.viewport3d.diag.csm"
	default:
		return nil
	}

	bg := ed.background3D()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            passLabel,
		ColorAttachments: []gpu.ColorAttachment{{Texture: colorTex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: bg}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: depthTex, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	drawList(pass, backPipe, frontPipe, doublePipe)
	pass.End()
	return nil
}

func mat4Det3x3(m math3d.Mat4) float32 {
	return m[0]*(m[5]*m[10]-m[6]*m[9]) -
		m[4]*(m[1]*m[10]-m[2]*m[9]) +
		m[8]*(m[1]*m[6]-m[2]*m[5])
}

func (d *viewport3DDiagRenderer) close() error {
	if d == nil {
		return nil
	}
	var err error
	closeOne := func(c io.Closer) {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	for _, c := range d.readyToClose {
		closeOne(c)
	}
	d.readyToClose = nil
	for _, c := range d.pendingRetire {
		closeOne(c)
	}
	d.pendingRetire = nil
	for i := range d.drawableMeshes {
		closeOne(d.drawableMeshes[i].vb)
		closeOne(d.drawableMeshes[i].ib)
	}
	d.drawableMeshes = nil
	for i := range d.terrainMeshes {
		closeOne(d.terrainMeshes[i].vb)
		closeOne(d.terrainMeshes[i].ib)
	}
	d.terrainMeshes = nil
	d.sceneSynced = false
	closeOne(d.resolveGroup)
	d.resolveGroup = nil
	closeOne(d.overdrawRT)
	d.overdrawRT, d.overdrawRTW, d.overdrawRTH = nil, 0, 0
	closeOne(d.resolvePipeline)
	d.resolvePipeline = nil
	closeOne(d.resolveSampler)
	d.resolveSampler = nil
	closeOne(d.resolveLayout)
	d.resolveLayout = nil
	closeOne(d.overdrawAccumBack)
	d.overdrawAccumBack = nil
	closeOne(d.overdrawAccumFront)
	d.overdrawAccumFront = nil
	closeOne(d.overdrawAccumDouble)
	d.overdrawAccumDouble = nil
	closeOne(d.uvCheckerBack)
	d.uvCheckerBack = nil
	closeOne(d.uvCheckerFront)
	d.uvCheckerFront = nil
	closeOne(d.uvCheckerDouble)
	d.uvCheckerDouble = nil
	closeOne(d.texelDensityBack)
	d.texelDensityBack = nil
	closeOne(d.texelDensityFront)
	d.texelDensityFront = nil
	closeOne(d.texelDensityDouble)
	d.texelDensityDouble = nil
	closeOne(d.csmCascadesBack)
	d.csmCascadesBack = nil
	closeOne(d.csmCascadesFront)
	d.csmCascadesFront = nil
	closeOne(d.csmCascadesDouble)
	d.csmCascadesDouble = nil
	closeOne(d.modelGroup)
	d.modelGroup = nil
	closeOne(d.modelBuf)
	d.modelBuf, d.modelCap = nil, 0
	closeOne(d.camGroup)
	d.camGroup = nil
	closeOne(d.camBuf)
	d.camBuf = nil
	closeOne(d.modelLayout)
	d.modelLayout = nil
	closeOne(d.camLayout)
	d.camLayout = nil
	return err
}
