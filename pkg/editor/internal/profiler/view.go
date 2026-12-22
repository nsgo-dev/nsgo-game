package profiler

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// StripView renders the Play-mode "FRAME TIME · LAST 60 S" strip directly below the game view while Play mode is active or a running game is connected to the profiler, matching docs/design/editor/PlayMode.dc.html. Pressing the strip's Profiler button opens the full Profiler panel.
func StripView(cx *core.Scope, st *State, rev *core.Signal[uint64]) core.Node {
	visible := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return st.host.Playing() || st.Connected()
	})

	seq := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return st.Seq()
	})
	snap := core.NewMemoFunc(cx, func() Snapshot {
		_ = seq.Get()
		return st.Snapshot()
	}, snapshotsEqual)

	return core.Show{
		When: visible.Get,
		Then: func(cx *core.Scope) core.Node {
			type markPin struct {
				idx int
				pct int
			}
			pinsMemo := core.NewMemoFunc(cx, func() []markPin {
				_ = rev.Get()
				marks := st.host.MarkFrames()
				if len(marks) == 0 {
					return nil
				}
				curFrame, rate := st.host.CurrentPlayFrameAndRate()
				window := float64(st.host.ReplayWindowSeconds * max(1, rate))
				var out []markPin
				for i, frame := range marks {
					age := float64(curFrame - frame)
					if age < 0 || age >= window {
						continue
					}
					pct := int(math.Round(math.Max(1, math.Min(98, 100-(age/window)*100))))
					out = append(out, markPin{idx: i, pct: pct})
				}
				return out
			}, func(a, b []markPin) bool {
				if len(a) != len(b) {
					return false
				}
				for i := range a {
					if a[i] != b[i] {
						return false
					}
				}
				return true
			})

			return core.Dynamic(func(cx *core.Scope) core.Node {
				p := st.host.Palette(cx)
				return core.View{
					TestID: "profiler-strip",
					Role:   core.RoleRegion,
					Label:  st.host.T("profiler.stripRegionLabel"),
					Style: core.Style{
						Height:      core.Pt(176),
						FlexShrink:  core.NoShrink,
						Background:  p.Panel,
						Borders:     core.Edges{Top: 1},
						BorderColor: p.Line,
						Padding:     core.Symmetric(12, 16),
						Gap:         8,
					},
					Children: []core.Node{
						// Header row: title, avg, p99, allocs/frame, legend, and button to open the full Profiler panel.
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Height:     core.Pt(28),
								Gap:        12,
							},
							Children: []core.Node{
								core.Text{
									TestID:  "profiler-strip-title",
									Content: st.host.T("profiler.stripTitle"),
									Style: core.Style{
										FontSize:   11,
										FontWeight: core.FontWeightSemibold,
										Color:      p.TextFaint,
									},
								},
								core.Text{
									TestID: "profiler-strip-avg",
									ContentFunc: func() string {
										s := snap.Get()
										avg := avgMs(s)
										if !s.HasReadout && len(s.Frames) == 0 {
											return st.host.T("profiler.avgEmpty")
										}
										return st.host.T("profiler.avgValue", l10n.Param("ms", fmt.Sprintf("%.1f", avg)))
									},
									Style: core.Style{
										FontSize:    12.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextSecondary,
									},
								},
								core.Text{
									TestID: "profiler-strip-p99",
									ContentFunc: func() string {
										s := snap.Get()
										if !s.HasReadout && len(s.Frames) == 0 {
											return st.host.T("profiler.p99Empty")
										}
										return st.host.T("profiler.p99Value", l10n.Param("ms", fmt.Sprintf("%.1f", p99Ms(s))))
									},
									Style: core.Style{
										FontSize:    12.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextMuted,
									},
								},
								core.Text{
									TestID: "profiler-strip-allocs",
									ContentFunc: func() string {
										s := snap.Get()
										if !s.HasReadout && len(s.Frames) == 0 {
											return st.host.T("profiler.allocsEmpty")
										}
										return st.host.T("profiler.allocsValue", l10n.Param("count", fmt.Sprintf("%.0f", s.Readout.AllocsPerFrame)))
									},
									Style: core.Style{
										FontSize:    12.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextMuted,
									},
								},
								core.View{Style: core.Style{FlexGrow: 1}},
								legendItem(p, p.Warning.Fg, st.host.T("profiler.legendOver")),
								legendItem(p, p.Removed.Fg, st.host.T("profiler.legendMissed")),
								actionButton(
									p,
									"profiler-strip-open",
									func() string {
										if snap.Get().Open {
											return st.host.T("profiler.hideProfiler")
										}
										return st.host.T("profiler.title")
									},
									st.host.T("profiler.openPanelLabel"),
									false,
									func() {
										st.SetOpen(!st.Open())
									},
								),
							},
						},
						// Bar chart with 8.3 ms / 16.7 ms lines, playhead bar, and spike callout pill.
						core.View{
							Style: core.Style{
								Height:   core.Pt(96),
								Position: core.Relative,
								Overflow: core.Hidden,
							},
							Children: []core.Node{
								core.Canvas{
									TestID: "profiler-strip-chart",
									Label:  st.host.T("profiler.stripChartLabel"),
									Style: core.Style{
										Width:  core.Pct(100),
										Height: core.Pct(100),
									},
									Draw: func(d *core.Drawing, size core.Size) {
										drawStripChart(d, size, p, snap.Get())
									},
								},
								core.Dynamic(func(cx *core.Scope) core.Node {
									s := snap.Get()
									if s.Spike == nil {
										return nil
									}
									// Anchor the pill near the spike's horizontal slot, clamped inside the strip width so it never clips.
									leftPct := float32(math.Max(12, math.Min(54, s.Spike.PositionFrac*100-6)))
									return core.View{
										TestID: "profiler-strip-spike",
										Role:   core.RoleButton,
										Label:  st.host.T("profiler.flame.spikeLabel"),
										Style: core.Style{
											Position:     core.Absolute,
											Left:         core.Pct(leftPct),
											Top:          core.Pt(2),
											Height:       core.Pt(20),
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Padding:      core.Symmetric(0, 8),
											CornerRadius: 10,
											Background:   ui.Alpha(p.Bg, 0.92),
											BorderWidth:  1,
											BorderColor:  ui.Alpha(p.Removed.Fg, 0.50),
											Cursor:       core.CursorPointer,
										},
										OnPress: func(core.PressEvent) {
											st.SelectSpikeFlameFrameFromUI()
										},
										Children: []core.Node{
											core.Text{
												Content: s.Spike.Label,
												Style: core.Style{
													FontSize:    11,
													FontVariant: core.FontTabularNums,
													Color:       p.Removed.Fg,
												},
											},
										},
									}
								}),
								core.Dynamic(func(cx *core.Scope) core.Node {
									pinData := pinsMemo.Get()
									if len(pinData) == 0 {
										return nil
									}
									pins := make([]core.Node, 0, len(pinData))
									for _, pin := range pinData {
										pins = append(pins, core.View{
											TestID:        fmt.Sprintf("profiler-strip-mark-pin-%d", pin.idx),
											PointerEvents: core.PointerEventsNone,
											Style: core.Style{
												Position:       core.Absolute,
												Left:           core.Pct(float32(pin.pct)),
												Top:            core.Pt(0),
												Width:          core.Pt(16),
												Height:         core.Pt(16),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												CornerRadius:   4,
												Background:     p.LineRaised,
											},
											Children: []core.Node{
												core.Icon{
													SVG:   lucide.Flag(),
													Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), Color: p.TextPrimary},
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
										Children: pins,
									}
								}),
							},
						},
						// Axis row: −60 s, −30 s, CPU vs GPU bound readout when supported, and now (or paused).
						core.View{
							TestID: "profiler-strip-axis",
							Style: core.Style{
								Direction:      core.Row,
								JustifyContent: core.JustifySpaceBetween,
								AlignItems:     core.AlignCenter,
								Gap:            10,
							},
							Children: []core.Node{
								core.Text{
									Content: st.host.T("profiler.axis60s"),
									Style:   core.Style{FontSize: 11, Color: p.TextFaint},
								},
								core.Text{
									Content: st.host.T("profiler.axis30s"),
									Style:   core.Style{FontSize: 11, Color: p.TextFaint},
								},
								core.Dynamic(func(cx *core.Scope) core.Node {
									s := snap.Get()
									if !s.GPUTimingSupported {
										return nil
									}
									gpuMs := avgGPUMs(s)
									if gpuMs <= 0 && len(s.GPUPasses) == 0 {
										return nil
									}
									cpuMs := avgMs(s)
									gpuBound := isGPUBound(cpuMs, gpuMs)
									boundKey := "profiler.gpu.boundCPU"
									fg := p.Accent.Fg
									bg := ui.Alpha(p.Accent.Fg, 0.12)
									border := ui.Alpha(p.Accent.Fg, 0.40)
									if gpuBound {
										boundKey = "profiler.gpu.boundGPU"
										fg = p.Warning.Fg
										bg = ui.Alpha(p.Warning.Fg, 0.14)
										border = ui.Alpha(p.Warning.Fg, 0.45)
									}
									return core.View{
										TestID: "profiler-strip-gpu-bound",
										Style: core.Style{
											Height:       core.Pt(18),
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          6,
											Padding:      core.Symmetric(0, 8),
											CornerRadius: 9,
											Background:   bg,
											BorderWidth:  1,
											BorderColor:  border,
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Width:        core.Pt(8),
													Height:       core.Pt(2),
													CornerRadius: 1,
													Background:   p.Accent.Fg,
												},
											},
											core.Text{
												Content: st.host.T("profiler.gpu.stripSummary",
													l10n.Param("ms", fmt.Sprintf("%.1f", gpuMs)),
													l10n.Param("bound", st.host.T(boundKey)),
												),
												Style: core.Style{
													FontSize:    10.5,
													FontWeight:  core.FontWeightMedium,
													FontVariant: core.FontTabularNums,
													Color:       fg,
												},
											},
										},
									}
								}),
								core.Text{
									TestID: "profiler-strip-now",
									ContentFunc: func() string {
										if snap.Get().Connected {
											return st.host.T("profiler.axisNow")
										}
										return st.host.T("profiler.axisPaused")
									},
									Style: core.Style{FontSize: 11, Color: p.TextFaint},
								},
							},
						},
					},
				}
			})
		},
	}
}

