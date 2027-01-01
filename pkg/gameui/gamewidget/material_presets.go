package gamewidget

//go:generate go tool nsgo shader shaders/chromatic_glitch.kage shaders/dissolve.kage shaders/neon_glow_border.kage shaders/radial_cooldown_glow.kage shaders/sheen_sweep.kage

import (
	_ "embed"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// UIMaterialPreset identifies a built-in Kage UI shader preset for HUD widgets and StyleBoxShader.
type UIMaterialPreset string

const (
	// PresetSheenSweep draws a diagonal holographic metallic sheen sweeping across a surface or sprite.
	PresetSheenSweep UIMaterialPreset = "sheen_sweep"
	// PresetNeonGlowBorder draws an animated glowing neon border around a rounded rectangle.
	PresetNeonGlowBorder UIMaterialPreset = "neon_glow_border"
	// PresetDissolve erodes pixels with procedural noise or an auxiliary noise texture and highlights the burning edge.
	PresetDissolve UIMaterialPreset = "dissolve"
	// PresetChromaticGlitch applies horizontal scanline jitter and RGB channel separation for damage or alert effects.
	PresetChromaticGlitch UIMaterialPreset = "chromatic_glitch"
	// PresetRadialCooldownGlow draws a radial sweep cooldown mask and glowing leading edge over a surface or icon.
	PresetRadialCooldownGlow UIMaterialPreset = "radial_cooldown_glow"
)

// UIMaterialPresets returns all built-in UI shader preset names in a fixed order.
func UIMaterialPresets() []UIMaterialPreset {
	return []UIMaterialPreset{
		PresetSheenSweep,
		PresetNeonGlowBorder,
		PresetDissolve,
		PresetChromaticGlitch,
		PresetRadialCooldownGlow,
	}
}

// ParseUIMaterialPreset maps a screen-file preset name to its UIMaterialPreset, reporting whether s was recognized.
func ParseUIMaterialPreset(s string) (UIMaterialPreset, bool) {
	switch UIMaterialPreset(s) {
	case PresetSheenSweep:
		return PresetSheenSweep, true
	case PresetNeonGlowBorder:
		return PresetNeonGlowBorder, true
	case PresetDissolve:
		return PresetDissolve, true
	case PresetChromaticGlitch:
		return PresetChromaticGlitch, true
	case PresetRadialCooldownGlow:
		return PresetRadialCooldownGlow, true
	default:
		return "", false
	}
}

type presetUniformKind uint8

const (
	presetUniformFloat presetUniformKind = iota
	presetUniformColor
	presetUniformBool
)

type presetUniformSpec struct {
	yamlName string
	kageName string
	kind     presetUniformKind
	hasMin   bool
	minVal   float64
	exclMin  bool
	hasMax   bool
	maxVal   float64
	defVal   any
}

type presetDef struct {
	ir       []byte
	uniforms []presetUniformSpec
}

//go:embed shaders/sheen_sweep.kage
var sheenSweepKageSource string

//go:embed shaders/sheen_sweep.nsgoir
var sheenSweepShaderIR []byte

//go:embed shaders/neon_glow_border.kage
var neonGlowBorderKageSource string

//go:embed shaders/neon_glow_border.nsgoir
var neonGlowBorderShaderIR []byte

//go:embed shaders/dissolve.kage
var dissolveKageSource string

//go:embed shaders/dissolve.nsgoir
var dissolveShaderIR []byte

//go:embed shaders/chromatic_glitch.kage
var chromaticGlitchKageSource string

//go:embed shaders/chromatic_glitch.nsgoir
var chromaticGlitchShaderIR []byte

//go:embed shaders/radial_cooldown_glow.kage
var radialCooldownGlowKageSource string

//go:embed shaders/radial_cooldown_glow.nsgoir
var radialCooldownGlowShaderIR []byte

var uiMaterialPresetDefs = map[UIMaterialPreset]presetDef{
	PresetSheenSweep: {
		ir: sheenSweepShaderIR,
		uniforms: []presetUniformSpec{
			{yamlName: "time", kageName: "Time", kind: presetUniformFloat, defVal: 0.0},
			{yamlName: "speed", kageName: "Speed", kind: presetUniformFloat, defVal: 0.6},
			{yamlName: "angle", kageName: "Angle", kind: presetUniformFloat, defVal: 0.55},
			{yamlName: "width", kageName: "Width", kind: presetUniformFloat, hasMin: true, minVal: 0, exclMin: true, defVal: 0.22},
			{yamlName: "intensity", kageName: "Intensity", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 0.75},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: core.RGB(0x1e293b)},
			{yamlName: "sheenColor", kageName: "SheenColor", kind: presetUniformColor, defVal: core.RGB(0xffffff)},
		},
	},
	PresetNeonGlowBorder: {
		ir: neonGlowBorderShaderIR,
		uniforms: []presetUniformSpec{
			{yamlName: "time", kageName: "Time", kind: presetUniformFloat, defVal: 0.0},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: rgbaColor(0x0f172a, 0.92)},
			{yamlName: "glowColor", kageName: "GlowColor", kind: presetUniformColor, defVal: core.RGB(0x38bdf8)},
			{yamlName: "secondaryColor", kageName: "SecondaryColor", kind: presetUniformColor, defVal: core.RGB(0xa855f7)},
			{yamlName: "borderWidth", kageName: "BorderWidth", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 2.0},
			{yamlName: "glowRadius", kageName: "GlowRadius", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 8.0},
			{yamlName: "cornerRadius", kageName: "CornerRadius", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 8.0},
			{yamlName: "pulseSpeed", kageName: "PulseSpeed", kind: presetUniformFloat, defVal: 2.0},
			{yamlName: "pulseAmount", kageName: "PulseAmount", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 1, defVal: 0.25},
			{yamlName: "intensity", kageName: "Intensity", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 1.2},
		},
	},
	PresetDissolve: {
		ir: dissolveShaderIR,
		uniforms: []presetUniformSpec{
			{yamlName: "progress", kageName: "Progress", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 1, defVal: 0.0},
			{yamlName: "edgeWidth", kageName: "EdgeWidth", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 1, defVal: 0.08},
			{yamlName: "edgeColor", kageName: "EdgeColor", kind: presetUniformColor, defVal: core.RGB(0xf97316)},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: core.RGB(0x334155)},
			{yamlName: "noiseScale", kageName: "NoiseScale", kind: presetUniformFloat, hasMin: true, minVal: 0, exclMin: true, defVal: 10.0},
			{yamlName: "seed", kageName: "Seed", kind: presetUniformFloat, defVal: 0.0},
		},
	},
	PresetChromaticGlitch: {
		ir: chromaticGlitchShaderIR,
		uniforms: []presetUniformSpec{
			{yamlName: "time", kageName: "Time", kind: presetUniformFloat, defVal: 0.0},
			{yamlName: "intensity", kageName: "Intensity", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 1, defVal: 0.6},
			{yamlName: "shift", kageName: "Shift", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 4.0},
			{yamlName: "scanlines", kageName: "Scanlines", kind: presetUniformFloat, hasMin: true, minVal: 0, exclMin: true, defVal: 24.0},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: core.RGB(0xef4444)},
			{yamlName: "accentColor", kageName: "AccentColor", kind: presetUniformColor, defVal: core.RGB(0x22d3ee)},
		},
	},
	PresetRadialCooldownGlow: {
		ir: radialCooldownGlowShaderIR,
		uniforms: []presetUniformSpec{
			{yamlName: "progress", kageName: "Progress", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 1, defVal: 0.5},
			{yamlName: "time", kageName: "Time", kind: presetUniformFloat, defVal: 0.0},
			{yamlName: "startAngle", kageName: "StartAngle", kind: presetUniformFloat, defVal: -math.Pi / 2},
			{yamlName: "clockwise", kageName: "Clockwise", kind: presetUniformBool, defVal: true},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: core.RGB(0x1e293b)},
			{yamlName: "cooldownColor", kageName: "CooldownColor", kind: presetUniformColor, defVal: rgbaColor(0x020617, 0.72)},
			{yamlName: "glowColor", kageName: "GlowColor", kind: presetUniformColor, defVal: core.RGB(0x38bdf8)},
			{yamlName: "edgeWidth", kageName: "EdgeWidth", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 0.5, defVal: 0.06},
			{yamlName: "intensity", kageName: "Intensity", kind: presetUniformFloat, hasMin: true, minVal: 0, defVal: 1.1},
		},
	},
}

