package scenemodel

import (
	"errors"
	"fmt"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ssrClearNormalRoughness clears the view-space normal+roughness target to encoded view normal (0, 0, 1) and roughness 1.0 so pixels not written by any opaque surface (such as the sky or transparent-only regions) never reflect.
var ssrClearNormalRoughness = core.RGBA(0x8080ff, 1)

var ssrNormalRoughnessWGSL = render3d.CameraWGSL + render3d.DepthLayerWGSL + `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
	draw_ext: vec4<f32>,
}

@group(1) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;
@group(3) @binding(0) var rough_tex: texture_2d<f32>;
@group(3) @binding(1) var rough_samp: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) local_pos: vec3<f32>,
	@location(3) local_normal: vec3<f32>,
}

` + triplanarWeightsWGSL + baseColorSampleWGSL + `
fn ssr_visibility_dither_threshold(frag_xy: vec2<f32>) -> f32 {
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

fn ssr_visibility_dither_discard(vis_dissolve: u32, vis_y: u32, frag_xy: vec2<f32>) -> bool {
	if (vis_dissolve == 0u) {
		return false;
	}
	let threshold = ssr_visibility_dither_threshold(frag_xy);
	if ((vis_y & 0x80000000u) != 0u) {
		return threshold < 1.0 - f32(65535u - vis_dissolve) / 65535.0;
	}
	let vis_fade = 1.0 - f32(vis_dissolve) / 65535.0;
	return vis_fade <= threshold;
}

fn ssr_alpha_hash_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

` + uvTransformWGSL + `
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}

@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample both textures in uniform control flow before any cutout, alpha-hash or dither discard.
	let base_texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	var rough_texel: vec4<f32>;
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let tw = triplanar_weights(in.local_normal, 4.0);
		let scale = pbr_draw.uv_transform.xy;
		let offset = pbr_draw.uv_transform.zw;
		let uv_x = vec2<f32>(in.local_pos.z, -in.local_pos.y) * scale + offset;
		let uv_y = vec2<f32>(in.local_pos.x, in.local_pos.z) * scale + offset;
		let uv_z = vec2<f32>(in.local_pos.x, -in.local_pos.y) * scale + offset;
		rough_texel = textureSample(rough_tex, rough_samp, uv_x) * tw.x
			+ textureSample(rough_tex, rough_samp, uv_y) * tw.y
			+ textureSample(rough_tex, rough_samp, uv_z) * tw.z;
	} else {
		rough_texel = textureSample(rough_tex, rough_samp, in.uv);
	}
	let base_a = pbr_draw.base_color.a * base_texel.a;
	if (pbr_draw.pbr_params.z > 0.0 && base_a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base_a <= ssr_alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && ssr_visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	var n = in.world_normal;
	if (dot(n, n) > 1e-10) {
		n = normalize(n);
	} else {
		n = vec3<f32>(0.0, 1.0, 0.0);
	}
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	var vn = (camera.view * vec4<f32>(n, 0.0)).xyz;
	if (dot(vn, vn) > 1e-10) {
		vn = normalize(vn);
	} else {
		vn = vec3<f32>(0.0, 0.0, 1.0);
	}
	let enc_n = clamp(vn * 0.5 + vec3<f32>(0.5, 0.5, 0.5), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	let roughness = clamp(pbr_draw.pbr_params.y * rough_texel.g, 0.0, 1.0);
	return vec4<f32>(enc_n, roughness);
}
`

const ssrBlitWGSL = `
@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var src_samp: sampler;

struct BlitVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_blit(@builtin(vertex_index) vid: u32) -> BlitVertexOut {
	let x = f32((vid << 1u) & 2u);
	let y = f32(vid & 2u);
	var out: BlitVertexOut;
	out.pos = vec4<f32>(x * 2.0 - 1.0, 1.0 - y * 2.0, 0.0, 1.0);
	out.uv = vec2<f32>(x, y);
	return out;
}

@fragment
fn fs_blit(in: BlitVertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
}
`

type ssrShaderModuleCache struct {
	once sync.Once
	mod  *gpu.ShaderModule
	err  error
}

var (
	ssrNormalShaderCache ssrShaderModuleCache
	ssrBlitShaderCache   ssrShaderModuleCache
)

func getSSRNormalRoughnessShader() (*gpu.ShaderModule, error) {
	ssrNormalShaderCache.once.Do(func() {
		m, err := compileCachedWGSL(ssrNormalRoughnessWGSL)
		if err != nil {
			ssrNormalShaderCache.err = fmt.Errorf("scenemodel: compile ssr normal+roughness shader: %w", err)
			return
		}
		ssrNormalShaderCache.mod = m
	})
	if ssrNormalShaderCache.err != nil {
		return nil, ssrNormalShaderCache.err
	}
	return ssrNormalShaderCache.mod, nil
}

func getSSRBlitShader() (*gpu.ShaderModule, error) {
	ssrBlitShaderCache.once.Do(func() {
		m, err := gpu.CompileShader(gpu.ShaderDesc{
			Label:  "scenemodel.ssr.blit",
			Source: ssrBlitWGSL,
		})
		if err != nil {
			ssrBlitShaderCache.err = fmt.Errorf("scenemodel: compile ssr blit shader: %w", err)
			return
		}
		ssrBlitShaderCache.mod = m
	})
	if ssrBlitShaderCache.err != nil {
		return nil, ssrBlitShaderCache.err
	}
	return ssrBlitShaderCache.mod, nil
}

type ssrState struct {
	pass               *render3d.SSRPass
	normalTex          *gpu.Texture
	normalPipes        [6]*gpu.Pipeline // 0-2 CCW (CullBack, CullNone, CullFront), 3-5 CW (mirrored)
	normalColoredPipes [6]*gpu.Pipeline // lazy ColoredVertexLayout copies of normalPipes
	roughLayout        *gpu.BindGroupLayout
	whiteGroup         *gpu.BindGroup

	width    uint32
	height   uint32
	colorFmt gpu.TextureFormat
	depthFmt gpu.TextureFormat
	outFmt   gpu.TextureFormat

	lastCfg    render3d.SSRConfig
	hasLastCfg bool

	normalColorAtt [1]gpu.ColorAttachment
	normalDepthAtt gpu.DepthStencilAttachment
	timerTarget    timedShadowTarget

	// Blit resources used only when RecordPost is called with SSR disabled and dst != color.
	blitSamp     *gpu.Sampler
	blitLayout   *gpu.BindGroupLayout
	blitPipe     *gpu.Pipeline
	blitOutFmt   gpu.TextureFormat
	blitBG       *gpu.BindGroup
	blitSrc      *gpu.Texture
	blitColorAtt [1]gpu.ColorAttachment
}

func (s *ssrState) close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.pass != nil {
		err = errors.Join(err, s.pass.Close())
	}
	if s.normalTex != nil {
		err = errors.Join(err, s.normalTex.Close())
	}
	for i := range s.normalPipes {
		if s.normalPipes[i] != nil {
			err = errors.Join(err, s.normalPipes[i].Close())
		}
	}
	for i := range s.normalColoredPipes {
		if s.normalColoredPipes[i] != nil {
			err = errors.Join(err, s.normalColoredPipes[i].Close())
		}
	}
	if s.whiteGroup != nil {
		err = errors.Join(err, s.whiteGroup.Close())
	}
	if s.roughLayout != nil {
		err = errors.Join(err, s.roughLayout.Close())
	}
	if s.blitBG != nil {
		err = errors.Join(err, s.blitBG.Close())
	}
	if s.blitPipe != nil {
		err = errors.Join(err, s.blitPipe.Close())
	}
	if s.blitLayout != nil {
		err = errors.Join(err, s.blitLayout.Close())
	}
	if s.blitSamp != nil {
		err = errors.Join(err, s.blitSamp.Close())
	}
	*s = ssrState{}
	return err
}

