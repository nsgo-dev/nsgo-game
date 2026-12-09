package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// CustomWidget is the drawing and measurement contract implemented by a game-owned widget.
type CustomWidget interface {
	// Measure returns the preferred size using the current theme.
	Measure(MeasureContext) core.Size
	// Draw renders the widget inside bounds with its current interaction state.
	Draw(*core.Drawing, core.Bounds, WidgetState, *Theme)
}

// MeasureContext describes theme information available while measuring a custom widget.
type MeasureContext struct {
	// Theme is the active game UI theme.
	Theme *Theme
}

// Focusable optionally controls whether a CustomWidget can receive keyboard/gamepad focus.
// Implementations that do not satisfy Focusable are focusable by default when Custom.Impl is non-nil and neither Hidden nor Disabled.
type Focusable interface {
	Focusable() bool
}

// PointerKind identifies the phase of a PointerEvent delivered to a custom widget's PointerHandler.
type PointerKind uint8

const (
	// PointerDown indicates a pointer press started on the widget.
	PointerDown PointerKind = iota
	// PointerMove indicates the pointer moved over the widget or while captured by it.
	PointerMove
	// PointerUp indicates a pointer press ended.
	PointerUp
	// PointerCancel indicates an active pointer interaction was cancelled (such as TouchCancel or modal/popup interruption).
	PointerCancel
)

// String returns the lowercase name of k ("down", "move", "up", or "cancel").
func (k PointerKind) String() string {
	switch k {
	case PointerDown:
		return "down"
	case PointerMove:
		return "move"
	case PointerUp:
		return "up"
	case PointerCancel:
		return "cancel"
	default:
		return "unknown"
	}
}

// PointerEvent describes a pointer or touch event in local widget coordinates relative to Custom.Bounds().Origin.
type PointerEvent struct {
	// Kind is the pointer phase (PointerDown, PointerMove, PointerUp, or PointerCancel).
	Kind PointerKind
	// Position is the pointer location in local widget points relative to Custom.Bounds().Origin.
	Position core.Point
}

// PointerHandler optionally handles mouse and touch pointer events in local widget coordinates.
// Returning true on PointerDown captures subsequent move, up, and cancel events even outside the widget's bounds.
type PointerHandler interface {
	OnPointer(ev PointerEvent) bool
}

// NavHandler optionally intercepts logical navigation actions while the custom widget holds focus.
// Returning true consumes the action inside the widget instead of moving focus or triggering outer handlers.
type NavHandler interface {
	OnNav(a NavAction) bool
}

// HitTester optionally refines hit testing for non-rectangular custom widgets.
// p is in local widget coordinates relative to Custom.Bounds().Origin for points inside Custom.Bounds().
type HitTester interface {
	HitTest(p core.Point) bool
}

// Custom adapts a game-owned CustomWidget into the gameui layout, focus, and input tree.
type Custom struct {
	// Impl supplies measurement, drawing, and optional focus, pointer, navigation, and hit-test hooks.
	Impl CustomWidget
	// Width and Height override the measured size when positive.
	Width, Height float32
	// MinWidth and MinHeight constrain the measured size.
	MinWidth, MinHeight float32
	// Flex receives extra space in its parent box layout.
	Flex float32
	// Align controls cross-axis placement in its parent box layout.
	Align Align
	// Hidden excludes the widget from layout, drawing, focus, and hit testing.
	Hidden bool
	// Disabled excludes the widget from focus and pointer input and sets WidgetState.Disabled.
	Disabled bool
	// FocusOrder controls explicit keyboard/gamepad focus ordering.
	FocusOrder int
	// Nav configures explicit directional focus neighbors that override 2D spatial lookup.
	Nav NavOverrides
	// Transform holds per-node translation, scale, rotation, pivot, and opacity.
	Transform Transform
	// OnContextMenu runs on right-click or touch long-press over this widget.
	OnContextMenu func(core.Point)
	// PointerFilter controls whether a hit claims the pointer. Zero uses the widget default.
	PointerFilter PointerFilter
	// Tooltip supplies delayed hover, touch long-press, or focus help for this widget.
	Tooltip *Tooltip
	// TooltipText supplies plain delayed tooltip text when Tooltip is nil.
	TooltipText string
	// Drag and Drop opt this widget into drag and drop.
	Drag *DragSource
	Drop *DropTarget

	bounds core.Bounds
}

