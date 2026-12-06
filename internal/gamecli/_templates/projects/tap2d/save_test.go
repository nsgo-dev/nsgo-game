package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	bestPrimaryKey = bestPrefix + ".slot." + bestKey
	bestBackupKey  = bestPrefix + ".bak." + bestKey
	newerBest      = `{"version":2,"data":{"best":17}}`
	olderBest      = `{"version":1,"data":{"best":1}}`
)

func TestUnreadableBestStaysIntactAfterScoring(t *testing.T) {
	for _, tc := range []struct {
		name, primary, backup, locale, title, message string
	}{
		{
			name: "newer", primary: newerBest, backup: olderBest, locale: "en",
			title: "This save needs a newer version", message: "Update the game to keep saving. Scores from this session will not be saved.",
		},
		{
			name: "damaged", primary: `{"version":1,`, backup: "damaged backup", locale: "zh-CN",
			title: "最高分存档已损坏", message: "已保留原有存档。本次游玩获得的成绩不会保存。",
		},
		{
			name: "negative score", primary: `{"version":1,"data":{"best":-1}}`, backup: "damaged backup", locale: "en",
			title: "Your best-score save is damaged", message: "Your existing save was kept. Scores from this session will not be saved.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := startTapApp(t, nsgotest.Environment(core.Environment{Locale: tc.locale}),
				nsgotest.Storage(map[string]string{bestPrimaryKey: tc.primary, bestBackupKey: tc.backup}))
			app.Find("text:Best: 0")
			app.Find("text:" + tc.title)
			app.Find("text:" + tc.message)
			if app.Exists("save-diagnostics") || app.Exists("save-retry") {
				t.Fatal("expected collapsed details and no write retry for an unreadable save")
			}
			app.Press("save-details-toggle")
			payload := app.Find("save-diagnostics").Text
			if !strings.Contains(payload, bestKey+":") || !strings.Contains(payload, bestPrimaryKey) || !strings.Contains(payload, Project.AppVersion) {
				t.Fatalf("unexpected diagnostics %q", payload)
			}
			app.Press("save-details-copy")
			if app.Clipboard != payload {
				t.Fatalf("copied diagnostics = %q, want %q", app.Clipboard, payload)
			}
			app.Press("save-details-toggle")
			app.Press("game-canvas")
			app.Find("text:Score: 1")
			app.Find("text:Best: 1")
			app.Find("text:" + tc.title)
			for key, want := range map[string]string{bestPrimaryKey: tc.primary, bestBackupKey: tc.backup} {
				if got, _ := app.Storage().GetItem(key); got != want {
					t.Errorf("%s = %q, want original %q", key, got, want)
				}
			}
		})
	}
}

func TestNegativeBestCanRecoverFromBackup(t *testing.T) {
	app := startTapApp(t, nsgotest.Storage(map[string]string{
		bestPrimaryKey: `{"version":1,"data":{"best":-1}}`, bestBackupKey: olderBest,
	}))
	app.Find("text:Best: 1")
	if app.Exists("save-notice") {
		t.Fatal("a usable backup should allow saving")
	}
	app.Press("game-canvas")
	app.Press("game-canvas")
	app.Find("text:Best: 2")
	if got, _ := app.Storage().GetItem(bestPrimaryKey); got != `{"version":1,"data":{"best":2}}` {
		t.Fatalf("progress after recovery = %q, want best score 2", got)
	}
}

func TestKeyboardCanOpenAndCopySaveDetailsWithoutScoring(t *testing.T) {
	app := startTapApp(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS}),
		nsgotest.Storage(map[string]string{bestPrimaryKey: newerBest}))
	app.Key("tab")
	if !app.Find("save-details-toggle").Focused {
		t.Fatal("Tab did not focus Save details")
	}
	app.Key("enter")
	app.Advance(time.Second / 30)
	payload := app.Find("save-diagnostics").Text
	app.Find("text:Score: 0")
	app.Key("tab")
	if !app.Find("save-details-copy").Focused {
		t.Fatal("Tab did not focus Copy details")
	}
	app.Key("space")
	app.Advance(time.Second / 30)
	app.Find("text:Score: 0")
	if app.Clipboard != payload {
		t.Fatalf("copied diagnostics = %q, want %q", app.Clipboard, payload)
	}
}

func TestStorageFullKeepsSavedBestUntilRetry(t *testing.T) {
	app := startTapApp(t, nsgotest.Storage(map[string]string{bestPrimaryKey: olderBest}),
		nsgotest.Environment(core.Environment{Locale: "en"}))
	st := app.Storage()
	const filler = "test-fill-storage"
	remaining := core.StorageQuota - len(filler)
	for _, key := range st.Keys() {
		value, _ := st.GetItem(key)
		remaining -= len(key) + len(value)
	}
	if err := st.SetItem(filler, strings.Repeat("x", remaining)); err != nil {
		t.Fatal(err)
	}

	app.Press("game-canvas")
	app.Press("game-canvas")
	app.Find("text:Storage is full")
	app.Find("text:Free up space for this game, then try saving again.")
	app.Press("game-canvas")
	app.Find("text:Best: 3")
	app.Press("save-retry")
	app.Find("text:Storage is full")
	if got, _ := st.GetItem(bestPrimaryKey); got != olderBest {
		t.Fatalf("best score after failed write = %q, want %q", got, olderBest)
	}
	st.RemoveItem(filler)
	app.Press("save-retry")
	if app.Exists("save-notice") {
		t.Fatal("save notice remained after a successful retry")
	}
	if got, _ := st.GetItem(bestPrimaryKey); got != `{"version":1,"data":{"best":3}}` {
		t.Fatalf("retried save = %q, want best score 3", got)
	}
}

func TestNewerBestNoticeScreenshots(t *testing.T) {
	app := startTapApp(t, nsgotest.Size(390, 700), nsgotest.Storage(map[string]string{bestPrimaryKey: newerBest}),
		nsgotest.Environment(core.Environment{Locale: "en"}))
	app.Screenshot("tap2d-save-newer-after")
	app.Press("save-details-toggle")
	app.Screenshot("tap2d-save-newer-details")
}

func TestStorageFullNoticeScreenshot(t *testing.T) {
	configureTapResources(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.ProvideStorage("best-notice", 1)
		return Root(cx)
	}, nsgotest.Size(390, 700), nsgotest.Environment(core.Environment{Locale: "en"}))
	app.WaitFor("game-canvas", 5*time.Second)
	app.Key("enter")
	app.Advance(2 * step)
	app.Press("game-canvas")
	app.Find("text:Storage is full")
	app.Screenshot("tap2d-save-storage-full")
}
