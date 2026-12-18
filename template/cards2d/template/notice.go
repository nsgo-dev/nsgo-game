package main

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed strings/en.yaml
var noticeEnglish []byte

//go:embed strings/zh.yaml
var noticeChinese []byte

var noticeStrings = func() *l10n.Catalog {
	c := l10n.NewCatalog("en")
	for _, data := range [][]byte{noticeEnglish, noticeChinese} {
		if err := c.LoadYAML(data); err != nil {
			panic(err)
		}
	}
	return c
}()

type saveNotice struct {
	title, message string
	diagnostics    []save.LoadDiagnostic
	canRetry       bool
}

func failedSave(slot string, err error) save.LoadDiagnostic {
	if err == nil {
		return save.LoadDiagnostic{}
	}
	d := save.DiagnosticError(slot, err)
	// The template's pinned game version still returns NSGo's typed quota
	// error without classifying it as storage_full.
	if _, ok := errors.AsType[*core.StorageFullError](err); ok {
		d.Code = "storage_full"
	}
	return d
}

func (g *cardGame) saveNotice() saveNotice {
	_ = g.state.Get()
	if len(g.newerSaves) > 0 {
		return saveNotice{title: "save.newer", message: "save.update", diagnostics: g.newerSaves}
	}
	notice := saveNotice{title: "save.failed", message: "save.tryAgain", canRetry: true}
	for _, d := range []save.LoadDiagnostic{g.recordsFailure, g.tableFailure} {
		if d.Code != "" {
			notice.diagnostics = append(notice.diagnostics, d)
		}
		if d.Code == "storage_full" {
			notice.title, notice.message = "save.full", "save.freeSpace"
		}
	}
	return notice
}

// saveNoticeView displays player guidance above the table and keeps technical details collapsed.
func (g *cardGame) saveNoticeView(cx *core.Scope) core.Node {
	current := g.saveNotice
	locale := l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"})
	text := func(key string, args ...l10n.Arg) string { return noticeStrings.T(locale, key, args...) }
	app := core.App()
	if app.Version == "" {
		app.Version = Project.AppVersion
	}
	if app.Build == "" {
		app.Build = app.Version
	}
	version := text("save.version", l10n.Param("version", app.Version), l10n.Param("build", app.Build))
	payload := func() string {
		var details strings.Builder
		details.WriteString(version)
		for _, d := range current().diagnostics {
			fmt.Fprintf(&details, "\n%s: %s", d.Slot, d.Message)
		}
		return details.String()
	}
	open := core.NewSignal(cx, false)
	noticeButton := func(id, key string, onPress func()) core.Node {
		label := text(key)
		b := buttonWith(id, label, onPress, func() string { return label })
		b.OnPress = func(ev core.PressEvent) {
			// Enter and Space also bind the table's play and draw actions.
			if ev.Keyboard {
				g.actions.Reset()
			}
			onPress()
		}
		return b
	}
	return core.View{
		TestID: "save-notice",
		Style: core.Style{
			Background: panelColor,
			Padding:    core.Symmetric(10, 14),
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea},
			Gap:        6,
		},
		Children: []core.Node{
			core.Text{TestID: "save-notice-title", ContentFunc: func() string { return text(current().title) }, Style: core.Style{Color: textColor, FontSize: 16, FontWeight: core.FontWeightBold}},
			core.Text{TestID: "save-notice-message", ContentFunc: func() string { return text(current().message) }, Style: core.Style{Color: textColor, FontSize: 14}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				noticeButton("save-details-toggle", "save.details", func() { open.Set(!open.Get()) }),
				core.Show{
					When: func() bool { return current().canRetry },
					Then: func(*core.Scope) core.Node { return noticeButton("", "save.retry", g.retrySave) },
				},
			}},
			core.Show{
				When: open.Get,
				Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 6, AlignItems: core.AlignStart}, Children: []core.Node{
						core.Text{TestID: "save-diagnostics", ContentFunc: payload, Style: core.Style{Color: textColor, FontSize: 13}},
						noticeButton("", "save.copy", func() { cx.SetClipboard(payload()) }),
					}}
				},
			},
		},
	}
}
