package editor_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestRegisterPluginModuleAPIAndDevelEngineChecks(t *testing.T) {
	ed := newTestEditor(t)

	// Invalid module path is refused without recording a compatibility problem.
	if err := ed.RegisterPlugin(editor.Plugin{
		Name:   "badmod",
		Module: "/leading/slash",
		API:    gameplugin.APIVersion,
	}); err == nil {
		t.Fatal("RegisterPlugin accepted invalid Module path")
	}

	// Invalid Engine constraint syntax is refused even on a (devel) engine build.
	if err := ed.RegisterPlugin(editor.Plugin{
		Name:   "badsyntax",
		API:    gameplugin.APIVersion,
		Engine: ">=not-a-semver",
	}); err == nil {
		t.Fatal("RegisterPlugin accepted invalid Engine constraint syntax")
	}

	// API mismatch is refused with ErrPluginAPIMismatch and recorded for PluginProblems.
	err := ed.RegisterPlugin(editor.Plugin{
		Name:   "stale",
		Module: "example.com/stale",
		API:    gameplugin.APIVersion + 1,
	})
	if !errors.Is(err, editor.ErrPluginAPIMismatch) {
		t.Fatalf("RegisterPlugin with wrong API = %v, want ErrPluginAPIMismatch", err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "zeroapi",
		API:  0,
	}); !errors.Is(err, editor.ErrPluginAPIMismatch) {
		t.Fatalf("RegisterPlugin with API=0 = %v, want ErrPluginAPIMismatch", err)
	}

	// On the in-repo (devel) build, a valid Engine constraint skips the version check with a status note.
	if err := ed.RegisterPlugin(editor.Plugin{
		Name:   "constrained",
		Module: "github.com/nsgo-dev/nsgo-game",
		API:    gameplugin.APIVersion,
		Engine: ">=0.4.0 <0.5.0",
	}); err != nil {
		t.Fatalf("RegisterPlugin with Engine on (devel) build failed: %v", err)
	}
	if !strings.Contains(ed.Status, "skipped engine constraint") || !strings.Contains(ed.Status, "(devel)") {
		t.Fatalf("Status = %q, want skipped engine check note on (devel) build", ed.Status)
	}
	if got := ed.PluginVersion("constrained"); got != "(devel)" {
		t.Fatalf("PluginVersion(constrained) = %q, want \"(devel)\"", got)
	}
	if got := ed.PluginVersion("unknown"); got != "" {
		t.Fatalf("PluginVersion(unknown) = %q, want empty", got)
	}

	// Open a project listing a healthy plugin, an API-mismatched plugin, and a missing plugin.
	dir := writePluginProject(t, "constrained", "stale", "missing-one")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	probs := ed.PluginProblems()
	if len(probs) != 2 {
		t.Fatalf("PluginProblems = %+v, want 2 problems", probs)
	}
	if probs[0].Name != "stale" || probs[0].Kind != editor.PluginProblemAPIMismatch || probs[0].GotAPI != gameplugin.APIVersion+1 || probs[0].WantAPI != gameplugin.APIVersion {
		t.Fatalf("probs[0] = %+v, want stale APIMismatch", probs[0])
	}
	if probs[1].Name != "missing-one" || probs[1].Kind != editor.PluginProblemMissing {
		t.Fatalf("probs[1] = %+v, want missing-one Missing", probs[1])
	}
	if got := ed.MissingPlugins(); !reflect.DeepEqual(got, []string{"missing-one"}) {
		t.Fatalf("MissingPlugins = %v, want [missing-one]", got)
	}
	if !strings.Contains(ed.Status, "missing-one") || !strings.Contains(ed.Status, "stale") {
		t.Fatalf("Status = %q, want both missing and API mismatch diagnostics", ed.Status)
	}
}

