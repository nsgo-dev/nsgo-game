package editor

import (
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	cutsceneGutterW  float32 = 112
	cutsceneLaneW    float32 = 624
	cutsceneTrackH   float32 = 36
	cutscenePreviewW float32 = 576
	cutscenePreviewH float32 = 324
)

// CutscenePanelView renders the full-workspace cutscene timeline and agent review screen (matching docs/design/editor/Animation.dc.html Screen 2 and Spec.dc.html tokens) whenever a cutscene is open and Play mode is not active.
func CutscenePanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.CutsceneOpen() && !ed.Playing()
		},
		Then: func(cx *core.Scope) core.Node { return cutscenePanel(cx, ed, rev) },
	}
}

func cutscenePanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		topBar := cutsceneTopBar(cx, p, ed, rev)
		leftRail := cutsceneLeftRail(cx, p, ed, rev)
		centerCol := cutsceneCenterColumn(cx, p, ed, rev)
		rightRail := cutsceneRightRail(cx, p, ed, rev)

		return core.View{
			TestID: "cutscene-panel",
			OnKeyDown: func(ev core.KeyEvent) bool {
				return ed.CutsceneHandleKeyEvent(ev, true)
			},
			OnKeyUp: func(ev core.KeyEvent) {
				ed.CutsceneHandleKeyEvent(ev, false)
			},
			Style: core.Style{
				FlexGrow:   1,
				FlexBasis:  core.Pt(0),
				Background: p.Bg,
				Overflow:   core.Hidden,
			},
			Children: []core.Node{
				topBar,
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return ed.CutsceneError() != nil
					},
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Padding:     core.Symmetric(6, 12),
								Background:  p.Panel,
								Borders:     core.Edges{Bottom: 1},
								BorderColor: p.Line,
							},
							Children: []core.Node{
								core.Text{
									TestID: "cutscene-error",
									ContentFunc: func() string {
										_ = rev.Get()
										if err := ed.CutsceneError(); err != nil {
											return ed.T("cutscene.previewError", l10n.Param("err", err.Error()))
										}
										return ""
									},
									Style: core.Style{FontSize: 11.5, Color: p.Removed.Fg},
								},
							},
						}
					},
				},
				core.View{
					Style: core.Style{
						Direction: core.Row,
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						Overflow:  core.Hidden,
					},
					Children: []core.Node{
						leftRail,
						centerCol,
						rightRail,
					},
				},
			},
		}
	})
}

func cutsceneTopBar(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.View{
		TestID: "cutscene-topbar",
		Style: core.Style{
			Height:         core.Pt(44),
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(0, 12),
			Gap:            12,
			Background:     p.Bg,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    p.Line,
		},
		Children: []core.Node{
			// Left breadcrumb: project / cutscenes / file.cutscene.yaml
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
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
							core.Text{
								Content: "A",
								Style:   core.Style{FontSize: 11, FontWeight: 700, Color: p.Accent.OnFill},
							},
						},
					},
					core.Text{
						TestID: "cutscene-breadcrumb-project",
						ContentFunc: func() string {
							_ = rev.Get()
							if ed.Project != nil && ed.Project.Name != "" {
								return ed.Project.Name
							}
							if ed.Doc != nil && ed.Doc.Name != "" {
								return ed.Doc.Name
							}
							return ed.T("cutscene.defaultProject")
						},
						Style: core.Style{FontSize: 12.5, FontWeight: 600, Color: p.TextPrimary},
					},
					core.Text{Content: "/", Style: core.Style{FontSize: 12.5, Color: p.TextFaint}},
					core.Text{Content: ed.T("cutscene.breadcrumbCutscenes"), Style: core.Style{FontSize: 12.5, Color: p.TextMuted}},
					core.Text{Content: "/", Style: core.Style{FontSize: 12.5, Color: p.TextFaint}},
					core.Text{
						TestID: "cutscene-breadcrumb-file",
						ContentFunc: func() string {
							_ = rev.Get()
							return cutsceneFileBaseName(ed)
						},
						Style: core.Style{FontSize: 12.5, Color: p.TextMuted},
					},
					core.Show{
						When: func() bool {
							_ = rev.Get()
							return ed.CutsceneDirty()
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "cutscene-dirty-dot",
								Style: core.Style{
									Width:        core.Pt(6),
									Height:       core.Pt(6),
									CornerRadius: 3,
									Background:   p.Changed.Fg,
								},
							}
						},
					},
				},
			},
			// Right review controls or Save/Close buttons
			core.Show{
				When: func() bool {
					_ = rev.Get()
					return ed.CutsceneReviewOpen()
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									_ = rev.Get()
									return ed.CutsceneReviewPrompt() != ""
								},
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID: "cutscene-review-prompt",
										ContentFunc: func() string {
											_ = rev.Get()
											return ed.T("cutscene.reviewFromPrompt", l10n.Param("prompt", ed.CutsceneReviewPrompt()))
										},
										Style: core.Style{FontSize: 12, Color: p.TextFaint},
									}
								},
							},
							// Before / After segmented toggle
							core.View{
								TestID: "cutscene-review-toggle",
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
									cutsceneSegButton(p, "cutscene-review-before", ed.T("cutscene.before"), func() bool {
										_ = rev.Get()
										return ed.CutsceneReviewShowingBefore()
									}, func() {
										ed.SetCutsceneReviewViewMode(CutsceneReviewBefore)
									}),
									cutsceneSegButton(p, "cutscene-review-after", ed.T("cutscene.after"), func() bool {
										_ = rev.Get()
										return !ed.CutsceneReviewShowingBefore()
									}, func() {
										ed.SetCutsceneReviewViewMode(CutsceneReviewAfter)
									}),
								},
							},
							core.Text{
								TestID:  "cutscene-peek-hint",
								Content: ed.T("cutscene.peekHint"),
								Style:   core.Style{FontSize: 11, Color: p.TextFaint},
							},
							core.View{
								Style: core.Style{
									Width:      core.Pt(1),
									Height:     core.Pt(22),
									Background: p.LineRaised,
								},
							},
							cutsceneActionButton(p, "cutscene-review-revert-all", func() string { return ed.T("cutscene.revertAll") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing()
							}, func() {
								ed.report(ed.RevertAllCutsceneReview())
							}),
							cutsceneActionButton(p, "cutscene-review-keep", func() string {
								_ = rev.Get()
								kept, total := ed.CutsceneReviewKeptCount()
								return ed.T("cutscene.keepCount", l10n.Param("kept", kept), l10n.Param("total", total))
							}, true, func() bool {
								_ = rev.Get()
								return ed.Playing()
							}, func() {
								ed.report(ed.KeepCutsceneReview())
							}),
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							cutsceneActionButton(p, "cutscene-save", func() string { return ed.T("cutscene.save") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing()
							}, func() {
								ed.report(ed.saveCutsceneFromPanel())
							}),
							cutsceneActionButton(p, "cutscene-close", func() string { return ed.T("cutscene.close") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing()
							}, func() {
								ed.report(ed.CloseCutscene())
							}),
						},
					}
				},
			},
		},
	}
}

func cutsceneLeftRail(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	type railEpoch struct {
		projectPath string
		filesRev    uint64
		structRev   uint64
	}
	epoch := core.NewMemo(cx, func() railEpoch {
		_ = rev.Get()
		return railEpoch{ed.ProjectPath, ed.filesRev, ed.cutscene.structRev}
	})
	railKey := core.NewMemo(cx, func() string {
		_ = epoch.Get()
		var b strings.Builder
		for _, c := range ed.ProjectCutscenes() {
			fmt.Fprintf(&b, "c:%s:%s:%v:%v|", c.Path, c.Kind, c.Length, c.InReview)
		}
		for _, ln := range ed.CutsceneLines() {
			fmt.Fprintf(&b, "l:%s:%s:%s:%v|", ln.ID, ln.En, ln.Zh, ln.Added)
		}
		fmt.Fprintf(&b, "open:%s|before:%v", ed.CutscenePath(), ed.CutsceneReviewShowingBefore())
		return b.String()
	})
	activeNodeBg := theme.CompositeOver(ui.Alpha(p.Accent.Fg, 0.12), p.Raised)

	return core.View{
		TestID: "cutscene-left-rail",
		Style: core.Style{
			Width:       core.Pt(232),
			FlexShrink:  core.NoShrink,
			Background:  p.Bg,
			Borders:     core.Edges{Right: 1},
			BorderColor: p.Line,
			Overflow:    core.Hidden,
		},
		Children: []core.Node{
			ui.ScrollView{
				Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = railKey.Get()
						entries := ed.ProjectCutscenes()
						lines := ed.CutsceneLines()
						enPath, _ := ed.CutsceneLocPaths()

						openName := cutsceneDisplayName(cutsceneFileBaseName(ed))
						cutRows := make([]core.Node, 0, len(entries))
						for i, entry := range entries {
							ent := entry
							active := ent.Name == openName
							meta := formatCutsceneSec(ent.Length)
							if ent.Kind == cutscene.KindVideo {
								if ent.Length > 0 {
									meta = ed.T("cutscene.videoMeta", l10n.Param("duration", formatCutsceneSecCompact(ent.Length)))
								} else {
									meta = ed.T("cutscene.videoKind")
								}
							}
							var bg core.Color
							nameCol := p.TextMuted
							if active {
								bg = activeNodeBg
								nameCol = p.TextPrimary
							}
							cutRows = append(cutRows, core.View{
								TestID: fmt.Sprintf("cutscene-list-%s", ent.Name),
								Role:   core.RoleButton,
								Label:  ed.T("cutscene.listItemLabel", l10n.Param("name", ent.Name), l10n.Param("meta", meta)),
								OnPress: func(core.PressEvent) {
									if ent.Path != "" && ed.Project != nil && !active {
										ed.report(ed.OpenCutsceneProjectFile(ent.Path))
									}
								},
								Style: core.Style{
									Height:         core.Pt(28),
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Padding:        core.Symmetric(0, 8),
									Gap:            8,
									CornerRadius:   6,
									Background:     bg,
									FocusVisible:   p.FocusRing(-2),
								},
								Children: []core.Node{
									core.Text{
										Content: ent.Name,
										Style:   core.Style{FontSize: 12.5, Color: nameCol, FlexGrow: 1},
									},
									core.Text{
										TestID:  fmt.Sprintf("cutscene-list-meta-%d", i),
										Content: meta,
										Style:   core.Style{FontSize: 11, Color: p.TextFaint},
									},
								},
							})
						}

						lineNodes := make([]core.Node, 0, len(lines))
						for _, ln := range lines {
							idCol := p.TextFaint
							if ln.Added {
								idCol = p.Added.Fg
							}
							enText := ln.En
							if enText == "" {
								enText = ed.T("cutscene.missingEnglish")
							}
							zhText := ln.Zh
							if zhText == "" {
								zhText = ed.T("cutscene.missingChinese")
							}
							lineNodes = append(lineNodes, core.View{
								TestID: "cutscene-rail-line-" + ln.ID,
								Style:  core.Style{Gap: 2},
								Children: []core.Node{
									core.Text{
										Content: ln.ID,
										Style:   core.Style{FontSize: 11.5, Color: idCol},
									},
									core.Text{
										Content: enText,
										Style:   core.Style{FontSize: 12, Color: p.TextSecondary},
									},
									core.Text{
										Content: zhText,
										Style:   core.Style{FontSize: 12, Color: p.TextFaint},
									},
								},
							})
						}
						if len(lineNodes) == 0 {
							lineNodes = append(lineNodes, core.Text{
								Content: ed.T("cutscene.noDialogueLines"),
								Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
							})
						}

						return core.View{
							Style: core.Style{Padding: core.Edges{Bottom: 12}},
							Children: []core.Node{
								core.View{
									Style: core.Style{
										Height:         core.Pt(36),
										Padding:        core.Symmetric(0, 14),
										JustifyContent: core.JustifyCenter,
									},
									Children: []core.Node{
										core.Text{
											Content: ed.T("cutscene.sectionCutscenes"),
											Style:   core.Style{FontSize: 11, FontWeight: 600, Color: p.TextFaint},
										},
									},
								},
								core.View{
									Style:    core.Style{Padding: core.Symmetric(0, 6), Gap: 2},
									Children: cutRows,
								},
								core.View{
									Style: core.Style{Padding: core.Edges{Top: 16, Left: 14, Right: 14, Bottom: 6}},
									Children: []core.Node{
										core.Text{
											TestID:  "cutscene-lines-header",
											Content: ed.T("cutscene.linesHeader", l10n.Param("path", enPath)),
											Style:   core.Style{FontSize: 11, FontWeight: 600, Color: p.TextFaint},
										},
									},
								},
								core.View{
									Style:    core.Style{Padding: core.Symmetric(0, 14), Gap: 12},
									Children: lineNodes,
								},
							},
						}
					}),
				},
			},
		},
	}
}

