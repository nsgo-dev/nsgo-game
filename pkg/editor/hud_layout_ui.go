package editor

import (
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// HUDLayoutView renders the full-window HUD and menu layout screen matching docs/design/editor/HUDLayout.dc.html
// using exclusively Spec color, spacing, radius, type, and focus-ring tokens from docs/design/editor/Spec.dc.html.
func HUDLayoutView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	promptDraft := core.NewSignal(cx, "")
	canvasW := core.NewSignal(cx, float32(848))
	canvasH := core.NewSignal(cx, float32(812))

	// Pause heavy left-rail / text-width-table / inspector rebuilds (which run gameui.CheckScreen
	// across project screens) while a touch drag streams mouse moves, and keep those subtrees
	// stably mounted across unrelated editor notifications (such as async project-wide problem
	// rechecks, disk-watch ticks, or overlay toggles) so in-flight pointer presses and focus
	// are never dropped.
	type hudStableKey struct {
		fp   uint64
		dark bool
	}
	var lastNonDragFP uint64
	stableRev := core.NewMemo(cx, func() hudStableKey {
		_ = rev.Get()
		if !ed.HUDTouchDragActive() {
			lastNonDragFP = ed.hudStableFingerprint()
		}
		return hudStableKey{fp: lastNonDragFP, dark: cx.Dark()}
	})
	stableTick := func() { _ = stableRev.Get() }

	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		return core.View{
			TestID: "hud-layout-screen",
			Role:   core.RoleRegion,
			Label:  ed.T("hudLayout.screenLabel"),
			Style: core.Style{
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Background: p.Bg,
				Overflow:   core.Hidden,
			},
			Children: []core.Node{
				// Cancel an active touch control drag on Escape.
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return ed.HUDTouchDragActive()
					},
					Then: func(cx *core.Scope) core.Node {
						cx.OnKey("escape", func() {
							ed.CancelHUDTouchDrag()
						})
						return core.View{
							PointerEvents: core.PointerEventsNone,
							Style: core.Style{
								Position: core.Absolute,
								Width:    core.Pt(0),
								Height:   core.Pt(0),
							},
						}
					},
				},
				hudHeaderView(cx, p, ed, rev),
				core.View{
					Style: core.Style{
						Direction: core.Row,
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						Overflow:  core.Hidden,
					},
					Children: []core.Node{
						hudLeftRailView(cx, p, ed, rev, stableTick),
						hudCenterViewportView(cx, p, ed, rev, stableTick, canvasW, canvasH),
						hudInspectorRailView(cx, p, ed, rev, stableTick, promptDraft),
					},
				},
			},
		}
	})
}

// hudHeaderView builds the 44 px top header with breadcrumb, Language segmented control, Search ⌘K, and Play.
func hudHeaderView(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	searchShortcut := FormatShortcut("mod+k", cx.Env().OS())
	type hudLangKey struct {
		locales string
		active  string
		dark    bool
	}
	langKey := core.NewMemo(cx, func() hudLangKey {
		_ = rev.Get()
		return hudLangKey{
			locales: strings.Join(ed.HUDLocales(), "\x00"),
			active:  ed.HUDLocale(),
			dark:    cx.Dark(),
		}
	})

	return core.View{
		TestID: "hud-header",
		Role:   core.RoleRegion,
		Label:  ed.T("hudLayout.headerLabel"),
		Style: core.Style{
			Height:      core.Pt(44),
			FlexShrink:  core.NoShrink,
			Direction:   core.Row,
			AlignItems:  core.AlignCenter,
			Gap:         12,
			Padding:     core.Symmetric(0, 12),
			Background:  p.Bg,
			Borders:     core.Edges{Bottom: 1},
			BorderColor: p.Line,
		},
		Children: []core.Node{
			// Left breadcrumb: brand badge + "<project> / screens / <screenFile>".
			core.View{
				TestID: "hud-breadcrumb",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.View{
						TestID: "hud-back-scene",
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.backToSceneEditor"),
						Style: core.Style{
							Height:       core.Pt(28),
							MinWidth:     core.Pt(28),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(0, 4),
							CornerRadius: 6,
							Hover:        &core.Style{Background: p.Raised},
							FocusVisible: p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.SetHUDLayoutOpen(false)
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(22),
									Height:         core.Pt(22),
									CornerRadius:   6,
									Background:     p.Accent.Fg,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								Children: []core.Node{
									core.SVGView{
										SVG:   lucide.ArrowLeft(),
										Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: p.Accent.OnFill},
									},
								},
							},
							core.Text{
								TestID: "hud-breadcrumb-project",
								ContentFunc: func() string {
									_ = rev.Get()
									return ed.HUDProjectName()
								},
								Style: core.Style{
									FontSize:   12.5,
									FontWeight: core.FontWeightSemibold,
									Color:      p.TextPrimary,
								},
							},
						},
					},
					core.Text{Content: "/", Style: core.Style{FontSize: 12.5, Color: p.TextFaint}},
					core.Text{Content: ed.T("hudLayout.breadcrumbScreens"), Style: core.Style{FontSize: 12.5, Color: p.TextMuted}},
					core.Text{Content: "/", Style: core.Style{FontSize: 12.5, Color: p.TextFaint}},
					core.Text{
						TestID: "hud-breadcrumb-file",
						ContentFunc: func() string {
							_ = rev.Get()
							sp := ed.HUDActiveScreenPath()
							if sp == "" {
								return ed.T("hudLayout.breadcrumbNone")
							}
							return screenFileName(sp, "")
						},
						Style: core.Style{
							FontSize: 12.5,
							Color:    p.TextMuted,
						},
					},
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			// Center Language segmented control.
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.language"),
						Style:   core.Style{FontSize: 12.5, Color: p.TextFaint},
					},
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = langKey.Get()
						p := ed.Palette(cx)
						locales := ed.HUDLocales()
						active := ed.HUDLocale()
						btns := make([]core.Node, 0, len(locales))
						for _, loc := range locales {
							l := loc
							on := l == active
							bg := core.Transparent
							fg := p.TextFaint
							if on {
								bg = p.LineRaised
								fg = p.TextPrimary
							}
							btns = append(btns, core.View{
								TestID: "hud-lang-" + l,
								Role:   core.RoleButton,
								Label:  ed.T("hudLayout.languageItemLabel", l10n.Param("language", hudLocaleLabel(l))),
								Style: core.Style{
									Height:         core.Pt(24),
									MinWidth:       core.Pt(28),
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Padding:        core.Symmetric(0, 10),
									CornerRadius:   6,
									Background:     bg,
									FocusVisible:   p.FocusRing(2),
								},
								OnPress: func(core.PressEvent) {
									ed.SetHUDLocale(l)
								},
								Children: []core.Node{
									core.Text{
										Content: hudLocaleLabel(l),
										Style: core.Style{
											FontSize:   12,
											FontWeight: core.FontWeightMedium,
											Color:      fg,
										},
									},
								},
							})
						}
						return core.View{
							TestID: "hud-language-group",
							Role:   core.RoleGroup,
							Label:  ed.T("hudLayout.language"),
							Style: core.Style{
								Direction:    core.Row,
								Gap:          2,
								Padding:      core.All(3),
								CornerRadius: 8,
								Background:   p.Raised,
								BorderWidth:  1,
								BorderColor:  p.LineRaised,
							},
							Children: btns,
						}
					}),
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			// Right actions: Search ⌘K and Play.
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.View{
						TestID: "hud-search-btn",
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.searchButtonLabel", l10n.Param("key", searchShortcut)),
						Style: core.Style{
							Height:       core.Pt(30),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(0, 10),
							CornerRadius: 8,
							Background:   p.Raised,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
							Hover:        &core.Style{Background: p.LineRaised},
							FocusVisible: p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.ToggleCommandPalette()
						},
						Children: []core.Node{
							core.SVGView{
								SVG:   lucide.Search(),
								Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: p.TextFaint},
							},
							core.Text{
								Content: ed.T("hudLayout.search"),
								Style:   core.Style{FontSize: 12.5, Color: p.TextFaint},
							},
							core.Text{
								Content: searchShortcut,
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   11,
									Color:      p.TextFaint,
								},
							},
						},
					},
					core.View{
						TestID: "hud-play-btn",
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.play"),
						Style: core.Style{
							Height:       core.Pt(30),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(0, 14),
							CornerRadius: 8,
							Background:   p.TextPrimary,
							FocusVisible: p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							if ed.Playing() {
								ed.report(ed.Stop())
							} else {
								ed.SetHUDLayoutOpen(false)
								ed.report(ed.Play())
							}
						},
						Children: []core.Node{
							core.SVGView{
								SVG:   lucide.Play(),
								Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: p.OnTextPrimary},
							},
							core.Text{
								ContentFunc: func() string {
									_ = rev.Get()
									if ed.Playing() {
										return ed.T("hudLayout.stop")
									}
									return ed.T("hudLayout.play")
								},
								Style: core.Style{
									FontSize:   12.5,
									FontWeight: core.FontWeightSemibold,
									Color:      p.OnTextPrimary,
								},
							},
						},
					},
				},
			},
		},
	}
}

// hudLeftRailView builds the 232 px left rail: SCREENS list, NODES tree, and bottom manual-scope note.
func hudLeftRailView(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], stableTick func()) core.Node {
	return core.View{
		TestID: "hud-left-rail",
		Role:   core.RoleRegion,
		Label:  ed.T("hudLayout.leftRailLabel"),
		Style: core.Style{
			Width:       core.Pt(232),
			FlexShrink:  core.NoShrink,
			Background:  p.Bg,
			Borders:     core.Edges{Right: 1},
			BorderColor: p.Line,
			Overflow:    core.Hidden,
		},
		Children: []core.Node{
			// SCREENS header.
			core.View{
				Style: core.Style{
					Height:     core.Pt(36),
					FlexShrink: core.NoShrink,
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Padding:    core.Symmetric(0, 14),
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.screensHeading"),
						Style: core.Style{
							FontSize:      11,
							FontWeight:    core.FontWeightSemibold,
							LetterSpacing: 0.66,
							Color:         p.TextFaint,
						},
					},
				},
			},
			// SCREENS list.
			core.Dynamic(func(cx *core.Scope) core.Node {
				stableTick()
				p := ed.Palette(cx)
				screens := ed.HUDScreens()
				activePath := ed.HUDActiveScreenPath()
				if len(screens) == 0 {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(4, 14)},
						Children: []core.Node{
							core.Text{
								TestID:  "hud-screens-empty",
								Content: ed.T("hudLayout.noScreens"),
								Style:   core.Style{FontSize: 12, Color: p.TextFaint},
							},
						},
					}
				}
				rows := make([]core.Node, 0, len(screens))
				seenName := make(map[string]int, len(screens))
				for _, sc := range screens {
					entry := sc
					seenName[entry.Name]++
					idSuffix := ""
					if seenName[entry.Name] > 1 {
						idSuffix = fmt.Sprintf("-%d", seenName[entry.Name])
					}
					on := entry.Path == activePath
					meta := ed.T("hudLayout.screenNodesCount", l10n.Param("count", entry.NodeCount))
					metaColor := p.TextFaint
					if entry.LoadErr != nil {
						meta = ed.T("hudLayout.screenError")
						metaColor = p.Removed.Fg
					} else if entry.ProblemCount > 0 {
						meta = ed.Plural("hudLayout.screenProblems", entry.ProblemCount)
						if on {
							metaColor = p.Removed.Fg
						}
					}
					bg := core.Transparent
					fg := p.TextMuted
					if on {
						bg = ui.Alpha(p.Accent.Fg, 0.14)
						fg = p.TextPrimary
					}
					rows = append(rows, core.View{
						TestID: "hud-screen-" + entry.Name + idSuffix,
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.screenItemLabel", l10n.Param("name", entry.Name), l10n.Param("meta", meta)),
						Style: core.Style{
							Height:       core.Pt(28),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(0, 8),
							CornerRadius: 6,
							Background:   bg,
							Hover:        &core.Style{Background: p.Raised},
							FocusVisible: p.FocusRing(-2),
						},
						OnPress: func(core.PressEvent) {
							_ = ed.OpenHUDScreen(entry.Path)
						},
						Children: []core.Node{
							core.Text{
								Content: entry.Name,
								Style: core.Style{
									FlexGrow: 1,
									FontSize: 12.5,
									Color:    fg,
								},
							},
							core.Text{
								TestID:  "hud-screen-meta-" + entry.Name + idSuffix,
								Content: meta,
								Style: core.Style{
									FontSize: 11,
									Color:    metaColor,
								},
							},
						},
					})
				}
				return core.View{
					TestID:   "hud-screens-list",
					Style:    core.Style{Padding: core.Symmetric(0, 6), Gap: 2},
					Children: rows,
				}
			}),
			// NODES header.
			core.View{
				Style: core.Style{
					Height:         core.Pt(36),
					FlexShrink:     core.NoShrink,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Edges{Top: 8, Left: 14, Right: 14},
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.nodesHeading"),
						Style: core.Style{
							FontSize:      11,
							FontWeight:    core.FontWeightSemibold,
							LetterSpacing: 0.66,
							Color:         p.TextFaint,
						},
					},
					core.Text{
						TestID: "hud-nodes-filename",
						ContentFunc: func() string {
							_ = rev.Get()
							sp := ed.HUDActiveScreenPath()
							if sp == "" {
								return ""
							}
							return screenFileName(sp, "")
						},
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightMedium,
							Color:      p.TextFaint,
						},
					},
				},
			},
			// NODES scrollable tree.
			ui.ScrollView{
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						stableTick()
						p := ed.Palette(cx)
						tree := ed.HUDTree()
						selID := ed.HUDSelectedNodeID()
						rows := make([]core.Node, 0, len(tree))
						for _, row := range tree {
							r := row
							on := r.ID != "" && r.ID == selID
							bg := core.Transparent
							fg := p.TextMuted
							if r.Instanced {
								fg = p.TextFaint
							}
							if on {
								bg = ui.Alpha(p.Accent.Fg, 0.14)
								fg = p.TextPrimary
							}
							rowChildren := []core.Node{
								core.View{
									Style: core.Style{
										Width:      core.Pt(core.Points(r.Depth * 14)),
										FlexShrink: core.NoShrink,
									},
								},
							}
							if !r.Instanced && r.FragmentPath != "" {
								rowChildren = append(rowChildren, core.SVGView{
									SVG:   lucide.Layers(),
									Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: p.Accent.Fg, FlexShrink: core.NoShrink},
								})
							} else if r.Instanced {
								rowChildren = append(rowChildren, core.SVGView{
									SVG:   lucide.Lock(),
									Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), Color: p.TextFaint, FlexShrink: core.NoShrink},
								})
							}
							rowChildren = append(rowChildren, core.Text{
								Content: r.Name,
								Style: core.Style{
									FlexGrow: 1,
									FontSize: 12.5,
									Color:    fg,
								},
							})
							if r.Instanced && r.HasOverrides {
								rowChildren = append(rowChildren, core.View{
									TestID: "hud-tree-override-" + r.ID,
									Style: core.Style{
										Width:        core.Pt(6),
										Height:       core.Pt(6),
										CornerRadius: 3,
										Background:   p.Accent.Fg,
										FlexShrink:   core.NoShrink,
									},
								})
							}
							if r.HasProblem {
								rowChildren = append(rowChildren, core.View{
									TestID: "hud-tree-problem-" + r.ID,
									Label:  ed.T("hudLayout.nodeHasProblem"),
									Style: core.Style{
										Width:        core.Pt(6),
										Height:       core.Pt(6),
										CornerRadius: 3,
										Background:   p.Removed.Fg,
										FlexShrink:   core.NoShrink,
									},
								})
							}
							if r.AnchorTag != "" {
								rowChildren = append(rowChildren, core.Text{
									Content: r.AnchorTag,
									Style: core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   11,
										Color:      p.TextFaint,
										FlexShrink: core.NoShrink,
									},
								})
							}
							testID := "hud-tree-root"
							label := ed.T("hudLayout.treeScreenLabel", l10n.Param("name", r.Name))
							if r.ID != "" {
								testID = "hud-tree-" + r.ID
								label = ed.T("hudLayout.treeNodeLabel", l10n.Param("name", r.Name))
							}
							rows = append(rows, core.View{
								TestID: testID,
								Role:   core.RoleButton,
								Label:  label,
								Style: core.Style{
									Height:       core.Pt(28),
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          8,
									Padding:      core.Symmetric(0, 8),
									CornerRadius: 6,
									Background:   bg,
									Hover:        &core.Style{Background: p.Raised},
									FocusVisible: p.FocusRing(-2),
								},
								OnPress: func(core.PressEvent) {
									if r.ID != "" {
										ed.SelectHUDNode(r.ID)
									}
								},
								Children: rowChildren,
							})
						}
						return core.View{
							TestID:   "hud-nodes-tree",
							Style:    core.Style{Padding: core.Symmetric(0, 6), Gap: 2},
							Children: rows,
						}
					}),
				},
			},
			// Footer hint.
			core.View{
				TestID: "hud-rail-footer",
				Style: core.Style{
					FlexShrink:  core.NoShrink,
					Padding:     core.Symmetric(12, 14),
					Borders:     core.Edges{Top: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.railFooterHint"),
						Style: core.Style{
							FontSize:   12,
							LineHeight: 18,
							Color:      p.TextFaint,
						},
					},
				},
			},
		},
	}
}

