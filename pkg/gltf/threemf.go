package gltf

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"sort"
	"strconv"
	"strings"
)

const (
	max3MFFileBytes         = 128 << 20 // 128 MiB compressed container
	max3MFZipEntries        = 4096
	max3MFEntryBytes        = 64 << 20 // 64 MiB single XML entry
	max3MFTotalUncompressed = 128 << 20
	max3MFDecodedBytes      = DefaultMaxDecodedBytes / 2
	max3MFXMLDepth          = 64
	max3MFXMLElements       = 2_000_000
	max3MFComponentDepth    = 64
	max3MFVertices          = 4_000_000
	max3MFTriangles         = 16_000_000
	max3MFNodes             = 250_000

	relType3MFModel = "http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"
)

// Load3MF decodes a 3MF (.3mf) Open Packaging Conventions archive from r into
// a validated glTF Document. Model units are scaled to meters (default
// millimeter = 0.001 m).
func Load3MF(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil 3MF reader")
	}
	data, err := io.ReadAll(io.LimitReader(r, max3MFFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gltf: read 3MF: %w", err)
	}
	if len(data) > max3MFFileBytes {
		return nil, fmt.Errorf("gltf: 3MF exceeds %d byte limit", max3MFFileBytes)
	}
	return import3MF(data, "")
}

// Load3MFBytes decodes a 3MF (.3mf) archive from data into a validated glTF
// Document.
func Load3MFBytes(data []byte) (*Document, error) {
	if len(data) > max3MFFileBytes {
		return nil, fmt.Errorf("gltf: 3MF exceeds %d byte limit", max3MFFileBytes)
	}
	return import3MF(data, "")
}

// Load3MFFS reads and decodes a 3MF (.3mf) file at path from fsys into a
// validated glTF Document.
func Load3MFFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, max3MFFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read 3MF %s: %w", path, err)
	}
	return import3MF(data, path)
}

func threeMFErrPrefix(path string) string {
	if path == "" {
		return "gltf: parse 3MF"
	}
	return fmt.Sprintf("gltf: parse 3MF %s", path)
}

// newSafeXMLDecoder returns a strict XML decoder with custom entity expansion
// disabled. Callers should read tokens through nextSafeXMLToken so DOCTYPE and
// ENTITY directives and excessive nesting depth are rejected immediately.
func newSafeXMLDecoder(r io.Reader) *xml.Decoder {
	dec := xml.NewDecoder(r)
	dec.Strict = true
	dec.Entity = map[string]string{}
	return dec
}

type safeXMLState struct {
	dec         *xml.Decoder
	depth       int
	maxDepth    int
	elements    int
	maxElements int
}

func newSafeXMLState(r io.Reader, maxDepth, maxElements int) *safeXMLState {
	return &safeXMLState{
		dec:         newSafeXMLDecoder(r),
		maxDepth:    maxDepth,
		maxElements: maxElements,
	}
}

func (s *safeXMLState) nextToken() (xml.Token, error) {
	tok, err := s.dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case xml.Directive:
		upper := bytes.ToUpper([]byte(t))
		if bytes.Contains(upper, []byte("DOCTYPE")) || bytes.Contains(upper, []byte("ENTITY")) {
			return nil, errors.New("XML DOCTYPE/ENTITY declarations are not allowed")
		}
	case xml.StartElement:
		s.depth++
		if s.depth > s.maxDepth {
			return nil, fmt.Errorf("XML nesting depth exceeds limit %d", s.maxDepth)
		}
		s.elements++
		if s.elements > s.maxElements {
			return nil, fmt.Errorf("XML element count exceeds limit %d", s.maxElements)
		}
	case xml.EndElement:
		s.depth--
	}
	return tok, nil
}

func (s *safeXMLState) skipElement() error {
	startDepth := s.depth
	for s.depth >= startDepth {
		if _, err := s.nextToken(); err != nil {
			return err
		}
	}
	return nil
}

func (s *safeXMLState) readText(maxBytes int) (string, error) {
	startDepth := s.depth
	var buf strings.Builder
	for s.depth >= startDepth {
		tok, err := s.nextToken()
		if err != nil {
			return "", err
		}
		if cd, ok := tok.(xml.CharData); ok {
			if buf.Len()+len(cd) > maxBytes {
				return "", fmt.Errorf("XML text node exceeds %d byte limit", maxBytes)
			}
			buf.Write(cd)
		}
	}
	return buf.String(), nil
}

// --- 3MF OPC Archive & Data Structures ---

type threeMFArchive struct {
	exact             map[string]*zip.File
	lower             map[string]*zip.File
	totalUncompressed uint64
}

func open3MFArchive(data []byte) (*threeMFArchive, error) {
	if len(data) == 0 {
		return nil, errors.New("empty 3MF archive")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid ZIP container: %w", err)
	}
	if len(zr.File) == 0 {
		return nil, errors.New("empty 3MF ZIP container")
	}
	if len(zr.File) > max3MFZipEntries {
		return nil, fmt.Errorf("ZIP entry count %d exceeds limit %d", len(zr.File), max3MFZipEntries)
	}
	a := &threeMFArchive{
		exact: make(map[string]*zip.File, len(zr.File)),
		lower: make(map[string]*zip.File, len(zr.File)),
	}
	for _, f := range zr.File {
		norm, ok := normalize3MFPartPath(f.Name)
		if !ok {
			continue
		}
		a.exact[norm] = f
		a.lower[strings.ToLower(norm)] = f
	}
	return a, nil
}

