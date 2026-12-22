package gltf

import (
	"bytes"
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
	maxPCDFileBytes    = 128 << 20 // 128 MiB
	maxPCDHeaderBytes  = 1 << 20   // 1 MiB
	maxPCDDecodedBytes = DefaultMaxDecodedBytes / 2
	maxPCDFields       = 128
	maxPCDFieldCount   = 64
	maxPCDPoints       = 4_000_000
)

// LoadPCD decodes a Point Cloud Library (.pcd) file (ASCII, binary, or
// binary_compressed LZF) from r into a validated glTF Document containing a
// ModePoints mesh primitive.
func LoadPCD(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil PCD reader")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxPCDFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gltf: read PCD: %w", err)
	}
	if len(data) > maxPCDFileBytes {
		return nil, fmt.Errorf("gltf: PCD exceeds %d byte limit", maxPCDFileBytes)
	}
	return importPCD(data, "")
}

// LoadPCDBytes decodes a Point Cloud Library (.pcd) document from data into a
// validated glTF Document containing a ModePoints mesh primitive.
func LoadPCDBytes(data []byte) (*Document, error) {
	if len(data) > maxPCDFileBytes {
		return nil, fmt.Errorf("gltf: PCD exceeds %d byte limit", maxPCDFileBytes)
	}
	return importPCD(data, "")
}

// LoadPCDFS reads and decodes a Point Cloud Library (.pcd) file at path from
// fsys into a validated glTF Document containing a ModePoints mesh primitive.
func LoadPCDFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxPCDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read PCD %s: %w", path, err)
	}
	return importPCD(data, path)
}

func pcdErrPrefix(path string) string {
	if path == "" {
		return "gltf: parse PCD"
	}
	return fmt.Sprintf("gltf: parse PCD %s", path)
}

type pcdDataEncoding int

const (
	pcdEncodingUnknown pcdDataEncoding = iota
	pcdEncodingASCII
	pcdEncodingBinary
	pcdEncodingBinaryCompressed
)

type pcdField struct {
	name      string
	size      int
	typ       byte // 'I', 'U', 'F'
	count     int
	byteOff   int // offset within one AoS point record
	tokenOff  int // offset in ASCII line tokens
	byteWidth int // size * count
}

type pcdHeader struct {
	version     string
	fields      []pcdField
	width       int
	height      int
	points      int
	viewpoint   [7]float32
	encoding    pcdDataEncoding
	pointStride int
	totalTokens int
	bodyOffset  int
	headerLine  int
}

