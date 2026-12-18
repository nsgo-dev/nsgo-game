package editormcp_test

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

// #1934: scene_edit reports each field it set with the value read back before and after, and whether it changed.
func TestSceneEditReportsFieldChanges(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	res := call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{
		map[string]any{"op": "set", "id": "hero", "fields": map[string]any{"x": 10, "name": "Hero", "sprite": map[string]any{"atlas": "actors", "frame": "slime"}}},
		map[string]any{"op": "set", "id": "hero", "component": "body", "fields": map[string]any{"speed": 60}},
		map[string]any{"op": "set_property", "id": "hero", "key": "team", "value": "red"},
	}})
	mustOK(t, res)
	var out editormcp.EditResult
	structured(t, res, &out)
	want := []editormcp.FieldChange{
		{Object: "hero", Field: "name", Before: "Hero", After: "Hero", Changed: false},
		{Object: "hero", Field: "sprite", Before: map[string]any{"atlas": "actors", "frame": "hero"}, After: map[string]any{"atlas": "actors", "frame": "slime"}, Changed: true},
		{Object: "hero", Field: "x", Before: float64(64), After: float64(10), Changed: true},
		{Object: "hero", Component: "body", Field: "speed", Before: float64(48), After: float64(60), Changed: true},
		{Object: "hero", Property: true, Field: "team", Before: nil, After: "red", Changed: true},
	}
	if !reflect.DeepEqual(out.Changes, want) {
		t.Fatalf("scene_edit changes =\n%#v\nwant\n%#v", out.Changes, want)
	}
	if !out.Changed {
		t.Fatal("scene_edit changed=false after changing fields")
	}
}

func TestSceneEditReportsStructuralChangesAndNoOp(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	res := call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{
		map[string]any{"op": "add", "object": map[string]any{"id": "child", "x": 1, "y": 2}},
	}})
	mustOK(t, res)
	var added editormcp.EditResult
	structured(t, res, &added)
	if !added.Changed || len(added.Changes) != 1 || added.Changes[0].Field != "object" || !added.Changes[0].Changed {
		t.Fatalf("add receipt = %+v", added)
	}

	res = call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{
		map[string]any{"op": "set", "id": "hero", "fields": map[string]any{"x": 64}},
	}})
	mustOK(t, res)
	var noop editormcp.EditResult
	structured(t, res, &noop)
	if noop.Changed || len(noop.Changes) != 1 || noop.Changes[0].Changed {
		t.Fatalf("no-op receipt = %+v", noop)
	}
	if noop.Undo != "" {
		t.Fatalf("no-op scene receipt has undo %q", noop.Undo)
	}
	if f.ed.History.CanUndo() && f.ed.History.UndoLabel() == "Agent: set hero" {
		t.Fatal("no-op scene_edit recorded an undo step")
	}
}

// #1934: renaming an object reads the value after the edit from the renamed object.
func TestSceneEditReportsRename(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	res := call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{
		map[string]any{"op": "set", "id": "hero", "fields": map[string]any{"id": "player", "x": 70}},
	}})
	mustOK(t, res)
	var out editormcp.EditResult
	structured(t, res, &out)
	want := []editormcp.FieldChange{
		{Object: "hero", Field: "id", Before: "hero", After: "player", Changed: true},
		{Object: "hero", Field: "x", Before: float64(64), After: float64(70), Changed: true},
	}
	if !reflect.DeepEqual(out.Changes, want) {
		t.Fatalf("scene_edit changes =\n%#v\nwant\n%#v", out.Changes, want)
	}
}

// #1934: object_set_field reports its change inside an agent turn too, where the edit is staged rather than recorded as an undo step.
func TestObjectSetFieldReportsChangeInTurn(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	mustOK(t, call(t, cs, editormcp.ToolTurnStart, map[string]any{"prompt": "Move the hero"}))
	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"id": "hero", "field": "y", "value": 90})
	mustOK(t, res)
	var out editormcp.ObjectFieldResult
	structured(t, res, &out)
	want := editormcp.FieldChange{Object: "hero", Field: "y", Before: float64(40), After: float64(90), Changed: true}
	if !reflect.DeepEqual(out.Change, want) {
		t.Fatalf("object_set_field change = %+v, want %+v", out.Change, want)
	}
}

func TestObjectSetFieldNoOpDoesNotRecordUndo(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"id": "hero", "field": "x", "value": 64})
	mustOK(t, res)
	var out editormcp.ObjectFieldResult
	structured(t, res, &out)
	if out.Changed || out.Change.Changed {
		t.Fatalf("no-op object receipt = %+v", out)
	}
	if out.Undo != "" {
		t.Fatalf("no-op object receipt has undo %q", out.Undo)
	}
}

func TestSceneEditReportsOverrideLocationAndNoOpHistory(t *testing.T) {
	ed := openOverrideProject(t)
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)
	history := ed.History.Index()
	res := call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{map[string]any{"op": "set", "id": "slime_1/body", "fields": map[string]any{"x": 25}}}})
	mustOK(t, res)
	var out editormcp.EditResult
	structured(t, res, &out)
	if len(out.Changes) != 1 || out.Changes[0].Override == nil || out.Changes[0].Override.Instance != "slime_1" || out.Changes[0].Override.Key != "body" || out.Changes[0].Changed != true {
		t.Fatalf("override receipt = %+v", out.Changes)
	}
	if ed.History.Index() != history+1 {
		t.Fatalf("override edit history = %d, want %d", ed.History.Index(), history+1)
	}
	before := ed.History.Index()
	res = call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{map[string]any{"op": "set", "id": "slime_1/body", "fields": map[string]any{"x": 25}}}})
	mustOK(t, res)
	var noop editormcp.EditResult
	structured(t, res, &noop)
	if len(noop.Changes) != 1 || noop.Changes[0].Changed || ed.History.Index() != before {
		t.Fatalf("no-op override receipt/history = %+v/%d", noop.Changes, ed.History.Index())
	}
}

func TestSceneEditReportsRemoveComponentChange(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	res := call(t, cs, editormcp.ToolSceneEdit, map[string]any{"edits": []any{
		map[string]any{"op": "remove_component", "id": "hero", "component": "body"},
	}})
	mustOK(t, res)
	var out editormcp.EditResult
	structured(t, res, &out)
	want := []editormcp.FieldChange{
		{Object: "hero", Component: "body", Field: "component", Before: true, After: nil, Changed: true},
	}
	if !reflect.DeepEqual(out.Changes, want) {
		t.Fatalf("remove_component changes =\n%#v\nwant\n%#v", out.Changes, want)
	}
	if !out.Changed {
		t.Fatal("remove_component reported changed=false")
	}
}
