package editor

import (
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// EnvironmentPanelView renders the docked Scene Environment settings panel (sky color/gradient/HDR,
// ambient & IBL intensity, distance & height fog, tonemapping, and exposure) while open.
func EnvironmentPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	open := func() bool {
		_ = rev.Get()
		return ed.EnvironmentPanelOpen() && ed.Doc != nil
	}
	return core.Show{
		When: open,
		Then: func(cx *core.Scope) core.Node {
			schema := core.NewMemo(cx, func() string {
				_ = rev.Get()
				return envPanelSchemaKey(ed)
			})
			return core.View{
				TestID: "environment-panel",
				Style: dockedStyle(cx, core.Style{
					Height:      core.Pt(250),
					Background:  colors.Inset(),
					Borders:     core.Edges{Top: 1},
					BorderColor: colors.Line(),
					Padding:     core.All(10),
					Gap:         8,
				}),
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            8,
						},
						Children: []core.Node{
							core.Text{
								TestID:  "environment-panel-title",
								Content: ed.T("envPanel.title"),
								Style: core.Style{
									FontSize:   13,
									FontWeight: 700,
									Color:      colors.Text(),
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									ui.Button{
										TestID:  "env-bake-probes",
										Text:    ed.T("envPanel.bakeProbes"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonPrimary,
										Disabled: func() bool {
											_ = rev.Get()
											return ed.Playing() || !ed.HasProbes3D()
										},
										OnPress: func() {
											_, err := ed.BakeAllProbes3D()
											ed.report(err)
										},
									},
									ui.Button{
										TestID:  "env-clear",
										Text:    ed.T("envPanel.reset"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonGhost,
										Disabled: func() bool {
											_ = rev.Get()
											return ed.Playing() || ed.Doc == nil || ed.Doc.Environment == nil
										},
										OnPress: func() {
											ed.report(ed.SetEnvironment(nil))
										},
									},
									ui.Button{
										TestID:  "env-close",
										Text:    ed.T("envPanel.close"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonGhost,
										OnPress: func() {
											ed.SetEnvironmentPanelOpen(false)
										},
									},
								},
							},
						},
					},
					ui.ScrollView{
						Style:        core.Style{FlexGrow: 1},
						EdgeColor:    colors.Inset,
						ContentStyle: core.Style{Gap: 10},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = schema.Get()
								return environmentPanelBody(cx, ed, rev)
							}),
						},
					},
				},
			}
		},
	}
}

func envPanelSchemaKey(ed *Editor) string {
	if ed == nil || ed.Doc == nil || ed.Doc.Environment == nil {
		return "none"
	}
	env := ed.Doc.Environment
	var b strings.Builder
	if env.Sky != nil {
		b.WriteString("sky:" + string(env.Sky.Kind))
	} else {
		b.WriteString("sky:none")
	}
	b.WriteByte('|')
	if env.Fog != nil {
		b.WriteString("fog:" + string(env.Fog.Mode))
		if env.Fog.HeightEnabled {
			b.WriteString(":h")
		}
	} else {
		b.WriteString("fog:off")
	}
	if env.Glow != nil {
		b.WriteString("|glow")
	}
	if env.SSAO != nil {
		b.WriteString("|ssao")
	}
	if env.SSR != nil && env.SSR.EffectiveEnabled() {
		b.WriteString("|ssr")
	}
	if env.AutoExposure != nil && env.AutoExposure.EffectiveEnabled() {
		b.WriteString("|ae")
	}
	if env.Adjustments != nil {
		b.WriteString("|adj")
	}
	if env.Lens != nil {
		b.WriteString("|lens")
	}
	return b.String()
}

