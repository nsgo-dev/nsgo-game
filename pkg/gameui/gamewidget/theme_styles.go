package gamewidget

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// Style type names key Theme.Styles with the look of every widget of that type; a variation's WidgetStyle.Base names one of them or another variation.
const (
	StyleTypeButton      = "button"
	StyleTypeLabel       = "label"
	StyleTypePanel       = "panel"
	StyleTypeToggle      = "toggle"
	StyleTypeSlider      = "slider"
	StyleTypeList        = "list"
	StyleTypeProgressBar = "progress_bar"
	StyleTypeTextField   = "text_field"
	// StyleTypeScrollbar styles the scrollbars a Scroll draws; only its Parts draw.
	StyleTypeScrollbar = "scrollbar"
)

// Style part names key WidgetStyle.Parts with the look of a part a widget draws besides its frame; StyleParts lists the ones each type draws.
const (
	// StylePartTrack is the bar a slider's fill and thumb or a scrollbar's thumb move along, or a toggle's switch track or checkbox square.
	StylePartTrack = "track"
	// StylePartFill is the part of a slider's track or a progress bar up to its value.
	StylePartFill = "fill"
	// StylePartThumb is a slider's draggable handle or a scrollbar's thumb, drawn at the value.
	StylePartThumb = "thumb"
	// StylePartKnob is a switch toggle's knob, drawn at the checked or unchecked end of the track.
	StylePartKnob = "knob"
	// StylePartCheck is drawn over a toggle's track while the toggle is checked: the checkbox's mark, or the switch's on track.
	StylePartCheck = "check"
)

// StyleTypes returns the widget type names Theme.Styles styles, in a fixed order.
func StyleTypes() []string {
	return []string{
		StyleTypeButton,
		StyleTypeLabel,
		StyleTypePanel,
		StyleTypeToggle,
		StyleTypeSlider,
		StyleTypeList,
		StyleTypeProgressBar,
		StyleTypeTextField,
		StyleTypeScrollbar,
	}
}

// StyleParts returns the part names WidgetStyle.Parts takes for widgets of typeName, in a fixed order, or nil for a type that draws no parts.
func StyleParts(typeName string) []string {
	switch typeName {
	case StyleTypeSlider:
		return []string{StylePartTrack, StylePartFill, StylePartThumb}
	case StyleTypeToggle:
		return []string{StylePartTrack, StylePartKnob, StylePartCheck}
	case StyleTypeProgressBar:
		return []string{StylePartFill}
	case StyleTypeScrollbar:
		return []string{StylePartTrack, StylePartThumb}
	}
	return nil
}

// StyleBoxKind selects how a StyleBox draws.
type StyleBoxKind uint8

const (
	// StyleBoxFlat draws a filled rectangle with per-side borders, per-corner radii and a drop shadow.
	StyleBoxFlat StyleBoxKind = iota
	// StyleBoxImage draws a nine-slice image.
	StyleBoxImage
	// StyleBoxLine draws a horizontal or vertical line through the middle of its bounds.
	StyleBoxLine
	// StyleBoxShader draws with Material via Drawing.DrawShader (or Drawing.SetShader over Image), falling back to Image or flat drawing when canvas shaders are disabled or unavailable.
	StyleBoxShader
)

// CornerRadii holds a radius in points for each corner of a rectangle.
type CornerRadii struct {
	TopLeft     float32
	TopRight    float32
	BottomRight float32
	BottomLeft  float32
}

// UniformCorners returns CornerRadii with r on every corner.
func UniformCorners(r float32) CornerRadii {
	return CornerRadii{TopLeft: r, TopRight: r, BottomRight: r, BottomLeft: r}
}

// BoxShadow is a flat StyleBox's drop shadow: the box's shape grown by Size on every side, moved by Offset and filled with Color under the box.
type BoxShadow struct {
	Color  core.Color
	Size   float32
	Offset core.Point
}

