package scenemodel

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/game/internal/glb"
	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ExportOptions configures [ExportGLB].
type ExportOptions struct {
	// IncludeHidden includes nodes whose EffectiveVisible() or EffectiveEnabled() is false (including hidden layers). When false (the default), hidden and disabled subtrees are skipped, matching Built.AppendDrawItems.
	IncludeHidden bool
	// Flatten bakes each exported drawable node's world transform into a single-level list of glTF scene root nodes instead of preserving the scene3d parent-child hierarchy. Returns an error wrapping scene3d.ErrNotDecomposable if an exported node has a sheared world matrix that cannot be represented as glTF TRS.
	Flatten bool
	// Report, when non-nil, is populated with counts of exported entities and a deterministic list of textures, material maps, and scene features that ExportGLB intentionally did not export.
	Report *ExportReport
}

// ExportReport summarizes what [ExportGLB] wrote and what it intentionally left out.
type ExportReport struct {
	// Nodes, Meshes, Materials, and Textures count the entities written to the GLB.
	Nodes     int
	Meshes    int
	Materials int
	Textures  int
	// Skipped lists textures, material maps, LODs, lightmaps, and out-of-scope scene objects (such as cameras, lights, and terrains) that were not written into the GLB, in deterministic order.
	Skipped []ExportSkipped
}

// ExportSkipped records one texture, material map, or scene feature that [ExportGLB] did not write into the GLB.
type ExportSkipped struct {
	// Kind identifies the category of omitted data, such as "ktx2_texture", "normal_texture", "metallic_roughness_texture", "roughness_texture", "occlusion_texture", "emissive_texture", "shader_material", "uv_transform", "lod", "lightmap", "camera", "light", "terrain", "decal", "fog_volume", "particles3d", "reflection_probe", or "light_probe_grid".
	Kind string
	// Target names the affected material or scene object.
	Target string
	// Detail gives extra context such as the texture name, shader path, or reason.
	Detail string
}

// ExportGLB writes the built scene b to w as a deterministic binary glTF 2.0 (.glb) document using each scene3d node's current live transform, so calling ExportGLB after cutscene.TimelinePlayer.Seek exports the posed scene.
//
// Each visible, enabled node with geometry (and any ancestor needed to hold its transform) is exported in document order with its local translation, rotation, and scale (or baked world transform when opts.Flatten is true). Geometry parts sharing a MeshID share binary vertex and index accessors, and drawables with the same parts and materials share one glTF mesh. Only LOD level 0 is written.
//
// Materials carry baseColorFactor, metallicFactor, roughnessFactor, emissiveFactor (using KHR_materials_emissive_strength when any channel exceeds 1), alphaMode, alphaCutoff (for AlphaMask), and doubleSided. A BaseColorTexture with a decoded Image is embedded as PNG with its glTF sampler and optional KHR_texture_transform for Material.UVTransform. KTX2-only textures, other material maps (normal, metallic-roughness, occlusion, emissive), custom shader materials, coarser LODs, lightmaps, and non-mesh scene objects (cameras, lights, terrains, decals, fog volumes, 3D particle emitters, and probes) are omitted and recorded in opts.Report.Skipped when opts.Report is non-nil.
func ExportGLB(b *Built, w io.Writer, opts ExportOptions) error {
	if b == nil {
		return errors.New("scenemodel: nil Built")
	}
	if w == nil {
		return errors.New("scenemodel: nil writer")
	}
	if opts.Report != nil {
		*opts.Report = ExportReport{}
	}

	exp := newGLBExporter(b, opts)
	if err := exp.build(); err != nil {
		return err
	}
	if err := exp.write(w); err != nil {
		return err
	}
	if opts.Report != nil {
		*opts.Report = exp.report
	}
	return nil
}

type exportGLTFAsset struct {
	Version   string `json:"version"`
	Generator string `json:"generator"`
}

type exportGLTFBuffer struct {
	ByteLength int `json:"byteLength"`
}

type exportGLTFBufferView struct {
	Buffer     int `json:"buffer"`
	ByteOffset int `json:"byteOffset"`
	ByteLength int `json:"byteLength"`
	Target     int `json:"target,omitempty"`
}

type exportGLTFAccessor struct {
	BufferView    int       `json:"bufferView"`
	ComponentType int       `json:"componentType"`
	Count         int       `json:"count"`
	Type          string    `json:"type"`
	Min           []float32 `json:"min,omitempty"`
	Max           []float32 `json:"max,omitempty"`
}

type exportGLTFSampler struct {
	MagFilter int `json:"magFilter,omitempty"`
	MinFilter int `json:"minFilter,omitempty"`
	WrapS     int `json:"wrapS,omitempty"`
	WrapT     int `json:"wrapT,omitempty"`
}

type exportGLTFImage struct {
	Name       string `json:"name,omitempty"`
	BufferView int    `json:"bufferView"`
	MimeType   string `json:"mimeType"`
}

type exportGLTFTexture struct {
	Sampler int `json:"sampler"`
	Source  int `json:"source"`
}

type exportGLTFTextureTransform struct {
	Offset *[2]float32 `json:"offset,omitempty"`
	Scale  *[2]float32 `json:"scale,omitempty"`
}

