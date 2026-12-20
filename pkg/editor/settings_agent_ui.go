package editor

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// settingsModelsPageView renders Settings › Models and connections matching docs/design/editor/Settings.dc.html
// using exclusively theme.Palette tokens and real accessible controls. All settings on this page are You only
// and stored per computer (API keys strictly in the OS keychain, never in any file).
func settingsModelsPageView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	initCfg := ed.BuiltInConnectionConfig()
	apiKeyEditorOpen := core.NewSignal(cx, false)
	apiKeyDraft := core.NewSignal(cx, "")
	apiKeyErr := core.NewSignal(cx, "")
	routeErr := core.NewSignal(cx, "")

	connFormat := core.NewSignal(cx, initCfg.Format)
	connEndpoint := core.NewSignal(cx, initCfg.Endpoint)
	connModel := core.NewSignal(cx, initCfg.Model)
	connFastModel := core.NewSignal(cx, initCfg.FastModel)
	connDirty := core.NewSignal(cx, false)
	connStatus := core.NewSignal(cx, "")
	connStatusOK := core.NewSignal(cx, false)
	connTesting := core.NewSignal(cx, false)
	discoveredModelsRaw := core.NewSignal(cx, "")

	var testMu sync.Mutex
	var testCancel context.CancelFunc
	var testSeq uint64
	cancelActiveTest := func() {
		testMu.Lock()
		if testCancel != nil {
			testCancel()
			testCancel = nil
		}
		testMu.Unlock()
	}
	cx.Cleanup(cancelActiveTest)

	// Clear any transient API key input when leaving the Models page or closing Settings,
	// and keep the connection form synced to editor.yaml when not locally edited.
	cx.Effect(func() {
		_ = rev.Get()
		if !ed.SettingsOpen() || ed.SettingsPage() != SettingsPageModels || ed.Playing() {
			cancelActiveTest()
			if apiKeyDraft.Get() != "" {
				apiKeyDraft.Set("")
			}
			if apiKeyEditorOpen.Get() {
				apiKeyEditorOpen.Set(false)
			}
			if apiKeyErr.Get() != "" {
				apiKeyErr.Set("")
			}
			if connDirty.Get() {
				connDirty.Set(false)
			}
			return
		}
		if !connDirty.Get() {
			cfg := ed.BuiltInConnectionConfig()
			if connFormat.Get() != cfg.Format {
				connFormat.Set(cfg.Format)
			}
			if connEndpoint.Get() != cfg.Endpoint {
				connEndpoint.Set(cfg.Endpoint)
			}
			if connModel.Get() != cfg.Model {
				connModel.Set(cfg.Model)
			}
			if connFastModel.Get() != cfg.FastModel {
				connFastModel.Set(cfg.FastModel)
			}
		}
	})

	routeOptionsForTask := func(taskKey string) func() []ui.Option[string] {
		return func() []ui.Option[string] {
			_ = rev.Get()
			primaryName := "Claude Code"
			if c, ok := ed.AgentPrimaryClient(); ok && c.DisplayName != "" {
				primaryName = c.DisplayName
			}
			primary := primaryName + " · default"
			provider := ed.BuiltInAgentProvider()
			isAskInPlace := taskKey == string(AgentTaskAskInPlace)
			fastSupported := !isAskInPlace || ed.RouteSupportsToolCalls(AgentRouteBuiltInFast)
			defaultSupported := !isAskInPlace || ed.RouteSupportsToolCalls(AgentRouteBuiltInDefault)
			fastLabel := ed.T("settings.models.routeFast", l10n.Param("name", provider))
			if !fastSupported {
				fastLabel += " · " + ed.T("settings.models.noToolCallsTag")
			}
			defaultLabel := ed.T("settings.models.routeDefault", l10n.Param("name", provider))
			if !defaultSupported {
				defaultLabel += " · " + ed.T("settings.models.noToolCallsTag")
			}
			opts := []ui.Option[string]{
				{Value: primary, Label: ed.T("settings.models.routeDefault", l10n.Param("name", primaryName))},
				{
					Value:    provider + " · fast",
					Label:    fastLabel,
					Disabled: func() bool { return !fastSupported },
				},
				{
					Value:    provider + " · default",
					Label:    defaultLabel,
					Disabled: func() bool { return !defaultSupported },
				},
				{Value: "Not connected", Label: ed.T("settings.models.notConnected")},
			}
			seen := make(map[string]bool, len(opts)+4)
			for _, o := range opts {
				seen[o.Value] = true
			}
			for _, srv := range ed.AgentMCPServers() {
				if srv.IsEnabled() && srv.Name != DefaultRunningGameMCPServerName {
					lbl := srv.DisplayTitle()
					if !seen[lbl] {
						seen[lbl] = true
						opts = append(opts, ui.Option[string]{Value: lbl, Label: lbl})
					}
				}
			}
			for _, rd := range AgentTaskRoutesDefs() {
				if cur := ed.AgentTaskRoute(rd.Key); cur != "" && !seen[cur] {
					seen[cur] = true
					opts = append(opts, ui.Option[string]{Value: cur, Label: cur})
				}
			}
			return opts
		}
	}

	localCard := core.View{
		TestID: "settings-models-local-card",
		StyleFunc: func() core.Style {
			_ = rev.Get()
			border := p.LineRaised
			var bw core.Points = 1
			if len(ed.AgentClients()) > 0 || ed.AgentMode() == AgentModeLocal {
				border = p.Accent.Fg
				bw = 1.5
			}
			return core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				CornerRadius: 12,
				Padding:      core.All(14),
				Gap:          6,
				Background:   p.Raised,
				BorderWidth:  bw,
				BorderColor:  border,
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.View{
						TestID: "settings-models-local-dot",
						StyleFunc: func() core.Style {
							_ = rev.Get()
							col := p.TextFaint
							switch ed.AgentStatus() {
							case AgentStatusConnected, AgentStatusWorking:
								col = p.Added.Fg
							case AgentStatusDisconnected:
								col = p.Removed.Fg
							case AgentStatusWaitingForYou:
								col = p.Warning.Fg
							}
							return core.Style{
								Width:        core.Pt(8),
								Height:       core.Pt(8),
								CornerRadius: 4,
								Background:   col,
								FlexShrink:   core.NoShrink,
							}
						},
					},
					core.Text{
						TestID: "settings-models-local-name",
						ContentFunc: func() string {
							_ = rev.Get()
							if ed.AgentMode() == AgentModeNone {
								return ed.T("settings.models.localNone")
							}
							if c, ok := ed.AgentPrimaryClient(); ok && c.DisplayName != "" {
								return c.DisplayName
							}
							return ed.T("settings.models.localTitle")
						},
						Style: core.Style{
							FlexGrow:   1,
							FontSize:   13,
							FontWeight: 600,
							Color:      p.TextPrimary,
						},
					},
				},
			},
			core.Text{
				TestID: "settings-models-local-status",
				ContentFunc: func() string {
					_ = rev.Get()
					if ed.AgentMode() == AgentModeNone {
						return ed.T("settings.models.localNoneDesc")
					}
					if len(ed.AgentClients()) > 0 {
						return ed.T("settings.models.localDefault")
					}
					if ed.AgentStatus() == AgentStatusDisconnected {
						return ed.T("settings.models.localDisconnected")
					}
					var detected []string
					for _, opt := range ed.DetectedLocalAgents() {
						if opt.Kind != "apikey" && opt.Detected {
							name := opt.Name
							if opt.Version != "" {
								name += " " + opt.Version
							}
							detected = append(detected, name)
						}
					}
					if len(detected) > 0 {
						return ed.T("settings.models.localDetected", l10n.Param("agents", strings.Join(detected, ", ")))
					}
					return ed.T("settings.models.localIdle")
				},
				Style: core.Style{
					FontSize: 12,
					Color:    p.TextFaint,
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.Edges{Top: 2}},
				Children: []core.Node{
					core.Text{
						Content: ed.T("settings.policyYouOnly"),
						Style:   core.Style{FontSize: 11, FontWeight: 500, Color: p.TextFaint},
					},
				},
			},
		},
	}

	builtInCard := core.View{
		TestID: "settings-models-builtin-card",
		StyleFunc: func() core.Style {
			_ = rev.Get()
			border := p.LineRaised
			var bw core.Points = 1
			if (ed.AgentMode() == AgentModeAPIKey || ed.BuiltInEndpointIsLoopback()) && ed.HasActiveBuiltInConnection() {
				border = p.Accent.Fg
				bw = 1.5
			}
			return core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				CornerRadius: 12,
				Padding:      core.All(14),
				Gap:          6,
				Background:   p.Raised,
				BorderWidth:  bw,
				BorderColor:  border,
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
				},
				Children: []core.Node{
					core.View{
						TestID: "settings-models-builtin-dot",
						StyleFunc: func() core.Style {
							_ = rev.Get()
							col := p.TextFaint
							if ed.HasActiveBuiltInConnection() {
								col = p.Added.Fg
							}
							return core.Style{
								Width:        core.Pt(8),
								Height:       core.Pt(8),
								CornerRadius: 4,
								Background:   col,
								FlexShrink:   core.NoShrink,
							}
						},
					},
					core.Text{
						TestID: "settings-models-builtin-name",
						ContentFunc: func() string {
							_ = rev.Get()
							return ed.BuiltInAgentProvider()
						},
						Style: core.Style{
							FlexGrow:   1,
							FontSize:   13,
							FontWeight: 600,
							Color:      p.TextPrimary,
						},
					},
				},
			},
			core.Text{
				TestID: "settings-models-builtin-status",
				ContentFunc: func() string {
					_ = rev.Get()
					if ed.BuiltInEndpointIsLoopback() {
						if ed.HasActiveBuiltInAPIKey() {
							return ed.T("settings.models.builtInLocalWithKey")
						}
						return ed.T("settings.models.builtInLocal")
					}
					if ed.HasActiveBuiltInAPIKey() {
						return ed.T("settings.models.builtInStored")
					}
					return ed.T("settings.models.builtInMissing")
				},
				Style: core.Style{
					FontSize: 12,
					Color:    p.TextFaint,
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
					Padding:        core.Edges{Top: 2},
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							ui.Button{
								TestID:  "settings-models-apikey-edit",
								Variant: ui.ButtonGhost,
								Size:    ui.SizeSmall,
								TextFunc: func() string {
									_ = rev.Get()
									if ed.HasActiveBuiltInAPIKey() {
										return ed.T("settings.models.apiKeyEdit")
									}
									return ed.T("settings.models.apiKeySet")
								},
								TextStyle: core.Style{FontSize: 12, FontWeight: 600, Color: p.TextSecondary},
								Style: core.Style{
									Background:   p.Raised,
									Height:       core.Pt(28),
									CornerRadius: 8,
									BorderWidth:  1,
									BorderColor:  p.LineRaised,
									FlexShrink:   core.NoShrink,
									FocusVisible: p.FocusRing(2),
								},
								OnPress: func() {
									apiKeyErr.Set("")
									apiKeyDraft.Set("")
									apiKeyEditorOpen.Set(!apiKeyEditorOpen.Get())
								},
							},
							core.Show{
								When: func() bool {
									_ = rev.Get()
									return ed.HasActiveBuiltInAPIKey()
								},
								Then: func(cx *core.Scope) core.Node {
									return settingsSpecButton(p, "settings-models-apikey-remove", ed.T("settings.models.apiKeyRemove"), ed.T("settings.models.apiKeyRemove"), false, nil, func() {
										if err := ed.DeleteAgentAPIKey(ed.ActiveBuiltInAPIKeyAccount()); err != nil {
											apiKeyErr.Set(err.Error())
											return
										}
										apiKeyErr.Set("")
										apiKeyDraft.Set("")
										apiKeyEditorOpen.Set(false)
									})
								},
							},
						},
					},
					core.Text{
						Content: ed.T("settings.policyYouOnly"),
						Style:   core.Style{FontSize: 11, FontWeight: 500, Color: p.TextFaint},
					},
				},
			},
		},
	}

	connectBtn := ui.Button{
		TestID:  "settings-models-connect-btn",
		Variant: ui.ButtonGhost,
		Size:    ui.SizeSmall,
		Flex:    1,
		Text:    ed.T("settings.connectAnother"),
		Label:   ed.T("settings.connectAnother"),
		TextStyle: core.Style{
			FontSize:   12.5,
			FontWeight: 500,
			Color:      p.TextMuted,
			TextAlign:  core.TextAlignLeft,
		},
		Style: core.Style{
			Background:   p.Bg,
			FlexGrow:     1,
			FlexBasis:    core.Pt(0),
			MinHeight:    core.Pt(82),
			CornerRadius: 12,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			FocusVisible: p.FocusRing(2),
		},
		OnPress: func() {
			ed.OpenConnectDialog()
		},
	}

	saveAPIKey := func() {
		key := strings.TrimSpace(apiKeyDraft.Get())
		if err := ed.StoreAgentAPIKey(ed.ActiveBuiltInAPIKeyAccount(), key); err != nil {
			apiKeyErr.Set(err.Error())
			return
		}
		apiKeyDraft.Set("")
		apiKeyErr.Set("")
		apiKeyEditorOpen.Set(false)
	}

	apiKeyForm := core.Show{
		When: apiKeyEditorOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "settings-models-apikey-form",
				Style: core.Style{
					CornerRadius: 12,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
					Padding:      core.All(14),
					Gap:          10,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{
								Content: ed.T("settings.models.apiKeyLabel"),
								Style:   core.Style{FontSize: 12.5, FontWeight: 600, Color: p.TextPrimary},
							},
							settingsPolicyBadge(p, ed, policyYouOnly),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
								Children: []core.Node{
									ui.Input{
										TestID:      "settings-models-apikey-input",
										Label:       ed.T("settings.models.apiKeyLabel"),
										Placeholder: ed.T("settings.models.apiKeyPlaceholder"),
										Masked:      true,
										Value:       apiKeyDraft.Get,
										OnChange: func(v string) {
											apiKeyDraft.Set(v)
											if apiKeyErr.Get() != "" {
												apiKeyErr.Set("")
											}
										},
										OnSubmit: func(string) { saveAPIKey() },
									},
								},
							},
							settingsSpecButton(p, "settings-models-apikey-save", ed.T("settings.models.apiKeySave"), ed.T("settings.models.apiKeySave"), true, nil, saveAPIKey),
							settingsSpecButton(p, "settings-models-apikey-cancel", ed.T("settings.models.apiKeyCancel"), ed.T("settings.models.apiKeyCancel"), false, nil, func() {
								apiKeyDraft.Set("")
								apiKeyErr.Set("")
								apiKeyEditorOpen.Set(false)
							}),
						},
					},
					core.Text{
						Content: ed.T("settings.models.apiKeyHint"),
						Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
					},
					core.Show{
						When: func() bool { return apiKeyErr.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "settings-models-apikey-error",
								ContentFunc: apiKeyErr.Get,
								Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
							}
						},
					},
				},
			}
		},
	}

	currentDraftConfig := func() BuiltInConnectionConfig {
		cur := ed.BuiltInConnectionConfig()
		nextFormat := strings.ToLower(strings.TrimSpace(connFormat.Get()))
		nextEndpoint := strings.TrimSpace(connEndpoint.Get())
		provider := cur.Provider
		isDefaultProvider := provider == "" ||
			provider == DefaultBuiltInProviderName ||
			provider == DefaultLocalModelProviderName ||
			provider == "OpenAI-compatible API"
		if isDefaultProvider && (nextFormat != strings.ToLower(strings.TrimSpace(cur.Format)) || nextEndpoint != strings.TrimSpace(cur.Endpoint)) {
			provider = ""
		}
		return BuiltInConnectionConfig{
			Provider:     provider,
			Format:       connFormat.Get(),
			Endpoint:     connEndpoint.Get(),
			Model:        connModel.Get(),
			FastModel:    connFastModel.Get(),
			Capabilities: cur.Capabilities,
		}
	}

	activeModelIDForCaps := func() string {
		if m := strings.TrimSpace(connModel.Get()); m != "" {
			return m
		}
		return ed.AgentBuiltInModelForRoute(AgentRouteBuiltInDefault)
	}

	saveConnection := func() {
		cfg := currentDraftConfig()
		if err := ed.SetBuiltInConnectionConfig(cfg); err != nil {
			connStatusOK.Set(false)
			connStatus.Set(err.Error())
			return
		}
		connDirty.Set(false)
		connStatusOK.Set(true)
		connStatus.Set(ed.T("settings.models.connectionSaved"))
	}

	testConnection := func() {
		cancelActiveTest()
		cfg := currentDraftConfig()
		// Read the endpoint-scoped API key on the UI goroutine so the background request never touches core.Scope.
		var resolvedKey string
		rawEndpoint := strings.TrimSpace(cfg.Endpoint)
		format := strings.ToLower(strings.TrimSpace(cfg.Format))
		if rawEndpoint == "" && (format == "" || format == BuiltInFormatAnthropic) {
			rawEndpoint = DefaultBuiltInAgentEndpoint
		}
		if rawEndpoint != "" {
			if stored, err := ed.readAgentSecret(AgentAPIKeyAccountForEndpoint(rawEndpoint)); err == nil {
				resolvedKey = strings.TrimSpace(stored)
			}
		}
		testCtx, cancel := context.WithCancel(context.Background())
		testMu.Lock()
		testCancel = cancel
		testSeq++
		seq := testSeq
		testMu.Unlock()
		connTesting.Set(true)
		connStatusOK.Set(false)
		connStatus.Set(ed.T("settings.models.connectionTesting"))
		discoveredModelsRaw.Set("")
		go func() {
			defer cancel()
			res := ed.testBuiltInConnectionWithKey(testCtx, cfg, resolvedKey)
			ed.postOrRun(func() {
				testMu.Lock()
				stale := seq != testSeq
				if !stale {
					testCancel = nil
				}
				testMu.Unlock()
				if stale || cx.Disposed() {
					return
				}
				connTesting.Set(false)
				connStatusOK.Set(res.OK)
				connStatus.Set(res.Message)
				discoveredModelsRaw.Set(strings.Join(res.Models, "\n"))
			})
		}()
	}

	connectionSection := core.View{
		TestID: "settings-models-connection-form",
		Style: core.Style{
			Gap: 10,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						Content: ed.T("settings.models.connectionHeading"),
						Style: core.Style{
							FontSize:      11,
							FontWeight:    600,
							LetterSpacing: 0.66,
							Color:         p.TextFaint,
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							settingsSpecButton(p, "settings-models-preset-local", ed.T("settings.models.presetLocal"), ed.T("settings.models.presetLocal"), false, nil, func() {
								if err := ed.ApplyLocalModelPreset(); err != nil {
									connStatusOK.Set(false)
									connStatus.Set(err.Error())
									return
								}
								cfg := ed.BuiltInConnectionConfig()
								connFormat.Set(cfg.Format)
								connEndpoint.Set(cfg.Endpoint)
								connModel.Set(cfg.Model)
								connFastModel.Set(cfg.FastModel)
								connDirty.Set(false)
								connStatusOK.Set(true)
								connStatus.Set(ed.T("settings.models.presetLocalApplied"))
							}),
							settingsPolicyBadge(p, ed, policyYouOnly),
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					CornerRadius: 12,
					Background:   p.Panel,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Padding:      core.All(14),
					Gap:          10,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(200), FlexShrink: core.NoShrink, Gap: 4},
								Children: []core.Node{
									core.Text{
										Content: ed.T("settings.models.formatLabel"),
										Style:   core.Style{FontSize: 11.5, FontWeight: 500, Color: p.TextSecondary},
									},
									ui.Select[string]{
										TestID: "settings-models-format-select",
										Label:  ed.T("settings.models.formatLabel"),
										Options: []ui.Option[string]{
											{Value: BuiltInFormatAnthropic, Label: ed.T("settings.models.formatAnthropic")},
											{Value: BuiltInFormatOpenAI, Label: ed.T("settings.models.formatOpenAI")},
										},
										Value: connFormat.Get,
										OnChange: func(v string) {
											connFormat.Set(v)
											connDirty.Set(true)
											connStatus.Set("")
										},
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{
										Content: ed.T("settings.models.endpointLabel"),
										Style:   core.Style{FontSize: 11.5, FontWeight: 500, Color: p.TextSecondary},
									},
									ui.Input{
										TestID:      "settings-models-endpoint-input",
										Label:       ed.T("settings.models.endpointLabel"),
										Placeholder: DefaultBuiltInAgentEndpoint,
										Value:       connEndpoint.Get,
										OnChange: func(v string) {
											connEndpoint.Set(v)
											connDirty.Set(true)
											connStatus.Set("")
										},
										OnSubmit: func(string) { saveConnection() },
									},
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{
										Content: ed.T("settings.models.modelLabel"),
										Style:   core.Style{FontSize: 11.5, FontWeight: 500, Color: p.TextSecondary},
									},
									ui.Input{
										TestID:      "settings-models-model-input",
										Label:       ed.T("settings.models.modelLabel"),
										Placeholder: DefaultBuiltInModel,
										Value:       connModel.Get,
										OnChange: func(v string) {
											connModel.Set(v)
											connDirty.Set(true)
											connStatus.Set("")
										},
										OnSubmit: func(string) { saveConnection() },
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{
										Content: ed.T("settings.models.fastModelLabel"),
										Style:   core.Style{FontSize: 11.5, FontWeight: 500, Color: p.TextSecondary},
									},
									ui.Input{
										TestID:      "settings-models-fast-model-input",
										Label:       ed.T("settings.models.fastModelLabel"),
										Placeholder: DefaultBuiltInFastModel,
										Value:       connFastModel.Get,
										OnChange: func(v string) {
											connFastModel.Set(v)
											connDirty.Set(true)
											connStatus.Set("")
										},
										OnSubmit: func(string) { saveConnection() },
									},
								},
							},
						},
					},
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            12,
							Padding:        core.Edges{Top: 2},
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 16},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											ui.Switch{
												TestID: "settings-models-cap-images-switch",
												Label:  ed.T("settings.models.capImages"),
												Size:   ui.SizeSmall,
												Checked: func() bool {
													_ = rev.Get()
													imgs, _ := ed.BuiltInModelCapabilities(activeModelIDForCaps())
													return imgs
												},
												OnChange: func(on bool) {
													modelID := activeModelIDForCaps()
													_, tools := ed.BuiltInModelCapabilities(modelID)
													if err := ed.SetBuiltInModelCapabilities(modelID, on, tools); err != nil {
														connStatusOK.Set(false)
														connStatus.Set(err.Error())
													}
												},
											},
											core.Text{
												Content: ed.T("settings.models.capImages"),
												Style:   core.Style{FontSize: 12, Color: p.TextSecondary},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											ui.Switch{
												TestID: "settings-models-cap-tools-switch",
												Label:  ed.T("settings.models.capTools"),
												Size:   ui.SizeSmall,
												Checked: func() bool {
													_ = rev.Get()
													_, tools := ed.BuiltInModelCapabilities(activeModelIDForCaps())
													return tools
												},
												OnChange: func(on bool) {
													modelID := activeModelIDForCaps()
													imgs, _ := ed.BuiltInModelCapabilities(modelID)
													if err := ed.SetBuiltInModelCapabilities(modelID, imgs, on); err != nil {
														connStatusOK.Set(false)
														connStatus.Set(err.Error())
													}
												},
											},
											core.Text{
												Content: ed.T("settings.models.capTools"),
												Style:   core.Style{FontSize: 12, Color: p.TextSecondary},
											},
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									settingsSpecButton(p, "settings-models-connection-test", ed.T("settings.models.testConnection"), ed.T("settings.models.testConnection"), false, nil, testConnection),
									settingsSpecButton(p, "settings-models-connection-save", ed.T("settings.models.saveConnection"), ed.T("settings.models.saveConnection"), true, nil, saveConnection),
								},
							},
						},
					},
					core.Show{
						When: func() bool { return connStatus.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "settings-models-connection-status",
								ContentFunc: connStatus.Get,
								StyleFunc: func() core.Style {
									col := p.Removed.Fg
									if connTesting.Get() {
										col = p.TextMuted
									} else if connStatusOK.Get() {
										col = p.Added.Fg
									}
									return core.Style{FontSize: 11.5, Color: col}
								},
							}
						},
					},
					core.Show{
						When: func() bool { return discoveredModelsRaw.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								raw := discoveredModelsRaw.Get()
								if raw == "" {
									return nil
								}
								models := strings.Split(raw, "\n")
								limit := min(len(models), 8)
								chips := make([]core.Node, 0, limit)
								for _, m := range models[:limit] {
									modelID := m
									chips = append(chips, ui.Button{
										TestID:  "settings-models-discovered-" + modelID,
										Variant: ui.ButtonGhost,
										Size:    ui.SizeSmall,
										Text:    modelID,
										Label:   modelID,
										TextStyle: core.Style{
											FontSize:   11.5,
											FontFamily: core.FontMonospace,
											Color:      p.TextSecondary,
										},
										Style: core.Style{
											Background:   p.Raised,
											Height:       core.Pt(24),
											CornerRadius: 6,
											BorderWidth:  1,
											BorderColor:  p.LineRaised,
											FocusVisible: p.FocusRing(2),
										},
										OnPress: func() {
											connModel.Set(modelID)
											connDirty.Set(true)
										},
									})
								}
								return core.View{
									TestID:   "settings-models-discovered-models",
									Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
									Children: chips,
								}
							})
						},
					},
				},
			},
		},
	}

	routeDefs := AgentTaskRoutesDefs()
	routeNodes := make([]core.Node, 0, len(routeDefs))
	for i, rd := range routeDefs {
		rd := rd
		var bottomBorder core.Points = 1
		if i == len(routeDefs)-1 {
			bottomBorder = 0
		}
		isAskRow := rd.Key == string(AgentTaskAskInPlace)
		routeNodes = append(routeNodes, core.View{
			TestID: "settings-models-route-row-" + rd.Key,
			StyleFunc: func() core.Style {
				_ = rev.Get()
				var opacity float32 = 1
				if isAskRow && !ed.AskInPlaceRouteSupported() {
					opacity = 0.55
				}
				return core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         12,
					Padding:     core.Symmetric(10, 14),
					Borders:     core.Edges{Bottom: bottomBorder},
					BorderColor: p.Line,
					Opacity:     core.Alpha(opacity),
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(200), FlexShrink: core.NoShrink, Gap: 2},
					Children: []core.Node{
						core.Text{
							Content: ed.T(rd.LabelKey),
							Style:   core.Style{FontSize: 12.5, FontWeight: 500, Color: p.TextPrimary},
						},
						core.Text{
							Content: ed.T(rd.NoteKey),
							Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return isAskRow && !ed.AskInPlaceRouteSupported()
							},
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:  "settings-models-route-unsupported-" + rd.Key,
									Content: ed.T("settings.models.routeNoToolCalls"),
									Style:   core.Style{FontSize: 11, Color: p.Warning.Fg},
								}
							},
						},
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
					Children: []core.Node{
						ui.Select[string]{
							TestID:      "settings-models-route-" + rd.Key,
							Label:       ed.T(rd.LabelKey),
							OptionsFunc: routeOptionsForTask(rd.Key),
							Value: func() string {
								_ = rev.Get()
								return ed.AgentTaskRoute(rd.Key)
							},
							OnChange: func(v string) {
								if err := ed.SetAgentTaskRoute(rd.Key, v); err != nil {
									routeErr.Set(err.Error())
									return
								}
								routeErr.Set("")
							},
						},
					},
				},
				core.Text{
					Content: ed.T(rd.CostHintKey),
					Style: core.Style{
						Width:      core.Pt(148),
						FlexShrink: core.NoShrink,
						FontSize:   11.5,
						Color:      p.TextFaint,
					},
				},
				settingsPolicyBadge(p, ed, policyYouOnly),
			},
		})
	}

	return ui.ScrollView{
		TestID: "settings-models-page",
		Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 16, Padding: core.Edges{Bottom: 16}},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{localCard, builtInCard, connectBtn},
					},
					apiKeyForm,
					connectionSection,
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{
								Content: ed.T("settings.models.whoDoesWhat"),
								Style: core.Style{
									FontSize:      11,
									FontWeight:    600,
									LetterSpacing: 0.66,
									Color:         p.TextFaint,
								},
							},
							settingsPolicyBadge(p, ed, policyYouOnly),
						},
					},
					core.View{
						TestID: "settings-models-routes",
						Style: core.Style{
							CornerRadius: 12,
							Background:   p.Panel,
							BorderWidth:  1,
							BorderColor:  p.Line,
							Overflow:     core.Hidden,
						},
						Children: routeNodes,
					},
					core.Show{
						When: func() bool { return routeErr.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "settings-models-route-error",
								ContentFunc: routeErr.Get,
								Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
							}
						},
					},
				},
			},
		},
	}
}

