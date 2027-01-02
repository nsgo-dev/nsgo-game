package scenemodel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const depthDiscardHelpersWGSL = `
fn depth_visibility_dither_threshold(frag_xy: vec2<f32>) -> f32 {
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

fn depth_visibility_dither_discard(vis_dissolve: u32, vis_y: u32, frag_xy: vec2<f32>) -> bool {
	if (vis_dissolve == 0u) {
		return false;
	}
	let threshold = depth_visibility_dither_threshold(frag_xy);
	if ((vis_y & 0x80000000u) != 0u) {
		return threshold < 1.0 - f32(65535u - vis_dissolve) / 65535.0;
	}
	let vis_fade = 1.0 - f32(vis_dissolve) / 65535.0;
	return vis_fade <= threshold;
}

fn depth_alpha_hash_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}
`

const depthPBRDrawUniformWGSL = render3d.DepthLayerWGSL + `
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
`

var (
	depthPrepassWGSL = render3d.CameraWGSL + depthPBRDrawUniformWGSL + `
struct DepthVertexIn {
	@location(0) pos: vec3<f32>,
}

@vertex
fn vs_depth(in: DepthVertexIn) -> @builtin(position) vec4<f32> {
	return apply_depth_layer(camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0)), camera.proj, pbr_draw.draw_ext.x);
}
`
	depthMaskPrepassWGSL = render3d.CameraWGSL + depthPBRDrawUniformWGSL + depthDiscardHelpersWGSL + `
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;

struct DepthMaskVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct DepthMaskVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) local_pos: vec3<f32>,
	@location(2) local_normal: vec3<f32>,
}

` + uvTransformWGSL + `
@vertex
fn vs_depth(in: DepthMaskVertexIn) -> DepthMaskVertexOut {
	var out: DepthMaskVertexOut;
	out.clip = apply_depth_layer(camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0)), camera.proj, pbr_draw.draw_ext.x);
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
` + triplanarWeightsWGSL + baseColorSampleWGSL + `
@fragment
fn fs_depth_mask(in: DepthMaskVertexOut) -> @builtin(frag_depth) f32 {
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let base_a = pbr_draw.base_color.a * texel.a;
	if (pbr_draw.pbr_params.z > 0.0 && base_a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base_a <= depth_alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && depth_visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	return in.clip.z;
}
`
	depthColoredMaskPrepassWGSL = render3d.CameraWGSL + depthPBRDrawUniformWGSL + depthDiscardHelpersWGSL + `
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;

struct DepthColoredMaskVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct DepthColoredMaskVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
	@location(2) local_pos: vec3<f32>,
	@location(3) local_normal: vec3<f32>,
}

` + uvTransformWGSL + `
@vertex
fn vs_depth(in: DepthColoredMaskVertexIn) -> DepthColoredMaskVertexOut {
	var out: DepthColoredMaskVertexOut;
	out.clip = apply_depth_layer(camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0)), camera.proj, pbr_draw.draw_ext.x);
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.color = in.color;
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
` + triplanarWeightsWGSL + baseColorSampleWGSL + `
@fragment
fn fs_depth_mask(in: DepthColoredMaskVertexOut) -> @builtin(frag_depth) f32 {
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let base_a = pbr_draw.base_color.a * texel.a * max(in.color.a, 0.0);
	if (pbr_draw.pbr_params.z > 0.0 && base_a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base_a <= depth_alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && depth_visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	return in.clip.z;
}
`
	terrainDepthPrepassWGSL = render3d.CameraWGSL + `
struct TerrainDepthUniform {
	model: mat4x4<f32>,
}

@group(1) @binding(0) var<uniform> terrain_depth: TerrainDepthUniform;

struct DepthVertexIn {
	@location(0) pos: vec3<f32>,
}

@vertex
fn vs_depth(in: DepthVertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * (terrain_depth.model * vec4<f32>(in.pos, 1.0));
}
`
	foliageDepthPrepassWGSL = render3d.CameraWGSL + foliageAnimWGSLAt(1) + `
struct FoliageDepthVertexIn {
	@location(0) pos: vec3<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

@vertex
fn vs_depth(in: FoliageDepthVertexIn) -> @builtin(position) vec4<f32> {
	let world = foliage_deform_world(in.pos, in.inst_m0, in.inst_m1, in.inst_m2, in.inst_m3, in.inst_custom);
	return camera.view_proj * world;
}
`
	foliageDepthMaskPrepassWGSL = render3d.CameraWGSL + depthPBRDrawUniformWGSL + foliageAnimWGSLAt(1) + depthDiscardHelpersWGSL + `
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;

struct FoliageDepthMaskVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

struct FoliageDepthMaskVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) local_pos: vec3<f32>,
	@location(2) local_normal: vec3<f32>,
	@location(3) inst_fade: f32,
}

` + uvTransformWGSL + `
@vertex
fn vs_depth(in: FoliageDepthMaskVertexIn) -> FoliageDepthMaskVertexOut {
	let world = foliage_deform_world(in.pos, in.inst_m0, in.inst_m1, in.inst_m2, in.inst_m3, in.inst_custom);
	var out: FoliageDepthMaskVertexOut;
	out.clip = camera.view_proj * world;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	out.inst_fade = clamp(in.inst_custom.x, 0.0, 1.0);
	return out;
}
` + triplanarWeightsWGSL + baseColorSampleWGSL + `
@fragment
fn fs_depth_mask(in: FoliageDepthMaskVertexOut) -> @builtin(frag_depth) f32 {
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let base_a = pbr_draw.base_color.a * texel.a;
	if (pbr_draw.pbr_params.z > 0.0 && base_a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base_a <= depth_alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	if (in.inst_fade < 1.0 && in.inst_fade <= depth_visibility_dither_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && depth_visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	return in.clip.z;
}
`
)

