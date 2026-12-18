package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// Colors of the HUD and menus.
var (
	textColor  = core.RGB(0xf8fafc)
	mutedColor = core.RGB(0x94a3b8)
	panelColor = core.RGBA(0x0f172a, 0.9)
	scrimColor = core.RGBA(0x0b1020, 0.6)
	accent     = core.RGB(0x7c3aed)
	xpColor    = core.RGB(0x38bdf8)
)

// hudState is what the HUD shows, copied from the run after every step.
type hudState struct {
	seconds, level, xp, xpNeeded, kills int
	hp, maxHP                           int
	boss                                string
	bossHP                              float32
}

// hudOf reads the HUD's state from w.
func hudOf(w *world) hudState {
	h := hudState{
		seconds:  int(w.elapsed / time.Second),
		level:    w.level,
		xp:       w.xp,
		xpNeeded: w.xpNeeded(),
		kills:    w.kills,
		hp:       int(w.hero.hp + 0.5),
		maxHP:    int(w.hero.maxHP),
	}
	if b := w.boss; b != nil && !b.dead {
		h.boss = b.kind.Name
		h.bossHP = max(0, b.hp/b.kind.HP)
	}
	return h
}

// clock writes seconds as minutes and seconds.
func clock(seconds int) string { return fmt.Sprintf("%d:%02d", seconds/60, seconds%60) }

// fill is the style of a view laid over the whole of its parent.
func fill() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}

// hudView is the top of the screen during a run: the experience bar with the level, the time and the kills beside a pause button, and the boss's name and health while it fights. Touches outside the button pass through to the stick.
func (g *survivors) hudView() core.Node {
	xpBar := core.View{
		TestID:        "xp-bar",
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Height: core.Pt(6), Background: core.RGBA(0x1e293b, 0.9), CornerRadius: 3, Direction: core.Row},
		Children: []core.Node{core.View{StyleFunc: func() core.Style {
			h := g.hud.Get()
			return core.Style{Width: core.Pct(100 * float32(h.xp) / float32(max(1, h.xpNeeded))), Background: xpColor, CornerRadius: 3}
		}}},
	}
	row := core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
		Children: []core.Node{
			hudText("level", 14, func() string { return fmt.Sprintf("Level %d", g.hud.Get().level) }),
			hudText("time", 18, func() string { return clock(g.hud.Get().seconds) }),
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					hudText("kills", 14, func() string { return fmt.Sprintf("Kills %d", g.hud.Get().kills) }),
					button("pause", "Pause", func() { g.setPaused(true) }),
				},
			},
		},
	}
	boss := core.View{
		TestID:        "boss-health",
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Gap: 4, AlignItems: core.AlignCenter},
		Children: []core.Node{
			hudText("boss", 13, func() string { return g.hud.Get().boss }),
			core.View{
				Style: core.Style{Width: core.Pct(70), Height: core.Pt(6), Background: core.RGBA(0x1e293b, 0.9), CornerRadius: 3, Direction: core.Row},
				Children: []core.Node{core.View{StyleFunc: func() core.Style {
					return core.Style{Width: core.Pct(100 * g.hud.Get().bossHP), Background: core.RGB(0xf43f5e), CornerRadius: 3}
				}}},
			},
		},
	}
	return when(func() bool { return g.phase.Get() == phasePlaying }, core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(0),
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Gap:        8,
			Padding:    core.Symmetric(12, 12),
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			xpBar,
			row,
			when(func() bool { return g.hud.Get().boss != "" }, boss),
		},
	})
}

// upgradeText returns what the level-up screen says about one rank more of the upgrade called id: its name, the rank it reaches and what it does.
func (g *survivors) upgradeText(id string, next int) (name, rank, summary string) {
	if w, ok := g.data.weapons.weapon(id); ok {
		rank = fmt.Sprintf("Rank %d", next)
		switch {
		case w.Evolves != "":
			rank = "Evolution"
		case next == 1:
			rank = "New"
		}
		return w.Name, rank, w.Summary
	}
	if p, ok := g.data.weapons.passive(id); ok {
		rank = fmt.Sprintf("Rank %d", next)
		if next == 1 {
			rank = "New"
		}
		return p.Name, rank, p.Summary
	}
	return id, "", ""
}

