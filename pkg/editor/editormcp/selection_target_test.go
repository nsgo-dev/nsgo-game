package editormcp_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// pinTurn sends an in-place request about ids, so the turn pins them as its selection, the way ⌘L does.
func pinTurn(t *testing.T, ed *editor.Editor, ids ...string) editor.AgentTurn {
	t.Helper()
	if err := ed.OpenAskInPlaceFor(ids...); err != nil {
		t.Fatalf("OpenAskInPlaceFor(%v): %v", ids, err)
	}
	ed.SetAskInPlaceDraft("make these faster")
	turn, err := ed.SubmitAskInPlace()
	if err != nil {
		t.Fatalf("SubmitAskInPlace: %v", err)
	}
	if !slices.Equal(turn.Context.SelectionIDs, ids) {
		t.Fatalf("turn pinned %v, want %v", turn.Context.SelectionIDs, ids)
	}
	return turn
}

// blockedHold makes task t1 hold holdID, and returns a recorder of the objects a later call waited on. While a call waits, the recorder selects reselect, as a person's click would, and releases t1's holds so the call goes on to its write.
func blockedHold(t *testing.T, ed *editor.Editor, s *editormcp.Server, holdID, reselect string) func() []string {
	t.Helper()
	if _, err := ed.SubmitTask(editor.TaskRequest{ID: "t1", Number: 1, Title: "Task 1", StartMode: editor.TaskStartParallel}); err != nil {
		t.Fatalf("SubmitTask t1: %v", err)
	}
	c1 := connectTaskClient(t, s, "t1")
	mustOK(t, call(t, c1, editormcp.ToolSceneEdit, map[string]any{
		"edits": []any{map[string]any{"op": "set", "id": holdID, "component": "patrol", "fields": map[string]any{"jump": true}}},
	}))
	if held := s.HeldObjects(); held[holdID] != "t1" {
		t.Fatalf("t1 does not hold %s: %+v", holdID, held)
	}
	s.SetHoldWaitTimeout(3 * time.Second)
	var (
		mu      sync.Mutex
		blocked []string
	)
	s.SetHoldBlockedHook(func(_, objectID, _ string) {
		mu.Lock()
		blocked = append(blocked, objectID)
		mu.Unlock()
		_ = s.Editor(context.Background(), func(ed *editor.Editor) error {
			ed.SelectObject(reselect)
			return nil
		})
		s.ReleaseTaskHolds("t1")
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(blocked)
	}
}

// #1926 Acceptance: inside a turn, an edit tool without id edits, holds and reports the object the turn pinned, even though the person selected another object after sending the request and again while the call waited on its hold.
func TestEditToolsWithoutIDTargetTheTurnsPinnedSelection(t *testing.T) {
	cases := []struct {
		name  string
		tool  string
		pin   []string
		args  map[string]any
		check func(t *testing.T, ed *editor.Editor, res map[string]any)
	}{
		{
			name: "object_set_field",
			tool: editormcp.ToolObjectSetField,
			pin:  []string{"slime_01"},
			args: map[string]any{"field": "x", "value": 77},
			check: func(t *testing.T, ed *editor.Editor, res map[string]any) {
				if res["object"] != "slime_01" {
					t.Fatalf("reported object = %v, want slime_01", res["object"])
				}
				a, _, _ := ed.FindObject("slime_01")
				b, _, _ := ed.FindObject("slime_02")
				c, _, _ := ed.FindObject("slime_03")
				if a.X != 77 || b.X != 292 || c.X != 440 {
					t.Fatalf("x = %v, %v, %v; want only slime_01 at 77", a.X, b.X, c.X)
				}
			},
		},
		{
			name: "object_duplicate",
			tool: editormcp.ToolObjectDuplicate,
			pin:  []string{"slime_01"},
			args: map[string]any{},
			check: func(t *testing.T, ed *editor.Editor, res map[string]any) {
				if res["sourceId"] != "slime_01" {
					t.Fatalf("reported sourceId = %v, want slime_01", res["sourceId"])
				}
				dup, _, _ := ed.FindObject(res["id"].(string))
				if dup == nil || dup.Name != "slime_01" {
					t.Fatalf("duplicate = %+v, want a copy of slime_01", dup)
				}
			},
		},
		{
			name: "object_group",
			tool: editormcp.ToolObjectGroup,
			pin:  []string{"slime_01", "slime_02"},
			args: map[string]any{"name": "Pair"},
			check: func(t *testing.T, ed *editor.Editor, res map[string]any) {
				children, _ := res["children"].([]any)
				if len(children) != 2 || children[0] != "slime_01" || children[1] != "slime_02" {
					t.Fatalf("reported children = %v, want [slime_01 slime_02]", res["children"])
				}
				grp, _, _ := ed.FindObject(res["groupId"].(string))
				if grp == nil || len(grp.Children) != 2 || grp.Children[0].ID != "slime_01" || grp.Children[1].ID != "slime_02" {
					t.Fatalf("group = %+v, want slime_01 and slime_02 under it", grp)
				}
			},
		},
		{
			name: "object_move_under",
			tool: editormcp.ToolObjectMoveUnder,
			pin:  []string{"slime_01"},
			args: map[string]any{"parent": "slime_03"},
			check: func(t *testing.T, ed *editor.Editor, res map[string]any) {
				if res["id"] != "slime_01" {
					t.Fatalf("reported id = %v, want slime_01", res["id"])
				}
				parent, _, _ := ed.FindObject("slime_03")
				if parent == nil || len(parent.Children) != 1 || parent.Children[0].ID != "slime_01" {
					t.Fatalf("slime_03 children = %+v, want [slime_01]", parent)
				}
			},
		},
		{
			name: "object_visibility",
			tool: editormcp.ToolObjectVisibility,
			pin:  []string{"slime_01"},
			args: map[string]any{"hidden": true},
			check: func(t *testing.T, ed *editor.Editor, res map[string]any) {
				if res["id"] != "slime_01" {
					t.Fatalf("reported id = %v, want slime_01", res["id"])
				}
				if !ed.ObjectHidden("slime_01") || ed.ObjectHidden("slime_02") || ed.ObjectHidden("slime_03") {
					t.Fatalf("hidden = %v, %v, %v; want only slime_01", ed.ObjectHidden("slime_01"), ed.ObjectHidden("slime_02"), ed.ObjectHidden("slime_03"))
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ed := newSlimesEditor(t)
			s := editormcp.New(ed, editormcp.Options{})
			t.Cleanup(func() { _ = s.Close() })
			cs := connect(t, s, nil)

			blocked := blockedHold(t, ed, s, "slime_01", "slime_03")
			pinTurn(t, ed, tc.pin...)
			// The person clicks another object after sending the request.
			ed.SelectObject("slime_02")

			res := call(t, cs, tc.tool, tc.args)
			mustOK(t, res)
			if got := blocked(); len(got) == 0 || got[0] != "slime_01" {
				t.Fatalf("%s waited on %v, want the pinned slime_01 held", tc.tool, got)
			}
			var out map[string]any
			structured(t, res, &out)
			tc.check(t, ed, out)
		})
	}
}

// #1926 Acceptance: a click between taking the hold and the write no longer changes which object is written, because both use the one target resolved before the hold.
func TestObjectSetFieldHoldAndWriteUseOneResolvedTarget(t *testing.T) {
	ed := newSlimesEditor(t)
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	blocked := blockedHold(t, ed, s, "slime_01", "slime_02")
	pinTurn(t, ed, "slime_01")
	ed.SelectObject("slime_01")

	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "y", "value": 11})
	mustOK(t, res)
	if got := blocked(); len(got) == 0 || got[0] != "slime_01" {
		t.Fatalf("object_set_field waited on %v, want slime_01", got)
	}
	if ed.SelectedID != "slime_02" {
		t.Fatalf("the hook did not move the selection: %q", ed.SelectedID)
	}
	var out editormcp.ObjectFieldResult
	structured(t, res, &out)
	a, _, _ := ed.FindObject("slime_01")
	b, _, _ := ed.FindObject("slime_02")
	if out.Object != "slime_01" || a.Y != 11 || b.Y != 260 {
		t.Fatalf("wrote %q (slime_01.y=%v, slime_02.y=%v), want slime_01 only", out.Object, a.Y, b.Y)
	}
}