func normalize3MFPartPath(raw string) (string, bool) {
	p := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	p = strings.TrimPrefix(p, "/")
	if p == "" || strings.Contains(p, ":") {
		return "", false
	}
	clean := pathpkg.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}

func (a *threeMFArchive) readPart(partPath string) ([]byte, bool, error) {
	norm, ok := normalize3MFPartPath(partPath)
	if !ok {
		return nil, false, fmt.Errorf("invalid 3MF part path %q", partPath)
	}
	f, found := a.exact[norm]
	if !found {
		f, found = a.lower[strings.ToLower(norm)]
	}
	if !found {
		return nil, false, nil
	}
	if f.UncompressedSize64 > max3MFEntryBytes {
		return nil, true, fmt.Errorf("part %q uncompressed size %d exceeds %d byte limit", norm, f.UncompressedSize64, max3MFEntryBytes)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, true, fmt.Errorf("open part %q: %w", norm, err)
	}
	defer rc.Close()

	remaining := uint64(max3MFTotalUncompressed)
	if a.totalUncompressed >= remaining {
		return nil, true, fmt.Errorf("cumulative uncompressed ZIP size exceeds %d byte limit", max3MFTotalUncompressed)
	}
	remaining -= a.totalUncompressed
	entryLimit := uint64(max3MFEntryBytes)
	if remaining < entryLimit {
		entryLimit = remaining
	}
	raw, err := io.ReadAll(io.LimitReader(rc, int64(entryLimit)+1))
	if err != nil {
		return nil, true, fmt.Errorf("read part %q: %w", norm, err)
	}
	if uint64(len(raw)) > entryLimit {
		return nil, true, fmt.Errorf("part %q exceeds uncompressed size limit", norm)
	}
	a.totalUncompressed += uint64(len(raw))
	return raw, true, nil
}

func parse3MFRelsModelPath(relsData []byte) (string, error) {
	xs := newSafeXMLState(bytes.NewReader(relsData), 16, 4096)
	for {
		tok, err := xs.nextToken()
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("parse _rels/.rels: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		var typ, target string
		for _, attr := range se.Attr {
			switch attr.Name.Local {
			case "Type":
				typ = strings.TrimSpace(attr.Value)
			case "Target":
				target = strings.TrimSpace(attr.Value)
			}
		}
		if typ == relType3MFModel && target != "" {
			norm, ok := normalize3MFPartPath(target)
			if !ok {
				return "", fmt.Errorf("invalid 3D model relationship target %q", target)
			}
			return norm, nil
		}
	}
}

type threeMFBaseMaterial struct {
	name  string
	color [4]float32 // linear RGBA
}

type threeMFResourceKind int

const (
	threeMFResUnknown threeMFResourceKind = iota
	threeMFResBaseMaterials
	threeMFResColorGroup
)

type threeMFResource struct {
	kind      threeMFResourceKind
	materials []threeMFBaseMaterial
	colors    [][4]float32 // linear RGBA
}

type threeMFTriangle struct {
	v1, v2, v3 uint32
	hasPID     bool
	pid        int
	hasP1      bool
	p1, p2, p3 int
}

type threeMFComponent struct {
	objectID     int
	path         string // optional external part path (Production Extension p:path)
	hasTransform bool
	transform    mat4f64 // column-major, translation already in meters
}

type threeMFObject struct {
	id         int
	name       string
	objType    string
	hasPID     bool
	pid        int
	hasPIndex  bool
	pindex     int
	vertices   [][3]float32 // already scaled to meters
	triangles  []threeMFTriangle
	components []threeMFComponent
	hasMesh    bool
}

type threeMFBuildItem struct {
	objectID     int
	path         string // optional Production Extension p:path
	partNumber   string
	hasTransform bool
	transform    mat4f64 // column-major, translation already in meters
}

type threeMFModelPart struct {
	partPath   string
	unitScale  float64
	resources  map[int]*threeMFResource
	objects    map[int]*threeMFObject
	buildItems []threeMFBuildItem
}

func threeMFUnitScale(unit string) (float64, error) {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "", "millimeter":
		return 0.001, nil
	case "micron":
		return 1e-6, nil
	case "centimeter":
		return 0.01, nil
	case "inch":
		return 0.0254, nil
	case "foot":
		return 0.3048, nil
	case "meter":
		return 1.0, nil
	default:
		return 0, fmt.Errorf("unsupported 3MF unit %q", unit)
	}
}

