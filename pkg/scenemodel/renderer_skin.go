package scenemodel

import (
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// partSkinState is what Renderer keeps to pose one skinned part. The part owns its mesh slot (meshResKey.skinned), whose vertex buffers (sm.gpu, sm.colored, sm.outlineGPU and the normal map's sm.tangents when present) poseSkinnedPart rewrites with the skinned vertices whenever the joint matrices change, so every pass that draws the mesh, the shadow, SSR and vertex-colored passes included, draws the pose.
type partSkinState struct {
	// joints is the scratch the frame's joint matrices are computed into.
	joints []math3d.Mat4
	// posed holds the joint matrices pos, nrm and bounds were skinned with; valid reports whether they were.
	posed []math3d.Mat4
	valid bool
	// morphBase caches the part's morph targets over its Mesh (partMorphCached), so posing a morphed part every frame does not derive them again.
	morphBase morphBaseCache
	// pos and nrm are the skinned positions and normals in the drawable node's space (or world space when Skin.WorldSpace is true), and bounds their box.
	pos, nrm []math3d.Vec3
	bounds   math3d.AABB
	// tan holds the skinned tangents when the part's mesh has one per position (a normal-mapped part), empty otherwise.
	tan []math3d.Vec4
	// mirrored reports that the joint matrices pos was skinned with mirror most of the part's skin weight (jointsMirror), and jointWeight holds that weight per joint, summed once from the part's PartSkin.
	mirrored    bool
	jointWeight []float32
	// lastNodeWorld tracks d.Node.WorldMatrix() at the last node-bounds sync for WorldSpace skins.
	lastNodeWorld  math3d.Mat4
	nodeWorldValid bool
	// written is the uncolored mesh the skinned vertices were last written to; dirty reports that the pose changed since.
	written *render3d.GPUMesh
	dirty   bool
	// coloredWritten is the vertex-colored mesh the skinned vertices were last written to; coloredDirty reports that the pose changed since.
	coloredWritten *render3d.GPUColoredMesh
	coloredDirty   bool
	// outlineWritten tracks the smoothed outline mesh last updated for this skinned part; outlineDirty reports that the pose changed since.
	outlineWritten *render3d.GPUMesh
	outlineDirty   bool
	// tangentsWritten is the tangent buffer the skinned tangents were last written to; tangentsDirty reports that the pose changed since.
	tangentsWritten *gpu.Buffer
	tangentsDirty   bool
	// morphGen, morphPos and morphNrm hold the CPU-blended morph vertices before skinning when a skinned part also has morph targets, and morphTan the tangents generated for them when the part is normal-mapped.
	morphGen uint64
	morphPos []math3d.Vec3
	morphNrm []math3d.Vec3
	morphTan []math3d.Vec4
	// verts is the scratch the vertex data is encoded into.
	verts []byte
}

// newPartSkinState returns the posing state of a part, or nil when it is not skinned.
func newPartSkinState(skinned bool) *partSkinState {
	if !skinned {
		return nil
	}
	return &partSkinState{}
}

// poseSkinnedPart skins pr's mesh with its drawable's joints when they moved since the last frame, writes the vertices to the part's mesh when writeGPU is set, and returns the skinned bounds (in node space, or world space when Skin.WorldSpace is true) and whether the pose changed.
func (r *Renderer) poseSkinnedPart(pr *partRecord, writeGPU bool) (math3d.AABB, bool) {
	s, d, p := pr.skin, pr.drawable, pr.part
	s.joints = d.Skin.JointMatrices(s.joints, d.Node)
	return r.poseSkinnedMesh(s, d, &p.Material, &p.Mesh, p.Skin, p.VertexColors, partMorphCached(p, &s.morphBase), pr.meshSlot, writeGPU)
}

// poseSkinnedLOD skins coarser level li of pr's part with the joint matrices poseSkinnedPart computed for the frame and writes it to the level's mesh when writeGPU is set. Only the level the plan draws is posed, so a far character costs the skinning of its base, which bounds and shadows use, and of the level it is drawn with.
func (r *Renderer) poseSkinnedLOD(pr *partRecord, li int, writeGPU bool) {
	s, d, p := pr.lodSkins[li], pr.drawable, pr.part
	if li >= len(p.LODs) || li >= len(pr.lodSlots) || !pr.skin.valid {
		return
	}
	lv := &p.LODs[li]
	s.joints = append(s.joints[:0], pr.skin.posed...)
	mm := lv.morph
	if mm != nil && len(mm.Targets) != len(d.morphWeights) {
		mm = nil
	}
	r.poseSkinnedMesh(s, d, &p.Material, &lv.Mesh, lv.Skin, lv.VertexColors, mm, pr.lodSlots[li], writeGPU)
}

// poseSkinnedLODs poses the coarser level of every skinned part the plan draws with one, after LOD selection.
func (r *Renderer) poseSkinnedLODs(writeGPU bool) {
	for _, list := range [][]render3d.ResolvedDraw{r.plan.Opaque, r.plan.Transparent} {
		for _, rd := range list {
			if rd.LODIndex <= 0 || rd.PipelineID == fogVolumePipelineID {
				continue
			}
			if pr := r.partRecordFor(rd.ID); pr != nil && pr.skin != nil && rd.LODIndex < len(pr.lodSkins) && pr.lodSkins[rd.LODIndex] != nil {
				r.poseSkinnedLOD(pr, rd.LODIndex, writeGPU)
			}
		}
	}
}

// poseSkinnedMesh skins mesh, with the morph targets mm blended at d's weights first when mm is not nil, by the joint matrices in s.joints when they or the weights changed since s was last posed, writes the vertices to mesh slot slot when writeGPU is set, and returns the skinned bounds and whether the pose changed.
func (r *Renderer) poseSkinnedMesh(s *partSkinState, d *Drawable, mat *Material, mesh *render3d.Mesh, ps *PartSkin, colors []math3d.Vec4, mm *render3d.MorphMesh, slot uint32, writeGPU bool) (math3d.AABB, bool) {
	changed := false
	morphChanged := mm != nil && (!s.valid || s.morphGen != d.morphGen)
	if !s.valid || morphChanged || !slices.Equal(s.joints, s.posed) {
		srcMesh := mesh
		if mm != nil {
			s.morphPos, s.morphNrm = evalMorphMeshCPU(mm, d.morphWeights, s.morphPos, s.morphNrm)
			morphed := *mesh
			morphed.Positions = s.morphPos
			if len(s.morphNrm) > 0 {
				morphed.Normals = s.morphNrm
			}
			// Morph targets carry no tangents, so a normal-mapped part regenerates them for the blended shape, as updateMorphAuxBuffers does for an unskinned one, keeping the rest tangents when that fails.
			if len(morphed.Tangents) == len(morphed.Positions) {
				if nm, ok, err := withNormalMapTangents(morphed, mat, nil); err == nil && ok && len(nm.Tangents) == len(morphed.Positions) {
					s.morphTan = nm.Tangents
					morphed.Tangents = s.morphTan
				}
			}
			srcMesh = &morphed
			s.morphGen = d.morphGen
		}
		s.pos, s.nrm, s.bounds = skinMesh(s.pos, s.nrm, srcMesh, ps, s.joints)
		s.tan = skinTangents(s.tan, srcMesh, s.nrm, ps, s.joints)
		s.posed = append(s.posed[:0], s.joints...)
		if s.jointWeight == nil {
			s.jointWeight = skinWeightPerJoint(ps)
		}
		s.mirrored = jointsMirror(s.jointWeight, s.joints)
		s.valid = true
		s.dirty = true
		s.coloredDirty = true
		s.outlineDirty = true
		s.tangentsDirty = true
		changed = true
	}
	var sm *sharedMesh
	if int(slot) < len(r.meshes) {
		sm = r.meshes[slot]
	}
	if writeGPU && sm != nil {
		if gm := sm.gpu; gm != nil && gm.Valid() && (s.dirty || gm != s.written) {
			m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: mesh.UVs}
			s.verts = m.AppendVertexData(s.verts[:0])
			if len(s.verts) > 0 {
				r.dev.WriteBuffer(gm.VertexBuffer(), 0, s.verts)
			}
			s.written = gm
			s.dirty = false
		}
		if gcm := sm.colored; gcm != nil && gcm.Valid() && (s.coloredDirty || gcm != s.coloredWritten) {
			cm := render3d.ColoredMesh{Positions: s.pos, Normals: s.nrm, UVs: mesh.UVs, Colors: colors}
			s.verts = cm.AppendVertexData(s.verts[:0])
			if len(s.verts) > 0 {
				r.dev.WriteBuffer(gcm.VertexBuffer(), 0, s.verts)
			}
			s.coloredWritten = gcm
			s.coloredDirty = false
		}
		if om := sm.outlineGPU; om != nil && om.Valid() && (s.outlineDirty || om != s.outlineWritten) {
			m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: mesh.UVs, Indices: mesh.Indices}
			if smoothed, err := smoothOutlineMesh(m, sm.outlineWeights); err == nil {
				m = smoothed
			}
			s.verts = m.AppendVertexData(s.verts[:0])
			if len(s.verts) > 0 {
				r.dev.WriteBuffer(om.VertexBuffer(), 0, s.verts)
			}
			s.outlineWritten = om
			s.outlineDirty = false
		}
		if tb := sm.tangents; tb != nil && len(s.tan) == len(s.pos) && (s.tangentsDirty || tb != s.tangentsWritten) {
			s.verts = appendTangentData(s.verts[:0], s.tan)
			if uint64(len(s.verts)) == tb.Size() {
				r.dev.WriteBuffer(tb, 0, s.verts)
			}
			s.tangentsWritten = tb
			s.tangentsDirty = false
		}
	}
	return s.bounds, changed
}

