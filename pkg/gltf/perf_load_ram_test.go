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

func TestSlabBackedMultiPrimCapsAndValidationEdgeCases(t *testing.T) {
	// Build a multi-primitive GLB with 2 primitives + shared animation times and
	// large finite coordinates (3e38) whose sum overflows float32 while every
	// individual component remains finite.
	const vCount = 3
	var bin []byte
	addView := func(b []byte) (int, int) {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		bin = append(bin, b...)
		return off, len(b)
	}
	packVec3 := func(vs [][3]float32) []byte {
		out := make([]byte, len(vs)*12)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[i*12+0:], math.Float32bits(v[0]))
			binary.LittleEndian.PutUint32(out[i*12+4:], math.Float32bits(v[1]))
			binary.LittleEndian.PutUint32(out[i*12+8:], math.Float32bits(v[2]))
		}
		return out
	}
	packVec2 := func(vs [][2]float32) []byte {
		out := make([]byte, len(vs)*8)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[i*8+0:], math.Float32bits(v[0]))
			binary.LittleEndian.PutUint32(out[i*8+4:], math.Float32bits(v[1]))
		}
		return out
	}
	packVec4 := func(vs [][4]float32) []byte {
		out := make([]byte, len(vs)*16)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[i*16+0:], math.Float32bits(v[0]))
			binary.LittleEndian.PutUint32(out[i*16+4:], math.Float32bits(v[1]))
			binary.LittleEndian.PutUint32(out[i*16+8:], math.Float32bits(v[2]))
			binary.LittleEndian.PutUint32(out[i*16+12:], math.Float32bits(v[3]))
		}
		return out
	}

	pos0 := packVec3([][3]float32{{3e38, 3e38, 0}, {1, 0, 0}, {0, 1, 0}})
	pos1 := packVec3([][3]float32{{10, 20, 30}, {11, 21, 31}, {12, 22, 32}})
	nrm := packVec3([][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}})
	uv := packVec2([][2]float32{{0, 0}, {1, 0}, {0, 1}})
	tan := packVec4([][4]float32{{1, 0, 0, 1}, {1, 0, 0, 1}, {1, 0, 0, 1}})
	jnt := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	wgt := []byte{255, 0, 0, 0, 255, 0, 0, 0, 255, 0, 0, 0}
	idx := []byte{0, 0, 1, 0, 2, 0}
	times := make([]byte, 8)
	binary.LittleEndian.PutUint32(times[0:4], math.Float32bits(0))
	binary.LittleEndian.PutUint32(times[4:8], math.Float32bits(1))
	trans := packVec3([][3]float32{{0, 0, 0}, {1, 2, 3}})

	chunks := [][]byte{pos0, pos1, nrm, uv, tan, jnt, wgt, idx, times, trans}
	bvs := make([]map[string]any, len(chunks))
	for i, c := range chunks {
		o, l := addView(c)
		bvs[i] = map[string]any{"buffer": 0, "byteOffset": o, "byteLength": l}
	}
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	docObj := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": len(bin)}},
		"bufferViews": bvs,
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": vCount, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5126, "count": vCount, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": vCount, "type": "VEC3"},
			{"bufferView": 3, "componentType": 5126, "count": vCount, "type": "VEC2"},
			{"bufferView": 4, "componentType": 5126, "count": vCount, "type": "VEC4"},
			{"bufferView": 5, "componentType": 5121, "count": vCount, "type": "VEC4"},
			{"bufferView": 6, "componentType": 5121, "normalized": true, "count": vCount, "type": "VEC4"},
			{"bufferView": 7, "componentType": 5123, "count": 3, "type": "SCALAR"},
			{"bufferView": 8, "componentType": 5126, "count": 2, "type": "SCALAR"},
			{"bufferView": 9, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"meshes": []map[string]any{{
			"primitives": []map[string]any{
				{
					"attributes": map[string]int{"POSITION": 0, "NORMAL": 2, "TEXCOORD_0": 3, "TANGENT": 4, "JOINTS_0": 5, "WEIGHTS_0": 6},
					"indices":    7,
				},
				{
					"attributes": map[string]int{"POSITION": 1, "NORMAL": 2, "TEXCOORD_0": 3, "TANGENT": 4, "JOINTS_0": 5, "WEIGHTS_0": 6},
					"indices":    7,
				},
			},
		}},
		"nodes": []map[string]any{
			{"name": "joint0"},
			{"name": "mesh", "mesh": 0, "skin": 0},
		},
		"skins": []map[string]any{{"joints": []int{0}}},
		"animations": []map[string]any{{
			"samplers": []map[string]any{{"input": 8, "output": 9}},
			"channels": []map[string]any{
				{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
				{"sampler": 0, "target": map[string]any{"node": 1, "path": "translation"}},
			},
		}},
		"scenes": []map[string]any{{"nodes": []int{0, 1}}},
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
		t.Fatalf("Load large finite multi-prim GLB: %v", err)
	}
	p0 := &doc.Meshes[0].Primitives[0]
	p1 := &doc.Meshes[0].Primitives[1]
	// Every slab-carved slice must have cap == len so appending to prim 0 cannot overwrite prim 1.
	if cap(p0.Positions) != len(p0.Positions) || cap(p0.Normals) != len(p0.Normals) ||
		cap(p0.Tangents) != len(p0.Tangents) || cap(p0.TexCoords0) != len(p0.TexCoords0) ||
		cap(p0.Joints0) != len(p0.Joints0) || cap(p0.Weights0) != len(p0.Weights0) ||
		cap(p0.Indices) != len(p0.Indices) {
		t.Fatalf("expected 3-index capped attribute slices on prim 0")
	}
	p0.Positions = append(p0.Positions, math3d.Vec3{X: -999, Y: -999, Z: -999})
	if p1.Positions[0] != (math3d.Vec3{X: 10, Y: 20, Z: 30}) {
		t.Fatalf("append on prim 0 Positions corrupted prim 1: got %v", p1.Positions[0])
	}
	ch0 := &doc.Animations[0].Channels[0]
	ch1 := &doc.Animations[0].Channels[1]
	if cap(ch0.Times) != len(ch0.Times) || cap(ch0.Values) != len(ch0.Values) {
		t.Fatalf("expected 3-index capped animation slices")
	}
	ch0.Times = append(ch0.Times, 99)
	ch0.Values = append(ch0.Values, 99)
	if ch1.Times[0] != 0 || ch1.Values[3] != 1 {
		t.Fatalf("append on ch0 corrupted ch1: times=%v values=%v", ch1.Times, ch1.Values)
	}
}
