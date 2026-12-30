package scenemodel

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// Skin is the skeleton that deforms a skinned Drawable: either the nodes Build made for a glTF skin's joints, or scene joint objects bound to a built-in primitive, glTF model/modelMesh/modelNode, or CSG root through ObjectDoc.Skin (#3258, #3599). Posing a skinned object means setting Local on its joint nodes (directly, with ApplyPose for glTF skins, or through cutscene animation/ik tracks); Renderer reads the joints' world transforms every frame.
type Skin struct {
	// Name is the glTF skin's name, or the skinned object's ID for a scene envelope skin.
	Name string
	// Joints are the joint nodes in the skin's joint order, which PartSkin.Joints index.
	Joints []*scene3d.Node
	// JointNodes are the glTF node indices of Joints, in the same order: the indices an anim3d.Pose from anim3d.Player.Pose or a rig from anim3d.NewRig uses. Empty for scene envelope skins.
	JointNodes []int
	// InverseBind holds each joint's inverse bind matrix, the identity when a glTF model gives none.
	InverseBind []math3d.Mat4
	// Object is the ID of the skinned scene object when built from ObjectDoc.Skin, or empty for a glTF skin.
	Object string
	// Node is the skinned scene object's node when built from ObjectDoc.Skin, or nil for a glTF skin.
	Node *scene3d.Node
	// Drawable is the skinned drawable when built from ObjectDoc.Skin, or nil when shared across glTF drawables.
	Drawable *Drawable
	// Doc is a copy of the ObjectDoc.Skin block when built from ObjectDoc.Skin, or nil for a glTF skin.
	Doc *sceneformat.SkinDoc
	// Radius is the effective envelope falloff radius in meters for a scene envelope skin, or 0 for a glTF skin.
	Radius float32
	// WorldSpace reports that each skinned part's Mesh holds rest-pose vertices baked in world space and deforms directly in world space (model matrix = identity), rather than in Drawable.Node's local space. True for ObjectDoc.Skin.
	WorldSpace bool
	// Extras, when not empty, is the JSON ExportGLB with ExportOptions.ResourceExtras writes as the glTF skin's extras, which gltf.Load reads into gltf.Skin.Extras; Build leaves it empty.
	Extras json.RawMessage

	// restWorld holds each joint's exact rest world matrix for WorldSpace skins so rest pose evaluates to exact identity without floating-point inverse drift.
	restWorld  []math3d.Mat4
	bindBounds []math3d.AABB
}

// PartSkin holds the joint influences of each vertex of a skinned Part's Mesh, one entry per position.
type PartSkin struct {
	// Joints are up to four indices into the drawable's Skin.Joints per vertex.
	Joints [][4]uint16
	// Weights are the four influences' weights per vertex, normalized to sum to 1.
	Weights []math3d.Vec4
	// normalized is true when primitiveSkin already validated and normalized every entry of Weights.
	normalized bool
}

// ApplyPose sets the Local transform of every joint whose glTF node index (JointNodes) has an entry in pose, such as anim3d.Player.Pose after Seek, and leaves the other joints as they are. Poses from anim3d index glTF nodes, so a pose sampled from the model's own clips applies as is.
func (s *Skin) ApplyPose(pose anim3d.Pose) {
	if s == nil {
		return
	}
	for i, ni := range s.JointNodes {
		if ni >= 0 && ni < len(pose.Joints) && i < len(s.Joints) && s.Joints[i] != nil {
			s.Joints[i].SetLocal(pose.Joints[ni])
		}
	}
}

// mulAffineMat4 multiplies two 4x4 matrices, using the 36-mul affine fast path
// when both matrices have bottom row [0, 0, 0, 1] (all TRS and inverse-bind matrices).
func mulAffineMat4(a, b math3d.Mat4) math3d.Mat4 {
	if a[3] == 0 && a[7] == 0 && a[11] == 0 && a[15] == 1 &&
		b[3] == 0 && b[7] == 0 && b[11] == 0 && b[15] == 1 {
		return math3d.Mat4{
			a[0]*b[0] + a[4]*b[1] + a[8]*b[2],
			a[1]*b[0] + a[5]*b[1] + a[9]*b[2],
			a[2]*b[0] + a[6]*b[1] + a[10]*b[2],
			0,
			a[0]*b[4] + a[4]*b[5] + a[8]*b[6],
			a[1]*b[4] + a[5]*b[5] + a[9]*b[6],
			a[2]*b[4] + a[6]*b[5] + a[10]*b[6],
			0,
			a[0]*b[8] + a[4]*b[9] + a[8]*b[10],
			a[1]*b[8] + a[5]*b[9] + a[9]*b[10],
			a[2]*b[8] + a[6]*b[9] + a[10]*b[10],
			0,
			a[0]*b[12] + a[4]*b[13] + a[8]*b[14] + a[12],
			a[1]*b[12] + a[5]*b[13] + a[9]*b[14] + a[13],
			a[2]*b[12] + a[6]*b[13] + a[10]*b[14] + a[14],
			1,
		}
	}
	return a.Mul(b)
}

