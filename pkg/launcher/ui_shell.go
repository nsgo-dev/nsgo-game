package launcher

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// LauncherView renders the complete interactive NSGo Game Launcher UI.
// It subscribes to l's state revisions and installs desktop keyboard shortcuts
// (Ctrl+K / Cmd+K for the command palette, Ctrl+N / Cmd+N for New Project, and Escape to dismiss overlays).
func LauncherView(cx *core.Scope, l *Launcher) core.Node {
	desktop.SetTitle(cx, "NSGo Game Launcher")
	rev := core.NewSignal(cx, l.Revision())
	unsub := l.Subscribe(func() {
		cx.Post(func() {
			rev.Set(l.Revision())
		})
	})
	cx.Cleanup(unsub)

	// Keyboard shortcuts matching the interactive launcher prototype.
	cx.OnKeyWith("mod+k", core.KeyOptions{When: core.KeyAlways}, func() {
		if l.ShowCommandPalette() {
			l.CloseCommandPalette()
		} else {
			l.OpenCommandPalette()
		}
	})
	cx.OnKeyWith("mod+n", core.KeyOptions{When: core.KeyAlways}, func() {
		l.OpenNewProject("")
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		l.CloseOverlays()
	})

	// Background ticker for Kiln animation playback when playing.
	stopCh := make(chan struct{})
	cx.Cleanup(func() { close(stopCh) })
	go func() {
		tk := time.NewTicker(120 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-tk.C:
				if l.View() == ViewKiln && l.Kiln().Playing {
					l.AdvanceKilnFrame()
				}
			}
		}
	}()

	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		cx.SetAppearance(themeAppearance(l.Theme()))
		applyPalette(cx.Env().Dark())
		v := l.View()
		showNav := v != ViewSettings

		rootChildren := []core.Node{
			// Main horizontal split: Left Sidebar + Main Scroll Area
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					Direction: core.Row,
					MinHeight: core.Pt(0),
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return showNav },
						Then: func(cx *core.Scope) core.Node { return sidebarView(l) },
					},
					mainAreaView(cx, l),
				},
			},
			// Bottom Status Bar + Expandable Build Log Drawer
			statusBarView(l),
		}
		rootChildren = append(rootChildren, overlaysView(l)...)

		return core.View{
			TestID: "launcher-root",
			Style: core.Style{
				Position:   core.Relative,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Direction:  core.Column,
				Background: colBg,
				Overflow:   core.Hidden,
			},
			Children: rootChildren,
		}
	})
}

