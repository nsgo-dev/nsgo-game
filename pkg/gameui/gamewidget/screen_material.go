package gamewidget

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// ScreenMaterialMode selects how a *.screen.yaml node's shader material draws.
type ScreenMaterialMode string

const (
	// ScreenMaterialAuto uses Drawing.SetShader when shading an image or nine-slice and Drawing.DrawShader otherwise (the default).
	ScreenMaterialAuto ScreenMaterialMode = "auto"
	// ScreenMaterialFill always emits Drawing.DrawShader over the node's bounds.
	ScreenMaterialFill ScreenMaterialMode = "fill"
	// ScreenMaterialShade always wraps image or nine-slice drawing in Drawing.SetShader and Drawing.ClearShader.
	ScreenMaterialShade ScreenMaterialMode = "shade"
)

// ScreenMaterialDoc declares a GPU shader material on a *.screen.yaml node.
// Exactly one of Preset or Shader must be set.
type ScreenMaterialDoc struct {
	// Preset selects a built-in Kage UI shader preset: sheen_sweep, neon_glow_border, dissolve, chromatic_glitch, or radial_cooldown_glow. Mutually exclusive with Shader.
	Preset UIMaterialPreset `yaml:"preset,omitempty" schema:"enum=sheen_sweep|neon_glow_border|dissolve|chromatic_glitch|radial_cooldown_glow"`
	// Shader names a custom shader resolved by ScreenBuildOptions.Shaders (such as "shaders/card_foil.kage" or "card_foil"). Mutually exclusive with Preset.
	Shader string `yaml:"shader,omitempty" schema:"minLength=1"`
	// Mode selects how the material renders: auto (default), fill (DrawShader), or shade (SetShader over images).
	Mode ScreenMaterialMode `yaml:"mode,omitempty" schema:"enum=auto|fill|shade"`
	// ClipRadius rounds the DrawShader clip rectangle in virtual points (0 inherits the node's cornerRadius).
	ClipRadius float32 `yaml:"clipRadius,omitempty" schema:"minimum=0"`
	// Padding expands the DrawShader rectangle outward in virtual points on each side (for outer glow halos).
	Padding *ScreenPaddingDoc `yaml:"padding,omitempty"`
	// FallbackColor is an optional CSS color string parsed with core.ParseColor drawn when canvas shaders are disabled or unavailable.
	FallbackColor string `yaml:"fallbackColor,omitempty"`
	// Textures lists optional project-relative auxiliary texture paths bound to the shader's extra image slots (resolved through ScreenBuildOptions.Sprites).
	Textures []string `yaml:"textures,omitempty"`
	// Uniforms sets typed shader uniform values keyed by lower-camel-case name (for built-in presets, unknown names and mismatched value types are refused).
	Uniforms map[string]any `yaml:"uniforms,omitempty"`
}

func nodeSupportsMaterial(t ScreenNodeType) bool {
	switch t {
	case NodeContainer, NodeVBox, NodeHBox, NodeButton, NodeProgressBar, NodeImageProgress, NodeImage, NodeColorRect:
		return true
	default:
		return false
	}
}

func isValidScreenMaterialMode(m ScreenMaterialMode) bool {
	return m == "" || m == ScreenMaterialAuto || m == ScreenMaterialFill || m == ScreenMaterialShade
}

