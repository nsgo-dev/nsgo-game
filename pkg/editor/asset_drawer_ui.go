package editor

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

type versionedAssetSnap struct {
	key  assetDrawerRailKey
	snap AssetDrawerSnapshot
}

type versionedAssetItem struct {
	key  assetDrawerRailKey
	item AssetDrawerItem
	ok   bool
}

func newAssetSnapMemo(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) *core.Memo[versionedAssetSnap] {
	keyMemo := core.NewMemo(cx, func() assetDrawerRailKey {
		_ = rev.Get()
		return ed.assetDrawerRailKey()
	})
	return core.NewMemoFunc(cx, func() versionedAssetSnap {
		k := keyMemo.Get()
		return versionedAssetSnap{key: k, snap: ed.AssetDrawerSnapshot()}
	}, func(a, b versionedAssetSnap) bool {
		return a.key == b.key
	})
}

// newAssetThumbRevMemo follows the thumbnails finishing off the UI goroutine, which assetDrawerRailKey leaves out.
func newAssetThumbRevMemo(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) *core.Memo[uint64] {
	return core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.thumbReadyRev.Load()
	})
}

// newAssetDrawerItemMemo follows it as its thumbnail finishes, so a view redraws the picture and the text derived from it in place rather than rebuilding around them.
func newAssetDrawerItemMemo(cx *core.Scope, ed *Editor, thumbRev *core.Memo[uint64], it AssetDrawerItem) *core.Memo[AssetDrawerItem] {
	return core.NewMemoFunc(cx, func() AssetDrawerItem {
		_ = thumbRev.Get()
		if cur, ok := ed.assetDrawerItem(it.Path); ok {
			return cur
		}
		return it
	}, sameAssetDrawerThumb)
}

func sanitizeAssetTestID(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// LeftRailSwitchView renders the Scene / Assets segmented switch at the top of the left rail,
// matching docs/design/editor/Assets.dc.html screen 1 with Spec.dc.html tokens.
func LeftRailSwitchView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	sceneTabRef := &core.Ref{}
	if ed.focus.ctrl != nil {
		ed.focus.ctrl.registerCandidate(cx, RegionSceneTree, sceneTabRef, nil)
	}
	modeBtn := func(testID, label string, mode LeftRailMode) core.Node {
		var ref *core.Ref
		if mode == LeftRailScene {
			ref = sceneTabRef
		}
		return base.Radio{
			Ref:    ref,
			TestID: testID,
			Label:  label,
			Checked: func() bool {
				_ = rev.Get()
				return ed.LeftRailMode() == mode
			},
			OnChange: func(checked bool) {
				if checked {
					ed.SetLeftRailMode(mode)
				}
			},
			StyleFunc: func() core.Style {
				_ = rev.Get()
				cur := ed.Palette(cx)
				active := ed.LeftRailMode() == mode
				bg := core.Transparent
				if active {
					bg = cur.LineRaised
				}
				return core.Style{
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					Height:         core.Pt(specRowHeight),
					MinHeight:      core.Pt(specRowHeight),
					MinWidth:       core.Pt(specRowHeight),
					CornerRadius:   specRadiusControl,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     bg,
					Cursor:         core.CursorPointer,
					FocusVisible:   cur.FocusRing(2),
				}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						_ = rev.Get()
						cur := ed.Palette(cx)
						col := cur.TextFaint
						if ed.LeftRailMode() == mode {
							col = cur.TextPrimary
						}
						return core.Style{
							FontSize:   12,
							FontWeight: 500,
							Color:      col,
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "left-rail-switch",
		StyleFunc: func() core.Style {
			cur := ed.Palette(cx)
			return core.Style{
				Height:      core.Pt(specHeaderHeight),
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Padding:     core.Symmetric(0, specSpace8),
				Background:  cur.Bg,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: cur.Line,
			}
		},
		Children: []core.Node{
			base.RadioGroup{
				TestID: "left-rail-mode-group",
				Label:  ed.T("region.sceneTree"),
				StyleFunc: func() core.Style {
					cur := ed.Palette(cx)
					return core.Style{
						FlexGrow:     1,
						Direction:    core.Row,
						Gap:          2,
						Padding:      core.All(3),
						CornerRadius: specRadiusButton,
						Background:   cur.Raised,
						BorderWidth:  1,
						BorderColor:  cur.LineRaised,
					}
				},
				Children: []core.Node{
					modeBtn("rail-mode-scene", ed.T("assetDrawer.modeScene"), LeftRailScene),
					modeBtn("rail-mode-assets", ed.T("assetDrawer.modeAssets"), LeftRailAssets),
				},
			},
		},
	}
}

// AssetsLeftRailView renders the 232 pt left rail when Assets mode is active:
// Scene / Assets switch, FOLDERS with counts, SHOW ONLY filters with counts, and a drop zone.
func AssetsLeftRailView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	snapMemo := newAssetSnapMemo(cx, ed, rev)

	body := core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		selectedRowFill := ui.Alpha(p.Accent.Fg, 0.14)
		snap := snapMemo.Get().snap
		folderRows := make([]core.Node, 0, len(snap.Folders))
		for _, f := range snap.Folders {
			folder := f
			selected := snap.ActiveFolder == folder.Path
			id := "asset-folder-all"
			if folder.Path != "" {
				id = "asset-folder-" + sanitizeAssetTestID(folder.Path)
			}
			var bg core.Color
			fg := p.TextMuted
			if selected {
				bg = selectedRowFill
				fg = p.TextPrimary
			}
			folderRows = append(folderRows, core.View{
				TestID: id,
				Role:   core.RoleButton,
				Label:  fmt.Sprintf("%s (%d)", folder.Label, folder.Count),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(28),
					Gap:          8,
					Padding:      core.Edges{Left: core.Points(8 + folder.Depth*14), Right: 8},
					CornerRadius: 6,
					Background:   bg,
					FocusVisible: p.FocusRing(-2),
				},
				OnPress: func(core.PressEvent) {
					ed.SetAssetDrawerFolder(folder.Path)
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.Folder(),
						Style: core.Style{
							Width:      core.Pt(14),
							Height:     core.Pt(14),
							FlexShrink: core.NoShrink,
							Color:      fg,
						},
					},
					core.Text{
						Content:  folder.Label,
						MaxLines: 1,
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							FontSize:   12.5,
							Color:      fg,
						},
					},
					core.Text{
						TestID:  id + "-count",
						Content: fmt.Sprintf("%d", folder.Count),
						Style: core.Style{
							FontSize:   11,
							Color:      p.TextFaint,
							FlexShrink: core.NoShrink,
						},
					},
				},
			})
		}

		type filterSpec struct {
			id    string
			key   AssetStatusFilter
			label string
			count int
			color core.Color
		}
		filters := []filterSpec{
			{"asset-filter-unused", AssetFilterUnused, ed.T("assetDrawer.filterUnused"), snap.Counts.Unused, p.TextFaint},
			{"asset-filter-missing", AssetFilterMissing, ed.T("assetDrawer.filterMissing"), snap.Counts.Missing, p.Removed.Fg},
			{"asset-filter-generated", AssetFilterGenerated, ed.T("assetDrawer.filterGenerated"), snap.Counts.Generated, p.Agent.Fg},
			{"asset-filter-proposed", AssetFilterProposed, ed.T("assetDrawer.filterProposed"), snap.Counts.Proposed, p.Added.Fg},
		}
		filterRows := make([]core.Node, 0, len(filters))
		for _, fl := range filters {
			f := fl
			active := snap.ActiveStatus == f.key
			var bg core.Color
			fg := p.TextMuted
			if active {
				bg = selectedRowFill
				fg = p.TextPrimary
			}
			filterRows = append(filterRows, core.View{
				TestID: f.id,
				Role:   core.RoleButton,
				Label:  fmt.Sprintf("%s (%d)", f.label, f.count),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(28),
					Gap:          8,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   bg,
					FocusVisible: p.FocusRing(-2),
				},
				OnPress: func(core.PressEvent) {
					ed.ToggleAssetDrawerStatusFilter(f.key)
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(10),
							Height:       core.Pt(10),
							FlexShrink:   core.NoShrink,
							CornerRadius: 3,
							BorderWidth:  1.5,
							BorderColor:  f.color,
						},
					},
					core.Text{
						Content:  f.label,
						MaxLines: 1,
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							FontSize:   12.5,
							Color:      fg,
						},
					},
					core.Text{
						TestID:  f.id + "-count",
						Content: fmt.Sprintf("%d", f.count),
						Style: core.Style{
							FontSize:   11,
							Color:      p.TextFaint,
							FlexShrink: core.NoShrink,
						},
					},
				},
			})
		}

		return core.View{
			Style: core.Style{FlexGrow: 1, Gap: 4},
			Children: []core.Node{
				core.Text{
					Content: ed.T("assetDrawer.sectionFolders"),
					Style: core.Style{
						Padding:    core.Edges{Top: 12, Left: 14, Right: 14, Bottom: 4},
						FontSize:   11,
						FontWeight: 600,
						Color:      p.TextFaint,
					},
				},
				core.View{
					Style:    core.Style{Padding: core.Symmetric(0, 6), Gap: 2},
					Children: folderRows,
				},
				core.Text{
					Content: ed.T("assetDrawer.sectionShowOnly"),
					Style: core.Style{
						Padding:    core.Edges{Top: 16, Left: 14, Right: 14, Bottom: 4},
						FontSize:   11,
						FontWeight: 600,
						Color:      p.TextFaint,
					},
				},
				core.View{
					Style:    core.Style{Padding: core.Symmetric(0, 6), Gap: 2},
					Children: filterRows,
				},
			},
		}
	})

	return core.View{
		TestID: "assets-left-rail",
		Role:   core.RoleRegion,
		Label:  ed.T("assetDrawer.leftRailLabel"),
		OnFileDrop: func(uris []string) {
			_, err := ed.ImportAssetFiles(uris)
			ed.report(err)
		},
		StyleFunc: func() core.Style {
			p := ed.Palette(cx)
			return dockedStyle(cx, core.Style{
				Width:       core.Pt(232),
				FlexShrink:  core.NoShrink,
				Background:  p.Bg,
				Borders:     core.Edges{Right: 1},
				BorderColor: p.Line,
				MinHeight:   core.Pt(0),
				Overflow:    core.Hidden,
			})
		},
		Children: []core.Node{
			LeftRailSwitchView(cx, ed, rev),
			ui.ScrollView{
				Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				EdgeColor: func() core.Color { return ed.Palette(cx).Bg },
				Children:  []core.Node{body},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				p := ed.Palette(cx)
				return core.View{
					TestID: "assets-drop-zone",
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Margin:       core.All(12),
						Padding:      core.Symmetric(10, 10),
						CornerRadius: 12,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
						Background:   p.Panel,
					},
					Children: []core.Node{
						core.SVGView{
							SVG: lucide.Upload(),
							Style: core.Style{
								Width:      core.Pt(16),
								Height:     core.Pt(16),
								FlexShrink: core.NoShrink,
								Color:      p.TextFaint,
							},
						},
						core.Text{
							Content: ed.T("assetDrawer.dropHint"),
							Style: core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								FontSize:   11.5,
								Color:      p.TextFaint,
							},
						},
					},
				}
			}),
		},
	}
}

