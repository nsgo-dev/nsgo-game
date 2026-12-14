package launcher

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func pageRouteKey(l *Launcher) string {
	prefix := string(l.Mode()) + ":"
	switch l.View() {
	case ViewProject:
		return prefix + "project:" + l.SelectedProject().ID
	case ViewDemos:
		if demo, _, _, _, ok := l.OpenDemoDetail(); ok {
			return prefix + "demo:" + demo.ID
		}
		return prefix + "demos"
	case ViewLibrary:
		if game, ok := l.SelectedGame(); ok {
			return prefix + "game:" + game.ID
		}
		return prefix + "library"
	case ViewCommunity:
		if cs := l.Community(); cs.HasSelected {
			return prefix + "community:" + cs.SelectedSlug
		}
		return prefix + "community"
	case ViewComponents:
		if cs := l.Components(); cs.HasSelected {
			return prefix + "component:" + cs.SelectedID
		}
		return prefix + "components"
	case ViewPluginHost:
		if pv, ok := l.ActivePluginView(); ok {
			return prefix + "plugin-host:" + pv.ID
		}
		return prefix + "plugin-host"
	default:
		return prefix + string(l.View())
	}
}

// LauncherView renders the complete interactive NSGo Game Launcher UI. It subscribes to l's state revisions and installs desktop keyboard shortcuts (Ctrl+K / Cmd+K for the command palette, Ctrl+N / Cmd+N for New Project, and Escape to dismiss overlays).
func LauncherView(cx *core.Scope, l *Launcher) core.Node {
	rev := core.NewSignal(cx, l.Revision())
	routeKeySig := core.NewSignal(cx, pageRouteKey(l))
	showNavSig := core.NewSignal(cx, l.View() != ViewSettings)
	showLogSig := core.NewSignal(cx, l.ShowLog())
	popoverKeySig := core.NewSignal(cx, activePopoverKey(l))
	modalKeySig := core.NewSignal(cx, activeModalKey(l))
	toastSig := core.NewSignal(cx, l.Toast() != "")

	lastMode := l.Mode()
	lastExpandedPlugin := l.ExpandedPluginID()
	lastSourcesOpen := l.Marketplace().SourcesOpen
	lastEngExpInstalled := l.EngineListExpanded("installed")
	lastEngExpGame := l.EngineListExpanded("game")
	lastEngExpNSGo := l.EngineListExpanded("nsgo")
	_, _, _, lastDemoFull, _ := l.OpenDemoDetail()

	unsub := l.Subscribe(func() {
		cx.Post(func() {
			nextMode := l.Mode()
			nextShowNav := l.View() != ViewSettings
			nextShowLog := l.ShowLog()
			nextExpandedPlugin := l.ExpandedPluginID()
			nextSourcesOpen := l.Marketplace().SourcesOpen
			nextEngExpInstalled := l.EngineListExpanded("installed")
			nextEngExpGame := l.EngineListExpanded("game")
			nextEngExpNSGo := l.EngineListExpanded("nsgo")
			_, _, _, nextDemoFull, _ := l.OpenDemoDetail()

			if nextMode != lastMode ||
				nextShowNav != showNavSig.GetUntracked() ||
				nextShowLog != showLogSig.GetUntracked() ||
				nextExpandedPlugin != lastExpandedPlugin ||
				nextSourcesOpen != lastSourcesOpen ||
				nextEngExpInstalled != lastEngExpInstalled ||
				nextEngExpGame != lastEngExpGame ||
				nextEngExpNSGo != lastEngExpNSGo ||
				nextDemoFull != lastDemoFull {
				cx.AnimateLayout(layoutSpring)
			}
			lastMode = nextMode
			lastExpandedPlugin = nextExpandedPlugin
			lastSourcesOpen = nextSourcesOpen
			lastEngExpInstalled = nextEngExpInstalled
			lastEngExpGame = nextEngExpGame
			lastEngExpNSGo = nextEngExpNSGo
			lastDemoFull = nextDemoFull

			routeKeySig.Set(pageRouteKey(l))
			showNavSig.Set(nextShowNav)
			showLogSig.Set(nextShowLog)
			popoverKeySig.Set(activePopoverKey(l))
			modalKeySig.Set(activeModalKey(l))
			toastSig.Set(l.Toast() != "")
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

	syncTheme := func(scope *core.Scope) {
		desktop.SetTitle(scope, l.appDisplayName())
		scope.SetAppearance(themeAppearance(l.Theme()))
		applyPalette(scope.Env().Dark())
	}
	syncTheme(cx)

	return core.View{
		TestID: "launcher-root",
		StyleFunc: func() core.Style {
			_ = rev.Get()
			syncTheme(cx)
			return core.Style{
				Position:   core.Relative,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Direction:  core.Column,
				Background: colBg,
				Overflow:   core.Hidden,
				Transition: trTheme,
			}
		},
		Children: []core.Node{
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
						When: showNavSig.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								_ = rev.Get()
								applyPalette(cx.Env().Dark())
								return sidebarView(l)
							})
						},
					},
					ui.ScrollView{
						TestID: "launcher-main",
						EdgeColor: func() core.Color {
							_ = rev.Get()
							syncTheme(cx)
							return colBg
						},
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
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = rev.Get()
								applyPalette(cx.Env().Dark())
								return topHeaderBar(cx, l)
							}),
							core.PresenceOf[string]{
								Key: routeKeySig.Get,
								Content: func(cx *core.Scope, route string) core.Node {
									enter := pageEnterSpec()
									m := core.NewMotion(cx, &enter)
									return core.View{
										Style: core.Style{
											Width:    core.Pct(100),
											Animated: m.Style(),
										},
										Children: []core.Node{
											func() core.Node {
												if strings.HasSuffix(route, ":"+string(ViewKiln)) {
													return kilnPageShell(cx, rev, l)
												}
												if strings.HasSuffix(route, ":"+string(ViewCommunity)) {
													return communityPageShell(cx, rev, l)
												}
												if strings.Contains(route, ":community:") {
													return communityDetailShell(cx, rev, l)
												}
												if strings.HasSuffix(route, ":"+string(ViewComponents)) {
													return componentsPageShell(cx, rev, l)
												}
												if strings.HasSuffix(route, ":"+string(ViewLibrary)) {
													return libraryPageShell(cx, rev, l)
												}
												return core.Dynamic(func(cx *core.Scope) core.Node {
													_ = rev.Get()
													applyPalette(cx.Env().Dark())
													return pageView(cx, l)
												})
											}(),
										},
									}
								},
							},
						},
					},
				},
			},
			// Bottom Status Bar + Expandable Build Log Drawer
			statusBarShell(rev, showLogSig, l),
			// Animated Popovers, Modals, and Toast
			core.PresenceOf[string]{
				Key:        popoverKeySig.Get,
				MaxLeaving: 1,
				Content: func(cx *core.Scope, key string) core.Node {
					return animatedPopoverView(cx, key, rev, l)
				},
			},
			core.PresenceOf[string]{
				Key:        modalKeySig.Get,
				MaxLeaving: 1,
				Content: func(cx *core.Scope, key string) core.Node {
					return animatedModalView(cx, key, rev, l)
				},
			},
			core.Presence{
				When: toastSig.Get,
				Then: func(cx *core.Scope) core.Node {
					return animatedToastView(cx, rev, l)
				},
			},
		},
	}
}