func sidebarView(l *Launcher) core.Node {
	cur := l.View()
	openProj := l.SelectedProject().ID
	isNavActive := func(v View) bool {
		if cur == ViewProject {
			// Highlight sidebar nav only if the open project isn't pinned in the sidebar.
			for _, p := range l.PinnedProjects() {
				if p.ID == openProj {
					return false
				}
			}
			return v == ViewHome
		}
		return cur == v
	}
	navButton := func(testID, label string, icon func() *core.SVG, v View) core.Node {
		return navItemBtn(testID, label, icon, isNavActive(v), 36, func() { l.Navigate(v) })
	}

	pinned := l.PinnedProjects()
	pinnedNodes := make([]core.Node, 0, len(pinned)+1)
	pinnedNodes = append(pinnedNodes, core.Text{
		Content: l.tr("固定的项目", "Pinned Projects"),
		Style:   core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Left: 12, Right: 12, Bottom: 4}},
	})
	for _, p := range pinned {
		proj := p
		active := cur == ViewProject && openProj == proj.ID
		bg := colClear
		fg := colSecondary
		if active {
			bg = colNavActive
			fg = colActiveText
		}
		pinnedNodes = append(pinnedNodes, core.View{
			TestID: "nav-pin-" + proj.ID,
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Height:       core.Pt(36),
				Padding:      core.Symmetric(0, 12),
				CornerRadius: 8,
				Background:   bg,
			},
			OnPress: func(core.PressEvent) { l.OpenProjectDetail(proj.ID) },
			Children: []core.Node{
				projectIcon(proj.ID, proj.Name, proj.AccentColor, 18, 4),
				core.Text{
					Content: proj.Name,
					Style:   core.Style{FontSize: 13, Color: fg},
				},
			},
		})
	}

	cfg := l.Config()
	initial := profileInitial(cfg.ProfileName)
	profileBg := colClear
	if cur == ViewProfile {
		profileBg = colNavActive
	}

	// Plugin-contributed sidebar views
	pluginViews := l.PluginViews()
	activePV, hasActivePV := l.ActivePluginView()
	navChildren := []core.Node{
		core.Text{Content: l.tr("创作", "Create"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Left: 12, Right: 12, Bottom: 4}}},
		navButton("nav-home", l.tr("工作台", "Workspace"), lucide.Monitor, ViewHome),
		navButton("nav-engine", l.tr("引擎", "Engines"), lucide.Box, ViewEngine),
		navButton("nav-kiln", l.tr("建模", "Modeling"), lucide.Globe, ViewKiln),
		navButton("nav-demos", l.tr("示例", "Examples"), lucide.LayoutGrid, ViewDemos),
		navButton("nav-templates", l.tr("模板", "Templates"), lucide.LayoutPanelLeft, ViewTemplates),
		navButton("nav-docs", l.tr("文档", "Docs"), lucide.BookOpen, ViewDocs),
		navButton("nav-plugins", l.tr("插件", "Plugins"), lucide.Puzzle, ViewPlugins),
	}
	if len(pluginViews) > 0 {
		navChildren = append(navChildren, core.Text{
			Content: l.tr("扩展视图", "Extensions"),
			Style:   core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Top: 10, Left: 12, Right: 12, Bottom: 4}},
		})
		for _, pv := range pluginViews {
			view := pv
			iconFn := view.Icon
			if iconFn == nil {
				iconFn = lucide.Puzzle
			}
			active := cur == ViewPluginHost && hasActivePV && activePV.ID == view.ID
			navChildren = append(navChildren, navItemBtn("nav-plugin-view-"+view.ID, l.loc(view.Title, view.TitleEN), iconFn, active, 34, func() {
				l.OpenPluginView(view.ID)
			}))
		}
	}
	navChildren = append(navChildren,
		core.Text{Content: l.tr("游玩", "Play"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Top: 12, Left: 12, Right: 12, Bottom: 4}}},
		navButton("nav-library", l.tr("游戏库", "Library"), lucide.Gamepad2, ViewLibrary),
	)

	return core.View{
		TestID: "launcher-sidebar",
		Style: core.Style{
			Width:       core.Pt(232),
			Height:      core.Pct(100),
			Background:  colSidebar,
			Borders:     core.Edges{Right: 1},
			BorderColor: colBorder,
			Padding:     core.Edges{Top: 22, Right: 14, Bottom: 20, Left: 14},
			Gap:         18,
			FlexShrink:  core.Shrink(0),
		},
		Children: []core.Node{
			// Brand logo header
			core.View{
				TestID: "nav-brand",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        10,
					Padding:    core.Symmetric(0, 8),
				},
				OnPress: func(core.PressEvent) { l.Navigate(ViewHome) },
				Children: []core.Node{
					nsgoBrandLogo(32),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 4},
						Children: []core.Node{
							core.Text{Content: "NSGo", Style: core.Style{FontSize: 18, FontWeight: 700, Color: colText}},
							core.Text{Content: "Game", Style: core.Style{FontSize: 18, FontWeight: 500, Color: colMuted}},
						},
					},
				},
			},
			// Scrollable navigation body
			ui.ScrollView{
				Style:        core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				ContentStyle: core.Style{Gap: 18},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Gap: 4},
						Children: navChildren,
					},
					outlineBtn("nav-new-project", l.tr("+ 新建项目", "+ New Project"), colAccentText, colAccent, 36, func() {
						l.OpenNewProject("starter")
					}),
					core.View{
						Style:    core.Style{Gap: 4},
						Children: pinnedNodes,
					},
				},
			},
			// Bottom settings + user profile block
			core.View{
				Style: core.Style{
					Borders:     core.Edges{Top: 1},
					BorderColor: colBorder,
					Padding:     core.Edges{Top: 12},
					Gap:         4,
				},
				Children: []core.Node{
					navButton("nav-settings", l.tr("设置", "Settings"), lucide.Settings, ViewSettings),
					core.View{
						TestID: "nav-profile",
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          10,
							Padding:      core.Symmetric(6, 12),
							CornerRadius: 6,
							Background:   profileBg,
						},
						OnPress: func(core.PressEvent) { l.Navigate(ViewProfile) },
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(32),
									Height:         core.Pt(32),
									CornerRadius:   16,
									Background:     colAvatarBg,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.Shrink(0),
								},
								Children: []core.Node{
									core.Text{Content: initial, Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText}},
								},
							},
							core.View{
								Style: core.Style{Gap: 1},
								Children: []core.Node{
									core.Text{Content: l.profileDisplayName(cfg.ProfileName), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
									core.Text{Content: l.tr("在线", "Online"), Style: core.Style{FontSize: 12, Color: colMuted}},
								},
							},
						},
					},
				},
			},
		},
	}
}

