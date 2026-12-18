package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func engineView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	projects := l.ModeProjects()
	engines := l.Engines()
	defID := l.DefaultEngineID()
	activeTab := l.EngineTab()

	defVer := shortEngineVersion(l.DefaultEngineVersion())
	edState := l.Editors()
	summary := l.tr(
		fmt.Sprintf("已安装 %d 个引擎 · 编辑器 %s", len(engines), edState.Default.Version),
		fmt.Sprintf("%d engines · Editor %s", len(engines), edState.Default.Version),
	)
	if isAppMode {
		summary = l.tr(
			fmt.Sprintf("已安装 %d 个 · 默认 %s", len(engines), defVer),
			fmt.Sprintf("%d installed · Default %s", len(engines), defVer),
		)
	}

	pageTitle := l.tr("引擎与编辑器", "Engines & Editor")
	settingsBtnLbl := l.tr("引擎设置", "Engine Settings")
	compatLbl := l.tr("项目兼容性", "Compatibility")
	if isAppMode {
		pageTitle = "NSGo SDK"
		settingsBtnLbl = l.tr("SDK 设置", "SDK Settings")
		compatLbl = l.tr("应用兼容性", "App Compatibility")
	}

	// Top-level tabs matching Plugins/Templates visual language.
	var tabSpecs [][2]string
	if isAppMode {
		tabSpecs = [][2]string{
			{"versions", l.tr("版本管理", "Versions")},
			{"compat", compatLbl},
		}
		if len(projects) > 0 {
			tabSpecs[1][1] = fmt.Sprintf("%s (%d)", tabSpecs[1][1], len(projects))
		}
	} else {
		edTabLbl := l.tr("编辑器", "Editor")
		if len(edState.Installed) > 0 {
			edTabLbl = fmt.Sprintf("%s (%d)", edTabLbl, len(edState.Installed))
		}
		compatTabLbl := compatLbl
		if len(projects) > 0 {
			compatTabLbl = fmt.Sprintf("%s (%d)", compatLbl, len(projects))
		}
		tabSpecs = [][2]string{
			{"versions", l.tr("引擎版本", "Engine Versions")},
			{"editor", edTabLbl},
			{"compat", compatTabLbl},
		}
	}
	tabNodes := make([]core.Node, 0, len(tabSpecs))
	for _, ts := range tabSpecs {
		id, lbl := ts[0], ts[1]
		on := activeTab == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
		}
		tabNodes = append(tabNodes, studioBtn("engine-tab-"+id, lbl, nil, bg, fg, colClear, 30, 14, 13, 500, func() {
			l.SetEngineTab(id)
		}))
	}

	var body core.Node
	switch {
	case activeTab == "compat":
		body = engineCompatibilityPane(l, projects, engines, defID)
	case !isAppMode && activeTab == "editor":
		body = editorManagerPane(l, edState)
	default:
		body = engineVersionsPane(l, engines, defID)
	}

	headerActions := []core.Node{
		secondaryBtn("engine-refresh", l.tr("刷新", "Refresh"), lucide.RefreshCw, 34, func() {
			l.RefreshEngines()
			l.RefreshReleases()
			if !isAppMode {
				l.RefreshEditors()
				l.RefreshEditorReleases(true)
			}
		}),
		secondaryBtn("engine-add-local", l.tr("添加本地构建", "Add Local Build"), lucide.Code, 34, func() {
			l.AddLocalEngine()
		}),
		secondaryBtn("engine-settings-btn", settingsBtnLbl, lucide.Settings, 34, func() {
			l.SetSettingsSection("engine")
			l.Navigate(ViewSettings)
		}),
	}
	if !isAppMode {
		launchLbl := l.tr("启动编辑器", "Launch Editor")
		if edState.StandaloneOpen {
			launchLbl = l.tr("停止编辑器", "Stop Editor")
			headerActions = append([]core.Node{
				secondaryBtn("editor-stop-standalone", launchLbl, lucide.Square, 34, func() {
					l.StopStandaloneEditor()
				}),
			}, headerActions...)
		} else {
			headerActions = append([]core.Node{
				primaryBtn("editor-launch-default", launchLbl, lucide.Play, 34, func() {
					l.LaunchStandaloneEditor("")
				}),
			}, headerActions...)
		}
	}

	return core.View{
		TestID: "view-engine",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			// Header
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10},
						Children: []core.Node{
							core.Text{Content: pageTitle, Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
							core.Text{Content: summary, Style: core.Style{FontSize: 13, Color: colMuted}},
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, Gap: 8},
						Children: headerActions,
					},
				},
			},
			// Compact toolbar: section tabs on left, build target toolchains + doctor on right.
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 12},
				Children: []core.Node{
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
					engineToolchainStrip(l),
				},
			},
			body,
		},
	}
}

