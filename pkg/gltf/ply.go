package gltf

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"
)

const (
	maxPLYFileBytes    = 128 << 20 // 128 MiB
	maxPLYDecodedBytes = DefaultMaxDecodedBytes / 2
	maxPLYHeaderBytes  = 1 << 20 // 1 MiB
	maxPLYElements     = 256
	maxPLYProperties   = 256
	maxPLYVertices     = 4_000_000
	maxPLYFaces        = 8_000_000
	maxPLYTriangles    = 16_000_000
	maxPLYListCount    = 65_536
)

// LoadPLY decodes an ASCII or binary (little- or big-endian) PLY mesh or point
// cloud from r into a validated glTF Document.
func LoadPLY(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil PLY reader")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxPLYFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gltf: read PLY: %w", err)
	}
	if len(data) > maxPLYFileBytes {
		return nil, fmt.Errorf("gltf: PLY exceeds %d byte limit", maxPLYFileBytes)
	}
	return importPLY(data, "")
}

// LoadPLYBytes decodes an ASCII or binary (little- or big-endian) PLY mesh or
// point cloud from data into a validated glTF Document.
func LoadPLYBytes(data []byte) (*Document, error) {
	if len(data) > maxPLYFileBytes {
		return nil, fmt.Errorf("gltf: PLY exceeds %d byte limit", maxPLYFileBytes)
	}
	return importPLY(data, "")
}

// LoadPLYFS reads and decodes a PLY file at path from fsys into a validated
// glTF Document.
func LoadPLYFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxPLYFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read PLY %s: %w", path, err)
	}
	return importPLY(data, path)
}

type plyEncoding int

const (
	plyEncodingUnknown plyEncoding = iota
	plyEncodingASCII
	plyEncodingBinaryLE
	plyEncodingBinaryBE
)

type plyScalarType int

const (
	plyTypeUnknown plyScalarType = iota
	plyInt8
	plyUint8
	plyInt16
	plyUint16
	plyInt32
	plyUint32
	plyFloat32
	plyFloat64
)

func parsePLYScalarType(name string) plyScalarType {
	switch name {
	case "char", "int8":
		return plyInt8
	case "uchar", "uint8":
		return plyUint8
	case "short", "int16":
		return plyInt16
	case "ushort", "uint16":
		return plyUint16
	case "int", "int32":
		return plyInt32
	case "uint", "uint32":
		return plyUint32
	case "float", "float32":
		return plyFloat32
	case "double", "float64":
		return plyFloat64
	default:
		return plyTypeUnknown
	}
}

func (t plyScalarType) byteSize() int {
	switch t {
	case plyInt8, plyUint8:
		return 1
	case plyInt16, plyUint16:
		return 2
	case plyInt32, plyUint32, plyFloat32:
		return 4
	case plyFloat64:
		return 8
	default:
		return 0
	}
}

func (t plyScalarType) isInteger() bool {
	switch t {
	case plyInt8, plyUint8, plyInt16, plyUint16, plyInt32, plyUint32:
		return true
	default:
		return false
	}
}

type plyProperty struct {
	name      string
	isList    bool
	countType plyScalarType // valid when isList
	valueType plyScalarType
}

type plyElement struct {
	name       string
	count      int
	properties []plyProperty
}

type plyHeader struct {
	encoding   plyEncoding
	elements   []plyElement
	bodyOffset int
	headerLine int
}

func plyErrPrefix(path string) string {
	if path == "" {
		return "gltf: parse PLY"
	}
	return fmt.Sprintf("gltf: parse PLY %s", path)
}

