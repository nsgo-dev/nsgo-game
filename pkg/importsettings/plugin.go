package importsettings

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// Plugin holds the importer identifier and typed settings for an asset handled by an editor plugin.
// A sidecar with a Plugin section requires Version == CurrentVersion (2) and may not also set Image, Audio, Font, or Model.
type Plugin struct {
	// Importer names the plugin and importer ID in "<plugin>.<id>" form, such as "skelkit.skeleton".
	Importer string `yaml:"importer" schema:"required,minLength=1"`
	// Settings holds the importer's key/value settings, encoded deterministically with sorted keys and lossless YAML scalar, list, and mapping values.
	Settings map[string]any `yaml:"settings,omitempty"`
}

// SplitImporter splits an importer identifier of the form "<plugin>.<id>" into its plugin name and importer ID.
// It reports false when importer is empty, contains spaces, control characters, path separators, or "..", has no separating dot, or leaves either side empty or dot-edged.
func SplitImporter(importer string) (plugin, id string, ok bool) {
	if importer == "" {
		return "", "", false
	}
	if strings.IndexFunc(importer, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", "", false
	}
	if strings.ContainsAny(importer, `/\`) || strings.Contains(importer, "..") {
		return "", "", false
	}
	dot := strings.LastIndexByte(importer, '.')
	if dot <= 0 || dot >= len(importer)-1 {
		return "", "", false
	}
	plugin = importer[:dot]
	id = importer[dot+1:]
	if strings.HasPrefix(plugin, ".") || strings.HasSuffix(plugin, ".") {
		return "", "", false
	}
	return plugin, id, true
}

const maxPluginSettingDepth = 32

func (p *Plugin) validate() error {
	if _, _, ok := SplitImporter(p.Importer); !ok {
		return loaderr.Errorf(
			"plugin.importer",
			"set plugin.importer to \"<plugin>.<id>\" with no spaces or control characters, such as skelkit.skeleton",
			"importsettings: plugin: importer %q must be in \"<plugin>.<id>\" form", p.Importer,
		)
	}
	return validatePluginSettingsMap("plugin.settings", p.Settings, 0)
}

func validatePluginSettingsMap(prefix string, m map[string]any, depth int) error {
	if depth > maxPluginSettingDepth {
		return loaderr.Errorf(prefix, "reduce nesting depth in plugin.settings", "importsettings: %s: nesting depth exceeds %d", prefix, maxPluginSettingDepth)
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		field := prefix + "." + k
		if k == "" || strings.IndexFunc(k, unicode.IsControl) >= 0 {
			return loaderr.Errorf(prefix, "use non-empty setting keys without control characters", "importsettings: %s: invalid setting key %q", prefix, k)
		}
		if err := validatePluginSettingValue(field, m[k], depth+1); err != nil {
			return err
		}
	}
	return nil
}

func validatePluginSettingValue(field string, v any, depth int) error {
	if depth > maxPluginSettingDepth {
		return loaderr.Errorf(field, "reduce nesting depth in plugin.settings", "importsettings: %s: nesting depth exceeds %d", field, maxPluginSettingDepth)
	}
	switch x := v.(type) {
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, string:
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return loaderr.Errorf(field, "replace NaN or Inf with a finite number", "importsettings: %s: value must be a finite number", field)
		}
		return nil
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return loaderr.Errorf(field, "replace NaN or Inf with a finite number", "importsettings: %s: value must be a finite number", field)
		}
		return nil
	case []string:
		return nil
	case [][2]float64:
		for i, pt := range x {
			for j, n := range pt {
				if math.IsNaN(n) || math.IsInf(n, 0) {
					return loaderr.Errorf(fmt.Sprintf("%s[%d][%d]", field, i, j), "replace NaN or Inf with a finite number", "importsettings: %s[%d][%d]: value must be a finite number", field, i, j)
				}
			}
		}
		return nil
	case []any:
		for i, item := range x {
			if err := validatePluginSettingValue(fmt.Sprintf("%s[%d]", field, i), item, depth+1); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		return validatePluginSettingsMap(field, x, depth)
	case nil:
		return loaderr.Errorf(field, "set a non-null value or remove the key from plugin.settings", "importsettings: %s: null values are not allowed in plugin.settings", field)
	default:
		return loaderr.Errorf(field, "use only bool, integer, finite float, string, list, or string-keyed mapping values in plugin.settings", "importsettings: %s: unsupported value type %T", field, v)
	}
}

// normalize clears an empty Settings map and replaces negative-zero floats with positive zero so Parse and Encode round-trip identically.
func (p *Plugin) normalize() {
	if len(p.Settings) == 0 {
		p.Settings = nil
		return
	}
	p.Settings = normalizePluginMap(p.Settings)
}

func normalizePluginMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = normalizePluginValue(v)
	}
	return out
}

func normalizePluginValue(v any) any {
	switch x := v.(type) {
	case float64:
		if x == 0 {
			return 0.0
		}
		return x
	case float32:
		if x == 0 {
			return float32(0)
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizePluginValue(item)
		}
		return out
	case map[string]any:
		return normalizePluginMap(x)
	default:
		return v
	}
}

// encodePluginSettings returns a deep copy of m with whole-number floats wrapped as wholeFloat so YAML writes them with ".0" and Parse reads them back as float64 rather than int.
// An empty top-level Settings map encodes as nil so omitempty drops the settings key.
func encodePluginSettings(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	return encodePluginMap(m)
}

func encodePluginMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = encodePluginValue(v)
	}
	return out
}

func encodePluginValue(v any) any {
	switch x := v.(type) {
	case float64:
		if x == 0 {
			x = 0
		}
		if s := strconv.FormatFloat(x, 'g', -1, 64); isWholeFloatStr(s) {
			return wholeFloat(s)
		}
		return x
	case float32:
		if x == 0 {
			x = 0
		}
		if s := strconv.FormatFloat(float64(x), 'g', -1, 32); isWholeFloatStr(s) {
			return wholeFloat(s)
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = encodePluginValue(item)
		}
		return out
	case [][2]float64:
		out := make([]any, len(x))
		for i, pt := range x {
			out[i] = []any{encodePluginValue(pt[0]), encodePluginValue(pt[1])}
		}
		return out
	case map[string]any:
		return encodePluginMap(x)
	default:
		return v
	}
}

func isWholeFloatStr(s string) bool {
	return s != "" && s != "-" && strings.TrimLeft(strings.TrimPrefix(s, "-"), "0123456789") == ""
}

type wholeFloat string

func (f wholeFloat) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: string(f) + ".0"}, nil
}
