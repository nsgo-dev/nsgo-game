package render3d_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// --- Test OpenVDB Binary Builder ---

type testVDBMeta struct {
	name     string
	typeName string
	raw      []byte
}

func vdbMetaString(name, val string) testVDBMeta {
	return testVDBMeta{name: name, typeName: "string", raw: []byte(val)}
}

func vdbMetaBool(name string, val bool) testVDBMeta {
	b := byte(0)
	if val {
		b = 1
	}
	return testVDBMeta{name: name, typeName: "bool", raw: []byte{b}}
}

func vdbMetaInt32(name string, val int32) testVDBMeta {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], uint32(val))
	return testVDBMeta{name: name, typeName: "int32", raw: b[:]}
}

func vdbMetaInt64(name string, val int64) testVDBMeta {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(val))
	return testVDBMeta{name: name, typeName: "int64", raw: b[:]}
}

func vdbMetaFloat(name string, val float32) testVDBMeta {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], math.Float32bits(val))
	return testVDBMeta{name: name, typeName: "float", raw: b[:]}
}

func vdbMetaDouble(name string, val float64) testVDBMeta {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(val))
	return testVDBMeta{name: name, typeName: "double", raw: b[:]}
}

func vdbMetaVec3i(name string, v [3]int32) testVDBMeta {
	var b [12]byte
	binary.LittleEndian.PutUint32(b[0:4], uint32(v[0]))
	binary.LittleEndian.PutUint32(b[4:8], uint32(v[1]))
	binary.LittleEndian.PutUint32(b[8:12], uint32(v[2]))
	return testVDBMeta{name: name, typeName: "vec3i", raw: b[:]}
}

func vdbMetaVec3s(name string, v [3]float32) testVDBMeta {
	var b [12]byte
	binary.LittleEndian.PutUint32(b[0:4], math.Float32bits(v[0]))
	binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(v[1]))
	binary.LittleEndian.PutUint32(b[8:12], math.Float32bits(v[2]))
	return testVDBMeta{name: name, typeName: "vec3s", raw: b[:]}
}

func vdbMetaVec3d(name string, v [3]float64) testVDBMeta {
	var b [24]byte
	binary.LittleEndian.PutUint64(b[0:8], math.Float64bits(v[0]))
	binary.LittleEndian.PutUint64(b[8:16], math.Float64bits(v[1]))
	binary.LittleEndian.PutUint64(b[16:24], math.Float64bits(v[2]))
	return testVDBMeta{name: name, typeName: "vec3d", raw: b[:]}
}

func vdbMetaMat4s(name string, m [16]float32) testVDBMeta {
	var b [64]byte
	for i, v := range m {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return testVDBMeta{name: name, typeName: "mat4s", raw: b[:]}
}

func vdbMetaMat4d(name string, m [16]float64) testVDBMeta {
	var b [128]byte
	for i, v := range m {
		binary.LittleEndian.PutUint64(b[i*8:], math.Float64bits(v))
	}
	return testVDBMeta{name: name, typeName: "mat4d", raw: b[:]}
}

type testVDBWriter struct {
	buf bytes.Buffer
}

func (w *testVDBWriter) u8(v uint8)   { w.buf.WriteByte(v) }
func (w *testVDBWriter) u32(v uint32) { _ = binary.Write(&w.buf, binary.LittleEndian, v) }
func (w *testVDBWriter) i32(v int32)  { _ = binary.Write(&w.buf, binary.LittleEndian, v) }
func (w *testVDBWriter) i64(v int64)  { _ = binary.Write(&w.buf, binary.LittleEndian, v) }
func (w *testVDBWriter) u64(v uint64) { _ = binary.Write(&w.buf, binary.LittleEndian, v) }
func (w *testVDBWriter) f32(v float32) {
	w.u32(math.Float32bits(v))
}
func (w *testVDBWriter) f64(v float64) {
	w.u64(math.Float64bits(v))
}
func (w *testVDBWriter) str(s string) {
	w.u32(uint32(len(s)))
	w.buf.WriteString(s)
}
func (w *testVDBWriter) coord(c render3d.OpenVDBCoord) {
	w.i32(c.X)
	w.i32(c.Y)
	w.i32(c.Z)
}
func (w *testVDBWriter) mask(words []uint64) {
	for _, wd := range words {
		w.u64(wd)
	}
}
func (w *testVDBWriter) metas(ms []testVDBMeta) {
	w.u32(uint32(len(ms)))
	for _, m := range ms {
		w.str(m.name)
		w.str(m.typeName)
		w.u32(uint32(len(m.raw)))
		w.buf.Write(m.raw)
	}
}

func testFloat32ToHalf(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xFF) - 127
	frac := bits & 0x7FFFFF
	if exp == 128 {
		if frac != 0 {
			return sign | 0x7E00
		}
		return sign | 0x7C00
	}
	if exp > 15 {
		return sign | 0x7C00
	}
	if exp < -14 {
		return sign
	}
	return sign | uint16((exp+15)<<10) | uint16(frac>>13)
}

// testCompressLZ4Block encodes raw bytes into a valid LZ4 block (using literal
// runs and simple RLE/back-reference matches when consecutive bytes repeat).
func testCompressLZ4Block(src []byte) []byte {
	var out []byte
	i := 0
	n := len(src)
	litStart := 0
	flush := func(litEnd, matchOff, matchLen int) {
		litLen := litEnd - litStart
		tokLit := min(litLen, 15)
		tokMatch := 0
		if matchLen > 0 {
			tokMatch = min(matchLen-4, 15)
		}
		out = append(out, byte((tokLit<<4)|tokMatch))
		if litLen >= 15 {
			rem := litLen - 15
			for rem >= 255 {
				out = append(out, 255)
				rem -= 255
			}
			out = append(out, byte(rem))
		}
		out = append(out, src[litStart:litEnd]...)
		if matchLen > 0 {
			out = append(out, byte(matchOff), byte(matchOff>>8))
			if matchLen-4 >= 15 {
				rem := (matchLen - 4) - 15
				for rem >= 255 {
					out = append(out, 255)
					rem -= 255
				}
				out = append(out, byte(rem))
			}
		}
	}

	for i+4 <= n {
		// Look for a run of identical bytes (offset 1) of length >= 4.
		if i > 0 && src[i] == src[i-1] {
			j := i
			for j < n && src[j] == src[i-1] && j-i < 512 {
				j++
			}
			if j-i >= 4 {
				flush(i, 1, j-i)
				i = j
				litStart = i
				continue
			}
		}
		i++
	}
	if litStart < n {
		flush(n, 0, 0)
	}
	return out
}

