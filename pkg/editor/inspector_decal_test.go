package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestInspectorEditsDecalUnlit toggles a decal's unlit field from the inspector's decal section and undoes the change.
func TestInspectorEditsDecalUnlit(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "decals",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "scorch", Decal: &sceneformat.DecalDoc{Texture: "fx/scorch.png"}},
			},
		}},
	}
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetActiveLayer("world")
	ed.SelectObject("scorch")
	unlit := func() bool {
		o, _, _ := ed.FindObject("scorch")
		return o != nil && o.Decal != nil && o.Decal.Unlit
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 1400))

	app.Press("id:inspector-decal-unlit")
	if !unlit() {
		t.Fatal("pressing the decal's unlit switch left unlit false")
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if unlit() {
		t.Fatal("undo left the decal unlit")
	}
}