// #1926 Acceptance: outside a turn, an edit tool without id is refused with an EditError naming the way out, and the scene, its undo history and its file stay as they were.
func TestEditToolsWithoutIDOutsideATurnAreRefused(t *testing.T) {
	tools := []struct {
		name string
		args map[string]any
	}{
		{editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 5}},
		{editormcp.ToolObjectDuplicate, map[string]any{}},
		{editormcp.ToolObjectGroup, map[string]any{}},
		{editormcp.ToolObjectMoveUnder, map[string]any{"parent": ""}},
		{editormcp.ToolObjectVisibility, map[string]any{"hidden": true}},
	}
	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			f := openFixture(t)
			s := editormcp.New(f.ed, editormcp.Options{})
			t.Cleanup(func() { _ = s.Close() })
			cs := connect(t, s, nil)

			f.ed.SelectObject("hero")
			scenePath := filepath.Join(f.dir, "scenes", "room.scene.yaml")
			fileBefore, err := os.ReadFile(scenePath)
			if err != nil {
				t.Fatal(err)
			}
			yamlBefore, err := f.ed.SaveYAML()
			if err != nil {
				t.Fatal(err)
			}
			histBefore := f.ed.History.Index()

			res := call(t, cs, tc.name, tc.args)
			if !res.IsError {
				t.Fatalf("%s without id outside a turn succeeded: %s", tc.name, text(res))
			}
			var out struct {
				Error editormcp.EditError `json:"error"`
			}
			structured(t, res, &out)
			if !strings.Contains(out.Error.Fix, "pass id") || !strings.Contains(out.Error.Fix, "selection_get") {
				t.Fatalf("%s fix = %q, want it to name id and selection_get", tc.name, out.Error.Fix)
			}
			yamlAfter, err := f.ed.SaveYAML()
			if err != nil {
				t.Fatal(err)
			}
			fileAfter, err := os.ReadFile(scenePath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(yamlBefore, yamlAfter) || !bytes.Equal(fileBefore, fileAfter) || f.ed.History.Index() != histBefore {
				t.Fatalf("%s changed the scene, its file or its history", tc.name)
			}
			if f.ed.ObjectHidden("hero") {
				t.Fatalf("%s hid hero", tc.name)
			}
		})
	}
}

