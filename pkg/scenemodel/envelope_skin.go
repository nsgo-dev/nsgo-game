package scenemodel

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

type pendingEnvelopeSkin struct {
	obj *sceneformat.ObjectDoc
	// drawable is the single Drawable that holds all parts to envelope-skin for this object (or array copy).
	drawable *Drawable
	// partNodes optionally records the rest-pose source node of each part in drawable.Parts (used when a multi-node glTF model was consolidated onto the object's own node so each part bakes its own glTF node hierarchy transform). When nil, drawable.Node is used for every part.
	partNodes []*scene3d.Node
	layer     string
	docPath   []string
}

// checkModelHasNoGLTFSkin refuses ObjectDoc.Skin on a glTF model (or selected modelMesh / modelNode) that already defines a glTF skin or vertex skinning attributes (JOINTS_0 / WEIGHTS_0).
func checkModelHasNoGLTFSkin(o *sceneformat.ObjectDoc, doc *gltf.Document) error {
	switch {
	case o.ModelMesh != "":
		mi := FindMesh(doc, o.ModelMesh)
		if mi < 0 {
			return nil
		}
		if gltfMeshHasSkin(doc, mi) {
			return &objectFieldError{
				field: "skin",
				err:   fmt.Errorf("skin cannot be combined with model %q mesh %q because it already defines a glTF skin", o.Model, o.ModelMesh),
			}
		}
	case o.ModelNode != "":
		ni := FindNode(doc, o.ModelNode)
		if ni < 0 {
			return nil
		}
		if gltfSubtreeHasSkin(doc, ni) {
			return &objectFieldError{
				field: "skin",
				err:   fmt.Errorf("skin cannot be combined with model %q node %q because it already defines a glTF skin", o.Model, o.ModelNode),
			}
		}
	default:
		if gltfModelHasSkin(doc) {
			return &objectFieldError{
				field: "skin",
				err:   fmt.Errorf("skin cannot be combined with model %q because it already defines a glTF skin", o.Model),
			}
		}
	}
	return nil
}

func gltfMeshPrimitivesHaveSkin(m *gltf.Mesh) bool {
	for i := range m.Primitives {
		p := &m.Primitives[i]
		if len(p.Joints0) > 0 || len(p.Weights0) > 0 {
			return true
		}
	}
	return false
}

func gltfMeshHasSkin(doc *gltf.Document, mi int) bool {
	if mi < 0 || mi >= len(doc.Meshes) {
		return false
	}
	if gltfMeshPrimitivesHaveSkin(&doc.Meshes[mi]) {
		return true
	}
	for i := range doc.Nodes {
		gn := &doc.Nodes[i]
		if gn.Mesh == mi && gn.Skin >= 0 && gn.Skin < len(doc.Skins) {
			return true
		}
	}
	return false
}

func gltfSubtreeHasSkin(doc *gltf.Document, root int) bool {
	visited := make(map[int]bool)
	var walk func(ni int) bool
	walk = func(ni int) bool {
		if ni < 0 || ni >= len(doc.Nodes) || visited[ni] {
			return false
		}
		visited[ni] = true
		gn := &doc.Nodes[ni]
		if gn.Skin >= 0 && gn.Skin < len(doc.Skins) {
			return true
		}
		if gn.Mesh >= 0 && gn.Mesh < len(doc.Meshes) && gltfMeshPrimitivesHaveSkin(&doc.Meshes[gn.Mesh]) {
			return true
		}
		for _, c := range gn.Children {
			if walk(c) {
				return true
			}
		}
		return false
	}
	return walk(root)
}

func gltfModelHasSkin(doc *gltf.Document) bool {
	if len(doc.Skins) > 0 {
		return true
	}
	for _, root := range sceneRoots(doc) {
		if gltfSubtreeHasSkin(doc, root) {
			return true
		}
	}
	return false
}

