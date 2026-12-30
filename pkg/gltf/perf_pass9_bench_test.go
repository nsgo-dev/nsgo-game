package gltf

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"
)

func buildMorphedSharedMultiPrimGLB(tb testing.TB, nVerts, nTargets, nonZeroTargets int) []byte {
	tb.Helper()

	var bin bytes.Buffer
	pad4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}
	var bufferViews []map[string]any
	var accessors []map[string]any
	addBV := func(data []byte) int {
		pad4()
		off := bin.Len()
		bin.Write(data)
		idx := len(bufferViews)
		bufferViews = append(bufferViews, map[string]any{
			"buffer":     0,
			"byteOffset": off,
			"byteLength": len(data),
		})
		return idx
	}
	addVec3Acc := func(bv int, withMinMax bool) int {
		idx := len(accessors)
		acc := map[string]any{
			"bufferView":    bv,
			"componentType": 5126,
			"count":         nVerts,
			"type":          "VEC3",
		}
		if withMinMax {
			acc["min"] = []float32{0, 0, 0}
			acc["max"] = []float32{1, 1, 1}
		}
		accessors = append(accessors, acc)
		return idx
	}

	// Base POSITION, NORMAL, TEXCOORD_0 shared across two primitives.
	posBytes := make([]byte, nVerts*12)
	nrmBytes := make([]byte, nVerts*12)
	uvBytes := make([]byte, nVerts*8)
	for i := range nVerts {
		binary.LittleEndian.PutUint32(posBytes[i*12+0:], math.Float32bits(float32(i%32)/32))
		binary.LittleEndian.PutUint32(posBytes[i*12+4:], math.Float32bits(float32(i/32)/32))
		binary.LittleEndian.PutUint32(posBytes[i*12+8:], math.Float32bits(0))
		binary.LittleEndian.PutUint32(nrmBytes[i*12+8:], math.Float32bits(1))
		binary.LittleEndian.PutUint32(uvBytes[i*8+0:], math.Float32bits(float32(i%32)/32))
		binary.LittleEndian.PutUint32(uvBytes[i*8+4:], math.Float32bits(float32(i/32)/32))
	}
	posAcc := addVec3Acc(addBV(posBytes), true)
	nrmAcc := addVec3Acc(addBV(nrmBytes), false)
	uvBV := addBV(uvBytes)
	uvAcc := len(accessors)
	accessors = append(accessors, map[string]any{
		"bufferView":    uvBV,
		"componentType": 5126,
		"count":         nVerts,
		"type":          "VEC2",
	})

	// Two disjoint index ranges referencing the shared vertex attributes.
	nTris := (nVerts - 2) / 2
	if nTris < 2 {
		nTris = 2
	}
	mkIdxAcc := func(start int) int {
		idxBytes := make([]byte, nTris*3*4)
		for t := range nTris {
			v0 := uint32((start + t) % nVerts)
			v1 := uint32((start + t + 1) % nVerts)
			v2 := uint32((start + t + 2) % nVerts)
			binary.LittleEndian.PutUint32(idxBytes[(t*3+0)*4:], v0)
			binary.LittleEndian.PutUint32(idxBytes[(t*3+1)*4:], v1)
			binary.LittleEndian.PutUint32(idxBytes[(t*3+2)*4:], v2)
		}
		bv := addBV(idxBytes)
		idx := len(accessors)
		accessors = append(accessors, map[string]any{
			"bufferView":    bv,
			"componentType": 5125,
			"count":         nTris * 3,
			"type":          "SCALAR",
		})
		return idx
	}
	idx0 := mkIdxAcc(0)
	idx1 := mkIdxAcc(nTris)

	// Morph targets: first nonZeroTargets carry non-zero deltas, the rest are all-zero dense buffers.
	targets := make([]map[string]int, nTargets)
	zeroBuf := make([]byte, nVerts*12)
	for ti := range nTargets {
		if ti < nonZeroTargets {
			dp := make([]byte, nVerts*12)
			dn := make([]byte, nVerts*12)
			for i := range nVerts {
				binary.LittleEndian.PutUint32(dp[i*12+4:], math.Float32bits(0.01*float32(ti+1)))
				binary.LittleEndian.PutUint32(dn[i*12+0:], math.Float32bits(0.005*float32(ti+1)))
			}
			targets[ti] = map[string]int{
				"POSITION": addVec3Acc(addBV(dp), false),
				"NORMAL":   addVec3Acc(addBV(dn), false),
			}
		} else {
			targets[ti] = map[string]int{
				"POSITION": addVec3Acc(addBV(zeroBuf), false),
				"NORMAL":   addVec3Acc(addBV(zeroBuf), false),
			}
		}
	}

	// Embedded 32x32 PNG image.
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 8), G: uint8(y * 8), B: 128, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		tb.Fatal(err)
	}
	imgBV := addBV(pngBuf.Bytes())

	weights := make([]float32, nTargets)
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": bin.Len()}},
		"bufferViews": bufferViews,
		"accessors":   accessors,
		"images":      []map[string]any{{"bufferView": imgBV, "mimeType": "image/png"}},
		"textures":    []map[string]any{{"source": 0}},
		"materials": []map[string]any{
			{"pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}}},
		},
		"meshes": []map[string]any{
			{
				"name":    "character",
				"weights": weights,
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": nrmAcc, "TEXCOORD_0": uvAcc},
						"indices":    idx0,
						"material":   0,
						"targets":    targets,
					},
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": nrmAcc, "TEXCOORD_0": uvAcc},
						"indices":    idx1,
						"material":   0,
						"targets":    targets,
					},
				},
			},
		},
		"nodes":  []map[string]any{{"mesh": 0}},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		tb.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	pad4()
	binBytes := bin.Bytes()

	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(binBytes)
	var glb bytes.Buffer
	glb.Grow(totalLen)
	_ = binary.Write(&glb, binary.LittleEndian, glbMagic)
	_ = binary.Write(&glb, binary.LittleEndian, uint32(2))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(jsonBytes)))
	_ = binary.Write(&glb, binary.LittleEndian, glbChunkJSON)
	glb.Write(jsonBytes)
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(binBytes)))
	_ = binary.Write(&glb, binary.LittleEndian, glbChunkBIN)
	glb.Write(binBytes)
	return glb.Bytes()
}

func BenchmarkPass9_LoadFSGLBMorphed(b *testing.B) {
	glb := buildMorphedSharedMultiPrimGLB(b, 2048, 24, 4)
	fsys := fstest.MapFS{"char.glb": {Data: glb}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		doc, err := LoadFS(fsys, "char.glb")
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Meshes) != 1 {
			b.Fatalf("meshes = %d", len(doc.Meshes))
		}
	}
}
