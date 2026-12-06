package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func buildTerrainShaderPreludeWGSL(fallback bool) string {
	dirShadowWGSL := rebindGroup1(render3d.ShadowWGSLForGroup(render3d.LightGroup), 5, 6, 7)
	spotShadowWGSL := rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10)
	pointShadowWGSL := rebindGroup1(render3d.PointShadowWGSLForGroup(render3d.LightGroup), 11, 12, 13)
	localLightsWGSL := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	if fallback {
		localLightsWGSL = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	}
	return render3d.CameraWGSL +
		render3d.LightWGSL + "\n" +
		localLightsWGSL + "\n" +
		render3d.FogWGSL + "\n" +
		render3d.FogCameraWGSL + "\n" +
		sceneEnvDeclWGSL + "\n" +
		dirShadowWGSL + "\n" +
		spotShadowWGSL + "\n" +
		pointShadowWGSL + "\n" +
		sceneTonemapWGSL + "\n" +
		render3d.TerrainMaterialBindingsWGSL + "\n" +
		render3d.TerrainVertexStageWGSL
}

const (
	terrainLitFragmentTailWGSL = `	var dir_vis: f32 = 1.0;
	if (scene_env.params.z > 0.5) {
		dir_vis = sample_directional_shadow(in.world_pos, geom_n);
	}
	var pt_vis: f32 = 1.0;
	if (scene_env.params.w > 0.5) {
		pt_vis = sample_point_shadow(in.world_pos, geom_n);
	}
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.extra.x > 0.5) {
		spot_vis = sample_spot_shadow_atlas(in.world_pos, geom_n);
	}
	let ao = textureSampleLevel(ssao_tex, ssao_samp, in.clip_pos.xy * scene_env.viewport.xy, 0.0).r;
	let lit = shade_pbr_clustered_layered_spots_ao(in.world_pos, n, view_dir, blend_albedo, blend_metallic, blend_roughness, dir_vis, pt_vis, spot_vis, in.clip_pos, 1u, ao);
	let fogged = apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog);
	let display = scene_tonemap_srgb(fogged, scene_env.params.x, scene_env.params.y);
	return vec4<f32>(display, 1.0);
}
`
	terrainLinearFragmentTailWGSL = `	var dir_vis: f32 = 1.0;
	if (scene_env.params.z > 0.5) {
		dir_vis = sample_directional_shadow(in.world_pos, geom_n);
	}
	var pt_vis: f32 = 1.0;
	if (scene_env.params.w > 0.5) {
		pt_vis = sample_point_shadow(in.world_pos, geom_n);
	}
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.extra.x > 0.5) {
		spot_vis = sample_spot_shadow_atlas(in.world_pos, geom_n);
	}
	let ao = textureSampleLevel(ssao_tex, ssao_samp, in.clip_pos.xy * scene_env.viewport.xy, 0.0).r;
	let lit = shade_pbr_clustered_layered_spots_ao(in.world_pos, n, view_dir, blend_albedo, blend_metallic, blend_roughness, dir_vis, pt_vis, spot_vis, in.clip_pos, 1u, ao);
	let fogged = apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog);
	return vec4<f32>(fogged, 1.0);
}
`
	terrainUnlitFragmentTailWGSL = `	return vec4<f32>(linear_to_srgb(blend_albedo), 1.0);
}
`
	terrainDepthFragmentTailWGSL = `	return aux_depth(in.world_pos);
}
`
	// terrainNormalFragmentTailWGSL writes the geometric normal, as the part shaders do, not the splat layers' normal-mapped one.
	terrainNormalFragmentTailWGSL = `	return aux_normal(geom_n);
}
`
	terrainObjectIDFragmentTailWGSL = `	return aux_object_id(terrain_object.x);
}
`
	// terrainObjectIDBindingsWGSL declares the per-terrain uniform the ShadingObjectID terrain pipeline reads its object's objectIDHash from, at group 3, which the other terrain pipelines leave unused.
	terrainObjectIDBindingsWGSL = `
@group(3) @binding(0) var<uniform> terrain_object: vec4<u32>;
`
)

// terrainObjectIDGroup is the bind group index of terrainObjectIDBindingsWGSL.
const terrainObjectIDGroup = 3