// PanelView renders the full docked Profiler panel below the viewport while st.Open reports true.
// It charts frame, update and draw time, FPS, allocations per frame, GC and asset memory over time, lists profiler zones from game_perf_zones sorted by cost, and provides Reset (game_perf_reset) and Chrome/Perfetto trace export through gamedebug.Profiler.WriteChromeTrace.
func PanelView(cx *core.Scope, st *State, rev *core.Signal[uint64]) core.Node {
	open := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return st.Open()
	})
	seq := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return st.Seq()
	})
	snap := core.NewMemoFunc(cx, func() Snapshot {
		_ = seq.Get()
		return st.Snapshot()
	}, snapshotsEqual)
	isMonitorsTab := core.NewMemo(cx, func() bool {
		return snap.Get().Metric == MetricMonitors
	})
	isProfilesTab := core.NewMemo(cx, func() bool {
		return snap.Get().Metric == MetricProfiles
	})
	isGPUTab := core.NewMemo(cx, func() bool {
		return snap.Get().Metric == MetricGPU
	})
	isFrameDebugTab := core.NewMemo(cx, func() bool {
		return snap.Get().Metric == MetricFrameDebug
	})
	isFlamegraphTab := core.NewMemo(cx, func() bool {
		return snap.Get().Metric == MetricFlamegraph
	})
	isMemoryTab := core.NewMemo(cx, func() bool {
		return snap.Get().Metric == MetricMemory
	})

	return core.Show{
		When: open.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				p := st.host.Palette(cx)

				metricTab := func(testID string, metric Metric) core.Node {
					metricLabel := metricLabel(st, metric)
					return core.View{
						TestID: testID,
						Role:   core.RoleButton,
						Label:  st.host.T("profiler.chartMetricLabel", l10n.Param("metric", metricLabel)),
						StyleFunc: func() core.Style {
							active := snap.Get().Metric == metric
							bg := p.Panel
							border := p.Line
							if active {
								bg = p.LineRaised
								border = p.LineRaised
							}
							return core.Style{
								Height:         core.Pt(28),
								MinWidth:       core.Pt(28),
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Padding:        core.Symmetric(0, 10),
								CornerRadius:   6,
								Background:     bg,
								BorderWidth:    1,
								BorderColor:    border,
								Hover:          &core.Style{Background: p.Raised},
								FocusVisible:   p.FocusRing(2),
							}
						},
						OnPress: func(core.PressEvent) {
							st.SetMetric(metric)
						},
						Children: []core.Node{
							core.Text{
								Content: metricLabel,
								StyleFunc: func() core.Style {
									fg := p.TextMuted
									if snap.Get().Metric == metric {
										fg = p.TextPrimary
									}
									return core.Style{
										FontSize:   12,
										FontWeight: core.FontWeightMedium,
										Color:      fg,
									}
								},
							},
						},
					}
				}

				zonesList := core.Dynamic(func(cx *core.Scope) core.Node {
					s := snap.Get()
					if len(s.Zones) == 0 {
						msg := st.host.T("profiler.zonesEmpty")
						if !s.Connected {
							msg = st.host.T("profiler.zonesDisconnected")
						}
						return core.Text{
							TestID:  "profiler-zones-empty",
							Content: msg,
							Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
						}
					}

					maxCost := 0.0
					for _, z := range s.Zones {
						if z.LastMs > maxCost {
							maxCost = z.LastMs
						}
						if z.AvgMs > maxCost {
							maxCost = z.AvgMs
						}
					}
					if maxCost <= 0 {
						maxCost = 1
					}

					rows := make([]core.Node, 0, len(s.Zones))
					for i, z := range s.Zones {
						barColor := p.Accent.Fg
						if z.LastMs > missedThresholdMs {
							barColor = p.Removed.Fg
						} else if z.LastMs > overThresholdMs {
							barColor = p.Warning.Fg
						}
						pct := float32(math.Min(100, math.Max(4, (z.LastMs/maxCost)*100)))
						rows = append(rows, core.View{
							TestID: fmt.Sprintf("profiler-zone-%d", i),
							Style: core.Style{
								Height:       core.Pt(28),
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          8,
								Padding:      core.Symmetric(0, 8),
								CornerRadius: 6,
								Background:   p.Panel,
								FocusVisible: p.FocusRing(-2),
							},
							Children: []core.Node{
								core.Text{
									Content: z.Name,
									Style: core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   11.5,
										Color:      p.TextSecondary,
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										Overflow:   core.Hidden,
									},
								},
								core.View{
									Style: core.Style{
										Width:        core.Pt(48),
										FlexShrink:   core.NoShrink,
										Height:       core.Pt(6),
										CornerRadius: 3,
										Background:   p.LineRaised,
										Overflow:     core.Hidden,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												Width:        core.Pct(pct),
												Height:       core.Pct(100),
												CornerRadius: 3,
												Background:   barColor,
											},
										},
									},
								},
								core.Text{
									Content: fmt.Sprintf("%.2f ms", z.LastMs),
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    11.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextPrimary,
										Width:       core.Pt(62),
										FlexShrink:  core.NoShrink,
										TextAlign:   core.TextAlignRight,
									},
								},
								core.Text{
									Content: fmt.Sprintf("%.2f", z.AvgMs),
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    11.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextMuted,
										Width:       core.Pt(48),
										FlexShrink:  core.NoShrink,
										TextAlign:   core.TextAlignRight,
									},
								},
								core.Text{
									Content: fmt.Sprintf("%.2f", z.MaxMs),
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    11.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextFaint,
										Width:       core.Pt(48),
										FlexShrink:  core.NoShrink,
										TextAlign:   core.TextAlignRight,
									},
								},
								core.Text{
									Content: fmt.Sprintf("×%d", z.Calls),
									Style: core.Style{
										FontFamily:  core.FontMonospace,
										FontSize:    11.5,
										FontVariant: core.FontTabularNums,
										Color:       p.TextFaint,
										Width:       core.Pt(44),
										FlexShrink:  core.NoShrink,
										TextAlign:   core.TextAlignRight,
									},
								},
							},
						})
					}
					return core.View{Style: core.Style{Gap: 4}, Children: rows}
				})

				return core.View{
					TestID: "profiler-panel",
					Role:   core.RoleRegion,
					Label:  st.host.T("profiler.title"),
					Style: st.host.DockedStyle(cx, core.Style{
						Height:      core.Pt(320),
						FlexShrink:  core.NoShrink,
						Background:  p.Panel,
						Borders:     core.Edges{Top: 1},
						BorderColor: p.Line,
						Padding:     core.Symmetric(10, 14),
						Gap:         8,
					}),
					Children: []core.Node{
						// Top bar row 1: title, connection pill, and profiler actions.
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Height:     core.Pt(28),
								FlexShrink: core.NoShrink,
								Gap:        8,
							},
							Children: []core.Node{
								core.Text{
									TestID:  "profiler-panel-title",
									Content: st.host.T("profiler.panelTitle"),
									Style: core.Style{
										FontSize:   11,
										FontWeight: core.FontWeightSemibold,
										Color:      p.TextFaint,
									},
								},
								core.View{
									TestID: "profiler-status-pill",
									StyleFunc: func() core.Style {
										s := snap.Get()
										bg := p.Raised
										border := p.LineRaised
										if s.Connected {
											bg = ui.Alpha(p.Added.Fg, 0.12)
											border = ui.Alpha(p.Added.Fg, 0.45)
										}
										return core.Style{
											Height:       core.Pt(24),
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          8,
											Padding:      core.Symmetric(0, 12),
											CornerRadius: 12,
											Background:   bg,
											BorderWidth:  1,
											BorderColor:  border,
										}
									},
									Children: []core.Node{
										core.View{
											StyleFunc: func() core.Style {
												dot := p.TextFaint
												if snap.Get().Connected {
													dot = p.Added.Fg
												}
												return core.Style{
													Width:        core.Pt(6),
													Height:       core.Pt(6),
													CornerRadius: 3,
													Background:   dot,
												}
											},
										},
										core.Text{
											ContentFunc: func() string {
												return snap.Get().SourceLabel
											},
											Style: core.Style{
												FontSize:   11.5,
												FontWeight: core.FontWeightMedium,
												Color:      p.TextSecondary,
											},
										},
									},
								},
								core.View{Style: core.Style{FlexGrow: 1}},
								actionButton(
									p,
									"profiler-record-cpu",
									func() string {
										if snap.Get().ProfileRecording {
											return st.host.T("profiler.recordingCPU")
										}
										return st.host.T("profiler.recordCPU")
									},
									st.host.T("profiler.recordCPULabel"),
									false,
									func() {
										st.RecordCPUProfileFromUI()
									},
								),
								actionButton(
									p,
									"profiler-heap-snapshot",
									func() string { return st.host.T("profiler.heapSnapshot") },
									st.host.T("profiler.heapSnapshotLabel"),
									false,
									func() {
										st.CaptureHeapProfileFromUI()
									},
								),
								actionButton(
									p,
									"profiler-reset",
									func() string { return st.host.T("profiler.reset") },
									st.host.T("profiler.resetLabel"),
									false,
									func() {
										st.ResetFromUI()
									},
								),
								actionButton(
									p,
									"profiler-export",
									func() string { return st.host.T("profiler.exportTrace") },
									st.host.T("profiler.exportTraceLabel"),
									true,
									func() {
										st.ExportTraceFromUI()
									},
								),
								actionButton(
									p,
									"profiler-close",
									func() string { return st.host.T("profiler.close") },
									st.host.T("profiler.closeLabel"),
									false,
									func() {
										st.SetOpen(false)
									},
								),
							},
						},
						// Top bar row 2: metric tabs.
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Height:     core.Pt(28),
								FlexShrink: core.NoShrink,
								Gap:        6,
							},
							Children: []core.Node{
								metricTab("profiler-tab-frame", MetricFrame),
								metricTab("profiler-tab-flamegraph", MetricFlamegraph),
								metricTab("profiler-tab-gpu", MetricGPU),
								metricTab("profiler-tab-frame-debug", MetricFrameDebug),
								metricTab("profiler-tab-fps", MetricFPS),
								metricTab("profiler-tab-gc", MetricAllocsGC),
								metricTab("profiler-tab-memory", MetricMemory),
								metricTab("profiler-tab-monitors", MetricMonitors),
								metricTab("profiler-tab-profiles", MetricProfiles),
							},
						},
						// Main body: either the full-width sampled CPU/heap functions view (Profiles tab)
						// or the split charts + KPIs + zones/monitors view, wrapped in a vertical ScrollView
						// so a short bottom dock can still scroll through the full KPIs, chart and tables.
						ui.ScrollView{
							TestID: "profiler-body-scroll",
							Style: core.Style{
								FlexGrow:  1,
								FlexBasis: core.Pt(0),
								MinHeight: core.Pt(0),
							},
							ContentStyle: core.Style{
								MinHeight: core.Pct(100),
							},
							EdgeColor: func() core.Color { return p.Panel },
							Children: []core.Node{
								core.Dynamic(func(cx *core.Scope) core.Node {
									if isFlamegraphTab.Get() {
										return flamegraphMainView(cx, st, p, snap)
									}
									if isProfilesTab.Get() {
										return profilesMainView(cx, st, p, snap)
									}
									if isFrameDebugTab.Get() {
										return frameDebugMainView(cx, st, p, snap)
									}
									var mainChartW float32
									return core.View{
										Style: core.Style{
											Direction: core.Row,
											FlexGrow:  1,
											MinHeight: core.Pt(220),
											Gap:       16,
											Overflow:  core.Hidden,
										},
										Children: []core.Node{
											// Left column: 4 KPI cards + main time-series chart.
											core.View{
												Style: core.Style{
													FlexGrow:  1,
													FlexBasis: core.Pt(0),
													Gap:       8,
													Overflow:  core.Hidden,
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Direction: core.Row,
															Gap:       8,
														},
														Children: []core.Node{
															kpiCard(st, p, "profiler-kpi-frame", st.host.T("profiler.kpi.frame"), func() string {
																s := snap.Get()
																if !s.HasReadout && len(s.Frames) == 0 {
																	return "— ms"
																}
																return fmt.Sprintf("%.2f ms", avgMs(s))
															}, func() string {
																s := snap.Get()
																if !s.HasReadout && len(s.Frames) == 0 {
																	return st.host.T("profiler.kpi.frameSubEmpty")
																}
																if s.GPUTimingSupported {
																	if gpuMs := avgGPUMs(s); gpuMs > 0 {
																		return st.host.T("profiler.kpi.frameSubGPU",
																			l10n.Param("update", fmt.Sprintf("%.1f", s.Readout.UpdateMs)),
																			l10n.Param("draw", fmt.Sprintf("%.1f", s.Readout.DrawMs)),
																			l10n.Param("gpu", fmt.Sprintf("%.1f", gpuMs)),
																		)
																	}
																}
																return st.host.T("profiler.kpi.frameSub",
																	l10n.Param("update", fmt.Sprintf("%.1f", s.Readout.UpdateMs)),
																	l10n.Param("draw", fmt.Sprintf("%.1f", s.Readout.DrawMs)),
																	l10n.Param("p99", fmt.Sprintf("%.1f", p99Ms(s))),
																)
															}, func() core.Color {
																avg := avgMs(snap.Get())
																if avg > missedThresholdMs {
																	return p.Removed.Fg
																}
																if avg > overThresholdMs {
																	return p.Warning.Fg
																}
																return p.TextPrimary
															}, func() bool { return snap.Get().Metric == MetricFrame }, func() { st.SetMetric(MetricFrame) }),

															kpiCard(st, p, "profiler-kpi-fps", st.host.T("profiler.kpi.fps"), func() string {
																s := snap.Get()
																if !s.HasReadout && len(s.Frames) == 0 {
																	return "— fps"
																}
																return fmt.Sprintf("%.1f fps", s.Readout.FPS)
															}, func() string {
																s := snap.Get()
																if !s.Readout.Sources.DrawStats && !s.Readout.Sources.Render3D {
																	return st.host.T("profiler.kpi.framesCount", l10n.Param("count", len(s.Frames)))
																}
																return st.host.T("profiler.kpi.drawStats",
																	l10n.Param("calls", s.Readout.DrawCalls),
																	l10n.Param("sprites", s.Readout.Sprites),
																)
															}, func() core.Color {
																s := snap.Get()
																if !s.HasReadout {
																	return p.TextPrimary
																}
																if s.Readout.FPS > 0 && s.Readout.FPS < 30 {
																	return p.Removed.Fg
																}
																if s.Readout.FPS > 0 && s.Readout.FPS < 55 {
																	return p.Warning.Fg
																}
																return p.Added.Fg
															}, func() bool { return snap.Get().Metric == MetricFPS }, func() { st.SetMetric(MetricFPS) }),

															kpiCard(st, p, "profiler-kpi-gc", st.host.T("profiler.kpi.allocsGC"), func() string {
																s := snap.Get()
																if !s.HasReadout {
																	return st.host.T("profiler.kpi.allocsEmpty")
																}
																return st.host.T("profiler.kpi.allocsValue", l10n.Param("count", fmt.Sprintf("%.1f", s.Readout.AllocsPerFrame)))
															}, func() string {
																s := snap.Get()
																if !s.HasReadout {
																	return st.host.T("profiler.kpi.gcSubEmpty")
																}
																return st.host.T("profiler.kpi.gcSub",
																	l10n.Param("heap", formatUintBytes(s.Readout.HeapBytes)),
																	l10n.Param("gc", s.Readout.GCCount),
																	l10n.Param("hitches", s.Readout.GCRecentHitches),
																)
															}, func() core.Color {
																if snap.Get().Readout.GCRecentHitches > 0 {
																	return p.Warning.Fg
																}
																return p.TextPrimary
															}, func() bool { return snap.Get().Metric == MetricAllocsGC }, func() { st.SetMetric(MetricAllocsGC) }),

															kpiCard(st, p, "profiler-kpi-memory", st.host.T("profiler.kpi.assetMemory"), func() string {
																s := snap.Get()
																if s.Readout.AssetMemory == nil {
																	return "—"
																}
																return formatBytes(s.Readout.AssetMemory.TotalBytes)
															}, func() string {
																s := snap.Get()
																if s.Readout.AssetMemory == nil {
																	return st.host.T("profiler.kpi.untracked")
																}
																am := s.Readout.AssetMemory
																if am.TotalBudget > 0 {
																	return st.host.T("profiler.kpi.memoryBudget",
																		l10n.Param("budget", formatBytes(am.TotalBudget)),
																		l10n.Param("groups", len(am.Groups)),
																	)
																}
																return st.host.T("profiler.kpi.memoryGroups", l10n.Param("groups", len(am.Groups)))
															}, func() core.Color {
																if am := snap.Get().Readout.AssetMemory; am != nil && am.OverBudget {
																	return p.Removed.Fg
																}
																return p.TextPrimary
															}, func() bool { return snap.Get().Metric == MetricMemory }, func() { st.SetMetric(MetricMemory) }),
														},
													},
													core.View{
														TestID: "profiler-chart-hit",
														Style: core.Style{
															FlexGrow:     1,
															MinHeight:    core.Pt(130),
															Background:   p.Bg,
															CornerRadius: 8,
															BorderWidth:  1,
															BorderColor:  p.LineRaised,
															Padding:      core.All(8),
															Overflow:     core.Hidden,
														},
														OnMouseDown: func(ev core.MouseButtonEvent) {
															s := st.Snapshot()
															if s.Metric != MetricFrame || len(s.Frames) == 0 || mainChartW <= 4 {
																return
															}
															visCount := min(len(s.Frames), stripBars)
															slotW := (mainChartW - 4) / float32(stripBars)
															if slotW <= 0 {
																return
															}
															localX := float32(ev.Position.X) - 8
															slot := int(math.Floor(float64(localX / slotW)))
															startSlot := stripBars - visCount
															barIdx := slot - startSlot
															if barIdx < 0 || barIdx >= visCount {
																return
															}
															st.SelectTimelineBarFromUI(barIdx, visCount)
														},
														Children: []core.Node{
															core.Canvas{
																TestID: "profiler-chart",
																Label:  st.host.T("profiler.mainChartLabel"),
																Style: core.Style{
																	Width:  core.Pct(100),
																	Height: core.Pct(100),
																},
																Draw: func(d *core.Drawing, size core.Size) {
																	mainChartW = float32(size.Width)
																	drawMainChart(st, d, size, p, snap.Get())
																},
															},
														},
													},
												},
											},
											// Right column: GPU passes table (for GPU tab), per-asset memory table (for Memory tab), searchable grouped Monitors list (for Monitors tab), or Profiler zones table.
											core.Dynamic(func(cx *core.Scope) core.Node {
												if isGPUTab.Get() {
													return gpuPassesRightPanel(st, p, snap)
												}
												if isMemoryTab.Get() {
													return memoryAssetsRightPanel(cx, st, p, snap)
												}
												if isMonitorsTab.Get() {
													return monitorsRightPanel(st, p, snap)
												}
												return core.View{
													TestID: "profiler-zones-panel",
													Style: core.Style{
														Width:        core.Pt(440),
														FlexShrink:   core.NoShrink,
														Background:   p.Raised,
														CornerRadius: 8,
														BorderWidth:  1,
														BorderColor:  p.LineRaised,
														Padding:      core.Symmetric(8, 12),
														Gap:          8,
														Overflow:     core.Hidden,
													},
													Children: []core.Node{
														core.View{
															Style: core.Style{
																Direction:      core.Row,
																AlignItems:     core.AlignCenter,
																JustifyContent: core.JustifySpaceBetween,
															},
															Children: []core.Node{
																core.Text{
																	TestID: "profiler-zones-title",
																	ContentFunc: func() string {
																		s := snap.Get()
																		return st.host.T("profiler.zonesTitle", l10n.Param("count", len(s.Zones)))
																	},
																	Style: core.Style{
																		FontSize:   11,
																		FontWeight: core.FontWeightSemibold,
																		Color:      p.TextFaint,
																	},
																},
																core.Text{
																	TestID: "profiler-frames-count",
																	ContentFunc: func() string {
																		s := snap.Get()
																		if s.LastError != "" {
																			return st.host.T("profiler.errorPrefix", l10n.Param("error", s.LastError))
																		}
																		return st.host.T("profiler.recordedFrames", l10n.Param("count", len(s.Frames)))
																	},
																	StyleFunc: func() core.Style {
																		c := p.TextFaint
																		if snap.Get().LastError != "" {
																			c = p.Removed.Fg
																		}
																		return core.Style{
																			FontSize:    11,
																			FontVariant: core.FontTabularNums,
																			Color:       c,
																		}
																	},
																},
															},
														},
														core.View{
															Style: core.Style{
																Direction:   core.Row,
																AlignItems:  core.AlignCenter,
																Gap:         8,
																Padding:     core.Edges{Left: 8, Right: 8, Bottom: 4},
																Borders:     core.Edges{Bottom: 1},
																BorderColor: p.Line,
															},
															Children: []core.Node{
																core.Text{Content: st.host.T("profiler.col.zone"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
																core.View{Style: core.Style{Width: core.Pt(48), FlexShrink: core.NoShrink}},
																core.Text{Content: st.host.T("profiler.col.last"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(62), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
																core.Text{Content: st.host.T("profiler.col.avg"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(48), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
																core.Text{Content: st.host.T("profiler.col.max"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(48), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
																core.Text{Content: st.host.T("profiler.col.calls"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(44), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
															},
														},
														ui.ScrollView{
															Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
															Children: []core.Node{zonesList},
														},
													},
												}
											}),
										},
									}
								}),
							},
						},
					},
				}
			})
		},
	}
}

func legendItem(p theme.Palette, swatch core.Color, label string) core.Node {
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        4,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(8),
					Height:       core.Pt(8),
					CornerRadius: 2,
					Background:   swatch,
				},
			},
			core.Text{
				Content: label,
				Style: core.Style{
					FontSize: 11.5,
					Color:    p.TextFaint,
				},
			},
		},
	}
}

