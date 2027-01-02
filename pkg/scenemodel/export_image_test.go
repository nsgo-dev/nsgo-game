package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// The textures of several materials, encoded on several cores, land in the slots they belong to, with one image for equal pictures, and a picture that cannot be written is reported for its slot.
func TestExportGLBPutsEachTextureInItsSlot(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - {id: a, mesh: box}
      - {id: b, mesh: box}
      - {id: c, mesh: box}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{}))
	if err != nil {
		t.Fatal(err)
	}
	picture := func(v int) *scenemodel.Texture {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for i := range 64 {
			img.SetNRGBA(i%8, i/8, color.NRGBA{uint8(v), uint8(i), 99, 255})
		}
		return &scenemodel.Texture{Image: img}
	}
	shared := picture(1)
	for i, d := range built.Drawables {
		p := &d.Parts[0]
		p.MaterialID = uint32(i)
		p.Material.BaseColorTexture, p.Material.NormalTexture, p.Material.EmissiveTexture = shared, picture(10+i), picture(77)
	}
	out := exportBytes(t, built, scenemodel.ExportOptions{})
	if !bytes.Equal(out, exportBytes(t, built, scenemodel.ExportOptions{})) {
		t.Error("the same model makes two files")
	}
	loaded, err := gltf.Load(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Materials) != 3 || len(loaded.Images) != 5 {
		t.Fatalf("the file holds %d materials and %d images, want 3 and 5", len(loaded.Materials), len(loaded.Images))
	}
	for i := range loaded.Materials {
		m := &loaded.Materials[i]
		for _, slot := range []struct {
			name string
			tex  int
			want int
		}{
			{"base color", m.BaseColorTexture.TextureIndex, 1},
			{"normal", m.NormalTexture.TextureIndex, 10 + i},
			{"emissive", m.EmissiveTexture.TextureIndex, 77},
		} {
			img, err := loaded.DecodeImage(loaded.Textures[slot.tex].ImageIndex())
			if err != nil {
				t.Fatal(err)
			}
			if r, _, _, _ := img.At(0, 0).RGBA(); int(r>>8) != slot.want {
				t.Errorf("material %d has picture %d as its %s, want %d", i, r>>8, slot.name, slot.want)
			}
		}
	}

	built.Drawables[1].Parts[0].Material.NormalTexture = &scenemodel.Texture{Image: image.NewNRGBA(image.Rect(0, 0, 0, 4))}
	if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil || !strings.Contains(err.Error(), "normal texture") {
		t.Errorf("an empty normal map gives error %v, want one that names the normal texture", err)
	}
}
