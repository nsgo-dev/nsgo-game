package launcher

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

func homeView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	projects := l.ModeProjects()

	colNameHdr := l.tr("游戏项目", "Project")
	colEngineHdr := l.tr("引擎", "Engine")
	colBuildHdr := l.tr("上次构建", "Last Build")
	if isAppMode {
		colNameHdr = l.tr("应用", "App")
		colEngineHdr = "NSGo SDK"
		colBuildHdr = l.tr("状态", "Status")
	}

	rows := make([]core.Node, 0, len(projects)+1)
	// Table header row
	rows = append(rows, core.View{
		Style: core.Style{
			Direction:   core.Row,
			AlignItems:  core.AlignCenter,
			Height:      core.Pt(36),
			Padding:     core.Symmetric(0, 16),
			Gap:         16,
			Background:  colSidebar,
			Borders:     core.Edges{Bottom: 1},
			BorderColor: colCardBorder,
		},
		Children: []core.Node{
			core.Text{Content: colNameHdr, Style: core.Style{FlexGrow: 2, FlexBasis: core.Pt(0), FontSize: 12, Color: colMuted}},
			core.Text{Content: colEngineHdr, Style: core.Style{FlexGrow: 1.2, FlexBasis: core.Pt(0), FontSize: 12, Color: colMuted}},
			core.Text{Content: colBuildHdr, Style: core.Style{FlexGrow: 1.2, FlexBasis: core.Pt(0), FontSize: 12, Color: colMuted}},
			core.View{Style: core.Style{Width: core.Pt(210)}},
		},
	})

	if len(projects) == 0 {
		emptyTitle := l.tr("还没有游戏项目", "No game projects yet")
		emptyDesc := l.tr("新建一个 NSGo Game 项目，或导入包含 game.yaml 的已有项目目录。", "Create a new NSGo Game project or import an existing folder containing game.yaml.")
		if isAppMode {
			emptyTitle = l.tr("还没有 NSGo App", "No NSGo Apps yet")
			emptyDesc = l.tr("新建一个跨平台 NSGo App，或导入包含 nsgo.yaml 的已有应用目录。", "Create a new cross-platform NSGo App or import an existing folder containing nsgo.yaml.")
		}
		rows = append(rows, core.View{
			TestID: "home-empty-state",
			Style: core.Style{
				Padding:        core.Symmetric(36, 20),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            12,
				Background:     colSurface,
			},
			Children: []core.Node{
				core.Text{
					Content: emptyTitle,
					Style:   core.Style{FontSize: 15, FontWeight: 500, Color: colText},
				},
				core.Text{
					Content: emptyDesc,
					Style:   core.Style{FontSize: 13, Color: colMuted},
				},
			},
		})
	}
	for _, p := range projects {
		proj := p
		isApp := proj.Kind.Effective() == ProjectKindApp
		upText, upCol := projectUpgradeDisplay(l, proj)
		dotCol := buildStatusColor(proj.BuildStatus)
		openLabel := l.tr("打开", "Open")
		if proj.EditorOpened {
			openLabel = l.tr("已打开", "Opened")
		}
		firstTarget := TargetWeb
		if len(proj.Targets) > 0 {
			firstTarget = proj.Targets[0].Target
		}

		titleKids := []core.Node{
			core.Text{
				Content: proj.Name,
				Style:   core.Style{FontSize: 14, FontWeight: 500, Color: colText},
			},
		}
		if isApp {
			titleKids = append(titleKids, badgePill("App", core.RGBA(0x3DDC84, 0.14), colLive, true))
		}
		subPath := proj.Path
		if isApp && proj.AppID != "" {
			subPath = proj.AppID + " · " + proj.Path
		}

		var rowActions []core.Node
		if isApp {
			devLbl := l.tr("运行", "Run")
			devBg, devFg, devRim := colBtn, colText, colBtnRim
			if proj.DevRunning {
				devLbl = l.tr("停止", "Stop")
				devBg, devFg, devRim = core.RGBA(0x3DDC84, 0.16), colLive, core.RGBA(0x3DDC84, 0.50)
			}
			rowActions = []core.Node{
				ghostBtn("home-check-"+proj.ID, l.tr("检查", "Check"), colBody, 32, func() {
					l.RunAppCheck(proj.ID)
				}),
				ghostBtn("home-build-"+proj.ID, l.tr("构建", "Build"), colBody, 32, func() {
					l.StartBuild(proj.ID, firstTarget)
				}),
				studioBtn("home-dev-"+proj.ID, devLbl, nil, devBg, devFg, devRim, 32, 14, 13, 500, func() {
					l.ToggleAppDev(proj.ID)
				}),
			}
		} else {
			rowActions = []core.Node{
				ghostBtn("home-build-"+proj.ID, l.tr("构建", "Build"), colBody, 32, func() {
					l.StartBuild(proj.ID, firstTarget)
				}),
				ghostBtn("home-publish-"+proj.ID, l.tr("发布", "Publish"), colBody, 32, func() {
					l.OpenPublish(proj.ID)
				}),
				secondaryBtn("home-open-"+proj.ID, openLabel, nil, 32, func() {
					l.OpenProjectInEditor(proj.ID)
				}),
			}
		}

		rows = append(rows, core.View{
			TestID: "home-project-row-" + proj.ID,
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(12, 16),
				Gap:         16,
				Background:  colSurface,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
				Transition:  trRow,
				Hover:       rowHoverStyle(),
			},
			Children: []core.Node{
				// Project icon + clickable name + path
				core.View{
					Style: core.Style{FlexGrow: 2, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
					Children: []core.Node{
						projectIconFor(proj, 32, 7),
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
							Children: []core.Node{
								core.View{
									TestID: "home-project-detail-" + proj.ID,
									Style: core.Style{
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Gap:        8,
										Cursor:     core.CursorPointer,
										Opacity:    core.Alpha(1),
										Transition: trFast,
										Hover:      &core.Style{Opacity: core.Alpha(0.75)},
										Active:     &core.Style{Opacity: core.Alpha(0.55)},
									},
									OnPress:  func(core.PressEvent) { l.OpenProjectDetail(proj.ID) },
									Children: titleKids,
								},
								core.Text{
									Content: subPath,
									Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail},
								},
							},
						},
					},
				},
				// Engine version + upgrade notice
				core.View{
					Style: core.Style{FlexGrow: 1.2, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{Content: "NSGo " + shortEngineVersion(proj.Engine), Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText, TextOverflow: core.EllipsizeTail}},
						core.Text{Content: upText, Style: core.Style{FontSize: 12, Color: upCol}},
					},
				},
				// Last build status + live dev progress
				func() core.Node {
					stDot := dotCol
					stTitle := proj.BuildText
					stSub := proj.BuildWhen
					if proj.DevRunning {
						tgt := proj.DevTarget
						if tgt == "" {
							tgt = "native"
						}
						if proj.DevReady {
							stDot = colLive
							stTitle = fmt.Sprintf("%s · %s", l.tr("运行中", "Running"), tgt)
						} else {
							stDot = colAccent
							stTitle = fmt.Sprintf("%s · %s", l.tr("编译启动中", "Starting"), tgt)
						}
						if proj.DevStage != "" {
							stSub = proj.DevStage
						} else {
							stSub = "go tool nsgo dev"
						}
					}
					dotNode := statusDot(stDot, 6)
					if proj.DevRunning || proj.BuildStatus == BuildRunning {
						dotNode = pulsingStatusDot(stDot, 6)
					}
					return core.View{
						Style: core.Style{FlexGrow: 1.2, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									dotNode,
									core.Text{Content: stTitle, Style: core.Style{FontSize: 13, Color: colText, TextOverflow: core.EllipsizeTail}},
								},
							},
							core.Text{Content: stSub, Style: core.Style{FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail}},
						},
					}
				}(),
				// Row action buttons
				core.View{
					Style:    core.Style{Width: core.Pt(210), Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 4, FlexShrink: core.Shrink(0)},
					Children: rowActions,
				},
			},
		})
	}

	pageTitle := l.tr("工作台", "Workspace")
	pageSub := fmt.Sprintf("%d %s", len(projects), l.tr("个游戏项目", "game projects"))
	newBtnID := "home-new-btn"
	newBtnLbl := l.tr("新建游戏", "New Game")
	newBtnPress := func() { l.OpenNewProject("starter") }
	if isAppMode {
		pageTitle = l.tr("应用", "Apps")
		pageSub = fmt.Sprintf("%d %s", len(projects), l.tr("个 NSGo App", "NSGo Apps"))
		newBtnID = "home-new-app-btn"
		newBtnLbl = l.tr("新建 App", "New App")
		newBtnPress = func() { l.OpenNewApp("nsgo-go") }
	}

	return core.View{
		TestID: "view-home",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			// Top title row
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10},
						Children: []core.Node{
							core.Text{Content: pageTitle, Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
							core.Text{Content: pageSub, Style: core.Style{FontSize: 13, Color: colMuted}},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							outlineBtn("home-import-btn", l.tr("导入", "Import"), colBody, colFieldRim, 34, func() {
								l.OpenImport()
							}),
							primaryBtn(newBtnID, newBtnLbl, nil, 34, newBtnPress),
						},
					},
				},
			},
			// Projects table
			cardBox(rows...),
			// Bottom contextual hints
			func() core.Node {
				if l.IsSeeded() && !isAppMode {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 24},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Text{Content: l.tr("NSGo v0.5.0 是最新稳定版，沙晷和余烬守望可以升级。", "NSGo v0.5.0 is the latest stable release; Sandial and Ember Vigil can upgrade."), Style: core.Style{FontSize: 13, Color: colSecondary}},
									core.View{
										TestID:  "home-hint-compat",
										Style:   linkInteractiveStyle(),
										OnPress: func(core.PressEvent) { l.SetEngineTab("compat"); l.Navigate(ViewEngine) },
										Children: []core.Node{
											core.Text{Content: l.tr("查看兼容性", "Check compatibility"), Style: core.Style{FontSize: 13, Color: colAccentText}},
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Text{Content: l.tr("CryptQuest 源码导读看到第 2/4 段。", "CryptQuest walkthrough is at step 2/4."), Style: core.Style{FontSize: 13, Color: colSecondary}},
									core.View{
										TestID:  "home-hint-demo",
										Style:   linkInteractiveStyle(),
										OnPress: func(core.PressEvent) { l.OpenDemo("cryptquest", 1) },
										Children: []core.Node{
											core.Text{Content: l.tr("继续", "Continue"), Style: core.Style{FontSize: 13, Color: colAccentText}},
										},
									},
								},
							},
						},
					}
				}
				sdkWord := l.tr("NSGo 引擎版本", "NSGo engine versions")
				sdkAction := l.tr("管理引擎", "Manage engines")
				if isAppMode {
					sdkWord = l.tr("NSGo SDK 版本", "NSGo SDK versions")
					sdkAction = l.tr("管理 SDK", "Manage SDK")
				}
				return core.View{
					Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 24},
					Children: func() []core.Node {
						kids := []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Text{Content: fmt.Sprintf("%s %d %s%s", l.tr("本机检测到", "Detected"), len(l.Engines()), sdkWord, l.tr("。", ".")), Style: core.Style{FontSize: 13, Color: colSecondary}},
									core.View{
										TestID:  "home-hint-compat",
										Style:   linkInteractiveStyle(),
										OnPress: func(core.PressEvent) { l.Navigate(ViewEngine) },
										Children: []core.Node{
											core.Text{Content: sdkAction, Style: core.Style{FontSize: 13, Color: colAccentText}},
										},
									},
								},
							},
						}
						if !isAppMode {
							ed := l.Editors().Default
							kids = append(kids, core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Text{Content: l.tr("默认编辑器：", "Default Editor: ") + ed.DisplayName(l.Language()) + l.tr("。", "."), Style: core.Style{FontSize: 13, Color: colSecondary}},
									core.View{
										TestID:  "home-hint-editor",
										Style:   linkInteractiveStyle(),
										OnPress: func(core.PressEvent) { l.SetEngineTab("editor"); l.Navigate(ViewEngine) },
										Children: []core.Node{
											core.Text{Content: l.tr("管理编辑器", "Manage Editor"), Style: core.Style{FontSize: 13, Color: colAccentText}},
										},
									},
								},
							})
						}
						kids = append(kids, core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								core.Text{Content: l.tr("需要排查本机工具链环境？", "Need to inspect your local toolchain?"), Style: core.Style{FontSize: 13, Color: colSecondary}},
								core.View{
									TestID:  "home-hint-doctor",
									Style:   linkInteractiveStyle(),
									OnPress: func(core.PressEvent) { l.RunDoctor() },
									Children: []core.Node{
										core.Text{Content: l.tr("运行 nsgo doctor", "Run nsgo doctor"), Style: core.Style{FontSize: 13, Color: colAccentText}},
									},
								},
							},
						})
						return kids
					}(),
				}
			}(),
		},
	}
}