var (
	terrainShaderWGSL               = buildTerrainShaderPreludeWGSL(false) + render3d.TerrainFragmentBlendWGSL + terrainLitFragmentTailWGSL
	terrainLinearShaderWGSL         = buildTerrainShaderPreludeWGSL(false) + render3d.TerrainFragmentBlendWGSL + terrainLinearFragmentTailWGSL
	terrainUnlitShaderWGSL          = buildTerrainShaderPreludeWGSL(false) + render3d.TerrainFragmentBlendWGSL + terrainUnlitFragmentTailWGSL
	fallbackTerrainShaderWGSL       = buildTerrainShaderPreludeWGSL(true) + render3d.TerrainFragmentBlendWGSL + terrainLitFragmentTailWGSL
	fallbackTerrainLinearShaderWGSL = buildTerrainShaderPreludeWGSL(true) + render3d.TerrainFragmentBlendWGSL + terrainLinearFragmentTailWGSL
	fallbackTerrainUnlitShaderWGSL  = buildTerrainShaderPreludeWGSL(true) + render3d.TerrainFragmentBlendWGSL + terrainUnlitFragmentTailWGSL

	terrainDepthShaderWGSL            = buildTerrainShaderPreludeWGSL(false) + auxHelpersWGSL + render3d.TerrainFragmentBlendWGSL + terrainDepthFragmentTailWGSL
	terrainNormalShaderWGSL           = buildTerrainShaderPreludeWGSL(false) + auxHelpersWGSL + render3d.TerrainFragmentBlendWGSL + terrainNormalFragmentTailWGSL
	terrainObjectIDShaderWGSL         = buildTerrainShaderPreludeWGSL(false) + auxHelpersWGSL + terrainObjectIDBindingsWGSL + render3d.TerrainFragmentBlendWGSL + terrainObjectIDFragmentTailWGSL
	fallbackTerrainDepthShaderWGSL    = buildTerrainShaderPreludeWGSL(true) + auxHelpersWGSL + render3d.TerrainFragmentBlendWGSL + terrainDepthFragmentTailWGSL
	fallbackTerrainNormalShaderWGSL   = buildTerrainShaderPreludeWGSL(true) + auxHelpersWGSL + render3d.TerrainFragmentBlendWGSL + terrainNormalFragmentTailWGSL
	fallbackTerrainObjectIDShaderWGSL = buildTerrainShaderPreludeWGSL(true) + auxHelpersWGSL + terrainObjectIDBindingsWGSL + render3d.TerrainFragmentBlendWGSL + terrainObjectIDFragmentTailWGSL
)

func buildFoliageShaderPreludeWGSL(fallback bool) string {
	probeIBLWGSL := rebindProbeIBLDrawGroup(render3d.ProbeIBLWGSLForGroup(render3d.PBRDrawGroup))
	dirShadowWGSL := rebindGroup1(render3d.ShadowWGSLForGroup(render3d.LightGroup), 5, 6, 7)
	spotShadowWGSL := rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10)
	pointShadowWGSL := rebindGroup1(render3d.PointShadowWGSLForGroup(render3d.LightGroup), 11, 12, 13)
	localLightsWGSL := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	if fallback {
		localLightsWGSL = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	}

	return stripWGSLFunctions(render3d.CameraWGSL+
		render3d.LightWGSL+"\n"+
		localLightsWGSL+"\n"+
		render3d.FogWGSL+"\n"+
		render3d.FogCameraWGSL+"\n"+
		sceneEnvDeclWGSL+"\n"+
		probeIBLWGSL+"\n"+
		dirShadowWGSL+"\n"+
		spotShadowWGSL+"\n"+
		pointShadowWGSL+"\n"+
		sceneTonemapWGSL+`
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
@group(3) @binding(0) var base_tex: texture_2d<f32>;
@group(3) @binding(1) var base_samp: sampler;
@group(3) @binding(2) var mr_tex: texture_2d<f32>;
@group(3) @binding(3) var mr_samp: sampler;
@group(3) @binding(4) var occlusion_tex: texture_2d<f32>;
@group(3) @binding(5) var occlusion_samp: sampler;
@group(3) @binding(6) var emissive_tex: texture_2d<f32>;
@group(3) @binding(7) var emissive_samp: sampler;

struct FoliageVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) local_pos: vec3<f32>,
	@location(4) local_normal: vec3<f32>,
}

@vertex
fn vs_main(in: FoliageVertexIn) -> VertexOut {
	var out: VertexOut;
	let world = in.inst_m0 * in.pos.x + in.inst_m1 * in.pos.y + in.inst_m2 * in.pos.z + in.inst_m3;
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	let nx = cross(in.inst_m1.xyz, in.inst_m2.xyz);
	let ny = cross(in.inst_m2.xyz, in.inst_m0.xyz);
	let nz = cross(in.inst_m0.xyz, in.inst_m1.xyz);
	let det_sign = select(1.0, -1.0, dot(in.inst_m0.xyz, nx) < 0.0);
	out.world_normal = (nx * in.normal.x + ny * in.normal.y + nz * in.normal.z) * det_sign;
	out.uv = in.uv * pbr_draw.uv_transform.xy + pbr_draw.uv_transform.zw;
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
`+triplanarWeightsWGSL+baseColorSampleWGSL+pbrMapsSampleWGSL, sceneUnusedWGSLFunctions...)
}

