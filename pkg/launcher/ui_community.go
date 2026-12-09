package launcher

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// communityGridBuilds tracks how many times the community showcase grid body is mounted (observed by tests to ensure download ticks never remount card images).
var communityGridBuilds atomic.Int64

// communityPageShell mounts the Community Apps / Games showcase with memoized chrome and grid scopes so download progress ticks, release probes, and toast updates never tear down or flicker card screenshots and icons.
func communityPageShell(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	chromeKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		cs := l.Community()
		return fmt.Sprintf("%v|%s|%s|%s|%v|%s|%d|%s|%s|%s|%v|%s",
			cx.Env().Dark(), l.Theme(), l.Language(), l.Mode(),
			cs.Loading, cs.AsOf, cs.AllCount,
			cs.Kind, cs.Group, cs.Platform, cs.NativeOnly, cs.Sort,
		)
	})

	gridKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		cs := l.Community()
		var b strings.Builder
		fmt.Fprintf(&b, "%v|%s|%s|%s|%v|%s|%d|",
			cx.Env().Dark(), l.Theme(), l.Language(), l.Mode(),
			cs.Loading, cs.Error, len(cs.Projects),
		)
		for _, p := range cs.Projects {
			b.WriteString(p.Slug)
			b.WriteByte(':')
			fmt.Fprintf(&b, "%d,", p.Stars)
		}
		return b.String()
	})

	return core.View{
		TestID: "view-community",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = chromeKey.Get()
				applyPalette(cx.Env().Dark())
				return communityChromeView(l, l.Community())
			}),
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = gridKey.Get()
				applyPalette(cx.Env().Dark())
				cs := l.Community()
				lang := l.Language()
				zh := lang != LanguageEN
				return communityGridBody(cx, rev, l, cs, lang, zh)
			}),
		},
	}
}

