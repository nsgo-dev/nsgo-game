package scenemodel

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	outlineUniformSize         = 64
	outlineViewportUniformSize = 64
	// mirroredPipelineGroupsMask has bit g set for every odd pipeline group (bit 3 / mirroredPipeline set in PipelineID).
	mirroredPipelineGroupsMask uint16 = 0xAAAA
)

const outlinePreludeWGSL = render3d.CameraWGSL +
	render3d.FogWGSL + "\n" +
	render3d.FogCameraWGSL + "\n" + `
fn linear_to_srgb_channel(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return 12.92 * x;
	}
	return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}

fn linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		linear_to_srgb_channel(rgb.x),
		linear_to_srgb_channel(rgb.y),
		linear_to_srgb_channel(rgb.z),
	);
}

fn visibility_dither_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = vec2<u32>(u32(max(floor(frag_xy.x), 0.0)), u32(max(floor(frag_xy.y), 0.0)));
	let x = p.x & 3u;
	let y = p.y & 3u;
	var row = vec4<f32>(0.0, 8.0, 2.0, 10.0);
	if (y == 1u) {
		row = vec4<f32>(12.0, 4.0, 14.0, 6.0);
	} else if (y == 2u) {
		row = vec4<f32>(3.0, 11.0, 1.0, 9.0);
	} else if (y == 3u) {
		row = vec4<f32>(15.0, 7.0, 13.0, 5.0);
	}
	var b: f32 = row.x;
	if (x == 1u) {
		b = row.y;
	} else if (x == 2u) {
		b = row.z;
	} else if (x == 3u) {
		b = row.w;
	}
	return (b + 0.5) / 16.0;
}

fn visibility_dither_discard(vis_dissolve: u32, vis_y: u32, frag_xy: vec2<f32>) -> bool {
	if (vis_dissolve == 0u) {
		return false;
	}
	let threshold = visibility_dither_threshold(frag_xy);
	if ((vis_y & 0x80000000u) != 0u) {
		return threshold < 1.0 - f32(65535u - vis_dissolve) / 65535.0;
	}
	let vis_fade = 1.0 - f32(vis_dissolve) / 65535.0;
	return vis_fade <= threshold;
}

fn alpha_hash_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}
` + sceneTonemapWGSL + `
struct SceneEnvUniform {
	params: vec4<f32>,   // x=exposure, y=tonemap_op, z=has_dir_shadow, w=has_point_shadow
	extra: vec4<f32>,    // x=has_spot_shadow, y=ShadingDepth near, z=ShadingDepth far, w=0
	viewport: vec4<f32>, // x=inv_viewport_w, y=inv_viewport_h, z=0, w=0
}

struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
}

struct OutlineUniform {
	color: vec4<f32>,
	params: vec4<f32>, // x=width, y=is_screen (>0.5 means screen pixels, else world units), z=vertex width weights (>0.5), w=width map (>0.5)
	width_channel: vec4<f32>, // one-hot channel of width_tex that scales the width
	lighting: vec4<f32>, // x=outline_lighting_mix in [0, 1]
}

struct OutlineViewportUniform {
	viewport: vec4<f32>, // xy=viewport_width, viewport_height, z=screen outline pixel scale, w=0
	to_light: vec4<f32>, // xyz=unit vector toward key directional light, w=has_dir (>0.5)
	dir_color: vec4<f32>, // xyz=key directional linear radiance
	ambient: vec4<f32>, // xyz=ambient linear radiance
}

@group(1) @binding(0) var<uniform> fog: Fog;
@group(1) @binding(1) var<uniform> scene_env: SceneEnvUniform;
@group(1) @binding(2) var<uniform> outline_vp: OutlineViewportUniform;
@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
@group(3) @binding(0) var<uniform> outline_mat: OutlineUniform;
@group(3) @binding(1) var base_tex: texture_2d<f32>;
@group(3) @binding(2) var base_samp: sampler;
@group(3) @binding(3) var width_tex: texture_2d<f32>;
@group(3) @binding(4) var width_samp: sampler;

struct OutlineVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct OutlineVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) local_pos: vec3<f32>,
	@location(3) local_normal: vec3<f32>,
	@location(4) width_scale: f32,
	@location(5) world_normal: vec3<f32>,
}

// outline_depth_push is how far the hull moves away from the camera, in outline widths: pixels at the vertex depth for a screen outline, world units for a world one.
const outline_depth_push: f32 = 2.0;

` + uvTransformWGSL + `
@vertex
fn vs_outline(in: OutlineVertexIn) -> OutlineVertexOut {
	var out: OutlineVertexOut;
	let world_pos = (pbr_draw.model * vec4<f32>(in.pos, 1.0)).xyz;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	let raw_n = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	let n_len = length(raw_n);
	var world_n = vec3<f32>(0.0, 0.0, 0.0);
	if (n_len > 0.00001) {
		world_n = raw_n / n_len;
	}
	// Outline meshes of materials with vertex width weights carry each weight as the length of the vertex's normal (smoothOutlineMesh).
	var width_scale = 1.0;
	if (outline_mat.params.z > 0.5) {
		width_scale = min(length(in.normal), 1.0);
	}
	let width_texel = textureSampleLevel(width_tex, width_samp, out.uv, 0.0);
	if (outline_mat.params.w > 0.5) {
		width_scale = width_scale * clamp(dot(width_texel, outline_mat.width_channel), 0.0, 1.0);
	}
	out.width_scale = width_scale;
	out.world_normal = world_n;
	let width = outline_mat.params.x * width_scale;
	// The hull is pushed away from the camera along the view ray by outline_depth_push outline widths, so the back faces of small folds and bumps on a smooth surface, which the extrusion would otherwise slide out from behind the front faces as short dashes, stay hidden; a silhouette has the background or a farther surface behind it and keeps its line.
	var away = camera.eye.xyz - world_pos;
	if (camera.eye.w < 0.5) {
		away = camera.eye.xyz;
	}
	let away_len = length(away);
	var push_dir = vec3<f32>(0.0, 0.0, 0.0);
	if (away_len > 0.00001) {
		push_dir = -away / away_len;
	}
	if (outline_mat.params.y > 0.5) {
		let base_clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
		let vp_w = outline_vp.viewport.x;
		let vp_h = outline_vp.viewport.y;
		let px_width = width * outline_vp.viewport.z;
		var pushed = world_pos;
		let proj_y = abs(camera.proj[1][1]);
		if (vp_h > 0.0 && proj_y > 0.00001) {
			// One pixel at the vertex's depth spans 2 * w / (viewport height * proj[1][1]) world units, for perspective and orthographic cameras alike.
			pushed = world_pos + push_dir * (outline_depth_push * px_width * 2.0 * base_clip.w / (vp_h * proj_y));
		}
		let pushed_clip = camera.view_proj * vec4<f32>(pushed, 1.0);
		let clip_n = (camera.view_proj * vec4<f32>(world_n, 0.0)).xy;
		var offset = vec2<f32>(0.0, 0.0);
		if (vp_w > 0.0 && vp_h > 0.0) {
			let screen_n = vec2<f32>(clip_n.x * vp_w, clip_n.y * vp_h);
			let sn_len = length(screen_n);
			if (sn_len > 0.00001) {
				let dir = screen_n / sn_len;
				offset = vec2<f32>(dir.x * (2.0 / vp_w), dir.y * (2.0 / vp_h)) * (px_width * pushed_clip.w);
			}
		}
		out.clip = vec4<f32>(pushed_clip.xy + offset, pushed_clip.z, pushed_clip.w);
		out.world_pos = world_pos;
	} else {
		let extruded = world_pos + world_n * width + push_dir * (outline_depth_push * width);
		out.clip = camera.view_proj * vec4<f32>(extruded, 1.0);
		out.world_pos = extruded;
	}
	return out;
}
` + triplanarWeightsWGSL

