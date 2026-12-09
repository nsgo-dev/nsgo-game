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

	// Header: Title + quiet count on left, compact target project + Diff + Refresh on right.
	titleKids := []core.Node{
		core.Text{Content: l.tr("组件", "Components"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
	}
	if cs.AllCount > 0 {
		titleKids = append(titleKids, core.Text{
			Content: fmt.Sprintf("%d", cs.AllCount),
			Style:   core.Style{FontFamily: monoFont, FontSize: 13, FontWeight: 500, Color: colMuted},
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
					Width:        core.Pt(176),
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

	rightActions = append(rightActions, componentIconBtn("components-refresh-btn", lucide.RefreshCw, 32, func() {
		l.RefreshComponents(true)
		l.RefreshTargetProjectComponents()
	}))

	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 12},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: titleKids},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)}, Children: rightActions},
		},
	}

	// Unified single-row toolbar: Category segmented tabs + Search input + Surface segmented control.
	totalInSurface := cs.KindCounts[string(ComponentKindUI)] +
		cs.KindCounts[string(ComponentKindCopyable)] +
		cs.KindCounts[string(ComponentKindModule)]

	kindSpecs := []struct {
		key   string
		label string
		count int
	}{
		{string(ComponentKindModule), l.tr("模块", "Modules"), cs.KindCounts[string(ComponentKindModule)]},
		{string(ComponentKindUI), l.tr("UI & 图标", "UI & Icons"), cs.KindCounts[string(ComponentKindUI)]},
		{string(ComponentKindCopyable), l.tr("可复制组件", "Copyable"), cs.KindCounts[string(ComponentKindCopyable)]},
		{"all", l.tr("全部", "All"), totalInSurface},
	}
	kindBtns := make([]core.Node, 0, len(kindSpecs))
	for _, ks := range kindSpecs {
		k := ks.key
		bg, fg := colClear, colSecondary
		if cs.Kind == k {
			bg, fg = colTabActive, colActiveText
		}
		lbl := ks.label
		if ks.count > 0 {
			lbl = fmt.Sprintf("%s %d", lbl, ks.count)
		}
		kindBtns = append(kindBtns, studioBtn("components-kind-"+k, lbl, nil, bg, fg, colClear, 28, 10, 12, 500, func() {
			l.SetComponentKind(k)
		}))
	}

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

	toolbar := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 10},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 7, FlexShrink: core.Shrink(0)},
				Children: kindBtns,
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
				Children: []core.Node{
					textInputField(
						"components-search-input",
						func() string { return l.Components().Query },
						l.tr("搜索组件、图标库或包路径…", "Search components, icon kits, or packages…"),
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

	// Group filtered items by kind so visually distinct card layouts never collide in the same grid row.
	var uiItems, copyItems, modItems []NSGoComponent
	for _, it := range cs.Items {
		switch it.Kind {
		case ComponentKindUI:
			uiItems = append(uiItems, it)
		case ComponentKindCopyable:
			copyItems = append(copyItems, it)
		default:
			modItems = append(modItems, it)
		}
	}

	var body core.Node
	if cs.Loading && len(cs.Items) == 0 {
		body = core.View{
			TestID: "components-loading",
			Style: core.Style{
				Width:          core.Pct(100),
				Padding:        core.Symmetric(48, 24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            6,
				Background:     colSurface,
				BorderWidth:    1,
				BorderColor:    colCardBorder,
				CornerRadius:   10,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("正在同步 NSGo 组件目录…", "Syncing NSGo components…"), Style: core.Style{FontSize: 13.5, FontWeight: 500, Color: colText}},
				core.Text{Content: "awesomensgo.dev", Style: core.Style{FontFamily: monoFont, FontSize: 11.5, Color: colMuted}},
			},
		}
	} else if len(cs.Items) == 0 {
		body = core.View{
			TestID: "components-empty",
			Style: core.Style{
				Width:          core.Pct(100),
				Padding:        core.Symmetric(48, 24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            10,
				Background:     colSurface,
				BorderWidth:    1,
				BorderColor:    colCardBorder,
				CornerRadius:   10,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("没有匹配的组件", "No matching components"), Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
				outlineBtn("components-reset-btn", l.tr("重置筛选", "Reset Filters"), colBody, colFieldRim, 30, func() {
					l.SetComponentKind("all")
					l.SetComponentSurface("all")
					l.SetComponentQuery("")
				}),
			},
		}
	} else {
		showHeaders := cs.Kind == "all"
		var sections []core.Node

		if len(uiItems) > 0 {
			cards := make([]core.Node, 0, len(uiItems))
			for _, it := range uiItems {
				cards = append(cards, componentUIKitCard(l, cs, it, lang, zh))
			}
			sections = append(sections, componentSection(
				showHeaders,
				l.tr("UI 与图标库", "UI & Icon Kits"),
				fmt.Sprintf("%d", len(uiItems)),
				"awesomensgo.dev",
				core.View{
					TestID: "components-ui-grid",
					Style: core.Style{
						Display:             core.DisplayGrid,
						Width:               core.Pct(100),
						GridTemplateColumns: "repeat(3, 1fr)",
						Gap:                 16,
					},
					Children: cards,
				},
			))
		}

		if len(copyItems) > 0 {
			cards := make([]core.Node, 0, len(copyItems))
			for _, it := range copyItems {
				cards = append(cards, componentCopyableCard(l, cs, it, lang, zh))
			}
			sections = append(sections, componentSection(
				showHeaders,
				l.tr("可复制组件", "Copyable Components"),
				fmt.Sprintf("%d", len(copyItems)),
				"go tool nsgo add <name>",
				core.View{
					TestID: "components-copyable-grid",
					Style: core.Style{
						Display:             core.DisplayGrid,
						Width:               core.Pct(100),
						GridTemplateColumns: "repeat(4, 1fr)",
						Gap:                 12,
					},
					Children: cards,
				},
			))
		}

		if len(modItems) > 0 {
			cards := make([]core.Node, 0, len(modItems))
			for _, it := range modItems {
				cards = append(cards, componentModuleCard(l, cs, it, lang, zh))
			}
			sections = append(sections, componentSection(
				showHeaders,
				l.tr("核心与生态模块", "Core & Ecosystem Modules"),
				fmt.Sprintf("%d", len(modItems)),
				"github.com/nsgo-dev/nsgo",
				core.View{
					TestID: "components-module-grid",
					Style: core.Style{
						Display:             core.DisplayGrid,
						Width:               core.Pct(100),
						GridTemplateColumns: "repeat(3, 1fr)",
						Gap:                 12,
					},
					Children: cards,
				},
			))
		}

		body = core.View{
			TestID:   "components-grid",
			Style:    core.Style{Gap: 24},
			Children: sections,
		}
	}

	return core.View{
		TestID:   "view-components",
		Style:    core.Style{Gap: 16},
		Children: []core.Node{header, toolbar, body},
	}
}

func componentSection(showHeader bool, title, count, hint string, grid core.Node) core.Node {
	if !showHeader {
		return grid
	}
	return core.View{
		Style: core.Style{Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8},
						Children: []core.Node{
							core.Text{Content: title, Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText}},
							core.Text{Content: count, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
						},
					},
					core.Text{Content: hint, Style: core.Style{FontFamily: monoFont, FontSize: 11.5, Color: colMuted}},
				},
			},
			grid,
		},
	}
}