// AssetDrawerView renders the bottom asset drawer below the viewport in Assets mode:
// kind tabs, name/path filter, sort toggle, Import & Generate actions, asset cards (draggable to the viewport),
// empty states, and the "N assets · M shown" + missing-problem footer.
func AssetDrawerView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	snapMemo := newAssetSnapMemo(cx, ed, rev)
	thumbRev := newAssetThumbRevMemo(cx, ed, rev)

	kindBtn := func(testID, label string, kind AssetDrawerKind) core.Node {
		return core.View{
			TestID: testID,
			Role:   core.RoleButton,
			Label:  label,
			StyleFunc: func() core.Style {
				_ = rev.Get()
				p := ed.Palette(cx)
				var bg core.Color
				if ed.AssetDrawerKind() == kind {
					bg = p.LineRaised
				}
				return core.Style{
					Height:         core.Pt(24),
					Padding:        core.Symmetric(0, 7),
					CornerRadius:   6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     bg,
					FocusVisible:   p.FocusRing(2),
				}
			},
			OnPress: func(core.PressEvent) {
				ed.SetAssetDrawerKind(kind)
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						_ = rev.Get()
						p := ed.Palette(cx)
						col := p.TextFaint
						if ed.AssetDrawerKind() == kind {
							col = p.TextPrimary
						}
						return core.Style{
							FontSize:   12,
							FontWeight: 500,
							Color:      col,
						}
					},
				},
			},
		}
	}

	header := core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		return core.View{
			TestID: "asset-drawer-header",
			Style: core.Style{
				Height:      core.Pt(44),
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         8,
				Padding:     core.Symmetric(0, 12),
				Background:  p.Panel,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("assetDrawer.sectionAssets"),
					Style: core.Style{
						FontSize:   11,
						FontWeight: 600,
						Color:      p.TextFaint,
						FlexShrink: core.NoShrink,
					},
				},
				core.View{
					Style: core.Style{
						Direction:    core.Row,
						Gap:          2,
						Padding:      core.All(3),
						CornerRadius: 8,
						Background:   p.Raised,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
						FlexShrink:   core.NoShrink,
					},
					Children: []core.Node{
						kindBtn("asset-kind-all", ed.T("assetDrawer.kindAll"), AssetKindAll),
						kindBtn("asset-kind-sprites", ed.T("assetDrawer.kindSprites"), AssetKindSprites),
						kindBtn("asset-kind-tiles", ed.T("assetDrawer.kindTiles"), AssetKindTiles),
						kindBtn("asset-kind-models", ed.T("assetDrawer.kindModels"), AssetKindModels),
						kindBtn("asset-kind-materials", ed.T("assetDrawer.kindMaterials"), AssetKindMaterials),
						kindBtn("asset-kind-particles", ed.T("assetDrawer.kindParticles"), AssetKindParticles),
						kindBtn("asset-kind-prefabs", ed.T("assetDrawer.kindPrefabs"), AssetKindPrefabs),
						kindBtn("asset-kind-audio", ed.T("assetDrawer.kindAudio"), AssetKindAudio),
						kindBtn("asset-kind-fonts", ed.T("assetDrawer.kindFonts"), AssetKindFonts),
					},
				},
				core.View{
					Style: core.Style{
						FlexGrow:     1,
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(96),
						Height:       core.Pt(30),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          6,
						Padding:      core.Symmetric(0, 8),
						CornerRadius: 8,
						Background:   p.Raised,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
					},
					Children: []core.Node{
						core.SVGView{
							SVG: lucide.Search(),
							Style: core.Style{
								Width:      core.Pt(13),
								Height:     core.Pt(13),
								FlexShrink: core.NoShrink,
								Color:      p.TextFaint,
							},
						},
						ui.Input{
							TestID:      "asset-drawer-search",
							Label:       ed.T("assetDrawer.searchLabel"),
							Placeholder: ed.T("assetDrawer.searchPlaceholder"),
							Style: core.Style{
								FlexGrow:    1,
								FlexShrink:  core.Shrink(1),
								MinWidth:    core.Pt(0),
								Height:      core.Pt(26),
								BorderWidth: 0,
								Background:  p.Raised,
								Color:       p.TextSecondary,
								FontSize:    12,
							},
							Value: func() string {
								_ = rev.Get()
								return ed.AssetDrawerQuery()
							},
							OnChange: func(v string) {
								ed.SetAssetDrawerQuery(v)
							},
						},
					},
				},
				ui.Button{
					TestID:  "asset-drawer-sort",
					Icon:    lucide.ArrowUpDown,
					Variant: ui.ButtonGhost,
					Size:    ui.SizeSmall,
					LabelFunc: func() string {
						_ = rev.Get()
						if ed.AssetDrawerSort() == AssetSortRecent {
							return ed.T("assetDrawer.sortRecent")
						}
						return ed.T("assetDrawer.sortName")
					},
					Tint: func() core.Color { return p.TextMuted },
					Style: core.Style{
						Background:   p.Raised,
						Width:        core.Pt(30),
						Height:       core.Pt(30),
						CornerRadius: 8,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
						FlexShrink:   core.NoShrink,
					},
					OnPress: func() {
						if ed.AssetDrawerSort() == AssetSortRecent {
							ed.SetAssetDrawerSort(AssetSortName)
						} else {
							ed.SetAssetDrawerSort(AssetSortRecent)
						}
					},
				},
				ui.Button{
					TestID:  "asset-drawer-import",
					Icon:    lucide.Upload,
					Text:    ed.T("assetDrawer.import"),
					Label:   ed.T("assetDrawer.importLabel"),
					Variant: ui.ButtonGhost,
					Size:    ui.SizeSmall,
					Tint:    func() core.Color { return p.TextSecondary },
					TextStyle: core.Style{
						FontSize:   12,
						FontWeight: 500,
						Color:      p.TextSecondary,
					},
					Style: core.Style{
						Background:   p.LineRaised,
						Height:       core.Pt(30),
						CornerRadius: 8,
						Padding:      core.Symmetric(0, 12),
						FlexShrink:   core.NoShrink,
					},
					OnPress: func() {
						ed.TriggerAssetImport()
					},
				},
				ui.Button{
					TestID:  "asset-drawer-generate",
					Icon:    lucide.Sparkles,
					Text:    ed.T("assetDrawer.generate"),
					Label:   ed.T("assetDrawer.generateLabel"),
					Variant: ui.ButtonGhost,
					Size:    ui.SizeSmall,
					Tint:    func() core.Color { return p.Agent.Fg },
					TextStyle: core.Style{
						FontSize:   12,
						FontWeight: 500,
						Color:      p.TextSecondary,
					},
					Style: core.Style{
						Background:   p.LineRaised,
						Height:       core.Pt(30),
						CornerRadius: 8,
						Padding:      core.Symmetric(0, 12),
						FlexShrink:   core.NoShrink,
					},
					OnPress: func() {
						ed.TriggerAssetGenerate()
					},
				},
				core.Dynamic(func(cx *core.Scope) core.Node {
					_ = rev.Get()
					cp := ed.Palette(cx)
					collapsed := ed.AssetDrawerCollapsed()
					icon := lucide.ChevronDown
					label := ed.T("assetDrawer.collapse")
					if collapsed {
						icon = lucide.ChevronUp
						label = ed.T("assetDrawer.expand")
					}
					return ui.Button{
						TestID:  "asset-drawer-collapse",
						Icon:    icon,
						Label:   label,
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						Tint:    func() core.Color { return cp.TextMuted },
						Style: core.Style{
							Background:   cp.Raised,
							Width:        core.Pt(30),
							Height:       core.Pt(30),
							CornerRadius: 8,
							BorderWidth:  1,
							BorderColor:  cp.LineRaised,
							FlexShrink:   core.NoShrink,
						},
						OnPress: func() {
							ed.SetAssetDrawerCollapsed(!ed.AssetDrawerCollapsed())
						},
					}
				}),
			},
		}
	})

	gridBody := core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		snap := snapMemo.Get().snap
		var children []core.Node

		if snap.ProposedCount > 0 {
			children = append(children, proposedImportBanner(ed, snap.ProposedCount, p))
		}

		if len(snap.VisibleItems) == 0 {
			children = append(children, assetDrawerEmptyState(ed, snap, p))
			return core.View{
				Style:    core.Style{FlexGrow: 1, Padding: core.All(12), Gap: 12},
				Children: children,
			}
		}

		selectedPath := ""
		if snap.Selected != nil {
			selectedPath = snap.Selected.Path
		}
		cards := make([]core.Node, 0, len(snap.VisibleItems))
		for _, it := range snap.VisibleItems {
			cards = append(cards, assetDrawerCard(cx, ed, thumbRev, it, it.Path == selectedPath, p))
		}
		children = append(children, core.View{
			TestID: "asset-drawer-grid",
			Style: core.Style{
				Direction: core.Row,
				Wrap:      core.Wrap,
				Gap:       12,
			},
			Children: cards,
		})
		return core.View{
			Style:    core.Style{Padding: core.All(12), Gap: 12},
			Children: children,
		}
	})

	footer := core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		snap := snapMemo.Get().snap
		countText := ed.T("assetDrawer.footerCount",
			l10n.Param("total", len(snap.AllItems)),
			l10n.Param("shown", len(snap.VisibleItems)),
		)
		rightNodes := []core.Node{}
		if len(snap.MissingNames) > 0 {
			probText := ed.Plural("assetDrawer.footerProblem", len(snap.MissingNames), l10n.Param("name", snap.MissingNames[0]))
			rightNodes = append(rightNodes, core.View{
				TestID: "asset-drawer-footer-problem",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(6),
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.Removed.Fg,
						},
					},
					core.Text{
						Content: probText,
						Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
					},
				},
			})
		}
		rightNodes = append(rightNodes, core.Text{
			Content: ed.T("assetDrawer.footerReimportsOnSave"),
			Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
		})
		return core.View{
			TestID: "asset-drawer-footer",
			Style: core.Style{
				Height:         core.Pt(32),
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            16,
				Padding:        core.Symmetric(0, 14),
				Background:     p.Bg,
				Borders:        core.Edges{Top: 1},
				BorderColor:    p.Line,
			},
			Children: []core.Node{
				core.Text{
					TestID:  "asset-drawer-footer-count",
					Content: countText,
					Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
				},
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        16,
					},
					Children: rightNodes,
				},
			},
		}
	})

	return core.View{
		TestID: "asset-drawer",
		Role:   core.RoleRegion,
		Label:  ed.T("assetDrawer.drawerLabel"),
		OnFileDrop: func(uris []string) {
			_, err := ed.ImportAssetFiles(uris)
			ed.report(err)
		},
		StyleFunc: func() core.Style {
			_ = rev.Get()
			p := ed.Palette(cx)
			if ed.AssetDrawerCollapsed() {
				return core.Style{
					Height:     core.Pt(44),
					FlexShrink: core.NoShrink,
					Background: p.Panel,
					Overflow:   core.Hidden,
				}
			}
			return core.Style{
				FlexGrow:   1,
				FlexBasis:  core.Pt(0),
				Background: p.Panel,
				Overflow:   core.Hidden,
			}
		},
		Children: []core.Node{
			header,
			core.Show{
				When: func() bool {
					_ = rev.Get()
					return !ed.AssetDrawerCollapsed()
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							FlexGrow:  1,
							FlexBasis: core.Pt(0),
							MinHeight: core.Pt(0),
							Overflow:  core.Hidden,
						},
						Children: []core.Node{
							ui.ScrollView{
								Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
								EdgeColor: func() core.Color { return ed.Palette(cx).Panel },
								Children:  []core.Node{gridBody},
							},
							footer,
						},
					}
				},
			},
		},
	}
}