// HasSSR reports whether the renderer will draw screen-space reflections in RecordPost: Built.Environment.HasSSR is true and the renderer is open and using ShadingLit.
func (r *Renderer) HasSSR() bool {
	return r != nil && !r.closed && r.cam != nil && r.built != nil && r.built.Environment.HasSSR && r.shading == ShadingLit
}

// RecordPost runs the scene environment's post-processing step (currently screen-space reflections from Built.Environment.SSR) against the single-sampled scene color and depth textures produced by RecordScene (or DrawSky and Draw with DepthStoreOp: gpu.StoreStore), writing the result into dst (or the swapchain when dst is nil).
//
// When HasSSR is true, RecordPost records a depth-tested view-space normal+roughness pass over the opaque draw items (respecting each material's scalar roughness multiplied by roughnessMap or ormMap G, excluding transparent surfaces) and evaluates render3d.SSRPass.ApplyWithNormals using Built.Environment.SSR and the prepared camera's projection. Its GPU resources are created lazily, resized to match color and depth when the viewport resizes, and released by Renderer.Close.
//
// When HasSSR is false (for example ssr.enabled: false, ShadingUnlit, or after Environment.ForQuality(quality.DefaultPreset(quality.Low))), RecordPost skips the normal+roughness and SSR passes; if dst differs from color it copies color into dst unchanged, so callers that always render into an offscreen target and call RecordPost still produce the unreflected frame.
func (r *Renderer) RecordPost(target render3d.ShadowPassTarget, color, depth, dst *gpu.Texture) error {
	if r == nil || r.closed || r.cam == nil {
		return errors.New("scenemodel: RecordPost on a closed renderer")
	}
	if target == nil {
		return errors.New("scenemodel: RecordPost: nil target")
	}
	if color == nil || !color.Valid() {
		return errors.New("scenemodel: RecordPost: invalid color texture")
	}
	if dst != nil && !dst.Valid() {
		return errors.New("scenemodel: RecordPost: invalid destination texture")
	}
	if !r.HasSSR() {
		if dst != nil && dst == color {
			return nil
		}
		return r.recordSSRBlit(target, color, dst)
	}
	if r.opts.SampleCount > 1 {
		return fmt.Errorf("scenemodel: SSR requires a single-sampled renderer (SampleCount %d)", r.opts.SampleCount)
	}
	if depth == nil || !depth.Valid() {
		return errors.New("scenemodel: RecordPost: invalid depth texture")
	}
	colorDesc := color.Desc()
	depthDesc := depth.Desc()
	if colorDesc.SampleCount > 1 || depthDesc.SampleCount > 1 {
		return fmt.Errorf("scenemodel: SSR requires single-sampled color and depth textures (got %dx and %dx)", colorDesc.SampleCount, depthDesc.SampleCount)
	}
	if !depthDesc.Format.IsDepth() {
		return fmt.Errorf("scenemodel: RecordPost: depth texture format %s has no depth aspect", depthDesc.Format)
	}
	if colorDesc.Width == 0 || colorDesc.Height == 0 {
		return fmt.Errorf("scenemodel: RecordPost: invalid color size %dx%d", colorDesc.Width, colorDesc.Height)
	}
	if depthDesc.Width != colorDesc.Width || depthDesc.Height != colorDesc.Height {
		return fmt.Errorf("scenemodel: RecordPost: depth size %dx%d does not match color size %dx%d", depthDesc.Width, depthDesc.Height, colorDesc.Width, colorDesc.Height)
	}
	if dst != nil {
		if dst == color || dst == depth {
			return errors.New("scenemodel: RecordPost: destination texture is also an input")
		}
		dstDesc := dst.Desc()
		if dstDesc.Width != colorDesc.Width || dstDesc.Height != colorDesc.Height {
			return fmt.Errorf("scenemodel: RecordPost: destination size %dx%d does not match color size %dx%d", dstDesc.Width, dstDesc.Height, colorDesc.Width, colorDesc.Height)
		}
	}

	cfg := r.resolvedSSRConfig()
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("scenemodel: ssr config: %w", err)
	}

	outFmt := r.resolvePostOutputFormat(dst)
	if err := r.ensureSSRResources(colorDesc.Width, colorDesc.Height, colorDesc.Format, depthDesc.Format, outFmt, cfg); err != nil {
		return err
	}
	if !r.ssr.hasLastCfg || r.ssr.lastCfg != cfg {
		if err := r.ssr.pass.SetConfig(cfg); err != nil {
			return fmt.Errorf("scenemodel: ssr config: %w", err)
		}
		r.ssr.lastCfg = cfg
		r.ssr.hasLastCfg = true
	}

	if err := r.prepareSSRRoughnessGroups(); err != nil {
		return err
	}

	pushDebugGroup(target, "render3d.ssr")
	defer popDebugGroup(target)

	r.recordSSRNormalRoughnessPass(target, depth)

	passTarget := target
	if r.gpuTimer.Supported() {
		r.ssr.timerTarget = timedShadowTarget{target: target, timer: r.gpuTimer, label: "post.ssr"}
		passTarget = &r.ssr.timerTarget
	}
	if err := r.ssr.pass.ApplyWithNormals(r.dev, passTarget, color, depth, r.ssr.normalTex, dst); err != nil {
		return fmt.Errorf("scenemodel: ssr: %w", err)
	}
	return nil
}

