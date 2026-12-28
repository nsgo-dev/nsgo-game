package gltf_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func BenchmarkLoadGLBCompressedMeshopt(b *testing.B) {
	raw := buildBenchGLB(b, 64, 16, 40)
	compressed, err := gltf.CompressGLB(raw, gltf.MeshoptOptions{})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(compressed)))
	b.ReportAllocs()
	for b.Loop() {
		doc, err := gltf.Load(compressed, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Meshes) == 0 {
			b.Fatal("expected meshes")
		}
	}
}

func BenchmarkReadVec2Packed(b *testing.B) {
	glb := buildBenchGLB(b, 64, 16, 40)
	doc, err := gltf.Load(glb, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		v, err := doc.ReadVec2(2)
		if err != nil || len(v) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadIndicesU32(b *testing.B) {
	const count = 64 * 64 * 6
	idxBytes := make([]byte, count*4)
	for i := range count {
		binary.LittleEndian.PutUint32(idxBytes[i*4:], uint32(i%4225))
	}
	docObj := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": len(idxBytes)}},
		"bufferViews": []map[string]any{{"buffer": 0, "byteOffset": 0, "byteLength": len(idxBytes)}},
		"accessors":   []map[string]any{{"bufferView": 0, "componentType": 5125, "count": count, "type": "SCALAR"}},
	}
	jsonBytes, err := json.Marshal(docObj)
	if err != nil {
		b.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(idxBytes)
	glb := make([]byte, 0, totalLen)
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(idxBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
	glb = append(glb, idxBytes...)

	doc, err := gltf.Load(glb, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(idxBytes)))
	b.ReportAllocs()
	for b.Loop() {
		out, err := doc.ReadIndices(0)
		if err != nil || len(out) != count {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadMat4Packed(b *testing.B) {
	const count = 256
	matBytes := make([]byte, count*64)
	for i := range count * 16 {
		binary.LittleEndian.PutUint32(matBytes[i*4:], math.Float32bits(float32(i)*0.25))
	}
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(matBytes)
	docObj := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": len(matBytes), "uri": uri}},
		"bufferViews": []map[string]any{{"buffer": 0, "byteOffset": 0, "byteLength": len(matBytes)}},
		"accessors":   []map[string]any{{"bufferView": 0, "componentType": 5126, "count": count, "type": "MAT4"}},
	}
	jsonBytes, err := json.Marshal(docObj)
	if err != nil {
		b.Fatal(err)
	}
	doc, err := gltf.Load(jsonBytes, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(matBytes)))
	b.ReportAllocs()
	for b.Loop() {
		out, err := doc.ReadMat4(0)
		if err != nil || len(out) != count {
			b.Fatal(err)
		}
	}
}
