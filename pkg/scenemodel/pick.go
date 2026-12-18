package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// AttachMeshColliders gives the node of every drawable in b a *scene3d.MeshCollider holding the triangles of its parts in the node's space, so scene3d's Raycast, RaycastFirst, Pick and PickAll hit the drawn triangles instead of the node's LocalBounds. It replaces any collider those nodes had. Drawables with one part share one triangle slice per MeshID; a drawable with several parts gets a slice of its own. A skinned drawable, glTF or envelope, gets a collider of its own holding its triangles at the joints' current pose, which Built.UpdateSkinBounds refreshes after the joints move. The triangles are copied from the parts' meshes, so the call costs memory in proportion to the scene's distinct geometry; BuildOptions.PickColliders calls it from BuildWith.
func (b *Built) AttachMeshColliders() {
	if b == nil {
		return
	}
	soups := make(map[uint32][]math3d.Vec3)
	var matBuf [render3d.MaxSkinJoints]math3d.Mat4
	var scratch skinScratch
	for _, d := range b.Drawables {
		if d == nil || d.Node == nil || len(d.Parts) == 0 {
			continue
		}
		if d.Skin != nil {
			mc := &scene3d.MeshCollider{}
			d.Node.SetCollider(mc)
			if d.Skin.WorldSpace {
				d.Skin.SyncNodeBounds(nil)
			} else {
				d.syncSkinnedNode(d.Skin.JointMatrices(matBuf[:0], d.Node), &scratch)
			}
			continue
		}
		d.Node.SetCollider(&scene3d.MeshCollider{Triangles: drawableTriangles(d, soups)})
	}
}

// drawableTriangles returns the triangles of every part of d as a triangle soup in its node's space, sharing the soup of a one-part drawable's mesh through soups.
func drawableTriangles(d *Drawable, soups map[uint32][]math3d.Vec3) []math3d.Vec3 {
	if len(d.Parts) == 1 {
		p := &d.Parts[0]
		if soup, ok := soups[p.MeshID]; ok {
			return soup
		}
		soup := appendTriangles(nil, p.Mesh)
		soups[p.MeshID] = soup
		return soup
	}
	var soup []math3d.Vec3
	for i := range d.Parts {
		soup = appendTriangles(soup, d.Parts[i].Mesh)
	}
	return soup
}

// appendTriangles appends the triangles of m, three positions each, to dst.
func appendTriangles(dst []math3d.Vec3, m render3d.Mesh) []math3d.Vec3 {
	if len(m.Indices) == 0 {
		return append(dst, m.Positions[:len(m.Positions)/3*3]...)
	}
	for _, i := range m.Indices[:len(m.Indices)/3*3] {
		dst = append(dst, m.Positions[i])
	}
	return dst
}
