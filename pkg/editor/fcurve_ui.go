package editor

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/keyname"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	fcurveLeftMargin   float32 = 48
	fcurveTopMargin    float32 = 22
	fcurveRightMargin  float32 = 10
	fcurveBottomMargin float32 = 8
	fcurveHitRadius    float32 = 9
)

type fcurveCanvasAction int

const (
	fcurveActionNone fcurveCanvasAction = iota
	fcurveActionPan
	fcurveActionScrub
	fcurveActionDragHandle
	fcurveActionDragKeys
	fcurveActionMarquee
)

type fcurveCanvasInteraction struct {
	action       fcurveCanvasAction
	lastPos      core.Point
	startTime    float64
	startValue   float64
	dragTrack    int
	dragKey      int
	dragHandle   FCurveHandleKind
	marqueeStart core.Point
	marqueeEnd   core.Point
	marqueeAdd   bool
	size         core.Size
}

func fcurvePlotRect(size core.Size) (x, y, w, h float32) {
	x = fcurveLeftMargin
	y = fcurveTopMargin
	w = max(float32(size.Width)-fcurveLeftMargin-fcurveRightMargin, 1)
	h = max(float32(size.Height)-fcurveTopMargin-fcurveBottomMargin, 1)
	return x, y, w, h
}

// fcurveTrackColor selects a WCAG-safe, theme-reactive color for track index ti and property name.
func fcurveTrackColor(p theme.Palette, ti int, property string) core.Color {
	lower := strings.ToLower(property)
	switch {
	case lower == "x" || strings.HasSuffix(lower, ".x") || strings.HasSuffix(lower, "posx") || strings.HasSuffix(lower, "rotx") || strings.HasSuffix(lower, "scalex"):
		return p.AxisX
	case lower == "y" || strings.HasSuffix(lower, ".y") || strings.HasSuffix(lower, "posy") || strings.HasSuffix(lower, "roty") || strings.HasSuffix(lower, "scaley"):
		return p.AxisY
	case lower == "z" || strings.HasSuffix(lower, ".z") || strings.HasSuffix(lower, "posz") || strings.HasSuffix(lower, "rotz") || strings.HasSuffix(lower, "scalez"):
		return p.AxisZ
	}
	palette := [...]core.Color{
		p.Accent.Fg,
		p.Changed.Fg,
		p.Agent.Fg,
		p.Added.Fg,
		p.Warning.Fg,
		p.Removed.Fg,
		p.AxisX,
		p.AxisY,
	}
	return palette[ti%len(palette)]
}

func niceGridStep(span float64, targetLines int) float64 {
	if !isFinite64(span) || span <= 0 || targetLines <= 0 {
		return 1
	}
	raw := span / float64(targetLines)
	exp := math.Floor(math.Log10(raw))
	base := math.Pow(10, exp)
	frac := raw / base
	switch {
	case frac <= 1.5:
		return base
	case frac <= 3.5:
		return 2 * base
	case frac <= 7.5:
		return 5 * base
	default:
		return 10 * base
	}
}

func formatAxisTick(v float64, step float64) string {
	if math.Abs(v) < step*1e-4 {
		v = 0
	}
	prec := 0
	if step < 1 {
		prec = int(math.Ceil(-math.Log10(step)))
		if prec > 3 {
			prec = 3
		}
	}
	return strconv.FormatFloat(v, 'f', prec, 64)
}

