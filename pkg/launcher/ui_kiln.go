package launcher

import (
	"fmt"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// kilnPageShell mounts the Kiln 3D Modeling workspace with a persistent GPU 3D viewport scope
// so orbiting, zooming, shading switches, timeline scrubbing, and outliner selection update
// live at 60fps without tearing down or recreating the underlying Metal/WebGPU surface.
func kilnPageShell(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	showPathLoaderSig := core.NewSignal(cx, false)
	hasScene := func() bool {
		_ = rev.Get()
		ks := l.Kiln()
		return ks.HasScene || ks.Loading || l.IsSeeded()
	}

	return core.View{
		TestID: "view-kiln",
		Style:  core.Style{Position: core.Relative, Gap: 14},
		Children: []core.Node{
			// Top header + init menu + CLI banner + compact scene bar
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				showPath := showPathLoaderSig.Get()
				applyPalette(cx.Env().Dark())
				return kilnTopChrome(l, showPath, func() {
					showPathLoaderSig.Set(!showPathLoaderSig.Get())
				})
			}),
			// Active 3D Workspace + Outputs when a scene is open; clean Example Gallery otherwise.
			core.Show{
				When: hasScene,
				Then: func(cx *core.Scope) core.Node {
					var viewportBody core.Node
					if l.IsSeeded() {
						viewportBody = core.Dynamic(func(cx *core.Scope) core.Node {
							_ = rev.Get()
							applyPalette(cx.Env().Dark())
							return kilnSeededViewportStage(l)
						})
					} else {
						viewportBody = kilnGPUViewport(cx, rev, l)
					}
					return core.View{
						Style: core.Style{Gap: 14},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignStretch, Height: core.Pt(508), Gap: 12},
								Children: []core.Node{
									core.View{
										Style: core.Style{Width: core.Pt(236), Height: core.Pt(508), FlexShrink: core.Shrink(0)},
										Children: []core.Node{
											core.Dynamic(func(cx *core.Scope) core.Node {
												_ = rev.Get()
												applyPalette(cx.Env().Dark())
												return kilnOutlinerCard(l)
											}),
										},
									},
									core.View{
										Style: core.Style{
											FlexGrow:     1,
											MinWidth:     core.Pt(0),
											Height:       core.Pt(508),
											Background:   colSurface,
											BorderWidth:  1,
											BorderColor:  colCardBorder,
											CornerRadius: 8,
											Overflow:     core.Hidden,
										},
										Children: []core.Node{
											core.Dynamic(func(cx *core.Scope) core.Node {
												_ = rev.Get()
												applyPalette(cx.Env().Dark())
												return kilnViewportToolbar(l)
											}),
											viewportBody,
											core.Dynamic(func(cx *core.Scope) core.Node {
												_ = rev.Get()
												applyPalette(cx.Env().Dark())
												return kilnTimelineBar(l)
											}),
										},
									},
									core.View{
										Style: core.Style{Width: core.Pt(276), Height: core.Pt(508), FlexShrink: core.Shrink(0)},
										Children: []core.Node{
											core.Dynamic(func(cx *core.Scope) core.Node {
												_ = rev.Get()
												applyPalette(cx.Env().Dark())
												return kilnInspectorColumn(l)
											}),
										},
									},
								},
							},
							// Outputs grid (only relevant when a 3D scene is active)
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = rev.Get()
								applyPalette(cx.Env().Dark())
								return kilnOutputsSection(l)
							}),
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						_ = rev.Get()
						applyPalette(cx.Env().Dark())
						return kilnExampleGallery(l)
					})
				},
			},
		},
	}
}

func kilnView(l *Launcher) core.Node {
	ks := l.Kiln()
	pageKids := []core.Node{kilnTopChrome(l, false, nil)}
	if !ks.HasScene && !l.IsSeeded() {
		pageKids = append(pageKids, kilnExampleGallery(l))
	} else {
		pageKids = append(pageKids, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignStretch, Height: core.Pt(508), Gap: 12},
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(236), Height: core.Pt(508), FlexShrink: core.Shrink(0)}, Children: []core.Node{kilnOutlinerCard(l)}},
				core.View{
					Style: core.Style{
						FlexGrow:     1,
						MinWidth:     core.Pt(0),
						Height:       core.Pt(508),
						Background:   colSurface,
						BorderWidth:  1,
						BorderColor:  colCardBorder,
						CornerRadius: 8,
						Overflow:     core.Hidden,
					},
					Children: []core.Node{
						kilnViewportToolbar(l),
						kilnSeededViewportStage(l),
						kilnTimelineBar(l),
					},
				},
				core.View{Style: core.Style{Width: core.Pt(276), Height: core.Pt(508), FlexShrink: core.Shrink(0)}, Children: []core.Node{kilnInspectorColumn(l)}},
			},
		}, kilnOutputsSection(l))
	}
	return core.View{
		TestID:   "view-kiln",
		Style:    core.Style{Position: core.Relative, Gap: 14},
		Children: pageKids,
	}
}

