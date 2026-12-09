package launcher

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func communityView(l *Launcher) core.Node {
	cs := l.Community()
	if cs.HasSelected {
		return communityDetailView(l, cs.Selected, cs.CloningSlug)
	}
	zh := l.Language() != LanguageEN
	lang := l.Language()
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

	// Header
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

	// Filter bar: Search + Language segmented control + Sort select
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

	filterRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					textInputField("community-search-input", func() string { return l.Community().Query }, searchPlaceholder, false, func(v string) {
						l.SetCommunityQuery(v)
					}),
				},
			},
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
					Width:        core.Pt(148),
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
		},
	}

	// Mode-specific filter chips: Platform chips in Game mode, App category chips in App mode.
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

	// Body: Loading / Error / Empty / 3-column Showcase Grid
	var body core.Node
	switch {
	case cs.Loading && cs.AllCount == 0:
		body = core.View{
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
		body = core.View{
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
		body = core.View{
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
					l.SetCommunityKind("all")
					l.SetCommunityQuery("")
				}),
			},
		}
	default:
		cards := make([]core.Node, 0, len(cs.Projects))
		for _, p := range cs.Projects {
			cards = append(cards, communityProjectCard(l, p, lang, zh))
		}
		body = core.View{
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

	return core.View{
		TestID:   "view-community",
		Style:    core.Style{Gap: 14},
		Children: []core.Node{header, filterRow, groupBar, body},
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

func communityProjectCard(l *Launcher, p CommunityProject, lang Language, zh bool) core.Node {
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
			Cursor:       core.CursorPointer,
			Transition:   trCard,
			Hover:        cardHoverStyle(2),
			Active:       cardPressStyle(),
		},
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
				Style: core.Style{Padding: core.Symmetric(12, 14), Gap: 8},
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
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Edges{Top: 2}},
						Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: platTags},
							ghostBtn("community-open-url-"+proj.Slug, l.tr("访问", "Visit"), colAccentText, 24, func() {
								if proj.URL != "" {
									l.OpenURL(proj.URL)
								}
							}),
						},
					},
				},
			},
		},
	}
}

func communityDetailView(l *Launcher, p CommunityProject, cloningSlug string) core.Node {
	zh := l.Language() != LanguageEN
	lang := l.Language()

	metaBadges := []core.Node{
		badgePill(communityGroupLabel(p.Group, zh), colField, colBody, false),
	}
	if p.Kind != "" {
		metaBadges = append(metaBadges, badgePill(strings.ToUpper(p.Kind), core.RGBA(0x2563EB, 0.14), colAccentText, true))
	}
	if p.Stars > 0 {
		metaBadges = append(metaBadges, badgePill(fmt.Sprintf("★ %d", p.Stars), core.RGBA(0xF59E0B, 0.14), colWarn, true))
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

	actions := make([]core.Node, 0, 4)
	if p.URL != "" {
		actions = append(actions, primaryBtn("community-detail-homepage", l.tr("打开项目主页", "Open Homepage"), lucide.ExternalLink, 34, func() {
			l.OpenURL(p.URL)
		}))
	}
	if p.Repo != "" {
		repoURL := "https://github.com/" + p.Repo
		actions = append(actions, outlineBtn("community-detail-github", "GitHub", colText, colFieldRim, 34, func() {
			l.OpenURL(repoURL)
		}))
		cloneLbl := l.tr("克隆并导入工作台", "Clone & Import")
		if cloningSlug == p.Slug {
			cloneLbl = l.tr("克隆中...", "Cloning...")
		}
		actions = append(actions, studioBtn("community-detail-clone", cloneLbl, lucide.Download, colBtn, colText, colBtnRim, 34, 12, 13, 500, func() {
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
			Children: []core.Node{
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
				core.View{
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10, Padding: core.Edges{Top: 4}},
					Children: actions,
				},
			},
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
