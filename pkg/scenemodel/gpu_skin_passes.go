package scenemodel

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// CPUSkinReason is why a [Renderer] skins a part on the CPU instead of in the vertex stage. It indexes [FramePrepStats.CPUSkinnedBy].
type CPUSkinReason uint8

const (
	// CPUSkinDisabled: [RendererOptions.DisableGPUSkinning] is set.
	CPUSkinDisabled CPUSkinReason = iota
	// CPUSkinDevice: the device has no 32-bit float textures, the skeleton has more joints than a bone texture holds, or the part's buffers could not be made.
	CPUSkinDevice
	// CPUSkinMorph: the part or one of its LOD levels has morph targets.
	CPUSkinMorph
	// CPUSkinCloth: the part is simulated as cloth.
	CPUSkinCloth
	// CPUSkinCollider: the drawable or its skin has a scene3d.MeshCollider that follows the posed triangles.
	CPUSkinCollider
	// CPUSkinTransmission: the material transmits light.
	CPUSkinTransmission
	// CPUSkinLightmap: the part is drawn with a baked lightmap.
	CPUSkinLightmap
	// CPUSkinShader: the material has its own shader or shader graph.
	CPUSkinShader
	// CPUSkinMaterial: the material uses a shading model or maps without a skinned pipeline, such as sheen, clearcoat maps, detail maps, matcap or wireframe.
	CPUSkinMaterial
	// CPUSkinShadow: a variance, contact or colored shadow is on, whose passes have no skinned caster.
	CPUSkinShadow
	// CPUSkinLODMaterial: a coarser LOD level that has its own material, or a drawable of a coarser level only (Drawable.LODLevel), is drawn.
	CPUSkinLODMaterial
	// CPUSkinReasonCount is the number of reasons.
	CPUSkinReasonCount

	// cpuSkinNone is what cpuSkinReason returns for a part the GPU can skin.
	cpuSkinNone = CPUSkinReasonCount
)

// String returns a short lower-case name of the reason.
func (c CPUSkinReason) String() string {
	names := [CPUSkinReasonCount]string{"disabled", "device", "morph", "cloth", "collider", "transmission", "lightmap", "shader", "material", "shadow", "lod_material"}
	if c < CPUSkinReasonCount {
		return names[c]
	}
	return fmt.Sprintf("CPUSkinReason(%d)", uint8(c))
}

func (r *Renderer) countCPUSkinned(reason CPUSkinReason) {
	r.cpuSkinnedParts++
	r.cpuSkinnedBy[reason]++
}

// cpuSkinReason returns why pr cannot be skinned in the vertex stage with render3d.GPUBoneTexture, or cpuSkinNone when it can. It reads runtime state, so a part changes path when, for example, a shadow without skinned casters is turned on.
func (r *Renderer) cpuSkinReason(pr *partRecord) CPUSkinReason {
	if r.opts.DisableGPUSkinning {
		return CPUSkinDisabled
	}
	if r.dev == nil || !r.dev.SupportsFormat(gpu.FormatRGBA32Float) || pr.part == nil || pr.part.Skin == nil || pr.drawable == nil || pr.drawable.Skin == nil {
		return CPUSkinDevice
	}
	if n := len(pr.drawable.Skin.Joints); n == 0 || n > render3d.MaxBoneTextureJoints {
		return CPUSkinDevice
	}
	if pr.cloth != nil {
		return CPUSkinCloth
	}
	if partMorph(pr.part) != nil || partHasLODMorph(pr.part) {
		return CPUSkinMorph
	}
	if hasNodeMeshCollider(pr.drawable.Node) || hasNodeMeshCollider(pr.drawable.Skin.Node) {
		return CPUSkinCollider
	}
	if pr.trans {
		return CPUSkinTransmission
	}
	if pr.draw.lm != nil {
		return CPUSkinLightmap
	}
	if int(pr.matSlot) < len(r.materials) {
		if mat := r.materials[pr.matSlot]; mat != nil && (mat.custom != nil || mat.nodeShader != nil) {
			return CPUSkinShader
		}
	}
	m := &pr.part.Material
	if drawsFeatures(m) || drawsClearcoatMaps(m) || hasPerMaterialShading(m) || (drawsSurfaceMaps(m) && !drawsToon(m)) || pr.drawsSlotUVs() {
		return CPUSkinMaterial
	}
	if r.vsmShadow != nil || r.hasContactShadows() || (r.transShadow != nil && isColoredShadowCaster(m)) {
		return CPUSkinShadow
	}
	return cpuSkinNone
}

// gpuSkinned reports whether the GPU skins level lod of pr this frame.
func (pr *partRecord) gpuSkinned(lod int) bool {
	return pr.skin != nil && pr.skin.gpuActive() && !pr.isUnskinnedLOD(lod)
}

// meshFor returns the mesh the GPU skins for level lod, the finest one while the level has none.
func (s *partSkinState) meshFor(lod int) *gpuSkinMesh {
	if lod > 0 && lod < len(s.lodGPUMeshes) && s.lodGPUMeshes[lod] != nil && s.lodGPUMeshes[lod].valid() {
		return s.lodGPUMeshes[lod].gpu
	}
	return s.gpuMesh
}