// queueEnvelopeSkins prepares drawables built for an object with ObjectDoc.Skin and queues them for finalizeEnvelopeSkins. When a glTF model emitted drawables on child glTF nodes, they are consolidated into a single Drawable on the object's (or array copy's) root node while preserving each part's source node so buildEnvelopeSkin bakes its glTF hierarchy transform into bind-pose world space.
func (b *builder) queueEnvelopeSkins(o *sceneformat.ObjectDoc, n *scene3d.Node, startDrawables int, layer string, docPath []string) {
	raw := b.built.Drawables[startDrawables:]
	if len(raw) == 0 {
		return
	}
	isArray := o.Array != nil && o.Array.Count > 1
	copyRootOf := func(node *scene3d.Node) *scene3d.Node {
		if !isArray || node == nil || node == n {
			return n
		}
		for cur := node; cur != nil; cur = cur.Parent() {
			if cur.Parent() == n {
				return cur
			}
		}
		return n
	}

	type copyGroup struct {
		root      *scene3d.Node
		drawables []*Drawable
	}
	var groups []copyGroup
	groupIdx := make(map[*scene3d.Node]int, len(raw))
	for _, d := range raw {
		root := copyRootOf(d.Node)
		if idx, ok := groupIdx[root]; ok {
			groups[idx].drawables = append(groups[idx].drawables, d)
		} else {
			groupIdx[root] = len(groups)
			groups = append(groups, copyGroup{root: root, drawables: []*Drawable{d}})
		}
	}

	out := make([]*Drawable, 0, len(groups))
	for _, g := range groups {
		if len(g.drawables) == 1 && g.drawables[0].Node == g.root {
			d := g.drawables[0]
			out = append(out, d)
			b.pendingEnvelopeSkins = append(b.pendingEnvelopeSkins, pendingEnvelopeSkin{
				obj:      o,
				drawable: d,
				layer:    layer,
				docPath:  docPath,
			})
			continue
		}
		totalParts := 0
		for _, d := range g.drawables {
			totalParts += len(d.Parts)
		}
		parts := make([]Part, 0, totalParts)
		partNodes := make([]*scene3d.Node, 0, totalParts)
		first := g.drawables[0]
		consolidated := &Drawable{
			Node:            g.root,
			Object:          o.ID,
			Shadow:          first.Shadow,
			Rays:            first.Rays,
			VisibilityRange: first.VisibilityRange,
			ExtraCullMargin: first.ExtraCullMargin,
			SkipOcclusion:   first.SkipOcclusion,
		}
		if len(g.drawables) == 1 {
			consolidated.MeshName = first.MeshName
		}
		for _, d := range g.drawables {
			if len(consolidated.morphRawNames) == 0 && len(d.morphRawNames) > 0 {
				consolidated.morphRawNames = d.morphRawNames
				consolidated.morphWeights = d.morphWeights
				consolidated.morphGen = d.morphGen
			}
			for pi := range d.Parts {
				parts = append(parts, d.Parts[pi])
				partNodes = append(partNodes, d.Node)
			}
			if d.Node != nil && d.Node != g.root {
				d.Node.RemoveAttachment(AttachmentKey)
				d.Node.SetLocalBounds(math3d.AABBEmpty())
			}
		}
		consolidated.Parts = parts
		if g.root != nil {
			g.root.SetAttachment(AttachmentKey, consolidated)
		}
		out = append(out, consolidated)
		b.pendingEnvelopeSkins = append(b.pendingEnvelopeSkins, pendingEnvelopeSkin{
			obj:       o,
			drawable:  consolidated,
			partNodes: partNodes,
			layer:     layer,
			docPath:   docPath,
		})
	}
	b.built.Drawables = append(b.built.Drawables[:startDrawables], out...)
}

