package gltf

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	pathpkg "path"
	"sort"
	"strconv"
	"strings"
)

const (
	maxColladaFileBytes    = 128 << 20 // 128 MiB
	maxColladaDecodedBytes = DefaultMaxDecodedBytes / 2
	maxColladaXMLDepth     = 128
	maxColladaXMLElements  = 1_000_000
	maxColladaTextBytes    = 64 << 20
	maxColladaNodeDepth    = 64
	maxColladaInputOffset  = 64
	maxColladaStride       = 64
	maxColladaFloats       = 16_000_000
	maxColladaIndices      = 16_000_000
	maxColladaVertices     = 4_000_000
	maxColladaTriangles    = 16_000_000
	maxColladaNodes        = 250_000
)

// LoadCollada decodes a Collada (.dae) XML document from r into a validated
// glTF Document, converting units and up-axis (Y_UP, Z_UP, X_UP) to glTF
// right-handed Y-up meters. External texture files cannot be resolved without
// an fs.FS.
func LoadCollada(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil Collada reader")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxColladaFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gltf: read Collada: %w", err)
	}
	if len(data) > maxColladaFileBytes {
		return nil, fmt.Errorf("gltf: Collada exceeds %d byte limit", maxColladaFileBytes)
	}
	return importCollada(data, nil, "")
}

// LoadColladaBytes decodes a Collada (.dae) XML document from data into a
// validated glTF Document.
func LoadColladaBytes(data []byte) (*Document, error) {
	if len(data) > maxColladaFileBytes {
		return nil, fmt.Errorf("gltf: Collada exceeds %d byte limit", maxColladaFileBytes)
	}
	return importCollada(data, nil, "")
}

// LoadColladaFS reads and decodes a Collada (.dae) file at path from fsys into
// a validated glTF Document, resolving external image textures safely relative
// to path via fsys.
func LoadColladaFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxColladaFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read Collada %s: %w", path, err)
	}
	return importCollada(data, fsys, path)
}

func colladaErrPrefix(path string) string {
	if path == "" {
		return "gltf: parse Collada"
	}
	return fmt.Sprintf("gltf: parse Collada %s", path)
}

// --- Collada IR ---

type colladaDoc struct {
	meterScale   float64
	upAxis       string // "Y_UP", "Z_UP", "X_UP"
	images       map[string]string
	effects      map[string]*colladaEffect
	materials    map[string]*colladaMaterial
	geometries   map[string]*colladaGeometry
	nodesByID    map[string]*colladaNode
	visualScenes map[string]*colladaVisualScene
	sceneOrder   []string
	activeScene  string
}

type colladaColorOrTex struct {
	hasColor bool
	color    [4]float32
	texture  string // sampler2D sid or image id
}

type colladaEffect struct {
	id            string
	shader        string // lambert, phong, blinn, constant
	surfaces      map[string]string
	samplers      map[string]string
	diffuse       colladaColorOrTex
	emission      colladaColorOrTex
	specular      colladaColorOrTex
	hasShininess  bool
	shininess     float32
	hasTransp     bool
	transparent   [4]float32
	opaqueMode    string // A_ONE (default) or RGB_ZERO
	hasTranspFact bool
	transparency  float32
}

type colladaMaterial struct {
	id        string
	name      string
	effectRef string
}

type colladaSource struct {
	id         string
	floatArray []float64
	arrayID    string
	offset     int
	count      int
	stride     int
}

type colladaInput struct {
	semantic string
	source   string
	offset   int
	set      int
	hasSet   bool
}

type colladaPrim struct {
	kind     string // "triangles", "polylist", "polygons", "lines"
	material string
	count    int
	inputs   []colladaInput
	vcount   []int32
	p        []int32   // flat index stream (triangles, polylist, lines)
	polys    [][]int32 // per-polygon index lists (polygons)
}

type colladaGeometry struct {
	id       string
	name     string
	sources  map[string]*colladaSource
	vertices map[string][]colladaInput
	prims    []colladaPrim
}

type colladaInstGeom struct {
	url      string
	bindings map[string]string // material symbol -> material id
}

type colladaNode struct {
	id        string
	name      string
	transform mat4f64
	hasXfm    bool
	instGeoms []colladaInstGeom
	instNodes []string
	children  []*colladaNode
}

type colladaVisualScene struct {
	id    string
	name  string
	nodes []*colladaNode
}

func stripColladaFrag(ref string) string {
	return strings.TrimPrefix(strings.TrimSpace(ref), "#")
}

func isColladaSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

// parseColladaFloats scans whitespace-separated floats in a single pass without
// allocating an intermediate []string slice via strings.Fields.
func parseColladaFloats(s string, maxCount int, totalFloats *int) ([]float64, error) {
	var out []float64
	n := len(s)
	pos := 0
	for pos < n {
		for pos < n && isColladaSpace(s[pos]) {
			pos++
		}
		if pos >= n {
			break
		}
		start := pos
		for pos < n && !isColladaSpace(s[pos]) {
			pos++
		}
		if len(out) >= maxCount {
			return nil, fmt.Errorf("float array length exceeds limit %d", maxCount)
		}
		if totalFloats != nil {
			if *totalFloats >= maxColladaFloats {
				return nil, fmt.Errorf("total float count exceeds limit %d", maxColladaFloats)
			}
			*totalFloats++
		}
		tok := s[start:pos]
		v, err := strconv.ParseFloat(tok, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid float %q", tok)
		}
		out = append(out, v)
	}
	return out, nil
}

// parseColladaInts scans whitespace-separated int32 indices in a single pass
// without allocating an intermediate []string slice.
func parseColladaInts(s string, totalIndices *int) ([]int32, error) {
	var out []int32
	n := len(s)
	pos := 0
	for pos < n {
		for pos < n && isColladaSpace(s[pos]) {
			pos++
		}
		if pos >= n {
			break
		}
		start := pos
		for pos < n && !isColladaSpace(s[pos]) {
			pos++
		}
		if totalIndices != nil {
			if *totalIndices >= maxColladaIndices {
				return nil, fmt.Errorf("total index count exceeds limit %d", maxColladaIndices)
			}
			*totalIndices++
		}
		tok := s[start:pos]
		v, err := strconv.ParseInt(tok, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q", tok)
		}
		out = append(out, int32(v))
	}
	return out, nil
}

