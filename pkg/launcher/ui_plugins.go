package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func pluginsView(l *Launcher) core.Node {
	isAppMode := l.Mode() == ModeApp
	tab := l.PluginsTab()
	if isAppMode && (tab == "marketplace" || tab == "project") {
		tab = "installed"
	}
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
	var tabSpecs [][2]string
	if isAppMode {
		tabSpecs = [][2]string{
			{"installed", l.tr("已安装", "Installed")},
			{"catalog", l.tr("官方扩展", "Official Extensions")},
		}
	} else {
		tabSpecs = [][2]string{
			{"installed", l.tr("已安装", "Installed")},
			{"marketplace", l.tr("插件市场", "Marketplace")},
			{"catalog", l.tr("官方扩展", "Official Extensions")},
			{"project", l.tr("项目插件与资产包", "Project Plugins & Packs")},
		}
	}
	tabNodes := make([]core.Node, 0, len(tabSpecs))
	for _, ts := range tabSpecs {
		id, lbl := ts[0], ts[1]
		on := tab == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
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
							l.OpenPluginsDir()
						}),
						secondaryBtn("plugins-new-btn", l.tr("新建插件", "New Plugin"), lucide.Code, 32, func() {
							l.OpenNewPluginModal()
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
	case "marketplace":
		children = append(children, marketplaceSection(l, q))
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
			actions = append(actions, studioBtn("plugin-uninstall-"+pl.ID, l.tr("卸载", "Uninstall"), nil, colClear, colDangerText, core.RGBA(0xFF5C7A, 0.35), 30, 12, 12, 500, func() {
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
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Padding:    core.Symmetric(16, 20),
					Gap:        16,
					Transition: trRow,
					Hover:      rowHoverStyle(),
				},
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
							bg, fg, rim = core.RGBA(0x2563EB, 0.16), colActiveText, colAccent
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
				MinWidth:     core.Pt(0),
				Padding:      core.All(18),
				Gap:          10,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 8,
				Transform:    core.Transform{TranslateY: 0},
				Transition:   trCard,
				Hover:        cardHoverStyle(2),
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
		Style:    core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(320px, 1fr))", Gap: 16},
		Children: cards,
	}
}

func projectPluginsSection(l *Launcher, q string) core.Node {
	entries := l.ProjectPlugins()
	packs := l.ProjectPacks()

	pluginRows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:   core.Row,
				Padding:     core.Symmetric(10, 20),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("项目", "Project"), Style: core.Style{Width: core.Pt(160), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("Go 插件", "Go Plugin"), Style: core.Style{Width: core.Pt(160), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("Go 模块", "Go Module"), Style: core.Style{FlexGrow: 1, FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("操作", "Actions"), Style: core.Style{Width: core.Pt(180), FontSize: 12, Color: colMuted, TextAlign: core.TextAlignRight}},
			},
		},
	}
	pCount := 0
	for _, e := range entries {
		item := e
		if q != "" {
			hay := strings.ToLower(item.ProjectName + " " + item.Name + " " + item.Module)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		pCount++
		pluginRows = append(pluginRows, core.View{
			TestID: "proj-plugin-" + item.ProjectID + "-" + item.Name,
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(14, 20),
				Gap:         12,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
			},
			Children: []core.Node{
				core.Text{Content: item.ProjectName, Style: core.Style{Width: core.Pt(160), FlexShrink: core.Shrink(0), FontSize: 14, FontWeight: 500, Color: colText, TextOverflow: core.EllipsizeTail}},
				core.Text{Content: item.Name, Style: core.Style{Width: core.Pt(160), FlexShrink: core.Shrink(0), FontFamily: monoFont, FontSize: 13, Color: colAccentText, TextOverflow: core.EllipsizeTail}},
				core.Text{Content: item.Module, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 12, Color: colSecondary, TextOverflow: core.EllipsizeTail}},
				core.View{
					Style: core.Style{Width: core.Pt(180), FlexShrink: core.Shrink(0), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						ghostBtn("proj-plugin-sync-"+item.ProjectID+"-"+item.Name, l.tr("同步", "Sync"), colBody, 28, func() {
							l.SyncProjectPlugins(item.ProjectID)
						}),
						ghostBtn("proj-plugin-rm-"+item.ProjectID+"-"+item.Name, l.tr("移除", "Remove"), colDangerText, 28, func() {
							_ = l.RemoveProjectGoPlugin(item.ProjectID, item.Name)
						}),
						ghostBtn("proj-plugin-open-"+item.ProjectID+"-"+item.Name, l.tr("详情", "Open"), colAccentText, 28, func() {
							l.OpenProjectDetail(item.ProjectID)
						}),
					},
				},
			},
		})
	}
	if pCount == 0 {
		pluginRows = append(pluginRows, core.Text{
			Content: l.tr("工作台项目尚未在 game.yaml 中声明 Go 插件，可从「插件市场」安装或用 `game plugin add` 添加。", "No Go plugins declared in game.yaml yet. Install one from Marketplace or run `game plugin add`."),
			Style:   core.Style{Padding: core.All(20), FontSize: 13, Color: colMuted},
		})
	}

	packRows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:   core.Row,
				Padding:     core.Symmetric(10, 20),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("项目", "Project"), Style: core.Style{Width: core.Pt(160), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("已安装资产 / 扩展包", "Installed Pack"), Style: core.Style{Width: core.Pt(180), FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("安装目录与版本", "Directory & Version"), Style: core.Style{FlexGrow: 1, FontSize: 12, Color: colMuted}},
				core.Text{Content: l.tr("操作", "Actions"), Style: core.Style{Width: core.Pt(140), FontSize: 12, Color: colMuted, TextAlign: core.TextAlignRight}},
			},
		},
	}
	pkCount := 0
	for _, pk := range packs {
		item := pk
		if q != "" {
			hay := strings.ToLower(item.ProjectName + " " + item.Name + " " + item.Kind + " " + item.Dir)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		pkCount++
		packRows = append(packRows, core.View{
			TestID: "proj-pack-" + item.ProjectID + "-" + item.Name,
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(14, 20),
				Gap:         12,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colRowBorder,
			},
			Children: []core.Node{
				core.Text{Content: item.ProjectName, Style: core.Style{Width: core.Pt(160), FlexShrink: core.Shrink(0), FontSize: 14, FontWeight: 500, Color: colText, TextOverflow: core.EllipsizeTail}},
				core.View{
					Style: core.Style{Width: core.Pt(180), FlexShrink: core.Shrink(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.Text{Content: item.Name, Style: core.Style{FontFamily: monoFont, FontSize: 13, Color: colText, TextOverflow: core.EllipsizeTail}},
						badgePill(item.Kind, colField, colLive, true),
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{Content: item.Dir, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary, TextOverflow: core.EllipsizeTail}},
						core.Text{Content: "v" + strings.TrimPrefix(item.Version, "v"), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
					},
				},
				core.View{
					Style: core.Style{Width: core.Pt(140), FlexShrink: core.Shrink(0), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						ghostBtn("proj-pack-rm-"+item.ProjectID+"-"+item.Name, l.tr("卸载", "Remove"), colDangerText, 28, func() {
							_ = l.RemoveProjectPack(item.ProjectID, item.Name)
						}),
						ghostBtn("proj-pack-open-"+item.ProjectID+"-"+item.Name, l.tr("详情", "Open"), colAccentText, 28, func() {
							l.OpenProjectDetail(item.ProjectID)
						}),
					},
				},
			},
		})
	}
	if pkCount == 0 {
		packRows = append(packRows, core.Text{
			Content: l.tr("工作台项目尚未安装市场资产包或编辑器扩展包。", "No marketplace asset or editor packs installed in workspace projects yet."),
			Style:   core.Style{Padding: core.All(20), FontSize: 13, Color: colMuted},
		})
	}

	return core.View{
		Style: core.Style{Gap: 18},
		Children: []core.Node{
			cardBox(pluginRows...),
			cardBox(packRows...),
		},
	}
}