func kilnOutlinerCard(l *Launcher) core.Node {
	ks := l.Kiln()

	nodeDot := func(n KilnNode) core.Color {
		switch n.Kind {
		case "camera":
			return colAccentText
		case "light":
			return colWarn
		case "layer":
			return colIdleDot
		case "csg", "mesh", "object":
			return colLive
		}
		switch n.Group {
		case "cam":
			return colAccentText
		case "sun":
			return colWarn
		case "ground":
			return core.RGB(0x93A37A)
		case "bike":
			return core.RGB(0xC8323C)
		case "pelican":
			return core.RGB(0xF4F1EA)
		default:
			return colIdleDot
		}
	}

	// Left: Outliner tree
	treeNodes := make([]core.Node, 0, len(ks.Nodes))
	for _, n := range ks.Nodes {
		node := n
		sel := node.ID == ks.SelectedNode.ID
		bg := colClear
		fg := colBody
		fontFamily := ""
		weight := core.FontWeight(400)
		if node.Depth == 0 {
			fg = colText
			fontFamily = monoFont
			weight = 500
		} else if node.Kind == "layer" {
			fg = colSecondary
			weight = 500
		}
		if sel {
			bg = colTabActive
			fg = colActiveText
			weight = 500
		}
		treeNodes = append(treeNodes, core.View{
			TestID: "kiln-node-" + node.ID,
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Height:       core.Pt(28),
				Padding:      core.Edges{Left: core.Points(10 + node.Depth*12), Right: 10},
				Gap:          7,
				CornerRadius: 5,
				Background:   bg,
				Cursor:       core.CursorPointer,
				Transition:   trFast,
				Hover:        &core.Style{Background: colNavHover},
				Active:       rowPressStyle(),
			},
			OnPress: func(core.PressEvent) { l.SelectKilnNode(node.ID) },
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: nodeDot(node), FlexShrink: core.Shrink(0)},
				},
				core.Text{Content: node.Label, MaxLines: 1, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: fontFamily, FontSize: 12, FontWeight: weight, Color: fg, TextOverflow: core.EllipsizeTail}},
				core.Text{Content: node.Kind, Style: core.Style{FontSize: 10, Color: colMuted, FlexShrink: core.Shrink(0)}},
			},
		})
	}
	return core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			Height:       core.Pt(508),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Height:         core.Pt(40),
					Padding:        core.Symmetric(0, 12),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
					FlexShrink:     core.Shrink(0),
				},
				Children: []core.Node{
					core.Text{Content: l.tr("大纲", "Outliner"), Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText}},
					core.Text{Content: fmt.Sprintf("%d", len(ks.Nodes)), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
				},
			},
			ui.ScrollView{
				EdgeColor:    func() core.Color { return colSurface },
				Style:        core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				ContentStyle: core.Style{Padding: core.All(6), Gap: 2},
				Children:     treeNodes,
			},
		},
	}
}

func kilnViewportToolbar(l *Launcher) core.Node {
	ks := l.Kiln()
	shadingSpecs := [][2]string{
		{"lit", l.tr("渲染", "Lit")},
		{"clay", l.tr("白模", "Clay")},
		{"normal", l.tr("法线", "Normal")},
		{"wire", l.tr("线框", "Wire")},
	}
	shadingTabs := make([]core.Node, 0, len(shadingSpecs))
	for _, s := range shadingSpecs {
		mode, lbl := s[0], s[1]
		on := ks.Shading == mode
		if l.IsSeeded() {
			on = ks.Shading == mode && ks.IsolateKey == "" && !ks.Skeleton && ks.Camera == "scene"
		}
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
		}
		shadingTabs = append(shadingTabs, studioBtn("kiln-shade-"+mode, lbl, nil, bg, fg, colClear, 24, 9, 12, 500, func() {
			l.SetKilnShading(mode)
		}))
	}

	camSpecs := [][2]string{
		{"scene", l.tr("场景相机", "Scene")},
		{"orbit", l.tr("环绕", "Orbit")},
	}
	camTabs := make([]core.Node, 0, len(camSpecs))
	for _, c := range camSpecs {
		mode, lbl := c[0], c[1]
		on := ks.Camera == mode
		if l.IsSeeded() {
			on = ks.Camera == mode && ks.IsolateKey == "" && !ks.Skeleton
		}
		bg, fg := colClear, colSecondary
		if on {
			bg, fg = colTabActive, colActiveText
		}
		camTabs = append(camTabs, studioBtn("kiln-cam-"+mode, lbl, nil, bg, fg, colClear, 24, 9, 12, 500, func() {
			l.SetKilnCamera(mode)
		}))
	}

	skelBg, skelFg, skelRim := colClear, colSecondary, colFieldRim
	if ks.Skeleton {
		skelBg = core.RGBA(0x2563EB, 0.16)
		skelFg = colActiveText
		skelRim = core.RGBA(0x2563EB, 0.55)
	}
	gridLabel := l.tr("网格", "Grid")
	if l.IsSeeded() {
		gridLabel = l.tr("骨骼 + 网格", "Skeleton + Grid")
	}

	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Height:         core.Pt(40),
			Padding:        core.Symmetric(0, 10),
			Gap:            8,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    colCardBorder,
			FlexShrink:     core.Shrink(0),
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(2), Background: colBg, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
				Children: shadingTabs,
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, Gap: 2, Padding: core.All(2), Background: colBg, BorderWidth: 1, BorderColor: colCardBorder, CornerRadius: 6},
						Children: camTabs,
					},
					studioBtn("kiln-toggle-skel", gridLabel, nil, skelBg, skelFg, skelRim, 28, 10, 12, 500, func() {
						l.ToggleKilnSkeleton()
					}),
				},
			},
		},
	}
}

