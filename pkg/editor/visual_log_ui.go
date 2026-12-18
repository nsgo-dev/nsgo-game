package editor

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

// VisualLogPanelView renders the docked Visual Log panel with an entity list + search,
// category and level filters, an interactive step timeline scrubber, and filtered per-step
// messages and category snapshot fields.
func VisualLogPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	if ed == nil {
		return nil
	}
	searchDraft := core.NewSignal(cx, ed.VisualLogSearch())
	var timelineWidth float32 = 400

	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.VisualLogOpen()
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)

			scrubAtX := func(x float32) {
				minStep, maxStep, ok := ed.VisualLogStepRange()
				if !ok {
					return
				}
				if maxStep <= minStep || timelineWidth <= 24 {
					ed.SetVisualLogStep(minStep)
					return
				}
				const pad = float32(12)
				frac := (x - pad) / (timelineWidth - pad*2)
				if frac < 0 {
					frac = 0
				}
				if frac > 1 {
					frac = 1
				}
				span := float64(maxStep - minStep)
				step := minStep + uint64(math.Round(float64(frac)*span))
				ed.SetVisualLogStep(step)
			}

			levelBtn := func(active gamedebug.VLogLevel, level gamedebug.VLogLevel, idSuffix, labelKey string) core.Node {
				variant := specBtnQuiet
				if active == level {
					variant = specBtnAccent
				}
				return specPanelButton(p, specPanelButtonSpec{
					TestID:  "visual-log-level-" + idSuffix,
					Text:    ed.T(labelKey),
					Compact: true,
					Variant: variant,
					OnPress: func() {
						ed.SetVisualLogLevel(level)
					},
				})
			}

			// Header bar with title, level filters, step controls, and close button.
			header := specPanelHeader(p,
				specPanelTitle(p, "visual-log-title", lucide.Activity, ed.T("visualLog.title"), nil),
				core.Text{
					TestID: "visual-log-step-label",
					ContentFunc: func() string {
						_ = rev.Get()
						minStep, maxStep, ok := ed.VisualLogStepRange()
						if !ok {
							return ed.T("visualLog.emptyRange")
						}
						return ed.T("visualLog.stepRange",
							l10n.Param("step", fmt.Sprintf("%d", ed.VisualLogStep())),
							l10n.Param("min", fmt.Sprintf("%d", minStep)),
							l10n.Param("max", fmt.Sprintf("%d", maxStep)),
						)
					},
					Style: core.Style{
						FontFamily:  theme.FontFamilyMono,
						FontSize:    theme.FontCodeSize,
						FontVariant: core.FontTabularNums,
						Color:       p.TextSecondary,
					},
				},
				core.View{Style: core.Style{FlexGrow: 1}},
				// Step backward / forward controls
				specPanelButton(p, specPanelButtonSpec{
					TestID:  "visual-log-step-prev",
					Icon:    lucide.ChevronLeft,
					Label:   ed.T("visualLog.stepPrev"),
					Tooltip: ed.T("visualLog.stepPrev"),
					Compact: true,
					Variant: specBtnQuiet,
					OnPress: func() { ed.StepVisualLog(-1) },
				}),
				specPanelButton(p, specPanelButtonSpec{
					TestID:  "visual-log-step-next",
					Icon:    lucide.ChevronRight,
					Label:   ed.T("visualLog.stepNext"),
					Tooltip: ed.T("visualLog.stepNext"),
					Compact: true,
					Variant: specBtnQuiet,
					OnPress: func() { ed.StepVisualLog(1) },
				}),
				// Level filters
				core.Dynamic(func(cx *core.Scope) core.Node {
					_ = rev.Get()
					active := ed.VisualLogLevel()
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: specSpace4},
						Children: []core.Node{
							levelBtn(active, "", "all", "visualLog.levelAll"),
							levelBtn(active, gamedebug.VLogInfo, "info", "visualLog.levelInfo"),
							levelBtn(active, gamedebug.VLogWarn, "warn", "visualLog.levelWarn"),
							levelBtn(active, gamedebug.VLogError, "error", "visualLog.levelError"),
						},
					}
				}),
				// Close button
				specPanelButton(p, specPanelButtonSpec{
					TestID:  "visual-log-close",
					Icon:    lucide.X,
					Label:   ed.T("visualLog.close"),
					Tooltip: ed.T("visualLog.close"),
					Compact: true,
					Variant: specBtnQuiet,
					OnPress: func() { ed.SetVisualLogOpen(false) },
				}),
			)

			// Interactive step timeline scrubber + category chips row.
			timelineBar := core.View{
				TestID: "visual-log-timeline-bar",
				Style: core.Style{
					FlexShrink:  core.NoShrink,
					Padding:     core.Symmetric(specSpace4, specSpace16),
					Gap:         specSpace4,
					Background:  p.Bg,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					core.View{
						TestID: "visual-log-timeline-hit",
						Style: core.Style{
							Height:       core.Pt(26),
							CornerRadius: specRadiusControl,
							Background:   p.Panel,
							BorderWidth:  1,
							BorderColor:  p.Line,
							Cursor:       core.CursorPointer,
							Overflow:     core.Hidden,
						},
						OnMouseDown: func(ev core.MouseButtonEvent) {
							scrubAtX(float32(ev.Position.X))
						},
						OnPan: func(ev core.PanEvent) {
							scrubAtX(float32(ev.Position.X))
						},
						Children: []core.Node{
							core.Canvas{
								TestID: "visual-log-timeline",
								Style: core.Style{
									FlexGrow: 1,
									Height:   core.Pt(26),
								},
								Draw: func(d *core.Drawing, size core.Size) {
									_ = rev.Get()
									timelineWidth = float32(size.Width)
									drawVisualLogTimeline(d, p, ed, size)
								},
							},
						},
					},
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = rev.Get()
						cats := ed.VisualLogCategories()
						if len(cats) == 0 {
							return nil
						}
						activeCat := ed.VisualLogCategory()
						chips := make([]core.Node, 0, len(cats)+2)
						chips = append(chips, specSectionLabel(p, ed.T("visualLog.categoriesLabel")))
						allVariant := specBtnQuiet
						if activeCat == "" {
							allVariant = specBtnAccent
						}
						chips = append(chips, specPanelButton(p, specPanelButtonSpec{
							TestID:  "visual-log-cat-all",
							Text:    ed.T("visualLog.categoryAll"),
							Compact: true,
							Variant: allVariant,
							OnPress: func() { ed.SetVisualLogCategory("") },
						}))
						for _, cat := range cats {
							c := cat
							variant := specBtnQuiet
							if activeCat == c {
								variant = specBtnAccent
							}
							chips = append(chips, specPanelButton(p, specPanelButtonSpec{
								TestID:  "visual-log-cat-" + c,
								Text:    c,
								Compact: true,
								Variant: variant,
								OnPress: func() { ed.SetVisualLogCategory(c) },
							}))
						}
						return core.View{
							TestID: "visual-log-categories",
							Style: core.Style{
								Direction:  core.Row,
								Wrap:       core.Wrap,
								AlignItems: core.AlignCenter,
								Gap:        specSpace4,
							},
							Children: chips,
						}
					}),
				},
			}

			// Left rail: entity search input + entity list.
			entityRail := core.View{
				TestID: "visual-log-entity-rail",
				Style: core.Style{
					Width:       core.Pt(208),
					FlexShrink:  core.NoShrink,
					Borders:     core.Edges{Right: 1},
					BorderColor: p.Line,
					Padding:     core.All(specSpace8),
					Gap:         specSpace8,
					Overflow:    core.Hidden,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Height:       core.Pt(specRowHeight),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Padding:      core.Symmetric(0, specSpace8),
							CornerRadius: specRadiusControl,
							Background:   p.Bg,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
							FocusWithin:  p.FocusRing(2),
						},
						Children: []core.Node{
							core.Input{
								TestID:      "visual-log-search",
								Label:       ed.T("visualLog.searchLabel"),
								Placeholder: ed.T("visualLog.searchPlaceholder"),
								Value:       searchDraft.Get,
								OnFocus:     func() { ed.noteTextInputFocus(true) },
								OnBlur:      func() { ed.noteTextInputFocus(false) },
								OnChange: func(next string) {
									searchDraft.Set(next)
									ed.SetVisualLogSearch(next)
								},
								Style: core.Style{
									FlexGrow: 1,
									FontSize: theme.FontBodySize,
									Color:    p.TextPrimary,
								},
							},
						},
					},
					core.Scroll{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = rev.Get()
								selected := ed.VisualLogEntity()
								entities := ed.VisualLogEntities()
								rows := make([]core.Node, 0, len(entities)+1)
								rows = append(rows, specPanelRowButton(p, specPanelRowButtonSpec{
									TestID:   "visual-log-entity-all",
									Label:    ed.T("visualLog.allEntities"),
									Selected: func() bool { return selected == "" },
									OnPress:  func() { ed.SetVisualLogEntity("") },
									Children: []core.Node{
										core.Text{
											Content: ed.T("visualLog.allEntities"),
											Style: core.Style{
												FontSize: theme.FontBodySize,
												Color:    p.TextPrimary,
												FlexGrow: 1,
											},
										},
									},
								}))
								for _, sum := range entities {
									ent := sum.Entity
									countText := fmt.Sprintf("%d/%d", sum.Entries, sum.Shapes)
									rows = append(rows, specPanelRowButton(p, specPanelRowButtonSpec{
										TestID:   "visual-log-entity-" + ent,
										Label:    ent,
										Selected: func() bool { return selected == ent },
										OnPress:  func() { ed.SetVisualLogEntity(ent) },
										Children: []core.Node{
											core.Text{
												Content: ent,
												Style: core.Style{
													FontFamily: theme.FontFamilyMono,
													FontSize:   theme.FontCodeSize,
													Color:      p.TextPrimary,
													FlexGrow:   1,
												},
											},
											core.Text{
												Content: countText,
												Style: core.Style{
													FontFamily:  theme.FontFamilyMono,
													FontSize:    theme.FontSectionSize,
													FontVariant: core.FontTabularNums,
													Color:       p.TextMuted,
												},
											},
										},
									}))
								}
								return core.View{
									TestID:   "visual-log-entity-list",
									Style:    core.Style{Gap: 2},
									Children: rows,
								}
							}),
						},
					},
				},
			}

			// Right body: step entries, category snapshot fields, and active shape summary.
			entriesPane := core.Scroll{
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					MinWidth:  core.Pt(0),
					MinHeight: core.Pt(0),
					Padding:   core.All(specSpace8),
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = rev.Get()
						entries := ed.VisualLogVisibleEntries()
						step := ed.VisualLogStep()
						shapes := ed.VisualLogShapesAtStep(step)
						if len(entries) == 0 && len(shapes) == 0 {
							return core.Text{
								TestID:  "visual-log-empty",
								Content: ed.T("visualLog.empty"),
								Style: core.Style{
									FontSize: theme.FontBodySize,
									Color:    p.TextMuted,
								},
							}
						}
						rows := make([]core.Node, 0, len(entries)+2)
						if len(shapes) > 0 {
							rows = append(rows, core.Text{
								TestID: "visual-log-shapes-summary",
								Content: ed.T("visualLog.shapesAtStep",
									l10n.Param("count", fmt.Sprintf("%d", len(shapes))),
									l10n.Param("step", fmt.Sprintf("%d", step)),
								),
								Style: core.Style{
									FontFamily: theme.FontFamilyMono,
									FontSize:   theme.FontCodeSize,
									Color:      p.Accent.Fg,
								},
							})
						}
						for i, entry := range entries {
							lvlColor := p.TextSecondary
							switch entry.Level {
							case gamedebug.VLogWarn:
								lvlColor = p.Warning.Fg
							case gamedebug.VLogError:
								lvlColor = p.Removed.Fg
							}
							var details strings.Builder
							if entry.Message != "" {
								details.WriteString(entry.Message)
							}
							if len(entry.Fields) > 0 {
								if details.Len() > 0 {
									details.WriteString(" · ")
								}
								for fi, f := range entry.Fields {
									if fi > 0 {
										details.WriteString(", ")
									}
									details.WriteString(f.Name)
									details.WriteByte('=')
									details.WriteString(f.Value)
								}
							}
							rows = append(rows, core.View{
								TestID: fmt.Sprintf("visual-log-entry-%d", i),
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          specSpace8,
									Padding:      core.Symmetric(specSpace4, specSpace8),
									CornerRadius: specRadiusControl,
									Background:   p.Raised,
								},
								Children: []core.Node{
									core.Text{
										Content: fmt.Sprintf("#%d", entry.Step),
										Style: core.Style{
											FontFamily:  theme.FontFamilyMono,
											FontSize:    theme.FontCodeSize,
											FontVariant: core.FontTabularNums,
											Color:       p.TextMuted,
											FlexShrink:  core.NoShrink,
										},
									},
									core.Text{
										Content: entry.Entity,
										Style: core.Style{
											FontFamily: theme.FontFamilyMono,
											FontSize:   theme.FontCodeSize,
											FontWeight: core.FontWeightSemibold,
											Color:      p.TextPrimary,
											FlexShrink: core.NoShrink,
										},
									},
									core.Text{
										Content: entry.Category,
										Style: core.Style{
											FontFamily: theme.FontFamilyMono,
											FontSize:   theme.FontSectionSize,
											Color:      p.Agent.Fg,
											FlexShrink: core.NoShrink,
										},
									},
									core.Text{
										Content: details.String(),
										Style: core.Style{
											FontFamily: theme.FontFamilyMono,
											FontSize:   theme.FontCodeSize,
											Color:      lvlColor,
											FlexGrow:   1,
										},
									},
								},
							})
						}
						return core.View{
							TestID:   "visual-log-entries",
							Style:    core.Style{Gap: specSpace4},
							Children: rows,
						}
					}),
				},
			}

			body := core.View{
				Style: core.Style{
					Direction: core.Row,
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					MinHeight: core.Pt(0),
					Overflow:  core.Hidden,
				},
				Children: []core.Node{entityRail, entriesPane},
			}

			return specPanelContainer(cx, p, "visual-log-panel", ed.T("visualLog.title"), 324,
				header,
				timelineBar,
				body,
			)
		},
	}
}

