package scenemodel

import (
	"cmp"
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// exportGLTFNodeLOD is the MSFT_lod object of a node: its coarser alternates, finest first.
type exportGLTFNodeLOD struct {
	IDs []int `json:"ids"`
}

// writeMSFTLOD lists alternates, the nodes of n's coarser LOD levels, on node finest as its MSFT_lod extension, and every level's screen ratio in its extras. The levels are those of n's drawable d, or of n's group when n draws nothing itself.
func (e *glbExporter) writeMSFTLOD(finest int, n *scene3d.Node, d *Drawable, alternates []int) error {
	object := n.Name
	if d != nil {
		object = cmp.Or(d.Object, object)
	}
	coverage := make([]float32, 1+len(alternates))
	for k := range coverage {
		ratio, dist := e.lodThresholds(n, d, k)
		if !isFinite(ratio) || ratio < 0 || ratio > 1 {
			return fmt.Errorf("scenemodel: object %q LOD %d: MinScreenRatio %v must be in [0, 1]", object, k, ratio)
		}
		if dist > 0 {
			e.addSkip("lod", object, fmt.Sprintf("LOD %d: MaxDistance %v omitted, since MSFT_lod has screen ratios only", k, dist))
		}
		coverage[k] = cleanFloat32(ratio)
	}
	gn := &e.nodes[finest]
	user := gn.Extras
	if len(user) == 0 {
		user = json.RawMessage("{}")
	}
	extras, err := exportExtras(fmt.Sprintf("node %q", gn.Name), user, map[string]any{"MSFT_screencoverage": coverage})
	if err != nil {
		return err
	}
	gn.Extras = extras
	gn.Extensions = withExtension(gn.Extensions, gltf.ExtMSFTLOD, exportGLTFNodeLOD{IDs: alternates})
	e.extUsed[gltf.ExtMSFTLOD] = true
	return nil
}

// lodThresholds returns the PartLOD.MinScreenRatio and MaxDistance of level k of d, which every part that has the level shares, or without d those of n's group.
func (e *glbExporter) lodThresholds(n *scene3d.Node, d *Drawable, k int) (ratio, dist float32) {
	if d == nil {
		group := e.lodGroups[n]
		return group.ratios[k], group.dists[k]
	}
	for i := range d.Parts {
		if lods := d.Parts[i].LODs; k < len(lods) {
			return lods[k].MinScreenRatio, lods[k].MaxDistance
		}
	}
	return 0, 0
}

// lodNodesInScene returns those of lods, the nodes exportLODNodes wrote for one drawable, that belong in the scene beside the node carrying level 0: all of them as siblings, and none as MSFT_lod alternates.
func (e *glbExporter) lodNodesInScene(lods []int) []int {
	if e.opts.LODFormat == LODFormatMSFT {
		return nil
	}
	return lods
}

// registerLODGroups finds, with LODFormatMSFT, the drawables under roots that are drawn at a coarser LOD level only and can be written below that level's alternate, and adds them to drawableByNode, which otherwise leaves them out. One stays left out, and so in the report, when its node was moved away from its group's node, when the group's node is not exported with it, or when the levels of the drawable there no longer match the group's.
func (e *glbExporter) registerLODGroups(roots []*scene3d.Node) {
	if !e.opts.LODs || e.opts.LODFormat != LODFormatMSFT || e.opts.Flatten {
		return
	}
	e.lodGroups = make(map[*scene3d.Node]*lodGroup)
	e.lodBelow = make(map[*scene3d.Node]int)
	rootSet := make(map[*scene3d.Node]bool, len(roots))
	for _, r := range roots {
		rootSet[r] = true
	}
	for _, d := range e.built.Drawables {
		if d.LODLevel() == 0 || !e.nodeIncluded(d.Node) {
			continue
		}
		group := d.lodGroup
		child := d.Node
		for child != nil && child.Parent() != group.node {
			child = child.Parent()
		}
		if child == nil || !rootSet[group.node] && !hasAncestorIn(group.node, rootSet) {
			continue
		}
		if finest := e.drawableByNode[group.node]; finest != nil && drawableLODCount(finest) != len(group.ratios) {
			continue
		}
		e.lodGroups[group.node] = group
		e.lodBelow[child] = d.LODLevel()
		e.drawableByNode[d.Node] = d
	}
}
