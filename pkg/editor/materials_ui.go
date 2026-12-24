package editor

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// MaterialEditorPanelView renders the Material Editor panel docked below the viewport while a material file is open:
// a live preview canvas (3D sphere or cube rendered with render3d, or 2D sprite preview), and undoable controls for
// every field of resource.Material (name, baseColor, emissive, texture, metallic, roughness, opacity, blend, doubleSided, unlit).
func MaterialEditorPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	open := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.MaterialOpen()
	})
	return core.Show{
		When: open.Get,
		Then: func(cx *core.Scope) core.Node { return materialEditorPanel(cx, ed, rev) },
	}
}

func materialEditorPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	disabled := func() bool {
		_ = rev.Get()
		return ed.Playing()
	}
	cx.Cleanup(func() {
		ed.cancelMaterialColorPreview()
	})

	currentMat := func() *resource.Material {
		_ = rev.Get()
		if m := ed.Material(); m != nil {
			return m
		}
		d := defaultMaterial("")
		return &d
	}

	shapeBtn := func(testID, text string, shape MaterialPreviewShape) core.Node {
		return ui.ToggleButton{
			TestID: testID,
			Text:   text,
			On: func() bool {
				_ = rev.Get()
				return ed.MaterialPreviewShape() == shape
			},
			OnChange: func(on bool) {
				if on {
					ed.SetMaterialPreviewShape(shape)
				}
			},
		}
	}

	header := core.View{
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
						TestID: "material-title",
						ContentFunc: func() string {
							_ = rev.Get()
							title := ed.T("material.title")
							if rel := ed.MaterialRelPath(); rel != "" {
								title += " (" + rel + ")"
							} else if p := ed.MaterialPath(); p != "" {
								title += " (" + filepath.Base(p) + ")"
							}
							if ed.MaterialDirty() {
								title += "*"
							}
							return title
						},
						Style: core.Style{FontSize: 13, FontWeight: 700, Color: colors.Text()},
					},
					core.Text{
						TestID: "material-preview-info",
						ContentFunc: func() string {
							_ = rev.Get()
							return materialPreviewInfo(ed.Material(), ed.MaterialPreviewShape())
						},
						Style: core.Style{FontSize: 11, Color: colors.Muted()},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					ui.Button{
						TestID:   "material-save",
						Text:     ed.T("material.save"),
						Size:     ui.SizeSmall,
						Variant:  ui.ButtonOutline,
						Disabled: disabled,
						OnPress:  func() { ed.report(ed.SaveMaterial()) },
					},
					ui.Button{
						TestID:   "material-close",
						Text:     ed.T("material.close"),
						Size:     ui.SizeSmall,
						Variant:  ui.ButtonGhost,
						Disabled: disabled,
						OnPress:  func() { ed.report(ed.CloseMaterial()) },
					},
				},
			},
		},
	}

	previewColumn := core.View{
		TestID: "material-preview-column",
		Style: core.Style{
			Width:      core.Pt(232),
			AlignItems: core.AlignCenter,
			Gap:        6,
		},
		Children: []core.Node{
			core.Canvas{
				TestID: "material-preview-canvas",
				Style: core.Style{
					Width:        core.Pt(232),
					Height:       core.Pt(156),
					Background:   ed.Palette(cx).Viewport,
					CornerRadius: 6,
					BorderWidth:  1,
					BorderColor:  colors.Line(),
				},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = rev.Get()
					drawMaterialPreviewCanvas(d, size, ed)
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					shapeBtn("material-preview-sphere", ed.T("material.shape.sphere"), MaterialPreviewSphere),
					shapeBtn("material-preview-cube", ed.T("material.shape.cube"), MaterialPreviewCube),
					shapeBtn("material-preview-sprite", ed.T("material.shape.sprite"), MaterialPreviewSprite),
				},
			},
		},
	}

	fieldRow := func(label string, control core.Node) core.Node {
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style: core.Style{
						Width:    core.Pt(82),
						FontSize: 12,
						Color:    colors.Text(),
					},
				},
				core.View{
					Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: []core.Node{control},
				},
			},
		}
	}

	// Base color and emissive color controls: ColorWell + ColorPicker + text Input + Clear button.
	colorControl := func(testPrefix, label, placeholder string, emissive bool, getStr func() string, setStr func(string) error) core.Node {
		fallback, _ := csscolor.Parse(placeholder)
		pickerOpen := core.NewSignal(cx, false)
		cx.Effect(func() {
			if disabled() {
				cx.Untrack(func() { pickerOpen.Set(false) })
			}
		})
		draft := core.NewSignal(cx, "")
		dirty := core.NewSignal(cx, false)
		synced := core.NewMemo(cx, func() string {
			_ = rev.Get()
			return getStr()
		})
		cx.Effect(func() {
			cur := synced.Get()
			cx.Untrack(func() {
				draft.Set(cur)
				dirty.Set(false)
			})
		})
		commitText := func(raw string) {
			dirty.Set(false)
			trimmed := strings.TrimSpace(raw)
			if err := setStr(trimmed); err != nil {
				ed.report(err)
				draft.Set(getStr())
				return
			}
			draft.Set(trimmed)
		}
		well := ui.ColorWell{
			TestID: testPrefix + "-well",
			Label:  ed.T("materialExtra.colorPickerLabel", l10n.Param("label", label)),
			Value: func() core.Color {
				_ = rev.Get()
				if raw := getStr(); raw != "" {
					if c, err := csscolor.Parse(raw); err == nil {
						return c
					}
				}
				return fallback
			},
			Open: func() bool {
				return !disabled() && pickerOpen.Get()
			},
			OnOpenChange: func(open bool, _ base.Reason) {
				if disabled() {
					ed.cancelMaterialColorPreview()
					pickerOpen.Set(false)
					return
				}
				if !open {
					ed.report(ed.flushMaterialColorPreview())
				}
				pickerOpen.Set(open)
			},
			Picker: ui.ColorPicker{
				TestID:   testPrefix + "-picker",
				Format:   base.ColorFormatHex,
				Disabled: disabled,
				OnChange: func(_ core.Color, formatted string) {
					ed.previewMaterialColor(emissive, formatted)
				},
				OnChangeEnd: func(_ core.Color, formatted string) {
					ed.report(ed.finishMaterialColorPreview(emissive, formatted))
				},
			},
		}
		input := ui.Input{
			TestID:      testPrefix,
			Label:       label,
			Placeholder: placeholder,
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				if dirty.Get() {
					return draft.Get()
				}
				return getStr()
			},
			OnFocus: func() {
				if !dirty.Get() {
					draft.Set(getStr())
				}
			},
			OnChange: func(text string) {
				draft.Set(text)
				dirty.Set(true)
			},
			OnSubmit: func(text string) {
				draft.Set(text)
				commitText(text)
			},
			OnBlur: func() {
				if dirty.Get() {
					commitText(draft.Get())
				}
			},
		}
		clearBtn := removeButton(testPrefix+"-clear", ed.T("materialExtra.clearColorLabel", l10n.Param("label", strings.ToLower(label))), func() bool {
			return disabled() || getStr() == ""
		}, func() {
			ed.report(setStr(""))
		})
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        4,
			},
			Children: []core.Node{
				well,
				core.View{
					Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: []core.Node{input},
				},
				clearBtn,
			},
		}
	}

	unitSliderRow := func(testPrefix, label string, get func() float32, set func(float32) error) core.Node {
		return fieldRow(label, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(80)},
					Children: []core.Node{
						ui.Slider{
							TestID:   testPrefix + "-slider",
							Label:    label,
							Min:      0,
							Max:      1,
							Step:     0.01,
							Disabled: disabled,
							Value: func() float64 {
								_ = rev.Get()
								return float64(get())
							},
							ValueText: func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) },
							OnChange: func(v float64) {
								ed.report(set(float32(clampFiniteRange(v, 0, 1))))
							},
						},
					},
				},
				core.View{
					Style: core.Style{Width: core.Pt(110)},
					Children: []core.Node{
						ui.NumberInput{
							TestID:   testPrefix,
							Label:    ed.T("materialExtra.valueLabel", l10n.Param("label", label)),
							Min:      0,
							Max:      1,
							Step:     0.05,
							Format:   func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 32) },
							Disabled: disabled,
							Style:    core.Style{Width: core.Pct(100)},
							Value: func() float64 {
								_ = rev.Get()
								return float64(get())
							},
							OnChange: func(v float64) {
								ed.report(set(float32(clampFiniteRange(v, 0, 1))))
							},
						},
					},
				},
			},
		})
	}

	var texturesKey string
	var textures []string
	textureSelect := ui.Select[string]{
		TestID:      "material-texture",
		Label:       ed.T("materialExtra.texture"),
		Placeholder: ed.T("materialExtra.none"),
		Searchable:  true,
		Disabled:    disabled,
		Style:       core.Style{Width: core.Pct(100)},
		OptionsFunc: func() []ui.Option[string] {
			cur := currentMat().Texture
			if key := ed.ProjectPath + "\x00" + strconv.FormatUint(ed.filesRev, 10); key != texturesKey {
				texturesKey, textures = key, ed.ProjectTextures()
			}
			opts := make([]ui.Option[string], 0, len(textures)+1)
			listed := false
			for _, t := range textures {
				listed = listed || t == cur
				opts = append(opts, ui.Option[string]{Value: t, Label: t})
			}
			if cur != "" && !listed {
				opts = append([]ui.Option[string]{{Value: cur, Label: cur}}, opts...)
			}
			return opts
		},
		Value: func() string {
			return currentMat().Texture
		},
		OnChange: func(tex string) { ed.report(ed.SetMaterialTexture(tex)) },
		OnClear:  func() { ed.report(ed.SetMaterialTexture("")) },
	}

	blendModes := resource.BlendModes()
	blendOpts := make([]ui.Option[string], 0, len(blendModes))
	for _, b := range blendModes {
		blendOpts = append(blendOpts, ui.Option[string]{Value: b, Label: b})
	}
	blendSelect := ui.Select[string]{
		TestID:     "material-blend",
		Label:      ed.T("materialExtra.blendMode"),
		Searchable: true,
		Disabled:   disabled,
		Style:      core.Style{Width: core.Pct(100)},
		Options:    blendOpts,
		Value: func() string {
			if b := currentMat().Blend; b != "" {
				return b
			}
			return "sourceOver"
		},
		OnChange: func(b string) { ed.report(ed.SetMaterialBlend(b)) },
	}

	leftCol := core.View{
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 6},
		Children: []core.Node{
			fieldRow(ed.T("material.field.name"), ui.Input{
				TestID:      "material-name",
				Label:       ed.T("material.field.nameLabel"),
				Placeholder: ed.T("material.field.namePlaceholder"),
				Disabled:    disabled,
				Value: func() string {
					return currentMat().Name
				},
				OnChange: func(v string) { ed.report(ed.SetMaterialName(v)) },
			}),
			fieldRow(ed.T("material.field.baseColor"), colorControl(
				"material-base-color",
				ed.T("material.field.baseColor"),
				"#ffffff",
				false,
				func() string { return currentMat().BaseColor },
				ed.SetMaterialBaseColor,
			)),
			fieldRow(ed.T("material.field.emissive"), colorControl(
				"material-emissive",
				ed.T("material.field.emissiveLabel"),
				"#000000",
				true,
				func() string { return currentMat().Emissive },
				ed.SetMaterialEmissive,
			)),
			fieldRow(ed.T("material.field.texture"), textureSelect),
		},
	}

	rightCol := core.View{
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 6},
		Children: []core.Node{
			unitSliderRow("material-metallic", ed.T("material.field.metallic"), func() float32 { return currentMat().Metallic }, ed.SetMaterialMetallic),
			unitSliderRow("material-roughness", ed.T("material.field.roughness"), func() float32 { return currentMat().EffectiveRoughness() }, ed.SetMaterialRoughness),
			unitSliderRow("material-opacity", ed.T("material.field.opacity"), func() float32 { return currentMat().EffectiveOpacity() }, ed.SetMaterialOpacity),
			fieldRow(ed.T("material.field.blend"), blendSelect),
			fieldRow(ed.T("material.field.flags"), core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14},
				Children: []core.Node{
					ui.Checkbox{
						TestID:   "material-double-sided",
						Text:     ed.T("material.field.doubleSided"),
						Label:    ed.T("material.field.doubleSided"),
						Disabled: disabled,
						Checked:  func() bool { return currentMat().DoubleSided },
						OnChange: func(on bool) { ed.report(ed.SetMaterialDoubleSided(on)) },
					},
					ui.Checkbox{
						TestID:   "material-unlit",
						Text:     ed.T("material.field.unlit"),
						Label:    ed.T("material.field.unlit"),
						Disabled: disabled,
						Checked:  func() bool { return currentMat().Unlit },
						OnChange: func(on bool) { ed.report(ed.SetMaterialUnlit(on)) },
					},
				},
			}),
		},
	}

	sectionHdr := func(title string) core.Node {
		return core.Text{
			Content: title,
			Style: core.Style{
				FontSize:      10.5,
				FontWeight:    700,
				LetterSpacing: 0.6,
				Color:         colors.Muted(),
				Padding:       core.Edges{Top: 6, Bottom: 2},
			},
		}
	}
	formatNum := func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 32) }
	editMat := func(label string, fn func(*resource.Material)) {
		ed.report(ed.EditMaterial(label, func(m *resource.Material) error {
			fn(m)
			return nil
		}))
	}

	pbrAdvSection := core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			sectionHdr(ed.T("material.section.pbrAdv")),
			unitSliderRow("material-clearcoat", ed.T("material.field.clearcoat"), func() float32 { return currentMat().Clearcoat }, func(v float32) error {
				return ed.EditMaterial("Set material clearcoat", func(m *resource.Material) error { m.Clearcoat = v; return nil })
			}),
			unitSliderRow("material-clearcoat-roughness", ed.T("material.field.clearcoatRoughness"), func() float32 { return currentMat().ClearcoatRoughness }, func(v float32) error {
				return ed.EditMaterial("Set material clearcoat roughness", func(m *resource.Material) error { m.ClearcoatRoughness = v; return nil })
			}),
			unitSliderRow("material-transmission", ed.T("material.field.transmission"), func() float32 { return currentMat().Transmission }, func(v float32) error {
				return ed.EditMaterial("Set material transmission", func(m *resource.Material) error { m.Transmission = v; return nil })
			}),
			fieldRow(ed.T("material.field.ior"), ui.NumberInput{
				TestID:   "material-ior",
				Label:    ed.T("material.field.ior"),
				Min:      1.0,
				Max:      3.0,
				Step:     0.05,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if v := currentMat().IOR; v > 0 {
						return float64(v)
					}
					return 1.5
				},
				OnChange: func(v float64) {
					if v < 1.0 {
						v = 1.0
					}
					editMat("Set material IOR", func(m *resource.Material) { m.IOR = float32(v) })
				},
			}),
			fieldRow(ed.T("material.field.anisotropy"), ui.NumberInput{
				TestID:   "material-anisotropy",
				Label:    ed.T("material.field.anisotropy"),
				Min:      -1,
				Max:      1,
				Step:     0.05,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if a := currentMat().Anisotropy; a != nil {
						return float64(a.Strength)
					}
					return 0
				},
				OnChange: func(v float64) {
					editMat("Set material anisotropy", func(m *resource.Material) {
						if v == 0 {
							m.Anisotropy = nil
							return
						}
						if m.Anisotropy == nil {
							m.Anisotropy = &resource.AnisotropySettings{}
						}
						m.Anisotropy.Strength = float32(v)
					})
				},
			}),
			fieldRow(ed.T("material.field.vertexColors"), ui.Checkbox{
				TestID:   "material-vertex-colors",
				Text:     ed.T("material.field.vertexColors"),
				Label:    ed.T("material.field.vertexColors"),
				Disabled: disabled,
				Checked:  func() bool { return currentMat().VertexColors },
				OnChange: func(on bool) {
					editMat("Set material vertex colors", func(m *resource.Material) { m.VertexColors = on })
				},
			}),
		},
	}

	mapsSection := core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			sectionHdr(ed.T("material.section.maps")),
			fieldRow(ed.T("material.field.normalMap"), ui.Input{
				TestID:      "material-normal-map",
				Label:       ed.T("material.field.normalMap"),
				Placeholder: "textures/normal.png",
				Disabled:    disabled,
				Value: func() string {
					if nm := currentMat().NormalMap; nm != nil {
						return nm.Texture
					}
					return ""
				},
				OnSubmit: func(v string) {
					v = strings.TrimSpace(v)
					editMat("Set material normal map", func(m *resource.Material) {
						if v == "" {
							m.NormalMap = nil
							return
						}
						if m.NormalMap == nil {
							m.NormalMap = &resource.TextureMap{}
						}
						m.NormalMap.Texture = v
					})
				},
			}),
			fieldRow(ed.T("material.field.ormMap"), ui.Input{
				TestID:      "material-orm-map",
				Label:       ed.T("material.field.ormMap"),
				Placeholder: "textures/orm.png",
				Disabled:    disabled,
				Value:       func() string { return currentMat().ORMMap },
				OnSubmit: func(v string) {
					editMat("Set material ORM map", func(m *resource.Material) { m.ORMMap = strings.TrimSpace(v) })
				},
			}),
			fieldRow(ed.T("material.field.metallicMap"), ui.Input{
				TestID:      "material-metallic-map",
				Label:       ed.T("material.field.metallicMap"),
				Placeholder: "textures/metallic.png",
				Disabled:    disabled,
				Value:       func() string { return currentMat().MetallicMap },
				OnSubmit: func(v string) {
					editMat("Set material metallic map", func(m *resource.Material) { m.MetallicMap = strings.TrimSpace(v) })
				},
			}),
			fieldRow(ed.T("material.field.roughnessMap"), ui.Input{
				TestID:      "material-roughness-map",
				Label:       ed.T("material.field.roughnessMap"),
				Placeholder: "textures/roughness.png",
				Disabled:    disabled,
				Value:       func() string { return currentMat().RoughnessMap },
				OnSubmit: func(v string) {
					editMat("Set material roughness map", func(m *resource.Material) { m.RoughnessMap = strings.TrimSpace(v) })
				},
			}),
			fieldRow(ed.T("material.field.emissiveMap"), ui.Input{
				TestID:      "material-emissive-map",
				Label:       ed.T("material.field.emissiveMap"),
				Placeholder: "textures/emissive.png",
				Disabled:    disabled,
				Value: func() string {
					if em := currentMat().EmissiveMap; em != nil {
						return em.Texture
					}
					return ""
				},
				OnSubmit: func(v string) {
					v = strings.TrimSpace(v)
					editMat("Set material emissive map", func(m *resource.Material) {
						if v == "" {
							m.EmissiveMap = nil
							return
						}
						if m.EmissiveMap == nil {
							m.EmissiveMap = &resource.TextureMap{}
						}
						m.EmissiveMap.Texture = v
					})
				},
			}),
		},
	}

	stylizedSection := core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			sectionHdr(ed.T("material.section.stylized")),
			fieldRow(ed.T("material.field.shading"), ui.Select[string]{
				TestID:   "material-shading",
				Label:    ed.T("material.field.shading"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "", Label: "pbr"},
					{Value: "unlit", Label: "unlit"},
					{Value: "toon", Label: "toon"},
				},
				Value: func() string { return currentMat().Shading },
				OnChange: func(v string) {
					editMat("Set material shading", func(m *resource.Material) {
						m.Shading = v
						if v == "toon" && m.Toon.Bands == 0 {
							m.Toon.Bands = 3
						}
					})
				},
			}),
			fieldRow(ed.T("material.field.toonBands"), ui.NumberInput{
				TestID:   "material-toon-bands",
				Label:    ed.T("material.field.toonBands"),
				Min:      0,
				Max:      16,
				Step:     1,
				Format:   formatNum,
				Disabled: disabled,
				Value:    func() float64 { return float64(currentMat().Toon.Bands) },
				OnChange: func(v float64) {
					if v < 0 {
						v = 0
					}
					editMat("Set material toon bands", func(m *resource.Material) { m.Toon.Bands = float32(v) })
				},
			}),
			fieldRow(ed.T("material.field.toonRim"), ui.NumberInput{
				TestID:   "material-toon-rim",
				Label:    ed.T("material.field.toonRim"),
				Min:      0,
				Max:      1,
				Step:     0.05,
				Format:   formatNum,
				Disabled: disabled,
				Value:    func() float64 { return float64(currentMat().Toon.Rim) },
				OnChange: func(v float64) {
					v = max(0, min(1, v))
					editMat("Set material toon rim", func(m *resource.Material) { m.Toon.Rim = float32(v) })
				},
			}),
			fieldRow(ed.T("material.field.outlineWidth"), ui.NumberInput{
				TestID:   "material-outline-width",
				Label:    ed.T("material.field.outlineWidth"),
				Min:      0,
				Step:     0.5,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if o := currentMat().Outline; o != nil {
						return float64(o.Width)
					}
					return 0
				},
				OnChange: func(v float64) {
					editMat("Set material outline", func(m *resource.Material) {
						if v <= 0 {
							m.Outline = nil
							return
						}
						if m.Outline == nil {
							m.Outline = &resource.OutlineSettings{Color: "#000000", Space: "screen"}
						}
						m.Outline.Width = float32(v)
					})
				},
			}),
			fieldRow(ed.T("material.field.outlineColor"), ui.Input{
				TestID:      "material-outline-color",
				Label:       ed.T("material.field.outlineColor"),
				Placeholder: "#000000",
				Disabled:    disabled,
				Value: func() string {
					if o := currentMat().Outline; o != nil {
						return o.Color
					}
					return ""
				},
				OnSubmit: func(v string) {
					v = strings.TrimSpace(v)
					editMat("Set material outline color", func(m *resource.Material) {
						if m.Outline != nil {
							m.Outline.Color = v
						}
					})
				},
			}),
			fieldRow(ed.T("material.field.outlineSpace"), ui.Select[string]{
				TestID:   "material-outline-space",
				Label:    ed.T("material.field.outlineSpace"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "screen", Label: "screen"},
					{Value: "world", Label: "world"},
				},
				Value: func() string {
					if o := currentMat().Outline; o != nil && o.Space != "" {
						return o.Space
					}
					return "screen"
				},
				OnChange: func(v string) {
					editMat("Set material outline space", func(m *resource.Material) {
						if m.Outline != nil {
							m.Outline.Space = v
						}
					})
				},
			}),
			fieldRow(ed.T("material.field.rimAmount"), ui.NumberInput{
				TestID:   "material-rim-amount",
				Label:    ed.T("material.field.rimAmount"),
				Min:      0,
				Max:      1,
				Step:     0.05,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if r := currentMat().Rim; r != nil {
						return float64(r.Amount)
					}
					return 0
				},
				OnChange: func(v float64) {
					v = max(0, min(1, v))
					editMat("Set material rim", func(m *resource.Material) {
						if v == 0 {
							m.Rim = nil
							return
						}
						if m.Rim == nil {
							m.Rim = &resource.RimSettings{}
						}
						m.Rim.Amount = float32(v)
					})
				},
			}),
			fieldRow(ed.T("material.field.rimTint"), ui.NumberInput{
				TestID:   "material-rim-tint",
				Label:    ed.T("material.field.rimTint"),
				Min:      0,
				Max:      1,
				Step:     0.05,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if r := currentMat().Rim; r != nil {
						return float64(r.Tint)
					}
					return 0
				},
				OnChange: func(v float64) {
					v = max(0, min(1, v))
					editMat("Set material rim tint", func(m *resource.Material) {
						if m.Rim != nil {
							m.Rim.Tint = float32(v)
						}
					})
				},
			}),
			fieldRow(ed.T("material.field.backlightColor"), ui.Input{
				TestID:      "material-backlight-color",
				Label:       ed.T("material.field.backlightColor"),
				Placeholder: "#ffaa66",
				Disabled:    disabled,
				Value: func() string {
					if bl := currentMat().Backlight; bl != nil {
						return bl.Color
					}
					return ""
				},
				OnSubmit: func(v string) {
					v = strings.TrimSpace(v)
					editMat("Set material backlight", func(m *resource.Material) {
						if v == "" {
							m.Backlight = nil
							return
						}
						if m.Backlight == nil {
							m.Backlight = &resource.BacklightSettings{}
						}
						m.Backlight.Color = v
					})
				},
			}),
			fieldRow(ed.T("material.field.backlightStrength"), ui.NumberInput{
				TestID:   "material-backlight-strength",
				Label:    ed.T("material.field.backlightStrength"),
				Min:      0,
				Max:      8,
				Step:     0.1,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if bl := currentMat().Backlight; bl != nil {
						return float64(bl.EffectiveStrength())
					}
					return 1
				},
				OnChange: func(v float64) {
					f := float32(max(0, v))
					editMat("Set material backlight strength", func(m *resource.Material) {
						if m.Backlight != nil {
							m.Backlight.Strength = &f
						}
					})
				},
			}),
		},
	}

	renderStateSection := core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			sectionHdr(ed.T("material.section.renderState")),
			fieldRow(ed.T("material.field.alphaMode"), ui.Select[string]{
				TestID:   "material-alpha-mode",
				Label:    ed.T("material.field.alphaMode"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "", Label: "auto"},
					{Value: "opaque", Label: "opaque"},
					{Value: "cutout", Label: "cutout"},
					{Value: "hash", Label: "hash"},
					{Value: "blend", Label: "blend"},
				},
				Value: func() string { return currentMat().Alpha.Mode },
				OnChange: func(v string) {
					editMat("Set material alpha mode", func(m *resource.Material) { m.Alpha.Mode = v })
				},
			}),
			fieldRow(ed.T("material.field.alphaCutoff"), ui.NumberInput{
				TestID:   "material-alpha-cutoff",
				Label:    ed.T("material.field.alphaCutoff"),
				Min:      0,
				Max:      1,
				Step:     0.05,
				Format:   formatNum,
				Disabled: disabled,
				Value: func() float64 {
					if c := currentMat().Alpha.Cutoff; c != nil {
						return float64(*c)
					}
					return 0.5
				},
				OnChange: func(v float64) {
					f := float32(max(0, min(1, v)))
					editMat("Set material alpha cutoff", func(m *resource.Material) { m.Alpha.Cutoff = &f })
				},
			}),
			fieldRow(ed.T("material.field.cull"), ui.Select[string]{
				TestID:   "material-cull",
				Label:    ed.T("material.field.cull"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "", Label: "back (default)"},
					{Value: "back", Label: "back"},
					{Value: "front", Label: "front"},
					{Value: "none", Label: "none"},
				},
				Value: func() string { return currentMat().Cull },
				OnChange: func(v string) {
					editMat("Set material cull", func(m *resource.Material) { m.Cull = v })
				},
			}),
			fieldRow(ed.T("material.field.depthWrite"), ui.Select[string]{
				TestID:   "material-depth-write",
				Label:    ed.T("material.field.depthWrite"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "", Label: "auto"},
					{Value: "on", Label: "on"},
					{Value: "off", Label: "off"},
				},
				Value: func() string { return currentMat().Depth.Write },
				OnChange: func(v string) {
					editMat("Set material depth write", func(m *resource.Material) { m.Depth.Write = v })
				},
			}),
			fieldRow(ed.T("material.field.depthTest"), ui.Checkbox{
				TestID:   "material-depth-test",
				Text:     ed.T("material.field.depthTest"),
				Label:    ed.T("material.field.depthTest"),
				Disabled: disabled,
				Checked: func() bool {
					t := currentMat().Depth.Test
					return t == nil || *t
				},
				OnChange: func(on bool) {
					editMat("Set material depth test", func(m *resource.Material) {
						if on {
							m.Depth.Test = nil
						} else {
							off := false
							m.Depth.Test = &off
						}
					})
				},
			}),
			fieldRow(ed.T("material.field.uvScale"), core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					ui.NumberInput{
						TestID:   "material-uv-scale-x",
						Label:    ed.T("material.field.uvScaleX"),
						Step:     0.25,
						Format:   formatNum,
						Disabled: disabled,
						Value: func() float64 {
							if s := currentMat().UV.Scale[0]; s != 0 {
								return float64(s)
							}
							return 1
						},
						OnChange: func(v float64) {
							editMat("Set material UV scale", func(m *resource.Material) {
								if m.UV.Scale[1] == 0 {
									m.UV.Scale[1] = 1
								}
								m.UV.Scale[0] = float32(v)
							})
						},
					},
					ui.NumberInput{
						TestID:   "material-uv-scale-y",
						Label:    ed.T("material.field.uvScaleY"),
						Step:     0.25,
						Format:   formatNum,
						Disabled: disabled,
						Value: func() float64 {
							if s := currentMat().UV.Scale[1]; s != 0 {
								return float64(s)
							}
							return 1
						},
						OnChange: func(v float64) {
							editMat("Set material UV scale", func(m *resource.Material) {
								if m.UV.Scale[0] == 0 {
									m.UV.Scale[0] = 1
								}
								m.UV.Scale[1] = float32(v)
							})
						},
					},
				},
			}),
			fieldRow(ed.T("material.field.filter"), ui.Select[string]{
				TestID:   "material-filter",
				Label:    ed.T("material.field.filter"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "", Label: "default"},
					{Value: "nearest", Label: "nearest"},
					{Value: "linear", Label: "linear"},
					{Value: "nearestMipmap", Label: "nearestMipmap"},
					{Value: "linearMipmap", Label: "linearMipmap"},
				},
				Value: func() string { return currentMat().Filter },
				OnChange: func(v string) {
					editMat("Set material filter", func(m *resource.Material) { m.Filter = v })
				},
			}),
			fieldRow(ed.T("material.field.triplanar"), ui.Checkbox{
				TestID:   "material-triplanar",
				Text:     ed.T("material.field.triplanar"),
				Label:    ed.T("material.field.triplanar"),
				Disabled: disabled,
				Checked:  func() bool { return currentMat().UV.Triplanar },
				OnChange: func(on bool) {
					editMat("Set material triplanar UV", func(m *resource.Material) { m.UV.Triplanar = on })
				},
			}),
			sectionHdr(ed.T("material.section.custom")),
			fieldRow(ed.T("material.field.procedural"), ui.Select[string]{
				TestID:   "material-procedural",
				Label:    ed.T("material.field.procedural"),
				Disabled: disabled,
				Style:    core.Style{Width: core.Pct(100)},
				Options: []ui.Option[string]{
					{Value: "", Label: ed.T("envPanel.none")},
					{Value: "checker", Label: "checker"},
					{Value: "gradient", Label: "gradient"},
					{Value: "noise", Label: "noise"},
				},
				Value: func() string {
					if p := currentMat().Procedural; p != nil {
						return p.Kind
					}
					return ""
				},
				OnChange: func(v string) {
					editMat("Set material procedural", func(m *resource.Material) {
						if v == "" {
							m.Procedural = nil
							return
						}
						m.Texture = ""
						m.Shader = ""
						m.Procedural = &resource.ProceduralTexture{
							Kind:   v,
							Size:   256,
							Colors: []string{"#3b4252", "#88c0d0"},
						}
					})
				},
			}),
			fieldRow(ed.T("material.field.shader"), ui.Input{
				TestID:      "material-shader",
				Label:       ed.T("material.field.shader"),
				Placeholder: ed.T("material.shaderPlaceholder"),
				Disabled:    disabled,
				Value:       func() string { return currentMat().Shader },
				OnSubmit: func(v string) {
					v = strings.TrimSpace(v)
					editMat("Set material shader", func(m *resource.Material) {
						m.Shader = v
						if v != "" {
							clearBuiltinShading(m)
						}
					})
				},
			}),
		},
	}

	fieldsArea := ui.ScrollView{
		TestID:    "material-fields-scroll",
		EdgeColor: colors.Raised,
		Style: core.Style{
			FlexGrow:  1,
			FlexBasis: core.Pt(0),
		},
		ContentStyle: core.Style{
			Padding: core.Edges{Right: 6},
			Gap:     10,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction: core.Row,
					Gap:       14,
				},
				Children: []core.Node{
					leftCol,
					rightCol,
				},
			},
			core.View{
				Style: core.Style{
					Direction: core.Row,
					Gap:       14,
				},
				Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 8}, Children: []core.Node{pbrAdvSection, mapsSection}},
					core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 8}, Children: []core.Node{stylizedSection, renderStateSection}},
				},
			},
		},
	}

	return core.View{
		TestID: "material-panel",
		Style: dockedStyle(cx, core.Style{
			Height:      core.Pt(272),
			Background:  colors.Raised(),
			Borders:     core.Edges{Top: 1},
			BorderColor: colors.Line(),
			Padding:     core.Symmetric(8, 12),
			Gap:         8,
		}),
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
					previewColumn,
					fieldsArea,
				},
			},
		},
	}
}