func parsePCDHeader(data []byte, path string) (*pcdHeader, error) {
	prefix := pcdErrPrefix(path)
	if len(data) == 0 {
		return nil, fmt.Errorf("%s: empty input", prefix)
	}
	limit := min(len(data), maxPCDHeaderBytes)
	hdr := &pcdHeader{
		viewpoint: [7]float32{0, 0, 0, 1, 0, 0, 0},
	}

	var (
		fieldNames []string
		fieldSizes []int
		fieldTypes []byte
		fieldCnts  []int
		hasVersion bool
		hasWidth   bool
		hasHeight  bool
		hasPoints  bool
		off        int
		lineNum    int
	)

	for off < limit {
		nl := bytes.IndexByte(data[off:limit], '\n')
		var rawLine []byte
		var nextOff int
		if nl < 0 {
			if limit < len(data) {
				return nil, fmt.Errorf("%s: header exceeds %d byte limit", prefix, maxPCDHeaderBytes)
			}
			rawLine = data[off:limit]
			nextOff = limit
		} else {
			rawLine = data[off : off+nl]
			nextOff = off + nl + 1
		}
		lineNum++
		off = nextOff
		if len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\r' {
			rawLine = rawLine[:len(rawLine)-1]
		}
		line := strings.TrimSpace(string(rawLine))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		tokens := strings.Fields(line)
		kw := strings.ToUpper(tokens[0])
		switch kw {
		case "VERSION":
			if len(tokens) != 2 {
				return nil, fmt.Errorf("%s: line %d: malformed VERSION", prefix, lineNum)
			}
			v := strings.TrimPrefix(tokens[1], "v")
			switch v {
			case "0.7", ".7", "0.6", ".6", "0.5", ".5":
				hdr.version = v
				hasVersion = true
			default:
				return nil, fmt.Errorf("%s: line %d: unsupported PCD version %q", prefix, lineNum, tokens[1])
			}
		case "FIELDS", "COLUMNS":
			if len(tokens) < 2 {
				return nil, fmt.Errorf("%s: line %d: empty FIELDS", prefix, lineNum)
			}
			if len(tokens)-1 > maxPCDFields {
				return nil, fmt.Errorf("%s: line %d: field count %d exceeds limit %d", prefix, lineNum, len(tokens)-1, maxPCDFields)
			}
			fieldNames = append([]string(nil), tokens[1:]...)
		case "SIZE":
			if len(tokens) < 2 {
				return nil, fmt.Errorf("%s: line %d: empty SIZE", prefix, lineNum)
			}
			if len(tokens)-1 > maxPCDFields {
				return nil, fmt.Errorf("%s: line %d: SIZE count %d exceeds limit %d", prefix, lineNum, len(tokens)-1, maxPCDFields)
			}
			fieldSizes = make([]int, len(tokens)-1)
			for i, tok := range tokens[1:] {
				sz, err := strconv.Atoi(tok)
				if err != nil || (sz != 1 && sz != 2 && sz != 4 && sz != 8) {
					return nil, fmt.Errorf("%s: line %d: invalid field SIZE %q", prefix, lineNum, tok)
				}
				fieldSizes[i] = sz
			}
		case "TYPE":
			if len(tokens) < 2 {
				return nil, fmt.Errorf("%s: line %d: empty TYPE", prefix, lineNum)
			}
			if len(tokens)-1 > maxPCDFields {
				return nil, fmt.Errorf("%s: line %d: TYPE count %d exceeds limit %d", prefix, lineNum, len(tokens)-1, maxPCDFields)
			}
			fieldTypes = make([]byte, len(tokens)-1)
			for i, tok := range tokens[1:] {
				if len(tok) != 1 {
					return nil, fmt.Errorf("%s: line %d: invalid field TYPE %q", prefix, lineNum, tok)
				}
				c := strings.ToUpper(tok)[0]
				if c != 'I' && c != 'U' && c != 'F' {
					return nil, fmt.Errorf("%s: line %d: unsupported field TYPE %q", prefix, lineNum, tok)
				}
				fieldTypes[i] = c
			}
		case "COUNT":
			if len(tokens) < 2 {
				return nil, fmt.Errorf("%s: line %d: empty COUNT", prefix, lineNum)
			}
			if len(tokens)-1 > maxPCDFields {
				return nil, fmt.Errorf("%s: line %d: COUNT length %d exceeds limit %d", prefix, lineNum, len(tokens)-1, maxPCDFields)
			}
			fieldCnts = make([]int, len(tokens)-1)
			for i, tok := range tokens[1:] {
				c, err := strconv.Atoi(tok)
				if err != nil || c < 1 || c > maxPCDFieldCount {
					return nil, fmt.Errorf("%s: line %d: invalid field COUNT %q", prefix, lineNum, tok)
				}
				fieldCnts[i] = c
			}
		case "WIDTH":
			if len(tokens) != 2 {
				return nil, fmt.Errorf("%s: line %d: malformed WIDTH", prefix, lineNum)
			}
			w, err := strconv.ParseInt(tokens[1], 10, 64)
			if err != nil || w <= 0 || w > maxPCDPoints {
				return nil, fmt.Errorf("%s: line %d: invalid WIDTH %q", prefix, lineNum, tokens[1])
			}
			hdr.width, hasWidth = int(w), true
		case "HEIGHT":
			if len(tokens) != 2 {
				return nil, fmt.Errorf("%s: line %d: malformed HEIGHT", prefix, lineNum)
			}
			h, err := strconv.ParseInt(tokens[1], 10, 64)
			if err != nil || h <= 0 || h > maxPCDPoints {
				return nil, fmt.Errorf("%s: line %d: invalid HEIGHT %q", prefix, lineNum, tokens[1])
			}
			hdr.height, hasHeight = int(h), true
		case "VIEWPOINT":
			if len(tokens) != 8 {
				return nil, fmt.Errorf("%s: line %d: VIEWPOINT requires 7 values", prefix, lineNum)
			}
			for i := range 7 {
				v, err := strconv.ParseFloat(tokens[i+1], 32)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, fmt.Errorf("%s: line %d: invalid VIEWPOINT value %q", prefix, lineNum, tokens[i+1])
				}
				hdr.viewpoint[i] = float32(v)
			}
		case "POINTS":
			if len(tokens) != 2 {
				return nil, fmt.Errorf("%s: line %d: malformed POINTS", prefix, lineNum)
			}
			p, err := strconv.ParseInt(tokens[1], 10, 64)
			if err != nil || p <= 0 || p > maxPCDPoints {
				return nil, fmt.Errorf("%s: line %d: invalid POINTS %q", prefix, lineNum, tokens[1])
			}
			hdr.points, hasPoints = int(p), true
		case "DATA":
			if len(tokens) != 2 {
				return nil, fmt.Errorf("%s: line %d: malformed DATA declaration", prefix, lineNum)
			}
			switch strings.ToLower(tokens[1]) {
			case "ascii":
				hdr.encoding = pcdEncodingASCII
			case "binary":
				hdr.encoding = pcdEncodingBinary
			case "binary_compressed":
				hdr.encoding = pcdEncodingBinaryCompressed
			default:
				return nil, fmt.Errorf("%s: line %d: unsupported DATA encoding %q", prefix, lineNum, tokens[1])
			}
			hdr.bodyOffset = off
			hdr.headerLine = lineNum
			goto headerDone
		default:
			return nil, fmt.Errorf("%s: line %d: unknown header field %q", prefix, lineNum, tokens[0])
		}
	}
	return nil, fmt.Errorf("%s: missing DATA header line", prefix)

