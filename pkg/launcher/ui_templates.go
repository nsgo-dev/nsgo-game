package launcher

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
)

func templatesView(l *Launcher) core.Node {
	activeCat := l.TemplateCategory()
	allCount := len(l.AllTemplates())
	cardsData := l.FilteredTemplates()

	tabs := [][2]string{
		{"all", l.tr("全部", "All")},
		{"app", "NSGo App"},
		{"2d", "2D"},
		{"3d", "3D"},
		{"net", l.tr("联网", "Online")},
		{"mobile", l.tr("移动 / 竖屏", "Mobile / Portrait")},
	}
	tabNodes := make([]core.Node, 0, len(tabs))
	for _, t := range tabs {
		id, lbl := t[0], t[1]
		on := activeCat == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colWhite
		}
		tabNodes = append(tabNodes, studioBtn("tpl-tab-"+id, lbl, nil, bg, fg, colClear, 30, 12, 13, 500, func() {
			l.SetTemplateCategory(id)
		}))
	}

	cards := make([]core.Node, 0, len(cardsData))
	for _, t := range cardsData {
		tpl := t
		title := tpl.Name
		desc := tpl.Description
		if l.Language() == LanguageEN {
			if tpl.TitleEN != "" {
				title = tpl.TitleEN
			}
			if tpl.SummaryEN != "" {
				desc = tpl.SummaryEN
			}
		}
		refTxt := ""
		if tpl.Reference != "" {
			refTxt = l.tr("示例游戏：", "Reference: ") + tpl.Reference
		}
		btns := make([]core.Node, 0, 2)
		if tpl.DemoID != "" {
			demoID := tpl.DemoID
			btns = append(btns, studioBtn("tpl-demo-"+tpl.ID, l.tr("看示例", "Demo"), nil, colClear, colBody, colClear, 28, 8, 12, 500, func() {
				l.OpenDemo(demoID, 0)
			}))
		}
		btns = append(btns, studioBtn("tpl-create-"+tpl.ID, l.tr("新建", "Create"), nil, colBtn, colText, colBtnRim, 28, 12, 12, 500, func() {
			l.OpenNewProject(tpl.ID)
		}))

		cards = append(cards, core.View{
			TestID: "tpl-card-" + tpl.ID,
			Style: core.Style{
				Width:        core.Pt(320),
				Padding:      core.Edges{Top: 18, Right: 18, Bottom: 16, Left: 18},
				Gap:          8,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 6,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 12},
					Children: []core.Node{
						core.Text{Content: title, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
						core.Text{Content: tpl.Tags, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
					},
				},
				core.Text{Content: tpl.ID, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: func() core.Color {
					if tpl.Kind == ProjectKindApp {
						return colLive
					}
					return colAccentText
				}()}},
				core.Text{Content: desc, Style: core.Style{FlexGrow: 1, FontSize: 13, LineHeight: 20, Color: colSecondary}},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Top: 6}, Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.Text{Content: refTxt, Style: core.Style{FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail}},
							},
						},
						core.View{Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.Shrink(0)}, Children: btns},
					},
				},
			},
		})
	}

	return core.View{
		TestID: "view-templates",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10},
						Children: []core.Node{
							core.Text{Content: l.tr("模板", "Templates"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
							core.Text{
								TestID:  "templates-count",
								Content: fmt.Sprintf("%d %s · nsgo-game/template · nsgo init", allCount, l.tr("个", "templates")),
								Style:   core.Style{FontSize: 13, Color: colMuted},
							},
						},
					},
					core.View{
						Style: core.Style{
							Direction:    core.Row,
							Gap:          4,
							Padding:      core.All(4),
							Background:   colSurface,
							BorderWidth:  1,
							BorderColor:  colCardBorder,
							CornerRadius: 6,
						},
						Children: tabNodes,
					},
				},
			},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12}, Children: cards},
		},
	}
}