type compiledPresetEntry struct {
	once sync.Once
	prog *core.ShaderProgram
	err  error
}

var (
	presetCacheMu sync.Mutex
	presetCache   = map[UIMaterialPreset]*compiledPresetEntry{}
)

// PresetShaderSource returns the Kage shader source for preset, or ("", false) when preset is unknown.
func PresetShaderSource(preset UIMaterialPreset) (string, bool) {
	switch preset {
	case PresetSheenSweep:
		return sheenSweepKageSource, true
	case PresetNeonGlowBorder:
		return neonGlowBorderKageSource, true
	case PresetDissolve:
		return dissolveKageSource, true
	case PresetChromaticGlitch:
		return chromaticGlitchKageSource, true
	case PresetRadialCooldownGlow:
		return radialCooldownGlowKageSource, true
	default:
		return "", false
	}
}

// PresetShader returns the core.ShaderProgram for preset, decoded from its precompiled IR once on first use.
// On builds without shaders (nsgo_noshader), it returns (nil, err) matching errors.ErrUnsupported.
func PresetShader(preset UIMaterialPreset) (*core.ShaderProgram, error) {
	def, ok := uiMaterialPresetDefs[preset]
	if !ok {
		return nil, fmt.Errorf("gameui: unknown shader preset %q", preset)
	}
	presetCacheMu.Lock()
	entry := presetCache[preset]
	if entry == nil {
		entry = &compiledPresetEntry{}
		presetCache[preset] = entry
	}
	presetCacheMu.Unlock()

	entry.once.Do(func() {
		entry.prog, entry.err = core.LoadShaderIR(def.ir)
	})
	return entry.prog, entry.err
}