func proposedImportBanner(ed *Editor, count int, p theme.Palette) core.Node {
	title := ed.Plural("assetDrawer.proposedBannerTitle", count)
	return core.View{
		TestID: "asset-proposed-banner",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            12,
			Padding:        core.Symmetric(10, 14),
			CornerRadius:   12,
			Background:     p.Raised,
			BorderWidth:    1,
			BorderColor:    ui.Alpha(p.Added.Fg, 0.45),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: p.Added.Fg},
					},
					core.Text{
						Content: title,
						Style:   core.Style{FontSize: 12.5, FontWeight: 600, Color: p.TextPrimary},
					},
					core.Text{
						Content: ed.T("assetDrawer.proposedBannerSubtitle"),
						Style:   core.Style{FontSize: 12, Color: p.TextFaint},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					ui.Button{
						TestID:  "asset-proposed-keep",
						Text:    ed.T("assetDrawer.keep"),
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						TextStyle: core.Style{
							FontSize:   12,
							FontWeight: 600,
							Color:      p.Accent.OnFill,
						},
						Style: core.Style{Background: p.Accent.Fg, Height: core.Pt(28), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
						OnPress: func() {
							ed.KeepProposedAssets()
						},
					},
					ui.Button{
						TestID:  "asset-proposed-revert",
						Text:    ed.T("assetDrawer.revert"),
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						TextStyle: core.Style{
							FontSize:   12,
							FontWeight: 500,
							Color:      p.TextSecondary,
						},
						Style: core.Style{Background: p.LineRaised, Height: core.Pt(28), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
						OnPress: func() {
							ed.RevertProposedAssets()
						},
					},
				},
			},
		},
	}
}

func assetDrawerEmptyState(ed *Editor, snap AssetDrawerSnapshot, p theme.Palette) core.Node {
	if snap.EmptyFolder != "" {
		isAudioFolder := strings.Contains(strings.ToLower(snap.EmptyFolder), "audio") ||
			strings.Contains(strings.ToLower(snap.EmptyFolder), "music") ||
			strings.Contains(strings.ToLower(snap.EmptyFolder), "sfx")
		icon := lucide.FolderOpen()
		hint := ed.T("assetDrawer.emptyFolderHint", l10n.Param("folder", snap.EmptyFolder))
		if isAudioFolder {
			icon = lucide.Music()
			hint = ed.T("assetDrawer.emptyAudioFolderHint", l10n.Param("folder", snap.EmptyFolder))
		}
		return core.View{
			TestID: "asset-drawer-empty-folder",
			Style: core.Style{
				FlexGrow:       1,
				MinHeight:      core.Pt(180),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            12,
				Padding:        core.All(24),
				CornerRadius:   12,
				Background:     p.Raised,
				BorderWidth:    1,
				BorderColor:    p.LineRaised,
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   icon,
					Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), Color: p.TextFaint},
				},
				core.Text{
					Content: ed.T("assetDrawer.emptyFolderTitle", l10n.Param("folder", snap.EmptyFolder)),
					Style:   core.Style{FontSize: 14, FontWeight: 600, Color: p.TextPrimary},
				},
				core.Text{
					TestID:  "asset-drawer-empty-hint",
					Content: hint,
					Style:   core.Style{FontSize: 12.5, Color: p.TextFaint},
				},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 8},
					Children: []core.Node{
						ui.Button{
							TestID:  "asset-empty-import",
							Text:    ed.T("assetDrawer.import"),
							Variant: ui.ButtonGhost,
							Size:    ui.SizeSmall,
							TextStyle: core.Style{
								FontSize:   12,
								FontWeight: 500,
								Color:      p.TextSecondary,
							},
							Style: core.Style{Background: p.LineRaised, Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
							OnPress: func() {
								ed.TriggerAssetImport()
							},
						},
						ui.Button{
							TestID:  "asset-empty-ask-agent",
							Icon:    lucide.Sparkles,
							Text:    ed.T("assetDrawer.askAgent"),
							Variant: ui.ButtonGhost,
							Size:    ui.SizeSmall,
							Tint:    func() core.Color { return p.Agent.Fg },
							TextStyle: core.Style{
								FontSize:   12,
								FontWeight: 500,
								Color:      p.TextSecondary,
							},
							Style: core.Style{Background: p.LineRaised, Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
							OnPress: func() {
								ed.AskAgentAboutAsset(snap.EmptyFolder, ed.T("assetDrawer.askAgentCreateAssets", l10n.Param("folder", snap.EmptyFolder)))
							},
						},
					},
				},
			},
		}
	}

	return core.View{
		TestID: "asset-drawer-empty-match",
		Style: core.Style{
			FlexGrow:       1,
			MinHeight:      core.Pt(180),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            12,
			Padding:        core.All(24),
			CornerRadius:   12,
			Background:     p.Raised,
			BorderWidth:    1,
			BorderColor:    p.LineRaised,
		},
		Children: []core.Node{
			core.SVGView{
				SVG:   lucide.Search(),
				Style: core.Style{Width: core.Pt(24), Height: core.Pt(24), Color: p.TextFaint},
			},
			core.Text{
				Content: ed.T("assetDrawer.emptyMatchTitle"),
				Style:   core.Style{FontSize: 14, FontWeight: 600, Color: p.TextPrimary},
			},
			core.Text{
				TestID:  "asset-drawer-empty-hint",
				Content: ed.T("assetDrawer.emptyMatchHint"),
				Style:   core.Style{FontSize: 12.5, Color: p.TextFaint},
			},
			ui.Button{
				TestID:  "asset-drawer-clear-filters",
				Text:    ed.T("assetDrawer.clearFilters"),
				Variant: ui.ButtonGhost,
				Size:    ui.SizeSmall,
				TextStyle: core.Style{
					FontSize:   12,
					FontWeight: 500,
					Color:      p.TextSecondary,
				},
				Style: core.Style{Background: p.LineRaised, Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
				OnPress: func() {
					ed.ClearAssetDrawerFilters()
				},
			},
		},
	}
}