func engineToolchainStrip(l *Launcher) core.Node {
	seeded := l.IsSeeded()
	chips := make([]core.Node, 0, len(AllPlatforms)+2)
	chips = append(chips, core.Text{
		Content: l.tr("工具链", "Toolchains"),
		Style:   core.Style{FontSize: 12, Color: colMuted},
	})
	for _, p := range AllPlatforms {
		pl := p
		on := l.EngineTargetInstalled(pl.ID)
		dotCol := colIdleDot
		txtCol := colMuted
		if on {
			dotCol = colLive
			txtCol = colBody
		}
		var press func(core.PressEvent)
		if seeded {
			press = func(core.PressEvent) { l.ToggleEngineTarget(pl.ID) }
		}
		chipStyle := core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          6,
			Padding:      core.Symmetric(4, 9),
			Background:   colField,
			BorderWidth:  1,
			BorderColor:  colFieldRim,
			CornerRadius: 5,
			Transform:    core.Transform{Scale: 1},
			Transition:   trFast,
		}
		if press != nil {
			chipStyle.Cursor = core.CursorPointer
			chipStyle.Hover = &core.Style{Background: colFieldHover, BorderColor: colHoverCardRim}
			chipStyle.Active = &core.Style{Transform: core.Transform{Scale: 0.96}}
		}
		chips = append(chips, core.View{
			TestID:  "engine-target-" + string(pl.ID),
			Style:   chipStyle,
			OnPress: press,
			Children: []core.Node{
				statusDot(dotCol, 6),
				core.Text{Content: pl.Name, Style: core.Style{FontSize: 12, Color: txtCol}},
			},
		})
	}
	chips = append(chips, ghostBtn("engine-doctor-btn", "nsgo doctor", colAccentText, 26, func() { l.RunDoctor() }))
	return core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
		Children: chips,
	}
}

