package gltf_test

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func buildBenchGLB(b *testing.B, gridN, numJoints, numKeyframes int) []byte {
	b.Helper()

	vCount := (gridN + 1) * (gridN + 1)
	iCount := gridN * gridN * 6

	var bin []byte
	appendAlign4 := func(src []byte) (offset, length int) {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		offset = len(bin)
		bin = append(bin, src...)
		length = len(src)
		return offset, length
	}

	// Positions, Normals, UVs, Joints (u8), Weights (u8 normalized), Indices (u16).
	posBytes := make([]byte, vCount*12)
	nrmBytes := make([]byte, vCount*12)
	uvBytes := make([]byte, vCount*8)
	jntBytes := make([]byte, vCount*4)
	wgtBytes := make([]byte, vCount*4)
	idxBytes := make([]byte, iCount*2)

	var minP = [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	var maxP = [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for y := 0; y <= gridN; y++ {
		for x := 0; x <= gridN; x++ {
			v := y*(gridN+1) + x
			px := float32(x)/float32(gridN)*2 - 1
			py := float32(y)/float32(gridN)*2 - 1
			pz := float32(math.Sin(float64(px*3))) * 0.1
			if px < minP[0] {
				minP[0] = px
			}
			if py < minP[1] {
				minP[1] = py
			}
			if pz < minP[2] {
				minP[2] = pz
			}
			if px > maxP[0] {
				maxP[0] = px
			}
			if py > maxP[1] {
				maxP[1] = py
			}
			if pz > maxP[2] {
				maxP[2] = pz
			}
			binary.LittleEndian.PutUint32(posBytes[v*12+0:], math.Float32bits(px))
			binary.LittleEndian.PutUint32(posBytes[v*12+4:], math.Float32bits(py))
			binary.LittleEndian.PutUint32(posBytes[v*12+8:], math.Float32bits(pz))
			binary.LittleEndian.PutUint32(nrmBytes[v*12+0:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(nrmBytes[v*12+4:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(nrmBytes[v*12+8:], math.Float32bits(1))
			binary.LittleEndian.PutUint32(uvBytes[v*8+0:], math.Float32bits(float32(x)/float32(gridN)))
			binary.LittleEndian.PutUint32(uvBytes[v*8+4:], math.Float32bits(float32(y)/float32(gridN)))
			j0 := byte(v % numJoints)
			j1 := byte((v + 1) % numJoints)
			jntBytes[v*4+0] = j0
			jntBytes[v*4+1] = j1
			jntBytes[v*4+2] = 0
			jntBytes[v*4+3] = 0
			wgtBytes[v*4+0] = 200
			wgtBytes[v*4+1] = 55
			wgtBytes[v*4+2] = 0
			wgtBytes[v*4+3] = 0
		}
	}

	outIdx := 0
	row := uint16(gridN + 1)
	for y := uint16(0); y < uint16(gridN); y++ {
		for x := uint16(0); x < uint16(gridN); x++ {
			i := y*row + x
			binary.LittleEndian.PutUint16(idxBytes[outIdx*2:], i)
			binary.LittleEndian.PutUint16(idxBytes[(outIdx+1)*2:], i+1)
			binary.LittleEndian.PutUint16(idxBytes[(outIdx+2)*2:], i+row+1)
			binary.LittleEndian.PutUint16(idxBytes[(outIdx+3)*2:], i)
			binary.LittleEndian.PutUint16(idxBytes[(outIdx+4)*2:], i+row+1)
			binary.LittleEndian.PutUint16(idxBytes[(outIdx+5)*2:], i+row)
			outIdx += 6
		}
	}

	// Interleaved VEC3+VEC3 (stride 24) for strided accessor benchmark.
	interleavedBytes := make([]byte, vCount*24)
	for v := range vCount {
		copy(interleavedBytes[v*24:v*24+12], posBytes[v*12:v*12+12])
		copy(interleavedBytes[v*24+12:v*24+24], nrmBytes[v*12:v*12+12])
	}

	// Inverse bind matrices.
	ibmBytes := make([]byte, numJoints*64)
	ident := math3d.Mat4Identity()
	for j := range numJoints {
		for k := range 16 {
			binary.LittleEndian.PutUint32(ibmBytes[j*64+k*4:], math.Float32bits(ident[k]))
		}
	}

	// Animation keyframe times, rotation values (LINEAR), and translation values (CUBICSPLINE).
	timeBytes := make([]byte, numKeyframes*4)
	rotBytes := make([]byte, numKeyframes*16)
	cubicTransBytes := make([]byte, numKeyframes*3*12)
	for k := range numKeyframes {
		t := float32(k) / float32(numKeyframes-1) * 2.0
		binary.LittleEndian.PutUint32(timeBytes[k*4:], math.Float32bits(t))
		q := math3d.QuatFromAxisAngle(math3d.Vec3Up(), t)
		binary.LittleEndian.PutUint32(rotBytes[k*16+0:], math.Float32bits(q.X))
		binary.LittleEndian.PutUint32(rotBytes[k*16+4:], math.Float32bits(q.Y))
		binary.LittleEndian.PutUint32(rotBytes[k*16+8:], math.Float32bits(q.Z))
		binary.LittleEndian.PutUint32(rotBytes[k*16+12:], math.Float32bits(q.W))
		off := (k*3 + 1) * 12
		binary.LittleEndian.PutUint32(cubicTransBytes[off+0:], math.Float32bits(t))
		binary.LittleEndian.PutUint32(cubicTransBytes[off+4:], math.Float32bits(t*0.5))
		binary.LittleEndian.PutUint32(cubicTransBytes[off+8:], math.Float32bits(0))
	}

	posOff, posLen := appendAlign4(posBytes)
	nrmOff, nrmLen := appendAlign4(nrmBytes)
	uvOff, uvLen := appendAlign4(uvBytes)
	jntOff, jntLen := appendAlign4(jntBytes)
	wgtOff, wgtLen := appendAlign4(wgtBytes)
	idxOff, idxLen := appendAlign4(idxBytes)
	ibmOff, ibmLen := appendAlign4(ibmBytes)
	timOff, timLen := appendAlign4(timeBytes)
	rotOff, rotLen := appendAlign4(rotBytes)
	cubOff, cubLen := appendAlign4(cubicTransBytes)
	intOff, intLen := appendAlign4(interleavedBytes)
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}

	nodes := make([]map[string]any, numJoints+1)
	joints := make([]int, numJoints)
	for j := range numJoints {
		joints[j] = j
		node := map[string]any{
			"name":        "joint",
			"translation": []float32{0, 0.1, 0},
		}
		if j+1 < numJoints {
			node["children"] = []int{j + 1}
		}
		nodes[j] = node
	}
	nodes[numJoints] = map[string]any{
		"name": "mesh_node",
		"mesh": 0,
		"skin": 0,
	}

	channels := make([]map[string]any, 0, numJoints*2)
	for j := range numJoints {
		channels = append(channels,
			map[string]any{"sampler": 0, "target": map[string]any{"node": j, "path": "rotation"}},
			map[string]any{"sampler": 1, "target": map[string]any{"node": j, "path": "translation"}},
		)
	}

	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []map[string]any{
			{"nodes": []int{0, numJoints}},
		},
		"nodes": nodes,
		"meshes": []map[string]any{
			{
				"name": "grid",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   0,
							"NORMAL":     1,
							"TEXCOORD_0": 2,
							"JOINTS_0":   3,
							"WEIGHTS_0":  4,
						},
						"indices": 5,
					},
				},
			},
		},
		"skins": []map[string]any{
			{"joints": joints, "inverseBindMatrices": 6},
		},
		"animations": []map[string]any{
			{
				"name": "walk",
				"samplers": []map[string]any{
					{"input": 7, "interpolation": "LINEAR", "output": 8},
					{"input": 7, "interpolation": "CUBICSPLINE", "output": 9},
				},
				"channels": channels,
			},
		},
		"buffers": []map[string]any{
			{"byteLength": len(bin)},
		},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": posOff, "byteLength": posLen},
			{"buffer": 0, "byteOffset": nrmOff, "byteLength": nrmLen},
			{"buffer": 0, "byteOffset": uvOff, "byteLength": uvLen},
			{"buffer": 0, "byteOffset": jntOff, "byteLength": jntLen},
			{"buffer": 0, "byteOffset": wgtOff, "byteLength": wgtLen},
			{"buffer": 0, "byteOffset": idxOff, "byteLength": idxLen},
			{"buffer": 0, "byteOffset": ibmOff, "byteLength": ibmLen},
			{"buffer": 0, "byteOffset": timOff, "byteLength": timLen},
			{"buffer": 0, "byteOffset": rotOff, "byteLength": rotLen},
			{"buffer": 0, "byteOffset": cubOff, "byteLength": cubLen},
			{"buffer": 0, "byteOffset": intOff, "byteLength": intLen, "byteStride": 24},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": vCount, "type": "VEC3", "min": minP, "max": maxP},
			{"bufferView": 1, "componentType": 5126, "count": vCount, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": vCount, "type": "VEC2"},
			{"bufferView": 3, "componentType": 5121, "count": vCount, "type": "VEC4"},
			{"bufferView": 4, "componentType": 5121, "normalized": true, "count": vCount, "type": "VEC4"},
			{"bufferView": 5, "componentType": 5123, "count": iCount, "type": "SCALAR"},
			{"bufferView": 6, "componentType": 5126, "count": numJoints, "type": "MAT4"},
			{"bufferView": 7, "componentType": 5126, "count": numKeyframes, "type": "SCALAR", "min": []float32{0}, "max": []float32{2}},
			{"bufferView": 8, "componentType": 5126, "count": numKeyframes, "type": "VEC4"},
			{"bufferView": 9, "componentType": 5126, "count": numKeyframes * 3, "type": "VEC3"},
			{"bufferView": 10, "componentType": 5126, "count": vCount, "type": "VEC3"},
		},
	}

	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		b.Fatal(err)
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
	binHdr := 20 + len(jsonBytes)
	binary.LittleEndian.PutUint32(glb[binHdr:], uint32(len(bin)))
	binary.LittleEndian.PutUint32(glb[binHdr+4:], 0x004E4942)
	copy(glb[binHdr+8:], bin)
	return glb
}

func BenchmarkLoadGLBSkinned(b *testing.B) {
	glb := buildBenchGLB(b, 96, 48, 60)
	b.SetBytes(int64(len(glb)))
	b.ReportAllocs()
	for b.Loop() {
		doc, err := gltf.Load(glb, nil)
		if err != nil {
			b.Fatal(err)
		}
		_ = doc
	}
}

func BenchmarkLoadCesiumMan(b *testing.B) {
	dir := filepath.FromSlash("testdata/khronos/CesiumMan/glTF")
	gltfBytes, err := os.ReadFile(filepath.Join(dir, "CesiumMan.gltf"))
	if err != nil {
		b.Fatal(err)
	}
	binBytes, err := os.ReadFile(filepath.Join(dir, "CesiumMan_data.bin"))
	if err != nil {
		b.Fatal(err)
	}
	resolver := func(uri string) ([]byte, error) {
		return binBytes, nil
	}
	b.SetBytes(int64(len(gltfBytes) + len(binBytes)))
	b.ReportAllocs()
	for b.Loop() {
		doc, err := gltf.Load(gltfBytes, resolver)
		if err != nil {
			b.Fatal(err)
		}
		_ = doc
	}
}

func BenchmarkReadAccessors(b *testing.B) {
	glb := buildBenchGLB(b, 128, 32, 60)
	doc, err := gltf.Load(glb, nil)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("Vec3FloatPacked", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := doc.ReadVec3(0)
			if err != nil {
				b.Fatal(err)
			}
			_ = v
		}
	})
	b.Run("Vec3FloatInterleaved", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := doc.ReadVec3(10)
			if err != nil {
				b.Fatal(err)
			}
			_ = v
		}
	})
	b.Run("Vec2FloatPacked", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := doc.ReadVec2(2)
			if err != nil {
				b.Fatal(err)
			}
			_ = v
		}
	})
	b.Run("IndicesU16Packed", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := doc.ReadIndices(5)
			if err != nil {
				b.Fatal(err)
			}
			_ = v
		}
	})
	b.Run("JointsU8Packed", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := doc.ReadJoints(3)
			if err != nil {
				b.Fatal(err)
			}
			_ = v
		}
	})
	b.Run("WeightsU8NormPacked", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := doc.ReadWeights(4)
			if err != nil {
				b.Fatal(err)
			}
			_ = v
		}
	})
}