// fcurveGraphView renders the interactive 2D Time vs Value F-Curve editor (shared by the Animation panel and Cutscene timeline drawer).
func fcurveGraphView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], cutsceneMode bool) core.Node {
	marqueeRev := core.NewSignal(cx, uint64(0))
	inter := &fcurveCanvasInteraction{}
	canvasRef := &core.Ref{}

	disabled := func() bool {
		_ = rev.Get()
		return ed.Playing()
	}

	selectedBezierKeys := func() []FCurveKeyRef {
		sel := ed.SelectedFCurveKeys()
		if ed.clip == nil || len(sel) == 0 {
			return nil
		}
		var out []FCurveKeyRef
		for _, ref := range sel {
			if ref.Track >= 0 && ref.Track < len(ed.clip.Tracks) && isBezierKey(ed.clip.Tracks[ref.Track].Keys, ref.Key) {
				out = append(out, ref)
			}
		}
		return out
	}

	trackListSig := core.NewMemo(cx, func() string {
		_ = rev.Get()
		if ed.clip == nil {
			return fmt.Sprintf("nil|dark=%t", cx.Dark())
		}
		var b strings.Builder
		fmt.Fprintf(&b, "dark=%t|n=%d|", cx.Dark(), len(ed.clip.Tracks))
		for ti, tr := range ed.clip.Tracks {
			if tr.IsFrameTrack() || tr.IsColorTrack() {
				continue
			}
			fmt.Fprintf(&b, "%d:%s/%s:%t|", ti, tr.Target, tr.Property, ed.FCurveTrackVisible(ti))
		}
		return b.String()
	})

	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)

		handleModeBtn := func(testID, text string, mode FCurveHandleMode) core.Node {
			return specPanelToggle(p, specPanelToggleSpec{
				TestID:  testID,
				Text:    text,
				Label:   ed.T("anim.fcurveHandleModeLabel", l10n.Param("mode", text)),
				Tooltip: ed.T("anim.fcurveHandleModeTooltip", l10n.Param("mode", text)),
				Disabled: func() bool {
					_ = rev.Get()
					return ed.Playing() || len(selectedBezierKeys()) == 0
				},
				On: func() bool {
					_ = rev.Get()
					bz := selectedBezierKeys()
					if len(bz) == 0 {
						return false
					}
					for _, ref := range bz {
						if ed.KeyHandleMode(ref.Track, ref.Key) != mode {
							return false
						}
					}
					return true
				},
				OnChange: func(on bool) {
					if !on {
						return
					}
					ed.report(ed.SetKeysHandleMode(ed.SelectedFCurveKeys(), mode))
				},
			})
		}

		toolbarChildren := []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(118), FlexShrink: core.NoShrink},
				Children: []core.Node{ui.Select[resource.Interp]{
					TestID:     "fcurve-interp",
					Label:      ed.T("anim.fcurveInterpLabel"),
					Searchable: true,
					Style:      specSelectStyle(p),
					Disabled: func() bool {
						_ = rev.Get()
						return ed.Playing() || len(ed.SelectedFCurveKeys()) == 0
					},
					Options: interpOptions(ed),
					Value: func() resource.Interp {
						_ = rev.Get()
						sel := ed.SelectedFCurveKeys()
						if len(sel) == 0 || ed.clip == nil {
							return resource.InterpLinear
						}
						ref := sel[0]
						if ref.Track < 0 || ref.Track >= len(ed.clip.Tracks) || ref.Key < 0 || ref.Key >= len(ed.clip.Tracks[ref.Track].Keys) {
							return resource.InterpLinear
						}
						interp := ed.clip.Tracks[ref.Track].Keys[ref.Key].Interp
						if interp == "" {
							return resource.InterpLinear
						}
						return interp
					},
					OnChange: func(interp resource.Interp) {
						ed.report(ed.SetKeysInterp(ed.SelectedFCurveKeys(), interp))
					},
				}},
			},
			specPanelToggleGroup(p,
				ed.T("anim.fcurveHandles"),
				handleModeBtn("fcurve-handle-auto", ed.T("anim.fcurveModeAuto"), FCurveHandleAuto),
				handleModeBtn("fcurve-handle-aligned", ed.T("anim.fcurveModeAligned"), FCurveHandleAligned),
				handleModeBtn("fcurve-handle-broken", ed.T("anim.fcurveModeBroken"), FCurveHandleBroken),
				handleModeBtn("fcurve-handle-flat", ed.T("anim.fcurveModeFlat"), FCurveHandleFlat),
				handleModeBtn("fcurve-handle-free", ed.T("anim.fcurveModeFree"), FCurveHandleFree),
			),
			specPanelButton(p, specPanelButtonSpec{
				TestID:  "fcurve-auto-tangents",
				Text:    ed.T("anim.fcurveAutoTangents"),
				Icon:    lucide.ChartSpline,
				Label:   ed.T("anim.fcurveAutoTangents"),
				Tooltip: ed.T("anim.fcurveAutoTangentsTooltip"),
				Variant: specBtnQuiet,
				Compact: true,
				Disabled: func() bool {
					_ = rev.Get()
					return ed.Playing() || ed.clip == nil || len(ed.clip.Tracks) == 0
				},
				OnPress: func() {
					ed.report(ed.ApplyAutoTangentsForKeys(ed.SelectedFCurveKeys()))
				},
			}),
			specPanelButton(p, specPanelButtonSpec{
				TestID:  "fcurve-delete-keys",
				Icon:    lucide.Trash,
				Label:   ed.T("anim.fcurveDeleteKeys"),
				Tooltip: ed.T("anim.fcurveDeleteKeysTooltip"),
				Variant: specBtnQuiet,
				Compact: true,
				Disabled: func() bool {
					_ = rev.Get()
					return ed.Playing() || len(ed.SelectedFCurveKeys()) == 0
				},
				OnPress: func() {
					ed.report(ed.DeleteFCurveKeys(ed.SelectedFCurveKeys()))
				},
			}),
			core.View{Style: core.Style{FlexGrow: 1}},
			specPanelButton(p, specPanelButtonSpec{
				TestID:   "fcurve-fit-selected",
				Text:     ed.T("anim.fcurveFitSelected"),
				Icon:     lucide.Focus,
				Label:    ed.T("anim.fcurveFitSelected"),
				Tooltip:  ed.T("anim.fcurveFitSelectedTooltip"),
				Variant:  specBtnQuiet,
				Compact:  true,
				Disabled: disabled,
				OnPress:  func() { ed.FitFCurveSelected() },
			}),
			specPanelButton(p, specPanelButtonSpec{
				TestID:   "fcurve-fit-all",
				Text:     ed.T("anim.fcurveFitAll"),
				Icon:     lucide.Crosshair,
				Label:    ed.T("anim.fcurveFitAll"),
				Tooltip:  ed.T("anim.fcurveFitAllTooltip"),
				Variant:  specBtnQuiet,
				Compact:  true,
				Disabled: disabled,
				OnPress:  func() { ed.FitFCurveAll() },
			}),
		}

		if cutsceneMode {
			toolbarChildren = append(toolbarChildren, specPanelButton(p, specPanelButtonSpec{
				TestID:  "fcurve-save-clip",
				Text:    ed.T("anim.saveClip"),
				Icon:    lucide.Save,
				Label:   ed.T("anim.saveClip"),
				Variant: specBtnSecondary,
				Compact: true,
				Disabled: func() bool {
					_ = rev.Get()
					return ed.Playing() || ed.clip == nil
				},
				OnPress: func() { ed.report(ed.saveClipFromPanel()) },
			}))
		}

		toolbar := core.View{
			TestID: "fcurve-toolbar",
			Style: core.Style{
				Direction:   core.Row,
				Wrap:        core.Wrap,
				AlignItems:  core.AlignCenter,
				Gap:         specSpace8,
				Padding:     core.Symmetric(specSpace4, specSpace12),
				Background:  p.Panel,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
				FlexShrink:  core.NoShrink,
			},
			Children: toolbarChildren,
		}

		trackSidebar := core.View{
			TestID: "fcurve-track-list",
			Style: core.Style{
				Width:       core.Pt(164),
				FlexShrink:  core.NoShrink,
				Background:  p.Panel,
				Borders:     core.Edges{Right: 1},
				BorderColor: p.Line,
				Overflow:    core.Hidden,
			},
			Children: []core.Node{
				ui.ScrollView{
					Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
					ContentStyle: core.Style{
						Padding: core.All(specSpace4),
						Gap:     2,
					},
					Children: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							_ = trackListSig.Get()
							p := ed.Palette(cx)
							if ed.clip == nil {
								return core.Text{
									TestID:  "fcurve-empty-tracks",
									Content: ed.T("anim.fcurveNoNumericTracks"),
									Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.All(specSpace8)},
								}
							}
							var rows []core.Node
							for ti, tr := range ed.clip.Tracks {
								if tr.IsFrameTrack() || tr.IsColorTrack() {
									continue
								}
								trackIdx := ti
								trackProp := tr.Property
								name := tr.Property
								if tr.Target != "" {
									name = tr.Target + " · " + tr.Property
								}
								vis := ed.FCurveTrackVisible(trackIdx)
								col := fcurveTrackColor(p, trackIdx, trackProp)
								eyeIcon := lucide.Eye
								if !vis {
									eyeIcon = lucide.EyeOff
								}
								rows = append(rows, core.View{
									Style: core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          specSpace4,
										Height:       core.Pt(26),
										Padding:      core.Symmetric(0, specSpace4),
										CornerRadius: specRadiusControl,
									},
									Children: []core.Node{
										base.Button{
											TestID: fmt.Sprintf("fcurve-track-vis-%d", trackIdx),
											Label:  ed.T("anim.fcurveToggleTrack", l10n.Param("name", name)),
											OnPress: func(core.PressEvent) {
												ed.SetFCurveTrackVisible(trackIdx, !ed.FCurveTrackVisible(trackIdx))
											},
											Style: core.Style{
												Width:          core.Pt(22),
												Height:         core.Pt(22),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												CornerRadius:   4,
												Cursor:         core.CursorPointer,
												FocusVisible:   p.FocusRing(-2),
											},
											Children: []core.Node{specIcon(eyeIcon, 12, p.TextMuted)},
										},
										core.View{
											Style: core.Style{
												Width:        core.Pt(8),
												Height:       core.Pt(8),
												CornerRadius: 4,
												Background:   col,
												FlexShrink:   core.NoShrink,
											},
										},
										base.Button{
											TestID: fmt.Sprintf("fcurve-track-select-%d", trackIdx),
											Label:  name,
											OnPress: func(core.PressEvent) {
												if ed.clip == nil || trackIdx >= len(ed.clip.Tracks) {
													return
												}
												ed.SetFCurveTrackVisible(trackIdx, true)
												ks := ed.clip.Tracks[trackIdx].Keys
												refs := make([]FCurveKeyRef, len(ks))
												for ki := range ks {
													refs[ki] = FCurveKeyRef{Track: trackIdx, Key: ki}
												}
												ed.SetSelectedFCurveKeys(refs)
											},
											Style: core.Style{
												FlexGrow:       1,
												FlexBasis:      core.Pt(0),
												Height:         core.Pt(24),
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												FocusVisible:   p.FocusRing(-2),
											},
											Children: []core.Node{
												core.Text{
													Content:  name,
													MaxLines: 1,
													Style: core.Style{
														FontFamily: core.FontMonospace,
														FontSize:   11,
														Color:      p.TextSecondary,
													},
												},
											},
										},
									},
								})
							}
							if len(rows) == 0 {
								return core.Text{
									TestID:  "fcurve-empty-tracks",
									Content: ed.T("anim.fcurveNoNumericTracks"),
									Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.All(specSpace8)},
								}
							}
							return core.View{Style: core.Style{Gap: 2}, Children: rows}
						}),
					},
				},
			},
		}

		seekPlayhead := func(tSec float64) {
			dur := durationOfSeconds(tSec)
			if cutsceneMode {
				ed.SeekCutsceneFromClipTime(dur)
				return
			}
			ed.SeekClip(dur)
		}

		canvasWrap := core.View{
			TestID:    "fcurve-canvas-wrap",
			Ref:       canvasRef,
			Focusable: func() bool { return true },
			Style: core.Style{
				FlexGrow:   1,
				FlexBasis:  core.Pt(0),
				MinHeight:  core.Pt(0),
				Background: p.Viewport,
				Overflow:   core.Hidden,
			},
			OnKeyDown: func(ev core.KeyEvent) bool {
				hasMod := ev.Modifiers.Platform || ev.Modifiers.Control || ev.Modifiers.Alt
				switch keyname.Latin(ev) {
				case "escape":
					if ed.CancelFCurveDrag() {
						inter.action = fcurveActionNone
						return true
					}
					if inter.action == fcurveActionMarquee {
						inter.action = fcurveActionNone
						marqueeRev.Set(marqueeRev.Get() + 1)
						return true
					}
				case "delete", "backspace":
					if hasMod || ed.Playing() {
						return false
					}
					if sel := ed.SelectedFCurveKeys(); len(sel) > 0 {
						ed.report(ed.DeleteFCurveKeys(sel))
						return true
					}
				case "f":
					if hasMod {
						return false
					}
					if len(ed.SelectedFCurveKeys()) > 0 {
						ed.FitFCurveSelected()
					} else {
						ed.FitFCurveAll()
					}
					return true
				}
				return false
			},
			OnWheel: func(ev core.WheelEvent) bool {
				px, py, pw, ph := fcurvePlotRect(inter.size)
				vp := ed.FCurveViewport()
				anchorT := vp.XToTime(float32(ev.Position.X)-px, pw)
				anchorV := vp.YToValue(float32(ev.Position.Y)-py, ph)
				if ev.Touchpad && !ev.Modifiers.Control && !ev.Modifiers.Platform {
					dt := float64(ev.Delta.X) / float64(pw) * (vp.TimeMax - vp.TimeMin)
					dv := -float64(ev.Delta.Y) / float64(ph) * (vp.ValueMax - vp.ValueMin)
					ed.PanFCurve(dt, dv)
					return true
				}
				if ev.Delta.Y == 0 {
					return true
				}
				factor := math.Pow(1.0015, float64(ev.Delta.Y))
				fx, fy := factor, factor
				if ev.Modifiers.Shift {
					fx = 1
				} else if ev.Modifiers.Alt {
					fy = 1
				}
				ed.ZoomFCurve(fx, fy, anchorT, anchorV)
				return true
			},
			OnMouseDown: func(ev core.MouseButtonEvent) {
				canvasRef.Focus()
				if ed.Playing() {
					return
				}
				px, py, pw, ph := fcurvePlotRect(inter.size)
				vp := ed.FCurveViewport()
				mx, my := float32(ev.Position.X), float32(ev.Position.Y)

				if ev.Button == core.MouseButtonMiddle || (ev.Button == core.MouseButtonLeft && ev.Modifiers.Alt) {
					inter.action = fcurveActionPan
					inter.lastPos = ev.Position
					return
				}
				if ev.Button != core.MouseButtonLeft {
					return
				}
				// Top ruler strip scrubs playhead.
				if my < py && mx >= px {
					inter.action = fcurveActionScrub
					seekPlayhead(vp.XToTime(mx-px, pw))
					return
				}
				if ed.clip == nil {
					return
				}
				// 1. Hit-test Bezier tangent handles of selected keys first.
				if ti, ki, hk, ok := hitTestFCurveHandle(ed, vp, px, py, pw, ph, mx, my); ok {
					if err := ed.BeginFCurveHandleDrag(ti, ki, hk); err == nil {
						inter.action = fcurveActionDragHandle
						inter.dragTrack = ti
						inter.dragKey = ki
						inter.dragHandle = hk
					}
					return
				}
				// 2. Hit-test keyframe diamonds.
				if ti, ki, ok := hitTestFCurveKey(ed, vp, px, py, pw, ph, mx, my); ok {
					if ev.Modifiers.Shift {
						ed.ToggleSelectFCurveKey(ti, ki)
					} else {
						cur := ed.SelectedFCurveKeys()
						if !slices.Contains(cur, FCurveKeyRef{Track: ti, Key: ki}) {
							ed.SelectClipKey(ti, ki)
						}
					}
					if ti < len(ed.clip.Tracks) && ki < len(ed.clip.Tracks[ti].Keys) {
						seekPlayhead(animclip.KeyValue(ed.clip.Tracks[ti].Keys[ki].Time))
					}
					if sel := ed.SelectedFCurveKeys(); len(sel) > 0 {
						if err := ed.BeginFCurveKeyDrag(sel); err == nil {
							inter.action = fcurveActionDragKeys
							inter.startTime = vp.XToTime(mx-px, pw)
							inter.startValue = vp.YToValue(my-py, ph)
						}
					}
					return
				}
				// 3. Empty canvas background starts marquee box-select.
				inter.action = fcurveActionMarquee
				inter.marqueeStart = ev.Position
				inter.marqueeEnd = ev.Position
				inter.marqueeAdd = ev.Modifiers.Shift
				marqueeRev.Set(marqueeRev.Get() + 1)
			},
			OnMouseMove: func(ev core.MouseEvent) {
				if inter.action == fcurveActionNone {
					return
				}
				if ev.PressedButton == core.MouseButtonNone {
					switch inter.action {
					case fcurveActionDragHandle:
						ed.report(ed.EndFCurveHandleDrag())
					case fcurveActionDragKeys:
						ed.report(ed.EndFCurveKeyDrag())
					case fcurveActionMarquee:
						inter.action = fcurveActionNone
						marqueeRev.Set(marqueeRev.Get() + 1)
						return
					}
					inter.action = fcurveActionNone
					return
				}
				if (inter.action == fcurveActionDragHandle || inter.action == fcurveActionDragKeys) && !ed.FCurveDragging() {
					inter.action = fcurveActionNone
					return
				}
				px, py, pw, ph := fcurvePlotRect(inter.size)
				vp := ed.FCurveViewport()
				mx, my := float32(ev.Position.X), float32(ev.Position.Y)

				switch inter.action {
				case fcurveActionPan:
					dx := float64(ev.Position.X - inter.lastPos.X)
					dy := float64(ev.Position.Y - inter.lastPos.Y)
					inter.lastPos = ev.Position
					dt := -dx / float64(pw) * (vp.TimeMax - vp.TimeMin)
					dv := dy / float64(ph) * (vp.ValueMax - vp.ValueMin)
					ed.PanFCurve(dt, dv)
				case fcurveActionScrub:
					seekPlayhead(vp.XToTime(mx-px, pw))
				case fcurveActionDragHandle:
					if ed.clip == nil || inter.dragTrack >= len(ed.clip.Tracks) || inter.dragKey >= len(ed.clip.Tracks[inter.dragTrack].Keys) {
						return
					}
					k := ed.clip.Tracks[inter.dragTrack].Keys[inter.dragKey]
					t := vp.XToTime(mx-px, pw)
					v := vp.YToValue(my-py, ph)
					dt := float32(t - animclip.KeyValue(k.Time))
					dv := float32(v - animclip.KeyValue(k.Value))
					ed.report(ed.UpdateFCurveHandleDrag(dt, dv))
				case fcurveActionDragKeys:
					t := vp.XToTime(mx-px, pw)
					v := vp.YToValue(my-py, ph)
					ed.report(ed.UpdateFCurveKeyDrag(t-inter.startTime, v-inter.startValue))
				case fcurveActionMarquee:
					inter.marqueeEnd = ev.Position
					marqueeRev.Set(marqueeRev.Get() + 1)
				}
			},
			OnMouseUp: func(ev core.MouseButtonEvent) {
				switch inter.action {
				case fcurveActionDragHandle:
					ed.report(ed.EndFCurveHandleDrag())
				case fcurveActionDragKeys:
					ed.report(ed.EndFCurveKeyDrag())
				case fcurveActionMarquee:
					px, py, pw, ph := fcurvePlotRect(inter.size)
					vp := ed.FCurveViewport()
					dx := math.Abs(float64(inter.marqueeEnd.X - inter.marqueeStart.X))
					dy := math.Abs(float64(inter.marqueeEnd.Y - inter.marqueeStart.Y))
					if dx < 3 && dy < 3 {
						if !inter.marqueeAdd {
							ed.ClearSelectedFCurveKeys()
						}
					} else {
						t0 := vp.XToTime(float32(inter.marqueeStart.X)-px, pw)
						t1 := vp.XToTime(float32(inter.marqueeEnd.X)-px, pw)
						v0 := vp.YToValue(float32(inter.marqueeStart.Y)-py, ph)
						v1 := vp.YToValue(float32(inter.marqueeEnd.Y)-py, ph)
						ed.BoxSelectFCurveKeys(t0, t1, v0, v1, inter.marqueeAdd)
					}
					marqueeRev.Set(marqueeRev.Get() + 1)
				}
				inter.action = fcurveActionNone
			},
			Children: []core.Node{
				core.Canvas{
					TestID: "fcurve-canvas",
					Label:  ed.T("anim.fcurveCanvasLabel"),
					Style: core.Style{
						Width:  core.Pct(100),
						Height: core.Pct(100),
					},
					Draw: func(d *core.Drawing, size core.Size) {
						_ = rev.Get()
						_ = marqueeRev.Get()
						inter.size = size
						drawFCurveGraph(d, size, ed.Palette(cx), ed, inter, cutsceneMode)
					},
				},
			},
		}

		return core.View{
			TestID: "fcurve-view",
			Style: core.Style{
				FlexGrow:  1,
				FlexBasis: core.Pt(0),
				MinHeight: core.Pt(0),
				Overflow:  core.Hidden,
			},
			Children: []core.Node{
				core.Show{
					When: func() bool {
						_ = rev.Get()
						_ = marqueeRev.Get()
						return ed.FCurveDragging() || inter.action == fcurveActionMarquee
					},
					Then: func(cx *core.Scope) core.Node {
						cx.OnKey("escape", func() {
							if ed.CancelFCurveDrag() {
								inter.action = fcurveActionNone
								return
							}
							if inter.action == fcurveActionMarquee {
								inter.action = fcurveActionNone
								marqueeRev.Set(marqueeRev.Get() + 1)
							}
						})
						return core.View{
							PointerEvents: core.PointerEventsNone,
						}
					},
				},
				toolbar,
				core.View{
					Style: core.Style{
						Direction: core.Row,
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						MinHeight: core.Pt(0),
						Overflow:  core.Hidden,
					},
					Children: []core.Node{
						trackSidebar,
						canvasWrap,
					},
				},
			},
		}
	})
}