func kilnSeededViewportStage(l *Launcher) core.Node {
	ks := l.Kiln()
	viewportCanvas := kilnViewportCanvas(ks)
	if !l.IsSeeded() {
		viewportCanvas = kilnRealSceneCanvas(ks)
	}
	viewportOverlays := []core.Node{
		viewportCanvas,
		core.View{
			Style: core.Style{
				Position:     core.Absolute,
				Top:          core.Pt(10),
				Left:         core.Pt(10),
				Padding:      core.Symmetric(3, 8),
				CornerRadius: 4,
				Background:   core.RGBA(0x0B0D12, 0.80),
			},
			Children: []core.Node{
				core.Text{TestID: "kiln-overlay-badge", Content: ks.OverlayText, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colWhite}},
			},
		},
	}
	if ks.IsolateKey != "" {
		viewportOverlays = append(viewportOverlays, core.View{
			Style: core.Style{Position: core.Absolute, Top: core.Pt(10), Right: core.Pt(10)},
			Children: []core.Node{
				secondaryBtn("kiln-exit-isolate", l.tr("退出隔离", "Exit Isolate"), nil, 28, func() {
					l.ExitKilnIsolate()
				}),
			},
		})
	}
	if ks.Camera == "orbit" && ks.IsolateKey == "" {
		viewportOverlays = append(viewportOverlays, core.View{
			Style: core.Style{
				Position:     core.Absolute,
				Bottom:       core.Pt(12),
				Left:         core.Pt(12),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          8,
				Padding:      core.Symmetric(4, 10),
				CornerRadius: 6,
				Background:   core.RGBA(0x0B0D12, 0.84),
			},
			Children: []core.Node{
				secondaryBtn("kiln-orbit-left", "−30°", nil, 24, func() { l.StepKilnOrbit(-30) }),
				core.Text{Content: fmt.Sprintf("%s %d°", l.tr("环绕视角", "Orbit"), ks.Azimuth), Style: core.Style{FontSize: 12, Color: colWhite}},
				secondaryBtn("kiln-orbit-right", "+30°", nil, 24, func() { l.StepKilnOrbit(30) }),
			},
		})
	}
	return core.View{
		Style:    core.Style{Position: core.Relative, Width: core.Pct(100)},
		Children: viewportOverlays,
	}
}

func kilnTimelineBar(l *Launcher) core.Node {
	ks := l.Kiln()
	frameText := fmt.Sprintf("%d / 24 · %.2f s", ks.Frame, float64(ks.Frame-1)/12.0)
	if ks.TimelineOff {
		frameText = l.tr("静帧 · 第 7 帧", "Still · Frame 7")
	}
	playIcon := lucide.Play
	if ks.Playing {
		playIcon = lucide.Pause
	}
	return core.View{
		Style: core.Style{
			Direction:   core.Row,
			AlignItems:  core.AlignCenter,
			Height:      core.Pt(44),
			Padding:     core.Symmetric(0, 10),
			Gap:         10,
			Borders:     core.Edges{Top: 1},
			BorderColor: colCardBorder,
			FlexShrink:  core.Shrink(0),
		},
		Children: []core.Node{
			ui.Button{
				TestID:   "kiln-play-btn",
				Icon:     playIcon,
				Label:    l.tr("播放", "Play"),
				Variant:  ui.ButtonGhost,
				Color:    func() core.Color { return colBtn },
				Tint:     func() core.Color { return colText },
				Side:     30,
				IconSize: 14,
				Disabled: func() bool { return ks.TimelineOff },
				Style:    core.Style{CornerRadius: 6, BorderWidth: 1, BorderColor: colFieldRim},
				OnPress:  func() { l.ToggleKilnPlay() },
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					ui.Slider{
						TestID:   "kiln-frame-slider",
						Min:      1,
						Max:      24,
						Step:     1,
						Value:    func() float64 { return float64(ks.Frame) },
						Disabled: func() bool { return ks.TimelineOff },
						OnChange: func(v float64) { l.SetKilnFrame(int(v)) },
					},
				},
			},
			core.Text{
				TestID:  "kiln-frame-label",
				Content: frameText,
				Style:   core.Style{Width: core.Pt(128), FontFamily: monoFont, FontSize: 12, Color: colSecondary, TextAlign: core.TextAlignRight},
			},
		},
	}
}