// hudCenterViewportView builds the center column: sub-header with 4 overlay switches, the 4-device canvas, and the TEXT WIDTH, PX table.
func hudCenterViewportView(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], stableTick func(), canvasW, canvasH *core.Signal[float32]) core.Node {
	type hudStageMode struct {
		kind   string
		path   string
		errMsg string
		dark   bool
	}
	stageMode := core.NewMemo(cx, func() hudStageMode {
		_ = rev.Get()
		dark := cx.Dark()
		if loadErr := ed.HUDLoadErr(); loadErr != nil {
			return hudStageMode{kind: "error", path: ed.HUDActiveScreenPath(), errMsg: loadErr.Error(), dark: dark}
		}
		if rec := ed.activeHUDScreenRecord(); rec == nil || rec.doc == nil {
			return hudStageMode{kind: "empty", dark: dark}
		}
		return hudStageMode{kind: "ok", dark: dark}
	})
	overlaySwitch := func(key, label string, activeFn func(HUDOverlays) bool, swatch core.Node) core.Node {
		return core.View{
			TestID: "hud-overlay-" + key,
			Role:   core.RoleSwitch,
			Label:  label,
			Checked: func() bool {
				_ = rev.Get()
				return activeFn(ed.HUDOverlays())
			},
			StyleFunc: func() core.Style {
				_ = rev.Get()
				p := ed.Palette(cx)
				on := activeFn(ed.HUDOverlays())
				bg := core.Transparent
				border := core.Transparent
				if on {
					bg = p.Raised
					border = p.LineRaised
				}
				return core.Style{
					Height:       core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(0, 10),
					CornerRadius: 8,
					Background:   bg,
					BorderWidth:  1,
					BorderColor:  border,
					Hover:        &core.Style{Background: p.Raised},
					FocusVisible: p.FocusRing(2),
				}
			},
			OnPress: func(core.PressEvent) {
				ed.ToggleHUDOverlay(key)
			},
			Children: []core.Node{
				swatch,
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						_ = rev.Get()
						p := ed.Palette(cx)
						col := p.TextFaint
						if activeFn(ed.HUDOverlays()) {
							col = p.TextPrimary
						}
						return core.Style{
							FontSize: 12.5,
							Color:    col,
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "hud-center",
		Role:   core.RoleRegion,
		Label:  ed.T("hudLayout.centerRegionLabel"),
		Style: core.Style{
			FlexGrow:   1,
			FlexBasis:  core.Pt(0),
			Background: p.Panel,
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			// Sub-header bar: "All sizes", design size caption, 4 overlay switches.
			core.View{
				TestID: "hud-viewport-header",
				Style: core.Style{
					Height:      core.Pt(44),
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         12,
					Padding:     core.Symmetric(0, 16),
					Background:  p.Bg,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.allSizes"),
						Style: core.Style{
							FontSize:   14,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextPrimary,
						},
					},
					core.Text{
						TestID: "hud-design-caption",
						ContentFunc: func() string {
							_ = rev.Get()
							doc := ed.HUDActiveScreen()
							w, h := float32(640), float32(360)
							if doc != nil && doc.DesignWidth > 0 && doc.DesignHeight > 0 {
								w, h = doc.DesignWidth, doc.DesignHeight
							}
							return ed.T("hudLayout.designCaption",
								l10n.Param("width", formatHUDPoints(w)),
								l10n.Param("height", formatHUDPoints(h)),
							)
						},
						Style: core.Style{
							FontSize: 12.5,
							Color:    p.TextFaint,
						},
					},
					core.View{Style: core.Style{FlexGrow: 1}},
					overlaySwitch("safe", ed.T("hudLayout.overlay.safeAreas"), func(o HUDOverlays) bool { return o.SafeAreas }, core.View{
						Style: core.Style{
							Width:        core.Pt(10),
							Height:       core.Pt(10),
							CornerRadius: 2,
							Background:   ui.Alpha(p.Warning.Fg, 0.10),
							BorderWidth:  1,
							BorderColor:  p.Warning.Fg,
						},
					}),
					overlaySwitch("anchors", ed.T("hudLayout.overlay.anchors"), func(o HUDOverlays) bool { return o.Anchors }, core.View{
						Style: core.Style{
							Width:        core.Pt(8),
							Height:       core.Pt(8),
							CornerRadius: 2,
							Background:   p.Accent.Fg,
						},
					}),
					overlaySwitch("touch", ed.T("hudLayout.overlay.touchAreas"), func(o HUDOverlays) bool { return o.TouchAreas }, core.View{
						Style: core.Style{
							Width:        core.Pt(10),
							Height:       core.Pt(10),
							CornerRadius: 5,
							BorderWidth:  1.5,
							BorderColor:  p.Accent.Fg,
						},
					}),
					overlaySwitch("focus", ed.T("hudLayout.overlay.focusOrder"), func(o HUDOverlays) bool { return o.FocusOrder }, core.View{
						Style: core.Style{
							Width:        core.Pt(10),
							Height:       core.Pt(10),
							CornerRadius: 5,
							Background:   p.Accent.Fg,
						},
					}),
				},
			},
			// Optional state picker bar shown when the active screen declares named node states.
			hudStateBarView(cx, ed, rev),
			// Interactive multi-size canvas + floating TEXT WIDTH, PX table.
			core.View{
				TestID: "hud-viewport-stage",
				Style: core.Style{
					FlexGrow:   1,
					FlexBasis:  core.Pt(0),
					Position:   core.Relative,
					Background: p.Panel,
					Overflow:   core.Hidden,
				},
				OnLayout: func(b core.Bounds) {
					w, h := float32(b.Size.Width), float32(b.Size.Height)
					if w > 0 && h > 0 {
						canvasW.Set(w)
						canvasH.Set(h)
						ed.hud.canvasW = w
						ed.hud.canvasH = h
					}
				},
				OnMouseDown: func(ev core.MouseButtonEvent) {
					if ev.Button != core.MouseButtonLeft {
						return
					}
					x, y := float32(ev.Position.X), float32(ev.Position.Y)
					w, h := canvasW.Get(), canvasH.Get()
					if ed.BeginHUDTouchDrag(x, y, w, h) {
						return
					}
					if hit, _ := ed.HitTestHUDCanvas(x, y, w, h); hit != "" {
						ed.SelectHUDNode(hit)
					}
				},
				OnMouseMove: func(ev core.MouseEvent) {
					if !ed.HUDTouchDragActive() {
						return
					}
					if ev.PressedButton != core.MouseButtonLeft {
						ed.report(ed.EndHUDTouchDrag())
						return
					}
					ed.UpdateHUDTouchDrag(float32(ev.Position.X), float32(ev.Position.Y))
				},
				OnMouseUp: func(ev core.MouseButtonEvent) {
					if ev.Button == core.MouseButtonLeft && ed.HUDTouchDragActive() {
						ed.report(ed.EndHUDTouchDrag())
					}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						m := stageMode.Get()
						p := ed.Palette(cx)
						if m.kind == "error" {
							if loadErr := ed.HUDLoadErr(); loadErr != nil {
								return hudErrorStateView(ed, p, m.path, loadErr)
							}
						}
						if m.kind == "empty" {
							return hudEmptyStateView(ed, p)
						}
						return core.Canvas{
							TestID: "hud-multisize-canvas",
							Label:  ed.T("hudLayout.multiSizeCanvasLabel"),
							Style: core.Style{
								Width:  core.Pct(100),
								Height: core.Pct(100),
							},
							Draw: func(d *core.Drawing, size core.Size) {
								_ = rev.Get()
								drawHUDMultiSizeCanvas(d, size, ed, ed.Palette(cx))
							},
						}
					}),
					core.View{
						TestID:        "hud-floating-tables",
						PointerEvents: core.PointerEventsBoxNone,
						Style: core.Style{
							Position:   core.Absolute,
							Right:      core.Pt(24),
							Bottom:     core.Pt(24),
							AlignItems: core.AlignEnd,
							Gap:        8,
						},
						Children: []core.Node{
							hudColorVisionPanelView(cx, ed, stableTick),
							hudTextWidthTableView(cx, ed, stableTick),
						},
					},
				},
			},
		},
	}
}

func hudStateBarView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	type hudStateBarKey struct {
		sig  string
		dark bool
	}
	barKey := core.NewMemo(cx, func() hudStateBarKey {
		_ = rev.Get()
		sets := ed.HUDStateSets()
		if len(sets) == 0 {
			return hudStateBarKey{dark: cx.Dark()}
		}
		var b strings.Builder
		for _, info := range sets {
			b.WriteString(info.NodeID)
			b.WriteByte('.')
			b.WriteString(info.Set)
			b.WriteByte('=')
			b.WriteString(ed.HUDPreviewState(info.NodeID, info.Set))
			b.WriteByte('[')
			b.WriteString(strings.Join(info.Values, ","))
			b.WriteString("];")
		}
		return hudStateBarKey{sig: b.String(), dark: cx.Dark()}
	})

	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = barKey.Get()
		sets := ed.HUDStateSets()
		if len(sets) == 0 {
			return nil
		}
		p := ed.Palette(cx)
		children := make([]core.Node, 0, len(sets)+1)
		children = append(children, core.Text{
			Content: ed.T("hudLayout.states"),
			Style: core.Style{
				FontSize: 12.5,
				Color:    p.TextFaint,
			},
		})
		for _, info := range sets {
			nodeID := info.NodeID
			setName := info.Set
			activeVal := ed.HUDPreviewState(nodeID, setName)
			setLabel := nodeID + "." + setName

			btns := make([]core.Node, 0, len(info.Values))
			for _, val := range info.Values {
				v := val
				on := v == activeVal
				bg := core.Transparent
				fg := p.TextFaint
				if on {
					bg = p.LineRaised
					fg = p.TextPrimary
				}
				btns = append(btns, core.View{
					TestID: "hud-state-" + nodeID + "-" + setName + "-" + v,
					Role:   core.RoleButton,
					Label: ed.T("hudLayout.stateValueLabel",
						l10n.Param("set", setLabel),
						l10n.Param("value", v),
					),
					Style: core.Style{
						Height:         core.Pt(22),
						MinWidth:       core.Pt(28),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Padding:        core.Symmetric(0, 8),
						CornerRadius:   6,
						Background:     bg,
						FocusVisible:   p.FocusRing(2),
					},
					OnPress: func(core.PressEvent) {
						ed.SetHUDPreviewState(nodeID, setName, v)
					},
					Children: []core.Node{
						core.Text{
							Content: v,
							Style: core.Style{
								FontSize:   11.5,
								FontWeight: core.FontWeightMedium,
								Color:      fg,
							},
						},
					},
				})
			}

			children = append(children, core.View{
				TestID: "hud-state-group-" + nodeID + "-" + setName,
				Role:   core.RoleGroup,
				Label:  setLabel,
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
				},
				Children: []core.Node{
					core.Text{
						Content: setLabel,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							Color:      p.TextMuted,
						},
					},
					core.View{
						Style: core.Style{
							Direction:    core.Row,
							Gap:          2,
							Padding:      core.All(2),
							CornerRadius: 8,
							Background:   p.Raised,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
						},
						Children: btns,
					},
				},
			})
		}
		return core.View{
			TestID: "hud-state-bar",
			Role:   core.RoleRegion,
			Label:  ed.T("hudLayout.statePickerLabel"),
			Style: core.Style{
				Height:      core.Pt(36),
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         12,
				Padding:     core.Symmetric(0, 16),
				Background:  p.Bg,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
				Overflow:    core.Hidden,
			},
			Children: children,
		}
	})
}

