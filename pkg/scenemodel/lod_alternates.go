package scenemodel

import (
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// lodGroup is the level chain of a glTF node whose coarser levels, _LOD<n> siblings or MSFT_lod alternates, have drawables below them or a place of their own (LODNode.Node). The node's own drawable and every drawable below the node and its levels point to it (Drawable.lodGroup), so render3d.Queue culls and LOD-selects them by one box around them all and they switch level together.
type lodGroup struct {
	// node is the scene3d node of that glTF node, which the nodes below its levels are built under unless the level has a node of its own.
	node *scene3d.Node
	// ratios and dists are each level's PartLOD.MinScreenRatio and MaxDistance, level 0 first, for the drawables limited to one level (lodGate); they are nil when there are none.
	ratios, dists []float32
	// skinned reports that the node's own drawable is skinned. AppendDrawItems gives such a drawable no levels, so it keeps the whole group at level 0.
	skinned bool
}

// lodGate makes a part draw its Mesh at one level of a lodGroup only and hides it at the others.
type lodGate struct {
	group *lodGroup
	level int
}

// levels returns the render3d.LODLevel chain of a part drawn with mesh meshID at the gate's level only.
func (g *lodGate) levels(meshID uint32) []render3d.LODLevel {
	out := make([]render3d.LODLevel, len(g.group.ratios))
	for k := range out {
		out[k] = render3d.LODLevel{MeshID: meshID, MinScreenRatio: g.group.ratios[k], MaxDistance: g.group.dists[k], Hidden: k != g.level}
	}
	return out
}

// setLODGate makes d draw at level level of group only.
func (d *Drawable) setLODGate(group *lodGroup, level int) {
	d.lodGroup = group
	gate := &lodGate{group: group, level: level}
	for i := range d.Parts {
		d.Parts[i].lodGate = gate
		setPartLODLevels(&d.Parts[i])
	}
	if level > 0 && d.Node != nil {
		d.Node.SetCollider(noPickCollider{})
	}
}

// LODLevel returns the only LOD level d is drawn at when that is a coarser one, because its glTF node lies below a coarser LOD level of another node, an _LOD<n> sibling or MSFT_lod alternate, and 0 for every other drawable. Such a drawable stands in for geometry the finest level draws too, so code that takes a scene's geometry once, such as a light bake or an export, skips it.
func (d *Drawable) LODLevel() int {
	if d == nil || len(d.Parts) == 0 || d.Parts[0].lodGate == nil {
		return 0
	}
	return d.Parts[0].lodGate.level
}

// coarserLODSkip is the ExportSkipped detail of d, a drawable of a coarser LOD level only.
func coarserLODSkip(d *Drawable) string {
	return fmt.Sprintf("node %q, drawn only at LOD level %d, omitted", d.Node.Name, d.LODLevel())
}

// noPickCollider is the collider of a node drawn only at a coarser LOD level: rays pass through it, so picking hits the finest level alone, as it does for a part's own LODs.
type noPickCollider struct{}

func (noPickCollider) LocalBounds() math3d.AABB { return math3d.AABBEmpty() }

func (noPickCollider) IntersectRay(math3d.Ray, math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	return 0, math3d.Vec3{}, -1, false
}

// lodBelowKey is the node attachment holding, as an int, the coarser LOD level of its parent's glTF node that a child of Drawable.Node belongs to, which ExportGLB writes it below.
const lodBelowKey = "scenemodel.lodLevel"

// lodAlternatePlan says what Build does with the nodes of the coarser LOD levels of one glTF node.
type lodAlternatePlan struct {
	// parents maps each node Build makes to the node it goes under (LODAlternateNodes).
	parents map[int]int
	// draws reports that a node below a level draws something, so the levels need a lodGroup.
	draws bool
	// problems describe what is left out (LODAlternateProblems).
	problems []string
}

// lodNodeDraws reports whether Build draws triangles for node ni of doc.
func lodNodeDraws(doc *gltf.Document, ni int) bool {
	n := &doc.Nodes[ni]
	if n.Mesh < 0 || n.Mesh >= len(doc.Meshes) || !n.IsDrawable() {
		return false
	}
	for i := range doc.Meshes[n.Mesh].Primitives {
		switch doc.Meshes[n.Mesh].Primitives[i].Mode {
		case gltf.ModeTriangles, gltf.ModeTriangleStrip, gltf.ModeTriangleFan:
			return true
		}
	}
	return false
}

// planLODAlternates plans the nodes of coarse, the coarser LOD levels of node ni of doc (nodeCoarseLODs), and those below them. consumed holds the nodes some node's chain already names as levels, and animated what the animations of doc move.
func planLODAlternates(doc *gltf.Document, ni int, coarse []int, consumed map[int]bool, animated map[int]lodChannels) lodAlternatePlan {
	var plan lodAlternatePlan
	if len(coarse) == 0 {
		return plan
	}
	kind, kinds := "LOD level", "LOD levels"
	if len(doc.Nodes[ni].LODs) > 0 {
		kind, kinds = "MSFT_lod alternate", "MSFT_lod alternates"
	}
	finest := doc.Nodes[ni].Name
	parents := make(map[int]int)
	drawn := lodNodeDraws(doc, ni)
	draws := false
	// unused reports what node c, a level or below one, has that only the finest level is drawn with.
	unused := func(c int, report func(what string)) {
		n := &doc.Nodes[c]
		if n.Mesh >= 0 && n.Mesh < len(doc.Meshes) && n.IsDrawable() && slices.ContainsFunc(doc.Meshes[n.Mesh].Primitives, func(p gltf.Primitive) bool {
			return p.Mode != gltf.ModeTriangles && p.Mode != gltf.ModeTriangleStrip && p.Mode != gltf.ModeTriangleFan
		}) {
			report("has line or point primitives, which are not drawn")
		}
		if n.Light >= 0 && n.Light < len(doc.Lights) {
			report("has a light, which is not used")
		}
		if n.Camera >= 0 && n.Camera < len(doc.Cameras) {
			report("has a camera, which is not used")
		}
	}
	for _, alt := range coarse {
		if drawn {
			level := func(what string) {
				plan.problems = append(plan.problems, fmt.Sprintf("%s %q of node %q %s", kind, doc.Nodes[alt].Name, finest, what))
			}
			if doc.Nodes[alt].MatrixNotTRS {
				level(fmt.Sprintf("has a sheared matrix, which a scene3d node cannot hold, so it is drawn in the place of %q", finest))
			}
			if doc.Nodes[alt].Instances != nil && doc.Nodes[ni].Instances == nil {
				level(fmt.Sprintf("is instanced with %s, which is not used, because %q is not", gltf.ExtMeshGPUInstancing, finest))
			}
			if doc.Nodes[ni].Instances != nil && !doc.Nodes[alt].MatrixNotTRS && lodOwnNode(doc, ni, alt, animated) {
				level(fmt.Sprintf("has a transform or an animation of its own, which it is not drawn with, because %q is instanced with %s", finest, gltf.ExtMeshGPUInstancing))
			}
			unused(alt, level)
		}
		// A level's node stands beside the finest one's when it has a place of its own, and the nodes below it go under it.
		at := ni
		if drawn && lodOwnNode(doc, ni, alt, animated) && LODSkinProblem(doc, ni, alt) == "" {
			at = alt
			parents[alt] = lodParent(doc, ni)
		}
		where := fmt.Sprintf("below %s %q of node %q", kind, doc.Nodes[alt].Name, finest)
		problem := func(c int, format string, args ...any) {
			plan.problems = append(plan.problems, fmt.Sprintf("node %q %s ", doc.Nodes[c].Name, where)+fmt.Sprintf(format, args...))
		}
		var walk func(under, parent int)
		walk = func(under, parent int) {
			children := doc.Nodes[under].Children
			_, levels := groupSiblingLODs(doc, children, consumed)
			for _, c := range children {
				if c < 0 || c >= len(doc.Nodes) || c == ni || consumed[c] || slices.Contains(coarse, c) {
					continue
				}
				if _, seen := parents[c]; seen {
					continue
				}
				n := &doc.Nodes[c]
				switch {
				case n.IsSocket():
					// Sockets are the finest level's, whichever level is drawn.
					continue
				case levels[c]:
					problem(c, "is a coarser LOD of a node there, which draws its finest geometry only, so it is not drawn")
					continue
				case n.MatrixNotTRS:
					problem(c, "has a sheared matrix, which a scene3d node cannot hold, so neither it nor its children are drawn")
					continue
				}
				parents[c] = parent
				if len(n.LODs) > 0 {
					problem(c, "has MSFT_lod alternates of its own, which are not drawn: it draws its finest geometry only")
				}
				if n.Mesh >= 0 && n.Mesh < len(doc.Meshes) && n.IsDrawable() {
					switch {
					case n.Instances != nil:
						problem(c, "is instanced with %s, so it is not drawn", gltf.ExtMeshGPUInstancing)
					case lodNodeDraws(doc, c):
						draws = true
					}
				}
				unused(c, func(what string) { problem(c, "%s", what) })
				walk(c, c)
			}
		}
		walk(alt, at)
	}
	if draws && doc.Nodes[ni].Instances != nil {
		plan.problems = append(plan.problems, fmt.Sprintf("the nodes below the %s of node %q are not drawn, because it is instanced with %s and draws its finest level at every distance", kinds, finest, gltf.ExtMeshGPUInstancing))
		return plan
	}
	if !draws {
		// A level without a mesh is left out, and with it its node.
		for _, alt := range coarse {
			if lodNodeDraws(doc, alt) {
				continue
			}
			delete(parents, alt)
			for c, p := range parents {
				if p == alt && c != alt {
					parents[c] = ni
				}
			}
		}
	}
	plan.parents, plan.draws = parents, draws
	if !drawn {
		for _, alt := range coarse {
			switch {
			case !draws && lodNodeDraws(doc, alt):
				plan.problems = append(plan.problems, fmt.Sprintf("%s %q of node %q is not drawn, because %q has no mesh to replace", kind, doc.Nodes[alt].Name, finest, finest))
			case draws && animated[alt].any():
				plan.problems = append(plan.problems, fmt.Sprintf("%s %q of node %q has an animation of its own, which is not used, because %q has no mesh to replace", kind, doc.Nodes[alt].Name, finest, finest))
			}
		}
	}
	return plan
}

// lodParent returns the parent of node ni of doc, or -1 for a root.
func lodParent(doc *gltf.Document, ni int) int {
	for i := range doc.Nodes {
		if slices.Contains(doc.Nodes[i].Children, ni) {
			return i
		}
	}
	return -1
}

// siblingLODs returns the coarser _LOD<n> siblings of every finest node of doc, among its scene's roots and each node's children, leaving out the nodes in exclude, and the set of those siblings.
func siblingLODs(doc *gltf.Document, exclude map[int]bool) (primary map[int][]int, siblings map[int]bool) {
	primary, siblings = make(map[int][]int), make(map[int]bool)
	add := func(nodes []int) {
		p, levels := groupSiblingLODs(doc, nodes, exclude)
		maps.Copy(primary, p)
		maps.Copy(siblings, levels)
	}
	add(sceneRoots(doc))
	for ni := range doc.Nodes {
		add(doc.Nodes[ni].Children)
	}
	return primary, siblings
}

// LODAlternateNodes returns the glTF nodes Build makes for the coarser LOD levels of node ni of doc, its _LOD<n> siblings or MSFT_lod alternates, each with the node its scene3d node goes under. A level itself is among them only when it has a node of its own (LODNode.Node), and goes under ni's parent, -1 for a root. A child of a level goes under that node, or without one under ni itself, which the level replaces, and its drawable draws only at that level (Drawable.LODLevel). It returns nil when ni has no such nodes and when it is instanced with drawables below its levels, which Build then leaves out.
func LODAlternateNodes(doc *gltf.Document, ni int) map[int]int {
	if doc == nil || ni < 0 || ni >= len(doc.Nodes) {
		return nil
	}
	consumed := msftLODConsumed(doc)
	if consumed[ni] {
		return nil
	}
	var primary map[int][]int
	if len(doc.Nodes[ni].LODs) == 0 {
		primary = map[int][]int{ni: findSiblingLODsForNode(doc, ni, consumed)}
	}
	coarse, _ := nodeCoarseLODs(doc, ni, primary)
	if len(coarse) == 0 {
		return nil
	}
	if parents := planLODAlternates(doc, ni, coarse, consumed, animatedNodes(doc)).parents; len(parents) > 0 {
		return parents
	}
	return nil
}

// LODAlternateProblems describes, in node order, what Build leaves out of the coarser LOD levels of doc's nodes and below them, such as `node "Leaves" below MSFT_lod alternate "Tree_LOD1" of node "Tree" is instanced with EXT_mesh_gpu_instancing, so it is not drawn`. Model.LODProblems holds the same for the nodes an object drew.
func LODAlternateProblems(doc *gltf.Document) []string {
	if doc == nil {
		return nil
	}
	consumed := msftLODConsumed(doc)
	primary, siblings := siblingLODs(doc, consumed)
	animated := animatedNodes(doc)
	below := make(map[int]bool)
	var out []string
	plans := make([]lodAlternatePlan, len(doc.Nodes))
	for ni := range doc.Nodes {
		// A node that is a level of another node is drawn as that level, so its own chain is not used.
		if consumed[ni] || siblings[ni] {
			continue
		}
		coarse, _ := nodeCoarseLODs(doc, ni, primary)
		plans[ni] = planLODAlternates(doc, ni, coarse, consumed, animated)
		for c := range plans[ni].parents {
			below[c] = true
		}
	}
	for ni := range plans {
		// The chain of a node below an alternate is not used, which the outer node's plan says.
		if !below[ni] {
			out = append(out, plans[ni].problems...)
		}
	}
	return out
}

// lodScope is the lodGroup the glTF nodes being built belong to, group nil for none, and the level they draw at. nodes holds, below an alternate, the nodes to build (lodAlternatePlan.parents).
type lodScope struct {
	group *lodGroup
	level int
	nodes map[int]int
}

// lodAlternateGroup returns the group of node ni, built as at, whose coarser levels coarse switch at ratios and dists, nil when no node below them draws anything, and the nodes to build there. It records what is left out in g.lodProblems.
func (g *gltfObject) lodAlternateGroup(ni int, at *scene3d.Node, coarse []int, consumed map[int]bool, ratios, dists []float32) (*lodGroup, map[int]int) {
	g.lodChannelsOf(ni)
	plan := planLODAlternates(g.doc, ni, coarse, consumed, g.animated)
	gn := &g.doc.Nodes[ni]
	if g.lodAlternatesOff != "" && plan.draws {
		kinds := "LOD levels"
		if len(gn.LODs) > 0 {
			kinds = "MSFT_lod alternates"
		}
		g.lodProblems = append(g.lodProblems, fmt.Sprintf("the nodes below the %s of node %q are not drawn, because %s", kinds, gn.Name, g.lodAlternatesOff))
		return nil, nil
	}
	g.lodProblems = append(g.lodProblems, plan.problems...)
	if g.lodAlternatesOff != "" {
		return nil, nil
	}
	if !plan.draws {
		return nil, plan.parents
	}
	skinned := lodNodeDraws(g.doc, ni) && gn.Skin >= 0 && gn.Skin < len(g.doc.Skins)
	return &lodGroup{node: at, ratios: ratios, dists: dists, skinned: skinned}, plan.parents
}

// hideEmptyLevels makes attachPartLODs hide a node of a lodGroup at the levels whose alternate has no geometry of its own, rather than leave them out: the drawables below the alternate stand for the whole node there.
func hideEmptyLevels(coarseParts [][]Part) {
	for k := range coarseParts {
		if coarseParts[k] == nil {
			coarseParts[k] = []Part{}
		}
	}
}

// buildLODAlternates builds the nodes of nodes that lie below coarse, the coarser levels of glTF node ni built as at: each under the node levelNodes gives its level, or under at, and drawn only at that level of group. levels gives each of coarse its level in Part.LODs. A level's own mesh is a level of ni's drawable; when ni draws nothing, drawn false, it gets a node of its own here, at the level's place.
func (g *gltfObject) buildLODAlternates(ni int, at *scene3d.Node, coarse []int, levels map[int]int, levelNodes map[int]*scene3d.Node, group *lodGroup, nodes map[int]int, consumed map[int]bool, drawn, inSocket bool, lightMask, shadowMask uint32) error {
	outer := g.lodScope
	defer func() { g.lodScope = outer }()
	for k, alt := range coarse {
		an := &g.doc.Nodes[alt]
		light, shadow := resolveNodeMasks(g.nodeMasks, an.Name, lightMask, shadowMask)
		g.lodScope = lodScope{group: group, level: k + 1, nodes: nodes}
		under := at
		if n := levelNodes[alt]; n != nil {
			under = n
		}
		if !drawn && group != nil {
			n := scene3d.NewNode(an.Name)
			moved := false
			if lodPlaceDiffers(g.doc, ni, alt) {
				t, ok := g.lodNodePlace(ni, alt, true)
				if moved = ok && !an.MatrixNotTRS; moved {
					n.Local = t
				} else {
					g.lodProblem(ni, alt, "is sheared as seen from %q, which a scene3d node cannot hold, so it is drawn in the place of %q", g.doc.Nodes[ni].Name, g.doc.Nodes[ni].Name)
				}
			}
			draws := !inSocket && lodNodeDraws(g.doc, alt)
			if draws || moved {
				if err := at.AddChild(n); err != nil {
					return fmt.Errorf("model node %d (%q): %w", alt, an.Name, err)
				}
				n.SetAttachment(lodBelowKey, k+1)
			}
			if extras := lodExtras(an.Extras); len(extras) > 0 {
				n.SetAttachment(ExtrasAttachmentKey, extras)
			}
			if moved {
				under = n
			}
			if draws {
				parts, err := g.lodNodeParts(alt)
				if err != nil {
					return fmt.Errorf("model node %d (%q) LOD %d (%q): %w", ni, g.doc.Nodes[ni].Name, k+1, an.Name, err)
				}
				if d := g.attachDrawable(g.object, n, parts); d != nil {
					d.LightMask, d.ShadowMask = light, shadow
					d.setLODGate(group, k+1)
					if an.Skin >= 0 && an.Skin < len(g.doc.Skins) {
						g.skinned = append(g.skinned, pendingSkin{drawable: d, node: alt, skin: an.Skin, mesh: an.Mesh})
					}
				}
			}
		}
		for _, c := range an.Children {
			if p, ok := nodes[c]; !ok || p != ni && p != alt {
				continue
			}
			if err := g.nodeWithConsumedInSocket(c, under, true, consumed, nil, inSocket, light, shadow); err != nil {
				return err
			}
			if c >= 0 && c < len(g.nodes) {
				if n := g.nodes[c]; under == at && n != nil && levels[alt] > 0 {
					n.SetAttachment(lodBelowKey, levels[alt])
				}
			}
		}
	}
	return nil
}