func testBloscByteShuffle(src []byte, typeSize int) []byte {
	dst := make([]byte, len(src))
	nelems := len(src) / typeSize
	for i := range nelems {
		for s := range typeSize {
			dst[s*nelems+i] = src[i*typeSize+s]
		}
	}
	rem := nelems * typeSize
	copy(dst[rem:], src[rem:])
	return dst
}

func testBloscBitShuffle(src []byte, typeSize int) []byte {
	dst := make([]byte, len(src))
	totalElems := len(src) / typeSize
	n := (totalElems / 8) * 8
	if n > 0 {
		nbyteRow := n / 8
		for i := range n {
			for b := range typeSize {
				v := src[i*typeSize+b]
				for k := range 8 {
					if v&(1<<k) != 0 {
						dst[(b*8+k)*nbyteRow+i/8] |= 1 << (i & 7)
					}
				}
			}
		}
	}
	rem := n * typeSize
	copy(dst[rem:], src[rem:])
	return dst
}

func testEncodeZlib(src []byte) []byte {
	var b bytes.Buffer
	zw := zlib.NewWriter(&b)
	_, _ = zw.Write(src)
	_ = zw.Close()
	return b.Bytes()
}

// testEncodeBlosc builds a valid Blosc 1.x compressed buffer.
func testEncodeBlosc(src []byte, codec uint8, flags uint8, typeSize int, blockSize int) []byte {
	nbytes := len(src)
	if flags&0x02 != 0 { // MEMCPYED
		out := make([]byte, 16+nbytes)
		out[0] = 2
		out[1] = 1
		out[2] = flags | (codec << 5)
		out[3] = byte(typeSize)
		binary.LittleEndian.PutUint32(out[4:8], uint32(nbytes))
		binary.LittleEndian.PutUint32(out[8:12], uint32(blockSize))
		binary.LittleEndian.PutUint32(out[12:16], uint32(16+nbytes))
		copy(out[16:], src)
		return out
	}
	if blockSize <= 0 || blockSize > nbytes {
		blockSize = nbytes
	}
	nblocks := (nbytes + blockSize - 1) / blockSize
	bstarts := make([]int32, nblocks)
	var payload bytes.Buffer
	baseOff := 16 + nblocks*4

	doShuffle := (flags&0x01) != 0 && typeSize > 1
	doBitShuffle := (flags & 0x04) != 0
	dontSplit := (flags & 0x10) != 0

	for b := range nblocks {
		bstarts[b] = int32(baseOff + payload.Len())
		off := b * blockSize
		bsize := blockSize
		leftover := false
		if off+bsize > nbytes {
			bsize = nbytes - off
			leftover = true
		}
		block := src[off : off+bsize]
		if doShuffle {
			block = testBloscByteShuffle(block, typeSize)
		} else if doBitShuffle && bsize >= typeSize {
			block = testBloscBitShuffle(block, typeSize)
		}
		nsplits := 1
		if !dontSplit && !leftover && typeSize <= 16 && (bsize/typeSize) >= 128 {
			nsplits = typeSize
		}
		neblock := bsize / nsplits
		for s := range nsplits {
			split := block[s*neblock : (s+1)*neblock]
			var comp []byte
			switch codec {
			case 1: // LZ4
				comp = testCompressLZ4Block(split)
			case 3: // Zlib
				comp = testEncodeZlib(split)
			default:
				comp = split
			}
			if len(comp) >= neblock {
				comp = split
			}
			_ = binary.Write(&payload, binary.LittleEndian, int32(len(comp)))
			payload.Write(comp)
		}
	}
	total := baseOff + payload.Len()
	out := make([]byte, 16, total)
	out[0] = 2
	out[1] = 1
	out[2] = flags | (codec << 5)
	out[3] = byte(typeSize)
	binary.LittleEndian.PutUint32(out[4:8], uint32(nbytes))
	binary.LittleEndian.PutUint32(out[8:12], uint32(blockSize))
	binary.LittleEndian.PutUint32(out[12:16], uint32(total))
	for _, bs := range bstarts {
		var tmp [4]byte
		binary.LittleEndian.PutUint32(tmp[:], uint32(bs))
		out = append(out, tmp[:]...)
	}
	out = append(out, payload.Bytes()...)
	return out
}

type testVDBDataEncoder func(raw []byte, elemSize int) []byte

func testEncNone(raw []byte, _ int) []byte { return raw }

func testEncZip(raw []byte, _ int) []byte {
	z := testEncodeZlib(raw)
	var b bytes.Buffer
	if len(z) < len(raw) {
		_ = binary.Write(&b, binary.LittleEndian, int64(len(z)))
		b.Write(z)
	} else {
		_ = binary.Write(&b, binary.LittleEndian, -int64(len(raw)))
		b.Write(raw)
	}
	return b.Bytes()
}

func testEncBlosc(codec, flags uint8, blockSize int) testVDBDataEncoder {
	return func(raw []byte, elemSize int) []byte {
		if len(raw) == 0 {
			var z [8]byte
			return z[:]
		}
		bc := testEncodeBlosc(raw, codec, flags, elemSize, blockSize)
		var b bytes.Buffer
		_ = binary.Write(&b, binary.LittleEndian, int64(len(bc)))
		b.Write(bc)
		return b.Bytes()
	}
}

type testVDBLeafSpec struct {
	origin     render3d.OpenVDBCoord // aligned to 8
	valueMask  [8]uint64
	rawValues  []byte // full 512 values OR active-only when activeMaskMeta != 6
	maskMeta   uint8  // 0..6
	inactive0  []byte // optional for meta 2,4,5
	inactive1  []byte // optional for meta 5
	selMask    [8]uint64
	hasSelMask bool
	boolBits   [8]uint64 // for bool leaves
}

type testVDBGridSpec struct {
	uniqueName     string
	gridType       string
	instanceParent string
	compression    render3d.OpenVDBCompression
	meta           []testVDBMeta
	transformBytes []byte
	backgroundRaw  []byte
	elemSize       int // full on-disk elem size (for background/tiles/inactive)
	dataElemSize   int // readData elem size (differs when fromHalf)
	isBool         bool
	isMask         bool
	rootTiles      []struct {
		origin render3d.OpenVDBCoord
		rawVal []byte
		active bool
	}
	internal2Origin render3d.OpenVDBCoord
	internal1Index  int // 0..32767 inside internal2
	internal1Tile   *struct {
		idx    int // 0..4095 inside internal1
		rawVal []byte
		active bool
	}
	leaves  []testVDBLeafSpec
	encoder testVDBDataEncoder
}

