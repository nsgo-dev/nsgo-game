// Package glb frames JSON and binary chunks into a binary glTF 2.0 (.glb) container.
package glb

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
)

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

// writeFull handles writers that legally consume only part of a buffer in one
// call. A zero-length write without an error cannot make progress and is
// reported as io.ErrShortWrite instead of silently truncating the container.
func writeFull(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if n < 0 || n > len(p) {
			return io.ErrShortWrite
		}
		p = p[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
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
