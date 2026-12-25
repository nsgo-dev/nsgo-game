package scenemodel

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// lodGroup is the level chain of a glTF node whose MSFT_lod alternates have drawables below them. The node's own drawable and every drawable below the node and its alternates point to it (Drawable.lodGroup), so render3d.Queue culls and LOD-selects them by one box around them all and they switch level together.
type lodGroup struct {
	// node is the scene3d node of that glTF node, which the nodes below its alternates are built under.
	node *scene3d.Node
	// ratios and dists are each level's PartLOD.MinScreenRatio and MaxDistance, level 0 first.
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

// LODLevel returns the only LOD level d is drawn at when that is a coarser one, because its glTF node lies below an MSFT_lod alternate, and 0 for every other drawable. Such a drawable stands in for geometry the finest level draws too, so code that takes a scene's geometry once, such as a light bake or an export, skips it.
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

// lodAlternatePlan says what Build does with the nodes below the MSFT_lod alternates of one glTF node.
type lodAlternatePlan struct {
	// parents maps each node Build makes to the node it goes under: the finest node, which the alternate replaces, for a child of an alternate. It is empty when no node below the alternates can be drawn.
	parents map[int]int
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

// planLODAlternates plans the nodes below the MSFT_lod alternates of node ni of doc. consumed holds the nodes some node's chain already names as levels.
func planLODAlternates(doc *gltf.Document, ni int, consumed map[int]bool) lodAlternatePlan {
	var plan lodAlternatePlan
	alternates := doc.Nodes[ni].LODs
	if len(alternates) == 0 {
		return plan
	}
	finest := doc.Nodes[ni].Name
	parents := make(map[int]int)
	draws := false
	for _, alt := range alternates {
		if alt < 0 || alt >= len(doc.Nodes) || alt == ni {
			continue
		}
		where := fmt.Sprintf("below MSFT_lod alternate %q of node %q", doc.Nodes[alt].Name, finest)
		problem := func(c int, format string, args ...any) {
			plan.problems = append(plan.problems, fmt.Sprintf("node %q %s ", doc.Nodes[c].Name, where)+fmt.Sprintf(format, args...))
		}
		var walk func(under, parent int)
		walk = func(under, parent int) {
			children := doc.Nodes[under].Children
			_, levels := groupSiblingLODs(doc, children, consumed)
			for _, c := range children {
				if c < 0 || c >= len(doc.Nodes) || c == ni || consumed[c] {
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
					for i := range doc.Meshes[n.Mesh].Primitives {
						if m := doc.Meshes[n.Mesh].Primitives[i].Mode; m != gltf.ModeTriangles && m != gltf.ModeTriangleStrip && m != gltf.ModeTriangleFan {
							problem(c, "has line or point primitives, which are not drawn")
							break
						}
					}
				}
				if n.Light >= 0 && n.Light < len(doc.Lights) {
					problem(c, "has a light, which is not used")
				}
				if n.Camera >= 0 && n.Camera < len(doc.Cameras) {
					problem(c, "has a camera, which is not used")
				}
				walk(c, c)
			}
		}
		walk(alt, ni)
	}
	if draws && doc.Nodes[ni].Instances != nil {
		plan.problems = append(plan.problems, fmt.Sprintf("the nodes below the MSFT_lod alternates of node %q are not drawn, because it is instanced with %s and draws its finest level at every distance", finest, gltf.ExtMeshGPUInstancing))
		draws = false
	}
	if draws {
		plan.parents = parents
		return plan
	}
	if !lodNodeDraws(doc, ni) {
		for _, alt := range alternates {
			if alt >= 0 && alt < len(doc.Nodes) && alt != ni && lodNodeDraws(doc, alt) {
				plan.problems = append(plan.problems, fmt.Sprintf("MSFT_lod alternate %q of node %q is not drawn, because %q has no mesh to replace", doc.Nodes[alt].Name, finest, finest))
			}
		}
	}
	return plan
}

// LODAlternateNodes returns the glTF nodes below the MSFT_lod alternates of node ni of doc that Build makes, each with the node its scene3d node goes under: ni itself for a child of an alternate, which replaces ni at its level. Their drawables draw only at the alternate's level (Drawable.LODLevel). It returns nil when no node there can be drawn, and Build then makes none of them.
func LODAlternateNodes(doc *gltf.Document, ni int) map[int]int {
	if doc == nil || ni < 0 || ni >= len(doc.Nodes) {
		return nil
	}
	return planLODAlternates(doc, ni, msftLODConsumed(doc)).parents
}

// LODAlternateProblems describes, in node order, what Build leaves out below the MSFT_lod alternates of doc's nodes, such as `node "Leaves" below MSFT_lod alternate "Tree_LOD1" of node "Tree" is instanced with EXT_mesh_gpu_instancing, so it is not drawn`. Model.LODProblems holds the same for the nodes an object drew.
func LODAlternateProblems(doc *gltf.Document) []string {
	if doc == nil {
		return nil
	}
	consumed := msftLODConsumed(doc)
	below := make(map[int]bool)
	var out []string
	plans := make([]lodAlternatePlan, len(doc.Nodes))
	for ni := range doc.Nodes {
		// A node that is a level of another node is drawn as that level, so its own chain is not used.
		if consumed[ni] {
			continue
		}
		plans[ni] = planLODAlternates(doc, ni, consumed)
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

// lodAlternateGroup returns the group of node ni, built as at, whose coarser levels coarse switch at ratios and dists, and the nodes to build below its alternates, or nil when the alternates bring no drawables. It records what is left out in g.lodProblems.
func (g *gltfObject) lodAlternateGroup(ni int, at *scene3d.Node, consumed map[int]bool, ratios, dists []float32) (*lodGroup, map[int]int) {
	plan := planLODAlternates(g.doc, ni, consumed)
	gn := &g.doc.Nodes[ni]
	if len(plan.parents) > 0 && g.lodAlternatesOff != "" {
		g.lodProblems = append(g.lodProblems, fmt.Sprintf("the nodes below the MSFT_lod alternates of node %q are not drawn, because %s", gn.Name, g.lodAlternatesOff))
		return nil, nil
	}
	g.lodProblems = append(g.lodProblems, plan.problems...)
	if len(plan.parents) == 0 {
		return nil, nil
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

// buildLODAlternates builds, under the scene3d node at of glTF node ni, the nodes below its alternates coarse, each drawn only at its alternate's level of group. An alternate's own mesh is a level of ni's drawable; when ni draws nothing, drawn false, it gets a node of its own here.
func (g *gltfObject) buildLODAlternates(ni int, at *scene3d.Node, coarse []int, group *lodGroup, nodes map[int]int, consumed map[int]bool, drawn, inSocket bool, lightMask, shadowMask uint32) error {
	outer := g.lodScope
	defer func() { g.lodScope = outer }()
	for k, alt := range coarse {
		an := &g.doc.Nodes[alt]
		light, shadow := resolveNodeMasks(g.nodeMasks, an.Name, lightMask, shadowMask)
		g.lodScope = lodScope{group: group, level: k + 1, nodes: nodes}
		if !drawn && !inSocket && lodNodeDraws(g.doc, alt) {
			parts, err := g.lodNodeParts(alt)
			if err != nil {
				return fmt.Errorf("model node %d (%q) LOD %d (%q): %w", ni, g.doc.Nodes[ni].Name, k+1, an.Name, err)
			}
			n := scene3d.NewNode(an.Name)
			if err := at.AddChild(n); err != nil {
				return fmt.Errorf("model node %d (%q): %w", alt, an.Name, err)
			}
			if d := g.attachDrawable(g.object, n, parts); d != nil {
				d.LightMask, d.ShadowMask = light, shadow
				d.setLODGate(group, k+1)
				if an.Skin >= 0 && an.Skin < len(g.doc.Skins) {
					g.skinned = append(g.skinned, pendingSkin{drawable: d, node: alt, skin: an.Skin, mesh: an.Mesh})
				}
			}
		}
		for _, c := range an.Children {
			if p, ok := nodes[c]; !ok || p != ni {
				continue
			}
			if err := g.nodeWithConsumedInSocket(c, at, true, consumed, nil, inSocket, light, shadow); err != nil {
				return err
			}
		}
	}
	return nil
}
