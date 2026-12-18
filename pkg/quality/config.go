package quality

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// FormatVersion is the schema version of the quality YAML file, the one ParseConfig accepts and EncodeConfig writes.
//
// Version 2 lets a device rule match devices by idiom with no model; version 1 required a model.
const FormatVersion = 2

// Defaults that apply when a Config's Adapt leaves a field at 0.
const (
	// DefaultTargetFPS is the frame rate the Selector holds when Adapt.TargetFPS is 0.
	DefaultTargetFPS = 30
	// DefaultWindowFrames is how many frames the Selector judges at a time when Adapt.WindowFrames is 0.
	DefaultWindowFrames = 90
	// DefaultUpgradeWindows is how many fast windows in a row the Selector waits for before stepping up when Adapt.UpgradeWindows is 0.
	DefaultUpgradeWindows = 4
)

// minTargetFPS is the lowest Adapt.TargetFPS Validate accepts: a slow frame at 3 fps (350 ms with the Selector's slack) is still shorter than hitchLimit, so the Selector can still step down.
const minTargetFPS = 3

// Config is a game's quality configuration: its presets, the device rules that place devices ahead of Classify's heuristic, and how measured frame times move the level. It is written in YAML (see ParseConfig) and validated by Validate.
type Config struct {
	// Version is the schema version; it must be FormatVersion.
	Version int `yaml:"version"`
	// Presets holds the preset for each level.
	Presets Presets `yaml:"presets"`
	// Devices places matching devices at a starting level ahead of Classify's heuristic; the first rule that matches wins.
	Devices []DeviceRule `yaml:"devices,omitempty"`
	// Adapt controls how measured frame times move the level while the setting is auto.
	Adapt Adapt `yaml:"adapt,omitempty"`
}

// Presets holds one Preset per level.
type Presets struct {
	// Low is the preset for Low.
	Low Preset `yaml:"low"`
	// Medium is the preset for Medium.
	Medium Preset `yaml:"medium"`
	// High is the preset for High.
	High Preset `yaml:"high"`
}

// For returns the preset for l, or Medium's for an invalid level.
func (p Presets) For(l Level) Preset {
	switch l {
	case Low:
		return p.Low
	case High:
		return p.High
	default:
		return p.Medium
	}
}

// DeviceRule starts every device that matches at Level: whose model begins with Model when set, whose OS is OS when set, and whose idiom is Idiom when set. A rule must set Model or Idiom.
type DeviceRule struct {
	// Model is the start of core.Env.DeviceModel to match, such as "Google Pixel 8" or "iPhone12,"; empty matches any model, which needs an Idiom.
	Model string `yaml:"model,omitempty"`
	// OS limits the rule to one operating system, such as "android" or "ios"; empty matches any.
	OS core.OS `yaml:"os,omitempty"`
	// Idiom limits the rule to one kind of device, such as "phone" or "tablet"; IdiomAny matches any.
	Idiom Idiom `yaml:"idiom,omitempty"`
	// Level is the level matching devices start at.
	Level Level `yaml:"level"`
}

// Idiom is the kind of device a DeviceRule matches: a phone, tablet, desktop or Mac, TV or watch, or IdiomAny for every kind. It is written in YAML as "phone", "tablet", "desktop", "mac", "tv" or "watch".
type Idiom string

const (
	// IdiomAny matches every kind of device.
	IdiomAny Idiom = ""
	// IdiomPhone matches phones.
	IdiomPhone Idiom = "phone"
	// IdiomTablet matches tablets.
	IdiomTablet Idiom = "tablet"
	// IdiomDesktop matches desktop windows and browsers with a mouse.
	IdiomDesktop Idiom = "desktop"
	// IdiomMac matches iPhone and iPad apps running on a Mac.
	IdiomMac Idiom = "mac"
	// IdiomTV matches televisions.
	IdiomTV Idiom = "tv"
	// IdiomWatch matches watches.
	IdiomWatch Idiom = "watch"
)

// Valid reports whether i is IdiomAny or one of the idioms a rule can name.
func (i Idiom) Valid() bool {
	if i == IdiomAny {
		return true
	}
	_, ok := i.coreIdiom()
	return ok
}

// coreIdiom returns the core.Idiom i names, and false for an empty or unknown idiom.
func (i Idiom) coreIdiom() (core.Idiom, bool) {
	switch i {
	case IdiomPhone:
		return core.IdiomPhone, true
	case IdiomTablet:
		return core.IdiomTablet, true
	case IdiomDesktop:
		return core.IdiomDesktop, true
	case IdiomMac:
		return core.IdiomMac, true
	case IdiomTV:
		return core.IdiomTV, true
	case IdiomWatch:
		return core.IdiomWatch, true
	default:
		return 0, false
	}
}

