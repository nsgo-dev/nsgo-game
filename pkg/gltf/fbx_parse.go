package gltf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zlib"
)

const (
	fbxBinaryMagic = "Kaydara FBX Binary  \x00"

	maxFBXFileBytes      = 128 << 20 // 128 MiB
	maxFBXDecodedBytes   = DefaultMaxDecodedBytes / 2
	maxFBXDepth          = 64
	maxFBXNodes          = 250_000
	maxFBXPropsPerNode   = 65_536
	maxFBXTotalProps     = 500_000
	maxFBXArrayElements  = 16_000_000
	maxFBXVertices       = 4_000_000
	maxFBXTriangles      = 16_000_000
	maxFBXAnimKeys       = 2_000_000
	maxFBXStringBytes    = 16 << 20 // 16 MiB
	fbxMinBinaryVersion  = 7100
	fbxVersion64Bit      = 7500
	fbxMaxBinaryVersion  = 7700
	fbxNullRecord32Bytes = 13
	fbxNullRecord64Bytes = 25
	fbxBinaryHeaderBytes = 27
)

// LoadFBX decodes a binary (v7100–v7700) or ASCII FBX document from r into a
// validated glTF Document. External texture files cannot be resolved without
// an fs.FS; embedded textures (Video Content) are still loaded.
func LoadFBX(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil FBX reader")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxFBXFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gltf: read FBX: %w", err)
	}
	if len(data) > maxFBXFileBytes {
		return nil, fmt.Errorf("gltf: FBX exceeds %d byte limit", maxFBXFileBytes)
	}
	return importFBX(data, nil, "")
}

// LoadFBXBytes decodes a binary (v7100–v7700) or ASCII FBX document from data
// into a validated glTF Document.
func LoadFBXBytes(data []byte) (*Document, error) {
	if len(data) > maxFBXFileBytes {
		return nil, fmt.Errorf("gltf: FBX exceeds %d byte limit", maxFBXFileBytes)
	}
	return importFBX(data, nil, "")
}

// LoadFBXFS reads and decodes a binary or ASCII FBX file at path from fsys
// into a validated glTF Document, resolving external textures safely relative
// to path via fsys in addition to embedded Video Content bytes.
func LoadFBXFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxFBXFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read FBX %s: %w", path, err)
	}
	return importFBX(data, fsys, path)
}

func fbxErrPrefix(path string) string {
	if path == "" {
		return "gltf: parse FBX"
	}
	return fmt.Sprintf("gltf: parse FBX %s", path)
}

// fbxProp holds one typed property on an FBX node record.
type fbxProp struct {
	kind byte // 'Y','C','I','F','D','L','S','R', 'f','d','l','i','b','c'
	i64  int64
	f64  float64
	str  string
	raw  []byte
	i32s []int32
	i64s []int64
	f32s []float32
	f64s []float64
	bs   []byte
}

func float64ToInt64(v float64) (int64, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < -0x1p63 || v >= 0x1p63 {
		return 0, false
	}
	return int64(v), true
}

func float64ToInt32(v float64) (int32, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < math.MinInt32 || v > math.MaxInt32 {
		return 0, false
	}
	return int32(v), true
}

func (p fbxProp) asInt64() (int64, bool) {
	switch p.kind {
	case 'Y', 'C', 'I', 'L':
		return p.i64, true
	case 'F', 'D':
		return float64ToInt64(p.f64)
	default:
		return 0, false
	}
}

func (p fbxProp) asFloat64() (float64, bool) {
	switch p.kind {
	case 'F', 'D':
		if math.IsNaN(p.f64) || math.IsInf(p.f64, 0) {
			return 0, false
		}
		return p.f64, true
	case 'Y', 'C', 'I', 'L':
		return float64(p.i64), true
	default:
		return 0, false
	}
}

func (p fbxProp) asString() (string, bool) {
	if p.kind == 'S' {
		return p.str, true
	}
	return "", false
}

// fbxNode is a node in the FBX document tree.
type fbxNode struct {
	name       string
	properties []fbxProp
	children   []*fbxNode
}

