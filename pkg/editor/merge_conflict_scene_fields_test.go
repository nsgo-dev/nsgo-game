package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestMergeConflictSceneTheirsKeepsPartitionAndLightmaps resolves scene-scope partition and lightmaps conflicts as Theirs and checks the built result holds Theirs.
func TestMergeConflictSceneTheirsKeepsPartitionAndLightmaps(t *testing.T) {
	newDoc := func(lightmaps string, cellSize float64) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version:   sceneformat.CurrentVersion,
			Name:      "Level",
			Lightmaps: lightmaps,
			Partition: &sceneformat.Partition{CellSize: cellSize, LoadRadius: 1, UnloadRadius: 2},
			Layers: []sceneformat.LayerDoc{{
				Name:    "world",
				Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 10, Y: 10}},
			}},
		}
	}
	baseDoc := newDoc("scenes/base.lightmaps.yaml", 64)
	mineDoc := newDoc("scenes/mine.lightmaps.yaml", 128)
	theirsDoc := newDoc("scenes/theirs.lightmaps.yaml", 256)

	ed, err := editor.New(baseDoc.Clone(), nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	if err := ed.OpenMergeConflictSession(editor.MergeConflictSessionConfig{
		ScenePath: "scenes/test.scene.yaml",
		BaseDoc:   baseDoc,
		MineDoc:   mineDoc,
		TheirsDoc: theirsDoc,
	}); err != nil {
		t.Fatalf("OpenMergeConflictSession: %v", err)
	}
	fields := map[string]bool{}
	for _, item := range ed.MergeSession().Conflicts {
		for _, c := range item.Conflicts {
			fields[c.Field] = true
		}
		if err := ed.ResolveMergeConflict(item.ID, editor.MergeChoiceTheirs); err != nil {
			t.Fatalf("ResolveMergeConflict(%s, theirs): %v", item.ID, err)
		}
	}
	if !fields["partition"] || !fields["lightmaps"] {
		t.Fatalf("conflict fields = %v, want partition and lightmaps", fields)
	}

	resDoc, err := ed.MergeSession().BuildResultDoc()
	if err != nil {
		t.Fatalf("BuildResultDoc: %v", err)
	}
	if resDoc.Lightmaps != "scenes/theirs.lightmaps.yaml" {
		t.Errorf("Lightmaps = %q, want scenes/theirs.lightmaps.yaml", resDoc.Lightmaps)
	}
	if resDoc.Partition == nil || resDoc.Partition.CellSize != 256 {
		t.Errorf("Partition = %+v, want cellSize 256", resDoc.Partition)
	}
	if resDoc.Partition == theirsDoc.Partition {
		t.Error("result shares its partition with theirs, want a copy")
	}
}