func communityChromeView(l *Launcher, cs CommunityState) core.Node {
	zh := l.Language() != LanguageEN
	isGameMode := l.Mode() == ModeGame

	pageTitle := l.tr("社区应用", "Community Apps")
	countFmtZH, countFmtEN := "%d 个应用", "%d apps"
	submitLbl := l.tr("提交应用", "Submit App")
	searchPlaceholder := l.tr("搜索社区应用名称、作者、仓库或描述...", "Search community apps, authors, repos...")
	if isGameMode {
		pageTitle = l.tr("社区游戏", "Community Games")
		countFmtZH, countFmtEN = "%d 款游戏", "%d games"
		submitLbl = l.tr("提交游戏", "Submit Game")
		searchPlaceholder = l.tr("搜索社区游戏名称、作者、仓库或描述...", "Search community games, authors, repos...")
	}

	titleKids := []core.Node{
		core.Text{Content: pageTitle, Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText}},
	}
	if cs.AllCount > 0 {
		titleKids = append(titleKids, badgePill(fmt.Sprintf(l.tr(countFmtZH, countFmtEN), cs.AllCount), colField, colSecondary, false))
	}
	sourceLabel := "awesomensgo.dev"
	if cs.AsOf != "" {
		sourceLabel = fmt.Sprintf("awesomensgo.dev · %s", cs.AsOf)
	}
	titleKids = append(titleKids, studioBtn("community-source-link", sourceLabel, lucide.ExternalLink, colClear, colAccentText, colClear, 26, 8, 12, 500, func() {
		l.OpenURL(awesomeNSGoSiteURL)
	}))

	refreshLbl := l.tr("刷新", "Refresh")
	if cs.Loading {
		refreshLbl = l.tr("同步中...", "Syncing...")
	}
	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 10}, Children: titleKids},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(0)},
				Children: []core.Node{
					outlineBtn("community-refresh-btn", refreshLbl, colBody, colFieldRim, 32, func() {
						l.RefreshCommunityProjects(true)
					}),
					primaryBtn("community-submit-btn", submitLbl, lucide.ExternalLink, 32, func() {
						l.OpenURL(awesomeNSGoSubmitURL)
					}),
				},
			},
		},
	}

	kindSpecs := [][2]string{
		{"all", l.tr("全部", "All")},
		{"go", "Go"},
		{"tsx", "TSX"},
	}
	kindBtns := make([]core.Node, 0, len(kindSpecs))
	for _, ks := range kindSpecs {
		k, lbl := ks[0], ks[1]
		bg, fg := colClear, colSecondary
		if cs.Kind == k {
			bg, fg = colTabActive, colActiveText
		}
		kindBtns = append(kindBtns, studioBtn("community-kind-"+k, lbl, nil, bg, fg, colClear, 28, 10, 12, 500, func() {
			l.SetCommunityKind(k)
		}))
	}

	filterKids := []core.Node{
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
			Children: []core.Node{
				textInputField("community-search-input", func() string { return l.Community().Query }, searchPlaceholder, false, func(v string) {
					l.SetCommunityQuery(v)
				}),
			},
		},
	}

	if !isGameMode {
		platOpts := []ui.Option[string]{
			{Value: "all", Label: l.tr("全部平台", "All Platforms")},
		}
		for _, pl := range []string{"mac", "win", "linux", "ios", "android", "web", "miniprogram"} {
			cnt := cs.PlatformCounts[pl]
			if cnt == 0 && cs.Platform != pl {
				continue
			}
			lbl := communityPlatformLabel(pl)
			if cnt > 0 {
				lbl = fmt.Sprintf("%s (%d)", lbl, cnt)
			}
			platOpts = append(platOpts, ui.Option[string]{Value: pl, Label: lbl})
		}
		filterKids = append(filterKids, ui.Select[string]{
			TestID:   "community-platform-select",
			Value:    func() string { return l.Community().Platform },
			Options:  platOpts,
			OnChange: func(v string) { l.SetCommunityPlatform(v) },
			Style: core.Style{
				Width:        core.Pt(138),
				Height:       core.Pt(34),
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 7,
				Color:        colText,
				FontSize:     12,
				FlexShrink:   core.Shrink(0),
			},
		})
	}

	if hostCommunityPlatform() != "" {
		nativeLbl := fmt.Sprintf(l.tr("仅 %s 原生", "%s Native"), hostPlatformDisplayName())
		filterKids = append(filterKids, core.View{
			TestID: "community-native-toggle",
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         8,
				Height:      core.Pt(34),
				Padding:     core.Symmetric(0, 10),
				Background:  colSurface,
				BorderWidth: 1,
				BorderColor: func() core.Color {
					if cs.NativeOnly {
						return core.RGBA(0x2563EB, 0.45)
					}
					return colCardBorder
				}(),
				CornerRadius: 7,
				FlexShrink:   core.Shrink(0),
			},
			Children: []core.Node{
				core.Text{
					Content: nativeLbl,
					Style: core.Style{FontSize: 12, FontWeight: 500, Color: func() core.Color {
						if cs.NativeOnly {
							return colActiveText
						}
						return colSecondary
					}()},
				},
				ui.Switch{
					TestID:   "community-native-switch",
					Checked:  func() bool { return l.Community().NativeOnly },
					Label:    nativeLbl,
					OnChange: func(on bool) { l.SetCommunityNativeOnly(on) },
				},
			},
		})
	}

	filterKids = append(filterKids,
		core.View{
			Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), Background: colSurface, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 7, FlexShrink: core.Shrink(0)},
			Children: kindBtns,
		},
		ui.Select[string]{
			TestID: "community-sort-select",
			Value:  func() string { return l.Community().Sort },
			Options: []ui.Option[string]{
				{Value: "stars", Label: l.tr("按热度排序", "Sort: Popular")},
				{Value: "newest", Label: l.tr("按最新加入", "Sort: Newest")},
				{Value: "name", Label: l.tr("按名称排序", "Sort: Name")},
			},
			OnChange: func(v string) { l.SetCommunitySort(v) },
			Style: core.Style{
				Width:        core.Pt(136),
				Height:       core.Pt(34),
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

	filterRow := core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
		Children: filterKids,
	}

	totalInKind := 0
	for _, n := range cs.GroupCounts {
		totalInKind += n
	}
	var chipNodes []core.Node
	if isGameMode {
		platOrder := []string{"all", "mac", "win", "linux", "web", "ios", "android", "miniprogram"}
		chipNodes = make([]core.Node, 0, len(platOrder))
		for _, pl := range platOrder {
			plat := pl
			cnt := totalInKind
			lbl := l.tr("全部平台", "All Platforms")
			if plat != "all" {
				cnt = cs.PlatformCounts[plat]
				if cnt == 0 && cs.Platform != plat {
					continue
				}
				lbl = communityPlatformLabel(plat)
			}
			active := cs.Platform == plat
			bg, fg, rim := colSurface, colSecondary, colCardBorder
			if active {
				bg, fg, rim = colTabActive, colActiveText, core.RGBA(0x2563EB, 0.40)
			}
			if cnt > 0 {
				lbl = fmt.Sprintf("%s %d", lbl, cnt)
			}
			chipNodes = append(chipNodes, studioBtn("community-platform-"+plat, lbl, nil, bg, fg, rim, 28, 10, 12, 500, func() {
				l.SetCommunityPlatform(plat)
			}))
		}
	} else {
		groupOrder := []string{"all", "dev", "agents", "ai", "system", "notes", "media", "network", "chat", "devices", "other"}
		chipNodes = make([]core.Node, 0, len(groupOrder))
		for _, g := range groupOrder {
			grp := g
			cnt := totalInKind
			if grp != "all" {
				cnt = cs.GroupCounts[grp]
				if cnt == 0 && cs.Group != grp {
					continue
				}
			}
			active := cs.Group == grp
			bg, fg, rim := colSurface, colSecondary, colCardBorder
			if active {
				bg, fg, rim = colTabActive, colActiveText, core.RGBA(0x2563EB, 0.40)
			}
			lbl := communityGroupLabel(grp, zh)
			if cnt > 0 {
				lbl = fmt.Sprintf("%s %d", lbl, cnt)
			}
			chipNodes = append(chipNodes, studioBtn("community-group-"+grp, lbl, nil, bg, fg, rim, 28, 10, 12, 500, func() {
				l.SetCommunityGroup(grp)
			}))
		}
	}
	groupBar := core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6},
		Children: chipNodes,
	}

	return core.View{
		Style:    core.Style{Gap: 14},
		Children: []core.Node{header, filterRow, groupBar},
	}
}