// JointMatrices appends to dst[:0] each joint's skinning matrix in the space of node at: inverse(at's world) * joint world * inverse bind. They move a skinned vertex from the mesh's bind space to where it draws in at's space, so a mesh drawn at at with these matrices lands where glTF places it, by its joints alone. For a WorldSpace skin (ObjectDoc.Skin), at is ignored and world-space matrices are returned directly, with exact identity when a joint equals its rest world matrix so rest pose introduces no inverse drift. A nil at, or one whose world matrix has no inverse, also gives world-space matrices.
func (s *Skin) JointMatrices(dst []math3d.Mat4, at *scene3d.Node) []math3d.Mat4 {
	dst = dst[:0]
	if s == nil {
		return dst
	}
	n := len(s.Joints)
	if n == 0 {
		return dst
	}
	dst = slices.Grow(dst, n)[:n]
	ident := math3d.Mat4Identity()
	invBind := s.InverseBind
	if s.WorldSpace {
		restWorld := s.restWorld
		for i, j := range s.Joints {
			if j == nil {
				dst[i] = ident
				continue
			}
			w := j.WorldMatrix()
			if i < len(restWorld) && w == restWorld[i] {
				dst[i] = ident
				continue
			}
			if i < len(invBind) {
				w = mulAffineMat4(w, invBind[i])
			}
			dst[i] = w
		}
		return dst
	}
	inv := ident
	invIsIdent := true
	if at != nil {
		if m, ok := at.WorldMatrix().Inverse(); ok {
			inv = m
			invIsIdent = inv == ident
		}
	}
	if invIsIdent {
		for i, j := range s.Joints {
			if j == nil {
				dst[i] = ident
				continue
			}
			m := j.WorldMatrix()
			if i < len(invBind) {
				m = mulAffineMat4(m, invBind[i])
			}
			dst[i] = m
		}
		return dst
	}
	for i, j := range s.Joints {
		if j == nil {
			dst[i] = ident
			continue
		}
		m := j.WorldMatrix()
		if i < len(invBind) {
			m = mulAffineMat4(m, invBind[i])
		}
		dst[i] = mulAffineMat4(inv, m)
	}
	return dst
}

// PartSkinnedMesh returns a render3d.SkinnedMesh view of partIndex of s.Drawable (sharing its underlying slices) so tools can inspect automatic weights or pass the rest mesh to package render3d. Returns a zero SkinnedMesh when s has no Drawable or partIndex is out of range.
func (s *Skin) PartSkinnedMesh(partIndex int) render3d.SkinnedMesh {
	if s == nil || s.Drawable == nil || partIndex < 0 || partIndex >= len(s.Drawable.Parts) {
		return render3d.SkinnedMesh{}
	}
	p := &s.Drawable.Parts[partIndex]
	sm := render3d.SkinnedMesh{
		Positions:    p.Mesh.Positions,
		Normals:      p.Mesh.Normals,
		UVs:          p.Mesh.UVs,
		Indices:      p.Mesh.Indices,
		JointCount:   len(s.Joints),
		Colors:       p.Mesh.Colors,
		LinearColors: p.Mesh.LinearColors,
		Tangents:     p.Mesh.Tangents,
		UV2s:         p.Mesh.UV2s,
		ExtraUVs:     p.Mesh.ExtraUVs,
		ExtraColors:  p.Mesh.ExtraColors,
	}
	if p.Skin != nil {
		sm.Joints = p.Skin.Joints
		sm.Weights = p.Skin.Weights
	}
	return sm
}

// PartWorldBounds returns the conservative world-space AABB of part partIndex, at s.Drawable's current morph weights, under jointMatrices via render3d.SkinnedBounds. When jointMatrices is nil, s's current world-space JointMatrices are evaluated first. It needs s.Drawable, so it returns an empty box for a glTF skin, which several drawables may share; Built.WorldBounds gives their posed bounds.
func (s *Skin) PartWorldBounds(partIndex int, jointMatrices []math3d.Mat4) math3d.AABB {
	if s == nil {
		return math3d.AABBEmpty()
	}
	var bind math3d.AABB
	switch {
	case partIndex >= 0 && partIndex < len(s.bindBounds):
		bind = s.bindBounds[partIndex]
	case s.Drawable != nil && partIndex >= 0 && partIndex < len(s.Drawable.Parts):
		bind = s.Drawable.Parts[partIndex].Mesh.Bounds()
	default:
		return math3d.AABBEmpty()
	}
	// Morph targets move the vertices before the joints do, so the rest box does not hold them.
	if s.Drawable != nil && partIndex < len(s.Drawable.Parts) {
		if p := &s.Drawable.Parts[partIndex]; p.morph != nil {
			bind = s.Drawable.drawnBounds(&p.Mesh, p.morph, &p.morphBounds)
		}
	}
	if jointMatrices == nil {
		var matBuf [render3d.MaxSkinJoints]math3d.Mat4
		jointMatrices = s.JointMatrices(matBuf[:0], nil)
	}
	return render3d.SkinnedBounds(bind, jointMatrices)
}

// WorldBounds returns the conservative world-space AABB enclosing every part of s under jointMatrices via render3d.SkinnedBounds. When jointMatrices is nil, s's current world-space JointMatrices are evaluated first. Like PartWorldBounds, it covers envelope skins only and returns an empty box for a glTF skin.
func (s *Skin) WorldBounds(jointMatrices []math3d.Mat4) math3d.AABB {
	if s == nil {
		return math3d.AABBEmpty()
	}
	n := len(s.bindBounds)
	if n == 0 && s.Drawable != nil {
		n = len(s.Drawable.Parts)
	}
	if n == 0 {
		return math3d.AABBEmpty()
	}
	if jointMatrices == nil {
		var matBuf [render3d.MaxSkinJoints]math3d.Mat4
		jointMatrices = s.JointMatrices(matBuf[:0], nil)
	}
	out := math3d.AABBEmpty()
	for i := range n {
		out = out.Union(s.PartWorldBounds(i, jointMatrices))
	}
	return out
}

// SyncNodeBounds updates s.Node's LocalBounds (and any attached *scene3d.MeshCollider) to enclose the current posed mesh at s.Drawable's current morph weights, so scene3d picking and BVH raycasts follow the deformed pose. When jointMatrices is nil, s's current JointMatrices are evaluated first.
func (s *Skin) SyncNodeBounds(jointMatrices []math3d.Mat4) {
	if s == nil || s.Node == nil || s.Drawable == nil || len(s.Drawable.Parts) == 0 {
		return
	}
	if jointMatrices == nil {
		var matBuf [render3d.MaxSkinJoints]math3d.Mat4
		jointMatrices = s.JointMatrices(matBuf[:0], nil)
	}
	invW, ok := s.Node.WorldMatrix().Inverse()
	if !ok {
		return
	}
	if mc, hasMeshCol := s.Node.Collider.(*scene3d.MeshCollider); hasMeshCol {
		worldBounds := s.updateMeshCollider(mc, invW, jointMatrices, nil)
		if !worldBounds.Empty() {
			s.Node.SetLocalBounds(worldBounds.Transform(invW))
		}
		return
	}
	worldBounds := s.WorldBounds(jointMatrices)
	if !worldBounds.Empty() {
		s.Node.SetLocalBounds(worldBounds.Transform(invW))
	}
}

