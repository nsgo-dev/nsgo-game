package scenemodel

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func isFiniteMat4(m math3d.Mat4) bool {
	for i := range m {
		if math.IsNaN(float64(m[i])) || math.IsInf(float64(m[i]), 0) {
			return false
		}
	}
	return true
}

// Socket is a named attachment mount point built from a glTF socket node
// (Socket_*, *-socket, or extras.socket). Its transform tracks live skeletal
// and node animations applied to the model's scene3d nodes (for example via
// Skin.ApplyPose, anim3d.Player.ApplyToNodes, or direct node.SetLocal updates).
type Socket struct {
	// Name is the normalized socket name (with Socket_ / -socket stripped unless
	// overridden by extras.socket.name).
	Name string
	// Object is the ID of the scene object whose model owns this socket.
	Object string
	// NodeName is the original glTF node name.
	NodeName string
	// NodeIndex is the socket's node index in the model's glTF document.
	NodeIndex int
	// ParentNode is the glTF parent node index (-1 if root).
	ParentNode int
	// BoneName is the bound skeleton joint's name (from hierarchy or
	// extras.socket.bone), or empty when not bound to a bone.
	BoneName string
	// BoneIndex is the glTF node index of the bound joint (-1 if none).
	BoneIndex int
	// SkinIndex is the glTF skin index that owns BoneIndex (-1 if none).
	SkinIndex int
	// Tags holds sorted, deduplicated tags from extras.socket.tags.
	Tags []string
	// Node is the live scene3d.Node built for this socket.
	Node *scene3d.Node
	// BoneNode is the live scene3d.Node of the bound skeleton joint, or nil.
	BoneNode *scene3d.Node
	// ModelNode is the owning scene object's root *scene3d.Node.
	ModelNode *scene3d.Node
	// LocalMatrix is the socket's local transform matrix relative to its parent
	// node or bone (including any extras.socket offset/rotation/scale).
	LocalMatrix math3d.Mat4
	// BindWorldMatrix is the bind-pose world matrix recorded from the glTF document.
	BindWorldMatrix math3d.Mat4

	extraLocal              math3d.Mat4
	hasExtraLocal           bool
	attachedToBoneViaExtras bool
}

// isSocketDescendant reports whether child sits strictly beneath ancestor before
// reaching stop.
func isSocketDescendant(child, ancestor, stop *scene3d.Node) bool {
	if child == nil || ancestor == nil {
		return false
	}
	seen := make(map[*scene3d.Node]bool, 8)
	for cur := child.Parent(); cur != nil && !seen[cur]; cur = cur.Parent() {
		if cur == ancestor {
			return true
		}
		if cur == stop {
			return false
		}
		seen[cur] = true
	}
	return false
}

// relativeNodeMatrix computes the composed live local transform matrix from
// stop (exclusive) down to node (inclusive).
func relativeNodeMatrix(node, stop *scene3d.Node) math3d.Mat4 {
	if node == nil || node == stop {
		return math3d.Mat4Identity()
	}
	chain := make([]*scene3d.Node, 0, 8)
	seen := make(map[*scene3d.Node]bool, 8)
	for cur := node; cur != nil && cur != stop && !seen[cur]; cur = cur.Parent() {
		seen[cur] = true
		chain = append(chain, cur)
	}
	m := math3d.Mat4Identity()
	for i := len(chain) - 1; i >= 0; i-- {
		m = m.Mul(chain[i].Local.ToMat4())
	}
	return m
}

// ModelTransform returns the socket's live animated transform in model space
// (relative to s.ModelNode).
func (s *Socket) ModelTransform() math3d.Mat4 {
	if s == nil {
		return math3d.Mat4Identity()
	}
	if s.attachedToBoneViaExtras && s.BoneNode != nil {
		boneInModel := relativeNodeMatrix(s.BoneNode, s.ModelNode)
		return boneInModel.Mul(s.LocalMatrix)
	}
	if s.Node != nil {
		m := relativeNodeMatrix(s.Node, s.ModelNode)
		if s.hasExtraLocal {
			m = m.Mul(s.extraLocal)
		}
		return m
	}
	if s.BindWorldMatrix != (math3d.Mat4{}) {
		return s.BindWorldMatrix
	}
	return math3d.Mat4Identity()
}