// finalizeEnvelopeSkins computes inverse bind matrices, rest world-space geometry, and automatic envelope weights for every object declaring ObjectDoc.Skin once all scene nodes are attached under the caller's parent node.
func (b *builder) finalizeEnvelopeSkins() error {
	if len(b.pendingEnvelopeSkins) == 0 {
		return nil
	}
	for _, ps := range b.pendingEnvelopeSkins {
		skin, err := b.buildEnvelopeSkin(ps)
		if err != nil {
			if ps.docPath != nil {
				err = locateBuildError(err, ps.docPath)
			}
			if ps.layer != "" {
				return &ObjectError{Layer: ps.layer, Object: ps.obj.ID, Err: err}
			}
			return fmt.Errorf("scenemodel: object %q: %w", ps.obj.ID, err)
		}
		ps.drawable.Skin = skin
		skin.SyncNodeBounds(nil)
		b.built.Skins = append(b.built.Skins, skin)
	}
	b.pendingEnvelopeSkins = nil
	return nil
}

func (b *builder) buildEnvelopeSkin(ps pendingEnvelopeSkin) (*Skin, error) {
	spec := ps.obj.Skin
	nJoints := len(spec.Joints)
	joints := make([]*scene3d.Node, nJoints)
	restWorld := make([]math3d.Mat4, nJoints)
	invBind := make([]math3d.Mat4, nJoints)
	jointPos := make([][3]float64, nJoints)

	for i, jid := range spec.Joints {
		jn := b.built.Objects[jid]
		if jn == nil {
			return nil, &objectFieldError{field: "skin", path: []string{"joints", strconv.Itoa(i)}, err: fmt.Errorf("skin joint %q not found", jid)}
		}
		w := jn.WorldMatrix()
		inv, ok := w.Inverse()
		if !ok {
			return nil, &objectFieldError{field: "skin", path: []string{"joints", strconv.Itoa(i)}, err: fmt.Errorf("skin joint %q has a singular rest transform", jid)}
		}
		joints[i] = jn
		restWorld[i] = w
		invBind[i] = inv
		p := w.TransformPoint(math3d.Vec3{})
		jointPos[i] = [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
	}

	// Build one bone segment per joint: from the joint's rest world position to the next listed joint that is its descendant in the scene tree, or a point bone when none is.
	segA := make([][3]float64, nJoints)
	segB := make([][3]float64, nJoints)
	for i := range nJoints {
		segA[i] = jointPos[i]
		segB[i] = jointPos[i]
		for j := i + 1; j < nJoints; j++ {
			if isNodeDescendant(joints[j], joints[i]) {
				segB[i] = jointPos[j]
				break
			}
		}
	}

	// Bake each part into world space at rest pose (using its own glTF node transform when consolidated from a model) and compute the union bounds for auto radius.
	partCount := len(ps.drawable.Parts)
	worldPosParts := make([][]math3d.Vec3, partCount)
	worldNrmParts := make([][]math3d.Vec3, partCount)
	worldTanParts := make([][]math3d.Vec4, partCount)
	indicesParts := make([][]uint32, partCount)
	partWorlds := make([]math3d.Mat4, partCount)
	partNormalMats := make([]math3d.Mat3, partCount)
	partHasNormalMat := make([]bool, partCount)
	partFlipWinding := make([]bool, partCount)
	bindBounds := make([]math3d.AABB, partCount)
	totalBounds := math3d.AABBEmpty()

	for pi := range partCount {
		partNode := ps.drawable.Node
		if pi < len(ps.partNodes) && ps.partNodes[pi] != nil {
			partNode = ps.partNodes[pi]
		}
		partWorld := partNode.WorldMatrix()
		normalMat, hasNormalMat := math3d.NormalMatrix(partWorld)
		flipWinding := partWorld.Mat3().Det() < 0
		partWorlds[pi] = partWorld
		partNormalMats[pi] = normalMat
		partHasNormalMat[pi] = hasNormalMat
		partFlipWinding[pi] = flipWinding

		src := &ps.drawable.Parts[pi].Mesh
		n := len(src.Positions)
		pos := make([]math3d.Vec3, n)
		bounds := math3d.AABBEmpty()
		for v := range n {
			wp := partWorld.TransformPoint(src.Positions[v])
			pos[v] = wp
			bounds = bounds.ExpandPoint(wp)
		}
		var nrm []math3d.Vec3
		if len(src.Normals) == n {
			nrm = make([]math3d.Vec3, n)
			for v := range n {
				var wn math3d.Vec3
				if hasNormalMat {
					wn = normalMat.MulVec3(src.Normals[v])
				} else {
					wn = partWorld.TransformDir(src.Normals[v])
				}
				if wn.LenSq() > 1e-12 {
					wn = wn.Norm()
				}
				nrm[v] = wn
			}
		}
		var tan []math3d.Vec4
		if len(src.Tangents) == n {
			tan = make([]math3d.Vec4, n)
			detSign := float32(1)
			if flipWinding {
				detSign = -1
			}
			for v := range n {
				t := src.Tangents[v]
				wt := partWorld.TransformDir(math3d.Vec3{X: t.X, Y: t.Y, Z: t.Z})
				if len(nrm) == n {
					wt = wt.Sub(nrm[v].Scale(wt.Dot(nrm[v])))
				}
				if wt.LenSq() > 1e-12 {
					wt = wt.Norm()
				}
				tan[v] = math3d.Vec4{X: wt.X, Y: wt.Y, Z: wt.Z, W: t.W * detSign}
			}
		}
		idx := slices.Clone(src.Indices)
		if flipWinding {
			if len(idx) > 0 {
				for k := 0; k+2 < len(idx); k += 3 {
					idx[k+1], idx[k+2] = idx[k+2], idx[k+1]
				}
			} else {
				for k := 0; k+2 < n; k += 3 {
					pos[k+1], pos[k+2] = pos[k+2], pos[k+1]
					if len(nrm) == n {
						nrm[k+1], nrm[k+2] = nrm[k+2], nrm[k+1]
					}
					if len(tan) == n {
						tan[k+1], tan[k+2] = tan[k+2], tan[k+1]
					}
				}
			}
		}
		worldPosParts[pi] = pos
		worldNrmParts[pi] = nrm
		worldTanParts[pi] = tan
		indicesParts[pi] = idx
		bindBounds[pi] = bounds
		totalBounds = totalBounds.Union(bounds)
	}

	radius := spec.Radius
	if radius <= 0 || math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) {
		radius = autoEnvelopeRadius(totalBounds)
	}

	for pi := range partCount {
		part := &ps.drawable.Parts[pi]
		src := &part.Mesh
		uvs := slices.Clone(src.UVs)
		uv2s := slices.Clone(src.UV2s)
		vcols := slices.Clone(part.VertexColors)
		custom := cloneCustom(src.Custom)
		extraUVs := cloneExtraUVs(src.ExtraUVs)
		extraColors := cloneExtraColors(src.ExtraColors)
		if partFlipWinding[pi] && len(src.Indices) == 0 {
			if len(custom) > 0 || len(extraUVs) > 0 || len(extraColors) > 0 {
				corners := make([]uint32, len(worldPosParts[pi]))
				for k := range corners {
					corners[k] = uint32(k)
				}
				for k := 0; k+2 < len(corners); k += 3 {
					corners[k+1], corners[k+2] = corners[k+2], corners[k+1]
				}
				custom = gatherCustom(src.Custom, corners)
				extraUVs = gatherExtraUVs(src.ExtraUVs, corners)
				extraColors = gatherExtraColors(src.ExtraColors, corners)
			}
			if len(uvs) == len(worldPosParts[pi]) {
				for k := 0; k+2 < len(uvs); k += 3 {
					uvs[k+1], uvs[k+2] = uvs[k+2], uvs[k+1]
				}
			}
			if len(uv2s) == len(worldPosParts[pi]) {
				for k := 0; k+2 < len(uv2s); k += 3 {
					uv2s[k+1], uv2s[k+2] = uv2s[k+2], uv2s[k+1]
				}
			}
			if len(vcols) == len(worldPosParts[pi]) {
				for k := 0; k+2 < len(vcols); k += 3 {
					vcols[k+1], vcols[k+2] = vcols[k+2], vcols[k+1]
				}
			}
		}
		vJoints, vWeights := EnvelopeWeights(worldPosParts[pi], segA, segB, float64(radius))
		sm := render3d.SkinnedMesh{
			Positions:  worldPosParts[pi],
			Normals:    worldNrmParts[pi],
			UVs:        uvs,
			Joints:     vJoints,
			Weights:    vWeights,
			Indices:    indicesParts[pi],
			JointCount: nJoints,
		}
		if len(sm.Positions) > 0 {
			if err := sm.Validate(); err != nil {
				return nil, fmt.Errorf("skin mesh part %d: %w", pi, err)
			}
		}
		// Replace the drawable part's mesh with its world-space rest mesh, attach PartSkin, clear LODs (skinned parts never have LODs), and give it a MeshID of its own (replacedMeshID).
		bakedMesh := render3d.Mesh{
			Positions:    worldPosParts[pi],
			Normals:      worldNrmParts[pi],
			UVs:          uvs,
			LinearColors: vcols,
			UV2s:         uv2s,
			ExtraUVs:     extraUVs,
			ExtraColors:  extraColors,
			Indices:      indicesParts[pi],
			Custom:       custom,
			Faces:        src.Faces,
		}
		if len(bakedMesh.Positions) > 0 {
			var err error
			if bakedMesh, _, err = withNormalMapTangents(bakedMesh, &part.Material, worldTanParts[pi]); err != nil {
				return nil, fmt.Errorf("skin mesh part %d tangents: %w", pi, err)
			}
		}
		if part.morph != nil {
			part.morph = bakeMorphMeshWorld(part.morph, partWorlds[pi], partNormalMats[pi], partHasNormalMat[pi], partFlipWinding[pi])
		}
		part.Mesh = bakedMesh
		part.VertexColors = vcols
		part.Skin = &PartSkin{
			Joints:  vJoints,
			Weights: vWeights,
		}
		part.LODs = nil
		part.lodLevels = nil
		part.MeshID = b.replacedMeshID(part.MeshID, part.meshKey)
		part.meshKey = meshKey{}
	}

	return &Skin{
		Name:        ps.obj.ID,
		Object:      ps.obj.ID,
		Node:        ps.drawable.Node,
		Drawable:    ps.drawable,
		Doc:         spec.Clone(),
		Joints:      joints,
		InverseBind: invBind,
		Radius:      radius,
		WorldSpace:  true,
		restWorld:   restWorld,
		bindBounds:  bindBounds,
	}, nil
}