func projectDetailView(l *Launcher) core.Node {
	proj := l.SelectedProject()
	engines := l.Engines()

	openLabel := l.tr("打开编辑器", "Open Editor")
	if proj.EditorOpened {
		openLabel = l.tr("已打开编辑器", "Editor Open")
	}

	// Build targets card
	targetNodes := []core.Node{
		core.View{
			Style: core.Style{Padding: core.Symmetric(14, 20), Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
			Children: []core.Node{
				core.Text{Content: l.tr("构建目标", "Build Targets"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
			},
		},
	}
	for _, t := range proj.Targets {
		tgt := t
		stText := l.tr("未构建", "Not built")
		btnLabel := l.tr("构建", "Build")
		switch tgt.Status {
		case BuildOK:
			stText = l.tr("成功", "Succeeded")
		case BuildFailed:
			stText = l.tr("失败", "Failed")
			btnLabel = l.tr("重新构建", "Rebuild")
		case BuildRunning:
			stText = l.tr("构建中", "Building")
		}
		targetNodes = append(targetNodes, core.View{
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(12, 20),
				Gap:         16,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
				Transition:  trRow,
				Hover:       rowHoverStyle(),
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(110), Gap: 2},
					Children: []core.Node{
						core.Text{Content: PlatformName(tgt.Target), Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
						core.Text{Content: PlatformCode(tgt.Target), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								statusDot(buildStatusColor(tgt.Status), 6),
								core.Text{Content: stText, Style: core.Style{FontSize: 13, Color: colText}},
							},
						},
						core.Text{Content: tgt.Detail, Style: core.Style{FontSize: 12, Color: colMuted}},
					},
				},
				secondaryBtn("proj-build-"+string(tgt.Target), btnLabel, nil, 32, func() {
					l.StartBuild(proj.ID, tgt.Target)
				}),
			},
		})
	}

	// Build history card
	histNodes := []core.Node{
		core.View{
			Style: core.Style{Padding: core.Symmetric(14, 20), Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
			Children: []core.Node{
				core.Text{Content: l.tr("构建记录", "Build History"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
			},
		},
	}
	if len(proj.History) == 0 {
		histNodes = append(histNodes, core.Text{
			Content: l.tr("还没有构建过。", "No builds yet."),
			Style:   core.Style{Padding: core.Symmetric(16, 20), FontSize: 13, Color: colMuted},
		})
	} else {
		for _, h := range proj.History {
			dotC := colLive
			titleFg := colText
			titleTxt := PlatformName(h.Target) + l.tr(" 构建成功", " build succeeded")
			if !h.OK {
				dotC = colDanger
				titleFg = colDangerText
				titleTxt = PlatformName(h.Target) + l.tr(" 构建失败", " build failed")
			}
			mid := []core.Node{
				core.Text{Content: titleTxt, Style: core.Style{FontSize: 13, Color: titleFg}},
			}
			if h.Message != "" {
				mid = append(mid, core.Text{Content: h.Message, Style: core.Style{FontSize: 12, Color: colMuted}})
			}
			histNodes = append(histNodes, core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignStart,
					Padding:     core.Symmetric(12, 20),
					Gap:         12,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colRowBorder,
				},
				Children: []core.Node{
					core.View{Style: core.Style{Padding: core.Edges{Top: 5}}, Children: []core.Node{statusDot(dotC, 6)}},
					core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, Children: mid},
					core.Text{Content: h.At, Style: core.Style{FontSize: 12, Color: colMuted}},
				},
			})
		}
	}

	// Locked engine card
	engNodes := []core.Node{
		core.View{
			Style: core.Style{Padding: core.Symmetric(14, 20), Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
			Children: []core.Node{
				core.Text{Content: l.tr("锁定的引擎", "Locked Engine"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
			},
		},
	}
	if !l.IsEngineInstalled(proj.Engine) {
		engNodes = append(engNodes, core.Text{
			Content: fmt.Sprintf("NSGo %s %s", proj.Engine, l.tr("没装在本机，打开项目时会自动下载。", "is not installed locally and will download on open.")),
			Style:   core.Style{Padding: core.Symmetric(12, 20), FontSize: 13, Color: colWarn, Borders: core.Edges{Bottom: 1}, BorderColor: colRowBorder},
		})
	}
	for _, e := range selectPriorityEngines(engines, proj.Engine, 6) {
		eng := e
		compat := l.ProjectCompat(proj.ID, eng.Version)
		cLabel, cBg, cFg := compatBadgeSpec(l, compat, l.IsSeeded())
		rowKids := []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2, Overflow: core.Hidden},
				Children: []core.Node{
					core.Text{Content: shortEngineVersion(eng.Version), Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText, TextOverflow: core.EllipsizeTail}},
					core.Text{Content: eng.Channel, Style: core.Style{FontSize: 12, Color: colMuted}},
				},
			},
			badgePill(cLabel, cBg, cFg, false),
		}
		if compat != CompatCurrent {
			btnTxt := l.tr("切换", "Switch")
			btnFg := colText
			if compat == CompatTooOld {
				btnTxt = l.tr("不可用", "Incompatible")
				btnFg = colFaint
			}
			rowKids = append(rowKids, outlineBtn("proj-eng-"+eng.ID, btnTxt, btnFg, colBtnRim, 30, func() {
				l.SwitchProjectEngine(proj.ID, eng.Version)
			}))
		}
		engNodes = append(engNodes, core.View{
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(12, 20),
				Gap:         12,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
			},
			Children: rowKids,
		})
	}

	sourceLabel := l.tr("本地目录", "Local folder")
	if proj.TemplateName != "" {
		sourceLabel = proj.TemplateName + l.tr(" 模板", " template")
	} else if l.IsSeeded() && proj.Repo != "" {
		sourceLabel = "nsgo-dev/" + proj.Repo
	} else if proj.Repo != "" {
		sourceLabel = proj.Repo
	}

	isApp := proj.Kind.Effective() == ProjectKindApp
	metaRows := []core.Node{
		kvRow(l.tr("类型", "Type"), func() string {
			if isApp {
				return "NSGo App (nsgo.yaml)"
			}
			return "NSGo Game (game.yaml)"
		}(), true),
		kvRow(l.tr("版本", "Version"), "v"+proj.Version, true),
	}
	if isApp {
		if proj.AppID != "" {
			metaRows = append(metaRows, kvRow("Bundle ID", proj.AppID, true))
		}
		devTgt := proj.DevTarget
		if devTgt == "" {
			devTgt = "native"
		}
		devOpts := []string{"native", "web", "ios_simulator", "android"}
		devChips := make([]core.Node, 0, len(devOpts))
		for _, dt := range devOpts {
			t := dt
			sel := devTgt == t
			bg, fg, rim := colField, colSecondary, colFieldRim
			if sel {
				bg, fg, rim = core.RGBA(0x2563EB, 0.16), colActiveText, colAccent
			}
			devChips = append(devChips, studioBtn("proj-dev-tgt-"+t, t, nil, bg, fg, rim, 26, 8, 11, 500, func() {
				l.SetProjectDevTarget(proj.ID, t)
			}))
		}
		metaRows = append(metaRows, core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("开发目标 (nsgo dev -target)", "Dev Target (nsgo dev -target)"), Style: core.Style{FontSize: 12, Color: colMuted}},
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: devChips},
			},
		})
	} else {
		defEd := l.Editors().Default
		metaRows = append(metaRows,
			kvRow("SDK", proj.SDK, true),
			kvRow(l.tr("编辑器", "Editor"), defEd.DisplayName(l.Language()), false),
			kvRow(l.tr("来源", "Source"), sourceLabel, false),
		)
	}

	metaTitle := l.tr("项目", "Project")
	if isApp {
		metaTitle = l.tr("应用信息", "App Metadata")
	}
	metaCard := cardBox(
		core.View{
			Style: core.Style{Padding: core.Symmetric(14, 20), Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
			Children: []core.Node{
				core.Text{Content: metaTitle, Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
			},
		},
		core.View{
			Style:    core.Style{Padding: core.Symmetric(12, 20), Gap: 10},
			Children: metaRows,
		},
	)

	detailTitleKids := []core.Node{
		core.Text{TestID: "proj-detail-title", Content: proj.Name, Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
	}
	if isApp {
		detailTitleKids = append(detailTitleKids, badgePill("NSGo App", core.RGBA(0x3DDC84, 0.14), colLive, true))
	}

	return core.View{
		TestID: "view-project",
		Style:  core.Style{Gap: 24},
		Children: []core.Node{
			// Back button
			core.View{
				Style: core.Style{Direction: core.Row},
				Children: []core.Node{
					studioBtn("proj-back-home", l.tr("工作台", "Workspace"), lucide.ChevronLeft, colClear, colSecondary, colClear, 32, 6, 13, 500, func() {
						l.Navigate(ViewHome)
					}),
				},
			},
			// Project header
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 18},
				Children: []core.Node{
					projectIconFor(proj, 56, 12),
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 4},
						Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: detailTitleKids},
							core.View{
								TestID:  "proj-copy-path",
								OnPress: func(core.PressEvent) { l.CopySnippet("path", proj.Path) },
								Children: []core.Node{
									core.Text{Content: proj.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
								},
							},
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, Gap: 8},
						Children: projectDetailHeaderActions(l, proj, openLabel),
					},
				},
			},
			// 2-column detail grid
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 24},
				Children: []core.Node{
					core.View{
						Style:    core.Style{FlexGrow: 3, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 24},
						Children: []core.Node{cardBox(targetNodes...), cardBox(histNodes...)},
					},
					core.View{
						Style:    core.Style{FlexGrow: 2, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 24},
						Children: []core.Node{cardBox(engNodes...), metaCard},
					},
				},
			},
		},
	}
}