func mainAreaView(cx *core.Scope, l *Launcher) core.Node {
	var page core.Node
	switch l.View() {
	case ViewHome:
		page = homeView(l)
	case ViewProject:
		page = projectDetailView(l)
	case ViewEngine:
		page = engineView(l)
	case ViewKiln:
		page = kilnView(l)
	case ViewDemos:
		page = demosView(l)
	case ViewTemplates:
		page = templatesView(l)
	case ViewDocs:
		page = docsView(l)
	case ViewLibrary:
		page = libraryView(l)
	case ViewProfile:
		page = profileView(l)
	case ViewPlugins:
		page = pluginsView(l)
	case ViewPluginHost:
		page = pluginHostView(cx, l)
	case ViewSettings:
		page = settingsView(l)
	default:
		page = homeView(l)
	}

	return ui.ScrollView{
		TestID: "launcher-main",
		Style: core.Style{
			FlexGrow:  1,
			FlexBasis: core.Pt(0),
			MinWidth:  core.Pt(0),
			Height:    core.Pct(100),
		},
		ContentStyle: core.Style{
			Padding: core.Edges{Top: 24, Right: 40, Bottom: 48, Left: 40},
			Gap:     28,
		},
		Children: []core.Node{
			topHeaderBar(cx, l),
			page,
		},
	}
}

func topHeaderBar(cx *core.Scope, l *Launcher) core.Node {
	shortcut := "Ctrl K"
	if cx.Env().OS() == core.OSMacOS {
		shortcut = "⌘ K"
	}
	cfg := l.Config()
	initial := profileInitial(cfg.ProfileName)

	return core.View{
		TestID: "launcher-header",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            16,
		},
		Children: []core.Node{
			// Command Palette search trigger
			core.View{
				TestID: "header-cmd-trigger",
				Style: core.Style{
					FlexGrow:     1,
					MaxWidth:     core.Pt(560),
					Height:       core.Pt(36),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Symmetric(0, 14),
					Background:   colField,
					BorderWidth:  1,
					BorderColor:  colFieldRim,
					CornerRadius: 6,
				},
				OnPress: func(core.PressEvent) { l.OpenCommandPalette() },
				Children: []core.Node{
					core.Icon{SVG: lucide.Search(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: colMuted}},
					core.Text{
						Content: l.tr("搜索或输入命令：项目、Demo、文档、API…", "Search or run a command: projects, demos, docs, API…"),
						Style:   core.Style{FlexGrow: 1, FontSize: 13, Color: colMuted},
					},
					core.View{
						Style: core.Style{
							Padding:      core.Symmetric(2, 6),
							BorderWidth:  1,
							BorderColor:  colFieldRim,
							CornerRadius: 4,
						},
						Children: []core.Node{
							core.Text{Content: shortcut, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
						},
					},
				},
			},
			// Right utility actions: Theme toggle + Notifications + User Avatar
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					func() core.Node {
						isDark := cx.Env().Dark()
						icon := lucide.Sun
						lbl := l.tr("切换为浅色主题", "Switch to light theme")
						if !isDark {
							icon = lucide.Moon
							lbl = l.tr("切换为深色主题", "Switch to dark theme")
						}
						return ui.Button{
							TestID:   "header-theme-btn",
							Icon:     icon,
							Label:    lbl,
							Variant:  ui.ButtonGhost,
							Color:    func() core.Color { return colField },
							Tint:     func() core.Color { return colBody },
							Side:     36,
							IconSize: 18,
							Style: core.Style{
								CornerRadius: 6,
								BorderWidth:  1,
								BorderColor:  colFieldRim,
							},
							OnPress: func() { l.ToggleTheme(isDark) },
						}
					}(),
					ui.Button{
						TestID:   "header-notif-btn",
						Icon:     lucide.Bell,
						Label:    l.tr("通知", "Notifications"),
						Variant:  ui.ButtonGhost,
						Color:    func() core.Color { return colField },
						Tint:     func() core.Color { return colBody },
						Side:     36,
						IconSize: 18,
						Style: core.Style{
							CornerRadius: 6,
							BorderWidth:  1,
							BorderColor:  colFieldRim,
						},
						OnPress: func() { l.ToggleNotifications() },
					},
					core.View{
						TestID: "header-user-btn",
						Style: core.Style{
							Width:          core.Pt(36),
							Height:         core.Pt(36),
							CornerRadius:   18,
							Background:     colAvatarBg,
							BorderWidth:    1,
							BorderColor:    colAvatarRim,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						OnPress: func(core.PressEvent) { l.ToggleUserMenu() },
						Children: []core.Node{
							core.Text{Content: initial, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
						},
					},
				},
			},
		},
	}
}

