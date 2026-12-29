package gltf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// NodeSocket describes a named attachment socket resolved from a glTF node's
// naming convention (Socket_<Name> prefix or <Name>-socket suffix) and/or
// extras.socket metadata.
type NodeSocket struct {
	// Name is the normalized socket name (with any Socket_ prefix or -socket
	// suffix removed unless overridden by extras.socket.name).
	Name string
	// NodeIndex is the node's index in Document.Nodes (-1 when parsed from a
	// standalone Node outside a Document).
	NodeIndex int
	// NodeName is the original Node.Name.
	NodeName string
	// ParentNode is the parent node's index in Document.Nodes (-1 if root).
	ParentNode int
	// BoneName is the parent skeleton joint's name (from the node hierarchy or
	// explicit extras.socket.bone), or empty when not bound to a bone.
	BoneName string
	// BoneIndex is the glTF node index of the parent bone/joint (-1 if none).
	BoneIndex int
	// SkinIndex is the index into Document.Skins that owns BoneIndex (-1 if none).
	SkinIndex int
	// Tags holds sorted, deduplicated tags from extras.socket.tags.
	Tags []string
	// LocalMatrix is the socket's local transform matrix relative to its parent
	// node (incorporating any extras.socket offset/rotation/scale).
	LocalMatrix math3d.Mat4
	// WorldMatrix is the socket's bind-pose world transform matrix.
	WorldMatrix math3d.Mat4
	// Offset is the local translation from extras.socket.offset when specified,
	// or the node's Translation otherwise.
	Offset math3d.Vec3
	// Rotation is the local rotation from extras.socket.rotation when specified,
	// or the node's Rotation (identity when unset) otherwise.
	Rotation math3d.Quat
	// Scale is the local scale from extras.socket.scale when specified, or the
	// node's Scale (Vec3One when unset) otherwise.
	Scale math3d.Vec3

	extraLocal    math3d.Mat4
	hasExtraLocal bool
}

// ExtraMatrix returns the optional local offset/rotation/scale matrix declared
// in extras.socket, separate from the glTF node's own transform.
func (s NodeSocket) ExtraMatrix() (math3d.Mat4, bool) {
	if !s.hasExtraLocal {
		return math3d.Mat4Identity(), false
	}
	return s.extraLocal, true
}

const (
	socketPrefix = "socket_"
	socketSuffix = "-socket"
)

// stripBlenderDuplicateSuffix removes Blender's optional trailing ".001"
// duplicate numbering from name (matching collider and LOD naming rules).
func stripBlenderDuplicateSuffix(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot+1 < len(name) {
		allDigits := true
		for i := dot + 1; i < len(name); i++ {
			if name[i] < '0' || name[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return name[:dot]
		}
	}
	return name
}

// matchSocketName checks whether name follows the Socket_<Name> prefix or
// <Name>-socket suffix convention (case-insensitive, tolerating Blender's
// trailing ".001" duplicate numbering).
func matchSocketName(name string) (socketName string, ok bool) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", false
	}
	candidate := stripBlenderDuplicateSuffix(trimmed)
	if len(candidate) > len(socketPrefix) && strings.EqualFold(candidate[:len(socketPrefix)], socketPrefix) {
		rest := strings.TrimSpace(candidate[len(socketPrefix):])
		if rest != "" {
			return rest, true
		}
	}
	if len(candidate) > len(socketSuffix) && strings.EqualFold(candidate[len(candidate)-len(socketSuffix):], socketSuffix) {
		base := strings.TrimSpace(candidate[:len(candidate)-len(socketSuffix)])
		if base != "" {
			return base, true
		}
	}
	return "", false
}

type rawSocketExtras struct {
	Socket json.RawMessage `json:"socket"`
}

type rawSocketSpec struct {
	Name     string          `json:"name"`
	Bone     string          `json:"bone"`
	Tags     json.RawMessage `json:"tags"`
	Offset   []float32       `json:"offset"`
	Rotation []float32       `json:"rotation"`
	Scale    []float32       `json:"scale"`
}

