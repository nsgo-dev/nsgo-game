package launcher

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
)

func profileView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	cfg := l.Config()
	editing, draft := l.ProfileEditing()
	projects := l.ModeProjects()
	games := l.AllGames()
	engines := l.Engines()
	activeTab := l.ProfileTab()
	if isAppMode && activeTab == "fav" {
		activeTab = "works"
	}

	initial := profileInitial(cfg.ProfileName)
	wizTxt := l.tr("Wiz Games 未连接", "Wiz Games not connected")
	if cfg.WizConnected {
		wizTxt = l.tr("Wiz Games 已连接", "Wiz Games connected")
	}

	var nameBlock core.Node
	if editing {
		nameBlock = core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(220)},
					Children: []core.Node{
						textInputField("profile-name-input", func() string { return draft }, cfg.ProfileName, false, func(v string) {
							l.SetProfileDraft(v)
						}),
					},
				},
				primaryBtn("profile-save-btn", l.tr("保存", "Save"), nil, 34, func() { l.SaveProfile() }),
				outlineBtn("profile-cancel-btn", l.tr("取消", "Cancel"), colBody, colBtnRim, 34, func() { l.CancelEditProfile() }),
			},
		}
	} else {
		nameBlock = core.Text{
			TestID:  "profile-display-name",
			Content: l.profileDisplayName(cfg.ProfileName),
			Style:   core.Style{FontSize: 24, FontWeight: 600, Color: colText},
		}
	}

	mineCount := 0
	var favGames []LibraryGame
	for _, g := range games {
		if g.Mine {
			mineCount++
		}
		if g.Favorite {
			favGames = append(favGames, g)
		}
	}

	type statItem struct {
		id  string
		k   string
		v   string
		run func()
	}
	var stats []statItem
	if isAppMode {
		enabledPlugins := 0
		for _, pl := range l.Plugins() {
			if pl.Enabled {
				enabledPlugins++
			}
		}
		stats = []statItem{
			{"projects", "NSGo App", fmt.Sprintf("%d", len(projects)), func() { l.Navigate(ViewHome) }},
			{"engines", l.tr("已安装 SDK", "Installed SDKs"), fmt.Sprintf("%d", len(engines)), func() { l.Navigate(ViewEngine) }},
			{"plugins", l.tr("已启用插件", "Enabled Plugins"), fmt.Sprintf("%d", enabledPlugins), func() { l.Navigate(ViewPlugins) }},
		}
	} else {
		stats = []statItem{
			{"projects", l.tr("游戏项目", "Game Projects"), fmt.Sprintf("%d", len(projects)), func() { l.Navigate(ViewHome) }},
			{"published", l.tr("已发布游戏", "Published Games"), fmt.Sprintf("%d", mineCount), func() { l.Navigate(ViewLibrary) }},
			{"engines", l.tr("已安装引擎", "Installed Engines"), fmt.Sprintf("%d", len(engines)), func() { l.Navigate(ViewEngine) }},
			{"favs", l.tr("收藏", "Favorites"), fmt.Sprintf("%d", len(favGames)), func() { l.SetProfileTab("fav") }},
		}
	}
	statCards := make([]core.Node, 0, len(stats))
	for _, st := range stats {
		s := st
		statCards = append(statCards, core.View{
			TestID: "profile-stat-" + s.id,
			Style: core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				Padding:      core.Symmetric(14, 16),
				Gap:          4,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 8,
				Cursor:       core.CursorPointer,
				Transform:    core.Transform{TranslateY: 0, Scale: 1},
				Transition:   trCard,
				Hover:        cardHoverStyle(2),
				Active:       cardPressStyle(),
			},
			OnPress: func(core.PressEvent) { s.run() },
			Children: []core.Node{
				core.Text{Content: s.v, Style: core.Style{FontSize: 24, FontWeight: 600, Color: colText}},
				core.Text{Content: s.k, Style: core.Style{FontSize: 13, Color: colSecondary}},
			},
		})
	}

	var tabSpecs [][2]string
	if isAppMode {
		tabSpecs = [][2]string{
			{"works", l.tr("我的应用", "My Apps")},
			{"activity", l.tr("动态", "Activity")},
		}
	} else {
		tabSpecs = [][2]string{
			{"works", l.tr("我的作品", "My Works")},
			{"activity", l.tr("动态", "Activity")},
			{"fav", l.tr("收藏", "Favorites")},
		}
	}
	tabNodes := make([]core.Node, 0, len(tabSpecs))
	for _, t := range tabSpecs {
		id, lbl := t[0], t[1]
		on := activeTab == id
		bar, fg := colClear, colSecondary
		if on {
			bar, fg = colAccent, colActiveText
		}
		tabNodes = append(tabNodes, core.View{
			TestID: "profile-tab-" + id,
			Style: core.Style{
				Height:         core.Pt(38),
				Padding:        core.Symmetric(0, 14),
				JustifyContent: core.JustifyCenter,
				Borders:        core.Edges{Bottom: 2},
				BorderColor:    bar,
				Cursor:         core.CursorPointer,
				Transition:     trFast,
				Hover:          &core.Style{Background: colNavHover},
				Active:         rowPressStyle(),
			},
			OnPress: func(core.PressEvent) { l.SetProfileTab(id) },
			Children: []core.Node{
				core.Text{Content: lbl, Style: core.Style{FontSize: 14, Color: fg}},
			},
		})
	}

	var tabContent core.Node
	switch activeTab {
	case "activity":
		acts := l.Activity()
		if len(acts) == 0 {
			tabContent = core.Text{
				Content: l.tr("暂无动态记录。创建、构建或发布项目后会显示在这里。", "No activity yet. Creating, building, or publishing projects will appear here."),
				Style:   core.Style{FontSize: 13, Color: colMuted},
			}
		} else {
			rows := make([]core.Node, 0, len(acts))
			for _, a := range acts {
				rows = append(rows, core.View{
					Style: core.Style{
						Direction:   core.Row,
						AlignItems:  core.AlignStart,
						Padding:     core.Symmetric(12, 16),
						Gap:         12,
						Background:  colSurface,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: colRowBorder,
					},
					Children: []core.Node{
						func() core.Node {
							for _, pr := range projects {
								if pr.ID == a.ProjectID {
									return projectIconFor(pr, 28, 6)
								}
							}
							return projectIcon(a.ProjectID, a.ProjectID, 0x2563EB, 28, 6)
						}(),
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
							Children: []core.Node{
								core.Text{Content: a.Text, Style: core.Style{FontSize: 13, Color: colText}},
								core.Text{Content: a.Detail, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
							},
						},
						core.Text{Content: a.When, Style: core.Style{FontSize: 12, Color: colMuted}},
					},
				})
			}
			tabContent = cardBox(rows...)
		}
	case "fav":
		if len(favGames) == 0 {
			tabContent = core.Text{
				Content: l.tr("还没有收藏的游戏。", "No favorite games yet."),
				Style:   core.Style{FontSize: 13, Color: colMuted},
			}
		} else {
			cards := make([]core.Node, 0, len(favGames))
			for _, g := range favGames {
				game := g
				cards = append(cards, core.View{
					TestID: "profile-fav-" + game.ID,
					Style:  core.Style{MinWidth: core.Pt(0), Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Width:        core.Pct(100),
								Height:       core.Pt(230),
								CornerRadius: 6,
								Overflow:     core.Hidden,
								Cursor:       core.CursorPointer,
								Transform:    core.Transform{Scale: 1, TranslateY: 0},
								Transition:   trCard,
								Hover:        &core.Style{Transform: core.Transform{Scale: 1.02, TranslateY: -2}},
								Active:       &core.Style{Transform: core.Transform{Scale: 0.98}},
							},
							OnPress: func(core.PressEvent) { l.OpenGameDetail(game.Title) },
							Children: []core.Node{
								coverArtCanvas(game.ID, game.AccentColor, core.Style{Width: core.Pct(100), Height: core.Pct(100)}),
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
							Children: []core.Node{
								core.Text{Content: game.Title, Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
								outlineBtn("profile-unfav-"+game.ID, l.tr("取消收藏", "Unfav"), colSecondary, colBtnRim, 26, func() {
									l.ToggleFavorite(game.Title)
								}),
							},
						},
					},
				})
			}
			tabContent = core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(180px, 1fr))", Gap: 16}, Children: cards}
		}
	default:
		if len(projects) == 0 {
			tabContent = core.Text{
				Content: l.tr("工作台还没有项目，先新建或导入一个项目。", "No projects in workspace yet. Create or import a project first."),
				Style:   core.Style{FontSize: 13, Color: colMuted},
			}
		} else {
			var cards []core.Node
			for _, p := range projects {
				proj := p
				isApp := proj.Kind.Effective() == ProjectKindApp
				openLbl := l.tr("打开编辑器", "Open Editor")
				runLbl := l.tr("运行", "Run")
				if isApp {
					openLbl = l.tr("查看详情", "Details")
					if proj.DevRunning {
						runLbl = l.tr("停止", "Stop")
					}
				}
				cards = append(cards, core.View{
					TestID: "profile-work-" + proj.ID,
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
						coverArtCanvas(proj.ID, proj.AccentColor, core.Style{Width: core.Pct(100), Height: core.Pt(165)}),
						core.View{
							Style: core.Style{Padding: core.Symmetric(12, 14), Gap: 4},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
									Children: []core.Node{
										projectIconFor(proj, 20, 5),
										core.Text{Content: proj.Name, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
									},
								},
								core.Text{Content: proj.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary, TextOverflow: core.EllipsizeTail}},
								core.Text{Content: fmt.Sprintf("%s · NSGo %s", proj.SDK, shortEngineVersion(proj.Engine)), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, TextOverflow: core.EllipsizeTail}},
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 14, Right: 14, Bottom: 14}, Gap: 8},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
									Children: []core.Node{
										secondaryBtn("profile-open-"+proj.ID, openLbl, nil, 32, func() {
											if isApp {
												l.OpenProjectDetail(proj.ID)
											} else {
												l.OpenProjectInEditor(proj.ID)
											}
										}),
									},
								},
								core.View{
									Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
									Children: []core.Node{
										primaryBtn("profile-play-"+proj.ID, runLbl, nil, 32, func() {
											l.ToggleAppDev(proj.ID)
										}),
									},
								},
							},
						},
					},
				})
			}
			tabContent = core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))", Gap: 16}, Children: cards}
		}
	}

	return core.View{
		TestID: "view-profile",
		Style:  core.Style{Gap: 24},
		Children: []core.Node{
			// Profile header card
			core.View{
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Padding:      core.All(24),
					Gap:          20,
					Background:   colSurface,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 8,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:          core.Pt(72),
							Height:         core.Pt(72),
							CornerRadius:   36,
							Background:     colAvatarBg,
							BorderWidth:    1,
							BorderColor:    colAvatarRim,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FlexShrink:     core.Shrink(0),
						},
						Children: []core.Node{
							core.Text{Content: initial, Style: core.Style{FontSize: 28, FontWeight: 600, Color: colText}},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 6},
						Children: []core.Node{
							nameBlock,
							core.Text{Content: cfg.ProfileEmail, Style: core.Style{FontSize: 13, Color: colSecondary}},
							core.Text{
								Content: func() string {
									if isAppMode {
										if gh := l.GitHubUser(); gh != "" {
											return "GitHub @" + gh
										}
										return l.tr("未关联 GitHub CLI", "GitHub CLI not linked")
									}
									if gh := l.GitHubUser(); gh != "" {
										return "GitHub @" + gh + " · " + wizTxt
									}
									return l.tr("未关联 GitHub CLI · ", "GitHub CLI not linked · ") + wizTxt
								}(),
								Style: core.Style{FontSize: 13, Color: colMuted},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							secondaryBtn("profile-edit-btn", l.tr("编辑资料", "Edit Profile"), nil, 34, func() { l.StartEditProfile() }),
							outlineBtn("profile-account-btn", l.tr("账户设置", "Account Settings"), colBody, colBtnRim, 34, func() { l.OpenAccountSettings() }),
						},
					},
				},
			},
			// Stat tiles
			core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: statCards},
			// Tabs bar
			core.View{
				Style:    core.Style{Direction: core.Row, Gap: 4, Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
				Children: tabNodes,
			},
			tabContent,
		},
	}
}