// bakeMorphMeshWorld returns a deep copy of mm baked into world space by partWorld so runtime morph weights evaluate cleanly before world-space envelope skinning.
func bakeMorphMeshWorld(mm *render3d.MorphMesh, partWorld math3d.Mat4, normalMat math3d.Mat3, hasNormalMat, flipWinding bool) *render3d.MorphMesh {
	n := len(mm.Base.Positions)
	basePos := make([]math3d.Vec3, n)
	for v := range n {
		basePos[v] = partWorld.TransformPoint(mm.Base.Positions[v])
	}
	var baseNrm []math3d.Vec3
	if len(mm.Base.Normals) == n {
		baseNrm = make([]math3d.Vec3, n)
		for v := range n {
			var wn math3d.Vec3
			if hasNormalMat {
				wn = normalMat.MulVec3(mm.Base.Normals[v])
			} else {
				wn = partWorld.TransformDir(mm.Base.Normals[v])
			}
			if wn.LenSq() > 1e-12 {
				wn = wn.Norm()
			}
			baseNrm[v] = wn
		}
	}
	// Tangents with deltas go to world space as the part's Mesh tangents do: by partWorld's linear part, orthogonal to the world normal, with the handedness flipped by a mirroring matrix. tanScale undoes, per vertex, the normalization that follows, so a delta moved by the same linear part keeps its size relative to its base tangent.
	var (
		baseTan  []math3d.Vec4
		tanScale []float32
	)
	if hasTangentDeltas(mm) {
		baseTan, tanScale = make([]math3d.Vec4, n), make([]float32, n)
		detSign := float32(1)
		if flipWinding {
			detSign = -1
		}
		for v, t := range mm.Base.Tangents {
			wt := partWorld.TransformDir(math3d.Vec3{X: t.X, Y: t.Y, Z: t.Z})
			if len(baseNrm) == n {
				wt = wt.Sub(baseNrm[v].Scale(wt.Dot(baseNrm[v])))
			}
			tanScale[v] = 1
			if l := wt.Len(); l > 1e-6 {
				wt, tanScale[v] = wt.Scale(1/l), 1/l
			}
			baseTan[v] = math3d.Vec4{X: wt.X, Y: wt.Y, Z: wt.Z, W: t.W * detSign}
		}
	}
	baseUV := slices.Clone(mm.Base.UVs)
	baseUV2 := slices.Clone(mm.Base.UV2s)
	// COLOR_0 deltas add to the base's LinearColors.
	var baseCol []math3d.Vec4
	if hasColorDeltas(mm, 0) {
		baseCol = slices.Clone(mm.Base.LinearColors)
	}
	baseIdx := slices.Clone(mm.Base.Indices)
	if flipWinding {
		if len(baseIdx) > 0 {
			for k := 0; k+2 < len(baseIdx); k += 3 {
				baseIdx[k+1], baseIdx[k+2] = baseIdx[k+2], baseIdx[k+1]
			}
		} else {
			for k := 0; k+2 < n; k += 3 {
				basePos[k+1], basePos[k+2] = basePos[k+2], basePos[k+1]
				if len(baseNrm) == n {
					baseNrm[k+1], baseNrm[k+2] = baseNrm[k+2], baseNrm[k+1]
				}
				if len(baseTan) == n {
					baseTan[k+1], baseTan[k+2] = baseTan[k+2], baseTan[k+1]
				}
				if len(baseUV) == n {
					baseUV[k+1], baseUV[k+2] = baseUV[k+2], baseUV[k+1]
				}
				if len(baseUV2) == n {
					baseUV2[k+1], baseUV2[k+2] = baseUV2[k+2], baseUV2[k+1]
				}
				if len(baseCol) == n {
					baseCol[k+1], baseCol[k+2] = baseCol[k+2], baseCol[k+1]
				}
			}
		}
	}
	targets := make([]render3d.MorphTarget, len(mm.Targets))
	for ti, srcT := range mm.Targets {
		var tPos, tNrm, tTan []math3d.Vec3
		if len(srcT.Positions) == n {
			tPos = make([]math3d.Vec3, n)
			for v := range n {
				tPos[v] = partWorld.TransformDir(srcT.Positions[v])
			}
			if flipWinding && len(mm.Base.Indices) == 0 {
				for k := 0; k+2 < n; k += 3 {
					tPos[k+1], tPos[k+2] = tPos[k+2], tPos[k+1]
				}
			}
		}
		if len(srcT.Normals) == n {
			tNrm = make([]math3d.Vec3, n)
			for v := range n {
				if hasNormalMat {
					tNrm[v] = normalMat.MulVec3(srcT.Normals[v])
				} else {
					tNrm[v] = partWorld.TransformDir(srcT.Normals[v])
				}
			}
			if flipWinding && len(mm.Base.Indices) == 0 {
				for k := 0; k+2 < n; k += 3 {
					tNrm[k+1], tNrm[k+2] = tNrm[k+2], tNrm[k+1]
				}
			}
		}
		if len(srcT.Tangents) == n {
			tTan = make([]math3d.Vec3, n)
			for v := range n {
				tTan[v] = partWorld.TransformDir(srcT.Tangents[v])
				if tanScale != nil {
					tTan[v] = tTan[v].Scale(tanScale[v])
				}
			}
			if flipWinding && len(mm.Base.Indices) == 0 {
				for k := 0; k+2 < n; k += 3 {
					tTan[k+1], tTan[k+2] = tTan[k+2], tTan[k+1]
				}
			}
		}
		// UV and color deltas do not depend on space; only the corners of a reversed triangle swap, as the base's do.
		targets[ti] = render3d.MorphTarget{Positions: tPos, Normals: tNrm, Tangents: tTan, TexCoords: cloneSets(srcT.TexCoords), Colors: cloneSets(srcT.Colors)}
		if flipWinding && len(mm.Base.Indices) == 0 {
			for _, set := range targets[ti].TexCoords {
				for k := 0; k+2 < len(set); k += 3 {
					set[k+1], set[k+2] = set[k+2], set[k+1]
				}
			}
			for _, set := range targets[ti].Colors {
				for k := 0; k+2 < len(set); k += 3 {
					set[k+1], set[k+2] = set[k+2], set[k+1]
				}
			}
		}
	}
	return &render3d.MorphMesh{
		Base: render3d.Mesh{
			Positions:    basePos,
			Normals:      baseNrm,
			Tangents:     baseTan,
			UVs:          baseUV,
			UV2s:         baseUV2,
			LinearColors: baseCol,
			Indices:      baseIdx,
		},
		Targets: targets,
		Weights: slices.Clone(mm.Weights),
	}
}

