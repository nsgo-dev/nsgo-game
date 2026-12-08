package editor

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/editor/theme"
	"github.com/nsgo-dev/game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// RightRailView renders the editor's right sidebar: TasksPanelView when Background Tasks are open,
// InspectorView alone when AgentModeNone is chosen, or the Agent / Inspector / History tab bar
// keeping InspectorView active by default at 272 pt and showing AgentPanelView or AgentHistoryView
// (380 pt) when selected.
func RightRailView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	tasksOpenMemo := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return !ed.Playing() && ed.TasksPanelOpen()
	})
	modeMemo := core.NewMemo(cx, func() AgentMode {
		_ = rev.Get()
		return ed.AgentMode()
	})
	tabMemo := core.NewMemo(cx, func() RightRailTab {
		_ = rev.Get()
		return ed.RightRailTab()
	})
	type railThemeKey struct {
		dark bool
		lang string
	}
	darkMemo := core.NewMemo(cx, func() railThemeKey {
		_ = rev.Get()
		return railThemeKey{
			dark: ed.Palette(cx).Dark,
			lang: ed.ResolvedLanguage(),
		}
	})

	return core.Show{
		When: tasksOpenMemo.Get,
		Then: func(cx *core.Scope) core.Node {
			return TasksPanelView(cx, ed, rev)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					return modeMemo.Get() == AgentModeNone
				},
				Then: func(cx *core.Scope) core.Node {
					return InspectorView(cx, ed, rev)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							return tabMemo.Get() == RightTabAgent
						},
						Then: func(cx *core.Scope) core.Node {
							return AgentPanelView(cx, ed, rev)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool {
									return tabMemo.Get() == RightTabHistory
								},
								Then: func(cx *core.Scope) core.Node {
									return core.Dynamic(func(cx *core.Scope) core.Node {
										p := theme.PaletteFor(darkMemo.Get().dark)
										return core.View{
											TestID: "right-rail-history-wrap",
											Style: dockedStyle(cx, core.Style{
												Width:       core.Pt(380),
												FlexShrink:  core.NoShrink,
												Background:  p.Panel,
												Borders:     core.Edges{Left: 1},
												BorderColor: p.Line,
												Overflow:    core.Hidden,
											}),
											Children: []core.Node{
												rightRailTabBar(cx, ed, rev, p, true),
												AgentHistoryView(cx, ed, rev),
											},
										}
									})
								},
								Else: func(cx *core.Scope) core.Node {
									wsMemo := core.NewMemo(cx, func() string {
										_ = rev.Get()
										return ed.workspaceStateKey()
									})
									return core.Dynamic(func(cx *core.Scope) core.Node {
										p := theme.PaletteFor(darkMemo.Get().dark)
										return core.View{
											TestID: "right-rail-inspector-wrap",
											Style: dockedStyle(cx, core.Style{
												Width:       core.Pt(380),
												FlexShrink:  core.NoShrink,
												Background:  p.Panel,
												Borders:     core.Edges{Left: 1},
												BorderColor: p.Line,
											}),
											Children: []core.Node{
												rightRailTabBar(cx, ed, rev, p, true),
												core.View{
													Style: core.Style{
														Direction: core.Row,
														FlexGrow:  1,
														FlexBasis: core.Pt(0),
														MinHeight: core.Pt(0),
														Overflow:  core.Hidden,
													},
													Children: []core.Node{
														core.Dynamic(func(cx *core.Scope) core.Node {
															_ = wsMemo.Get()
															if stateNode := inspectorWorkspaceStateView(cx, ed, ed.WorkspaceState()); stateNode != nil {
																return stateNode
															}
															return InspectorView(cx, ed, rev)
														}),
													},
												},
											},
										}
									})
								},
							}
						},
					}
				},
			}
		},
	}
}

// rightRailTabBar renders the 44 pt Agent / Inspector header bar matching docs/design/editor/Main.dc.html and AgentStates.dc.html.
func rightRailTabBar(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette, showFullChip bool) core.Node {
	agentTabRef := &core.Ref{}
	inspectorTabRef := &core.Ref{}
	if ed.focus.ctrl != nil {
		ed.focus.ctrl.registerCandidate(cx, RegionInspector, agentTabRef, nil)
		ed.focus.ctrl.registerCandidate(cx, RegionInspector, inspectorTabRef, nil)
	}
	shortcutTip := func(name, cmdID string) string {
		if sc := ed.EffectiveShortcut(cmdID); sc != "" {
			return specShortcutTip(name, FormatShortcut(sc, cx.Env().OS()))
		}
		return name
	}
	tabBtn := func(ref *core.Ref, testID, label, cmdID string, tab RightRailTab) core.Node {
		children := []core.Node{
			core.Text{
				Content: label,
				StyleFunc: func() core.Style {
					_ = rev.Get()
					cur := ed.Palette(cx)
					col := cur.TextFaint
					if ed.RightRailTab() == tab {
						col = cur.TextPrimary
					}
					return core.Style{
						FontSize:   12.5,
						FontWeight: core.FontWeightMedium,
						Color:      col,
					}
				},
			},
		}
		if tab == RightTabAgent {
			children = append(children, core.Show{
				When: func() bool {
					_ = rev.Get()
					return ed.HasPendingReview() || (ed.HasPendingAgentTurn() && ed.RightRailTab() != RightTabAgent)
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "agent-tab-pending-dot",
						Label:  ed.T("agentTurn.reviewWaiting"),
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pt(6),
								Height:       core.Pt(6),
								CornerRadius: 3,
								Background:   ed.Palette(cx).Accent.Fg,
							}
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							_ = rev.Get()
							return ed.CodeReviewHasWaitingCard()
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "agent-tab-review-dot",
								Label:  ed.T("agentTurn.reviewWaiting"),
								Style: core.Style{
									Width:        core.Pt(6),
									Height:       core.Pt(6),
									CornerRadius: 3,
									Background:   p.Accent.Fg,
								},
							}
						},
					}
				},
			})
			children = append(children, core.Show{
				When: func() bool {
					_ = rev.Get()
					return !ed.HasPendingReview() && ed.DataTableReviewPaused()
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						TestID: "right-tab-agent-review-dot",
						Label:  ed.T("dtReview.reviewWaiting"),
						Style: core.Style{
							Width:        core.Pt(6),
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.Accent.Fg,
						},
					}
				},
			})
		}
		return base.Radio{
			Ref:     ref,
			TestID:  testID,
			Label:   label,
			Tooltip: specTooltipNode(p, shortcutTip(label, cmdID)),
			Checked: func() bool {
				_ = rev.Get()
				return ed.RightRailTab() == tab
			},
			OnChange: func(checked bool) {
				if checked {
					ed.SetRightRailTab(tab)
				}
			},
			StyleFunc: func() core.Style {
				_ = rev.Get()
				cur := ed.Palette(cx)
				active := ed.RightRailTab() == tab
				bg := core.Transparent
				if active {
					bg = cur.Raised
				}
				return core.Style{
					Direction:      core.Row,
					Gap:            6,
					Height:         core.Pt(specButtonHeight),
					MinHeight:      core.Pt(specRowHeight),
					MinWidth:       core.Pt(specRowHeight),
					Padding:        core.Symmetric(0, specSpace12),
					CornerRadius:   specRadiusButton,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Background:     bg,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: cur.Raised},
					FocusVisible:   cur.FocusRing(2),
				}
			},
			Children: children,
		}
	}

	var trailing core.Node
	if showFullChip {
		trailing = AgentStatusChipView(cx, ed, rev)
	} else {
		trailing = compactAgentChip(ed, rev, p)
	}

	historyBtn := core.View{
		TestID: "right-rail-tab-history",
		Role:   core.RoleButton,
		Label:  ed.T("threads.history.title"),
		StyleFunc: func() core.Style {
			_ = rev.Get()
			var bg core.Color
			if ed.RightRailTab() == RightTabHistory {
				bg = p.Raised
			}
			return core.Style{
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				FlexShrink:     core.NoShrink,
				CornerRadius:   6,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     bg,
				FocusVisible:   p.FocusRing(2),
			}
		},
		OnPress: func(core.PressEvent) {
			if ed.RightRailTab() == RightTabHistory {
				ed.SetRightRailTab(RightTabAgent)
			} else {
				ed.SetRightRailTab(RightTabHistory)
			}
		},
		Children: []core.Node{
			specDynamicIcon(func() *core.SVG { return lucide.Clock() }, 14, func() core.Color {
				_ = rev.Get()
				if ed.RightRailTab() == RightTabHistory {
					return p.TextPrimary
				}
				return p.TextMuted
			}),
		},
	}

	return core.View{
		TestID: "right-rail-header",
		Style: core.Style{
			MinHeight:   core.Pt(specHeaderHeight),
			FlexShrink:  core.NoShrink,
			Direction:   core.Row,
			Wrap:        core.Wrap,
			AlignItems:  core.AlignCenter,
			Gap:         specSpace8,
			Padding:     core.Symmetric(7, specSpace12),
			Background:  p.Panel,
			Borders:     core.Edges{Bottom: 1},
			BorderColor: p.Line,
		},
		Children: []core.Node{
			base.RadioGroup{
				TestID: "right-rail-tabs",
				Label:  ed.T("region.inspector"),
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        specSpace4,
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					tabBtn(agentTabRef, "right-tab-agent", ed.T("agent.tab"), CmdAgentTab, RightTabAgent),
					tabBtn(inspectorTabRef, "right-tab-inspector", ed.T("inspector.title"), CmdInspectorTab, RightTabInspector),
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			historyBtn,
			trailing,
		},
	}
}

// compactAgentChip renders a compact status dot/button in the Inspector tab header so the author can jump to Agent or Connect.
func compactAgentChip(ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	return core.View{
		TestID: "right-rail-agent-pill",
		Role:   core.RoleButton,
		LabelFunc: func() string {
			_ = rev.Get()
			return ed.AgentLiveAnnouncement()
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Height:       core.Pt(specRowHeight),
			MinHeight:    core.Pt(specRowHeight),
			MinWidth:     core.Pt(specRowHeight),
			Padding:      core.Symmetric(0, 8),
			Gap:          6,
			CornerRadius: 14,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			FocusVisible: p.FocusRing(2),
		},
		OnPress: func(core.PressEvent) {
			if ed.AgentStatus() == AgentStatusNotConnected {
				ed.OpenConnectDialog()
				return
			}
			ed.SetRightRailTab(RightTabAgent)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					_ = rev.Get()
					col := p.Changed.Fg
					switch ed.AgentStatus() {
					case AgentStatusConnected:
						col = p.Added.Fg
					case AgentStatusWorking:
						col = p.Agent.Fg
					case AgentStatusWaitingForYou:
						col = p.Warning.Fg
					case AgentStatusDisconnected, AgentStatusOffline:
						col = p.Removed.Fg
					case AgentStatusLimitReached:
						col = p.Removed.Fg
					case AgentStatusReconnecting:
						col = p.TextFaint
					}
					return core.Style{
						Width:        core.Pt(6),
						Height:       core.Pt(6),
						CornerRadius: 3,
						Background:   col,
					}
				},
			},
			core.Text{
				ContentFunc: func() string {
					_ = rev.Get()
					switch ed.AgentStatus() {
					case AgentStatusConnected:
						if ed.AgentUsingLocalBuiltInServer() {
							return ed.T("agentUI.connectedLocal")
						}
						if len(ed.AgentClients()) == 0 && (ed.AgentMode() == AgentModeAPIKey || ed.HasActiveBuiltInAPIKey()) {
							return "API"
						}
						return "MCP"
					case AgentStatusWorking:
						return ed.T("agent.status.workingShort")
					case AgentStatusWaitingForYou:
						return ed.T("agent.status.waitingShort")
					case AgentStatusReconnecting:
						return ed.T("agent.status.reconnectingShort")
					case AgentStatusDisconnected:
						return ed.T("agent.status.disconnected")
					case AgentStatusLimitReached:
						return ed.T("agent.status.limitShort")
					case AgentStatusOffline:
						return ed.T("agent.status.offline")
					default:
						return ed.T("agent.connectShort")
					}
				},
				Style: core.Style{
					FontSize: 11,
					Color:    p.TextMuted,
				},
			},
		},
	}
}

