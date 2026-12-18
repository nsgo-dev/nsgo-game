package editor_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestEditorObjectGroupsEditUndoRedoAndValidation(t *testing.T) {
	ed := newInspectorSpecEditor(t)

	// Invalid group names are refused without touching history.
	for _, bad := range []string{"", " ", "bad name", "1num", "a/b", "a.b", "-bad"} {
		if err := ed.AddObjectGroup("slime_02", bad); err == nil {
			t.Fatalf("AddObjectGroup(%q) expected error", bad)
		}
	}
	if ed.History.CanUndo() {
		t.Fatal("failed AddObjectGroup should not record history")
	}

	// Add groups (sorted + deduplicated, single-step undo/redo).
	if err := ed.AddObjectGroup("slime_02", "enemies"); err != nil {
		t.Fatalf("AddObjectGroup(enemies): %v", err)
	}
	if err := ed.AddObjectGroup("slime_02", "boss"); err != nil {
		t.Fatalf("AddObjectGroup(boss): %v", err)
	}
	if err := ed.AddObjectGroup("slime_02", "boss"); err != nil { // duplicate is no-op
		t.Fatalf("duplicate AddObjectGroup: %v", err)
	}
	obj, _, _ := ed.FindObject("slime_02")
	if !slices.Equal(obj.Groups, []string{"boss", "enemies"}) {
		t.Fatalf("Groups = %v, want [boss enemies]", obj.Groups)
	}

	// Remove one group.
	if err := ed.RemoveObjectGroup("slime_02", "enemies"); err != nil {
		t.Fatalf("RemoveObjectGroup(enemies): %v", err)
	}
	if !slices.Equal(obj.Groups, []string{"boss"}) {
		t.Fatalf("Groups after remove = %v, want [boss]", obj.Groups)
	}

	// Undo restores enemies.
	ed.Undo()
	if !slices.Equal(obj.Groups, []string{"boss", "enemies"}) {
		t.Fatalf("Groups after undo 1 = %v, want [boss enemies]", obj.Groups)
	}
	// Undo removes boss.
	ed.Undo()
	if !slices.Equal(obj.Groups, []string{"enemies"}) {
		t.Fatalf("Groups after undo 2 = %v, want [enemies]", obj.Groups)
	}
	// Undo restores empty.
	ed.Undo()
	if len(obj.Groups) != 0 {
		t.Fatalf("Groups after undo 3 = %v, want empty", obj.Groups)
	}
	// Redo re-applies.
	ed.Redo()
	if !slices.Equal(obj.Groups, []string{"enemies"}) {
		t.Fatalf("Groups after redo = %v, want [enemies]", obj.Groups)
	}
}

func TestEditorInspectorGroupsUI(t *testing.T) {
	ed := newInspectorSpecEditor(t)
	if err := ed.SetObjectGroups("slime_02", []string{"enemies"}); err != nil {
		t.Fatalf("SetObjectGroups: %v", err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900))

	// Existing group chip is rendered.
	if !app.Exists("id:inspector-group-enemies") {
		t.Fatal("expected inspector-group-enemies chip to be rendered")
	}

	// Submitting an invalid group shows validation feedback without changing groups.
	app.Type("id:inspector-add-group-name", "bad group")
	app.Press("id:inspector-add-group")
	if !app.Exists("id:inspector-add-group-error") {
		t.Fatal("expected inline validation error")
	}
	if errText := app.Find("id:inspector-add-group-error").Text; !strings.Contains(errText, "invalid group name") {
		t.Fatalf("expected inline validation error mentioning invalid group name, got %q", errText)
	}

	// Submitting a valid group adds a chip and clears the error.
	app.Clear("id:inspector-add-group-name")
	app.Type("id:inspector-add-group-name", "interactable")
	app.Press("id:inspector-add-group")
	if !app.Exists("id:inspector-group-interactable") {
		t.Fatal("expected inspector-group-interactable chip after adding")
	}
	if app.Exists("id:inspector-add-group-error") {
		t.Fatal("expected validation error to clear after valid add")
	}

	// Pressing the remove button deletes the group chip.
	app.Press("id:inspector-group-enemies-remove")
	if app.Exists("id:inspector-group-enemies") {
		t.Fatal("expected inspector-group-enemies chip to disappear after remove")
	}
	obj, _, _ := ed.FindObject("slime_02")
	if !slices.Equal(obj.Groups, []string{"interactable"}) {
		t.Fatalf("Groups after UI edits = %v, want [interactable]", obj.Groups)
	}

	// Undo restores enemies chip in the UI.
	app.Post(func() { ed.Undo() })
	app.Settle()
	if !app.Exists("id:inspector-group-enemies") {
		t.Fatal("expected inspector-group-enemies chip to reappear after Undo")
	}
}