func marketplaceSection(l *Launcher, q string) core.Node {
	ms := l.Marketplace()
	allProjects := l.Projects()
	var gameProjects []Project
	for _, p := range allProjects {
		if p.Kind.Effective() == ProjectKindGame {
			gameProjects = append(gameProjects, p)
		}
	}

	// Target project selector
	var targetControl core.Node
	if len(gameProjects) > 0 {
		opts := make([]ui.Option[string], 0, len(gameProjects))
		for _, gp := range gameProjects {
			opts = append(opts, ui.Option[string]{Value: gp.ID, Label: gp.Name})
		}
		targetControl = core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.Text{Content: l.tr("安装目标：", "Target:"), Style: core.Style{FontSize: 12, Color: colMuted}},
				ui.Select[string]{
					TestID:   "market-target-select",
					Value:    func() string { return ms.TargetProjectID },
					Options:  opts,
					OnChange: func(v string) { l.SetMarketplaceTargetProject(v) },
					Style:    core.Style{Width: core.Pt(190), Height: core.Pt(32), Background: colField, BorderColor: colFieldRim, CornerRadius: 6},
				},
			},
		}
	} else {
		targetControl = core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.Text{Content: l.tr("暂无游戏项目", "No game project"), Style: core.Style{FontSize: 12, Color: colWarn}},
				outlineBtn("market-create-proj", l.tr("新建项目", "New Project"), colAccentText, core.RGBA(0x2563EB, 0.55), 30, func() {
					l.OpenNewProject("starter")
				}),
			},
		}
	}

	// Kind filter pills
	kindSpecs := [][2]string{
		{"all", l.tr("全部", "All")},
		{string(MarketKindPlugin), l.tr("Go 插件", "Go Plugins")},
		{string(MarketKindAsset), l.tr("资产包", "Assets")},
		{string(MarketKindEditor), l.tr("编辑器包", "Editor Packs")},
		{string(MarketKindTemplate), l.tr("模板包", "Templates")},
	}
	kindNodes := make([]core.Node, 0, len(kindSpecs))
	for _, ks := range kindSpecs {
		id, lbl := ks[0], ks[1]
		on := ms.KindFilter == id
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
		}
		kindNodes = append(kindNodes, studioBtn("market-kind-"+id, lbl, nil, bg, fg, colClear, 28, 10, 12, 500, func() {
			l.SetMarketplaceKindFilter(id)
		}))
	}

	refreshLbl := l.tr("刷新索引", "Refresh")
	if ms.Loading {
		refreshLbl = l.tr("拉取中...", "Loading...")
	}
	srcLbl := fmt.Sprintf("%s (%d)", l.tr("索引源", "Sources"), len(ms.Sources))

	sectionKids := []core.Node{
		// Marketplace toolbar: target project + kind filter + sources/refresh actions
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 12},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 12},
					Children: []core.Node{
						targetControl,
						core.View{
							Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
							Children: kindNodes,
						},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						outlineBtn("market-sources-toggle", srcLbl, colBody, colFieldRim, 32, func() {
							l.ToggleMarketplaceSources()
						}),
						secondaryBtn("market-refresh-btn", refreshLbl, lucide.RefreshCw, 32, func() {
							l.RefreshMarketplace()
						}),
					},
				},
			},
		},
	}

	// Collapsible index sources manager drawer
	if ms.SourcesOpen {
		srcRows := make([]core.Node, 0, len(ms.Sources)+2)
		for i, s := range ms.Sources {
			src := s
			dot := colLive
			statTxt := fmt.Sprintf("%d %s · %d %s", src.PackCount, l.tr("资产包", "packs"), src.PluginCount, l.tr("Go 插件", "plugins"))
			statCol := colSecondary
			if src.Error != "" {
				dot = colDanger
				statTxt = src.Error
				statCol = colDangerText
			}
			rowKids := []core.Node{
				statusDot(dot, 7),
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								core.Text{Content: src.Label, Style: core.Style{FontSize: 13, FontWeight: 500, Color: colText}},
								core.Text{Content: src.Location, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextOverflow: core.EllipsizeTail}},
							},
						},
						core.Text{Content: statTxt, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: statCol, TextOverflow: core.EllipsizeTail}},
					},
				},
			}
			if src.Custom {
				rawKey := src.ConfigKey
				if rawKey == "" {
					rawKey = src.Location
				}
				rowKids = append(rowKids, ghostBtn(fmt.Sprintf("market-src-rm-%d", i), l.tr("移除", "Remove"), colDangerText, 28, func() {
					l.RemoveMarketplaceSource(rawKey)
				}))
			}
			srcRows = append(srcRows, core.View{
				TestID: fmt.Sprintf("market-src-%d", i),
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         10,
					Padding:     core.Symmetric(10, 14),
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colRowBorder,
				},
				Children: rowKids,
			})
		}
		// Inline add custom source row
		srcRows = append(srcRows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(12, 14)},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						textInputField("market-src-input", func() string { return l.Marketplace().SourceDraft }, l.tr("添加自定义 library index.yaml（https://... 或本地目录）", "Add custom library index.yaml (https://... or local folder)"), true, func(v string) {
							l.SetMarketplaceSourceDraft(v)
						}),
					},
				},
				secondaryBtn("market-src-browse", l.tr("浏览", "Browse"), nil, 36, func() {
					l.PickMarketplaceSourceFolder()
				}),
				primaryBtn("market-src-add", l.tr("添加源", "Add Source"), nil, 36, func() {
					_ = l.AddMarketplaceSource(l.Marketplace().SourceDraft)
				}),
			},
		})
		sectionKids = append(sectionKids, core.View{
			TestID:   "market-sources-panel",
			Children: []core.Node{cardBox(srcRows...)},
		})
	}

	// Filter marketplace items by kind + query
	cards := make([]core.Node, 0, len(ms.Items))
	for _, it := range ms.Items {
		item := it
		if ms.KindFilter != "all" && string(item.Kind) != ms.KindFilter {
			continue
		}
		if q != "" {
			hay := strings.ToLower(item.Name + " " + item.Description + " " + item.Module + " " + strings.Join(item.Tags, " ") + " " + strings.Join(item.Authors, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}

		kindLbl, kindBg, kindFg := marketplaceKindBadge(l, item.Kind)
		reviewLbl, reviewBg, reviewFg := marketplaceReviewBadge(l, item.Review)

		badges := []core.Node{
			badgePill(kindLbl, kindBg, kindFg, false),
			badgePill(reviewLbl, reviewBg, reviewFg, false),
		}
		if item.Signed {
			badges = append(badges, badgePill(l.tr("已签名", "Signed"), core.RGBA(0x3DDC84, 0.14), colLive, false))
		}

		var metaLines []core.Node
		if item.Kind == MarketKindPlugin {
			modLine := item.Module
			if item.Engine != "" {
				modLine += " · engine " + item.Engine
			}
			metaLines = append(metaLines, core.Text{Content: modLine, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colAccentText, TextOverflow: core.EllipsizeTail}})
		}
		subParts := []string{"v" + strings.TrimPrefix(item.Version, "v")}
		if item.License != "" {
			subParts = append(subParts, item.License)
		}
		if len(item.Authors) > 0 {
			subParts = append(subParts, strings.Join(item.Authors, ", "))
		}
		if item.SHA256 != "" {
			subParts = append(subParts, "sha256:"+shortDigestStr(item.SHA256))
		}
		metaLines = append(metaLines, core.Text{Content: strings.Join(subParts, " · "), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, TextOverflow: core.EllipsizeTail}})

		var tagPills []core.Node
		for idx, tag := range item.Tags {
			if idx >= 4 {
				break
			}
			tagPills = append(tagPills, badgePill(tag, core.RGBA(0x8590A2, 0.12), colMuted, true))
		}

		// Determine install/update/installed state against target project
		busy := ms.BusyItemID == item.ID
		var installedVer string
		isInstalled := false
		if item.Kind == MarketKindPlugin {
			_, isInstalled = ms.InstalledPlugins[item.Name]
		} else {
			installedVer, isInstalled = ms.InstalledPacks[item.Name]
		}

		var footerActs []core.Node
		if item.Homepage != "" {
			hp := item.Homepage
			footerActs = append(footerActs, ghostBtn("market-home-"+item.Name, l.tr("主页", "Homepage"), colSecondary, 30, func() {
				l.OpenURL(hp)
			}))
		}
		switch {
		case busy:
			footerActs = append(footerActs, secondaryBtn("market-busy-"+item.Name, l.tr("处理中...", "Working..."), nil, 30, nil))
		case isInstalled && (item.Kind == MarketKindPlugin || installedVer == item.Version):
			footerActs = append(footerActs,
				badgePill(l.tr("已安装", "Installed"), core.RGBA(0x3DDC84, 0.14), colLive, false),
				ghostBtn("market-rm-"+item.Name, l.tr("卸载", "Remove"), colDangerText, 30, func() {
					if item.Kind == MarketKindPlugin {
						_ = l.RemoveProjectGoPlugin(ms.TargetProjectID, item.Name)
					} else {
						_ = l.RemoveProjectPack(ms.TargetProjectID, item.Name)
					}
				}),
			)
		case isInstalled && installedVer != item.Version:
			footerActs = append(footerActs, primaryBtn("market-update-"+item.Name, l.tr("更新 v", "Update v")+strings.TrimPrefix(item.Version, "v"), nil, 30, func() {
				_ = l.InstallMarketplaceItem(item, ms.TargetProjectID)
			}))
		default:
			footerActs = append(footerActs, primaryBtn("market-install-"+item.Name, l.tr("安装到项目", "Install"), nil, 30, func() {
				_ = l.InstallMarketplaceItem(item, ms.TargetProjectID)
			}))
		}

		cardKids := []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{Content: item.Name, Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextOverflow: core.EllipsizeTail}},
					core.View{Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.Shrink(0)}, Children: badges},
				},
			},
		}
		cardKids = append(cardKids, metaLines...)
		cardKids = append(cardKids, core.Text{Content: item.Description, Style: core.Style{FlexGrow: 1, FontSize: 13, LineHeight: 19, Color: colSecondary}})
		if len(tagPills) > 0 {
			cardKids = append(cardKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: tagPills})
		}
		cardKids = append(cardKids, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Top: 6}, Gap: 8},
			Children: []core.Node{
				core.Text{Content: item.SourceLabel, Style: core.Style{FontSize: 11, Color: colFaint, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextOverflow: core.EllipsizeTail}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)}, Children: footerActs},
			},
		})

		cards = append(cards, core.View{
			TestID: "market-card-" + item.Name,
			Style: core.Style{
				MinWidth:     core.Pt(0),
				Padding:      core.All(18),
				Gap:          8,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 8,
				Transform:    core.Transform{TranslateY: 0},
				Transition:   trCard,
				Hover:        cardHoverStyle(2),
			},
			Children: cardKids,
		})
	}

	if ms.Loading && len(cards) == 0 {
		sectionKids = append(sectionKids, cardBox(core.Text{
			Content: l.tr("正在读取 library index.yaml 索引源...", "Loading library index.yaml sources..."),
			Style:   core.Style{Padding: core.All(24), FontSize: 13, Color: colSecondary},
		}))
	} else if len(cards) == 0 {
		emptyMsg := l.tr("当前筛选条件下没有匹配的插件或资产包。", "No matching plugins or packs in configured library indexes.")
		if len(ms.Items) == 0 {
			emptyMsg = l.tr("暂未读取到市场条目，可点击「索引源」检查网络状态或添加本地/自定义 library index.yaml。", "No marketplace entries loaded yet. Open Sources to inspect connectivity or add a custom library index.yaml.")
		}
		sectionKids = append(sectionKids, cardBox(core.Text{
			TestID:  "market-empty",
			Content: emptyMsg,
			Style:   core.Style{Padding: core.All(24), FontSize: 13, Color: colMuted},
		}))
	} else {
		sectionKids = append(sectionKids, core.View{
			TestID:   "market-items-grid",
			Style:    core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(auto-fill, minmax(320px, 1fr))", Gap: 16},
			Children: cards,
		})
	}

	return core.View{
		TestID:   "view-plugins-marketplace",
		Style:    core.Style{Gap: 16},
		Children: sectionKids,
	}
}