func componentIconFor(c NSGoComponent) func() *core.SVG {
	switch c.Slug {
	case "chat", "ui-chat":
		return lucide.MessageSquare
	case "code-editor", "editor":
		return lucide.Code
	case "commit-graph", "commitgraph":
		return lucide.GitCommitHorizontal
	case "diff-view", "diff":
		return lucide.GitCompare
	case "file-picker", "filepicker":
		return lucide.FolderOpen
	case "flow-diagram", "flow":
		return lucide.Workflow
	case "rich-editor", "richeditor":
		return lucide.FileText
	case "terminal":
		return lucide.SquareTerminal
	case "datatable":
		return lucide.Table
	case "dock":
		return lucide.LayoutDashboard
	case "plot":
		return lucide.ChartLine
	case "formula":
		return lucide.Calculator
	case "desktop":
		return lucide.Monitor
	case "mobile":
		return lucide.Smartphone
	case "i18n":
		return lucide.Globe
	case "updater":
		return lucide.Download
	case "widget":
		return lucide.LayoutGrid
	case "nsgo-media":
		return lucide.Film
	case "tsx":
		return lucide.CodeXml
	case "diagram":
		return lucide.Network
	case "highlight":
		return lucide.Highlighter
	case "lucide":
		return lucide.Shapes
	case "microphone":
		return lucide.Mic
	case "nsgotest":
		return lucide.FlaskConical
	case "textview":
		return lucide.BookOpen
	case "toast":
		return lucide.Bell
	}
	if c.Kind == ComponentKindUI {
		return lucide.Palette
	}
	return lucide.Package
}