func environmentPanelBody(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	disabled := func() bool {
		_ = rev.Get()
		return ed.Playing() || ed.Doc == nil
	}
	formatFloat := func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 32) }

	envCopy := func() *sceneformat.EnvironmentDoc {
		if ed.Doc != nil && ed.Doc.Environment != nil {
			return ed.Doc.Environment.Clone()
		}
		return &sceneformat.EnvironmentDoc{}
	}
	mutateEnv := func(fn func(e *sceneformat.EnvironmentDoc)) {
		next := envCopy()
		fn(next)
		ed.report(ed.SetEnvironment(next))
	}

	sectionTitle := func(title string) core.Node {
		return core.Text{
			Content: title,
			Style: core.Style{
				FontSize:   11,
				FontWeight: 700,
				Color:      colors.Muted(),
			},
		}
	}
	row := func(label string, ctrl core.Node) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{Width: core.Pt(92), FontSize: 12, Color: colors.Text()},
				},
				core.View{
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{ctrl},
				},
			},
		}
	}

	var curSky sceneformat.SkyKind
	var curFog sceneformat.FogMode
	var heightFog bool
	if ed.Doc != nil && ed.Doc.Environment != nil {
		if ed.Doc.Environment.Sky != nil {
			curSky = ed.Doc.Environment.Sky.Kind
		}
		if ed.Doc.Environment.Fog != nil {
			curFog = ed.Doc.Environment.Fog.Mode
			heightFog = ed.Doc.Environment.Fog.HeightEnabled
		}
	}

	skyChildren := []core.Node{
		sectionTitle(ed.T("envPanel.section.skyAmbient")),
		row(ed.T("envPanel.sky"), ui.Select[string]{
			TestID:   "env-sky-kind",
			Label:    ed.T("envPanel.skyKindLabel"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: "", Label: ed.T("envPanel.none")},
				{Value: string(sceneformat.SkyColor), Label: ed.T("envPanel.sky.color")},
				{Value: string(sceneformat.SkyGradient), Label: ed.T("envPanel.sky.gradient")},
				{Value: string(sceneformat.SkyProcedural), Label: ed.T("envPanel.sky.procedural")},
				{Value: string(sceneformat.SkyPhysical), Label: ed.T("envPanel.sky.physical")},
				{Value: string(sceneformat.SkyHDR), Label: ed.T("envPanel.sky.hdr")},
			},
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
					return string(ed.Doc.Environment.Sky.Kind)
				}
				return ""
			},
			OnChange: func(v string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					switch sceneformat.SkyKind(v) {
					case "":
						e.Sky = nil
					case sceneformat.SkyColor:
						e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#2b4263"}
					case sceneformat.SkyGradient:
						e.Sky = &sceneformat.SkyDoc{
							Kind:    sceneformat.SkyGradient,
							Zenith:  "#3d6194",
							Horizon: "#a8b8c7",
							Ground:  "#2b2b2e",
						}
					case sceneformat.SkyProcedural:
						e.Sky = &sceneformat.SkyDoc{
							Kind:         sceneformat.SkyProcedural,
							Top:          "#3d6194",
							Horizon:      "#a8b8c7",
							Ground:       "#2b2b2e",
							HorizonCurve: 0.15,
							SunDiskScale: 1,
						}
					case sceneformat.SkyPhysical:
						e.Sky = &sceneformat.SkyDoc{
							Kind:         sceneformat.SkyPhysical,
							SunDiskScale: 1,
							RadianceSize: 64,
						}
					case sceneformat.SkyHDR:
						hdrPath := "env/sky.hdr"
						if hdrs := ed.ProjectHDRs(); len(hdrs) > 0 {
							hdrPath = hdrs[0]
						}
						e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: hdrPath}
					}
				})
			},
		}),
	}

	switch curSky {
	case sceneformat.SkyColor:
		skyChildren = append(skyChildren, row(ed.T("envPanel.skyColor"), ui.Input{
			TestID:      "env-sky-color",
			Label:       ed.T("envPanel.skyColor"),
			Placeholder: "#2b4263",
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
					return ed.Doc.Environment.Sky.Color
				}
				return ""
			},
			OnSubmit: func(text string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Sky == nil {
						e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyColor}
					}
					e.Sky.Color = strings.TrimSpace(text)
				})
			},
		}))
	case sceneformat.SkyGradient:
		skyChildren = append(skyChildren,
			row(ed.T("envPanel.zenith"), ui.Input{
				TestID:      "env-sky-zenith",
				Label:       ed.T("envPanel.zenithLabel"),
				Placeholder: "#3d6194",
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Zenith
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky == nil {
							e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient}
						}
						e.Sky.Zenith = strings.TrimSpace(text)
					})
				},
			}),
			row(ed.T("envPanel.horizon"), ui.Input{
				TestID:      "env-sky-horizon",
				Label:       ed.T("envPanel.horizonLabel"),
				Placeholder: "#a8b8c7",
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Horizon
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky == nil {
							e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient}
						}
						e.Sky.Horizon = strings.TrimSpace(text)
					})
				},
			}),
			row(ed.T("envPanel.ground"), ui.Input{
				TestID:      "env-sky-ground",
				Label:       ed.T("envPanel.groundLabel"),
				Placeholder: "#2b2b2e",
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Ground
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky == nil {
							e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient}
						}
						e.Sky.Ground = strings.TrimSpace(text)
					})
				},
			}),
		)
	case sceneformat.SkyProcedural:
		skyChildren = append(skyChildren,
			row(ed.T("envPanel.sky.top"), ui.Input{
				TestID:      "env-sky-top",
				Label:       ed.T("envPanel.sky.top"),
				Placeholder: "#3d6194",
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Top
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky != nil {
							e.Sky.Top = strings.TrimSpace(text)
						}
					})
				},
			}),
			row(ed.T("envPanel.horizon"), ui.Input{
				TestID:      "env-sky-horizon",
				Label:       ed.T("envPanel.horizonLabel"),
				Placeholder: "#a8b8c7",
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Horizon
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky != nil {
							e.Sky.Horizon = strings.TrimSpace(text)
						}
					})
				},
			}),
			row(ed.T("envPanel.ground"), ui.Input{
				TestID:      "env-sky-ground",
				Label:       ed.T("envPanel.groundLabel"),
				Placeholder: "#2b2b2e",
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Ground
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky != nil {
							e.Sky.Ground = strings.TrimSpace(text)
						}
					})
				},
			}),
			row(ed.T("envPanel.sky.horizonCurve"), ui.NumberInput{
				TestID:   "env-sky-horizon-curve",
				Label:    ed.T("envPanel.sky.horizonCurve"),
				Min:      0,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return float64(ed.Doc.Environment.Sky.EffectiveHorizonCurve())
					}
					return 0.15
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky != nil {
							e.Sky.HorizonCurve = float32(v)
						}
					})
				},
			}),
		)
	case sceneformat.SkyPhysical:
		skyChildren = append(skyChildren,
			row(ed.T("envPanel.sky.update"), ui.Select[string]{
				TestID:   "env-sky-update",
				Label:    ed.T("envPanel.sky.update"),
				Disabled: disabled,
				Options: []ui.Option[string]{
					{Value: "", Label: "automatic"},
					{Value: "incremental", Label: "incremental"},
					{Value: "everyFrame", Label: "everyFrame"},
				},
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
						return ed.Doc.Environment.Sky.Update
					}
					return ""
				},
				OnChange: func(v string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Sky != nil {
							e.Sky.Update = v
						}
					})
				},
			}),
		)
	case sceneformat.SkyHDR:
		skyChildren = append(skyChildren, row(ed.T("envPanel.hdrPath"), ui.Input{
			TestID:      "env-sky-hdr",
			Label:       ed.T("envPanel.hdrPathLabel"),
			Placeholder: ed.T("envPanel.hdrPathPlaceholder"),
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
					return ed.Doc.Environment.Sky.HDR
				}
				return ""
			},
			OnSubmit: func(text string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Sky == nil {
						e.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR}
					}
					e.Sky.HDR = strings.TrimSpace(text)
				})
			},
		}))
	}
	if curSky == sceneformat.SkyProcedural || curSky == sceneformat.SkyPhysical {
		skyChildren = append(skyChildren, row(ed.T("envPanel.sky.sunDiskScale"), ui.NumberInput{
			TestID:   "env-sky-sun-disk",
			Label:    ed.T("envPanel.sky.sunDiskScale"),
			Min:      0,
			Step:     0.25,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
					return float64(ed.Doc.Environment.Sky.SunDiskScale)
				}
				return 0
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Sky != nil {
						e.Sky.SunDiskScale = float32(v)
					}
				})
			},
		}))
	}
	if curSky == sceneformat.SkyHDR || curSky == sceneformat.SkyProcedural || curSky == sceneformat.SkyPhysical {
		skyChildren = append(skyChildren, row(ed.T("envPanel.sky.radianceSize"), ui.NumberInput{
			TestID:   "env-sky-radiance-size",
			Label:    ed.T("envPanel.sky.radianceSize"),
			Min:      0,
			Max:      2048,
			Step:     16,
			Format:   func(v float64) string { return strconv.Itoa(int(math.Round(v))) },
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
					return float64(ed.Doc.Environment.Sky.RadianceSize)
				}
				return 0
			},
			OnChange: func(v float64) {
				n := int(math.Round(v))
				if n < 0 {
					n = 0
				}
				if n > 0 && n < 16 {
					n = 16
				}
				if n > 2048 {
					n = 2048
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Sky != nil {
						e.Sky.RadianceSize = uint32(n)
					}
				})
			},
		}))
	}
	if curSky != "" && curSky != sceneformat.SkyColor {
		skyChildren = append(skyChildren, row(ed.T("envPanel.sky.rotationY"), ui.NumberInput{
			TestID:   "env-sky-rot-y",
			Label:    ed.T("envPanel.sky.rotationY"),
			Step:     5,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Sky != nil {
					return math.Round(float64(ed.Doc.Environment.Sky.Rotation[1])*180/math.Pi*10) / 10
				}
				return 0
			},
			OnChange: func(v float64) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Sky != nil {
						e.Sky.Rotation[1] = float32(v * math.Pi / 180)
					}
				})
			},
		}))
	}

	skyChildren = append(skyChildren,
		row(ed.T("envPanel.ambientColor"), ui.Input{
			TestID:      "env-ambient-color",
			Label:       ed.T("envPanel.ambientColor"),
			Placeholder: "#ffffff",
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil {
					return ed.Doc.Environment.AmbientColor
				}
				return ""
			},
			OnSubmit: func(text string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					e.AmbientColor = strings.TrimSpace(text)
				})
			},
		}),
		row(ed.T("envPanel.ambient"), ui.NumberInput{
			TestID:   "env-ambient-intensity",
			Label:    ed.T("envPanel.ambientIntensityLabel"),
			Min:      0,
			Step:     0.05,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil {
					return float64(ed.Doc.Environment.EffectiveAmbientIntensity())
				}
				return 0.25
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					e.AmbientIntensity = sceneformat.Float32(float32(v))
				})
			},
		}),
		row(ed.T("envPanel.ibl"), ui.NumberInput{
			TestID:   "env-ibl-intensity",
			Label:    ed.T("envPanel.iblIntensityLabel"),
			Min:      0,
			Step:     0.1,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil {
					return float64(ed.Doc.Environment.EffectiveIBLIntensity())
				}
				return 0
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					e.IBLIntensity = sceneformat.Float32(float32(v))
				})
			},
		}),
	)

	fogChildren := []core.Node{
		sectionTitle(ed.T("envPanel.section.fog")),
		row(ed.T("envPanel.fogMode"), ui.Select[string]{
			TestID:   "env-fog-mode",
			Label:    ed.T("envPanel.fogModeLabel"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: string(sceneformat.FogOff), Label: ed.T("envPanel.fog.off")},
				{Value: string(sceneformat.FogLinear), Label: ed.T("envPanel.fog.linear")},
				{Value: string(sceneformat.FogExp), Label: ed.T("envPanel.fog.exp")},
				{Value: string(sceneformat.FogExp2), Label: ed.T("envPanel.fog.exp2")},
			},
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil && ed.Doc.Environment.Fog.Mode != "" {
					return string(ed.Doc.Environment.Fog.Mode)
				}
				return string(sceneformat.FogOff)
			},
			OnChange: func(v string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					mode := sceneformat.FogMode(v)
					if mode == sceneformat.FogOff && (e.Fog == nil || !e.Fog.HeightEnabled) {
						e.Fog = nil
						return
					}
					if e.Fog == nil {
						e.Fog = &sceneformat.FogDoc{Color: "#9eb3c7"}
					}
					e.Fog.Mode = mode
					if mode == sceneformat.FogLinear && e.Fog.End <= e.Fog.Start {
						e.Fog.Start = 10
						e.Fog.End = 60
					}
					if (mode == sceneformat.FogExp || mode == sceneformat.FogExp2) && e.Fog.Density <= 0 {
						e.Fog.Density = 0.04
					}
				})
			},
		}),
	}

	if curFog != "" && curFog != sceneformat.FogOff || heightFog {
		fogChildren = append(fogChildren, row(ed.T("envPanel.fogColor"), ui.Input{
			TestID:      "env-fog-color",
			Label:       ed.T("envPanel.fogColor"),
			Placeholder: "#9eb3c7",
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
					return ed.Doc.Environment.Fog.Color
				}
				return ""
			},
			OnSubmit: func(text string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Fog == nil {
						e.Fog = &sceneformat.FogDoc{}
					}
					e.Fog.Color = strings.TrimSpace(text)
				})
			},
		}))
	}
	if curFog == sceneformat.FogLinear {
		fogChildren = append(fogChildren,
			row(ed.T("envPanel.fogStart"), ui.NumberInput{
				TestID:   "env-fog-start",
				Label:    ed.T("envPanel.fogStartLabel"),
				Min:      0,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
						return float64(ed.Doc.Environment.Fog.Start)
					}
					return 0
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Fog == nil {
							e.Fog = &sceneformat.FogDoc{Mode: sceneformat.FogLinear}
						}
						e.Fog.Start = float32(v)
						if e.Fog.End < e.Fog.Start {
							e.Fog.End = e.Fog.Start
						}
					})
				},
			}),
			row(ed.T("envPanel.fogEnd"), ui.NumberInput{
				TestID:   "env-fog-end",
				Label:    ed.T("envPanel.fogEndLabel"),
				Min:      0,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
						return float64(ed.Doc.Environment.Fog.End)
					}
					return 60
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Fog == nil {
							e.Fog = &sceneformat.FogDoc{Mode: sceneformat.FogLinear}
						}
						e.Fog.End = float32(v)
						if e.Fog.End < e.Fog.Start {
							e.Fog.Start = e.Fog.End
						}
					})
				},
			}),
		)
	} else if curFog == sceneformat.FogExp || curFog == sceneformat.FogExp2 {
		fogChildren = append(fogChildren, row(ed.T("envPanel.fogDensity"), ui.NumberInput{
			TestID:   "env-fog-density",
			Label:    ed.T("envPanel.fogDensityLabel"),
			Min:      0,
			Step:     0.005,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
					return float64(ed.Doc.Environment.Fog.Density)
				}
				return 0.04
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Fog == nil {
						e.Fog = &sceneformat.FogDoc{Mode: curFog}
					}
					e.Fog.Density = float32(v)
				})
			},
		}))
	}

	fogChildren = append(fogChildren, row(ed.T("envPanel.heightFog"), SpecSwitch{
		TestID:   "env-fog-height",
		Label:    ed.T("envPanel.heightFog"),
		Disabled: disabled,
		Checked: func() bool {
			_ = rev.Get()
			return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil && ed.Doc.Environment.Fog.HeightEnabled
		},
		OnChange: func(on bool) {
			mutateEnv(func(e *sceneformat.EnvironmentDoc) {
				if e.Fog == nil {
					if !on {
						return
					}
					e.Fog = &sceneformat.FogDoc{Mode: sceneformat.FogOff, Color: "#9eb3c7"}
				}
				e.Fog.HeightEnabled = on
				if on && e.Fog.HeightDensity <= 0 {
					e.Fog.HeightFalloff = 0.25
					e.Fog.HeightDensity = 0.05
				}
			})
		},
	}))
	if curFog != sceneformat.FogOff || heightFog {
		fogChildren = append(fogChildren, row(ed.T("envPanel.fog.maxOpacity"), ui.NumberInput{
			TestID:   "env-fog-max-opacity",
			Label:    ed.T("envPanel.fog.maxOpacity"),
			Min:      0.01,
			Max:      1,
			Step:     0.05,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
					return float64(ed.Doc.Environment.Fog.EffectiveMaxOpacity())
				}
				return 1
			},
			OnChange: func(v float64) {
				if v <= 0 {
					v = 0.01
				}
				if v > 1 {
					v = 1
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if e.Fog == nil {
						e.Fog = &sceneformat.FogDoc{Mode: curFog}
					}
					e.Fog.MaxOpacity = sceneformat.Float32(float32(v))
				})
			},
		}))
	}
	if heightFog {
		fogChildren = append(fogChildren,
			row(ed.T("envPanel.fog.heightBase"), ui.NumberInput{
				TestID:   "env-fog-height-base",
				Label:    ed.T("envPanel.fog.heightBase"),
				Step:     0.5,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
						return float64(ed.Doc.Environment.Fog.HeightBase)
					}
					return 0
				},
				OnChange: func(v float64) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Fog != nil {
							e.Fog.HeightBase = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.fog.heightFalloff"), ui.NumberInput{
				TestID:   "env-fog-height-falloff",
				Label:    ed.T("envPanel.fog.heightFalloff"),
				Min:      0,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
						return float64(ed.Doc.Environment.Fog.HeightFalloff)
					}
					return 0.25
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Fog != nil {
							e.Fog.HeightFalloff = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.fog.heightDensity"), ui.NumberInput{
				TestID:   "env-fog-height-density",
				Label:    ed.T("envPanel.fog.heightDensity"),
				Min:      0,
				Step:     0.01,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Fog != nil {
						return float64(ed.Doc.Environment.Fog.HeightDensity)
					}
					return 0.05
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Fog != nil {
							e.Fog.HeightDensity = float32(v)
						}
					})
				},
			}),
		)
	}

	postChildren := []core.Node{
		sectionTitle(ed.T("envPanel.section.tonemapping")),
		row(ed.T("envPanel.tonemapOperator"), ui.Select[string]{
			TestID:   "env-tonemapping",
			Label:    ed.T("envPanel.tonemapOperatorLabel"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: string(sceneformat.TonemapNone), Label: ed.T("envPanel.none")},
				{Value: string(sceneformat.TonemapReinhard), Label: ed.T("envPanel.tonemap.reinhard")},
				{Value: string(sceneformat.TonemapACES), Label: ed.T("envPanel.tonemap.aces")},
				{Value: string(sceneformat.TonemapNeutral), Label: ed.T("envPanel.tonemap.neutral")},
				{Value: string(sceneformat.TonemapAgX), Label: ed.T("envPanel.tonemap.agx")},
			},
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil {
					return string(ed.Doc.Environment.EffectiveTonemapping())
				}
				return string(sceneformat.TonemapNone)
			},
			OnChange: func(v string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					e.Tonemapping = sceneformat.TonemapMode(v)
				})
			},
		}),
		row(ed.T("envPanel.exposure"), ui.NumberInput{
			TestID:   "env-exposure",
			Label:    ed.T("envPanel.exposure"),
			Min:      0,
			Step:     0.1,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil {
					return float64(ed.Doc.Environment.EffectiveExposure())
				}
				return 1
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					e.Exposure = sceneformat.Float32(float32(v))
				})
			},
		}),
		row(ed.T("envPanel.antialiasing"), ui.Select[string]{
			TestID:   "env-antialiasing",
			Label:    ed.T("envPanel.antialiasing"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: "", Label: ed.T("envPanel.none")},
				{Value: "fxaa", Label: "FXAA"},
				{Value: "msaa2x", Label: "MSAA 2x"},
				{Value: "msaa4x", Label: "MSAA 4x"},
			},
			Value: func() string {
				_ = rev.Get()
				if ed.Doc != nil && ed.Doc.Environment != nil {
					return ed.Doc.Environment.Antialiasing
				}
				return ""
			},
			OnChange: func(v string) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					e.Antialiasing = v
				})
			},
		}),
	}

	// Post-processing effects column: Glow (Bloom), SSAO, SSR, AutoExposure.
	hasGlow := ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Glow != nil
	hasSSAO := ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSAO != nil
	hasSSR := ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSR != nil && ed.Doc.Environment.SSR.EffectiveEnabled()
	hasAE := ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.AutoExposure != nil && ed.Doc.Environment.AutoExposure.EffectiveEnabled()
	hasAdj := ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Adjustments != nil
	hasLens := ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Lens != nil

	fxChildren := []core.Node{
		sectionTitle(ed.T("envPanel.section.postfx")),
		row(ed.T("envPanel.glow"), SpecSwitch{
			TestID:   "env-glow-enabled",
			Label:    ed.T("envPanel.glow"),
			Disabled: disabled,
			Checked: func() bool {
				_ = rev.Get()
				return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Glow != nil
			},
			OnChange: func(on bool) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if on {
						e.Glow = &sceneformat.GlowDoc{
							Intensity: sceneformat.Float32(0.6),
							Threshold: sceneformat.Float32(0.8),
							SoftKnee:  sceneformat.Float32(0.5),
							Radius:    2,
						}
					} else {
						e.Glow = nil
					}
				})
			},
		}),
	}
	if hasGlow {
		fxChildren = append(fxChildren,
			row(ed.T("envPanel.glow.intensity"), ui.NumberInput{
				TestID:   "env-glow-intensity",
				Label:    ed.T("envPanel.glow.intensity"),
				Min:      0,
				Step:     0.1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Glow != nil && ed.Doc.Environment.Glow.Intensity != nil {
						return float64(*ed.Doc.Environment.Glow.Intensity)
					}
					return 0.6
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Glow == nil {
							e.Glow = &sceneformat.GlowDoc{}
						}
						e.Glow.Intensity = sceneformat.Float32(float32(v))
					})
				},
			}),
			row(ed.T("envPanel.glow.threshold"), ui.NumberInput{
				TestID:   "env-glow-threshold",
				Label:    ed.T("envPanel.glow.threshold"),
				Min:      0,
				Step:     0.1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Glow != nil && ed.Doc.Environment.Glow.Threshold != nil {
						return float64(*ed.Doc.Environment.Glow.Threshold)
					}
					return 0.8
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Glow == nil {
							e.Glow = &sceneformat.GlowDoc{}
						}
						e.Glow.Threshold = sceneformat.Float32(float32(v))
					})
				},
			}),
			row(ed.T("envPanel.glow.halfRes"), SpecSwitch{
				TestID:   "env-glow-halfres",
				Label:    ed.T("envPanel.glow.halfRes"),
				Disabled: disabled,
				Checked: func() bool {
					_ = rev.Get()
					return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Glow != nil && ed.Doc.Environment.Glow.HalfRes
				},
				OnChange: func(on bool) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Glow != nil {
							e.Glow.HalfRes = on
						}
					})
				},
			}),
		)
	}
	fxChildren = append(fxChildren, row(ed.T("envPanel.ssao"), SpecSwitch{
		TestID:   "env-ssao-enabled",
		Label:    ed.T("envPanel.ssao"),
		Disabled: disabled,
		Checked: func() bool {
			_ = rev.Get()
			return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSAO != nil
		},
		OnChange: func(on bool) {
			mutateEnv(func(e *sceneformat.EnvironmentDoc) {
				if on {
					e.SSAO = &sceneformat.SSAODoc{Radius: 0.6, Intensity: 1.2, Samples: 12}
				} else {
					e.SSAO = nil
				}
			})
		},
	}))
	if hasSSAO {
		fxChildren = append(fxChildren,
			row(ed.T("envPanel.ssao.radius"), ui.NumberInput{
				TestID:   "env-ssao-radius",
				Label:    ed.T("envPanel.ssao.radius"),
				Min:      0,
				Step:     0.1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSAO != nil && ed.Doc.Environment.SSAO.Radius > 0 {
						return float64(ed.Doc.Environment.SSAO.Radius)
					}
					return 0.6
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.SSAO != nil {
							e.SSAO.Radius = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.ssao.intensity"), ui.NumberInput{
				TestID:   "env-ssao-intensity",
				Label:    ed.T("envPanel.ssao.intensity"),
				Min:      0,
				Max:      4,
				Step:     0.1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSAO != nil && ed.Doc.Environment.SSAO.Intensity > 0 {
						return float64(ed.Doc.Environment.SSAO.Intensity)
					}
					return 1.2
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					if v > 4 {
						v = 4
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.SSAO != nil {
							e.SSAO.Intensity = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.ssao.samples"), ui.NumberInput{
				TestID:   "env-ssao-samples",
				Label:    ed.T("envPanel.ssao.samples"),
				Min:      4,
				Max:      16,
				Step:     2,
				Format:   func(v float64) string { return strconv.Itoa(int(math.Round(v))) },
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSAO != nil && ed.Doc.Environment.SSAO.Samples > 0 {
						return float64(ed.Doc.Environment.SSAO.Samples)
					}
					return 12
				},
				OnChange: func(v float64) {
					n := int(math.Round(v))
					if n < 4 {
						n = 4
					}
					if n > 16 {
						n = 16
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.SSAO != nil {
							e.SSAO.Samples = n
						}
					})
				},
			}),
		)
	}
	fxChildren = append(fxChildren, row(ed.T("envPanel.ssr"), SpecSwitch{
		TestID:   "env-ssr-enabled",
		Label:    ed.T("envPanel.ssr"),
		Disabled: disabled,
		Checked: func() bool {
			_ = rev.Get()
			return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSR != nil && ed.Doc.Environment.SSR.EffectiveEnabled()
		},
		OnChange: func(on bool) {
			mutateEnv(func(e *sceneformat.EnvironmentDoc) {
				if on {
					t := true
					e.SSR = &sceneformat.SSRDoc{Enabled: &t, MaxSteps: 32, RoughnessCutoff: sceneformat.Float32(0.5)}
				} else {
					e.SSR = nil
				}
			})
		},
	}))
	if hasSSR {
		fxChildren = append(fxChildren,
			row(ed.T("envPanel.ssr.maxSteps"), ui.NumberInput{
				TestID:   "env-ssr-max-steps",
				Label:    ed.T("envPanel.ssr.maxSteps"),
				Min:      4,
				Max:      128,
				Step:     4,
				Format:   func(v float64) string { return strconv.Itoa(int(math.Round(v))) },
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSR != nil {
						return float64(ed.Doc.Environment.SSR.EffectiveMaxSteps())
					}
					return 32
				},
				OnChange: func(v float64) {
					n := int(math.Round(v))
					if n < 4 {
						n = 4
					}
					if n > 128 {
						n = 128
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.SSR != nil {
							e.SSR.MaxSteps = n
						}
					})
				},
			}),
			row(ed.T("envPanel.ssr.roughnessCutoff"), ui.NumberInput{
				TestID:   "env-ssr-roughness",
				Label:    ed.T("envPanel.ssr.roughnessCutoff"),
				Min:      0,
				Max:      1,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.SSR != nil {
						return float64(ed.Doc.Environment.SSR.EffectiveRoughnessCutoff())
					}
					return 0.5
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					if v > 1 {
						v = 1
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.SSR != nil {
							e.SSR.RoughnessCutoff = sceneformat.Float32(float32(v))
						}
					})
				},
			}),
		)
	}
	fxChildren = append(fxChildren, row(ed.T("envPanel.autoExposure"), SpecSwitch{
		TestID:   "env-autoexp-enabled",
		Label:    ed.T("envPanel.autoExposure"),
		Disabled: disabled,
		Checked: func() bool {
			_ = rev.Get()
			return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.AutoExposure != nil && ed.Doc.Environment.AutoExposure.EffectiveEnabled()
		},
		OnChange: func(on bool) {
			mutateEnv(func(e *sceneformat.EnvironmentDoc) {
				if on {
					t := true
					e.AutoExposure = &sceneformat.AutoExposureDoc{Enabled: &t, MinEV: -4, MaxEV: 4, Speed: 2, Scale: 1}
				} else {
					e.AutoExposure = nil
				}
			})
		},
	}))
	if hasAE {
		fxChildren = append(fxChildren,
			row(ed.T("envPanel.autoExposure.minEV"), ui.NumberInput{
				TestID:   "env-autoexp-min",
				Label:    ed.T("envPanel.autoExposure.minEV"),
				Step:     0.5,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.AutoExposure != nil {
						lo, _ := ed.Doc.Environment.AutoExposure.EffectiveEVRange()
						return float64(lo)
					}
					return -4
				},
				OnChange: func(v float64) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.AutoExposure != nil {
							_, hi := e.AutoExposure.EffectiveEVRange()
							if float32(v) > hi {
								v = float64(hi)
							}
							e.AutoExposure.MinEV = float32(v)
							e.AutoExposure.MaxEV = hi
						}
					})
				},
			}),
			row(ed.T("envPanel.autoExposure.maxEV"), ui.NumberInput{
				TestID:   "env-autoexp-max",
				Label:    ed.T("envPanel.autoExposure.maxEV"),
				Step:     0.5,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.AutoExposure != nil {
						_, hi := ed.Doc.Environment.AutoExposure.EffectiveEVRange()
						return float64(hi)
					}
					return 4
				},
				OnChange: func(v float64) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.AutoExposure != nil {
							lo, _ := e.AutoExposure.EffectiveEVRange()
							if float32(v) < lo {
								v = float64(lo)
							}
							e.AutoExposure.MinEV = lo
							e.AutoExposure.MaxEV = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.autoExposure.speed"), ui.NumberInput{
				TestID:   "env-autoexp-speed",
				Label:    ed.T("envPanel.autoExposure.speed"),
				Min:      0,
				Step:     0.25,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.AutoExposure != nil {
						return float64(ed.Doc.Environment.AutoExposure.EffectiveSpeed())
					}
					return 2
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.AutoExposure != nil {
							e.AutoExposure.Speed = float32(v)
						}
					})
				},
			}),
		)
	}

	// Color Grading & Lens column
	gradeChildren := []core.Node{
		sectionTitle(ed.T("envPanel.section.grading")),
		row(ed.T("envPanel.adjustments"), SpecSwitch{
			TestID:   "env-adj-enabled",
			Label:    ed.T("envPanel.adjustments"),
			Disabled: disabled,
			Checked: func() bool {
				_ = rev.Get()
				return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Adjustments != nil
			},
			OnChange: func(on bool) {
				mutateEnv(func(e *sceneformat.EnvironmentDoc) {
					if on {
						e.Adjustments = &sceneformat.ColorAdjustDoc{Brightness: 1, Contrast: 1, Saturation: 1}
					} else {
						e.Adjustments = nil
					}
				})
			},
		}),
	}
	if hasAdj {
		gradeChildren = append(gradeChildren,
			row(ed.T("envPanel.adjustments.brightness"), ui.NumberInput{
				TestID:   "env-adj-brightness",
				Label:    ed.T("envPanel.adjustments.brightness"),
				Min:      0,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Adjustments != nil {
						return float64(ed.Doc.Environment.Adjustments.EffectiveBrightness())
					}
					return 1
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Adjustments != nil {
							e.Adjustments.Brightness = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.adjustments.contrast"), ui.NumberInput{
				TestID:   "env-adj-contrast",
				Label:    ed.T("envPanel.adjustments.contrast"),
				Min:      0,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Adjustments != nil {
						return float64(ed.Doc.Environment.Adjustments.EffectiveContrast())
					}
					return 1
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Adjustments != nil {
							e.Adjustments.Contrast = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.adjustments.saturation"), ui.NumberInput{
				TestID:   "env-adj-saturation",
				Label:    ed.T("envPanel.adjustments.saturation"),
				Min:      0,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Adjustments != nil {
						return float64(ed.Doc.Environment.Adjustments.EffectiveSaturation())
					}
					return 1
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Adjustments != nil {
							e.Adjustments.Saturation = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.adjustments.lut"), ui.Input{
				TestID:      "env-adj-lut",
				Label:       ed.T("envPanel.adjustments.lut"),
				Placeholder: ed.T("envPanel.adjustments.lutPlaceholder"),
				Disabled:    disabled,
				Value: func() string {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Adjustments != nil {
						return ed.Doc.Environment.Adjustments.LUT
					}
					return ""
				},
				OnSubmit: func(text string) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Adjustments != nil {
							e.Adjustments.LUT = strings.TrimSpace(text)
						}
					})
				},
			}),
		)
	}
	gradeChildren = append(gradeChildren, row(ed.T("envPanel.lens"), SpecSwitch{
		TestID:   "env-lens-enabled",
		Label:    ed.T("envPanel.lens"),
		Disabled: disabled,
		Checked: func() bool {
			_ = rev.Get()
			return ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Lens != nil
		},
		OnChange: func(on bool) {
			mutateEnv(func(e *sceneformat.EnvironmentDoc) {
				if on {
					e.Lens = &sceneformat.LensDoc{
						Vignette: &sceneformat.LensVignetteDoc{Strength: 0.25},
					}
				} else {
					e.Lens = nil
				}
			})
		},
	}))
	if hasLens {
		gradeChildren = append(gradeChildren,
			row(ed.T("envPanel.lens.ca"), ui.NumberInput{
				TestID:   "env-lens-ca",
				Label:    ed.T("envPanel.lens.ca"),
				Step:     0.002,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Lens != nil {
						return float64(ed.Doc.Environment.Lens.ChromaticAberration)
					}
					return 0
				},
				OnChange: func(v float64) {
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Lens != nil {
							e.Lens.ChromaticAberration = float32(v)
						}
					})
				},
			}),
			row(ed.T("envPanel.lens.vignette"), ui.NumberInput{
				TestID:   "env-lens-vignette",
				Label:    ed.T("envPanel.lens.vignette"),
				Min:      0,
				Max:      1,
				Step:     0.05,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Lens != nil && ed.Doc.Environment.Lens.Vignette != nil {
						return float64(ed.Doc.Environment.Lens.Vignette.Strength)
					}
					return 0
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					if v > 1 {
						v = 1
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Lens != nil {
							if v == 0 {
								e.Lens.Vignette = nil
							} else {
								if e.Lens.Vignette == nil {
									e.Lens.Vignette = &sceneformat.LensVignetteDoc{}
								}
								e.Lens.Vignette.Strength = float32(v)
							}
						}
					})
				},
			}),
			row(ed.T("envPanel.lens.grain"), ui.NumberInput{
				TestID:   "env-lens-grain",
				Label:    ed.T("envPanel.lens.grain"),
				Min:      0,
				Max:      1,
				Step:     0.02,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.Environment != nil && ed.Doc.Environment.Lens != nil && ed.Doc.Environment.Lens.Grain != nil {
						return float64(ed.Doc.Environment.Lens.Grain.Strength)
					}
					return 0
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					if v > 1 {
						v = 1
					}
					mutateEnv(func(e *sceneformat.EnvironmentDoc) {
						if e.Lens != nil {
							if v == 0 {
								e.Lens.Grain = nil
							} else {
								if e.Lens.Grain == nil {
									e.Lens.Grain = &sceneformat.FilmGrainDoc{}
								}
								e.Lens.Grain.Strength = float32(v)
							}
						}
					})
				},
			}),
		)
	}

	colStyle := core.Style{FlexGrow: 1, MinWidth: core.Pt(220), Gap: 6}
	return core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 16},
		Children: []core.Node{
			core.View{Style: colStyle, Children: skyChildren},
			core.View{Style: colStyle, Children: fogChildren},
			core.View{Style: colStyle, Children: postChildren},
			core.View{Style: colStyle, Children: fxChildren},
			core.View{Style: colStyle, Children: gradeChildren},
		},
	}
}

