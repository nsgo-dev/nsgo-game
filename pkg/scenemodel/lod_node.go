package scenemodel

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// LODNode is what a coarser LOD level of a [Drawable] has of its own besides the geometry in Part.LODs: the place and metadata of the glTF node it comes from and the names of its mesh and skin, an _LOD<n> sibling or MSFT_lod alternate of the drawable's node. Build fills in only what differs from the drawable's, so the zero value is a level that follows its drawable in everything. ExportGLB with ExportOptions.LODs writes it back, on a node named after Drawable.Node with an _LOD<n> suffix whatever the level's node was called.
type LODNode struct {
	// Node, when not nil, is the node the level is drawn at instead of Drawable.Node. Build makes one, a sibling of Drawable.Node and the Model.Nodes entry of the level's glTF node, when that node has a transform of its own or an animation targets it, so moving Drawable.Node does not move the level. The level is still shown only while Drawable.Node is, and Renderer and Built.AppendDrawItems keep Node's Enabled, Layer, RenderOrder and SkipFrustumCull as Drawable.Node has them. A wholly skinned level is drawn by its joints wherever Node is, as glTF defines. The nodes below the level's glTF node are children of Node, or of Drawable.Node without it.
	Node *scene3d.Node
	// Extras, when not empty, is the JSON ExportGLB with ExportOptions.NodeExtras writes as the extras of the level's node, as the ExtrasAttachmentKey attachment is for Drawable.Node. Build leaves out MSFT_screencoverage, which PartLOD.MinScreenRatio holds.
	Extras json.RawMessage
	// MeshName and SkinName, when not empty, name the level's glTF mesh and skin when those are not Drawable.MeshName and Skin.Name with an _LOD<n> suffix, or for a level with all of Skin's joints Skin.Name itself.
	MeshName, SkinName string
	// MeshExtras is Drawable.MeshExtras for the level's mesh; Build leaves it empty as well.
	MeshExtras json.RawMessage

	// weights are the level's own morph target weights (Drawable.SetLODMorphWeights), nil while it follows the drawable's.
	weights []float32
	// hides reports that an animation shows and hides Node, so even a level its joints alone place is drawn there.
	hides bool
}

// lodNode returns the LODNode of coarser level k of d, the zero value when it has none.
func (d *Drawable) lodNode(k int) LODNode {
	if k < 1 || k >= len(d.LODNodes) {
		return LODNode{}
	}
	return d.LODNodes[k]
}

// LODMorphWeights returns a copy of the morph target weights coarser LOD level level of d has of its own (SetLODMorphWeights), or nil when it follows MorphWeights.
func (d *Drawable) LODMorphWeights(level int) []float32 {
	if d == nil {
		return nil
	}
	return slices.Clone(d.lodNode(level).weights)
}

// SetLODMorphWeights gives coarser LOD level level of d morph target weights of its own, one for each target of the level, as an animation of the level's glTF node does; fewer weights leave the remaining targets at zero, and nil makes the level follow MorphWeights again, as the next SetMorphWeights does. The next Renderer.Prepare draws the level with them. It returns an error, leaving the weights as they are, when d is nil, the level has no LODNodes entry with a Node, a weight is not finite, or there are more weights than targets.
func (d *Drawable) SetLODMorphWeights(level int, weights []float32) error {
	if d == nil {
		return errors.New("scenemodel: nil drawable")
	}
	if d.lodNode(level).Node == nil {
		return fmt.Errorf("scenemodel: object %q: LOD %d has no node of its own to hold morph weights (Drawable.LODNodes)", d.Object, level)
	}
	ln := &d.LODNodes[level]
	if weights == nil {
		ln.weights = nil
		return nil
	}
	n := d.lodTargetCount(level)
	if len(weights) > n {
		return fmt.Errorf("%w: object %q LOD %d: %d weights for %d morph targets", render3d.ErrInvalidMesh, d.Object, level, len(weights), n)
	}
	for i, w := range weights {
		if math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) {
			return fmt.Errorf("%w: object %q LOD %d: morph weight %d is not finite", render3d.ErrInvalidMesh, d.Object, level, i)
		}
	}
	if n == 0 {
		return nil
	}
	if len(ln.weights) != n {
		ln.weights = make([]float32, n)
	}
	clear(ln.weights[copy(ln.weights, weights):])
	return nil
}

// followLODWeights drops the levels' own morph weights, so they follow d's.
func (d *Drawable) followLODWeights() {
	for k := range d.LODNodes {
		d.LODNodes[k].weights = nil
	}
}

// lodWeights returns the morph weights coarser level k of d is drawn and exported with: its own, or d's.
func (d *Drawable) lodWeights(k int) []float32 {
	if w := d.lodNode(k).weights; w != nil {
		return w
	}
	return d.morphWeights
}