// StyleBox is a widget frame a theme names once and widget styles reuse: a flat rectangle, a nine-slice image or a line.
type StyleBox struct {
	// Kind selects which of the fields below draw.
	Kind StyleBoxKind
	// Fill is a flat box's fill color; zero or core.Transparent draws no fill.
	Fill core.Color
	// BorderColor and BorderWidth are a flat box's border, drawn inside its bounds with a width per side.
	BorderColor core.Color
	BorderWidth core.Edges
	// Radius rounds a flat box's corners; the border's inner edge follows each radius less the wider of its two sides.
	Radius CornerRadii
	// Shadow is a flat box's drop shadow; a zero Color draws none.
	Shadow BoxShadow
	// Expand grows the drawn area past the widget's bounds on each side, without changing layout, for frames whose art overhangs.
	Expand core.Edges
	// Image is an image box's nine-slice frame.
	Image NineSlice
	// Color and Thickness are a line box's color and stroke width in points (0 draws 1 point); Vertical runs it top to bottom instead of left to right.
	Color     core.Color
	Thickness float32
	Vertical  bool
	// Material optionally shades this StyleBox via Drawing.DrawShader or Drawing.SetShader/Drawing.ClearShader.
	// On StyleBoxShader it drives shader drawing with fallback to Image, flat Fill/Border, or Material.FallbackColor;
	// on StyleBoxImage it wraps Image.Draw in SetShader/ClearShader; on StyleBoxFlat it shades the box via DrawShader.
	Material *UIMaterial
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this StyleBox.
	Backdrop *BackdropEffect
}

// Draw draws the box into bounds grown by Expand.
func (b *StyleBox) Draw(d *core.Drawing, bounds core.Bounds) {
	b.drawWithState(d, bounds, WidgetState{}, nil)
}