func sidebarView(l *Launcher) core.Node {
	mode := l.Mode()
	isAppMode := mode == ModeApp
	cur := l.View()
	openProj := l.SelectedProject().ID
	pinned := l.ModePinnedProjects()
	isNavActive := func(v View) bool {
		if cur == ViewProject {
			// Highlight sidebar nav only if the open project isn't pinned in the sidebar.
			for _, p := range pinned {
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

	pinnedHeader := l.tr("固定的项目", "Pinned Projects")
	if isAppMode {
		pinnedHeader = l.tr("固定的应用", "Pinned Apps")
	}
	pinnedNodes := make([]core.Node, 0, len(pinned)+1)
	pinnedNodes = append(pinnedNodes, core.Text{
		Content: pinnedHeader,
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
		hoverBg := colNavHover
		if active {
			hoverBg = colNavActive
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
				Cursor:       core.CursorPointer,
				Opacity:      core.Alpha(1),
				Transform:    core.Transform{Scale: 1},
				Transition:   trFast,
				Hover:        &core.Style{Background: hoverBg},
				Active:       &core.Style{Transform: core.Transform{Scale: 0.985}, Opacity: core.Alpha(0.90)},
			},
			OnPress: func(core.PressEvent) { l.OpenProjectDetail(proj.ID) },
			Children: []core.Node{
				projectIconFor(proj, 18, 4),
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
	var navChildren []core.Node
	if isAppMode {
		navChildren = []core.Node{
			core.Text{Content: l.tr("应用开发", "App Studio"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Left: 12, Right: 12, Bottom: 4}}},
			navButton("nav-home", l.tr("应用", "Apps"), lucide.AppWindow, ViewHome),
			navButton("nav-engine", "SDK", lucide.Box, ViewEngine),
			navButton("nav-templates", l.tr("模板", "Templates"), lucide.LayoutPanelLeft, ViewTemplates),
			navButton("nav-components", l.tr("组件", "Components"), lucide.Blocks, ViewComponents),
			navButton("nav-docs", l.tr("文档", "Docs"), lucide.BookOpen, ViewDocs),
			navButton("nav-plugins", l.tr("插件", "Plugins"), lucide.Puzzle, ViewPlugins),
			navButton("nav-community", l.tr("社区应用", "Community"), lucide.Compass, ViewCommunity),
		}
	} else {
		navChildren = []core.Node{
			core.Text{Content: l.tr("游戏创作", "Game Studio"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Left: 12, Right: 12, Bottom: 4}}},
			navButton("nav-home", l.tr("工作台", "Workspace"), lucide.Monitor, ViewHome),
			navButton("nav-engine", l.tr("引擎与编辑器", "Engines & Editor"), lucide.Box, ViewEngine),
			navButton("nav-kiln", l.tr("建模", "Modeling"), lucide.Globe, ViewKiln),
			navButton("nav-demos", l.tr("示例", "Examples"), lucide.LayoutGrid, ViewDemos),
			navButton("nav-templates", l.tr("模板", "Templates"), lucide.LayoutPanelLeft, ViewTemplates),
			navButton("nav-components", l.tr("组件", "Components"), lucide.Blocks, ViewComponents),
			navButton("nav-docs", l.tr("文档", "Docs"), lucide.BookOpen, ViewDocs),
			navButton("nav-plugins", l.tr("插件", "Plugins"), lucide.Puzzle, ViewPlugins),
			navButton("nav-community", l.tr("社区游戏", "Community"), lucide.Compass, ViewCommunity),
		}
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
	if !isAppMode {
		navChildren = append(navChildren,
			core.Text{Content: l.tr("游玩", "Play"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted, Padding: core.Edges{Top: 12, Left: 12, Right: 12, Bottom: 4}}},
			navButton("nav-library", l.tr("游戏库", "Library"), lucide.Gamepad2, ViewLibrary),
		)
	}

	modeBtn := func(testID, lbl string, icon func() *core.SVG, target WorkspaceMode) core.Node {
		on := mode == target
		bg, fg := colClear, colMuted
		if on {
			bg, fg = colTabActive, colActiveText
		}
		return core.View{
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
			Children: []core.Node{
				studioBtn(testID, lbl, icon, bg, fg, colClear, 28, 6, 12, 600, func() {
					l.SetMode(target)
				}),
			},
		}
	}
	modeSwitcher := core.View{
		TestID: "sidebar-mode-switcher",
		Style: core.Style{
			Direction:    core.Row,
			Gap:          2,
			Padding:      core.All(3),
			Background:   colBg,
			BorderWidth:  1,
			BorderColor:  colBorder,
			CornerRadius: 7,
			Transition:   trTheme,
		},
		Children: []core.Node{
			modeBtn("mode-switch-app", l.tr("应用", "App"), lucide.AppWindow, ModeApp),
			modeBtn("mode-switch-game", l.tr("游戏", "Game"), lucide.Gamepad2, ModeGame),
		},
	}

	newBtnLabel := l.tr("+ 新建游戏", "+ New Game")
	newBtnAction := func() { l.OpenNewProject("starter") }
	if isAppMode {
		newBtnLabel = l.tr("+ 新建 App", "+ New App")
		newBtnAction = func() { l.OpenNewApp("nsgo-go") }
	}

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
			Transition:  trTheme,
		},
		Children: []core.Node{
			// Brand logo header
			core.View{
				TestID: "nav-brand",
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Symmetric(4, 8),
					CornerRadius: 8,
					Cursor:       core.CursorPointer,
					Opacity:      core.Alpha(1),
					Transform:    core.Transform{Scale: 1},
					Transition:   trFast,
					Hover:        &core.Style{Background: colNavHover},
					Active:       &core.Style{Transform: core.Transform{Scale: 0.98}, Opacity: core.Alpha(0.90)},
				},
				OnPress: func(core.PressEvent) { l.Navigate(ViewHome) },
				Children: []core.Node{
					nsgoBrandLogo(32),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 4},
						Children: []core.Node{
							core.Text{Content: "NSGo", Style: core.Style{FontSize: 18, FontWeight: 700, Color: colText}},
							core.Text{Content: l.appBrandSuffix(), Style: core.Style{FontSize: 18, FontWeight: 500, Color: colMuted}},
						},
					},
				},
			},
			// Workspace mode switcher: pure NSGo App vs NSGo Game Studio
			modeSwitcher,
			// Scrollable navigation body
			ui.ScrollView{
				EdgeColor:    func() core.Color { return colSidebar },
				Style:        core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				ContentStyle: core.Style{Gap: 18},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Gap: 4},
						Children: navChildren,
					},
					outlineBtn("nav-new-project", newBtnLabel, colAccentText, colAccent, 36, newBtnAction),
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
							Cursor:       core.CursorPointer,
							Opacity:      core.Alpha(1),
							Transform:    core.Transform{Scale: 1},
							Transition:   trFast,
							Hover:        &core.Style{Background: colNavHover},
							Active:       &core.Style{Transform: core.Transform{Scale: 0.985}, Opacity: core.Alpha(0.90)},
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

func pageView(cx *core.Scope, l *Launcher) core.Node {
	switch l.View() {
	case ViewHome:
		return homeView(l)
	case ViewProject:
		return projectDetailView(l)
	case ViewEngine:
		return engineView(l)
	case ViewKiln:
		return kilnView(l)
	case ViewDemos:
		return demosView(l)
	case ViewTemplates:
		return templatesView(l)
	case ViewComponents:
		return componentsView(l)
	case ViewDocs:
		return docsView(l)
	case ViewLibrary:
		return libraryView(l)
	case ViewProfile:
		return profileView(l)
	case ViewPlugins:
		return pluginsView(l)
	case ViewCommunity:
		return communityView(l)
	case ViewPluginHost:
		return pluginHostView(cx, l)
	case ViewSettings:
		return settingsView(l)
	default:
		return homeView(l)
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
					Cursor:       core.CursorPointer,
					Transform:    core.Transform{Scale: 1},
					Transition:   trFast,
					Hover:        &core.Style{Background: colFieldHover, BorderColor: colHoverCardRim},
					Active:       &core.Style{Transform: core.Transform{Scale: 0.992}},
				},
				OnPress: func(core.PressEvent) { l.OpenCommandPalette() },
				Children: []core.Node{
					core.Icon{SVG: lucide.Search(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: colMuted}},
					core.Text{
						Content: func() string {
							if l.Mode() == ModeApp {
								return l.tr("搜索或输入命令：应用、模板、组件、SDK、文档…", "Search or run a command: apps, templates, components, SDK, docs…")
							}
							return l.tr("搜索或输入命令：项目、Demo、文档、API…", "Search or run a command: projects, demos, docs, API…")
						}(),
						Style: core.Style{FlexGrow: 1, FontSize: 13, Color: colMuted},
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
								Cursor:       core.CursorPointer,
								Transform:    core.Transform{Scale: 1},
								Transition:   trFast,
								Hover:        &core.Style{Background: colFieldHover, BorderColor: colHoverCardRim},
								Active:       &core.Style{Transform: core.Transform{Scale: 0.94}},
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
							Cursor:       core.CursorPointer,
							Transform:    core.Transform{Scale: 1},
							Transition:   trFast,
							Hover:        &core.Style{Background: colFieldHover, BorderColor: colHoverCardRim},
							Active:       &core.Style{Transform: core.Transform{Scale: 0.94}},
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
							Cursor:         core.CursorPointer,
							Transform:      core.Transform{Scale: 1},
							Transition:     trFast,
							Hover:          &core.Style{BorderColor: colAccent, Transform: core.Transform{Scale: 1.06}},
							Active:         &core.Style{Transform: core.Transform{Scale: 0.94}},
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

func statusBarShell(rev *core.Signal[uint64], showLogSig *core.Signal[bool], l *Launcher) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			_ = rev.Get()
			return core.Style{
				Background:  colStatusBar,
				Borders:     core.Edges{Top: 1},
				BorderColor: colBorder,
				FlexShrink:  core.Shrink(0),
				Transition:  trTheme,
			}
		},
		Children: []core.Node{
			core.Presence{
				When: showLogSig.Get,
				Then: func(cx *core.Scope) core.Node {
					enter := drawerEnterSpec()
					m := core.NewMotion(cx, &enter)
					m.Exit(drawerExitSpec())
					var cached core.Node
					return core.View{
						Style: core.Style{
							Animated: m.Style(),
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = rev.Get()
								applyPalette(cx.Env().Dark())
								if (!cx.Present() || !l.ShowLog()) && cached != nil {
									return cached
								}
								cached = buildLogDrawerView(cx, l)
								return cached
							}),
						},
					}
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				applyPalette(cx.Env().Dark())
				return statusBarStrip(l)
			}),
		},
	}
}

