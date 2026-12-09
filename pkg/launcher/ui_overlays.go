package launcher

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func activePopoverKey(l *Launcher) string {
	switch {
	case l.ShowNotifications():
		return "notifications"
	case l.ShowUserMenu():
		return "user-menu"
	case l.ShowDownloads():
		return "downloads"
	default:
		return ""
	}
}

func activeModalKey(l *Launcher) string {
	switch {
	case !l.SignedIn():
		return "sign-in"
	case l.ConfirmUninstallPluginID() != "":
		return "confirm-uninstall-plugin"
	case l.ConfirmingRemoveEngineID() != "":
		return "confirm-remove-engine"
	case l.ShowNewProject():
		return "new-project"
	case l.ShowPublish():
		return "publish"
	case l.NewPluginModal().Open:
		return "new-plugin"
	case func() bool { show, _, _, _ := l.InstallPluginModalState(); return show }():
		return "install-plugin"
	case func() bool { show, _, _, _ := l.AddLocalEngineModalState(); return show }():
		return "add-local-engine"
	case l.ShowImport():
		return "import"
	case l.ShowCommandPalette():
		return "command-palette"
	default:
		return ""
	}
}

func animatedPopoverView(cx *core.Scope, key string, rev *core.Signal[uint64], l *Launcher) core.Node {
	if key == "" {
		return nil
	}
	enter := popoverDownEnterSpec()
	exit := popoverDownExitSpec()
	if key == "downloads" {
		enter = popoverUpEnterSpec()
		exit = popoverUpExitSpec()
	}
	m := core.NewMotion(cx, &enter)
	m.Exit(exit)
	var cached core.Node
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		applyPalette(cx.Env().Dark())
		if (!cx.Present() || activePopoverKey(l) != key) && cached != nil {
			return cached
		}
		switch key {
		case "downloads":
			cached = downloadsPopover(l, m.Style())
		case "user-menu":
			cached = userMenuPopover(l, m.Style())
		case "notifications":
			cached = notificationsPopover(l, m.Style())
		default:
			return nil
		}
		return cached
	})
}

func animatedModalView(cx *core.Scope, key string, rev *core.Signal[uint64], l *Launcher) core.Node {
	if key == "" {
		return nil
	}
	bgEnter := modalBackdropEnterSpec()
	bgM := core.NewMotion(cx, &bgEnter)
	bgM.Exit(modalBackdropExitSpec())

	dlgEnter := modalDialogEnterSpec()
	dlgM := core.NewMotion(cx, &dlgEnter)
	dlgM.Exit(modalDialogExitSpec())

	var cached core.Node
	return core.View{
		StyleFunc: func() core.Style {
			pe := core.PointerEventsAuto
			if !cx.Present() {
				pe = core.PointerEventsNone
			}
			z := 30
			if key == "sign-in" {
				z = 60
			} else if key == "install-plugin" {
				z = 40
			}
			return core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(0),
				Right:         core.Pt(0),
				Bottom:        core.Pt(0),
				Left:          core.Pt(0),
				ZIndex:        z,
				PointerEvents: pe,
				Animated:      bgM.Style(),
			}
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				applyPalette(cx.Env().Dark())
				if (!cx.Present() || activeModalKey(l) != key) && cached != nil {
					return cached
				}
				switch key {
				case "command-palette":
					cached = commandPaletteModal(l, dlgM.Style())
				case "import":
					cached = importProjectModal(l, dlgM.Style())
				case "add-local-engine":
					cached = addLocalEngineModal(l, dlgM.Style())
				case "install-plugin":
					cached = installPluginModal(l, dlgM.Style())
				case "new-plugin":
					cached = newPluginModal(l, dlgM.Style())
				case "publish":
					cached = publishModal(l, dlgM.Style())
				case "new-project":
					cached = newProjectModal(l, dlgM.Style())
				case "confirm-remove-engine":
					cached = confirmRemoveEngineModal(l, dlgM.Style())
				case "confirm-uninstall-plugin":
					cached = confirmUninstallPluginModal(l, dlgM.Style())
				case "sign-in":
					cached = signInOverlay(l, dlgM.Style())
				default:
					return nil
				}
				return cached
			}),
		},
	}
}

func animatedToastView(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	enter := toastEnterSpec()
	m := core.NewMotion(cx, &enter)
	m.Exit(toastExitSpec())
	var cached core.Node
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		applyPalette(cx.Env().Dark())
		msg := l.Toast()
		if (!cx.Present() || msg == "") && cached != nil {
			return cached
		}
		if msg == "" {
			return nil
		}
		cached = toastPill(l, msg, m.Style())
		return cached
	})
}

