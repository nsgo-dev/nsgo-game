package editormcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestPluginContextActionsMCPToolsAllTargetsAndLifecycle(t *testing.T) {
	f := openFixture(t)
	if _, err := f.ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID:   "crate",
		Name: "Crate",
		X:    100,
		Y:    40,
	}); err != nil {
		t.Fatal(err)
	}
	f.ed.History.Clear()

	var readObjGot, fileGot string
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "ctxkit",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{
			{
				ID:     "read_obj",
				Label:  "Read Object",
				Target: editor.TargetObject,
				Action: editor.AgentRead,
				Run: func(_ *editor.Editor, ref editor.ContextRef) error {
					readObjGot = ref.ObjectID + "@" + ref.Layer
					return nil
				},
			},
			{
				ID:     "rename_obj",
				Label:  "Rename Object",
				Target: editor.TargetObject,
				Action: editor.AgentEdit,
				Applies: func(ed *editor.Editor, ref editor.ContextRef) bool {
					o, _ := ed.FindResolvedObject(ref.ObjectID)
					return o != nil && o.Components != nil && o.Components["body"] != nil
				},
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.SetObjectName(ref.ObjectID, "Renamed "+ref.ObjectID)
				},
			},
			{
				ID:     "boost_comp",
				Label:  "Boost Component",
				Target: editor.TargetComponent,
				Action: editor.AgentEdit,
				Applies: func(_ *editor.Editor, ref editor.ContextRef) bool {
					return ref.Component == "body"
				},
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.SetComponentField(ref.ObjectID, ref.Component, "speed", 99.0)
				},
			},
			{
				ID:     "read_file",
				Label:  "Read File",
				Target: editor.TargetFile,
				Action: editor.AgentRead,
				Run: func(_ *editor.Editor, ref editor.ContextRef) error {
					fileGot = ref.File
					return nil
				},
			},
			{
				ID:     "rename_layer",
				Label:  "Rename Layer",
				Target: editor.TargetLayer,
				Action: editor.AgentEdit,
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.RenameLayer(ref.Layer, ref.Layer+"_done")
				},
			},
			{
				ID:     "purge_obj",
				Label:  "Purge Object",
				Target: editor.TargetObject,
				Action: editor.AgentDelete,
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.DeleteObject(ref.ObjectID)
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var s *editormcp.Server
	f.ed.RunHeadless(func() {
		s = editormcp.New(f.ed, editormcp.Options{})
	})
	t.Cleanup(func() {
		f.ed.RunHeadless(func() { _ = s.Close() })
	})

	changed := make(chan struct{}, 16)
	cs := connect(t, s, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})

	// While plugin is off, none of its context action tools are listed.
	tools := listToolNames(t, cs)
	for _, name := range []string{
		"plugin.ctxkit.read_obj",
		"plugin.ctxkit.rename_obj",
		"plugin.ctxkit.boost_comp",
		"plugin.ctxkit.read_file",
		"plugin.ctxkit.rename_layer",
		"plugin.ctxkit.purge_obj",
	} {
		if _, ok := tools[name]; ok {
			t.Fatalf("unexpected tool %s while plugin is off", name)
		}
	}

	// Turn plugin on: non-delete tools appear; AgentDelete starts DefaultOff.
	f.ed.RunHeadless(func() {
		if err := f.ed.SetPluginEnabled("ctxkit", true); err != nil {
			t.Fatal(err)
		}
	})
	waitListChanged(t, changed)

	tools = listToolNames(t, cs)
	for _, name := range []string{
		"plugin.ctxkit.read_obj",
		"plugin.ctxkit.rename_obj",
		"plugin.ctxkit.boost_comp",
		"plugin.ctxkit.read_file",
		"plugin.ctxkit.rename_layer",
	} {
		if _, ok := tools[name]; !ok {
			t.Fatalf("missing tool %s after enabling plugin", name)
		}
	}
	if _, ok := tools["plugin.ctxkit.purge_obj"]; ok {
		t.Fatal("AgentDelete context action should start DefaultOff")
	}
	if f.ed.IsMCPToolEnabledWithDefault("plugin.ctxkit.purge_obj", true) {
		t.Fatal("IsMCPToolEnabledWithDefault(purge_obj, true) = true, want false")
	}

	// 1. Read TargetObject defaults to SelectedID when id is omitted.
	f.ed.RunHeadless(func() { f.ed.SelectObject("hero") })
	mustOK(t, call(t, cs, "plugin.ctxkit.read_obj", map[string]any{}))
	if readObjGot != "hero@actors" {
		t.Fatalf("readObjGot = %q, want hero@actors", readObjGot)
	}

	// 2. Mutating TargetObject outside an agent turn refuses omitted id, works with explicit id, and ONE Undo restores.
	res := call(t, cs, "plugin.ctxkit.rename_obj", map[string]any{})
	if !res.IsError || !strings.Contains(text(res), "no id was given") {
		t.Fatalf("mutating TargetObject without id outside turn = %q (err=%v), want refusal", text(res), res.IsError)
	}
	// Applies == false on crate (no body component) refuses cleanly.
	res = call(t, cs, "plugin.ctxkit.rename_obj", map[string]any{"id": "crate"})
	if !res.IsError || !strings.Contains(text(res), "does not apply") {
		t.Fatalf("rename_obj on crate = %q (err=%v), want does not apply", text(res), res.IsError)
	}
	beforeRename, err := f.ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	mustOK(t, call(t, cs, "plugin.ctxkit.rename_obj", map[string]any{"id": "hero"}))
	if obj, _, _ := f.ed.FindObject("hero"); obj == nil || obj.Name != "Renamed hero" {
		t.Fatalf("hero after rename_obj = %+v", obj)
	}
	f.ed.RunHeadless(func() { f.ed.Undo() })
	afterRenameUndo, err := f.ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterRenameUndo, beforeRename) {
		t.Fatalf("ONE Undo of rename_obj did not restore scene:\n%s\nwant:\n%s", afterRenameUndo, beforeRename)
	}

	// 3. Inside an agent turn, mutating TargetComponent without id uses the pinned selection (not live selection).
	f.ed.RunHeadless(func() {
		pinTurn(t, f.ed, "hero")
		f.ed.SelectObject("crate")
	})
	mustOK(t, call(t, cs, "plugin.ctxkit.boost_comp", map[string]any{"component": "body"}))
	if v, ok := f.ed.ComponentField("hero", "body", "speed"); !ok || v != 99.0 {
		t.Fatalf("hero body.speed = %v (%v), want 99", v, ok)
	}
	f.ed.RunHeadless(func() { f.ed.Undo() })

	// 4. TargetFile defaults to ed.SelectedFile and also accepts explicit path.
	f.ed.RunHeadless(func() { f.ed.SelectFile("scenes/room.scene.yaml") })
	mustOK(t, call(t, cs, "plugin.ctxkit.read_file", map[string]any{}))
	if fileGot != "scenes/room.scene.yaml" {
		t.Fatalf("fileGot = %q, want scenes/room.scene.yaml", fileGot)
	}
	mustOK(t, call(t, cs, "plugin.ctxkit.read_file", map[string]any{"path": "game.yaml"}))
	if fileGot != "game.yaml" {
		t.Fatalf("explicit path fileGot = %q, want game.yaml", fileGot)
	}

	// 5. TargetLayer defaults to ed.ActiveLayer and ONE Undo reverts.
	hasLayer := func(name string) bool {
		return slices.ContainsFunc(f.ed.Layers(), func(l editor.LayerInfo) bool { return l.Name == name })
	}
	f.ed.RunHeadless(func() { f.ed.SetActiveLayer("props") })
	mustOK(t, call(t, cs, "plugin.ctxkit.rename_layer", map[string]any{}))
	if !hasLayer("props_done") {
		t.Fatal("expected layer props_done after rename_layer")
	}
	f.ed.RunHeadless(func() { f.ed.Undo() })
	if !hasLayer("props") || hasLayer("props_done") {
		t.Fatal("ONE Undo did not restore renamed layer")
	}

	// 6. Disabling plugin removes tools; Redo restores them.
	f.ed.RunHeadless(func() {
		if err := f.ed.SetPluginEnabled("ctxkit", false); err != nil {
			t.Fatal(err)
		}
	})
	waitListChanged(t, changed)
	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.ctxkit.read_obj"]; ok {
		t.Fatal("expected plugin.ctxkit.read_obj to disappear when plugin disabled")
	}
	f.ed.RunHeadless(func() { f.ed.Undo() })
	waitListChanged(t, changed)
	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.ctxkit.read_obj"]; !ok {
		t.Fatal("expected plugin.ctxkit.read_obj to reappear after Undo")
	}
}

