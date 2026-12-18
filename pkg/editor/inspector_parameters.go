package editor

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// paramBindingAdornment returns a trailing chip (when bound to a declared parameter)
// or a compact "Promote to parameter" button (when eligible on a local non-instancing object).
func paramBindingAdornment(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	objID, component, property, field, testKey string,
	disabled func() bool,
) core.Node {
	spec := ed.Palette(cx)
	binding := sceneformat.ParameterBinding{
		Object:    objID,
		Component: component,
		Property:  property,
		Field:     field,
	}
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			if _, bound := ed.ParameterBindingFor(objID, component, property, field); bound {
				return true
			}
			_, _, ok := ed.CanPromoteField(binding)
			return ok
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					_ = rev.Get()
					_, bound := ed.ParameterBindingFor(objID, component, property, field)
					return bound
				},
				Then: func(cx *core.Scope) core.Node {
					p, ok := ed.ParameterBindingFor(objID, component, property, field)
					if !ok {
						return nil
					}
					tip := ed.T("parameters.boundChip", l10n.Param("name", p.Name))
					return withTooltip(core.View{
						TestID: "inspector-param-chip-" + p.Name,
						Style: core.Style{
							Padding:      core.Symmetric(2, 5),
							CornerRadius: 4,
							Background:   spec.Raised,
							BorderWidth:  1,
							BorderColor:  spec.Accent.Fg,
							FlexShrink:   core.NoShrink,
						},
						Children: []core.Node{
							core.Text{
								Content:  p.Name,
								MaxLines: 1,
								Style: core.Style{
									FontSize: 10,
									Color:    spec.Accent.Fg,
								},
							},
						},
					}, tip)
				},
				Else: func(cx *core.Scope) core.Node {
					return withTooltip(ui.IconButton{
						TestID:   "inspector-promote-" + testKey,
						Icon:     lucide.Upload,
						Size:     20,
						IconSize: 11,
						Label:    ed.T("parameters.promote"),
						Disabled: disabled,
						OnPress: func() {
							_, err := ed.PromoteFieldToParameter(binding, "", "")
							ed.report(err)
						},
					}, ed.T("parameters.promote"))
				},
			}
		},
	}
}

// controlWithParamAdornment places a promote button or bound parameter chip beside control
// for local non-instancing objects.
func controlWithParamAdornment(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	isLocal, isInstanceRoot bool,
	objID, component, property, field, testKey string,
	disabled func() bool,
	control core.Node,
) core.Node {
	if !isLocal || isInstanceRoot || field == "" {
		return control
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        4,
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			MinWidth:   core.Pt(0),
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{control},
			},
			paramBindingAdornment(cx, ed, rev, objID, component, property, field, testKey, disabled),
		},
	}
}

// instanceParametersSection renders the reused scene's declared parameters for a local
// scene-instancing object (above its raw overrides and transform sections).
func instanceParametersSection(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	objID, sourceScene, q string,
	filtering bool,
	disabled func() bool,
) core.Node {
	declared, err := ed.SourceSceneParameters(sourceScene)
	if err != nil || len(declared) == 0 {
		return nil
	}
	title := ed.T("parameters.section")

	var rows []core.Node
	for _, param := range declared {
		p := param
		if !matchesInspectorFilter(q, title, "", p.Name, p.Description, string(p.Type)) {
			continue
		}
		getVal := func() any {
			_ = rev.Get()
			if o, _, _ := ed.FindObject(objID); o != nil && o.Parameters != nil {
				if v, ok := o.Parameters[p.Name]; ok {
					return v
				}
			}
			return p.Default
		}
		isSet := func() bool {
			_ = rev.Get()
			o, _, _ := ed.FindObject(objID)
			if o == nil || o.Parameters == nil {
				return false
			}
			_, ok := o.Parameters[p.Name]
			return ok
		}
		setVal := func(v any) {
			ed.report(ed.SetInstanceParameter(objID, p.Name, v))
		}
		rows = append(rows, parameterValueRow(cx, ed, rev, "inspector-param-"+p.Name, p, disabled, getVal, isSet, setVal))
	}
	if len(rows) == 0 {
		return nil
	}
	return inspectorTitledSection(
		cx, ed, rev, "instance-parameters", "inspector-instance-parameters", title, "", len(rows),
		nil, nil, nil, filtering, rows,
	)
}