func engineVersionsPane(l *Launcher, engines []EngineInstall, defID string) core.Node {
	isAppMode := l.Mode() == ModeApp
	activeCh := l.EngineChannel()
	nsgoAvail := l.AvailableReleasesFor(activeCh, "NSGo")
	gameAvail := l.AvailableReleasesFor(activeCh, "NSGo Game")
	var avail []AvailableRelease
	if isAppMode {
		avail = nsgoAvail
	} else {
		avail = l.AvailableReleases(activeCh)
	}
	cfg := l.Config()

	// Installed engines list (show first 4 by default when many versions are cached, with smooth expand toggle)
	const installedCollapseLimit = 4
	instExpanded := l.EngineListExpanded("installed")
	visibleEngines := engines
	hiddenInstalled := 0
	if !instExpanded && len(engines) > installedCollapseLimit {
		visibleEngines = engines[:installedCollapseLimit]
		hiddenInstalled = len(engines) - installedCollapseLimit
	}

	instRows := make([]core.Node, 0, len(visibleEngines)+2)
	if len(engines) == 0 {
		instRows = append(instRows, core.View{
			Style: core.Style{Padding: core.Symmetric(20, 20)},
			Children: []core.Node{
				core.Text{
					Content: l.tr("未在 GOMODCACHE 或引擎目录中检测到已安装的 NSGo 版本，可在下方安装或添加本地源码。", "No installed NSGo versions found in GOMODCACHE or engine directory. Install one below or add a local checkout."),
					Style:   core.Style{FontSize: 13, Color: colMuted},
				},
			},
		})
	}
	for i, e := range visibleEngines {
		eng := e
		isLast := i == len(visibleEngines)-1 && hiddenInstalled == 0 && !instExpanded
		isDef := eng.ID == defID
		users := l.EngineUsers(eng.Version)
		usage := l.tr("未被使用", "Unused")
		if isDef {
			usage = l.tr("新项目默认使用", "Default for new projects")
			if len(users) > 0 {
				usage += " · " + strings.Join(users, "、")
			}
		} else if eng.IsLocal {
			usage = l.tr("本地源码构建", "Local source build")
		} else if len(users) > 0 {
			usage = strings.Join(users, "、")
		}

		chipBg := colBtn
		chipFg := colBody
		if isDef {
			chipBg = core.RGBA(0x2563EB, 0.14)
			chipFg = colAccentText
		} else if eng.Channel == "Nightly" {
			chipBg = core.RGBA(0xFFC14D, 0.12)
			chipFg = colWarn
		}

		titleKids := []core.Node{
			core.Text{Content: eng.Channel, Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText, FlexShrink: core.Shrink(0)}},
			core.Text{Content: shortEngineVersion(eng.Version), Style: core.Style{FontFamily: monoFont, FontSize: 13, Color: colBody, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextOverflow: core.EllipsizeTail}},
		}
		if isDef {
			titleKids = append(titleKids, badgePill(l.tr("默认", "Default"), colAccent, colWhite, false))
		}

		actions := make([]core.Node, 0, 2)
		if !isDef {
			rmWord := l.tr("卸载", "Uninstall")
			if eng.IsLocal {
				rmWord = l.tr("移除", "Remove")
			}
			actions = append(actions, studioBtnWidth("engine-remove-"+eng.ID, rmWord, colClear, colDangerText, core.RGBA(0xFF5C7A, 0.35), 68, 32, 12, 500, func() {
				l.RemoveEngine(eng.ID)
			}))
		} else {
			actions = append(actions, core.View{Style: core.Style{Width: core.Pt(68), FlexShrink: core.Shrink(0)}})
		}
		if isDef {
			actions = append(actions, studioBtnWidth("engine-open-"+eng.ID, l.tr("打开目录", "Open Folder"), colBtn, colText, colBtnRim, 92, 32, 13, 500, func() {
				l.RevealPath(eng.Path)
			}))
		} else {
			actions = append(actions, studioBtnWidth("engine-default-"+eng.ID, l.tr("设为默认", "Set Default"), colBtn, colText, colBtnRim, 92, 32, 13, 500, func() {
				l.SetDefaultEngine(eng.ID)
			}))
		}

		rowStyle := core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(14, 18),
			Gap:        14,
			Transition: trRow,
			Hover:      rowHoverStyle(),
		}
		if !isLast {
			rowStyle.Borders = core.Edges{Bottom: 1}
			rowStyle.BorderColor = colCardBorder
		}

		instRows = append(instRows, core.View{
			TestID: "engine-installed-" + eng.ID,
			Style:  rowStyle,
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(36),
						Height:         core.Pt(36),
						CornerRadius:   6,
						Background:     chipBg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
					},
					Children: []core.Node{
						core.Icon{SVG: lucide.Box(), Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), Color: chipFg}},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3, Overflow: core.Hidden},
					Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: titleKids},
						core.Text{Content: eng.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail}},
					},
				},
				core.Text{Content: usage, Style: core.Style{FontSize: 12, Color: colSecondary, FlexShrink: core.Shrink(0)}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, FlexShrink: core.Shrink(0)}, Children: actions},
			},
		})
	}
	if len(engines) > installedCollapseLimit {
		toggleLbl := fmt.Sprintf(l.tr("展开其余 %d 个已安装版本", "Show %d more installed versions"), hiddenInstalled)
		if instExpanded {
			toggleLbl = l.tr("收起已安装列表", "Show fewer installed versions")
		}
		instRows = append(instRows, core.View{
			Style: core.Style{
				Direction:      core.Row,
				JustifyContent: core.JustifyCenter,
				Padding:        core.Symmetric(8, 16),
				Background:     colSidebar,
				Borders:        core.Edges{Top: 1},
				BorderColor:    colCardBorder,
			},
			Children: []core.Node{
				ghostBtn("engine-installed-toggle", toggleLbl, colAccentText, 26, func() {
					l.ToggleEngineListExpanded("installed")
				}),
			},
		})
	}

	// Channel dropdown options for Available Releases
	chOptions := []ui.Option[ReleaseChannel]{
		{Value: ChannelStable, Label: l.tr("Stable · 正式版", "Stable")},
		{Value: ChannelRC, Label: l.tr("RC · 发布候选", "RC")},
		{Value: ChannelBeta, Label: l.tr("Beta · 测试版", "Beta")},
		{Value: ChannelNightly, Label: l.tr("Nightly · 每日构建", "Nightly")},
	}

	const availCollapseLimit = 3
	buildComponentCard := func(listKey, title, modPath string, rels []AvailableRelease) core.Node {
		expanded := l.EngineListExpanded(listKey)
		visible := rels
		hidden := 0
		if !expanded && len(rels) > availCollapseLimit {
			visible = rels[:availCollapseLimit]
			hidden = len(rels) - availCollapseLimit
		}
		cardRows := make([]core.Node, 0, len(visible)+2)
		// Card header: component name + module path + count
		cardRows = append(cardRows, core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(11, 16),
				Background:     colSidebar,
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    colCardBorder,
				Gap:            8,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{Content: title, Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText, FlexShrink: core.Shrink(0)}},
						core.Text{Content: modPath, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
					},
				},
				core.Text{
					Content: fmt.Sprintf("%d %s", len(rels), l.tr("个版本", "releases")),
					Style:   core.Style{FontSize: 11, Color: colMuted, FlexShrink: core.Shrink(0)},
				},
			},
		})
		for i, rel := range visible {
			r := rel
			done := l.IsEngineInstalled(r.Version)
			busy := l.EngineInstalling(r.Version)
			btnTxt := l.tr("安装", "Install")
			if busy {
				btnTxt = l.tr("安装中...", "Installing...")
			} else if done {
				btnTxt = l.tr("已安装", "Installed")
			}

			leftKids := []core.Node{
				core.Text{
					Content: shortEngineVersion(r.Version),
					Style: core.Style{
						FontFamily: monoFont,
						FontSize:   13,
						FontWeight: func() core.FontWeight {
							if i == 0 {
								return 600
							}
							return 500
						}(),
						Color: colText,
					},
				},
			}
			if r.Note != "" {
				leftKids = append(leftKids, badgePill(r.Note, core.RGBA(0x2563EB, 0.14), colAccentText, false))
			}

			isLastRow := i == len(visible)-1 && len(rels) <= availCollapseLimit
			rowStyle := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(11, 16),
				Gap:            10,
				Transition:     trRow,
				Hover:          rowHoverStyle(),
			}
			if !isLastRow {
				rowStyle.Borders = core.Edges{Bottom: 1}
				rowStyle.BorderColor = colRowBorder
			}

			var actionBtn core.Node
			if i == 0 && !done && !busy {
				actionBtn = studioBtnWidth("engine-install-"+r.Version, btnTxt, colAccent, colWhite, colClear, 84, 28, 12, 600, func() {
					l.InstallRelease(r)
				})
			} else {
				actionBtn = studioBtnWidth("engine-install-"+r.Version, btnTxt, colBtn, colText, colBtnRim, 84, 28, 12, 500, func() {
					l.InstallRelease(r)
				})
			}

			cardRows = append(cardRows, core.View{
				Style: rowStyle,
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: leftKids,
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)},
						Children: []core.Node{
							ghostBtn("engine-changelog-"+r.Version, l.tr("更新日志", "Changelog"), colAccentText, 26, func() {
								l.OpenReleaseChangelog(r)
							}),
							actionBtn,
						},
					},
				},
			})
		}
		if len(rels) > availCollapseLimit {
			toggleLbl := fmt.Sprintf(l.tr("查看其余 %d 个历史版本", "Show %d older versions"), hidden)
			if expanded {
				toggleLbl = l.tr("收起历史版本", "Show fewer")
			}
			cardRows = append(cardRows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifyCenter,
					Padding:        core.Symmetric(8, 16),
					Background:     colSidebar,
				},
				Children: []core.Node{
					ghostBtn("engine-avail-more-"+listKey, toggleLbl, colAccentText, 26, func() {
						l.ToggleEngineListExpanded(listKey)
					}),
				},
			})
		}
		return cardBox(cardRows...)
	}

	var availContent core.Node
	if l.ReleasesLoading() && len(avail) == 0 {
		loadingMsg := l.tr("正在从 Go 模块代理查询最新 NSGo 与 NSGo Game 版本...", "Fetching available NSGo and NSGo Game releases via Go module proxy...")
		if isAppMode {
			loadingMsg = l.tr("正在从 Go 模块代理查询最新 NSGo SDK 版本...", "Fetching available NSGo SDK releases via Go module proxy...")
		}
		availContent = cardBox(core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{
					Content: loadingMsg,
					Style:   core.Style{FontSize: 13, Color: colSecondary},
				},
			},
		})
	} else if relErr := l.ReleasesError(); relErr != "" && len(avail) == 0 {
		availContent = cardBox(core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(18, 20), Gap: 12},
			Children: []core.Node{
				core.Text{
					Content: l.tr("无法获取线上版本：", "Failed to fetch releases: ") + relErr,
					Style:   core.Style{FlexGrow: 1, FontSize: 13, Color: colDangerText},
				},
				outlineBtn("engine-retry-releases", l.tr("重试", "Retry"), colBody, colBtnRim, 32, func() {
					l.RefreshReleases()
				}),
			},
		})
	} else if len(avail) == 0 {
		betaBtn := l.tr("有新版本时通知我", "Notify me on release")
		if l.BetaWatched() {
			betaBtn = l.tr("已订阅", "Subscribed")
		}
		emptyDesc := l.tr("当前渠道暂无可安装版本。NSGo 目前只发 Stable 和 Nightly，NSGo Game 另有 RC。", "No releases on this channel yet. NSGo publishes Stable and Nightly; NSGo Game also publishes RC.")
		if isAppMode {
			emptyDesc = l.tr("当前渠道暂无可安装的 NSGo SDK 版本。NSGo SDK 目前提供 Stable 与 Nightly 渠道。", "No NSGo SDK releases on this channel yet. NSGo SDK publishes on Stable and Nightly.")
		}
		availContent = cardBox(core.View{
			TestID: "engine-beta-empty",
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(18, 20),
				Gap:            12,
			},
			Children: []core.Node{
				core.Text{
					Content: emptyDesc,
					Style:   core.Style{FlexGrow: 1, FontSize: 13, Color: colSecondary},
				},
				outlineBtn("engine-beta-watch", betaBtn, colBody, colBtnRim, 32, func() {
					l.ToggleBetaWatch()
				}),
			},
		})
	} else if isAppMode {
		availContent = buildComponentCard("nsgo", "NSGo SDK", "github.com/nsgo-dev/nsgo", nsgoAvail)
	} else {
		var cards []core.Node
		if len(gameAvail) > 0 {
			cards = append(cards, buildComponentCard("game", l.tr("NSGo Game（游戏引擎层）", "NSGo Game"), "github.com/nsgo-dev/nsgo-game", gameAvail))
		}
		if len(nsgoAvail) > 0 {
			cards = append(cards, buildComponentCard("nsgo", l.tr("NSGo SDK（底层框架）", "NSGo SDK"), "github.com/nsgo-dev/nsgo", nsgoAvail))
		}
		if len(cards) == 1 {
			availContent = cards[0]
		} else {
			availContent = core.View{
				Style: core.Style{
					Display:             core.DisplayGrid,
					Width:               core.Pct(100),
					GridTemplateColumns: "repeat(2, 1fr)",
					AlignItems:          core.AlignStart,
					Gap:                 16,
				},
				Children: cards,
			}
		}
	}

	channelNotes := map[ReleaseChannel]string{
		ChannelStable:  l.tr("Stable：正式发布，适合要上线的项目。", "Stable: official releases suited for shipping projects."),
		ChannelRC:      l.tr("RC：发布候选，接口已冻结，只修 bug。", "RC: release candidates with frozen APIs, bug fixes only."),
		ChannelBeta:    l.tr("Beta：功能基本完成，接口还可能调整。", "Beta: feature complete; APIs may still change."),
		ChannelNightly: l.tr("Nightly：每天从 main 自动构建，可能有破坏性变更。", "Nightly: daily builds from main; may contain breaking changes."),
	}

	storageInfo := fmt.Sprintf("%s · %s %s", cfg.EngineDir, l.tr("已用", "Used"), l.EngineUsedSizeLabel())

	return core.View{
		Style: core.Style{Gap: 24},
		Children: []core.Node{
			// Installed section
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 12},
						Children: []core.Node{
							core.Text{Content: l.tr("已安装", "Installed"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
							core.Text{Content: storageInfo, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
						},
					},
					cardBox(instRows...),
				},
			},
			// Available releases section
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
						Children: []core.Node{
							core.Text{Content: l.tr("可安装版本", "Available Versions"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
							ui.Select[ReleaseChannel]{
								TestID:   "engine-channel-select",
								Value:    func() ReleaseChannel { return activeCh },
								Options:  chOptions,
								OnChange: func(ch ReleaseChannel) { l.SetEngineChannel(ch) },
								Style:    core.Style{Width: core.Pt(190), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
							},
						},
					},
					availContent,
					core.Text{Content: channelNotes[activeCh], Style: core.Style{FontSize: 12, Color: colMuted}},
				},
			},
		},
	}
}

