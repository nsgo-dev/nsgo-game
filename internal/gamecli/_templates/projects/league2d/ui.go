package main

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// hud is the score, the best and the time left above the track, and the hint below it until the first press.
func (g *leagueGame) hud() core.Node {
	label := core.Style{Color: core.RGB(colorMuted), FontSize: 13}
	smallBtn := func(id, key string, onPress func()) core.Node {
		return base.Button{
			TestID:    id,
			LabelFunc: func() string { return g.text(key) },
			OnPress:   func(core.PressEvent) { onPress() },
			Style:     core.Style{Background: core.RGB(colorPanel), CornerRadius: 8, Padding: core.Symmetric(6, 10)},
			Children: []core.Node{
				core.Text{ContentFunc: func() string { return g.text(key) }, Style: core.Style{Color: core.RGB(colorText), FontSize: 12, FontWeight: core.FontWeightBold}},
			},
		}
	}
	return core.Show{
		When: func() bool { return !g.firstLaunchOpen.Get() },
		Then: func(*core.Scope) core.Node {
			return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Padding: core.All(16), PaddingEnv: core.EnvAll(core.EnvSafeArea)}, Children: []core.Node{
				core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter}, Children: []core.Node{
					core.View{PointerEvents: core.PointerEventsNone, Children: []core.Node{
						core.Text{TestID: "score", ContentFunc: func() string { return g.text("hud.score", l10n.Param("score", g.score.Get())) }, Style: core.Style{Color: core.RGB(colorText), FontSize: 20, FontWeight: core.FontWeightBold}},
						core.Text{TestID: "best", ContentFunc: func() string { return g.text("hud.best", l10n.Param("best", g.best.Get())) }, Style: label},
					}},
					core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
						core.Text{TestID: "time", ContentFunc: func() string { return g.text("hud.time", l10n.Param("seconds", g.seconds.Get())) }, Style: core.Style{Color: core.RGB(colorClock), FontSize: 20, FontWeight: core.FontWeightBold}},
						smallBtn("pause-button", "hud.pause", func() { g.setPaused(true) }),
						smallBtn("title-settings", "hud.settings", g.openSettings),
						base.Button{TestID: "open-about", Label: "About", OnPress: func(core.PressEvent) { g.creditsView.Set(gameui.CreditsOverlayAbout) }, Style: core.Style{Background: core.RGB(colorPanel), CornerRadius: 8, Padding: core.Symmetric(6, 10)}, Children: []core.Node{
							core.Text{Content: "About", Style: core.Style{Color: core.RGB(colorText), FontSize: 12, FontWeight: core.FontWeightBold}},
						}},
					}},
				}},
				core.Show{When: func() bool { return !g.started.Get() && !g.over.Get() }, Then: func(*core.Scope) core.Node {
					return core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(16), Right: core.Pt(16), Bottom: core.Pct(22), AlignItems: core.AlignCenter}, Children: []core.Node{
						core.Text{TestID: "hint", ContentFunc: func() string { return g.text("hud.hint") }, Style: core.Style{Color: core.RGB(colorMuted), FontSize: 15, TextAlign: core.TextAlignCenter}},
					}}
				}},
			}}
		},
	}
}

func (g *leagueGame) pauseMenu() core.Node {
	return core.Show{
		When: g.paused.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{TestID: "pause-menu", Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(firstFrameBackground, .8), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
				core.View{Style: core.Style{Background: core.RGB(colorPanel), CornerRadius: 14, Padding: core.All(24), Gap: 12, AlignItems: core.AlignCenter}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return g.text("pause.title") }, Style: core.Style{Color: core.RGB(colorText), FontSize: 24, FontWeight: core.FontWeightBold}},
					button("resume-button", g.text("pause.resume"), 0x2563eb, func() { g.setPaused(false) }),
					button("pause-settings", g.text("hud.settings"), 0x334155, g.openSettings),
					button("pause-restart", g.text("results.playAgain"), 0x334155, g.playAgain),
				}},
			}}
		},
	}
}