var (
	foliageShaderWGSL                            = buildFoliageShaderPreludeWGSL(false) + litFragmentBodyWGSL + litFragmentTailWGSL
	foliageLinearShaderWGSL                      = buildFoliageShaderPreludeWGSL(false) + litFragmentBodyWGSL + linearFragmentTailWGSL
	foliageMaterialUnlitShaderWGSL               = buildFoliageShaderPreludeWGSL(false) + materialUnlitFragmentBodyWGSL + litFragmentTailWGSL
	foliageMaterialUnlitLinearShaderWGSL         = buildFoliageShaderPreludeWGSL(false) + materialUnlitFragmentBodyWGSL + linearFragmentTailWGSL
	foliageUnlitShaderWGSL                       = buildFoliageShaderPreludeWGSL(false) + unlitFragmentBodyWGSL
	fallbackFoliageShaderWGSL                    = buildFoliageShaderPreludeWGSL(true) + litFragmentBodyWGSL + litFragmentTailWGSL
	fallbackFoliageLinearShaderWGSL              = buildFoliageShaderPreludeWGSL(true) + litFragmentBodyWGSL + linearFragmentTailWGSL
	fallbackFoliageMaterialUnlitShaderWGSL       = buildFoliageShaderPreludeWGSL(true) + materialUnlitFragmentBodyWGSL + litFragmentTailWGSL
	fallbackFoliageMaterialUnlitLinearShaderWGSL = buildFoliageShaderPreludeWGSL(true) + materialUnlitFragmentBodyWGSL + linearFragmentTailWGSL
	fallbackFoliageUnlitShaderWGSL               = buildFoliageShaderPreludeWGSL(true) + unlitFragmentBodyWGSL

	foliageDepthShaderWGSL            = buildFoliageShaderPreludeWGSL(false) + depthFragmentBodyWGSL
	foliageNormalShaderWGSL           = buildFoliageShaderPreludeWGSL(false) + normalFragmentBodyWGSL
	foliageObjectIDShaderWGSL         = buildFoliageShaderPreludeWGSL(false) + objectIDFragmentBodyWGSL
	fallbackFoliageDepthShaderWGSL    = buildFoliageShaderPreludeWGSL(true) + depthFragmentBodyWGSL
	fallbackFoliageNormalShaderWGSL   = buildFoliageShaderPreludeWGSL(true) + normalFragmentBodyWGSL
	fallbackFoliageObjectIDShaderWGSL = buildFoliageShaderPreludeWGSL(true) + objectIDFragmentBodyWGSL
)

type gpuTerrainChunk struct {
	rev  uint64
	mesh *render3d.GPUMesh
}

type gpuFoliagePart struct {
	src        FoliagePart
	meshSlot   uint32
	matSlot    uint32
	hasMesh    bool
	hasMat     bool
	pipelineID uint32
	draw       partDraw
	instBuf    *render3d.InstanceBuffer
	count      uint32
}

type gpuTerrainFoliage struct {
	src   *TerrainFoliage
	parts []gpuFoliagePart
}

type gpuTerrain struct {
	src           *Terrain
	lod           *world3d.TerrainLOD
	gpuMat        *render3d.GPUTerrainMaterial
	worldMat      math3d.Mat4
	splatRev      uint64
	uniformRev    uint64
	chunks        map[world3d.ChunkCoord]gpuTerrainChunk
	visibleChunks []*render3d.GPUMesh
	foliage       []gpuTerrainFoliage
	// idBuf and idGroup hold the terrain's objectIDHash at terrainObjectIDGroup, made with the ShadingObjectID terrain pipeline.
	idBuf   *gpu.Buffer
	idGroup *gpu.BindGroup
}

func (r *Renderer) hasFoliage() bool {
	for _, t := range r.built.TerrainList {
		if t != nil && len(t.Foliage) > 0 {
			return true
		}
	}
	return false
}

func (r *Renderer) hasTransparentFoliage() bool {
	for i := range r.terrains {
		for j := range r.terrains[i].foliage {
			for k := range r.terrains[i].foliage[j].parts {
				p := &r.terrains[i].foliage[j].parts[k]
				if p.count > 0 && p.src.Material.AlphaMode == render3d.AlphaBlend {
					return true
				}
			}
		}
	}
	return false
}

