package gltf

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io/fs"
	"math"
	pathpkg "path"
	"slices"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const fbxTicksPerSecond = 46186158000.0

// importFBX parses a binary or ASCII FBX byte buffer, converts it into a glTF
// 2.0 binary container (GLB), and validates it via Load.
func importFBX(data []byte, fsys fs.FS, path string) (*Document, error) {
	prefix := fbxErrPrefix(path)
	budget := newFBXBudget()
	root, err := parseFBX(data, budget, prefix)
	if err != nil {
		return nil, err
	}

	conv := &fbxConverter{
		root:       root,
		fsys:       fsys,
		path:       path,
		prefix:     prefix,
		budget:     budget,
		cs:         defaultFBXCoordSystem(),
		models:     map[int64]*fbxModel{},
		geoms:      map[int64]*fbxGeometry{},
		shapes:     map[int64]*fbxShape{},
		materials:  map[int64]*fbxMaterial{},
		textures:   map[int64]*fbxTexture{},
		videos:     map[int64]*fbxVideo{},
		skins:      map[int64]*fbxSkin{},
		clusters:   map[int64]*fbxCluster{},
		blends:     map[int64]*fbxBlendShape{},
		blendChs:   map[int64]*fbxBlendShapeChannel{},
		animStacks: map[int64]*fbxAnimStack{},
		animLayers: map[int64]*fbxAnimLayer{},
		curveNodes: map[int64]*fbxAnimCurveNode{},
		curves:     map[int64]*fbxAnimCurve{},
		ooChildren: map[int64][]int64{},
		ooParents:  map[int64][]int64{},
		opByDst:    map[int64][]fbxOPConn{},
		opBySrc:    map[int64][]fbxOPConn{},
	}

	if err := conv.extract(); err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	glbBytes, err := conv.buildGLB()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	doc, err := Load(glbBytes, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	return doc, nil
}

// --- Extracted FBX Scene Graph Types ---

type fbxOPConn struct {
	src  int64
	dst  int64
	prop string
}

type fbxModel struct {
	id         int64
	name       string
	subclass   string
	lclT       [3]float64
	lclR       [3]float64
	lclS       [3]float64
	preRot     [3]float64
	postRot    [3]float64
	rotOrder   int
	rotOff     [3]float64
	rotPivot   [3]float64
	scaleOff   [3]float64
	scalePivot [3]float64
	geoT       [3]float64
	geoR       [3]float64
	geoS       [3]float64
	hasPivots  bool
	parentID   int64 // 0 if root
	hasParent  bool
	children   []int64
	fbxLocal   mat4f64
	fbxWorld   mat4f64
	gltfNode   int
}

type fbxLayerElement struct {
	index   int
	mapping string
	refType string
	f64s    []float64
	i32s    []int32
	indices []int32
}

type fbxGeometry struct {
	id        int64
	name      string
	vertices  []float64
	polyIdx   []int32
	normal    *fbxLayerElement
	uvs       []*fbxLayerElement
	color     *fbxLayerElement
	smoothing *fbxLayerElement
	material  *fbxLayerElement
}

type fbxShape struct {
	id       int64
	name     string
	indexes  []int32
	vertices []float64
	normals  []float64
}

type fbxMaterial struct {
	id             int64
	name           string
	diffuse        [3]float64
	hasDiffuse     bool
	diffuseFactor  float64
	hasDiffFactor  bool
	emissive       [3]float64
	hasEmissive    bool
	emissiveFactor float64
	hasEmisFactor  bool
	specular       [3]float64
	hasSpecular    bool
	specularFactor float64
	hasSpecFactor  bool
	shininess      float64
	hasShininess   bool
	roughness      float64
	hasRoughness   bool
	metallic       float64
	hasMetallic    bool
	opacity        float64
	hasOpacity     bool
	transpFactor   float64
	hasTranspFact  bool
	transpColor    [3]float64
	hasTranspColor bool
	bumpFactor     float64
	hasBumpFactor  bool
}

type fbxTexture struct {
	id       int64
	name     string
	fileName string
	relFile  string
	wrapU    int
	wrapV    int
	uvScale  [2]float64
	uvOffset [2]float64
	hasUVXfm bool
}

type fbxVideo struct {
	id       int64
	name     string
	fileName string
	relFile  string
	content  []byte
}

type fbxSkin struct {
	id   int64
	name string
}

type fbxCluster struct {
	id            int64
	name          string
	indexes       []int32
	weights       []float64
	transform     mat4f64
	hasTransform  bool
	transformLink mat4f64
	hasTransLink  bool
}

type fbxBlendShape struct {
	id   int64
	name string
}

type fbxBlendShapeChannel struct {
	id            int64
	name          string
	deformPercent float64
}

type fbxAnimStack struct {
	id   int64
	name string
}

type fbxAnimLayer struct {
	id   int64
	name string
}

type fbxAnimCurveNode struct {
	id       int64
	name     string
	defaults map[string]float64
}

type fbxAnimCurve struct {
	id       int64
	times    []float64
	values   []float64
	constant bool
}

type fbxConverter struct {
	root   *fbxNode
	fsys   fs.FS
	path   string
	prefix string
	budget *fbxBudget
	cs     fbxCoordSystem

	models     map[int64]*fbxModel
	modelOrder []int64
	geoms      map[int64]*fbxGeometry
	shapes     map[int64]*fbxShape
	materials  map[int64]*fbxMaterial
	textures   map[int64]*fbxTexture
	videos     map[int64]*fbxVideo
	skins      map[int64]*fbxSkin
	clusters   map[int64]*fbxCluster
	blends     map[int64]*fbxBlendShape
	blendChs   map[int64]*fbxBlendShapeChannel
	animStacks map[int64]*fbxAnimStack
	stackOrder []int64
	animLayers map[int64]*fbxAnimLayer
	curveNodes map[int64]*fbxAnimCurveNode
	curves     map[int64]*fbxAnimCurve

	ooChildren map[int64][]int64
	ooParents  map[int64][]int64
	opByDst    map[int64][]fbxOPConn
	opBySrc    map[int64][]fbxOPConn
}

func cleanFBXObjectName(raw string) string {
	// Binary FBX uses "Name\x00\x01Class".
	if before, _, ok := strings.Cut(raw, "\x00\x01"); ok {
		return before
	}
	// ASCII FBX uses "Class::Name".
	if _, after, ok := strings.Cut(raw, "::"); ok {
		return after
	}
	return raw
}

func readFBXProperties70(node *fbxNode) map[string][]fbxProp {
	out := map[string][]fbxProp{}
	if node == nil {
		return out
	}
	pNode := node.firstChild("Properties70")
	valStart := 4
	if pNode == nil {
		pNode = node.firstChild("Properties60")
		valStart = 3
	}
	if pNode == nil {
		return out
	}
	for _, c := range pNode.children {
		if c.name != "P" && c.name != "Property" {
			continue
		}
		if len(c.properties) <= valStart {
			continue
		}
		name, ok := c.properties[0].asString()
		if !ok {
			continue
		}
		out[name] = c.properties[valStart:]
	}
	return out
}

func fbxPropFloat(props map[string][]fbxProp, name string) (float64, bool, error) {
	ps, ok := props[name]
	if !ok || len(ps) == 0 {
		return 0, false, nil
	}
	v, ok := ps[0].asFloat64()
	if !ok {
		return 0, true, fmt.Errorf("property %q has non-finite or non-numeric value", name)
	}
	return v, true, nil
}

func fbxPropInt(props map[string][]fbxProp, name string) (int, bool, error) {
	ps, ok := props[name]
	if !ok || len(ps) == 0 {
		return 0, false, nil
	}
	v, ok := ps[0].asInt64()
	if !ok {
		return 0, true, fmt.Errorf("property %q has non-integer value", name)
	}
	return int(v), true, nil
}

func fbxPropVec3(props map[string][]fbxProp, name string) ([3]float64, bool, error) {
	ps, ok := props[name]
	if !ok || len(ps) < 3 {
		return [3]float64{}, false, nil
	}
	var out [3]float64
	for i := range 3 {
		v, ok := ps[i].asFloat64()
		if !ok {
			return [3]float64{}, true, fmt.Errorf("property %q component %d is non-finite or non-numeric", name, i)
		}
		out[i] = v
	}
	return out, true, nil
}

func fbxChildString(node *fbxNode, childName string) string {
	c := node.firstChild(childName)
	if c == nil || len(c.properties) == 0 {
		return ""
	}
	s, _ := c.properties[0].asString()
	return s
}

func (c *fbxConverter) extract() error {
	// 1. GlobalSettings (coordinate system and units).
	if gs := c.root.firstChild("GlobalSettings"); gs != nil {
		props := readFBXProperties70(gs)
		upAxis, frontAxis, coordAxis := 1, 2, 0
		upSign, frontSign, coordSign := 1, 1, 1
		unitScale := 1.0
		var err error
		if v, ok, e := fbxPropInt(props, "UpAxis"); e != nil {
			return e
		} else if ok {
			upAxis = v
		}
		if v, ok, e := fbxPropInt(props, "UpAxisSign"); e != nil {
			return e
		} else if ok {
			upSign = v
		}
		if v, ok, e := fbxPropInt(props, "FrontAxis"); e != nil {
			return e
		} else if ok {
			frontAxis = v
		}
		if v, ok, e := fbxPropInt(props, "FrontAxisSign"); e != nil {
			return e
		} else if ok {
			frontSign = v
		}
		if v, ok, e := fbxPropInt(props, "CoordAxis"); e != nil {
			return e
		} else if ok {
			coordAxis = v
		}
		if v, ok, e := fbxPropInt(props, "CoordAxisSign"); e != nil {
			return e
		} else if ok {
			coordSign = v
		}
		if v, ok, e := fbxPropFloat(props, "UnitScaleFactor"); e != nil {
			return e
		} else if ok {
			unitScale = v
		}
		c.cs, err = buildFBXCoordSystem(upAxis, upSign, frontAxis, frontSign, coordAxis, coordSign, unitScale)
		if err != nil {
			return fmt.Errorf("GlobalSettings: %w", err)
		}
	}

	// 2. Objects.
	if objs := c.root.firstChild("Objects"); objs != nil {
		for _, child := range objs.children {
			if err := c.extractObject(child); err != nil {
				return err
			}
		}
	}

	// 3. Connections.
	if conns := c.root.firstChild("Connections"); conns != nil {
		for _, child := range conns.children {
			if child.name != "C" && child.name != "Connect" {
				continue
			}
			if len(child.properties) < 3 {
				continue
			}
			kind, ok := child.properties[0].asString()
			if !ok {
				continue
			}
			srcID, ok1 := child.properties[1].asInt64()
			dstID, ok2 := child.properties[2].asInt64()
			if !ok1 || !ok2 {
				continue
			}
			switch kind {
			case "OO":
				c.ooChildren[dstID] = append(c.ooChildren[dstID], srcID)
				c.ooParents[srcID] = append(c.ooParents[srcID], dstID)
			case "OP":
				propName := ""
				if len(child.properties) >= 4 {
					propName, _ = child.properties[3].asString()
				}
				conn := fbxOPConn{src: srcID, dst: dstID, prop: propName}
				c.opByDst[dstID] = append(c.opByDst[dstID], conn)
				c.opBySrc[srcID] = append(c.opBySrc[srcID], conn)
			}
		}
	}

	if len(c.models) == 0 {
		return errors.New("FBX contains no Model nodes")
	}

	// 4. Validate OO graphs (no self-loops, no cycles in Model, Deformer, or Animation graphs).
	if err := c.validateOOGraph(); err != nil {
		return err
	}
	if err := c.buildModelHierarchy(); err != nil {
		return err
	}
	return nil
}

func (c *fbxConverter) isDeformerID(id int64) bool {
	if _, ok := c.skins[id]; ok {
		return true
	}
	if _, ok := c.clusters[id]; ok {
		return true
	}
	if _, ok := c.blends[id]; ok {
		return true
	}
	if _, ok := c.blendChs[id]; ok {
		return true
	}
	return false
}

func (c *fbxConverter) isAnimGraphID(id int64) bool {
	if _, ok := c.animStacks[id]; ok {
		return true
	}
	if _, ok := c.animLayers[id]; ok {
		return true
	}
	if _, ok := c.curveNodes[id]; ok {
		return true
	}
	return false
}

func (c *fbxConverter) validateOOGraph() error {
	// Reject any OO self-loop immediately.
	for dst, children := range c.ooChildren {
		for _, src := range children {
			if src == dst {
				return fmt.Errorf("OO connection self-cycle on object %d", src)
			}
		}
	}

	// Detect cycles within the Deformer OO subgraph (Skin, Cluster, BlendShape, BlendShapeChannel).
	checkSubgraph := func(label string, member func(int64) bool) error {
		state := map[int64]uint8{} // 0=unvisited, 1=visiting, 2=visited
		var dfs func(id int64, depth int) error
		dfs = func(id int64, depth int) error {
			if depth > maxFBXDepth {
				return fmt.Errorf("%s OO graph exceeds depth limit %d", label, maxFBXDepth)
			}
			switch state[id] {
			case 1:
				return fmt.Errorf("cycle detected in %s OO graph at object %d", label, id)
			case 2:
				return nil
			}
			state[id] = 1
			for _, child := range c.ooChildren[id] {
				if member(child) {
					if err := dfs(child, depth+1); err != nil {
						return err
					}
				}
			}
			state[id] = 2
			return nil
		}
		for dst := range c.ooChildren {
			if member(dst) && state[dst] == 0 {
				if err := dfs(dst, 0); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := checkSubgraph("Deformer", c.isDeformerID); err != nil {
		return err
	}
	if err := checkSubgraph("Animation", c.isAnimGraphID); err != nil {
		return err
	}
	return nil
}

func (c *fbxConverter) extractObject(n *fbxNode) error {
	if len(n.properties) < 2 {
		return nil
	}
	id, ok := n.properties[0].asInt64()
	if !ok {
		return nil
	}
	rawName, _ := n.properties[1].asString()
	name := cleanFBXObjectName(rawName)
	subclass := ""
	if len(n.properties) >= 3 {
		subclass, _ = n.properties[2].asString()
	}

	switch n.name {
	case "Model":
		m, err := extractFBXModel(id, name, subclass, n)
		if err != nil {
			return err
		}
		if _, dup := c.models[id]; !dup {
			c.modelOrder = append(c.modelOrder, id)
		}
		c.models[id] = m
	case "Geometry":
		if subclass == "Shape" {
			sh, err := extractFBXShape(id, name, n)
			if err != nil {
				return err
			}
			c.shapes[id] = sh
		} else {
			g, err := extractFBXGeometry(id, name, n)
			if err != nil {
				return err
			}
			c.geoms[id] = g
		}
	case "Material":
		mat, err := extractFBXMaterial(id, name, n)
		if err != nil {
			return err
		}
		c.materials[id] = mat
	case "Texture":
		tex, err := extractFBXTexture(id, name, n)
		if err != nil {
			return err
		}
		c.textures[id] = tex
	case "Video":
		vid, err := extractFBXVideo(id, name, n, c.budget)
		if err != nil {
			return err
		}
		c.videos[id] = vid
	case "Deformer":
		switch subclass {
		case "Skin":
			c.skins[id] = &fbxSkin{id: id, name: name}
		case "Cluster":
			cl, err := extractFBXCluster(id, name, n)
			if err != nil {
				return err
			}
			c.clusters[id] = cl
		case "BlendShape":
			c.blends[id] = &fbxBlendShape{id: id, name: name}
		case "BlendShapeChannel":
			ch, err := extractFBXBlendShapeChannel(id, name, n)
			if err != nil {
				return err
			}
			c.blendChs[id] = ch
		}
	case "AnimationStack":
		if _, dup := c.animStacks[id]; !dup {
			c.stackOrder = append(c.stackOrder, id)
		}
		c.animStacks[id] = &fbxAnimStack{id: id, name: name}
	case "AnimationLayer":
		c.animLayers[id] = &fbxAnimLayer{id: id, name: name}
	case "AnimationCurveNode":
		cn, err := extractFBXAnimCurveNode(id, name, n)
		if err != nil {
			return err
		}
		c.curveNodes[id] = cn
	case "AnimationCurve":
		cv, err := extractFBXAnimCurve(id, n)
		if err != nil {
			return err
		}
		c.curves[id] = cv
	}
	return nil
}

func extractFBXModel(id int64, name, subclass string, n *fbxNode) (*fbxModel, error) {
	props := readFBXProperties70(n)
	m := &fbxModel{
		id:       id,
		name:     name,
		subclass: subclass,
		lclS:     [3]float64{1, 1, 1},
		geoS:     [3]float64{1, 1, 1},
		gltfNode: -1,
	}
	readVec := func(key string, dst *[3]float64) error {
		v, ok, err := fbxPropVec3(props, key)
		if err != nil {
			return fmt.Errorf("model %q %w", name, err)
		}
		if ok {
			*dst = v
		}
		return nil
	}
	if err := readVec("Lcl Translation", &m.lclT); err != nil {
		return nil, err
	}
	if err := readVec("Lcl Rotation", &m.lclR); err != nil {
		return nil, err
	}
	if err := readVec("Lcl Scaling", &m.lclS); err != nil {
		return nil, err
	}
	if err := readVec("PreRotation", &m.preRot); err != nil {
		return nil, err
	}
	if err := readVec("PostRotation", &m.postRot); err != nil {
		return nil, err
	}
	if v, ok, err := fbxPropInt(props, "RotationOrder"); err != nil {
		return nil, fmt.Errorf("model %q %w", name, err)
	} else if ok {
		m.rotOrder = v
	}
	if err := readVec("RotationOffset", &m.rotOff); err != nil {
		return nil, err
	}
	if err := readVec("RotationPivot", &m.rotPivot); err != nil {
		return nil, err
	}
	if err := readVec("ScalingOffset", &m.scaleOff); err != nil {
		return nil, err
	}
	if err := readVec("ScalingPivot", &m.scalePivot); err != nil {
		return nil, err
	}
	if err := readVec("GeometricTranslation", &m.geoT); err != nil {
		return nil, err
	}
	if err := readVec("GeometricRotation", &m.geoR); err != nil {
		return nil, err
	}
	if err := readVec("GeometricScaling", &m.geoS); err != nil {
		return nil, err
	}
	m.hasPivots = m.rotOff != [3]float64{} || m.rotPivot != [3]float64{} || m.scaleOff != [3]float64{} || m.scalePivot != [3]float64{}
	m.fbxLocal = composeFBXLocalMatrix(m.lclT, m.rotOff, m.rotPivot, m.preRot, m.lclR, m.postRot, m.scaleOff, m.scalePivot, m.lclS, m.rotOrder)
	return m, nil
}

func extractFBXLayerElement(n *fbxNode, dataKey, indexKey string, isInt bool) (*fbxLayerElement, error) {
	idx := 0
	if len(n.properties) > 0 {
		if v, ok := n.properties[0].asInt64(); ok {
			idx = int(v)
		}
	}
	le := &fbxLayerElement{
		index:   idx,
		mapping: fbxChildString(n, "MappingInformationType"),
		refType: fbxChildString(n, "ReferenceInformationType"),
	}
	if isInt {
		if dn := n.firstChild(dataKey); dn != nil {
			arr, ok := dn.int32Array()
			if !ok {
				return nil, fmt.Errorf("%s has invalid integer array %q", n.name, dataKey)
			}
			le.i32s = arr
		}
	} else {
		if dn := n.firstChild(dataKey); dn != nil {
			arr, ok := dn.float64Array()
			if !ok {
				return nil, fmt.Errorf("%s has invalid float array %q", n.name, dataKey)
			}
			for i, v := range arr {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, fmt.Errorf("%s %s[%d] is non-finite", n.name, dataKey, i)
				}
			}
			le.f64s = arr
		}
	}
	if indexKey != "" {
		if in := n.firstChild(indexKey); in != nil {
			arr, ok := in.int32Array()
			if !ok {
				return nil, fmt.Errorf("%s has invalid index array %q", n.name, indexKey)
			}
			le.indices = arr
		}
	}
	return le, nil
}

func extractFBXGeometry(id int64, name string, n *fbxNode) (*fbxGeometry, error) {
	g := &fbxGeometry{id: id, name: name}
	if vn := n.firstChild("Vertices"); vn != nil {
		arr, ok := vn.float64Array()
		if !ok {
			return nil, fmt.Errorf("geometry %q has invalid Vertices array", name)
		}
		if len(arr)%3 != 0 {
			return nil, fmt.Errorf("geometry %q Vertices length %d is not divisible by 3", name, len(arr))
		}
		if len(arr)/3 > maxFBXVertices {
			return nil, fmt.Errorf("geometry %q vertex count %d exceeds limit %d", name, len(arr)/3, maxFBXVertices)
		}
		for i, v := range arr {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("geometry %q vertex value %d is non-finite", name, i)
			}
		}
		g.vertices = arr
	}
	if pn := n.firstChild("PolygonVertexIndex"); pn != nil {
		arr, ok := pn.int32Array()
		if !ok {
			return nil, fmt.Errorf("geometry %q has invalid PolygonVertexIndex array", name)
		}
		g.polyIdx = arr
	}

	for _, c := range n.children {
		switch c.name {
		case "LayerElementNormal":
			if g.normal == nil {
				le, err := extractFBXLayerElement(c, "Normals", "NormalsIndex", false)
				if err != nil {
					return nil, fmt.Errorf("geometry %q: %w", name, err)
				}
				g.normal = le
			}
		case "LayerElementUV":
			le, err := extractFBXLayerElement(c, "UV", "UVIndex", false)
			if err != nil {
				return nil, fmt.Errorf("geometry %q: %w", name, err)
			}
			g.uvs = append(g.uvs, le)
		case "LayerElementColor":
			if g.color == nil {
				le, err := extractFBXLayerElement(c, "Colors", "ColorIndex", false)
				if err != nil {
					return nil, fmt.Errorf("geometry %q: %w", name, err)
				}
				g.color = le
			}
		case "LayerElementSmoothing":
			if g.smoothing == nil {
				le, err := extractFBXLayerElement(c, "Smoothing", "", true)
				if err != nil {
					return nil, fmt.Errorf("geometry %q: %w", name, err)
				}
				g.smoothing = le
			}
		case "LayerElementMaterial":
			if g.material == nil {
				le, err := extractFBXLayerElement(c, "Materials", "", true)
				if err != nil {
					return nil, fmt.Errorf("geometry %q: %w", name, err)
				}
				// In FBX, LayerElementMaterial declares ReferenceInformationType "IndexToDirect"
				// to mean Materials[] indexes into the Model's connected Material list; there is
				// no separate index indirection array.
				if le.refType == "IndexToDirect" || le.refType == "Index" {
					le.refType = "Direct"
				}
				g.material = le
			}
		}
	}
	sort.SliceStable(g.uvs, func(i, j int) bool { return g.uvs[i].index < g.uvs[j].index })
	return g, nil
}

func extractFBXShape(id int64, name string, n *fbxNode) (*fbxShape, error) {
	sh := &fbxShape{id: id, name: name}
	if in := n.firstChild("Indexes"); in != nil {
		arr, ok := in.int32Array()
		if !ok {
			return nil, fmt.Errorf("shape %q has invalid Indexes array", name)
		}
		sh.indexes = arr
	}
	if vn := n.firstChild("Vertices"); vn != nil {
		arr, ok := vn.float64Array()
		if !ok {
			return nil, fmt.Errorf("shape %q has invalid Vertices array", name)
		}
		for i, v := range arr {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("shape %q Vertices[%d] is non-finite", name, i)
			}
		}
		sh.vertices = arr
	}
	if nn := n.firstChild("Normals"); nn != nil {
		arr, ok := nn.float64Array()
		if !ok {
			return nil, fmt.Errorf("shape %q has invalid Normals array", name)
		}
		for i, v := range arr {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("shape %q Normals[%d] is non-finite", name, i)
			}
		}
		sh.normals = arr
	}
	if len(sh.vertices) != len(sh.indexes)*3 {
		return nil, fmt.Errorf("shape %q Vertices count %d does not match 3 * Indexes (%d)", name, len(sh.vertices), len(sh.indexes)*3)
	}
	if len(sh.normals) > 0 && len(sh.normals) != len(sh.indexes)*3 {
		return nil, fmt.Errorf("shape %q Normals count %d does not match 3 * Indexes (%d)", name, len(sh.normals), len(sh.indexes)*3)
	}
	return sh, nil
}