// ssaoDepthPipeIndex maps an opaque DrawItem PipelineID to its slot in depthPipes / depthMaskPipes / depthColoredPipes / depthColoredMaskPipes: 0-2 CCW (CullBack, CullNone, CullFront), 3-5 CW (mirrored).
func ssaoDepthPipeIndex(id uint32) int {
	cullIdx := ssaoCullIndex(id)
	if id&mirroredPipeline != 0 {
		return cullIdx + 3
	}
	return cullIdx
}

func ssaoCullIndex(id uint32) int {
	if id&cullFrontPipeline != 0 {
		return 2
	}
	if id&1 != 0 {
		return 1
	}
	return 0
}

func ssaoDepthSkipsDraw(id uint32) bool {
	return id == fogVolumePipelineID || id&noDepthTestPipeline != 0 || id&depthWriteFlippedPipeline != 0
}

func ssaoDepthViewportDimension(v float32) uint32 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return 1
	}
	return uint32(max(1, int(math.Round(f))))
}

// RecordDepthPrepass draws opaque geometry depth-only into a renderer-owned single-sampled FormatDepth32Float texture sized by SetViewport, honoring alpha-mask cutouts, alpha-hash dithering, visibility dissolve dithering, face culling, mirrored winding, and depth-write state, evaluates render3d.SSAOPass.ComputeAO against the prepared camera's projection, and binds the resulting ambient occlusion texture for the main pass so lit fragments darken ambient light and probe/sky IBL without occluding direct lights.
//
// Call it after Prepare / PrepareScene (and typically after RecordShadows) and before BeginRenderPass for the main scene pass. Its draws count toward the frame's render3d.RenderStats totals and its DepthPrepass fields, which Plan().Stats reports once it returns; the stats PrepareScene returned are from before it. It is a no-op when environment.ssao is absent, disabled (for example via Environment.ForQuality on Low), has zero intensity, or when the renderer is not in ShadingLit (skipping ShadingUnlit and auxiliary AOV passes); in those cases, or whenever RecordDepthPrepass is skipped for a frame, the renderer binds a 1x1 white AO texture so shading is unchanged.
func (r *Renderer) RecordDepthPrepass(target render3d.ShadowPassTarget) error {
	if r == nil || target == nil || r.cam == nil || r.closed {
		return nil
	}
	if r.shading != ShadingLit || r.built == nil || !r.built.Environment.HasSSAO {
		r.sceneGroup = r.sceneGroupWhite
		return nil
	}
	cfg := r.built.Environment.SSAO
	if math.IsNaN(float64(cfg.Intensity)) || math.IsInf(float64(cfg.Intensity), 0) {
		r.sceneGroup = r.sceneGroupWhite
		return fmt.Errorf("scenemodel: ssao config: %w", cfg.Validate())
	}
	if cfg.Intensity <= 0 {
		r.sceneGroup = r.sceneGroupWhite
		return nil
	}
	vpW, vpH := r.effectiveViewport()
	w := ssaoDepthViewportDimension(vpW)
	h := ssaoDepthViewportDimension(vpH)

	if err := r.ensureSSAODepthTexture(w, h); err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return err
	}
	if r.ssaoCamProj != (math3d.Mat4{}) {
		cfg.ProjMatrix = r.ssaoCamProj
		cfg.InvProjMatrix = math3d.Mat4{}
		cfg.Near = r.ssaoCamNear
		cfg.Far = r.ssaoCamFar
	}
	if err := r.ensureSSAOPass(w, h, cfg); err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return err
	}

	var solidMask, maskMask, coloredSolidMask, coloredMaskMask uint8
	for _, rd := range r.plan.Opaque {
		if ssaoDepthSkipsDraw(rd.PipelineID) {
			continue
		}
		bit := uint8(1) << ssaoDepthPipeIndex(rd.PipelineID)
		masked := rd.Blend == render3d.BlendAlphaMask || rd.Fade < 1
		if rd.PipelineID&coloredPipelineBit != 0 {
			if masked {
				coloredMaskMask |= bit
			} else {
				coloredSolidMask |= bit
			}
		} else {
			if masked {
				maskMask |= bit
			} else {
				solidMask |= bit
			}
		}
	}
	if r.hasVisibleFur() {
		// Fur draws as double-sided CCW opaque ribbons.
		solidMask |= 1 << 1
	}
	var foliageSolidMask, foliageMaskMask uint8
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.count == 0 || fp.src.Material.AlphaMode == render3d.AlphaBlend || ssaoDepthSkipsDraw(fp.pipelineID) || r.foliageMaterial(fp.matSlot) == nil {
					continue
				}
				bit := uint8(1) << ssaoCullIndex(fp.pipelineID)
				if fp.src.Material.AlphaMode == render3d.AlphaMask || fp.src.Material.AlphaHash || fp.hasFading {
					foliageMaskMask |= bit
				} else {
					foliageSolidMask |= bit
				}
			}
		}
	}
	instSolid, instMasked := r.instancedDepthMasks()
	foliageSolidMask |= instSolid
	foliageMaskMask |= instMasked
	if err := r.ensureDepthPrepassPipelines(solidMask, maskMask, coloredSolidMask, coloredMaskMask, foliageSolidMask, foliageMaskMask); err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return err
	}

	pushDebugGroup(target, "render3d.depth_prepass")
	defer popDebugGroup(target)

	depthTarget := target
	if r.gpuTimer.Supported() {
		r.shadowTarget = timedShadowTarget{target: target, timer: r.gpuTimer, label: "depth_prepass"}
		depthTarget = &r.shadowTarget
	}
	if pass := depthTarget.BeginRenderPass(gpu.RenderPassDesc{
		Label:       r.label + ".depth_prepass",
		TimingLabel: "depth_prepass",
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      r.ssaoDepthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	}); pass != nil {
		r.drawOpaqueDepth(pass)
		r.drawTerrainsDepth(pass)
		r.drawFursDepth(pass)
		r.drawOpaqueFoliageDepth(pass)
		r.drawInstancedDepth(pass)
		pass.End()
	}

	aoTarget := target
	if r.gpuTimer.Supported() {
		r.shadowTarget = timedShadowTarget{target: target, timer: r.gpuTimer, label: "post.ssao"}
		aoTarget = &r.shadowTarget
	}
	aoTex, err := r.ssaoPass.ComputeAO(r.dev, aoTarget, r.ssaoDepthTex)
	if err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return fmt.Errorf("scenemodel: ssao compute: %w", err)
	}
	if r.sceneGroupAO == nil || !r.sceneGroupAO.Valid() || r.ssaoBoundTex != aoTex {
		bg, err := r.buildSceneBindGroup(nil, r.label+".scene.ssao", aoTex, false)
		if err != nil {
			r.sceneGroup = r.sceneGroupWhite
			return fmt.Errorf("scenemodel: ssao scene bind group: %w", err)
		}
		if r.sceneGroupAO != nil {
			_ = r.sceneGroupAO.Close()
		}
		r.sceneGroupAO = bg
		r.ssaoBoundTex = aoTex
	}
	r.sceneGroup = r.sceneGroupAO
	return nil
}

