package anim3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// BoneDesc describes one joint when constructing a Rig programmatically without
// a glTF document (see NewRigFromBones).
type BoneDesc struct {
	// Name is the bone's unique lookup name. Unnamed bones are allowed and still
	// participate in the hierarchy by index.
	Name string
	// Parent is the parent joint's index, or -1 for a root joint.
	Parent int
	// Rest is the joint's local rest (bind) TRS transform. A zero Scale or zero
	// Rotation defaults to identity when NewRigFromBones normalizes the rig.
	Rest math3d.Transform
}

// Rig stores a skeleton's immutable joint hierarchy, rest pose, topological
// evaluation order, and bone-name index for pose modifiers and IK solvers.
//
// Joint indices match doc.Nodes (0..len(doc.Nodes)-1) for rigs built with
// NewRig, aligning directly with Pose.Joints from ClipFromGLTF, StateMachine,
// LayerStack, Player, and Graph.
type Rig struct {
	parents     []int
	evalOrder   []int
	evalPos     []int
	subtreeEnd  []int
	names       []string
	restLocal   []math3d.Transform
	nameToIndex map[string]int
}

func computeSubtreeRanges(parents, evalOrder []int) (evalPos, subtreeEnd []int) {
	n := len(parents)
	evalPos = make([]int, n)
	subtreeEnd = make([]int, n)
	for pos, idx := range evalOrder {
		evalPos[idx] = pos
		subtreeEnd[idx] = pos + 1
	}
	for k := len(evalOrder) - 1; k >= 0; k-- {
		idx := evalOrder[k]
		if p := parents[idx]; p >= 0 && subtreeEnd[idx] > subtreeEnd[p] {
			subtreeEnd[p] = subtreeEnd[idx]
		}
	}
	return evalPos, subtreeEnd
}

// NewRig builds a Rig from doc's node hierarchy and skinIndex.
//
// When doc defines one or more skins, skinIndex must be in [0, len(doc.Skins))
// and only nodes listed in that skin's Joints (plus its Skeleton root, when
// set) are registered in the bone-name index, preventing non-skin mesh nodes
// from being addressed as bones. When doc has no skins, skinIndex must be 0 and
// all named nodes are registered.
func NewRig(doc *gltf.Document, skinIndex int) (*Rig, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}

	n := len(doc.Nodes)
	parents, evalOrder, err := buildNodeOrder(doc.Nodes)
	if err != nil {
		return nil, err
	}

	nameToIndex := make(map[string]int)

	if len(doc.Skins) > 0 {
		if skinIndex < 0 || skinIndex >= len(doc.Skins) {
			return nil, fmt.Errorf("%w: %d (count %d)", ErrInvalidSkin, skinIndex, len(doc.Skins))
		}
		skin := &doc.Skins[skinIndex]
		addSkinNode := func(nodeIdx int) error {
			if nodeIdx < 0 || nodeIdx >= n {
				return fmt.Errorf("%w: skin %d references out-of-range node %d", ErrInvalidSkin, skinIndex, nodeIdx)
			}
			name := doc.Nodes[nodeIdx].Name
			if name != "" {
				if _, exists := nameToIndex[name]; !exists {
					nameToIndex[name] = nodeIdx
				}
			}
			return nil
		}
		if skin.Skeleton >= 0 {
			if err := addSkinNode(skin.Skeleton); err != nil {
				return nil, err
			}
		}
		for _, j := range skin.Joints {
			if err := addSkinNode(j); err != nil {
				return nil, err
			}
		}
	} else {
		if skinIndex != 0 {
			return nil, fmt.Errorf("%w: %d (document has no skins)", ErrInvalidSkin, skinIndex)
		}
		for i := range doc.Nodes {
			name := doc.Nodes[i].Name
			if name != "" {
				if _, exists := nameToIndex[name]; !exists {
					nameToIndex[name] = i
				}
			}
		}
	}

	return newDocRig(doc, parents, evalOrder, nameToIndex), nil
}

