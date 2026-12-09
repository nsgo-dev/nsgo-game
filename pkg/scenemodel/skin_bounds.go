package scenemodel

import (
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

// posedPartMesh returns part pi of skinned drawable d as Renderer draws it this frame: the rest mesh, or its morphed shape when the part has morph targets, with every vertex skinned by joints (from d.Skin.JointMatrices(..., d.Node)). The positions are in d's draw space: d.Node's space for a glTF skin, world space for a WorldSpace skin. pos is reused for the positions. It returns the mesh with its rest positions and their bounds when the part is not skinned.
func posedPartMesh(d *Drawable, pi int, joints []math3d.Mat4, pos []math3d.Vec3) (render3d.Mesh, math3d.AABB, []math3d.Vec3) {
	p := &d.Parts[pi]
	m := p.Mesh
	if p.morph != nil && len(d.morphWeights) > 0 {
		m.Positions, _ = evalMorphMeshCPU(p.morph, d.morphWeights, nil, nil)
	}
	n := len(m.Positions)
	if p.Skin == nil || len(p.Skin.Joints) != n || len(p.Skin.Weights) != n {
		bounds := math3d.AABBEmpty()
		for _, v := range m.Positions {
			bounds = bounds.ExpandPoint(v)
		}
		return m, bounds, pos
	}
	pos = resizeVec3(pos, n)
	bounds := math3d.AABBEmpty()
	ident := allIdentityMatrices(joints)
	for i, v := range m.Positions {
		if !ident {
			v, _ = render3d.SkinVertex(v, math3d.Vec3{}, p.Skin.Joints[i], p.Skin.Weights[i], joints)
		}
		pos[i] = v
		bounds = bounds.ExpandPoint(v)
	}
	m.Positions = pos
	return m, bounds, pos
}

// posedBounds returns the bounds of every part of skinned drawable d in its draw space, posed by its joints' current pose: the union of the bounds Renderer skins each part to, which it culls with and fits shadows to.
func posedBounds(d *Drawable) math3d.AABB {
	var buf [render3d.MaxSkinJoints]math3d.Mat4
	joints := d.Skin.JointMatrices(buf[:0], d.Node)
	bounds := math3d.AABBEmpty()
	var pos []math3d.Vec3
	for pi := range d.Parts {
		var b math3d.AABB
		_, b, pos = posedPartMesh(d, pi, joints, pos)
		bounds = bounds.Union(b)
	}
	return bounds
}

// syncPosedNode sets the LocalBounds of glTF-skinned drawable d's node, and the triangles of its *scene3d.MeshCollider when it has one, to its parts posed by the joints' current pose, so scene3d picking and raycasts hit the posed mesh.
func syncPosedNode(d *Drawable) {
	var buf [render3d.MaxSkinJoints]math3d.Mat4
	joints := d.Skin.JointMatrices(buf[:0], d.Node)
	mc, hasCollider := d.Node.Collider.(*scene3d.MeshCollider)
	var tris []math3d.Vec3
	if hasCollider {
		tris = mc.Triangles[:0]
	}
	bounds := math3d.AABBEmpty()
	var pos []math3d.Vec3
	for pi := range d.Parts {
		var m render3d.Mesh
		var b math3d.AABB
		m, b, pos = posedPartMesh(d, pi, joints, pos)
		bounds = bounds.Union(b)
		if hasCollider {
			tris = appendTriangles(tris, m)
		}
	}
	if hasCollider {
		mc.Triangles = tris
		mc.MarkDirty()
	}
	if !bounds.Empty() {
		d.Node.SetLocalBounds(bounds)
	}
}