// settingsToolsPageView renders Settings › Tools matching docs/design/editor/Settings.dc.html:
// every tool registered on the editor's MCP server with its name, description, and role=switch toggle,
// plus other MCP servers the agent may use (starting with Running game · nsgo dev) and "+ Add a server".
func settingsToolsPageView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	toolFilter := core.NewSignal(cx, "")
	addServerOpen := core.NewSignal(cx, false)
	srvName := core.NewSignal(cx, "")
	srvCmd := core.NewSignal(cx, "")
	srvArgs := core.NewSignal(cx, "")
	srvDesc := core.NewSignal(cx, "")
	srvErr := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = rev.Get()
		if !ed.SettingsOpen() || ed.SettingsPage() != SettingsPageTools || ed.Playing() {
			if addServerOpen.Get() {
				addServerOpen.Set(false)
			}
			if srvErr.Get() != "" {
				srvErr.Set("")
			}
		}
	})

	toolsKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		q := strings.ToLower(strings.TrimSpace(toolFilter.Get()))
		tools := ed.RegisteredMCPTools()
		var b strings.Builder
		b.WriteString(q)
		b.WriteByte('|')
		for _, t := range tools {
			b.WriteString(t.Name)
			b.WriteByte(',')
		}
		return b.String()
	})

	serversKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		srvs := ed.AgentMCPServers()
		var b strings.Builder
		for _, s := range srvs {
			fmt.Fprintf(&b, "%s:%s:%v|", s.Name, s.CommandLine(), s.IsEnabled())
		}
		return b.String()
	})

	toolGrid := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = toolsKey.Get()
		q := strings.ToLower(strings.TrimSpace(toolFilter.Get()))
		all := ed.RegisteredMCPTools()
		var filtered []AgentToolInfo
		for _, t := range all {
			if q == "" || strings.Contains(strings.ToLower(t.Name), q) || strings.Contains(strings.ToLower(t.ShortDescription()), q) {
				filtered = append(filtered, t)
			}
		}

		// Pair into 2-column rows matching Settings.dc.html.
		var rows []core.Node
		for i := 0; i < len(filtered); i += 2 {
			rowChildren := make([]core.Node, 0, 2)
			for j := i; j < i+2; j++ {
				if j >= len(filtered) {
					rowChildren = append(rowChildren, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}})
					continue
				}
				t := filtered[j]
				rowChildren = append(rowChildren, core.View{
					TestID: "settings-tool-card-" + t.Name,
					Style: core.Style{
						FlexGrow:     1,
						FlexBasis:    core.Pt(0),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      core.Symmetric(10, 12),
						CornerRadius: 10,
						Background:   p.Raised,
						BorderWidth:  1,
						BorderColor:  p.LineRaised,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
							Children: []core.Node{
								core.Text{
									Content: t.Name,
									Style: core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   12,
										FontWeight: 500,
										Color:      p.TextPrimary,
									},
								},
								core.Text{
									Content: localizedAgentToolDesc(ed, t),
									Style: core.Style{
										FontSize: 11.5,
										Color:    p.TextFaint,
									},
								},
							},
						},
						ui.Switch{
							TestID: "settings-tool-switch-" + t.Name,
							Label:  t.Name,
							Size:   ui.SizeSmall,
							Checked: func() bool {
								_ = rev.Get()
								return ed.IsMCPToolEnabled(t.Name)
							},
							OnChange: func(on bool) {
								ed.report(ed.SetMCPToolEnabled(t.Name, on))
							},
						},
					},
				})
			}
			rows = append(rows, core.View{
				Style:    core.Style{Direction: core.Row, Gap: 8},
				Children: rowChildren,
			})
		}
		return core.View{
			TestID:   "settings-tools-grid",
			Style:    core.Style{Gap: 8},
			Children: rows,
		}
	})

	serversList := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = serversKey.Get()
		srvs := ed.AgentMCPServers()
		rows := make([]core.Node, 0, len(srvs))
		for _, srv := range srvs {
			srv := srv
			rowChildren := []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						_ = rev.Get()
						col := p.TextFaint
						if srv.IsEnabled() {
							col = p.Added.Fg
						}
						return core.Style{
							Width:        core.Pt(8),
							Height:       core.Pt(8),
							CornerRadius: 4,
							Background:   col,
							FlexShrink:   core.NoShrink,
						}
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{
							Content: localizedMCPServerTitle(ed, srv),
							Style:   core.Style{FontSize: 12.5, FontWeight: 500, Color: p.TextPrimary},
						},
						core.Text{
							Content: srv.CommandLine(),
							Style:   core.Style{FontFamily: core.FontMonospace, FontSize: 11, Color: p.TextFaint},
						},
					},
				},
			}
			if srv.Description != "" {
				rowChildren = append(rowChildren, core.Text{
					Content: localizedMCPServerDesc(ed, srv),
					Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, FlexShrink: core.Shrink(1)},
				})
			}
			rowChildren = append(rowChildren, ui.Switch{
				TestID: "settings-mcp-server-switch-" + srv.Name,
				Label:  localizedMCPServerTitle(ed, srv),
				Size:   ui.SizeSmall,
				Checked: func() bool {
					_ = rev.Get()
					for _, cur := range ed.AgentMCPServers() {
						if cur.Name == srv.Name {
							return cur.IsEnabled()
						}
					}
					return false
				},
				OnChange: func(on bool) {
					if err := ed.SetAgentMCPServerEnabled(srv.Name, on); err != nil {
						srvErr.Set(err.Error())
						return
					}
					srvErr.Set("")
				},
			})
			if srv.Name != DefaultRunningGameMCPServerName {
				rowChildren = append(rowChildren, settingsSpecButton(p, "settings-mcp-server-remove-"+srv.Name, ed.T("settings.tools.removeServer"), ed.T("settings.tools.removeServerNamed", l10n.Param("name", srv.Name)), false, nil, func() {
					if err := ed.RemoveAgentMCPServer(srv.Name); err != nil {
						srvErr.Set(err.Error())
						return
					}
					srvErr.Set("")
				}))
			}
			rows = append(rows, core.View{
				TestID: "settings-mcp-server-" + srv.Name,
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Symmetric(10, 12),
					CornerRadius: 10,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
				},
				Children: rowChildren,
			})
		}
		return core.View{
			TestID:   "settings-mcp-servers-list",
			Style:    core.Style{Gap: 8},
			Children: rows,
		}
	})

	addServerForm := core.Show{
		When: addServerOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "settings-mcp-server-form",
				Style: core.Style{
					CornerRadius: 10,
					Background:   p.Raised,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
					Padding:      core.All(12),
					Gap:          8,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{Content: ed.T("settings.tools.addName"), Style: core.Style{FontSize: 11.5, Color: p.TextMuted}},
									ui.Input{
										TestID:      "settings-mcp-server-name",
										Label:       ed.T("settings.tools.addName"),
										Placeholder: ed.T("settings.tools.addNamePlaceholder"),
										Value:       srvName.Get,
										OnChange:    srvName.Set,
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{Content: ed.T("settings.tools.addCommand"), Style: core.Style{FontSize: 11.5, Color: p.TextMuted}},
									ui.Input{
										TestID:      "settings-mcp-server-command",
										Label:       ed.T("settings.tools.addCommand"),
										Placeholder: ed.T("settings.tools.addCommandPlaceholder"),
										Value:       srvCmd.Get,
										OnChange:    srvCmd.Set,
									},
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{Content: ed.T("settings.tools.addArgs"), Style: core.Style{FontSize: 11.5, Color: p.TextMuted}},
									ui.Input{
										TestID:      "settings-mcp-server-args",
										Label:       ed.T("settings.tools.addArgs"),
										Placeholder: ed.T("settings.tools.addArgsPlaceholder"),
										Value:       srvArgs.Get,
										OnChange:    srvArgs.Set,
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
								Children: []core.Node{
									core.Text{Content: ed.T("settings.tools.addDesc"), Style: core.Style{FontSize: 11.5, Color: p.TextMuted}},
									ui.Input{
										TestID:      "settings-mcp-server-desc",
										Label:       ed.T("settings.tools.addDesc"),
										Placeholder: ed.T("settings.tools.addDescPlaceholder"),
										Value:       srvDesc.Get,
										OnChange:    srvDesc.Set,
									},
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							settingsSpecButton(p, "settings-mcp-server-cancel", ed.T("settings.tools.addCancel"), ed.T("settings.tools.addCancel"), false, nil, func() {
								srvErr.Set("")
								addServerOpen.Set(false)
							}),
							settingsSpecButton(p, "settings-mcp-server-submit", ed.T("settings.tools.addSubmit"), ed.T("settings.tools.addSubmit"), true, nil, func() {
								on := true
								err := ed.AddAgentMCPServer(AgentMCPServer{
									Name:        srvName.Get(),
									Title:       srvName.Get(),
									Description: srvDesc.Get(),
									Command:     srvCmd.Get(),
									Args:        strings.Fields(srvArgs.Get()),
									Enabled:     &on,
								})
								if err != nil {
									srvErr.Set(err.Error())
									return
								}
								srvName.Set("")
								srvCmd.Set("")
								srvArgs.Set("")
								srvDesc.Set("")
								srvErr.Set("")
								addServerOpen.Set(false)
							}),
						},
					},
				},
			}
		},
	}

	return ui.ScrollView{
		TestID: "settings-tools-page",
		Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 14, Padding: core.Edges{Bottom: 16}},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
						Children: []core.Node{
							core.Text{
								TestID: "settings-tools-header",
								ContentFunc: func() string {
									_ = rev.Get()
									_, total := ed.EnabledMCPToolCount()
									return ed.T("settings.tools.editorServerHeader", l10n.Param("n", total))
								},
								Style: core.Style{
									FontSize:      11,
									FontWeight:    600,
									LetterSpacing: 0.66,
									Color:         p.TextFaint,
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
								Children: []core.Node{
									core.View{
										Style: core.Style{Width: core.Pt(220)},
										Children: []core.Node{
											ui.Input{
												TestID:      "settings-tools-filter",
												Label:       ed.T("settings.tools.filterLabel"),
												Placeholder: ed.T("settings.tools.filterPlaceholder"),
												Value:       toolFilter.Get,
												OnChange:    toolFilter.Set,
											},
										},
									},
									settingsPolicyBadge(p, ed, policyYouOnly),
								},
							},
						},
					},
					ui.ScrollView{
						TestID:   "settings-tools-grid-scroll",
						Style:    core.Style{MaxHeight: core.Pt(380)},
						Children: []core.Node{toolGrid},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Top: 6}},
						Children: []core.Node{
							core.Text{
								Content: ed.T("settings.tools.otherServersHeader"),
								Style: core.Style{
									FontSize:      11,
									FontWeight:    600,
									LetterSpacing: 0.66,
									Color:         p.TextFaint,
								},
							},
							settingsPolicyBadge(p, ed, policyYouOnly),
						},
					},
					serversList,
					core.Show{
						When: func() bool { return srvErr.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "settings-mcp-server-error",
								ContentFunc: srvErr.Get,
								Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
							}
						},
					},
					addServerForm,
					ui.Button{
						TestID:  "settings-mcp-server-add-toggle",
						Variant: ui.ButtonGhost,
						Size:    ui.SizeSmall,
						Text:    ed.T("settings.tools.addButton"),
						Label:   ed.T("settings.tools.addButton"),
						TextStyle: core.Style{
							FontSize:   12.5,
							FontWeight: 500,
							Color:      p.TextMuted,
							TextAlign:  core.TextAlignLeft,
						},
						Style: core.Style{
							Background:   p.Bg,
							Width:        core.Pct(100),
							Height:       core.Pt(38),
							CornerRadius: 10,
							BorderWidth:  1,
							BorderColor:  p.LineRaised,
							FocusVisible: p.FocusRing(2),
						},
						OnPress: func() {
							srvErr.Set("")
							addServerOpen.Set(!addServerOpen.Get())
						},
					},
				},
			},
		},
	}
}