const outlineFragmentHeadWGSL = `
@fragment
fn fs_outline(in: OutlineVertexOut) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout, alpha-hash or dither discard.
	var texel: vec4<f32>;
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let tw = triplanar_weights(in.local_normal, 4.0);
		let scale = pbr_draw.uv_transform.xy;
		let offset = pbr_draw.uv_transform.zw;
		let uv_x = vec2<f32>(in.local_pos.z, -in.local_pos.y) * scale + offset;
		let uv_y = vec2<f32>(in.local_pos.x, in.local_pos.z) * scale + offset;
		let uv_z = vec2<f32>(in.local_pos.x, -in.local_pos.y) * scale + offset;
		texel = textureSample(base_tex, base_samp, uv_x) * tw.x
			+ textureSample(base_tex, base_samp, uv_y) * tw.y
			+ textureSample(base_tex, base_samp, uv_z) * tw.z;
	} else {
		texel = textureSample(base_tex, base_samp, in.uv);
	}
	// A triangle whose width is 0 at every corner lies on the surface it outlines: draw nothing there rather than depth-fight it.
	if (in.width_scale <= 0.0) {
		discard;
	}
	let alpha = pbr_draw.base_color.a * texel.a;
	if (pbr_draw.pbr_params.z > 0.0 && alpha < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && alpha <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
`