func parsePLYHeader(data []byte, path string) (*plyHeader, error) {
	prefix := plyErrPrefix(path)
	if len(data) == 0 {
		return nil, fmt.Errorf("%s: empty input", prefix)
	}
	limit := min(len(data), maxPLYHeaderBytes)
	h := &plyHeader{}
	off := 0
	lineNum := 0
	var curElem *plyElement
	var curProps map[string]bool
	seenVertex := false
	seenFace := false

	for off < limit {
		nl := bytes.IndexByte(data[off:limit], '\n')
		var rawLine []byte
		var nextOff int
		if nl < 0 {
			if limit < len(data) {
				return nil, fmt.Errorf("%s: header exceeds %d byte limit", prefix, maxPLYHeaderBytes)
			}
			rawLine = data[off:limit]
			nextOff = limit
		} else {
			rawLine = data[off : off+nl]
			nextOff = off + nl + 1
		}
		lineNum++
		if len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\r' {
			rawLine = rawLine[:len(rawLine)-1]
		}
		line := strings.TrimSpace(string(rawLine))
		off = nextOff

		if lineNum == 1 {
			if line != "ply" {
				return nil, fmt.Errorf("%s: line 1: missing \"ply\" magic header", prefix)
			}
			continue
		}
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		switch fields[0] {
		case "comment", "obj_info":
			continue
		case "format":
			if h.encoding != plyEncodingUnknown {
				return nil, fmt.Errorf("%s: line %d: duplicate format declaration", prefix, lineNum)
			}
			if len(fields) != 3 {
				return nil, fmt.Errorf("%s: line %d: malformed format declaration %q", prefix, lineNum, line)
			}
			if fields[2] != "1.0" {
				return nil, fmt.Errorf("%s: line %d: unsupported PLY version %q", prefix, lineNum, fields[2])
			}
			switch fields[1] {
			case "ascii":
				h.encoding = plyEncodingASCII
			case "binary_little_endian":
				h.encoding = plyEncodingBinaryLE
			case "binary_big_endian":
				h.encoding = plyEncodingBinaryBE
			default:
				return nil, fmt.Errorf("%s: line %d: unsupported PLY format %q", prefix, lineNum, fields[1])
			}
		case "element":
			if len(fields) != 3 {
				return nil, fmt.Errorf("%s: line %d: malformed element declaration %q", prefix, lineNum, line)
			}
			if len(h.elements) >= maxPLYElements {
				return nil, fmt.Errorf("%s: line %d: too many elements (max %d)", prefix, lineNum, maxPLYElements)
			}
			count64, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil || count64 < 0 {
				return nil, fmt.Errorf("%s: line %d: invalid element count %q", prefix, lineNum, fields[2])
			}
			name := fields[1]
			switch name {
			case "vertex":
				if seenVertex {
					return nil, fmt.Errorf("%s: line %d: duplicate vertex element", prefix, lineNum)
				}
				seenVertex = true
				if count64 > maxPLYVertices {
					return nil, fmt.Errorf("%s: line %d: vertex count %d exceeds limit %d", prefix, lineNum, count64, maxPLYVertices)
				}
			case "face":
				if seenFace {
					return nil, fmt.Errorf("%s: line %d: duplicate face element", prefix, lineNum)
				}
				seenFace = true
				if count64 > maxPLYFaces {
					return nil, fmt.Errorf("%s: line %d: face count %d exceeds limit %d", prefix, lineNum, count64, maxPLYFaces)
				}
			default:
				if count64 > maxPLYFaces {
					return nil, fmt.Errorf("%s: line %d: element %q count %d exceeds limit %d", prefix, lineNum, name, count64, maxPLYFaces)
				}
			}
			h.elements = append(h.elements, plyElement{name: name, count: int(count64)})
			curElem = &h.elements[len(h.elements)-1]
			curProps = map[string]bool{}
		case "property":
			if curElem == nil {
				return nil, fmt.Errorf("%s: line %d: property before any element", prefix, lineNum)
			}
			if len(curElem.properties) >= maxPLYProperties {
				return nil, fmt.Errorf("%s: line %d: element %q has too many properties (max %d)", prefix, lineNum, curElem.name, maxPLYProperties)
			}
			if len(fields) == 5 && fields[1] == "list" {
				ct := parsePLYScalarType(fields[2])
				if !ct.isInteger() {
					return nil, fmt.Errorf("%s: line %d: list count type %q must be an integer type", prefix, lineNum, fields[2])
				}
				vt := parsePLYScalarType(fields[3])
				if vt == plyTypeUnknown {
					return nil, fmt.Errorf("%s: line %d: unknown list item type %q", prefix, lineNum, fields[3])
				}
				propName := fields[4]
				if curProps[propName] {
					return nil, fmt.Errorf("%s: line %d: duplicate property %q in element %q", prefix, lineNum, propName, curElem.name)
				}
				curProps[propName] = true
				curElem.properties = append(curElem.properties, plyProperty{
					name:      propName,
					isList:    true,
					countType: ct,
					valueType: vt,
				})
			} else if len(fields) == 3 {
				vt := parsePLYScalarType(fields[1])
				if vt == plyTypeUnknown {
					return nil, fmt.Errorf("%s: line %d: unknown property type %q", prefix, lineNum, fields[1])
				}
				propName := fields[2]
				if curProps[propName] {
					return nil, fmt.Errorf("%s: line %d: duplicate property %q in element %q", prefix, lineNum, propName, curElem.name)
				}
				curProps[propName] = true
				curElem.properties = append(curElem.properties, plyProperty{
					name:      propName,
					valueType: vt,
				})
			} else {
				return nil, fmt.Errorf("%s: line %d: malformed property declaration %q", prefix, lineNum, line)
			}
		case "end_header":
			if len(fields) != 1 {
				return nil, fmt.Errorf("%s: line %d: unexpected tokens after end_header", prefix, lineNum)
			}
			if h.encoding == plyEncodingUnknown {
				return nil, fmt.Errorf("%s: line %d: missing format declaration before end_header", prefix, lineNum)
			}
			h.bodyOffset = off
			h.headerLine = lineNum
			return h, nil
		default:
			return nil, fmt.Errorf("%s: line %d: unknown header keyword %q", prefix, lineNum, fields[0])
		}
	}
	return nil, fmt.Errorf("%s: missing end_header", prefix)
}

type plyVertexLayout struct {
	x, y, z       int
	nx, ny, nz    int
	hasNormals    bool
	r, g, b, a    int
	hasColors     bool
	hasAlpha      bool
	rType, gType  plyScalarType
	bType, aType  plyScalarType
	u, v          int
	hasUVs        bool
	customIndices []int
	customNames   []string
}