func actionButton(p theme.Palette, testID string, textFunc func() string, label string, primary bool, onPress func()) core.Node {
	bg := p.Raised
	fg := p.TextSecondary
	border := p.LineRaised
	weight := core.FontWeightMedium
	if primary {
		// Spec contrast rule: OnFill ink on Accent fill (>= 4.5:1 AA in Dark and Light).
		bg = p.Accent.Fg
		fg = p.Accent.OnFill
		border = p.Accent.Fg
		weight = core.FontWeightSemibold
	}
	return core.View{
		TestID: testID,
		Role:   core.RoleButton,
		Label:  label,
		Style: core.Style{
			Height:         core.Pt(28),
			MinWidth:       core.Pt(28),
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.Symmetric(0, 12),
			CornerRadius:   8,
			Background:     bg,
			BorderWidth:    1,
			BorderColor:    border,
			FocusVisible:   p.FocusRing(2),
		},
		OnPress: func(core.PressEvent) {
			onPress()
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: textFunc,
				Style: core.Style{
					FontSize:   12,
					FontWeight: weight,
					Color:      fg,
				},
			},
		},
	}
}

func metricLabel(st *State, m Metric) string {
	switch m {
	case MetricFrame:
		return st.host.T("profiler.metric.frame")
	case MetricFPS:
		return st.host.T("profiler.metric.fps")
	case MetricAllocsGC:
		return st.host.T("profiler.metric.allocsGC")
	case MetricMemory:
		return st.host.T("profiler.metric.memory")
	case MetricMonitors:
		return st.host.T("profiler.metric.monitors")
	case MetricProfiles:
		return st.host.T("profiler.metric.profiles")
	case MetricGPU:
		return st.host.T("profiler.metric.gpu")
	case MetricFrameDebug:
		return st.host.T("profiler.metric.frameDebug")
	case MetricFlamegraph:
		return st.host.T("profiler.metric.flamegraph")
	default:
		return m.String()
	}
}

func kpiCard(st *State, p theme.Palette, testID, title string, valueFunc, subFunc func() string, valueColor func() core.Color, active func() bool, onPress func()) core.Node {
	return core.View{
		TestID: testID,
		Role:   core.RoleButton,
		Label:  st.host.T("profiler.inspectCardLabel", l10n.Param("title", title)),
		StyleFunc: func() core.Style {
			border := p.LineRaised
			if active() {
				border = p.Accent.Fg
			}
			return core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				Background:   p.Raised,
				CornerRadius: 8,
				BorderWidth:  1,
				BorderColor:  border,
				Padding:      core.Symmetric(8, 12),
				Gap:          4,
				FocusVisible: p.FocusRing(2),
			}
		},
		OnPress: func(core.PressEvent) {
			onPress()
		},
		Children: []core.Node{
			core.Text{
				Content: title,
				Style: core.Style{
					FontSize:   11,
					FontWeight: core.FontWeightSemibold,
					Color:      p.TextFaint,
				},
			},
			core.Text{
				ContentFunc: valueFunc,
				StyleFunc: func() core.Style {
					return core.Style{
						FontFamily:  core.FontMonospace,
						FontSize:    14,
						FontWeight:  core.FontWeightSemibold,
						FontVariant: core.FontTabularNums,
						Color:       valueColor(),
					}
				},
			},
			core.Text{
				ContentFunc: subFunc,
				Style: core.Style{
					FontFamily:  core.FontMonospace,
					FontSize:    11,
					FontVariant: core.FontTabularNums,
					Color:       p.TextMuted,
				},
			},
		},
	}
}