func toastPill(l *Launcher, msg string, anim *core.AnimatedStyle) core.Node {
	st := core.Style{
		Position:     core.Absolute,
		Right:        core.Pt(24),
		ZIndex:       70,
		MaxWidth:     core.Pt(420),
		Direction:    core.Row,
		AlignItems:   core.AlignStart,
		Gap:          10,
		Padding:      core.Symmetric(10, 14),
		Background:   colBtn,
		BorderWidth:  1,
		BorderColor:  colBtnRim,
		CornerRadius: 8,
		Overflow:     core.Hidden,
		Cursor:       core.CursorPointer,
		Transition:   trFast,
		Hover:        &core.Style{Background: colBtnHover, BorderColor: colHoverCardRim},
		Active:       &core.Style{Opacity: core.Alpha(0.85)},
		Animated:     anim,
	}
	if l.ShowLog() {
		st.Bottom = core.Pt(226)
	} else {
		st.Bottom = core.Pt(52)
	}
	return core.View{
		TestID:  "launcher-toast",
		Style:   st,
		OnPress: func(core.PressEvent) { l.ClearToast() },
		Children: []core.Node{
			core.View{
				Style:    core.Style{Padding: core.Edges{Top: 6}, FlexShrink: core.Shrink(0)},
				Children: []core.Node{statusDot(colAccentText, 6)},
			},
			core.Text{
				Content: msg,
				Style:   core.Style{FontSize: 13, LineHeight: 19, Color: colText, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			},
		},
	}
}

func userMenuPopover(l *Launcher, anim *core.AnimatedStyle) core.Node {
	cfg := l.Config()
	initial := profileInitial(cfg.ProfileName)
	signLbl := l.tr("退出登录", "Sign Out")
	if !l.SignedIn() {
		signLbl = l.tr("登录", "Sign In")
	}
	return core.View{
		TestID: "popover-user-menu",
		Style: core.Style{
			Position:     core.Absolute,
			Right:        core.Pt(24),
			Top:          core.Pt(66),
			ZIndex:       25,
			Width:        core.Pt(240),
			Padding:      core.All(6),
			Background:   colField,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 8,
			Animated:     anim,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         10,
					Padding:     core.Edges{Top: 8, Right: 10, Bottom: 10, Left: 10},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colCardBorder,
					Margin:      core.Edges{Bottom: 4},
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pt(32), Height: core.Pt(32), CornerRadius: 16, Background: colAvatarBg, BorderWidth: 1, BorderColor: colAvatarRim, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Text{Content: initial, Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText}},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{Content: l.profileDisplayName(cfg.ProfileName), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
							core.Text{Content: cfg.ProfileEmail, Style: core.Style{FontSize: 12, Color: colMuted, TextOverflow: core.EllipsizeTail}},
						},
					},
				},
			},
			menuActionRow("user-menu-profile", l.tr("个人中心", "Profile"), colText, func() { l.Navigate(ViewProfile) }),
			menuActionRow("user-menu-account", l.tr("账户设置", "Account Settings"), colText, func() { l.OpenAccountSettings() }),
			menuActionRow("user-menu-signout", signLbl, colDangerText, func() { l.ToggleSignIn() }),
		},
	}
}

func menuActionRow(testID, label string, fg core.Color, onPress func()) core.Node {
	return studioBtn(testID, label, nil, colClear, fg, colClear, 32, 10, 13, 500, onPress)
}

func notificationsPopover(l *Launcher, anim *core.AnimatedStyle) core.Node {
	notifs := l.Notifications()
	rows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(10, 14),
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    colCardBorder,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("通知", "Notifications"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
				ghostBtn("notif-mark-read", l.tr("全部标为已读", "Mark all read"), colAccentText, 26, func() { l.MarkAllNotificationsRead() }),
			},
		},
	}
	if len(notifs) == 0 {
		rows = append(rows, core.Text{
			Content: l.tr("暂无通知。", "No notifications yet."),
			Style:   core.Style{Padding: core.All(16), FontSize: 13, Color: colMuted},
		})
	}
	for _, n := range notifs {
		item := n
		dot := colAccentText
		switch item.Tone {
		case "warn":
			dot = colWarn
		case "fail":
			dot = colDanger
		case "ok":
			dot = colLive
		}
		if item.Read {
			dot = colIdleDot
		}
		rows = append(rows, core.View{
			TestID: "notif-item-" + item.ID,
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignStart,
				Gap:         10,
				Padding:     core.Symmetric(12, 14),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
				Cursor:      core.CursorPointer,
				Transition:  trRow,
				Hover:       rowHoverStyle(),
				Active:      rowPressStyle(),
			},
			OnPress: func(core.PressEvent) {
				if item.Action != nil {
					item.Action()
				}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Edges{Top: 6}}, Children: []core.Node{statusDot(dot, 6)}},
				core.View{
					Style: core.Style{FlexGrow: 1, Gap: 2},
					Children: []core.Node{
						core.Text{Content: item.Title, Style: core.Style{FontSize: 13, Color: colText}},
						core.Text{Content: item.Meta, Style: core.Style{FontSize: 12, Color: colMuted}},
					},
				},
			},
		})
	}
	return core.View{
		TestID: "popover-notifications",
		Style: core.Style{
			Position:     core.Absolute,
			Right:        core.Pt(64),
			Top:          core.Pt(66),
			ZIndex:       25,
			Width:        core.Pt(380),
			Background:   colField,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 8,
			Overflow:     core.Hidden,
			Animated:     anim,
		},
		Children: rows,
	}
}

