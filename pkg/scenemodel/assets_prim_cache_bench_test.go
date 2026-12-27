package scenemodel

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// encodeNormalMappedSphereGLB encodes a rigid sphere mesh with a PNG normal map
// and no authored TANGENT attribute into a valid GLB so Assets.Model loads it
// through gltf.LoadModelFS and Build must run GenerateMikkTSpaceTangents.
func encodeNormalMappedSphereGLB(tb testing.TB, segs, rings int) []byte {
	tb.Helper()
	m := buildSphereMeshForCacheTest(segs, rings)
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.Set(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		tb.Fatal(err)
	}

	var bin bytes.Buffer
	type bv struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		Target     int `json:"target,omitempty"`
	}
	var views []bv
	addView := func(data []byte, target int) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		views = append(views, bv{ByteOffset: bin.Len(), ByteLength: len(data), Target: target})
		bin.Write(data)
		return len(views) - 1
	}
	packVec3 := func(vs []math3d.Vec3) ([]byte, [3]float32, [3]float32) {
		minP := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
		maxP := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
		out := make([]byte, len(vs)*12)
		for i, v := range vs {
			for k, c := range [3]float32{v.X, v.Y, v.Z} {
				minP[k], maxP[k] = min(minP[k], c), max(maxP[k], c)
			}
			binary.LittleEndian.PutUint32(out[i*12+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(out[i*12+4:], math.Float32bits(v.Y))
			binary.LittleEndian.PutUint32(out[i*12+8:], math.Float32bits(v.Z))
		}
		return out, minP, maxP
	}
	packVec2 := func(vs []math3d.Vec2) []byte {
		out := make([]byte, len(vs)*8)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[i*8+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(out[i*8+4:], math.Float32bits(v.Y))
		}
		return out
	}

	posBytes, minP, maxP := packVec3(m.Positions)
	nrmBytes, _, _ := packVec3(m.Normals)
	uvBytes := packVec2(m.UVs)
	idxBytes := make([]byte, len(m.Indices)*4)
	for i, idx := range m.Indices {
		binary.LittleEndian.PutUint32(idxBytes[i*4:], idx)
	}

	posView := addView(posBytes, 34962)
	nrmView := addView(nrmBytes, 34962)
	uvView := addView(uvBytes, 34962)
	idxView := addView(idxBytes, 34963)
	imgView := addView(pngBuf.Bytes(), 0)
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	doc := map[string]any{
		"asset":    map[string]any{"version": "2.0"},
		"scene":    0,
		"scenes":   []any{map[string]any{"nodes": []int{0}}},
		"nodes":    []any{map[string]any{"name": "Prop", "mesh": 0}},
		"images":   []any{map[string]any{"mimeType": "image/png", "bufferView": imgView}},
		"textures": []any{map[string]any{"source": 0}},
		"materials": []any{map[string]any{
			"name":          "NormalMat",
			"normalTexture": map[string]any{"index": 0},
		}},
		"meshes": []any{map[string]any{
			"name": "PropMesh",
			"primitives": []any{map[string]any{
				"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
				"indices":    3,
				"material":   0,
			}},
		}},
		"buffers":     []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": views,
		"accessors": []any{
			map[string]any{"bufferView": posView, "componentType": 5126, "count": len(m.Positions), "type": "VEC3", "min": minP[:], "max": maxP[:]},
			map[string]any{"bufferView": nrmView, "componentType": 5126, "count": len(m.Normals), "type": "VEC3"},
			map[string]any{"bufferView": uvView, "componentType": 5126, "count": len(m.UVs), "type": "VEC2"},
			map[string]any{"bufferView": idxView, "componentType": 5125, "count": len(m.Indices), "type": "SCALAR"},
		},
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		tb.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	var glb bytes.Buffer
	totalLen := 12 + 8 + len(jsonBytes) + 8 + bin.Len()
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x46546C67))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(2))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(jsonBytes)))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x4E4F534A))
	glb.Write(jsonBytes)
	_ = binary.Write(&glb, binary.LittleEndian, uint32(bin.Len()))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x004E4942))
	glb.Write(bin.Bytes())
	return glb.Bytes()
}

func assertBuiltHasTangents(tb testing.TB, built *Built, wantDrawables int) {
	tb.Helper()
	if len(built.Drawables) != wantDrawables {
		tb.Fatalf("drawables = %d, want %d", len(built.Drawables), wantDrawables)
	}
	p := built.Drawables[0].Parts[0]
	if len(p.Mesh.Tangents) == 0 || len(p.Mesh.Tangents) != len(p.Mesh.Positions) {
		tb.Fatalf("expected generated tangents for %d vertices, got %d", len(p.Mesh.Positions), len(p.Mesh.Tangents))
	}
}

func BenchmarkBuildSharedAssetsNormalMappedRigidGLTF(b *testing.B) {
	glb := encodeNormalMappedSphereGLB(b, 32, 20)
	assets := NewAssets(fstest.MapFS{"models/prop.glb": {Data: glb}})
	scene := makeRepeatedInstancesScene("models/prop.glb", 1)

	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	assertBuiltHasTangents(b, warm, 1)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 1 {
			b.Fatalf("drawables = %d, want 1", len(built.Drawables))
		}
	}
}

func BenchmarkBuildSharedAssetsNormalMappedSkinnedGLTF(b *testing.B) {
	doc := makeNormalMappedSkinnedDoc(b, 32, 20)
	assets := NewAssets(fstest.MapFS{})
	assets.models["models/hero.glb"] = doc
	scene := makeRepeatedInstancesScene("models/hero.glb", 1)

	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	assertBuiltHasTangents(b, warm, 1)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 1 {
			b.Fatalf("drawables = %d, want 1", len(built.Drawables))
		}
	}
}

func BenchmarkBuildSharedAssetsRepeatedNormalMappedSkinnedGLTF(b *testing.B) {
	doc := makeNormalMappedSkinnedDoc(b, 32, 20)
	assets := NewAssets(fstest.MapFS{})
	assets.models["models/hero.glb"] = doc
	scene := makeRepeatedInstancesScene("models/hero.glb", 12)

	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	assertBuiltHasTangents(b, warm, 12)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 12 {
			b.Fatalf("drawables = %d, want 12", len(built.Drawables))
		}
	}
}

func BenchmarkBuildSharedAssetsNormalMappedFurnishingsScene(b *testing.B) {
	const numModels = 6
	glb := encodeNormalMappedSphereGLB(b, 32, 20)
	fsys := make(fstest.MapFS, numModels)
	objs := make([]sceneformat.ObjectDoc, numModels)
	for i := range numModels {
		modelPath := fmt.Sprintf("models/furnishing_%d.glb", i)
		fsys[modelPath] = &fstest.MapFile{Data: glb}
		objs[i] = sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("prop_%d", i),
			Model: modelPath,
			X:     float32(i) * 2.5,
		}
	}
	assets := NewAssets(fsys)
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "room", Objects: objs}},
	}

	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	assertBuiltHasTangents(b, warm, numModels)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != numModels {
			b.Fatalf("drawables = %d, want %d", len(built.Drawables), numModels)
		}
	}
}