// AgentStatusChipView renders the status chip for the Agent panel header matching docs/design/editor/AgentStates.dc.html
// using exclusively Spec.dc.html tokens and announcing state transitions through LiveRegionPolite.
func AgentStatusChipView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	// 1.2 s pulse for the Working dot (600 ms half-period), disabled under ReduceMotion.
	pulseOn := core.NewSignal(cx, true)
	elapsedTick := core.NewSignal(cx, uint64(0))

	statusMemo := core.NewMemo(cx, func() AgentStatus {
		_ = rev.Get()
		return ed.AgentStatus()
	})
	reduceMotion := core.NewMemo(cx, func() bool {
		return cx.Env().ReduceMotion()
	})
	type railThemeKey struct {
		dark bool
		lang string
	}
	darkMemo := core.NewMemo(cx, func() railThemeKey {
		_ = rev.Get()
		return railThemeKey{
			dark: ed.Palette(cx).Dark,
			lang: ed.ResolvedLanguage(),
		}
	})

	cx.Effect(func() {
		st := statusMemo.Get()
		rm := reduceMotion.Get()
		if st == AgentStatusWorking && !rm {
			stopped := false
			var stop func() bool
			var tick func()
			tick = func() {
				if stopped {
					return
				}
				pulseOn.Set(!pulseOn.Get())
				stop = cx.AfterFunc(600*time.Millisecond, tick)
			}
			stop = cx.AfterFunc(600*time.Millisecond, tick)
			cx.Cleanup(func() {
				stopped = true
				if stop != nil {
					stop()
				}
			})
		} else {
			pulseOn.Set(true)
		}
		if st == AgentStatusWaitingForYou {
			stopped := false
			var stop func() bool
			var tick func()
			tick = func() {
				if stopped {
					return
				}
				elapsedTick.Set(elapsedTick.Get() + 1)
				stop = cx.AfterFunc(time.Second, tick)
			}
			stop = cx.AfterFunc(time.Second, tick)
			cx.Cleanup(func() {
				stopped = true
				if stop != nil {
					stop()
				}
			})
		}
	})

	chipContent := core.Dynamic(func(cx *core.Scope) core.Node {
		st := statusMemo.Get()
		p := theme.PaletteFor(darkMemo.Get().dark)
		switch st {
		case AgentStatusConnected:
			pill := core.View{
				TestID: "agent-status-chip",
				Role:   core.RoleButton,
				LabelFunc: func() string {
					_ = rev.Get()
					if ed.AgentUsingLocalBuiltInServer() {
						return ed.T("agentUI.connectedLocalLabel", l10n.Param("tooltip", ed.AgentStatusTooltip()))
					}
					if len(ed.AgentClients()) == 0 && (ed.AgentMode() == AgentModeAPIKey || ed.HasActiveBuiltInAPIKey()) {
						return ed.T("agentUI.connectedAPILabel", l10n.Param("tooltip", ed.AgentStatusTooltip()))
					}
					return ed.T("agentUI.connectedMCPLabel", l10n.Param("tooltip", ed.AgentStatusTooltip()))
				},
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(specRowHeight),
					MinHeight:    core.Pt(specRowHeight),
					MinWidth:     core.Pt(specRowHeight),
					Padding:      core.Symmetric(0, 10),
					Gap:          6,
					CornerRadius: 12,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
					FocusVisible: p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) {
					ed.OpenConnectDialog()
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-status-dot",
						StyleFunc: func() core.Style {
							_ = rev.Get()
							bg := p.Added.Fg
							if ed.PlayAgentPlaying() {
								bg = p.Agent.Fg
							}
							return core.Style{
								Width:        core.Pt(6),
								Height:       core.Pt(6),
								CornerRadius: 3,
								Background:   bg,
								FlexShrink:   core.NoShrink,
							}
						},
					},
					core.Text{
						TestID: "agent-status-text",
						ContentFunc: func() string {
							_ = rev.Get()
							if ed.PlayAgentPlaying() {
								return ed.T("agent.playDot.agentPlaying")
							}
							if ed.AgentUsingLocalBuiltInServer() {
								return ed.T("agentUI.connectedLocal")
							}
							if len(ed.AgentClients()) == 0 && (ed.AgentMode() == AgentModeAPIKey || ed.HasActiveBuiltInAPIKey()) {
								return ed.T("agentUI.connectedAPI")
							}
							return ed.T("agentUI.connectedMCP")
						},
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.TextMuted,
						},
					},
				},
			}
			return ui.Tooltip{
				TestID: "agent-status-tooltip",
				TextFunc: func() string {
					_ = rev.Get()
					return ed.AgentStatusTooltip()
				},
				Trigger: pill,
			}

		case AgentStatusWorking:
			pulseHalo := ui.Alpha(p.Agent.Fg, 0.25)
			return core.View{
				TestID: "agent-status-chip",
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(24),
					Padding:      core.Symmetric(0, 10),
					Gap:          6,
					CornerRadius: 12,
					Background:   p.Agent.Fill,
					BorderWidth:  1,
					BorderColor:  p.Agent.Edge,
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-status-dot",
						StyleFunc: func() core.Style {
							halo := pulseHalo
							op := float32(1)
							if !reduceMotion.Get() && !pulseOn.Get() {
								op = 0.45
								halo = 0
							}
							return core.Style{
								Width:          core.Pt(10),
								Height:         core.Pt(10),
								CornerRadius:   5,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     halo,
								Opacity:        core.Alpha(op),
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:        core.Pt(6),
									Height:       core.Pt(6),
									CornerRadius: 3,
									Background:   p.Agent.Fg,
								},
							},
						},
					},
					core.Text{
						TestID: "agent-status-text",
						ContentFunc: func() string {
							_ = rev.Get()
							step, total := ed.AgentWorkingProgress()
							if step <= 0 {
								step = 1
							}
							if total > 0 {
								return ed.T("agentUI.workingStepOf", l10n.Param("step", step), l10n.Param("total", total))
							}
							return ed.T("agentUI.workingStep", l10n.Param("step", step))
						},
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.TextSecondary,
						},
					},
				},
			}

		case AgentStatusWaitingForYou:
			return core.View{
				TestID: "agent-status-chip",
				Role:   core.RoleButton,
				LabelFunc: func() string {
					_ = rev.Get()
					_ = elapsedTick.Get()
					return ed.T("agentUI.waitingFocusLabel", l10n.Param("elapsed", ed.AgentWaitingElapsed()))
				},
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(specRowHeight),
					MinHeight:    core.Pt(specRowHeight),
					MinWidth:     core.Pt(specRowHeight),
					Padding:      core.Symmetric(0, 10),
					Gap:          6,
					CornerRadius: 14,
					Background:   p.Warning.Fill,
					BorderWidth:  1,
					BorderColor:  p.Warning.Edge,
					FocusVisible: p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) {
					ed.FocusOpenAgentRequest()
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.Clock(),
						Style: core.Style{
							Width:      core.Pt(13),
							Height:     core.Pt(13),
							Color:      p.Warning.Fg,
							FlexShrink: core.NoShrink,
						},
					},
					core.Text{
						TestID: "agent-status-text",
						ContentFunc: func() string {
							_ = rev.Get()
							_ = elapsedTick.Get()
							return ed.T("agentUI.waitingElapsed", l10n.Param("elapsed", ed.AgentWaitingElapsed()))
						},
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.Warning.Fg,
						},
					},
				},
			}

		case AgentStatusReconnecting:
			return core.View{
				TestID: "agent-status-chip",
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(24),
					Padding:      core.Symmetric(0, 10),
					Gap:          6,
					CornerRadius: 12,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.RefreshCw(),
						Style: core.Style{
							Width:      core.Pt(13),
							Height:     core.Pt(13),
							Color:      p.TextMuted,
							FlexShrink: core.NoShrink,
						},
					},
					core.Text{
						TestID: "agent-status-text",
						ContentFunc: func() string {
							_ = rev.Get()
							attempt, total := ed.AgentReconnectProgress()
							return ed.T("agentUI.reconnectingTry", l10n.Param("attempt", attempt), l10n.Param("total", total))
						},
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.TextMuted,
						},
					},
				},
			}

		case AgentStatusDisconnected:
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-status-chip",
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Height:       core.Pt(24),
							Padding:      core.Symmetric(0, 10),
							Gap:          6,
							CornerRadius: 12,
							Background:   p.Removed.Fill,
							BorderWidth:  1,
							BorderColor:  p.Removed.Edge,
						},
						Children: []core.Node{
							core.SVGView{
								SVG: lucide.Unplug(),
								Style: core.Style{
									Width:      core.Pt(13),
									Height:     core.Pt(13),
									Color:      p.Removed.Fg,
									FlexShrink: core.NoShrink,
								},
							},
							core.Text{
								TestID:  "agent-status-text",
								Content: ed.T("agent.status.disconnected"),
								Style: core.Style{
									FontSize: 11.5,
									Color:    p.Removed.Fg,
								},
							},
						},
					},
					core.View{
						TestID: "agent-status-reconnect",
						Role:   core.RoleButton,
						Label:  ed.T("agentUI.reconnect"),
						Style: core.Style{
							Height:         core.Pt(specRowHeight),
							MinHeight:      core.Pt(specRowHeight),
							MinWidth:       core.Pt(specRowHeight),
							Padding:        core.Symmetric(0, 8),
							CornerRadius:   6,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     p.Raised,
							BorderWidth:    1,
							BorderColor:    p.LineRaised,
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.ReconnectAgent()
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("agentUI.reconnect"),
								Style: core.Style{
									FontSize: 11.5,
									Color:    p.TextSecondary,
								},
							},
						},
					},
					core.View{
						TestID: "agent-status-troubleshoot",
						Role:   core.RoleButton,
						Label:  ed.T("agentUI.troubleshoot"),
						Style: core.Style{
							Height:         core.Pt(specRowHeight),
							MinHeight:      core.Pt(specRowHeight),
							MinWidth:       core.Pt(specRowHeight),
							Padding:        core.Symmetric(0, 8),
							CornerRadius:   6,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.TroubleshootAgentConnection()
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("agentUI.troubleshoot"),
								Style: core.Style{
									FontSize: 11.5,
									Color:    p.TextMuted,
								},
							},
						},
					},
				},
			}

		case AgentStatusLimitReached:
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-status-chip",
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Height:       core.Pt(24),
							Padding:      core.Symmetric(0, 10),
							Gap:          6,
							CornerRadius: 12,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
						},
						Children: []core.Node{
							core.SVGView{
								SVG: lucide.Gauge(),
								Style: core.Style{
									Width:      core.Pt(13),
									Height:     core.Pt(13),
									Color:      p.Removed.Fg,
									FlexShrink: core.NoShrink,
								},
							},
							core.Text{
								TestID: "agent-status-text",
								ContentFunc: func() string {
									_ = rev.Get()
									return ed.T("agentUI.limitReachedResets", l10n.Param("reset", ed.AgentUsageResetLabel()))
								},
								Style: core.Style{
									FontSize: 11.5,
									Color:    p.TextSecondary,
								},
							},
						},
					},
					ui.Button{
						TestID:  "agent-status-usage",
						Text:    ed.T("agentUI.usage"),
						Label:   ed.T("agentUI.openUsageSettings"),
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						Color:   func() core.Color { return p.Panel },
						TextStyle: core.Style{
							FontSize:   11.5,
							FontWeight: 500,
							Color:      p.Accent.Fg,
						},
						Style: core.Style{
							Height:       core.Pt(24),
							Padding:      core.Symmetric(0, 8),
							CornerRadius: 6,
							FocusVisible: p.FocusRing(2),
						},
						OnPress: func() {
							ed.OpenSettingsPage(SettingsPageUsage)
						},
					},
				},
			}

		case AgentStatusOffline:
			return core.View{
				TestID: "agent-status-chip",
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(24),
					Padding:      core.Symmetric(0, 10),
					Gap:          6,
					CornerRadius: 12,
					Background:   p.Removed.Fill,
					BorderWidth:  1,
					BorderColor:  p.Removed.Edge,
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.WifiOff(),
						Style: core.Style{
							Width:      core.Pt(13),
							Height:     core.Pt(13),
							Color:      p.Removed.Fg,
							FlexShrink: core.NoShrink,
						},
					},
					core.Text{
						TestID:  "agent-status-text",
						Content: ed.T("agentUI.disconnectedOffline"),
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.Removed.Fg,
						},
					},
				},
			}
		default:
			return core.View{
				TestID: "agent-status-chip",
				Role:   core.RoleButton,
				Label:  ed.T("agentUI.connectAnAgent"),
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Height:       core.Pt(specRowHeight),
					MinHeight:    core.Pt(specRowHeight),
					MinWidth:     core.Pt(specRowHeight),
					Padding:      core.Symmetric(0, 10),
					Gap:          6,
					CornerRadius: 12,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
					FocusVisible: p.FocusRing(2),
				},
				OnPress: func(core.PressEvent) {
					ed.OpenConnectDialog()
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-status-dot",
						Style: core.Style{
							Width:        core.Pt(6),
							Height:       core.Pt(6),
							CornerRadius: 3,
							Background:   p.Changed.Fg,
							FlexShrink:   core.NoShrink,
						},
					},
					core.Text{
						TestID:  "agent-status-text",
						Content: ed.T("agentUI.connectAgent"),
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.TextSecondary,
						},
					},
				},
			}
		}
	})

	return core.View{
		TestID:     "agent-status-live",
		Role:       core.RoleStatus,
		LiveRegion: core.LiveRegionPolite,
		LabelFunc: func() string {
			_ = rev.Get()
			return ed.AgentLiveAnnouncement()
		},
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{chipContent},
	}
}

