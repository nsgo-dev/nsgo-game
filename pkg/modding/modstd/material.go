package modstd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ModuleMaterial is the TSX import specifier for the standard custom material mod module.
	ModuleMaterial = "game/material"
	// CapMaterialWrite grants typed parameter updates on bound custom materials.
	CapMaterialWrite = "material.write"
)

// MaterialCapabilities returns the host capabilities declared by [ModuleMaterial].
func MaterialCapabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapMaterialWrite, Doc: "Update typed shader parameters on bound 3D custom materials."},
	}
}

// MaterialBindings configures the [ModuleMaterial] host module.
type MaterialBindings struct {
	// Materials maps material identifiers to bound custom materials.
	Materials map[string]*render3d.CustomMaterial
	// Lookup optionally resolves a material identifier dynamically (checked before Materials).
	Lookup func(id string) *render3d.CustomMaterial
}

// Material returns a capability-gated [modding.ModModule] exposing typed
// [render3d.CustomMaterial] parameter updates under [ModuleMaterial].
func Material(b MaterialBindings) modding.ModModule {
	resolveMaterial := func(materialID string) (*render3d.CustomMaterial, error) {
		if strings.TrimSpace(materialID) == "" {
			return nil, errors.New("modstd: materialID is required")
		}
		var mat *render3d.CustomMaterial
		if b.Lookup != nil {
			mat = b.Lookup(materialID)
		}
		if mat == nil && b.Materials != nil {
			mat = b.Materials[materialID]
		}
		if mat == nil {
			return nil, fmt.Errorf("modstd: unknown material %q", materialID)
		}
		if !mat.Valid() {
			return nil, fmt.Errorf("modstd: material %q is closed or invalid", materialID)
		}
		return mat, nil
	}

	return modding.ModModule{
		Name:       ModuleMaterial,
		Capability: CapMaterialWrite,
		Doc:        "Typed shader uniform parameter updates on bound 3D custom materials.",
		Funcs: map[string]any{
			"setFloat": func(cx *core.Scope, materialID, param string, value float64) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setFloat"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				fv, err := checkFinite32("value", value)
				if err != nil {
					return err
				}
				return mat.SetFloat(param, fv)
			},
			"setInt": func(cx *core.Scope, materialID, param string, value float64) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setInt"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				iv, err := parseInt32Value("value", value)
				if err != nil {
					return err
				}
				return mat.SetInt(param, iv)
			},
			"setBool": func(cx *core.Scope, materialID, param string, value bool) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setBool"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				return mat.SetBool(param, value)
			},
			"setVec2": func(cx *core.Scope, materialID, param string, value Vec2) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setVec2"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				v, err := toMathVec2("value", value)
				if err != nil {
					return err
				}
				return mat.SetVec2(param, v)
			},
			"setVec3": func(cx *core.Scope, materialID, param string, value Vec3) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setVec3"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				v, err := toMathVec3("value", value)
				if err != nil {
					return err
				}
				return mat.SetVec3(param, v)
			},
			"setVec4": func(cx *core.Scope, materialID, param string, value Vec4) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setVec4"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				v, err := toMathVec4("value", value)
				if err != nil {
					return err
				}
				return mat.SetVec4(param, v)
			},
			"setColor": func(cx *core.Scope, materialID, param string, rgba ColorRGBA) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setColor"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				v, err := toMathVec4("color", Vec4{X: rgba.R, Y: rgba.G, Z: rgba.B, W: rgba.A})
				if err != nil {
					return err
				}
				return mat.SetVec4(param, v)
			},
			"setParams": func(cx *core.Scope, materialID string, values map[string]any) error {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "setParams"); err != nil {
					return err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return err
				}
				if len(values) == 0 {
					return nil
				}
				clean, err := sanitizeJSMap(values)
				if err != nil {
					return err
				}
				paramsByName := make(map[string]render3d.ShaderParamDesc)
				for _, p := range mat.Params() {
					paramsByName[p.Name] = p
				}
				converted := make(map[string]any, len(clean))
				keys := make([]string, 0, len(clean))
				for k := range clean {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					p, ok := paramsByName[k]
					if !ok {
						return fmt.Errorf("modstd: unknown material parameter %q", k)
					}
					v, err := convertJSMaterialParam(p, clean[k])
					if err != nil {
						return err
					}
					converted[k] = v
				}
				return mat.ApplyMap(converted)
			},
			"paramNames": func(cx *core.Scope, materialID string) ([]string, error) {
				if _, err := requireCap(cx, CapMaterialWrite, ModuleMaterial, "paramNames"); err != nil {
					return nil, err
				}
				mat, err := resolveMaterial(materialID)
				if err != nil {
					return nil, err
				}
				params := mat.Params()
				out := make([]string, 0, len(params))
				for _, p := range params {
					if p.Kind != render3d.ParamTexture {
						out = append(out, p.Name)
					}
				}
				return out, nil
			},
		},
	}
}