func validateScreenMaterial(nodeID string, m *ScreenMaterialDoc, fieldPath func(...any) string) error {
	if m == nil {
		return nil
	}
	hasPreset := m.Preset != ""
	hasShader := m.Shader != ""
	if !hasPreset && !hasShader {
		return loaderr.Errorf(fieldPath("material"), "set material.preset (for example sheen_sweep) or material.shader", "gameui: node %q material must set either preset or shader", nodeID)
	}
	if hasPreset && hasShader {
		return loaderr.Errorf(fieldPath("material"), "remove either preset or shader; they are mutually exclusive", "gameui: node %q material cannot set both preset %q and shader %q", nodeID, m.Preset, m.Shader)
	}
	if hasPreset {
		if _, ok := ParseUIMaterialPreset(string(m.Preset)); !ok {
			return loaderr.Errorf(fieldPath("material", "preset"), "use one of sheen_sweep, neon_glow_border, dissolve, chromatic_glitch, or radial_cooldown_glow", "gameui: node %q material has unknown preset %q", nodeID, m.Preset)
		}
	}
	if hasShader && !validScreenAssetPath(m.Shader) {
		return loaderr.Errorf(fieldPath("material", "shader"), "set material.shader to a non-empty slash-separated relative path or shader name", "gameui: node %q material has invalid shader %q", nodeID, m.Shader)
	}
	if !isValidScreenMaterialMode(m.Mode) {
		return loaderr.Errorf(fieldPath("material", "mode"), "use auto, fill, or shade", "gameui: node %q material has unknown mode %q", nodeID, m.Mode)
	}
	if !isNonNegFinite32(m.ClipRadius) {
		return loaderr.Errorf(fieldPath("material", "clipRadius"), "set material.clipRadius to a non-negative number", "gameui: node %q material clipRadius must be non-negative, got %v", nodeID, m.ClipRadius)
	}
	if m.Padding != nil {
		for _, side := range []struct {
			name string
			val  float32
		}{
			{"top", m.Padding.Top},
			{"right", m.Padding.Right},
			{"bottom", m.Padding.Bottom},
			{"left", m.Padding.Left},
		} {
			if !isNonNegFinite32(side.val) {
				return loaderr.Errorf(fieldPath("material", "padding", side.name), "set material.padding sides to non-negative numbers", "gameui: node %q material padding.%s must be non-negative, got %v", nodeID, side.name, side.val)
			}
		}
	}
	if m.FallbackColor != "" {
		if _, err := csscolor.Parse(m.FallbackColor); err != nil {
			return loaderr.Errorf(fieldPath("material", "fallbackColor"), "write material.fallbackColor as a CSS color such as #1e293b or rgba(30,41,59,0.9)", "gameui: node %q material has invalid fallbackColor %q: %v", nodeID, m.FallbackColor, err)
		}
	}
	maxTex := 3
	if m.Mode == ScreenMaterialFill {
		maxTex = 4
	}
	if len(m.Textures) > maxTex {
		return loaderr.Errorf(fieldPath("material", "textures"), fmt.Sprintf("provide at most %d auxiliary textures", maxTex), "gameui: node %q material has %d textures (maximum %d)", nodeID, len(m.Textures), maxTex)
	}
	for ti, tex := range m.Textures {
		if !validScreenAssetPath(tex) {
			return loaderr.Errorf(fieldPath("material", "textures", ti), "set each texture entry to a slash-separated project-relative path such as art/ui/noise.png", "gameui: node %q material texture[%d] has invalid path %q", nodeID, ti, tex)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(m.Uniforms)) {
		val := m.Uniforms[key]
		up := fieldPath("material", "uniforms", key)
		if key == "" || strings.TrimSpace(key) != key || strings.IndexFunc(key, unicode.IsControl) >= 0 {
			return loaderr.Errorf(fieldPath("material", "uniforms"), "use non-empty uniform names without surrounding spaces or control characters", "gameui: node %q material has invalid uniform name %q", nodeID, key)
		}
		if hasPreset {
			spec, ok := presetUniformSpecByYAML(m.Preset, key)
			if !ok {
				return loaderr.Errorf(up, fmt.Sprintf("remove %q or use a uniform supported by preset %q", key, m.Preset), "gameui: node %q material preset %q has unknown uniform %q", nodeID, m.Preset, key)
			}
			if err := validatePresetUniformValue(nodeID, m.Preset, spec, val, up); err != nil {
				return err
			}
		} else {
			if _, err := parseCustomYAMLUniform(nodeID, key, val, up); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePresetUniformValue(nodeID string, preset UIMaterialPreset, spec presetUniformSpec, val any, fieldPath string) error {
	switch spec.kind {
	case presetUniformFloat:
		f, ok := asFiniteFloat64(val)
		if !ok {
			return loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to a finite number", spec.yamlName), "gameui: node %q material preset %q uniform %q expects a finite number, got %T", nodeID, preset, spec.yamlName, val)
		}
		if spec.hasMin {
			if spec.exclMin && !(f > spec.minVal) {
				return loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to a number greater than %v", spec.yamlName, spec.minVal), "gameui: node %q material preset %q uniform %q must be > %v, got %v", nodeID, preset, spec.yamlName, spec.minVal, f)
			}
			if !spec.exclMin && f < spec.minVal {
				return loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to a number >= %v", spec.yamlName, spec.minVal), "gameui: node %q material preset %q uniform %q must be >= %v, got %v", nodeID, preset, spec.yamlName, spec.minVal, f)
			}
		}
		if spec.hasMax && f > spec.maxVal {
			return loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to a number <= %v", spec.yamlName, spec.maxVal), "gameui: node %q material preset %q uniform %q must be <= %v, got %v", nodeID, preset, spec.yamlName, spec.maxVal, f)
		}
		return nil
	case presetUniformColor:
		s, ok := val.(string)
		if !ok {
			return loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to a CSS color string such as #38bdf8 or rgba(56,189,248,0.8)", spec.yamlName), "gameui: node %q material preset %q uniform %q expects a CSS color string, got %T", nodeID, preset, spec.yamlName, val)
		}
		if _, err := csscolor.Parse(s); err != nil {
			return loaderr.Errorf(fieldPath, fmt.Sprintf("write uniform %q as a valid CSS color string", spec.yamlName), "gameui: node %q material preset %q uniform %q has invalid color %q: %v", nodeID, preset, spec.yamlName, s, err)
		}
		return nil
	case presetUniformBool:
		if _, ok := val.(bool); !ok {
			return loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to true or false", spec.yamlName), "gameui: node %q material preset %q uniform %q expects a boolean, got %T", nodeID, preset, spec.yamlName, val)
		}
		return nil
	default:
		return nil
	}
}

func parseCustomYAMLUniform(nodeID, key string, val any, fieldPath string) (any, error) {
	switch x := val.(type) {
	case bool:
		return x, nil
	case string:
		c, err := csscolor.Parse(x)
		if err != nil {
			return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("write string uniform %q as a valid CSS color, or pass a number, bool, or 2-4 element numeric vector", key), "gameui: node %q material uniform %q string value %q is not a valid CSS color: %v", nodeID, key, x, err)
		}
		return c, nil
	case []any:
		if len(x) < 2 || len(x) > 4 {
			return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set vector uniform %q to 2, 3, or 4 finite numbers", key), "gameui: node %q material uniform %q vector length %d must be 2..4", nodeID, key, len(x))
		}
		out := make([]float64, len(x))
		for i, elem := range x {
			f, ok := asFiniteFloat64(elem)
			if !ok {
				return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set every element of uniform %q to a finite number", key), "gameui: node %q material uniform %q element %d must be a finite number, got %T", nodeID, key, i, elem)
			}
			out[i] = f
		}
		return out, nil
	case []float64:
		if len(x) < 2 || len(x) > 4 {
			return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set vector uniform %q to 2, 3, or 4 finite numbers", key), "gameui: node %q material uniform %q vector length %d must be 2..4", nodeID, key, len(x))
		}
		for i, f := range x {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set every element of uniform %q to a finite number", key), "gameui: node %q material uniform %q element %d must be finite", nodeID, key, i)
			}
		}
		return slices.Clone(x), nil
	case []float32:
		if len(x) < 2 || len(x) > 4 {
			return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set vector uniform %q to 2, 3, or 4 finite numbers", key), "gameui: node %q material uniform %q vector length %d must be 2..4", nodeID, key, len(x))
		}
		out := make([]float64, len(x))
		for i, f := range x {
			if !isFinite32(f) {
				return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set every element of uniform %q to a finite number", key), "gameui: node %q material uniform %q element %d must be finite", nodeID, key, i)
			}
			out[i] = float64(f)
		}
		return out, nil
	case []int:
		if len(x) < 2 || len(x) > 4 {
			return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set vector uniform %q to 2, 3, or 4 finite numbers", key), "gameui: node %q material uniform %q vector length %d must be 2..4", nodeID, key, len(x))
		}
		out := make([]float64, len(x))
		for i, n := range x {
			out[i] = float64(n)
		}
		return out, nil
	default:
		if f, ok := asFiniteFloat64(val); ok {
			return f, nil
		}
		return nil, loaderr.Errorf(fieldPath, fmt.Sprintf("set uniform %q to a finite number, bool, CSS color string, or 2-4 element numeric vector", key), "gameui: node %q material uniform %q has unsupported value type %T", nodeID, key, val)
	}
}

func asFiniteFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		f := float64(x)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	default:
		return 0, false
	}
}

