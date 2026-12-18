package main

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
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

func (s saveSlotState) noticeKeys() (title, message string) {
	switch {
	case s.recovered:
		return "save.backup", "save.backupHelp"
	case s.diagnostic.Code == "future_version":
		return "save.newer", "save.update"
	case s.diagnostic.Code == "corrupt":
		return "save.damaged", "save.kept"
	default:
		return "save.unreadable", "save.kept"
	}
}

// saveNoticeView shows startup outcomes beside the HUD without resizing the viewport.
func (g *roguelikeGame) saveNoticeView(cx *core.Scope) core.Node {
	locale := l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"})
	text := func(key string, args ...l10n.Arg) string { return noticeStrings.T(locale, key, args...) }
	app := core.App()
	if app.Version == "" {
		app.Version = Project.AppVersion
	}
	if app.Build == "" {
		app.Build = app.Version
	}
	var payload strings.Builder
	payload.WriteString(text("save.version", l10n.Param("version", app.Version), l10n.Param("build", app.Build)))
	var children []core.Node
	for _, slot := range []saveSlotState{g.runSave, g.recordsSave} {
		if slot.diagnostic.Code == "" {
			continue
		}
		title, message := slot.noticeKeys()
		name := l10n.Param("slot", text("save."+slot.name))
		children = append(children, core.View{Children: []core.Node{
			core.Text{TestID: "save-notice-" + slot.name, Content: text(title, name), Style: hudText},
			core.Text{Content: text(message), Style: hudDim},
		}})
		fmt.Fprintf(&payload, "\n%s: %s", slot.diagnostic.Slot, slot.diagnostic.Message)
	}
	details := payload.String()
	open := core.NewSignal(cx, false)
	button := func(id, key string, onPress func()) core.Node {
		label := text(key)
		return base.Button{
			TestID: id,
			Label:  label,
			OnPress: func(ev core.PressEvent) {
				if ev.Keyboard {
					// Space and Enter also wait and restart in the game.
					g.actions.Reset()
				}
				onPress()
			},
			Style: core.Style{
				AlignSelf:    core.AlignStart,
				Background:   core.RGB(0x234064),
				CornerRadius: 6,
				Padding:      core.Symmetric(5, 10),
				Active:       &core.Style{Opacity: core.Alpha(0.8)},
			},
			Children: []core.Node{core.Text{Content: label, Style: hudText}},
		}
	}
	children = append(children, button("save-details-toggle", "save.details", func() { open.Set(!open.Get()) }), core.Show{
		When: open.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
				core.Text{TestID: "save-diagnostics", Content: details, Style: core.Style{Color: panelText.Color, FontSize: 12, NumberOfLines: 4}},
				button("save-details-copy", "save.copy", func() { cx.SetClipboard(details) }),
			}}
		},
	})
	return core.View{
		TestID: "save-notice",
		Style: core.Style{
			Position:     core.Absolute,
			Top:          core.Pt(10),
			Right:        core.Pt(10),
			Width:        core.Pct(52),
			MaxWidth:     core.Pt(520),
			Background:   core.RGB(0x172338),
			CornerRadius: 8,
			Padding:      core.Symmetric(6, 12),
			PaddingEnv:   core.EnvEdges{Top: core.EnvSafeArea, Right: core.EnvSafeArea},
			Gap:          4,
		},
		Children: children,
	}
}
