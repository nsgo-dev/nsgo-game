package sceneformat_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func buildBench3DSceneDoc(numObjects int) *sceneformat.SceneDoc {
	scaleOne := float32(1)
	lightIntensity := float32(3.5)
	visible := true
	recvShadow := true
	objs := make([]sceneformat.ObjectDoc, 0, numObjects)
	for i := range numObjects {
		id := fmt.Sprintf("prop_%03d", i)
		obj := sceneformat.ObjectDoc{
			ID:            id,
			Name:          fmt.Sprintf("Prop %d", i),
			X:             float32(i%20) * 2.5,
			Y:             0.5,
			PosZ:          float32(i/20) * -3.0,
			RotY:          float32(i) * 0.15,
			ScaleX:        &scaleOne,
			ScaleY:        &scaleOne,
			ScaleZ:        &scaleOne,
			Visible:       &visible,
			ReceiveShadow: &recvShadow,
			CastShadow:    "on",
			Model:         "models/chair.glb",
			Material:      "materials/wood.material.yaml",
			Groups:        []string{"props", "static"},
			Properties: map[string]any{
				"tag":   "furniture",
				"score": 10.0,
				"room":  "office",
			},
		}
		if i%25 == 0 {
			obj.Light = &sceneformat.LightDoc{
				Kind:      sceneformat.LightPoint,
				Color:     "#fff4e0",
				Intensity: &lightIntensity,
				Range:     12,
			}
			obj.Model = ""
			obj.Material = ""
		}
		if i%10 == 0 {
			obj.Children = []sceneformat.ObjectDoc{
				{
					ID:         id + "_child",
					X:          0,
					Y:          1.0,
					PosZ:       0,
					Mesh:       "box",
					Material:   "materials/trim.material.yaml",
					CastShadow: "on",
				},
			}
		}
		objs = append(objs, obj)
	}
	return &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "OfficeBenchmarkScene",
		BackgroundColor: "#1b2028",
		Layers: []sceneformat.LayerDoc{
			{
				Name:    "world",
				Space:   sceneformat.SpaceWorld,
				Objects: objs,
			},
		},
	}
}

func BenchmarkParse3DScene(b *testing.B) {
	doc := buildBench3DSceneDoc(200)
	raw, err := sceneformat.Encode(doc)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		parsed, err := sceneformat.Parse(raw)
		if err != nil {
			b.Fatal(err)
		}
		_ = parsed
	}
}

func BenchmarkValidate3DScene(b *testing.B) {
	doc := buildBench3DSceneDoc(200)
	b.ReportAllocs()
	for b.Loop() {
		if err := sceneformat.Validate(doc); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncode3DScene(b *testing.B) {
	doc := buildBench3DSceneDoc(200)
	b.ReportAllocs()
	for b.Loop() {
		out, err := sceneformat.Encode(doc)
		if err != nil {
			b.Fatal(err)
		}
		_ = out
	}
}

func BenchmarkClone3DScene(b *testing.B) {
	doc := buildBench3DSceneDoc(200)
	b.ReportAllocs()
	for b.Loop() {
		cp := doc.Clone()
		_ = cp
	}
}