func hitTestFCurveHandle(ed *Editor, vp FCurveViewport, px, py, pw, ph, mx, my float32) (track, key int, handle FCurveHandleKind, ok bool) {
	if ed.clip == nil {
		return -1, -1, FCurveHandleNone, false
	}
	bestDist := fcurveHitRadius
	for _, ref := range ed.SelectedFCurveKeys() {
		if !ed.FCurveTrackVisible(ref.Track) {
			continue
		}
		tr := &ed.clip.Tracks[ref.Track]
		if ref.Key < 0 || ref.Key >= len(tr.Keys) {
			continue
		}
		k := tr.Keys[ref.Key]
		if !isBezierKey(tr.Keys, ref.Key) {
			continue
		}
		kt := animclip.KeyValue(k.Time)
		kv := animclip.KeyValue(k.Value)
		if k.In != nil && keyHasActiveInHandle(tr.Keys, ref.Key) {
			hx := px + vp.TimeToX(kt+animclip.KeyValue(k.In[0]), pw)
			hy := py + vp.ValueToY(kv+animclip.KeyValue(k.In[1]), ph)
			dist := float32(math.Hypot(float64(mx-hx), float64(my-hy)))
			if dist <= bestDist {
				bestDist = dist
				track, key, handle, ok = ref.Track, ref.Key, FCurveHandleIn, true
			}
		}
		if k.Out != nil && keyHasActiveOutHandle(tr.Keys, ref.Key) {
			hx := px + vp.TimeToX(kt+animclip.KeyValue(k.Out[0]), pw)
			hy := py + vp.ValueToY(kv+animclip.KeyValue(k.Out[1]), ph)
			dist := float32(math.Hypot(float64(mx-hx), float64(my-hy)))
			if dist <= bestDist {
				bestDist = dist
				track, key, handle, ok = ref.Track, ref.Key, FCurveHandleOut, true
			}
		}
	}
	return track, key, handle, ok
}