func projectDetailHeaderActions(l *Launcher, proj Project, openLabel string) []core.Node {
	var acts []core.Node
	for _, pa := range l.PluginProjectActions() {
		a := pa
		acts = append(acts, outlineBtn("proj-plugin-act-"+a.ID, l.loc(a.Label, a.LabelEN), colBody, colFieldRim, 36, func() {
			a.Run(l, proj)
		}))
	}
	if proj.Kind.Effective() == ProjectKindApp {
		devLbl := l.tr("运行开发 (nsgo dev)", "Run Dev (nsgo dev)")
		devBg, devFg := colAccent, colWhite
		if proj.DevRunning {
			devLbl = l.tr("停止运行", "Stop Dev")
			devBg, devFg = colDangerFill, colWhite
		}
		acts = append(acts,
			secondaryBtn("proj-reveal", l.tr("在访达中显示", "Reveal"), nil, 36, func() {
				l.RevealPath(proj.Path)
			}),
			secondaryBtn("proj-app-check", l.tr("检查 (nsgo check)", "Check"), nil, 36, func() {
				l.RunAppCheck(proj.ID)
			}),
			studioBtn("proj-app-dev", devLbl, lucide.Play, devBg, devFg, colClear, 36, 14, 13, 600, func() {
				l.ToggleAppDev(proj.ID)
			}),
		)
		return acts
	}
	acts = append(acts,
		secondaryBtn("proj-reveal", l.tr("在访达中显示", "Reveal"), nil, 36, func() {
			l.RevealPath(proj.Path)
		}),
		secondaryBtn("proj-publish", l.tr("发布", "Publish"), nil, 36, func() {
			l.OpenPublish(proj.ID)
		}),
		primaryBtn("proj-open-editor", openLabel, nil, 36, func() {
			l.OpenProjectInEditor(proj.ID)
		}),
	)
	return acts
}