func formatFloatInput(v float64) string {
	if !validUSD(v) || v == 0 {
		return "0"
	}
	return strconv.FormatFloat(roundUSD(v), 'f', -1, 64)
}

// settingsUsagePageView renders Settings › Usage and privacy matching docs/design/editor/Settings.dc.html:
// weekly requests vs weekly limit, weekly spend vs spend cap with token breakdown, kept review percentage,
// local playtest runs, person-only spend/call/automation caps, an editable model price table (usage.yaml),
// and the four WHAT MAY LEAVE THIS COMPUTER switches enforced by the MCP server for every agent.
func settingsUsagePageView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	limitDraft := core.NewSignal(cx, strconv.Itoa(ed.WeeklyRequestLimit()))
	limitErr := core.NewSignal(cx, "")
	savedLimit := core.NewMemo(cx, func() int {
		_ = rev.Get()
		return ed.WeeklyRequestLimit()
	})
	spendLimitDraft := core.NewSignal(cx, formatFloatInput(ed.WeeklySpendLimitUSD()))
	spendLimitErr := core.NewSignal(cx, "")
	savedSpendLimit := core.NewMemo(cx, func() float64 {
		_ = rev.Get()
		return ed.WeeklySpendLimitUSD()
	})
	reqSpendDraft := core.NewSignal(cx, formatFloatInput(ed.RequestSpendLimitUSD()))
	reqSpendErr := core.NewSignal(cx, "")
	savedReqSpend := core.NewMemo(cx, func() float64 {
		_ = rev.Get()
		return ed.RequestSpendLimitUSD()
	})
	toolLimitDraft := core.NewSignal(cx, strconv.Itoa(ed.ToolCallLimit()))
	toolLimitErr := core.NewSignal(cx, "")
	savedToolLimit := core.NewMemo(cx, func() int {
		_ = rev.Get()
		return ed.ToolCallLimit()
	})
	autoDailyDraft := core.NewSignal(cx, strconv.Itoa(ed.AutomationDailyRunLimit()))
	autoDailyErr := core.NewSignal(cx, "")
	savedAutoDaily := core.NewMemo(cx, func() int {
		_ = rev.Get()
		return ed.AutomationDailyRunLimit()
	})

	priceModelDraft := core.NewSignal(cx, ed.AgentBuiltInModelForRoute(AgentRouteBuiltInDefault))
	initPrice, _ := ed.ModelPriceFor(priceModelDraft.Get())
	priceInputDraft := core.NewSignal(cx, formatFloatInput(initPrice.InputPerMTok))
	priceCachedDraft := core.NewSignal(cx, formatFloatInput(initPrice.CachedInputPerMTok))
	priceOutputDraft := core.NewSignal(cx, formatFloatInput(initPrice.OutputPerMTok))
	priceErr := core.NewSignal(cx, "")

	// Only sync cap drafts when persisted values actually change, so unrelated editor notifications
	// never overwrite what the person is typing.
	cx.Effect(func() {
		limitDraft.Set(strconv.Itoa(savedLimit.Get()))
	})
	cx.Effect(func() {
		spendLimitDraft.Set(formatFloatInput(savedSpendLimit.Get()))
	})
	cx.Effect(func() {
		reqSpendDraft.Set(formatFloatInput(savedReqSpend.Get()))
	})
	cx.Effect(func() {
		toolLimitDraft.Set(strconv.Itoa(savedToolLimit.Get()))
	})
	cx.Effect(func() {
		autoDailyDraft.Set(strconv.Itoa(savedAutoDaily.Get()))
	})

	applyLimit := func() {
		raw := strings.TrimSpace(limitDraft.Get())
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			limitErr.Set(ed.T("settings.usage.limitInvalid"))
			return
		}
		if err := ed.SetWeeklyRequestLimit(n); err != nil {
			limitErr.Set(err.Error())
			return
		}
		limitErr.Set("")
	}
	applySpendLimit := func() {
		raw := strings.TrimSpace(spendLimitDraft.Get())
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || !validUSD(v) {
			spendLimitErr.Set(ed.T("settings.usage.spendInvalid"))
			return
		}
		if err := ed.SetWeeklySpendLimitUSD(v); err != nil {
			spendLimitErr.Set(err.Error())
			return
		}
		spendLimitErr.Set("")
	}
	applyReqSpend := func() {
		raw := strings.TrimSpace(reqSpendDraft.Get())
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || !validUSD(v) {
			reqSpendErr.Set(ed.T("settings.usage.spendInvalid"))
			return
		}
		if err := ed.SetRequestSpendLimitUSD(v); err != nil {
			reqSpendErr.Set(err.Error())
			return
		}
		reqSpendErr.Set("")
	}
	applyToolLimit := func() {
		raw := strings.TrimSpace(toolLimitDraft.Get())
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			toolLimitErr.Set(ed.T("settings.usage.limitInvalid"))
			return
		}
		if err := ed.SetToolCallLimit(n); err != nil {
			toolLimitErr.Set(err.Error())
			return
		}
		toolLimitErr.Set("")
	}
	applyAutoDaily := func() {
		raw := strings.TrimSpace(autoDailyDraft.Get())
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			autoDailyErr.Set(ed.T("settings.usage.limitInvalid"))
			return
		}
		if err := ed.SetAutomationDailyRunLimit(n); err != nil {
			autoDailyErr.Set(err.Error())
			return
		}
		autoDailyErr.Set("")
	}
	applyModelPrice := func() {
		modelID := strings.TrimSpace(priceModelDraft.Get())
		inVal, err1 := strconv.ParseFloat(strings.TrimSpace(priceInputDraft.Get()), 64)
		cachedVal, err2 := strconv.ParseFloat(strings.TrimSpace(priceCachedDraft.Get()), 64)
		outVal, err3 := strconv.ParseFloat(strings.TrimSpace(priceOutputDraft.Get()), 64)
		if modelID == "" || err1 != nil || err2 != nil || err3 != nil || !validUSD(inVal) || !validUSD(cachedVal) || !validUSD(outVal) {
			priceErr.Set(ed.T("settings.usage.priceInvalid"))
			return
		}
		if err := ed.SetModelPrice(modelID, ModelPrice{
			InputPerMTok:       inVal,
			CachedInputPerMTok: cachedVal,
			OutputPerMTok:      outVal,
		}); err != nil {
			priceErr.Set(err.Error())
			return
		}
		priceErr.Set("")
	}

	spendCard := core.View{
		TestID: "settings-usage-spend-card",
		Style: core.Style{
			FlexGrow:     1,
			FlexBasis:    core.Pt(0),
			CornerRadius: 12,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.All(14),
			Gap:          6,
		},
		Children: []core.Node{
			core.Text{
				Content: ed.T("settings.usage.spendLabel"),
				Style:   core.Style{FontSize: 12, Color: p.TextFaint},
			},
			core.Text{
				TestID: "settings-usage-spend-value",
				ContentFunc: func() string {
					_ = rev.Get()
					return formatUSD(ed.AgentUsage().EstimatedCostUSD)
				},
				Style: core.Style{FontSize: 22, FontWeight: 600, Color: p.TextPrimary},
			},
			core.View{
				Style: core.Style{
					Height:       core.Pt(6),
					CornerRadius: 3,
					Background:   p.LineRaised,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.View{
						TestID: "settings-usage-spend-bar",
						StyleFunc: func() core.Style {
							_ = rev.Get()
							cost := ed.AgentUsage().EstimatedCostUSD
							capUSD := ed.WeeklySpendLimitUSD()
							pct := 0.0
							if capUSD > 0 {
								pct = min(100.0, cost*100.0/capUSD)
							}
							fill := p.Accent.Fg
							if pct >= 100 {
								fill = p.Removed.Fg
							} else if pct >= 85 {
								fill = p.Changed.Fg
							}
							return core.Style{
								Width:        core.Pct(float32(pct)),
								Height:       core.Pt(6),
								CornerRadius: 3,
								Background:   fill,
							}
						},
					},
				},
			},
			core.Text{
				TestID: "settings-usage-spend-caption",
				ContentFunc: func() string {
					_ = rev.Get()
					capUSD := ed.WeeklySpendLimitUSD()
					if capUSD <= 0 {
						return ed.T("settings.usage.spendCaptionNone")
					}
					cost := ed.AgentUsage().EstimatedCostUSD
					pct := int(cost*100.0/capUSD + 0.5)
					return ed.T("settings.usage.spendCaptionPercent", l10n.Param("pct", pct))
				},
				Style: core.Style{FontSize: 11.5, Color: p.TextFaint},
			},
			core.Text{
				TestID: "settings-usage-spend-tokens",
				ContentFunc: func() string {
					_ = rev.Get()
					u := ed.AgentUsage()
					return ed.T("settings.usage.spendTokens",
						l10n.Param("in", formatTokenCountLocalized(u.InputTokens)),
						l10n.Param("cached", formatTokenCountLocalized(u.CachedInputTokens)),
						l10n.Param("out", formatTokenCountLocalized(u.OutputTokens)),
					)
				},
				Style: core.Style{FontSize: 11, Color: p.TextFaint},
			},
		},
	}

	weekCard := core.View{
		TestID: "settings-usage-week-card",
		Style: core.Style{
			FlexGrow:     1,
			FlexBasis:    core.Pt(0),
			CornerRadius: 12,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.All(14),
			Gap:          6,
		},
		Children: []core.Node{
			core.Text{
				Content: ed.T("settings.usage.thisWeekLabel"),
				Style:   core.Style{FontSize: 12, Color: p.TextFaint},
			},
			core.Text{
				TestID: "settings-usage-week-value",
				ContentFunc: func() string {
					_ = rev.Get()
					return ed.T("settings.usage.thisWeekValue", l10n.Param("n", ed.AgentUsage().WeeklyRequests))
				},
				Style: core.Style{FontSize: 22, FontWeight: 600, Color: p.TextPrimary},
			},
			core.View{
				Style: core.Style{
					Height:       core.Pt(6),
					CornerRadius: 3,
					Background:   p.LineRaised,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.View{
						TestID: "settings-usage-week-bar",
						StyleFunc: func() core.Style {
							_ = rev.Get()
							req := ed.AgentUsage().WeeklyRequests
							lim := ed.WeeklyRequestLimit()
							pct := 0.0
							if lim > 0 {
								pct = min(100.0, float64(req)*100.0/float64(lim))
							}
							fill := p.Accent.Fg
							if pct >= 100 {
								fill = p.Removed.Fg
							} else if pct >= 85 {
								fill = p.Changed.Fg
							}
							return core.Style{
								Width:        core.Pct(float32(pct)),
								Height:       core.Pt(6),
								CornerRadius: 3,
								Background:   fill,
							}
						},
					},
				},
			},
			core.Text{
				TestID: "settings-usage-week-caption",
				ContentFunc: func() string {
					_ = rev.Get()
					lim := ed.WeeklyRequestLimit()
					if lim <= 0 {
						return ed.T("settings.usage.limitNone")
					}
					req := ed.AgentUsage().WeeklyRequests
					pct := (req*100 + lim/2) / lim
					return ed.T("settings.usage.limitPercent", l10n.Param("pct", pct))
				},
				Style: core.Style{FontSize: 11.5, Color: p.TextFaint},
			},
		},
	}

	keptCard := core.View{
		TestID: "settings-usage-kept-card",
		Style: core.Style{
			FlexGrow:     1,
			FlexBasis:    core.Pt(0),
			CornerRadius: 12,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.All(14),
			Gap:          6,
		},
		Children: []core.Node{
			core.Text{
				Content: ed.T("settings.usage.keptLabel"),
				Style:   core.Style{FontSize: 12, Color: p.TextFaint},
			},
			core.Text{
				TestID: "settings-usage-kept-value",
				ContentFunc: func() string {
					_ = rev.Get()
					if pct, ok := ed.AgentUsage().KeptPercent(); ok {
						return fmt.Sprintf("%d%%", pct)
					}
					return "—"
				},
				Style: core.Style{FontSize: 22, FontWeight: 600, Color: p.TextPrimary},
			},
			core.Text{
				ContentFunc: func() string {
					_ = rev.Get()
					if _, ok := ed.AgentUsage().KeptPercent(); ok {
						return ed.T("settings.usage.keptCaption")
					}
					return ed.T("settings.usage.keptEmpty")
				},
				Style: core.Style{FontSize: 11.5, Color: p.TextFaint},
			},
		},
	}

	playtestsCard := core.View{
		TestID: "settings-usage-playtests-card",
		Style: core.Style{
			FlexGrow:     1,
			FlexBasis:    core.Pt(0),
			CornerRadius: 12,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.All(14),
			Gap:          6,
		},
		Children: []core.Node{
			core.Text{
				Content: ed.T("settings.usage.playtestsLabel"),
				Style:   core.Style{FontSize: 12, Color: p.TextFaint},
			},
			core.Text{
				TestID: "settings-usage-playtests-value",
				ContentFunc: func() string {
					_ = rev.Get()
					return ed.T("settings.usage.playtestsValue", l10n.Param("n", ed.AgentUsage().PlaytestRuns))
				},
				Style: core.Style{FontSize: 22, FontWeight: 600, Color: p.TextPrimary},
			},
			core.Text{
				Content: ed.T("settings.usage.playtestsCaption"),
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
			},
		},
	}

	limitControl := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(112)},
				Children: []core.Node{
					ui.Input{
						TestID:   "settings-usage-limit-input",
						Label:    ed.T("settings.usage.limitLabel"),
						Value:    limitDraft.Get,
						OnChange: limitDraft.Set,
						OnSubmit: func(string) { applyLimit() },
					},
				},
			},
			settingsSpecButton(p, "settings-usage-limit-apply", ed.T("settings.usage.limitApply"), ed.T("settings.usage.limitApply"), false, nil, applyLimit),
		},
	}

	makeCapControl := func(inputID, applyID, label string, sig *core.Signal[string], apply func()) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pt(112)},
					Children: []core.Node{
						ui.Input{
							TestID:   inputID,
							Label:    label,
							Value:    sig.Get,
							OnChange: sig.Set,
							OnSubmit: func(string) { apply() },
						},
					},
				},
				settingsSpecButton(p, applyID, ed.T("settings.usage.limitApply"), ed.T("settings.usage.limitApply"), false, nil, apply),
			},
		}
	}

	pricesKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		prices := ed.ModelPrices()
		var b strings.Builder
		for _, id := range slices.Sorted(maps.Keys(prices)) {
			pr := prices[id]
			fmt.Fprintf(&b, "%s:%.6f:%.6f:%.6f|", id, pr.InputPerMTok, pr.CachedInputPerMTok, pr.OutputPerMTok)
		}
		return b.String()
	})

	priceRowsView := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = pricesKey.Get()
		prices := ed.ModelPrices()
		ids := slices.Sorted(maps.Keys(prices))
		rows := make([]core.Node, 0, len(ids)+1)
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         8,
				Padding:     core.Symmetric(6, 12),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Line,
			},
			Children: []core.Node{
				core.Text{Content: ed.T("settings.usage.priceModel"), Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), FontSize: 11, FontWeight: 600, Color: p.TextFaint}},
				core.Text{Content: ed.T("settings.usage.priceInput"), Style: core.Style{Width: core.Pt(84), FontSize: 11, FontWeight: 600, Color: p.TextFaint}},
				core.Text{Content: ed.T("settings.usage.priceCached"), Style: core.Style{Width: core.Pt(92), FontSize: 11, FontWeight: 600, Color: p.TextFaint}},
				core.Text{Content: ed.T("settings.usage.priceOutput"), Style: core.Style{Width: core.Pt(84), FontSize: 11, FontWeight: 600, Color: p.TextFaint}},
			},
		})
		for i, id := range ids {
			modelID := id
			pr := prices[modelID]
			var bottomBorder core.Points = 1
			if i == len(ids)-1 {
				bottomBorder = 0
			}
			rows = append(rows, core.View{
				TestID: "settings-usage-price-row-" + modelID,
				Role:   core.RoleButton,
				Label:  modelID,
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         8,
					Padding:     core.Symmetric(7, 12),
					Borders:     core.Edges{Bottom: bottomBorder},
					BorderColor: p.Line,
					Hover:       &core.Style{Background: specHoverOverlay(p)},
				},
				OnPress: func(core.PressEvent) {
					priceModelDraft.Set(modelID)
					priceInputDraft.Set(formatFloatInput(pr.InputPerMTok))
					priceCachedDraft.Set(formatFloatInput(pr.CachedInputPerMTok))
					priceOutputDraft.Set(formatFloatInput(pr.OutputPerMTok))
					priceErr.Set("")
				},
				Children: []core.Node{
					core.Text{Content: modelID, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 11.5, Color: p.TextPrimary}},
					core.Text{Content: formatUSD(pr.InputPerMTok), Style: core.Style{Width: core.Pt(84), FontFamily: core.FontMonospace, FontSize: 11.5, Color: p.TextSecondary}},
					core.Text{Content: formatUSD(pr.CachedInputPerMTok), Style: core.Style{Width: core.Pt(92), FontFamily: core.FontMonospace, FontSize: 11.5, Color: p.TextSecondary}},
					core.Text{Content: formatUSD(pr.OutputPerMTok), Style: core.Style{Width: core.Pt(84), FontFamily: core.FontMonospace, FontSize: 11.5, Color: p.TextSecondary}},
				},
			})
		}
		return core.View{
			TestID: "settings-usage-prices-table",
			Style: core.Style{
				CornerRadius: 10,
				Background:   p.Panel,
				BorderWidth:  1,
				BorderColor:  p.Line,
				Overflow:     core.Hidden,
			},
			Children: rows,
		}
	})

	priceEditorRow := core.View{
		TestID: "settings-usage-price-editor",
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignEnd,
			Gap:          8,
			Padding:      core.All(10),
			CornerRadius: 10,
			Background:   p.Raised,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4},
				Children: []core.Node{
					core.Text{Content: ed.T("settings.usage.priceModel"), Style: core.Style{FontSize: 11, Color: p.TextFaint}},
					ui.Input{
						TestID:      "settings-usage-price-model-input",
						Label:       ed.T("settings.usage.priceModel"),
						Placeholder: ed.T("settings.usage.priceModelPlaceholder"),
						Value:       priceModelDraft.Get,
						OnChange:    priceModelDraft.Set,
					},
				},
			},
			core.View{
				Style: core.Style{Width: core.Pt(84), Gap: 4},
				Children: []core.Node{
					core.Text{Content: ed.T("settings.usage.priceInput"), Style: core.Style{FontSize: 11, Color: p.TextFaint}},
					ui.Input{
						TestID:   "settings-usage-price-in-input",
						Label:    ed.T("settings.usage.priceInput"),
						Value:    priceInputDraft.Get,
						OnChange: priceInputDraft.Set,
						OnSubmit: func(string) { applyModelPrice() },
					},
				},
			},
			core.View{
				Style: core.Style{Width: core.Pt(84), Gap: 4},
				Children: []core.Node{
					core.Text{Content: ed.T("settings.usage.priceCached"), Style: core.Style{FontSize: 11, Color: p.TextFaint}},
					ui.Input{
						TestID:   "settings-usage-price-cached-input",
						Label:    ed.T("settings.usage.priceCached"),
						Value:    priceCachedDraft.Get,
						OnChange: priceCachedDraft.Set,
						OnSubmit: func(string) { applyModelPrice() },
					},
				},
			},
			core.View{
				Style: core.Style{Width: core.Pt(84), Gap: 4},
				Children: []core.Node{
					core.Text{Content: ed.T("settings.usage.priceOutput"), Style: core.Style{FontSize: 11, Color: p.TextFaint}},
					ui.Input{
						TestID:   "settings-usage-price-out-input",
						Label:    ed.T("settings.usage.priceOutput"),
						Value:    priceOutputDraft.Get,
						OnChange: priceOutputDraft.Set,
						OnSubmit: func(string) { applyModelPrice() },
					},
				},
			},
			settingsSpecButton(p, "settings-usage-price-save", ed.T("settings.usage.priceSave"), ed.T("settings.usage.priceSave"), true, nil, applyModelPrice),
			settingsSpecButton(p, "settings-usage-price-reset", ed.T("settings.usage.priceReset"), ed.T("settings.usage.priceReset"), false, nil, func() {
				if err := ed.ResetModelPrices(); err != nil {
					priceErr.Set(err.Error())
					return
				}
				priceErr.Set("")
			}),
		},
	}

	privacyCard := func(testID string, kind PrivacyContentKind, titleKey, helpKey string) core.Node {
		return core.View{
			TestID: testID + "-card",
			Style: core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(0),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          12,
				Padding:      core.Symmetric(12, 14),
				CornerRadius: 10,
				Background:   p.Raised,
				BorderWidth:  1,
				BorderColor:  p.LineRaised,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{
							Content: ed.T(titleKey),
							Style:   core.Style{FontSize: 12.5, FontWeight: 600, Color: p.TextPrimary},
						},
						core.Text{
							Content: ed.T(helpKey),
							Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
						},
					},
				},
				ui.Switch{
					TestID: testID,
					Label:  ed.T(titleKey),
					Size:   ui.SizeSmall,
					Checked: func() bool {
						_ = rev.Get()
						return ed.AgentPrivacy().Allows(kind)
					},
					OnChange: func(on bool) {
						ed.report(ed.SetAgentPrivacy(kind, on))
					},
				},
			},
		}
	}

	return ui.ScrollView{
		TestID: "settings-usage-page",
		Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 16, Padding: core.Edges{Bottom: 16}},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{weekCard, spendCard, keptCard, playtestsCard},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{
								Content: ed.T("settings.usage.capsHeading"),
								Style: core.Style{
									FontSize:      11,
									FontWeight:    600,
									LetterSpacing: 0.66,
									Color:         p.TextFaint,
								},
							},
							settingsPolicyBadge(p, ed, policyYouOnly),
						},
					},
					settingsRow(
						p,
						ed,
						"settings-usage-limit-row",
						ed.T("settings.usage.limitLabel"),
						ed.T("settings.usage.limitHelp"),
						limitControl,
						policyYouOnly,
						core.Show{
							When: func() bool { return limitErr.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "settings-usage-limit-error",
									ContentFunc: limitErr.Get,
									Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
								}
							},
						},
					),
					settingsRow(
						p,
						ed,
						"settings-usage-spend-limit-row",
						ed.T("settings.usage.spendLimitLabel"),
						ed.T("settings.usage.spendLimitHelp"),
						makeCapControl("settings-usage-spend-limit-input", "settings-usage-spend-limit-apply", ed.T("settings.usage.spendLimitLabel"), spendLimitDraft, applySpendLimit),
						policyYouOnly,
						core.Show{
							When: func() bool { return spendLimitErr.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "settings-usage-spend-limit-error",
									ContentFunc: spendLimitErr.Get,
									Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
								}
							},
						},
					),
					settingsRow(
						p,
						ed,
						"settings-usage-request-limit-row",
						ed.T("settings.usage.requestSpendLabel"),
						ed.T("settings.usage.requestSpendHelp"),
						makeCapControl("settings-usage-request-limit-input", "settings-usage-request-limit-apply", ed.T("settings.usage.requestSpendLabel"), reqSpendDraft, applyReqSpend),
						policyYouOnly,
						core.Show{
							When: func() bool { return reqSpendErr.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "settings-usage-request-limit-error",
									ContentFunc: reqSpendErr.Get,
									Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
								}
							},
						},
					),
					settingsRow(
						p,
						ed,
						"settings-usage-tool-limit-row",
						ed.T("settings.usage.toolLimitLabel"),
						ed.T("settings.usage.toolLimitHelp"),
						makeCapControl("settings-usage-tool-limit-input", "settings-usage-tool-limit-apply", ed.T("settings.usage.toolLimitLabel"), toolLimitDraft, applyToolLimit),
						policyYouOnly,
						core.Show{
							When: func() bool { return toolLimitErr.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "settings-usage-tool-limit-error",
									ContentFunc: toolLimitErr.Get,
									Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
								}
							},
						},
					),
					settingsRow(
						p,
						ed,
						"settings-usage-auto-daily-limit-row",
						ed.T("settings.usage.autoDailyLimitLabel"),
						ed.T("settings.usage.autoDailyLimitHelp"),
						makeCapControl("settings-usage-auto-daily-limit-input", "settings-usage-auto-daily-limit-apply", ed.T("settings.usage.autoDailyLimitLabel"), autoDailyDraft, applyAutoDaily),
						policyYouOnly,
						core.Show{
							When: func() bool { return autoDailyErr.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:      "settings-usage-auto-daily-limit-error",
									ContentFunc: autoDailyErr.Get,
									Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
								}
							},
						},
					),
					core.View{
						TestID: "settings-usage-prices-section",
						Style:  core.Style{Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									core.Text{
										Content: ed.T("settings.usage.pricesHeading"),
										Style: core.Style{
											FontSize:      11,
											FontWeight:    600,
											LetterSpacing: 0.66,
											Color:         p.TextFaint,
										},
									},
									settingsPolicyBadge(p, ed, policyYouOnly),
								},
							},
							core.Text{
								Content: ed.T("settings.usage.pricesNote"),
								Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
							},
							priceRowsView,
							priceEditorRow,
							core.Show{
								When: func() bool { return priceErr.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "settings-usage-price-error",
										ContentFunc: priceErr.Get,
										Style:       core.Style{FontSize: 11.5, Color: p.Removed.Fg},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									core.Text{
										Content: ed.T("settings.privacy.heading"),
										Style: core.Style{
											FontSize:      11,
											FontWeight:    600,
											LetterSpacing: 0.66,
											Color:         p.TextFaint,
										},
									},
									settingsPolicyBadge(p, ed, policyYouOnly),
								},
							},
							core.Text{
								Content: ed.T("settings.privacy.note"),
								Style:   core.Style{FontSize: 11.5, Color: p.TextFaint},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{
							privacyCard("settings-privacy-scene-switch", PrivacySceneAndData, "settings.privacy.sceneAndData", "settings.privacy.sceneAndDataHelp"),
							privacyCard("settings-privacy-viewport-switch", PrivacyViewportImages, "settings.privacy.viewportImages", "settings.privacy.viewportImagesHelp"),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{
							privacyCard("settings-privacy-go-switch", PrivacyGoSource, "settings.privacy.goSource", "settings.privacy.goSourceHelp"),
							privacyCard("settings-privacy-art-switch", PrivacyArtAndAudio, "settings.privacy.artAndAudio", "settings.privacy.artAndAudioHelp"),
						},
					},
				},
			},
		},
	}
}

