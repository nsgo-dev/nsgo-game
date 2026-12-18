package editor_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestAgentDraftersRelabelledCardsScreenshots captures the relabelled Merge, Changes, and Automations
// draft cards across rule-based (no agent connected), malformed-answer fallback (with visible note),
// and connected-agent states for visual inspection (#1508).
func TestAgentDraftersRelabelledCardsScreenshots(t *testing.T) {
	// 1. Merge conflict cards: rule-based vs malformed agent fallback vs connected agent.
	t.Run("merge", func(t *testing.T) {
		baseDoc, mineDoc, theirsDoc := openTestMergeDocs(t)
		ed, err := editor.New(mineDoc.Clone(), nil)
		if err != nil {
			t.Fatal(err)
		}
		ed.SetLanguage(editor.LanguageEnglish)
		ed.SetAppearance(editor.AppearanceDark)
		ed.WireDefaultAgentDrafters()
		cfg := editor.MergeConflictSessionConfig{
			ScenePath:   "scenes/level_01.scene.yaml",
			ProjectName: "dungeon-run",
			SceneName:   "level_01",
			Mine:        editor.MergeSideMeta{Branch: "feat/slime-patrol", Author: "you", Commit: "9f3c2d1"},
			Theirs:      editor.MergeSideMeta{Branch: "origin/main", Author: "mia", Commit: "7c21f0e", Message: "Thin out the lower floor for the lever"},
			BaseDoc:     baseDoc,
			MineDoc:     mineDoc,
			TheirsDoc:   theirsDoc,
		}
		if err := ed.OpenMergeConflictSession(cfg); err != nil {
			t.Fatal(err)
		}
		_ = ed.FocusMergeConflict("door")

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return editor.EditorView(cx, ed)
		}, nsgotest.Size(1440, 900))
		app.Screenshot("merge-suggested-by-rule")

		ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
			emit(editor.AgentEvent{Kind: editor.AgentEventMessage, Text: "Not valid JSON at all"})
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
			return nil
		})
		app.Post(func() {
			_ = ed.OpenMergeConflictSession(cfg)
			_ = ed.FocusMergeConflict("door")
		})
		app.Settle()
		app.Screenshot("merge-malformed-fallback")

		ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
			if strings.Contains(req.Prompt, `"objectId":"door"`) {
				emit(editor.AgentEvent{
					Kind: editor.AgentEventMessage,
					Text: `{"meta":"agent merged door","yaml":"id: door\nname: Door\nprefab: prefabs/door.prefab.yaml\nx: 580\ny: 260\ncomponents:\n  trigger:\n    kind: exit\nproperties:\n  open_sfx: audio/door_creak.ogg\n  locked_by: lever_01\n","reason":"Keeps Mia's lever lock and your door creak while placing the door at x 580.","deleted":false}`,
				})
			} else if strings.Contains(req.Prompt, `"objectId":"slime_02"`) {
				emit(editor.AgentEvent{
					Kind: editor.AgentEventMessage,
					Text: `{"meta":"deleted","yaml":"","reason":"Main removed slime_02 to clear the lever approach.","deleted":true}`,
				})
			} else {
				emit(editor.AgentEvent{
					Kind: editor.AgentEventMessage,
					Text: `{"meta":"higher z","yaml":"id: knight\nname: Knight\nx: 400\ny: 222\nz: 12\n","reason":"z 12 keeps the Knight in front of both targets.","deleted":false}`,
				})
			}
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
			return nil
		})
		app.Post(func() {
			_ = ed.OpenMergeConflictSession(cfg)
			_ = ed.FocusMergeConflict("door")
		})
		app.Settle()
		app.Screenshot("merge-agent-suggestion")
	})

	// 2. Changes commit card: Drafted from files vs malformed fallback note.
	t.Run("changes", func(t *testing.T) {
		repoDir := makeTestChangesRepo(t)
		ed, err := editor.New(editor.DefaultSceneDoc(), nil)
		if err != nil {
			t.Fatal(err)
		}
		fixedNow := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
		ed.Now = func() time.Time { return fixedNow }
		ed.SetLanguage(editor.LanguageEnglish)
		ed.SetAppearance(editor.AppearanceDark)
		ed.WireDefaultAgentDrafters()
		if err := ed.OpenProject(filepath.Join(repoDir, "game.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenChangesPanel(); err != nil {
			t.Fatal(err)
		}
		ed.SetChangesContext(3, "10 s, 0 falls, 3 of 3 coins reachable", 2)
		_ = ed.RedraftCommitMessage()

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return editor.EditorView(cx, ed)
		}, nsgotest.Size(1440, 900))
		app.Screenshot("changes-drafted-from-files")

		ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
			emit(editor.AgentEvent{Kind: editor.AgentEventMessage, Text: "Here is a great commit message!"})
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
			return nil
		})
		app.Post(func() { _ = ed.RedraftCommitMessage() })
		app.Settle()
		app.Screenshot("changes-malformed-fallback")
	})

	// 3. Automations draft card: Suggested by rule vs malformed fallback vs Drafted by agent.
	t.Run("automations", func(t *testing.T) {
		dir := writeAutomationsProjectFixture(t)
		ed, err := editor.New(nil, testResolver())
		if err != nil {
			t.Fatal(err)
		}
		ed.Now = func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }
		ed.SetLanguage(editor.LanguageEnglish)
		ed.SetAppearance(editor.AppearanceDark)
		ed.WireDefaultAgentDrafters()
		if err := ed.OpenProject(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := ed.DraftAutomationFromWords("Before iOS export, check frame time on a phone profile"); err != nil {
			t.Fatal(err)
		}

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return editor.EditorView(cx, ed)
		}, nsgotest.Size(1440, 900))
		app.Post(func() { ed.OpenSettingsPage(editor.SettingsPageAutomations) })
		app.Settle()
		app.Screenshot("automations-suggested-by-rule")

		ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
			emit(editor.AgentEvent{Kind: editor.AgentEventMessage, Text: `{"id":"bad","trigger":{"event":"nope"},"instruction":"x"}`})
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
			return nil
		})
		app.Post(func() { _, _ = ed.DraftAutomationFromWords("Before iOS export, check frame time on a phone profile") })
		app.Settle()
		app.Screenshot("automations-malformed-fallback")

		ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
			emit(editor.AgentEvent{
				Kind: editor.AgentEventMessage,
				Text: `{"id":"ios-frame-budget","name":"Before iOS export","enabled":true,"trigger":{"event":"before_export","platform":"ios"},"instruction":"runs a 60 fps mobile profile check and flags memory spikes"}`,
			})
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
			return nil
		})
		app.Post(func() { _, _ = ed.DraftAutomationFromWords("Before iOS export, check frame time on a phone profile") })
		app.Settle()
		app.Screenshot("automations-drafted-by-agent")
	})
}