// parse3MFHexColor parses a 3MF sRGB color (#RRGGBB or #RRGGBBAA) into linear
// RGBA floats suitable for glTF baseColorFactor and COLOR_0.
func parse3MFHexColor(s string) ([4]float32, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "#") || (len(s) != 7 && len(s) != 9) {
		return [4]float32{}, fmt.Errorf("invalid 3MF color %q (want #RRGGBB or #RRGGBBAA)", s)
	}
	hexVal, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return [4]float32{}, fmt.Errorf("invalid 3MF color %q: %w", s, err)
	}
	var r, g, b, a uint8
	if len(s) == 7 {
		r = uint8((hexVal >> 16) & 0xff)
		g = uint8((hexVal >> 8) & 0xff)
		b = uint8(hexVal & 0xff)
		a = 255
	} else {
		r = uint8((hexVal >> 24) & 0xff)
		g = uint8((hexVal >> 16) & 0xff)
		b = uint8((hexVal >> 8) & 0xff)
		a = uint8(hexVal & 0xff)
	}
	return [4]float32{
		float32(srgbToLinear(float64(r) / 255.0)),
		float32(srgbToLinear(float64(g) / 255.0)),
		float32(srgbToLinear(float64(b) / 255.0)),
		float32(a) / 255.0,
	}, nil
}

// parse3MFTransform parses a 3MF 3x4 row-vector affine matrix:
//
//	m00 m01 m02 m10 m11 m12 m20 m21 m22 m30 m31 m32
//
// where [x' y' z' 1] = [x y z 1] * M, and converts it to a glTF column-major
// 4x4 matrix with translation scaled by unitScale into meters.
func parse3MFTransform(s string, unitScale float64) (mat4f64, error) {
	fields := strings.Fields(s)
	if len(fields) != 12 {
		return mat4f64{}, fmt.Errorf("3MF transform expects 12 numbers, got %d", len(fields))
	}
	var v [12]float64
	for i, f := range fields {
		x, err := strconv.ParseFloat(f, 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return mat4f64{}, fmt.Errorf("invalid 3MF transform number %q", f)
		}
		v[i] = x
	}
	// Column-major glTF matrix for column vector p' = M_col * p:
	//   col 0: (m00, m01, m02, 0)
	//   col 1: (m10, m11, m12, 0)
	//   col 2: (m20, m21, m22, 0)
	//   col 3: (m30*s, m31*s, m32*s, 1)
	return mat4f64{
		v[0], v[1], v[2], 0,
		v[3], v[4], v[5], 0,
		v[6], v[7], v[8], 0,
		v[9] * unitScale, v[10] * unitScale, v[11] * unitScale, 1,
	}, nil
}

func isMat4f64Identity(m mat4f64) bool {
	id := mat4f64Identity()
	for i := range 16 {
		if math.Abs(m[i]-id[i]) > 1e-9 {
			return false
		}
	}
	return true
}

func parse3MFModelPart(partPath string, xmlData []byte, totalVerts, totalTris *int) (*threeMFModelPart, error) {
	xs := newSafeXMLState(bytes.NewReader(xmlData), max3MFXMLDepth, max3MFXMLElements)
	part := &threeMFModelPart{
		partPath:  partPath,
		unitScale: 0.001, // 3MF default: millimeter
		resources: map[int]*threeMFResource{},
		objects:   map[int]*threeMFObject{},
	}

	foundModel := false
	for {
		tok, err := xs.nextToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", partPath, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local != "model" {
			return nil, fmt.Errorf("parse %s: expected <model> root element, got <%s>", partPath, se.Name.Local)
		}
		foundModel = true
		for _, attr := range se.Attr {
			if attr.Name.Local == "unit" {
				sc, err := threeMFUnitScale(attr.Value)
				if err != nil {
					return nil, fmt.Errorf("parse %s: %w", partPath, err)
				}
				part.unitScale = sc
			}
		}
		if err := parse3MFModelChildren(xs, part, totalVerts, totalTris); err != nil {
			return nil, fmt.Errorf("parse %s: %w", partPath, err)
		}
		break
	}
	if !foundModel {
		return nil, fmt.Errorf("parse %s: missing <model> root element", partPath)
	}
	return part, nil
}

