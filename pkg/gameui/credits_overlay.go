package gameui

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// CreditsOverlayView selects which modal view a CreditsOverlay currently displays.
type CreditsOverlayView uint8

const (
	// CreditsOverlayNone hides the overlay.
	CreditsOverlayNone CreditsOverlayView = iota
	// CreditsOverlayAbout shows the About panel with app version, build, platform, OS, Copy and Credits actions.
	CreditsOverlayAbout
	// CreditsOverlayCredits shows the scrollable, paged Credits and third-party notices screen.
	CreditsOverlayCredits
)

// CreditsOverlayConfig configures a native NSGo modal overlay that presents About and Credits views over a game's root component.
type CreditsOverlayConfig struct {
	// View returns the active overlay state. Returning CreditsOverlayNone hides the overlay.
	View func() CreditsOverlayView
	// OnChange updates the active view when the player switches between About, Credits and closed.
	OnChange func(CreditsOverlayView)
	// Credits supplies the title, version, build, team and asset entries. Empty title, version or build fall back to core.App().
	Credits Credits
	// ResourceURI is an optional asset: URL (defaulting to "asset:credits.yaml") loaded when the overlay opens to merge bundled team and asset credits. Set to "-" to disable loading.
	ResourceURI string
	// Notices supplies the third-party notices text. When empty, core.ThirdPartyNotices() is used.
	Notices string
	// NoticesPageLines sets the maximum number of notice lines displayed per page. Values <= 0 use the default (100).
	NoticesPageLines int
	// Platform overrides the displayed platform name. When empty, it reads cx.Env().OS() and falls back to runtime.GOOS.
	Platform string
	// OS overrides the displayed OS version row. When empty, it formats cx.Env().OSVersion() when non-zero.
	OS string
	// OnCopy optionally runs after the Copy button writes the support summary to the clipboard via cx.SetClipboard.
	OnCopy func(summary string)
	// Text localizes the overlay's strings. Unset fields fall back to DefaultCreditsText().
	Text CreditsText
	// Theme styles the overlay. Nil uses DefaultTheme().
	Theme *Theme
}

// CreditsOverlay returns a core.Node that mounts the About and Credits modal screens over a game view.
// Mount it as a trailing child of the root core.View and drive View from a signal updated by the game's title, pause or HUD menu.
func CreditsOverlay(cx *core.Scope, cfg CreditsOverlayConfig) core.Node {
	if cfg.View == nil {
		return core.View{}
	}
	copied := core.NewSignal(cx, false)
	page := core.NewSignal(cx, 0)
	fromAbout := core.NewSignal(cx, false)
	loaded := core.NewSignal[*Credits](cx, nil)
	loadRequested := false

	cx.Effect(func() {
		v := cfg.View()
		if v != CreditsOverlayAbout {
			copied.Set(false)
		}
		if v != CreditsOverlayCredits {
			page.Set(0)
		}
		if v == CreditsOverlayNone {
			fromAbout.Set(false)
			return
		}
		if !loadRequested && cfg.ResourceURI != "-" {
			loadRequested = true
			uri := cfg.ResourceURI
			if uri == "" {
				uri = "asset:credits.yaml"
			}
			cx.ReadAsset(uri, func(data []byte, err error) {
				if err != nil || len(data) == 0 {
					return
				}
				if cf, err := ParseCreditsFile(data); err == nil {
					c := cf.Credits()
					loaded.Set(&c)
				}
			})
		}
	})

	effectiveCredits := func() Credits {
		c := cfg.Credits
		if res := loaded.Get(); res != nil {
			if c.Title == "" {
				c.Title = res.Title
			}
			if c.Version == "" {
				c.Version = res.Version
			}
			if c.Build == "" {
				c.Build = res.Build
			}
			if len(c.Team) == 0 && len(res.Team) > 0 {
				c.Team = res.Team
			}
			if len(c.Entries) == 0 && len(res.Entries) > 0 {
				c.Entries = res.Entries
			}
		}
		return c
	}

	setView := func(next CreditsOverlayView) {
		if cfg.OnChange != nil {
			cfg.OnChange(next)
		}
	}

	return core.Show{
		When: func() bool { return cfg.View() != CreditsOverlayNone },
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				cur := cfg
				cur.Credits = effectiveCredits()
				switch cfg.View() {
				case CreditsOverlayAbout:
					return aboutOverlayView(cx, cur, copied, func() {
						fromAbout.Set(true)
						setView(CreditsOverlayCredits)
					}, func() {
						setView(CreditsOverlayNone)
					})
				case CreditsOverlayCredits:
					return creditsOverlayView(cx, cur, page, func() {
						if fromAbout.GetUntracked() {
							fromAbout.Set(false)
							setView(CreditsOverlayAbout)
							return
						}
						setView(CreditsOverlayNone)
					})
				default:
					return nil
				}
			})
		},
	}
}

