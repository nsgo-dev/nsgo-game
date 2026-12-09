package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func componentsView(l *Launcher) core.Node {
	cs := l.Components()
	lang := l.Language()
	zh := lang != LanguageEN

	// Header: Title + Count badge + Target Project selector + Diff / Refresh
	titleKids := []core.Node{
		core.Text{Content: l.tr("组件", "Components"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
	}
	if cs.AllCount > 0 {
		titleKids = append(titleKids, badgePill(fmt.Sprintf(l.tr("%d 个组件", "%d items"), cs.AllCount), colField, colSecondary, false))
	}
	if cs.AsOf != "" {
		titleKids = append(titleKids, core.Text{
			Content: fmt.Sprintf("nsgo add · awesomensgo.dev · %s", cs.AsOf),
			Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted},
		})
	} else {
		titleKids = append(titleKids, core.Text{
			Content: "go tool nsgo add",
			Style:   core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted},
		})
	}

	var rightActions []core.Node
	if len(cs.TargetProjects) > 0 {
		opts := make([]ui.Option[string], 0, len(cs.TargetProjects))
		for _, p := range cs.TargetProjects {
			lbl := p.Name
			if p.Kind.Effective() == ProjectKindGame {
				lbl += " · Game"
			}
			opts = append(opts, ui.Option[string]{Value: p.ID, Label: lbl})
		}
		rightActions = append(rightActions,
			core.Text{
				Content: l.tr("目标项目", "Target"),
				Style:   core.Style{FontSize: 12, Color: colMuted, FlexShrink: core.Shrink(0)},
			},
			ui.Select[string]{
				TestID:   "components-target-project",
				Value:    func() string { return l.Components().TargetProjectID },
				Options:  opts,
				OnChange: func(v string) { l.SetComponentTargetProject(v) },
				Style: core.Style{
					Width:        core.Pt(188),
					Height:       core.Pt(32),
					Background:   colSurface,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 7,
					Color:        colText,
					FontSize:     12,
					FlexShrink:   core.Shrink(0),
				},
			},
		)
		diffLbl := l.tr("检查差异", "Diff")
		if cs.BusyID == "_diff_all" {
			diffLbl = l.tr("检查中…", "Diffing…")
		}
		rightActions = append(rightActions, studioBtn("components-diff-btn", diffLbl, lucide.Diff, colSurface, colBody, colCardBorder, 32, 10, 12, 500, func() {
			l.DiffProjectComponents("")
		}))
	}

	refreshLbl := l.tr("刷新", "Refresh")
	if cs.Loading {
		refreshLbl = l.tr("同步中…", "Syncing…")
	}
	rightActions = append(rightActions, outlineBtn("components-refresh-btn", refreshLbl, colBody, colFieldRim, 32, func() {
		l.RefreshComponents(true)
		l.RefreshTargetProjectComponents()
	}))

	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 12},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 10}, Children: titleKids},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)}, Children: rightActions},
		},
	}

	// Filter bar: Search + Surface segmented control
	surfaceSpecs := [][2]string{
		{"all", l.tr("全部", "All")},
		{"go", "Go"},
		{"tsx", "TSX"},
	}
	surfaceBtns := make([]core.Node, 0, len(surfaceSpecs))
	for _, ss := range surfaceSpecs {
		s, lbl := ss[0], ss[1]
		bg, fg := colClear, colSecondary
		if cs.Surface == s {
			bg, fg = colTabActive, colActiveText
		}
		surfaceBtns = append(surfaceBtns, studioBtn("components-surface-"+s, lbl, nil, bg, fg, colClear, 28, 10, 12, 500, func() {
			l.SetComponentSurface(s)
		}))
	}

	filterRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					textInputField(
						"components-search-input",
						func() string { return l.Components().Query },
						l.tr("搜索 NSGo 组件、UI 主题、图标库或包路径…", "Search NSGo components, UI kits, icon packs, or packages…"),
						false,
						func(v string) { l.SetComponentQuery(v) },
					),
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 7, FlexShrink: core.Shrink(0)},
				Children: surfaceBtns,
			},
		},
	}

	// Category filter chips
	totalInSurface := cs.KindCounts[string(ComponentKindCopyable)] +
		cs.KindCounts[string(ComponentKindUI)] +
		cs.KindCounts[string(ComponentKindModule)]

	kindSpecs := []struct {
		key   string
		label string
		count int
	}{
		{"all", l.tr("全部", "All"), totalInSurface},
		{string(ComponentKindCopyable), l.tr("可复制组件 · nsgo add", "Copyable · nsgo add"), cs.KindCounts[string(ComponentKindCopyable)]},
		{string(ComponentKindUI), l.tr("UI & 图标库", "UI & Icon Kits"), cs.KindCounts[string(ComponentKindUI)]},
		{string(ComponentKindModule), l.tr("核心与生态模块", "Core & Ecosystem"), cs.KindCounts[string(ComponentKindModule)]},
	}
	chipNodes := make([]core.Node, 0, len(kindSpecs))
	for _, ks := range kindSpecs {
		k := ks.key
		active := cs.Kind == k
		bg, fg, rim := colSurface, colSecondary, colCardBorder
		if active {
			bg, fg, rim = colTabActive, colActiveText, core.RGBA(0x2563EB, 0.40)
		}
		lbl := ks.label
		if ks.count > 0 {
			lbl = fmt.Sprintf("%s %d", lbl, ks.count)
		}
		chipNodes = append(chipNodes, studioBtn("components-kind-"+k, lbl, nil, bg, fg, rim, 28, 10, 12, 500, func() {
			l.SetComponentKind(k)
		}))
	}
	chipBar := core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6},
		Children: chipNodes,
	}

	// Body grid
	var body core.Node
	switch {
	case len(cs.Items) == 0:
		body = core.View{
			TestID: "components-empty",
			Style: core.Style{
				Width:          core.Pct(100),
				Padding:        core.Symmetric(40, 24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            8,
				Background:     colSurface,
				BorderWidth:    1,
				BorderColor:    colCardBorder,
				CornerRadius:   10,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("没有匹配的 NSGo 组件", "No matching NSGo components"), Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
				outlineBtn("components-reset-btn", l.tr("重置筛选", "Reset Filters"), colBody, colFieldRim, 30, func() {
					l.SetComponentKind("all")
					l.SetComponentSurface("all")
					l.SetComponentQuery("")
				}),
			},
		}
	default:
		cards := make([]core.Node, 0, len(cs.Items))
		for _, item := range cs.Items {
			cards = append(cards, componentCard(l, cs, item, lang, zh))
		}
		body = core.View{
			TestID: "components-grid",
			Style: core.Style{
				Display:             core.DisplayGrid,
				Width:               core.Pct(100),
				GridTemplateColumns: "repeat(3, 1fr)",
				Gap:                 14,
			},
			Children: cards,
		}
	}

	return core.View{
		TestID:   "view-components",
		Style:    core.Style{Gap: 14},
		Children: []core.Node{header, filterRow, chipBar, body},
	}
}

