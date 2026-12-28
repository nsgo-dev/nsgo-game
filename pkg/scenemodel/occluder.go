package scenemodel

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// Occluder is one occluder attached to a Built 3D scene (Built.Occluders),
// produced for any scene object that sets sceneformat.ObjectDoc.Occluder.
type Occluder struct {
	// Node is the scene3d node the occluder follows.
	Node *scene3d.Node
	// Object is the ID of the scene object that declared the occluder.
	Object string
	// Mode is sceneformat.OccluderModel, sceneformat.OccluderBox or sceneformat.OccluderMesh.
	Mode sceneformat.OccluderMode
	// LocalBounds is the occluder's bounding box in Node's local space.
	LocalBounds math3d.AABB
	// DoubleSided reports whether both front and back faces occlude.
	DoubleSided bool

	// base holds precomputed local-space triangle geometry and coplanar edge flags (from render3d.NewBoxOccluder or render3d.OccluderFromMesh), shared by every array copy of a "mesh" occluder's object.
	base render3d.Occluder
}

// RenderOccluder returns a render3d.Occluder positioned at o.Node's current
// world matrix without copying vertex or index slices.
func (o Occluder) RenderOccluder() render3d.Occluder {
	occ := o.base
	if o.Node != nil {
		world := o.Node.WorldMatrix()
		occ.Transform = world
		occ.Bounds = o.LocalBounds.Transform(world)
	}
	return occ
}

// buildObjectOccluders creates Occluder entries for o (and the drawables built for o starting at startDrawables) when o.Occluder is set. A "mesh" occluder follows the node of each of copies, o's array copies, or n when there are none.
func (b *builder) buildObjectOccluders(o *sceneformat.ObjectDoc, n *scene3d.Node, startDrawables int, copies []furCopyRange) error {
	if o == nil || o.Occluder == nil {
		return nil
	}
	switch o.Occluder.Mode {
	case sceneformat.OccluderBox:
		lo, hi := o.Occluder.LocalBounds()
		aabb := math3d.AABB{
			Min: math3d.Vec3{X: lo[0], Y: lo[1], Z: lo[2]},
			Max: math3d.Vec3{X: hi[0], Y: hi[1], Z: hi[2]},
		}
		base := render3d.NewBoxOccluder(aabb, math3d.Mat4Identity())
		base.DoubleSided = o.Occluder.DoubleSided
		b.built.Occluders = append(b.built.Occluders, Occluder{
			Node:        n,
			Object:      o.ID,
			Mode:        sceneformat.OccluderBox,
			LocalBounds: aabb,
			DoubleSided: o.Occluder.DoubleSided,
			base:        base,
		})
	case sceneformat.OccluderModel:
		for _, d := range b.built.Drawables[startDrawables:] {
			// An instanced drawable's mesh would occlude once at its node, where no instance need stand, hiding what lies behind empty space.
			if d.Instances != nil {
				continue
			}
			for pi := range d.Parts {
				p := &d.Parts[pi]
				if p.lodGate != nil && p.lodGate.level != len(p.lodGate.group.ratios)-1 {
					continue
				}
				// The coarsest level stands for the part, with the material it draws with there; a part hidden at it, which its drawable's coarsest level replaces, adds no geometry.
				level := max(len(p.LODs)-1, 0)
				mat, _ := p.LODMaterial(level)
				mesh := &p.Mesh
				if len(p.LODs) > 0 {
					mesh = &p.LODs[level].Mesh
				}
				at := d.lodDrawable(level).Node
				b.addModelOccluder(o, at, mesh, mat)
				// So do the parts the coarsest level draws beyond the drawable's own (PartLOD.Extra).
				for x := 1; ; x++ {
					lv := p.lodItem(level, x)
					if lv == nil {
						break
					}
					b.addModelOccluder(o, at, &lv.Mesh, lv.Material)
				}
			}
		}
	case sceneformat.OccluderMesh:
		base, err := b.meshOccluder(o)
		if err != nil {
			return err
		}
		base.DoubleSided = o.Occluder.DoubleSided
		bounds := base.Bounds
		frames := []*scene3d.Node{n}
		if len(copies) > 0 {
			frames = frames[:0]
			for _, c := range copies {
				frames = append(frames, c.node)
			}
		}
		for _, f := range frames {
			b.built.Occluders = append(b.built.Occluders, Occluder{
				Node:        f,
				Object:      o.ID,
				Mode:        sceneformat.OccluderMesh,
				LocalBounds: bounds,
				DoubleSided: o.Occluder.DoubleSided,
				base:        base,
			})
		}
	}
	return nil
}