func overlayPlatformAndOS(cx *core.Scope, platform, osLabel string) (string, string) {
	env := cx.Env()
	if platform == "" {
		if env != nil {
			if osName := string(env.OS()); osName != "" {
				platform = osName
			}
		}
		if platform == "" {
			platform = runtime.GOOS
		}
	}
	if osLabel == "" && env != nil {
		v := env.OSVersion()
		if v.Major != 0 || v.Minor != 0 {
			osLabel = v.String()
		}
	}
	return platform, osLabel
}

func overlayButton(testID, label string, theme Theme, accent bool, disabled func() bool, onPress func()) core.Node {
	bg := theme.Background
	if accent {
		bg = theme.Accent
	}
	return base.Button{
		TestID:   testID,
		Label:    label,
		Disabled: disabled,
		OnPress:  func(core.PressEvent) { onPress() },
		Style: core.Style{
			Background:     bg,
			Padding:        core.Symmetric(8, 14),
			CornerRadius:   core.Points(max(0, theme.CornerRadius)),
			BorderWidth:    core.Points(theme.BorderWidth),
			BorderColor:    theme.PanelBorder,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FocusVisible:   &core.Style{BorderColor: theme.FocusedBorder},
		},
		Children: []core.Node{core.Text{
			Content: label,
			Style: core.Style{
				Color:      theme.Text,
				FontSize:   14,
				FontWeight: core.FontWeightBold,
			},
		}},
	}
}

