package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// The native controls' colors.
var (
	colorPanel     = core.RGBA(0x24173f, 0.96)
	colorText      = core.RGB(0xfaf5ff)
	colorTextDim   = core.RGB(0xc4b5fd)
	colorButton    = core.RGB(0x3b2a6b)
	colorPrimary   = core.RGB(0xdb2777)
	colorHighlight = core.RGB(0xfef08a)
	colorStar      = core.RGB(0xfde047)
	colorPath      = core.RGBA(0xc4b5fd, 0.35)
)

const (
	// nodeSize is the side of a level's button on the map.
	nodeSize = 60
	// mapSway is how far, as a fraction of the map's half width, the path swings left and right.
	mapSway = 0.62
)

// view is the game's whole tree: the map or the level being played, a notice line when there is one, and the dialog over them.
func (g *gemGame) view() core.Node {
	children := []core.Node{
		core.Show{
			When: func() bool { return g.screen.Get() == screenPlay },
			Then: func(*core.Scope) core.Node { return g.playView() },
			Else: func(*core.Scope) core.Node { return g.mapView() },
		},
		core.Show{
			When: func() bool { return g.notice.Get() != "" },
			Then: func(*core.Scope) core.Node { return g.noticeView() },
		},
	}
	// One Show per dialog, so going from one dialog straight to another builds the new one.
	for d := dialogStart; d <= dialogLost; d++ {
		children = append(children, core.Show{
			When: func() bool { return g.dialog.Get() == d },
			Then: func(*core.Scope) core.Node { return g.dialogView(d) },
		})
	}
	children = append(children,
		g.captionsView(g.cx),
		g.settingsView(),
		gameui.CreditsOverlay(g.cx, gameui.CreditsOverlayConfig{
			View:     g.creditsView.Get,
			OnChange: g.creditsView.Set,
			Credits:  g.appCredits(),
		}),
		core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
	)
	return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: colorBackground}, Children: children}
}

// pages are the map's pack pages, of which the one turned to shows.
func (g *gemGame) pages() []core.Node {
	var nodes []core.Node
	for p := range g.data.Manifest.Packs {
		nodes = append(nodes, core.Show{
			When: func() bool { return g.page.Get() == p },
			Then: func(*core.Scope) core.Node { return g.pageView(p) },
		})
	}
	return nodes
}

// starText returns n of three stars as filled and empty star characters.
func starText(n int) string {
	n = min(max(n, 0), 3)
	return strings.Repeat("★", n) + strings.Repeat("☆", 3-n)
}

// clock formats a wait as minutes and seconds, such as 19:05.
func clock(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// livesText is the lives counter: how many, and while below full, the wait for the next.
func livesText(m metaState) string {
	if m.Lives >= m.MaxLives {
		return fmt.Sprintf("♥ %d  Full", m.Lives)
	}
	return fmt.Sprintf("♥ %d  +1 in %s", m.Lives, clock(m.NextLife))
}

// walletView is the row of lives and coins above the map, with the Settings button.
func (g *gemGame) walletView() core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, Gap: 12},
		Children: []core.Node{
			core.Text{TestID: "lives", ContentFunc: func() string { return livesText(g.meta.Get()) }, Style: core.Style{Color: colorText, FontSize: 17, FontWeight: core.FontWeightSemibold}},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					core.Text{TestID: "coins", ContentFunc: func() string { return fmt.Sprintf("● %d", g.meta.Get().Coins) }, Label: "Coins", Style: core.Style{Color: colorStar, FontSize: 17, FontWeight: core.FontWeightSemibold}},
					g.button("title-settings", "Settings", false, nil, nil, g.openSettings),
					base.Button{
						TestID:   "open-about",
						Label:    "About",
						OnPress:  func(core.PressEvent) { g.creditsView.Set(gameui.CreditsOverlayAbout) },
						Style:    core.Style{Background: colorButton, CornerRadius: 8, Padding: core.Symmetric(4, 10)},
						Children: []core.Node{core.Text{Content: "About", Style: core.Style{Color: colorText, FontSize: 13, FontWeight: core.FontWeightSemibold}}},
					},
				},
			},
		},
	}
}