func buildPLYVertexLayout(elem plyElement, prefix string) (*plyVertexLayout, error) {
	byName := make(map[string]int, len(elem.properties))
	for i, p := range elem.properties {
		if p.isList {
			continue
		}
		if _, exists := byName[p.name]; !exists {
			byName[p.name] = i
		}
	}
	idxOf := func(name string) (int, bool) {
		i, ok := byName[name]
		return i, ok
	}
	l := &plyVertexLayout{
		x: -1, y: -1, z: -1,
		nx: -1, ny: -1, nz: -1,
		r: -1, g: -1, b: -1, a: -1,
		u: -1, v: -1,
	}
	var okX, okY, okZ bool
	l.x, okX = idxOf("x")
	l.y, okY = idxOf("y")
	l.z, okZ = idxOf("z")
	if !okX || !okY || !okZ {
		return nil, fmt.Errorf("%s: vertex element must declare x, y, and z properties", prefix)
	}
	used := make([]bool, len(elem.properties))
	used[l.x], used[l.y], used[l.z] = true, true, true

	if nx, ok1 := idxOf("nx"); ok1 {
		if ny, ok2 := idxOf("ny"); ok2 {
			if nz, ok3 := idxOf("nz"); ok3 {
				l.nx, l.ny, l.nz, l.hasNormals = nx, ny, nz, true
				used[nx], used[ny], used[nz] = true, true, true
			}
		}
	}

	colorSets := [][4]string{
		{"red", "green", "blue", "alpha"},
		{"r", "g", "b", "a"},
		{"diffuse_red", "diffuse_green", "diffuse_blue", "diffuse_alpha"},
	}
	for _, cs := range colorSets {
		ri, okR := idxOf(cs[0])
		gi, okG := idxOf(cs[1])
		bi, okB := idxOf(cs[2])
		if okR && okG && okB {
			l.r, l.g, l.b, l.hasColors = ri, gi, bi, true
			l.rType = elem.properties[ri].valueType
			l.gType = elem.properties[gi].valueType
			l.bType = elem.properties[bi].valueType
			used[ri], used[gi], used[bi] = true, true, true
			if ai, okA := idxOf(cs[3]); okA {
				l.a, l.hasAlpha = ai, true
				l.aType = elem.properties[ai].valueType
				used[ai] = true
			}
			break
		}
	}

	uvSets := [][2]string{
		{"s", "t"},
		{"u", "v"},
		{"texture_u", "texture_v"},
	}
	for _, us := range uvSets {
		ui, okU := idxOf(us[0])
		vi, okV := idxOf(us[1])
		if okU && okV {
			l.u, l.v, l.hasUVs = ui, vi, true
			used[ui], used[vi] = true, true
			break
		}
	}

	seenCustom := map[string]bool{}
	for i, p := range elem.properties {
		if p.isList || used[i] {
			continue
		}
		attrName := p.name
		if !strings.HasPrefix(attrName, "_") {
			attrName = "_" + attrName
		}
		if seenCustom[attrName] {
			return nil, fmt.Errorf("%s: duplicate custom vertex attribute %q (from property %q)", prefix, attrName, p.name)
		}
		seenCustom[attrName] = true
		l.customIndices = append(l.customIndices, i)
		l.customNames = append(l.customNames, attrName)
	}
	return l, nil
}

func normalizePLYColor(val float64, t plyScalarType) float32 {
	switch t {
	case plyUint8:
		return clamp01(float32(val / 255.0))
	case plyUint16:
		return clamp01(float32(val / 65535.0))
	case plyInt8:
		return clamp01(float32(val / 127.0))
	case plyInt16:
		return clamp01(float32(val / 32767.0))
	case plyInt32:
		return clamp01(float32(val / 2147483647.0))
	case plyUint32:
		return clamp01(float32(val / 4294967295.0))
	default:
		return float32(val)
	}
}

func plyElementMinBinaryBytes(elem plyElement) int64 {
	var minRec int64
	for _, p := range elem.properties {
		if p.isList {
			minRec += int64(p.countType.byteSize())
		} else {
			minRec += int64(p.valueType.byteSize())
		}
	}
	return minRec
}

type plyData struct {
	positions   [][3]float32
	normals     [][3]float32
	colors      [][4]float32
	uvs         [][2]float32
	customNames []string
	customData  [][]float32
	indices     []uint32
	polygons    []fanFace // the faces of more than three corners in indices
	hasFaces    bool
}