// lodTargetCount returns the number of morph targets of coarser level k of d.
func (d *Drawable) lodTargetCount(k int) int {
	n := 0
	d.lodLevelItems(k, func(lv *PartLOD) {
		if lv.morph != nil {
			n = max(n, len(lv.morph.Targets))
		}
	})
	return n
}

// lodLevelItems calls yield with everything the parts of d draw at coarser level k, their Extra parts included.
func (d *Drawable) lodLevelItems(k int, yield func(lv *PartLOD)) {
	for i := range d.Parts {
		for x := 0; ; x++ {
			lv := d.Parts[i].lodItem(k, x)
			if lv == nil {
				break
			}
			if !lv.hidden() {
				yield(lv)
			}
		}
	}
}

// lodApart reports whether coarser level k of d is drawn at a node, or with morph weights, of its own. A level that joints alone place and shape is not: glTF gives a skinned mesh no transform from its node.
func (d *Drawable) lodApart(k int) bool {
	ln := d.lodNode(k)
	if ln.Node == nil || d.Instances != nil {
		return false
	}
	apart, draws := ln.hides, false
	d.lodLevelItems(k, func(lv *PartLOD) {
		draws = true
		apart = apart || lv.Skin == nil || lv.morph != nil
	})
	return apart && draws
}

// syncLODNodes brings what d is drawn by up to date with d.LODNodes: which levels its parts draw as items of their own (PartLOD.apart), the drawables standing for those levels (lodDrawable), and the lodGroup that makes them all switch level together. It costs nothing for a drawable without LODNodes.
func (d *Drawable) syncLODNodes() {
	if len(d.LODNodes) == 0 && d.lodDrawables == nil {
		return
	}
	count := drawableLODCount(d)
	apart := false
	for k := 1; k < count; k++ {
		own := d.lodApart(k)
		apart = apart || own
		for i := range d.Parts {
			if p := &d.Parts[i]; k < len(p.LODs) && p.LODs[k].apart != own {
				p.LODs[k].apart = own
				setPartLODLevels(p)
			}
		}
	}
	if !apart {
		d.lodDrawables = nil
		return
	}
	if d.lodGroup == nil {
		d.lodGroup = &lodGroup{node: d.Node, skinned: d.Skin != nil}
	}
	if len(d.lodDrawables) != count {
		d.lodDrawables = make([]*Drawable, count)
	}
	for k := 1; k < count; k++ {
		if !d.lodApart(k) {
			d.lodDrawables[k] = nil
			continue
		}
		if d.lodDrawables[k] == nil {
			d.lodDrawables[k] = &Drawable{}
		}
		d.syncLODDrawable(d.lodDrawables[k], k)
	}
}

// syncLODDrawable makes ld a copy of d standing at the node, with the morph weights, of its coarser level k. ld's morphGen counts the changes of its own weights.
func (d *Drawable) syncLODDrawable(ld *Drawable, k int) {
	weights, gen := ld.morphWeights, ld.morphGen
	*ld = *d
	n := d.LODNodes[k].Node
	ld.Node, ld.LODNodes, ld.lodDrawables = n, nil, nil
	if w := d.lodWeights(k); !slices.Equal(weights, w) {
		weights = append(weights[:0:0], w...)
		gen++
	}
	ld.morphWeights, ld.morphGen = weights, gen
	n.Layer, n.RenderOrder = d.Node.Layer, d.Node.RenderOrder
	if n.SkipFrustumCull != d.Node.SkipFrustumCull {
		n.SetSkipFrustumCull(d.Node.SkipFrustumCull)
	}
	if shown := d.Node.Enabled && d.Node.Visible; n.Enabled != shown {
		n.SetEnabled(shown)
	}
}

// lodDrawable returns the drawable coarser level k of d is drawn as: d itself, or for a level drawn apart (lodApart) the copy of d syncLODNodes keeps at the level's node.
func (d *Drawable) lodDrawable(k int) *Drawable {
	if k > 0 && k < len(d.lodDrawables) && d.lodDrawables[k] != nil {
		return d.lodDrawables[k]
	}
	return d
}

// lodLevelAt returns the coarser LOD level of d that is drawn at n (LODNode.Node), or 0 when none is.
func (d *Drawable) lodLevelAt(n *scene3d.Node) int {
	if d == nil || n == nil {
		return 0
	}
	return max(slices.IndexFunc(d.LODNodes, func(ln LODNode) bool { return ln.Node == n }), 0)
}

