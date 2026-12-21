package gamewidget

import (
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// RichLabel displays rich markup with [link=id]...[/link] spans, inline icons,
// per-glyph effects, lists, tables, and optional read-only text selection.
//
// It takes focus when it has at least one link or when Selectable is true.
// Pointer clicks hit-test individual link spans, Tab/Shift+Tab and directional
// navigation step across multiple links via FocusedLink, and Root.Activate
// invokes OnLink with Links[FocusedLink].ID.
type RichLabel struct {
	Markup string
	// ParseOptions supplies custom BBCode effect tags passed to text.ParseRichWith.
	ParseOptions text.ParseRichOptions
	// Variation names a Theme.Styles entry that styles this rich label in place of the theme's label style.
	Variation string
	// OnLink is invoked with a link's ID when that link span is clicked or activated.
	OnLink func(string)
	// OnLinkHover is invoked when the hovered link changes (or with "" when leaving a link).
	OnLinkHover func(string)
	// Links holds the parsed [link=id]...[/link] spans in source order.
	Links []text.RichLink
	// FocusedLink is the zero-based index into Links activated by Root.Activate and keyboard cycling.
	FocusedLink int
	// Selectable enables read-only grapheme drag-selection and Ctrl/Cmd+C clipboard copy.
	Selectable bool
	// Icons resolves [icon=name] tags in Markup.
	Icons text.IconResolver
	// Elapsed is the animation clock in seconds for per-glyph effects ([wave], [shake], [rainbow], [pulse], custom).
	Elapsed float32
	// Align sets the default horizontal alignment for paragraphs without explicit [left]/[center]/[right] tags.
	Align text.Align
	// Wrap controls line wrapping when constrained to a width (WrapDefault uses WrapWordSmart when width > 0).
	Wrap text.Wrap
	// Overrun controls clipping or ellipsizing when text exceeds width or MaxLines.
	Overrun text.Overrun
	// MaxLines caps the number of laid-out lines when > 0.
	MaxLines int
	// MaxHeight optionally caps the text fit box height in points when > 0; when 0 and FitToBox is true, the label's inner height is used.
	MaxHeight float32
	// FitToBox deterministically scales overflowing rich text down within [MinScale, 1] to fit the label's inner box, falling back to Overrun at MinScale.
	FitToBox bool
	// MinScale sets the lower scale factor bound for FitToBox (<= 0 defaults to 0.1).
	MinScale float32
	// Effects configures default outline, drop shadow, underline, and strikethrough effects.
	Effects text.TextEffects
	// Direction overrides paragraph bidirectional ordering (DirectionAuto detects per paragraph).
	Direction text.RichDirection
	// LineSpacing adds extra vertical spacing between lines in points.
	LineSpacing float32
	// Color is the default foreground color; 0 inherits from the theme label style.
	Color core.Color
	// LinkColor optionally tints link underlines; 0 draws no resting underline.
	LinkColor core.Color
	// HoverLinkColor optionally sets the hover highlight and underline color for hovered links; 0 uses Theme.AccentHover.
	HoverLinkColor core.Color
	// Font configures platform text rendering when BitmapFont and SDFFont are nil.
	Font core.Font
	// BitmapFont optionally renders rich text with a bitmap font instead of platform text.
	BitmapFont *text.Font
	// SDFFont optionally renders rich text with a signed-distance-field font when BitmapFont is nil.
	SDFFont *text.SDFFont
	// Padding insets text content inside the widget bounds.
	Padding       core.Edges
	Width, Height float32
	MinWidth      float32
	MinHeight     float32
	Flex          float32
	Hidden        bool
	FocusOrder    int
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds          core.Bounds
	parsed          text.RichText
	parsedMarkup    string
	parsedHasCustom bool
	parsedOnce      bool
	lastLayout      text.RichLayout
	lastOrigin      core.Point
	lastLayoutValid bool
	hoveredLinkOne  int
	pressedLinkOne  int
	selAnchor       int
	selHead         int
	hasSel          bool
	selecting       bool
}

// Parse updates parsed tokens and link spans from Markup using ParseOptions.
func (r *RichLabel) Parse() {
	if r == nil {
		return
	}
	r.parsed = text.ParseRichWith(r.Markup, r.ParseOptions)
	r.parsedMarkup = r.Markup
	r.parsedHasCustom = len(r.ParseOptions.CustomEffects) > 0
	r.parsedOnce = true
	r.Links = r.parsed.Links
	r.lastLayoutValid = false
	if len(r.Links) == 0 {
		r.FocusedLink = 0
		r.setHoveredLink(-1)
		r.pressedLinkOne = 0
	} else {
		if r.FocusedLink < 0 || r.FocusedLink >= len(r.Links) {
			r.FocusedLink = 0
		}
		if r.hoveredLinkOne > len(r.Links) {
			r.setHoveredLink(-1)
		}
		if r.pressedLinkOne > len(r.Links) {
			r.pressedLinkOne = 0
		}
	}
	if r.hasSel {
		n := utf8.RuneCountInString(r.parsed.PlainText())
		r.selAnchor = clampInt(r.selAnchor, 0, n)
		r.selHead = clampInt(r.selHead, 0, n)
		if r.selAnchor == r.selHead {
			r.hasSel = false
		}
	}
}

func (r *RichLabel) ensureParsed() text.RichText {
	if r == nil {
		return text.RichText{}
	}
	hasCustom := len(r.ParseOptions.CustomEffects) > 0
	if !r.parsedOnce || r.parsedMarkup != r.Markup || hasCustom != r.parsedHasCustom {
		r.Parse()
	}
	return r.parsed
}

func (r *RichLabel) focusedLinkIndex() int {
	if r == nil || len(r.Links) == 0 {
		return -1
	}
	return clampInt(r.FocusedLink, 0, len(r.Links)-1)
}

// Activate invokes OnLink for link index.
func (r *RichLabel) Activate(index int) {
	if r == nil {
		return
	}
	r.ensureParsed()
	if index < 0 || index >= len(r.Links) || r.OnLink == nil {
		return
	}
	r.OnLink(r.Links[index].ID)
}

// HoveredLink returns the zero-based index of the currently hovered link, or -1 if none.
func (r *RichLabel) HoveredLink() int {
	if r == nil {
		return -1
	}
	return r.hoveredLinkOne - 1
}

func (r *RichLabel) setHoveredLink(index int) {
	if r == nil {
		return
	}
	if index < 0 || index >= len(r.Links) {
		index = -1
	}
	nextOne := index + 1
	if nextOne == r.hoveredLinkOne {
		return
	}
	r.hoveredLinkOne = nextOne
	if r.OnLinkHover != nil {
		if index >= 0 {
			r.OnLinkHover(r.Links[index].ID)
		} else {
			r.OnLinkHover("")
		}
	}
}

func (r *RichLabel) ensureLayoutForHitTest() bool {
	if r == nil {
		return false
	}
	r.ensureParsed()
	if r.lastLayoutValid {
		return true
	}
	if r.bounds.Size.Width <= 0 && r.bounds.Size.Height <= 0 {
		return false
	}
	th := DefaultTheme()
	r.layout(r.bounds, &th)
	return r.lastLayoutValid
}

// LinkAt returns the zero-based index into Links of the link containing p (in
// the same coordinate space as Bounds), or -1 if p does not hit any link.
func (r *RichLabel) LinkAt(p core.Point) int {
	if !r.ensureLayoutForHitTest() {
		return -1
	}
	local := core.Point{X: p.X - r.lastOrigin.X, Y: p.Y - r.lastOrigin.Y}
	idx, ok := r.lastLayout.LinkAt(local)
	if !ok {
		return -1
	}
	return idx
}

func (r *RichLabel) caretAt(p core.Point) int {
	if !r.ensureLayoutForHitTest() {
		return 0
	}
	local := core.Point{X: p.X - r.lastOrigin.X, Y: p.Y - r.lastOrigin.Y}
	return r.lastLayout.CaretAt(local)
}

func (r *RichLabel) beginSelectionDrag(p core.Point) {
	if r == nil || !r.Selectable {
		return
	}
	pos := r.caretAt(p)
	r.selAnchor = pos
	r.selHead = pos
	r.hasSel = false
	r.selecting = true
}

func (r *RichLabel) updateSelectionDrag(p core.Point) {
	if r == nil || !r.selecting {
		return
	}
	r.selHead = r.caretAt(p)
	r.hasSel = r.selAnchor != r.selHead
	if r.hasSel {
		r.pressedLinkOne = 0
	}
}

func (r *RichLabel) endSelectionDrag(p core.Point) (dragged bool) {
	if r == nil || !r.selecting {
		return false
	}
	r.selHead = r.caretAt(p)
	r.selecting = false
	r.hasSel = r.selAnchor != r.selHead
	return r.hasSel
}

// Selection returns the ordered selected rune range [start, end) into PlainText,
// or (0, 0) when nothing is selected.
func (r *RichLabel) Selection() (start, end int) {
	if r == nil || !r.hasSel {
		return 0, 0
	}
	n := utf8.RuneCountInString(r.ensureParsed().PlainText())
	a := clampInt(r.selAnchor, 0, n)
	b := clampInt(r.selHead, 0, n)
	if a > b {
		a, b = b, a
	}
	if a == b {
		return 0, 0
	}
	return a, b
}

// SelectedText returns the currently selected plain text substring, or "" when
// nothing is selected.
func (r *RichLabel) SelectedText() string {
	lo, hi := r.Selection()
	if lo == hi {
		return ""
	}
	runes := []rune(r.ensureParsed().PlainText())
	if hi > len(runes) {
		hi = len(runes)
	}
	if lo >= hi {
		return ""
	}
	return string(runes[lo:hi])
}

// SetSelection sets the selected plain-text rune range [start, end).
func (r *RichLabel) SetSelection(start, end int) {
	if r == nil {
		return
	}
	n := utf8.RuneCountInString(r.ensureParsed().PlainText())
	r.selAnchor = clampInt(start, 0, n)
	r.selHead = clampInt(end, 0, n)
	r.hasSel = r.selAnchor != r.selHead
}

// SelectAll selects all plain text in the label.
func (r *RichLabel) SelectAll() {
	if r == nil {
		return
	}
	n := utf8.RuneCountInString(r.ensureParsed().PlainText())
	r.selAnchor = 0
	r.selHead = n
	r.hasSel = n > 0
}

// ClearSelection clears the active text selection.
func (r *RichLabel) ClearSelection() {
	if r == nil {
		return
	}
	r.selAnchor = 0
	r.selHead = 0
	r.hasSel = false
	r.selecting = false
}

// Copy writes SelectedText to the system clipboard when Selectable is true and
// a non-empty selection is active.
func (r *RichLabel) Copy(cx *core.Scope) bool {
	if r == nil || !r.Selectable || cx == nil {
		return false
	}
	sel := r.SelectedText()
	if sel == "" {
		return false
	}
	cx.SetClipboard(sel)
	return true
}

// Bounds returns the label's laid-out bounds.
func (r *RichLabel) Bounds() core.Bounds { return r.bounds }

func (r *RichLabel) spec() layoutSpec {
	return layoutSpec{
		Width:     r.Width,
		Height:    r.Height,
		MinWidth:  r.MinWidth,
		MinHeight: r.MinHeight,
		Flex:      r.Flex,
		Hidden:    r.Hidden,
	}
}

func (r *RichLabel) resolveColor(theme *Theme, wStyle resolvedStyle) core.Color {
	color := r.Color
	if color == 0 {
		color = wStyle.textColor
	}
	if color == 0 && theme != nil {
		color = theme.Text
	}
	return color
}

func (r *RichLabel) buildRichOptions(maxW, maxH float32, theme *Theme, font core.Font, color core.Color) (text.RichOptions, text.PlatformStyle) {
	effWrap := r.Wrap
	if effWrap == text.WrapDefault {
		if maxW > 0 {
			effWrap = text.WrapWordSmart
		} else {
			effWrap = text.WrapNone
		}
	}
	var themeFX text.TextEffects
	if theme != nil {
		themeFX = theme.TextEffects
	}
	effFX := resolveTextEffects(r.Effects, themeFX)
	effMaxH := r.MaxHeight
	if r.FitToBox && maxH > 0 {
		if effMaxH <= 0 || maxH < effMaxH {
			effMaxH = maxH
		}
	}
	richOpts := text.RichOptions{
		Options: text.Options{
			MaxWidth:    maxW,
			MaxHeight:   effMaxH,
			FitToBox:    r.FitToBox,
			MinScale:    r.MinScale,
			Wrap:        effWrap,
			Overrun:     r.Overrun,
			MaxLines:    r.MaxLines,
			Align:       r.Align,
			Direction:   r.Direction,
			LineSpacing: r.LineSpacing,
			Effects:     effFX,
		},
		Color:     color,
		Icons:     r.Icons,
		Elapsed:   r.Elapsed,
		Direction: r.Direction,
	}
	pStyle := text.PlatformStyle{
		Effects:     effFX,
		Font:        font,
		Color:       color,
		MaxWidth:    maxW,
		MaxHeight:   effMaxH,
		FitToBox:    r.FitToBox,
		MinScale:    r.MinScale,
		Wrap:        effWrap,
		Overrun:     r.Overrun,
		MaxLines:    r.MaxLines,
		Direction:   r.Direction,
		Align:       r.Align,
		LineSpacing: r.LineSpacing,
		Baseline:    core.BaselineTop,
	}
	return richOpts, pStyle
}

func (r *RichLabel) computeLayout(d *core.Drawing, maxW, maxH float32, theme *Theme, color core.Color) (text.RichLayout, text.RichOptions) {
	rt := r.ensureParsed()
	th := resolveTheme(theme)
	font := resolveFont(r.Font, th.styleFont(StyleTypeLabel, r.Variation), th.TextScale)
	richOpts, pStyle := r.buildRichOptions(maxW, maxH, &th, font, color)
	if len(rt.Tokens) == 0 {
		return text.RichLayout{}, richOpts
	}
	if r.BitmapFont != nil {
		scale := th.TextScale
		if scale <= 0 {
			scale = 1
		}
		if r.Font.Size > 0 && r.BitmapFont.Size > 0 {
			scale = float32(font.Size) / r.BitmapFont.Size
		}
		richOpts.Scale = scale
		if r.MinScale > 0 {
			richOpts.MinScale = scale * r.MinScale
		}
		return text.LayoutRich(r.BitmapFont, rt, richOpts), richOpts
	}
	if r.SDFFont != nil {
		scale := float32(1)
		if r.SDFFont.Size > 0 && font.Size > 0 {
			scale = float32(font.Size) / r.SDFFont.Size
		}
		richOpts.Scale = scale
		if r.MinScale > 0 {
			richOpts.MinScale = scale * r.MinScale
		}
		return text.LayoutRichSDF(r.SDFFont, rt, richOpts), richOpts
	}
	if d == nil {
		if theme != nil && theme.drawing != nil {
			d = theme.drawing
		} else {
			d = &core.Drawing{}
		}
	}
	return text.LayoutRichPlatform(d, rt, pStyle, richOpts), richOpts
}

func (r *RichLabel) measureAtWidth(outerW float32, theme *Theme) (float32, float32) {
	th := resolveTheme(theme)
	padX := nonNegFinite32(float32(r.Padding.Left)) + nonNegFinite32(float32(r.Padding.Right))
	padY := nonNegFinite32(float32(r.Padding.Top)) + nonNegFinite32(float32(r.Padding.Bottom))
	innerW := max(0, nonNegFinite32(outerW)-padX)
	innerH := float32(0)
	if r.Height > 0 {
		innerH = max(0, nonNegFinite32(r.Height)-padY)
	}
	layout, _ := r.computeLayout(nil, innerW, innerH, &th, r.Color)
	w, h := float32(layout.Size.Width), float32(layout.Size.Height)
	if h <= 0 {
		font := resolveFont(r.Font, th.styleFont(StyleTypeLabel, r.Variation), th.TextScale)
		switch {
		case r.BitmapFont != nil:
			scale := th.TextScale
			if scale <= 0 {
				scale = 1
			}
			if r.Font.Size > 0 && r.BitmapFont.Size > 0 {
				scale = float32(font.Size) / r.BitmapFont.Size
			}
			h = r.BitmapFont.LineHeight * scale
		case r.SDFFont != nil:
			scale := float32(1)
			if r.SDFFont.Size > 0 && font.Size > 0 {
				scale = float32(font.Size) / r.SDFFont.Size
			}
			h = r.SDFFont.LineHeight * scale
		default:
			_, h = measureText("", font, &th)
		}
	}
	return w + padX, h + padY
}

func (r *RichLabel) measure(theme *Theme) core.Size {
	return r.measureForWidth(r.Width, theme)
}

func (r *RichLabel) measureForWidth(maxW float32, theme *Theme) core.Size {
	availOuterW := r.Width
	if availOuterW <= 0 {
		availOuterW = maxW
	}
	w, h := r.measureAtWidth(availOuterW, theme)
	return applySizeConstraints(w, h, r.spec())
}

func (r *RichLabel) heightForWidth(width float32, theme *Theme) float32 {
	if isPositiveFinite32(r.Height) {
		return float32(applySizeConstraints(width, r.Height, r.spec()).Height)
	}
	w := nonNegFinite32(width)
	_, h := r.measureAtWidth(w, theme)
	return float32(applySizeConstraints(w, h, r.spec()).Height)
}

func (r *RichLabel) layout(bounds core.Bounds, theme *Theme) {
	r.bounds = bounds
	th := resolveTheme(theme)
	wStyle := th.widgetStyle(StyleTypeLabel, r.Variation, WidgetState{})
	color := r.resolveColor(&th, wStyle)
	padX := nonNegFinite32(float32(r.Padding.Left)) + nonNegFinite32(float32(r.Padding.Right))
	padY := nonNegFinite32(float32(r.Padding.Top)) + nonNegFinite32(float32(r.Padding.Bottom))
	innerW := max(0, float32(bounds.Size.Width)-padX)
	innerH := max(0, float32(bounds.Size.Height)-padY)
	layout, _ := r.computeLayout(nil, innerW, innerH, &th, color)
	r.lastLayout = layout
	r.lastOrigin = core.Point{
		X: bounds.Origin.X + r.Padding.Left + wStyle.offset.X,
		Y: bounds.Origin.Y + r.Padding.Top + wStyle.offset.Y,
	}
	r.lastLayoutValid = true
}

func (r *RichLabel) setBounds(bounds core.Bounds) {
	r.bounds = bounds
	r.lastLayoutValid = false
}

func (r *RichLabel) childWidgets() []Widget { return nil }

func (r *RichLabel) focusable() bool {
	if r == nil || r.Hidden {
		return false
	}
	r.ensureParsed()
	return len(r.Links) > 0 || r.Selectable
}

func (r *RichLabel) focusOrder() int                { return r.FocusOrder }
func (r *RichLabel) hitTestPoint(p core.Point) bool { return r.bounds.Contains(p) }

func (r *RichLabel) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	if r.Hidden || d == nil || r.bounds.Size.Width <= 0 || r.bounds.Size.Height <= 0 {
		return
	}
	th := resolveTheme(theme)
	wStyle := th.widgetStyle(StyleTypeLabel, r.Variation, state)
	if wStyle.box != nil {
		wStyle.box.drawWithState(d, r.bounds, state, &th)
	}
	color := r.resolveColor(&th, wStyle)
	padX := nonNegFinite32(float32(r.Padding.Left)) + nonNegFinite32(float32(r.Padding.Right))
	padY := nonNegFinite32(float32(r.Padding.Top)) + nonNegFinite32(float32(r.Padding.Bottom))
	innerW := max(0, float32(r.bounds.Size.Width)-padX)
	innerH := max(0, float32(r.bounds.Size.Height)-padY)
	origin := core.Point{
		X: r.bounds.Origin.X + r.Padding.Left + wStyle.offset.X,
		Y: r.bounds.Origin.Y + r.Padding.Top + wStyle.offset.Y,
	}
	layout, drawOpts := r.computeLayout(d, innerW, innerH, &th, color)
	r.lastLayout = layout
	r.lastOrigin = origin
	r.lastLayoutValid = true

	ox, oy := float32(origin.X), float32(origin.Y)

	// Draw selection highlight behind text.
	if r.Selectable && r.hasSel {
		if lo, hi := r.Selection(); lo < hi {
			selCol := (th.Accent & 0xffffff00) | 0x55
			d.Save().SetFillColor(selCol)
			for _, sb := range layout.SelectionBounds(lo, hi) {
				d.FillRect(ox+float32(sb.Origin.X), oy+float32(sb.Origin.Y), float32(sb.Size.Width), float32(sb.Size.Height))
			}
			d.Restore()
		}
	}

	// Draw hover highlight behind hovered link span.
	hoveredIdx := r.HoveredLink()
	hoverCol := r.HoverLinkColor
	if hoverCol == 0 {
		hoverCol = th.AccentHover
	}
	if hoveredIdx >= 0 && hoverCol != 0 && hoverCol != core.Transparent && hoverCol&0xff != 0 {
		hoverBg := (hoverCol & 0xffffff00) | 0x33
		d.Save().SetFillColor(hoverBg)
		for _, lb := range layout.LinkBounds(hoveredIdx) {
			d.FillRect(ox+float32(lb.Origin.X), oy+float32(lb.Origin.Y), float32(lb.Size.Width), float32(lb.Size.Height))
		}
		d.Restore()
	}

	if r.Markup != "" {
		text.DrawRichLayout(d, layout, origin, drawOpts)
	}

	// Draw link underlines for hovered, focused, or explicitly tinted links.
	focusedIdx := -1
	if state.Focused && len(r.Links) > 0 {
		focusedIdx = r.focusedLinkIndex()
	}
	for i := range r.Links {
		var lineCol core.Color
		thickness := float32(1)
		switch {
		case i == hoveredIdx:
			lineCol = hoverCol
			thickness = 1.5
		case i == focusedIdx:
			lineCol = th.Accent
			thickness = 1.5
		case r.LinkColor != 0:
			lineCol = r.LinkColor
		}
		if lineCol == 0 || lineCol == core.Transparent || lineCol&0xff == 0 {
			continue
		}
		d.Save().SetFillColor(lineCol)
		for _, lb := range layout.LinkBounds(i) {
			lx := ox + float32(lb.Origin.X)
			ly := oy + float32(lb.Origin.Y) + float32(lb.Size.Height) - thickness
			d.FillRect(lx, ly, float32(lb.Size.Width), thickness)
		}
		d.Restore()
	}

	if state.Focused {
		if wStyle.focusBox != nil {
			wStyle.focusBox.drawWithState(d, r.bounds, state, &th)
		} else {
			drawFocusRing(d, r.bounds, th.CornerRadius, &th)
		}
	}
}