// AgentPanelView renders the Agent tab panel: 44 pt header with tabs and status chip,
// scene-grouped thread header and switcher popover, scrollable thread of persisted requests /
// live user turns / streamed steps / permission cards / review summaries or empty-thread orientation,
// and AgentComposerView (@-mentions, context chips, hover preview, and context meter) or the
// working "Add to this request" + Stop footer.
func AgentPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	addDraft := core.NewSignal(cx, "")
	hoveredTurnID := core.NewSignal(cx, "")
	focusedTurnID := core.NewSignal(cx, "")
	openReqRef := new(core.Ref)
	panelRef := new(core.Ref)
	switcherBtnRef := new(core.Ref)
	cardRef := new(core.Ref)
	allowOnceRef := new(core.Ref)
	allowAlwaysRef := new(core.Ref)
	denyRef := new(core.Ref)
	ed.SetAgentPanelRef(panelRef)
	cx.Cleanup(func() {
		if ed.focus.ctrl != nil && ed.focus.ctrl.agentPanelRef == panelRef {
			ed.SetAgentPanelRef(nil)
		}
		ed.setLivePermissionCardFocused(false)
	})
	if ed.focus.ctrl != nil {
		ed.focus.ctrl.registerCandidate(cx, RegionInspector, switcherBtnRef, func() bool {
			return ed.RightRailTab() == RightTabAgent
		})
	}

	pendingAskMemo := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.PendingAgentPermissionAsk() != nil && !ed.CodeReviewOpen()
	})
	// Permission card keyboard shortcuts (Spec.dc.html "CARD · PERMISSION OR QUESTION FOCUSED"):
	// Mod+Enter allows once, Alt+Enter adds Always rule, Mod+Backspace/Delete denies,
	// Up/Down cycle choices. Mounted only while a permission ask is pending so it never
	// shadows Scene Tree, Sketch, Review, or Composer shortcuts at rest.
	permissionCardKeyScope := core.Show{
		When: pendingAskMemo.Get,
		Then: func(cx *core.Scope) core.Node {
			cardKeyOpts := core.KeyOptions{When: core.KeyNotEditing}
			cx.OnKeyWith("mod+enter", cardKeyOpts, func() {
				if ed.shortcutCaptureActive || ed.CapturingKey() {
					return
				}
				if cardRef.HoldsFocus() {
					ed.AllowPermissionOnce()
					return
				}
				ed.dispatchBoundShortcut("mod+enter")
			})
			cx.OnKeyWith("alt+enter", cardKeyOpts, func() {
				if ed.shortcutCaptureActive || ed.CapturingKey() || !cardRef.HoldsFocus() {
					return
				}
				ed.AllowPermissionAlways()
			})
			cx.OnKeyWith("mod+backspace", cardKeyOpts, func() {
				if ed.shortcutCaptureActive || ed.CapturingKey() {
					return
				}
				if cardRef.HoldsFocus() {
					ed.DenyPermission()
					return
				}
				ed.dispatchBoundShortcut("mod+backspace")
			})
			cx.OnKeyWith("mod+delete", cardKeyOpts, func() {
				if ed.shortcutCaptureActive || ed.CapturingKey() || !cardRef.HoldsFocus() {
					return
				}
				ed.DenyPermission()
			})
			cx.OnKeyWith("down", cardKeyOpts, func() {
				if ed.shortcutCaptureActive || ed.CapturingKey() || !cardRef.HoldsFocus() {
					return
				}
				moveAgentCardFocus([]*core.Ref{allowOnceRef, allowAlwaysRef, denyRef}, +1)
			})
			cx.OnKeyWith("up", cardKeyOpts, func() {
				if ed.shortcutCaptureActive || ed.CapturingKey() || !cardRef.HoldsFocus() {
					return
				}
				moveAgentCardFocus([]*core.Ref{allowOnceRef, allowAlwaysRef, denyRef}, -1)
			})
			return nil
		},
	}

	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if ed.shortcutCaptureActive || ed.CapturingKey() || ed.CodeReviewOpen() {
			return
		}
		if cardRef.HoldsFocus() {
			// Spec rule 02 & CARD scope: Esc leaves the permission card unanswered;
			// the agent keeps waiting and NEVER denies or stops.
			if refMounted(panelRef) {
				panelRef.Focus()
			}
			return
		}
		if ed.AgentSwitcherOpen() {
			ed.SetAgentSwitcherOpen(false)
			return
		}
		if ed.AgentRewindOpenTurnID() != "" {
			ed.CloseAgentRewindPopover()
			return
		}
		if ed.CommandPaletteOpen() || ed.ConnectDialogOpen() || ed.SettingsOpen() || ed.AskInPlaceOpen() || ed.PermissionsDraftOpen() || ed.HistoryPreviewActive() || ed.MentionPickerOpen() || ed.ContextBreakdownOpen() {
			return
		}
		if ed.AgentPointingActive() {
			ed.CancelAgentPointing()
			return
		}
		if ed.SketchActive() {
			ed.FinishSketch()
		}
	})
	focusSeqMemo := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.agent.focusRequestSeq
	})
	cx.Effect(func() {
		if focusSeqMemo.Get() > 0 {
			openReqRef.Focus()
		}
	})

	focusCardSeqMemo := core.NewMemo(cx, func() uint64 {
		_ = rev.Get()
		return ed.agent.liveFocusCardSeq
	})
	lastFocusedCardSeq := uint64(0)
	cx.Effect(func() {
		seq := focusCardSeqMemo.Get()
		if seq == 0 || seq == lastFocusedCardSeq {
			return
		}
		lastFocusedCardSeq = seq
		cx.Post(func() {
			if refMounted(allowOnceRef) {
				allowOnceRef.Focus()
			}
		})
	})

	threadKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		var b strings.Builder
		activePlan := ed.ActivePlan()
		activePlanID := ""
		if activePlan != nil {
			activePlanID = activePlan.ID
		}
		fmt.Fprintf(&b, "%v|%s|%s|seq=%d|at=%d|rev=%s:%d|off=%v|lim=%v|q=%d|pt=%s|rv=%s|t=%d|th=%d:%s:%s|ct=%d:%d:%d:%s|pl=%s|",
			ed.Palette(cx).Dark,
			ed.ResolvedLanguage(),
			ed.AgentStatus(),
			ed.AgentTurnSeq(),
			ed.agentTurnRev,
			ed.review.outcome,
			ed.review.uiRev,
			ed.agent.offline,
			ed.AgentCapReached(),
			len(ed.agent.queued),
			ed.agent.pointingTurnID,
			ed.agent.openReviewTurnID,
			len(ed.agent.turns),
			ed.agentThreads.rev,
			ed.agentThreads.activeThreadID,
			ed.agentThreads.expandedRequestID,
			len(ed.agentComposer.turns),
			ed.agentComposer.threadRev,
			len(ed.AgentThreadSummary()),
			ed.AgentThreadID(),
			activePlanID,
		)
		for _, t := range ed.agent.turns {
			kept, revd, notChk := false, false, 0
			if t.PendingReview != nil {
				kept, revd, notChk = t.PendingReview.Kept, t.PendingReview.Reverted, len(t.PendingReview.NotChecked)
			}
			fmt.Fprintf(&b, "%s:%s:%d:%d:%d:%d:%v:%v:%v:%s:%s:%v:%v:%d:%d:%d:%d", t.ID, t.Status, len(t.Steps), len(t.Images), len(t.FollowUps), len(t.ChangedFiles), t.Done, t.Stopped, t.SkipPlan, t.ReviewState, t.CheckpointID, kept, revd, notChk, len(t.Summary), len(t.Reply), len(t.Error))
			if t.Plan != nil {
				planDone, planTotal := t.Plan.DoneCount()
				fmt.Fprintf(&b, ":PL(%s,%d/%d)", t.Plan.Phase, planDone, planTotal)
			}
			if t.Partial != nil {
				fmt.Fprintf(&b, ":P(%v,%v,%v,%v)", t.Partial.Pointing, t.Partial.Kept, t.Partial.TryingAnother, t.Partial.HasPoint)
			}
			if t.Stuck != nil {
				fmt.Fprintf(&b, ":S(%s,%d)", t.Stuck.Resolution, len(t.Stuck.Failures))
			}
			if t.Lost != nil {
				fmt.Fprintf(&b, ":L(%s,%v,%v,%v)", t.Lost.Kind, t.Lost.Reconnected, t.Lost.AskResumePending, t.Lost.Resumed)
			}
			if t.StoppedState != nil {
				fmt.Fprintf(&b, ":ST(%v,%d)", t.StoppedState.Resumed, t.StoppedState.AtStep)
			}
			if t.Mismatch != nil {
				fmt.Fprintf(&b, ":M(%d,%v)", len(t.Mismatch.Rows), t.Mismatch.AskedWhy)
			}
			if t.Review != nil {
				fmt.Fprintf(&b, ":R(%d,%v,%v)", t.Review.Count(), t.Review.Kept, t.Review.Discarded)
			}
			b.WriteByte('|')
			for _, st := range t.Steps {
				fmt.Fprintf(&b, "%s=%s:%v;", st.ID, st.Status, st.CanAllowNow)
			}
			if t.ModelError != nil {
				fmt.Fprintf(&b, "me=%d:%d:%d:%v:%s:%s;", t.ModelError.StatusCode, t.ModelError.RetryAttempt, t.ModelError.RetryTotal, t.ModelError.Retrying, t.ModelError.Headline, t.ModelError.AlternativeAgent)
			}
		}
		for _, q := range ed.agent.queued {
			fmt.Fprintf(&b, "q=%s:%v:%d;", q.ID, q.Offline, len(q.SelectionIDs))
		}
		if ask := ed.PendingAgentPermissionAsk(); ask != nil {
			fmt.Fprintf(&b, "ask:%s|", ask.ID)
		} else if ed.agent.openRequest != nil {
			fmt.Fprintf(&b, "req:%s|", ed.agent.openRequest.ID)
		}
		if ed.DataTableReviewPending() {
			fmt.Fprintf(&b, "dtrev:%d:%v", ed.dataTableReviewRev(), ed.DataTableReviewPaused())
		}
		fmt.Fprintf(&b, "|cr:%d:%v", ed.codeReviewStateRev(), ed.CodeReviewHasWaitingCard())
		return b.String()
	})

	workingMemo := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.AgentWorking()
	})

	type railThemeKey struct {
		dark bool
		lang string
	}
	darkMemo := core.NewMemo(cx, func() railThemeKey {
		_ = rev.Get()
		return railThemeKey{
			dark: ed.Palette(cx).Dark,
			lang: ed.ResolvedLanguage(),
		}
	})

	osKind := cx.Env().OS()
	bannerThemeKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return fmt.Sprintf("%v|%s", ed.Palette(cx).Dark, ed.ResolvedLanguage())
	})
	tabBar := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = bannerThemeKey.Get()
		p := theme.PaletteFor(darkMemo.Get().dark)
		return rightRailTabBar(cx, ed, rev, p, true)
	})

	bodyArea := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = threadKey.Get()
		p := ed.Palette(cx)
		turns := ed.AgentTurns()
		composerTurns := ed.AgentThreadTurns()
		summary := ed.AgentThreadSummary()
		pendingAsk := ed.PendingAgentPermissionAsk()
		openReq := ed.AgentOpenRequest()
		hasReviewCard := ed.HasAgentPanelCard()
		dtPending := ed.DataTableReviewPending()
		queued := ed.AgentQueuedRequests()
		var limitQueued []AgentQueuedRequest
		for _, q := range queued {
			if !q.Offline {
				limitQueued = append(limitQueued, q)
			}
		}
		limitReached := ed.AgentCapReached()
		active := ed.ActiveAgentThread()
		turnSnap, hasPendingTurn := ed.CurrentAgentTurn()
		activeRev := ed.ActiveAgentReview()
		offlineNodes := agentOfflineAndQueueSection(ed, p)
		waitingCard := agentCodeReviewWaitingCard(ed, p)
		activePlan := ed.ActivePlan()

		if active != nil && len(active.Requests) > 0 {
			return agentThreadConversationBody(cx, ed, rev, p, osKind, active, turns, pendingAsk, openReq, openReqRef, cardRef, allowOnceRef, allowAlwaysRef, denyRef, hoveredTurnID, focusedTurnID, activePlan)
		}
		ready := ed.ReadyToReviewTurns()
		if summary != "" || len(turns) > 0 || len(composerTurns) > 0 || pendingAsk != nil || openReq != nil || len(ready) > 0 || hasReviewCard || dtPending || len(queued) > 0 || limitReached || hasPendingTurn || len(offlineNodes) > 0 || activeRev != nil || waitingCard != nil || activePlan != nil {
			var items []core.Node
			if len(ready) > 0 {
				items = append(items, agentReadyToReviewBanner(ed, p, len(ready)))
			}
			if limitReached {
				items = append(items, agentLimitReachedCard(ed, p))
				if len(limitQueued) > 0 {
					items = append(items, agentQueuedRequestsView(ed, limitQueued, limitReached, p))
				}
			}
			if summary != "" {
				items = append(items, agentComposerSummaryCard(ed, p, summary))
			}
			for ti, turn := range turns {
				items = append(items, agentTurnView(ed, rev, ti, turn, activePlan, p, osKind, hoveredTurnID, focusedTurnID))
			}
			if len(composerTurns) > 0 {
				items = append(items, agentComposerThreadNodes(ed, p, composerTurns)...)
			}
			if hasReviewCard {
				items = append(items, agentReviewPanelCards(ed, p, turns)...)
			}
			if dtPending {
				items = append(items, agentPendingDataTableReviewCard(ed, p))
			}
			if hasPendingTurn {
				items = append(items, agentTurnSection(cx, ed, p, turnSnap))
			}
			if len(offlineNodes) > 0 {
				items = append(items, offlineNodes...)
			}
			if activeRev != nil {
				items = append(items, agentTurnReviewDrawer(ed, activeRev, p))
			}
			if waitingCard != nil {
				items = append(items, waitingCard)
			}
			if pendingAsk != nil {
				items = append(items, agentPermissionCardView(p, ed, *pendingAsk, osKind, cardRef, allowOnceRef, allowAlwaysRef, denyRef))
			} else if openReq != nil && !strings.HasSuffix(openReq.ID, "-stuck") && !strings.HasSuffix(openReq.ID, "-reconnect-ask") && (activePlan == nil || openReq.ID != activePlan.ID) {
				items = append(items, agentOpenRequestCard(ed, openReq, openReqRef, p))
			}
			if !limitReached && len(limitQueued) > 0 {
				items = append(items, agentQueuedRequestsView(ed, limitQueued, limitReached, p))
			}
			if activePlan != nil {
				items = append(items, agentPlanCardView(cx, ed, rev, p))
			}
			return ui.ScrollView{
				TestID: "agent-thread-scroll",
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-thread-list",
						Style: core.Style{
							Gap:     14,
							Padding: core.All(16),
						},
						Children: items,
					},
				},
			}
		}
		return agentEmptyThreadBody(cx, ed, p)
	})

	footer := core.Show{
		When: workingMemo.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				_ = bannerThemeKey.Get()
				p := theme.PaletteFor(darkMemo.Get().dark)
				return agentWorkingFooterView(cx, ed, p, addDraft)
			})
		},
		Else: func(cx *core.Scope) core.Node {
			return AgentComposerView(cx, ed, rev)
		},
	}

	return core.View{
		TestID: "agent-panel",
		Ref:    panelRef,
		Role:   core.RoleRegion,
		LabelFunc: func() string {
			_ = rev.Get()
			return ed.T("agentUI.agentPanelLabel")
		},
		Focusable: func() bool { return true },
		StyleFunc: func() core.Style {
			p := theme.PaletteFor(darkMemo.Get().dark)
			return dockedStyle(cx, core.Style{
				Width:       core.Pt(380),
				FlexShrink:  core.NoShrink,
				Background:  p.Panel,
				Borders:     core.Edges{Left: 1},
				BorderColor: p.Line,
				Overflow:    core.Hidden,
			})
		},
		Children: []core.Node{
			permissionCardKeyScope,
			tabBar,
			agentThreadHeaderBar(cx, ed, rev, switcherBtnRef),
			core.View{
				TestID: "editor-agent-panel",
				Style: core.Style{
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					Overflow:  core.Hidden,
				},
				Children: []core.Node{
					bodyArea,
					core.Show{
						When: func() bool {
							_ = rev.Get()
							return ed.AgentSwitcherOpen()
						},
						Then: func(cx *core.Scope) core.Node {
							return agentThreadSwitcherPopover(cx, ed, rev)
						},
					},
					// Bind ⌘↵ only while a draft plan is active so it never shadows CmdKeepAgentTurn
					// or permission card / review mod+enter shortcuts under NSGo's newest-wins key dispatch.
					core.Show{
						When: func() bool {
							_ = rev.Get()
							pl := ed.ActivePlan()
							return pl != nil && pl.Phase == PlanPhaseDraft && ed.PendingAgentPermissionAsk() == nil && !ed.CodeReviewOpen() && ed.AgentRewindOpenTurnID() == "" && !ed.MentionPickerOpen() && !ed.ContextBreakdownOpen()
						},
						Then: func(cx *core.Scope) core.Node {
							cx.OnKeyWith("mod+enter", core.KeyOptions{When: core.KeyNotEditing}, func() {
								if ed.IsTyping() || cardRef.HoldsFocus() || ed.PendingAgentPermissionAsk() != nil ||
									ed.CodeReviewOpen() || ed.AgentRewindOpenTurnID() != "" ||
									ed.AgentSwitcherOpen() || ed.MentionPickerOpen() || ed.ContextBreakdownOpen() ||
									ed.AskInPlaceOpen() || ed.askInPlaceKeyBlocked() ||
									ed.PermissionsDraftOpen() || ed.HistoryPreviewActive() || ed.AgentReviewOpen() ||
									ed.PendingTurnPromptOpen() || ed.SketchActive() || ed.SketchReading() != nil {
									return
								}
								pl := ed.ActivePlan()
								if pl == nil || pl.Phase != PlanPhaseDraft {
									return
								}
								if ok, _ := ed.CanApprovePlan(); ok {
									if _, err := ed.ApproveAgentPlan(); err != nil {
										ed.report(err)
									}
								}
							})
							return core.View{Style: core.Style{Position: core.Absolute, Width: core.Pt(0), Height: core.Pt(0)}}
						},
					},
					// Bind Esc only while a plan is running and no permission card / switcher / viewport pointing / composer popover
					// is active so Esc stops a running plan ("Running step 1 of N · Esc stops") without shadowing Esc elsewhere.
					core.Show{
						When: func() bool {
							_ = rev.Get()
							return ed.IsPlanRunning() && ed.PendingAgentPermissionAsk() == nil && !ed.CodeReviewOpen() && ed.AgentRewindOpenTurnID() == "" && !ed.AgentSwitcherOpen() && !ed.AgentPointingActive() && !ed.MentionPickerOpen() && !ed.ContextBreakdownOpen()
						},
						Then: func(cx *core.Scope) core.Node {
							cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyNotEditing}, func() {
								if cardRef.HoldsFocus() || ed.PendingAgentPermissionAsk() != nil ||
									ed.CodeReviewOpen() || ed.AgentRewindOpenTurnID() != "" ||
									ed.AgentSwitcherOpen() || ed.AgentPointingActive() || ed.MentionPickerOpen() || ed.ContextBreakdownOpen() ||
									ed.AskInPlaceOpen() || ed.askInPlaceKeyBlocked() || ed.ObjectContextMenuOpen() ||
									ed.PermissionsDraftOpen() || ed.HistoryPreviewActive() || ed.AgentReviewOpen() ||
									ed.PendingTurnPromptOpen() || ed.SketchActive() {
									return
								}
								if ed.IsPlanRunning() {
									if _, err := ed.StopAgentPlan(); err != nil {
										ed.report(err)
									}
								}
							})
							return core.View{Style: core.Style{Position: core.Absolute, Width: core.Pt(0), Height: core.Pt(0)}}
						},
					},
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = bannerThemeKey.Get()
				p := theme.PaletteFor(darkMemo.Get().dark)
				return agentRewindBannerView(ed, rev, p)
			}),
			footer,
		},
	}
}