// #1926 Acceptance: a pinned target that was deleted is refused with its own problem, distinct from an unknown explicit id.
func TestEditToolsRefuseARemovedPinnedTarget(t *testing.T) {
	ed := newSlimesEditor(t)
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	pinTurn(t, ed, "slime_01")
	if err := ed.DeleteObject("slime_01"); err != nil {
		t.Fatal(err)
	}
	ed.SelectObject("slime_02")

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 5}},
		{editormcp.ToolObjectDuplicate, map[string]any{}},
		{editormcp.ToolObjectGroup, map[string]any{}},
		{editormcp.ToolObjectMoveUnder, map[string]any{"parent": "slime_03"}},
		{editormcp.ToolObjectVisibility, map[string]any{"hidden": true}},
	} {
		res := call(t, cs, tc.name, tc.args)
		if !res.IsError {
			t.Fatalf("%s on a removed pinned target succeeded: %s", tc.name, text(res))
		}
		var out struct {
			Error editormcp.EditError `json:"error"`
		}
		structured(t, res, &out)
		if !strings.Contains(out.Error.Problem, "removed or renamed") || !strings.Contains(out.Error.Fix, "scene_read") {
			t.Fatalf("%s error = %+v, want the removed-or-renamed problem and a fix naming scene_read", tc.name, out.Error)
		}
	}
	b, _, _ := ed.FindObject("slime_02")
	if b.X != 292 || ed.ObjectHidden("slime_02") {
		t.Fatalf("a refused call edited the selected slime_02: %+v", b)
	}

	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"id": "slime_01", "field": "x", "value": 5})
	if !res.IsError || strings.Contains(text(res), "removed or renamed") {
		t.Fatalf("explicit unknown id error = %q, want the plain unknown-object error", text(res))
	}
}

// #1983 Acceptance: an Agent panel turn pins the object selected when it was sent, so an id-less object_set_field in that turn edits it after the person selects another object.
func TestAgentPanelTurnPinsTheSelectionItStartedWith(t *testing.T) {
	ed := newSlimesEditor(t)
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	ed.SelectObject("slime_01")
	ed.StartAgentRequest("make this one faster")
	ed.SelectObject("slime_02")

	pin, ok := ed.OpenAgentTurnPin("")
	if !ok || !slices.Equal(pin.SelectionIDs, []string{"slime_01"}) {
		t.Fatalf("OpenAgentTurnPin = %+v, %v; want the panel turn pinning [slime_01]", pin, ok)
	}
	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 77})
	mustOK(t, res)
	var out editormcp.ObjectFieldResult
	structured(t, res, &out)
	a, _, _ := ed.FindObject("slime_01")
	b, _, _ := ed.FindObject("slime_02")
	if out.Object != "slime_01" || a.X != 77 || b.X != 292 {
		t.Fatalf("wrote %q (slime_01.x=%v, slime_02.x=%v), want slime_01 only", out.Object, a.X, b.X)
	}
}

