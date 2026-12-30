package gltf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const maxPooledGLBJSONBytes = 256 << 10

var glbJSONBufPool = sync.Pool{
	New: func() any {
		return new([]byte)
	},
}

func acquireGLBJSONBuf(n int) (*[]byte, []byte) {
	if n <= 0 {
		return nil, make([]byte, 0)
	}
	if n > maxPooledGLBJSONBytes {
		return nil, make([]byte, n)
	}
	bp := glbJSONBufPool.Get().(*[]byte)
	buf := *bp
	if cap(buf) < n {
		// Round up to next power of 2 (at least 4 KiB) to avoid repeated growth across GLBs.
		c := 4096
		for c < n && c < maxPooledGLBJSONBytes {
			c <<= 1
		}
		if c < n {
			c = n
		}
		buf = make([]byte, n, c)
	} else {
		buf = buf[:n]
	}
	*bp = buf
	return bp, buf
}

func releaseGLBJSONBuf(bp *[]byte) {
	if bp == nil {
		return
	}
	*bp = (*bp)[:0]
	glbJSONBufPool.Put(bp)
}

var glbBinPoolLimits = [...]int{
	64 << 10,
	256 << 10,
	1 << 20,
	4 << 20,
	16 << 20,
	32 << 20,
}

const maxPooledGLBBinBytes = 32 << 20

var glbBinBufPools [len(glbBinPoolLimits)]sync.Pool

func glbBinPoolBucket(n int) int {
	for i, lim := range glbBinPoolLimits {
		if n <= lim {
			return i
		}
	}
	return -1
}

func acquireGLBBinBuf(n int) (*[]byte, []byte) {
	if n <= 0 {
		return nil, make([]byte, 0)
	}
	b := glbBinPoolBucket(n)
	if b < 0 {
		return nil, make([]byte, n)
	}
	if v := glbBinBufPools[b].Get(); v != nil {
		bp := v.(*[]byte)
		buf := *bp
		if cap(buf) >= n {
			buf = buf[:n]
			*bp = buf
			return bp, buf
		}
	}
	buf := make([]byte, n, glbBinPoolLimits[b])
	bp := new([]byte)
	*bp = buf
	return bp, buf
}

func releaseGLBBinBuf(bp *[]byte) {
	if bp == nil {
		return
	}
	c := cap(*bp)
	b := glbBinPoolBucket(c)
	if b < 0 || c > maxPooledGLBBinBytes {
		return
	}
	*bp = (*bp)[:0]
	glbBinBufPools[b].Put(bp)
}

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