func avgMs(s Snapshot) float64 {
	if s.Readout.FrameMs > 0 {
		return s.Readout.FrameMs
	}
	if len(s.Frames) == 0 {
		return 0
	}
	var sum float64
	for _, f := range s.Frames {
		sum += f.FrameMs
	}
	return sum / float64(len(s.Frames))
}

func p99Ms(s Snapshot) float64 {
	if s.Readout.P99FrameMs > 0 {
		return s.Readout.P99FrameMs
	}
	if len(s.Frames) == 0 {
		return 0
	}
	vals := make([]float64, len(s.Frames))
	for i, f := range s.Frames {
		vals[i] = f.FrameMs
	}
	slices.Sort(vals)
	idx := (99*(len(vals)-1) + 99) / 100
	if idx >= len(vals) {
		idx = len(vals) - 1
	}
	return vals[idx]
}

// drawStripChart renders the PlayMode.dc.html 60 s frame time bar strip with 8.3 ms & 16.7 ms lines and a right-edge playhead bar.
func drawStripChart(d *core.Drawing, size core.Size, p theme.Palette, s Snapshot) {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return
	}
	w := float32(size.Width)
	h := float32(size.Height)
	barAreaH := h - 16
	if barAreaH < 24 {
		barAreaH = h
	}

	// Scale matches PlayMode.dc.html: baseline 20 ms fills barAreaH, expanding only if a spike exceeds 20 ms.
	maxMs := 20.0
	visibleStart := 0
	if len(s.Frames) > stripBars {
		visibleStart = len(s.Frames) - stripBars
	}
	visible := s.Frames[visibleStart:]
	for _, f := range visible {
		if f.FrameMs > maxMs {
			maxMs = f.FrameMs * 1.1
		}
		if s.GPUTimingSupported && f.GPUMs > maxMs {
			maxMs = f.GPUMs * 1.1
		}
	}

	d.Save()
	d.SetFillColor(p.Panel).FillRect(0, 0, w, h)

	yForMs := func(ms float64) float32 {
		ratio := float32(ms / maxMs)
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		return h - ratio*barAreaH
	}

	// 8.3 ms warning line (dashed) and 16.7 ms missed-frame line (solid), matching Spec tokens.
	y8 := yForMs(overThresholdMs)
	d.Save()
	d.SetStrokeColor(p.LineRaised).
		SetLineWidth(1).
		SetLineDash(3, 3).
		BeginPath().
		MoveTo(0, y8).
		LineTo(w, y8).
		Stroke()
	d.Restore()

	y16 := yForMs(missedThresholdMs)
	d.Save()
	d.SetStrokeColor(p.LineRaised).
		SetLineWidth(1).
		BeginPath().
		MoveTo(0, y16).
		LineTo(w, y16).
		Stroke()
	d.Restore()

	labelFont := core.Font{Family: core.FontMonospace, Size: 10.5}
	d.SetFillColor(p.TextFaint).FillText("16.7 ms", 0, max(float32(11), y16-3), labelFont)
	if y8-y16 >= 14 {
		d.SetFillColor(p.TextFaint).FillText("8.3 ms", 0, y8-3, labelFont)
	}

	// Draw up to 150 bars right-aligned to the "now" cursor.
	slotW := (w - 4) / float32(stripBars)
	gap := float32(1)
	if slotW <= 2 {
		gap = 0
	}
	barW := max(float32(1), slotW-gap)
	startSlot := stripBars - len(visible)
	barNormal := ui.Alpha(p.TextFaint, 0.45)

	for i, f := range visible {
		x := float32(startSlot+i) * slotW
		bh := float32((f.FrameMs / maxMs) * float64(barAreaH))
		if bh < 2 {
			bh = 2
		}
		if bh > barAreaH {
			bh = barAreaH
		}
		col := barNormal
		if f.FrameMs > missedThresholdMs {
			col = p.Removed.Fg
		} else if f.FrameMs > overThresholdMs {
			col = p.Warning.Fg
		}
		d.SetFillColor(col).BeginPath().RoundRect(x, h-bh, barW, bh, 1).Fill()
	}

	// Overlay GPU execution time curve on top of CPU frame bars when supported so CPU vs GPU bound is immediately visible.
	if s.GPUTimingSupported {
		started := false
		d.Save()
		d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.75).BeginPath()
		for i, f := range visible {
			if !f.HasGPU && f.GPUMs <= 0 {
				started = false
				continue
			}
			x := float32(startSlot+i)*slotW + barW/2
			y := yForMs(f.GPUMs)
			if !started {
				d.MoveTo(x, y)
				started = true
			} else {
				d.LineTo(x, y)
			}
		}
		if started {
			d.Stroke()
		}
		d.Restore()
	}

	// Right-edge 2 px "now" playhead bar in text strong.
	d.SetFillColor(p.TextPrimary).BeginPath().RoundRect(max(float32(0), w-2), 0, 2, h, 1).Fill()
	d.Restore()
}

// drawMainChart renders the selected time-series chart in the full Profiler panel using only Spec tokens.
func drawMainChart(st *State, d *core.Drawing, size core.Size, p theme.Palette, s Snapshot) {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return
	}
	w := float32(size.Width)
	h := float32(size.Height)

	d.Save()
	d.SetFillColor(p.Bg).FillRect(0, 0, w, h)

	if s.Metric == MetricMonitors {
		drawMonitorsChart(st, d, p, w, h, s)
		d.Restore()
		return
	}
	if s.Metric == MetricGPU {
		drawGPUChart(st, d, p, w, h, s)
		d.Restore()
		return
	}

	if len(s.Frames) == 0 {
		msg := st.host.T("profiler.chart.waiting")
		if !s.Connected {
			msg = st.host.T("profiler.chart.disconnected")
		}
		d.SetFillColor(p.TextFaint).FillText(msg, 12, h/2+4, core.Font{Size: 12})
		d.Restore()
		return
	}

	visibleStart := 0
	if len(s.Frames) > stripBars {
		visibleStart = len(s.Frames) - stripBars
	}
	frames := s.Frames[visibleStart:]

	switch s.Metric {
	case MetricFrame:
		drawFrameBreakdownChart(st, d, p, w, h, frames, s.GPUTimingSupported)
	case MetricFPS:
		drawFPSChart(d, p, w, h, frames)
	case MetricAllocsGC:
		drawAllocsGCChart(st, d, p, w, h, frames)
	case MetricMemory:
		drawMemoryChart(st, d, p, w, h, frames, s.Readout.AssetMemory)
	}
	d.Restore()
}

func drawFrameBreakdownChart(st *State, d *core.Drawing, p theme.Palette, w, h float32, frames []Frame, showGPU bool) {
	topPad := float32(18)
	plotH := max(float32(16), h-topPad)
	maxMs := 20.0
	hasGPUData := false
	for _, f := range frames {
		if f.FrameMs > maxMs {
			maxMs = f.FrameMs * 1.1
		}
		if showGPU && (f.HasGPU || f.GPUMs > 0) {
			hasGPUData = true
			if f.GPUMs > maxMs {
				maxMs = f.GPUMs * 1.1
			}
		}
	}

	yFor := func(ms float64) float32 {
		r := float32(ms / maxMs)
		if r > 1 {
			r = 1
		}
		return h - r*plotH
	}

	// Reference lines at 8.3 ms and 16.7 ms.
	for _, th := range []struct {
		ms    float64
		label string
		dash  bool
	}{
		{overThresholdMs, "8.3 ms", true},
		{missedThresholdMs, "16.7 ms", false},
	} {
		y := yFor(th.ms)
		d.Save()
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1)
		if th.dash {
			d.SetLineDash(3, 3)
		}
		d.BeginPath().MoveTo(0, y).LineTo(w, y).Stroke()
		d.Restore()
		d.SetFillColor(p.TextFaint).FillText(th.label, 4, max(topPad, y-3), core.Font{Family: core.FontMonospace, Size: 10})
	}

	slotW := (w - 4) / float32(stripBars)
	gap := float32(1)
	if slotW <= 2 {
		gap = 0
	}
	barW := max(float32(1), slotW-gap)
	startSlot := stripBars - len(frames)
	barNormal := ui.Alpha(p.TextFaint, 0.45)

	for i, f := range frames {
		x := float32(startSlot+i) * slotW
		totH := float32((max(0.0, f.FrameMs) / maxMs) * float64(plotH))
		updH := float32((max(0.0, f.UpdateMs) / maxMs) * float64(plotH))
		drwH := float32((max(0.0, f.DrawMs) / maxMs) * float64(plotH))
		if totH < 2 && f.FrameMs > 0 {
			totH = 2
		}
		if totH > plotH {
			totH = plotH
		}
		if updH > plotH {
			updH = plotH
		}
		if updH+drwH > plotH {
			drwH = max(float32(0), plotH-updH)
		}

		// Remaining frame time (idle/overhead), colored warning/problem on spikes.
		bgCol := barNormal
		if f.FrameMs > missedThresholdMs {
			bgCol = p.Removed.Fg
		} else if f.FrameMs > overThresholdMs {
			bgCol = p.Warning.Fg
		}
		d.SetFillColor(bgCol).FillRect(x, h-totH, barW, totH)
		if updH > 0 {
			d.SetFillColor(p.Accent.Fg).FillRect(x, h-updH, barW, updH)
		}
		if drwH > 0 {
			d.SetFillColor(p.Changed.Fg).FillRect(x, h-updH-drwH, barW, drwH)
		}
		if f.GCHitch {
			d.SetFillColor(p.Agent.Fg).FillRect(x, topPad, barW, 3)
		}
	}

	if showGPU && hasGPUData {
		started := false
		d.Save()
		d.SetStrokeColor(p.Added.Fg).SetLineWidth(1.75).BeginPath()
		for i, f := range frames {
			if !f.HasGPU && f.GPUMs <= 0 {
				started = false
				continue
			}
			x := float32(startSlot+i)*slotW + barW/2
			y := yFor(f.GPUMs)
			if !started {
				d.MoveTo(x, y)
				started = true
			} else {
				d.LineTo(x, y)
			}
		}
		if started {
			d.Stroke()
		}
		d.Restore()
	}

	// Compact inline legend in top-right corner using Spec tokens.
	font := core.Font{Family: core.FontMonospace, Size: 10}
	if showGPU && hasGPUData {
		d.SetFillColor(p.Added.Fg).FillRect(w-232, 4, 8, 8)
		d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.gpu"), w-220, 12, font)
	}
	d.SetFillColor(p.Accent.Fg).FillRect(w-180, 4, 8, 8)
	d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.update"), w-168, 12, font)
	d.SetFillColor(p.Changed.Fg).FillRect(w-116, 4, 8, 8)
	d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.draw"), w-104, 12, font)
	d.SetFillColor(p.Agent.Fg).FillRect(w-64, 4, 8, 8)
	d.SetFillColor(p.TextMuted).FillText("GC", w-52, 12, font)
}

func avgGPUMs(s Snapshot) float64 {
	if s.Readout.GPUMs > 0 {
		return s.Readout.GPUMs
	}
	if s.Readout.Render3D != nil && s.Readout.Render3D.GPUMs > 0 {
		return s.Readout.Render3D.GPUMs
	}
	var sum float64
	var count int
	for _, f := range s.Frames {
		if f.HasGPU || f.GPUMs > 0 {
			sum += f.GPUMs
			count++
		}
	}
	if count > 0 {
		return sum / float64(count)
	}
	var passSum float64
	for _, gp := range s.GPUPasses {
		passSum += gp.LastMs
	}
	return passSum
}

