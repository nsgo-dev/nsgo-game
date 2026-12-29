package editor

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Particles3DPanelView renders the 3D Particle VFX editor panel while a *.particles3d.yaml asset is open:
// an orbitable live 3D preview viewport with wireframe emitter shape gizmos and draggable handles,
// a deterministic playback scrubber, interactive curve/color-gradient and burst timeline editors,
// and structured undoable inspector sections for Emitter3DConfig.
func Particles3DPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	open := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.Particles3DOpen()
	})
	return core.Show{
		When: open.Get,
		Then: func(cx *core.Scope) core.Node { return particles3DPanel(cx, ed, rev) },
	}
}

func particles3DPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	if cx != nil {
		cx.Cleanup(func() {
			ed.CancelParticles3DInteractions()
		})
	}
	cfgRev := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.particles3DConfigRev
	})
	openGenMemo := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.particles3DOpenGen
	})
	playingMemo := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.Playing()
	})
	disabled := playingMemo.Get

	sectionSig := core.NewSignal(cx, "shape")
	if ed.particles3D != nil && ed.particles3D.activeSection != "" {
		sectionSig.Set(ed.particles3D.activeSection)
	}

	header := particles3DHeaderView(cx, ed, rev, cfgRev, disabled)
	leftCol := particles3DViewportColumnView(cx, ed, rev, cfgRev, disabled)

	sectionTab := func(key, labelKey string) core.Node {
		return core.View{
			TestID: "particles3d-tab-" + key,
			Role:   core.RoleButton,
			OnPress: func(core.PressEvent) {
				sectionSig.Set(key)
				if ed.particles3D != nil {
					ed.particles3D.activeSection = key
				}
			},
			StyleFunc: func() core.Style {
				curPal := ed.Palette(cx)
				active := sectionSig.Get() == key
				bg := curPal.Raised
				border := curPal.LineRaised
				if active {
					bg = curPal.Accent.Fill
					border = curPal.Accent.Edge
				}
				return core.Style{
					Height:         core.Pt(24),
					Padding:        core.Symmetric(0, 9),
					CornerRadius:   6,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     bg,
					BorderWidth:    1,
					BorderColor:    border,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T(labelKey),
					StyleFunc: func() core.Style {
						curPal := ed.Palette(cx)
						col := curPal.TextSecondary
						weight := core.FontWeightMedium
						if sectionSig.Get() == key {
							col = curPal.Accent.Fg
							weight = core.FontWeightSemibold
						}
						return core.Style{FontSize: 11, FontWeight: weight, Color: col}
					},
				},
			},
		}
	}

	tabBar := core.View{
		TestID: "particles3d-section-tabs",
		Style: core.Style{
			Direction:  core.Row,
			Wrap:       core.Wrap,
			AlignItems: core.AlignCenter,
			Gap:        4,
		},
		Children: []core.Node{
			sectionTab("shape", "particles3d.tab.shape"),
			sectionTab("motion", "particles3d.tab.motion"),
			sectionTab("forces", "particles3d.tab.forces"),
			sectionTab("curves", "particles3d.tab.curves"),
			sectionTab("bursts", "particles3d.tab.bursts"),
			sectionTab("render", "particles3d.tab.render"),
			sectionTab("subs", "particles3d.tab.subs"),
		},
	}

	// Keep the interactive curves and burst editors stably mounted in their own sections so rev ticks during drags never remount canvases.
	curvesTab := core.Show{
		When: func() bool { return sectionSig.Get() == "curves" },
		Then: func(cx *core.Scope) core.Node {
			return particles3DCurveEditorView(cx, ed, rev, cfgRev, openGenMemo, disabled)
		},
	}
	burstsTab := core.Show{
		When: func() bool { return sectionSig.Get() == "bursts" },
		Then: func(cx *core.Scope) core.Node {
			return particles3DBurstEditorView(cx, ed, rev, cfgRev, openGenMemo, disabled)
		},
	}

	// Structural key for non-canvas inspector sections: keyed on openGen + cfgRev (never 60 Hz step ticks) and changes only on structural changes or file swaps.
	structuralKey := core.NewMemo(cx, func() string {
		sec := sectionSig.Get()
		if sec == "curves" || sec == "bursts" {
			return ""
		}
		gen := openGenMemo.Get()
		_ = cfgRev.Get()
		cfg := ed.particles3DActiveTargetReadOnly()
		if cfg == nil {
			return ""
		}
		return fmt.Sprintf("gen=%d|sec=%s|path=%v|shape=%s|sim=%s|bb=%s|trail=%v|col=%d|att=%d|dp=%d|sub=%d",
			gen,
			sec,
			ed.particles3D.subPath,
			cfg.Shape.String(),
			cfg.Simulation,
			cfg.Billboard.String(),
			cfg.Trail != nil,
			len(cfg.Colliders),
			len(cfg.Attractors),
			len(cfg.DrawPasses),
			len(cfg.SubEmitters),
		)
	})

	inspectorTab := core.Dynamic(func(cx *core.Scope) core.Node {
		key := structuralKey.Get()
		if key == "" {
			return nil
		}
		sec := sectionSig.Get()
		switch sec {
		case "shape":
			return particles3DShapeSectionView(cx, ed, cfgRev, disabled)
		case "motion":
			return particles3DMotionSectionView(cx, ed, cfgRev, disabled)
		case "forces":
			return particles3DForcesSectionView(cx, ed, cfgRev, disabled)
		case "render":
			return particles3DRenderSectionView(cx, ed, cfgRev, disabled)
		case "subs":
			return particles3DSubEmittersSectionView(cx, ed, cfgRev, disabled)
		default:
			return nil
		}
	})

	rightCol := core.View{
		TestID: "particles3d-inspector-column",
		Style: core.Style{
			FlexGrow:  1,
			FlexBasis: core.Pt(0),
			Gap:       8,
			Overflow:  core.Hidden,
		},
		Children: []core.Node{
			tabBar,
			ui.ScrollView{
				TestID: "particles3d-fields-scroll",
				Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				ContentStyle: core.Style{
					Gap:     8,
					Padding: core.Edges{Right: 6, Bottom: 8},
				},
				Children: []core.Node{
					curvesTab,
					burstsTab,
					inspectorTab,
				},
			},
		},
	}

	panelBase := dockedStyle(cx, core.Style{
		Height:  core.Pt(404),
		Borders: core.Edges{Top: 1},
		Padding: core.Symmetric(8, 12),
		Gap:     8,
	})
	return core.View{
		TestID: "particles3d-panel",
		StyleFunc: func() core.Style {
			curPal := ed.Palette(cx)
			s := panelBase
			s.Background = curPal.Panel
			s.BorderColor = curPal.Line
			return s
		},
		Children: []core.Node{
			header,
			core.View{
				Style: core.Style{
					Direction: core.Row,
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					Gap:       12,
					Overflow:  core.Hidden,
				},
				Children: []core.Node{
					leftCol,
					rightCol,
				},
			},
		},
	}
}

func particles3DHeaderView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	return core.View{
		TestID: "particles3d-header",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            8,
			Wrap:           core.Wrap,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.Text{
						TestID: "particles3d-title",
						ContentFunc: func() string {
							_ = cfgRev.Get()
							title := ed.T("particles3d.title")
							if p := ed.Particles3DPath(); p != "" {
								title += " (" + filepath.Base(p) + ")"
							}
							if ed.Particles3DDirty() {
								title += "*"
							}
							if ed.particles3D != nil && len(ed.particles3D.subPath) > 0 {
								parts := make([]string, len(ed.particles3D.subPath))
								for i, idx := range ed.particles3D.subPath {
									parts[i] = ed.T("particles.subTitlePart", l10n.Param("index", idx+1))
								}
								title += " > " + strings.Join(parts, " > ")
							}
							return title
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: 700, Color: ed.Palette(cx).TextPrimary}
						},
					},
					core.Show{
						When: func() bool {
							_ = cfgRev.Get()
							return ed.particles3D != nil && len(ed.particles3D.subPath) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return p3dButton(cx, ed, "particles3d-target-root", func() string {
								return ed.T("particles.backToRoot")
							}, false, disabled, func() {
								ed.report(ed.SetParticles3DTargetPath(nil))
							})
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					p3dButton(cx, ed, "particles3d-play", func() string {
						_ = rev.Get()
						if ed.Particles3DPlaying() {
							return ed.T("particles.pause")
						}
						return ed.T("particles.play")
					}, true, nil, func() {
						if ed.Particles3DPlaying() {
							ed.PauseParticles3D()
							return
						}
						ed.report(ed.PlayParticles3D())
					}),
					p3dButton(cx, ed, "particles3d-step", func() string {
						return ed.T("particles.step")
					}, false, nil, func() {
						rate := ed.PlayRate
						if rate <= 0 {
							rate = 60
						}
						ed.StepParticles3D(time.Second / time.Duration(rate))
					}),
					p3dButton(cx, ed, "particles3d-restart", func() string {
						return ed.T("particles.restart")
					}, false, nil, func() {
						ed.RestartParticles3D()
					}),
					ui.ToggleButton{
						TestID: "particles3d-loop",
						Text:   ed.T("particles3d.loop"),
						On: func() bool {
							_ = rev.Get()
							return ed.Particles3DLoop()
						},
						OnChange: func(on bool) { ed.SetParticles3DLoop(on) },
					},
					p3dButton(cx, ed, "particles3d-burst-now", func() string {
						return ed.T("particles.burst")
					}, false, nil, func() {
						ed.BurstParticles3DPreview(16)
					}),
					core.Text{
						TestID: "particles3d-stats",
						ContentFunc: func() string {
							_ = rev.Get()
							count := 0
							var seed uint64
							if em := ed.Particles3DPreview(); em != nil {
								count = em.TotalCount()
							}
							if ed.particles3D != nil {
								seed = ed.particles3D.cfg.Seed
							}
							return ed.T("particles3d.stats",
								l10n.Param("count", count),
								l10n.Param("elapsed", strconv.FormatFloat(ed.Particles3DElapsed().Seconds(), 'f', 2, 64)),
								l10n.Param("seed", strconv.FormatUint(seed, 10)),
							)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11, FontFamily: core.FontMonospace, Color: ed.Palette(cx).TextMuted}
						},
					},
					p3dButton(cx, ed, "particles3d-save", func() string {
						return ed.T("particles3d.save")
					}, false, disabled, func() {
						ed.report(ed.SaveParticles3D())
					}),
					p3dButton(cx, ed, "particles3d-close", func() string {
						return ed.T("particles.close")
					}, false, disabled, func() {
						ed.report(ed.CloseParticles3D())
					}),
				},
			},
		},
	}
}

// ---- Live 3D Orbit Preview Viewport, Wireframe Gizmos, Handles, & Scrubber ----

func particles3DViewportColumnView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	localRev := core.NewSignal(cx, uint64(0))
	bump := func() { localRev.Set(localRev.GetUntracked() + 1) }

	viewport := core.View{
		TestID: "particles3d-viewport",
		StyleFunc: func() core.Style {
			curPal := ed.Palette(cx)
			return core.Style{
				Width:        core.Pt(340),
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				MinHeight:    core.Pt(140),
				Background:   curPal.Viewport,
				CornerRadius: 8,
				BorderWidth:  1,
				BorderColor:  curPal.LineRaised,
				Overflow:     core.Hidden,
			}
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if ev.Button != core.MouseButtonLeft || ed.particles3D == nil {
				return
			}
			mx, my := float32(ev.Position.X), float32(ev.Position.Y)
			if !disabled() && ed.Particles3DShowGizmos() {
				if h, ax, ay, scale := hitTestParticles3DShapeHandle(ed, mx, my); h != Particles3DHandleNone {
					if err := ed.beginParticles3DShapeHandleDragProjected(h, mx, my, ax, ay, scale); err == nil {
						bump()
						return
					}
				}
			}
			ed.BeginParticles3DOrbitDrag(mx, my)
			bump()
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if ed.particles3D == nil {
				return
			}
			if ev.PressedButton == core.MouseButtonNone {
				if ed.particles3D.shapeDrag.active {
					_ = ed.EndParticles3DShapeHandleDrag()
					bump()
				}
				if ed.particles3D.orbitDrag.active {
					ed.EndParticles3DOrbitDrag()
					bump()
				}
				return
			}
			mx, my := float32(ev.Position.X), float32(ev.Position.Y)
			if ed.particles3D.shapeDrag.active {
				_ = ed.UpdateParticles3DShapeHandleDrag(mx, my)
				bump()
				return
			}
			if ed.particles3D.orbitDrag.active {
				ed.UpdateParticles3DOrbitDrag(mx, my)
				bump()
			}
		},
		OnMouseUp: func(ev core.MouseButtonEvent) {
			if ev.Button != core.MouseButtonLeft || ed.particles3D == nil {
				return
			}
			if ed.particles3D.shapeDrag.active {
				_ = ed.EndParticles3DShapeHandleDrag()
				bump()
			}
			if ed.particles3D.orbitDrag.active {
				ed.EndParticles3DOrbitDrag()
				bump()
			}
		},
		OnWheel: func(ev core.WheelEvent) bool {
			if ed.particles3D == nil {
				return true
			}
			dy := float64(ev.Delta.Y)
			if math.IsNaN(dy) || math.IsInf(dy, 0) || dy == 0 {
				return true
			}
			factor := float32(math.Pow(1.08, clampFloat64(dy/40, -4, 4)))
			ed.ZoomParticles3DCamera(factor)
			bump()
			return true
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_ = rev.Get()
					_ = localRev.Get()
					return ed.particles3D != nil && (ed.particles3D.shapeDrag.active || ed.particles3D.orbitDrag.active)
				},
				Then: func(cx *core.Scope) core.Node {
					cx.OnKey("escape", func() {
						if ed.CancelParticles3DShapeHandleDrag() {
							bump()
							ed.notify()
						}
						ed.EndParticles3DOrbitDrag()
					})
					return core.View{PointerEvents: core.PointerEventsNone}
				},
			},
			core.Canvas{
				TestID: "particles3d-viewport-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = rev.Get()
					_ = localRev.Get()
					if ed.particles3D != nil {
						ed.particles3D.viewportSize = size
					}
					drawParticles3DViewport(d, size, ed.Palette(cx), ed)
				},
			},
		},
	}

	scrubber := particles3DScrubberView(cx, ed, rev)

	viewportBar := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			Wrap:       core.Wrap,
		},
		Children: []core.Node{
			ui.ToggleButton{
				TestID: "particles3d-toggle-grid",
				Text:   ed.T("particles3d.grid"),
				On: func() bool {
					_ = rev.Get()
					return ed.Particles3DShowGrid()
				},
				OnChange: func(on bool) { ed.SetParticles3DShowGrid(on) },
			},
			ui.ToggleButton{
				TestID: "particles3d-toggle-gizmos",
				Text:   ed.T("particles3d.gizmos"),
				On: func() bool {
					_ = rev.Get()
					return ed.Particles3DShowGizmos()
				},
				OnChange: func(on bool) { ed.SetParticles3DShowGizmos(on) },
			},
			p3dButton(cx, ed, "particles3d-reset-cam", func() string {
				return ed.T("particles3d.resetCam")
			}, false, nil, func() {
				ed.ResetParticles3DCamera()
			}),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-duration", ed.T("particles3d.duration"), 68,
				func() float64 { return ed.Particles3DDuration().Seconds() },
				func(v float64) { ed.report(ed.SetParticles3DDuration(durationOfSeconds(v))) },
			),
			p3dUint64FieldCompact(cx, ed, cfgRev, disabled, "particles3d-seed-quick", ed.T("particles.seed"), 68,
				func() uint64 {
					if c := ed.particles3DActiveTargetReadOnly(); c != nil {
						return c.Seed
					}
					return 0
				},
				func(v uint64) { ed.report(ed.SetParticles3DSeed(v)) },
			),
		},
	}

	diagBanner := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = cfgRev.Get()
		diags := ed.Particles3DDiagnostics()
		if len(diags) == 0 {
			return nil
		}
		items := make([]core.Node, 0, min(len(diags), 3))
		for i, dg := range diags {
			if i >= 3 {
				break
			}
			isErr := dg.Severity == GraphDiagError
			msg := dg.Message
			items = append(items, core.View{
				TestID: fmt.Sprintf("particles3d-diag-%d", i),
				StyleFunc: func() core.Style {
					curPal := ed.Palette(cx)
					bg := curPal.Warning.Fill
					edge := curPal.Warning.Edge
					if isErr {
						bg = curPal.Removed.Fill
						edge = curPal.Removed.Edge
					}
					return core.Style{
						Padding:      core.Symmetric(3, 6),
						CornerRadius: 4,
						Background:   bg,
						BorderWidth:  1,
						BorderColor:  edge,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: msg,
						StyleFunc: func() core.Style {
							curPal := ed.Palette(cx)
							col := curPal.Warning.Fg
							if isErr {
								col = curPal.Removed.Fg
							}
							return core.Style{FontSize: 10.5, Color: col}
						},
					},
				},
			})
		}
		return core.View{TestID: "particles3d-diagnostics", Style: core.Style{Gap: 3}, Children: items}
	})

	return core.View{
		TestID: "particles3d-preview-column",
		Style: core.Style{
			Width:      core.Pt(340),
			FlexShrink: core.NoShrink,
			Gap:        6,
		},
		Children: []core.Node{
			viewport,
			scrubber,
			viewportBar,
			diagBanner,
		},
	}
}