func kilnInspectorColumn(l *Launcher) core.Node {
	ks := l.Kiln()
	selTitle := ks.SelectedNode.Label
	if selTitle == "" || ks.SelectedNode.ID == "scene" {
		selTitle = l.tr("场景属性", "Scene")
	}
	propRows := make([]core.Node, 0, len(ks.SelectedNode.Props))
	for _, kv := range ks.SelectedNode.Props {
		propRows = append(propRows, core.View{
			Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignBaseline, Gap: 10},
			Children: []core.Node{
				core.Text{Content: kv[0], Style: core.Style{FontSize: 12, Color: colMuted, FlexShrink: core.Shrink(0)}},
				core.Text{Content: kv[1], MaxLines: 1, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
			},
		})
	}

	var checkSection core.Node
	if !l.IsSeeded() {
		if len(ks.CheckIssues) == 0 {
			checkSection = core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7},
				Children: []core.Node{
					statusDot(colLive, 7),
					core.Text{
						TestID:  "kiln-check-passed",
						Content: l.tr("结构检查通过 · 0 个问题", "Structure check passed · 0 issues"),
						Style:   core.Style{FontSize: 12, FontWeight: 500, Color: colLive},
					},
				},
			}
		} else {
			issueKids := make([]core.Node, 0, len(ks.CheckIssues)+1)
			issueKids = append(issueKids, core.Text{
				Content: fmt.Sprintf(l.tr("结构检查 · %d 条提示", "Check · %d issues"), len(ks.CheckIssues)),
				Style:   core.Style{FontSize: 12, FontWeight: 600, Color: colWarn},
			})
			for _, iss := range ks.CheckIssues {
				issueKids = append(issueKids, core.Text{
					Content: "• " + iss,
					Style:   core.Style{FontFamily: monoFont, FontSize: 11, LineHeight: 17, Color: colWarn},
				})
			}
			checkSection = core.View{Style: core.Style{Gap: 5}, Children: issueKids}
		}
	} else if !ks.CheckFixed {
		checkSection = core.View{
			Style: core.Style{Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						badgePill("info", core.RGBA(0x2563EB, 0.18), colAccentText, true),
						core.Text{Content: "coarse-shadow", Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText}},
					},
				},
				core.Text{
					Content: l.tr("阴影贴图一个像素约 1.27 cm，比后轮辐条 spoke_rear_a（1.2 cm）的四分之一还大，影子会发块或丢失。", "Shadow map texel is ~1.27 cm, larger than a quarter of spoke_rear_a (1.2 cm), causing blocky shadows."),
					Style:   core.Style{FontSize: 12, LineHeight: 18, Color: colBody},
				},
				secondaryBtn("kiln-fix-shadow", l.tr("用 -shadow-res 4096 重新渲染", "Re-render with -shadow-res 4096"), nil, 28, func() {
					l.FixKilnShadowIssue()
				}),
			},
		}
	} else {
		checkSection = core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7},
			Children: []core.Node{
				statusDot(colLive, 7),
				core.Text{
					TestID:  "kiln-check-passed",
					Content: l.tr("已改用 4096 阴影贴图，检查通过", "Re-rendered with 4096 shadow map; passed"),
					Style:   core.Style{FontSize: 12, FontWeight: 500, Color: colLive},
				},
			},
		}
	}

	// Materials swatch grid + selected material properties
	swatches := make([]core.Node, 0, len(ks.Materials))
	for _, m := range ks.Materials {
		mat := m
		rim := colClear
		if mat.ID == ks.SelectedMat.ID {
			rim = colAccent
		}
		swatches = append(swatches, core.View{
			TestID: "kiln-mat-" + mat.ID,
			Style: core.Style{
				Width:        core.Pt(34),
				Height:       core.Pt(34),
				CornerRadius: 6,
				BorderWidth:  2,
				BorderColor:  rim,
				Overflow:     core.Hidden,
				Cursor:       core.CursorPointer,
				Transform:    core.Transform{Scale: 1},
				Transition:   trFast,
				Hover:        &core.Style{BorderColor: colHoverCardRim, Transform: core.Transform{Scale: 1.08}},
				Active:       &core.Style{Transform: core.Transform{Scale: 0.94}},
			},
			OnPress: func(core.PressEvent) { l.SelectKilnMaterial(mat.ID) },
			Children: []core.Node{
				materialSphereCanvas(mat.ColorHex, mat.Metallic, 30),
			},
		})
	}

	return core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			Height:       core.Pt(508),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			// Flush 40pt Inspector Header matching Outliner & Viewport Toolbar
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Height:         core.Pt(40),
					Padding:        core.Symmetric(0, 14),
					Gap:            8,
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    colCardBorder,
					FlexShrink:     core.Shrink(0),
				},
				Children: []core.Node{
					core.Text{TestID: "kiln-inspector-title", Content: selTitle, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
					core.Text{Content: ks.SelectedNode.Kind, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted, FlexShrink: core.Shrink(0)}},
				},
			},
			ui.ScrollView{
				EdgeColor: func() core.Color { return colSurface },
				Style:     core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					// Section 1: Selected Node Properties
					core.View{
						Style: core.Style{
							Padding:     core.Symmetric(12, 14),
							Gap:         6,
							Borders:     core.Edges{Bottom: 1},
							BorderColor: colCardBorder,
						},
						Children: propRows,
					},
					// Section 2: Compact Structure Check Strip
					core.View{
						Style: core.Style{
							Padding:     core.Symmetric(10, 14),
							Borders:     core.Edges{Bottom: 1},
							BorderColor: colCardBorder,
						},
						Children: []core.Node{checkSection},
					},
					// Section 3: PBR Materials Inspector
					core.View{
						Style: core.Style{Padding: core.Symmetric(12, 14), Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignBaseline},
								Children: []core.Node{
									core.Text{Content: l.tr("材质", "Materials"), Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText}},
									core.Text{Content: fmt.Sprintf("%d", len(ks.Materials)), Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
								},
							},
							core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 5}, Children: swatches},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Edges{Top: 2}},
								Children: []core.Node{
									materialSphereCanvas(ks.SelectedMat.ColorHex, ks.SelectedMat.Metallic, 52),
									core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 5},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.Text{Content: l.tr("名称", "Name"), Style: core.Style{FontSize: 12, Color: colMuted, FlexShrink: core.Shrink(0)}},
													core.Text{TestID: "kiln-mat-name", Content: ks.SelectedMat.Name, MaxLines: 1, Style: core.Style{FontSize: 12, Color: colText, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													core.Text{Content: l.tr("基础色", "Color"), Style: core.Style{FontSize: 12, Color: colMuted}},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
														Children: []core.Node{
															core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2, Background: core.RGB(ks.SelectedMat.ColorHex)}},
															core.Text{Content: ks.SelectedMat.BaseColor, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText}},
														},
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.Text{Content: l.tr("粗糙度", "Roughness"), Style: core.Style{FontSize: 12, Color: colMuted}},
													core.Text{Content: ks.SelectedMat.Roughness, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText}},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.Text{Content: l.tr("金属度", "Metallic"), Style: core.Style{FontSize: 12, Color: colMuted}},
													core.Text{Content: ks.SelectedMat.Metallic, Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colText}},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func kilnOutputsSection(l *Launcher) core.Node {
	ks := l.Kiln()
	// Bottom: 6 Kiln output pipeline cards
	hasKilnCLI := l.IsSeeded() || ks.KilnCLIPath != ""
	outCards := make([]core.Node, 0, len(ks.Outputs))
	for _, o := range ks.Outputs {
		out := o
		builtinFallback := out.ID == "bake" || out.ID == "export"
		needsKiln := !hasKilnCLI && !builtinFallback
		outputDesc := func(id string) string {
			switch id {
			case "frames":
				return l.tr("24 帧 · 640×360 动画 GIF", "24 frames · 640×360 animated GIF")
			case "views":
				return l.tr("6 角度正交 / 透视总览图", "6-angle turnaround sheet")
			case "turntable":
				return l.tr("360° 12 帧环绕 GIF", "360° 12-frame orbit GIF")
			case "sprite":
				return l.tr("8 方向 · 128×128 透明图集", "8 directions · 128×128 sprite atlas")
			case "bake":
				return l.tr("静态全局光照贴图", "Static global illumination lightmaps")
			case "export":
				return l.tr("导出标准 .glb 3D 模型", "Export standard .glb 3D model")
			default:
				return out.Command
			}
		}
		var statusBadge core.Node
		btnTxt := l.tr("运行", "Run")
		btnBg := colAccent
		btnFg := colWhite
		btnRim := colBtnRim
		subtitle := outputDesc(out.ID)
		subtitleFont := ""
		subtitleCol := colSecondary
		if needsKiln {
			statusBadge = badgePill(l.tr("需安装 kiln", "Needs kiln"), core.RGBA(0xFFC14D, 0.14), colWarn, false)
			btnTxt = l.tr("安装 kiln", "Install")
			btnBg = colBtn
			btnFg = colBody
			btnRim = colFieldRim
		} else if out.Running {
			runBadge := l.tr("运行中", "Running")
			if out.Stage != "" {
				runBadge += " · " + out.Stage
			}
			statusBadge = badgePill(runBadge, core.RGBA(0x2563EB, 0.16), colAccentText, true)
			subtitleCol = colAccentText
			btnTxt = l.tr("运行中...", "Running...")
			btnBg = colBtn
			btnFg = colMuted
			btnRim = colFieldRim
		} else if out.Done {
			statusBadge = badgePill(l.tr("已完成", "Done"), core.RGBA(0x3DDC84, 0.16), colLive, true)
			subtitle = out.DoneNote
			subtitleFont = monoFont
			subtitleCol = colLive
			btnTxt = l.tr("重跑", "Re-run")
			btnBg = colBtn
			btnFg = colText
		}
		titleRowKids := []core.Node{
			core.Text{Content: out.Label, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: 600, Color: colText, TextOverflow: core.EllipsizeTail}},
		}
		if statusBadge != nil {
			titleRowKids = append(titleRowKids, statusBadge)
		}
		actionBtns := make([]core.Node, 0, 2)
		if out.Done && !needsKiln {
			actionBtns = append(actionBtns, studioBtn("kiln-out-open-"+out.ID, l.tr("打开", "Open"), lucide.ExternalLink, colAccent, colWhite, colClear, 28, 10, 12, 500, func() {
				l.OpenKilnOutput(out.ID)
			}))
		}
		actionBtns = append(actionBtns, studioBtn("kiln-out-run-"+out.ID, btnTxt, nil, btnBg, btnFg, btnRim, 28, 12, 12, 500, func() {
			if out.Running {
				return
			}
			if needsKiln {
				l.InstallKilnCLI()
				return
			}
			l.RunKilnOutput(out.ID)
		}))

		cardKids := []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            10,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 4},
						Children: []core.Node{
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: titleRowKids,
							},
							core.Text{Content: subtitle, MaxLines: 1, Style: core.Style{FontFamily: subtitleFont, FontSize: 12, Color: subtitleCol, TextOverflow: core.EllipsizeTail}},
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(0)},
						Children: actionBtns,
					},
				},
			},
		}
		if out.Running {
			pct := float32(out.Progress)
			if pct < 6 {
				pct = 6
			}
			if pct > 100 {
				pct = 100
			}
			cardKids = append(cardKids, core.View{
				Style: core.Style{
					Width:        core.Pct(100),
					Height:       core.Pt(3),
					CornerRadius: 2,
					Background:   colField,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pct(pct),
							Height:       core.Pt(3),
							CornerRadius: 2,
							Background:   colAccent,
						},
					},
				},
			})
		} else if out.Done && len(out.PreviewData) > 0 {
			cardKids = append(cardKids, core.View{
				TestID: "kiln-out-preview-" + out.ID,
				Style: core.Style{
					Width:        core.Pct(100),
					Height:       core.Pt(118),
					CornerRadius: 6,
					Background:   core.RGB(0x0B0F18),
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					Overflow:     core.Hidden,
					Cursor:       core.CursorPointer,
				},
				OnPress: func(core.PressEvent) {
					l.OpenKilnOutput(out.ID)
				},
				Children: []core.Node{
					core.Image{
						Source:     core.ImageSource{Data: out.PreviewData},
						ResizeMode: core.Contain,
						Style:      core.Style{Width: core.Pct(100), Height: core.Pt(118)},
					},
				},
			})
		}

		outCards = append(outCards, core.View{
			TestID: "kiln-out-" + out.ID,
			Style: core.Style{
				MinWidth:     core.Pt(0),
				Padding:      core.Symmetric(12, 14),
				Gap:          10,
				Background:   colSurface,
				BorderWidth:  1,
				BorderColor:  colCardBorder,
				CornerRadius: 8,
				Transform:    core.Transform{TranslateY: 0},
				Transition:   trCard,
				Hover:        cardHoverStyle(1),
			},
			Children: cardKids,
		})
	}

	return core.View{
		Style: core.Style{Gap: 10},
		Children: []core.Node{
			core.Text{Content: l.tr("输出", "Outputs"), Style: core.Style{FontSize: 15, FontWeight: 600, Color: colText}},
			core.View{Style: core.Style{Display: core.DisplayGrid, Width: core.Pct(100), GridTemplateColumns: "repeat(3, 1fr)", Gap: 12}, Children: outCards},
		},
	}
}

