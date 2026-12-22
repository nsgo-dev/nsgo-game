package sceneformat_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLocalMaterialHotReloadMergesDisplacement(t *testing.T) {
	const path = "materials/relief.material.yaml"
	lib := resource.NewLibrary(fstest.MapFS{path: {Data: []byte("type: material\nversion: 1\ndisplacement:\n  texture: textures/a.png\n  scale: 0.1\n")}})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Relief",
		Layers: []sceneformat.LayerDoc{{Name: "actors", Objects: []sceneformat.ObjectDoc{
			{ID: "untouched", Material: path, LocalMaterial: true},
			{ID: "edited", Material: path, LocalMaterial: true},
		}}},
	}
	built, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib})
	if err != nil {
		t.Fatal(err)
	}
	untouched, edited := built.Object("untouched"), built.Object("edited")
	*edited.Material.Displacement.Scale = 0.9
	if loaded, err := lib.Reload(path, []byte("type: material\nversion: 1\ndisplacement:\n  texture: textures/b.png\n  scale: 0.2\n  midlevel: 0\n  vector: true\n")); !loaded || err != nil {
		t.Fatalf("Reload = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()
	for _, tc := range []struct {
		obj   string
		got   *resource.DisplacementMap
		scale float32
	}{{"untouched", untouched.Material.Displacement, 0.2}, {"edited", edited.Material.Displacement, 0.9}} {
		if d := tc.got; d == nil || d.Texture != "textures/b.png" || d.EffectiveScale() != tc.scale || d.EffectiveMidlevel() != 0 || !d.Vector {
			t.Errorf("%s: Displacement = %+v, want b.png at scale %v", tc.obj, d, tc.scale)
		}
	}
	if loaded, err := lib.Reload(path, []byte("type: material\nversion: 1\n")); !loaded || err != nil {
		t.Fatalf("Reload = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()
	if untouched.Material.Displacement != nil {
		t.Errorf("Displacement = %+v after the file dropped it", untouched.Material.Displacement)
	}
}