func hudEmptyStateView(ed *Editor, p theme.Palette) core.Node {
	return core.View{
		TestID: "hud-empty-state",
		Style: core.Style{
			Width:          core.Pct(100),
			Height:         core.Pct(100),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(24),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(360),
					Padding:      core.All(16),
					Gap:          8,
					CornerRadius: 12,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.emptyTitle"),
						Style: core.Style{
							FontSize:   14,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextPrimary,
						},
					},
					core.Text{
						Content: ed.T("hudLayout.emptyBody"),
						Style: core.Style{
							FontSize:   12.5,
							LineHeight: 18,
							Color:      p.TextMuted,
						},
					},
				},
			},
		},
	}
}

func hudErrorStateView(ed *Editor, p theme.Palette, path string, err error) core.Node {
	return core.View{
		TestID: "hud-error-state",
		Style: core.Style{
			Width:          core.Pct(100),
			Height:         core.Pct(100),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(24),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(440),
					Padding:      core.All(16),
					Gap:          8,
					CornerRadius: 12,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.Removed.Fg,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.errorTitle", l10n.Param("file", screenFileName(path, ""))),
						Style: core.Style{
							FontSize:   14,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextPrimary,
						},
					},
					core.Text{
						TestID:  "hud-error-message",
						Content: err.Error(),
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							LineHeight: 17,
							Color:      p.Removed.Fg,
						},
					},
				},
			},
		},
	}
}

// hudTextWidthTableView renders the floating "TEXT WIDTH, PX" table at the bottom-right of the viewport stage.
func hudTextWidthTableView(cx *core.Scope, ed *Editor, stableTick func()) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		stableTick()
		p := ed.Palette(cx)
		rows := ed.HUDTextWidths()
		if len(rows) == 0 {
			return nil
		}
		locales := ed.HUDLocales()
		selID := ed.HUDSelectedNodeID()

		headerCells := []core.Node{
			core.Text{
				Content: ed.T("hudLayout.textWidthHeading"),
				Style: core.Style{
					FlexGrow:      1,
					FontSize:      11,
					FontWeight:    core.FontWeightSemibold,
					LetterSpacing: 0.66,
					Color:         p.TextFaint,
				},
			},
			core.Text{
				Content: ed.T("hudLayout.textWidthBox"),
				Style: core.Style{
					Width:         core.Pt(40),
					TextAlign:     core.TextAlignEnd,
					FontSize:      11,
					FontWeight:    core.FontWeightSemibold,
					LetterSpacing: 0.66,
					Color:         p.TextFaint,
				},
			},
		}
		for _, loc := range locales {
			headerCells = append(headerCells, core.Text{
				Content: hudLocaleShortHeader(loc),
				Style: core.Style{
					Width:         core.Pt(52),
					TextAlign:     core.TextAlignEnd,
					FontSize:      11,
					FontWeight:    core.FontWeightSemibold,
					LetterSpacing: 0.66,
					Color:         p.TextFaint,
				},
			})
		}

		tableRows := make([]core.Node, 0, len(rows)+1)
		tableRows = append(tableRows, core.View{
			Style: core.Style{
				Height:     core.Pt(32),
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
				Padding:    core.Symmetric(0, 12),
			},
			Children: headerCells,
		})

		for _, r := range rows {
			row := r
			on := row.NodeID == selID
			bg := core.Transparent
			nameColor := p.TextSecondary
			if on {
				bg = ui.Alpha(p.Accent.Fg, 0.14)
				nameColor = p.TextPrimary
			}
			cells := []core.Node{
				core.Text{
					Content: row.NodeID,
					Style: core.Style{
						FlexGrow: 1,
						FontSize: 12,
						Color:    nameColor,
					},
				},
				core.Text{
					TestID:  "hud-text-width-box-" + row.NodeID,
					Content: row.BoxLabel,
					Style: core.Style{
						Width:      core.Pt(40),
						TextAlign:  core.TextAlignEnd,
						FontFamily: core.FontMonospace,
						FontSize:   11.5,
						Color:      p.TextFaint,
					},
				},
			}
			for _, loc := range locales {
				val := formatHUDPoints(row.Widths[loc])
				col := p.TextMuted
				if row.Overflow[loc] > 0 {
					col = p.Removed.Fg
				}
				cells = append(cells, core.Text{
					TestID:  "hud-text-width-" + row.NodeID + "-" + loc,
					Content: val,
					Style: core.Style{
						Width:      core.Pt(52),
						TextAlign:  core.TextAlignEnd,
						FontFamily: core.FontMonospace,
						FontSize:   11.5,
						Color:      col,
					},
				})
			}
			tableRows = append(tableRows, core.View{
				TestID: "hud-text-width-row-" + row.NodeID,
				Role:   core.RoleButton,
				Label:  ed.T("hudLayout.textWidthRowLabel", l10n.Param("id", row.NodeID)),
				Style: core.Style{
					Height:       core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(0, 12),
					Background:   bg,
					Hover:        &core.Style{Background: p.Raised},
					FocusVisible: p.FocusRing(-2),
				},
				OnPress: func(core.PressEvent) {
					ed.SelectHUDNode(row.NodeID)
				},
				Children: cells,
			})
		}

		cardW := core.Points(220 + len(locales)*60)
		if cardW < 328 {
			cardW = 328
		}
		return core.View{
			TestID: "hud-text-width-table",
			Role:   core.RoleRegion,
			Label:  ed.T("hudLayout.textWidthRegionLabel"),
			Style: core.Style{
				Width:        core.Pt(cardW),
				Padding:      core.Edges{Bottom: 8},
				CornerRadius: 12,
				Background:   p.Panel,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
			},
			Children: tableRows,
		}
	})
}

// hudInspectorRailView builds the 360 px right rail: node header, ANCHOR 3×3 + fill, SIZE/Spacing/Order,
// TEXT + zoomed overflow detail, GAME CHECK list + Ask agent button, and bottom composer.
func hudInspectorRailView(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], stableTick func(), promptDraft *core.Signal[string]) core.Node {
	return core.View{
		TestID: "hud-inspector-rail",
		Role:   core.RoleRegion,
		Label:  ed.T("hudLayout.inspectorRegionLabel"),
		Style: core.Style{
			Width:       core.Pt(360),
			FlexShrink:  core.NoShrink,
			Background:  p.Panel,
			Borders:     core.Edges{Left: 1},
			BorderColor: p.Line,
			Overflow:    core.Hidden,
		},
		Children: []core.Node{
			// Selected node header.
			core.View{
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
						TestID: "hud-inspector-node-name",
						ContentFunc: func() string {
							_ = rev.Get()
							doc := ed.HUDActiveScreen()
							if doc == nil {
								return ed.T("hudLayout.noScreenSelected")
							}
							display, err := ed.HUDResolvedActiveScreen()
							if err != nil || display == nil {
								display = doc
							}
							n := findHUDNode(display.Nodes, ed.HUDSelectedNodeID())
							if n == nil {
								return screenDisplayName(ed.HUDActiveScreenPath(), doc)
							}
							return n.ID
						},
						Style: core.Style{
							FontSize:   14,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextPrimary,
						},
					},
					core.Text{
						TestID: "hud-inspector-node-type",
						ContentFunc: func() string {
							_ = rev.Get()
							doc := ed.HUDActiveScreen()
							if doc == nil {
								return ""
							}
							selID := ed.HUDSelectedNodeID()
							if authored := findHUDNode(doc.Nodes, selID); authored != nil && authored.Screen != "" {
								return ed.T("hudLayout.fragmentType", l10n.Param("file", path.Base(authored.Screen)))
							}
							display, err := ed.HUDResolvedActiveScreen()
							if err != nil || display == nil {
								display = doc
							}
							n := findHUDNode(display.Nodes, selID)
							if _, isInst := ed.HUDNodeIsInstanced(selID); isInst {
								if lbl := hudNodeTypeLabel(n); lbl != "" {
									return lbl + " · " + ed.T("hudLayout.instancedTag")
								}
								return ed.T("hudLayout.instancedTag")
							}
							return hudNodeTypeLabel(n)
						},
						Style: core.Style{
							FontSize: 12.5,
							Color:    p.TextFaint,
						},
					},
				},
			},
			// Scrollable inspector body.
			ui.ScrollView{
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						stableTick()
						p := ed.Palette(cx)
						doc := ed.HUDActiveScreen()
						if doc == nil {
							return core.View{
								Style: core.Style{Padding: core.All(16)},
								Children: []core.Node{
									core.Text{
										Content: ed.T("hudLayout.inspectorEmptyHint"),
										Style:   core.Style{FontSize: 12.5, LineHeight: 18, Color: p.TextFaint},
									},
								},
							}
						}
						display, resErr := ed.HUDResolvedActiveScreen()
						if resErr != nil || display == nil {
							display = doc
						}
						selID := ed.HUDSelectedNodeID()
						sel := findHUDNode(display.Nodes, selID)
						if sel == nil && len(display.Nodes) > 0 {
							sel = &display.Nodes[0]
						}
						sections := make([]core.Node, 0, 6)
						if sel != nil {
							if fragPath, isInst := ed.HUDNodeIsInstanced(sel.ID); isInst {
								sections = append(sections,
									hudInstancedBannerView(p, ed, fragPath),
									hudReadOnlyLayoutSummaryView(p, ed, sel),
									hudOverridesSectionView(cx, p, ed, sel),
								)
								if sel.TextKey != "" {
									sections = append(sections, hudTextSectionView(p, ed, sel))
								}
							} else if authored := findHUDNode(doc.Nodes, sel.ID); authored != nil && authored.Screen != "" {
								sections = append(sections,
									hudFragmentInstanceSectionView(p, ed, authored),
									hudAnchorSectionView(p, ed, authored),
									hudSizeAndLayoutSectionView(p, ed, doc, authored),
								)
							} else {
								sections = append(sections,
									hudAnchorSectionView(p, ed, sel),
									hudSizeAndLayoutSectionView(p, ed, doc, sel),
								)
								if sel.TextKey != "" {
									sections = append(sections, hudTextSectionView(p, ed, sel))
								}
							}
						}
						sections = append(sections, hudGameCheckSectionView(p, ed, display))
						return core.View{
							Style: core.Style{
								Padding: core.All(16),
								Gap:     16,
							},
							Children: sections,
						}
					}),
				},
			},
			// Bottom agent composer.
			hudComposerView(cx, p, ed, promptDraft),
		},
	}
}

func hudInstancedBannerView(p theme.Palette, ed *Editor, fragPath string) core.Node {
	children := []core.Node{
		core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStart,
				Gap:        8,
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   lucide.Lock(),
					Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: p.Accent.Fg, Margin: core.Edges{Top: 3}, FlexShrink: core.NoShrink},
				},
				core.Text{
					Content: ed.T("hudLayout.instancedBanner", l10n.Param("file", path.Base(fragPath))),
					Style: core.Style{
						FlexGrow:   1,
						FontSize:   12,
						LineHeight: 17,
						Color:      p.TextSecondary,
					},
				},
			},
		},
	}
	if slices.ContainsFunc(ed.HUDScreens(), func(s HUDScreenEntry) bool { return s.Path == fragPath }) {
		fp := fragPath
		children = append(children, core.View{
			TestID: "hud-open-fragment",
			Role:   core.RoleButton,
			Label:  ed.T("hudLayout.fragmentOpen"),
			Style: core.Style{
				Height:       core.Pt(26),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          6,
				Padding:      core.Symmetric(0, 10),
				CornerRadius: 6,
				Background:   p.LineRaised,
				Hover:        &core.Style{Background: p.Raised},
				FocusVisible: p.FocusRing(2),
				AlignSelf:    core.AlignStart,
			},
			OnPress: func(core.PressEvent) {
				ed.report(ed.OpenHUDScreen(fp))
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   lucide.ExternalLink(),
					Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: p.TextSecondary},
				},
				core.Text{
					Content: ed.T("hudLayout.fragmentOpen"),
					Style:   core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: p.TextPrimary},
				},
			},
		})
	}
	return core.View{
		TestID: "hud-instanced-banner",
		Style: core.Style{
			Padding:      core.All(10),
			Gap:          8,
			CornerRadius: 8,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
		},
		Children: children,
	}
}

func hudReadOnlyLayoutSummaryView(p theme.Palette, ed *Editor, sel *gameui.ScreenNodeDoc) core.Node {
	selAnchor := sel.EffectiveAnchor()
	anchorWords := hudAnchorWordsLocalized(ed, selAnchor)
	sizeSummary := formatHUDPoints(sel.Width) + " × " + formatHUDPoints(sel.Height)
	if sel.Anchor == gameui.AnchorFill {
		sizeSummary = ed.T("hudLayout.size.fillsScreen")
	} else if sel.SizeMode == gameui.SizeFitText && sel.TextKey != "" {
		needed, _ := ed.hudMeasureNodeText(sel, ed.HUDLocale())
		sizeSummary = ed.T("hudLayout.size.fitsText", l10n.Param("width", formatHUDPoints(needed))) + " × " + formatHUDPoints(sel.Height)
	}
	return core.View{
		TestID: "hud-instanced-readonly-layout",
		Style: core.Style{
			Direction:      core.Row,
			JustifyContent: core.JustifySpaceBetween,
			AlignItems:     core.AlignCenter,
			Padding:        core.Symmetric(6, 10),
			CornerRadius:   6,
			Background:     p.Raised,
		},
		Children: []core.Node{
			core.Text{
				Content: anchorWords,
				Style:   core.Style{FontSize: 12, Color: p.TextMuted},
			},
			core.Text{
				TestID:  "hud-size-summary",
				Content: sizeSummary,
				Style: core.Style{
					FontFamily: core.FontMonospace,
					FontSize:   11.5,
					Color:      p.TextFaint,
				},
			},
		},
	}
}