// outlineMeshFor returns the outline mesh the GPU skins for level lod, or nil when it has none.
func (s *partSkinState) outlineMeshFor(lod int) *gpuSkinMesh {
	lod = max(lod, 0)
	if lod >= len(s.outlines) || s.outlines[lod].entry == nil || !s.outlines[lod].entry.valid() {
		return nil
	}
	return s.outlines[lod].entry.gpu
}

// bindDraw sets bg, a group ensurePartGPUSkinDrawGroupWithClip made, at group with the bones of the frame's pose.
func (s *partSkinState) bindDraw(pass *gpu.RenderPass, group uint32, bg *gpu.BindGroup) {
	s.boneTex.MarkBound()
	pass.SetBindGroup(group, bg, s.boneTex.DynamicOffset())
}

func skinnedMeshTriangles(m *gpuSkinMesh) uint32 {
	if m.Indexed() {
		return m.IndexCount() / 3
	}
	return m.VertexCount() / 3
}

// ensureGPUSkinOutline acquires the shared smoothed outline mesh of level li of an outlined part, caching and reference-counting it across instances with identical rest geometry, skinning weights and outline width weights. The CPU path smooths the posed normals; here the rest normals are smoothed and then skinned, which gives the same normals where the pose is rigid: smoothing weights a face's normal by its corner angle, which a bend or stretch between joints changes, and vertices sharing a position may have different weights.
func (r *Renderer) ensureGPUSkinOutline(pr *partRecord, li int) error {
	_, err := r.ensureGPUSkinOutlineAsync(pr, li, handleRef{}, false, nil)
	return err
}

