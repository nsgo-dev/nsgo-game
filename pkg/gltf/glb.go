package gltf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const (
	glbMagic     uint32 = 0x46546C67 // "glTF"
	glbVersion2  uint32 = 2
	glbChunkJSON uint32 = 0x4E4F534A // "JSON"
	glbChunkBIN  uint32 = 0x004E4942 // "BIN\0"
	glbHeaderLen        = 12
	glbChunkHdr         = 8
)

// isGLB reports whether data begins with the 4-byte binary glTF magic header.
func isGLB(data []byte) bool {
	return len(data) >= 4 && binary.LittleEndian.Uint32(data[:4]) == glbMagic
}

// fixNotGLB is the fix for a file that should be a GLB container and is not one.
const fixNotGLB = "re-export or re-download the model as binary glTF (.glb), or rename it to .gltf if it is glTF JSON"

// isTruncatedMagic reports whether data is non-empty and shorter than the GLB magic, of which it is a prefix: the start of a GLB file cut short before its header.
func isTruncatedMagic(data []byte) bool {
	return len(data) > 0 && len(data) < 4 && bytes.HasPrefix([]byte("glTF"), data)
}

// truncatedGLBError returns the error for data that begins like a GLB file but is shorter than the 12-byte GLB header.
func truncatedGLBError(data []byte) *loaderr.Error {
	return loaderr.Errorf("", fixNotGLB, "gltf: not a complete GLB file: it is %d bytes long, shorter than the %d-byte GLB header", len(data), glbHeaderLen)
}

// glbFileError returns the error for the contents of a file whose name says it is a GLB container, and nil when data begins with the GLB magic. An empty file, a header cut short and an unfetched Git LFS pointer each get their own error; anything else, such as an HTML page saved in place of the model, is reported as not being binary glTF rather than as a JSON syntax error.
func glbFileError(data []byte) error {
	switch {
	case isGLB(data):
		return nil
	case len(data) == 0:
		return loaderr.Errorf("", fixNotGLB, "gltf: not a complete GLB file: it is empty")
	case isTruncatedMagic(data):
		return truncatedGLBError(data)
	}
	if err := lfs.ContentError(data); err != nil {
		return err
	}
	return loaderr.Errorf("", fixNotGLB, `gltf: not a binary glTF file: the first 4 bytes are not "glTF"`)
}

// parseGLB parses a binary glTF 2.0 (.glb) container into its JSON chunk and
// optional BIN buffer chunk. Unknown trailing chunks are skipped per spec.
func parseGLB(data []byte) (jsonChunk []byte, binChunk []byte, err error) {
	if len(data) < glbHeaderLen {
		return nil, nil, truncatedGLBError(data)
	}

	magic := binary.LittleEndian.Uint32(data[0:4])
	if magic != glbMagic {
		return nil, nil, fmt.Errorf("gltf: invalid GLB magic 0x%08x", magic)
	}

	version := binary.LittleEndian.Uint32(data[4:8])
	if version != glbVersion2 {
		return nil, nil, fmt.Errorf("gltf: unsupported GLB version %d", version)
	}

	totalLen := uint64(binary.LittleEndian.Uint32(data[8:12]))
	if totalLen < glbHeaderLen || totalLen > uint64(len(data)) {
		return nil, nil, fmt.Errorf("gltf: invalid GLB length %d (data size %d)", totalLen, len(data))
	}

	offset := uint64(glbHeaderLen)
	chunkIndex := 0
	for offset < totalLen {
		if totalLen-offset < glbChunkHdr {
			return nil, nil, errors.New("gltf: truncated GLB chunk header")
		}
		chunkLen := uint64(binary.LittleEndian.Uint32(data[offset : offset+4]))
		chunkType := binary.LittleEndian.Uint32(data[offset+4 : offset+8])
		offset += glbChunkHdr

		if chunkLen%4 != 0 {
			return nil, nil, fmt.Errorf("gltf: GLB chunk %d length %d is not 4-byte aligned", chunkIndex, chunkLen)
		}
		if chunkLen > totalLen-offset {
			return nil, nil, fmt.Errorf("gltf: GLB chunk %d length %d exceeds remaining %d bytes", chunkIndex, chunkLen, totalLen-offset)
		}

		payload := data[offset : offset+chunkLen]
		offset += chunkLen

		if chunkIndex == 0 {
			if chunkType != glbChunkJSON {
				return nil, nil, fmt.Errorf("gltf: first GLB chunk must be JSON (0x%08x), got 0x%08x", glbChunkJSON, chunkType)
			}
			jsonChunk = payload
		} else if chunkType == glbChunkJSON {
			// The spec allows exactly one JSON chunk; a second one would be silently ignored (#546).
			return nil, nil, fmt.Errorf("gltf: GLB chunk %d is a second JSON chunk", chunkIndex)
		} else if chunkType == glbChunkBIN {
			if chunkIndex != 1 {
				return nil, nil, fmt.Errorf("gltf: GLB BIN chunk must be the second chunk, found at %d", chunkIndex)
			}
			binChunk = payload
		}
		// Unknown chunk types (and any extra chunks) are ignored per glTF 2.0 spec.
		chunkIndex++
	}

	if jsonChunk == nil {
		return nil, nil, errors.New("gltf: GLB missing JSON chunk")
	}
	return jsonChunk, binChunk, nil
}