func cloneUniformValue(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneUniformValue(e)
		}
		return out
	case []float64:
		return slices.Clone(x)
	case []float32:
		return slices.Clone(x)
	case []int:
		return slices.Clone(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = cloneUniformValue(e)
		}
		return out
	default:
		return v
	}
}

func cloneScreenMaterial(m *ScreenMaterialDoc) *ScreenMaterialDoc {
	if m == nil {
		return nil
	}
	out := *m
	if m.Padding != nil {
		pad := *m.Padding
		out.Padding = &pad
	}
	if len(m.Textures) > 0 {
		out.Textures = slices.Clone(m.Textures)
	} else {
		out.Textures = nil
	}
	if len(m.Uniforms) > 0 {
		out.Uniforms = make(map[string]any, len(m.Uniforms))
		for k, v := range m.Uniforms {
			out.Uniforms[k] = cloneUniformValue(v)
		}
	} else {
		out.Uniforms = nil
	}
	return &out
}

func canonicalizeScreenMaterial(m *ScreenMaterialDoc) *ScreenMaterialDoc {
	out := cloneScreenMaterial(m)
	if out == nil {
		return nil
	}
	if out.Padding != nil && *out.Padding == (ScreenPaddingDoc{}) {
		out.Padding = nil
	}
	if len(out.Textures) == 0 {
		out.Textures = nil
	}
	if len(out.Uniforms) == 0 {
		out.Uniforms = nil
	}
	return out
}