func agentReadyToReviewBanner(ed *Editor, p theme.Palette, count int) core.Node {
	return core.View{
		TestID: "agent-ready-to-review-banner",
		Role:   core.RoleStatus,
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          8,
			CornerRadius: 10,
			Background:   p.Accent.Fill,
			BorderWidth:  1,
			BorderColor:  p.Accent.Edge,
			Padding:      core.Symmetric(8, 12),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(8),
					Height:       core.Pt(8),
					CornerRadius: 4,
					Background:   p.Accent.Fg,
					FlexShrink:   core.NoShrink,
				},
			},
			core.Text{
				Content: ed.T("agent.automationReadyBanner", l10n.Param("count", fmt.Sprintf("%d", count))),
				Style: core.Style{
					FontSize:   12,
					FontWeight: 600,
					Color:      p.TextPrimary,
				},
			},
		},
	}
}

func agentEmptyStateCard(ed *Editor, p theme.Palette) core.Node {
	connected := ed.AgentStatus() == AgentStatusConnected
	heading := ed.T("agentUI.emptyHeadingConnected")
	body := ed.T("agentUI.emptyBodyConnected")
	if !connected {
		heading = ed.T("agentUI.emptyHeadingDisconnected")
		body = ed.T("agentUI.emptyBodyDisconnected")
	}
	children := []core.Node{
		core.Text{
			Content: heading,
			Style: core.Style{
				FontSize:   13,
				FontWeight: 600,
				Color:      p.TextPrimary,
			},
		},
		core.Text{
			Content: body,
			Style: core.Style{
				FontSize: 12.5,
				Color:    p.TextMuted,
			},
		},
	}
	if !connected {
		children = append(children, core.View{
			TestID: "agent-empty-connect",
			Role:   core.RoleButton,
			Label:  ed.T("agentUI.connectAnAgent"),
			Style: core.Style{
				AlignSelf:      core.AlignStart,
				Height:         core.Pt(30),
				Padding:        core.Symmetric(0, 12),
				CornerRadius:   8,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Background:     p.TextPrimary,
				FocusVisible:   p.FocusRing(2),
			},
			OnPress: func(core.PressEvent) {
				ed.OpenConnectDialog()
			},
			Children: []core.Node{
				core.Text{
					Content: ed.T("agentUI.connectAnAgent"),
					Style: core.Style{
						FontSize:   12.5,
						FontWeight: 600,
						Color:      p.OnTextPrimary,
					},
				},
			},
		})
	}
	return core.View{
		TestID: "agent-empty-card",
		Style: core.Style{
			CornerRadius: 12,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.All(14),
			Gap:          8,
		},
		Children: children,
	}
}

