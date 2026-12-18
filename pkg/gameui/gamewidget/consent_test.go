package gamewidget_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	// Link NSGo's native test host so `-target macos -run TestConsentScreenScreenshots ./pkg/gameui/gamewidget` renders and saves real screenshots.
	_ "github.com/nsgo-dev/nsgo"
)

func TestConsentScreenPerPurposeSaveAndPolicyBump(t *testing.T) {
	fixed := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	var consent *liveops.Consent
	var screen *gamewidget.ConsentScreen
	completed := 0

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		consent = liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Storage: cx.Storage(),
			Policy:  "2026-11",
			Regime:  liveops.OptIn,
			Now:     func() time.Time { return fixed },
		})
		screen = gamewidget.NewConsentScreen(gamewidget.ConsentScreenConfig{
			Consent:    consent,
			OnComplete: func() { completed++ },
		})
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{screen.View(cx)},
		}
	})

	app.Find("id:consent-screen")
	app.Find("id:consent-purpose-analytics")
	app.Find("id:consent-purpose-crash")
	app.Find("id:consent-purpose-personalization")
	app.Find("id:consent-purpose-marketing")

	// Allow crash diagnostics only, leaving analytics/personalization/marketing denied.
	app.Press("id:consent-purpose-crash")
	if !screen.Draft(liveops.CrashPurpose) || screen.Draft(liveops.AnalyticsPurpose) {
		t.Fatalf("unexpected draft state: crash=%v analytics=%v", screen.Draft(liveops.CrashPurpose), screen.Draft(liveops.AnalyticsPurpose))
	}
	app.Press("id:consent-save")

	if completed != 1 {
		t.Fatalf("OnComplete calls=%d, want 1", completed)
	}
	if app.Exists("id:consent-screen") {
		t.Fatal("consent screen still mounted after Save")
	}
	if !consent.Allowed(liveops.CrashPurpose) || consent.Allowed(liveops.AnalyticsPurpose) || consent.Allowed(liveops.MarketingPurpose) {
		t.Fatalf("saved choices mismatch: crash=%v analytics=%v marketing=%v",
			consent.Allowed(liveops.CrashPurpose), consent.Allowed(liveops.AnalyticsPurpose), consent.Allowed(liveops.MarketingPurpose))
	}
	rec, ok := consent.Record(liveops.CrashPurpose)
	if !ok || rec.Source != liveops.ConsentSourcePrompt || rec.Policy != "2026-11" {
		t.Fatalf("unexpected crash record: ok=%v rec=%+v", ok, rec)
	}

	// Reopening and choosing AcceptAll grants all purposes.
	app.Post(func() { screen.Open() })
	app.Settle()
	app.Find("id:consent-screen")
	app.Press("id:consent-accept-all")
	if !consent.Allowed(liveops.AnalyticsPurpose) || !consent.Allowed(liveops.MarketingPurpose) {
		t.Fatal("AcceptAll did not grant all purposes")
	}

	// Reopening and choosing RejectAll denies all purposes.
	app.Post(func() { screen.Open() })
	app.Settle()
	app.Press("id:consent-reject-all")
	if consent.Allowed(liveops.CrashPurpose) || consent.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("RejectAll did not deny all purposes")
	}
}

func TestConsentScreenLocalizedViaL10nAndCustomPurposes(t *testing.T) {
	cat := l10n.NewCatalog("en")
	cat.Set("zh", gamewidget.ConsentKeyTitle, "隐私偏好设置")
	cat.Set("zh", gamewidget.ConsentKeyAcceptAll, "全部同意")
	cat.Set("zh", gamewidget.ConsentKeyRejectAll, "全部拒绝")
	cat.Set("zh", gamewidget.ConsentKeySave, "保存选择")
	cat.Set("zh", gamewidget.ConsentKeyPolicy, "隐私政策 {version}")
	cat.Set("zh", "custom.telemetry.title", "帧率遥测")
	cat.Set("zh", "custom.telemetry.desc", "收集性能指标以优化流畅度。")

	customPurpose := liveops.Purpose("telemetry")
	consent := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Policy: "v3",
		Regime: liveops.OptIn,
		Purposes: []liveops.PurposeSpec{
			{
				Purpose:        customPurpose,
				TitleKey:       "custom.telemetry.title",
				DescriptionKey: "custom.telemetry.desc",
				Title:          "Telemetry",
				Description:    "Frame timing metrics.",
			},
		},
	})
	screen := gamewidget.NewConsentScreen(gamewidget.ConsentScreenConfig{
		Consent: consent,
		Catalog: cat,
		Locale:  "zh",
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{screen.View(cx)},
		}
	})

	title := app.Find("id:consent-screen-title")
	if title.Text != "隐私偏好设置" {
		t.Fatalf("localized title=%q, want 隐私偏好设置", title.Text)
	}
	policy := app.Find("id:consent-screen-policy")
	if policy.Text != "隐私政策 v3" {
		t.Fatalf("localized policy=%q, want 隐私政策 v3", policy.Text)
	}
	app.Find("id:consent-purpose-telemetry")
	if app.Exists("id:consent-purpose-marketing") {
		t.Fatal("undeclared purpose rendered in custom purpose screen")
	}
}