func hudFragmentInstanceSectionView(p theme.Palette, ed *Editor, inst *gameui.ScreenNodeDoc) core.Node {
	children := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				JustifyContent: core.JustifySpaceBetween,
				AlignItems:     core.AlignCenter,
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("hudLayout.fragmentHeading"),
					Style: core.Style{
						FontSize:      11,
						FontWeight:    core.FontWeightSemibold,
						LetterSpacing: 0.66,
						Color:         p.TextFaint,
					},
				},
				core.Text{
					TestID:  "hud-fragment-path",
					Content: inst.Screen,
					Style: core.Style{
						FontFamily: core.FontMonospace,
						FontSize:   11,
						Color:      p.TextMuted,
					},
				},
			},
		},
	}
	if slices.ContainsFunc(ed.HUDScreens(), func(s HUDScreenEntry) bool { return s.Path == inst.Screen }) {
		fp := inst.Screen
		children = append(children, core.View{
			TestID: "hud-open-fragment",
			Role:   core.RoleButton,
			Label:  ed.T("hudLayout.fragmentOpen"),
			Style: core.Style{
				Height:       core.Pt(26),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          6,
				Padding:      core.Symmetric(0, 10),
				CornerRadius: 6,
				Background:   p.Raised,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
				Hover:        &core.Style{Background: p.LineRaised},
				FocusVisible: p.FocusRing(2),
				AlignSelf:    core.AlignStart,
			},
			OnPress: func(core.PressEvent) {
				ed.report(ed.OpenHUDScreen(fp))
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   lucide.ExternalLink(),
					Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), Color: p.TextSecondary},
				},
				core.Text{
					Content: ed.T("hudLayout.fragmentOpen"),
					Style:   core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: p.TextPrimary},
				},
			},
		})
	}
	if len(inst.Overrides) == 0 {
		children = append(children, core.Text{
			Content: ed.T("hudLayout.fragmentNoOverrides"),
			Style:   core.Style{FontSize: 12, LineHeight: 17, Color: p.TextFaint},
		})
	} else {
		for _, targetID := range slices.Sorted(maps.Keys(inst.Overrides)) {
			fullID := inst.ID + "/" + targetID
			tid := targetID
			children = append(children, core.View{
				TestID: "hud-fragment-override-" + fullID,
				Role:   core.RoleButton,
				Label:  fullID,
				Style: core.Style{
					Height:         core.Pt(26),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(0, 10),
					CornerRadius:   6,
					Background:     p.Raised,
					BorderWidth:    1,
					BorderColor:    p.LineRaised,
					Hover:          &core.Style{Background: p.LineRaised},
					FocusVisible:   p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) {
					ed.SelectHUDNode(fullID)
				},
				Children: []core.Node{
					core.Text{
						Content: tid,
						Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, Color: p.TextPrimary},
					},
					core.Text{
						Content: ed.T("hudLayout.show"),
						Style:   core.Style{FontSize: 11.5, Color: p.Accent.Fg},
					},
				},
			})
		}
	}
	return core.View{
		TestID:   "hud-section-fragment",
		Style:    core.Style{Gap: 8},
		Children: children,
	}
}

func hudOverridesSectionView(cx *core.Scope, p theme.Palette, ed *Editor, sel *gameui.ScreenNodeDoc) core.Node {
	ov, hasOv := ed.HUDNodeOverride(sel.ID)
	nodeID := sel.ID

	headerChildren := []core.Node{
		core.Text{
			Content: ed.T("hudLayout.overridesHeading"),
			Style: core.Style{
				FontSize:      11,
				FontWeight:    core.FontWeightSemibold,
				LetterSpacing: 0.66,
				Color:         p.TextFaint,
			},
		},
	}
	if hasOv {
		headerChildren = append(headerChildren, core.View{
			TestID: "hud-override-reset",
			Role:   core.RoleButton,
			Label:  ed.T("hudLayout.override.resetLabel", l10n.Param("id", nodeID)),
			Style: core.Style{
				Height:       core.Pt(22),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          4,
				Padding:      core.Symmetric(0, 8),
				CornerRadius: 6,
				Background:   p.Raised,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
				Hover:        &core.Style{Background: p.LineRaised},
				FocusVisible: p.FocusRing(2),
			},
			OnPress: func(core.PressEvent) {
				ed.report(ed.ClearHUDNodeOverride(nodeID))
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   lucide.RotateCcw(),
					Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), Color: p.TextMuted},
				},
				core.Text{
					Content: ed.T("hudLayout.override.reset"),
					Style:   core.Style{FontSize: 11, Color: p.TextSecondary},
				},
			},
		})
	}

	rows := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				JustifyContent: core.JustifySpaceBetween,
				AlignItems:     core.AlignCenter,
			},
			Children: headerChildren,
		},
	}

	addTextOverrideInput := func(testID, label, currentVal string, overridden bool, apply func(string)) {
		draft := core.NewSignal(cx, currentVal)
		borderCol := p.LineRaised
		if overridden {
			borderCol = p.Accent.Fg
		}
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{Width: core.Pt(68), FlexShrink: core.NoShrink, FontSize: 12, Color: p.TextMuted},
				},
				core.View{
					Style: core.Style{
						FlexGrow:     1,
						FlexBasis:    core.Pt(0),
						Height:       core.Pt(28),
						Padding:      core.Symmetric(0, 8),
						CornerRadius: 6,
						Background:   p.Raised,
						BorderWidth:  1,
						BorderColor:  borderCol,
						FocusWithin:  p.FocusRing(2),
					},
					Children: []core.Node{
						core.Input{
							TestID:  testID,
							Label:   label,
							Value:   draft.Get,
							OnFocus: func() { ed.noteTextInputFocus(true) },
							OnBlur: func() {
								ed.noteTextInputFocus(false)
								if v := strings.TrimSpace(draft.Get()); v != currentVal {
									apply(v)
								}
							},
							OnChange: func(v string) { draft.Set(v) },
							OnSubmit: func(v string) { apply(strings.TrimSpace(v)) },
							Style: core.Style{
								FlexGrow:   1,
								Height:     core.Pt(26),
								FontFamily: core.FontMonospace,
								FontSize:   11.5,
								Color:      p.TextPrimary,
								Background: core.Transparent,
							},
						},
					},
				},
			},
		})
	}

	// Text key override for label / button / touch_button / text_field / prompt.
	switch sel.Type {
	case gameui.NodeLabel, gameui.NodeButton, gameui.NodeTouchButton:
		addTextOverrideInput("hud-override-textkey", ed.T("hudLayout.override.textKey"), sel.TextKey, ov.TextKey != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.TextKey = &s
			}))
		})
	case gameui.NodeTextField:
		addTextOverrideInput("hud-override-placeholderkey", ed.T("hudLayout.override.textKey"), sel.PlaceholderKey, ov.PlaceholderKey != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.PlaceholderKey = &s
			}))
		})
	case gameui.NodePrompt:
		addTextOverrideInput("hud-override-label", ed.T("hudLayout.override.textKey"), sel.Label, ov.Label != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.Label = &s
			}))
		})
	}

	// Fixed / Fit text toggle for label and button nodes.
	if sel.Type == gameui.NodeLabel || sel.Type == gameui.NodeButton {
		isFit := sel.SizeMode == gameui.SizeFitText || (sel.TextKey != "" && sel.Width <= 0)
		segBtn := func(testID, text string, active bool, fn func()) core.Node {
			bg := core.Transparent
			fg := p.TextFaint
			if active {
				bg = p.LineRaised
				fg = p.TextPrimary
			}
			return core.View{
				TestID: testID,
				Role:   core.RoleButton,
				Label:  text,
				Style: core.Style{
					Height:         core.Pt(24),
					Padding:        core.Symmetric(0, 10),
					CornerRadius:   6,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FocusVisible:   p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) { fn() },
				Children: []core.Node{
					core.Text{
						Content: text,
						Style:   core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: fg},
					},
				},
			}
		}
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("hudLayout.sizeHeading"),
					Style:   core.Style{Width: core.Pt(68), FlexShrink: core.NoShrink, FontSize: 12, Color: p.TextMuted},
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
					},
					Children: []core.Node{
						segBtn("hud-size-fixed", ed.T("hudLayout.size.fixed"), !isFit, func() {
							ed.report(ed.SetHUDNodeSizeMode(nodeID, gameui.SizeFixed))
						}),
						segBtn("hud-size-fit", ed.T("hudLayout.size.fitText"), isFit, func() {
							ed.report(ed.SetHUDNodeSizeMode(nodeID, gameui.SizeFitText))
						}),
					},
				},
			},
		})
	}

	// Width and Height override steppers.
	addDimRow := func(label, decID, valID, incID, decLabel, incLabel string, cur float32, overridden bool, step func(delta float32)) {
		valCol := p.TextSecondary
		if overridden {
			valCol = p.Accent.Fg
		}
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{Width: core.Pt(68), FlexShrink: core.NoShrink, FontSize: 12, Color: p.TextMuted},
				},
				hudSmallIconBtn(p, decID, decLabel, lucide.Minus(), cur <= 0, func() { step(-10) }),
				core.Text{
					TestID:  valID,
					Content: formatHUDPoints(cur) + " px",
					Style: core.Style{
						Width:      core.Pt(56),
						TextAlign:  core.TextAlignCenter,
						FontFamily: core.FontMonospace,
						FontSize:   11.5,
						Color:      valCol,
					},
				},
				hudSmallIconBtn(p, incID, incLabel, lucide.Plus(), false, func() { step(10) }),
			},
		})
	}
	addDimRow(ed.T("hudLayout.width"), "hud-override-width-dec", "hud-override-width-val", "hud-override-width-inc",
		ed.T("hudLayout.override.decreaseWidth"), ed.T("hudLayout.override.increaseWidth"),
		sel.Width, ov.Width != nil, func(delta float32) {
			next := max(float32(0), sel.Width+delta)
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				o.Width = &next
			}))
		})
	addDimRow(ed.T("hudLayout.height"), "hud-override-height-dec", "hud-override-height-val", "hud-override-height-inc",
		ed.T("hudLayout.override.decreaseHeight"), ed.T("hudLayout.override.increaseHeight"),
		sel.Height, ov.Height != nil, func(delta float32) {
			next := max(float32(0), sel.Height+delta)
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				o.Height = &next
			}))
		})

	// Sprite / SpriteFrame overrides for image and sprite_row nodes.
	if sel.Type == gameui.NodeImage || sel.Type == gameui.NodeSpriteRow {
		addTextOverrideInput("hud-override-sprite", ed.T("hudLayout.override.sprite"), sel.Sprite, ov.Sprite != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.Sprite = &s
			}))
		})
		addTextOverrideInput("hud-override-spriteframe", ed.T("hudLayout.override.spriteFrame"), sel.SpriteFrame, ov.SpriteFrame != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.SpriteFrame = &s
			}))
		})
	}

	// Text color and background color overrides.
	if sel.Type == gameui.NodeLabel || sel.Type == gameui.NodeButton || sel.Type == gameui.NodeTouchButton || sel.Type == gameui.NodePrompt || sel.Type == gameui.NodeActionBar || sel.Type == gameui.NodeTextField || sel.Type == gameui.NodeTouchStick {
		addTextOverrideInput("hud-override-textcolor", ed.T("hudLayout.override.textColor"), sel.TextColor, ov.TextColor != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.TextColor = &s
			}))
		})
	}
	if sel.Type != gameui.NodeImageProgress {
		addTextOverrideInput("hud-override-background", ed.T("hudLayout.override.background"), sel.Background, ov.Background != nil, func(v string) {
			ed.report(ed.UpdateHUDNodeOverride(nodeID, func(o *gameui.ScreenNodeOverride) {
				s := v
				o.Background = &s
			}))
		})
	}

	return core.View{
		TestID:   "hud-section-overrides",
		Style:    core.Style{Gap: 8},
		Children: rows,
	}
}

func hudAnchorWordsLocalized(ed *Editor, a gameui.ScreenAnchor) string {
	switch a {
	case gameui.AnchorTopLeft:
		return ed.T("hudLayout.anchor.topLeft")
	case gameui.AnchorTopCenter:
		return ed.T("hudLayout.anchor.topCenter")
	case gameui.AnchorTopRight:
		return ed.T("hudLayout.anchor.topRight")
	case gameui.AnchorCenterLeft:
		return ed.T("hudLayout.anchor.centerLeft")
	case gameui.AnchorCenter:
		return ed.T("hudLayout.anchor.center")
	case gameui.AnchorCenterRight:
		return ed.T("hudLayout.anchor.centerRight")
	case gameui.AnchorBottomLeft:
		return ed.T("hudLayout.anchor.bottomLeft")
	case gameui.AnchorBottomCenter:
		return ed.T("hudLayout.anchor.bottomCenter")
	case gameui.AnchorBottomRight:
		return ed.T("hudLayout.anchor.bottomRight")
	case gameui.AnchorFill:
		return ed.T("hudLayout.anchor.fill")
	default:
		return ed.T("hudLayout.anchor.topLeft")
	}
}