func (r *Renderer) resolvedSSRConfig() render3d.SSRConfig {
	cfg := r.built.Environment.SSR
	if r.ssrCamProj != (math3d.Mat4{}) {
		cfg.ProjMatrix = r.ssrCamProj
		cfg.InvProjMatrix = r.ssrCamInvProj
		cfg.Near = r.ssrCamNear
		cfg.Far = r.ssrCamFar
	}
	return cfg
}

func (r *Renderer) resolvePostOutputFormat(dst *gpu.Texture) gpu.TextureFormat {
	if dst != nil {
		return dst.Desc().Format
	}
	if f := r.dev.SurfaceFormat(); f != gpu.FormatUndefined {
		return f
	}
	return gpu.FormatRGBA8Unorm
}

func (r *Renderer) ensureSSRResources(w, h uint32, colorFmt, depthFmt, outFmt gpu.TextureFormat, cfg render3d.SSRConfig) error {
	s := &r.ssr
	if s.pass != nil && s.pass.Valid() &&
		s.normalTex != nil && s.normalTex.Valid() &&
		s.roughLayout != nil && s.roughLayout.Valid() &&
		s.whiteGroup != nil && s.whiteGroup.Valid() &&
		s.normalPipes[0] != nil && s.normalPipes[0].Valid() &&
		s.width == w && s.height == h &&
		s.colorFmt == colorFmt && s.depthFmt == depthFmt && s.outFmt == outFmt {
		return nil
	}

	if s.roughLayout == nil || !s.roughLayout.Valid() {
		layout, err := render3d.TextureBindingLayout(nil, r.dev)
		if err != nil {
			return fmt.Errorf("scenemodel: ssr roughness layout: %w", err)
		}
		if s.roughLayout != nil {
			_ = s.roughLayout.Close()
		}
		s.roughLayout = layout
	}

	if s.whiteGroup == nil || !s.whiteGroup.Valid() {
		bg, err := render3d.BindTexture(nil, r.dev, s.roughLayout, r.white, r.defaultSampler)
		if err != nil {
			return fmt.Errorf("scenemodel: ssr fallback roughness bind group: %w", err)
		}
		if s.whiteGroup != nil {
			_ = s.whiteGroup.Close()
		}
		s.whiteGroup = bg
	}

	if s.normalPipes[0] == nil || !s.normalPipes[0].Valid() || s.depthFmt != depthFmt {
		if err := r.buildSSRNormalPipelines(depthFmt); err != nil {
			return err
		}
		s.depthFmt = depthFmt
	}

	if s.normalTex == nil || !s.normalTex.Valid() || s.width != w || s.height != h {
		tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     r.label + ".ssr.normal_roughness",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
			Retained:  r.opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssr normal+roughness target: %w", err)
		}
		if s.normalTex != nil {
			_ = s.normalTex.Close()
		}
		s.normalTex = tex
	}

	if s.pass != nil && s.pass.Valid() && s.colorFmt == colorFmt && s.outFmt == outFmt {
		if s.width != w || s.height != h {
			if err := s.pass.Resize(r.dev, w, h); err != nil {
				return fmt.Errorf("scenemodel: ssr resize: %w", err)
			}
		}
	} else {
		pass, err := render3d.NewSSRPass(nil, r.dev, render3d.SSRPassOptions{
			Label:        r.label + ".ssr",
			Width:        w,
			Height:       h,
			ColorFormat:  colorFmt,
			OutputFormat: outFmt,
			Retained:     r.opts.Retained,
			Config:       cfg,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssr pass: %w", err)
		}
		if s.pass != nil {
			_ = s.pass.Close()
		}
		s.pass = pass
		s.colorFmt = colorFmt
		s.outFmt = outFmt
		s.lastCfg = cfg
		s.hasLastCfg = true
	}

	s.width = w
	s.height = h
	return nil
}

