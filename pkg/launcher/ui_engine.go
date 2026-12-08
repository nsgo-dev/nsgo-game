package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func engineView(l *Launcher) core.Node {
	projects := l.Projects()
	engines := l.Engines()
	defID := l.DefaultEngineID()
	confirmID := l.ConfirmingRemoveEngineID()
	activeCh := l.EngineChannel()
	avail := l.AvailableReleases(activeCh)
	cfg := l.Config()

	addLocalLabel := l.tr("添加本地构建", "Add Local Build")
	recheckLabel := l.tr("重新检查", "Recheck")
	if l.RecheckingCompatibility() {
		recheckLabel = l.tr("检查中...", "Checking...")
	} else if l.RecheckedCompatibility() {
		recheckLabel = l.tr("刚刚检查过", "Checked just now")
	}

	// Compatibility matrix columns derived dynamically from prioritized installed engines (up to 4 columns).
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
		core.Text{Content: l.tr("项目", "Project"), Style: core.Style{Width: core.Pt(170), FlexShrink: core.Shrink(0), FontSize: 13, FontWeight: 500, Color: colSecondary}},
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
				Padding:     core.Symmetric(14, 20),
				Gap:         12,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: headerCells,
		},
	}
	if len(projects) == 0 {
		matrixRows = append(matrixRows, core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{
					Content: l.tr("工作台暂无项目，新建或导入项目后可检查各引擎版本兼容性。", "No projects in workspace yet. Create or import a project to inspect engine compatibility."),
					Style:   core.Style{FontSize: 13, Color: colMuted},
				},
			},
		})
	}
	for _, p := range projects {
		cells := []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(170), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					projectIcon(p.ID, p.Name, p.AccentColor, 20, 5),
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
		matrixRows = append(matrixRows, core.View{
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(14, 20),
				Gap:         12,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: cells,
		})
	}

	// Installed engines list
	instRows := make([]core.Node, 0, len(engines)+1)
	if len(engines) == 0 {
		instRows = append(instRows, core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{
					Content: l.tr("未在 GOMODCACHE 或引擎目录中检测到已安装的 NSGo 版本，可在下方安装或添加本地源码。", "No installed NSGo versions found in GOMODCACHE or engine directory. Install one below or add a local checkout."),
					Style:   core.Style{FontSize: 13, Color: colMuted},
				},
			},
		})
	}
	for _, e := range engines {
		eng := e
		isDef := eng.ID == defID
		confirming := confirmID == eng.ID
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
			core.Text{Content: eng.Channel, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText, FlexShrink: core.Shrink(0)}},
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
			rmBg := colClear
			rmFg := colDangerText
			rmRim := core.RGBA(0xFF5C7A, 0.35)
			if confirming {
				rmWord = l.tr("确认", "Confirm ") + rmWord
				rmBg = colDangerFill
				rmFg = colWhite
				rmRim = colDangerFill
			}
			actions = append(actions, studioBtn("engine-remove-"+eng.ID, rmWord, nil, rmBg, rmFg, rmRim, 34, 14, 13, 500, func() {
				l.RemoveEngine(eng.ID)
			}))
		}
		if isDef {
			actions = append(actions, secondaryBtn("engine-open-"+eng.ID, l.tr("打开目录", "Open Folder"), nil, 34, func() {
				l.RevealPath(eng.Path)
			}))
		} else {
			actions = append(actions, secondaryBtn("engine-default-"+eng.ID, l.tr("设为默认", "Set Default"), nil, 34, func() {
				l.SetDefaultEngine(eng.ID)
			}))
		}

		instRows = append(instRows, core.View{
			TestID: "engine-installed-" + eng.ID,
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(16, 20),
				Gap:         16,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(40),
						Height:         core.Pt(40),
						CornerRadius:   6,
						Background:     chipBg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
					},
					Children: []core.Node{
						core.Icon{SVG: lucide.Box(), Style: core.Style{Width: core.Pt(20), Height: core.Pt(20), Color: chipFg}},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 4, Overflow: core.Hidden},
					Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: titleKids},
						core.Text{Content: eng.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail}},
					},
				},
				core.Text{Content: usage, Style: core.Style{FontSize: 13, Color: colSecondary, FlexShrink: core.Shrink(0)}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, FlexShrink: core.Shrink(0)}, Children: actions},
			},
		})
	}

	// Channel tabs for Available Releases
	chSpecs := []struct {
		id    ReleaseChannel
		label string
	}{
		{ChannelStable, "Stable"},
		{ChannelRC, "RC"},
		{ChannelBeta, "Beta"},
		{ChannelNightly, "Nightly"},
	}
	chTabNodes := make([]core.Node, 0, len(chSpecs))
	for _, ch := range chSpecs {
		c := ch
		on := activeCh == c.id
		bg := colClear
		fg := colSecondary
		if on {
			bg = colTabActive
			fg = colWhite
		}
		chTabNodes = append(chTabNodes, studioBtn("engine-ch-"+string(c.id), c.label, nil, bg, fg, colClear, 32, 14, 13, 500, func() {
			l.SetEngineChannel(c.id)
		}))
	}

	availRows := make([]core.Node, 0, len(avail)+1)
	if l.ReleasesLoading() && len(avail) == 0 {
		availRows = append(availRows, core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{
					Content: l.tr("正在从 Go 模块代理查询最新 NSGo 与 NSGo Game 版本...", "Fetching available NSGo and NSGo Game releases via Go module proxy..."),
					Style:   core.Style{FontSize: 13, Color: colSecondary},
				},
			},
		})
	} else if relErr := l.ReleasesError(); relErr != "" && len(avail) == 0 {
		availRows = append(availRows, core.View{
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
		availRows = append(availRows, core.View{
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
					Content: l.tr("Beta 渠道还没有发布过版本。NSGo 目前只发 Stable 和 Nightly，NSGo Game 另有 RC。", "No Beta releases yet. NSGo publishes Stable and Nightly; NSGo Game also publishes RC."),
					Style:   core.Style{FlexGrow: 1, FontSize: 13, Color: colSecondary},
				},
				outlineBtn("engine-beta-watch", betaBtn, colBody, colBtnRim, 32, func() {
					l.ToggleBetaWatch()
				}),
			},
		})
	} else {
		for _, r := range avail {
			rel := r
			done := l.IsEngineInstalled(rel.Version)
			busy := l.EngineInstalling(rel.Version)
			note := rel.Note
			if done && note == "" {
				note = l.tr("已安装", "Installed")
			}
			btnTxt := l.tr("安装", "Install")
			if busy {
				btnTxt = l.tr("安装中...", "Installing...")
			} else if done {
				btnTxt = l.tr("已安装", "Installed")
			}
			availRows = append(availRows, core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Padding:     core.Symmetric(14, 20),
					Gap:         16,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colCardBorder,
				},
				Children: []core.Node{
					core.Text{Content: rel.Component, Style: core.Style{Width: core.Pt(88), FlexShrink: core.Shrink(0), FontSize: 13, Color: colSecondary}},
					core.Text{Content: shortEngineVersion(rel.Version), Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 13, Color: colText, TextOverflow: core.EllipsizeTail}},
					core.Text{Content: note, Style: core.Style{FontSize: 13, Color: colSecondary, FlexShrink: core.Shrink(0)}},
					ghostBtn("engine-changelog-"+rel.Version, l.tr("更新日志", "Changelog"), colAccentText, 30, func() {
						l.OpenReleaseChangelog(rel)
					}),
					secondaryBtn("engine-install-"+rel.Version, btnTxt, nil, 32, func() {
						l.InstallRelease(rel)
					}),
				},
			})
		}
	}

	channelNotes := map[ReleaseChannel]string{
		ChannelStable:  l.tr("Stable：正式发布，适合要上线的项目。", "Stable: official releases suited for shipping projects."),
		ChannelRC:      l.tr("RC：发布候选，接口已冻结，只修 bug。", "RC: release candidates with frozen APIs, bug fixes only."),
		ChannelBeta:    l.tr("Beta：功能基本完成，接口还可能调整。", "Beta: feature complete; APIs may still change."),
		ChannelNightly: l.tr("Nightly：每天从 main 自动构建，可能有破坏性变更。", "Nightly: daily builds from main; may contain breaking changes."),
	}

	// Right aside: Build Target Modules + Update Channel + Install Path
	seeded := l.IsSeeded()
	targetMods := make([]core.Node, 0, len(AllPlatforms)+2)
	targetMods = append(targetMods, core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
		Children: []core.Node{
			core.Text{Content: l.tr("构建目标工具链", "Build Target Toolchains"), Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
			ghostBtn("engine-doctor-btn", "nsgo doctor", colAccentText, 26, func() { l.RunDoctor() }),
		},
	})
	for _, p := range AllPlatforms {
		pl := p
		on := l.EngineTargetInstalled(pl.ID)
		stTxt := l.tr("未检测到", "Not detected")
		stCol := colMuted
		dotCol := colIdleDot
		if on {
			stTxt = l.tr("可用", "Available")
			stCol = colLive
			dotCol = colLive
		}
		if seeded {
			targetMods = append(targetMods, core.View{
				TestID: "engine-target-" + string(pl.ID),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					MinHeight:    core.Pt(36),
					Padding:      core.Symmetric(0, 12),
					Gap:          10,
					Background:   colField,
					BorderWidth:  1,
					BorderColor:  colFieldRim,
					CornerRadius: 6,
				},
				OnPress: func(core.PressEvent) { l.ToggleEngineTarget(pl.ID) },
				Children: []core.Node{
					ui.Checkbox{
						Checked:  func() bool { return on },
						OnChange: func(bool) { l.ToggleEngineTarget(pl.ID) },
					},
					core.Text{Content: pl.Name, Style: core.Style{FlexGrow: 1, FontSize: 14, Color: colText}},
					core.Text{Content: stTxt, Style: core.Style{FontSize: 12, Color: stCol}},
				},
			})
		} else {
			targetMods = append(targetMods, core.View{
				TestID: "engine-target-" + string(pl.ID),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					MinHeight:    core.Pt(36),
					Padding:      core.Symmetric(0, 12),
					Gap:          10,
					Background:   colField,
					BorderWidth:  1,
					BorderColor:  colFieldRim,
					CornerRadius: 6,
				},
				Children: []core.Node{
					statusDot(dotCol, 7),
					core.Text{Content: pl.Name, Style: core.Style{FlexGrow: 1, FontSize: 14, Color: colText}},
					core.Text{Content: stTxt, Style: core.Style{FontSize: 12, Color: stCol}},
				},
			})
		}
	}

	subChSpecs := []struct {
		id    ReleaseChannel
		label string
		desc  string
	}{
		{ChannelStable, "Stable", l.tr("只提醒正式版", "Stable releases only")},
		{ChannelRC, "RC", l.tr("正式版和发布候选", "Stable and release candidates")},
		{ChannelBeta, "Beta", l.tr("再加上测试版", "Plus beta builds")},
		{ChannelNightly, "Nightly", l.tr("每天的夜间构建都提醒", "Every daily nightly build")},
	}
	subChNodes := []core.Node{
		core.Text{Content: l.tr("更新渠道", "Update Channel"), Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
		core.Text{Content: l.tr("有新版本时提醒我，至少是：", "Notify me for releases at or above:"), Style: core.Style{FontSize: 13, Color: colSecondary}},
	}
	for _, sc := range subChSpecs {
		item := sc
		on := cfg.UpdateChannel == item.id
		bg := colClear
		dot := colFieldRim
		if on {
			bg = colField
			dot = colAccent
		}
		subChNodes = append(subChNodes, core.View{
			TestID: "engine-sub-" + string(item.id),
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(38),
				Padding:      core.Symmetric(6, 10),
				Gap:          10,
				CornerRadius: 6,
				Background:   bg,
			},
			OnPress: func(core.PressEvent) { l.SetUpdateChannel(item.id) },
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(16),
						Height:         core.Pt(16),
						CornerRadius:   8,
						BorderWidth:    2,
						BorderColor:    dot,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return on },
							Then: func(cx *core.Scope) core.Node { return statusDot(colAccent, 8) },
						},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, Gap: 1},
					Children: []core.Node{
						core.Text{Content: item.label, Style: core.Style{FontSize: 14, Color: colText}},
						core.Text{Content: item.desc, Style: core.Style{FontSize: 12, Color: colMuted}},
					},
				},
			},
		})
	}

	aside := core.View{
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(300), MinWidth: core.Pt(260), Gap: 20},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Padding: core.All(20), Gap: 10, Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 8},
				Children: targetMods,
			},
			core.View{
				Style:    core.Style{Padding: core.All(20), Gap: 8, Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 8},
				Children: subChNodes,
			},
			core.View{
				Style: core.Style{Padding: core.All(20), Gap: 12, Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 8},
				Children: []core.Node{
					core.Text{Content: l.tr("安装位置", "Install Location"), Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									textInputField("engine-dir-input", func() string { return l.Config().EngineDir }, "~/sdk/nsgo", true, func(v string) {
										l.SetEngineDir(v)
									}),
								},
							},
							secondaryBtn("engine-dir-change", l.tr("选择目录", "Browse"), nil, 36, func() {
								l.PickEngineDir()
							}),
						},
					},
					core.Text{
						Content: fmt.Sprintf("%s %s · %s %s", l.tr("已用", "Used"), l.EngineUsedSizeLabel(), l.tr("下载缓存", "Download cache"), l.CacheSizeLabel()),
						Style:   core.Style{FontSize: 13, Color: colSecondary},
					},
				},
			},
		},
	}

	return core.View{
		TestID: "view-engine",
		Style:  core.Style{Gap: 28},
		Children: []core.Node{
			// Header
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16},
				Children: []core.Node{
					core.Text{Content: l.tr("引擎", "Engines"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 10},
						Children: []core.Node{
							secondaryBtn("engine-refresh", l.tr("刷新", "Refresh"), lucide.RefreshCw, 36, func() {
								l.RefreshEngines()
								l.RefreshReleases()
							}),
							secondaryBtn("engine-add-local", addLocalLabel, lucide.Code, 36, func() {
								l.AddLocalEngine()
							}),
							primaryBtn("engine-install-new", l.tr("安装新版本", "Install Version"), lucide.Plus, 36, func() {
								l.RefreshReleases()
								l.Flash(l.tr("已在下方列出可安装版本", "Select a release below to install"))
							}),
						},
					},
				},
			},
			// Compatibility Matrix Section
			core.View{
				Style: core.Style{Gap: 14},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{Content: l.tr("项目兼容性", "Project Compatibility"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
							secondaryBtn("engine-recheck", recheckLabel, nil, 34, func() {
								l.RecheckCompatibility()
							}),
						},
					},
					cardBox(matrixRows...),
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16},
						Children: []core.Node{
							legendDot(colAccentText, l.tr("当前锁定", "Locked")),
							legendDot(colLive, l.tr("可直接切换", "Compatible")),
							legendDot(colWarnDot, l.tr("有破坏性变更，需要改代码", "Breaking changes, code edits required")),
						},
					},
				},
			},
			// Lower two-column split: Installed + Available on left, Aside on right
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 28},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 2, FlexBasis: core.Pt(520), MinWidth: core.Pt(0), Gap: 28},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 14},
								Children: []core.Node{
									core.Text{Content: l.tr("已安装", "Installed"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
									cardBox(instRows...),
								},
							},
							core.View{
								Style: core.Style{Gap: 14},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
										Children: []core.Node{
											core.Text{Content: l.tr("可安装版本", "Available Versions"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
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
												Children: chTabNodes,
											},
										},
									},
									cardBox(availRows...),
									core.Text{Content: channelNotes[activeCh], Style: core.Style{FontSize: 13, Color: colMuted}},
								},
							},
						},
					},
					aside,
				},
			},
		},
	}
}

func legendDot(c core.Color, label string) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			statusDot(c, 9),
			core.Text{Content: label, Style: core.Style{FontSize: 12, Color: colSecondary}},
		},
	}
}