func TestEditorObjectGroupsOverrideAndRevert(t *testing.T) {
	_, ed := setupOverrideProject(t, map[string]string{
		"scenes/base.scene.yaml": `version: 2
name: Base
layers:
  - name: world
    objects:
      - id: door_a
        groups: [doors, interactable]
`,
		"scenes/level.scene.yaml": `version: 2
name: Level
inherits: scenes/base.scene.yaml
`,
	})
	if err := ed.OpenScene("scenes/level.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}

	// Removing both groups creates an explicit empty override that clears inherited groups.
	if err := ed.SetObjectGroups("door_a", nil); err != nil {
		t.Fatalf("SetObjectGroups(nil) on inherited object: %v", err)
	}
	resolved, _ := ed.FindResolvedObject("door_a")
	if resolved == nil || len(resolved.Groups) != 0 {
		t.Fatalf("resolved door_a groups = %v, want empty", resolved)
	}
	if !slices.Contains(ed.ObjectOverrideFields("door_a"), "groups") {
		t.Fatalf("ObjectOverrideFields = %v, want groups", ed.ObjectOverrideFields("door_a"))
	}
	if got := ed.ObjectBaseValue("door_a", "groups"); got != "doors, interactable" {
		t.Fatalf("ObjectBaseValue(groups) = %q, want %q", got, "doors, interactable")
	}

	// Reverting the groups override restores the inherited groups.
	if err := ed.RevertObjectOverrideField("door_a", "groups"); err != nil {
		t.Fatalf("RevertObjectOverrideField(groups): %v", err)
	}
	resolved, _ = ed.FindResolvedObject("door_a")
	if !slices.Equal(resolved.Groups, []string{"doors", "interactable"}) {
		t.Fatalf("resolved door_a groups after revert = %v, want [doors interactable]", resolved.Groups)
	}
	if slices.Contains(ed.ObjectOverrideFields("door_a"), "groups") {
		t.Fatalf("groups should no longer be overridden after revert: %v", ed.ObjectOverrideFields("door_a"))
	}
}

func TestEditorObjectGroupsMultiLevelInheritedOverride(t *testing.T) {
	_, ed := setupOverrideProject(t, map[string]string{
		"scenes/base.scene.yaml": `version: 2
name: Base
layers:
  - name: world
    objects:
      - id: door_a
        groups: [doors]
`,
		"scenes/mid.scene.yaml": `version: 2
name: Mid
inherits: scenes/base.scene.yaml
overrides:
  door_a:
    groups: [doors, locked]
`,
		"scenes/leaf.scene.yaml": `version: 2
name: Leaf
inherits: scenes/mid.scene.yaml
overrides:
  door_a:
    groups: [secret_doors]
`,
	})
	if err := ed.OpenScene("scenes/leaf.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}
	resolved, _ := ed.FindResolvedObject("door_a")
	if resolved == nil || !slices.Equal(resolved.Groups, []string{"secret_doors"}) {
		t.Fatalf("leaf resolved door_a groups = %v, want [secret_doors]", resolved)
	}
	if got := ed.ObjectBaseValue("door_a", "groups"); got != "doors, locked" {
		t.Fatalf("leaf ObjectBaseValue(groups) = %q, want %q", got, "doors, locked")
	}
	if err := ed.RevertObjectOverrideField("door_a", "groups"); err != nil {
		t.Fatalf("RevertObjectOverrideField(groups): %v", err)
	}
	resolved, _ = ed.FindResolvedObject("door_a")
	if resolved == nil || !slices.Equal(resolved.Groups, []string{"doors", "locked"}) {
		t.Fatalf("leaf resolved door_a groups after revert = %v, want [doors locked]", resolved)
	}
}