func isGPUBound(cpuMs, gpuMs float64) bool {
	return gpuMs > cpuMs
}

func gpuPassColors(p theme.Palette) []core.Color {
	return []core.Color{
		p.Accent.Fg,
		p.Changed.Fg,
		p.Added.Fg,
		p.Agent.Fg,
		p.Warning.Fg,
		p.Removed.Fg,
	}
}

func drawGPUChart(st *State, d *core.Drawing, p theme.Palette, w, h float32, s Snapshot) {
	if !s.GPUTimingSupported {
		msg := st.host.T("profiler.gpu.unsupported")
		if !s.Connected && !s.HasReadout && len(s.Frames) == 0 {
			msg = st.host.T("profiler.chart.disconnected")
		}
		d.SetFillColor(p.TextFaint).FillText(msg, 12, h/2+4, core.Font{Size: 12})
		return
	}

	visibleStart := 0
	if len(s.Frames) > stripBars {
		visibleStart = len(s.Frames) - stripBars
	}
	frames := s.Frames[visibleStart:]
	hasAnyGPU := len(s.GPUPasses) > 0
	for _, f := range frames {
		if f.HasGPU || f.GPUMs > 0 || len(f.GPUPasses) > 0 {
			hasAnyGPU = true
			break
		}
	}
	if !hasAnyGPU {
		d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.gpu.empty"), 12, h/2+4, core.Font{Size: 12})
		return
	}

	topPad := float32(20)
	plotH := max(float32(16), h-topPad)
	maxMs := 20.0
	for _, f := range frames {
		gpuSum := f.GPUMs
		if len(f.GPUPasses) > 0 {
			var sPass float64
			for _, gp := range f.GPUPasses {
				sPass += gp.DurationMs
			}
			if sPass > gpuSum {
				gpuSum = sPass
			}
		}
		if gpuSum > maxMs {
			maxMs = gpuSum * 1.1
		}
		if f.FrameMs > maxMs {
			maxMs = f.FrameMs * 1.1
		}
	}

	yFor := func(ms float64) float32 {
		r := float32(ms / maxMs)
		if r < 0 {
			r = 0
		}
		if r > 1 {
			r = 1
		}
		return h - r*plotH
	}

	// Reference lines at 8.3 ms (dashed) and 16.7 ms (solid).
	for _, th := range []struct {
		ms    float64
		label string
		dash  bool
	}{
		{overThresholdMs, "8.3 ms", true},
		{missedThresholdMs, "16.7 ms", false},
	} {
		y := yFor(th.ms)
		d.Save()
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1)
		if th.dash {
			d.SetLineDash(3, 3)
		}
		d.BeginPath().MoveTo(0, y).LineTo(w, y).Stroke()
		d.Restore()
		d.SetFillColor(p.TextFaint).FillText(th.label, 4, max(topPad, y-3), core.Font{Family: core.FontMonospace, Size: 10})
	}

	// Stable pass label -> color mapping matching the per-pass table on the right.
	colors := gpuPassColors(p)
	passColor := make(map[string]core.Color, len(s.GPUPasses))
	passOrder := make([]string, 0, len(s.GPUPasses))
	for i, gp := range s.GPUPasses {
		passColor[gp.Label] = colors[i%len(colors)]
		passOrder = append(passOrder, gp.Label)
	}

	slotW := (w - 4) / float32(stripBars)
	gap := float32(1)
	if slotW <= 2 {
		gap = 0
	}
	barW := max(float32(1), slotW-gap)
	startSlot := stripBars - len(frames)

	for i, f := range frames {
		x := float32(startSlot+i) * slotW
		if len(f.GPUPasses) > 0 {
			yTop := h
			for j, gp := range f.GPUPasses {
				if gp.DurationMs <= 0 {
					continue
				}
				segH := float32((gp.DurationMs / maxMs) * float64(plotH))
				if segH < 1 {
					segH = 1
				}
				if yTop-segH < topPad {
					segH = max(float32(0), yTop-topPad)
				}
				if segH <= 0 {
					continue
				}
				col, ok := passColor[gp.Label]
				if !ok {
					col = colors[j%len(colors)]
				}
				yTop -= segH
				d.SetFillColor(col).FillRect(x, yTop, barW, segH)
			}
		} else if f.HasGPU && f.GPUMs > 0 {
			bh := float32((f.GPUMs / maxMs) * float64(plotH))
			if bh < 2 {
				bh = 2
			}
			if bh > plotH {
				bh = plotH
			}
			d.SetFillColor(colors[0]).FillRect(x, h-bh, barW, bh)
		}
	}

	// Overlay CPU frame time curve so CPU vs GPU bound is immediately visible against the stacked passes.
	if len(frames) > 0 {
		started := false
		d.Save()
		d.SetStrokeColor(p.TextSecondary).SetLineWidth(1.5).BeginPath()
		for i, f := range frames {
			if f.FrameMs <= 0 {
				started = false
				continue
			}
			x := float32(startSlot+i)*slotW + barW/2
			y := yFor(f.FrameMs)
			if !started {
				d.MoveTo(x, y)
				started = true
			} else {
				d.LineTo(x, y)
			}
		}
		if started {
			d.Stroke()
		}
		d.Restore()
	}

	// Inline legend across the top: pass color swatches + CPU line.
	font := core.Font{Family: core.FontMonospace, Size: 10}
	lx := float32(4)
	for _, label := range passOrder {
		needW := float32(len(label))*6.2 + 22
		if lx > 4 && lx+needW > w-56 {
			break
		}
		d.SetFillColor(passColor[label]).FillRect(lx, 4, 8, 8)
		d.SetFillColor(p.TextMuted).FillText(label, lx+12, 12, font)
		lx += needW
	}
	d.SetFillColor(p.TextSecondary).FillRect(w-46, 7, 10, 2)
	d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.cpu"), w-32, 12, font)
}

