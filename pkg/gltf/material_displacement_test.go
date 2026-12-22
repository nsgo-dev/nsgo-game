package gltf_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func TestDisplacementParsing(t *testing.T) {
	load := func(ext string) (*gltf.Document, error) {
		return gltf.Load([]byte(`{"asset": {"version": "2.0"}, "extensionsUsed": ["KHR_materials_displacement"], "extensionsRequired": ["KHR_materials_displacement"], "textures": [{}, {}], "materials": [{"extensions": {"KHR_materials_displacement": `+ext+`}}]}`), nil)
	}
	doc, err := load(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	if d := doc.Materials[0].Displacement; d == nil || *d != (gltf.Displacement{Factor: 1}) {
		t.Fatalf("Displacement = %+v, want factor 1 and no offset or texture", d)
	}
	doc, err = load(`{"displacementGeometryFactor": 0.4, "displacementGeometryOffset": -0.2, "displacementGeometryTexture": {"index": 1}}`)
	if err != nil {
		t.Fatal(err)
	}
	if d := doc.Materials[0].Displacement; d.Factor != 0.4 || d.Offset != -0.2 || d.Texture == nil || d.Texture.TextureIndex != 1 {
		t.Fatalf("Displacement = %+v", d)
	}
	for _, bad := range []string{`[]`, `{"displacementGeometryFactor": "1"}`, `{"displacementGeometryOffset": 1e99}`, `{"displacementGeometryTexture": {"index": 9}}`} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "KHR_materials_displacement") {
			t.Errorf("%s: error %v, want one naming the extension", bad, err)
		}
	}
}