func importPLY(data []byte, path string) (*Document, error) {
	prefix := plyErrPrefix(path)
	hdr, err := parsePLYHeader(data, path)
	if err != nil {
		return nil, err
	}

	vertexCount := 0
	var vertexLayout *plyVertexLayout
	faceIndexProp := -1
	for _, elem := range hdr.elements {
		switch elem.name {
		case "vertex":
			vertexCount = elem.count
			if vertexCount > 0 {
				vertexLayout, err = buildPLYVertexLayout(elem, prefix)
				if err != nil {
					return nil, err
				}
			}
		case "face":
			if elem.count > 0 {
				for pi, p := range elem.properties {
					if p.isList && (p.name == "vertex_indices" || p.name == "vertex_index") {
						if !p.valueType.isInteger() {
							return nil, fmt.Errorf("%s: face %s item type must be an integer type", prefix, p.name)
						}
						faceIndexProp = pi
						break
					}
				}
				if faceIndexProp < 0 {
					return nil, fmt.Errorf("%s: face element has %d faces but no vertex_indices list property", prefix, elem.count)
				}
			}
		}
	}
	if vertexCount == 0 {
		return nil, fmt.Errorf("%s: PLY has no vertices", prefix)
	}

	body := data[hdr.bodyOffset:]
	if hdr.encoding == plyEncodingASCII {
		var totalMin int64
		for _, elem := range hdr.elements {
			if elem.name == "vertex" {
				// Each ASCII vertex needs at least "0 0 0" (5 bytes).
				totalMin += int64(elem.count) * 5
			} else if len(elem.properties) > 0 {
				totalMin += int64(elem.count) * 2
			}
			if totalMin > int64(len(body))+1 {
				return nil, fmt.Errorf("%s: truncated ASCII body for element %q (%d entries)", prefix, elem.name, elem.count)
			}
		}
	} else {
		var totalMin int64
		for _, elem := range hdr.elements {
			totalMin += int64(elem.count) * plyElementMinBinaryBytes(elem)
			if totalMin > int64(len(body)) {
				return nil, fmt.Errorf("%s: truncated binary body: element %q needs at least %d bytes, only %d remain", prefix, elem.name, totalMin, len(body))
			}
		}
	}

	// Check cumulative decoded memory budget before allocating vertex buffers.
	// Budget is half of DefaultMaxDecodedBytes because encoding into glTF JSON
	// and decoding via gltf.Load charges both the buffer bytes and decoded arrays.
	bytesPerVertex := uint64(12)
	if vertexLayout.hasNormals {
		bytesPerVertex += 12
	}
	if vertexLayout.hasColors {
		bytesPerVertex += 16
	}
	if vertexLayout.hasUVs {
		bytesPerVertex += 8
	}
	bytesPerVertex += uint64(len(vertexLayout.customIndices)) * 4
	decodedBytes := uint64(vertexCount) * bytesPerVertex
	if decodedBytes > maxPLYDecodedBytes {
		return nil, fmt.Errorf("%s: decoded geometry exceeds %d byte limit", prefix, maxPLYDecodedBytes)
	}

	out := &plyData{
		positions:   make([][3]float32, vertexCount),
		customNames: vertexLayout.customNames,
	}
	if vertexLayout.hasNormals {
		out.normals = make([][3]float32, vertexCount)
	}
	if vertexLayout.hasColors {
		out.colors = make([][4]float32, vertexCount)
	}
	if vertexLayout.hasUVs {
		out.uvs = make([][2]float32, vertexCount)
	}
	if len(vertexLayout.customIndices) > 0 {
		out.customData = make([][]float32, len(vertexLayout.customIndices))
		for ci := range out.customData {
			out.customData[ci] = make([]float32, vertexCount)
		}
	}

	if hdr.encoding == plyEncodingASCII {
		if err := decodePLYASCII(body, hdr, vertexLayout, faceIndexProp, vertexCount, &decodedBytes, out, prefix); err != nil {
			return nil, err
		}
	} else {
		var order binary.ByteOrder = binary.LittleEndian
		if hdr.encoding == plyEncodingBinaryBE {
			order = binary.BigEndian
		}
		if err := decodePLYBinary(body, order, hdr, vertexLayout, faceIndexProp, vertexCount, &decodedBytes, out, prefix); err != nil {
			return nil, err
		}
	}
	retriangulateFaces(out.indices, out.polygons, 2, out.positions)

	name := "ply"
	if path != "" {
		base := strings.TrimSuffix(pathpkg.Base(path), pathpkg.Ext(path))
		if base != "" {
			name = base
		}
	}
	return encodePLYDocument(out, name, path)
}