func communityGridBody(cx *core.Scope, rev *core.Signal[uint64], l *Launcher, cs CommunityState, lang Language, zh bool) core.Node {
	communityGridBuilds.Add(1)
	switch {
	case cs.Loading && cs.AllCount == 0:
		return core.View{
			TestID: "community-loading",
			Style: core.Style{
				Width:          core.Pct(100),
				Padding:        core.Symmetric(48, 24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            8,
				Background:     colSurface,
				BorderWidth:    1,
				BorderColor:    colCardBorder,
				CornerRadius:   10,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("正在从 awesome-nsgo 同步社区项目...", "Syncing community projects from awesome-nsgo..."), Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
				core.Text{Content: "github.com/yldm-tech/awesome-nsgo", Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colMuted}},
			},
		}
	case cs.Error != "" && cs.AllCount == 0:
		return core.View{
			TestID: "community-error",
			Style: core.Style{
				Width:          core.Pct(100),
				Padding:        core.Symmetric(36, 24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            10,
				Background:     colSurface,
				BorderWidth:    1,
				BorderColor:    colCardBorder,
				CornerRadius:   10,
			},
			Children: []core.Node{
				core.Text{Content: l.tr("拉取 awesome-nsgo 数据源失败", "Failed to load awesome-nsgo catalog"), Style: core.Style{FontSize: 14, FontWeight: 600, Color: colDanger}},
				core.Text{Content: cs.Error, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary}},
				primaryBtn("community-retry-btn", l.tr("重试", "Retry"), lucide.RefreshCw, 32, func() {
					l.RefreshCommunityProjects(true)
				}),
			},
		}
	case len(cs.Projects) == 0:
		return core.View{
			TestID: "community-empty",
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
				core.Text{Content: l.tr("没有匹配的社区项目", "No matching community projects"), Style: core.Style{FontSize: 14, FontWeight: 500, Color: colText}},
				outlineBtn("community-reset-filter-btn", l.tr("重置筛选", "Reset Filters"), colBody, colFieldRim, 30, func() {
					l.SetCommunityGroup("all")
					l.SetCommunityPlatform("all")
					l.SetCommunityNativeOnly(false)
					l.SetCommunityKind("all")
					l.SetCommunityQuery("")
				}),
			},
		}
	default:
		cards := make([]core.Node, 0, len(cs.Projects))
		for _, p := range cs.Projects {
			var actionNode core.Node
			if cx != nil && rev != nil {
				proj := p
				actionKey := core.NewMemo(cx, func() string {
					_ = rev.Get()
					return communityCardActionKey(l, proj, cx.Env().Dark())
				})
				actionNode = core.Dynamic(func(cx *core.Scope) core.Node {
					_ = actionKey.Get()
					applyPalette(cx.Env().Dark())
					return communityCardAction(l, l.Community(), proj)
				})
			} else {
				actionNode = communityCardAction(l, cs, p)
			}
			cards = append(cards, communityProjectCardWithAction(l, p, lang, zh, actionNode))
		}
		return core.View{
			TestID: "community-grid",
			Style: core.Style{
				Display:             core.DisplayGrid,
				Width:               core.Pct(100),
				GridTemplateColumns: "repeat(3, 1fr)",
				Gap:                 14,
			},
			Children: cards,
		}
	}
}