func aboutOverlayView(cx *core.Scope, cfg CreditsOverlayConfig, copied *core.Signal[bool], onCredits, onBack func()) core.Node {
	theme := resolveTheme(cfg.Theme)
	txt := resolveCreditsText(cfg.Text)
	platform, osLabel := overlayPlatformAndOS(cx, cfg.Platform, cfg.OS)
	lines := aboutInfoLines(AboutPanelConfig{
		Credits:  cfg.Credits,
		Platform: platform,
		OS:       osLabel,
		Text:     txt,
	}, txt)
	summary := strings.Join(lines, "\n")

	rowIDs := []string{"about-title", "about-version", "about-build", "about-platform", "about-os"}
	rows := make([]core.Node, 0, len(lines))
	for i, line := range lines {
		id := ""
		if i < len(rowIDs) {
			id = rowIDs[i]
		}
		style := core.Style{Color: theme.Text, FontSize: 14}
		role := core.RoleNone
		if i == 0 {
			style.FontSize = 22
			style.FontWeight = core.FontWeightBold
			role = core.RoleHeader
		}
		rows = append(rows, core.Text{TestID: id, Content: line, Role: role, Style: style})
	}

	copyBtn := base.Button{
		TestID: "about-copy",
		Label:  txt.Copy,
		OnPress: func(core.PressEvent) {
			cx.SetClipboard(summary)
			copied.Set(true)
			if cfg.OnCopy != nil {
				cfg.OnCopy(summary)
			}
		},
		Style: core.Style{
			Background:     theme.Background,
			Padding:        core.Symmetric(8, 14),
			CornerRadius:   core.Points(max(0, theme.CornerRadius)),
			BorderWidth:    core.Points(theme.BorderWidth),
			BorderColor:    theme.PanelBorder,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FocusVisible:   &core.Style{BorderColor: theme.FocusedBorder},
		},
		Children: []core.Node{core.Text{
			ContentFunc: func() string {
				if copied.Get() {
					return txt.Copied
				}
				return txt.Copy
			},
			Style: core.Style{Color: theme.Text, FontSize: 14, FontWeight: core.FontWeightBold},
		}},
	}

	actions := core.View{
		Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap, Margin: core.Edges{Top: 8}},
		Children: []core.Node{
			copyBtn,
			overlayButton("about-credits", txt.Credits, theme, true, nil, onCredits),
			overlayButton("about-back", txt.Back, theme, false, nil, onBack),
		},
	}

	panelChildren := append(rows, actions)
	return core.View{
		TestID:        "about-overlay",
		PointerEvents: core.PointerEventsBoxOnly,
		OnKeyDown: func(ev core.KeyEvent) bool {
			if ev.Key == "Escape" || ev.Key == "Backspace" {
				onBack()
				return true
			}
			return false
		},
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			Background: core.RGBA(0x0b1220, 0.78), Padding: core.All(16), PaddingEnv: core.EnvAll(core.EnvSafeArea),
			JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{core.View{
			TestID:     "about-panel",
			Accessible: true,
			Role:       core.RoleDialog,
			Label:      lines[0],
			Style: core.Style{
				Width: core.Pct(100), MaxWidth: core.Pt(460),
				Background: theme.PanelBackground,
				Padding:    core.All(20), Gap: 8,
				BorderWidth:  core.Points(theme.BorderWidth),
				BorderColor:  theme.PanelBorder,
				CornerRadius: core.Points(max(0, theme.CornerRadius)),
			},
			Children: panelChildren,
		}},
	}
}