func localizedAgentToolDesc(ed *Editor, t AgentToolInfo) string {
	desc := t.ShortDescription()
	switch desc {
	case "Run game check on the project":
		return ed.T("settings.tools.desc.gameCheck")
	case "Delete files":
		return ed.T("settings.tools.desc.deleteFiles")
	case "Headless runs with replays":
		return ed.T("settings.tools.desc.gamePlaytest")
	case "Add, move and change objects; reviewable":
		return ed.T("settings.tools.desc.sceneEdit")
	case "Read any scene, prefab or data file":
		return ed.T("settings.tools.desc.sceneRead")
	case "What you have selected":
		return ed.T("settings.tools.desc.selectionGet")
	case "A picture of the viewport":
		return ed.T("settings.tools.desc.viewportImage")
	default:
		return desc
	}
}

func localizedMCPServerTitle(ed *Editor, srv AgentMCPServer) string {
	title := srv.DisplayTitle()
	if title == "Running game · nsgo dev" {
		return ed.T("settings.tools.runningGameTitle")
	}
	return title
}

func localizedMCPServerDesc(ed *Editor, srv AgentMCPServer) string {
	if srv.Description == "inspect and drive the live game" {
		return ed.T("settings.tools.runningGameDesc")
	}
	return srv.Description
}
