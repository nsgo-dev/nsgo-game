package main

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

type saveNotice struct {
	diagnostic     save.LoadDiagnostic
	title, message string
	blocked        bool
}

func idleNotice(err error, blocked bool) saveNotice {
	if err == nil {
		return saveNotice{}
	}
	d := save.DiagnosticError(saveSlot, err)
	if blocked {
		switch d.Code {
		case "future_version":
			return saveNotice{diagnostic: d, title: "save.newer", message: "save.update", blocked: true}
		case "corrupt", "tampered":
			return saveNotice{diagnostic: d, title: "save.damaged", message: "save.kept", blocked: true}
		case "missing_migration":
			return saveNotice{diagnostic: d, title: "save.incompatible", message: "save.untouched", blocked: true}
		default:
			return saveNotice{diagnostic: d, title: "save.unreadable", message: "save.untouched", blocked: true}
		}
	}
	if _, ok := errors.AsType[*core.StorageFullError](err); ok {
		return saveNotice{diagnostic: d, title: "save.full", message: "save.freeSpace"}
	}
	return saveNotice{diagnostic: d, title: "save.failed", message: "save.tryAgain"}
}

func (g *hearthGame) saveNoticeView(cx *core.Scope) core.Node {
	text := g.t
	app := core.App()
	if app.Version == "" {
		app.Version = Project.AppVersion
	}
	version := func() string {
		if app.Build == "" {
			return text("save.versionOnly", l10n.Param("version", app.Version))
		}
		return text("save.version", l10n.Param("version", app.Version), l10n.Param("build", app.Build))
	}
	open := core.NewSignal(cx, false)
	payload := func() string {
		d := g.saveNotice.Get().diagnostic
		return fmt.Sprintf("%s\n%s: %s", version(), d.Slot, d.Message)
	}
	button := func(id, key string, press func()) core.Node {
		label := text(key)
		return base.Button{TestID: id, Label: label, OnPress: func(ev core.PressEvent) { press() }, Style: core.Style{Background: colorPanel, CornerRadius: 8, Padding: core.Symmetric(8, 14)}, Children: []core.Node{core.Text{ContentFunc: func() string { return text(key) }, Style: core.Style{Color: colorText, FontSize: 14, FontWeight: core.FontWeightBold}}}}
	}
	return core.View{TestID: "save-notice", Style: core.Style{FlexShrink: core.NoShrink, Background: colorPanel, Padding: core.Symmetric(8, 14), Gap: 6}, Children: []core.Node{
		core.Text{TestID: "save-notice-title", ContentFunc: func() string { return text(g.saveNotice.Get().title) }, Style: core.Style{Color: colorText, FontSize: 16, FontWeight: core.FontWeightBold}},
		core.Text{TestID: "save-notice-message", ContentFunc: func() string { return text(g.saveNotice.Get().message) }, Style: core.Style{Color: colorText, FontSize: 14}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{button("save-details-toggle", "save.details", func() { open.Set(!open.Get()) }), core.Show{When: func() bool { return !g.saveNotice.Get().blocked }, Then: func(*core.Scope) core.Node { return button("save-retry", "save.retry", g.save) }}}},
		core.Show{When: open.Get, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{core.Text{TestID: "save-diagnostics", ContentFunc: payload, Style: core.Style{Color: colorText, FontSize: 12, NumberOfLines: 4}}, button("save-details-copy", "save.copy", func() { cx.SetClipboard(payload()) })}}
		}},
	}}
}
