package modstd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ModuleAnim3D is the TSX import specifier for the standard 3D animation graph mod module.
	ModuleAnim3D = "game/anim3d"
	// CapAnim3DWrite grants updating 3D animation graph parameters, triggers, and state transitions.
	CapAnim3DWrite = "anim3d.write"
)

// Anim3DCapabilities returns the host capabilities declared by [ModuleAnim3D].
func Anim3DCapabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapAnim3DWrite, Doc: "Update 3D animation graph parameters, triggers, and state transitions."},
	}
}

// Anim3DBindings configures the [ModuleAnim3D] host module.
type Anim3DBindings struct {
	// Graphs maps graph identifiers to bound animation graphs.
	Graphs map[string]*anim3d.Graph
	// Lookup optionally resolves a graph identifier dynamically (checked before Graphs).
	Lookup func(id string) *anim3d.Graph
}

// Anim3D returns a capability-gated [modding.ModModule] exposing typed 3D animation
// graph parameter updates under [ModuleAnim3D].
func Anim3D(b Anim3DBindings) modding.ModModule {
	resolveGraph := func(graphID string) (*anim3d.Graph, error) {
		if strings.TrimSpace(graphID) == "" {
			return nil, errors.New("modstd: anim3d graphID is required")
		}
		var g *anim3d.Graph
		if b.Lookup != nil {
			g = b.Lookup(graphID)
		}
		if g == nil && b.Graphs != nil {
			g = b.Graphs[graphID]
		}
		if g == nil {
			return nil, fmt.Errorf("modstd: unknown anim3d graph %q", graphID)
		}
		return g, nil
	}

	return modding.ModModule{
		Name:       ModuleAnim3D,
		Capability: CapAnim3DWrite,
		Doc:        "Typed 3D animation graph parameter updates, triggers, and state travel.",
		Funcs: map[string]any{
			"setFloat": func(cx *core.Scope, graphID, param string, value float64) error {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "setFloat"); err != nil {
					return err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return err
				}
				fv, err := checkFinite32("value", value)
				if err != nil {
					return err
				}
				if err := validateAnimFloatParam(g, param); err != nil {
					return err
				}
				g.SetFloat(param, fv)
				return nil
			},
			"getFloat": func(cx *core.Scope, graphID, param string) (float64, error) {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "getFloat"); err != nil {
					return 0, err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return 0, err
				}
				if err := validateAnimFloatParam(g, param); err != nil {
					return 0, err
				}
				return float64(g.Float(param)), nil
			},
			"setBool": func(cx *core.Scope, graphID, param string, value bool) error {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "setBool"); err != nil {
					return err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return err
				}
				if err := validateAnimDeclaredParam(g, param, "bool"); err != nil {
					return err
				}
				g.SetBool(param, value)
				return nil
			},
			"getBool": func(cx *core.Scope, graphID, param string) (bool, error) {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "getBool"); err != nil {
					return false, err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return false, err
				}
				if err := validateAnimDeclaredParam(g, param, "bool"); err != nil {
					return false, err
				}
				return g.Bool(param), nil
			},
			"trigger": func(cx *core.Scope, graphID, param string) error {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "trigger"); err != nil {
					return err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return err
				}
				if err := validateAnimTriggerParam(g, param); err != nil {
					return err
				}
				g.Trigger(param)
				return nil
			},
			"travel": func(cx *core.Scope, graphID, state string, layerArg ...string) (bool, error) {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "travel"); err != nil {
					return false, err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return false, err
				}
				if len(layerArg) > 1 {
					return false, errors.New("modstd: anim3d.travel accepts at most 3 arguments (graphID, state, layer)")
				}
				if strings.TrimSpace(state) == "" {
					return false, errors.New("modstd: anim3d travel requires a non-empty state name")
				}
				var layer string
				if len(layerArg) == 1 {
					layer = layerArg[0]
				}
				if layer != "" {
					if g.Machine(layer) == nil {
						return false, fmt.Errorf("modstd: unknown anim3d machine layer %q", layer)
					}
					return g.TravelLayer(layer, state), nil
				}
				return g.Travel(state), nil
			},
			"currentState": func(cx *core.Scope, graphID string, layerArg ...string) (string, error) {
				if _, err := requireCap(cx, CapAnim3DWrite, ModuleAnim3D, "currentState"); err != nil {
					return "", err
				}
				g, err := resolveGraph(graphID)
				if err != nil {
					return "", err
				}
				if len(layerArg) > 1 {
					return "", errors.New("modstd: anim3d.currentState accepts at most 2 arguments (graphID, layer)")
				}
				var layer string
				if len(layerArg) == 1 {
					layer = layerArg[0]
				}
				if layer != "" {
					if g.Machine(layer) == nil {
						return "", fmt.Errorf("modstd: unknown anim3d machine layer %q", layer)
					}
					return g.LayerState(layer), nil
				}
				return g.CurrentState(), nil
			},
		},
	}
}

