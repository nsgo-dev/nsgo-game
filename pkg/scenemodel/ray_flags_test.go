package scenemodel_test

import (
	"image"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// TestBuildCarriesRayFlags checks that everything an object can draw gets its ray flags and that a child does not inherit them.
func TestBuildCarriesRayFlags(t *testing.T) {
	hm := world3d.NewHeightmap(5, 5, 1, 2)
	hm.Origin = math3d.Vec3{X: -2, Z: -2}
	height, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"sheet.png":         {Data: billboardSheetPNG(t)},
		"height.png":        {Data: height},
		"splat.png":         {Data: encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 4, 4)))},
		"land.terrain.yaml": {Data: []byte("version: 1\nname: Land\ncellSize: 1\nheightScale: 2\norigin: [-2, 0, -2]\nchunkSize: 4\nheightmap: height.png\nsplatMaps: [splat.png]\nlayers:\n  - {name: grass, color: [0.1, 0.7, 0.1]}\n")},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: w
    objects:
      - id: row
        mesh: box
        array: {count: 3, offset: [2, 0, 0]}
        fur: {count: 5, length: 0.1}
        rayVisibility: {camera: false, diffuse: true}
        holdout: true
        children:
          - id: child
            mesh: box
      - {id: text, label3d: {text: "AB", size: 0.5}, rayVisibility: {glossy: false}}
      - {id: card, sprite3d: {texture: sheet.png}, rayVisibility: {transmission: false, shadow: false}}
      - {id: land, terrain: land.terrain.yaml, shadowCatcher: true, rayVisibility: {diffuse: false}}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	row := scenemodel.RayFlags{Hidden: scenemodel.RayCamera, Holdout: true}
	want := map[string]scenemodel.RayFlags{"row": row, "child": {}}
	if len(built.Drawables) != 4 || len(built.Furs) != 3 || len(built.Labels3D) != 1 || len(built.Sprites3D) != 1 || built.Terrains["land"] == nil {
		t.Fatalf("built %d drawables, %d furs, %d labels and %d sprites", len(built.Drawables), len(built.Furs), len(built.Labels3D), len(built.Sprites3D))
	}
	for _, d := range built.Drawables {
		if d.Rays != want[d.Object] {
			t.Errorf("drawable of %q has %+v, want %+v", d.Object, d.Rays, want[d.Object])
		}
	}
	for _, f := range built.Furs {
		if f.Rays != row {
			t.Errorf("fur has %+v, want %+v", f.Rays, row)
		}
	}
	for what, got := range map[string][2]scenemodel.RayFlags{
		"label":   {built.Labels3D[0].Rays, {Hidden: scenemodel.RayGlossy}},
		"sprite":  {built.Sprites3D[0].Rays, {Hidden: scenemodel.RayTransmission | scenemodel.RayShadow}},
		"terrain": {built.Terrains["land"].Rays, {Hidden: scenemodel.RayDiffuse, ShadowCatcher: true}},
	} {
		if got[0] != got[1] {
			t.Errorf("%s has %+v, want %+v", what, got[0], got[1])
		}
	}
}
