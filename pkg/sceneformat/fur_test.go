package sceneformat

import (
	"gopkg.in/yaml.v3"
	"testing"
)

func TestFurRoundTrip(t *testing.T) {
	d := SceneDoc{Version: 4, Layers: []LayerDoc{{Name: "l", Objects: []ObjectDoc{{ID: "ball", Mesh: "sphere", Fur: &FurDoc{Version: 2, Count: 10, Length: .1, Segments: 4}}}}}}
	b, e := yaml.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	var got SceneDoc
	if e = DecodeYAML(b, &got); e != nil {
		t.Fatal(e)
	}
	if got.Layers[0].Objects[0].Fur.Count != 10 {
		t.Fatal("fur lost")
	}
}
