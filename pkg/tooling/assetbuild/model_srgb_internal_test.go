package assetbuild

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// TestClassifyModelImageSRGBMaterialLayers checks that only specularColorTexture among the KHR_materials_specular, anisotropy and iridescence slots is encoded as sRGB.
func TestClassifyModelImageSRGBMaterialLayers(t *testing.T) {
	doc, err := gltf.Load([]byte(`{
		"asset": {"version": "2.0"},
		"images": [{"uri": "a.png"}, {"uri": "b.png"}, {"uri": "c.png"}, {"uri": "d.png"}, {"uri": "e.png"}],
		"textures": [{"source": 0}, {"source": 1}, {"source": 2}, {"source": 3}, {"source": 4}],
		"materials": [{"extensions": {
			"KHR_materials_specular": {"specularTexture": {"index": 0}, "specularColorTexture": {"index": 1}},
			"KHR_materials_anisotropy": {"anisotropyTexture": {"index": 2}},
			"KHR_materials_iridescence": {"iridescenceTexture": {"index": 3}, "iridescenceThicknessTexture": {"index": 4}}
		}}]
	}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := classifyModelImageSRGB(doc), []bool{false, true, false, false, false}; !slices.Equal(got, want) {
		t.Fatalf("sRGB = %v, want %v", got, want)
	}
}
