package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// AttachMeshColliders gives the node of every drawable in b a *scene3d.MeshCollider holding the triangles (and UV0 coordinates when present) of its parts in the node's space, so scene3d's Raycast, RaycastFirst, Pick and PickAll hit the drawn triangles instead of the node's LocalBounds. It replaces any collider those nodes had. Rigid drawables with one part share one triangle and UV slice per MeshID; drawables with several parts, skins, or morph targets get slices of their own. An instanced drawable (Drawable.Instances) gets a collider of its own holding its triangles and UV0 coordinates at every instance. A skinned drawable, glTF or envelope, holds its triangles at the joints' current pose and the current morph weights, which Built.UpdateSkinBounds refreshes after either changes; an unskinned morphed drawable, instanced or not, holds its live morphed triangles, which Drawable.SetMorphWeights refreshes automatically along with Node.LocalBounds. The triangles are copied from the parts' meshes, so the call costs memory in proportion to the scene's distinct geometry; BuildOptions.PickColliders calls it from BuildWith.
func (b *Built) AttachMeshColliders() {
	if b == nil {
		return
	}
	attachMeshColliders(b.Drawables)
}

// attachMeshColliders gives the node of every drawable in drawables its pick collider, as AttachMeshColliders does.
func attachMeshColliders(drawables []*Drawable) {
	soups := make(map[uint32][]math3d.Vec3)
	uvSoups := make(map[uint32][]math3d.Vec2)
	var matBuf [render3d.MaxSkinJoints]math3d.Mat4
	var scratch skinScratch
	for _, d := range drawables {
		// Rays pass through a drawable of a coarser level (noPickCollider).
		if d == nil || d.Node == nil || len(d.Parts) == 0 || d.LODLevel() > 0 {
			continue
		}
		if d.Skin != nil {
			mc := &scene3d.MeshCollider{UVs: drawableUVs(d, nil)}
			d.Node.SetCollider(mc)
			if d.Skin.WorldSpace {
				d.Skin.SyncNodeBounds(nil)
			} else {
				d.syncSkinnedNode(d.Skin.JointMatrices(matBuf[:0], d.Node), &scratch)
			}
			continue
		}
		if d.hasMorphTargets() {
			uvs := drawableUVs(d, nil)
			if d.Instances != nil {
				uvs = instanceUVs(uvs, d.Instances)
			}
			d.Node.SetCollider(&scene3d.MeshCollider{UVs: uvs})
			d.syncMorphColliderAndBounds()
			continue
		}
		tris := drawableTriangles(d, soups)
		uvs := drawableUVs(d, uvSoups)
		if d.Instances != nil {
			tris = instanceTriangles(tris, d.Instances)
			uvs = instanceUVs(uvs, d.Instances)
		}
		d.Node.SetCollider(&scene3d.MeshCollider{Triangles: tris, UVs: uvs})
	}
}

// NewMeshColliderFromMesh builds a [*scene3d.MeshCollider] holding the expanded
// triangles (and UV0 coordinates when m.UVs matches m.Positions) of m.
func NewMeshColliderFromMesh(m render3d.Mesh) *scene3d.MeshCollider {
	mc := &scene3d.MeshCollider{
		Triangles: appendTriangles(nil, m),
	}
	if len(m.UVs) > 0 && len(m.UVs) == len(m.Positions) {
		mc.UVs = appendUVs(nil, m)
	}
	return mc
}

// NewMultiMeshCollider builds a [*scene3d.InstancedCollider] pairing base with
// the visible instance transforms of mm (mm.Transforms[:mm.Count()]).
func NewMultiMeshCollider(base scene3d.Collider, mm render3d.MultiMesh) *scene3d.InstancedCollider {
	n := mm.Count()
	var transforms []math3d.Mat4
	if n > 0 {
		transforms = make([]math3d.Mat4, n)
		copy(transforms, mm.Transforms[:n])
	}
	return scene3d.NewInstancedColliderFromTransforms(base, transforms)
}

func (d *Drawable) hasMorphTargets() bool {
	if d == nil {
		return false
	}
	if len(d.morphRawNames) > 0 {
		return true
	}
	for i := range d.Parts {
		if d.Parts[i].morph != nil {
			return true
		}
	}
	return false
}

// syncMorphColliderAndBounds refreshes Node.LocalBounds and any attached *scene3d.MeshCollider for an unskinned drawable after SetMorphWeights or SetMorphTargets updates morph targets/weights (including restoring base p.Mesh.Positions when morph targets are cleared), or when AttachMeshColliders attaches a collider. Skinned drawables are synchronized via Built.UpdateSkinBounds; the bounds and collider of an instanced drawable hold the morphed parts at every instance, as Renderer draws them.
func (d *Drawable) syncMorphColliderAndBounds() {
	if d == nil || d.Node == nil || d.Skin != nil || len(d.Parts) == 0 {
		return
	}
	mc, hasMeshCol := d.Node.Collider.(*scene3d.MeshCollider)
	var tris []math3d.Vec3
	if hasMeshCol {
		totalVerts := 0
		for i := range d.Parts {
			m := &d.Parts[i].Mesh
			if len(m.Indices) > 0 {
				totalVerts += len(m.Indices) - len(m.Indices)%3
			} else {
				totalVerts += len(m.Positions) - len(m.Positions)%3
			}
		}
		tris = make([]math3d.Vec3, 0, totalVerts)
	}

	var posScratch []math3d.Vec3
	bounds := math3d.AABBEmpty()
	for i := range d.Parts {
		p := &d.Parts[i]
		positions := p.Mesh.Positions
		if mm := partMorph(p); mm != nil {
			posScratch, _ = evalMorphMeshCPU(mm, d.morphWeights, posScratch, nil)
			if len(posScratch) == len(p.Mesh.Positions) {
				positions = posScratch
			}
		}
		for _, v := range positions {
			if v.IsFinite() {
				bounds = bounds.ExpandPoint(v)
			}
		}
		if hasMeshCol {
			tris = appendTriangles(tris, render3d.Mesh{Positions: positions, Indices: p.Mesh.Indices})
		}
	}

	if d.Instances != nil {
		bounds = d.Instances.bounds(bounds)
		if hasMeshCol {
			tris = instanceTriangles(tris, d.Instances)
		}
	}
	if hasMeshCol {
		mc.SetTriangles(tris)
	}
	if !bounds.Empty() {
		d.Node.SetLocalBounds(bounds)
	} else if hasMeshCol {
		d.Node.MarkDirty()
	}
}