func TestQueuedTaskPinsTheSceneAndSelectionItWasSentWith(t *testing.T) {
	ed := newSlimesEditor(t)
	ed.AgentTaskRunner = nil
	started := make(chan editor.AgentRequest, 1)
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, _ func(editor.AgentEvent)) error {
		started <- req
		<-ctx.Done()
		return ctx.Err()
	})
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { ed.RunHeadless(func() { _ = s.Close() }) })
	connect(t, s, nil)

	const scene = "scenes/slimes.scene.yaml"
	ed.RunHeadless(func() {
		ed.ScenePath = scene
		if _, err := ed.SubmitTask(editor.TaskRequest{ID: "blocker", Title: "Review", InitialState: editor.TaskReadyToReview}); err != nil {
			t.Fatal(err)
		}
		ed.SelectObject("slime_01")
		task, err := ed.SubmitTask(editor.TaskRequest{ID: "queued", Title: "Move this slime"})
		if err != nil || task.State != editor.TaskQueued {
			t.Fatalf("SubmitTask = %+v, %v; want a queued task", task, err)
		}
		ed.ScenePath = "scenes/other.scene.yaml"
		ed.SelectObject("slime_02")
		if err := ed.KeepTask("blocker"); err != nil {
			t.Fatal(err)
		}
	})
	select {
	case req := <-started:
		if req.SelectedID != "slime_01" || req.ScenePath != scene {
			t.Fatalf("started request selected %q in %q, want slime_01 in %s", req.SelectedID, req.ScenePath, scene)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued task did not start")
	}

	cs := connectTaskClient(t, s, "queued")
	args := map[string]any{"field": "x", "value": 77}
	if res := call(t, cs, editormcp.ToolObjectSetField, args); !res.IsError || !strings.Contains(text(res), "no longer the open scene") {
		t.Fatalf("wrong-scene edit returned %q, want a refusal naming the pinned scene", text(res))
	}
	ed.RunHeadless(func() { ed.ScenePath = scene })
	res := call(t, cs, editormcp.ToolObjectSetField, args)
	mustOK(t, res)
	var out editormcp.ObjectFieldResult
	structured(t, res, &out)
	ed.RunHeadless(func() {
		a, _, _ := ed.FindObject("slime_01")
		b, _, _ := ed.FindObject("slime_02")
		if out.Object != "slime_01" || a.X != 77 || b.X != 292 {
			t.Fatalf("wrote %q (slime_01.x=%v, slime_02.x=%v), want slime_01 only", out.Object, a.X, b.X)
		}
	})
}

func TestAgentPanelTurnMultiSelectionPinAndEmptySelectionRefusal(t *testing.T) {
	ed := newSlimesEditor(t)
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Multi-select pin on an Agent panel turn stays immutable after live selection changes.
	ed.SelectObjects([]string{"slime_01", "slime_02"})
	ed.StartAgentRequest("group these two slimes")
	ed.SelectObject("slime_03")

	pin, ok := ed.OpenAgentTurnPin("")
	if !ok || !slices.Equal(pin.SelectionIDs, []string{"slime_01", "slime_02"}) {
		t.Fatalf("OpenAgentTurnPin = %+v, %v; want [slime_01 slime_02]", pin, ok)
	}
	// Single-object edit tool without id refuses a multi-object pin.
	if res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 99}); !res.IsError {
		t.Fatalf("id-less single-object edit on multi-selection pin succeeded: %s", text(res))
	}
	// Multi-object group tool without ids groups the pinned objects, not the new live selection.
	res := call(t, cs, editormcp.ToolObjectGroup, map[string]any{"name": "SlimePair"})
	mustOK(t, res)
	var grouped map[string]any
	structured(t, res, &grouped)
	children, _ := grouped["children"].([]any)
	if len(children) != 2 || children[0] != "slime_01" || children[1] != "slime_02" {
		t.Fatalf("object_group children = %v, want [slime_01 slime_02]", children)
	}

	// An Agent panel turn started with nothing selected pins nothing, even if the person selects an object afterward.
	ed.ClearSelection()
	ed.StartAgentRequest("check the level")
	ed.SelectObject("slime_03")
	emptyPin, ok := ed.OpenAgentTurnPin("")
	if !ok || len(emptyPin.SelectionIDs) != 0 {
		t.Fatalf("empty panel turn pin = %+v, %v; want open turn with no pinned selection", emptyPin, ok)
	}
	if res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 12}); !res.IsError {
		t.Fatalf("id-less edit on empty-pin panel turn succeeded: %s", text(res))
	}
	c, _, _ := ed.FindObject("slime_03")
	if c.X == 12 {
		t.Fatalf("refused call mutated live-selected slime_03: %+v", c)
	}
}