func colladaAttr(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func colladaAttrInt(attrs []xml.Attr, local string) (int, bool, error) {
	for _, a := range attrs {
		if a.Name.Local == local {
			v, err := strconv.Atoi(strings.TrimSpace(a.Value))
			if err != nil {
				return 0, true, fmt.Errorf("invalid integer attribute %s=%q", local, a.Value)
			}
			return v, true, nil
		}
	}
	return 0, false, nil
}

// --- Collada XML Parser ---

func parseColladaXML(data []byte) (*colladaDoc, error) {
	if len(data) == 0 {
		return nil, errors.New("empty Collada document")
	}
	xs := newSafeXMLState(bytes.NewReader(data), maxColladaXMLDepth, maxColladaXMLElements)
	doc := &colladaDoc{
		meterScale:   1.0,
		upAxis:       "Y_UP",
		images:       map[string]string{},
		effects:      map[string]*colladaEffect{},
		materials:    map[string]*colladaMaterial{},
		geometries:   map[string]*colladaGeometry{},
		nodesByID:    map[string]*colladaNode{},
		visualScenes: map[string]*colladaVisualScene{},
	}

	var totalFloats, totalIndices int
	foundRoot := false

	for {
		tok, err := xs.nextToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "COLLADA" {
			return nil, fmt.Errorf("expected <COLLADA> root element, got <%s>", se.Name.Local)
		}
		foundRoot = true
		rootDepth := xs.depth
		for xs.depth >= rootDepth {
			ct, err := xs.nextToken()
			if err != nil {
				return nil, err
			}
			ce, ok := ct.(xml.StartElement)
			if !ok {
				continue
			}
			switch ce.Name.Local {
			case "asset":
				if err := parseColladaAsset(xs, doc); err != nil {
					return nil, err
				}
			case "library_images":
				if err := parseColladaLibraryImages(xs, doc); err != nil {
					return nil, err
				}
			case "library_effects":
				if err := parseColladaLibraryEffects(xs, doc); err != nil {
					return nil, err
				}
			case "library_materials":
				if err := parseColladaLibraryMaterials(xs, doc); err != nil {
					return nil, err
				}
			case "library_geometries":
				if err := parseColladaLibraryGeometries(xs, doc, &totalFloats, &totalIndices); err != nil {
					return nil, err
				}
			case "library_nodes":
				if err := parseColladaLibraryNodes(xs, doc); err != nil {
					return nil, err
				}
			case "library_visual_scenes":
				if err := parseColladaLibraryVisualScenes(xs, doc); err != nil {
					return nil, err
				}
			case "scene":
				if err := parseColladaScene(xs, doc); err != nil {
					return nil, err
				}
			default:
				if err := xs.skipElement(); err != nil {
					return nil, err
				}
			}
		}
		break
	}
	if !foundRoot {
		return nil, errors.New("missing <COLLADA> root element")
	}
	return doc, nil
}

func parseColladaAsset(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "unit":
			if ms := colladaAttr(se.Attr, "meter"); ms != "" {
				v, err := strconv.ParseFloat(ms, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || math.IsInf(1.0/v, 0) || math.IsNaN(1.0/v) {
					return fmt.Errorf("invalid <unit meter=%q>", ms)
				}
				doc.meterScale = v
			}
			if err := xs.skipElement(); err != nil {
				return err
			}
		case "up_axis":
			txt, err := xs.readText(64)
			if err != nil {
				return err
			}
			up := strings.TrimSpace(txt)
			switch up {
			case "Y_UP", "Z_UP", "X_UP":
				doc.upAxis = up
			default:
				return fmt.Errorf("unsupported <up_axis> %q", up)
			}
		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseColladaLibraryImages(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "image" {
			if err := xs.skipElement(); err != nil {
				return err
			}
			continue
		}
		imgID := colladaAttr(se.Attr, "id")
		imgDepth := xs.depth
		var initFrom string
		for xs.depth >= imgDepth {
			ct, err := xs.nextToken()
			if err != nil {
				return err
			}
			ce, ok := ct.(xml.StartElement)
			if !ok {
				continue
			}
			if ce.Name.Local == "init_from" {
				// Supports both Collada 1.4 (<init_from>path</init_from>) and
				// Collada 1.5 (<init_from><ref>path</ref></init_from>), preferring
				// <ref> over direct text and skipping sibling elements such as <extra>.
				var directBuf strings.Builder
				var refText string
				ifd := xs.depth
				for xs.depth >= ifd {
					it, err := xs.nextToken()
					if err != nil {
						return err
					}
					switch t := it.(type) {
					case xml.StartElement:
						if t.Name.Local == "ref" {
							txt, err := xs.readText(4096)
							if err != nil {
								return err
							}
							refText = strings.TrimSpace(txt)
						} else {
							if err := xs.skipElement(); err != nil {
								return err
							}
						}
					case xml.CharData:
						if xs.depth == ifd && directBuf.Len()+len(t) <= 4096 {
							directBuf.Write(t)
						}
					}
				}
				if refText != "" {
					initFrom = refText
				} else {
					initFrom = strings.TrimSpace(directBuf.String())
				}
			} else {
				if err := xs.skipElement(); err != nil {
					return err
				}
			}
		}
		if imgID != "" && initFrom != "" {
			doc.images[imgID] = initFrom
		}
	}
	return nil
}

func parseColladaLibraryEffects(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "effect" {
			if err := xs.skipElement(); err != nil {
				return err
			}
			continue
		}
		eff := &colladaEffect{
			id:           colladaAttr(se.Attr, "id"),
			surfaces:     map[string]string{},
			samplers:     map[string]string{},
			opaqueMode:   "A_ONE",
			transparent:  [4]float32{1, 1, 1, 1},
			transparency: 1,
		}
		if err := parseColladaEffect(xs, eff); err != nil {
			return err
		}
		if eff.id != "" {
			doc.effects[eff.id] = eff
		}
	}
	return nil
}

func parseColladaEffect(xs *safeXMLState, eff *colladaEffect) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "newparam":
			if err := parseColladaNewParam(xs, se, eff); err != nil {
				return err
			}
		case "profile_COMMON":
			pd := xs.depth
			for xs.depth >= pd {
				pt, err := xs.nextToken()
				if err != nil {
					return err
				}
				pe, ok := pt.(xml.StartElement)
				if !ok {
					continue
				}
				switch pe.Name.Local {
				case "newparam":
					if err := parseColladaNewParam(xs, pe, eff); err != nil {
						return err
					}
				case "technique":
					if err := parseColladaTechnique(xs, eff); err != nil {
						return err
					}
				default:
					if err := xs.skipElement(); err != nil {
						return err
					}
				}
			}
		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseColladaNewParam(xs *safeXMLState, se xml.StartElement, eff *colladaEffect) error {
	sid := colladaAttr(se.Attr, "sid")
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		ce, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch ce.Name.Local {
		case "surface":
			sd := xs.depth
			for xs.depth >= sd {
				st, err := xs.nextToken()
				if err != nil {
					return err
				}
				sElem, ok := st.(xml.StartElement)
				if !ok {
					continue
				}
				if sElem.Name.Local == "init_from" {
					txt, err := xs.readText(1024)
					if err != nil {
						return err
					}
					if sid != "" {
						eff.surfaces[sid] = strings.TrimSpace(txt)
					}
				} else {
					if err := xs.skipElement(); err != nil {
						return err
					}
				}
			}
		case "sampler2D":
			sd := xs.depth
			for xs.depth >= sd {
				st, err := xs.nextToken()
				if err != nil {
					return err
				}
				sElem, ok := st.(xml.StartElement)
				if !ok {
					continue
				}
				if sElem.Name.Local == "source" {
					txt, err := xs.readText(1024)
					if err != nil {
						return err
					}
					if sid != "" {
						eff.samplers[sid] = strings.TrimSpace(txt)
					}
				} else {
					if err := xs.skipElement(); err != nil {
						return err
					}
				}
			}
		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseColladaTechnique(xs *safeXMLState, eff *colladaEffect) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "lambert", "phong", "blinn", "constant":
			eff.shader = se.Name.Local
			sd := xs.depth
			for xs.depth >= sd {
				st, err := xs.nextToken()
				if err != nil {
					return err
				}
				pe, ok := st.(xml.StartElement)
				if !ok {
					continue
				}
				switch pe.Name.Local {
				case "diffuse":
					v, err := parseColladaColorOrTex(xs)
					if err != nil {
						return err
					}
					eff.diffuse = v
				case "emission":
					v, err := parseColladaColorOrTex(xs)
					if err != nil {
						return err
					}
					eff.emission = v
				case "specular":
					v, err := parseColladaColorOrTex(xs)
					if err != nil {
						return err
					}
					eff.specular = v
				case "shininess":
					v, okF, err := parseColladaFloatParam(xs)
					if err != nil {
						return err
					}
					if okF {
						eff.shininess = v
						eff.hasShininess = true
					}
				case "transparent":
					if op := colladaAttr(pe.Attr, "opaque"); op != "" {
						eff.opaqueMode = op
					}
					v, err := parseColladaColorOrTex(xs)
					if err != nil {
						return err
					}
					if v.hasColor {
						eff.transparent = v.color
						eff.hasTransp = true
					}
				case "transparency":
					v, okF, err := parseColladaFloatParam(xs)
					if err != nil {
						return err
					}
					if okF {
						eff.transparency = v
						eff.hasTranspFact = true
					}
				default:
					if err := xs.skipElement(); err != nil {
						return err
					}
				}
			}
		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseColladaColorOrTex(xs *safeXMLState) (colladaColorOrTex, error) {
	var out colladaColorOrTex
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return out, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "color":
			txt, err := xs.readText(256)
			if err != nil {
				return out, err
			}
			vals, err := parseColladaFloats(txt, 4, nil)
			if err != nil || (len(vals) != 3 && len(vals) != 4) {
				return out, fmt.Errorf("invalid <color> %q", strings.TrimSpace(txt))
			}
			a := float32(1)
			if len(vals) == 4 {
				a = clamp01(float32(vals[3]))
			}
			out.hasColor = true
			out.color = [4]float32{clamp01(float32(vals[0])), clamp01(float32(vals[1])), clamp01(float32(vals[2])), a}
		case "texture":
			out.texture = colladaAttr(se.Attr, "texture")
			if err := xs.skipElement(); err != nil {
				return out, err
			}
		default:
			if err := xs.skipElement(); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func parseColladaFloatParam(xs *safeXMLState) (float32, bool, error) {
	var val float32
	var found bool
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return 0, false, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "float" {
			txt, err := xs.readText(128)
			if err != nil {
				return 0, false, err
			}
			f, err := strconv.ParseFloat(strings.TrimSpace(txt), 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return 0, false, fmt.Errorf("invalid <float> %q", strings.TrimSpace(txt))
			}
			val = float32(f)
			found = true
		} else {
			if err := xs.skipElement(); err != nil {
				return 0, false, err
			}
		}
	}
	return val, found, nil
}

func parseColladaLibraryMaterials(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "material" {
			if err := xs.skipElement(); err != nil {
				return err
			}
			continue
		}
		mat := &colladaMaterial{
			id:   colladaAttr(se.Attr, "id"),
			name: colladaAttr(se.Attr, "name"),
		}
		md := xs.depth
		for xs.depth >= md {
			ct, err := xs.nextToken()
			if err != nil {
				return err
			}
			ce, ok := ct.(xml.StartElement)
			if !ok {
				continue
			}
			if ce.Name.Local == "instance_effect" {
				mat.effectRef = stripColladaFrag(colladaAttr(ce.Attr, "url"))
			}
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
		if mat.id != "" {
			doc.materials[mat.id] = mat
		}
	}
	return nil
}

func parseColladaLibraryGeometries(xs *safeXMLState, doc *colladaDoc, totalFloats, totalIndices *int) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "geometry" {
			if err := xs.skipElement(); err != nil {
				return err
			}
			continue
		}
		geom := &colladaGeometry{
			id:       colladaAttr(se.Attr, "id"),
			name:     colladaAttr(se.Attr, "name"),
			sources:  map[string]*colladaSource{},
			vertices: map[string][]colladaInput{},
		}
		gd := xs.depth
		for xs.depth >= gd {
			ct, err := xs.nextToken()
			if err != nil {
				return err
			}
			ce, ok := ct.(xml.StartElement)
			if !ok {
				continue
			}
			if ce.Name.Local == "mesh" {
				if err := parseColladaMesh(xs, geom, totalFloats, totalIndices); err != nil {
					return fmt.Errorf("<geometry id=%q>: %w", geom.id, err)
				}
			} else {
				if err := xs.skipElement(); err != nil {
					return err
				}
			}
		}
		if geom.id != "" {
			doc.geometries[geom.id] = geom
		}
	}
	return nil
}

func parseColladaMesh(xs *safeXMLState, geom *colladaGeometry, totalFloats, totalIndices *int) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "source":
			src, err := parseColladaSource(xs, se, totalFloats)
			if err != nil {
				return err
			}
			if src.id != "" {
				geom.sources[src.id] = src
			}
		case "vertices":
			vid := colladaAttr(se.Attr, "id")
			var inputs []colladaInput
			vd := xs.depth
			for xs.depth >= vd {
				vt, err := xs.nextToken()
				if err != nil {
					return err
				}
				ve, ok := vt.(xml.StartElement)
				if !ok {
					continue
				}
				if ve.Name.Local == "input" {
					inp, err := parseColladaInputAttr(ve.Attr)
					if err != nil {
						return err
					}
					inputs = append(inputs, inp)
				}
				if err := xs.skipElement(); err != nil {
					return err
				}
			}
			if vid != "" {
				geom.vertices[vid] = inputs
			}
		case "triangles", "polylist", "polygons", "lines":
			prim, err := parseColladaPrimitive(xs, se, totalIndices)
			if err != nil {
				return err
			}
			geom.prims = append(geom.prims, prim)
		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseColladaSource(xs *safeXMLState, se xml.StartElement, totalFloats *int) (*colladaSource, error) {
	src := &colladaSource{
		id:     colladaAttr(se.Attr, "id"),
		stride: 1,
	}
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return nil, err
		}
		ce, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch ce.Name.Local {
		case "float_array":
			src.arrayID = colladaAttr(ce.Attr, "id")
			declCount, hasCount, err := colladaAttrInt(ce.Attr, "count")
			if err != nil {
				return nil, err
			}
			if hasCount && (declCount < 0 || declCount > maxColladaFloats) {
				return nil, fmt.Errorf("<float_array id=%q>: invalid count %d", src.arrayID, declCount)
			}
			txt, err := xs.readText(maxColladaTextBytes)
			if err != nil {
				return nil, err
			}
			arr, err := parseColladaFloats(txt, maxColladaFloats, totalFloats)
			if err != nil {
				return nil, fmt.Errorf("<float_array id=%q>: %w", src.arrayID, err)
			}
			src.floatArray = arr
		case "technique_common":
			td := xs.depth
			for xs.depth >= td {
				tt, err := xs.nextToken()
				if err != nil {
					return nil, err
				}
				te, ok := tt.(xml.StartElement)
				if !ok {
					continue
				}
				if te.Name.Local == "accessor" {
					cnt, _, err := colladaAttrInt(te.Attr, "count")
					if err != nil || cnt < 0 || cnt > maxColladaFloats {
						return nil, fmt.Errorf("<source id=%q>: invalid accessor count", src.id)
					}
					stride, hasStride, err := colladaAttrInt(te.Attr, "stride")
					if err != nil || (hasStride && (stride <= 0 || stride > maxColladaStride)) {
						return nil, fmt.Errorf("<source id=%q>: invalid accessor stride", src.id)
					}
					off, _, err := colladaAttrInt(te.Attr, "offset")
					if err != nil || off < 0 || off > maxColladaFloats {
						return nil, fmt.Errorf("<source id=%q>: invalid accessor offset", src.id)
					}
					paramCount := 0
					ad := xs.depth
					for xs.depth >= ad {
						at, err := xs.nextToken()
						if err != nil {
							return nil, err
						}
						ae, ok := at.(xml.StartElement)
						if !ok {
							continue
						}
						if ae.Name.Local == "param" {
							paramCount++
						}
						if err := xs.skipElement(); err != nil {
							return nil, err
						}
					}
					src.count = cnt
					src.offset = off
					if hasStride {
						src.stride = stride
					} else if paramCount > 0 {
						src.stride = paramCount
					}
				} else {
					if err := xs.skipElement(); err != nil {
						return nil, err
					}
				}
			}
		default:
			if err := xs.skipElement(); err != nil {
				return nil, err
			}
		}
	}
	if src.count == 0 && len(src.floatArray) > 0 && src.stride > 0 {
		src.count = len(src.floatArray) / src.stride
	}
	return src, nil
}