func TestPluginContextActionsPermissionsAndYouOnly(t *testing.T) {
	f := openFixture(t)
	fileEdits := 0
	objEdits := 0
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "guard",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{
			{
				ID:     "touch_obj",
				Label:  "Touch Object",
				Target: editor.TargetObject,
				Action: editor.AgentEdit,
				Run: func(*editor.Editor, editor.ContextRef) error {
					objEdits++
					return nil
				},
			},
			{
				ID:     "touch_file",
				Label:  "Touch File",
				Target: editor.TargetFile,
				Action: editor.AgentEdit,
				Run: func(*editor.Editor, editor.ContextRef) error {
					fileEdits++
					return nil
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SelectPermissionProfile(editor.PermissionProfileCautious); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SetPluginEnabled("guard", true); err != nil {
		t.Fatal(err)
	}

	askCount := 0
	answer := editormcp.PermissionAnswerPending
	var s *editormcp.Server
	f.ed.RunHeadless(func() {
		s = editormcp.New(f.ed, editormcp.Options{
			OnPermissionAsk: func(_ context.Context, _ editor.PermissionEvaluation) (editormcp.PermissionPromptAnswer, error) {
				askCount++
				return answer, nil
			},
		})
	})
	t.Cleanup(func() {
		f.ed.RunHeadless(func() { _ = s.Close() })
	})
	cs := connect(t, s, nil)

	// Cautious asks before AgentEdit context action.
	res := call(t, cs, "plugin.guard.touch_obj", map[string]any{"id": "hero"})
	if !res.IsError || askCount != 1 || objEdits != 0 {
		t.Fatalf("pending ask = %q (err=%v, ask=%d, runs=%d)", text(res), res.IsError, askCount, objEdits)
	}
	answer = editormcp.PermissionAnswerAllowOnce
	mustOK(t, call(t, cs, "plugin.guard.touch_obj", map[string]any{"id": "hero"}))
	if objEdits != 1 {
		t.Fatalf("objEdits = %d, want 1", objEdits)
	}

	// You-only file (permissions.yaml) is refused even when path is omitted and defaults to ed.SelectedFile.
	if err := f.ed.SelectPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	f.ed.RunHeadless(func() { f.ed.SelectFile("permissions.yaml") })
	res = call(t, cs, "plugin.guard.touch_file", map[string]any{})
	if !res.IsError || !strings.Contains(strings.ToLower(text(res)), "you only") || fileEdits != 0 {
		t.Fatalf("You-only default file refusal = %q (err=%v, runs=%d)", text(res), res.IsError, fileEdits)
	}
}

func TestPluginContextActionsAutomationSync(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "autokit",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{{
			ID:     "ping_layer",
			Label:  "Ping Layer",
			Target: editor.TargetLayer,
			Action: editor.AgentRead,
			Run:    func(*editor.Editor, editor.ContextRef) error { return nil },
		}},
	}); err != nil {
		t.Fatal(err)
	}

	var root *core.Scope
	var s *editormcp.Server
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root = cx
		s = editormcp.New(f.ed, editormcp.Options{Run: cx.Post})
		if err := s.RegisterAutomation(cx); err != nil {
			t.Errorf("RegisterAutomation: %v", err)
		}
		cx.Cleanup(func() { _ = s.Close() })
		return core.View{}
	}, nsgotest.Size(640, 360))

	callAuto := func(name string, args json.RawMessage) (json.RawMessage, error) {
		t.Helper()
		var raw json.RawMessage
		var err error
		app.Post(func() { raw, err = automation.Call(root, context.Background(), name, args) })
		app.Settle()
		return raw, err
	}

	if _, err := callAuto("plugin.autokit.ping_layer", json.RawMessage(`{"layer":"actors"}`)); err == nil {
		t.Fatal("inactive plugin context action exposed in automation")
	}
	app.Post(func() {
		if err := f.ed.SetPluginEnabled("autokit", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	raw, err := callAuto("plugin.autokit.ping_layer", json.RawMessage(`{"layer":"actors"}`))
	if err != nil {
		t.Fatalf("automation.Call(ping_layer): %v", err)
	}
	if !strings.Contains(string(raw), "actors") {
		t.Fatalf("automation.Call result = %s, want layer actors", raw)
	}
	app.Post(func() {
		if err := f.ed.SetPluginEnabled("autokit", false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if _, err := callAuto("plugin.autokit.ping_layer", json.RawMessage(`{"layer":"actors"}`)); err == nil {
		t.Fatal("disabled plugin context action remained in automation")
	}
}

func TestPluginContextActionsPathTraversalLayerHoldAndDeleteReview(t *testing.T) {
	f := openFixture(t)
	// Keep t1 and t2 running for the whole test: the fixture's default runner finishes a task's turn at once, and finishing a turn releases the task's holds and drops its recorded changes, racing the checks below.
	f.ed.AgentTaskRunner = holdTaskUntilCanceled
	var fileRuns int
	var layerRenamed string
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "edgekit",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{
			{
				ID:     "read_file",
				Label:  "Read File",
				Target: editor.TargetFile,
				Action: editor.AgentRead,
				Run: func(_ *editor.Editor, _ editor.ContextRef) error {
					fileRuns++
					return nil
				},
			},
			{
				ID:     "edit_file",
				Label:  "Edit File",
				Target: editor.TargetFile,
				Action: editor.AgentEdit,
				Run: func(_ *editor.Editor, _ editor.ContextRef) error {
					fileRuns++
					return nil
				},
			},
			{
				ID:     "edit_comp",
				Label:  "Edit Comp",
				Target: editor.TargetComponent,
				Action: editor.AgentEdit,
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.SetComponentField(ref.ObjectID, ref.Component, "speed", 77.0)
				},
			},
			{
				ID:     "rename_layer",
				Label:  "Rename Layer",
				Target: editor.TargetLayer,
				Action: editor.AgentEdit,
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					layerRenamed = ref.Layer
					return ed.RenameLayer(ref.Layer, ref.Layer+"_held")
				},
			},
			{
				ID:     "delete_obj",
				Label:  "Delete Object",
				Target: editor.TargetObject,
				Action: editor.AgentDelete,
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.DeleteObject(ref.ObjectID)
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SelectPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SetPluginEnabled("edgekit", true); err != nil {
		t.Fatal(err)
	}

	var s *editormcp.Server
	f.ed.RunHeadless(func() {
		s = editormcp.New(f.ed, editormcp.Options{})
		if err := f.ed.SetMCPToolEnabled("plugin.edgekit.delete_obj", true); err != nil {
			t.Fatal(err)
		}
	})
	t.Cleanup(func() {
		f.ed.RunHeadless(func() { _ = s.Close() })
	})
	cs := connect(t, s, nil)

	// 1. TargetFile rejects traversal, absolute paths, and "." on both AgentRead and AgentEdit.
	for _, bad := range []string{"../game.yaml", "/etc/passwd", "."} {
		for _, tool := range []string{"plugin.edgekit.read_file", "plugin.edgekit.edit_file"} {
			res := call(t, cs, tool, map[string]any{"path": bad})
			if !res.IsError {
				t.Fatalf("%s(%q) unexpectedly succeeded", tool, bad)
			}
		}
	}
	if fileRuns != 0 {
		t.Fatalf("fileRuns = %d, want 0 after rejected paths", fileRuns)
	}

	// 2. TargetComponent rejects whitespace-only component and trims surrounding whitespace.
	res := call(t, cs, "plugin.edgekit.edit_comp", map[string]any{"id": "hero", "component": "   "})
	if !res.IsError || !strings.Contains(text(res), "component must not be empty") {
		t.Fatalf("whitespace component = %q (err=%v), want empty refusal", text(res), res.IsError)
	}
	mustOK(t, call(t, cs, "plugin.edgekit.edit_comp", map[string]any{"id": "hero", "component": " body "}))
	if v, ok := f.ed.ComponentField("hero", "body", "speed"); !ok || v != 77.0 {
		t.Fatalf("hero body.speed = %v (%v), want 77", v, ok)
	}
	f.ed.RunHeadless(func() { f.ed.Undo() })

	// 3. TargetLayer resolves ActiveLayer once before acquiring hold even if ActiveLayer changes while blocked.
	// Keep the parallel tasks running for the whole test: the default runner finishes on its own goroutine and releases the task's holds and recorded changes, which raced the hold and review assertions below.
	f.ed.AgentTaskRunner = holdTaskUntilCanceled
	if _, err := f.ed.SubmitTask(editor.TaskRequest{ID: "t1", Number: 1, Title: "Task 1", StartMode: editor.TaskStartParallel}); err != nil {
		t.Fatalf("SubmitTask t1: %v", err)
	}
	c1 := connectTaskClient(t, s, "t1")
	f.ed.RunHeadless(func() { f.ed.SetActiveLayer("actors") })
	mustOK(t, call(t, c1, "plugin.edgekit.rename_layer", map[string]any{}))
	if held := s.HeldObjects(); held["layer:actors"] != "t1" {
		t.Fatalf("t1 does not hold layer:actors: %+v", held)
	}
	f.ed.RunHeadless(func() {
		f.ed.Undo()
		f.ed.SetActiveLayer("actors")
	})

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
			ed.SetActiveLayer("props")
			return nil
		})
		s.ReleaseTaskHolds("t1")
	})

	mustOK(t, call(t, cs, "plugin.edgekit.rename_layer", map[string]any{}))
	mu.Lock()
	gotBlocked := append([]string(nil), blocked...)
	mu.Unlock()
	if len(gotBlocked) == 0 || gotBlocked[0] != "layer:actors" {
		t.Fatalf("rename_layer waited on %v, want layer:actors", gotBlocked)
	}
	if layerRenamed != "actors" {
		t.Fatalf("layerRenamed = %q, want held layer actors (not switched props)", layerRenamed)
	}
	s.SetHoldBlockedHook(nil)

	// 4. AgentDelete context action that deletes target records "removed" in TaskReviewSnapshot and has DestructiveHint.
	perms := f.ed.Permissions()
	perms.Rules = append([]editor.PermissionRule{{
		Action:   editor.PermissionActionDelete,
		Patterns: []string{"scenes/**"},
		Decision: editor.PermissionAllow,
	}}, perms.Rules...)
	if err := f.ed.SetPermissions(perms); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ed.SubmitTask(editor.TaskRequest{ID: "t2", Number: 2, Title: "Task 2", StartMode: editor.TaskStartParallel}); err != nil {
		t.Fatalf("SubmitTask t2: %v", err)
	}
	c2 := connectTaskClient(t, s, "t2")
	tools := listToolNames(t, c2)
	delTool := tools["plugin.edgekit.delete_obj"]
	if delTool == nil || delTool.Annotations == nil || delTool.Annotations.DestructiveHint == nil || !*delTool.Annotations.DestructiveHint {
		t.Fatalf("delete_obj annotations = %+v, want DestructiveHint=true", delTool)
	}
	mustOK(t, call(t, c2, "plugin.edgekit.delete_obj", map[string]any{"id": "hero"}))
	_, changes, ok := s.TaskReviewSnapshot("t2")
	if !ok || len(changes) == 0 || changes[len(changes)-1].Kind != "removed" {
		t.Fatalf("TaskReviewSnapshot(t2) = (ok=%v, changes=%+v), want removed", ok, changes)
	}
}