func kilnTopChrome(l *Launcher, showPathLoader bool, togglePathLoader func()) core.Node {
	ks := l.Kiln()
	// Optional kiln init dropdown menu
	initSpecs := [][3]string{
		{"character", l.tr("角色", "Character"), l.tr("带材质和循环动画的角色模板", "Character with materials and loop animation")},
		{"prop", l.tr("道具", "Prop"), l.tr("可直接渲染的单个物件", "Single render-ready asset")},
		{"scene", l.tr("场景", "Scene"), l.tr("带地面、灯光和相机的场景", "Scene with ground, lights, and camera")},
		{"sculpt", l.tr("雕刻", "Sculpt"), l.tr("用 SDF / metaball 的 *.sculpt.yaml 生成有机网格", "Organic SDF/metaball mesh from *.sculpt.yaml")},
	}
	initMenuItems := make([]core.Node, 0, len(initSpecs))
	for _, it := range initSpecs {
		kind, name, desc := it[0], it[1], it[2]
		initMenuItems = append(initMenuItems, core.View{
			TestID: "kiln-init-" + kind,
			Style: core.Style{
				Padding:      core.Symmetric(8, 10),
				CornerRadius: 6,
				Gap:          2,
				Cursor:       core.CursorPointer,
				Transition:   trFast,
				Hover:        &core.Style{Background: colNavHover},
				Active:       rowPressStyle(),
			},
			OnPress: func(core.PressEvent) { l.RunKilnInit(kind) },
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 6},
					Children: []core.Node{
						core.Text{Content: name, Style: core.Style{FontSize: 13, Color: colText}},
						core.Text{Content: kind, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted}},
					},
				},
				core.Text{Content: desc, Style: core.Style{FontSize: 12, Color: colSecondary}},
			},
		})
	}

	// Real-mode compact scene switcher strip (active workspace) or local file bar (gallery).
	kilnExamples := l.KilnExamples()
	var realSceneBar core.Node
	if !l.IsSeeded() {
		localScenes := l.KilnLocalScenes()
		quickChips := make([]core.Node, 0, len(localScenes))
		for i, sp := range localScenes {
			scenePath := sp
			active := ks.ScenePath == scenePath && ks.ExampleID == ""
			bg, fg, rim := colField, colBody, colFieldRim
			if active {
				bg, fg, rim = core.RGBA(0x2563EB, 0.16), colActiveText, colAccent
			}
			quickChips = append(quickChips, studioBtn(fmt.Sprintf("kiln-quick-scene-%d", i), filepath.Base(scenePath), nil, bg, fg, rim, 26, 10, 12, 500, func() {
				l.OpenKilnSceneAsync(scenePath)
			}))
		}

		pathLoaderRow := core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						textInputField("kiln-scene-input", func() string { return l.KilnSceneInput() }, l.tr("输入本地 .scene.yaml 路径，例如 examples/lantern3d/assets/shrine.scene.yaml", "Enter a local .scene.yaml path…"), true, func(v string) {
							l.SetKilnSceneInput(v)
						}),
					},
				},
				primaryBtn("kiln-load-scene-btn", l.tr("打开场景", "Open Scene"), nil, 34, func() {
					l.OpenKilnSceneAsync(l.KilnSceneInput())
				}),
			},
		}

		if ks.HasScene || ks.Loading {
			exOpts := make([]ui.Option[string], 0, len(kilnExamples))
			for _, ex := range kilnExamples {
				exOpts = append(exOpts, ui.Option[string]{
					Value: ex.ID,
					Label: l.tr(ex.NameZH, ex.NameEN),
				})
			}
			activeExID := ks.ExampleID
			if activeExID == "" && len(kilnExamples) > 0 {
				activeExID = kilnExamples[0].ID
			}
			switcherKids := []core.Node{
				studioBtn("kiln-back-gallery-btn", l.tr("示例画廊", "Gallery"), lucide.ArrowLeft, colField, colBody, colFieldRim, 28, 10, 12, 500, func() {
					l.CloseKilnScene()
				}),
				core.View{Style: core.Style{Width: core.Pt(1), Height: core.Pt(16), Background: colBorder, Margin: core.Symmetric(0, 4)}},
				core.Text{Content: l.tr("示例场景", "Example"), Style: core.Style{FontSize: 12, Color: colMuted, FlexShrink: core.Shrink(0)}},
				ui.Select[string]{
					TestID:  "kiln-example-select",
					Value:   func() string { return activeExID },
					Options: exOpts,
					OnChange: func(id string) {
						if id != "" {
							l.OpenKilnExampleAsync(id)
						}
					},
					Style: core.Style{
						Width:        core.Pt(196),
						Height:       core.Pt(28),
						Background:   colField,
						BorderWidth:  1,
						BorderColor:  colFieldRim,
						CornerRadius: 6,
						Color:        colText,
						FontSize:     12,
						FlexShrink:   core.Shrink(0),
					},
				},
			}
			if ks.ExampleID != "" {
				if ex, ok := findKilnExample(ks.ExampleID); ok {
					switcherKids = append(switcherKids, badgePill(l.tr(ex.TagZH, ex.TagEN), colField, colSecondary, false))
				}
			}
			barKids := []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 10},
					Children: []core.Node{
						core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: switcherKids,
						},
						func() core.Node {
							bg, fg, rim := colField, colSecondary, colFieldRim
							if showPathLoader {
								bg, fg, rim = colTabActive, colActiveText, colAccent
							}
							return studioBtn("kiln-toggle-local-btn", l.tr("打开本地文件", "Open Local"), lucide.FolderOpen, bg, fg, rim, 28, 10, 12, 500, func() {
								if togglePathLoader != nil {
									togglePathLoader()
								}
							})
						}(),
					},
				},
			}
			if showPathLoader {
				barKids = append(barKids, pathLoaderRow)
				if len(quickChips) > 0 {
					barKids = append(barKids, core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
						Children: append([]core.Node{
							core.Text{Content: l.tr("本地场景：", "Local:"), Style: core.Style{FontSize: 12, Color: colMuted}},
						}, quickChips...),
					})
				}
			}
			realSceneBar = core.View{
				TestID: "kiln-scene-loader",
				Style: core.Style{
					Padding:      core.Symmetric(8, 12),
					Gap:          10,
					Background:   colSurface,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 8,
				},
				Children: barKids,
			}
		} else {
			// Gallery view: only show compact local-scene loader (no duplicate example chip bar above gallery cards).
			barKids := []core.Node{pathLoaderRow}
			if len(quickChips) > 0 {
				barKids = append(barKids, core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
					Children: append([]core.Node{
						core.Text{Content: l.tr("检测到的本地场景：", "Detected scenes:"), Style: core.Style{FontSize: 12, Color: colMuted}},
					}, quickChips...),
				})
			}
			realSceneBar = core.View{
				TestID: "kiln-scene-loader",
				Style: core.Style{
					Padding:      core.Symmetric(10, 12),
					Gap:          8,
					Background:   colSurface,
					BorderWidth:  1,
					BorderColor:  colCardBorder,
					CornerRadius: 8,
				},
				Children: barKids,
			}
		}
	}

	// Real-mode Kiln CLI status banner (when kiln is not installed yet).
	var kilnStatusBanner core.Node
	if !l.IsSeeded() && ks.KilnCLIPath == "" {
		instLbl := l.tr("安装 Kiln CLI", "Install Kiln CLI")
		if ks.KilnInstalling {
			instLbl = l.tr("安装中...", "Installing...")
		}
		kilnStatusBanner = core.View{
			TestID: "kiln-cli-banner",
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(12, 16),
				Gap:            12,
				Background:     core.RGBA(0xFFC14D, 0.08),
				BorderWidth:    1,
				BorderColor:    core.RGBA(0xFFC14D, 0.35),
				CornerRadius:   8,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{
							Content: l.tr("未检测到 kiln CLI（内置新建场景、烘焙光照、glTF 导出已可直接运行）", "kiln CLI not detected (built-in scene init, lightmap bake, and glTF export work out of the box)"),
							Style:   core.Style{FontSize: 13, FontWeight: 500, Color: colWarn},
						},
						core.Text{
							Content: l.tr("安装 kiln 后即可直接运行动画 GIF、多视角、转台、8 方向精灵表与模型导入。", "Install kiln to enable animated GIF, multi-view sheets, turntables, 8-direction sprites, and model import."),
							Style:   core.Style{FontSize: 12, Color: colSecondary},
						},
					},
				},
				primaryBtn("kiln-install-btn", instLbl, nil, 32, func() {
					l.InstallKilnCLI()
				}),
			},
		}
	}

	headerTitleKids := []core.Node{
		core.Text{Content: l.tr("建模", "Modeling"), Style: core.Style{FontSize: 22, FontWeight: 600, Color: colText, FlexShrink: core.Shrink(0)}},
		core.Text{Content: "Kiln", Style: core.Style{FontSize: 13, Color: colMuted, FlexShrink: core.Shrink(0)}},
	}
	if !l.IsSeeded() && ks.KilnCLIPath != "" {
		headerTitleKids = append(headerTitleKids, badgePill(l.tr("kiln 已就绪", "kiln ready"), core.RGBA(0x3DDC84, 0.14), colLive, true))
	}
	if ks.ScenePath != "" && ks.ExampleID == "" {
		headerTitleKids = append(headerTitleKids, core.Text{Content: filepath.Base(ks.ScenePath), Style: core.Style{FontFamily: monoFont, FontSize: 12, Color: colSecondary, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}})
	}

	chromeKids := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
			Children: []core.Node{
				core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: headerTitleKids,
				},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 8, FlexShrink: core.Shrink(0)},
					Children: []core.Node{
						outlineBtn("kiln-import-btn", l.tr("导入 glb / obj / stl", "Import glb / obj / stl"), colBody, colFieldRim, 32, func() {
							l.ImportKilnAsset("")
						}),
						primaryBtn("kiln-new-asset-btn", l.tr("新建资产", "New Asset"), nil, 32, func() {
							l.ToggleKilnInitMenu()
						}),
					},
				},
			},
		},
		core.Show{
			When: func() bool { return ks.InitMenuOpen },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "kiln-init-menu",
					Style: core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(40),
						Right:        core.Pt(0),
						ZIndex:       15,
						Width:        core.Pt(280),
						Padding:      core.All(6),
						Background:   colField,
						BorderWidth:  1,
						BorderColor:  colBtnRim,
						CornerRadius: 8,
					},
					Children: initMenuItems,
				}
			},
		},
	}
	if kilnStatusBanner != nil {
		chromeKids = append(chromeKids, kilnStatusBanner)
	}
	if realSceneBar != nil {
		chromeKids = append(chromeKids, realSceneBar)
	}
	return core.View{
		Style:    core.Style{Position: core.Relative, Gap: 14},
		Children: chromeKids,
	}
}