// WorldTransform returns the socket's live animated world transform composed
// with modelWorld: modelWorld * animatedParentWorld * socketLocal.
// When modelWorld is the zero Mat4, it defaults to s.ModelNode.WorldMatrix()
// (or identity if ModelNode is nil). Non-finite modelWorld falls back to identity.
func (s *Socket) WorldTransform(modelWorld math3d.Mat4) math3d.Mat4 {
	if s == nil {
		return math3d.Mat4Identity()
	}
	if !isFiniteMat4(modelWorld) {
		return math3d.Mat4Identity()
	}
	if modelWorld == (math3d.Mat4{}) {
		if s.ModelNode != nil {
			modelWorld = s.ModelNode.WorldMatrix()
		} else {
			modelWorld = math3d.Mat4Identity()
		}
	}
	return modelWorld.Mul(s.ModelTransform())
}

// HasTag reports whether s carries tag.
func (s *Socket) HasTag(tag string) bool {
	if s == nil || tag == "" {
		return false
	}
	return slices.Contains(s.Tags, tag)
}

func (g *gltfObject) recordSockets(objNode *scene3d.Node) {
	if g == nil || g.doc == nil || len(g.nodes) == 0 {
		return
	}
	for _, ns := range g.doc.SocketNodes() {
		if ns.NodeIndex < 0 || ns.NodeIndex >= len(g.nodes) {
			continue
		}
		sockNode := g.nodes[ns.NodeIndex]
		if sockNode == nil {
			continue
		}
		var boneNode *scene3d.Node
		if ns.BoneIndex >= 0 && ns.BoneIndex < len(g.nodes) {
			boneNode = g.nodes[ns.BoneIndex]
		}
		extraMat, hasExtra := ns.ExtraMatrix()
		attachedViaExtras := boneNode != nil && boneNode != sockNode && !isSocketDescendant(sockNode, boneNode, objNode)
		g.built.Sockets = append(g.built.Sockets, Socket{
			Name:                    ns.Name,
			Object:                  g.object,
			NodeName:                ns.NodeName,
			NodeIndex:               ns.NodeIndex,
			ParentNode:              ns.ParentNode,
			BoneName:                ns.BoneName,
			BoneIndex:               ns.BoneIndex,
			SkinIndex:               ns.SkinIndex,
			Tags:                    slices.Clone(ns.Tags),
			Node:                    sockNode,
			BoneNode:                boneNode,
			ModelNode:               objNode,
			LocalMatrix:             ns.LocalMatrix,
			BindWorldMatrix:         ns.WorldMatrix,
			extraLocal:              extraMat,
			hasExtraLocal:           hasExtra,
			attachedToBoneViaExtras: attachedViaExtras,
		})
	}
}

// Socket looks up the first built socket matching name (either the normalized
// socket name such as "HandR" or a qualified "<objectID>/<socketName>" path).
func (b *Built) Socket(name string) (*Socket, bool) {
	if b == nil || name == "" {
		return nil, false
	}
	for i := range b.Sockets {
		if b.Sockets[i].Name == name {
			return &b.Sockets[i], true
		}
	}
	for i := range b.Sockets {
		if b.Sockets[i].Object != "" && b.Sockets[i].Object+"/"+b.Sockets[i].Name == name {
			return &b.Sockets[i], true
		}
	}
	return nil, false
}

// SocketsByTag returns all built sockets carrying tag, in deterministic order,
// with defensive copies of each socket's Tags slice.
func (b *Built) SocketsByTag(tag string) []Socket {
	if b == nil || tag == "" {
		return nil
	}
	var out []Socket
	for i := range b.Sockets {
		if b.Sockets[i].HasTag(tag) {
			cp := b.Sockets[i]
			cp.Tags = slices.Clone(cp.Tags)
			out = append(out, cp)
		}
	}
	return out
}

// SocketWorldTransform resolves socket name and returns its live animated world
// transform matrix (modelWorld * animatedParentWorld * socketLocal).
// Returns (zero, false) if name is not found or modelWorld contains non-finite values.
func (b *Built) SocketWorldTransform(name string, modelWorld math3d.Mat4) (math3d.Mat4, bool) {
	if !isFiniteMat4(modelWorld) {
		return math3d.Mat4{}, false
	}
	s, ok := b.Socket(name)
	if !ok {
		return math3d.Mat4{}, false
	}
	return s.WorldTransform(modelWorld), true
}