func parseColladaInputAttr(attrs []xml.Attr) (colladaInput, error) {
	inp := colladaInput{
		semantic: colladaAttr(attrs, "semantic"),
		source:   stripColladaFrag(colladaAttr(attrs, "source")),
	}
	off, _, err := colladaAttrInt(attrs, "offset")
	if err != nil || off < 0 || off > maxColladaInputOffset {
		return inp, fmt.Errorf("<input> offset must be in [0, %d]", maxColladaInputOffset)
	}
	inp.offset = off
	setVal, hasSet, err := colladaAttrInt(attrs, "set")
	if err != nil || (hasSet && setVal < 0) {
		return inp, errors.New("<input> set must be non-negative")
	}
	inp.set = setVal
	inp.hasSet = hasSet
	return inp, nil
}

func parseColladaPrimitive(xs *safeXMLState, se xml.StartElement, totalIndices *int) (colladaPrim, error) {
	cnt, _, err := colladaAttrInt(se.Attr, "count")
	if err != nil || cnt < 0 || cnt > maxColladaTriangles {
		return colladaPrim{}, fmt.Errorf("<%s>: invalid count", se.Name.Local)
	}
	prim := colladaPrim{
		kind:     se.Name.Local,
		material: colladaAttr(se.Attr, "material"),
		count:    cnt,
	}
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return prim, err
		}
		ce, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch ce.Name.Local {
		case "input":
			inp, err := parseColladaInputAttr(ce.Attr)
			if err != nil {
				return prim, err
			}
			prim.inputs = append(prim.inputs, inp)
			if err := xs.skipElement(); err != nil {
				return prim, err
			}
		case "vcount":
			txt, err := xs.readText(maxColladaTextBytes)
			if err != nil {
				return prim, err
			}
			vc, err := parseColladaInts(txt, totalIndices)
			if err != nil {
				return prim, fmt.Errorf("<vcount>: %w", err)
			}
			prim.vcount = vc
		case "p":
			txt, err := xs.readText(maxColladaTextBytes)
			if err != nil {
				return prim, err
			}
			vals, err := parseColladaInts(txt, totalIndices)
			if err != nil {
				return prim, fmt.Errorf("<p>: %w", err)
			}
			if prim.kind == "polygons" {
				prim.polys = append(prim.polys, vals)
			} else {
				prim.p = append(prim.p, vals...)
			}
		case "ph":
			// Polygon with holes: triangulate the outer <p> ring and skip <h>.
			phd := xs.depth
			for xs.depth >= phd {
				pt, err := xs.nextToken()
				if err != nil {
					return prim, err
				}
				pe, ok := pt.(xml.StartElement)
				if !ok {
					continue
				}
				if pe.Name.Local == "p" && prim.kind == "polygons" {
					txt, err := xs.readText(maxColladaTextBytes)
					if err != nil {
						return prim, err
					}
					vals, err := parseColladaInts(txt, totalIndices)
					if err != nil {
						return prim, fmt.Errorf("<ph><p>: %w", err)
					}
					prim.polys = append(prim.polys, vals)
				} else {
					if err := xs.skipElement(); err != nil {
						return prim, err
					}
				}
			}
		default:
			if err := xs.skipElement(); err != nil {
				return prim, err
			}
		}
	}
	return prim, nil
}