func drawVisualLogTimeline(d *core.Drawing, p theme.Palette, ed *Editor, size core.Size) {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	d.Save().SetFillColor(p.Panel).FillRect(0, 0, w, h).Restore()

	const pad = float32(12)
	trackW := w - pad*2
	if trackW <= 0 {
		return
	}
	midY := h * 0.5
	d.Save().SetStrokeColor(p.LineRaised).SetLineWidth(2).
		BeginPath().MoveTo(pad, midY).LineTo(w-pad, midY).Stroke().Restore()

	minStep, maxStep, ok := ed.VisualLogStepRange()
	if !ok {
		return
	}
	xFor := func(step uint64) float32 {
		if maxStep <= minStep {
			return pad + trackW*0.5
		}
		if step < minStep {
			step = minStep
		} else if step > maxStep {
			step = maxStep
		}
		frac := float32(float64(step-minStep) / float64(maxStep-minStep))
		return pad + frac*trackW
	}

	// Draw per-step markers for entries and shapes in deterministic step order.
	entries, shapes := ed.VisualLogQuery(ed.VisualLogEntity(), ed.VisualLogSearch(), ed.VisualLogCategory(), ed.VisualLogLevel(), 0, 0)
	stepLevel := make(map[uint64]gamedebug.VLogLevel)
	for _, entry := range entries {
		if vlogLevelRank(entry.Level) > vlogLevelRank(stepLevel[entry.Step]) {
			stepLevel[entry.Step] = entry.Level
		}
	}
	entrySteps := make([]uint64, 0, len(stepLevel))
	for step := range stepLevel {
		entrySteps = append(entrySteps, step)
	}
	slices.Sort(entrySteps)
	for _, step := range entrySteps {
		lvl := stepLevel[step]
		col := p.Accent.Fg
		switch lvl {
		case gamedebug.VLogWarn:
			col = p.Warning.Fg
		case gamedebug.VLogError:
			col = p.Removed.Fg
		}
		x := xFor(step)
		d.Save().SetStrokeColor(col).SetLineWidth(2).
			BeginPath().MoveTo(x, 4).LineTo(x, h-4).Stroke().Restore()
	}
	shapeSet := make(map[uint64]struct{})
	for _, sh := range shapes {
		shapeSet[sh.Step] = struct{}{}
	}
	shapeSteps := make([]uint64, 0, len(shapeSet))
	for step := range shapeSet {
		shapeSteps = append(shapeSteps, step)
	}
	slices.Sort(shapeSteps)
	for _, step := range shapeSteps {
		x := xFor(step)
		d.Save().SetFillColor(p.Agent.Fg).
			BeginPath().Arc(x, midY, 3, 0, 2*math.Pi, false).Fill().Restore()
	}

	// Draw active playhead cursor at scrubbed step.
	px := xFor(ed.VisualLogStep())
	d.Save().
		SetStrokeColor(p.Accent.Edge).SetLineWidth(2.5).
		BeginPath().MoveTo(px, 2).LineTo(px, h-2).Stroke().
		SetFillColor(p.Accent.Fg).
		BeginPath().Arc(px, midY, 5, 0, 2*math.Pi, false).Fill().
		Restore()
}