// addModelOccluder adds a "model" occluder for o that follows n and has mesh's triangles, unless mesh has none or mat, the material it is drawn with, is alpha blended and so hides nothing.
func (b *builder) addModelOccluder(o *sceneformat.ObjectDoc, n *scene3d.Node, mesh *render3d.Mesh, mat *Material) {
	if mat.AlphaMode == render3d.AlphaBlend {
		return
	}
	base := render3d.OccluderFromMesh(mesh.Positions, mesh.Indices, math3d.Mat4Identity())
	if len(base.Indices) < 3 {
		return
	}
	base.DoubleSided = o.Occluder.DoubleSided
	b.built.Occluders = append(b.built.Occluders, Occluder{
		Node:        n,
		Object:      o.ID,
		Mode:        sceneformat.OccluderModel,
		LocalBounds: mesh.Bounds(),
		DoubleSided: o.Occluder.DoubleSided,
		base:        base,
	})
}

// ownOccluderNode returns the glTF node of doc, the model o draws, whose subtree o's "mesh" occluder takes from that same model, so Build neither builds nor draws it, and whether o has one. It refuses a node doc does not have, one that is or contains the node o draws with ModelNode, and a level of detail of another node (an MSFT_lod alternate, a _LOD<n> sibling or a node the sidecar's lods name), which Build draws as that node's level.
func ownOccluderNode(o *sceneformat.ObjectDoc, doc *gltf.Document, sidecarLODs []importsettings.ModelLOD) (int, bool, error) {
	occ := o.Occluder
	if occ == nil || occ.Mode != sceneformat.OccluderMesh || occ.Node == "" || (occ.Model != "" && occ.Model != o.Model) {
		return 0, false, nil
	}
	ni := FindNode(doc, occ.Node)
	if ni < 0 {
		return 0, false, &objectFieldError{field: "occluder", path: []string{"node"}, err: fmt.Errorf("occluder: model %q has no node %q", o.Model, occ.Node)}
	}
	if o.ModelNode != "" {
		if mi := FindNode(doc, o.ModelNode); mi >= 0 && subtreeContains(doc, ni, mi) {
			return 0, false, &objectFieldError{field: "occluder", path: []string{"node"}, err: fmt.Errorf("occluder node %q of model %q contains modelNode %q, which the object draws; name a node outside it", occ.Node, o.Model, o.ModelNode)}
		}
	}
	if isLODLevel(doc, ni, sidecarLODs) {
		return 0, false, &objectFieldError{field: "occluder", path: []string{"node"}, err: fmt.Errorf("occluder node %q of model %q is a level of detail the object draws; to occlude with its coarsest level, use mode %q", occ.Node, o.Model, sceneformat.OccluderModel)}
	}
	return ni, true, nil
}

// isLODLevel reports whether node ni of doc is drawn as a coarser level of another node: an MSFT_lod alternate, a _LOD<n> sibling of a node, or a node of the same file a sidecar LOD entry names.
func isLODLevel(doc *gltf.Document, ni int, sidecarLODs []importsettings.ModelLOD) bool {
	consumed := msftLODConsumed(doc)
	if consumed[ni] {
		return true
	}
	for _, lv := range sidecarLODs {
		if lv.Model == "" && lv.Node == doc.Nodes[ni].Name {
			return true
		}
	}
	siblings := sceneRoots(doc)
	for p := range doc.Nodes {
		if slices.Contains(doc.Nodes[p].Children, ni) {
			siblings = doc.Nodes[p].Children
			break
		}
	}
	_, levels := groupSiblingLODs(doc, siblings, consumed)
	return levels[ni]
}