func assetDrawerCard(cx *core.Scope, ed *Editor, thumbRev *core.Memo[uint64], it AssetDrawerItem, selected bool, p theme.Palette) core.Node {
	cardID := "asset-card-" + sanitizeAssetTestID(it.Path)
	latest := newAssetDrawerItemMemo(cx, ed, thumbRev, it)
	selectedRowFill := ui.Alpha(p.Accent.Fg, 0.14)
	bgOverlay := ui.Alpha(p.Bg, 0.92)

	bg := p.Raised
	borderColor := p.LineRaised
	borderW := core.Points(1)
	if it.Missing {
		borderColor = p.Removed.Fg
		borderW = 1.5
	} else if it.Proposed {
		borderColor = p.Added.Fg
		borderW = 1.5
	}
	if selected {
		bg = selectedRowFill
		borderColor = p.Accent.Fg
		borderW = 1.5
	}

	nameCol := p.TextSecondary
	if selected {
		nameCol = p.TextPrimary
	}
	metaCol := p.TextFaint
	if it.Missing {
		metaCol = p.Removed.Fg
	}

	var badgeNode core.Node
	if it.Badge != "" {
		bc := p.TextMuted
		switch {
		case it.Missing:
			bc = p.Removed.Fg
		case it.Proposed:
			bc = p.Added.Fg
		case it.Generated:
			bc = p.Agent.Fg
		case it.Unused:
			bc = p.TextMuted
		}
		badgeNode = core.View{
			TestID: cardID + "-badge",
			Style: core.Style{
				Position:       core.Absolute,
				Left:           core.Pt(4),
				Top:            core.Pt(4),
				Height:         core.Pt(18),
				Padding:        core.Symmetric(0, 6),
				CornerRadius:   6,
				Background:     bgOverlay,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.Text{
					Content: it.Badge,
					Style: core.Style{
						FontSize:   10.5,
						FontWeight: 600,
						Color:      bc,
					},
				},
			},
		}
	}

	thumbChildren := []core.Node{
		assetThumbnailCanvas(ed, latest.Get, 112, 72, false, p),
	}
	if it.Missing {
		thumbChildren = append(thumbChildren, core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:       core.Absolute,
				Left:           core.Pt(0),
				Top:            core.Pt(0),
				Right:          core.Pt(0),
				Bottom:         core.Pt(0),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   lucide.ImageOff(),
					Style: core.Style{Width: core.Pt(24), Height: core.Pt(24), Color: p.Removed.Fg},
				},
			},
		})
	} else if it.Kind == AssetKindFonts {
		thumbChildren = append(thumbChildren, core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:       core.Absolute,
				Left:           core.Pt(0),
				Top:            core.Pt(0),
				Right:          core.Pt(0),
				Bottom:         core.Pt(0),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.Text{
					Content: it.FontSample,
					Style: core.Style{
						FontSize:   16,
						FontWeight: 600,
						Color:      p.TextPrimary,
					},
				},
			},
		})
	}
	if badgeNode != nil {
		thumbChildren = append(thumbChildren, badgeNode)
	}

	cardMeta := func() string {
		cur := latest.Get()
		meta := cur.Meta
		if cur.Badge != "" && meta == cur.Badge {
			switch {
			case cur.Dims != "":
				meta = cur.Dims
			case cur.KindLabel != "":
				meta = cur.KindLabel
			}
		}
		return meta
	}

	cardView := core.View{
		TestID: cardID,
		Role:   core.RoleButton,
		LabelFunc: func() string {
			if meta := cardMeta(); meta != "" {
				return it.Name + ", " + meta
			}
			return it.Name
		},
		Style: core.Style{
			Width:        core.Pt(126),
			Gap:          4,
			Padding:      core.Edges{Top: 6, Left: 6, Right: 6, Bottom: 8},
			CornerRadius: 12,
			Background:   bg,
			BorderWidth:  borderW,
			BorderColor:  borderColor,
			Overflow:     core.Hidden,
			FocusVisible: p.FocusRing(2),
		},
		OnPress: func(core.PressEvent) {
			ed.SelectAssetPath(it.Path)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Height:       core.Pt(72),
					CornerRadius: 8,
					Position:     core.Relative,
					Overflow:     core.Hidden,
				},
				Children: thumbChildren,
			},
			core.Text{
				Content:  it.Name,
				MaxLines: 1,
				Style: core.Style{
					Padding:  core.Symmetric(0, 2),
					FontSize: 12,
					Color:    nameCol,
				},
			},
			core.Text{
				ContentFunc: cardMeta,
				MaxLines:    1,
				Style: core.Style{
					Padding:  core.Symmetric(0, 2),
					FontSize: 11,
					Color:    metaCol,
				},
			},
		},
	}

	// Make non-missing placeable assets draggable directly onto the 2D or 3D viewport.
	if !it.Missing {
		switch it.Kind {
		case AssetKindModels:
			mEntry := ModelEntry{Path: it.Path}
			return dragdrop.Source{
				View: cardView,
				Data: func() any { return mEntry },
				OnStart: func(any) {
					ed.SelectAssetPath(it.Path)
					_ = ed.SelectModel(mEntry)
				},
				Preview: func(any) core.Node {
					return core.View{
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Padding:      core.Symmetric(4, 8),
							CornerRadius: 6,
							Background:   bgOverlay,
							BorderWidth:  1,
							BorderColor:  p.Accent.Fg,
						},
						Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: p.Accent.Fg}},
							core.Text{Content: it.Name, Style: core.Style{FontSize: 11.5, FontWeight: 600, Color: p.TextPrimary}},
						},
					}
				},
			}
		case AssetKindSprites, AssetKindTiles, AssetKindMaterials, AssetKindParticles, AssetKindPrefabs:
			return dragdrop.Source{
				View: cardView,
				Data: func() any {
					cur := latest.Get()
					return AssetDrawerDrag{
						Path:  cur.Path,
						Name:  cur.Name,
						Kind:  cur.Kind,
						Atlas: cur.Atlas,
						Frame: cur.Frame,
						Image: cur.Image,
						Rect:  cur.Rect,
					}
				},
				OnStart: func(data any) {
					ed.SelectAssetPath(it.Path)
					ed.beginAssetDragPayload(data.(AssetDrawerDrag))
				},
				OnEnd: func(res dragdrop.Result) {
					if !res.Dropped {
						ed.CancelAssetDrag()
					}
				},
				Preview: func(any) core.Node {
					return core.View{
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Padding:      core.Symmetric(4, 8),
							CornerRadius: 6,
							Background:   bgOverlay,
							BorderWidth:  1,
							BorderColor:  p.Added.Fg,
						},
						Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: p.Added.Fg}},
							core.Text{Content: it.Name, Style: core.Style{FontSize: 11.5, FontWeight: 600, Color: p.TextPrimary}},
						},
					}
				},
			}
		}
	}
	return cardView
}