func downloadsPopover(l *Launcher, anim *core.AnimatedStyle) core.Node {
	active, done, _ := l.ActiveDownloads()
	rows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(10, 16),
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    colCardBorder,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("下载", "Downloads"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
				ui.Button{
					TestID:   "dl-close-btn",
					Icon:     lucide.X,
					Label:    l.tr("关闭", "Close"),
					Variant:  ui.ButtonGhost,
					Tint:     func() core.Color { return colSecondary },
					Side:     28,
					IconSize: 14,
					OnPress:  func() { l.ToggleDownloads() },
				},
			},
		},
	}

	if len(active) == 0 {
		rows = append(rows, core.Text{
			Content: l.tr("没有进行中的下载。", "No active downloads."),
			Style:   core.Style{Padding: core.All(16), FontSize: 13, Color: colMuted},
		})
	} else {
		for _, g := range active {
			game := g
			btnTxt := l.tr("暂停", "Pause")
			stTxt := fmt.Sprintf("%d%%", game.Progress)
			if game.State == GamePaused {
				btnTxt = l.tr("继续", "Resume")
				stTxt = l.tr("已暂停 · ", "Paused · ") + stTxt
			}
			pct := float32(game.Progress)
			rows = append(rows, core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         12,
					Padding:     core.Symmetric(12, 16),
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colCardBorder,
				},
				Children: []core.Node{
					coverArtCanvas(game.ID, game.AccentColor, core.Style{Width: core.Pt(38), Height: core.Pt(48), CornerRadius: 4, FlexShrink: core.Shrink(0)}),
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 8},
								Children: []core.Node{
									core.Text{Content: game.Title, Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
									core.Text{Content: stTxt, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
								},
							},
							ui.Progress{Value: func() float32 { return pct }, Label: game.Title},
						},
					},
					secondaryBtn("dl-toggle-"+game.ID, btnTxt, nil, 30, func() { l.TriggerGameAction(game.Title) }),
				},
			})
		}
	}

	if len(done) > 0 {
		rows = append(rows, core.Text{
			Content: l.tr("最近完成", "Recently Completed"),
			Style:   core.Style{Padding: core.Edges{Top: 10, Left: 16, Right: 16, Bottom: 4}, FontSize: 12, Color: colMuted},
		})
		for _, d := range done {
			rows = append(rows, core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 16)},
				Children: []core.Node{
					core.Text{Content: d.Name, Style: core.Style{FontSize: 13, Color: colText}},
					core.Text{Content: d.At, Style: core.Style{FontSize: 12, Color: colMuted}},
				},
			})
		}
	}

	rows = append(rows, core.View{
		Style: core.Style{
			Direction:      core.Row,
			JustifyContent: core.JustifyEnd,
			Padding:        core.Symmetric(10, 16),
			Borders:        core.Edges{Top: 1},
			BorderColor:    colCardBorder,
		},
		Children: []core.Node{
			ghostBtn("dl-go-library", l.tr("打开游戏库", "Open Library"), colAccentText, 28, func() {
				l.SetLibraryTab("all")
				l.Navigate(ViewLibrary)
			}),
		},
	})

	return core.View{
		TestID: "popover-downloads",
		Style: core.Style{
			Position:     core.Absolute,
			Left:         core.Pt(92),
			Bottom:       core.Pt(44),
			ZIndex:       26,
			Width:        core.Pt(380),
			Background:   colField,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 8,
			Overflow:     core.Hidden,
			Animated:     anim,
		},
		Children: rows,
	}
}

func commandPaletteModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	items := l.CommandItems()
	listNodes := make([]core.Node, 0, len(items)*2)
	lastGroup := ""
	for i, it := range items {
		item := it
		if item.Group != lastGroup {
			lastGroup = item.Group
			listNodes = append(listNodes, core.Text{
				Content: item.Group,
				Style:   core.Style{Padding: core.Edges{Top: 8, Right: 10, Bottom: 4, Left: 10}, FontSize: 12, FontWeight: 500, Color: colMuted},
			})
		}
		bg := colClear
		if i == 0 {
			bg = colBtn
		}
		listNodes = append(listNodes, core.View{
			TestID: fmt.Sprintf("cmd-item-%d", i),
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(38),
				Padding:        core.Symmetric(0, 10),
				CornerRadius:   6,
				Background:     bg,
				Cursor:         core.CursorPointer,
				Transition:     trFast,
				Hover:          &core.Style{Background: colBtnHover},
				Active:         rowPressStyle(),
			},
			OnPress: func(core.PressEvent) {
				if item.Run != nil {
					item.Run()
				}
			},
			Children: []core.Node{
				core.Text{Content: item.Label, Style: core.Style{FontSize: 14, Color: colText}},
				core.Text{Content: item.Hint, Style: core.Style{FontSize: 12, Color: colMuted}},
			},
		})
	}
	if len(items) == 0 {
		listNodes = append(listNodes, core.Text{
			TestID:  "cmd-empty",
			Content: l.tr("没有匹配的结果", "No matching commands"),
			Style:   core.Style{Padding: core.Symmetric(20, 10), FontSize: 14, Color: colSecondary},
		})
	}

	return modalBackdrop("modal-command-palette", 88, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(640),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Height:      core.Pt(54),
					Padding:     core.Symmetric(0, 16),
					Gap:         10,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colCardBorder,
				},
				Children: []core.Node{
					core.Icon{SVG: lucide.Search(), Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), Color: colMuted}},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							ui.Input{
								TestID:      "cmd-search-input",
								Value:       func() string { return l.CommandQuery() },
								Placeholder: l.tr("输入关键词，例如：新建、物理、Demo…", "Type a keyword: new, physics, demo…"),
								AutoFocus:   true,
								Style:       core.Style{Height: core.Pt(36), Background: colClear, BorderWidth: 0, Color: colText, FontSize: 15},
								OnChange:    func(v string) { l.SetCommandQuery(v) },
							},
						},
					},
					secondaryBtn("cmd-close-btn", "Esc", nil, 28, func() { l.CloseCommandPalette() }),
				},
			},
			ui.ScrollView{
				EdgeColor:    func() core.Color { return colSurface },
				Style:        core.Style{MaxHeight: core.Pt(420)},
				ContentStyle: core.Style{Padding: core.All(8), Gap: 2},
				Children:     listNodes,
			},
		},
	})
}

func importProjectModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	impPath, insp, impErr := l.ImportState()

	var preview core.Node
	if insp != nil {
		foundTxt := l.tr("找到 game.yaml（NSGo Game 项目）", "Found game.yaml (NSGo Game project)")
		if !insp.HasGameYAML && insp.HasNSGoYAML {
			foundTxt = l.tr("找到 nsgo.yaml（NSGo App 应用）", "Found nsgo.yaml (NSGo App)")
		} else if !insp.HasGameYAML {
			foundTxt = l.tr("目录存在（将作为新项目导入）", "Directory exists")
		}
		origin := insp.EngineFrom
		if origin == "" {
			origin = "go.mod"
		}
		var tgtNames []string
		for _, t := range insp.Targets {
			tgtNames = append(tgtNames, PlatformName(t))
		}
		metaLine := fmt.Sprintf("%s %s · %s %s：NSGo %s", l.tr("名称", "Name"), insp.Name, l.tr("引擎由", "Engine from"), origin, insp.EngineVer)
		if insp.Kind == ProjectKindApp && insp.AppID != "" {
			metaLine = fmt.Sprintf("%s %s (%s) · %s %s：NSGo %s", l.tr("应用", "App"), insp.Name, insp.AppID, l.tr("引擎由", "Engine from"), origin, insp.EngineVer)
		}
		preview = core.View{
			Style: core.Style{Padding: core.Symmetric(12, 14), Gap: 6, Background: colBg, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
			Children: []core.Node{
				core.Text{Content: foundTxt, Style: core.Style{FontSize: 13, Color: colLive}},
				core.Text{Content: metaLine, Style: core.Style{FontSize: 13, Color: colBody}},
				core.Text{Content: l.tr("构建目标：", "Targets: ") + strings.Join(tgtNames, "、"), Style: core.Style{FontSize: 13, Color: colMuted}},
			},
		}
	} else {
		preview = core.View{
			Style: core.Style{Padding: core.Symmetric(12, 14), Background: colBg, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
			Children: []core.Node{
				core.Text{Content: impErr, Style: core.Style{FontSize: 13, Color: colDangerText}},
			},
		}
	}

	return modalBackdrop("modal-import-project", 110, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(560),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colFieldRim,
			CornerRadius: 10,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Symmetric(18, 22), Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
				Children: []core.Node{
					core.Text{Content: l.tr("导入项目", "Import Project"), Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText}},
				},
			},
			core.View{
				Style: core.Style{Padding: core.Symmetric(20, 22), Gap: 14},
				Children: []core.Node{
					core.Text{Content: l.tr("项目文件夹", "Project Folder"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									textInputField("import-path-input", func() string { return impPath }, "~/code/mygame", true, func(v string) {
										l.SetImportPath(v)
									}),
								},
							},
							secondaryBtn("import-browse-btn", l.tr("浏览", "Browse"), nil, 36, func() {
								l.PickImportPath()
							}),
						},
					},
					preview,
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifyEnd,
					Gap:            10,
					Padding:        core.Symmetric(14, 22),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					outlineBtn("import-cancel-btn", l.tr("取消", "Cancel"), colText, colBtnRim, 36, func() { l.CloseImport() }),
					primaryBtn("import-confirm-btn", l.tr("导入", "Import"), nil, 36, func() { l.ConfirmImport() }),
				},
			},
		},
	})
}

func publishModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	proj, ver, notes := l.PublishState()

	return modalBackdrop("modal-publish", 72, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(640),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colFieldRim,
			CornerRadius: 6,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(20, 26),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 2},
						Children: []core.Node{
							core.Text{Content: l.tr("发布", "Publish"), Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
							core.Text{Content: proj.Name, Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText}},
						},
					},
					ui.Button{
						TestID:   "publish-close-btn",
						Icon:     lucide.X,
						Label:    l.tr("关闭", "Close"),
						Variant:  ui.ButtonGhost,
						Tint:     func() core.Color { return colBody },
						Side:     36,
						IconSize: 18,
						OnPress:  func() { l.ClosePublish() },
					},
				},
			},
			core.View{
				Style: core.Style{Padding: core.Symmetric(20, 26), Gap: 18},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.Text{Content: l.tr("版本号", "Version"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
							textInputField("publish-ver-input", func() string { return ver }, "0.1.0", true, func(v string) { l.SetPublishVersion(v) }),
						},
					},
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.Text{Content: l.tr("构建产物", "Build Artifacts"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
							core.View{
								Style: core.Style{Background: colField, BorderWidth: 1, BorderColor: colFieldRim, CornerRadius: 6},
								Children: func() []core.Node {
									if l.IsSeeded() {
										return []core.Node{
											artifactRow("Web", l.tr("已构建 · 最新", "Built · Up to date"), colAccentText, true),
											artifactRow("Windows", l.tr("代码有改动，发布时重新构建", "Changed, will rebuild on publish"), colWarn, true),
											artifactRow("macOS", l.tr("代码有改动，发布时重新构建", "Changed, will rebuild on publish"), colWarn, false),
										}
									}
									if len(proj.Targets) == 0 {
										return []core.Node{
											artifactRow("Release", l.tr("发布时执行打包构建", "Will build on publish"), colSecondary, false),
										}
									}
									rows := make([]core.Node, 0, len(proj.Targets))
									for i, t := range proj.Targets {
										st := l.tr("未构建 · 发布时构建", "Not built · will build on publish")
										col := colSecondary
										switch t.Status {
										case BuildOK:
											st = l.tr("上次构建成功", "Last build succeeded")
											col = colLive
										case BuildFailed:
											st = l.tr("上次构建失败 · 发布时重试", "Last build failed · will retry")
											col = colDangerText
										case BuildRunning:
											st = l.tr("构建中…", "Building…")
											col = colAccentText
										}
										rows = append(rows, artifactRow(PlatformName(t.Target), st, col, i < len(proj.Targets)-1))
									}
									return rows
								}(),
							},
						},
					},
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.Text{Content: l.tr("发布到", "Publish To"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
							core.View{
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          12,
									Padding:      core.All(14),
									Background:   core.RGBA(0x2563EB, 0.06),
									BorderWidth:  1,
									BorderColor:  core.RGBA(0x2563EB, 0.50),
									CornerRadius: 6,
								},
								Children: []core.Node{
									statusDot(colAccentText, 10),
									core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											core.Text{Content: l.tr("本地游戏库", "Local Game Library"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
											core.Text{Content: l.tr("出现在「游戏库 › 我发布的」，可以直接玩", "Appears in Library › Published by Me"), Style: core.Style{FontSize: 13, Color: colSecondary}},
										},
									},
								},
							},
							core.View{
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          12,
									Padding:      core.All(14),
									Background:   colField,
									BorderWidth:  1,
									BorderColor:  colFieldRim,
									CornerRadius: 6,
								},
								Children: []core.Node{
									statusDot(colFaint, 10),
									core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											core.Text{Content: "Wiz Games", Style: core.Style{FontSize: 14, FontWeight: 600, Color: colMuted}},
											core.Text{Content: l.tr("wiz.games · 即将接入", "wiz.games · Coming soon"), Style: core.Style{FontSize: 13, Color: colMuted}},
										},
									},
								},
							},
						},
					},
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.Text{Content: l.tr("更新说明", "Release Notes"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
							ui.Input{
								TestID:      "publish-notes-input",
								Value:       func() string { return notes },
								Placeholder: l.tr("这个版本改了什么", "What changed in this release"),
								Multiline:   true,
								Style: core.Style{
									Height:       core.Pt(78),
									Background:   colField,
									Color:        colText,
									BorderWidth:  1,
									BorderColor:  colFieldRim,
									CornerRadius: 6,
									Padding:      core.Symmetric(10, 12),
									FontSize:     13,
								},
								OnChange: func(v string) { l.SetPublishNotes(v) },
							},
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifyEnd,
					Gap:            10,
					Padding:        core.Symmetric(16, 26),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					outlineBtn("publish-cancel-btn", l.tr("取消", "Cancel"), colText, colBtnRim, 36, func() { l.ClosePublish() }),
					primaryBtn("publish-confirm-btn", l.tr("构建并发布", "Build & Publish"), nil, 36, func() { l.ConfirmPublish() }),
				},
			},
		},
	})
}