func TestBackgroundTaskWithEmptySelectionRefusesIDLessEdit(t *testing.T) {
	ed := newSlimesEditor(t)
	ed.AgentTaskRunner = nil
	started := make(chan editor.AgentRequest, 1)
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, _ func(editor.AgentEvent)) error {
		started <- req
		<-ctx.Done()
		return ctx.Err()
	})
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { ed.RunHeadless(func() { _ = s.Close() }) })
	connect(t, s, nil)

	ed.RunHeadless(func() {
		ed.ScenePath = "scenes/slimes.scene.yaml"
		ed.ClearSelection()
		if _, err := ed.SubmitTask(editor.TaskRequest{ID: "empty-task", Title: "Audit level"}); err != nil {
			t.Fatalf("SubmitTask: %v", err)
		}
		ed.SelectObject("slime_01")
	})
	select {
	case req := <-started:
		if req.SelectedID != "" {
			t.Fatalf("empty-selection task request SelectedID = %q, want empty", req.SelectedID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("background task did not start")
	}

	cs := connectTaskClient(t, s, "empty-task")
	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 55})
	if !res.IsError {
		t.Fatalf("id-less edit in empty-pin background task succeeded: %s", text(res))
	}
	ed.RunHeadless(func() {
		a, _, _ := ed.FindObject("slime_01")
		if a.X == 55 {
			t.Fatalf("refused background task edit mutated slime_01: %+v", a)
		}
	})
}