// poseSkinnedParts poses every visible skinned part for the frame before anything reads their bounds, so the directional shadow fit, culling and probe sampling all see the pose. For WorldSpace skins (ObjectDoc.Skin), it also refreshes the skinned node's LocalBounds and any attached *scene3d.MeshCollider when the pose or node transform changed, so scene3d picking follows the pose.
func (r *Renderer) poseSkinnedParts(writeGPU bool) {
	var deformedBuf [][]math3d.Vec3
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		var (
			curDrawable *Drawable
			curBounds   math3d.AABB
			curSync     bool
		)
		flushWorldSkin := func() {
			if curDrawable != nil {
				if curSync {
					curDrawable.Skin.syncNodeBoundsWithDeformed(curBounds, deformedBuf)
				}
				curDrawable = nil
				deformedBuf = deformedBuf[:0]
			}
		}
		for pi := range he.parts {
			pr := &he.parts[pi]
			if pr.skin == nil {
				flushWorldSkin()
				continue
			}
			d := pr.drawable
			n := d.Node
			if n == nil || !n.EffectiveVisible() || !n.EffectiveEnabled() {
				flushWorldSkin()
				continue
			}
			bounds, changed := r.poseSkinnedPart(pr, writeGPU)
			if !d.Skin.WorldSpace {
				flushWorldSkin()
				continue
			}
			if d != curDrawable {
				flushWorldSkin()
				curDrawable = d
				curBounds = math3d.AABBEmpty()
				curSync = false
			}
			nw := n.WorldMatrix()
			if !pr.skin.nodeWorldValid || pr.skin.lastNodeWorld != nw {
				pr.skin.lastNodeWorld = nw
				pr.skin.nodeWorldValid = true
				changed = true
			}
			if changed {
				curSync = true
			}
			curBounds = curBounds.Union(bounds)
			deformedBuf = append(deformedBuf, pr.skin.pos)
		}
		flushWorldSkin()
	}
}

// partMirrored reports whether pr's triangle winding is inverted on screen, drawn with the model matrix world. A skinned vertex reaches the screen through world times its joint matrices, so a skinned part is mirrored when exactly one of world and its joints mirrors; for a WorldSpace skin world is identity and the joints decide alone. One draw has one front face, so a part whose skin weight spans mirrored and unmirrored joints takes the winding of the joints carrying most of it (jointsMirror).
func partMirrored(pr *partRecord, world math3d.Mat4) bool {
	worldMirrored := world.Mat3().Det() < 0
	if pr.skin != nil && pr.drawable != nil && pr.drawable.Skin != nil {
		return pr.skin.mirrored != worldMirrored
	}
	return worldMirrored
}