func BenchmarkAnimationSample(b *testing.B) {
	glb := buildBenchGLB(b, 16, 48, 120)
	doc, err := gltf.Load(glb, nil)
	if err != nil {
		b.Fatal(err)
	}
	anim := &doc.Animations[0]
	b.ReportAllocs()
	t := float32(0.1)
	for b.Loop() {
		_ = anim.Sample(t)
		t += 0.016
		if t > 1.9 {
			t = 0.1
		}
	}
}

func BenchmarkEvaluateMorphPositions(b *testing.B) {
	const n = 10000
	prim := gltf.Primitive{
		Positions: make([]math3d.Vec3, n),
		Targets:   make([]gltf.MorphTarget, 4),
	}
	for i := range n {
		prim.Positions[i] = math3d.Vec3{X: float32(i), Y: float32(i) * 0.5, Z: 1}
	}
	for k := range prim.Targets {
		d := make([]math3d.Vec3, n)
		for i := range n {
			d[i] = math3d.Vec3{X: 0.01 * float32(k+1), Y: -0.02, Z: 0.03}
		}
		prim.Targets[k].Positions = d
	}
	weights := []float32{0.25, 0.5, 0.75, 0.1}
	out := make([]math3d.Vec3, n)
	b.ReportAllocs()
	for b.Loop() {
		out = gltf.EvaluateMorphPositions(prim, weights, out)
	}
}

func BenchmarkDrawableTriangles(b *testing.B) {
	glb := buildBenchGLB(b, 64, 16, 10)
	doc, err := gltf.Load(glb, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		pos, idx := doc.DrawableTriangles()
		if len(pos) == 0 || len(idx) == 0 {
			b.Fatal("empty drawable triangles")
		}
	}
}
