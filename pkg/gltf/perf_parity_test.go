package gltf_test

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func buildAccessorTestGLB(t *testing.T) []byte {
	t.Helper()
	var bin []byte
	addBuf := func(b []byte) (int, int) {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		bin = append(bin, b...)
		return off, len(b)
	}

	// 0: packed float32 VEC3 (4 vertices)
	vec3F := make([]byte, 4*12)
	for i := range 4 {
		binary.LittleEndian.PutUint32(vec3F[i*12+0:], math.Float32bits(float32(i)))
		binary.LittleEndian.PutUint32(vec3F[i*12+4:], math.Float32bits(float32(-i)))
		binary.LittleEndian.PutUint32(vec3F[i*12+8:], math.Float32bits(float32(i)*0.5))
	}
	// 1: strided (stride=16) float32 VEC3 (4 vertices)
	vec3Strided := make([]byte, 4*16)
	for i := range 4 {
		copy(vec3Strided[i*16:i*16+12], vec3F[i*12:i*12+12])
	}
	// 2: normalized int8 SCALAR covering -128, -127, 0, 127
	i8Norm := []byte{0x80, 0x81, 0x00, 0x7f}
	// 3: normalized uint8 VEC4 weights
	u8Wgt := []byte{0, 128, 255, 1, 255, 0, 0, 0, 64, 64, 64, 63, 10, 20, 30, 195}
	// 4: uint16 VEC4 weights
	u16Wgt := make([]byte, 2*8)
	binary.LittleEndian.PutUint16(u16Wgt[0:2], 65535)
	binary.LittleEndian.PutUint16(u16Wgt[2:4], 0)
	binary.LittleEndian.PutUint16(u16Wgt[4:6], 32768)
	binary.LittleEndian.PutUint16(u16Wgt[6:8], 1)
	binary.LittleEndian.PutUint16(u16Wgt[8:10], 0)
	binary.LittleEndian.PutUint16(u16Wgt[10:12], 65535)
	// 5: uint8 JOINTS_0 (4 vertices)
	u8Jnt := []byte{0, 1, 2, 3, 4, 5, 6, 7, 1, 0, 0, 0, 255, 128, 64, 0}
	// 6: uint16 JOINTS_0 (2 vertices)
	u16Jnt := make([]byte, 2*8)
	binary.LittleEndian.PutUint16(u16Jnt[0:2], 300)
	binary.LittleEndian.PutUint16(u16Jnt[2:4], 400)
	binary.LittleEndian.PutUint16(u16Jnt[8:10], 500)
	// 7: uint8 indices
	u8Idx := []byte{0, 1, 2, 0, 2, 3}
	// 8: uint16 indices
	u16Idx := make([]byte, 6*2)
	for i, v := range []uint16{0, 1, 2, 0, 2, 3} {
		binary.LittleEndian.PutUint16(u16Idx[i*2:], v)
	}
	// 9: uint32 indices
	u32Idx := make([]byte, 6*4)
	for i, v := range []uint32{0, 1, 2, 0, 2, 3} {
		binary.LittleEndian.PutUint32(u32Idx[i*4:], v)
	}
	// 10: sparse indices (u16: [1, 3]) & 11: sparse values (float32 VEC3)
	spIdx := make([]byte, 4)
	binary.LittleEndian.PutUint16(spIdx[0:2], 1)
	binary.LittleEndian.PutUint16(spIdx[2:4], 3)
	spVal := make([]byte, 2*12)
	binary.LittleEndian.PutUint32(spVal[0:4], math.Float32bits(99))
	binary.LittleEndian.PutUint32(spVal[4:8], math.Float32bits(88))
	binary.LittleEndian.PutUint32(spVal[8:12], math.Float32bits(77))
	binary.LittleEndian.PutUint32(spVal[12:16], math.Float32bits(-11))
	binary.LittleEndian.PutUint32(spVal[16:20], math.Float32bits(-22))
	binary.LittleEndian.PutUint32(spVal[20:24], math.Float32bits(-33))
	// 12: MAT4 float32 (1 matrix)
	mat4Bytes := make([]byte, 64)
	for k := range 16 {
		binary.LittleEndian.PutUint32(mat4Bytes[k*4:], math.Float32bits(float32(k+1)))
	}
	// 13: shared animation times (2 keys: 0, 1) and outputs
	timesBytes := make([]byte, 8)
	binary.LittleEndian.PutUint32(timesBytes[0:4], math.Float32bits(0))
	binary.LittleEndian.PutUint32(timesBytes[4:8], math.Float32bits(1))
	transBytes := make([]byte, 2*12)
	binary.LittleEndian.PutUint32(transBytes[12:16], math.Float32bits(10))
	cubicBytes := make([]byte, 2*3*12)
	binary.LittleEndian.PutUint32(cubicBytes[(1*3+1)*12:], math.Float32bits(5))

	raws := [][]byte{vec3F, vec3Strided, i8Norm, u8Wgt, u16Wgt, u8Jnt, u16Jnt, u8Idx, u16Idx, u32Idx, spIdx, spVal, mat4Bytes, timesBytes, transBytes, cubicBytes}
	bvs := make([]map[string]any, len(raws))
	for i, rb := range raws {
		o, l := addBuf(rb)
		m := map[string]any{"buffer": 0, "byteOffset": o, "byteLength": l}
		if i == 1 {
			m["byteStride"] = 16
		}
		bvs[i] = m
	}
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}

	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": len(bin)}},
		"bufferViews": bvs,
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5120, "normalized": true, "count": 4, "type": "SCALAR"},
			{"bufferView": 3, "componentType": 5121, "normalized": true, "count": 4, "type": "VEC4"},
			{"bufferView": 4, "componentType": 5123, "normalized": true, "count": 2, "type": "VEC4"},
			{"bufferView": 5, "componentType": 5121, "count": 4, "type": "VEC4"},
			{"bufferView": 6, "componentType": 5123, "count": 2, "type": "VEC4"},
			{"bufferView": 7, "componentType": 5121, "count": 6, "type": "SCALAR"},
			{"bufferView": 8, "componentType": 5123, "count": 6, "type": "SCALAR"},
			{"bufferView": 9, "componentType": 5125, "count": 6, "type": "SCALAR"},
			{
				"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3",
				"sparse": map[string]any{
					"count":   2,
					"indices": map[string]any{"bufferView": 10, "componentType": 5123},
					"values":  map[string]any{"bufferView": 11},
				},
			},
			{"bufferView": 12, "componentType": 5126, "count": 1, "type": "MAT4"},
			{"bufferView": 13, "componentType": 5126, "count": 2, "type": "SCALAR"},
			{"bufferView": 14, "componentType": 5126, "count": 2, "type": "VEC3"},
			{"bufferView": 15, "componentType": 5126, "count": 6, "type": "VEC3"},
		},
		"nodes": []map[string]any{
			{"name": "n0"},
			{"name": "n1"},
		},
		"animations": []map[string]any{
			{
				"name": "shared_times",
				"samplers": []map[string]any{
					{"input": 12, "interpolation": "LINEAR", "output": 13},
					{"input": 12, "interpolation": "CUBICSPLINE", "output": 14},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
					{"sampler": 1, "target": map[string]any{"node": 1, "path": "translation"}},
				},
			},
		},
	}

	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	glb := make([]byte, totalLen)
	binary.LittleEndian.PutUint32(glb[0:], 0x46546C67)
	binary.LittleEndian.PutUint32(glb[4:], 2)
	binary.LittleEndian.PutUint32(glb[8:], uint32(totalLen))
	binary.LittleEndian.PutUint32(glb[12:], uint32(len(jsonBytes)))
	binary.LittleEndian.PutUint32(glb[16:], 0x4E4F534A)
	copy(glb[20:], jsonBytes)
	bh := 20 + len(jsonBytes)
	binary.LittleEndian.PutUint32(glb[bh:], uint32(len(bin)))
	binary.LittleEndian.PutUint32(glb[bh+4:], 0x004E4942)
	copy(glb[bh+8:], bin)
	return glb
}