// mapView is the level map: the lives and coins, the pack shown with buttons to turn to the others, and its levels as stops on a winding path, first at the bottom.
func (g *gemGame) mapView() core.Node {
	packs := g.data.Manifest.Packs
	return core.View{
		Style: core.Style{FlexGrow: 1, Padding: core.All(16), PaddingEnv: core.EnvAll(core.EnvSafeArea), Gap: 12},
		Children: []core.Node{
			g.walletView(),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				Children: []core.Node{
					g.iconButton("pack-prev", "Previous pack", "◀", func() bool { return g.page.Get() == 0 }, func() { g.turnPage(-1) }),
					core.Text{
						TestID: "pack-title",
						Role:   core.RoleHeader,
						ContentFunc: func() string {
							_ = g.saved.Get()
							p := packs[g.page.Get()]
							t, _ := g.player.progress.PackTotalsFor(g.data.Manifest, p.ID)
							return fmt.Sprintf("%s  ★ %d/%d", p.LocalizedName("en"), t.EarnedStars, t.MaxStars)
						},
						Style: core.Style{Color: colorText, FontSize: 22, FontWeight: core.FontWeightBold},
					},
					g.iconButton("pack-next", "Next pack", "▶", func() bool { return g.page.Get() >= len(packs)-1 }, func() { g.turnPage(1) }),
				},
			},
			core.View{
				Style:    core.Style{FlexGrow: 1},
				Children: g.pages(),
			},
		},
	}
}

// stop returns where the k-th of n stops of a pack's path sits, as percentages of the map area: the first at the bottom, swinging left and right on the way up.
func stop(k, n int) (x, y float32) {
	t := float32(k) / float32(max(n-1, 1))
	return 50 + 50*mapSway*sin(float32(k)*1.1), 92 - 84*t
}

// pageView is one pack's stretch of the map: the path drawn under its levels' buttons.
func (g *gemGame) pageView(page int) core.Node {
	pack := g.data.Manifest.Packs[page]
	n := len(pack.Levels)
	nodes := []core.Node{
		core.Canvas{
			Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
			Draw: func(d *core.Drawing, size core.Size) {
				d.SetStrokeColor(colorPath).SetLineWidth(10).SetLineCap(core.CapRound).BeginPath()
				for k := range n {
					x, y := stop(k, n)
					px, py := float32(size.Width)*x/100, float32(size.Height)*y/100
					if k == 0 {
						d.MoveTo(px, py)
					} else {
						d.LineTo(px, py)
					}
				}
				d.Stroke()
			},
		},
	}
	for k, spec := range pack.Levels {
		nodes = append(nodes, g.levelNode(g.data.index(spec.ID), k, n))
	}
	return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}, Children: nodes}
}

// levelNode is the map's button for the level at map index i, the k-th stop of its pack's n.
func (g *gemGame) levelNode(i, k, n int) core.Node {
	id := g.data.Order[i]
	name := g.data.spec(id).LocalizedName("en")
	stars := func() int { _ = g.saved.Get(); _ = g.meta.Get(); return g.player.progress.Stars(id) }
	locked := func() bool { _ = g.saved.Get(); _ = g.meta.Get(); return !g.unlocked(i) }
	x, y := stop(k, n)
	return base.Button{
		TestID: "level-" + id,
		LabelFunc: func() string {
			if locked() {
				return fmt.Sprintf("Level %d, %s, locked", i+1, name)
			}
			return fmt.Sprintf("Level %d, %s, %d of 3 stars", i+1, name, stars())
		},
		Disabled: locked,
		Selected: func() bool { return g.mapCursor.Get() == i },
		OnPress:  func(core.PressEvent) { g.openStart(i) },
		Style: core.Style{
			Position:       core.Absolute,
			Left:           core.Pct(x),
			Top:            core.Pct(y),
			Margin:         core.Edges{Left: -nodeSize / 2, Top: -nodeSize / 2},
			Width:          core.Pt(nodeSize),
			Height:         core.Pt(nodeSize),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     colorPrimary,
			CornerRadius:   nodeSize / 2,
			BorderWidth:    3,
			BorderColor:    colorPanel,
			Selected:       &core.Style{BorderColor: colorHighlight},
			Disabled:       &core.Style{Background: colorButton},
			Active:         &core.Style{Opacity: core.Alpha(0.8)},
		},
		Children: []core.Node{
			core.Text{Content: fmt.Sprint(i + 1), Style: core.Style{Color: colorText, FontSize: 20, FontWeight: core.FontWeightBold}},
			core.Text{
				TestID: "level-" + id + "-stars",
				ContentFunc: func() string {
					if locked() {
						return "🔒"
					}
					return starText(stars())
				},
				Style: core.Style{Color: colorStar, FontSize: 11},
			},
		},
	}
}