func cutsceneCenterColumn(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.View{
		TestID: "cutscene-center",
		Style: core.Style{
			FlexGrow:  1,
			FlexBasis: core.Pt(0),
			Overflow:  core.Hidden,
		},
		Children: []core.Node{
			cutscenePreviewStage(cx, p, ed, rev),
			cutsceneTimelineDrawer(cx, p, ed, rev),
		},
	}
}

func cutscenePreviewStage(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.View{
		TestID: "cutscene-preview-stage",
		Style: core.Style{
			FlexGrow:   1,
			FlexBasis:  core.Pt(0),
			Position:   core.Relative,
			Background: p.Viewport,
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			// Dot-grid viewport background matching Spec .vp
			core.Canvas{
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(0),
					Left:     core.Pt(0),
					Right:    core.Pt(0),
					Bottom:   core.Pt(0),
				},
				Draw: func(d *core.Drawing, size core.Size) {
					drawDotGrid(d, size, p)
				},
			},
			// Foreground preview frame + camera label + subtitle + review legend
			core.View{
				Style: core.Style{
					Position:   core.Absolute,
					Top:        core.Pt(10),
					Left:       core.Pt(24),
					Right:      core.Pt(16),
					Bottom:     core.Pt(10),
					Direction:  core.Row,
					AlignItems: core.AlignStart,
					Gap:        16,
				},
				Children: []core.Node{
					// Camera caption + 16:9 preview box
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							core.Text{
								TestID: "cutscene-camera-label",
								ContentFunc: func() string {
									_ = rev.Get()
									return ed.CutsceneCameraLabel()
								},
								Style: core.Style{FontSize: 11, Color: p.TextFaint},
							},
							core.View{
								TestID: "cutscene-preview-frame",
								Style: core.Style{
									Width:        core.Pt(core.Points(cutscenePreviewW)),
									Height:       core.Pt(core.Points(cutscenePreviewH)),
									Position:     core.Relative,
									CornerRadius: 4,
									Background:   p.Panel,
									BorderWidth:  1,
									BorderColor:  p.LineRaised,
									Overflow:     core.Hidden,
								},
								Children: []core.Node{
									core.Canvas{
										TestID: "cutscene-preview-canvas",
										Style: core.Style{
											Width:  core.Pct(100),
											Height: core.Pct(100),
										},
										Draw: func(d *core.Drawing, size core.Size) {
											_ = rev.Get()
											drawCutscenePreview(d, size, p, ed)
										},
									},
									// Before-mode indicator pill
									core.Show{
										When: func() bool {
											_ = rev.Get()
											return ed.CutsceneReviewShowingBefore()
										},
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "cutscene-before-banner",
												Style: core.Style{
													Position:       core.Absolute,
													Top:            core.Pt(12),
													Left:           core.Pt(138),
													Height:         core.Pt(26),
													Padding:        core.Symmetric(0, 12),
													CornerRadius:   13,
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													Background:     ui.Alpha(p.Bg, 0.92),
													BorderWidth:    1,
													BorderColor:    p.LineRaised,
												},
												Children: []core.Node{
													core.Text{
														Content: ed.T("cutscene.beforeBanner"),
														Style:   core.Style{FontSize: 11.5, Color: p.TextMuted},
													},
												},
											}
										},
									},
									// Subtitle bar
									core.Show{
										When: func() bool {
											_ = rev.Get()
											return ed.CutsceneActiveDialogue().Active
										},
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "cutscene-subtitle-wrap",
												Style: core.Style{
													Position:       core.Absolute,
													Left:           core.Pt(32),
													Right:          core.Pt(32),
													Bottom:         core.Pt(16),
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Padding:      core.Symmetric(8, 16),
															CornerRadius: 8,
															Background:   ui.Alpha(p.Bg, 0.88),
														},
														Children: []core.Node{
															core.Text{
																TestID: "cutscene-subtitle",
																ContentFunc: func() string {
																	_ = rev.Get()
																	return ed.CutsceneActiveDialogue().Text
																},
																Style: core.Style{FontSize: 14, Color: p.TextPrimary},
															},
														},
													},
												},
											}
										},
									},
								},
							},
						},
					},
					// Right-side review line-style legend (matching Animation.dc.html lines 354-358)
					core.Show{
						When: func() bool {
							_ = rev.Get()
							return ed.CutsceneReviewOpen()
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "cutscene-review-legend",
								Style: core.Style{
									Padding: core.Edges{Top: 22},
									Gap:     8,
								},
								Children: []core.Node{
									cutsceneLegendRow(p, ed.T("cutscene.legendAdded"), p.Added.Fg, true),
									cutsceneLegendRow(p, ed.T("cutscene.legendChanged"), p.Changed.Fg, true),
									cutsceneLegendRow(p, ed.T("cutscene.legendSelected"), p.Accent.Fg, false),
								},
							}
						},
					},
				},
			},
		},
	}
}

func cutsceneLegendRow(p theme.Palette, label string, col core.Color, dashed bool) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.Canvas{
				Style: core.Style{Width: core.Pt(12), Height: core.Pt(12)},
				Draw: func(d *core.Drawing, size core.Size) {
					d.Save()
					d.SetStrokeColor(col).SetLineWidth(1.5)
					if dashed {
						d.SetLineDash(3, 2)
					}
					d.BeginPath().RoundRect(1, 1, float32(size.Width)-2, float32(size.Height)-2, 2).Stroke()
					d.Restore()
				},
			},
			core.Text{
				Content: label,
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
			},
		},
	}
}