func communityCardActionKey(l *Launcher, proj CommunityProject, dark bool) string {
	cs := l.Community()
	if inst, ok := cs.InstalledBySlug[proj.Slug]; ok {
		return fmt.Sprintf("inst:%v:%s:%v", dark, l.Language(), inst.State)
	}
	if appPath, ok := cs.SystemApps[proj.Slug]; ok && appPath != "" {
		return fmt.Sprintf("sysapp:%v:%s:%s", dark, l.Language(), appPath)
	}
	if cs.DownloadingSlug == proj.Slug {
		return fmt.Sprintf("dl:%v:%s:%s:%d", dark, l.Language(), cs.DownloadStage, cs.DownloadPercent)
	}
	if proj.supportsHostPC() {
		rel, probed := cs.Releases[proj.Repo]
		if !probed || rel.Error != "" {
			return fmt.Sprintf("pc-unprobed:%v:%s", dark, l.Language())
		}
		if rel.HostAsset != nil {
			return fmt.Sprintf("pc-asset:%v:%s:%d", dark, l.Language(), rel.HostAsset.Size)
		}
	}
	return fmt.Sprintf("visit:%v:%s", dark, l.Language())
}

// communityDetailShell mounts the Community detail view with persistent hero screenshot and avatar so download progress updates only re-render the progress panel & action buttons.
func communityDetailShell(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	staticKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		cs := l.Community()
		tag := ""
		if cs.HasSelected {
			if rel, ok := cs.Releases[cs.Selected.Repo]; ok {
				tag = rel.Tag
			}
		}
		return fmt.Sprintf("%v|%s|%s|%s|%s",
			cx.Env().Dark(), l.Theme(), l.Language(), cs.SelectedSlug, tag,
		)
	})

	actionKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		cs := l.Community()
		p := cs.Selected
		instState := ""
		if inst, ok := cs.InstalledBySlug[p.Slug]; ok {
			instState = string(inst.State)
		}
		rel, probed := cs.Releases[p.Repo]
		var assetSize int64
		if rel.HostAsset != nil {
			assetSize = rel.HostAsset.Size
		}
		dlMatch := cs.DownloadingSlug == p.Slug
		dlPct, dlStage := 0, ""
		var dlBytes, dlTotal int64
		if dlMatch {
			dlPct = cs.DownloadPercent
			dlStage = cs.DownloadStage
			dlBytes = cs.DownloadBytes
			dlTotal = cs.DownloadTotal
		}
		return fmt.Sprintf("%v|%s|%s|%s|%s|%v|%s|%s|%d|%v|%s|%d|%d|%d|%s|%s",
			cx.Env().Dark(), l.Theme(), l.Language(),
			instState, cs.SystemApps[p.Slug], probed, rel.Tag, rel.Error, assetSize,
			dlMatch, dlStage, dlPct, dlBytes, dlTotal,
			cs.CloningSlug, l.CopiedTarget(),
		)
	})

	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = staticKey.Get()
		applyPalette(cx.Env().Dark())
		cs := l.Community()
		if !cs.HasSelected {
			return communityPageShell(cx, rev, l)
		}
		p := cs.Selected
		dynamicSection := core.Dynamic(func(cx *core.Scope) core.Node {
			_ = actionKey.Get()
			applyPalette(cx.Env().Dark())
			cur := l.Community()
			if !cur.HasSelected {
				return core.View{}
			}
			return communityDetailActionsAndProgress(l, cur, cur.Selected)
		})
		return communityDetailViewWithDynamic(l, cs, p, dynamicSection)
	})
}

func communityView(l *Launcher) core.Node {
	cs := l.Community()
	if cs.HasSelected {
		return communityDetailView(l, cs, cs.Selected)
	}
	lang := l.Language()
	zh := lang != LanguageEN
	return core.View{
		TestID: "view-community",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			communityChromeView(l, cs),
			communityGridBody(nil, nil, l, cs, lang, zh),
		},
	}
}

func communityAvatarTile(p CommunityProject, size core.Points) core.Node {
	if p.IconURL != "" {
		return core.View{
			Style: core.Style{
				Width:        core.Pt(size),
				Height:       core.Pt(size),
				CornerRadius: 7,
				Background:   colField,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				Overflow:     core.Hidden,
				FlexShrink:   core.Shrink(0),
			},
			Children: []core.Node{
				core.Image{
					Source:     core.Src(p.IconURL),
					ResizeMode: core.Cover,
					Style:      core.Style{Width: core.Pt(size), Height: core.Pt(size)},
				},
			},
		}
	}
	letter := "N"
	if len(p.Name) > 0 {
		letter = strings.ToUpper(string([]rune(p.Name)[0]))
	}
	palette := []core.Color{
		core.RGB(0x2563EB),
		core.RGB(0x7C3AED),
		core.RGB(0x059669),
		core.RGB(0xD97706),
		core.RGB(0xDC2626),
		core.RGB(0x0891B2),
	}
	var sum int
	for _, r := range p.Slug {
		sum += int(r)
	}
	bg := palette[sum%len(palette)]
	return core.View{
		Style: core.Style{
			Width:          core.Pt(size),
			Height:         core.Pt(size),
			CornerRadius:   7,
			Background:     bg,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.Shrink(0),
		},
		Children: []core.Node{
			core.Text{Content: letter, Style: core.Style{FontSize: core.Points(float64(size) * 0.46), FontWeight: 700, Color: colWhite}},
		},
	}
}