func hudAnchorSectionView(p theme.Palette, ed *Editor, sel *gameui.ScreenNodeDoc) core.Node {
	selAnchor := sel.EffectiveAnchor()
	safeOn := sel.KeepInSafeArea()

	gridAnchors := [3][3]gameui.ScreenAnchor{
		{gameui.AnchorTopLeft, gameui.AnchorTopCenter, gameui.AnchorTopRight},
		{gameui.AnchorCenterLeft, gameui.AnchorCenter, gameui.AnchorCenterRight},
		{gameui.AnchorBottomLeft, gameui.AnchorBottomCenter, gameui.AnchorBottomRight},
	}

	gridRows := make([]core.Node, 0, 3)
	for r := range 3 {
		rowBtns := make([]core.Node, 0, 3)
		for c := range 3 {
			a := gridAnchors[r][c]
			on := selAnchor == a
			bg := core.Transparent
			dotSize := core.Points(6)
			dotCol := p.TextFaint
			if on {
				bg = ui.Alpha(p.Accent.Fg, 0.14)
				dotSize = 10
				dotCol = p.Accent.Fg
			}
			rowBtns = append(rowBtns, core.View{
				TestID: "hud-anchor-" + string(a),
				Role:   core.RoleButton,
				Label:  ed.T("hudLayout.anchorButtonLabel", l10n.Param("anchor", strings.ToLower(hudAnchorWordsLocalized(ed, a)))),
				Style: core.Style{
					Width:          core.Pt(28),
					Height:         core.Pt(28),
					CornerRadius:   6,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: p.LineRaised},
					FocusVisible:   p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) {
					ed.report(ed.SetHUDNodeAnchor(sel.ID, a))
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(dotSize),
							Height:       core.Pt(dotSize),
							CornerRadius: 2,
							Background:   dotCol,
						},
					},
				},
			})
		}
		gridRows = append(gridRows, core.View{
			Style:    core.Style{Direction: core.Row, Gap: 4},
			Children: rowBtns,
		})
	}

	fillOn := selAnchor == gameui.AnchorFill
	fillBg := p.Raised
	fillFg := p.TextMuted
	fillBorder := p.LineRaised
	if fillOn {
		fillBg = ui.Alpha(p.Accent.Fg, 0.14)
		fillFg = p.TextPrimary
		fillBorder = p.Accent.Fg
	}

	anchorWords := hudAnchorWordsLocalized(ed, selAnchor)
	anchorText := anchorWords
	if selAnchor != gameui.AnchorFill {
		if safeOn {
			anchorText = ed.T("hudLayout.anchorOfSafeArea", l10n.Param("anchor", anchorWords))
		} else {
			anchorText = ed.T("hudLayout.anchorOfScreen", l10n.Param("anchor", anchorWords))
		}
	}

	offsetText := ed.T("hudLayout.noOffset")
	if selAnchor != gameui.AnchorFill {
		var ox, oy float32
		if sel.Offset != nil {
			ox, oy = sel.Offset.X, sel.Offset.Y
		}
		offsetText = ed.T("hudLayout.offsetFromAnchor",
			l10n.Param("x", formatHUDPoints(ox)),
			l10n.Param("y", formatHUDPoints(oy)),
		)
	}

	checkBg := core.Transparent
	checkBorder := p.TextFaint
	var checkChildren []core.Node
	if safeOn {
		checkBg = p.Accent.Fg
		checkBorder = p.Accent.Fg
		checkChildren = []core.Node{
			core.SVGView{
				SVG:   lucide.Check(),
				Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), Color: p.Accent.OnFill},
			},
		}
	}

	return core.View{
		TestID: "hud-section-anchor",
		Style: core.Style{
			Direction: core.Row,
			Gap:       16,
		},
		Children: []core.Node{
			// 3×3 anchor grid + Fill button.
			core.View{
				Style: core.Style{
					FlexShrink: core.NoShrink,
					Gap:        6,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Padding:      core.All(4),
							Gap:          4,
							CornerRadius: 8,
							Background:   p.Raised,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
						},
						Children: gridRows,
					},
					core.View{
						TestID: "hud-anchor-fill",
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.anchorFillLabel"),
						Style: core.Style{
							Height:         core.Pt(28),
							CornerRadius:   6,
							Background:     fillBg,
							BorderWidth:    1,
							BorderColor:    fillBorder,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Hover:          &core.Style{Background: p.LineRaised},
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.report(ed.SetHUDNodeAnchor(sel.ID, gameui.AnchorFill))
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("hudLayout.fill"),
								Style: core.Style{
									FontSize:   12,
									FontWeight: core.FontWeightMedium,
									Color:      fillFg,
								},
							},
						},
					},
				},
			},
			// Anchor summary, offset readout, and safe area checkbox.
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					Gap:       8,
				},
				Children: []core.Node{
					core.Text{
						Content: ed.T("hudLayout.anchorHeading"),
						Style: core.Style{
							FontSize:      11,
							FontWeight:    core.FontWeightSemibold,
							LetterSpacing: 0.66,
							Color:         p.TextFaint,
						},
					},
					core.Text{
						TestID:  "hud-anchor-words",
						Content: anchorText,
						Style:   core.Style{FontSize: 12.5, Color: p.TextPrimary},
					},
					core.Text{
						TestID:  "hud-offset-words",
						Content: offsetText,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							Color:      p.TextMuted,
						},
					},
					core.View{
						TestID:  "hud-safe-area-toggle",
						Role:    core.RoleCheckbox,
						Label:   ed.T("hudLayout.keepInSafeArea"),
						Checked: func() bool { return safeOn },
						Style: core.Style{
							MinHeight:    core.Pt(28),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							CornerRadius: 6,
							FocusVisible: p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.report(ed.SetHUDNodeSafeArea(sel.ID, !safeOn))
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(16),
									Height:         core.Pt(16),
									CornerRadius:   4,
									Background:     checkBg,
									BorderWidth:    1.5,
									BorderColor:    checkBorder,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: checkChildren,
							},
							core.Text{
								Content: ed.T("hudLayout.keepInSafeArea"),
								Style:   core.Style{FontSize: 12.5, Color: p.TextSecondary},
							},
						},
					},
				},
			},
		},
	}
}

func hudSizeAndLayoutSectionView(p theme.Palette, ed *Editor, doc *gameui.ScreenDoc, sel *gameui.ScreenNodeDoc) core.Node {
	isFit := sel.SizeMode == gameui.SizeFitText || (sel.TextKey != "" && sel.Width <= 0)
	canFit := sel.TextKey != "" && (sel.Type == gameui.NodeLabel || sel.Type == gameui.NodeButton)

	sizeSummary := ""
	switch {
	case sel.Anchor == gameui.AnchorFill:
		sizeSummary = ed.T("hudLayout.size.fillsScreen")
	case sel.Type.IsContainer() && sel.Width == 0 && sel.Height == 0:
		sizeSummary = ed.T("hudLayout.size.byChildren")
	default:
		wStr := formatHUDPoints(sel.Width)
		if sel.TextKey != "" && isFit {
			needed, _ := ed.hudMeasureNodeText(sel, ed.HUDLocale())
			wStr = ed.T("hudLayout.size.fitsText", l10n.Param("width", formatHUDPoints(needed)))
		}
		hStr := formatHUDPoints(sel.Height)
		sizeSummary = wStr + " × " + hStr
		if sel.TouchHitSize > 0 || sel.Type == gameui.NodeTouchButton || sel.Type == gameui.NodeTouchStick {
			sizeSummary = ed.T("hudLayout.size.withTouch",
				l10n.Param("size", sizeSummary),
				l10n.Param("touch", formatHUDPoints(effectiveTouchHitSize(sel))),
			)
		}
	}

	widthRowChildren := []core.Node{
		core.Text{
			Content: ed.T("hudLayout.width"),
			Style:   core.Style{Width: core.Pt(52), FontSize: 12.5, Color: p.TextMuted},
		},
	}
	if canFit {
		fixedLabel := ed.T("hudLayout.size.fixed")
		if sel.Width > 0 {
			fixedLabel = ed.T("hudLayout.size.fixedValue", l10n.Param("width", formatHUDPoints(sel.Width)))
		}
		segBtn := func(testID, text string, active bool, fn func()) core.Node {
			bg := core.Transparent
			fg := p.TextFaint
			if active {
				bg = p.LineRaised
				fg = p.TextPrimary
			}
			return core.View{
				TestID: testID,
				Role:   core.RoleButton,
				Label:  text,
				Style: core.Style{
					Height:         core.Pt(24),
					Padding:        core.Symmetric(0, 10),
					CornerRadius:   6,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FocusVisible:   p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) { fn() },
				Children: []core.Node{
					core.Text{
						Content: text,
						Style:   core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: fg},
					},
				},
			}
		}
		widthRowChildren = append(widthRowChildren, core.View{
			Style: core.Style{
				Direction:    core.Row,
				Gap:          2,
				Padding:      core.All(3),
				CornerRadius: 8,
				Background:   p.Raised,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
			},
			Children: []core.Node{
				segBtn("hud-size-fixed", fixedLabel, !isFit, func() {
					ed.report(ed.SetHUDNodeSizeMode(sel.ID, gameui.SizeFixed))
				}),
				segBtn("hud-size-fit", ed.T("hudLayout.size.fitText"), isFit, func() {
					ed.report(ed.SetHUDNodeSizeMode(sel.ID, gameui.SizeFitText))
				}),
			},
		})
	}
	widthRowChildren = append(widthRowChildren, core.Text{
		TestID:  "hud-size-summary",
		Content: sizeSummary,
		Style: core.Style{
			FontFamily: core.FontMonospace,
			FontSize:   11.5,
			Color:      p.TextMuted,
		},
	})

	rows := []core.Node{
		core.Text{
			Content: ed.T("hudLayout.sizeHeading"),
			Style: core.Style{
				FontSize:      11,
				FontWeight:    core.FontWeightSemibold,
				LetterSpacing: 0.66,
				Color:         p.TextFaint,
			},
		},
		core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Wrap:       core.Wrap,
				Gap:        8,
			},
			Children: widthRowChildren,
		},
	}

	// Manual container spacing control for vbox / hbox / sprite_row / list.
	if sel.Type == gameui.NodeVBox || sel.Type == gameui.NodeHBox || sel.Type == gameui.NodeSpriteRow || sel.Type == gameui.NodeList {
		rows = append(rows, core.View{
			TestID: "hud-spacing-row",
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("hudLayout.spacing"),
					Style:   core.Style{Width: core.Pt(52), FontSize: 12.5, Color: p.TextMuted},
				},
				hudSmallIconBtn(p, "hud-spacing-dec", ed.T("hudLayout.decreaseSpacing"), lucide.Minus(), sel.Spacing <= 0, func() {
					ed.report(ed.SetHUDNodeSpacing(sel.ID, max(float32(0), sel.Spacing-2)))
				}),
				core.Text{
					TestID:  "hud-spacing-value",
					Content: formatHUDPoints(sel.Spacing) + " px",
					Style: core.Style{
						Width:      core.Pt(48),
						TextAlign:  core.TextAlignCenter,
						FontFamily: core.FontMonospace,
						FontSize:   11.5,
						Color:      p.TextSecondary,
					},
				},
				hudSmallIconBtn(p, "hud-spacing-inc", ed.T("hudLayout.increaseSpacing"), lucide.Plus(), false, func() {
					ed.report(ed.SetHUDNodeSpacing(sel.ID, sel.Spacing+2))
				}),
			},
		})
	}

	// Manual container order control when the node has siblings.
	if slot, idx := findHUDNodeSlot(&doc.Nodes, sel.ID); slot != nil && len(*slot) > 1 {
		total := len(*slot)
		rows = append(rows, core.View{
			TestID: "hud-order-row",
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("hudLayout.order"),
					Style:   core.Style{Width: core.Pt(52), FontSize: 12.5, Color: p.TextMuted},
				},
				hudSmallIconBtn(p, "hud-order-up", ed.T("hudLayout.moveEarlier"), lucide.ChevronUp(), idx <= 0, func() {
					ed.report(ed.ReorderHUDNode(sel.ID, -1))
				}),
				hudSmallIconBtn(p, "hud-order-down", ed.T("hudLayout.moveLater"), lucide.ChevronDown(), idx >= total-1, func() {
					ed.report(ed.ReorderHUDNode(sel.ID, 1))
				}),
				core.Text{
					TestID:  "hud-order-value",
					Content: ed.T("hudLayout.orderValue", l10n.Param("index", idx+1), l10n.Param("total", total)),
					Style: core.Style{
						FontFamily: core.FontMonospace,
						FontSize:   11.5,
						Color:      p.TextFaint,
					},
				},
			},
		})
	}

	return core.View{
		TestID:   "hud-section-size",
		Style:    core.Style{Gap: 8},
		Children: rows,
	}
}

func hudSmallIconBtn(p theme.Palette, testID, label string, icon *core.SVG, disabled bool, onPress func()) core.Node {
	fg := p.TextSecondary
	if disabled {
		fg = p.TextFaint
	}
	return core.View{
		TestID:   testID,
		Role:     core.RoleButton,
		Label:    label,
		Disabled: func() bool { return disabled },
		Style: core.Style{
			Width:          core.Pt(28),
			Height:         core.Pt(28),
			CornerRadius:   6,
			Background:     p.Raised,
			BorderWidth:    1,
			BorderColor:    p.LineRaised,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Hover:          &core.Style{Background: p.LineRaised},
			FocusVisible:   p.FocusRing(2),
		},
		OnPress: func(core.PressEvent) {
			if !disabled {
				onPress()
			}
		},
		Children: []core.Node{
			core.SVGView{
				SVG:   icon,
				Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: fg},
			},
		},
	}
}

