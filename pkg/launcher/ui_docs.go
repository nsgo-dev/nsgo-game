package launcher

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func docsView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	articles := l.ModeDocArticles()
	curDoc, docVer, tocSec := l.CurrentModeDoc()

	// Group articles in declaration order
	var groupOrder []string
	grouped := map[string][]DocArticle{}
	for _, a := range articles {
		if _, ok := grouped[a.Group]; !ok {
			groupOrder = append(groupOrder, a.Group)
		}
		grouped[a.Group] = append(grouped[a.Group], a)
	}

	treeGroups := make([]core.Node, 0, len(groupOrder))
	for _, g := range groupOrder {
		items := grouped[g]
		itemNodes := make([]core.Node, 0, len(items)+1)
		itemNodes = append(itemNodes, core.Text{
			Content: g,
			Style:   core.Style{Padding: core.Edges{Left: 10, Right: 10, Bottom: 6}, FontSize: 12, FontWeight: 500, Color: colMuted},
		})
		for _, it := range items {
			art := it
			active := art.ID == curDoc.ID
			itemNodes = append(itemNodes, navItemBtn("doc-nav-"+art.File, art.Title, nil, active, 32, func() {
				l.SelectModeDoc(art.ID)
			}))
		}
		treeGroups = append(treeGroups, core.View{Style: core.Style{Gap: 2}, Children: itemNodes})
	}

	// Center article
	var article core.Node
	if !isAppMode && curDoc.ID == "快速开始" {
		copied := l.CopiedTarget()
		c1Lbl := l.tr("复制", "Copy")
		if copied == "c1" {
			c1Lbl = l.tr("已复制", "Copied")
		}
		c2Lbl := l.tr("复制", "Copy")
		if copied == "c2" {
			c2Lbl = l.tr("已复制", "Copied")
		}
		cmd1 := "go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame\ncd mygame\ngo tool nsgo dev"
		cmd2 := "go tool nsgo dev -target web"

		article = core.View{
			TestID: "doc-article-quickstart",
			Style:  core.Style{FlexGrow: 4, FlexBasis: core.Pt(480), MinWidth: core.Pt(0), Padding: core.Edges{Top: 8, Right: 24, Bottom: 32, Left: 24}, Gap: 18},
			Children: []core.Node{
				core.Text{Content: "入门 / 快速开始", Style: core.Style{FontSize: 13, Color: colMuted}},
				core.Text{Content: "快速开始", Style: core.Style{FontSize: 26, FontWeight: 600, Color: colText}},
				core.Text{Content: curDoc.Intro, Style: core.Style{FontSize: 15, LineHeight: 26, Color: colBody}},
				core.Text{Content: "环境要求", Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText, Padding: core.Edges{Top: 8}}},
				core.View{
					Style: core.Style{Padding: core.Edges{Left: 12}, Gap: 6},
					Children: []core.Node{
						core.Text{Content: "• Go 1.27 或更高版本", Style: core.Style{FontSize: 14, Color: colBody}},
						core.Text{Content: "• NSGo v0.4.0 或更高版本，新项目通过 go tool nsgo 运行它", Style: core.Style{FontSize: 14, Color: colBody}},
						core.Text{Content: "• iOS 构建需要 macOS 和 Xcode", Style: core.Style{FontSize: 14, Color: colBody}},
						core.Text{Content: "• 在 Android 真机或模拟器上运行需要 adb", Style: core.Style{FontSize: 14, Color: colBody}},
					},
				},
				core.Text{Content: "在项目里运行 go tool nsgo doctor，可以查看这台机器装了哪些工具链。", Style: core.Style{FontSize: 14, LineHeight: 24, Color: colBody}},
				core.Text{Content: "创建项目", Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText, Padding: core.Edges{Top: 8}}},
				core.Text{Content: "用 game 命令的 new 子命令创建项目，它会把起始模板写进一个新目录。加上 -template 可以从 27 种游戏类型里选一个模板。", Style: core.Style{FontSize: 14, LineHeight: 24, Color: colBody}},
				docCodeBlock("doc-copy-1", l.tr("终端", "Terminal"), cmd1, c1Lbl, func() { l.CopySnippet("c1", cmd1) }),
				core.Text{Content: "起始项目包含一个动画精灵、点击计分和测试。项目设置写在 game.yaml 里。", Style: core.Style{FontSize: 14, LineHeight: 24, Color: colBody}},
				core.Text{Content: "在浏览器里运行", Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText, Padding: core.Edges{Top: 8}}},
				core.Text{Content: "同一份代码可以直接编译成 WebAssembly，保存文件时自动热重载。", Style: core.Style{FontSize: 14, LineHeight: 24, Color: colBody}},
				docCodeBlock("doc-copy-2", l.tr("终端", "Terminal"), cmd2, c2Lbl, func() { l.CopySnippet("c2", cmd2) }),
				// Related Cave Run example card
				core.View{
					TestID: "doc-open-caverun",
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Padding:      core.All(12),
						Gap:          16,
						Background:   colSurface,
						BorderWidth:  1,
						BorderColor:  colCardBorder,
						CornerRadius: 6,
						Cursor:       core.CursorPointer,
						Transform:    core.Transform{TranslateY: 0, Scale: 1},
						Transition:   trCard,
						Hover:        cardHoverStyle(2),
						Active:       cardPressStyle(),
					},
					OnPress: func(core.PressEvent) { l.OpenDemo("caverun", 0) },
					Children: []core.Node{
						coverArtCanvas("caverun", 0xE67E22, core.Style{Width: core.Pt(112), Height: core.Pt(63), CornerRadius: 4, FlexShrink: core.Shrink(0)}),
						core.View{
							Style: core.Style{FlexGrow: 1, Gap: 2},
							Children: []core.Node{
								core.Text{Content: l.tr("完整示例", "Full Example"), Style: core.Style{FontSize: 12, Color: colMuted}},
								core.Text{Content: "Cave Run", Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
								core.Text{Content: l.tr("一个能玩的横版平台跳跃，覆盖这篇里的所有内容", "A playable 2D platformer covering everything on this page"), Style: core.Style{FontSize: 13, Color: colSecondary}},
							},
						},
					},
				},
			},
		}
	} else {
		body := []core.Node{
			core.Text{Content: curDoc.Group + " / " + curDoc.Title, Style: core.Style{FontSize: 13, Color: colMuted}},
			core.Text{TestID: "doc-article-title", Content: curDoc.Title, Style: core.Style{FontSize: 26, FontWeight: 600, Color: colText}},
			core.Text{Content: curDoc.Intro, Style: core.Style{FontSize: 15, LineHeight: 26, Color: colBody}},
		}
		if curDoc.Code != "" {
			code := curDoc.Code
			body = append(body, docCodeBlock("doc-copy-other", curDoc.CodeLabel, code, l.tr("复制", "Copy"), func() { l.CopySnippet("other", code) }))
		}
		if !isAppMode {
			body = append(body, core.Text{Content: "nsgo-game/docs/public/en/" + curDoc.File, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}})
		} else {
			body = append(body, core.Text{Content: "nsgo/docs/" + curDoc.File, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}})
		}
		article = core.View{
			TestID:   "doc-article-other",
			Style:    core.Style{FlexGrow: 4, FlexBasis: core.Pt(480), MinWidth: core.Pt(0), Padding: core.Edges{Top: 8, Right: 24, Bottom: 32, Left: 24}, Gap: 18},
			Children: body,
		}
	}

	cols := []core.Node{
		core.View{Style: core.Style{Width: core.Pt(210), FlexShrink: core.Shrink(0), Gap: 18}, Children: treeGroups},
		article,
	}
	if !isAppMode && curDoc.ID == "快速开始" {
		tocItems := [][2]string{{"s1", "环境要求"}, {"s2", "创建项目"}, {"s3", "在浏览器里运行"}}
		tocNodes := []core.Node{
			core.Text{Content: l.tr("本页内容", "On This Page"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted}},
		}
		for _, it := range tocItems {
			id, lbl := it[0], it[1]
			on := tocSec == id
			bar, fg := colFieldRim, colSecondary
			if on {
				bar, fg = colAccent, colText
			}
			tocNodes = append(tocNodes, core.View{
				TestID: "doc-toc-" + id,
				Style: core.Style{
					Padding:      core.Edges{Top: 4, Bottom: 4, Left: 12, Right: 8},
					Borders:      core.Edges{Left: 2},
					BorderColor:  bar,
					CornerRadius: 4,
					Cursor:       core.CursorPointer,
					Transition:   trFast,
					Hover:        &core.Style{Background: colNavHover},
					Active:       rowPressStyle(),
				},
				OnPress: func(core.PressEvent) { l.SetDocTOC(id) },
				Children: []core.Node{
					core.Text{Content: lbl, Style: core.Style{FontSize: 13, Color: fg}},
				},
			})
		}
		cols = append(cols, core.View{Style: core.Style{Width: core.Pt(170), FlexShrink: core.Shrink(0), Padding: core.Edges{Top: 8}, Gap: 8}, Children: tocNodes})
	}

	return core.View{
		TestID: "view-docs",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			// Docs header bar
			core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         16,
					Padding:     core.Edges{Bottom: 16},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colBorder,
				},
				Children: []core.Node{
					core.Text{
						Content: func() string {
							if isAppMode {
								return l.tr("NSGo 文档", "NSGo Docs")
							}
							return l.tr("文档", "Docs")
						}(),
						Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText},
					},
					ui.Select[string]{
						TestID: "doc-version-select",
						Value:  func() string { return docVer },
						Options: func() []ui.Option[string] {
							if l.IsSeeded() {
								return []ui.Option[string]{
									{Value: "NSGo v0.5.0（默认引擎）", Label: "NSGo v0.5.0（默认引擎）"},
									{Value: "v0.5.1-nightly.20261207", Label: "v0.5.1-nightly.20261207"},
									{Value: "v0.3.4", Label: "v0.3.4"},
								}
							}
							engs := selectPriorityEngines(l.Engines(), l.DefaultEngineID(), 5)
							opts := make([]ui.Option[string], 0, len(engs)+1)
							seen := map[string]bool{}
							for _, e := range engs {
								val := "NSGo " + e.Version
								lbl := "NSGo " + shortEngineVersion(e.Version)
								if e.ID == l.DefaultEngineID() {
									lbl += "（" + l.tr("默认", "Default") + "）"
								}
								seen[val] = true
								opts = append(opts, ui.Option[string]{Value: val, Label: lbl})
							}
							if docVer != "" && !seen[docVer] {
								opts = append([]ui.Option[string]{{Value: docVer, Label: docVer}}, opts...)
							}
							if len(opts) == 0 {
								dv := "NSGo " + l.DefaultEngineVersion()
								opts = []ui.Option[string]{{Value: dv, Label: dv}}
							}
							return opts
						}(),
						OnChange: func(v string) { l.SetDocVersion(v) },
						Style: core.Style{
							Width:        core.Pt(250),
							Height:       core.Pt(34),
							Background:   colField,
							BorderColor:  colFieldRim,
							CornerRadius: 6,
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							statusDot(colAccent, 8),
							core.Text{
								Content: func() string {
									if !l.IsSeeded() && !l.HasLiveDocs() {
										return l.tr("内置离线参考文档", "Built-in offline reference")
									}
									return l.tr("已下载，可离线阅读", "Downloaded for offline reading")
								}(),
								Style: core.Style{FontSize: 12, Color: colSecondary},
							},
						},
					},
				},
			},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 12}, Children: cols},
		},
	}
}

func docCodeBlock(testID, label, code, copyLabel string, onCopy func()) core.Node {
	return core.View{
		Style: core.Style{
			Background:   colSidebar,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 6,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(8, 14),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.Text{Content: label, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
					outlineBtn(testID, copyLabel, colBody, colBtnRim, 26, onCopy),
				},
			},
			core.Text{
				Content: code,
				Style:   core.Style{Padding: core.Symmetric(14, 16), FontFamily: monoFont, FontSize: 13, LineHeight: 22, Color: colBody},
			},
		},
	}
}
