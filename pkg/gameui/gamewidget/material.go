package gamewidget

import (
	"maps"
	"math"
	"reflect"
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
	if hasProgress {
		p := float32(0)
		if isFinite32(progress) {
			p = clampf(progress, 0, 1)
		}
		if canBindUniform(prog, "Progress", float64(p)) {
			u["Progress"] = float64(p)
		}
	}
	if isPositiveFinite32(cornerRadius) && canBindUniform(prog, "CornerRadius", float64(cornerRadius)) {
		u["CornerRadius"] = float64(cornerRadius)
	}
	if prog.HasUniform("Bounds") {
		bx, by := float64(bounds.Origin.X), float64(bounds.Origin.Y)
		bw, bh := float64(bounds.Size.Width), float64(bounds.Size.Height)
		if !math.IsNaN(bx) && !math.IsInf(bx, 0) && !math.IsNaN(by) && !math.IsInf(by, 0) &&
			!math.IsNaN(bw) && !math.IsInf(bw, 0) && !math.IsNaN(bh) && !math.IsInf(bh, 0) {
			bv := []float64{bx, by, bw, bh}
			if canBindUniform(prog, "Bounds", bv) {
				u["Bounds"] = bv
			}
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
	if len(m.Images) > 0 && hasValidImageSource(m.Images[0]) {
		hasNoiseVal = 1.0
	}
	if canBindUniform(prog, "HasNoiseTex", hasNoiseVal) {
		u["HasNoiseTex"] = hasNoiseVal
	}

	userKeys := make([]string, 0, len(m.Uniforms))
	for k, v := range m.Uniforms {
		if canBindUniform(prog, k, v) {
			u[k] = v
			userKeys = append(userKeys, k)
		}
	}

	paint, ok := tryProgramPaint(prog, u, m.Images)
	if !ok && len(userKeys) > 0 {
		// Drop any user uniform whose concrete type mismatches an unexported slot constraint
		// (such as a color AnimatedNode bound to a scalar float or a core.Color bound to [3]float).
		for _, k := range userKeys {
			if _, singleOK := tryProgramPaint(prog, core.Uniforms{k: u[k]}, nil); !singleOK {
				delete(u, k)
			}
		}
		paint, ok = tryProgramPaint(prog, u, m.Images)
	}
	if !ok || paint == (core.ShaderPaint{}) {
		return core.ShaderPaint{}, false
	}
	return paint, true
}

func hasValidImageSource(img core.ImageSource) bool {
	return img.URI != "" || len(img.Data) > 0 || img.Pixels != nil
}

func tryProgramPaint(prog *core.ShaderProgram, u core.Uniforms, images []core.ImageSource) (paint core.ShaderPaint, ok bool) {
	defer func() {
		if recover() != nil {
			paint = core.ShaderPaint{}
			ok = false
		}
	}()
	return prog.Paint(u, images...), true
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

func isNilAnimatedNode(n core.AnimatedNode) bool {
	if n == nil {
		return true
	}
	rv := reflect.ValueOf(n)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

func uniformValueLanes(value any, slotLanes int) (int, bool) {
	switch x := value.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return 1, true
	case float32:
		if !isFinite32(x) {
			return 0, false
		}
		return 1, true
	case int, int32, int64, uint, uint32, uint64, bool:
		return 1, true
	case core.Constant:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return 1, true
	case core.Color:
		if slotLanes == 3 {
			return 3, true
		}
		return 4, true
	case core.AnimatedNode:
		if isNilAnimatedNode(x) {
			return 0, false
		}
		return 1, true
	case []float64:
		if len(x) == 0 {
			return 0, false
		}
		for _, f := range x {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return 0, false
			}
		}
		return len(x), true
	case []float32:
		if len(x) == 0 {
			return 0, false
		}
		for _, f := range x {
			if !isFinite32(f) {
				return 0, false
			}
		}
		return len(x), true
	case []int:
		return len(x), len(x) > 0
	case []core.AnimatedNode:
		total := 0
		for _, e := range x {
			if isNilAnimatedNode(e) {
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

func sanitizeCornerRadius(v float32) float32 {
	if !isFinite32(v) || v <= 0 {
		return 0
	}
	return v
}

func sanitizeCornerRadii(r CornerRadii) CornerRadii {
	return CornerRadii{
		TopLeft:     sanitizeCornerRadius(r.TopLeft),
		TopRight:    sanitizeCornerRadius(r.TopRight),
		BottomRight: sanitizeCornerRadius(r.BottomRight),
		BottomLeft:  sanitizeCornerRadius(r.BottomLeft),
	}
}

func hasNonZeroCornerRadii(r CornerRadii) bool {
	return r.TopLeft > 0 || r.TopRight > 0 || r.BottomRight > 0 || r.BottomLeft > 0
}

func maxCornerRadius(r CornerRadii) float32 {
	return max(max(r.TopLeft, r.TopRight), max(r.BottomRight, r.BottomLeft))
}

func sanitizeEdge(p core.Points) float32 {
	v := float32(p)
	if !isFinite32(v) {
		return 0
	}
	return v
}

func (m *UIMaterial) expandedRect(bounds core.Bounds) (x, y, w, h float32, ok bool) {
	bx, by := float32(bounds.Origin.X), float32(bounds.Origin.Y)
	bw, bh := float32(bounds.Size.Width), float32(bounds.Size.Height)
	if !isFinite32(bx) || !isFinite32(by) || !isPositiveFinite32(bw) || !isPositiveFinite32(bh) {
		return 0, 0, 0, 0, false
	}
	pl, pt := sanitizeEdge(m.Padding.Left), sanitizeEdge(m.Padding.Top)
	pr, pb := sanitizeEdge(m.Padding.Right), sanitizeEdge(m.Padding.Bottom)
	x = bx - pl
	y = by - pt
	w = bw + pl + pr
	h = bh + pt + pb
	if !isFinite32(x) || !isFinite32(y) || !isPositiveFinite32(w) || !isPositiveFinite32(h) {
		return 0, 0, 0, 0, false
	}
	return x, y, w, h, true
}

func (m *UIMaterial) effectiveClipRadius(fallback CornerRadii) CornerRadii {
	cr := sanitizeCornerRadii(m.ClipRadius)
	if hasNonZeroCornerRadii(cr) {
		return cr
	}
	return sanitizeCornerRadii(fallback)
}

func (m *UIMaterial) prepareFill(
	d *core.Drawing,
	bounds core.Bounds,
	state WidgetState,
	progress float32,
	hasProgress bool,
	fallbackRadius CornerRadii,
	baseColor core.Color,
	theme *Theme,
) (paint core.ShaderPaint, x, y, w, h float32, clipR CornerRadii, ok bool) {
	if d == nil || !m.shadersEnabled(theme) {
		return core.ShaderPaint{}, 0, 0, 0, 0, CornerRadii{}, false
	}
	x, y, w, h, ok = m.expandedRect(bounds)
	if !ok {
		return core.ShaderPaint{}, 0, 0, 0, 0, CornerRadii{}, false
	}
	clipR = m.effectiveClipRadius(fallbackRadius)
	expandedBounds := core.Bounds{
		Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
	paint, ok = m.buildPaint(expandedBounds, state, progress, hasProgress, false, maxCornerRadius(clipR), baseColor)
	if !ok {
		return core.ShaderPaint{}, 0, 0, 0, 0, CornerRadii{}, false
	}
	return paint, x, y, w, h, clipR, true
}

func emitShaderFill(d *core.Drawing, paint core.ShaderPaint, x, y, w, h float32, clipR CornerRadii) {
	d.Save()
	if hasNonZeroCornerRadii(clipR) {
		d.ClipPath(boxPath(new(core.Path), x, y, w, h, clipR), core.NonZero)
	}
	d.DrawShader(paint, x, y, w, h)
	d.Restore()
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
	paint, x, y, w, h, clipR, ok := m.prepareFill(d, bounds, state, progress, hasProgress, fallbackRadius, baseColor, theme)
	if !ok {
		return false
	}
	emitShaderFill(d, paint, x, y, w, h, clipR)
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
	clipR := sanitizeCornerRadii(m.ClipRadius)
	paint, ok := m.buildPaint(bounds, state, progress, hasProgress, true, maxCornerRadius(m.effectiveClipRadius(fallbackRadius)), baseColor)
	if !ok {
		return false
	}
	d.Save()
	if hasNonZeroCornerRadii(clipR) {
		x, y := float32(bounds.Origin.X), float32(bounds.Origin.Y)
		w, h := float32(bounds.Size.Width), float32(bounds.Size.Height)
		if isFinite32(x) && isFinite32(y) && isPositiveFinite32(w) && isPositiveFinite32(h) {
			d.ClipPath(boxPath(new(core.Path), x, y, w, h, clipR), core.NonZero)
		}
	}
	d.SetShader(paint)
	drawFn(d)
	d.ClearShader()
	d.Restore()
	return true
}