func (r *Renderer) setupTerrains(label string, opts RendererOptions) error {
	if len(r.built.TerrainList) == 0 {
		return nil
	}
	var err error
	if r.terrainLayout, err = render3d.TerrainMaterialBindGroupLayout(nil, r.dev); err != nil {
		return fmt.Errorf("scenemodel: terrain layout: %w", err)
	}
	var zeroProbe render3d.ProbeIBLUniform
	zeroProbe.Encode(r.probeScratch[:])
	skyTex := r.dummyCube.Texture()
	if r.iblCube != nil {
		skyTex = r.iblCube.Texture()
	}

	r.terrains = make([]gpuTerrain, len(r.built.TerrainList))
	for ti, t := range r.built.TerrainList {
		if t == nil {
			continue
		}
		mat := t.Material
		worldMat := math3d.Mat4Identity()
		if t.Node != nil {
			worldMat = t.Node.WorldMatrix()
		}
		mat.Model = worldMat
		gpuMat, err := render3d.NewGPUTerrainMaterial(nil, r.dev, mat, render3d.TerrainMaterialUpload{
			Label:    fmt.Sprintf("%s.terrain.%s", label, t.Object),
			Mipmaps:  true,
			Retained: opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: terrain %q material: %w", t.Object, err)
		}
		// Assign incrementally into r.terrains so r.Close() cleans up every created resource on partial failure.
		gt := &r.terrains[ti]
		*gt = gpuTerrain{
			src:        t,
			lod:        t.LOD,
			gpuMat:     gpuMat,
			worldMat:   worldMat,
			splatRev:   t.splatRev,
			uniformRev: t.uniformRev,
			chunks:     make(map[world3d.ChunkCoord]gpuTerrainChunk),
		}
		if len(t.Foliage) > 0 {
			gt.foliage = make([]gpuTerrainFoliage, len(t.Foliage))
			for fi, fl := range t.Foliage {
				if fl == nil {
					continue
				}
				gf := &gt.foliage[fi]
				*gf = gpuTerrainFoliage{
					src:   fl,
					parts: make([]gpuFoliagePart, len(fl.Parts)),
				}
				for pi, fp := range fl.Parts {
					gp := &gf.parts[pi]
					gp.src = fp
					gp.pipelineID = DrawPipeline(fp.Material)

					matSlot, _, err := r.acquireMaterial(t.Object, makeMaterialResKey(r.built, fp.materialKey, fp.MaterialID, &fp.Material), &fp.Material, handleRef{}, false)
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q material: %w", t.Object, fl.Name, err)
					}
					gp.matSlot = matSlot
					gp.hasMat = true

					meshSlot, _, err := r.acquireMesh(t.Object, makeMeshResKey(r.built, fp.meshKey, fp.MeshID, false), fp.Mesh, nil, false, false, handleRef{}, false)
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q mesh: %w", t.Object, fl.Name, err)
					}
					gp.meshSlot = meshSlot
					gp.hasMesh = true

					u := foliageDrawUniform(&fp.Part)
					u.ObjectID = objectIDHash(t.Object)
					drawBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.draw", label, ti, fi, pi),
						Size:     render3d.PBRDrawUniformSize,
						Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
						Data:     encodeDrawUniform(&u, &fp.Material, r.drawScratch[:]),
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q draw buffer: %w", t.Object, fl.Name, err)
					}
					gp.draw.drawBuf = drawBuf
					r.residentBufferBytes += render3d.PBRDrawUniformSize

					probeBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.probe", label, ti, fi, pi),
						Size:     render3d.ProbeIBLUniformSize,
						Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
						Data:     r.probeScratch[:],
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q probe buffer: %w", t.Object, fl.Name, err)
					}
					gp.draw.probeBuf = probeBuf
					r.residentBufferBytes += render3d.ProbeIBLUniformSize

					if err := r.rebindPartDraw(&gp.draw, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q bind group: %w", t.Object, fl.Name, err)
					}
					capHint := 64
					if fl.Field != nil && fl.Field.TotalCount() > capHint {
						capHint = min(fl.Field.TotalCount(), 4096)
					}
					instBuf, err := render3d.NewInstanceBuffer(nil, r.dev, render3d.InstanceBufferOptions{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.inst", label, ti, fi, pi),
						Capacity: capHint,
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q instance buffer: %w", t.Object, fl.Name, err)
					}
					gp.instBuf = instBuf
				}
			}
		}
	}
	return nil
}

func foliageDrawUniform(p *Part) render3d.PBRDrawUniform {
	m := &p.Material
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor:          m.BaseColor.XYZ(),
		Metallic:           m.Metallic,
		Roughness:          m.Roughness,
		Emissive:           m.Emissive,
		Clearcoat:          m.Clearcoat,
		ClearcoatRoughness: m.ClearcoatRoughness,
	})
	u.BaseColor.W = min(max(m.BaseColor.W, 0), 1)
	if m.AlphaMode == render3d.AlphaMask {
		u.PBRParams.Z = sanitizeAlphaCutoff(m.AlphaCutoff)
	}
	if m.DoubleSided {
		u.PBRParams.W = 1
	}
	if m.AlphaMode == render3d.AlphaBlend {
		u.Emissive.W = 1
	}
	u.AlphaHash = m.AlphaHash && m.AlphaMode != render3d.AlphaBlend
	u.UVTransform = sanitizeUVTransform(m.UVTransform)
	u.Triplanar = m.Triplanar
	return u
}

