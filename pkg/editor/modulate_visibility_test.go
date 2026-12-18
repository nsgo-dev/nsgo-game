package editor_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEditorHitTestAndDrawRespectLayerTransformAndZeroScale(t *testing.T) {
	frame := sprite.Frame{Name: "box", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16}
	atlas := &sprite.Atlas{
		Image:  core.ImageSource{URI: "actors.png"},
		Frames: map[string]sprite.Frame{"box": frame},
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Layer Transform",
		VirtualWidth:  200,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{{
			Name:     "rot",
			Space:    sceneformat.SpaceScreen,
			Order:    0,
			Scale:    sceneformat.Float32(2),
			Rotation: float32(math.Pi / 2),
			Objects: []sceneformat.ObjectDoc{{
				ID:      "hero",
				X:       10,
				Y:       0,
				OriginX: 8,
				OriginY: 8,
				Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
			}},
		}},
	}
	ed, err := editor.New(doc, sceneformat.AtlasMap{"actors": atlas})
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetCanvasSize(200, 200)
	ed.SetView2D(editor.View2D{X: 100, Y: 100, Zoom: 1})

	// Sprite local (10, 0) -> scale(2) (20, 0) -> rot(+pi/2) (0, 20) in screen coords.
	cx, cy := ed.ScreenToCanvas(0, 20)
	if got := ed.HitTest(cx, cy); got != "hero" {
		t.Fatalf("HitTest on rotated/scaled layer = %q, want hero", got)
	}
	// Unrotated point (20, 0) must miss.
	mx, my := ed.ScreenToCanvas(20, 0)
	if got := ed.HitTest(mx, my); got != "" {
		t.Fatalf("HitTest at unrotated point = %q, want empty", got)
	}

	// Explicit scale: 0 must hide the layer from both HitTest and viewport draw.
	docZero := doc.Clone()
	docZero.Layers[0].Scale = sceneformat.Float32(0)
	edZero, err := editor.New(docZero, sceneformat.AtlasMap{"actors": atlas})
	if err != nil {
		t.Fatalf("editor.New(zero scale): %v", err)
	}
	edZero.SetCanvasSize(200, 200)
	edZero.SetView2D(editor.View2D{X: 100, Y: 100, Zoom: 1})
	if got := edZero.HitTest(cx, cy); got != "" {
		t.Fatalf("zero-scale layer HitTest = %q, want empty", got)
	}
	d := &core.Drawing{}
	edZero.DrawViewport(d, core.Size{Width: 200, Height: 200})
	if imgs := gametest.ImageDraws(d); len(imgs) != 0 {
		t.Fatalf("zero-scale layer DrawViewport emitted %d images, want 0", len(imgs))
	}
}

func TestEditorObjectOverridesModulateVisibleVisibilityLayers(t *testing.T) {
	_, ed := setupOverrideProject(t, map[string]string{
		"scenes/base.scene.yaml": `version: 4
layers:
  - name: actors
    objects:
      - id: hero
        modulate: "#ff8080"
        selfModulate: "#80ffff"
        visible: true
        visibilityLayers: [p1]
`,
		"scenes/level.scene.yaml": `version: 4
inherits: scenes/base.scene.yaml
overrides:
  hero:
    modulate: "#4080ff"
    selfModulate: "#00ff00"
    visible: false
    visibilityLayers: [p2]
`,
	})

	fields := ed.ObjectOverrideFields("hero")
	for _, want := range []string{"modulate", "selfModulate", "visible", "visibilityLayers"} {
		if !slices.Contains(fields, want) {
			t.Fatalf("ObjectOverrideFields(hero) = %v, missing %q", fields, want)
		}
	}
	if got := ed.ObjectBaseValue("hero", "modulate"); got != "#ff8080" {
		t.Fatalf("ObjectBaseValue modulate = %q, want #ff8080", got)
	}
	if got := ed.ObjectBaseValue("hero", "selfModulate"); got != "#80ffff" {
		t.Fatalf("ObjectBaseValue selfModulate = %q, want #80ffff", got)
	}
	if got := ed.ObjectBaseValue("hero", "visible"); got != "true" {
		t.Fatalf("ObjectBaseValue visible = %q, want true", got)
	}
	if got := ed.ObjectBaseValue("hero", "visibilityLayers"); got != "p1" {
		t.Fatalf("ObjectBaseValue visibilityLayers = %q, want p1", got)
	}

	if err := ed.RevertObjectOverrideField("hero", "modulate"); err != nil {
		t.Fatalf("RevertObjectOverrideField(modulate): %v", err)
	}
	if err := ed.RevertObjectOverrideField("hero", "visible"); err != nil {
		t.Fatalf("RevertObjectOverrideField(visible): %v", err)
	}
	if err := ed.RevertObjectOverrideField("hero", "visibilityLayers"); err != nil {
		t.Fatalf("RevertObjectOverrideField(visibilityLayers): %v", err)
	}
	ov := ed.Doc.Overrides["hero"]
	if ov.Modulate != nil || ov.Visible != nil || ov.VisibilityLayers != nil {
		t.Fatalf("reverted fields still set: %+v", ov)
	}
	if ov.SelfModulate == nil || *ov.SelfModulate != "#00ff00" {
		t.Fatalf("unrelated selfModulate lost after revert: %+v", ov)
	}
}
