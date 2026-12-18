package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	slot1Key       = saveKeyPrefix + ".slot.slot1"
	slot1BackupKey = saveKeyPrefix + ".bak.slot1"
	storageFiller  = "test-fill-storage"
)

// startNoticeApp starts the game through the app in a new playthrough, with storage holding entries.
func startNoticeApp(t *testing.T, locale string, entries map[string]string) *player {
	t.Helper()
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} },
		nsgotest.Storage(entries), nsgotest.Size(960, 540), nsgotest.Environment(core.Environment{Locale: locale}))
	p.do(p.g.startNewGame)
	return p
}

// fillStorage leaves no room in storage for another byte.
func fillStorage(t *testing.T, storage core.Storage) {
	t.Helper()
	remaining := core.StorageQuota - len(storageFiller)
	for _, key := range storage.Keys() {
		value, _ := storage.GetItem(key)
		remaining -= len(key) + len(value)
	}
	if err := storage.SetItem(storageFiller, strings.Repeat("x", remaining)); err != nil {
		t.Fatal(err)
	}
}

// do runs fn on the app's thread and lets the game take two steps, so the frame after fn draws what it changed.
func (p *player) do(fn func()) {
	p.t.Helper()
	p.app.Post(fn)
	p.app.Settle()
	p.steps(2)
}

func TestStorageFullNoticeExplainsAndClearsOnTheNextSave(t *testing.T) {
	p := startNoticeApp(t, "en", nil)
	storage := p.app.Storage()
	fillStorage(t, storage)
	p.do(func() { p.g.saveTo("slot1") })
	if got := p.app.Find("id:notice-title").Text; got != "Storage is full" {
		t.Fatalf("title = %q", got)
	}
	p.app.Find("text:Free up space for this game, then save again.")
	if p.app.Exists("id:notice-details") {
		t.Fatal("the details showed before the player asked for them")
	}
	if title := p.app.Find("id:notice-title").Text; strings.Contains(title, "save:") {
		t.Fatalf("the headline shows the raw error: %q", title)
	}
	p.app.Press("id:notice-details-toggle")
	details := p.app.Find("id:notice-details").Text
	for _, want := range []string{"Version " + Project.AppVersion, "slot1", "storage full"} {
		if !strings.Contains(details, want) {
			t.Fatalf("details %q lack %q", details, want)
		}
	}
	p.app.Press("id:notice-copy")
	if p.app.Clipboard != details {
		t.Fatalf("copied %q, want the details %q", p.app.Clipboard, details)
	}
	p.app.Screenshot("rpg2d-save-storage-full")
	if _, ok := storage.GetItem(slot1Key); ok {
		t.Fatal("a failed save left a slot behind")
	}

	storage.RemoveItem(storageFiller)
	p.do(func() { p.g.saveTo("slot1") })
	if p.app.Exists("id:save-notice") {
		t.Fatal("the notice stayed after a save that worked")
	}
	if _, ok := storage.GetItem(slot1Key); !ok {
		t.Fatal("the second save wrote nothing")
	}
}

func TestLoadingFromABackupSaysSomeProgressMayBeMissing(t *testing.T) {
	p := startNoticeApp(t, "en", nil)
	p.do(func() {
		p.g.saveTo("slot1")
		p.g.hp--
		p.g.saveTo("slot1")
	})
	backup, _ := p.app.Storage().GetItem(slot1BackupKey)
	if backup == "" {
		t.Fatal("the second save kept no backup")
	}
	if err := p.app.Storage().SetItem(slot1Key, "{broken"); err != nil {
		t.Fatal(err)
	}
	p.do(func() {
		p.g.startNewGame()
		p.g.loadFrom("slot1")
	})
	if p.g.mode != modeField {
		t.Fatalf("mode = %v after loading the backup, want the field", p.g.mode)
	}
	p.app.Find("text:Slot 1 was restored from a backup")
	p.app.Find("text:The latest copy was damaged, so some recent progress may be missing.")
	p.app.Screenshot("rpg2d-save-restored-from-backup")
	p.app.Press("id:notice-dismiss")
	p.steps(2)
	if p.app.Exists("id:save-notice") || p.g.notice != (saveNotice{}) {
		t.Fatal("OK did not dismiss the notice")
	}
}

