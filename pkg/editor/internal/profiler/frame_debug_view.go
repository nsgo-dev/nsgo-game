package profiler

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func frameDebugMainView(cx *core.Scope, st *State, p theme.Palette, snap *core.Memo[Snapshot]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		s := snap.Get()
		fc := s.FrameCapture

		captureBtn := actionButton(
			p,
			"profiler-frame-capture",
			func() string { return st.host.T("profiler.frame.capture") },
			st.host.T("profiler.frame.captureLabel"),
			true,
			func() {
				st.CaptureFrameFromUI()
			},
		)

		if fc == nil {
			emptyMsg := st.host.T("profiler.frame.empty")
			if s.FrameCaptureError != "" {
				emptyMsg = st.host.T("profiler.errorPrefix", l10n.Param("error", s.FrameCaptureError))
			}
			return core.View{
				TestID: "profiler-frame-debug-panel",
				Role:   core.RoleRegion,
				Label:  st.host.T("profiler.frame.regionLabel"),
				Style: core.Style{
					FlexGrow:       1,
					MinHeight:      core.Pt(180),
					Background:     p.Bg,
					CornerRadius:   8,
					BorderWidth:    1,
					BorderColor:    p.Line,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            12,
					Padding:        core.All(16),
				},
				Children: []core.Node{
					core.Text{
						TestID:  "profiler-frame-empty",
						Content: emptyMsg,
						Style: core.Style{
							FontSize: 12,
							Color:    p.TextMuted,
						},
					},
					captureBtn,
				},
			}
		}

		// Column 1: Pass & draw tree.
		var treeRows []core.Node
		for pi, pass := range fc.Passes {
			passIdx := pi
			passSelected := pi == s.FrameSelectedPass
			passBG := p.Panel
			passBorder := p.Line
			if passSelected {
				passBG = p.Accent.Fill
				passBorder = p.Accent.Edge
			}
			passMeta := st.host.T("profiler.frame.passMeta",
				l10n.Param("draws", pass.TotalDraws),
				l10n.Param("tris", pass.TotalTriangles),
			)
			if pass.DurationMs > 0 {
				passMeta = fmt.Sprintf("%s · %.2f ms", passMeta, pass.DurationMs)
			}
			treeRows = append(treeRows, core.View{
				TestID: fmt.Sprintf("profiler-frame-pass-%d", pi),
				Role:   core.RoleButton,
				Label:  st.host.T("profiler.frame.selectPassLabel", l10n.Param("pass", pass.Label)),
				Style: core.Style{
					Height:       core.Pt(26),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   passBG,
					BorderWidth:  1,
					BorderColor:  passBorder,
					Hover:        &core.Style{Background: p.Raised},
					FocusVisible: p.FocusRing(-2),
				},
				OnPress: func(core.PressEvent) {
					st.SelectFramePass(passIdx)
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(6),
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   framePassColor(p, pass.Kind),
							FlexShrink:   core.NoShrink,
						},
					},
					core.Text{
						Content: pass.Label,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextPrimary,
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content: passMeta,
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    10.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextMuted,
							FlexShrink:  core.NoShrink,
						},
					},
				},
			})

			for _, draw := range pass.Draws {
				drawIdx := draw.Index
				drawSelected := s.FrameSelectedDraw == draw.Index
				drawBG := p.Bg
				drawBorder := core.Transparent
				textColor := p.TextSecondary
				if draw.Skipped {
					textColor = p.TextFaint
				}
				if drawSelected {
					drawBG = p.Agent.Fill
					drawBorder = p.Agent.Edge
					textColor = p.TextPrimary
				}
				name := draw.ObjectName
				if name == "" {
					name = fmt.Sprintf("#%d", draw.ObjectID)
				}
				treeRows = append(treeRows, core.View{
					TestID: fmt.Sprintf("profiler-frame-draw-%d", draw.Index),
					Role:   core.RoleButton,
					Label: st.host.T("profiler.frame.selectDrawLabel",
						l10n.Param("index", draw.Index),
						l10n.Param("object", name),
					),
					Style: core.Style{
						Height:       core.Pt(24),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          6,
						Padding:      core.Edges{Left: 20, Right: 8},
						CornerRadius: 6,
						Background:   drawBG,
						BorderWidth:  1,
						BorderColor:  drawBorder,
						Hover:        &core.Style{Background: p.Raised},
						FocusVisible: p.FocusRing(-2),
					},
					OnPress: func(core.PressEvent) {
						st.SelectFrameDraw(drawIdx)
					},
					Children: []core.Node{
						core.Text{
							Content: fmt.Sprintf("#%d", draw.Index),
							Style: core.Style{
								FontFamily:  core.FontMonospace,
								FontSize:    10.5,
								FontVariant: core.FontTabularNums,
								Color:       p.TextFaint,
								Width:       core.Pt(24),
								FlexShrink:  core.NoShrink,
							},
						},
						core.Text{
							Content: name,
							Style: core.Style{
								FontSize:   11.5,
								Color:      textColor,
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								Overflow:   core.Hidden,
							},
						},
						core.Text{
							Content: draw.BlendState,
							Style: core.Style{
								FontFamily: core.FontMonospace,
								FontSize:   10,
								Color:      p.TextFaint,
								FlexShrink: core.NoShrink,
							},
						},
						core.Text{
							Content: fmt.Sprintf("%d△", draw.Triangles),
							Style: core.Style{
								FontFamily:  core.FontMonospace,
								FontSize:    10.5,
								FontVariant: core.FontTabularNums,
								Color:       p.TextMuted,
								FlexShrink:  core.NoShrink,
							},
						},
					},
				})
			}
		}

		// Resolve selected pass and selected draw for Column 2.
		var selPass *render3d.CapturedPass
		if s.FrameSelectedPass >= 0 && s.FrameSelectedPass < len(fc.Passes) {
			selPass = &fc.Passes[s.FrameSelectedPass]
		}
		var selDraw *render3d.CapturedDraw
		if s.FrameSelectedDraw > 0 {
			for pi := range fc.Passes {
				for di := range fc.Passes[pi].Draws {
					if fc.Passes[pi].Draws[di].Index == s.FrameSelectedDraw {
						selDraw = &fc.Passes[pi].Draws[di]
						break
					}
				}
			}
		}

		// Column 2: Selected pass target image + "draw up to here" scrubber + draw details.
		targetTitle := st.host.T("profiler.frame.targetTitle")
		targetMeta := ""
		if selPass != nil {
			targetTitle = selPass.Label
			fmtParts := []string{fmt.Sprintf("%d×%d", selPass.Target.Width, selPass.Target.Height)}
			if selPass.Target.ColorFormat != "" {
				fmtParts = append(fmtParts, selPass.Target.ColorFormat)
			}
			if selPass.Target.DepthFormat != "" {
				fmtParts = append(fmtParts, selPass.Target.DepthFormat)
			}
			targetMeta = strings.Join(fmtParts, " · ")
		}

		scrubLimit := s.FrameMaxDraws
		scrubText := st.host.T("profiler.frame.scrubAll", l10n.Param("total", fc.TotalDraws))
		scrubPct := float32(100)
		if scrubLimit > 0 && fc.TotalDraws > 0 {
			if scrubLimit > fc.TotalDraws {
				scrubLimit = fc.TotalDraws
			}
			scrubText = st.host.T("profiler.frame.scrubCount",
				l10n.Param("current", scrubLimit),
				l10n.Param("total", fc.TotalDraws),
			)
			scrubPct = min(max(float32(scrubLimit)/float32(fc.TotalDraws)*100, 0), 100)
		}

		var targetPreviewNode core.Node
		if rgba, ver := st.framePassTargetRGBA(s.FrameSelectedPass); rgba != nil {
			targetPreviewNode = core.Image{
				TestID:     "profiler-frame-target-image",
				Source:     core.ImageSource{Pixels: rgba, Version: ver},
				ResizeMode: core.Contain,
				Label:      st.host.T("profiler.frame.targetImageLabel", l10n.Param("pass", targetTitle)),
				Style: core.Style{
					Width:  core.Pct(100),
					Height: core.Pct(100),
				},
			}
		} else {
			targetPreviewNode = core.Text{
				TestID:  "profiler-frame-target-empty",
				Content: st.host.T("profiler.frame.noTargetImage"),
				Style: core.Style{
					FontSize: 11.5,
					Color:    p.TextFaint,
				},
			}
		}

		drawDetailText := st.host.T("profiler.frame.selectDrawHint")
		if selDraw != nil {
			kw := ""
			if len(selDraw.Keywords) > 0 {
				kw = " · " + strings.Join(selDraw.Keywords, ",")
			}
			drawDetailText = fmt.Sprintf(
				"#%d %s · %s · %s · %s · %s · ×%d%s",
				selDraw.Index,
				selDraw.ObjectName,
				selDraw.Material,
				selDraw.PipelineKey,
				selDraw.BlendState,
				selDraw.DepthState,
				selDraw.InstanceCount,
				kw,
			)
		}

		// Column 3: GPU resources sorted by size.
		texTotal, bufTotal := fc.TextureBytes, fc.BufferBytes
		resSummary := st.host.T("profiler.frame.resourcesSummary",
			l10n.Param("tex", formatBytes(int64(texTotal))),
			l10n.Param("buf", formatBytes(int64(bufTotal))),
		)
		resRows := make([]core.Node, 0, len(fc.Resources))
		for i, res := range fc.Resources {
			kindTag, kindBG, kindFG := gpuResourceKindBadge(res.Kind, p)
			resFormat := res.Format
			if resFormat == "" {
				resFormat = "—"
			}
			resRows = append(resRows, core.View{
				TestID: fmt.Sprintf("profiler-frame-resource-%d", i),
				Style: core.Style{
					Height:       core.Pt(24),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Padding:      core.Symmetric(0, 6),
					CornerRadius: 6,
					Background:   p.Panel,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Height:         core.Pt(16),
							Padding:        core.Symmetric(0, 4),
							CornerRadius:   4,
							Background:     kindBG,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FlexShrink:     core.NoShrink,
						},
						Children: []core.Node{
							core.Text{
								Content: kindTag,
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   9.5,
									FontWeight: core.FontWeightSemibold,
									Color:      kindFG,
								},
							},
						},
					},
					core.Text{
						Content:  res.Label,
						MaxLines: 1,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   10.5,
							Color:      p.TextSecondary,
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content:  res.Owner,
						MaxLines: 1,
						Style: core.Style{
							FontSize:   10,
							Color:      p.TextMuted,
							Width:      core.Pt(74),
							FlexShrink: core.NoShrink,
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content:  resFormat,
						MaxLines: 1,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   10,
							Color:      p.TextFaint,
							Width:      core.Pt(72),
							FlexShrink: core.NoShrink,
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content:  formatBytes(int64(res.Bytes)),
						MaxLines: 1,
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    10.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextPrimary,
							Width:       core.Pt(68),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
				},
			})
		}

		return core.View{
			TestID: "profiler-frame-debug-panel",
			Role:   core.RoleRegion,
			Label:  st.host.T("profiler.frame.regionLabel"),
			Style: core.Style{
				Direction: core.Row,
				FlexGrow:  1,
				MinHeight: core.Pt(220),
				Gap:       12,
				Overflow:  core.Hidden,
			},
			Children: []core.Node{
				// Column 1: Pass & Draw Tree
				core.View{
					TestID: "profiler-frame-tree",
					Style: core.Style{
						FlexGrow:     1,
						FlexBasis:    core.Pt(0),
						MinWidth:     core.Pt(240),
						Background:   p.Bg,
						CornerRadius: 8,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Padding:      core.Symmetric(8, 10),
						Gap:          6,
						Overflow:     core.Hidden,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        8,
							},
							Children: []core.Node{
								core.Text{
									Content: st.host.T("profiler.frame.passesTitle",
										l10n.Param("passes", fc.TotalPasses),
										l10n.Param("draws", fc.ExecutedDraws),
									),
									Style: core.Style{
										FontSize:   10.5,
										FontWeight: core.FontWeightSemibold,
										Color:      p.TextFaint,
										FlexGrow:   1,
									},
								},
								captureBtn,
							},
						},
						ui.ScrollView{
							Style: core.Style{
								FlexGrow:  1,
								FlexBasis: core.Pt(0),
							},
							Children: []core.Node{
								core.View{
									Style:    core.Style{Gap: 3},
									Children: treeRows,
								},
							},
						},
					},
				},

				// Column 2: Selected Pass Target Preview + Draw-Up-To-Here Scrubber + Draw State
				core.View{
					TestID: "profiler-frame-target-column",
					Style: core.Style{
						FlexGrow:     1,
						FlexBasis:    core.Pt(0),
						Background:   p.Bg,
						CornerRadius: 8,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Padding:      core.Symmetric(8, 10),
						Gap:          6,
						Overflow:     core.Hidden,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        8,
							},
							Children: []core.Node{
								core.Text{
									TestID:  "profiler-frame-target-title",
									Content: targetTitle,
									Style: core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   11,
										FontWeight: core.FontWeightSemibold,
										Color:      p.TextPrimary,
									},
								},
								core.Text{
									Content: targetMeta,
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    10.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextMuted,
										FlexGrow:    1,
									},
								},
							},
						},
						// Scrubber row: "Draw up to here"
						core.View{
							TestID: "profiler-frame-scrubber",
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        6,
							},
							Children: []core.Node{
								frameScrubButton(p, "profiler-frame-scrub-prev", "−", st.host.T("profiler.frame.scrubPrevLabel"), func() {
									next := scrubLimit - 1
									if scrubLimit == 0 {
										next = max(fc.TotalDraws-1, 1)
									}
									if next < 1 {
										next = 1
									}
									st.ScrubFrameDraws(next)
								}),
								core.View{
									Style: core.Style{
										FlexGrow:     1,
										Height:       core.Pt(6),
										CornerRadius: 3,
										Background:   p.LineRaised,
										Overflow:     core.Hidden,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												Width:        core.Pct(scrubPct),
												Height:       core.Pct(100),
												CornerRadius: 3,
												Background:   p.Accent.Fg,
											},
										},
									},
								},
								core.Text{
									TestID:  "profiler-frame-scrub-label",
									Content: scrubText,
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    10.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextSecondary,
										FlexShrink:  core.NoShrink,
									},
								},
								frameScrubButton(p, "profiler-frame-scrub-next", "+", st.host.T("profiler.frame.scrubNextLabel"), func() {
									if scrubLimit == 0 || scrubLimit >= fc.TotalDraws {
										st.ScrubFrameDraws(0)
										return
									}
									st.ScrubFrameDraws(scrubLimit + 1)
								}),
								frameScrubButton(p, "profiler-frame-scrub-full", st.host.T("profiler.frame.scrubAllBtn"), st.host.T("profiler.frame.scrubAllLabel"), func() {
									st.ScrubFrameDraws(0)
								}),
							},
						},
						// Pass target preview frame
						core.View{
							TestID: "profiler-frame-target-preview",
							Style: core.Style{
								FlexGrow:       1,
								FlexBasis:      core.Pt(0),
								Background:     p.Raised,
								CornerRadius:   6,
								BorderWidth:    1,
								BorderColor:    p.Line,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Padding:        core.All(4),
								Overflow:       core.Hidden,
							},
							Children: []core.Node{targetPreviewNode},
						},
						// Selected draw details strip
						core.View{
							TestID: "profiler-frame-draw-details",
							Style: core.Style{
								Height:       core.Pt(24),
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Padding:      core.Symmetric(0, 8),
								CornerRadius: 6,
								Background:   ui.Alpha(p.Raised, 0.9),
								BorderWidth:  1,
								BorderColor:  p.Line,
								Overflow:     core.Hidden,
							},
							Children: []core.Node{
								core.Text{
									Content:  drawDetailText,
									MaxLines: 1,
									Style: core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   10.5,
										Color:      p.TextSecondary,
										FlexGrow:   1,
										Overflow:   core.Hidden,
									},
								},
							},
						},
					},
				},

				// Column 3: GPU Resources sorted by size
				core.View{
					TestID: "profiler-frame-resources",
					Style: core.Style{
						FlexGrow:     1.1,
						FlexBasis:    core.Pt(0),
						MinWidth:     core.Pt(260),
						Background:   p.Bg,
						CornerRadius: 8,
						BorderWidth:  1,
						BorderColor:  p.Line,
						Padding:      core.Symmetric(8, 10),
						Gap:          6,
						Overflow:     core.Hidden,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        8,
							},
							Children: []core.Node{
								core.Text{
									Content: st.host.T("profiler.frame.resourcesTitle", l10n.Param("count", len(fc.Resources))),
									Style: core.Style{
										FontSize:   10.5,
										FontWeight: core.FontWeightSemibold,
										Color:      p.TextFaint,
										FlexGrow:   1,
									},
								},
								core.Text{
									TestID:  "profiler-frame-resources-summary",
									Content: resSummary,
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    10.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextMuted,
									},
								},
							},
						},
						core.View{
							Style: core.Style{
								Direction: core.Row,
								Gap:       6,
								Padding:   core.Symmetric(0, 6),
							},
							Children: []core.Node{
								core.Text{
									Content: st.host.T("profiler.frame.col.resource"),
									Style:   core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, FlexGrow: 1},
								},
								core.Text{
									Content:  st.host.T("profiler.frame.col.owner"),
									MaxLines: 1,
									Style:    core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(74), FlexShrink: core.NoShrink},
								},
								core.Text{
									Content:  st.host.T("profiler.frame.col.format"),
									MaxLines: 1,
									Style:    core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(72), FlexShrink: core.NoShrink},
								},
								core.Text{
									Content:  st.host.T("profiler.frame.col.size"),
									MaxLines: 1,
									Style:    core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(68), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight},
								},
							},
						},
						ui.ScrollView{
							Style: core.Style{
								FlexGrow:  1,
								FlexBasis: core.Pt(0),
							},
							Children: []core.Node{
								core.View{
									Style:    core.Style{Gap: 3},
									Children: resRows,
								},
							},
						},
					},
				},
			},
		}
	})
}