func statusBarView(l *Launcher) core.Node {
	activeDl, _, dlStatus := l.ActiveDownloads()
	dlDot := colIdleDot
	if len(activeDl) > 0 {
		dlDot = colAccent
	}
	lastText, lastLvl := l.LastBuildSummary()
	lastCol := colSecondary
	if lastLvl == LogAccent {
		lastCol = colAccentText
	} else if lastLvl == LogError {
		lastCol = colDanger
	}
	for _, p := range l.Projects() {
		if p.DevRunning {
			if p.DevReady {
				lastText = fmt.Sprintf("%s · %s", p.Name, l.tr("运行中", "Running"))
				lastCol = colLive
			} else if p.DevStage != "" {
				lastText = fmt.Sprintf("%s · %s", p.Name, p.DevStage)
				lastCol = colAccentText
			} else {
				lastText = fmt.Sprintf("%s · %s", p.Name, l.tr("编译启动中...", "Building..."))
				lastCol = colAccentText
			}
			break
		}
	}
	logBtnLabel := l.tr("构建日志", "Build Log")
	if l.ShowLog() {
		logBtnLabel = l.tr("收起日志", "Hide Log")
	}

	children := make([]core.Node, 0, 2)
	if l.ShowLog() {
		entries := l.Logs()
		logNodes := make([]core.Node, 0, len(entries))
		for _, entry := range entries {
			fg := colSecondary
			switch entry.Level {
			case LogSuccess:
				fg = colLive
			case LogAccent:
				fg = colAccentText
			case LogError:
				fg = colDanger
			}
			logNodes = append(logNodes, core.Text{
				Content: entry.Text,
				Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: fg, LineHeight: 19},
			})
		}
		children = append(children, ui.ScrollView{
			TestID: "status-log-drawer",
			Style: core.Style{
				MaxHeight:   core.Pt(180),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colBorder,
			},
			ContentStyle: core.Style{
				Padding: core.Symmetric(12, 20),
				Gap:     4,
			},
			Children: logNodes,
		})
	}

	children = append(children, core.View{
		TestID: "launcher-status-bar",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(36),
			Padding:        core.Symmetric(0, 20),
			Gap:            16,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 20},
				Children: []core.Node{
					core.View{
						TestID: "status-engine-btn",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						OnPress: func(core.PressEvent) {
							l.Navigate(ViewEngine)
						},
						Children: []core.Node{
							statusDot(colAccent, 7),
							core.Text{
								Content: fmt.Sprintf("NSGo %s", shortEngineVersion(l.DefaultEngineVersion())),
								Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary},
							},
						},
					},
					core.View{
						TestID: "status-dl-btn",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						OnPress: func(core.PressEvent) {
							l.ToggleDownloads()
						},
						Children: []core.Node{
							statusDot(dlDot, 7),
							core.Text{
								Content: dlStatus,
								Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary},
							},
						},
					},
					core.Text{
						TestID:  "status-last-build",
						Content: lastText,
						Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: lastCol},
					},
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16},
				Children: statusRightChildren(l, logBtnLabel),
			},
		},
	})

	return core.View{
		Style: core.Style{
			Background:  colStatusBar,
			Borders:     core.Edges{Top: 1},
			BorderColor: colBorder,
			FlexShrink:  core.Shrink(0),
		},
		Children: children,
	}
}

func statusRightChildren(l *Launcher, logBtnLabel string) []core.Node {
	var out []core.Node
	for _, si := range l.PluginStatusItems() {
		item := si
		txt := ""
		if item.Text != nil {
			txt = item.Text(l)
		}
		if txt == "" {
			continue
		}
		dot := colMuted
		switch item.Tone {
		case "ok":
			dot = colLive
		case "accent":
			dot = colAccentText
		case "warn":
			dot = colWarnDot
		}
		var press func(core.PressEvent)
		if item.OnPress != nil {
			fn := item.OnPress
			press = func(core.PressEvent) { fn(l) }
		}
		out = append(out, core.View{
			TestID:  "status-plugin-" + item.ID,
			Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
			OnPress: press,
			Children: []core.Node{
				statusDot(dot, 6),
				core.Text{Content: txt, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
			},
		})
	}
	docStatus := l.tr("文档已离线同步", "Docs synced offline")
	if !l.IsSeeded() {
		if l.HasLiveDocs() {
			docStatus = fmt.Sprintf(l.tr("本地文档 · %d 篇", "Local docs · %d"), len(l.DocArticles()))
		} else {
			docStatus = l.tr("内置参考文档", "Built-in docs")
		}
	}
	out = append(out,
		core.View{
			TestID:  "status-docs-btn",
			OnPress: func(core.PressEvent) { l.Navigate(ViewDocs) },
			Children: []core.Node{
				core.Text{
					Content: docStatus,
					Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary},
				},
			},
		},
		studioBtn("status-log-toggle", logBtnLabel, nil, colField, colBody, colFieldRim, 26, 10, 12, 500, func() {
			l.ToggleLog()
		}),
	)
	return out
}