func componentIconTile(c NSGoComponent, size core.Points, tint core.Color) core.Node {
	iconSize := core.Points(float64(size) * 0.50)
	return core.View{
		Style: core.Style{
			Width:          core.Pt(size),
			Height:         core.Pt(size),
			CornerRadius:   7,
			Background:     colField,
			BorderWidth:    1,
			BorderColor:    colCardBorder,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.Shrink(0),
		},
		Children: []core.Node{
			core.Icon{
				SVG:   componentIconFor(c)(),
				Style: core.Style{Width: core.Pt(iconSize), Height: core.Pt(iconSize), Color: tint},
			},
		},
	}
}

func componentIconBtn(testID string, icon func() *core.SVG, side core.Points, onPress func()) core.Node {
	return core.View{
		TestID: testID,
		Style: core.Style{
			Width:          core.Pt(side),
			Height:         core.Pt(side),
			CornerRadius:   6,
			Background:     colSurface,
			BorderWidth:    1,
			BorderColor:    colCardBorder,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Cursor:         core.CursorPointer,
			FlexShrink:     core.Shrink(0),
			Transition:     trFast,
			Hover:          &core.Style{Background: colFieldHover, BorderColor: colHoverCardRim},
			Active:         &core.Style{Transform: core.Transform{Scale: 0.94}},
		},
		OnPress: func(core.PressEvent) { onPress() },
		Children: []core.Node{
			core.Icon{SVG: icon(), Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: colSecondary}},
		},
	}
}

func componentActionBtn(testID, label string, icon func() *core.SVG, danger bool, onPress func()) core.Node {
	fg := colText
	hoverBg := colFieldHover
	hoverRim := colHoverCardRim
	if danger {
		fg = colDanger
	}
	var kids []core.Node
	if icon != nil {
		kids = append(kids, core.Icon{
			SVG:   icon(),
			Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: fg},
		})
	}
	kids = append(kids, core.Text{
		Content: label,
		Style:   core.Style{FontSize: 12, FontWeight: 500, Color: fg},
	})
	return core.View{
		TestID: testID,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            5,
			Height:         core.Pt(28),
			Padding:        core.Symmetric(0, 10),
			Background:     colField,
			BorderWidth:    1,
			BorderColor:    colFieldRim,
			CornerRadius:   6,
			Cursor:         core.CursorPointer,
			FlexShrink:     core.Shrink(0),
			Transition:     trFast,
			Hover:          &core.Style{Background: hoverBg, BorderColor: hoverRim},
			Active:         &core.Style{Transform: core.Transform{Scale: 0.97}},
		},
		OnPress: func(core.PressEvent) { onPress() },
		Children: kids,
	}
}

func surfaceShortLabel(surface string) string {
	switch surface {
	case "tsx":
		return "TSX"
	case "both":
		return "Go · TSX"
	default:
		return "Go"
	}
}