func agentTurnView(ed *Editor, rev *core.Signal[uint64], turnIdx int, turn AgentTurn, activePlan *AgentPlan, p theme.Palette, osKind core.OS, hoveredTurnID, focusedTurnID *core.Signal[string]) core.Node {
	var children []core.Node
	if turn.Automation {
		stateLabel, stateFg, stateBg, stateEdge := automationReviewBadgeStyle(ed, turn.ReviewState, p)
		headerMeta := ed.T("agent.automationBadge")
		if turn.TriggerSummary != "" {
			headerMeta += " · " + turn.TriggerSummary
		}
		children = append(children, core.View{
			TestID: fmt.Sprintf("agent-turn-automation-%d", turnIdx),
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            8,
			},
			Children: []core.Node{
				core.Text{
					Content: headerMeta,
					Style: core.Style{
						FontSize:   11,
						FontWeight: 600,
						Color:      p.Agent.Fg,
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
					},
				},
				core.View{
					TestID: fmt.Sprintf("agent-turn-review-state-%d", turnIdx),
					Style: core.Style{
						Height:         core.Pt(20),
						Padding:        core.Symmetric(0, 8),
						CornerRadius:   10,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Background:     stateBg,
						BorderWidth:    1,
						BorderColor:    stateEdge,
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						core.Text{
							Content: stateLabel,
							Style: core.Style{
								FontSize:   10.5,
								FontWeight: 600,
								Color:      stateFg,
							},
						},
					},
				},
			},
		})
		if turn.CheckpointID != "" {
			children = append(children, core.Text{
				TestID:  fmt.Sprintf("agent-turn-checkpoint-%d", turnIdx),
				Content: ed.T("agent.automationCheckpoint", l10n.Param("id", turn.CheckpointID)),
				Style: core.Style{
					FontSize: 11,
					Color:    p.TextFaint,
				},
			})
		}
	}
	if turn.External {
		label := ed.T("agentUI.terminalSession")
		if turn.AgentName != "" {
			label = ed.T("agentUI.fromTerminal", l10n.Param("name", turn.AgentName))
		}
		children = append(children, core.Text{
			TestID:  fmt.Sprintf("agent-turn-external-%d", turnIdx),
			Content: label,
			Style: core.Style{
				FontSize:   11,
				FontWeight: 600,
				Color:      p.TextFaint,
			},
		})
	} else if turn.Prompt != "" || len(turn.Images) > 0 {
		turnID := turn.ID
		var bubbleChildren []core.Node
		if imgRow := agentTurnImagesRowView(turnIdx, turn.Images, p); imgRow != nil {
			bubbleChildren = append(bubbleChildren, imgRow)
		}
		if turn.Prompt != "" {
			bubbleChildren = append(bubbleChildren, core.Text{
				Content: turn.Prompt,
				Style: core.Style{
					FontSize: 12.5,
					Color:    p.TextPrimary,
				},
			})
		}
		if chips := agentTurnContextChips(ed, turn, p); len(chips) > 0 {
			bubbleChildren = append(bubbleChildren, core.View{
				Style: core.Style{
					Direction:  core.Row,
					Wrap:       core.Wrap,
					AlignItems: core.AlignCenter,
					Gap:        4,
				},
				Children: chips,
			})
		}
		children = append(children, core.View{
			TestID: fmt.Sprintf("agent-turn-user-%d", turnIdx),
			Style: core.Style{
				AlignItems: core.AlignEnd,
				Gap:        4,
			},
			OnMouseEnter: func(core.MouseEvent) {
				hoveredTurnID.Set(turnID)
			},
			OnMouseLeave: func(core.MouseEvent) {
				if hoveredTurnID.Get() == turnID {
					hoveredTurnID.Set("")
				}
			},
			OnFocusIn: func() {
				focusedTurnID.Set(turnID)
			},
			OnFocusOut: func() {
				if focusedTurnID.Get() == turnID {
					focusedTurnID.Set("")
				}
			},
			Children: []core.Node{
				core.View{
					TestID: fmt.Sprintf("agent-turn-prompt-%d", turnIdx),
					Focusable: func() bool {
						_ = rev.Get()
						return !ed.AgentWorking()
					},
					Style: core.Style{
						MaxWidth:     core.Pt(312),
						Padding:      core.Symmetric(8, 12),
						CornerRadius: 12,
						Background:   p.Raised,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
						Gap:          8,
						FocusVisible: p.FocusRing(2),
					},
					Children: bubbleChildren,
				},
				core.Show{
					When: func() bool {
						_ = rev.Get()
						if ed.AgentWorking() {
							return false
						}
						return hoveredTurnID.Get() == turnID || focusedTurnID.Get() == turnID || ed.AgentRewindOpenTurnID() == turnID
					},
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: fmt.Sprintf("agent-rewind-trigger-%d", turnIdx),
							Role:   core.RoleButton,
							Label:  ed.T("agent.rewind.trigger"),
							Expanded: func() bool {
								_ = rev.Get()
								return ed.AgentRewindOpenTurnID() == turnID
							},
							Style: core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Height:       core.Pt(24),
								Gap:          6,
								Padding:      core.Symmetric(0, 8),
								CornerRadius: 6,
								Hover:        &core.Style{Background: p.Raised},
								FocusVisible: p.FocusRing(2),
							},
							OnPress: func(core.PressEvent) {
								ed.ToggleAgentRewindPopover(turnID)
							},
							Children: []core.Node{
								core.SVGView{
									SVG: lucide.Undo2(),
									Style: core.Style{
										Width:      core.Pt(13),
										Height:     core.Pt(13),
										Color:      p.TextMuted,
										FlexShrink: core.NoShrink,
									},
								},
								core.Text{
									Content: ed.T("agent.rewind.trigger"),
									Style: core.Style{
										FontSize: 12,
										Color:    p.TextMuted,
									},
								},
							},
						}
					},
				},
			},
		})
		children = append(children, core.Show{
			When: func() bool {
				_ = rev.Get()
				return ed.AgentRewindOpenTurnID() == turnID
			},
			Then: func(cx *core.Scope) core.Node {
				return agentRewindPopoverView(ed, rev, turnID, p)
			},
		})
	}

	if turn.Plan != nil && (activePlan == nil || activePlan.ID != turn.Plan.PlanID) {
		children = append(children, agentTurnPlanReviewView(ed, turnIdx, turn.Plan, p))
	}

	// Stopped card renders DONE and NOT DONE sections directly inside the card; avoid duplicating steps above it.
	if len(turn.Steps) > 0 && turn.StoppedState == nil {
		stepNodes := make([]core.Node, 0, len(turn.Steps))
		for si, step := range turn.Steps {
			stepNodes = append(stepNodes, agentLiveStepRow(ed, turnIdx, si, step, p))
		}
		stepStyle := core.Style{
			Gap: 8,
		}
		if turn.Lost != nil && turn.Lost.Kind == AgentLostConnection && !turn.Lost.Resumed {
			stepStyle.Opacity = core.Alpha(0.75)
		}
		children = append(children, core.View{
			TestID:   fmt.Sprintf("agent-turn-steps-%d", turnIdx),
			Style:    stepStyle,
			Children: stepNodes,
		})
	}

	for fi, fu := range turn.FollowUps {
		children = append(children, agentFollowUpBubble(p, fmt.Sprintf("agent-followup-%d-%d", turnIdx, fi), fu.Text))
	}

	replyText := turn.Summary
	if replyText == "" {
		replyText = turn.Reply
	}
	if replyText != "" && (turn.PendingReview == nil || turn.PendingReview.Summary != replyText) {
		children = append(children, core.View{
			TestID: "agent-turn-reply-" + turn.ID,
			Children: []core.Node{
				core.Text{
					TestID:  fmt.Sprintf("agent-turn-summary-%d", turnIdx),
					Content: replyText,
					Style: core.Style{
						FontSize: 12.5,
						Color:    p.TextSecondary,
					},
				},
			},
		})
	} else if turn.Source == "in_place" && !turn.Done && !turn.Stopped && turn.Error == "" {
		statusText := ed.T("agentPanel.statusPending")
		if turn.Status == "running" {
			statusText = ed.T("agentPanel.statusRunning")
		}
		children = append(children, core.View{
			TestID: "agent-turn-status-" + turn.ID,
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:        core.Pt(7),
						Height:       core.Pt(7),
						CornerRadius: 4,
						Background:   p.Agent.Fg,
						FlexShrink:   core.NoShrink,
					},
				},
				core.Text{
					Content: statusText,
					Style: core.Style{
						FontSize: 11.5,
						Color:    p.TextFaint,
					},
				},
			},
		})
	}

	if turn.Partial != nil {
		children = append(children, agentPartialSection(ed, turnIdx, turn, p)...)
	}
	if turn.Stuck != nil {
		children = append(children, agentStuckSection(ed, rev, turnIdx, turn, p)...)
	}
	if turn.Lost != nil {
		children = append(children, agentLostSection(ed, turnIdx, turn, p)...)
	}
	if turn.StoppedState != nil {
		children = append(children, agentStoppedSection(ed, turnIdx, turn, p)...)
	} else if turn.PendingReview != nil && (turn.Done || turn.Stopped) {
		children = append(children, agentTurnReviewCardView(p, ed, *turn.PendingReview, osKind))
	} else if turn.Stopped && (activePlan == nil || turn.Plan == nil || activePlan.ID != turn.Plan.PlanID) {
		children = append(children, core.Text{
			TestID:  fmt.Sprintf("agent-turn-stopped-%d", turnIdx),
			Content: ed.T("agentUI.stoppedUndoable"),
			Style: core.Style{
				FontSize: 12,
				Color:    p.TextFaint,
			},
		})
	}
	if turn.Mismatch != nil {
		children = append(children, agentMismatchSection(ed, turnIdx, turn, p)...)
	}

	if turn.ModelError != nil {
		children = append(children, agentModelErrorCard(ed, turnIdx, turn.ID, turn.ModelError, p))
	} else if turn.Error != "" && turn.Lost == nil {
		children = append(children, core.View{
			TestID: fmt.Sprintf("agent-turn-error-%d", turnIdx),
			Style: core.Style{
				CornerRadius: 12,
				Background:   p.Removed.Fill,
				BorderWidth:  1,
				BorderColor:  p.Removed.Edge,
				Padding:      core.All(12),
				Gap:          8,
			},
			Children: []core.Node{
				core.Text{
					Content: turn.Error,
					Style: core.Style{
						FontSize: 12.5,
						Color:    p.Removed.Fg,
					},
				},
				core.View{
					Style: core.Style{
						Direction: core.Row,
						Gap:       8,
					},
					Children: []core.Node{
						core.View{
							Role:  core.RoleButton,
							Label: ed.T("agentUI.troubleshoot"),
							Style: core.Style{
								Height:         core.Pt(28),
								Padding:        core.Symmetric(0, 10),
								CornerRadius:   8,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     p.Raised,
								BorderWidth:    1,
								BorderColor:    p.LineRaised,
								FocusVisible:   p.FocusRing(2),
							},
							OnPress: func(core.PressEvent) {
								ed.TroubleshootAgentConnection()
							},
							Children: []core.Node{
								core.Text{
									Content: ed.T("agentUI.troubleshoot"),
									Style: core.Style{
										FontSize: 12,
										Color:    p.TextSecondary,
									},
								},
							},
						},
					},
				},
			},
		})
	}

	if turn.Automation && turn.ReviewState == AgentReviewReady {
		tid := turn.ID
		cpID := turn.CheckpointID
		reviewBtns := []core.Node{
			settingsSpecButton(p, fmt.Sprintf("agent-turn-keep-%d", turnIdx), ed.T("agent.automationKeep"), ed.T("agent.automationKeep"), true, nil, func() {
				ed.report(ed.KeepAgentTurnReview(tid))
			}),
			settingsSpecButton(p, fmt.Sprintf("agent-turn-dismiss-%d", turnIdx), ed.T("agent.automationDismiss"), ed.T("agent.automationDismiss"), false, nil, func() {
				ed.report(ed.DismissAgentTurnReview(tid))
			}),
		}
		if cpID != "" {
			reviewBtns = append(reviewBtns, settingsSpecButton(p, fmt.Sprintf("agent-turn-restore-%d", turnIdx), ed.T("agent.automationRestoreCheckpoint"), ed.T("agent.automationRestoreCheckpoint"), false, nil, func() {
				ed.report(ed.RestoreAutomationCheckpoint(cpID))
			}))
		}
		children = append(children, core.View{
			TestID: fmt.Sprintf("agent-turn-review-actions-%d", turnIdx),
			Style: core.Style{
				Direction: core.Row,
				Wrap:      core.Wrap,
				Gap:       8,
			},
			Children: reviewBtns,
		})
	}

	return core.View{
		TestID: fmt.Sprintf("agent-turn-%d", turnIdx),
		Style: core.Style{
			Gap: 8,
		},
		Children: children,
	}
}

func agentTurnContextChips(ed *Editor, t AgentTurn, p theme.Palette) []core.Node {
	var chips []core.Node
	if chip := agentSelectionChip(p, "agent-turn-selection-"+t.ID, t.Context.SelectionIDs, t.Context.SelectionNames); chip != nil {
		chips = append(chips, chip)
	}
	sceneChip := t.Context.ScenePath
	if sceneChip == "" {
		sceneChip = t.Context.SceneName
	}
	if sceneChip != "" {
		chips = append(chips, agentContextChip(p, "agent-turn-scene-"+t.ID, p.Accent.Fg, sceneChip))
	}
	if len(t.Context.ViewportPNG) > 0 {
		imgLabel := ed.T("agentPanel.viewportImage")
		if t.Context.ViewportWidth > 0 && t.Context.ViewportHeight > 0 {
			imgLabel = fmt.Sprintf("%s · %d×%d", imgLabel, t.Context.ViewportWidth, t.Context.ViewportHeight)
		}
		chips = append(chips, agentContextChip(p, "agent-turn-image-"+t.ID, p.TextMuted, imgLabel))
	}
	if t.SkipPlan {
		chips = append(chips, core.View{
			TestID: "agent-turn-skip-plan-" + t.ID,
			Style: core.Style{
				Height:         core.Pt(20),
				Padding:        core.Symmetric(0, 6),
				CornerRadius:   6,
				Background:     p.Agent.Fill,
				BorderWidth:    1,
				BorderColor:    p.Agent.Edge,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.Text{
					Content:  ed.T("agentPanel.skipPlanBadge"),
					MaxLines: 1,
					Style: core.Style{
						FontSize:   10.5,
						FontWeight: core.FontWeightMedium,
						Color:      p.Agent.Fg,
					},
				},
			},
		})
	}
	return chips
}

func agentSelectionChip(p theme.Palette, testID string, ids, names []string) core.Node {
	if len(ids) == 0 {
		return nil
	}
	label := strings.Join(names, ", ")
	if label == "" {
		label = strings.Join(ids, ", ")
	}
	if len(ids) > 1 {
		label = fmt.Sprintf("%d · %s", len(ids), label)
	}
	return agentContextChip(p, testID, p.Added.Fg, label)
}

func agentContextChip(p theme.Palette, testID string, dotColor core.Color, label string) core.Node {
	return core.View{
		TestID: testID,
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          5,
			Height:       core.Pt(20),
			Padding:      core.Symmetric(0, 6),
			CornerRadius: 6,
			Background:   p.Inset,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:        core.Pt(6),
					Height:       core.Pt(6),
					CornerRadius: 2,
					Background:   dotColor,
					FlexShrink:   core.NoShrink,
				},
			},
			core.Text{
				Content:  label,
				MaxLines: 1,
				Style: core.Style{
					FontSize: 11,
					Color:    p.TextMuted,
				},
			},
		},
	}
}

func automationReviewBadgeStyle(ed *Editor, state AgentReviewState, p theme.Palette) (label string, fg, bg, edge core.Color) {
	switch state {
	case AgentReviewRunning:
		return ed.T("agent.automationState.running"), p.Agent.Fg, p.Agent.Fill, p.Agent.Edge
	case AgentReviewNeedsYou:
		return ed.T("agent.automationState.needsYou"), p.Warning.Fg, p.Warning.Fill, p.Warning.Edge
	case AgentReviewReady:
		return ed.T("agent.automationState.ready"), p.Accent.Fg, p.Accent.Fill, p.Accent.Edge
	case AgentReviewKept:
		return ed.T("agent.automationState.kept"), p.Added.Fg, p.Added.Fill, p.Added.Edge
	case AgentReviewDismissed:
		return ed.T("agent.automationState.dismissed"), p.TextFaint, p.Raised, p.LineRaised
	case AgentReviewFailed:
		return ed.T("agent.automationState.failed"), p.Removed.Fg, p.Removed.Fill, p.Removed.Edge
	default:
		return ed.T("agent.automationState.ready"), p.Accent.Fg, p.Accent.Fill, p.Accent.Edge
	}
}