headerDone:
	if !hasVersion {
		return nil, fmt.Errorf("%s: missing VERSION header", prefix)
	}
	if len(fieldNames) == 0 {
		return nil, fmt.Errorf("%s: missing FIELDS header", prefix)
	}
	if len(fieldSizes) != len(fieldNames) {
		return nil, fmt.Errorf("%s: SIZE count (%d) does not match FIELDS count (%d)", prefix, len(fieldSizes), len(fieldNames))
	}
	if len(fieldTypes) != len(fieldNames) {
		return nil, fmt.Errorf("%s: TYPE count (%d) does not match FIELDS count (%d)", prefix, len(fieldTypes), len(fieldNames))
	}
	if len(fieldCnts) == 0 {
		fieldCnts = make([]int, len(fieldNames))
		for i := range fieldCnts {
			fieldCnts[i] = 1
		}
	} else if len(fieldCnts) != len(fieldNames) {
		return nil, fmt.Errorf("%s: COUNT length (%d) does not match FIELDS count (%d)", prefix, len(fieldCnts), len(fieldNames))
	}

	if hasWidth && hasHeight {
		prod := uint64(hdr.width) * uint64(hdr.height)
		if prod > maxPCDPoints {
			return nil, fmt.Errorf("%s: WIDTH*HEIGHT (%d) exceeds limit %d", prefix, prod, maxPCDPoints)
		}
		if hasPoints {
			if uint64(hdr.points) != prod {
				return nil, fmt.Errorf("%s: POINTS (%d) does not match WIDTH*HEIGHT (%d*%d=%d)", prefix, hdr.points, hdr.width, hdr.height, prod)
			}
		} else {
			hdr.points = int(prod)
			hasPoints = true
		}
	}
	if !hasPoints || hdr.points <= 0 {
		return nil, fmt.Errorf("%s: missing POINTS/WIDTH/HEIGHT count", prefix)
	}

	hdr.fields = make([]pcdField, len(fieldNames))
	byteOff := 0
	tokOff := 0
	for i := range fieldNames {
		if fieldTypes[i] == 'F' && fieldSizes[i] != 4 && fieldSizes[i] != 8 {
			return nil, fmt.Errorf("%s: float field %q has unsupported SIZE %d (want 4 or 8)", prefix, fieldNames[i], fieldSizes[i])
		}
		bw := fieldSizes[i] * fieldCnts[i]
		hdr.fields[i] = pcdField{
			name:      fieldNames[i],
			size:      fieldSizes[i],
			typ:       fieldTypes[i],
			count:     fieldCnts[i],
			byteOff:   byteOff,
			tokenOff:  tokOff,
			byteWidth: bw,
		}
		byteOff += bw
		tokOff += fieldCnts[i]
	}
	hdr.pointStride = byteOff
	hdr.totalTokens = tokOff
	return hdr, nil
}

type pcdLayout struct {
	x, y, z      int
	nx, ny, nz   int
	hasNormals   bool
	rgb          int
	hasRGB       bool
	hasAlpha     bool
	intensity    int
	hasIntensity bool
}