// syncNodeBoundsWithDeformed updates s.Node's LocalBounds from an already-computed deformed world AABB (and refreshes any attached *scene3d.MeshCollider from deformedParts without re-evaluating SkinVertex).
func (s *Skin) syncNodeBoundsWithDeformed(deformedWorldBounds math3d.AABB, deformedParts [][]math3d.Vec3) {
	if s == nil || s.Node == nil || deformedWorldBounds.Empty() {
		return
	}
	invW, ok := s.Node.WorldMatrix().Inverse()
	if !ok {
		return
	}
	if mc, hasMeshCol := s.Node.Collider.(*scene3d.MeshCollider); hasMeshCol {
		s.updateMeshCollider(mc, invW, nil, deformedParts)
	}
	s.Node.SetLocalBounds(deformedWorldBounds.Transform(invW))
}

// updateMeshCollider refills mc with the triangles of s.Drawable's parts in s.Node's space, whose inverse world matrix is invW, and returns the world-space bounds of their vertices. A part's vertices are those in deformedParts, already morphed and skinned, or else its vertices at the current morph weights skinned by jointMatrices.
func (s *Skin) updateMeshCollider(mc *scene3d.MeshCollider, invW math3d.Mat4, jointMatrices []math3d.Mat4, deformedParts [][]math3d.Vec3) math3d.AABB {
	if s.Drawable == nil {
		return math3d.AABBEmpty()
	}
	parts := s.Drawable.Parts
	totalVerts := 0
	for i := range parts {
		m := &parts[i].Mesh
		if len(m.Indices) > 0 {
			totalVerts += len(m.Indices) - len(m.Indices)%3
		} else {
			totalVerts += len(m.Positions) - len(m.Positions)%3
		}
	}
	if cap(mc.Triangles) < totalVerts {
		mc.Triangles = make([]math3d.Vec3, 0, totalVerts)
	} else {
		mc.Triangles = mc.Triangles[:0]
	}
	allIdent := len(deformedParts) == 0 && allIdentityMatrices(jointMatrices)
	worldBounds := math3d.AABBEmpty()
	for pi := range parts {
		p := &parts[pi]
		m := &p.Mesh
		var preDeformed []math3d.Vec3
		if pi < len(deformedParts) && len(deformedParts[pi]) == len(m.Positions) {
			preDeformed = deformedParts[pi]
		}
		src := preDeformed
		if src == nil {
			// The joints move the morphed vertices, so at their rest pose the part still draws morphed.
			src = s.Drawable.drawnPositions(p)
		}
		posAt := func(vi uint32) math3d.Vec3 {
			pos := src[vi]
			if preDeformed == nil && !allIdent && p.Skin != nil {
				pos, _ = render3d.SkinVertex(pos, math3d.Vec3{}, p.Skin.Joints[vi], p.Skin.Weights[vi], jointMatrices)
			}
			worldBounds = worldBounds.ExpandPoint(pos)
			return invW.TransformPoint(pos)
		}
		if len(m.Indices) > 0 {
			limit := len(m.Indices) - len(m.Indices)%3
			for k := range limit {
				mc.Triangles = append(mc.Triangles, posAt(m.Indices[k]))
			}
		} else {
			limit := len(m.Positions) - len(m.Positions)%3
			for k := range limit {
				mc.Triangles = append(mc.Triangles, posAt(uint32(k)))
			}
		}
	}
	mc.MarkDirty()
	return worldBounds
}

// UpdateSkinBounds updates the LocalBounds (and any attached *scene3d.MeshCollider) of every skinned node in b to follow its joints' current pose and its drawable's morph weights, so scene3d picking and raycasts reflect both even without calling Renderer.Prepare. It covers the envelope skins in b.Skins and every drawable skinned by a glTF skin (Drawable.Skin), whose node gets the bounds and triangles of its parts posed as Renderer poses them.
func (b *Built) UpdateSkinBounds() {
	if b == nil {
		return
	}
	for _, s := range b.Skins {
		s.SyncNodeBounds(nil)
	}
	var matBuf [render3d.MaxSkinJoints]math3d.Mat4
	var scratch skinScratch
	for _, d := range b.Drawables {
		if d == nil || d.Node == nil || d.Skin == nil || d.Skin.WorldSpace {
			continue
		}
		d.syncSkinnedNode(d.Skin.JointMatrices(matBuf[:0], d.Node), &scratch)
	}
}

// skinScratch holds the buffers posePart reuses from one part to the next.
type skinScratch struct {
	pos, nrm, morphPos, morphNrm []math3d.Vec3
}

