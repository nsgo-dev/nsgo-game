package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// componentsPageShell memoizes the Components view against unrelated global state bumps (such as background downloads, build log appends, or toast updates) so remote UI kit screenshots and embedded artwork previews never flash or remount unnecessarily.
func componentsPageShell(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	viewKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		cs := l.Components()
		copied := l.CopiedTarget()
		if !strings.HasPrefix(copied, "comp") && !strings.HasPrefix(copied, "readme") {
			copied = ""
		}
		return fmt.Sprintf("%v|%s|%s|%s|%s|%s|%s|%v|%s|%s|%d|%d|%s|%d",
			cx.Env().Dark(), l.Theme(), l.Language(),
			cs.Kind, cs.Surface, cs.Query, cs.SelectedID,
			cs.Loading, cs.BusyID, cs.TargetProjectID,
			cs.AllCount, len(cs.Installed), copied, len(cs.Items),
		)
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = viewKey.Get()
		applyPalette(cx.Env().Dark())
		return componentsView(l)
	})
}

func componentsView(l *Launcher) core.Node {
	cs := l.Components()
	lang := l.Language()
	zh := lang != LanguageEN

	if cs.HasSelected {
		return componentDetailView(l, cs, cs.Selected, lang, zh)
	}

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

	// Unified single-row toolbar: Category segmented tabs (Modules default, All last) + Search + Surface filter.
	totalInSurface := cs.KindCounts[string(ComponentKindModule)] +
		cs.KindCounts[string(ComponentKindBuiltin)] +
		cs.KindCounts[string(ComponentKindUI)] +
		cs.KindCounts[string(ComponentKindCopyable)]

	kindSpecs := []struct {
		key   string
		label string
		count int
	}{
		{string(ComponentKindModule), l.tr("模块", "Modules"), cs.KindCounts[string(ComponentKindModule)]},
		{string(ComponentKindBuiltin), l.tr("基础组件", "UI Controls"), cs.KindCounts[string(ComponentKindBuiltin)]},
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

	// Group items by kind in tab order: Modules -> Built-in UI Controls -> UI & Icons -> Copyable Components.
	var modItems, builtinItems, uiItems, copyItems []NSGoComponent
	for _, it := range cs.Items {
		switch it.Kind {
		case ComponentKindBuiltin:
			builtinItems = append(builtinItems, it)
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

		if len(modItems) > 0 {
			cards := make([]core.Node, 0, len(modItems))
			for _, it := range modItems {
				cards = append(cards, componentShowcaseCard(l, cs, it, lang, zh))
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
						Gap:                 16,
					},
					Children: cards,
				},
			))
		}

		if len(builtinItems) > 0 {
			cards := make([]core.Node, 0, len(builtinItems))
			for _, it := range builtinItems {
				cards = append(cards, componentShowcaseCard(l, cs, it, lang, zh))
			}
			sections = append(sections, componentSection(
				showHeaders,
				l.tr("基础组件", "Built-in UI Controls"),
				fmt.Sprintf("%d", len(builtinItems)),
				"github.com/nsgo-dev/nsgo/ui",
				core.View{
					TestID: "components-builtin-grid",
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

		if len(uiItems) > 0 {
			cards := make([]core.Node, 0, len(uiItems))
			for _, it := range uiItems {
				cards = append(cards, componentShowcaseCard(l, cs, it, lang, zh))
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
				cards = append(cards, componentShowcaseCard(l, cs, it, lang, zh))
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
						GridTemplateColumns: "repeat(3, 1fr)",
						Gap:                 16,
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

func componentPreviewBanner(c NSGoComponent, bottomBorder bool) core.Node {
	var inner core.Node
	switch {
	case c.ScreenshotURL != "":
		inner = core.Image{
			Source:     core.Src(c.ScreenshotURL),
			ResizeMode: core.Cover,
			Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
		}
	default:
		if data, ok := loadComponentArtwork(c.ID, c.Slug); ok {
			inner = core.Image{
				Source:     core.ImageSource{Data: data},
				ResizeMode: core.Cover,
				Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			}
		} else {
			inner = core.View{
				Style: core.Style{
					Width:          core.Pct(100),
					Height:         core.Pct(100),
					Background:     colSidebar,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Icon{SVG: componentIconFor(c)(), Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), Color: colMuted}},
				},
			}
		}
	}
	st := core.Style{
		Width:       core.Pct(100),
		AspectRatio: 16.0 / 9.0,
		Background:  colSidebar,
		Overflow:    core.Hidden,
	}
	if bottomBorder {
		st.Borders = core.Edges{Bottom: 1}
		st.BorderColor = colCardBorder
	}
	return core.View{
		Style:    st,
		Children: []core.Node{inner},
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
			Hover:          &core.Style{Background: colFieldHover, BorderColor: colHoverCardRim},
			Active:         &core.Style{Transform: core.Transform{Scale: 0.97}},
		},
		OnPress:  func(core.PressEvent) { onPress() },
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

// componentShowcaseCard renders a unified 16:9 visual showcase card for modules, UI/icon kits, and copyable `nsgo add` components.
func componentShowcaseCard(l *Launcher, cs ComponentsState, c NSGoComponent, lang Language, zh bool) core.Node {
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

	// Top-right metadata: installed badge (if present) + quiet surface tag.
	metaRight := []core.Node{
		core.Text{
			Content: surfaceShortLabel(comp.Surface),
			Style:   core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, FlexShrink: core.Shrink(0)},
		},
	}
	if isInstalled {
		lbl := l.tr("已安装", "Installed")
		if inst.Copyable {
			lbl = l.tr("已复制", "Copied")
		} else if inst.Version != "" {
			lbl = inst.Version
		}
		metaRight = append([]core.Node{badgePill(lbl, core.RGBA(0x10B981, 0.16), colLive, true)}, metaRight...)
	}

	// Footer-left subtle identifier: clickable command for copyable components, package path for modules, author+stars for UI kits.
	var footerLeft core.Node
	switch {
	case comp.Copyable:
		subLine := "nsgo add " + comp.InstallSpec
		if isInstalled && inst.RelDir != "" {
			subLine = inst.RelDir
		}
		footerLeft = core.View{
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
						Width:  core.Pt(11.5),
						Height: core.Pt(11.5),
						Color: func() core.Color {
							if copied {
								return colLive
							}
							return colMuted
						}(),
						FlexShrink: core.Shrink(0),
					},
				},
				core.Text{
					Content:  subLine,
					MaxLines: 1,
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 11, Color: colMuted},
				},
			},
		}
	case comp.Kind == ComponentKindUI:
		authorLine := comp.Author
		if comp.Stars > 0 {
			if authorLine != "" {
				authorLine += fmt.Sprintf(" · ★ %d", comp.Stars)
			} else {
				authorLine = fmt.Sprintf("★ %d", comp.Stars)
			}
		}
		footerLeft = core.Text{
			Content:  authorLine,
			MaxLines: 1,
			Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 11.5, Color: colMuted},
		}
	default:
		pkgLabel := comp.Package
		if pkgLabel == "" {
			pkgLabel = strings.TrimPrefix(comp.ModulePath, "github.com/")
		}
		footerLeft = core.Text{
			Content:  pkgLabel,
			MaxLines: 1,
			Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 11, Color: colMuted},
		}
	}

	// Footer-right actions
	var footerRight []core.Node
	switch {
	case comp.Copyable:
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
		}
		footerRight = append(footerRight, componentIconBtn("comp-readme-"+comp.Slug, lucide.BookOpen, 28, func() {
			l.OpenComponentDetail(comp.ID)
		}))
	case comp.ModulePath != "":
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
		footerRight = append(footerRight, componentIconBtn("comp-readme-"+comp.Slug, lucide.BookOpen, 28, func() {
			l.OpenComponentDetail(comp.ID)
		}))
	default:
		copyLbl := l.tr("复制 import", "Copy")
		copyIcon := lucide.Copy
		if copied {
			copyLbl = l.tr("已复制", "Copied")
			copyIcon = lucide.Check
		}
		footerRight = append(footerRight, componentActionBtn("comp-copy-"+comp.Slug, copyLbl, copyIcon, false, func() {
			l.CopySnippet(copyKey, comp.ImportPath)
		}))
		footerRight = append(footerRight, componentIconBtn("comp-readme-"+comp.Slug, lucide.BookOpen, 28, func() {
			l.OpenComponentDetail(comp.ID)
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
				TestID: "component-open-" + comp.Slug,
				Style:  core.Style{Cursor: core.CursorPointer, FlexGrow: 1},
				OnPress: func(core.PressEvent) {
					l.OpenComponentDetail(comp.ID)
				},
				Children: []core.Node{
					componentPreviewBanner(comp, true),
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
					footerLeft,
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)},
						Children: footerRight,
					},
				},
			},
		},
	}
}