// drawableTriangles returns the triangles of every part of d as a triangle soup in its node's space, sharing the soup of a one-part drawable's mesh through soups.
func drawableTriangles(d *Drawable, soups map[uint32][]math3d.Vec3) []math3d.Vec3 {
	if len(d.Parts) == 1 {
		p := &d.Parts[0]
		if soups != nil {
			if soup, ok := soups[p.MeshID]; ok {
				return soup
			}
		}
		soup := appendTriangles(nil, p.Mesh)
		if soups != nil {
			soups[p.MeshID] = soup
		}
		return soup
	}
	var soup []math3d.Vec3
	for i := range d.Parts {
		soup = appendTriangles(soup, d.Parts[i].Mesh)
	}
	return soup
}

// drawableUVs returns the UV0 coordinates aligned 1:1 with drawableTriangles when
// every part of d carries UV0 coordinates matching its vertex count, sharing
// the slice of a one-part drawable through uvSoups. Returns nil if any part
// lacks UVs so RayHit.HasUV stays truthful.
func drawableUVs(d *Drawable, uvSoups map[uint32][]math3d.Vec2) []math3d.Vec2 {
	for i := range d.Parts {
		m := &d.Parts[i].Mesh
		if len(m.UVs) == 0 || len(m.UVs) != len(m.Positions) {
			return nil
		}
	}
	if len(d.Parts) == 1 {
		p := &d.Parts[0]
		if uvSoups != nil {
			if uvs, ok := uvSoups[p.MeshID]; ok {
				return uvs
			}
		}
		uvs := appendUVs(nil, p.Mesh)
		if uvSoups != nil {
			uvSoups[p.MeshID] = uvs
		}
		return uvs
	}
	var uvs []math3d.Vec2
	for i := range d.Parts {
		uvs = appendUVs(uvs, d.Parts[i].Mesh)
	}
	return uvs
}

// appendTriangles appends the triangles of m, three positions each, to dst,
// skipping any indexed triangle with an out-of-range vertex index.
func appendTriangles(dst []math3d.Vec3, m render3d.Mesh) []math3d.Vec3 {
	if len(m.Indices) == 0 {
		return append(dst, m.Positions[:len(m.Positions)/3*3]...)
	}
	limit := len(m.Indices) - len(m.Indices)%3
	vCount := uint32(len(m.Positions))
	for i := 0; i < limit; i += 3 {
		i0, i1, i2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		if i0 >= vCount || i1 >= vCount || i2 >= vCount {
			continue
		}
		dst = append(dst, m.Positions[i0], m.Positions[i1], m.Positions[i2])
	}
	return dst
}

// appendUVs appends the UV0 coordinates of m's triangles, three UVs each, to
// dst, skipping any indexed triangle with an out-of-range vertex or UV index
// so UV entries stay aligned 1:1 with appendTriangles.
func appendUVs(dst []math3d.Vec2, m render3d.Mesh) []math3d.Vec2 {
	if len(m.Indices) == 0 {
		n := min(len(m.Positions), len(m.UVs))
		return append(dst, m.UVs[:n/3*3]...)
	}
	limit := len(m.Indices) - len(m.Indices)%3
	vCount := uint32(min(len(m.Positions), len(m.UVs)))
	for i := 0; i < limit; i += 3 {
		i0, i1, i2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		if i0 >= vCount || i1 >= vCount || i2 >= vCount {
			continue
		}
		dst = append(dst, m.UVs[i0], m.UVs[i1], m.UVs[i2])
	}
	return dst
}

// instanceTriangles returns the triangle soup tris, in the space of an instanced drawable's node, placed at every instance of in.
func instanceTriangles(tris []math3d.Vec3, in *Instances) []math3d.Vec3 {
	out := make([]math3d.Vec3, 0, len(tris)*len(in.Transforms))
	for i := range in.Transforms {
		m := in.Matrix(i)
		for _, p := range tris {
			out = append(out, m.TransformPoint(p))
		}
	}
	return out
}

// instanceUVs repeats the UV0 coordinates uvs, aligned with a drawable's triangle soup, once per instance of in so they stay aligned with instanceTriangles; nil uvs stay nil.
func instanceUVs(uvs []math3d.Vec2, in *Instances) []math3d.Vec2 {
	if uvs == nil {
		return nil
	}
	out := make([]math3d.Vec2, 0, len(uvs)*len(in.Transforms))
	for range in.Transforms {
		out = append(out, uvs...)
	}
	return out
}