// ssrNormalPipeIndex maps an opaque DrawItem PipelineID to its slot in ssrState.normalPipes: 0-2 CCW (CullBack, CullNone, CullFront), 3-5 CW (mirrored).
func ssrNormalPipeIndex(id uint32) int {
	cullIdx := 0
	if id&cullFrontPipeline != 0 {
		cullIdx = 2
	} else if id&1 != 0 {
		cullIdx = 1
	}
	if id&mirroredPipeline != 0 {
		return cullIdx + 3
	}
	return cullIdx
}

func (r *Renderer) buildSSRNormalPipeSet(dst *[6]*gpu.Pipeline, depthFmt gpu.TextureFormat, suffix string, vbuf gpu.VertexBufferLayout) error {
	mod, err := getSSRNormalRoughnessShader()
	if err != nil {
		return err
	}
	layouts := []*gpu.BindGroupLayout{
		r.cam.Layout(),
		r.drawLayout,
		r.texLayout,
		r.ssr.roughLayout,
	}
	var pipes [6]*gpu.Pipeline
	cullModes := [3]gpu.CullMode{gpu.CullBack, gpu.CullNone, gpu.CullFront}
	for id := range pipes {
		cull := cullModes[id%3]
		frontFace := gpu.FrontCCW
		if id >= 3 {
			frontFace = gpu.FrontCW
		}
		desc := gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.ssr.normal_roughness%s.pipeline.%d", r.label, suffix, id),
			Layouts:       layouts,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{vbuf},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
			DepthStencil: &gpu.DepthStencilState{
				Format:       depthFmt,
				DepthWrite:   false,
				DepthCompare: gpu.CompareLessEqual,
			},
			Targets:     []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    r.opts.Retained,
		}
		p, err := r.dev.CreatePipeline(nil, desc)
		if err != nil {
			for j := range id {
				r.clip.prune(pipes[j])
				_ = pipes[j].Close()
			}
			return fmt.Errorf("scenemodel: ssr normal+roughness%s pipeline %d: %w", suffix, id, err)
		}
		r.clip.recordDesc(p, desc)
		pipes[id] = p
	}
	for i := range dst {
		if dst[i] != nil {
			r.clip.prune(dst[i])
			_ = dst[i].Close()
		}
	}
	*dst = pipes
	return nil
}