// posePart returns the positions of part pi of d skinned by joints, after its morph targets when it has them, as Renderer.poseSkinnedPart poses them, and their bounds, in d's draw space (its node's space, or world space for a WorldSpace skin). joints are d.Skin.JointMatrices(_, d.Node). The positions live in sc until the next call. A part without a PartSkin, or whose PartSkin does not cover every vertex, gives its vertices at the morph weights, which no joint moves.
func (d *Drawable) posePart(pi int, joints []math3d.Mat4, sc *skinScratch) ([]math3d.Vec3, math3d.AABB) {
	p := &d.Parts[pi]
	n := len(p.Mesh.Positions)
	if p.Skin == nil || len(p.Skin.Joints) != n || len(p.Skin.Weights) != n {
		pos := d.morphedPartPositions(pi, sc)
		return pos, render3d.Mesh{Positions: pos}.Bounds()
	}
	src := &p.Mesh
	if p.morph != nil {
		sc.morphPos, sc.morphNrm = evalMorphMeshCPU(partMorph(p), d.morphWeights, sc.morphPos, sc.morphNrm)
		if len(sc.morphPos) == n {
			morphed := p.Mesh
			morphed.Positions = sc.morphPos
			if len(sc.morphNrm) > 0 {
				morphed.Normals = sc.morphNrm
			}
			src = &morphed
		}
	}
	var bounds math3d.AABB
	sc.pos, sc.nrm, bounds = skinMesh(sc.pos, sc.nrm, src, p.Skin, joints)
	return sc.pos, bounds
}

// syncSkinnedNode sets d.Node's LocalBounds, and refills the triangles of a *scene3d.MeshCollider attached to it, from d's parts posed by joints, the matrices d.Skin.JointMatrices(_, d.Node) returns for a glTF skin, whose vertices draw in the node's space.
func (d *Drawable) syncSkinnedNode(joints []math3d.Mat4, sc *skinScratch) {
	mc, hasMeshCol := d.Node.Collider.(*scene3d.MeshCollider)
	if hasMeshCol {
		mc.Triangles = mc.Triangles[:0]
	}
	bounds := math3d.AABBEmpty()
	for pi := range d.Parts {
		pos, pb := d.posePart(pi, joints, sc)
		bounds = bounds.Union(pb)
		if hasMeshCol {
			mc.Triangles = appendTriangles(mc.Triangles, render3d.Mesh{Positions: pos, Indices: d.Parts[pi].Mesh.Indices})
		}
	}
	if hasMeshCol {
		mc.MarkDirty()
	}
	if !bounds.Empty() {
		d.Node.SetLocalBounds(bounds)
	}
}

// drawableWorldMatrix returns the model matrix to draw d with: identity for a WorldSpace skin whose vertices are deformed directly in world space, and d.Node.WorldMatrix() otherwise.
func drawableWorldMatrix(d *Drawable) math3d.Mat4 {
	if d != nil && d.Skin != nil && d.Skin.WorldSpace {
		return math3d.Mat4Identity()
	}
	return d.Node.WorldMatrix()
}

// checkPartSkin reports why p cannot be skinned to s: a hand-filled PartSkin or Skin (#3258) that does not give every vertex its influences or holds a nil joint node.
func checkPartSkin(s *Skin, p *Part) error {
	n := len(p.Mesh.Positions)
	if len(p.Skin.Joints) != n || len(p.Skin.Weights) != n {
		return fmt.Errorf("skin has %d joint and %d weight entries for %d vertices", len(p.Skin.Joints), len(p.Skin.Weights), n)
	}
	for i, j := range s.Joints {
		if j == nil {
			return fmt.Errorf("skin %q joint %d has no node", s.Name, i)
		}
	}
	return nil
}

// pendingSkin is a drawable of a skinned glTF node waiting for bindSkins.
type pendingSkin struct {
	drawable *Drawable
	node     int
	skin     int
	mesh     int
}

// skinBindBoundsKey names a skinned glTF node's bind-pose box in builder.skinBindBounds. The node is part of it because its own morph weights shape the parts.
type skinBindBoundsKey struct {
	doc  *gltf.Document
	node int
	skin int
	mesh int
}

// skinBindBoundsEntry is the box joints pose a skinned node's parts into.
type skinBindBoundsEntry struct {
	joints []math3d.Mat4
	bounds math3d.AABB
	// reach is the largest absolute coordinate of the skinned parts' rest vertices on each axis.
	reach math3d.Vec3
}

// skinBindBoundsTolerance is how far, relative to the box's largest side, joint matrices may move a vertex from where the cached ones put it for the cached box to be reused. It covers the float32 rounding that instances of a model at different placements get in inverse(node world) * joint world.
const skinBindBoundsTolerance = 1e-5

// reuse returns e's box grown by the farthest that joints, instead of e.joints, can move a vertex, or false when that is more than rounding. The distance is measured on the vertices rather than on matrix elements, because the same element difference is nothing for a mesh a meter wide and a visible error for one with coordinates in the thousands.
func (e *skinBindBoundsEntry) reuse(joints []math3d.Mat4) (math3d.AABB, bool) {
	if len(joints) != len(e.joints) {
		return math3d.AABB{}, false
	}
	var drift [3]float32
	for i := range joints {
		a, b := &e.joints[i], &joints[i]
		for r := range drift {
			drift[r] = max(drift[r], abs32(a[r]-b[r])*e.reach.X+abs32(a[4+r]-b[4+r])*e.reach.Y+abs32(a[8+r]-b[8+r])*e.reach.Z+abs32(a[12+r]-b[12+r]))
		}
	}
	size := e.bounds.Size()
	// Negated so that a NaN drift is a miss.
	if !(max(drift[0], drift[1], drift[2]) <= skinBindBoundsTolerance*max(size.X, size.Y, size.Z)) {
		return math3d.AABB{}, false
	}
	pad := math3d.Vec3{X: drift[0], Y: drift[1], Z: drift[2]}
	return math3d.AABB{Min: e.bounds.Min.Sub(pad), Max: e.bounds.Max.Add(pad)}, true
}