func engineCompatibilityPane(l *Launcher, projects []Project, engines []EngineInstall, defID string) core.Node {
	recheckLabel := l.tr("重新检查", "Recheck")
	if l.RecheckingCompatibility() {
		recheckLabel = l.tr("检查中...", "Checking...")
	} else if l.RecheckedCompatibility() {
		recheckLabel = l.tr("刚刚检查过", "Checked just now")
	}

	if len(projects) == 0 {
		return cardBox(core.View{
			Style: core.Style{Padding: core.Symmetric(32, 24), AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.Text{
					Content: l.tr("工作台暂无项目", "No projects in workspace"),
					Style:   core.Style{FontSize: 14, FontWeight: 500, Color: colText},
				},
				core.Text{
					Content: l.tr("新建或导入项目后，可在此对比各已安装引擎版本的兼容性。", "Create or import a project to compare compatibility across installed engine versions."),
					Style:   core.Style{FontSize: 13, Color: colMuted},
				},
			},
		})
	}

	type matrixCol struct {
		ver   string
		label string
		sub   string
		warn  bool
	}
	var matrixCols []matrixCol
	for _, e := range selectPriorityEngines(engines, defID, 4) {
		sub := e.Channel
		if e.ID == defID {
			sub += " · " + l.tr("默认", "Default")
		}
		matrixCols = append(matrixCols, matrixCol{
			ver:   e.Version,
			label: shortEngineVersion(e.Version),
			sub:   sub,
			warn:  e.Channel == "Nightly",
		})
	}
	if len(matrixCols) == 0 {
		dv := l.DefaultEngineVersion()
		matrixCols = []matrixCol{{ver: dv, label: shortEngineVersion(dv), sub: "Stable", warn: false}}
	}

	headerCells := []core.Node{
		core.Text{Content: l.tr("项目", "Project"), Style: core.Style{Width: core.Pt(180), FlexShrink: core.Shrink(0), FontSize: 13, FontWeight: 500, Color: colSecondary}},
	}
	for _, col := range matrixCols {
		vc := colText
		if col.warn {
			vc = colWarn
		}
		headerCells = append(headerCells, core.View{
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
			Children: []core.Node{
				core.Text{Content: col.label, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: vc, TextOverflow: core.EllipsizeTail}},
				core.Text{Content: col.sub, Style: core.Style{FontSize: 12, Color: colSecondary, TextOverflow: core.EllipsizeTail}},
			},
		})
	}
	matrixRows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(12, 18),
				Gap:         12,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: headerCells,
		},
	}
	for i, p := range projects {
		isLast := i == len(projects)-1
		cells := []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(180), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					projectIconFor(p, 20, 5),
					core.Text{Content: p.Name, Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
				},
			},
		}
		for _, col := range matrixCols {
			compat := l.ProjectCompat(p.ID, col.ver)
			lbl, bg, fg := compatBadgeSpec(l, compat, l.IsSeeded())
			cells = append(cells, core.View{
				Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignStart},
				Children: []core.Node{
					badgePill(lbl, bg, fg, false),
				},
			})
		}
		rowStyle := core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(12, 18),
			Gap:        12,
		}
		if !isLast {
			rowStyle.Borders = core.Edges{Bottom: 1}
			rowStyle.BorderColor = colCardBorder
		}
		matrixRows = append(matrixRows, core.View{
			Style:    rowStyle,
			Children: cells,
		})
	}

	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16},
						Children: []core.Node{
							legendDot(colAccentText, l.tr("当前锁定", "Locked")),
							legendDot(colLive, l.tr("可直接切换", "Compatible")),
							legendDot(colWarnDot, l.tr("有破坏性变更，需要改代码", "Breaking changes, code edits required")),
						},
					},
					secondaryBtn("engine-recheck", recheckLabel, nil, 32, func() {
						l.RecheckCompatibility()
					}),
				},
			},
			cardBox(matrixRows...),
		},
	}
}