func artifactRow(name, status string, statusCol core.Color, borderBottom bool) core.Node {
	var borders core.Edges
	if borderBottom {
		borders.Bottom = 1
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(36),
			Padding:        core.Symmetric(0, 14),
			Borders:        borders,
			BorderColor:    colFieldRim,
		},
		Children: []core.Node{
			core.Text{Content: name, Style: core.Style{FontSize: 14, Color: colText}},
			core.Text{Content: status, Style: core.Style{FontSize: 12, Color: statusCol}},
		},
	}
}

func newProjectModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	tplID, npName, npPath, npEng, npTargets, npGit := l.NewProjectState()
	npKind := l.NewProjectKind()
	npAppID := l.NewProjectAppID()
	allTemplates := l.AllTemplates()
	engines := l.Engines()
	defID := l.DefaultEngineID()

	var shortIDs []string
	if npKind == ProjectKindApp {
		shortIDs = []string{"nsgo-go", "nsgo-desktop", "nsgo-notes", "nsgo-tabs", "nsgo-fetch", "nsgo-server-todolist", "nsgo-tsx"}
	} else {
		shortIDs = []string{"starter", "platformer2d", "roguelike2d", "survivors2d", "match3", "action3d"}
	}
	if !slices.Contains(shortIDs, tplID) {
		shortIDs = append(shortIDs, tplID)
	}
	tplItems := []core.Node{
		core.Text{Content: l.tr("选择模板", "Choose Template"), Style: core.Style{FontSize: 12, FontWeight: 500, Color: colMuted}},
	}
	for _, id := range shortIDs {
		var tpl Template
		found := false
		for _, t := range allTemplates {
			if t.ID == id {
				tpl = t
				found = true
				break
			}
		}
		if !found {
			continue
		}
		cur := tpl
		on := cur.ID == tplID
		bg, rim := colClear, colCardBorder
		if on {
			bg, rim = colBtn, colAccent
		}
		tag := "2D"
		if cur.Kind == ProjectKindApp {
			tag = "App"
		} else if strings.HasPrefix(cur.Tags, "3D") || cur.Category == "3d" {
			tag = "3D"
		} else if cur.Default {
			tag = "—"
		}
		tplItems = append(tplItems, core.View{
			TestID: "np-tpl-" + cur.ID,
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          12,
				Padding:      core.All(10),
				CornerRadius: 6,
				Background:   bg,
				BorderWidth:  1,
				BorderColor:  rim,
				Cursor:       core.CursorPointer,
				Transform:    core.Transform{Scale: 1},
				Transition:   trFast,
				Hover:        &core.Style{Background: colBtnHover, BorderColor: colHoverCardRim},
				Active:       &core.Style{Transform: core.Transform{Scale: 0.985}},
			},
			OnPress: func(core.PressEvent) { l.SetNewProjectTemplate(cur.ID) },
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(34),
						Height:         core.Pt(34),
						CornerRadius:   6,
						Background:     colField,
						BorderWidth:    1,
						BorderColor:    colFieldRim,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.Shrink(0),
					},
					Children: []core.Node{
						core.Text{Content: tag, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colSecondary}},
					},
				},
				core.View{
					Style: core.Style{Gap: 2},
					Children: []core.Node{
						core.Text{Content: l.templateTitle(cur), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
						core.Text{Content: cur.ID, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
					},
				},
			},
		})
	}
	tplKindCount := 0
	for _, t := range allTemplates {
		if (npKind == ProjectKindApp && t.Kind == ProjectKindApp) || (npKind != ProjectKindApp && t.Kind != ProjectKindApp) {
			tplKindCount++
		}
	}
	tplItems = append(tplItems, ghostBtn("np-all-templates", fmt.Sprintf("%s %d %s", l.tr("查看全部", "View all"), tplKindCount, l.tr("个模板", "templates")), colAccentText, 30, func() {
		if npKind == ProjectKindApp {
			l.SetMode(ModeApp)
		} else {
			l.SetMode(ModeGame)
		}
		l.Navigate(ViewTemplates)
	}))

	pickerEngines := selectPriorityEngines(filterEnginesByChannel(engines, l.Config().UpdateChannel), defID, 5)
	engOpts := make([]core.Node, 0, len(pickerEngines))
	for _, e := range pickerEngines {
		eng := e
		on := npEng == eng.Version
		bg, rim, fg := colField, colFieldRim, colSecondary
		if on {
			bg = core.RGBA(0x2563EB, 0.12)
			rim = core.RGBA(0x2563EB, 0.55)
			fg = colText
		}
		lbl := shortEngineVersion(eng.Version)
		if eng.ID == defID {
			lbl += l.tr(" · 默认", " · Default")
		}
		engOpts = append(engOpts, studioBtn("np-eng-"+eng.ID, lbl, nil, bg, fg, rim, 34, 12, 12, 500, func() {
			l.SetNewProjectEngine(eng.Version)
		}))
	}

	tgtChips := make([]core.Node, 0, len(AllPlatforms))
	for _, p := range AllPlatforms {
		pl := p
		on := npTargets[pl.ID]
		bg, rim, fg := colField, colFieldRim, colSecondary
		if on {
			bg = core.RGBA(0x2563EB, 0.12)
			rim = core.RGBA(0x2563EB, 0.55)
			fg = colText
		}
		tgtChips = append(tgtChips, core.View{
			TestID: "np-target-" + string(pl.ID),
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Height:       core.Pt(36),
				Padding:      core.Symmetric(0, 12),
				Gap:          8,
				Background:   bg,
				BorderWidth:  1,
				BorderColor:  rim,
				CornerRadius: 4,
				Cursor:       core.CursorPointer,
				Transform:    core.Transform{Scale: 1},
				Transition:   trFast,
				Hover:        &core.Style{BorderColor: colHoverCardRim},
				Active:       &core.Style{Transform: core.Transform{Scale: 0.97}},
			},
			OnPress: func(core.PressEvent) { l.ToggleNewProjectTarget(pl.ID) },
			Children: []core.Node{
				ui.Checkbox{Checked: func() bool { return on }, OnChange: func(bool) { l.ToggleNewProjectTarget(pl.ID) }},
				core.Text{Content: pl.Name, Style: core.Style{FontSize: 13, Color: fg}},
			},
		})
	}

	cmdPreview := l.NewProjectCommand()

	kindGameBg, kindGameFg := colClear, colSecondary
	kindAppBg, kindAppFg := colClear, colSecondary
	if npKind == ProjectKindApp {
		kindAppBg, kindAppFg = colTabActive, colActiveText
	} else {
		kindGameBg, kindGameFg = colTabActive, colActiveText
	}

	formFields := []core.Node{
		core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: func() string {
					if npKind == ProjectKindApp {
						return l.tr("应用名称", "App Name")
					}
					return l.tr("项目名称", "Project Name")
				}(), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				textInputField("np-name-input", func() string { return npName }, "mygame", false, func(v string) { l.SetNewProjectName(v) }),
			},
		},
	}
	if npKind == ProjectKindApp {
		formFields = append(formFields, core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("应用 ID（nsgo.yaml id）", "Bundle ID (nsgo.yaml id)"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				textInputField("np-appid-input", func() string { return npAppID }, "dev.example.myapp", true, func(v string) { l.SetNewProjectAppID(v) }),
			},
		})
	}
	formFields = append(formFields,
		core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("保存位置", "Location"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								textInputField("np-path-input", func() string { return npPath }, "~/code", true, func(v string) { l.SetNewProjectPath(v) }),
							},
						},
						secondaryBtn("np-browse-btn", l.tr("浏览", "Browse"), nil, 36, func() { l.PickNewProjectPath() }),
					},
				},
			},
		},
		core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("锁定引擎版本", "Lock Engine Version"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: engOpts},
			},
		},
		core.View{
			Style: core.Style{Gap: 8},
			Children: []core.Node{
				core.Text{Content: l.tr("构建目标", "Build Targets"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: tgtChips},
			},
		},
		core.View{
			TestID:  "np-git-toggle",
			Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
			OnPress: func(core.PressEvent) { l.ToggleNewProjectGit() },
			Children: []core.Node{
				ui.Checkbox{Checked: func() bool { return npGit }, OnChange: func(bool) { l.ToggleNewProjectGit() }},
				core.Text{Content: l.tr("初始化 Git 仓库", "Initialize Git repository"), Style: core.Style{FontSize: 14, Color: colText}},
			},
		},
	)

	return modalBackdrop("modal-new-project", 60, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(920),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colFieldRim,
			CornerRadius: 6,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			// Modal header
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(18, 24),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16},
						Children: []core.Node{
							core.Text{Content: l.tr("新建", "Create New"), Style: core.Style{FontSize: 18, FontWeight: 600, Color: colText}},
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colBg, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
								Children: []core.Node{
									studioBtn("np-kind-game", l.tr("游戏项目", "Game"), nil, kindGameBg, kindGameFg, colClear, 28, 12, 12, 500, func() {
										l.SetNewProjectKind(ProjectKindGame)
									}),
									studioBtn("np-kind-app", "NSGo App", nil, kindAppBg, kindAppFg, colClear, 28, 12, 12, 500, func() {
										l.SetNewProjectKind(ProjectKindApp)
									}),
								},
							},
						},
					},
					ui.Button{
						TestID:   "np-close-btn",
						Icon:     lucide.X,
						Label:    l.tr("关闭", "Close"),
						Variant:  ui.ButtonGhost,
						Tint:     func() core.Color { return colBody },
						Side:     34,
						IconSize: 18,
						OnPress:  func() { l.CloseNewProject() },
					},
				},
			},
			// Modal body: Left template list + Right form
			core.View{
				Style: core.Style{Direction: core.Row},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Width: core.Pt(270), FlexShrink: core.Shrink(0), Padding: core.All(20), Gap: 8, Background: colSidebar, Borders: core.Edges{Right: 1}, BorderColor: colCardBorder},
						Children: tplItems,
					},
					core.View{
						Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Padding: core.All(24), Gap: 16},
						Children: formFields,
					},
				},
			},
			// Modal footer
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            12,
					Padding:        core.Symmetric(16, 24),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.Text{TestID: "np-cmd-preview", Content: cmdPreview, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 10},
						Children: []core.Node{
							outlineBtn("np-cancel-btn", l.tr("取消", "Cancel"), colText, colBtnRim, 36, func() { l.CloseNewProject() }),
							primaryBtn("np-create-btn", l.tr("创建项目", "Create Project"), nil, 36, func() { _ = l.CreateProject() }),
						},
					},
				},
			},
		},
	})
}