func communityProjectCardWithAction(l *Launcher, p CommunityProject, lang Language, zh bool, actionNode core.Node) core.Node {
	proj := p
	var shotNode core.Node
	if proj.ScreenshotURL != "" {
		shotNode = core.Image{
			Source:     core.Src(proj.ScreenshotURL),
			ResizeMode: core.Cover,
			Style:      core.Style{Width: core.Pct(100), Height: core.Pt(156)},
		}
	} else {
		shotNode = core.View{
			Style: core.Style{
				Width:          core.Pct(100),
				Height:         core.Pt(156),
				Background:     colSidebar,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{communityAvatarTile(proj, 44)},
		}
	}

	overlayKids := []core.Node{shotNode}
	if proj.Kind != "" {
		overlayKids = append(overlayKids, core.View{
			Style: core.Style{
				Position:     core.Absolute,
				Top:          core.Pt(8),
				Left:         core.Pt(8),
				Padding:      core.Symmetric(2, 7),
				CornerRadius: 4,
				Background:   core.RGBA(0x0B0D12, 0.78),
			},
			Children: []core.Node{
				core.Text{Content: strings.ToUpper(proj.Kind), Style: core.Style{FontFamily: monoFont, FontSize: 10, FontWeight: 600, Color: colWhite}},
			},
		})
	}
	if proj.Stars > 0 {
		overlayKids = append(overlayKids, core.View{
			Style: core.Style{
				Position:     core.Absolute,
				Top:          core.Pt(8),
				Right:        core.Pt(8),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				Padding:      core.Symmetric(2, 7),
				CornerRadius: 4,
				Background:   core.RGBA(0x0B0D12, 0.78),
			},
			Children: []core.Node{
				core.Icon{SVG: lucide.Star(), Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: core.RGB(0xFBBF24)}},
				core.Text{Content: fmt.Sprintf("%d", proj.Stars), Style: core.Style{FontFamily: monoFont, FontSize: 11, FontWeight: 600, Color: colWhite}},
			},
		})
	}

	platTags := make([]core.Node, 0, min(len(proj.Platforms), 4))
	for i, pl := range proj.Platforms {
		if i >= 4 {
			platTags = append(platTags, core.Text{
				Content: fmt.Sprintf("+%d", len(proj.Platforms)-4),
				Style:   core.Style{FontSize: 10, Color: colMuted},
			})
			break
		}
		platTags = append(platTags, core.View{
			Style: core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 4, Background: colField},
			Children: []core.Node{
				core.Text{Content: communityPlatformLabel(pl), Style: core.Style{FontSize: 10, Color: colSecondary}},
			},
		})
	}

	return core.View{
		TestID: "community-card-" + proj.Slug,
		Style: core.Style{
			MinWidth:     core.Pt(0),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 10,
			Overflow:     core.Hidden,
			Transition:   trCard,
			Hover:        cardHoverStyle(2),
		},
		Children: []core.Node{
			core.View{
				TestID: "community-card-open-" + proj.Slug,
				Style:  core.Style{Cursor: core.CursorPointer},
				OnPress: func(core.PressEvent) {
					l.OpenCommunityDetail(proj.Slug)
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Position:    core.Relative,
							Width:       core.Pct(100),
							Height:      core.Pt(156),
							Background:  colSidebar,
							Overflow:    core.Hidden,
							Borders:     core.Edges{Bottom: 1},
							BorderColor: colCardBorder,
						},
						Children: overlayKids,
					},
					core.View{
						Style: core.Style{Padding: core.Edges{Top: 12, Right: 14, Bottom: 8, Left: 14}, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
								Children: []core.Node{
									communityAvatarTile(proj, 30),
									core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
										Children: []core.Node{
											core.Text{Content: proj.Name, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: 600, Color: colText, TextOverflow: core.EllipsizeTail}},
											core.Text{Content: "@" + proj.Author + " · " + communityGroupLabel(proj.Group, zh), MaxLines: 1, Style: core.Style{FontSize: 11, Color: colMuted, TextOverflow: core.EllipsizeTail}},
										},
									},
								},
							},
							core.Text{
								Content:  proj.localizedSummary(lang),
								MaxLines: 2,
								Style:    core.Style{FontSize: 12, Color: colSecondary, LineHeight: 18, Height: core.Pt(36), TextOverflow: core.EllipsizeTail},
							},
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Edges{Top: 2, Right: 14, Bottom: 12, Left: 14}},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: platTags},
					actionNode,
				},
			},
		},
	}
}