type exportGLTFTextureInfo struct {
	Index      int            `json:"index"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

type exportGLTFPBR struct {
	BaseColorFactor  [4]float32             `json:"baseColorFactor"`
	BaseColorTexture *exportGLTFTextureInfo `json:"baseColorTexture,omitempty"`
	MetallicFactor   float32                `json:"metallicFactor"`
	RoughnessFactor  float32                `json:"roughnessFactor"`
}

type exportGLTFEmissiveStrength struct {
	EmissiveStrength float32 `json:"emissiveStrength"`
}

type exportGLTFMaterial struct {
	Name                 string         `json:"name,omitempty"`
	PBRMetallicRoughness exportGLTFPBR  `json:"pbrMetallicRoughness"`
	EmissiveFactor       *[3]float32    `json:"emissiveFactor,omitempty"`
	AlphaMode            string         `json:"alphaMode,omitempty"`
	AlphaCutoff          *float32       `json:"alphaCutoff,omitempty"`
	DoubleSided          bool           `json:"doubleSided,omitempty"`
	Extensions           map[string]any `json:"extensions,omitempty"`
}

type exportGLTFPrimitive struct {
	Attributes map[string]int `json:"attributes"`
	Indices    *int           `json:"indices,omitempty"`
	Material   int            `json:"material"`
	Mode       int            `json:"mode"`
}

type exportGLTFMesh struct {
	Name       string                `json:"name,omitempty"`
	Primitives []exportGLTFPrimitive `json:"primitives"`
}

type exportGLTFNode struct {
	Name        string      `json:"name,omitempty"`
	Children    []int       `json:"children,omitempty"`
	Mesh        *int        `json:"mesh,omitempty"`
	Translation *[3]float32 `json:"translation,omitempty"`
	Rotation    *[4]float32 `json:"rotation,omitempty"`
	Scale       *[3]float32 `json:"scale,omitempty"`
}

type exportGLTFScene struct {
	Name  string `json:"name,omitempty"`
	Nodes []int  `json:"nodes,omitempty"`
}

type exportGLTFRoot struct {
	Asset          exportGLTFAsset        `json:"asset"`
	ExtensionsUsed []string               `json:"extensionsUsed,omitempty"`
	Scene          int                    `json:"scene"`
	Scenes         []exportGLTFScene      `json:"scenes"`
	Nodes          []exportGLTFNode       `json:"nodes,omitempty"`
	Meshes         []exportGLTFMesh       `json:"meshes,omitempty"`
	Materials      []exportGLTFMaterial   `json:"materials,omitempty"`
	Textures       []exportGLTFTexture    `json:"textures,omitempty"`
	Samplers       []exportGLTFSampler    `json:"samplers,omitempty"`
	Images         []exportGLTFImage      `json:"images,omitempty"`
	Accessors      []exportGLTFAccessor   `json:"accessors,omitempty"`
	BufferViews    []exportGLTFBufferView `json:"bufferViews,omitempty"`
	Buffers        []exportGLTFBuffer     `json:"buffers,omitempty"`
}

type exportGeomKey struct {
	meshID    uint32
	hasColor0 bool
	colorHash [32]byte
}

type exportGeomAccessors struct {
	attrs   map[string]int
	indices *int
}

type exportSamplerKey struct {
	magFilter int
	minFilter int
	wrapS     int
	wrapT     int
}

type exportTexKey struct {
	imageIdx   int
	samplerIdx int
}

type glbExporter struct {
	built *Built
	opts  ExportOptions

	drawableByNode map[*scene3d.Node]*Drawable

	bin         bytes.Buffer
	bufferViews []exportGLTFBufferView
	accessors   []exportGLTFAccessor
	samplers    []exportGLTFSampler
	images      []exportGLTFImage
	textures    []exportGLTFTexture
	materials   []exportGLTFMaterial
	meshes      []exportGLTFMesh
	nodes       []exportGLTFNode
	rootNodes   []int
	extUsed     map[string]bool

	geomCache    map[exportGeomKey]exportGeomAccessors
	meshCache    map[string]int
	matCache     map[uint32]int
	imgPtrCache  map[*Texture]int
	imgHashCache map[[32]byte]int
	samplerCache map[exportSamplerKey]int
	texCache     map[exportTexKey]int

	report ExportReport
}

func newGLBExporter(b *Built, opts ExportOptions) *glbExporter {
	drawableByNode := make(map[*scene3d.Node]*Drawable, len(b.Drawables))
	for _, d := range b.Drawables {
		if d != nil && d.Node != nil {
			drawableByNode[d.Node] = d
		}
	}
	return &glbExporter{
		built:          b,
		opts:           opts,
		drawableByNode: drawableByNode,
		extUsed:        make(map[string]bool),
		geomCache:      make(map[exportGeomKey]exportGeomAccessors),
		meshCache:      make(map[string]int),
		matCache:       make(map[uint32]int),
		imgPtrCache:    make(map[*Texture]int),
		imgHashCache:   make(map[[32]byte]int),
		samplerCache:   make(map[exportSamplerKey]int),
		texCache:       make(map[exportTexKey]int),
	}
}

func (e *glbExporter) build() error {
	roots := e.orderedExportRoots()
	if e.opts.Flatten {
		for _, r := range roots {
			if err := e.visitFlattened(r); err != nil {
				return err
			}
		}
	} else {
		for _, r := range roots {
			idx, ok, err := e.visitHierarchical(r)
			if err != nil {
				return err
			}
			if ok {
				e.rootNodes = append(e.rootNodes, idx)
			}
		}
	}

	e.recordSkippedSceneObjects()
	e.align4()
	e.report.Nodes = len(e.nodes)
	e.report.Meshes = len(e.meshes)
	e.report.Materials = len(e.materials)
	e.report.Textures = len(e.textures)
	return nil
}

func (e *glbExporter) write(w io.Writer) error {
	var extUsed []string
	if len(e.extUsed) > 0 {
		extUsed = slices.Sorted(maps.Keys(e.extUsed))
	}
	root := exportGLTFRoot{
		Asset: exportGLTFAsset{
			Version:   "2.0",
			Generator: "nsgo-dev/game scenemodel",
		},
		ExtensionsUsed: extUsed,
		Scene:          0,
		Scenes: []exportGLTFScene{{
			Name:  "Scene",
			Nodes: e.rootNodes,
		}},
		Nodes:       e.nodes,
		Meshes:      e.meshes,
		Materials:   e.materials,
		Textures:    e.textures,
		Samplers:    e.samplers,
		Images:      e.images,
		Accessors:   e.accessors,
		BufferViews: e.bufferViews,
	}
	if e.bin.Len() > 0 {
		root.Buffers = []exportGLTFBuffer{{ByteLength: e.bin.Len()}}
	}
	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return fmt.Errorf("scenemodel: encode GLB JSON: %w", err)
	}
	if err := glb.Write(w, jsonBytes, e.bin.Bytes()); err != nil {
		return fmt.Errorf("scenemodel: write GLB: %w", err)
	}
	return nil
}

// orderedExportRoots returns the top-level scene3d nodes belonging to Built in
// deterministic document order.
func (e *glbExporter) orderedExportRoots() []*scene3d.Node {
	if len(e.built.Layers) > 0 {
		layers := orderedMapNodes(e.built.Layers)
		var roots []*scene3d.Node
		for _, ln := range layers {
			if !e.nodeIncluded(ln) {
				continue
			}
			if e.drawableByNode[ln] == nil && isIdentityTransform(ln.Local) {
				roots = append(roots, ln.Children()...)
			} else {
				roots = append(roots, ln)
			}
		}
		return roots
	}
	if len(e.built.Objects) > 0 {
		inObjects := make(map[*scene3d.Node]bool, len(e.built.Objects))
		for _, n := range e.built.Objects {
			if n != nil {
				inObjects[n] = true
			}
		}
		topObjects := make(map[string]*scene3d.Node)
		for id, n := range e.built.Objects {
			if n != nil && !hasAncestorIn(n, inObjects) {
				topObjects[id] = n
			}
		}
		return orderedMapNodes(topObjects)
	}
	inDrawables := make(map[*scene3d.Node]bool, len(e.built.Drawables))
	for _, d := range e.built.Drawables {
		if d != nil && d.Node != nil {
			inDrawables[d.Node] = true
		}
	}
	seen := make(map[*scene3d.Node]bool, len(e.built.Drawables))
	var roots []*scene3d.Node
	for _, d := range e.built.Drawables {
		if d != nil && d.Node != nil && !seen[d.Node] && !hasAncestorIn(d.Node, inDrawables) {
			seen[d.Node] = true
			roots = append(roots, d.Node)
		}
	}
	return roots
}

func hasAncestorIn(n *scene3d.Node, set map[*scene3d.Node]bool) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if set[p] {
			return true
		}
	}
	return false
}

// orderedMapNodes recovers sibling document order for nodes stored in a map by
// walking their parent's Children() slice, falling back to sorted map key order
// for detached nodes so the output is always deterministic.
func orderedMapNodes(m map[string]*scene3d.Node) []*scene3d.Node {
	names := slices.Sorted(maps.Keys(m))
	inMap := make(map[*scene3d.Node]bool, len(m))
	for _, name := range names {
		if n := m[name]; n != nil {
			inMap[n] = true
		}
	}
	seen := make(map[*scene3d.Node]bool, len(m))
	out := make([]*scene3d.Node, 0, len(m))
	for _, name := range names {
		n := m[name]
		if n == nil || seen[n] {
			continue
		}
		if p := n.Parent(); p != nil {
			for _, c := range p.Children() {
				if inMap[c] && !seen[c] {
					seen[c] = true
					out = append(out, c)
				}
			}
		}
	}
	for _, name := range names {
		n := m[name]
		if n != nil && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func (e *glbExporter) nodeIncluded(n *scene3d.Node) bool {
	if n == nil {
		return false
	}
	if e.opts.IncludeHidden {
		return true
	}
	return n.EffectiveVisible() && n.EffectiveEnabled()
}

func (e *glbExporter) subtreeHasDrawable(n *scene3d.Node) bool {
	if !e.nodeIncluded(n) {
		return false
	}
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		return true
	}
	for _, c := range n.Children() {
		if e.subtreeHasDrawable(c) {
			return true
		}
	}
	return false
}

func (e *glbExporter) visitHierarchical(n *scene3d.Node) (int, bool, error) {
	if !e.subtreeHasDrawable(n) {
		return -1, false, nil
	}
	gn, err := makeGLTFNode(n.Name, n.Local)
	if err != nil {
		return -1, false, err
	}
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		meshIdx, err := e.exportDrawableMesh(d)
		if err != nil {
			return -1, false, err
		}
		gn.Mesh = &meshIdx
	}

	// Reserve this node's index in pre-order (document order) before visiting children.
	idx := len(e.nodes)
	e.nodes = append(e.nodes, gn)

	var childIndices []int
	for _, c := range n.Children() {
		ci, ok, err := e.visitHierarchical(c)
		if err != nil {
			return -1, false, err
		}
		if ok {
			childIndices = append(childIndices, ci)
		}
	}
	if len(childIndices) > 0 {
		e.nodes[idx].Children = childIndices
	}
	return idx, true, nil
}

func (e *glbExporter) visitFlattened(n *scene3d.Node) error {
	if !e.nodeIncluded(n) {
		return nil
	}
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		world, err := flattenedWorldTransform(n)
		if err != nil {
			return err
		}
		gn, err := makeGLTFNode(n.Name, world)
		if err != nil {
			return err
		}
		meshIdx, err := e.exportDrawableMesh(d)
		if err != nil {
			return err
		}
		gn.Mesh = &meshIdx
		idx := len(e.nodes)
		e.nodes = append(e.nodes, gn)
		e.rootNodes = append(e.rootNodes, idx)
	}
	for _, c := range n.Children() {
		if err := e.visitFlattened(c); err != nil {
			return err
		}
	}
	return nil
}

func flattenedWorldTransform(n *scene3d.Node) (math3d.Transform, error) {
	wm := n.WorldMatrix()
	for i, v := range wm {
		if !isFinite(v) {
			return math3d.Transform{}, fmt.Errorf("scenemodel: node %q world matrix element %d is not finite", n.Name, i)
		}
	}
	if pos, rot, scale, ok := wm.Decompose(); ok {
		return math3d.Transform{Pos: pos, Rot: rot, Scale: scale}, nil
	}
	// A node with a zero scale axis fails Decompose because the matrix is
	// singular, even without shear. Keep its composed TRS when it matches wm.
	wt := n.WorldTransform()
	if wt.ToMat4().ApproxEqual(wm, 1e-4) {
		return wt, nil
	}
	return math3d.Transform{}, fmt.Errorf("scenemodel: node %q cannot be flattened: %w", n.Name, scene3d.ErrNotDecomposable)
}

func makeGLTFNode(name string, t math3d.Transform) (exportGLTFNode, error) {
	if err := validateFiniteVec3(t.Pos, "position"); err != nil {
		return exportGLTFNode{}, fmt.Errorf("scenemodel: node %q %w", name, err)
	}
	if err := validateFiniteVec3(t.Scale, "scale"); err != nil {
		return exportGLTFNode{}, fmt.Errorf("scenemodel: node %q %w", name, err)
	}
	if !isFinite(t.Rot.X) || !isFinite(t.Rot.Y) || !isFinite(t.Rot.Z) || !isFinite(t.Rot.W) {
		return exportGLTFNode{}, fmt.Errorf("scenemodel: node %q rotation is not finite", name)
	}

	rot := normalizeExportQuat(t.Rot)

	pos := [3]float32{cleanFloat32(t.Pos.X), cleanFloat32(t.Pos.Y), cleanFloat32(t.Pos.Z)}
	q := [4]float32{cleanFloat32(rot.X), cleanFloat32(rot.Y), cleanFloat32(rot.Z), cleanFloat32(rot.W)}
	scale := [3]float32{cleanFloat32(t.Scale.X), cleanFloat32(t.Scale.Y), cleanFloat32(t.Scale.Z)}

	node := exportGLTFNode{Name: name}
	if pos != [3]float32{0, 0, 0} {
		node.Translation = &pos
	}
	if q != [4]float32{0, 0, 0, 1} {
		node.Rotation = &q
	}
	if scale != [3]float32{1, 1, 1} {
		node.Scale = &scale
	}
	return node, nil
}

func (e *glbExporter) exportDrawableMesh(d *Drawable) (int, error) {
	var sig strings.Builder
	prims := make([]exportGLTFPrimitive, 0, len(d.Parts))
	for pi := range d.Parts {
		p := &d.Parts[pi]
		if len(p.LODs) > 1 {
			e.addSkip("lod", d.Object, fmt.Sprintf("%d coarser LOD level(s) omitted", len(p.LODs)-1))
		}
		if p.Lightmap != nil {
			detail := "baked lightmap"
			if p.Lightmap.Texture != nil && p.Lightmap.Texture.Name != "" {
				detail = p.Lightmap.Texture.Name
			}
			e.addSkip("lightmap", d.Object, detail)
		}

		matIdx, err := e.exportMaterial(p)
		if err != nil {
			return -1, fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
		}
		geomKey, acc, err := e.exportPartGeometry(p)
		if err != nil {
			return -1, fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
		}

		if pi > 0 {
			sig.WriteByte(';')
		}
		sig.WriteString(strconv.FormatUint(uint64(geomKey.meshID), 10))
		sig.WriteByte(':')
		sig.WriteString(strconv.Itoa(matIdx))
		if geomKey.hasColor0 {
			sig.WriteByte(':')
			sig.WriteString(hex.EncodeToString(geomKey.colorHash[:]))
		}

		attrs := make(map[string]int, len(acc.attrs))
		maps.Copy(attrs, acc.attrs)
		prims = append(prims, exportGLTFPrimitive{
			Attributes: attrs,
			Indices:    acc.indices,
			Material:   matIdx,
			Mode:       int(gltf.ModeTriangles),
		})
	}

	key := sig.String()
	if idx, ok := e.meshCache[key]; ok {
		return idx, nil
	}
	meshIdx := len(e.meshes)
	name := ""
	if d.Node != nil {
		name = d.Node.Name
	}
	if name == "" {
		name = d.Object
	}
	if name == "" {
		name = fmt.Sprintf("mesh_%d", meshIdx)
	}
	e.meshes = append(e.meshes, exportGLTFMesh{
		Name:       name,
		Primitives: prims,
	})
	e.meshCache[key] = meshIdx
	return meshIdx, nil
}

func (e *glbExporter) exportPartGeometry(p *Part) (exportGeomKey, exportGeomAccessors, error) {
	m := p.Mesh
	if err := m.Validate(); err != nil {
		return exportGeomKey{}, exportGeomAccessors{}, err
	}
	colors, err := partColor0(p)
	if err != nil {
		return exportGeomKey{}, exportGeomAccessors{}, err
	}
	key := exportGeomKey{
		meshID:    p.MeshID,
		hasColor0: len(colors) > 0,
	}
	if key.hasColor0 {
		key.colorHash = hashVec4Slice(colors)
	}
	if acc, ok := e.geomCache[key]; ok {
		return key, acc, nil
	}

	n := len(m.Positions)
	posBuf := make([]byte, n*12)
	minP := [3]float32{cleanFloat32(m.Positions[0].X), cleanFloat32(m.Positions[0].Y), cleanFloat32(m.Positions[0].Z)}
	maxP := minP
	for i, pt := range m.Positions {
		x, y, z := cleanFloat32(pt.X), cleanFloat32(pt.Y), cleanFloat32(pt.Z)
		if x < minP[0] {
			minP[0] = x
		}
		if y < minP[1] {
			minP[1] = y
		}
		if z < minP[2] {
			minP[2] = z
		}
		if x > maxP[0] {
			maxP[0] = x
		}
		if y > maxP[1] {
			maxP[1] = y
		}
		if z > maxP[2] {
			maxP[2] = z
		}
		binary.LittleEndian.PutUint32(posBuf[i*12+0:], math.Float32bits(x))
		binary.LittleEndian.PutUint32(posBuf[i*12+4:], math.Float32bits(y))
		binary.LittleEndian.PutUint32(posBuf[i*12+8:], math.Float32bits(z))
	}
	posBV := e.addBufferView(posBuf, 34962) // ARRAY_BUFFER
	posAcc := e.addAccessor(exportGLTFAccessor{
		BufferView:    posBV,
		ComponentType: int(gltf.ComponentFloat),
		Count:         n,
		Type:          string(gltf.AccessorVec3),
		Min:           []float32{minP[0], minP[1], minP[2]},
		Max:           []float32{maxP[0], maxP[1], maxP[2]},
	})

	attrs := map[string]int{"POSITION": posAcc}

	if len(m.Normals) == n {
		nrmBuf := make([]byte, n*12)
		for i, nrm := range m.Normals {
			nrm = normalizeExportVec3(nrm, math3d.Vec3{Y: 1})
			binary.LittleEndian.PutUint32(nrmBuf[i*12+0:], math.Float32bits(cleanFloat32(nrm.X)))
			binary.LittleEndian.PutUint32(nrmBuf[i*12+4:], math.Float32bits(cleanFloat32(nrm.Y)))
			binary.LittleEndian.PutUint32(nrmBuf[i*12+8:], math.Float32bits(cleanFloat32(nrm.Z)))
		}
		nrmBV := e.addBufferView(nrmBuf, 34962)
		attrs["NORMAL"] = e.addAccessor(exportGLTFAccessor{
			BufferView:    nrmBV,
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec3),
		})
	}

	if len(m.UVs) == n {
		uvBuf := make([]byte, n*8)
		for i, uv := range m.UVs {
			binary.LittleEndian.PutUint32(uvBuf[i*8+0:], math.Float32bits(cleanFloat32(uv.X)))
			binary.LittleEndian.PutUint32(uvBuf[i*8+4:], math.Float32bits(cleanFloat32(uv.Y)))
		}
		uvBV := e.addBufferView(uvBuf, 34962)
		attrs["TEXCOORD_0"] = e.addAccessor(exportGLTFAccessor{
			BufferView:    uvBV,
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec2),
		})
	}

	if len(m.Tangents) == n {
		tanBuf := make([]byte, n*16)
		for i, t := range m.Tangents {
			v := normalizeExportVec3(math3d.Vec3{X: t.X, Y: t.Y, Z: t.Z}, math3d.Vec3{X: 1})
			w := float32(1)
			if t.W < 0 {
				w = -1
			}
			binary.LittleEndian.PutUint32(tanBuf[i*16+0:], math.Float32bits(cleanFloat32(v.X)))
			binary.LittleEndian.PutUint32(tanBuf[i*16+4:], math.Float32bits(cleanFloat32(v.Y)))
			binary.LittleEndian.PutUint32(tanBuf[i*16+8:], math.Float32bits(cleanFloat32(v.Z)))
			binary.LittleEndian.PutUint32(tanBuf[i*16+12:], math.Float32bits(w))
		}
		tanBV := e.addBufferView(tanBuf, 34962)
		attrs["TANGENT"] = e.addAccessor(exportGLTFAccessor{
			BufferView:    tanBV,
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		})
	}

	if len(colors) == n {
		colBuf := make([]byte, n*16)
		for i, c := range colors {
			binary.LittleEndian.PutUint32(colBuf[i*16+0:], math.Float32bits(cleanFloat32(c.X)))
			binary.LittleEndian.PutUint32(colBuf[i*16+4:], math.Float32bits(cleanFloat32(c.Y)))
			binary.LittleEndian.PutUint32(colBuf[i*16+8:], math.Float32bits(cleanFloat32(c.Z)))
			binary.LittleEndian.PutUint32(colBuf[i*16+12:], math.Float32bits(cleanFloat32(c.W)))
		}
		colBV := e.addBufferView(colBuf, 34962)
		attrs["COLOR_0"] = e.addAccessor(exportGLTFAccessor{
			BufferView:    colBV,
			ComponentType: int(gltf.ComponentFloat),
			Count:         n,
			Type:          string(gltf.AccessorVec4),
		})
	}

	var idxAccPtr *int
	if len(m.Indices) > 0 {
		var idxBuf []byte
		idxCompType := int(gltf.ComponentUnsignedInt)
		// Keep index 0xFFFF unused per glTF 2.0 / WebGL 2 primitive restart rule.
		if n <= math.MaxUint16 {
			idxCompType = int(gltf.ComponentUnsignedShort)
			idxBuf = make([]byte, len(m.Indices)*2)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint16(idxBuf[i*2:], uint16(idx))
			}
		} else {
			idxBuf = make([]byte, len(m.Indices)*4)
			for i, idx := range m.Indices {
				binary.LittleEndian.PutUint32(idxBuf[i*4:], idx)
			}
		}
		idxBV := e.addBufferView(idxBuf, 34963) // ELEMENT_ARRAY_BUFFER
		idxAcc := e.addAccessor(exportGLTFAccessor{
			BufferView:    idxBV,
			ComponentType: idxCompType,
			Count:         len(m.Indices),
			Type:          string(gltf.AccessorScalar),
		})
		idxAccPtr = &idxAcc
	}

	acc := exportGeomAccessors{attrs: attrs, indices: idxAccPtr}
	e.geomCache[key] = acc
	return key, acc, nil
}

func partColor0(p *Part) ([]math3d.Vec4, error) {
	n := len(p.Mesh.Positions)
	if len(p.VertexColors) > 0 {
		if len(p.VertexColors) != n {
			return nil, fmt.Errorf("vertex colors length %d does not match %d positions", len(p.VertexColors), n)
		}
		for i, c := range p.VertexColors {
			if !isFinite(c.X) || !isFinite(c.Y) || !isFinite(c.Z) || !isFinite(c.W) {
				return nil, fmt.Errorf("vertex color %d is not finite", i)
			}
			if c.X < 0 || c.Y < 0 || c.Z < 0 || c.W < 0 {
				return nil, fmt.Errorf("vertex color %d has negative component", i)
			}
		}
		return p.VertexColors, nil
	}
	if len(p.Mesh.Colors) > 0 {
		out := make([]math3d.Vec4, len(p.Mesh.Colors))
		for i, c := range p.Mesh.Colors {
			r, g, bl, a := c.Components()
			out[i] = math3d.Vec4{
				X: srgbToLinear(r),
				Y: srgbToLinear(g),
				Z: srgbToLinear(bl),
				W: float32(a),
			}
		}
		return out, nil
	}
	return nil, nil
}

func hashVec4Slice(vs []math3d.Vec4) [32]byte {
	h := sha256.New()
	var buf [16]byte
	for _, v := range vs {
		binary.LittleEndian.PutUint32(buf[0:4], math.Float32bits(cleanFloat32(v.X)))
		binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(cleanFloat32(v.Y)))
		binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(cleanFloat32(v.Z)))
		binary.LittleEndian.PutUint32(buf[12:16], math.Float32bits(cleanFloat32(v.W)))
		_, _ = h.Write(buf[:])
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func (e *glbExporter) exportMaterial(p *Part) (int, error) {
	if idx, ok := e.matCache[p.MaterialID]; ok {
		return idx, nil
	}
	m := p.Material
	name := materialExportName(p)
	if err := validateExportMaterial(m, name); err != nil {
		return -1, err
	}

	gm := exportGLTFMaterial{
		Name: name,
		PBRMetallicRoughness: exportGLTFPBR{
			BaseColorFactor: [4]float32{
				cleanFloat32(m.BaseColor.X),
				cleanFloat32(m.BaseColor.Y),
				cleanFloat32(m.BaseColor.Z),
				cleanFloat32(m.BaseColor.W),
			},
			MetallicFactor:  cleanFloat32(m.Metallic),
			RoughnessFactor: cleanFloat32(m.Roughness),
		},
		DoubleSided: m.DoubleSided,
	}

	em := [3]float32{cleanFloat32(m.Emissive.X), cleanFloat32(m.Emissive.Y), cleanFloat32(m.Emissive.Z)}
	if em != [3]float32{0, 0, 0} {
		maxComp := max(em[0], max(em[1], em[2]))
		if maxComp > 1 {
			normEm := [3]float32{
				cleanFloat32(em[0] / maxComp),
				cleanFloat32(em[1] / maxComp),
				cleanFloat32(em[2] / maxComp),
			}
			gm.EmissiveFactor = &normEm
			gm.Extensions = map[string]any{
				"KHR_materials_emissive_strength": exportGLTFEmissiveStrength{
					EmissiveStrength: maxComp,
				},
			}
			e.extUsed["KHR_materials_emissive_strength"] = true
		} else {
			gm.EmissiveFactor = &em
		}
	}

	switch m.AlphaMode {
	case render3d.AlphaOpaque:
		// Default in glTF 2.0; omit alphaMode and alphaCutoff.
	case render3d.AlphaMask:
		gm.AlphaMode = string(gltf.AlphaMask)
		cutoff := cleanFloat32(m.AlphaCutoff)
		gm.AlphaCutoff = &cutoff
	case render3d.AlphaBlend:
		gm.AlphaMode = string(gltf.AlphaBlend)
	}

	uvNorm := m.UVTransform.Normalized()
	hasUVTransform := uvNorm != render3d.IdentityUVTransform()

	exportedBaseColorTex := false
	if m.BaseColorTexture != nil {
		switch {
		case m.BaseColorTexture.Image != nil:
			texIdx, err := e.exportTexture(m.BaseColorTexture)
			if err != nil {
				return -1, fmt.Errorf("material %q base color texture: %w", name, err)
			}
			info := &exportGLTFTextureInfo{Index: texIdx}
			if hasUVTransform {
				tr := exportGLTFTextureTransform{}
				off := [2]float32{cleanFloat32(uvNorm.Offset[0]), cleanFloat32(uvNorm.Offset[1])}
				sc := [2]float32{cleanFloat32(uvNorm.Scale[0]), cleanFloat32(uvNorm.Scale[1])}
				if off != [2]float32{0, 0} {
					tr.Offset = &off
				}
				if sc != [2]float32{1, 1} {
					tr.Scale = &sc
				}
				info.Extensions = map[string]any{"KHR_texture_transform": tr}
				e.extUsed["KHR_texture_transform"] = true
			}
			gm.PBRMetallicRoughness.BaseColorTexture = info
			exportedBaseColorTex = true
		case m.BaseColorTexture.KTX2 != nil:
			e.addSkip("ktx2_texture", name, textureDetail(m.BaseColorTexture, "baseColorTexture"))
		}
	}
	if hasUVTransform && !exportedBaseColorTex {
		e.addSkip("uv_transform", name, "material UV transform without an exported base color texture")
	}

	if m.MetallicRoughnessTexture != nil {
		e.addSkip("metallic_roughness_texture", name, textureDetail(m.MetallicRoughnessTexture, "metallicRoughnessTexture"))
	}
	if m.RoughnessTexture != nil {
		e.addSkip("roughness_texture", name, textureDetail(m.RoughnessTexture, "roughnessTexture"))
	}
	if m.NormalTexture != nil {
		e.addSkip("normal_texture", name, textureDetail(m.NormalTexture, "normalTexture"))
	}
	if m.OcclusionTexture != nil {
		e.addSkip("occlusion_texture", name, textureDetail(m.OcclusionTexture, "occlusionTexture"))
	}
	if m.EmissiveTexture != nil {
		e.addSkip("emissive_texture", name, textureDetail(m.EmissiveTexture, "emissiveTexture"))
	}
	if m.Shader != nil {
		e.addSkip("shader_material", name, m.Shader.Path)
	}

	idx := len(e.materials)
	e.materials = append(e.materials, gm)
	e.matCache[p.MaterialID] = idx
	return idx, nil
}

func materialExportName(p *Part) string {
	if p.materialKey.file != "" {
		return p.materialKey.file
	}
	if p.materialKey.doc != nil && p.materialKey.index >= 0 && p.materialKey.index < len(p.materialKey.doc.Materials) {
		if n := p.materialKey.doc.Materials[p.materialKey.index].Name; n != "" {
			return n
		}
	}
	return fmt.Sprintf("material_%d", p.MaterialID)
}

func textureDetail(t *Texture, fallback string) string {
	if t != nil && t.Name != "" {
		return t.Name
	}
	return fallback
}

func validateExportMaterial(m Material, name string) error {
	for i, c := range []float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W} {
		if !isFinite(c) || c < 0 || c > 1 {
			return fmt.Errorf("material %q baseColor[%d] = %v must be finite in [0, 1]", name, i, c)
		}
	}
	if !isFinite(m.Metallic) || m.Metallic < 0 || m.Metallic > 1 {
		return fmt.Errorf("material %q metallic = %v must be finite in [0, 1]", name, m.Metallic)
	}
	if !isFinite(m.Roughness) || m.Roughness < 0 || m.Roughness > 1 {
		return fmt.Errorf("material %q roughness = %v must be finite in [0, 1]", name, m.Roughness)
	}
	for i, c := range []float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z} {
		if !isFinite(c) || c < 0 {
			return fmt.Errorf("material %q emissive[%d] = %v must be finite and non-negative", name, i, c)
		}
	}
	switch m.AlphaMode {
	case render3d.AlphaOpaque, render3d.AlphaMask, render3d.AlphaBlend:
	default:
		return fmt.Errorf("material %q has unknown alphaMode %d", name, m.AlphaMode)
	}
	if !isFinite(m.AlphaCutoff) || m.AlphaCutoff < 0 {
		return fmt.Errorf("material %q alphaCutoff = %v must be finite and non-negative", name, m.AlphaCutoff)
	}
	for i, v := range []float32{m.UVTransform.Scale[0], m.UVTransform.Scale[1], m.UVTransform.Offset[0], m.UVTransform.Offset[1]} {
		if !isFinite(v) {
			return fmt.Errorf("material %q UVTransform[%d] is not finite", name, i)
		}
	}
	return nil
}

func (e *glbExporter) exportTexture(tex *Texture) (int, error) {
	imgIdx, err := e.exportImage(tex)
	if err != nil {
		return -1, err
	}
	sampIdx := e.exportSampler(tex.Sampler, tex.Mipmaps)
	key := exportTexKey{imageIdx: imgIdx, samplerIdx: sampIdx}
	if idx, ok := e.texCache[key]; ok {
		return idx, nil
	}
	idx := len(e.textures)
	e.textures = append(e.textures, exportGLTFTexture{
		Sampler: sampIdx,
		Source:  imgIdx,
	})
	e.texCache[key] = idx
	return idx, nil
}

func (e *glbExporter) exportImage(tex *Texture) (int, error) {
	if idx, ok := e.imgPtrCache[tex]; ok {
		return idx, nil
	}
	// Normalize through PixelBufferFromImage so PNG encoding matches the exact
	// straight-alpha RGBA8 pixels Renderer uploads to the GPU (including JPEG
	// and non-zero-origin sub-images).
	pb, err := render3d.PixelBufferFromImage(tex.Image)
	if err != nil {
		return -1, err
	}
	nrgba := &image.NRGBA{
		Pix:    pb.Pixels,
		Stride: pb.Stride,
		Rect:   image.Rect(0, 0, pb.Width, pb.Height),
	}
	var pngBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&pngBuf, nrgba); err != nil {
		return -1, fmt.Errorf("encode PNG: %w", err)
	}
	pngBytes := pngBuf.Bytes()
	hash := sha256.Sum256(pngBytes)
	if idx, ok := e.imgHashCache[hash]; ok {
		e.imgPtrCache[tex] = idx
		return idx, nil
	}
	// Per glTF 2.0 spec, bufferViews used for images must omit target.
	bv := e.addBufferView(pngBytes, 0)
	idx := len(e.images)
	e.images = append(e.images, exportGLTFImage{
		Name:       tex.Name,
		BufferView: bv,
		MimeType:   "image/png",
	})
	e.imgPtrCache[tex] = idx
	e.imgHashCache[hash] = idx
	return idx, nil
}

func (e *glbExporter) exportSampler(opts render3d.SamplerOptions, mipmaps bool) int {
	key := samplerKeyFromOptions(opts, mipmaps)
	if idx, ok := e.samplerCache[key]; ok {
		return idx
	}
	idx := len(e.samplers)
	e.samplers = append(e.samplers, exportGLTFSampler{
		MagFilter: key.magFilter,
		MinFilter: key.minFilter,
		WrapS:     key.wrapS,
		WrapT:     key.wrapT,
	})
	e.samplerCache[key] = idx
	return idx
}

func samplerKeyFromOptions(opts render3d.SamplerOptions, mipmaps bool) exportSamplerKey {
	mag := int(gltf.FilterLinear)
	if opts.MagFilter == gpu.FilterNearest {
		mag = int(gltf.FilterNearest)
	}
	noMips := !mipmaps || (opts.MaxLOD > 0 && opts.MaxLOD <= 0.5)
	var minF int
	switch {
	case noMips && opts.MinFilter == gpu.FilterNearest:
		minF = int(gltf.FilterNearest)
	case noMips:
		minF = int(gltf.FilterLinear)
	case opts.MinFilter == gpu.FilterNearest && opts.MipmapFilter == gpu.FilterNearest:
		minF = int(gltf.FilterNearestMipmapNearest)
	case opts.MinFilter == gpu.FilterNearest:
		minF = int(gltf.FilterNearestMipmapLinear)
	case opts.MipmapFilter == gpu.FilterNearest:
		minF = int(gltf.FilterLinearMipmapNearest)
	default:
		minF = int(gltf.FilterLinearMipmapLinear)
	}
	return exportSamplerKey{
		magFilter: mag,
		minFilter: minF,
		wrapS:     gltfWrapFromAddress(opts.AddressU),
		wrapT:     gltfWrapFromAddress(opts.AddressV),
	}
}

func gltfWrapFromAddress(mode gpu.AddressMode) int {
	switch mode {
	case gpu.AddressClampToEdge:
		return int(gltf.WrapClampToEdge)
	case gpu.AddressMirrorRepeat:
		return int(gltf.WrapMirroredRepeat)
	default:
		return int(gltf.WrapRepeat)
	}
}

func (e *glbExporter) recordSkippedSceneObjects() {
	for _, c := range e.built.Cameras {
		if c != nil && (c.Node == nil || e.nodeIncluded(c.Node)) {
			e.addSkip("camera", c.Object, "cameras are not exported")
		}
	}
	for _, l := range e.built.Lights {
		if l != nil && (l.Node == nil || e.nodeIncluded(l.Node)) {
			e.addSkip("light", l.Object, "lights are not exported")
		}
	}
	for _, tr := range e.built.TerrainList {
		if tr != nil && (tr.Node == nil || e.nodeIncluded(tr.Node)) {
			e.addSkip("terrain", tr.Object, "terrains are not exported")
		}
	}
	for _, d := range e.built.Decals {
		if d != nil && (d.Node == nil || e.nodeIncluded(d.Node)) {
			e.addSkip("decal", d.Object, "decals are not exported")
		}
	}
	for _, fv := range e.built.FogVolumes {
		if fv != nil && (fv.Node == nil || e.nodeIncluded(fv.Node)) {
			e.addSkip("fog_volume", fv.Object, "fog volumes are not exported")
		}
	}
	for _, em := range e.built.Emitters3D {
		if em != nil && (em.Node == nil || e.nodeIncluded(em.Node)) {
			e.addSkip("particles3d", em.Object, "3D particle emitters are not exported")
		}
	}
	for _, rp := range e.built.ReflectionProbes {
		if rp != nil && (rp.Node == nil || e.nodeIncluded(rp.Node)) {
			e.addSkip("reflection_probe", rp.Object, "reflection probes are not exported")
		}
	}
	for _, lp := range e.built.LightProbeGrids {
		if lp != nil && (lp.Node == nil || e.nodeIncluded(lp.Node)) {
			e.addSkip("light_probe_grid", lp.Object, "light probe grids are not exported")
		}
	}
}

func (e *glbExporter) addSkip(kind, target, detail string) {
	e.report.Skipped = append(e.report.Skipped, ExportSkipped{
		Kind:   kind,
		Target: target,
		Detail: detail,
	})
}

func (e *glbExporter) align4() {
	for e.bin.Len()%4 != 0 {
		e.bin.WriteByte(0)
	}
}

func (e *glbExporter) addBufferView(data []byte, target int) int {
	e.align4()
	off := e.bin.Len()
	e.bin.Write(data)
	idx := len(e.bufferViews)
	e.bufferViews = append(e.bufferViews, exportGLTFBufferView{
		Buffer:     0,
		ByteOffset: off,
		ByteLength: len(data),
		Target:     target,
	})
	return idx
}

func (e *glbExporter) addAccessor(a exportGLTFAccessor) int {
	idx := len(e.accessors)
	e.accessors = append(e.accessors, a)
	return idx
}

func isIdentityTransform(t math3d.Transform) bool {
	if t.Pos != (math3d.Vec3{}) {
		return false
	}
	if t.Scale != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		return false
	}
	if !isFinite(t.Rot.X) || !isFinite(t.Rot.Y) || !isFinite(t.Rot.Z) || !isFinite(t.Rot.W) {
		return false
	}
	rot := normalizeExportQuat(t.Rot)
	return rot == math3d.QuatIdentity() || rot == (math3d.Quat{W: -1})
}

func validateFiniteVec3(v math3d.Vec3, label string) error {
	if !isFinite(v.X) || !isFinite(v.Y) || !isFinite(v.Z) {
		return fmt.Errorf("%s is not finite", label)
	}
	return nil
}

func isFinite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func normalizeExportQuat(q math3d.Quat) math3d.Quat {
	if q.X == 0 && q.Y == 0 && q.Z == 0 && q.W == 0 {
		return math3d.QuatIdentity()
	}
	if lsq := q.LenSq(); lsq > 0 && isFinite(lsq) {
		return q.Norm()
	}
	x, y, z, w := float64(q.X), float64(q.Y), float64(q.Z), float64(q.W)
	l := math.Sqrt(x*x + y*y + z*z + w*w)
	if l == 0 {
		return math3d.QuatIdentity()
	}
	return math3d.Quat{
		X: float32(x / l),
		Y: float32(y / l),
		Z: float32(z / l),
		W: float32(w / l),
	}
}

func normalizeExportVec3(v, fallback math3d.Vec3) math3d.Vec3 {
	if v.X == 0 && v.Y == 0 && v.Z == 0 {
		return fallback
	}
	if lsq := v.LenSq(); lsq > 0 && isFinite(lsq) {
		l := float32(math.Sqrt(float64(lsq)))
		if math.Abs(float64(l)-1) > 1e-5 {
			return v.Scale(1 / l)
		}
		return v
	}
	x, y, z := float64(v.X), float64(v.Y), float64(v.Z)
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 {
		return fallback
	}
	return math3d.Vec3{
		X: float32(x / l),
		Y: float32(y / l),
		Z: float32(z / l),
	}
}

func cleanFloat32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}