// AssetInspectorView renders the 380 pt right panel for the selected asset in Assets mode:
// preview (clips playable frame-by-frame, sounds playable), missing-file actions, import settings, and USED BY from refs.
func AssetInspectorView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	snapMemo := newAssetSnapMemo(cx, ed, rev)
	inspectorKeyMemo := core.NewMemo(cx, func() assetDrawerInspectorKey {
		_ = rev.Get()
		return ed.assetDrawerInspectorKey()
	})
	previewKeyMemo := core.NewMemo(cx, func() assetDrawerPreviewKey {
		_ = rev.Get()
		return ed.assetDrawerPreviewKey()
	})
	// The preview's overlay and controls rebuild only for what they are built from, not for finished live frames or playback and turntable ticks, which only the image layer and the controls' reactive styles and text follow.
	previewControlsKeyMemo := core.NewMemo(cx, func() assetDrawerPreviewControlsKey {
		_ = rev.Get()
		return ed.assetDrawerPreviewControlsKey()
	})
	// The panel rebuilds when the selected asset's own thumbnail finishes, which may bring its clips and dimensions, but not for the other assets' thumbnails.
	thumbRev := newAssetThumbRevMemo(cx, ed, rev)
	selMemo := core.NewMemoFunc(cx, func() versionedAssetItem {
		_ = thumbRev.Get()
		v := snapMemo.Get()
		if v.snap.Selected == nil {
			return versionedAssetItem{key: v.key}
		}
		sel := *v.snap.Selected
		if cur, ok := ed.assetDrawerItem(sel.Path); ok {
			sel = cur
		}
		return versionedAssetItem{key: v.key, item: sel, ok: true}
	}, func(a, b versionedAssetItem) bool {
		return a.key == b.key && a.ok == b.ok && sameAssetDrawerThumb(a.item, b.item)
	})

	content := core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		_ = inspectorKeyMemo.Get()
		selected := selMemo.Get()
		if !selected.ok {
			return core.View{
				Style: core.Style{FlexGrow: 1, Padding: core.All(16), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Text{
						Content: ed.T("assetDrawer.inspectorEmpty"),
						Style:   core.Style{FontSize: 12.5, Color: p.TextFaint},
					},
				},
			}
		}
		sel := selected.item
		hasClips := len(sel.Clips) > 0
		isAudio := sel.Kind == AssetKindAudio && !sel.Missing
		isOrbit3D := !sel.Missing && (sel.Kind == AssetKindModels || sel.Kind == AssetKindMaterials)
		isParticles := !sel.Missing && sel.Kind == AssetKindParticles
		isParticles3D := isParticles && isParticles3DFilePath(sel.Path)
		var lastPan core.Point
		var panActive bool

		// Keep previewBox (with TestID and OnPan) stable outside the preview-keyed Dynamics so orbit/frame redraws never destroy the active gesture target view mid-drag, and keep the overlay's play button out of the image layer that every finished live frame rebuilds.
		previewImage := core.Dynamic(func(cx *core.Scope) core.Node {
			cur := ed.Palette(cx)
			_ = previewKeyMemo.Get()
			clip := activePreviewClip(&sel, ed.AssetPreviewClip())
			frameIdx := ed.AssetPreviewFrame()
			if hasClips && len(clip.Frames) > 0 && frameIdx >= len(clip.Frames) {
				frameIdx = frameIdx % len(clip.Frames)
			}

			// Build preview item (using live turntable/particle render or active clip frame when applicable).
			previewItem := sel
			if isOrbit3D || isParticles {
				if liveImg := ed.AssetLivePreviewImage(); liveImg != nil {
					b := liveImg.Bounds()
					previewItem.Image = core.ImageSource{Pixels: liveImg}
					previewItem.Rect = sprite.Frame{W: float32(b.Dx()), H: float32(b.Dy())}
				}
			} else if hasClips && len(clip.Frames) > 0 {
				f := clip.Frames[frameIdx]
				previewItem.Image = f.Image
				previewItem.Rect = f.Rect
			}
			audioPlaying := isAudio && ed.AssetAudioPlayingPath() == sel.Path
			return assetThumbnailCanvas(ed, func() AssetDrawerItem { return previewItem }, 348, 168, audioPlaying, cur)
		})
		previewOverlay := core.Dynamic(func(cx *core.Scope) core.Node {
			cur := ed.Palette(cx)
			bgOverlay := ui.Alpha(cur.Bg, 0.92)
			_ = previewControlsKeyMemo.Get()
			audioPlaying := isAudio && ed.AssetAudioPlayingPath() == sel.Path

			var previewChildren []core.Node
			if sel.Missing {
				previewChildren = append(previewChildren, core.View{
					PointerEvents: core.PointerEventsNone,
					Style: core.Style{
						Position:       core.Absolute,
						Left:           core.Pt(0),
						Top:            core.Pt(0),
						Right:          core.Pt(0),
						Bottom:         core.Pt(0),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.SVGView{
							SVG:   lucide.ImageOff(),
							Style: core.Style{Width: core.Pt(36), Height: core.Pt(36), Color: cur.Removed.Fg},
						},
					},
				})
			} else if sel.Kind == AssetKindFonts {
				previewChildren = append(previewChildren, core.View{
					PointerEvents: core.PointerEventsNone,
					Style: core.Style{
						Position:       core.Absolute,
						Left:           core.Pt(0),
						Top:            core.Pt(0),
						Right:          core.Pt(0),
						Bottom:         core.Pt(0),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Text{
							Content: sel.FontSample,
							Style:   core.Style{FontSize: 28, FontWeight: 500, Color: cur.TextPrimary},
						},
					},
				})
			}
			if sel.Dims != "" {
				previewChildren = append(previewChildren, core.Text{
					TestID:  "asset-preview-dims",
					Content: sel.Dims,
					Style: core.Style{
						Position: core.Absolute,
						Left:     core.Pt(12),
						Top:      core.Pt(8),
						FontSize: 11,
						Color:    cur.TextFaint,
					},
				})
			}
			if hasClips || isAudio || isParticles {
				playingNow := ((hasClips || isParticles) && ed.AssetPreviewPlaying()) || audioPlaying
				playIcon := lucide.Play
				playLabel := ed.T("assetDrawer.play")
				if playingNow {
					playIcon = lucide.Pause
					playLabel = ed.T("assetDrawer.pause")
				}
				previewChildren = append(previewChildren, core.View{
					Style: core.Style{
						Position: core.Absolute,
						Right:    core.Pt(8),
						Bottom:   core.Pt(8),
					},
					Children: []core.Node{
						ui.Button{
							TestID:  "asset-preview-play",
							Icon:    playIcon,
							Label:   playLabel,
							Variant: ui.ButtonGhost,
							Size:    ui.SizeSmall,
							Tint:    func() core.Color { return cur.TextPrimary },
							Style: core.Style{
								Background:   bgOverlay,
								Width:        core.Pt(28),
								Height:       core.Pt(28),
								CornerRadius: 6,
								BorderWidth:  1,
								BorderColor:  cur.LineRaised,
							},
							OnPress: func() {
								if isAudio {
									ed.report(ed.ToggleAssetAudioPreview(sel.Path))
								} else {
									ed.SetAssetPreviewPlaying(!ed.AssetPreviewPlaying())
								}
							},
						},
					},
				})
			}
			return core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style: core.Style{
					Position: core.Absolute,
					Left:     core.Pt(0),
					Top:      core.Pt(0),
					Right:    core.Pt(0),
					Bottom:   core.Pt(0),
				},
				Children: previewChildren,
			}
		})
		previewBoxBody := core.View{
			Style: core.Style{
				Width:    core.Pct(100),
				Height:   core.Pct(100),
				Position: core.Relative,
			},
			Children: []core.Node{previewImage, previewOverlay},
		}

		previewBox := core.View{
			TestID: "asset-preview-box",
			Style: core.Style{
				Height:       core.Pt(168),
				FlexShrink:   core.NoShrink,
				CornerRadius: 12,
				Position:     core.Relative,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
				Overflow:     core.Hidden,
			},
			Children: []core.Node{previewBoxBody},
		}
		if isOrbit3D || isParticles3D {
			previewBox.OnPan = func(ev core.PanEvent) {
				switch ev.Phase {
				case core.GestureBegan:
					lastPan = ev.Translation
					panActive = true
					if ev.Translation.X != 0 || ev.Translation.Y != 0 {
						ed.OrbitAssetPreview(float32(ev.Translation.X)*0.015, float32(ev.Translation.Y)*0.015)
					}
				case core.GestureChanged:
					if !panActive {
						lastPan = ev.Translation
						panActive = true
						return
					}
					dx := float32(ev.Translation.X - lastPan.X)
					dy := float32(ev.Translation.Y - lastPan.Y)
					lastPan = ev.Translation
					if dx != 0 || dy != 0 {
						ed.OrbitAssetPreview(dx*0.015, dy*0.015)
					}
				default:
					panActive = false
				}
			}
		}

		previewControls := core.Dynamic(func(cx *core.Scope) core.Node {
			cur := ed.Palette(cx)
			_ = previewControlsKeyMemo.Get()
			clip := activePreviewClip(&sel, ed.AssetPreviewClip())
			// The frame and the particle time change on every playback tick: read them through previewKeyMemo in reactive styles and text.
			frameIdx := func() int {
				_ = previewKeyMemo.Get()
				idx := ed.AssetPreviewFrame()
				if len(clip.Frames) > 0 && idx >= len(clip.Frames) {
					idx %= len(clip.Frames)
				}
				return idx
			}
			particleTime := func() time.Duration {
				_ = previewKeyMemo.Get()
				return ed.AssetParticlePreviewTime()
			}
			var secNodes []core.Node

			// Interactive turntable orbit controls for 3D models & PBR materials.
			if isOrbit3D {
				turntableOn := ed.AssetPreviewTurntable()
				ttBg := cur.Raised
				ttFg := cur.TextMuted
				if turntableOn {
					ttBg = cur.LineRaised
					ttFg = cur.TextPrimary
				}
				orbitControls := []core.Node{
					ui.Button{
						TestID:  "asset-preview-turntable",
						Icon:    lucide.RotateCw,
						Text:    ed.T("assetDrawer.turntable"),
						Label:   ed.T("assetDrawer.turntable"),
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						Tint:    func() core.Color { return ttFg },
						TextStyle: core.Style{
							FontSize:   11.5,
							FontWeight: 500,
							Color:      ttFg,
						},
						Style: core.Style{
							Background:   ttBg,
							Height:       core.Pt(28),
							CornerRadius: 6,
							Padding:      core.Symmetric(0, 10),
							BorderWidth:  1,
							BorderColor:  cur.LineRaised,
						},
						OnPress: func() {
							ed.SetAssetPreviewTurntable(!ed.AssetPreviewTurntable())
						},
					},
					ui.Button{
						TestID:  "asset-preview-orbit-reset",
						Icon:    lucide.RotateCcw,
						Text:    ed.T("assetDrawer.resetView"),
						Label:   ed.T("assetDrawer.resetView"),
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						Tint:    func() core.Color { return cur.TextMuted },
						TextStyle: core.Style{
							FontSize:   11.5,
							FontWeight: 500,
							Color:      cur.TextSecondary,
						},
						Style: core.Style{
							Background:   cur.Raised,
							Height:       core.Pt(28),
							CornerRadius: 6,
							Padding:      core.Symmetric(0, 10),
							BorderWidth:  1,
							BorderColor:  cur.LineRaised,
						},
						OnPress: func() {
							ed.ResetAssetPreviewOrbit()
						},
					},
				}
				if sel.Kind == AssetKindMaterials {
					orbitControls = append(orbitControls, ui.Button{
						TestID:  "asset-preview-open-material",
						Text:    ed.T("assetDrawer.editMaterial"),
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						TextStyle: core.Style{
							FontSize:   11.5,
							FontWeight: 500,
							Color:      cur.TextSecondary,
						},
						Style: core.Style{
							Background:   cur.LineRaised,
							Height:       core.Pt(28),
							CornerRadius: 6,
							Padding:      core.Symmetric(0, 10),
						},
						OnPress: func() {
							ed.report(ed.OpenMaterialProjectFile(sel.Path))
						},
					})
				}
				secNodes = append(secNodes, core.View{
					TestID:   "asset-preview-orbit-controls",
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
					Children: orbitControls,
				})
			}

			// Interactive play/scrub timeline controls for 2D & 3D particles.
			if isParticles {
				dur := ed.AssetParticlePreviewDuration()
				const scrubStep = 100 * time.Millisecond
				const scrubStops = 5
				scrubDots := make([]core.Node, 0, scrubStops)
				for i := range scrubStops {
					stopT := time.Duration(int64(dur) * int64(i) / int64(scrubStops-1))
					nextT := time.Duration(int64(dur) * int64(i+1) / int64(scrubStops-1))
					last := i == scrubStops-1
					scrubDots = append(scrubDots, core.View{
						TestID: fmt.Sprintf("asset-particle-scrub-%d", i),
						Role:   core.RoleButton,
						Label:  fmt.Sprintf("%.2f s", stopT.Seconds()),
						StyleFunc: func() core.Style {
							curT := particleTime()
							bg := cur.Raised
							if curT >= stopT && (last || curT < nextT) {
								bg = cur.Accent.Fg
							}
							return core.Style{
								FlexGrow:     1,
								Height:       core.Pt(10),
								CornerRadius: 4,
								Background:   bg,
								BorderWidth:  1,
								BorderColor:  cur.LineRaised,
								FocusVisible: cur.FocusRing(2),
							}
						},
						OnPress: func(core.PressEvent) {
							ed.SetAssetParticlePreviewTime(stopT)
						},
					})
				}
				secNodes = append(secNodes, core.View{
					TestID: "asset-preview-particles",
					Style:  core.Style{Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            6,
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
									Children: []core.Node{
										ui.Button{
											TestID:  "asset-particle-reset",
											Icon:    lucide.RotateCcw,
											Label:   ed.T("assetDrawer.resetTime"),
											Variant: ui.ButtonGhost,
											Size:    ui.SizeSmall,
											Tint:    func() core.Color { return cur.TextMuted },
											Style:   core.Style{Background: cur.Raised, Width: core.Pt(26), Height: core.Pt(26), CornerRadius: 6, BorderWidth: 1, BorderColor: cur.LineRaised},
											OnPress: func() {
												ed.SetAssetParticlePreviewTime(0)
											},
										},
										ui.Button{
											TestID:  "asset-particle-scrub-prev",
											Icon:    lucide.ChevronLeft,
											Label:   ed.T("assetDrawer.prevFrame"),
											Variant: ui.ButtonGhost,
											Size:    ui.SizeSmall,
											Tint:    func() core.Color { return cur.TextMuted },
											Style:   core.Style{Background: cur.Raised, Width: core.Pt(26), Height: core.Pt(26), CornerRadius: 6, BorderWidth: 1, BorderColor: cur.LineRaised},
											OnPress: func() {
												ed.SetAssetPreviewPlaying(false)
												ed.StepAssetParticlePreview(-scrubStep)
											},
										},
										ui.Button{
											TestID:  "asset-particle-scrub-next",
											Icon:    lucide.ChevronRight,
											Label:   ed.T("assetDrawer.nextFrame"),
											Variant: ui.ButtonGhost,
											Size:    ui.SizeSmall,
											Tint:    func() core.Color { return cur.TextMuted },
											Style:   core.Style{Background: cur.Raised, Width: core.Pt(26), Height: core.Pt(26), CornerRadius: 6, BorderWidth: 1, BorderColor: cur.LineRaised},
											OnPress: func() {
												ed.SetAssetPreviewPlaying(false)
												ed.StepAssetParticlePreview(scrubStep)
											},
										},
									},
								},
								core.Text{
									TestID: "asset-particle-time-label",
									ContentFunc: func() string {
										return fmt.Sprintf("%.2f s / %.2f s", particleTime().Seconds(), dur.Seconds())
									},
									Style: core.Style{FontSize: 11, Color: cur.TextFaint},
								},
							},
						},
						core.View{
							TestID:   "asset-particle-scrub-bar",
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
							Children: scrubDots,
						},
					},
				})
			}

			// Clips & frame-by-frame controls when the sprite has multiple frames/clips.
			if hasClips {
				clipChips := make([]core.Node, 0, len(sel.Clips))
				for _, cl := range sel.Clips {
					cName := cl.Name
					on := cName == clip.Name
					bg := cur.Raised
					fg := cur.TextMuted
					border := cur.LineRaised
					if on {
						bg = cur.LineRaised
						fg = cur.TextPrimary
						border = cur.LineRaised
					}
					clipChips = append(clipChips, core.View{
						TestID: "asset-clip-" + sanitizeAssetTestID(cName),
						Role:   core.RoleButton,
						Label:  ed.T("assetDrawer.clipLabel", l10n.Param("name", cName)),
						Style: core.Style{
							Height:         core.Pt(26),
							Padding:        core.Symmetric(0, 10),
							CornerRadius:   6,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     bg,
							BorderWidth:    1,
							BorderColor:    border,
							FocusVisible:   cur.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.SetAssetPreviewClip(cName)
						},
						Children: []core.Node{
							core.Text{Content: cName, Style: core.Style{FontSize: 12, Color: fg}},
						},
					})
				}

				maxThumbs := min(len(clip.Frames), 6)
				frameButtons := make([]core.Node, 0, maxThumbs+3)
				frameButtons = append(frameButtons, ui.Button{
					TestID:  "asset-frame-prev",
					Icon:    lucide.ChevronLeft,
					Label:   ed.T("assetDrawer.prevFrame"),
					Variant: ui.ButtonGhost,
					Size:    ui.SizeSmall,
					Tint:    func() core.Color { return cur.TextMuted },
					Style:   core.Style{Background: cur.Raised, Width: core.Pt(24), Height: core.Pt(32), CornerRadius: 6, BorderWidth: 1, BorderColor: cur.LineRaised},
					OnPress: func() {
						ed.SetAssetPreviewPlaying(false)
						ed.StepAssetPreviewFrame(-1)
					},
				})
				for i := range maxThumbs {
					idx := i
					fr := clip.Frames[idx]
					frItem := AssetDrawerItem{Kind: AssetKindSprites, Image: fr.Image, Rect: fr.Rect}
					frameButtons = append(frameButtons, core.View{
						TestID: fmt.Sprintf("asset-frame-%d", idx),
						Role:   core.RoleButton,
						Label:  ed.T("assetDrawer.frameLabel", l10n.Param("num", idx+1)),
						StyleFunc: func() core.Style {
							bCol := cur.LineRaised
							bW := core.Points(1)
							if idx == frameIdx() {
								bCol = cur.Accent.Fg
								bW = 1.5
							}
							return core.Style{
								Width:        core.Pt(36),
								Height:       core.Pt(40),
								CornerRadius: 6,
								BorderWidth:  bW,
								BorderColor:  bCol,
								Overflow:     core.Hidden,
								FocusVisible: cur.FocusRing(2),
							}
						},
						OnPress: func(core.PressEvent) {
							ed.SetAssetPreviewFrame(idx)
						},
						Children: []core.Node{
							assetThumbnailCanvas(ed, func() AssetDrawerItem { return frItem }, 36, 40, false, cur),
						},
					})
				}
				frameButtons = append(frameButtons, ui.Button{
					TestID:  "asset-frame-next",
					Icon:    lucide.ChevronRight,
					Label:   ed.T("assetDrawer.nextFrame"),
					Variant: ui.ButtonGhost,
					Size:    ui.SizeSmall,
					Tint:    func() core.Color { return cur.TextMuted },
					Style:   core.Style{Background: cur.Raised, Width: core.Pt(24), Height: core.Pt(32), CornerRadius: 6, BorderWidth: 1, BorderColor: cur.LineRaised},
					OnPress: func() {
						ed.SetAssetPreviewPlaying(false)
						ed.StepAssetPreviewFrame(1)
					},
				})

				secNodes = append(secNodes, core.View{
					TestID: "asset-preview-clips",
					Style:  core.Style{Gap: 8},
					Children: []core.Node{
						core.View{
							Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
							Children: clipChips,
						},
						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Gap:            4,
							},
							Children: []core.Node{
								core.View{
									Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
									Children: frameButtons,
								},
								core.Text{
									TestID: "asset-frame-label",
									ContentFunc: func() string {
										return fmt.Sprintf("%d / %d · %d ms", frameIdx()+1, len(clip.Frames), clip.FrameMS)
									},
									Style: core.Style{FontSize: 11, Color: cur.TextFaint},
								},
							},
						},
					},
				})
			}

			return core.View{
				Style:    core.Style{Gap: 16},
				Children: secNodes,
			}
		})

		previewSecNodes := []core.Node{previewBox}
		if isOrbit3D || isParticles || hasClips {
			previewSecNodes = append(previewSecNodes, previewControls)
		}
		previewSection := core.View{
			Style:    core.Style{Gap: 16},
			Children: previewSecNodes,
		}

		bodyNodes := []core.Node{previewSection}

		// Missing asset alert card with Replace with a file and Ask the agent.
		if sel.Missing {
			refSummary := ed.T("assetDrawer.missingRefProjectFiles")
			if len(sel.UsedBy) == 1 {
				refSummary = sel.UsedBy[0].File
			} else if len(sel.UsedBy) > 1 {
				refSummary = ed.T("assetDrawer.missingRefMultiple",
					l10n.Param("file", sel.UsedBy[0].File),
					l10n.Param("count", len(sel.UsedBy)-1),
				)
			}
			bodyNodes = append(bodyNodes, core.View{
				TestID: "asset-missing-card",
				Style: core.Style{
					Gap:          12,
					Padding:      core.All(12),
					CornerRadius: 12,
					Background:   p.Raised,
					BorderWidth:  1.5,
					BorderColor:  p.Removed.Fg,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("assetDrawer.missingCardDesc",
							l10n.Param("name", sel.Name),
							l10n.Param("refs", refSummary),
						),
						Style: core.Style{FontSize: 12, Color: p.TextSecondary},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							ui.Button{
								TestID:  "asset-missing-replace",
								Text:    ed.T("assetDrawer.replaceWithFile"),
								Variant: ui.ButtonGhost,
								Size:    ui.SizeSmall,
								TextStyle: core.Style{
									FontSize:   12,
									FontWeight: 500,
									Color:      p.TextSecondary,
								},
								Style: core.Style{Background: p.LineRaised, Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
								OnPress: func() {
									ed.TriggerReplaceMissingAsset(sel.Path)
								},
							},
							ui.Button{
								TestID:  "asset-missing-ask-agent",
								Text:    ed.T("assetDrawer.askAgent"),
								Variant: ui.ButtonGhost,
								Size:    ui.SizeSmall,
								TextStyle: core.Style{
									FontSize:   12,
									FontWeight: 500,
									Color:      p.TextMuted,
								},
								Style: core.Style{Background: p.Panel, Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
								OnPress: func() {
									ed.AskAgentAboutAsset(sel.Path, ed.T("assetDrawer.askAgentRecreateMissing", l10n.Param("path", sel.Path)))
								},
							},
						},
					},
				},
			})
		}

		// Compact IMPORT settings summary for existing assets in a project (cached by path, filesRev, importRev).
		if !sel.Missing && ed.Project != nil {
			if info, ok := ed.cachedAssetImportSummary(sel.Path); ok {
				bodyNodes = append(bodyNodes, assetImportSummarySection(ed, info, p))
			}
		}

		// USED BY section directly backed by refs.
		usedNodes := []core.Node{
			core.Text{
				TestID:  "asset-used-by-header",
				Content: ed.T("assetDrawer.usedByHeader", l10n.Param("count", len(sel.UsedBy))),
				Style: core.Style{
					FontSize:   11,
					FontWeight: 600,
					Color:      p.TextFaint,
					Padding:    core.Edges{Bottom: 4},
				},
			},
		}
		if len(sel.UsedBy) == 0 {
			usedNodes = append(usedNodes, core.Text{
				TestID:  "asset-used-by-empty",
				Content: ed.T("assetDrawer.usedByEmpty"),
				Style: core.Style{
					Padding:  core.Symmetric(4, 8),
					FontSize: 12,
					Color:    p.TextFaint,
				},
			})
		} else {
			for i, r := range sel.UsedBy {
				refEntry := r
				usedNodes = append(usedNodes, core.View{
					TestID: fmt.Sprintf("asset-ref-%d", i),
					Role:   core.RoleButton,
					Label:  refEntry.File + " " + refEntry.What,
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Height:       core.Pt(28),
						Gap:          8,
						Padding:      core.Symmetric(0, 8),
						CornerRadius: 6,
						FocusVisible: p.FocusRing(-2),
					},
					OnPress: func(core.PressEvent) {
						ed.report(ed.OpenReference(refEntry.Ref))
					},
					Children: []core.Node{
						core.Text{
							Content:  refEntry.File,
							MaxLines: 1,
							Style: core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								FontSize:   11.5,
								Color:      p.TextMuted,
							},
						},
						core.Text{
							Content:  refEntry.What,
							MaxLines: 1,
							Style: core.Style{
								FontSize:   11.5,
								Color:      p.TextFaint,
								FlexShrink: core.NoShrink,
							},
						},
					},
				})
			}
		}
		bodyNodes = append(bodyNodes, core.View{
			TestID:   "asset-used-by-section",
			Style:    core.Style{Gap: 2},
			Children: usedNodes,
		})

		return core.View{
			Style: core.Style{FlexGrow: 1},
			Children: []core.Node{
				core.View{
					TestID: "asset-inspector-header",
					Style: core.Style{
						Height:      core.Pt(44),
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         8,
						Padding:     core.Symmetric(0, 16),
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Line,
					},
					Children: []core.Node{
						core.Text{
							TestID:   "asset-inspector-name",
							Content:  sel.Name,
							MaxLines: 1,
							Style: core.Style{
								FontSize:   14,
								FontWeight: 600,
								Color:      p.TextPrimary,
								FlexShrink: core.Shrink(1),
							},
						},
						core.Text{
							TestID:  "asset-inspector-kind",
							Content: sel.KindLabel,
							Style:   core.Style{FontSize: 12, Color: p.TextFaint, FlexShrink: core.NoShrink},
						},
					},
				},
				ui.ScrollView{
					Style:        core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
					EdgeColor:    func() core.Color { return p.Panel },
					ContentStyle: core.Style{Padding: core.All(16), Gap: 16},
					Children:     bodyNodes,
				},
				core.View{
					Style: core.Style{
						Height:      core.Pt(44),
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Symmetric(0, 16),
						Borders:     core.Edges{Top: 1},
						BorderColor: p.Line,
					},
					Children: []core.Node{
						core.Text{
							Content: ed.T("assetDrawer.inspectorFooter"),
							Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
						},
					},
				},
			},
		}
	})

	return core.View{
		TestID: "asset-inspector",
		Role:   core.RoleRegion,
		Label:  ed.T("assetDrawer.inspectorLabel"),
		StyleFunc: func() core.Style {
			p := ed.Palette(cx)
			return dockedStyle(cx, core.Style{
				Width:       core.Pt(380),
				FlexShrink:  core.NoShrink,
				Background:  p.Panel,
				Borders:     core.Edges{Left: 1},
				BorderColor: p.Line,
				MinHeight:   core.Pt(0),
				Overflow:    core.Hidden,
			})
		},
		Children: []core.Node{content},
	}
}

