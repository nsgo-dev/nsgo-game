package scenemodel_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// lfsPointer is a strict Git LFS pointer standing in for unfetched content.
const lfsPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:1111111111111111111111111111111111111111111111111111111111111111\nsize 64\n"

// TestAssetsReportUnfetchedLFSPointer checks that the models, images, KTX2 textures, material textures and HDR panoramas a running game loads from a project report an unfetched Git LFS pointer instead of a glTF, KTX2 or image decode error.
func TestAssetsReportUnfetchedLFSPointer(t *testing.T) {
	fsys := fstest.MapFS{
		"models/robot.glb":              {Data: []byte(lfsPointer)},
		"models/robot.gltf":             {Data: []byte(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":4096,"uri":"robot.bin"}]}`)},
		"models/robot.bin":              {Data: []byte(lfsPointer)},
		"art/stone.png":                 {Data: []byte(lfsPointer)},
		"textures/stone.ktx2":           {Data: []byte(lfsPointer)},
		"materials/stone.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: art/stone.png\n")},
		"materials/ktx2.material.yaml":  {Data: []byte("type: material\nversion: 1\ntexture: textures/stone.ktx2\n")},
		"sky.hdr":                       {Data: []byte(lfsPointer)},
	}
	assets := scenemodel.NewAssets(fsys)
	buildWithMaterial := func(mat string) (any, error) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "l",
				Objects: []sceneformat.ObjectDoc{{
					ID:       "wall",
					Mesh:     sceneformat.MeshBox,
					Material: mat,
				}},
			}},
		}
		return scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	}
	for _, tc := range []struct {
		name string
		load func() (any, error)
	}{
		{"model", func() (any, error) { return assets.Model("models/robot.glb") }},
		{"model buffer", func() (any, error) { return assets.Model("models/robot.gltf") }},
		{"image", func() (any, error) { return assets.Image("art/stone.png") }},
		{"ktx2", func() (any, error) { return assets.KTX2("textures/stone.ktx2") }},
		{"material texture", func() (any, error) { return buildWithMaterial("materials/stone.material.yaml") }},
		{"material ktx2 texture", func() (any, error) { return buildWithMaterial("materials/ktx2.material.yaml") }},
		{"hdr", func() (any, error) { return assets.HDR("sky.hdr") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.load()
			if err == nil {
				t.Fatal("load succeeded with an unfetched Git LFS pointer")
			}
			for _, want := range []string{"Git LFS pointer, content not fetched", `run "git lfs pull" to fetch the content`} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}
