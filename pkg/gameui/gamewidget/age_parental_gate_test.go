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

	// Link NSGo's native test host so `-target macos -run TestAgeAndParentalGateScreenshots ./pkg/gameui` renders and saves real screenshots.
	_ "github.com/nsgo-dev/nsgo"
)

func TestAgeGateScreenNeutralBandsAndPersistence(t *testing.T) {
	fixed := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	var gate *liveops.AgeGate
	var screen *gamewidget.AgeGateScreen
	var completedBand liveops.AgeBand

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gate = liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
			Storage: cx.Storage(),
			Region:  "US",
			Now:     func() time.Time { return fixed },
		})
		screen = gamewidget.NewAgeGateScreen(gamewidget.AgeGateScreenConfig{
			Gate: gate,
			OnComplete: func(b liveops.AgeBand) {
				completedBand = b
			},
		})
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{screen.View(cx)},
		}
	})

	// Initial state must be completely neutral with no pre-selected band.
	app.Find("id:age-gate-screen")
	if _, ok := screen.Selected(); ok {
		t.Fatal("age gate screen must not pre-select any band")
	}
	// Confirming before selecting must refuse and show validation prompt.
	app.Press("id:age-gate-confirm")
	app.Find("id:age-gate-error")
	if !gate.ChildMode() || !app.Exists("id:age-gate-screen") {
		t.Fatal("age gate dismissed without a selection")
	}

	// Select Under 13 and confirm -> stores band, stays in child mode, dismisses screen.
	app.Press("id:age-gate-band-under13")
	if b, ok := screen.Selected(); !ok || b != liveops.Under13 {
		t.Fatalf("Selected() = (%q, %v), want (under13, true)", b, ok)
	}
	app.Press("id:age-gate-confirm")
	if app.Exists("id:age-gate-screen") {
		t.Fatal("age gate screen still mounted after submit")
	}
	if completedBand != liveops.Under13 || !gate.ChildMode() {
		t.Fatalf("after submit: band=%q childMode=%v, want under13/true", completedBand, gate.ChildMode())
	}

	// Reopening after persistence in a second run does not show the screen.
	saved, _ := app.Storage().GetItem(liveops.DefaultAgeGateKey)
	if !strings.Contains(saved, `"version":1`) || !strings.Contains(saved, `"band":"under13"`) {
		t.Fatalf("unexpected persisted record: %s", saved)
	}
	app2 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		g2 := liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
			Storage: cx.Storage(),
			Region:  "US",
			Now:     func() time.Time { return fixed },
		})
		s2 := gamewidget.NewAgeGateScreen(gamewidget.AgeGateScreenConfig{Gate: g2})
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{s2.View(cx)},
		}
	}, nsgotest.Storage(map[string]string{liveops.DefaultAgeGateKey: saved}))
	if app2.Exists("id:age-gate-screen") {
		t.Fatal("age gate screen should stay hidden after restart with persisted band")
	}
}

func TestAgeGateScreenBirthDateDiscardsDOB(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	var gate *liveops.AgeGate
	var screen *gamewidget.AgeGateScreen

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gate = liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
			Storage: cx.Storage(),
			Region:  "US",
			Now:     func() time.Time { return fixed },
		})
		screen = gamewidget.NewAgeGateScreen(gamewidget.AgeGateScreenConfig{
			Gate: gate,
			Mode: gamewidget.AgeGateModeBirthDate,
		})
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{screen.View(cx)},
		}
	})

	app.Find("id:age-gate-screen")
	app.Find("id:age-gate-year")
	app.Find("id:age-gate-month")
	app.Find("id:age-gate-day")

	// Empty submission fails closed.
	app.Press("id:age-gate-confirm")
	app.Find("id:age-gate-error")
	if !errors.Is(screen.Err(), liveops.ErrInvalidBirthDate) {
		t.Fatalf("Err() = %v, want ErrInvalidBirthDate", screen.Err())
	}

	// Impossible date fails closed.
	app.Post(func() { screen.SetBirthDateFields("2025", "2", "29") })
	app.Settle()
	app.Press("id:age-gate-confirm")
	app.Find("id:age-gate-error")

	// Valid birth date (2012-03-04 -> 14 years old on 2026-06-15 -> 13to15) persists only the band and never the DOB.
	app.Post(func() { screen.SetBirthDateFields("2012", "3", "4") })
	app.Settle()
	app.Press("id:age-gate-confirm")
	if app.Exists("id:age-gate-screen") {
		t.Fatal("age gate screen did not dismiss after valid birth date")
	}
	if b, ok := gate.Band(); !ok || b != liveops.Age13To15 {
		t.Fatalf("stored band = (%q, %v), want (13to15, true)", b, ok)
	}
	raw, _ := app.Storage().GetItem(liveops.DefaultAgeGateKey)
	if strings.Contains(raw, "2012") || strings.Contains(raw, "03-04") {
		t.Fatalf("birth date leaked into storage: %s", raw)
	}
}

