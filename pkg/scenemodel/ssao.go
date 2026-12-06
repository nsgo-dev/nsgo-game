package scenemodel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

var (
	depthPrepassWGSL = render3d.CameraWGSL + `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
}

@group(1) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;

struct DepthVertexIn {
	@location(0) pos: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_depth(in: DepthVertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0));
	out.uv = in.uv * pbr_draw.uv_transform.xy + pbr_draw.uv_transform.zw;
	return out;
}

@fragment
fn fs_depth_mask(in: VertexOut) -> @builtin(frag_depth) f32 {
	let alpha = pbr_draw.base_color.a * textureSample(base_tex, base_samp, in.uv).a;
	if (alpha < pbr_draw.pbr_params.z) {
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
	foliageDepthPrepassWGSL = render3d.CameraWGSL + `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
}

@group(1) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;

struct FoliageDepthVertexIn {
	@location(0) pos: vec3<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
}

struct FoliageDepthVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_depth(in: FoliageDepthVertexIn) -> FoliageDepthVertexOut {
	let world = in.inst_m0 * in.pos.x + in.inst_m1 * in.pos.y + in.inst_m2 * in.pos.z + in.inst_m3;
	var out: FoliageDepthVertexOut;
	out.clip = camera.view_proj * world;
	out.uv = in.uv * pbr_draw.uv_transform.xy + pbr_draw.uv_transform.zw;
	return out;
}

