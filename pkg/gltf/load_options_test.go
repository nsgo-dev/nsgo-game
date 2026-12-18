package gltf_test

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func minimalTriangleRawBuffer() []byte {
	var raw []byte
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(f))
	}
	return raw
}

func minimalTriangleGLTF() []byte {
	raw := minimalTriangleRawBuffer()
	b64 := base64.StdEncoding.EncodeToString(raw)
	doc := fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "buffers": [{"byteLength": %d, "uri": "data:application/octet-stream;base64,%s"}],
  "bufferViews": [{"buffer": 0, "byteOffset": 0, "byteLength": %d}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}]
}`, len(raw), b64, len(raw))
	return []byte(doc)
}

func minimalTriangleGLB() []byte {
	raw := minimalTriangleRawBuffer()
	jsonChunk := []byte(fmt.Sprintf(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":%d}],"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":%d}],"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}]}`, len(raw), len(raw)))
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := append([]byte(nil), raw...)
	for len(binChunk)%4 != 0 {
		binChunk = append(binChunk, 0)
	}
	totalLen := uint32(12 + 8 + len(jsonChunk) + 8 + len(binChunk))
	out := make([]byte, 0, totalLen)
	out = binary.LittleEndian.AppendUint32(out, 0x46546C67) // glTF
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, totalLen)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(jsonChunk)))
	out = binary.LittleEndian.AppendUint32(out, 0x4E4F534A) // JSON
	out = append(out, jsonChunk...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(binChunk)))
	out = binary.LittleEndian.AppendUint32(out, 0x004E4942) // BIN
	out = append(out, binChunk...)
	return out
}

func TestLoadWithOptionsMaxDecodedBytes(t *testing.T) {
	data := minimalTriangleGLTF()

	// Tight limit smaller than the 36-byte position data URI should reject the load.
	if _, err := gltf.LoadWithOptions(data, nil, gltf.LoadOptions{MaxDecodedBytes: 16}); err == nil {
		t.Fatal("expected error when decoded bytes exceed MaxDecodedBytes")
	} else if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("unexpected error: %v", err)
	}

	// Generous limit should succeed and decode all 3 positions.
	doc, err := gltf.LoadWithOptions(data, nil, gltf.LoadOptions{MaxDecodedBytes: 4096})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives) != 1 || len(doc.Meshes[0].Primitives[0].Positions) != 3 {
		t.Fatalf("unexpected decoded mesh: %+v", doc.Meshes)
	}

	// Zero LoadOptions uses DefaultMaxDecodedBytes.
	if _, err := gltf.LoadWithOptions(data, nil, gltf.LoadOptions{}); err != nil {
		t.Fatalf("LoadWithOptions zero opts: %v", err)
	}

	// GLB exercises chargeDecodedBytes in loadMeshes directly.
	glb := minimalTriangleGLB()
	if _, err := gltf.LoadWithOptions(glb, nil, gltf.LoadOptions{MaxDecodedBytes: 16}); err == nil {
		t.Fatal("expected GLB error when decoded geometry exceeds MaxDecodedBytes")
	} else if !strings.Contains(err.Error(), "safety limit") {
		t.Fatalf("unexpected GLB error: %v", err)
	}
	if _, err := gltf.LoadWithOptions(glb, nil, gltf.LoadOptions{MaxDecodedBytes: 36}); err != nil {
		t.Fatalf("LoadWithOptions GLB exact limit: %v", err)
	}
}

func TestLoadFSWithOptionsMaxDecodedBytes(t *testing.T) {
	raw := minimalTriangleRawBuffer()
	gltfJSON := fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "buffers": [{"byteLength": %d, "uri": "tri.bin"}],
  "bufferViews": [{"buffer": 0, "byteOffset": 0, "byteLength": %d}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}]
}`, len(raw), len(raw))
	fsys := fstest.MapFS{
		"tri.gltf": &fstest.MapFile{Data: []byte(gltfJSON)},
		"tri.bin":  &fstest.MapFile{Data: raw},
	}

	if _, err := gltf.LoadFSWithOptions(fsys, "tri.gltf", gltf.LoadOptions{MaxDecodedBytes: 16}); err == nil {
		t.Fatal("expected error when external buffer exceeds MaxDecodedBytes")
	} else if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, limit := range []uint64{0, uint64(len(raw)), math.MaxInt64, math.MaxUint64} {
		doc, err := gltf.LoadFSWithOptions(fsys, "tri.gltf", gltf.LoadOptions{MaxDecodedBytes: limit})
		if err != nil {
			t.Fatalf("LoadFSWithOptions(MaxDecodedBytes=%d): %v", limit, err)
		}
		if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives[0].Positions) != 3 {
			t.Fatalf("MaxDecodedBytes=%d: unexpected decoded mesh %+v", limit, doc.Meshes)
		}
	}
}