// subtreeContains reports whether node ni is root or one of its descendants in doc.
func subtreeContains(doc *gltf.Document, root, ni int) bool {
	seen := make([]bool, len(doc.Nodes))
	stack := []int{root}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if c < 0 || c >= len(doc.Nodes) || seen[c] {
			continue
		}
		if c == ni {
			return true
		}
		seen[c] = true
		stack = append(stack, doc.Nodes[c].Children...)
	}
	return false
}

// meshOccluder returns the local-space geometry of o's "mesh" occluder: the triangle primitives of OccluderDoc.Node and its descendants, or of every node of the model's scene when Node is "", each placed by its glTF node transforms in the object's local space. Geometry from the object's own model is placed relative to the node the object's node stands for: the modelNode it draws (or that node's parent when it is a joint, which Build makes a child with its own transform), or the model's origin. Primitives are used rigidly, without skins or morph targets, and points and lines are skipped.
func (b *builder) meshOccluder(o *sceneformat.ObjectDoc) (render3d.Occluder, error) {
	occ := o.Occluder
	path, field := occ.Model, "model"
	own := path == "" || path == o.Model
	if path == "" {
		path, field = o.Model, "node"
	}
	doc, err := b.loadModel(path)
	if err != nil {
		return render3d.Occluder{}, &objectFieldError{field: "occluder", path: []string{field}, err: fmt.Errorf("occluder: %w", err)}
	}
	world, parent := gltfModelMatrices(doc)
	roots := sceneRoots(doc)
	if occ.Node != "" {
		ni := FindNode(doc, occ.Node)
		if ni < 0 {
			return render3d.Occluder{}, &objectFieldError{field: "occluder", path: []string{"node"}, err: fmt.Errorf("occluder: model %q has no node %q", path, occ.Node)}
		}
		roots = []int{ni}
	}
	frame := math3d.Mat4Identity()
	if own && o.ModelNode != "" {
		if mi := FindNode(doc, o.ModelNode); mi >= 0 {
			base := world[mi]
			if isJoint(doc, mi) {
				base = math3d.Mat4Identity()
				if p := parent[mi]; p >= 0 {
					base = world[p]
				}
			}
			if inv, ok := base.Inverse(); ok {
				frame = inv
			}
		}
	}
	var (
		positions []math3d.Vec3
		indices   []uint32
	)
	seen := make([]bool, len(doc.Nodes))
	stack := slices.Clone(roots)
	for len(stack) > 0 {
		ni := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if ni < 0 || ni >= len(doc.Nodes) || seen[ni] {
			continue
		}
		seen[ni] = true
		gn := &doc.Nodes[ni]
		stack = append(stack, gn.Children...)
		if gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
			continue
		}
		m := frame.Mul(world[ni])
		flip := m.Det() < 0
		for pi := range doc.Meshes[gn.Mesh].Primitives {
			prim := &doc.Meshes[gn.Mesh].Primitives[pi]
			if prim.Mode != gltf.ModeTriangles && prim.Mode != gltf.ModeTriangleStrip && prim.Mode != gltf.ModeTriangleFan {
				continue
			}
			if len(prim.Positions) == 0 {
				continue
			}
			tris, err := triangleList(prim.Mode, prim.Indices, len(prim.Positions))
			if err != nil {
				return render3d.Occluder{}, &objectFieldError{field: "occluder", path: []string{field}, err: fmt.Errorf("occluder: model %q node %q mesh %d primitive %d: %w", path, gn.Name, gn.Mesh, pi, err)}
			}
			offset := uint32(len(positions))
			for _, p := range prim.Positions {
				positions = append(positions, m.TransformPoint(p))
			}
			if len(tris) == 0 {
				for i := 0; i+2 < len(prim.Positions); i += 3 {
					tris = append(tris, uint32(i), uint32(i+1), uint32(i+2))
				}
			}
			count := uint32(len(prim.Positions))
			for i := 0; i+2 < len(tris); i += 3 {
				a, c, d := tris[i], tris[i+1], tris[i+2]
				if a >= count || c >= count || d >= count {
					continue
				}
				if flip {
					c, d = d, c
				}
				indices = append(indices, offset+a, offset+c, offset+d)
			}
		}
	}
	base := render3d.OccluderFromMesh(positions, indices, math3d.Mat4Identity())
	if len(base.Indices) < 3 {
		what := fmt.Sprintf("model %q", path)
		if occ.Node != "" {
			what = fmt.Sprintf("node %q of model %q", occ.Node, path)
		}
		return render3d.Occluder{}, &objectFieldError{field: "occluder", path: []string{field}, err: fmt.Errorf("occluder: %s has no triangles to occlude with", what)}
	}
	return base, nil
}