func (r *Renderer) buildSSRNormalPipelines(depthFmt gpu.TextureFormat) error {
	if err := r.buildSSRNormalPipeSet(&r.ssr.normalPipes, depthFmt, "", render3d.MeshVertexLayout()); err != nil {
		return err
	}
	for i := range r.ssr.normalColoredPipes {
		if r.ssr.normalColoredPipes[i] != nil {
			r.clip.prune(r.ssr.normalColoredPipes[i])
			_ = r.ssr.normalColoredPipes[i].Close()
			r.ssr.normalColoredPipes[i] = nil
		}
	}
	return nil
}

// prepareSSRRoughnessGroups lazily uploads linear roughness/ORM textures for any opaque material in the current plan that carries one, and lazily compiles ColoredVertexLayout SSR normal+roughness pipelines if any opaque colored mesh is planned, before the normal+roughness render pass begins.
func (r *Renderer) prepareSSRRoughnessGroups() error {
	needColoredPipes := r.ssr.normalColoredPipes[0] == nil || !r.ssr.normalColoredPipes[0].Valid()
	for _, rd := range r.plan.Opaque {
		if rd.PipelineID == fogVolumePipelineID {
			continue
		}
		if needColoredPipes && !isOverlay(rd) {
			if int(rd.MeshID) < len(r.meshes) {
				if sm := r.meshes[rd.MeshID]; sm != nil && sm.colored != nil && sm.gpu == nil {
					if err := r.buildSSRNormalPipeSet(&r.ssr.normalColoredPipes, r.ssr.depthFmt, ".colored", render3d.ColoredVertexLayout()); err != nil {
						return err
					}
					needColoredPipes = false
				}
			}
		}
		if int(rd.MaterialID) >= len(r.materials) {
			continue
		}
		mat := r.materials[rd.MaterialID]
		if mat == nil || mat.roughSrc == nil || (mat.roughGroup != nil && mat.roughGroup.Valid()) {
			continue
		}
		ss, err := r.acquireSampler(mat.roughSrc.Sampler)
		if err != nil {
			return fmt.Errorf("scenemodel: ssr roughness sampler %s: %w", mat.roughSrc.Name, err)
		}
		st, err := r.acquireTexture("ssr", mat.roughSrc, false, 0, false)
		if err != nil {
			r.releaseSampler(ss)
			return err
		}
		bg, err := render3d.BindTexture(nil, r.dev, r.ssr.roughLayout, st.gpu, ss.gpu)
		if err != nil {
			r.releaseTexture(st)
			r.releaseSampler(ss)
			return fmt.Errorf("scenemodel: ssr roughness bind group %s: %w", mat.roughSrc.Name, err)
		}
		if mat.roughGroup != nil {
			_ = mat.roughGroup.Close()
		}
		if mat.roughTex != nil {
			r.releaseTexture(mat.roughTex)
		}
		if mat.roughSampler != nil {
			r.releaseSampler(mat.roughSampler)
		}
		mat.roughTex = st
		mat.roughSampler = ss
		mat.roughGroup = bg
	}
	return nil
}