func kvRow(k, v string, mono bool) core.Node {
	valSt := core.Style{FontSize: 13, Color: colText}
	if mono {
		valSt.FontFamily = monoFont
		valSt.FontSize = 12
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
		Children: []core.Node{
			core.Text{Content: k, Style: core.Style{Width: core.Pt(72), FontSize: 13, Color: colMuted}},
			core.Text{Content: v, Style: valSt},
		},
	}
}

func projectUpgradeDisplay(l *Launcher, p Project) (string, core.Color) {
	if p.UpgradeNote != "" {
		return p.UpgradeNote, colSecondary
	}
	switch p.UpgradeKind {
	case "ok":
		return l.tr("可升级到 v0.5.0", "Upgrade to v0.5.0 available"), colAccentText
	case "risk":
		return l.tr("升级到 v0.5.0 需改 4 处", "Upgrading to v0.5.0 needs 4 changes"), colWarn
	case "nightly":
		return l.tr("有新夜间构建 20261207", "New nightly build 20261207"), colSecondary
	default:
		return "", colSecondary
	}
}

func buildStatusColor(s BuildStatus) core.Color {
	switch s {
	case BuildOK:
		return colLive
	case BuildFailed:
		return colDanger
	case BuildRunning:
		return colAccent
	default:
		return colIdleDot
	}
}

func compatBadgeSpec(l *Launcher, c CompatLevel, seeded bool) (string, core.Color, core.Color) {
	switch c {
	case CompatCurrent:
		return l.tr("当前锁定", "Pinned"), core.RGBA(0x2563EB, 0.18), colAccentText
	case CompatOK:
		return l.tr("可直接切换", "Ready to switch"), core.RGBA(0x3DDC84, 0.12), colLive
	case CompatRisk2:
		if !seeded {
			return l.tr("需检查兼容", "Check compatibility"), core.RGBA(0xFFC14D, 0.14), colWarn
		}
		return l.tr("需改 2 处", "2 changes needed"), core.RGBA(0xFFC14D, 0.14), colWarn
	case CompatRisk4:
		if !seeded {
			return l.tr("可能有破坏性变更", "May have breaking changes"), core.RGBA(0xFFC14D, 0.14), colWarn
		}
		return l.tr("需改 4 处", "4 changes needed"), core.RGBA(0xFFC14D, 0.14), colWarn
	default:
		return l.tr("版本过低", "Too old"), colField, colMuted
	}
}