func TestPluginLifecycleEnableDisableOrderUndoRedoReopenAndClose(t *testing.T) {
	var log []string
	makePlugin := func(name string) editor.Plugin {
		return editor.Plugin{
			Name: name,
			API:  gameplugin.APIVersion,
			OnEnable: func(ed *editor.Editor) error {
				log = append(log, "+:"+name)
				return nil
			},
			OnDisable: func(ed *editor.Editor) {
				log = append(log, "-:"+name)
			},
		}
	}

	ed := newTestEditor(t)
	for _, name := range []string{"a", "b", "c"} {
		if err := ed.RegisterPlugin(makePlugin(name)); err != nil {
			t.Fatal(err)
		}
	}
	if len(log) != 0 {
		t.Fatalf("registering without a project fired callbacks: %v", log)
	}

	// OpenProject enables listed plugins in project order (b, a).
	dir := writePluginProject(t, "b", "a")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if want := []string{"+:b", "+:a"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("after OpenProject: log = %v, want %v", log, want)
	}

	// SetPluginEnabled turns c on once.
	log = nil
	if err := ed.SetPluginEnabled("c", true); err != nil {
		t.Fatal(err)
	}
	if want := []string{"+:c"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("after SetPluginEnabled(c, true): log = %v, want %v", log, want)
	}
	// Repeating SetPluginEnabled(c, true) is a no-op.
	log = nil
	if err := ed.SetPluginEnabled("c", true); err != nil {
		t.Fatal(err)
	}
	if len(log) != 0 {
		t.Fatalf("redundant SetPluginEnabled fired callbacks: %v", log)
	}

	// Undo turns c off once; Redo turns c back on once.
	log = nil
	if !ed.Undo() {
		t.Fatal("Undo returned false")
	}
	if want := []string{"-:c"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("after Undo: log = %v, want %v", log, want)
	}
	log = nil
	if !ed.Redo() {
		t.Fatal("Redo returned false")
	}
	if want := []string{"+:c"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("after Redo: log = %v, want %v", log, want)
	}

	// Reopening the same project disables active plugins in reverse order (c, a, b), then enables the project's saved list (b, a) in project order.
	log = nil
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if want := []string{"-:c", "-:a", "-:b", "+:b", "+:a"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("after reopening project: log = %v, want %v", log, want)
	}

	// Close disables active plugins in reverse order (a, b), and a second Close is a no-op.
	log = nil
	if err := ed.Close(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"-:a", "-:b"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("after Close: log = %v, want %v", log, want)
	}
	log = nil
	if err := ed.Close(); err != nil {
		t.Fatal(err)
	}
	if len(log) != 0 {
		t.Fatalf("second Close fired callbacks: %v", log)
	}
}

func TestPluginLifecycleEditorViewCleanupDisablesPlugins(t *testing.T) {
	var disabled []string
	ed := newTestEditor(t)
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "a",
		API:  gameplugin.APIVersion,
		OnDisable: func(*editor.Editor) {
			disabled = append(disabled, "a")
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "b",
		API:  gameplugin.APIVersion,
		OnDisable: func(*editor.Editor) {
			disabled = append(disabled, "b")
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(writePluginProject(t, "a", "b")); err != nil {
		t.Fatal(err)
	}

	var stop func()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		show := core.NewSignal(cx, true)
		stop = func() { show.Set(false) }
		return core.Dynamic(func(cx *core.Scope) core.Node {
			if !show.Get() {
				return core.View{}
			}
			return editor.EditorView(cx, ed)
		})
	}, nsgotest.Size(1200, 760))
	app.Settle()

	stop()
	app.Settle()

	if want := []string{"b", "a"}; !reflect.DeepEqual(disabled, want) {
		t.Fatalf("disabled on EditorView cleanup = %v, want %v", disabled, want)
	}
}

func TestPluginOnEnableErrorDisablesForSessionWithoutEditingGameYAML(t *testing.T) {
	fail := true
	enableAttempts := 0
	disableCalls := 0
	var events []editor.Event

	ed := newTestEditor(t)
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "flaky",
		API:  gameplugin.APIVersion,
		OnEnable: func(*editor.Editor) error {
			enableAttempts++
			if fail {
				return errors.New("bridge unavailable")
			}
			return nil
		},
		OnDisable: func(*editor.Editor) {
			disableCalls++
		},
		Events: func(_ *editor.Editor, ev editor.Event) {
			events = append(events, ev)
		},
	}); err != nil {
		t.Fatal(err)
	}

	dir := writePluginProject(t, "flaky")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if enableAttempts != 1 {
		t.Fatalf("enableAttempts = %d, want 1", enableAttempts)
	}
	if ed.PluginEnabled("flaky") {
		t.Fatal("flaky reported enabled after OnEnable error")
	}
	if got := ed.ActivePlugins(); len(got) != 0 {
		t.Fatalf("ActivePlugins = %v, want empty", got)
	}
	if !strings.Contains(ed.Status, "bridge unavailable") {
		t.Fatalf("Status = %q, want OnEnable error reported", ed.Status)
	}
	// game.yaml is not modified by the session disable.
	if ed.ProjectDirty() {
		t.Fatal("ProjectDirty = true after OnEnable error, want false")
	}
	if len(ed.Project.Plugins) != 1 || ed.Project.Plugins[0].Name != "flaky" {
		t.Fatalf("Project.Plugins = %+v, want [flaky] unchanged", ed.Project.Plugins)
	}
	if len(events) != 0 {
		t.Fatalf("session-disabled plugin received events: %+v", events)
	}

	// Unrelated project edits do not re-attempt OnEnable during the same session.
	if err := ed.EditProject("Rename", func(f *project.File) { f.Name = "Renamed" }); err != nil {
		t.Fatal(err)
	}
	if enableAttempts != 1 {
		t.Fatalf("enableAttempts after unrelated EditProject = %d, want 1", enableAttempts)
	}
	if disableCalls != 0 {
		t.Fatalf("disableCalls for never-enabled plugin = %d, want 0", disableCalls)
	}

	// Reopening the project starts a new session and retries OnEnable.
	fail = false
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if enableAttempts != 2 {
		t.Fatalf("enableAttempts after reopen = %d, want 2", enableAttempts)
	}
	if !ed.PluginEnabled("flaky") {
		t.Fatal("flaky did not enable on reopen once OnEnable succeeded")
	}
	if len(events) == 0 || events[0].Kind != editor.EventProjectOpened {
		t.Fatalf("events after successful reopen = %+v, want ProjectOpened", events)
	}
}