func (r *Renderer) recordSSRNormalRoughnessPass(target render3d.ShadowPassTarget, depth *gpu.Texture) {
	s := &r.ssr
	s.normalColorAtt[0] = gpu.ColorAttachment{
		Texture:    s.normalTex,
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: ssrClearNormalRoughness,
	}
	s.normalDepthAtt = gpu.DepthStencilAttachment{
		Texture:       depth,
		DepthLoadOp:   gpu.LoadLoad,
		DepthStoreOp:  gpu.StoreStore,
		StencilLoadOp: gpu.LoadLoad,
	}
	desc := gpu.RenderPassDesc{
		Label:            "ssr.normal_roughness",
		ColorAttachments: s.normalColorAtt[:],
		DepthStencil:     &s.normalDepthAtt,
	}
	if r.gpuTimer.Supported() {
		desc.TimingLabel = "ssr.normal_roughness"
		desc.TimestampQuery = r.gpuTimer.Pass("ssr.normal_roughness")
	}
	pass := target.BeginRenderPass(desc)
	if pass == nil {
		return
	}
	defer pass.End()

	if len(r.plan.Opaque) == 0 {
		return
	}
	pass.SetBindGroup(0, r.cam.BindGroup())
	var lastPipe *gpu.Pipeline
	for _, rd := range r.plan.Opaque {
		if rd.PipelineID == fogVolumePipelineID || isOverlay(rd) {
			continue
		}
		pr := r.partRecordFor(rd.ID)
		if pr == nil {
			continue
		}
		pd := r.partDrawFor(pr, rd)
		if pd.group == nil {
			continue
		}
		if int(rd.MaterialID) >= len(r.materials) || int(rd.MeshID) >= len(r.meshes) {
			continue
		}
		mat := r.materials[rd.MaterialID]
		mesh := r.meshes[rd.MeshID]
		skinned := pr.gpuSkinned(rd.LODIndex)
		useColored := !skinned && mesh != nil && mesh.gpu == nil && mesh.colored != nil
		// A custom shader part's output is written as the shader returns it, so SSR does not reflect on it.
		if mat == nil || mat.group == nil || mat.custom != nil || (!skinned && (mesh == nil || (!useColored && mesh.gpu == nil))) {
			continue
		}
		roughGroup := s.whiteGroup
		if mat.roughGroup != nil && mat.roughGroup.Valid() {
			roughGroup = mat.roughGroup
		}
		pipeIdx := ssrNormalPipeIndex(rd.PipelineID)
		pipe := s.normalPipes[pipeIdx]
		if useColored {
			pipe = s.normalColoredPipes[pipeIdx]
			if pipe == nil {
				continue
			}
		}
		drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe)
		if skinned {
			drawPipe, drawBG = r.skinnedPassDraw(pr, pd, rd, pipe)
		}
		if drawPipe == nil || drawBG == nil {
			continue
		}
		if drawPipe != lastPipe {
			pass.SetPipeline(drawPipe)
			lastPipe = drawPipe
		}
		pass.SetBindGroup(2, mat.group)
		pass.SetBindGroup(3, roughGroup)
		if skinned {
			pr.skin.bindDraw(pass, 1, drawBG)
			pr.skin.meshFor(rd.LODIndex).Draw(pass)
			continue
		}
		pass.SetBindGroup(1, drawBG)
		if useColored {
			mesh.colored.Draw(pass)
		} else {
			mesh.gpu.Draw(pass)
		}
	}
}