func componentKindBadgeLabel(k ComponentKind, zh bool) string {
	switch k {
	case ComponentKindBuiltin:
		if zh {
			return "基础组件"
		}
		return "UI Control"
	case ComponentKindUI:
		if zh {
			return "UI & 图标"
		}
		return "UI & Icons"
	case ComponentKindCopyable:
		if zh {
			return "可复制组件"
		}
		return "Copyable"
	default:
		if zh {
			return "模块"
		}
		return "Module"
	}
}

func componentDetailView(l *Launcher, cs ComponentsState, c NSGoComponent, lang Language, zh bool) core.Node {
	comp := c
	lookupKey := comp.installLookupKey()
	inst, isInstalled := cs.Installed[lookupKey]
	if lookupKey == "" {
		isInstalled = false
	}
	isBusy := cs.BusyID == comp.ID
	anyBusy := cs.BusyID != ""
	copyKey := "comp-detail:" + comp.ID
	copied := l.CopiedTarget() == copyKey

	summary := comp.localizedSummary(lang)
	if summary == "" && zh {
		summary = comp.Summary["en"]
	}

	// Back bar (left-aligned row so studioBtn never stretches full width)
	backBar := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter},
		Children: []core.Node{
			studioBtn("component-detail-back", l.tr("组件", "Components"), lucide.ChevronLeft, colClear, colSecondary, colClear, 28, 6, 13, 500, func() {
				l.CloseComponentDetail()
			}),
		},
	}

	// Badges next to title
	badges := []core.Node{
		badgePill(componentKindBadgeLabel(comp.Kind, zh), colField, colBody, false),
		badgePill(surfaceShortLabel(comp.Surface), core.RGBA(0x2563EB, 0.14), colAccentText, true),
	}
	if comp.Official {
		badges = append(badges, badgePill(l.tr("官方", "Official"), colField, colSecondary, false))
	}
	if comp.Stars > 0 {
		badges = append(badges, badgePill(fmt.Sprintf("★ %d", comp.Stars), core.RGBA(0xF59E0B, 0.14), colWarn, true))
	}
	if isInstalled {
		lbl := l.tr("已安装", "Installed")
		if inst.Copyable {
			lbl = l.tr("已复制", "Copied")
		} else if inst.Version != "" {
			lbl = l.tr("已安装 ", "Installed ") + inst.Version
		}
		badges = append(badges, badgePill(lbl, core.RGBA(0x10B981, 0.16), colLive, true))
	}

	// Header action buttons
	var actions []core.Node
	switch {
	case comp.Copyable:
		if isInstalled {
			diffLbl := l.tr("检查差异", "Diff")
			if isBusy {
				diffLbl = l.tr("检查中…", "Diffing…")
			}
			actions = append(actions,
				studioBtn("comp-detail-diff", diffLbl, lucide.Diff, colSurface, colText, colCardBorder, 32, 12, 12.5, 500, func() {
					if !anyBusy {
						l.DiffProjectComponents(comp.InstallSpec)
					}
				}),
				studioBtn("comp-detail-reveal", l.tr("打开目录", "Open Folder"), lucide.FolderOpen, colSurface, colBody, colCardBorder, 32, 12, 12.5, 500, func() {
					l.RevealInstalledComponent(lookupKey)
				}),
			)
		} else {
			addLbl := l.tr("添加到项目", "Add to Project")
			if isBusy {
				addLbl = l.tr("添加中…", "Adding…")
			}
			actions = append(actions, primaryBtn("comp-detail-add", addLbl, lucide.Plus, 32, func() {
				if !anyBusy {
					l.AddComponentToProject(comp.ID)
				}
			}))
		}
	case comp.ModulePath != "":
		if isInstalled {
			rmLbl := l.tr("从项目移除", "Remove")
			if isBusy {
				rmLbl = l.tr("移除中…", "Removing…")
			}
			actions = append(actions, outlineBtn("comp-detail-remove", rmLbl, colDanger, colCardBorder, 32, func() {
				if !anyBusy {
					l.RemoveComponentFromProject(comp.ID)
				}
			}))
		} else {
			addLbl := l.tr("添加到项目", "Add to Project")
			if isBusy {
				addLbl = l.tr("添加中…", "Adding…")
			}
			actions = append(actions, primaryBtn("comp-detail-add", addLbl, lucide.Plus, 32, func() {
				if !anyBusy {
					l.AddComponentToProject(comp.ID)
				}
			}))
		}
	default:
		copyLbl := l.tr("复制 import", "Copy Import")
		copyIcon := lucide.Copy
		if copied {
			copyLbl = l.tr("已复制", "Copied")
			copyIcon = lucide.Check
		}
		actions = append(actions, primaryBtn("comp-detail-copy-import", copyLbl, copyIcon, 32, func() {
			l.CopySnippet(copyKey, comp.ImportPath)
		}))
	}

	if comp.DocsURL != "" {
		actions = append(actions, studioBtn("comp-detail-docs", l.tr("官方文档", "Docs"), lucide.ExternalLink, colSurface, colBody, colCardBorder, 32, 12, 12.5, 500, func() {
			l.OpenURL(comp.DocsURL)
		}))
	}
	if comp.RepoURL != "" && comp.RepoURL != comp.DocsURL {
		actions = append(actions, studioBtn("comp-detail-repo", "GitHub", lucide.Code, colSurface, colBody, colCardBorder, 32, 12, 12.5, 500, func() {
			l.OpenURL(comp.RepoURL)
		}))
	}

	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 12},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 8, MinWidth: core.Pt(0), FlexGrow: 1},
				Children: []core.Node{
					core.Text{Content: comp.Name, Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, Children: badges},
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexShrink: core.Shrink(0)},
				Children: actions,
			},
		},
	}

	// Metadata card on the right of hero preview
	metaRows := []core.Node{}
	if summary != "" {
		metaRows = append(metaRows, core.Text{
			Content: summary,
			Style:   core.Style{FontSize: 13, LineHeight: 20, Color: colSecondary},
		})
	}
	metaRows = append(metaRows, core.View{Style: core.Style{Height: core.Pt(1), Background: colRowBorder}})

	addKV := func(k, v string, mono bool) {
		if strings.TrimSpace(v) == "" {
			return
		}
		vStyle := core.Style{FontSize: 12, Color: colText, FlexGrow: 1, MinWidth: core.Pt(0)}
		if mono {
			vStyle.FontFamily = monoFont
			vStyle.FontSize = 11.5
		}
		metaRows = append(metaRows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 10},
			Children: []core.Node{
				core.Text{Content: k, Style: core.Style{Width: core.Pt(68), FlexShrink: core.Shrink(0), FontSize: 12, LineHeight: 18, Color: colMuted}},
				core.Text{Content: v, MaxLines: 2, Style: vStyle},
			},
		})
	}
	if comp.ImportPath != "" {
		addKV(l.tr("导入路径", "Import"), comp.ImportPath, true)
	}
	if comp.Package != "" && comp.Package != comp.ImportPath {
		addKV(l.tr("包 / 符号", "Package"), comp.Package, true)
	}
	if comp.Author != "" {
		addKV(l.tr("维护者", "Author"), comp.Author, false)
	}
	if comp.Repo != "" {
		addKV(l.tr("仓库", "Repo"), comp.Repo, true)
	}

	if cmdStr := comp.installCommand(); cmdStr != "" {
		cmdCopyKey := "comp-detail-cmd:" + comp.ID
		cmdCopied := l.CopiedTarget() == cmdCopyKey
		metaRows = append(metaRows, core.View{
			TestID: "comp-detail-copy-cmd",
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          8,
				Padding:      core.Symmetric(8, 10),
				Background:   colSidebar,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 6,
				Cursor:       core.CursorPointer,
				Transition:   trFast,
				Hover:        &core.Style{BorderColor: colHoverCardRim},
			},
			OnPress: func(core.PressEvent) {
				l.CopySnippet(cmdCopyKey, cmdStr)
			},
			Children: []core.Node{
				core.Text{
					Content:  cmdStr,
					MaxLines: 1,
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: monoFont, FontSize: 11.5, Color: colBody},
				},
				core.Icon{
					SVG: func() *core.SVG {
						if cmdCopied {
							return lucide.Check()
						}
						return lucide.Copy()
					}(),
					Style: core.Style{
						Width:  core.Pt(13),
						Height: core.Pt(13),
						Color: func() core.Color {
							if cmdCopied {
								return colLive
							}
							return colMuted
						}(),
						FlexShrink: core.Shrink(0),
					},
				},
			},
		})
	}

	if len(cs.TargetProjects) > 0 && (comp.Copyable || comp.ModulePath != "") {
		opts := make([]ui.Option[string], 0, len(cs.TargetProjects))
		for _, p := range cs.TargetProjects {
			lbl := p.Name
			if p.Kind.Effective() == ProjectKindGame {
				lbl += " · Game"
			}
			opts = append(opts, ui.Option[string]{Value: p.ID, Label: lbl})
		}
		metaRows = append(metaRows,
			core.View{Style: core.Style{Height: core.Pt(1), Background: colRowBorder}},
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{Content: l.tr("目标项目", "Target Project"), Style: core.Style{FontSize: 11.5, Color: colMuted}},
					ui.Select[string]{
						TestID:   "comp-detail-target-project",
						Value:    func() string { return l.Components().TargetProjectID },
						Options:  opts,
						OnChange: func(v string) { l.SetComponentTargetProject(v) },
						Style: core.Style{
							Width:        core.Pct(100),
							Height:       core.Pt(32),
							Background:   colField,
							BorderWidth:  1,
							BorderColor:  colCardBorder,
							CornerRadius: 6,
							Color:        colText,
							FontSize:     12,
						},
					},
				},
			},
		)
	}

	hero := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStretch, Gap: 20},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(440),
					FlexShrink:   core.Shrink(0),
					CornerRadius: 10,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					Overflow:     core.Hidden,
					Background:   colSidebar,
				},
				Children: []core.Node{componentPreviewBanner(comp, false)},
			},
			core.View{
				Style: core.Style{
					FlexGrow:     1,
					MinWidth:     core.Pt(0),
					Background:   colSurface,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 10,
					Padding:      core.All(18),
					Gap:          10,
				},
				Children: metaRows,
			},
		},
	}

	// README card
	readmeCopyKey := "comp-readme:" + comp.ID
	readmeCopyLbl := l.tr("复制 README", "Copy README")
	if l.CopiedTarget() == readmeCopyKey {
		readmeCopyLbl = l.tr("已复制", "Copied")
	}

	readmeHeaderLeft := []core.Node{
		core.Icon{SVG: lucide.BookOpen(), Style: core.Style{Width: core.Pt(15), Height: core.Pt(15), Color: colSecondary}},
		core.Text{Content: "README.md", Style: core.Style{FontSize: 13.5, FontWeight: 600, Color: colText}},
	}
	if cs.ReadmeSource != "" {
		readmeHeaderLeft = append(readmeHeaderLeft, core.Text{
			Content: cs.ReadmeSource,
			Style:   core.Style{FontFamily: monoFont, FontSize: 11.5, Color: colMuted},
		})
	}
	if cs.ReadmeLoading {
		readmeHeaderLeft = append(readmeHeaderLeft, core.Text{
			Content: l.tr("正在同步上游 README…", "Syncing upstream README…"),
			Style:   core.Style{FontSize: 11.5, Color: colAccentText},
		})
	}

	readmeCard := core.View{
		TestID: "component-readme-card",
		Style: core.Style{
			Width:        core.Pct(100),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 10,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(10, 18),
					Background:     colSidebar,
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
					Gap:            12,
				},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: readmeHeaderLeft},
					outlineBtn("component-readme-copy", readmeCopyLbl, colBody, colFieldRim, 26, func() {
						l.CopySnippet(readmeCopyKey, cs.Readme)
					}),
				},
			},
			core.View{
				TestID:   "component-readme-body",
				Style:    core.Style{Padding: core.Symmetric(20, 24), Gap: 12},
				Children: renderReadmeBlocks(l, comp.ID, cs.Readme),
			},
		},
	}

	return core.View{
		TestID:   "view-component-detail",
		Style:    core.Style{Gap: 16},
		Children: []core.Node{backBar, header, hero, readmeCard},
	}
}