func hitTestFCurveKey(ed *Editor, vp FCurveViewport, px, py, pw, ph, mx, my float32) (track, key int, ok bool) {
	if ed.clip == nil {
		return -1, -1, false
	}
	bestDist := fcurveHitRadius
	for ti := range ed.clip.Tracks {
		if !ed.FCurveTrackVisible(ti) {
			continue
		}
		tr := &ed.clip.Tracks[ti]
		for ki, k := range tr.Keys {
			kx := px + vp.TimeToX(animclip.KeyValue(k.Time), pw)
			ky := py + vp.ValueToY(animclip.KeyValue(k.Value), ph)
			dist := float32(math.Hypot(float64(mx-kx), float64(my-ky)))
			if dist <= bestDist {
				bestDist = dist
				track, key, ok = ti, ki, true
			}
		}
	}
	return track, key, ok
}

func drawFCurveGraph(d *core.Drawing, size core.Size, p theme.Palette, ed *Editor, inter *fcurveCanvasInteraction, cutsceneMode bool) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	d.SetFillColor(p.Viewport).FillRect(0, 0, w, h)

	px, py, pw, ph := fcurvePlotRect(size)
	vp := ed.FCurveViewport()

	// Ruler strip background and value gutter.
	d.SetFillColor(p.Panel).FillRect(0, 0, w, py)
	d.SetFillColor(p.Panel).FillRect(0, py, px, h-py)

	// Shade out-of-clip regions [t < 0] and [t > clipLength].
	clipLen := ed.clipLengthSeconds()
	d.Save()
	d.BeginPath().Rect(px, py, pw, ph).Clip()
	xZero := px + vp.TimeToX(0, pw)
	xEnd := px + vp.TimeToX(clipLen, pw)
	outsideShade := ui.Alpha(p.Bg, 0.42)
	if xZero > px {
		d.SetFillColor(outsideShade).FillRect(px, py, min(xZero-px, pw), ph)
	}
	if xEnd < px+pw {
		startX := max(xEnd, px)
		d.SetFillColor(outsideShade).FillRect(startX, py, px+pw-startX, ph)
	}

	// Grid lines on Time (X) and Value (Y) axes using bounded integer steps so extreme pan coordinates never loop infinitely.
	const maxFCurveGridLines = 512
	stepT := niceGridStep(vp.TimeMax-vp.TimeMin, max(int(pw/84), 3))
	stepV := niceGridStep(vp.ValueMax-vp.ValueMin, max(int(ph/44), 3))

	firstT := math.Floor(vp.TimeMin/stepT) * stepT
	if isFinite64(stepT) && stepT > 0 && isFinite64(firstT) {
		limitT := vp.TimeMax + stepT*0.5
		prevT := math.Inf(-1)
		for i := 0; i <= maxFCurveGridLines; i++ {
			t := firstT + float64(i)*stepT
			if !isFinite64(t) || t > limitT || t <= prevT {
				break
			}
			prevT = t
			gx := px + vp.TimeToX(t, pw)
			if gx < px-1 || gx > px+pw+1 {
				continue
			}
			col := p.Line
			if math.Abs(t) < stepT*1e-4 {
				col = p.LineRaised
			}
			d.SetStrokeColor(col).SetLineWidth(1).BeginPath().MoveTo(gx, py).LineTo(gx, py+ph).Stroke()
		}
	}

	firstV := math.Floor(vp.ValueMin/stepV) * stepV
	if isFinite64(stepV) && stepV > 0 && isFinite64(firstV) {
		limitV := vp.ValueMax + stepV*0.5
		prevV := math.Inf(-1)
		for i := 0; i <= maxFCurveGridLines; i++ {
			v := firstV + float64(i)*stepV
			if !isFinite64(v) || v > limitV || v <= prevV {
				break
			}
			prevV = v
			gy := py + vp.ValueToY(v, ph)
			if gy < py-1 || gy > py+ph+1 {
				continue
			}
			col := p.Line
			if math.Abs(v) < stepV*1e-4 {
				col = p.LineRaised
			}
			d.SetStrokeColor(col).SetLineWidth(1).BeginPath().MoveTo(px, gy).LineTo(px+pw, gy).Stroke()
		}
	}

	// Draw curves, tangent handles, and keyframe diamonds for all visible numeric tracks.
	if ed.clip != nil {
		selKeys := ed.SelectedFCurveKeys()
		selSet := make(map[FCurveKeyRef]bool, len(selKeys))
		selTrack := make(map[int]bool, len(selKeys))
		for _, ref := range selKeys {
			selSet[ref] = true
			selTrack[ref.Track] = true
		}

		// 1. Curve strokes.
		for ti := range ed.clip.Tracks {
			if !ed.FCurveTrackVisible(ti) {
				continue
			}
			tr := &ed.clip.Tracks[ti]
			if len(tr.Keys) == 0 {
				continue
			}
			col := fcurveTrackColor(p, ti, tr.Property)
			lw := float32(1.6)
			if selTrack[ti] {
				lw = 2.2
			}
			drawFCurveTrackStroke(d, tr, vp, px, py, pw, ph, col, lw)
		}

		// 2. Tangent arms & draggable In/Out handles for selected Bezier keys.
		for _, ref := range selKeys {
			if !ed.FCurveTrackVisible(ref.Track) {
				continue
			}
			tr := &ed.clip.Tracks[ref.Track]
			if ref.Key < 0 || ref.Key >= len(tr.Keys) {
				continue
			}
			k := tr.Keys[ref.Key]
			if !isBezierKey(tr.Keys, ref.Key) {
				continue
			}
			kt := animclip.KeyValue(k.Time)
			kv := animclip.KeyValue(k.Value)
			kx := px + vp.TimeToX(kt, pw)
			ky := py + vp.ValueToY(kv, ph)
			col := fcurveTrackColor(p, ref.Track, tr.Property)

			drawHandle := func(h *[2]float32, kind FCurveHandleKind) {
				if h == nil {
					return
				}
				hx := px + vp.TimeToX(kt+animclip.KeyValue(h[0]), pw)
				hy := py + vp.ValueToY(kv+animclip.KeyValue(h[1]), ph)
				active := inter.action == fcurveActionDragHandle &&
					inter.dragTrack == ref.Track &&
					inter.dragKey == ref.Key &&
					inter.dragHandle == kind
				armCol := p.TextMuted
				handleFill := p.Raised
				handleStroke := col
				if active {
					armCol = p.Accent.Fg
					handleFill = p.Accent.Fg
					handleStroke = p.TextPrimary
				}
				d.Save()
				d.SetStrokeColor(armCol).SetLineWidth(1.25)
				if !active {
					d.SetLineDash(3, 2)
				}
				d.BeginPath().MoveTo(kx, ky).LineTo(hx, hy).Stroke()
				d.Restore()

				const r = float32(4.2)
				d.SetFillColor(handleFill).BeginPath().Arc(hx, hy, r, 0, float32(2*math.Pi), false).Fill()
				d.SetStrokeColor(handleStroke).SetLineWidth(1.5).BeginPath().Arc(hx, hy, r, 0, float32(2*math.Pi), false).Stroke()
			}
			if keyHasActiveInHandle(tr.Keys, ref.Key) {
				drawHandle(k.In, FCurveHandleIn)
			}
			if keyHasActiveOutHandle(tr.Keys, ref.Key) {
				drawHandle(k.Out, FCurveHandleOut)
			}
		}

		// 3. Keyframe diamonds.
		for ti := range ed.clip.Tracks {
			if !ed.FCurveTrackVisible(ti) {
				continue
			}
			tr := &ed.clip.Tracks[ti]
			col := fcurveTrackColor(p, ti, tr.Property)
			for ki, k := range tr.Keys {
				kx := px + vp.TimeToX(animclip.KeyValue(k.Time), pw)
				ky := py + vp.ValueToY(animclip.KeyValue(k.Value), ph)
				selected := selSet[FCurveKeyRef{Track: ti, Key: ki}]
				r := float32(4.5)
				fill := col
				stroke := p.Bg
				if selected {
					r = 5.5
					fill = p.Accent.Fg
					stroke = p.TextPrimary
				}
				d.SetFillColor(fill).BeginPath().
					MoveTo(kx, ky-r).LineTo(kx+r, ky).LineTo(kx, ky+r).LineTo(kx-r, ky).ClosePath().Fill()
				d.SetStrokeColor(stroke).SetLineWidth(1.3).BeginPath().
					MoveTo(kx, ky-r).LineTo(kx+r, ky).LineTo(kx, ky+r).LineTo(kx-r, ky).ClosePath().Stroke()
			}
		}
	}

	// Marquee selection box.
	if inter.action == fcurveActionMarquee {
		rx := float32(min(inter.marqueeStart.X, inter.marqueeEnd.X))
		ry := float32(min(inter.marqueeStart.Y, inter.marqueeEnd.Y))
		rw := float32(math.Abs(float64(inter.marqueeEnd.X - inter.marqueeStart.X)))
		rh := float32(math.Abs(float64(inter.marqueeEnd.Y - inter.marqueeStart.Y)))
		if rw > 1 || rh > 1 {
			d.SetFillColor(ui.Alpha(p.Accent.Fg, 0.14)).FillRect(rx, ry, rw, rh)
			d.Save()
			d.SetStrokeColor(p.Accent.Edge).SetLineWidth(1).SetLineDash(4, 3)
			d.BeginPath().Rect(rx, ry, rw, rh).Stroke()
			d.Restore()
		}
	}

	// Live playhead line inside plot area.
	playSec := ed.ClipTime().Seconds()
	if cutsceneMode {
		playSec = ed.CutsceneClipLocalTime().Seconds()
	}
	phX := px + vp.TimeToX(playSec, pw)
	if phX >= px && phX <= px+pw {
		d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.5).BeginPath().MoveTo(phX, py).LineTo(phX, py+ph).Stroke()
	}
	d.Restore()

	// Axis borders and tick labels (outside clip rect).
	d.SetStrokeColor(p.Line).SetLineWidth(1).BeginPath().MoveTo(px, py).LineTo(px+pw, py).Stroke()
	d.SetStrokeColor(p.Line).SetLineWidth(1).BeginPath().MoveTo(px, py).LineTo(px, py+ph).Stroke()

	tickFont := core.Font{Family: core.FontMonospace, Size: 10}
	if isFinite64(stepT) && stepT > 0 && isFinite64(firstT) {
		limitT := vp.TimeMax + stepT*0.5
		prevT := math.Inf(-1)
		for i := 0; i <= maxFCurveGridLines; i++ {
			t := firstT + float64(i)*stepT
			if !isFinite64(t) || t > limitT || t <= prevT {
				break
			}
			prevT = t
			gx := px + vp.TimeToX(t, pw)
			if gx < px+2 || gx > px+pw-24 {
				continue
			}
			d.SetStrokeColor(p.LineRaised).SetLineWidth(1).BeginPath().MoveTo(gx, py-4).LineTo(gx, py).Stroke()
			d.SetFillColor(p.TextFaint).FillText(formatAxisTick(t, stepT)+"s", gx+3, py-6, tickFont)
		}
	}
	if isFinite64(stepV) && stepV > 0 && isFinite64(firstV) {
		limitV := vp.ValueMax + stepV*0.5
		prevV := math.Inf(-1)
		for i := 0; i <= maxFCurveGridLines; i++ {
			v := firstV + float64(i)*stepV
			if !isFinite64(v) || v > limitV || v <= prevV {
				break
			}
			prevV = v
			gy := py + vp.ValueToY(v, ph)
			if gy < py+10 || gy > py+ph-4 {
				continue
			}
			d.SetFillColor(p.TextFaint).FillText(formatAxisTick(v, stepV), 4, gy+3.5, tickFont)
		}
	}

	// Playhead cap triangle in the time ruler.
	if phX >= px && phX <= px+pw {
		d.SetFillColor(p.Accent.Fg).BeginPath().
			MoveTo(phX-5, py-8).LineTo(phX+5, py-8).LineTo(phX, py).ClosePath().Fill()
	}
}