func hudTextSectionView(p theme.Palette, ed *Editor, sel *gameui.ScreenNodeDoc) core.Node {
	locales := ed.HUDLocales()
	activeLoc := ed.HUDLocale()

	localeRows := make([]core.Node, 0, len(locales))
	zoomLoc := ""
	var zoomOver float32

	// Check active locale first for zoomed overflow detail, then any other locale.
	if _, over := ed.hudMeasureNodeText(sel, activeLoc); over > 0 {
		zoomLoc = activeLoc
		zoomOver = over
	}
	for _, loc := range locales {
		val, ok := ed.hudLookupText(loc, sel.TextKey)
		valColor := p.TextPrimary
		if !ok {
			val = ed.T("hudLayout.textMissing")
			valColor = p.Removed.Fg
		}
		if zoomLoc == "" {
			if _, over := ed.hudMeasureNodeText(sel, loc); over > 0 {
				zoomLoc = loc
				zoomOver = over
			}
		}
		localeRows = append(localeRows, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStart,
				Gap:        12,
			},
			Children: []core.Node{
				core.Text{
					Content: loc,
					Style: core.Style{
						Width:      core.Pt(52),
						FlexShrink: core.NoShrink,
						FontSize:   12.5,
						LineHeight: 19,
						Color:      p.TextFaint,
					},
				},
				core.Text{
					TestID:  "hud-text-val-" + loc,
					Content: val,
					Style: core.Style{
						FlexGrow:   1,
						FontSize:   12.5,
						LineHeight: 19,
						Color:      valColor,
					},
				},
			},
		})
	}

	children := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				JustifyContent: core.JustifySpaceBetween,
				AlignItems:     core.AlignCenter,
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("hudLayout.textHeading"),
					Style: core.Style{
						FontSize:      11,
						FontWeight:    core.FontWeightSemibold,
						LetterSpacing: 0.66,
						Color:         p.TextFaint,
					},
				},
				core.Text{
					TestID:  "hud-text-key",
					Content: sel.TextKey,
					Style: core.Style{
						FontFamily: core.FontMonospace,
						FontSize:   11,
						Color:      p.TextFaint,
					},
				},
			},
		},
		core.View{
			Style:    core.Style{Gap: 4},
			Children: localeRows,
		},
	}

	if zoomLoc != "" && zoomOver > 0 {
		zoomText, _ := ed.hudLookupText(zoomLoc, sel.TextKey)
		nodeCopy := *sel
		overCopy := zoomOver
		children = append(children, core.View{
			TestID: "hud-zoom-detail",
			Style: core.Style{
				CornerRadius: 12,
				Background:   p.Raised,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
				Padding:      core.All(12),
				Gap:          8,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						JustifyContent: core.JustifySpaceBetween,
						AlignItems:     core.AlignCenter,
					},
					Children: []core.Node{
						core.Text{
							TestID:  "hud-zoom-title",
							Content: ed.T("hudLayout.zoomTitle", l10n.Param("language", hudLocaleLabel(zoomLoc))),
							Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
						},
						core.Text{
							TestID:  "hud-zoom-over",
							Content: ed.T("hudLayout.zoomOver", l10n.Param("px", formatHUDPoints(overCopy))),
							Style:   core.Style{FontSize: 11.5, Color: p.Removed.Fg},
						},
					},
				},
				core.Canvas{
					TestID: "hud-zoom-canvas",
					Label:  ed.T("hudLayout.zoomCanvasLabel", l10n.Param("id", sel.ID), l10n.Param("px", formatHUDPoints(overCopy))),
					Style: core.Style{
						Height:       core.Pt(48),
						Width:        core.Pct(100),
						CornerRadius: 8,
					},
					Draw: func(d *core.Drawing, size core.Size) {
						drawHUDZoomOverflow(d, size, p, &nodeCopy, zoomText, overCopy)
					},
				},
			},
		})
	}

	return core.View{
		TestID:   "hud-section-text",
		Style:    core.Style{Gap: 8},
		Children: children,
	}
}

func hudGameCheckSectionView(p theme.Palette, ed *Editor, doc *gameui.ScreenDoc) core.Node {
	screenName := strings.ToUpper(screenDisplayName(ed.HUDActiveScreenPath(), doc))
	probs := ed.HUDProblems()
	selID := ed.HUDSelectedNodeID()

	children := []core.Node{
		core.View{
			Style: core.Style{
				Direction:      core.Row,
				JustifyContent: core.JustifySpaceBetween,
				AlignItems:     core.AlignCenter,
			},
			Children: []core.Node{
				core.Text{
					TestID:  "hud-check-header",
					Content: ed.T("hudLayout.gameCheckHeading", l10n.Param("screen", screenName)),
					Style: core.Style{
						FontSize:      11,
						FontWeight:    core.FontWeightSemibold,
						LetterSpacing: 0.66,
						Color:         p.TextFaint,
					},
				},
				core.Text{
					TestID:  "hud-check-count",
					Content: fmt.Sprintf("%d", len(probs)),
					Style: core.Style{
						FontSize:   11,
						FontWeight: core.FontWeightMedium,
						Color:      p.TextFaint,
					},
				},
			},
		},
	}

	if len(probs) == 0 {
		children = append(children, core.View{
			TestID: "hud-check-empty",
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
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
					Content: ed.T("hudLayout.noProblems"),
					Style:   core.Style{FontSize: 12.5, Color: p.TextFaint},
				},
			},
		})
	} else {
		seenProb := make(map[string]int, len(probs))
		for i, pr := range probs {
			prob := pr
			seenProb[prob.NodeID]++
			probSuffix := ""
			if seenProb[prob.NodeID] > 1 {
				probSuffix = fmt.Sprintf("-%d", seenProb[prob.NodeID])
			}
			selected := prob.NodeID == selID
			cardBg := p.Raised
			cardBorder := p.LineRaised
			borderW := core.Points(1)
			if selected {
				cardBg = ui.Alpha(p.Accent.Fg, 0.14)
				cardBorder = p.Accent.Fg
				borderW = 1.5
			}
			children = append(children, core.View{
				TestID: fmt.Sprintf("hud-problem-%d", i),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignStart,
					Gap:          8,
					Padding:      core.Edges{Top: 8, Right: 8, Bottom: 8, Left: 12},
					CornerRadius: 8,
					Background:   cardBg,
					BorderWidth:  borderW,
					BorderColor:  cardBorder,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(6),
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.Removed.Fg,
							Margin:       core.Edges{Top: 6},
							FlexShrink:   core.NoShrink,
						},
					},
					core.View{
						Style: core.Style{
							FlexGrow:  1,
							FlexBasis: core.Pt(0),
							Gap:       2,
						},
						Children: []core.Node{
							core.Text{
								TestID:  "hud-problem-title-" + prob.NodeID + probSuffix,
								Content: prob.Title,
								Style:   core.Style{FontSize: 12.5, Color: p.TextPrimary},
							},
							core.Text{
								Content: prob.Detail,
								Style:   core.Style{FontSize: 11.5, LineHeight: 16.5, Color: p.TextFaint},
							},
						},
					},
					core.View{
						TestID: "hud-problem-show-" + prob.NodeID + probSuffix,
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.showNodeLabel", l10n.Param("id", prob.NodeID)),
						Style: core.Style{
							Height:         core.Pt(28),
							FlexShrink:     core.NoShrink,
							Padding:        core.Symmetric(0, 10),
							CornerRadius:   6,
							Background:     p.LineRaised,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Hover:          &core.Style{Background: p.Raised},
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.SelectHUDNode(prob.NodeID)
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("hudLayout.show"),
								Style:   core.Style{FontSize: 12, Color: p.TextSecondary},
							},
						},
					},
				},
			})
		}
		children = append(children, core.View{
			TestID: "hud-ask-agent-fix",
			Role:   core.RoleButton,
			Label:  ed.T("hudLayout.askAgentFix", l10n.Param("count", len(probs))),
			Style: core.Style{
				Height:         core.Pt(32),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            8,
				CornerRadius:   8,
				Background:     p.Accent.Fg,
				FocusVisible:   p.FocusRing(2),
			},
			OnPress: func(core.PressEvent) {
				ed.AskAgentToFixHUDProblems()
			},
			Children: []core.Node{
				core.SVGView{
					SVG:   lucide.Sparkles(),
					Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: p.Accent.OnFill},
				},
				core.Text{
					Content: ed.T("hudLayout.askAgentFix", l10n.Param("count", len(probs))),
					Style: core.Style{
						FontSize:   12.5,
						FontWeight: core.FontWeightSemibold,
						Color:      p.Accent.OnFill,
					},
				},
			},
		})
	}

	return core.View{
		TestID:   "hud-section-check",
		Style:    core.Style{Gap: 8},
		Children: children,
	}
}

func hudComposerView(cx *core.Scope, p theme.Palette, ed *Editor, promptDraft *core.Signal[string]) core.Node {
	submit := func() {
		text := strings.TrimSpace(promptDraft.Get())
		if text == "" {
			return
		}
		ed.SubmitHUDPrompt(text)
		promptDraft.Set("")
	}
	return core.View{
		TestID: "hud-composer",
		Style: core.Style{
			FlexShrink:  core.NoShrink,
			Padding:     core.All(12),
			Borders:     core.Edges{Top: 1},
			BorderColor: p.Line,
		},
		Children: []core.Node{
			core.View{
				TestID: "hud-composer-card",
				Style: core.Style{
					Height:       core.Pt(40),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Edges{Left: 12, Right: 8},
					CornerRadius: 12,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
					FocusWithin:  p.FocusRing(2),
				},
				Children: []core.Node{
					core.Input{
						TestID:      "hud-composer-input",
						Label:       ed.T("hudLayout.composerLabel"),
						Placeholder: ed.T("hudLayout.composerPlaceholder"),
						Value:       promptDraft.Get,
						OnFocus:     func() { ed.noteTextInputFocus(true) },
						OnBlur:      func() { ed.noteTextInputFocus(false) },
						OnChange: func(v string) {
							promptDraft.Set(v)
						},
						OnSubmit: func(string) {
							submit()
						},
						Style: core.Style{
							FlexGrow:         1,
							FlexBasis:        core.Pt(0),
							Height:           core.Pt(28),
							FontSize:         12.5,
							Color:            p.TextSecondary,
							PlaceholderColor: p.TextFaint,
							Background:       core.Transparent,
							BorderWidth:      0,
						},
					},
					core.View{
						TestID: "hud-composer-send",
						Role:   core.RoleButton,
						Label:  ed.T("hudLayout.send"),
						Style: core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							FlexShrink:     core.NoShrink,
							CornerRadius:   8,
							Background:     p.TextPrimary,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							submit()
						},
						Children: []core.Node{
							core.SVGView{
								SVG:   lucide.ArrowUp(),
								Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: p.OnTextPrimary},
							},
						},
					},
				},
			},
		},
	}
}

// --- Canvas Drawing ---