@fragment
fn fs_depth_mask(in: FoliageDepthVertexOut) -> @builtin(frag_depth) f32 {
	let alpha = pbr_draw.base_color.a * textureSample(base_tex, base_samp, in.uv).a;
	if (alpha < pbr_draw.pbr_params.z) {
		discard;
	}
	return in.clip.z;
}
`
)

// RecordDepthPrepass draws opaque geometry depth-only into a renderer-owned single-sampled FormatDepth32Float texture sized by SetViewport, evaluates render3d.SSAOPass.ComputeAO against the prepared camera's projection, and binds the resulting ambient occlusion texture for the main pass so lit fragments darken ambient light and probe/sky IBL without occluding direct lights.
//
// Call it after Prepare / PrepareScene (and typically after RecordShadows) and before BeginRenderPass for the main scene pass. It is a no-op when environment.ssao is absent, disabled (for example via Environment.ForQuality on Low), has zero intensity, or when the renderer is in ShadingUnlit; in those cases, or whenever RecordDepthPrepass is skipped for a frame, the renderer binds a 1x1 white AO texture so shading is unchanged.
func (r *Renderer) RecordDepthPrepass(target render3d.ShadowPassTarget) error {
	if r == nil || target == nil || r.cam == nil || r.closed {
		return nil
	}
	if r.shading == ShadingUnlit || r.built == nil || !r.built.Environment.HasSSAO || r.built.Environment.SSAO.Intensity <= 0 {
		r.sceneGroup = r.sceneGroupWhite
		return nil
	}
	vpW, vpH := r.effectiveViewport()
	w := uint32(max(1, int(math.Round(float64(vpW)))))
	h := uint32(max(1, int(math.Round(float64(vpH)))))

	if err := r.ensureSSAODepthTexture(w, h); err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return err
	}
	cfg := r.built.Environment.SSAO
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
	needMirrored := false
	for _, rd := range r.plan.Opaque {
		if rd.PipelineID != fogVolumePipelineID && rd.PipelineID&mirroredPipeline != 0 {
			needMirrored = true
			break
		}
	}
	if err := r.ensureDepthPrepassPipelines(needMirrored); err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return err
	}

	pushDebugGroup(target, "render3d.depth_prepass")
	defer popDebugGroup(target)

	depthTarget := target
	if r.gpuTimer != nil {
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
		r.drawOpaqueFoliageDepth(pass)
		pass.End()
	}

	aoTarget := target
	if r.gpuTimer != nil {
		r.shadowTarget = timedShadowTarget{target: target, timer: r.gpuTimer, label: "post.ssao"}
		aoTarget = &r.shadowTarget
	}
	aoTex, err := r.ssaoPass.ComputeAO(r.dev, aoTarget, r.ssaoDepthTex)
	if err != nil {
		r.sceneGroup = r.sceneGroupWhite
		return fmt.Errorf("scenemodel: ssao compute: %w", err)
	}
	if r.sceneGroupAO == nil || !r.sceneGroupAO.Valid() || r.ssaoBoundTex != aoTex {
		bg, err := r.buildSceneBindGroup(nil, r.label+".scene.ssao", aoTex)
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

func (r *Renderer) ensureDepthPrepassPipelines(mirrored bool) error {
	wantMax := 2
	if mirrored {
		wantMax = 4
	}
	needMesh := false
	for id := range wantMax {
		if r.depthPipes[id] == nil || r.depthMaskPipes[id] == nil {
			needMesh = true
			break
		}
	}
	if needMesh {
		mod, err := gpu.CompileWGSL(depthPrepassWGSL)
		if err != nil {
			return fmt.Errorf("scenemodel: compile depth prepass shader: %w", err)
		}
		layouts := []*gpu.BindGroupLayout{r.cam.Layout(), r.drawLayout}
		for id := range wantMax {
			doubleSided := id&1 != 0
			frontFace := gpu.FrontCCW
			if id&2 != 0 {
				frontFace = gpu.FrontCW
			}
			cull := gpu.CullBack
			if doubleSided {
				cull = gpu.CullNone
			}
			if r.depthPipes[id] == nil {
				pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
					Label:         fmt.Sprintf("%s.depth_prepass.%d", r.label, id),
					Layouts:       layouts,
					Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
					VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
					Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
					DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
					SampleCount:   1,
					Retained:      r.opts.Retained,
				})
				if err != nil {
					return fmt.Errorf("scenemodel: depth prepass pipeline %d: %w", id, err)
				}
				r.depthPipes[id] = pipe
			}
			if r.depthMaskPipes[id] != nil {
				continue
			}
			maskPipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.depth_prepass_mask.%d", r.label, id),
				Layouts:       []*gpu.BindGroupLayout{r.cam.Layout(), r.drawLayout, r.texLayout},
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_depth_mask"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
				SampleCount:   1,
				Retained:      r.opts.Retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: depth prepass alpha mask pipeline %d: %w", id, err)
			}
			r.depthMaskPipes[id] = maskPipe
		}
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
	if r.hasFoliage() && r.foliageDepthPipes[0] == nil {
		mod, err := gpu.CompileWGSL(foliageDepthPrepassWGSL)
		if err != nil {
			return fmt.Errorf("scenemodel: compile foliage depth prepass shader: %w", err)
		}
		for id := range r.foliageDepthPipes {
			cull := gpu.CullBack
			if id&1 != 0 {
				cull = gpu.CullNone
			}
			pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.foliage.depth_prepass.%d", r.label, id),
				Layouts:       []*gpu.BindGroupLayout{r.cam.Layout()},
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
				SampleCount:   1,
				Retained:      r.opts.Retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: foliage depth prepass pipeline %d: %w", id, err)
			}
			r.foliageDepthPipes[id] = pipe
			maskPipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.foliage.depth_prepass_mask.%d", r.label, id),
				Layouts:       []*gpu.BindGroupLayout{r.cam.Layout(), r.drawLayout, r.texLayout},
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_depth"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_depth_mask"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
				SampleCount:   1,
				Retained:      r.opts.Retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: foliage depth prepass alpha mask pipeline %d: %w", id, err)
			}
			r.foliageDepthMaskPipes[id] = maskPipe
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
		if rd.PipelineID == fogVolumePipelineID {
			continue
		}
		pr := r.partRecordFor(rd.ID)
		if pr == nil || pr.draw.group == nil || int(rd.MeshID) >= len(r.meshes) {
			continue
		}
		mesh := r.meshes[rd.MeshID]
		if mesh == nil || mesh.gpu == nil {
			continue
		}
		depthID := (rd.PipelineID & 1) | ((rd.PipelineID & mirroredPipeline) >> 1)
		pipe := r.depthPipes[depthID]
		masked := rd.Blend == render3d.BlendAlphaMask
		if masked {
			pipe = r.depthMaskPipes[depthID]
			if int(pr.matSlot) >= len(r.materials) || r.materials[pr.matSlot] == nil || r.materials[pr.matSlot].group == nil {
				continue
			}
		}
		if pipe == nil {
			continue
		}
		if pipe != curPipe {
			curPipe = pipe
			pass.SetPipeline(pipe)
		}
		pass.SetBindGroup(1, pr.draw.group)
		if masked {
			pass.SetBindGroup(render3d.PBRDrawGroup, r.materials[pr.matSlot].group)
		}
		mesh.gpu.Draw(pass)
	}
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
		}
	}
}

func (r *Renderer) drawOpaqueFoliageDepth(pass *gpu.RenderPass) {
	if len(r.terrains) == 0 || r.foliageDepthPipes[0] == nil {
		return
	}
	bound := false
	currentPipe := -1
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.count == 0 || fp.src.Material.AlphaMode == render3d.AlphaBlend {
					continue
				}
				if int(fp.meshSlot) >= len(r.meshes) {
					continue
				}
				mesh := r.meshes[fp.meshSlot]
				if mesh == nil || mesh.gpu == nil {
					continue
				}
				if !bound {
					pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
					bound = true
				}
				pid := int(fp.pipelineID & 1)
				masked := fp.src.Material.AlphaMode == render3d.AlphaMask
				pipeID := pid
				if masked {
					pipeID += len(r.foliageDepthPipes)
				}
				if pipeID != currentPipe {
					currentPipe = pipeID
					pipe := r.foliageDepthPipes[pid]
					if masked {
						pipe = r.foliageDepthMaskPipes[pid]
					}
					pass.SetPipeline(pipe)
				}
				pass.SetBindGroup(1, fp.draw.group)
				if masked && int(fp.matSlot) < len(r.materials) {
					if mat := r.materials[fp.matSlot]; mat != nil && mat.group != nil {
						pass.SetBindGroup(2, mat.group)
					}
				}
				mesh.gpu.DrawInstanced(pass, fp.instBuf, 0, fp.count)
			}
		}
	}
}
