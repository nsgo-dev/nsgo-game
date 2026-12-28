package gltf_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestPass3PackedAccessorsAndMeshoptParity(t *testing.T) {
	// Verify tightly-packed float32 (SCALAR/VEC2/VEC3/VEC4/MAT4), u32 indices, u16 joints,
	// u16 indices (non-multiple-of-4 tail), and uppercase ;BASE64 data URI parity.
	const nVerts = 17 // intentionally not a multiple of 4 to test unrolled tail loops
	posBytes := make([]byte, nVerts*12)
	uvBytes := make([]byte, nVerts*8)
	tanBytes := make([]byte, nVerts*16)
	jntBytes := make([]byte, nVerts*8)
	idxU16 := make([]byte, nVerts*2)
	idxU32 := make([]byte, nVerts*4)
	matBytes := make([]byte, 3*64)

	wantPos := make([]math3d.Vec3, nVerts)
	wantUV := make([]math3d.Vec2, nVerts)
	wantTan := make([]math3d.Vec4, nVerts)
	wantJnt := make([][4]uint16, nVerts)
	wantIdx := make([]uint32, nVerts)
	wantMat := make([]math3d.Mat4, 3)

	for i := range nVerts {
		p := math3d.Vec3{X: float32(i)*0.5 - 3, Y: float32(i) * -0.25, Z: float32(i) * 1.125}
		u := math3d.Vec2{X: float32(i) / nVerts, Y: 1 - float32(i)/nVerts}
		tn := math3d.Vec4{X: 1, Y: 0, Z: 0, W: -1}
		j := [4]uint16{uint16(i), uint16(i + 100), uint16(i + 200), uint16(i + 300)}
		wantPos[i], wantUV[i], wantTan[i], wantJnt[i], wantIdx[i] = p, u, tn, j, uint32(nVerts-1-i)

		binary.LittleEndian.PutUint32(posBytes[i*12+0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(posBytes[i*12+4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(posBytes[i*12+8:], math.Float32bits(p.Z))
		binary.LittleEndian.PutUint32(uvBytes[i*8+0:], math.Float32bits(u.X))
		binary.LittleEndian.PutUint32(uvBytes[i*8+4:], math.Float32bits(u.Y))
		binary.LittleEndian.PutUint32(tanBytes[i*16+0:], math.Float32bits(tn.X))
		binary.LittleEndian.PutUint32(tanBytes[i*16+4:], math.Float32bits(tn.Y))
		binary.LittleEndian.PutUint32(tanBytes[i*16+8:], math.Float32bits(tn.Z))
		binary.LittleEndian.PutUint32(tanBytes[i*16+12:], math.Float32bits(tn.W))
		binary.LittleEndian.PutUint16(jntBytes[i*8+0:], j[0])
		binary.LittleEndian.PutUint16(jntBytes[i*8+2:], j[1])
		binary.LittleEndian.PutUint16(jntBytes[i*8+4:], j[2])
		binary.LittleEndian.PutUint16(jntBytes[i*8+6:], j[3])
		binary.LittleEndian.PutUint16(idxU16[i*2:], uint16(wantIdx[i]))
		binary.LittleEndian.PutUint32(idxU32[i*4:], wantIdx[i])
	}
	for m := range 3 {
		for k := range 16 {
			v := float32(m*16+k) * 0.5
			wantMat[m][k] = v
			binary.LittleEndian.PutUint32(matBytes[m*64+k*4:], math.Float32bits(v))
		}
	}

	var bin []byte
	add := func(b []byte) (int, int) {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		bin = append(bin, b...)
		return off, len(b)
	}
	parts := [][]byte{posBytes, uvBytes, tanBytes, jntBytes, idxU16, idxU32, matBytes}
	bvs := make([]map[string]any, len(parts))
	for i, p := range parts {
		o, l := add(p)
		bvs[i] = map[string]any{"buffer": 0, "byteOffset": o, "byteLength": l}
	}
	uri := "data:application/octet-stream;BASE64," + base64.StdEncoding.EncodeToString(bin)
	docObj := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": len(bin), "uri": uri}},
		"bufferViews": bvs,
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": nVerts, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5126, "count": nVerts, "type": "VEC2"},
			{"bufferView": 2, "componentType": 5126, "count": nVerts, "type": "VEC4"},
			{"bufferView": 3, "componentType": 5123, "count": nVerts, "type": "VEC4"},
			{"bufferView": 4, "componentType": 5123, "count": nVerts, "type": "SCALAR"},
			{"bufferView": 5, "componentType": 5125, "count": nVerts, "type": "SCALAR"},
			{"bufferView": 6, "componentType": 5126, "count": 3, "type": "MAT4"},
		},
	}
	rawJSON, err := json.Marshal(docObj)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(rawJSON, nil)
	if err != nil {
		t.Fatalf("Load data URI: %v", err)
	}
	gotPos, err := doc.ReadVec3(0)
	if err != nil || !slices.Equal(gotPos, wantPos) {
		t.Fatalf("ReadVec3 mismatch: err=%v", err)
	}
	gotUV, err := doc.ReadVec2(1)
	if err != nil || !slices.Equal(gotUV, wantUV) {
		t.Fatalf("ReadVec2 mismatch: err=%v", err)
	}
	gotTan, err := doc.ReadVec4(2)
	if err != nil || !slices.Equal(gotTan, wantTan) {
		t.Fatalf("ReadVec4 mismatch: err=%v", err)
	}
	gotJnt, err := doc.ReadJoints(3)
	if err != nil || !slices.Equal(gotJnt, wantJnt) {
		t.Fatalf("ReadJoints mismatch: err=%v", err)
	}
	gotIdx16, err := doc.ReadIndices(4)
	if err != nil || !slices.Equal(gotIdx16, wantIdx) {
		t.Fatalf("ReadIndices u16 mismatch: err=%v", err)
	}
	gotIdx32, err := doc.ReadIndices(5)
	if err != nil || !slices.Equal(gotIdx32, wantIdx) {
		t.Fatalf("ReadIndices u32 mismatch: err=%v", err)
	}
	gotMat, err := doc.ReadMat4(6)
	if err != nil || !slices.Equal(gotMat, wantMat) {
		t.Fatalf("ReadMat4 mismatch: err=%v", err)
	}

	// Verify meshopt v0 (EXT) and v1 (KHR) GLB compression + load round-trip parity.
	rawGLB := buildAccessorTestGLB(t)
	for _, khr := range []bool{false, true} {
		comp, err := gltf.CompressGLB(rawGLB, gltf.MeshoptOptions{KHR: khr})
		if err != nil {
			t.Fatalf("CompressGLB(KHR=%v): %v", khr, err)
		}
		if _, err := gltf.Load(comp, nil); err != nil {
			t.Fatalf("Load compressed(KHR=%v): %v", khr, err)
		}
	}
}
