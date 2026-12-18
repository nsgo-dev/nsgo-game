// Package glb frames JSON and binary chunks into a binary glTF 2.0 (.glb) container and provides a shared buffer-view and accessor builder for GLB encoders.
package glb

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// Magic is the 4-byte little-endian ASCII "glTF" GLB container magic.
	Magic uint32 = 0x46546C67
	// Version2 is the glTF 2.0 binary container version.
	Version2 uint32 = 2
	// ChunkJSON is the 4-byte little-endian ASCII "JSON" chunk type.
	ChunkJSON uint32 = 0x4E4F534A
	// ChunkBIN is the 4-byte little-endian ASCII "BIN\0" chunk type.
	ChunkBIN uint32 = 0x004E4942
	// HeaderLen is the byte length of the GLB container header.
	HeaderLen = 12
	// ChunkHdrLen is the byte length of each GLB chunk header.
	ChunkHdrLen = 8
	// MaxSize is the maximum encoded GLB size permitted by Write and Encode.
	MaxSize = 1<<31 - 1

	// TargetArrayBuffer is glTF 2.0 ARRAY_BUFFER (vertex attributes).
	TargetArrayBuffer = 34962
	// TargetElementArrayBuffer is glTF 2.0 ELEMENT_ARRAY_BUFFER (indices).
	TargetElementArrayBuffer = 34963

	// ComponentUnsignedShort is glTF 2.0 UNSIGNED_SHORT (uint16).
	ComponentUnsignedShort = 5123
	// ComponentUnsignedInt is glTF 2.0 UNSIGNED_INT (uint32).
	ComponentUnsignedInt = 5125
	// ComponentFloat is glTF 2.0 FLOAT (float32).
	ComponentFloat = 5126

	// ModeTriangles is glTF 2.0 TRIANGLES primitive topology.
	ModeTriangles = 4
)

// Buffer describes a glTF 2.0 buffer object.
type Buffer struct {
	ByteLength int `json:"byteLength"`
}

// BufferView describes a glTF 2.0 bufferView object.
type BufferView struct {
	Buffer     int `json:"buffer"`
	ByteOffset int `json:"byteOffset"`
	ByteLength int `json:"byteLength"`
	Target     int `json:"target,omitempty"`
}

// Accessor describes a glTF 2.0 accessor object.
type Accessor struct {
	BufferView    int       `json:"bufferView"`
	ComponentType int       `json:"componentType"`
	Count         int       `json:"count"`
	Type          string    `json:"type"`
	Min           []float32 `json:"min,omitempty"`
	Max           []float32 `json:"max,omitempty"`
}

// BufferBuilder packs 4-byte-aligned binary slices into a single glTF buffer 0 and records their bufferViews and accessors in insertion order.
type BufferBuilder struct {
	bin         bytes.Buffer
	bufferViews []BufferView
	accessors   []Accessor
}

func (b *BufferBuilder) align4() {
	for b.bin.Len()%4 != 0 {
		b.bin.WriteByte(0)
	}
}

// AddBufferView appends data at a 4-byte-aligned offset in buffer 0 and returns the new bufferView index.
func (b *BufferBuilder) AddBufferView(data []byte, target int) int {
	b.align4()
	off := b.bin.Len()
	b.bin.Write(data)
	idx := len(b.bufferViews)
	b.bufferViews = append(b.bufferViews, BufferView{
		Buffer:     0,
		ByteOffset: off,
		ByteLength: len(data),
		Target:     target,
	})
	return idx
}

// AddScalars writes a FLOAT SCALAR accessor and returns its accessor index. When withMinMax is true and vals is non-empty, accessor min and max are populated.
func (b *BufferBuilder) AddScalars(vals []float32, target int, withMinMax bool) int {
	buf := make([]byte, len(vals)*4)
	var minV, maxV float32
	for i, v := range vals {
		v = canonFloat32(v)
		if i == 0 {
			minV, maxV = v, v
		} else {
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	bv := b.AddBufferView(buf, target)
	acc := Accessor{
		BufferView:    bv,
		ComponentType: ComponentFloat,
		Count:         len(vals),
		Type:          "SCALAR",
	}
	if withMinMax && len(vals) > 0 {
		acc.Min = []float32{minV}
		acc.Max = []float32{maxV}
	}
	idx := len(b.accessors)
	b.accessors = append(b.accessors, acc)
	return idx
}

// AddVec2 writes a FLOAT VEC2 accessor and returns its accessor index.
func (b *BufferBuilder) AddVec2(vals []math3d.Vec2, target int) int {
	buf := make([]byte, len(vals)*8)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[i*8+0:], math.Float32bits(canonFloat32(v.X)))
		binary.LittleEndian.PutUint32(buf[i*8+4:], math.Float32bits(canonFloat32(v.Y)))
	}
	bv := b.AddBufferView(buf, target)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, Accessor{
		BufferView:    bv,
		ComponentType: ComponentFloat,
		Count:         len(vals),
		Type:          "VEC2",
	})
	return idx
}