func buildPCDLayout(hdr *pcdHeader, prefix string) (*pcdLayout, error) {
	l := &pcdLayout{
		x: -1, y: -1, z: -1,
		nx: -1, ny: -1, nz: -1,
		rgb: -1, intensity: -1,
	}
	for i, f := range hdr.fields {
		if f.name == "_" {
			continue
		}
		switch strings.ToLower(f.name) {
		case "x":
			if f.count == 1 && l.x < 0 {
				l.x = i
			}
		case "y":
			if f.count == 1 && l.y < 0 {
				l.y = i
			}
		case "z":
			if f.count == 1 && l.z < 0 {
				l.z = i
			}
		case "normal_x":
			if f.count == 1 && l.nx < 0 {
				l.nx = i
			}
		case "normal_y":
			if f.count == 1 && l.ny < 0 {
				l.ny = i
			}
		case "normal_z":
			if f.count == 1 && l.nz < 0 {
				l.nz = i
			}
		case "rgb":
			if f.count == 1 && f.size == 4 && l.rgb < 0 {
				l.rgb, l.hasRGB, l.hasAlpha = i, true, false
			}
		case "rgba":
			if f.count == 1 && f.size == 4 && l.rgb < 0 {
				l.rgb, l.hasRGB, l.hasAlpha = i, true, true
			}
		case "intensity":
			if f.count == 1 && l.intensity < 0 {
				l.intensity, l.hasIntensity = i, true
			}
		}
	}
	if l.x < 0 || l.y < 0 || l.z < 0 {
		return nil, fmt.Errorf("%s: PCD must declare scalar x, y, and z fields", prefix)
	}
	if l.nx >= 0 && l.ny >= 0 && l.nz >= 0 {
		l.hasNormals = true
	}
	return l, nil
}

// unpackPCDColor unpacks a PCL packed 32-bit RGB/RGBA value into normalized
// [0, 1] RGBA floats, intentionally matching ply.go's raw /255 COLOR_0 convention.
func unpackPCDColor(packed uint32, hasAlpha bool) [4]float32 {
	r := float32((packed>>16)&0xff) / 255.0
	g := float32((packed>>8)&0xff) / 255.0
	b := float32(packed&0xff) / 255.0
	a := float32(1)
	if hasAlpha {
		a = float32((packed>>24)&0xff) / 255.0
	}
	return [4]float32{r, g, b, a}
}

func readPCDBinaryFloat(b []byte, f pcdField) float64 {
	switch f.typ {
	case 'F':
		if f.size == 4 {
			return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(b))
	case 'I':
		switch f.size {
		case 1:
			return float64(int8(b[0]))
		case 2:
			return float64(int16(binary.LittleEndian.Uint16(b)))
		case 4:
			return float64(int32(binary.LittleEndian.Uint32(b)))
		case 8:
			return float64(int64(binary.LittleEndian.Uint64(b)))
		}
	case 'U':
		switch f.size {
		case 1:
			return float64(b[0])
		case 2:
			return float64(binary.LittleEndian.Uint16(b))
		case 4:
			return float64(binary.LittleEndian.Uint32(b))
		case 8:
			return float64(binary.LittleEndian.Uint64(b))
		}
	}
	return 0
}

func parsePCDASCIIFloat(tok string, f pcdField) (float64, error) {
	switch f.typ {
	case 'F':
		bits := 64
		if f.size == 4 {
			bits = 32
		}
		v, err := strconv.ParseFloat(tok, bits)
		if err != nil {
			// Handle common ASCII NaN/Inf spellings gracefully (e.g. "nan", "inf").
			low := strings.ToLower(tok)
			if low == "nan" || low == "-nan" || low == "+nan" {
				return math.NaN(), nil
			}
			return 0, err
		}
		return v, nil
	case 'I':
		v, err := strconv.ParseInt(tok, 10, f.size*8)
		if err != nil {
			return 0, err
		}
		return float64(v), nil
	case 'U':
		v, err := strconv.ParseUint(tok, 10, f.size*8)
		if err != nil {
			return 0, err
		}
		return float64(v), nil
	default:
		return 0, fmt.Errorf("unknown PCD field type %q", f.typ)
	}
}

func parsePCDASCIIRGB(tok string, f pcdField) (uint32, error) {
	switch f.typ {
	case 'F':
		low := strings.ToLower(tok)
		if low == "nan" || low == "-nan" || low == "+nan" || low == "inf" || low == "-inf" || low == "+inf" {
			return 0, nil
		}
		v, err := strconv.ParseFloat(tok, 32)
		if err != nil {
			return 0, err
		}
		return math.Float32bits(float32(v)), nil
	case 'U':
		v, err := strconv.ParseUint(tok, 10, 32)
		if err != nil {
			return 0, err
		}
		return uint32(v), nil
	case 'I':
		v, err := strconv.ParseInt(tok, 10, 32)
		if err != nil {
			return 0, err
		}
		return uint32(int32(v)), nil
	default:
		return 0, fmt.Errorf("unsupported rgb field type %q", f.typ)
	}
}

