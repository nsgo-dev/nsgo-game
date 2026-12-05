package sceneformat_test

import (
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"testing"
)

type arrayScenes map[string]*sceneformat.SceneDoc

func (s arrayScenes) Scene(path string) (*sceneformat.SceneDoc, error) { return s[path], nil }

func TestResolveArrayCopiesAndOverrides(t *testing.T) {
	child := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "mesh", Mesh: "box", Array: &sceneformat.ArrayDoc{Count: 2, Offset: [3]float32{1, 0, 0}}}}}}}
	parent := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "inst", Scene: "child.scene.yaml", Overrides: map[string]sceneformat.ObjectOverride{"mesh": {Mesh: sceneformat.String("box"), Array: &sceneformat.ArrayDoc{Count: 3, Offset: [3]float32{0, 2, 0}}}}}}}}}
	got, err := sceneformat.Resolve(parent, arrayScenes{"child.scene.yaml": child})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	obj := got.Layers[0].Objects[0].Children[0]
	if obj.Array == nil || obj.Array.Count != 3 || obj.Array.Offset != [3]float32{0, 2, 0} {
		t.Fatalf("resolved array = %+v", obj.Array)
	}
	obj.Array.Count = 9
	if child.Layers[0].Objects[0].Array.Count != 2 {
		t.Fatal("Resolve mutated source scene")
	}
}