func framePassColor(p theme.Palette, kind string) core.Color {
	switch kind {
	case "shadow":
		return p.Warning.Fg
	case "sky":
		return p.Agent.Fg
	case "opaque":
		return p.Accent.Fg
	case "transparent":
		return p.Added.Fg
	case "post":
		return p.Changed.Fg
	default:
		return p.TextMuted
	}
}

func frameScrubButton(p theme.Palette, testID, text, label string, onPress func()) core.Node {
	return core.View{
		TestID: testID,
		Role:   core.RoleButton,
		Label:  label,
		Style: core.Style{
			Height:         core.Pt(22),
			MinWidth:       core.Pt(24),
			Padding:        core.Symmetric(0, 6),
			CornerRadius:   4,
			Background:     p.Raised,
			BorderWidth:    1,
			BorderColor:    p.LineRaised,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Hover:          &core.Style{Background: p.LineRaised},
			FocusVisible:   p.FocusRing(2),
		},
		OnPress: func(core.PressEvent) { onPress() },
		Children: []core.Node{
			core.Text{
				Content: text,
				Style: core.Style{
					FontFamily: core.FontMonospace,
					FontSize:   11,
					FontWeight: core.FontWeightMedium,
					Color:      p.TextPrimary,
				},
			},
		},
	}
}

func gpuResourceKindBadge(kind render3d.GPUResourceKind, p theme.Palette) (tag string, bg, fg core.Color) {
	switch kind {
	case render3d.GPUResourceBuffer:
		return "BUF", p.Changed.Fill, p.Changed.Fg
	case render3d.GPUResourcePipeline:
		return "PIPE", p.Agent.Fill, p.Agent.Fg
	default:
		return "TEX", p.Accent.Fill, p.Accent.Fg
	}
}
