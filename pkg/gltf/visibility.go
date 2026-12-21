package gltf

import (
	"bytes"
	"encoding/json"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// ExtNodeVisibility is the Khronos KHR_node_visibility glTF 2.0 extension name, whose node object's boolean "visible" (true when omitted) shows or hides the node and all its descendants.
const ExtNodeVisibility = "KHR_node_visibility"

// loadNodeVisibility parses each node's KHR_node_visibility extension into Node.Hidden.
func (d *Document) loadNodeVisibility() error {
	for i := range d.Nodes {
		raw, ok := d.Nodes[i].Extensions[ExtNodeVisibility]
		if !ok {
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return loaderr.Errorf(loaderr.Path("nodes", i, "extensions", ExtNodeVisibility), fixGLTF, "gltf: %s must be a JSON object", ExtNodeVisibility)
		}
		var ext struct {
			Visible json.RawMessage `json:"visible"`
		}
		if err := json.Unmarshal(trimmed, &ext); err != nil {
			return loaderr.Errorf(loaderr.Path("nodes", i, "extensions", ExtNodeVisibility), fixGLTF, "gltf: parse %s: %w", ExtNodeVisibility, err)
		}
		switch string(bytes.TrimSpace(ext.Visible)) {
		case "", "true":
		case "false":
			d.Nodes[i].Hidden = true
		default:
			return loaderr.Errorf(loaderr.Path("nodes", i, "extensions", ExtNodeVisibility, "visible"), fixGLTF, "gltf: %s visible must be a boolean", ExtNodeVisibility)
		}
	}
	return nil
}