const (
	outlineLitColorWGSL = `	var outline_rgb = outline_mat.color.rgb;
	if (outline_mat.lighting.x > 0.0) {
		var ol = outline_vp.ambient.xyz;
		if (outline_vp.to_light.w > 0.5) {
			let wn_len = length(in.world_normal);
			var wn = vec3<f32>(0.0, 1.0, 0.0);
			if (wn_len > 0.00001) {
				wn = in.world_normal / wn_len;
			}
			ol = ol + outline_vp.dir_color.xyz * clamp(dot(wn, outline_vp.to_light.xyz), 0.0, 1.0);
		}
		outline_rgb = outline_rgb * mix(vec3<f32>(1.0, 1.0, 1.0), ol, outline_mat.lighting.x);
	}
`
	outlineLitWGSL = outlinePreludeWGSL + outlineFragmentHeadWGSL + outlineLitColorWGSL + `	let fogged = apply_fog(outline_rgb, fog_camera_pos(in.world_pos), in.world_pos, fog);
	let display = scene_tonemap_srgb(fogged, scene_env.params.x, scene_env.params.y);
	return vec4<f32>(display, 1.0);
}
`
	outlineLinearWGSL = outlinePreludeWGSL + outlineFragmentHeadWGSL + outlineLitColorWGSL + `	let fogged = apply_fog(outline_rgb, fog_camera_pos(in.world_pos), in.world_pos, fog);
	return vec4<f32>(fogged, 1.0);
}
`
	outlineUnlitWGSL = outlinePreludeWGSL + outlineFragmentHeadWGSL + `	return vec4<f32>(linear_to_srgb(outline_mat.color.rgb), 1.0);
}
`
)

func sanitizeOutlineChannel(v float32) float32 {
	if !isFinite32(v) || v < 0 {
		return 0
	}
	return v
}

