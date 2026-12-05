package scenemodel

import (
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// partSkinState is what Renderer keeps to pose one skinned part. The part owns its mesh slot (meshResKey.skinned), whose vertex buffer poseSkinnedPart rewrites with the skinned vertices whenever the joint matrices change, so every pass that draws the mesh, the shadow passes included, draws the pose.
type partSkinState struct {
	// joints is the scratch the frame's joint matrices are computed into.
	joints []math3d.Mat4
	// posed holds the joint matrices pos, nrm and bounds were skinned with; valid reports whether they were.
	posed []math3d.Mat4
	valid bool
	// pos and nrm are the skinned positions and normals in the drawable node's space, and bounds their box.
	pos, nrm []math3d.Vec3
	bounds   math3d.AABB
	// written is the mesh the skinned vertices were last written to; dirty reports that the pose changed since.
	written *render3d.GPUMesh
	dirty   bool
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

// poseSkinnedPart skins pr's mesh with its drawable's joints when they moved since the last frame, writes the vertices to the part's mesh when writeGPU is set, and returns the skinned bounds in the drawable node's space.
func (r *Renderer) poseSkinnedPart(pr *partRecord, writeGPU bool) math3d.AABB {
	s, d, p := pr.skin, pr.drawable, pr.part
	s.joints = d.Skin.JointMatrices(s.joints, d.Node)
	if !s.valid || !slices.Equal(s.joints, s.posed) {
		s.pos, s.nrm, s.bounds = skinMesh(s.pos, s.nrm, &p.Mesh, p.Skin, s.joints)
		s.posed = append(s.posed[:0], s.joints...)
		s.valid = true
		s.dirty = true
	}
	var gm *render3d.GPUMesh
	if int(pr.meshSlot) < len(r.meshes) && r.meshes[pr.meshSlot] != nil {
		gm = r.meshes[pr.meshSlot].gpu
	}
	if writeGPU && gm != nil && (s.dirty || gm != s.written) {
		m := render3d.Mesh{Positions: s.pos, Normals: s.nrm, UVs: p.Mesh.UVs}
		s.verts = m.AppendVertexData(s.verts[:0])
		r.dev.WriteBuffer(gm.VertexBuffer(), 0, s.verts)
		s.written = gm
		s.dirty = false
	}
	return s.bounds
}

// poseSkinnedParts poses every visible skinned part for the frame before anything reads their bounds, so the directional shadow fit, culling and probe sampling all see the pose.
func (r *Renderer) poseSkinnedParts(writeGPU bool) {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			pr := &he.parts[pi]
			if pr.skin == nil {
				continue
			}
			n := pr.drawable.Node
			if n == nil || !n.EffectiveVisible() || !n.EffectiveEnabled() {
				continue
			}
			r.poseSkinnedPart(pr, writeGPU)
		}
	}
}

// partBounds returns pr's mesh bounds in its drawable node's space: the posed bounds for a skinned part, which poseSkinnedParts has posed this frame.
func partBounds(pr *partRecord) math3d.AABB {
	if pr.skin != nil && pr.skin.valid {
		return pr.skin.bounds
	}
	return pr.part.Mesh.Bounds()
}