// drawHUDMultiSizeCanvas draws the dot-grid stage and all four device frames (Phone 19.5:9 with notch,
// Tablet 4:3, Desktop 16:9, Ultrawide 21:9) simultaneously with real gameui layout and diagnostic overlays.
func drawHUDMultiSizeCanvas(d *core.Drawing, size core.Size, ed *Editor, p theme.Palette) {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return
	}
	w, h := float32(size.Width), float32(size.Height)

	// Dot-grid backdrop matching .vp in HUDLayout.dc.html using Spec tokens.
	d.Save()
	d.SetFillColor(p.Panel).FillRect(0, 0, w, h)
	d.SetFillColor(p.LineRaised)
	for y := float32(8); y < h; y += 16 {
		for x := float32(8); x < w; x += 16 {
			d.FillRect(x, y, 1.5, 1.5)
		}
	}

	doc := ed.HUDActiveScreen()
	if doc == nil {
		d.Restore()
		return
	}
	display, err := ed.HUDResolvedActiveScreen()
	if err != nil || display == nil {
		display = doc
	}
	frames := ed.HUDLayoutFrames(w, h)
	ov := ed.HUDOverlays()
	selID := ed.HUDSelectedNodeID()
	loc := ed.HUDLocale()

	captionFont := core.Font{Size: 11.5}

	for i := range frames {
		fr := &frames[i]
		isPhone := fr.Device.Class == gameui.DevicePhone
		bezelRadius := float32(10)
		screenRadius := float32(4)
		if isPhone {
			bezelRadius = 24
			screenRadius = 16
		}

		// Frame label above bezel.
		d.SetFillColor(p.TextMuted).FillText(fr.Label, fr.X, fr.Y-fr.Bezel-6, captionFont)

		// Device bezel.
		bx, by := fr.X-fr.Bezel, fr.Y-fr.Bezel
		bw, bh := fr.W+fr.Bezel*2, fr.H+fr.Bezel*2
		d.SetFillColor(p.Bg).BeginPath().RoundRect(bx, by, bw, bh, bezelRadius).Fill()
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1).BeginPath().RoundRect(bx, by, bw, bh, bezelRadius).Stroke()

		// Clipped screen region with game backdrop.
		d.Save()
		d.BeginPath().RoundRect(fr.X, fr.Y, fr.W, fr.H, screenRadius).Clip()
		drawHUDGameBackdrop(d, p, ed, fr.X, fr.Y, fr.W, fr.H, fr.Scale)

		// Safe area overlay (under widgets).
		if ov.SafeAreas && (fr.Device.SafeArea.Left > 0 || fr.Device.SafeArea.Right > 0 || fr.Device.SafeArea.Top > 0 || fr.Device.SafeArea.Bottom > 0) {
			sl := float32(fr.Device.SafeArea.Left) * fr.Scale
			sr := float32(fr.Device.SafeArea.Right) * fr.Scale
			st := float32(fr.Device.SafeArea.Top) * fr.Scale
			sb := float32(fr.Device.SafeArea.Bottom) * fr.Scale

			d.SetFillColor(ui.Alpha(p.Warning.Fg, 0.10))
			if sl > 0 {
				d.FillRect(fr.X, fr.Y, sl, fr.H)
			}
			if sr > 0 {
				d.FillRect(fr.X+fr.W-sr, fr.Y, sr, fr.H)
			}
			if st > 0 {
				d.FillRect(fr.X, fr.Y, fr.W, st)
			}
			if sb > 0 {
				d.FillRect(fr.X, fr.Y+fr.H-sb, fr.W, sb)
			}
			d.Save()
			d.SetStrokeColor(ui.Alpha(p.Warning.Fg, 0.72)).SetLineWidth(1).SetLineDash(3, 3)
			d.BeginPath().Rect(fr.X+sl+0.5, fr.Y+st+0.5, max(0, fr.W-sl-sr-1), max(0, fr.H-st-sb-1)).Stroke()
			d.Restore()
		}

		// Render screen nodes inside this device frame.
		type focusPoint struct {
			order int
			x, y  float32
		}
		var focusPts []focusPoint
		type overflowBadge struct {
			x, y float32
			over float32
		}
		var badges []overflowBadge

		if fr.Built != nil {
			var drawNodes func(nodes []gameui.ScreenNodeDoc, parentSelected bool, inBox bool)
			drawNodes = func(nodes []gameui.ScreenNodeDoc, parentSelected bool, inBox bool) {
				for j := range nodes {
					n := &nodes[j]
					isSel := n.ID == selID || parentSelected
					wgt := fr.Built.Widget(n.ID)
					if wgt == nil {
						continue
					}
					b := wgt.Bounds()
					if b.Size.Width > 0 && b.Size.Height > 0 && n.Type != gameui.NodeContainer {
						nx := fr.X + float32(b.Origin.X)*fr.Scale
						ny := fr.Y + float32(b.Origin.Y)*fr.Scale
						nw := float32(b.Size.Width) * fr.Scale
						nh := float32(b.Size.Height) * fr.Scale

						_, over := ed.hudMeasureNodeText(n, loc)
						drawHUDNodeVisual(d, p, ed, n, loc, nx, ny, nw, nh, fr.Scale, over > 0)

						// Overflow / selection rings.
						if over > 0 {
							d.SetStrokeColor(p.Removed.Fg).SetLineWidth(1.5).BeginPath().RoundRect(nx-1, ny-1, nw+2, nh+2, 3).Stroke()
							badges = append(badges, overflowBadge{
								x:    nx + nw + over*fr.Scale + 4,
								y:    ny + nh/2,
								over: over,
							})
						}
						if isSel && !(n.Type == gameui.NodeColorRect && n.Anchor == gameui.AnchorFill) {
							off := float32(2)
							if over > 0 {
								off = 1
							}
							d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.5).BeginPath().RoundRect(nx-off, ny-off, nw+off*2, nh+off*2, 3).Stroke()
						}

						// Touch area overlay circle.
						if ov.TouchAreas && fr.Device.Touch && isHUDTouchDraggable(n) {
							hit := effectiveTouchHitSize(n)
							diam := hit * fr.Scale
							cxp := nx + nw/2
							cyp := ny + nh/2
							d.Save()
							if hit < gameui.MinTouchTargetSize {
								d.SetStrokeColor(p.Removed.Fg).SetLineWidth(1.5)
							} else {
								d.SetStrokeColor(ui.Alpha(p.Accent.Fg, 0.80)).SetLineWidth(1.5).SetLineDash(3, 3)
							}
							d.BeginPath().Arc(cxp, cyp, diam/2, 0, 2*math.Pi, false).Stroke()
							d.Restore()
						}

						// Anchor diamond overlay for selected screen-anchored node.
						if ov.Anchors && !inBox && n.ID == selID && n.Anchor != gameui.AnchorFill && n.EffectiveAnchor() != gameui.AnchorCenter {
							ax, ay := hudAnchorPoint(fr.Device, n)
							dx := fr.X + ax*fr.Scale
							dy := fr.Y + ay*fr.Scale
							drawHUDAnchorDiamond(d, p, dx, dy)
						}

						if n.FocusOrder > 0 {
							focusPts = append(focusPts, focusPoint{
								order: n.FocusOrder,
								x:     nx,
								y:     ny + nh/2,
							})
						}
					}
					if n.Child != nil {
						drawNodes([]gameui.ScreenNodeDoc{*n.Child}, isSel, true)
					}
					if n.Type == gameui.NodeTabs && len(n.Tabs) > 0 {
						sel := n.Selected
						if sel < 0 || sel >= len(n.Tabs) {
							sel = 0
						}
						if n.Tabs[sel].Child != nil {
							drawNodes([]gameui.ScreenNodeDoc{*n.Tabs[sel].Child}, isSel, true)
						}
					}
					if len(n.Children) > 0 {
						childInBox := inBox || n.Type == gameui.NodeVBox || n.Type == gameui.NodeHBox || n.Type == gameui.NodeGrid || n.Type == gameui.NodeFlow
						drawNodes(n.Children, isSel, childInBox)
					}
				}
			}
			drawNodes(display.Nodes, false, false)
		}

		// Phone notch pill on the left edge (inside screen).
		if isPhone {
			notchH := min(fr.H*0.38, 80*fr.Scale/0.58)
			notchW := max(float32(8), 14*fr.Scale/0.58)
			d.SetFillColor(p.Bg).BeginPath().RoundRect(fr.X+4, fr.Y+fr.H/2-notchH/2, notchW, notchH, notchW/2).Fill()
		}
		d.Restore() // end screen clip

		// Draw overflow badges and focus-order badges over the screen frame so they are never clipped.
		badgeFont := core.Font{Size: 10.5, Weight: core.FontWeightSemibold}
		for _, bg := range badges {
			txt := "+" + formatHUDPoints(bg.over)
			bw := max(float32(22), float32(len(txt))*6.5+8)
			bh := float32(16)
			d.SetFillColor(p.Removed.Fg).BeginPath().RoundRect(bg.x, bg.y-bh/2, bw, bh, 4).Fill()
			d.SetFillColor(p.Removed.OnFill).FillText(txt, bg.x+4, bg.y+3.5, badgeFont)
		}

		if ov.FocusOrder && len(focusPts) > 0 {
			for a := 0; a < len(focusPts); a++ {
				for b := a + 1; b < len(focusPts); b++ {
					if focusPts[b].order < focusPts[a].order {
						focusPts[a], focusPts[b] = focusPts[b], focusPts[a]
					}
				}
			}
			const r float32 = 7
			for idx, fp := range focusPts {
				cxp := fp.x - r - 6
				cyp := fp.y
				if idx+1 < len(focusPts) {
					nxp := focusPts[idx+1].x - r - 6
					nyp := focusPts[idx+1].y
					d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.5).BeginPath().MoveTo(cxp, cyp+r).LineTo(nxp, nyp-r).Stroke()
				}
				d.SetFillColor(p.Accent.Fg).BeginPath().Arc(cxp, cyp, r, 0, 2*math.Pi, false).Fill()
				numStr := fmt.Sprintf("%d", fp.order)
				d.SetFillColor(p.Accent.OnFill).FillText(numStr, cxp-3.2, cyp+3.5, badgeFont)
			}
		}
	}

	d.Restore()
}

func drawHUDGameBackdrop(d *core.Drawing, p theme.Palette, ed *Editor, x, y, w, h, sc float32) {
	// Subtle dark room + dungeon floor tiles + knight silhouette using Spec tokens.
	d.SetFillColor(ed.previewColor(p.Raised)).FillRect(x, y, w, h)
	floorH := 48 * sc
	fy := y + h - floorH
	d.SetFillColor(ed.previewColor(p.LineRaised)).FillRect(x, fy, w, floorH)
	d.SetStrokeColor(ed.previewColor(p.Line)).SetLineWidth(1)
	step := max(float32(8), 32*sc)
	for gx := x; gx < x+w; gx += step {
		d.BeginPath().MoveTo(gx, fy).LineTo(gx, y+h).Stroke()
	}
	d.BeginPath().MoveTo(x, fy).LineTo(x+w, fy).Stroke()
	if fy+step < y+h {
		d.BeginPath().MoveTo(x, fy+step).LineTo(x+w, fy+step).Stroke()
	}

	// Minimal pixel-knight silhouette standing on the floor so HUD contrast is easy to judge.
	kx := x + w*0.36
	kw := 18 * sc
	kh := 28 * sc
	ky := fy - kh
	d.SetFillColor(ed.previewColor(p.TextMuted)).BeginPath().RoundRect(kx, ky+4*sc, kw, kh-4*sc, 3*sc).Fill()
	d.SetFillColor(ed.previewColor(p.Changed.Fg)).BeginPath().RoundRect(kx+4*sc, ky, kw-8*sc, 5*sc, 2*sc).Fill()
	d.SetFillColor(ed.previewColor(p.Bg)).FillRect(kx+kw*0.45, ky+8*sc, kw*0.42, 4*sc)
}

