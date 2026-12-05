package scenemodel_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestProceduralMaterialSetsTheBaseColorTexture(t *testing.T) {
	fsys := fstest.MapFS{
		// floor and tiles describe the same checker, one with its defaults spelled out and its colors in another notation.
		"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nprocedural:\n  kind: checker\n  colors: ['#d8d8d8', '#3a3a3a']\n")},
		"materials/tiles.material.yaml": {Data: []byte("type: material\nversion: 1\nprocedural:\n  kind: checker\n  size: 256\n  scale: 8\n  colors: ['rgb(216, 216, 216)', '#3a3a3aff']\n")},
		"materials/pixel.material.yaml": {Data: []byte("type: material\nversion: 1\nfilter: nearest\nrepeat: false\nprocedural:\n  kind: noise\n  size: 32\n  seed: 42\n  colors: ['#f2efe9', '#9a9590', '#4a4744']\n")},
	}
	doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{
		{ID: "floor", Mesh: "plane", Material: "materials/floor.material.yaml"},
		{ID: "tiles", Mesh: "box", Material: "materials/tiles.material.yaml"},
		{ID: "ball", Mesh: "sphere", Material: "materials/pixel.material.yaml"},
	}}}}

	// No ImageResolver is needed: nothing is read from disk.
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), materialsOnly{resource.NewLibrary(fsys)})
	if err != nil {
		t.Fatal(err)
	}
	floor := built.Drawables[0].Parts[0].Material.BaseColorTexture
	if floor == nil || floor.Image == nil || floor.Image.Bounds().Dx() != 256 || !floor.Mipmaps || floor.Sampler.AddressU != gpu.AddressRepeat {
		t.Fatalf("floor texture = %+v, want a 256 pixel checker with linear repeat mipmapped sampling", floor)
	}
	if tiles := built.Drawables[1].Parts[0].Material.BaseColorTexture; tiles != floor {
		t.Errorf("tiles texture = %p, want the floor's %p: the specs are the same", tiles, floor)
	}
	pixel := built.Drawables[2].Parts[0].Material.BaseColorTexture
	if pixel == nil || pixel.Image.Bounds().Dx() != 32 || pixel.Mipmaps || pixel.Sampler.MagFilter != gpu.FilterNearest || pixel.Sampler.AddressU != gpu.AddressClampToEdge {
		t.Fatalf("noise texture = %+v, want a 32 pixel image with nearest clamped sampling and no mipmaps", pixel)
	}

	// Builds that share Assets share the generated texture.
	assets := scenemodel.NewAssets(fsys)
	first, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatal(err)
	}
	second, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatal(err)
	}
	a, b := first.Drawables[0].Parts[0].Material.BaseColorTexture, second.Drawables[1].Parts[0].Material.BaseColorTexture
	if a == nil || a != b {
		t.Errorf("textures across builds = %p and %p, want one shared texture", a, b)
	}
}
