package scenemodel_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// lfsPointer is a strict Git LFS pointer standing in for unfetched content.
const lfsPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:1111111111111111111111111111111111111111111111111111111111111111\nsize 64\n"

// TestAssetsReportUnfetchedLFSPointer checks that the models, images, KTX2 textures, material textures and HDR panoramas a running game loads from a project report an unfetched Git LFS pointer, as a *loaderr.Error naming the file, instead of a glTF, KTX2 or image decode error.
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
		file string
		load func() (any, error)
	}{
		{"model", "models/robot.glb", func() (any, error) { return assets.Model("models/robot.glb") }},
		{"model buffer", "models/robot.gltf", func() (any, error) { return assets.Model("models/robot.gltf") }},
		{"image", "art/stone.png", func() (any, error) { return assets.Image("art/stone.png") }},
		{"ktx2", "textures/stone.ktx2", func() (any, error) { return assets.KTX2("textures/stone.ktx2") }},
		{"material texture", "art/stone.png", func() (any, error) { return buildWithMaterial("materials/stone.material.yaml") }},
		{"material ktx2 texture", "textures/stone.ktx2", func() (any, error) { return buildWithMaterial("materials/ktx2.material.yaml") }},
		{"hdr", "sky.hdr", func() (any, error) { return assets.HDR("sky.hdr") }},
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
			if e, ok := loaderr.As(err); !ok || e.File != tc.file {
				t.Fatalf("error %q is not a *loaderr.Error naming %s", err, tc.file)
			}
		})
	}
}