// setMorphWeightsAt gives d, or with a level above 0 that coarser LOD level of it, morph target weights.
func (d *Drawable) setMorphWeightsAt(level int, weights []float32) error {
	if level > 0 {
		return d.SetLODMorphWeights(level, weights)
	}
	return d.SetMorphWeights(weights)
}

// syncLODNodes brings the levels of the handle's drawables that are drawn at nodes of their own up to date for the frame.
func (he *handleEntry) syncLODNodes() {
	for _, d := range he.lodNodes {
		d.syncLODNodes()
	}
}

// lodChannels says what the animations of a glTF document move of one node.
type lodChannels struct {
	place, weights, visible bool
}

func (c lodChannels) any() bool { return c.place || c.weights || c.visible }

// animatedNodes returns what the animations of doc move of each node they target.
func animatedNodes(doc *gltf.Document) map[int]lodChannels {
	out := make(map[int]lodChannels)
	note := func(ni int, prop string) {
		c := out[ni]
		switch prop {
		case "translation", "rotation", "scale":
			c.place = true
		case "weights":
			c.weights = true
		case nodeVisibilityProp:
			c.visible = true
		}
		out[ni] = c
	}
	for i := range doc.Animations {
		a := &doc.Animations[i]
		for _, ch := range a.Channels {
			note(ch.TargetNode, string(ch.Path))
		}
		for _, ch := range a.Pointers {
			if tokens, ok := splitPointerTokens(ch.Pointer); ok && len(tokens) > 2 && tokens[0] == "nodes" {
				if ni, ok := parsePointerIndex(tokens[1]); ok {
					note(ni, strings.Join(tokens[2:], "/"))
				}
			}
		}
	}
	return out
}

// lodOwnNode reports whether coarser level lod of node ni of doc gets a node of its own (LODNode.Node): when its transform differs from ni's or an animation targets it.
func lodOwnNode(doc *gltf.Document, ni, lod int, animated map[int]lodChannels) bool {
	return !doc.Nodes[lod].MatrixNotTRS && (animated[lod].any() || lodPlaceDiffers(doc, ni, lod))
}

// lodPlaceDiffers reports whether node lod of doc has another local transform than node ni.
func lodPlaceDiffers(doc *gltf.Document, ni, lod int) bool {
	a, b := doc.Nodes[ni].Transform(), doc.Nodes[lod].Transform()
	return doc.Nodes[lod].MatrixNotTRS || a != b && a.ToMat4() != b.ToMat4()
}

// lodExtras returns extras, those of a coarser level's glTF node, without MSFT_screencoverage.
func lodExtras(extras json.RawMessage) json.RawMessage {
	var obj map[string]json.RawMessage
	if len(extras) == 0 || json.Unmarshal(extras, &obj) != nil || obj == nil {
		return slices.Clone(extras)
	}
	if _, ok := obj["MSFT_screencoverage"]; !ok {
		return slices.Clone(extras)
	}
	delete(obj, "MSFT_screencoverage")
	if len(obj) == 0 {
		return nil
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return slices.Clone(extras)
	}
	return out
}

// lodNodePlace returns the local transform that puts coarser level lod of node ni at its place under parent, the node ni's own scene3d node at stands under, or under at itself when at is the scene object's node, which does not take ni's transform. It is false when that transform has a shear, which a scene3d node cannot hold.
func (g *gltfObject) lodNodePlace(ni, lod int, underFinest bool) (math3d.Transform, bool) {
	local := g.doc.Nodes[lod].Transform()
	if !underFinest {
		return local, true
	}
	inv, ok := g.doc.Nodes[ni].Transform().ToMat4().Inverse()
	if !ok {
		return local, false
	}
	m := inv.Mul(local.ToMat4())
	pos, rot, scale, ok := m.Decompose()
	t := math3d.Transform{Pos: pos, Rot: rot, Scale: scale}
	return t, ok && mat4Near(t.ToMat4(), m)
}

// lodChannelsOf returns what the animations of g's model move of node ni.
func (g *gltfObject) lodChannelsOf(ni int) lodChannels {
	if g.animated == nil {
		g.animated = animatedNodes(g.doc)
	}
	return g.animated[ni]
}

// lodProblem records that something of coarser level lod of node ni is not used, as the rest of a sentence about it.
func (g *gltfObject) lodProblem(ni, lod int, format string, args ...any) {
	kind := "LOD level"
	if len(g.doc.Nodes[ni].LODs) > 0 {
		kind = "MSFT_lod alternate"
	}
	g.lodProblems = append(g.lodProblems, fmt.Sprintf("%s %q of node %q ", kind, g.doc.Nodes[lod].Name, g.doc.Nodes[ni].Name)+fmt.Sprintf(format, args...))
}