// NewRigAllSkins builds a Rig from doc's node hierarchy whose bone-name index holds the joints (and Skeleton roots) of every skin, for a model assembled from several skinned meshes, such as a body and garments bound to the same joint nodes. A document without skins registers every named node, as NewRig(doc, 0) does. Two skins naming different nodes with the same bone name is an ErrSkinBoneConflict error, since a bone map could then drive only one of them; within one skin the first node wins, as in NewRig.
func NewRigAllSkins(doc *gltf.Document) (*Rig, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}
	if len(doc.Skins) == 0 {
		return NewRig(doc, 0)
	}
	parents, evalOrder, err := buildNodeOrder(doc.Nodes)
	if err != nil {
		return nil, err
	}
	nameToIndex := make(map[string]int)
	nameSkin := make(map[string]int)
	for si := range doc.Skins {
		skin := &doc.Skins[si]
		nodes := skin.Joints
		if skin.Skeleton >= 0 {
			nodes = append([]int{skin.Skeleton}, skin.Joints...)
		}
		for _, j := range nodes {
			if j < 0 || j >= len(doc.Nodes) {
				return nil, fmt.Errorf("%w: skin %d references out-of-range node %d", ErrInvalidSkin, si, j)
			}
			name := doc.Nodes[j].Name
			if name == "" {
				continue
			}
			prev, exists := nameToIndex[name]
			switch {
			case !exists:
				nameToIndex[name], nameSkin[name] = j, si
			case prev != j && nameSkin[name] != si:
				return nil, fmt.Errorf("%w: skins %d and %d both name a bone %q, as nodes %d and %d; rename one so a bone map can drive both", ErrSkinBoneConflict, nameSkin[name], si, name, prev, j)
			}
		}
	}
	return newDocRig(doc, parents, evalOrder, nameToIndex), nil
}

// newDocRig completes a Rig over every node of doc with the given hierarchy and bone-name index, taking each node's rest transform from doc.
func newDocRig(doc *gltf.Document, parents, evalOrder []int, nameToIndex map[string]int) *Rig {
	n := len(doc.Nodes)
	names := make([]string, n)
	restLocal := make([]math3d.Transform, n)

	for i := range doc.Nodes {
		node := &doc.Nodes[i]
		names[i] = node.Name
		tr := sanitizeTransform(math3d.Transform{
			Pos:   node.Translation,
			Rot:   node.Rotation,
			Scale: node.Scale,
		})
		if node.HasMatrix {
			if pos, rot, scale, ok := node.LocalMatrix.Decompose(); ok {
				tr = sanitizeTransform(math3d.Transform{Pos: pos, Rot: rot, Scale: scale})
			}
		}
		restLocal[i] = tr
	}

	evalPos, subtreeEnd := computeSubtreeRanges(parents, evalOrder)
	return &Rig{
		parents:     parents,
		evalOrder:   evalOrder,
		evalPos:     evalPos,
		subtreeEnd:  subtreeEnd,
		names:       names,
		restLocal:   restLocal,
		nameToIndex: nameToIndex,
	}
}

