package gamewidget

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// UIMaterialMode selects how a UIMaterial emits canvas shader operations.
type UIMaterialMode uint8

const (
	// UIMaterialAuto chooses Drawing.SetShader when shading an image or nine-slice and Drawing.DrawShader for procedural fills and borders.
	UIMaterialAuto UIMaterialMode = iota
	// UIMaterialFill emits Drawing.DrawShader over the widget or StyleBox bounds.
	UIMaterialFill
	// UIMaterialShade wraps image or nine-slice drawing in Drawing.SetShader and Drawing.ClearShader.
	UIMaterialShade
)

// String returns the screen-file name of m ("auto", "fill", or "shade").
func (m UIMaterialMode) String() string {
	switch m {
	case UIMaterialFill:
		return "fill"
	case UIMaterialShade:
		return "shade"
	default:
		return "auto"
	}
}

// ParseUIMaterialMode maps a screen-file material mode ("auto", "fill", or "shade") to its UIMaterialMode, reporting whether s was recognized.
func ParseUIMaterialMode(s string) (UIMaterialMode, bool) {
	switch s {
	case "auto":
		return UIMaterialAuto, true
	case "fill":
		return UIMaterialFill, true
	case "shade":
		return UIMaterialShade, true
	default:
		return 0, false
	}
}

// UIMaterial binds a compiled NSGo core.ShaderProgram (or prebuilt core.ShaderPaint) with typed uniforms
// (including core.AnimatedNode frame-clock values), auxiliary textures, optional rounded-rect clipping,
// and padding for gameui widgets and StyleBoxShader.
type UIMaterial struct {
	// Preset names a built-in Kage UI shader preset (PresetSheenSweep, PresetNeonGlowBorder,
	// PresetDissolve, PresetChromaticGlitch, or PresetRadialCooldownGlow).
	// When Program is nil and Preset is non-empty, the preset program is compiled lazily on first draw.
	Preset UIMaterialPreset

	// Program is a compiled Kage or WGSL shader program evaluated into a core.ShaderPaint during drawing.
	// When Program is nil and Paint is non-zero, Paint is used directly.
	Program *core.ShaderProgram

	// Paint is an optional prebuilt core.ShaderPaint used when Program is nil and Preset is empty.
	Paint core.ShaderPaint

	// Uniforms holds shader uniform values keyed by the shader's exported variable name.
	// Values may be numbers, bools, core.Color, core.AnimatedNode, or slices of them.
	// Keys not declared by Program are ignored safely.
	Uniforms core.Uniforms

	// Images holds auxiliary textures bound to the shader's image slots
	// (image0..image3 for DrawShader; image1..image3 for SetShader where image0 is the drawn image).
	Images []core.ImageSource

	// Mode selects whether the material runs via DrawShader (UIMaterialFill), SetShader (UIMaterialShade),
	// or chooses automatically based on whether the widget or StyleBox draws an image (UIMaterialAuto).
	Mode UIMaterialMode

	// ClipRadius clips DrawShader output to a rounded rectangle with per-corner radii.
	// When all four radii are zero, the widget or StyleBox's own corner radius is used.
	ClipRadius CornerRadii

	// Padding expands (> 0) or insets (< 0) the DrawShader rectangle relative to the widget or StyleBox bounds.
	// Positive Padding grows outward (for example to give outer neon glow halos room to bleed past widget bounds).
	Padding core.Edges

	// FallbackColor is an optional flat fill color used when canvas shaders are disabled or unavailable
	// and the widget or StyleBox has no fill color of its own.
	FallbackColor core.Color

	// Disabled turns off shader emission so the widget or StyleBox uses its flat or image fallback path.
	Disabled bool
}

// NewShaderMaterial returns a UIMaterial bound to program, optional uniforms, and auxiliary images.
func NewShaderMaterial(program *core.ShaderProgram, uniforms core.Uniforms, images ...core.ImageSource) *UIMaterial {
	var u core.Uniforms
	if len(uniforms) > 0 {
		u = maps.Clone(uniforms)
	}
	var imgs []core.ImageSource
	if len(images) > 0 {
		imgs = slices.Clone(images)
	}
	return &UIMaterial{
		Program:  program,
		Uniforms: u,
		Images:   imgs,
	}
}

// NewPaintMaterial returns a UIMaterial wrapping a prebuilt core.ShaderPaint.
func NewPaintMaterial(paint core.ShaderPaint) *UIMaterial {
	return &UIMaterial{Paint: paint}
}

// Clone returns a copy of m with cloned Uniforms and Images slices so mutations do not alias.
func (m *UIMaterial) Clone() *UIMaterial {
	if m == nil {
		return nil
	}
	out := *m
	if len(m.Uniforms) > 0 {
		out.Uniforms = maps.Clone(m.Uniforms)
	}
	if len(m.Images) > 0 {
		out.Images = slices.Clone(m.Images)
	}
	return &out
}

