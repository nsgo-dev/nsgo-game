package gamewidget_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCreditsOverlayAboutCopyCreditsAndPaging(t *testing.T) {
	var notices strings.Builder
	notices.WriteString("Third-party license notices\n\n")
	for _, mod := range []string{"Go runtime", "go.yaml.in/yaml/v3 v3.0.4"} {
		notices.WriteString(mod + "\n" + strings.Repeat("-", len(mod)) + "\n")
		for range 15 {
			notices.WriteString("Notice line for " + mod + "\n")
		}
		notices.WriteString("\n")
	}

	var copied string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		view := core.NewSignal(cx, gamewidget.CreditsOverlayNone)
		return core.View{
			Style: core.Style{FlexGrow: 1},
			Children: []core.Node{
				base.Button{
					TestID:  "open-about",
					Label:   "About",
					OnPress: func(core.PressEvent) { view.Set(gamewidget.CreditsOverlayAbout) },
					Children: []core.Node{
						core.Text{Content: "About"},
					},
				},
				gamewidget.CreditsOverlay(cx, gamewidget.CreditsOverlayConfig{
					View:             view.Get,
					OnChange:         view.Set,
					Credits:          gamewidget.Credits{Title: "Star Run", Version: "1.4.0", Build: "77", Team: []gamewidget.CreditPerson{{Name: "Lin", Role: "Code"}}, Entries: []gamewidget.CreditEntry{{Name: "assets/ship.png", Author: "Kenney", License: "CC0-1.0"}}},
					Notices:          notices.String(),
					NoticesPageLines: 18,
					OnCopy:           func(s string) { copied = s },
				}),
			},
		}
	}, nsgotest.Environment(core.Environment{
		OS:        core.OSMacOS,
		OSVersion: core.OSVersion{Major: 15, Minor: 2},
	}))

	app.Press("open-about")
	aboutOverlay := app.Find("about-overlay")
	if aboutOverlay.Props.PointerEvents == core.PointerEventsBoxOnly {
		t.Fatal("about-overlay must not use PointerEventsBoxOnly, which blocks pointer clicks on its buttons")
	}
	app.Find("text:Star Run")
	app.Find("text:Version 1.4.0")
	app.Find("text:Build 77")
	app.Find("text:Platform macos")
	app.Find("text:OS 15.2")

	// Verify real pointer hit-testing reaches modal buttons inside the overlay.
	copyBtn := app.Find("about-copy")
	app.PressAt("about-copy", core.Point{X: copyBtn.Frame.Size.Width / 2, Y: copyBtn.Frame.Size.Height / 2})
	if !strings.Contains(copied, "Star Run") || !strings.Contains(copied, "Version 1.4.0") || !strings.Contains(copied, "OS 15.2") {
		t.Fatalf("unexpected support summary copied: %q", copied)
	}
	app.Find("text:Copied")

	app.Press("about-credits")
	creditsOverlay := app.Find("credits-overlay")
	if creditsOverlay.Props.PointerEvents == core.PointerEventsBoxOnly {
		t.Fatal("credits-overlay must not use PointerEventsBoxOnly, which blocks pointer clicks and scrolling")
	}
	app.Find("text:Lin — Code")
	app.Find("role:header CC0-1.0")
	app.Find("text:assets/ship.png — Kenney (CC0-1.0)")
	app.Find("role:header Go runtime")
	app.Find("credits-page")

	app.Press("credits-next")
	app.Find("role:header go.yaml.in/yaml/v3 v3.0.4")

	app.Press("credits-prev")
	app.Find("role:header Go runtime")

	// Back from Credits opened via About returns to About, then Back closes the overlay.
	app.Press("credits-back")
	app.Find("about-overlay")
	app.Press("about-back")
	if app.Query("about-overlay") != nil {
		t.Fatal("about overlay should close on Back")
	}
}