func decodePLYASCII(body []byte, hdr *plyHeader, layout *plyVertexLayout, faceIndexProp, vertexCount int, decodedBytes *uint64, out *plyData, prefix string) error {
	scanner := newPLYLineScanner(body, hdr.headerLine)
	for _, elem := range hdr.elements {
		switch elem.name {
		case "vertex":
			vals := make([]float64, len(elem.properties))
			for vi := range elem.count {
				fields, lineNum, ok := scanner.next()
				if !ok {
					return fmt.Errorf("%s: unexpected EOF reading vertex %d of %d", prefix, vi, elem.count)
				}
				ti := 0
				for pi, p := range elem.properties {
					if p.isList {
						if ti >= len(fields) {
							return fmt.Errorf("%s: line %d: truncated vertex %d list property %q", prefix, lineNum, vi, p.name)
						}
						cnt, err := parsePLYASCIIInt(fields[ti], p.countType)
						if err != nil || cnt < 0 || cnt > maxPLYListCount {
							return fmt.Errorf("%s: line %d: invalid list count %q for vertex property %q", prefix, lineNum, fields[ti], p.name)
						}
						ti++
						if ti+int(cnt) > len(fields) {
							return fmt.Errorf("%s: line %d: truncated vertex %d list property %q", prefix, lineNum, vi, p.name)
						}
						for k := range int(cnt) {
							if _, err := parsePLYASCIIScalar(fields[ti+k], p.valueType); err != nil {
								return fmt.Errorf("%s: line %d: vertex %d property %q: %w", prefix, lineNum, vi, p.name, err)
							}
						}
						ti += int(cnt)
						continue
					}
					if ti >= len(fields) {
						return fmt.Errorf("%s: line %d: truncated vertex %d property %q", prefix, lineNum, vi, p.name)
					}
					v, err := parsePLYASCIIScalar(fields[ti], p.valueType)
					if err != nil {
						return fmt.Errorf("%s: line %d: vertex %d property %q: %w", prefix, lineNum, vi, p.name, err)
					}
					vals[pi] = v
					ti++
				}
				if ti != len(fields) {
					return fmt.Errorf("%s: line %d: vertex %d has %d trailing values", prefix, lineNum, vi, len(fields)-ti)
				}
				if err := assignPLYVertex(out, layout, vi, vals); err != nil {
					return fmt.Errorf("%s: line %d: vertex %d: %w", prefix, lineNum, vi, err)
				}
			}
		case "face":
			if elem.count > 0 {
				out.hasFaces = true
			}
			var faceVerts []uint32
			for fi := range elem.count {
				fields, lineNum, ok := scanner.next()
				if !ok {
					return fmt.Errorf("%s: unexpected EOF reading face %d of %d", prefix, fi, elem.count)
				}
				ti := 0
				for pi, p := range elem.properties {
					if p.isList {
						if ti >= len(fields) {
							return fmt.Errorf("%s: line %d: truncated face %d list property %q", prefix, lineNum, fi, p.name)
						}
						cnt, err := parsePLYASCIIInt(fields[ti], p.countType)
						if err != nil || cnt < 0 || cnt > maxPLYListCount {
							return fmt.Errorf("%s: line %d: invalid list count %q for face %d property %q", prefix, lineNum, fields[ti], fi, p.name)
						}
						ti++
						if ti+int(cnt) > len(fields) {
							return fmt.Errorf("%s: line %d: truncated face %d list property %q", prefix, lineNum, fi, p.name)
						}
						if pi == faceIndexProp {
							if cnt < 3 {
								return fmt.Errorf("%s: line %d: face %d has %d vertices (need at least 3)", prefix, lineNum, fi, cnt)
							}
							faceVerts = faceVerts[:0]
							for k := range int(cnt) {
								idx, err := parsePLYASCIIInt(fields[ti+k], p.valueType)
								if err != nil {
									return fmt.Errorf("%s: line %d: face %d index %d: %w", prefix, lineNum, fi, k, err)
								}
								if idx < 0 || idx >= int64(vertexCount) {
									return fmt.Errorf("%s: line %d: face %d vertex index %d out of range [0, %d)", prefix, lineNum, fi, idx, vertexCount)
								}
								faceVerts = append(faceVerts, uint32(idx))
							}
							if err := out.appendFace(faceVerts, decodedBytes); err != nil {
								return fmt.Errorf("%s: line %d: face %d: %w", prefix, lineNum, fi, err)
							}
						} else {
							for k := range int(cnt) {
								if _, err := parsePLYASCIIScalar(fields[ti+k], p.valueType); err != nil {
									return fmt.Errorf("%s: line %d: face %d property %q: %w", prefix, lineNum, fi, p.name, err)
								}
							}
						}
						ti += int(cnt)
						continue
					}
					if ti >= len(fields) {
						return fmt.Errorf("%s: line %d: truncated face %d property %q", prefix, lineNum, fi, p.name)
					}
					if _, err := parsePLYASCIIScalar(fields[ti], p.valueType); err != nil {
						return fmt.Errorf("%s: line %d: face %d property %q: %w", prefix, lineNum, fi, p.name, err)
					}
					ti++
				}
				if ti != len(fields) {
					return fmt.Errorf("%s: line %d: face %d has %d trailing values", prefix, lineNum, fi, len(fields)-ti)
				}
			}
		default:
			if len(elem.properties) == 0 {
				continue
			}
			for ei := range elem.count {
				fields, lineNum, ok := scanner.next()
				if !ok {
					return fmt.Errorf("%s: unexpected EOF reading %s %d of %d", prefix, elem.name, ei, elem.count)
				}
				ti := 0
				for _, p := range elem.properties {
					if p.isList {
						if ti >= len(fields) {
							return fmt.Errorf("%s: line %d: truncated %s %d list property %q", prefix, lineNum, elem.name, ei, p.name)
						}
						cnt, err := parsePLYASCIIInt(fields[ti], p.countType)
						if err != nil || cnt < 0 || cnt > maxPLYListCount {
							return fmt.Errorf("%s: line %d: invalid list count %q for %s %d property %q", prefix, lineNum, fields[ti], elem.name, ei, p.name)
						}
						ti++
						if ti+int(cnt) > len(fields) {
							return fmt.Errorf("%s: line %d: truncated %s %d list property %q", prefix, lineNum, elem.name, ei, p.name)
						}
						for k := range int(cnt) {
							if _, err := parsePLYASCIIScalar(fields[ti+k], p.valueType); err != nil {
								return fmt.Errorf("%s: line %d: %s %d property %q: %w", prefix, lineNum, elem.name, ei, p.name, err)
							}
						}
						ti += int(cnt)
						continue
					}
					if ti >= len(fields) {
						return fmt.Errorf("%s: line %d: truncated %s %d property %q", prefix, lineNum, elem.name, ei, p.name)
					}
					if _, err := parsePLYASCIIScalar(fields[ti], p.valueType); err != nil {
						return fmt.Errorf("%s: line %d: %s %d property %q: %w", prefix, lineNum, elem.name, ei, p.name, err)
					}
					ti++
				}
				if ti != len(fields) {
					return fmt.Errorf("%s: line %d: %s %d has %d trailing values", prefix, lineNum, elem.name, ei, len(fields)-ti)
				}
			}
		}
	}
	return nil
}