func drawMaterialPreviewCanvas(d *core.Drawing, size core.Size, ed *Editor) {
	if d == nil || ed == nil || ed.material == nil {
		return
	}
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	spec := ed.activePalette()
	// Draw transparency checkerboard so opacity and blend modes are legible.
	const cell float32 = 12
	for y := float32(0); y < h; y += cell {
		for x := float32(0); x < w; x += cell {
			col := spec.Viewport
			if (int(x/cell)+int(y/cell))%2 == 1 {
				col = spec.LineRaised
			}
			d.SetFillColor(col).FillRect(x, y, min(cell, w-x), min(cell, h-y))
		}
	}

	shape := ed.MaterialPreviewShape()
	if shape != MaterialPreviewSprite {
		img, err := ed.MaterialPreviewImage(MaterialPreviewSize)
		if err != nil {
			d.SetFillColor(spec.Removed.Fg).FillText(ed.T("materialExtra.previewError"), 8, 20, core.Font{Size: 11})
			return
		}
		if img != nil {
			side := min(w, h)
			px := float32(img.Bounds().Dx())
			src := core.ImageSource{Pixels: img, Version: ed.material.previewVersion}
			d.DrawImageFrom(src, 0, 0, px, px, (w-side)/2, (h-side)/2, side, side)
		}
		return
	}

	// 2D sprite preview: render texture, selected sprite, or colored card with opacity & blend op.
	mat := ed.material.mat
	pad := float32(18)
	side := max(min(w, h)-2*pad, 16)
	rx, ry := (w-side)/2, (h-side)/2

	d.Save()
	if op := mat.BlendOp(); op != core.CompositeSourceOver {
		d.SetComposite(op)
	}
	if alpha := mat.EffectiveOpacity(); alpha < 1 {
		d.SetAlpha(alpha)
	}
	if tex := ed.resolveMaterialTextureImage(mat.Texture); tex != nil {
		tw, th := float32(tex.Bounds().Dx()), float32(tex.Bounds().Dy())
		src := core.ImageSource{Pixels: tex, Version: ed.material.previewVersion}
		if mat.BaseColor != "" {
			d.DrawTintedImageFrom(src, mat.Color(), 0, 0, tw, th, rx, ry, side, side)
		} else {
			d.DrawImageFrom(src, 0, 0, tw, th, rx, ry, side, side)
		}
	} else if entry, ok := ed.materialPreviewSpriteEntry(); ok {
		f := entry.Rect
		scale := min(side/max(f.W, 1), side/max(f.H, 1))
		dw, dh := f.W*scale, f.H*scale
		dx, dy := (w-dw)/2, (h-dh)/2
		if mat.BaseColor != "" {
			d.DrawTintedImageFrom(entry.Image, mat.Color(), f.X, f.Y, f.W, f.H, dx, dy, dw, dh)
		} else {
			d.DrawImageFrom(entry.Image, f.X, f.Y, f.W, f.H, dx, dy, dw, dh)
		}
	} else {
		d.SetFillColor(mat.Color()).FillRect(rx, ry, side, side)
	}
	if em, ok := mat.EmissiveColor(); ok {
		d.SetStrokeColor(em).SetLineWidth(2.5).StrokeRect(rx, ry, side, side)
	}
	d.Restore()

	// Subtle badge showing the filename or "2D" at the bottom-left.
	label := "2D"
	if ed.material.relPath != "" {
		label = path.Base(ed.material.relPath)
	}
	d.Save()
	d.SetFillColor(ui.Alpha(spec.PillBg, 0.85)).FillRect(4, h-18, w-8, 14)
	d.SetFillColor(spec.TextSecondary).FillText(label, 8, h-7, core.Font{Size: 10})
	d.Restore()
}

