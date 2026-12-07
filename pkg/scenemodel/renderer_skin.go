package scenemodel

import (
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// partSkinState is what Renderer keeps to pose one skinned part. The part owns its mesh slot (meshResKey.skinned), whose vertex buffers (sm.gpu, sm.colored and sm.outlineGPU when present) poseSkinnedPart rewrites with the skinned vertices whenever the joint matrices change, so every pass that draws the mesh, the shadow, SSR and vertex-colored passes included, draws the pose.
type partSkinState struct {
	// joints is the scratch the frame's joint matrices are computed into.
	joints []math3d.Mat4
	// posed holds the joint matrices pos, nrm and bounds were skinned with; valid reports whether they were.
	posed []math3d.Mat4
	valid bool
	// pos and nrm are the skinned positions and normals in the drawable node's space (or world space when Skin.WorldSpace is true), and bounds their box.
	pos, nrm []math3d.Vec3
	bounds   math3d.AABB
	// mirrored reports that a WorldSpace skin's posed matrices flip triangle handedness.
	mirrored bool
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
	// morphGen, morphPos and morphNrm hold the CPU-blended morph vertices before skinning when a skinned part also has morph targets.
	morphGen uint64
	morphPos []math3d.Vec3
	morphNrm []math3d.Vec3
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
	changed := false
	morphChanged := p.morph != nil && (!s.valid || s.morphGen != d.morphGen)
	if !s.valid || morphChanged || !slices.Equal(s.joints, s.posed) {
		srcMesh := &p.Mesh
		if p.morph != nil {
			s.morphPos, s.morphNrm = evalMorphMeshCPU(p.morph, d.morphWeights, s.morphPos, s.morphNrm)
			morphed := p.Mesh
			morphed.Positions = s.morphPos
			if len(s.morphNrm) > 0 {
				morphed.Normals = s.morphNrm
			}
			srcMesh = &morphed
			s.morphGen = d.morphGen
		}
		s.pos, s.nrm, s.bounds = skinMesh(s.pos, s.nrm, srcMesh, p.Skin, s.joints)
		s.posed = append(s.posed[:0], s.joints...)
		s.mirrored = d.Skin.WorldSpace && len(s.joints) > 0 && s.joints[0].Mat3().Det() < 0
		s.valid = true
		s.dirty = true
		s.coloredDirty = true
		s.outlineDirty = true
		changed = true
	}
	var sm *sharedMesh
	if int(pr.meshSlot) < len(r.meshes) {
		sm = r.meshes[pr.meshSlot]
	}
	if writeGPU && sm != nil {
		if gm := sm.gpu; gm != nil && gm.Valid() && (s.dirty || gm != s.written) {
			m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: p.Mesh.UVs}
			s.verts = m.AppendVertexData(s.verts[:0])
			if len(s.verts) > 0 {
				r.dev.WriteBuffer(gm.VertexBuffer(), 0, s.verts)
			}
			s.written = gm
			s.dirty = false
		}
		if gcm := sm.colored; gcm != nil && gcm.Valid() && (s.coloredDirty || gcm != s.coloredWritten) {
			cm := render3d.ColoredMesh{Positions: s.pos, Normals: s.nrm, UVs: p.Mesh.UVs, Colors: p.VertexColors}
			s.verts = cm.AppendVertexData(s.verts[:0])
			if len(s.verts) > 0 {
				r.dev.WriteBuffer(gcm.VertexBuffer(), 0, s.verts)
			}
			s.coloredWritten = gcm
			s.coloredDirty = false
		}
		if om := sm.outlineGPU; om != nil && om.Valid() && (s.outlineDirty || om != s.outlineWritten) {
			m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: p.Mesh.UVs, Indices: p.Mesh.Indices}
			if smoothed, err := render3d.SmoothOutlineNormals(m); err == nil {
				m = smoothed
			}
			s.verts = m.AppendVertexData(s.verts[:0])
			if len(s.verts) > 0 {
				r.dev.WriteBuffer(om.VertexBuffer(), 0, s.verts)
			}
			s.outlineWritten = om
			s.outlineDirty = false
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

// partMirrored reports whether pr's triangle winding is inverted on screen.
func partMirrored(pr *partRecord, world math3d.Mat4) bool {
	if pr.skin != nil && pr.drawable != nil && pr.drawable.Skin != nil && pr.drawable.Skin.WorldSpace {
		return pr.skin.mirrored
	}
	return world.Mat3().Det() < 0
}