func TestAgeGateScreenLocalizedViaL10n(t *testing.T) {
	cat := l10n.NewCatalog("en")
	cat.Set("zh", gamewidget.AgeGateKeyTitle, "选择您的年龄段")
	cat.Set("zh", gamewidget.AgeGateKeyUnder13, "13 岁以下")
	cat.Set("zh", gamewidget.AgeGateKeyConfirm, "继续")

	gate := liveops.NewAgeGate(nil, "")
	screen := gamewidget.NewAgeGateScreen(gamewidget.AgeGateScreenConfig{
		Gate:    gate,
		Catalog: cat,
		Locale:  "zh",
	})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{screen.View(cx)},
		}
	})
	if title := app.Find("id:age-gate-title"); title.Text != "选择您的年龄段" {
		t.Fatalf("localized title = %q, want 选择您的年龄段", title.Text)
	}
}

func TestParentalGateChallengeSolveWrongRotateAndMaxAttempts(t *testing.T) {
	seq := []gamewidget.ParentalChallenge{
		{Prompt: "Multiply 14 by 6, then add 5", Answer: "89"},
		{Prompt: "Multiply 17 by 4, then subtract 9", Answer: "59"},
		{Prompt: "Multiply 13 by 5, then add 8", Answer: "73"},
	}
	idx := 0
	pg := gamewidget.NewParentalGate(gamewidget.ParentalGateConfig{
		MaxAttempts: 2,
		Generator: func() gamewidget.ParentalChallenge {
			ch := seq[idx%len(seq)]
			idx++
			return ch
		},
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{pg.View(cx)},
		}
	})

	if app.Exists("id:parental-gate") {
		t.Fatal("parental gate should be hidden before Ask")
	}

	// Open challenge; re-entrant Ask fails closed immediately without clobbering active session.
	var results []bool
	app.Post(func() {
		pg.Ask(func(passed bool) { results = append(results, passed) })
		reentrant := true
		pg.Ask(func(passed bool) { reentrant = passed })
		if reentrant {
			t.Error("re-entrant Ask must fail closed with false")
		}
	})
	app.Settle()

	prompt := app.Find("id:parental-gate-prompt")
	if prompt.Text != seq[0].Prompt {
		t.Fatalf("prompt = %q, want %q", prompt.Text, seq[0].Prompt)
	}

	// Wrong answer via keypad rotates to a new challenge without leaking the answer.
	app.Press("id:parental-gate-key-1")
	app.Press("id:parental-gate-key-2")
	app.Press("id:parental-gate-submit")
	errNode := app.Find("id:parental-gate-error")
	if strings.Contains(errNode.Text, "89") {
		t.Fatalf("error message leaked expected answer: %q", errNode.Text)
	}
	if next := app.Find("id:parental-gate-prompt"); next.Text != seq[1].Prompt {
		t.Fatalf("challenge did not rotate after wrong answer: got %q want %q", next.Text, seq[1].Prompt)
	}

	// Correct answer ("59") via keypad passes and closes gate.
	app.Press("id:parental-gate-key-5")
	app.Press("id:parental-gate-key-9")
	app.Press("id:parental-gate-submit")
	if app.Exists("id:parental-gate") {
		t.Fatal("parental gate still open after passing")
	}
	if len(results) != 1 || !results[0] {
		t.Fatalf("results = %v, want [true]", results)
	}

	// Exhausting MaxAttempts (2 wrong answers, including empty input) closes gate with false.
	app.Post(func() {
		pg.Ask(func(passed bool) { results = append(results, passed) })
	})
	app.Settle()
	// Empty submission must count against MaxAttempts and never bypass the gate.
	app.Press("id:parental-gate-submit")
	app.Press("id:parental-gate-key-2")
	app.Press("id:parental-gate-submit")
	if app.Exists("id:parental-gate") {
		t.Fatal("parental gate still open after exhausting attempts")
	}
	if len(results) != 2 || results[1] {
		t.Fatalf("results = %v, want [true false]", results)
	}

	// Built-in generator produces valid arithmetic challenges and rotates on wrong answer.
	builtin := gamewidget.NewParentalGate(gamewidget.ParentalGateConfig{MaxAttempts: 3})
	builtin.Ask(func(bool) {})
	first := builtin.Challenge()
	if first.Prompt == "" || first.Answer == "" {
		t.Fatalf("built-in challenge empty: %+v", first)
	}
	builtin.SetAnswer("0")
	if builtin.Submit() {
		t.Fatal("zero should never solve built-in arithmetic challenge")
	}
	second := builtin.Challenge()
	if second.Prompt == "" || second.Prompt == first.Prompt {
		t.Fatalf("built-in challenge did not rotate: first=%q second=%q", first.Prompt, second.Prompt)
	}
	builtin.Cancel()

	// Cancel closes gate with false.
	app.Post(func() {
		pg.Ask(func(passed bool) { results = append(results, passed) })
	})
	app.Settle()
	app.Press("id:parental-gate-cancel")
	if app.Exists("id:parental-gate") || len(results) != 3 || results[2] {
		t.Fatalf("cancel failed: exists=%v results=%v", app.Exists("id:parental-gate"), results)
	}
}