func buildLogDrawerView(cx *core.Scope, l *Launcher) core.Node {
	entries := l.Logs()
	logNodes := make([]core.Node, 0, len(entries)+1)
	if len(entries) == 0 {
		logNodes = append(logNodes, core.Text{
			Content: l.tr("暂无构建日志", "No build logs yet"),
			Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted, LineHeight: 19},
		})
	} else {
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
	}
	copied := l.CopiedTarget() == "build-log"
	copyIcon := lucide.Copy
	copyLabel := l.tr("复制", "Copy")
	copyFg := colBody
	if copied {
		copyIcon = lucide.Check
		copyLabel = l.tr("已复制", "Copied")
		copyFg = colLive
	}
	return core.View{
		TestID: "status-log-drawer",
		Style: core.Style{
			Borders:     core.Edges{Bottom: 1},
			BorderColor: colBorder,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 20),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colBorder,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.Text{
								Content: l.tr("构建日志", "Build Log"),
								Style:   core.Style{FontSize: 12, FontWeight: 600, Color: colSecondary},
							},
							core.Text{
								Content: fmt.Sprintf(l.tr("%d 行", "%d lines"), len(entries)),
								Style:   core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted},
							},
						},
					},
					studioBtn("status-log-copy", copyLabel, copyIcon, colBtn, copyFg, colBtnRim, 24, 10, 12, 500, func() {
						if text := l.CopyLogs(); text != "" {
							cx.SetClipboard(text)
						}
					}),
				},
			},
			ui.ScrollView{
				EdgeColor: func() core.Color { return colStatusBar },
				Style: core.Style{
					MaxHeight: core.Pt(180),
				},
				ContentStyle: core.Style{
					Padding: core.Symmetric(10, 20),
					Gap:     4,
				},
				Children: logNodes,
			},
		},
	}
}