// skinBindBoundsReach returns the largest absolute coordinate of d's skinned
// parts' rest vertices on each axis, for skinBindBoundsEntry.reach.
func skinBindBoundsReach(d *Drawable) math3d.Vec3 {
	var reach math3d.Vec3
	for i := range d.Parts {
		p := &d.Parts[i]
		if p.Skin == nil {
			continue
		}
		if p.hasMeshBounds {
			if !p.meshBounds.Empty() {
				reach.X = max(reach.X, max(abs32(p.meshBounds.Min.X), abs32(p.meshBounds.Max.X)))
				reach.Y = max(reach.Y, max(abs32(p.meshBounds.Min.Y), abs32(p.meshBounds.Max.Y)))
				reach.Z = max(reach.Z, max(abs32(p.meshBounds.Min.Z), abs32(p.meshBounds.Max.Z)))
			}
			continue
		}
		for _, pos := range p.Mesh.Positions {
			reach.X = max(reach.X, abs32(pos.X))
			reach.Y = max(reach.Y, abs32(pos.Y))
			reach.Z = max(reach.Z, abs32(pos.Z))
		}
	}
	return reach
}

// nearIdentityBindBounds returns the conservative bind-pose AABB and vertex reach
// directly from cached rest-pose part bounds when every joint matrix is within
// skinBindBoundsTolerance of identity (the common glTF bind pose with float32
// inverse-bind rounding), avoiding an O(vertices) skinning pass.
func nearIdentityBindBounds(d *Drawable, joints []math3d.Mat4) (bounds math3d.AABB, reach math3d.Vec3, ok bool) {
	if len(d.Parts) == 0 {
		return math3d.AABB{}, math3d.Vec3{}, false
	}
	bounds = math3d.AABBEmpty()
	hasSkinned := false
	for i := range d.Parts {
		p := &d.Parts[i]
		if !p.hasMeshBounds {
			return math3d.AABB{}, math3d.Vec3{}, false
		}
		bounds = bounds.Union(p.meshBounds)
		if p.Skin != nil && !p.meshBounds.Empty() {
			hasSkinned = true
			reach.X = max(reach.X, max(abs32(p.meshBounds.Min.X), abs32(p.meshBounds.Max.X)))
			reach.Y = max(reach.Y, max(abs32(p.meshBounds.Min.Y), abs32(p.meshBounds.Max.Y)))
			reach.Z = max(reach.Z, max(abs32(p.meshBounds.Min.Z), abs32(p.meshBounds.Max.Z)))
		}
	}
	if !hasSkinned || bounds.Empty() {
		return bounds, reach, true
	}
	var drift [3]float32
	for i := range joints {
		m := &joints[i]
		dx := abs32(m[0]-1)*reach.X + abs32(m[4])*reach.Y + abs32(m[8])*reach.Z + abs32(m[12])
		dy := abs32(m[1])*reach.X + abs32(m[5]-1)*reach.Y + abs32(m[9])*reach.Z + abs32(m[13])
		dz := abs32(m[2])*reach.X + abs32(m[6])*reach.Y + abs32(m[10]-1)*reach.Z + abs32(m[14])
		drift[0] = max(drift[0], dx)
		drift[1] = max(drift[1], dy)
		drift[2] = max(drift[2], dz)
	}
	size := bounds.Size()
	// Negated so NaN drift is a miss.
	if !(max(drift[0], drift[1], drift[2]) <= skinBindBoundsTolerance*max(size.X, size.Y, size.Z)) {
		return math3d.AABB{}, math3d.Vec3{}, false
	}
	pad := math3d.Vec3{X: drift[0], Y: drift[1], Z: drift[2]}
	return math3d.AABB{Min: bounds.Min.Sub(pad), Max: bounds.Max.Add(pad)}, reach, true
}

// bindBounds returns the box joints pose d's parts into, from b.assets (or
// b.skinBindBounds without *Assets) when an earlier instance of the model
// already posed the same node.
func (b *builder) bindBounds(key skinBindBoundsKey, d *Drawable, joints []math3d.Mat4) math3d.AABB {
	if b.assets != nil {
		return b.assets.skinBindBounds(key, d, joints)
	}
	entry, cached := b.skinBindBounds[key]
	if cached {
		if bounds, ok := entry.reuse(joints); ok {
			return bounds
		}
	}
	bounds, reach, fastOK := nearIdentityBindBounds(d, joints)
	if !fastOK {
		bounds = d.skinnedBounds(joints)
	}
	if cached {
		return bounds
	}
	if !fastOK {
		reach = skinBindBoundsReach(d)
	}
	if b.skinBindBounds == nil {
		b.skinBindBounds = make(map[skinBindBoundsKey]skinBindBoundsEntry)
	}
	b.skinBindBounds[key] = skinBindBoundsEntry{joints: slices.Clone(joints), bounds: bounds, reach: reach}
	return bounds
}

// bindSkins gives each skinned drawable of the model its Skin once every node is built, and sets its node's LocalBounds to the skinned bind pose. A skin with a joint the object did not build is dropped and the drawable's parts draw rigidly.
func (g *gltfObject) bindSkins() {
	if len(g.skinned) == 0 {
		return
	}
	var skins map[int]*Skin
	if len(g.skinned) > 1 {
		skins = make(map[int]*Skin, min(len(g.skinned), len(g.doc.Skins)))
	}
	var jointStack [render3d.MaxSkinJoints]math3d.Mat4
	jointBuf := jointStack[:0]
	for _, ps := range g.skinned {
		var s *Skin
		if skins != nil {
			var ok bool
			s, ok = skins[ps.skin]
			if !ok {
				s = g.skin(ps.skin)
				skins[ps.skin] = s
			}
		} else {
			s = g.skin(ps.skin)
		}
		d := ps.drawable
		if s == nil {
			for i := range d.Parts {
				d.Parts[i].Skin = nil
			}
			if d.LODLevel() > 0 {
				g.lodProblems = append(g.lodProblems, fmt.Sprintf("node %q below an MSFT_lod alternate is skinned to a joint that is not built, so it is drawn without its skin", d.Node.Name))
			}
			continue
		}
		d.Skin = s
		jointBuf = s.JointMatrices(jointBuf, d.Node)
		if len(d.morphWeights) > 0 && anyNonZero(d.morphWeights) {
			// The object's own non-zero morph weights shape its parts, so no other instance shares the box.
			d.Node.SetLocalBounds(d.skinnedBounds(jointBuf))
			continue
		}
		d.Node.SetLocalBounds(g.bindBounds(skinBindBoundsKey{doc: g.doc, node: ps.node, skin: ps.skin, mesh: ps.mesh}, d, jointBuf))
	}
	g.skinned = nil
}