// attachLODNodes gives d, the drawable of glTF node ni built as at under parent, the LODNodes of its coarser levels: levels gives the level of each of coarse that is one. child reports that at is a node Build made for ni, not the scene object's own. It returns the nodes it made, by glTF node.
func (g *gltfObject) attachLODNodes(d *Drawable, ni int, at, parent *scene3d.Node, child bool, coarse []int, levels map[int]int) (map[int]*scene3d.Node, error) {
	if len(coarse) == 0 {
		return nil, nil
	}
	gn := &g.doc.Nodes[ni]
	meshName := cmp.Or(d.MeshName, at.Name)
	var nodes []LODNode
	var made map[int]*scene3d.Node
	used := false
	for _, cni := range coarse {
		k, cn := levels[cni], &g.doc.Nodes[cni]
		if k == 0 {
			continue
		}
		ch := g.lodChannelsOf(cni)
		if g.lodAlternatesOff != "" {
			if lodPlaceDiffers(g.doc, ni, cni) || ch.any() {
				g.lodProblem(ni, cni, "has a transform or an animation of its own, which is not used, because %s", g.lodAlternatesOff)
			}
			continue
		}
		ln := LODNode{Extras: lodExtras(cn.Extras), hides: ch.visible}
		if cn.Mesh >= 0 && cn.Mesh < len(g.doc.Meshes) {
			if name := g.doc.Meshes[cn.Mesh].Name; name != lodLevelName(meshName, k) {
				ln.MeshName = name
			}
		}
		if cn.Skin != gn.Skin && cn.Skin >= 0 && cn.Skin < len(g.doc.Skins) && gn.Skin >= 0 && gn.Skin < len(g.doc.Skins) {
			full, own := &g.doc.Skins[gn.Skin], &g.doc.Skins[cn.Skin]
			name := full.Name
			if name != "" && len(own.Joints) != len(full.Joints) {
				name = lodLevelName(name, k)
			}
			if own.Name != name {
				ln.SkinName = own.Name
			}
		}
		// An object built on the glTF node itself keeps its place in the scene, and no animation moves it or its levels.
		if !cn.MatrixNotTRS && (lodPlaceDiffers(g.doc, ni, cni) || child && ch.any()) {
			t, ok := g.lodNodePlace(ni, cni, !child)
			if !ok {
				g.lodProblem(ni, cni, "is sheared as seen from %q, which a scene3d node cannot hold, so it is drawn in the place of %q", gn.Name, gn.Name)
			} else {
				n := scene3d.NewNode(cn.Name)
				n.Local, n.Collider = t, noPickCollider{}
				if ch.visible {
					n.Visible = !cn.Hidden
				}
				under := at
				if child {
					under = parent
					if g.nodes == nil {
						g.nodes = make([]*scene3d.Node, len(g.doc.Nodes))
					}
					if cni >= 0 && cni < len(g.nodes) {
						g.nodes[cni] = n
					}
				}
				if err := under.AddChild(n); err != nil {
					return nil, fmt.Errorf("model node %d (%q): %w", cni, cn.Name, err)
				}
				if made == nil {
					made = make(map[int]*scene3d.Node)
				}
				ln.Node, made[cni] = n, n
			}
		}
		if ln.Node != nil || len(ln.Extras) > 0 || ln.MeshName != "" || ln.SkinName != "" {
			if nodes == nil {
				nodes = make([]LODNode, 1+len(levels))
			}
			nodes[k], used = ln, true
		}
	}
	if !used {
		return nil, nil
	}
	d.LODNodes = nodes
	for cni, k := range levels {
		// Only a level whose weights an animation drives has weights of its own; the drawable's, which the object may set, drive the others.
		if g.lodChannelsOf(cni).weights && nodes[k].Node != nil && len(g.morphWeights) == 0 {
			if w := gltf.ResolveWeights(g.doc, cni); len(w) > 0 && len(w) == d.lodTargetCount(k) {
				if err := d.SetLODMorphWeights(k, w); err != nil {
					return nil, err
				}
			}
		}
	}
	d.syncLODNodes()
	return made, nil
}

// keptLODLevels returns the level in Part.LODs of each of coarse, the glTF nodes the parts of coarse are built from, once attachPartLODs has given base its levels: it leaves out a level without parts and, for a skinned base, one it cannot pose.
func keptLODLevels(base []Part, parts [][]Part, coarse []int) map[int]int {
	skinned := slices.ContainsFunc(base, func(p Part) bool { return p.Skin != nil })
	levels := make(map[int]int, len(coarse))
	for k, ps := range parts {
		if ps == nil || skinned && slices.ContainsFunc(ps, func(p Part) bool { return p.skinUnbound }) {
			continue
		}
		levels[coarse[k]] = len(levels) + 1
	}
	return levels
}