func (r *Renderer) createTerrainPipelines(s Shading) error {
	if len(r.built.TerrainList) == 0 {
		return nil
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	src, suffix := terrainShaderWGSL, ""
	if fallback {
		src, suffix = fallbackTerrainShaderWGSL, ".fallback"
	}
	if opts.LinearOutput && s == ShadingLit {
		if fallback {
			src, suffix = fallbackTerrainLinearShaderWGSL, ".fallback.linear"
		} else {
			src, suffix = terrainLinearShaderWGSL, ".linear"
		}
	} else if s != ShadingLit {
		var storage, uniform string
		switch s {
		case ShadingUnlit:
			storage, uniform = terrainUnlitShaderWGSL, fallbackTerrainUnlitShaderWGSL
		case ShadingDepth:
			storage, uniform = terrainDepthShaderWGSL, fallbackTerrainDepthShaderWGSL
		case ShadingNormal:
			storage, uniform = terrainNormalShaderWGSL, fallbackTerrainNormalShaderWGSL
		case ShadingObjectID:
			storage, uniform = terrainObjectIDShaderWGSL, fallbackTerrainObjectIDShaderWGSL
		}
		src, suffix = storage, "."+s.String()
		if fallback {
			src, suffix = uniform, ".fallback."+s.String()
		}
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s terrain shader: %w", s, err)
	}
	colorFormat := r.colorFormatFor(s)
	sampleCount := r.sampleCountFor(s)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := []*gpu.BindGroupLayout{
		render3d.CameraGroup:          r.cam.Layout(),
		render3d.LightGroup:           r.sceneLayout,
		render3d.TerrainMaterialGroup: r.terrainLayout,
	}
	if s == ShadingObjectID {
		if err := r.ensureTerrainObjectIDGroups(); err != nil {
			return err
		}
		layouts = append(layouts, r.terrainIDLayout)
	}
	pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         fmt.Sprintf("%s.terrain.pipeline%s", label, suffix),
		Layouts:       layouts,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFormat, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: colorFormat, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   sampleCount,
		Retained:      opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: %s terrain pipeline: %w", s, err)
	}
	r.terrainPipes[s] = pipe

	if !r.hasFoliage() {
		return nil
	}
	fSrc, fSuffix := foliageShaderWGSL, ""
	fUnlitSrc, fUnlitSuffix := foliageMaterialUnlitShaderWGSL, ".mat_unlit"
	if fallback {
		fSrc, fSuffix = fallbackFoliageShaderWGSL, ".fallback"
		fUnlitSrc, fUnlitSuffix = fallbackFoliageMaterialUnlitShaderWGSL, ".fallback.mat_unlit"
	}
	if opts.LinearOutput && s == ShadingLit {
		if fallback {
			fSrc, fSuffix = fallbackFoliageLinearShaderWGSL, ".fallback.linear"
			fUnlitSrc, fUnlitSuffix = fallbackFoliageMaterialUnlitLinearShaderWGSL, ".fallback.linear.mat_unlit"
		} else {
			fSrc, fSuffix = foliageLinearShaderWGSL, ".linear"
			fUnlitSrc, fUnlitSuffix = foliageMaterialUnlitLinearShaderWGSL, ".linear.mat_unlit"
		}
	} else if s != ShadingLit {
		var storage, uniform string
		switch s {
		case ShadingUnlit:
			storage, uniform = foliageUnlitShaderWGSL, fallbackFoliageUnlitShaderWGSL
		case ShadingDepth:
			storage, uniform = foliageDepthShaderWGSL, fallbackFoliageDepthShaderWGSL
		case ShadingNormal:
			storage, uniform = foliageNormalShaderWGSL, fallbackFoliageNormalShaderWGSL
		case ShadingObjectID:
			storage, uniform = foliageObjectIDShaderWGSL, fallbackFoliageObjectIDShaderWGSL
		}
		fSrc, fSuffix = storage, "."+s.String()
		if fallback {
			fSrc, fSuffix = uniform, ".fallback."+s.String()
		}
		fUnlitSrc, fUnlitSuffix = fSrc, fSuffix
	}
	fMod, err := gpu.CompileWGSL(fSrc)
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s foliage shader: %w", s, err)
	}
	fUnlitMod := fMod
	if s == ShadingLit {
		fUnlitMod, err = gpu.CompileWGSL(fUnlitSrc)
		if err != nil {
			return fmt.Errorf("scenemodel: compile %s unlit-material foliage shader: %w", s, err)
		}
	}
	fLayouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	fLayouts[render3d.CameraGroup] = r.cam.Layout()
	fLayouts[render3d.LightGroup] = r.sceneLayout
	fLayouts[render3d.PBRDrawGroup] = r.drawLayout
	fLayouts[BaseColorGroup] = r.texLayout
	ids := []int{0, 1, 2, 3, 4, 5, 6, 7}
	for _, t := range r.built.TerrainList {
		if t == nil {
			continue
		}
		for _, fl := range t.Foliage {
			if fl == nil {
				continue
			}
			for _, fp := range fl.Parts {
				if id := int(DrawPipeline(fp.Material)); !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	for _, id := range ids {
		blend := id&2 != 0
		mod, pipeSuffix := fMod, fSuffix
		if id&unlitPipeline != 0 {
			mod, pipeSuffix = fUnlitMod, fUnlitSuffix
		}
		cull, depth := pipelineState(id, depthFormat)
		target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
		if blend {
			target.Blend = gpu.BlendAlpha()
		}
		fp, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.foliage.pipeline.%d%s", label, id, pipeSuffix),
			Layouts:       fLayouts,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
			DepthStencil:  depth,
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   sampleCount,
			Retained:      opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: %s foliage pipeline %d: %w", s, id, err)
		}
		r.foliagePipes[s][id] = fp
	}
	return nil
}

func (r *Renderer) prepareTerrains(cam *scene3d.Camera, probeSet render3d.ReflectionProbeSet, skyCube *render3d.GPUCubemap, skyTex *gpu.Texture, envIBL float32, writeGPU bool) error {
	if len(r.terrains) == 0 || !writeGPU {
		return nil
	}
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		t := gt.src
		gt.visibleChunks = gt.visibleChunks[:0]
		clearFoliage := func() {
			for fi := range gt.foliage {
				for pi := range gt.foliage[fi].parts {
					gt.foliage[fi].parts[pi].count = 0
				}
			}
		}
		if t == nil || t.Node == nil || t.LOD == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			clearFoliage()
			continue
		}

		worldMat := t.Node.WorldMatrix()
		if !mat4Finite(worldMat) {
			clearFoliage()
			continue
		}
		localCamPos := cam.Pos
		if worldMat != math3d.Mat4Identity() {
			inv, ok := worldMat.Inverse()
			if !ok || !mat4Finite(inv) {
				clearFoliage()
				continue
			}
			localCamPos = inv.TransformPoint(cam.Pos)
		}

		// If the caller replaced t.LOD in place (for example when swapping in a
		// newly loaded heightmap), drop cached chunk meshes so restarting chunk
		// revisions never alias stale GPU buffers.
		if gt.lod != t.LOD {
			for k, ch := range gt.chunks {
				if ch.mesh != nil {
					_ = ch.mesh.Close()
				}
				delete(gt.chunks, k)
			}
			gt.lod = t.LOD
		}

		if t.splatRev != gt.splatRev {
			if err := gt.gpuMat.UpdateSplatMaps(r.dev, t.Material.SplatMap0, t.Material.SplatMap1); err != nil {
				// Splat map dimensions changed (e.g. from 1x1 default to painted map): recreate material in place.
				mat := t.Material
				mat.Model = worldMat
				nextMat, nerr := render3d.NewGPUTerrainMaterial(nil, r.dev, mat, render3d.TerrainMaterialUpload{
					Label:    fmt.Sprintf("%s.terrain.%s", r.label, t.Object),
					Mipmaps:  true,
					Retained: r.opts.Retained,
				})
				if nerr != nil {
					return fmt.Errorf("scenemodel: terrain %q recreate material: %w", t.Object, nerr)
				}
				_ = gt.gpuMat.Close()
				gt.gpuMat = nextMat
				gt.worldMat = worldMat
				gt.uniformRev = t.uniformRev
			}
			gt.splatRev = t.splatRev
		}
		if worldMat != gt.worldMat || t.uniformRev != gt.uniformRev {
			mat := t.Material
			mat.Model = worldMat
			if err := gt.gpuMat.UpdateUniforms(r.dev, mat); err != nil {
				return fmt.Errorf("scenemodel: terrain %q update uniforms: %w", t.Object, err)
			}
			gt.worldMat = worldMat
			gt.uniformRev = t.uniformRev
		}

		localFrustum := math3d.FrustumFromMat4(cam.ViewProj().Mul(worldMat))
		chunks := t.LOD.Update(localCamPos, &localFrustum)
		for _, ch := range chunks {
			if ch.Mesh == nil || len(ch.Mesh.Indices) == 0 {
				continue
			}
			cached, ok := gt.chunks[ch.Coord]
			if !ok || cached.rev != ch.Revision || cached.mesh == nil || !cached.mesh.Valid() {
				gm, err := render3d.UploadMesh(nil, r.dev, render3d.MeshFromTerrainMesh(*ch.Mesh), render3d.MeshUpload{
					Label:    fmt.Sprintf("%s.terrain.%s.chunk.%d.%d", r.label, t.Object, ch.Coord.X, ch.Coord.Z),
					Retained: r.opts.Retained,
				})
				if err != nil {
					return fmt.Errorf("scenemodel: terrain %q chunk (%d,%d): %w", t.Object, ch.Coord.X, ch.Coord.Z, err)
				}
				if cached.mesh != nil {
					_ = cached.mesh.Close()
				}
				cached = gpuTerrainChunk{rev: ch.Revision, mesh: gm}
				gt.chunks[ch.Coord] = cached
			}
			gt.visibleChunks = append(gt.visibleChunks, cached.mesh)
		}

		if len(gt.foliage) == 0 {
			continue
		}
		worldCenter := worldMat.TransformPoint(t.Heightmap.Bounds().Center())
		blend := render3d.ProbeBlendResult{SkyWeight: 1}
		var sh render3d.IrradianceSH
		hasLPG := false
		if !r.opts.DisableProbes {
			if len(probeSet.Probes) > 0 {
				blend = probeSet.SelectReflectionProbes(worldCenter)
			}
			sh, hasLPG = r.built.SampleLightProbes(worldCenter)
		}
		if !hasLPG {
			sh = r.built.Environment.IBLIrradiance.Scale(envIBL)
		}
		pu := render3d.NewProbeIBLUniform(sh, blend, skyCube, 1)
		pu.SkyWeight *= envIBL
		if !hasLPG && envIBL <= 0 && pu.Probe0Weight <= 0 && pu.Probe1Weight <= 0 {
			pu.Intensity = 0
		}
		tex0 := r.dummyCube.Texture()
		if blend.Primary != nil && blend.Primary.GPUCubemap != nil && blend.Primary.GPUCubemap.Valid() && pu.Probe0Weight > 0 {
			tex0 = blend.Primary.GPUCubemap.Texture()
		}
		tex1 := r.dummyCube.Texture()
		if blend.Secondary != nil && blend.Secondary.GPUCubemap != nil && blend.Secondary.GPUCubemap.Valid() && pu.Probe1Weight > 0 {
			tex1 = blend.Secondary.GPUCubemap.Texture()
		}
		pu.Encode(r.probeScratch[:])

		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			if gf.src == nil || gf.src.Field == nil {
				for pi := range gf.parts {
					gf.parts[pi].count = 0
				}
				continue
			}
			q := gf.src.Quality
			if q == (world3d.QualityProfile{}) {
				q = world3d.DefaultQualityProfile(world3d.QualityHigh)
			}
			r.foliageScratch = gf.src.Field.CollectVisible(localCamPos, localFrustum, q, r.foliageScratch[:0])
			if len(gf.src.Field.Layer.Instances) > 0 {
				r.foliageScratch = append(r.foliageScratch, gf.src.Field.Layer.ExplicitInstances(t.Heightmap)...)
			}
			if len(r.foliageScratch) == 0 {
				for pi := range gf.parts {
					gf.parts[pi].count = 0
				}
				continue
			}
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				r.foliageMatScratch = r.foliageMatScratch[:0]
				local := fp.src.LocalMatrix
				hasLocal := local != math3d.Mat4Identity()
				hasWorld := worldMat != math3d.Mat4Identity()
				for _, inst := range r.foliageScratch {
					m := inst.Transform
					if hasWorld {
						m = worldMat.Mul(m)
					}
					if hasLocal {
						m = m.Mul(local)
					}
					r.foliageMatScratch = append(r.foliageMatScratch, m)
				}
				if err := fp.instBuf.Upload(r.foliageMatScratch, nil, nil); err != nil {
					return fmt.Errorf("scenemodel: terrain %q foliage %q upload: %w", t.Object, gf.src.Name, err)
				}
				fp.count = fp.instBuf.Count()
				if err := r.rebindPartDraw(&fp.draw, tex0, tex1, skyTex); err != nil {
					return fmt.Errorf("scenemodel: terrain %q foliage %q bind probes: %w", t.Object, gf.src.Name, err)
				}
				r.dev.WriteBuffer(fp.draw.probeBuf, 0, r.probeScratch[:])
			}
		}
	}
	return nil
}

