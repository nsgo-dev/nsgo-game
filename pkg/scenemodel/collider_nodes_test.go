package scenemodel_test

import (
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// cupModelGLTF encodes a unit box model whose nodes are nodes, every one a root of its one scene.
func cupModelGLTF(t *testing.T, nodes []any) []byte {
	t.Helper()
	spec := vcBoxSpec(t, vcRedToBlue)
	spec.colors = nil
	var gltfDoc map[string]any
	if err := json.Unmarshal(buildVCGLTF(t, spec), &gltfDoc); err != nil {
		t.Fatal(err)
	}
	roots := make([]int, len(nodes))
	for i := range roots {
		roots[i] = i
	}
	gltfDoc["nodes"] = nodes
	gltfDoc["scenes"] = []any{map[string]any{"nodes": roots}}
	gltfDoc["scene"] = 0
	data, err := json.Marshal(gltfDoc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestBuildHidesCollisionOnlyModelNodes checks that a model's collision-only nodes keep their scene3d nodes but draw nothing, while a drawn collider node (-convcol) still draws.
func TestBuildHidesCollisionOnlyModelNodes(t *testing.T) {
	data := cupModelGLTF(t, []any{
		map[string]any{"name": "Cup", "mesh": 0},
		map[string]any{"name": "Cup-left-convcolonly", "mesh": 0, "translation": []float64{-1, 0, 0}},
		map[string]any{"name": "Cup-right-colonly", "mesh": 0, "translation": []float64{1, 0, 0}},
		map[string]any{"name": "Handle-convcol", "mesh": 0, "translation": []float64{0, 1, 0}},
		map[string]any{"name": "Hidden", "mesh": 0, "extras": map[string]any{"collider": map[string]any{"shape": "box", "draw": false}}},
	})
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: cup
        model: models/cup.gltf
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/cup.gltf": &fstest.MapFile{Data: data}}))
	if err != nil {
		t.Fatal(err)
	}
	var drawn []string
	for _, d := range built.Drawables {
		drawn = append(drawn, d.Node.Name)
	}
	if len(drawn) != 2 || drawn[0] != "Cup" || drawn[1] != "Handle-convcol" {
		t.Fatalf("drawn nodes = %v, want [Cup Handle-convcol]", drawn)
	}
	m := built.Models["cup"]
	for ni := range 5 {
		if m == nil || m.Nodes[ni] == nil {
			t.Fatalf("glTF node %d has no scene3d node; collision-only nodes keep theirs for transforms and physics", ni)
		}
	}
}

// TestBuildPhysicsUsesModelColliderNodes checks the render path end to end: a dynamic body3d object whose model carries a convex decomposition falls as a compound of hulls built from the model Build loaded.
func TestBuildPhysicsUsesModelColliderNodes(t *testing.T) {
	// The unit box spans -0.5..0.5; the cup is two walls and a floor, open at the top, standing on y = 0.
	data := cupModelGLTF(t, []any{
		map[string]any{"name": "Cup", "mesh": 0, "translation": []float64{0, 0.5, 0}, "scale": []float64{2, 1, 1}},
		map[string]any{"name": "Floor-convcolonly", "mesh": 0, "translation": []float64{0, 0.1, 0}, "scale": []float64{2, 0.2, 1}},
		map[string]any{"name": "Left-convcolonly", "mesh": 0, "translation": []float64{-0.75, 0.5, 0}, "scale": []float64{0.5, 1, 1}},
		map[string]any{"name": "Right-convcolonly", "mesh": 0, "translation": []float64{0.75, 0.5, 0}, "scale": []float64{0.5, 1, 1}},
	})
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: floor
        "y": -0.5
        components:
          collider3d: {version: 1, shape: box, width: 20, height: 1, depth: 20}
      - id: cup
        "y": 2
        model: models/cup.gltf
        components:
          body3d: {version: 1, kind: dynamic, mass: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/cup.gltf": &fstest.MapFile{Data: data}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != 1 {
		t.Fatalf("drawables = %d, want only the visual Cup node", len(built.Drawables))
	}
	ph, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cup := ph.Bodies["cup"]
	if cup == nil || cup.Shape.Kind != physics3d.ShapeCompound || len(cup.Shape.Children) != 3 {
		t.Fatalf("cup body = %+v, want a compound of 3 hulls", cup)
	}
	for range 180 {
		ph.Step(time.Second / 60)
	}
	if y := ph.Bodies["cup"].Pos.Y; !(math.Abs(float64(y)) <= 0.05) {
		t.Fatalf("cup rests at y = %v, want 0 on the floor", y)
	}
}