func isFiniteVec3(v math3d.Vec3) bool {
	return finite32(v.X) && finite32(v.Y) && finite32(v.Z)
}

func isFiniteQuat(q math3d.Quat) bool {
	return finite32(q.X) && finite32(q.Y) && finite32(q.Z) && finite32(q.W)
}

func isFiniteMat4(m math3d.Mat4) bool {
	for i := range m {
		if !finite32(m[i]) {
			return false
		}
	}
	return true
}

func parseSocketVec3(vals []float32, field string) (math3d.Vec3, error) {
	if len(vals) != 3 {
		return math3d.Vec3{}, fmt.Errorf("gltf: extras.socket.%s must have 3 elements, got %d", field, len(vals))
	}
	v := math3d.Vec3{X: vals[0], Y: vals[1], Z: vals[2]}
	if !isFiniteVec3(v) {
		return math3d.Vec3{}, fmt.Errorf("gltf: extras.socket.%s must contain finite numbers", field)
	}
	return v, nil
}

func parseSocketQuat(vals []float32) (math3d.Quat, error) {
	if len(vals) != 4 {
		return math3d.Quat{}, fmt.Errorf("gltf: extras.socket.rotation must have 4 elements, got %d", len(vals))
	}
	q := math3d.Quat{X: vals[0], Y: vals[1], Z: vals[2], W: vals[3]}
	if !isFiniteQuat(q) {
		return math3d.Quat{}, fmt.Errorf("gltf: extras.socket.rotation must contain finite numbers")
	}
	lenSq := float64(q.X)*float64(q.X) + float64(q.Y)*float64(q.Y) + float64(q.Z)*float64(q.Z) + float64(q.W)*float64(q.W)
	if lenSq <= 1e-12 || math.IsNaN(lenSq) || math.IsInf(lenSq, 0) {
		return math3d.Quat{}, fmt.Errorf("gltf: extras.socket.rotation must be non-zero")
	}
	return q.Norm(), nil
}

func normalizeSocketTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		trimmed := strings.TrimSpace(t)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func parseSocketTags(raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	switch trimmed[0] {
	case '[':
		var list []string
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("gltf: extras.socket.tags must be an array of strings or comma-separated string: %w", err)
		}
		return normalizeSocketTags(list), nil
	case '"':
		var csv string
		if err := json.Unmarshal(trimmed, &csv); err != nil {
			return nil, fmt.Errorf("gltf: extras.socket.tags must be an array of strings or comma-separated string: %w", err)
		}
		return normalizeSocketTags(strings.Split(csv, ",")), nil
	default:
		return nil, fmt.Errorf("gltf: extras.socket.tags must be an array of strings or comma-separated string")
	}
}

func nodeEffectiveLocalMatrix(n Node) math3d.Mat4 {
	if !isZeroMat4(n.LocalMatrix) {
		return n.LocalMatrix
	}
	if n.Translation != (math3d.Vec3{}) || n.Rotation != (math3d.Quat{}) || n.Scale != (math3d.Vec3{}) {
		scale := n.Scale
		if scale == (math3d.Vec3{}) {
			scale = math3d.Vec3One()
		}
		rot := n.Rotation
		if rot == (math3d.Quat{}) {
			rot = math3d.QuatIdentity()
		} else if rot.LenSq() > 1e-12 {
			rot = rot.Norm()
		} else {
			rot = math3d.QuatIdentity()
		}
		return math3d.TRS(n.Translation, rot, scale)
	}
	return math3d.Mat4Identity()
}

func validateNodeTransforms(n Node) error {
	if !isFiniteVec3(n.Translation) || !isFiniteQuat(n.Rotation) || !isFiniteVec3(n.Scale) {
		return fmt.Errorf("gltf: node %q has non-finite TRS transform", n.Name)
	}
	if !isZeroMat4(n.LocalMatrix) && !isFiniteMat4(n.LocalMatrix) {
		return fmt.Errorf("gltf: node %q has non-finite LocalMatrix", n.Name)
	}
	if !isZeroMat4(n.WorldMatrix) && !isFiniteMat4(n.WorldMatrix) {
		return fmt.Errorf("gltf: node %q has non-finite WorldMatrix", n.Name)
	}
	return nil
}