func cutsceneTimelineDrawer(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	structEpoch := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.cutscene.structRev
	})
	timelineStructure := core.NewMemo(cx, func() string {
		_ = structEpoch.Get()
		doc := ed.effectiveCutsceneDoc()
		if doc == nil {
			return ""
		}
		var b strings.Builder
		fmt.Fprintf(&b, "k=%s|len=%v|before=%v|", doc.EffectiveKind(), doc.Length, ed.CutsceneReviewShowingBefore())
		for ti, tr := range doc.Tracks {
			fmt.Fprintf(&b, "t%d:%s:%s|", ti, tr.Kind, tr.Name)
			for ci, cl := range tr.Clips {
				fmt.Fprintf(&b, "c%d:%s:%v:%v:%d|", ci, cl.ID, cl.Start, cl.Duration, ed.CutsceneClipReviewStatus(ti, ci))
			}
		}
		return b.String()
	})

	transport := core.View{
		TestID: "cutscene-transport",
		Style: core.Style{
			Height:         core.Pt(40),
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(0, 12),
			Gap:            12,
			Background:     p.Panel,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    p.Line,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					core.View{
						TestID: "cutscene-play",
						Role:   core.RoleButton,
						Label:  ed.T("cutscene.playPauseLabel"),
						OnPress: func(core.PressEvent) {
							if ed.Playing() {
								return
							}
							if ed.CutscenePlaying() {
								ed.PauseCutscene()
							} else {
								ed.report(ed.PlayCutscene())
							}
						},
						Style: core.Style{
							Height:         core.Pt(28),
							MinWidth:       core.Pt(56),
							Padding:        core.Symmetric(0, 10),
							CornerRadius:   8,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     p.LineRaised,
							FocusVisible:   p.FocusRing(2),
						},
						Children: []core.Node{
							core.Text{
								TestID: "cutscene-play-label",
								ContentFunc: func() string {
									_ = rev.Get()
									if ed.CutscenePlaying() {
										return ed.T("cutscene.pause")
									}
									return ed.T("cutscene.play")
								},
								Style: core.Style{FontSize: 12, FontWeight: 500, Color: p.TextPrimary},
							},
						},
					},
					core.Text{
						TestID: "cutscene-time",
						ContentFunc: func() string {
							_ = rev.Get()
							return formatCutsceneSec(ed.CutsceneTime())
						},
						Style: core.Style{FontSize: 11.5, FontWeight: 500, Color: p.TextPrimary},
					},
					core.Text{
						TestID: "cutscene-length",
						ContentFunc: func() string {
							_ = rev.Get()
							return "/ " + formatCutsceneSec(ed.CutsceneLength())
						},
						Style: core.Style{FontSize: 11.5, Color: p.TextFaint},
					},
					core.Show{
						When: func() bool {
							_ = rev.Get()
							return ed.CutsceneHasCurveTracks() && !ed.CutsceneReviewOpen()
						},
						Then: func(cx *core.Scope) core.Node {
							p := ed.Palette(cx)
							return core.View{
								TestID: "cutscene-view-toggle",
								Style: core.Style{
									Direction:    core.Row,
									Gap:          2,
									Padding:      core.All(2),
									CornerRadius: 8,
									Background:   p.Raised,
									BorderWidth:  1,
									BorderColor:  p.LineRaised,
								},
								Children: []core.Node{
									cutsceneSegButton(p, "cutscene-view-timeline", ed.T("cutscene.viewTimeline"), func() bool {
										_ = rev.Get()
										return ed.CutsceneViewMode() == AnimationViewDopeSheet
									}, func() {
										ed.SetCutsceneViewMode(AnimationViewDopeSheet)
									}),
									cutsceneSegButton(p, "cutscene-view-fcurve", ed.T("cutscene.viewFCurve"), func() bool {
										_ = rev.Get()
										return ed.CutsceneViewMode() == AnimationViewFCurve
									}, func() {
										ed.SetCutsceneViewMode(AnimationViewFCurve)
									}),
								},
							}
						},
					},
				},
			},
			core.Show{
				When: func() bool {
					_ = rev.Get()
					d := ed.effectiveCutsceneDoc()
					return d != nil && d.EffectiveKind() == cutscene.KindTimeline && !ed.CutsceneReviewOpen()
				},
				Then: func(cx *core.Scope) core.Node {
					kindOpts := []ui.Option[string]{
						{Value: string(cutscene.TrackCamera), Label: ed.T("cutscene.trackCamera")},
						{Value: string(cutscene.TrackActor), Label: ed.T("cutscene.trackActor")},
						{Value: string(cutscene.TrackDialogue), Label: ed.T("cutscene.trackDialogue")},
						{Value: string(cutscene.TrackSound), Label: ed.T("cutscene.trackSound")},
						{Value: string(cutscene.TrackMusic), Label: ed.T("cutscene.trackMusic")},
						{Value: string(cutscene.TrackSignal), Label: ed.T("cutscene.trackSignal")},
						{Value: string(cutscene.TrackAnimation), Label: ed.T("cutscene.trackAnimation")},
						{Value: string(cutscene.TrackActivation), Label: ed.T("cutscene.trackActivation")},
						{Value: string(cutscene.TrackControl), Label: ed.T("cutscene.trackControl")},
						{Value: string(cutscene.TrackIK), Label: ed.T("cutscene.trackIK")},
						{Value: string(cutscene.TrackAim), Label: ed.T("cutscene.trackAim")},
						{Value: string(cutscene.TrackSplineIK), Label: ed.T("cutscene.trackSplineIK")},
						{Value: string(cutscene.TrackRagdoll), Label: ed.T("cutscene.trackRagdoll")},
						{Value: string(cutscene.TrackCopy), Label: ed.T("cutscene.trackCopy")},
						{Value: string(cutscene.TrackDriver), Label: ed.T("cutscene.trackDriver")},
						{Value: string(cutscene.TrackParent), Label: ed.T("cutscene.trackParent")},
						{Value: string(cutscene.TrackSpring), Label: ed.T("cutscene.trackSpring")},
						{Value: string(cutscene.TrackSimulation), Label: ed.T("cutscene.trackSimulation")},
						{Value: string(cutscene.TrackStretch), Label: ed.T("cutscene.trackStretch")},
					}
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Select[string]{
								TestID:  "cutscene-add-track-kind",
								Label:   ed.T("cutscene.addTrackKind"),
								Options: kindOpts,
								Value: func() string {
									_ = rev.Get()
									if ed.cutscene.newTrackKind == "" {
										return string(cutscene.TrackActor)
									}
									return string(ed.cutscene.newTrackKind)
								},
								OnChange: func(v string) {
									ed.cutscene.newTrackKind = cutscene.TrackKind(v)
									ed.notify()
								},
							},
							cutsceneActionButton(p, "cutscene-add-track", func() string { return ed.T("cutscene.addTrack") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing()
							}, func() {
								k := ed.cutscene.newTrackKind
								if k == "" {
									k = cutscene.TrackActor
								}
								ed.report(ed.AddCutsceneTrack(k, ed.SelectedID))
							}),
							cutsceneActionButton(p, "cutscene-add-clip", func() string { return ed.T("cutscene.addClip") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing() || ed.cutscene.selTrack < 0
							}, func() {
								if ti := ed.cutscene.selTrack; ti >= 0 {
									ed.report(ed.AddCutsceneClip(ti))
								}
							}),
							cutsceneActionButton(p, "cutscene-delete-clip", func() string { return ed.T("cutscene.deleteClip") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing() || ed.cutscene.selTrack < 0 || ed.cutscene.selClip < 0
							}, func() {
								if ti, ci := ed.cutscene.selTrack, ed.cutscene.selClip; ti >= 0 && ci >= 0 {
									ed.report(ed.DeleteCutsceneClip(ti, ci))
								}
							}),
							cutsceneActionButton(p, "cutscene-delete-track", func() string { return ed.T("cutscene.deleteTrack") }, false, func() bool {
								_ = rev.Get()
								return ed.Playing() || ed.cutscene.selTrack < 0
							}, func() {
								if ti := ed.cutscene.selTrack; ti >= 0 {
									ed.report(ed.DeleteCutsceneTrack(ti))
								}
							}),
						},
					}
				},
			},
			core.Text{
				Content: ed.T("cutscene.scrubHint"),
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
			},
		},
	}

	body := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = timelineStructure.Get()
		doc := ed.effectiveCutsceneDoc()
		if doc == nil {
			return nil
		}
		if doc.EffectiveKind() == cutscene.KindVideo {
			return core.View{
				TestID: "cutscene-video-info",
				Style:  core.Style{Padding: core.All(16), Gap: 6},
				Children: []core.Node{
					core.Text{
						Content: ed.T("cutscene.videoInfoTitle", l10n.Param("source", doc.Source)),
						Style:   core.Style{FontSize: 13, FontWeight: 600, Color: p.TextPrimary},
					},
					core.Text{
						Content: ed.T("cutscene.videoInfoMeta", l10n.Param("fit", effectiveFitLabel(doc.Fit)), l10n.Param("skippable", doc.Skippable)),
						Style:   core.Style{FontSize: 12, Color: p.TextFaint},
					},
				},
			}
		}

		lengthSec := time.Duration(doc.Length).Seconds()
		if lengthSec <= 0 {
			lengthSec = 1
		}
		pxPerSec := cutsceneLaneW / float32(lengthSec)

		// Thumbnail strip (24 clickable thumbnails).
		thumbs := ed.CutsceneThumbs()
		thumbW := (cutsceneLaneW - float32(cutsceneThumbCount-1)*2) / float32(cutsceneThumbCount)
		thumbNodes := make([]core.Node, cutsceneThumbCount)
		for i := range cutsceneThumbCount {
			idx := i
			tt := time.Duration(float64(i) / float64(cutsceneThumbCount) * float64(doc.Length))
			var sample *CutsceneThumbSample
			if idx < len(thumbs) {
				s := thumbs[idx]
				sample = &s
			}
			thumbNodes[i] = core.View{
				TestID: fmt.Sprintf("cutscene-thumb-%d", idx),
				Role:   core.RoleButton,
				Label:  ed.T("cutscene.scrubToLabel", l10n.Param("time", formatCutsceneSec(tt))),
				OnPress: func(core.PressEvent) {
					ed.SeekCutscene(tt)
				},
				StyleFunc: func() core.Style {
					_ = rev.Get()
					step := time.Duration(doc.Length) / cutsceneThumbCount
					diff := ed.CutsceneTime() - tt
					if diff < 0 {
						diff = -diff
					}
					border := p.LineRaised
					bw := core.Points(1)
					if diff <= step/2 {
						border = p.Accent.Fg
						bw = 1.5
					}
					return core.Style{
						Width:        core.Pt(core.Points(thumbW)),
						Height:       core.Pt(38),
						CornerRadius: 4,
						Background:   p.Viewport,
						BorderWidth:  bw,
						BorderColor:  border,
						Overflow:     core.Hidden,
						FocusVisible: p.FocusRing(2),
					}
				},
				Children: []core.Node{
					core.Canvas{
						Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
						Draw: func(d *core.Drawing, size core.Size) {
							drawCutsceneThumb(d, size, p, sample)
						},
					},
				},
			}
		}

		thumbRow := core.View{
			TestID: "cutscene-thumb-strip",
			Style: core.Style{
				Height:    core.Pt(38),
				Direction: core.Row,
			},
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(core.Points(cutsceneGutterW))}},
				core.View{
					Style:    core.Style{Direction: core.Row, Gap: 2},
					Children: thumbNodes,
				},
			},
		}

		// Seconds ruler
		maxTick := int(math.Ceil(lengthSec))
		stepSec := 1
		if maxTick > 20 {
			stepSec = max(1, maxTick/12)
		}
		tickNodes := make([]core.Node, 0, maxTick+1)
		for s := 0; s <= maxTick; s += stepSec {
			x := float32(s) * pxPerSec
			if x > cutsceneLaneW-12 {
				x = cutsceneLaneW - 12
			}
			tickNodes = append(tickNodes, core.View{
				Style: core.Style{
					Position:    core.Absolute,
					Left:        core.Pt(core.Points(x)),
					Bottom:      core.Pt(2),
					Padding:     core.Edges{Left: 4},
					Borders:     core.Edges{Left: 1},
					BorderColor: p.LineRaised,
				},
				Children: []core.Node{
					core.Text{
						Content: fmt.Sprintf("%d", s),
						Style:   core.Style{FontSize: 10.5, Color: p.TextFaint},
					},
				},
			})
		}
		rulerRow := core.View{
			TestID: "cutscene-ruler",
			Style: core.Style{
				Height:    core.Pt(20),
				Direction: core.Row,
			},
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(core.Points(cutsceneGutterW))}},
				core.View{
					Style: core.Style{
						Position: core.Relative,
						Width:    core.Pt(core.Points(cutsceneLaneW)),
						Height:   core.Pt(20),
					},
					Children: tickNodes,
				},
			},
		}

		// Track rows with positioned clips and signal markers
		trackRows := make([]core.Node, 0, len(doc.Tracks))
		for ti, tr := range doc.Tracks {
			trackIdx := ti
			track := tr
			laneItems := make([]core.Node, 0, len(track.Clips)+len(track.Markers))
			if track.Kind == cutscene.TrackSignal {
				for mi, mk := range track.Markers {
					markerIdx := mi
					marker := mk
					mxPos := float32(time.Duration(marker.At).Seconds()) * pxPerSec
					if mxPos > cutsceneLaneW-24 {
						mxPos = cutsceneLaneW - 24
					}
					testID := fmt.Sprintf("cutscene-marker-%d-%d", trackIdx, markerIdx)
					if marker.ID != "" {
						testID = "cutscene-marker-" + marker.ID
					}
					onSkipFire := marker.OnSkip == cutscene.SkipFire
					laneItems = append(laneItems, core.View{
						TestID: testID,
						Role:   core.RoleButton,
						Label: ed.T("cutscene.markerLabel",
							l10n.Param("name", marker.Name),
							l10n.Param("time", formatCutsceneSec(time.Duration(marker.At))),
						),
						OnPress: func(core.PressEvent) {
							ed.SelectCutsceneMarker(trackIdx, markerIdx)
						},
						Style: core.Style{
							Position:     core.Absolute,
							Left:         core.Pt(core.Points(mxPos)),
							Top:          core.Pt(6),
							Height:       core.Pt(24),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          5,
							Padding:      core.Symmetric(0, 7),
							CornerRadius: 12,
							Background:   ui.Alpha(p.Changed.Fg, 0.14),
							BorderWidth:  1,
							BorderColor:  p.Changed.Fg,
							FocusVisible: p.FocusRing(2),
						},
						Children: []core.Node{
							core.Canvas{
								Style: core.Style{
									Width:      core.Pt(8),
									Height:     core.Pt(8),
									FlexShrink: core.NoShrink,
								},
								Draw: func(d *core.Drawing, size core.Size) {
									_ = rev.Get()
									selT, selM, _, _, hasSel := ed.SelectedCutsceneMarker()
									selected := hasSel && selT == trackIdx && selM == markerIdx
									drawCutsceneSignalDiamond(d, size, p, onSkipFire, selected)
								},
							},
							core.Text{
								Content: marker.Name,
								Style:   core.Style{FontSize: 10.5, FontWeight: 500, Color: p.TextPrimary},
							},
						},
					})
				}
			} else {
				for ci, cl := range track.Clips {
					clipIdx := ci
					clip := cl
					startSec := time.Duration(clip.Start).Seconds()
					durSec := time.Duration(clip.Duration).Seconds()
					cxPos := float32(startSec) * pxPerSec
					cw := max(float32(20), float32(durSec)*pxPerSec-3)
					clipLabel := cutsceneClipDisplayLabel(track.Kind, clip)
					testID := fmt.Sprintf("cutscene-clip-%d-%d", trackIdx, clipIdx)
					if clip.ID != "" {
						testID = "cutscene-clip-" + clip.ID
					}
					laneItems = append(laneItems, core.View{
						TestID: testID,
						Role:   core.RoleButton,
						Label: ed.T("cutscene.clipLabel",
							l10n.Param("name", clipLabel),
							l10n.Param("start", formatCutsceneSec(time.Duration(clip.Start))),
							l10n.Param("end", formatCutsceneSec(time.Duration(clip.Start)+time.Duration(clip.Duration))),
						),
						OnPress: func(core.PressEvent) {
							ed.SelectCutsceneClip(trackIdx, clipIdx)
						},
						Style: core.Style{
							Position:     core.Absolute,
							Left:         core.Pt(core.Points(cxPos)),
							Top:          core.Pt(4),
							Width:        core.Pt(core.Points(cw)),
							Height:       core.Pt(28),
							CornerRadius: 6,
							Overflow:     core.Hidden,
							FocusVisible: p.FocusRing(2),
						},
						Children: []core.Node{
							// Canvas background with dashed (added/changed) or solid (selected/normal) border per Spec legend.
							core.Canvas{
								Style: core.Style{
									Position: core.Absolute,
									Top:      core.Pt(0),
									Left:     core.Pt(0),
									Right:    core.Pt(0),
									Bottom:   core.Pt(0),
								},
								Draw: func(d *core.Drawing, size core.Size) {
									_ = rev.Get()
									selT, selC, _, _, hasSel := ed.SelectedCutsceneClip()
									selected := hasSel && selT == trackIdx && selC == clipIdx
									status := ed.CutsceneClipReviewStatus(trackIdx, clipIdx)
									drawCutsceneClipBox(d, size, p, track.Kind, clip, status, selected)
								},
							},
							core.View{
								Style: core.Style{
									Width:          core.Pct(100),
									Height:         core.Pct(100),
									Padding:        core.Symmetric(0, 7),
									JustifyContent: core.JustifyCenter,
								},
								Children: []core.Node{
									core.Text{
										Content: clipLabel,
										Style:   core.Style{FontSize: 11, Color: p.TextSecondary},
									},
								},
							},
						},
					})
				}
			}

			trackRows = append(trackRows, core.View{
				TestID: fmt.Sprintf("cutscene-track-%d", trackIdx),
				Style: core.Style{
					Height:      core.Pt(core.Points(cutsceneTrackH)),
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:          core.Pt(core.Points(cutsceneGutterW)),
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Text{
								Content: localizedTrackDisplayName(ed, track),
								Style:   core.Style{FontSize: 12, Color: p.TextMuted},
							},
						},
					},
					core.View{
						Style: core.Style{
							Position: core.Relative,
							Width:    core.Pt(core.Points(cutsceneLaneW)),
							Height:   core.Pt(core.Points(cutsceneTrackH)),
						},
						Children: laneItems,
					},
				},
			})
		}

		// Playhead vertical line spanning thumbs + ruler + tracks
		playhead := core.View{
			TestID: "cutscene-playhead",
			StyleFunc: func() core.Style {
				_ = rev.Get()
				x := cutsceneGutterW
				if l := ed.CutsceneLength(); l > 0 {
					frac := float32(ed.CutsceneTime()) / float32(l)
					if frac < 0 {
						frac = 0
					}
					if frac > 1 {
						frac = 1
					}
					x += frac * cutsceneLaneW
				}
				return core.Style{
					Position:   core.Absolute,
					Left:       core.Pt(core.Points(x)),
					Top:        core.Pt(0),
					Bottom:     core.Pt(0),
					Width:      core.Pt(1.5),
					Background: p.Accent.Fg,
				}
			},
		}

		tracksStack := append([]core.Node{thumbRow, rulerRow}, trackRows...)
		return core.View{
			Style: core.Style{
				Padding: core.Symmetric(8, 12),
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{Position: core.Relative},
					Children: append(tracksStack, playhead),
				},
			},
		}
	})

	return core.View{
		TestID: "cutscene-timeline-drawer",
		Style: core.Style{
			Height:      core.Pt(364),
			FlexShrink:  core.NoShrink,
			Background:  p.Panel,
			Borders:     core.Edges{Top: 1},
			BorderColor: p.Line,
			Overflow:    core.Hidden,
		},
		Children: []core.Node{
			transport,
			core.Show{
				When: func() bool {
					_ = rev.Get()
					return ed.CutsceneViewMode() == AnimationViewFCurve
				},
				Then: func(cx *core.Scope) core.Node {
					return fcurveGraphView(cx, ed, rev, true)
				},
				Else: func(*core.Scope) core.Node {
					return ui.ScrollView{
						Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
						Children: []core.Node{body},
					}
				},
			},
		},
	}
}