func particles3DScrubberView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	scrubRev := core.NewSignal(cx, uint64(0))
	bump := func() { scrubRev.Set(scrubRev.GetUntracked() + 1) }

	posToTime := func(px float32) time.Duration {
		w := float32(340)
		if ed.particles3D != nil && ed.particles3D.scrubSize.Width > 16 {
			w = float32(ed.particles3D.scrubSize.Width)
		}
		const pad = float32(10)
		span := max(w-2*pad, 1)
		u := clamp01f32((px - pad) / span)
		return time.Duration(float64(u) * float64(ed.Particles3DDuration()))
	}

	return core.View{
		TestID: "particles3d-scrubber",
		StyleFunc: func() core.Style {
			curPal := ed.Palette(cx)
			return core.Style{
				Width:        core.Pt(340),
				Height:       core.Pt(26),
				Background:   curPal.Raised,
				CornerRadius: 6,
				BorderWidth:  1,
				BorderColor:  curPal.LineRaised,
				Overflow:     core.Hidden,
			}
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if ev.Button != core.MouseButtonLeft || ed.particles3D == nil {
				return
			}
			ed.BeginParticles3DScrubDrag()
			ed.UpdateParticles3DScrubDrag(posToTime(float32(ev.Position.X)))
			bump()
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if ed.particles3D == nil || !ed.particles3D.scrubDrag.active {
				return
			}
			if ev.PressedButton == core.MouseButtonNone {
				ed.EndParticles3DScrubDrag()
				bump()
				return
			}
			ed.UpdateParticles3DScrubDrag(posToTime(float32(ev.Position.X)))
			bump()
		},
		OnMouseUp: func(ev core.MouseButtonEvent) {
			if ev.Button == core.MouseButtonLeft && ed.particles3D != nil && ed.particles3D.scrubDrag.active {
				ed.EndParticles3DScrubDrag()
				bump()
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_ = rev.Get()
					_ = scrubRev.Get()
					return ed.particles3D != nil && ed.particles3D.scrubDrag.active
				},
				Then: func(cx *core.Scope) core.Node {
					cx.OnKey("escape", func() {
						if ed.CancelParticles3DScrubDrag() {
							bump()
							ed.notify()
						}
					})
					return core.View{PointerEvents: core.PointerEventsNone}
				},
			},
			core.Canvas{
				TestID: "particles3d-scrubber-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = rev.Get()
					_ = scrubRev.Get()
					if ed.particles3D != nil {
						ed.particles3D.scrubSize = size
					}
					drawParticles3DScrubber(d, size, ed.Palette(cx), ed)
				},
			},
		},
	}
}

