package launcher

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func demosView(l *Launcher) core.Node {
	if demo, seg, paused, full, ok := l.OpenDemoDetail(); ok {
		return demoDetailView(l, demo, seg, paused, full)
	}
	return demosGridView(l)
}

func demosGridView(l *Launcher) core.Node {
	activeCat := l.DemoCategory()
	demos := l.FilteredDemos()

	cats := []string{"全部", "2D", "3D", "性能"}
	catNodes := make([]core.Node, 0, len(cats))
	for _, c := range cats {
		cat := c
		on := activeCat == cat
		bg, fg, rim := colClear, colSecondary, colFieldRim
		if on {
			bg, fg, rim = colAccent, colWhite, colAccent
		}
		catNodes = append(catNodes, studioBtn("demo-cat-"+cat, cat, nil, bg, fg, rim, 34, 16, 13, 500, func() {
			l.SetDemoCategory(cat)
		}))
	}

	cards := make([]core.Node, 0, len(demos))
	for _, d := range demos {
		demo := d
		cards = append(cards, core.View{
			TestID: "demo-card-" + demo.ID,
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
				core.View{
					Style: core.Style{
						Position:    core.Relative,
						Width:       core.Pct(100),
						Height:      core.Pt(176),
						Background:  colBg,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: colCardBorder,
						Overflow:    core.Hidden,
					},
					Children: []core.Node{
						coverArtCanvas(demo.ID, demo.AccentColor, core.Style{Width: core.Pct(100), Height: core.Pct(100)}),
						core.View{
							Style: core.Style{
								Position:     core.Absolute,
								Left:         core.Pt(12),
								Bottom:       core.Pt(12),
								Padding:      core.Symmetric(3, 8),
								CornerRadius: 4,
								Background:   core.RGBA(0x0B0D12, 0.78),
							},
							Children: []core.Node{
								core.Text{Content: demo.Category, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colWhite}},
							},
						},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, Padding: core.All(16), Gap: 8},
					Children: []core.Node{
						core.Text{Content: demo.Title, Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
						core.Text{Content: demo.Description, Style: core.Style{FontSize: 13, LineHeight: 20, Color: colSecondary}},
						core.Text{Content: demo.Packages, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 16, Right: 16, Bottom: 16}, Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
							Children: []core.Node{
								studioBtn("demo-open-"+demo.ID, l.tr("运行并看源码", "Run & Source"), lucide.Play, colBtn, colText, colBtnRim, 36, 10, 12, 500, func() {
									l.OpenDemo(demo.ID, 0)
								}),
							},
						},
						core.View{
							Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
							Children: []core.Node{
								studioBtn("demo-tpl-"+demo.ID, l.tr("新建 · ", "New · ")+demo.TemplateID, nil, colAccent, colWhite, colClear, 36, 10, 12, 600, func() {
									l.OpenNewProject(demo.TemplateID)
								}),
							},
						},
					},
				},
			},
		})
	}

	return core.View{
		TestID: "view-demos",
		Style:  core.Style{Gap: 24},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10},
				Children: []core.Node{
					core.Text{Content: l.tr("示例", "Examples"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
					core.Text{Content: "nsgo-game/examples", Style: core.Style{FontSize: 13, Color: colMuted}},
				},
			},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: catNodes},
			core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))", Gap: 20}, Children: cards},
		},
	}
}