// gltfModelMatrices returns the model-space matrix of each node of doc, composed from its ancestors' local transforms, and each node's parent index (-1 for a root). A node with a translation, rotation and scale uses them, as Build places the nodes it makes; one whose matrix has shear uses that matrix.
func gltfModelMatrices(doc *gltf.Document) (world []math3d.Mat4, parent []int) {
	n := len(doc.Nodes)
	world = make([]math3d.Mat4, n)
	parent = make([]int, n)
	for i := range parent {
		parent[i] = -1
	}
	for i := range doc.Nodes {
		for _, c := range doc.Nodes[i].Children {
			if c >= 0 && c < n && c != i && parent[c] < 0 {
				parent[c] = i
			}
		}
	}
	local := func(i int) math3d.Mat4 {
		gn := &doc.Nodes[i]
		if gn.MatrixNotTRS {
			return gn.LocalMatrix
		}
		return gn.Transform().ToMat4()
	}
	done := make([]bool, n)
	var visit func(i int, up math3d.Mat4)
	visit = func(i int, up math3d.Mat4) {
		if done[i] {
			return
		}
		done[i] = true
		world[i] = up.Mul(local(i))
		for _, c := range doc.Nodes[i].Children {
			if c >= 0 && c < n && parent[c] == i {
				visit(c, world[i])
			}
		}
	}
	for i := range n {
		if parent[i] < 0 {
			visit(i, math3d.Mat4Identity())
		}
	}
	for i := range n {
		if !done[i] {
			// A node in a parent cycle, which a parsed document never has, is placed by its own transform.
			visit(i, math3d.Mat4Identity())
		}
	}
	return world, parent
}

// AppendOccluders appends a render3d.Occluder for every visible, enabled
// occluder in b.Occluders at its node's current world transform and returns the
// extended slice.
func (b *Built) AppendOccluders(dst []render3d.Occluder) []render3d.Occluder {
	if b == nil {
		return dst
	}
	for i := range b.Occluders {
		occ := &b.Occluders[i]
		if occ.Node == nil || !occ.Node.EffectiveVisible() || !occ.Node.EffectiveEnabled() {
			continue
		}
		dst = append(dst, occ.RenderOccluder())
	}
	return dst
}

// RasterizeOccluders clears buf, rasterizes every visible, enabled occluder in
// b for viewProj, builds the Hi-Z pyramid when at least one occluder was
// rasterized, and returns the number of occluders rasterized.
func (b *Built) RasterizeOccluders(buf *render3d.OcclusionBuffer, viewProj math3d.Mat4) int {
	if buf == nil {
		return 0
	}
	buf.Clear()
	if b == nil || len(b.Occluders) == 0 {
		return 0
	}
	count := 0
	for i := range b.Occluders {
		occ := &b.Occluders[i]
		if occ.Node == nil || !occ.Node.EffectiveVisible() || !occ.Node.EffectiveEnabled() {
			continue
		}
		buf.Rasterize(viewProj, occ.RenderOccluder())
		count++
	}
	if count > 0 {
		buf.BuildPyramid()
	}
	return count
}