func (b *StyleBox) drawWithState(d *core.Drawing, bounds core.Bounds, state WidgetState, theme *Theme) {
	if d == nil || b == nil {
		return
	}
	x := float32(bounds.Origin.X) - float32(b.Expand.Left)
	y := float32(bounds.Origin.Y) - float32(b.Expand.Top)
	w := float32(bounds.Size.Width) + float32(b.Expand.Left+b.Expand.Right)
	h := float32(bounds.Size.Height) + float32(b.Expand.Top+b.Expand.Bottom)
	if !(w > 0) || !(h > 0) {
		return
	}
	expanded := core.Bounds{
		Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
	d.Save()
	switch b.Kind {
	case StyleBoxImage:
		if b.Backdrop.Active() {
			drawBackdropSurface(d, theme, expanded, b.Radius, b.Backdrop, 1)
		}
		if b.Material == nil || !b.Material.drawShaded(d, expanded, state, 0, false, b.Radius, b.Fill, theme, func(d *core.Drawing) {
			b.Image.Draw(d, expanded)
		}) {
			b.Image.Draw(d, expanded)
		}
	case StyleBoxLine:
		b.drawLine(d, x, y, w, h)
	case StyleBoxShader:
		b.drawShader(d, expanded, x, y, w, h, state, theme)
	default:
		if b.Material != nil && b.Material.Mode != UIMaterialShade {
			if paint, sx, sy, sw, sh, clipR, ok := b.Material.prepareFill(d, expanded, state, 0, false, b.Radius, b.Fill, theme); ok {
				b.drawFlatShadow(d, x, y, w, h)
				if b.Backdrop.Active() {
					drawBackdropSurface(d, theme, expanded, b.Radius, b.Backdrop, 1)
				}
				emitShaderFill(d, paint, sx, sy, sw, sh, clipR)
				d.Restore()
				return
			}
		}
		b.drawFlatWithTheme(d, expanded, x, y, w, h, theme)
	}
	d.Restore()
}

func (b *StyleBox) drawShader(d *core.Drawing, expanded core.Bounds, x, y, w, h float32, state WidgetState, theme *Theme) {
	if b.Material != nil && b.Material.shadersEnabled(theme) {
		hasImg := b.Image.hasImage()
		if b.Material.Mode == UIMaterialShade || (b.Material.Mode == UIMaterialAuto && hasImg) {
			if b.Backdrop.Active() {
				drawBackdropSurface(d, theme, expanded, b.Radius, b.Backdrop, 1)
			}
			if hasImg && b.Material.drawShaded(d, expanded, state, 0, false, b.Radius, b.Fill, theme, func(d *core.Drawing) {
				b.Image.Draw(d, expanded)
			}) {
				return
			}
		}
		if b.Material.Mode != UIMaterialShade {
			if paint, sx, sy, sw, sh, clipR, ok := b.Material.prepareFill(d, expanded, state, 0, false, b.Radius, b.Fill, theme); ok {
				b.drawFlatShadow(d, x, y, w, h)
				if b.Backdrop.Active() {
					drawBackdropSurface(d, theme, expanded, b.Radius, b.Backdrop, 1)
				}
				emitShaderFill(d, paint, sx, sy, sw, sh, clipR)
				return
			}
		}
	}
	// Fallback when shaders are disabled or unavailable.
	if b.Image.hasImage() {
		if b.Backdrop.Active() {
			drawBackdropSurface(d, theme, expanded, b.Radius, b.Backdrop, 1)
		}
		b.Image.Draw(d, expanded)
		return
	}
	if visibleColor(b.Fill) || visibleColor(b.BorderColor) || visibleColor(b.Shadow.Color) || b.Backdrop.Active() {
		b.drawFlatWithTheme(d, expanded, x, y, w, h, theme)
		return
	}
	if b.Material != nil && visibleColor(b.Material.FallbackColor) {
		r := b.Material.effectiveClipRadius(b.Radius)
		d.SetFillColor(b.Material.FallbackColor).FillPath(boxPath(new(core.Path), x, y, w, h, r), core.NonZero)
	}
}

func (b *StyleBox) drawFlatShadow(d *core.Drawing, x, y, w, h float32) {
	if s := b.Shadow; visibleColor(s.Color) {
		r := b.Radius
		g := max(0, s.Size)
		sr := r
		if g > 0 {
			sr = CornerRadii{TopLeft: r.TopLeft + g, TopRight: r.TopRight + g, BottomRight: r.BottomRight + g, BottomLeft: r.BottomLeft + g}
		}
		ox, oy := float32(s.Offset.X), float32(s.Offset.Y)
		d.SetFillColor(s.Color).FillPath(boxPath(new(core.Path), x-g+ox, y-g+oy, w+2*g, h+2*g, sr), core.NonZero)
	}
}

func visibleColor(c core.Color) bool { return c != 0 && c != core.Transparent }

func (b *StyleBox) drawLine(d *core.Drawing, x, y, w, h float32) {
	if !visibleColor(b.Color) {
		return
	}
	t := b.Thickness
	if !(t > 0) {
		t = 1
	}
	if b.Vertical {
		t = min(t, w)
		x += float32((w - t) / 2)
		w = t
	} else {
		t = min(t, h)
		y += float32((h - t) / 2)
		h = t
	}
	d.SetFillColor(b.Color).FillPath(boxPath(new(core.Path), x, y, w, h, CornerRadii{}), core.NonZero)
}

func (b *StyleBox) drawFlatWithTheme(d *core.Drawing, expanded core.Bounds, x, y, w, h float32, theme *Theme) {
	r := b.Radius
	b.drawFlatShadow(d, x, y, w, h)
	if b.Backdrop.Active() {
		drawBackdropSurface(d, theme, expanded, r, b.Backdrop, 1)
	}
	bl, bt := max(0, float32(b.BorderWidth.Left)), max(0, float32(b.BorderWidth.Top))
	br, bb := max(0, float32(b.BorderWidth.Right)), max(0, float32(b.BorderWidth.Bottom))
	if !visibleColor(b.BorderColor) || bl+bt+br+bb == 0 {
		if visibleColor(b.Fill) {
			d.SetFillColor(b.Fill).FillPath(boxPath(new(core.Path), x, y, w, h, r), core.NonZero)
		}
		return
	}
	ix, iy := x+bl, y+bt
	iw, ih := w-bl-br, h-bt-bb
	inner := CornerRadii{
		TopLeft:     max(0, r.TopLeft-max(bl, bt)),
		TopRight:    max(0, r.TopRight-max(br, bt)),
		BottomRight: max(0, r.BottomRight-max(br, bb)),
		BottomLeft:  max(0, r.BottomLeft-max(bl, bb)),
	}
	// The border is the ring between the outer and inner shapes, filled by the even-odd rule, so a translucent fill never shows the border color through it.
	ring := boxPath(new(core.Path), x, y, w, h, r)
	if iw > 0 && ih > 0 {
		boxPath(ring, ix, iy, iw, ih, inner)
	}
	d.SetFillColor(b.BorderColor).FillPath(ring, core.EvenOdd)
	if iw > 0 && ih > 0 && visibleColor(b.Fill) {
		d.SetFillColor(b.Fill).FillPath(boxPath(new(core.Path), ix, iy, iw, ih, inner), core.NonZero)
	}
}

// boxPath adds to p a closed rectangle with per-corner radii, drawn with lines and arcs, and returns p. Radii scale down together when two of them overrun a side, as CSS's do.
func boxPath(p *core.Path, x, y, w, h float32, r CornerRadii) *core.Path {
	if !(w > 0) || !(h > 0) {
		return p
	}
	r = CornerRadii{TopLeft: max(0, r.TopLeft), TopRight: max(0, r.TopRight), BottomRight: max(0, r.BottomRight), BottomLeft: max(0, r.BottomLeft)}
	scale := float32(1)
	for _, s := range [...]struct{ side, a, b float32 }{
		{w, r.TopLeft, r.TopRight}, {h, r.TopRight, r.BottomRight}, {w, r.BottomRight, r.BottomLeft}, {h, r.BottomLeft, r.TopLeft},
	} {
		if sum := s.a + s.b; sum > s.side {
			scale = min(scale, s.side/sum)
		}
	}
	r.TopLeft = float32(r.TopLeft * scale)
	r.TopRight = float32(r.TopRight * scale)
	r.BottomRight = float32(r.BottomRight * scale)
	r.BottomLeft = float32(r.BottomLeft * scale)
	const quarter = math.Pi / 2
	p.MoveTo(x+r.TopLeft, y)
	p.LineTo(x+w-r.TopRight, y)
	if r.TopRight > 0 {
		p.Arc(x+w-r.TopRight, y+r.TopRight, r.TopRight, -quarter, 0, false)
	}
	p.LineTo(x+w, y+h-r.BottomRight)
	if r.BottomRight > 0 {
		p.Arc(x+w-r.BottomRight, y+h-r.BottomRight, r.BottomRight, 0, quarter, false)
	}
	p.LineTo(x+r.BottomLeft, y+h)
	if r.BottomLeft > 0 {
		p.Arc(x+r.BottomLeft, y+h-r.BottomLeft, r.BottomLeft, quarter, 2*quarter, false)
	}
	p.LineTo(x, y+r.TopLeft)
	if r.TopLeft > 0 {
		p.Arc(x+r.TopLeft, y+r.TopLeft, r.TopLeft, 2*quarter, 3*quarter, false)
	}
	return p.ClosePath()
}

// StateStyle is a widget style's look in one state. A zero field is unset and resolves from another state or the style's base.
type StateStyle struct {
	// Box draws the widget's frame in place of the theme's flat colors.
	Box *StyleBox
	// TextColor colors the widget's text.
	TextColor core.Color
	// Offset moves the widget's text, such as one point down while a button is pressed.
	Offset core.Point
}

// PartStyle is the box of one part of a widget, such as a slider's thumb, in each state. A nil box is unset and resolves as a StateStyle's Box does; a part with no box in any state keeps the theme's colors.
type PartStyle struct {
	Normal   *StyleBox
	Hover    *StyleBox
	Pressed  *StyleBox
	Disabled *StyleBox
}

// WidgetStyle is the look of a widget type, or of a named variation of one, in each state.
//
// A property resolves state by state: a pressed widget looks for it in Pressed, then Hover, then Normal; a hovered one in Hover, then Normal; a disabled one in Disabled, then Normal. Within each state the variation is searched before its Base, so a variation that sets only Normal still takes its base type's Hover and Pressed. Focus takes only a Box, drawn over the focused widget in place of the focus ring.
type WidgetStyle struct {
	// Base names the style type (such as StyleTypeButton) or the variation this one extends; a widget type's own style leaves it empty.
	Base string
	// Normal, Hover, Pressed, Disabled and Focus are the looks of each state.
	Normal   StateStyle
	Hover    StateStyle
	Pressed  StateStyle
	Disabled StateStyle
	Focus    StateStyle
	// Font overrides the theme's Font field by field, the variation's over its base's; a widget's own Font overrides the result.
	Font core.Font
	// Parts styles the parts the widget draws besides its frame, keyed by the part names StyleParts lists for its type; a part resolves state by state and variation before base, like Box.
	Parts map[string]PartStyle
}

// resolvedStyle is a widget's look in one state after variation, base and state fallback.
type resolvedStyle struct {
	box       *StyleBox
	textColor core.Color
	offset    core.Point
	focusBox  *StyleBox
}

// maxStyleDepth bounds a variation's chain of bases, which also ends a cycle a theme built in Go may contain.
const maxStyleDepth = 8

// styleChain returns the styles a widget of typeName with variation searches, most derived first: the variation and its bases, then the widget type's own style when no base named it. An unknown variation leaves the type's style alone.
func (t *Theme) styleChain(typeName, variation string, buf *[maxStyleDepth + 1]WidgetStyle) []WidgetStyle {
	chain := buf[:0]
	if t == nil || len(t.Styles) == 0 {
		return chain
	}
	var names [maxStyleDepth]string
	reachedType := false
	name := variation
	if name == "" {
		name = typeName
	}
walk:
	for depth := 0; name != "" && depth < maxStyleDepth; depth++ {
		for _, n := range names[:depth] {
			if n == name {
				break walk
			}
		}
		names[depth] = name
		st, ok := t.Styles[name]
		if !ok {
			break
		}
		reachedType = reachedType || name == typeName
		chain = append(chain, st)
		name = st.Base
	}
	if !reachedType {
		if st, ok := t.Styles[typeName]; ok {
			chain = append(chain, st)
		}
	}
	return chain
}

// styleState indexes the states a WidgetStyle or PartStyle holds.
type styleState uint8

const (
	styleNormal styleState = iota
	styleHover
	stylePressed
	styleDisabled
)

// styleStates returns, in buf, the states a widget in state searches, most specific first.
func styleStates(state WidgetState, buf *[3]styleState) []styleState {
	states := buf[:0]
	switch {
	case state.Disabled:
		return append(states, styleDisabled, styleNormal)
	case state.Pressed:
		return append(states, stylePressed, styleHover, styleNormal)
	case state.Hovered:
		return append(states, styleHover, styleNormal)
	}
	return append(states, styleNormal)
}

// widgetStyle resolves the look of a widget of typeName with variation in state.
func (t *Theme) widgetStyle(typeName, variation string, state WidgetState) resolvedStyle {
	var buf [maxStyleDepth + 1]WidgetStyle
	chain := t.styleChain(typeName, variation, &buf)
	var out resolvedStyle
	if len(chain) == 0 {
		return out
	}
	var order [3]styleState
	states := styleStates(state, &order)
	var haveBox, haveText, haveOffset bool
	for _, k := range states {
		for i := range chain {
			st := &chain[i].Normal
			switch k {
			case styleHover:
				st = &chain[i].Hover
			case stylePressed:
				st = &chain[i].Pressed
			case styleDisabled:
				st = &chain[i].Disabled
			}
			if !haveBox && st.Box != nil {
				out.box, haveBox = st.Box, true
			}
			if !haveText && st.TextColor != 0 {
				out.textColor, haveText = st.TextColor, true
			}
			if !haveOffset && st.Offset != (core.Point{}) {
				out.offset, haveOffset = st.Offset, true
			}
		}
	}
	if state.Focused && !state.Disabled {
		for i := range chain {
			if chain[i].Focus.Box != nil {
				out.focusBox = chain[i].Focus.Box
				break
			}
		}
	}
	return out
}

// partBox resolves the box of part of a widget of typeName with variation in state, or nil when no style sets one.
func (t *Theme) partBox(typeName, variation, part string, state WidgetState) *StyleBox {
	var buf [maxStyleDepth + 1]WidgetStyle
	chain := t.styleChain(typeName, variation, &buf)
	var order [3]styleState
	for _, k := range styleStates(state, &order) {
		for i := range chain {
			p, ok := chain[i].Parts[part]
			if !ok {
				continue
			}
			box := p.Normal
			switch k {
			case styleHover:
				box = p.Hover
			case stylePressed:
				box = p.Pressed
			case styleDisabled:
				box = p.Disabled
			}
			if box != nil {
				return box
			}
		}
	}
	return nil
}

// drawPart draws box into the rectangle at x, y of size w by h for a widget in state under theme, as a widget's own box draws so shader and backdrop boxes work, and reports whether it drew, so the caller draws the part's colors otherwise.
func drawPart(d *core.Drawing, box *StyleBox, x, y, w, h float32, state WidgetState, theme *Theme) bool {
	if box == nil {
		return false
	}
	box.drawWithState(d, core.Bounds{Origin: core.Point{X: core.Points(x), Y: core.Points(y)}, Size: core.Size{Width: core.Points(w), Height: core.Points(h)}}, state, theme)
	return true
}

// styleFont returns the theme's Font with the fonts of a widget of typeName with variation applied, base first.
func (t *Theme) styleFont(typeName, variation string) core.Font {
	if t == nil {
		return core.Font{}
	}
	var buf [maxStyleDepth + 1]WidgetStyle
	chain := t.styleChain(typeName, variation, &buf)
	f := t.Font
	for i := len(chain) - 1; i >= 0; i-- {
		f = mergeFont(chain[i].Font, f)
	}
	return f
}

// mergeFont returns base with every field override sets replaced.
func mergeFont(override, base core.Font) core.Font {
	f := base
	if override.Family != "" {
		f.Family = override.Family
	}
	if override.Language != "" {
		f.Language = override.Language
	}
	if override.Size > 0 {
		f.Size = override.Size
	}
	if override.Weight != 0 {
		f.Weight = override.Weight
	}
	if override.Italic {
		f.Italic = true
	}
	if override.Variant != 0 {
		f.Variant = override.Variant
	}
	return f
}

// drawStyledFrame draws box, or the theme's frame drawers when box is nil, into rect and reports whether either drew.
func drawStyledFrame(d *core.Drawing, rect core.Bounds, state WidgetState, theme *Theme, box *StyleBox, themeFrame, fallbackFrame FrameDrawer) bool {
	if box != nil {
		box.drawWithState(d, rect, state, theme)
		return true
	}
	return drawCustomFrame(d, rect, state, nil, nil, nil, themeFrame, fallbackFrame)
}

// scopeTheme returns the theme a subtree draws with when its root sets own: own with DefaultTheme's values in its zero fields, keeping parent's text scale, its focus ring when own has none, its text measurer when own has neither measurer nor drawer, and the frame's measuring state.
func scopeTheme(own, parent *Theme) *Theme {
	if own == nil || parent == nil {
		return parent
	}
	th := resolveTheme(own)
	th.source = nil
	th.TextScale = parent.TextScale
	if parent.DisableShaders {
		th.DisableShaders = true
	}
	if th.FocusRing == nil {
		th.FocusRing = parent.FocusRing
	}
	if th.TextMeasurer == nil && th.TextDrawer == nil {
		th.TextMeasurer = parent.TextMeasurer
	}
	th.drawing = parent.drawing
	th.drawingSig = parent.drawingSig
	th.hasDrawingSig = parent.hasDrawingSig
	th.measureCache = parent.measureCache
	th.nativeBackdrop = parent.nativeBackdrop
	th.backdropFallback = parent.backdropFallback
	th.backdropRoot = parent.backdropRoot
	th.backdropMat = parent.backdropMat
	th.hasBackdropMat = parent.hasBackdropMat
	return &th
}

// variationProblem returns why variation cannot style a widget of typeName in t, or "" when it can. A variation whose bases end without naming a widget type, as one built in Go may, styles any type.
func (t *Theme) variationProblem(typeName, variation string) string {
	types := StyleTypes()
	if slices.Contains(types, variation) {
		return fmt.Sprintf("variation %q is a widget type; leave variation unset to draw with the %s style", variation, variation)
	}
	name := variation
	for depth := 0; depth < maxStyleDepth; depth++ {
		st, ok := t.Styles[name]
		if !ok {
			if depth == 0 {
				return fmt.Sprintf("the theme defines no variation %q", variation)
			}
			return ""
		}
		if slices.Contains(types, st.Base) {
			if st.Base != typeName {
				return fmt.Sprintf("variation %q extends %s, not %s", variation, st.Base, typeName)
			}
			return ""
		}
		if st.Base == "" {
			return ""
		}
		name = st.Base
	}
	return ""
}