func agentModelErrorCard(ed *Editor, turnIdx int, turnID string, me *AgentModelErrorState, p theme.Palette) core.Node {
	actions := []core.Node{
		ui.Button{
			TestID:  fmt.Sprintf("agent-turn-retry-%d", turnIdx),
			Text:    ed.T("agentUI.retryNow"),
			Label:   ed.T("agentUI.retryNow"),
			Variant: ui.ButtonGhost,
			Size:    ui.SizeSmall,
			Color:   func() core.Color { return p.Raised },
			TextStyle: core.Style{
				FontSize:   12,
				FontWeight: 500,
				Color:      p.TextSecondary,
			},
			Style: core.Style{
				Height:       core.Pt(30),
				Padding:      core.Symmetric(0, 12),
				CornerRadius: 8,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
				FocusVisible: p.FocusRing(2),
			},
			OnPress: func() {
				ed.report(ed.RetryAgentTurn(turnID))
			},
		},
	}
	if me.AlternativeAgent != "" && me.AlternativeRoute != "" && me.AlternativeRoute != AgentRouteNone {
		switchLabel := ed.T("agentUI.useAgent", l10n.Param("agent", me.AlternativeAgent))
		actions = append(actions, ui.Button{
			TestID:  fmt.Sprintf("agent-turn-switch-%d", turnIdx),
			Text:    switchLabel,
			Label:   switchLabel,
			Variant: ui.ButtonGhost,
			Size:    ui.SizeSmall,
			Color:   func() core.Color { return p.Removed.Fill },
			TextStyle: core.Style{
				FontSize:   12,
				FontWeight: 500,
				Color:      p.TextMuted,
			},
			Style: core.Style{
				Height:       core.Pt(30),
				Padding:      core.Symmetric(0, 12),
				CornerRadius: 8,
				FocusVisible: p.FocusRing(2),
			},
			OnPress: func() {
				ed.report(ed.SwitchAgentTurnToAlternative(turnID))
			},
		})
	}
	return core.View{
		TestID: fmt.Sprintf("agent-turn-model-error-%d", turnIdx),
		Role:   core.RoleAlert,
		Label:  me.Headline,
		Style: core.Style{
			CornerRadius: 12,
			Background:   p.Removed.Fill,
			BorderWidth:  1,
			BorderColor:  p.Removed.Edge,
			Padding:      core.All(12),
			Gap:          8,
		},
		Children: []core.Node{
			core.Text{
				TestID:  fmt.Sprintf("agent-turn-model-error-title-%d", turnIdx),
				Content: me.Headline,
				Style: core.Style{
					FontSize:   12.5,
					FontWeight: 600,
					Color:      p.Removed.Fg,
				},
			},
			core.Text{
				TestID:  fmt.Sprintf("agent-turn-model-error-body-%d", turnIdx),
				Content: me.Body(),
				Style: core.Style{
					FontSize: 12.5,
					Color:    p.TextSecondary,
				},
			},
			core.View{
				Style: core.Style{
					Direction: core.Row,
					Wrap:      core.Wrap,
					Gap:       8,
				},
				Children: actions,
			},
		},
	}
}

func agentLimitReachedCard(ed *Editor, p theme.Palette) core.Node {
	u := ed.AgentUsage()
	limit := ed.WeeklyRequestLimit()
	return core.View{
		TestID: "agent-limit-card",
		Role:   core.RoleRegion,
		Label:  ed.T("agentUI.weeklyLimitReached"),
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
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.Gauge(),
						Style: core.Style{
							Width:      core.Pt(14),
							Height:     core.Pt(14),
							Color:      p.Removed.Fg,
							FlexShrink: core.NoShrink,
						},
					},
					core.Text{
						Content: ed.T("agentUI.limitReachedResets", l10n.Param("reset", ed.AgentUsageResetLabel())),
						Style: core.Style{
							FontSize:   13,
							FontWeight: 600,
							Color:      p.TextPrimary,
						},
					},
				},
			},
			core.Text{
				Content: func() string {
					if ed.AgentSpendCapReached() {
						return ed.T("agentUI.spendCapBody",
							l10n.Param("used", formatUSD(u.EstimatedCostUSD)),
							l10n.Param("limit", formatUSD(ed.WeeklySpendLimitUSD())),
						)
					}
					return ed.T("agentUI.weeklyLimitBody", l10n.Param("used", u.WeeklyRequests), l10n.Param("limit", limit))
				}(),
				Style: core.Style{
					FontSize: 12.5,
					Color:    p.TextSecondary,
				},
			},
			core.View{
				Style: core.Style{
					Direction: core.Row,
					Gap:       8,
				},
				Children: []core.Node{
					settingsSpecButton(p, "agent-limit-open-usage", ed.T("settings.page.usage"), ed.T("agentUI.openUsageSettings"), false, nil, func() {
						ed.OpenSettingsPage(SettingsPageUsage)
					}),
				},
			},
		},
	}
}

func agentQueuedRequestsView(ed *Editor, queued []AgentQueuedRequest, limitReached bool, p theme.Palette) core.Node {
	rows := make([]core.Node, 0, len(queued)+2)
	rows = append(rows, core.Text{
		TestID:  "agent-queued-heading",
		Content: ed.T("agentUI.queuedHeading", l10n.Param("count", len(queued))),
		Style: core.Style{
			FontSize:      11,
			FontWeight:    600,
			LetterSpacing: 0.7,
			Color:         p.TextFaint,
		},
	})
	for i, q := range queued {
		item := q
		idx := i
		detailKids := []core.Node{
			core.Text{
				TestID:  fmt.Sprintf("agent-queued-text-%d", idx),
				Content: item.Prompt,
				Style: core.Style{
					FontSize: 12.5,
					Color:    p.TextSecondary,
				},
			},
			core.Text{
				Content: func() string {
					if item.AutomationName != "" {
						return ed.T("agentUI.queuedAutomation",
							l10n.Param("name", item.AutomationName),
							l10n.Param("time", item.QueuedAt.Format("15:04")),
						)
					}
					return ed.T("agentUI.queuedAt", l10n.Param("time", item.QueuedAt.Format("15:04")))
				}(),
				Style: core.Style{
					FontSize: 11.5,
					Color:    p.TextFaint,
				},
			},
		}
		if chip := agentSelectionChip(p, "agent-queued-selection-"+item.ID, item.SelectionIDs, item.SelectionNames); chip != nil {
			detailKids = append(detailKids, core.View{
				Style:    core.Style{Direction: core.Row},
				Children: []core.Node{chip},
			})
		}
		rowChildren := []core.Node{
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					Gap:        2,
				},
				Children: detailKids,
			},
		}
		if !limitReached {
			rowChildren = append(rowChildren, settingsSpecButton(p, fmt.Sprintf("agent-queued-send-%d", idx), ed.T("composer.send"), ed.T("agentUI.sendQueuedLabel"), true, nil, func() {
				ed.report(ed.SendQueuedAgentRequest(item.ID))
			}))
		}
		rowChildren = append(rowChildren, ui.Button{
			TestID:  fmt.Sprintf("agent-queued-remove-%d", idx),
			Label:   ed.T("agentUI.removeFromQueue", l10n.Param("prompt", fmt.Sprintf("%q", item.Prompt))),
			Variant: ui.ButtonGhost,
			Size:    ui.SizeSmall,
			Color:   func() core.Color { return p.Raised },
			Style: core.Style{
				Width:        core.Pt(28),
				Height:       core.Pt(28),
				CornerRadius: 6,
				FocusVisible: p.FocusRing(2),
			},
			OnPress: func() {
				ed.RemoveQueuedAgentRequest(item.ID)
			},
			Icon: lucide.X,
		})
		rows = append(rows, core.View{
			TestID: fmt.Sprintf("agent-queued-item-%d", idx),
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          8,
				Padding:      core.Edges{Top: 8, Right: 8, Bottom: 8, Left: 12},
				CornerRadius: 12,
				Background:   p.Raised,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
			},
			Children: rowChildren,
		})
	}
	rows = append(rows, core.Text{
		Content: ed.T("agentUI.queuedLimitCaption"),
		Style: core.Style{
			FontSize: 12,
			Color:    p.TextFaint,
		},
	})
	return core.View{
		TestID: "agent-queued-section",
		Style: core.Style{
			Gap: 8,
		},
		Children: rows,
	}
}

func agentStepRow(turnIdx, stepIdx int, step AgentStep, p theme.Palette) core.Node {
	var badge core.Node
	textCol := p.TextMuted
	switch step.Status {
	case AgentStepDone:
		badge = core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				CornerRadius:   8,
				Background:     p.Added.Fill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.SVGView{
					SVG: lucide.Check(),
					Style: core.Style{
						Width:  core.Pt(10),
						Height: core.Pt(10),
						Color:  p.Added.Fg,
					},
				},
			},
		}
	case AgentStepRunning:
		textCol = p.TextPrimary
		badge = core.View{
			Style: core.Style{
				Width:        core.Pt(16),
				Height:       core.Pt(16),
				CornerRadius: 8,
				BorderWidth:  2,
				BorderColor:  p.Agent.Fg,
				FlexShrink:   core.NoShrink,
			},
		}
	case AgentStepWaiting:
		textCol = p.TextPrimary
		badge = core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				CornerRadius:   8,
				Background:     p.Warning.Fill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.SVGView{
					SVG: lucide.Pause(),
					Style: core.Style{
						Width:  core.Pt(10),
						Height: core.Pt(10),
						Color:  p.Warning.Fg,
					},
				},
			},
		}
	case AgentStepWarning:
		textCol = p.TextSecondary
		badge = core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				CornerRadius:   8,
				Background:     p.Warning.Fill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.Text{
					Content: "!",
					Style: core.Style{
						FontSize:   10,
						FontWeight: 700,
						Color:      p.Warning.Fg,
					},
				},
			},
		}
	case AgentStepInterrupted:
		textCol = p.TextMuted
		badge = core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				CornerRadius:   8,
				BorderWidth:    1.5,
				BorderColor:    p.TextFaint,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.SVGView{
					SVG: lucide.Pause(),
					Style: core.Style{
						Width:  core.Pt(9),
						Height: core.Pt(9),
						Color:  p.TextFaint,
					},
				},
			},
		}
	case AgentStepFailed:
		textCol = p.TextSecondary
		badge = core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				CornerRadius:   8,
				Background:     p.Removed.Fill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.SVGView{
					SVG: lucide.X(),
					Style: core.Style{
						Width:  core.Pt(10),
						Height: core.Pt(10),
						Color:  p.Removed.Fg,
					},
				},
			},
		}
	default:
		textCol = p.TextFaint
		badge = core.View{
			Style: core.Style{
				Width:        core.Pt(16),
				Height:       core.Pt(16),
				CornerRadius: 8,
				BorderWidth:  1.5,
				BorderColor:  p.LineRaised,
				FlexShrink:   core.NoShrink,
			},
		}
	}

	label := step.Title
	if label == "" {
		label = step.ToolName
	}
	if step.Detail != "" {
		label = label + " · " + step.Detail
	}
	return core.View{
		TestID: fmt.Sprintf("agent-step-%d-%d", turnIdx, stepIdx),
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        8,
		},
		Children: []core.Node{
			badge,
			core.Text{
				Content: label,
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					FontSize:   12.5,
					Color:      textCol,
				},
			},
		},
	}
}

func agentOpenRequestCard(ed *Editor, req *AgentOpenRequest, ref *core.Ref, p theme.Palette) core.Node {
	return core.View{
		TestID:    "agent-open-request",
		Ref:       ref,
		Role:      core.RoleDialog,
		Label:     req.Title,
		Focusable: func() bool { return true },
		Style: core.Style{
			CornerRadius: 12,
			Background:   p.Warning.Fill,
			BorderWidth:  1,
			BorderColor:  p.Warning.Edge,
			Padding:      core.All(12),
			Gap:          8,
			FocusVisible: p.FocusRing(2),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.SVGView{
						SVG: lucide.Clock(),
						Style: core.Style{
							Width:  core.Pt(14),
							Height: core.Pt(14),
							Color:  p.Warning.Fg,
						},
					},
					core.Text{
						Content: req.Title,
						Style: core.Style{
							FontSize:   13,
							FontWeight: 600,
							Color:      p.Warning.Fg,
						},
					},
				},
			},
			core.Text{
				Content: req.Body,
				Style: core.Style{
					FontSize: 12.5,
					Color:    p.TextSecondary,
				},
			},
		},
	}
}