// decompressLZF decodes an LZF-compressed byte stream (used by PCL PCD
// binary_compressed) into an output buffer of exact size expectedLen.
func decompressLZF(in []byte, expectedLen int) ([]byte, error) {
	if expectedLen < 0 || uint64(expectedLen) > maxPCDDecodedBytes {
		return nil, fmt.Errorf("LZF uncompressed size %d exceeds limit %d", expectedLen, maxPCDDecodedBytes)
	}
	out := make([]byte, expectedLen)
	ip := 0
	op := 0
	inLen := len(in)

	for ip < inLen {
		ctrl := int(in[ip])
		ip++
		if ctrl < 32 {
			// Literal run of (ctrl + 1) bytes.
			runLen := ctrl + 1
			if ip+runLen > inLen {
				return nil, errors.New("LZF truncated literal run")
			}
			if op+runLen > expectedLen {
				return nil, errors.New("LZF literal run overflows uncompressed output")
			}
			copy(out[op:op+runLen], in[ip:ip+runLen])
			ip += runLen
			op += runLen
		} else {
			// Back-reference: high 3 bits hold length (7 means read extra byte),
			// low 5 bits + next byte hold distance - 1.
			matchLen := ctrl >> 5
			ref := op - ((ctrl & 0x1f) << 8) - 1
			if matchLen == 7 {
				if ip >= inLen {
					return nil, errors.New("LZF truncated extended match length")
				}
				matchLen += int(in[ip])
				ip++
			}
			if ip >= inLen {
				return nil, errors.New("LZF truncated back-reference offset")
			}
			ref -= int(in[ip])
			ip++
			matchLen += 2
			if ref < 0 {
				return nil, errors.New("LZF back-reference before start of output")
			}
			if op+matchLen > expectedLen {
				return nil, errors.New("LZF back-reference overflows uncompressed output")
			}
			// Copy byte-by-byte to preserve overlapping RLE back-references.
			for range matchLen {
				out[op] = out[ref]
				op++
				ref++
			}
		}
	}
	if op != expectedLen {
		return nil, fmt.Errorf("LZF decoded %d bytes, expected %d", op, expectedLen)
	}
	return out, nil
}

