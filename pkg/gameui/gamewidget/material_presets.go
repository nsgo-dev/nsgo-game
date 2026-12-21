package gamewidget

import (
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
	source   string
	uniforms []presetUniformSpec
}

const sheenSweepKageSource = `package main

var Time float
var Speed float
var Angle float
var Width float
var Intensity float
var BaseColor vec4
var SheenColor vec4
var UseImage float

func Fragment(dst vec4, pos vec2) vec4 {
	var base vec4
	var uv vec2
	if UseImage > 0.5 {
		base = image0At(dst.xy)
		uv = dst.xy / max(image0Size(), vec2(1.0))
	} else {
		base = vec4(BaseColor.rgb*BaseColor.a, BaseColor.a)
		uv = pos / max(rectSize(), vec2(1.0))
	}
	if base.a <= 0.0 {
		return vec4(0.0)
	}
	dir := vec2(cos(Angle), sin(Angle))
	proj := dot(uv-vec2(0.5), dir)
	center := fract(Time*Speed)*2.4 - 1.2
	w := max(Width, 0.01)
	d := abs(proj-center) / w
	band := clamp(1.0-d, 0.0, 1.0)
	sheen := band * band * (3.0 - 2.0*band) * max(Intensity, 0.0) * SheenColor.a
	rgb := min(base.rgb+SheenColor.rgb*sheen*base.a, vec3(base.a))
	return vec4(rgb, base.a)
}
`

const neonGlowBorderKageSource = `package main

var Time float
var BaseColor vec4
var GlowColor vec4
var SecondaryColor vec4
var BorderWidth float
var GlowRadius float
var CornerRadius float
var PulseSpeed float
var PulseAmount float
var Intensity float
var UseImage float

func Fragment(dst vec4, pos vec2) vec4 {
	size := max(rectSize(), vec2(1.0))
	p := pos
	if UseImage > 0.5 {
		scale := max(pixelScale(), 0.0001)
		p = dst.xy / scale
		size = max(image0Size()/scale, vec2(1.0))
	}
	half := size * 0.5
	q := p - half
	bw := max(BorderWidth, 0.5)
	inset := max(bw*0.5, 1.0)
	maxR := max(min(half.x, half.y)-inset, 0.0)
	r := clamp(CornerRadius, 0.0, maxR)
	b := max(half-vec2(r+inset), vec2(0.0))
	dVec := abs(q) - b
	sdf := length(max(dVec, vec2(0.0))) + min(max(dVec.x, dVec.y), 0.0) - r

	inside := 1.0 - smoothstep(-0.75, 0.75, sdf)
	coreMask := 1.0 - smoothstep(max(bw*0.5-0.75, 0.0), bw*0.5+0.75, abs(sdf))
	gr := max(GlowRadius, 1.0)
	glow := exp(-abs(sdf) / gr * 2.5)

	ang := atan2(q.y, q.x)
	wave := 0.5 + 0.5*sin(ang*2.0-Time*PulseSpeed*2.0)
	pulse := 1.0 + clamp(PulseAmount, 0.0, 1.0)*sin(Time*PulseSpeed)
	secMix := clamp(SecondaryColor.a, 0.0, 1.0) * wave
	neonRGB := mix(GlowColor.rgb, SecondaryColor.rgb, secMix)
	neonA := max(GlowColor.a, SecondaryColor.a*secMix)

	var base vec4
	if UseImage > 0.5 {
		base = image0At(dst.xy)
	} else {
		base = vec4(BaseColor.rgb*BaseColor.a, BaseColor.a) * inside
	}
	ga := clamp((coreMask+glow*0.65)*max(Intensity, 0.0)*pulse*neonA, 0.0, 1.0)
	outA := clamp(base.a+ga*(1.0-base.a), 0.0, 1.0)
	outRGB := min(base.rgb*(1.0-coreMask*0.7)+neonRGB*ga, vec3(outA))
	return vec4(outRGB, outA)
}
`

