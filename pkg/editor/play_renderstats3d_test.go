package editor_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// TestEditorPlayModeCountsLive3DDrawables verifies that while Play mode runs in
// ViewMode3D, adding and removing 3D objects in the live play document updates
// RenderStats3D to reflect the current live drawables.
func TestEditorPlayModeCountsLive3DDrawables(t *testing.T) {
	scale6 := float32(6)
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "Play3D",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "floor", ScaleX: &scale6, ScaleZ: &scale6, Mesh: sceneformat.MeshPlane},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetViewMode(editor.ViewMode3D)
	ed.SetCanvasSize(320, 240)

	if stats := ed.RenderStats3D(); stats.TotalItems != 1 {
		t.Fatalf("pre-play TotalItems = %d, want 1", stats.TotalItems)
	}

	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	if err := ed.PlayIn(root); err != nil {
		t.Fatalf("PlayIn: %v", err)
	}
	t.Cleanup(func() { _ = ed.Stop() })

	if stats := ed.RenderStats3D(); stats.TotalItems != 1 {
		t.Fatalf("play start TotalItems = %d, want 1", stats.TotalItems)
	}

	// Simulate gameplay spawning a 3D projectile object during Play mode.
	ed.Doc.Layers[0].Objects = append(ed.Doc.Layers[0].Objects, sceneformat.ObjectDoc{
		ID:   "bolt_1",
		Y:    1,
		Mesh: sceneformat.MeshSphere,
	})
	ed.PlayTick(time.Second / 60)

	if stats := ed.RenderStats3D(); stats.TotalItems != 2 {
		t.Fatalf("after spawn during play TotalItems = %d, want 2", stats.TotalItems)
	}

	// Simulate despawning the projectile.
	ed.Doc.Layers[0].Objects = ed.Doc.Layers[0].Objects[:1]
	ed.PlayTick(time.Second / 60)

	if stats := ed.RenderStats3D(); stats.TotalItems != 1 {
		t.Fatalf("after despawn during play TotalItems = %d, want 1", stats.TotalItems)
	}
}
