package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func libraryGameCover(game LibraryGame, style core.Style) core.Node {
	if game.CoverURL != "" {
		return core.Image{
			Source:     core.Src(game.CoverURL),
			ResizeMode: core.Cover,
			Style:      style,
		}
	}
	return coverArtCanvas(game.ID, game.AccentColor, style)
}

// libraryPageShell mounts the Game Library grid with memoized card covers so live download
// progress ticks only update the downloading card's status, progress bar, and button without
// flickering or remounting cover images.
func libraryPageShell(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	gridKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		games := l.FilteredGames()
		var b strings.Builder
		fmt.Fprintf(&b, "%v|%s|%s|%s|%s|%d|",
			cx.Env().Dark(), l.Theme(), l.Language(), l.LibraryTab(), l.JustPublished(), len(games),
		)
		for _, g := range games {
			b.WriteString(g.ID)
			b.WriteByte(':')
			b.WriteString(g.CoverURL)
			b.WriteByte(',')
		}
		return b.String()
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = gridKey.Get()
		applyPalette(cx.Env().Dark())
		return libraryGridViewLive(cx, rev, l)
	})
}

func libraryView(l *Launcher) core.Node {
	if game, ok := l.SelectedGame(); ok {
		return gameDetailView(l, game)
	}
	return libraryGridView(l)
}

func gameActionSpec(l *Launcher, g LibraryGame) (stateTxt string, stateCol core.Color, actionTxt string, btnBg, btnFg, btnBorder core.Color) {
	switch g.State {
	case GameRunning:
		return l.tr("运行中", "Running"), colLive, l.tr("停止", "Stop"), colClear, colText, colBtnRim
	case GameWeb:
		return l.tr("网页版", "Web"), colSecondary, l.tr("在浏览器中玩", "Play in Browser"), colAccent, colWhite, colAccent
	case GameUpdate:
		return l.tr("有可用更新", "Update available"), colWarn, l.tr("更新", "Update"), colClear, colWarn, core.RGBA(0xFFC14D, 0.50)
	case GameDownloading:
		return fmt.Sprintf("%s · %d%%", l.tr("下载中", "Downloading"), g.Progress), colAccentText, l.tr("暂停", "Pause"), colBtn, colText, colBtnRim
	case GamePaused:
		return fmt.Sprintf("%s · %d%%", l.tr("已暂停", "Paused"), g.Progress), colSecondary, l.tr("继续下载", "Resume"), colBtn, colText, colBtnRim
	case GameNotInstalled:
		return l.tr("未安装", "Not installed"), colSecondary, l.tr("安装", "Install"), colBtn, colText, colBtnRim
	default:
		return l.tr("已安装", "Installed"), colSecondary, l.tr("开始游戏", "Play"), colAccent, colWhite, colAccent
	}
}

func libraryGridView(l *Launcher) core.Node {
	return libraryGridViewLive(nil, nil, l)
}

