package gltf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// --- OpenUSD Binary Crate (.usdc, "PXR-USDC") Parser ---

const (
	crateMagic         = "PXR-USDC"
	crateHeaderBytes   = 88
	crateMaxSections   = 64
	crateMaxTokens     = 2_000_000
	crateMaxFields     = 4_000_000
	crateMaxFieldSets  = 8_000_000
	crateMaxPaths      = 2_000_000
	crateMaxSpecs      = 2_000_000
	crateMinCompArray  = 16
	crateMaxUnpackNest = 16

	crateValueIsArrayBit      uint64 = 1 << 63
	crateValueIsInlinedBit    uint64 = 1 << 62
	crateValueIsCompressedBit uint64 = 1 << 61
	crateValueIsArrayEditBit  uint64 = 1 << 60
	crateValuePayloadMask     uint64 = (1 << 48) - 1
)

// OpenUSD crateDataTypes.h TypeEnum values.
const (
	crateTypeInvalid        uint8 = 0
	crateTypeBool           uint8 = 1
	crateTypeUChar          uint8 = 2
	crateTypeInt            uint8 = 3
	crateTypeUInt           uint8 = 4
	crateTypeInt64          uint8 = 5
	crateTypeUInt64         uint8 = 6
	crateTypeHalf           uint8 = 7
	crateTypeFloat          uint8 = 8
	crateTypeDouble         uint8 = 9
	crateTypeString         uint8 = 10
	crateTypeToken          uint8 = 11
	crateTypeAssetPath      uint8 = 12
	crateTypeMatrix2d       uint8 = 13
	crateTypeMatrix3d       uint8 = 14
	crateTypeMatrix4d       uint8 = 15
	crateTypeQuatd          uint8 = 16
	crateTypeQuatf          uint8 = 17
	crateTypeQuath          uint8 = 18
	crateTypeVec2d          uint8 = 19
	crateTypeVec2f          uint8 = 20
	crateTypeVec2h          uint8 = 21
	crateTypeVec2i          uint8 = 22
	crateTypeVec3d          uint8 = 23
	crateTypeVec3f          uint8 = 24
	crateTypeVec3h          uint8 = 25
	crateTypeVec3i          uint8 = 26
	crateTypeVec4d          uint8 = 27
	crateTypeVec4f          uint8 = 28
	crateTypeVec4h          uint8 = 29
	crateTypeVec4i          uint8 = 30
	crateTypeDictionary     uint8 = 31
	crateTypeTokenListOp    uint8 = 32
	crateTypeStringListOp   uint8 = 33
	crateTypePathListOp     uint8 = 34
	crateTypeRefListOp      uint8 = 35
	crateTypeIntListOp      uint8 = 36
	crateTypeInt64ListOp    uint8 = 37
	crateTypeUIntListOp     uint8 = 38
	crateTypeUInt64ListOp   uint8 = 39
	crateTypePathVector     uint8 = 40
	crateTypeTokenVector    uint8 = 41
	crateTypeSpecifier      uint8 = 42
	crateTypePermission     uint8 = 43
	crateTypeVariability    uint8 = 44
	crateTypeVariantSelMap  uint8 = 45
	crateTypeTimeSamples    uint8 = 46
	crateTypePayload        uint8 = 47
	crateTypeDoubleVector   uint8 = 48
	crateTypeLayerOffsetVec uint8 = 49
	crateTypeStringVector   uint8 = 50
	crateTypeValueBlock     uint8 = 51
	crateTypeValue          uint8 = 52
	crateTypeUnregValue     uint8 = 53
	crateTypeUnregListOp    uint8 = 54
	crateTypePayloadListOp  uint8 = 55
	crateTypeTimeCode       uint8 = 56
)

// OpenUSD SdfSpecType enum values.
const (
	sdfSpecAttribute    uint32 = 1
	sdfSpecPrim         uint32 = 6
	sdfSpecPseudoRoot   uint32 = 7
	sdfSpecRelationship uint32 = 8
)

type crateVersion struct {
	major, minor, patch uint8
}

func (v crateVersion) lessThan(major, minor, patch uint8) bool {
	if v.major != major {
		return v.major < major
	}
	if v.minor != minor {
		return v.minor < minor
	}
	return v.patch < patch
}

type crateSection struct {
	name  string
	start uint64
	size  uint64
}

type crateField struct {
	tokenIdx uint32
	rep      uint64
}

type crateSpec struct {
	pathIdx     uint32
	fieldSetIdx uint32
	specType    uint32
}

type crateReader struct {
	data       []byte
	ver        crateVersion
	sections   map[string]crateSection
	tokens     []string
	strings    []uint32
	fields     []crateField
	fieldSets  []uint32
	paths      []string
	specs      []crateSpec
	arrayElems int
}

// --- Pure-Go LZ4 Block & OpenUSD TfFastCompression / Usd_IntegerCompression ---

// lz4DecompressBlock decompresses a raw LZ4 block into dst (appending to it),
// stopping with an error if output exceeds maxOut or input is malformed.
func lz4DecompressBlock(src []byte, dst []byte, maxOut uint64) ([]byte, error) {
	in := 0
	n := len(src)
	for in < n {
		token := src[in]
		in++

		litLen := uint64(token >> 4)
		if litLen == 15 {
			for {
				if in >= n {
					return nil, errors.New("truncated LZ4 literal length")
				}
				b := src[in]
				in++
				litLen += uint64(b)
				if litLen > maxOut {
					return nil, errors.New("LZ4 literal length exceeds output limit")
				}
				if b != 255 {
					break
				}
			}
		}
		if litLen > uint64(n-in) {
			return nil, errors.New("truncated LZ4 literal payload")
		}
		if uint64(len(dst))+litLen > maxOut {
			return nil, errors.New("LZ4 output exceeds uncompressed size limit")
		}
		dst = append(dst, src[in:in+int(litLen)]...)
		in += int(litLen)
		if in == n {
			break
		}

		if n-in < 2 {
			return nil, errors.New("truncated LZ4 match offset")
		}
		offset := int(binary.LittleEndian.Uint16(src[in : in+2]))
		in += 2
		if offset == 0 || offset > len(dst) {
			return nil, fmt.Errorf("invalid LZ4 match offset %d (output len %d)", offset, len(dst))
		}

		matchLen := uint64(token&0x0F) + 4
		if (token & 0x0F) == 15 {
			for {
				if in >= n {
					return nil, errors.New("truncated LZ4 match length")
				}
				b := src[in]
				in++
				matchLen += uint64(b)
				if matchLen > maxOut {
					return nil, errors.New("LZ4 match length exceeds output limit")
				}
				if b != 255 {
					break
				}
			}
		}
		if uint64(len(dst))+matchLen > maxOut {
			return nil, errors.New("LZ4 match output exceeds uncompressed size limit")
		}
		// Copy byte-by-byte to handle overlapping run-length matches (offset < matchLen).
		start := len(dst) - offset
		for i := range int(matchLen) {
			dst = append(dst, dst[start+i])
		}
	}
	return dst, nil
}

// decompressFastLZ4 decodes an OpenUSD TfFastCompression framed LZ4 buffer.
func decompressFastLZ4(src []byte, maxOut uint64) ([]byte, error) {
	if maxOut > maxUSDEntryBytes {
		return nil, fmt.Errorf("LZ4 uncompressed size %d exceeds %d byte limit", maxOut, maxUSDEntryBytes)
	}
	if len(src) == 0 {
		if maxOut == 0 {
			return nil, nil
		}
		return nil, errors.New("empty TfFastCompression buffer")
	}
	numChunks := int(src[0])
	rest := src[1:]
	out := make([]byte, 0, min(maxOut, uint64(len(src))*4+64))
	if numChunks == 0 {
		return lz4DecompressBlock(rest, out, maxOut)
	}
	for c := range numChunks {
		if len(rest) < 4 {
			return nil, fmt.Errorf("truncated TfFastCompression chunk %d header", c)
		}
		chunkSz := int32(binary.LittleEndian.Uint32(rest[:4]))
		rest = rest[4:]
		if chunkSz < 0 || int(chunkSz) > len(rest) {
			return nil, fmt.Errorf("invalid TfFastCompression chunk %d size %d", c, chunkSz)
		}
		var err error
		out, err = lz4DecompressBlock(rest[:chunkSz], out, maxOut)
		if err != nil {
			return nil, fmt.Errorf("decompress LZ4 chunk %d: %w", c, err)
		}
		rest = rest[chunkSz:]
	}
	return out, nil
}

