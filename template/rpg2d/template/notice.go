package main

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed strings/en.yaml
var noticeEnglish []byte

//go:embed strings/zh.yaml
var noticeChinese []byte

// noticeStrings holds what the save notice and the startup error screen say, in every language the game ships.
var noticeStrings = func() *l10n.Catalog {
	c := l10n.NewCatalog("en")
	for _, table := range [][]byte{noticeEnglish, noticeChinese} {
		if err := c.LoadYAML(table); err != nil {
			panic(err)
		}
	}
	return c
}()

// noticeLocales are the string tables' locales, the fallback first.
var noticeLocales = []string{"en", "zh"}

// noticeKind is the class of save problem a notice explains, which decides what the player is told to do.
type noticeKind string

const (
	noticeNone       noticeKind = ""
	noticeFull       noticeKind = "full"
	noticeBackup     noticeKind = "backup"
	noticeDamaged    noticeKind = "damaged"
	noticeNewer      noticeKind = "newer"
	noticeSaveFailed noticeKind = "saveFailed"
	noticeLoadFailed noticeKind = "loadFailed"
)

// saveNotice is a save or load problem shown to the player: its class, the slot and the error behind it, which only the details show.
type saveNotice struct {
	kind   noticeKind
	slot   string
	detail string
}

// failureNotice classifies err, returned while saving to or loading slot, into what the player is told.
func failureNotice(slot string, saving bool, err error) saveNotice {
	n := saveNotice{kind: noticeLoadFailed, slot: slot, detail: err.Error()}
	if saving {
		n.kind = noticeSaveFailed
	}
	switch save.DiagnosticError(slot, err).Code {
	case "storage_full":
		n.kind = noticeFull
	case "future_version", "missing_migration":
		n.kind = noticeNewer
	case "corrupt", "tampered":
		n.kind = noticeDamaged
	}
	return n
}

// notify shows n in place of the notice shown now; the zero saveNotice hides it.
func (g *Game) notify(n saveNotice) {
	g.notice = n
	g.rev++
}

// keys returns the string table keys of the notice's headline and of the next step it suggests.
func (n saveNotice) keys() (title, help string) {
	switch n.kind {
	case noticeFull:
		return "save.full", "save.fullHelp"
	case noticeBackup:
		return "save.backup", "save.backupHelp"
	case noticeDamaged:
		return "save.damaged", "save.damagedHelp"
	case noticeNewer:
		return "save.newer", "save.newerHelp"
	case noticeLoadFailed:
		return "save.loadFailed", "save.tryAgain"
	default:
		return "save.saveFailed", "save.tryAgain"
	}
}

// noticeText returns the string table lookup for the device's language.
func noticeText(cx *core.Scope) func(key string, args ...l10n.Arg) string {
	locale := l10n.TemplateLocale(cx.Env().Locale(), noticeLocales)
	return func(key string, args ...l10n.Arg) string { return noticeStrings.T(locale, key, args...) }
}

// versionLine names the game's version and build, which support asks for first.
func versionLine(text func(string, ...l10n.Arg) string) string {
	app := core.App()
	if app.Version == "" {
		app.Version = Project.AppVersion
	}
	if app.Build == "" {
		app.Build = app.Version
	}
	return text("notice.version", l10n.Param("version", app.Version), l10n.Param("build", app.Build))
}

// slotLabel is how the notice names slot: "Slot 2" or "Autosave".
func slotLabel(text func(string, ...l10n.Arg) string, slot string) string {
	if slot == autosaveSlot {
		return text("save.autosave")
	}
	return text("save.slot", l10n.Param("n", strings.TrimPrefix(slot, "slot")))
}

var (
	noticeTitle = core.Style{Color: core.RGB(0xf8fafc), FontSize: 15, FontWeight: core.FontWeightBold}
	noticeBody  = core.Style{Color: core.RGB(0xc7cde0), FontSize: 13}
)

