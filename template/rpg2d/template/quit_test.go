package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestQuitQuestionsOnlyUnsavedProgress(t *testing.T) {
	var game *app
	test := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		game, err = start(cx)
		if err != nil {
			t.Fatal(err)
		}
		game.g.startNewGame()
		return game.node()
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	test.Post(func() { game.g.saveTo("slot1") })
	test.Settle()
	test.RequestQuit(false)
	test.Settle()
	if test.Quits != 1 || test.Exists("id:quit-confirmation") {
		t.Fatalf("after a manual save: quits=%d unsaved=%t\n%s", test.Quits, game.g.unsavedProgress(), test.Dump())
	}
	test.Post(func() { game.g.hp-- })
	test.Settle()
	test.RequestQuit(false)
	test.Find("id:quit-confirmation-save")
	steps := game.steps
	test.Advance(time.Second)
	if game.steps != steps {
		t.Fatal("the simulation advanced during the quit question")
	}
	test.Key("Escape")
	test.WaitForGone("id:quit-confirmation", time.Second)
	if test.Quits != 1 || !game.g.unsavedProgress() {
		t.Fatal("Cancel quit or discarded the changed progress")
	}
	test.RequestQuit(false)
	test.Press("id:quit-confirmation-save")
	test.Settle()
	if test.Quits != 2 || game.g.unsavedProgress() {
		t.Fatal("Save and quit did not write and approve the quit request")
	}
	test.Post(func() {
		var manual, checkpoint saveFile
		if err := game.g.store.Load("slot1", &manual); err != nil {
			t.Error(err)
		}
		if err := game.g.store.Load(autosaveSlot, &checkpoint); err != nil {
			t.Error(err)
		}
		if manual.HP != checkpoint.HP+1 || checkpoint.HP != game.g.hp {
			t.Errorf("manual HP %d, checkpoint HP %d, current HP %d", manual.HP, checkpoint.HP, game.g.hp)
		}
	})
	test.Settle()
}

func TestCheckpointPreservesANewerSave(t *testing.T) {
	game := newTestGame(t)
	dir := t.TempDir()
	newer := save.NewFileStore(dir, save.WithVersion(saveVersion+1))
	want := game.snapshot()
	if err := newer.Save(autosaveSlot, want); err != nil {
		t.Fatal(err)
	}
	game.store = save.NewFileStore(dir, save.WithVersion(saveVersion))
	game.hp--
	if err := game.saveCheckpoint(); !errors.Is(err, save.ErrFutureVersion) {
		t.Fatalf("save checkpoint error = %v, want a future-version error", err)
	}
	var got saveFile
	if err := newer.Load(autosaveSlot, &got); err != nil || got.HP != want.HP {
		t.Fatalf("stored checkpoint HP = %d, want %d, load error = %v", got.HP, want.HP, err)
	}
}

func TestCheckpointPreservesUnreadableSave(t *testing.T) {
	game := newTestGame(t)
	dir := t.TempDir()
	path := filepath.Join(dir, autosaveSlot+".json")
	const raw = "{broken"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	game.store = save.NewFileStore(dir, save.WithVersion(saveVersion))
	if err := game.saveCheckpoint(); !errors.Is(err, save.ErrCorrupt) {
		t.Fatalf("save checkpoint error = %v, want corrupt error", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != raw {
		t.Fatalf("stored checkpoint = %q, want original corrupt bytes", got)
	}
}

func TestManualSavePreservesUnreadableAndNewerSlots(t *testing.T) {
	tests := map[string]struct {
		prepare func(*testing.T, string, saveFile)
		check   func(*testing.T, *save.Store)
		notice  noticeKind
	}{
		"corrupt": {
			notice: noticeDamaged,
			prepare: func(t *testing.T, dir string, _ saveFile) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "slot1.json"), []byte("{broken"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, store *save.Store) {
				t.Helper()
				var got saveFile
				if err := store.Load("slot1", &got); err == nil {
					t.Fatal("corrupt slot became readable after rejected save")
				}
			},
		},
		"newer": {
			notice: noticeNewer,
			prepare: func(t *testing.T, dir string, want saveFile) {
				t.Helper()
				if err := save.NewFileStore(dir, save.WithVersion(saveVersion+1)).Save("slot1", want); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, store *save.Store) {
				t.Helper()
				var got saveFile
				if err := store.Load("slot1", &got); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			game := newTestGame(t)
			dir := t.TempDir()
			want := game.snapshot()
			tc.prepare(t, dir, want)
			game.store = save.NewFileStore(dir, save.WithVersion(saveVersion))
			game.saveTo("slot1")
			if game.notice.kind != tc.notice || game.notice.slot != "slot1" {
				t.Fatalf("save notice = %+v, want %q for slot1", game.notice, tc.notice)
			}
			tc.check(t, save.NewFileStore(dir, save.WithVersion(saveVersion+1)))
		})
	}
}

func TestBackgroundLeavesARecoverableCheckpoint(t *testing.T) {
	var game *app
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Lifecycle: core.LifecycleActive}
	test := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		game, err = start(cx)
		if err != nil {
			t.Fatal(err)
		}
		game.g.startNewGame()
		return game.node()
	}, nsgotest.Environment(env))
	env.Lifecycle = core.LifecycleBackground
	test.SetEnvironment(env)
	env.Lifecycle = core.LifecycleActive
	test.SetEnvironment(env)
	test.Post(func() {
		game.g.showMenu(modeTitle, pageTitle)
		game.g.showPage(pageLoad)
	})
	test.Advance(250 * time.Millisecond)
	test.Press("id:menu-autosave")
	if game.g.mode != modeField || game.g.unsavedProgress() {
		t.Fatal("loading the background checkpoint did not restore clean progress")
	}
}