func parseNodeSocketWithExtra(node Node) (info NodeSocket, extraMat math3d.Mat4, hasExtraMat bool, ok bool, err error) {
	convName, hasConv := matchSocketName(node.Name)
	hasSocket := hasConv

	info = NodeSocket{
		Name:       convName,
		NodeIndex:  -1,
		NodeName:   node.Name,
		ParentNode: node.Parent,
		BoneIndex:  -1,
		SkinIndex:  -1,
	}

	extraOffset := math3d.Vec3{}
	extraRot := math3d.QuatIdentity()
	extraScale := math3d.Vec3One()
	hasExtraOffset := false
	hasExtraRot := false
	hasExtraScale := false

	trimmedExtras := bytes.TrimSpace(node.Extras)
	if len(trimmedExtras) > 0 && trimmedExtras[0] == '{' {
		var top rawSocketExtras
		if err := json.Unmarshal(trimmedExtras, &top); err != nil {
			return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: parse node %q extras: %w", node.Name, err)
		}
		rawSock := bytes.TrimSpace(top.Socket)
		if len(rawSock) > 0 && !bytes.Equal(rawSock, []byte("null")) {
			switch rawSock[0] {
			case 't', 'f':
				var enabled bool
				if err := json.Unmarshal(rawSock, &enabled); err != nil {
					return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q extras.socket: %w", node.Name, err)
				}
				if !enabled {
					return NodeSocket{}, math3d.Mat4{}, false, false, nil
				}
				hasSocket = true
			case '"':
				var nameStr string
				if err := json.Unmarshal(rawSock, &nameStr); err != nil {
					return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q extras.socket: %w", node.Name, err)
				}
				trimmedName := strings.TrimSpace(nameStr)
				if trimmedName == "" {
					return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q extras.socket string must not be empty", node.Name)
				}
				info.Name = trimmedName
				hasSocket = true
			case '{':
				var spec rawSocketSpec
				if err := json.Unmarshal(rawSock, &spec); err != nil {
					return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q extras.socket: %w", node.Name, err)
				}
				hasSocket = true
				if trimmedName := strings.TrimSpace(spec.Name); trimmedName != "" {
					info.Name = trimmedName
				}
				if trimmedBone := strings.TrimSpace(spec.Bone); trimmedBone != "" {
					info.BoneName = trimmedBone
				}
				tags, err := parseSocketTags(spec.Tags)
				if err != nil {
					return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q: %w", node.Name, err)
				}
				info.Tags = tags
				if spec.Offset != nil {
					v, err := parseSocketVec3(spec.Offset, "offset")
					if err != nil {
						return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q: %w", node.Name, err)
					}
					extraOffset = v
					hasExtraOffset = true
					hasExtraMat = true
				}
				if spec.Rotation != nil {
					q, err := parseSocketQuat(spec.Rotation)
					if err != nil {
						return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q: %w", node.Name, err)
					}
					extraRot = q
					hasExtraRot = true
					hasExtraMat = true
				}
				if spec.Scale != nil {
					s, err := parseSocketVec3(spec.Scale, "scale")
					if err != nil {
						return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q: %w", node.Name, err)
					}
					extraScale = s
					hasExtraScale = true
					hasExtraMat = true
				}
			default:
				return NodeSocket{}, math3d.Mat4{}, false, false, fmt.Errorf("gltf: node %q extras.socket must be a string, boolean, or object", node.Name)
			}
		}
	}

	if !hasSocket {
		return NodeSocket{}, math3d.Mat4{}, false, false, nil
	}
	if err := validateNodeTransforms(node); err != nil {
		return NodeSocket{}, math3d.Mat4{}, false, false, err
	}

	if info.Name == "" {
		info.Name = strings.TrimSpace(stripBlenderDuplicateSuffix(strings.TrimSpace(node.Name)))
	}

	nodeRot := math3d.QuatIdentity()
	if node.Rotation != (math3d.Quat{}) && node.Rotation.LenSq() > 1e-12 {
		nodeRot = node.Rotation.Norm()
	}
	nodeScale := math3d.Vec3One()
	if node.Scale != (math3d.Vec3{}) {
		nodeScale = node.Scale
	}

	localMat := nodeEffectiveLocalMatrix(node)
	worldMat := nodeEffectiveWorldMatrix(node)
	if hasExtraMat {
		extraMat = math3d.TRS(extraOffset, extraRot, extraScale)
		info.LocalMatrix = localMat.Mul(extraMat)
		info.WorldMatrix = worldMat.Mul(extraMat)
		info.extraLocal = extraMat
		info.hasExtraLocal = true
	} else {
		info.LocalMatrix = localMat
		info.WorldMatrix = worldMat
	}

	if hasExtraOffset {
		info.Offset = extraOffset
	} else {
		info.Offset = node.Translation
	}
	if hasExtraRot {
		info.Rotation = extraRot
	} else {
		info.Rotation = nodeRot
	}
	if hasExtraScale {
		info.Scale = extraScale
	} else {
		info.Scale = nodeScale
	}
	return info, extraMat, hasExtraMat, true, nil
}