func validateAnimFloatParam(g *anim3d.Graph, param string) error {
	if strings.TrimSpace(param) == "" {
		return errors.New("modstd: anim3d parameter name is required")
	}
	if rest, ok := strings.CutPrefix(param, "parameters/"); ok {
		if nodeName, prop, hasProp := strings.Cut(rest, "/"); hasProp {
			if strings.TrimSpace(nodeName) == "" {
				return fmt.Errorf("modstd: invalid anim3d parameter path %q", param)
			}
			switch prop {
			case "blend_position", "blend_position.x", "blend_position.y",
				"time_scale", "time_seek", "seek", "weight", "add_amount", "blend_amount":
			default:
				return fmt.Errorf("modstd: unknown anim3d node float property %q in %q", prop, param)
			}
			return validateAnimNodeFloatProp(g, nodeName, prop)
		}
	}
	return validateAnimDeclaredParam(g, param, "float")
}

func validateAnimNodeFloatProp(g *anim3d.Graph, nodeName, prop string) error {
	res := g.Resource()
	if res == nil {
		return nil
	}
	found := false
	supported := false
	for _, l := range res.Root.Layers {
		if l.Name == nodeName {
			found = true
			if prop == "weight" ||
				(prop == "blend_position" && l.Blend1D != nil) ||
				((prop == "blend_position.x" || prop == "blend_position.y") && l.Blend2D != nil) ||
				(prop == "time_scale" && l.TimeScale != nil) ||
				((prop == "time_seek" || prop == "seek") && l.TimeSeek != nil) ||
				(prop == "add_amount" && l.Add != nil) ||
				(prop == "blend_amount" && l.Blend != nil) {
				supported = true
			}
		}
		if l.Machine != nil {
			for _, st := range l.Machine.States {
				if st.Name == nodeName {
					found = true
					if prop == "weight" ||
						(prop == "blend_position" && st.Blend1D != nil) ||
						((prop == "blend_position.x" || prop == "blend_position.y") && st.Blend2D != nil) ||
						(prop == "time_scale" && st.TimeScale != nil) ||
						((prop == "time_seek" || prop == "seek") && st.TimeSeek != nil) {
						supported = true
					}
				}
			}
		}
	}
	if !found {
		return fmt.Errorf("modstd: unknown anim3d node %q", nodeName)
	}
	if !supported {
		return fmt.Errorf("modstd: anim3d node %q does not support float property %q", nodeName, prop)
	}
	return nil
}

func validateAnimTriggerParam(g *anim3d.Graph, param string) error {
	if strings.TrimSpace(param) == "" {
		return errors.New("modstd: anim3d trigger name is required")
	}
	if rest, ok := strings.CutPrefix(param, "parameters/"); ok {
		if layerName, prop, hasProp := strings.Cut(rest, "/"); hasProp {
			if prop != "fire" || strings.TrimSpace(layerName) == "" {
				return fmt.Errorf("modstd: invalid anim3d trigger path %q", param)
			}
			if res := g.Resource(); res != nil {
				for _, l := range res.Root.Layers {
					if l.Name == layerName && l.OneShot != nil {
						return nil
					}
				}
				return fmt.Errorf("modstd: unknown anim3d one-shot layer %q", layerName)
			}
			return nil
		}
	}
	return validateAnimDeclaredParam(g, param, "trigger")
}

func validateAnimDeclaredParam(g *anim3d.Graph, param, wantType string) error {
	if strings.TrimSpace(param) == "" {
		return errors.New("modstd: anim3d parameter name is required")
	}
	name := strings.TrimPrefix(param, "parameters/")
	res := g.Resource()
	if res == nil {
		return nil
	}
	for _, p := range res.Params {
		if p.Name == name {
			if p.Type != wantType {
				return fmt.Errorf("modstd: anim3d parameter %q has type %q, want %q", name, p.Type, wantType)
			}
			return nil
		}
	}
	return fmt.Errorf("modstd: unknown anim3d parameter %q", name)
}