func communityCardAction(l *Launcher, cs CommunityState, proj CommunityProject) core.Node {
	if inst, ok := cs.InstalledBySlug[proj.Slug]; ok {
		lbl := l.tr("打开", "Open")
		if l.Mode() == ModeGame {
			lbl = l.tr("启动", "Play")
		}
		bg, fg := core.RGBA(0x10B981, 0.14), colLive
		if inst.State == GameRunning {
			lbl = l.tr("停止", "Stop")
			bg, fg = colField, colText
		}
		return studioBtn("community-play-"+proj.Slug, lbl, lucide.Play, bg, fg, core.RGBA(0x10B981, 0.35), 26, 9, 11, 600, func() {
			l.TriggerGameAction(inst.Title)
		})
	}
	if appPath, ok := cs.SystemApps[proj.Slug]; ok && appPath != "" {
		return studioBtn("community-open-app-"+proj.Slug, l.tr("打开", "Open"), lucide.Play, core.RGBA(0x10B981, 0.14), colLive, core.RGBA(0x10B981, 0.35), 26, 9, 11, 600, func() {
			l.OpenSystemCommunityApp(proj.Slug)
		})
	}
	if cs.DownloadingSlug == proj.Slug {
		lbl := fmt.Sprintf(l.tr("下载 %d%%", "%d%%"), cs.DownloadPercent)
		if cs.DownloadStage == "resolving" {
			lbl = l.tr("解析中...", "Resolving...")
		} else if cs.DownloadStage == "installing" {
			lbl = l.tr("安装中...", "Installing...")
		}
		return badgePill(lbl, core.RGBA(0x2563EB, 0.14), colAccentText, true)
	}
	if proj.supportsHostPC() {
		rel, probed := cs.Releases[proj.Repo]
		if !probed || rel.HostAsset != nil || rel.Error != "" {
			lbl := l.tr("下载 PC 版", "Download")
			if probed && rel.HostAsset != nil && rel.HostAsset.Size > 0 {
				lbl = l.tr("下载 · ", "Download · ") + formatByteSize(rel.HostAsset.Size)
			}
			return studioBtn("community-download-"+proj.Slug, lbl, lucide.Download, colAccent, colWhite, colClear, 26, 9, 11, 600, func() {
				l.DownloadCommunityProject(proj.Slug)
			})
		}
	}
	return ghostBtn("community-open-url-"+proj.Slug, l.tr("访问", "Visit"), colAccentText, 24, func() {
		if proj.URL != "" {
			l.OpenURL(proj.URL)
		}
	})
}