// sceneDeclaredParametersSection renders the open scene's own declared parameters and
// (when inheriting a parameterized base scene) the base scene's parameter values in the
// Scene Settings inspector.
func sceneDeclaredParametersSection(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	disabled func() bool,
) []core.Node {
	if ed == nil || ed.Doc == nil {
		return nil
	}
	colors := ui.ColorsOf(cx)
	var out []core.Node

	if ed.Doc.Inherits != "" {
		if baseParams, err := ed.SourceSceneParameters(ed.Doc.Inherits); err == nil && len(baseParams) > 0 {
			var rows []core.Node
			for _, param := range baseParams {
				p := param
				getVal := func() any {
					_ = rev.Get()
					if ed.Doc != nil && ed.Doc.ParameterValues != nil {
						if v, ok := ed.Doc.ParameterValues[p.Name]; ok {
							return v
						}
					}
					return p.Default
				}
				isSet := func() bool {
					_ = rev.Get()
					if ed.Doc == nil || ed.Doc.ParameterValues == nil {
						return false
					}
					_, ok := ed.Doc.ParameterValues[p.Name]
					return ok
				}
				setVal := func(v any) {
					ed.report(ed.SetInstanceParameter("", p.Name, v))
				}
				rows = append(rows, parameterValueRow(cx, ed, rev, "inspector-base-param-"+p.Name, p, disabled, getVal, isSet, setVal))
			}
			out = append(out, core.View{
				TestID: "inspector-inherited-parameters",
				Style:  core.Style{Gap: 6},
				Children: append([]core.Node{
					core.Text{
						Content: ed.T("parameters.inheritedSection"),
						Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
					},
				}, rows...),
			})
		}
	}

	if len(ed.Doc.Parameters) > 0 {
		var rows []core.Node
		for _, param := range ed.Doc.Parameters {
			p := param
			getVal := func() any {
				_ = rev.Get()
				if ed.Doc != nil {
					for i := range ed.Doc.Parameters {
						if ed.Doc.Parameters[i].Name == p.Name {
							return ed.Doc.Parameters[i].Default
						}
					}
				}
				return p.Default
			}
			setVal := func(v any) {
				if v == nil {
					return
				}
				ed.report(ed.SetSceneParameterDefault(p.Name, v))
			}
			rows = append(rows, parameterValueRow(cx, ed, rev, "inspector-scene-param-"+p.Name, p, disabled, getVal, nil, setVal))
		}
		out = append(out, core.View{
			TestID: "inspector-scene-parameters",
			Style:  core.Style{Gap: 6},
			Children: append([]core.Node{
				core.Text{
					Content: ed.T("parameters.section"),
					Style:   core.Style{FontSize: 11, FontWeight: 700, Color: colors.Muted()},
				},
			}, rows...),
		})
	}
	return out
}

func parameterValueRow(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	testID string,
	p sceneformat.SceneParameter,
	disabled func() bool,
	get func() any,
	isSet func() bool,
	set func(any),
) core.Node {
	spec := ed.Palette(cx)
	colors := ui.ColorsOf(cx)
	var dot core.Node
	var resetBtn core.Node
	if isSet != nil {
		dot = core.Show{
			When: isSet,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: testID + "-dot",
					Style: core.Style{
						Width:        core.Pt(6),
						Height:       core.Pt(6),
						CornerRadius: 3,
						Background:   colors.Warn(),
						FlexShrink:   core.NoShrink,
					},
				}
			},
		}
		resetBtn = core.Show{
			When: isSet,
			Then: func(cx *core.Scope) core.Node {
				return ui.IconButton{
					TestID:   testID + "-reset",
					Icon:     lucide.RotateCcw,
					Size:     20,
					IconSize: 12,
					Label:    ed.T("parameters.reset", l10n.Param("name", p.Name)),
					Disabled: disabled,
					OnPress:  func() { set(nil) },
				}
			},
		}
	}

	labelText := withTooltip(core.Text{
		Content:  p.Name,
		MaxLines: 1,
		Style:    core.Style{FlexShrink: core.Shrink(1), FontSize: 12, Color: spec.TextMuted},
	}, p.Description)
	labelCell := core.View{
		Style: core.Style{
			Width:      core.Pt(76),
			FlexShrink: core.NoShrink,
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        4,
		},
		Children: []core.Node{dot, labelText},
	}

	ctrl := parameterControl(cx, ed, rev, testID, p, disabled, get, set)
	rightChildren := []core.Node{
		core.View{
			Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			Children: []core.Node{ctrl},
		},
	}
	if resetBtn != nil {
		rightChildren = append(rightChildren, resetBtn)
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        8,
		},
		Children: []core.Node{
			labelCell,
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        4,
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
				},
				Children: rightChildren,
			},
		},
	}
}

