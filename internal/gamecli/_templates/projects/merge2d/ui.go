package main

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// The native controls' colors.
var (
	colorPanel     = core.RGB(0x203126)
	colorText      = core.RGB(0xf0fdf4)
	colorTextDim   = core.RGB(0xa7c4ad)
	colorButton    = core.RGB(0x2f4a37)
	colorPrimary   = core.RGB(0x16a34a)
	colorCoins     = core.RGB(0xfde047)
	colorEnergy    = core.RGB(0x7dd3fc)
	colorXP        = core.RGB(0xa3e635)
	colorXPTrack   = core.RGB(0x14532d)
	colorHighlight = core.RGB(0xfde68a)
)

// view is the game's whole tree, top to bottom: the counters, the order bar, the board, the hold area, and the bar of the selected item's actions, with a notice line over the board when there is one.
func (g *marketGame) view() core.Node {
	children := []core.Node{
		g.hudView(),
		g.ordersView(),
		g.boardView(),
	}
	if len(g.garden.hold) > 0 {
		children = append(children, g.holdView())
	}
	children = append(children,
		g.barView(),
		g.captionsView(g.cx),
		g.pauseMenu(),
		g.settingsView(),
		gameui.CreditsOverlay(g.cx, gameui.CreditsOverlayConfig{
			View:     g.creditsView.Get,
			OnChange: g.creditsView.Set,
			Credits:  g.appCredits(),
		}),
		core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
	)
	return core.View{
		Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: colorBackground, PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children: children,
	}
}

func (g *marketGame) pauseMenu() core.Node {
	return core.Show{
		When: g.paused.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "pause-menu",
				Style: core.Style{
					Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x0b1510, 0.78),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Background: colorPanel, CornerRadius: 14, Padding: core.All(24), Gap: 12, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Text{Content: "Paused", Style: core.Style{Color: colorText, FontSize: 24, FontWeight: core.FontWeightBold}},
							g.button("resume-button", "Resume", true, nil, func() { g.setPaused(false) }),
							g.button("pause-settings", "Settings", false, nil, g.openSettings),
						},
					},
				},
			}
		},
	}
}

// energyText is the energy counter: how much, and while below full, the wait for the next.
func energyText(h hudState) string {
	if h.Energy >= h.MaxEnergy {
		return fmt.Sprintf("⚡ %d/%d", h.Energy, h.MaxEnergy)
	}
	return fmt.Sprintf("⚡ %d/%d  +1 in %s", h.Energy, h.MaxEnergy, clock(h.NextEnergy))
}

// xpText is the XP counter: the XP into the level out of what the next one needs, or the total at the last level.
func xpText(h hudState) string {
	if h.NextXP == 0 {
		return fmt.Sprintf("%d XP", h.XP)
	}
	return fmt.Sprintf("%d/%d XP", h.XP-h.LevelXP, h.NextXP-h.LevelXP)
}

// xpFraction is how far the XP bar is filled.
func xpFraction(h hudState) float32 {
	if h.NextXP == 0 {
		return 1
	}
	return float32(h.XP-h.LevelXP) / float32(h.NextXP-h.LevelXP)
}

// hudView is the level with its XP bar, the energy and the coins.
func (g *marketGame) hudView() core.Node {
	text := func(id string, color core.Color, content func() string) core.Node {
		return core.Text{TestID: id, ContentFunc: content, Style: core.Style{Color: color, FontSize: 16, FontWeight: core.FontWeightSemibold}}
	}
	return core.View{
		Style: core.Style{Padding: core.Symmetric(10, 14), Gap: 6},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					text("level", colorText, func() string { return fmt.Sprintf("Level %d", g.hud.Get().Level) }),
					core.View{
						TestID: "xp-bar",
						Role:   core.RoleProgressBar,
						LabelFunc: func() string {
							return "Experience " + xpText(g.hud.Get())
						},
						Style: core.Style{FlexGrow: 1, Height: core.Pt(10), Background: colorXPTrack, CornerRadius: 5},
						Children: []core.Node{
							core.View{StyleFunc: func() core.Style {
								return core.Style{Width: core.Pct(100 * xpFraction(g.hud.Get())), Height: core.Pct(100), Background: colorXP, CornerRadius: 5}
							}},
						},
					},
					text("xp", colorTextDim, func() string { return xpText(g.hud.Get()) }),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
				Children: []core.Node{
					text("energy", colorEnergy, func() string { return energyText(g.hud.Get()) }),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.Text{TestID: "coins", Label: "Coins", ContentFunc: func() string { return fmt.Sprintf("● %d", g.hud.Get().Coins) }, Style: core.Style{Color: colorCoins, FontSize: 16, FontWeight: core.FontWeightSemibold}},
							g.button("pause-button", "Pause", false, nil, func() { g.setPaused(true) }),
							g.button("title-settings", "Settings", false, nil, g.openSettings),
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
			},
		},
	}
}

