package main

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// The native controls' colors.
var (
	colorPanel     = core.RGBA(0x101b2b, 0.92)
	colorText      = core.RGB(0xf8fafc)
	colorTextDim   = core.RGB(0x94a3b8)
	colorButton    = core.RGB(0x1e3a5f)
	colorPrimary   = core.RGB(0xd9480f)
	colorHighlight = core.RGB(0xffd166)
	colorStar      = core.RGB(0xfde047)
)

// view is the game's whole tree: the level select or the level being played.
func (g *toppleGame) view() core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: colorBackground},
		Children: []core.Node{
			core.Show{
				When: func() bool { return g.saveNotice.Get().diagnostic.Code != "" },
				Then: g.saveNoticeView,
			},
			core.Show{
				When: func() bool { return g.screen.Get() == screenPlay },
				Then: func(*core.Scope) core.Node { return g.playView() },
				Else: func(*core.Scope) core.Node { return g.levelsView() },
			},
			g.captionsView(g.cx),
			g.pauseMenu(),
			g.settingsView(),
			gameui.CreditsOverlay(g.cx, gameui.CreditsOverlayConfig{
				View:     g.creditsView.Get,
				OnChange: g.creditsView.Set,
				Credits:  g.appCredits(),
			}),
			core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
		},
	}
}

// starText returns n of three stars as filled and empty star characters.
func starText(n int) string {
	n = min(max(n, 0), 3)
	return strings.Repeat("★", n) + strings.Repeat("☆", 3-n)
}

// levelsView is the level select: a row of levels for each pack, each with the stars it has earned, the locked ones disabled.
func (g *toppleGame) levelsView() core.Node {
	children := []core.Node{
		core.Text{
			Content: Project.Title(),
			Role:    core.RoleHeader,
			Style:   core.Style{Color: colorText, FontSize: 32, FontWeight: core.FontWeightBold, Margin: core.Edges{Bottom: 8}},
		},
	}
	for _, p := range g.levels.Packs {
		var cells []core.Node
		for _, i := range g.levels.PackLevels(p.ID) {
			cells = append(cells, g.levelButton(i))
		}
		children = append(children,
			core.Text{Content: p.Name, Role: core.RoleHeader, Style: core.Style{Color: colorTextDim, FontSize: 16, FontWeight: core.FontWeightSemibold, Margin: core.Edges{Top: 8}}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 12, JustifyContent: core.JustifyCenter, Wrap: core.Wrap}, Children: cells},
		)
	}
	children = append(children, core.View{
		Style: core.Style{Direction: core.Row, Gap: 10, Margin: core.Edges{Top: 8}},
		Children: []core.Node{
			buttonWithID("title-settings", "Settings", false, g.openSettings),
			buttonWithID("open-about", "About", false, func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
		},
	})
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            8,
			Padding:        core.All(24),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
		},
		Children: children,
	}
}

func buttonWithID(id, label string, primary bool, onPress func()) base.Button {
	b := button(label, primary, onPress)
	b.TestID = id
	return b
}

func (g *toppleGame) pauseMenu() core.Node {
	return core.Show{
		When: g.paused.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "pause-menu",
				Style: core.Style{
					Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x0b1320, 0.78),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Background: colorPanel, CornerRadius: 14, Padding: core.All(24), Gap: 12, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Text{Content: "Paused", Style: core.Style{Color: colorText, FontSize: 24, FontWeight: core.FontWeightBold}},
							buttonWithID("resume-button", "Resume", true, func() { g.setPaused(false) }),
							buttonWithID("pause-settings", "Settings", false, g.openSettings),
							buttonWithID("pause-restart", g.text("button.restart"), false, func() { g.setPaused(false); g.restart() }),
							buttonWithID("pause-levels", g.text("button.levels"), false, func() { g.setPaused(false); g.showLevels() }),
						},
					},
				},
			}
		},
	}
}