func TestAutomationTurnPinsSelectionAndIsolatesFromForegroundAndLiveSelection(t *testing.T) {
	dir := t.TempDir()
	scenesDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(scenesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       "AutoPinTest",
		ID:         "dev.nsgo.autopintest",
		AppVersion: "0.1.0",
		Window:     project.Window{Width: 640, Height: 360},
		Autoload: &project.Autoload{
			Scenes: []project.Entry{
				{Name: "level_01", Path: "scenes/level_01.scene.yaml"},
				{Name: "level_02", Path: "scenes/level_02.scene.yaml"},
			},
			MainScene: "level_01",
		},
	}
	gameYAML, err := project.Encode(pf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, project.FileName), gameYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	level1YAML := "version: 1\nname: Level 01\nlayers:\n  - name: Actors\n    space: world\n    order: 0\n    objects:\n      - id: slime_01\n        name: Slime A\n        x: 100\n        y: 200\n      - id: slime_02\n        name: Slime B\n        x: 292\n        y: 200\n"
	level2YAML := "version: 1\nname: Level 02\nlayers:\n  - name: Actors\n    space: world\n    order: 0\n    objects:\n      - id: slime_01\n        name: Other Slime\n        x: 50\n        y: 50\n"
	if err := os.WriteFile(filepath.Join(scenesDir, "level_01.scene.yaml"), []byte(level1YAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scenesDir, "level_02.scene.yaml"), []byte(level2YAML), 0o644); err != nil {
		t.Fatal(err)
	}
	autoDir := filepath.Join(dir, ".nsgo")
	if err := os.MkdirAll(autoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	automationsYAML := "version: 1\nautomations:\n  - id: level-check\n    name: Check level\n    enabled: true\n    trigger:\n      event: file_changed\n      glob: scenes/*.scene.yaml\n    instruction: Tune the active object.\n"
	if err := os.WriteFile(filepath.Join(autoDir, "automations.yaml"), []byte(automationsYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.RunHeadless(func() { _ = ed.Close() }) })
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.AllowProjectAutomations(); err != nil {
		t.Fatal(err)
	}

	started := make(chan editor.AgentRequest, 4)
	releaseMu := sync.Mutex{}
	var releaseCh chan struct{}
	nextRelease := func() {
		releaseMu.Lock()
		releaseCh = make(chan struct{})
		releaseMu.Unlock()
	}
	unblock := func() {
		releaseMu.Lock()
		ch := releaseCh
		releaseMu.Unlock()
		if ch != nil {
			select {
			case <-ch:
			default:
				close(ch)
			}
		}
	}
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, _ func(editor.AgentEvent)) error {
		started <- req
		releaseMu.Lock()
		ch := releaseCh
		releaseMu.Unlock()
		select {
		case <-ch:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() {
		unblock()
		ed.RunHeadless(func() { _ = s.Close() })
	})
	fgClient := connect(t, s, nil)

	// 1. Fire automation while slime_01 is selected, then select slime_02 and start a foreground panel turn pinning slime_02.
	nextRelease()
	ed.RunHeadless(func() {
		ed.SelectObject("slime_01")
		if n := ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml"); n != 1 {
			t.Fatalf("NotifyAutomationFileChanged = %d, want 1", n)
		}
		ed.SelectObject("slime_02")
		ed.StartAgentRequest("move foreground slime")
	})

	var autoReq editor.AgentRequest
	select {
	case autoReq = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("automation did not start")
	}
	if autoReq.TaskID == "" || autoReq.SelectedID != "slime_01" || autoReq.ScenePath != "scenes/level_01.scene.yaml" {
		t.Fatalf("automation req = (task=%q, selected=%q, scene=%q), want non-empty task, slime_01, scenes/level_01.scene.yaml", autoReq.TaskID, autoReq.SelectedID, autoReq.ScenePath)
	}

	// Automation MCP session targets its own pinned slime_01, not live-selected slime_02.
	autoClient := connectTaskClient(t, s, autoReq.TaskID)
	res := call(t, autoClient, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 150})
	mustOK(t, res)
	var autoOut editormcp.ObjectFieldResult
	structured(t, res, &autoOut)

	// Foreground untethered session targets the foreground panel turn's pinned slime_02, not hijacked by the running automation.
	fgRes := call(t, fgClient, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 333})
	mustOK(t, fgRes)
	var fgOut editormcp.ObjectFieldResult
	structured(t, fgRes, &fgOut)

	ed.RunHeadless(func() {
		a, _, _ := ed.FindObject("slime_01")
		b, _, _ := ed.FindObject("slime_02")
		if autoOut.Object != "slime_01" || a.X != 150 {
			t.Fatalf("automation edit = %q (slime_01.x=%v), want slime_01=150", autoOut.Object, a.X)
		}
		if fgOut.Object != "slime_02" || b.X != 333 {
			t.Fatalf("foreground edit = %q (slime_02.x=%v), want slime_02=333", fgOut.Object, b.X)
		}
	})
	unblock()
	if !ed.WaitAutomations(3 * time.Second) {
		t.Fatal("first automation did not finish")
	}

	// 2. Automation fired for a DIFFERENT scene file while slime_01 is selected in level_01 pins nothing and refuses id-less edits.
	nextRelease()
	ed.RunHeadless(func() {
		ed.SelectObject("slime_01")
		if n := ed.NotifyAutomationFileChanged("scenes/level_02.scene.yaml"); n != 1 {
			t.Fatalf("other-scene NotifyAutomationFileChanged = %d, want 1", n)
		}
	})
	var otherReq editor.AgentRequest
	select {
	case otherReq = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("other-scene automation did not start")
	}
	if otherReq.SelectedID != "" || otherReq.ScenePath != "scenes/level_02.scene.yaml" {
		t.Fatalf("other-scene automation req = (selected=%q, scene=%q), want empty selection for scenes/level_02.scene.yaml", otherReq.SelectedID, otherReq.ScenePath)
	}
	otherClient := connectTaskClient(t, s, otherReq.TaskID)
	if res := call(t, otherClient, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 444}); !res.IsError {
		t.Fatalf("id-less edit in other-scene automation succeeded: %s", text(res))
	}
	unblock()
	if !ed.WaitAutomations(3 * time.Second) {
		t.Fatal("second automation did not finish")
	}

	// 3. Automation fired with NO selection pins nothing and refuses id-less edits even after live selection changes.
	nextRelease()
	ed.RunHeadless(func() {
		ed.ClearSelection()
		if n := ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml"); n != 1 {
			t.Fatalf("empty-selection NotifyAutomationFileChanged = %d, want 1", n)
		}
		ed.SelectObject("slime_01")
	})
	var emptyReq editor.AgentRequest
	select {
	case emptyReq = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("empty-selection automation did not start")
	}
	if emptyReq.SelectedID != "" {
		t.Fatalf("empty-selection automation req SelectedID = %q, want empty", emptyReq.SelectedID)
	}
	emptyClient := connectTaskClient(t, s, emptyReq.TaskID)
	if res := call(t, emptyClient, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 555}); !res.IsError {
		t.Fatalf("id-less edit in empty-selection automation succeeded: %s", text(res))
	}
	unblock()
	if !ed.WaitAutomations(3 * time.Second) {
		t.Fatal("third automation did not finish")
	}
}