func TestConsentSettingsSectionDisplaysRecordsAndUpdatesConsent(t *testing.T) {
	fixed := time.Date(2026, 11, 30, 14, 25, 0, 0, time.UTC)
	var consent *liveops.Consent
	var section *gamewidget.ConsentSettingsSection
	var changed []liveops.Purpose

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		consent = liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Storage: cx.Storage(),
			Policy:  "v1",
			Regime:  liveops.OptIn,
			Now:     func() time.Time { return fixed },
		})
		_ = consent.Set(liveops.CrashPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt)
		section = gamewidget.NewConsentSettingsSection(gamewidget.ConsentSettingsConfig{
			Consent: consent,
			OnChange: func(p liveops.Purpose, _ liveops.ConsentChoice) {
				changed = append(changed, p)
			},
		})
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{section.View(cx)},
		}
	})

	app.Find("id:consent-settings-section")
	crashRec := app.Find("id:consent-settings-record-crash")
	if !strings.Contains(crashRec.Text, "2026-11-30 14:25 UTC") || !strings.Contains(crashRec.Text, "v1") || !strings.Contains(crashRec.Text, "prompt") {
		t.Fatalf("unexpected crash record summary: %q", crashRec.Text)
	}
	analyticsRec := app.Find("id:consent-settings-record-analytics")
	if analyticsRec.Text != "Not yet chosen" {
		t.Fatalf("unexpected analytics initial summary: %q", analyticsRec.Text)
	}

	// Toggle analytics on from Settings -> records ConsentSourceSettings.
	app.Press("id:consent-settings-analytics")
	if !consent.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("settings toggle did not grant analytics")
	}
	if len(changed) != 1 || changed[0] != liveops.AnalyticsPurpose {
		t.Fatalf("changed=%v, want [analytics]", changed)
	}
	analyticsRecAfter := app.Find("id:consent-settings-record-analytics")
	if !strings.Contains(analyticsRecAfter.Text, "settings") {
		t.Fatalf("analytics record summary did not update to settings: %q", analyticsRecAfter.Text)
	}

	// Canvas Widgets() helper builds one Toggle per declared purpose.
	vbox := section.Widgets()
	if len(vbox.Children) != 1+len(consent.Purposes()) {
		t.Fatalf("canvas widget count=%d, want %d", len(vbox.Children), 1+len(consent.Purposes()))
	}
	firstToggle, ok := vbox.Children[1].(*gamewidget.Toggle)
	if !ok || !firstToggle.Checked {
		t.Fatalf("analytics canvas toggle = %T checked=%v, want checked *Toggle", vbox.Children[1], firstToggle.Checked)
	}
	firstToggle.OnChange(false)
	if consent.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("canvas toggle OnChange(false) did not revoke analytics")
	}

	// Failed storage save snaps canvas toggle back to fail-closed state.
	failStore := &failingConsentStorage{err: errors.New("disk full")}
	failConsent := liveops.NewConsent(failStore, "", "v1", liveops.OptIn)
	failSection := gamewidget.NewConsentSettingsSection(gamewidget.ConsentSettingsConfig{Consent: failConsent})
	failBox := failSection.Widgets()
	failToggle := failBox.Children[1].(*gamewidget.Toggle)
	failToggle.Checked = true
	failToggle.OnChange(true)
	if failToggle.Checked || failConsent.Allowed(liveops.AnalyticsPurpose) {
		t.Fatalf("failed save left canvas toggle checked=%v allowed=%v", failToggle.Checked, failConsent.Allowed(liveops.AnalyticsPurpose))
	}
}

type failingConsentStorage struct{ err error }

func (f *failingConsentStorage) Get(string) (string, bool) { return "", false }
func (f *failingConsentStorage) Set(string, string) error  { return f.err }

func TestConsentScreenScreenshots(t *testing.T) {
	fixed := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	var consent *liveops.Consent
	var screen *gamewidget.ConsentScreen
	var section *gamewidget.ConsentSettingsSection

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		consent = liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Storage: cx.Storage(),
			Policy:  "2026-11",
			Regime:  liveops.OptIn,
			Now:     func() time.Time { return fixed },
		})
		screen = gamewidget.NewConsentScreen(gamewidget.ConsentScreenConfig{
			Consent: consent,
		})
		section = gamewidget.NewConsentSettingsSection(gamewidget.ConsentSettingsConfig{
			Consent: consent,
		})
		return core.View{
			Style: core.Style{
				Width: core.Pct(100), Height: core.Pct(100),
				Background: core.RGB(0x0b1220), Padding: core.All(24),
				JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{Width: core.Pt(560), MaxWidth: core.Pct(95)},
					Children: []core.Node{section.View(cx)},
				},
				screen.View(cx),
			},
		}
	}, nsgotest.Size(800, 600), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true}))

	// Before: first-launch consent screen with all opt-in purposes off.
	app.Find("id:consent-screen")
	app.Screenshot("consent-screen-before")

	// Select crash diagnostics and analytics, then capture active selection.
	app.Press("id:consent-purpose-crash")
	app.Settle()
	app.Screenshot("consent-screen-selected")

	// After: save choices; consent prompt dismisses and settings section displays persisted record.
	app.Press("id:consent-save")
	app.Settle()
	if app.Exists("id:consent-screen") {
		t.Fatal("consent screen did not dismiss after Save")
	}
	app.Screenshot("consent-screen-after-settings")
}