func parseColladaLibraryNodes(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "node" {
			if _, err := parseColladaNode(xs, se, doc); err != nil {
				return err
			}
		} else {
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseColladaLibraryVisualScenes(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "visual_scene" {
			if err := xs.skipElement(); err != nil {
				return err
			}
			continue
		}
		vs := &colladaVisualScene{
			id:   colladaAttr(se.Attr, "id"),
			name: colladaAttr(se.Attr, "name"),
		}
		vd := xs.depth
		for xs.depth >= vd {
			ct, err := xs.nextToken()
			if err != nil {
				return err
			}
			ce, ok := ct.(xml.StartElement)
			if !ok {
				continue
			}
			if ce.Name.Local == "node" {
				n, err := parseColladaNode(xs, ce, doc)
				if err != nil {
					return err
				}
				vs.nodes = append(vs.nodes, n)
			} else {
				if err := xs.skipElement(); err != nil {
					return err
				}
			}
		}
		if vs.id != "" {
			doc.visualScenes[vs.id] = vs
			doc.sceneOrder = append(doc.sceneOrder, vs.id)
		}
	}
	return nil
}

func parseColladaNode(xs *safeXMLState, se xml.StartElement, doc *colladaDoc) (*colladaNode, error) {
	node := &colladaNode{
		id:        colladaAttr(se.Attr, "id"),
		name:      colladaAttr(se.Attr, "name"),
		transform: mat4f64Identity(),
	}
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return nil, err
		}
		ce, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch ce.Name.Local {
		case "matrix":
			txt, err := xs.readText(1024)
			if err != nil {
				return nil, err
			}
			vals, err := parseColladaFloats(txt, 16, nil)
			if err != nil || len(vals) != 16 {
				return nil, fmt.Errorf("<node %q>: <matrix> requires 16 floats", node.name)
			}
			// Collada <matrix> is row-major acting on column vectors; convert to column-major.
			var m mat4f64
			for row := range 4 {
				for col := range 4 {
					m[col*4+row] = vals[row*4+col]
				}
			}
			node.transform = node.transform.mul(m)
			node.hasXfm = true
		case "translate":
			txt, err := xs.readText(256)
			if err != nil {
				return nil, err
			}
			vals, err := parseColladaFloats(txt, 3, nil)
			if err != nil || len(vals) != 3 {
				return nil, fmt.Errorf("<node %q>: <translate> requires 3 floats", node.name)
			}
			node.transform = node.transform.mul(mat4f64Translation([3]float64{vals[0], vals[1], vals[2]}))
			node.hasXfm = true
		case "scale":
			txt, err := xs.readText(256)
			if err != nil {
				return nil, err
			}
			vals, err := parseColladaFloats(txt, 3, nil)
			if err != nil || len(vals) != 3 {
				return nil, fmt.Errorf("<node %q>: <scale> requires 3 floats", node.name)
			}
			node.transform = node.transform.mul(mat4f64Scale([3]float64{vals[0], vals[1], vals[2]}))
			node.hasXfm = true
		case "rotate":
			txt, err := xs.readText(256)
			if err != nil {
				return nil, err
			}
			vals, err := parseColladaFloats(txt, 4, nil)
			if err != nil || len(vals) != 4 {
				return nil, fmt.Errorf("<node %q>: <rotate> requires 4 floats", node.name)
			}
			node.transform = node.transform.mul(colladaAxisAngleMat4(vals[0], vals[1], vals[2], vals[3]))
			node.hasXfm = true
		case "instance_geometry":
			ig := colladaInstGeom{
				url:      stripColladaFrag(colladaAttr(ce.Attr, "url")),
				bindings: map[string]string{},
			}
			igd := xs.depth
			for xs.depth >= igd {
				it, err := xs.nextToken()
				if err != nil {
					return nil, err
				}
				ie, ok := it.(xml.StartElement)
				if !ok {
					continue
				}
				if ie.Name.Local == "bind_material" {
					bmd := xs.depth
					for xs.depth >= bmd {
						bt, err := xs.nextToken()
						if err != nil {
							return nil, err
						}
						be, ok := bt.(xml.StartElement)
						if !ok {
							continue
						}
						if be.Name.Local == "instance_material" {
							sym := colladaAttr(be.Attr, "symbol")
							tgt := stripColladaFrag(colladaAttr(be.Attr, "target"))
							if sym != "" && tgt != "" {
								ig.bindings[sym] = tgt
							}
						}
						if be.Name.Local != "technique_common" {
							if err := xs.skipElement(); err != nil {
								return nil, err
							}
						}
					}
				} else {
					if err := xs.skipElement(); err != nil {
						return nil, err
					}
				}
			}
			if ig.url != "" {
				node.instGeoms = append(node.instGeoms, ig)
			}
		case "instance_node":
			if ref := stripColladaFrag(colladaAttr(ce.Attr, "url")); ref != "" {
				node.instNodes = append(node.instNodes, ref)
			}
			if err := xs.skipElement(); err != nil {
				return nil, err
			}
		case "node":
			child, err := parseColladaNode(xs, ce, doc)
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, child)
		default:
			if err := xs.skipElement(); err != nil {
				return nil, err
			}
		}
	}
	if node.id != "" {
		doc.nodesByID[node.id] = node
	}
	return node, nil
}

func parseColladaScene(xs *safeXMLState, doc *colladaDoc) error {
	d := xs.depth
	for xs.depth >= d {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "instance_visual_scene" {
			doc.activeScene = stripColladaFrag(colladaAttr(se.Attr, "url"))
		}
		if err := xs.skipElement(); err != nil {
			return err
		}
	}
	return nil
}

func colladaAxisAngleMat4(ax, ay, az, angleDeg float64) mat4f64 {
	l := math.Sqrt(ax*ax + ay*ay + az*az)
	if l < 1e-12 || math.Abs(angleDeg) < 1e-12 {
		return mat4f64Identity()
	}
	x, y, z := ax/l, ay/l, az/l
	rad := angleDeg * (math.Pi / 180.0)
	s, c := math.Sincos(rad)
	t := 1.0 - c
	// Column-major 4x4 rotation matrix.
	return mat4f64{
		t*x*x + c, t*x*y + s*z, t*x*z - s*y, 0,
		t*x*y - s*z, t*y*y + c, t*y*z + s*x, 0,
		t*x*z + s*y, t*y*z - s*x, t*z*z + c, 0,
		0, 0, 0, 1,
	}
}

// --- Collada Coordinate System & GLB Conversion ---

type colladaCoordSystem struct {
	meterScale float64
	g          mat4f64 // meterScale * B
	gInv       mat4f64 // (1/meterScale) * B^T
	b3         [9]float64
}

func buildColladaCoordSystem(upAxis string, meterScale float64) colladaCoordSystem {
	// Proper right-handed rotation matrices B (det = +1) mapping Collada axes
	// to glTF right-handed Y-up (+X right, +Y up, -Z forward).
	var b3 [9]float64 // column-major 3x3
	switch upAxis {
	case "Z_UP":
		// Rotate -90 deg around X: (x, y, z) -> (x, z, -y)
		b3 = [9]float64{
			1, 0, 0, // col 0
			0, 0, -1, // col 1
			0, 1, 0, // col 2
		}
	case "X_UP":
		// Rotate +90 deg around Z: (x, y, z) -> (-y, x, z)
		b3 = [9]float64{
			0, 1, 0, // col 0
			-1, 0, 0, // col 1
			0, 0, 1, // col 2
		}
	default: // "Y_UP"
		b3 = [9]float64{
			1, 0, 0,
			0, 1, 0,
			0, 0, 1,
		}
	}
	g := mat4f64{
		b3[0] * meterScale, b3[1] * meterScale, b3[2] * meterScale, 0,
		b3[3] * meterScale, b3[4] * meterScale, b3[5] * meterScale, 0,
		b3[6] * meterScale, b3[7] * meterScale, b3[8] * meterScale, 0,
		0, 0, 0, 1,
	}
	inv := 1.0 / meterScale
	// B^-1 = B^T
	gInv := mat4f64{
		b3[0] * inv, b3[3] * inv, b3[6] * inv, 0,
		b3[1] * inv, b3[4] * inv, b3[7] * inv, 0,
		b3[2] * inv, b3[5] * inv, b3[8] * inv, 0,
		0, 0, 0, 1,
	}
	return colladaCoordSystem{
		meterScale: meterScale,
		g:          g,
		gInv:       gInv,
		b3:         b3,
	}
}