func cutsceneRightRail(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	reviewEpoch := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.cutscene.structRev
	})
	reviewKey := core.NewMemo(cx, func() string {
		_ = reviewEpoch.Get()
		if !ed.CutsceneReviewOpen() {
			return "closed"
		}
		var b strings.Builder
		for i, ch := range ed.CutsceneReviewChanges() {
			fmt.Fprintf(&b, "%d:%s:%v:%v|", i, ch.ID, ch.Reverted, ed.CutsceneChangeFocused(i))
		}
		return b.String()
	})
	changedFill := ui.Alpha(p.Changed.Fg, 0.14)
	addedFill := ui.Alpha(p.Added.Fg, 0.12)
	removedFill := ui.Alpha(p.Removed.Fg, 0.14)
	activeNodeBg := theme.CompositeOver(ui.Alpha(p.Accent.Fg, 0.12), p.Raised)
	accentText := theme.CompositeOver(ui.Alpha(p.TextPrimary, 0.62), p.Accent.Fg)

	return core.View{
		TestID: "cutscene-right-rail",
		Style: core.Style{
			Width:       core.Pt(380),
			FlexShrink:  core.NoShrink,
			Background:  p.Panel,
			Borders:     core.Edges{Left: 1},
			BorderColor: p.Line,
			Overflow:    core.Hidden,
		},
		Children: []core.Node{
			// Top section: N CHANGES list while a review is open
			core.Show{
				When: func() bool {
					_ = rev.Get()
					return ed.CutsceneReviewOpen()
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "cutscene-review-section",
						Style: core.Style{
							Borders:     core.Edges{Bottom: 1},
							BorderColor: p.Line,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Height:         core.Pt(40),
									Padding:        core.Symmetric(0, 16),
									JustifyContent: core.JustifyCenter,
									Borders:        core.Edges{Bottom: 1},
									BorderColor:    p.Line,
								},
								Children: []core.Node{
									core.Text{
										TestID: "cutscene-review-header",
										ContentFunc: func() string {
											_ = rev.Get()
											_, total := ed.CutsceneReviewKeptCount()
											return ed.T("cutscene.reviewHeader", l10n.Param("count", total), l10n.Param("file", cutsceneFileBaseName(ed)))
										},
										Style: core.Style{FontSize: 11, FontWeight: 600, Color: p.TextFaint},
									},
								},
							},
							core.View{
								Style: core.Style{Padding: core.All(10), Gap: 6},
								Children: []core.Node{
									core.Dynamic(func(cx *core.Scope) core.Node {
										_ = reviewKey.Get()
										changes := ed.CutsceneReviewChanges()
										cards := make([]core.Node, 0, len(changes))
										for i, ch := range changes {
											idx := i
											c := ch
											focused := ed.CutsceneChangeFocused(idx)
											kept := !c.Reverted

											markCol := p.Changed.Fg
											markBg := changedFill
											switch c.Kind {
											case CutsceneChangeAdded:
												markCol = p.Added.Fg
												markBg = addedFill
											case CutsceneChangeRemoved:
												markCol = p.Removed.Fg
												markBg = removedFill
											}
											cardBg := p.Raised
											cardBorder := p.LineRaised
											bw := core.Points(1)
											if focused {
												cardBg = activeNodeBg
												cardBorder = p.Accent.Fg
												bw = 1.5
											}
											var cardOp core.Opacity
											if !kept {
												cardOp = core.Alpha(0.55)
											}
											toggleText := ed.T("cutscene.revert")
											toggleCol := p.TextSecondary
											if !kept {
												toggleText = ed.T("cutscene.restore")
												toggleCol = accentText
											}
											cards = append(cards, core.View{
												TestID: fmt.Sprintf("cutscene-change-%d", idx),
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          8,
													Padding:      core.Edges{Top: 6, Bottom: 6, Left: 10, Right: 8},
													CornerRadius: 12,
													Background:   cardBg,
													BorderWidth:  bw,
													BorderColor:  cardBorder,
													Opacity:      cardOp,
												},
												Children: []core.Node{
													core.View{
														TestID: fmt.Sprintf("cutscene-change-focus-%d", idx),
														Role:   core.RoleButton,
														Label:  c.Title,
														OnPress: func(core.PressEvent) {
															ed.FocusCutsceneReviewChange(idx)
														},
														Style: core.Style{
															FlexGrow:     1,
															FlexBasis:    core.Pt(0),
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          10,
															FocusVisible: p.FocusRing(-2),
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{
																	Width:          core.Pt(22),
																	Height:         core.Pt(22),
																	FlexShrink:     core.NoShrink,
																	CornerRadius:   6,
																	Background:     markBg,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																},
																Children: []core.Node{
																	core.Text{
																		Content: c.Sign,
																		Style:   core.Style{FontSize: 12, FontWeight: 600, Color: markCol},
																	},
																},
															},
															core.View{
																Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 1},
																Children: []core.Node{
																	core.Text{
																		Content: c.Title,
																		Style:   core.Style{FontSize: 12, FontWeight: 500, Color: p.TextPrimary},
																	},
																	core.Text{
																		Content: c.Detail,
																		Style:   core.Style{FontSize: 11, Color: p.TextFaint},
																	},
																},
															},
														},
													},
													core.View{
														TestID: fmt.Sprintf("cutscene-change-toggle-%d", idx),
														Role:   core.RoleButton,
														Label:  ed.T("cutscene.changeToggleLabel", l10n.Param("action", toggleText), l10n.Param("title", c.Title)),
														OnPress: func(core.PressEvent) {
															ed.report(ed.ToggleCutsceneReviewChange(idx))
														},
														Style: core.Style{
															Height:         core.Pt(28),
															Padding:        core.Symmetric(0, 10),
															CornerRadius:   6,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
															Background:     p.LineRaised,
															FocusVisible:   p.FocusRing(2),
														},
														Children: []core.Node{
															core.Text{
																Content: toggleText,
																Style:   core.Style{FontSize: 11.5, FontWeight: 500, Color: toggleCol},
															},
														},
													},
												},
											})
										}
										return core.View{Style: core.Style{Gap: 6}, Children: cards}
									}),
								},
							},
						},
					}
				},
			},
			// Bottom section: Selected Clip Inspector
			ui.ScrollView{
				Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{cutsceneClipInspector(cx, p, ed, rev)},
			},
		},
	}
}