// ordersView is the order bar: a card per order with its items, its pay and a button that delivers it once the board holds the items.
func (g *marketGame) ordersView() core.Node {
	var cards []core.Node
	for slot := range orderSlots {
		cards = append(cards, g.orderCard(slot))
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.Symmetric(4, 12)}, Children: cards}
}

// slotOrder returns the order in slot, as the controls last saw it.
func (g *marketGame) slotOrder(slot int) (mergegame.Order, bool) {
	return g.data.order(g.hud.Get().Orders[slot])
}

// orderSummary describes an order for assistive technology, such as "2 Sprout, 1 Daisy".
func orderSummary(o mergegame.Order) string {
	var parts []string
	for _, req := range o.Items {
		parts = append(parts, fmt.Sprintf("%d %s", req.Count, itemName(req.Item)))
	}
	return strings.Join(parts, ", ")
}

// orderCard is the card of the order in slot.
func (g *marketGame) orderCard(slot int) core.Node {
	id := func(name string) string { return fmt.Sprintf("%s-%d", name, slot) }
	return core.View{
		TestID: id("order"),
		LabelFunc: func() string {
			o, ok := g.slotOrder(slot)
			if !ok {
				return "No order"
			}
			return "Order: " + orderSummary(o)
		},
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Background: colorPanel, CornerRadius: 12, Padding: core.All(8), Gap: 6, AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.Canvas{
				Style: core.Style{Width: core.Pct(100), Height: core.Pt(40)},
				Draw: func(d *core.Drawing, size core.Size) {
					o, ok := g.slotOrder(slot)
					if !ok {
						return
					}
					n := len(o.Items)
					step := float32(size.Width) / float32(n)
					r := min(step*0.3, float32(size.Height)*0.42)
					for i, req := range o.Items {
						cx := step * (float32(i) + 0.5)
						g.drawItem(d, req.Item, cx-r*0.35, float32(size.Height)/2, r)
						if req.Count > 1 {
							d.SetFillColor(colorText).SetTextAlign(core.TextAlignLeft).SetTextBaseline(core.BaselineMiddle).
								FillText(fmt.Sprintf("×%d", req.Count), cx+r*0.7, float32(size.Height)/2+r*0.5, core.Font{Size: 12, Weight: core.FontWeightBold})
						}
					}
				},
			},
			core.Text{
				TestID: id("pay"),
				ContentFunc: func() string {
					o, ok := g.slotOrder(slot)
					if !ok {
						return ""
					}
					return fmt.Sprintf("● %d  %d XP", o.Coins, o.XP)
				},
				Style: core.Style{Color: colorTextDim, FontSize: 12},
			},
			g.button(id("deliver"), "Deliver", true, func() bool { return !g.hud.Get().Ready[slot] }, func() { g.deliver(slot) }),
		},
	}
}

// boardView is the board on a Canvas, which hears the fingers and the mouse.
func (g *marketGame) boardView() core.Node {
	return core.View{
		TestID: "board",
		Style:  core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		OnLayout: func(b core.Bounds) {
			g.viewSize = b.Size
		},
		OnTouch: g.onTouch,
		Children: []core.Node{
			core.Canvas{
				TestID: "board-canvas",
				LabelFunc: func() string {
					h := g.hud.Get()
					if h.Selected.IsZero() {
						return "Board"
					}
					return "Board, selected: " + itemName(h.Selected)
				},
				Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw:  g.draw,
			},
			core.Show{
				When: func() bool { return g.notice.Get() != "" },
				Then: func(*core.Scope) core.Node { return g.noticeView() },
			},
		},
	}
}

// noticeView is a line over the board's bottom edge about a refused tap, a level reached or a save problem.
func (g *marketGame) noticeView() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		Style:         core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(8), AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 16)},
		Children: []core.Node{
			core.Text{TestID: "notice", ContentFunc: g.notice.Get, Role: core.RoleAlert, Style: core.Style{Color: colorHighlight, FontSize: 14, Background: colorPanel, Padding: core.Symmetric(6, 12), CornerRadius: 8}},
		},
	}
}