// readGLBFromFS streams a GLB container directly from fsys into separate JSON and BIN buffers so the JSON chunk and any unknown trailing chunks are not kept pinned by Document.Buffers[0].Data after loading. When poolBin is true, the BIN chunk is read into a bounded pooled scratch buffer returned in binBuf so callers that compact Document.Buffers can release it back to the pool. Returns handled=false if the file cannot be stat-sized and callers should fall back to fs.ReadFile.
func readGLBFromFS(fsys fs.FS, cleanPath string, poolBin bool) (jsonChunk []byte, jsonBuf *[]byte, binChunk []byte, binBuf *[]byte, handled bool, errFix string, err error) {
	const fixOpen = "check that the model exists at this path and can be read"
	f, err := fsys.Open(cleanPath)
	if err != nil {
		return nil, nil, nil, nil, true, fixOpen, err
	}
	defer f.Close()

	info, statErr := f.Stat()
	if statErr != nil || info.Size() < 0 {
		return nil, nil, nil, nil, false, "", nil
	}
	fileSize := uint64(info.Size())

	var hdr [glbHeaderLen]byte
	n, readErr := io.ReadFull(f, hdr[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return nil, nil, nil, nil, true, fixOpen, readErr
	}
	if n < glbHeaderLen {
		if err := glbFileError(hdr[:n]); err != nil {
			return nil, nil, nil, nil, true, fixNotGLB, err
		}
		return nil, nil, nil, nil, true, fixNotGLB, truncatedGLBError(hdr[:n])
	}
	if !isGLB(hdr[:]) {
		// Read a small prefix so Git LFS pointers (~130 B) are recognized without reading an entire non-GLB file.
		sampleLen := int(min(fileSize, 512))
		sample := make([]byte, sampleLen)
		copy(sample, hdr[:])
		if sampleLen > glbHeaderLen {
			m, _ := io.ReadFull(f, sample[glbHeaderLen:])
			sample = sample[:glbHeaderLen+m]
		}
		return nil, nil, nil, nil, true, fixNotGLB, glbFileError(sample)
	}

	version := binary.LittleEndian.Uint32(hdr[4:8])
	if version != glbVersion2 {
		return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: unsupported GLB version %d", version)
	}
	totalLen := uint64(binary.LittleEndian.Uint32(hdr[8:12]))
	if totalLen < glbHeaderLen || totalLen > fileSize {
		return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: invalid GLB length %d (data size %d)", totalLen, fileSize)
	}

	offset := uint64(glbHeaderLen)
	chunkIndex := 0
	chHdr := hdr[:glbChunkHdr]
	releaseAll := func() {
		releaseGLBJSONBuf(jsonBuf)
		releaseGLBBinBuf(binBuf)
	}
	for offset < totalLen {
		if totalLen-offset < glbChunkHdr {
			releaseAll()
			return nil, nil, nil, nil, true, fixGLTF, errors.New("gltf: truncated GLB chunk header")
		}
		if _, err := io.ReadFull(f, chHdr); err != nil {
			releaseAll()
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, nil, nil, nil, true, fixGLTF, errors.New("gltf: truncated GLB chunk header")
			}
			return nil, nil, nil, nil, true, fixOpen, err
		}
		chunkLen := uint64(binary.LittleEndian.Uint32(chHdr[0:4]))
		chunkType := binary.LittleEndian.Uint32(chHdr[4:8])
		offset += glbChunkHdr

		if chunkLen%4 != 0 {
			releaseAll()
			return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: GLB chunk %d length %d is not 4-byte aligned", chunkIndex, chunkLen)
		}
		if chunkLen > totalLen-offset {
			releaseAll()
			return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: GLB chunk %d length %d exceeds remaining %d bytes", chunkIndex, chunkLen, totalLen-offset)
		}
		offset += chunkLen

		switch {
		case chunkIndex == 0:
			if chunkType != glbChunkJSON {
				return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: first GLB chunk must be JSON (0x%08x), got 0x%08x", glbChunkJSON, chunkType)
			}
			jsonBuf, jsonChunk = acquireGLBJSONBuf(int(chunkLen))
			if _, err := io.ReadFull(f, jsonChunk); err != nil {
				releaseAll()
				return nil, nil, nil, nil, true, fixOpen, err
			}
		case chunkType == glbChunkJSON:
			releaseAll()
			return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: GLB chunk %d is a second JSON chunk", chunkIndex)
		case chunkType == glbChunkBIN:
			if chunkIndex != 1 {
				releaseAll()
				return nil, nil, nil, nil, true, fixGLTF, fmt.Errorf("gltf: GLB BIN chunk must be the second chunk, found at %d", chunkIndex)
			}
			if poolBin {
				binBuf, binChunk = acquireGLBBinBuf(int(chunkLen))
			} else {
				binChunk = make([]byte, chunkLen)
			}
			if _, err := io.ReadFull(f, binChunk); err != nil {
				releaseAll()
				return nil, nil, nil, nil, true, fixOpen, err
			}
		default:
			if _, err := io.CopyN(io.Discard, f, int64(chunkLen)); err != nil {
				releaseAll()
				return nil, nil, nil, nil, true, fixOpen, err
			}
		}
		chunkIndex++
	}

	if jsonChunk == nil {
		releaseAll()
		return nil, nil, nil, nil, true, fixGLTF, errors.New("gltf: GLB missing JSON chunk")
	}
	return jsonChunk, jsonBuf, binChunk, binBuf, true, "", nil
}