func cutsceneClipInspector(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	easeOpts := []struct {
		easing cutscene.Easing
		label  string
	}{
		{cutscene.EaseLinear, ed.T("cutscene.easeLinear")},
		{cutscene.EaseIn, ed.T("cutscene.easeIn")},
		{cutscene.EaseOut, ed.T("cutscene.easeOut")},
		{cutscene.EaseInOut, ed.T("cutscene.easeInOut")},
		{cutscene.EaseHold, ed.T("cutscene.easeHold")},
	}

	easeButtons := make([]core.Node, len(easeOpts))
	for i, opt := range easeOpts {
		eVal := opt.easing
		eLbl := opt.label
		easeButtons[i] = cutsceneSegButton(p, "cutscene-ease-"+string(eVal), eLbl, func() bool {
			_ = rev.Get()
			_, _, cl, _, ok := ed.SelectedCutsceneClip()
			if !ok {
				return false
			}
			cur := cl.Easing
			if cur == "" {
				cur = cutscene.EaseLinear
			}
			return cur == eVal
		}, func() {
			ti, ci, _, _, ok := ed.SelectedCutsceneClip()
			if ok {
				ed.report(ed.SetCutsceneClipEasing(ti, ci, eVal))
			}
		})
	}
	easeButtons = append(easeButtons, cutsceneNamedEasingMenu(p, ed, rev))

	return core.Show{
		When: func() bool {
			_ = rev.Get()
			_, _, _, _, ok := ed.SelectedCutsceneClip()
			return ok
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "cutscene-clip-inspector",
				Style:  core.Style{Padding: core.All(14), Gap: 10},
				Children: []core.Node{
					// Selected clip title + track name
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.Text{
								TestID: "cutscene-sel-title",
								ContentFunc: func() string {
									_ = rev.Get()
									_, _, cl, tr, ok := ed.SelectedCutsceneClip()
									if !ok {
										return ""
									}
									return cutsceneClipDisplayLabel(tr.Kind, cl)
								},
								Style: core.Style{FontSize: 14, FontWeight: 600, Color: p.TextPrimary},
							},
							core.Text{
								TestID: "cutscene-sel-track",
								ContentFunc: func() string {
									_ = rev.Get()
									_, _, _, tr, ok := ed.SelectedCutsceneClip()
									if !ok {
										return ""
									}
									return localizedTrackDisplayName(ed, tr)
								},
								Style: core.Style{FontSize: 12, Color: p.TextFaint},
							},
						},
					},
					// Start ±0.1 s row
					cutsceneStepperRow(p, ed.T("cutscene.start"), "cutscene-start-down", "cutscene-start-value", "cutscene-start-up",
						ed.T("cutscene.startEarlier"), ed.T("cutscene.startLater"),
						func() string {
							_ = rev.Get()
							_, _, cl, _, ok := ed.SelectedCutsceneClip()
							if !ok {
								return "0.0 s"
							}
							return formatCutsceneSec(time.Duration(cl.Start))
						},
						func() { ed.report(ed.AdjustCutsceneClipStart(-100 * time.Millisecond)) },
						func() { ed.report(ed.AdjustCutsceneClipStart(100 * time.Millisecond)) },
					),
					// Duration ±0.1 s row
					cutsceneStepperRow(p, ed.T("cutscene.duration"), "cutscene-dur-down", "cutscene-dur-value", "cutscene-dur-up",
						ed.T("cutscene.durationShorter"), ed.T("cutscene.durationLonger"),
						func() string {
							_ = rev.Get()
							_, _, cl, _, ok := ed.SelectedCutsceneClip()
							if !ok {
								return "0.0 s"
							}
							return formatCutsceneSec(time.Duration(cl.Duration))
						},
						func() { ed.report(ed.AdjustCutsceneClipDuration(-100 * time.Millisecond)) },
						func() { ed.report(ed.AdjustCutsceneClipDuration(100 * time.Millisecond)) },
					),
					// Easing row (Camera, Actor, Animation and Custom tracks)
					core.Show{
						When: func() bool {
							_ = rev.Get()
							_, _, _, tr, ok := ed.SelectedCutsceneClip()
							return ok && cutsceneTrackSupportsEasing(tr.Kind)
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "cutscene-easing-row",
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        12,
								},
								Children: []core.Node{
									core.Text{
										Content: ed.T("cutscene.easing"),
										Style:   core.Style{Width: core.Pt(72), FontSize: 12, Color: p.TextMuted},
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
										Children: easeButtons,
									},
								},
							}
						},
					},
					// Dialogue line card (Dialogue tracks only)
					core.Show{
						When: func() bool {
							_ = rev.Get()
							_, _, _, tr, ok := ed.SelectedCutsceneClip()
							return ok && tr.Kind == cutscene.TrackDialogue
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "cutscene-line-card",
								Style: core.Style{
									Padding:      core.All(12),
									Gap:          6,
									CornerRadius: 12,
									Background:   p.Raised,
									BorderWidth:  1,
									BorderColor:  p.LineRaised,
								},
								Children: []core.Node{
									core.Text{
										TestID: "cutscene-line-id",
										ContentFunc: func() string {
											_ = rev.Get()
											_, _, cl, _, _ := ed.SelectedCutsceneClip()
											return cl.Line
										},
										Style: core.Style{FontSize: 11.5, Color: p.TextFaint},
									},
									core.Text{
										TestID: "cutscene-line-en",
										ContentFunc: func() string {
											_ = rev.Get()
											_, _, cl, _, _ := ed.SelectedCutsceneClip()
											en, _ := ed.CutsceneLineText(cl.Line)
											if en == "" {
												return ed.T("cutscene.missingEnglish")
											}
											return en
										},
										Style: core.Style{FontSize: 12.5, Color: p.TextPrimary},
									},
									core.Text{
										TestID: "cutscene-line-zh",
										ContentFunc: func() string {
											_ = rev.Get()
											_, _, cl, _, _ := ed.SelectedCutsceneClip()
											_, zh := ed.CutsceneLineText(cl.Line)
											if zh == "" {
												return ed.T("cutscene.missingChinese")
											}
											return zh
										},
										Style: core.Style{FontSize: 12.5, Color: p.TextMuted},
									},
									core.Text{
										TestID: "cutscene-line-note",
										ContentFunc: func() string {
											_ = rev.Get()
											enPath, zhPath := ed.CutsceneLocPaths()
											return ed.T("cutscene.lineNote", l10n.Param("enPath", enPath), l10n.Param("zhPath", zhPath))
										},
										Style: core.Style{FontSize: 11, Color: p.TextFaint},
									},
								},
							}
						},
					},
					// Extended clip details card (Activation, Animation, Control, Custom tracks)
					core.Show{
						When: func() bool {
							_ = rev.Get()
							_, _, _, tr, ok := ed.SelectedCutsceneClip()
							if !ok {
								return false
							}
							return tr.Kind == cutscene.TrackActivation ||
								tr.Kind == cutscene.TrackAnimation ||
								tr.Kind == cutscene.TrackControl ||
								tr.Kind == cutscene.TrackIK ||
								tr.Kind == cutscene.TrackAim ||
								tr.Kind == cutscene.TrackSplineIK ||
								tr.Kind == cutscene.TrackRagdoll ||
								tr.Kind == cutscene.TrackCopy ||
								tr.Kind == cutscene.TrackDriver ||
								tr.Kind == cutscene.TrackParent ||
								tr.Kind == cutscene.TrackSpring ||
								tr.Kind == cutscene.TrackSimulation ||
								tr.Kind == cutscene.TrackStretch ||
								!cutscene.IsBuiltinTrackKind(tr.Kind)
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								_ = rev.Get()
								tIdx, cIdx, cl, tr, ok := ed.SelectedCutsceneClip()
								if !ok {
									return nil
								}
								var nodes []core.Node
								extRow := func(label string, ctrl core.Node) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											core.Text{Content: label, Style: core.Style{Width: core.Pt(76), FontSize: 11, Color: p.TextMuted, FlexShrink: core.NoShrink}},
											core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{ctrl}},
										},
									}
								}
								infoLine := func(s string) core.Node {
									return core.Text{Content: s, Style: core.Style{FontSize: 11.5, Color: p.TextSecondary}}
								}
								canEdit := func() bool {
									_ = rev.Get()
									return ed.Playing() || ed.CutsceneReviewShowingBefore()
								}
								editTextRow := func(testID, label string, get func(*cutscene.Track, *cutscene.Clip) string, set func(*cutscene.Track, *cutscene.Clip, string)) core.Node {
									return extRow(label, ui.Input{
										TestID:   testID,
										Label:    label,
										Disabled: canEdit,
										Value: func() string {
											_ = rev.Get()
											d := ed.effectiveCutsceneDoc()
											if d == nil || tIdx < 0 || tIdx >= len(d.Tracks) || cIdx < 0 || cIdx >= len(d.Tracks[tIdx].Clips) {
												return ""
											}
											return get(&d.Tracks[tIdx], &d.Tracks[tIdx].Clips[cIdx])
										},
										OnSubmit: func(v string) {
											ed.report(ed.EditCutsceneTrackClip(tIdx, cIdx, label, func(t *cutscene.Track, c *cutscene.Clip) {
												set(t, c, strings.TrimSpace(v))
											}))
										},
									})
								}
								switch tr.Kind {
								case cutscene.TrackActivation:
									nodes = append(nodes, editTextRow("cutscene-ext-target", ed.T("cutscene.ext.target"),
										func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Target },
										func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Target = v }))
								case cutscene.TrackAnimation:
									nodes = append(nodes,
										editTextRow("cutscene-ext-target", ed.T("cutscene.ext.target"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Target },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Target = v }),
										editTextRow("cutscene-ext-anim", ed.T("cutscene.ext.animation"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Animation },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) {
												c.Animation = v
												if v != "" {
													c.GLTFClip = ""
												}
											}),
										editTextRow("cutscene-ext-gltfclip", ed.T("cutscene.ext.gltfClip"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.GLTFClip },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) {
												c.GLTFClip = v
												if v != "" {
													c.Animation = ""
												}
											}),
									)
									if cl.Animation != "" {
										nodes = append(nodes, cutsceneActionButton(p, "cutscene-edit-fcurves", func() string {
											return ed.T("cutscene.editFCurves")
										}, false, canEdit, func() {
											ed.report(ed.OpenCutsceneClipFCurve(tIdx, cIdx))
										}))
									}
									if cl.EaseIn > 0 || cl.EaseOut > 0 {
										nodes = append(nodes, infoLine(ed.T("cutscene.blendRamps",
											l10n.Param("easeIn", formatCutsceneSecCompact(time.Duration(cl.EaseIn))),
											l10n.Param("easeOut", formatCutsceneSecCompact(time.Duration(cl.EaseOut))),
										)))
									}
									if cl.Hold != nil && *cl.Hold {
										nodes = append(nodes, infoLine(ed.T("cutscene.animationHold")))
									} else {
										nodes = append(nodes, infoLine(ed.T("cutscene.animationRestore")))
									}
								case cutscene.TrackControl:
									nodes = append(nodes,
										editTextRow("cutscene-ext-ctrl-cutscene", ed.T("cutscene.ext.cutscene"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Cutscene },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Cutscene = v }),
										editTextRow("cutscene-ext-ctrl-p3d", ed.T("cutscene.ext.particles3d"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Particles3D },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Particles3D = v }),
										editTextRow("cutscene-ext-ctrl-target", ed.T("cutscene.ext.target"),
											func(t *cutscene.Track, c *cutscene.Clip) string {
												if c.Target != "" {
													return c.Target
												}
												return t.Target
											},
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Target = v }),
									)
								case cutscene.TrackIK:
									if tr.Upper != "" {
										nodes = append(nodes, infoLine(fmt.Sprintf("%s → %s → %s", tr.Upper, tr.Lower, tr.End)))
									} else if len(tr.Chain) > 0 {
										nodes = append(nodes, infoLine(strings.Join(tr.Chain, " → ")))
									}
									nodes = append(nodes,
										editTextRow("cutscene-ext-ik-target", ed.T("cutscene.ext.target"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Target },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Target = v }),
										editTextRow("cutscene-ext-ik-poletarget", ed.T("cutscene.ext.poleTarget"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.PoleTarget },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) {
												c.PoleTarget = v
												if v != "" {
													c.Pole = nil
												}
											}),
									)
								case cutscene.TrackSplineIK:
									if len(tr.Chain) > 0 {
										nodes = append(nodes, infoLine(strings.Join(tr.Chain, " → ")))
									}
									nodes = append(nodes, editTextRow("cutscene-ext-spline-path", ed.T("cutscene.ext.path"),
										func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Path },
										func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Path = v }))
								case cutscene.TrackAim, cutscene.TrackCopy, cutscene.TrackRagdoll:
									nodes = append(nodes,
										editTextRow("cutscene-ext-track-target", ed.T("cutscene.ext.target"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Target },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Target = v }),
										editTextRow("cutscene-ext-clip-goal", ed.T("cutscene.ext.goal"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Target },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Target = v }),
									)
								case cutscene.TrackParent:
									nodes = append(nodes,
										editTextRow("cutscene-ext-track-target", ed.T("cutscene.ext.target"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Target },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Target = v }),
										editTextRow("cutscene-ext-clip-parent", ed.T("cutscene.ext.parent"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Parent },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Parent = v }),
									)
								case cutscene.TrackDriver:
									nodes = append(nodes,
										editTextRow("cutscene-ext-driver-target", ed.T("cutscene.ext.target"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Target },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Target = v }),
										editTextRow("cutscene-ext-driver-prop", ed.T("cutscene.ext.property"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Property },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Property = v }),
										editTextRow("cutscene-ext-driver-expr", ed.T("cutscene.ext.expr"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Expr },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Expr = v }),
									)
								case cutscene.TrackSpring:
									nodes = append(nodes,
										editTextRow("cutscene-ext-spring-root", ed.T("cutscene.ext.root"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Root },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Root = v }),
										editTextRow("cutscene-ext-spring-tip", ed.T("cutscene.ext.tip"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Tip },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Tip = v }),
									)
								case cutscene.TrackStretch:
									nodes = append(nodes,
										editTextRow("cutscene-ext-stretch-obj", ed.T("cutscene.ext.object"),
											func(t *cutscene.Track, _ *cutscene.Clip) string { return t.Object },
											func(t *cutscene.Track, _ *cutscene.Clip, v string) { t.Object = v }),
										editTextRow("cutscene-ext-stretch-goal", ed.T("cutscene.ext.goal"),
											func(_ *cutscene.Track, c *cutscene.Clip) string { return c.Target },
											func(_ *cutscene.Track, c *cutscene.Clip, v string) { c.Target = v }),
									)
								case cutscene.TrackSimulation:
									nodes = append(nodes, infoLine(ed.T("cutscene.ext.simulationInfo")))
								default:
									nodes = append(nodes, infoLine(ed.T("cutscene.customKind", l10n.Param("kind", string(tr.Kind)))))
									if tr.Target != "" {
										nodes = append(nodes, infoLine(ed.T("cutscene.activationTarget", l10n.Param("target", tr.Target))))
									}
									for _, k := range slices.Sorted(maps.Keys(cl.Custom)) {
										nodes = append(nodes, infoLine(fmt.Sprintf("%s: %v", k, cl.Custom[k])))
									}
								}
								return core.View{
									TestID: "cutscene-ext-card",
									Style: core.Style{
										Padding:      core.All(12),
										Gap:          6,
										CornerRadius: 12,
										Background:   p.Raised,
										BorderWidth:  1,
										BorderColor:  p.LineRaised,
									},
									Children: nodes,
								}
							})
						},
					},
					// Review-joined edit hint
					core.Show{
						When: func() bool {
							_ = rev.Get()
							if !ed.CutsceneReviewOpen() {
								return false
							}
							ti, ci, _, _, ok := ed.SelectedCutsceneClip()
							return (ok && ed.CutsceneClipManuallyEdited(ti, ci)) || ed.CutsceneReviewHasManualEdits()
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:  "cutscene-review-edited-hint",
								Content: ed.T("cutscene.reviewEditedHint"),
								Style:   core.Style{FontSize: 11.5, Color: p.Changed.Fg},
							}
						},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					_ = rev.Get()
					_, _, _, _, ok := ed.SelectedCutsceneMarker()
					return ok
				},
				Then: func(cx *core.Scope) core.Node {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						_ = rev.Get()
						_, _, m, tr, ok := ed.SelectedCutsceneMarker()
						if !ok {
							return nil
						}
						skipText := ed.T("cutscene.markerOnSkipIgnore")
						if m.OnSkip == cutscene.SkipFire {
							skipText = ed.T("cutscene.markerOnSkipFire")
						}
						children := []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									core.Text{
										TestID:  "cutscene-sel-marker-title",
										Content: m.Name,
										Style:   core.Style{FontSize: 14, FontWeight: 600, Color: p.TextPrimary},
									},
									core.Text{
										TestID:  "cutscene-sel-marker-track",
										Content: localizedTrackDisplayName(ed, tr),
										Style:   core.Style{FontSize: 12, Color: p.TextFaint},
									},
								},
							},
							core.Text{
								TestID:  "cutscene-sel-marker-at",
								Content: ed.T("cutscene.markerAt", l10n.Param("time", formatCutsceneSec(time.Duration(m.At)))),
								Style:   core.Style{FontSize: 12, Color: p.TextSecondary},
							},
							core.Text{
								TestID:  "cutscene-sel-marker-skip",
								Content: skipText,
								Style:   core.Style{FontSize: 12, Color: p.TextSecondary},
							},
						}
						if len(m.Args) > 0 {
							argNodes := make([]core.Node, 0, len(m.Args))
							for _, k := range slices.Sorted(maps.Keys(m.Args)) {
								argNodes = append(argNodes, core.Text{
									Content: fmt.Sprintf("%s: %v", k, m.Args[k]),
									Style:   core.Style{FontSize: 11.5, Color: p.TextSecondary},
								})
							}
							children = append(children, core.View{
								TestID: "cutscene-marker-args",
								Style: core.Style{
									Padding:      core.All(10),
									Gap:          4,
									CornerRadius: 10,
									Background:   p.Raised,
									BorderWidth:  1,
									BorderColor:  p.LineRaised,
								},
								Children: argNodes,
							})
						}
						return core.View{
							TestID:   "cutscene-marker-inspector",
							Style:    core.Style{Padding: core.All(14), Gap: 8},
							Children: children,
						}
					})
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(16)},
						Children: []core.Node{
							core.Text{
								Content: ed.T("cutscene.emptyInspector"),
								Style:   core.Style{FontSize: 12, Color: p.TextFaint},
							},
						},
					}
				},
			}
		},
	}
}