type plyLineScanner struct {
	data []byte
	off  int
	line int
}

func newPLYLineScanner(data []byte, startLine int) *plyLineScanner {
	return &plyLineScanner{data: data, line: startLine}
}

func (s *plyLineScanner) next() ([]string, int, bool) {
	for s.off < len(s.data) {
		nl := bytes.IndexByte(s.data[s.off:], '\n')
		var raw []byte
		if nl < 0 {
			raw = s.data[s.off:]
			s.off = len(s.data)
		} else {
			raw = s.data[s.off : s.off+nl]
			s.off += nl + 1
		}
		s.line++
		if len(raw) > 0 && raw[len(raw)-1] == '\r' {
			raw = raw[:len(raw)-1]
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" {
			continue
		}
		return strings.Fields(trimmed), s.line, true
	}
	return nil, s.line, false
}

func parsePLYASCIIInt(tok string, t plyScalarType) (int64, error) {
	switch t {
	case plyInt8:
		v, err := strconv.ParseInt(tok, 10, 8)
		return v, err
	case plyUint8:
		v, err := strconv.ParseUint(tok, 10, 8)
		return int64(v), err
	case plyInt16:
		v, err := strconv.ParseInt(tok, 10, 16)
		return v, err
	case plyUint16:
		v, err := strconv.ParseUint(tok, 10, 16)
		return int64(v), err
	case plyInt32:
		v, err := strconv.ParseInt(tok, 10, 32)
		return v, err
	case plyUint32:
		v, err := strconv.ParseUint(tok, 10, 32)
		return int64(v), err
	default:
		return 0, fmt.Errorf("%q is not an integer", tok)
	}
}

func parsePLYASCIIScalar(tok string, t plyScalarType) (float64, error) {
	if t.isInteger() {
		v, err := parsePLYASCIIInt(tok, t)
		if err != nil {
			return 0, err
		}
		return float64(v), nil
	}
	bits := 64
	if t == plyFloat32 {
		bits = 32
	}
	v, err := strconv.ParseFloat(tok, bits)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("non-finite value %q", tok)
	}
	return v, nil
}

func decodePLYBinary(body []byte, order binary.ByteOrder, hdr *plyHeader, layout *plyVertexLayout, faceIndexProp, vertexCount int, decodedBytes *uint64, out *plyData, prefix string) error {
	off := 0
	readScalar := func(t plyScalarType) (float64, error) {
		sz := t.byteSize()
		if off+sz > len(body) {
			return 0, io.ErrUnexpectedEOF
		}
		b := body[off : off+sz]
		off += sz
		switch t {
		case plyInt8:
			return float64(int8(b[0])), nil
		case plyUint8:
			return float64(b[0]), nil
		case plyInt16:
			return float64(int16(order.Uint16(b))), nil
		case plyUint16:
			return float64(order.Uint16(b)), nil
		case plyInt32:
			return float64(int32(order.Uint32(b))), nil
		case plyUint32:
			return float64(order.Uint32(b)), nil
		case plyFloat32:
			v := math.Float32frombits(order.Uint32(b))
			if !finite32(v) {
				return 0, errors.New("non-finite float32 value")
			}
			return float64(v), nil
		case plyFloat64:
			v := math.Float64frombits(order.Uint64(b))
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return 0, errors.New("non-finite float64 value")
			}
			return v, nil
		default:
			return 0, errors.New("unknown scalar type")
		}
	}
	readInt := func(t plyScalarType) (int64, error) {
		sz := t.byteSize()
		if off+sz > len(body) {
			return 0, io.ErrUnexpectedEOF
		}
		b := body[off : off+sz]
		off += sz
		switch t {
		case plyInt8:
			return int64(int8(b[0])), nil
		case plyUint8:
			return int64(b[0]), nil
		case plyInt16:
			return int64(int16(order.Uint16(b))), nil
		case plyUint16:
			return int64(order.Uint16(b)), nil
		case plyInt32:
			return int64(int32(order.Uint32(b))), nil
		case plyUint32:
			return int64(order.Uint32(b)), nil
		default:
			return 0, errors.New("non-integer type")
		}
	}
	skipList := func(p plyProperty) error {
		cnt, err := readInt(p.countType)
		if err != nil {
			return err
		}
		if cnt < 0 || cnt > maxPLYListCount {
			return fmt.Errorf("invalid list count %d", cnt)
		}
		skip := int64(cnt) * int64(p.valueType.byteSize())
		if skip > int64(len(body)-off) {
			return io.ErrUnexpectedEOF
		}
		off += int(skip)
		return nil
	}

	for _, elem := range hdr.elements {
		switch elem.name {
		case "vertex":
			vals := make([]float64, len(elem.properties))
			for vi := range elem.count {
				for pi, p := range elem.properties {
					if p.isList {
						if err := skipList(p); err != nil {
							return fmt.Errorf("%s: vertex %d property %q at byte %d: %w", prefix, vi, p.name, hdr.bodyOffset+off, err)
						}
						continue
					}
					v, err := readScalar(p.valueType)
					if err != nil {
						return fmt.Errorf("%s: vertex %d property %q at byte %d: %w", prefix, vi, p.name, hdr.bodyOffset+off, err)
					}
					vals[pi] = v
				}
				if err := assignPLYVertex(out, layout, vi, vals); err != nil {
					return fmt.Errorf("%s: vertex %d: %w", prefix, vi, err)
				}
			}
		case "face":
			if elem.count > 0 {
				out.hasFaces = true
			}
			var faceVerts []uint32
			for fi := range elem.count {
				for pi, p := range elem.properties {
					if p.isList {
						if pi == faceIndexProp {
							cnt, err := readInt(p.countType)
							if err != nil {
								return fmt.Errorf("%s: face %d at byte %d: %w", prefix, fi, hdr.bodyOffset+off, err)
							}
							if cnt < 3 || cnt > maxPLYListCount {
								return fmt.Errorf("%s: face %d has invalid vertex count %d", prefix, fi, cnt)
							}
							faceVerts = faceVerts[:0]
							for k := range int(cnt) {
								idx, err := readInt(p.valueType)
								if err != nil {
									return fmt.Errorf("%s: face %d index %d at byte %d: %w", prefix, fi, k, hdr.bodyOffset+off, err)
								}
								if idx < 0 || idx >= int64(vertexCount) {
									return fmt.Errorf("%s: face %d vertex index %d out of range [0, %d)", prefix, fi, idx, vertexCount)
								}
								faceVerts = append(faceVerts, uint32(idx))
							}
							if err := out.appendFace(faceVerts, decodedBytes); err != nil {
								return fmt.Errorf("%s: face %d: %w", prefix, fi, err)
							}
						} else {
							if err := skipList(p); err != nil {
								return fmt.Errorf("%s: face %d property %q at byte %d: %w", prefix, fi, p.name, hdr.bodyOffset+off, err)
							}
						}
						continue
					}
					sz := p.valueType.byteSize()
					if off+sz > len(body) {
						return fmt.Errorf("%s: face %d property %q at byte %d: %w", prefix, fi, p.name, hdr.bodyOffset+off, io.ErrUnexpectedEOF)
					}
					off += sz
				}
			}
		default:
			if len(elem.properties) == 0 {
				continue
			}
			for ei := range elem.count {
				for _, p := range elem.properties {
					if p.isList {
						if err := skipList(p); err != nil {
							return fmt.Errorf("%s: %s %d property %q at byte %d: %w", prefix, elem.name, ei, p.name, hdr.bodyOffset+off, err)
						}
						continue
					}
					sz := p.valueType.byteSize()
					if off+sz > len(body) {
						return fmt.Errorf("%s: %s %d property %q at byte %d: %w", prefix, elem.name, ei, p.name, hdr.bodyOffset+off, io.ErrUnexpectedEOF)
					}
					off += sz
				}
			}
		}
	}
	return nil
}