// levelButton is the level select's button for the level at index i.
func (g *toppleGame) levelButton(i int) core.Node {
	l := g.levels.Levels[i]
	stars := func() int { _ = g.saved.Get(); return g.progress.Stars[l.ID] }
	locked := func() bool { _ = g.saved.Get(); return !g.progress.Unlocked(g.levels.Levels, i) }
	return base.Button{
		TestID: fmt.Sprintf("level-%d", i+1),
		LabelFunc: func() string {
			if locked() {
				return g.text("level.lockedLabel", l10n.Param("n", i+1), l10n.Param("name", l.Name))
			}
			return g.text("level.label", l10n.Param("n", i+1), l10n.Param("name", l.Name), l10n.Param("stars", stars()))
		},
		Disabled: locked,
		Selected: func() bool { return g.cursor.Get() == i },
		OnPress:  func(core.PressEvent) { g.startLevel(i) },
		Style: core.Style{
			Width:        core.Pt(128),
			Padding:      core.Symmetric(10, 8),
			Gap:          4,
			AlignItems:   core.AlignCenter,
			Background:   colorButton,
			CornerRadius: 12,
			BorderWidth:  2,
			BorderColor:  colorButton,
			Selected:     &core.Style{BorderColor: colorHighlight},
			Disabled:     &core.Style{Opacity: core.Alpha(0.45)},
			Active:       &core.Style{Opacity: core.Alpha(0.8)},
		},
		Children: []core.Node{
			core.Text{Content: fmt.Sprint(i + 1), Style: core.Style{Color: colorText, FontSize: 22, FontWeight: core.FontWeightBold}},
			core.Text{Content: l.Name, Style: core.Style{Color: colorTextDim, FontSize: 12, NumberOfLines: 1}},
			core.Text{
				TestID: fmt.Sprintf("level-%d-stars", i+1),
				ContentFunc: func() string {
					if locked() {
						return g.text("level.locked")
					}
					return starText(stars())
				},
				Style: core.Style{Color: colorStar, FontSize: 16},
			},
		},
	}
}

// playView is a level being played: the stage on a Canvas that hears fingers and the mouse, the level's counters and buttons above it, and the result over it once the level ends.
func (g *toppleGame) playView() core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1},
		Children: []core.Node{
			core.View{
				TestID: "stage",
				Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
				OnLayout: func(b core.Bounds) {
					g.viewSize = b.Size
				},
				// The stage is no Tab stop: keys and controllers aim through the actions.
				NoFocus: true,
				OnTouch: g.onTouch,
				Children: []core.Node{
					core.Canvas{
						TestID: "stage-canvas",
						LabelFunc: func() string {
							h := g.hud.Get()
							return g.text("stage.label", l10n.Param("targets", h.TargetsLeft), l10n.Param("launches", h.LaunchesLeft))
						},
						Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
						Draw:  g.draw,
					},
				},
			},
			g.hudView(),
			core.Show{
				When: func() bool { return g.hud.Get().ResultShowing },
				Then: func(*core.Scope) core.Node { return g.resultView() },
			},
		},
	}
}

// hudView is the bar over the stage: the level's name, the launches left, the targets standing, the score and the aim, and the buttons to restart or leave.
func (g *toppleGame) hudView() core.Node {
	counter := func(id string, text func() string) core.Node {
		return core.Text{TestID: id, ContentFunc: text, Style: core.Style{Color: colorText, FontSize: 16, FontWeight: core.FontWeightSemibold}}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.All(14),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
			Gap:            16,
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style:         core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 18, FlexShrink: core.Shrink(1)},
				Children: []core.Node{
					core.Text{
						TestID:      "level-name",
						ContentFunc: func() string { _ = g.hud.Get(); return fmt.Sprintf("%d. %s", g.level+1, g.levels.Levels[g.level].Name) },
						Style:       core.Style{Color: colorText, FontSize: 20, FontWeight: core.FontWeightBold},
					},
					counter("launches", func() string {
						h := g.hud.Get()
						return g.text("hud.launches", l10n.Param("left", h.LaunchesLeft), l10n.Param("total", h.Launches))
					}),
					counter("targets", func() string { return g.text("hud.targets", l10n.Param("left", g.hud.Get().TargetsLeft)) }),
					counter("score", func() string { return g.text("hud.score", l10n.Param("score", g.hud.Get().Score)) }),
					counter("aim", func() string {
						a := g.hud.Get().Aim
						return g.text("hud.aim", l10n.Param("angle", a.Angle), l10n.Param("power", a.Power))
					}),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 10},
				Children: []core.Node{
					buttonWithID("pause-button", "Pause", false, func() { g.setPaused(true) }),
					button(g.text("button.restart"), false, g.restart),
					button(g.text("button.levels"), false, g.showLevels),
				},
			},
		},
	}
}

