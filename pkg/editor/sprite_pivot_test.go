package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// newPivotEditor opens a version 4 scene over an atlas whose frames carry bottom-centre pivots: walker at (100, 100) draws about its frame's pivot, and pinned at (200, 100) sets ignorePivot and draws about its top left.
func newPivotEditor(t *testing.T) *editor.Editor {
	t.Helper()
	atlases := sceneformat.AtlasMap{
		"hero": &sprite.Atlas{
			Image: core.ImageSource{URI: "asset:hero.png"},
			Frames: map[string]sprite.Frame{
				"stand": {Name: "stand", W: 16, H: 32, Width: 16, Height: 32, PivotX: 8, PivotY: 32},
				"lunge": {Name: "lunge", X: 16, W: 40, H: 30, Width: 40, Height: 30, PivotX: 12, PivotY: 30},
			},
		},
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 240,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "walker", X: 100, Y: 100, Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "stand"}},
				{ID: "pinned", X: 200, Y: 100, Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "stand", IgnorePivot: true}},
			},
		}},
	}
	ed, err := editor.New(doc, atlases)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetActiveLayer("actors")
	return ed
}

func TestHitTestFindsSpriteWhereItsFramePivotDrawsIt(t *testing.T) {
	ed := newPivotEditor(t)
	for _, c := range []struct {
		name   string
		wx, wy float32
		want   string
	}{
		{"above walker's position, inside its frame", 100, 90, "walker"},
		{"below walker's position, where a zero origin would draw it", 110, 120, ""},
		{"below pinned's position, which ignores the pivot", 208, 120, "pinned"},
		{"above pinned's position", 208, 90, ""},
	} {
		cx, cy := ed.WorldToCanvas(c.wx, c.wy)
		if got := ed.HitTest(cx, cy); got != c.want {
			t.Errorf("%s: HitTest(%v, %v) = %q, want %q", c.name, c.wx, c.wy, got, c.want)
		}
	}
}

func TestDroppingASpriteKeepsIgnorePivot(t *testing.T) {
	ed := newPivotEditor(t)
	cx, cy := ed.WorldToCanvas(208, 120)
	id, swapped, err := ed.DropAssetAt("hero/lunge", cx, cy)
	if err != nil || !swapped || id != "pinned" {
		t.Fatalf("DropAssetAt on pinned = %q, %v, %v; want pinned swapped", id, swapped, err)
	}
	pinned, _, _ := ed.FindObject("pinned")
	if pinned == nil || pinned.Sprite == nil {
		t.Fatalf("pinned after the drop = %+v, want a sprite", pinned)
	}
	if want := (sceneformat.SpriteRef{Atlas: "hero", Frame: "lunge", IgnorePivot: true}); *pinned.Sprite != want {
		t.Fatalf("pinned sprite after the drop = %+v, want %+v", *pinned.Sprite, want)
	}
	bo := ed.Built.Object("pinned")
	if bo == nil || bo.Sprite == nil {
		t.Fatal("pinned has no built sprite after the drop")
	}
	if bo.Sprite.OriginX != 0 || bo.Sprite.OriginY != 0 {
		t.Fatalf("pinned draws about (%v, %v) after the drop, want (0, 0)", bo.Sprite.OriginX, bo.Sprite.OriginY)
	}
}