func drawParticles3DScrubber(d *core.Drawing, size core.Size, pal theme.Palette, ed *Editor) {
	if d == nil || ed == nil || ed.particles3D == nil {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if w <= 16 || h <= 4 {
		return
	}
	const pad = float32(10)
	inner := w - 2*pad
	dur := ed.Particles3DDuration()
	if dur <= 0 {
		dur = defaultParticles3DDuration
	}
	d.Save()
	// Track rail.
	railY := h * 0.55
	d.SetStrokeColor(pal.LineRaised).SetLineWidth(2)
	d.BeginPath().MoveTo(pad, railY).LineTo(w-pad, railY).Stroke()

	// Time ruler ticks.
	d.SetStrokeColor(ui.Alpha(pal.TextFaint, 0.35)).SetLineWidth(1)
	d.BeginPath()
	for i := range 5 {
		tx := pad + float32(i)/4*inner
		d.MoveTo(tx, 3).LineTo(tx, 8)
	}
	d.Stroke()

	// Burst cue ticks on scrubber.
	d.SetFillColor(pal.Warning.Fg)
	for _, b := range ed.particles3D.bursts {
		u := clamp01f32(float32(b.Time.Seconds() / dur.Seconds()))
		bx := pad + u*inner
		d.BeginPath().MoveTo(bx, railY-5).LineTo(bx+3.5, railY).LineTo(bx, railY+5).LineTo(bx-3.5, railY).ClosePath().Fill()
	}

	// Elapsed progress fill and playhead handle.
	u := clamp01f32(float32(ed.particles3D.elapsed.Seconds() / dur.Seconds()))
	px := pad + u*inner
	d.SetStrokeColor(pal.Accent.Fg).SetLineWidth(2.5)
	d.BeginPath().MoveTo(pad, railY).LineTo(px, railY).Stroke()
	d.SetFillColor(pal.Accent.Fg)
	d.BeginPath().Arc(px, railY, 4.5, 0, float32(2*math.Pi), false).Fill()
	d.SetStrokeColor(pal.Bg).SetLineWidth(1.2)
	d.BeginPath().Arc(px, railY, 4.5, 0, float32(2*math.Pi), false).Stroke()
	d.Restore()
}

// ---- 3D Projection Math & Wireframe Rendering ----

type p3dCameraProj struct {
	eye   math3d.Vec3
	right math3d.Vec3
	up    math3d.Vec3
	fwd   math3d.Vec3
	focal float64
	cx    float64
	cy    float64
}

func makeP3DCameraProj(cam Particles3DCamera, w, h float32) (p3dCameraProj, bool) {
	if w <= 1 || h <= 1 || !isFiniteFloat32(cam.Yaw) || !isFiniteFloat32(cam.Pitch) || !isFiniteFloat32(cam.Distance) || !cam.Target.IsFinite() {
		return p3dCameraProj{}, false
	}
	dist := clampFloat64(float64(cam.Distance), particles3DMinDist, particles3DMaxDist)
	pitch := clampFloat64(float64(cam.Pitch), particles3DMinPitch, particles3DMaxPitch)
	yaw := float64(cam.Yaw)
	fov := float64(cam.FOV)
	if fov <= 0.1 || fov >= math.Pi-0.1 || math.IsNaN(fov) || math.IsInf(fov, 0) {
		fov = 50 * math.Pi / 180
	}
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	sy, cy := math.Sin(yaw), math.Cos(yaw)

	eye := math3d.Vec3{
		X: cam.Target.X + float32(dist*cp*sy),
		Y: cam.Target.Y + float32(dist*sp),
		Z: cam.Target.Z + float32(dist*cp*cy),
	}
	fwd, ok := p3dUnit(cam.Target.Sub(eye))
	if !ok {
		fwd = math3d.Vec3{Z: -1}
	}
	upRef := math3d.Vec3{X: float32(-sp * sy), Y: float32(cp), Z: float32(-sp * cy)}
	right, ok := p3dUnit(fwd.Cross(upRef))
	if !ok {
		right = math3d.Vec3{X: 1}
	}
	up, ok := p3dUnit(right.Cross(fwd))
	if !ok {
		up = math3d.Vec3{Y: 1}
	}
	focal := float64(h) * 0.5 / math.Tan(fov*0.5)
	if math.IsNaN(focal) || math.IsInf(focal, 0) || focal <= 0 {
		return p3dCameraProj{}, false
	}
	return p3dCameraProj{
		eye:   eye,
		right: right,
		up:    up,
		fwd:   fwd,
		focal: focal,
		cx:    float64(w) * 0.5,
		cy:    float64(h) * 0.5,
	}, true
}

func (p p3dCameraProj) project(world math3d.Vec3) (sx, sy, depth float32, ok bool) {
	if !world.IsFinite() {
		return 0, 0, 0, false
	}
	rel := world.Sub(p.eye)
	z := float64(rel.Dot(p.fwd))
	if z <= 0.08 || math.IsNaN(z) || math.IsInf(z, 0) {
		return 0, 0, 0, false
	}
	x := float64(rel.Dot(p.right))
	y := float64(rel.Dot(p.up))
	px := p.cx + (x/z)*p.focal
	py := p.cy - (y/z)*p.focal
	if math.IsNaN(px) || math.IsInf(px, 0) || math.IsNaN(py) || math.IsInf(py, 0) {
		return 0, 0, 0, false
	}
	return float32(px), float32(py), float32(z), true
}

func (p p3dCameraProj) drawLine(d *core.Drawing, a, b math3d.Vec3) {
	const nearZ = 0.1
	if !a.IsFinite() || !b.IsFinite() {
		return
	}
	za := float64(a.Sub(p.eye).Dot(p.fwd))
	zb := float64(b.Sub(p.eye).Dot(p.fwd))
	if za <= nearZ && zb <= nearZ {
		return
	}
	if za <= nearZ {
		t := float32((nearZ - za) / (zb - za))
		a = a.Add(b.Sub(a).Scale(t))
	} else if zb <= nearZ {
		t := float32((nearZ - zb) / (za - zb))
		b = b.Add(a.Sub(b).Scale(t))
	}
	ax, ay, _, okA := p.project(a)
	bx, by, _, okB := p.project(b)
	if !okA || !okB {
		return
	}
	d.BeginPath().MoveTo(ax, ay).LineTo(bx, by).Stroke()
}

func p3dUnit(v math3d.Vec3) (math3d.Vec3, bool) {
	if !v.IsFinite() {
		return math3d.Vec3{}, false
	}
	lsq := float64(v.X)*float64(v.X) + float64(v.Y)*float64(v.Y) + float64(v.Z)*float64(v.Z)
	if lsq <= 1e-12 || math.IsNaN(lsq) || math.IsInf(lsq, 0) {
		return math3d.Vec3{}, false
	}
	inv := float32(1 / math.Sqrt(lsq))
	return math3d.Vec3{X: v.X * inv, Y: v.Y * inv, Z: v.Z * inv}, true
}

func p3dEmitterBasis(dir, up math3d.Vec3) (side, axis, forward math3d.Vec3) {
	axis, ok := p3dUnit(dir)
	if !ok {
		axis = math3d.Vec3{Y: 1}
	}
	if ref, ok := p3dUnit(up); ok {
		if s, ok := p3dUnit(axis.Cross(ref)); ok {
			return s, axis, s.Cross(axis)
		}
	}
	ref := math3d.Vec3{Z: 1}
	if math.Abs(float64(axis.Z)) > 0.9 {
		ref = math3d.Vec3{X: 1}
	}
	side, ok = p3dUnit(axis.Cross(ref))
	if !ok {
		side = math3d.Vec3{X: 1}
	}
	forward = side.Cross(axis)
	return side, axis, forward
}

func p3dTransformShapePoint(cfg particles.Emitter3DConfig, local math3d.Vec3) math3d.Vec3 {
	p := local
	sc := cfg.Shape.Scale
	if sc.X != 0 || sc.Y != 0 || sc.Z != 0 {
		sx, sy, sz := sc.X, sc.Y, sc.Z
		if sx == 0 {
			sx = 1
		}
		if sy == 0 {
			sy = 1
		}
		if sz == 0 {
			sz = 1
		}
		p = math3d.Vec3{X: p.X * sx, Y: p.Y * sy, Z: p.Z * sz}
	}
	if cfg.Shape.Rotation != (math3d.Quat{}) {
		p = cfg.Shape.Rotation.Norm().RotateVec3(p)
	}
	p = p.Add(cfg.Shape.Offset)
	if cfg.Rotation != (math3d.Quat{}) {
		p = cfg.Rotation.Norm().RotateVec3(p)
	}
	return p.Add(cfg.Position)
}

type p3dHandlePoint struct {
	kind      Particles3DHandleKind
	world     math3d.Vec3
	worldAxis math3d.Vec3
}

func makeP3DHandlePoint(cfg particles.Emitter3DConfig, kind Particles3DHandleKind, localPos, localAxis math3d.Vec3) p3dHandlePoint {
	w := p3dTransformShapePoint(cfg, localPos)
	wTip := p3dTransformShapePoint(cfg, localPos.Add(localAxis))
	return p3dHandlePoint{
		kind:      kind,
		world:     w,
		worldAxis: wTip.Sub(w),
	}
}

func particles3DShapeHandles(cfg particles.Emitter3DConfig) []p3dHandlePoint {
	side, axis, forward := p3dEmitterBasis(cfg.Direction, cfg.Up)
	sh := cfg.Shape
	switch sh.String() {
	case "sphere", "hemisphere", "ring":
		r := max(sh.Radius(), float32(0.05))
		return []p3dHandlePoint{
			makeP3DHandlePoint(cfg, Particles3DHandleRadius, side.Scale(r), side),
		}
	case "cone":
		r := max(sh.Radius(), float32(0.05))
		coneLen := sh.ConeLength()
		if coneLen <= 0 {
			coneLen = 1.5
		}
		ang := clampFloat32(sh.Angle(), 0, particles3DMaxConeAngle-0.02)
		topR := r + coneLen*float32(math.Tan(float64(ang)))
		return []p3dHandlePoint{
			makeP3DHandlePoint(cfg, Particles3DHandleRadius, side.Scale(r), side),
			makeP3DHandlePoint(cfg, Particles3DHandleConeAngle, axis.Scale(coneLen).Add(side.Scale(topR)), side),
			makeP3DHandlePoint(cfg, Particles3DHandleConeLength, axis.Scale(coneLen), axis),
		}
	case "box":
		hx := max(sh.Width()*0.5, float32(0.05))
		hy := max(sh.Height()*0.5, float32(0.05))
		hz := max(sh.Depth()*0.5, float32(0.05))
		return []p3dHandlePoint{
			makeP3DHandlePoint(cfg, Particles3DHandleBoxX, side.Scale(hx), side),
			makeP3DHandlePoint(cfg, Particles3DHandleBoxY, axis.Scale(hy), axis),
			makeP3DHandlePoint(cfg, Particles3DHandleBoxZ, forward.Scale(hz), forward),
		}
	default:
		return nil
	}
}

func projectParticles3DHandleAxis(proj p3dCameraProj, hp p3dHandlePoint, sx, sy, depth float32) (axisDX, axisDY, screenScale float32) {
	defDX, defDY := defaultParticles3DHandleScreenAxis(hp.kind)
	fallbackScale := max(float32(proj.focal/float64(depth)), 12)
	if !hp.worldAxis.IsFinite() {
		return defDX, defDY, fallbackScale
	}
	for _, eps := range [2]float32{1.0, 0.25} {
		tx, ty, _, vis := proj.project(hp.world.Add(hp.worldAxis.Scale(eps)))
		if !vis {
			continue
		}
		vx := (tx - sx) / eps
		vy := (ty - sy) / eps
		lenSq := vx*vx + vy*vy
		if lenSq < 1e-6 || !isFiniteFloat32(lenSq) {
			return defDX, defDY, fallbackScale
		}
		l := float32(math.Sqrt(float64(lenSq)))
		return vx / l, vy / l, max(l, 12)
	}
	return defDX, defDY, fallbackScale
}

func hitTestParticles3DShapeHandle(ed *Editor, mx, my float32) (Particles3DHandleKind, float32, float32, float32) {
	if ed == nil || ed.particles3D == nil {
		return Particles3DHandleNone, 1, 0, 40
	}
	w, h := float32(ed.particles3D.viewportSize.Width), float32(ed.particles3D.viewportSize.Height)
	if w <= 16 || h <= 16 {
		w, h = 340, 200
	}
	proj, ok := makeP3DCameraProj(ed.particles3D.camera, w, h)
	if !ok {
		return Particles3DHandleNone, 1, 0, 40
	}
	cfg := ed.particles3DActiveTargetReadOnly()
	if cfg == nil {
		return Particles3DHandleNone, 1, 0, 40
	}
	bestKind := Particles3DHandleNone
	bestDistSq := float32(144) // 12pt radius
	bestAxisDX, bestAxisDY := float32(1), float32(0)
	bestScale := float32(40)
	for _, hp := range particles3DShapeHandles(*cfg) {
		sx, sy, depth, vis := proj.project(hp.world)
		if !vis || depth <= 0.1 {
			continue
		}
		dx, dy := mx-sx, my-sy
		if dSq := dx*dx + dy*dy; dSq <= bestDistSq {
			bestDistSq = dSq
			bestKind = hp.kind
			bestAxisDX, bestAxisDY, bestScale = projectParticles3DHandleAxis(proj, hp, sx, sy, depth)
		}
	}
	return bestKind, bestAxisDX, bestAxisDY, bestScale
}

func drawParticles3DViewport(d *core.Drawing, size core.Size, pal theme.Palette, ed *Editor) {
	if d == nil || ed == nil || ed.particles3D == nil {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	proj, ok := makeP3DCameraProj(ed.particles3D.camera, w, h)
	if !ok {
		return
	}

	d.Save()
	// 1. Optional XZ reference ground grid and world axes.
	if ed.particles3D.showGrid {
		d.SetStrokeColor(ui.Alpha(pal.Viewport3DGrid, 0.45)).SetLineWidth(1)
		const half = 4
		for i := -half; i <= half; i++ {
			fi := float32(i)
			proj.drawLine(d, math3d.Vec3{X: fi, Z: -half}, math3d.Vec3{X: fi, Z: half})
			proj.drawLine(d, math3d.Vec3{X: -half, Z: fi}, math3d.Vec3{X: half, Z: fi})
		}
		d.SetLineWidth(1.5)
		d.SetStrokeColor(pal.AxisX)
		proj.drawLine(d, math3d.Vec3{}, math3d.Vec3{X: 1.2})
		d.SetStrokeColor(pal.AxisY)
		proj.drawLine(d, math3d.Vec3{}, math3d.Vec3{Y: 1.2})
		d.SetStrokeColor(pal.AxisZ)
		proj.drawLine(d, math3d.Vec3{}, math3d.Vec3{Z: 1.2})
	}

	cfg := ed.particles3DActiveTargetReadOnly()
	// 2. Wireframe emitter shape, collider, and attractor gizmos.
	if ed.particles3D.showGizmos && cfg != nil {
		drawParticles3DShapeGizmo(d, proj, pal, *cfg)
		drawParticles3DCollidersGizmos(d, proj, pal, cfg.Colliders)
		drawParticles3DAttractorsGizmos(d, proj, pal, cfg.Attractors)
	}

	// 3. Live 3D particles (depth-sorted back-to-front across root & child sub-emitters).
	if em := ed.particles3D.preview; em != nil {
		drawParticles3DLiveParticles(d, proj, pal, em)
	}

	// 4. Draggable 3D shape handles drawn on top for clear visibility.
	if ed.particles3D.showGizmos && cfg != nil {
		activeHandle := Particles3DHandleNone
		if ed.particles3D.shapeDrag.active {
			activeHandle = ed.particles3D.shapeDrag.handle
		}
		for _, hp := range particles3DShapeHandles(*cfg) {
			sx, sy, _, vis := proj.project(hp.world)
			if !vis {
				continue
			}
			r := float32(4.5)
			fill := pal.Accent.Fg
			if hp.kind == activeHandle {
				r = 6
				fill = pal.Warning.Fg
			}
			d.SetFillColor(fill)
			d.BeginPath().Arc(sx, sy, r, 0, float32(2*math.Pi), false).Fill()
			d.SetStrokeColor(pal.Bg).SetLineWidth(1.5)
			d.BeginPath().Arc(sx, sy, r, 0, float32(2*math.Pi), false).Stroke()
		}
	}

	d.Restore()
}

func drawParticles3DCircle3D(d *core.Drawing, proj p3dCameraProj, cfg particles.Emitter3DConfig, center, uAxis, vAxis math3d.Vec3, radius, arc float32, segs int) {
	if radius <= 0 || segs < 4 {
		return
	}
	sweep := float64(arc)
	if sweep <= 0 || sweep > 2*math.Pi {
		sweep = 2 * math.Pi
	}
	var prev math3d.Vec3
	for i := 0; i <= segs; i++ {
		ang := sweep * float64(i) / float64(segs)
		sn, cs := math.Sincos(ang)
		pt := center.Add(uAxis.Scale(radius * float32(cs))).Add(vAxis.Scale(radius * float32(sn)))
		wpt := p3dTransformShapePoint(cfg, pt)
		if i > 0 {
			proj.drawLine(d, prev, wpt)
		}
		prev = wpt
	}
}

func drawParticles3DShapeGizmo(d *core.Drawing, proj p3dCameraProj, pal theme.Palette, cfg particles.Emitter3DConfig) {
	side, axis, forward := p3dEmitterBasis(cfg.Direction, cfg.Up)
	sh := cfg.Shape
	d.SetStrokeColor(ui.Alpha(pal.Accent.Fg, 0.85)).SetLineWidth(1.5)
	switch sh.String() {
	case "sphere":
		r := sh.Radius()
		if r > 0 {
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, forward, r, sh.ArcAngle(), 28)
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, axis, r, 0, 28)
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, forward, axis, r, 0, 28)
			if sh.HasThickness() && sh.ThicknessValue() < 1 && sh.ThicknessValue() > 0 {
				innerR := r * (1 - sh.ThicknessValue())
				d.SetStrokeColor(ui.Alpha(pal.Accent.Fg, 0.4)).SetLineDash(3, 3)
				drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, forward, innerR, sh.ArcAngle(), 24)
				d.SetLineDash()
			}
		}
	case "hemisphere":
		r := sh.Radius()
		if r > 0 {
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, forward, r, sh.ArcAngle(), 28)
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, axis, r, float32(math.Pi), 18)
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, forward, axis, r, float32(math.Pi), 18)
		}
	case "ring":
		r := sh.Radius()
		if r > 0 {
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, forward, r, sh.ArcAngle(), 32)
		}
	case "cone":
		r := sh.Radius()
		coneLen := sh.ConeLength()
		if coneLen <= 0 {
			coneLen = 1.5
		}
		ang := clampFloat32(sh.Angle(), 0, particles3DMaxConeAngle-0.02)
		topR := r + coneLen*float32(math.Tan(float64(ang)))
		topCenter := axis.Scale(coneLen)
		if r > 0 {
			drawParticles3DCircle3D(d, proj, cfg, math3d.Vec3{}, side, forward, r, sh.ArcAngle(), 24)
		}
		if topR > 0 {
			drawParticles3DCircle3D(d, proj, cfg, topCenter, side, forward, topR, sh.ArcAngle(), 24)
		}
		for k := range 4 {
			a := float64(k) * math.Pi * 0.5
			if arc := sh.ArcAngle(); arc > 0 && float32(a) > arc {
				continue
			}
			sn, cs := math.Sincos(a)
			radial := side.Scale(float32(cs)).Add(forward.Scale(float32(sn)))
			p0 := p3dTransformShapePoint(cfg, radial.Scale(r))
			p1 := p3dTransformShapePoint(cfg, topCenter.Add(radial.Scale(topR)))
			proj.drawLine(d, p0, p1)
		}
	case "box":
		drawParticles3DBoxWireframe(d, proj, cfg, side, axis, forward, sh.Width(), sh.Height(), sh.Depth())
	case "points":
		pts := sh.Points()
		norms := sh.PointNormals()
		for i, pt := range pts {
			wp := p3dTransformShapePoint(cfg, pt)
			if sx, sy, _, vis := proj.project(wp); vis {
				d.SetFillColor(pal.Accent.Fg)
				d.BeginPath().Arc(sx, sy, 3, 0, float32(2*math.Pi), false).Fill()
			}
			if i < len(norms) {
				tip := p3dTransformShapePoint(cfg, pt.Add(norms[i].Scale(0.45)))
				proj.drawLine(d, wp, tip)
			}
		}
	case "mesh":
		// Wireframe octahedron representing mesh emitter bounds.
		const s = float32(0.75)
		pts := [6]math3d.Vec3{
			p3dTransformShapePoint(cfg, side.Scale(s)),
			p3dTransformShapePoint(cfg, side.Scale(-s)),
			p3dTransformShapePoint(cfg, axis.Scale(s)),
			p3dTransformShapePoint(cfg, axis.Scale(-s)),
			p3dTransformShapePoint(cfg, forward.Scale(s)),
			p3dTransformShapePoint(cfg, forward.Scale(-s)),
		}
		oct := [12][2]int{
			{2, 0}, {2, 1}, {2, 4}, {2, 5},
			{3, 0}, {3, 1}, {3, 4}, {3, 5},
			{0, 4}, {4, 1}, {1, 5}, {5, 0},
		}
		for _, edg := range oct {
			proj.drawLine(d, pts[edg[0]], pts[edg[1]])
		}
	default:
		// Point shape crosshair diamond.
		const r = float32(0.25)
		p0 := p3dTransformShapePoint(cfg, side.Scale(-r))
		p1 := p3dTransformShapePoint(cfg, side.Scale(r))
		p2 := p3dTransformShapePoint(cfg, axis.Scale(-r))
		p3 := p3dTransformShapePoint(cfg, axis.Scale(r))
		p4 := p3dTransformShapePoint(cfg, forward.Scale(-r))
		p5 := p3dTransformShapePoint(cfg, forward.Scale(r))
		proj.drawLine(d, p0, p1)
		proj.drawLine(d, p2, p3)
		proj.drawLine(d, p4, p5)
	}
	// Direction arrow from transformed shape origin along emission axis.
	d.SetStrokeColor(ui.Alpha(pal.Warning.Fg, 0.85)).SetLineWidth(1.5)
	proj.drawLine(d, p3dTransformShapePoint(cfg, math3d.Vec3{}), p3dTransformShapePoint(cfg, axis.Scale(0.9)))
}

// drawParticles3DBoxWireframe draws only the 12 wireframe edges of a box without altering caller stroke style.
func drawParticles3DBoxWireframe(d *core.Drawing, proj p3dCameraProj, cfg particles.Emitter3DConfig, side, axis, forward math3d.Vec3, w, h, depth float32) {
	hx, hy, hz := w*0.5, h*0.5, depth*0.5
	if hx <= 0 && hy <= 0 && hz <= 0 {
		return
	}
	var c [8]math3d.Vec3
	signs := [2]float32{-1, 1}
	idx := 0
	for _, sx := range signs {
		for _, sy := range signs {
			for _, sz := range signs {
				pt := side.Scale(sx * hx).Add(axis.Scale(sy * hy)).Add(forward.Scale(sz * hz))
				c[idx] = p3dTransformShapePoint(cfg, pt)
				idx++
			}
		}
	}
	edges := [12][2]int{
		{0, 1}, {2, 3}, {4, 5}, {6, 7},
		{0, 2}, {1, 3}, {4, 6}, {5, 7},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	for _, edg := range edges {
		proj.drawLine(d, c[edg[0]], c[edg[1]])
	}
}

func drawParticles3DCollidersGizmos(d *core.Drawing, proj p3dCameraProj, pal theme.Palette, cols []particles.Collider3D) {
	if len(cols) == 0 {
		return
	}
	d.SetStrokeColor(ui.Alpha(pal.Warning.Fg, 0.65)).SetLineWidth(1)
	for _, c := range cols {
		switch c.Kind {
		case particles.Collider3DPlane:
			u, _, v := p3dEmitterBasis(c.Normal, math3d.Vec3{Z: 1})
			const sz = float32(1.6)
			p0 := c.Position.Add(u.Scale(-sz)).Add(v.Scale(-sz))
			p1 := c.Position.Add(u.Scale(sz)).Add(v.Scale(-sz))
			p2 := c.Position.Add(u.Scale(sz)).Add(v.Scale(sz))
			p3 := c.Position.Add(u.Scale(-sz)).Add(v.Scale(sz))
			proj.drawLine(d, p0, p1)
			proj.drawLine(d, p1, p2)
			proj.drawLine(d, p2, p3)
			proj.drawLine(d, p3, p0)
		case particles.Collider3DSphere:
			if c.Radius > 0 {
				tmp := particles.Emitter3DConfig{Position: c.Position}
				drawParticles3DCircle3D(d, proj, tmp, math3d.Vec3{}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}, c.Radius, 0, 20)
				drawParticles3DCircle3D(d, proj, tmp, math3d.Vec3{}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}, c.Radius, 0, 20)
			}
		case particles.Collider3DBox:
			if c.Size.X > 0 || c.Size.Y > 0 || c.Size.Z > 0 {
				tmp := particles.Emitter3DConfig{Position: c.Position, Rotation: c.Rotation}
				drawParticles3DBoxWireframe(d, proj, tmp, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}, c.Size.X, c.Size.Y, c.Size.Z)
			}
		}
	}
}

func drawParticles3DAttractorsGizmos(d *core.Drawing, proj p3dCameraProj, pal theme.Palette, atts []particles.Attractor3D) {
	if len(atts) == 0 {
		return
	}
	d.SetStrokeColor(ui.Alpha(pal.Agent.Fg, 0.7)).SetLineDash(3, 3).SetLineWidth(1)
	for _, a := range atts {
		switch a.Kind {
		case particles.Attractor3DSphere:
			if a.Radius > 0 {
				tmp := particles.Emitter3DConfig{Position: a.Position}
				drawParticles3DCircle3D(d, proj, tmp, math3d.Vec3{}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}, a.Radius, 0, 20)
				drawParticles3DCircle3D(d, proj, tmp, math3d.Vec3{}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}, a.Radius, 0, 20)
			}
		case particles.Attractor3DBox, particles.Attractor3DVectorField:
			if a.Size.X > 0 || a.Size.Y > 0 || a.Size.Z > 0 {
				tmp := particles.Emitter3DConfig{Position: a.Position, Rotation: a.Rotation}
				drawParticles3DBoxWireframe(d, proj, tmp, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}, a.Size.X, a.Size.Y, a.Size.Z)
			}
		}
	}
	d.SetLineDash()
}