// componentUIKitCard renders a visual showcase card for UI themes and icon packs (16:9 screenshot + restrained metadata).
func componentUIKitCard(l *Launcher, cs ComponentsState, c NSGoComponent, lang Language, zh bool) core.Node {
	comp := c
	lookupKey := comp.installLookupKey()
	inst, isInstalled := cs.Installed[lookupKey]
	if lookupKey == "" {
		isInstalled = false
	}
	isBusy := cs.BusyID == comp.ID
	anyBusy := cs.BusyID != ""
	copyKey := "comp:" + comp.ID
	copied := l.CopiedTarget() == copyKey

	var preview core.Node
	if comp.ScreenshotURL != "" {
		preview = core.Image{
			Source:     core.Src(comp.ScreenshotURL),
			ResizeMode: core.Cover,
			Style:      core.Style{Width: core.Pct(100), Height: core.Pt(162)},
		}
	} else {
		preview = core.View{
			Style: core.Style{
				Width:          core.Pct(100),
				Height:         core.Pt(162),
				Background:     colSidebar,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{componentIconTile(comp, 40, colSecondary)},
		}
	}

	summary := comp.localizedSummary(lang)
	if summary == "" && zh {
		summary = comp.Summary["en"]
	}

	metaRight := []core.Node{
		core.Text{
			Content: surfaceShortLabel(comp.Surface),
			Style:   core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, FlexShrink: core.Shrink(0)},
		},
	}
	if isInstalled {
		lbl := l.tr("已安装", "Installed")
		if inst.Version != "" {
			lbl = inst.Version
		}
		metaRight = append([]core.Node{badgePill(lbl, core.RGBA(0x10B981, 0.16), colLive, true)}, metaRight...)
	}

	authorLine := comp.Author
	if comp.Stars > 0 {
		if authorLine != "" {
			authorLine += fmt.Sprintf(" · ★ %d", comp.Stars)
		} else {
			authorLine = fmt.Sprintf("★ %d", comp.Stars)
		}
	}

	var footerRight []core.Node
	if comp.ModulePath != "" {
		if isInstalled {
			rmLbl := l.tr("移除", "Remove")
			if isBusy {
				rmLbl = l.tr("移除中…", "Removing…")
			}
			footerRight = append(footerRight, componentActionBtn("comp-rm-"+comp.Slug, rmLbl, nil, true, func() {
				if !anyBusy {
					l.RemoveComponentFromProject(comp.ID)
				}
			}))
		} else {
			addLbl := l.tr("添加", "Add")
			if isBusy {
				addLbl = l.tr("添加中…", "Adding…")
			}
			footerRight = append(footerRight, componentActionBtn("comp-add-"+comp.Slug, addLbl, lucide.Plus, false, func() {
				if !anyBusy {
					l.AddComponentToProject(comp.ID)
				}
			}))
		}
	} else {
		copyLbl := l.tr("复制 import", "Copy")
		copyIcon := lucide.Copy
		if copied {
			copyLbl = l.tr("已复制", "Copied")
			copyIcon = lucide.Check
		}
		footerRight = append(footerRight, componentActionBtn("comp-copy-"+comp.Slug, copyLbl, copyIcon, false, func() {
			l.CopySnippet(copyKey, comp.ImportPath)
		}))
	}
	if comp.DocsURL != "" {
		footerRight = append(footerRight, componentIconBtn("comp-docs-"+comp.Slug, lucide.ExternalLink, 28, func() {
			l.OpenURL(comp.DocsURL)
		}))
	}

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
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:       core.Pct(100),
					Height:      core.Pt(162),
					Background:  colSidebar,
					Overflow:    core.Hidden,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: colCardBorder,
				},
				Children: []core.Node{preview},
			},
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 12, Right: 14, Bottom: 10, Left: 14}, Gap: 6, FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{
								Content:  comp.Name,
								MaxLines: 1,
								Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 14.5, FontWeight: 600, Color: colText},
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)},
								Children: metaRight,
							},
						},
					},
					core.Text{
						Content:  summary,
						MaxLines: 2,
						Style:    core.Style{FontSize: 12.5, Color: colSecondary, LineHeight: 18, MinHeight: core.Pt(36)},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
					Padding:        core.Symmetric(10, 14),
					Borders:        core.Edges{Top: 1},
					BorderColor:    colRowBorder,
				},
				Children: []core.Node{
					core.Text{
						Content:  authorLine,
						MaxLines: 1,
						Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 11.5, Color: colMuted},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)},
						Children: footerRight,
					},
				},
			},
		},
	}
}