// selectedText names the selected item and what it sells for.
func (g *marketGame) selectedText(h hudState) string {
	switch {
	case h.Selected.IsZero():
		return ""
	case h.SelectedGenerator:
		return itemName(h.Selected) + ": tap for an item"
	}
	tier, _ := g.data.Chains.Tier(h.Selected.Chain, h.Selected.Tier)
	return fmt.Sprintf("%s: sells for ● %d", itemName(h.Selected), tier.Value)
}

// holdView is the off-board hold tray: tap an empty slot to stash the selected item, or an occupied slot to put it back on the board.
func (g *marketGame) holdView() core.Node {
	slots := make([]core.Node, 0, len(g.garden.hold)+1)
	slots = append(slots, core.Text{
		TestID:  "hold-label",
		Content: "Hold",
		Style:   core.Style{Color: colorTextDim, FontSize: 13, FontWeight: core.FontWeightSemibold},
	})
	for i := range len(g.garden.hold) {
		slot := i
		slots = append(slots, base.Button{
			TestID: fmt.Sprintf("hold-%d", slot),
			LabelFunc: func() string {
				it := g.hud.Get().Hold[slot]
				if it.IsZero() {
					return fmt.Sprintf("Hold slot %d: empty", slot+1)
				}
				return fmt.Sprintf("Hold slot %d: %s", slot+1, itemName(it))
			},
			Disabled: func() bool {
				h := g.hud.Get()
				return h.Hold[slot].IsZero() && h.Selected.IsZero()
			},
			OnPress: func(ev core.PressEvent) {
				if ev.Keyboard {
					g.actions.Reset()
				}
				g.pressHold(slot)
			},
			Style: core.Style{
				Width:          core.Pt(48),
				Height:         core.Pt(48),
				Background:     colorPanel,
				CornerRadius:   10,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Active:         &core.Style{Opacity: core.Alpha(0.8)},
				Disabled:       &core.Style{Opacity: core.Alpha(0.55)},
			},
			Children: []core.Node{
				core.Canvas{
					Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)},
					Draw: func(d *core.Drawing, size core.Size) {
						h := g.hud.Get()
						it := h.Hold[slot]
						cx, cy := float32(size.Width)/2, float32(size.Height)/2
						r := min(cx, cy) * 0.88
						if it.IsZero() {
							d.SetStrokeColor(colorLockedText).SetLineWidth(1.5).BeginPath().
								RoundRect(cx-r*0.7, cy-r*0.7, r*1.4, r*1.4, r*0.25).Stroke()
							return
						}
						g.drawItem(d, it, cx, cy, r)
						if h.HoldMax[slot] > 0 {
							drawCharges(d, h.HoldCharge[slot], h.HoldMax[slot], cx, cy, r)
						}
					},
				},
			},
		})
	}
	return core.View{
		TestID:   "hold-bar",
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.Symmetric(4, 14)},
		Children: slots,
	}
}

// barView is the selected item's name and value, Hold, Sell, and Undo of the last sale.
func (g *marketGame) barView() core.Node {
	children := []core.Node{
		core.Text{TestID: "selected", ContentFunc: func() string { return g.selectedText(g.hud.Get()) }, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Color: colorText, FontSize: 15}},
	}
	if len(g.garden.hold) > 0 {
		children = append(children, g.button("hold", "Hold", false, func() bool { h := g.hud.Get(); return h.Selected.IsZero() || !h.HoldFree }, func() { g.stashSelected(-1) }))
	}
	children = append(children,
		g.button("sell", "Sell", false, func() bool { h := g.hud.Get(); return h.Selected.IsZero() || h.SelectedGenerator }, g.sellSelected),
		g.button("undo", "Undo sell", false, func() bool { return !g.hud.Get().CanUndo }, g.undoSell),
	)
	return core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 14)},
		Children: children,
	}
}

// button is one of the game's native buttons.
func (g *marketGame) button(id, label string, primary bool, disabled func() bool, onPress func()) base.Button {
	bg := colorButton
	if primary {
		bg = colorPrimary
	}
	return base.Button{
		TestID:   id,
		Label:    label,
		Disabled: disabled,
		OnPress: func(ev core.PressEvent) {
			// A focused button owns Enter and Space, which also bind confirm: the press is the button's alone.
			if ev.Keyboard {
				g.actions.Reset()
			}
			onPress()
		},
		Style: core.Style{
			Background:   bg,
			CornerRadius: 10,
			Padding:      core.Symmetric(8, 14),
			Active:       &core.Style{Opacity: core.Alpha(0.8)},
			Disabled:     &core.Style{Opacity: core.Alpha(0.4)},
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{Color: colorText, FontSize: 14, FontWeight: core.FontWeightBold}},
		},
	}
}
