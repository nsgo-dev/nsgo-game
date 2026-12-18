package sceneformat_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// TestRenderBuiltLetterboxesOverBackground renders a 100x50 scene into 200x200: the scene scales by 2 and centers vertically, so its sprite lands at twice its position plus the 50-pixel top bar, and the bars take the scene's background color (#3655).
func TestRenderBuiltLetterboxesOverBackground(t *testing.T) {
	tile := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := 0; i < len(tile.Pix); i += 4 {
		copy(tile.Pix[i:], []byte{240, 180, 40, 255})
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, tile); err != nil {
		t.Fatal(err)
	}
	atlas, err := sprite.LoadAtlas(core.ImageSource{Data: pngBuf.Bytes()}, []byte(`{"frames":{"hero":{"frame":{"x":0,"y":0,"w":16,"h":16}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse([]byte(`version: 1
name: Letterbox
virtualWidth: 100
virtualHeight: 50
backgroundColor: '#204060'
layers:
  - name: main
    objects:
      - id: hero
        x: 50
        "y": 25
        sprite: {atlas: actors, frame: hero}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"actors": atlas})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	img, err := sceneformat.RenderBuilt(built, 200, 200)
	if err != nil {
		t.Fatalf("RenderBuilt: %v", err)
	}
	bg := color.RGBA{R: 0x20, G: 0x40, B: 0x60, A: 255}
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{101, 101, color.RGBA{R: 240, G: 180, B: 40, A: 255}}, // the sprite, scaled and shifted below the top bar
		{51, 26, bg},   // where the sprite would be without scaling: the top bar
		{100, 10, bg},  // top bar
		{100, 190, bg}, // bottom bar
		{10, 100, bg},  // inside the scene, away from the sprite
	} {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("pixel (%d, %d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}

	empty, err := sceneformat.RenderBuilt(nil, 4, 4)
	if err != nil {
		t.Fatalf("RenderBuilt(nil): %v", err)
	}
	if got, want := empty.RGBAAt(0, 0), (color.RGBA{R: 0x10, G: 0x14, B: 0x1f, A: 255}); got != want {
		t.Errorf("RenderBuilt(nil) pixel = %v, want the default background %v", got, want)
	}
	if _, err := sceneformat.RenderBuilt(built, 0, 10); err == nil {
		t.Error("RenderBuilt(0x10) succeeded, want an error")
	}
}

func TestSceneDocHas3D(t *testing.T) {
	scaleZ := float32(2)
	for _, c := range []struct {
		name string
		doc  *sceneformat.SceneDoc
		want bool
	}{
		{"nil", nil, false},
		{"2D objects", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{ID: "a", X: 3}}}}}, false},
		{"version 3 with a mesh", &sceneformat.SceneDoc{Version: 3, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{ID: "a", Mesh: sceneformat.MeshBox}}}}}, false},
		{"environment", &sceneformat.SceneDoc{Version: 4, Environment: &sceneformat.EnvironmentDoc{}}, true},
		{"nested mesh", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{ID: "a", Children: []sceneformat.ObjectDoc{{ID: "b", Mesh: sceneformat.MeshBox}}}}}}}, true},
		{"Z position", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{ID: "a", PosZ: 1}}}}}, true},
		{"Z scale", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{ID: "a", ScaleZ: &scaleZ}}}}}, true},
	} {
		if got := c.doc.Has3D(); got != c.want {
			t.Errorf("%s: Has3D() = %v, want %v", c.name, got, c.want)
		}
	}
}
