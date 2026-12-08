package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func pluginsView(l *Launcher) core.Node {
	tab := l.PluginsTab()
	q := strings.ToLower(strings.TrimSpace(l.PluginsQuery()))
	allPlugins := l.Plugins()
	problems := l.PluginProblems()

	enabledCount := 0
	for _, p := range allPlugins {
		if p.Enabled {
			enabledCount++
		}
	}

	// Tabs
	tabSpecs := [][2]string{
		{"installed", l.tr("已安装", "Installed")},
		{"catalog", l.tr("市场与推荐", "Catalog")},
		{"project", l.tr("项目插件", "Project Plugins")},
	}
	tabNodes := make([]core.Node, 0, len(tabSpecs))
	for _, ts := range tabSpecs {
		id, lbl := ts[0], ts[1]
		on := tab == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colWhite
		}
		tabNodes = append(tabNodes, studioBtn("plugins-tab-"+id, lbl, nil, bg, fg, colClear, 30, 14, 13, 500, func() {
			l.SetPluginsTab(id)
		}))
	}

	children := []core.Node{
		// Header row
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10},
					Children: []core.Node{
						core.Text{Content: l.tr("插件", "Plugins"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
						core.Text{
							TestID:  "plugins-summary",
							Content: fmt.Sprintf("%s %d / %s %d", l.tr("已启用", "Enabled"), enabledCount, l.tr("共", "Total"), len(allPlugins)),
							Style:   core.Style{FontSize: 13, Color: colMuted},
						},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 8},
					Children: []core.Node{
						outlineBtn("plugins-rescan-btn", l.tr("重新扫描", "Rescan"), colBody, colFieldRim, 32, func() {
							l.RescanPluginsDir()
						}),
						outlineBtn("plugins-open-dir-btn", l.tr("插件目录", "Plugins Folder"), colBody, colFieldRim, 32, func() {
							dir := l.Config().PluginsDir
							if dir == "" {
								dir = "~/sdk/nsgo/plugins"
							}
							l.RevealPath(dir)
						}),
						primaryBtn("plugins-install-local-btn", l.tr("安装本地插件", "Install Local"), lucide.Plus, 32, func() {
							l.OpenInstallPlugin()
						}),
					},
				},
			},
		},
		// Tab bar + search box
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16},
			Children: []core.Node{
				core.View{
					Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
					Children: tabNodes,
				},
				core.View{
					Style: core.Style{Width: core.Pt(280)},
					Children: []core.Node{
						textInputField("plugins-search-input", func() string { return l.PluginsQuery() }, l.tr("筛选插件名称、ID 或作者…", "Filter plugins by name, ID, or author…"), false, func(v string) {
							l.SetPluginsQuery(v)
						}),
					},
				},
			},
		},
	}

	if len(problems) > 0 {
		probLines := make([]core.Node, 0, len(problems)+1)
		probLines = append(probLines, core.Text{
			Content: fmt.Sprintf(l.tr("插件状态提示（%d）", "Plugin notices (%d)"), len(problems)),
			Style:   core.Style{FontSize: 13, FontWeight: 600, Color: colWarn},
		})
		for _, pr := range problems {
			probLines = append(probLines, core.Text{
				Content: fmt.Sprintf("%s · %s", pr.PluginID, pr.Detail),
				Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary},
			})
		}
		children = append(children, core.View{
			TestID: "plugins-problems-banner",
			Style: core.Style{
				Padding:      core.Symmetric(12, 16),
				Gap:          4,
				Background:   core.RGBA(0xFFC14D, 0.08),
				BorderWidth:  1,
				BorderColor:  core.RGBA(0xFFC14D, 0.35),
				CornerRadius: 8,
			},
			Children: probLines,
		})
	}

	switch tab {
	case "catalog":
		children = append(children, pluginsCatalogSection(l, q))
	case "project":
		children = append(children, projectPluginsSection(l, q))
	default:
		children = append(children, installedPluginsSection(l, allPlugins, q))
	}

	return core.View{
		TestID:   "view-plugins",
		Style:    core.Style{Gap: 20},
		Children: children,
	}
}

