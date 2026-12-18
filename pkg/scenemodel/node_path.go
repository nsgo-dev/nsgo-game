package scenemodel

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ParseModelNodeIndex parses a glTF node-index selector written as "#<n>" where n is a canonical non-negative decimal integer ("#0", "#3", ...). It returns (-1, false) for any other form (such as "#", "#-1", "#01", or a plain node name).
func ParseModelNodeIndex(ref string) (int, bool) {
	if len(ref) < 2 || ref[0] != '#' {
		return -1, false
	}
	digits := ref[1:]
	idx, err := strconv.Atoi(digits)
	if err != nil || idx < 0 || strconv.Itoa(idx) != digits {
		return -1, false
	}
	return idx, true
}

// Node resolves a node selector within m: either "#<nodeIndex>" for the built node at that glTF node index, or "<nodeName>" for the unique built node with that trimmed glTF name. It returns (nil, false) when m is nil, ref is empty, the index is out of range or unbuilt, or the name matches zero or multiple built nodes.
func (m *Model) Node(ref string) (*scene3d.Node, bool) {
	ni, ok := m.NodeIndex(ref)
	if !ok {
		return nil, false
	}
	return m.Nodes[ni], true
}

// NodeIndex resolves ref within m and returns its glTF node index and true, or (-1, false) when ref does not uniquely name a built node of m.
func (m *Model) NodeIndex(ref string) (int, bool) {
	if m == nil || m.Doc == nil || ref == "" {
		return -1, false
	}
	if idx, isIdx := ParseModelNodeIndex(ref); isIdx {
		if idx < len(m.Nodes) && m.Nodes[idx] != nil {
			return idx, true
		}
		return -1, false
	}
	matched := -1
	limit := min(len(m.Nodes), len(m.Doc.Nodes))
	for ni := range limit {
		if m.Nodes[ni] == nil {
			continue
		}
		name := strings.TrimSpace(m.Doc.Nodes[ni].Name)
		if name != "" && name == ref {
			if matched >= 0 {
				return -1, false
			}
			matched = ni
		}
	}
	if matched < 0 {
		return -1, false
	}
	return matched, true
}

// NodeID returns the canonical node-path ID of built glTF node ni under objectID: "<objectID>/<name>" when ni's trimmed name reads back as ni, and "<objectID>/#<ni>" otherwise. A name reads back when it is not empty, does not start with '#' (which [Model.NodeIndex] reads as an index selector), contains no '/' (which separates an object ID from its node in [Built.Node]), and is unique among m's built nodes, so m.NodeIndex of the part after "<objectID>/" is always ni. It returns "" when m is nil, objectID is empty, or ni is not a built node of m.
func (m *Model) NodeID(objectID string, ni int) string {
	if m == nil || m.Doc == nil || objectID == "" || ni < 0 || ni >= len(m.Nodes) || ni >= len(m.Doc.Nodes) || m.Nodes[ni] == nil {
		return ""
	}
	name := strings.TrimSpace(m.Doc.Nodes[ni].Name)
	if name != "" && name[0] != '#' && !strings.Contains(name, "/") {
		if got, ok := m.NodeIndex(name); ok && got == ni {
			return objectID + "/" + name
		}
	}
	return fmt.Sprintf("%s/#%d", objectID, ni)
}

// Node resolves id to a *scene3d.Node in b: first as a direct scene object ID in b.Objects, then as a glTF model node path "<objectID>/<nodeName>" or "<objectID>/#<nodeIndex>" in b.Models (matching the longest object ID first so instanced scene IDs such as "enemy_1/hero/Thigh" and node names containing '/' both work).
func (b *Built) Node(id string) *scene3d.Node {
	if b == nil || id == "" {
		return nil
	}
	if n := b.Objects[id]; n != nil {
		return n
	}
	if len(b.Models) == 0 {
		return nil
	}
	for i := len(id) - 1; i > 0; i-- {
		if id[i] != '/' {
			continue
		}
		objID, nodeRef := id[:i], id[i+1:]
		if nodeRef == "" {
			continue
		}
		if m := b.Models[objID]; m != nil {
			if n, ok := m.Node(nodeRef); ok {
				return n
			}
		}
	}
	return nil
}

// NodePath returns the canonical scene object ID or model node-path ID of n in b, or "" when n is not a scene object or built model node of b.
func (b *Built) NodePath(n *scene3d.Node) string {
	if b == nil || n == nil {
		return ""
	}
	if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil && b.Objects[o.ID] == n {
		return o.ID
	}
	for _, id := range slices.Sorted(maps.Keys(b.Objects)) {
		if b.Objects[id] == n {
			return id
		}
	}
	for _, objID := range slices.Sorted(maps.Keys(b.Models)) {
		m := b.Models[objID]
		if m == nil {
			continue
		}
		for ni, mn := range m.Nodes {
			if mn == n {
				return m.NodeID(objID, ni)
			}
		}
	}
	return ""
}