// NewRigFromBones builds a Rig from an explicit slice of BoneDesc entries.
// Parent indices must be -1 (root) or in [0, len(bones)), and the hierarchy
// must be acyclic.
func NewRigFromBones(bones []BoneDesc) (*Rig, error) {
	n := len(bones)
	parents := make([]int, n)
	children := make([][]int, n)
	for i, b := range bones {
		if b.Parent < -1 || b.Parent >= n {
			return nil, fmt.Errorf("anim3d: bone %d (%q) has out-of-range parent %d", i, b.Name, b.Parent)
		}
		if b.Parent == i {
			return nil, fmt.Errorf("anim3d: bone %d (%q) is its own parent (cycle)", i, b.Name)
		}
		parents[i] = b.Parent
		if b.Parent >= 0 {
			children[b.Parent] = append(children[b.Parent], i)
		}
	}

	state := make([]uint8, n)
	evalOrder := make([]int, 0, n)
	var visit func(int) error
	visit = func(idx int) error {
		switch state[idx] {
		case 1:
			return fmt.Errorf("anim3d: cycle detected involving bone %d", idx)
		case 2:
			return nil
		}
		state[idx] = 1
		evalOrder = append(evalOrder, idx)
		for _, ch := range children[idx] {
			if err := visit(ch); err != nil {
				return err
			}
		}
		state[idx] = 2
		return nil
	}
	for i := range n {
		if parents[i] == -1 {
			if err := visit(i); err != nil {
				return nil, err
			}
		}
	}
	for i, s := range state {
		if s != 2 {
			return nil, fmt.Errorf("anim3d: cycle detected in bone hierarchy at bone %d", i)
		}
	}

	names := make([]string, n)
	restLocal := make([]math3d.Transform, n)
	nameToIndex := make(map[string]int, n)
	for i, b := range bones {
		names[i] = b.Name
		if b.Name != "" {
			if _, exists := nameToIndex[b.Name]; !exists {
				nameToIndex[b.Name] = i
			}
		}
		restLocal[i] = sanitizeTransform(b.Rest)
	}

	evalPos, subtreeEnd := computeSubtreeRanges(parents, evalOrder)
	return &Rig{
		parents:     parents,
		evalOrder:   evalOrder,
		evalPos:     evalPos,
		subtreeEnd:  subtreeEnd,
		names:       names,
		restLocal:   restLocal,
		nameToIndex: nameToIndex,
	}, nil
}

// JointCount returns the total number of joints in the rig.
func (r *Rig) JointCount() int {
	if r == nil {
		return 0
	}
	return len(r.parents)
}

// BoneIndex looks up a bone by name and returns its joint index and true, or
// (-1, false) when not found.
func (r *Rig) BoneIndex(name string) (int, bool) {
	if r == nil || name == "" {
		return -1, false
	}
	idx, ok := r.nameToIndex[name]
	if !ok {
		return -1, false
	}
	return idx, true
}

// BoneName returns the name of joint index, or "" if out of range.
func (r *Rig) BoneName(index int) string {
	if r == nil || index < 0 || index >= len(r.names) {
		return ""
	}
	return r.names[index]
}

// BoneNames returns the names of every addressable bone in the rig (registered
// in its bone-name index) in joint-index order, omitting unnamed nodes,
// non-skin nodes, and duplicate names shadowed by an earlier joint. The
// returned slice can be passed directly to GuessBoneMap or GuessProfileBoneMap.
func (r *Rig) BoneNames() []string {
	if r == nil || len(r.nameToIndex) == 0 {
		return nil
	}
	out := make([]string, 0, len(r.nameToIndex))
	for i, name := range r.names {
		if idx, ok := r.nameToIndex[name]; ok && idx == i {
			out = append(out, name)
		}
	}
	return out
}

// Parent returns the parent joint index of index, or -1 for roots or out-of-range indices.
func (r *Rig) Parent(index int) int {
	if r == nil || index < 0 || index >= len(r.parents) {
		return -1
	}
	return r.parents[index]
}

// RestTransform returns the rest (bind) local TRS transform of joint index, or
// TransformIdentity if out of range.
func (r *Rig) RestTransform(index int) math3d.Transform {
	if r == nil || index < 0 || index >= len(r.restLocal) {
		return math3d.TransformIdentity()
	}
	return r.restLocal[index]
}

// RestPose returns a fresh Pose initialized to the rig's rest transforms.
func (r *Rig) RestPose() Pose {
	if r == nil || len(r.restLocal) == 0 {
		return Pose{}
	}
	joints := make([]math3d.Transform, len(r.restLocal))
	copy(joints, r.restLocal)
	return Pose{Joints: joints}
}

// IsDescendant reports whether descendant is a strict descendant of ancestor in
// the rig's hierarchy.
func (r *Rig) IsDescendant(ancestor, descendant int) bool {
	if r == nil || ancestor < 0 || ancestor >= len(r.parents) || descendant < 0 || descendant >= len(r.parents) || ancestor == descendant {
		return false
	}
	for cur := r.parents[descendant]; cur >= 0; cur = r.parents[cur] {
		if cur == ancestor {
			return true
		}
	}
	return false
}