func (cs colladaCoordSystem) transformPoint(p [3]float64) ([3]float32, error) {
	v := cs.g.transformPoint(p)
	fx, fy, fz := float32(v[0]), float32(v[1]), float32(v[2])
	if !finite32(fx) || !finite32(fy) || !finite32(fz) {
		return [3]float32{}, errors.New("transformed Collada position overflows float32")
	}
	return [3]float32{fx, fy, fz}, nil
}

func (cs colladaCoordSystem) transformNormal(n [3]float64) [3]float32 {
	v := mulMat3f64Vec(cs.b3, n)
	l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	if l < 1e-12 || math.IsNaN(l) || math.IsInf(l, 0) {
		return [3]float32{0, 1, 0}
	}
	return [3]float32{float32(v[0] / l), float32(v[1] / l), float32(v[2] / l)}
}

func (cs colladaCoordSystem) conjugateMatrix(m mat4f64) mat4f64 {
	return cs.g.mul(m).mul(cs.gInv)
}

type colladaBuilder struct {
	doc          *colladaDoc
	cs           colladaCoordSystem
	fsys         fs.FS
	path         string
	decodedBytes uint64
	totalVerts   int
	totalTris    int

	bin         []byte
	views       []map[string]any
	accessors   []map[string]any
	images      []map[string]any
	textures    []map[string]any
	imageCache  map[string]int
	materials   []map[string]any
	matCache    map[string]int
	meshes      []map[string]any
	meshCache   map[string]int
	nodes       []map[string]any
	usesUnlit   bool
	usesTexWebP bool
}

func (b *colladaBuilder) chargeBytes(n uint64) error {
	if n > maxColladaDecodedBytes || b.decodedBytes+n > maxColladaDecodedBytes {
		return fmt.Errorf("decoded Collada geometry exceeds %d byte limit", maxColladaDecodedBytes)
	}
	b.decodedBytes += n
	return nil
}

func (b *colladaBuilder) addView(data []byte, target int) int {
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

func (b *colladaBuilder) addAccessor(data []byte, count int, typ string, component, target int) int {
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    b.addView(data, target),
		"componentType": component,
		"count":         count,
		"type":          typ,
	})
	return len(b.accessors) - 1
}