func parse3MFModelChildren(xs *safeXMLState, part *threeMFModelPart, totalVerts, totalTris *int) error {
	modelDepth := xs.depth
	for xs.depth >= modelDepth {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "resources":
			if err := parse3MFResources(xs, part, totalVerts, totalTris); err != nil {
				return err
			}
		case "build":
			if err := parse3MFBuild(xs, part); err != nil {
				return err
			}
		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parse3MFAttrInt(attrs []xml.Attr, local string) (int, bool, error) {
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

func parse3MFAttrString(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func parse3MFResources(xs *safeXMLState, part *threeMFModelPart, totalVerts, totalTris *int) error {
	resDepth := xs.depth
	for xs.depth >= resDepth {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "basematerials":
			id, okID, err := parse3MFAttrInt(se.Attr, "id")
			if err != nil || !okID || id <= 0 {
				return errors.New("<basematerials> requires positive integer id")
			}
			if _, dup := part.resources[id]; dup {
				return fmt.Errorf("duplicate resource id=%d", id)
			}
			res := &threeMFResource{kind: threeMFResBaseMaterials}
			d := xs.depth
			for xs.depth >= d {
				t, err := xs.nextToken()
				if err != nil {
					return err
				}
				child, ok := t.(xml.StartElement)
				if !ok {
					continue
				}
				if child.Name.Local == "base" {
					name := parse3MFAttrString(child.Attr, "name")
					dc := parse3MFAttrString(child.Attr, "displaycolor")
					col, err := parse3MFHexColor(dc)
					if err != nil {
						return fmt.Errorf("<basematerials id=%d>: %w", id, err)
					}
					res.materials = append(res.materials, threeMFBaseMaterial{name: name, color: col})
				}
				if err := xs.skipElement(); err != nil {
					return err
				}
			}
			part.resources[id] = res

		case "colorgroup":
			id, okID, err := parse3MFAttrInt(se.Attr, "id")
			if err != nil || !okID || id <= 0 {
				return errors.New("<colorgroup> requires positive integer id")
			}
			if _, dup := part.resources[id]; dup {
				return fmt.Errorf("duplicate resource id=%d", id)
			}
			res := &threeMFResource{kind: threeMFResColorGroup}
			d := xs.depth
			for xs.depth >= d {
				t, err := xs.nextToken()
				if err != nil {
					return err
				}
				child, ok := t.(xml.StartElement)
				if !ok {
					continue
				}
				if child.Name.Local == "color" {
					cStr := parse3MFAttrString(child.Attr, "color")
					col, err := parse3MFHexColor(cStr)
					if err != nil {
						return fmt.Errorf("<colorgroup id=%d>: %w", id, err)
					}
					res.colors = append(res.colors, col)
				}
				if err := xs.skipElement(); err != nil {
					return err
				}
			}
			part.resources[id] = res

		case "object":
			obj, err := parse3MFObject(xs, se, part.unitScale, totalVerts, totalTris)
			if err != nil {
				return err
			}
			if _, dup := part.objects[obj.id]; dup {
				return fmt.Errorf("duplicate <object id=%d>", obj.id)
			}
			part.objects[obj.id] = obj

		default:
			// Record other material/texture resource IDs (e.g., texture2dgroup)
			// so references fall back cleanly instead of failing as unknown IDs.
			if id, okID, err := parse3MFAttrInt(se.Attr, "id"); err == nil && okID && id > 0 {
				if _, exists := part.resources[id]; !exists {
					part.resources[id] = &threeMFResource{kind: threeMFResUnknown}
				}
			}
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parse3MFObject(xs *safeXMLState, se xml.StartElement, unitScale float64, totalVerts, totalTris *int) (*threeMFObject, error) {
	id, okID, err := parse3MFAttrInt(se.Attr, "id")
	if err != nil || !okID || id <= 0 {
		return nil, errors.New("<object> requires positive integer id")
	}
	objType := parse3MFAttrString(se.Attr, "type")
	if objType == "" {
		objType = "model"
	}
	switch objType {
	case "model", "solidsupport", "support", "surface", "other":
	default:
		return nil, fmt.Errorf("<object id=%d>: unsupported object type %q", id, objType)
	}
	pid, hasPID, err := parse3MFAttrInt(se.Attr, "pid")
	if err != nil {
		return nil, fmt.Errorf("<object id=%d>: %w", id, err)
	}
	pindex, hasPIndex, err := parse3MFAttrInt(se.Attr, "pindex")
	if err != nil {
		return nil, fmt.Errorf("<object id=%d>: %w", id, err)
	}
	if hasPIndex && pindex < 0 {
		return nil, fmt.Errorf("<object id=%d>: negative pindex %d", id, pindex)
	}
	obj := &threeMFObject{
		id:        id,
		name:      parse3MFAttrString(se.Attr, "name"),
		objType:   objType,
		hasPID:    hasPID,
		pid:       pid,
		hasPIndex: hasPIndex,
		pindex:    pindex,
	}

	objDepth := xs.depth
	for xs.depth >= objDepth {
		tok, err := xs.nextToken()
		if err != nil {
			return nil, err
		}
		child, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch child.Name.Local {
		case "mesh":
			if err := parse3MFMesh(xs, obj, unitScale, totalVerts, totalTris); err != nil {
				return nil, fmt.Errorf("<object id=%d>: %w", id, err)
			}
			obj.hasMesh = true
		case "components":
			if err := parse3MFComponents(xs, obj, unitScale); err != nil {
				return nil, fmt.Errorf("<object id=%d>: %w", id, err)
			}
		default:
			if err := xs.skipElement(); err != nil {
				return nil, err
			}
		}
	}
	return obj, nil
}

func parse3MFMesh(xs *safeXMLState, obj *threeMFObject, unitScale float64, totalVerts, totalTris *int) error {
	meshDepth := xs.depth
	for xs.depth >= meshDepth {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		child, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch child.Name.Local {
		case "vertices":
			vDepth := xs.depth
			for xs.depth >= vDepth {
				vt, err := xs.nextToken()
				if err != nil {
					return err
				}
				ve, ok := vt.(xml.StartElement)
				if !ok {
					continue
				}
				if ve.Name.Local == "vertex" {
					*totalVerts++
					if *totalVerts > max3MFVertices {
						return fmt.Errorf("vertex count exceeds limit %d", max3MFVertices)
					}
					var x, y, z float64
					var hasX, hasY, hasZ bool
					for _, a := range ve.Attr {
						switch a.Name.Local {
						case "x":
							v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
							if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
								return fmt.Errorf("invalid vertex x=%q", a.Value)
							}
							x, hasX = v, true
						case "y":
							v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
							if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
								return fmt.Errorf("invalid vertex y=%q", a.Value)
							}
							y, hasY = v, true
						case "z":
							v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
							if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
								return fmt.Errorf("invalid vertex z=%q", a.Value)
							}
							z, hasZ = v, true
						}
					}
					if !hasX || !hasY || !hasZ {
						return errors.New("<vertex> missing x, y, or z attribute")
					}
					fx, fy, fz := float32(x*unitScale), float32(y*unitScale), float32(z*unitScale)
					if !finite32(fx) || !finite32(fy) || !finite32(fz) {
						return errors.New("scaled vertex overflows float32")
					}
					obj.vertices = append(obj.vertices, [3]float32{fx, fy, fz})
				}
				if err := xs.skipElement(); err != nil {
					return err
				}
			}

		case "triangles":
			tDepth := xs.depth
			for xs.depth >= tDepth {
				tt, err := xs.nextToken()
				if err != nil {
					return err
				}
				te, ok := tt.(xml.StartElement)
				if !ok {
					continue
				}
				if te.Name.Local == "triangle" {
					*totalTris++
					if *totalTris > max3MFTriangles {
						return fmt.Errorf("triangle count exceeds limit %d", max3MFTriangles)
					}
					v1, ok1, err := parse3MFAttrInt(te.Attr, "v1")
					if err != nil || !ok1 || v1 < 0 || v1 >= max3MFVertices || uint64(v1) > math.MaxUint32 {
						return errors.New("<triangle> requires valid vertex index v1")
					}
					v2, ok2, err := parse3MFAttrInt(te.Attr, "v2")
					if err != nil || !ok2 || v2 < 0 || v2 >= max3MFVertices || uint64(v2) > math.MaxUint32 {
						return errors.New("<triangle> requires valid vertex index v2")
					}
					v3, ok3, err := parse3MFAttrInt(te.Attr, "v3")
					if err != nil || !ok3 || v3 < 0 || v3 >= max3MFVertices || uint64(v3) > math.MaxUint32 {
						return errors.New("<triangle> requires valid vertex index v3")
					}
					pid, hasPID, err := parse3MFAttrInt(te.Attr, "pid")
					if err != nil {
						return err
					}
					p1, hasP1, err := parse3MFAttrInt(te.Attr, "p1")
					if err != nil {
						return err
					}
					p2, hasP2, err := parse3MFAttrInt(te.Attr, "p2")
					if err != nil {
						return err
					}
					p3, hasP3, err := parse3MFAttrInt(te.Attr, "p3")
					if err != nil {
						return err
					}
					if hasP1 {
						if !hasP2 {
							p2 = p1
						}
						if !hasP3 {
							p3 = p1
						}
						if p1 < 0 || p2 < 0 || p3 < 0 {
							return errors.New("<triangle> property index must be non-negative")
						}
					}
					obj.triangles = append(obj.triangles, threeMFTriangle{
						v1:     uint32(v1),
						v2:     uint32(v2),
						v3:     uint32(v3),
						hasPID: hasPID,
						pid:    pid,
						hasP1:  hasP1,
						p1:     p1,
						p2:     p2,
						p3:     p3,
					})
				}
				if err := xs.skipElement(); err != nil {
					return err
				}
			}

		default:
			if err := xs.skipElement(); err != nil {
				return err
			}
		}
	}
	// Validate triangle vertex indices against parsed vertices.
	nv := uint32(len(obj.vertices))
	for i, tri := range obj.triangles {
		if tri.v1 >= nv || tri.v2 >= nv || tri.v3 >= nv {
			return fmt.Errorf("triangle %d vertex index (%d, %d, %d) out of range [0, %d)", i, tri.v1, tri.v2, tri.v3, nv)
		}
	}
	return nil
}

func parse3MFComponents(xs *safeXMLState, obj *threeMFObject, unitScale float64) error {
	cDepth := xs.depth
	for xs.depth >= cDepth {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		child, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if child.Name.Local == "component" {
			oid, okID, err := parse3MFAttrInt(child.Attr, "objectid")
			if err != nil || !okID || oid <= 0 {
				return errors.New("<component> requires positive integer objectid")
			}
			comp := threeMFComponent{
				objectID: oid,
				path:     parse3MFAttrString(child.Attr, "path"),
			}
			if tfStr := parse3MFAttrString(child.Attr, "transform"); tfStr != "" {
				m, err := parse3MFTransform(tfStr, unitScale)
				if err != nil {
					return fmt.Errorf("<component objectid=%d>: %w", oid, err)
				}
				comp.hasTransform = true
				comp.transform = m
			}
			obj.components = append(obj.components, comp)
		}
		if err := xs.skipElement(); err != nil {
			return err
		}
	}
	return nil
}

func parse3MFBuild(xs *safeXMLState, part *threeMFModelPart) error {
	bDepth := xs.depth
	for xs.depth >= bDepth {
		tok, err := xs.nextToken()
		if err != nil {
			return err
		}
		child, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if child.Name.Local == "item" {
			oid, okID, err := parse3MFAttrInt(child.Attr, "objectid")
			if err != nil || !okID || oid <= 0 {
				return errors.New("<item> requires positive integer objectid")
			}
			item := threeMFBuildItem{
				objectID:   oid,
				path:       parse3MFAttrString(child.Attr, "path"),
				partNumber: parse3MFAttrString(child.Attr, "partnumber"),
			}
			if tfStr := parse3MFAttrString(child.Attr, "transform"); tfStr != "" {
				m, err := parse3MFTransform(tfStr, part.unitScale)
				if err != nil {
					return fmt.Errorf("<item objectid=%d>: %w", oid, err)
				}
				item.hasTransform = true
				item.transform = m
			}
			part.buildItems = append(part.buildItems, item)
		}
		if err := xs.skipElement(); err != nil {
			return err
		}
	}
	return nil
}

// --- 3MF to GLB Conversion ---

type threeMFObjKey struct {
	partPath string
	objectID int
}

type threeMFMatKey struct {
	partPath string
	resID    int
	index    int
}

type threeMFBuilder struct {
	archive      *threeMFArchive
	parts        map[string]*threeMFModelPart
	totalVerts   int
	totalTris    int
	decodedBytes uint64

	bin          []byte
	views        []map[string]any
	accessors    []map[string]any
	materials    []map[string]any
	matCache     map[threeMFMatKey]int
	blendVColMat int
	meshes       []map[string]any
	meshCache    map[threeMFObjKey]int
	nodes        []map[string]any
}

func (b *threeMFBuilder) chargeBytes(n uint64) error {
	if n > max3MFDecodedBytes || b.decodedBytes+n > max3MFDecodedBytes {
		return fmt.Errorf("decoded 3MF geometry exceeds %d byte limit", max3MFDecodedBytes)
	}
	b.decodedBytes += n
	return nil
}

func (b *threeMFBuilder) loadPart(partPath string) (*threeMFModelPart, error) {
	norm, ok := normalize3MFPartPath(partPath)
	if !ok {
		return nil, fmt.Errorf("invalid 3MF model part path %q", partPath)
	}
	if p, cached := b.parts[norm]; cached {
		return p, nil
	}
	raw, found, err := b.archive.readPart(norm)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("3MF model part %q not found in archive", norm)
	}
	p, err := parse3MFModelPart(norm, raw, &b.totalVerts, &b.totalTris)
	if err != nil {
		return nil, err
	}
	b.parts[norm] = p
	return p, nil
}

func (b *threeMFBuilder) addView(data []byte, target int) int {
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

func (b *threeMFBuilder) addAccessor(data []byte, count int, typ string, component, target int) int {
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    b.addView(data, target),
		"componentType": component,
		"count":         count,
		"type":          typ,
	})
	return len(b.accessors) - 1
}

func (b *threeMFBuilder) getBaseMaterial(partPath string, resID, idx int, bm threeMFBaseMaterial) int {
	key := threeMFMatKey{partPath: partPath, resID: resID, index: idx}
	if mi, ok := b.matCache[key]; ok {
		return mi
	}
	name := bm.name
	if name == "" {
		name = fmt.Sprintf("mat_%d_%d", resID, idx)
	}
	mat := map[string]any{
		"name": name,
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{bm.color[0], bm.color[1], bm.color[2], bm.color[3]},
			"metallicFactor":  float32(0),
			"roughnessFactor": float32(1),
		},
	}
	if bm.color[3] < 1 {
		mat["alphaMode"] = "BLEND"
	}
	mi := len(b.materials)
	b.materials = append(b.materials, mat)
	b.matCache[key] = mi
	return mi
}

