package gltf

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// ExtMSFTLOD is the Microsoft MSFT_lod glTF 2.0 extension name for node-level LOD chains.
const ExtMSFTLOD = "MSFT_lod"

// loadLODs parses MSFT_lod node extensions and optional extras.MSFT_screencoverage
// thresholds onto each referencing node.
func (d *Document) loadLODs() error {
	for i := range d.Nodes {
		raw, ok := d.Nodes[i].Extensions[ExtMSFTLOD]
		if !ok {
			continue
		}
		extPath := loaderr.Path("nodes", i, "extensions", ExtMSFTLOD)
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return loaderr.Errorf(extPath, fixGLTF, "gltf: %s must be a JSON object", ExtMSFTLOD)
		}
		var ext struct {
			IDs []*int `json:"ids"`
		}
		idsPath := loaderr.Path("nodes", i, "extensions", ExtMSFTLOD, "ids")
		if err := json.Unmarshal(trimmed, &ext); err != nil || len(ext.IDs) == 0 {
			return loaderr.Errorf(idsPath, fixGLTF, "gltf: %s node extension must contain a non-empty ids array", ExtMSFTLOD)
		}
		ids := make([]int, 0, len(ext.IDs))
		seen := make(map[int]bool, len(ext.IDs))
		for j, idPtr := range ext.IDs {
			p := loaderr.Path("nodes", i, "extensions", ExtMSFTLOD, "ids", j)
			if idPtr == nil {
				return loaderr.Errorf(p, fixGLTF, "gltf: %s ids[%d] is null", ExtMSFTLOD, j)
			}
			id := *idPtr
			if id < 0 || id >= len(d.Nodes) {
				return loaderr.Errorf(p, fixGLTF, "gltf: %s node index %d out of range [0, %d)", ExtMSFTLOD, id, len(d.Nodes))
			}
			if id == i {
				return loaderr.Errorf(p, fixGLTF, "gltf: %s node %d cannot reference itself", ExtMSFTLOD, i)
			}
			if seen[id] {
				return loaderr.Errorf(p, fixGLTF, "gltf: %s duplicate node index %d", ExtMSFTLOD, id)
			}
			seen[id] = true
			ids = append(ids, id)
		}
		d.Nodes[i].LODs = ids

		if cov, err := parseMSFTScreenCoverage(d.Nodes[i].Extras, i); err != nil {
			return err
		} else if len(cov) > 0 {
			d.Nodes[i].LODScreenCoverage = cov
		}
	}
	return nil
}

func parseMSFTScreenCoverage(rawExtras json.RawMessage, nodeIdx int) ([]float32, error) {
	trimmed := bytes.TrimSpace(rawExtras)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil
	}
	var extras map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &extras); err != nil {
		return nil, nil
	}
	rawCov, ok := extras["MSFT_screencoverage"]
	if !ok {
		return nil, nil
	}
	trimmedCov := bytes.TrimSpace(rawCov)
	if bytes.Equal(trimmedCov, []byte("null")) {
		return nil, nil
	}
	covPath := loaderr.Path("nodes", nodeIdx, "extras", "MSFT_screencoverage")
	var vals []*float64
	if err := json.Unmarshal(trimmedCov, &vals); err != nil {
		return nil, loaderr.Errorf(covPath, fixGLTF, "gltf: MSFT_screencoverage must be an array of numbers: %w", err)
	}
	if len(vals) == 0 {
		return nil, nil
	}
	cov := make([]float32, len(vals))
	for j, vp := range vals {
		p := loaderr.Path("nodes", nodeIdx, "extras", "MSFT_screencoverage", j)
		if vp == nil {
			return nil, loaderr.Errorf(p, fixGLTF, "gltf: MSFT_screencoverage[%d] is null", j)
		}
		v := float32(*vp)
		if !finite32(v) || *vp < 0 || *vp > 1 {
			return nil, loaderr.Errorf(p, fixGLTF, "gltf: MSFT_screencoverage[%d] (%v) must be finite and in [0, 1]", j, *vp)
		}
		cov[j] = v
	}
	return cov, nil
}

// ParseLODNodeName inspects a glTF node or mesh name for the case-insensitive
// _LOD<N> suffix convention (such as "Tree_LOD0", "Tree_LOD1", "Tree_lod2"),
// tolerating Blender's optional trailing ".001" duplicate numbering.
//
// When name carries a recognized suffix with a non-empty base name and a
// non-negative integer level, ParseLODNodeName returns (baseName, level, true).
// Otherwise it returns ("", 0, false).
func ParseLODNodeName(name string) (baseName string, level int, ok bool) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", 0, false
	}

	// Strip optional Blender duplicate numbering (".001", ".002", ...).
	candidate := trimmed
	if dot := strings.LastIndexByte(trimmed, '.'); dot > 0 && dot+1 < len(trimmed) {
		allDigits := true
		for i := dot + 1; i < len(trimmed); i++ {
			if trimmed[i] < '0' || trimmed[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			candidate = trimmed[:dot]
		}
	}

	// Find the last "_lod" (case-insensitive) followed exclusively by ASCII digits.
	end := len(candidate)
	digitStart := end
	for digitStart > 0 && candidate[digitStart-1] >= '0' && candidate[digitStart-1] <= '9' {
		digitStart--
	}
	if digitStart == end || digitStart <= 4 {
		return "", 0, false
	}
	idx := digitStart - 4
	if candidate[idx] != '_' ||
		(candidate[idx+1]|0x20) != 'l' ||
		(candidate[idx+2]|0x20) != 'o' ||
		(candidate[idx+3]|0x20) != 'd' {
		return "", 0, false
	}
	digits := candidate[digitStart:]
	lv, err := strconv.Atoi(digits)
	if err != nil || lv < 0 {
		return "", 0, false
	}
	return candidate[:idx], lv, true
}