func (n *fbxNode) firstChild(name string) *fbxNode {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

func (n *fbxNode) childrenNamed(name string) []*fbxNode {
	var out []*fbxNode
	for _, c := range n.children {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}

// fbxFloat64Array extracts a float64 slice from either a binary array property
// or an ASCII `*N { a: ... }` array node.
func (n *fbxNode) float64Array() ([]float64, bool) {
	if n == nil {
		return nil, false
	}
	if len(n.properties) > 0 {
		p := n.properties[0]
		switch p.kind {
		case 'd':
			return p.f64s, true
		case 'f':
			out := make([]float64, len(p.f32s))
			for i, v := range p.f32s {
				out[i] = float64(v)
			}
			return out, true
		case 'i':
			out := make([]float64, len(p.i32s))
			for i, v := range p.i32s {
				out[i] = float64(v)
			}
			return out, true
		case 'l':
			out := make([]float64, len(p.i64s))
			for i, v := range p.i64s {
				out[i] = float64(v)
			}
			return out, true
		}
	}
	if a := n.firstChild("a"); a != nil {
		return a.float64Array()
	}
	// Fallback: inline scalar properties (rare ASCII format without *N).
	if len(n.properties) > 0 {
		out := make([]float64, 0, len(n.properties))
		for _, p := range n.properties {
			v, ok := p.asFloat64()
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}
	return nil, false
}

// fbxInt32Array extracts an int32 slice from either a binary array property
// or an ASCII `*N { a: ... }` array node.
func (n *fbxNode) int32Array() ([]int32, bool) {
	if n == nil {
		return nil, false
	}
	if len(n.properties) > 0 {
		p := n.properties[0]
		switch p.kind {
		case 'i':
			return p.i32s, true
		case 'l':
			out := make([]int32, len(p.i64s))
			for i, v := range p.i64s {
				if v < math.MinInt32 || v > math.MaxInt32 {
					return nil, false
				}
				out[i] = int32(v)
			}
			return out, true
		case 'd':
			out := make([]int32, len(p.f64s))
			for i, v := range p.f64s {
				iv, ok := float64ToInt32(v)
				if !ok {
					return nil, false
				}
				out[i] = iv
			}
			return out, true
		case 'f':
			out := make([]int32, len(p.f32s))
			for i, v := range p.f32s {
				iv, ok := float64ToInt32(float64(v))
				if !ok {
					return nil, false
				}
				out[i] = iv
			}
			return out, true
		}
	}
	if a := n.firstChild("a"); a != nil {
		return a.int32Array()
	}
	if len(n.properties) > 0 {
		out := make([]int32, 0, len(n.properties))
		for _, p := range n.properties {
			v, ok := p.asInt64()
			if !ok || v < math.MinInt32 || v > math.MaxInt32 {
				return nil, false
			}
			out = append(out, int32(v))
		}
		return out, true
	}
	return nil, false
}

// fbxInt64Array extracts an int64 slice from either a binary array property
// or an ASCII `*N { a: ... }` array node.
func (n *fbxNode) int64Array() ([]int64, bool) {
	if n == nil {
		return nil, false
	}
	if len(n.properties) > 0 {
		p := n.properties[0]
		switch p.kind {
		case 'l':
			return p.i64s, true
		case 'i':
			out := make([]int64, len(p.i32s))
			for i, v := range p.i32s {
				out[i] = int64(v)
			}
			return out, true
		case 'd':
			out := make([]int64, len(p.f64s))
			for i, v := range p.f64s {
				iv, ok := float64ToInt64(v)
				if !ok {
					return nil, false
				}
				out[i] = iv
			}
			return out, true
		}
	}
	if a := n.firstChild("a"); a != nil {
		return a.int64Array()
	}
	if len(n.properties) > 0 {
		out := make([]int64, 0, len(n.properties))
		for _, p := range n.properties {
			v, ok := p.asInt64()
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}
	return nil, false
}

type fbxBudget struct {
	decodedBytes uint64
	nodes        int
	props        int
	limit        uint64
}

func newFBXBudget() *fbxBudget {
	return &fbxBudget{limit: maxFBXDecodedBytes}
}

func (b *fbxBudget) chargeBytes(n uint64) error {
	if n > b.limit || b.decodedBytes > b.limit-n {
		return fmt.Errorf("decoded FBX data exceeds %d byte limit", b.limit)
	}
	b.decodedBytes += n
	return nil
}

func (b *fbxBudget) addNode() error {
	b.nodes++
	if b.nodes > maxFBXNodes {
		return fmt.Errorf("FBX node count exceeds limit %d", maxFBXNodes)
	}
	return nil
}

func (b *fbxBudget) addProp() error {
	b.props++
	if b.props > maxFBXTotalProps {
		return fmt.Errorf("FBX total property count exceeds limit %d", maxFBXTotalProps)
	}
	return nil
}

func isFBXBinary(data []byte) bool {
	return len(data) >= len(fbxBinaryMagic) && string(data[:len(fbxBinaryMagic)]) == fbxBinaryMagic
}

// parseFBX parses either a binary (v7100–v7700) or ASCII FBX document into a
// root fbxNode whose children are the top-level records.
func parseFBX(data []byte, budget *fbxBudget, prefix string) (*fbxNode, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%s: empty input", prefix)
	}
	if isFBXBinary(data) {
		return parseFBXBinary(data, budget, prefix)
	}
	// Reject truncated binary magic header cleanly instead of falling through to ASCII.
	if len(data) < len(fbxBinaryMagic) && bytes.HasPrefix([]byte(fbxBinaryMagic), data) {
		return nil, fmt.Errorf("%s: truncated binary FBX header", prefix)
	}
	return parseFBXASCII(data, budget, prefix)
}

// --- Binary FBX Parser (v7100–v7400 32-bit, v7500–v7700 64-bit) ---

type fbxBinParser struct {
	data     []byte
	pos      uint64
	is64     bool
	nullSize uint64
	budget   *fbxBudget
	prefix   string
}

func parseFBXBinary(data []byte, budget *fbxBudget, prefix string) (*fbxNode, error) {
	if len(data) < fbxBinaryHeaderBytes {
		return nil, fmt.Errorf("%s: truncated binary FBX header (%d bytes, need %d)", prefix, len(data), fbxBinaryHeaderBytes)
	}
	if data[21] != 0x1A || data[22] != 0x00 {
		return nil, fmt.Errorf("%s: invalid binary FBX header magic bytes 0x%02x 0x%02x", prefix, data[21], data[22])
	}
	version := binary.LittleEndian.Uint32(data[23:27])
	if version < fbxMinBinaryVersion || version > fbxMaxBinaryVersion {
		return nil, fmt.Errorf("%s: unsupported binary FBX version %d (supported %d–%d)", prefix, version, fbxMinBinaryVersion, fbxMaxBinaryVersion)
	}
	is64 := version >= fbxVersion64Bit
	nullSize := uint64(fbxNullRecord32Bytes)
	if is64 {
		nullSize = fbxNullRecord64Bytes
	}
	p := &fbxBinParser{
		data:     data,
		pos:      fbxBinaryHeaderBytes,
		is64:     is64,
		nullSize: nullSize,
		budget:   budget,
		prefix:   prefix,
	}
	root := &fbxNode{name: ""}
	fileLen := uint64(len(data))
	closedBySentinel := false
	for p.pos < fileLen {
		node, isNull, err := p.readNode(fileLen, 0)
		if err != nil {
			return nil, err
		}
		if isNull {
			closedBySentinel = true
			break
		}
		root.children = append(root.children, node)
	}
	if !closedBySentinel {
		return nil, fmt.Errorf("%s: truncated binary FBX (missing top-level sentinel)", prefix)
	}
	return root, nil
}

func (p *fbxBinParser) readNode(parentEnd uint64, depth int) (*fbxNode, bool, error) {
	if depth > maxFBXDepth {
		return nil, false, fmt.Errorf("%s: binary node nesting exceeds depth limit %d", p.prefix, maxFBXDepth)
	}
	startPos := p.pos
	if parentEnd < startPos || parentEnd-startPos < p.nullSize {
		return nil, false, fmt.Errorf("%s: truncated binary node header at offset %d", p.prefix, startPos)
	}

	var endOffset, numProps, propListLen uint64
	if p.is64 {
		endOffset = binary.LittleEndian.Uint64(p.data[p.pos : p.pos+8])
		numProps = binary.LittleEndian.Uint64(p.data[p.pos+8 : p.pos+16])
		propListLen = binary.LittleEndian.Uint64(p.data[p.pos+16 : p.pos+24])
		p.pos += 24
	} else {
		endOffset = uint64(binary.LittleEndian.Uint32(p.data[p.pos : p.pos+4]))
		numProps = uint64(binary.LittleEndian.Uint32(p.data[p.pos+4 : p.pos+8]))
		propListLen = uint64(binary.LittleEndian.Uint32(p.data[p.pos+8 : p.pos+12]))
		p.pos += 12
	}
	nameLen := uint64(p.data[p.pos])
	p.pos++

	if endOffset == 0 && numProps == 0 && propListLen == 0 && nameLen == 0 {
		return nil, true, nil
	}
	if endOffset <= p.pos || endOffset > parentEnd {
		return nil, false, fmt.Errorf("%s: corrupt binary node endOffset %d at offset %d (bounds [%d, %d])", p.prefix, endOffset, startPos, p.pos, parentEnd)
	}
	if nameLen > endOffset-p.pos {
		return nil, false, fmt.Errorf("%s: binary node name length %d exceeds node bounds at offset %d", p.prefix, nameLen, startPos)
	}
	name := string(p.data[p.pos : p.pos+nameLen])
	p.pos += nameLen

	if err := p.budget.addNode(); err != nil {
		return nil, false, fmt.Errorf("%s: %w", p.prefix, err)
	}
	if numProps > maxFBXPropsPerNode {
		return nil, false, fmt.Errorf("%s: node %q property count %d exceeds limit %d", p.prefix, name, numProps, maxFBXPropsPerNode)
	}
	if propListLen > endOffset-p.pos {
		return nil, false, fmt.Errorf("%s: node %q property list length %d exceeds node bounds at offset %d", p.prefix, name, propListLen, startPos)
	}

	propEnd := p.pos + propListLen
	var props []fbxProp
	if numProps > 0 {
		props = make([]fbxProp, 0, min(numProps, 64))
	}
	for i := uint64(0); i < numProps; i++ {
		if err := p.budget.addProp(); err != nil {
			return nil, false, fmt.Errorf("%s: %w", p.prefix, err)
		}
		prop, err := p.readProperty(propEnd)
		if err != nil {
			return nil, false, fmt.Errorf("%s: node %q property %d: %w", p.prefix, name, i, err)
		}
		props = append(props, prop)
	}
	if p.pos != propEnd {
		return nil, false, fmt.Errorf("%s: node %q property list ended at offset %d, expected %d", p.prefix, name, p.pos, propEnd)
	}

	node := &fbxNode{
		name:       name,
		properties: props,
	}

	if p.pos < endOffset {
		closedChildren := false
		for p.pos < endOffset {
			child, isNull, err := p.readNode(endOffset, depth+1)
			if err != nil {
				return nil, false, err
			}
			if isNull {
				closedChildren = true
				break
			}
			node.children = append(node.children, child)
		}
		if !closedChildren || p.pos != endOffset {
			return nil, false, fmt.Errorf("%s: node %q children ended at offset %d, expected %d", p.prefix, name, p.pos, endOffset)
		}
	}
	return node, false, nil
}

func (p *fbxBinParser) readProperty(propEnd uint64) (fbxProp, error) {
	if p.pos >= propEnd {
		return fbxProp{}, errors.New("unexpected end of property list")
	}
	typ := p.data[p.pos]
	p.pos++
	rem := propEnd - p.pos

	switch typ {
	case 'Y': // int16
		if rem < 2 {
			return fbxProp{}, errors.New("truncated int16 property")
		}
		v := int16(binary.LittleEndian.Uint16(p.data[p.pos : p.pos+2]))
		p.pos += 2
		return fbxProp{kind: 'Y', i64: int64(v)}, nil
	case 'C': // bool / byte
		if rem < 1 {
			return fbxProp{}, errors.New("truncated bool property")
		}
		v := p.data[p.pos]
		p.pos++
		return fbxProp{kind: 'C', i64: int64(v & 1)}, nil
	case 'I': // int32
		if rem < 4 {
			return fbxProp{}, errors.New("truncated int32 property")
		}
		v := int32(binary.LittleEndian.Uint32(p.data[p.pos : p.pos+4]))
		p.pos += 4
		return fbxProp{kind: 'I', i64: int64(v)}, nil
	case 'F': // float32
		if rem < 4 {
			return fbxProp{}, errors.New("truncated float32 property")
		}
		v := math.Float32frombits(binary.LittleEndian.Uint32(p.data[p.pos : p.pos+4]))
		p.pos += 4
		return fbxProp{kind: 'F', f64: float64(v)}, nil
	case 'D': // float64
		if rem < 8 {
			return fbxProp{}, errors.New("truncated float64 property")
		}
		v := math.Float64frombits(binary.LittleEndian.Uint64(p.data[p.pos : p.pos+8]))
		p.pos += 8
		return fbxProp{kind: 'D', f64: v}, nil
	case 'L': // int64
		if rem < 8 {
			return fbxProp{}, errors.New("truncated int64 property")
		}
		v := int64(binary.LittleEndian.Uint64(p.data[p.pos : p.pos+8]))
		p.pos += 8
		return fbxProp{kind: 'L', i64: v}, nil
	case 'S', 'R': // string or raw binary
		if rem < 4 {
			return fbxProp{}, errors.New("truncated string/raw length")
		}
		slen := uint64(binary.LittleEndian.Uint32(p.data[p.pos : p.pos+4]))
		p.pos += 4
		if slen > propEnd-p.pos {
			return fbxProp{}, fmt.Errorf("string/raw length %d exceeds property bounds", slen)
		}
		if typ == 'S' && slen > maxFBXStringBytes {
			return fbxProp{}, fmt.Errorf("string length %d exceeds limit %d", slen, maxFBXStringBytes)
		}
		if err := p.budget.chargeBytes(slen); err != nil {
			return fbxProp{}, err
		}
		slice := p.data[p.pos : p.pos+slen]
		p.pos += slen
		if typ == 'S' {
			return fbxProp{kind: 'S', str: string(slice)}, nil
		}
		raw := make([]byte, len(slice))
		copy(raw, slice)
		return fbxProp{kind: 'R', raw: raw}, nil
	case 'f', 'd', 'l', 'i', 'b', 'c':
		return p.readArrayProperty(typ, propEnd)
	default:
		return fbxProp{}, fmt.Errorf("unknown binary property type 0x%02x", typ)
	}
}

func (p *fbxBinParser) readArrayProperty(typ byte, propEnd uint64) (fbxProp, error) {
	if propEnd-p.pos < 12 {
		return fbxProp{}, errors.New("truncated array property header")
	}
	arrLen := uint64(binary.LittleEndian.Uint32(p.data[p.pos : p.pos+4]))
	encoding := binary.LittleEndian.Uint32(p.data[p.pos+4 : p.pos+8])
	compLen := uint64(binary.LittleEndian.Uint32(p.data[p.pos+8 : p.pos+12]))
	p.pos += 12

	if arrLen > maxFBXArrayElements {
		return fbxProp{}, fmt.Errorf("array length %d exceeds limit %d", arrLen, maxFBXArrayElements)
	}
	if compLen > propEnd-p.pos {
		return fbxProp{}, fmt.Errorf("array compressed length %d exceeds property bounds", compLen)
	}
	var elemSize uint64
	switch typ {
	case 'f', 'i':
		elemSize = 4
	case 'd', 'l':
		elemSize = 8
	case 'b', 'c':
		elemSize = 1
	}
	expectedBytes := arrLen * elemSize
	if err := p.budget.chargeBytes(expectedBytes); err != nil {
		return fbxProp{}, err
	}

	payload := p.data[p.pos : p.pos+compLen]
	p.pos += compLen

	var raw []byte
	switch encoding {
	case 0:
		if compLen != expectedBytes {
			return fbxProp{}, fmt.Errorf("uncompressed array byte length %d does not match expected %d", compLen, expectedBytes)
		}
		raw = payload
	case 1:
		zr, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			return fbxProp{}, fmt.Errorf("zlib array header: %w", err)
		}
		// Bound decompression strictly to expectedBytes+1 to prevent zip-bomb amplification.
		decoded, err := io.ReadAll(io.LimitReader(zr, int64(expectedBytes)+1))
		closeErr := zr.Close()
		if err != nil {
			return fbxProp{}, fmt.Errorf("zlib array decode: %w", err)
		}
		if uint64(len(decoded)) != expectedBytes {
			return fbxProp{}, fmt.Errorf("zlib array decoded %d bytes, expected %d", len(decoded), expectedBytes)
		}
		if closeErr != nil {
			return fbxProp{}, fmt.Errorf("zlib array checksum: %w", closeErr)
		}
		raw = decoded
	default:
		return fbxProp{}, fmt.Errorf("unsupported array encoding %d", encoding)
	}

	n := int(arrLen)
	switch typ {
	case 'f':
		out := make([]float32, n)
		for i := range n {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
		}
		return fbxProp{kind: 'f', f32s: out}, nil
	case 'd':
		out := make([]float64, n)
		for i := range n {
			out[i] = math.Float64frombits(binary.LittleEndian.Uint64(raw[i*8 : i*8+8]))
		}
		return fbxProp{kind: 'd', f64s: out}, nil
	case 'i':
		out := make([]int32, n)
		for i := range n {
			out[i] = int32(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
		}
		return fbxProp{kind: 'i', i32s: out}, nil
	case 'l':
		out := make([]int64, n)
		for i := range n {
			out[i] = int64(binary.LittleEndian.Uint64(raw[i*8 : i*8+8]))
		}
		return fbxProp{kind: 'l', i64s: out}, nil
	default: // 'b', 'c'
		out := make([]byte, n)
		copy(out, raw)
		return fbxProp{kind: typ, bs: out}, nil
	}
}

// --- ASCII FBX Parser ---

type fbxASCIIParser struct {
	data   []byte
	pos    int
	line   int
	budget *fbxBudget
	prefix string
}

func parseFBXASCII(data []byte, budget *fbxBudget, prefix string) (*fbxNode, error) {
	// Strip UTF-8 BOM if present.
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	// Reject obvious binary files quickly.
	checkLen := min(len(data), 512)
	for i := range checkLen {
		if data[i] == 0 {
			return nil, fmt.Errorf("%s: not a valid binary or ASCII FBX file", prefix)
		}
	}
	p := &fbxASCIIParser{
		data:   data,
		pos:    0,
		line:   1,
		budget: budget,
		prefix: prefix,
	}
	root := &fbxNode{name: ""}
	for {
		p.skipWSAndComments()
		if p.pos >= len(p.data) {
			break
		}
		if p.data[p.pos] == '}' {
			return nil, fmt.Errorf("%s: line %d: unexpected '}' at top level", prefix, p.line)
		}
		node, err := p.parseNode(0)
		if err != nil {
			return nil, err
		}
		root.children = append(root.children, node)
	}
	// Verify at least one canonical FBX top-level section exists so unrelated text files fail cleanly.
	validSection := false
	for _, c := range root.children {
		switch c.name {
		case "FBXHeaderExtension", "GlobalSettings", "Objects", "Connections", "Definitions", "Documents", "Takes":
			validSection = true
		}
		if validSection {
			break
		}
	}
	if !validSection {
		return nil, fmt.Errorf("%s: missing standard FBX top-level sections", prefix)
	}
	return root, nil
}

func (p *fbxASCIIParser) skipWSAndComments() {
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch c {
		case ' ', '\t', '\r':
			p.pos++
		case '\n':
			p.pos++
			p.line++
		case ';':
			p.pos++
			for p.pos < len(p.data) && p.data[p.pos] != '\n' {
				p.pos++
			}
		default:
			return
		}
	}
}

func isASCIIIdentStart(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
}

func isASCIIIdentCont(c byte) bool {
	return isASCIIIdentStart(c) || (c >= '0' && c <= '9') || c == '-' || c == '.'
}

func (p *fbxASCIIParser) parseIdent() (string, error) {
	start := p.pos
	if p.pos >= len(p.data) || !isASCIIIdentStart(p.data[p.pos]) {
		return "", fmt.Errorf("%s: line %d: expected identifier", p.prefix, p.line)
	}
	p.pos++
	for p.pos < len(p.data) && isASCIIIdentCont(p.data[p.pos]) {
		p.pos++
	}
	return string(p.data[start:p.pos]), nil
}

// peekIsNodeStart reports whether the current position (after skipping spaces/comments)
// begins a sibling `Ident:` node header rather than a bare value token.
func (p *fbxASCIIParser) peekIsNodeStart() bool {
	i := p.pos
	if i >= len(p.data) || !isASCIIIdentStart(p.data[i]) {
		return false
	}
	i++
	for i < len(p.data) && isASCIIIdentCont(p.data[i]) {
		i++
	}
	for i < len(p.data) && (p.data[i] == ' ' || p.data[i] == '\t') {
		i++
	}
	return i < len(p.data) && p.data[i] == ':'
}

func (p *fbxASCIIParser) parseNode(depth int) (*fbxNode, error) {
	if depth > maxFBXDepth {
		return nil, fmt.Errorf("%s: line %d: nesting exceeds depth limit %d", p.prefix, p.line, maxFBXDepth)
	}
	if err := p.budget.addNode(); err != nil {
		return nil, fmt.Errorf("%s: line %d: %w", p.prefix, p.line, err)
	}
	name, err := p.parseIdent()
	if err != nil {
		return nil, err
	}
	// Skip horizontal whitespace before ':'.
	for p.pos < len(p.data) && (p.data[p.pos] == ' ' || p.data[p.pos] == '\t') {
		p.pos++
	}
	if p.pos >= len(p.data) || p.data[p.pos] != ':' {
		return nil, fmt.Errorf("%s: line %d: expected ':' after node name %q", p.prefix, p.line, name)
	}
	p.pos++ // consume ':'

	p.skipWSAndComments()
	node := &fbxNode{name: name}

	// Check for ASCII array node syntax: `Name: *N { a: v0,v1,... }`
	if p.pos < len(p.data) && p.data[p.pos] == '*' {
		prop, err := p.parseASCIIArray(name)
		if err != nil {
			return nil, err
		}
		node.properties = []fbxProp{prop}
		return node, nil
	}

	// Parse comma-separated properties if present before '{', '}', EOF, or next sibling `Ident:`.
	if p.pos < len(p.data) && p.data[p.pos] != '{' && p.data[p.pos] != '}' && !p.peekIsNodeStart() {
		for {
			if len(node.properties) >= maxFBXPropsPerNode {
				return nil, fmt.Errorf("%s: line %d: node %q property count exceeds limit %d", p.prefix, p.line, name, maxFBXPropsPerNode)
			}
			if err := p.budget.addProp(); err != nil {
				return nil, fmt.Errorf("%s: line %d: %w", p.prefix, p.line, err)
			}
			prop, err := p.parseASCIIProp()
			if err != nil {
				return nil, err
			}
			node.properties = append(node.properties, prop)

			p.skipWSAndComments()
			if p.pos < len(p.data) && p.data[p.pos] == ',' {
				p.pos++
				p.skipWSAndComments()
				continue
			}
			break
		}
	}

	// Optional brace-delimited children block.
	if p.pos < len(p.data) && p.data[p.pos] == '{' {
		p.pos++
		for {
			p.skipWSAndComments()
			if p.pos >= len(p.data) {
				return nil, fmt.Errorf("%s: line %d: unterminated '{' in node %q", p.prefix, p.line, name)
			}
			if p.data[p.pos] == '}' {
				p.pos++
				break
			}
			child, err := p.parseNode(depth + 1)
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, child)
		}
	}

	return node, nil
}

func (p *fbxASCIIParser) parseASCIIArray(nodeName string) (fbxProp, error) {
	p.pos++ // consume '*'
	numStart := p.pos
	for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
		p.pos++
	}
	if p.pos == numStart {
		return fbxProp{}, fmt.Errorf("%s: line %d: expected array length after '*' in %q", p.prefix, p.line, nodeName)
	}
	count64, err := strconv.ParseInt(string(p.data[numStart:p.pos]), 10, 64)
	if err != nil || count64 < 0 || count64 > maxFBXArrayElements {
		return fbxProp{}, fmt.Errorf("%s: line %d: invalid array length in %q", p.prefix, p.line, nodeName)
	}
	count := int(count64)

	p.skipWSAndComments()
	if p.pos >= len(p.data) || p.data[p.pos] != '{' {
		return fbxProp{}, fmt.Errorf("%s: line %d: expected '{' after *%d in %q", p.prefix, p.line, count, nodeName)
	}
	p.pos++
	p.skipWSAndComments()

	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		if count != 0 {
			return fbxProp{}, fmt.Errorf("%s: line %d: array %q declared %d elements but body is empty", p.prefix, p.line, nodeName, count)
		}
		return fbxProp{kind: 'd'}, nil
	}

	ident, err := p.parseIdent()
	if err != nil || ident != "a" {
		return fbxProp{}, fmt.Errorf("%s: line %d: expected 'a:' inside array %q", p.prefix, p.line, nodeName)
	}
	for p.pos < len(p.data) && (p.data[p.pos] == ' ' || p.data[p.pos] == '\t') {
		p.pos++
	}
	if p.pos >= len(p.data) || p.data[p.pos] != ':' {
		return fbxProp{}, fmt.Errorf("%s: line %d: expected ':' after 'a' in array %q", p.prefix, p.line, nodeName)
	}
	p.pos++
	p.skipWSAndComments()

	if count == 0 {
		if p.pos >= len(p.data) || p.data[p.pos] != '}' {
			return fbxProp{}, fmt.Errorf("%s: line %d: expected '}' for empty array %q", p.prefix, p.line, nodeName)
		}
		p.pos++
		return fbxProp{kind: 'd'}, nil
	}

	// Each element needs at least one digit plus a comma separator (2*count - 1 bytes).
	// Validate remaining input before charging or allocating to prevent tiny-input DoS.
	if count > (len(p.data)-p.pos+1)/2 {
		return fbxProp{}, fmt.Errorf("%s: line %d: array %q declares %d elements exceeding remaining input bytes", p.prefix, p.line, nodeName, count)
	}
	if err := p.budget.chargeBytes(uint64(count) * 8); err != nil {
		return fbxProp{}, fmt.Errorf("%s: line %d: %w", p.prefix, p.line, err)
	}

	// Detect whether values are pure integers (KeyTime / PolygonVertexIndex / Indexes) or floats.
	allInt := true
	initCap := min(count, 4096)
	ints := make([]int64, 0, initCap)
	var floats []float64

	for i := range count {
		tok, isFloat, err := p.readASCIINumberToken()
		if err != nil {
			return fbxProp{}, fmt.Errorf("%s: line %d: array %q element %d: %w", p.prefix, p.line, nodeName, i, err)
		}
		if allInt && !isFloat {
			iv, err := strconv.ParseInt(tok, 10, 64)
			if err == nil {
				ints = append(ints, iv)
			} else {
				allInt = false
				floats = make([]float64, len(ints), max(len(ints)+1, initCap))
				for j, v := range ints {
					floats[j] = float64(v)
				}
				ints = nil
				fv, ferr := strconv.ParseFloat(tok, 64)
				if ferr != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
					return fbxProp{}, fmt.Errorf("%s: line %d: array %q element %d: invalid number %q", p.prefix, p.line, nodeName, i, tok)
				}
				floats = append(floats, fv)
			}
		} else {
			if allInt {
				allInt = false
				floats = make([]float64, len(ints), max(len(ints)+1, initCap))
				for j, v := range ints {
					floats[j] = float64(v)
				}
				ints = nil
			}
			fv, ferr := strconv.ParseFloat(tok, 64)
			if ferr != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
				return fbxProp{}, fmt.Errorf("%s: line %d: array %q element %d: invalid number %q", p.prefix, p.line, nodeName, i, tok)
			}
			floats = append(floats, fv)
		}

		p.skipWSAndComments()
		if i+1 < count {
			if p.pos >= len(p.data) || p.data[p.pos] != ',' {
				return fbxProp{}, fmt.Errorf("%s: line %d: array %q truncated at element %d of %d", p.prefix, p.line, nodeName, i+1, count)
			}
			p.pos++
			p.skipWSAndComments()
		}
	}

	if p.pos < len(p.data) && p.data[p.pos] == ',' {
		return fbxProp{}, fmt.Errorf("%s: line %d: array %q has more than declared %d elements", p.prefix, p.line, nodeName, count)
	}
	if p.pos >= len(p.data) || p.data[p.pos] != '}' {
		return fbxProp{}, fmt.Errorf("%s: line %d: expected '}' closing array %q", p.prefix, p.line, nodeName)
	}
	p.pos++

	if allInt {
		return fbxProp{kind: 'l', i64s: ints}, nil
	}
	return fbxProp{kind: 'd', f64s: floats}, nil
}