// componentCopyableCard renders a compact 4-column studio card for official `nsgo add` components.
func componentCopyableCard(l *Launcher, cs ComponentsState, c NSGoComponent, lang Language, zh bool) core.Node {
	comp := c
	lookupKey := comp.installLookupKey()
	inst, isInstalled := cs.Installed[lookupKey]
	if lookupKey == "" {
		isInstalled = false
	}
	isBusy := cs.BusyID == comp.ID
	anyBusy := cs.BusyID != ""
	copyKey := "comp:" + comp.ID
	copied := l.CopiedTarget() == copyKey

	summary := comp.localizedSummary(lang)
	if summary == "" && zh {
		summary = comp.Summary["en"]
	}

	subLine := comp.InstallSpec
	if isInstalled && inst.RelDir != "" {
		subLine = inst.RelDir
	}

	var topRight core.Node
	if isInstalled {
		topRight = badgePill(l.tr("已复制", "Copied"), core.RGBA(0x10B981, 0.16), colLive, true)
	} else if comp.Surface == "both" {
		topRight = core.Text{
			Content: "Go · TSX",
			Style:   core.Style{FontFamily: monoFont, FontSize: 10.5, Color: colMuted, FlexShrink: core.Shrink(0)},
		}
	}

	var footerRight []core.Node
	if isInstalled {
		diffLbl := l.tr("差异", "Diff")
		if isBusy {
			diffLbl = "…"
		}
		footerRight = append(footerRight,
			componentActionBtn("comp-diff-"+comp.Slug, diffLbl, lucide.Diff, false, func() {
				if !anyBusy {
					l.DiffProjectComponents(comp.InstallSpec)
				}
			}),
			componentIconBtn("comp-reveal-"+comp.Slug, lucide.FolderOpen, 28, func() {
				l.RevealInstalledComponent(lookupKey)
			}),
		)
	} else {
		addLbl := l.tr("添加", "Add")
		if isBusy {
			addLbl = l.tr("添加中…", "Adding…")
		}
		footerRight = append(footerRight, componentActionBtn("comp-add-"+comp.Slug, addLbl, lucide.Plus, false, func() {
			if !anyBusy {
				l.AddComponentToProject(comp.ID)
			}
		}))
		if comp.DocsURL != "" {
			footerRight = append(footerRight, componentIconBtn("comp-docs-"+comp.Slug, lucide.ExternalLink, 28, func() {
				l.OpenURL(comp.DocsURL)
			}))
		}
	}

	topKids := []core.Node{
		componentIconTile(comp, 32, colAccentText),
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
			Children: []core.Node{
				core.Text{
					Content:  comp.Name,
					MaxLines: 1,
					Style:    core.Style{FontSize: 13.5, FontWeight: 600, Color: colText},
				},
				core.Text{
					Content:  comp.Package,
					MaxLines: 1,
					Style:    core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted},
				},
			},
		},
	}
	if topRight != nil {
		topKids = append(topKids, topRight)
	}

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
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 12, Right: 12, Bottom: 10, Left: 12}, Gap: 8, FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
						Children: topKids,
					},
					core.Text{
						Content:  summary,
						MaxLines: 2,
						Style:    core.Style{FontSize: 12.5, Color: colSecondary, LineHeight: 18, MinHeight: core.Pt(36)},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            6,
					Padding:        core.Symmetric(8, 12),
					Borders:        core.Edges{Top: 1},
					BorderColor:    colRowBorder,
				},
				Children: []core.Node{
					core.View{
						TestID: "component-cmd-" + comp.Slug,
						Style: core.Style{
							FlexGrow:     1,
							MinWidth:     core.Pt(0),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          5,
							Padding:      core.Symmetric(3, 6),
							CornerRadius: 5,
							Cursor:       core.CursorPointer,
							Transition:   trFast,
							Hover:        &core.Style{Background: colFieldHover},
						},
						OnPress: func(core.PressEvent) {
							l.CopySnippet(copyKey, comp.installCommand())
						},
						Children: []core.Node{
							core.Icon{
								SVG: func() *core.SVG {
									if copied {
										return lucide.Check()
									}
									return lucide.Copy()
								}(),
								Style: core.Style{
									Width:      core.Pt(11.5),
									Height:     core.Pt(11.5),
									Color:      func() core.Color { if copied { return colLive }; return colMuted }(),
									FlexShrink: core.Shrink(0),
								},
							},
							core.Text{
								Content:  subLine,
								MaxLines: 1,
								Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 11, Color: colMuted},
							},
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, FlexShrink: core.Shrink(0)},
						Children: footerRight,
					},
				},
			},
		},
	}
}

