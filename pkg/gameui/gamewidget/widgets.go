package gamewidget

import (
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// ToggleStyle picks the visual presentation of a Toggle widget.
type ToggleStyle uint8

const (
	// ToggleCheckbox draws a square checkbox with a checkmark when checked.
	ToggleCheckbox ToggleStyle = iota
	// ToggleSwitch draws a sliding pill switch.
	ToggleSwitch
)

// String returns the screen-file name of s ("checkbox" or "switch").
func (s ToggleStyle) String() string {
	if s == ToggleSwitch {
		return "switch"
	}
	return "checkbox"
}

// ParseToggleStyle maps a screen-file toggle style ("checkbox" or "switch") to its ToggleStyle, reporting whether s was recognized.
func ParseToggleStyle(s string) (ToggleStyle, bool) {
	switch s {
	case "checkbox":
		return ToggleCheckbox, true
	case "switch":
		return ToggleSwitch, true
	default:
		return 0, false
	}
}

// Panel frames a single optional Child with padding, background fill, and border.
type Panel struct {
	Child     Widget
	Padding   core.Edges
	Align     Align
	Width     float32
	Height    float32
	MinWidth  float32
	MinHeight float32
	Flex      float32
	Hidden    bool
	// ClipContents clips child drawing and pointer hit-testing to the panel's bounds and CornerRadius.
	ClipContents bool
	Background   core.Color
	Border       core.Color
	CornerRadius float32 // 0 uses Theme.CornerRadius; < 0 uses square corners.
	// Variation names a Theme.Styles entry that styles this panel in place of the theme's panel style.
	Variation string
	// Theme, when set, styles the panel and its subtree in place of the theme it inherits; zero fields take DefaultTheme's values, and the text scale stays the inherited one.
	Theme          *Theme
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Material optionally shades this panel via Drawing.DrawShader (procedural fill/border) or Drawing.SetShader (over NineSlice).
	Material *UIMaterial
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this panel.
	Backdrop      *BackdropEffect
	Transform     Transform
	OnContextMenu func(core.Point)
	// PointerFilter controls whether a hit claims the pointer. Zero uses the panel default (PointerStop when an explicit background or frame is set; PointerIgnore otherwise).
	PointerFilter PointerFilter
	// Tooltip supplies delayed hover, touch long-press, or focus help for this panel.
	Tooltip *Tooltip
	// TooltipText supplies plain delayed tooltip text when Tooltip is nil.
	TooltipText string
	// Drag and Drop opt this panel into drag and drop.
	Drag *DragSource
	Drop *DropTarget

	bounds            core.Bounds
	themeCornerRadius float32
}

func (p *Panel) childClipBounds() (core.Bounds, float32, bool) {
	if !p.ClipContents {
		return core.Bounds{}, 0, false
	}
	if p.bounds.Size.Width <= 0 || p.bounds.Size.Height <= 0 {
		return core.Bounds{}, 0, true
	}
	return p.bounds, resolveRadius(p.CornerRadius, p.themeCornerRadius), true
}

// Bounds returns the panel's laid-out rectangle.
func (p *Panel) Bounds() core.Bounds               { return p.bounds }
func (p *Panel) widgetTransform() *Transform       { return &p.Transform }
func (p *Panel) widgetMaterial() *UIMaterial       { return p.Material }
func (p *Panel) widgetBackdrop() *BackdropEffect   { return p.Backdrop }
func (p *Panel) contextMenuFunc() func(core.Point) { return p.OnContextMenu }

// ChildWidgets returns the panel's child if non-nil.
func (p *Panel) ChildWidgets() []Widget {
	if p.Child == nil {
		return nil
	}
	return []Widget{p.Child}
}

func (p *Panel) spec() layoutSpec {
	return layoutSpec{
		Width:     p.Width,
		Height:    p.Height,
		MinWidth:  p.MinWidth,
		MinHeight: p.MinHeight,
		Flex:      p.Flex,
		Hidden:    p.Hidden,
	}
}
func (p *Panel) focusable() bool        { return false }
func (p *Panel) childWidgets() []Widget { return p.ChildWidgets() }
func (p *Panel) setBounds(b core.Bounds) {
	p.bounds = b
}

// VBox arranges Children vertically from top to bottom with Spacing and Padding.
type VBox struct {
	Children []Widget
	Spacing  float32
	Padding  core.Edges
	Align    Align
	Justify  Justify
	// Variation names a panel variation in Theme.Styles drawn as this container's frame; empty leaves it transparent.
	Variation string
	Width     float32
	Height    float32
	MinWidth  float32
	MinHeight float32
	Flex      float32
	Hidden    bool
	// ClipContents clips child drawing and pointer hit-testing to the VBox's bounds.
	ClipContents   bool
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Material optionally shades this VBox's background via Drawing.DrawShader or Drawing.SetShader over NineSlice.
	Material *UIMaterial
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this VBox.
	Backdrop      *BackdropEffect
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds             core.Bounds
	screenBG           core.Color
	screenCornerRadius float32
}

func (b *VBox) childClipBounds() (core.Bounds, float32, bool) {
	if !b.ClipContents {
		return core.Bounds{}, 0, false
	}
	if b.bounds.Size.Width <= 0 || b.bounds.Size.Height <= 0 {
		return core.Bounds{}, 0, true
	}
	return b.bounds, max(0, b.screenCornerRadius), true
}

// Bounds returns the VBox's laid-out rectangle.
func (b *VBox) Bounds() core.Bounds               { return b.bounds }
func (b *VBox) widgetTransform() *Transform       { return &b.Transform }
func (b *VBox) widgetMaterial() *UIMaterial       { return b.Material }
func (b *VBox) widgetBackdrop() *BackdropEffect   { return b.Backdrop }
func (b *VBox) contextMenuFunc() func(core.Point) { return b.OnContextMenu }

// ChildWidgets returns the VBox's direct children.
func (b *VBox) ChildWidgets() []Widget { return b.Children }

func (b *VBox) spec() layoutSpec {
	return layoutSpec{
		Width:     b.Width,
		Height:    b.Height,
		MinWidth:  b.MinWidth,
		MinHeight: b.MinHeight,
		Flex:      b.Flex,
		Hidden:    b.Hidden,
	}
}
func (b *VBox) focusable() bool         { return false }
func (b *VBox) childWidgets() []Widget  { return b.Children }
func (b *VBox) setBounds(r core.Bounds) { b.bounds = r }

// HBox arranges Children horizontally from left to right with Spacing and Padding.
type HBox struct {
	Children []Widget
	Spacing  float32
	Padding  core.Edges
	Align    Align
	Justify  Justify
	// Variation names a panel variation in Theme.Styles drawn as this container's frame; empty leaves it transparent.
	Variation string
	Width     float32
	Height    float32
	MinWidth  float32
	MinHeight float32
	Flex      float32
	Hidden    bool
	// ClipContents clips child drawing and pointer hit-testing to the HBox's bounds.
	ClipContents   bool
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Material optionally shades this HBox's background via Drawing.DrawShader or Drawing.SetShader over NineSlice.
	Material *UIMaterial
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this HBox.
	Backdrop      *BackdropEffect
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds             core.Bounds
	screenBG           core.Color
	screenCornerRadius float32
}

func (b *HBox) childClipBounds() (core.Bounds, float32, bool) {
	if !b.ClipContents {
		return core.Bounds{}, 0, false
	}
	if b.bounds.Size.Width <= 0 || b.bounds.Size.Height <= 0 {
		return core.Bounds{}, 0, true
	}
	return b.bounds, max(0, b.screenCornerRadius), true
}

// Bounds returns the HBox's laid-out rectangle.
func (b *HBox) Bounds() core.Bounds               { return b.bounds }
func (b *HBox) widgetTransform() *Transform       { return &b.Transform }
func (b *HBox) widgetMaterial() *UIMaterial       { return b.Material }
func (b *HBox) widgetBackdrop() *BackdropEffect   { return b.Backdrop }
func (b *HBox) contextMenuFunc() func(core.Point) { return b.OnContextMenu }

// ChildWidgets returns the HBox's direct children.
func (b *HBox) ChildWidgets() []Widget { return b.Children }

func (b *HBox) spec() layoutSpec {
	return layoutSpec{
		Width:     b.Width,
		Height:    b.Height,
		MinWidth:  b.MinWidth,
		MinHeight: b.MinHeight,
		Flex:      b.Flex,
		Hidden:    b.Hidden,
	}
}
func (b *HBox) focusable() bool         { return false }
func (b *HBox) childWidgets() []Widget  { return b.Children }
func (b *HBox) setBounds(r core.Bounds) { b.bounds = r }

// Label displays non-interactive text. Focus navigation skips labels automatically.
type Label struct {
	Text string
	// Variation names a Theme.Styles entry that styles this label in place of the theme's label style.
	Variation    string
	Color        core.Color
	Background   core.Color
	CornerRadius float32
	Padding      core.Edges
	Font         core.Font
	Effects      text.TextEffects
	TextAlign    core.TextAlign
	// Wrap selects multi-line wrapping inside the label's inner width (WrapDefault and WrapNone keep a single line).
	Wrap text.Wrap
	// Overrun selects how text exceeding the label's inner width or MaxLines is clipped or ellipsized.
	Overrun text.Overrun
	// MaxLines caps the number of visible lines when > 0 (0 means unlimited when wrapping).
	MaxLines int
	// MaxHeight optionally caps the text fit box height in points when > 0; when 0 and FitToBox is true, the label's inner height is used.
	MaxHeight float32
	// LetterSpacing adds this many points, at Font.Size, between adjacent characters; negative values tighten. It scales with the theme's TextScale and with FitToBox.
	LetterSpacing float32
	// LineHeightScale multiplies the font's line height when > 0, such as 1.5 for lines 1.5 times as far apart.
	LineHeightScale float32
	// FitToBox deterministically scales overflowing text down within [MinScale, 1] of Font.Size to fit the label's inner box, falling back to Overrun at MinScale.
	FitToBox bool
	// MinScale sets the lower scale factor bound for FitToBox relative to Font.Size (in (0, 1]; <= 0 defaults to 0.1).
	MinScale       float32
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds core.Bounds
}

// Bounds returns the label's laid-out rectangle.
func (l *Label) Bounds() core.Bounds               { return l.bounds }
func (l *Label) widgetTransform() *Transform       { return &l.Transform }
func (l *Label) contextMenuFunc() func(core.Point) { return l.OnContextMenu }

func (l *Label) spec() layoutSpec {
	return layoutSpec{
		Width:     l.Width,
		Height:    l.Height,
		MinWidth:  l.MinWidth,
		MinHeight: l.MinHeight,
		Flex:      l.Flex,
		Align:     l.Align,
		Hidden:    l.Hidden,
	}
}
func (l *Label) focusable() bool         { return false }
func (l *Label) childWidgets() []Widget  { return nil }
func (l *Label) setBounds(r core.Bounds) { l.bounds = r }

// Button is a clickable and focusable action trigger.
type Button struct {
	Text     string
	OnClick  func()
	Disabled bool
	Font     core.Font
	Effects  text.TextEffects
	// Wrap selects multi-line wrapping inside the button's inner width (WrapDefault and WrapNone keep a single line).
	Wrap text.Wrap
	// Overrun selects how text exceeding the button's inner width or MaxLines is clipped or ellipsized.
	Overrun text.Overrun
	// MaxLines caps the number of visible lines when > 0 (0 means unlimited when wrapping).
	MaxLines int
	// MaxHeight optionally caps the text fit box height in points when > 0; when 0 and FitToBox is true, the button's inner height is used.
	MaxHeight float32
	// FitToBox deterministically scales overflowing text down within [MinScale, 1] of Font.Size to fit the button's inner box, falling back to Overrun at MinScale.
	FitToBox bool
	// MinScale sets the lower scale factor bound for FitToBox relative to Font.Size (in (0, 1]; <= 0 defaults to 0.1).
	MinScale float32
	// Variation names a Theme.Styles entry that styles this button in place of the theme's button style.
	Variation      string
	TextColor      core.Color
	Background     core.Color
	CornerRadius   float32
	Padding        core.Edges
	FocusOrder     int
	TouchHitSize   float32
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Material optionally shades this button's frame via Drawing.DrawShader or Drawing.SetShader over NineSlice.
	Material *UIMaterial
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this button.
	Backdrop      *BackdropEffect
	TextDrawer    TextDrawer
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds core.Bounds
}

// Bounds returns the button's laid-out rectangle.
func (b *Button) Bounds() core.Bounds               { return b.bounds }
func (b *Button) widgetTransform() *Transform       { return &b.Transform }
func (b *Button) widgetMaterial() *UIMaterial       { return b.Material }
func (b *Button) widgetBackdrop() *BackdropEffect   { return b.Backdrop }
func (b *Button) contextMenuFunc() func(core.Point) { return b.OnContextMenu }

// HitBounds returns the button's interactive hit area, expanded to TouchHitSize when larger than Bounds.
func (b *Button) HitBounds() core.Bounds {
	return expandedHitBounds(b.bounds, b.TouchHitSize)
}

func (b *Button) spec() layoutSpec {
	return layoutSpec{
		Width:     b.Width,
		Height:    b.Height,
		MinWidth:  b.MinWidth,
		MinHeight: b.MinHeight,
		Flex:      b.Flex,
		Align:     b.Align,
		Hidden:    b.Hidden,
	}
}
func (b *Button) focusable() bool                { return !b.Disabled && !b.Hidden }
func (b *Button) focusOrder() int                { return b.FocusOrder }
func (b *Button) hitTestPoint(p core.Point) bool { return b.HitBounds().Contains(p) }
func (b *Button) childWidgets() []Widget         { return nil }
func (b *Button) setBounds(r core.Bounds)        { b.bounds = r }

// Toggle is a focusable boolean checkbox or switch control.
type Toggle struct {
	Label    string
	Checked  bool
	Style    ToggleStyle
	OnChange func(checked bool)
	Disabled bool
	// Variation names a Theme.Styles entry that styles this toggle in place of the theme's toggle style.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	FocusOrder     int
	TouchHitSize   float32
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds core.Bounds
}

// Bounds returns the toggle's laid-out rectangle.
func (t *Toggle) Bounds() core.Bounds               { return t.bounds }
func (t *Toggle) widgetTransform() *Transform       { return &t.Transform }
func (t *Toggle) contextMenuFunc() func(core.Point) { return t.OnContextMenu }

// HitBounds returns the toggle's interactive hit area, expanded to TouchHitSize when larger than Bounds.
func (t *Toggle) HitBounds() core.Bounds {
	return expandedHitBounds(t.bounds, t.TouchHitSize)
}

func (t *Toggle) spec() layoutSpec {
	return layoutSpec{
		Width:     t.Width,
		Height:    t.Height,
		MinWidth:  t.MinWidth,
		MinHeight: t.MinHeight,
		Flex:      t.Flex,
		Align:     t.Align,
		Hidden:    t.Hidden,
	}
}
func (t *Toggle) focusable() bool                { return !t.Disabled && !t.Hidden }
func (t *Toggle) focusOrder() int                { return t.FocusOrder }
func (t *Toggle) hitTestPoint(p core.Point) bool { return t.HitBounds().Contains(p) }
func (t *Toggle) childWidgets() []Widget         { return nil }
func (t *Toggle) setBounds(r core.Bounds)        { t.bounds = r }

// Slider is a horizontal draggable and left/right steppable value control in [Min, Max].
// When Min and Max are both 0, the range defaults to [0, 1].
// When Step <= 0, keyboard and Adjust steps default to (Max - Min) / 10.
type Slider struct {
	Label string
	// ValueText formats the current value for a right-aligned readout. The
	// slider reserves a slot wide enough for the formatted Min and Max values
	// so changing the readout never moves the track.
	ValueText func(value float32) string
	Min       float32
	Max       float32
	Value     float32
	Step      float32
	OnChange  func(value float32)
	Disabled  bool
	// Variation names a Theme.Styles entry that styles this slider in place of the theme's slider style.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	FocusOrder     int
	TouchHitSize   float32
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds    core.Bounds
	trackRect core.Bounds
}

// Bounds returns the slider's laid-out rectangle.
func (s *Slider) Bounds() core.Bounds               { return s.bounds }
func (s *Slider) widgetTransform() *Transform       { return &s.Transform }
func (s *Slider) contextMenuFunc() func(core.Point) { return s.OnContextMenu }

// HitBounds returns the slider's interactive hit area, expanded to TouchHitSize when larger than Bounds.
func (s *Slider) HitBounds() core.Bounds {
	return expandedHitBounds(s.bounds, s.TouchHitSize)
}

// TrackBounds returns the slider's interactive track rectangle from the last Layout pass.
func (s *Slider) TrackBounds() core.Bounds { return s.trackRect }

// boundsRange returns the effective [min, max] range for the slider.
func (s *Slider) boundsRange() (float32, float32) {
	if s.Min == 0 && s.Max == 0 {
		return 0, 1
	}
	if s.Max < s.Min {
		return s.Max, s.Min
	}
	return s.Min, s.Max
}

// effectiveStep returns the step increment used by Adjust and keyboard left/right.
func (s *Slider) effectiveStep() float32 {
	if s.Step > 0 {
		return s.Step
	}
	minV, maxV := s.boundsRange()
	span := maxV - minV
	if span <= 0 {
		return 0
	}
	return span / 10
}

// Fraction returns the slider's current Value normalized into [0, 1].
func (s *Slider) Fraction() float32 {
	minV, maxV := s.boundsRange()
	span := maxV - minV
	if span <= 0 {
		return 0
	}
	return clampf((s.Value-minV)/span, 0, 1)
}

// SetValue clamps v into [Min, Max], updates Value, and invokes OnChange if Value changed.
func (s *Slider) SetValue(v float32) bool {
	minV, maxV := s.boundsRange()
	next := clampf(v, minV, maxV)
	if next == s.Value {
		return false
	}
	s.Value = next
	if s.OnChange != nil {
		s.OnChange(next)
	}
	return true
}

func (s *Slider) setFromX(px float32) bool {
	minV, maxV := s.boundsRange()
	tr := s.trackRect
	if tr.Size.Width <= 0 {
		tr = s.bounds
	}
	if tr.Size.Width <= 0 {
		return false
	}
	t := clampf((px-float32(tr.Origin.X))/float32(tr.Size.Width), 0, 1)
	return s.SetValue(minV + float32(t*(maxV-minV)))
}

func (s *Slider) spec() layoutSpec {
	return layoutSpec{
		Width:     s.Width,
		Height:    s.Height,
		MinWidth:  s.MinWidth,
		MinHeight: s.MinHeight,
		Flex:      s.Flex,
		Align:     s.Align,
		Hidden:    s.Hidden,
	}
}
func (s *Slider) focusable() bool                { return !s.Disabled && !s.Hidden }
func (s *Slider) focusOrder() int                { return s.FocusOrder }
func (s *Slider) hitTestPoint(p core.Point) bool { return s.HitBounds().Contains(p) }
func (s *Slider) childWidgets() []Widget         { return nil }
func (s *Slider) setBounds(r core.Bounds)        { s.bounds = r }

// ProgressBar displays a read-only progress meter in [Min, Max] (or [0, 1] when both Min and Max are 0).
type ProgressBar struct {
	Value float32
	Min   float32
	Max   float32
	Label string
	// Variation names a Theme.Styles entry that styles this progress bar in place of the theme's progress_bar style.
	Variation      string
	FillColor      core.Color
	TrackColor     core.Color
	TextColor      core.Color
	Font           core.Font
	Effects        text.TextEffects
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Material optionally shades this progress bar via Drawing.DrawShader or Drawing.SetShader over NineSlice, receiving the normalized Fraction in Progress.
	Material      *UIMaterial
	TextDrawer    TextDrawer
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds core.Bounds
}

// Bounds returns the progress bar's laid-out rectangle.
func (p *ProgressBar) Bounds() core.Bounds               { return p.bounds }
func (p *ProgressBar) widgetTransform() *Transform       { return &p.Transform }
func (p *ProgressBar) widgetMaterial() *UIMaterial       { return p.Material }
func (p *ProgressBar) contextMenuFunc() func(core.Point) { return p.OnContextMenu }

// Fraction returns Value normalized into [0, 1].
func (p *ProgressBar) Fraction() float32 {
	return progressFraction(p.Value, p.Min, p.Max)
}

func (p *ProgressBar) spec() layoutSpec {
	return layoutSpec{
		Width:     p.Width,
		Height:    p.Height,
		MinWidth:  p.MinWidth,
		MinHeight: p.MinHeight,
		Flex:      p.Flex,
		Align:     p.Align,
		Hidden:    p.Hidden,
	}
}
func (p *ProgressBar) focusable() bool         { return false }
func (p *ProgressBar) childWidgets() []Widget  { return nil }
func (p *ProgressBar) setBounds(r core.Bounds) { p.bounds = r }

// FillMode picks how an ImageProgress reveals its progress image as the value grows.
type FillMode uint8

const (
	// FillLeftToRight reveals the progress image from the left edge to the right (the default).
	FillLeftToRight FillMode = iota
	// FillRightToLeft reveals the progress image from the right edge to the left.
	FillRightToLeft
	// FillTopToBottom reveals the progress image from the top edge to the bottom.
	FillTopToBottom
	// FillBottomToTop reveals the progress image from the bottom edge to the top.
	FillBottomToTop
	// FillCenterHorizontal reveals the progress image from the horizontal center outward to both sides.
	FillCenterHorizontal
	// FillCenterVertical reveals the progress image from the vertical center outward to both edges.
	FillCenterVertical
	// FillClockwise reveals the progress image along a clockwise pie sweep from StartAngle.
	FillClockwise
	// FillCounterClockwise reveals the progress image along a counter-clockwise pie sweep from StartAngle.
	FillCounterClockwise
)

// String returns the screen-file name of m (such as "clockwise"), or "left_to_right" for an unknown mode.
func (m FillMode) String() string {
	switch m {
	case FillRightToLeft:
		return "right_to_left"
	case FillTopToBottom:
		return "top_to_bottom"
	case FillBottomToTop:
		return "bottom_to_top"
	case FillCenterHorizontal:
		return "center_h"
	case FillCenterVertical:
		return "center_v"
	case FillClockwise:
		return "clockwise"
	case FillCounterClockwise:
		return "counter_clockwise"
	default:
		return "left_to_right"
	}
}

// ParseFillMode maps a screen-file fill name (such as "clockwise") to its FillMode, reporting whether s was recognized.
func ParseFillMode(s string) (FillMode, bool) {
	switch s {
	case "left_to_right":
		return FillLeftToRight, true
	case "right_to_left":
		return FillRightToLeft, true
	case "top_to_bottom":
		return FillTopToBottom, true
	case "bottom_to_top":
		return FillBottomToTop, true
	case "center_h":
		return FillCenterHorizontal, true
	case "center_v":
		return FillCenterVertical, true
	case "clockwise":
		return FillClockwise, true
	case "counter_clockwise":
		return FillCounterClockwise, true
	default:
		return 0, false
	}
}

// radial reports whether m is one of the pie-sweep fill modes.
func (m FillMode) radial() bool {
	return m == FillClockwise || m == FillCounterClockwise
}

// ImageProgress displays a read-only progress meter in [Min, Max] (or [0, 1] when both Min and Max are 0)
// built from up to three layered images: Under drawn in full first, Progress revealed by the value along Fill,
// and Over drawn in full last (such as an ornate frame over a boss bar).
//
// Each layer is a NineSlice: a plain image when its insets are zero, or a nine-patch that keeps its cap sizes
// when the widget is wider or taller than the source. Linear fills clip the progress layer to the revealed
// rectangle, so a nine-slice progress image keeps its caps at any value; radial fills (FillClockwise and
// FillCounterClockwise) clip it to a pie from StartAngle degrees (0 points right, positive is clockwise)
// sweeping Span degrees (0 defaults to 360). When a layer is nil the widget falls back to a flat fill:
// TrackColor (or Theme.Track) for Under and FillColor (or Theme.Accent) for Progress.
type ImageProgress struct {
	Value      float32
	Min        float32
	Max        float32
	Under      *NineSlice
	Progress   *NineSlice
	Over       *NineSlice
	Fill       FillMode
	StartAngle float32 // degrees, 0 = right, positive clockwise; radial fills only
	Span       float32 // degrees, 0 defaults to 360; radial fills only
	FillColor  core.Color
	TrackColor core.Color
	// Material optionally shades the progress layer via Drawing.SetShader (over Progress NineSlice) or Drawing.DrawShader, receiving Fraction in Progress.
	Material      *UIMaterial
	Width         float32
	Height        float32
	MinWidth      float32
	MinHeight     float32
	Flex          float32
	Align         Align
	Hidden        bool
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds core.Bounds
}

// Bounds returns the image progress's laid-out rectangle.
func (p *ImageProgress) Bounds() core.Bounds               { return p.bounds }
func (p *ImageProgress) widgetTransform() *Transform       { return &p.Transform }
func (p *ImageProgress) widgetMaterial() *UIMaterial       { return p.Material }
func (p *ImageProgress) contextMenuFunc() func(core.Point) { return p.OnContextMenu }

// Fraction returns Value normalized into [0, 1].
func (p *ImageProgress) Fraction() float32 {
	return progressFraction(p.Value, p.Min, p.Max)
}

func (p *ImageProgress) spec() layoutSpec {
	return layoutSpec{
		Width:     p.Width,
		Height:    p.Height,
		MinWidth:  p.MinWidth,
		MinHeight: p.MinHeight,
		Flex:      p.Flex,
		Align:     p.Align,
		Hidden:    p.Hidden,
	}
}
func (p *ImageProgress) focusable() bool         { return false }
func (p *ImageProgress) childWidgets() []Widget  { return nil }
func (p *ImageProgress) setBounds(r core.Bounds) { p.bounds = r }

// progressFraction normalizes value into [0, 1] over [min, max], defaulting a zero range to [0, 1] and swapping an inverted range.
func progressFraction(value, min, max float32) float32 {
	if min == 0 && max == 0 {
		min, max = 0, 1
	} else if max < min {
		min, max = max, min
	}
	span := max - min
	if span <= 0 {
		return 0
	}
	return clampf((value-min)/span, 0, 1)
}

// Spacer reserves empty space inside a VBox or HBox.
// A zero-value Spacer defaults to Flex: 1 so it expands to push siblings apart; setting Width or Height without Flex creates a fixed gap.
type Spacer struct {
	Width         float32
	Height        float32
	MinWidth      float32
	MinHeight     float32
	Flex          float32
	Hidden        bool
	Transform     Transform
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds core.Bounds
}

// Bounds returns the spacer's laid-out rectangle.
func (s *Spacer) Bounds() core.Bounds         { return s.bounds }
func (s *Spacer) widgetTransform() *Transform { return &s.Transform }

func (s *Spacer) spec() layoutSpec {
	flex := s.Flex
	if flex == 0 && s.Width <= 0 && s.Height <= 0 {
		flex = 1
	}
	return layoutSpec{
		Width:     s.Width,
		Height:    s.Height,
		MinWidth:  s.MinWidth,
		MinHeight: s.MinHeight,
		Flex:      flex,
		Hidden:    s.Hidden,
	}
}
func (s *Spacer) focusable() bool         { return false }
func (s *Spacer) childWidgets() []Widget  { return nil }
func (s *Spacer) setBounds(r core.Bounds) { s.bounds = r }

// List is a focusable vertical list of selectable string items supporting pointer and keyboard/gamepad selection.
// List fits all rows inside its bounds without scrolling; for long lists, grids, carousels, or custom row widgets, use ScrollList.
type List struct {
	Items      []string
	Selected   int
	ItemHeight float32
	Spacing    float32
	OnSelect   func(index int, item string)
	Disabled   bool
	// Variation names a Theme.Styles entry that styles this list's rows in place of the theme's list style.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds     core.Bounds
	itemRects  []core.Bounds
	hoveredOne int // 1-based item index; 0 means none
	pressedOne int // 1-based item index; 0 means none
}

// Bounds returns the list's laid-out rectangle.
func (l *List) Bounds() core.Bounds               { return l.bounds }
func (l *List) widgetTransform() *Transform       { return &l.Transform }
func (l *List) contextMenuFunc() func(core.Point) { return l.OnContextMenu }

// ItemBounds returns the laid-out rectangle for item at index, or zero Bounds if out of range.
func (l *List) ItemBounds(index int) core.Bounds {
	if index < 0 || index >= len(l.itemRects) {
		return core.Bounds{}
	}
	return l.itemRects[index]
}

// ItemAt returns the 0-based index of the item containing p, or -1 if none.
func (l *List) ItemAt(p core.Point) int {
	for i, r := range l.itemRects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

// Select updates Selected to index (clamped into [0, len(Items)-1]) and invokes OnSelect.
// Returns false when the list is disabled or empty.
func (l *List) Select(index int) bool {
	if l.Disabled || len(l.Items) == 0 {
		return false
	}
	if index < 0 {
		index = 0
	}
	if index >= len(l.Items) {
		index = len(l.Items) - 1
	}
	l.Selected = index
	if l.OnSelect != nil {
		l.OnSelect(index, l.Items[index])
	}
	return true
}

func (l *List) effectiveItemHeight(theme *Theme) float32 {
	if l.ItemHeight > 0 {
		return l.ItemHeight
	}
	font := resolveFont(l.Font, theme.styleFont(StyleTypeList, l.Variation), theme.TextScale)
	return max(float32(font.Size)+theme.Padding, 28)
}

func (l *List) spec() layoutSpec {
	return layoutSpec{
		Width:     l.Width,
		Height:    l.Height,
		MinWidth:  l.MinWidth,
		MinHeight: l.MinHeight,
		Flex:      l.Flex,
		Align:     l.Align,
		Hidden:    l.Hidden,
	}
}
func (l *List) focusable() bool         { return !l.Disabled && !l.Hidden }
func (l *List) childWidgets() []Widget  { return nil }
func (l *List) setBounds(r core.Bounds) { l.bounds = r }

func clampf(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