func installedPluginsSection(l *Launcher, all []PluginRecord, q string) core.Node {
	expandedID := l.ExpandedPluginID()
	confirmID := l.ConfirmUninstallPluginID()

	rows := make([]core.Node, 0, len(all))
	for _, rec := range all {
		pl := rec
		name, desc := l.loc(pl.Name, pl.NameEN), l.loc(pl.Description, pl.DescriptionEN)
		if q != "" {
			hay := strings.ToLower(pl.ID + " " + pl.Name + " " + pl.NameEN + " " + pl.Description + " " + pl.DescriptionEN + " " + pl.Author)
			if !strings.Contains(hay, q) {
				continue
			}
		}

		srcLbl, srcBg, srcFg := pluginSourceBadge(l, pl.Source)
		titleRow := []core.Node{
			core.Text{Content: name, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
			core.Text{Content: pl.ID, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
		}
		if pl.Version != "" {
			titleRow = append(titleRow, core.Text{Content: "v" + strings.TrimPrefix(pl.Version, "v"), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colSecondary}})
		}
		titleRow = append(titleRow, badgePill(srcLbl, srcBg, srcFg, false))

		// Contribution badges
		metaPills := make([]core.Node, 0, 6)
		if len(pl.Views) > 0 {
			metaPills = append(metaPills, badgePill(fmt.Sprintf("%s %d", l.tr("视图", "Views"), len(pl.Views)), colField, colAccentText, false))
		}
		if len(pl.Commands) > 0 {
			metaPills = append(metaPills, badgePill(fmt.Sprintf("%s %d", l.tr("命令", "Commands"), len(pl.Commands)), colField, colBody, false))
		}
		if len(pl.ProjectActions) > 0 {
			metaPills = append(metaPills, badgePill(fmt.Sprintf("%s %d", l.tr("项目操作", "Actions"), len(pl.ProjectActions)), colField, colBody, false))
		}
		if len(pl.StatusItems) > 0 {
			metaPills = append(metaPills, badgePill(fmt.Sprintf("%s %d", l.tr("状态栏", "Status"), len(pl.StatusItems)), colField, colBody, false))
		}
		if len(pl.Templates) > 0 {
			metaPills = append(metaPills, badgePill(fmt.Sprintf("%s %d", l.tr("模板", "Templates"), len(pl.Templates)), colField, colLive, false))
		}
		for _, perm := range pl.Permissions {
			metaPills = append(metaPills, badgePill(string(perm), core.RGBA(0x8590A2, 0.12), colMuted, true))
		}

		// Right action controls
		actions := make([]core.Node, 0, 4)
		if pl.Enabled && len(pl.Views) > 0 {
			vid := pl.Views[0].ID
			actions = append(actions, secondaryBtn("plugin-open-view-"+pl.ID, l.tr("打开视图", "Open View"), nil, 30, func() {
				l.OpenPluginView(vid)
			}))
		}
		if len(pl.Settings) > 0 {
			cfgLbl := l.tr("配置", "Configure")
			if expandedID == pl.ID {
				cfgLbl = l.tr("收起配置", "Hide Settings")
			}
			actions = append(actions, secondaryBtn("plugin-settings-btn-"+pl.ID, cfgLbl, nil, 30, func() {
				l.TogglePluginSettingsDrawer(pl.ID)
			}))
		}
		if pl.Source != PluginSourceBuiltin {
			rmLbl := l.tr("卸载", "Uninstall")
			rmBg, rmFg, rmRim := colClear, colDangerText, core.RGBA(0xFF5C7A, 0.35)
			if confirmID == pl.ID {
				rmLbl = l.tr("确认卸载", "Confirm")
				rmBg, rmFg, rmRim = colDangerFill, colWhite, colDangerFill
			}
			actions = append(actions, studioBtn("plugin-uninstall-"+pl.ID, rmLbl, nil, rmBg, rmFg, rmRim, 30, 12, 12, 500, func() {
				l.RequestUninstallPlugin(pl.ID)
			}))
		}
		if pl.RequireConsent && !pl.ConsentApproved {
			actions = append(actions, studioBtn("plugin-consent-"+pl.ID, l.tr("授权并启用", "Approve & Enable"), nil, core.RGBA(0xFFC14D, 0.16), colWarn, core.RGBA(0xFFC14D, 0.55), 30, 12, 12, 600, func() {
				_ = l.ApprovePluginConsent(pl.ID)
			}))
		} else {
			pid := pl.ID
			isOn := pl.Enabled
			actions = append(actions, ui.Switch{
				TestID:  "plugin-toggle-" + pid,
				Checked: func() bool { return isOn },
				OnChange: func(v bool) {
					_ = l.SetPluginEnabled(pid, v)
				},
			})
		}

		bodyKids := []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8}, Children: titleRow},
			core.Text{Content: desc, Style: core.Style{FontSize: 13, LineHeight: 19, Color: colSecondary}},
		}
		if pl.LastError != "" {
			bodyKids = append(bodyKids, core.Text{Content: l.tr("错误：", "Error: ") + pl.LastError, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colDangerText}})
		}
		if len(metaPills) > 0 {
			bodyKids = append(bodyKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Padding: core.Edges{Top: 2}}, Children: metaPills})
		}

		rowChildren := []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(16, 20), Gap: 16},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:          core.Pt(40),
							Height:         core.Pt(40),
							CornerRadius:   8,
							Background:     core.RGBA(0x2563EB, 0.14),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FlexShrink:     core.Shrink(0),
						},
						Children: []core.Node{
							core.Icon{SVG: lucide.Puzzle(), Style: core.Style{Width: core.Pt(20), Height: core.Pt(20), Color: colAccentText}},
						},
					},
					core.View{
						Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 4},
						Children: bodyKids,
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)},
						Children: actions,
					},
				},
			},
		}

		// Inline typed settings drawer when expanded
		if expandedID == pl.ID && len(pl.Settings) > 0 {
			settingRows := make([]core.Node, 0, len(pl.Settings))
			for _, sf := range pl.Settings {
				field := sf
				curVal := pl.SettingValues[field.Key]
				var ctrl core.Node
				switch field.Type {
				case SettingBool:
					on := curVal == "true"
					ctrl = ui.Switch{
						TestID:  "plugin-set-" + pl.ID + "-" + field.Key,
						Checked: func() bool { return on },
						OnChange: func(v bool) {
							if v {
								_ = l.SetPluginSetting(pl.ID, field.Key, "true")
							} else {
								_ = l.SetPluginSetting(pl.ID, field.Key, "false")
							}
						},
					}
				case SettingSelect:
					chips := make([]core.Node, 0, len(field.Options))
					for _, opt := range field.Options {
						o := opt
						sel := curVal == o
						bg, fg, rim := colField, colSecondary, colFieldRim
						if sel {
							bg, fg, rim = core.RGBA(0x2563EB, 0.16), colWhite, colAccent
						}
						chips = append(chips, studioBtn("plugin-set-"+pl.ID+"-"+field.Key+"-"+o, o, nil, bg, fg, rim, 28, 10, 12, 500, func() {
							_ = l.SetPluginSetting(pl.ID, field.Key, o)
						}))
					}
					ctrl = core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: chips}
				default:
					ctrl = core.View{
						Style: core.Style{Width: core.Pt(220)},
						Children: []core.Node{
							textInputField("plugin-set-"+pl.ID+"-"+field.Key, func() string { return curVal }, field.Default, true, func(v string) {
								_ = l.SetPluginSetting(pl.ID, field.Key, v)
							}),
						},
					}
				}
				settingRows = append(settingRows, core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16},
					Children: []core.Node{
						core.View{
							Style: core.Style{Gap: 2},
							Children: []core.Node{
								core.Text{Content: l.loc(field.Label, field.LabelEN), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
								core.Text{Content: l.loc(field.Description, field.DescriptionEN), Style: core.Style{FontSize: 12, Color: colMuted}},
							},
						},
						ctrl,
					},
				})
			}
			rowChildren = append(rowChildren, core.View{
				TestID: "plugin-settings-panel-" + pl.ID,
				Style: core.Style{
					Padding:     core.Symmetric(14, 20),
					Gap:         12,
					Background:  colBg,
					Borders:     core.Edges{Top: 1},
					BorderColor: colCardBorder,
				},
				Children: settingRows,
			})
		}

		rows = append(rows, core.View{
			TestID: "plugin-row-" + pl.ID,
			Style: core.Style{
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: rowChildren,
		})
	}

	if len(rows) == 0 {
		return cardBox(core.Text{
			Content: l.tr("没有匹配的已安装插件。", "No matching installed plugins."),
			Style:   core.Style{Padding: core.All(24), FontSize: 13, Color: colMuted},
		})
	}
	return cardBox(rows...)
}

