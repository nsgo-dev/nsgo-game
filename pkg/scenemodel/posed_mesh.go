package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// PosedMesh returns part pi of d as Renderer draws it in the current pose, and the matrix that takes it to world space: the part's Mesh with d's morph weights applied and, when the part is skinned, its vertices moved by the current world transforms of d.Skin's joints, normals and normal-map tangents included. The matrix is d.Node's world matrix, or the identity for a WorldSpace skin, whose posed vertices are already in world space. A rigid part without morph targets, or one whose current weights and the weights its Mesh was built at are all zero, returns its Mesh as is; a posed part gets new position, normal and tangent slices, and new slices for the UV and color sets its targets have deltas for, and shares the rest with Mesh. It is for CPU consumers such as an offline path tracer that need the frame the rasterizer draws.
func (d *Drawable) PosedMesh(pi int) (render3d.Mesh, math3d.Mat4) {
	if d == nil || pi < 0 || pi >= len(d.Parts) {
		return render3d.Mesh{}, math3d.Mat4Identity()
	}
	world := math3d.Mat4Identity()
	if d.Node != nil {
		world = drawableWorldMatrix(d)
	}
	p := &d.Parts[pi]
	m := p.Mesh
	n := len(m.Positions)
	// Mesh holds the shape at the weights the part was built at, so a part built at non-zero weights is evaluated even when the current weights are all zero.
	if p.morph != nil && (anyNonZero(d.morphWeights) || anyNonZero(p.morph.Weights)) {
		mm := partMorph(p)
		pos, nrm := evalMorphMeshCPU(mm, d.morphWeights, nil, nil)
		if len(pos) == n {
			m.Positions = pos
			if len(nrm) == n {
				m.Normals = nrm
			}
			morphMeshSets(&m, mm, d.morphWeights)
			// A normal-mapped part morphs its tangents by the targets' tangent deltas or, when they carry none, regenerates them for the blended shape, as Renderer does, keeping the rest tangents when that fails.
			if len(m.Tangents) == n {
				if hasTangentDeltas(mm) {
					m.Tangents = render3d.MorphTangents(nil, mm.Base.Tangents, m.Normals, mm.Targets, d.morphWeights)
				} else if nm, ok, err := withNormalMapTangents(m, &p.Material, nil); err == nil && ok && len(nm.Tangents) == n {
					m.Tangents = nm.Tangents
				}
			}
		}
	}
	if d.Skin == nil || p.Skin == nil || len(p.Skin.Joints) != n || len(p.Skin.Weights) != n {
		return m, world
	}
	joints := d.Skin.JointMatrices(nil, d.Node)
	src := m
	m.Positions, m.Normals, _ = skinMesh(nil, nil, &src, p.Skin, joints)
	if len(src.Normals) != n {
		m.Normals = nil
	}
	if t := skinTangents(nil, &src, m.Normals, p.Skin, joints); len(t) == n {
		m.Tangents = t
	}
	return m, world
}

// PartMirrored reports whether part pi of d, as [Drawable.PosedMesh] returns it and its matrix places it, has its triangle winding reversed, so that its counter-clockwise faces point inward: exactly one of the matrix and, for a skinned part, the joints carrying most of its skin weight has a negative determinant. Renderer draws such a part with clockwise front faces; a CPU consumer that culls back faces by winding should swap two corners of each triangle. It reports false for an out-of-range part.
func (d *Drawable) PartMirrored(pi int) bool {
	if d == nil || pi < 0 || pi >= len(d.Parts) {
		return false
	}
	worldMirrored := false
	if d.Node != nil {
		worldMirrored = drawableWorldMatrix(d).Mat3().Det() < 0
	}
	p := &d.Parts[pi]
	n := len(p.Mesh.Positions)
	if d.Skin == nil || p.Skin == nil || len(p.Skin.Joints) != n || len(p.Skin.Weights) != n {
		return worldMirrored
	}
	return jointsMirror(skinWeightPerJoint(p.Skin), d.Skin.JointMatrices(nil, d.Node)) != worldMirrored
}