func TestAccessorFastPathParity(t *testing.T) {
	doc, err := gltf.Load(buildAccessorTestGLB(t), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Packed vs strided VEC3 float.
	v0, err := doc.ReadVec3(0)
	if err != nil {
		t.Fatalf("ReadVec3(0): %v", err)
	}
	v1, err := doc.ReadVec3(1)
	if err != nil {
		t.Fatalf("ReadVec3(1): %v", err)
	}
	for i := range v0 {
		if v0[i] != v1[i] {
			t.Fatalf("vec3[%d] packed=%v strided=%v", i, v0[i], v1[i])
		}
	}

	// Normalized int8 SCALAR including -128 clamping to -1.0.
	sc, err := doc.ReadScalar(2)
	if err != nil {
		t.Fatalf("ReadScalar(2): %v", err)
	}
	wantSc := []float32{-1.0, -1.0, 0.0, 1.0}
	for i, w := range wantSc {
		if math.Float32bits(sc[i]) != math.Float32bits(w) {
			t.Fatalf("i8Norm[%d] = %v, want %v", i, sc[i], w)
		}
	}

	// Normalized uint8 VEC4 weights (LUT bit-exactness).
	w8, err := doc.ReadWeights(3)
	if err != nil {
		t.Fatalf("ReadWeights(3): %v", err)
	}
	if math.Float32bits(w8[0].Y) != math.Float32bits(float32(128)/255.0) || w8[0].Z != 1.0 {
		t.Fatalf("u8 weights[0] = %v", w8[0])
	}

	// Normalized uint16 VEC4 weights.
	w16, err := doc.ReadWeights(4)
	if err != nil {
		t.Fatalf("ReadWeights(4): %v", err)
	}
	if w16[0].X != 1.0 || math.Float32bits(w16[0].Z) != math.Float32bits(float32(32768)/65535.0) {
		t.Fatalf("u16 weights[0] = %v", w16[0])
	}

	// Joints u8 and u16.
	j8, err := doc.ReadJoints(5)
	if err != nil || j8[3] != [4]uint16{255, 128, 64, 0} {
		t.Fatalf("ReadJoints(5) = %v, %v", j8, err)
	}
	j16, err := doc.ReadJoints(6)
	if err != nil || j16[0] != [4]uint16{300, 400, 0, 0} || j16[1][0] != 500 {
		t.Fatalf("ReadJoints(6) = %v, %v", j16, err)
	}

	// Indices u8, u16, u32.
	wantIdx := []uint32{0, 1, 2, 0, 2, 3}
	for _, accIdx := range []int{7, 8, 9} {
		got, err := doc.ReadIndices(accIdx)
		if err != nil {
			t.Fatalf("ReadIndices(%d): %v", accIdx, err)
		}
		for i, w := range wantIdx {
			if got[i] != w {
				t.Fatalf("ReadIndices(%d)[%d] = %d, want %d", accIdx, i, got[i], w)
			}
		}
	}

	// Sparse override on packed float VEC3.
	sp, err := doc.ReadVec3(10)
	if err != nil {
		t.Fatalf("ReadVec3(10): %v", err)
	}
	if sp[0] != v0[0] || sp[1] != (math3d.Vec3{X: 99, Y: 88, Z: 77}) || sp[2] != v0[2] || sp[3] != (math3d.Vec3{X: -11, Y: -22, Z: -33}) {
		t.Fatalf("sparse vec3 = %v", sp)
	}

	// MAT4 float.
	m4, err := doc.ReadMat4(11)
	if err != nil || len(m4) != 1 || m4[0][0] != 1 || m4[0][15] != 16 {
		t.Fatalf("ReadMat4(11) = %v, %v", m4, err)
	}

	// Shared animation input times must not alias across channels.
	if len(doc.Animations) != 1 || len(doc.Animations[0].Channels) != 2 {
		t.Fatalf("unexpected animations: %+v", doc.Animations)
	}
	ch0 := &doc.Animations[0].Channels[0]
	ch1 := &doc.Animations[0].Channels[1]
	ch0.Times[0] = 0.25
	if ch1.Times[0] != 0 {
		t.Fatalf("shared animation Times aliased across channels: ch1.Times[0]=%v", ch1.Times[0])
	}
	// CubicSpline sampling with stack buffer (stride 3) at t=0.5.
	s1 := ch1.Sample(0.5)
	if !math3d.ApproxEqual(s1.Translation.X, 2.5, 1e-5) {
		t.Fatalf("cubic sample at 0.5 = %v, want X=2.5", s1.Translation)
	}
}