type p3dProjectedParticle struct {
	sx, sy    float32
	sx2, sy2  float32
	hasStreak bool
	depth     float32
	radius    float32
	color     core.Color
	alpha     float32
	additive  bool
}

func drawParticles3DLiveParticles(d *core.Drawing, proj p3dCameraProj, pal theme.Palette, root *particles.Emitter3D) {
	var list []p3dProjectedParticle
	var collect func(em *particles.Emitter3D)
	collect = func(em *particles.Emitter3D) {
		if em == nil {
			return
		}
		n := em.Count()
		for i := range n {
			pt := em.Particle(i)
			if pt.Alpha <= 0 || pt.Size <= 0 || !isFiniteFloat32(pt.Alpha) || !isFiniteFloat32(pt.Size) {
				continue
			}
			wp := em.ParticleWorldPos(i)
			sx, sy, depth, vis := proj.project(wp)
			if !vis || depth <= 0.1 {
				continue
			}
			rad := clampFloat32(float32(float64(pt.Size)*0.5*proj.focal/float64(depth)), 1.5, 42)
			item := p3dProjectedParticle{
				sx:       sx,
				sy:       sy,
				depth:    depth,
				radius:   rad,
				color:    pt.Color,
				alpha:    clamp01f32(pt.Alpha),
				additive: em.Blend == particles.BlendAdditive,
			}
			if em.Billboard == particles.BillboardStretched && pt.Velocity.IsFinite() {
				sf := em.StretchFactor
				if sf <= 0 || !isFiniteFloat32(sf) {
					sf = 0.05
				}
				vel := pt.Velocity
				if em.Space == particles.SpaceLocal && em.Rotation != (math3d.Quat{}) {
					vel = em.Rotation.Norm().RotateVec3(vel)
				}
				tail := wp.Sub(vel.Scale(sf))
				if tx, ty, _, okT := proj.project(tail); okT {
					item.sx2, item.sy2 = tx, ty
					item.hasStreak = true
				}
			}
			list = append(list, item)
		}
		for _, ch := range em.Children() {
			collect(ch)
		}
	}
	collect(root)
	if len(list) == 0 {
		return
	}
	// Back-to-front painter's order (largest depth first).
	slices.SortFunc(list, func(a, b p3dProjectedParticle) int {
		if a.depth > b.depth {
			return -1
		}
		if a.depth < b.depth {
			return 1
		}
		return 0
	})
	for _, it := range list {
		c := it.color
		if c == 0 {
			c = pal.TextPrimary
		}
		fill := (c & 0xffffff00) | core.Color(uint32(it.alpha*255+0.5))
		if it.hasStreak {
			d.SetStrokeColor(fill).SetLineWidth(max(float32(1.5), it.radius*0.7))
			d.BeginPath().MoveTo(it.sx2, it.sy2).LineTo(it.sx, it.sy).Stroke()
		}
		if it.additive {
			glow := (c & 0xffffff00) | core.Color(uint32(it.alpha*0.35*255+0.5))
			d.SetFillColor(glow)
			d.BeginPath().Arc(it.sx, it.sy, it.radius*1.45, 0, float32(2*math.Pi), false).Fill()
		}
		d.SetFillColor(fill)
		d.BeginPath().Arc(it.sx, it.sy, it.radius, 0, float32(2*math.Pi), false).Fill()
	}
}

// ---- Visual Curve & Color Gradient Editor ----

func particles3DCurveEditorView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], cfgRev, openGenMemo *core.Memo[uint64], disabled func() bool) core.Node {
	curveRev := core.NewSignal(cx, uint64(0))
	bump := func() { curveRev.Set(curveRev.GetUntracked() + 1) }

	activeCfg := func() *particles.Emitter3DConfig {
		return ed.particles3DActiveTargetReadOnly()
	}

	tabBtn := func(k Particles3DCurveKind, labelKey string) core.Node {
		return ui.ToggleButton{
			TestID: "particles3d-curve-tab-" + string(k),
			Text:   ed.T(labelKey),
			On: func() bool {
				_ = cfgRev.Get()
				return ed.Particles3DActiveCurve() == k
			},
			OnChange: func(on bool) {
				if on {
					ed.SetParticles3DActiveCurve(k)
					bump()
				}
			},
		}
	}

	hasTrailMemo := core.NewMemo(cx, func() bool {
		_ = cfgRev.Get()
		c := activeCfg()
		return c != nil && c.Trail != nil
	})

	curveTabs := core.Dynamic(func(cx *core.Scope) core.Node {
		hasTrail := hasTrailMemo.Get()
		tabs := []core.Node{
			tabBtn(Particles3DCurveSize, "particles.curveSize"),
			tabBtn(Particles3DCurveSizeMax, "particles3d.curveSizeMax"),
			tabBtn(Particles3DCurveAlpha, "particles.curveAlpha"),
			tabBtn(Particles3DCurveAlphaMax, "particles3d.curveAlphaMax"),
			tabBtn(Particles3DCurveRotation, "particles.curveRotation"),
			tabBtn(Particles3DCurveRotationMax, "particles3d.curveRotationMax"),
			tabBtn(Particles3DCurveRate, "particles3d.curveRate"),
			tabBtn(Particles3DCurveOrbit, "particles3d.curveOrbit"),
			tabBtn(Particles3DCurveRadial, "particles3d.curveRadial"),
			tabBtn(Particles3DCurveTangential, "particles3d.curveTangential"),
			tabBtn(Particles3DCurveDamping, "particles3d.curveDamping"),
			tabBtn(Particles3DCurveColor, "particles.curveColor"),
			tabBtn(Particles3DCurveStartColor, "particles3d.curveStartColor"),
		}
		if hasTrail {
			tabs = append(tabs,
				tabBtn(Particles3DCurveTrailWidth, "particles.curveTrailWidth"),
				tabBtn(Particles3DCurveTrailColor, "particles.curveTrailColor"),
			)
		}
		return core.View{
			Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 4},
			Children: tabs,
		}
	})

	const (
		padX = float32(12)
		padY = float32(12)
	)
	canvasSize := func() (float32, float32) {
		w, h := float32(360), float32(120)
		if ed.particles3D != nil && ed.particles3D.curveSize.Width > 32 && ed.particles3D.curveSize.Height > 32 {
			w, h = float32(ed.particles3D.curveSize.Width), float32(ed.particles3D.curveSize.Height)
		}
		return w, h
	}
	tvToPoint := func(t, v, minY, maxY, w, h float32) (float32, float32) {
		spanY := max(maxY-minY, 1e-4)
		x := padX + clamp01f32(t)*max(w-2*padX, 1)
		y := padY + (1-(v-minY)/spanY)*max(h-2*padY, 1)
		return x, y
	}
	pointToTV := func(px, py, minY, maxY, w, h float32) (float32, float32) {
		t := clamp01f32((px - padX) / max(w-2*padX, 1))
		normY := clamp01f32(1 - (py-padY)/max(h-2*padY, 1))
		v := minY + normY*(maxY-minY)
		return float32(math.Round(float64(t)*100) / 100), float32(math.Round(float64(v)*100) / 100)
	}

	// Stably mounted interactive curve/gradient canvas: never remounts during drag!
	curveCanvas := core.View{
		TestID: "particles3d-curve-view",
		StyleFunc: func() core.Style {
			curPal := ed.Palette(cx)
			return core.Style{
				Width:        core.Pct(100),
				Height:       core.Pt(120),
				Background:   curPal.Viewport,
				CornerRadius: 6,
				BorderWidth:  1,
				BorderColor:  curPal.LineRaised,
				Overflow:     core.Hidden,
			}
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if disabled() || ev.Button != core.MouseButtonLeft || ed.particles3D == nil {
				return
			}
			kind := ed.Particles3DActiveCurve()
			cfg := activeCfg()
			if cfg == nil {
				return
			}
			w, h := canvasSize()
			px, py := float32(ev.Position.X), float32(ev.Position.Y)
			if isParticles3DColorCurve(kind) {
				ref, err := colorCurve3DRef(cfg, kind)
				if err != nil {
					return
				}
				bestIdx := -1
				bestDist := float32(12)
				for i, s := range *ref {
					sx := padX + clamp01f32(s.T)*max(w-2*padX, 1)
					if dist := float32(math.Abs(float64(px - sx))); dist <= bestDist {
						bestDist = dist
						bestIdx = i
					}
				}
				if bestIdx >= 0 {
					_ = ed.BeginParticles3DCurveDrag(kind, bestIdx)
					bump()
					return
				}
				t := clamp01f32((px - padX) / max(w-2*padX, 1))
				t = float32(math.Round(float64(t)*100) / 100)
				col := defaultParticles3DOpaqueWhite()
				if len(*ref) > 0 {
					col = ref.At(t)
				}
				if err := ed.beginParticles3DCurveInsertColorDrag(kind, t, col); err == nil {
					bump()
				}
				return
			}
			ref, err := floatCurve3DRef(cfg, kind)
			if err != nil {
				return
			}
			minY, maxY := curve3DYBounds(kind, *ref)
			bestIdx := -1
			bestDistSq := float32(144)
			for i, s := range *ref {
				sx, sy := tvToPoint(s.T, s.Value, minY, maxY, w, h)
				dx, dy := px-sx, py-sy
				if dSq := dx*dx + dy*dy; dSq <= bestDistSq {
					bestDistSq = dSq
					bestIdx = i
				}
			}
			if bestIdx >= 0 {
				_ = ed.BeginParticles3DCurveDrag(kind, bestIdx)
				bump()
				return
			}
			t, v := pointToTV(px, py, minY, maxY, w, h)
			if err := ed.beginParticles3DCurveInsertFloatDrag(kind, t, v, minY, maxY); err == nil {
				bump()
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if ed.particles3D == nil || !ed.particles3D.curveDrag.active {
				return
			}
			if ev.PressedButton == core.MouseButtonNone {
				_ = ed.EndParticles3DCurveDrag()
				bump()
				return
			}
			w, h := canvasSize()
			d := ed.particles3D.curveDrag
			if isParticles3DColorCurve(d.kind) {
				t := clamp01f32((float32(ev.Position.X) - padX) / max(w-2*padX, 1))
				_ = ed.UpdateParticles3DCurveDrag(t, 0)
			} else {
				t, v := pointToTV(float32(ev.Position.X), float32(ev.Position.Y), d.minY, d.maxY, w, h)
				_ = ed.UpdateParticles3DCurveDrag(t, v)
			}
			bump()
		},
		OnMouseUp: func(ev core.MouseButtonEvent) {
			if ev.Button == core.MouseButtonLeft && ed.particles3D != nil && ed.particles3D.curveDrag.active {
				_ = ed.EndParticles3DCurveDrag()
				bump()
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_ = rev.Get()
					_ = curveRev.Get()
					return ed.particles3D != nil && ed.particles3D.curveDrag.active
				},
				Then: func(cx *core.Scope) core.Node {
					cx.OnKey("escape", func() {
						if ed.CancelParticles3DCurveDrag() {
							bump()
							ed.notify()
						}
					})
					return core.View{PointerEvents: core.PointerEventsNone}
				},
			},
			core.Canvas{
				TestID: "particles3d-curve-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = cfgRev.Get()
					_ = curveRev.Get()
					if ed.particles3D != nil {
						ed.particles3D.curveSize = size
					}
					drawParticles3DCurveCanvas(d, size, ed.Palette(cx), ed)
				},
			},
		},
	}

	stopKey := core.NewMemo(cx, func() string {
		gen := openGenMemo.Get()
		_ = cfgRev.Get()
		kind := ed.Particles3DActiveCurve()
		sel := ed.Particles3DSelectedStop()
		stopCount := 0
		if cfg := activeCfg(); cfg != nil {
			if isParticles3DColorCurve(kind) {
				if ref, err := colorCurve3DRef(cfg, kind); err == nil {
					stopCount = len(*ref)
				}
			} else if ref, err := floatCurve3DRef(cfg, kind); err == nil {
				stopCount = len(*ref)
			}
		}
		validSel := sel >= 0 && sel < stopCount
		return fmt.Sprintf("%d:%s:%d:%d:%v", gen, kind, sel, stopCount, validSel)
	})

	stopControls := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = stopKey.Get()
		kind := ed.Particles3DActiveCurve()
		isColor := isParticles3DColorCurve(kind)
		sel := ed.Particles3DSelectedStop()
		cfg := activeCfg()

		row := []core.Node{
			p3dButton(cx, ed, "particles3d-curve-add", func() string { return ed.T("particles.addStop") }, false, disabled, func() {
				c := activeCfg()
				if c == nil {
					return
				}
				if isColor {
					col := defaultParticles3DOpaqueWhite()
					if ref, err := colorCurve3DRef(c, kind); err == nil && len(*ref) > 0 {
						col = ref.At(0.5)
					}
					_, err := ed.AddParticles3DColorStop(kind, 0.5, col)
					ed.report(err)
					return
				}
				val := float32(1)
				if ref, err := floatCurve3DRef(c, kind); err == nil && len(*ref) > 0 {
					val = ref.At(0.5)
				}
				_, err := ed.AddParticles3DFloatStop(kind, 0.5, val)
				ed.report(err)
			}),
			p3dButton(cx, ed, "particles3d-curve-remove", func() string { return ed.T("particles.removeStop") }, false, func() bool {
				_ = cfgRev.Get()
				return disabled() || ed.Particles3DSelectedStop() < 0
			}, func() {
				idx := ed.Particles3DSelectedStop()
				if idx < 0 {
					return
				}
				if isColor {
					ed.report(ed.RemoveParticles3DColorStop(kind, idx))
				} else {
					ed.report(ed.RemoveParticles3DFloatStop(kind, idx))
				}
			}),
		}

		if cfg != nil && !isColor {
			if ref, err := floatCurve3DRef(cfg, kind); err == nil && sel >= 0 && sel < len(*ref) {
				row = append(row,
					p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-stop-t", "T", 76,
						func() float64 {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := floatCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									return float64((*r)[idx].T)
								}
							}
							return 0
						},
						func(v float64) {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := floatCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									_, err := ed.SetParticles3DFloatStop(kind, idx, float32(v), (*r)[idx].Value)
									ed.report(err)
								}
							}
						},
					),
					p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-stop-val", ed.T("particles3d.value"), 86,
						func() float64 {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := floatCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									return float64((*r)[idx].Value)
								}
							}
							return 0
						},
						func(v float64) {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := floatCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									_, err := ed.SetParticles3DFloatStop(kind, idx, (*r)[idx].T, float32(v))
									ed.report(err)
								}
							}
						},
					),
				)
			}
		} else if cfg != nil {
			if ref, err := colorCurve3DRef(cfg, kind); err == nil && sel >= 0 && sel < len(*ref) {
				row = append(row,
					p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-stop-t", "T", 76,
						func() float64 {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := colorCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									return float64((*r)[idx].T)
								}
							}
							return 0
						},
						func(v float64) {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := colorCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									_, err := ed.SetParticles3DColorStop(kind, idx, float32(v), (*r)[idx].Color)
									ed.report(err)
								}
							}
						},
					),
					p3dTextFieldCompact(cx, ed, cfgRev, disabled, "particles3d-stop-color", ed.T("particles.colorHex"), "", 112,
						func() string {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := colorCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									return formatParticleHexColor((*r)[idx].Color)
								}
							}
							return ""
						},
						func(txt string) {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c == nil {
								return
							}
							r, err := colorCurve3DRef(c, kind)
							if err != nil || idx < 0 || idx >= len(*r) {
								return
							}
							col, err := parseParticleHexColor(txt)
							if err != nil {
								ed.report(err)
								return
							}
							_, err = ed.SetParticles3DColorStop(kind, idx, (*r)[idx].T, col)
							ed.report(err)
						},
					),
					p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-stop-alpha", ed.T("particles.curveAlpha"), 72,
						func() float64 {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c != nil {
								if r, err := colorCurve3DRef(c, kind); err == nil && idx >= 0 && idx < len(*r) {
									return math.Round(float64(uint32((*r)[idx].Color)&0xff)/255.0*100) / 100
								}
							}
							return 1
						},
						func(v float64) {
							c := activeCfg()
							idx := ed.Particles3DSelectedStop()
							if c == nil {
								return
							}
							r, err := colorCurve3DRef(c, kind)
							if err != nil || idx < 0 || idx >= len(*r) {
								return
							}
							a := uint32(clamp01f32(float32(v))*255 + 0.5)
							col := ((*r)[idx].Color & 0xffffff00) | core.Color(a)
							_, err = ed.SetParticles3DColorStop(kind, idx, (*r)[idx].T, col)
							ed.report(err)
						},
					),
				)
			}
		}

		return core.View{
			Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 6},
			Children: row,
		}
	})

	return core.View{
		TestID: "particles3d-curves-section",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.curves")),
			curveTabs,
			curveCanvas,
			stopControls,
		},
	}
}