func TestParentalGateEndToEndWithPurchasesAndOpenURL(t *testing.T) {
	var cx *core.Scope
	var ageGate *liveops.AgeGate
	var pg *gamewidget.ParentalGate
	var shop *liveops.Purchases
	var ledger liveops.Ledger
	credits := 0

	app := nsgotest.Start(t, func(s *core.Scope) core.Node {
		cx = s
		ageGate = liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
			Storage:        s.Storage(),
			ForceChildMode: true,
		})
		pg = gamewidget.NewParentalGate(gamewidget.ParentalGateConfig{
			Generator: func() gamewidget.ParentalChallenge {
				return gamewidget.ParentalChallenge{Prompt: "Multiply 12 by 4, then add 7", Answer: "55"}
			},
		})
		shop = liveops.NewPurchases(s, liveops.PurchasesOptions{
			Ledger:       &ledger,
			AgeGate:      ageGate,
			ParentalGate: pg.Ask,
			Credit:       func(tr core.Transaction) { credits += tr.Quantity },
			Save:         func() error { return nil },
		})
		return core.View{
			Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Children: []core.Node{pg.View(s)},
		}
	}, nsgotest.Environment(core.Environment{Purchases: true}))

	app.Products = []core.Product{{ID: "coins.100", Type: core.ProductConsumable, Title: "Coins", DisplayPrice: "$0.99"}}

	// Buy opens the gamewidget.ParentalGate; solving it completes the purchase.
	var buyRes liveops.BuyResult = -1
	var buyErr error
	app.Post(func() {
		shop.Buy("coins.100", 1, func(r liveops.BuyResult, err error) { buyRes, buyErr = r, err })
	})
	app.Settle()
	app.Find("id:parental-gate")
	app.Press("id:parental-gate-key-5")
	app.Press("id:parental-gate-key-5")
	app.Press("id:parental-gate-submit")
	if buyRes != liveops.Bought || buyErr != nil || credits != 1 {
		t.Fatalf("Buy via gamewidget.ParentalGate = (%v, %v) credits=%d, want (Bought, nil, 1)", buyRes, buyErr, credits)
	}

	// OpenURL opens the gamewidget.ParentalGate; solving it opens the external URL.
	opened := false
	app.Post(func() {
		liveops.OpenURL(cx, "https://nsgo.games/privacy", ageGate, pg.Ask, func(ok bool) { opened = ok })
	})
	app.Settle()
	app.Find("id:parental-gate")
	app.Press("id:parental-gate-key-5")
	app.Press("id:parental-gate-key-5")
	app.Press("id:parental-gate-submit")
	if !opened || len(app.OpenedURLs) != 1 || app.OpenedURLs[0] != "https://nsgo.games/privacy" {
		t.Fatalf("OpenURL via gamewidget.ParentalGate opened=%v urls=%v", opened, app.OpenedURLs)
	}
}

