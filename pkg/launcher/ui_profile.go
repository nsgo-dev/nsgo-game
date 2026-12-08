package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

func profileView(l *Launcher) core.Node {
	cfg := l.Config()
	editing, draft := l.ProfileEditing()
	projects := l.Projects()
	games := l.AllGames()
	engines := l.Engines()
	activeTab := l.ProfileTab()

	initial := "H"
	if len(cfg.ProfileName) > 0 {
		initial = strings.ToUpper(string([]rune(cfg.ProfileName)[0]))
	}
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
			Content: cfg.ProfileName,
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

	stats := []struct {
		id  string
		k   string
		v   string
		run func()
	}{
		{"projects", l.tr("项目", "Projects"), fmt.Sprintf("%d", len(projects)), func() { l.Navigate(ViewHome) }},
		{"published", l.tr("已发布游戏", "Published Games"), fmt.Sprintf("%d", mineCount), func() { l.Navigate(ViewLibrary) }},
		{"engines", l.tr("已安装引擎", "Installed Engines"), fmt.Sprintf("%d", len(engines)), func() { l.Navigate(ViewEngine) }},
		{"favs", l.tr("收藏", "Favorites"), fmt.Sprintf("%d", len(favGames)), func() { l.SetProfileTab("fav") }},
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
			},
			OnPress: func(core.PressEvent) { s.run() },
			Children: []core.Node{
				core.Text{Content: s.v, Style: core.Style{FontSize: 24, FontWeight: 600, Color: colText}},
				core.Text{Content: s.k, Style: core.Style{FontSize: 13, Color: colSecondary}},
			},
		})
	}

	tabSpecs := [][2]string{
		{"works", l.tr("我的作品", "My Works")},
		{"activity", l.tr("动态", "Activity")},
		{"fav", l.tr("收藏", "Favorites")},
	}
	tabNodes := make([]core.Node, 0, len(tabSpecs))
	for _, t := range tabSpecs {
		id, lbl := t[0], t[1]
		on := activeTab == id
		bar, fg := colClear, colSecondary
		if on {
			bar, fg = colAccent, colWhite
		}
		tabNodes = append(tabNodes, core.View{
			TestID: "profile-tab-" + id,
			Style: core.Style{
				Height:         core.Pt(38),
				Padding:        core.Symmetric(0, 14),
				JustifyContent: core.JustifyCenter,
				Borders:        core.Edges{Bottom: 2},
				BorderColor:    bar,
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
					projectIcon(a.ProjectID, a.ProjectID, 0x2563EB, 28, 6),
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
					Style:  core.Style{Width: core.Pt(186), Gap: 8},
					Children: []core.Node{
						core.View{
							Style:   core.Style{Width: core.Pct(100), Height: core.Pt(230), CornerRadius: 6, Overflow: core.Hidden},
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
			tabContent = core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16}, Children: cards}
		}
	default:
		workMeta := map[string]struct{ desc, play, url string }{
			"orbit":   {"二次元魔法学院里的俯视角竞技场生存游戏，法器自动环绕出击。", l.tr("网页版", "Web"), "orbit-academy.nsgo.games"},
			"sandial": {"横版肉鸽动作：被时间残响困住的拾遗者，一遍遍横穿干涸的大陆。", l.tr("开始游戏", "Play"), ""},
			"ember":   {"十二分钟的类幸存者：在灰烬森林里守住最后一簇余烬，活到天亮。", l.tr("开始游戏", "Play"), ""},
		}
		var cards []core.Node
		for _, p := range projects {
			m, ok := workMeta[p.ID]
			if !ok {
				continue
			}
			proj := p
			meta := m
			cards = append(cards, core.View{
				TestID: "profile-work-" + proj.ID,
				Style: core.Style{
					Width:        core.Pt(320),
					Background:   colSurface,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 8,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					coverArtCanvas(proj.ID, proj.AccentColor, core.Style{Width: core.Pct(100), Height: core.Pt(165)}),
					core.View{
						Style: core.Style{Padding: core.Symmetric(12, 14), Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									projectIcon(proj.ID, proj.Name, proj.AccentColor, 20, 5),
									core.Text{Content: proj.Name, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
								},
							},
							core.Text{Content: meta.desc, Style: core.Style{FontSize: 13, LineHeight: 19, Color: colSecondary}},
							core.Text{Content: fmt.Sprintf("nsgo-dev/%s · NSGo %s", proj.Repo, proj.Engine), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Padding: core.Edges{Left: 14, Right: 14, Bottom: 14}, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
								Children: []core.Node{
									secondaryBtn("profile-open-"+proj.ID, l.tr("打开项目", "Open Project"), nil, 32, func() {
										l.OpenProjectInEditor(proj.ID)
									}),
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
								Children: []core.Node{
									primaryBtn("profile-play-"+proj.ID, meta.play, nil, 32, func() {
										if meta.url != "" {
											l.OpenURL(meta.url)
										} else {
											l.Flash(proj.Name + " 已启动")
										}
									}),
								},
							},
						},
					},
				},
			})
		}
		tabContent = core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16}, Children: cards}
	}

	return core.View{
		TestID: "view-profile",
		Style:  core.Style{MaxWidth: core.Pt(1080), Gap: 24},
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
							core.Text{Content: cfg.ProfileEmail + " · " + l.tr("东京", "Tokyo"), Style: core.Style{FontSize: 13, Color: colSecondary}},
							core.Text{Content: l.tr("GitHub 已关联 nsgo-dev · ", "GitHub linked to nsgo-dev · ") + wizTxt, Style: core.Style{FontSize: 13, Color: colMuted}},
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