func (p *fbxASCIIParser) readASCIINumberToken() (tok string, isFloat bool, err error) {
	start := p.pos
	if p.pos >= len(p.data) {
		return "", false, errors.New("unexpected EOF")
	}
	if p.data[p.pos] == '+' || p.data[p.pos] == '-' {
		p.pos++
	}
	digits := 0
	for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
		p.pos++
		digits++
	}
	if p.pos < len(p.data) && p.data[p.pos] == '.' {
		isFloat = true
		p.pos++
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
			digits++
		}
	}
	if digits == 0 {
		return "", false, errors.New("expected number")
	}
	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		isFloat = true
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		expDigits := 0
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
			expDigits++
		}
		if expDigits == 0 {
			return "", false, errors.New("invalid exponent in number")
		}
	}
	return string(p.data[start:p.pos]), isFloat, nil
}

func (p *fbxASCIIParser) parseASCIIProp() (fbxProp, error) {
	if p.pos >= len(p.data) {
		return fbxProp{}, fmt.Errorf("%s: line %d: unexpected EOF reading property", p.prefix, p.line)
	}
	c := p.data[p.pos]
	if c == '"' {
		p.pos++
		start := p.pos
		for p.pos < len(p.data) && p.data[p.pos] != '"' {
			if p.data[p.pos] == '\n' {
				p.line++
			}
			p.pos++
		}
		if p.pos >= len(p.data) {
			return fbxProp{}, fmt.Errorf("%s: line %d: unterminated string literal", p.prefix, p.line)
		}
		slen := uint64(p.pos - start)
		if slen > maxFBXStringBytes {
			return fbxProp{}, fmt.Errorf("%s: line %d: string exceeds %d byte limit", p.prefix, p.line, maxFBXStringBytes)
		}
		if err := p.budget.chargeBytes(slen); err != nil {
			return fbxProp{}, fmt.Errorf("%s: line %d: %w", p.prefix, p.line, err)
		}
		s := string(p.data[start:p.pos])
		p.pos++ // closing '"'
		return fbxProp{kind: 'S', str: s}, nil
	}
	if c == '-' || c == '+' || (c >= '0' && c <= '9') || c == '.' {
		tok, isFloat, err := p.readASCIINumberToken()
		if err != nil {
			return fbxProp{}, fmt.Errorf("%s: line %d: %w", p.prefix, p.line, err)
		}
		if !isFloat {
			if iv, err := strconv.ParseInt(tok, 10, 64); err == nil {
				return fbxProp{kind: 'L', i64: iv}, nil
			}
		}
		fv, err := strconv.ParseFloat(tok, 64)
		if err != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
			return fbxProp{}, fmt.Errorf("%s: line %d: invalid number %q", p.prefix, p.line, tok)
		}
		return fbxProp{kind: 'D', f64: fv}, nil
	}
	if isASCIIIdentStart(c) {
		ident, err := p.parseIdent()
		if err != nil {
			return fbxProp{}, err
		}
		switch strings.ToLower(ident) {
		case "nan", "inf", "infinity":
			return fbxProp{}, fmt.Errorf("%s: line %d: non-finite value %q", p.prefix, p.line, ident)
		}
		return fbxProp{kind: 'S', str: ident}, nil
	}
	return fbxProp{}, fmt.Errorf("%s: line %d: unexpected character %q in property", p.prefix, p.line, c)
}