func creditsOverlayView(cx *core.Scope, cfg CreditsOverlayConfig, page *core.Signal[int], onBack func()) core.Node {
	theme := resolveTheme(cfg.Theme)
	txt := resolveCreditsText(cfg.Text)
	credits := withAppDefaults(cfg.Credits)
	groups := groupAssetCredits(credits.Entries, txt.OtherLicense)
	noticesRaw := cfg.Notices
	if noticesRaw == "" {
		noticesRaw = core.ThirdPartyNotices()
	}
	noticeLines, _ := parseThirdPartyNotices(noticesRaw)
	pages := paginateNoticeLines(noticeLines, cfg.NoticesPageLines)
	pageCount := max(1, len(pages))

	heading := func(s string, size core.Points) core.Node {
		return core.Text{
			Content: s,
			Role:    core.RoleHeader,
			Style:   core.Style{Color: theme.Text, FontSize: size, FontWeight: core.FontWeightBold, Margin: core.Edges{Top: 6}},
		}
	}
	bodyLine := func(s string) core.Node {
		return core.Text{
			Content: s,
			Style:   core.Style{Color: theme.Text, FontSize: 13},
		}
	}

	scrollContent := core.Dynamic(func(*core.Scope) core.Node {
		cur := page.Get()
		if cur < 0 {
			cur = 0
		}
		if cur >= pageCount {
			cur = pageCount - 1
		}
		var children []core.Node
		children = append(children,
			core.Text{TestID: "credits-title", Content: credits.Title, Role: core.RoleHeader, Style: core.Style{Color: theme.Text, FontSize: 22, FontWeight: core.FontWeightBold}},
			core.Text{TestID: "credits-version", Content: txt.Version + " " + credits.Version + buildSuffix(credits.Build), Style: core.Style{Color: theme.Text, FontSize: 14}},
		)
		if cur == 0 {
			if len(credits.Team) > 0 {
				children = append(children, heading(txt.Team, 16))
				for _, person := range credits.Team {
					line := person.Name
					if person.Role != "" {
						line += " — " + person.Role
					}
					children = append(children, bodyLine(line))
				}
			}
			if len(groups) > 0 {
				children = append(children, heading(txt.Assets, 16))
				for _, g := range groups {
					if g.License != "" {
						children = append(children, heading(g.License, 14))
					}
					for _, e := range g.Entries {
						children = append(children, bodyLine(formatCreditEntryLine(e)))
						if src := creditEntrySource(e); src != "" {
							children = append(children, bodyLine(src))
						}
						if notice := strings.TrimSpace(e.Notice); notice != "" {
							for _, nl := range strings.Split(strings.ReplaceAll(notice, "\r\n", "\n"), "\n") {
								if strings.TrimSpace(nl) == "" {
									nl = " "
								}
								children = append(children, bodyLine(nl))
							}
						}
					}
				}
			}
		}
		children = append(children, heading(txt.Notices, 16))
		if len(pages) == 0 {
			children = append(children, core.Text{TestID: "credits-no-notices", Content: txt.NoNotices, Style: core.Style{Color: theme.Text, FontSize: 13}})
		} else {
			for _, nl := range pages[cur] {
				if nl.Heading {
					children = append(children, heading(nl.Text, 14))
				} else {
					children = append(children, bodyLine(nl.Text))
				}
			}
		}
		return core.View{
			Style:    core.Style{Gap: 4, Padding: core.All(4)},
			Children: children,
		}
	})

	footerChildren := []core.Node{
		overlayButton("credits-back", txt.Back, theme, false, nil, onBack),
	}
	if pageCount > 1 {
		footerChildren = append(footerChildren,
			overlayButton("credits-prev", txt.PrevPage, theme, false, func() bool { return page.Get() <= 0 }, func() {
				if p := page.GetUntracked(); p > 0 {
					page.Set(p - 1)
				}
			}),
			core.Text{
				TestID: "credits-page",
				ContentFunc: func() string {
					return fmt.Sprintf("%s %d / %d", txt.Page, page.Get()+1, pageCount)
				},
				Style: core.Style{Color: theme.Text, FontSize: 13, FlexGrow: 1, TextAlign: core.TextAlignCenter},
			},
			overlayButton("credits-next", txt.NextPage, theme, false, func() bool { return page.Get() >= pageCount-1 }, func() {
				if p := page.GetUntracked(); p < pageCount-1 {
					page.Set(p + 1)
				}
			}),
		)
	}

	return core.View{
		TestID:        "credits-overlay",
		PointerEvents: core.PointerEventsBoxOnly,
		OnKeyDown: func(ev core.KeyEvent) bool {
			if ev.Key == "Escape" || ev.Key == "Backspace" {
				onBack()
				return true
			}
			return false
		},
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			Background: core.RGBA(0x0b1220, 0.82), Padding: core.All(16), PaddingEnv: core.EnvAll(core.EnvSafeArea),
			JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{core.View{
			TestID:     "credits-panel",
			Accessible: true,
			Role:       core.RoleDialog,
			Label:      txt.Credits,
			Style: core.Style{
				Width: core.Pct(100), MaxWidth: core.Pt(640),
				Height: core.Pct(90), MaxHeight: core.Pt(680),
				Background:   theme.PanelBackground,
				Padding:      core.All(16),
				Gap:          12,
				BorderWidth:  core.Points(theme.BorderWidth),
				BorderColor:  theme.PanelBorder,
				CornerRadius: core.Points(max(0, theme.CornerRadius)),
			},
			Children: []core.Node{
				core.Scroll{
					TestID:   "credits-scroll",
					Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
					Children: []core.Node{scrollContent},
				},
				core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: footerChildren,
				},
			},
		}},
	}
}