// Matches reports whether d matches r: its model starts with r.Model, ignoring case, when r.Model is set; its OS is r.OS when set; and its idiom is r.Idiom when set. A rule with neither a model nor an idiom matches nothing.
func (r DeviceRule) Matches(d Device) bool {
	if r.OS != "" && r.OS != d.OS {
		return false
	}
	if r.Idiom != IdiomAny {
		want, ok := r.Idiom.coreIdiom()
		if !ok || want != d.Idiom {
			return false
		}
	}
	if r.Model == "" {
		return r.Idiom != IdiomAny
	}
	if len(d.Model) < len(r.Model) {
		return false
	}
	return strings.EqualFold(d.Model[:len(r.Model)], r.Model)
}

// Adapt controls how the Selector moves the level from measured frame times. Zero fields take the defaults.
type Adapt struct {
	// Off keeps the starting level for the whole run, ignoring frame times.
	Off bool `yaml:"off,omitempty"`
	// TargetFPS is the frame rate to hold, in [3, 240]; below 3 fps a slow frame would be longer than the half second past which the Selector ignores frames, so it could never step down. DefaultTargetFPS when 0. More than a quarter of a window's frames running slower steps the level down.
	TargetFPS int `yaml:"target_fps,omitempty"`
	// WindowFrames is how many frames the Selector judges at a time, in [10, 3600]; DefaultWindowFrames when 0.
	WindowFrames int `yaml:"window_frames,omitempty"`
	// UpgradeWindows is how many windows in a row must run with nine in ten frames inside 60% of the target frame time before the level steps up, in [1, 100]; DefaultUpgradeWindows when 0.
	UpgradeWindows int `yaml:"upgrade_windows,omitempty"`
	// ResolutionSteps lists optional intermediate canvas scales in strictly descending order. Auto tries steps between the current scale and the next lower preset before changing level.
	ResolutionSteps *ResolutionSteps `yaml:"resolution_steps,omitempty"`
}

// ResolutionSteps is a sequence of strictly descending canvas scales in (0, 1].
type ResolutionSteps []float32

func (a Adapt) resolutionSteps() ResolutionSteps {
	if a.ResolutionSteps == nil {
		return nil
	}
	return *a.ResolutionSteps
}

func (a Adapt) targetFPS() int {
	if a.TargetFPS == 0 {
		return DefaultTargetFPS
	}
	return a.TargetFPS
}

func (a Adapt) windowFrames() int {
	if a.WindowFrames == 0 {
		return DefaultWindowFrames
	}
	return a.WindowFrames
}

func (a Adapt) upgradeWindows() int {
	if a.UpgradeWindows == 0 {
		return DefaultUpgradeWindows
	}
	return a.UpgradeWindows
}

// DefaultConfig returns the built-in configuration: DefaultPreset for each level, no device rules and the default adaptation.
func DefaultConfig() Config {
	return Config{
		Version: FormatVersion,
		Presets: Presets{Low: DefaultPreset(Low), Medium: DefaultPreset(Medium), High: DefaultPreset(High)},
	}
}

// StartLevel returns the level a device starts at: the level of the first device rule that matches it, else Classify's.
func (c Config) StartLevel(d Device) Level {
	for _, r := range c.Devices {
		if r.Matches(d) {
			return r.Level
		}
	}
	return Classify(d)
}

var knownOS = []core.OS{core.OSMacOS, core.OSIOS, core.OSAndroid, core.OSWindows, core.OSLinux, core.OSWeb}