func narrowFinite32(v float64) (float32, error) {
	f := float32(v)
	if !finite32(f) {
		return 0, fmt.Errorf("value %v overflows float32", v)
	}
	return f, nil
}

func assignPLYVertex(out *plyData, layout *plyVertexLayout, vi int, vals []float64) error {
	x, err := narrowFinite32(vals[layout.x])
	if err != nil {
		return fmt.Errorf("x: %w", err)
	}
	y, err := narrowFinite32(vals[layout.y])
	if err != nil {
		return fmt.Errorf("y: %w", err)
	}
	z, err := narrowFinite32(vals[layout.z])
	if err != nil {
		return fmt.Errorf("z: %w", err)
	}
	out.positions[vi] = [3]float32{x, y, z}

	if layout.hasNormals {
		nx, err := narrowFinite32(vals[layout.nx])
		if err != nil {
			return fmt.Errorf("nx: %w", err)
		}
		ny, err := narrowFinite32(vals[layout.ny])
		if err != nil {
			return fmt.Errorf("ny: %w", err)
		}
		nz, err := narrowFinite32(vals[layout.nz])
		if err != nil {
			return fmt.Errorf("nz: %w", err)
		}
		out.normals[vi] = [3]float32{nx, ny, nz}
	}

	if layout.hasColors {
		r := normalizePLYColor(vals[layout.r], layout.rType)
		g := normalizePLYColor(vals[layout.g], layout.gType)
		b := normalizePLYColor(vals[layout.b], layout.bType)
		a := float32(1)
		if layout.hasAlpha {
			a = normalizePLYColor(vals[layout.a], layout.aType)
		}
		if !finite32(r) || !finite32(g) || !finite32(b) || !finite32(a) {
			return errors.New("non-finite vertex color")
		}
		out.colors[vi] = [4]float32{r, g, b, a}
	}

	if layout.hasUVs {
		u, err := narrowFinite32(vals[layout.u])
		if err != nil {
			return fmt.Errorf("u: %w", err)
		}
		v, err := narrowFinite32(vals[layout.v])
		if err != nil {
			return fmt.Errorf("v: %w", err)
		}
		out.uvs[vi] = [2]float32{u, v}
	}

	for ci, pi := range layout.customIndices {
		cv, err := narrowFinite32(vals[pi])
		if err != nil {
			return fmt.Errorf("%s: %w", layout.customNames[ci], err)
		}
		out.customData[ci][vi] = cv
	}
	return nil
}