func testTransformUniformScaleTranslate(s float64, t [3]float64) []byte {
	var w testVDBWriter
	w.str("UniformScaleTranslateMap")
	w.f64(s)
	w.f64(s)
	w.f64(s)
	w.f64(t[0])
	w.f64(t[1])
	w.f64(t[2])
	return w.buf.Bytes()
}

func testTransformAffine(m [16]float64) []byte {
	var w testVDBWriter
	w.str("AffineMap")
	for _, v := range m {
		w.f64(v)
	}
	return w.buf.Bytes()
}

func buildTestVDB(fileVer uint32, fileMeta []testVDBMeta, grids []testVDBGridSpec) []byte {
	var w testVDBWriter
	w.u64(0x0000000056444220) // magic
	w.u32(fileVer)
	w.u32(11) // lib major
	w.u32(0)  // lib minor
	w.u8(1)   // hasGridOffsets
	if fileVer < 222 {
		isComp := uint8(0)
		if len(grids) > 0 && grids[0].compression&render3d.OpenVDBCompressZip != 0 {
			isComp = 1
		}
		w.u8(isComp)
	}
	w.buf.WriteString("12345678-1234-5678-1234-567812345678") // 36-byte UUID
	w.metas(fileMeta)
	w.u32(uint32(len(grids)))

	for _, gs := range grids {
		w.str(gs.uniqueName)
		w.str(gs.gridType)
		w.str(gs.instanceParent)
		posOff := w.buf.Len()
		w.i64(0) // gridPos placeholder
		w.i64(0) // blockPos placeholder
		w.i64(0) // endPos placeholder

		gridPos := int64(w.buf.Len())
		if fileVer >= 222 {
			w.u32(uint32(gs.compression))
		}
		w.metas(gs.meta)
		if len(gs.transformBytes) > 0 {
			w.buf.Write(gs.transformBytes)
		} else {
			w.buf.Write(testTransformUniformScaleTranslate(1, [3]float64{}))
		}

		blockPos := int64(w.buf.Len())
		if gs.instanceParent == "" {
			enc := gs.encoder
			if enc == nil {
				enc = testEncNone
			}
			dataElem := gs.dataElemSize
			if dataElem == 0 {
				dataElem = gs.elemSize
			}
			// Tree topology
			w.u32(1) // bufferCount
			w.buf.Write(gs.backgroundRaw)
			w.u32(uint32(len(gs.rootTiles)))
			hasChild := len(gs.leaves) > 0 || gs.internal1Tile != nil
			if hasChild {
				w.u32(1)
			} else {
				w.u32(0)
			}
			for _, rt := range gs.rootTiles {
				w.coord(rt.origin)
				w.buf.Write(rt.rawVal)
				if rt.active {
					w.u8(1)
				} else {
					w.u8(0)
				}
			}

			if hasChild {
				w.coord(gs.internal2Origin)
				// InternalNode2 (32^3 = 32768)
				var i2ChildMask [512]uint64
				var i2ValMask [512]uint64
				i2ChildMask[gs.internal1Index>>6] |= 1 << (gs.internal1Index & 63)
				w.mask(i2ChildMask[:])
				w.mask(i2ValMask[:])
				if fileVer >= 222 {
					if gs.compression&render3d.OpenVDBCompressActiveMask != 0 {
						w.u8(0) // NO_MASK_OR_INACTIVE_VALS -> 0 active values
						if dataElem == gs.elemSize {
							w.buf.Write(enc(nil, dataElem))
						}
					} else {
						w.u8(6) // NO_MASK_AND_ALL_VALS
						raw := bytes.Repeat(gs.backgroundRaw[:dataElem], 32768)
						w.buf.Write(enc(raw, dataElem))
					}
				} else {
					raw := bytes.Repeat(gs.backgroundRaw[:dataElem], 32768-1)
					w.buf.Write(enc(raw, dataElem))
				}

				// InternalNode1 (16^3 = 4096)
				i1Origin := render3d.OpenVDBCoord{
					X: gs.internal2Origin.X + int32((gs.internal1Index>>10)&31)*128,
					Y: gs.internal2Origin.Y + int32((gs.internal1Index>>5)&31)*128,
					Z: gs.internal2Origin.Z + int32(gs.internal1Index&31)*128,
				}
				var i1ChildMask [64]uint64
				var i1ValMask [64]uint64
				leafBySlot := make(map[int]testVDBLeafSpec, len(gs.leaves))
				for _, lf := range gs.leaves {
					lx := int((lf.origin.X - i1Origin.X) / 8)
					ly := int((lf.origin.Y - i1Origin.Y) / 8)
					lz := int((lf.origin.Z - i1Origin.Z) / 8)
					slot := (lx << 8) | (ly << 4) | lz
					i1ChildMask[slot>>6] |= 1 << (slot & 63)
					leafBySlot[slot] = lf
				}
				if gs.internal1Tile != nil && gs.internal1Tile.active {
					i1ValMask[gs.internal1Tile.idx>>6] |= 1 << (gs.internal1Tile.idx & 63)
				}
				w.mask(i1ChildMask[:])
				w.mask(i1ValMask[:])
				if fileVer >= 222 {
					w.u8(6) // NO_MASK_AND_ALL_VALS
					i1Raw := make([]byte, 4096*dataElem)
					for k := range 4096 {
						copy(i1Raw[k*dataElem:], gs.backgroundRaw[:dataElem])
					}
					if gs.internal1Tile != nil {
						copy(i1Raw[gs.internal1Tile.idx*dataElem:], gs.internal1Tile.rawVal[:dataElem])
					}
					w.buf.Write(enc(i1Raw, dataElem))
				} else {
					nOff := 4096 - len(gs.leaves)
					i1Raw := make([]byte, nOff*dataElem)
					cursor := 0
					for k := range 4096 {
						if i1ChildMask[k>>6]&(1<<(k&63)) != 0 {
							continue
						}
						if gs.internal1Tile != nil && k == gs.internal1Tile.idx {
							copy(i1Raw[cursor*dataElem:], gs.internal1Tile.rawVal[:dataElem])
						} else {
							copy(i1Raw[cursor*dataElem:], gs.backgroundRaw[:dataElem])
						}
						cursor++
					}
					w.buf.Write(enc(i1Raw, dataElem))
				}

				// Leaf topology masks in ascending slot order
				var orderedLeaves []testVDBLeafSpec
				for slot := range 4096 {
					if lf, ok := leafBySlot[slot]; ok {
						w.mask(lf.valueMask[:])
						orderedLeaves = append(orderedLeaves, lf)
					}
				}

				blockPos = int64(w.buf.Len())
				// Leaf buffers in ascending slot order
				for _, lf := range orderedLeaves {
					w.mask(lf.valueMask[:])
					if gs.isMask {
						w.coord(lf.origin)
					} else if gs.isBool {
						w.coord(lf.origin)
						w.mask(lf.boolBits[:])
					} else {
						if fileVer < 222 {
							w.coord(lf.origin)
							w.u8(1) // numBuffers
						} else {
							w.u8(lf.maskMeta)
							if len(lf.inactive0) > 0 {
								w.buf.Write(lf.inactive0)
							}
							if len(lf.inactive1) > 0 {
								w.buf.Write(lf.inactive1)
							}
							if lf.hasSelMask {
								w.mask(lf.selMask[:])
							}
						}
						w.buf.Write(enc(lf.rawValues, dataElem))
					}
				}
			}
		}

		endPos := int64(w.buf.Len())
		b := w.buf.Bytes()
		binary.LittleEndian.PutUint64(b[posOff+0:], uint64(gridPos))
		binary.LittleEndian.PutUint64(b[posOff+8:], uint64(blockPos))
		binary.LittleEndian.PutUint64(b[posOff+16:], uint64(endPos))
	}
	return w.buf.Bytes()
}