func extractFBXMaterial(id int64, name string, n *fbxNode) (*fbxMaterial, error) {
	props := readFBXProperties70(n)
	m := &fbxMaterial{
		id:             id,
		name:           name,
		diffuseFactor:  1,
		emissiveFactor: 1,
		specularFactor: 1,
		opacity:        1,
		bumpFactor:     1,
	}
	readVecFirst := func(dst *[3]float64, has *bool, keys ...string) error {
		for _, k := range keys {
			v, ok, err := fbxPropVec3(props, k)
			if err != nil {
				return fmt.Errorf("Material %q %w", name, err)
			}
			if ok {
				*dst, *has = v, true
				return nil
			}
		}
		return nil
	}
	readFloatFirst := func(dst *float64, has *bool, keys ...string) error {
		for _, k := range keys {
			v, ok, err := fbxPropFloat(props, k)
			if err != nil {
				return fmt.Errorf("Material %q %w", name, err)
			}
			if ok {
				*dst, *has = v, true
				return nil
			}
		}
		return nil
	}
	if err := readVecFirst(&m.diffuse, &m.hasDiffuse, "BaseColor", "Maya|baseColor", "DiffuseColor", "Diffuse"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.diffuseFactor, &m.hasDiffFactor, "DiffuseFactor"); err != nil {
		return nil, err
	}
	if err := readVecFirst(&m.emissive, &m.hasEmissive, "EmissiveColor", "Emissive", "Maya|emissionColor"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.emissiveFactor, &m.hasEmisFactor, "EmissiveFactor"); err != nil {
		return nil, err
	}
	if err := readVecFirst(&m.specular, &m.hasSpecular, "SpecularColor", "Specular"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.specularFactor, &m.hasSpecFactor, "SpecularFactor"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.shininess, &m.hasShininess, "ShininessExponent", "Shininess"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.roughness, &m.hasRoughness, "Roughness", "RoughnessFactor", "Maya|roughness"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.metallic, &m.hasMetallic, "Metallic", "MetallicFactor", "Maya|metallic"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.opacity, &m.hasOpacity, "Opacity"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.transpFactor, &m.hasTranspFact, "TransparencyFactor"); err != nil {
		return nil, err
	}
	if err := readVecFirst(&m.transpColor, &m.hasTranspColor, "TransparentColor"); err != nil {
		return nil, err
	}
	if err := readFloatFirst(&m.bumpFactor, &m.hasBumpFactor, "BumpFactor"); err != nil {
		return nil, err
	}
	if m.hasBumpFactor && !finite32(float32(m.bumpFactor)) {
		return nil, fmt.Errorf("material %q BumpFactor %v overflows float32", name, m.bumpFactor)
	}
	return m, nil
}

func extractFBXTexture(id int64, name string, n *fbxNode) (*fbxTexture, error) {
	t := &fbxTexture{
		id:       id,
		name:     name,
		fileName: fbxChildString(n, "FileName"),
		relFile:  fbxChildString(n, "RelativeFilename"),
		uvScale:  [2]float64{1, 1},
	}
	props := readFBXProperties70(n)
	if v, ok, err := fbxPropInt(props, "WrapModeU"); err != nil {
		return nil, fmt.Errorf("Texture %q %w", name, err)
	} else if ok {
		t.wrapU = v
	}
	if v, ok, err := fbxPropInt(props, "WrapModeV"); err != nil {
		return nil, fmt.Errorf("Texture %q %w", name, err)
	} else if ok {
		t.wrapV = v
	}
	if v, ok, err := fbxPropVec3(props, "Scaling"); err != nil {
		return nil, fmt.Errorf("Texture %q %w", name, err)
	} else if ok {
		if !finite32(float32(v[0])) || !finite32(float32(v[1])) {
			return nil, fmt.Errorf("texture %q Scaling overflows float32", name)
		}
		t.uvScale = [2]float64{v[0], v[1]}
		t.hasUVXfm = true
	}
	if v, ok, err := fbxPropVec3(props, "Translation"); err != nil {
		return nil, fmt.Errorf("Texture %q %w", name, err)
	} else if ok {
		if !finite32(float32(v[0])) || !finite32(float32(v[1])) {
			return nil, fmt.Errorf("texture %q Translation overflows float32", name)
		}
		t.uvOffset = [2]float64{v[0], v[1]}
		t.hasUVXfm = true
	}
	if t.hasUVXfm && !finite32(float32(1-t.uvScale[1]-t.uvOffset[1])) {
		return nil, fmt.Errorf("texture %q UV transform overflows float32", name)
	}
	if t.fileName == "" {
		if ps, ok := props["FileName"]; ok && len(ps) > 0 {
			t.fileName, _ = ps[0].asString()
		}
	}
	if t.relFile == "" {
		if ps, ok := props["RelativeFilename"]; ok && len(ps) > 0 {
			t.relFile, _ = ps[0].asString()
		}
	}
	return t, nil
}