// light3DInspectorFields returns the inspector rows for objID's 3D light component.
func light3DInspectorFields(ed *Editor, rev *core.Signal[uint64], objID string, disabled func() bool, fieldRow func(string, core.Node) core.Node) []core.Node {
	obj, _ := ed.FindResolvedObject(objID)
	if obj == nil || obj.Light == nil {
		return []core.Node{
			ui.Button{
				TestID:   "inspector-light-add",
				Text:     ed.T("envPanel.light.add"),
				Size:     ui.SizeSmall,
				Variant:  ui.ButtonOutline,
				Disabled: disabled,
				OnPress: func() {
					ed.report(ed.SetObjectLight(objID, &sceneformat.LightDoc{
						Kind:      sceneformat.LightPoint,
						Color:     "#ffffff",
						Intensity: sceneformat.Float32(5),
						Range:     10,
					}))
				},
			},
		}
	}
	formatFloat := func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 32) }
	mutate := func(fn func(l *sceneformat.LightDoc)) {
		o, _ := ed.FindResolvedObject(objID)
		if o == nil || o.Light == nil {
			return
		}
		next := o.Light.Clone()
		fn(next)
		ed.report(ed.SetObjectLight(objID, next))
	}

	rows := []core.Node{
		fieldRow(ed.T("envPanel.light.kind"), ui.Select[string]{
			TestID:   "inspector-light-kind",
			Label:    ed.T("envPanel.light.kindLabel"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: string(sceneformat.LightDirectional), Label: ed.T("envPanel.light.directional")},
				{Value: string(sceneformat.LightPoint), Label: ed.T("envPanel.light.point")},
				{Value: string(sceneformat.LightSpot), Label: ed.T("envPanel.light.spot")},
				{Value: string(sceneformat.LightArea), Label: ed.T("envPanel.light.area")},
			},
			Value: func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
					return string(o.Light.Kind)
				}
				return ""
			},
			OnChange: func(v string) {
				mutate(func(l *sceneformat.LightDoc) {
					l.Kind = sceneformat.LightKind(v)
					switch l.Kind {
					case sceneformat.LightDirectional:
						l.Range = 0
						l.Radius = 0
						l.Spread = nil
						l.Portal = false
						l.Size = [2]float32{}
						l.Shape = ""
						l.InnerCone = 0
						l.OuterCone = nil
						l.Projector = ""
					case sceneformat.LightPoint:
						l.Angle = 0
						l.Spread = nil
						l.Portal = false
						l.Size = [2]float32{}
						l.Shape = ""
						l.InnerCone = 0
						l.OuterCone = nil
						l.Projector = ""
						if l.Range <= 0 {
							l.Range = 10
						}
					case sceneformat.LightSpot:
						l.Angle = 0
						l.Spread = nil
						l.Portal = false
						l.Size = [2]float32{}
						l.Shape = ""
						if l.Range <= 0 {
							l.Range = 12
						}
						if l.OuterCone == nil {
							l.OuterCone = sceneformat.Float32(30)
						}
						if l.InnerCone > *l.OuterCone {
							l.InnerCone = *l.OuterCone
						}
					case sceneformat.LightArea:
						l.Angle = 0
						l.Radius = 0
						l.InnerCone = 0
						l.OuterCone = nil
						l.Projector = ""
						l.Shadows = false
						if l.Bake == "static" {
							l.Bake = ""
						}
						if l.Size[0] <= 0 {
							l.Size[0] = 2
						}
						if l.Size[1] <= 0 {
							l.Size[1] = 1
						}
					}
				})
			},
		}),
		fieldRow(ed.T("envPanel.light.color"), ui.Input{
			TestID:      "inspector-light-color",
			Label:       ed.T("envPanel.light.colorLabel"),
			Placeholder: "#ffffff",
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
					return o.Light.Color
				}
				return ""
			},
			OnSubmit: func(text string) {
				mutate(func(l *sceneformat.LightDoc) {
					// A typed CSS color replaces ColorLinear: the two are mutually exclusive and ColorLinear would otherwise take precedence.
					l.Color = strings.TrimSpace(text)
					l.ColorLinear = nil
				})
			},
		}),
		fieldRow(ed.T("envPanel.light.intensity"), ui.NumberInput{
			TestID:   "inspector-light-intensity",
			Label:    ed.T("envPanel.light.intensityLabel"),
			Min:      0,
			Step:     0.25,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
					return float64(o.Light.EffectiveIntensity())
				}
				return 1
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutate(func(l *sceneformat.LightDoc) { l.Intensity = sceneformat.Float32(float32(v)) })
			},
		}),
	}
	if obj.Light.Kind == sceneformat.LightPoint || obj.Light.Kind == sceneformat.LightSpot || obj.Light.Kind == sceneformat.LightArea {
		rows = append(rows, fieldRow(ed.T("envPanel.light.range"), ui.NumberInput{
			TestID:   "inspector-light-range",
			Label:    ed.T("envPanel.light.rangeLabel"),
			Min:      0,
			Step:     0.5,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
					return float64(o.Light.Range)
				}
				return 0
			},
			OnChange: func(v float64) {
				if v < 0 {
					v = 0
				}
				mutate(func(l *sceneformat.LightDoc) { l.Range = float32(v) })
			},
		}))
	}
	if obj.Light.Kind == sceneformat.LightArea {
		rows = append(rows,
			fieldRow(ed.T("envPanel.light.width"), ui.NumberInput{
				TestID:   "inspector-light-width",
				Label:    ed.T("envPanel.light.widthLabel"),
				Min:      0.01,
				Step:     0.25,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
						return float64(o.Light.Size[0])
					}
					return 1
				},
				OnChange: func(v float64) {
					if v < 0.01 {
						v = 0.01
					}
					mutate(func(l *sceneformat.LightDoc) { l.Size[0] = float32(v) })
				},
			}),
			fieldRow(ed.T("envPanel.light.height"), ui.NumberInput{
				TestID:   "inspector-light-height",
				Label:    ed.T("envPanel.light.heightLabel"),
				Min:      0.01,
				Step:     0.25,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
						return float64(o.Light.Size[1])
					}
					return 1
				},
				OnChange: func(v float64) {
					if v < 0.01 {
						v = 0.01
					}
					mutate(func(l *sceneformat.LightDoc) { l.Size[1] = float32(v) })
				},
			}),
		)
	}
	if obj.Light.Kind == sceneformat.LightSpot {
		rows = append(rows,
			fieldRow(ed.T("envPanel.light.innerCone"), ui.NumberInput{
				TestID:   "inspector-light-inner-cone",
				Label:    ed.T("envPanel.light.innerConeLabel"),
				Min:      0,
				Max:      89.5,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
						return float64(o.Light.InnerCone)
					}
					return 0
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutate(func(l *sceneformat.LightDoc) {
						outer := float64(l.EffectiveOuterCone())
						if v > outer {
							v = outer
						}
						l.InnerCone = float32(v)
					})
				},
			}),
			fieldRow(ed.T("envPanel.light.outerCone"), ui.NumberInput{
				TestID:   "inspector-light-outer-cone",
				Label:    ed.T("envPanel.light.outerConeLabel"),
				Min:      1,
				Max:      89.5,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
						return float64(o.Light.EffectiveOuterCone())
					}
					return 45
				},
				OnChange: func(v float64) {
					if v < 1 {
						v = 1
					}
					if v > 89.5 {
						v = 89.5
					}
					mutate(func(l *sceneformat.LightDoc) {
						l.OuterCone = sceneformat.Float32(float32(v))
						if l.InnerCone > float32(v) {
							l.InnerCone = float32(v)
						}
					})
				},
			}),
		)
	}
	if obj.Light.Kind == sceneformat.LightSpot {
		rows = append(rows, fieldRow(ed.T("envPanel.light.projector"), ui.Input{
			TestID:      "inspector-light-projector",
			Label:       ed.T("envPanel.light.projector"),
			Placeholder: "textures/cookie.png",
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
					return o.Light.Projector
				}
				return ""
			},
			OnSubmit: func(text string) {
				mutate(func(l *sceneformat.LightDoc) { l.Projector = strings.TrimSpace(text) })
			},
		}))
	}
	rows = append(rows,
		fieldRow(ed.T("envPanel.light.temperature"), ui.NumberInput{
			TestID:   "inspector-light-temperature",
			Label:    ed.T("envPanel.light.temperature"),
			Min:      0,
			Max:      40000,
			Step:     100,
			Format:   func(v float64) string { return strconv.Itoa(int(math.Round(v))) },
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil && o.Light.Temperature != nil {
					return float64(*o.Light.Temperature)
				}
				return 0
			},
			OnChange: func(v float64) {
				mutate(func(l *sceneformat.LightDoc) {
					if v <= 0 {
						l.Temperature = nil
						return
					}
					if v < 1000 {
						v = 1000
					}
					if v > 40000 {
						v = 40000
					}
					l.Temperature = sceneformat.Float32(float32(v))
				})
			},
		}),
		fieldRow(ed.T("envPanel.light.bake"), ui.Select[string]{
			TestID:   "inspector-light-bake",
			Label:    ed.T("envPanel.light.bake"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: "", Label: "auto"},
				{Value: "static", Label: "static"},
				{Value: "dynamic", Label: "dynamic"},
				{Value: "off", Label: "off"},
			},
			Value: func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
					return o.Light.Bake
				}
				return ""
			},
			OnChange: func(v string) {
				mutate(func(l *sceneformat.LightDoc) { l.Bake = v })
			},
		}),
	)
	if obj.Light.Kind != sceneformat.LightArea {
		rows = append(rows, fieldRow(ed.T("envPanel.light.shadows"), SpecSwitch{
			TestID:   "inspector-light-shadows",
			Label:    ed.T("envPanel.light.shadowsLabel"),
			Disabled: disabled,
			Checked: func() bool {
				_ = rev.Get()
				o, _ := ed.FindResolvedObject(objID)
				return o != nil && o.Light != nil && o.Light.Shadows
			},
			OnChange: func(on bool) {
				mutate(func(l *sceneformat.LightDoc) { l.Shadows = on })
			},
		}))
		if obj.Light.Shadows {
			rows = append(rows,
				fieldRow(ed.T("envPanel.light.shadowSoftness"), ui.NumberInput{
					TestID:   "inspector-light-shadow-softness",
					Label:    ed.T("envPanel.light.shadowSoftness"),
					Min:      0,
					Step:     0.25,
					Format:   formatFloat,
					Disabled: disabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
							return float64(o.Light.Shadow.Softness)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						mutate(func(l *sceneformat.LightDoc) { l.Shadow.Softness = float32(v) })
					},
				}),
				fieldRow(ed.T("envPanel.light.shadowOpacity"), ui.NumberInput{
					TestID:   "inspector-light-shadow-opacity",
					Label:    ed.T("envPanel.light.shadowOpacity"),
					Min:      0,
					Max:      1,
					Step:     0.05,
					Format:   formatFloat,
					Disabled: disabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
							return float64(o.Light.Shadow.Opacity)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						if v > 1 {
							v = 1
						}
						mutate(func(l *sceneformat.LightDoc) { l.Shadow.Opacity = float32(v) })
					},
				}),
				fieldRow(ed.T("envPanel.light.shadowBias"), ui.NumberInput{
					TestID:   "inspector-light-shadow-bias",
					Label:    ed.T("envPanel.light.shadowBias"),
					Min:      0,
					Step:     0.001,
					Format:   formatFloat,
					Disabled: disabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
							return float64(o.Light.Shadow.Bias)
						}
						return 0
					},
					OnChange: func(v float64) {
						if v < 0 {
							v = 0
						}
						mutate(func(l *sceneformat.LightDoc) { l.Shadow.Bias = float32(v) })
					},
				}),
			)
			if obj.Light.Kind == sceneformat.LightDirectional {
				rows = append(rows,
					fieldRow(ed.T("envPanel.light.shadowCascades"), ui.NumberInput{
						TestID:   "inspector-light-shadow-cascades",
						Label:    ed.T("envPanel.light.shadowCascades"),
						Min:      0,
						Max:      4,
						Step:     1,
						Format:   func(v float64) string { return strconv.Itoa(int(math.Round(v))) },
						Disabled: disabled,
						Value: func() float64 {
							_ = rev.Get()
							if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
								return float64(o.Light.Shadow.Cascades)
							}
							return 0
						},
						OnChange: func(v float64) {
							n := int(math.Round(v))
							if n < 0 {
								n = 0
							}
							if n > 4 {
								n = 4
							}
							mutate(func(l *sceneformat.LightDoc) { l.Shadow.Cascades = n })
						},
					}),
					fieldRow(ed.T("envPanel.light.shadowMaxDist"), ui.NumberInput{
						TestID:   "inspector-light-shadow-maxdist",
						Label:    ed.T("envPanel.light.shadowMaxDist"),
						Min:      0,
						Step:     5,
						Format:   formatFloat,
						Disabled: disabled,
						Value: func() float64 {
							_ = rev.Get()
							if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
								return float64(o.Light.Shadow.MaxDistance)
							}
							return 0
						},
						OnChange: func(v float64) {
							if v < 0 {
								v = 0
							}
							mutate(func(l *sceneformat.LightDoc) { l.Shadow.MaxDistance = float32(v) })
						},
					}),
				)
			}
		}
	}
	if obj.Light.Kind == sceneformat.LightPoint || obj.Light.Kind == sceneformat.LightSpot {
		rows = append(rows,
			fieldRow(ed.T("envPanel.light.fadeBegin"), ui.NumberInput{
				TestID:   "inspector-light-fade-begin",
				Label:    ed.T("envPanel.light.fadeBegin"),
				Min:      0,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
						return float64(o.Light.Fade.Begin)
					}
					return 0
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutate(func(l *sceneformat.LightDoc) { l.Fade.Begin = float32(v) })
				},
			}),
			fieldRow(ed.T("envPanel.light.fadeLength"), ui.NumberInput{
				TestID:   "inspector-light-fade-length",
				Label:    ed.T("envPanel.light.fadeLength"),
				Min:      0,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Light != nil {
						return float64(o.Light.Fade.Length)
					}
					return 0
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutate(func(l *sceneformat.LightDoc) { l.Fade.Length = float32(v) })
				},
			}),
		)
	}
	rows = append(rows,
		ui.Button{
			TestID:   "inspector-light-remove",
			Text:     ed.T("envPanel.light.remove"),
			Size:     ui.SizeSmall,
			Variant:  ui.ButtonGhost,
			Disabled: disabled,
			OnPress: func() {
				ed.report(ed.SetObjectLight(objID, nil))
			},
		},
	)
	return rows
}