func assetImportSummarySection(ed *Editor, info AssetImportInfo, p theme.Palette) core.Node {
	row := func(label, val string) core.Node {
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
				Padding:    core.Symmetric(4, 8),
			},
			Children: []core.Node{
				core.Text{Content: label, Style: core.Style{Width: core.Pt(92), FontSize: 12, Color: p.TextMuted}},
				core.View{
					Style: core.Style{
						Padding:      core.Symmetric(2, 8),
						CornerRadius: 6,
						Background:   p.Raised,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
					},
					Children: []core.Node{
						core.Text{Content: val, Style: core.Style{FontSize: 12, Color: p.TextSecondary}},
					},
				},
			},
		}
	}

	rows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Edges{Bottom: 4},
			},
			Children: []core.Node{
				core.Text{Content: ed.T("assetDrawer.sectionImport"), Style: core.Style{FontSize: 11, FontWeight: 600, Color: p.TextFaint}},
				core.Text{Content: info.SidecarPath, MaxLines: 1, Style: core.Style{FontSize: 11, Color: p.TextFaint}},
			},
		},
	}
	switch info.Kind {
	case AssetImportImage:
		filter, _ := info.EffectiveImageFilter()
		format, _ := info.EffectiveImageFormat()
		rows = append(rows, row(ed.T("assetDrawer.importFilter"), filter), row(ed.T("assetDrawer.importFormat"), format))
		if info.AtlasTarget != nil {
			rows = append(rows, row(ed.T("assetDrawer.importAtlas"), info.AtlasTarget.Name))
		}
	case AssetImportAudio:
		format, _ := info.EffectiveAudioFormat()
		rate, _ := info.EffectiveAudioRate()
		rows = append(rows, row(ed.T("assetDrawer.importFormat"), format), row(ed.T("assetDrawer.importSampleRate"), fmt.Sprintf("%d Hz", rate)))
	case AssetImportFont:
		size, _ := info.EffectiveFontSize()
		pad, _ := info.EffectiveFontPadding()
		rows = append(rows, row(ed.T("assetDrawer.importSize"), fmt.Sprintf("%d px", size)), row(ed.T("assetDrawer.importPadding"), fmt.Sprintf("%d px", pad)))
	case AssetImportPlugin:
		if info.PluginImporter != "" {
			rows = append(rows, row(ed.T("assetImport.plugin.importer"), info.PluginImporter))
		}
		if info.PluginMissing {
			rows = append(rows, row(ed.T("assetImport.plugin.status"), ed.T("assetImport.plugin.missingShort", l10n.Param("plugin", info.PluginName))))
		}
	}
	return core.View{
		TestID:   "asset-import-summary",
		Style:    core.Style{Gap: 4},
		Children: rows,
	}
}