// ParseNodeSocket inspects a glTF node's name (Socket_<Name> prefix or
// <Name>-socket suffix) and extras.socket metadata to determine whether it
// defines an attachment socket.
//
// Recognized node extras metadata:
//   - {"socket": true|false}
//   - {"socket": "HandR"}
//   - {"socket": {"name": "HandR", "bone": "Hand.R", "tags": ["weapon"],
//     "offset": [x,y,z], "rotation": [x,y,z,w], "scale": [x,y,z]}}
//
// It returns (info, true, nil) when the node defines a socket, (zero, false, nil)
// when it does not, or an error when extras.socket or the node's TRS transform
// is malformed.
func ParseNodeSocket(node Node) (NodeSocket, bool, error) {
	info, _, _, ok, err := parseNodeSocketWithExtra(node)
	return info, ok, err
}

// IsSocket reports whether n is a valid attachment socket node declared by a
// Socket_* / *-socket name or extras.socket metadata.
func (n Node) IsSocket() bool {
	_, _, _, ok, err := parseNodeSocketWithExtra(n)
	return err == nil && ok
}

// IsSocketNode reports whether d.Nodes[nodeIndex] is a recognized socket node.
func (d *Document) IsSocketNode(nodeIndex int) bool {
	if d == nil || nodeIndex < 0 || nodeIndex >= len(d.Nodes) {
		return false
	}
	return d.Nodes[nodeIndex].IsSocket()
}