func drawParticles3DCurveCanvas(d *core.Drawing, size core.Size, pal theme.Palette, ed *Editor) {
	if d == nil || ed == nil || ed.particles3D == nil {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if w <= 24 || h <= 24 {
		return
	}
	const padX, padY = float32(12), float32(12)
	innerW := w - 2*padX
	innerH := h - 2*padY
	kind := ed.Particles3DActiveCurve()
	cfg := ed.particles3DActiveTargetReadOnly()
	if cfg == nil {
		return
	}
	sel := ed.Particles3DSelectedStop()

	d.Save()
	if isParticles3DColorCurve(kind) {
		ref, err := colorCurve3DRef(cfg, kind)
		if err != nil {
			d.Restore()
			return
		}
		curve := *ref
		const steps = 64
		segW := innerW/steps + 0.5
		barH := max(innerH-18, 24)
		for i := range steps {
			t := (float32(i) + 0.5) / steps
			col := pal.TextPrimary
			if len(curve) > 0 {
				col = curve.At(t)
			}
			d.SetFillColor(col)
			d.FillRect(padX+float32(i)*(innerW/steps), padY, segW, barH)
		}
		d.SetStrokeColor(pal.LineRaised).SetLineWidth(1)
		d.BeginPath().Rect(padX, padY, innerW, barH).Stroke()
		stopY := padY + barH + 10
		for i, s := range curve {
			sx := padX + clamp01f32(s.T)*innerW
			r := float32(5)
			stroke := pal.TextPrimary
			if i == sel {
				r = 6.5
				stroke = pal.Warning.Fg
			}
			d.SetFillColor(s.Color | 0xff)
			d.BeginPath().Arc(sx, stopY, r, 0, float32(2*math.Pi), false).Fill()
			d.SetStrokeColor(stroke).SetLineWidth(1.5)
			d.BeginPath().Arc(sx, stopY, r, 0, float32(2*math.Pi), false).Stroke()
		}
		d.Restore()
		return
	}

	ref, err := floatCurve3DRef(cfg, kind)
	if err != nil {
		d.Restore()
		return
	}
	curve := *ref
	minY, maxY := curve3DYBounds(kind, curve)
	if ed.particles3D.curveDrag.active && ed.particles3D.curveDrag.kind == kind && ed.particles3D.curveDrag.maxY > ed.particles3D.curveDrag.minY {
		minY, maxY = ed.particles3D.curveDrag.minY, ed.particles3D.curveDrag.maxY
	}
	spanY := max(maxY-minY, 1e-4)

	// Grid.
	d.SetStrokeColor(ui.Alpha(pal.TextFaint, 0.22)).SetLineWidth(1)
	d.BeginPath()
	for g := range 5 {
		gx := padX + float32(g)/4*innerW
		d.MoveTo(gx, padY).LineTo(gx, h-padY)
	}
	for g := range 3 {
		gy := padY + float32(g)/2*innerH
		d.MoveTo(padX, gy).LineTo(w-padX, gy)
	}
	d.Stroke()

	// Evaluated curve polyline.
	d.SetStrokeColor(pal.Accent.Fg).SetLineWidth(2)
	d.BeginPath()
	const samples = 48
	for i := 0; i <= samples; i++ {
		t := float32(i) / samples
		val := curve.At(t)
		if len(curve) == 0 && (kind == Particles3DCurveRotation || kind == Particles3DCurveRotationMax || kind == Particles3DCurveOrbit || kind == Particles3DCurveRadial || kind == Particles3DCurveTangential || kind == Particles3DCurveDamping) {
			val = 0
		}
		x := padX + t*innerW
		y := padY + (1-(val-minY)/spanY)*innerH
		if i == 0 {
			d.MoveTo(x, y)
		} else {
			d.LineTo(x, y)
		}
	}
	d.Stroke()

	// Stop handles.
	for i, s := range curve {
		sx := padX + clamp01f32(s.T)*innerW
		sy := padY + (1-(s.Value-minY)/spanY)*innerH
		r := float32(4.5)
		fill := pal.TextPrimary
		if i == sel {
			r = 6
			fill = pal.Warning.Fg
		}
		d.SetFillColor(fill)
		d.BeginPath().Arc(sx, sy, r, 0, float32(2*math.Pi), false).Fill()
		d.SetStrokeColor(pal.Bg).SetLineWidth(1.5)
		d.BeginPath().Arc(sx, sy, r, 0, float32(2*math.Pi), false).Stroke()
	}
	d.Restore()
}

// ---- Visual Burst Timeline Editor ----

func particles3DBurstEditorView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], cfgRev, openGenMemo *core.Memo[uint64], disabled func() bool) core.Node {
	burstRev := core.NewSignal(cx, uint64(0))
	bump := func() { burstRev.Set(burstRev.GetUntracked() + 1) }

	const padX = float32(12)
	timelineW := func() float32 {
		if ed.particles3D != nil && ed.particles3D.burstSize.Width > 32 {
			return float32(ed.particles3D.burstSize.Width)
		}
		return 360
	}
	pxToSec := func(px float32) float64 {
		w := timelineW()
		u := clamp01f32((px - padX) / max(w-2*padX, 1))
		return float64(u) * ed.Particles3DDuration().Seconds()
	}

	burstCanvas := core.View{
		TestID: "particles3d-burst-timeline",
		StyleFunc: func() core.Style {
			curPal := ed.Palette(cx)
			return core.Style{
				Width:        core.Pct(100),
				Height:       core.Pt(56),
				Background:   curPal.Viewport,
				CornerRadius: 6,
				BorderWidth:  1,
				BorderColor:  curPal.LineRaised,
				Overflow:     core.Hidden,
			}
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if disabled() || ev.Button != core.MouseButtonLeft || ed.particles3D == nil {
				return
			}
			w := timelineW()
			durSec := max(ed.Particles3DDuration().Seconds(), 0.1)
			px := float32(ev.Position.X)
			bestIdx := -1
			bestDist := float32(12)
			for i, b := range ed.particles3D.bursts {
				bx := padX + clamp01f32(float32(b.Time.Seconds()/durSec))*max(w-2*padX, 1)
				if dist := float32(math.Abs(float64(px - bx))); dist <= bestDist {
					bestDist = dist
					bestIdx = i
				}
			}
			if bestIdx >= 0 {
				_ = ed.BeginParticles3DBurstDrag(bestIdx)
				bump()
				return
			}
			sec := math.Round(pxToSec(px)*100) / 100
			if err := ed.AddParticles3DBurst(particles.Burst{
				Time:     durationOfSeconds(sec),
				Count:    16,
				Cycles:   1,
				Interval: 500 * time.Millisecond,
			}); err == nil {
				bump()
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if ed.particles3D == nil || !ed.particles3D.burstDrag.active {
				return
			}
			if ev.PressedButton == core.MouseButtonNone {
				_ = ed.EndParticles3DBurstDrag()
				bump()
				return
			}
			_ = ed.UpdateParticles3DBurstDrag(pxToSec(float32(ev.Position.X)))
			bump()
		},
		OnMouseUp: func(ev core.MouseButtonEvent) {
			if ev.Button == core.MouseButtonLeft && ed.particles3D != nil && ed.particles3D.burstDrag.active {
				_ = ed.EndParticles3DBurstDrag()
				bump()
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_ = rev.Get()
					_ = burstRev.Get()
					return ed.particles3D != nil && ed.particles3D.burstDrag.active
				},
				Then: func(cx *core.Scope) core.Node {
					cx.OnKey("escape", func() {
						if ed.CancelParticles3DBurstDrag() {
							bump()
							ed.notify()
						}
					})
					return core.View{PointerEvents: core.PointerEventsNone}
				},
			},
			core.Canvas{
				TestID: "particles3d-burst-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = rev.Get()
					_ = burstRev.Get()
					if ed.particles3D != nil {
						ed.particles3D.burstSize = size
					}
					drawParticles3DBurstTimeline(d, size, ed.Palette(cx), ed)
				},
			},
		},
	}

	listKey := core.NewMemo(cx, func() string {
		gen := openGenMemo.Get()
		_ = cfgRev.Get()
		n := 0
		if ed.particles3D != nil {
			n = len(ed.particles3D.bursts)
		}
		return fmt.Sprintf("%d:%d", gen, n)
	})

	burstTable := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = listKey.Get()
		n := 0
		if ed.particles3D != nil {
			n = len(ed.particles3D.bursts)
		}
		rows := make([]core.Node, 0, n+1)
		for i := range n {
			idx := i
			rows = append(rows, core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 6},
				Children: []core.Node{
					p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-burst-time-%d", idx), ed.T("particles.burstTime"), 78,
						func() float64 {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return 0
							}
							return ed.particles3D.bursts[idx].Time.Seconds()
						},
						func(v float64) {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return
							}
							b := ed.particles3D.bursts[idx]
							b.Time = durationOfSeconds(v)
							ed.report(ed.SetParticles3DBurst(idx, b))
						},
					),
					p3dIntFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-burst-count-%d", idx), ed.T("particles.burstCount"), 74,
						func() int {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return 0
							}
							return ed.particles3D.bursts[idx].Count
						},
						func(v int) {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return
							}
							b := ed.particles3D.bursts[idx]
							b.Count = v
							ed.report(ed.SetParticles3DBurst(idx, b))
						},
					),
					p3dIntFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-burst-cycles-%d", idx), ed.T("particles.burstCycles"), 68,
						func() int {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return 1
							}
							return ed.particles3D.bursts[idx].Cycles
						},
						func(v int) {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return
							}
							b := ed.particles3D.bursts[idx]
							b.Cycles = v
							ed.report(ed.SetParticles3DBurst(idx, b))
						},
					),
					p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-burst-interval-%d", idx), ed.T("particles.burstInterval"), 82,
						func() float64 {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return 0
							}
							return ed.particles3D.bursts[idx].Interval.Seconds()
						},
						func(v float64) {
							if ed.particles3D == nil || idx >= len(ed.particles3D.bursts) {
								return
							}
							b := ed.particles3D.bursts[idx]
							b.Interval = durationOfSeconds(v)
							ed.report(ed.SetParticles3DBurst(idx, b))
						},
					),
					p3dButton(cx, ed, countedID(fmt.Sprintf("particles3d-burst-remove-%d", idx), len(ed.particles3D.bursts)), func() string {
						return ed.T("particles.remove")
					}, false, disabled, func() {
						ed.report(ed.RemoveParticles3DBurst(idx))
					}),
				},
			})
		}
		rows = append(rows, p3dButton(cx, ed, "particles3d-burst-add", func() string {
			return ed.T("particles.addBurst")
		}, false, disabled, func() {
			ed.report(ed.AddParticles3DBurst(particles.Burst{
				Time:     0,
				Count:    16,
				Cycles:   1,
				Interval: 500 * time.Millisecond,
			}))
		}))
		return core.View{Style: core.Style{Gap: 6}, Children: rows}
	})

	return core.View{
		TestID: "particles3d-bursts-section",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.bursts")),
			burstCanvas,
			burstTable,
		},
	}
}