// SetUniform sets Uniforms[name] = value (allocating Uniforms when nil) and returns m for chaining.
func (m *UIMaterial) SetUniform(name string, value any) *UIMaterial {
	if m == nil || name == "" {
		return m
	}
	if m.Uniforms == nil {
		m.Uniforms = make(core.Uniforms)
	}
	m.Uniforms[name] = value
	return m
}

// ResolveProgram returns m.Program if non-nil, otherwise lazily compiles m.Preset.
// It returns (nil, nil) when neither Program nor Preset is set.
func (m *UIMaterial) ResolveProgram() (*core.ShaderProgram, error) {
	if m == nil {
		return nil, nil
	}
	if m.Program != nil {
		return m.Program, nil
	}
	if m.Preset != "" {
		return PresetShader(m.Preset)
	}
	return nil, nil
}

// ShaderPaint builds the core.ShaderPaint for m at bounds with widget state and normalized progress in [0, 1].
// It returns (core.ShaderPaint{}, false) when m is nil, disabled, or has no compilable program or prebuilt paint.
func (m *UIMaterial) ShaderPaint(bounds core.Bounds, state WidgetState, progress float32) (core.ShaderPaint, bool) {
	return m.buildPaint(bounds, state, progress, false, false, 0, 0)
}

// Draw emits a procedural DrawShader fill for m into d over bounds (grown by m.Padding and clipped by m.ClipRadius),
// preserving caller drawing state via Save/Restore. It reports whether a shader op was emitted.
func (m *UIMaterial) Draw(d *core.Drawing, bounds core.Bounds) bool {
	return m.drawFill(d, bounds, WidgetState{}, 0, false, CornerRadii{}, 0, nil)
}

type materialWidget interface {
	widgetMaterial() *UIMaterial
}

// WidgetMaterial returns the UIMaterial attached to w, or nil when w has none or does not support materials.
func WidgetMaterial(w Widget) *UIMaterial {
	if mw, ok := w.(materialWidget); ok {
		return mw.widgetMaterial()
	}
	return nil
}

func (m *UIMaterial) shadersEnabled(theme *Theme) bool {
	if m == nil || m.Disabled {
		return false
	}
	if theme != nil && theme.DisableShaders {
		return false
	}
	return true
}

func (m *UIMaterial) buildPaint(
	bounds core.Bounds,
	state WidgetState,
	progress float32,
	hasProgress bool,
	useImage bool,
	cornerRadius float32,
	baseColor core.Color,
) (core.ShaderPaint, bool) {
	if m == nil || m.Disabled {
		return core.ShaderPaint{}, false
	}
	prog, err := m.ResolveProgram()
	if err != nil {
		return core.ShaderPaint{}, false
	}
	if prog == nil {
		zero := core.ShaderPaint{}
		if m.Paint == zero {
			return core.ShaderPaint{}, false
		}
		return m.Paint, true
	}

	u := make(core.Uniforms, len(m.Uniforms)+10)
	if m.Preset != "" {
		for k, v := range presetDefaultUniforms(m.Preset) {
			if canBindUniform(prog, k, v) {
				u[k] = v
			}
		}
	}
	// Inject contextual defaults before explicit m.Uniforms so user uniforms always win.
	if visibleColor(baseColor) && canBindUniform(prog, "BaseColor", baseColor) {
		u["BaseColor"] = baseColor
	}
	if hasProgress && canBindUniform(prog, "Progress", float64(clampf(progress, 0, 1))) {
		u["Progress"] = float64(clampf(progress, 0, 1))
	}
	if cornerRadius > 0 && canBindUniform(prog, "CornerRadius", float64(cornerRadius)) {
		u["CornerRadius"] = float64(cornerRadius)
	}
	if prog.HasUniform("Bounds") {
		bv := []float64{
			float64(bounds.Origin.X),
			float64(bounds.Origin.Y),
			float64(bounds.Size.Width),
			float64(bounds.Size.Height),
		}
		if canBindUniform(prog, "Bounds", bv) {
			u["Bounds"] = bv
		}
	}
	for _, flag := range [...]struct {
		name string
		on   bool
	}{
		{"Hover", state.Hovered},
		{"Pressed", state.Pressed},
		{"Focused", state.Focused},
		{"Disabled", state.Disabled},
	} {
		v := 0.0
		if flag.on {
			v = 1.0
		}
		if canBindUniform(prog, flag.name, v) {
			u[flag.name] = v
		}
	}
	useImageVal := 0.0
	if useImage {
		useImageVal = 1.0
	}
	if canBindUniform(prog, "UseImage", useImageVal) {
		u["UseImage"] = useImageVal
	}
	hasNoiseVal := 0.0
	if len(m.Images) > 0 {
		hasNoiseVal = 1.0
	}
	if canBindUniform(prog, "HasNoiseTex", hasNoiseVal) {
		u["HasNoiseTex"] = hasNoiseVal
	}

	for k, v := range m.Uniforms {
		if canBindUniform(prog, k, v) {
			u[k] = v
		}
	}

	paint := prog.Paint(u, m.Images...)
	if paint == (core.ShaderPaint{}) {
		return core.ShaderPaint{}, false
	}
	return paint, true
}