func (r *Renderer) ensureGPUSkinOutlineAsync(pr *partRecord, li int, waiter handleRef, allowAsync bool, onReady func()) (int, error) {
	if !pr.hasOutline || pr.isUnskinnedLOD(li) {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	s := pr.skin
	outCh := outlineChannel(&pr.part.Material, true)
	if li < len(s.outlines) && s.outlines[li].entry != nil && s.outlines[li].channel == outCh && s.outlines[li].entry.valid() {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	if pr.part.dropped != nil {
		return 0, ErrDataDropped
	}
	mesh, ps, colors := &pr.part.Mesh, pr.part.Skin, pr.part.VertexColors
	if li > 0 {
		if li >= len(pr.part.LODs) {
			if onReady != nil {
				onReady()
			}
			return 0, nil
		}
		mesh, ps, colors = &pr.part.LODs[li].Mesh, pr.part.LODs[li].Skin, pr.part.LODs[li].VertexColors
	}
	if ps == nil || len(mesh.Positions) == 0 {
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	weights := outlineVertexWeights(colors, outCh, len(mesh.Positions))
	key := r.makeGPUSkinMeshKey(pr, li, mesh, ps, nil, true, outCh, weights)
	if li < len(s.outlines) && s.outlines[li].entry != nil && s.outlines[li].key == key && s.outlines[li].entry.valid() {
		s.outlines[li].channel = outCh
		if onReady != nil {
			onReady()
		}
		return 0, nil
	}
	restMesh := *mesh
	partSkin := ps
	jointCount := len(pr.drawable.Skin.Joints)
	uvSet := s.uvSet
	entry, pending, err := r.acquireSharedGPUSkinMeshAsync(
		key,
		fmt.Sprintf("%s.gpu_skin.%s.outline%d", r.label, pr.drawable.Object, li),
		false,
		waiter,
		allowAsync,
		func() (render3d.SkinnedMesh, error) {
			rest := withVertexUVs(restMesh, uvSet)
			smoothed, sErr := smoothOutlineMesh(rest, weights)
			if sErr != nil {
				smoothed = rest
			}
			return partToFullSkinnedMesh(&smoothed, partSkin, nil, jointCount), nil
		},
		onReady,
	)
	if err != nil {
		return 0, err
	}
	for len(s.outlines) <= li {
		s.outlines = append(s.outlines, gpuSkinOutline{})
	}
	if old := s.outlines[li].entry; old != nil {
		_ = r.releaseSharedGPUSkinMesh(old)
	}
	s.outlines[li] = gpuSkinOutline{entry: entry, key: key, channel: outCh}
	return pending, nil
}

// skinnedPassDraw is partDrawPipelineAndGroup for a part the GPU skins: the skinned variant of the pipeline pr draws with in place of base, and the draw group that also holds its bones, to bind with bindDraw. Both are nil when either cannot be made.
func (r *Renderer) skinnedPassDraw(pr *partRecord, pd *partDraw, rd render3d.ResolvedDraw, base *gpu.Pipeline) (*gpu.Pipeline, *gpu.BindGroup) {
	pipe, _ := r.partDrawPipelineAndGroup(nil, pr, pd, rd.MeshID, base)
	if pipe = r.skinnedPipeline(pipe); pipe == nil {
		return nil, nil
	}
	slot := 0
	if rd.LODSecondary {
		slot = 1
	}
	bg, err := r.ensurePartGPUSkinDrawGroupWithClip(pr.skin, pd, slot, r.partDrawPreparedClip(pd))
	if err != nil || bg == nil {
		return nil, nil
	}
	return pipe, bg
}

// skinnedPipeline returns the variant of base, a pipeline drawing a part's own vertex buffer, that reads a render3d.GPUFullSkinnedMesh and skins it with the bones at bindings 6 and 7 of the part's draw group (ensureGPUSkinDrawLayout). It is derived from base's description on first use, so every pass that records its pipelines (sceneClipState.recordDesc) can draw GPU-skinned parts. It returns nil when base was not recorded or the variant cannot be made.
func (r *Renderer) skinnedPipeline(base *gpu.Pipeline) *gpu.Pipeline {
	if base == nil || r.dev == nil || r.dev.IsLost() || r.closed || (r.cx != nil && r.cx.Disposed()) {
		return nil
	}
	if p := r.clip.skinned[base]; p != nil {
		if p.Valid() {
			return p
		}
		r.clip.pruneSkinned(base)
	}
	desc, ok := r.clip.descs[base]
	if !ok {
		return nil
	}
	src, ok := wgslSourceForModule(desc.Vertex.Module)
	if !ok {
		return nil
	}
	skinLayout, err := r.ensureGPUSkinDrawLayout()
	if err != nil {
		return nil
	}
	layouts := append([]*gpu.BindGroupLayout(nil), desc.Layouts...)
	group := -1
	for i, l := range layouts {
		if l == r.drawLayout {
			layouts[i], group = skinLayout, i
		}
	}
	if group < 0 {
		return nil
	}
	// The outline shader reads its width weight from the length of the normal (smoothOutlineMesh).
	skinned, err := render3d.SkinVertexStageWGSL(src, desc.Vertex.EntryPoint, skinBoneWGSL(uint32(group)), desc.Vertex.EntryPoint == "vs_outline")
	if err != nil {
		return nil
	}
	mod, err := compileCachedWGSL(skinned)
	if err != nil {
		return nil
	}
	if desc.Fragment.Module == desc.Vertex.Module {
		desc.Fragment.Module = mod
	}
	desc.Vertex.Module = mod
	desc.Layouts = layouts
	desc.VertexBuffers = []gpu.VertexBufferLayout{render3d.FullSkinnedVertexLayout()}
	desc.Label += ".gpu_skin"
	var p *gpu.Pipeline
	runInScopeScenemodel(r.cx, func() {
		p, err = r.dev.CreatePipeline(nil, desc)
	})
	if err != nil || p == nil {
		return nil
	}
	if r.clip.skinned == nil {
		r.clip.skinned = make(map[*gpu.Pipeline]*gpu.Pipeline)
	}
	r.clip.skinned[base] = p
	return p
}

// skinBoneWGSL declares the bones of a part's skinned draw group at group with the helpers render3d.SkinVertexStageWGSL calls, without the ones it does not.
func skinBoneWGSL(group uint32) string {
	return stripWGSLFunctions(render3d.BoneTextureWGSLAt(group, 6, 7),
		"bone_skin_position_at", "bone_skin_normal_at", "bone_skin_tangent_at",
		"bone_skin_position", "bone_skin_normal", "bone_skin_tangent")
}

// toonPartPipeline returns the cel-shading pipeline a lit part drawn with pipeline ID id uses, with the material group it binds in place of the shared one or nil to keep that, or a nil pipeline when it has not been made.
func (r *Renderer) toonPartPipeline(pr *partRecord, colored bool, id uint32) (*gpu.Pipeline, *gpu.BindGroup) {
	c, i := toonPipeIndex(colored), litPipeIndex(id)
	if mp := r.mtoonPartFor(pr.part); mp != nil && drawsMToonExtended(&pr.part.Material) {
		if p := r.mtoonPipes[c][i]; p != nil {
			return p, mp.group
		}
		return nil, nil
	}
	return r.toonPipes[c][i], nil
}

// gpuSkinCutout returns the mesh and alpha item i, whose skin gpuSkinShadowCaster returned, casts its shadow with when its material masks it or the clipping planes clip its shadow, and a nil mesh when it casts one without holes.
func (r *Renderer) gpuSkinCutout(i int, s *partSkinState) (render3d.ShadowCutoutMesh, render3d.ShadowCutout) {
	it := &r.items[i]
	pr := r.itemPartRecord(i)
	if pr == nil || pr.part == nil || int(it.MeshID) >= len(r.meshes) || r.meshes[it.MeshID] == nil {
		return nil, render3d.ShadowCutout{}
	}
	if _, _, clipped := r.partShadowClip(pr); it.Blend != render3d.BlendAlphaMask && !clipped {
		return nil, render3d.ShadowCutout{}
	}
	full := r.ensurePartGPUSkinFullMesh(pr)
	if full == nil {
		return nil, render3d.ShadowCutout{}
	}
	_, cut := r.shadowCutout(pr, r.meshes[it.MeshID])
	s.cutMesh = render3d.SkinnedShadowCutoutMesh{Mesh: full, Bones: s.boneTex, Colored: drawsVertexColors(pr.part)}
	return &s.cutMesh, cut
}
