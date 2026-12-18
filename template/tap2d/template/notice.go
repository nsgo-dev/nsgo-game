package main

import (
	_ "embed"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed strings/en.yaml
var noticeEnglish []byte

//go:embed strings/zh.yaml
var noticeChinese []byte

var noticeStrings = func() *l10n.Catalog {
	c := l10n.NewCatalog("en")
	for _, table := range [][]byte{noticeEnglish, noticeChinese} {
		if err := c.LoadYAML(table); err != nil {
			panic(err)
		}
	}
	return c
}()

type saveNotice struct {
	diagnostic     save.LoadDiagnostic
	title, message string
	blocked        bool
}

// bestNotice preserves the original error for support and chooses player-facing guidance.
func bestNotice(err error, blocked bool) saveNotice {
	if err == nil {
		return saveNotice{}
	}
	d := save.DiagnosticError(bestKey, err)
	if blocked {
		switch d.Code {
		case "future_version":
			return saveNotice{diagnostic: d, title: "save.newer", message: "save.update", blocked: true}
		case "corrupt":
			return saveNotice{diagnostic: d, title: "save.damaged", message: "save.kept", blocked: true}
		default:
			return saveNotice{diagnostic: d, title: "save.unreadable", message: "save.kept", blocked: true}
		}
	}
	// The pinned game version wraps NSGo's quota error without classifying it.
	if _, ok := errors.AsType[*core.StorageFullError](err); ok {
		return saveNotice{diagnostic: d, title: "save.full", message: "save.freeSpace"}
	}
	return saveNotice{diagnostic: d, title: "save.failed", message: "save.tryAgain"}
}

func (g *tapGame) saveNoticeView(cx *core.Scope) core.Node {
	locale := l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"})
	text := func(key string, args ...l10n.Arg) string { return noticeStrings.T(locale, key, args...) }
	colorText := core.RGB(0xf9fafb)
	app := core.App()
	if app.Version == "" {
		app.Version = Project.AppVersion
	}
	if app.Build == "" {
		app.Build = app.Version
	}
	version := text("save.version", l10n.Param("version", app.Version), l10n.Param("build", app.Build))
	open := core.NewSignal(cx, false)
	payload := func() string {
		d := g.saveNotice.Get().diagnostic
		return fmt.Sprintf("%s\n%s: %s", version, d.Slot, d.Message)
	}
	noticeButton := func(id, label string, onPress func()) core.Node {
		label = text(label)
		return base.Button{
			TestID: id,
			Label:  label,
			OnPress: func(ev core.PressEvent) {
				// A focused notice button owns Enter and Space, which also bind the tap action.
				if ev.Keyboard {
					g.actions.Reset()
				}
				onPress()
			},
			Style: core.Style{Background: core.RGB(0x1e3a5f), CornerRadius: 10, Padding: core.Symmetric(10, 16), Active: &core.Style{Opacity: core.Alpha(0.8)}},
			Children: []core.Node{
				core.Text{Content: label, Style: core.Style{Color: colorText, FontSize: 15, FontWeight: core.FontWeightBold}},
			},
		}
	}
	return core.View{
		TestID: "save-notice",
		Style: core.Style{
			FlexShrink: core.NoShrink,
			Background: core.RGB(0x1f2937),
			Padding:    core.Symmetric(8, 14),
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea},
			Gap:        6,
		},
		Children: []core.Node{
			core.Text{TestID: "save-notice-title", ContentFunc: func() string { return text(g.saveNotice.Get().title) }, Style: core.Style{Color: colorText, FontSize: 16, FontWeight: core.FontWeightBold}},
			core.Text{TestID: "save-notice-message", ContentFunc: func() string { return text(g.saveNotice.Get().message) }, Style: core.Style{Color: colorText, FontSize: 14}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
				noticeButton("save-details-toggle", "save.details", func() { open.Set(!open.Get()) }),
				core.Show{
					When: func() bool { return !g.saveNotice.Get().blocked },
					Then: func(*core.Scope) core.Node { return noticeButton("save-retry", "save.retry", g.saveBest) },
				},
			}},
			core.Show{
				When: open.Get,
				Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 6, AlignItems: core.AlignStart}, Children: []core.Node{
						core.Text{TestID: "save-diagnostics", ContentFunc: payload, Style: core.Style{Color: colorText, FontSize: 13, NumberOfLines: 4}},
						noticeButton("save-details-copy", "save.copy", func() { cx.SetClipboard(payload()) }),
					}}
				},
			},
		},
	}
}
