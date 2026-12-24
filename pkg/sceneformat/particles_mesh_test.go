package sceneformat_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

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

// TestParticlesEffect3DMeshShapeLoadsModel checks that Build loads the surface of a mesh shape in both an effect's inline 3D emitter and a 3D emitter file it names from the model meshPath names (#4135).
func TestParticlesEffect3DMeshShapeLoadsModel(t *testing.T) {
	const effectYAML = `version: 1
emitters3d:
  - config:
      shape: {kind: mesh, meshPath: models/tri.gltf}
      maxParticles: 16
      lifetimeMin: 1s
      lifetimeMax: 1s
  - file: fx/shards.particles3d.yaml
`
	const shardsYAML = `version: 1
shape: {kind: mesh, meshPath: models/tri.gltf}
maxParticles: 16
lifetimeMin: 1s
lifetimeMax: 1s
`
	fsys := fstest.MapFS{
		"fx/blast.effect.yaml":       {Data: []byte(effectYAML)},
		"fx/shards.particles3d.yaml": {Data: []byte(shardsYAML)},
		"models/tri.gltf":            {Data: raisedTriangleGLTF(t)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "fx",
			Objects: []sceneformat.ObjectDoc{{ID: "blast", Particles: &sceneformat.ParticlesRef{Effect: "fx/blast.effect.yaml"}}},
		}},
	}
	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	blast := built.Object("blast")
	if blast == nil || blast.Effect == nil {
		t.Fatalf("built blast object has nil Effect: %+v", blast)
	}
	for i, em := range blast.Effect.Emitters3D() {
		em.Burst(8)
		if em.Count() == 0 {
			t.Fatalf("3D emitter %d spawned no particles", i)
		}
		for j := range em.Count() {
			if p := em.Particle(j).Position; !(math.Abs(float64(p.Y-5)) <= 1e-4) {
				t.Fatalf("3D emitter %d particle %d at %v, not on the model's triangle", i, j, p)
			}
		}
	}

	delete(fsys, "models/tri.gltf")
	if _, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys}); err == nil || !strings.Contains(err.Error(), `"models/tri.gltf"`) {
		t.Fatalf("Build without the model: error = %v, want one naming models/tri.gltf", err)
	}
}