// assetThumbnailCanvas draws the asset item returns, and draws it again when a signal item reads changes, as when the asset's thumbnail finishes.
func assetThumbnailCanvas(ed *Editor, item func() AssetDrawerItem, w, h float32, audioPlaying bool, p theme.Palette) core.Node {
	checkerAlt := ui.Alpha(p.LineRaised, 0.36)
	return core.Canvas{
		Style: core.Style{
			Width:  core.Pct(100),
			Height: core.Pct(100),
		},
		Draw: func(d *core.Drawing, size core.Size) {
			it := item()
			sw, sh := float32(size.Width), float32(size.Height)
			if sw <= 0 || sh <= 0 {
				sw, sh = w, h
			}
			// Checkerboard background built strictly from Spec tokens.
			d.SetFillColor(p.Raised).FillRect(0, 0, sw, sh)
			const cell float32 = 8
			d.SetFillColor(checkerAlt)
			for y := float32(0); y < sh; y += cell {
				row := int(y / cell)
				for x := float32(0); x < sw; x += cell {
					if (row+int(x/cell))%2 == 0 {
						d.FillRect(x, y, min(cell, sw-x), min(cell, sh-y))
					}
				}
			}

			if it.Missing {
				return
			}
			if ed != nil && ed.drawPluginAssetPreview(d, it.Path, sw, sh) {
				return
			}
			if it.Kind == AssetKindFonts {
				return
			}

			if it.Kind == AssetKindAudio {
				wave := it.AudioWave
				if len(wave) == 0 {
					wave = synthWaveform(it.Path, 36)
				}
				padX := sw * 0.10
				usableW := max(16, sw-padX*2)
				usableH := sh * 0.62
				midY := sh / 2
				barCol := p.Accent.Fg
				if it.Proposed {
					barCol = p.Added.Fg
				}
				d.SetFillColor(barCol)
				step := usableW / float32(len(wave))
				barW := max(1.5, step*0.55)
				for i, amp := range wave {
					bh := max(2, amp*usableH)
					bx := padX + float32(i)*step
					d.FillRect(bx, midY-bh/2, barW, bh)
				}
				if audioPlaying {
					hx := padX + usableW*0.38
					d.SetFillColor(p.TextPrimary).FillRect(hx, sh*0.14, 1.5, sh*0.72)
				}
				return
			}

			// Sprite or Tileset with loaded image pixels/URI/Data.
			if it.Rect.W > 0 && it.Rect.H > 0 && hasImageSource(it.Image) {
				pad := min(sw, sh) * 0.14
				availW := max(8, sw-pad*2)
				availH := max(8, sh-pad*2)
				scale := min(availW/it.Rect.W, availH/it.Rect.H)
				dw, dh := it.Rect.W*scale, it.Rect.H*scale
				dx, dy := (sw-dw)/2, (sh-dh)/2
				d.DrawImageFrom(it.Image, it.Rect.X, it.Rect.Y, it.Rect.W, it.Rect.H, dx, dy, dw, dh)
				return
			}

			// Tileset fallback grid preview when image bytes are not decoded.
			if it.Kind == AssetKindTiles {
				gw := min(sw*0.62, 160)
				gh := min(sh*0.65, 112)
				gx, gy := (sw-gw)/2, (sh-gh)/2
				d.SetFillColor(p.LineRaised).FillRect(gx, gy, gw, gh)
				d.SetStrokeColor(p.Line).SetLineWidth(1.5)
				for x := gx; x <= gx+gw; x += 16 {
					d.BeginPath().MoveTo(x, gy).LineTo(x, gy+gh).Stroke()
				}
				for y := gy; y <= gy+gh; y += 16 {
					d.BeginPath().MoveTo(gx, y).LineTo(gx+gw, y).Stroke()
				}
			}
		},
	}
}

