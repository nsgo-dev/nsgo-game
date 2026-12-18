package editor_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func hasChipText(view *nsgotest.View, want string) bool {
	if view == nil {
		return false
	}
	if view.Text == want {
		return true
	}
	for _, child := range view.Children {
		if hasChipText(child, want) {
			return true
		}
	}
	return false
}

// #1983 Acceptance: Agent panel turns, queued requests, and automation turns display the pinned selection chip in the Agent panel and task list, and omit it when sent with no selection.
func TestAgentPanelShowsPinnedSelectionChipForPanelAutomationAndQueuedTurns(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Level 01",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers: []sceneformat.LayerDoc{{
			Name:  "Actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "slime_01", Name: "Slime"},
				{ID: "slime_02"},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(func() { ed.RunHeadless(func() { _ = ed.Close() }) })
	ed.ScenePath = "scenes/level_01.scene.yaml"
	ed.SetRightRailTab(editor.RightTabAgent)

	// 1. Multi-select Agent panel turn pins both objects; clearing selection does not change the chip.
	ed.SelectObjects([]string{"slime_01", "slime_02"})
	ed.StartAgentRequest("move both slimes")
	ed.ClearSelection()

	// 2. Empty-selection Agent panel turn has no selection chip.
	ed.StartAgentRequest("check the level")

	// 3. Offline queued request captures its selection and clones it defensively.
	ed.SetAgentOffline(true)
	ed.SelectObject("slime_01")
	q := ed.QueueAgentRequest("speed up slime")
	ed.SelectObject("slime_02")

	// Mutating the slice returned by AgentQueuedRequests must not mutate internal queued state.
	gotQueued := ed.AgentQueuedRequests()
	if len(gotQueued) != 1 || !slices.Equal(gotQueued[0].SelectionIDs, []string{"slime_01"}) {
		t.Fatalf("AgentQueuedRequests = %+v, want 1 item pinning [slime_01]", gotQueued)
	}
	gotQueued[0].SelectionIDs[0] = "tampered"
	again := ed.AgentQueuedRequests()
	if !slices.Equal(again[0].SelectionIDs, []string{"slime_01"}) {
		t.Fatalf("queued SelectionIDs mutated through caller slice: %v", again[0].SelectionIDs)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	panelChip := app.Find("id:agent-turn-selection-turn-1")
	if !hasChipText(panelChip, "2 · Slime, slime_02") {
		t.Fatalf("panel turn-1 selection chip = %+v, want text %q", panelChip, "2 · Slime, slime_02")
	}
	if app.Exists("id:agent-turn-selection-turn-2") {
		t.Fatal("empty-selection panel turn-2 should not render a selection chip")
	}
	queueChip := app.Find("id:agent-queue-selection-" + q.ID)
	if !hasChipText(queueChip, "Slime") {
		t.Fatalf("offline queued selection chip = %+v, want text %q", queueChip, "Slime")
	}
}

func TestAutomationTurnChipInAgentPanelAndTaskListAndCapQueuePreservation(t *testing.T) {
	dir := t.TempDir()
	scenesDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(scenesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       "AutoChipTest",
		ID:         "dev.nsgo.autochiptest",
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
	levelYAML := "version: 1\nname: Level 01\nlayers:\n  - name: Actors\n    space: world\n    order: 0\n    objects:\n      - id: slime_01\n        name: Slime\n      - id: slime_02\n        name: Slime 2\n"
	if err := os.WriteFile(filepath.Join(scenesDir, "level_01.scene.yaml"), []byte(levelYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".nsgo"), 0o755); err != nil {
		t.Fatal(err)
	}
	autoYAML := "version: 1\nautomations:\n  - id: level-check\n    name: Check level\n    enabled: true\n    trigger:\n      event: file_changed\n      glob: scenes/*.scene.yaml\n    instruction: Inspect selected object.\n"
	if err := os.WriteFile(filepath.Join(dir, ".nsgo", "automations.yaml"), []byte(autoYAML), 0o644); err != nil {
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
	ed.SetRightRailTab(editor.RightTabAgent)

	started := make(chan editor.AgentRequest, 2)
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
		started <- req
		emit(editor.AgentEvent{Kind: editor.AgentEventMessage, Text: "Checked."})
		emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		return nil
	})

	// Reach weekly request limit so the automation queues while slime_01 is selected.
	if err := ed.SetWeeklyRequestLimit(1); err != nil {
		t.Fatal(err)
	}
	ed.RecordAgentRequest(1)
	ed.SelectObject("slime_01")
	if n := ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml"); n != 0 {
		t.Fatalf("capped NotifyAutomationFileChanged = %d, want 0 (queued)", n)
	}
	// Change live selection before checking UI and sending the queued automation.
	ed.SelectObject("slime_02")

	queued := ed.AgentQueuedRequests()
	if len(queued) != 1 || !slices.Equal(queued[0].SelectionIDs, []string{"slime_01"}) {
		t.Fatalf("queued automation = %+v, want 1 item pinning [slime_01]", queued)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	queuedChip := app.Find("id:agent-queued-selection-" + queued[0].ID)
	if !hasChipText(queuedChip, "Slime") {
		t.Fatalf("cap-queued automation chip = %+v, want text %q", queuedChip, "Slime")
	}

	// Raise cap and send the queued automation while slime_02 is selected: it must still pin slime_01.
	if err := ed.SetWeeklyRequestLimit(10); err != nil {
		t.Fatal(err)
	}
	if err := ed.SendQueuedAgentRequest(queued[0].ID); err != nil {
		t.Fatalf("SendQueuedAgentRequest: %v", err)
	}
	select {
	case req := <-started:
		if req.SelectedID != "slime_01" || req.TaskID != "auto-turn-1" {
			t.Fatalf("queued automation req = (selected=%q, task=%q), want (slime_01, auto-turn-1)", req.SelectedID, req.TaskID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued automation did not start")
	}
	deadline := time.Now().Add(3 * time.Second)
	for ed.AutomationRunningCount() > 0 && time.Now().Before(deadline) {
		app.Settle()
		time.Sleep(10 * time.Millisecond)
	}
	if ed.AutomationRunningCount() > 0 {
		t.Fatal("queued automation did not finish")
	}

	app.Settle()
	turnChip := app.Find("id:agent-turn-selection-auto-turn-1")
	if !hasChipText(turnChip, "Slime") {
		t.Fatalf("automation turn chip = %+v, want text %q", turnChip, "Slime")
	}
	app.Press("id:status-tasks")
	app.Settle()
	taskChip := app.Find("id:task-selection-auto-turn-1")
	if !hasChipText(taskChip, "Slime") {
		t.Fatalf("automation task chip = %+v, want text %q", taskChip, "Slime")
	}
}

func TestRetryAndSwitchAgentTurnPreserveSelectionPinAndEmptyPin(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Level 01",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers: []sceneformat.LayerDoc{{
			Name:  "Actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "slime_01", Name: "Slime A"},
				{ID: "slime_02", Name: "Slime B"},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(func() { ed.RunHeadless(func() { _ = ed.Close() }) })
	ed.ScenePath = "scenes/level_01.scene.yaml"

	started := make(chan editor.AgentRequest, 6)
	var failNext atomic.Bool
	failNext.Store(true)
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
		started <- req
		if failNext.Swap(false) {
			return errors.New("transient error")
		}
		emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		return nil
	})
	ed.NotifyAgentMCPConnected(editor.AgentClientInfo{
		ID:        "claude-1",
		Name:      "claude-code",
		Transport: "stdio",
	})
	waitIdle := func(target *editor.Editor) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var working bool
			target.RunHeadless(func() { working = target.AgentWorking() })
			if !working {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("agent did not become idle")
	}

	// 1. Failed turn with [slime_01, slime_02] pinned; live selection changes before RetryAgentTurn.
	ed.RunHeadless(func() {
		ed.SelectObjects([]string{"slime_01", "slime_02"})
		if err := ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "move both"); err != nil {
			t.Fatalf("SubmitAgentTaskPrompt: %v", err)
		}
	})
	<-started
	waitIdle(ed)
	var origTurnID string
	ed.RunHeadless(func() {
		turns := ed.AgentTurns()
		if len(turns) != 1 {
			t.Fatalf("turns = %d, want 1", len(turns))
		}
		origTurnID = turns[0].ID
		ed.ClearSelection()
		if err := ed.RetryAgentTurn(origTurnID); err != nil {
			t.Fatalf("RetryAgentTurn: %v", err)
		}
	})
	req := <-started
	if req.SelectedID != "slime_02" {
		t.Fatalf("retry SelectedID = %q, want slime_02", req.SelectedID)
	}
	waitIdle(ed)
	ed.RunHeadless(func() {
		latest, ok := ed.LatestAgentTurn()
		if !ok || !slices.Equal(latest.Context.SelectionIDs, []string{"slime_01", "slime_02"}) {
			t.Fatalf("retried turn pin = %+v, want [slime_01 slime_02]", latest.Context.SelectionIDs)
		}
	})

	// 2. Failed turn with EMPTY selection; live selection is set before RetryAgentTurn (must stay empty).
	failNext.Store(true)
	ed.RunHeadless(func() {
		ed.ClearSelection()
		if err := ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "audit level"); err != nil {
			t.Fatalf("SubmitAgentTaskPrompt(empty): %v", err)
		}
	})
	<-started
	waitIdle(ed)
	ed.RunHeadless(func() {
		emptyTurn, _ := ed.LatestAgentTurn()
		ed.SelectObject("slime_01")
		if err := ed.RetryAgentTurn(emptyTurn.ID); err != nil {
			t.Fatalf("RetryAgentTurn(empty): %v", err)
		}
	})
	req = <-started
	if req.SelectedID != "" {
		t.Fatalf("retry empty-pin SelectedID = %q, want empty", req.SelectedID)
	}
	waitIdle(ed)
	ed.RunHeadless(func() {
		retriedEmpty, _ := ed.LatestAgentTurn()
		if len(retriedEmpty.Context.SelectionIDs) != 0 {
			t.Fatalf("retried empty turn pin = %v, want empty", retriedEmpty.Context.SelectionIDs)
		}
	})

	// 3. SwitchAgentTurnToAlternative preserves the original turn's pin (and empty pin) after live selection changes.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(529)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type":  "error",
			"error": map[string]string{"type": "overloaded_error", "message": "Overloaded"},
		})
	}))
	defer srv.Close()

	sched := &fakeRetryScheduler{}
	ed2, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(func() { ed2.RunHeadless(func() { _ = ed2.Close() }) })
	ed2.ScenePath = "scenes/level_01.scene.yaml"
	ed2.AgentScheduleAfter = sched.schedule
	ed2.BuiltInAgentEndpoint = srv.URL
	ed2.BuiltInHTTPClient = srv.Client()
	switchedCh := make(chan editor.AgentRequest, 2)
	ed2.AgentRunner = editor.AgentRunnerFunc(func(_ context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
		switchedCh <- req
		emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		return nil
	})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed2)
	}, nsgotest.Size(1280, 720), nsgotest.Secrets(map[string]string{
		editor.AgentAPIKeySecretAccount: "sk-ant-switch-pin-test",
	}))
	ed2.NotifyAgentMCPConnected(editor.AgentClientInfo{
		ID:        "claude-1",
		Name:      "claude-code",
		Transport: "stdio",
	})
	app.Settle()

	ed2.SelectObject("slime_01")
	if err := ed2.SubmitAgentTaskPrompt(editor.AgentTaskPlaytest, "inspect slime"); err != nil {
		t.Fatalf("SubmitAgentTaskPrompt(playtest): %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool {
		ts := ed2.AgentTurns()
		return len(ts) == 1 && ts[0].ModelError != nil
	})
	ed2.SelectObject("slime_02")
	if err := ed2.SwitchAgentTurnToAlternative(ed2.AgentTurns()[0].ID); err != nil {
		t.Fatalf("SwitchAgentTurnToAlternative: %v", err)
	}
	select {
	case sreq := <-switchedCh:
		if sreq.SelectedID != "slime_01" {
			t.Fatalf("switched SelectedID = %q, want slime_01", sreq.SelectedID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("switched turn did not start")
	}
	app.WaitUntil(5*time.Second, func() bool { return !ed2.AgentWorking() })
	switchedTurn, _ := ed2.LatestAgentTurn()
	if !slices.Equal(switchedTurn.Context.SelectionIDs, []string{"slime_01"}) {
		t.Fatalf("switched turn pin = %v, want [slime_01]", switchedTurn.Context.SelectionIDs)
	}
}

func TestScenePathNormalizationForOpenSceneAndAutomationPin(t *testing.T) {
	dir := t.TempDir()
	scenesDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(scenesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       "PathNormTest",
		ID:         "dev.nsgo.pathnormtest",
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
	levelYAML := "version: 1\nname: Level 01\nlayers:\n  - name: Actors\n    space: world\n    order: 0\n    objects:\n      - id: slime_01\n        name: Slime\n"
	if err := os.WriteFile(filepath.Join(scenesDir, "level_01.scene.yaml"), []byte(levelYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".nsgo"), 0o755); err != nil {
		t.Fatal(err)
	}
	autoYAML := "version: 1\nautomations:\n  - id: level-check\n    name: Check level\n    enabled: true\n    trigger:\n      event: file_changed\n      glob: scenes/*.scene.yaml\n    instruction: Inspect selected object.\n"
	if err := os.WriteFile(filepath.Join(dir, ".nsgo", "automations.yaml"), []byte(autoYAML), 0o644); err != nil {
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
	release := make(chan struct{})
	started := make(chan editor.AgentRequest, 4)
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, _ func(editor.AgentEvent)) error {
		started <- req
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	// Windows-style backslash trigger path matches the open scene and registers a task-scoped pin.
	ed.RunHeadless(func() {
		ed.SelectObject("slime_01")
		if n := ed.NotifyAutomationFileChanged(`scenes\level_01.scene.yaml`); n != 1 {
			t.Fatalf("NotifyAutomationFileChanged(backslash open scene) = %d, want 1", n)
		}
	})
	req1 := <-started
	if req1.SelectedID != "slime_01" || req1.ScenePath != "scenes/level_01.scene.yaml" {
		t.Fatalf("backslash open-scene req = (selected=%q, scene=%q), want (slime_01, scenes/level_01.scene.yaml)", req1.SelectedID, req1.ScenePath)
	}
	ed.RunHeadless(func() {
		pin1, ok := ed.OpenAgentTurnPin(req1.TaskID)
		if !ok || !pin1.SceneOpen || !slices.Equal(pin1.SelectionIDs, []string{"slime_01"}) {
			t.Fatalf("OpenAgentTurnPin(%q) = %+v, %v; want open scene pinning [slime_01]", req1.TaskID, pin1, ok)
		}

		// Windows-style backslash trigger path for a DIFFERENT scene must pin nothing.
		if n := ed.NotifyAutomationFileChanged(`scenes\level_02.scene.yaml`); n != 1 {
			t.Fatalf("NotifyAutomationFileChanged(backslash other scene) = %d, want 1", n)
		}
	})
	req2 := <-started
	if req2.SelectedID != "" || req2.ScenePath != "scenes/level_02.scene.yaml" {
		t.Fatalf("backslash other-scene req = (selected=%q, scene=%q), want empty selection for scenes/level_02.scene.yaml", req2.SelectedID, req2.ScenePath)
	}
	ed.RunHeadless(func() {
		pin2, ok := ed.OpenAgentTurnPin(req2.TaskID)
		if !ok || pin2.SceneOpen || len(pin2.SelectionIDs) != 0 {
			t.Fatalf("OpenAgentTurnPin(%q) = %+v, %v; want SceneOpen=false and empty SelectionIDs", req2.TaskID, pin2, ok)
		}

		// Traversal path must not trigger automations at all.
		if n := ed.NotifyAutomationFileChanged(`../outside.scene.yaml`); n != 0 {
			t.Fatalf("NotifyAutomationFileChanged(traversal) = %d, want 0", n)
		}
	})

	close(release)
	if !ed.WaitAutomations(3 * time.Second) {
		t.Fatal("automations did not finish")
	}

	// Unsaved in-memory scene matches its Doc.Name across SubmitTask and OpenAgentTurnPin.
	unsavedDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Unsaved Room",
		Layers: []sceneformat.LayerDoc{{
			Name:    "Actors",
			Space:   sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{ID: "slime_01", Name: "Slime"}},
		}},
	}
	edUnsaved, err := editor.New(unsavedDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { edUnsaved.RunHeadless(func() { _ = edUnsaved.Close() }) })
	edUnsaved.SelectObject("slime_01")
	task, err := edUnsaved.SubmitTask(editor.TaskRequest{
		ID:           "unsaved-task",
		Title:        "Tune unsaved slime",
		InitialState: editor.TaskQueued,
	})
	if err != nil {
		t.Fatalf("SubmitTask(unsaved): %v", err)
	}
	if task.ScenePath != "Unsaved Room" {
		t.Fatalf("unsaved task.ScenePath = %q, want Unsaved Room", task.ScenePath)
	}
	edUnsaved.StartAgentRequest("tune unsaved slime")
	uPin, ok := edUnsaved.OpenAgentTurnPin("")
	if !ok || !uPin.SceneOpen || !slices.Equal(uPin.SelectionIDs, []string{"slime_01"}) {
		t.Fatalf("unsaved OpenAgentTurnPin = %+v, %v; want open scene pinning [slime_01]", uPin, ok)
	}
}