func drawFCurveTrackStroke(d *core.Drawing, tr *resource.Track, vp FCurveViewport, px, py, pw, ph float32, col core.Color, lineWidth float32) {
	keys := tr.Keys
	n := len(keys)
	if n == 0 {
		return
	}
	d.SetStrokeColor(col).SetLineWidth(lineWidth).BeginPath()
	started := false
	emit := func(t, v float64) {
		sx := px + vp.TimeToX(t, pw)
		sy := py + vp.ValueToY(v, ph)
		if !started {
			d.MoveTo(sx, sy)
			started = true
		} else {
			d.LineTo(sx, sy)
		}
	}

	// Left extrapolation segment from viewport left to first key.
	firstT := animclip.KeyValue(keys[0].Time)
	if vp.TimeMin < firstT {
		steps := 1
		if before, _ := tr.Extrapolation(); before != resource.ExtrapolateConstant && before != resource.ExtrapolateLinear || tr.Noise != nil {
			steps = 24
		}
		for i := 0; i <= steps; i++ {
			t := vp.TimeMin + (firstT-vp.TimeMin)*float64(i)/float64(steps)
			emit(t, float64(tr.Eval(float32(t))))
		}
	} else {
		emit(firstT, float64(tr.Eval(keys[0].Time)))
	}

	// Interior key-to-key segments.
	for i := 0; i+1 < n; i++ {
		a, b := keys[i], keys[i+1]
		t0, t1 := animclip.KeyValue(a.Time), animclip.KeyValue(b.Time)
		v0, v1 := animclip.KeyValue(a.Value), animclip.KeyValue(b.Value)
		switch {
		case a.Interp == resource.InterpStep && tr.Noise == nil:
			emit(t0, v0)
			emit(t1, v0)
			emit(t1, v1)
		case (a.Interp == "" || a.Interp == resource.InterpLinear) && tr.Noise == nil:
			emit(t0, v0)
			emit(t1, v1)
		case a.Interp == resource.InterpBezier && tr.Noise == nil:
			const segSteps = 32
			dt := t1 - t0
			for s := 1; s <= segSteps; s++ {
				u := float64(s) / segSteps
				t := t0 + dt*u
				v := resource.EvalBezierSegment(dt, v0, v1, a.Out, b.In, u)
				emit(t, v)
			}
		default:
			const segSteps = 28
			dt := t1 - t0
			for s := 1; s <= segSteps; s++ {
				u := float64(s) / segSteps
				t := t0 + dt*u
				emit(t, float64(tr.Eval(float32(t))))
			}
		}
	}

	// Right extrapolation segment from last key to viewport right.
	lastT := animclip.KeyValue(keys[n-1].Time)
	if vp.TimeMax > lastT {
		steps := 1
		if _, after := tr.Extrapolation(); after != resource.ExtrapolateConstant && after != resource.ExtrapolateLinear || tr.Noise != nil {
			steps = 24
		}
		for i := 1; i <= steps; i++ {
			t := lastT + (vp.TimeMax-lastT)*float64(i)/float64(steps)
			emit(t, float64(tr.Eval(float32(t))))
		}
	}
	d.Stroke()
}