func makeFloatLeafRaw(vals [512]float32) []byte {
	b := make([]byte, 512*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return b
}

func makeHalfLeafRaw(vals [512]float32) []byte {
	b := make([]byte, 512*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(b[i*2:], testFloat32ToHalf(v))
	}
	return b
}

func setBit(mask *[8]uint64, x, y, z int) int {
	off := (x << 6) | (y << 3) | z
	mask[off>>6] |= 1 << (off & 63)
	return off
}

// --- Tests ---

func TestOpenVDBSmokeDensityAndSDFLevelSetStats(t *testing.T) {
	// Smoke density grid: two leaves (one at negative coords (-8,-8,-8), one at (0,0,0)),
	// plus an active 8x8x8 tile at (8,0,0), Blosc+LZ4+ByteShuffle compressed.
	var smokeLeaf0Vals, smokeLeaf1Vals [512]float32
	var smokeMask0, smokeMask1 [8]uint64
	off0 := setBit(&smokeMask0, 7, 7, 7) // world IJK = (-1, -1, -1)
	smokeLeaf0Vals[off0] = 0.25
	off1 := setBit(&smokeMask1, 0, 0, 0) // world IJK = (0, 0, 0)
	smokeLeaf1Vals[off1] = 0.75
	off2 := setBit(&smokeMask1, 3, 2, 1) // world IJK = (3, 2, 1)
	smokeLeaf1Vals[off2] = 1.0

	var tileVal [4]byte
	binary.LittleEndian.PutUint32(tileVal[:], math.Float32bits(0.5))
	var bgZero [4]byte

	// SDF level-set grid: background +3.0, narrow-band leaf using MASK_AND_NO_INACTIVE_VALS
	// (selection mask selects between -3.0 inside and +3.0 outside) + active-mask + zlib.
	var sdfMask, sdfSelMask [8]uint64
	// Inside inactive voxel at (0,0,0) gets -bg (-3.0) via selectionMask bit ON=0 -> inactiveVal0 (-bg)!
	// In Compression.h: selectionMask.isOn(idx) ? inactiveVal1 (+bg) : inactiveVal0 (-bg).
	// Set all bits in sdfSelMask ON (outside = +bg), then clear bit for inside voxel (1,1,1) -> -bg!
	for i := range 8 {
		sdfSelMask[i] = ^uint64(0)
	}
	insideOff := (1 << 6) | (1 << 3) | 1
	sdfSelMask[insideOff>>6] &^= 1 << (insideOff & 63)

	// Two active narrow-band voxels: (2,1,1) = -0.5, (3,1,1) = +0.5
	setBit(&sdfMask, 2, 1, 1)
	setBit(&sdfMask, 3, 1, 1)
	sdfActiveBytes := make([]byte, 8)
	binary.LittleEndian.PutUint32(sdfActiveBytes[0:4], math.Float32bits(-0.5))
	binary.LittleEndian.PutUint32(sdfActiveBytes[4:8], math.Float32bits(0.5))
	var bgThree [4]byte
	binary.LittleEndian.PutUint32(bgThree[:], math.Float32bits(3.0))

	// Put smoke leaf at (-8,-8,-8) inside internal2 at (-4096,-4096,-4096), internal1 slot (31,31,31) -> origin (-128,-128,-128).
	// Wait: simpler — put both leaves inside internal2 at (0,0,0) and test negative coords in a separate root child or internal2 at (-4096,-4096,-4096).
	// Here let's put internal2 at (-4096,-4096,-4096) with internal1 index (31<<10)|(31<<5)|31 => origin (-128,-128,-128),
	// and put leaf0 at (-8,-8,-8) and leaf1 at (-16,-8,-8), plus tile at (-24,-8,-8).
	smokeGrid := testVDBGridSpec{
		uniqueName:     "density",
		gridType:       "Tree_float_5_4_3",
		compression:    render3d.OpenVDBCompressBlosc,
		meta:           []testVDBMeta{vdbMetaString("class", "fog volume"), vdbMetaString("name", "density")},
		transformBytes: testTransformUniformScaleTranslate(0.1, [3]float64{1, 2, 3}),
		backgroundRaw:  bgZero[:],
		elemSize:       4,
		internal2Origin: render3d.OpenVDBCoord{
			X: -4096, Y: -4096, Z: -4096,
		},
		internal1Index: (31 << 10) | (31 << 5) | 31, // origin (-128, -128, -128)
		internal1Tile: &struct {
			idx    int
			rawVal []byte
			active bool
		}{
			idx:    (13 << 8) | (15 << 4) | 15, // (-128+104, -128+120, -128+120) = (-24, -8, -8)
			rawVal: tileVal[:],
			active: true,
		},
		leaves: []testVDBLeafSpec{
			{
				origin:    render3d.OpenVDBCoord{X: -16, Y: -8, Z: -8},
				valueMask: smokeMask0,
				rawValues: makeFloatLeafRaw(smokeLeaf0Vals),
				maskMeta:  6,
			},
			{
				origin:    render3d.OpenVDBCoord{X: -8, Y: -8, Z: -8},
				valueMask: smokeMask1,
				rawValues: makeFloatLeafRaw(smokeLeaf1Vals),
				maskMeta:  6,
			},
		},
		encoder: testEncBlosc(1, 0x01, 4096), // LZ4 + ByteShuffle
	}

	sdfGrid := testVDBGridSpec{
		uniqueName:      "surface",
		gridType:        "Tree_float_5_4_3",
		compression:     render3d.OpenVDBCompressZip | render3d.OpenVDBCompressActiveMask,
		meta:            []testVDBMeta{vdbMetaString("class", "level set"), vdbMetaFloat("half_width", 3.0)},
		transformBytes:  testTransformUniformScaleTranslate(0.05, [3]float64{0, 0, 0}),
		backgroundRaw:   bgThree[:],
		elemSize:        4,
		internal2Origin: render3d.OpenVDBCoord{X: 0, Y: 0, Z: 0},
		internal1Index:  0,
		leaves: []testVDBLeafSpec{
			{
				origin:     render3d.OpenVDBCoord{X: 0, Y: 0, Z: 0},
				valueMask:  sdfMask,
				rawValues:  sdfActiveBytes,
				maskMeta:   3, // MASK_AND_NO_INACTIVE_VALS
				selMask:    sdfSelMask,
				hasSelMask: true,
			},
		},
		encoder: testEncZip,
	}

	raw := buildTestVDB(224, []testVDBMeta{
		vdbMetaString("creator", "Blender"),
		vdbMetaInt32("frame", 42),
		vdbMetaInt64("timestamp", 1700000000),
		vdbMetaBool("packed", true),
		vdbMetaFloat("fps", 24.0),
		vdbMetaDouble("voxel_size", 0.1),
		vdbMetaVec3i("bbox_min", [3]int32{-24, -8, -8}),
		vdbMetaVec3s("wind", [3]float32{1, 0.5, -0.25}),
		vdbMetaVec3d("origin", [3]float64{1, 2, 3}),
		vdbMetaMat4s("m4s", [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}),
		vdbMetaMat4d("m4d", [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}),
		{name: "custom_ext", typeName: "unknown_custom_type", raw: []byte{0xDE, 0xAD, 0xBE, 0xEF}},
	}, []testVDBGridSpec{smokeGrid, sdfGrid})

	// Test LoadOpenVDBBytes, LoadOpenVDB, and LoadOpenVDBFS.
	vdb, err := render3d.LoadOpenVDBBytes(raw)
	if err != nil {
		t.Fatalf("LoadOpenVDBBytes: %v", err)
	}
	if _, err := render3d.LoadOpenVDB(bytes.NewReader(raw)); err != nil {
		t.Fatalf("LoadOpenVDB: %v", err)
	}
	fsys := fstest.MapFS{"vol/smoke.vdb": &fstest.MapFile{Data: raw}}
	if _, err := render3d.LoadOpenVDBFS(fsys, "vol/smoke.vdb"); err != nil {
		t.Fatalf("LoadOpenVDBFS: %v", err)
	}

	if vdb.FileVersion != 224 || vdb.LibraryMajor != 11 || !vdb.HasGridOffsets {
		t.Fatalf("header = (v=%d lib=%d.%d offsets=%v), want (224, 11.0, true)", vdb.FileVersion, vdb.LibraryMajor, vdb.LibraryMinor, vdb.HasGridOffsets)
	}
	if vdb.UUID != "12345678-1234-5678-1234-567812345678" {
		t.Fatalf("UUID = %q", vdb.UUID)
	}
	if s, ok := vdb.Metadata["creator"].StringValue(); !ok || s != "Blender" {
		t.Fatalf("creator metadata = %q, %v", s, ok)
	}
	if iv, ok := vdb.Metadata["frame"].Int64Value(); !ok || iv != 42 {
		t.Fatalf("frame metadata = %d, %v", iv, ok)
	}
	if fv, ok := vdb.Metadata["voxel_size"].Float64Value(); !ok || fv != 0.1 {
		t.Fatalf("voxel_size metadata = %v, %v", fv, ok)
	}
	if custom, ok := vdb.Metadata["custom_ext"]; !ok || custom.Value != nil || !bytes.Equal(custom.Raw, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("unknown metadata not preserved safely: %+v", custom)
	}

	// Verify smoke density grid values and vdb_print-equivalent stats.
	dg := vdb.Grid("density")
	if dg == nil {
		t.Fatalf("missing density grid; names=%v", vdb.GridNames())
	}
	if got := dg.Value(-9, -1, -1); got != 0.25 {
		t.Fatalf("density(-9,-1,-1) = %v, want 0.25", got)
	}
	if got := dg.Value(-8, -8, -8); got != 0.75 {
		t.Fatalf("density(-8,-8,-8) = %v, want 0.75", got)
	}
	if got := dg.Value(-5, -6, -7); got != 1.0 {
		t.Fatalf("density(-5,-6,-7) = %v, want 1.0", got)
	}
	if got := dg.Value(-20, -4, -3); got != 0.5 || !dg.IsActive(-20, -4, -3) {
		t.Fatalf("density tile(-20,-4,-3) = (%v, %v), want (0.5, true)", got, dg.IsActive(-20, -4, -3))
	}
	if got := dg.Value(100, 100, 100); got != 0 || dg.IsActive(100, 100, 100) {
		t.Fatalf("density background = (%v, %v), want (0, false)", got, dg.IsActive(100, 100, 100))
	}

	st := dg.Stats()
	// 3 active leaf voxels + 1 active 8x8x8 tile (512 voxels) = 515 active voxels.
	if st.ActiveVoxels != 515 || st.ActiveTiles != 1 || st.LeafCount != 2 {
		t.Fatalf("smoke stats = %+v, want ActiveVoxels=515 ActiveTiles=1 LeafCount=2", st)
	}
	if !st.HasMinMax || st.MinValue != 0.25 || st.MaxValue != 1.0 {
		t.Fatalf("smoke min/max = (%v, %v, %v), want (0.25, 1.0, true)", st.MinValue, st.MaxValue, st.HasMinMax)
	}
	if st.Bounds.Min != (render3d.OpenVDBCoord{X: -24, Y: -8, Z: -8}) || st.Bounds.Max != (render3d.OpenVDBCoord{X: -5, Y: -1, Z: -1}) {
		t.Fatalf("smoke bounds = %+v, want [-24,-8,-8]..[-5,-1,-1]", st.Bounds)
	}

	// Verify UniformScaleTranslateMap transform: index (10, 20, 30) -> world (2, 4, 6).
	m := dg.Transform()
	p := m.TransformPoint(math3d.Vec3{X: 10, Y: 20, Z: 30})
	if math.Abs(float64(p.X-2)) > 1e-5 || math.Abs(float64(p.Y-4)) > 1e-5 || math.Abs(float64(p.Z-6)) > 1e-5 {
		t.Fatalf("transform(10,20,30) = %v, want (2,4,6)", p)
	}

	// Verify SDF level-set grid: active narrow band + inside (-3.0) + outside (+3.0).
	sg := vdb.Grid("surface")
	if sg == nil {
		t.Fatal("missing surface grid")
	}
	if sg.Background() != 3.0 {
		t.Fatalf("surface background = %v, want 3.0", sg.Background())
	}
	if got := sg.Value(1, 1, 1); got != -3.0 || sg.IsActive(1, 1, 1) {
		t.Fatalf("surface inside inactive(1,1,1) = (%v, %v), want (-3.0, false)", got, sg.IsActive(1, 1, 1))
	}
	if got := sg.Value(0, 0, 0); got != 3.0 || sg.IsActive(0, 0, 0) {
		t.Fatalf("surface outside inactive(0,0,0) = (%v, %v), want (3.0, false)", got, sg.IsActive(0, 0, 0))
	}
	if got := sg.Value(2, 1, 1); got != -0.5 || !sg.IsActive(2, 1, 1) {
		t.Fatalf("surface active(2,1,1) = (%v, %v), want (-0.5, true)", got, sg.IsActive(2, 1, 1))
	}
	if got := sg.Value(3, 1, 1); got != 0.5 || !sg.IsActive(3, 1, 1) {
		t.Fatalf("surface active(3,1,1) = (%v, %v), want (0.5, true)", got, sg.IsActive(3, 1, 1))
	}
	sst := sg.Stats()
	if sst.ActiveVoxels != 2 || sst.MinValue != -0.5 || sst.MaxValue != 0.5 {
		t.Fatalf("surface stats = %+v, want ActiveVoxels=2 Min=-0.5 Max=0.5", sst)
	}
}

func TestOpenVDBTreeTypesCompressionsTransformsAndInstancing(t *testing.T) {
	// 1. HalfFloat native (v225), Blosc+Zlib+BitShuffle
	var halfVals [512]float32
	var halfMask [8]uint64
	halfVals[setBit(&halfMask, 1, 2, 3)] = 1.5
	var bgHalf [2]byte

	// 2. Float saved as half via metadata (Blosc MEMCPYED)
	var floatHalfVals [512]float32
	var floatHalfMask [8]uint64
	floatHalfVals[setBit(&floatHalfMask, 4, 5, 6)] = 2.25
	var bgFloat [4]byte

	// 3. Vec3s grid (uncompressed) + AffineMap transform
	var vec3Mask [8]uint64
	vec3Off := setBit(&vec3Mask, 2, 3, 4)
	vec3Raw := make([]byte, 512*12)
	binary.LittleEndian.PutUint32(vec3Raw[vec3Off*12+0:], math.Float32bits(1.25))
	binary.LittleEndian.PutUint32(vec3Raw[vec3Off*12+4:], math.Float32bits(-2.5))
	binary.LittleEndian.PutUint32(vec3Raw[vec3Off*12+8:], math.Float32bits(3.75))
	var bgVec3 [12]byte

	// 4. Bool grid + NonlinearFrustumMap
	var boolMask, boolBits [8]uint64
	offB := setBit(&boolMask, 0, 1, 2)
	boolBits[offB>>6] |= 1 << (offB & 63)
	var frustumW testVDBWriter
	frustumW.str("NonlinearFrustumMap")
	for range 6 {
		frustumW.f64(0)
	}
	frustumW.f64(0.5)  // taper
	frustumW.f64(10.0) // depth
	frustumW.str("ScaleMap")
	frustumW.f64(2)
	frustumW.f64(3)
	frustumW.f64(4)

	// 5. Mask grid + TranslationMap
	var maskLeafMask [8]uint64
	setBit(&maskLeafMask, 5, 6, 7)
	var transW testVDBWriter
	transW.str("TranslationMap")
	transW.f64(5)
	transW.f64(-2)
	transW.f64(9)

	// 6. Instance grid sharing "vel" tree with unique name suffix 0x1e
	affine := [16]float64{
		2, 0, 0, 0,
		0, 2, 0, 0,
		0, 0, 2, 0,
		10, 20, 30, 1,
	}

	raw := buildTestVDB(225, nil, []testVDBGridSpec{
		{
			uniqueName:    "half_native",
			gridType:      "Tree_HalfFloat_5_4_3",
			compression:   render3d.OpenVDBCompressBlosc,
			backgroundRaw: bgHalf[:],
			elemSize:      2,
			leaves:        []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: halfMask, rawValues: makeHalfLeafRaw(halfVals), maskMeta: 6}},
			encoder:       testEncBlosc(3, 0x04, 1024), // Zlib + BitShuffle
		},
		{
			uniqueName:    "float_as_half",
			gridType:      "Tree_float_5_4_3",
			compression:   render3d.OpenVDBCompressBlosc,
			meta:          []testVDBMeta{vdbMetaBool("is_saved_as_half_float", true)},
			backgroundRaw: bgFloat[:],
			elemSize:      4,
			dataElemSize:  2,
			leaves:        []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: floatHalfMask, rawValues: makeHalfLeafRaw(floatHalfVals), maskMeta: 6}},
			encoder:       testEncBlosc(1, 0x02, 1024), // MEMCPYED
		},
		{
			uniqueName:     "vel",
			gridType:       "Tree_vec3s_5_4_3",
			compression:    render3d.OpenVDBCompressNone,
			transformBytes: testTransformAffine(affine),
			backgroundRaw:  bgVec3[:],
			elemSize:       12,
			leaves:         []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: vec3Mask, rawValues: vec3Raw, maskMeta: 6}},
		},
		{
			uniqueName:     "vel\x1e[1]",
			gridType:       "Tree_vec3s_5_4_3",
			instanceParent: "vel",
			compression:    render3d.OpenVDBCompressNone,
		},
		{
			uniqueName:     "flags",
			gridType:       "Tree_bool_5_4_3",
			compression:    render3d.OpenVDBCompressNone,
			transformBytes: frustumW.buf.Bytes(),
			backgroundRaw:  []byte{0},
			elemSize:       1,
			isBool:         true,
			leaves:         []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: boolMask, boolBits: boolBits}},
		},
		{
			uniqueName:     "active_mask",
			gridType:       "Tree_mask_5_4_3",
			compression:    render3d.OpenVDBCompressNone,
			transformBytes: transW.buf.Bytes(),
			backgroundRaw:  []byte{0},
			elemSize:       1,
			isMask:         true,
			leaves:         []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: maskLeafMask}},
		},
	})

	vdb, err := render3d.LoadOpenVDBBytes(raw)
	if err != nil {
		t.Fatalf("LoadOpenVDBBytes: %v", err)
	}
	if len(vdb.Grids) != 6 {
		t.Fatalf("len(Grids) = %d, want 6", len(vdb.Grids))
	}

	if got := vdb.Grid("half_native").Value(1, 2, 3); got != 1.5 {
		t.Fatalf("half_native(1,2,3) = %v, want 1.5", got)
	}
	if got := vdb.Grid("float_as_half").Value(4, 5, 6); got != 2.25 {
		t.Fatalf("float_as_half(4,5,6) = %v, want 2.25", got)
	}
	vel := vdb.Grid("vel")
	if got := vel.ValueVec3(2, 3, 4); got != [3]float32{1.25, -2.5, 3.75} {
		t.Fatalf("vel(2,3,4) = %v, want [1.25 -2.5 3.75]", got)
	}
	wp := vel.Transform().TransformPoint(math3d.Vec3{X: 1, Y: 2, Z: 3})
	if wp != (math3d.Vec3{X: 12, Y: 24, Z: 36}) {
		t.Fatalf("AffineMap(1,2,3) = %v, want (12,24,36)", wp)
	}
	inst := vdb.Grid("vel\x1e[1]")
	if inst == nil || inst.Name != "vel" || inst.ValueVec3(2, 3, 4) != [3]float32{1.25, -2.5, 3.75} {
		t.Fatalf("instanced grid = %+v", inst)
	}
	fg := vdb.Grid("flags")
	if fg.Value(0, 1, 2) != 1 || fg.Value(0, 0, 0) != 0 || fg.TransformInfo.FrustumTaper != 0.5 || fg.TransformInfo.FrustumDepth != 10.0 {
		t.Fatalf("bool/frustum grid mismatch: val=%v taper=%v depth=%v", fg.Value(0, 1, 2), fg.TransformInfo.FrustumTaper, fg.TransformInfo.FrustumDepth)
	}
	mg := vdb.Grid("active_mask")
	if mg.Value(5, 6, 7) != 1 || !mg.IsActive(5, 6, 7) || mg.Value(0, 0, 0) != 0 {
		t.Fatalf("mask grid mismatch")
	}
}