func (r *Renderer) drawTerrainsOpaque(pass *gpu.RenderPass) {
	if len(r.terrains) == 0 {
		return
	}
	pipe := r.terrainPipes[r.shading]
	if pipe != nil {
		boundHeader := false
		for ti := range r.terrains {
			gt := &r.terrains[ti]
			if len(gt.visibleChunks) == 0 || !gt.gpuMat.Valid() {
				continue
			}
			if !boundHeader {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
				pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
				boundHeader = true
			}
			gt.gpuMat.Bind(pass)
			if r.shading == ShadingObjectID {
				pass.SetBindGroup(terrainObjectIDGroup, gt.idGroup)
			}
			for _, chMesh := range gt.visibleChunks {
				chMesh.Draw(pass)
			}
		}
	}
	r.drawFoliage(pass, false)
}

func (r *Renderer) drawFoliage(pass *gpu.RenderPass, transparent bool) {
	if len(r.terrains) == 0 || r.foliagePipes[r.shading][0] == nil {
		return
	}
	boundHeader := false
	currentPipe := -1
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.count == 0 {
					continue
				}
				isBlend := fp.src.Material.AlphaMode == render3d.AlphaBlend
				if isBlend != transparent {
					continue
				}
				if int(fp.matSlot) >= len(r.materials) || int(fp.meshSlot) >= len(r.meshes) {
					continue
				}
				mat := r.materials[fp.matSlot]
				mesh := r.meshes[fp.meshSlot]
				// Foliage has no custom shader pipeline; a custom material's group only holds the defaults the auxiliary shadings use.
				if mat == nil || mat.group == nil || mat.custom != nil || mesh == nil || mesh.gpu == nil {
					continue
				}
				if !boundHeader {
					pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
					pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
					boundHeader = true
				}
				if int(fp.pipelineID) != currentPipe {
					currentPipe = int(fp.pipelineID)
					pass.SetPipeline(r.foliagePipes[r.shading][currentPipe])
				}
				pass.SetBindGroup(render3d.PBRDrawGroup, fp.draw.group)
				pass.SetBindGroup(BaseColorGroup, mat.group)
				mesh.gpu.DrawInstanced(pass, fp.instBuf, 0, fp.count)
			}
		}
	}
}