func (b *threeMFBuilder) getBlendVertexColorMaterial() int {
	if b.blendVColMat >= 0 {
		return b.blendVColMat
	}
	mat := map[string]any{
		"name": "vertex_color_blend",
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{1, 1, 1, 1},
			"metallicFactor":  float32(0),
			"roughnessFactor": float32(1),
		},
		"alphaMode": "BLEND",
	}
	b.blendVColMat = len(b.materials)
	b.materials = append(b.materials, mat)
	return b.blendVColMat
}

func (b *threeMFBuilder) buildMesh(part *threeMFModelPart, obj *threeMFObject) (int, error) {
	key := threeMFObjKey{partPath: part.partPath, objectID: obj.id}
	if mi, ok := b.meshCache[key]; ok {
		return mi, nil
	}
	if len(obj.triangles) == 0 {
		return -1, nil
	}

	type primKey struct {
		material  int
		hasColors bool
		hasAlpha  bool
	}
	type primAccum struct {
		positions [][3]float32
		normals   [][3]float32
		colors    [][4]float32
	}
	groups := map[primKey]*primAccum{}
	var order []primKey

	getGroup := func(k primKey) *primAccum {
		if g, ok := groups[k]; ok {
			return g
		}
		g := &primAccum{}
		groups[k] = g
		order = append(order, k)
		return g
	}

	for ti, tri := range obj.triangles {
		// Per 3MF Core Spec §5.2, a triangle pid must be accompanied by p1;
		// never pair a triangle pid with an object pindex from a different resource.
		if tri.hasPID && !tri.hasP1 {
			return -1, fmt.Errorf("<object id=%d> triangle %d specifies pid=%d without p1", obj.id, ti, tri.pid)
		}
		// Determine effective property group (pid) and property indices (p1, p2, p3).
		var pid int
		var hasPID bool
		if tri.hasPID {
			pid, hasPID = tri.pid, true
		} else if obj.hasPID {
			pid, hasPID = obj.pid, true
		}

		var p1, p2, p3 int
		var hasProps bool
		if tri.hasP1 {
			if !hasPID {
				return -1, fmt.Errorf("<object id=%d> triangle %d specifies p1 without pid", obj.id, ti)
			}
			p1, p2, p3, hasProps = tri.p1, tri.p2, tri.p3, true
		} else if obj.hasPIndex && hasPID {
			p1, p2, p3, hasProps = obj.pindex, obj.pindex, obj.pindex, true
		}

		matIdx := -1
		var triColors [3][4]float32
		hasColors := false
		hasAlpha := false

		if hasPID && hasProps {
			res, ok := part.resources[pid]
			if !ok {
				return -1, fmt.Errorf("<object id=%d> triangle %d references unknown resource pid=%d", obj.id, ti, pid)
			}
			switch res.kind {
			case threeMFResBaseMaterials:
				if p1 >= len(res.materials) || p2 >= len(res.materials) || p3 >= len(res.materials) {
					return -1, fmt.Errorf("<object id=%d> triangle %d base material index (%d,%d,%d) out of range [0,%d)", obj.id, ti, p1, p2, p3, len(res.materials))
				}
				if p1 == p2 && p2 == p3 {
					matIdx = b.getBaseMaterial(part.partPath, pid, p1, res.materials[p1])
				} else {
					hasColors = true
					triColors = [3][4]float32{
						res.materials[p1].color,
						res.materials[p2].color,
						res.materials[p3].color,
					}
					hasAlpha = triColors[0][3] < 1 || triColors[1][3] < 1 || triColors[2][3] < 1
				}
			case threeMFResColorGroup:
				if p1 >= len(res.colors) || p2 >= len(res.colors) || p3 >= len(res.colors) {
					return -1, fmt.Errorf("<object id=%d> triangle %d color index (%d,%d,%d) out of range [0,%d)", obj.id, ti, p1, p2, p3, len(res.colors))
				}
				hasColors = true
				triColors = [3][4]float32{
					res.colors[p1],
					res.colors[p2],
					res.colors[p3],
				}
				hasAlpha = triColors[0][3] < 1 || triColors[1][3] < 1 || triColors[2][3] < 1
			}
		}

		bytesPerTri := uint64(3*(12+12) + 12) // positions + normals + indices
		if hasColors {
			bytesPerTri += 3 * 16
		}
		if err := b.chargeBytes(bytesPerTri); err != nil {
			return -1, err
		}

		if hasColors && hasAlpha && matIdx < 0 {
			matIdx = b.getBlendVertexColorMaterial()
		}

		g := getGroup(primKey{material: matIdx, hasColors: hasColors, hasAlpha: hasAlpha})
		v0, v1, v2 := obj.vertices[tri.v1], obj.vertices[tri.v2], obj.vertices[tri.v3]
		n := faceNormal(v0, v1, v2)
		g.positions = append(g.positions, v0, v1, v2)
		g.normals = append(g.normals, n, n, n)
		if hasColors {
			g.colors = append(g.colors, triColors[0], triColors[1], triColors[2])
		}
	}

	sort.Slice(order, func(i, j int) bool {
		if order[i].material != order[j].material {
			return order[i].material < order[j].material
		}
		if order[i].hasColors != order[j].hasColors {
			return !order[i].hasColors && order[j].hasColors
		}
		return !order[i].hasAlpha && order[j].hasAlpha
	})

	const arrayBuffer, elementArrayBuffer, floatComp, uint32Comp = 34962, 34963, 5126, 5125
	prims := make([]map[string]any, 0, len(order))
	for _, pk := range order {
		g := groups[pk]
		nVerts := len(g.positions)
		posBytes := make([]byte, 0, nVerts*12)
		lo, hi := g.positions[0], g.positions[0]
		for _, p := range g.positions {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
				posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p[k]))
			}
		}
		posAcc := b.addAccessor(posBytes, nVerts, "VEC3", floatComp, arrayBuffer)
		b.accessors[posAcc]["min"] = lo[:]
		b.accessors[posAcc]["max"] = hi[:]

		normBytes := make([]byte, 0, nVerts*12)
		for _, n := range g.normals {
			for k := range 3 {
				normBytes = binary.LittleEndian.AppendUint32(normBytes, math.Float32bits(n[k]))
			}
		}
		normAcc := b.addAccessor(normBytes, nVerts, "VEC3", floatComp, arrayBuffer)

		attrs := map[string]any{
			"POSITION": posAcc,
			"NORMAL":   normAcc,
		}
		if pk.hasColors {
			colBytes := make([]byte, 0, nVerts*16)
			for _, c := range g.colors {
				for k := range 4 {
					colBytes = binary.LittleEndian.AppendUint32(colBytes, math.Float32bits(c[k]))
				}
			}
			attrs["COLOR_0"] = b.addAccessor(colBytes, nVerts, "VEC4", floatComp, arrayBuffer)
		}

		idxBytes := make([]byte, 0, nVerts*4)
		for i := range nVerts {
			idxBytes = binary.LittleEndian.AppendUint32(idxBytes, uint32(i))
		}
		idxAcc := b.addAccessor(idxBytes, nVerts, "SCALAR", uint32Comp, elementArrayBuffer)

		prim := map[string]any{
			"attributes": attrs,
			"indices":    idxAcc,
			"mode":       int(ModeTriangles),
		}
		if pk.material >= 0 {
			prim["material"] = pk.material
		}
		prims = append(prims, prim)
	}

	meshName := obj.name
	if meshName == "" {
		meshName = fmt.Sprintf("object_%d", obj.id)
	}
	mi := len(b.meshes)
	b.meshes = append(b.meshes, map[string]any{
		"name":       meshName,
		"primitives": prims,
	})
	b.meshCache[key] = mi
	return mi, nil
}