// decodeCrateInts32 decodes OpenUSD Sdf_IntegerCompression 32-bit delta-coded ints.
func decodeCrateInts32(compressed []byte, numInts uint64) ([]int32, error) {
	if numInts == 0 {
		return nil, nil
	}
	if numInts > maxUSDArrayElems {
		return nil, fmt.Errorf("compressed int32 array length %d exceeds limit %d", numInts, maxUSDArrayElems)
	}
	numCodesBytes := (numInts*2 + 7) / 8
	maxEnc := 4 + numCodesBytes + numInts*4
	maxOut := min(maxEnc, uint64(maxUSDEntryBytes))
	raw, err := decompressFastLZ4(compressed, maxOut)
	if err != nil {
		return nil, fmt.Errorf("decompress int32 stream: %w", err)
	}
	if uint64(len(raw)) < 4+numCodesBytes {
		return nil, errors.New("truncated decoded int32 header")
	}
	commonVal := int32(binary.LittleEndian.Uint32(raw[:4]))
	codes := raw[4 : 4+numCodesBytes]
	vints := raw[4+numCodesBytes:]
	vpos := 0

	out := make([]int32, numInts)
	var prev int32
	for i := range numInts {
		code := (codes[i/4] >> ((i % 4) * 2)) & 3
		var delta int32
		switch code {
		case 0:
			delta = commonVal
		case 1:
			if vpos+1 > len(vints) {
				return nil, errors.New("truncated int32 small delta")
			}
			delta = int32(int8(vints[vpos]))
			vpos++
		case 2:
			if vpos+2 > len(vints) {
				return nil, errors.New("truncated int32 medium delta")
			}
			delta = int32(int16(binary.LittleEndian.Uint16(vints[vpos : vpos+2])))
			vpos += 2
		case 3:
			if vpos+4 > len(vints) {
				return nil, errors.New("truncated int32 large delta")
			}
			delta = int32(binary.LittleEndian.Uint32(vints[vpos : vpos+4]))
			vpos += 4
		}
		prev += delta
		out[i] = prev
	}
	return out, nil
}

// decodeCrateInts64 decodes OpenUSD Sdf_IntegerCompression64 64-bit delta-coded ints.
func decodeCrateInts64(compressed []byte, numInts uint64) ([]int64, error) {
	if numInts == 0 {
		return nil, nil
	}
	if numInts > maxUSDArrayElems {
		return nil, fmt.Errorf("compressed int64 array length %d exceeds limit %d", numInts, maxUSDArrayElems)
	}
	numCodesBytes := (numInts*2 + 7) / 8
	maxEnc := 8 + numCodesBytes + numInts*8
	maxOut := min(maxEnc, uint64(maxUSDEntryBytes))
	raw, err := decompressFastLZ4(compressed, maxOut)
	if err != nil {
		return nil, fmt.Errorf("decompress int64 stream: %w", err)
	}
	if uint64(len(raw)) < 8+numCodesBytes {
		return nil, errors.New("truncated decoded int64 header")
	}
	commonVal := int64(binary.LittleEndian.Uint64(raw[:8]))
	codes := raw[8 : 8+numCodesBytes]
	vints := raw[8+numCodesBytes:]
	vpos := 0

	out := make([]int64, numInts)
	var prev int64
	for i := range numInts {
		code := (codes[i/4] >> ((i % 4) * 2)) & 3
		var delta int64
		switch code {
		case 0:
			delta = commonVal
		case 1:
			if vpos+2 > len(vints) {
				return nil, errors.New("truncated int64 small delta")
			}
			delta = int64(int16(binary.LittleEndian.Uint16(vints[vpos : vpos+2])))
			vpos += 2
		case 2:
			if vpos+4 > len(vints) {
				return nil, errors.New("truncated int64 medium delta")
			}
			delta = int64(int32(binary.LittleEndian.Uint32(vints[vpos : vpos+4])))
			vpos += 4
		case 3:
			if vpos+8 > len(vints) {
				return nil, errors.New("truncated int64 large delta")
			}
			delta = int64(binary.LittleEndian.Uint64(vints[vpos : vpos+8]))
			vpos += 8
		}
		prev += delta
		out[i] = prev
	}
	return out, nil
}

// halfToFloat64 decodes an IEEE 754 binary16 half-precision float to float64.
func halfToFloat64(h uint16) float64 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1F
	frac := uint32(h) & 0x3FF
	var bits uint32
	switch exp {
	case 0:
		if frac == 0 {
			bits = sign << 31
		} else {
			// Subnormal half -> normalized float32
			exp32 := uint32(127 - 14)
			for (frac & 0x400) == 0 {
				frac <<= 1
				exp32--
			}
			frac &= 0x3FF
			bits = (sign << 31) | (exp32 << 23) | (frac << 13)
		}
	case 31:
		bits = (sign << 31) | (0xFF << 23) | (frac << 13)
	default:
		bits = (sign << 31) | ((exp + 127 - 15) << 23) | (frac << 13)
	}
	return float64(math.Float32frombits(bits))
}

// --- Crate Stream Helpers ---

type byteCursor struct {
	data []byte
	pos  uint64
}

func (c *byteCursor) remaining() uint64 {
	if c.pos >= uint64(len(c.data)) {
		return 0
	}
	return uint64(len(c.data)) - c.pos
}

func (c *byteCursor) readBytes(n uint64) ([]byte, error) {
	if n > c.remaining() {
		return nil, fmt.Errorf("unexpected EOF in USDC (need %d bytes at offset %d)", n, c.pos)
	}
	s := c.data[c.pos : c.pos+n]
	c.pos += n
	return s, nil
}