func convertJSMaterialParam(p render3d.ShaderParamDesc, val any) (any, error) {
	switch p.Kind {
	case render3d.ParamTexture:
		return nil, fmt.Errorf("modstd: texture parameter %q cannot be set from JS", p.Name)
	case render3d.ParamFloat:
		f, ok := jsNumberFloat64(val)
		if !ok {
			return nil, fmt.Errorf("modstd: parameter %q expects a number", p.Name)
		}
		return checkFinite32(p.Name, f)
	case render3d.ParamInt:
		f, ok := jsNumberFloat64(val)
		if !ok {
			return nil, fmt.Errorf("modstd: parameter %q expects an integer", p.Name)
		}
		return parseInt32Value(p.Name, f)
	case render3d.ParamBool:
		bv, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("modstd: parameter %q expects a boolean", p.Name)
		}
		return bv, nil
	case render3d.ParamVec2:
		nums, err := extractJSVec(p.Name, val, 2, false)
		if err != nil {
			return nil, err
		}
		return toMathVec2(p.Name, Vec2{X: nums[0], Y: nums[1]})
	case render3d.ParamVec3:
		nums, err := extractJSVec(p.Name, val, 3, false)
		if err != nil {
			return nil, err
		}
		return toMathVec3(p.Name, Vec3{X: nums[0], Y: nums[1], Z: nums[2]})
	case render3d.ParamVec4:
		nums, err := extractJSVec(p.Name, val, 4, false)
		if err != nil {
			return nil, err
		}
		return toMathVec4(p.Name, Vec4{X: nums[0], Y: nums[1], Z: nums[2], W: nums[3]})
	case render3d.ParamColor:
		if s, ok := val.(string); ok {
			return s, nil
		}
		nums, err := extractJSVec(p.Name, val, 4, true)
		if err != nil {
			return nil, err
		}
		return toMathVec4(p.Name, Vec4{X: nums[0], Y: nums[1], Z: nums[2], W: nums[3]})
	default:
		return nil, fmt.Errorf("modstd: unsupported parameter kind for %q", p.Name)
	}
}

func jsNumberFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint64:
		return float64(x), true
	case uint32:
		return float64(x), true
	default:
		return 0, false
	}
}

func extractJSVec(name string, val any, n int, allowRGBA bool) ([]float64, error) {
	switch x := val.(type) {
	case []any:
		if len(x) != n {
			return nil, fmt.Errorf("modstd: parameter %q expects %d components, got %d", name, n, len(x))
		}
		out := make([]float64, n)
		for i, item := range x {
			f, ok := jsNumberFloat64(item)
			if !ok {
				return nil, fmt.Errorf("modstd: parameter %q[%d] must be a number", name, i)
			}
			out[i] = f
		}
		return out, nil
	case map[string]any:
		keys := []string{"x", "y", "z", "w"}[:n]
		if allowRGBA {
			if _, hasR := x["r"]; hasR {
				keys = []string{"r", "g", "b", "a"}[:n]
			}
		}
		out := make([]float64, n)
		for i, k := range keys {
			raw, ok := x[k]
			if !ok {
				return nil, fmt.Errorf("modstd: parameter %q missing %q component", name, k)
			}
			f, ok := jsNumberFloat64(raw)
			if !ok {
				return nil, fmt.Errorf("modstd: parameter %q.%s must be a number", name, k)
			}
			out[i] = f
		}
		return out, nil
	default:
		return nil, fmt.Errorf("modstd: parameter %q expects a %d-component vector", name, n)
	}
}

// keep math3d import referenced cleanly
var _ = math3d.Vec2{}