func (r *Renderer) ensureSSAODepthTexture(w, h uint32) error {
	if r.ssaoDepthTex != nil && r.ssaoDepthTex.Valid() && r.ssaoDepthW == w && r.ssaoDepthH == h {
		return nil
	}
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:       r.label + ".ssao.depth",
		Width:       w,
		Height:      h,
		Format:      gpu.FormatDepth32Float,
		Usage:       gpu.TextureRenderAttachment | gpu.TextureSampled,
		SampleCount: 1,
		Retained:    r.opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: ssao depth texture: %w", err)
	}
	if r.ssaoDepthTex != nil {
		_ = r.ssaoDepthTex.Close()
	}
	r.ssaoDepthTex = tex
	r.ssaoDepthW = w
	r.ssaoDepthH = h
	return nil
}

func (r *Renderer) ensureSSAOPass(w, h uint32, cfg render3d.SSAOConfig) error {
	if r.ssaoPass == nil || !r.ssaoPass.Valid() {
		pass, err := render3d.NewSSAOPass(nil, r.dev, render3d.SSAOPassOptions{
			Label:        r.label + ".ssao",
			Width:        w,
			Height:       h,
			ColorFormat:  gpu.FormatRGBA8Unorm,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Retained:     r.opts.Retained,
			Config:       cfg,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: ssao pass: %w", err)
		}
		if r.ssaoPass != nil {
			_ = r.ssaoPass.Close()
		}
		r.ssaoPass = pass
		return nil
	}
	if err := r.ssaoPass.Resize(r.dev, w, h); err != nil {
		return fmt.Errorf("scenemodel: ssao resize: %w", err)
	}
	if err := r.ssaoPass.SetConfig(cfg); err != nil {
		return fmt.Errorf("scenemodel: ssao config: %w", err)
	}
	return nil
}

func (r *Renderer) ensureDepthPrepassPipelines(solidMask, maskMask, coloredSolidMask, coloredMaskMask, foliageSolidMask, foliageMaskMask uint8) error {
	cullModes := [3]gpu.CullMode{gpu.CullBack, gpu.CullNone, gpu.CullFront}
	buildMeshSet := func(dst *[6]*gpu.Pipeline, want uint8, suffix, wgsl, fragEntry string, vbuf gpu.VertexBufferLayout, layouts []*gpu.BindGroupLayout) error {
		missing := uint8(0)
		for id := range 6 {
			if want&(uint8(1)<<id) != 0 && dst[id] == nil {
				missing |= uint8(1) << id
			}
		}
		if missing == 0 {
			return nil
		}
		mod, err := compileCachedWGSL(wgsl)
		if err != nil {
			return fmt.Errorf("scenemodel: compile depth prepass%s shader: %w", suffix, err)
		}
		for id := range 6 {
			if missing&(uint8(1)<<id) == 0 {
				continue
			}
			frontFace := gpu.FrontCCW
			if id >= 3 {
				frontFace = gpu.FrontCW
			}
			desc := gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.depth_prepass%s.%d", r.label, suffix, id),
				Layouts:       layouts,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
				VertexBuffers: []gpu.VertexBufferLayout{vbuf},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cullModes[id%3]},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
				SampleCount:   1,
				Retained:      r.opts.Retained,
			}
			if fragEntry != "" {
				desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: fragEntry}
			}
			pipe, err := r.dev.CreatePipeline(nil, desc)
			if err != nil {
				return fmt.Errorf("scenemodel: depth prepass%s pipeline %d: %w", suffix, id, err)
			}
			r.clip.recordDesc(pipe, desc)
			dst[id] = pipe
		}
		return nil
	}

	solidLayouts := []*gpu.BindGroupLayout{r.cam.Layout(), r.drawLayout}
	maskLayouts := []*gpu.BindGroupLayout{r.cam.Layout(), r.drawLayout, r.texLayout}
	if err := buildMeshSet(&r.depthPipes, solidMask, "", depthPrepassWGSL, "", render3d.MeshVertexLayout(), solidLayouts); err != nil {
		return err
	}
	if err := buildMeshSet(&r.depthMaskPipes, maskMask, "_mask", depthMaskPrepassWGSL, "fs_depth_mask", render3d.MeshVertexLayout(), maskLayouts); err != nil {
		return err
	}
	if err := buildMeshSet(&r.depthColoredPipes, coloredSolidMask, "_colored", depthPrepassWGSL, "", render3d.ColoredVertexLayout(), solidLayouts); err != nil {
		return err
	}
	if err := buildMeshSet(&r.depthColoredMaskPipes, coloredMaskMask, "_colored_mask", depthColoredMaskPrepassWGSL, "fs_depth_mask", render3d.ColoredVertexLayout(), maskLayouts); err != nil {
		return err
	}

	if len(r.terrains) > 0 && r.terrainDepthPipe == nil && r.terrainLayout != nil {
		mod, err := gpu.CompileWGSL(terrainDepthPrepassWGSL)
		if err != nil {
			return fmt.Errorf("scenemodel: compile terrain depth prepass shader: %w", err)
		}
		pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         r.label + ".terrain.depth_prepass",
			Layouts:       []*gpu.BindGroupLayout{r.cam.Layout(), r.terrainLayout},
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
			DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
			SampleCount:   1,
			Retained:      r.opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: terrain depth prepass pipeline: %w", err)
		}
		r.terrainDepthPipe = pipe
	}

	buildFoliageSet := func(dst *[3]*gpu.Pipeline, want uint8, suffix, wgsl, fragEntry string, layouts []*gpu.BindGroupLayout) error {
		missing := uint8(0)
		for id := range 3 {
			if want&(uint8(1)<<id) != 0 && dst[id] == nil {
				missing |= uint8(1) << id
			}
		}
		if missing == 0 {
			return nil
		}
		mod, err := gpu.CompileWGSL(wgsl)
		if err != nil {
			return fmt.Errorf("scenemodel: compile foliage depth prepass%s shader: %w", suffix, err)
		}
		for id := range 3 {
			if missing&(uint8(1)<<id) == 0 {
				continue
			}
			desc := gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.foliage.depth_prepass%s.%d", r.label, suffix, id),
				Layouts:       layouts,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cullModes[id]},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
				SampleCount:   1,
				Retained:      r.opts.Retained,
			}
			if fragEntry != "" {
				desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: fragEntry}
			}
			pipe, err := r.dev.CreatePipeline(nil, desc)
			if err != nil {
				return fmt.Errorf("scenemodel: foliage depth prepass%s pipeline %d: %w", suffix, id, err)
			}
			dst[id] = pipe
		}
		return nil
	}
	if r.foliageDrawLayout != nil {
		foliageSolidLayouts := []*gpu.BindGroupLayout{r.cam.Layout(), r.foliageDrawLayout}
		foliageMaskLayouts := []*gpu.BindGroupLayout{r.cam.Layout(), r.foliageDrawLayout, r.texLayout}
		if err := buildFoliageSet(&r.foliageDepthPipes, foliageSolidMask, "", foliageDepthPrepassWGSL, "", foliageSolidLayouts); err != nil {
			return err
		}
		if err := buildFoliageSet(&r.foliageDepthMaskPipes, foliageMaskMask, "_mask", foliageDepthMaskPrepassWGSL, "fs_depth_mask", foliageMaskLayouts); err != nil {
			return err
		}
	}
	return nil
}

