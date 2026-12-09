package scenemodel

import (
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// PosedMesh returns part pi of d as Renderer draws it in the current pose, and the matrix that takes it to world space: the part's Mesh with d's morph weights applied and, when the part is skinned, its vertices moved by the current world transforms of d.Skin's joints, normals and normal-map tangents included. The matrix is d.Node's world matrix, or the identity for a WorldSpace skin, whose posed vertices are already in world space. A rigid part without morph targets, or one at rest, returns its Mesh as is; a posed part gets new position, normal and tangent slices and shares the rest with Mesh. It is for CPU consumers such as an offline path tracer that need the frame the rasterizer draws.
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
	if p.morph != nil && anyNonZero(d.morphWeights) {
		pos, nrm := evalMorphMeshCPU(p.morph, d.morphWeights, nil, nil)
		if len(pos) == n {
			m.Positions = pos
			if len(nrm) == n {
				m.Normals = nrm
			}
			// Morph targets carry no tangents, so a normal-mapped part regenerates them for the blended shape, as Renderer does, keeping the rest tangents when that fails.
			if len(m.Tangents) == n {
				if nm, ok, err := withNormalMapTangents(m, &p.Material, nil); err == nil && ok && len(nm.Tangents) == n {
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