func (r *Renderer) closeTerrains() error {
	var err error
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for _, ch := range gt.chunks {
			if ch.mesh != nil {
				err = errors.Join(err, ch.mesh.Close())
			}
		}
		if gt.gpuMat != nil {
			err = errors.Join(err, gt.gpuMat.Close())
		}
		if gt.idGroup != nil {
			err = errors.Join(err, gt.idGroup.Close())
		}
		if gt.idBuf != nil {
			err = errors.Join(err, gt.idBuf.Close())
		}
		for fi := range gt.foliage {
			for pi := range gt.foliage[fi].parts {
				fp := &gt.foliage[fi].parts[pi]
				if fp.instBuf != nil {
					err = errors.Join(err, fp.instBuf.Close())
				}
				if fp.draw.group != nil {
					err = errors.Join(err, fp.draw.group.Close())
				}
				if fp.draw.drawBuf != nil {
					err = errors.Join(err, fp.draw.drawBuf.Close())
					if r.residentBufferBytes >= render3d.PBRDrawUniformSize {
						r.residentBufferBytes -= render3d.PBRDrawUniformSize
					} else {
						r.residentBufferBytes = 0
					}
				}
				if fp.draw.probeBuf != nil {
					err = errors.Join(err, fp.draw.probeBuf.Close())
					if r.residentBufferBytes >= render3d.ProbeIBLUniformSize {
						r.residentBufferBytes -= render3d.ProbeIBLUniformSize
					} else {
						r.residentBufferBytes = 0
					}
				}
				if fp.hasMesh {
					r.releaseMesh(fp.meshSlot, false)
					fp.hasMesh = false
				}
				if fp.hasMat {
					r.releaseMaterial(fp.matSlot)
					fp.hasMat = false
				}
			}
		}
	}
	for _, p := range r.terrainPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, set := range r.foliagePipes {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	if r.terrainLayout != nil {
		err = errors.Join(err, r.terrainLayout.Close())
	}
	if r.terrainIDLayout != nil {
		err = errors.Join(err, r.terrainIDLayout.Close())
	}
	return err
}