func presetDefaultUniforms(preset UIMaterialPreset) core.Uniforms {
	def, ok := uiMaterialPresetDefs[preset]
	if !ok {
		return nil
	}
	out := make(core.Uniforms, len(def.uniforms))
	for _, spec := range def.uniforms {
		out[spec.kageName] = spec.defVal
	}
	return out
}

func presetUniformSpecByYAML(preset UIMaterialPreset, yamlName string) (presetUniformSpec, bool) {
	def, ok := uiMaterialPresetDefs[preset]
	if !ok {
		return presetUniformSpec{}, false
	}
	for _, spec := range def.uniforms {
		if spec.yamlName == yamlName {
			return spec, true
		}
	}
	return presetUniformSpec{}, false
}

func newPresetMaterial(preset UIMaterialPreset, overrides ...core.Uniforms) *UIMaterial {
	var u core.Uniforms
	for _, ov := range overrides {
		if len(ov) == 0 {
			continue
		}
		if u == nil {
			u = make(core.Uniforms, len(ov))
		}
		for k, v := range ov {
			u[k] = v
		}
	}
	return &UIMaterial{
		Preset:   preset,
		Uniforms: u,
	}
}

// SheenSweep returns a UIMaterial configured with PresetSheenSweep and optional uniform overrides
// (such as Time, Speed, Angle, Width, Intensity, BaseColor, and SheenColor).
func SheenSweep(uniforms ...core.Uniforms) *UIMaterial {
	return newPresetMaterial(PresetSheenSweep, uniforms...)
}

// NeonGlowBorder returns a UIMaterial configured with PresetNeonGlowBorder and optional uniform overrides
// (such as Time, BaseColor, GlowColor, SecondaryColor, BorderWidth, GlowRadius, CornerRadius, PulseSpeed, PulseAmount, and Intensity).
func NeonGlowBorder(uniforms ...core.Uniforms) *UIMaterial {
	return newPresetMaterial(PresetNeonGlowBorder, uniforms...)
}

// Dissolve returns a UIMaterial configured with PresetDissolve and optional uniform overrides
// (such as Progress, EdgeWidth, EdgeColor, BaseColor, NoiseScale, and Seed).
// Attach an auxiliary noise map to Images[0] to drive erosion from a custom texture instead of procedural noise.
func Dissolve(uniforms ...core.Uniforms) *UIMaterial {
	return newPresetMaterial(PresetDissolve, uniforms...)
}

// ChromaticGlitch returns a UIMaterial configured with PresetChromaticGlitch and optional uniform overrides
// (such as Time, Intensity, Shift, Scanlines, BaseColor, and AccentColor).
func ChromaticGlitch(uniforms ...core.Uniforms) *UIMaterial {
	return newPresetMaterial(PresetChromaticGlitch, uniforms...)
}

// RadialCooldownGlow returns a UIMaterial configured with PresetRadialCooldownGlow and optional uniform overrides
// (such as Progress, Time, StartAngle, Clockwise, BaseColor, CooldownColor, GlowColor, EdgeWidth, and Intensity).
func RadialCooldownGlow(uniforms ...core.Uniforms) *UIMaterial {
	return newPresetMaterial(PresetRadialCooldownGlow, uniforms...)
}