// camera3DInspectorFields returns the inspector rows for objID's 3D camera component.
func camera3DInspectorFields(ed *Editor, rev *core.Signal[uint64], objID string, disabled func() bool, fieldRow func(string, core.Node) core.Node) []core.Node {
	obj, _ := ed.FindResolvedObject(objID)
	if obj == nil || obj.Camera == nil {
		return []core.Node{
			ui.Button{
				TestID:   "inspector-cam3d-add",
				Text:     ed.T("envPanel.camera.add"),
				Size:     ui.SizeSmall,
				Variant:  ui.ButtonOutline,
				Disabled: disabled,
				OnPress: func() {
					ed.report(ed.SetObjectCamera3D(objID, &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(60),
						Near:       sceneformat.Float32(0.1),
						Far:        sceneformat.Float32(1000),
						Current:    !ed.HasSceneCamera3D(),
					}))
				},
			},
		}
	}
	formatFloat := func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 32) }
	mutate := func(fn func(c *sceneformat.Camera3DDoc)) {
		o, _ := ed.FindResolvedObject(objID)
		if o == nil || o.Camera == nil {
			return
		}
		next := o.Camera.Clone()
		fn(next)
		ed.report(ed.SetObjectCamera3D(objID, next))
	}

	rows := []core.Node{
		fieldRow(ed.T("envPanel.camera.projection"), ui.Select[string]{
			TestID:   "inspector-cam3d-projection",
			Label:    ed.T("envPanel.camera.projection"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: string(sceneformat.ProjectionPerspective), Label: ed.T("envPanel.camera.perspective")},
				{Value: string(sceneformat.ProjectionOrthographic), Label: ed.T("envPanel.camera.orthographic")},
			},
			Value: func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil {
					return string(o.Camera.EffectiveProjection())
				}
				return string(sceneformat.ProjectionPerspective)
			},
			OnChange: func(v string) {
				mutate(func(c *sceneformat.Camera3DDoc) {
					c.Projection = sceneformat.ProjectionKind(v)
					if c.Projection == sceneformat.ProjectionOrthographic {
						c.FOV = nil
						clearCameraLens3D(c)
						if c.OrthoHeight == nil {
							c.OrthoHeight = sceneformat.Float32(10)
						}
					} else {
						c.OrthoHeight = nil
						if c.FOV == nil && c.FocalLength == nil {
							c.FOV = sceneformat.Float32(60)
						}
					}
				})
			},
		}),
	}
	if obj.Camera.EffectiveProjection() == sceneformat.ProjectionOrthographic {
		rows = append(rows, fieldRow(ed.T("envPanel.camera.orthoH"), ui.NumberInput{
			TestID:   "inspector-cam3d-ortho-height",
			Label:    ed.T("envPanel.camera.orthoHLabel"),
			Min:      0.1,
			Step:     0.5,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil {
					return float64(o.Camera.EffectiveOrthoHeight())
				}
				return 10
			},
			OnChange: func(v float64) {
				if v < 0.1 {
					v = 0.1
				}
				mutate(func(c *sceneformat.Camera3DDoc) { c.OrthoHeight = sceneformat.Float32(float32(v)) })
			},
		}))
	} else {
		rows = append(rows, fieldRow(ed.T("envPanel.camera.lensMode"), ui.Select[string]{
			TestID:   "inspector-cam3d-lens-mode",
			Label:    ed.T("envPanel.camera.lensMode"),
			Disabled: disabled,
			Options: []ui.Option[string]{
				{Value: "fov", Label: ed.T("envPanel.camera.lensFOV")},
				{Value: "focal", Label: ed.T("envPanel.camera.lensFocal")},
			},
			Value: func() string {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.FocalLength != nil {
					return "focal"
				}
				return "fov"
			},
			OnChange: func(v string) {
				mutate(func(c *sceneformat.Camera3DDoc) {
					if v == "focal" {
						c.FOV = nil
						if c.FocalLength == nil {
							c.FocalLength = sceneformat.Float32(35)
						}
					} else {
						clearCameraLens3D(c)
						if c.FOV == nil {
							c.FOV = sceneformat.Float32(60)
						}
					}
				})
			},
		}))
		if obj.Camera.FocalLength != nil {
			rows = append(rows,
				fieldRow(ed.T("envPanel.camera.focalLength"), ui.NumberInput{
					TestID:   "inspector-cam3d-focal-length",
					Label:    ed.T("envPanel.camera.focalLengthLabel"),
					Min:      1,
					Step:     1,
					Format:   formatFloat,
					Disabled: disabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.FocalLength != nil {
							return float64(*o.Camera.FocalLength)
						}
						return 50
					},
					OnChange: func(v float64) {
						if v < 1 {
							v = 1
						}
						mutate(func(c *sceneformat.Camera3DDoc) { c.FocalLength = sceneformat.Float32(float32(v)) })
					},
				}),
				fieldRow(ed.T("envPanel.camera.sensorWidth"), ui.NumberInput{
					TestID:   "inspector-cam3d-sensor-w",
					Label:    ed.T("envPanel.camera.sensorWidth"),
					Min:      1,
					Step:     1,
					Format:   formatFloat,
					Disabled: disabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.SensorWidth != nil {
							return float64(*o.Camera.SensorWidth)
						}
						return 36
					},
					OnChange: func(v float64) {
						if v < 1 {
							v = 1
						}
						mutate(func(c *sceneformat.Camera3DDoc) { c.SensorWidth = sceneformat.Float32(float32(v)) })
					},
				}),
				fieldRow(ed.T("envPanel.camera.sensorHeight"), ui.NumberInput{
					TestID:   "inspector-cam3d-sensor-h",
					Label:    ed.T("envPanel.camera.sensorHeight"),
					Min:      1,
					Step:     1,
					Format:   formatFloat,
					Disabled: disabled,
					Value: func() float64 {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.SensorHeight != nil {
							return float64(*o.Camera.SensorHeight)
						}
						return 24
					},
					OnChange: func(v float64) {
						if v < 1 {
							v = 1
						}
						mutate(func(c *sceneformat.Camera3DDoc) { c.SensorHeight = sceneformat.Float32(float32(v)) })
					},
				}),
				fieldRow(ed.T("envPanel.camera.sensorFit"), ui.Select[string]{
					TestID:   "inspector-cam3d-sensor-fit",
					Label:    ed.T("envPanel.camera.sensorFit"),
					Disabled: disabled,
					Options: []ui.Option[string]{
						{Value: "", Label: "auto"},
						{Value: "horizontal", Label: "horizontal"},
						{Value: "vertical", Label: "vertical"},
					},
					Value: func() string {
						_ = rev.Get()
						if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil {
							return string(o.Camera.SensorFit)
						}
						return ""
					},
					OnChange: func(v string) {
						mutate(func(c *sceneformat.Camera3DDoc) { c.SensorFit = scene3d.SensorFit(v) })
					},
				}),
			)
		} else {
			rows = append(rows, fieldRow(ed.T("envPanel.camera.fov"), ui.NumberInput{
				TestID:   "inspector-cam3d-fov",
				Label:    ed.T("envPanel.camera.fovLabel"),
				Min:      5,
				Max:      170,
				Step:     1,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil {
						return float64(o.Camera.EffectiveFOV())
					}
					return 60
				},
				OnChange: func(v float64) {
					if v < 5 {
						v = 5
					}
					if v > 170 {
						v = 170
					}
					mutate(func(c *sceneformat.Camera3DDoc) {
						clearCameraLens3D(c)
						c.FOV = sceneformat.Float32(float32(v))
					})
				},
			}))
		}
	}

	rows = append(rows,
		fieldRow(ed.T("envPanel.camera.shiftX"), ui.NumberInput{
			TestID:   "inspector-cam3d-shift-x",
			Label:    ed.T("envPanel.camera.shiftX"),
			Step:     0.02,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.ShiftX != nil {
					return float64(*o.Camera.ShiftX)
				}
				return 0
			},
			OnChange: func(v float64) {
				mutate(func(c *sceneformat.Camera3DDoc) {
					if v == 0 {
						c.ShiftX = nil
					} else {
						c.ShiftX = sceneformat.Float32(float32(v))
					}
				})
			},
		}),
		fieldRow(ed.T("envPanel.camera.shiftY"), ui.NumberInput{
			TestID:   "inspector-cam3d-shift-y",
			Label:    ed.T("envPanel.camera.shiftY"),
			Step:     0.02,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.ShiftY != nil {
					return float64(*o.Camera.ShiftY)
				}
				return 0
			},
			OnChange: func(v float64) {
				mutate(func(c *sceneformat.Camera3DDoc) {
					if v == 0 {
						c.ShiftY = nil
					} else {
						c.ShiftY = sceneformat.Float32(float32(v))
					}
				})
			},
		}),
		fieldRow(ed.T("envPanel.camera.dof"), SpecSwitch{
			TestID:   "inspector-cam3d-dof",
			Label:    ed.T("envPanel.camera.dof"),
			Disabled: disabled,
			Checked: func() bool {
				_ = rev.Get()
				o, _ := ed.FindResolvedObject(objID)
				return o != nil && o.Camera != nil && o.Camera.DOF != nil
			},
			OnChange: func(on bool) {
				mutate(func(c *sceneformat.Camera3DDoc) {
					if on {
						c.DOF = &sceneformat.DOFDoc{FocusDistance: 10, FocusRange: 4, MaxBlur: 4}
					} else {
						c.DOF = nil
					}
				})
			},
		}),
	)
	if obj.Camera.DOF != nil {
		rows = append(rows,
			fieldRow(ed.T("envPanel.camera.dofDist"), ui.NumberInput{
				TestID:   "inspector-cam3d-dof-dist",
				Label:    ed.T("envPanel.camera.dofDist"),
				Min:      0,
				Step:     0.5,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.DOF != nil {
						return float64(o.Camera.DOF.FocusDistance)
					}
					return 10
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutate(func(c *sceneformat.Camera3DDoc) {
						if c.DOF != nil {
							c.DOF.FocusDistance = float32(v)
						}
					})
				},
			}),
			fieldRow(ed.T("envPanel.camera.dofRange"), ui.NumberInput{
				TestID:   "inspector-cam3d-dof-range",
				Label:    ed.T("envPanel.camera.dofRange"),
				Min:      0,
				Step:     0.5,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.DOF != nil {
						return float64(o.Camera.DOF.FocusRange)
					}
					return 4
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutate(func(c *sceneformat.Camera3DDoc) {
						if c.DOF != nil {
							c.DOF.FocusRange = float32(v)
						}
					})
				},
			}),
			fieldRow(ed.T("envPanel.camera.dofBlur"), ui.NumberInput{
				TestID:   "inspector-cam3d-dof-blur",
				Label:    ed.T("envPanel.camera.dofBlur"),
				Min:      0,
				Step:     0.5,
				Format:   formatFloat,
				Disabled: disabled,
				Value: func() float64 {
					_ = rev.Get()
					if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil && o.Camera.DOF != nil {
						return float64(o.Camera.DOF.MaxBlur)
					}
					return 4
				},
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					mutate(func(c *sceneformat.Camera3DDoc) {
						if c.DOF != nil {
							c.DOF.MaxBlur = float32(v)
						}
					})
				},
			}),
		)
	}

	rows = append(rows,
		fieldRow(ed.T("envPanel.camera.near"), ui.NumberInput{
			TestID:   "inspector-cam3d-near",
			Label:    ed.T("envPanel.camera.nearLabel"),
			Min:      0.001,
			Step:     0.1,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil {
					return float64(o.Camera.EffectiveNear())
				}
				return 0.1
			},
			OnChange: func(v float64) {
				if v <= 0 {
					v = 0.01
				}
				mutate(func(c *sceneformat.Camera3DDoc) {
					c.Near = sceneformat.Float32(float32(v))
					if c.EffectiveFar() <= float32(v) {
						c.Far = sceneformat.Float32(float32(v) + 1)
					}
				})
			},
		}),
		fieldRow(ed.T("envPanel.camera.far"), ui.NumberInput{
			TestID:   "inspector-cam3d-far",
			Label:    ed.T("envPanel.camera.farLabel"),
			Min:      0.1,
			Step:     5,
			Format:   formatFloat,
			Disabled: disabled,
			Value: func() float64 {
				_ = rev.Get()
				if o, _ := ed.FindResolvedObject(objID); o != nil && o.Camera != nil {
					return float64(o.Camera.EffectiveFar())
				}
				return 1000
			},
			OnChange: func(v float64) {
				mutate(func(c *sceneformat.Camera3DDoc) {
					minFar := float64(c.EffectiveNear()) + 0.1
					if v < minFar {
						v = minFar
					}
					c.Far = sceneformat.Float32(float32(v))
				})
			},
		}),
		fieldRow(ed.T("envPanel.camera.current"), SpecSwitch{
			TestID:   "inspector-cam3d-current",
			Label:    ed.T("envPanel.camera.currentLabel"),
			Disabled: disabled,
			Checked: func() bool {
				_ = rev.Get()
				o, _ := ed.FindResolvedObject(objID)
				return o != nil && o.Camera != nil && o.Camera.Current
			},
			OnChange: func(on bool) {
				mutate(func(c *sceneformat.Camera3DDoc) { c.Current = on })
			},
		}),
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
			Children: []core.Node{
				ui.ToggleButton{
					TestID: "inspector-cam3d-look",
					Text:   ed.T("envPanel.camera.lookThrough"),
					On: func() bool {
						_ = rev.Get()
						return ed.LookThroughCamera3D()
					},
					OnChange: func(on bool) {
						ed.report(ed.SetLookThroughCamera3D(on))
					},
				},
				ui.Button{
					TestID:   "inspector-cam3d-remove",
					Text:     ed.T("envPanel.camera.remove"),
					Size:     ui.SizeSmall,
					Variant:  ui.ButtonGhost,
					Disabled: disabled,
					OnPress: func() {
						ed.report(ed.SetObjectCamera3D(objID, nil))
					},
				},
			},
		},
	)
	return rows
}