// isNodeDescendant reports whether child is a strict descendant of ancestor in the scene3d node hierarchy.
func isNodeDescendant(child, ancestor *scene3d.Node) bool {
	if child == nil || ancestor == nil || child == ancestor {
		return false
	}
	for p := child.Parent(); p != nil; p = p.Parent() {
		if p == ancestor {
			return true
		}
	}
	return false
}

// autoEnvelopeRadius chooses a deterministic envelope falloff radius in meters from the mesh's rest world bounds. It scales with 15% of the bounding-box diagonal for slender limbs and at least 60% of the median axis extent so stout shapes still lie within the smooth envelope.
func autoEnvelopeRadius(bounds math3d.AABB) float32 {
	if bounds.Empty() {
		return 1e-4
	}
	sz := bounds.Size()
	diag := sz.Len()
	mid := median3(sz.X, sz.Y, sz.Z)
	r := max(0.15*diag, 0.6*mid)
	if math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) || r < 1e-4 {
		return 1e-4
	}
	return r
}

func median3(a, b, c float32) float32 {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b = c
	}
	if a > b {
		return a
	}
	return b
}

// EnvelopeWeights computes up to 4 normalized deterministic envelope skinning weights per vertex from the bone segments [segA[j], segB[j]] and falloff radius, matching the automatic weighting used by scene envelope skins.
//
// For each vertex, distances to every bone segment are evaluated (zero-length segments act as point bones). When radius is finite and positive, bones strictly closer than radius contribute smooth cubic Hermite weights (1-t)^2*(1+2t) where t = d / radius. When radius is non-positive or non-finite, or when no bone produces a usable in-radius weight (farther than radius or underflowing near the boundary), weights fall back to inverse-square distance 1/(d^2+1e-12), scaled in float64 before narrowing to float32 so no vertex is left unweighted. If no finite positive weight is produced, the vertex is rigidly weighted to its nearest joint (or joint 0). Up to 4 largest weights are kept in descending order (ties break on ascending joint index) and normalized with [render3d.NormalizeSkinWeights].
//
// If segA and segB have different lengths, only the first min(len(segA), len(segB)) segments are used (capped at 65536 joints to fit uint16 indices). When positions or the bone list is empty, zero-valued slices of length len(positions) are returned.
func EnvelopeWeights(positions []math3d.Vec3, segA, segB [][3]float64, radius float64) ([][4]uint16, []math3d.Vec4) {
	nVerts := len(positions)
	nJoints := min(len(segA), len(segB), math.MaxUint16+1)
	vJoints := make([][4]uint16, nVerts)
	vWeights := make([]math3d.Vec4, nVerts)
	if nVerts == 0 || nJoints == 0 {
		return vJoints, vWeights
	}
	dists := make([]float64, nJoints)
	validRadius := !math.IsNaN(radius) && !math.IsInf(radius, 0) && radius > 0

	for vi, vp := range positions {
		p := [3]float64{float64(vp.X), float64(vp.Y), float64(vp.Z)}
		var topIdx [4]uint16
		var topW [4]float64

		for j := range nJoints {
			d := pointToSegmentDist(p, segA[j], segB[j])
			dists[j] = d
			if validRadius && d < radius {
				t := d / radius
				w := (1 - t) * (1 - t) * (1 + 2*t)
				if w > 0 {
					insertTop4(&topIdx, &topW, uint16(j), w)
				}
			}
		}

		if topW[0] <= 1e-30 {
			topIdx = [4]uint16{}
			topW = [4]float64{}
			for j := range nJoints {
				d := dists[j]
				if math.IsNaN(d) || math.IsInf(d, 0) {
					continue
				}
				w := 1.0 / (d*d + 1e-12)
				if w > 0 && !math.IsNaN(w) && !math.IsInf(w, 0) {
					insertTop4(&topIdx, &topW, uint16(j), w)
				}
			}
		}

		if topW[0] <= 0 || math.IsNaN(topW[0]) || math.IsInf(topW[0], 0) {
			bestJ := uint16(0)
			bestD := math.Inf(1)
			for j := range nJoints {
				d := dists[j]
				if d < bestD {
					bestD = d
					bestJ = uint16(j)
				}
			}
			vJoints[vi] = [4]uint16{bestJ, 0, 0, 0}
			vWeights[vi] = math3d.Vec4{X: 1}
			continue
		}

		// Scale in float64 before narrowing to float32 so small positive fallback weights never underflow to zero before NormalizeSkinWeights.
		scale := 1.0 / topW[0]
		vJoints[vi] = topIdx
		vWeights[vi] = render3d.NormalizeSkinWeights(math3d.Vec4{
			X: float32(topW[0] * scale),
			Y: float32(topW[1] * scale),
			Z: float32(topW[2] * scale),
			W: float32(topW[3] * scale),
		})
	}
	return vJoints, vWeights
}

// insertTop4 maintains the 4 largest positive weights in descending order; because joints are scanned in ascending index order, strict > preserves earlier joint indices on ties.
func insertTop4(idx *[4]uint16, w *[4]float64, joint uint16, weight float64) {
	if weight <= w[3] {
		return
	}
	pos := 3
	for pos > 0 && weight > w[pos-1] {
		idx[pos] = idx[pos-1]
		w[pos] = w[pos-1]
		pos--
	}
	idx[pos] = joint
	w[pos] = weight
}

func pointToSegmentDist(p, a, b [3]float64) float64 {
	ab0, ab1, ab2 := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	ap0, ap1, ap2 := p[0]-a[0], p[1]-a[1], p[2]-a[2]
	abLenSq := ab0*ab0 + ab1*ab1 + ab2*ab2
	if abLenSq <= 1e-24 {
		return math.Sqrt(ap0*ap0 + ap1*ap1 + ap2*ap2)
	}
	t := (ap0*ab0 + ap1*ab1 + ap2*ab2) / abLenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	dx := ap0 - t*ab0
	dy := ap1 - t*ab1
	dz := ap2 - t*ab2
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}