// skin returns the Skin of glTF skin si from the built joint nodes, or nil when one of its joints was not built.
func (g *gltfObject) skin(si int) *Skin {
	gs := &g.doc.Skins[si]
	nJoints := len(gs.Joints)
	joints := make([]*scene3d.Node, nJoints)
	for i, ni := range gs.Joints {
		if ni < 0 || ni >= len(g.nodes) {
			return nil
		}
		n := g.nodes[ni]
		if n == nil {
			return nil
		}
		joints[i] = n
	}
	// Share immutable JointNodes and InverseBind slices read-only with gs (capacity-capped so append cannot alias).
	var invBind []math3d.Mat4
	if len(gs.InverseBindMatrices) >= nJoints {
		invBind = gs.InverseBindMatrices[:nJoints:nJoints]
	} else {
		invBind = make([]math3d.Mat4, nJoints)
		copy(invBind, gs.InverseBindMatrices)
		for i := len(gs.InverseBindMatrices); i < nJoints; i++ {
			invBind[i] = math3d.Mat4Identity()
		}
	}
	return &Skin{
		Name:        gs.Name,
		Joints:      joints,
		JointNodes:  gs.Joints[:nJoints:nJoints],
		InverseBind: invBind,
	}
}

// skinnedBounds returns the bounds of d's parts in its node's space with the parts that have a PartSkin skinned by joints.
func (d *Drawable) skinnedBounds(joints []math3d.Mat4) math3d.AABB {
	bounds := math3d.AABBEmpty()
	for i := range d.Parts {
		p := &d.Parts[i]
		if p.Skin == nil {
			bounds = bounds.Union(p.Mesh.Bounds())
			continue
		}
		bounds = bounds.Union(skinnedBounds(&p.Mesh, p.Skin, joints))
	}
	return bounds
}

// skinMesh skins m's positions and normals by joints with linear blend skinning (render3d.SkinVertex, which the GPU skinning shaders match) into pos and nrm, reusing their storage, and returns them with the skinned positions' bounds. When every joint matrix is exact identity, rest positions and normals are copied verbatim to preserve bit-exact rest pose without weight-sum rounding drift.
func skinMesh(pos, nrm []math3d.Vec3, m *render3d.Mesh, ps *PartSkin, joints []math3d.Mat4) ([]math3d.Vec3, []math3d.Vec3, math3d.AABB) {
	n := len(m.Positions)
	pos = resizeVec3(pos, n)
	hasNormals := len(m.Normals) == n
	if hasNormals {
		nrm = resizeVec3(nrm, n)
	} else {
		nrm = nrm[:0]
	}
	bounds := math3d.AABBEmpty()
	if allIdentityMatrices(joints) {
		copy(pos, m.Positions)
		if hasNormals {
			copy(nrm, m.Normals)
		}
		for _, p := range pos {
			bounds = bounds.ExpandPoint(p)
		}
		return pos, nrm, bounds
	}
	for i, p := range m.Positions {
		var normal math3d.Vec3
		if hasNormals {
			normal = m.Normals[i]
		}
		sp, sn := render3d.SkinVertex(p, normal, ps.Joints[i], ps.Weights[i], joints)
		pos[i] = sp
		if hasNormals {
			nrm[i] = sn
		}
		bounds = bounds.ExpandPoint(sp)
	}
	return pos, nrm, bounds
}