func agentRewindPopoverView(ed *Editor, rev *core.Signal[uint64], turnID string, p theme.Palette) core.Node {
	preview, ok := ed.AgentRewindPreview(turnID)
	if !ok {
		return core.View{}
	}
	shadowAlpha := float32(0.5)
	if !p.Dark {
		shadowAlpha = 0.16
	}
	optionRow := func(testID string, mode AgentRewindMode, label, detail string) core.Node {
		return core.View{
			TestID: testID,
			Role:   core.RoleRadio,
			Label:  label,
			Checked: func() bool {
				_ = rev.Get()
				return ed.AgentRewindMode() == mode
			},
			Focusable: func() bool { return true },
			StyleFunc: func() core.Style {
				_ = rev.Get()
				selected := ed.AgentRewindMode() == mode
				st := core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Symmetric(6, 8),
					CornerRadius: 8,
					BorderWidth:  1.5,
					BorderColor:  core.Transparent,
					FocusVisible: p.FocusRing(2),
				}
				if selected {
					st.Background = p.Accent.Fill
					st.BorderColor = p.Accent.Edge
				} else {
					st.Hover = &core.Style{Background: p.Inset}
				}
				return st
			},
			OnPress: func(core.PressEvent) {
				ed.SetAgentRewindMode(mode)
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						_ = rev.Get()
						if ed.AgentRewindMode() == mode {
							return core.Style{
								Width:        core.Pt(14),
								Height:       core.Pt(14),
								CornerRadius: 7,
								BorderWidth:  4,
								BorderColor:  p.Accent.Fg,
								Background:   p.Raised,
								FlexShrink:   core.NoShrink,
							}
						}
						return core.Style{
							Width:        core.Pt(14),
							Height:       core.Pt(14),
							CornerRadius: 7,
							BorderWidth:  1.5,
							BorderColor:  p.TextFaint,
							FlexShrink:   core.NoShrink,
						}
					},
				},
				core.View{
					Style: core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						Gap:        2,
					},
					Children: []core.Node{
						core.Text{
							Content: label,
							Style: core.Style{
								FontSize: 12.5,
								Color:    p.TextPrimary,
							},
						},
						core.Text{
							TestID:  testID + "-detail",
							Content: detail,
							Style: core.Style{
								FontSize: 11.5,
								Color:    p.TextFaint,
							},
						},
					},
				},
			},
		}
	}

	return core.View{
		TestID: "agent-rewind-popover",
		Role:   core.RoleDialog,
		Label:  ed.T("agent.rewind.title"),
		Style: core.Style{
			AlignSelf:    core.AlignEnd,
			Width:        core.Pt(320),
			MaxWidth:     core.Pct(100),
			CornerRadius: 12,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.All(10),
			Gap:          8,
			Shadows: []core.BoxShadow{
				ui.Shadow(0, 16, 40, 0, ui.Black(shadowAlpha)),
			},
		},
		Children: []core.Node{
			core.Text{
				TestID:  "agent-rewind-title",
				Content: ed.T("agent.rewind.title"),
				Style: core.Style{
					FontSize:   12.5,
					FontWeight: 600,
					Color:      p.TextPrimary,
				},
			},
			core.View{
				TestID: "agent-rewind-options",
				Role:   core.RoleRadioGroup,
				Label:  ed.T("agent.rewind.title"),
				Style:  core.Style{Gap: 4},
				Children: []core.Node{
					optionRow("agent-rewind-opt-both", AgentRewindBoth, ed.T("agent.rewind.both"), ed.formatRewindBothDetail(preview)),
					optionRow("agent-rewind-opt-files", AgentRewindFilesOnly, ed.T("agent.rewind.filesOnly"), ed.T("agent.rewind.filesOnlyDetail")),
					optionRow("agent-rewind-opt-conv", AgentRewindConversationOnly, ed.T("agent.rewind.convOnly"), ed.T("agent.rewind.convOnlyDetail")),
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					Gap:            8,
					JustifyContent: core.JustifyEnd,
				},
				Children: []core.Node{
					core.View{
						TestID: "agent-rewind-cancel",
						Role:   core.RoleButton,
						Label:  ed.T("agent.rewind.cancel"),
						Style: core.Style{
							Height:         core.Pt(30),
							Padding:        core.Symmetric(0, 12),
							CornerRadius:   8,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     p.LineRaised,
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.CloseAgentRewindPopover()
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("agent.rewind.cancel"),
								Style: core.Style{
									FontSize: 12.5,
									Color:    p.TextPrimary,
								},
							},
						},
					},
					core.View{
						TestID: "agent-rewind-confirm",
						Role:   core.RoleButton,
						Label:  ed.T("agent.rewind.action"),
						Style: core.Style{
							Height:         core.Pt(30),
							Padding:        core.Symmetric(0, 12),
							CornerRadius:   8,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     p.Accent.Fg,
							FocusVisible:   p.FocusRing(2),
						},
						OnPress: func(core.PressEvent) {
							ed.report(ed.ConfirmAgentRewind())
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("agent.rewind.action"),
								Style: core.Style{
									FontSize:   12.5,
									FontWeight: 600,
									Color:      p.Accent.OnFill,
								},
							},
						},
					},
				},
			},
		},
	}
}

func agentRewindBannerView(ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	shadowAlpha := float32(0.45)
	if !p.Dark {
		shadowAlpha = 0.14
	}
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			_, ok := ed.AgentRewindBanner()
			return ok
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Padding:    core.Edges{Left: 12, Right: 12, Top: 8},
					Background: p.Panel,
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.View{
						TestID:     "agent-rewind-banner",
						Role:       core.RoleStatus,
						LiveRegion: core.LiveRegionPolite,
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Edges{Top: 6, Right: 6, Bottom: 6, Left: 12},
							CornerRadius: 12,
							Background:   p.Raised,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
							Shadows: []core.BoxShadow{
								ui.Shadow(0, 12, 32, 0, ui.Black(shadowAlpha)),
							},
						},
						Children: []core.Node{
							core.SVGView{
								SVG: lucide.Undo2(),
								Style: core.Style{
									Width:      core.Pt(15),
									Height:     core.Pt(15),
									Color:      p.TextMuted,
									FlexShrink: core.NoShrink,
								},
							},
							core.Text{
								TestID: "agent-rewind-banner-text",
								ContentFunc: func() string {
									_ = rev.Get()
									st, ok := ed.AgentRewindBanner()
									if !ok {
										return ""
									}
									return ed.formatRewindBannerText(st)
								},
								Style: core.Style{
									FlexGrow:   1,
									FlexShrink: core.Shrink(1),
									MinWidth:   core.Pt(0),
									FontSize:   12,
									Color:      p.TextPrimary,
								},
							},
							core.View{
								TestID: "agent-rewind-redo",
								Role:   core.RoleButton,
								Label:  ed.T("agent.rewind.redo"),
								Disabled: func() bool {
									_ = rev.Get()
									return !ed.CanRedoAgentRewind()
								},
								Style: core.Style{
									Height:         core.Pt(30),
									Padding:        core.Symmetric(0, 12),
									CornerRadius:   8,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Background:     p.LineRaised,
									FlexShrink:     core.NoShrink,
									FocusVisible:   p.FocusRing(2),
								},
								OnPress: func(core.PressEvent) {
									ed.report(ed.RedoAgentRewind())
								},
								Children: []core.Node{
									core.Text{
										Content: ed.T("agent.rewind.redo"),
										Style: core.Style{
											FontSize:   12.5,
											FontWeight: 500,
											Color:      p.TextPrimary,
										},
									},
								},
							},
						},
					},
				},
			}
		},
	}
}