func libraryGridViewLive(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	activeTab := l.LibraryTab()
	games := l.FilteredGames()
	justPub := l.JustPublished()

	tabSpecs := [][2]string{
		{"all", l.tr("全部", "All")},
		{"installed", l.tr("已安装", "Installed")},
		{"mine", l.tr("我发布的", "Published by Me")},
		{"fav", l.tr("收藏", "Favorites")},
	}
	tabNodes := make([]core.Node, 0, len(tabSpecs))
	for _, t := range tabSpecs {
		id, lbl := t[0], t[1]
		on := activeTab == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
		}
		tabNodes = append(tabNodes, studioBtn("lib-tab-"+id, lbl, nil, bg, fg, colClear, 34, 16, 13, 500, func() {
			l.SetLibraryTab(id)
		}))
	}

	cards := make([]core.Node, 0, len(games))
	for _, g := range games {
		game := g
		coverKids := []core.Node{
			libraryGameCover(game, core.Style{Width: core.Pct(100), Height: core.Pct(100)}),
		}
		if game.Mine {
			coverKids = append(coverKids, core.View{
				Style:    core.Style{Position: core.Absolute, Left: core.Pt(10), Bottom: core.Pt(10)},
				Children: []core.Node{badgePill(l.tr("我的作品", "My Game"), colAccent, colWhite, true)},
			})
		}

		renderFooter := func(cur LibraryGame) core.Node {
			stTxt, stCol, actTxt, btnBg, btnFg, btnBorder := gameActionSpec(l, cur)
			kids := []core.Node{
				core.View{
					Style: core.Style{Gap: 2},
					Children: []core.Node{
						core.View{
							Style:   linkInteractiveStyle(),
							OnPress: func(core.PressEvent) { l.OpenGameDetail(cur.Title) },
							Children: []core.Node{
								core.Text{Content: cur.Title, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
							},
						},
						core.Text{TestID: "lib-state-" + cur.ID, Content: stTxt, Style: core.Style{FontSize: 13, Color: stCol}},
					},
				},
			}
			if cur.State == GameDownloading || cur.State == GamePaused {
				pct := float32(cur.Progress)
				kids = append(kids, ui.Progress{
					Value: func() float32 { return pct },
					Label: l.tr("下载进度", "Download progress"),
					Style: core.Style{Width: core.Pct(100)},
				})
			}
			kids = append(kids, ui.Button{
				TestID:  "lib-action-" + cur.ID,
				Text:    actTxt,
				Variant: ui.ButtonGhost,
				Color:   func() core.Color { return btnBg },
				TextStyle: core.Style{
					FontSize:   14,
					FontWeight: 600,
					Color:      btnFg,
				},
				Style: core.Style{
					Width:        core.Pct(100),
					Height:       core.Pt(38),
					CornerRadius: 8,
					BorderWidth:  1,
					BorderColor:  btnBorder,
					Cursor:       core.CursorPointer,
					Transform:    core.Transform{Scale: 1},
					Transition:   trFast,
					Hover:        &core.Style{Background: hoverFillFor(btnBg), BorderColor: colHoverCardRim},
					Active:       &core.Style{Transform: core.Transform{Scale: 0.97}, Opacity: core.Alpha(0.90)},
				},
				OnPress: func() { l.TriggerGameAction(cur.Title) },
			})
			return core.View{Style: core.Style{Gap: 10}, Children: kids}
		}

		var footerNode core.Node
		if cx != nil && rev != nil {
			gameID := game.ID
			footerKey := core.NewMemo(cx, func() string {
				_ = rev.Get()
				for _, cur := range l.FilteredGames() {
					if cur.ID == gameID {
						return fmt.Sprintf("%v|%s|%v|%d", cx.Env().Dark(), l.Language(), cur.State, cur.Progress)
					}
				}
				return ""
			})
			footerNode = core.Dynamic(func(cx *core.Scope) core.Node {
				_ = footerKey.Get()
				applyPalette(cx.Env().Dark())
				for _, cur := range l.FilteredGames() {
					if cur.ID == gameID {
						return renderFooter(cur)
					}
				}
				return renderFooter(game)
			})
		} else {
			footerNode = renderFooter(game)
		}

		cards = append(cards, core.View{
			TestID: "lib-card-" + game.ID,
			Style:  core.Style{MinWidth: core.Pt(0), Gap: 10},
			Children: []core.Node{
				core.View{
					TestID: "lib-cover-" + game.ID,
					Style: core.Style{
						Position:     core.Relative,
						Width:        core.Pct(100),
						Height:       core.Pt(250),
						CornerRadius: 6,
						Overflow:     core.Hidden,
						Background:   colBg,
						Cursor:       core.CursorPointer,
						Transform:    core.Transform{Scale: 1, TranslateY: 0},
						Transition:   trCard,
						Hover:        &core.Style{Transform: core.Transform{Scale: 1.02, TranslateY: -2}},
						Active:       &core.Style{Transform: core.Transform{Scale: 0.98}},
					},
					OnPress:  func(core.PressEvent) { l.OpenGameDetail(game.Title) },
					Children: coverKids,
				},
				footerNode,
			},
		})
	}

	children := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16},
			Children: []core.Node{
				core.Text{Content: l.tr("游戏库", "Library"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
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
	}
	if justPub != "" {
		children = append(children, core.View{
			TestID: "lib-published-banner",
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Padding:      core.Symmetric(14, 16),
				Gap:          12,
				Background:   core.RGBA(0x2563EB, 0.08),
				BorderWidth:  1,
				BorderColor:  core.RGBA(0x2563EB, 0.40),
				CornerRadius: 6,
			},
			Children: []core.Node{
				statusDot(colAccent, 8),
				core.Text{Content: justPub + l.tr(" 已发布到本地游戏库", " published to Local Library"), Style: core.Style{FontSize: 14, Color: colText}},
			},
		})
	}
	if len(cards) == 0 {
		children = append(children, cardBox(core.View{
			TestID: "lib-empty-state",
			Style:  core.Style{Padding: core.Symmetric(36, 20), AlignItems: core.AlignCenter, Gap: 12},
			Children: []core.Node{
				core.Text{Content: l.tr("本地游戏库为空", "Local Game Library is empty"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
				core.Text{Content: l.tr("从社区游戏直接下载 PC 版，或在工作台新建/导入游戏项目后，会显示在这里。", "Download PC games from Community Games, or create/import a game project in Workspace."), Style: core.Style{FontSize: 13, Color: colMuted}},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 10, Padding: core.Edges{Top: 4}},
					Children: []core.Node{
						primaryBtn("lib-empty-community", l.tr("浏览社区游戏", "Browse Community Games"), lucide.Compass, 34, func() {
							l.Navigate(ViewCommunity)
						}),
						outlineBtn("lib-empty-new-game", l.tr("新建游戏", "New Game"), colText, colFieldRim, 34, func() {
							l.OpenNewProject("")
						}),
					},
				},
			},
		}))
	} else {
		children = append(children, core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(190px, 1fr))", Gap: 24}, Children: cards})
	}

	return core.View{
		TestID:   "view-library",
		Style:    core.Style{Gap: 24},
		Children: children,
	}
}