func (c *byteCursor) readU8() (uint8, error) {
	b, err := c.readBytes(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (c *byteCursor) readU16() (uint16, error) {
	b, err := c.readBytes(2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

func (c *byteCursor) readU32() (uint32, error) {
	b, err := c.readBytes(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (c *byteCursor) readU64() (uint64, error) {
	b, err := c.readBytes(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (c *byteCursor) readI64() (int64, error) {
	u, err := c.readU64()
	return int64(u), err
}

func (c *byteCursor) readF32() (float32, error) {
	u, err := c.readU32()
	return math.Float32frombits(u), err
}

func (c *byteCursor) readF64() (float64, error) {
	u, err := c.readU64()
	return math.Float64frombits(u), err
}

func (c *byteCursor) readCompressedInts32(numInts uint64) ([]int32, error) {
	compSize, err := c.readU64()
	if err != nil {
		return nil, err
	}
	if compSize > maxUSDEntryBytes {
		return nil, fmt.Errorf("compressed int32 block size %d exceeds limit", compSize)
	}
	comp, err := c.readBytes(compSize)
	if err != nil {
		return nil, err
	}
	return decodeCrateInts32(comp, numInts)
}

func (c *byteCursor) readCompressedUints32(numInts uint64) ([]uint32, error) {
	signed, err := c.readCompressedInts32(numInts)
	if err != nil {
		return nil, err
	}
	out := make([]uint32, len(signed))
	for i, v := range signed {
		out[i] = uint32(v)
	}
	return out, nil
}

func (c *byteCursor) readCompressedInts64(numInts uint64) ([]int64, error) {
	compSize, err := c.readU64()
	if err != nil {
		return nil, err
	}
	if compSize > maxUSDEntryBytes {
		return nil, fmt.Errorf("compressed int64 block size %d exceeds limit", compSize)
	}
	comp, err := c.readBytes(compSize)
	if err != nil {
		return nil, err
	}
	return decodeCrateInts64(comp, numInts)
}

// --- Crate Parser Entry Point ---

func parseUSDC(data []byte) (*usdLayer, error) {
	if len(data) < crateHeaderBytes {
		return nil, errors.New("truncated USDC bootstrap header")
	}
	if string(data[:8]) != crateMagic {
		return nil, errors.New("invalid USDC magic (expected PXR-USDC)")
	}
	ver := crateVersion{major: data[8], minor: data[9], patch: data[10]}
	if ver.major != 0 || ver.minor > 20 {
		return nil, fmt.Errorf("unsupported USDC crate version %d.%d.%d", ver.major, ver.minor, ver.patch)
	}
	tocOffset := int64(binary.LittleEndian.Uint64(data[16:24]))
	if tocOffset < crateHeaderBytes || uint64(tocOffset) >= uint64(len(data)) {
		return nil, fmt.Errorf("invalid USDC TOC offset %d", tocOffset)
	}

	cr := &crateReader{
		data:     data,
		ver:      ver,
		sections: map[string]crateSection{},
	}

	if err := cr.readTOC(uint64(tocOffset)); err != nil {
		return nil, err
	}
	if err := cr.readTokens(); err != nil {
		return nil, err
	}
	if err := cr.readStrings(); err != nil {
		return nil, err
	}
	if err := cr.readFields(); err != nil {
		return nil, err
	}
	if err := cr.readFieldSets(); err != nil {
		return nil, err
	}
	if err := cr.readPaths(); err != nil {
		return nil, err
	}
	if err := cr.readSpecs(); err != nil {
		return nil, err
	}

	return cr.buildLayer()
}

func (cr *crateReader) readTOC(tocOffset uint64) error {
	cur := byteCursor{data: cr.data, pos: tocOffset}
	numSec, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC TOC count: %w", err)
	}
	if numSec > crateMaxSections {
		return fmt.Errorf("USDC TOC section count %d exceeds limit %d", numSec, crateMaxSections)
	}
	for range numSec {
		nameBytes, err := cur.readBytes(16)
		if err != nil {
			return fmt.Errorf("read USDC TOC section name: %w", err)
		}
		start, err := cur.readI64()
		if err != nil {
			return fmt.Errorf("read USDC TOC section start: %w", err)
		}
		size, err := cur.readI64()
		if err != nil {
			return fmt.Errorf("read USDC TOC section size: %w", err)
		}
		if start < 0 || size < 0 || uint64(start) > uint64(len(cr.data)) || uint64(size) > uint64(len(cr.data))-uint64(start) {
			return fmt.Errorf("USDC section out of file bounds (start=%d size=%d)", start, size)
		}
		end := bytes.IndexByte(nameBytes, 0)
		if end < 0 {
			end = len(nameBytes)
		}
		name := string(nameBytes[:end])
		cr.sections[name] = crateSection{name: name, start: uint64(start), size: uint64(size)}
	}
	return nil
}

func (cr *crateReader) sectionCursor(name string) (byteCursor, bool) {
	sec, ok := cr.sections[name]
	if !ok {
		return byteCursor{}, false
	}
	return byteCursor{data: cr.data[:sec.start+sec.size], pos: sec.start}, true
}

func (cr *crateReader) readTokens() error {
	cur, ok := cr.sectionCursor("TOKENS")
	if !ok {
		return nil
	}
	numTokens, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC TOKENS count: %w", err)
	}
	if numTokens > crateMaxTokens {
		return fmt.Errorf("USDC token count %d exceeds limit %d", numTokens, crateMaxTokens)
	}
	var raw []byte
	if cr.ver.lessThan(0, 4, 0) {
		numBytes, err := cur.readU64()
		if err != nil {
			return err
		}
		if numBytes > maxUSDEntryBytes {
			return fmt.Errorf("USDC TOKENS size %d exceeds limit", numBytes)
		}
		raw, err = cur.readBytes(numBytes)
		if err != nil {
			return err
		}
	} else {
		uncompSz, err := cur.readU64()
		if err != nil {
			return err
		}
		compSz, err := cur.readU64()
		if err != nil {
			return err
		}
		if uncompSz > maxUSDEntryBytes || compSz > maxUSDEntryBytes {
			return fmt.Errorf("USDC TOKENS size exceeds limit")
		}
		comp, err := cur.readBytes(compSz)
		if err != nil {
			return err
		}
		raw, err = decompressFastLZ4(comp, uncompSz)
		if err != nil {
			return fmt.Errorf("decompress USDC TOKENS: %w", err)
		}
		if uint64(len(raw)) != uncompSz {
			return fmt.Errorf("USDC TOKENS decompressed to %d bytes, expected %d", len(raw), uncompSz)
		}
	}
	if numTokens > uint64(len(raw)) {
		return errors.New("truncated USDC TOKENS string buffer")
	}
	tokens := make([]string, 0, numTokens)
	pos := 0
	for range numTokens {
		if pos >= len(raw) {
			return errors.New("truncated USDC TOKENS string buffer")
		}
		nul := bytes.IndexByte(raw[pos:], 0)
		if nul < 0 {
			return errors.New("unterminated string in USDC TOKENS")
		}
		tokens = append(tokens, string(raw[pos:pos+nul]))
		pos += nul + 1
	}
	cr.tokens = tokens
	return nil
}

func (cr *crateReader) readStrings() error {
	cur, ok := cr.sectionCursor("STRINGS")
	if !ok {
		return nil
	}
	numStrings, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC STRINGS count: %w", err)
	}
	if numStrings > crateMaxTokens {
		return fmt.Errorf("USDC STRINGS count %d exceeds limit", numStrings)
	}
	if numStrings > cur.remaining()/4 {
		return errors.New("truncated USDC STRINGS section")
	}
	out := make([]uint32, numStrings)
	for i := range numStrings {
		ti, err := cur.readU32()
		if err != nil {
			return err
		}
		if uint64(ti) >= uint64(len(cr.tokens)) {
			return fmt.Errorf("USDC STRINGS[%d] token index %d out of range", i, ti)
		}
		out[i] = ti
	}
	cr.strings = out
	return nil
}

func (cr *crateReader) readFields() error {
	cur, ok := cr.sectionCursor("FIELDS")
	if !ok {
		return nil
	}
	numFields, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC FIELDS count: %w", err)
	}
	if numFields > crateMaxFields {
		return fmt.Errorf("USDC FIELDS count %d exceeds limit", numFields)
	}
	var fields []crateField
	if cr.ver.lessThan(0, 4, 0) {
		if numFields > cur.remaining()/16 {
			return errors.New("truncated USDC FIELDS section")
		}
		fields = make([]crateField, numFields)
		for i := range numFields {
			if _, err := cur.readU32(); err != nil { // padding
				return err
			}
			ti, err := cur.readU32()
			if err != nil {
				return err
			}
			rep, err := cur.readU64()
			if err != nil {
				return err
			}
			if uint64(ti) >= uint64(len(cr.tokens)) {
				return fmt.Errorf("USDC field %d token index %d out of range", i, ti)
			}
			fields[i] = crateField{tokenIdx: ti, rep: rep}
		}
	} else {
		tokenIdxs, err := cur.readCompressedUints32(numFields)
		if err != nil {
			return fmt.Errorf("read USDC FIELDS token indices: %w", err)
		}
		repsCompSz, err := cur.readU64()
		if err != nil {
			return fmt.Errorf("read USDC FIELDS reps size: %w", err)
		}
		if repsCompSz > maxUSDEntryBytes {
			return errors.New("USDC FIELDS reps block exceeds limit")
		}
		repsComp, err := cur.readBytes(repsCompSz)
		if err != nil {
			return err
		}
		repsBytes, err := decompressFastLZ4(repsComp, numFields*8)
		if err != nil {
			return fmt.Errorf("decompress USDC FIELDS reps: %w", err)
		}
		if uint64(len(repsBytes)) != numFields*8 {
			return fmt.Errorf("USDC FIELDS reps length mismatch (%d != %d)", len(repsBytes), numFields*8)
		}
		fields = make([]crateField, numFields)
		for i := range numFields {
			if uint64(tokenIdxs[i]) >= uint64(len(cr.tokens)) {
				return fmt.Errorf("USDC field %d token index %d out of range", i, tokenIdxs[i])
			}
			fields[i] = crateField{
				tokenIdx: tokenIdxs[i],
				rep:      binary.LittleEndian.Uint64(repsBytes[i*8 : i*8+8]),
			}
		}
	}
	cr.fields = fields
	return nil
}

func (cr *crateReader) readFieldSets() error {
	cur, ok := cr.sectionCursor("FIELDSETS")
	if !ok {
		return nil
	}
	numFS, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC FIELDSETS count: %w", err)
	}
	if numFS > crateMaxFieldSets {
		return fmt.Errorf("USDC FIELDSETS count %d exceeds limit", numFS)
	}
	if cr.ver.lessThan(0, 4, 0) {
		if numFS > cur.remaining()/4 {
			return errors.New("truncated USDC FIELDSETS section")
		}
		fs := make([]uint32, numFS)
		for i := range numFS {
			v, err := cur.readU32()
			if err != nil {
				return err
			}
			fs[i] = v
		}
		cr.fieldSets = fs
		return nil
	}
	fs, err := cur.readCompressedUints32(numFS)
	if err != nil {
		return fmt.Errorf("read USDC FIELDSETS: %w", err)
	}
	cr.fieldSets = fs
	return nil
}

func (cr *crateReader) readPaths() error {
	cur, ok := cr.sectionCursor("PATHS")
	if !ok {
		return nil
	}
	totalPaths, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC PATHS total count: %w", err)
	}
	if totalPaths > crateMaxPaths {
		return fmt.Errorf("USDC PATHS count %d exceeds limit", totalPaths)
	}
	if totalPaths == 0 {
		return nil
	}
	if cr.ver.lessThan(0, 4, 0) {
		return errors.New("USDC crate versions older than 0.4.0 are not supported for PATHS")
	}
	numEncoded, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC PATHS encoded count: %w", err)
	}
	if numEncoded == 0 || numEncoded > crateMaxPaths || numEncoded != totalPaths {
		return fmt.Errorf("USDC PATHS encoded count %d invalid (total %d)", numEncoded, totalPaths)
	}
	pathIdxs, err := cur.readCompressedUints32(numEncoded)
	if err != nil {
		return fmt.Errorf("read USDC PATHS pathIndexes: %w", err)
	}
	elemToks, err := cur.readCompressedInts32(numEncoded)
	if err != nil {
		return fmt.Errorf("read USDC PATHS elementTokenIndexes: %w", err)
	}
	jumps, err := cur.readCompressedInts32(numEncoded)
	if err != nil {
		return fmt.Errorf("read USDC PATHS jumps: %w", err)
	}

	paths := make([]string, totalPaths)
	visited := make([]bool, numEncoded)

	type pathTask struct {
		idx    int
		parent string
		depth  int
	}
	stack := []pathTask{{idx: 0, parent: "", depth: 0}}
	for len(stack) > 0 {
		task := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		idx := task.idx
		parent := task.parent
		depth := task.depth

		for {
			if idx < 0 || idx >= int(numEncoded) {
				return fmt.Errorf("USDC path tree index %d out of range", idx)
			}
			if visited[idx] {
				return fmt.Errorf("cycle detected in USDC path tree at %d", idx)
			}
			visited[idx] = true

			pi := pathIdxs[idx]
			if uint64(pi) >= totalPaths {
				return fmt.Errorf("USDC path index %d out of range [0, %d)", pi, totalPaths)
			}
			var curPath string
			if parent == "" {
				curPath = "/"
			} else {
				et := elemToks[idx]
				isProp := et < 0
				var tokIdx uint32
				if isProp {
					if et == math.MinInt32 {
						return errors.New("invalid USDC negative token index overflow")
					}
					tokIdx = uint32(-et)
				} else {
					tokIdx = uint32(et)
				}
				if uint64(tokIdx) >= uint64(len(cr.tokens)) {
					return fmt.Errorf("USDC path element token index %d out of range", tokIdx)
				}
				tok := cr.tokens[tokIdx]
				if isProp {
					curPath = parent + "." + tok
				} else if parent == "/" {
					curPath = "/" + tok
				} else {
					curPath = parent + "/" + tok
				}
			}
			paths[pi] = curPath

			jump := jumps[idx]
			hasChild := jump > 0 || jump == -1
			hasSibling := jump >= 0

			if hasChild {
				if depth+1 > maxUSDPrimDepth+4 {
					return fmt.Errorf("USDC path hierarchy exceeds depth limit %d", maxUSDPrimDepth)
				}
				if hasSibling {
					sibIdx := idx + int(jump)
					if sibIdx <= idx || sibIdx >= int(numEncoded) {
						return fmt.Errorf("invalid USDC path sibling jump %d at %d", jump, idx)
					}
					stack = append(stack, pathTask{idx: sibIdx, parent: parent, depth: depth})
				}
				parent = curPath
				depth++
				idx++
			} else if hasSibling {
				// Only sibling: next entry in stream is the sibling (jump == 0).
				idx++
			} else {
				// Leaf with no sibling (jump == -2).
				break
			}
		}
	}

	cr.paths = paths
	return nil
}

func (cr *crateReader) readSpecs() error {
	cur, ok := cr.sectionCursor("SPECS")
	if !ok {
		return nil
	}
	numSpecs, err := cur.readU64()
	if err != nil {
		return fmt.Errorf("read USDC SPECS count: %w", err)
	}
	if numSpecs > crateMaxSpecs {
		return fmt.Errorf("USDC SPECS count %d exceeds limit", numSpecs)
	}
	if cr.ver.lessThan(0, 4, 0) {
		return errors.New("USDC crate versions older than 0.4.0 are not supported for SPECS")
	}
	pathIdxs, err := cur.readCompressedUints32(numSpecs)
	if err != nil {
		return fmt.Errorf("read USDC SPECS pathIndexes: %w", err)
	}
	fsIdxs, err := cur.readCompressedUints32(numSpecs)
	if err != nil {
		return fmt.Errorf("read USDC SPECS fieldSetIndexes: %w", err)
	}
	specTypes, err := cur.readCompressedUints32(numSpecs)
	if err != nil {
		return fmt.Errorf("read USDC SPECS specTypes: %w", err)
	}
	specs := make([]crateSpec, numSpecs)
	for i := range numSpecs {
		if uint64(pathIdxs[i]) >= uint64(len(cr.paths)) {
			return fmt.Errorf("USDC spec %d path index %d out of range", i, pathIdxs[i])
		}
		specs[i] = crateSpec{
			pathIdx:     pathIdxs[i],
			fieldSetIdx: fsIdxs[i],
			specType:    specTypes[i],
		}
	}
	cr.specs = specs
	return nil
}

// --- Crate ValueRep Unpacking ---

func (cr *crateReader) getToken(idx uint32) (string, error) {
	if uint64(idx) >= uint64(len(cr.tokens)) {
		return "", fmt.Errorf("USDC token index %d out of range", idx)
	}
	return cr.tokens[idx], nil
}

func (cr *crateReader) getString(idx uint32) (string, error) {
	if uint64(idx) >= uint64(len(cr.strings)) {
		return "", fmt.Errorf("USDC string index %d out of range", idx)
	}
	return cr.getToken(cr.strings[idx])
}

func (cr *crateReader) getPath(idx uint32) (string, error) {
	if uint64(idx) >= uint64(len(cr.paths)) {
		return "", fmt.Errorf("USDC path index %d out of range", idx)
	}
	return cr.paths[idx], nil
}

func (cr *crateReader) unpackValue(rep uint64, depth int) (usdValue, error) {
	if depth > crateMaxUnpackNest {
		return usdValue{}, errors.New("USDC value nesting depth exceeded")
	}
	typ := uint8((rep >> 48) & 0xFF)
	isArray := (rep & crateValueIsArrayBit) != 0
	isInlined := (rep & crateValueIsInlinedBit) != 0
	isCompressed := (rep & crateValueIsCompressedBit) != 0
	isArrayEdit := (rep & crateValueIsArrayEditBit) != 0
	payload := rep & crateValuePayloadMask

	if isArrayEdit {
		return usdValue{kind: usdValNone}, nil
	}
	if isArray {
		if isInlined || payload == 0 {
			// Empty array
			return usdValue{kind: usdValNone}, nil
		}
		return cr.unpackArray(typ, payload, isCompressed)
	}

	low32 := uint32(payload & 0xFFFFFFFF)
	switch typ {
	case crateTypeInvalid, crateTypeValueBlock:
		return usdValue{kind: usdValNone}, nil
	case crateTypeBool:
		return usdValue{kind: usdValBool, b: low32 != 0}, nil
	case crateTypeUChar:
		return usdValue{kind: usdValInt, i: int64(uint8(low32))}, nil
	case crateTypeInt:
		return usdValue{kind: usdValInt, i: int64(int32(low32))}, nil
	case crateTypeUInt:
		return usdValue{kind: usdValInt, i: int64(low32)}, nil
	case crateTypeInt64:
		if isInlined {
			return usdValue{kind: usdValInt, i: int64(int32(low32))}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		v, err := cur.readI64()
		return usdValue{kind: usdValInt, i: v}, err
	case crateTypeUInt64:
		if isInlined {
			return usdValue{kind: usdValInt, i: int64(low32)}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		v, err := cur.readU64()
		return usdValue{kind: usdValInt, i: int64(v)}, err
	case crateTypeHalf:
		return usdValue{kind: usdValFloat, f: halfToFloat64(uint16(low32))}, nil
	case crateTypeFloat:
		return usdValue{kind: usdValFloat, f: float64(math.Float32frombits(low32))}, nil
	case crateTypeDouble, crateTypeTimeCode:
		if isInlined {
			return usdValue{kind: usdValFloat, f: float64(math.Float32frombits(low32))}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		v, err := cur.readF64()
		return usdValue{kind: usdValFloat, f: v}, err
	case crateTypeString:
		s, err := cr.getString(low32)
		return usdValue{kind: usdValString, s: s}, err
	case crateTypeToken:
		s, err := cr.getToken(low32)
		return usdValue{kind: usdValString, s: s}, err
	case crateTypeAssetPath:
		s, err := cr.getToken(low32)
		return usdValue{kind: usdValAsset, s: s}, err
	case crateTypeSpecifier:
		var s string
		switch low32 {
		case 0:
			s = "def"
		case 1:
			s = "over"
		case 2:
			s = "class"
		}
		return usdValue{kind: usdValString, s: s}, nil
	case crateTypePermission, crateTypeVariability:
		return usdValue{kind: usdValInt, i: int64(low32)}, nil

	case crateTypeVec2f, crateTypeVec2d, crateTypeVec2h, crateTypeVec2i:
		if isInlined {
			return usdValue{kind: usdValVec2, v2: [2]float64{
				float64(int8(low32 & 0xFF)),
				float64(int8((low32 >> 8) & 0xFF)),
			}}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		v, err := readCrateVec2(&cur, typ)
		return usdValue{kind: usdValVec2, v2: v}, err

	case crateTypeVec3f, crateTypeVec3d, crateTypeVec3h, crateTypeVec3i:
		if isInlined {
			return usdValue{kind: usdValVec3, v3: [3]float64{
				float64(int8(low32 & 0xFF)),
				float64(int8((low32 >> 8) & 0xFF)),
				float64(int8((low32 >> 16) & 0xFF)),
			}}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		v, err := readCrateVec3(&cur, typ)
		return usdValue{kind: usdValVec3, v3: v}, err

	case crateTypeVec4f, crateTypeVec4d, crateTypeVec4h, crateTypeVec4i:
		if isInlined {
			return usdValue{kind: usdValVec4, v4: [4]float64{
				float64(int8(low32 & 0xFF)),
				float64(int8((low32 >> 8) & 0xFF)),
				float64(int8((low32 >> 16) & 0xFF)),
				float64(int8((low32 >> 24) & 0xFF)),
			}}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		v, err := readCrateVec4(&cur, typ)
		return usdValue{kind: usdValVec4, v4: v}, err

	case crateTypeQuatf, crateTypeQuatd, crateTypeQuath:
		// OpenUSD GfQuat binary layout is (imaginary x, y, z, real w).
		// Convert to USD semantic order (w, x, y, z) in our IR.
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		var x, y, z, w float64
		switch typ {
		case crateTypeQuatf:
			fx, err1 := cur.readF32()
			fy, err2 := cur.readF32()
			fz, err3 := cur.readF32()
			fw, err4 := cur.readF32()
			if err := firstErr(err1, err2, err3, err4); err != nil {
				return usdValue{}, err
			}
			x, y, z, w = float64(fx), float64(fy), float64(fz), float64(fw)
		case crateTypeQuatd:
			var err1, err2, err3, err4 error
			x, err1 = cur.readF64()
			y, err2 = cur.readF64()
			z, err3 = cur.readF64()
			w, err4 = cur.readF64()
			if err := firstErr(err1, err2, err3, err4); err != nil {
				return usdValue{}, err
			}
		case crateTypeQuath:
			hx, err1 := cur.readU16()
			hy, err2 := cur.readU16()
			hz, err3 := cur.readU16()
			hw, err4 := cur.readU16()
			if err := firstErr(err1, err2, err3, err4); err != nil {
				return usdValue{}, err
			}
			x, y, z, w = halfToFloat64(hx), halfToFloat64(hy), halfToFloat64(hz), halfToFloat64(hw)
		}
		return usdValue{kind: usdValQuat, v4: [4]float64{w, x, y, z}}, nil

	case crateTypeMatrix4d:
		var m [16]float64
		if isInlined {
			m[0] = float64(int8(low32 & 0xFF))
			m[5] = float64(int8((low32 >> 8) & 0xFF))
			m[10] = float64(int8((low32 >> 16) & 0xFF))
			m[15] = float64(int8((low32 >> 24) & 0xFF))
			return usdValue{kind: usdValMat4, m4: m}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		for i := range 16 {
			v, err := cur.readF64()
			if err != nil {
				return usdValue{}, err
			}
			m[i] = v
		}
		return usdValue{kind: usdValMat4, m4: m}, nil

	case crateTypeTokenVector:
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		sz, err := cur.readU64()
		if err != nil {
			return usdValue{}, err
		}
		if sz > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC TokenVector")
		}
		if err := cr.chargeElems(sz); err != nil {
			return usdValue{}, err
		}
		out := make([]string, sz)
		for i := range sz {
			ti, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			out[i], err = cr.getToken(ti)
			if err != nil {
				return usdValue{}, err
			}
		}
		return usdValue{kind: usdValStrings, strings: out}, nil

	case crateTypePathVector:
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		sz, err := cur.readU64()
		if err != nil {
			return usdValue{}, err
		}
		if sz > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC PathVector")
		}
		if err := cr.chargeElems(sz); err != nil {
			return usdValue{}, err
		}
		out := make([]string, sz)
		for i := range sz {
			pi, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			out[i], err = cr.getPath(pi)
			if err != nil {
				return usdValue{}, err
			}
		}
		return usdValue{kind: usdValPaths, strings: out}, nil

	case crateTypeStringVector:
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		sz, err := cur.readU64()
		if err != nil {
			return usdValue{}, err
		}
		if sz > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC StringVector")
		}
		if err := cr.chargeElems(sz); err != nil {
			return usdValue{}, err
		}
		out := make([]string, sz)
		for i := range sz {
			si, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			out[i], err = cr.getString(si)
			if err != nil {
				return usdValue{}, err
			}
		}
		return usdValue{kind: usdValStrings, strings: out}, nil

	case crateTypeDoubleVector:
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		sz, err := cur.readU64()
		if err != nil {
			return usdValue{}, err
		}
		if sz > cur.remaining()/8 {
			return usdValue{}, errors.New("truncated USDC DoubleVector")
		}
		if err := cr.chargeElems(sz); err != nil {
			return usdValue{}, err
		}
		out := make([]float64, sz)
		for i := range sz {
			v, err := cur.readF64()
			if err != nil {
				return usdValue{}, err
			}
			out[i] = v
		}
		return usdValue{kind: usdValFloats, floats: out}, nil

	case crateTypeTokenListOp, crateTypeStringListOp, crateTypePathListOp:
		return cr.unpackListOp(payload, typ)

	case crateTypeDictionary:
		if isInlined {
			return usdValue{kind: usdValDict, dict: map[string]usdValue{}}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		sz, err := cur.readU64()
		if err != nil {
			return usdValue{}, err
		}
		if sz > 100_000 {
			return usdValue{}, fmt.Errorf("USDC dictionary size %d exceeds limit", sz)
		}
		if sz > cur.remaining()/20 {
			return usdValue{}, errors.New("truncated USDC dictionary")
		}
		if err := cr.chargeElems(sz); err != nil {
			return usdValue{}, err
		}
		dict := make(map[string]usdValue, sz)
		for range sz {
			si, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			key, err := cr.getString(si)
			if err != nil {
				return usdValue{}, err
			}
			valStart := cur.pos
			relOff, err := cur.readI64()
			if err != nil {
				return usdValue{}, err
			}
			if relOff < 8 {
				return usdValue{}, errors.New("USDC dictionary value offset must advance past header")
			}
			targetPos, ok := addRelOffset(valStart, relOff, uint64(len(cr.data)))
			if !ok {
				return usdValue{}, errors.New("USDC dictionary value offset out of range")
			}
			subCur := byteCursor{data: cr.data, pos: targetPos}
			subRep, err := subCur.readU64()
			if err != nil {
				return usdValue{}, err
			}
			// Next dictionary entry starts immediately after the nested VtValue's ValueRep.
			cur.pos = subCur.pos
			val, err := cr.unpackValue(subRep, depth+1)
			if err != nil {
				return usdValue{}, err
			}
			dict[key] = val
		}
		return usdValue{kind: usdValDict, dict: dict}, nil

	case crateTypeValue:
		if isInlined && payload == 0 {
			return usdValue{kind: usdValNone}, nil
		}
		cur, err := cr.cursorAt(payload)
		if err != nil {
			return usdValue{}, err
		}
		relStart := cur.pos
		relOff, err := cur.readI64()
		if err != nil {
			return usdValue{}, err
		}
		targetPos, ok := addRelOffset(relStart, relOff, uint64(len(cr.data)))
		if !ok {
			return usdValue{}, errors.New("USDC VtValue offset out of range")
		}
		subCur := byteCursor{data: cr.data, pos: targetPos}
		subRep, err := subCur.readU64()
		if err != nil {
			return usdValue{}, err
		}
		return cr.unpackValue(subRep, depth+1)

	default:
		// Unsupported auxiliary types (splines, payloads, relocates, etc.) are safely skipped.
		return usdValue{kind: usdValNone}, nil
	}
}

func (cr *crateReader) unpackTimeSamples(rep uint64, depth int) ([]usdTimeSample, error) {
	if depth > crateMaxUnpackNest {
		return nil, errors.New("USDC timeSamples nesting depth exceeded")
	}
	payload := rep & crateValuePayloadMask
	cur, err := cr.cursorAt(payload)
	if err != nil {
		return nil, err
	}
	// OpenUSD _Read(TimeSamples): first _RecursiveRead seeks to tBase + tRel,
	// reads timesRep (advancing cursor to tTarget + 8), and then the second
	// _RecursiveRead reads vRel immediately following timesRep at tTarget + 8.
	tBase := cur.pos
	tRel, err := cur.readI64()
	if err != nil {
		return nil, err
	}
	tTarget, ok := addRelOffset(tBase, tRel, uint64(len(cr.data)))
	if !ok {
		return nil, errors.New("USDC timeSamples times offset out of bounds")
	}
	tCur := byteCursor{data: cr.data, pos: tTarget}
	timesRep, err := tCur.readU64()
	if err != nil {
		return nil, err
	}
	timesVal, err := cr.unpackValue(timesRep, depth+1)
	if err != nil {
		return nil, err
	}
	times := timesVal.floats
	if len(times) > maxUSDTimeSamples {
		return nil, fmt.Errorf("USDC timeSamples count %d exceeds limit", len(times))
	}

	// Relative offset to value reps array begins immediately after timesRep.
	vBase := tCur.pos
	vRel, err := tCur.readI64()
	if err != nil {
		return nil, err
	}
	vTarget, ok := addRelOffset(vBase, vRel, uint64(len(cr.data)))
	if !ok {
		return nil, errors.New("USDC timeSamples values offset out of bounds")
	}
	vCur := byteCursor{data: cr.data, pos: vTarget}
	numVals, err := vCur.readU64()
	if err != nil {
		return nil, err
	}
	if numVals != uint64(len(times)) {
		return nil, fmt.Errorf("USDC timeSamples count mismatch (%d times vs %d values)", len(times), numVals)
	}
	if numVals > vCur.remaining()/8 {
		return nil, errors.New("truncated USDC timeSamples values array")
	}
	samples := make([]usdTimeSample, len(times))
	for i := range len(times) {
		vRep, err := vCur.readU64()
		if err != nil {
			return nil, err
		}
		val, err := cr.unpackValue(vRep, depth+1)
		if err != nil {
			return nil, err
		}
		samples[i] = usdTimeSample{time: times[i], value: val}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].time < samples[j].time })
	return samples, nil
}

func (cr *crateReader) unpackListOp(payload uint64, typ uint8) (usdValue, error) {
	cur, err := cr.cursorAt(payload)
	if err != nil {
		return usdValue{}, err
	}
	header, err := cur.readU8()
	if err != nil {
		return usdValue{}, err
	}
	const (
		hasExplicitBit  = 1 << 1
		hasAddedBit     = 1 << 2
		hasDeletedBit   = 1 << 3
		hasOrderedBit   = 1 << 4
		hasPrependedBit = 1 << 5
		hasAppendedBit  = 1 << 6
	)
	readVec := func() ([]string, error) {
		sz, err := cur.readU64()
		if err != nil {
			return nil, err
		}
		if sz > cur.remaining()/4 {
			return nil, errors.New("truncated USDC ListOp vector")
		}
		if err := cr.chargeElems(sz); err != nil {
			return nil, err
		}
		out := make([]string, sz)
		for i := range sz {
			idx, err := cur.readU32()
			if err != nil {
				return nil, err
			}
			switch typ {
			case crateTypeTokenListOp:
				out[i], err = cr.getToken(idx)
			case crateTypeStringListOp:
				out[i], err = cr.getString(idx)
			case crateTypePathListOp:
				out[i], err = cr.getPath(idx)
			}
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	var explicit, added, prepended, appended []string
	if header&hasExplicitBit != 0 {
		if explicit, err = readVec(); err != nil {
			return usdValue{}, err
		}
	}
	if header&hasAddedBit != 0 {
		if added, err = readVec(); err != nil {
			return usdValue{}, err
		}
	}
	if header&hasPrependedBit != 0 {
		if prepended, err = readVec(); err != nil {
			return usdValue{}, err
		}
	}
	if header&hasAppendedBit != 0 {
		if appended, err = readVec(); err != nil {
			return usdValue{}, err
		}
	}
	if header&hasDeletedBit != 0 {
		if _, err = readVec(); err != nil {
			return usdValue{}, err
		}
	}
	if header&hasOrderedBit != 0 {
		if _, err = readVec(); err != nil {
			return usdValue{}, err
		}
	}
	var items []string
	if len(explicit) > 0 {
		items = explicit
	} else {
		items = append(items, prepended...)
		items = append(items, added...)
		items = append(items, appended...)
	}
	kind := usdValStrings
	if typ == crateTypePathListOp {
		kind = usdValPaths
	}
	return usdValue{kind: kind, strings: items}, nil
}

func (cr *crateReader) unpackArray(typ uint8, payload uint64, isCompressed bool) (usdValue, error) {
	cur, err := cr.cursorAt(payload)
	if err != nil {
		return usdValue{}, err
	}
	var count uint64
	if cr.ver.lessThan(0, 7, 0) {
		if cr.ver.lessThan(0, 5, 0) {
			if _, err := cur.readU32(); err != nil { // legacy rank = 1
				return usdValue{}, err
			}
		}
		c32, err := cur.readU32()
		if err != nil {
			return usdValue{}, err
		}
		count = uint64(c32)
	} else {
		count, err = cur.readU64()
		if err != nil {
			return usdValue{}, err
		}
	}
	if count == 0 {
		return usdValue{kind: usdValNone}, nil
	}
	if err := cr.chargeElems(count); err != nil {
		return usdValue{}, err
	}

	switch typ {
	case crateTypeBool:
		if count > cur.remaining() {
			return usdValue{}, errors.New("truncated USDC bool array")
		}
		raw, err := cur.readBytes(count)
		if err != nil {
			return usdValue{}, err
		}
		out := make([]int64, count)
		for i, b := range raw {
			if b != 0 {
				out[i] = 1
			}
		}
		return usdValue{kind: usdValInts, ints: out}, nil

	case crateTypeUChar:
		if count > cur.remaining() {
			return usdValue{}, errors.New("truncated USDC uchar array")
		}
		raw, err := cur.readBytes(count)
		if err != nil {
			return usdValue{}, err
		}
		out := make([]int64, count)
		for i, b := range raw {
			out[i] = int64(b)
		}
		return usdValue{kind: usdValInts, ints: out}, nil

	case crateTypeInt, crateTypeUInt:
		if isCompressed && !cr.ver.lessThan(0, 5, 0) && count >= crateMinCompArray {
			ints32, err := cur.readCompressedInts32(count)
			if err != nil {
				return usdValue{}, err
			}
			out := make([]int64, count)
			for i, v := range ints32 {
				if typ == crateTypeUInt {
					out[i] = int64(uint32(v))
				} else {
					out[i] = int64(v)
				}
			}
			return usdValue{kind: usdValInts, ints: out}, nil
		}
		if count > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC int32 array")
		}
		out := make([]int64, count)
		for i := range count {
			v, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			if typ == crateTypeUInt {
				out[i] = int64(v)
			} else {
				out[i] = int64(int32(v))
			}
		}
		return usdValue{kind: usdValInts, ints: out}, nil

	case crateTypeInt64, crateTypeUInt64:
		if isCompressed && !cr.ver.lessThan(0, 5, 0) && count >= crateMinCompArray {
			out, err := cur.readCompressedInts64(count)
			return usdValue{kind: usdValInts, ints: out}, err
		}
		if count > cur.remaining()/8 {
			return usdValue{}, errors.New("truncated USDC int64 array")
		}
		out := make([]int64, count)
		for i := range count {
			v, err := cur.readI64()
			if err != nil {
				return usdValue{}, err
			}
			out[i] = v
		}
		return usdValue{kind: usdValInts, ints: out}, nil

	case crateTypeHalf, crateTypeFloat, crateTypeDouble, crateTypeTimeCode:
		out, err := cr.readFloatArray(&cur, typ, count, isCompressed)
		return usdValue{kind: usdValFloats, floats: out}, err

	case crateTypeVec2f, crateTypeVec2d, crateTypeVec2h, crateTypeVec2i:
		elemSz := uint64(8)
		switch typ {
		case crateTypeVec2h:
			elemSz = 4
		case crateTypeVec2d:
			elemSz = 16
		}
		if count > cur.remaining()/elemSz {
			return usdValue{}, errors.New("truncated USDC vec2 array")
		}
		out := make([][2]float64, count)
		for i := range count {
			v, err := readCrateVec2(&cur, typ)
			if err != nil {
				return usdValue{}, err
			}
			out[i] = v
		}
		return usdValue{kind: usdValVec2s, vec2s: out}, nil

	case crateTypeVec3f, crateTypeVec3d, crateTypeVec3h, crateTypeVec3i:
		elemSz := uint64(12)
		switch typ {
		case crateTypeVec3h:
			elemSz = 6
		case crateTypeVec3d:
			elemSz = 24
		}
		if count > cur.remaining()/elemSz {
			return usdValue{}, errors.New("truncated USDC vec3 array")
		}
		out := make([][3]float64, count)
		for i := range count {
			v, err := readCrateVec3(&cur, typ)
			if err != nil {
				return usdValue{}, err
			}
			out[i] = v
		}
		return usdValue{kind: usdValVec3s, vec3s: out}, nil

	case crateTypeVec4f, crateTypeVec4d, crateTypeVec4h, crateTypeVec4i:
		elemSz := uint64(16)
		switch typ {
		case crateTypeVec4h:
			elemSz = 8
		case crateTypeVec4d:
			elemSz = 32
		}
		if count > cur.remaining()/elemSz {
			return usdValue{}, errors.New("truncated USDC vec4 array")
		}
		out := make([][4]float64, count)
		for i := range count {
			v, err := readCrateVec4(&cur, typ)
			if err != nil {
				return usdValue{}, err
			}
			out[i] = v
		}
		return usdValue{kind: usdValVec4s, vec4s: out}, nil

	case crateTypeQuatf, crateTypeQuatd, crateTypeQuath:
		elemSz := uint64(16)
		switch typ {
		case crateTypeQuath:
			elemSz = 8
		case crateTypeQuatd:
			elemSz = 32
		}
		if count > cur.remaining()/elemSz {
			return usdValue{}, errors.New("truncated USDC quat array")
		}
		out := make([][4]float64, count)
		for i := range count {
			q, err := readCrateQuat(&cur, typ)
			if err != nil {
				return usdValue{}, err
			}
			out[i] = q
		}
		return usdValue{kind: usdValQuats, vec4s: out}, nil

	case crateTypeMatrix4d:
		if count > cur.remaining()/128 {
			return usdValue{}, errors.New("truncated USDC matrix4d array")
		}
		if _, err := cur.readBytes(count * 128); err != nil {
			return usdValue{}, err
		}
		return usdValue{kind: usdValNone}, nil

	case crateTypeToken:
		if count > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC token array")
		}
		out := make([]string, count)
		for i := range count {
			ti, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			out[i], err = cr.getToken(ti)
			if err != nil {
				return usdValue{}, err
			}
		}
		return usdValue{kind: usdValStrings, strings: out}, nil

	case crateTypeString:
		if count > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC string array")
		}
		out := make([]string, count)
		for i := range count {
			si, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			out[i], err = cr.getString(si)
			if err != nil {
				return usdValue{}, err
			}
		}
		return usdValue{kind: usdValStrings, strings: out}, nil

	case crateTypeAssetPath:
		if count > cur.remaining()/4 {
			return usdValue{}, errors.New("truncated USDC assetPath array")
		}
		out := make([]string, count)
		for i := range count {
			si, err := cur.readU32()
			if err != nil {
				return usdValue{}, err
			}
			// Out-of-line SdfAssetPath arrays store StringIndex (unlike inlined scalar TokenIndex).
			out[i], err = cr.getString(si)
			if err != nil {
				return usdValue{}, err
			}
		}
		return usdValue{kind: usdValAssets, strings: out}, nil

	default:
		return usdValue{kind: usdValNone}, nil
	}
}

func (cr *crateReader) readFloatArray(cur *byteCursor, typ uint8, count uint64, isCompressed bool) ([]float64, error) {
	elemSz := uint64(8)
	switch typ {
	case crateTypeHalf:
		elemSz = 2
	case crateTypeFloat:
		elemSz = 4
	}
	if isCompressed && !cr.ver.lessThan(0, 6, 0) && count >= crateMinCompArray {
		code, err := cur.readU8()
		if err != nil {
			return nil, err
		}
		switch code {
		case 'i':
			ints, err := cur.readCompressedInts32(count)
			if err != nil {
				return nil, err
			}
			out := make([]float64, count)
			for i, v := range ints {
				out[i] = float64(v)
			}
			return out, nil
		case 't':
			lutSz, err := cur.readU32()
			if err != nil {
				return nil, err
			}
			if uint64(lutSz) > maxUSDArrayElems || lutSz == 0 {
				return nil, fmt.Errorf("invalid USDC compressed float LUT size %d", lutSz)
			}
			if uint64(lutSz) > cur.remaining()/elemSz {
				return nil, errors.New("truncated USDC compressed float LUT")
			}
			if err := cr.chargeElems(uint64(lutSz)); err != nil {
				return nil, err
			}
			lut := make([]float64, lutSz)
			for i := range lutSz {
				lut[i], err = readCrateScalarFloat(cur, typ)
				if err != nil {
					return nil, err
				}
			}
			idxs, err := cur.readCompressedUints32(count)
			if err != nil {
				return nil, err
			}
			out := make([]float64, count)
			for i, idx := range idxs {
				if idx >= lutSz {
					return nil, fmt.Errorf("USDC float LUT index %d out of range [0, %d)", idx, lutSz)
				}
				out[i] = lut[idx]
			}
			return out, nil
		default:
			return nil, fmt.Errorf("unknown USDC compressed float array code %q", code)
		}
	}
	if count > cur.remaining()/elemSz {
		return nil, errors.New("truncated USDC float array")
	}
	out := make([]float64, count)
	for i := range count {
		v, err := readCrateScalarFloat(cur, typ)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func readCrateQuat(cur *byteCursor, typ uint8) ([4]float64, error) {
	// OpenUSD GfQuat binary layout is (imaginary x, y, z, real w).
	// Convert to USD semantic order (w, x, y, z).
	switch typ {
	case crateTypeQuatf:
		fx, e1 := cur.readF32()
		fy, e2 := cur.readF32()
		fz, e3 := cur.readF32()
		fw, e4 := cur.readF32()
		return [4]float64{float64(fw), float64(fx), float64(fy), float64(fz)}, firstErr(e1, e2, e3, e4)
	case crateTypeQuath:
		hx, e1 := cur.readU16()
		hy, e2 := cur.readU16()
		hz, e3 := cur.readU16()
		hw, e4 := cur.readU16()
		return [4]float64{halfToFloat64(hw), halfToFloat64(hx), halfToFloat64(hy), halfToFloat64(hz)}, firstErr(e1, e2, e3, e4)
	default:
		x, e1 := cur.readF64()
		y, e2 := cur.readF64()
		z, e3 := cur.readF64()
		w, e4 := cur.readF64()
		return [4]float64{w, x, y, z}, firstErr(e1, e2, e3, e4)
	}
}

func readCrateScalarFloat(cur *byteCursor, typ uint8) (float64, error) {
	switch typ {
	case crateTypeHalf:
		h, err := cur.readU16()
		return halfToFloat64(h), err
	case crateTypeFloat:
		f, err := cur.readF32()
		return float64(f), err
	default:
		return cur.readF64()
	}
}

func readCrateVec2(cur *byteCursor, typ uint8) ([2]float64, error) {
	switch typ {
	case crateTypeVec2f:
		a, e1 := cur.readF32()
		b, e2 := cur.readF32()
		return [2]float64{float64(a), float64(b)}, firstErr(e1, e2)
	case crateTypeVec2d:
		a, e1 := cur.readF64()
		b, e2 := cur.readF64()
		return [2]float64{a, b}, firstErr(e1, e2)
	case crateTypeVec2h:
		a, e1 := cur.readU16()
		b, e2 := cur.readU16()
		return [2]float64{halfToFloat64(a), halfToFloat64(b)}, firstErr(e1, e2)
	default:
		a, e1 := cur.readU32()
		b, e2 := cur.readU32()
		return [2]float64{float64(int32(a)), float64(int32(b))}, firstErr(e1, e2)
	}
}

func readCrateVec3(cur *byteCursor, typ uint8) ([3]float64, error) {
	switch typ {
	case crateTypeVec3f:
		a, e1 := cur.readF32()
		b, e2 := cur.readF32()
		c, e3 := cur.readF32()
		return [3]float64{float64(a), float64(b), float64(c)}, firstErr(e1, e2, e3)
	case crateTypeVec3d:
		a, e1 := cur.readF64()
		b, e2 := cur.readF64()
		c, e3 := cur.readF64()
		return [3]float64{a, b, c}, firstErr(e1, e2, e3)
	case crateTypeVec3h:
		a, e1 := cur.readU16()
		b, e2 := cur.readU16()
		c, e3 := cur.readU16()
		return [3]float64{halfToFloat64(a), halfToFloat64(b), halfToFloat64(c)}, firstErr(e1, e2, e3)
	default:
		a, e1 := cur.readU32()
		b, e2 := cur.readU32()
		c, e3 := cur.readU32()
		return [3]float64{float64(int32(a)), float64(int32(b)), float64(int32(c))}, firstErr(e1, e2, e3)
	}
}

func readCrateVec4(cur *byteCursor, typ uint8) ([4]float64, error) {
	switch typ {
	case crateTypeVec4f:
		a, e1 := cur.readF32()
		b, e2 := cur.readF32()
		c, e3 := cur.readF32()
		d, e4 := cur.readF32()
		return [4]float64{float64(a), float64(b), float64(c), float64(d)}, firstErr(e1, e2, e3, e4)
	case crateTypeVec4d:
		a, e1 := cur.readF64()
		b, e2 := cur.readF64()
		c, e3 := cur.readF64()
		d, e4 := cur.readF64()
		return [4]float64{a, b, c, d}, firstErr(e1, e2, e3, e4)
	case crateTypeVec4h:
		a, e1 := cur.readU16()
		b, e2 := cur.readU16()
		c, e3 := cur.readU16()
		d, e4 := cur.readU16()
		return [4]float64{halfToFloat64(a), halfToFloat64(b), halfToFloat64(c), halfToFloat64(d)}, firstErr(e1, e2, e3, e4)
	default:
		a, e1 := cur.readU32()
		b, e2 := cur.readU32()
		c, e3 := cur.readU32()
		d, e4 := cur.readU32()
		return [4]float64{float64(int32(a)), float64(int32(b)), float64(int32(c)), float64(int32(d))}, firstErr(e1, e2, e3, e4)
	}
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func addRelOffset(base uint64, rel int64, limit uint64) (uint64, bool) {
	if rel >= 0 {
		u := uint64(rel)
		if u > limit || base > limit-u {
			return 0, false
		}
		pos := base + u
		return pos, pos < limit
	}
	// Avoid overflow on math.MinInt64.
	neg := uint64(-(rel + 1)) + 1
	if neg > base {
		return 0, false
	}
	pos := base - neg
	return pos, pos < limit
}

func (cr *crateReader) cursorAt(offset uint64) (byteCursor, error) {
	if offset >= uint64(len(cr.data)) {
		return byteCursor{}, fmt.Errorf("USDC payload offset %d out of bounds (file size %d)", offset, len(cr.data))
	}
	return byteCursor{data: cr.data, pos: offset}, nil
}

func (cr *crateReader) chargeElems(n uint64) error {
	if n > maxUSDArrayElems || uint64(cr.arrayElems)+n > maxUSDArrayElems {
		return fmt.Errorf("USDC array element count exceeds limit %d", maxUSDArrayElems)
	}
	cr.arrayElems += int(n)
	return nil
}

func (cr *crateReader) fieldSetFields(fsIdx uint32) ([]crateField, error) {
	if uint64(fsIdx) >= uint64(len(cr.fieldSets)) {
		return nil, fmt.Errorf("USDC fieldSetIndex %d out of range", fsIdx)
	}
	var out []crateField
	for i := uint64(fsIdx); i < uint64(len(cr.fieldSets)); i++ {
		fi := cr.fieldSets[i]
		if fi == ^uint32(0) {
			break
		}
		if uint64(fi) >= uint64(len(cr.fields)) {
			return nil, fmt.Errorf("USDC fieldIndex %d out of range", fi)
		}
		out = append(out, cr.fields[fi])
		if len(out) > 65536 {
			return nil, errors.New("USDC fieldSet exceeds entry limit")
		}
	}
	return out, nil
}

// buildLayer materializes all decoded Crate specs into the shared usdLayer IR.
func (cr *crateReader) buildLayer() (*usdLayer, error) {
	layer := newUSDLayer()
	primCount := 0
	propCount := 0
	childOrder := map[string][]string{}

	ensurePrimPath := func(primPath string) (*usdPrim, error) {
		if primPath == "" || primPath == "/" {
			return layer.root, nil
		}
		trimmed := strings.TrimPrefix(primPath, "/")
		segs := strings.Split(trimmed, "/")
		if len(segs) > maxUSDPrimDepth {
			return nil, fmt.Errorf("USDC prim path %q exceeds depth limit %d", primPath, maxUSDPrimDepth)
		}
		cur := layer.root
		for _, seg := range segs {
			if seg == "" {
				continue
			}
			var err error
			cur, err = cur.ensureChild(seg, &primCount)
			if err != nil {
				return nil, err
			}
		}
		return cur, nil
	}

	for _, spec := range cr.specs {
		path := cr.paths[spec.pathIdx]
		fs, err := cr.fieldSetFields(spec.fieldSetIdx)
		if err != nil {
			return nil, err
		}

		switch spec.specType {
		case sdfSpecPseudoRoot:
			for _, f := range fs {
				name := cr.tokens[f.tokenIdx]
				val, err := cr.unpackValue(f.rep, 0)
				if err != nil {
					return nil, fmt.Errorf("USDC root field %q: %w", name, err)
				}
				if name == "primChildren" {
					childOrder["/"] = val.asStrings()
				} else if val.kind != usdValNone {
					layer.meta[name] = val
				}
			}

		case sdfSpecPrim:
			prim, err := ensurePrimPath(path)
			if err != nil {
				return nil, err
			}
			for _, f := range fs {
				name := cr.tokens[f.tokenIdx]
				val, err := cr.unpackValue(f.rep, 0)
				if err != nil {
					return nil, fmt.Errorf("USDC prim %q field %q: %w", path, name, err)
				}
				switch name {
				case "specifier":
					if s, ok := val.asString(); ok {
						prim.specifier = s
					}
				case "typeName":
					if s, ok := val.asString(); ok {
						prim.typeName = s
					}
				case "primChildren":
					childOrder[path] = val.asStrings()
				default:
					if val.kind != usdValNone {
						prim.meta[name] = val
					}
				}
			}

		case sdfSpecAttribute, sdfSpecRelationship:
			dot := strings.IndexByte(path, '.')
			if dot < 0 {
				continue
			}
			primPath := path[:dot]
			propName := path[dot+1:]
			prim, err := ensurePrimPath(primPath)
			if err != nil {
				return nil, err
			}
			prop, err := prim.ensureProp(propName, &propCount)
			if err != nil {
				return nil, err
			}
			if spec.specType == sdfSpecRelationship {
				prop.isRel = true
			}
			for _, f := range fs {
				name := cr.tokens[f.tokenIdx]
				typ := uint8((f.rep >> 48) & 0xFF)
				if name == "timeSamples" && typ == crateTypeTimeSamples {
					ts, err := cr.unpackTimeSamples(f.rep, 0)
					if err != nil {
						return nil, fmt.Errorf("USDC %q timeSamples: %w", path, err)
					}
					prop.timeSamples = ts
					continue
				}
				val, err := cr.unpackValue(f.rep, 0)
				if err != nil {
					return nil, fmt.Errorf("USDC %q field %q: %w", path, name, err)
				}
				switch name {
				case "default":
					if val.kind != usdValNone {
						prop.hasValue = true
						prop.value = val
					}
				case "typeName":
					if s, ok := val.asString(); ok {
						prop.typeName = s
					}
				case "connectionPaths":
					prop.connections = append(prop.connections, val.asStrings()...)
				case "targetPaths":
					prop.targets = append(prop.targets, val.asStrings()...)
				default:
					if val.kind != usdValNone {
						prop.meta[name] = val
					}
				}
			}
		}
	}

	// Reorder children according to primChildren metadata for deterministic traversal.
	var reorder func(p *usdPrim)
	reorder = func(p *usdPrim) {
		if order, ok := childOrder[p.path]; ok && len(order) > 0 && len(p.children) > 1 {
			ordered := make([]*usdPrim, 0, len(p.children))
			seen := make(map[string]bool, len(p.children))
			for _, name := range order {
				if c, exists := p.childMap[name]; exists && !seen[name] {
					ordered = append(ordered, c)
					seen[name] = true
				}
			}
			for _, c := range p.children {
				if !seen[c.name] {
					ordered = append(ordered, c)
				}
			}
			p.children = ordered
		}
		for _, c := range p.children {
			reorder(c)
		}
	}
	reorder(layer.root)

	return layer, nil
}