func pluginsCatalogSection(l *Launcher, q string) core.Node {
	catalog := l.CatalogPlugins()
	cards := make([]core.Node, 0, len(catalog))
	for _, cp := range catalog {
		item := cp
		if q != "" {
			hay := strings.ToLower(item.ID + " " + item.Name + " " + item.NameEN + " " + item.Description + " " + item.DescriptionEN + " " + item.Category + " " + item.CategoryEN)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		var actionBtn core.Node
		if item.Installed {
			actionBtn = badgePill(l.tr("已安装", "Installed"), core.RGBA(0x3DDC84, 0.14), colLive, false)
		} else {
			actionBtn = primaryBtn("plugin-catalog-install-"+item.ID, l.tr("安装并启用", "Install"), nil, 30, func() {
				_, _ = l.InstallCatalogPlugin(item.ID)
			})
		}
		perms := make([]core.Node, 0, len(item.Permissions))
		for _, perm := range item.Permissions {
			perms = append(perms, badgePill(string(perm), core.RGBA(0x8590A2, 0.12), colMuted, true))
		}
		cards = append(cards, core.View{
			TestID: "plugin-catalog-card-" + item.ID,
			Style: core.Style{
				Width:        core.Pt(330),
				Padding:      core.All(18),
				Gap:          10,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 8,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
					Children: []core.Node{
						core.Text{Content: l.loc(item.Name, item.NameEN), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
						badgePill(l.loc(item.Category, item.CategoryEN), colField, colAccentText, false),
					},
				},
				core.Text{Content: fmt.Sprintf("%s · v%s · %s", item.ID, item.Version, item.Author), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
				core.Text{Content: l.loc(item.Description, item.DescriptionEN), Style: core.Style{FlexGrow: 1, FontSize: 13, LineHeight: 19, Color: colSecondary}},
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: perms},
				core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Padding: core.Edges{Top: 4}},
					Children: []core.Node{actionBtn},
				},
			},
		})
	}
	if len(cards) == 0 {
		return cardBox(core.Text{
			Content: l.tr("没有匹配的推荐插件。", "No matching catalog plugins."),
			Style:   core.Style{Padding: core.All(24), FontSize: 13, Color: colMuted},
		})
	}
	return core.View{
		TestID:   "plugins-catalog-grid",
		Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16},
		Children: cards,
	}
}