// ConnectAgentDialogView renders the "Connect an agent" modal dialog matching docs/design/editor/Connect.dc.html
// using exclusively Spec.dc.html tokens: three choices, the one-time `go tool game mcp install` command with Copy,
// a live waiting state that turns to connected when the first MCP client attaches, four starting permission checkboxes,
// Later, Done, and targeted step troubleshooting when reopened from Disconnected.
func ConnectAgentDialogView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	type railThemeKey struct {
		dark bool
		lang string
	}
	darkMemo := core.NewMemo(cx, func() railThemeKey {
		_ = rev.Get()
		return railThemeKey{
			dark: ed.Palette(cx).Dark,
			lang: ed.ResolvedLanguage(),
		}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := theme.PaletteFor(darkMemo.Get().dark)
		choiceCard := func(testID string, mode AgentMode, name, desc, badge string) core.Node {
			return core.View{
				TestID: testID,
				Role:   core.RoleRadio,
				Label:  name,
				StyleFunc: func() core.Style {
					_ = rev.Get()
					selected := ed.ConnectDialogChoice() == mode
					bg := p.Raised
					borderCol := p.LineRaised
					borderW := core.Points(1)
					if selected {
						bg = p.Accent.Fill
						borderCol = p.Accent.Fg
						borderW = 1.5
					}
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          14,
						Padding:      core.Symmetric(14, 16),
						CornerRadius: 12,
						Background:   bg,
						BorderWidth:  borderW,
						BorderColor:  borderCol,
						FocusVisible: p.FocusRing(2),
					}
				},
				OnPress: func(core.PressEvent) {
					ed.SetConnectChoice(mode)
				},
				Children: []core.Node{
					// Radio dot indicator
					core.View{
						StyleFunc: func() core.Style {
							_ = rev.Get()
							selected := ed.ConnectDialogChoice() == mode
							if selected {
								dotBg := p.TextPrimary
								if !p.Dark {
									dotBg = p.Panel
								}
								return core.Style{
									Width:        core.Pt(16),
									Height:       core.Pt(16),
									CornerRadius: 8,
									BorderWidth:  5,
									BorderColor:  p.Accent.Fg,
									Background:   dotBg,
									FlexShrink:   core.NoShrink,
								}
							}
							return core.Style{
								Width:        core.Pt(16),
								Height:       core.Pt(16),
								CornerRadius: 8,
								BorderWidth:  1.5,
								BorderColor:  p.TextFaint,
								FlexShrink:   core.NoShrink,
							}
						},
					},
					core.View{
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Gap:        3,
						},
						Children: []core.Node{
							core.Text{
								Content: name,
								Style: core.Style{
									FontSize:   13,
									FontWeight: 500,
									Color:      p.TextPrimary,
								},
							},
							core.Text{
								Content: desc,
								Style: core.Style{
									FontSize: 12,
									Color:    p.TextFaint,
								},
							},
						},
					},
					core.Show{
						When: func() bool { return badge != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Height:         core.Pt(22),
									Padding:        core.Symmetric(0, 8),
									CornerRadius:   11,
									Background:     p.Added.Fill,
									BorderWidth:    1,
									BorderColor:    p.Added.Edge,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									core.Text{
										Content: badge,
										Style: core.Style{
											FontSize:   11,
											FontWeight: 500,
											Color:      p.Added.Fg,
										},
									},
								},
							}
						},
					},
				},
			}
		}

		permCheckbox := func(testID, label string, get func(AgentPermissions) bool, set func(*AgentPermissions, bool)) core.Node {
			return core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(0),
					AlignItems: core.AlignStart,
				},
				Children: []core.Node{
					ui.Checkbox{
						TestID: testID,
						Text:   label,
						Checked: func() bool {
							_ = rev.Get()
							return get(ed.ConnectDialogPermissions())
						},
						OnChange: func(checked bool) {
							perms := ed.ConnectDialogPermissions()
							set(&perms, checked)
							ed.SetConnectPermissions(perms)
						},
					},
				},
			}
		}

		body := core.View{
			TestID: "connect-dialog-body",
			Style: core.Style{
				Padding:    core.All(28),
				Gap:        20,
				Background: p.Panel,
			},
			Children: []core.Node{
				// Title and intro
				core.View{
					Style: core.Style{Gap: 6},
					Children: []core.Node{
						core.Text{
							TestID:  "connect-dialog-title",
							Content: ed.T("agentUI.connectAnAgent"),
							Style: core.Style{
								FontSize:   20,
								FontWeight: 600,
								Color:      p.TextPrimary,
							},
						},
						core.Text{
							Content: ed.T("agentUI.connectIntro"),
							Style: core.Style{
								FontSize: 13,
								Color:    p.TextFaint,
							},
						},
					},
				},
				// Troubleshoot banner when reopened from Disconnected at a failed step
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return ed.ConnectDialogTroubleshooting()
					},
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "connect-troubleshoot-banner",
							Style: core.Style{
								CornerRadius: 12,
								Background:   p.Warning.Fill,
								BorderWidth:  1,
								BorderColor:  p.Warning.Edge,
								Padding:      core.Symmetric(10, 14),
								Gap:          4,
							},
							Children: []core.Node{
								core.Text{
									TestID: "connect-troubleshoot-step",
									ContentFunc: func() string {
										_ = rev.Get()
										switch ed.ConnectDialogStep() {
										case ConnectStepInstall:
											return ed.T("agentUI.troubleshootInstall")
										case ConnectStepAPIKey:
											return ed.T("agentUI.troubleshootAPIKey")
										default:
											return ed.T("agentUI.troubleshootWaiting")
										}
									},
									Style: core.Style{
										FontSize:   12,
										FontWeight: 600,
										Color:      p.Warning.Fg,
									},
								},
								core.Text{
									ContentFunc: func() string {
										_ = rev.Get()
										if cause := ed.AgentFailedCause(); cause != "" {
											return cause
										}
										if ed.ConnectDialogStep() == ConnectStepAPIKey {
											return ed.T("agentUI.troubleshootAPIKeyBody")
										}
										return ed.T("agentUI.troubleshootMCPBody")
									},
									Style: core.Style{
										FontSize: 12,
										Color:    p.TextSecondary,
									},
								},
							},
						}
					},
				},
				// Three choices (radio group)
				core.View{
					TestID: "connect-choices",
					Role:   core.RoleRadioGroup,
					Label:  ed.T("agentUI.connectChoicesLabel"),
					Style:  core.Style{Gap: 8},
					Children: []core.Node{
						choiceCard("connect-choice-local", AgentModeLocal, ed.T("agentUI.choiceLocalTitle"), ed.T("agentUI.choiceLocalDesc"), ed.T("agentUI.recommended")),
						choiceCard("connect-choice-key", AgentModeAPIKey, ed.T("agentUI.choiceKeyTitle"), ed.T("agentUI.choiceKeyDesc"), ""),
						choiceCard("connect-choice-none", AgentModeNone, ed.T("agentUI.choiceNoneTitle"), ed.T("agentUI.choiceNoneDesc"), ""),
					},
				},
				// Local MCP detail card
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return ed.ConnectDialogChoice() == AgentModeLocal
					},
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "connect-local-panel",
							StyleFunc: func() core.Style {
								_ = rev.Get()
								borderCol := p.LineRaised
								if ed.ConnectDialogTroubleshooting() && (ed.ConnectDialogStep() == ConnectStepInstall || ed.ConnectDialogStep() == ConnectStepWaiting) {
									borderCol = p.Accent.Fg
								}
								return core.Style{
									CornerRadius: 12,
									Background:   p.Bg,
									BorderWidth:  1,
									BorderColor:  borderCol,
									Padding:      core.All(14),
									Gap:          10,
								}
							},
							Children: []core.Node{
								core.Dynamic(func(cx *core.Scope) core.Node {
									_ = rev.Get()
									opts := ed.DetectedLocalAgents()
									var chips []core.Node
									for _, opt := range opts {
										if opt.Kind == "apikey" || !opt.Detected {
											continue
										}
										chips = append(chips, core.View{
											TestID: "connect-detected-" + opt.Kind,
											Style: core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          5,
												Height:       core.Pt(22),
												Padding:      core.Symmetric(0, 8),
												CornerRadius: 11,
												Background:   p.Added.Fill,
												BorderWidth:  1,
												BorderColor:  p.Added.Edge,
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
													Content: opt.Name,
													Style: core.Style{
														FontSize:   11,
														FontWeight: 500,
														Color:      p.Added.Fg,
													},
												},
											},
										})
									}
									rowChildren := []core.Node{
										core.Text{
											Content: ed.T("agentUI.foundOnComputer"),
											Style: core.Style{
												FontSize: 11.5,
												Color:    p.TextFaint,
											},
										},
									}
									if len(chips) > 0 {
										rowChildren = append(rowChildren, chips...)
									} else {
										rowChildren = append(rowChildren, core.Text{
											TestID:  "connect-detected-none",
											Content: ed.T("agentUI.noneDetected"),
											Style: core.Style{
												FontSize: 11.5,
												Color:    p.TextMuted,
											},
										})
									}
									rowChildren = append(rowChildren,
										core.View{Style: core.Style{FlexGrow: 1}},
										specPanelButton(p, specPanelButtonSpec{
											TestID:  "connect-local-refresh",
											Label:   ed.T("agentUI.redetectLocal"),
											Tooltip: ed.T("agentUI.redetectLocal"),
											Icon:    lucide.RefreshCw,
											Variant: specBtnGhost,
											Compact: true,
											OnPress: func() {
												ed.RefreshDetectedLocalAgents()
											},
										}),
									)
									return core.View{
										TestID: "connect-local-detected",
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Wrap:       core.Wrap,
											Gap:        6,
										},
										Children: rowChildren,
									}
								}),
								core.Text{
									Content: ed.T("agentUI.installHint"),
									Style: core.Style{
										FontSize: 12.5,
										Color:    p.TextMuted,
									},
								},
								core.View{
									TestID: "connect-install-box",
									StyleFunc: func() core.Style {
										_ = rev.Get()
										borderCol := p.LineRaised
										if ed.ConnectDialogTroubleshooting() && ed.ConnectDialogStep() == ConnectStepInstall {
											borderCol = p.Warning.Fg
										}
										return core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Height:       core.Pt(36),
											Padding:      core.Symmetric(0, 12),
											Gap:          10,
											CornerRadius: 8,
											Background:   p.Raised,
											BorderWidth:  1,
											BorderColor:  borderCol,
										}
									},
									Children: []core.Node{
										core.Text{
											TestID:  "connect-install-command",
											Content: AgentInstallCommand,
											Style: core.Style{
												FlexGrow:   1,
												FontFamily: core.FontMonospace,
												FontSize:   12,
												Color:      p.TextSecondary,
											},
										},
										core.View{
											TestID: "connect-copy-command",
											Role:   core.RoleButton,
											Label:  ed.T("agentUI.copyInstallCmd"),
											Style: core.Style{
												Height:         core.Pt(24),
												Padding:        core.Symmetric(0, 10),
												CornerRadius:   6,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Background:     p.LineRaised,
												FocusVisible:   p.FocusRing(2),
											},
											OnPress: func(core.PressEvent) {
												ed.CopyConnectInstallCommand()
											},
											Children: []core.Node{
												core.Text{
													ContentFunc: func() string {
														_ = rev.Get()
														if ed.ConnectDialogCopied() {
															return ed.T("agentUI.copied")
														}
														return ed.T("agentUI.copy")
													},
													Style: core.Style{
														FontSize: 12,
														Color:    p.TextSecondary,
													},
												},
											},
										},

										core.View{
											TestID: "connect-copy-setup-prompt",
											Role:   core.RoleButton,
											Label:  ed.T("agentUI.copySetupPrompt"),
											Style: core.Style{
												Height:         core.Pt(24),
												Padding:        core.Symmetric(0, 10),
												CornerRadius:   6,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Background:     p.LineRaised,
												FocusVisible:   p.FocusRing(2),
											},
											OnPress: func(core.PressEvent) {
												ed.CopyConnectSetupPrompt()
											},
											Children: []core.Node{
												core.Text{
													Content: ed.T("agentUI.copySetupPrompt"),
													Style: core.Style{
														FontSize: 12,
														Color:    p.TextSecondary,
													},
												},
											},
										},
									},
								},
								core.View{
									TestID:     "connect-waiting-status",
									Role:       core.RoleStatus,
									LiveRegion: core.LiveRegionPolite,
									StyleFunc: func() core.Style {
										_ = rev.Get()
										var bg, border core.Color
										var bw core.Points
										var pad core.Edges
										if ed.ConnectDialogTroubleshooting() && ed.ConnectDialogStep() == ConnectStepWaiting && len(ed.AgentClients()) == 0 {
											bg = p.Warning.Fill
											border = p.Warning.Edge
											bw = 1
											pad = core.Symmetric(6, 10)
										}
										return core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          8,
											CornerRadius: 8,
											Background:   bg,
											BorderWidth:  bw,
											BorderColor:  border,
											Padding:      pad,
										}
									},
									Children: []core.Node{
										core.View{
											TestID: "connect-waiting-dot",
											StyleFunc: func() core.Style {
												_ = rev.Get()
												col := p.Changed.Fg
												if len(ed.AgentClients()) > 0 {
													col = p.Added.Fg
												}
												return core.Style{
													Width:        core.Pt(7),
													Height:       core.Pt(7),
													CornerRadius: 4,
													Background:   col,
													FlexShrink:   core.NoShrink,
												}
											},
										},
										core.Text{
											TestID: "connect-waiting-text",
											ContentFunc: func() string {
												_ = rev.Get()
												if clients := ed.AgentClients(); len(clients) > 0 {
													return ed.T("agentUI.connectedClient", l10n.Param("client", clients[0].HoverLabel()))
												}
												return ed.T("agentUI.waitingForConnect")
											},
											StyleFunc: func() core.Style {
												_ = rev.Get()
												col := p.TextFaint
												if len(ed.AgentClients()) > 0 {
													col = p.Added.Fg
												}
												return core.Style{
													FontSize: 12.5,
													Color:    col,
												}
											},
										},
									},
								},
							},
						}
					},
				},
				// Built-in API key detail card
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return ed.ConnectDialogChoice() == AgentModeAPIKey
					},
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "connect-key-panel",
							Style: core.Style{
								CornerRadius: 12,
								Background:   p.Bg,
								BorderWidth:  1,
								BorderColor:  p.LineRaised,
								Padding:      core.All(14),
								Gap:          10,
							},
							Children: []core.Node{
								core.Text{
									Content: ed.T("agentUI.apiKey"),
									Style: core.Style{
										FontSize: 12.5,
										Color:    p.TextMuted,
									},
								},
								ui.Input{
									TestID:      "connect-api-key-input",
									Label:       ed.T("agentUI.apiKey"),
									Placeholder: ed.T("agentUI.pasteKey"),
									Masked:      true,
									Value: func() string {
										_ = rev.Get()
										return ed.ConnectDialogAPIKey()
									},
									OnChange: func(text string) {
										ed.SetConnectAPIKey(text)
									},
									Style: core.Style{
										Height:           core.Pt(36),
										CornerRadius:     8,
										Background:       p.Raised,
										BorderWidth:      1,
										BorderColor:      p.LineRaised,
										Padding:          core.Symmetric(0, 12),
										FontSize:         12.5,
										Color:            p.TextSecondary,
										PlaceholderColor: p.TextFaint,
										FocusVisible:     p.FocusRing(2),
									},
								},
								core.Text{
									Content: ed.T("agentUI.keychainHint"),
									Style: core.Style{
										FontSize: 12,
										Color:    p.TextFaint,
									},
								},
								core.Show{
									When: func() bool {
										_ = rev.Get()
										return ed.HasActiveBuiltInAPIKey()
									},
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											TestID: "connect-key-saved-status",
											Style: core.Style{
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        8,
											},
											Children: []core.Node{
												core.View{
													Style: core.Style{
														Width:        core.Pt(7),
														Height:       core.Pt(7),
														CornerRadius: 4,
														Background:   p.Added.Fg,
													},
												},
												core.Text{
													Content: ed.T("agentUI.keyStoredHint"),
													Style: core.Style{
														FontSize: 12,
														Color:    p.Added.Fg,
													},
												},
											},
										}
									},
								},
							},
						}
					},
				},
				// Four starting permission checkboxes
				core.View{
					TestID: "connect-permissions",
					Style:  core.Style{Gap: 8},
					Children: []core.Node{
						core.Text{
							Content: ed.T("agentUI.mayWithoutAsking"),
							Style: core.Style{
								FontSize:      11,
								FontWeight:    600,
								LetterSpacing: 0.7,
								Color:         p.TextFaint,
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 12},
							Children: []core.Node{
								permCheckbox("connect-perm-scenes", ed.T("agentUI.permEditScenes"),
									func(p AgentPermissions) bool { return p.EditScenesAndData },
									func(p *AgentPermissions, v bool) { p.EditScenesAndData = v }),
								permCheckbox("connect-perm-check", ed.T("agentUI.permRunCheck"),
									func(p AgentPermissions) bool { return p.RunGameCheck },
									func(p *AgentPermissions, v bool) { p.RunGameCheck = v }),
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 12},
							Children: []core.Node{
								permCheckbox("connect-perm-playtest", ed.T("agentUI.permRunPlaytests"),
									func(p AgentPermissions) bool { return p.RunHeadlessPlaytests },
									func(p *AgentPermissions, v bool) { p.RunHeadlessPlaytests = v }),
								permCheckbox("connect-perm-go", ed.T("agentUI.permEditGo"),
									func(p AgentPermissions) bool { return p.EditGoCode },
									func(p *AgentPermissions, v bool) { p.EditGoCode = v }),
							},
						},
					},
				},
				// Footer
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        10,
					},
					Children: []core.Node{
						core.Text{
							Content: ed.T("agentUI.permFooterHint"),
							Style: core.Style{
								FontSize: 12,
								Color:    p.TextFaint,
							},
						},
						core.View{Style: core.Style{FlexGrow: 1}},
						core.View{
							TestID: "connect-later",
							Role:   core.RoleButton,
							Label:  ed.T("agent.notify.actionLater"),
							Style: core.Style{
								Height:         core.Pt(36),
								Padding:        core.Symmetric(0, 16),
								CornerRadius:   8,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								FocusVisible:   p.FocusRing(2),
							},
							OnPress: func(core.PressEvent) {
								ed.CloseConnectDialog()
							},
							Children: []core.Node{
								core.Text{
									Content: ed.T("agent.notify.actionLater"),
									Style: core.Style{
										FontSize: 13,
										Color:    p.TextMuted,
									},
								},
							},
						},
						core.View{
							TestID: "connect-done",
							Role:   core.RoleButton,
							Label:  ed.T("settings.done"),
							Style: core.Style{
								Height:         core.Pt(36),
								Padding:        core.Symmetric(0, 18),
								CornerRadius:   8,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Background:     p.TextPrimary,
								FocusVisible:   p.FocusRing(2),
							},
							OnPress: func(core.PressEvent) {
								ed.CompleteConnectDialog()
							},
							Children: []core.Node{
								core.Text{
									Content: ed.T("settings.done"),
									Style: core.Style{
										FontSize:   13,
										FontWeight: 600,
										Color:      p.OnTextPrimary,
									},
								},
							},
						},
					},
				},
			},
		}

		return ui.Dialog{
			TestID: "connect-agent-dialog",
			Label:  ed.T("agentUI.connectAnAgent"),
			Bare:   true,
			Open: func() bool {
				_ = rev.Get()
				return ed.ConnectDialogOpen()
			},
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					ed.CloseConnectDialog()
				}
			},
			Style: core.Style{
				Width:        core.Pt(640),
				MaxWidth:     core.Pct(95),
				CornerRadius: 18,
				Background:   p.Panel,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
			},
			Children: []core.Node{body},
		}
	})
}
