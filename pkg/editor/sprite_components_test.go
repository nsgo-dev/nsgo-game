package editor_test

import (
	"fmt"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

type spriteComponentResolver struct {
	sceneformat.AtlasMap
	images map[string]core.ImageSource
}

func (r spriteComponentResolver) Image(p string) (core.ImageSource, error) {
	if img, ok := r.images[p]; ok {
		return img, nil
	}
	return core.ImageSource{}, fmt.Errorf("image %q not found", p)
}

func TestEditorKnowsTilingSpriteAndNineSliceComponents(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       1,
		Name:          "SpriteComponents",
		VirtualWidth:  320,
		VirtualHeight: 240,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "panel",
					X:  40,
					Y:  40,
					Components: map[string]any{
						sceneformat.NineSliceComponentName: map[string]any{
							"image": "ui/panel.png", "width": 160.0, "height": 80.0,
							"left": 3.0, "top": 3.0, "right": 3.0, "bottom": 3.0,
						},
					},
				},
				{
					ID: "band",
					X:  40,
					Y:  160,
					Components: map[string]any{
						sceneformat.TilingSpriteComponentName: map[string]any{
							"image": "ui/panel.png", "width": 200.0, "height": 32.0,
						},
					},
				},
			},
		}},
	}
	res := spriteComponentResolver{images: map[string]core.ImageSource{
		"ui/panel.png": {Pixels: image.NewRGBA(image.Rect(0, 0, 12, 12)), Size: core.Size{Width: 12, Height: 12}},
	}}
	ed, err := editor.New(doc, res)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}

	// Without a project registry the built-in schemas still validate the fields.
	if err := ed.SetComponentField("band", sceneformat.TilingSpriteComponentName, "tileScaleX", -1.0); err == nil {
		t.Fatal("SetComponentField accepted tiling_sprite tileScaleX -1, want a range error")
	}
	if err := ed.SetComponentField("panel", sceneformat.NineSliceComponentName, "horizontalStretch", "wobble"); err == nil {
		t.Fatal("SetComponentField accepted nineslice horizontalStretch \"wobble\", want an enum error")
	}

	// A click far from the origin but inside the component's box selects the object.
	for _, tc := range []struct {
		x, y float32
		want string
	}{
		{180, 100, "panel"},
		{220, 180, "band"},
	} {
		ed.SelectedID = ""
		ed.HandleCanvasPress(tc.x, tc.y)
		if ed.SelectedID != tc.want {
			t.Errorf("HandleCanvasPress(%v, %v) selected %q, want %q", tc.x, tc.y, ed.SelectedID, tc.want)
		}
	}
}