func projectPluginsSection(l *Launcher, q string) core.Node {
	entries := l.ProjectPlugins()
	rows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:   core.Row,
				Padding:     core.Symmetric(10, 20),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("项目", "Project"), Style: core.Style{Width: core.Pt(180), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("插件名称", "Plugin"), Style: core.Style{Width: core.Pt(180), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("Go 模块", "Go Module"), Style: core.Style{FlexGrow: 1, FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("来源", "Source"), Style: core.Style{Width: core.Pt(120), FontSize: 12, Color: colMuted}},
			},
		},
	}
	count := 0
	for _, e := range entries {
		item := e
		if q != "" {
			hay := strings.ToLower(item.ProjectName + " " + item.Name + " " + item.Module)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		count++
		rows = append(rows, core.View{
			TestID: "proj-plugin-" + item.ProjectID + "-" + item.Name,
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(14, 20),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
			},
			Children: []core.Node{
				core.Text{Content: item.ProjectName, Style: core.Style{Width: core.Pt(180), FontSize: 14, FontWeight: 500, Color: colText}},
				core.Text{Content: item.Name, Style: core.Style{Width: core.Pt(180), FontFamily: monoFont, FontSize: 13, Color: colAccentText}},
				core.Text{Content: item.Module, Style: core.Style{FlexGrow: 1, FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
				core.View{
					Style: core.Style{Width: core.Pt(120), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						badgePill(item.Status, colField, colBody, true),
						ghostBtn("proj-plugin-open-"+item.ProjectID+"-"+item.Name, l.tr("打开", "Open"), colAccentText, 28, func() {
							l.OpenProjectDetail(item.ProjectID)
						}),
					},
				},
			},
		})
	}
	if count == 0 {
		rows = append(rows, core.Text{
			Content: l.tr("工作台项目尚未在 game.yaml 中声明项目插件，可用 `go tool game plugin add <module>` 添加。", "No project plugins declared yet. Add one with `go tool game plugin add <module>`."),
			Style:   core.Style{Padding: core.All(20), FontSize: 13, Color: colMuted},
		})
	}
	return cardBox(rows...)
}

func pluginSourceBadge(l *Launcher, src PluginSource) (string, core.Color, core.Color) {
	switch src {
	case PluginSourceBuiltin:
		return l.tr("内置", "Built-in"), core.RGBA(0x2563EB, 0.16), colAccentText
	case PluginSourceLocal:
		return l.tr("本地", "Local"), core.RGBA(0xFFC14D, 0.14), colWarn
	case PluginSourceCatalog:
		return l.tr("市场", "Catalog"), core.RGBA(0x3DDC84, 0.14), colLive
	default:
		return "Go", colField, colBody
	}
}

func pluginHostView(cx *core.Scope, l *Launcher) core.Node {
	pv, ok := l.ActivePluginView()
	if !ok {
		return pluginsView(l)
	}
	return core.View{
		TestID: "view-plugin-host",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					studioBtn("plugin-host-back", l.tr("插件", "Plugins"), lucide.ChevronLeft, colClear, colSecondary, colClear, 28, 6, 13, 500, func() {
						l.Navigate(ViewPlugins)
					}),
					core.Text{Content: "/", Style: core.Style{FontSize: 13, Color: colFaint}},
					core.Text{Content: l.loc(pv.Title, pv.TitleEN), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
					badgePill(pv.PluginID, colField, colMuted, true),
				},
			},
			pv.Render(cx, l),
		},
	}
}