func gpuPassesRightPanel(st *State, p theme.Palette, snap *core.Memo[Snapshot]) core.Node {
	passesList := core.Dynamic(func(cx *core.Scope) core.Node {
		s := snap.Get()
		if !s.GPUTimingSupported {
			if !s.Connected && !s.HasReadout && len(s.Frames) == 0 {
				return core.Text{
					TestID:  "profiler-gpu-empty",
					Content: st.host.T("profiler.gpu.disconnected"),
					Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
				}
			}
			return core.Text{
				TestID:  "profiler-gpu-unsupported",
				Content: st.host.T("profiler.gpu.unsupported"),
				Style:   core.Style{FontSize: 11.5, Color: p.TextMuted, Padding: core.Symmetric(8, 0)},
			}
		}
		if len(s.GPUPasses) == 0 {
			msg := st.host.T("profiler.gpu.empty")
			if !s.Connected {
				msg = st.host.T("profiler.gpu.disconnected")
			}
			return core.Text{
				TestID:  "profiler-gpu-empty",
				Content: msg,
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
			}
		}

		colors := gpuPassColors(p)
		totalLast := 0.0
		maxCost := 0.0
		for _, gp := range s.GPUPasses {
			totalLast += gp.LastMs
			if gp.LastMs > maxCost {
				maxCost = gp.LastMs
			}
			if gp.AvgMs > maxCost {
				maxCost = gp.AvgMs
			}
		}
		if maxCost <= 0 {
			maxCost = 1
		}

		rows := make([]core.Node, 0, len(s.GPUPasses))
		for i, gp := range s.GPUPasses {
			swatch := colors[i%len(colors)]
			pct := float32(math.Min(100, math.Max(4, (gp.LastMs/maxCost)*100)))
			share := 0.0
			if totalLast > 0 {
				share = (gp.LastMs / totalLast) * 100.0
			}
			rows = append(rows, core.View{
				TestID: fmt.Sprintf("profiler-gpu-pass-%d", i),
				Style: core.Style{
					Height:       core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   p.Panel,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pt(8),
							Height:       core.Pt(8),
							FlexShrink:   core.NoShrink,
							CornerRadius: 2,
							Background:   swatch,
						},
					},
					core.Text{
						Content: gp.Label,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							Color:      p.TextSecondary,
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Overflow:   core.Hidden,
						},
					},
					core.View{
						Style: core.Style{
							Width:        core.Pt(44),
							FlexShrink:   core.NoShrink,
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.LineRaised,
							Overflow:     core.Hidden,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:        core.Pct(pct),
									Height:       core.Pct(100),
									CornerRadius: 3,
									Background:   swatch,
								},
							},
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.2f ms", gp.LastMs),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextPrimary,
							Width:       core.Pt(60),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.2f", gp.AvgMs),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextMuted,
							Width:       core.Pt(44),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.2f", gp.MaxMs),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextFaint,
							Width:       core.Pt(44),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.0f%%", share),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextFaint,
							Width:       core.Pt(36),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
				},
			})
		}
		return core.View{Style: core.Style{Gap: 4}, Children: rows}
	})

	return core.View{
		TestID: "profiler-gpu-passes-panel",
		Style: core.Style{
			Width:        core.Pt(440),
			FlexShrink:   core.NoShrink,
			Background:   p.Raised,
			CornerRadius: 8,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.Symmetric(8, 12),
			Gap:          8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
				},
				Children: []core.Node{
					core.Text{
						TestID: "profiler-gpu-passes-title",
						ContentFunc: func() string {
							s := snap.Get()
							return st.host.T("profiler.gpu.passesTitle", l10n.Param("count", len(s.GPUPasses)))
						},
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
						},
					},
					core.Text{
						TestID: "profiler-gpu-bound-badge",
						ContentFunc: func() string {
							s := snap.Get()
							if s.LastError != "" {
								return st.host.T("profiler.errorPrefix", l10n.Param("error", s.LastError))
							}
							if s.GPUTimingSupported {
								gpuMs := avgGPUMs(s)
								if gpuMs > 0 || len(s.GPUPasses) > 0 {
									boundKey := "profiler.gpu.boundCPU"
									if isGPUBound(avgMs(s), gpuMs) {
										boundKey = "profiler.gpu.boundGPU"
									}
									return st.host.T("profiler.gpu.stripSummary",
										l10n.Param("ms", fmt.Sprintf("%.2f", gpuMs)),
										l10n.Param("bound", st.host.T(boundKey)),
									)
								}
							}
							return st.host.T("profiler.recordedFrames", l10n.Param("count", len(s.Frames)))
						},
						StyleFunc: func() core.Style {
							s := snap.Get()
							c := p.TextFaint
							if s.LastError != "" {
								c = p.Removed.Fg
							} else if s.GPUTimingSupported {
								gpuMs := avgGPUMs(s)
								if gpuMs > 0 && isGPUBound(avgMs(s), gpuMs) {
									c = p.Warning.Fg
								} else if gpuMs > 0 {
									c = p.Accent.Fg
								}
							}
							return core.Style{
								FontSize:    11,
								FontVariant: core.FontTabularNums,
								Color:       c,
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         8,
					Padding:     core.Edges{Left: 8, Right: 8, Bottom: 4},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					core.Text{Content: st.host.T("profiler.col.pass"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
					core.View{Style: core.Style{Width: core.Pt(44), FlexShrink: core.NoShrink}},
					core.Text{Content: st.host.T("profiler.col.last"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(60), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
					core.Text{Content: st.host.T("profiler.col.avg"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(44), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
					core.Text{Content: st.host.T("profiler.col.max"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(44), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
					core.Text{Content: st.host.T("profiler.col.share"), Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: p.TextFaint, Width: core.Pt(36), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}},
				},
			},
			ui.ScrollView{
				Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{passesList},
			},
		},
	}
}

func drawFPSChart(d *core.Drawing, p theme.Palette, w, h float32, frames []Frame) {
	topPad := float32(18)
	plotH := max(float32(16), h-topPad)
	maxFPS := 75.0
	for _, f := range frames {
		if f.FPS > maxFPS {
			maxFPS = math.Ceil(f.FPS/30) * 30
		}
	}
	yFor := func(fps float64) float32 {
		r := float32(fps / maxFPS)
		if r > 1 {
			r = 1
		}
		if r < 0 {
			r = 0
		}
		return h - r*plotH
	}

	y60 := yFor(60)
	d.Save()
	d.SetStrokeColor(p.LineRaised).SetLineWidth(1).BeginPath().MoveTo(0, y60).LineTo(w, y60).Stroke()
	d.Restore()
	d.SetFillColor(p.TextFaint).FillText("60 fps", 4, max(topPad, y60-3), core.Font{Family: core.FontMonospace, Size: 10})

	y30 := yFor(30)
	d.Save()
	d.SetStrokeColor(p.Warning.Edge).SetLineWidth(1).SetLineDash(3, 3).BeginPath().MoveTo(0, y30).LineTo(w, y30).Stroke()
	d.Restore()
	d.SetFillColor(p.TextFaint).FillText("30 fps", 4, max(topPad, y30-3), core.Font{Family: core.FontMonospace, Size: 10})

	slotW := (w - 4) / float32(stripBars)
	startSlot := stripBars - len(frames)

	d.Save()
	d.SetStrokeColor(p.Added.Fg).SetLineWidth(2).BeginPath()
	for i, f := range frames {
		x := float32(startSlot+i)*slotW + slotW/2
		y := yFor(f.FPS)
		if i == 0 {
			d.MoveTo(x, y)
		} else {
			d.LineTo(x, y)
		}
	}
	d.Stroke()
	d.Restore()
}

func drawAllocsGCChart(st *State, d *core.Drawing, p theme.Palette, w, h float32, frames []Frame) {
	topPad := float32(18)
	plotH := max(float32(16), h-topPad)
	maxAllocs := 10.0
	maxHeap := uint64(1 << 20)
	for _, f := range frames {
		if f.AllocsPerFrame > maxAllocs {
			maxAllocs = f.AllocsPerFrame * 1.15
		}
		if f.HeapBytes > maxHeap {
			maxHeap = f.HeapBytes
		}
	}

	slotW := (w - 4) / float32(stripBars)
	barW := max(float32(1), slotW-1)
	startSlot := stripBars - len(frames)

	for i, f := range frames {
		x := float32(startSlot+i) * slotW
		bh := float32((f.AllocsPerFrame / maxAllocs) * float64(plotH))
		if bh > 0 {
			if bh < 2 {
				bh = 2
			}
			d.SetFillColor(p.Agent.Fg).FillRect(x, h-bh, barW, bh)
		}
		if f.GCHitch {
			d.SetFillColor(p.Removed.Fg).FillRect(x, topPad, max(float32(2), barW), plotH)
		}
	}

	// Overlay live heap curve in accent.
	d.Save()
	d.SetStrokeColor(p.Accent.Fg).SetLineWidth(1.5).BeginPath()
	for i, f := range frames {
		x := float32(startSlot+i)*slotW + slotW/2
		y := h - float32(float64(f.HeapBytes)/float64(maxHeap))*plotH
		if i == 0 {
			d.MoveTo(x, y)
		} else {
			d.LineTo(x, y)
		}
	}
	d.Stroke()
	d.Restore()

	font := core.Font{Family: core.FontMonospace, Size: 10}
	d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.chart.allocsMax",
		l10n.Param("max", fmt.Sprintf("%.0f", maxAllocs)),
		l10n.Param("heap", formatUintBytes(maxHeap)),
	), 4, 12, font)
	d.SetFillColor(p.Agent.Fg).FillRect(w-176, 4, 8, 8)
	d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.allocs"), w-164, 12, font)
	d.SetFillColor(p.Accent.Fg).FillRect(w-112, 4, 8, 8)
	d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.heap"), w-100, 12, font)
	d.SetFillColor(p.Removed.Fg).FillRect(w-56, 4, 8, 8)
	d.SetFillColor(p.TextMuted).FillText(st.host.T("profiler.chart.hitch"), w-44, 12, font)
}

func drawMemoryChart(st *State, d *core.Drawing, p theme.Palette, w, h float32, frames []Frame, summary *mcp.PerfMemorySummary) {
	topPad := float32(18)
	plotH := max(float32(16), h-topPad)
	var maxBytes int64 = 1 << 20
	var budget int64
	for _, f := range frames {
		if f.AssetMemoryBytes > maxBytes {
			maxBytes = f.AssetMemoryBytes
		}
		if f.AssetMemoryBudget > budget {
			budget = f.AssetMemoryBudget
		}
	}
	if budget > maxBytes {
		maxBytes = budget
	}
	const maxSafeMemoryScale = math.MaxInt64 / 11 * 10
	if maxBytes < maxSafeMemoryScale {
		maxBytes += maxBytes / 10
	}

	yFor := func(b int64) float32 {
		r := float32(float64(b) / float64(maxBytes))
		if r > 1 {
			r = 1
		}
		return h - r*plotH
	}

	if budget > 0 {
		yb := yFor(budget)
		d.Save()
		d.SetStrokeColor(ui.Alpha(p.Removed.Fg, 0.50)).SetLineWidth(1).SetLineDash(4, 3).BeginPath().MoveTo(0, yb).LineTo(w, yb).Stroke()
		d.Restore()
		d.SetFillColor(p.Removed.Fg).FillText(st.host.T("profiler.chart.budget", l10n.Param("size", formatBytes(budget))), 4, max(topPad, yb-3), core.Font{Family: core.FontMonospace, Size: 10})
	}

	slotW := (w - 4) / float32(stripBars)
	startSlot := stripBars - len(frames)

	lineColor := p.Changed.Fg
	if summary != nil && summary.OverBudget {
		lineColor = p.Removed.Fg
	}
	d.Save()
	d.SetStrokeColor(lineColor).SetLineWidth(2).BeginPath()
	for i, f := range frames {
		x := float32(startSlot+i)*slotW + slotW/2
		y := yFor(f.AssetMemoryBytes)
		if i == 0 {
			d.MoveTo(x, y)
		} else {
			d.LineTo(x, y)
		}
	}
	d.Stroke()
	d.Restore()

	font := core.Font{Family: core.FontMonospace, Size: 10}
	if summary != nil && len(summary.Groups) > 0 {
		x := float32(4)
		for i, g := range summary.Groups {
			if i >= 4 {
				break
			}
			col := p.TextMuted
			if g.OverBudget {
				col = p.Removed.Fg
			}
			txt := fmt.Sprintf("%s %s", g.Group, formatBytes(g.TotalBytes))
			d.SetFillColor(col).FillText(txt, x, 12, font)
			x += float32(len(txt)*6 + 16)
		}
	} else {
		d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.chart.assetMemoryOverTime"), 4, 12, font)
	}
}

func monitorSeriesColors(p theme.Palette) []core.Color {
	return []core.Color{
		p.Accent.Fg,
		p.Added.Fg,
		p.Changed.Fg,
		p.Agent.Fg,
		p.Warning.Fg,
		p.Removed.Fg,
	}
}

func monitorTestIDSuffix(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func formatMonitorValue(val float64, unit string) string {
	switch unit {
	case "bytes":
		return formatBytes(int64(math.Round(val)))
	case "bytes/s":
		return formatBytes(int64(math.Round(val))) + "/s"
	case "bytes/tick":
		return formatBytes(int64(math.Round(val))) + "/t"
	}
	var num string
	abs := math.Abs(val)
	if abs == math.Trunc(abs) && abs < 1e9 {
		num = fmt.Sprintf("%.0f", val)
	} else if abs >= 100 {
		num = fmt.Sprintf("%.1f", val)
	} else {
		num = fmt.Sprintf("%.2f", val)
	}
	if unit == "" {
		return num
	}
	return num + " " + unit
}

func monitorsRightPanel(st *State, p theme.Palette, snap *core.Memo[Snapshot]) core.Node {
	monitorsList := core.Dynamic(func(cx *core.Scope) core.Node {
		s := snap.Get()
		if len(s.Monitors) == 0 {
			msg := st.host.T("profiler.monitorsEmpty")
			if !s.Connected {
				msg = st.host.T("profiler.monitorsDisconnected")
			}
			return core.Text{
				TestID:  "profiler-monitors-empty",
				Content: msg,
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
			}
		}

		query := strings.ToLower(strings.TrimSpace(s.MonitorSearch))
		colors := monitorSeriesColors(p)

		type indexedMonitor struct {
			idx int
			mon MonitorSeries
		}
		type monitorGroup struct {
			prefix string
			items  []indexedMonitor
		}

		var groups []monitorGroup
		groupIdx := make(map[string]int)
		for i, m := range s.Monitors {
			if query != "" &&
				!strings.Contains(strings.ToLower(m.Name), query) &&
				!strings.Contains(strings.ToLower(m.Unit), query) {
				continue
			}
			gi, ok := groupIdx[m.Prefix]
			if !ok {
				gi = len(groups)
				groupIdx[m.Prefix] = gi
				groups = append(groups, monitorGroup{prefix: m.Prefix})
			}
			groups[gi].items = append(groups[gi].items, indexedMonitor{idx: i, mon: m})
		}

		if len(groups) == 0 {
			return core.Text{
				TestID:  "profiler-monitors-nomatch",
				Content: st.host.T("profiler.monitorsNoMatch"),
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
			}
		}

		nodes := make([]core.Node, 0, len(groups)*3)
		for _, g := range groups {
			groupLabel := g.prefix
			groupID := "other"
			if groupLabel == "" {
				groupLabel = st.host.T("profiler.monitorsGroupOther")
			} else {
				groupID = strings.TrimSuffix(monitorTestIDSuffix(groupLabel), "-")
			}
			nodes = append(nodes, core.View{
				TestID: "profiler-monitor-group-" + groupID,
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Padding:    core.Edges{Top: 4, Bottom: 2, Left: 4, Right: 4},
					Gap:        6,
				},
				Children: []core.Node{
					core.Text{
						Content: groupLabel,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   10.5,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%d", len(g.items)),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    10,
							FontVariant: core.FontTabularNums,
							Color:       p.TextFaint,
						},
					},
				},
			})

			for _, item := range g.items {
				mon := item.mon
				swatch := colors[item.idx%len(colors)]
				boxBg := p.Panel
				boxBorder := p.LineRaised
				if mon.Selected {
					boxBg = swatch
					boxBorder = swatch
				}
				name := mon.Name
				var checkChildren []core.Node
				if mon.Selected {
					checkChildren = []core.Node{
						core.Icon{
							SVG:   lucide.Check(),
							Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), Color: p.Bg},
						},
					}
				}
				nodes = append(nodes, core.View{
					TestID: "profiler-monitor-" + monitorTestIDSuffix(mon.Name),
					Role:   core.RoleCheckbox,
					Label:  st.host.T("profiler.monitorToggleLabel", l10n.Param("name", mon.Name)),
					Style: core.Style{
						Height:       core.Pt(26),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Padding:      core.Symmetric(0, 8),
						CornerRadius: 6,
						Background:   p.Panel,
						Hover:        &core.Style{Background: p.LineRaised},
						FocusVisible: p.FocusRing(-2),
					},
					OnPress: func(core.PressEvent) {
						st.ToggleMonitor(name)
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Width:          core.Pt(14),
								Height:         core.Pt(14),
								FlexShrink:     core.NoShrink,
								CornerRadius:   3,
								Background:     boxBg,
								BorderWidth:    1,
								BorderColor:    boxBorder,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: checkChildren,
						},
						core.Text{
							Content: mon.Label,
							Style: core.Style{
								FontFamily: core.FontMonospace,
								FontSize:   11.5,
								Color:      p.TextSecondary,
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								Overflow:   core.Hidden,
							},
						},
						core.Text{
							Content: formatMonitorValue(mon.Latest, mon.Unit),
							Style: core.Style{
								FontFamily:  core.FontMonospace,
								FontSize:    11.5,
								FontVariant: core.FontTabularNums,
								Color:       p.TextPrimary,
								FlexShrink:  core.NoShrink,
								TextAlign:   core.TextAlignRight,
							},
						},
					},
				})
			}
		}

		return core.View{Style: core.Style{Gap: 3}, Children: nodes}
	})

	return core.View{
		TestID: "profiler-monitors-panel",
		Style: core.Style{
			Width:        core.Pt(440),
			FlexShrink:   core.NoShrink,
			Background:   p.Raised,
			CornerRadius: 8,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.Symmetric(8, 12),
			Gap:          8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
				},
				Children: []core.Node{
					core.Text{
						TestID: "profiler-monitors-title",
						ContentFunc: func() string {
							s := snap.Get()
							selected := 0
							for _, m := range s.Monitors {
								if m.Selected {
									selected++
								}
							}
							return st.host.T("profiler.monitorsTitle",
								l10n.Param("selected", selected),
								l10n.Param("total", len(s.Monitors)),
							)
						},
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
						},
					},
					core.Text{
						TestID: "profiler-frames-count",
						ContentFunc: func() string {
							s := snap.Get()
							if s.LastError != "" {
								return st.host.T("profiler.errorPrefix", l10n.Param("error", s.LastError))
							}
							return st.host.T("profiler.recordedFrames", l10n.Param("count", len(s.Frames)))
						},
						StyleFunc: func() core.Style {
							c := p.TextFaint
							if snap.Get().LastError != "" {
								c = p.Removed.Fg
							}
							return core.Style{
								FontSize:    11,
								FontVariant: core.FontTabularNums,
								Color:       c,
							}
						},
					},
				},
			},
			// Search input to filter grouped monitors by prefix, name, or unit.
			core.View{
				Style: core.Style{
					Height:       core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   p.Panel,
					BorderWidth:  1,
					BorderColor:  p.Line,
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.Search(),
						Style: core.Style{
							Width:      core.Pt(12),
							Height:     core.Pt(12),
							FlexShrink: core.NoShrink,
							Color:      p.TextFaint,
						},
					},
					core.Input{
						TestID:      "profiler-monitors-search",
						Label:       st.host.T("profiler.monitorsSearchLabel"),
						Placeholder: st.host.T("profiler.monitorsSearchPlaceholder"),
						Role:        core.RoleSearchField,
						Style: core.Style{
							FlexGrow:         1,
							FlexShrink:       core.Shrink(1),
							MinWidth:         core.Pt(0),
							Height:           core.Pt(24),
							Background:       p.Panel,
							Color:            p.TextSecondary,
							PlaceholderColor: p.TextFaint,
							FontSize:         11.5,
						},
						Value: func() string {
							return snap.Get().MonitorSearch
						},
						OnChange: func(v string) {
							st.SetMonitorSearch(v)
						},
					},
				},
			},
			ui.ScrollView{
				TestID:   "profiler-monitors-list",
				Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{monitorsList},
			},
		},
	}
}

