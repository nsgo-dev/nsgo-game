package sound

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// EffectFactory builds a [BusEffect] from YAML parameters loaded from a bus layout file or game.yaml.
// Return an error (optionally a *loaderr.Error whose Field names the offending parameter) when params are missing or out of range.
type EffectFactory func(params map[string]any) (BusEffect, error)

var (
	effectRegistryMu sync.RWMutex
	effectRegistry   = map[string]EffectFactory{}
)

// builtinEffectNames lists the built-in bus effect YAML keys that RegisterEffect cannot override.
var builtinEffectNames = map[string]struct{}{
	"lowPass":          {},
	"highPass":         {},
	"delay":            {},
	"reverb":           {},
	"convolution":      {},
	"gain":             {},
	"bitcrush":         {},
	"bandPass":         {},
	"notch":            {},
	"peakingEq":        {},
	"lowShelf":         {},
	"highShelf":        {},
	"eq":               {},
	"compressor":       {},
	"limiter":          {},
	"distortion":       {},
	"chorus":           {},
	"phaser":           {},
	"pitchShift":       {},
	"panner":           {},
	"stereoWidth":      {},
	"binaural":         {},
	"earlyReflections": {},
	"custom":           {},
}

// ValidateEffectName checks that name is a valid namespaced custom bus effect name in "<plugin>.<name>" form and does not collide with a built-in effect name.
func ValidateEffectName(name string) error {
	if _, builtIn := builtinEffectNames[name]; builtIn {
		return fmt.Errorf("sound: effect %q is built-in and cannot be overridden", name)
	}
	prefix, local, ok := strings.Cut(name, ".")
	if !ok {
		return fmt.Errorf("sound: effect %q must be namespaced as <plugin>.<name>", name)
	}
	if !isValidPluginPrefix(prefix) {
		return fmt.Errorf("sound: effect %q has invalid plugin prefix %q (must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit)", name, prefix)
	}
	if !isValidLocalName(local) {
		return fmt.Errorf("sound: effect %q has invalid local name %q", name, local)
	}
	return nil
}

// RegisterEffect registers a plugin-provided custom [BusEffect] factory under name, which must be namespaced as "<plugin>.<name>" (such as "dynakit.compressor") and not already registered.
func RegisterEffect(name string, f EffectFactory) error {
	if err := ValidateEffectName(name); err != nil {
		return err
	}
	if f == nil {
		return fmt.Errorf("sound: effect %q factory must not be nil", name)
	}
	effectRegistryMu.Lock()
	defer effectRegistryMu.Unlock()
	if _, exists := effectRegistry[name]; exists {
		return fmt.Errorf("sound: effect %q is already registered", name)
	}
	effectRegistry[name] = f
	return nil
}

// LookupEffect returns the [EffectFactory] registered under name, if any.
func LookupEffect(name string) (EffectFactory, bool) {
	effectRegistryMu.RLock()
	defer effectRegistryMu.RUnlock()
	f, ok := effectRegistry[name]
	return f, ok
}

// RegisteredEffects returns the sorted names of every registered custom bus effect.
func RegisteredEffects() []string {
	effectRegistryMu.RLock()
	defer effectRegistryMu.RUnlock()
	if len(effectRegistry) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(effectRegistry))
}

// BuildEffect constructs a registered custom [BusEffect] by name and params.
// When name is not registered, the error names both the effect and its plugin prefix so a project opened without the plugin reports what is missing.
func BuildEffect(name string, params map[string]any) (BusEffect, error) {
	if name == "" {
		return nil, errors.New("sound: custom effect type is required")
	}
	f, ok := LookupEffect(name)
	if !ok {
		if prefix, local, hasDot := strings.Cut(name, "."); hasDot && isValidPluginPrefix(prefix) && local != "" {
			return nil, fmt.Errorf("sound: custom effect %q is not registered (requires plugin %q)", name, prefix)
		}
		if !strings.Contains(name, ".") {
			return nil, fmt.Errorf("sound: custom effect %q must be namespaced as <plugin>.<name>", name)
		}
		return nil, fmt.Errorf("sound: custom effect %q is not registered", name)
	}
	fx, err := f(cloneParamsMap(params))
	if err != nil {
		return nil, err
	}
	if fx == nil {
		return nil, fmt.Errorf("sound: custom effect %q factory returned nil", name)
	}
	return fx, nil
}

func isValidPluginPrefix(prefix string) bool {
	if prefix == "" || len(prefix) > 64 || prefix[0] == '-' {
		return false
	}
	for i := range len(prefix) {
		c := prefix[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func isValidLocalName(local string) bool {
	if local == "" || len(local) > 64 {
		return false
	}
	for seg := range strings.SplitSeq(local, ".") {
		if seg == "" {
			return false
		}
		first := seg[0]
		if (first < 'a' || first > 'z') && (first < 'A' || first > 'Z') && (first < '0' || first > '9') {
			return false
		}
		for i := 1; i < len(seg); i++ {
			c := seg[i]
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
				return false
			}
		}
	}
	return true
}

func cloneParamsMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneParamValue(v)
	}
	return out
}

func cloneParamValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneParamsMap(val)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = cloneParamValue(elem)
		}
		return out
	default:
		return v
	}
}
