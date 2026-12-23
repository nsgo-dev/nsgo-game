package editor_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestMergeConflictTilemapLayerConnectionTakeTheirs resolves tilemap, layer and connection conflicts as Theirs in a merge session and checks that each conflicted field takes theirs' value while Mine's and Theirs' edits to sibling fields survive.
func TestMergeConflictTilemapLayerConnectionTakeTheirs(t *testing.T) {
	parse := func(tilemap, layer, conn string) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse(fmt.Appendf(nil, `version: %d
name: level
virtualWidth: 640
virtualHeight: 360
tilemaps:
  ground:
    tileWidth: 16
    tileHeight: 16
    width: 2
    height: 1
    data: [0, 0]
%s
layers:
  - name: world
    limitEndX: 100
%s
    objects:
      - id: crate
      - id: door
connections:
  - from: door
    event: open
    to: crate
    handler: play
    args:
%s
`, sceneformat.CurrentVersion, tilemap, layer, conn))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}
	baseDoc := parse(`    tileset: tiles`, `    limitBeginX: 0
    ySortOrigin: 1`, `      delay: 1`)
	mineDoc := parse(`    tileset: tiles
    offsetX: 4
    offsetY: 1`, `    limitBeginX: -10
    ySortOrigin: 2
    rotation: 0.5`, `      delay: 2
    once: true`)
	theirsDoc := parse(`    tileset: other
    offsetX: 8`, `    limitBeginX: 10
    ySortOrigin: 3
    autoscrollX: 3`, `      delay: 5
      extra: 1`)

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
	var fields []string
	for _, item := range ed.MergeSession().Conflicts {
		for _, c := range item.Conflicts {
			fields = append(fields, c.Scope+":"+c.Field)
		}
		if err := ed.ResolveMergeConflict(item.ID, editor.MergeChoiceTheirs); err != nil {
			t.Fatalf("ResolveMergeConflict(%s, theirs): %v", item.ID, err)
		}
	}
	for _, f := range []string{"tilemap:offsetX", "layer:limitBeginX", "layer:ySortOrigin", "connection:args.delay"} {
		if !slices.Contains(fields, f) {
			t.Fatalf("conflict fields = %v, want %s among them", fields, f)
		}
	}

	res, err := ed.MergeSession().BuildResultDoc()
	if err != nil {
		t.Fatalf("BuildResultDoc: %v", err)
	}
	if err := sceneformat.Validate(res); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if tm := res.Tilemaps["ground"]; tm == nil || tm.OffsetX != 8 || tm.OffsetY != 1 || tm.Tileset != "other" {
		t.Errorf("tilemap = %+v, want offsetX 8 and tileset other from theirs, offsetY 1 from mine", tm)
	}
	if len(res.Layers) != 1 {
		t.Fatalf("layers = %d, want 1", len(res.Layers))
	}
	l := res.Layers[0]
	if l.LimitBeginX == nil || *l.LimitBeginX != 10 || l.YSortOrigin != 3 || l.AutoscrollX != 3 || l.Rotation != 0.5 || l.LimitEndX == nil || *l.LimitEndX != 100 {
		t.Errorf("layer = %+v, want limitBeginX 10, ySortOrigin 3 and autoscrollX 3 from theirs, rotation 0.5 from mine, limitEndX 100", l)
	}
	if len(res.Connections) != 1 {
		t.Fatalf("connections = %d, want 1", len(res.Connections))
	}
	c := res.Connections[0]
	if !c.Once || fmt.Sprint(c.Args["delay"]) != "5" || fmt.Sprint(c.Args["extra"]) != "1" {
		t.Errorf("connection = %+v, want delay 5 and extra 1 from theirs, once from mine", c)
	}
}