func drawMonitorsChart(st *State, d *core.Drawing, p theme.Palette, w, h float32, s Snapshot) {
	if len(s.Monitors) == 0 {
		msg := st.host.T("profiler.chart.monitorsEmpty")
		if !s.Connected {
			msg = st.host.T("profiler.chart.disconnected")
		}
		d.SetFillColor(p.TextFaint).FillText(msg, 12, h/2+4, core.Font{Size: 12})
		return
	}

	colors := monitorSeriesColors(p)
	type chartSeries struct {
		mon     MonitorSeries
		color   core.Color
		visible []float64
		maxVal  float64
	}
	var active []chartSeries
	for i, m := range s.Monitors {
		if !m.Selected {
			continue
		}
		vis := m.Samples
		if len(vis) > stripBars {
			vis = vis[len(vis)-stripBars:]
		}
		maxV := 0.0
		for _, v := range vis {
			if v > maxV {
				maxV = v
			}
		}
		if m.Latest > maxV {
			maxV = m.Latest
		}
		active = append(active, chartSeries{
			mon:     m,
			color:   colors[i%len(colors)],
			visible: vis,
			maxVal:  maxV,
		})
	}

	if len(active) == 0 {
		d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.chart.monitorsSelectPrompt"), 12, h/2+4, core.Font{Size: 12})
		return
	}

	topPad := float32(22)
	plotH := max(float32(16), h-topPad-4)
	font := core.Font{Family: core.FontMonospace, Size: 10}

	sameUnit := true
	sharedUnit := active[0].mon.Unit
	sharedMax := 1.0
	for _, cs := range active {
		if cs.mon.Unit != sharedUnit {
			sameUnit = false
		}
		if cs.maxVal > sharedMax {
			sharedMax = cs.maxVal
		}
	}
	sharedMax *= 1.1
	if sharedMax <= 0 {
		sharedMax = 1
	}

	// Reference lines at 50% and 100% height.
	yMid := h - 0.5*plotH
	d.Save()
	d.SetStrokeColor(p.LineRaised).SetLineWidth(1).SetLineDash(3, 3).BeginPath().MoveTo(0, yMid).LineTo(w, yMid).Stroke()
	d.Restore()

	yTop := topPad
	d.Save()
	d.SetStrokeColor(p.Line).SetLineWidth(1).BeginPath().MoveTo(0, yTop).LineTo(w, yTop).Stroke()
	d.Restore()

	if sameUnit {
		d.SetFillColor(p.TextFaint).FillText(formatMonitorValue(sharedMax, sharedUnit), 4, max(float32(12), yTop+11), font)
		d.SetFillColor(p.TextFaint).FillText(formatMonitorValue(sharedMax*0.5, sharedUnit), 4, yMid-3, font)
	} else {
		d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.chart.monitorsNormalized"), 4, h-4, font)
	}

	slotW := (w - 4) / float32(stripBars)
	for _, cs := range active {
		if len(cs.visible) == 0 {
			continue
		}
		scaleMax := sharedMax
		if !sameUnit {
			scaleMax = cs.maxVal * 1.1
			if scaleMax <= 0 {
				scaleMax = 1
			}
		}
		startSlot := stripBars - len(cs.visible)
		d.Save()
		d.SetStrokeColor(cs.color).SetLineWidth(2).BeginPath()
		var lastX, lastY float32
		for i, v := range cs.visible {
			ratio := float32(v / scaleMax)
			if ratio < 0 {
				ratio = 0
			}
			if ratio > 1 {
				ratio = 1
			}
			x := float32(startSlot+i)*slotW + slotW/2
			y := h - ratio*plotH
			if i == 0 {
				d.MoveTo(x, y)
			} else {
				d.LineTo(x, y)
			}
			lastX, lastY = x, y
		}
		d.Stroke()
		d.SetFillColor(cs.color).BeginPath().Arc(lastX, lastY, 2.5, 0, 2*math.Pi, false).Fill()
		d.Restore()
	}

	// Inline legend across the top with series color swatches, names, and latest values + units.
	lx := float32(4)
	for _, cs := range active {
		entry := fmt.Sprintf("%s %s", cs.mon.Name, formatMonitorValue(cs.mon.Latest, cs.mon.Unit))
		needW := float32(len(entry))*6.2 + 22
		if lx > 4 && lx+needW > w-4 {
			break
		}
		d.SetFillColor(cs.color).FillRect(lx, 5, 8, 8)
		d.SetFillColor(p.TextSecondary).FillText(entry, lx+12, 13, font)
		lx += needW
	}
}

func snapshotsEqual(a, b Snapshot) bool {
	if a.Connected != b.Connected ||
		a.InEditorPlay != b.InEditorPlay ||
		a.SourceLabel != b.SourceLabel ||
		a.Open != b.Open ||
		a.Metric != b.Metric ||
		a.HasReadout != b.HasReadout ||
		a.Recording != b.Recording ||
		a.RecordedFrames != b.RecordedFrames ||
		a.LastError != b.LastError ||
		a.MonitorSearch != b.MonitorSearch ||
		a.ProfileRecording != b.ProfileRecording ||
		a.ProfileError != b.ProfileError ||
		a.ProfileSortColumn != b.ProfileSortColumn ||
		a.ProfileSortDesc != b.ProfileSortDesc ||
		a.GPUTimingSupported != b.GPUTimingSupported ||
		a.FrameCaptureSeq != b.FrameCaptureSeq ||
		a.FrameCaptureError != b.FrameCaptureError ||
		a.FrameSelectedPass != b.FrameSelectedPass ||
		a.FrameSelectedDraw != b.FrameSelectedDraw ||
		a.FrameMaxDraws != b.FrameMaxDraws ||
		a.FlameMode != b.FlameMode ||
		a.FlamePinnedFrame != b.FlamePinnedFrame ||
		a.FlameViewStart != b.FlameViewStart ||
		a.FlameViewEnd != b.FlameViewEnd ||
		a.MemorySortColumn != b.MemorySortColumn ||
		a.MemorySortDesc != b.MemorySortDesc ||
		a.MemoryKindFilter != b.MemoryKindFilter ||
		a.MemorySearch != b.MemorySearch ||
		!flameSelectionsEqual(a.FlameSelected, b.FlameSelected) ||
		!flameSelectionsEqual(a.FlameHovered, b.FlameHovered) ||
		!flameSpansEqual(a.FlameSpans, b.FlameSpans) ||
		!memoryAssetsEqual(a.MemoryAssets, b.MemoryAssets) ||
		len(a.Frames) != len(b.Frames) ||
		len(a.Monitors) != len(b.Monitors) ||
		!slices.Equal(a.Zones, b.Zones) ||
		!slices.Equal(a.GPUPasses, b.GPUPasses) {
		return false
	}
	if !profileResultsEqual(a.Profile, b.Profile) {
		return false
	}
	for i := range a.Monitors {
		ma, mb := a.Monitors[i], b.Monitors[i]
		if ma.Name != mb.Name || ma.Unit != mb.Unit || ma.Latest != mb.Latest || ma.Selected != mb.Selected || len(ma.Samples) != len(mb.Samples) {
			return false
		}
		if len(ma.Samples) > 0 && ma.Samples[len(ma.Samples)-1] != mb.Samples[len(mb.Samples)-1] {
			return false
		}
	}
	if (a.Spike == nil) != (b.Spike == nil) {
		return false
	}
	if a.Spike != nil && *a.Spike != *b.Spike {
		return false
	}
	if a.Readout.SampleCount != b.Readout.SampleCount ||
		a.Readout.FrameMs != b.Readout.FrameMs ||
		a.Readout.GPUMs != b.Readout.GPUMs ||
		a.Readout.Sources.GPUTiming != b.Readout.Sources.GPUTiming ||
		a.Readout.P99FrameMs != b.Readout.P99FrameMs ||
		a.Readout.FPS != b.Readout.FPS ||
		a.Readout.AllocsPerFrame != b.Readout.AllocsPerFrame ||
		a.Readout.HeapBytes != b.Readout.HeapBytes ||
		a.Readout.GCCount != b.Readout.GCCount ||
		a.Readout.DrawCalls != b.Readout.DrawCalls {
		return false
	}
	if len(a.Frames) > 0 {
		la, lb := a.Frames[len(a.Frames)-1], b.Frames[len(b.Frames)-1]
		if la.FrameMs != lb.FrameMs || la.UpdateMs != lb.UpdateMs || la.DrawMs != lb.DrawMs || la.GPUMs != lb.GPUMs || la.HasGPU != lb.HasGPU || la.Cause != lb.Cause || la.GCHitch != lb.GCHitch {
			return false
		}
	}
	return true
}