// Bounds returns the rectangle assigned by the last layout pass.
func (c *Custom) Bounds() core.Bounds { return c.bounds }
func (c *Custom) spec() layoutSpec {
	return layoutSpec{Width: c.Width, Height: c.Height, MinWidth: c.MinWidth, MinHeight: c.MinHeight, Flex: c.Flex, Align: c.Align, Hidden: c.Hidden}
}
func (c *Custom) measure(t *Theme) core.Size {
	if c.Impl == nil {
		return applySizeConstraints(0, 0, c.spec())
	}
	s := c.Impl.Measure(MeasureContext{Theme: t})
	return applySizeConstraints(sanitizeNonNeg32(float32(s.Width)), sanitizeNonNeg32(float32(s.Height)), c.spec())
}
func (c *Custom) layout(b core.Bounds, t *Theme) { c.bounds = b }
func (c *Custom) draw(d *core.Drawing, t *Theme, st WidgetState) {
	if c.Impl != nil {
		c.Impl.Draw(d, c.bounds, st, t)
	}
}
func (c *Custom) focusable() bool {
	if c.Hidden || c.Disabled || c.Impl == nil {
		return false
	}
	if f, ok := c.Impl.(Focusable); ok {
		return f.Focusable()
	}
	return true
}
func (c *Custom) childWidgets() []Widget            { return nil }
func (c *Custom) setBounds(b core.Bounds)           { c.bounds = b }
func (c *Custom) focusOrder() int                   { return c.FocusOrder }
func (c *Custom) widgetTransform() *Transform       { return &c.Transform }
func (c *Custom) contextMenuFunc() func(core.Point) { return c.OnContextMenu }
func (c *Custom) localPoint(p core.Point) core.Point {
	return core.Point{X: p.X - c.bounds.Origin.X, Y: p.Y - c.bounds.Origin.Y}
}
func (c *Custom) hitTestPoint(p core.Point) bool {
	if !c.bounds.Contains(p) {
		return false
	}
	if h, ok := c.Impl.(HitTester); ok {
		return h.HitTest(c.localPoint(p))
	}
	return true
}

func isPointerCustom(w Widget) bool {
	c, ok := w.(*Custom)
	if !ok || c.Hidden || c.Disabled || c.Impl == nil {
		return false
	}
	_, handles := c.Impl.(PointerHandler)
	return handles
}

// SetWidgetBounds assigns bounds to w from inside a CustomContainer.Layout hook.
// CustomContainer completes each visible child's layout pass with the active theme after Layout returns.
func SetWidgetBounds(w Widget, bounds core.Bounds) {
	if w != nil {
		w.setBounds(bounds)
	}
}

// MeasureWidget returns the preferred size of w under theme (or DefaultTheme when theme is nil),
// or zero size when w is nil or hidden.
func MeasureWidget(w Widget, theme *Theme) core.Size {
	if w == nil || w.spec().Hidden {
		return core.Size{}
	}
	th := resolveTheme(theme)
	return w.measure(&th)
}

// CustomContainer arranges Children using game-owned measurement and layout hooks (such as radial or hex layouts).
// It implements Container and Widget.
type CustomContainer struct {
	// Children holds the direct child widgets laid out by Layout.
	Children []Widget
	// Measure optionally returns the preferred inner content size for the container's visible children (Padding is added outside it).
	// When nil, the preferred content size is the maximum width and height among visible children.
	Measure func(ctx MeasureContext, children []Widget) core.Size
	// Layout positions visible children inside b using SetWidgetBounds (or reading child preferred sizes with MeasureChild / MeasureWidget).
	// When nil, visible children fill b.
	Layout func(b core.Bounds, children []Widget)
	// Draw optionally renders custom container artwork inside Bounds() behind Children.
	Draw func(d *core.Drawing, b core.Bounds, st WidgetState, th *Theme)
	// Padding insets the bounds passed to Layout and expands the measured size.
	Padding core.Edges
	// Width and Height override the measured size when positive.
	Width, Height float32
	// MinWidth and MinHeight constrain the measured size.
	MinWidth, MinHeight float32
	// Flex receives extra space in its parent box layout.
	Flex float32
	// Align controls cross-axis placement in its parent box layout.
	Align Align
	// Hidden excludes the container and its children from layout, drawing, focus, and hit testing.
	Hidden bool
	// DrawBackground, FrameDrawer, and NineSlice optionally render framing behind Draw and Children.
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Transform holds per-node translation, scale, rotation, pivot, and opacity.
	Transform Transform
	// OnContextMenu runs on right-click or touch long-press over this container.
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds      core.Bounds
	activeTheme *Theme
}