// colladaImageRelPath maps a Collada <image><init_from> xs:anyURI to a slash-separated path for fs.FS lookup relative to the .dae. It decodes percent escapes and strips a file: scheme. When the URI names an absolute location (rooted path, drive letter, file:// authority, or another scheme), it returns only the base name with fallback set, so the caller looks for the image next to the .dae and skips the texture when it is absent.
func colladaImageRelPath(raw string) (rel string, fallback bool) {
	s := strings.TrimSpace(raw)
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	s = strings.ReplaceAll(s, `\`, "/")
	if len(s) >= len("file:") && strings.EqualFold(s[:len("file:")], "file:") {
		s = s[len("file:"):]
		if rest, ok := strings.CutPrefix(s, "//"); ok {
			// Drop the authority (usually empty or "localhost"); the rest is a rooted path.
			fallback = true
			s = ""
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				s = rest[i:]
			}
		}
	}
	if strings.HasPrefix(s, "/") || strings.Contains(s, ":") {
		fallback = true
	}
	if fallback {
		s = pathpkg.Base(s)
		if i := strings.LastIndexByte(s, ':'); i >= 0 {
			s = s[i+1:] // drive-relative name such as C:wood.png
		}
		if s == "" || s == "." || s == ".." || s == "/" {
			return "", true
		}
	}
	return s, fallback
}

func (b *colladaBuilder) resolveImageTexture(eff *colladaEffect, texRef string) (int, error) {
	if texRef == "" {
		return -1, nil
	}
	// Resolve sampler2D -> surface -> image ID, falling back to direct image ID.
	imgID := texRef
	if surfSID, ok := eff.samplers[imgID]; ok {
		imgID = surfSID
	}
	if initID, ok := eff.surfaces[imgID]; ok {
		imgID = initID
	}
	rawPath, ok := b.doc.images[imgID]
	if !ok {
		return -1, nil
	}
	if b.fsys == nil {
		return -1, nil
	}
	rel, fallback := colladaImageRelPath(rawPath)
	if rel == "" {
		return -1, nil
	}
	baseDir := ""
	if b.path != "" {
		baseDir = pathpkg.Dir(pathpkg.Clean(b.path))
	}
	joined := pathpkg.Clean(pathpkg.Join(baseDir, rel))
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || !fs.ValidPath(joined) {
		return -1, fmt.Errorf("image path %q escapes filesystem root", rawPath)
	}
	if ti, cached := b.imageCache[joined]; cached {
		return ti, nil
	}
	var mime, expectFmt string
	switch strings.ToLower(pathpkg.Ext(joined)) {
	case ".png":
		mime, expectFmt = "image/png", "png"
	case ".jpg", ".jpeg":
		mime, expectFmt = "image/jpeg", "jpeg"
	case ".webp":
		mime, expectFmt = "image/webp", "webp"
	default:
		return -1, fmt.Errorf("image %q must be PNG, JPEG, or WebP", rawPath)
	}
	rawBytes, err := readBoundedFS(b.fsys, joined, maxColladaDecodedBytes)
	if err != nil {
		if fallback && errors.Is(err, fs.ErrNotExist) {
			// The exporter's absolute location is outside fsys; without a copy next to the .dae the material keeps its factors.
			return -1, nil
		}
		return -1, fmt.Errorf("read Collada image %s: %w", joined, err)
	}
	if _, err := decodeBoundedMTLImage(rawBytes, expectFmt); err != nil {
		return -1, fmt.Errorf("decode Collada image %s: %w", joined, err)
	}
	if err := b.chargeBytes(uint64(len(rawBytes))); err != nil {
		return -1, err
	}
	imgIdx := len(b.images)
	b.images = append(b.images, map[string]any{
		"bufferView": b.addView(rawBytes, 0),
		"mimeType":   mime,
	})
	texIdx := len(b.textures)
	if mime == "image/webp" {
		b.usesTexWebP = true
		b.textures = append(b.textures, map[string]any{
			"extensions": map[string]any{
				ExtTextureWebP: map[string]any{"source": imgIdx},
			},
		})
	} else {
		b.textures = append(b.textures, map[string]any{"source": imgIdx})
	}
	b.imageCache[joined] = texIdx
	return texIdx, nil
}

func (b *colladaBuilder) convertMaterial(matID string) (int, error) {
	if matID == "" {
		return -1, nil
	}
	if mi, ok := b.matCache[matID]; ok {
		return mi, nil
	}
	cm, ok := b.doc.materials[matID]
	if !ok {
		return -1, nil
	}
	eff := b.doc.effects[cm.effectRef]
	name := cm.name
	if name == "" {
		name = cm.id
	}

	baseColor := [4]float32{1, 1, 1, 1}
	roughness := float32(1)
	metallic := float32(0)
	var emissive [3]float32
	hasEmissive := false
	isUnlit := false
	baseTex := -1
	emissiveTex := -1

	if eff != nil {
		if eff.diffuse.hasColor {
			baseColor = eff.diffuse.color
		}
		if eff.diffuse.texture != "" {
			ti, err := b.resolveImageTexture(eff, eff.diffuse.texture)
			if err != nil {
				return -1, err
			}
			baseTex = ti
		}
		if eff.emission.hasColor {
			emissive = [3]float32{eff.emission.color[0], eff.emission.color[1], eff.emission.color[2]}
			if emissive != [3]float32{} {
				hasEmissive = true
			}
		}
		if eff.emission.texture != "" {
			ti, err := b.resolveImageTexture(eff, eff.emission.texture)
			if err != nil {
				return -1, err
			}
			emissiveTex = ti
			if !hasEmissive && emissiveTex >= 0 {
				emissive = [3]float32{1, 1, 1}
				hasEmissive = true
			}
		}

		switch eff.shader {
		case "constant":
			isUnlit = true
			if eff.emission.hasColor {
				baseColor = eff.emission.color
			}
			if emissiveTex >= 0 && baseTex < 0 {
				baseTex = emissiveTex
			}
			// Unlit materials render baseColor directly; suppress separate
			// emissive output so brightness is not doubled.
			hasEmissive = false
			emissive = [3]float32{}
			emissiveTex = -1
		case "phong", "blinn":
			specBlack := eff.specular.hasColor && max(eff.specular.color[0], eff.specular.color[1], eff.specular.color[2]) == 0
			if specBlack {
				roughness = 1
			} else if eff.hasShininess && eff.shininess >= 0 {
				if eff.shader == "blinn" && eff.shininess <= 1 {
					roughness = clamp01(1 - eff.shininess)
				} else {
					roughness = clamp01(float32(math.Sqrt(2.0 / (float64(eff.shininess) + 2.0))))
				}
			} else if eff.specular.hasColor {
				roughness = clamp01(1 - max(eff.specular.color[0], eff.specular.color[1], eff.specular.color[2]))
			}
		default: // lambert or unspecified
			roughness = 1
		}

		if eff.hasTransp || eff.hasTranspFact {
			tFactor := clamp01(eff.transparency)
			var alpha float32
			switch eff.opaqueMode {
			case "RGB_ZERO":
				lum := 0.2126*eff.transparent[0] + 0.7152*eff.transparent[1] + 0.0722*eff.transparent[2]
				alpha = clamp01(1 - lum*tFactor)
			case "RGB_ONE":
				lum := 0.2126*eff.transparent[0] + 0.7152*eff.transparent[1] + 0.0722*eff.transparent[2]
				alpha = clamp01(lum * tFactor)
			case "A_ZERO":
				alpha = clamp01(1 - eff.transparent[3]*tFactor)
			default: // A_ONE default
				alpha = clamp01(eff.transparent[3] * tFactor)
			}
			baseColor[3] = clamp01(baseColor[3] * alpha)
		}
	}

	pbr := map[string]any{
		"baseColorFactor": []float32{baseColor[0], baseColor[1], baseColor[2], baseColor[3]},
		"metallicFactor":  metallic,
		"roughnessFactor": roughness,
	}
	if baseTex >= 0 {
		pbr["baseColorTexture"] = map[string]any{"index": baseTex}
	}
	matObj := map[string]any{
		"name":                 name,
		"pbrMetallicRoughness": pbr,
	}
	if hasEmissive {
		matObj["emissiveFactor"] = emissive[:]
	}
	if emissiveTex >= 0 {
		matObj["emissiveTexture"] = map[string]any{"index": emissiveTex}
	}
	if baseColor[3] < 1 {
		matObj["alphaMode"] = "BLEND"
	}
	if isUnlit {
		b.usesUnlit = true
		matObj["extensions"] = map[string]any{"KHR_materials_unlit": map[string]any{}}
	}

	mi := len(b.materials)
	b.materials = append(b.materials, matObj)
	b.matCache[matID] = mi
	return mi, nil
}

func (s *colladaSource) readVec(index, width int) ([]float64, error) {
	if s == nil {
		return nil, errors.New("nil Collada source")
	}
	if width <= 0 || s.stride < width {
		return nil, fmt.Errorf("source %q stride %d is smaller than required width %d", s.id, s.stride, width)
	}
	if s.offset < 0 || index < 0 || index >= s.count {
		return nil, fmt.Errorf("source %q index %d out of range [0, %d)", s.id, index, s.count)
	}
	arrLen := uint64(len(s.floatArray))
	uIdx := uint64(index)
	uStride := uint64(s.stride)
	uOff := uint64(s.offset)
	uWidth := uint64(width)
	if uIdx > arrLen/uStride {
		return nil, fmt.Errorf("source %q element %d out of float_array bounds", s.id, index)
	}
	start := uOff + uIdx*uStride
	end := start + uWidth
	if start < uOff || end < start || end > arrLen {
		return nil, fmt.Errorf("source %q element %d out of float_array bounds", s.id, index)
	}
	return s.floatArray[int(start):int(end)], nil
}

type colladaResolvedInput struct {
	src    *colladaSource
	offset int
}

type colladaPrimInputs struct {
	stride int
	pos    *colladaResolvedInput
	norm   *colladaResolvedInput
	uv0    *colladaResolvedInput
	uv1    *colladaResolvedInput
	color  *colladaResolvedInput
}

func resolveColladaPrimInputs(geom *colladaGeometry, prim colladaPrim) (*colladaPrimInputs, error) {
	res := &colladaPrimInputs{}
	maxOff := -1
	assign := func(sem, srcID string, off int, set int, hasSet bool) error {
		src, ok := geom.sources[srcID]
		if !ok {
			return fmt.Errorf("missing <source id=%q> for semantic %s", srcID, sem)
		}
		ri := &colladaResolvedInput{src: src, offset: off}
		switch sem {
		case "POSITION":
			if res.pos == nil {
				res.pos = ri
			}
		case "NORMAL":
			if res.norm == nil {
				res.norm = ri
			}
		case "TEXCOORD":
			if (!hasSet && res.uv0 == nil) || (hasSet && set == 0 && res.uv0 == nil) {
				res.uv0 = ri
			} else if (hasSet && set == 1 && res.uv1 == nil) || (!hasSet && res.uv1 == nil) {
				res.uv1 = ri
			}
		case "COLOR":
			if res.color == nil {
				res.color = ri
			}
		}
		return nil
	}

	for _, inp := range prim.inputs {
		if inp.offset > maxOff {
			maxOff = inp.offset
		}
		if inp.semantic == "VERTEX" {
			vInputs, ok := geom.vertices[inp.source]
			if !ok {
				return nil, fmt.Errorf("missing <vertices id=%q>", inp.source)
			}
			for _, vi := range vInputs {
				if err := assign(vi.semantic, vi.source, inp.offset, vi.set, vi.hasSet); err != nil {
					return nil, err
				}
			}
		} else {
			switch inp.semantic {
			case "POSITION", "NORMAL", "TEXCOORD", "COLOR":
				if err := assign(inp.semantic, inp.source, inp.offset, inp.set, inp.hasSet); err != nil {
					return nil, err
				}
			}
		}
	}
	if maxOff < 0 || res.pos == nil {
		return nil, errors.New("primitive has no POSITION input")
	}
	res.stride = maxOff + 1
	return res, nil
}

func (b *colladaBuilder) buildMesh(geomID string, bindings map[string]string) (int, error) {
	geom, ok := b.doc.geometries[geomID]
	if !ok {
		return -1, fmt.Errorf("missing <geometry id=%q>", geomID)
	}

	// Build deterministic cache key for (geomID, material bindings).
	var keyBuf strings.Builder
	keyBuf.WriteString(geomID)
	if len(bindings) > 0 {
		syms := make([]string, 0, len(bindings))
		for s := range bindings {
			syms = append(syms, s)
		}
		sort.Strings(syms)
		for _, s := range syms {
			keyBuf.WriteByte(0)
			keyBuf.WriteString(s)
			keyBuf.WriteByte('=')
			keyBuf.WriteString(bindings[s])
		}
	}
	cacheKey := keyBuf.String()
	if mi, cached := b.meshCache[cacheKey]; cached {
		return mi, nil
	}

	primsOut := make([]map[string]any, 0, len(geom.prims))
	for _, prim := range geom.prims {
		if prim.count == 0 {
			continue
		}
		outPrim, err := b.buildPrimitive(geom, prim, bindings)
		if err != nil {
			return -1, fmt.Errorf("geometry %q: %w", geomID, err)
		}
		if outPrim != nil {
			primsOut = append(primsOut, outPrim)
		}
	}
	if len(primsOut) == 0 {
		return -1, nil
	}
	meshName := geom.name
	if meshName == "" {
		meshName = geom.id
	}
	mi := len(b.meshes)
	b.meshes = append(b.meshes, map[string]any{
		"name":       meshName,
		"primitives": primsOut,
	})
	b.meshCache[cacheKey] = mi
	return mi, nil
}

func (b *colladaBuilder) buildPrimitive(geom *colladaGeometry, prim colladaPrim, bindings map[string]string) (map[string]any, error) {
	ri, err := resolveColladaPrimInputs(geom, prim)
	if err != nil {
		return nil, err
	}

	// Resolve material symbol -> material ID -> glTF material index.
	matID := ""
	if prim.material != "" {
		if bound, ok := bindings[prim.material]; ok {
			matID = bound
		} else if _, direct := b.doc.materials[prim.material]; direct {
			matID = prim.material
		}
	}
	matIdx, err := b.convertMaterial(matID)
	if err != nil {
		return nil, err
	}

	type vertTuple struct {
		pos  int
		norm int
		uv0  int
		uv1  int
		col  int
	}
	readTuple := func(pSlice []int32, base int) vertTuple {
		t := vertTuple{
			pos:  int(pSlice[base+ri.pos.offset]),
			norm: -1,
			uv0:  -1,
			uv1:  -1,
			col:  -1,
		}
		if ri.norm != nil {
			t.norm = int(pSlice[base+ri.norm.offset])
		}
		if ri.uv0 != nil {
			t.uv0 = int(pSlice[base+ri.uv0.offset])
		}
		if ri.uv1 != nil {
			t.uv1 = int(pSlice[base+ri.uv1.offset])
		}
		if ri.color != nil {
			t.col = int(pSlice[base+ri.color.offset])
		}
		return t
	}

	var (
		positions [][3]float32
		normals   [][3]float32
		uv0s      [][2]float32
		uv1s      [][2]float32
		colors    [][4]float32
		indices   []uint32
	)

	decodeAttrs := func(t vertTuple) (pos [3]float32, norm [3]float32, uv0 [2]float32, uv1 [2]float32, col [4]float32, err error) {
		pv, err := ri.pos.src.readVec(t.pos, 3)
		if err != nil {
			return pos, norm, uv0, uv1, col, err
		}
		pos, err = b.cs.transformPoint([3]float64{pv[0], pv[1], pv[2]})
		if err != nil {
			return pos, norm, uv0, uv1, col, err
		}
		if ri.norm != nil {
			nv, err := ri.norm.src.readVec(t.norm, 3)
			if err != nil {
				return pos, norm, uv0, uv1, col, err
			}
			norm = b.cs.transformNormal([3]float64{nv[0], nv[1], nv[2]})
		}
		if ri.uv0 != nil {
			uv, err := ri.uv0.src.readVec(t.uv0, 2)
			if err != nil {
				return pos, norm, uv0, uv1, col, err
			}
			u, v := float32(uv[0]), float32(1.0-uv[1])
			if !finite32(u) || !finite32(v) {
				return pos, norm, uv0, uv1, col, errors.New("non-finite TEXCOORD_0")
			}
			uv0 = [2]float32{u, v}
		}
		if ri.uv1 != nil {
			uv, err := ri.uv1.src.readVec(t.uv1, 2)
			if err != nil {
				return pos, norm, uv0, uv1, col, err
			}
			u, v := float32(uv[0]), float32(1.0-uv[1])
			if !finite32(u) || !finite32(v) {
				return pos, norm, uv0, uv1, col, errors.New("non-finite TEXCOORD_1")
			}
			uv1 = [2]float32{u, v}
		}
		if ri.color != nil {
			w := min(ri.color.src.stride, 4)
			if w < 3 {
				return pos, norm, uv0, uv1, col, fmt.Errorf("COLOR source %q stride %d < 3", ri.color.src.id, ri.color.src.stride)
			}
			cv, err := ri.color.src.readVec(t.col, w)
			if err != nil {
				return pos, norm, uv0, uv1, col, err
			}
			a := float32(1)
			if w == 4 {
				a = clamp01(float32(cv[3]))
			}
			col = [4]float32{clamp01(float32(cv[0])), clamp01(float32(cv[1])), clamp01(float32(cv[2])), a}
		}
		return pos, norm, uv0, uv1, col, nil
	}

	isLines := prim.kind == "lines"
	needFlatNormals := !isLines && ri.norm == nil
	vertMap := map[vertTuple]uint32{}

	bytesPerVert := uint64(12)
	if !isLines {
		bytesPerVert += 12 // NORMAL
	}
	if ri.uv0 != nil {
		bytesPerVert += 8
	}
	if ri.uv1 != nil {
		bytesPerVert += 8
	}
	if ri.color != nil {
		bytesPerVert += 16
	}

	appendVert := func(pos, norm [3]float32, uv0, uv1 [2]float32, col [4]float32) (uint32, error) {
		b.totalVerts++
		if b.totalVerts > maxColladaVertices {
			return 0, fmt.Errorf("vertex count exceeds limit %d", maxColladaVertices)
		}
		if err := b.chargeBytes(bytesPerVert); err != nil {
			return 0, err
		}
		idx := uint32(len(positions))
		positions = append(positions, pos)
		if !isLines {
			normals = append(normals, norm)
		}
		if ri.uv0 != nil {
			uv0s = append(uv0s, uv0)
		}
		if ri.uv1 != nil {
			uv1s = append(uv1s, uv1)
		}
		if ri.color != nil {
			colors = append(colors, col)
		}
		return idx, nil
	}

	emitVertexDedup := func(t vertTuple) (uint32, error) {
		if idx, ok := vertMap[t]; ok {
			return idx, nil
		}
		pos, norm, uv0, uv1, col, err := decodeAttrs(t)
		if err != nil {
			return 0, err
		}
		idx, err := appendVert(pos, norm, uv0, uv1, col)
		if err != nil {
			return 0, err
		}
		vertMap[t] = idx
		return idx, nil
	}

	emitTriangle := func(t0, t1, t2 vertTuple) error {
		b.totalTris++
		if b.totalTris > maxColladaTriangles {
			return fmt.Errorf("triangle count exceeds limit %d", maxColladaTriangles)
		}
		if err := b.chargeBytes(12); err != nil {
			return err
		}
		if needFlatNormals {
			p0, _, u00, u10, c0, err := decodeAttrs(t0)
			if err != nil {
				return err
			}
			p1, _, u01, u11, c1, err := decodeAttrs(t1)
			if err != nil {
				return err
			}
			p2, _, u02, u12, c2, err := decodeAttrs(t2)
			if err != nil {
				return err
			}
			fn := faceNormal(p0, p1, p2)
			i0, err := appendVert(p0, fn, u00, u10, c0)
			if err != nil {
				return err
			}
			i1, err := appendVert(p1, fn, u01, u11, c1)
			if err != nil {
				return err
			}
			i2, err := appendVert(p2, fn, u02, u12, c2)
			if err != nil {
				return err
			}
			indices = append(indices, i0, i1, i2)
			return nil
		}
		i0, err := emitVertexDedup(t0)
		if err != nil {
			return err
		}
		i1, err := emitVertexDedup(t1)
		if err != nil {
			return err
		}
		i2, err := emitVertexDedup(t2)
		if err != nil {
			return err
		}
		indices = append(indices, i0, i1, i2)
		return nil
	}

	emitPolygon := func(tuples []vertTuple) error {
		n := len(tuples)
		if n < 3 {
			return fmt.Errorf("polygon has %d vertices (need at least 3)", n)
		}
		if n == 3 {
			return emitTriangle(tuples[0], tuples[1], tuples[2])
		}
		pts := make([][3]float64, n)
		for i, t := range tuples {
			pv, err := ri.pos.src.readVec(t.pos, 3)
			if err != nil {
				return err
			}
			pts[i] = [3]float64{pv[0], pv[1], pv[2]}
		}
		tris := triangulatePolygon(pts)
		for _, tri := range tris {
			if err := emitTriangle(tuples[tri[0]], tuples[tri[1]], tuples[tri[2]]); err != nil {
				return err
			}
		}
		return nil
	}

	switch prim.kind {
	case "triangles":
		uStride := uint64(ri.stride)
		need := uint64(prim.count) * 3 * uStride
		if uint64(len(prim.p)) < need {
			return nil, fmt.Errorf("<triangles> has %d indices, need %d", len(prim.p), need)
		}
		for i := range prim.count {
			base := int(uint64(i) * 3 * uStride)
			t0 := readTuple(prim.p, base)
			t1 := readTuple(prim.p, base+ri.stride)
			t2 := readTuple(prim.p, base+2*ri.stride)
			if err := emitTriangle(t0, t1, t2); err != nil {
				return nil, err
			}
		}

	case "polylist":
		if len(prim.vcount) < prim.count {
			return nil, fmt.Errorf("<polylist> vcount has %d entries, need %d", len(prim.vcount), prim.count)
		}
		cursor := 0
		var tuples []vertTuple
		for i := range prim.count {
			vc := int(prim.vcount[i])
			if vc < 3 || vc > 65536 {
				return nil, fmt.Errorf("<polylist> polygon %d has invalid vertex count %d", i, vc)
			}
			step := uint64(vc) * uint64(ri.stride)
			if step > uint64(len(prim.p)-cursor) {
				return nil, fmt.Errorf("<polylist> truncated index stream at polygon %d", i)
			}
			tuples = tuples[:0]
			for k := range vc {
				tuples = append(tuples, readTuple(prim.p, cursor+k*ri.stride))
			}
			cursor += int(step)
			if err := emitPolygon(tuples); err != nil {
				return nil, err
			}
		}

	case "polygons":
		if len(prim.polys) == 0 {
			return nil, nil
		}
		var tuples []vertTuple
		for pi, poly := range prim.polys {
			if len(poly) == 0 || len(poly)%ri.stride != 0 {
				return nil, fmt.Errorf("<polygons> face %d index count %d is not a multiple of stride %d", pi, len(poly), ri.stride)
			}
			vc := len(poly) / ri.stride
			if vc < 3 || vc > 65536 {
				return nil, fmt.Errorf("<polygons> face %d has invalid vertex count %d", pi, vc)
			}
			tuples = tuples[:0]
			for k := range vc {
				tuples = append(tuples, readTuple(poly, k*ri.stride))
			}
			if err := emitPolygon(tuples); err != nil {
				return nil, err
			}
		}

	case "lines":
		uStride := uint64(ri.stride)
		need := uint64(prim.count) * 2 * uStride
		if uint64(len(prim.p)) < need {
			return nil, fmt.Errorf("<lines> has %d indices, need %d", len(prim.p), need)
		}
		for i := range prim.count {
			if err := b.chargeBytes(8); err != nil {
				return nil, err
			}
			base := int(uint64(i) * 2 * uStride)
			i0, err := emitVertexDedup(readTuple(prim.p, base))
			if err != nil {
				return nil, err
			}
			i1, err := emitVertexDedup(readTuple(prim.p, base+ri.stride))
			if err != nil {
				return nil, err
			}
			indices = append(indices, i0, i1)
		}
	}

	if len(positions) == 0 || len(indices) == 0 {
		return nil, nil
	}

	const arrayBuffer, elementArrayBuffer, floatComp, uint32Comp = 34962, 34963, 5126, 5125
	posBytes := make([]byte, 0, len(positions)*12)
	lo, hi := positions[0], positions[0]
	for _, p := range positions {
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
			posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p[k]))
		}
	}
	posAcc := b.addAccessor(posBytes, len(positions), "VEC3", floatComp, arrayBuffer)
	b.accessors[posAcc]["min"] = lo[:]
	b.accessors[posAcc]["max"] = hi[:]

	attrs := map[string]any{"POSITION": posAcc}
	if len(normals) > 0 {
		nBytes := make([]byte, 0, len(normals)*12)
		for _, n := range normals {
			for k := range 3 {
				nBytes = binary.LittleEndian.AppendUint32(nBytes, math.Float32bits(n[k]))
			}
		}
		attrs["NORMAL"] = b.addAccessor(nBytes, len(normals), "VEC3", floatComp, arrayBuffer)
	}
	if len(uv0s) > 0 {
		uBytes := make([]byte, 0, len(uv0s)*8)
		for _, u := range uv0s {
			uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
			uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
		}
		attrs["TEXCOORD_0"] = b.addAccessor(uBytes, len(uv0s), "VEC2", floatComp, arrayBuffer)
	}
	if len(uv1s) > 0 {
		uBytes := make([]byte, 0, len(uv1s)*8)
		for _, u := range uv1s {
			uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
			uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
		}
		attrs["TEXCOORD_1"] = b.addAccessor(uBytes, len(uv1s), "VEC2", floatComp, arrayBuffer)
	}
	if len(colors) > 0 {
		cBytes := make([]byte, 0, len(colors)*16)
		for _, c := range colors {
			for k := range 4 {
				cBytes = binary.LittleEndian.AppendUint32(cBytes, math.Float32bits(c[k]))
			}
		}
		attrs["COLOR_0"] = b.addAccessor(cBytes, len(colors), "VEC4", floatComp, arrayBuffer)
	}

	idxBytes := make([]byte, 0, len(indices)*4)
	for _, idx := range indices {
		idxBytes = binary.LittleEndian.AppendUint32(idxBytes, idx)
	}
	idxAcc := b.addAccessor(idxBytes, len(indices), "SCALAR", uint32Comp, elementArrayBuffer)

	mode := int(ModeTriangles)
	if isLines {
		mode = int(ModeLines)
	}
	out := map[string]any{
		"attributes": attrs,
		"indices":    idxAcc,
		"mode":       mode,
	}
	if matIdx >= 0 {
		out["material"] = matIdx
	}
	return out, nil
}

func (b *colladaBuilder) buildNode(cn *colladaNode, visiting map[string]bool, depth int) (int, error) {
	if depth > maxColladaNodeDepth {
		return -1, fmt.Errorf("node hierarchy exceeds depth limit %d", maxColladaNodeDepth)
	}
	if len(b.nodes) >= maxColladaNodes {
		return -1, fmt.Errorf("node count exceeds limit %d", maxColladaNodes)
	}
	if cn.id != "" {
		if visiting[cn.id] {
			return -1, fmt.Errorf("cycle detected in Collada node hierarchy at %q", cn.id)
		}
		visiting[cn.id] = true
		defer delete(visiting, cn.id)
	}

	name := cn.name
	if name == "" {
		name = cn.id
	}
	nodeObj := map[string]any{}
	if name != "" {
		nodeObj["name"] = name
	}
	if cn.hasXfm {
		conj := b.cs.conjugateMatrix(cn.transform)
		if !isMat4f64Identity(conj) {
			m32, err := conj.toMat4()
			if err != nil {
				return -1, err
			}
			nodeObj["matrix"] = m32[:]
		}
	}

	nodeIdx := len(b.nodes)
	b.nodes = append(b.nodes, nodeObj)

	var children []int

	// Attach geometry instances (first directly on nodeObj, extras as child nodes).
	attachedPrimary := false
	for _, ig := range cn.instGeoms {
		mi, err := b.buildMesh(ig.url, ig.bindings)
		if err != nil {
			return -1, err
		}
		if mi < 0 {
			continue
		}
		if !attachedPrimary {
			b.nodes[nodeIdx]["mesh"] = mi
			attachedPrimary = true
		} else {
			if len(b.nodes) >= maxColladaNodes {
				return -1, fmt.Errorf("node count exceeds limit %d", maxColladaNodes)
			}
			extraIdx := len(b.nodes)
			b.nodes = append(b.nodes, map[string]any{
				"name": ig.url,
				"mesh": mi,
			})
			children = append(children, extraIdx)
		}
	}

	// Expand <instance_node> references with cycle detection.
	for _, refID := range cn.instNodes {
		target, ok := b.doc.nodesByID[refID]
		if !ok {
			return -1, fmt.Errorf("missing <instance_node url=#%s>", refID)
		}
		childIdx, err := b.buildNode(target, visiting, depth+1)
		if err != nil {
			return -1, err
		}
		children = append(children, childIdx)
	}

	// Recurse into direct child <node> elements.
	for _, child := range cn.children {
		childIdx, err := b.buildNode(child, visiting, depth+1)
		if err != nil {
			return -1, err
		}
		children = append(children, childIdx)
	}

	if len(children) > 0 {
		b.nodes[nodeIdx]["children"] = children
	}
	return nodeIdx, nil
}

func importCollada(data []byte, fsys fs.FS, path string) (*Document, error) {
	prefix := colladaErrPrefix(path)
	cdoc, err := parseColladaXML(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}

	var vs *colladaVisualScene
	if cdoc.activeScene != "" {
		var ok bool
		vs, ok = cdoc.visualScenes[cdoc.activeScene]
		if !ok {
			return nil, fmt.Errorf("%s: missing visual_scene %q", prefix, cdoc.activeScene)
		}
	} else if len(cdoc.sceneOrder) > 0 {
		vs = cdoc.visualScenes[cdoc.sceneOrder[0]]
	}

	b := &colladaBuilder{
		doc:        cdoc,
		cs:         buildColladaCoordSystem(cdoc.upAxis, cdoc.meterScale),
		fsys:       fsys,
		path:       path,
		imageCache: map[string]int{},
		matCache:   map[string]int{},
		meshCache:  map[string]int{},
	}

	var sceneRoots []int
	visiting := map[string]bool{}
	if vs != nil {
		for _, rootNode := range vs.nodes {
			idx, err := b.buildNode(rootNode, visiting, 0)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", prefix, err)
			}
			sceneRoots = append(sceneRoots, idx)
		}
	} else if len(cdoc.geometries) > 0 {
		// Fallback when <library_visual_scenes> is absent: instantiate all geometries in sorted ID order.
		ids := make([]string, 0, len(cdoc.geometries))
		for id := range cdoc.geometries {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			mi, err := b.buildMesh(id, nil)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", prefix, err)
			}
			if mi < 0 {
				continue
			}
			ni := len(b.nodes)
			b.nodes = append(b.nodes, map[string]any{"name": id, "mesh": mi})
			sceneRoots = append(sceneRoots, ni)
		}
	}

	if len(b.meshes) == 0 {
		return nil, fmt.Errorf("%s: Collada document contains no geometry", prefix)
	}

	root := map[string]any{
		"asset":       map[string]any{"version": "2.0", "generator": "nsgo-dev/game Collada importer"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": sceneRoots}},
		"nodes":       b.nodes,
		"meshes":      b.meshes,
		"accessors":   b.accessors,
		"bufferViews": b.views,
		"buffers":     []any{map[string]any{"byteLength": len(b.bin)}},
	}
	if len(b.materials) > 0 {
		root["materials"] = b.materials
	}
	if len(b.images) > 0 {
		root["images"] = b.images
		root["textures"] = b.textures
	}
	var extUsed, extReq []string
	if b.usesUnlit {
		extUsed = append(extUsed, "KHR_materials_unlit")
	}
	if b.usesTexWebP {
		extUsed = append(extUsed, ExtTextureWebP)
		extReq = append(extReq, ExtTextureWebP)
	}
	if len(extUsed) > 0 {
		root["extensionsUsed"] = extUsed
	}
	if len(extReq) > 0 {
		root["extensionsRequired"] = extReq
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	glb := packGLB(jsonBytes, b.bin)
	doc, err := Load(glb, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	return doc, nil
}
