package editor_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestMergeConflictOverrideSubpathKeepsSiblingEdits resolves override conflicts below canvasGroup, limits and a layer override's tilemap as Theirs and checks that Mine's edits to the sibling fields survive in the result.
func TestMergeConflictOverrideSubpathKeepsSiblingEdits(t *testing.T) {
	parse := func(body string) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(fmt.Sprintf(`version: %d
inherits: scenes/base.scene.yaml
name: level
virtualWidth: 640
virtualHeight: 360
%s
layers:
  - name: world
    objects:
      - id: crate
`, sceneformat.CurrentVersion, body)))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}
	baseDoc := parse(`layerOverrides:
  bg:
    tilemap:
      source: maps/bg.tmj
overrides:
  hero:
    canvasGroup:
      alpha: 0.5
    limits:
      x:
        min: 0
        max: 10`)
	mineDoc := parse(`layerOverrides:
  bg:
    tilemap:
      source: maps/bg.tmj
      offsetX: 4
      offsetY: 1
overrides:
  hero:
    canvasGroup:
      alpha: 0.2
      tint: "#ff0000"
    limits:
      x:
        min: -1
        max: 20`)
	theirsDoc := parse(`layerOverrides:
  bg:
    tilemap:
      source: maps/bg.tmj
      offsetX: 8
overrides:
  hero:
    canvasGroup:
      alpha: 0.8
    limits:
      x:
        min: 1
        max: 10`)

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
	for _, f := range []string{"canvasGroup.alpha", "limits.x.min", "tilemap.offsetX"} {
		if !fields[f] {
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
	hero := res.Overrides["hero"]
	if cg := hero.CanvasGroup; cg == nil || *cg.Alpha != 0.8 || cg.Tint != "#ff0000" {
		t.Errorf("canvasGroup = %+v, want alpha 0.8 from theirs and tint #ff0000 from mine", cg)
	}
	if x := hero.Limits["x"]; x.Min == nil || *x.Min != 1 || x.Max == nil || *x.Max != 20 {
		t.Errorf("limits.x = %+v, want min 1 from theirs and max 20 from mine", x)
	}
	if tm := res.LayerOverrides["bg"].Tilemap; tm == nil || tm.OffsetX != 8 || tm.OffsetY != 1 {
		t.Errorf("tilemap = %+v, want offsetX 8 from theirs and offsetY 1 from mine", tm)
	}
}