func (b *threeMFBuilder) instantiateObject(part *threeMFModelPart, objID int, hasTransform bool, transform mat4f64, fallbackName string, visiting map[threeMFObjKey]bool, depth int) (int, error) {
	if depth > max3MFComponentDepth {
		return -1, fmt.Errorf("3MF component hierarchy exceeds depth limit %d", max3MFComponentDepth)
	}
	if len(b.nodes) >= max3MFNodes {
		return -1, fmt.Errorf("3MF node count exceeds limit %d", max3MFNodes)
	}
	obj, ok := part.objects[objID]
	if !ok {
		return -1, fmt.Errorf("part %q references missing object id=%d", part.partPath, objID)
	}
	key := threeMFObjKey{partPath: part.partPath, objectID: objID}
	if visiting[key] {
		return -1, fmt.Errorf("cycle detected in 3MF component hierarchy at %s object id=%d", part.partPath, objID)
	}
	visiting[key] = true
	defer delete(visiting, key)

	nodeName := obj.name
	if nodeName == "" {
		nodeName = fallbackName
	}
	if nodeName == "" {
		nodeName = fmt.Sprintf("object_%d", obj.id)
	}
	nodeObj := map[string]any{"name": nodeName}
	if hasTransform && !isMat4f64Identity(transform) {
		m32, err := transform.toMat4()
		if err != nil {
			return -1, err
		}
		nodeObj["matrix"] = m32[:]
	}

	if obj.hasMesh && len(obj.triangles) > 0 {
		mi, err := b.buildMesh(part, obj)
		if err != nil {
			return -1, err
		}
		if mi >= 0 {
			nodeObj["mesh"] = mi
		}
	}

	nodeIdx := len(b.nodes)
	b.nodes = append(b.nodes, nodeObj)

	if len(obj.components) > 0 {
		children := make([]int, 0, len(obj.components))
		for _, comp := range obj.components {
			targetPart := part
			if comp.path != "" {
				var err error
				targetPart, err = b.loadPart(comp.path)
				if err != nil {
					return -1, err
				}
			}
			childIdx, err := b.instantiateObject(targetPart, comp.objectID, comp.hasTransform, comp.transform, "", visiting, depth+1)
			if err != nil {
				return -1, err
			}
			children = append(children, childIdx)
		}
		b.nodes[nodeIdx]["children"] = children
	}
	return nodeIdx, nil
}