func drawParticles3DBurstTimeline(d *core.Drawing, size core.Size, pal theme.Palette, ed *Editor) {
	if d == nil || ed == nil || ed.particles3D == nil {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if w <= 24 || h <= 16 {
		return
	}
	const padX = float32(12)
	innerW := w - 2*padX
	durSec := max(ed.Particles3DDuration().Seconds(), 0.1)
	axisY := h * 0.62

	d.Save()
	// Time axis & ticks.
	d.SetStrokeColor(pal.LineRaised).SetLineWidth(1.5)
	d.BeginPath().MoveTo(padX, axisY).LineTo(w-padX, axisY).Stroke()
	d.SetStrokeColor(ui.Alpha(pal.TextFaint, 0.35)).SetLineWidth(1)
	d.BeginPath()
	for i := range 7 {
		tx := padX + float32(i)/6*innerW
		d.MoveTo(tx, 6).LineTo(tx, axisY)
	}
	d.Stroke()

	// Playhead indicator.
	playU := clamp01f32(float32(ed.particles3D.elapsed.Seconds() / durSec))
	playX := padX + playU*innerW
	d.SetStrokeColor(ui.Alpha(pal.Accent.Fg, 0.7)).SetLineWidth(1.5)
	d.BeginPath().MoveTo(playX, 4).LineTo(playX, h-4).Stroke()

	// Burst markers + cycle ticks.
	sel := ed.particles3D.selectedBurst
	for i, b := range ed.particles3D.bursts {
		startSec := b.Time.Seconds()
		u := clamp01f32(float32(startSec / durSec))
		bx := padX + u*innerW

		// Subsequent cycle ticks.
		if b.Interval > 0 {
			ivSec := max(b.Interval.Seconds(), minParticles3DBurstInterval.Seconds())
			maxC := b.Cycles
			if maxC <= 0 {
				maxC = min(int(durSec/ivSec)+1, 32)
			}
			d.SetStrokeColor(ui.Alpha(pal.Warning.Fg, 0.45)).SetLineWidth(1.5)
			for k := 1; k < maxC && k < 32; k++ {
				tSec := startSec + float64(k)*ivSec
				if tSec > durSec {
					break
				}
				cx := padX + clamp01f32(float32(tSec/durSec))*innerW
				d.BeginPath().MoveTo(cx, axisY-5).LineTo(cx, axisY+5).Stroke()
			}
		}

		fill := pal.Warning.Fg
		r := float32(5.5)
		if i == sel {
			fill = pal.Accent.Fg
			r = 7
		}
		d.SetFillColor(fill)
		d.BeginPath().MoveTo(bx, axisY-r).LineTo(bx+r, axisY).LineTo(bx, axisY+r).LineTo(bx-r, axisY).ClosePath().Fill()
		d.SetStrokeColor(pal.Bg).SetLineWidth(1.2)
		d.BeginPath().MoveTo(bx, axisY-r).LineTo(bx+r, axisY).LineTo(bx, axisY+r).LineTo(bx-r, axisY).ClosePath().Stroke()
	}
	d.Restore()
}

// ---- Structured Inspector Sections ----

func particles3DShapeSectionView(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	activeCfg := func() particles.Emitter3DConfig {
		if c := ed.particles3DActiveTargetReadOnly(); c != nil {
			return *c
		}
		return particles.Emitter3DConfig{}
	}
	cfg := activeCfg()
	shapeKind := cfg.Shape.String()

	generalRow := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-simulation", ed.T("particles3d.simulation"), 96,
				[]ui.Option[string]{
					{Value: "cpu", Label: "cpu"},
					{Value: "gpu", Label: "gpu"},
				},
				func() string {
					if s := activeCfg().Simulation; s == particles.SimulationGPU {
						return "gpu"
					}
					return "cpu"
				},
				func(v string) { ed.report(ed.SetParticles3DSimulation(v)) },
			),
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-space", ed.T("particles.space"), 96,
				[]ui.Option[string]{
					{Value: "world", Label: ed.T("particles.spaceWorld")},
					{Value: "local", Label: ed.T("particles.spaceLocal")},
				},
				func() string { return activeCfg().Space.String() },
				func(v string) {
					if v == "local" {
						ed.report(ed.SetParticles3DSpace(particles.SpaceLocal))
					} else {
						ed.report(ed.SetParticles3DSpace(particles.SpaceWorld))
					}
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-rate", ed.T("particles.rate"), 84,
				func() float64 { return float64(activeCfg().Rate) },
				func(v float64) { ed.report(ed.SetParticles3DRate(float32(v))) },
			),
			p3dIntFieldCompact(cx, ed, cfgRev, disabled, "particles3d-max-particles", ed.T("particles.maxParticles"), 92,
				func() int { return activeCfg().MaxParticles },
				func(v int) { ed.report(ed.SetParticles3DMaxParticles(v)) },
			),
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-overflow", ed.T("particles3d.overflow"), 104,
				[]ui.Option[string]{
					{Value: "drop", Label: "drop"},
					{Value: "killOldest", Label: "killOldest"},
				},
				func() string { return activeCfg().Overflow.String() },
				func(v string) {
					if v == "killOldest" {
						ed.report(ed.SetParticles3DOverflow(particles.OverflowKillOldest))
					} else {
						ed.report(ed.SetParticles3DOverflow(particles.OverflowDrop))
					}
				},
			),
		},
	}

	if cfg.Simulation == particles.SimulationGPU {
		generalRow.Children = append(generalRow.Children,
			p3dIntFieldCompact(cx, ed, cfgRev, disabled, "particles3d-fallback-max", ed.T("particles3d.fallbackMax"), 108,
				func() int { return activeCfg().FallbackMaxParticles },
				func(v int) { ed.report(ed.SetParticles3DFallbackMaxParticles(v)) },
			),
		)
	}

	shapeChildren := []core.Node{
		p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-shape-kind", ed.T("particles.shape"), 114,
			[]ui.Option[string]{
				{Value: "point", Label: "point"},
				{Value: "sphere", Label: "sphere"},
				{Value: "hemisphere", Label: "hemisphere"},
				{Value: "box", Label: "box"},
				{Value: "cone", Label: "cone"},
				{Value: "ring", Label: "ring"},
				{Value: "points", Label: "points"},
				{Value: "mesh", Label: "mesh"},
			},
			func() string { return activeCfg().Shape.String() },
			func(kind string) {
				c := activeCfg()
				r := c.Shape.Radius()
				if r <= 0 {
					r = 0.6
				}
				ang := c.Shape.Angle()
				if ang <= 0 {
					ang = 0.4
				}
				w, h, d := c.Shape.Width(), c.Shape.Height(), c.Shape.Depth()
				if w <= 0 {
					w = 1
				}
				if h <= 0 {
					h = 1
				}
				if d <= 0 {
					d = 1
				}
				ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(c.Shape, kind, r, ang, c.Shape.ConeLength(), w, h, d)))
			},
		),
	}

	switch shapeKind {
	case "sphere", "hemisphere":
		shapeChildren = append(shapeChildren,
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-radius", ed.T("particles.radius"), 82,
				func() float64 { return float64(activeCfg().Shape.Radius()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, shapeKind, float32(v), 0, 0, 0, 0, 0)))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-thickness", ed.T("particles3d.thickness"), 82,
				func() float64 { return float64(activeCfg().Shape.ThicknessValue()) },
				func(v float64) {
					s := activeCfg().Shape.Thickness(clamp01f32(float32(v)))
					ed.report(ed.SetParticles3DShape(s))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-arc", ed.T("particles3d.arc"), 82,
				func() float64 { return float64(activeCfg().Shape.ArcAngle()) },
				func(v float64) {
					s := activeCfg().Shape.Arc(clampFloat32(float32(v), 0, particles3DMaxArc))
					ed.report(ed.SetParticles3DShape(s))
				},
			),
		)
	case "ring":
		shapeChildren = append(shapeChildren,
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-radius", ed.T("particles.radius"), 82,
				func() float64 { return float64(activeCfg().Shape.Radius()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "ring", float32(v), 0, 0, 0, 0, 0)))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-arc", ed.T("particles3d.arc"), 82,
				func() float64 { return float64(activeCfg().Shape.ArcAngle()) },
				func(v float64) {
					s := activeCfg().Shape.Arc(clampFloat32(float32(v), 0, particles3DMaxArc))
					ed.report(ed.SetParticles3DShape(s))
				},
			),
		)
	case "cone":
		shapeChildren = append(shapeChildren,
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-radius", ed.T("particles.radius"), 82,
				func() float64 { return float64(activeCfg().Shape.Radius()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "cone", float32(v), s.Angle(), s.ConeLength(), 0, 0, 0)))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-angle", ed.T("particles3d.angle"), 82,
				func() float64 { return float64(activeCfg().Shape.Angle()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "cone", s.Radius(), float32(v), s.ConeLength(), 0, 0, 0)))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-length", ed.T("particles3d.length"), 82,
				func() float64 { return float64(activeCfg().Shape.ConeLength()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "cone", s.Radius(), s.Angle(), float32(v), 0, 0, 0)))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-arc", ed.T("particles3d.arc"), 82,
				func() float64 { return float64(activeCfg().Shape.ArcAngle()) },
				func(v float64) {
					s := activeCfg().Shape.Arc(clampFloat32(float32(v), 0, particles3DMaxArc))
					ed.report(ed.SetParticles3DShape(s))
				},
			),
		)
	case "box":
		shapeChildren = append(shapeChildren,
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-width", ed.T("particles.width"), 78,
				func() float64 { return float64(activeCfg().Shape.Width()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "box", 0, 0, 0, float32(v), s.Height(), s.Depth())))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-height", ed.T("particles.height"), 78,
				func() float64 { return float64(activeCfg().Shape.Height()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "box", 0, 0, 0, s.Width(), float32(v), s.Depth())))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-depth", ed.T("particles3d.depth"), 78,
				func() float64 { return float64(activeCfg().Shape.Depth()) },
				func(v float64) {
					s := activeCfg().Shape
					ed.report(ed.SetParticles3DShape(rebuildShape3DWithParams(s, "box", 0, 0, 0, s.Width(), s.Height(), float32(v))))
				},
			),
		)
	case "mesh":
		shapeChildren = append(shapeChildren,
			p3dTextFieldCompact(cx, ed, cfgRev, disabled, "particles3d-shape-meshpath", ed.T("particles3d.meshPath"), "models/emitter.glb", 180,
				func() string { return activeCfg().Shape.MeshPath() },
				func(v string) {
					cur := activeCfg().Shape
					s := particles.MeshShape3D(strings.TrimSpace(v), cur.Surface())
					s.Offset = cur.Offset
					s.Rotation = cur.Rotation
					s.Scale = cur.Scale
					ed.report(ed.SetParticles3DShape(s))
				},
			),
		)
	}

	dirRow := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-dir-mode", ed.T("particles3d.dirMode"), 116,
				[]ui.Option[string]{
					{Value: "fixed", Label: "fixed"},
					{Value: "shapeNormal", Label: "shapeNormal"},
				},
				func() string { return activeCfg().DirectionMode.String() },
				func(v string) {
					if v == "shapeNormal" {
						ed.report(ed.SetParticles3DDirectionMode(particles.DirectionModeShapeNormal))
					} else {
						ed.report(ed.SetParticles3DDirectionMode(particles.DirectionModeFixed))
					}
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-spherize", ed.T("particles3d.spherize"), 78,
				func() float64 { return float64(activeCfg().Spherize) },
				func(v float64) { ed.report(ed.SetParticles3DSpherize(float32(v))) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-rand-dir", ed.T("particles3d.randDir"), 84,
				func() float64 { return float64(activeCfg().RandomizeDirection) },
				func(v float64) { ed.report(ed.SetParticles3DRandomizeDirection(float32(v))) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-dir-x", "Dir X", 66,
				func() float64 { return float64(activeCfg().Direction.X) },
				func(v float64) {
					d := activeCfg().Direction
					d.X = float32(v)
					ed.report(ed.SetParticles3DDirection(d))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-dir-y", "Dir Y", 66,
				func() float64 { return float64(activeCfg().Direction.Y) },
				func(v float64) {
					d := activeCfg().Direction
					d.Y = float32(v)
					ed.report(ed.SetParticles3DDirection(d))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-dir-z", "Dir Z", 66,
				func() float64 { return float64(activeCfg().Direction.Z) },
				func(v float64) {
					d := activeCfg().Direction
					d.Z = float32(v)
					ed.report(ed.SetParticles3DDirection(d))
				},
			),
		},
	}

	return core.View{
		TestID: "particles3d-shape-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.emission")),
			generalRow,
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.shape")),
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8}, Children: shapeChildren},
			dirRow,
		},
	}
}