func buildScreenMaterial(nodeID string, doc *ScreenMaterialDoc, opts ScreenBuildOptions) (*UIMaterial, error) {
	if doc == nil {
		return nil, nil
	}
	mat := &UIMaterial{
		Preset:  doc.Preset,
		Padding: doc.Padding.Edges(),
	}
	if doc.Mode != "" {
		if mode, ok := ParseUIMaterialMode(string(doc.Mode)); ok {
			mat.Mode = mode
		}
	}
	if doc.ClipRadius > 0 {
		mat.ClipRadius = UniformCorners(doc.ClipRadius)
	}
	if doc.FallbackColor != "" {
		c, err := csscolor.Parse(doc.FallbackColor)
		if err != nil {
			return nil, fmt.Errorf("gameui: node %q material fallbackColor: %w", nodeID, err)
		}
		mat.FallbackColor = c
	}
	if len(doc.Textures) > 0 && opts.Sprites != nil {
		imgs := make([]core.ImageSource, len(doc.Textures))
		anyResolved := false
		for i, tex := range doc.Textures {
			if img, _, ok := opts.Sprites(tex, ""); ok {
				imgs[i] = img
				anyResolved = true
			}
		}
		if anyResolved {
			mat.Images = imgs
		}
	}
	if doc.Preset != "" {
		if len(doc.Uniforms) > 0 {
			mat.Uniforms = make(core.Uniforms, len(doc.Uniforms))
			for _, key := range slices.Sorted(maps.Keys(doc.Uniforms)) {
				spec, ok := presetUniformSpecByYAML(doc.Preset, key)
				if !ok {
					continue
				}
				raw := doc.Uniforms[key]
				switch spec.kind {
				case presetUniformFloat:
					if f, ok := asFiniteFloat64(raw); ok {
						mat.Uniforms[spec.kageName] = f
					}
				case presetUniformColor:
					if s, ok := raw.(string); ok {
						if c, err := csscolor.Parse(s); err == nil {
							mat.Uniforms[spec.kageName] = c
						}
					}
				case presetUniformBool:
					if b, ok := raw.(bool); ok {
						mat.Uniforms[spec.kageName] = b
					}
				}
			}
		}
		return mat, nil
	}

	// Custom shader material.
	var prog *core.ShaderProgram
	if opts.Shaders != nil {
		p, err := opts.Shaders(doc.Shader)
		if err != nil {
			return nil, fmt.Errorf("gameui: node %q material shader %q: %w", nodeID, doc.Shader, err)
		}
		prog = p
		mat.Program = prog
	}
	if len(doc.Uniforms) > 0 {
		mat.Uniforms = make(core.Uniforms, len(doc.Uniforms))
		for _, key := range slices.Sorted(maps.Keys(doc.Uniforms)) {
			parsed, err := parseCustomYAMLUniform(nodeID, key, doc.Uniforms[key], loaderr.Path("nodes", nodeID, "material", "uniforms", key))
			if err != nil {
				return nil, err
			}
			if prog != nil {
				_, lanes, ok := prog.UniformLanes(key)
				if !ok {
					return nil, loaderr.Errorf(loaderr.Path("nodes", nodeID, "material", "uniforms", key), fmt.Sprintf("remove %q or declare it on shader %q", key, doc.Shader), "gameui: node %q material shader %q has no uniform %q", nodeID, doc.Shader, key)
				}
				need, valid := uniformValueLanes(parsed, lanes)
				if !valid || need != lanes {
					return nil, loaderr.Errorf(loaderr.Path("nodes", nodeID, "material", "uniforms", key), fmt.Sprintf("provide a value matching shader uniform %q (%d lanes)", key, lanes), "gameui: node %q material shader %q uniform %q expects %d lanes, got %d", nodeID, doc.Shader, key, lanes, need)
				}
			}
			mat.Uniforms[key] = parsed
		}
	}
	return mat, nil
}

func setWidgetMaterial(w Widget, mat *UIMaterial) {
	switch v := w.(type) {
	case *Panel:
		v.Material = mat
	case *VBox:
		v.Material = mat
	case *HBox:
		v.Material = mat
	case *Button:
		v.Material = mat
	case *ProgressBar:
		v.Material = mat
	case *ImageProgress:
		v.Material = mat
	case *Image:
		v.Material = mat
	case *ColorRect:
		v.Material = mat
	case *ScreenCanvas:
		v.Material = mat
	}
}