func cutsceneStepperRow(p theme.Palette, label, downID, valID, upID, downLabel, upLabel string, valFunc func() string, onDown, onUp func()) core.Node {
	btn := func(id, sym, aria string, onPress func()) core.Node {
		return core.View{
			TestID:  id,
			Role:    core.RoleButton,
			Label:   aria,
			OnPress: func(core.PressEvent) { onPress() },
			Style: core.Style{
				Width:          core.Pt(28),
				Height:         core.Pt(28),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FocusVisible:   p.FocusRing(2),
			},
			Children: []core.Node{
				core.Text{
					Content: sym,
					Style:   core.Style{FontSize: 13, FontWeight: 600, Color: p.TextSecondary},
				},
			},
		}
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        12,
		},
		Children: []core.Node{
			core.Text{
				Content: label,
				Style:   core.Style{Width: core.Pt(72), FontSize: 12, Color: p.TextMuted},
			},
			core.View{
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					CornerRadius: 8,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
				},
				Children: []core.Node{
					btn(downID, "−", downLabel, onDown),
					core.View{
						Style: core.Style{
							Width:          core.Pt(56),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Text{
								TestID:      valID,
								ContentFunc: valFunc,
								Style:       core.Style{FontSize: 11.5, FontWeight: 500, Color: p.TextPrimary},
							},
						},
					},
					btn(upID, "+", upLabel, onUp),
				},
			},
		},
	}
}