func TestDamagedAndNewerSlotsAreKeptAndExplained(t *testing.T) {
	for _, tc := range []struct {
		name, locale, stored, title, help string
		kind                              noticeKind
	}{
		{"damaged", "en", "{broken", "Slot 1 is damaged", "It was kept unchanged. Use another slot to keep playing.", noticeDamaged},
		{"newer", "en", `{"version":99,"data":{}}`, "Slot 1 needs a newer version", "Update the game to use this save. It was kept unchanged, and the other slots still work.", noticeNewer},
		{"newer in Chinese", "zh-CN", `{"version":99,"data":{}}`, "存档槽 1需要更新的游戏版本", "请更新游戏以使用此存档。原存档保持不变，其他存档槽仍可使用。", noticeNewer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := startNoticeApp(t, tc.locale, map[string]string{slot1Key: tc.stored})
			p.do(func() { p.g.loadFrom("slot1") })
			p.app.Find("text:" + tc.title)
			p.app.Find("text:" + tc.help)
			p.do(func() {
				p.g.notify(saveNotice{})
				p.g.saveTo("slot1")
			})
			if p.g.notice.kind != tc.kind {
				t.Fatalf("saving over the slot gave notice %q, want %q", p.g.notice.kind, tc.kind)
			}
			p.app.Find("text:" + tc.title)
			if got, _ := p.app.Storage().GetItem(slot1Key); got != tc.stored {
				t.Fatalf("the slot holds %q, want it kept as %q", got, tc.stored)
			}
			if tc.kind == noticeNewer && tc.locale == "en" {
				p.app.Screenshot("rpg2d-save-newer-version")
			}
		})
	}
}

func TestStartupErrorScreenExplainsAndRetries(t *testing.T) {
	attempts := 0
	var started *app
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return startOrExplain(cx, func(cx *core.Scope) (*app, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New(`data/world.yaml: line 3: field "mapz" not found in type main.World`)
			}
			a, err := start(cx)
			started = a
			return a, err
		})
	}, nsgotest.Size(960, 540), nsgotest.Environment(core.Environment{Locale: "en"}))
	if got := app.Find("id:startup-error-title").Text; got != "The game's data could not be loaded" {
		t.Fatalf("title = %q", got)
	}
	if got := app.Find("id:startup-error-version").Text; !strings.Contains(got, Project.AppVersion) {
		t.Fatalf("version line = %q, want the game's version", got)
	}
	// Tests run as a development build, which opens the details at once.
	details := app.Find("id:notice-details").Text
	if !strings.Contains(details, "mapz") || !strings.Contains(details, "Version ") {
		t.Fatalf("details = %q, want the version and the error", details)
	}
	app.Press("id:notice-copy")
	if app.Clipboard != details {
		t.Fatalf("copied %q, want %q", app.Clipboard, details)
	}
	app.Screenshot("rpg2d-startup-error")
	app.Press("id:startup-error-retry")
	app.Settle()
	if attempts != 2 || started == nil || app.Exists("id:startup-error") {
		t.Fatalf("Retry did not start the game: %d attempts", attempts)
	}
	app.Find("id:stage")
}

func TestSaveAndQuitThatFailsShowsTheNotice(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} },
		nsgotest.Storage(nil), nsgotest.Size(960, 540),
		nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	p.do(p.g.startNewGame)
	fillStorage(t, p.app.Storage())
	p.app.RequestQuit(false)
	p.app.Press("id:quit-confirmation-save")
	p.app.Settle()
	p.app.Find("id:quit-confirmation-save-error")
	if p.app.Quits != 0 || p.g.notice.kind != noticeFull || p.g.notice.slot != autosaveSlot {
		t.Fatalf("after a failed Save and quit: quits=%d notice=%+v", p.app.Quits, p.g.notice)
	}
	p.app.Key("Escape")
	p.app.WaitForGone("id:quit-confirmation", time.Second)
	if got := p.app.Find("id:notice-title").Text; got != "Storage is full" {
		t.Fatalf("title = %q after closing the quit question", got)
	}
}

func TestFailureNoticeClassifiesTheSavePackagesErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		saving bool
		want   noticeKind
	}{
		{errors.New("disk on fire"), true, noticeSaveFailed},
		{errors.New("disk on fire"), false, noticeLoadFailed},
	} {
		if got := failureNotice("slot2", tc.saving, tc.err); got.kind != tc.want || got.slot != "slot2" || got.detail != tc.err.Error() {
			t.Errorf("failureNotice(%v, saving %v) = %+v, want kind %q", tc.err, tc.saving, got, tc.want)
		}
	}
	text := func(key string, args ...l10n.Arg) string { return noticeStrings.T("en", key, args...) }
	if got := slotLabel(text, autosaveSlot); got != "Autosave" {
		t.Errorf("autosave label = %q", got)
	}
	if got := slotLabel(text, "slot3"); got != "Slot 3" {
		t.Errorf("slot3 label = %q", got)
	}
}