// skinnedBounds returns the box skinMesh gives m's positions skinned by joints, without keeping the vertices, for a part the GPU skins.
func skinnedBounds(m *render3d.Mesh, ps *PartSkin, joints []math3d.Mat4) math3d.AABB {
	positions := m.Positions
	n := len(positions)
	if n == 0 {
		return math3d.AABBEmpty()
	}
	if allIdentityMatrices(joints) {
		p0 := positions[0]
		minX, minY, minZ := p0.X, p0.Y, p0.Z
		maxX, maxY, maxZ := p0.X, p0.Y, p0.Z
		for _, p := range positions[1:] {
			if p.X < minX {
				minX = p.X
			} else if p.X > maxX {
				maxX = p.X
			}
			if p.Y < minY {
				minY = p.Y
			} else if p.Y > maxY {
				maxY = p.Y
			}
			if p.Z < minZ {
				minZ = p.Z
			} else if p.Z > maxZ {
				maxZ = p.Z
			}
		}
		return math3d.AABB{
			Min: math3d.Vec3{X: minX, Y: minY, Z: minZ},
			Max: math3d.Vec3{X: maxX, Y: maxY, Z: maxZ},
		}
	}
	weights := ps.Weights[:n]
	jointIdxs := ps.Joints[:n]
	nJoints := len(joints)
	ident := math3d.Mat4Identity()
	preNorm := ps.normalized

	var minX, minY, minZ, maxX, maxY, maxZ float32
	for i := range positions {
		p := positions[i]
		w := weights[i]
		if !preNorm {
			if w.X >= 0 && w.Y >= 0 && w.Z >= 0 && w.W >= 0 {
				sum := w.X + w.Y + w.Z + w.W
				if sum != 1 {
					if sum >= 1e-30 && sum <= 1e30 {
						inv := 1 / sum
						w.X *= inv
						w.Y *= inv
						w.Z *= inv
						w.W *= inv
					} else {
						w = render3d.NormalizeSkinWeights(w)
					}
				}
			} else {
				w = render3d.NormalizeSkinWeights(w)
			}
		}
		js := jointIdxs[i]
		var x, y, z float32
		if w.Y == 0 && w.Z == 0 && w.W == 0 && w.X == 1 {
			jm := &ident
			if idx := int(js[0]); idx < nJoints {
				jm = &joints[idx]
			}
			x = jm[0]*p.X + jm[4]*p.Y + jm[8]*p.Z + jm[12]
			y = jm[1]*p.X + jm[5]*p.Y + jm[9]*p.Z + jm[13]
			z = jm[2]*p.X + jm[6]*p.Y + jm[10]*p.Z + jm[14]
		} else {
			if w.X != 0 {
				jm := &ident
				if idx := int(js[0]); idx < nJoints {
					jm = &joints[idx]
				}
				x = (jm[0]*p.X + jm[4]*p.Y + jm[8]*p.Z + jm[12]) * w.X
				y = (jm[1]*p.X + jm[5]*p.Y + jm[9]*p.Z + jm[13]) * w.X
				z = (jm[2]*p.X + jm[6]*p.Y + jm[10]*p.Z + jm[14]) * w.X
			}
			if w.Y != 0 {
				jm := &ident
				if idx := int(js[1]); idx < nJoints {
					jm = &joints[idx]
				}
				x += (jm[0]*p.X + jm[4]*p.Y + jm[8]*p.Z + jm[12]) * w.Y
				y += (jm[1]*p.X + jm[5]*p.Y + jm[9]*p.Z + jm[13]) * w.Y
				z += (jm[2]*p.X + jm[6]*p.Y + jm[10]*p.Z + jm[14]) * w.Y
			}
			if w.Z != 0 {
				jm := &ident
				if idx := int(js[2]); idx < nJoints {
					jm = &joints[idx]
				}
				x += (jm[0]*p.X + jm[4]*p.Y + jm[8]*p.Z + jm[12]) * w.Z
				y += (jm[1]*p.X + jm[5]*p.Y + jm[9]*p.Z + jm[13]) * w.Z
				z += (jm[2]*p.X + jm[6]*p.Y + jm[10]*p.Z + jm[14]) * w.Z
			}
			if w.W != 0 {
				jm := &ident
				if idx := int(js[3]); idx < nJoints {
					jm = &joints[idx]
				}
				x += (jm[0]*p.X + jm[4]*p.Y + jm[8]*p.Z + jm[12]) * w.W
				y += (jm[1]*p.X + jm[5]*p.Y + jm[9]*p.Z + jm[13]) * w.W
				z += (jm[2]*p.X + jm[6]*p.Y + jm[10]*p.Z + jm[14]) * w.W
			}
		}
		if i == 0 {
			minX, minY, minZ = x, y, z
			maxX, maxY, maxZ = x, y, z
		} else {
			if x < minX {
				minX = x
			} else if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			} else if y > maxY {
				maxY = y
			}
			if z < minZ {
				minZ = z
			} else if z > maxZ {
				maxZ = z
			}
		}
	}
	return math3d.AABB{
		Min: math3d.Vec3{X: minX, Y: minY, Z: minZ},
		Max: math3d.Vec3{X: maxX, Y: maxY, Z: maxZ},
	}
}

// skinWeightPerJoint returns the normalized skin weight ps gives each joint, summed over its vertices and indexed by joint.
func skinWeightPerJoint(ps *PartSkin) []float32 {
	var total []float32
	for i, js := range ps.Joints {
		w := render3d.NormalizeSkinWeights(ps.Weights[i])
		for k, wk := range [4]float32{w.X, w.Y, w.Z, w.W} {
			if wk == 0 {
				continue
			}
			j := int(js[k])
			if j >= len(total) {
				total = append(total, make([]float32, j+1-len(total))...)
			}
			total[j] += wk
		}
	}
	if total == nil {
		total = []float32{}
	}
	return total
}

// jointsMirror reports whether the joints carrying more than half of jointWeight (skinWeightPerJoint) have joint matrices with a negative determinant, which reverse the winding of the triangles they move. A joint past joints skins with identity, which does not mirror.
func jointsMirror(jointWeight []float32, joints []math3d.Mat4) bool {
	var mirrored, total float32
	for j, w := range jointWeight {
		if w == 0 {
			continue
		}
		total += w
		if j < len(joints) && joints[j].Mat3().Det() < 0 {
			mirrored += w
		}
	}
	return mirrored*2 > total
}

// skinTangents skins m's tangents by joints into dst, reusing its storage, for the normals skinMesh returned as nrm: each tangent's xyz goes through the vertex's blended joint matrix (the linear part render3d.SkinVertex moves the normal with), is made orthogonal to the skinned normal and normalized, and keeps its W handedness, negated where that blended matrix mirrors, because cross(N, T) then flips against the transformed bitangent. It returns dst emptied when m has no tangent per position, and copies them verbatim when every joint matrix is exact identity, as skinMesh does.
func skinTangents(dst []math3d.Vec4, m *render3d.Mesh, nrm []math3d.Vec3, ps *PartSkin, joints []math3d.Mat4) []math3d.Vec4 {
	n := len(m.Positions)
	if len(m.Tangents) != n || n == 0 {
		return dst[:0]
	}
	if cap(dst) < n {
		dst = make([]math3d.Vec4, n)
	}
	dst = dst[:n]
	if allIdentityMatrices(joints) {
		copy(dst, m.Tangents)
		return dst
	}
	hasNormals := len(nrm) == n
	ident := math3d.Mat4Identity().Mat3()
	for i, t := range m.Tangents {
		w := render3d.NormalizeSkinWeights(ps.Weights[i])
		ws := [4]float32{w.X, w.Y, w.Z, w.W}
		var blend math3d.Mat3
		for k, wk := range ws {
			jm := ident
			if idx := int(ps.Joints[i][k]); idx < len(joints) {
				jm = joints[idx].Mat3()
			}
			for e := range blend {
				blend[e] += jm[e] * wk
			}
		}
		st := blend.MulVec3(math3d.Vec3{X: t.X, Y: t.Y, Z: t.Z})
		if hasNormals {
			st = st.Sub(nrm[i].Scale(st.Dot(nrm[i])))
		}
		if st.LenSq() > 1e-12 {
			st = st.Norm()
		}
		handed := t.W
		if blend.Det() < 0 {
			handed = -handed
		}
		dst[i] = math3d.Vec4{X: st.X, Y: st.Y, Z: st.Z, W: handed}
	}
	return dst
}
func allIdentityMatrices(mats []math3d.Mat4) bool {
	ident := math3d.Mat4Identity()
	for i := range mats {
		if mats[i] != ident {
			return false
		}
	}
	return true
}