func componentBadgeTile(c NSGoComponent) core.Node {
	var bg core.Color
	switch c.Kind {
	case ComponentKindCopyable:
		bg = core.RGB(0x2563EB)
	case ComponentKindUI:
		bg = core.RGB(0x7C3AED)
	default:
		if c.Official {
			bg = core.RGB(0x0F766E)
		} else {
			bg = core.RGB(0xD97706)
		}
	}
	mark := c.Mark
	if mark == "" {
		mark = componentMarkFromName(c.Name)
	}
	return core.View{
		Style: core.Style{
			Width:          core.Pt(34),
			Height:         core.Pt(34),
			CornerRadius:   8,
			Background:     bg,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.Shrink(0),
		},
		Children: []core.Node{
			core.Text{
				Content: mark,
				Style:   core.Style{FontFamily: monoFont, FontSize: 13, FontWeight: 700, Color: colWhite},
			},
		},
	}
}

func componentCard(l *Launcher, cs ComponentsState, c NSGoComponent, lang Language, zh bool) core.Node {
	comp := c
	lookupKey := comp.installLookupKey()
	inst, isInstalled := cs.Installed[lookupKey]
	if lookupKey == "" {
		isInstalled = false
	}
	isBusy := cs.BusyID == comp.ID
	anyBusy := cs.BusyID != ""

	var cardKids []core.Node

	// Optional 16:9 screenshot banner for UI & icon kits from awesome-nsgo.
	if comp.ScreenshotURL != "" {
		cardKids = append(cardKids, core.View{
			Style: core.Style{
				Position:    core.Relative,
				Width:       core.Pct(100),
				Height:      core.Pt(148),
				Background:  colSidebar,
				Overflow:    core.Hidden,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: colCardBorder,
			},
			Children: []core.Node{
				core.Image{
					Source:     core.Src(comp.ScreenshotURL),
					ResizeMode: core.Cover,
					Style:      core.Style{Width: core.Pct(100), Height: core.Pt(148)},
				},
			},
		})
	}

	// Kind & surface labels
	kindLabel := l.tr("模块", "Module")
	kindBg, kindFg := colField, colSecondary
	switch comp.Kind {
	case ComponentKindCopyable:
		kindLabel = "nsgo add"
		kindBg, kindFg = core.RGBA(0x2563EB, 0.14), colAccentText
	case ComponentKindUI:
		kindLabel = l.tr("UI / 图标", "UI / Icons")
		kindBg, kindFg = core.RGBA(0x7C3AED, 0.14), core.RGB(0x7C3AED)
	}

	surfaceLabel := "Go"
	switch comp.Surface {
	case "tsx":
		surfaceLabel = "TSX"
	case "both":
		surfaceLabel = "Go · TSX"
	}

	metaPills := []core.Node{
		badgePill(kindLabel, kindBg, kindFg, true),
		badgePill(surfaceLabel, colField, colSecondary, true),
	}
	if comp.Official {
		metaPills = append(metaPills, badgePill(l.tr("官方", "Official"), colField, colSecondary, false))
	}
	if isInstalled {
		instLbl := l.tr("已安装", "Installed")
		if inst.Copyable && inst.RelDir != "" {
			instLbl = fmt.Sprintf(l.tr("已复制 · %s", "Copied · %s"), inst.RelDir)
		} else if inst.Version != "" {
			instLbl = fmt.Sprintf(l.tr("已安装 · %s", "Installed · %s"), inst.Version)
		}
		metaPills = append(metaPills, badgePill(instLbl, core.RGBA(0x10B981, 0.16), colLive, true))
	}

	subMeta := comp.Author
	if comp.Stars > 0 {
		if subMeta != "" {
			subMeta += fmt.Sprintf(" · ★ %d", comp.Stars)
		} else {
			subMeta = fmt.Sprintf("★ %d", comp.Stars)
		}
	}

	headerRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
		Children: []core.Node{
			componentBadgeTile(comp),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: func() []core.Node {
					nodes := []core.Node{
						core.Text{
							Content:  comp.Name,
							MaxLines: 1,
							Style:    core.Style{FontSize: 15, FontWeight: 600, Color: colText},
						},
					}
					if subMeta != "" {
						nodes = append(nodes, core.Text{
							Content:  subMeta,
							MaxLines: 1,
							Style:    core.Style{FontSize: 12, Color: colMuted},
						})
					}
					return nodes
				}(),
			},
		},
	}

	summary := comp.localizedSummary(lang)
	if summary == "" && zh {
		summary = comp.Summary["en"]
	}

	cmdText := comp.installCommand()
	copyKey := "comp:" + comp.ID
	copied := l.CopiedTarget() == copyKey

	snippetRow := core.View{
		TestID: "component-cmd-" + comp.Slug,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            8,
			Padding:        core.Symmetric(6, 10),
			Background:     colField,
			BorderWidth:    1,
			BorderColor:    colCardBorder,
			CornerRadius:   6,
			Cursor:         core.CursorPointer,
			Transition:     trFast,
			Hover:          &core.Style{BorderColor: colHoverCardRim, Background: colFieldHover},
		},
		OnPress: func(core.PressEvent) {
			if cmdText != "" {
				l.CopySnippet(copyKey, cmdText)
			}
		},
		Children: []core.Node{
			core.Text{
				Content:  cmdText,
				MaxLines: 1,
				Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 11.5, Color: colBody},
			},
			core.Icon{
				SVG: func() *core.SVG {
					if copied {
						return lucide.Check()
					}
					return lucide.Copy()
				}(),
				Style: core.Style{
					Width:      core.Pt(13),
					Height:     core.Pt(13),
					Color:      func() core.Color { if copied { return colLive }; return colMuted }(),
					FlexShrink: core.Shrink(0),
				},
			},
		},
	}

	// Action row
	var actions []core.Node
	switch {
	case comp.Copyable:
		if isInstalled {
			diffLbl := l.tr("查看差异", "Diff")
			if isBusy {
				diffLbl = l.tr("检查中…", "Diffing…")
			}
			actions = append(actions,
				studioBtn("comp-diff-"+comp.Slug, diffLbl, lucide.Diff, colSurface, colBody, colCardBorder, 30, 10, 12, 500, func() {
					if !anyBusy {
						l.DiffProjectComponents(comp.InstallSpec)
					}
				}),
				studioBtn("comp-reveal-"+comp.Slug, l.tr("打开目录", "Reveal"), lucide.FolderOpen, colSurface, colBody, colCardBorder, 30, 10, 12, 500, func() {
					l.RevealInstalledComponent(lookupKey)
				}),
			)
		} else {
			addLbl := l.tr("复制到项目", "Copy to Project")
			if isBusy {
				addLbl = l.tr("复制中…", "Copying…")
			}
			actions = append(actions, primaryBtn("comp-add-"+comp.Slug, addLbl, lucide.Plus, 30, func() {
				if !anyBusy {
					l.AddComponentToProject(comp.ID)
				}
			}))
		}
	case comp.ModulePath != "":
		if isInstalled {
			rmLbl := l.tr("移除", "Remove")
			if isBusy {
				rmLbl = l.tr("移除中…", "Removing…")
			}
			actions = append(actions, studioBtn("comp-rm-"+comp.Slug, rmLbl, nil, colSurface, colDanger, colCardBorder, 30, 10, 12, 500, func() {
				if !anyBusy {
					l.RemoveComponentFromProject(comp.ID)
				}
			}))
		} else {
			addLbl := l.tr("添加到项目", "Add to Project")
			if isBusy {
				addLbl = l.tr("添加中…", "Adding…")
			}
			actions = append(actions, primaryBtn("comp-add-"+comp.Slug, addLbl, lucide.Plus, 30, func() {
				if !anyBusy {
					l.AddComponentToProject(comp.ID)
				}
			}))
		}
	default:
		copyLbl := l.tr("复制 import", "Copy Import")
		if copied {
			copyLbl = l.tr("已复制", "Copied")
		}
		actions = append(actions, studioBtn("comp-copy-"+comp.Slug, copyLbl, lucide.Copy, colSurface, colBody, colCardBorder, 30, 10, 12, 500, func() {
			l.CopySnippet(copyKey, comp.ImportPath)
		}))
	}

	if comp.DocsURL != "" {
		actions = append(actions, studioBtn("comp-docs-"+comp.Slug, l.tr("文档", "Docs"), lucide.ExternalLink, colClear, colSecondary, colCardBorder, 30, 10, 12, 500, func() {
			l.OpenURL(comp.DocsURL)
		}))
	}

	bodyChildren := []core.Node{
		headerRow,
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: metaPills},
		core.Text{
			Content:  summary,
			MaxLines: 2,
			Style:    core.Style{FontSize: 13, Color: colSecondary, LineHeight: 18, MinHeight: core.Pt(36)},
		},
	}
	if len(comp.Tags) > 0 {
		tagStr := strings.Join(comp.Tags, " · ")
		bodyChildren = append(bodyChildren, core.Text{
			Content:  tagStr,
			MaxLines: 1,
			Style:    core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted},
		})
	}
	if cmdText != "" {
		bodyChildren = append(bodyChildren, snippetRow)
	}
	bodyChildren = append(bodyChildren, core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, Margin: core.Edges{Top: 2}},
		Children: actions,
	})

	cardKids = append(cardKids, core.View{
		Style: core.Style{
			Padding:  core.All(14),
			Gap:      10,
			FlexGrow: 1,
		},
		Children: bodyChildren,
	})

	return core.View{
		TestID: "component-card-" + comp.Slug,
		Style: core.Style{
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 10,
			Overflow:     core.Hidden,
			Transition:   trFast,
			Hover:        &core.Style{BorderColor: colHoverCardRim},
		},
		Children: cardKids,
	}
}