// Chain returns the ordered slice of joint indices from rootName down to
// tipName inclusive ([root, ..., tip]), or (nil, false) if either name is
// unknown or tipName is not equal to or a descendant of rootName.
func (r *Rig) Chain(rootName, tipName string) ([]int, bool) {
	if r == nil {
		return nil, false
	}
	rootIdx, ok := r.BoneIndex(rootName)
	if !ok {
		return nil, false
	}
	tipIdx, ok := r.BoneIndex(tipName)
	if !ok {
		return nil, false
	}
	return r.chainByIndex(rootIdx, tipIdx)
}

func (r *Rig) chainByIndex(rootIdx, tipIdx int) ([]int, bool) {
	if r == nil || rootIdx < 0 || rootIdx >= len(r.parents) || tipIdx < 0 || tipIdx >= len(r.parents) {
		return nil, false
	}
	var rev []int
	cur := tipIdx
	for cur >= 0 {
		rev = append(rev, cur)
		if cur == rootIdx {
			for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
				rev[i], rev[j] = rev[j], rev[i]
			}
			return rev, true
		}
		cur = r.parents[cur]
	}
	return nil, false
}

func sanitizeTransform(t math3d.Transform) math3d.Transform {
	// Fast path: if the sum of all 10 components times 0 equals 0, none are NaN/Inf.
	sum := t.Pos.X + t.Pos.Y + t.Pos.Z +
		t.Rot.X + t.Rot.Y + t.Rot.Z + t.Rot.W +
		t.Scale.X + t.Scale.Y + t.Scale.Z
	if sum*0 == 0 {
		lenSq := t.Rot.X*t.Rot.X + t.Rot.Y*t.Rot.Y + t.Rot.Z*t.Rot.Z + t.Rot.W*t.Rot.W
		if lenSq >= 1-1e-5 && lenSq <= 1+1e-5 && (t.Scale.X != 0 || t.Scale.Y != 0 || t.Scale.Z != 0) {
			return t
		}
	}
	return sanitizeTransformSlow(t)
}

func sanitizeTransformSlow(t math3d.Transform) math3d.Transform {
	if !t.Pos.IsFinite() {
		t.Pos = math3d.Vec3Zero()
	}
	t.Rot = sanitizeQuat(t.Rot)
	if !t.Scale.IsFinite() || (t.Scale.X == 0 && t.Scale.Y == 0 && t.Scale.Z == 0) {
		t.Scale = math3d.Vec3One()
	}
	return t
}

func sanitizeQuat(q math3d.Quat) math3d.Quat {
	if (q.X+q.Y+q.Z+q.W)*0 == 0 {
		lenSq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
		if lenSq >= 1-1e-5 && lenSq <= 1+1e-5 {
			return q
		}
		if lenSq < 1e-12 {
			return math3d.QuatIdentity()
		}
		inv := float32(1 / math.Sqrt(float64(lenSq)))
		return math3d.Quat{X: q.X * inv, Y: q.Y * inv, Z: q.Z * inv, W: q.W * inv}
	}
	return sanitizeQuatSlow(q)
}

func sanitizeQuatSlow(q math3d.Quat) math3d.Quat {
	if !isQuatFinite(q) {
		return math3d.QuatIdentity()
	}
	lenSq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if lenSq < 1e-12 {
		return math3d.QuatIdentity()
	}
	diff := lenSq - 1
	if diff >= -1e-5 && diff <= 1e-5 {
		return q
	}
	inv := float32(1 / math.Sqrt(float64(lenSq)))
	return math3d.Quat{X: q.X * inv, Y: q.Y * inv, Z: q.Z * inv, W: q.W * inv}
}

func isQuatFinite(q math3d.Quat) bool {
	return (math3d.Vec3{X: q.X, Y: q.Y, Z: q.Z}).IsFinite() && isFiniteFloat32(q.W)
}

func isMat4Finite(m math3d.Mat4) bool {
	for _, v := range m {
		if !isFiniteFloat32(v) {
			return false
		}
	}
	return true
}

func isFiniteFloat32(v float32) bool {
	return !((v != v) || v > 3.4028234663852886e+38 || v < -3.4028234663852886e+38)
}