func cutsceneSegButton(p theme.Palette, testID, label string, active func() bool, onPress func()) core.Node {
	return core.View{
		TestID:  testID,
		Role:    core.RoleButton,
		Label:   label,
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			var bg core.Color
			if active() {
				bg = p.LineRaised
			}
			return core.Style{
				Height:         core.Pt(24),
				Padding:        core.Symmetric(0, 8),
				CornerRadius:   6,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     bg,
				FocusVisible:   p.FocusRing(2),
			}
		},
		Children: []core.Node{
			core.Text{
				Content: label,
				StyleFunc: func() core.Style {
					col := p.TextFaint
					if active() {
						col = p.TextPrimary
					}
					return core.Style{FontSize: 11.5, FontWeight: 500, Color: col}
				},
			},
		},
	}
}

// cutsceneNamedEasingMenu offers the named resource interps a clip easing also takes (every one but bezier and linear, which has its own button) in a menu next to the five easing buttons. Its face shows the selected clip's easing when it is one of these names.
func cutsceneNamedEasingMenu(p theme.Palette, ed *Editor, rev *core.Signal[uint64]) core.Node {
	named := func() (cutscene.Easing, bool) {
		_ = rev.Get()
		_, _, cl, _, ok := ed.SelectedCutsceneClip()
		if !ok {
			return "", false
		}
		switch cl.Easing {
		case "", cutscene.EaseLinear, cutscene.EaseIn, cutscene.EaseOut, cutscene.EaseInOut, cutscene.EaseHold:
			return "", false
		}
		return cl.Easing, true
	}
	var items []core.Node
	for _, mode := range resource.Interps() {
		if !mode.Eases() || mode == resource.InterpLinear {
			continue
		}
		eVal := cutscene.Easing(mode)
		items = append(items, ui.MenuItem{
			TestID: "cutscene-ease-" + string(eVal),
			Text:   string(eVal),
			OnSelect: func() {
				ti, ci, _, _, ok := ed.SelectedCutsceneClip()
				if ok {
					ed.report(ed.SetCutsceneClipEasing(ti, ci, eVal))
				}
			},
		})
	}
	return ui.Menu{
		TestID: "cutscene-ease-more",
		Label:  ed.T("cutscene.easeMoreLabel"),
		Face: core.View{
			StyleFunc: func() core.Style {
				var bg core.Color
				if _, ok := named(); ok {
					bg = p.LineRaised
				}
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Height:       core.Pt(24),
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   bg,
					FocusVisible: p.FocusRing(2),
				}
			},
			Children: []core.Node{
				core.Text{
					TestID: "cutscene-ease-more-label",
					ContentFunc: func() string {
						if e, ok := named(); ok {
							return string(e)
						}
						return ed.T("cutscene.easeMore")
					},
					StyleFunc: func() core.Style {
						col := p.TextFaint
						if _, ok := named(); ok {
							col = p.TextPrimary
						}
						return core.Style{FontSize: 11.5, FontWeight: 500, Color: col}
					},
				},
				core.Icon{
					SVG:   lucide.ChevronDown(),
					Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: p.TextMuted},
				},
			},
		},
		Children: items,
	}
}

// cutsceneActionButton uses Spec.dc.html AAA/AA contrast pairs: Accent.OnFill on Accent.Fg for primary Keep buttons, and TextSecondary on LineRaised for secondary buttons.
func cutsceneActionButton(p theme.Palette, testID string, textFunc func() string, primary bool, disabled func() bool, onPress func()) core.Node {
	bg := p.LineRaised
	fg := p.TextSecondary
	weight := core.FontWeight(500)
	if primary {
		bg = p.Accent.Fg
		fg = p.Accent.OnFill
		weight = 600
	}
	return core.View{
		TestID: testID,
		Role:   core.RoleButton,
		OnPress: func(core.PressEvent) {
			if disabled != nil && disabled() {
				return
			}
			onPress()
		},
		StyleFunc: func() core.Style {
			var op core.Opacity
			if disabled != nil && disabled() {
				op = core.Alpha(0.45)
			}
			return core.Style{
				Height:         core.Pt(30),
				Padding:        core.Symmetric(0, 12),
				CornerRadius:   8,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     bg,
				Opacity:        op,
				FocusVisible:   p.FocusRing(2),
			}
		},
		Children: []core.Node{
			core.Text{
				TestID:      testID + "-text",
				ContentFunc: textFunc,
				Style:       core.Style{FontSize: 12, FontWeight: weight, Color: fg},
			},
		},
	}
}