func profileResultsEqual(a, b *mcp.ProfileResult) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.Kind == b.Kind &&
		a.SampleType == b.SampleType &&
		a.Unit == b.Unit &&
		a.DurationSeconds == b.DurationSeconds &&
		a.DurationNanos == b.DurationNanos &&
		a.Path == b.Path &&
		a.AbsPath == b.AbsPath &&
		a.Bytes == b.Bytes &&
		a.Total == b.Total &&
		a.TotalInuseBytes == b.TotalInuseBytes &&
		a.TotalAllocBytes == b.TotalAllocBytes &&
		a.TotalFunctions == b.TotalFunctions &&
		slices.Equal(a.Functions, b.Functions)
}

type profileTabViewState struct {
	Connected         bool
	Profile           *mcp.ProfileResult
	ProfileRecording  bool
	ProfileError      string
	ProfileSortColumn ProfileSortColumn
	ProfileSortDesc   bool
}

func profileTabViewStatesEqual(a, b profileTabViewState) bool {
	return a.Connected == b.Connected &&
		a.ProfileRecording == b.ProfileRecording &&
		a.ProfileError == b.ProfileError &&
		a.ProfileSortColumn == b.ProfileSortColumn &&
		a.ProfileSortDesc == b.ProfileSortDesc &&
		profileResultsEqual(a.Profile, b.Profile)
}

func profilesMainView(cx *core.Scope, st *State, p theme.Palette, snap *core.Memo[Snapshot]) core.Node {
	// Memoize only profile-specific fields so periodic frame polling never remounts the function table.
	profSnap := core.NewMemoFunc(cx, func() profileTabViewState {
		s := snap.Get()
		return profileTabViewState{
			Connected:         s.Connected,
			Profile:           s.Profile,
			ProfileRecording:  s.ProfileRecording,
			ProfileError:      s.ProfileError,
			ProfileSortColumn: s.ProfileSortColumn,
			ProfileSortDesc:   s.ProfileSortDesc,
		}
	}, profileTabViewStatesEqual)

	sortHeader := func(testID, colTitle string, col ProfileSortColumn, width core.Length, align core.TextAlign, grow bool) core.Node {
		style := core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			Height:         core.Pt(22),
			CornerRadius:   4,
			Padding:        core.Symmetric(0, 4),
			Hover:          &core.Style{Background: p.Panel},
			FocusVisible:   p.FocusRing(-2),
			FlexShrink:     core.NoShrink,
			JustifyContent: core.JustifyEnd,
		}
		if grow {
			style.FlexGrow = 1
			style.FlexShrink = core.Shrink(1)
			style.MinWidth = core.Pt(0)
			style.JustifyContent = core.JustifyStart
		} else {
			style.Width = width
		}
		return core.View{
			TestID: testID,
			Role:   core.RoleButton,
			Label:  st.host.T("profiler.profiles.sortLabel", l10n.Param("column", colTitle)),
			Style:  style,
			OnPress: func(core.PressEvent) {
				st.ToggleProfileSort(col)
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						s := profSnap.Get()
						if s.ProfileSortColumn != col {
							return colTitle
						}
						if s.ProfileSortDesc {
							return colTitle + " ▼"
						}
						return colTitle + " ▲"
					},
					StyleFunc: func() core.Style {
						fg := p.TextFaint
						if profSnap.Get().ProfileSortColumn == col {
							fg = p.TextPrimary
						}
						return core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      fg,
							TextAlign:  align,
						}
					},
				},
			},
		}
	}

	rowsView := core.Dynamic(func(cx *core.Scope) core.Node {
		s := profSnap.Get()
		if s.ProfileRecording && s.Profile == nil {
			return core.Text{
				TestID:  "profiler-profiles-recording",
				Content: st.host.T("profiler.profiles.recordingBanner"),
				Style:   core.Style{FontSize: 12, Color: p.Accent.Fg, Padding: core.Symmetric(12, 8)},
			}
		}
		if s.Profile == nil {
			msg := st.host.T("profiler.profiles.empty")
			if !s.Connected {
				msg = st.host.T("profiler.profiles.disconnected")
			}
			return core.Text{
				TestID:  "profiler-profiles-empty",
				Content: msg,
				Style:   core.Style{FontSize: 12, Color: p.TextFaint, Padding: core.Symmetric(12, 8)},
			}
		}
		if len(s.Profile.Functions) == 0 {
			return core.Text{
				TestID:  "profiler-profiles-empty",
				Content: st.host.T("profiler.profiles.noFunctions"),
				Style:   core.Style{FontSize: 12, Color: p.TextFaint, Padding: core.Symmetric(12, 8)},
			}
		}

		maxBar := 0.0
		for _, fn := range s.Profile.Functions {
			v := fn.FlatPct
			if v <= 0 {
				v = fn.CumPct
			}
			if v > maxBar {
				maxBar = v
			}
		}
		if maxBar <= 0 {
			maxBar = 100
		}

		unit := s.Profile.Unit
		rows := make([]core.Node, 0, len(s.Profile.Functions))
		for i, fn := range s.Profile.Functions {
			entry := fn
			barPctVal := fn.FlatPct
			if barPctVal <= 0 {
				barPctVal = fn.CumPct
			}
			pct := float32(math.Min(100, math.Max(2, (barPctVal/maxBar)*100)))
			barColor := p.Accent.Fg
			if fn.FlatPct >= 40 {
				barColor = p.Removed.Fg
			} else if fn.FlatPct >= 15 {
				barColor = p.Warning.Fg
			}
			locDisplay := shortProfileLocation(fn.Location)
			rowLabel := fn.Function
			if fn.Location != "" {
				rowLabel = st.host.T("profiler.profiles.openFuncLabel",
					l10n.Param("function", fn.Function),
					l10n.Param("location", locDisplay),
				)
			}
			rows = append(rows, core.View{
				TestID: fmt.Sprintf("profiler-func-%d", i),
				Role:   core.RoleButton,
				Label:  rowLabel,
				Style: core.Style{
					Height:       core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 6,
					Background:   p.Panel,
					Hover:        &core.Style{Background: p.LineRaised},
					FocusVisible: p.FocusRing(-2),
				},
				OnPress: func(core.PressEvent) {
					st.OpenProfileFunctionFromUI(entry)
				},
				Children: []core.Node{
					core.Text{
						Content: fn.Function,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							Color:      p.TextPrimary,
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content: locDisplay,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11,
							Color:      p.TextMuted,
							Width:      core.Pt(220),
							FlexShrink: core.NoShrink,
							Overflow:   core.Hidden,
						},
					},
					core.View{
						Style: core.Style{
							Width:        core.Pt(56),
							FlexShrink:   core.NoShrink,
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.LineRaised,
							Overflow:     core.Hidden,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:        core.Pct(pct),
									Height:       core.Pct(100),
									CornerRadius: 3,
									Background:   barColor,
								},
							},
						},
					},
					core.Text{
						Content: formatProfileValue(fn.Flat, unit),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextPrimary,
							Width:       core.Pt(78),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.1f%%", fn.FlatPct),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextSecondary,
							Width:       core.Pt(54),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: formatProfileValue(fn.Cum, unit),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextSecondary,
							Width:       core.Pt(78),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.1f%%", fn.CumPct),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextMuted,
							Width:       core.Pt(54),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
				},
			})
		}
		return core.View{
			TestID:   "profiler-functions-table",
			Style:    core.Style{Gap: 4},
			Children: rows,
		}
	})

	return core.View{
		TestID: "profiler-profiles-panel",
		Style: core.Style{
			FlexGrow:     1,
			MinHeight:    core.Pt(220),
			Background:   p.Raised,
			CornerRadius: 8,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.Symmetric(8, 12),
			Gap:          8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			// Header row: summary title, saved file / error status, and Open in pprof button.
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Height:     core.Pt(28),
					Gap:        10,
				},
				Children: []core.Node{
					core.Text{
						TestID: "profiler-profiles-title",
						ContentFunc: func() string {
							s := profSnap.Get()
							if s.ProfileRecording {
								return st.host.T("profiler.profiles.recordingBanner")
							}
							if s.Profile == nil {
								return st.host.T("profiler.profiles.title")
							}
							totalStr := formatProfileValue(s.Profile.Total, s.Profile.Unit)
							if s.Profile.Kind == "heap" {
								return st.host.T("profiler.profiles.titleHeap",
									l10n.Param("total", totalStr),
									l10n.Param("count", len(s.Profile.Functions)),
								)
							}
							return st.host.T("profiler.profiles.titleCPU",
								l10n.Param("total", totalStr),
								l10n.Param("count", len(s.Profile.Functions)),
							)
						},
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
						},
					},
					core.Text{
						TestID: "profiler-profiles-status",
						ContentFunc: func() string {
							s := profSnap.Get()
							if s.ProfileError != "" {
								return st.host.T("profiler.errorPrefix", l10n.Param("error", s.ProfileError))
							}
							if s.Profile != nil && s.Profile.Path != "" {
								return s.Profile.Path
							}
							return ""
						},
						StyleFunc: func() core.Style {
							c := p.TextMuted
							if profSnap.Get().ProfileError != "" {
								c = p.Removed.Fg
							}
							return core.Style{
								FontFamily: core.FontMonospace,
								FontSize:   11,
								Color:      c,
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								Overflow:   core.Hidden,
							}
						},
					},
					actionButton(
						p,
						"profiler-open-pprof",
						func() string { return st.host.T("profiler.openInPprof") },
						st.host.T("profiler.openInPprofLabel"),
						false,
						func() {
							st.OpenProfileInPprofFromUI()
						},
					),
				},
			},
			// Sortable column header row.
			core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         8,
					Padding:     core.Edges{Left: 8, Right: 8, Bottom: 4},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					sortHeader("profiler-sort-function", st.host.T("profiler.profiles.col.function"), ProfileSortFunction, core.Pt(0), core.TextAlignLeft, true),
					core.Text{
						Content: st.host.T("profiler.profiles.col.location"),
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
							Width:      core.Pt(220),
							FlexShrink: core.NoShrink,
						},
					},
					core.View{Style: core.Style{Width: core.Pt(56), FlexShrink: core.NoShrink}},
					sortHeader("profiler-sort-flat", st.host.T("profiler.profiles.col.flat"), ProfileSortFlat, core.Pt(78), core.TextAlignRight, false),
					core.Text{
						Content: st.host.T("profiler.profiles.col.flatPct"),
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
							Width:      core.Pt(54),
							FlexShrink: core.NoShrink,
							TextAlign:  core.TextAlignRight,
						},
					},
					sortHeader("profiler-sort-cum", st.host.T("profiler.profiles.col.cum"), ProfileSortCum, core.Pt(78), core.TextAlignRight, false),
					core.Text{
						Content: st.host.T("profiler.profiles.col.cumPct"),
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
							Width:      core.Pt(54),
							FlexShrink: core.NoShrink,
							TextAlign:  core.TextAlignRight,
						},
					},
				},
			},
			ui.ScrollView{
				Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{rowsView},
			},
		},
	}
}

func formatProfileValue(v int64, unit string) string {
	switch unit {
	case "nanoseconds":
		switch {
		case v >= 1_000_000_000:
			return fmt.Sprintf("%.2f s", float64(v)/1e9)
		case v >= 1_000_000:
			return fmt.Sprintf("%.1f ms", float64(v)/1e6)
		case v >= 1_000:
			return fmt.Sprintf("%.0f µs", float64(v)/1e3)
		default:
			return fmt.Sprintf("%d ns", v)
		}
	case "bytes":
		return formatBytes(v)
	default:
		return fmt.Sprintf("%d", v)
	}
}

func shortProfileLocation(loc string) string {
	if loc == "" {
		return "—"
	}
	norm := strings.ReplaceAll(loc, "\\", "/")
	parts := strings.Split(norm, "/")
	if len(parts) <= 2 {
		return norm
	}
	return strings.Join(parts[len(parts)-2:], "/")
}
