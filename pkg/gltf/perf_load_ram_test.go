package gltf_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestAdoptedExtrasDoNotAliasInputAndVec3ColorDirectDecode(t *testing.T) {
	// Build a GLB containing VEC3 float32 COLOR_0 + extras/extensions across sections.
	posBytes := make([]byte, 3*12)
	colBytes := make([]byte, 3*12)
	wantColors := []math3d.Vec4{
		{X: 0.25, Y: 0.5, Z: 0.75, W: 1},
		{X: 1.0, Y: 0.0, Z: 0.5, W: 1},
		{X: 0.125, Y: 0.875, Z: 0.25, W: 1},
	}
	for i := range 3 {
		binary.LittleEndian.PutUint32(posBytes[i*12+0:], math.Float32bits(float32(i)))
		binary.LittleEndian.PutUint32(posBytes[i*12+4:], math.Float32bits(float32(i%2)))
		binary.LittleEndian.PutUint32(posBytes[i*12+8:], 0)
		binary.LittleEndian.PutUint32(colBytes[i*12+0:], math.Float32bits(wantColors[i].X))
		binary.LittleEndian.PutUint32(colBytes[i*12+4:], math.Float32bits(wantColors[i].Y))
		binary.LittleEndian.PutUint32(colBytes[i*12+8:], math.Float32bits(wantColors[i].Z))
	}
	bin := append(append([]byte(nil), posBytes...), colBytes...)
	docObj := map[string]any{
		"asset":       map[string]any{"version": "2.0", "extras": map[string]any{"tag": "assetTag"}},
		"extras":      map[string]any{"root": 42},
		"buffers":     []map[string]any{{"byteLength": len(bin)}},
		"bufferViews": []map[string]any{{"buffer": 0, "byteOffset": 0, "byteLength": len(posBytes)}, {"buffer": 0, "byteOffset": len(posBytes), "byteLength": len(colBytes)}},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
		},
		"materials": []map[string]any{{"name": "mat0", "extras": map[string]any{"mat": "keep"}}},
		"meshes": []map[string]any{{
			"name":   "tri",
			"extras": map[string]any{"mesh": true},
			"primitives": []map[string]any{{
				"attributes": map[string]int{"POSITION": 0, "COLOR_0": 1},
				"material":   0,
				"extras":     map[string]any{"prim": 7},
			}},
		}},
		"nodes":  []map[string]any{{"name": "root", "mesh": 0, "extras": map[string]any{"node": "safe"}}},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
	}
	jsonBytes, err := json.Marshal(docObj)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	glb := make([]byte, 0, totalLen)
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
	glb = append(glb, bin...)

	doc, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Overwrite the JSON chunk in the caller's input buffer to ensure adopted extras never alias input bytes.
	for i := 20; i < 20+len(jsonBytes); i++ {
		glb[i] = 'X'
	}
	if !bytes.Contains(doc.Asset.Extras, []byte("assetTag")) {
		t.Fatalf("Asset.Extras corrupted: %s", doc.Asset.Extras)
	}
	if !bytes.Contains(doc.Extras, []byte("42")) {
		t.Fatalf("Doc.Extras corrupted: %s", doc.Extras)
	}
	if !bytes.Contains(doc.Nodes[0].Extras, []byte("safe")) {
		t.Fatalf("Node.Extras corrupted: %s", doc.Nodes[0].Extras)
	}
	if !bytes.Contains(doc.Materials[0].Extras, []byte("keep")) {
		t.Fatalf("Material.Extras corrupted: %s", doc.Materials[0].Extras)
	}
	if !bytes.Contains(doc.Meshes[0].Primitives[0].Extras, []byte("7")) {
		t.Fatalf("Primitive.Extras corrupted: %s", doc.Meshes[0].Primitives[0].Extras)
	}
	gotColors := doc.Meshes[0].Primitives[0].Colors0
	if len(gotColors) != len(wantColors) {
		t.Fatalf("Colors0 len = %d, want %d", len(gotColors), len(wantColors))
	}
	for i := range wantColors {
		if gotColors[i] != wantColors[i] {
			t.Fatalf("Colors0[%d] = %v, want %v", i, gotColors[i], wantColors[i])
		}
	}
	// Document with no sockets should return nil cleanly.
	if sockets := doc.SocketNodes(); len(sockets) != 0 {
		t.Fatalf("SocketNodes = %v, want empty", sockets)
	}
}