// componentModuleCard renders a sleek 3-column catalog card for built-in NSGo packages and ecosystem modules.
func componentModuleCard(l *Launcher, cs ComponentsState, c NSGoComponent, lang Language, zh bool) core.Node {
	comp := c
	lookupKey := comp.installLookupKey()
	inst, isInstalled := cs.Installed[lookupKey]
	if lookupKey == "" {
		isInstalled = false
	}
	isBusy := cs.BusyID == comp.ID
	anyBusy := cs.BusyID != ""
	copyKey := "comp:" + comp.ID
	copied := l.CopiedTarget() == copyKey

	summary := comp.localizedSummary(lang)
	if summary == "" && zh {
		summary = comp.Summary["en"]
	}

	pkgSubtitle := comp.Package
	if pkgSubtitle == "" {
		pkgSubtitle = strings.TrimPrefix(comp.ModulePath, "github.com/")
	}

	var topRight []core.Node
	if isInstalled {
		lbl := l.tr("已安装", "Installed")
		if inst.Version != "" {
			lbl = inst.Version
		}
		topRight = append(topRight, badgePill(lbl, core.RGBA(0x10B981, 0.16), colLive, true))
	} else {
		topRight = append(topRight, core.Text{
			Content: surfaceShortLabel(comp.Surface),
			Style:   core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, FlexShrink: core.Shrink(0)},
		})
	}

	var actions []core.Node
	if comp.ModulePath != "" {
		if isInstalled {
			rmLbl := l.tr("移除", "Remove")
			if isBusy {
				rmLbl = l.tr("移除中…", "Removing…")
			}
			actions = append(actions, componentActionBtn("comp-rm-"+comp.Slug, rmLbl, nil, true, func() {
				if !anyBusy {
					l.RemoveComponentFromProject(comp.ID)
				}
			}))
		} else {
			addLbl := l.tr("添加", "Add")
			if isBusy {
				addLbl = l.tr("添加中…", "Adding…")
			}
			actions = append(actions, componentActionBtn("comp-add-"+comp.Slug, addLbl, lucide.Plus, false, func() {
				if !anyBusy {
					l.AddComponentToProject(comp.ID)
				}
			}))
		}
	} else {
		copyLbl := l.tr("复制 import", "Copy")
		copyIcon := lucide.Copy
		if copied {
			copyLbl = l.tr("已复制", "Copied")
			copyIcon = lucide.Check
		}
		actions = append(actions, componentActionBtn("comp-copy-"+comp.Slug, copyLbl, copyIcon, false, func() {
			l.CopySnippet(copyKey, comp.ImportPath)
		}))
	}
	if comp.DocsURL != "" {
		actions = append(actions, componentIconBtn("comp-docs-"+comp.Slug, lucide.ExternalLink, 28, func() {
			l.OpenURL(comp.DocsURL)
		}))
	}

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
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 12, Right: 14, Bottom: 10, Left: 14}, Gap: 8, FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
						Children: []core.Node{
							componentIconTile(comp, 30, colSecondary),
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										Content:  comp.Name,
										MaxLines: 1,
										Style:    core.Style{FontSize: 13.5, FontWeight: 600, Color: colText},
									},
									core.Text{
										Content:  pkgSubtitle,
										MaxLines: 1,
										Style:    core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted},
									},
								},
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)},
								Children: topRight,
							},
						},
					},
					core.Text{
						Content:  summary,
						MaxLines: 2,
						Style:    core.Style{FontSize: 12.5, Color: colSecondary, LineHeight: 18, MinHeight: core.Pt(36)},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
					Padding:        core.Symmetric(8, 14),
					Borders:        core.Edges{Top: 1},
					BorderColor:    colRowBorder,
				},
				Children: []core.Node{
					core.Text{
						Content: func() string {
							if comp.Official {
								return "nsgo-dev"
							}
							if comp.Stars > 0 {
								return fmt.Sprintf("%s · ★ %d", comp.Author, comp.Stars)
							}
							return comp.Author
						}(),
						MaxLines: 1,
						Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 11.5, Color: colMuted},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)},
						Children: actions,
					},
				},
			},
		},
	}
}