// cornerSkin returns ps laid out for the vertices expandMeshWithCornerUV2 makes from a mesh drawn by indices: one influence per index. It returns ps unchanged when it is nil or an index is past its vertices, which registerBuilt then reports as a mismatch.
func cornerSkin(ps *PartSkin, indices []uint32) *PartSkin {
	if ps == nil {
		return nil
	}
	out := &PartSkin{Joints: make([][4]uint16, len(indices)), Weights: make([]math3d.Vec4, len(indices))}
	for c, v := range indices {
		if int(v) >= len(ps.Joints) || int(v) >= len(ps.Weights) {
			return ps
		}
		out.Joints[c], out.Weights[c] = ps.Joints[v], ps.Weights[v]
	}
	return out
}

func resizeVec3(s []math3d.Vec3, n int) []math3d.Vec3 {
	if cap(s) < n {
		return make([]math3d.Vec3, n)
	}
	return s[:n]
}

// primitiveSkin returns the joint influences of a triangle primitive's vertices for a mesh of count vertices built from it: one per primitive vertex, or one per triangle corner when primitiveMesh flat-shaded a primitive without normals. Each vertex keeps the four largest influences across the primitive's JOINTS_n / WEIGHTS_n sets, as render3d.GLTFSkinInfluences selects them. It returns nil when the primitive has no JOINTS_0 and WEIGHTS_0, which leaves the part rigid.
func primitiveSkin(prim *gltf.Primitive, skin *gltf.Skin, count int) (*PartSkin, error) {
	n := len(prim.Positions)
	if len(prim.Joints0) != n || len(prim.Weights0) != n || n == 0 {
		return nil, nil
	}
	if err := checkSkinJoints(prim.Joints0, 0, skin); err != nil {
		return nil, err
	}
	hasExtraSets := false
	for set := 1; set < len(prim.Joints) && set < len(prim.Weights); set++ {
		// GLTFSkinInfluences reads only complete sets.
		if len(prim.Joints[set]) == n && len(prim.Weights[set]) == n {
			if err := checkSkinJoints(prim.Joints[set], set, skin); err != nil {
				return nil, err
			}
			hasExtraSets = true
		}
	}
	// Fast path: authored normals (no flat-shading expansion) and a single skinning set
	// (JOINTS_0/WEIGHTS_0). Reuse prim.Joints0 read-only, and reuse prim.Weights0 read-only
	// when all weights are already normalized (copy-on-first-diff otherwise).
	if len(prim.Normals) > 0 && !hasExtraSets {
		if count != n {
			return nil, fmt.Errorf("%d skinned vertices for %d mesh vertices", n, count)
		}
		var weights []math3d.Vec4
		for v, w := range prim.Weights0 {
			nw := render3d.NormalizeSkinWeights(w)
			if nw != w {
				weights = make([]math3d.Vec4, count)
				copy(weights[:v], prim.Weights0[:v])
				weights[v] = nw
				for i := v + 1; i < count; i++ {
					weights[i] = render3d.NormalizeSkinWeights(prim.Weights0[i])
				}
				break
			}
		}
		if weights == nil {
			weights = prim.Weights0
		}
		return &PartSkin{Joints: prim.Joints0, Weights: weights, normalized: true}, nil
	}
	src := func(v int) int { return v }
	// primitiveMesh flat-shades exactly the primitives without normals, through their triangle list, so the corner mapping follows that test and not the vertex counts, which can match by accident.
	if len(prim.Normals) == 0 {
		idx, err := triangleList(prim.Mode, prim.Indices, n)
		if err != nil {
			return nil, err
		}
		if len(idx) == 0 {
			idx = make([]uint32, n-n%3)
			for i := range idx {
				idx[i] = uint32(i)
			}
		}
		if len(idx) != count {
			return nil, fmt.Errorf("%d skinned vertices for %d mesh vertices", len(idx), count)
		}
		src = func(v int) int { return int(idx[v]) }
	} else if count != n {
		return nil, fmt.Errorf("%d skinned vertices for %d mesh vertices", n, count)
	}
	ps := &PartSkin{Joints: make([][4]uint16, count), Weights: make([]math3d.Vec4, count), normalized: true}
	for v := range count {
		s := src(v)
		ps.Joints[v], ps.Weights[v], _ = render3d.GLTFSkinInfluences(prim, s)
	}
	return ps, nil
}

// checkSkinJoints reports the first joint index of skinning set set that is past skin's joints.
func checkSkinJoints(joints [][4]uint16, set int, skin *gltf.Skin) error {
	for vi, js := range joints {
		for _, j := range js {
			if int(j) >= len(skin.Joints) {
				if set == 0 {
					return fmt.Errorf("vertex %d joint %d is past skin %q's %d joints", vi, j, skin.Name, len(skin.Joints))
				}
				return fmt.Errorf("JOINTS_%d vertex %d joint %d is past skin %q's %d joints", set, vi, j, skin.Name, len(skin.Joints))
			}
		}
	}
	return nil
}

// isJoint reports whether glTF node ni is a joint of one of doc's skins. Build makes a ModelNode that is a joint a child of the object's node, so posing it moves the skeleton and leaves the object's node where the scene file puts it.
func isJoint(doc *gltf.Document, ni int) bool {
	for si := range doc.Skins {
		if slices.Contains(doc.Skins[si].Joints, ni) {
			return true
		}
	}
	return false
}