// assetDragViewportOverlay renders the floating drag status pill ("coin.png new Sprite on Actors · snapped to 16 px")
// and the bottom-right viewport hint ("Drop on an object to swap its sprite · Esc cancels") in Assets mode.
func assetDragViewportOverlay(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		p := ed.Palette(cx)
		bgOverlay := ui.Alpha(p.Bg, 0.92)
		inAssets := ed.LeftRailMode() == LeftRailAssets
		st := ed.AssetDragState()
		if !inAssets && !st.Active {
			return core.View{PointerEvents: core.PointerEventsNone}
		}

		var nodes []core.Node
		if inAssets && ed.ViewMode == ViewMode2D {
			vw, vh := ed.ViewportSize()
			nodes = append(nodes,
				core.Text{
					TestID: "assets-viewport-camera-label",
					Content: ed.T("assetDrawer.viewportCamera",
						l10n.Param("w", fmt.Sprintf("%.0f", vw)),
						l10n.Param("h", fmt.Sprintf("%.0f", vh)),
					),
					Style: core.Style{
						Position: core.Absolute,
						Left:     core.Pt(16),
						Top:      core.Pt(8),
						FontSize: 11,
						Color:    p.TextFaint,
					},
				},
				core.View{
					PointerEvents: core.PointerEventsNone,
					Style: core.Style{
						Position:     core.Absolute,
						Right:        core.Pt(16),
						Top:          core.Pt(6),
						Padding:      core.Symmetric(3, 8),
						CornerRadius: 6,
						Background:   bgOverlay,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
					},
					Children: []core.Node{
						core.Text{
							TestID:  "assets-viewport-drop-hint",
							Content: ed.T("assetDrawer.viewportDropHint"),
							Style: core.Style{
								FontSize: 11,
								Color:    p.TextSecondary,
							},
						},
					},
				},
			)
		}

		if st.Active && st.HoveringViewport {
			px := max(float32(12), st.CanvasX-120)
			py := max(float32(28), st.CanvasY-42)
			nodes = append(nodes, core.View{
				TestID: "asset-drag-pill",
				Style: core.Style{
					Position:     core.Absolute,
					Left:         core.Pt(core.Points(px)),
					Top:          core.Pt(core.Points(py)),
					Height:       core.Pt(24),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   bgOverlay,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(6),
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.Added.Fg,
						},
					},
					core.Text{
						Content: st.PillName,
						Style:   core.Style{FontSize: 11.5, FontWeight: 600, Color: p.TextPrimary},
					},
					core.Text{
						Content: st.PillDetail,
						Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
					},
				},
			})
		}

		return core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position: core.Absolute,
				Left:     core.Pt(0),
				Top:      core.Pt(0),
				Right:    core.Pt(0),
				Bottom:   core.Pt(0),
			},
			Children: nodes,
		}
	})
}