func parameterControl(
	cx *core.Scope,
	ed *Editor,
	rev *core.Signal[uint64],
	testID string,
	p sceneformat.SceneParameter,
	disabled func() bool,
	get func() any,
	set func(any),
) core.Node {
	switch p.Type {
	case sceneformat.ParameterFloat:
		return inspectorNumberBox(cx, ed, inspectorNumberFieldCfg{
			TestID:   testID,
			Label:    p.Name,
			Step:     0.1,
			Disabled: disabled,
			Value: func() float64 {
				if f, ok := anyToFloat64(get()); ok {
					return f
				}
				return 0
			},
			OnChange: func(v float64) { set(v) },
		})
	case sceneformat.ParameterInt:
		return inspectorNumberBox(cx, ed, inspectorNumberFieldCfg{
			TestID:   testID,
			Label:    p.Name,
			Step:     1,
			Integer:  true,
			Disabled: disabled,
			Value: func() float64 {
				if f, ok := anyToFloat64(get()); ok {
					return f
				}
				return 0
			},
			OnChange: func(v float64) { set(int(math.Round(v))) },
		})
	case sceneformat.ParameterBool:
		return ui.Checkbox{
			TestID:   testID,
			Label:    p.Name,
			Disabled: disabled,
			Checked: func() bool {
				b, _ := get().(bool)
				return b
			},
			OnChange: func(b bool) { set(b) },
		}
	case sceneformat.ParameterVec2, sceneformat.ParameterVec3:
		size := 2
		if p.Type == sceneformat.ParameterVec3 {
			size = 3
		}
		axes := []string{"X", "Y", "Z"}
		boxes := make([]core.Node, size)
		for i := range size {
			idx := i
			boxes[i] = core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					inspectorNumberBox(cx, ed, inspectorNumberFieldCfg{
						TestID:    testID + "-" + strings.ToLower(axes[idx]),
						Label:     p.Name + " " + axes[idx],
						AxisLabel: axes[idx],
						Step:      0.1,
						Disabled:  disabled,
						Value: func() float64 {
							if vec, ok := get().([]any); ok && idx < len(vec) {
								if f, ok := anyToFloat64(vec[idx]); ok {
									return f
								}
							}
							return 0
						},
						OnChange: func(v float64) {
							cur := make([]any, size)
							if vec, ok := get().([]any); ok {
								for j := 0; j < size && j < len(vec); j++ {
									if f, ok := anyToFloat64(vec[j]); ok {
										cur[j] = f
									} else {
										cur[j] = float64(0)
									}
								}
							} else {
								for j := range size {
									cur[j] = float64(0)
								}
							}
							cur[idx] = v
							set(cur)
						},
					}),
				},
			}
		}
		return core.View{
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
			Children: boxes,
		}
	default:
		// string, color, asset
		return specInputField(cx, ed, ui.Input{
			TestID:   testID,
			Label:    p.Name,
			Disabled: disabled,
			Value: func() string {
				if s, ok := get().(string); ok {
					return s
				}
				return fmt.Sprint(get())
			},
			OnSubmit: func(text string) {
				set(strings.TrimSpace(text))
			},
		})
	}
}

func formatParamBindingKey(component, property, field string) string {
	switch {
	case component != "":
		return "comp-" + component + "-" + field
	case property != "":
		return "prop-" + property + "-" + field
	default:
		return strings.ReplaceAll(field, ".", "-")
	}
}