// AddVec3 writes a FLOAT VEC3 accessor and returns its accessor index. When withMinMax is true and vals is non-empty, accessor min and max are populated.
func (b *BufferBuilder) AddVec3(vals []math3d.Vec3, target int, withMinMax bool) int {
	buf := make([]byte, len(vals)*12)
	var minP, maxP math3d.Vec3
	for i, p := range vals {
		p.X = canonFloat32(p.X)
		p.Y = canonFloat32(p.Y)
		p.Z = canonFloat32(p.Z)
		if i == 0 {
			minP, maxP = p, p
		} else {
			if p.X < minP.X {
				minP.X = p.X
			}
			if p.Y < minP.Y {
				minP.Y = p.Y
			}
			if p.Z < minP.Z {
				minP.Z = p.Z
			}
			if p.X > maxP.X {
				maxP.X = p.X
			}
			if p.Y > maxP.Y {
				maxP.Y = p.Y
			}
			if p.Z > maxP.Z {
				maxP.Z = p.Z
			}
		}
		binary.LittleEndian.PutUint32(buf[i*12+0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(buf[i*12+4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(buf[i*12+8:], math.Float32bits(p.Z))
	}
	bv := b.AddBufferView(buf, target)
	acc := Accessor{
		BufferView:    bv,
		ComponentType: ComponentFloat,
		Count:         len(vals),
		Type:          "VEC3",
	}
	if withMinMax && len(vals) > 0 {
		acc.Min = []float32{minP.X, minP.Y, minP.Z}
		acc.Max = []float32{maxP.X, maxP.Y, maxP.Z}
	}
	idx := len(b.accessors)
	b.accessors = append(b.accessors, acc)
	return idx
}

// AddVec4 writes a FLOAT VEC4 accessor, such as COLOR_0 linear RGBA colors, and returns its accessor index.
func (b *BufferBuilder) AddVec4(vals []math3d.Vec4, target int) int {
	buf := make([]byte, len(vals)*16)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[i*16+0:], math.Float32bits(canonFloat32(v.X)))
		binary.LittleEndian.PutUint32(buf[i*16+4:], math.Float32bits(canonFloat32(v.Y)))
		binary.LittleEndian.PutUint32(buf[i*16+8:], math.Float32bits(canonFloat32(v.Z)))
		binary.LittleEndian.PutUint32(buf[i*16+12:], math.Float32bits(canonFloat32(v.W)))
	}
	bv := b.AddBufferView(buf, target)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, Accessor{
		BufferView:    bv,
		ComponentType: ComponentFloat,
		Count:         len(vals),
		Type:          "VEC4",
	})
	return idx
}

// AddQuats writes a FLOAT VEC4 accessor in glTF [x, y, z, w] order and returns its accessor index.
func (b *BufferBuilder) AddQuats(vals []math3d.Quat, target int) int {
	buf := make([]byte, len(vals)*16)
	for i, q := range vals {
		binary.LittleEndian.PutUint32(buf[i*16+0:], math.Float32bits(canonFloat32(q.X)))
		binary.LittleEndian.PutUint32(buf[i*16+4:], math.Float32bits(canonFloat32(q.Y)))
		binary.LittleEndian.PutUint32(buf[i*16+8:], math.Float32bits(canonFloat32(q.Z)))
		binary.LittleEndian.PutUint32(buf[i*16+12:], math.Float32bits(canonFloat32(q.W)))
	}
	bv := b.AddBufferView(buf, target)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, Accessor{
		BufferView:    bv,
		ComponentType: ComponentFloat,
		Count:         len(vals),
		Type:          "VEC4",
	})
	return idx
}

// AddIndicesUint32 writes a SCALAR UNSIGNED_INT index accessor with TargetElementArrayBuffer and returns its accessor index.
func (b *BufferBuilder) AddIndicesUint32(indices []uint32) int {
	buf := make([]byte, len(indices)*4)
	for i, idx := range indices {
		binary.LittleEndian.PutUint32(buf[i*4:], idx)
	}
	bv := b.AddBufferView(buf, TargetElementArrayBuffer)
	accIdx := len(b.accessors)
	b.accessors = append(b.accessors, Accessor{
		BufferView:    bv,
		ComponentType: ComponentUnsignedInt,
		Count:         len(indices),
		Type:          "SCALAR",
	})
	return accIdx
}