func TestPluginEventsCoverAllEventKinds(t *testing.T) {
	var events []editor.Event
	ed := newTestEditor(t)
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "observer",
		API:  gameplugin.APIVersion,
		Events: func(_ *editor.Editor, ev editor.Event) {
			events = append(events, ev)
		},
	}); err != nil {
		t.Fatal(err)
	}

	dir := writePluginProject(t, "observer")
	// Add a second scene file to the project.
	secondDoc := sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Second",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "npc",
				Name: "NPC",
			}},
		}},
	}
	secondBytes, err := sceneformat.Encode(&secondDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "second.yaml"), secondBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. ProjectOpened + SceneOpened (for the project's main scene).
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	wantOpen := []editor.Event{
		{Kind: editor.EventProjectOpened},
		{Kind: editor.EventSceneOpened, Scene: "scenes/room.yaml"},
	}
	if !reflect.DeepEqual(events, wantOpen) {
		t.Fatalf("after OpenProject: events = %+v, want %+v", events, wantOpen)
	}

	// 2. SceneOpened via OpenScene (new tab) and switching back to existing tab.
	events = nil
	if err := ed.OpenScene("scenes/second.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenScene("scenes/room.yaml"); err != nil {
		t.Fatal(err)
	}
	wantScenes := []editor.Event{
		{Kind: editor.EventSceneOpened, Scene: "scenes/second.yaml"},
		{Kind: editor.EventSceneOpened, Scene: "scenes/room.yaml"},
	}
	if !reflect.DeepEqual(events, wantScenes) {
		t.Fatalf("after OpenScene: events = %+v, want %+v", events, wantScenes)
	}

	// 3. SelectionChanged (select, redundant select no-op, clear).
	events = nil
	if !ed.SelectObject("hero") {
		t.Fatal("SelectObject(hero) returned false")
	}
	ed.SelectObject("hero") // already selected: must not fire duplicate event
	ed.ClearSelection()
	wantSel := []editor.Event{
		{Kind: editor.EventSelectionChanged},
		{Kind: editor.EventSelectionChanged},
	}
	if !reflect.DeepEqual(events, wantSel) {
		t.Fatalf("after selection changes: events = %+v, want %+v", events, wantSel)
	}

	// 4. SceneSaved (edit scene and Save).
	events = nil
	if err := ed.MoveObject("hero", 42, 24); err != nil {
		t.Fatal(err)
	}
	if err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	wantSaved := []editor.Event{
		{Kind: editor.EventSceneSaved, Scene: "scenes/room.yaml"},
	}
	if !reflect.DeepEqual(events, wantSaved) {
		t.Fatalf("after Save: events = %+v, want %+v", events, wantSaved)
	}

	// 5. PlayStarted and PlayStopped.
	events = nil
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 760))
	if err := ed.Play(); err != nil {
		t.Fatal(err)
	}
	if err := ed.Stop(); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	wantPlay := []editor.Event{
		{Kind: editor.EventPlayStarted},
		{Kind: editor.EventPlayStopped},
	}
	if !reflect.DeepEqual(events, wantPlay) {
		t.Fatalf("after Play/Stop: events = %+v, want %+v", events, wantPlay)
	}

	// 6. ProjectEdited (EditProject, Undo, Redo).
	events = nil
	if err := ed.EditProject("Rename project", func(f *project.File) { f.Name = "Edited Yard" }); err != nil {
		t.Fatal(err)
	}
	ed.Undo()
	ed.Redo()
	wantProj := []editor.Event{
		{Kind: editor.EventProjectEdited},
		{Kind: editor.EventProjectEdited},
		{Kind: editor.EventProjectEdited},
	}
	if !reflect.DeepEqual(events, wantProj) {
		t.Fatalf("after EditProject/Undo/Redo: events = %+v, want %+v", events, wantProj)
	}
}