func communityDetailActionsAndProgress(l *Launcher, cs CommunityState, p CommunityProject) core.Node {
	rel, probed := cs.Releases[p.Repo]
	inst, isInstalled := cs.InstalledBySlug[p.Slug]
	isDownloading := cs.DownloadingSlug == p.Slug

	actions := make([]core.Node, 0, 5)
	hasPrimary := false
	if isInstalled {
		playLbl := l.tr("打开应用", "Open App")
		if l.Mode() == ModeGame {
			playLbl = l.tr("启动游戏", "Play Now")
		}
		if inst.State == GameRunning {
			playLbl = l.tr("停止运行", "Stop")
		}
		actions = append(actions, primaryBtn("community-detail-play", playLbl, lucide.Play, 34, func() {
			l.TriggerGameAction(inst.Title)
		}))
		if l.Mode() == ModeGame {
			actions = append(actions, outlineBtn("community-detail-library", l.tr("在游戏库查看", "View in Library"), colText, colFieldRim, 34, func() {
				l.Navigate(ViewLibrary)
			}))
		} else if inst.Path != "" {
			instPath := inst.Path
			actions = append(actions, outlineBtn("community-detail-reveal", l.tr("在访达中显示", "Reveal in Finder"), colText, colFieldRim, 34, func() {
				l.RevealPath(filepath.Dir(instPath))
			}))
		}
		hasPrimary = true
	} else if appPath, ok := cs.SystemApps[p.Slug]; ok && appPath != "" {
		actions = append(actions, primaryBtn("community-detail-open-sysapp", l.tr("打开应用", "Open App"), lucide.Play, 34, func() {
			l.OpenSystemCommunityApp(p.Slug)
		}))
		actions = append(actions, outlineBtn("community-detail-reveal-sysapp", l.tr("在访达中显示", "Reveal in Finder"), colText, colFieldRim, 34, func() {
			l.RevealPath(filepath.Dir(appPath))
		}))
		hasPrimary = true
	} else if p.supportsHostPC() && (!probed || rel.HostAsset != nil || rel.Error != "") {
		dlLbl := fmt.Sprintf(l.tr("直接下载 %s 版", "Download for %s"), hostPlatformDisplayName())
		if probed && rel.HostAsset != nil {
			parts := []string{}
			if rel.Tag != "" {
				parts = append(parts, rel.Tag)
			}
			if rel.HostAsset.Size > 0 {
				parts = append(parts, formatByteSize(rel.HostAsset.Size))
			}
			if len(parts) > 0 {
				dlLbl = fmt.Sprintf("%s (%s)", dlLbl, strings.Join(parts, " · "))
			}
		}
		if isDownloading {
			dlLbl = fmt.Sprintf(l.tr("下载中 %d%%...", "Downloading %d%%..."), cs.DownloadPercent)
			if cs.DownloadStage == "resolving" {
				dlLbl = l.tr("正在查询发行版...", "Resolving release...")
			} else if cs.DownloadStage == "installing" {
				dlLbl = l.tr("正在安装到游戏库...", "Installing...")
			}
		}
		actions = append(actions, primaryBtn("community-detail-download", dlLbl, lucide.Download, 34, func() {
			l.DownloadCommunityProject(p.Slug)
		}))
		hasPrimary = true
	}
	if p.URL != "" {
		if !hasPrimary {
			actions = append(actions, primaryBtn("community-detail-homepage", l.tr("打开项目主页", "Open Homepage"), lucide.ExternalLink, 34, func() {
				l.OpenURL(p.URL)
			}))
		} else {
			actions = append(actions, outlineBtn("community-detail-homepage", l.tr("打开项目主页", "Open Homepage"), colText, colFieldRim, 34, func() {
				l.OpenURL(p.URL)
			}))
		}
	}
	if p.Repo != "" {
		repoURL := "https://github.com/" + p.Repo
		actions = append(actions, outlineBtn("community-detail-github", "GitHub", colText, colFieldRim, 34, func() {
			l.OpenURL(repoURL)
		}))
		cloneLbl := l.tr("克隆并导入工作台", "Clone & Import")
		if cs.CloningSlug == p.Slug {
			cloneLbl = l.tr("克隆中...", "Cloning...")
		}
		actions = append(actions, studioBtn("community-detail-clone", cloneLbl, lucide.GitBranch, colBtn, colText, colBtnRim, 34, 12, 13, 500, func() {
			l.CloneCommunityProject(p.Slug)
		}))
		copyLbl := l.tr("复制仓库地址", "Copy Repo")
		if l.CopiedTarget() == "community-repo-"+p.Slug {
			copyLbl = l.tr("已复制", "Copied")
		}
		actions = append(actions, outlineBtn("community-detail-copy", copyLbl, colSecondary, colFieldRim, 34, func() {
			l.CopySnippet("community-repo-"+p.Slug, repoURL)
		}))
	}

	var kids []core.Node
	if isDownloading {
		pct := float32(cs.DownloadPercent)
		stageTxt := fmt.Sprintf(l.tr("正在下载 %s PC 发行版 · %d%%", "Downloading %s PC release · %d%%"), hostPlatformDisplayName(), cs.DownloadPercent)
		if cs.DownloadTotal > 0 {
			stageTxt = fmt.Sprintf(l.tr("正在下载 · %d%% (%s / %s)", "Downloading · %d%% (%s / %s)"), cs.DownloadPercent, formatByteSize(cs.DownloadBytes), formatByteSize(cs.DownloadTotal))
		}
		if cs.DownloadStage == "resolving" {
			stageTxt = l.tr("正在查询最新 GitHub 发行版...", "Resolving latest GitHub release...")
		} else if cs.DownloadStage == "installing" {
			stageTxt = l.tr("下载完成，正在安装到本地游戏库...", "Download complete, installing to Game Library...")
		}
		kids = append(kids, core.View{
			TestID: "community-detail-download-progress",
			Style: core.Style{
				Width:        core.Pct(100),
				Padding:      core.Symmetric(10, 14),
				Gap:          8,
				Background:   core.RGBA(0x2563EB, 0.08),
				BorderWidth:  1,
				BorderColor:  core.RGBA(0x2563EB, 0.30),
				CornerRadius: 8,
			},
			Children: []core.Node{
				core.Text{Content: stageTxt, Style: core.Style{FontSize: 12, FontWeight: 500, Color: colAccentText}},
				ui.Progress{
					Value: func() float32 { return pct },
					Label: l.tr("下载进度", "Download progress"),
					Style: core.Style{Width: core.Pct(100)},
				},
			},
		})
	} else if !isInstalled && cs.SystemApps[p.Slug] == "" && p.supportsHostPC() && probed && rel.Error == "" && rel.HostAsset == nil {
		hint := fmt.Sprintf(l.tr("该仓库暂未发布 %s 预编译 PC 安装包，可点击「克隆并导入工作台」直接本地运行。", "No prebuilt %s package published yet; use Clone & Import to run locally."), hostPlatformDisplayName())
		kids = append(kids, core.View{
			Style: core.Style{
				Width:        core.Pct(100),
				Padding:      core.Symmetric(8, 12),
				Background:   colField,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 6,
			},
			Children: []core.Node{
				core.Text{Content: hint, Style: core.Style{FontSize: 12, Color: colSecondary}},
			},
		})
	}
	kids = append(kids, core.View{
		Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10, Padding: core.Edges{Top: 4}},
		Children: actions,
	})
	return core.View{Style: core.Style{Gap: 12}, Children: kids}
}