func TestConsentScreenChildModeLocksRestrictedPurposes(t *testing.T) {
	ageGate := liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{ForceChildMode: true})
	consent := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Policy:  "2026-11",
		Regime:  liveops.OptIn,
		AgeGate: ageGate,
	})
	defer consent.Close()
	screen := gamewidget.NewConsentScreen(gamewidget.ConsentScreenConfig{Consent: consent})

	if screen.Toggle(liveops.AnalyticsPurpose) {
		t.Fatal("analytics toggle must stay false in child mode")
	}
	if !screen.Toggle(liveops.CrashPurpose) {
		t.Fatal("crash toggle should be toggleable in child mode")
	}
	if err := screen.AcceptAll(); err != nil {
		t.Fatalf("ConsentScreen.AcceptAll in child mode failed: %v", err)
	}
	if consent.Allowed(liveops.AnalyticsPurpose) || consent.Allowed(liveops.PersonalizationPurpose) || consent.Allowed(liveops.MarketingPurpose) {
		t.Fatal("child-restricted purposes must remain refused after AcceptAll")
	}
	if !consent.Allowed(liveops.CrashPurpose) {
		t.Fatal("crash purpose should be granted after AcceptAll")
	}

	// Switching an existing ConsentScreen into child mode immediately forces Draft(restricted) to false.
	dynGate := liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{Region: "US"})
	_ = dynGate.SetBand(liveops.Adult)
	dynConsent := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Policy:  "2026-11",
		Regime:  liveops.OptIn,
		AgeGate: dynGate,
	})
	defer dynConsent.Close()
	dynScreen := gamewidget.NewConsentScreen(gamewidget.ConsentScreenConfig{Consent: dynConsent})
	dynScreen.SetDraft(liveops.AnalyticsPurpose, true)
	if !dynScreen.Draft(liveops.AnalyticsPurpose) {
		t.Fatal("adult draft should be true before switching to child mode")
	}
	_ = dynGate.SetBand(liveops.Under13)
	if dynScreen.Draft(liveops.AnalyticsPurpose) {
		t.Fatal("Draft(analytics) must report false once child mode activates")
	}
}

func TestAgeAndParentalGateScreenshots(t *testing.T) {
	fixed := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	var gate *liveops.AgeGate
	var ageScreen *gamewidget.AgeGateScreen
	var parentalGate *gamewidget.ParentalGate
	var status *core.Signal[string]

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gate = liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
			Storage: cx.Storage(),
			Region:  "US",
			Now:     func() time.Time { return fixed },
		})
		status = core.NewSignal(cx, "Waiting for age gate")
		ageScreen = gamewidget.NewAgeGateScreen(gamewidget.AgeGateScreenConfig{
			Gate: gate,
			OnComplete: func(b liveops.AgeBand) {
				status.Set("Age band: " + string(b) + " (child mode enabled)")
			},
		})
		parentalGate = gamewidget.NewParentalGate(gamewidget.ParentalGateConfig{
			Generator: func() gamewidget.ParentalChallenge {
				return gamewidget.ParentalChallenge{
					Prompt: "Multiply 14 by 6, then add 5",
					Answer: "89",
				}
			},
		})
		return core.View{
			Style: core.Style{
				Width: core.Pct(100), Height: core.Pct(100),
				Background: core.RGB(0x0b1220), Padding: core.All(24),
				JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
			},
			Children: []core.Node{
				core.View{
					TestID: "status-card",
					Style: core.Style{
						Width: core.Pt(460), Padding: core.All(24), Gap: 10,
						Background: core.RGB(0x131d31), BorderWidth: core.Points(1), BorderColor: core.RGB(0x283854),
						CornerRadius: core.Points(12), AlignItems: core.AlignCenter,
					},
					Children: []core.Node{
						core.Text{
							Content: "Kids Mode Active",
							Style:   core.Style{Color: core.RGB(0xf8fafc), FontSize: 22, FontWeight: core.FontWeightBold},
						},
						core.Text{
							TestID:      "status-text",
							ContentFunc: status.Get,
							Style:       core.Style{Color: core.RGB(0x94a3b8), FontSize: 15},
						},
					},
				},
				ageScreen.View(cx),
				parentalGate.View(cx),
			},
		}
	}, nsgotest.Size(800, 600), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true}))

	// 1. Age gate BEFORE: neutral unselected screen.
	app.Find("id:age-gate-screen")
	app.Screenshot("age-gate-before")

	// Select Under 13 and confirm -> age gate AFTER (dismissed, child mode status visible).
	app.Press("id:age-gate-band-under13")
	app.Settle()
	app.Screenshot("age-gate-selected")

	app.Press("id:age-gate-confirm")
	app.Settle()
	if app.Exists("id:age-gate-screen") {
		t.Fatal("age gate did not dismiss after Confirm")
	}
	app.Screenshot("age-gate-after")

	// 2. Parental gate BEFORE: adult arithmetic challenge before purchase/link.
	app.Post(func() {
		parentalGate.Ask(func(passed bool) {
			if passed {
				status.Set("Parental gate passed — purchase/link unlocked")
			}
		})
	})
	app.Settle()
	app.Find("id:parental-gate")
	app.Screenshot("parental-gate-before")

	// Enter "89" via keypad and submit -> parental gate AFTER (dismissed, unlocked).
	app.Press("id:parental-gate-key-8")
	app.Press("id:parental-gate-key-9")
	app.Settle()
	app.Screenshot("parental-gate-entered")

	app.Press("id:parental-gate-submit")
	app.Settle()
	if app.Exists("id:parental-gate") {
		t.Fatal("parental gate did not dismiss after solving")
	}
	app.Screenshot("parental-gate-after")
}