func importPCD(data []byte, path string) (*Document, error) {
	prefix := pcdErrPrefix(path)
	hdr, err := parsePCDHeader(data, path)
	if err != nil {
		return nil, err
	}
	layout, err := buildPCDLayout(hdr, prefix)
	if err != nil {
		return nil, err
	}

	// Pre-validate output memory budget before allocating point arrays.
	bytesPerPoint := uint64(12)
	if layout.hasNormals {
		bytesPerPoint += 12
	}
	if layout.hasRGB {
		bytesPerPoint += 16
	}
	if layout.hasIntensity {
		bytesPerPoint += 4
	}
	if uint64(hdr.points) > maxPCDDecodedBytes/bytesPerPoint {
		return nil, fmt.Errorf("%s: decoded point cloud exceeds %d byte limit", prefix, maxPCDDecodedBytes)
	}

	body := data[hdr.bodyOffset:]
	var (
		positions   [][3]float32
		normals     [][3]float32
		colors      [][4]float32
		intensities []float32
	)
	initBuffers := func(capHint int) {
		positions = make([][3]float32, 0, capHint)
		if layout.hasNormals {
			normals = make([][3]float32, 0, capHint)
		}
		if layout.hasRGB {
			colors = make([][4]float32, 0, capHint)
		}
		if layout.hasIntensity {
			intensities = make([]float32, 0, capHint)
		}
	}

	appendPoint := func(x, y, z float64, nx, ny, nz float64, rgbPacked uint32, intensity float64) {
		fx, fy, fz := float32(x), float32(y), float32(z)
		if !finite32(fx) || !finite32(fy) || !finite32(fz) {
			// Skip NaN/Inf points (standard for organized LiDAR / RGB-D PCD scans).
			return
		}
		positions = append(positions, [3]float32{fx, fy, fz})
		if layout.hasNormals {
			fnx, fny, fnz := float32(nx), float32(ny), float32(nz)
			if !finite32(fnx) || !finite32(fny) || !finite32(fnz) {
				fnx, fny, fnz = 0, 0, 0
			}
			normals = append(normals, [3]float32{fnx, fny, fnz})
		}
		if layout.hasRGB {
			colors = append(colors, unpackPCDColor(rgbPacked, layout.hasAlpha))
		}
		if layout.hasIntensity {
			fi := float32(intensity)
			if !finite32(fi) {
				fi = 0
			}
			intensities = append(intensities, fi)
		}
	}

	switch hdr.encoding {
	case pcdEncodingASCII:
		// Cap initial capacity from available body bytes so a truncated header
		// claiming millions of points cannot pre-allocate tens of megabytes.
		initCap := min(hdr.points, max(1, len(body)/6))
		initCap = min(initCap, 4096)
		initBuffers(initCap)

		scanner := newPLYLineScanner(body, hdr.headerLine)
		fxF, fyF, fzF := hdr.fields[layout.x], hdr.fields[layout.y], hdr.fields[layout.z]
		for pi := range hdr.points {
			fields, lineNum, ok := scanner.next()
			if !ok {
				return nil, fmt.Errorf("%s: unexpected EOF reading point %d of %d", prefix, pi, hdr.points)
			}
			if len(fields) != hdr.totalTokens {
				return nil, fmt.Errorf("%s: line %d: point %d has %d values, expected %d", prefix, lineNum, pi, len(fields), hdr.totalTokens)
			}
			x, err := parsePCDASCIIFloat(fields[fxF.tokenOff], fxF)
			if err != nil {
				return nil, fmt.Errorf("%s: line %d: point %d x: %w", prefix, lineNum, pi, err)
			}
			y, err := parsePCDASCIIFloat(fields[fyF.tokenOff], fyF)
			if err != nil {
				return nil, fmt.Errorf("%s: line %d: point %d y: %w", prefix, lineNum, pi, err)
			}
			z, err := parsePCDASCIIFloat(fields[fzF.tokenOff], fzF)
			if err != nil {
				return nil, fmt.Errorf("%s: line %d: point %d z: %w", prefix, lineNum, pi, err)
			}
			// Check XYZ finiteness before parsing optional attributes so organized
			// scans with "nan nan nan -nan" rows skip invalid pixels cleanly.
			if !finite32(float32(x)) || !finite32(float32(y)) || !finite32(float32(z)) {
				continue
			}
			var nx, ny, nz, intens float64
			var rgbPacked uint32
			if layout.hasNormals {
				fnxF, fnyF, fnzF := hdr.fields[layout.nx], hdr.fields[layout.ny], hdr.fields[layout.nz]
				if nx, err = parsePCDASCIIFloat(fields[fnxF.tokenOff], fnxF); err != nil {
					return nil, fmt.Errorf("%s: line %d: point %d normal_x: %w", prefix, lineNum, pi, err)
				}
				if ny, err = parsePCDASCIIFloat(fields[fnyF.tokenOff], fnyF); err != nil {
					return nil, fmt.Errorf("%s: line %d: point %d normal_y: %w", prefix, lineNum, pi, err)
				}
				if nz, err = parsePCDASCIIFloat(fields[fnzF.tokenOff], fnzF); err != nil {
					return nil, fmt.Errorf("%s: line %d: point %d normal_z: %w", prefix, lineNum, pi, err)
				}
			}
			if layout.hasRGB {
				rgbF := hdr.fields[layout.rgb]
				if rgbPacked, err = parsePCDASCIIRGB(fields[rgbF.tokenOff], rgbF); err != nil {
					return nil, fmt.Errorf("%s: line %d: point %d %s: %w", prefix, lineNum, pi, rgbF.name, err)
				}
			}
			if layout.hasIntensity {
				intF := hdr.fields[layout.intensity]
				if intens, err = parsePCDASCIIFloat(fields[intF.tokenOff], intF); err != nil {
					return nil, fmt.Errorf("%s: line %d: point %d intensity: %w", prefix, lineNum, pi, err)
				}
			}
			appendPoint(x, y, z, nx, ny, nz, rgbPacked, intens)
		}

	case pcdEncodingBinary:
		needBytes := uint64(hdr.points) * uint64(hdr.pointStride)
		if hdr.pointStride <= 0 || needBytes/uint64(hdr.pointStride) != uint64(hdr.points) || needBytes > uint64(len(body)) {
			return nil, fmt.Errorf("%s: truncated binary body: need %d bytes, got %d", prefix, needBytes, len(body))
		}
		initBuffers(hdr.points)
		fxF, fyF, fzF := hdr.fields[layout.x], hdr.fields[layout.y], hdr.fields[layout.z]
		for pi := range hdr.points {
			rec := body[pi*hdr.pointStride : (pi+1)*hdr.pointStride]
			x := readPCDBinaryFloat(rec[fxF.byteOff:fxF.byteOff+fxF.size], fxF)
			y := readPCDBinaryFloat(rec[fyF.byteOff:fyF.byteOff+fyF.size], fyF)
			z := readPCDBinaryFloat(rec[fzF.byteOff:fzF.byteOff+fzF.size], fzF)
			var nx, ny, nz, intens float64
			var rgbPacked uint32
			if layout.hasNormals {
				fnxF, fnyF, fnzF := hdr.fields[layout.nx], hdr.fields[layout.ny], hdr.fields[layout.nz]
				nx = readPCDBinaryFloat(rec[fnxF.byteOff:fnxF.byteOff+fnxF.size], fnxF)
				ny = readPCDBinaryFloat(rec[fnyF.byteOff:fnyF.byteOff+fnyF.size], fnyF)
				nz = readPCDBinaryFloat(rec[fnzF.byteOff:fnzF.byteOff+fnzF.size], fnzF)
			}
			if layout.hasRGB {
				rgbF := hdr.fields[layout.rgb]
				rgbPacked = binary.LittleEndian.Uint32(rec[rgbF.byteOff : rgbF.byteOff+4])
			}
			if layout.hasIntensity {
				intF := hdr.fields[layout.intensity]
				intens = readPCDBinaryFloat(rec[intF.byteOff:intF.byteOff+intF.size], intF)
			}
			appendPoint(x, y, z, nx, ny, nz, rgbPacked, intens)
		}

	case pcdEncodingBinaryCompressed:
		if len(body) < 8 {
			return nil, fmt.Errorf("%s: truncated binary_compressed header", prefix)
		}
		compSize := binary.LittleEndian.Uint32(body[0:4])
		uncompSize := binary.LittleEndian.Uint32(body[4:8])
		if uint64(compSize) > uint64(len(body)-8) {
			return nil, fmt.Errorf("%s: binary_compressed size %d exceeds remaining %d bytes", prefix, compSize, len(body)-8)
		}
		// Per PCL specification, binary_compressed omits "_" padding fields in
		// its column-major (SoA) stream. Accept non-padding stride first, with
		// a fallback to full pointStride if a writer kept "_" columns.
		compStride := 0
		for _, f := range hdr.fields {
			if f.name != "_" {
				compStride += f.byteWidth
			}
		}
		if compStride <= 0 || hdr.pointStride <= 0 {
			return nil, fmt.Errorf("%s: invalid binary_compressed stride", prefix)
		}
		expectedComp := uint64(hdr.points) * uint64(compStride)
		if expectedComp/uint64(compStride) != uint64(hdr.points) {
			return nil, fmt.Errorf("%s: binary_compressed size overflow", prefix)
		}
		expectedFull := uint64(hdr.points) * uint64(hdr.pointStride)
		if expectedFull/uint64(hdr.pointStride) != uint64(hdr.points) {
			return nil, fmt.Errorf("%s: binary_compressed size overflow", prefix)
		}
		skipPadding := true
		var expectedUncomp uint64
		switch {
		case uint64(uncompSize) == expectedComp:
			expectedUncomp = expectedComp
			skipPadding = true
		case compStride != hdr.pointStride && uint64(uncompSize) == expectedFull:
			expectedUncomp = expectedFull
			skipPadding = false
		default:
			return nil, fmt.Errorf("%s: binary_compressed uncompressed size %d does not match expected %d", prefix, uncompSize, expectedComp)
		}
		if expectedUncomp > maxPCDDecodedBytes {
			return nil, fmt.Errorf("%s: binary_compressed uncompressed size %d exceeds %d byte limit", prefix, expectedUncomp, maxPCDDecodedBytes)
		}
		raw, err := decompressLZF(body[8:8+compSize], int(uncompSize))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		initBuffers(hdr.points)

		// PCL binary_compressed uses column-major (SoA) layout: all point
		// values for each non-padding field in header order.
		colOff := make([]int, len(hdr.fields))
		cur := 0
		for fi, f := range hdr.fields {
			if skipPadding && f.name == "_" {
				colOff[fi] = -1
				continue
			}
			colOff[fi] = cur
			cur += hdr.points * f.byteWidth
		}
		fxF, fyF, fzF := hdr.fields[layout.x], hdr.fields[layout.y], hdr.fields[layout.z]
		for pi := range hdr.points {
			xOff := colOff[layout.x] + pi*fxF.byteWidth
			yOff := colOff[layout.y] + pi*fyF.byteWidth
			zOff := colOff[layout.z] + pi*fzF.byteWidth
			x := readPCDBinaryFloat(raw[xOff:xOff+fxF.size], fxF)
			y := readPCDBinaryFloat(raw[yOff:yOff+fyF.size], fyF)
			z := readPCDBinaryFloat(raw[zOff:zOff+fzF.size], fzF)
			var nx, ny, nz, intens float64
			var rgbPacked uint32
			if layout.hasNormals {
				fnxF, fnyF, fnzF := hdr.fields[layout.nx], hdr.fields[layout.ny], hdr.fields[layout.nz]
				nxOff := colOff[layout.nx] + pi*fnxF.byteWidth
				nyOff := colOff[layout.ny] + pi*fnyF.byteWidth
				nzOff := colOff[layout.nz] + pi*fnzF.byteWidth
				nx = readPCDBinaryFloat(raw[nxOff:nxOff+fnxF.size], fnxF)
				ny = readPCDBinaryFloat(raw[nyOff:nyOff+fnyF.size], fnyF)
				nz = readPCDBinaryFloat(raw[nzOff:nzOff+fnzF.size], fnzF)
			}
			if layout.hasRGB {
				rgbOff := colOff[layout.rgb] + pi*hdr.fields[layout.rgb].byteWidth
				rgbPacked = binary.LittleEndian.Uint32(raw[rgbOff : rgbOff+4])
			}
			if layout.hasIntensity {
				intF := hdr.fields[layout.intensity]
				iOff := colOff[layout.intensity] + pi*intF.byteWidth
				intens = readPCDBinaryFloat(raw[iOff:iOff+intF.size], intF)
			}
			appendPoint(x, y, z, nx, ny, nz, rgbPacked, intens)
		}
	}

	if len(positions) == 0 {
		return nil, fmt.Errorf("%s: PCD contains no finite points", prefix)
	}

	meshName := "pcd"
	if path != "" {
		base := strings.TrimSuffix(pathpkg.Base(path), pathpkg.Ext(path))
		if base != "" {
			meshName = base
		}
	}

	var bin []byte
	views := []map[string]any{}
	addView := func(chunk []byte, target int) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		v := map[string]any{"buffer": 0, "byteOffset": len(bin), "byteLength": len(chunk)}
		if target != 0 {
			v["target"] = target
		}
		bin = append(bin, chunk...)
		views = append(views, v)
		return len(views) - 1
	}
	accessors := []map[string]any{}
	addAccessor := func(chunk []byte, count int, typ string, component, target int) int {
		accessors = append(accessors, map[string]any{
			"bufferView":    addView(chunk, target),
			"componentType": component,
			"count":         count,
			"type":          typ,
		})
		return len(accessors) - 1
	}

	const arrayBuffer, floatComp = 34962, 5126
	posBytes := make([]byte, 0, len(positions)*12)
	lo, hi := positions[0], positions[0]
	for _, p := range positions {
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], p[k]), max(hi[k], p[k])
			posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(p[k]))
		}
	}
	posAcc := addAccessor(posBytes, len(positions), "VEC3", floatComp, arrayBuffer)
	accessors[posAcc]["min"] = lo[:]
	accessors[posAcc]["max"] = hi[:]

	attrs := map[string]any{"POSITION": posAcc}
	if len(normals) > 0 {
		nBytes := make([]byte, 0, len(normals)*12)
		for _, n := range normals {
			for k := range 3 {
				nBytes = binary.LittleEndian.AppendUint32(nBytes, math.Float32bits(n[k]))
			}
		}
		attrs["NORMAL"] = addAccessor(nBytes, len(normals), "VEC3", floatComp, arrayBuffer)
	}
	if len(colors) > 0 {
		cBytes := make([]byte, 0, len(colors)*16)
		for _, c := range colors {
			for k := range 4 {
				cBytes = binary.LittleEndian.AppendUint32(cBytes, math.Float32bits(c[k]))
			}
		}
		attrs["COLOR_0"] = addAccessor(cBytes, len(colors), "VEC4", floatComp, arrayBuffer)
	}
	if len(intensities) > 0 {
		iBytes := make([]byte, 0, len(intensities)*4)
		for _, v := range intensities {
			iBytes = binary.LittleEndian.AppendUint32(iBytes, math.Float32bits(v))
		}
		attrs["_intensity"] = addAccessor(iBytes, len(intensities), "SCALAR", floatComp, arrayBuffer)
	}

	root := map[string]any{
		"asset":       map[string]any{"version": "2.0", "generator": "nsgo-dev/game PCD importer"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"name": meshName, "mesh": 0}},
		"meshes":      []any{map[string]any{"name": meshName, "primitives": []any{map[string]any{"attributes": attrs, "mode": int(ModePoints)}}}},
		"accessors":   accessors,
		"bufferViews": views,
		"buffers":     []any{map[string]any{"byteLength": len(bin)}},
		"extras": map[string]any{
			"pcd": map[string]any{
				"viewpoint": hdr.viewpoint[:],
			},
		},
	}
	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	glb := packGLB(jsonBytes, bin)
	doc, err := Load(glb, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	return doc, nil
}
