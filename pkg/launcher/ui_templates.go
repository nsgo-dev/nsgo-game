package launcher

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
)

func templatesView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	activeCat := l.TemplateCategory()
	allCount := len(l.ModeTemplates())
	cardsData := l.FilteredModeTemplates()

	var tabs [][2]string
	if isAppMode {
		tabs = [][2]string{
			{"all", l.tr("全部", "All")},
			{"go", l.tr("Go 原生", "Go Native")},
			{"tsx", "TSX"},
			{"desktop", l.tr("桌面", "Desktop")},
			{"fullstack", l.tr("全栈", "Full-Stack")},
		}
	} else {
		tabs = [][2]string{
			{"all", l.tr("全部", "All")},
			{"2d", "2D"},
			{"3d", "3D"},
			{"net", l.tr("联网", "Online")},
			{"mobile", l.tr("移动 / 竖屏", "Mobile / Portrait")},
		}
	}
	tabNodes := make([]core.Node, 0, len(tabs))
	for _, t := range tabs {
		id, lbl := t[0], t[1]
		on := activeCat == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
		}
		tabNodes = append(tabNodes, studioBtn("tpl-tab-"+id, lbl, nil, bg, fg, colClear, 30, 12, 13, 500, func() {
			l.SetTemplateCategory(id)
		}))
	}

	cards := make([]core.Node, 0, len(cardsData))
	for _, t := range cardsData {
		tpl := t
		title, desc, tags := localizedTemplate(tpl, l.Language() == LanguageEN)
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
				MinWidth:     core.Pt(0),
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 8,
				Overflow:     core.Hidden,
				Transform:    core.Transform{TranslateY: 0},
				Transition:   trCard,
				Hover:        cardHoverStyle(2),
			},
			Children: []core.Node{
				// Schematic preview banner
				core.View{
					Style: core.Style{
						Position:    core.Relative,
						Width:       core.Pct(100),
						Height:      core.Pt(168),
						Borders:     core.Edges{Bottom: 1},
						BorderColor: colCardBorder,
						Overflow:    core.Hidden,
					},
					Children: []core.Node{
						templatePreviewCanvas(tpl, core.Style{Width: core.Pct(100), Height: core.Pct(100)}),
						core.View{
							Style: core.Style{
								Position:     core.Absolute,
								Left:         core.Pt(10),
								Bottom:       core.Pt(10),
								Padding:      core.Symmetric(2, 8),
								CornerRadius: 4,
								Background:   core.RGBA(0x0B0D12, 0.78),
							},
							Children: []core.Node{
								core.Text{Content: tpl.Tags, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colWhite}},
							},
						},
					},
				},
				// Card body
				core.View{
					Style: core.Style{
						FlexGrow: 1,
						Padding:  core.Edges{Top: 14, Right: 16, Bottom: 14, Left: 16},
						Gap:      6,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 8},
							Children: []core.Node{
								core.Text{Content: title, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
								core.Text{Content: tpl.ID, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: func() core.Color {
									if tpl.Kind == ProjectKindApp {
										return colLive
									}
									return colAccentText
								}()}},
							},
						},
						core.Text{Content: desc, Style: core.Style{FlexGrow: 1, FontSize: 13, LineHeight: 19, Color: colSecondary}},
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
				},
			},
		})
	}

	pageTitle := l.tr("游戏模板", "Game Templates")
	pageMeta := fmt.Sprintf("%d %s · nsgo-game/template", allCount, l.tr("个", "templates"))
	if isAppMode {
		pageTitle = l.tr("应用模板", "App Templates")
		pageMeta = fmt.Sprintf("%d %s · nsgo init", allCount, l.tr("个", "templates"))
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
							core.Text{Content: pageTitle, Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
							core.Text{
								TestID:  "templates-count",
								Content: pageMeta,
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
			core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))", Gap: 12}, Children: cards},
		},
	}
}
