package scenemodel

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func buildSphereMeshForCacheTest(segs, rings int) render3d.Mesh {
	var m render3d.Mesh
	stride := segs + 1
	radii := make([]float32, rings+1)
	for row := 0; row <= rings; row++ {
		phi := math.Pi * float64(row) / float64(rings)
		s, c := float32(math.Sin(phi)), float32(math.Cos(phi))
		rad := 0.5 * s
		if rad < 1e-6 {
			rad, s = 0, 0
		}
		radii[row] = rad
		y := 0.5 * c
		v := float32(row) / float32(rings)
		for i := 0; i <= segs; i++ {
			a := 2 * math.Pi * float64(i) / float64(segs)
			sinA, cosA := float32(math.Sin(a)), float32(math.Cos(a))
			if i == segs {
				sinA, cosA = 0, 1
			}
			m.Positions = append(m.Positions, math3d.Vec3{X: rad * sinA, Y: y, Z: rad * cosA})
			m.Normals = append(m.Normals, math3d.Vec3{X: s * sinA, Y: c, Z: s * cosA}.Norm())
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(i) / float32(segs), Y: v})
		}
	}
	for row := 0; row < rings; row++ {
		for i := 0; i < segs; i++ {
			a := uint32(row*stride + i)
			d := uint32(row*stride + i + 1)
			c := uint32((row+1)*stride + i + 1)
			bl := uint32((row+1)*stride + i)
			if radii[row] != 0 {
				m.Indices = append(m.Indices, a, bl, d)
			}
			if radii[row+1] != 0 {
				m.Indices = append(m.Indices, d, bl, c)
			}
		}
	}
	return m
}

func encodeSingleMeshGLBForCacheTest(t *testing.T, m render3d.Mesh) []byte {
	t.Helper()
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
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"name": "Statue", "mesh": 0}},
		"meshes":      []any{map[string]any{"name": "StatueMesh", "primitives": []any{map[string]any{"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2}, "indices": 3}}}},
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
		t.Fatal(err)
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

// TestAssetsCachesSimplifiedLODMeshesAcrossBuilds verifies that repeated Build and BuildObject calls
// sharing the same *Assets reuse cached simplified LOD meshes without re-running SimplifyMesh.
func TestAssetsCachesSimplifiedLODMeshesAcrossBuilds(t *testing.T) {
	glb := encodeSingleMeshGLBForCacheTest(t, buildSphereMeshForCacheTest(32, 24))
	sidecar := []byte(`version: 2
model:
  lods:
    - minScreenRatio: 0.3
    - ratio: 0.25
      minScreenRatio: 0.08
    - ratio: 0.05
`)
	fsys := fstest.MapFS{
		"models/statue.glb":             {Data: glb},
		"models/statue.glb.import.yaml": {Data: sidecar},
	}
	assets := NewAssets(fsys)
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "statue", Model: "models/statue.glb"}},
		}},
	}

	b1, err := Build(sceneDoc, scene3d.NewNode("r1"), assets)
	if err != nil {
		t.Fatalf("first Build: %v", err)
	}
	h1, m1 := assets.simplifiedMeshStats()
	if h1 != 0 || m1 != 2 {
		t.Fatalf("after first Build: hits=%d misses=%d, want 0/2", h1, m1)
	}

	b2, err := Build(sceneDoc, scene3d.NewNode("r2"), assets)
	if err != nil {
		t.Fatalf("second Build: %v", err)
	}
	h2, m2 := assets.simplifiedMeshStats()
	if h2 != 2 || m2 != 2 {
		t.Fatalf("after second Build: hits=%d misses=%d, want 2/2", h2, m2)
	}

	// Verify the cached backing slices are shared directly across builds.
	p1 := b1.Drawables[0].Parts[0]
	p2 := b2.Drawables[0].Parts[0]
	for k := 1; k < 3; k++ {
		if &p1.LODs[k].Mesh.Positions[0] != &p2.LODs[k].Mesh.Positions[0] {
			t.Errorf("LOD %d did not reuse cached Positions slice across Builds", k)
		}
		if &p1.LODs[k].Mesh.Indices[0] != &p2.LODs[k].Mesh.Indices[0] {
			t.Errorf("LOD %d did not reuse cached Indices slice across Builds", k)
		}
	}

	// BuildObject sharing the same Assets must also hit the cache.
	if _, err := BuildObject(&sceneformat.ObjectDoc{ID: "statue_obj", Model: "models/statue.glb"}, scene3d.NewNode("r3"), assets); err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	h3, m3 := assets.simplifiedMeshStats()
	if h3 != 4 || m3 != 2 {
		t.Fatalf("after BuildObject: hits=%d misses=%d, want 4/2", h3, m3)
	}

	// Concurrent builds sharing a fresh Assets stay race-free and share cached entries.
	concAssets := NewAssets(fsys)
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Go(func() {
			for range 3 {
				if _, err := Build(sceneDoc, scene3d.NewNode("rc"), concAssets); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Build: %v", err)
	}
	hc, mc := concAssets.simplifiedMeshStats()
	if hc+mc != workers*3*2 {
		t.Fatalf("concurrent hits+misses = %d, want %d", hc+mc, workers*3*2)
	}
	if hc == 0 {
		t.Fatalf("expected concurrent cache hits, got hits=%d misses=%d", hc, mc)
	}
}
