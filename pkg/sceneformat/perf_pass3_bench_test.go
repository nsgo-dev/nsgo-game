package sceneformat_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func BenchmarkParseWithRegistryAndLayers(b *testing.B) {
	doc := buildBench3DSceneDoc(200)
	// Attach simple components to a subset of objects so component & physics-layer validation both run.
	for i := range doc.Layers[0].Objects {
		if i%4 == 0 {
			doc.Layers[0].Objects[i].Components = map[string]any{
				"collider3d": map[string]any{
					"layer": "props",
				},
			}
		}
	}
	raw, err := sceneformat.Encode(doc)
	if err != nil {
		b.Fatal(err)
	}
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "collider3d",
		Fields: []sceneformat.Field{
			{Name: "layer", Kind: sceneformat.FieldString},
		},
	}); err != nil {
		b.Fatal(err)
	}
	layers, err := sceneformat.NewPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
		{Name: "default", Bit: 0},
		{Name: "props", Bit: 1},
		{Name: "player", Bit: 2},
	})
	if err != nil {
		b.Fatal(err)
	}
	opts := sceneformat.ParseOptions{
		File:          "office.scene.yaml",
		Components:    reg,
		PhysicsLayers: layers,
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		parsed, err := sceneformat.ParseWith(raw, opts)
		if err != nil {
			b.Fatal(err)
		}
		if len(parsed.Layers) == 0 {
			b.Fatal("empty layers")
		}
	}
}