// results is the screen after a round: its score and the best, then the global and weekly boards side by side, then Play again.
func (g *leagueGame) results(*core.Scope) core.Node {
	return core.View{TestID: "results", Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Background: core.RGBA(firstFrameBackground, .94), Padding: core.All(16), PaddingEnv: core.EnvAll(core.EnvSafeArea), JustifyContent: core.JustifyCenter, Gap: 12}, Children: []core.Node{
		core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
			core.Text{Content: g.text("results.title"), Style: core.Style{Color: core.RGB(colorMuted), FontSize: 15}},
			core.Text{TestID: "results-score", Content: g.text("hud.score", l10n.Param("score", g.round.Score)), Style: core.Style{Color: core.RGB(colorText), FontSize: 30, FontWeight: core.FontWeightBold}},
			core.Text{TestID: "results-best", ContentFunc: func() string {
				if g.newBest.Get() {
					return g.text("results.newBest")
				}
				return g.text("hud.best", l10n.Param("best", g.best.Get()))
			}, Style: core.Style{Color: core.RGB(colorCombo), FontSize: 15}},
		}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
			g.board(0, globalBoard, "board.global"),
			g.board(1, weeklyBoard, "board.weekly"),
		}},
		core.Show{When: func() bool { return g.boards.Get() == boardsRetry }, Then: func(*core.Scope) core.Node {
			return button("retry", g.text("board.retry"), 0x334155, g.sync)
		}},
		core.Show{When: g.saveFailed.Get, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: "save-failed", Content: g.text("save.failed"), Style: core.Style{Color: core.RGB(colorMiss), FontSize: 13, TextAlign: core.TextAlignCenter}}
		}},
		// Play again goes through press, so a tap meant for the round's last moment that lands on it as the results appear does not skip them.
		button("play-again", g.text("results.playAgain"), 0x2563eb, g.press),
	}}
}

func button(id, label string, color uint32, onPress func()) core.Node {
	return base.Button{TestID: id, Label: label, OnPress: func(core.PressEvent) { onPress() }, Style: core.Style{Background: core.RGB(color), CornerRadius: 10, Padding: core.Symmetric(12, 16), AlignItems: core.AlignCenter}, Children: []core.Node{
		core.Text{Content: label, Style: core.Style{Color: core.RGB(colorText), FontWeight: core.FontWeightBold}},
	}}
}

// board is the panel of the board name, the i-th of boards: its top entries with the player's highlighted, and the player's own rank below them when it is outside them, or the loading or retry state.
func (g *leagueGame) board(i int, name, title string) core.Node {
	return core.View{TestID: "board-" + name, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Background: core.RGB(colorPanel), CornerRadius: 10, Padding: core.All(10), Gap: 2}, Children: []core.Node{
		core.Text{Content: g.text(title), Style: core.Style{Color: core.RGB(colorText), FontSize: 14, FontWeight: core.FontWeightBold, Margin: core.Edges{Bottom: 4}}},
		core.Dynamic(func(*core.Scope) core.Node {
			switch g.boards.Get() {
			case boardsLoading:
				return note(name+"-status", g.text("board.loading"))
			case boardsRetry:
				return note(name+"-status", g.text("board.offline"))
			}
			res := g.standings.Get()
			if i >= len(res.Standings) {
				return note(name+"-status", g.text("board.offline"))
			}
			s := res.Standings[i]
			if len(s.Top) == 0 {
				return note(name+"-status", g.text("board.empty"))
			}
			rows := make([]core.Node, 0, len(s.Top)+1)
			inTop := false
			for _, e := range s.Top {
				mine := e.Account == res.Account
				inTop = inTop || mine
				rows = append(rows, g.row(fmt.Sprintf("%s-rank-%d", name, e.Rank), e, mine))
			}
			if s.Ranked && !inTop {
				rows = append(rows, core.View{Style: core.Style{Height: core.Pt(1), Background: core.RGB(colorTrack), Margin: core.Edges{Top: 2, Bottom: 2}}})
				rows = append(rows, g.row(name+"-own", s.Own, true))
			}
			return core.View{Style: core.Style{Gap: 2}, Children: rows}
		}),
	}}
}

func note(id, text string) core.Node {
	return core.Text{TestID: id, Content: text, Style: core.Style{Color: core.RGB(colorMuted), FontSize: 12}}
}

// row is one entry of a board: its rank, who holds it, and the score.
func (g *leagueGame) row(id string, e client.Entry, mine bool) core.Node {
	who, color := g.text("board.guest", l10n.Param("id", shortID(e.Account))), core.RGB(colorMuted)
	if mine {
		who, color = g.text("board.you"), core.RGB(colorCombo)
	}
	style := core.Style{Color: color, FontSize: 12}
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
		core.Text{Content: fmt.Sprintf("%d.", e.Rank), Style: core.Style{Color: color, FontSize: 12, Width: core.Pt(30)}},
		core.Text{Content: who, MaxLines: 1, Style: core.Style{Color: color, FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
		core.Text{Content: fmt.Sprint(e.Score), Style: style},
	}}
}

// shortID is the first four characters of an account ID, upper-cased, enough to tell guests apart on a board.
func shortID(id string) string {
	if len(id) > 4 {
		id = id[:4]
	}
	return strings.ToUpper(id)
}