// Bounds returns the container's laid-out rectangle.
func (c *CustomContainer) Bounds() core.Bounds { return c.bounds }

// ChildWidgets returns the container's direct children in layout order.
func (c *CustomContainer) ChildWidgets() []Widget { return c.Children }

// MeasureChild measures child using the container's active layout/measure theme (or DefaultTheme outside a pass).
func (c *CustomContainer) MeasureChild(child Widget) core.Size {
	var th *Theme
	if c != nil {
		th = c.activeTheme
	}
	return MeasureWidget(child, th)
}

func (c *CustomContainer) spec() layoutSpec {
	return layoutSpec{
		Width:     c.Width,
		Height:    c.Height,
		MinWidth:  c.MinWidth,
		MinHeight: c.MinHeight,
		Flex:      c.Flex,
		Align:     c.Align,
		Hidden:    c.Hidden,
	}
}

func (c *CustomContainer) focusable() bool                   { return false }
func (c *CustomContainer) childWidgets() []Widget            { return c.Children }
func (c *CustomContainer) setBounds(b core.Bounds)           { c.bounds = b }
func (c *CustomContainer) widgetTransform() *Transform       { return &c.Transform }
func (c *CustomContainer) contextMenuFunc() func(core.Point) { return c.OnContextMenu }

func (c *CustomContainer) measure(theme *Theme) core.Size {
	padX := float32(c.Padding.Left + c.Padding.Right)
	padY := float32(c.Padding.Top + c.Padding.Bottom)
	visible := make([]Widget, 0, len(c.Children))
	for _, ch := range c.Children {
		if ch == nil || ch.spec().Hidden {
			continue
		}
		visible = append(visible, ch)
	}
	prevTheme := c.activeTheme
	c.activeTheme = theme
	defer func() { c.activeTheme = prevTheme }()

	if c.Measure != nil {
		pref := c.Measure(MeasureContext{Theme: theme}, visible)
		return applySizeConstraints(
			sanitizeNonNeg32(float32(pref.Width))+padX,
			sanitizeNonNeg32(float32(pref.Height))+padY,
			c.spec(),
		)
	}
	var maxW, maxH float32
	for _, ch := range visible {
		cs := ch.measure(theme)
		if float32(cs.Width) > maxW {
			maxW = float32(cs.Width)
		}
		if float32(cs.Height) > maxH {
			maxH = float32(cs.Height)
		}
	}
	return applySizeConstraints(maxW+padX, maxH+padY, c.spec())
}

func (c *CustomContainer) layout(bounds core.Bounds, theme *Theme) {
	c.bounds = bounds
	inner := core.Bounds{
		Origin: core.Point{
			X: bounds.Origin.X + c.Padding.Left,
			Y: bounds.Origin.Y + c.Padding.Top,
		},
		Size: core.Size{
			Width:  core.Points(max(0, float32(bounds.Size.Width)-float32(c.Padding.Left+c.Padding.Right))),
			Height: core.Points(max(0, float32(bounds.Size.Height)-float32(c.Padding.Top+c.Padding.Bottom))),
		},
	}
	visible := make([]Widget, 0, len(c.Children))
	for _, ch := range c.Children {
		if ch == nil {
			continue
		}
		if ch.spec().Hidden {
			zeroTreeBounds(ch)
			continue
		}
		ch.setBounds(core.Bounds{})
		visible = append(visible, ch)
	}
	if len(visible) == 0 && c.Layout == nil {
		return
	}
	prevTheme := c.activeTheme
	c.activeTheme = theme
	defer func() { c.activeTheme = prevTheme }()

	if c.Layout != nil {
		c.Layout(inner, visible)
		for _, ch := range visible {
			ch.layout(ch.Bounds(), theme)
		}
		return
	}
	for _, ch := range visible {
		ch.layout(inner, theme)
	}
}

func (c *CustomContainer) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	if c.bounds.Size.Width > 0 && c.bounds.Size.Height > 0 {
		drawCustomFrame(d, c.bounds, state, c.DrawBackground, c.FrameDrawer, c.NineSlice, nil, nil)
	}
	if c.Draw != nil {
		c.Draw(d, c.bounds, state, theme)
	}
}

func sanitizeNonNeg32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
		return 0
	}
	return v
}