func signInOverlay(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	return core.View{
		TestID: "overlay-signin",
		Style: core.Style{
			Width:          core.Pct(100),
			Height:         core.Pct(100),
			Background:     colBg,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(24),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(360), Gap: 16, Animated: dlgAnim},
				Children: []core.Node{
					core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Margin: core.Edges{Bottom: 8}},
						Children: []core.Node{
							nsgoBrandLogo(64),
							core.Text{Content: l.tr("登录 NSGo", "Sign in to NSGo"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
						},
					},
					ui.Button{
						TestID:    "signin-github-btn",
						Text:      l.tr("使用 GitHub 登录", "Continue with GitHub"),
						Variant:   ui.ButtonPrimary,
						Color:     func() core.Color { return colText },
						TextStyle: core.Style{FontSize: 15, FontWeight: 600, Color: colBg},
						Style:     core.Style{Width: core.Pct(100), Height: core.Pt(44), CornerRadius: 8},
						OnPress:   func() { l.SignInWithGitHub() },
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
						Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1, Height: core.Pt(1), Background: colCardBorder}},
							core.Text{Content: l.tr("或者用邮箱", "or with email"), Style: core.Style{FontSize: 12, Color: colFaint}},
							core.View{Style: core.Style{FlexGrow: 1, Height: core.Pt(1), Background: colCardBorder}},
						},
					},
					core.Text{Content: l.tr("邮箱", "Email"), Style: core.Style{FontSize: 13, Color: colBody}},
					textInputField("signin-email-input", func() string { return l.SignEmail() }, "you@example.com", false, func(v string) {
						l.SetSignEmail(v)
					}),
					primaryBtn("signin-email-btn", l.tr("发送登录链接", "Send Sign-in Link"), nil, 40, func() {
						_ = l.SignInWithEmail()
					}),
				},
			},
		},
	}
}

func addLocalEngineModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	_, _, insp, errMsg := l.AddLocalEngineModalState()
	bodyKids := []core.Node{
		core.Text{
			Content: l.tr("选择本地 NSGo 源码仓库路径（包含 module github.com/nsgo-dev/nsgo 的 go.mod）", "Enter a local NSGo source checkout path (containing go.mod with module github.com/nsgo-dev/nsgo)"),
			Style:   core.Style{FontSize: 13, Color: colSecondary},
		},
		core.View{
			Style: core.Style{Direction: core.Row, Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						textInputField("local-engine-path-input", func() string {
							_, p, _, _ := l.AddLocalEngineModalState()
							return p
						}, "~/src/nsgo", true, func(v string) {
							l.SetLocalEnginePath(v)
						}),
					},
				},
				secondaryBtn("local-engine-browse-btn", l.tr("浏览", "Browse"), nil, 36, func() {
					l.PickLocalEnginePath()
				}),
			},
		},
	}
	if insp != nil {
		bodyKids = append(bodyKids, core.View{
			TestID: "local-engine-preview",
			Style:  core.Style{Padding: core.All(14), Gap: 6, Background: colField, BorderWidth: 1, BorderColor: colFieldRim, CornerRadius: 6},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						badgePill("Local", core.RGBA(0x3DDC84, 0.14), colLive, true),
						core.Text{Content: "github.com/nsgo-dev/nsgo", Style: core.Style{FontFamily: monoFont, FontSize: 13, FontWeight: 600, Color: colText}},
					},
				},
				core.Text{Content: l.tr("版本修订：", "Revision: ") + insp.Version, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colBody}},
				core.Text{Content: insp.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
			},
		})
	} else if errMsg != "" {
		bodyKids = append(bodyKids, core.Text{
			TestID:  "local-engine-err",
			Content: errMsg,
			Style:   core.Style{FontSize: 12, Color: colDangerText},
		})
	}

	return modalBackdrop("modal-add-local-engine", 100, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(520),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 10,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(16, 20),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.Text{Content: l.tr("添加本地 NSGo 引擎构建", "Add Local NSGo Engine Checkout"), Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
					ui.Button{
						TestID:   "local-engine-close-btn",
						Icon:     lucide.X,
						Label:    l.tr("关闭", "Close"),
						Variant:  ui.ButtonGhost,
						Tint:     func() core.Color { return colSecondary },
						Side:     28,
						IconSize: 14,
						OnPress:  func() { l.CloseAddLocalEngine() },
					},
				},
			},
			core.View{
				Style:    core.Style{Padding: core.All(20), Gap: 12},
				Children: bodyKids,
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifyEnd,
					Gap:            10,
					Padding:        core.Symmetric(14, 20),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					outlineBtn("local-engine-cancel-btn", l.tr("取消", "Cancel"), colText, colBtnRim, 34, func() { l.CloseAddLocalEngine() }),
					primaryBtn("local-engine-confirm-btn", l.tr("添加到引擎列表", "Add Engine"), nil, 34, func() { _ = l.ConfirmAddLocalEngine() }),
				},
			},
		},
	})
}

func confirmRemoveEngineModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	engID := l.ConfirmingRemoveEngineID()
	var eng *EngineInstall
	for _, e := range l.Engines() {
		if e.ID == engID {
			cp := e
			eng = &cp
			break
		}
	}
	if eng == nil {
		return core.View{}
	}
	ver := shortEngineVersion(eng.Version)
	users := l.EngineUsers(eng.Version)

	title := l.tr("卸载引擎", "Uninstall Engine") + " " + ver
	confirmLbl := l.tr("确认卸载", "Uninstall")
	desc := l.tr("将从本机缓存中删除该版本引擎文件，删除后若需要可随时重新安装。", "This deletes the cached engine files from disk. You can reinstall this version at any time.")
	if eng.IsLocal {
		title = l.tr("移除本地源码引擎", "Remove Local Engine") + " " + ver
		confirmLbl = l.tr("确认移除", "Remove")
		desc = l.tr("仅从启动器列表中移除记录，不会删除磁盘上的本地源码目录。", "Removes this entry from the launcher list without deleting your local source checkout on disk.")
	}

	bodyKids := []core.Node{
		core.Text{Content: desc, Style: core.Style{FontSize: 13, LineHeight: 20, Color: colSecondary}},
		core.View{
			Style: core.Style{
				Padding:      core.Symmetric(8, 12),
				Background:   colField,
				BorderWidth:  1,
				BorderColor:  colFieldRim,
				CornerRadius: 6,
			},
			Children: []core.Node{
				core.Text{Content: eng.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colBody, TextOverflow: core.EllipsizeTail}},
			},
		},
	}
	if len(users) > 0 {
		bodyKids = append(bodyKids, core.View{
			Style: core.Style{
				Padding:      core.Symmetric(10, 12),
				Background:   core.RGBA(0xFFC14D, 0.10),
				BorderWidth:  1,
				BorderColor:  core.RGBA(0xFFC14D, 0.40),
				CornerRadius: 6,
			},
			Children: []core.Node{
				core.Text{
					Content: fmt.Sprintf("%s %s", strings.Join(users, "、"), l.tr("锁定了这个版本，卸载后打开这些项目时需要重新下载。", "lock this version and will need to re-download it when opened.")),
					Style:   core.Style{FontSize: 12, LineHeight: 18, Color: colWarn},
				},
			},
		})
	}

	return modalBackdrop("modal-confirm-remove-engine", 140, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(460),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 10,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(16, 20),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.Text{Content: title, Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
					ui.Button{
						TestID:  "engine-remove-close",
						Text:    "×",
						Variant: ui.ButtonGhost,
						Style:   core.Style{Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 6},
						OnPress: func() { l.CancelRemoveEngine() },
					},
				},
			},
			core.View{
				Style:    core.Style{Padding: core.All(20), Gap: 12},
				Children: bodyKids,
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifyEnd,
					Gap:            10,
					Padding:        core.Symmetric(14, 20),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					outlineBtn("engine-remove-cancel", l.tr("取消", "Cancel"), colText, colBtnRim, 34, func() { l.CancelRemoveEngine() }),
					studioBtn("engine-remove-confirm", confirmLbl, nil, colDangerFill, colWhite, colDangerFill, 34, 16, 13, 600, func() { l.RemoveEngine(engID) }),
				},
			},
		},
	})
}

func confirmUninstallPluginModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	pid := l.ConfirmUninstallPluginID()
	var pl *PluginRecord
	for _, p := range l.Plugins() {
		if p.ID == pid {
			cp := p
			pl = &cp
			break
		}
	}
	if pl == nil {
		return core.View{}
	}
	title := l.tr("卸载插件", "Uninstall Plugin") + " " + pl.Name
	desc := l.tr("将停用并从启动器移除该插件记录，不会删除你的项目文件。", "Disables and removes this plugin from the launcher without deleting your project files.")
	if pl.Path != "" {
		desc = l.tr("仅从启动器移除该本地插件注册记录，本地插件目录保留在磁盘上。", "Unregisters this local plugin from the launcher while keeping its directory on disk.")
	}
	return modalBackdrop("modal-confirm-uninstall-plugin", 140, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(440),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colBtnRim,
			CornerRadius: 10,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(16, 20),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					core.Text{Content: title, Style: core.Style{FontSize: 16, FontWeight: 600, Color: colText}},
					ui.Button{
						TestID:  "plugin-uninstall-close",
						Text:    "×",
						Variant: ui.ButtonGhost,
						Style:   core.Style{Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 6},
						OnPress: func() { l.CancelUninstallPlugin() },
					},
				},
			},
			core.View{
				Style: core.Style{Padding: core.All(20), Gap: 10},
				Children: []core.Node{
					core.Text{Content: desc, Style: core.Style{FontSize: 13, LineHeight: 20, Color: colSecondary}},
					core.View{
						Style: core.Style{
							Padding:      core.Symmetric(8, 12),
							Background:   colField,
							BorderWidth:  1,
							BorderColor:  colFieldRim,
							CornerRadius: 6,
						},
						Children: []core.Node{
							core.Text{Content: pl.ID + " · v" + pl.Version, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colBody}},
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					JustifyContent: core.JustifyEnd,
					Gap:            10,
					Padding:        core.Symmetric(14, 20),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					outlineBtn("plugin-uninstall-cancel", l.tr("取消", "Cancel"), colText, colBtnRim, 34, func() { l.CancelUninstallPlugin() }),
					studioBtn("plugin-uninstall-confirm", l.tr("确认卸载", "Uninstall"), nil, colDangerFill, colWhite, colDangerFill, 34, 16, 13, 600, func() { l.RequestUninstallPlugin(pid) }),
				},
			},
		},
	})
}

func modalBackdrop(testID string, topPad core.Points, dlgAnim *core.AnimatedStyle, dialog core.Node) core.Node {
	return core.View{
		TestID: testID,
		Style: core.Style{
			Width:          core.Pct(100),
			Height:         core.Pct(100),
			Background:     colScrim,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyStart,
			Padding:        core.Edges{Top: topPad, Right: 24, Bottom: 24, Left: 24},
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pct(100),
					AlignItems: core.AlignCenter,
					Animated:   dlgAnim,
				},
				Children: []core.Node{dialog},
			},
		},
	}
}
