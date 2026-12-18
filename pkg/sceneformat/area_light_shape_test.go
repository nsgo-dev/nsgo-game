package sceneformat_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestAreaLightShapeLightmapHash checks that an explicit rect keeps the hash an unset shape gives, so existing bakes stay current, and that a disk changes it.
func TestAreaLightShapeLightmapHash(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: panel\n        light: {kind: area, size: [1, 1], bake: static}\n"))
	if err != nil {
		t.Fatal(err)
	}
	h0 := sceneformat.LightmapSceneHash(doc)
	rect := doc.Clone()
	rect.Layers[0].Objects[0].Light.Shape = sceneformat.AreaRect
	if h := sceneformat.LightmapSceneHash(rect); h != h0 {
		t.Fatal("shape: rect changed the lightmap hash of a rectangular area light")
	}
	disk := doc.Clone()
	disk.Layers[0].Objects[0].Light.Shape = sceneformat.AreaDisk
	if h := sceneformat.LightmapSceneHash(disk); h == h0 {
		t.Fatal("shape: disk did not change the lightmap hash")
	}
}

func TestMergeKeepsAreaLightShape(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "panel", Light: &sceneformat.LightDoc{Kind: sceneformat.LightArea, Size: [2]float32{1, 1}}}},
		}},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)
	ours.Layers[0].Objects[0].Light.Shape = sceneformat.AreaDisk
	theirs.Layers[0].Objects[0].Light.Color = "#ffeedd"
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if l := res.Doc.Layers[0].Objects[0].Light; l.Shape != sceneformat.AreaDisk || l.Color != "#ffeedd" {
		t.Fatalf("merged light = %+v", l)
	}

	theirs.Layers[0].Objects[0].Light.Shape = sceneformat.AreaRect
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasConflicts() {
		t.Fatal("conflicting shape edits merged without a conflict")
	}
}