// playView is a level being played: the board on a Canvas that hears presses and swipes, the level's counters above it, and its buttons below.
func (g *gemGame) playView() core.Node {
	surface := core.View{
		TestID: "board",
		Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
		OnLayout: func(b core.Bounds) {
			g.viewSize = b.Size
		},
		// The board is no Tab stop: keys and controllers play through the actions and the cursor. Keyboard and assistive presses land at the view's origin, which is not a cell the player chose, so they are ignored.
		NoFocus: true,
		OnPressDown: func(ev core.PressEvent) {
			if !ev.Keyboard {
				g.pressAt(ev.Position)
			}
		},
		Children: []core.Node{
			core.Canvas{
				TestID:              "board-canvas",
				ResolutionScaleFunc: g.canvasScale.Get,
				SamplingFunc:        g.canvasSampling.Get,
				LabelFunc: func() string {
					h := g.hud.Get()
					return fmt.Sprintf("Board: %d moves left, score %d, %s", h.Moves, h.Score, h.Goals)
				},
				Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw:  g.draw,
			},
		},
	}
	g.gestures.Attach(&surface)
	return core.View{
		Style: core.Style{FlexGrow: 1},
		Children: []core.Node{
			surface,
			g.hudView(),
			g.barView(),
		},
	}
}

// pressAt is a press on the board view at p, by touch or the mouse.
func (g *gemGame) pressAt(p core.Point) {
	if g.play == nil {
		return
	}
	b := g.play.board
	if c, ok := layoutFor(g.viewSize, b.Width(), b.Height()).cellAt(p, b.Width(), b.Height()); ok {
		g.pressCell(c)
	}
}

// hudView shows the level's name, the moves left, the score and each goal's progress.
func (g *gemGame) hudView() core.Node {
	counter := func(id string, text func() string) core.Node {
		return core.Text{TestID: id, ContentFunc: text, Style: core.Style{Color: colorText, FontSize: 16, FontWeight: core.FontWeightSemibold}}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(0),
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Padding:    core.All(14),
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
			Gap:        6,
			AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.Text{
				TestID: "level-name",
				ContentFunc: func() string {
					_ = g.hud.Get()
					return fmt.Sprintf("%d. %s", g.data.index(g.play.id)+1, g.play.spec.LocalizedName("en"))
				},
				Style: core.Style{Color: colorText, FontSize: 20, FontWeight: core.FontWeightBold},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 20},
				Children: []core.Node{
					counter("moves", func() string { return fmt.Sprintf("Moves %d", g.hud.Get().Moves) }),
					counter("score", func() string { return fmt.Sprintf("Score %d", g.hud.Get().Score) }),
				},
			},
			counter("goals", func() string { return g.hud.Get().Goals }),
		},
	}
}

// barView is the row of buttons under the board.
func (g *gemGame) barView() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Direction:      core.Row,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
			Padding:        core.All(14),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			g.button("hint", "Hint", false, nil, nil, func() {
				g.idle = hintDelay
				g.hint = nil
			}),
			g.button("pause", "Pause", false, nil, nil, func() { g.openDialog(dialogPause) }),
		},
	}
}

// noticeView is a line over the screen's bottom edge about a save problem or a reshuffle.
func (g *gemGame) noticeView() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style: core.Style{
			Position:   core.Absolute,
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Bottom:     core.Pt(barReserve),
			Padding:    core.Symmetric(6, 16),
			PaddingEnv: core.EnvEdges{Left: core.EnvSafeArea, Right: core.EnvSafeArea},
			AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.Text{TestID: "notice", ContentFunc: g.notice.Get, Role: core.RoleAlert, Style: core.Style{Color: colorHighlight, FontSize: 14, Background: colorPanel, Padding: core.Symmetric(6, 12), CornerRadius: 8}},
		},
	}
}

