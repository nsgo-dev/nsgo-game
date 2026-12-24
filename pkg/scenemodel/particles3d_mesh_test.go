package scenemodel

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

const meshParticles3D = `version: 1
shape:
  kind: mesh
  meshPath: models/tri.gltf
rate: 50
maxParticles: 64
lifetimeMin: 5s
lifetimeMax: 5s
seed: 11
`

// raisedTriangleGLTF encodes a .gltf whose only node lifts a unit right triangle in the XZ plane to y = 5.
func raisedTriangleGLTF(t *testing.T) []byte {
	t.Helper()
	var buf []byte
	for _, v := range []float32{0, 0, 0, 0, 0, 1, 1, 0, 0} {
		buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"mesh": 0, "translation": []float32{0, 5, 0}}},
		"meshes":      []any{map[string]any{"primitives": []any{map[string]any{"attributes": map[string]int{"POSITION": 0}}}}},
		"accessors":   []any{map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 0, 1}}},
		"bufferViews": []any{map[string]any{"buffer": 0, "byteLength": len(buf)}},
		"buffers":     []any{map[string]any{"byteLength": len(buf), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf)}},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestBuildParticles3DMeshShapeEmitsFromModel checks that a particles3d file with a mesh shape loads its surface from the model meshPath names and spawns on it (#4135).
func TestBuildParticles3DMeshShapeEmitsFromModel(t *testing.T) {
	assets := NewAssets(fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(meshParticles3D)},
		"models/tri.gltf":            {Data: raisedTriangleGLTF(t)},
	})
	built, err := Build(particles3DScene(true), scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.StepParticles(500 * time.Millisecond)
	ps := built.Emitters3D[0].Emitter.AppendParticles(nil)
	if len(ps) == 0 {
		t.Fatal("mesh emitter spawned no particles")
	}
	for i, p := range ps {
		if pos := p.Position; !(math.Abs(float64(pos.Y-5)) <= 1e-4) || !(pos.X >= -1e-4) || !(pos.Z >= -1e-4) || !(pos.X+pos.Z <= 1+1e-4) {
			t.Fatalf("particle %d at %v, not on the model's triangle", i, pos)
		}
	}
}

func TestAssetsParticles3DMissingMeshNamesPath(t *testing.T) {
	assets := NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": {Data: []byte(meshParticles3D)}})
	_, err := assets.Particles3D("fx/sparks.particles3d.yaml")
	if err == nil || !strings.Contains(err.Error(), `"models/tri.gltf"`) || !strings.Contains(err.Error(), "shape.meshPath") {
		t.Fatalf("Particles3D error = %v, want one naming models/tri.gltf at shape.meshPath", err)
	}
}