func drawDotGrid(d *core.Drawing, size core.Size, p theme.Palette) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	d.SetFillColor(p.Viewport).FillRect(0, 0, w, h)
	d.SetFillColor(p.ViewportDot)
	for gy := float32(8); gy < h; gy += 16 {
		for gx := float32(8); gx < w; gx += 16 {
			d.FillRect(gx, gy, 1.5, 1.5)
		}
	}
}

func drawCutscenePreview(d *core.Drawing, size core.Size, p theme.Palette, ed *Editor) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	d.SetFillColor(p.Panel).FillRect(0, 0, w, h)
	if img3D, ver := ed.cutscenePreview3DImage(); img3D != nil {
		b := img3D.Bounds()
		iw, ih := float32(b.Dx()), float32(b.Dy())
		if iw > 0 && ih > 0 {
			scale := min(w/iw, h/ih)
			dw, dh := iw*scale, ih*scale
			ox, oy := (w-dw)/2, (h-dh)/2
			d.DrawImageFrom(core.ImageSource{Pixels: img3D, Size: core.Size{Width: core.Points(iw), Height: core.Points(ih)}, Version: ver}, 0, 0, iw, ih, ox, oy, dw, dh)
			return
		}
	}
	scene := ed.CutscenePreviewScene()
	if scene == nil {
		// Subtle floor silhouette when no scene preview is built (e.g. video cutscene).
		d.SetFillColor(p.LineRaised).FillRect(0, h*0.82, w, h*0.18)
		return
	}
	vw, vh := float32(640), float32(360)
	if scene.Doc != nil && scene.Doc.VirtualWidth > 0 && scene.Doc.VirtualHeight > 0 {
		vw, vh = scene.Doc.VirtualWidth, scene.Doc.VirtualHeight
	}
	scale := min(w/vw, h/vh)
	offX := (w - vw*scale) / 2
	offY := (h - vh*scale) / 2

	d.Save()
	d.Translate(offX, offY).Scale(scale, scale)
	d.BeginPath().Rect(0, 0, vw, vh).Clip()
	if !scene.HasBackground {
		d.SetFillColor(p.Viewport).FillRect(0, 0, vw, vh)
	}
	scene.Draw(d)

	// Draw subtle Spec-colored placeholders for non-sprite marker objects so scenes with marker actors/doors/levers stay legible in the preview.
	camX, camY, zoom := float32(0), float32(0), float32(1)
	if scene.Camera != nil {
		camX = scene.Camera.X
		camY = scene.Camera.Y
		zoom = scene.Camera.EffectiveZoom()
	}
	d.Save()
	if scene.Camera != nil {
		d.Translate(vw/2, vh/2).Scale(zoom, zoom).Translate(-camX, -camY)
	}
	for _, layer := range scene.Layers {
		if !layer.Visible {
			continue
		}
		for _, bo := range layer.Objects {
			drawCutsceneMarkerObject(d, p, bo)
		}
	}
	d.Restore()
	d.Restore()
}

func drawCutsceneMarkerObject(d *core.Drawing, p theme.Palette, bo *sceneformat.BuiltObject) {
	if bo == nil || bo.Doc == nil {
		return
	}
	if bo.Sprite == nil {
		col := p.LineRaised
		idLower := strings.ToLower(bo.Doc.ID)
		switch {
		case strings.Contains(idLower, "slime"):
			col = p.Added.Fg
		case strings.Contains(idLower, "knight"), strings.Contains(idLower, "hero"), strings.Contains(idLower, "player"):
			col = p.Accent.Fg
		case strings.Contains(idLower, "lever"), strings.Contains(idLower, "torch"):
			col = p.Changed.Fg
		}
		d.SetFillColor(col).BeginPath().RoundRect(bo.Doc.X-14, bo.Doc.Y-18, 28, 36, 4).Fill()
	}
	for _, child := range bo.Children {
		drawCutsceneMarkerObject(d, p, child)
	}
}

func drawCutsceneThumb(d *core.Drawing, size core.Size, p theme.Palette, sample *CutsceneThumbSample) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	d.SetFillColor(p.Viewport).FillRect(0, 0, w, h)
	floorY := h * 0.80
	d.SetFillColor(p.LineRaised).FillRect(0, floorY, w, h-floorY)
	if sample == nil {
		return
	}
	scaleX := w / 640
	scaleY := h / 360
	for _, a := range sample.Actors {
		ax := (a.X - sample.CamX + 320) * scaleX
		ay := (a.Y - sample.CamY + 180) * scaleY
		if ax < -4 || ax > w+4 {
			continue
		}
		if ay < 2 {
			ay = 2
		}
		if ay > floorY-4 {
			ay = floorY - 4
		}
		col := p.TextSecondary
		if strings.Contains(strings.ToLower(a.ID), "slime") {
			col = p.Added.Fg
		}
		d.SetFillColor(col).BeginPath().RoundRect(ax-2, ay-4, 4, 6, 1).Fill()
	}
}

func drawCutsceneSignalDiamond(d *core.Drawing, size core.Size, p theme.Palette, onSkipFire, selected bool) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	cx, cy := w*0.5, h*0.5
	r := min(cx, cy) - 0.5
	col := p.Changed.Fg
	if selected {
		col = p.Accent.Fg
	} else if onSkipFire {
		col = p.Added.Fg
	}
	d.Save()
	d.SetFillColor(col).BeginPath().
		MoveTo(cx, cy-r).
		LineTo(cx+r, cy).
		LineTo(cx, cy+r).
		LineTo(cx-r, cy).
		ClosePath().
		Fill()
	d.Restore()
}

func drawCutsceneClipBox(d *core.Drawing, size core.Size, p theme.Palette, kind cutscene.TrackKind, cl cutscene.Clip, status CutsceneChangeKind, selected bool) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	fill := p.Raised
	switch kind {
	case cutscene.TrackDialogue:
		fill = ui.Alpha(p.Accent.Fg, 0.10)
	case cutscene.TrackSound, cutscene.TrackMusic:
		fill = ui.Alpha(p.Added.Fg, 0.10)
	case cutscene.TrackActivation:
		fill = ui.Alpha(p.Added.Fg, 0.16)
	case cutscene.TrackAnimation:
		fill = ui.Alpha(p.Changed.Fg, 0.14)
	case cutscene.TrackControl:
		fill = ui.Alpha(p.Accent.Fg, 0.15)
	case cutscene.TrackIK, cutscene.TrackAim, cutscene.TrackSplineIK, cutscene.TrackStretch:
		fill = ui.Alpha(p.Changed.Fg, 0.14)
	case cutscene.TrackRagdoll, cutscene.TrackSimulation, cutscene.TrackSpring:
		fill = ui.Alpha(p.Warning.Fg, 0.15)
	case cutscene.TrackCopy, cutscene.TrackDriver, cutscene.TrackParent:
		fill = ui.Alpha(p.Agent.Fg, 0.14)
	default:
		if !cutscene.IsBuiltinTrackKind(kind) {
			fill = ui.Alpha(p.Accent.Fg, 0.08)
		}
	}
	if status == CutsceneChangeAdded {
		fill = ui.Alpha(p.Added.Fg, 0.12)
	}
	d.Save()
	d.SetFillColor(fill).BeginPath().RoundRect(0, 0, w, h, 6).Fill()

	// Draw subtle ease-in / ease-out blend wedges on animation and custom clips.
	if (kind == cutscene.TrackAnimation || !cutscene.IsBuiltinTrackKind(kind)) && cl.Duration > 0 {
		durSec := time.Duration(cl.Duration).Seconds()
		if cl.EaseIn > 0 {
			inW := min(w*0.45, float32(time.Duration(cl.EaseIn).Seconds()/durSec)*w)
			if inW > 2 {
				d.SetStrokeColor(ui.Alpha(p.Changed.Fg, 0.55)).SetLineWidth(1).
					BeginPath().MoveTo(1, h-2).LineTo(inW, 2).Stroke()
			}
		}
		if cl.EaseOut > 0 {
			outW := min(w*0.45, float32(time.Duration(cl.EaseOut).Seconds()/durSec)*w)
			if outW > 2 {
				d.SetStrokeColor(ui.Alpha(p.Changed.Fg, 0.55)).SetLineWidth(1).
					BeginPath().MoveTo(w-outW, 2).LineTo(w-1, h-2).Stroke()
			}
		}
	}
	// Draw a crisp top accent bar for control clips and left accent bar for custom tracks.
	if kind == cutscene.TrackControl {
		d.SetFillColor(ui.Alpha(p.Accent.Fg, 0.45)).FillRect(4, 1, max(0, w-8), 2)
	} else if !cutscene.IsBuiltinTrackKind(kind) {
		d.SetFillColor(ui.Alpha(p.Accent.Fg, 0.65)).FillRect(1, 4, 2.5, max(0, h-8))
	}

	switch {
	case selected:
		d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.5).BeginPath().RoundRect(0.75, 0.75, w-1.5, h-1.5, 6).Stroke()
	case status == CutsceneChangeAdded:
		d.SetStrokeColor(p.Added.Fg).SetLineWidth(1.5).SetLineDash(4, 3).BeginPath().RoundRect(0.75, 0.75, w-1.5, h-1.5, 6).Stroke()
	case status == CutsceneChangeChanged:
		d.SetStrokeColor(p.Changed.Fg).SetLineWidth(1.5).SetLineDash(4, 3).BeginPath().RoundRect(0.75, 0.75, w-1.5, h-1.5, 6).Stroke()
	default:
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1).BeginPath().RoundRect(0.5, 0.5, w-1, h-1, 6).Stroke()
	}
	d.Restore()
}

func cutsceneFileBaseName(ed *Editor) string {
	if p := ed.CutscenePath(); p != "" {
		return path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	return "untitled.cutscene.yaml"
}

func effectiveFitLabel(fit cutscene.Fit) string {
	if fit == "" {
		return string(cutscene.FitContain)
	}
	return string(fit)
}
