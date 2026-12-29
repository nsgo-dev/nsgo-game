package gltf

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"
)

func BenchmarkLoadFSExternalBin(b *testing.B) {
	const nVerts = 50000
	bin := make([]byte, nVerts*12)
	for i := range nVerts {
		f := float32(i) * 0.001
		binary.LittleEndian.PutUint32(bin[i*12+0:], math.Float32bits(f))
		binary.LittleEndian.PutUint32(bin[i*12+4:], math.Float32bits(f*0.5))
		binary.LittleEndian.PutUint32(bin[i*12+8:], math.Float32bits(0))
	}
	gltfJSON, err := json.Marshal(map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"buffers": []any{
			map[string]any{"uri": "mesh.bin", "byteLength": len(bin)},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": len(bin)},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": nVerts, "type": "VEC3"},
		},
		"meshes": []any{
			map[string]any{"primitives": []any{map[string]any{"attributes": map[string]int{"POSITION": 0}, "mode": 0}}},
		},
		"nodes":  []any{map[string]any{"mesh": 0}},
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"scene":  0,
	})
	if err != nil {
		b.Fatal(err)
	}
	fsys := fstest.MapFS{
		"models/big.gltf": {Data: gltfJSON},
		"models/mesh.bin": {Data: bin},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		doc, err := LoadFS(fsys, "models/big.gltf")
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Meshes) != 1 {
			b.Fatalf("meshes = %d, want 1", len(doc.Meshes))
		}
	}
}