func extractFBXVideo(id int64, name string, n *fbxNode, budget *fbxBudget) (*fbxVideo, error) {
	v := &fbxVideo{
		id:       id,
		name:     name,
		fileName: fbxChildString(n, "Filename"),
		relFile:  fbxChildString(n, "RelativeFilename"),
	}
	if v.fileName == "" {
		v.fileName = fbxChildString(n, "FileName")
	}
	if cn := n.firstChild("Content"); cn != nil && len(cn.properties) > 0 {
		p := cn.properties[0]
		switch p.kind {
		case 'R':
			v.content = p.raw
		case 'S':
			// ASCII FBX may split embedded base64 video content across multiple comma-separated string chunks.
			var sb strings.Builder
			for _, prop := range cn.properties {
				if prop.kind != 'S' {
					break
				}
				sb.WriteString(prop.str)
			}
			// Strip whitespace (ASCII base64 chunks may include spaces/newlines).
			s := strings.Map(func(r rune) rune {
				if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
					return -1
				}
				return r
			}, sb.String())
			if s != "" {
				maxDec := uint64(base64.StdEncoding.DecodedLen(len(s)))
				if err := budget.chargeBytes(maxDec); err != nil {
					return nil, err
				}
				if dec, err := base64.StdEncoding.DecodeString(s); err == nil && len(dec) > 0 {
					v.content = dec
				}
			}
		}
	}
	return v, nil
}

func extractFBXCluster(id int64, name string, n *fbxNode) (*fbxCluster, error) {
	cl := &fbxCluster{id: id, name: name}
	if in := n.firstChild("Indexes"); in != nil {
		arr, ok := in.int32Array()
		if !ok {
			return nil, fmt.Errorf("cluster %q has invalid Indexes array", name)
		}
		cl.indexes = arr
	}
	if wn := n.firstChild("Weights"); wn != nil {
		arr, ok := wn.float64Array()
		if !ok {
			return nil, fmt.Errorf("cluster %q has invalid Weights array", name)
		}
		for i, w := range arr {
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
				return nil, fmt.Errorf("cluster %q weight %d (%v) must be finite and >= 0", name, i, w)
			}
		}
		cl.weights = arr
	}
	if len(cl.indexes) != len(cl.weights) {
		return nil, fmt.Errorf("cluster %q Indexes length %d != Weights length %d", name, len(cl.indexes), len(cl.weights))
	}
	readMat := func(key string, dst *mat4f64, has *bool) error {
		mn := n.firstChild(key)
		if mn == nil {
			return nil
		}
		arr, ok := mn.float64Array()
		if !ok || len(arr) != 16 {
			return fmt.Errorf("cluster %q %s must have 16 matrix values", name, key)
		}
		for i, v := range arr {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("cluster %q %s[%d] is non-finite", name, key, i)
			}
			dst[i] = v
		}
		*has = true
		return nil
	}
	if err := readMat("Transform", &cl.transform, &cl.hasTransform); err != nil {
		return nil, err
	}
	if err := readMat("TransformLink", &cl.transformLink, &cl.hasTransLink); err != nil {
		return nil, err
	}
	return cl, nil
}

func extractFBXBlendShapeChannel(id int64, name string, n *fbxNode) (*fbxBlendShapeChannel, error) {
	ch := &fbxBlendShapeChannel{id: id, name: name}
	if dn := n.firstChild("DeformPercent"); dn != nil && len(dn.properties) > 0 {
		v, ok := dn.properties[0].asFloat64()
		if !ok {
			return nil, fmt.Errorf("BlendShapeChannel %q DeformPercent is non-finite", name)
		}
		ch.deformPercent = v
	}
	props := readFBXProperties70(n)
	if v, ok, err := fbxPropFloat(props, "DeformPercent"); err != nil {
		return nil, fmt.Errorf("BlendShapeChannel %q %w", name, err)
	} else if ok {
		ch.deformPercent = v
	}
	if !finite32(float32(ch.deformPercent)) || !finite32(float32(ch.deformPercent/100.0)) {
		return nil, fmt.Errorf("blendShapeChannel %q DeformPercent %v overflows float32", name, ch.deformPercent)
	}
	return ch, nil
}

func extractFBXAnimCurveNode(id int64, name string, n *fbxNode) (*fbxAnimCurveNode, error) {
	cn := &fbxAnimCurveNode{
		id:       id,
		name:     name,
		defaults: map[string]float64{},
	}
	props := readFBXProperties70(n)
	for k, ps := range props {
		if len(ps) > 0 {
			if v, ok := ps[0].asFloat64(); ok {
				cn.defaults[k] = v
			}
		}
	}
	return cn, nil
}

func extractFBXAnimCurve(id int64, n *fbxNode) (*fbxAnimCurve, error) {
	cv := &fbxAnimCurve{id: id}
	ktNode := n.firstChild("KeyTime")
	kvNode := n.firstChild("KeyValueFloat")
	if ktNode == nil || kvNode == nil {
		return cv, nil
	}
	ticks, ok := ktNode.int64Array()
	if !ok {
		return nil, fmt.Errorf("AnimationCurve %d has invalid KeyTime array", id)
	}
	vals, ok := kvNode.float64Array()
	if !ok {
		return nil, fmt.Errorf("AnimationCurve %d has invalid KeyValueFloat array", id)
	}
	if len(ticks) != len(vals) {
		return nil, fmt.Errorf("AnimationCurve %d KeyTime length %d != KeyValueFloat length %d", id, len(ticks), len(vals))
	}
	if len(ticks) > maxFBXAnimKeys {
		return nil, fmt.Errorf("AnimationCurve %d key count %d exceeds limit %d", id, len(ticks), maxFBXAnimKeys)
	}
	if len(ticks) == 0 {
		return cv, nil
	}
	type keyPair struct {
		t float64
		v float64
	}
	pairs := make([]keyPair, len(ticks))
	for i := range ticks {
		v := vals[i]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("AnimationCurve %d key %d value is non-finite", id, i)
		}
		tSec := float64(ticks[i]) / fbxTicksPerSecond
		if math.IsNaN(tSec) || math.IsInf(tSec, 0) {
			return nil, fmt.Errorf("AnimationCurve %d key %d time is non-finite", id, i)
		}
		pairs[i] = keyPair{t: tSec, v: v}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].t < pairs[j].t })
	// Deduplicate identical timestamps (keep last value at the same timestamp).
	times := make([]float64, 0, len(pairs))
	values := make([]float64, 0, len(pairs))
	for _, p := range pairs {
		if len(times) > 0 && p.t == times[len(times)-1] {
			values[len(values)-1] = p.v
			continue
		}
		times = append(times, p.t)
		values = append(values, p.v)
	}
	cv.times = times
	cv.values = values

	// Check KeyAttrFlags for constant (STEP) interpolation: bit 1 (0x00000002) = eInterpolationConstant.
	if fn := n.firstChild("KeyAttrFlags"); fn != nil {
		if flags, ok := fn.int32Array(); ok && len(flags) > 0 {
			allConst := true
			for _, f := range flags {
				if (f & 0x00000002) == 0 {
					allConst = false
					break
				}
			}
			cv.constant = allConst
		}
	}
	return cv, nil
}

func (c *fbxConverter) buildModelHierarchy() error {
	for _, id := range c.modelOrder {
		m := c.models[id]
		for _, pid := range c.ooParents[id] {
			if _, isModel := c.models[pid]; !isModel {
				continue
			}
			if pid == id {
				return fmt.Errorf("model %q (%d) is a parent of itself (cycle)", m.name, id)
			}
			if m.hasParent && m.parentID != pid {
				return fmt.Errorf("model %q (%d) has multiple Model parents (%d and %d)", m.name, id, m.parentID, pid)
			}
			m.parentID = pid
			m.hasParent = true
		}
	}
	for _, id := range c.modelOrder {
		m := c.models[id]
		if m.hasParent {
			c.models[m.parentID].children = append(c.models[m.parentID].children, id)
		}
	}

	// Cycle check + world matrix computation in FBX space.
	// 0 = unvisited, 1 = visiting, 2 = visited.
	state := make(map[int64]uint8, len(c.models))
	var visit func(id int64, parentWorld mat4f64, depth int) error
	visit = func(id int64, parentWorld mat4f64, depth int) error {
		if depth > maxFBXDepth {
			return fmt.Errorf("model hierarchy exceeds depth limit %d", maxFBXDepth)
		}
		switch state[id] {
		case 1:
			return fmt.Errorf("cycle detected in Model hierarchy at id %d", id)
		case 2:
			return fmt.Errorf("model id %d visited more than once", id)
		}
		state[id] = 1
		m := c.models[id]
		m.fbxWorld = parentWorld.mul(m.fbxLocal)
		for _, cid := range m.children {
			if err := visit(cid, m.fbxWorld, depth+1); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	ident := mat4f64Identity()
	for _, id := range c.modelOrder {
		if !c.models[id].hasParent {
			if err := visit(id, ident, 0); err != nil {
				return err
			}
		}
	}
	for _, id := range c.modelOrder {
		if state[id] != 2 {
			return fmt.Errorf("cycle detected in disconnected Model hierarchy at id %d", id)
		}
	}
	return nil
}

// --- GLB Builder & Scene Assembly ---

type fbxGLBBuilder struct {
	conv             *fbxConverter
	bin              []byte
	views            []map[string]any
	accessors        []map[string]any
	samplers         []map[string]any
	samplerMap       map[[2]int]int
	images           []map[string]any
	textures         []map[string]any
	texCache         map[string]int
	materials        []map[string]any
	matCache         map[int64]int
	meshes           []map[string]any
	nodes            []map[string]any
	skins            []map[string]any
	animations       []map[string]any
	usesTextureWebP  bool
	usesTexTransform bool

	// morphChannelMap maps BlendShapeChannel ID -> target refs across all mesh nodes sharing that geometry.
	morphChannelMap map[int64][]fbxMorphTargetRef
	// meshDefaultWeights maps gltfMeshNodeIdx -> default morph target weights.
	meshDefaultWeights map[int][]float64
}

type fbxMorphTargetRef struct {
	nodeIdx      int
	targetIdx    int
	totalTargets int
}

func (b *fbxGLBBuilder) addView(data []byte, target int) int {
	for len(b.bin)%4 != 0 {
		b.bin = append(b.bin, 0)
	}
	view := map[string]any{
		"buffer":     0,
		"byteOffset": len(b.bin),
		"byteLength": len(data),
	}
	if target != 0 {
		view["target"] = target
	}
	b.bin = append(b.bin, data...)
	b.views = append(b.views, view)
	return len(b.views) - 1
}

func (b *fbxGLBBuilder) addAccessor(data []byte, count int, typ string, component, target int) int {
	bv := b.addView(data, target)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": component,
		"count":         count,
		"type":          typ,
	})
	return len(b.accessors) - 1
}

func (b *fbxGLBBuilder) getSampler(wrapU, wrapV int) int {
	wS := int(WrapRepeat)
	if wrapU == 1 {
		wS = int(WrapClampToEdge)
	}
	wT := int(WrapRepeat)
	if wrapV == 1 {
		wT = int(WrapClampToEdge)
	}
	key := [2]int{wS, wT}
	if idx, ok := b.samplerMap[key]; ok {
		return idx
	}
	idx := len(b.samplers)
	b.samplers = append(b.samplers, map[string]any{
		"magFilter": int(FilterLinear),
		"minFilter": int(FilterLinearMipmapLinear),
		"wrapS":     wS,
		"wrapT":     wT,
	})
	b.samplerMap[key] = idx
	return idx
}

func (b *fbxGLBBuilder) addImageTexture(imgBytes []byte, mime string, wrapU, wrapV int) int {
	bv := b.addView(imgBytes, 0)
	imgIdx := len(b.images)
	b.images = append(b.images, map[string]any{
		"bufferView": bv,
		"mimeType":   mime,
	})
	samplerIdx := b.getSampler(wrapU, wrapV)
	texIdx := len(b.textures)
	if mime == "image/webp" {
		b.usesTextureWebP = true
		b.textures = append(b.textures, map[string]any{
			"sampler": samplerIdx,
			"extensions": map[string]any{
				ExtTextureWebP: map[string]any{"source": imgIdx},
			},
		})
	} else {
		b.textures = append(b.textures, map[string]any{
			"sampler": samplerIdx,
			"source":  imgIdx,
		})
	}
	return texIdx
}