func (r *Renderer) drawOpaqueDepth(pass *gpu.RenderPass) {
	if len(r.plan.Opaque) == 0 {
		return
	}
	pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
	var curPipe *gpu.Pipeline
	for _, rd := range r.plan.Opaque {
		if ssaoDepthSkipsDraw(rd.PipelineID) {
			continue
		}
		pr := r.partRecordFor(rd.ID)
		if pr == nil || int(rd.MeshID) >= len(r.meshes) {
			continue
		}
		pd := r.partDrawFor(pr, rd)
		if pd.group == nil {
			continue
		}
		mesh := r.meshes[rd.MeshID]
		skinned := pr.gpuSkinned(rd.LODIndex)
		if !skinned && mesh == nil {
			continue
		}
		depthID := ssaoDepthPipeIndex(rd.PipelineID)
		colored := rd.PipelineID&coloredPipelineBit != 0
		masked := rd.Blend == render3d.BlendAlphaMask || rd.Fade < 1
		var pipe *gpu.Pipeline
		if colored {
			if !skinned && mesh.colored == nil {
				continue
			}
			if masked {
				pipe = r.depthColoredMaskPipes[depthID]
			} else {
				pipe = r.depthColoredPipes[depthID]
			}
		} else {
			if !skinned && mesh.gpu == nil {
				continue
			}
			if masked {
				pipe = r.depthMaskPipes[depthID]
			} else {
				pipe = r.depthPipes[depthID]
			}
		}
		if pipe == nil {
			continue
		}
		var matGroup *gpu.BindGroup
		if masked {
			if int(pr.matSlot) >= len(r.materials) || r.materials[pr.matSlot] == nil || r.materials[pr.matSlot].group == nil {
				continue
			}
			matGroup = r.materials[pr.matSlot].group
		}
		drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe)
		if skinned {
			drawPipe, drawBG = r.skinnedPassDraw(pr, pd, rd, pipe)
		}
		if drawPipe == nil || drawBG == nil {
			continue
		}
		if drawPipe != curPipe {
			curPipe = drawPipe
			pass.SetPipeline(drawPipe)
		}
		if masked {
			pass.SetBindGroup(2, matGroup)
		}
		if skinned {
			sm := pr.skin.meshFor(rd.LODIndex)
			pr.skin.bindDraw(pass, 1, drawBG)
			sm.Draw(pass)
			r.countDepthPrepass(uint64(skinnedMeshTriangles(sm)), uint64(sm.VertexCount()))
			continue
		}
		pass.SetBindGroup(1, drawBG)
		if colored {
			mesh.colored.Draw(pass)
			r.countDepthPrepass(uint64(mesh.colored.Triangles()), uint64(mesh.colored.VertexCount()))
		} else {
			mesh.gpu.Draw(pass)
			r.countDepthPrepass(uint64(mesh.gpu.Triangles()), uint64(mesh.gpu.VertexCount()))
		}
	}
}