func canBindUniform(prog *core.ShaderProgram, name string, value any) bool {
	if prog == nil || value == nil {
		return false
	}
	_, n, ok := prog.UniformLanes(name)
	if !ok || n <= 0 {
		return false
	}
	need, valid := uniformValueLanes(value, n)
	return valid && need > 0 && need <= n
}

func uniformValueLanes(value any, slotLanes int) (int, bool) {
	switch x := value.(type) {
	case float64, float32, int, int32, int64, uint, uint32, uint64, bool, core.Constant:
		return 1, true
	case core.Color:
		if slotLanes == 3 {
			return 3, true
		}
		return 4, true
	case core.AnimatedNode:
		if x == nil {
			return 0, false
		}
		return 1, true
	case []float64:
		return len(x), len(x) > 0
	case []float32:
		return len(x), len(x) > 0
	case []int:
		return len(x), len(x) > 0
	case []core.AnimatedNode:
		total := 0
		for _, e := range x {
			if e == nil {
				return 0, false
			}
			total++
		}
		return total, total > 0
	case []any:
		total := 0
		for _, e := range x {
			c, ok := uniformValueLanes(e, slotLanes)
			if !ok {
				return 0, false
			}
			total += c
		}
		return total, total > 0
	default:
		return 0, false
	}
}

func hasNonZeroCornerRadii(r CornerRadii) bool {
	return r.TopLeft > 0 || r.TopRight > 0 || r.BottomRight > 0 || r.BottomLeft > 0
}

func maxCornerRadius(r CornerRadii) float32 {
	return max(max(r.TopLeft, r.TopRight), max(r.BottomRight, r.BottomLeft))
}

func (m *UIMaterial) expandedRect(bounds core.Bounds) (x, y, w, h float32) {
	x = float32(bounds.Origin.X) - float32(m.Padding.Left)
	y = float32(bounds.Origin.Y) - float32(m.Padding.Top)
	w = float32(bounds.Size.Width) + float32(m.Padding.Left+m.Padding.Right)
	h = float32(bounds.Size.Height) + float32(m.Padding.Top+m.Padding.Bottom)
	return x, y, w, h
}

func (m *UIMaterial) effectiveClipRadius(fallback CornerRadii) CornerRadii {
	if hasNonZeroCornerRadii(m.ClipRadius) {
		return m.ClipRadius
	}
	return fallback
}

func (m *UIMaterial) drawFill(
	d *core.Drawing,
	bounds core.Bounds,
	state WidgetState,
	progress float32,
	hasProgress bool,
	fallbackRadius CornerRadii,
	baseColor core.Color,
	theme *Theme,
) bool {
	if d == nil || !m.shadersEnabled(theme) {
		return false
	}
	x, y, w, h := m.expandedRect(bounds)
	if !(w > 0) || !(h > 0) {
		return false
	}
	clipR := m.effectiveClipRadius(fallbackRadius)
	expandedBounds := core.Bounds{
		Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
	paint, ok := m.buildPaint(expandedBounds, state, progress, hasProgress, false, maxCornerRadius(clipR), baseColor)
	if !ok {
		return false
	}
	d.Save()
	if hasNonZeroCornerRadii(clipR) {
		d.ClipPath(boxPath(new(core.Path), x, y, w, h, clipR), core.NonZero)
	}
	d.DrawShader(paint, x, y, w, h)
	d.Restore()
	return true
}

func (m *UIMaterial) drawShaded(
	d *core.Drawing,
	bounds core.Bounds,
	state WidgetState,
	progress float32,
	hasProgress bool,
	fallbackRadius CornerRadii,
	baseColor core.Color,
	theme *Theme,
	drawFn func(*core.Drawing),
) bool {
	if d == nil || drawFn == nil || !m.shadersEnabled(theme) {
		return false
	}
	paint, ok := m.buildPaint(bounds, state, progress, hasProgress, true, maxCornerRadius(m.effectiveClipRadius(fallbackRadius)), baseColor)
	if !ok {
		return false
	}
	d.Save()
	if hasNonZeroCornerRadii(m.ClipRadius) {
		x, y := float32(bounds.Origin.X), float32(bounds.Origin.Y)
		w, h := float32(bounds.Size.Width), float32(bounds.Size.Height)
		if w > 0 && h > 0 {
			d.ClipPath(boxPath(new(core.Path), x, y, w, h, m.ClipRadius), core.NonZero)
		}
	}
	d.SetShader(paint)
	drawFn(d)
	d.ClearShader()
	d.Restore()
	return true
}