func kilnExampleGallery(l *Launcher) core.Node {
	kilnExamples := l.KilnExamples()
	exampleCards := make([]core.Node, 0, len(kilnExamples))
	for _, ex := range kilnExamples {
		example := ex
		var previewNode core.Node
		if img, ok := kilnExampleImage(example.ID); ok {
			previewNode = core.Image{
				Source:     core.ImageSource{Data: img},
				ResizeMode: core.Cover,
				Style:      core.Style{Width: core.Pct(100), Height: core.Pt(176)},
			}
		} else {
			previewNode = core.View{
				Style: core.Style{Width: core.Pct(100), Height: core.Pt(176), Background: colSidebar},
			}
		}
		card := core.View{
			TestID: "kiln-example-card-" + example.ID,
			Style: core.Style{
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
				l.OpenKilnExampleAsync(example.ID)
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Position:    core.Relative,
						Width:       core.Pct(100),
						Height:      core.Pt(176),
						Background:  colSidebar,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: colCardBorder,
						Overflow:    core.Hidden,
					},
					Children: []core.Node{
						previewNode,
						core.View{
							Style: core.Style{
								Position:     core.Absolute,
								Bottom:       core.Pt(10),
								Left:         core.Pt(10),
								Padding:      core.Symmetric(3, 8),
								CornerRadius: 5,
								Background:   core.RGBA(0x0B0D12, 0.78),
							},
							Children: []core.Node{
								core.Text{
									Content: l.tr(example.TagZH, example.TagEN),
									Style:   core.Style{FontSize: 11, FontWeight: 500, Color: colWhite},
								},
							},
						},
					},
				},
				core.View{
					Style: core.Style{Padding: core.Symmetric(14, 16), Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 8},
							Children: []core.Node{
								core.Text{
									Content: l.tr(example.NameZH, example.NameEN),
									Style:   core.Style{FontSize: 15, FontWeight: 600, Color: colText},
								},
								core.Text{
									Content: example.FileName,
									Style:   core.Style{FontFamily: monoFont, FontSize: 11, Color: colMuted},
								},
							},
						},
						core.Text{
							Content:  l.tr(example.DescZH, example.DescEN),
							MaxLines: 2,
							Style:    core.Style{FontSize: 12, Color: colSecondary, LineHeight: 18, Height: core.Pt(36), TextOverflow: core.EllipsizeTail},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Top: 4}},
							Children: []core.Node{
								core.Text{
									Content: l.tr(example.MetaZH, example.MetaEN),
									Style:   core.Style{FontSize: 11, Color: colMuted},
								},
								primaryBtn("kiln-open-example-"+example.ID, l.tr("打开示例", "Open Example"), nil, 30, func() {
									l.OpenKilnExampleAsync(example.ID)
								}),
							},
						},
					},
				},
			},
		}
		exampleCards = append(exampleCards, card)
	}

	return core.View{
		TestID: "kiln-empty-state",
		Style:  core.Style{Gap: 12},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					core.Text{
						Content: l.tr("内置 3D 示例场景", "Built-in 3D Example Scenes"),
						Style:   core.Style{FontSize: 15, FontWeight: 600, Color: colText},
					},
					core.Text{
						Content: l.tr("所见即所得：点击任意示例即在实时 GPU 3D 视口中打开同一份 .scene.yaml 资产", "WYSIWYG: click any example to open the exact .scene.yaml live in the GPU 3D viewport"),
						Style:   core.Style{FontSize: 12, Color: colMuted},
					},
				},
			},
			core.View{
				TestID: "kiln-examples-gallery",
				Style: core.Style{
					Display:             core.DisplayGrid,
					Width:               core.Pct(100),
					GridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))",
					Gap:                 16,
				},
				Children: exampleCards,
			},
		},
	}
}