// renderGitWorkbenchView renders the custom view contributed by the built-in git-workbench plugin.
func renderGitWorkbenchView(l *Launcher) core.Node {
	projs := l.Projects()
	remote := l.PluginSetting("git-workbench", "remote")
	if remote == "" {
		remote = "origin"
	}
	rows := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, Padding: core.Symmetric(10, 20), Borders: core.Edges{Bottom: 1}, BorderColor: colCardBorder},
			Children: []core.Node{
				core.Text{Content: l.tr("项目仓库", "Repository"), Style: core.Style{FlexGrow: 1, FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("分支", "Branch"), Style: core.Style{Width: core.Pt(140), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("远端", "Remote"), Style: core.Style{Width: core.Pt(120), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("状态", "Status"), Style: core.Style{Width: core.Pt(180), FontSize: 12, Color: colMuted}},
			},
		},
	}
	for _, p := range projs {
		proj := p
		st := l.ProjectGitStatus(proj.ID)
		branchTxt := "—"
		statusTxt := l.tr("非 Git 仓库", "Not a Git repo")
		dotCol := colIdleDot
		if st.Error != "" {
			statusTxt = st.Error
			dotCol = colDanger
		} else if st.IsRepo {
			branchTxt = st.Branch
			if st.DirtyCount == 0 {
				statusTxt = l.tr("工作区干净", "Clean")
				dotCol = colLive
			} else {
				statusTxt = fmt.Sprintf(l.tr("%d 处未提交改动", "%d uncommitted changes"), st.DirtyCount)
				dotCol = colWarn
			}
		}
		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(14, 20), Borders: core.Edges{Bottom: 1}, BorderColor: colRowBorder},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, Gap: 2},
					Children: []core.Node{
						core.Text{Content: proj.Name, Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
						core.Text{Content: proj.Path, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
					},
				},
				core.View{
					Style:    core.Style{Width: core.Pt(140), Direction: core.Row, AlignItems: core.AlignCenter},
					Children: []core.Node{badgePill(branchTxt, colField, colAccentText, true)},
				},
				core.Text{Content: remote, Style: core.Style{Width: core.Pt(120), FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
				core.View{
					Style: core.Style{Width: core.Pt(180), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								statusDot(dotCol, 6),
								core.Text{Content: statusTxt, Style: core.Style{FontSize: 12, Color: colBody}},
							},
						},
						ghostBtn("git-view-open-"+proj.ID, l.tr("详情", "Open"), colAccentText, 28, func() {
							l.OpenProjectDetail(proj.ID)
						}),
					},
				},
			},
		})
	}
	if len(projs) == 0 {
		rows = append(rows, core.View{
			Style: core.Style{Padding: core.Symmetric(18, 20)},
			Children: []core.Node{
				core.Text{Content: l.tr("工作台暂无项目仓库。", "No repositories in workspace yet."), Style: core.Style{FontSize: 13, Color: colMuted}},
			},
		})
	}

	return core.View{
		TestID: "plugin-view-git-workbench",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{Content: l.tr("Git 工作流总览", "Git Workbench Overview"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
							core.Text{Content: l.tr("实时读取各项目目录的 Git 分支与工作区状态", "Live Git branch and working-tree status across workspace projects"), Style: core.Style{FontSize: 13, Color: colMuted}},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							secondaryBtn("git-workbench-refresh-btn", l.tr("刷新状态", "Refresh"), nil, 34, func() {
								l.RefreshGitStatuses()
							}),
							primaryBtn("git-workbench-fetch-btn", l.tr("全部 Fetch", "Fetch All"), lucide.RefreshCw, 34, func() {
								l.RunGitFetchAll(remote)
							}),
						},
					},
				},
			},
			cardBox(rows...),
		},
	}
}