// button is one of the game's native buttons. selected, when set, highlights it as the dialog's cursor does.
func (g *gemGame) button(id, label string, primary bool, disabled, selected func() bool, onPress func()) base.Button {
	bg := colorButton
	if primary {
		bg = colorPrimary
	}
	return base.Button{
		TestID:   id,
		Label:    label,
		Disabled: disabled,
		Selected: selected,
		OnPress: func(ev core.PressEvent) {
			// A focused button owns Enter and Space, which also bind confirm: the press is the button's alone.
			if ev.Keyboard {
				g.actions.Reset()
			}
			onPress()
		},
		Style: core.Style{
			Background:   bg,
			CornerRadius: 12,
			Padding:      core.Symmetric(10, 18),
			BorderWidth:  2,
			BorderColor:  bg,
			Selected:     &core.Style{BorderColor: colorHighlight},
			Active:       &core.Style{Opacity: core.Alpha(0.8)},
			Disabled:     &core.Style{Opacity: core.Alpha(0.4)},
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{Color: colorText, FontSize: 15, FontWeight: core.FontWeightBold}},
		},
	}
}

// iconButton is a small square button showing a symbol, with label for assistive technology.
func (g *gemGame) iconButton(id, label, symbol string, disabled func() bool, onPress func()) base.Button {
	b := g.button(id, label, false, disabled, nil, onPress)
	b.Children = []core.Node{core.Text{Content: symbol, Style: core.Style{Color: colorText, FontSize: 16}}}
	b.Style.Padding = core.Symmetric(8, 12)
	return b
}

// menuItem is one button of a dialog, which the directions highlight and confirm presses.
type menuItem struct {
	id      string
	label   func() string
	primary bool
	enabled func() bool
	// checked, when set, makes the item a toggle such as a booster.
	checked func() bool
	press   func()
}

func always() bool { return true }

// menu returns the shown dialog's buttons.
func (g *gemGame) menu() []menuItem {
	switch g.dialog.GetUntracked() {
	case dialogStart:
		// Play comes first, so confirm on the dialog plays at once.
		items := []menuItem{{id: "play", primary: true, label: func() string {
			_ = g.saved.Get()
			if cost := g.boosterCost(); cost > 0 {
				return fmt.Sprintf("Play  ♥ 1  ● %d", cost)
			}
			return "Play  ♥ 1"
		}, enabled: func() bool { return g.meta.Get().Lives > 0 }, press: g.startLevel}}
		for _, b := range g.data.Economy.Boosters {
			id := b.ID
			checked := func() bool { _ = g.saved.Get(); return slices.Contains(g.chosen, id) }
			items = append(items, menuItem{
				id:      "booster-" + id,
				label:   func() string { return fmt.Sprintf("%s  ● %d", b.Name, b.Price) },
				enabled: func() bool { return checked() || g.boosterCost()+b.Price <= g.meta.Get().Coins },
				checked: checked,
				press:   func() { g.toggleBooster(id) },
			})
		}
		return append(items,
			menuItem{id: "close", label: func() string { return "Map" }, enabled: always, press: func() { g.dialog.Set(dialogNone) }},
		)
	case dialogPause:
		return []menuItem{
			{id: "resume", primary: true, label: func() string { return "Resume" }, enabled: always, press: func() { g.dialog.Set(dialogNone) }},
			{id: "pause-settings", label: func() string { return "Settings" }, enabled: always, press: g.openSettings},
			{id: "give-up", label: func() string { return "Give up" }, enabled: always, press: g.giveUp},
		}
	case dialogOffer:
		c := g.data.Economy.Continue
		return []menuItem{
			{id: "buy-moves", primary: true, label: func() string { return fmt.Sprintf("+%d moves  ● %d", c.Moves, c.Price) }, enabled: func() bool { return g.meta.Get().Coins >= c.Price }, press: g.buyMoves},
			{id: "give-up", label: func() string { return "Give up" }, enabled: always, press: g.giveUp},
		}
	case dialogWon:
		items := []menuItem{}
		if next := g.data.index(g.play.id) + 1; next < len(g.data.Order) {
			items = append(items, menuItem{id: "next", primary: true, label: func() string { return "Next level" }, enabled: func() bool { _ = g.saved.Get(); return g.unlocked(next) }, press: func() { g.showMap(); g.openStart(next) }})
		}
		return append(items,
			menuItem{id: "replay", label: func() string { return "Replay" }, enabled: always, press: g.retry},
			menuItem{id: "map", label: func() string { return "Map" }, enabled: always, press: g.showMap},
		)
	case dialogLost:
		return []menuItem{
			{id: "retry", primary: true, label: func() string { return "Retry" }, enabled: always, press: g.retry},
			{id: "map", label: func() string { return "Map" }, enabled: always, press: g.showMap},
		}
	}
	return nil
}