func sanitizeOutlineAlpha(v float32) float32 {
	if !isFinite32(v) || v <= 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func encodeOutlineUniform(dst []byte, m *Material) []byte {
	put := func(off int, v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	var isScreen float32
	if m.OutlineScreen {
		isScreen = 1
	}
	put(0, sanitizeOutlineChannel(m.OutlineColor.X))
	put(4, sanitizeOutlineChannel(m.OutlineColor.Y))
	put(8, sanitizeOutlineChannel(m.OutlineColor.Z))
	put(12, sanitizeOutlineAlpha(m.OutlineColor.W))
	put(16, sanitizeOutlineChannel(m.OutlineWidth))
	put(20, isScreen)
	src := m.OutlineWidthSource
	var vertexWeights, widthMap float32
	if src.VertexChannel != ColorChannelNone {
		vertexWeights = 1
	}
	if src.Texture != nil {
		widthMap = 1
	}
	put(24, vertexWeights)
	put(28, widthMap)
	mask := outlineWidthMapChannel(src)
	for i := range 4 {
		var v float32
		if i == int(mask)-1 {
			v = 1
		}
		put(32+4*i, v)
	}
	put(48, toonUnit(m.Toon.OutlineLightingMix))
	put(52, 0)
	put(56, 0)
	put(60, 0)
	return dst[:outlineUniformSize]
}

// outlineWidthMapChannel returns the channel of src.Texture that scales the width, red when src names none, or ColorChannelNone without a texture.
func outlineWidthMapChannel(src OutlineWidthSource) ColorChannel {
	if src.Texture == nil {
		return ColorChannelNone
	}
	if src.TextureChannel < ColorChannelR || src.TextureChannel > ColorChannelA {
		return ColorChannelR
	}
	return src.TextureChannel
}

// outlineVertexWeights returns the outline width weight of each of n vertices, ch of colors clamped to [0, 1], or nil when ch is ColorChannelNone or colors does not hold one color per vertex.
func outlineVertexWeights(colors []math3d.Vec4, ch ColorChannel, n int) []float32 {
	if ch < ColorChannelR || ch > ColorChannelA || n == 0 || len(colors) != n {
		return nil
	}
	w := make([]float32, n)
	for i, c := range colors {
		v := [4]float32{c.X, c.Y, c.Z, c.W}[ch-1]
		if !isFinite32(v) || v < 0 {
			v = 0
		} else if v > 1 {
			v = 1
		}
		w[i] = v
	}
	return w
}

// smoothOutlineNormalsInto computes welded outline normals for m into dst
// (growing dst if needed) without copying Positions, UVs, or Indices, scaling
// each normal to the length of its vertex's weight when weights holds one per
// vertex; the outline vertex stage reads that length back as the width scale.
func smoothOutlineNormalsInto(dst []math3d.Vec3, m render3d.Mesh, weights []float32) ([]math3d.Vec3, error) {
	out, err := render3d.SmoothOutlineNormalsInto(dst, m)
	if err != nil {
		return nil, err
	}
	if len(weights) == len(out) {
		for i, n := range out {
			if l := n.Len(); l > 0 {
				out[i] = n.Scale(weights[i] / l)
			}
		}
	}
	return out, nil
}

// smoothOutlineMesh returns a shallow copy of m whose Normals slice is newly
// allocated with render3d.SmoothOutlineNormalsInto's welded normals, each
// scaled to the length of its vertex's weight when weights holds one per
// vertex; the outline vertex stage reads that length back as the width scale.
// Positions, UVs, and Indices share m's read-only slices without copying.
func smoothOutlineMesh(m render3d.Mesh, weights []float32) (render3d.Mesh, error) {
	normals, err := smoothOutlineNormalsInto(nil, m, weights)
	if err != nil {
		return render3d.Mesh{}, err
	}
	m.Normals = normals
	return m, nil
}

// encodeOutlineViewport fills the outline viewport uniform scratch with the target size in pixels, the screen outline pixel scale, and the scene's key directional + ambient lighting for outlineLightingMixFactor.
func (r *Renderer) encodeOutlineViewport(lights render3d.LightRig) {
	vpW, vpH := r.effectiveViewport()
	put := func(off int, v float32) {
		binary.LittleEndian.PutUint32(r.outlineViewportScratch[off:], math.Float32bits(v))
	}
	put(0, vpW)
	put(4, vpH)
	put(8, outlinePixelScale(r.opts.OutlinePixelScale))
	put(12, 0)
	var toLight, dirCol math3d.Vec3
	var hasDir float32
	if len(lights.Directional) > 0 {
		dl := lights.Directional[0]
		if l := dl.Direction.Len(); l > 1e-6 && isFinite32(l) {
			toLight = dl.Direction.Scale(-1 / l)
			dirCol = dl.Color.Scale(max(dl.Intensity, 0))
			hasDir = 1
		}
	}
	amb := lights.Ambient.Color.Scale(max(lights.Ambient.Intensity, 0))
	put(16, toLight.X)
	put(20, toLight.Y)
	put(24, toLight.Z)
	put(28, hasDir)
	put(32, max(dirCol.X, 0))
	put(36, max(dirCol.Y, 0))
	put(40, max(dirCol.Z, 0))
	put(44, 0)
	put(48, max(amb.X, 0))
	put(52, max(amb.Y, 0))
	put(56, max(amb.Z, 0))
	put(60, 0)
}

// outlinePixelScale resolves RendererOptions.OutlinePixelScale: a non-positive or non-finite scale is 1.
func outlinePixelScale(s float32) float32 {
	if !isFinite32(s) || s <= 0 {
		return 1
	}
	return s
}

func (r *Renderer) writeOutlineViewport(lights render3d.LightRig) {
	if r.outlineViewportBuf == nil {
		return
	}
	r.encodeOutlineViewport(lights)
	if r.outlineViewportWritten && r.outlineViewportScratch == r.outlineViewportUploaded {
		return
	}
	r.outlineViewportUploaded = r.outlineViewportScratch
	r.outlineViewportWritten = true
	r.dev.WriteBuffer(r.outlineViewportBuf, 0, r.outlineViewportScratch[:])
}

// ensureOutlineLayouts creates the shared outline bind group layouts, viewport uniform buffer and scene-environment bind group once, the first time an outlined material is registered.
func (r *Renderer) ensureOutlineLayouts() error {
	dev, label := r.dev, r.label
	var err error
	if r.outlineEnvLayout == nil {
		if r.outlineEnvLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: label + ".outline.env",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 2, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			},
		}); err != nil {
			return fmt.Errorf("scenemodel: outline env layout: %w", err)
		}
	}
	if r.outlineViewportBuf == nil {
		r.encodeOutlineViewport(render3d.LightRig{})
		if r.outlineViewportBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    label + ".outline.viewport",
			Size:     outlineViewportUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     r.outlineViewportScratch[:],
			Retained: r.opts.Retained,
		}); err != nil {
			return fmt.Errorf("scenemodel: outline viewport buffer: %w", err)
		}
	}
	if r.outlineEnvGroup == nil {
		if r.outlineEnvGroup, err = dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  label + ".outline.env",
			Layout: r.outlineEnvLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: r.fogBuf, Size: render3d.FogUniformSize},
				{Binding: 1, Buffer: r.envBuf, Size: sceneEnvUniformSize},
				{Binding: 2, Buffer: r.outlineViewportBuf, Size: outlineViewportUniformSize},
			},
		}); err != nil {
			return fmt.Errorf("scenemodel: outline env bind group: %w", err)
		}
	}
	if r.outlineMatLayout == nil {
		if r.outlineMatLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: label + ".outline.mat",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 3, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageVertex, Type: gpu.BindingSampler},
			},
		}); err != nil {
			return fmt.Errorf("scenemodel: outline material layout: %w", err)
		}
	}
	return nil
}