// ensureTerrainObjectIDGroups creates the terrainObjectIDGroup layout and, for each terrain, the uniform holding its objectIDHash and the bind group over it, the first time the ShadingObjectID terrain pipeline is made. It creates only what an earlier failed call left missing; closeTerrains closes them.
func (r *Renderer) ensureTerrainObjectIDGroups() error {
	if r.terrainIDLayout == nil {
		layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label:   r.label + ".terrain.id",
			Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform}},
		})
		if err != nil {
			return fmt.Errorf("scenemodel: terrain object ID layout: %w", err)
		}
		r.terrainIDLayout = layout
	}
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		if gt.src == nil {
			continue
		}
		if gt.idBuf == nil {
			var data [16]byte
			binary.LittleEndian.PutUint32(data[:], objectIDHash(gt.src.Object))
			buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    fmt.Sprintf("%s.terrain.%d.id", r.label, ti),
				Size:     uint64(len(data)),
				Usage:    gpu.UsageUniform,
				Data:     data[:],
				Retained: r.opts.Retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: terrain %q object ID buffer: %w", gt.src.Object, err)
			}
			gt.idBuf = buf
		}
		if gt.idGroup == nil {
			group, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
				Label:   fmt.Sprintf("%s.terrain.%d.id", r.label, ti),
				Layout:  r.terrainIDLayout,
				Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: gt.idBuf, Size: gt.idBuf.Size()}},
			})
			if err != nil {
				return fmt.Errorf("scenemodel: terrain %q object ID bind group: %w", gt.src.Object, err)
			}
			gt.idGroup = group
		}
	}
	return nil
}

func mat4Finite(m math3d.Mat4) bool {
	for _, v := range m {
		if !isFinite32(v) {
			return false
		}
	}
	return true
}