func communityDetailView(l *Launcher, cs CommunityState, p CommunityProject) core.Node {
	return communityDetailViewWithDynamic(l, cs, p, communityDetailActionsAndProgress(l, cs, p))
}

func communityDetailViewWithDynamic(l *Launcher, cs CommunityState, p CommunityProject, dynamicSection core.Node) core.Node {
	zh := l.Language() != LanguageEN
	lang := l.Language()
	rel := cs.Releases[p.Repo]

	metaBadges := []core.Node{
		badgePill(communityGroupLabel(p.Group, zh), colField, colBody, false),
	}
	if p.Kind != "" {
		metaBadges = append(metaBadges, badgePill(strings.ToUpper(p.Kind), core.RGBA(0x2563EB, 0.14), colAccentText, true))
	}
	if p.Stars > 0 {
		metaBadges = append(metaBadges, badgePill(fmt.Sprintf("★ %d", p.Stars), core.RGBA(0xF59E0B, 0.14), colWarn, true))
	}
	if rel.Tag != "" {
		metaBadges = append(metaBadges, badgePill(rel.Tag, core.RGBA(0x10B981, 0.14), colLive, true))
	}
	if p.License != "" {
		metaBadges = append(metaBadges, badgePill(p.License, colField, colSecondary, true))
	}
	if p.Released != "" {
		metaBadges = append(metaBadges, badgePill(l.tr("更新于 ", "Updated ")+p.Released, colField, colMuted, true))
	}

	platNodes := make([]core.Node, 0, len(p.Platforms))
	for _, pl := range p.Platforms {
		platNodes = append(platNodes, badgePill(communityPlatformLabel(pl), colField, colBody, false))
	}

	var heroShot core.Node
	if p.ScreenshotURL != "" {
		heroShot = core.View{
			Style: core.Style{
				Width:        core.Pct(100),
				Height:       core.Pt(380),
				CornerRadius: 10,
				Background:   colSidebar,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				Overflow:     core.Hidden,
			},
			Children: []core.Node{
				core.Image{
					Source:     core.Src(p.ScreenshotURL),
					ResizeMode: core.Contain,
					Style:      core.Style{Width: core.Pct(100), Height: core.Pt(380)},
				},
			},
		}
	}

	detailCardKids := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14},
			Children: []core.Node{
				communityAvatarTile(p, 52),
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 6},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Wrap: core.Wrap, Gap: 10},
							Children: []core.Node{
								core.Text{Content: p.Name, Style: core.Style{FontSize: 22, FontWeight: 700, Color: colText}},
								core.Text{Content: "@" + p.Author, Style: core.Style{FontSize: 13, Color: colMuted}},
							},
						},
						core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: metaBadges},
					},
				},
			},
		},
		core.Text{
			Content: p.localizedDescription(lang),
			Style:   core.Style{FontSize: 14, Color: colBody, LineHeight: 22},
		},
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
			Children: append([]core.Node{
				core.Text{Content: l.tr("支持平台：", "Platforms:"), Style: core.Style{FontSize: 12, Color: colMuted}},
			}, platNodes...),
		},
		dynamicSection,
	}

	contentKids := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
			Children: []core.Node{
				studioBtn("community-detail-back", l.tr("返回社区项目", "Back to Community"), lucide.ArrowLeft, colSurface, colBody, colCardBorder, 32, 12, 13, 500, func() {
					l.CloseCommunityDetail()
				}),
				studioBtn("community-detail-awesomensgo", "awesomensgo.dev/apps/"+p.Slug, lucide.ExternalLink, colClear, colAccentText, colClear, 28, 8, 12, 500, func() {
					l.OpenURL(awesomeNSGoSiteURL + "/apps/" + p.Slug)
				}),
			},
		},
		core.View{
			Style: core.Style{
				Width:        core.Pct(100),
				Padding:      core.All(20),
				Gap:          16,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 10,
			},
			Children: detailCardKids,
		},
	}
	if heroShot != nil {
		contentKids = append(contentKids, heroShot)
	}

	return core.View{
		TestID:   "view-community-detail",
		Style:    core.Style{Gap: 14},
		Children: contentKids,
	}
}
