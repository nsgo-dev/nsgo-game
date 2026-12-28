package scenemodel

import (
	"cmp"
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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

// lodLevelRef is a coarser LOD level of a drawable.
type lodLevelRef struct {
	drawable *Drawable
	level    int
}

// lodLevelTransform returns the transform that puts the node of a coarser level at the place of its scene node level when it is written beside n, which is written with transform t, and false when a node cannot hold it.
func (e *glbExporter) lodLevelTransform(n *scene3d.Node, t math3d.Transform, level *scene3d.Node) (math3d.Transform, bool) {
	var m math3d.Mat4
	switch {
	case e.opts.Flatten:
		world, err := flattenedWorldTransform(level)
		return world, err == nil
	case level.Parent() == n.Parent():
		return level.Local, true
	case level.Parent() == n:
		m = t.ToMat4().Mul(level.Local.ToMat4())
	default:
		inv, ok := n.WorldMatrix().Inverse()
		if !ok {
			return t, false
		}
		m = t.ToMat4().Mul(inv).Mul(level.WorldMatrix())
	}
	pos, rot, scale, ok := m.Decompose()
	out := math3d.Transform{Pos: pos, Rot: rot, Scale: scale}
	return out, ok && mat4Near(out.ToMat4(), m)
}

// lodLevelBelow returns the coarser level of n, which draws d or nothing, that Build made its child c for (lodBelowKey), or 0 when it is not written below one.
func (e *glbExporter) lodLevelBelow(n *scene3d.Node, d *Drawable, c *scene3d.Node) int {
	k, _ := scene3d.AttachmentAs[int](c, lodBelowKey)
	if k < 1 || !e.opts.LODs {
		return 0
	}
	if d == nil {
		if group := e.lodGroups[n]; group != nil && k < len(group.ratios) {
			return k
		}
		return 0
	}
	if k >= drawableLODCount(d) || e.opts.LODFormat != LODFormatMSFT && len(lodLevelParts(d, k)) == 0 {
		return 0
	}
	return k
}

// registerLODGroups finds the drawables under roots that are drawn at a coarser LOD level only and can be written below that level's node, and adds them to drawableByNode, which otherwise leaves them out. One stays left out, and so in the report, when its node was moved away from its group's node, when the group's node is not exported with it, when the levels of the drawable there no longer match the group's, or with LODFormatSiblings when the level or level 0 has no mesh, since such siblings are not paired.
func (e *glbExporter) registerLODGroups(roots []*scene3d.Node) {
	if !e.opts.LODs || e.opts.Flatten {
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
		// own reports that n is the node of d's level itself, whose children exportLODNodes writes below it.
		own := func(n *scene3d.Node) bool {
			ref, ok := e.lodLevels[n]
			return ok && ref.drawable.Node == group.node && ref.level == d.LODLevel()
		}
		for child != nil && child.Parent() != group.node && !own(child.Parent()) {
			child = child.Parent()
		}
		if child == nil || !rootSet[group.node] && !hasAncestorIn(group.node, rootSet) {
			continue
		}
		finest := e.drawableByNode[group.node]
		if finest != nil && drawableLODCount(finest) != len(group.ratios) {
			continue
		}
		if e.opts.LODFormat != LODFormatMSFT && (finest == nil || len(lodLevelParts(finest, d.LODLevel())) == 0) {
			continue
		}
		e.lodGroups[group.node] = group
		if child.Parent() == group.node {
			e.lodBelow[child] = d.LODLevel()
		}
		e.drawableByNode[d.Node] = d
	}
}
