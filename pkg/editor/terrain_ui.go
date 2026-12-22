package editor

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func localizedTerrainBrushMode(ed *Editor, mode TerrainBrushMode) string {
	switch mode {
	case TerrainBrushNone:
		return ed.T("terrain.brush.off")
	case TerrainBrushRaise:
		return ed.T("terrain.brush.raise")
	case TerrainBrushLower:
		return ed.T("terrain.brush.lower")
	case TerrainBrushSmooth:
		return ed.T("terrain.brush.smooth")
	case TerrainBrushFlatten:
		return ed.T("terrain.brush.flatten")
	case TerrainBrushSetHeight:
		return ed.T("terrain.brush.setHeight")
	case TerrainBrushPaintLayer:
		return ed.T("terrain.brush.paintLayer")
	case TerrainBrushPaintFoliage:
		return ed.T("terrain.brush.paintFoliage")
	case TerrainBrushRamp:
		return ed.T("terrain.brush.ramp")
	case TerrainBrushTerrace:
		return ed.T("terrain.brush.terrace")
	case TerrainBrushNoise:
		return ed.T("terrain.brush.noise")
	case TerrainBrushErosion:
		return ed.T("terrain.brush.erosion")
	case TerrainBrushStamp:
		return ed.T("terrain.brush.stamp")
	case TerrainBrushHole:
		return ed.T("terrain.brush.hole")
	default:
		return mode.String()
	}
}

func localizedTerrainStampPreset(ed *Editor, p TerrainStampPreset) string {
	switch p {
	case TerrainStampCrater:
		return ed.T("terrain.stamp.crater")
	case TerrainStampRidge:
		return ed.T("terrain.stamp.ridge")
	case TerrainStampCone:
		return ed.T("terrain.stamp.cone")
	default:
		return ed.T("terrain.stamp.plateau")
	}
}

func localizedTerrainFalloff(ed *Editor, f TerrainBrushFalloff) string {
	switch f {
	case TerrainFalloffSmooth:
		return ed.T("terrain.falloff.smooth")
	case TerrainFalloffLinear:
		return ed.T("terrain.falloff.linear")
	case TerrainFalloffFlat:
		return ed.T("terrain.falloff.flat")
	default:
		return f.String()
	}
}

// TerrainPanelView renders the docked Terrain Sculpt & Paint panel below the
// viewport while a terrain is open: brush mode selector (Raise, Lower, Smooth,
// Flatten, Set Height, Paint Layer, Paint Foliage), falloff selector (Smooth,
// Linear, Flat), numeric inputs for radius, strength, target height, and target
// foliage density, active material/foliage layer pickers, and Save/Close actions.
func TerrainPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.TerrainOpen()
		},
		Then: func(cx *core.Scope) core.Node { return terrainPanel(cx, ed, rev) },
	}
}

func terrainPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	disabled := func() bool {
		_ = rev.Get()
		return ed.Playing()
	}

	modeBtn := func(testID string, mode TerrainBrushMode) core.Node {
		return ui.ToggleButton{
			TestID:   testID,
			Text:     localizedTerrainBrushMode(ed, mode),
			Disabled: disabled,
			On: func() bool {
				_ = rev.Get()
				return ed.TerrainBrush().Mode == mode
			},
			OnChange: func(on bool) {
				if on {
					ed.SetTerrainBrushMode(mode)
				} else if ed.TerrainBrush().Mode == mode {
					ed.SetTerrainBrushMode(TerrainBrushNone)
				}
			},
		}
	}

	falloffBtn := func(testID string, f TerrainBrushFalloff) core.Node {
		return ui.ToggleButton{
			TestID:   testID,
			Text:     localizedTerrainFalloff(ed, f),
			Disabled: disabled,
			On: func() bool {
				_ = rev.Get()
				return ed.TerrainBrush().Falloff == f
			},
			OnChange: func(on bool) {
				if on {
					b := ed.TerrainBrush()
					b.Falloff = f
					ed.SetTerrainBrush(b)
				}
			},
		}
	}

	floatField := func(testID, label string, get func() float32, set func(float32)) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(86), Gap: 2},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 10, Color: colors.Muted()},
				},
				ui.Input{
					TestID:   testID,
					Label:    label,
					Disabled: disabled,
					Value: func() string {
						_ = rev.Get()
						return strconv.FormatFloat(float64(get()), 'g', 4, 32)
					},
					OnChange: func(text string) {
						if v, err := strconv.ParseFloat(strings.TrimSpace(text), 32); err == nil {
							set(float32(v))
						}
					},
				},
			},
		}
	}

	uint64Field := func(testID, label string, get func() uint64, set func(uint64)) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(86), Gap: 2},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 10, Color: colors.Muted()},
				},
				ui.Input{
					TestID:   testID,
					Label:    label,
					Disabled: disabled,
					Value: func() string {
						_ = rev.Get()
						return strconv.FormatUint(get(), 10)
					},
					OnChange: func(text string) {
						if v, err := strconv.ParseUint(strings.TrimSpace(text), 10, 64); err == nil {
							set(v)
						}
					},
				},
			},
		}
	}

	layerSig := core.NewMemo(cx, func() string {
		_ = rev.Get()
		doc := ed.TerrainDoc()
		if doc == nil {
			return ""
		}
		var b strings.Builder
		for _, l := range doc.Layers {
			b.WriteString(l.Name)
			b.WriteByte(',')
		}
		b.WriteByte('|')
		for _, fl := range doc.Foliage {
			b.WriteString(fl.Name)
			b.WriteByte(',')
		}
		return b.String()
	})

	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.Text{
				Content: ed.T("terrain.title"),
				Style:   core.Style{FontSize: 13, FontWeight: 700, Color: colors.Text()},
			},
			core.Text{
				TestID: "terrain-path",
				ContentFunc: func() string {
					_ = rev.Get()
					p := ed.TerrainPath()
					label := ed.T("terrain.untitled")
					if p != "" {
						label = filepath.Base(p)
					} else if doc := ed.TerrainDoc(); doc != nil && doc.Name != "" {
						label = doc.Name
					}
					if hm := ed.Terrain(); hm != nil {
						label = ed.T("terrain.labelWithDims",
							l10n.Param("label", label),
							l10n.Param("cols", hm.Cols),
							l10n.Param("rows", hm.Rows),
						)
					}
					if ed.TerrainDirty() {
						label += "*"
					}
					return label
				},
				Style: core.Style{FontSize: 12, Color: colors.Muted()},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			ui.Button{
				TestID:   "terrain-save",
				Text:     ed.T("terrain.save"),
				Size:     ui.SizeSmall,
				Variant:  ui.ButtonOutline,
				Disabled: disabled,
				OnPress: func() {
					ed.report(ed.SaveTerrain())
				},
			},
			ui.Button{
				TestID:   "terrain-close",
				Text:     ed.T("terrain.close"),
				Size:     ui.SizeSmall,
				Variant:  ui.ButtonGhost,
				Disabled: disabled,
				OnPress: func() {
					ed.CloseTerrain()
				},
			},
		},
	}

	brushes := core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			modeBtn("terrain-brush-off", TerrainBrushNone),
			modeBtn("terrain-brush-raise", TerrainBrushRaise),
			modeBtn("terrain-brush-lower", TerrainBrushLower),
			modeBtn("terrain-brush-smooth", TerrainBrushSmooth),
			modeBtn("terrain-brush-flatten", TerrainBrushFlatten),
			modeBtn("terrain-brush-set-height", TerrainBrushSetHeight),
			modeBtn("terrain-brush-ramp", TerrainBrushRamp),
			modeBtn("terrain-brush-terrace", TerrainBrushTerrace),
			modeBtn("terrain-brush-noise", TerrainBrushNoise),
			modeBtn("terrain-brush-erosion", TerrainBrushErosion),
			modeBtn("terrain-brush-stamp", TerrainBrushStamp),
			modeBtn("terrain-brush-hole", TerrainBrushHole),
			modeBtn("terrain-brush-paint-layer", TerrainBrushPaintLayer),
			modeBtn("terrain-brush-paint-foliage", TerrainBrushPaintFoliage),
		},
	}

	intField := func(testID, label string, get func() int, set func(int)) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(78), Gap: 2},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 10, Color: colors.Muted()},
				},
				ui.Input{
					TestID:   testID,
					Label:    label,
					Disabled: disabled,
					Value: func() string {
						_ = rev.Get()
						return strconv.Itoa(get())
					},
					OnChange: func(text string) {
						if v, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
							set(v)
						}
					},
				},
			},
		}
	}

	stampPresetBtn := func(testID string, preset TerrainStampPreset) core.Node {
		return ui.ToggleButton{
			TestID:   testID,
			Text:     localizedTerrainStampPreset(ed, preset),
			Disabled: disabled,
			On: func() bool {
				_ = rev.Get()
				b := ed.TerrainBrush()
				return len(b.StampGrid) == 0 && (b.StampPreset == preset || (b.StampPreset == TerrainStampCustom && preset == TerrainStampPlateau))
			},
			OnChange: func(on bool) {
				if on {
					b := ed.TerrainBrush()
					b.StampPreset = preset
					b.StampGrid = nil
					b.StampWidth = 0
					b.StampHeight = 0
					ed.SetTerrainBrush(b)
				}
			},
		}
	}

	modeSig := core.NewMemo(cx, func() TerrainBrushMode {
		_ = rev.Get()
		return ed.TerrainBrush().Mode
	})

	modeParamsRow := core.Dynamic(func(cx *core.Scope) core.Node {
		switch modeSig.Get() {
		case TerrainBrushRamp:
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					floatField("terrain-brush-ramp-width", ed.T("terrain.rampWidth"),
						func() float32 { return ed.TerrainBrush().effectiveRampWidth() },
						func(v float32) {
							if v > 0 {
								b := ed.TerrainBrush()
								b.RampWidth = v
								ed.SetTerrainBrush(b)
							}
						},
					),
				},
			}
		case TerrainBrushTerrace:
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					intField("terrain-brush-terrace-steps", ed.T("terrain.terraceSteps"),
						func() int { return ed.TerrainBrush().effectiveTerraceSteps() },
						func(v int) {
							if v >= 1 {
								b := ed.TerrainBrush()
								b.TerraceSteps = v
								ed.SetTerrainBrush(b)
							}
						},
					),
					floatField("terrain-brush-terrace-sharpness", ed.T("terrain.terraceSharpness"),
						func() float32 { return ed.TerrainBrush().effectiveTerraceSharpness() },
						func(v float32) {
							if v > 0 && v <= 1 {
								b := ed.TerrainBrush()
								b.TerraceSharpness = v
								ed.SetTerrainBrush(b)
							}
						},
					),
				},
			}
		case TerrainBrushNoise:
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					floatField("terrain-brush-noise-scale", ed.T("terrain.noiseScale"),
						func() float32 { return ed.TerrainBrush().effectiveNoiseScale() },
						func(v float32) {
							if v > 0 {
								b := ed.TerrainBrush()
								b.NoiseScale = v
								ed.SetTerrainBrush(b)
							}
						},
					),
					intField("terrain-brush-noise-octaves", ed.T("terrain.noiseOctaves"),
						func() int { return ed.TerrainBrush().effectiveNoiseOctaves() },
						func(v int) {
							if v >= 1 {
								b := ed.TerrainBrush()
								b.NoiseOctaves = v
								ed.SetTerrainBrush(b)
							}
						},
					),
					uint64Field("terrain-brush-noise-seed", ed.T("terrain.noiseSeed"),
						func() uint64 { return ed.TerrainBrush().NoiseSeed },
						func(v uint64) {
							b := ed.TerrainBrush()
							b.NoiseSeed = v
							ed.SetTerrainBrush(b)
						},
					),
				},
			}
		case TerrainBrushErosion:
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					intField("terrain-brush-erosion-iterations", ed.T("terrain.erosionIterations"),
						func() int { return ed.TerrainBrush().effectiveErosionIterations() },
						func(v int) {
							if v >= 1 {
								b := ed.TerrainBrush()
								b.ErosionIterations = v
								ed.SetTerrainBrush(b)
							}
						},
					),
					floatField("terrain-brush-erosion-talus", ed.T("terrain.talusAngle"),
						func() float32 { return ed.TerrainBrush().effectiveTalusAngle() },
						func(v float32) {
							if v >= 1 && v <= 89 {
								b := ed.TerrainBrush()
								b.TalusAngle = v
								ed.SetTerrainBrush(b)
							}
						},
					),
				},
			}
		case TerrainBrushStamp:
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					stampPresetBtn("terrain-stamp-plateau", TerrainStampPlateau),
					stampPresetBtn("terrain-stamp-crater", TerrainStampCrater),
					stampPresetBtn("terrain-stamp-ridge", TerrainStampRidge),
					stampPresetBtn("terrain-stamp-cone", TerrainStampCone),
					floatField("terrain-brush-stamp-scale", ed.T("terrain.stampScale"),
						func() float32 { return ed.TerrainBrush().effectiveStampScale() },
						func(v float32) {
							if v > 0 {
								b := ed.TerrainBrush()
								b.StampScale = v
								ed.SetTerrainBrush(b)
							}
						},
					),
				},
			}
		case TerrainBrushHole:
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					ui.ToggleButton{
						TestID:   "terrain-brush-hole-erase",
						Text:     ed.T("terrain.holeRestore"),
						Disabled: disabled,
						On: func() bool {
							_ = rev.Get()
							return ed.TerrainBrush().HoleErase
						},
						OnChange: func(on bool) {
							b := ed.TerrainBrush()
							b.HoleErase = on
							ed.SetTerrainBrush(b)
						},
					},
				},
			}
		default:
			return nil
		}
	})

	params := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			floatField("terrain-brush-radius", ed.T("terrain.radius"),
				func() float32 { return ed.TerrainBrush().Radius },
				func(v float32) {
					if v > 0 {
						b := ed.TerrainBrush()
						b.Radius = v
						ed.SetTerrainBrush(b)
					}
				},
			),
			floatField("terrain-brush-strength", ed.T("terrain.strength"),
				func() float32 { return ed.TerrainBrush().Strength },
				func(v float32) {
					if v > 0 && v <= 1 {
						b := ed.TerrainBrush()
						b.Strength = v
						ed.SetTerrainBrush(b)
					}
				},
			),
			floatField("terrain-brush-target-height", ed.T("terrain.targetY"),
				func() float32 { return ed.TerrainBrush().TargetHeight },
				func(v float32) {
					b := ed.TerrainBrush()
					b.TargetHeight = v
					ed.SetTerrainBrush(b)
				},
			),
			floatField("terrain-brush-target-density", ed.T("terrain.density"),
				func() float32 { return ed.TerrainBrush().TargetDensity },
				func(v float32) {
					b := ed.TerrainBrush()
					b.TargetDensity = clamp01f32(v)
					ed.SetTerrainBrush(b)
				},
			),
			core.View{
				Style: core.Style{Gap: 2},
				Children: []core.Node{
					core.Text{
						Content: ed.T("terrain.falloff"),
						Style:   core.Style{FontSize: 10, Color: colors.Muted()},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							falloffBtn("terrain-falloff-smooth", TerrainFalloffSmooth),
							falloffBtn("terrain-falloff-linear", TerrainFalloffLinear),
							falloffBtn("terrain-falloff-flat", TerrainFalloffFlat),
						},
					},
				},
			},
		},
	}

	layersRow := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = layerSig.Get()
		doc := ed.TerrainDoc()
		if doc == nil {
			return nil
		}
		var layerBtns []core.Node
		layerBtns = append(layerBtns, core.Text{
			Content: ed.T("terrain.layers"),
			Style:   core.Style{FontSize: 11, Color: colors.Muted()},
		})
		for i, l := range doc.Layers {
			idx := i
			layerBtns = append(layerBtns, ui.ToggleButton{
				TestID:   "terrain-layer-" + l.Name,
				Text:     l.Name,
				Disabled: disabled,
				On: func() bool {
					_ = rev.Get()
					return ed.TerrainBrush().LayerIndex == idx
				},
				OnChange: func(on bool) {
					if on {
						b := ed.TerrainBrush()
						b.LayerIndex = idx
						b.Mode = TerrainBrushPaintLayer
						ed.SetTerrainBrush(b)
					}
				},
			})
		}
		if len(doc.Foliage) > 0 {
			layerBtns = append(layerBtns, core.Text{
				Content: ed.T("terrain.foliage"),
				Style:   core.Style{FontSize: 11, Color: colors.Muted()},
			})
			for i, fl := range doc.Foliage {
				idx := i
				layerBtns = append(layerBtns, ui.ToggleButton{
					TestID:   "terrain-foliage-" + fl.Name,
					Text:     fl.Name,
					Disabled: disabled,
					On: func() bool {
						_ = rev.Get()
						return ed.TerrainBrush().FoliageIndex == idx
					},
					OnChange: func(on bool) {
						if on {
							b := ed.TerrainBrush()
							b.FoliageIndex = idx
							b.Mode = TerrainBrushPaintFoliage
							ed.SetTerrainBrush(b)
						}
					},
				})
			}
		}
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: layerBtns}
	})

	return core.View{
		TestID: "terrain-panel",
		Style: dockedStyle(cx, core.Style{
			Padding:     core.Symmetric(6, 12),
			Gap:         6,
			Background:  colors.Inset(),
			Borders:     core.Edges{Top: 1},
			BorderColor: colors.Line(),
		}),
		Children: []core.Node{
			header,
			brushes,
			params,
			modeParamsRow,
			layersRow,
		},
	}
}