// ensureOutlinePipelines creates the inverted-hull outline pipeline(s) for shading s, creating the mirrored clockwise-front-face variant too when mirrored is true. Auxiliary AOV shadings do not draw outlines, though layouts are still created so switching back to lit or unlit shading builds the pipelines lazily.
func (r *Renderer) ensureOutlinePipelines(s Shading, mirrored bool) error {
	if err := r.ensureOutlineLayouts(); err != nil {
		return err
	}
	if s.auxiliary() {
		return nil
	}
	wantMirrored := mirrored || (r.pipeGroups|r.coloredPipeGroups)&mirroredPipelineGroupsMask != 0
	if r.outlinePipes[s][0] != nil && (!wantMirrored || r.outlinePipes[s][1] != nil) {
		return nil
	}
	src, suffix := outlineLitWGSL, ""
	if r.opts.LinearOutput && s == ShadingLit {
		src, suffix = outlineLinearWGSL, ".linear"
	} else if s == ShadingUnlit {
		src, suffix = outlineUnlitWGSL, ".unlit"
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s outline shader: %w", s, err)
	}
	colorFormat := r.opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = r.dev.SurfaceFormat()
	}
	depthFormat := r.opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := []*gpu.BindGroupLayout{
		r.cam.Layout(),
		r.outlineEnvLayout,
		r.drawLayout,
		r.outlineMatLayout,
	}
	for variant := range 2 {
		if variant == 1 && !wantMirrored {
			continue
		}
		if r.outlinePipes[s][variant] != nil {
			continue
		}
		frontFace := gpu.FrontCCW
		varSuffix := ""
		if variant == 1 {
			frontFace = gpu.FrontCW
			varSuffix = ".mirrored"
		}
		desc := gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.outline.pipeline%s%s", r.label, suffix, varSuffix),
			Layouts:       layouts,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_outline"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_outline"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: gpu.CullFront},
			DepthStencil:  &gpu.DepthStencilState{Format: depthFormat, DepthWrite: true, DepthCompare: gpu.CompareLessEqual},
			Targets:       []gpu.ColorTargetState{{Format: colorFormat, WriteMask: gpu.ColorWriteAll}},
			SampleCount:   r.opts.SampleCount,
			Retained:      r.opts.Retained,
		}
		pipe, err := r.dev.CreatePipeline(nil, desc)
		if err != nil {
			return fmt.Errorf("scenemodel: %s outline pipeline%s: %w", s, varSuffix, err)
		}
		r.clip.recordDesc(pipe, desc)
		r.outlinePipes[s][variant] = pipe
	}
	return nil
}