func particles3DMotionSectionView(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	activeCfg := func() particles.Emitter3DConfig {
		if c := ed.particles3DActiveTargetReadOnly(); c != nil {
			return *c
		}
		return particles.Emitter3DConfig{}
	}

	row1 := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-life-min", ed.T("particles.lifeMin"), 86,
				func() float64 { return activeCfg().LifetimeMin.Seconds() },
				func(v float64) { ed.report(ed.SetParticles3DLifetime(durationOfSeconds(v), activeCfg().LifetimeMax)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-life-max", ed.T("particles.lifeMax"), 86,
				func() float64 { return activeCfg().LifetimeMax.Seconds() },
				func(v float64) { ed.report(ed.SetParticles3DLifetime(activeCfg().LifetimeMin, durationOfSeconds(v))) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-speed-min", ed.T("particles.speedMin"), 82,
				func() float64 { return float64(activeCfg().SpeedMin) },
				func(v float64) { ed.report(ed.SetParticles3DSpeed(float32(v), activeCfg().SpeedMax)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-speed-max", ed.T("particles.speedMax"), 82,
				func() float64 { return float64(activeCfg().SpeedMax) },
				func(v float64) { ed.report(ed.SetParticles3DSpeed(activeCfg().SpeedMin, float32(v))) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-spread", ed.T("particles3d.spread"), 82,
				func() float64 { return float64(activeCfg().Spread) },
				func(v float64) { ed.report(ed.SetParticles3DSpread(float32(v))) },
			),
		},
	}

	row2 := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-size-min", ed.T("particles3d.sizeMin"), 82,
				func() float64 { return float64(activeCfg().SizeMin) },
				func(v float64) { ed.report(ed.SetParticles3DSize(float32(v), activeCfg().SizeMax)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-size-max", ed.T("particles3d.sizeMax"), 82,
				func() float64 { return float64(activeCfg().SizeMax) },
				func(v float64) { ed.report(ed.SetParticles3DSize(activeCfg().SizeMin, float32(v))) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-init-rot-min", ed.T("particles.initRotMin"), 86,
				func() float64 { return float64(activeCfg().InitialRotationMin) },
				func(v float64) {
					ed.report(ed.SetParticles3DInitialRotation(float32(v), activeCfg().InitialRotationMax))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-init-rot-max", ed.T("particles.initRotMax"), 86,
				func() float64 { return float64(activeCfg().InitialRotationMax) },
				func(v float64) {
					ed.report(ed.SetParticles3DInitialRotation(activeCfg().InitialRotationMin, float32(v)))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-rot-spd-min", ed.T("particles.rotSpdMin"), 86,
				func() float64 { return float64(activeCfg().RotationSpeedMin) },
				func(v float64) { ed.report(ed.SetParticles3DRotationSpeed(float32(v), activeCfg().RotationSpeedMax)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-rot-spd-max", ed.T("particles.rotSpdMax"), 86,
				func() float64 { return float64(activeCfg().RotationSpeedMax) },
				func(v float64) { ed.report(ed.SetParticles3DRotationSpeed(activeCfg().RotationSpeedMin, float32(v))) },
			),
			ui.Checkbox{
				TestID:   "particles3d-align-vel",
				Text:     ed.T("particles3d.alignToVelocity"),
				Label:    ed.T("particles3d.alignToVelocity"),
				Disabled: disabled,
				Checked:  func() bool { _ = cfgRev.Get(); return activeCfg().AlignToVelocity },
				OnChange: func(on bool) { ed.report(ed.SetParticles3DAlignToVelocity(on)) },
			},
		},
	}

	return core.View{
		TestID: "particles3d-motion-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.motion")),
			row1,
			row2,
		},
	}
}

func particles3DForcesSectionView(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	activeCfg := func() particles.Emitter3DConfig {
		if c := ed.particles3DActiveTargetReadOnly(); c != nil {
			return *c
		}
		return particles.Emitter3DConfig{}
	}
	cfg := activeCfg()

	forcesRow := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-grav-x", "Grav X", 72,
				func() float64 { return float64(activeCfg().Gravity.X) },
				func(v float64) { g := activeCfg().Gravity; g.X = float32(v); ed.report(ed.SetParticles3DGravity(g)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-grav-y", "Grav Y", 72,
				func() float64 { return float64(activeCfg().Gravity.Y) },
				func(v float64) { g := activeCfg().Gravity; g.Y = float32(v); ed.report(ed.SetParticles3DGravity(g)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-grav-z", "Grav Z", 72,
				func() float64 { return float64(activeCfg().Gravity.Z) },
				func(v float64) { g := activeCfg().Gravity; g.Z = float32(v); ed.report(ed.SetParticles3DGravity(g)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-drag", ed.T("particles3d.drag"), 72,
				func() float64 { return float64(activeCfg().Drag) },
				func(v float64) { ed.report(ed.SetParticles3DDrag(float32(v))) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-turb-strength", ed.T("particles3d.turbStrength"), 84,
				func() float64 { return float64(activeCfg().Turbulence.Strength) },
				func(v float64) {
					t := activeCfg().Turbulence
					t.Strength = float32(v)
					ed.report(ed.SetParticles3DTurbulence(t))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-turb-scale", ed.T("particles3d.turbScale"), 78,
				func() float64 { return float64(activeCfg().Turbulence.Scale) },
				func(v float64) {
					t := activeCfg().Turbulence
					t.Scale = float32(v)
					ed.report(ed.SetParticles3DTurbulence(t))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-turb-speed", ed.T("particles3d.turbSpeed"), 78,
				func() float64 { return float64(activeCfg().Turbulence.Speed) },
				func(v float64) {
					t := activeCfg().Turbulence
					t.Speed = float32(v)
					ed.report(ed.SetParticles3DTurbulence(t))
				},
			),
		},
	}

	// Attractors list.
	attNodes := make([]core.Node, 0, len(cfg.Attractors)+1)
	for i := range cfg.Attractors {
		idx := i
		attNodes = append(attNodes, core.View{
			Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 6},
			Children: []core.Node{
				p3dSelectField(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-att-kind-%d", idx), ed.T("particles3d.kind"), 96,
					[]ui.Option[string]{
						{Value: "sphere", Label: "sphere"},
						{Value: "box", Label: "box"},
						{Value: "vectorField", Label: "vectorField"},
					},
					func() string {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return "sphere"
						}
						return c.Attractors[idx].Kind.String()
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return
						}
						a := c.Attractors[idx]
						switch v {
						case "box":
							a.Kind = particles.Attractor3DBox
							if a.Size == (math3d.Vec3{}) {
								a.Size = math3d.Vec3{X: 2, Y: 2, Z: 2}
							}
							a.VectorField = nil
							a.Tightness = 0
						case "vectorField":
							a.Kind = particles.Attractor3DVectorField
						default:
							a.Kind = particles.Attractor3DSphere
							if a.Radius <= 0 {
								a.Radius = 2
							}
							a.VectorField = nil
							a.Tightness = 0
						}
						ed.report(ed.SetParticles3DAttractor(idx, a))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-att-strength-%d", idx), ed.T("particles3d.strength"), 76,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return 0
						}
						return float64(c.Attractors[idx].Strength)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return
						}
						a := c.Attractors[idx]
						a.Strength = float32(v)
						ed.report(ed.SetParticles3DAttractor(idx, a))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-att-radius-%d", idx), ed.T("particles.radius"), 72,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return 0
						}
						return float64(c.Attractors[idx].Radius)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return
						}
						a := c.Attractors[idx]
						a.Radius = float32(v)
						ed.report(ed.SetParticles3DAttractor(idx, a))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-att-y-%d", idx), "Pos Y", 68,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return 0
						}
						return float64(c.Attractors[idx].Position.Y)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Attractors) {
							return
						}
						a := c.Attractors[idx]
						a.Position.Y = float32(v)
						ed.report(ed.SetParticles3DAttractor(idx, a))
					},
				),
				p3dButton(cx, ed, countedID(fmt.Sprintf("particles3d-att-remove-%d", idx), len(cfg.Attractors)), func() string { return ed.T("particles.remove") }, false, disabled, func() {
					ed.report(ed.RemoveParticles3DAttractor(idx))
				}),
			},
		})
	}
	attNodes = append(attNodes, p3dButton(cx, ed, "particles3d-att-add", func() string { return ed.T("particles3d.addAttractor") }, false, disabled, func() {
		ed.report(ed.AddParticles3DAttractor(particles.SphereAttractor3D(math3d.Vec3{Y: 1.5}, 2.5, 4.0, 1.0)))
	}))

	// Colliders list.
	colNodes := make([]core.Node, 0, len(cfg.Colliders)+2)
	colNodes = append(colNodes, p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-coll-radius", ed.T("particles3d.collisionRadius"), 96,
		func() float64 { return float64(activeCfg().CollisionRadius) },
		func(v float64) { ed.report(ed.SetParticles3DCollisionRadius(float32(v))) },
	))
	for i := range cfg.Colliders {
		idx := i
		colNodes = append(colNodes, core.View{
			Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 6},
			Children: []core.Node{
				p3dSelectField(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-col-kind-%d", idx), ed.T("particles3d.kind"), 92,
					[]ui.Option[string]{
						{Value: "plane", Label: "plane"},
						{Value: "sphere", Label: "sphere"},
						{Value: "box", Label: "box"},
					},
					func() string {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return "plane"
						}
						return c.Colliders[idx].Kind.String()
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return
						}
						col := c.Colliders[idx]
						switch v {
						case "sphere":
							col.Kind = particles.Collider3DSphere
							if col.Radius <= 0 {
								col.Radius = 0.8
							}
						case "box":
							col.Kind = particles.Collider3DBox
							if col.Size == (math3d.Vec3{}) {
								col.Size = math3d.Vec3{X: 2, Y: 0.5, Z: 2}
							}
						default:
							col.Kind = particles.Collider3DPlane
							if col.Normal == (math3d.Vec3{}) {
								col.Normal = math3d.Vec3{Y: 1}
							}
						}
						col.SDF = nil
						col.HeightGrid = nil
						col.Scale = 0
						ed.report(ed.SetParticles3DCollider(idx, col))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-col-bounce-%d", idx), ed.T("particles.bounce"), 72,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return 0
						}
						return float64(c.Colliders[idx].Bounce)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return
						}
						col := c.Colliders[idx]
						col.Bounce = float32(v)
						ed.report(ed.SetParticles3DCollider(idx, col))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-col-friction-%d", idx), ed.T("particles.friction"), 72,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return 0
						}
						return float64(c.Colliders[idx].Friction)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return
						}
						col := c.Colliders[idx]
						col.Friction = clamp01f32(float32(v))
						ed.report(ed.SetParticles3DCollider(idx, col))
					},
				),
				p3dSelectField(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-col-mode-%d", idx), ed.T("particles.mode"), 88,
					[]ui.Option[string]{
						{Value: "bounce", Label: ed.T("particles.collideBounce")},
						{Value: "stop", Label: ed.T("particles.collideStop")},
						{Value: "stick", Label: ed.T("particles.collideStick")},
						{Value: "kill", Label: ed.T("particles.collideKill")},
					},
					func() string {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return "bounce"
						}
						col := c.Colliders[idx]
						if col.Mode != particles.CollideNone {
							return col.Mode.String()
						}
						if col.Kill {
							return "kill"
						}
						return "bounce"
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return
						}
						col := c.Colliders[idx]
						col.Kill = false
						switch v {
						case "stop":
							col.Mode = particles.CollideStop
						case "stick":
							col.Mode = particles.CollideStick
						case "kill":
							col.Mode = particles.CollideKill
						default:
							col.Mode = particles.CollideBounce
						}
						ed.report(ed.SetParticles3DCollider(idx, col))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-col-lifetime-loss-%d", idx), ed.T("particles.lifetimeLoss"), 72,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return 0
						}
						return float64(c.Colliders[idx].LifetimeLoss)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return
						}
						col := c.Colliders[idx]
						col.LifetimeLoss = clamp01f32(float32(v))
						ed.report(ed.SetParticles3DCollider(idx, col))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-col-min-kill-speed-%d", idx), ed.T("particles.minKillSpeed"), 72,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return 0
						}
						return float64(c.Colliders[idx].MinKillSpeed)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.Colliders) {
							return
						}
						col := c.Colliders[idx]
						if v < 0 {
							v = 0
						}
						col.MinKillSpeed = float32(v)
						ed.report(ed.SetParticles3DCollider(idx, col))
					},
				),
				p3dButton(cx, ed, countedID(fmt.Sprintf("particles3d-col-remove-%d", idx), len(cfg.Colliders)), func() string { return ed.T("particles.remove") }, false, disabled, func() {
					ed.report(ed.RemoveParticles3DCollider(idx))
				}),
			},
		})
	}
	colNodes = append(colNodes, p3dButton(cx, ed, "particles3d-col-add", func() string { return ed.T("particles3d.addCollider") }, false, disabled, func() {
		ed.report(ed.AddParticles3DCollider(particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3{Y: 1}, 0.5, 0.2)))
	}))

	return core.View{
		TestID: "particles3d-forces-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.forces")),
			forcesRow,
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.attractors")),
			core.View{Style: core.Style{Gap: 6}, Children: attNodes},
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.colliders")),
			core.View{Style: core.Style{Gap: 6}, Children: colNodes},
		},
	}
}

func particles3DRenderSectionView(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	activeCfg := func() particles.Emitter3DConfig {
		if c := ed.particles3DActiveTargetReadOnly(); c != nil {
			return *c
		}
		return particles.Emitter3DConfig{}
	}
	cfg := activeCfg()

	renderRow := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-billboard", ed.T("particles3d.billboard"), 108,
				[]ui.Option[string]{
					{Value: "spherical", Label: "spherical"},
					{Value: "cylindrical", Label: "cylindrical"},
					{Value: "stretched", Label: "stretched"},
				},
				func() string { return activeCfg().Billboard.String() },
				func(v string) {
					switch v {
					case "cylindrical":
						ed.report(ed.SetParticles3DBillboard(particles.BillboardCylindrical))
					case "stretched":
						ed.report(ed.SetParticles3DBillboard(particles.BillboardStretched))
					default:
						ed.report(ed.SetParticles3DBillboard(particles.BillboardSpherical))
					}
				},
			),
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-blend", ed.T("particles3d.blend"), 116,
				[]ui.Option[string]{
					{Value: "alpha", Label: "alpha"},
					{Value: "additive", Label: "additive"},
					{Value: "premultiplied", Label: "premultiplied"},
				},
				func() string { return activeCfg().Blend.String() },
				func(v string) {
					switch v {
					case "additive":
						ed.report(ed.SetParticles3DBlend(particles.BlendAdditive))
					case "premultiplied":
						ed.report(ed.SetParticles3DBlend(particles.BlendPremultiplied))
					default:
						ed.report(ed.SetParticles3DBlend(particles.BlendAlpha))
					}
				},
			),
			p3dTextFieldCompact(cx, ed, cfgRev, disabled, "particles3d-base-color", ed.T("particles.colorHex"), "", 110,
				func() string {
					c := activeCfg().Color
					if c == 0 {
						return ""
					}
					return formatParticleHexColor(c)
				},
				func(txt string) {
					if strings.TrimSpace(txt) == "" {
						ed.report(ed.SetParticles3DColor(0))
						return
					}
					col, err := parseParticleHexColor(txt)
					if err != nil {
						ed.report(err)
						return
					}
					ed.report(ed.SetParticles3DColor(col))
				},
			),
		},
	}
	if cfg.Billboard == particles.BillboardStretched {
		renderRow.Children = append(renderRow.Children,
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-stretch", ed.T("particles3d.stretchFactor"), 86,
				func() float64 { return float64(activeCfg().StretchFactor) },
				func(v float64) { ed.report(ed.SetParticles3DStretchFactor(float32(v))) },
			),
		)
	}

	flipbookRow := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8},
		Children: []core.Node{
			p3dIntFieldCompact(cx, ed, cfgRev, disabled, "particles3d-fb-cols", ed.T("particles3d.fbCols"), 70,
				func() int { return activeCfg().Flipbook.Columns },
				func(v int) { fb := activeCfg().Flipbook; fb.Columns = v; ed.report(ed.SetParticles3DFlipbook(fb)) },
			),
			p3dIntFieldCompact(cx, ed, cfgRev, disabled, "particles3d-fb-rows", ed.T("particles3d.fbRows"), 70,
				func() int { return activeCfg().Flipbook.Rows },
				func(v int) { fb := activeCfg().Flipbook; fb.Rows = v; ed.report(ed.SetParticles3DFlipbook(fb)) },
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-fb-fps", "FPS", 68,
				func() float64 { return float64(activeCfg().Flipbook.FPS) },
				func(v float64) {
					fb := activeCfg().Flipbook
					fb.FPS = float32(v)
					ed.report(ed.SetParticles3DFlipbook(fb))
				},
			),
			ui.Checkbox{
				TestID:   "particles3d-fb-loop",
				Text:     ed.T("particles3d.loop"),
				Label:    ed.T("particles3d.loop"),
				Disabled: disabled,
				Checked:  func() bool { _ = cfgRev.Get(); return activeCfg().Flipbook.Loop },
				OnChange: func(on bool) { fb := activeCfg().Flipbook; fb.Loop = on; ed.report(ed.SetParticles3DFlipbook(fb)) },
			},
			ui.Checkbox{
				TestID:   "particles3d-fb-rand",
				Text:     ed.T("particles3d.randomStart"),
				Label:    ed.T("particles3d.randomStart"),
				Disabled: disabled,
				Checked:  func() bool { _ = cfgRev.Get(); return activeCfg().Flipbook.RandomStart },
				OnChange: func(on bool) {
					fb := activeCfg().Flipbook
					fb.RandomStart = on
					ed.report(ed.SetParticles3DFlipbook(fb))
				},
			},
		},
	}

	trailNodes := []core.Node{
		ui.Checkbox{
			TestID:   "particles3d-trail-enabled",
			Text:     ed.T("particles.enableTrails"),
			Label:    ed.T("particles.enableTrails"),
			Disabled: disabled,
			Checked:  func() bool { _ = cfgRev.Get(); return activeCfg().Trail != nil },
			OnChange: func(on bool) { ed.report(ed.SetParticles3DTrailEnabled(on)) },
		},
	}
	if cfg.Trail != nil {
		trailNodes = append(trailNodes,
			p3dSelectField(cx, ed, cfgRev, disabled, "particles3d-trail-mode", ed.T("particles.mode"), 88,
				[]ui.Option[string]{
					{Value: "ribbon", Label: "ribbon"},
					{Value: "tube", Label: "tube"},
				},
				func() string {
					if tr := activeCfg().Trail; tr != nil {
						return tr.Mode.String()
					}
					return "ribbon"
				},
				func(v string) {
					tr := activeCfg().Trail
					if tr == nil {
						return
					}
					cp := *tr
					if v == "tube" {
						cp.Mode = particles.Trail3DTube
					} else {
						cp.Mode = particles.Trail3DRibbon
					}
					ed.report(ed.SetParticles3DTrail(&cp))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-trail-width", ed.T("particles.width"), 72,
				func() float64 {
					if tr := activeCfg().Trail; tr != nil {
						return float64(tr.Width)
					}
					return 0
				},
				func(v float64) {
					tr := activeCfg().Trail
					if tr == nil {
						return
					}
					cp := *tr
					cp.Width = float32(v)
					ed.report(ed.SetParticles3DTrail(&cp))
				},
			),
			p3dFloatFieldCompact(cx, ed, cfgRev, disabled, "particles3d-trail-life", ed.T("particles3d.trailLife"), 82,
				func() float64 {
					if tr := activeCfg().Trail; tr != nil {
						return tr.Lifetime.Seconds()
					}
					return 0
				},
				func(v float64) {
					tr := activeCfg().Trail
					if tr == nil {
						return
					}
					cp := *tr
					cp.Lifetime = durationOfSeconds(v)
					ed.report(ed.SetParticles3DTrail(&cp))
				},
			),
			p3dIntFieldCompact(cx, ed, cfgRev, disabled, "particles3d-trail-points", ed.T("particles3d.maxPoints"), 78,
				func() int {
					if tr := activeCfg().Trail; tr != nil {
						return tr.MaxPoints
					}
					return 0
				},
				func(v int) {
					tr := activeCfg().Trail
					if tr == nil {
						return
					}
					cp := *tr
					cp.MaxPoints = v
					ed.report(ed.SetParticles3DTrail(&cp))
				},
			),
		)
	}

	dpNodes := make([]core.Node, 0, len(cfg.DrawPasses)+1)
	for i := range cfg.DrawPasses {
		idx := i
		dpNodes = append(dpNodes, core.View{
			Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 6},
			Children: []core.Node{
				p3dSelectField(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-dp-kind-%d", idx), ed.T("particles3d.kind"), 82,
					[]ui.Option[string]{
						{Value: "quad", Label: "quad"},
						{Value: "mesh", Label: "mesh"},
						{Value: "trail", Label: "trail"},
					},
					func() string {
						c := activeCfg()
						if idx >= len(c.DrawPasses) {
							return "quad"
						}
						return c.DrawPasses[idx].Kind.String()
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.DrawPasses) {
							return
						}
						dp := c.DrawPasses[idx]
						switch v {
						case "mesh":
							dp.Kind = particles.DrawPass3DMesh
						case "trail":
							dp.Kind = particles.DrawPass3DTrail
						default:
							dp.Kind = particles.DrawPass3DQuad
						}
						ed.report(ed.SetParticles3DDrawPass(idx, dp))
					},
				),
				p3dTextFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-dp-mesh-%d", idx), ed.T("particles3d.meshPath"), "", 130,
					func() string {
						c := activeCfg()
						if idx >= len(c.DrawPasses) {
							return ""
						}
						return c.DrawPasses[idx].MeshPath
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.DrawPasses) {
							return
						}
						dp := c.DrawPasses[idx]
						dp.MeshPath = strings.TrimSpace(v)
						ed.report(ed.SetParticles3DDrawPass(idx, dp))
					},
				),
				p3dTextFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-dp-mat-%d", idx), ed.T("particles3d.material"), "", 130,
					func() string {
						c := activeCfg()
						if idx >= len(c.DrawPasses) {
							return ""
						}
						return c.DrawPasses[idx].Material
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.DrawPasses) {
							return
						}
						dp := c.DrawPasses[idx]
						dp.Material = strings.TrimSpace(v)
						ed.report(ed.SetParticles3DDrawPass(idx, dp))
					},
				),
				p3dButton(cx, ed, countedID(fmt.Sprintf("particles3d-dp-remove-%d", idx), len(cfg.DrawPasses)), func() string { return ed.T("particles.remove") }, false, disabled, func() {
					ed.report(ed.RemoveParticles3DDrawPass(idx))
				}),
			},
		})
	}
	dpNodes = append(dpNodes, p3dButton(cx, ed, "particles3d-dp-add", func() string { return ed.T("particles3d.addDrawPass") }, false, disabled, func() {
		ed.report(ed.AddParticles3DDrawPass(particles.DrawPass3D{Kind: particles.DrawPass3DQuad}))
	}))

	return core.View{
		TestID: "particles3d-render-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.render")),
			renderRow,
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.flipbook")),
			flipbookRow,
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.trail")),
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8}, Children: trailNodes},
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.drawPasses")),
			core.View{Style: core.Style{Gap: 6}, Children: dpNodes},
		},
	}
}