func TestQueuedAgentRequestPreservesSelectionPinAtQueueTime(t *testing.T) {
	ed := newSlimesEditor(t)
	started := make(chan editor.AgentRequest, 2)
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, _ func(editor.AgentEvent)) error {
		started <- req
		<-ctx.Done()
		return ctx.Err()
	})
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { ed.RunHeadless(func() { _ = s.Close() }) })
	cs := connect(t, s, nil)

	var q1, q2 editor.AgentQueuedRequest
	ed.RunHeadless(func() {
		ed.ScenePath = "scenes/slimes.scene.yaml"
		ed.SetAgentOffline(true)
		ed.SelectObject("slime_01")
		q1 = ed.QueueAgentRequest("speed up this slime")
		ed.ClearSelection()
		q2 = ed.QueueAgentRequest("audit level")

		// Switch selection before going back online and sending.
		ed.SelectObject("slime_02")
		ed.SetAgentOffline(false)
		if err := ed.SendQueuedAgentRequest(q1.ID); err != nil {
			t.Fatalf("SendQueuedAgentRequest(q1): %v", err)
		}
	})
	if !slices.Equal(q1.SelectionIDs, []string{"slime_01"}) || q1.PrimarySelectionID != "slime_01" {
		t.Fatalf("q1 pin = (%v, %q), want ([slime_01], slime_01)", q1.SelectionIDs, q1.PrimarySelectionID)
	}
	if len(q2.SelectionIDs) != 0 || q2.PrimarySelectionID != "" {
		t.Fatalf("q2 pin = (%v, %q), want empty", q2.SelectionIDs, q2.PrimarySelectionID)
	}

	select {
	case req := <-started:
		if req.SelectedID != "slime_01" {
			t.Fatalf("sent q1 req.SelectedID = %q, want slime_01", req.SelectedID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued request q1 did not start")
	}

	res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 88})
	mustOK(t, res)
	var out editormcp.ObjectFieldResult
	structured(t, res, &out)
	ed.RunHeadless(func() {
		a, _, _ := ed.FindObject("slime_01")
		b, _, _ := ed.FindObject("slime_02")
		if out.Object != "slime_01" || a.X != 88 || b.X != 292 {
			t.Fatalf("q1 edit wrote %q (slime_01.x=%v, slime_02.x=%v), want slime_01=88 only", out.Object, a.X, b.X)
		}
		ed.StopAgent()
		// Keep slime_02 selected when sending q2 (which was queued with no selection).
		ed.SelectObject("slime_02")
		if err := ed.SendQueuedAgentRequest(q2.ID); err != nil {
			t.Fatalf("SendQueuedAgentRequest(q2): %v", err)
		}
	})

	select {
	case req := <-started:
		if req.SelectedID != "" {
			t.Fatalf("sent q2 req.SelectedID = %q, want empty", req.SelectedID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued request q2 did not start")
	}

	if res := call(t, cs, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 99}); !res.IsError {
		t.Fatalf("id-less edit for empty-selection queued request succeeded: %s", text(res))
	}
	ed.RunHeadless(func() {
		b, _, _ := ed.FindObject("slime_02")
		if b.X != 292 {
			t.Fatalf("refused q2 edit mutated slime_02: %+v", b)
		}
	})
}