// Validate reports the first way c breaks the schema: a version other than FormatVersion, a preset scale outside (0, 1], a device rule with neither a model nor an idiom, an unknown OS, idiom or level, the same model, OS and idiom twice, or an adapt field out of range.
func (c Config) Validate() error {
	if c.Version != FormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the quality config", FormatVersion), "quality: unsupported version %d (want %d)", c.Version, FormatVersion)
	}
	for _, l := range Levels() {
		if err := c.Presets.For(l).validateAt("presets." + l.String()); err != nil {
			return err
		}
	}
	seen := make(map[string]bool, len(c.Devices))
	for i, r := range c.Devices {
		dPath := fmt.Sprintf("devices[%d]", i)
		if r.Model == "" && r.Idiom == IdiomAny {
			return loaderr.Errorf(dPath+".model", "set model to a device model prefix such as \"Google Pixel 8\" or idiom to phone, tablet, desktop, mac, tv or watch", "quality: devices[%d]: set neither model nor idiom", i)
		}
		if strings.TrimSpace(r.Model) != r.Model {
			return loaderr.Errorf(dPath+".model", "trim leading and trailing spaces from the device model prefix", "quality: devices[%d]: model %q has leading or trailing spaces, so it would never match a device", i, r.Model)
		}
		if !r.Idiom.Valid() {
			return loaderr.Errorf(dPath+".idiom", "set idiom to phone, tablet, desktop, mac, tv or watch, or omit it to match any", "quality: devices[%d]: unknown idiom %q", i, r.Idiom)
		}
		if r.OS != "" && !isKnownOS(r.OS) {
			return loaderr.Errorf(dPath+".os", "set os to macos, ios, android, windows, linux or web, or omit it to match any OS", "quality: devices[%d]: unknown os %q", i, r.OS)
		}
		if !r.Level.Valid() {
			return loaderr.Errorf(dPath+".level", "set level to low, medium or high", "quality: devices[%d]: invalid level %d", i, uint8(r.Level))
		}
		key := string(r.OS) + "\x00" + strings.ToLower(r.Model) + "\x00" + string(r.Idiom)
		if seen[key] {
			field := ".model"
			if r.Model == "" {
				field = ".idiom"
			}
			return loaderr.Errorf(dPath+field, "remove or merge the duplicate device rule for this model, OS and idiom", "quality: devices[%d]: duplicate rule", i)
		}
		seen[key] = true
	}
	a := c.Adapt
	if a.TargetFPS != 0 && (a.TargetFPS < minTargetFPS || a.TargetFPS > 240) {
		return loaderr.Errorf("adapt.target_fps", fmt.Sprintf("set adapt.target_fps to an integer in [%d, 240] or omit it for the default (%d)", minTargetFPS, DefaultTargetFPS), "quality: adapt.target_fps %d outside [%d, 240]", a.TargetFPS, minTargetFPS)
	}
	if a.WindowFrames != 0 && (a.WindowFrames < 10 || a.WindowFrames > 3600) {
		return loaderr.Errorf("adapt.window_frames", fmt.Sprintf("set adapt.window_frames to an integer in [10, 3600] or omit it for the default (%d)", DefaultWindowFrames), "quality: adapt.window_frames %d outside [10, 3600]", a.WindowFrames)
	}
	if a.UpgradeWindows != 0 && (a.UpgradeWindows < 1 || a.UpgradeWindows > 100) {
		return loaderr.Errorf("adapt.upgrade_windows", fmt.Sprintf("set adapt.upgrade_windows to an integer in [1, 100] or omit it for the default (%d)", DefaultUpgradeWindows), "quality: adapt.upgrade_windows %d outside [1, 100]", a.UpgradeWindows)
	}
	steps := a.resolutionSteps()
	for i, scale := range steps {
		if !unitScale(scale) || (i > 0 && scale >= steps[i-1]) {
			return loaderr.Errorf(fmt.Sprintf("adapt.resolution_steps[%d]", i), "list scales in (0, 1] from highest to lowest without duplicates", "quality: adapt.resolution_steps[%d] %v is outside (0, 1] or not strictly descending", i, scale)
		}
	}
	return nil
}

func isKnownOS(os core.OS) bool {
	for _, k := range knownOS {
		if os == k {
			return true
		}
	}
	return false
}

// ParseConfig decodes a quality YAML document and validates it. Unknown fields, a missing or other version, and trailing documents are refused.
func ParseConfig(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add a quality config starting with version: %d and a presets block", FormatVersion), "quality: empty config document"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return Config{}, loaderr.Locate(fmt.Errorf("quality: decode: %w", err), "", data, "check the YAML syntax and field names in the quality config")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Config{}, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the quality config and remove any --- separator", "quality: unexpected trailing YAML document"), "", data, "")
		}
		return Config{}, loaderr.Locate(fmt.Errorf("quality: decode: %w", err), "", data, "remove trailing YAML content after the quality config")
	}
	if err := c.Validate(); err != nil {
		return Config{}, loaderr.Locate(err, "", data, "")
	}
	yamlzero.Normalize(&c)
	return c, nil
}

// EncodeConfig validates c and writes it as deterministic 2-space YAML in field order, so a file read by ParseConfig and written back is unchanged.
func EncodeConfig(c Config) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(c)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("quality: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("quality: encode: %w", err)
	}
	return buf.Bytes(), nil
}