func (c *fbxConverter) buildGLB() ([]byte, error) {
	b := &fbxGLBBuilder{
		conv:               c,
		samplerMap:         map[[2]int]int{},
		texCache:           map[string]int{},
		matCache:           map[int64]int{},
		morphChannelMap:    map[int64][]fbxMorphTargetRef{},
		meshDefaultWeights: map[int][]float64{},
	}

	// 1. Allocate glTF nodes for every FBX Model.
	var sceneRoots []int
	for _, id := range c.modelOrder {
		m := c.models[id]
		m.gltfNode = len(b.nodes)
		nodeObj := map[string]any{"name": m.name}
		if err := b.fillNodeTransform(nodeObj, m); err != nil {
			return nil, fmt.Errorf("model %q: %w", m.name, err)
		}
		b.nodes = append(b.nodes, nodeObj)
		if !m.hasParent {
			sceneRoots = append(sceneRoots, m.gltfNode)
		}
	}
	for _, id := range c.modelOrder {
		m := c.models[id]
		if len(m.children) > 0 {
			ch := make([]int, len(m.children))
			for i, cid := range m.children {
				ch[i] = c.models[cid].gltfNode
			}
			b.nodes[m.gltfNode]["children"] = ch
		}
	}

	// 2. Convert Geometry + Materials + Skins + BlendShapes attached to each Model.
	for _, id := range c.modelOrder {
		m := c.models[id]
		var geom *fbxGeometry
		for _, cid := range c.ooChildren[id] {
			if g, ok := c.geoms[cid]; ok {
				geom = g
				break
			}
		}
		if geom == nil || len(geom.vertices) == 0 || len(geom.polyIdx) == 0 {
			continue
		}
		if err := b.convertModelMesh(m, geom); err != nil {
			return nil, fmt.Errorf("model %q: %w", m.name, err)
		}
	}

	// 3. Convert AnimationStacks.
	if err := b.convertAnimations(); err != nil {
		return nil, err
	}

	// 4. Assemble glTF root JSON and pack into GLB binary.
	root := map[string]any{
		"asset": map[string]any{
			"version":   "2.0",
			"generator": "nsgo-dev/game FBX importer",
		},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": sceneRoots}},
		"nodes":  b.nodes,
	}
	if len(b.meshes) > 0 {
		root["meshes"] = b.meshes
	}
	if len(b.materials) > 0 {
		root["materials"] = b.materials
	}
	if len(b.textures) > 0 {
		root["textures"] = b.textures
	}
	if len(b.images) > 0 {
		root["images"] = b.images
	}
	if len(b.samplers) > 0 {
		root["samplers"] = b.samplers
	}
	if len(b.skins) > 0 {
		root["skins"] = b.skins
	}
	if len(b.animations) > 0 {
		root["animations"] = b.animations
	}
	if len(b.accessors) > 0 {
		root["accessors"] = b.accessors
	}
	if len(b.views) > 0 {
		root["bufferViews"] = b.views
	}
	if len(b.bin) > 0 {
		root["buffers"] = []any{map[string]any{"byteLength": len(b.bin)}}
	}
	var extUsed, extReq []string
	if b.usesTextureWebP {
		extUsed = append(extUsed, ExtTextureWebP)
		extReq = append(extReq, ExtTextureWebP)
	}
	if b.usesTexTransform {
		extUsed = append(extUsed, extTextureTransform)
	}
	if len(extUsed) > 0 {
		root["extensionsUsed"] = extUsed
	}
	if len(extReq) > 0 {
		root["extensionsRequired"] = extReq
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	return packGLB(jsonBytes, b.bin), nil
}

func packGLB(jsonBytes, binBytes []byte) []byte {
	// Pad JSON chunk to 4 bytes with ASCII spaces (0x20).
	jsonPad := (4 - (len(jsonBytes) % 4)) % 4
	jsonChunkLen := len(jsonBytes) + jsonPad

	totalLen := glbHeaderLen + glbChunkHdr + jsonChunkLen
	var binPad, binChunkLen int
	if len(binBytes) > 0 {
		binPad = (4 - (len(binBytes) % 4)) % 4
		binChunkLen = len(binBytes) + binPad
		totalLen += glbChunkHdr + binChunkLen
	}

	out := make([]byte, 0, totalLen)
	out = binary.LittleEndian.AppendUint32(out, glbMagic)
	out = binary.LittleEndian.AppendUint32(out, glbVersion2)
	out = binary.LittleEndian.AppendUint32(out, uint32(totalLen))

	out = binary.LittleEndian.AppendUint32(out, uint32(jsonChunkLen))
	out = binary.LittleEndian.AppendUint32(out, glbChunkJSON)
	out = append(out, jsonBytes...)
	for range jsonPad {
		out = append(out, 0x20)
	}

	if len(binBytes) > 0 {
		out = binary.LittleEndian.AppendUint32(out, uint32(binChunkLen))
		out = binary.LittleEndian.AppendUint32(out, glbChunkBIN)
		out = append(out, binBytes...)
		for range binPad {
			out = append(out, 0x00)
		}
	}
	return out
}

func (b *fbxGLBBuilder) fillNodeTransform(nodeObj map[string]any, m *fbxModel) error {
	t, q, s := extractFBXLocalTRS(b.conv.cs, m.lclT, m.rotOff, m.rotPivot, m.preRot, m.lclR, m.postRot, m.scaleOff, m.scalePivot, m.lclS, m.rotOrder)
	return setNodeTRS(nodeObj, t, q, s)
}

func setNodeTRS(nodeObj map[string]any, t [3]float64, q quatf64, s [3]float64) error {
	for i := range 3 {
		if !finite32(float32(t[i])) || !finite32(float32(s[i])) {
			return errors.New("non-finite node translation or scale")
		}
	}
	q = q.norm()
	if !finite32(float32(q.x)) || !finite32(float32(q.y)) || !finite32(float32(q.z)) || !finite32(float32(q.w)) {
		return errors.New("non-finite node rotation")
	}
	if math.Abs(t[0]) > 1e-7 || math.Abs(t[1]) > 1e-7 || math.Abs(t[2]) > 1e-7 {
		nodeObj["translation"] = []float32{float32(t[0]), float32(t[1]), float32(t[2])}
	}
	if math.Abs(q.x) > 1e-7 || math.Abs(q.y) > 1e-7 || math.Abs(q.z) > 1e-7 || math.Abs(q.w-1) > 1e-7 {
		nodeObj["rotation"] = []float32{float32(q.x), float32(q.y), float32(q.z), float32(q.w)}
	}
	if math.Abs(s[0]-1) > 1e-7 || math.Abs(s[1]-1) > 1e-7 || math.Abs(s[2]-1) > 1e-7 {
		nodeObj["scale"] = []float32{float32(s[0]), float32(s[1]), float32(s[2])}
	}
	return nil
}

// --- Material & Texture Resolution ---

type fbxResolvedTex struct {
	bytes    []byte
	mime     string
	wrapU    int
	wrapV    int
	uvScale  [2]float64
	uvOffset [2]float64
	hasUVXfm bool
	cacheKey string
}

func (b *fbxGLBBuilder) resolveFBXExternalPath(rawPath string) (string, error) {
	p := strings.ReplaceAll(strings.TrimSpace(rawPath), `\`, "/")
	if p == "" {
		return "", nil
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
		return "", fmt.Errorf("external texture path %q is not a relative path", rawPath)
	}
	baseDir := ""
	if b.conv.path != "" {
		baseDir = pathpkg.Dir(pathpkg.Clean(b.conv.path))
	}
	joined := pathpkg.Clean(pathpkg.Join(baseDir, p))
	if joined == ".." || strings.HasPrefix(joined, "../") || joined == "." || !fs.ValidPath(joined) {
		return "", fmt.Errorf("external texture path %q escapes filesystem root", rawPath)
	}
	return joined, nil
}

func (b *fbxGLBBuilder) resolveTextureData(tex *fbxTexture) (*fbxResolvedTex, error) {
	if tex == nil {
		return nil, nil
	}
	var vid *fbxVideo
	for _, cid := range b.conv.ooChildren[tex.id] {
		if v, ok := b.conv.videos[cid]; ok {
			vid = v
			break
		}
	}

	var imgBytes []byte
	var cacheKey string

	if vid != nil && len(vid.content) > 0 {
		imgBytes = vid.content
		cacheKey = fmt.Sprintf("vid:%d:%d:%d", vid.id, tex.wrapU, tex.wrapV)
	} else {
		// Prefer RelativeFilename (Video then Texture); fall back to FileName only when RelativeFilename is absent.
		extPath := ""
		if vid != nil && vid.relFile != "" {
			extPath = vid.relFile
		} else if tex.relFile != "" {
			extPath = tex.relFile
		} else if vid != nil && vid.fileName != "" {
			extPath = vid.fileName
		} else if tex.fileName != "" {
			extPath = tex.fileName
		}
		if extPath == "" {
			return nil, nil
		}
		// Always validate path safety even when fsys is nil so traversal payloads are rejected.
		resolved, err := b.resolveFBXExternalPath(extPath)
		if err != nil {
			return nil, fmt.Errorf("Texture %q: %w", tex.name, err)
		}
		if b.conv.fsys == nil {
			// Cannot read external files without fs.FS (LoadFBX / LoadFBXBytes).
			return nil, nil
		}
		remaining := b.conv.budget.limit - b.conv.budget.decodedBytes
		raw, err := readBoundedFS(b.conv.fsys, resolved, remaining)
		if err != nil {
			return nil, fmt.Errorf("Texture %q (%s): %w", tex.name, resolved, err)
		}
		if err := b.conv.budget.chargeBytes(uint64(len(raw))); err != nil {
			return nil, fmt.Errorf("Texture %q: %w", tex.name, err)
		}
		imgBytes = raw
		cacheKey = fmt.Sprintf("file:%s:%d:%d", resolved, tex.wrapU, tex.wrapV)
	}

	// Validate image format and dimensions via DecodeConfig before accepting or decoding pixels.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, fmt.Errorf("Texture %q: invalid image: %w", tex.name, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("Texture %q: invalid image dimensions %dx%d", tex.name, cfg.Width, cfg.Height)
	}
	w, h := uint64(cfg.Width), uint64(cfg.Height)
	if w > DefaultMaxDecodedBytes/4 || h > DefaultMaxDecodedBytes/4 || w*h*4 > DefaultMaxDecodedBytes {
		return nil, fmt.Errorf("Texture %q: image dimensions %dx%d exceed decoded memory limit", tex.name, cfg.Width, cfg.Height)
	}
	var mime string
	switch format {
	case "png":
		mime = "image/png"
	case "jpeg":
		mime = "image/jpeg"
	case "webp":
		mime = "image/webp"
	default:
		return nil, fmt.Errorf("Texture %q: unsupported image format %q (expected png, jpeg, or webp)", tex.name, format)
	}

	return &fbxResolvedTex{
		bytes:    imgBytes,
		mime:     mime,
		wrapU:    tex.wrapU,
		wrapV:    tex.wrapV,
		uvScale:  tex.uvScale,
		uvOffset: tex.uvOffset,
		hasUVXfm: tex.hasUVXfm,
		cacheKey: cacheKey,
	}, nil
}

func (b *fbxGLBBuilder) makeTextureInfo(texIdx int, rt *fbxResolvedTex) map[string]any {
	info := map[string]any{"index": texIdx}
	if rt == nil || !rt.hasUVXfm {
		return info
	}
	su, sv := float32(rt.uvScale[0]), float32(rt.uvScale[1])
	ou, ov := float32(rt.uvOffset[0]), float32(rt.uvOffset[1])
	gltfOffset := [2]float32{ou, 1 - sv - ov}
	gltfScale := [2]float32{su, sv}
	tt := map[string]any{}
	if gltfOffset != [2]float32{0, 0} {
		tt["offset"] = gltfOffset[:]
	}
	if gltfScale != [2]float32{1, 1} {
		tt["scale"] = gltfScale[:]
	}
	if len(tt) > 0 {
		b.usesTexTransform = true
		info["extensions"] = map[string]any{extTextureTransform: tt}
	}
	return info
}

func (b *fbxGLBBuilder) emitSingleTexture(rt *fbxResolvedTex) int {
	if idx, ok := b.texCache[rt.cacheKey]; ok {
		return idx
	}
	idx := b.addImageTexture(rt.bytes, rt.mime, rt.wrapU, rt.wrapV)
	b.texCache[rt.cacheKey] = idx
	return idx
}

func (b *fbxGLBBuilder) convertMaterial(matID int64) (int, error) {
	if idx, ok := b.matCache[matID]; ok {
		return idx, nil
	}
	m, ok := b.conv.materials[matID]
	if !ok {
		return -1, nil
	}

	// Collect OP-connected textures by FBX material property name.
	var diffTex, alphaTex, normTex, emisTex, roughTex, metalTex, occTex *fbxTexture
	roughIsShininess := false
	alphaIsTransparency := false
	for _, op := range b.conv.opByDst[matID] {
		tex, isTex := b.conv.textures[op.src]
		if !isTex {
			continue
		}
		switch op.prop {
		case "DiffuseColor", "BaseColor", "Maya|baseColor", "3dsMax|Parameters|base_color_map":
			if diffTex == nil {
				diffTex = tex
			}
		case "Opacity":
			if alphaTex == nil {
				alphaTex = tex
				alphaIsTransparency = false
			}
		case "TransparencyFactor", "TransparentColor":
			if alphaTex == nil {
				alphaTex = tex
				alphaIsTransparency = true
			}
		case "NormalMap", "Bump", "Maya|normalCamera", "3dsMax|Parameters|bump_map":
			if normTex == nil {
				normTex = tex
			}
		case "EmissiveColor", "Emissive", "Maya|emissionColor":
			if emisTex == nil {
				emisTex = tex
			}
		case "Roughness", "RoughnessFactor", "Maya|roughness", "3dsMax|Parameters|roughness_map":
			if roughTex == nil {
				roughTex = tex
			}
		case "ShininessExponent", "Shininess":
			if roughTex == nil {
				roughTex = tex
				roughIsShininess = true
			}
		case "Metallic", "MetallicFactor", "ReflectionFactor", "Maya|metallic", "3dsMax|Parameters|metalness_map":
			if metalTex == nil {
				metalTex = tex
			}
		case "AmbientOcclusion", "Occlusion":
			if occTex == nil {
				occTex = tex
			}
		}
	}

	// Compute PBR baseColorFactor, alpha, metallicFactor, roughnessFactor, emissiveFactor.
	baseColor := [3]float32{1, 1, 1}
	if m.hasDiffuse {
		df := 1.0
		if m.hasDiffFactor {
			df = m.diffuseFactor
		}
		baseColor = [3]float32{
			clamp01(float32(m.diffuse[0] * df)),
			clamp01(float32(m.diffuse[1] * df)),
			clamp01(float32(m.diffuse[2] * df)),
		}
	}

	alpha := float32(1)
	if m.hasOpacity {
		alpha = clamp01(float32(m.opacity))
	} else if m.hasTranspFact {
		tf := m.transpFactor
		if m.hasTranspColor {
			tc := max(m.transpColor[0], m.transpColor[1], m.transpColor[2])
			alpha = clamp01(float32(1.0 - tf*tc))
		} else {
			alpha = clamp01(float32(1.0 - tf))
		}
	}

	metallic := float32(0)
	if m.hasMetallic {
		metallic = clamp01(float32(m.metallic))
	}

	roughness := float32(1)
	switch {
	case m.hasRoughness:
		roughness = clamp01(float32(m.roughness))
	case m.hasShininess:
		if m.hasSpecular && max(m.specular[0], m.specular[1], m.specular[2]) == 0 {
			roughness = 1
		} else if m.hasSpecFactor && m.specularFactor == 0 {
			roughness = 1
		} else {
			sh := max(m.shininess, 0)
			roughness = clamp01(float32(math.Sqrt(2.0 / (sh + 2.0))))
		}
	case m.hasSpecular:
		sf := 1.0
		if m.hasSpecFactor {
			sf = m.specularFactor
		}
		roughness = clamp01(float32(1.0 - max(m.specular[0], m.specular[1], m.specular[2])*sf))
	}

	pbr := map[string]any{
		"baseColorFactor": []float32{baseColor[0], baseColor[1], baseColor[2], alpha},
		"metallicFactor":  metallic,
		"roughnessFactor": roughness,
	}
	out := map[string]any{
		"name":                 m.name,
		"pbrMetallicRoughness": pbr,
	}
	if alpha < 1 {
		out["alphaMode"] = string(AlphaBlend)
	}

	// Base color + optional opacity map.
	rtDiff, err := b.resolveTextureData(diffTex)
	if err != nil {
		return 0, err
	}
	rtAlpha, err := b.resolveTextureData(alphaTex)
	if err != nil {
		return 0, err
	}
	if rtAlpha != nil {
		packedIdx, activeRT, err := b.packBaseColorAlpha(rtDiff, rtAlpha, alphaIsTransparency)
		if err != nil {
			return 0, fmt.Errorf("material %q: %w", m.name, err)
		}
		pbr["baseColorTexture"] = b.makeTextureInfo(packedIdx, activeRT)
		out["alphaMode"] = string(AlphaBlend)
	} else if rtDiff != nil {
		pbr["baseColorTexture"] = b.makeTextureInfo(b.emitSingleTexture(rtDiff), rtDiff)
	}

	// Metallic + Roughness maps (packed into green=roughness, blue=metallic PNG).
	rtRough, err := b.resolveTextureData(roughTex)
	if err != nil {
		return 0, err
	}
	rtMetal, err := b.resolveTextureData(metalTex)
	if err != nil {
		return 0, err
	}
	if rtRough != nil || rtMetal != nil {
		packedIdx, activeRT, err := b.packMetallicRoughness(rtRough, rtMetal, roughIsShininess)
		if err != nil {
			return 0, fmt.Errorf("Material %q: %w", m.name, err)
		}
		pbr["metallicRoughnessTexture"] = b.makeTextureInfo(packedIdx, activeRT)
		if rtMetal != nil && !m.hasMetallic {
			pbr["metallicFactor"] = float32(1)
		}
		if rtRough != nil && !m.hasRoughness {
			pbr["roughnessFactor"] = float32(1)
		}
	}

	// Normal / Bump texture.
	if rtNorm, err := b.resolveTextureData(normTex); err != nil {
		return 0, err
	} else if rtNorm != nil {
		info := b.makeTextureInfo(b.emitSingleTexture(rtNorm), rtNorm)
		if m.hasBumpFactor && m.bumpFactor != 1 {
			info["scale"] = float32(m.bumpFactor)
		}
		out["normalTexture"] = info
	}

	// Occlusion texture.
	if rtOcc, err := b.resolveTextureData(occTex); err != nil {
		return 0, err
	} else if rtOcc != nil {
		out["occlusionTexture"] = b.makeTextureInfo(b.emitSingleTexture(rtOcc), rtOcc)
	}

	// Emissive color and texture.
	if m.hasEmissive {
		ef := 1.0
		if m.hasEmisFactor {
			ef = m.emissiveFactor
		}
		em := [3]float32{
			clamp01(float32(m.emissive[0] * ef)),
			clamp01(float32(m.emissive[1] * ef)),
			clamp01(float32(m.emissive[2] * ef)),
		}
		if em != [3]float32{} {
			out["emissiveFactor"] = em[:]
		}
	}
	if rtEmis, err := b.resolveTextureData(emisTex); err != nil {
		return 0, err
	} else if rtEmis != nil {
		out["emissiveTexture"] = b.makeTextureInfo(b.emitSingleTexture(rtEmis), rtEmis)
		if !m.hasEmissive {
			out["emissiveFactor"] = []float32{1, 1, 1}
		}
	}

	idx := len(b.materials)
	b.materials = append(b.materials, out)
	b.matCache[matID] = idx
	return idx, nil
}

func effectiveFBXTexTransform(rt *fbxResolvedTex) ([2]float64, [2]float64) {
	if rt == nil || !rt.hasUVXfm {
		return [2]float64{1, 1}, [2]float64{0, 0}
	}
	return rt.uvScale, rt.uvOffset
}

func mergeFBXTexTransforms(a, b *fbxResolvedTex, labelA, labelB string) (*fbxResolvedTex, error) {
	switch {
	case a != nil && b == nil:
		return a, nil
	case a == nil && b != nil:
		return b, nil
	case a != nil && b != nil:
		aScale, aOff := effectiveFBXTexTransform(a)
		bScale, bOff := effectiveFBXTexTransform(b)
		if aScale != bScale || aOff != bOff {
			return nil, fmt.Errorf("%s and %s have different UV transforms; glTF packs both into one texture, so their transforms must match", labelA, labelB)
		}
		if a.hasUVXfm {
			return a, nil
		}
		return b, nil
	default:
		return nil, nil
	}
}

func (b *fbxGLBBuilder) packBaseColorAlpha(rtDiff, rtAlpha *fbxResolvedTex, invertAlpha bool) (int, *fbxResolvedTex, error) {
	active, err := mergeFBXTexTransforms(rtDiff, rtAlpha, "diffuse texture", "opacity/transparency texture")
	if err != nil {
		return 0, nil, err
	}
	key := "\x00fbxBaseAlpha\x00"
	if rtDiff != nil {
		key += rtDiff.cacheKey
	}
	key += "\x00" + rtAlpha.cacheKey
	if invertAlpha {
		key += "\x00inv"
	}
	if idx, ok := b.texCache[key]; ok {
		return idx, active, nil
	}
	alphaImg, err := decodeBoundedMTLImage(rtAlpha.bytes, "")
	if err != nil {
		return 0, nil, err
	}
	bounds := alphaImg.Bounds()
	var diffImg image.Image
	if rtDiff != nil {
		diffImg, err = decodeBoundedMTLImage(rtDiff.bytes, "")
		if err != nil {
			return 0, nil, err
		}
		if diffImg.Bounds().Size() != bounds.Size() {
			return 0, nil, fmt.Errorf("opacity map %v and diffuse map %v must have the same size", bounds.Size(), diffImg.Bounds().Size())
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			a := color.GrayModel.Convert(alphaImg.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.Gray).Y
			if invertAlpha {
				a = 255 - a
			}
			if diffImg == nil {
				out.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
			} else {
				db := diffImg.Bounds()
				c := color.NRGBAModel.Convert(diffImg.At(db.Min.X+x, db.Min.Y+y)).(color.NRGBA)
				combinedA := uint8((uint16(c.A)*uint16(a) + 127) / 255)
				out.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: combinedA})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return 0, nil, err
	}
	if err := b.conv.budget.chargeBytes(uint64(buf.Len())); err != nil {
		return 0, nil, err
	}
	idx := b.addImageTexture(buf.Bytes(), "image/png", active.wrapU, active.wrapV)
	b.texCache[key] = idx
	return idx, active, nil
}

func (b *fbxGLBBuilder) packMetallicRoughness(rtRough, rtMetal *fbxResolvedTex, invertRough bool) (int, *fbxResolvedTex, error) {
	active, err := mergeFBXTexTransforms(rtRough, rtMetal, "roughness texture", "metallic texture")
	if err != nil {
		return 0, nil, err
	}
	key := "\x00fbxMetalRough\x00"
	if rtRough != nil {
		key += rtRough.cacheKey
	}
	key += "\x00"
	if rtMetal != nil {
		key += rtMetal.cacheKey
	}
	if invertRough {
		key += "\x00inv"
	}
	if idx, ok := b.texCache[key]; ok {
		return idx, active, nil
	}
	var rImg, mImg image.Image
	var bounds image.Rectangle
	if rtRough != nil {
		var err error
		rImg, err = decodeBoundedMTLImage(rtRough.bytes, "")
		if err != nil {
			return 0, nil, err
		}
		bounds = rImg.Bounds()
	}
	if rtMetal != nil {
		var err error
		mImg, err = decodeBoundedMTLImage(rtMetal.bytes, "")
		if err != nil {
			return 0, nil, err
		}
		if rImg != nil && mImg.Bounds().Size() != bounds.Size() {
			return 0, nil, fmt.Errorf("metallic map %v and roughness map %v must have the same size", mImg.Bounds().Size(), bounds.Size())
		}
		bounds = mImg.Bounds()
	}
	out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			g := uint8(255)
			if rImg != nil {
				rb := rImg.Bounds()
				g = color.GrayModel.Convert(rImg.At(rb.Min.X+x, rb.Min.Y+y)).(color.Gray).Y
				if invertRough {
					g = 255 - g
				}
			}
			bl := uint8(255)
			if mImg != nil {
				mb := mImg.Bounds()
				bl = color.GrayModel.Convert(mImg.At(mb.Min.X+x, mb.Min.Y+y)).(color.Gray).Y
			}
			out.SetNRGBA(x, y, color.NRGBA{R: 255, G: g, B: bl, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return 0, nil, err
	}
	if err := b.conv.budget.chargeBytes(uint64(buf.Len())); err != nil {
		return 0, nil, err
	}
	idx := b.addImageTexture(buf.Bytes(), "image/png", active.wrapU, active.wrapV)
	b.texCache[key] = idx
	return idx, active, nil
}

// --- Geometry, Skinning, and Morph Target Conversion ---

func fbxLayerLookupIdx(le *fbxLayerElement, ctrlPt, polyVert, poly int, elemCount int) (int, error) {
	var rawIdx int
	switch le.mapping {
	case "ByVertice", "ByVertex":
		rawIdx = ctrlPt
	case "ByPolygonVertex":
		rawIdx = polyVert
	case "ByPolygon":
		rawIdx = poly
	case "AllSame":
		rawIdx = 0
	default:
		return -1, nil
	}

	idx := rawIdx
	switch le.refType {
	case "", "Direct":
		idx = rawIdx
	case "IndexToDirect", "Index":
		if rawIdx < 0 || rawIdx >= len(le.indices) {
			return -1, fmt.Errorf("layer index %d out of range [0, %d)", rawIdx, len(le.indices))
		}
		idx = int(le.indices[rawIdx])
		if idx == -1 {
			return -1, nil
		}
	default:
		return -1, nil
	}
	if idx < 0 || idx >= elemCount {
		return -1, fmt.Errorf("layer element index %d out of range [0, %d)", idx, elemCount)
	}
	return idx, nil
}

type fbxSkinVert struct {
	joints  [4]uint16
	weights [4]float32
}

type fbxMorphShapeData struct {
	name          string
	channelID     int64
	defaultWeight float64
	posDeltas     map[int][3]float32
	normDeltas    map[int][3]float32
	hasNormals    bool
}

func (b *fbxGLBBuilder) convertModelMesh(m *fbxModel, g *fbxGeometry) error {
	c := b.conv
	numCtrlPts := len(g.vertices) / 3
	if numCtrlPts == 0 {
		return nil
	}

	// Transform vertices by G * M_geom.
	mGeom := composeFBXGeometricMatrix(m.geoT, m.geoR, m.geoS)
	mVert := c.cs.matrixG().mul(mGeom)
	flipWinding := mVert.det3() < 0
	// Use unit-scale basis B * M_geom (without meterScale) for normals and morph normal deltas,
	// falling back to B when M_geom is singular.
	mNormBasis := c.cs.matrixB().mul(mGeom)
	normMat, hasNormMat := mNormBasis.normalMat3()
	morphNormMat := normMat
	if !hasNormMat {
		normMat = c.cs.basisMat3ColMajor()
		morphNormMat = normMat
	} else {
		// Remove uniform geometric scale factor so unnormalized morph normal deltas stay unit-scaled.
		geomScale := math.Cbrt(math.Abs(mGeom.det3()))
		if geomScale > 0 && !math.IsNaN(geomScale) && !math.IsInf(geomScale, 0) {
			for i := range morphNormMat {
				morphNormMat[i] *= geomScale
			}
		}
	}

	ctrlPos := make([][3]float64, numCtrlPts)
	for i := range numCtrlPts {
		p := mVert.transformPoint([3]float64{g.vertices[i*3], g.vertices[i*3+1], g.vertices[i*3+2]})
		if !finite32(float32(p[0])) || !finite32(float32(p[1])) || !finite32(float32(p[2])) {
			return fmt.Errorf("vertex %d overflows float32 after coordinate conversion", i)
		}
		ctrlPos[i] = p
	}

	// Parse polygons from PolygonVertexIndex.
	type fbxPoly struct {
		ctrlPts   []int
		polyVerts []int
	}
	var polys []fbxPoly
	var curCtrl, curPV []int
	for pvIdx, raw := range g.polyIdx {
		endPoly := false
		cp := int(raw)
		if raw < 0 {
			endPoly = true
			cp = int(^raw)
		}
		if cp < 0 || cp >= numCtrlPts {
			return fmt.Errorf("PolygonVertexIndex[%d] references vertex %d out of range [0, %d)", pvIdx, cp, numCtrlPts)
		}
		curCtrl = append(curCtrl, cp)
		curPV = append(curPV, pvIdx)
		if endPoly {
			if len(curCtrl) < 3 {
				return fmt.Errorf("polygon %d has %d vertices (need at least 3)", len(polys), len(curCtrl))
			}
			polys = append(polys, fbxPoly{ctrlPts: curCtrl, polyVerts: curPV})
			curCtrl = nil
			curPV = nil
		}
	}
	if len(curCtrl) > 0 {
		return errors.New("unterminated polygon in PolygonVertexIndex")
	}
	if len(polys) == 0 {
		return nil
	}

	// Resolve Model's attached Materials in connection order.
	var modelMatIDs []int64
	for _, cid := range c.ooChildren[m.id] {
		if _, ok := c.materials[cid]; ok {
			modelMatIDs = append(modelMatIDs, cid)
		}
	}
	modelMatGLTF := make([]int, len(modelMatIDs))
	for i, matID := range modelMatIDs {
		mi, err := b.convertMaterial(matID)
		if err != nil {
			return err
		}
		modelMatGLTF[i] = mi
	}

	// Collect skinning (Deformer Skin + Cluster) if attached to Geometry.
	var skinVerts []fbxSkinVert
	skinIdx := -1
	for _, cid := range c.ooChildren[g.id] {
		sk, ok := c.skins[cid]
		if !ok {
			continue
		}
		var err error
		skinIdx, skinVerts, err = b.convertSkin(m, sk, numCtrlPts)
		if err != nil {
			return err
		}
		break
	}

	// Collect BlendShape morph targets if attached to Geometry.
	var morphShapes []fbxMorphShapeData
	anyMorphNormals := false
	seenBlendCh := map[int64]bool{}
	for _, cid := range c.ooChildren[g.id] {
		bs, ok := c.blends[cid]
		if !ok {
			continue
		}
		for _, chID := range c.ooChildren[bs.id] {
			if seenBlendCh[chID] {
				continue
			}
			ch, ok := c.blendChs[chID]
			if !ok {
				continue
			}
			seenBlendCh[chID] = true
			var shape *fbxShape
			for _, shID := range c.ooChildren[ch.id] {
				if sh, ok := c.shapes[shID]; ok {
					shape = sh
					break
				}
			}
			if shape == nil {
				continue
			}
			ms := fbxMorphShapeData{
				name:          ch.name,
				channelID:     ch.id,
				defaultWeight: ch.deformPercent / 100.0,
				posDeltas:     make(map[int][3]float32, len(shape.indexes)),
			}
			if ms.name == "" {
				ms.name = shape.name
			}
			if len(shape.normals) > 0 {
				ms.normDeltas = make(map[int][3]float32, len(shape.indexes))
				ms.hasNormals = true
				anyMorphNormals = true
			}
			for k, rawIdx := range shape.indexes {
				cp := int(rawIdx)
				if cp < 0 || cp >= numCtrlPts {
					return fmt.Errorf("BlendShape %q index %d out of range [0, %d)", ms.name, cp, numCtrlPts)
				}
				dp := mVert.transformDir([3]float64{
					shape.vertices[k*3],
					shape.vertices[k*3+1],
					shape.vertices[k*3+2],
				})
				dp32 := [3]float32{float32(dp[0]), float32(dp[1]), float32(dp[2])}
				if !finite32(dp32[0]) || !finite32(dp32[1]) || !finite32(dp32[2]) {
					return fmt.Errorf("BlendShape %q position delta %d overflows float32", ms.name, k)
				}
				ms.posDeltas[cp] = dp32
				if ms.hasNormals {
					dn := mulMat3f64Vec(morphNormMat, [3]float64{shape.normals[k*3], shape.normals[k*3+1], shape.normals[k*3+2]})
					dn32 := [3]float32{float32(dn[0]), float32(dn[1]), float32(dn[2])}
					if !finite32(dn32[0]) || !finite32(dn32[1]) || !finite32(dn32[2]) {
						return fmt.Errorf("BlendShape %q normal delta %d overflows float32", ms.name, k)
					}
					ms.normDeltas[cp] = dn32
				}
			}
			morphShapes = append(morphShapes, ms)
		}
	}

	// Triangulate all polygons and group triangles by material slot.
	type triCorner struct {
		cp   int
		pv   int
		poly int
	}
	type triRecord struct {
		corners [3]triCorner
		matSlot int
		smooth  int32
		areaNrm [3]float64 // unnormalized cross product (2 * area * normal)
	}

	var allTris []triRecord
	for polyIdx, poly := range polys {
		pts := make([][3]float64, len(poly.ctrlPts))
		for i, cp := range poly.ctrlPts {
			pts[i] = ctrlPos[cp]
		}
		triIdxList := triangulatePolygon(pts)
		if len(allTris)+len(triIdxList) > maxFBXTriangles {
			return fmt.Errorf("triangulated polygon count exceeds limit %d", maxFBXTriangles)
		}

		// Resolve polygon material index (-1 means unmapped / default material).
		matSlot := -1
		if len(modelMatGLTF) > 0 {
			if g.material != nil && len(g.material.i32s) > 0 {
				idx, err := fbxLayerLookupIdx(g.material, poly.ctrlPts[0], poly.polyVerts[0], polyIdx, len(g.material.i32s))
				if err != nil {
					return fmt.Errorf("LayerElementMaterial: %w", err)
				}
				if idx >= 0 {
					slot := int(g.material.i32s[idx])
					if slot >= 0 && slot < len(modelMatGLTF) {
						matSlot = slot
					}
				}
			} else {
				matSlot = 0
			}
		}

		// Resolve polygon smoothing group if present.
		var sg int32
		if g.smoothing != nil && len(g.smoothing.i32s) > 0 {
			idx, err := fbxLayerLookupIdx(g.smoothing, poly.ctrlPts[0], poly.polyVerts[0], polyIdx, len(g.smoothing.i32s))
			if err != nil {
				return fmt.Errorf("LayerElementSmoothing: %w", err)
			}
			if idx >= 0 {
				sg = g.smoothing.i32s[idx]
			}
		}

		for _, t := range triIdxList {
			a, bIdx, cIdx := t[0], t[1], t[2]
			if flipWinding {
				bIdx, cIdx = cIdx, bIdx
			}
			pa, pb, pc := ctrlPos[poly.ctrlPts[a]], ctrlPos[poly.ctrlPts[bIdx]], ctrlPos[poly.ctrlPts[cIdx]]
			ux, uy, uz := pb[0]-pa[0], pb[1]-pa[1], pb[2]-pa[2]
			vx, vy, vz := pc[0]-pa[0], pc[1]-pa[1], pc[2]-pa[2]
			cx, cy, cz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
			allTris = append(allTris, triRecord{
				corners: [3]triCorner{
					{cp: poly.ctrlPts[a], pv: poly.polyVerts[a], poly: polyIdx},
					{cp: poly.ctrlPts[bIdx], pv: poly.polyVerts[bIdx], poly: polyIdx},
					{cp: poly.ctrlPts[cIdx], pv: poly.polyVerts[cIdx], poly: polyIdx},
				},
				matSlot: matSlot,
				smooth:  sg,
				areaNrm: [3]float64{cx, cy, cz},
			})
		}
	}

	// Precompute area-weighted smooth normals per (ctrlPt, smoothingGroup) when LayerElementNormal is omitted.
	hasExplicitNormals := g.normal != nil && len(g.normal.f64s) >= 3
	type smoothKey struct {
		cp int
		sg int32
	}
	var smoothAccum map[smoothKey][3]float64
	if !hasExplicitNormals && g.smoothing != nil && len(g.smoothing.i32s) > 0 {
		smoothAccum = map[smoothKey][3]float64{}
		for _, tri := range allTris {
			if tri.smooth == 0 {
				continue
			}
			for _, cr := range tri.corners {
				k := smoothKey{cp: cr.cp, sg: tri.smooth}
				cur := smoothAccum[k]
				cur[0] += tri.areaNrm[0]
				cur[1] += tri.areaNrm[1]
				cur[2] += tri.areaNrm[2]
				smoothAccum[k] = cur
			}
		}
	}

	hasUV0 := len(g.uvs) >= 1 && len(g.uvs[0].f64s) >= 2
	hasUV1 := len(g.uvs) >= 2 && len(g.uvs[1].f64s) >= 2
	hasColor := g.color != nil && len(g.color.f64s) >= 4

	// Group triangles by material slot (in deterministic order of first appearance).
	type primGroup struct {
		matSlot int
		tris    []triRecord
	}
	groupIdxBySlot := map[int]int{}
	var groups []primGroup
	for _, tri := range allTris {
		gi, ok := groupIdxBySlot[tri.matSlot]
		if !ok {
			gi = len(groups)
			groupIdxBySlot[tri.matSlot] = gi
			groups = append(groups, primGroup{matSlot: tri.matSlot})
		}
		groups[gi].tris = append(groups[gi].tris, tri)
	}

	// Build glTF primitives.
	type vertKey struct {
		cp int
		nx uint32
		ny uint32
		nz uint32
		u0 uint32
		v0 uint32
		u1 uint32
		v1 uint32
		cr uint32
		cg uint32
		cb uint32
		ca uint32
	}
	canonBits := func(v float32) uint32 {
		if v == 0 {
			return 0
		}
		return math.Float32bits(v)
	}
	normVec3 := func(v [3]float64) [3]float32 {
		l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
		if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
			return [3]float32{0, 1, 0}
		}
		return [3]float32{float32(v[0] / l), float32(v[1] / l), float32(v[2] / l)}
	}

	const arrayBuffer, elementArrayBuffer = 34962, 34963
	var primObjs []map[string]any

	for _, grp := range groups {
		var positions [][3]float32
		var normals [][3]float32
		var uvs0, uvs1 [][2]float32
		var colors [][4]float32
		var ctrlPtOf []int
		var indices []uint32
		vertMap := map[vertKey]uint32{}

		for _, tri := range grp.tris {
			flatNrm := normVec3(tri.areaNrm)
			for _, cr := range tri.corners {
				var nrm [3]float32
				if hasExplicitNormals {
					idx, err := fbxLayerLookupIdx(g.normal, cr.cp, cr.pv, cr.poly, len(g.normal.f64s)/3)
					if err != nil {
						return fmt.Errorf("LayerElementNormal: %w", err)
					}
					if idx >= 0 {
						nv := mulMat3f64Vec(normMat, [3]float64{g.normal.f64s[idx*3], g.normal.f64s[idx*3+1], g.normal.f64s[idx*3+2]})
						nrm = normVec3(nv)
					} else {
						nrm = flatNrm
					}
				} else if tri.smooth != 0 && smoothAccum != nil {
					nrm = normVec3(smoothAccum[smoothKey{cp: cr.cp, sg: tri.smooth}])
				} else {
					nrm = flatNrm
				}

				var uv0, uv1 [2]float32
				if hasUV0 {
					idx, err := fbxLayerLookupIdx(g.uvs[0], cr.cp, cr.pv, cr.poly, len(g.uvs[0].f64s)/2)
					if err != nil {
						return fmt.Errorf("LayerElementUV[0]: %w", err)
					}
					if idx >= 0 {
						u := float32(g.uvs[0].f64s[idx*2])
						v := float32(1.0 - g.uvs[0].f64s[idx*2+1]) // flip V for glTF top-left origin
						if !finite32(u) || !finite32(v) {
							return errors.New("non-finite UV0 coordinate")
						}
						uv0 = [2]float32{u, v}
					}
				}
				if hasUV1 {
					idx, err := fbxLayerLookupIdx(g.uvs[1], cr.cp, cr.pv, cr.poly, len(g.uvs[1].f64s)/2)
					if err != nil {
						return fmt.Errorf("LayerElementUV[1]: %w", err)
					}
					if idx >= 0 {
						u := float32(g.uvs[1].f64s[idx*2])
						v := float32(1.0 - g.uvs[1].f64s[idx*2+1])
						if !finite32(u) || !finite32(v) {
							return errors.New("non-finite UV1 coordinate")
						}
						uv1 = [2]float32{u, v}
					}
				}

				var col [4]float32
				if hasColor {
					idx, err := fbxLayerLookupIdx(g.color, cr.cp, cr.pv, cr.poly, len(g.color.f64s)/4)
					if err != nil {
						return fmt.Errorf("LayerElementColor: %w", err)
					}
					if idx >= 0 {
						col = [4]float32{
							clamp01(float32(g.color.f64s[idx*4])),
							clamp01(float32(g.color.f64s[idx*4+1])),
							clamp01(float32(g.color.f64s[idx*4+2])),
							clamp01(float32(g.color.f64s[idx*4+3])),
						}
					} else {
						col = [4]float32{1, 1, 1, 1}
					}
				}

				vk := vertKey{
					cp: cr.cp,
					nx: canonBits(nrm[0]), ny: canonBits(nrm[1]), nz: canonBits(nrm[2]),
					u0: canonBits(uv0[0]), v0: canonBits(uv0[1]),
					u1: canonBits(uv1[0]), v1: canonBits(uv1[1]),
					cr: canonBits(col[0]), cg: canonBits(col[1]), cb: canonBits(col[2]), ca: canonBits(col[3]),
				}
				vIdx, exists := vertMap[vk]
				if !exists {
					if len(positions) >= maxFBXVertices {
						return fmt.Errorf("expanded vertex count exceeds limit %d", maxFBXVertices)
					}
					vIdx = uint32(len(positions))
					vertMap[vk] = vIdx
					p := ctrlPos[cr.cp]
					positions = append(positions, [3]float32{float32(p[0]), float32(p[1]), float32(p[2])})
					normals = append(normals, nrm)
					if hasUV0 {
						uvs0 = append(uvs0, uv0)
					}
					if hasUV1 {
						uvs1 = append(uvs1, uv1)
					}
					if hasColor {
						colors = append(colors, col)
					}
					ctrlPtOf = append(ctrlPtOf, cr.cp)
				}
				indices = append(indices, vIdx)
			}
		}

		// Charge emitted vertex + index buffer bytes against budget before allocating binary buffers.
		vCount := len(positions)
		if vCount == 0 || len(indices) == 0 {
			continue
		}
		perVertBytes := uint64(24) // POSITION + NORMAL
		if hasUV0 {
			perVertBytes += 8
		}
		if hasUV1 {
			perVertBytes += 8
		}
		if hasColor {
			perVertBytes += 16
		}
		if skinVerts != nil {
			perVertBytes += 24 // JOINTS_0 (8) + WEIGHTS_0 (16)
		}
		morphBytes := uint64(len(morphShapes)) * uint64(vCount) * 12
		if anyMorphNormals {
			morphBytes *= 2
		}
		if err := c.budget.chargeBytes(uint64(vCount)*perVertBytes + uint64(len(indices))*4 + morphBytes); err != nil {
			return err
		}

		posBytes := make([]byte, 0, vCount*12)
		lo, hi := positions[0], positions[0]
		for _, p := range positions {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
				posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p[k]))
			}
		}
		posAcc := b.addAccessor(posBytes, vCount, "VEC3", int(ComponentFloat), arrayBuffer)
		b.accessors[posAcc]["min"], b.accessors[posAcc]["max"] = lo[:], hi[:]

		nrmBytes := make([]byte, 0, vCount*12)
		for _, n := range normals {
			for k := range 3 {
				nrmBytes = binary.LittleEndian.AppendUint32(nrmBytes, math.Float32bits(n[k]))
			}
		}
		nrmAcc := b.addAccessor(nrmBytes, vCount, "VEC3", int(ComponentFloat), arrayBuffer)

		attrs := map[string]any{
			"POSITION": posAcc,
			"NORMAL":   nrmAcc,
		}
		if hasUV0 {
			uBytes := make([]byte, 0, vCount*8)
			for _, u := range uvs0 {
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
			}
			attrs["TEXCOORD_0"] = b.addAccessor(uBytes, vCount, "VEC2", int(ComponentFloat), arrayBuffer)
		}
		if hasUV1 {
			uBytes := make([]byte, 0, vCount*8)
			for _, u := range uvs1 {
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
			}
			attrs["TEXCOORD_1"] = b.addAccessor(uBytes, vCount, "VEC2", int(ComponentFloat), arrayBuffer)
		}
		if hasColor {
			cBytes := make([]byte, 0, vCount*16)
			for _, col := range colors {
				for k := range 4 {
					cBytes = binary.LittleEndian.AppendUint32(cBytes, math.Float32bits(col[k]))
				}
			}
			attrs["COLOR_0"] = b.addAccessor(cBytes, vCount, "VEC4", int(ComponentFloat), arrayBuffer)
		}
		if skinVerts != nil {
			jBytes := make([]byte, 0, vCount*8)
			wBytes := make([]byte, 0, vCount*16)
			for _, cp := range ctrlPtOf {
				sv := skinVerts[cp]
				for k := range 4 {
					jBytes = binary.LittleEndian.AppendUint16(jBytes, sv.joints[k])
					wBytes = binary.LittleEndian.AppendUint32(wBytes, math.Float32bits(sv.weights[k]))
				}
			}
			attrs["JOINTS_0"] = b.addAccessor(jBytes, vCount, "VEC4", int(ComponentUnsignedShort), arrayBuffer)
			attrs["WEIGHTS_0"] = b.addAccessor(wBytes, vCount, "VEC4", int(ComponentFloat), arrayBuffer)
		}

		idxBytes := make([]byte, 0, len(indices)*4)
		for _, idx := range indices {
			idxBytes = binary.LittleEndian.AppendUint32(idxBytes, idx)
		}
		idxAcc := b.addAccessor(idxBytes, len(indices), "SCALAR", int(ComponentUnsignedInt), elementArrayBuffer)

		prim := map[string]any{
			"mode":       int(ModeTriangles),
			"attributes": attrs,
			"indices":    idxAcc,
		}
		if grp.matSlot >= 0 && grp.matSlot < len(modelMatGLTF) && modelMatGLTF[grp.matSlot] >= 0 {
			prim["material"] = modelMatGLTF[grp.matSlot]
		}

		if len(morphShapes) > 0 {
			targets := make([]map[string]any, len(morphShapes))
			for ti, ms := range morphShapes {
				pBytes := make([]byte, 0, vCount*12)
				var tLo, tHi [3]float32
				for vi, cp := range ctrlPtOf {
					dp := ms.posDeltas[cp]
					if vi == 0 {
						tLo, tHi = dp, dp
					} else {
						for k := range 3 {
							tLo[k], tHi[k] = min(tLo[k], dp[k]), max(tHi[k], dp[k])
						}
					}
					for k := range 3 {
						pBytes = binary.LittleEndian.AppendUint32(pBytes, math.Float32bits(dp[k]))
					}
				}
				tpAcc := b.addAccessor(pBytes, vCount, "VEC3", int(ComponentFloat), arrayBuffer)
				b.accessors[tpAcc]["min"], b.accessors[tpAcc]["max"] = tLo[:], tHi[:]
				tMap := map[string]any{"POSITION": tpAcc}
				if anyMorphNormals {
					tnBytes := make([]byte, 0, vCount*12)
					for _, cp := range ctrlPtOf {
						dn := ms.normDeltas[cp]
						for k := range 3 {
							tnBytes = binary.LittleEndian.AppendUint32(tnBytes, math.Float32bits(dn[k]))
						}
					}
					tMap["NORMAL"] = b.addAccessor(tnBytes, vCount, "VEC3", int(ComponentFloat), arrayBuffer)
				}
				targets[ti] = tMap
			}
			prim["targets"] = targets
		}

		primObjs = append(primObjs, prim)
	}

	if len(primObjs) == 0 {
		return nil
	}

	meshName := m.name
	if meshName == "" {
		meshName = g.name
	}
	meshObj := map[string]any{
		"name":       meshName,
		"primitives": primObjs,
	}
	if len(morphShapes) > 0 {
		weights := make([]float32, len(morphShapes))
		weights64 := make([]float64, len(morphShapes))
		targetNames := make([]string, len(morphShapes))
		for ti, ms := range morphShapes {
			weights[ti] = float32(ms.defaultWeight)
			weights64[ti] = ms.defaultWeight
			targetNames[ti] = ms.name
			b.morphChannelMap[ms.channelID] = append(b.morphChannelMap[ms.channelID], fbxMorphTargetRef{
				nodeIdx:      m.gltfNode,
				targetIdx:    ti,
				totalTargets: len(morphShapes),
			})
		}
		meshObj["weights"] = weights
		meshObj["extras"] = map[string]any{"targetNames": targetNames}
		b.meshDefaultWeights[m.gltfNode] = weights64
	}

	meshIdx := len(b.meshes)
	b.meshes = append(b.meshes, meshObj)
	b.nodes[m.gltfNode]["mesh"] = meshIdx
	if skinIdx >= 0 {
		b.nodes[m.gltfNode]["skin"] = skinIdx
	}
	return nil
}

func (b *fbxGLBBuilder) convertSkin(meshModel *fbxModel, sk *fbxSkin, numCtrlPts int) (int, []fbxSkinVert, error) {
	c := b.conv
	type jointEntry struct {
		nodeIdx int
		ibm     math3d.Mat4
	}
	type infl struct {
		joint  uint16
		weight float64
	}
	perVert := make([][]infl, numCtrlPts)
	var joints []jointEntry
	jointNodeSet := map[int]bool{}
	jointSlotByNode := map[int]uint16{}
	seenClusters := map[int64]bool{}

	for _, cid := range c.ooChildren[sk.id] {
		if seenClusters[cid] {
			continue
		}
		cl, ok := c.clusters[cid]
		if !ok {
			continue
		}
		seenClusters[cid] = true
		var jointModel *fbxModel
		for _, jid := range c.ooChildren[cl.id] {
			if jm, ok := c.models[jid]; ok {
				jointModel = jm
				break
			}
		}
		if jointModel == nil || jointModel.gltfNode < 0 {
			continue
		}

		jointSlot, exists := jointSlotByNode[jointModel.gltfNode]
		if !exists {
			if len(joints) >= 65535 {
				return -1, nil, errors.New("skin joint count exceeds uint16 limit")
			}

			// IBM in FBX space = TransformLink^-1 * Transform.
			tMesh := meshModel.fbxWorld
			if cl.hasTransform {
				tMesh = cl.transform
			}
			tLink := jointModel.fbxWorld
			if cl.hasTransLink {
				tLink = cl.transformLink
			}
			invLink, ok := tLink.inverse()
			if !ok {
				return -1, nil, fmt.Errorf("cluster %q TransformLink matrix is singular", cl.name)
			}
			ibmFBX := invLink.mul(tMesh)
			ibmGLTF64 := c.cs.conjugateMatrix(ibmFBX)
			ibm32, err := ibmGLTF64.toMat4()
			if err != nil {
				return -1, nil, fmt.Errorf("cluster %q inverse bind matrix: %w", cl.name, err)
			}

			jointSlot = uint16(len(joints))
			joints = append(joints, jointEntry{nodeIdx: jointModel.gltfNode, ibm: ibm32})
			jointNodeSet[jointModel.gltfNode] = true
			jointSlotByNode[jointModel.gltfNode] = jointSlot
		}

		for k, rawIdx := range cl.indexes {
			cp := int(rawIdx)
			if cp < 0 || cp >= numCtrlPts {
				return -1, nil, fmt.Errorf("cluster %q index %d out of range [0, %d)", cl.name, cp, numCtrlPts)
			}
			w := cl.weights[k]
			if w <= 0 {
				continue
			}
			// Merge duplicate weights for the same joint slot on this control point.
			merged := false
			for j := range perVert[cp] {
				if perVert[cp][j].joint == jointSlot {
					perVert[cp][j].weight += w
					merged = true
					break
				}
			}
			if !merged {
				perVert[cp] = append(perVert[cp], infl{joint: jointSlot, weight: w})
			}
		}
	}

	if len(joints) == 0 {
		return -1, nil, nil
	}

	if err := c.budget.chargeBytes(uint64(len(joints)) * 64); err != nil {
		return -1, nil, err
	}

	skinVerts := make([]fbxSkinVert, numCtrlPts)
	for cp := range numCtrlPts {
		list := perVert[cp]
		if len(list) == 0 {
			// Bind unskinned vertices cleanly to joint 0 with weight 1.0 so glTF weights sum to 1.
			skinVerts[cp] = fbxSkinVert{weights: [4]float32{1, 0, 0, 0}}
			continue
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].weight != list[j].weight {
				return list[i].weight > list[j].weight
			}
			return list[i].joint < list[j].joint
		})
		if len(list) > 4 {
			list = list[:4]
		}
		sum := 0.0
		for _, in := range list {
			sum += in.weight
		}
		if sum <= 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
			skinVerts[cp] = fbxSkinVert{weights: [4]float32{1, 0, 0, 0}}
			continue
		}
		var sv fbxSkinVert
		for k, in := range list {
			sv.joints[k] = in.joint
			sv.weights[k] = float32(in.weight / sum)
		}
		skinVerts[cp] = sv
	}

	ibmBytes := make([]byte, 0, len(joints)*64)
	jointNodes := make([]int, len(joints))
	for i, j := range joints {
		jointNodes[i] = j.nodeIdx
		for k := range 16 {
			ibmBytes = binary.LittleEndian.AppendUint32(ibmBytes, math.Float32bits(j.ibm[k]))
		}
	}
	ibmAcc := b.addAccessor(ibmBytes, len(joints), "MAT4", int(ComponentFloat), 0)

	skinObj := map[string]any{
		"name":                sk.name,
		"joints":              jointNodes,
		"inverseBindMatrices": ibmAcc,
	}
	// Pick skeleton root if there is a clear top-most joint whose Model parent is not in the skin.
	for _, jNode := range jointNodes {
		// Find corresponding FBX Model.
		for _, id := range c.modelOrder {
			m := c.models[id]
			if m.gltfNode != jNode {
				continue
			}
			if !m.hasParent || !jointNodeSet[c.models[m.parentID].gltfNode] {
				skinObj["skeleton"] = jNode
				goto skeletonFound
			}
		}
	}
skeletonFound:
	skinIdx := len(b.skins)
	b.skins = append(b.skins, skinObj)
	return skinIdx, skinVerts, nil
}

// --- Keyframe Animation Conversion ---

type fbxAxisCurves struct {
	x, y, z *fbxAnimCurve
	def     [3]float64
}

func (ac *fbxAxisCurves) hasKeys() bool {
	return (ac.x != nil && len(ac.x.times) > 0) ||
		(ac.y != nil && len(ac.y.times) > 0) ||
		(ac.z != nil && len(ac.z.times) > 0)
}

func (ac *fbxAxisCurves) isConstant() bool {
	anyCurve := false
	for _, cv := range []*fbxAnimCurve{ac.x, ac.y, ac.z} {
		if cv != nil && len(cv.times) > 0 {
			anyCurve = true
			if !cv.constant {
				return false
			}
		}
	}
	return anyCurve
}

func sampleFBXCurve(cv *fbxAnimCurve, t, fallback float64) float64 {
	if cv == nil || len(cv.times) == 0 {
		return fallback
	}
	n := len(cv.times)
	if n == 1 || t <= cv.times[0] {
		return cv.values[0]
	}
	if t >= cv.times[n-1] {
		return cv.values[n-1]
	}
	i := sort.Search(n, func(k int) bool { return cv.times[k] > t }) - 1
	if i < 0 {
		i = 0
	}
	if i >= n-1 {
		return cv.values[n-1]
	}
	if cv.constant {
		return cv.values[i]
	}
	dt := cv.times[i+1] - cv.times[i]
	if dt <= 0 {
		return cv.values[i]
	}
	s := (t - cv.times[i]) / dt
	return cv.values[i] + (cv.values[i+1]-cv.values[i])*s
}

func mergeFBXTimes(budget *fbxBudget, curves ...*fbxAnimCurve) ([]float64, error) {
	total := 0
	for _, cv := range curves {
		if cv != nil {
			total += len(cv.times)
		}
	}
	if total == 0 {
		return nil, nil
	}
	if uint64(total)*8 > budget.limit {
		return nil, fmt.Errorf("merged animation key count %d exceeds memory limit", total)
	}
	all := make([]float64, 0, total)
	for _, cv := range curves {
		if cv != nil {
			all = append(all, cv.times...)
		}
	}
	slices.Sort(all)
	out := all[:0]
	for _, t := range all {
		if len(out) == 0 || t > out[len(out)-1] {
			out = append(out, t)
		}
	}
	if len(out) > maxFBXAnimKeys {
		return nil, fmt.Errorf("merged animation key count %d exceeds limit %d", len(out), maxFBXAnimKeys)
	}
	return out, nil
}

func (b *fbxGLBBuilder) convertAnimations() error {
	c := b.conv
	for _, stackID := range c.stackOrder {
		stack := c.animStacks[stackID]
		// Collect AnimationLayers connected to this stack (guard against cycles).
		seenLayer := map[int64]bool{}
		var layers []*fbxAnimLayer
		for _, lid := range c.ooChildren[stackID] {
			if seenLayer[lid] {
				continue
			}
			if layer, ok := c.animLayers[lid]; ok {
				seenLayer[lid] = true
				layers = append(layers, layer)
			}
		}

		type modelTrackSet struct {
			t, r, s *fbxAxisCurves
		}
		modelTracks := map[int64]*modelTrackSet{}
		var modelTrackOrder []int64
		morphTracks := map[int]map[int]*fbxAnimCurve{} // gltfNode -> targetIdx -> curve
		var morphNodeOrder []int

		seenCN := map[int64]bool{}
		minTime := math.Inf(1)
		recordCurveMin := func(cv *fbxAnimCurve) {
			if cv != nil && len(cv.times) > 0 && cv.times[0] < minTime {
				minTime = cv.times[0]
			}
		}

		for _, layer := range layers {
			for _, cnID := range c.ooChildren[layer.id] {
				if seenCN[cnID] {
					continue
				}
				cn, ok := c.curveNodes[cnID]
				if !ok {
					continue
				}
				seenCN[cnID] = true

				// Find input AnimationCurves connected to this CurveNode via OP.
				var cx, cy, cz, cDeform *fbxAnimCurve
				for _, op := range c.opByDst[cnID] {
					cv, isCurve := c.curves[op.src]
					if !isCurve {
						continue
					}
					switch op.prop {
					case "d|X":
						cx = cv
					case "d|Y":
						cy = cv
					case "d|Z":
						cz = cv
					case "d|DeformPercent":
						cDeform = cv
					}
				}

				// Find target(s) this CurveNode drives via OP.
				for _, op := range c.opBySrc[cnID] {
					if m, isModel := c.models[op.dst]; isModel {
						var def [3]float64
						switch op.prop {
						case "Lcl Translation":
							def = m.lclT
						case "Lcl Rotation":
							def = m.lclR
						case "Lcl Scaling":
							def = m.lclS
						default:
							continue
						}
						if v, ok := cn.defaults["d|X"]; ok {
							def[0] = v
						}
						if v, ok := cn.defaults["d|Y"]; ok {
							def[1] = v
						}
						if v, ok := cn.defaults["d|Z"]; ok {
							def[2] = v
						}
						ac := &fbxAxisCurves{x: cx, y: cy, z: cz, def: def}
						if !ac.hasKeys() {
							continue
						}
						recordCurveMin(cx)
						recordCurveMin(cy)
						recordCurveMin(cz)
						ts, exists := modelTracks[m.id]
						if !exists {
							ts = &modelTrackSet{}
							modelTracks[m.id] = ts
							modelTrackOrder = append(modelTrackOrder, m.id)
						}
						switch op.prop {
						case "Lcl Translation":
							if ts.t == nil {
								ts.t = ac
							}
						case "Lcl Rotation":
							if ts.r == nil {
								ts.r = ac
							}
						case "Lcl Scaling":
							if ts.s == nil {
								ts.s = ac
							}
						}
					} else if refs, isMorph := b.morphChannelMap[op.dst]; isMorph && op.prop == "DeformPercent" {
						cv := cDeform
						if cv == nil {
							// Some exporters connect a single curve via "d|X" or unnamed OP.
							for _, inOP := range c.opByDst[cnID] {
								if c2, ok := c.curves[inOP.src]; ok {
									cv = c2
									break
								}
							}
						}
						if cv == nil || len(cv.times) == 0 {
							continue
						}
						recordCurveMin(cv)
						for _, ref := range refs {
							mt, exists := morphTracks[ref.nodeIdx]
							if !exists {
								mt = map[int]*fbxAnimCurve{}
								morphTracks[ref.nodeIdx] = mt
								morphNodeOrder = append(morphNodeOrder, ref.nodeIdx)
							}
							if mt[ref.targetIdx] == nil {
								mt[ref.targetIdx] = cv
							}
						}
					}
				}
			}
		}

		timeShift := 0.0
		if !math.IsInf(minTime, 1) && minTime < 0 {
			timeShift = -minTime
		}

		var channels []map[string]any
		var samplers []map[string]any
		addChannel := func(nodeIdx int, path TargetPath, interp Interpolation, rawTimes []float64, stride int, eval func(t float64) []float32, outType string) error {
			if len(rawTimes) == 0 {
				return nil
			}
			// Charge decoded channel budget BEFORE allocating sample and output slices.
			bytesPerKey := uint64(4) + uint64(stride)*4
			if uint64(len(rawTimes)) > c.budget.limit/bytesPerKey {
				return fmt.Errorf("decoded FBX data exceeds %d byte limit", c.budget.limit)
			}
			if err := c.budget.chargeBytes(uint64(len(rawTimes)) * bytesPerKey); err != nil {
				return err
			}
			// Deduplicate times that collapse to the same float32 timestamp so glTF's strict increasing time check always holds.
			f32Times := make([]float32, 0, len(rawTimes))
			outVals := make([]float32, 0, len(rawTimes)*stride)
			for _, t := range rawTimes {
				tf := float32(t + timeShift)
				if !finite32(tf) || tf < 0 {
					return fmt.Errorf("animation %q has invalid timestamp %v", stack.name, tf)
				}
				vals := eval(t)
				for _, v := range vals {
					if !finite32(v) {
						return fmt.Errorf("animation %q has non-finite sample value", stack.name)
					}
				}
				if len(f32Times) > 0 && tf <= f32Times[len(f32Times)-1] {
					// Overwrite last sample at identical float32 time.
					copy(outVals[len(outVals)-stride:], vals)
					continue
				}
				f32Times = append(f32Times, tf)
				outVals = append(outVals, vals...)
			}
			if len(f32Times) == 0 {
				return nil
			}

			tBytes := make([]byte, 0, len(f32Times)*4)
			for _, tf := range f32Times {
				tBytes = binary.LittleEndian.AppendUint32(tBytes, math.Float32bits(tf))
			}
			inAcc := b.addAccessor(tBytes, len(f32Times), "SCALAR", int(ComponentFloat), 0)
			b.accessors[inAcc]["min"] = []float32{f32Times[0]}
			b.accessors[inAcc]["max"] = []float32{f32Times[len(f32Times)-1]}

			vBytes := make([]byte, 0, len(outVals)*4)
			for _, v := range outVals {
				vBytes = binary.LittleEndian.AppendUint32(vBytes, math.Float32bits(v))
			}
			outCount := len(f32Times)
			if outType == "SCALAR" {
				outCount = len(outVals)
			}
			outAcc := b.addAccessor(vBytes, outCount, outType, int(ComponentFloat), 0)

			samplerIdx := len(samplers)
			samplers = append(samplers, map[string]any{
				"input":         inAcc,
				"output":        outAcc,
				"interpolation": string(interp),
			})
			channels = append(channels, map[string]any{
				"sampler": samplerIdx,
				"target": map[string]any{
					"node": nodeIdx,
					"path": string(path),
				},
			})
			return nil
		}

		for _, mid := range modelTrackOrder {
			m := c.models[mid]
			ts := modelTracks[mid]
			if !m.hasPivots {
				if ts.t != nil {
					times, err := mergeFBXTimes(c.budget, ts.t.x, ts.t.y, ts.t.z)
					if err != nil {
						return err
					}
					interp := InterpolationLinear
					if ts.t.isConstant() {
						interp = InterpolationStep
					}
					err = addChannel(m.gltfNode, PathTranslation, interp, times, 3, func(t float64) []float32 {
						v := [3]float64{
							sampleFBXCurve(ts.t.x, t, ts.t.def[0]),
							sampleFBXCurve(ts.t.y, t, ts.t.def[1]),
							sampleFBXCurve(ts.t.z, t, ts.t.def[2]),
						}
						tp := c.cs.transformPoint(v)
						return []float32{float32(tp[0]), float32(tp[1]), float32(tp[2])}
					}, "VEC3")
					if err != nil {
						return err
					}
				}
				if ts.r != nil {
					times, err := mergeFBXTimes(c.budget, ts.r.x, ts.r.y, ts.r.z)
					if err != nil {
						return err
					}
					interp := InterpolationLinear
					if ts.r.isConstant() {
						interp = InterpolationStep
					}
					var prevQ quatf64
					hasPrev := false
					err = addChannel(m.gltfNode, PathRotation, interp, times, 4, func(t float64) []float32 {
						deg := [3]float64{
							sampleFBXCurve(ts.r.x, t, ts.r.def[0]),
							sampleFBXCurve(ts.r.y, t, ts.r.def[1]),
							sampleFBXCurve(ts.r.z, t, ts.r.def[2]),
						}
						q := c.cs.transformQuat(composeFBXRotation(m.preRot, deg, m.postRot, m.rotOrder))
						if hasPrev && (prevQ.x*q.x+prevQ.y*q.y+prevQ.z*q.z+prevQ.w*q.w) < 0 {
							q = quatf64{-q.x, -q.y, -q.z, -q.w}
						}
						prevQ, hasPrev = q, true
						return []float32{float32(q.x), float32(q.y), float32(q.z), float32(q.w)}
					}, "VEC4")
					if err != nil {
						return err
					}
				}
				if ts.s != nil {
					times, err := mergeFBXTimes(c.budget, ts.s.x, ts.s.y, ts.s.z)
					if err != nil {
						return err
					}
					interp := InterpolationLinear
					if ts.s.isConstant() {
						interp = InterpolationStep
					}
					err = addChannel(m.gltfNode, PathScale, interp, times, 3, func(t float64) []float32 {
						v := [3]float64{
							sampleFBXCurve(ts.s.x, t, ts.s.def[0]),
							sampleFBXCurve(ts.s.y, t, ts.s.def[1]),
							sampleFBXCurve(ts.s.z, t, ts.s.def[2]),
						}
						sv := c.cs.transformScale(v)
						return []float32{float32(sv[0]), float32(sv[1]), float32(sv[2])}
					}, "VEC3")
					if err != nil {
						return err
					}
				}
			} else {
				// Pivoted node: extract exact float64 TRS directly (handles zero/negative scale without
				// Mat4.Decompose artifacts and preserves STEP interpolation when active curves are constant).
				var allCurves []*fbxAnimCurve
				allActiveConst := true
				for _, ac := range []*fbxAxisCurves{ts.t, ts.r, ts.s} {
					if ac != nil {
						allCurves = append(allCurves, ac.x, ac.y, ac.z)
						if !ac.isConstant() {
							allActiveConst = false
						}
					}
				}
				times, err := mergeFBXTimes(c.budget, allCurves...)
				if err != nil {
					return err
				}
				if len(times) == 0 {
					continue
				}
				posInterp := InterpolationLinear
				if allActiveConst {
					posInterp = InterpolationStep
				}
				err = addChannel(m.gltfNode, PathTranslation, posInterp, times, 3, func(t float64) []float32 {
					tv := m.lclT
					if ts.t != nil {
						tv = [3]float64{
							sampleFBXCurve(ts.t.x, t, ts.t.def[0]),
							sampleFBXCurve(ts.t.y, t, ts.t.def[1]),
							sampleFBXCurve(ts.t.z, t, ts.t.def[2]),
						}
					}
					rv := m.lclR
					if ts.r != nil {
						rv = [3]float64{
							sampleFBXCurve(ts.r.x, t, ts.r.def[0]),
							sampleFBXCurve(ts.r.y, t, ts.r.def[1]),
							sampleFBXCurve(ts.r.z, t, ts.r.def[2]),
						}
					}
					sv := m.lclS
					if ts.s != nil {
						sv = [3]float64{
							sampleFBXCurve(ts.s.x, t, ts.s.def[0]),
							sampleFBXCurve(ts.s.y, t, ts.s.def[1]),
							sampleFBXCurve(ts.s.z, t, ts.s.def[2]),
						}
					}
					pos, _, _ := extractFBXLocalTRS(c.cs, tv, m.rotOff, m.rotPivot, m.preRot, rv, m.postRot, m.scaleOff, m.scalePivot, sv, m.rotOrder)
					return []float32{float32(pos[0]), float32(pos[1]), float32(pos[2])}
				}, "VEC3")
				if err != nil {
					return err
				}
				if ts.r != nil {
					rTimes, err := mergeFBXTimes(c.budget, ts.r.x, ts.r.y, ts.r.z)
					if err != nil {
						return err
					}
					rInterp := InterpolationLinear
					if ts.r.isConstant() {
						rInterp = InterpolationStep
					}
					var prevQ quatf64
					hasPrev := false
					err = addChannel(m.gltfNode, PathRotation, rInterp, rTimes, 4, func(t float64) []float32 {
						rv := [3]float64{
							sampleFBXCurve(ts.r.x, t, ts.r.def[0]),
							sampleFBXCurve(ts.r.y, t, ts.r.def[1]),
							sampleFBXCurve(ts.r.z, t, ts.r.def[2]),
						}
						q := c.cs.transformQuat(composeFBXRotation(m.preRot, rv, m.postRot, m.rotOrder))
						if hasPrev && (prevQ.x*q.x+prevQ.y*q.y+prevQ.z*q.z+prevQ.w*q.w) < 0 {
							q = quatf64{-q.x, -q.y, -q.z, -q.w}
						}
						prevQ, hasPrev = q, true
						return []float32{float32(q.x), float32(q.y), float32(q.z), float32(q.w)}
					}, "VEC4")
					if err != nil {
						return err
					}
				}
				if ts.s != nil {
					sTimes, err := mergeFBXTimes(c.budget, ts.s.x, ts.s.y, ts.s.z)
					if err != nil {
						return err
					}
					sInterp := InterpolationLinear
					if ts.s.isConstant() {
						sInterp = InterpolationStep
					}
					err = addChannel(m.gltfNode, PathScale, sInterp, sTimes, 3, func(t float64) []float32 {
						sv := [3]float64{
							sampleFBXCurve(ts.s.x, t, ts.s.def[0]),
							sampleFBXCurve(ts.s.y, t, ts.s.def[1]),
							sampleFBXCurve(ts.s.z, t, ts.s.def[2]),
						}
						s := c.cs.transformScale(sv)
						return []float32{float32(s[0]), float32(s[1]), float32(s[2])}
					}, "VEC3")
					if err != nil {
						return err
					}
				}
			}
		}

		// Morph target weight channels (DeformPercent 0..100 -> glTF weights 0..1).
		for _, nodeIdx := range morphNodeOrder {
			mt := morphTracks[nodeIdx]
			defaults := b.meshDefaultWeights[nodeIdx]
			numTargets := len(defaults)
			if numTargets == 0 {
				continue
			}
			var curves []*fbxAnimCurve
			allConst := true
			for k := range numTargets {
				if cv := mt[k]; cv != nil {
					curves = append(curves, cv)
					if !cv.constant {
						allConst = false
					}
				}
			}
			times, err := mergeFBXTimes(c.budget, curves...)
			if err != nil {
				return err
			}
			if len(times) == 0 {
				continue
			}
			interp := InterpolationLinear
			if allConst {
				interp = InterpolationStep
			}
			err = addChannel(nodeIdx, PathWeights, interp, times, numTargets, func(t float64) []float32 {
				w := make([]float32, numTargets)
				for k := range numTargets {
					if cv := mt[k]; cv != nil {
						w[k] = float32(sampleFBXCurve(cv, t, defaults[k]*100.0) / 100.0)
					} else {
						w[k] = float32(defaults[k])
					}
				}
				return w
			}, "SCALAR")
			if err != nil {
				return err
			}
		}

		if len(channels) > 0 {
			b.animations = append(b.animations, map[string]any{
				"name":     stack.name,
				"channels": channels,
				"samplers": samplers,
			})
		}
	}
	return nil
}