func installPluginModal(l *Launcher) core.Node {
	_, dir, insp, errMsg := l.InstallPluginModalState()
	body := []core.Node{
		core.View{
			Style: core.Style{Gap: 8},
			Children: []core.Node{
				core.Text{Content: l.tr("本地插件目录（包含 launcher-plugin.yaml 或 plugin.yaml）", "Local plugin directory (containing launcher-plugin.yaml or plugin.yaml)"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								textInputField("install-plugin-path", func() string { return dir }, "~/sdk/nsgo/plugins/my-plugin", true, func(v string) {
									l.SetInstallPluginPath(v)
								}),
							},
						},
						secondaryBtn("install-plugin-browse-btn", l.tr("浏览", "Browse"), nil, 36, func() {
							l.PickInstallPluginPath()
						}),
					},
				},
			},
		},
	}
	if insp != nil {
		body = append(body, core.View{
			TestID: "install-plugin-preview",
			Style: core.Style{
				Padding:      core.All(14),
				Gap:          6,
				Background:   colBg,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 6,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.Text{Content: l.loc(insp.Name, insp.NameEN), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
						badgePill(insp.ID, colField, colAccentText, true),
						badgePill(insp.Kind, core.RGBA(0x3DDC84, 0.14), colLive, true),
					},
				},
				core.Text{Content: l.loc(insp.Description, insp.DescriptionEN), Style: core.Style{FontSize: 12, Color: colSecondary}},
			},
		})
	}
	if errMsg != "" {
		body = append(body, core.Text{
			TestID:  "install-plugin-error",
			Content: errMsg,
			Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colDangerText},
		})
	}

	return core.View{
		TestID: "modal-install-plugin",
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			ZIndex:         40,
			Background:     colScrim,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(560),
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
							Padding:        core.Symmetric(16, 22),
							Borders:        core.Edges{Bottom: 1},
							BorderColor:    colCardBorder,
						},
						Children: []core.Node{
							core.Text{Content: l.tr("安装本地插件", "Install Local Plugin"), Style: core.Style{FontSize: 17, FontWeight: 600, Color: colText}},
							ui.Button{
								TestID:   "install-plugin-close",
								Icon:     lucide.X,
								Label:    l.tr("关闭", "Close"),
								Variant:  ui.ButtonGhost,
								Tint:     func() core.Color { return colBody },
								Side:     32,
								IconSize: 16,
								OnPress:  func() { l.CloseInstallPlugin() },
							},
						},
					},
					core.View{
						Style:    core.Style{Padding: core.Symmetric(18, 22), Gap: 14},
						Children: body,
					},
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyEnd,
							Gap:            10,
							Padding:        core.Symmetric(14, 22),
							Borders:        core.Edges{Top: 1},
							BorderColor:    colCardBorder,
						},
						Children: []core.Node{
							secondaryBtn("install-plugin-cancel", l.tr("取消", "Cancel"), nil, 34, func() { l.CloseInstallPlugin() }),
							primaryBtn("install-plugin-submit", l.tr("安装插件", "Install Plugin"), nil, 34, func() { l.SubmitInstallLocalPlugin() }),
						},
					},
				},
			},
		},
	}
}