func (r *Renderer) recordSSRBlit(target render3d.ShadowPassTarget, color, dst *gpu.Texture) error {
	s := &r.ssr
	outFmt := r.resolvePostOutputFormat(dst)
	if s.blitSamp == nil || !s.blitSamp.Valid() {
		samp, err := r.dev.CreateSampler(nil, gpu.SamplerDesc{
			Label:     r.label + ".ssr.blit.sampler",
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  r.opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssr blit sampler: %w", err)
		}
		if s.blitSamp != nil {
			_ = s.blitSamp.Close()
		}
		s.blitSamp = samp
	}
	if s.blitLayout == nil || !s.blitLayout.Valid() {
		layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: r.label + ".ssr.blit.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssr blit layout: %w", err)
		}
		if s.blitLayout != nil {
			_ = s.blitLayout.Close()
		}
		s.blitLayout = layout
		if s.blitBG != nil {
			_ = s.blitBG.Close()
			s.blitBG = nil
			s.blitSrc = nil
		}
	}
	if s.blitPipe == nil || !s.blitPipe.Valid() || s.blitOutFmt != outFmt {
		mod, err := getSSRBlitShader()
		if err != nil {
			return err
		}
		pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:     r.label + ".ssr.blit.pipeline",
			Layouts:   []*gpu.BindGroupLayout{s.blitLayout},
			Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_blit"},
			Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_blit"},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: outFmt, WriteMask: gpu.ColorWriteAll}},
			Retained:  r.opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssr blit pipeline: %w", err)
		}
		if s.blitPipe != nil {
			_ = s.blitPipe.Close()
		}
		s.blitPipe = pipe
		s.blitOutFmt = outFmt
	}
	if s.blitSrc != color || s.blitBG == nil || !s.blitBG.Valid() {
		bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  r.label + ".ssr.blit.bg",
			Layout: s.blitLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: color},
				{Binding: 1, Sampler: s.blitSamp},
			},
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssr blit bind group: %w", err)
		}
		if s.blitBG != nil {
			_ = s.blitBG.Close()
		}
		s.blitBG = bg
		s.blitSrc = color
	}
	s.blitColorAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "ssr.blit",
		ColorAttachments: s.blitColorAtt[:],
	})
	if pass == nil {
		return errors.New("scenemodel: RecordPost: failed to begin blit pass")
	}
	pass.SetPipeline(s.blitPipe)
	pass.SetBindGroup(0, s.blitBG)
	pass.Draw(3, 0)
	pass.End()
	return nil
}