// AddIndicesCompact writes a SCALAR index accessor using UNSIGNED_SHORT when vertexCount <= math.MaxUint16 and UNSIGNED_INT otherwise.
func (b *BufferBuilder) AddIndicesCompact(indices []uint32, vertexCount int) int {
	var buf []byte
	compType := ComponentUnsignedInt
	if vertexCount <= math.MaxUint16 {
		compType = ComponentUnsignedShort
		buf = make([]byte, len(indices)*2)
		for i, idx := range indices {
			binary.LittleEndian.PutUint16(buf[i*2:], uint16(idx))
		}
	} else {
		buf = make([]byte, len(indices)*4)
		for i, idx := range indices {
			binary.LittleEndian.PutUint32(buf[i*4:], idx)
		}
	}
	bv := b.AddBufferView(buf, TargetElementArrayBuffer)
	accIdx := len(b.accessors)
	b.accessors = append(b.accessors, Accessor{
		BufferView:    bv,
		ComponentType: compType,
		Count:         len(indices),
		Type:          "SCALAR",
	})
	return accIdx
}

// Bytes pads buffer 0 to a 4-byte boundary and returns its contents.
func (b *BufferBuilder) Bytes() []byte {
	b.align4()
	return b.bin.Bytes()
}

// BufferViews returns the recorded buffer views in insertion order.
func (b *BufferBuilder) BufferViews() []BufferView {
	return b.bufferViews
}

// Accessors returns the recorded accessors in insertion order.
func (b *BufferBuilder) Accessors() []Accessor {
	return b.accessors
}

// Buffers returns the glTF buffers slice for buffer 0, or nil when no binary bytes were written.
func (b *BufferBuilder) Buffers() []Buffer {
	data := b.Bytes()
	if len(data) == 0 {
		return nil
	}
	return []Buffer{{ByteLength: len(data)}}
}

func canonFloat32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

// Write writes a 4-byte-aligned binary glTF 2.0 (.glb) container holding jsonChunk and optional binChunk to w. jsonChunk is padded with ASCII spaces (0x20) and binChunk is padded with zero bytes (0x00). When binChunk is empty, the BIN chunk is omitted per the glTF 2.0 specification.
func Write(w io.Writer, jsonChunk, binChunk []byte) error {
	if w == nil {
		return errors.New("glb: nil writer")
	}
	totalLen, jsonLen, jsonPad, binLen, binPad, err := framedLengths(len(jsonChunk), len(binChunk))
	if err != nil {
		return err
	}

	var hdr [HeaderLen + ChunkHdrLen]byte
	binary.LittleEndian.PutUint32(hdr[0:4], Magic)
	binary.LittleEndian.PutUint32(hdr[4:8], Version2)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(totalLen))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(jsonLen))
	binary.LittleEndian.PutUint32(hdr[16:20], ChunkJSON)
	if err := writeFull(w, hdr[:]); err != nil {
		return err
	}
	if err := writeFull(w, jsonChunk); err != nil {
		return err
	}
	if jsonPad > 0 {
		spaces := [3]byte{' ', ' ', ' '}
		if err := writeFull(w, spaces[:jsonPad]); err != nil {
			return err
		}
	}
	if binLen > 0 {
		var binHdr [ChunkHdrLen]byte
		binary.LittleEndian.PutUint32(binHdr[0:4], uint32(binLen))
		binary.LittleEndian.PutUint32(binHdr[4:8], ChunkBIN)
		if err := writeFull(w, binHdr[:]); err != nil {
			return err
		}
		if err := writeFull(w, binChunk); err != nil {
			return err
		}
		if binPad > 0 {
			var zeros [3]byte
			if err := writeFull(w, zeros[:binPad]); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeFull(w io.Writer, p []byte) error {
	n, err := w.Write(p)
	if err != nil {
		return err
	}
	if n != len(p) {
		return io.ErrShortWrite
	}
	return nil
}

// Encode frames jsonChunk and optional binChunk into a newly allocated binary glTF 2.0 (.glb) byte slice.
func Encode(jsonChunk, binChunk []byte) ([]byte, error) {
	totalLen, _, _, _, _, err := framedLengths(len(jsonChunk), len(binChunk))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(totalLen)
	if err := Write(&buf, jsonChunk, binChunk); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func framedLengths(rawJSON, rawBIN int) (totalLen, jsonLen, jsonPad, binLen, binPad int, err error) {
	if rawJSON <= 0 {
		return 0, 0, 0, 0, 0, errors.New("glb: empty JSON chunk")
	}
	jsonPad = (4 - rawJSON%4) % 4
	if rawJSON > MaxSize-HeaderLen-ChunkHdrLen-jsonPad {
		return 0, 0, 0, 0, 0, fmt.Errorf("glb: encoded GLB exceeds maximum size (%d bytes)", MaxSize)
	}
	jsonLen = rawJSON + jsonPad
	totalLen = HeaderLen + ChunkHdrLen + jsonLen
	if rawBIN > 0 {
		binPad = (4 - rawBIN%4) % 4
		if rawBIN > MaxSize-totalLen-ChunkHdrLen-binPad {
			return 0, 0, 0, 0, 0, fmt.Errorf("glb: encoded GLB exceeds maximum size (%d bytes)", MaxSize)
		}
		binLen = rawBIN + binPad
		totalLen += ChunkHdrLen + binLen
	}
	return totalLen, jsonLen, jsonPad, binLen, binPad, nil
}