// countDepthPrepass adds one depth prepass draw of tris triangles and verts vertices to the frame's statistics, both to the totals and to their depth prepass share.
func (r *Renderer) countDepthPrepass(tris, verts uint64) {
	s := &r.plan.Stats
	s.TotalDrawCalls++
	s.Triangles += tris
	s.Vertices += verts
	s.DepthPrepassDraws++
	s.DepthPrepassTriangles += tris
	s.DepthPrepassVertices += verts
}

func (r *Renderer) drawTerrainsDepth(pass *gpu.RenderPass) {
	if len(r.terrains) == 0 || r.terrainDepthPipe == nil {
		return
	}
	bound := false
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		if len(gt.visibleChunks) == 0 || gt.gpuMat == nil {
			continue
		}
		if !bound {
			pass.SetPipeline(r.terrainDepthPipe)
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			bound = true
		}
		pass.SetBindGroup(1, gt.gpuMat.BindGroup())
		for _, chMesh := range gt.visibleChunks {
			chMesh.Draw(pass)
			r.countDepthPrepass(uint64(chMesh.Triangles()), uint64(chMesh.VertexCount()))
		}
	}
}

func (r *Renderer) drawFursDepth(pass *gpu.RenderPass) {
	pipe := r.depthPipes[1]
	if pipe == nil || !r.hasVisibleFur() {
		return
	}
	pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
	pass.SetPipeline(pipe)
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for fi := range he.furs {
			gf := &he.furs[fi]
			if !gf.visible || gf.gpuMesh == nil || gf.draw.group == nil {
				continue
			}
			pass.SetBindGroup(1, gf.draw.group)
			gf.gpuMesh.Draw(pass)
			r.countDepthPrepass(uint64(gf.gpuMesh.Triangles()), uint64(gf.gpuMesh.VertexCount()))
		}
	}
}