func TestOpenVDBDensifyAndLiveGPUUpload3D(t *testing.T) {
	// Create a 4x3x2 active region with distinct values per (x,y,z) to verify
	// OpenVDB Z-fastest -> GPU 3D texture X-fastest layout conversion.
	var vals [512]float32
	var mask [8]uint64
	for z := range 2 {
		for y := range 3 {
			for x := range 4 {
				off := setBit(&mask, x, y, z)
				vals[off] = float32(x + 4*(y+3*z) + 1) // 1..24
			}
		}
	}
	var bg [4]byte
	raw := buildTestVDB(224, nil, []testVDBGridSpec{
		{
			uniqueName:    "smoke",
			gridType:      "Tree_float_5_4_3",
			compression:   render3d.OpenVDBCompressZip,
			backgroundRaw: bg[:],
			elemSize:      4,
			leaves:        []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: mask, rawValues: makeFloatLeafRaw(vals), maskMeta: 6}},
			encoder:       testEncZip,
		},
	})

	vdb, err := render3d.LoadOpenVDBBytes(raw)
	if err != nil {
		t.Fatalf("LoadOpenVDBBytes: %v", err)
	}
	g := vdb.Grid("smoke")

	dense, dims, err := g.DensifyFloat32(nil)
	if err != nil {
		t.Fatalf("DensifyFloat32: %v", err)
	}
	if dims != [3]int{4, 3, 2} || len(dense) != 24 {
		t.Fatalf("dims=%v len=%d, want [4 3 2] len=24", dims, len(dense))
	}
	for i, v := range dense {
		if v != float32(i+1) {
			t.Fatalf("dense[%d] = %v, want %v", i, v, float32(i+1))
		}
	}

	// Explicit sub-box densification.
	sub := &render3d.OpenVDBBounds{
		Min: render3d.OpenVDBCoord{X: 1, Y: 1, Z: 0},
		Max: render3d.OpenVDBCoord{X: 2, Y: 2, Z: 1},
	}
	subVals, subDims, err := g.DensifyFloat32(sub)
	if err != nil || subDims != [3]int{2, 2, 2} || len(subVals) != 8 {
		t.Fatalf("sub DensifyFloat32: dims=%v len=%d err=%v", subDims, len(subVals), err)
	}
	if subVals[0] != g.Value(1, 1, 0) || subVals[7] != g.Value(2, 2, 1) {
		t.Fatalf("sub values mismatch: first=%v last=%v", subVals[0], subVals[7])
	}

	// R16F CPU pack + FogVolumeDensityGrid integration.
	r16f, r16Dims, err := g.DensifyR16F(nil)
	if err != nil || r16Dims != [3]int{4, 3, 2} || len(r16f) != 48 {
		t.Fatalf("DensifyR16F: dims=%v len=%d err=%v", r16Dims, len(r16f), err)
	}
	fogGrid, err := g.DensifyFogVolumeDensityGrid(nil, 0, 0)
	if err != nil {
		t.Fatalf("DensifyFogVolumeDensityGrid: %v", err)
	}
	if err := fogGrid.Validate(); err != nil {
		t.Fatalf("fogGrid.Validate: %v", err)
	}
	if fogGrid.Density[0] != 0 || fogGrid.Density[23] != 1 {
		t.Fatalf("fogGrid normalized endpoints = (%v, %v), want (0, 1)", fogGrid.Density[0], fogGrid.Density[23])
	}

	// Live GPU 3D texture uploads via UploadTexture3D and UploadOpenVDBTexture3D.
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	scope := core.NewRoot(core.RootOptions{})
	defer scope.Dispose()

	for _, format := range []gpu.TextureFormat{
		gpu.FormatR8Unorm,
		gpu.FormatRGBA16Float,
		gpu.FormatR32Float,
	} {
		desc, err := g.DensifyTexture3DDesc(render3d.OpenVDBDensifyOptions{
			Label:  "test.vdb." + format.String(),
			Format: format,
		})
		if err != nil {
			t.Fatalf("DensifyTexture3DDesc(%s): %v", format, err)
		}
		if !dev.SupportsFormat(format) {
			continue
		}
		tex, err := render3d.UploadTexture3D(scope, dev, desc)
		if err != nil {
			t.Fatalf("UploadTexture3D(%s): %v", format, err)
		}
		if !tex.Valid() || tex.Width() != 4 || tex.Height() != 3 || tex.Depth() != 2 || tex.Format() != format {
			t.Fatalf("uploaded %s tex mismatch: %dx%dx%d valid=%v", format, tex.Width(), tex.Height(), tex.Depth(), tex.Valid())
		}
		if err := tex.Close(); err != nil {
			t.Fatalf("tex.Close(%s): %v", format, err)
		}
	}

	tex2, err := render3d.UploadOpenVDBTexture3D(scope, dev, g, render3d.OpenVDBDensifyOptions{
		Format: gpu.FormatR8Unorm,
	})
	if err != nil {
		t.Fatalf("UploadOpenVDBTexture3D: %v", err)
	}
	defer tex2.Close()
	if !tex2.Valid() || tex2.Width() != 4 {
		t.Fatalf("UploadOpenVDBTexture3D invalid handle")
	}
}