// appendFace adds a face as a fan from its first corner. The vertex element may follow the face element, so importPLY replaces the fans that do not fit their faces once it has read both.
func (d *plyData) appendFace(verts []uint32, decodedBytes *uint64) error {
	addedTris := len(verts) - 2
	if len(d.indices)/3+addedTris > maxPLYTriangles {
		return fmt.Errorf("triangulated face count exceeds limit %d", maxPLYTriangles)
	}
	addedBytes := uint64(addedTris) * 12
	if *decodedBytes+addedBytes > maxPLYDecodedBytes {
		return fmt.Errorf("decoded geometry exceeds %d byte limit", maxPLYDecodedBytes)
	}
	*decodedBytes += addedBytes
	if len(verts) > 3 {
		d.polygons = append(d.polygons, fanFace{first: len(d.indices), corners: len(verts)})
	}
	v0 := verts[0]
	for i := 1; i+1 < len(verts); i++ {
		d.indices = append(d.indices, v0, verts[i], verts[i+1])
	}
	return nil
}

func encodePLYDocument(d *plyData, meshName, path string) (*Document, error) {
	var buf []byte
	views := []map[string]any{}
	addView := func(data []byte, target int) int {
		for len(buf)%4 != 0 {
			buf = append(buf, 0)
		}
		view := map[string]any{"buffer": 0, "byteOffset": len(buf), "byteLength": len(data)}
		if target != 0 {
			view["target"] = target
		}
		buf = append(buf, data...)
		views = append(views, view)
		return len(views) - 1
	}
	accessors := []map[string]any{}
	addAccessor := func(data []byte, count int, typ string, component, target int) int {
		accessors = append(accessors, map[string]any{
			"bufferView":    addView(data, target),
			"componentType": component,
			"count":         count,
			"type":          typ,
		})
		return len(accessors) - 1
	}

	const arrayBuffer, elementArrayBuffer, floatComponent, uint32Component = 34962, 34963, 5126, 5125

	posBytes := make([]byte, 0, len(d.positions)*12)
	lo, hi := d.positions[0], d.positions[0]
	for _, p := range d.positions {
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
			posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p[k]))
		}
	}
	posAcc := addAccessor(posBytes, len(d.positions), "VEC3", floatComponent, arrayBuffer)
	accessors[posAcc]["min"], accessors[posAcc]["max"] = lo[:], hi[:]

	attrs := map[string]any{"POSITION": posAcc}

	if d.normals != nil {
		nBytes := make([]byte, 0, len(d.normals)*12)
		for _, n := range d.normals {
			for k := range 3 {
				nBytes = binary.LittleEndian.AppendUint32(nBytes, math.Float32bits(n[k]))
			}
		}
		attrs["NORMAL"] = addAccessor(nBytes, len(d.normals), "VEC3", floatComponent, arrayBuffer)
	}
	if d.colors != nil {
		cBytes := make([]byte, 0, len(d.colors)*16)
		for _, c := range d.colors {
			for k := range 4 {
				cBytes = binary.LittleEndian.AppendUint32(cBytes, math.Float32bits(c[k]))
			}
		}
		attrs["COLOR_0"] = addAccessor(cBytes, len(d.colors), "VEC4", floatComponent, arrayBuffer)
	}
	if d.uvs != nil {
		uBytes := make([]byte, 0, len(d.uvs)*8)
		for _, u := range d.uvs {
			uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
			uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
		}
		attrs["TEXCOORD_0"] = addAccessor(uBytes, len(d.uvs), "VEC2", floatComponent, arrayBuffer)
	}
	for ci, name := range d.customNames {
		sBytes := make([]byte, 0, len(d.customData[ci])*4)
		for _, v := range d.customData[ci] {
			sBytes = binary.LittleEndian.AppendUint32(sBytes, math.Float32bits(v))
		}
		attrs[name] = addAccessor(sBytes, len(d.customData[ci]), "SCALAR", floatComponent, arrayBuffer)
	}

	prim := map[string]any{"attributes": attrs}
	if d.hasFaces {
		iBytes := make([]byte, 0, len(d.indices)*4)
		for _, idx := range d.indices {
			iBytes = binary.LittleEndian.AppendUint32(iBytes, idx)
		}
		prim["mode"] = int(ModeTriangles)
		prim["indices"] = addAccessor(iBytes, len(d.indices), "SCALAR", uint32Component, elementArrayBuffer)
		if extras := facesExtras(faceCorners(nil, d.polygons, 0, len(d.indices))); extras != nil {
			prim["extras"] = extras
		}
	} else {
		prim["mode"] = int(ModePoints)
	}

	root := map[string]any{
		"asset":       map[string]any{"version": "2.0", "generator": "nsgo-dev/game PLY importer"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"name": meshName, "mesh": 0}},
		"meshes":      []any{map[string]any{"name": meshName, "primitives": []any{prim}}},
		"accessors":   accessors,
		"bufferViews": views,
		"buffers": []any{map[string]any{
			"byteLength": len(buf),
			"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf),
		}},
	}
	jsonData, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", plyErrPrefix(path), err)
	}
	doc, err := Load(jsonData, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", plyErrPrefix(path), err)
	}
	return doc, nil
}