const dissolveKageSource = `package main

var Progress float
var EdgeWidth float
var EdgeColor vec4
var BaseColor vec4
var NoiseScale float
var Seed float
var HasNoiseTex float
var UseImage float

func hash2(cell vec2) float {
	v := dot(cell, vec2(127.1, 311.7)) + Seed*17.13
	return fract(sin(v) * 43758.5453)
}

func valueNoise(uv vec2) float {
	sc := max(NoiseScale, 1.0)
	g := uv * sc
	i := floor(g)
	f := fract(g)
	u := f * f * (vec2(3.0) - 2.0*f)
	n00 := hash2(i)
	n10 := hash2(i + vec2(1.0, 0.0))
	n01 := hash2(i + vec2(0.0, 1.0))
	n11 := hash2(i + vec2(1.0, 1.0))
	return mix(mix(n00, n10, u.x), mix(n01, n11, u.x), u.y)
}

func noiseAt(uv vec2) float {
	if HasNoiseTex > 0.5 {
		clamped := clamp(uv, vec2(0.0), vec2(0.9999))
		var nc vec4
		if UseImage > 0.5 {
			nc = image1At(clamped * image1Size())
		} else {
			nc = image0At(clamped * image0Size())
		}
		rgb := nc.rgb
		if nc.a > 0.001 {
			rgb = rgb / nc.a
		}
		return clamp(dot(rgb, vec3(0.2126, 0.7152, 0.0722)), 0.0, 1.0)
	}
	return valueNoise(uv)
}

func Fragment(dst vec4, pos vec2) vec4 {
	var base vec4
	var uv vec2
	if UseImage > 0.5 {
		base = image0At(dst.xy)
		uv = dst.xy / max(image0Size(), vec2(1.0))
	} else {
		base = vec4(BaseColor.rgb*BaseColor.a, BaseColor.a)
		uv = pos / max(rectSize(), vec2(1.0))
	}
	if base.a <= 0.0 {
		return vec4(0.0)
	}
	p := clamp(Progress, 0.0, 1.0)
	if p >= 1.0 {
		return vec4(0.0)
	}
	if p <= 0.0 {
		return base
	}
	n := noiseAt(uv)
	if n < p {
		return vec4(0.0)
	}
	if EdgeWidth > 0.0 && n < p+EdgeWidth && EdgeColor.a > 0.0 {
		edgeT := 1.0 - clamp((n-p)/max(EdgeWidth, 0.0001), 0.0, 1.0)
		k := clamp(edgeT*EdgeColor.a, 0.0, 1.0)
		rgb := mix(base.rgb, EdgeColor.rgb*base.a, k)
		return vec4(min(rgb, vec3(base.a)), base.a)
	}
	return base
}
`

const chromaticGlitchKageSource = `package main

var Time float
var Intensity float
var Shift float
var Scanlines float
var BaseColor vec4
var AccentColor vec4
var UseImage float

func Fragment(dst vec4, pos vec2) vec4 {
	inten := clamp(Intensity, 0.0, 1.0)
	bands := max(Scanlines, 1.0)
	stepT := floor(Time * 15.0)
	var uv vec2
	if UseImage > 0.5 {
		uv = dst.xy / max(image0Size(), vec2(1.0))
	} else {
		uv = pos / max(rectSize(), vec2(1.0))
	}
	row := floor(uv.y * bands)
	rnd := fract(sin(row*127.1+stepT*311.7) * 43758.5453)
	burst := step(0.65-0.35*inten, fract(sin(row*43.7+stepT*19.3)*9137.3))
	jitter := (rnd*2.0 - 1.0) * max(Shift, 0.0) * inten
	offset := jitter * (0.35 + 0.65*burst)
	scan := 1.0 - 0.16*inten*step(0.5, fract(uv.y*bands*2.0))

	if UseImage > 0.5 {
		cR := image0At(dst.xy + vec2(offset, 0.0))
		cG := image0At(dst.xy)
		cB := image0At(dst.xy - vec2(offset, 0.0))
		a := max(cG.a, max(cR.a, cB.a))
		if a <= 0.0 {
			return vec4(0.0)
		}
		rgb := min(vec3(cR.r, cG.g, cB.b)*scan, vec3(a))
		return vec4(rgb, a)
	}

	a := clamp(BaseColor.a, 0.0, 1.0)
	if a <= 0.0 {
		return vec4(0.0)
	}
	edge := clamp(1.0-min(uv.x, 1.0-uv.x)*10.0, 0.0, 1.0)
	splitMix := clamp((burst*0.75+edge*0.5)*inten, 0.0, 1.0)
	fringe := vec3(BaseColor.r, mix(BaseColor.g, AccentColor.g, 0.8), mix(BaseColor.b, AccentColor.b, 0.9))
	rgb := mix(BaseColor.rgb, fringe, splitMix) * scan
	rgb = clamp(rgb, vec3(0.0), vec3(1.0))
	return vec4(rgb*a, a)
}
`