// dialogView is the shown dialog's card over a dimmed screen: its title and details, and its buttons in a column the directions move through.
func (g *gemGame) dialogView(d dialog) core.Node {
	children := []core.Node{core.Text{TestID: "dialog-title", Content: g.dialogTitle(d), Role: core.RoleHeader, Style: core.Style{Color: colorText, FontSize: 24, FontWeight: core.FontWeightBold}}}
	children = append(children, g.dialogDetails(d)...)
	var buttons []core.Node
	for i, it := range g.menu() {
		label := it.label
		if it.checked != nil {
			label = func() string {
				if it.checked() {
					return "☑ " + it.label()
				}
				return "☐ " + it.label()
			}
		}
		b := g.button(it.id, label(), it.primary, func() bool { return !it.enabled() }, func() bool { return g.menuCursor.Get() == i }, func() {
			g.menuCursor.Set(i)
			it.press()
		})
		b.Label = ""
		b.LabelFunc = label
		b.Children = []core.Node{core.Text{ContentFunc: label, Style: core.Style{Color: colorText, FontSize: 15, FontWeight: core.FontWeightBold}}}
		b.Style.AlignItems = core.AlignCenter
		buttons = append(buttons, b)
	}
	children = append(children, core.View{Style: core.Style{Gap: 8, Margin: core.Edges{Top: 8}, AlignSelf: core.AlignStretch}, Children: buttons})
	return core.View{
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Left:           core.Pt(0),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     core.RGBA(0x000000, 0.5),
			Padding:        core.All(20),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			core.View{
				TestID:   "dialog",
				Role:     core.RoleDialog,
				Label:    g.dialogTitle(d),
				Style:    core.Style{Background: colorPanel, CornerRadius: 18, Padding: core.All(22), Gap: 8, AlignItems: core.AlignCenter, MinWidth: core.Pt(260)},
				Children: children,
			},
		},
	}
}

// dialogTitle is the heading of dialog d.
func (g *gemGame) dialogTitle(d dialog) string {
	switch d {
	case dialogStart:
		i := g.mapCursor.GetUntracked()
		return fmt.Sprintf("Level %d", i+1)
	case dialogPause:
		return "Paused"
	case dialogOffer:
		return "Out of moves"
	case dialogWon:
		return "Level clear"
	case dialogLost:
		return "Level failed"
	}
	return ""
}

// dialogDetails are the lines under dialog d's title.
func (g *gemGame) dialogDetails(d dialog) []core.Node {
	line := func(id string, text func() string, color core.Color, size core.Points) core.Node {
		return core.Text{TestID: id, ContentFunc: text, Style: core.Style{Color: color, FontSize: size}}
	}
	switch d {
	case dialogStart:
		id := g.data.Order[g.mapCursor.GetUntracked()]
		level := g.data.Levels[id]
		var goals []string
		for _, goal := range level.Goals {
			goals = append(goals, goalBrief(level, goal))
		}
		return []core.Node{
			line("start-name", func() string { return g.data.spec(id).LocalizedName("en") }, colorTextDim, 16),
			line("start-goals", func() string { return fmt.Sprintf("%d moves: %s", level.Moves, strings.Join(goals, ", ")) }, colorText, 15),
			line("start-best", func() string { _ = g.saved.Get(); return starText(g.player.progress.Stars(id)) }, colorStar, 22),
			line("start-lives", func() string { return livesText(g.meta.Get()) + fmt.Sprintf("   ● %d", g.meta.Get().Coins) }, colorText, 15),
		}
	case dialogOffer:
		return []core.Node{
			line("offer-goals", func() string { return g.hud.Get().Goals }, colorTextDim, 15),
			line("offer-coins", func() string { return fmt.Sprintf("You have ● %d", g.meta.Get().Coins) }, colorText, 15),
		}
	case dialogWon:
		r := g.outcome.GetUntracked()
		details := []core.Node{
			core.Text{TestID: "result-stars", Content: starText(r.Stars), Label: fmt.Sprintf("%d of 3 stars", r.Stars), Style: core.Style{Color: colorStar, FontSize: 34}},
			line("result-score", func() string { return fmt.Sprintf("Score %d", r.Score) }, colorText, 16),
		}
		if r.Coins > 0 {
			details = append(details, line("result-coins", func() string { return fmt.Sprintf("+● %d", r.Coins) }, colorStar, 15))
		}
		return details
	case dialogLost:
		return []core.Node{line("result-lives", func() string { return livesText(g.meta.Get()) }, colorText, 15)}
	}
	return nil
}