func drawHUDNodeVisual(d *core.Drawing, p theme.Palette, ed *Editor, n *gameui.ScreenNodeDoc, loc string, x, y, w, h, sc float32, overflow bool) {
	radius := n.CornerRadius * sc
	bg := ed.previewColor(parseHUDColor(n.Background))
	fg := ed.previewColor(parseHUDColor(n.TextColor))

	switch n.Type {
	case gameui.NodeColorRect:
		if bg == 0 {
			bg = ed.previewColor(ui.Alpha(p.Bg, 0.62))
		}
		d.SetFillColor(bg).BeginPath().RoundRect(x, y, w, h, radius).Fill()

	case gameui.NodeVBox, gameui.NodeHBox, gameui.NodeGrid, gameui.NodeFlow, gameui.NodeAspectBox, gameui.NodeScroll, gameui.NodeTabs:
		if bg != 0 {
			if radius == 0 {
				radius = 8 * sc
			}
			d.SetFillColor(bg).BeginPath().RoundRect(x, y, w, h, radius).Fill()
			d.SetStrokeColor(ed.previewColor(p.LineRaised)).SetLineWidth(1).BeginPath().RoundRect(x, y, w, h, radius).Stroke()
		}

	case gameui.NodeSpriteRow:
		count := n.SpriteCount
		if count <= 0 {
			count = 3
		}
		spacing := max(float32(2), n.Spacing) * sc
		availW := max(float32(1), w-spacing*float32(max(0, count-1)))
		iconS := min(h, availW/float32(count))
		col := bg
		if col == 0 {
			col = ed.previewColor(p.Removed.Fg)
		}
		iy := y + (h-iconS)/2
		for i := range count {
			ix := x + float32(i)*(iconS+spacing)
			d.SetFillColor(col).BeginPath().RoundRect(ix, iy, iconS, iconS, iconS*0.28).Fill()
		}

	case gameui.NodeImage:
		fill := bg
		if fill == 0 {
			fill = ed.previewColor(ui.Alpha(p.TextPrimary, 0.10))
		}
		d.SetFillColor(fill).BeginPath().RoundRect(x, y, w, h, radius).Fill()
		d.SetStrokeColor(ed.previewColor(p.LineRaised)).SetLineWidth(1).BeginPath().RoundRect(x, y, w, h, radius).Stroke()

	case gameui.NodeTouchStick:
		cxp, cyp := x+w/2, y+h/2
		r := min(w, h) / 2
		base := bg
		if base == 0 {
			base = ed.previewColor(ui.Alpha(p.TextPrimary, 0.08))
		}
		knob := fg
		if knob == 0 {
			knob = ed.previewColor(ui.Alpha(p.TextPrimary, 0.28))
		}
		d.SetFillColor(base).BeginPath().Arc(cxp, cyp, r, 0, 2*math.Pi, false).Fill()
		d.SetStrokeColor(ed.previewColor(ui.Alpha(p.TextPrimary, 0.30))).SetLineWidth(1).BeginPath().Arc(cxp, cyp, r, 0, 2*math.Pi, false).Stroke()
		d.SetFillColor(knob).BeginPath().Arc(cxp, cyp, r*0.32, 0, 2*math.Pi, false).Fill()

	case gameui.NodeTouchButton:
		cxp, cyp := x+w/2, y+h/2
		r := min(w, h) / 2
		fill := bg
		if fill == 0 {
			fill = ed.previewColor(ui.Alpha(p.TextPrimary, 0.14))
		}
		d.SetFillColor(fill).BeginPath().Arc(cxp, cyp, r, 0, 2*math.Pi, false).Fill()
		d.SetStrokeColor(ed.previewColor(ui.Alpha(p.TextPrimary, 0.30))).SetLineWidth(1).BeginPath().Arc(cxp, cyp, r, 0, 2*math.Pi, false).Stroke()

	case gameui.NodeButton:
		fill := bg
		if fill == 0 {
			fill = ed.previewColor(ui.Alpha(p.TextPrimary, 0.08))
		}
		if radius == 0 {
			radius = 4 * sc
		}
		d.SetFillColor(fill).BeginPath().RoundRect(x, y, w, h, radius).Fill()
		if n.FocusOrder == 1 {
			d.SetStrokeColor(ed.previewColor(p.Warning.Fg)).SetLineWidth(max(float32(1), 1.5*sc)).BeginPath().RoundRect(x, y, w, h, radius).Stroke()
		}
		if n.TextKey == "" {
			// Pause icon bars for icon-only button.
			bw := max(float32(1.5), w*0.12)
			bh := h * 0.45
			by := y + (h-bh)/2
			d.SetFillColor(ed.previewColor(p.TextPrimary)).FillRect(x+w*0.32, by, bw, bh)
			d.SetFillColor(ed.previewColor(p.TextPrimary)).FillRect(x+w*0.56, by, bw, bh)
		} else {
			txt, ok := ed.hudLookupText(loc, n.TextKey)
			if !ok {
				txt = n.TextKey
			}
			drawHUDNodeText(d, p, ed, n, txt, fg, x, y, w, h, sc, overflow)
		}

	case gameui.NodePrompt, gameui.NodeActionBar:
		if bg != 0 {
			d.SetFillColor(bg).BeginPath().RoundRect(x, y, w, h, radius).Fill()
		}
		txt := n.Action
		if n.Type == gameui.NodeActionBar {
			txt = strings.Join(n.Actions, "   ")
		} else if n.Label != "" {
			txt = n.Label
			if caption, ok := ed.hudLookupText(loc, n.Label); ok {
				txt = caption
			}
		}
		drawHUDNodeText(d, p, ed, n, txt, fg, x, y, w, h, sc, overflow)

	case gameui.NodeLabel:
		if bg != 0 {
			if radius == 0 {
				radius = 4 * sc
			}
			d.SetFillColor(bg).BeginPath().RoundRect(x, y, w, h, radius).Fill()
		}
		if n.TextKey != "" {
			txt, ok := ed.hudLookupText(loc, n.TextKey)
			if !ok {
				txt = n.TextKey
			}
			drawHUDNodeText(d, p, ed, n, txt, fg, x, y, w, h, sc, overflow)
		}

	case gameui.NodeProgressBar:
		track := bg
		if track == 0 {
			track = ed.previewColor(ui.Alpha(p.TextPrimary, 0.14))
		}
		barR := min(4*sc, h/2)
		d.SetFillColor(track).BeginPath().RoundRect(x, y, w, h, barR).Fill()
		lo, hi := n.Min, n.Max
		if lo == 0 && hi == 0 {
			lo, hi = 0, 1
		}
		var frac float32
		if hi > lo {
			frac = max(float32(0), min(float32(1), (n.Value-lo)/(hi-lo)))
		}
		if fillW := w * frac; fillW > 0 {
			fc := ed.previewColor(parseHUDColor(n.FillColor))
			if fc == 0 {
				fc = ed.previewColor(p.Accent.Fg)
			}
			d.SetFillColor(fc).BeginPath().RoundRect(x, y, fillW, h, min(barR, fillW/2)).Fill()
		}
		if n.TextKey != "" {
			txt, ok := ed.hudLookupText(loc, n.TextKey)
			if !ok {
				txt = n.TextKey
			}
			drawHUDNodeText(d, p, ed, n, txt, fg, x, y, w, h, sc, overflow)
		}

	case gameui.NodeSlider:
		if bg != 0 {
			d.SetFillColor(bg).BeginPath().RoundRect(x, y, w, h, 4*sc).Fill()
		}
		tx := x + 6*sc
		if n.TextKey != "" {
			txt, ok := ed.hudLookupText(loc, n.TextKey)
			if !ok {
				txt = n.TextKey
			}
			labelW := w * 0.42
			drawHUDNodeText(d, p, ed, n, txt, fg, x+2*sc, y, labelW, h, sc, overflow)
			tx = x + labelW + 4*sc
		}
		tw := max(float32(4), x+w-6*sc-tx)
		barH := max(float32(2), h*0.24)
		cy := y + h/2
		d.SetFillColor(ed.previewColor(ui.Alpha(p.TextPrimary, 0.18))).BeginPath().RoundRect(tx, cy-barH/2, tw, barH, barH/2).Fill()
		lo, hi := n.Min, n.Max
		if lo == 0 && hi == 0 {
			lo, hi = 0, 1
		}
		var frac float32
		if hi > lo {
			frac = max(float32(0), min(float32(1), (n.Value-lo)/(hi-lo)))
		}
		fillW := tw * frac
		if fillW > 0 {
			d.SetFillColor(ed.previewColor(p.Accent.Fg)).BeginPath().RoundRect(tx, cy-barH/2, fillW, barH, barH/2).Fill()
		}
		knobR := max(float32(2.5), min(h*0.32, 6*sc))
		d.SetFillColor(ed.previewColor(p.TextPrimary)).BeginPath().Arc(tx+fillW, cy, knobR, 0, 2*math.Pi, false).Fill()

	case gameui.NodeToggle:
		if bg != 0 {
			d.SetFillColor(bg).BeginPath().RoundRect(x, y, w, h, 4*sc).Fill()
		}
		boxS := max(float32(6), min(h*0.65, 14*sc))
		pad := max(float32(2), 4*sc)
		cy := y + h/2
		var indRight float32
		if st, ok := gameui.ParseToggleStyle(n.Style); ok && st == gameui.ToggleSwitch {
			sw := boxS * 1.7
			fill := ed.previewColor(ui.Alpha(p.TextPrimary, 0.18))
			knobX := x + pad + boxS/2
			if n.Checked {
				fill = ed.previewColor(p.Accent.Fg)
				knobX = x + pad + sw - boxS/2
			}
			d.SetFillColor(fill).BeginPath().RoundRect(x+pad, cy-boxS/2, sw, boxS, boxS/2).Fill()
			d.SetFillColor(ed.previewColor(p.TextPrimary)).BeginPath().Arc(knobX, cy, max(float32(2), boxS*0.35), 0, 2*math.Pi, false).Fill()
			indRight = x + pad + sw
		} else {
			fill := ed.previewColor(ui.Alpha(p.TextPrimary, 0.18))
			if n.Checked {
				fill = ed.previewColor(p.Accent.Fg)
			}
			d.SetFillColor(fill).BeginPath().RoundRect(x+pad, cy-boxS/2, boxS, boxS, 2*sc).Fill()
			indRight = x + pad + boxS
		}
		if n.TextKey != "" {
			txt, ok := ed.hudLookupText(loc, n.TextKey)
			if !ok {
				txt = n.TextKey
			}
			gap := max(float32(3), 6*sc)
			drawHUDNodeText(d, p, ed, n, txt, fg, indRight+gap, y, max(float32(0), x+w-(indRight+gap)), h, sc, overflow)
		}

	case gameui.NodeTextField:
		fill := bg
		if fill == 0 {
			fill = ed.previewColor(ui.Alpha(p.TextPrimary, 0.06))
		}
		if radius == 0 {
			radius = 4 * sc
		}
		d.SetFillColor(fill).BeginPath().RoundRect(x, y, w, h, radius).Fill()
		d.SetStrokeColor(ed.previewColor(ui.Alpha(p.TextPrimary, 0.28))).SetLineWidth(max(float32(1), sc)).BeginPath().RoundRect(x, y, w, h, radius).Stroke()
		if n.PlaceholderKey != "" {
			txt, ok := ed.hudLookupText(loc, n.PlaceholderKey)
			if !ok {
				txt = n.PlaceholderKey
			}
			drawHUDNodeText(d, p, ed, n, txt, ed.previewColor(p.TextMuted), x, y, w, h, sc, overflow)
		}

	case gameui.NodeList:
		fill := bg
		if fill == 0 {
			fill = ed.previewColor(ui.Alpha(p.TextPrimary, 0.05))
		}
		if radius == 0 {
			radius = 4 * sc
		}
		d.SetFillColor(fill).BeginPath().RoundRect(x, y, w, h, radius).Fill()
		d.SetStrokeColor(ed.previewColor(p.LineRaised)).SetLineWidth(max(float32(1), sc)).BeginPath().RoundRect(x, y, w, h, radius).Stroke()
		d.Save()
		d.ClipPath(new(core.Path).RoundRect(x, y, w, h, radius), core.NonZero)
		cols := max(1, n.Columns)
		gap := max(float32(2), n.Spacing*sc)
		pad := 3 * sc
		innerX, innerY := x+pad, y+pad
		innerW, innerH := max(float32(0), w-2*pad), max(float32(0), h-2*pad)
		cellFill := ed.previewColor(ui.Alpha(p.TextPrimary, 0.10))
		if n.Direction == "horizontal" {
			itemW := n.ItemWidth * sc
			if itemW <= 0 {
				if n.ItemHeight > 0 {
					itemW = max(float32(18), n.ItemHeight*sc)
				} else {
					itemW = max(float32(24), innerW*0.3)
				}
			}
			itemH := n.ItemHeight * sc
			if itemH <= 0 {
				itemH = max(float32(4), (innerH-gap*float32(cols-1))/float32(cols))
			}
			for cx := innerX; cx < innerX+innerW; cx += itemW + gap {
				for lane := range cols {
					cy := innerY + float32(lane)*(itemH+gap)
					d.SetFillColor(cellFill).BeginPath().RoundRect(cx, cy, itemW, itemH, max(float32(1), 2*sc)).Fill()
				}
			}
		} else {
			itemH := n.ItemHeight * sc
			if itemH <= 0 {
				itemH = max(float32(14), 40*sc)
			}
			itemW := n.ItemWidth * sc
			if itemW <= 0 {
				itemW = max(float32(4), (innerW-gap*float32(cols-1))/float32(cols))
			}
			for cy := innerY; cy < innerY+innerH; cy += itemH + gap {
				for lane := range cols {
					cx := innerX + float32(lane)*(itemW+gap)
					d.SetFillColor(cellFill).BeginPath().RoundRect(cx, cy, itemW, itemH, max(float32(1), 2*sc)).Fill()
				}
			}
		}
		d.Restore()

	case gameui.NodeCustom:
		fill := bg
		if fill == 0 {
			fill = ed.previewColor(ui.Alpha(p.Accent.Fg, 0.10))
		}
		d.SetFillColor(fill).BeginPath().RoundRect(x, y, w, h, 3*sc).Fill()
		d.SetStrokeColor(ed.previewColor(ui.Alpha(p.Accent.Fg, 0.55))).SetLineWidth(max(float32(1), sc)).BeginPath().RoundRect(x, y, w, h, 3*sc).Stroke()
		label := n.Kind
		if label == "" {
			label = n.ID
		}
		if label != "" {
			drawHUDNodeText(d, p, ed, n, label, ed.previewColor(p.TextMuted), x, y, w, h, sc, overflow)
		}
	}
}

func drawHUDNodeText(d *core.Drawing, p theme.Palette, ed *Editor, n *gameui.ScreenNodeDoc, txt string, fg core.Color, x, y, w, h, sc float32, overflow bool) {
	if fg == 0 {
		fg = ed.previewColor(p.TextPrimary)
	}
	fs := n.FontSize
	if fs <= 0 {
		fs = gameui.DefaultScreenFontSize
	}
	scaledFS := max(float32(6.5), fs*sc)
	font := core.Font{Size: core.Points(scaledFS)}
	var padL float32
	if n.Padding != nil {
		padL = n.Padding.Left * sc
	}
	tx := x + padL
	if !overflow && (n.Anchor == gameui.AnchorTopCenter || n.Anchor == gameui.AnchorCenter || n.Anchor == gameui.AnchorBottomCenter) && n.Padding == nil {
		tw, _ := gameui.MeasureScreenText(txt, fs)
		if tw*sc < w {
			tx = x + (w-tw*sc)/2
		}
	}
	ty := y + h/2 + scaledFS*0.34
	d.SetFillColor(fg).FillText(txt, tx, ty, font)
}

func hudAnchorPoint(dev gameui.DeviceProfile, n *gameui.ScreenNodeDoc) (float32, float32) {
	var sl, sr, st, sb float32
	if n.KeepInSafeArea() {
		sl = float32(dev.SafeArea.Left)
		sr = float32(dev.SafeArea.Right)
		st = float32(dev.SafeArea.Top)
		sb = float32(dev.SafeArea.Bottom)
	}
	a := n.EffectiveAnchor()
	var ax, ay float32
	switch a {
	case gameui.AnchorTopLeft, gameui.AnchorCenterLeft, gameui.AnchorBottomLeft:
		ax = sl
	case gameui.AnchorTopCenter, gameui.AnchorCenter, gameui.AnchorBottomCenter:
		ax = dev.Width / 2
	case gameui.AnchorTopRight, gameui.AnchorCenterRight, gameui.AnchorBottomRight:
		ax = dev.Width - sr
	}
	switch a {
	case gameui.AnchorTopLeft, gameui.AnchorTopCenter, gameui.AnchorTopRight:
		ay = st
	case gameui.AnchorCenterLeft, gameui.AnchorCenter, gameui.AnchorCenterRight:
		ay = dev.Height / 2
	case gameui.AnchorBottomLeft, gameui.AnchorBottomCenter, gameui.AnchorBottomRight:
		ay = dev.Height - sb
	}
	return ax, ay
}

func drawHUDAnchorDiamond(d *core.Drawing, p theme.Palette, x, y float32) {
	const r float32 = 5
	path := new(core.Path).
		MoveTo(x, y-r).
		LineTo(x+r, y).
		LineTo(x, y+r).
		LineTo(x-r, y).
		ClosePath()
	d.SetFillColor(p.Accent.Fg).FillPath(path, core.NonZero)
	d.SetStrokeColor(p.Bg).SetLineWidth(1.5).StrokePath(path)
}

// drawHUDZoomOverflow renders the 1.5× zoomed detail card preview in the right inspector showing the fixed box,
// overflowing localized string, and red diagonal-hatched spill area.
func drawHUDZoomOverflow(d *core.Drawing, size core.Size, p theme.Palette, n *gameui.ScreenNodeDoc, text string, over float32) {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	const zs float32 = 1.5

	d.Save()
	d.BeginPath().RoundRect(0, 0, w, h, 8).Clip()
	d.SetFillColor(p.Panel).FillRect(0, 0, w, h)

	boxH := max(float32(20), n.Height) * zs
	if boxH > h-8 {
		boxH = h - 8
	}
	boxW := max(float32(40), n.Width) * zs
	spillW := over * zs
	// Scale down slightly only if the zoomed box+spill would exceed the inspector card width.
	totalW := boxW + spillW
	avail := w - 24
	scale := float32(1)
	if totalW > avail && totalW > 0 {
		scale = avail / totalW
	}
	bx := float32(12)
	by := (h - boxH) / 2
	bw := boxW * scale
	sw := spillW * scale

	fill := parseHUDColor(n.Background)
	if fill == 0 {
		fill = ui.Alpha(p.Bg, 0.80)
	}
	d.SetFillColor(fill).BeginPath().RoundRect(bx, by, bw, boxH, 6).Fill()
	d.SetStrokeColor(p.Removed.Fg).SetLineWidth(1.5).BeginPath().RoundRect(bx, by, bw, boxH, 6).Stroke()

	// Red diagonal hatched spill region past the right edge of the box.
	if sw > 0 {
		d.Save()
		d.BeginPath().Rect(bx+bw, by, sw, boxH).Clip()
		d.SetFillColor(ui.Alpha(p.Removed.Fg, 0.14)).FillRect(bx+bw, by, sw, boxH)
		d.SetStrokeColor(ui.Alpha(p.Removed.Fg, 0.35)).SetLineWidth(2)
		for hx := bx + bw - boxH; hx < bx+bw+sw+boxH; hx += 8 {
			d.BeginPath().MoveTo(hx, by+boxH).LineTo(hx+boxH, by).Stroke()
		}
		d.Restore()
	}

	fs := n.FontSize
	if fs <= 0 {
		fs = gameui.DefaultScreenFontSize
	}
	font := core.Font{Size: core.Points(fs * zs * scale)}
	padL := float32(6)
	if n.Padding != nil && n.Padding.Left > 0 {
		padL = n.Padding.Left * zs * scale
	}
	d.SetFillColor(p.TextPrimary).FillText(text, bx+padL, by+boxH/2+(fs*zs*scale)*0.34, font)
	d.Restore()
}

func parseHUDColor(raw string) core.Color {
	if raw == "" {
		return 0
	}
	c, err := csscolor.Parse(raw)
	if err != nil {
		return 0
	}
	return c
}