func (r *Renderer) capturedOutlineDraw(rd render3d.ResolvedDraw) render3d.CapturedDraw {
	objName := fmt.Sprintf("object_%d", rd.ID)
	matName := fmt.Sprintf("material#%d", rd.MaterialID)
	if pr := r.partRecordFor(rd.ID); pr != nil {
		if pr.drawable != nil && pr.drawable.Object != "" {
			objName = pr.drawable.Object
		}
		if pr.part != nil && pr.part.Material.BaseColorTexture != nil && pr.part.Material.BaseColorTexture.Name != "" {
			matName = pr.part.Material.BaseColorTexture.Name
		}
	}
	return render3d.CapturedDraw{
		ObjectID:      rd.ID,
		ObjectName:    objName,
		Mesh:          fmt.Sprintf("outline_mesh#%d", rd.MeshID),
		Material:      matName,
		Shader:        "outline",
		PipelineKey:   fmt.Sprintf("outline:pipe#%d", rd.PipelineID&mirroredPipeline),
		BlendState:    "opaque",
		DepthState:    "less_equal/write",
		InstanceCount: 1,
		Triangles:     uint64(rd.Triangles),
		Vertices:      uint64(rd.Vertices),
	}
}

// drawOutlines records the inverted-hull outline pass for every planned opaque, cutout or alpha-hashed part whose material defines an outline, honoring frustum, occlusion, visibility-range and LOD choices from r.plan.Opaque. Auxiliary AOV passes skip outlines.
func (r *Renderer) drawOutlines(pass *gpu.RenderPass) {
	if r.opts.DisableOutlines || r.shading.auxiliary() || len(r.plan.Opaque) == 0 || r.outlineEnvGroup == nil || r.outlinePipes[r.shading][0] == nil {
		return
	}
	fc := r.activeCapture()
	boundCommon := false
	var lastPipe *gpu.Pipeline
	for _, rd := range r.plan.Opaque {
		if rd.PipelineID == fogVolumePipelineID {
			continue
		}
		pr := r.partRecordFor(rd.ID)
		if pr == nil || !pr.hasOutline || pr.part == nil {
			continue
		}
		if int(rd.MaterialID) >= len(r.materials) || int(rd.MeshID) >= len(r.meshes) {
			continue
		}
		mat := r.materials[rd.MaterialID]
		mesh := r.meshes[rd.MeshID]
		gpuSkinned := pr.gpuSkinned(rd.LODIndex)
		if mat == nil || mat.outlineGroup == nil || mat.group == nil || (!gpuSkinned && (mesh == nil || mesh.outlineGPU == nil)) {
			continue
		}
		pipeIdx := 0
		if rd.PipelineID&mirroredPipeline != 0 {
			pipeIdx = 1
		}
		pipe := r.outlinePipes[r.shading][pipeIdx]
		if pipe == nil {
			continue
		}
		pd := r.partDrawFor(pr, rd)
		var skinMesh *gpuSkinMesh
		drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe)
		if gpuSkinned {
			level := rd.LODIndex
			if pr.part.lodGate != nil {
				// The part's one mesh is drawn, whatever level that is.
				level = 0
			}
			skinMesh = pr.skin.outlineMeshFor(level)
			drawPipe, drawBG = r.skinnedPassDraw(pr, pd, rd, pipe)
			if skinMesh == nil {
				continue
			}
		}
		if drawPipe == nil || drawBG == nil {
			continue
		}
		if fc != nil && !fc.RecordDraw(r.capturedOutlineDraw(rd)) {
			continue
		}
		if !boundCommon {
			pass.PushDebugGroup("render3d.outline")
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			pass.SetBindGroup(render3d.LightGroup, r.outlineEnvGroup)
			boundCommon = true
		}
		if drawPipe != lastPipe {
			pass.SetPipeline(drawPipe)
			lastPipe = drawPipe
		}
		pass.SetBindGroup(BaseColorGroup, mat.outlineGroup)
		if skinMesh != nil {
			pr.skin.bindDraw(pass, render3d.PBRDrawGroup, drawBG)
			skinMesh.Draw(pass)
			continue
		}
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
		mesh.outlineGPU.Draw(pass)
	}
	if boundCommon {
		pass.PopDebugGroup()
	}
}