func particles3DSubEmittersSectionView(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool) core.Node {
	activeCfg := func() particles.Emitter3DConfig {
		if c := ed.particles3DActiveTargetReadOnly(); c != nil {
			return *c
		}
		return particles.Emitter3DConfig{}
	}
	cfg := activeCfg()

	rows := make([]core.Node, 0, len(cfg.SubEmitters)+2)
	rows = append(rows, p3dIntFieldCompact(cx, ed, cfgRev, disabled, "particles3d-max-total", ed.T("particles3d.maxTotal"), 116,
		func() int { return activeCfg().MaxTotalParticles },
		func(v int) { ed.report(ed.SetParticles3DMaxTotalParticles(v)) },
	))
	for i := range cfg.SubEmitters {
		idx := i
		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 6},
			Children: []core.Node{
				p3dSelectField(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-sub-mode-%d", idx), ed.T("particles.mode"), 102,
					[]ui.Option[string]{
						{Value: "atStart", Label: "atStart"},
						{Value: "atEnd", Label: "atEnd"},
						{Value: "atCollision", Label: "atCollision"},
						{Value: "constant", Label: "constant"},
					},
					func() string {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return "atEnd"
						}
						return c.SubEmitters[idx].Mode.String()
					},
					func(v string) {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return
						}
						r := c.SubEmitters[idx]
						mode := particles.SubEmitterAtStart
						switch v {
						case "atEnd":
							mode = particles.SubEmitterAtEnd
						case "atCollision":
							mode = particles.SubEmitterAtCollision
						case "constant":
							mode = particles.SubEmitterConstant
						}
						ed.report(ed.SetParticles3DSubEmitter(idx, mode, r.Amount, r.Frequency, r.InheritVelocity))
					},
				),
				p3dIntFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-sub-amount-%d", idx), ed.T("particles3d.amount"), 72,
					func() int {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return 1
						}
						return c.SubEmitters[idx].Amount
					},
					func(v int) {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return
						}
						r := c.SubEmitters[idx]
						ed.report(ed.SetParticles3DSubEmitter(idx, r.Mode, v, r.Frequency, r.InheritVelocity))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-sub-freq-%d", idx), ed.T("particles3d.frequency"), 76,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return 0
						}
						return float64(c.SubEmitters[idx].Frequency)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return
						}
						r := c.SubEmitters[idx]
						ed.report(ed.SetParticles3DSubEmitter(idx, r.Mode, r.Amount, float32(v), r.InheritVelocity))
					},
				),
				p3dFloatFieldCompact(cx, ed, cfgRev, disabled, fmt.Sprintf("particles3d-sub-inherit-%d", idx), ed.T("particles3d.inheritVel"), 82,
					func() float64 {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return 0
						}
						return float64(c.SubEmitters[idx].InheritVelocity)
					},
					func(v float64) {
						c := activeCfg()
						if idx >= len(c.SubEmitters) {
							return
						}
						r := c.SubEmitters[idx]
						ed.report(ed.SetParticles3DSubEmitter(idx, r.Mode, r.Amount, r.Frequency, float32(v)))
					},
				),
				p3dButton(cx, ed, fmt.Sprintf("particles3d-sub-edit-%d", idx), func() string { return ed.T("particles.editChild") }, false, disabled, func() {
					next := append(ed.Particles3DTargetPath(), idx)
					ed.report(ed.SetParticles3DTargetPath(next))
				}),
				p3dButton(cx, ed, countedID(fmt.Sprintf("particles3d-sub-remove-%d", idx), len(cfg.SubEmitters)), func() string { return ed.T("particles.remove") }, false, disabled, func() {
					ed.report(ed.RemoveParticles3DSubEmitter(idx))
				}),
			},
		})
	}
	rows = append(rows, p3dButton(cx, ed, "particles3d-sub-add", func() string { return ed.T("particles.addSubEmitter") }, false, disabled, func() {
		ed.report(ed.AddParticles3DSubEmitter(particles.SubEmitterRule3D{
			Mode:            particles.SubEmitterAtEnd,
			Amount:          6,
			InheritVelocity: 0.25,
			Config: particles.Emitter3DConfig{
				Shape:        particles.Sphere(0.15),
				MaxParticles: 64,
				LifetimeMin:  250 * time.Millisecond,
				LifetimeMax:  500 * time.Millisecond,
				SpeedMin:     1,
				SpeedMax:     2.5,
				Spread:       1.2,
				SizeMin:      0.08,
				SizeMax:      0.16,
				Seed:         2,
			},
		}))
	}))

	return core.View{
		TestID: "particles3d-subs-section",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			p3dSectionLabel(cx, ed, ed.T("particles3d.section.subs")),
			core.View{Style: core.Style{Gap: 6}, Children: rows},
		},
	}
}

// ---- Live-Themed Controls & Spec Input Helpers (Local Draft Signals Committed on Blur / Submit) ----

func p3dSectionLabel(cx *core.Scope, ed *Editor, text string) core.Node {
	return core.Text{
		Content: text,
		StyleFunc: func() core.Style {
			return core.Style{
				FontSize:      11,
				FontWeight:    core.FontWeightSemibold,
				LetterSpacing: 0.66,
				Color:         ed.Palette(cx).TextFaint,
				FlexShrink:    core.NoShrink,
			}
		},
	}
}

func p3dButton(cx *core.Scope, ed *Editor, testID string, textFunc func() string, primary bool, disabled func() bool, onPress func()) core.Node {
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
			p := ed.Palette(cx)
			bg := p.LineRaised
			if primary {
				bg = p.Accent.Fg
			}
			var op core.Opacity
			if disabled != nil && disabled() {
				op = core.Alpha(0.45)
			}
			return core.Style{
				Height:         core.Pt(28),
				Padding:        core.Symmetric(0, 12),
				CornerRadius:   8,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     bg,
				Opacity:        op,
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: textFunc,
				StyleFunc: func() core.Style {
					p := ed.Palette(cx)
					fg := p.TextSecondary
					weight := core.FontWeight(500)
					if primary {
						fg = p.Accent.OnFill
						weight = 600
					}
					return core.Style{FontSize: 12, FontWeight: weight, Color: fg}
				},
			},
		},
	}
}

func p3dInputStyle(pal theme.Palette) core.Style {
	return core.Style{
		Height:       core.Pt(26),
		Padding:      core.Symmetric(0, 6),
		FontFamily:   core.FontMonospace,
		FontSize:     11,
		Color:        pal.TextSecondary,
		Background:   pal.Raised,
		BorderWidth:  1,
		BorderColor:  pal.LineRaised,
		CornerRadius: 6,
		CaretColor:   pal.Accent.Edge,
		Focus:        &core.Style{BorderColor: pal.Accent.Edge},
		FocusVisible: pal.FocusRing(-2),
	}
}

func p3dFloatFieldCompact(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool, testID, label string, width core.Points, get func() float64, commit func(float64)) core.Node {
	formatVal := func(v float64) string {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return "0"
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	current := func() string { return formatVal(get()) }
	draft := core.NewSignal(cx, current())
	dirty := core.NewSignal(cx, false)
	synced := core.NewMemo(cx, func() struct {
		rev uint64
		val string
	} {
		return struct {
			rev uint64
			val string
		}{cfgRev.Get(), current()}
	})
	cx.Effect(func() {
		cur := synced.Get().val
		cx.Untrack(func() {
			draft.Set(cur)
			dirty.Set(false)
		})
	})

	doCommit := func() {
		if !dirty.GetUntracked() {
			return
		}
		dirty.Set(false)
		txt := strings.TrimSpace(draft.GetUntracked())
		if txt == "" {
			draft.Set(current())
			return
		}
		v, err := strconv.ParseFloat(txt, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			draft.Set(current())
			return
		}
		commit(v)
	}

	in := specInputField(cx, ed, ui.Input{
		TestID:   testID,
		Label:    label,
		Disabled: disabled,
		StyleFunc: func() core.Style {
			return p3dInputStyle(ed.Palette(cx))
		},
		Value: func() string {
			_ = cfgRev.Get()
			if dirty.Get() {
				return draft.Get()
			}
			return current()
		},
		OnFocus: func() {
			if !dirty.GetUntracked() {
				draft.Set(current())
			}
		},
		OnChange: func(next string) {
			draft.Set(next)
			dirty.Set(true)
		},
		OnSubmit: func(next string) {
			draft.Set(next)
			dirty.Set(true)
			doCommit()
		},
		OnBlur: func() {
			doCommit()
		},
	})
	return core.View{
		Style: core.Style{Width: core.Pt(width), Gap: 2},
		Children: []core.Node{
			core.Text{
				Content: label,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 10, Color: ed.Palette(cx).TextMuted}
				},
			},
			in,
		},
	}
}

func p3dIntFieldCompact(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool, testID, label string, width core.Points, get func() int, commit func(int)) core.Node {
	return p3dFloatFieldCompact(cx, ed, cfgRev, disabled, testID, label, width,
		func() float64 { return float64(get()) },
		func(v float64) { commit(int(math.Round(v))) },
	)
}

func p3dUint64FieldCompact(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool, testID, label string, width core.Points, get func() uint64, commit func(uint64)) core.Node {
	current := func() string { return strconv.FormatUint(get(), 10) }
	draft := core.NewSignal(cx, current())
	dirty := core.NewSignal(cx, false)
	synced := core.NewMemo(cx, func() struct {
		rev uint64
		val string
	} {
		return struct {
			rev uint64
			val string
		}{cfgRev.Get(), current()}
	})
	cx.Effect(func() {
		cur := synced.Get().val
		cx.Untrack(func() {
			draft.Set(cur)
			dirty.Set(false)
		})
	})

	doCommit := func() {
		if !dirty.GetUntracked() {
			return
		}
		dirty.Set(false)
		txt := strings.TrimSpace(draft.GetUntracked())
		if txt == "" {
			draft.Set(current())
			return
		}
		v, err := strconv.ParseUint(txt, 10, 64)
		if err != nil {
			draft.Set(current())
			return
		}
		commit(v)
	}

	in := specInputField(cx, ed, ui.Input{
		TestID:   testID,
		Label:    label,
		Disabled: disabled,
		StyleFunc: func() core.Style {
			return p3dInputStyle(ed.Palette(cx))
		},
		Value: func() string {
			_ = cfgRev.Get()
			if dirty.Get() {
				return draft.Get()
			}
			return current()
		},
		OnFocus: func() {
			if !dirty.GetUntracked() {
				draft.Set(current())
			}
		},
		OnChange: func(next string) {
			draft.Set(next)
			dirty.Set(true)
		},
		OnSubmit: func(next string) {
			draft.Set(next)
			dirty.Set(true)
			doCommit()
		},
		OnBlur: func() {
			doCommit()
		},
	})
	return core.View{
		Style: core.Style{Width: core.Pt(width), Gap: 2},
		Children: []core.Node{
			core.Text{
				Content: label,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 10, Color: ed.Palette(cx).TextMuted}
				},
			},
			in,
		},
	}
}

func p3dTextFieldCompact(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool, testID, label, placeholder string, width core.Points, get func() string, commit func(string)) core.Node {
	draft := core.NewSignal(cx, get())
	dirty := core.NewSignal(cx, false)
	synced := core.NewMemo(cx, func() struct {
		rev uint64
		val string
	} {
		return struct {
			rev uint64
			val string
		}{cfgRev.Get(), get()}
	})
	cx.Effect(func() {
		cur := synced.Get().val
		cx.Untrack(func() {
			draft.Set(cur)
			dirty.Set(false)
		})
	})

	doCommit := func() {
		if !dirty.GetUntracked() {
			return
		}
		dirty.Set(false)
		commit(draft.GetUntracked())
	}

	in := specInputField(cx, ed, ui.Input{
		TestID:      testID,
		Label:       label,
		Placeholder: placeholder,
		Disabled:    disabled,
		StyleFunc: func() core.Style {
			return p3dInputStyle(ed.Palette(cx))
		},
		Value: func() string {
			_ = cfgRev.Get()
			if dirty.Get() {
				return draft.Get()
			}
			return get()
		},
		OnFocus: func() {
			if !dirty.GetUntracked() {
				draft.Set(get())
			}
		},
		OnChange: func(next string) {
			draft.Set(next)
			dirty.Set(true)
		},
		OnSubmit: func(next string) {
			draft.Set(next)
			dirty.Set(true)
			doCommit()
		},
		OnBlur: func() {
			doCommit()
		},
	})
	return core.View{
		Style: core.Style{Width: core.Pt(width), Gap: 2},
		Children: []core.Node{
			core.Text{
				Content: label,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 10, Color: ed.Palette(cx).TextMuted}
				},
			},
			in,
		},
	}
}

func p3dSelectField(cx *core.Scope, ed *Editor, cfgRev *core.Memo[uint64], disabled func() bool, testID, label string, width core.Points, opts []ui.Option[string], get func() string, set func(string)) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(width), Gap: 2},
		Children: []core.Node{
			core.Text{
				Content: label,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 10, Color: ed.Palette(cx).TextMuted}
				},
			},
			ui.Select[string]{
				TestID:   testID,
				Label:    label,
				Disabled: disabled,
				Options:  opts,
				Value: func() string {
					_ = cfgRev.Get()
					return get()
				},
				OnChange: set,
			},
		},
	}
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