func import3MF(data []byte, path string) (*Document, error) {
	prefix := threeMFErrPrefix(path)
	archive, err := open3MFArchive(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}

	modelPath := "3D/3dmodel.model"
	if relsData, found, err := archive.readPart("_rels/.rels"); err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	} else if found {
		if target, err := parse3MFRelsModelPath(relsData); err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		} else if target != "" {
			modelPath = target
		}
	}

	b := &threeMFBuilder{
		archive:      archive,
		parts:        map[string]*threeMFModelPart{},
		matCache:     map[threeMFMatKey]int{},
		blendVColMat: -1,
		meshCache:    map[threeMFObjKey]int{},
	}
	rootPart, err := b.loadPart(modelPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	if len(rootPart.buildItems) == 0 {
		return nil, fmt.Errorf("%s: <build> contains no items", prefix)
	}

	sceneRoots := make([]int, 0, len(rootPart.buildItems))
	visiting := map[threeMFObjKey]bool{}
	for _, item := range rootPart.buildItems {
		targetPart := rootPart
		if item.path != "" {
			targetPart, err = b.loadPart(item.path)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", prefix, err)
			}
		}
		rootIdx, err := b.instantiateObject(targetPart, item.objectID, item.hasTransform, item.transform, item.partNumber, visiting, 0)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		sceneRoots = append(sceneRoots, rootIdx)
	}
	if len(b.meshes) == 0 {
		return nil, fmt.Errorf("%s: 3MF build contains no mesh geometry", prefix)
	}

	root := map[string]any{
		"asset":       map[string]any{"version": "2.0", "generator": "nsgo-dev/game 3MF importer"},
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