func legendDot(c core.Color, label string) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			statusDot(c, 8),
			core.Text{Content: label, Style: core.Style{FontSize: 12, Color: colSecondary}},
		},
	}
}

func editorManagerPane(l *Launcher, st EditorsState) core.Node {
	lang := l.Language()
	var sections []core.Node

	// 1. Active running editor instances (if any)
	if st.StandaloneOpen || len(st.RunningProjects) > 0 {
		var runRows []core.Node
		if st.StandaloneOpen {
			runRows = append(runRows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(10, 16),
					Gap:            12,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							statusDot(colLive, 7),
							core.Text{Content: st.Default.DisplayName(lang) + l.tr("（独立启动）", " (Standalone)"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
						},
					},
					outlineBtn("editor-running-stop-standalone", l.tr("停止", "Stop"), colDangerText, core.RGBA(0xFF5C7A, 0.35), 28, func() {
						l.StopStandaloneEditor()
					}),
				},
			})
		}
		for _, p := range st.RunningProjects {
			proj := p
			runRows = append(runRows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(10, 16),
					Gap:            12,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colRowBorder,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							statusDot(colLive, 7),
							core.Text{Content: proj.Name, Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
							core.Text{Content: proj.Path, Style: core.Style{FontFamily: monoFont, FontSize: 11.5, Color: colMuted}},
						},
					},
					outlineBtn("editor-running-stop-"+proj.ID, l.tr("停止", "Stop"), colDangerText, core.RGBA(0xFF5C7A, 0.35), 28, func() {
						l.StopProjectEditor(proj.ID)
					}),
				},
			})
		}
		sections = append(sections, core.View{
			TestID: "editor-running-section",
			Style:  core.Style{Gap: 8},
			Children: []core.Node{
				core.Text{Content: l.tr("正在运行的编辑器", "Running Editors"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
				cardBox(runRows...),
			},
		})
	}

	// 2. Installed Editors
	instRows := make([]core.Node, 0, len(st.Installed))
	for i, ed := range st.Installed {
		item := ed
		isDef := item.ID == st.DefaultID
		isLast := i == len(st.Installed)-1

		sourceTag := l.tr("启动器托管", "Managed")
		switch item.Source {
		case "system":
			sourceTag = l.tr("系统已安装", "System App")
		case "builtin":
			sourceTag = l.tr("内置", "Built-in")
		}

		titleKids := []core.Node{
			core.Text{Content: item.DisplayName(lang), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
			badgePill(sourceTag, colField, colSecondary, false),
		}
		if isDef {
			titleKids = append(titleKids, badgePill(l.tr("默认", "Default"), colAccent, colWhite, false))
		}

		subText := item.Path
		if item.SizeBytes > 0 {
			subText += " · " + formatByteSize(item.SizeBytes)
		}

		var actions []core.Node
		if item.Source == "managed" && !isDef {
			actions = append(actions, studioBtnWidth("editor-remove-"+item.ID, l.tr("卸载", "Uninstall"), colClear, colDangerText, core.RGBA(0xFF5C7A, 0.35), 64, 30, 12, 500, func() {
				l.RemoveEditor(item.ID)
			}))
		}
		if item.Source != "builtin" && item.Path != "" {
			edPath := item.Path
			actions = append(actions, outlineBtn("editor-reveal-"+item.ID, l.tr("打开目录", "Reveal"), colBody, colBtnRim, 30, func() {
				l.RevealPath(edPath)
			}))
		}
		if !isDef {
			actions = append(actions, studioBtnWidth("editor-default-"+item.ID, l.tr("设为默认", "Set Default"), colBtn, colText, colBtnRim, 86, 30, 12.5, 500, func() {
				l.SetDefaultEditor(item.ID)
			}))
		}
		launchBg, launchFg, launchRim := colBtn, colText, colBtnRim
		if isDef {
			launchBg, launchFg, launchRim = colAccent, colWhite, colClear
		}
		actions = append(actions, studioBtn("editor-launch-"+item.ID, l.tr("启动", "Launch"), lucide.Play, launchBg, launchFg, launchRim, 30, 12, 12.5, 600, func() {
			l.LaunchStandaloneEditor(item.ID)
		}))

		chipBg, chipFg := colBtn, colBody
		if isDef {
			chipBg = core.RGBA(0x2563EB, 0.14)
			chipFg = colAccentText
		}
		rowStyle := core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(14, 18),
			Gap:        14,
			Transition: trRow,
			Hover:      rowHoverStyle(),
		}
		if !isLast {
			rowStyle.Borders = core.Edges{Bottom: 1}
			rowStyle.BorderColor = colCardBorder
		}

		instRows = append(instRows, core.View{
			TestID: "editor-installed-" + item.ID,
			Style:  rowStyle,
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(36),
						Height:         core.Pt(36),
						CornerRadius:   6,
						Background:     chipBg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
					},
					Children: []core.Node{
						core.Icon{SVG: lucide.PenTool(), Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), Color: chipFg}},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3, Overflow: core.Hidden},
					Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8}, Children: titleKids},
						core.Text{Content: subText, MaxLines: 1, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail}},
					},
				},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)}, Children: actions},
			},
		})
	}

	sections = append(sections, core.View{
		TestID: "editor-installed-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.Text{Content: l.tr("已安装的编辑器", "Installed Editors"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
					core.Text{Content: l.tr("在工作台点击「打开编辑器」时将使用默认版本", "Projects open with the default editor below"), Style: core.Style{FontSize: 12, Color: colMuted}},
				},
			},
			cardBox(instRows...),
		},
	})

	// 3. Active download progress bar (if downloading an editor release)
	if st.DownloadingTag != "" {
		pct := float32(st.DownloadPercent)
		stageTxt := fmt.Sprintf(l.tr("正在下载 NSGo Game Editor %s · %d%%", "Downloading NSGo Game Editor %s · %d%%"), st.DownloadingTag, st.DownloadPercent)
		if st.DownloadTotal > 0 {
			stageTxt = fmt.Sprintf(l.tr("正在下载 NSGo Game Editor %s · %d%% (%s / %s)", "Downloading NSGo Game Editor %s · %d%% (%s / %s)"), st.DownloadingTag, st.DownloadPercent, formatByteSize(st.DownloadBytes), formatByteSize(st.DownloadTotal))
		}
		if st.DownloadStage == "installing" {
			stageTxt = fmt.Sprintf(l.tr("正在挂载并安装 NSGo Game Editor %s...", "Installing NSGo Game Editor %s..."), st.DownloadingTag)
		}
		sections = append(sections, core.View{
			TestID: "editor-download-progress",
			Style: core.Style{
				Width:        core.Pct(100),
				Padding:      core.Symmetric(12, 16),
				Gap:          8,
				Background:   core.RGBA(0x2563EB, 0.08),
				BorderWidth:  1,
				BorderColor:  core.RGBA(0x2563EB, 0.30),
				CornerRadius: 8,
			},
			Children: []core.Node{
				core.Text{Content: stageTxt, Style: core.Style{FontSize: 12.5, FontWeight: 500, Color: colAccentText}},
				ui.Progress{
					Value: func() float32 { return pct },
					Label: l.tr("编辑器下载进度", "Editor download progress"),
					Style: core.Style{Width: core.Pct(100)},
				},
			},
		})
	}

	// 4. Downloadable standalone Editor releases from github.com/nsgo-dev/nsgo-game
	var relContent core.Node
	switch {
	case st.Loading && len(st.Releases) == 0:
		relContent = cardBox(core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{Content: l.tr("正在从 GitHub Releases 查询 NSGo Game Editor 版本...", "Fetching NSGo Game Editor releases from GitHub..."), Style: core.Style{FontSize: 13, Color: colSecondary}},
			},
		})
	case st.Error != "" && len(st.Releases) == 0:
		relContent = cardBox(core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(18, 20), Gap: 12},
			Children: []core.Node{
				core.Text{Content: l.tr("查询编辑器发行版失败：", "Failed to fetch editor releases: ") + st.Error, Style: core.Style{FlexGrow: 1, FontSize: 13, Color: colDangerText}},
				outlineBtn("editor-retry-releases", l.tr("重试", "Retry"), colBody, colBtnRim, 30, func() {
					l.RefreshEditorReleases(true)
				}),
			},
		})
	case len(st.Releases) == 0:
		relContent = cardBox(core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{Content: l.tr("暂无可下载的独立编辑器发行版。", "No downloadable standalone editor releases found."), Style: core.Style{FontSize: 13, Color: colSecondary}},
			},
		})
	default:
		relRows := make([]core.Node, 0, len(st.Releases)+1)
		relRows = append(relRows, core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(11, 16),
				Background:     colSidebar,
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    colCardBorder,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8},
					Children: []core.Node{
						core.Text{Content: "NSGo Game Editor", Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText}},
						core.Text{Content: "github.com/nsgo-dev/nsgo-game", Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
					},
				},
				core.Text{Content: fmt.Sprintf("%d %s", len(st.Releases), l.tr("个版本", "releases")), Style: core.Style{FontSize: 11, Color: colMuted}},
			},
		})
		for i, r := range st.Releases {
			rel := r
			isLast := i == len(st.Releases)-1
			installed := l.IsEditorVersionInstalled(rel.Tag)
			downloading := st.DownloadingTag == rel.Tag

			leftTop := []core.Node{
				core.Text{Content: rel.Tag, Style: core.Style{FontFamily: monoFont, FontSize: 13.5, FontWeight: 600, Color: colText}},
			}
			if i == 0 {
				leftTop = append(leftTop, badgePill(l.tr("最新版", "Latest"), core.RGBA(0x2563EB, 0.14), colAccentText, false))
			}
			if installed {
				leftTop = append(leftTop, badgePill(l.tr("已安装", "Installed"), core.RGBA(0x10B981, 0.16), colLive, false))
			}

			pkgHint := l.tr("当前平台暂无预编译包", "No package for this OS")
			if rel.Asset != nil {
				pkgHint = rel.Asset.Name
				if rel.Asset.Size > 0 {
					pkgHint += " · " + formatByteSize(rel.Asset.Size)
				}
			}

			var btnNode core.Node
			switch {
			case downloading:
				dlLbl := fmt.Sprintf("%d%%", st.DownloadPercent)
				if st.DownloadStage == "installing" {
					dlLbl = l.tr("安装中…", "Installing…")
				}
				btnNode = badgePill(dlLbl, core.RGBA(0x2563EB, 0.14), colAccentText, true)
			case rel.Asset == nil:
				btnNode = outlineBtn("editor-rel-open-"+rel.Tag, l.tr("查看发布页", "View Release"), colBody, colBtnRim, 28, func() {
					if rel.HTMLURL != "" {
						l.OpenURL(rel.HTMLURL)
					}
				})
			case installed:
				btnNode = studioBtnWidth("editor-reinstall-"+rel.Tag, l.tr("重新安装", "Reinstall"), colBtn, colText, colBtnRim, 88, 28, 12, 500, func() {
					l.InstallEditorRelease(rel.Tag)
				})
			default:
				bg, fg, rim := colBtn, colText, colBtnRim
				if i == 0 {
					bg, fg, rim = colAccent, colWhite, colClear
				}
				btnNode = studioBtnWidth("editor-install-"+rel.Tag, l.tr("下载安装", "Install"), bg, fg, rim, 88, 28, 12, 600, func() {
					l.InstallEditorRelease(rel.Tag)
				})
			}

			rowStyle := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(12, 16),
				Gap:            12,
				Transition:     trRow,
				Hover:          rowHoverStyle(),
			}
			if !isLast {
				rowStyle.Borders = core.Edges{Bottom: 1}
				rowStyle.BorderColor = colRowBorder
			}

			relRows = append(relRows, core.View{
				TestID: "editor-release-" + rel.Tag,
				Style:  rowStyle,
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3},
						Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: leftTop},
							core.Text{Content: pkgHint, MaxLines: 1, Style: core.Style{FontFamily: monoFont, FontSize: 11.5, Color: colMuted, TextOverflow: core.EllipsizeTail}},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)},
						Children: []core.Node{
							ghostBtn("editor-changelog-"+rel.Tag, l.tr("更新日志", "Changelog"), colAccentText, 26, func() {
								if rel.HTMLURL != "" {
									l.OpenURL(rel.HTMLURL)
								}
							}),
							btnNode,
						},
					},
				},
			})
		}
		relContent = cardBox(relRows...)
	}

	sections = append(sections, core.View{
		TestID: "editor-releases-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.Text{Content: l.tr("可下载的编辑器版本", "Available Editor Releases"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
					core.Text{Content: hostPlatformDisplayName(), Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
				},
			},
			relContent,
		},
	})

	return core.View{
		TestID:   "view-editor-manager",
		Style:    core.Style{Gap: 24},
		Children: sections,
	}
}