func demoDetailView(l *Launcher, demo Demo, seg int, paused, full bool) core.Node {
	runTxt := l.tr("运行中 · 60 fps", "Running · 60 fps")
	runCol := colLive
	pauseIcon := lucide.Pause
	if !l.IsSeeded() {
		if l.RunningDemoID() == demo.ID {
			runTxt = l.tr("原生进程运行中 (nsgo dev)", "Native process running (nsgo dev)")
			runCol = colLive
		} else {
			runTxt = l.tr("未启动 · 点击「原生运行」启动示例", "Stopped · click Run Native to launch")
			runCol = colSecondary
		}
	} else if paused {
		runTxt = l.tr("已暂停", "Paused")
		runCol = colWarn
		pauseIcon = lucide.Play
	}

	previewCard := core.View{
		Style: core.Style{
			FlexGrow:     3,
			FlexBasis:    core.Pt(480),
			MinWidth:     core.Pt(0),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Position:    core.Relative,
					Width:       core.Pct(100),
					Height:      core.Pt(380),
					Background:  colBg,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colCardBorder,
					Overflow:    core.Hidden,
				},
				Children: []core.Node{
					coverArtCanvas(demo.ID, demo.AccentColor, core.Style{Width: core.Pct(100), Height: core.Pct(100)}),
					core.View{
						Style: core.Style{
							Position:     core.Absolute,
							Left:         core.Pt(12),
							Top:          core.Pt(12),
							Padding:      core.Symmetric(3, 8),
							CornerRadius: 4,
							Background:   core.RGBA(0x0B0D12, 0.82),
						},
						Children: []core.Node{
							core.Text{TestID: "demo-run-status", Content: runTxt, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: runCol}},
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(12, 16), Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							ui.Button{
								TestID:   "demo-pause-btn",
								Icon:     pauseIcon,
								Label:    l.tr("暂停", "Pause"),
								Variant:  ui.ButtonGhost,
								Color:    func() core.Color { return colBtn },
								Tint:     func() core.Color { return colText },
								Side:     38,
								IconSize: 16,
								Style:    core.Style{CornerRadius: 8, BorderWidth: 1, BorderColor: colBtnRim},
								OnPress:  func() { l.ToggleDemoPause() },
							},
							ui.Button{
								TestID:   "demo-restart-btn",
								Icon:     lucide.RotateCcw,
								Label:    l.tr("重启", "Restart"),
								Variant:  ui.ButtonGhost,
								Color:    func() core.Color { return colBtn },
								Tint:     func() core.Color { return colText },
								Side:     38,
								IconSize: 16,
								Style:    core.Style{CornerRadius: 8, BorderWidth: 1, BorderColor: colBtnRim},
								OnPress:  func() { l.RestartDemo() },
							},
							ui.Button{
								TestID:   "demo-full-btn",
								Icon:     lucide.Maximize2,
								Label:    l.tr("全屏", "Fullscreen"),
								Variant:  ui.ButtonGhost,
								Color:    func() core.Color { return colBtn },
								Tint:     func() core.Color { return colText },
								Side:     38,
								IconSize: 16,
								Style:    core.Style{CornerRadius: 8, BorderWidth: 1, BorderColor: colBtnRim},
								OnPress:  func() { l.ToggleDemoFullscreen() },
							},
							func() core.Node {
								running := l.RunningDemoID() == demo.ID
								lbl := l.tr("原生运行", "Run Native")
								bg, fg, rim := colAccent, colWhite, colClear
								if running {
									lbl = l.tr("停止运行", "Stop")
									bg, fg, rim = colDangerFill, colWhite, colClear
								}
								return studioBtn("demo-run-native-btn", lbl, lucide.Play, bg, fg, rim, 38, 12, 12, 600, func() {
									l.ToggleDemoProcess(demo.ID)
								})
							}(),
						},
					},
					core.Text{Content: l.tr("高亮代码改动后热重载", "Hot reloads on edit"), Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
				},
			},
		},
	}

	segButtons := make([]core.Node, 0, len(demo.Segments))
	segLabel := ""
	if seg >= 0 && seg < len(demo.Segments) {
		segLabel = demo.Segments[seg]
	}
	for i, lbl := range demo.Segments {
		idx := i
		on := idx == seg
		read := idx < seg
		rowBg, rowFg := colClear, colBody
		dotBg, dotFg := colBtn, colSecondary
		if on {
			rowBg, rowFg = colBtn, colActiveText
			dotBg, dotFg = colAccent, colWhite
		} else if read {
			rowFg = colSecondary
			dotBg, dotFg = core.RGBA(0x2563EB, 0.20), colAccentText
		}
		segButtons = append(segButtons, core.View{
			TestID: fmt.Sprintf("demo-seg-%d", idx),
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(38),
				Padding:      core.Symmetric(0, 10),
				Gap:          10,
				CornerRadius: 8,
				Background:   rowBg,
				Cursor:       core.CursorPointer,
				Transition:   trFast,
				Hover:        &core.Style{Background: colNavHover},
				Active:       rowPressStyle(),
			},
			OnPress: func(core.PressEvent) { l.SetDemoSegment(idx) },
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(20),
						Height:         core.Pt(20),
						CornerRadius:   10,
						Background:     dotBg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
					},
					Children: []core.Node{
						core.Text{Content: fmt.Sprintf("%d", idx+1), Style: core.Style{FontFamily: monoFont, FontSize: 10, Color: dotFg}},
					},
				},
				core.Text{Content: lbl, Style: core.Style{FontSize: 13, Color: rowFg}},
			},
		})
	}

	walkCard := core.View{
		TestID: "demo-walkthrough",
		Style: core.Style{
			FlexGrow:     2,
			FlexBasis:    core.Pt(380),
			MinWidth:     core.Pt(0),
			Background:   colSidebar,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(14, 16),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.Text{Content: l.tr("源码导读", "Source Walkthrough"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
					core.Text{
						TestID:  "demo-walk-progress",
						Content: fmt.Sprintf("%s %d/%d", l.tr("已读", "Read"), seg, len(demo.Segments)),
						Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary},
					},
				},
			},
			core.View{Style: core.Style{Padding: core.All(8), Gap: 2}, Children: segButtons},
			core.View{
				Style: core.Style{
					Margin:       core.Symmetric(0, 12),
					Background:   colBg,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 6,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							JustifyContent: core.JustifySpaceBetween,
							Padding:        core.Symmetric(8, 12),
							Borders:        core.Edges{Bottom: 1},
							BorderColor:    colCardBorder,
						},
						Children: []core.Node{
							core.Text{Content: demo.SourceFile, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
							core.Text{Content: segLabel, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colAccentText}},
						},
					},
					core.Text{
						Content: demo.SourceCode,
						Style:   core.Style{Padding: core.Symmetric(14, 12), FontFamily: monoFont, FontSize: 12, LineHeight: 19, Color: colBody},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Padding: core.All(12), Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{
							secondaryBtn("demo-related-doc", l.tr("相关文档：", "Docs: ")+segLabel, nil, 38, func() {
								l.Navigate(ViewDocs)
							}),
						},
					},
					outlineBtn("demo-next-seg", l.tr("下一段", "Next"), colAccentText, core.RGBA(0x2563EB, 0.50), 38, func() {
						next := seg + 1
						if next >= len(demo.Segments) {
							next = len(demo.Segments) - 1
						}
						l.SetDemoSegment(next)
					}),
				},
			},
		},
	}

	splitKids := []core.Node{previewCard}
	if !full {
		splitKids = append(splitKids, walkCard)
	}

	return core.View{
		TestID: "view-demo-detail",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
						Children: []core.Node{
							ui.Button{
								TestID:   "demo-back-btn",
								Icon:     lucide.ChevronLeft,
								Label:    l.tr("返回 Demo 列表", "Back to examples"),
								Variant:  ui.ButtonGhost,
								Color:    func() core.Color { return colField },
								Tint:     func() core.Color { return colBody },
								Side:     38,
								IconSize: 18,
								Style:    core.Style{CornerRadius: 6, BorderWidth: 1, BorderColor: colFieldRim},
								OnPress:  func() { l.CloseDemo() },
							},
							core.View{
								Style: core.Style{Gap: 2},
								Children: []core.Node{
									core.Text{Content: "Demo / " + demo.Category, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
									core.Text{TestID: "demo-detail-title", Content: demo.Title, Style: core.Style{FontSize: 20, FontWeight: 600, Color: colText}},
								},
							},
						},
					},
					primaryBtn("demo-detail-use-tpl", fmt.Sprintf("%s %s %s", l.tr("用", "New with"), demo.TemplateID, l.tr("模板新建", "template")), nil, 36, func() {
						l.OpenNewProject(demo.TemplateID)
					}),
				},
			},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 20}, Children: splitKids},
		},
	}
}
