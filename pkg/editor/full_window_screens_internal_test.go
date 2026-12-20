package editor

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// #4197: every full-window screen hides the scene, so scene-editing commands and their shortcuts must not reach the object selected behind it.
func TestFullWindowScreensDisableSceneEditing(t *testing.T) {
	screens := []struct {
		name string
		set  func(e *Editor, open bool)
	}{
		{"start", func(e *Editor, open bool) {
			e.startScreen.mu.Lock()
			e.startScreen.open = open
			e.startScreen.mu.Unlock()
		}},
		{"first run", func(e *Editor, open bool) {
			e.firstRun.mu.Lock()
			e.firstRun.stage = FirstRunStageNone
			if open {
				e.firstRun.stage = FirstRunStagePlan
			}
			e.firstRun.mu.Unlock()
		}},
		{"agent turn review", func(e *Editor, open bool) {
			e.review.open = open
			e.review.outcome = ReviewOutcomePending
		}},
		{"merge conflict", func(e *Editor, open bool) {
			e.merge.open = open
			e.merge.session = nil
			if open {
				e.merge.session = &MergeConflictSession{}
			}
		}},
		{"data table review", func(e *Editor, open bool) {
			e.tableReview = nil
			if open {
				e.tableReview = &dataTableReviewState{}
			}
		}},
		{"changes", func(e *Editor, open bool) {
			e.changes.open = open
			e.changes.session = nil
			if open {
				e.changes.session = &ChangesSession{}
			}
		}},
		{"code review", func(e *Editor, open bool) {
			e.codeReview.session = nil
			if open {
				e.codeReview.session = &CodeReviewSession{Open: true}
			}
		}},
		{"build and release", func(e *Editor, open bool) {
			e.buildRelease.mu.Lock()
			e.buildRelease.open = open
			e.buildRelease.mu.Unlock()
		}},
		{"references", func(e *Editor, open bool) { e.usages.open = open }},
		{"playtest report", func(e *Editor, open bool) { e.playtest.open = open }},
		{"asset generator", func(e *Editor, open bool) {
			e.assetGen.mu.Lock()
			e.assetGen.open = open
			e.assetGen.mu.Unlock()
		}},
		{"hud layout", func(e *Editor, open bool) { e.hud.open = open }},
		{"cutscene", func(e *Editor, open bool) {
			e.cutscene.doc = nil
			if open {
				e.cutscene.doc = &cutscene.Cutscene{}
			}
		}},
	}

	for _, sc := range screens {
		t.Run(sc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version:       sceneformat.CurrentVersion,
				Name:          "Level",
				VirtualWidth:  640,
				VirtualHeight: 360,
				Layers: []sceneformat.LayerDoc{{
					Name:    "Actors",
					Space:   sceneformat.SpaceWorld,
					Objects: []sceneformat.ObjectDoc{{ID: "slime_01", Name: "Slime"}},
				}},
			}
			ed, err := New(doc, nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			t.Cleanup(func() { _ = ed.Close() })
			ed.SelectObject("slime_01")

			enabled := func(id string) bool {
				t.Helper()
				cmd, ok := ed.Command(id)
				if !ok {
					t.Fatalf("command %q not registered", id)
				}
				return cmd.Enabled == nil || cmd.Enabled()
			}
			if !enabled(CmdDelete) || !enabled(CmdDuplicate) {
				t.Fatalf("Delete/Duplicate disabled before opening the screen")
			}

			sc.set(ed, true)
			if !ed.fullWindowScreenOpen() {
				t.Fatalf("fullWindowScreenOpen() = false with the %s screen open", sc.name)
			}
			for _, id := range []string{CmdDelete, CmdDuplicate, CmdCopy, CmdPaste} {
				if err := ed.ExecuteCommand(id); !errors.Is(err, ErrCommandDisabled) {
					t.Errorf("ExecuteCommand(%s) = %v, want ErrCommandDisabled", id, err)
				}
			}
			for _, key := range []string{"delete", "backspace"} {
				if ed.TriggerShortcut(key) {
					t.Errorf("TriggerShortcut(%q) ran a command behind the %s screen", key, sc.name)
				}
			}
			if o, _, _ := ed.FindObject("slime_01"); o == nil {
				t.Fatalf("slime_01 deleted behind the %s screen", sc.name)
			}

			if sc.name == "hud layout" {
				if err := ed.ExecuteCommand(CmdHUDLayout); err != nil || ed.HUDLayoutOpen() {
					t.Fatalf("CmdHUDLayout did not close HUD Layout: err=%v open=%v", err, ed.HUDLayoutOpen())
				}
			}
			sc.set(ed, false)
			if ed.fullWindowScreenOpen() {
				t.Fatalf("fullWindowScreenOpen() = true after closing the %s screen", sc.name)
			}
			if !enabled(CmdDelete) {
				t.Fatalf("Delete stays disabled after closing the %s screen", sc.name)
			}
		})
	}
}