// noticeButton is a button of the notice and the startup error screen. A keyboard press calls reset first, since Enter and Space also confirm in the game.
func noticeButton(id, label string, reset, press func()) core.Node {
	return base.Button{
		TestID: id,
		Label:  label,
		OnPress: func(ev core.PressEvent) {
			if ev.Keyboard && reset != nil {
				reset()
			}
			press()
		},
		Style: core.Style{
			Background:   core.RGB(0x2a3150),
			CornerRadius: 8,
			Padding:      core.Symmetric(6, 12),
			Active:       &core.Style{Opacity: core.Alpha(0.8)},
		},
		Children: []core.Node{core.Text{Content: label, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 13, FontWeight: core.FontWeightSemibold}}},
	}
}

// detailsSection is the Details toggle and, while open, the details with a button that copies them.
func detailsSection(cx *core.Scope, text func(string, ...l10n.Arg) string, details func() string, open *core.Signal[bool], reset func()) []core.Node {
	return []core.Node{
		core.Show{
			When: open.Get,
			Then: func(*core.Scope) core.Node {
				return core.Text{TestID: "notice-details", ContentFunc: details, Style: core.Style{Color: core.RGB(0x9aa3bd), FontSize: 12}}
			},
		},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			noticeButton("notice-details-toggle", text("notice.details"), reset, func() { open.Set(!open.Get()) }),
			core.Show{
				When: open.Get,
				Then: func(*core.Scope) core.Node {
					return noticeButton("notice-copy", text("notice.copy"), reset, func() { cx.SetClipboard(details()) })
				},
			},
		}},
	}
}

// noticeNode is the save notice over the game: what went wrong and what to do in words, and the slot, version, build and error under Details.
func (a *app) noticeNode(cx *core.Scope) core.Node {
	text := noticeText(cx)
	current := a.notice.Get
	details := func() string {
		n := current()
		return fmt.Sprintf("%s\n%s\n%s", versionLine(text), n.slot, n.detail)
	}
	open := core.NewSignal(cx, false)
	reset := a.actions.Reset
	children := []core.Node{
		core.Text{TestID: "notice-title", ContentFunc: func() string {
			n := current()
			title, _ := n.keys()
			return text(title, l10n.Param("slot", slotLabel(text, n.slot)))
		}, Style: noticeTitle},
		core.Text{TestID: "notice-help", ContentFunc: func() string {
			_, help := current().keys()
			return text(help)
		}, Style: noticeBody},
	}
	children = append(children, detailsSection(cx, text, details, open, reset)...)
	children = append(children, noticeButton("notice-dismiss", text("notice.dismiss"), reset, func() { a.g.notify(saveNotice{}) }))
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(48),
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea},
			AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.View{
				TestID:   "save-notice",
				Role:     core.RoleAlert,
				Style:    core.Style{Background: core.RGBA(0x10131f, 0.94), CornerRadius: 12, Padding: core.All(14), Gap: 8, Width: core.Pt(360), MaxWidth: core.Pct(90), AlignItems: core.AlignStart},
				Children: children,
			},
		},
	}
}

// startupErrorNode replaces the game when it cannot start: what failed in one sentence, the version and build, the error under Details, and Retry. A development build opens Details, so a data file being edited under go tool nsgo dev shows what to fix.
func startupErrorNode(cx *core.Scope, err error, retry func()) core.Node {
	text := noticeText(cx)
	details := func() string { return versionLine(text) + "\n" + err.Error() }
	open := core.NewSignal(cx, core.App().Development)
	children := []core.Node{
		core.Text{TestID: "startup-error-title", Content: text("startup.failed"), Style: noticeTitle},
		core.Text{Content: text("startup.help"), Style: noticeBody},
		core.Text{TestID: "startup-error-version", Content: versionLine(text), Style: noticeBody},
	}
	children = append(children, detailsSection(cx, text, details, open, nil)...)
	children = append(children, noticeButton("startup-error-retry", text("notice.retry"), nil, retry))
	return core.View{
		TestID: "startup-error",
		Style: core.Style{
			FlexGrow:       1,
			Padding:        core.All(24),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
			Background:     core.RGB(firstFrameBackground),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.View{
				Role:     core.RoleAlert,
				Style:    core.Style{Gap: 8, Width: core.Pt(420), MaxWidth: core.Pct(100), AlignItems: core.AlignStart},
				Children: children,
			},
		},
	}
}