func TestConcurrentAutomationsIsolatePinsFromEachOtherAndForeground(t *testing.T) {
	dir := t.TempDir()
	scenesDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(scenesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       "ConcurrentAutoPinTest",
		ID:         "dev.nsgo.concurrentautopintest",
		AppVersion: "0.1.0",
		Window:     project.Window{Width: 640, Height: 360},
		Autoload: &project.Autoload{
			Scenes:    []project.Entry{{Name: "level_01", Path: "scenes/level_01.scene.yaml"}},
			MainScene: "level_01",
		},
	}
	gameYAML, err := project.Encode(pf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, project.FileName), gameYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	levelYAML := "version: 1\nname: Level 01\nlayers:\n  - name: Actors\n    space: world\n    order: 0\n    objects:\n      - id: slime_01\n        name: Slime A\n        x: 100\n        y: 200\n      - id: slime_02\n        name: Slime B\n        x: 200\n        y: 200\n      - id: slime_03\n        name: Slime C\n        x: 300\n        y: 200\n"
	if err := os.WriteFile(filepath.Join(scenesDir, "level_01.scene.yaml"), []byte(levelYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	autoDir := filepath.Join(dir, ".nsgo")
	if err := os.MkdirAll(autoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	automationsYAML := "version: 1\nautomations:\n  - id: tune-slime\n    name: Tune slime\n    enabled: true\n    trigger:\n      event: file_changed\n      glob: scenes/*.scene.yaml\n    instruction: Tune the selected slime.\n"
	if err := os.WriteFile(filepath.Join(autoDir, "automations.yaml"), []byte(automationsYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.RunHeadless(func() { _ = ed.Close() }) })
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.AllowProjectAutomations(); err != nil {
		t.Fatal(err)
	}

	started := make(chan editor.AgentRequest, 4)
	release := make(chan struct{})
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, _ func(editor.AgentEvent)) error {
		started <- req
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		ed.RunHeadless(func() { _ = s.Close() })
	})
	fgClient := connect(t, s, nil)

	// Launch two concurrent automations pinning slime_01 and slime_02, plus a foreground panel turn pinning slime_03,
	// then clear the live selection before any MCP edit fires.
	ed.RunHeadless(func() {
		ed.SelectObject("slime_01")
		if n := ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml"); n != 1 {
			t.Fatalf("first NotifyAutomationFileChanged = %d, want 1", n)
		}
		ed.SelectObject("slime_02")
		if n := ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml"); n != 1 {
			t.Fatalf("second NotifyAutomationFileChanged = %d, want 1", n)
		}
		ed.SelectObject("slime_03")
		ed.StartAgentRequest("move slime 03")
		ed.ClearSelection()
	})

	var reqA, reqB editor.AgentRequest
	select {
	case reqA = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first concurrent automation did not start")
	}
	select {
	case reqB = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("second concurrent automation did not start")
	}
	if reqA.TaskID == "" || reqB.TaskID == "" || reqA.TaskID == reqB.TaskID {
		t.Fatalf("concurrent automations need distinct TaskIDs: %q vs %q", reqA.TaskID, reqB.TaskID)
	}
	taskFor := map[string]string{
		reqA.SelectedID: reqA.TaskID,
		reqB.SelectedID: reqB.TaskID,
	}
	if taskFor["slime_01"] == "" || taskFor["slime_02"] == "" {
		t.Fatalf("unexpected concurrent automation pins: %+v", taskFor)
	}

	auto1Client := connectTaskClient(t, s, taskFor["slime_01"])
	auto2Client := connectTaskClient(t, s, taskFor["slime_02"])

	res1 := call(t, auto1Client, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 111})
	mustOK(t, res1)
	res2 := call(t, auto2Client, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 222})
	mustOK(t, res2)
	resFG := call(t, fgClient, editormcp.ToolObjectSetField, map[string]any{"field": "x", "value": 333})
	mustOK(t, resFG)

	ed.RunHeadless(func() {
		a, _, _ := ed.FindObject("slime_01")
		b, _, _ := ed.FindObject("slime_02")
		c, _, _ := ed.FindObject("slime_03")
		if a.X != 111 || b.X != 222 || c.X != 333 {
			t.Fatalf("concurrent pins crossed: slime_01.x=%v, slime_02.x=%v, slime_03.x=%v (want 111, 222, 333)", a.X, b.X, c.X)
		}
	})

	close(release)
	if !ed.WaitAutomations(3 * time.Second) {
		t.Fatal("concurrent automations did not finish")
	}
}