// levelUpView is the level-up screen: a card for each upgrade on offer, the selected one outlined. A tap or click takes a card, and the arrows or D-pad with confirm, or the number keys, take one too.
func (g *survivors) levelUpView() core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		if g.offer.Get() == 0 {
			return core.Group{}
		}
		var cards []core.Node
		for i, c := range g.run.offer.Choices {
			name, rank, summary := g.upgradeText(c.ID, c.NextRank)
			cards = append(cards, base.Button{
				TestID:  fmt.Sprintf("choice-%d", i),
				Label:   fmt.Sprintf("%s, %s: %s", name, rank, summary),
				OnPress: func(core.PressEvent) { g.choose(i) },
				StyleFunc: func() core.Style {
					border := core.RGBA(0xffffff, 0.08)
					if g.selected.Get() == i {
						border = core.RGB(0xfacc15)
					}
					return core.Style{
						Width:        core.Pt(260),
						MaxWidth:     core.Pct(100),
						Gap:          4,
						Padding:      core.Symmetric(10, 14),
						CornerRadius: 12,
						Background:   core.RGB(0x1e1b4b),
						BorderWidth:  2,
						BorderColor:  border,
						Active:       &core.Style{Opacity: core.Alpha(0.8)},
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Text{Content: name, Style: core.Style{Color: textColor, FontSize: 16, FontWeight: core.FontWeightBold}},
							core.Text{Content: rank, Style: core.Style{Color: core.RGB(0xfacc15), FontSize: 12, FontWeight: core.FontWeightBold}},
						},
					},
					core.Text{Content: summary, Style: core.Style{Color: mutedColor, FontSize: 13}},
				},
			})
		}
		return menu("level-up", append([]core.Node{heading("Level up")}, cards...)...)
	})
}

// menus are the title, pause and summary screens, each over a dimmed arena. The title and pause screens open the settings; the title screen waits behind the first-launch prompt.
func (g *survivors) menus() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style:         fill(),
		Children: []core.Node{
			when(func() bool { return g.phase.Get() == phaseTitle && !g.firstLaunchOpen.Get() }, menu("title-menu",
				heading(Project.Title()),
				core.Text{Content: g.data.stage.Name, Style: core.Style{Color: mutedColor, FontSize: 14}},
				button("start", "Start", g.start),
				button("title-settings", "Settings", g.openSettings),
				button("open-about", "About", func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
			)),
			when(func() bool { return g.phase.Get() == phasePlaying && g.paused.Get() }, menu("pause-menu",
				heading("Paused"),
				button("resume", "Resume", func() { g.setPaused(false) }),
				button("pause-settings", "Settings", g.openSettings),
				button("restart", "Restart", g.start),
				button("pause-about", "About", func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
			)),
			when(func() bool { return g.phase.Get() == phaseEnded }, core.Dynamic(func(*core.Scope) core.Node {
				_ = g.phase.Get()
				return g.summary()
			})),
		},
	}
}

// summary is the end of a run: whether the boss fell, how long the hero lasted, its level and kills, and the weapons and passives it held.
func (g *survivors) summary() core.Node {
	w := g.run
	result := "Victory"
	if w.outcome != won {
		result = "Defeated"
	}
	var held []string
	for _, o := range g.data.upgrades.Options {
		if r := w.drafter.Rank(o.ID); r > 0 && !w.replaced(o.ID) {
			name, _, _ := g.upgradeText(o.ID, r)
			held = append(held, fmt.Sprintf("%s %d", name, r))
		}
	}
	line := func(id, s string) core.Node {
		return core.Text{TestID: id, Content: s, Style: core.Style{Color: mutedColor, FontSize: 14, TextAlign: core.TextAlignCenter}}
	}
	return menu("end-menu",
		core.Text{TestID: "result", Content: result, Style: core.Style{Color: textColor, FontSize: 28, FontWeight: core.FontWeightBold}},
		line("survived", "Survived "+clock(int(min(w.elapsed, w.endAt-endDelay)/time.Second))),
		line("final-level", fmt.Sprintf("Level %d · %d kills", w.level, w.kills)),
		line("held", strings.Join(held, " · ")),
		button("retry", "Play again", g.start),
	)
}

// menu is a centered panel of items over a scrim that keeps the arena from hearing touches.
func menu(id string, items ...core.Node) core.Node {
	return core.View{
		TestID: id,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Left:           core.Pt(0),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     scrimColor,
			Padding:        core.All(16),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					AlignItems:   core.AlignCenter,
					Gap:          12,
					Padding:      core.Symmetric(20, 20),
					CornerRadius: 14,
					Background:   panelColor,
					MaxWidth:     core.Pct(100),
				},
				Children: items,
			},
		},
	}
}

func heading(s string) core.Node {
	return core.Text{Content: s, Style: core.Style{Color: textColor, FontSize: 26, FontWeight: core.FontWeightBold}}
}

func hudText(id string, size core.Points, content func() string) core.Node {
	return core.Text{TestID: id, ContentFunc: content, Style: core.Style{Color: textColor, FontSize: size, FontWeight: core.FontWeightBold}}
}

// button is a native button labeled label that calls onPress.
func button(id, label string, onPress func()) core.Node {
	return base.Button{
		TestID:  id,
		Label:   label,
		OnPress: func(core.PressEvent) { onPress() },
		Style: core.Style{
			Background:   accent,
			CornerRadius: 10,
			Padding:      core.Symmetric(8, 20),
			Active:       &core.Style{Opacity: core.Alpha(0.8)},
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 15, FontWeight: core.FontWeightBold}},
		},
	}
}

// when shows n while cond is true.
func when(cond func() bool, n core.Node) core.Node {
	return core.Show{When: cond, Then: func(*core.Scope) core.Node { return n }}
}