// SocketNodes returns all valid socket nodes in d, deterministically ordered
// by node index, with parent node, bone/joint, skin, and bind-pose world
// transforms resolved safely (including cycle-guarded parent traversal).
func (d *Document) SocketNodes() []NodeSocket {
	if d == nil || len(d.Nodes) == 0 {
		return nil
	}

	type jointRef struct {
		nodeIndex int
		skinIndex int
	}

	n := len(d.Nodes)
	var (
		initialized bool
		parents     []int
		jointSkin   map[int]int
		jointByName map[string]jointRef
		nodeByName  map[string]int
	)
	ensureLookupTables := func() {
		if initialized {
			return
		}
		initialized = true
		parents = make([]int, n)
		for i := range parents {
			if d.Nodes[i].Parent >= 0 && d.Nodes[i].Parent < n {
				parents[i] = d.Nodes[i].Parent
			} else {
				parents[i] = -1
			}
		}
		// Fill in parent indices from Children when ComputeWorldMatrices has not been run.
		for p := range d.Nodes {
			for _, c := range d.Nodes[p].Children {
				if c >= 0 && c < n && c != p && parents[c] == -1 {
					parents[c] = p
				}
			}
		}
		jointSkin = make(map[int]int)
		jointByName = make(map[string]jointRef)
		for si, skin := range d.Skins {
			for _, jn := range skin.Joints {
				if jn < 0 || jn >= n {
					continue
				}
				if _, exists := jointSkin[jn]; !exists {
					jointSkin[jn] = si
				}
				if name := strings.TrimSpace(d.Nodes[jn].Name); name != "" {
					if _, exists := jointByName[name]; !exists {
						jointByName[name] = jointRef{nodeIndex: jn, skinIndex: si}
					}
				}
			}
		}
		nodeByName = make(map[string]int, n)
		for i := range d.Nodes {
			if name := strings.TrimSpace(d.Nodes[i].Name); name != "" {
				if _, exists := nodeByName[name]; !exists {
					nodeByName[name] = i
				}
			}
		}
	}

	// safeWorldMatrix returns d.Nodes[idx]'s world matrix, computing it by
	// walking ancestors with cycle detection when WorldMatrix is zero.
	safeWorldMatrix := func(idx int) (math3d.Mat4, bool) {
		node := d.Nodes[idx]
		if !isZeroMat4(node.WorldMatrix) {
			if !isFiniteMat4(node.WorldMatrix) {
				return math3d.Mat4{}, false
			}
			return node.WorldMatrix, true
		}
		visited := make([]bool, n)
		chain := make([]int, 0, 8)
		cur := idx
		for cur >= 0 && cur < n && !visited[cur] {
			visited[cur] = true
			if err := validateNodeTransforms(d.Nodes[cur]); err != nil {
				return math3d.Mat4{}, false
			}
			chain = append(chain, cur)
			cur = parents[cur]
		}
		world := math3d.Mat4Identity()
		for i := len(chain) - 1; i >= 0; i-- {
			world = world.Mul(nodeEffectiveLocalMatrix(d.Nodes[chain[i]]))
		}
		return world, true
	}

	var out []NodeSocket
	for ni := range d.Nodes {
		info, extraMat, hasExtraMat, ok, err := parseNodeSocketWithExtra(d.Nodes[ni])
		if err != nil || !ok {
			continue
		}
		ensureLookupTables()
		info.NodeIndex = ni
		info.ParentNode = parents[ni]
		info.BoneIndex = -1
		info.SkinIndex = -1

		if info.Name == "" {
			info.Name = fmt.Sprintf("socket_%d", ni)
		}

		worldMat, okWorld := safeWorldMatrix(ni)
		if !okWorld {
			continue
		}
		if hasExtraMat {
			info.WorldMatrix = worldMat.Mul(extraMat)
		} else {
			info.WorldMatrix = worldMat
		}

		explicitBone := info.BoneName != ""
		if explicitBone {
			if jr, found := jointByName[info.BoneName]; found {
				info.BoneIndex = jr.nodeIndex
				info.SkinIndex = jr.skinIndex
			} else if bn, found := nodeByName[info.BoneName]; found {
				info.BoneIndex = bn
			}
		} else if si, isJoint := jointSkin[ni]; isJoint {
			// A joint node carrying extras.socket binds directly to itself.
			info.BoneIndex = ni
			info.SkinIndex = si
			info.BoneName = d.Nodes[ni].Name
		} else {
			// Walk ancestors with cycle protection to find the nearest skin joint.
			visited := make([]bool, n)
			visited[ni] = true
			for anc := parents[ni]; anc >= 0 && anc < n && !visited[anc]; anc = parents[anc] {
				visited[anc] = true
				if si, isJoint := jointSkin[anc]; isJoint {
					info.BoneIndex = anc
					info.SkinIndex = si
					info.BoneName = d.Nodes[anc].Name
					break
				}
			}
		}

		// Align bind-pose WorldMatrix for unparented extras.socket.bone sockets with
		// scenemodel's boneWorld * socketLocal semantics.
		if explicitBone && info.BoneIndex >= 0 && info.BoneIndex != ni {
			isAncestor := false
			visited := make([]bool, n)
			visited[ni] = true
			for anc := parents[ni]; anc >= 0 && anc < n && !visited[anc]; anc = parents[anc] {
				if anc == info.BoneIndex {
					isAncestor = true
					break
				}
				visited[anc] = true
			}
			if !isAncestor {
				if boneWorld, okBone := safeWorldMatrix(info.BoneIndex); okBone {
					info.WorldMatrix = boneWorld.Mul(info.LocalMatrix)
				}
			}
		}

		out = append(out, info)
	}
	return out
}
