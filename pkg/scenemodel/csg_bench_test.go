package scenemodel

import (
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func benchCSGAssets() *Assets {
	return NewAssets(fstest.MapFS{
		"materials/plaster.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Plaster\nbaseColor: '#d9d2c5'\nroughness: 0.9\n")},
		"materials/inner.material.yaml":   &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Inner\nbaseColor: '#5c7a99'\nroughness: 0.85\n")},
		"materials/trim.material.yaml":    &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Trim\nbaseColor: '#c96f4b'\nroughness: 0.6\n")},
	})
}

func benchCSGSceneDoc(rooms int) *sceneformat.SceneDoc {
	objs := make([]sceneformat.ObjectDoc, 0, rooms)
	for i := range rooms {
		w := float32(6.0 + float64(i%5)*0.25)
		objs = append(objs, sceneformat.ObjectDoc{
			ID:       fmt.Sprintf("room_%d", i),
			X:        float32(i) * 12,
			Material: "materials/plaster.material.yaml",
			CSG:      &sceneformat.CSGDoc{Op: "union"},
			Children: []sceneformat.ObjectDoc{
				{
					ID:  fmt.Sprintf("room_%d_shell", i),
					CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{w, 4, 6}},
				},
				{
					ID:       fmt.Sprintf("room_%d_cutouts", i),
					Material: "materials/inner.material.yaml",
					CSG:      &sceneformat.CSGDoc{Op: "subtract"},
					Children: []sceneformat.ObjectDoc{
						{
							ID:  fmt.Sprintf("room_%d_hollow", i),
							CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{w - 0.4, 3.6, 5.6}},
						},
						{
							ID:       fmt.Sprintf("room_%d_door", i),
							Material: "materials/trim.material.yaml",
							X:        w * 0.48,
							Y:        -0.6,
							CSG:      &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1.0, 2.4, 1.4}, Op: "union"},
						},
						{
							ID:       fmt.Sprintf("room_%d_window", i),
							Material: "materials/trim.material.yaml",
							Y:        0.4,
							PosZ:     2.9,
							CSG:      &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1.8, 1.2, 1.0}, Op: "union"},
						},
					},
				},
			},
		})
	}
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{Name: "world", Objects: objs},
		},
	}
}

func BenchmarkBuildCSGSceneCacheHit(b *testing.B) {
	doc := benchCSGSceneDoc(40)
	assets := benchCSGAssets()
	ClearCSGCache()
	if _, err := Build(doc, scene3d.NewNode("warmup"), assets); err != nil {
		b.Fatalf("warmup Build: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Build(doc, scene3d.NewNode("root"), assets); err != nil {
			b.Fatalf("Build: %v", err)
		}
	}
}

func BenchmarkBuildCSGSceneCold(b *testing.B) {
	doc := benchCSGSceneDoc(8)
	assets := benchCSGAssets()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ClearCSGCache()
		if _, err := Build(doc, scene3d.NewNode("root"), assets); err != nil {
			b.Fatalf("Build: %v", err)
		}
	}
}

func BenchmarkObjectDocPath(b *testing.B) {
	doc := benchCSGSceneDoc(40)
	objs := doc.Layers[0].Objects
	last := &objs[len(objs)-1]
	target := &last.Children[1].Children[2]
	base := []string{"layers", "0", "objects"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p := objectDocPath(base, objs, target)
		if len(p) == 0 {
			b.Fatal("expected non-empty path")
		}
	}
}