// clearBuiltinShading resets every built-in PBR field, so a material that just took a custom shader passes resource.Material.Validate, which refuses a shader together with any of them.
func clearBuiltinShading(m *resource.Material) {
	m.Texture = ""
	m.Procedural = nil
	m.Metallic = 0
	m.Clearcoat = 0
	m.ClearcoatRoughness = 0
	m.ClearcoatMap = nil
	m.ClearcoatRoughnessMap = nil
	m.ClearcoatNormalMap = nil
	m.TransmissionMap = nil
	m.TextureUV = nil
	m.ORMMapUV = nil
	m.Roughness = nil
	m.Transmission = 0
	m.IOR = 0
	m.Emissive = ""
	m.EmissiveStrength = nil
	m.Unlit = false
	m.NormalMap = nil
	m.ORMMap = ""
	m.MetallicMap = ""
	m.RoughnessMap = ""
	m.EmissiveMap = nil
	m.HeightMap = nil
	m.TintMask = nil
	m.Displacement = nil
	m.Shading = ""
	m.Toon = resource.ToonSettings{}
	m.Outline = nil
	m.Rim = nil
	m.Backlight = nil
	m.Anisotropy = nil
	m.Specular = nil
	m.Volume = nil
	m.Sheen = nil
	m.Subsurface = nil
	m.Bevel = nil
	m.AmbientOcclusion = nil
	m.VertexColors = false
	m.DepthLayer = 0
}