func TestOpenVDBMalformedTruncatedAndSecurityBounds(t *testing.T) {
	// 1. Nil / empty / bad magic / unsupported version
	if _, err := render3d.LoadOpenVDB(nil); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("nil reader err = %v", err)
	}
	if _, err := render3d.LoadOpenVDBFS(nil, "a.vdb"); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("nil fs err = %v", err)
	}
	if _, err := render3d.LoadOpenVDBBytes(nil); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("empty bytes err = %v", err)
	}
	if _, err := render3d.LoadOpenVDBBytes([]byte("NOTAVDB!")); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("bad magic err = %v", err)
	}

	for _, badVer := range []uint32{210, 219, 226, 999} {
		var w testVDBWriter
		w.u64(0x0000000056444220)
		w.u32(badVer)
		if _, err := render3d.LoadOpenVDBBytes(w.buf.Bytes()); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
			t.Fatalf("version %d err = %v, want ErrInvalidOpenVDB", badVer, err)
		}
	}

	// 2. Hostile huge counts (must reject immediately without OOM or panic)
	makeHostileHeader := func(metaCount, gridCount uint32) []byte {
		var w testVDBWriter
		w.u64(0x0000000056444220)
		w.u32(224)
		w.u32(11)
		w.u32(0)
		w.u8(1)
		w.buf.WriteString("12345678-1234-5678-1234-567812345678")
		w.u32(metaCount)
		if metaCount == 0 {
			w.u32(gridCount)
		}
		return w.buf.Bytes()
	}
	if _, err := render3d.LoadOpenVDBBytes(makeHostileHeader(0xFFFFFFFF, 0)); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("huge metadata count err = %v", err)
	}
	if _, err := render3d.LoadOpenVDBBytes(makeHostileHeader(0, 0xFFFFFFFF)); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("huge grid count err = %v", err)
	}

	// 3. Unsupported Blosc codec (Zstd = codec 4) returns clear typed error
	var bg [4]byte
	var m [8]uint64
	setBit(&m, 0, 0, 0)
	var v [512]float32
	vdbZstd := buildTestVDB(224, nil, []testVDBGridSpec{
		{
			uniqueName:    "zstd_grid",
			gridType:      "Tree_float_5_4_3",
			compression:   render3d.OpenVDBCompressBlosc,
			backgroundRaw: bg[:],
			elemSize:      4,
			leaves:        []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: m, rawValues: makeFloatLeafRaw(v), maskMeta: 6}},
			encoder:       testEncBlosc(4, 0x01, 2048), // Zstd
		},
	})
	if _, err := render3d.LoadOpenVDBBytes(vdbZstd); !errors.Is(err, render3d.ErrInvalidOpenVDB) || !strings.Contains(err.Error(), "zstd") {
		t.Fatalf("zstd codec err = %v, want ErrInvalidOpenVDB mentioning zstd", err)
	}

	// 4. Truncation sweep over a valid VDB: every prefix [0..len-1] must return ErrInvalidOpenVDB with zero panics.
	validVDB := buildTestVDB(224, []testVDBMeta{vdbMetaString("k", "v")}, []testVDBGridSpec{
		{
			uniqueName:    "d",
			gridType:      "Tree_float_5_4_3",
			compression:   render3d.OpenVDBCompressZip,
			backgroundRaw: bg[:],
			elemSize:      4,
			leaves:        []testVDBLeafSpec{{origin: render3d.OpenVDBCoord{}, valueMask: m, rawValues: makeFloatLeafRaw(v), maskMeta: 6}},
			encoder:       testEncZip,
		},
	})
	// Check every single prefix for header/descriptor/topology and sampled prefixes across body.
	for cut := range len(validVDB) {
		if cut > 256 && cut < len(validVDB)-64 && cut%17 != 0 {
			continue
		}
		if _, err := render3d.LoadOpenVDBBytes(validVDB[:cut]); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
			t.Fatalf("truncated at %d/%d: err = %v, want ErrInvalidOpenVDB", cut, len(validVDB), err)
		}
	}

	// 5. Densification bounds validation
	parsed, err := render3d.LoadOpenVDBBytes(validVDB)
	if err != nil {
		t.Fatalf("validVDB: %v", err)
	}
	g := parsed.Grid("d")
	if _, _, err := g.DensifyFloat32(&render3d.OpenVDBBounds{Empty: true}); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("empty bounds err = %v", err)
	}
	if _, _, err := g.DensifyFloat32(&render3d.OpenVDBBounds{
		Min: render3d.OpenVDBCoord{X: 0, Y: 0, Z: 0},
		Max: render3d.OpenVDBCoord{X: 1000, Y: 1000, Z: 1000},
	}); !errors.Is(err, render3d.ErrInvalidOpenVDB) {
		t.Fatalf("oversized bounds err = %v", err)
	}
}
