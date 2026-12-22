package editormcp_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// A scene_edit that swaps a sprite's frame keeps the object's ignorePivot, which the {atlas, frame} it takes cannot name.
func TestSceneEditSpriteKeepsIgnorePivot(t *testing.T) {
	f := openFixture(t)
	hero, _, _ := f.ed.FindObject("hero")
	if hero == nil || hero.Sprite == nil {
		t.Fatalf("fixture hero = %+v, want a sprite", hero)
	}
	f.ed.Doc.Version = sceneformat.CurrentVersion
	hero.Sprite.IgnorePivot = true
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	mustOK(t, call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{
		map[string]any{"op": "set", "id": "hero", "fields": map[string]any{"sprite": map[string]any{"atlas": "actors", "frame": "slime"}}},
	}}))
	hero, _, _ = f.ed.FindObject("hero")
	if hero == nil || hero.Sprite == nil {
		t.Fatalf("hero after the edit = %+v, want a sprite", hero)
	}
	if want := (sceneformat.SpriteRef{Atlas: "actors", Frame: "slime", IgnorePivot: true}); *hero.Sprite != want {
		t.Fatalf("hero sprite after the edit = %+v, want %+v", *hero.Sprite, want)
	}
}