func gameDetailView(l *Launcher, game LibraryGame) core.Node {
	stTxt, stCol, actTxt, btnBg, btnFg, btnBorder := gameActionSpec(l, game)
	favLbl := l.tr("收藏", "Favorite")
	favFg := colText
	if game.Favorite {
		favLbl = l.tr("已收藏", "Favorited")
		favFg = colWarn
	}

	titleKids := []core.Node{
		core.Text{TestID: "game-detail-title", Content: game.Title, Style: core.Style{FontSize: 26, FontWeight: 600, Color: colText}},
	}
	if game.Mine {
		titleKids = append(titleKids, badgePill(l.tr("我的作品", "My Game"), colAccent, colWhite, true))
	}

	leftKids := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: titleKids},
		core.Text{Content: game.Description, Style: core.Style{MaxWidth: core.Pt(620), FontSize: 15, LineHeight: 24, Color: colBody}},
	}
	if game.State == GameDownloading || game.State == GamePaused {
		pct := float32(game.Progress)
		leftKids = append(leftKids, core.View{
			Style: core.Style{MaxWidth: core.Pt(420), Gap: 6},
			Children: []core.Node{
				core.Text{Content: stTxt, Style: core.Style{FontSize: 13, Color: stCol}},
				ui.Progress{Value: func() float32 { return pct }, Label: l.tr("下载进度", "Download progress")},
			},
		})
	}
	actBtns := []core.Node{
		studioBtn("game-detail-action", actTxt, nil, btnBg, btnFg, btnBorder, 42, 24, 14, 600, func() {
			l.TriggerGameAction(game.Title)
		}),
		studioBtn("game-detail-fav", favLbl, nil, colBtn, favFg, colBtnRim, 42, 16, 13, 500, func() {
			l.ToggleFavorite(game.Title)
		}),
	}
	if game.DemoID != "" {
		demoID := game.DemoID
		actBtns = append(actBtns, ghostBtn("game-detail-demo", l.tr("看源码导读", "Source Walkthrough"), colAccentText, 42, func() {
			l.OpenDemo(demoID, 0)
		}))
	}
	leftKids = append(leftKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10}, Children: actBtns})

	metaRows := []core.Node{
		kvRow(l.tr("开发者", "Developer"), game.Developer, false),
		kvRow(l.tr("版本", "Version"), game.Version, true),
		kvRow(l.tr("引擎", "Engine"), game.Engine, true),
		kvRow(l.tr("平台", "Platforms"), game.Platforms, false),
	}
	if game.Packages != "" {
		metaRows = append(metaRows, kvRow(l.tr("用到", "Packages"), game.Packages, true))
	}
	metaRows = append(metaRows, core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
		Children: []core.Node{
			core.Text{Content: l.tr("源码", "Source"), Style: core.Style{Width: core.Pt(72), FontSize: 13, Color: colMuted}},
			core.View{
				OnPress: func(core.PressEvent) { l.OpenURL("github.com/" + game.Repo) },
				Children: []core.Node{
					core.Text{Content: game.Repo, Style: core.Style{FontSize: 12, Color: colAccentText}},
				},
			},
		},
	})

	// Other games in library
	var moreCards []core.Node
	for _, other := range l.AllGames() {
		if other.Title == game.Title {
			continue
		}
		og := other
		oSt, oCol, _, _, _, _ := gameActionSpec(l, og)
		moreCards = append(moreCards, core.View{
			TestID: "game-more-" + og.ID,
			Style: core.Style{
				MinWidth:   core.Pt(0),
				Gap:        6,
				Cursor:     core.CursorPointer,
				Transform:  core.Transform{TranslateY: 0, Scale: 1},
				Transition: trCard,
				Hover:      &core.Style{Transform: core.Transform{TranslateY: -2}},
				Active:     cardPressStyle(),
			},
			OnPress: func(core.PressEvent) { l.OpenGameDetail(og.Title) },
			Children: []core.Node{
				libraryGameCover(og, core.Style{Width: core.Pct(100), Height: core.Pt(118), CornerRadius: 6}),
				core.Text{Content: og.Title, Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
				core.Text{Content: oSt, Style: core.Style{FontSize: 12, Color: oCol}},
			},
		})
		if len(moreCards) == 4 {
			break
		}
	}

	return core.View{
		TestID: "view-game-detail",
		Style:  core.Style{Gap: 24},
		Children: []core.Node{
			ui.Button{
				TestID:    "game-back-lib",
				Text:      l.tr("游戏库", "Library"),
				Icon:      lucide.ChevronLeft,
				Variant:   ui.ButtonGhost,
				Tint:      func() core.Color { return colSecondary },
				TextStyle: core.Style{FontSize: 13, Color: colSecondary},
				Style:     core.Style{AlignSelf: core.AlignStart, Height: core.Pt(32), Padding: core.Symmetric(0, 8), CornerRadius: 6},
				OnPress:   func() { l.CloseGameDetail() },
			},
			core.View{
				Style: core.Style{Width: core.Pct(100), Height: core.Pt(280), CornerRadius: 8, Overflow: core.Hidden, BorderWidth: 1, BorderColor: colCardBorder},
				Children: []core.Node{
					libraryGameCover(game, core.Style{Width: core.Pct(100), Height: core.Pct(100)}),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 28},
				Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 3, FlexBasis: core.Pt(460), MinWidth: core.Pt(0), Gap: 16}, Children: leftKids},
					core.View{
						Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(280), Padding: core.Symmetric(16, 20), Gap: 10, Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 8},
						Children: metaRows,
					},
				},
			},
			core.View{
				Style: core.Style{Gap: 14},
				Children: []core.Node{
					core.Text{Content: l.tr("库里的其他游戏", "More in Library"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
					core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(200px, 1fr))", Gap: 18}, Children: moreCards},
				},
			},
		},
	}
}
