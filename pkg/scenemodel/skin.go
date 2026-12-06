package scenemodel

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/game/pkg/anim3d"
	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

// Skin is the skeleton that deforms a skinned Drawable: the nodes Build made for a glTF skin's joints and their inverse bind matrices. Posing a skinned model means setting Local on its joint nodes, directly or with ApplyPose; Renderer reads the joints' world transforms every frame.
type Skin struct {
	// Name is the glTF skin's name.
	Name string
	// Joints are the joint nodes in the skin's joint order, which PartSkin.Joints index.
	Joints []*scene3d.Node
	// JointNodes are the glTF node indices of Joints, in the same order: the indices an anim3d.Pose from anim3d.Player.Pose or a rig from anim3d.NewRig uses.
	JointNodes []int
	// InverseBind holds each joint's inverse bind matrix, the identity when the model gives none.
	InverseBind []math3d.Mat4
}

// PartSkin holds the joint influences of each vertex of a skinned Part's Mesh, one entry per position.
type PartSkin struct {
	// Joints are up to four indices into the drawable's Skin.Joints per vertex.
	Joints [][4]uint16
	// Weights are the four influences' weights per vertex, normalized to sum to 1.
	Weights []math3d.Vec4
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

// JointMatrices appends to dst[:0] each joint's skinning matrix in the space of node at: inverse(at's world) * joint world * inverse bind. They move a skinned vertex from the mesh's bind space to where it draws in at's space, so a mesh drawn at at with these matrices lands where glTF places it, by its joints alone. A nil at, or one whose world matrix has no inverse, gives world-space matrices.
func (s *Skin) JointMatrices(dst []math3d.Mat4, at *scene3d.Node) []math3d.Mat4 {
	dst = dst[:0]
	if s == nil {
		return dst
	}
	inv := math3d.Mat4Identity()
	if at != nil {
		if m, ok := at.WorldMatrix().Inverse(); ok {
			inv = m
		}
	}
	for i, j := range s.Joints {
		m := j.WorldMatrix()
		if i < len(s.InverseBind) {
			m = m.Mul(s.InverseBind[i])
		}
		dst = append(dst, inv.Mul(m))
	}
	return dst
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
	skin     int
}

// bindSkins gives each skinned drawable of the model its Skin once every node is built, and sets its node's LocalBounds to the skinned bind pose. A skin with a joint the object did not build is dropped and the drawable's parts draw rigidly.
func (g *gltfObject) bindSkins() {
	skins := make(map[int]*Skin)
	for _, ps := range g.skinned {
		s, ok := skins[ps.skin]
		if !ok {
			s = g.skin(ps.skin)
			skins[ps.skin] = s
		}
		d := ps.drawable
		if s == nil {
			for i := range d.Parts {
				d.Parts[i].Skin = nil
			}
			continue
		}
		d.Skin = s
		d.Node.SetLocalBounds(d.skinnedBounds(s.JointMatrices(nil, d.Node), nil, nil))
	}
	g.skinned = nil
}

// skin returns the Skin of glTF skin si from the built joint nodes, or nil when one of its joints was not built.
func (g *gltfObject) skin(si int) *Skin {
	gs := &g.doc.Skins[si]
	s := &Skin{Name: gs.Name, Joints: make([]*scene3d.Node, len(gs.Joints)), JointNodes: append([]int(nil), gs.Joints...), InverseBind: make([]math3d.Mat4, len(gs.Joints))}
	for i, ni := range gs.Joints {
		n := g.nodes[ni]
		if n == nil {
			return nil
		}
		s.Joints[i] = n
		s.InverseBind[i] = math3d.Mat4Identity()
		if i < len(gs.InverseBindMatrices) {
			s.InverseBind[i] = gs.InverseBindMatrices[i]
		}
	}
	return s
}

// skinnedBounds returns the bounds of d's parts in its node's space with the parts that have a PartSkin skinned by joints, reusing pos and nrm as scratch.
func (d *Drawable) skinnedBounds(joints []math3d.Mat4, pos, nrm []math3d.Vec3) math3d.AABB {
	bounds := math3d.AABBEmpty()
	for i := range d.Parts {
		p := &d.Parts[i]
		if p.Skin == nil {
			bounds = bounds.Union(p.Mesh.Bounds())
			continue
		}
		var b math3d.AABB
		pos, nrm, b = skinMesh(pos, nrm, &p.Mesh, p.Skin, joints)
		bounds = bounds.Union(b)
	}
	return bounds
}

// skinMesh skins m's positions and normals by joints with linear blend skinning (render3d.SkinVertex, which the GPU skinning shaders match) into pos and nrm, reusing their storage, and returns them with the skinned positions' bounds.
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

// primitiveSkin returns the joint influences of a triangle primitive's vertices for a mesh of count vertices built from it: one per primitive vertex, or one per triangle corner when primitiveMesh flat-shaded a primitive without normals. It returns nil when the primitive has no JOINTS_0 and WEIGHTS_0, which leaves the part rigid.
func primitiveSkin(prim *gltf.Primitive, skin *gltf.Skin, count int) (*PartSkin, error) {
	n := len(prim.Positions)
	if len(prim.Joints0) != n || len(prim.Weights0) != n || n == 0 {
		return nil, nil
	}
	for vi, js := range prim.Joints0 {
		for _, j := range js {
			if int(j) >= len(skin.Joints) {
				return nil, fmt.Errorf("vertex %d joint %d is past skin %q's %d joints", vi, j, skin.Name, len(skin.Joints))
			}
		}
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
	ps := &PartSkin{Joints: make([][4]uint16, count), Weights: make([]math3d.Vec4, count)}
	for v := range count {
		s := src(v)
		ps.Joints[v] = prim.Joints0[s]
		ps.Weights[v] = render3d.NormalizeSkinWeights(prim.Weights0[s])
	}
	return ps, nil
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