func statusBarStrip(l *Launcher) core.Node {
	activeDl, _, dlStatus := l.ActiveDownloads()
	dlDot := colIdleDot
	dlActive := len(activeDl) > 0
	if dlActive {
		dlDot = colAccent
	}
	lastText, lastLvl := l.LastBuildSummary()
	lastCol := colSecondary
	if lastLvl == LogAccent {
		lastCol = colAccentText
	} else if lastLvl == LogError {
		lastCol = colDanger
	}
	devRunning := false
	devDotCol := colAccent
	for _, p := range l.Projects() {
		if p.DevRunning {
			devRunning = true
			if p.DevReady {
				lastText = fmt.Sprintf("%s · %s", p.Name, l.tr("运行中", "Running"))
				lastCol = colLive
				devDotCol = colLive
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

	dlIndicator := statusDot(dlDot, 7)
	if dlActive {
		dlIndicator = pulsingStatusDot(dlDot, 7)
	}

	statusBtnStyle := core.Style{
		Direction:    core.Row,
		AlignItems:   core.AlignCenter,
		Gap:          6,
		Padding:      core.Symmetric(3, 6),
		CornerRadius: 4,
		Cursor:       core.CursorPointer,
		Opacity:      core.Alpha(1),
		Transition:   trFast,
		Hover:        &core.Style{Background: colNavHover},
		Active:       &core.Style{Opacity: core.Alpha(0.75)},
	}

	lastBuildNode := core.Node(core.Text{
		TestID:  "status-last-build",
		Content: lastText,
		Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: lastCol},
	})
	if devRunning {
		lastBuildNode = core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
			Children: []core.Node{
				pulsingStatusDot(devDotCol, 7),
				lastBuildNode,
			},
		}
	}

	leftStatus := []core.Node{
		core.View{
			TestID: "status-engine-btn",
			Style:  statusBtnStyle,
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
	}
	if l.Mode() != ModeApp {
		leftStatus = append(leftStatus, core.View{
			TestID: "status-dl-btn",
			Style:  statusBtnStyle,
			OnPress: func(core.PressEvent) {
				l.ToggleDownloads()
			},
			Children: []core.Node{
				dlIndicator,
				core.Text{
					Content: dlStatus,
					Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary},
				},
			},
		})
	}
	leftStatus = append(leftStatus, lastBuildNode)

	return core.View{
		TestID: "launcher-status-bar",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(36),
			Padding:        core.Symmetric(0, 14),
			Gap:            16,
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: leftStatus,
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: statusRightChildren(l, logBtnLabel),
			},
		},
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
		st := core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          6,
			Padding:      core.Symmetric(3, 6),
			CornerRadius: 4,
			Transition:   trFast,
		}
		if press != nil {
			st.Cursor = core.CursorPointer
			st.Hover = &core.Style{Background: colNavHover}
			st.Active = &core.Style{Opacity: core.Alpha(0.75)}
		}
		out = append(out, core.View{
			TestID:  "status-plugin-" + item.ID,
			Style:   st,
			OnPress: press,
			Children: []core.Node{
				statusDot(dot, 6),
				core.Text{Content: txt, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
			},
		})
	}
	docStatus := l.tr("文档已离线同步", "Docs synced offline")
	if l.Mode() == ModeApp {
		docStatus = fmt.Sprintf(l.tr("NSGo 文档 · %d 篇", "NSGo Docs · %d"), len(l.ModeDocArticles()))
	} else if !l.IsSeeded() {
		if l.HasLiveDocs() {
			docStatus = fmt.Sprintf(l.tr("本地文档 · %d 篇", "Local docs · %d"), len(l.DocArticles()))
		} else {
			docStatus = l.tr("内置参考文档", "Built-in docs")
		}
	}
	out = append(out,
		core.View{
			TestID: "status-docs-btn",
			Style: core.Style{
				Padding:      core.Symmetric(3, 6),
				CornerRadius: 4,
				Cursor:       core.CursorPointer,
				Transition:   trFast,
				Hover:        &core.Style{Background: colNavHover},
				Active:       &core.Style{Opacity: core.Alpha(0.75)},
			},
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

// Temporary: measures the Windows selection for a launcher change.