// button is one of the game's native buttons.
func button(label string, primary bool, onPress func()) base.Button {
	bg := colorButton
	if primary {
		bg = colorPrimary
	}
	return base.Button{
		Label:   label,
		OnPress: func(core.PressEvent) { onPress() },
		Style: core.Style{
			Background:   bg,
			CornerRadius: 10,
			Padding:      core.Symmetric(10, 16),
			Active:       &core.Style{Opacity: core.Alpha(0.8)},
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{Color: colorText, FontSize: 15, FontWeight: core.FontWeightBold}},
		},
	}
}

// resultView is the card over the stage once the level is won or lost, with the score counting up, a win's stars popping in, and what to do next.
func (g *toppleGame) resultView() core.Node {
	h := g.hud.Get()
	var title, detail string
	var actions []core.Node
	if h.Status == Won {
		title = g.text("result.won")
		detail = g.text("result.launchesLeft", l10n.Param("left", h.LaunchesLeft))
		next := g.text("button.next")
		if g.level+1 >= len(g.levels.Levels) {
			next = g.text("button.levels")
		}
		actions = []core.Node{button(g.text("button.replay"), false, g.restart), button(next, true, g.next)}
	} else {
		title = g.text("result.lost")
		detail = g.text("result.standing", l10n.Param("left", h.TargetsLeft))
		actions = []core.Node{button(g.text("button.levels"), false, g.showLevels), button(g.text("button.retry"), true, g.restart)}
	}
	children := []core.Node{
		core.Text{TestID: "result-title", Content: title, Role: core.RoleHeader, Style: core.Style{Color: colorText, FontSize: 26, FontWeight: core.FontWeightBold}},
	}
	if h.Status == Won {
		var stars []core.Node
		for i := range 3 {
			glyph := "☆"
			if i < h.Stars {
				glyph = "★"
			}
			stars = append(stars, core.Text{
				Content: glyph,
				StyleFunc: func() core.Style {
					st := core.Style{Color: colorStar, FontSize: 38}
					if i < h.Stars {
						// A zero scale means unset, so the pop-in starts from a hundredth.
						_ = g.frame.Get()
						st.Transform = core.Transform{Scale: max(g.starScale[i], 0.01)}
					}
					return st
				},
			})
		}
		children = append(children, core.View{TestID: "result-stars", Label: g.text("result.stars", l10n.Param("stars", h.Stars)), Style: core.Style{Direction: core.Row, Gap: 6}, Children: stars})
	}
	children = append(children,
		core.Text{
			TestID: "result-score",
			ContentFunc: func() string {
				_ = g.frame.Get()
				return g.text("hud.score", l10n.Param("score", int(g.shownScore+0.5)))
			},
			Style: core.Style{Color: colorHighlight, FontSize: 20, FontWeight: core.FontWeightBold},
		},
		core.Text{Content: detail, Style: core.Style{Color: colorTextDim, FontSize: 14}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 12, Margin: core.Edges{Top: 8}}, Children: actions},
	)
	return core.View{
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Left:           core.Pt(0),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     core.RGBA(0x000000, 0.45),
		},
		Children: []core.Node{
			core.View{
				Role:     core.RoleDialog,
				Label:    title,
				Style:    core.Style{Background: colorPanel, CornerRadius: 16, Padding: core.All(24), Gap: 8, AlignItems: core.AlignCenter, MinWidth: core.Pt(280)},
				Children: children,
			},
		},
	}
}