func (r *Renderer) drawOpaqueFoliageDepth(pass *gpu.RenderPass) {
	if len(r.terrains) == 0 {
		return
	}
	bound := false
	var curPipe *gpu.Pipeline
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.count == 0 || fp.src.Material.AlphaMode == render3d.AlphaBlend || ssaoDepthSkipsDraw(fp.pipelineID) {
					continue
				}
				mat := r.foliageMaterial(fp.matSlot)
				if mat == nil || fp.draw.group == nil {
					continue
				}
				if int(fp.meshSlot) >= len(r.meshes) {
					continue
				}
				mesh := r.meshes[fp.meshSlot]
				if mesh == nil || mesh.gpu == nil {
					continue
				}
				cullID := ssaoCullIndex(fp.pipelineID)
				masked := fp.src.Material.AlphaMode == render3d.AlphaMask || fp.src.Material.AlphaHash || fp.hasFading
				var pipe *gpu.Pipeline
				var matGroup *gpu.BindGroup
				if masked {
					pipe = r.foliageDepthMaskPipes[cullID]
					matGroup = mat.group
				} else {
					pipe = r.foliageDepthPipes[cullID]
				}
				if pipe == nil {
					continue
				}
				if !bound {
					pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
					bound = true
				}
				if pipe != curPipe {
					curPipe = pipe
					pass.SetPipeline(pipe)
				}
				pass.SetBindGroup(1, fp.draw.group)
				if masked {
					pass.SetBindGroup(2, matGroup)
				}
				mesh.gpu.DrawInstanced(pass, fp.instBuf, 0, fp.count)
				r.countDepthPrepass(uint64(mesh.gpu.Triangles())*uint64(fp.count), uint64(mesh.gpu.VertexCount())*uint64(fp.count))
			}
		}
	}
}