const radialCooldownGlowKageSource = `package main

var Progress float
var Time float
var StartAngle float
var Clockwise float
var BaseColor vec4
var CooldownColor vec4
var GlowColor vec4
var EdgeWidth float
var Intensity float
var UseImage float

func Fragment(dst vec4, pos vec2) vec4 {
	var base vec4
	var uv vec2
	if UseImage > 0.5 {
		base = image0At(dst.xy)
		uv = dst.xy / max(image0Size(), vec2(1.0))
	} else {
		base = vec4(BaseColor.rgb*BaseColor.a, BaseColor.a)
		uv = pos / max(rectSize(), vec2(1.0))
	}
	if base.a <= 0.0 {
		return vec4(0.0)
	}

	p := clamp(Progress, 0.0, 1.0)
	q := uv - vec2(0.5)
	ang := atan2(q.y, q.x) - StartAngle
	if Clockwise <= 0.5 {
		ang = -ang
	}
	t := fract(ang / 6.283185307179586)

	outRGB := base.rgb
	if t > p {
		ca := clamp(CooldownColor.a, 0.0, 1.0)
		outRGB = mix(outRGB, CooldownColor.rgb*base.a, ca)
	}

	pulse := 0.85 + 0.15*sin(Time*6.0)
	if p > 0.001 && p < 0.999 {
		ew := max(EdgeWidth, 0.005)
		dist := abs(t - p)
		edge := clamp(1.0-dist/ew, 0.0, 1.0)
		glow := edge * edge * max(Intensity, 0.0) * pulse * GlowColor.a
		outRGB = min(outRGB+GlowColor.rgb*glow*base.a, vec3(base.a))
	} else if p >= 0.999 {
		rim := smoothstep(0.36, 0.5, length(q)) * 0.45 * max(Intensity, 0.0) * pulse * GlowColor.a
		outRGB = min(outRGB+GlowColor.rgb*rim*base.a, vec3(base.a))
	}
	return vec4(outRGB, base.a)
}
`

var uiMaterialPresetDefs = map[UIMaterialPreset]presetDef{
	PresetSheenSweep: {
		source: sheenSweepKageSource,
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
		source: neonGlowBorderKageSource,
		uniforms: []presetUniformSpec{
			{yamlName: "time", kageName: "Time", kind: presetUniformFloat, defVal: 0.0},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: core.RGBA(0x0f172a, 0.92)},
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
		source: dissolveKageSource,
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
		source: chromaticGlitchKageSource,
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
		source: radialCooldownGlowKageSource,
		uniforms: []presetUniformSpec{
			{yamlName: "progress", kageName: "Progress", kind: presetUniformFloat, hasMin: true, minVal: 0, hasMax: true, maxVal: 1, defVal: 0.5},
			{yamlName: "time", kageName: "Time", kind: presetUniformFloat, defVal: 0.0},
			{yamlName: "startAngle", kageName: "StartAngle", kind: presetUniformFloat, defVal: -math.Pi / 2},
			{yamlName: "clockwise", kageName: "Clockwise", kind: presetUniformBool, defVal: true},
			{yamlName: "baseColor", kageName: "BaseColor", kind: presetUniformColor, defVal: core.RGB(0x1e293b)},
			{yamlName: "cooldownColor", kageName: "CooldownColor", kind: presetUniformColor, defVal: core.RGBA(0x020617, 0.72)},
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
	def, ok := uiMaterialPresetDefs[preset]
	if !ok {
		return "", false
	}
	return def.source, true
}

// PresetShader returns the lazily compiled core.ShaderProgram for preset.
// Programs compile once on first use so builds without HUD shaders do not incur startup cost.
// On builds without shader compilation (such as nsgo_noshader or nsgo_nokage), it returns (nil, err) matching errors.ErrUnsupported.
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
		entry.prog, entry.err = core.CompileShader(def.source)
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