func marketplaceKindBadge(l *Launcher, kind MarketplaceItemKind) (string, core.Color, core.Color) {
	switch kind {
	case MarketKindPlugin:
		return l.tr("Go 插件", "Go Plugin"), core.RGBA(0x2563EB, 0.16), colAccentText
	case MarketKindEditor:
		return l.tr("编辑器包", "Editor"), core.RGBA(0xFFC14D, 0.14), colWarn
	case MarketKindTemplate:
		return l.tr("模板包", "Template"), core.RGBA(0x3DDC84, 0.14), colLive
	default:
		return l.tr("资产包", "Asset"), colField, colBody
	}
}

func marketplaceReviewBadge(l *Launcher, review string) (string, core.Color, core.Color) {
	switch review {
	case "official":
		return l.tr("官方", "Official"), core.RGBA(0x2563EB, 0.16), colAccentText
	case "reviewed":
		return l.tr("已审核", "Reviewed"), core.RGBA(0x3DDC84, 0.14), colLive
	default:
		return l.tr("社区", "Community"), colField, colMuted
	}
}

func shortDigestStr(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func newPluginModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
	st := l.NewPluginModal()
	kindSpecs := [][2]string{
		{"launcher", l.tr("启动器插件 (YAML)", "Launcher (YAML)")},
		{"both", l.tr("完整 Go 插件", "Go (Both)")},
		{"runtime", l.tr("运行时 Go", "Runtime")},
		{"editor", l.tr("编辑器 Go", "Editor")},
		{"mod", l.tr("脚本 Mod", "Script Mod")},
	}
	kindBtns := make([]core.Node, 0, len(kindSpecs))
	for _, ks := range kindSpecs {
		id, lbl := ks[0], ks[1]
		on := st.Kind == id
		bg, fg, rim := colField, colSecondary, colFieldRim
		if on {
			bg, fg, rim = core.RGBA(0x2563EB, 0.16), colActiveText, colAccent
		}
		kindBtns = append(kindBtns, studioBtn("new-plugin-kind-"+id, lbl, nil, bg, fg, rim, 30, 10, 12, 500, func() {
			l.SetNewPluginKind(id)
		}))
	}

	body := []core.Node{
		core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("插件类型", "Plugin Kind"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: kindBtns},
			},
		},
		core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("插件 ID", "Plugin ID"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				textInputField("new-plugin-name", func() string { return l.NewPluginModal().Name }, "my-plugin", true, func(v string) {
					l.SetNewPluginName(v)
				}),
			},
		},
	}
	if st.Kind != "launcher" {
		body = append(body, core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				core.Text{Content: l.tr("Go 模块路径（可选）", "Go Module Path (optional)"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
				textInputField("new-plugin-module", func() string { return l.NewPluginModal().Module }, "github.com/you/my-plugin", true, func(v string) {
					l.SetNewPluginModule(v)
				}),
			},
		})
	}
	body = append(body, core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.Text{Content: l.tr("保存目录", "Output Directory"), Style: core.Style{FontSize: 13, FontWeight: 500, Color: colBody}},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							textInputField("new-plugin-dir", func() string { return l.NewPluginModal().Dir }, "~/sdk/nsgo/plugins", true, func(v string) {
								l.SetNewPluginDir(v)
							}),
						},
					},
					secondaryBtn("new-plugin-browse", l.tr("浏览", "Browse"), nil, 36, func() {
						l.PickNewPluginDir()
					}),
				},
			},
		},
	})
	if st.Error != "" {
		body = append(body, core.Text{
			TestID:  "new-plugin-error",
			Content: st.Error,
			Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colDangerText},
		})
	}

	submitLbl := l.tr("创建插件", "Create Plugin")
	if st.Busy {
		submitLbl = l.tr("创建中...", "Creating...")
	}

	return modalBackdrop("modal-new-plugin", 90, dlgAnim, core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			MaxWidth:     core.Pt(580),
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
					core.Text{Content: l.tr("新建插件脚手架", "New Plugin Scaffold"), Style: core.Style{FontSize: 17, FontWeight: 600, Color: colText}},
					ui.Button{
						TestID:   "new-plugin-close",
						Icon:     lucide.X,
						Label:    l.tr("关闭", "Close"),
						Variant:  ui.ButtonGhost,
						Tint:     func() core.Color { return colBody },
						Side:     32,
						IconSize: 16,
						OnPress:  func() { l.CloseNewPluginModal() },
					},
				},
			},
			core.View{Style: core.Style{Padding: core.Symmetric(18, 22), Gap: 14}, Children: body},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyEnd,
					Gap:            10,
					Padding:        core.Symmetric(14, 22),
					Background:     colSidebar,
					Borders:        core.Edges{Top: 1},
					BorderColor:    colCardBorder,
				},
				Children: []core.Node{
					secondaryBtn("new-plugin-cancel", l.tr("取消", "Cancel"), nil, 34, func() { l.CloseNewPluginModal() }),
					primaryBtn("new-plugin-submit", submitLbl, nil, 34, func() { _ = l.SubmitNewPlugin() }),
				},
			},
		},
	})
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

func installPluginModal(l *Launcher, dlgAnim *core.AnimatedStyle) core.Node {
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
			Width:          core.Pct(100),
			Height:         core.Pct(100),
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
					Animated:     dlgAnim,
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
