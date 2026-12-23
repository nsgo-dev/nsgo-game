package thumbcache

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

const meshParticles3DYAML = `version: 1
shape:
  kind: mesh
  meshPath: models/tri.gltf
rate: 50
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
seed: 3
`

// triangleGLTF encodes a .gltf holding one unit right triangle in the XZ plane.
func triangleGLTF(t *testing.T) []byte {
	t.Helper()
	var buf []byte
	for _, v := range []float32{0, 0, 0, 0, 0, 1, 1, 0, 0} {
		buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"mesh": 0}},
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

// TestParticles3DThumbnailLoadsMeshShape checks that a 3D emitter with a mesh shape previews by loading the model its meshPath names from the project, now that the plain loader refuses mesh shapes (#4135).
func TestParticles3DThumbnailLoadsMeshShape(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "models", "tri.gltf"), triangleGLTF(t), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseParticles3D(root, []byte(meshParticles3DYAML))
	if err != nil {
		t.Fatalf("ParseParticles3D: %v", err)
	}
	if cfg.Shape.Surface().TriangleCount() != 1 {
		t.Fatalf("mesh surface has %d triangles, want 1", cfg.Shape.Surface().TriangleCount())
	}
	if img, err := renderParticles3DThumbnail(root, []byte(meshParticles3DYAML), 32); err != nil || img == nil {
		t.Fatalf("renderParticles3DThumbnail = %v, %v, want an image", img, err)
	}
	if _, err := ParseParticles3D("", []byte(meshParticles3DYAML)); err == nil {
		t.Fatal("ParseParticles3D without a project root loaded a mesh shape")
	}
}