func renderReadmeBlocks(l *Launcher, compID, markdown string) []core.Node {
	blocks := parseMarkdownBlocks(markdown)
	if len(blocks) == 0 {
		return []core.Node{
			core.Text{
				Content: l.tr("暂无 README 内容。", "No README content available."),
				Style:   core.Style{FontSize: 13.5, Color: colMuted},
			},
		}
	}
	nodes := make([]core.Node, 0, len(blocks))
	for i, blk := range blocks {
		switch blk.Kind {
		case mdHeading:
			switch blk.Level {
			case 1:
				nodes = append(nodes, core.View{
					Style: core.Style{
						Padding:     core.Edges{Bottom: 8},
						Borders:     core.Edges{Bottom: 1},
						BorderColor: colRowBorder,
					},
					Children: []core.Node{
						core.Text{Content: blk.Text, Style: core.Style{FontSize: 19, FontWeight: 600, Color: colText}},
					},
				})
			case 2:
				nodes = append(nodes, core.Text{
					Content: blk.Text,
					Style:   core.Style{FontSize: 16, FontWeight: 600, Color: colText, Margin: core.Edges{Top: 6}},
				})
			default:
				nodes = append(nodes, core.Text{
					Content: blk.Text,
					Style:   core.Style{FontSize: 14, FontWeight: 600, Color: colText, Margin: core.Edges{Top: 4}},
				})
			}
		case mdParagraph:
			nodes = append(nodes, core.Text{
				Content: blk.Text,
				Style:   core.Style{FontSize: 13.5, LineHeight: 22, Color: colBody},
			})
		case mdCode:
			langLbl := blk.Lang
			if langLbl == "" {
				langLbl = "code"
			}
			codeKey := fmt.Sprintf("readme-code:%s:%d", compID, i)
			copyLbl := l.tr("复制", "Copy")
			if l.CopiedTarget() == codeKey {
				copyLbl = l.tr("已复制", "Copied")
			}
			codeText := blk.Text
			nodes = append(nodes, docCodeBlock(
				fmt.Sprintf("readme-copy-%d", i),
				langLbl,
				codeText,
				copyLbl,
				func() { l.CopySnippet(codeKey, codeText) },
			))
		case mdList:
			items := make([]core.Node, 0, len(blk.Items))
			for _, it := range blk.Items {
				items = append(items, core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
					Children: []core.Node{
						core.Text{Content: "•", Style: core.Style{FontSize: 14, FontWeight: 600, Color: colAccent, LineHeight: 21, FlexShrink: core.Shrink(0)}},
						core.Text{Content: it, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 13.5, LineHeight: 21, Color: colBody}},
					},
				})
			}
			nodes = append(nodes, core.View{Style: core.Style{Gap: 5, Padding: core.Edges{Left: 4}}, Children: items})
		case mdQuote:
			nodes = append(nodes, core.View{
				Style: core.Style{
					Padding:      core.Symmetric(8, 14),
					Background:   colField,
					Borders:      core.Edges{Left: 3},
					BorderColor:  colAccent,
					CornerRadius: 4,
				},
				Children: []core.Node{
					core.Text{Content: blk.Text, Style: core.Style{FontSize: 13, LineHeight: 20, Color: colSecondary}},
				},
			})
		case mdTable:
			rowNodes := make([]core.Node, 0, len(blk.Rows))
			for rIdx, row := range blk.Rows {
				bg := colSurface
				fw := core.FontWeight(400)
				fg := colBody
				if rIdx == 0 {
					bg = colSidebar
					fw = 600
					fg = colText
				}
				cells := make([]core.Node, 0, len(row))
				for _, cell := range row {
					cells = append(cells, core.Text{
						Content: cell,
						Style:   core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), FontSize: 12.5, FontWeight: fw, LineHeight: 19, Color: fg},
					})
				}
				rowBorder := core.Edges{}
				if rIdx > 0 {
					rowBorder = core.Edges{Top: 1}
				}
				rowNodes = append(rowNodes, core.View{
					Style: core.Style{
						Direction:   core.Row,
						Gap:         12,
						Padding:     core.Symmetric(8, 12),
						Background:  bg,
						Borders:     rowBorder,
						BorderColor: colRowBorder,
					},
					Children: cells,
				})
			}
			nodes = append(nodes, core.View{
				Style: core.Style{
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 6,
					Overflow:     core.Hidden,
				},
				Children: rowNodes,
			})
		case mdRule:
			nodes = append(nodes, core.View{Style: core.Style{Height: core.Pt(1), Background: colRowBorder}})
		}
	}
	return nodes
}
