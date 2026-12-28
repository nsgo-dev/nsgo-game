package gamewidget

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/keyname"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// Root manages layout, focus navigation, pointer/touch interaction, and rendering for a game UI widget tree.
type Root struct {
	// Child is the root widget of the UI tree (typically a Panel, VBox, or HBox).
	Child Widget
	// Theme styles all widgets under this Root; nil uses DefaultTheme.
	Theme *Theme
	// Viewport optionally maps a fixed virtual resolution onto the physical window bounds,
	// applying scaling and letterboxing in Draw and mapping window pointer/touch input into virtual coordinates.
	Viewport *Viewport
	// FocusRing optionally overrides the focus ring style drawn around the focused widget.
	FocusRing *FocusRingStyle
	// TextScale multiplies every widget font size under this Root, including explicit per-widget and screen-file sizes; it is clamped to [MinTextScale, MaxTextScale], and 0 uses Theme.TextScale.
	TextScale float32
	// DeviceTracker optionally reports the active input device; when a gamepad is active and no hardware
	// keyboard is present, activating a TextField or TextArea opens OnScreenKeyboard.
	DeviceTracker *input.DeviceTracker
	// HasHardwareKeyboard optionally reports whether a physical keyboard is available.
	// When nil, desktop environments attached via AttachInput assume a hardware keyboard is present
	// unless a Steam Deck controller is active, while non-desktop environments assume none.
	HasHardwareKeyboard func() bool
	// Locale optionally overrides the BCP-47 locale tag used to pick the OnScreenKeyboard layout (e.g. "fr-FR").
	Locale string
	// OnScreenKeyboard optionally configures the modal on-screen keyboard opened for gamepad text entry.
	// When nil, one is created on demand with OSKLayoutAuto.
	OnScreenKeyboard *OnScreenKeyboard
	// SystemKeyboard optionally opens a platform's own keyboard, such as Steam's on a Steam Deck, when gamepad text entry starts on a TextField or TextArea; OnScreenKeyboard opens instead when it is nil or returns false. OnScreenKeyboard.SubmitOnDone applies to its result too.
	SystemKeyboard SystemKeyboard
	// LongPressDuration configures how long a stationary touch must be held in OnTouch + Update
	// before raising OnContextMenu or opening a tooltip. Zero uses DefaultLongPressDuration (500ms).
	LongPressDuration time.Duration
	// SafeArea optionally constrains tooltip placement inside explicit window bounds.
	// Zero falls back to SafeInsets, a root ScreenCanvas.SafeArea, or the Root bounds.
	SafeArea core.Bounds
	// SafeInsets optionally insets the Root bounds for tooltip placement when SafeArea is zero.
	SafeInsets core.Edges
	// BackdropOverlay optionally receives synced BackdropRegion bounds on Draw (and SyncBackdrops).
	// When set and not Disabled, native backdrop views render blur and tint behind the canvas while
	// widgets skip their canvas fallback tint fill.
	BackdropOverlay *BackdropOverlay
	// BackdropFallback optionally provides CPU downsampled separable-blur rendering for single-canvas
	// compositions or targets without native backdrop filters.
	BackdropFallback *BackdropFallback
	// SubViewport3DOverlay optionally receives synced SubViewport3DRegion bounds on Draw (and SyncSubViewports3D),
	// mounting bounded native gpu.View surfaces aligned to visible GPU SubViewport3D widgets.
	SubViewport3DOverlay *SubViewport3DOverlay
	// DevicePixelRatio optionally sets the display scale factor for SubViewport3D DPR-aware sizing.
	DevicePixelRatio float32

	bounds            core.Bounds
	focusables        []Widget
	focusIdx          int
	focused           Widget
	hovered           Widget
	pressed           Widget
	dragging          *Slider
	splitDrag         *SplitContainer
	colorDrag         *ColorPicker
	selectingRich     *RichLabel
	scrollDrag        *ScrollList
	scrollBoxDrag     *Scroll
	capturedCustom    *Custom
	lastCustomLocal   core.Point
	capturedViewport  *SubViewport3D
	lastViewportLocal core.Point
	hasFocus          bool
	inputBridge       *nativeInputBridge
	layers            *Layers
	popup             *popupMenu
	popupOwner        Widget
	colorPopup        *ColorButton
	colorPopupBounds  core.Bounds
	contextMenus      map[Widget]func(core.Point)
	measureCache      *textMeasureCache
	lastDrawing       *core.Drawing

	// systemKeyboardTarget is the field waiting for SystemKeyboard's result, or nil.
	systemKeyboardTarget textInputWidget

	activeTouchID         int
	hasActiveTouch        bool
	touchStartPos         core.Point
	touchCurPos           core.Point
	touchStartTime        time.Duration
	touchElapsed          time.Duration
	touchMoved            bool
	touchLongPressed      bool
	touchLongPressChecked bool

	tooltipOwner     Widget
	tooltipSpec      Tooltip
	tooltipState     TooltipState
	tooltipSource    tooltipTriggerSource
	tooltipPointer   core.Point
	tooltipBounds    core.Bounds
	focusFromPointer bool

	dragState          DragState
	dragMode           dragInputMode
	dragSourceWidget   Widget
	dragTargetWidget   Widget
	dragTargetAccepted bool
	dragPreviewBounds  core.Bounds
	dragReturn         *dragReturnAnim

	backdropIDs map[Widget]string
	backdropSeq int
	backdropBuf []BackdropRegion

	drawFrame      uint64
	subViewportIDs map[Widget]string
	subViewportSeq int
	subViewportBuf []SubViewport3DRegion
}

// NewRoot returns a Root wrapping child with the default theme.
func NewRoot(child Widget) *Root {
	return &Root{Child: child, focusIdx: -1}
}

// SetTextScale sets the root text scale and returns the normalized value.
func (r *Root) SetTextScale(scale float32) float32 {
	scale = clampTextScale(scale)
	r.TextScale = scale
	return scale
}

func (r *Root) ensureMeasureCache() *textMeasureCache {
	if r.measureCache == nil {
		r.measureCache = &textMeasureCache{}
	}
	return r.measureCache
}

func (r *Root) theme() Theme {
	return r.themeWithDrawing(r.lastDrawing)
}

func (r *Root) themeWithDrawing(d *core.Drawing) Theme {
	th := resolveTheme(r.Theme)
	th.source = nil
	if r.TextScale > 0 {
		th.TextScale = clampTextScale(r.TextScale)
	}
	if r.FocusRing != nil {
		th.FocusRing = r.FocusRing
	}
	th.measureCache = r.ensureMeasureCache()
	if th.TextMeasurer == nil {
		if d != nil {
			th.drawing = d
			th.drawingSig = d.MeasureText("iW", core.Font{Size: 16})
			th.hasDrawingSig = true
		} else if r.inputBridge != nil && r.inputBridge.cx != nil {
			cx := r.inputBridge.cx
			th.TextMeasurer = func(text string, font core.Font) (float32, float32) {
				m := core.Untracked(cx, func() core.TextMetrics {
					return cx.MeasureText(text, font)
				})
				h := m.LineHeight
				if h <= 0 {
					h = float32(font.Size) * 1.25
				}
				return m.Width, h
			}
		}
	}
	return th
}

// themeFor returns the theme w draws with: the root's theme scoped by every Panel.Theme on the path from the root to w, so hit testing measures text as drawing does.
func (r *Root) themeFor(w Widget) Theme {
	th := r.theme()
	if scoped := scopedThemeOf(r.Child, w, &th); scoped != nil {
		return *scoped
	}
	return th
}

// scopedThemeOf returns the theme target draws with when n, drawn with theme, holds it, or nil when it does not.
func scopedThemeOf(n, target Widget, theme *Theme) *Theme {
	if n == nil {
		return nil
	}
	if p, ok := n.(*Panel); ok {
		theme = scopeTheme(p.Theme, theme)
	}
	if n == target {
		return theme
	}
	for _, c := range n.childWidgets() {
		if t := scopedThemeOf(c, target, theme); t != nil {
			return t
		}
	}
	return nil
}

// Bounds returns the bounds from the last Layout or Draw call.
func (r *Root) Bounds() core.Bounds { return r.bounds }

// Layout computes exact rectangles for every widget in the tree inside bounds and refreshes the focusable widget list.
// When Viewport is set, bounds specifies the physical window rectangle and the widget tree is laid out in virtual coordinates.
func (r *Root) Layout(bounds core.Bounds) {
	r.layoutWithDrawing(bounds, r.lastDrawing)
}

func (r *Root) layoutWithDrawing(bounds core.Bounds, d *core.Drawing) {
	if d != nil {
		r.lastDrawing = d
	}
	r.bounds = bounds
	layoutBounds := bounds
	if r.Viewport != nil {
		if bounds.Size.Width > 0 && bounds.Size.Height > 0 {
			r.Viewport.SetWindowSize(bounds.Size)
		}
		layoutBounds = r.Viewport.VirtualBounds()
	}
	if r.Child == nil {
		prev := r.focused
		r.cancelCustomPointer()
		r.focusables = r.focusables[:0]
		r.focusIdx = -1
		r.focused = nil
		r.hovered = nil
		r.pressed = nil
		r.dragging = nil
		if r.splitDrag != nil {
			r.splitDrag.cancelDrag()
			r.splitDrag = nil
		}
		if r.colorDrag != nil {
			r.colorDrag.cancelDrag()
			r.colorDrag = nil
		}
		r.closeColorPopup()
		r.clearSelectingRich()
		if r.scrollDrag != nil {
			r.scrollDrag.cancelDrag()
			r.scrollDrag = nil
		}
		if r.scrollBoxDrag != nil {
			r.scrollBoxDrag.cancelDrag()
			r.scrollBoxDrag = nil
		}
		r.hasFocus = false
		r.DismissTooltip()
		if r.dragState.Active() {
			r.cancelActiveDrag(false)
		} else {
			r.clearPendingDrag()
		}
		r.notifyFocusChange(prev, nil)
		return
	}
	th := r.themeWithDrawing(d)
	if r.Child.spec().Hidden {
		zeroTreeBounds(r.Child)
	} else {
		r.Child.layout(layoutBounds, &th)
	}
	r.syncFocusables()
	r.syncInputBridge()
	if r.tooltipState.Visible() != nil {
		if !r.isTooltipOwnerValid(r.tooltipOwner) {
			r.DismissTooltip()
		} else {
			r.layoutTooltip(bounds, d)
		}
	}
	if r.DragPreview() != nil {
		r.layoutDragPreview(d)
	}
	if r.oskOpen() {
		r.OnScreenKeyboard.Layout(bounds)
	}
	if r.popupOpen() {
		r.popup.layout(bounds)
	}
	if r.colorPopupOpen() {
		r.layoutColorPopup(bounds, d)
	}
}

// Draw lays out the tree into bounds and draws every visible widget into d.
// When Viewport is set, Draw renders letterbox bars and transforms d into the virtual resolution.
// Caller drawing state (transform, colors, stroke settings, alpha, text align/baseline, and current path) is preserved.
func (r *Root) Draw(d *core.Drawing, bounds core.Bounds) {
	if r == nil || d == nil {
		return
	}
	r.drawFrame++
	if r.Child == nil {
		if r.BackdropOverlay != nil && (r.layers == nil || !r.layers.drawing) {
			r.BackdropOverlay.Sync(nil)
		}
		if r.SubViewport3DOverlay != nil && (r.layers == nil || !r.layers.drawing) {
			r.SubViewport3DOverlay.Sync(nil)
		}
		return
	}
	r.layoutWithDrawing(bounds, d)
	if r.Child.spec().Hidden {
		if r.BackdropOverlay != nil && (r.layers == nil || !r.layers.drawing) {
			r.BackdropOverlay.Sync(nil)
		}
		if r.SubViewport3DOverlay != nil && (r.layers == nil || !r.layers.drawing) {
			r.SubViewport3DOverlay.Sync(nil)
		}
		return
	}
	th := r.themeWithDrawing(d)
	vpOverlay := r.SubViewport3DOverlay
	if r.layers != nil && r.layers.drawing {
		vpOverlay = r.layers.SubViewport3DOverlay
		th.nativeBackdrop = r.layers.BackdropOverlay != nil && !r.layers.BackdropOverlay.Disabled
		th.nativeSubViewport3D = r.layers.SubViewport3DOverlay != nil && !r.layers.SubViewport3DOverlay.Disabled
		th.backdropFallback = r.layers.BackdropFallback
		if th.backdropFallback == nil {
			th.backdropFallback = r.BackdropFallback
		}
	} else {
		th.nativeBackdrop = r.BackdropOverlay != nil && !r.BackdropOverlay.Disabled
		th.nativeSubViewport3D = r.SubViewport3DOverlay != nil && !r.SubViewport3DOverlay.Disabled
		th.backdropFallback = r.BackdropFallback
	}
	if th.nativeSubViewport3D && !vpOverlay.mountedBelowCanvas() && r.subViewports3DCovered(nil, nil) {
		th.nativeSubViewport3D = false
	}
	th.backdropRoot = r
	shiftY := float32(r.KeyboardOffset())
	if r.Viewport != nil {
		sx, sy := r.Viewport.ScaleXY()
		vr := r.Viewport.Rect()
		vis := r.Viewport.VisibleBounds()
		th.backdropMat = backdropAff2D{
			a:  float64(sx),
			d:  float64(sy),
			tx: float64(bounds.Origin.X) + float64(vr.Origin.X),
			ty: float64(bounds.Origin.Y) + float64(vr.Origin.Y) - float64(shiftY),
		}
		th.activeClip = core.Bounds{
			Origin: core.Point{
				X: bounds.Origin.X + vis.Origin.X,
				Y: bounds.Origin.Y + vis.Origin.Y - core.Points(shiftY),
			},
			Size: vis.Size,
		}
		th.hasActiveClip = true
	} else {
		th.backdropMat = backdropAff2D{
			a:  1,
			d:  1,
			ty: -float64(shiftY),
		}
	}
	th.hasBackdropMat = true
	if r.BackdropOverlay != nil && (r.layers == nil || !r.layers.drawing) {
		r.SyncBackdrops()
	}
	if r.SubViewport3DOverlay != nil && (r.layers == nil || !r.layers.drawing) {
		r.SyncSubViewports3D()
	}
	if r.Viewport != nil {
		d.Save()
		if bounds.Origin.X != 0 || bounds.Origin.Y != 0 {
			d.Translate(float32(bounds.Origin.X), float32(bounds.Origin.Y))
		}
		if shiftY > 0 {
			r.Viewport.DrawLetterbox(d)
			d.Save()
			d.Translate(0, -shiftY)
			r.Viewport.Apply(d)
			r.drawWidget(d, r.Child, &th, 1)
			d.Restore()
		} else {
			r.Viewport.Draw(d, func(d *core.Drawing, _ core.Bounds) {
				r.drawWidget(d, r.Child, &th, 1)
			})
		}
		d.Restore()
	} else {
		d.Save()
		if shiftY > 0 {
			d.Translate(0, -shiftY)
		}
		r.drawWidget(d, r.Child, &th, 1)
		d.Restore()
	}
	if r.layers == nil || !r.layers.drawing {
		r.drawTooltipOverlay(d, bounds)
		r.drawDragPreviewOverlay(d)
	}
	if r.oskOpen() {
		r.OnScreenKeyboard.Draw(d, bounds)
	}
	if r.popupOpen() {
		if r.popup.opts.Dim != 0 && r.popup.opts.Dim != core.Transparent {
			w := float32(bounds.Size.Width)
			h := float32(bounds.Size.Height)
			if w > 0 && h > 0 {
				d.Save()
				d.SetFillColor(r.popup.opts.Dim).FillPath(
					rectPath(float32(bounds.Origin.X), float32(bounds.Origin.Y), w, h, 0),
					core.NonZero,
				)
				d.Restore()
			}
		}
		r.popup.draw(d, bounds)
	}
	if r.colorPopupOpen() {
		r.drawColorPopup(d, bounds)
	}
}

// DrawWithViewport renders the UI tree using vp without permanently replacing r.Viewport.
func (r *Root) DrawWithViewport(d *core.Drawing, vp Viewport) {
	prev := r.Viewport
	r.Viewport = &vp
	r.Draw(d, core.Bounds{
		Size: core.Size{
			Width:  core.Points(vp.WindowWidth),
			Height: core.Points(vp.WindowHeight),
		},
	})
	r.Viewport = prev
}

type childClipper interface {
	childClipBounds() (bounds core.Bounds, cornerRadius float32, ok bool)
}

func pointInClipBounds(b core.Bounds, cornerRadius float32, p core.Point) bool {
	if b.Size.Width <= 0 || b.Size.Height <= 0 || !b.Contains(p) {
		return false
	}
	r := cornerRadius
	if r <= 0 {
		return true
	}
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	maxR := min(w, h) / 2
	if r > maxR {
		r = maxR
	}
	x0, y0 := float32(b.Origin.X), float32(b.Origin.Y)
	x1, y1 := x0+w, y0+h
	px, py := float32(p.X), float32(p.Y)
	var cx, cy float32
	switch {
	case px < x0+r && py < y0+r:
		cx, cy = x0+r, y0+r
	case px > x1-r && py < y0+r:
		cx, cy = x1-r, y0+r
	case px < x0+r && py > y1-r:
		cx, cy = x0+r, y1-r
	case px > x1-r && py > y1-r:
		cx, cy = x1-r, y1-r
	default:
		return true
	}
	dx, dy := px-cx, py-cy
	return float32(dx*dx)+float32(dy*dy) <= r*r
}

type clippedOverlayDrawer interface {
	drawClippedOverlay(d *core.Drawing, theme *Theme, state WidgetState)
}

type overlayDrawer interface {
	drawOverlay(d *core.Drawing, theme *Theme, state WidgetState)
}

func (r *Root) drawWidget(d *core.Drawing, w Widget, theme *Theme, parentAlpha float32) {
	if w == nil || w.spec().Hidden || parentAlpha <= 0 {
		return
	}
	alpha := parentAlpha
	saved := false
	if tr := WidgetTransform(w); tr != nil && !tr.IsIdentity() {
		localAlpha := tr.EffectiveAlpha()
		alpha = parentAlpha * localAlpha
		if alpha <= 0 {
			return
		}
		sx, sy := tr.EffectiveScaleX(), tr.EffectiveScaleY()
		if sx == 0 || sy == 0 {
			return
		}
		d.Save()
		saved = true
		if tr.HasSpatialTransform() {
			tr.applyToDrawing(d, w.Bounds())
			if theme != nil && theme.hasBackdropMat {
				scoped := *theme
				scoped.backdropMat = scoped.backdropMat.applyWidgetTransform(tr, w.Bounds())
				theme = &scoped
			}
		}
		if localAlpha < 1 {
			d.SetAlpha(alpha)
		}
	}
	state := r.StateOf(w)
	if p, ok := w.(*Panel); ok {
		theme = scopeTheme(p.Theme, theme)
	}
	w.draw(d, theme, state)
	children := w.childWidgets()
	clipped := false
	childTheme := theme
	if cl, ok := w.(childClipper); ok {
		if cb, cr, want := cl.childClipBounds(); want {
			if cb.Size.Width <= 0 || cb.Size.Height <= 0 {
				if ov, ok := w.(overlayDrawer); ok {
					ov.drawOverlay(d, theme, state)
				}
				if saved {
					d.Restore()
				}
				return
			}
			d.Save()
			d.ClipPath(rectPath(float32(cb.Origin.X), float32(cb.Origin.Y), float32(cb.Size.Width), float32(cb.Size.Height), cr), core.NonZero)
			clipped = true
			if theme != nil {
				mapped := cb
				if theme.hasBackdropMat {
					mapped = theme.backdropMat.mapAABB(cb)
				}
				scoped := *theme
				if theme.hasActiveClip {
					if inter, interOK := intersectBounds(theme.activeClip, mapped); interOK {
						scoped.activeClip = inter
					} else {
						scoped.activeClip = core.Bounds{}
					}
				} else {
					scoped.activeClip = mapped
					scoped.hasActiveClip = true
				}
				childTheme = &scoped
			}
		}
	}
	for _, c := range children {
		r.drawWidget(d, c, childTheme, alpha)
	}
	if clipped {
		if cov, ok := w.(clippedOverlayDrawer); ok {
			cov.drawClippedOverlay(d, theme, state)
		}
		d.Restore()
	}
	if ov, ok := w.(overlayDrawer); ok {
		ov.drawOverlay(d, theme, state)
	}
	if saved {
		d.Restore()
	}
}

// StateOf returns the current hover, pressed, focused, disabled, and drop-hover state of w.
func (r *Root) StateOf(w Widget) WidgetState {
	if w == nil {
		return WidgetState{}
	}
	disabled := isDisabled(w)
	return WidgetState{
		Hovered:   !disabled && r.hovered == w,
		Pressed:   !disabled && (r.pressed == w || (r.dragging != nil && Widget(r.dragging) == w) || (r.splitDrag != nil && Widget(r.splitDrag) == w) || (r.colorDrag != nil && Widget(r.colorDrag) == w)),
		Focused:   !disabled && r.hasFocus && r.focused == w,
		Disabled:  disabled,
		DropHover: !disabled && r.dragState.Active() && r.dragTargetAccepted && r.dragTargetWidget == w,
	}
}

func isDisabled(w Widget) bool {
	switch v := w.(type) {
	case *Button:
		return v.Disabled
	case *TouchButton:
		return v.Disabled
	case *Toggle:
		return v.Disabled
	case *Slider:
		return v.Disabled
	case *List:
		return v.Disabled
	case *ScrollList:
		return v.Disabled
	case *Scroll:
		return v.Disabled
	case *Tabs:
		return v.Disabled
	case *Dropdown:
		return v.Disabled
	case *MenuButton:
		return v.Disabled
	case *TextField:
		return v.Disabled
	case *TextArea:
		return v.Disabled
	case *Custom:
		return v.Disabled
	case *SubViewport3D:
		return v.Disabled
	case *SplitContainer:
		return v.Disabled
	case *Tree:
		return v.Disabled
	case *SpinBox:
		return v.Disabled
	case *ColorPicker:
		return v.Disabled
	case *ColorButton:
		return v.Disabled
	default:
		return false
	}
}

func (r *Root) oskOpen() bool {
	return r != nil && r.OnScreenKeyboard != nil && r.OnScreenKeyboard.IsOpen()
}

func (r *Root) popupOpen() bool {
	return r != nil && r.popup != nil
}

func (r *Root) colorPopupOpen() bool {
	if r == nil || r.colorPopup == nil || !r.colorPopup.open {
		return false
	}
	cb := r.colorPopup
	if r.Child == nil || cb.Hidden || cb.Disabled || !widgetContainsTarget(r.Child, cb) {
		r.closeColorPopup()
		return false
	}
	return true
}

func (r *Root) openColorPopup(cb *ColorButton) {
	if r == nil || cb == nil {
		return
	}
	r.closeLocalPopup()
	r.DismissTooltip()
	r.CancelDrag()
	r.clearPointerState()
	if r.colorPopup != nil && r.colorPopup != cb {
		r.closeColorPopup()
	}
	r.colorPopup = cb
	cb.open = true
	if r.bounds.Size.Width > 0 && r.bounds.Size.Height > 0 {
		r.layoutColorPopup(r.bounds, r.lastDrawing)
	}
}

func (r *Root) closeColorPopup() {
	if r == nil || r.colorPopup == nil {
		return
	}
	cb := r.colorPopup
	r.colorPopup = nil
	r.colorPopupBounds = core.Bounds{}
	if cb.picker != nil {
		if r.colorDrag == cb.picker {
			r.colorDrag = nil
		}
		cb.picker.cancelDrag()
		cb.picker.cancelHexEdit()
	}
	cb.open = false
	if r.Child != nil && cb.focusable() && r.isInFocusables(cb) {
		r.SetFocus(cb)
	}
}

func (r *Root) layoutColorPopup(bounds core.Bounds, d *core.Drawing) {
	if !r.colorPopupOpen() {
		r.colorPopupBounds = core.Bounds{}
		return
	}
	th := r.themeWithDrawing(d)
	picker := r.colorPopup.Picker()
	sz := picker.measure(&th)
	pw := float32(sz.Width)
	ph := float32(sz.Height)
	if pw <= 0 {
		pw = 240
	}
	if ph <= 0 {
		ph = 220
	}
	anchor := r.widgetWindowBounds(r.colorPopup.Bounds())
	bx, by, bw, bh := sanitizeBounds(bounds)
	if bw > 0 && pw > bw {
		pw = bw
	}
	if bh > 0 && ph > bh {
		ph = bh
	}
	px := float32(anchor.Origin.X)
	py := float32(anchor.Origin.Y) + float32(anchor.Size.Height) + 4
	if bh > 0 && py+ph > by+bh {
		above := float32(anchor.Origin.Y) - ph - 4
		if above >= by {
			py = above
		} else {
			py = max(by, by+bh-ph)
		}
	}
	if bw > 0 && px+pw > bx+bw {
		px = max(bx, bx+bw-pw)
	}
	if px < bx {
		px = bx
	}
	if py < by {
		py = by
	}
	r.colorPopupBounds = core.Bounds{
		Origin: core.Point{X: core.Points(px), Y: core.Points(py)},
		Size:   core.Size{Width: core.Points(pw), Height: core.Points(ph)},
	}
	picker.layout(r.colorPopupBounds, &th)
}

func (r *Root) drawColorPopup(d *core.Drawing, bounds core.Bounds) {
	if !r.colorPopupOpen() || d == nil {
		return
	}
	r.layoutColorPopup(bounds, d)
	if r.colorPopupBounds.Size.Width <= 0 || r.colorPopupBounds.Size.Height <= 0 {
		return
	}
	th := r.themeWithDrawing(d)
	picker := r.colorPopup.Picker()
	d.Save()
	picker.draw(d, &th, WidgetState{Focused: true, Pressed: r.colorDrag == picker})
	d.Restore()
}

func (r *Root) openLocalPopup(menu Menu, opts MenuOptions, owner Widget, onSelect func(id string)) *popupMenu {
	if r == nil {
		return nil
	}
	r.closeLocalPopup()
	r.closeColorPopup()
	r.DismissTooltip()
	r.CancelDrag()
	r.clearPointerState()
	r.popupOwner = owner
	var pm *popupMenu
	onClose := opts.OnClose
	pm = newPopupMenu(menu, opts, r.Theme, onSelect, func() {
		if r.popup != pm {
			return
		}
		restore := r.popupOwner
		r.popup = nil
		r.popupOwner = nil
		if restore != nil {
			if !r.SetFocus(restore) {
				r.FocusNext()
			}
		}
		if onClose != nil {
			onClose()
		}
	})
	r.popup = pm
	if r.bounds.Size.Width > 0 && r.bounds.Size.Height > 0 {
		pm.layout(r.bounds)
	}
	return pm
}

func (r *Root) closeLocalPopup() {
	if r == nil || r.popup == nil {
		return
	}
	pm := r.popup
	if pm.closeFn != nil {
		pm.closeFn()
	} else {
		r.popup = nil
		r.popupOwner = nil
	}
}

func (r *Root) widgetWindowBounds(b core.Bounds) core.Bounds {
	if r == nil {
		return b
	}
	tl := b.Origin
	br := core.Point{X: b.Origin.X + b.Size.Width, Y: b.Origin.Y + b.Size.Height}
	if r.Viewport != nil {
		vTL := r.Viewport.VirtualToWindow(b.Origin)
		vBR := r.Viewport.VirtualToWindow(core.Point{
			X: b.Origin.X + b.Size.Width,
			Y: b.Origin.Y + b.Size.Height,
		})
		tl = core.Point{X: vTL.X + r.bounds.Origin.X, Y: vTL.Y + r.bounds.Origin.Y}
		br = core.Point{X: vBR.X + r.bounds.Origin.X, Y: vBR.Y + r.bounds.Origin.Y}
	}
	if shiftY := r.KeyboardOffset(); shiftY > 0 {
		tl.Y -= shiftY
		br.Y -= shiftY
	}
	return core.Bounds{
		Origin: tl,
		Size: core.Size{
			Width:  max(core.Points(0), br.X-tl.X),
			Height: max(core.Points(0), br.Y-tl.Y),
		},
	}
}

// SetContextMenu registers or clears a context menu handler for any widget in this Root,
// invoked on desktop right-click (OnContextMenu / OnMouseDown) or touch long-press (OnTouch + Update).
func (r *Root) SetContextMenu(w Widget, fn func(p core.Point)) {
	if r == nil || w == nil {
		return
	}
	if fn == nil {
		if r.contextMenus != nil {
			delete(r.contextMenus, w)
		}
		return
	}
	if r.contextMenus == nil {
		r.contextMenus = make(map[Widget]func(core.Point))
	}
	r.contextMenus[w] = fn
}

// OnContextMenu dispatches a context menu request (such as a desktop right-click or touch long-press)
// at window point p to the deepest visible widget under p that defines OnContextMenu or was registered
// with SetContextMenu. Returns true if a handler was invoked.
func (r *Root) OnContextMenu(p core.Point) bool {
	if r == nil || r.Child == nil {
		return false
	}
	if r.popupOpen() {
		if r.popup.containsPoint(p) {
			return true
		}
		r.closeLocalPopup()
	}
	if r.colorPopupOpen() {
		if r.colorPopupBounds.Contains(p) {
			return true
		}
		r.closeColorPopup()
	}
	vp, ok := r.mapPoint(p)
	if !ok {
		return false
	}
	if fn := r.findContextMenuHandler(r.Child, vp); fn != nil {
		r.clearPointerState()
		fn(p)
		return true
	}
	return false
}

// OnMouseDown routes a mouse button press: primary button to OnPointerDown and right button to OnContextMenu.
func (r *Root) OnMouseDown(ev core.MouseButtonEvent) bool {
	if r == nil {
		return false
	}
	switch ev.Button {
	case core.MouseButtonRight:
		return r.OnContextMenu(ev.Position)
	case core.MouseButtonLeft, core.MouseButtonNone:
		return r.OnPointerDown(ev.Position)
	default:
		return false
	}
}

// OnMouseUp routes a primary mouse button release to OnPointerUp.
func (r *Root) OnMouseUp(ev core.MouseButtonEvent) bool {
	if r == nil {
		return false
	}
	switch ev.Button {
	case core.MouseButtonLeft, core.MouseButtonNone:
		return r.OnPointerUp(ev.Position)
	default:
		return false
	}
}

func (r *Root) effectiveLongPressDuration() time.Duration {
	if r != nil && r.LongPressDuration > 0 {
		return r.LongPressDuration
	}
	return DefaultLongPressDuration
}

// OnTouch routes single-finger touch events to pointer interaction and detects stationary long-presses
// to raise OnContextMenu (cancelling any pending click so lifting the finger does not also activate the widget).
func (r *Root) OnTouch(ev core.TouchEvent) bool {
	if r == nil {
		return false
	}
	switch ev.Phase {
	case core.TouchStart:
		if r.hasActiveTouch || len(ev.Touches) == 0 {
			return false
		}
		picked := ev.Touches[0]
		for _, t := range ev.Touches {
			if t.Changed {
				picked = t
				break
			}
		}
		r.activeTouchID = picked.ID
		r.hasActiveTouch = true
		r.touchStartPos = picked.Position
		r.touchCurPos = picked.Position
		r.touchStartTime = ev.Time
		r.touchElapsed = 0
		r.touchMoved = false
		r.touchLongPressed = false
		r.touchLongPressChecked = false
		return r.OnPointerDown(picked.Position)

	case core.TouchMove:
		if !r.hasActiveTouch {
			return false
		}
		for _, t := range ev.Touches {
			if t.ID == r.activeTouchID {
				r.touchCurPos = t.Position
				dx := float64(t.Position.X - r.touchStartPos.X)
				dy := float64(t.Position.Y - r.touchStartPos.Y)
				if math.Hypot(dx, dy) > float64(DefaultLongPressMoveSlop) {
					r.touchMoved = true
				}
				if !r.touchMoved && !r.touchLongPressChecked && !r.dragState.Active() && ev.Time > r.touchStartTime && ev.Time-r.touchStartTime >= r.effectiveLongPressDuration() {
					r.touchLongPressChecked = true
					if r.OnContextMenu(r.touchCurPos) || r.triggerTouchTooltip(r.touchCurPos) {
						r.touchLongPressed = true
						return true
					}
				}
				if r.touchLongPressed {
					return true
				}
				return r.OnPointerMove(t.Position)
			}
		}
		return false

	case core.TouchEnd:
		if !r.hasActiveTouch {
			return false
		}
		hasChanged := false
		for _, t := range ev.Touches {
			if t.Changed {
				hasChanged = true
				break
			}
		}
		for _, t := range ev.Touches {
			if t.ID == r.activeTouchID && (t.Changed || !hasChanged) {
				wasLong := r.touchLongPressed
				r.hasActiveTouch = false
				r.touchLongPressed = false
				r.touchLongPressChecked = false
				r.touchMoved = false
				r.touchElapsed = 0
				if wasLong {
					return true
				}
				return r.OnPointerUp(t.Position)
			}
		}
		return false

	case core.TouchCancel:
		if !r.hasActiveTouch {
			return false
		}
		r.hasActiveTouch = false
		r.touchLongPressed = false
		r.touchLongPressChecked = false
		r.touchMoved = false
		r.touchElapsed = 0
		r.DismissTooltip()
		if r.dragState.Active() {
			r.cancelActiveDrag(true)
		} else {
			r.clearPendingDrag()
		}
		r.clearPointerState()
		return true

	default:
		return false
	}
}

// Update advances touch long-press detection (context menus and tooltips), hover/focus tooltip timers,
// drag return animations, and inertial/edge-bounce physics on active ScrollList and Scroll widgets.
// Returns true if any visual state changed.
func (r *Root) Update(dt time.Duration) bool {
	if r == nil || dt <= 0 {
		return false
	}
	changed := false
	if r.hasActiveTouch && !r.touchMoved && !r.touchLongPressChecked && !r.dragState.Active() {
		r.touchElapsed += dt
		if r.touchElapsed >= r.effectiveLongPressDuration() {
			r.touchLongPressChecked = true
			if r.OnContextMenu(r.touchCurPos) || r.triggerTouchTooltip(r.touchCurPos) {
				r.touchLongPressed = true
				changed = true
			}
		}
	}
	if r.updateTooltipAndDrag(dt) {
		changed = true
	}
	if r.Child != nil && updateScrollLists(r.Child, dt) {
		changed = true
	}
	if r.Child != nil && updateScrolls(r.Child, dt) {
		changed = true
	}
	if r.Child != nil && updateSubViewports3D(r.Child, dt) {
		changed = true
	}
	return changed
}

// OnWheel routes a mouse wheel or touchpad scroll event to the deepest visible enabled ScrollList or Scroll under ev.Position.
// Returns true if the event was consumed.
func (r *Root) OnWheel(ev core.WheelEvent) bool {
	if r == nil || r.Child == nil {
		return false
	}
	if r.popupOpen() {
		return r.popup.opts.Modal
	}
	if r.colorPopupOpen() {
		return true
	}
	if r.oskOpen() {
		return true
	}
	vp, ok := r.mapPoint(ev.Position)
	if !ok {
		return false
	}
	mapped := ev
	mapped.Position = vp
	if r.Viewport != nil {
		sx, sy := r.Viewport.ScaleXY()
		if sx > 0 {
			mapped.Delta.X = core.Points(float32(ev.Delta.X) / sx)
			mapped.Velocity.X = core.Points(float32(ev.Velocity.X) / sx)
		}
		if sy > 0 {
			mapped.Delta.Y = core.Points(float32(ev.Delta.Y) / sy)
			mapped.Velocity.Y = core.Points(float32(ev.Velocity.Y) / sy)
		}
	}
	return dispatchWheelAt(r.Child, vp, mapped)
}

func dispatchWheelAt(w Widget, p core.Point, ev core.WheelEvent) bool {
	if w == nil || w.spec().Hidden {
		return false
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return false
		}
		local = inv
	}
	skipChildren := false
	if cl, ok := w.(childClipper); ok {
		if cb, cr, want := cl.childClipBounds(); want && !pointInClipBounds(cb, cr, local) {
			skipChildren = true
		}
	}
	if !skipChildren {
		children := w.childWidgets()
		for i := len(children) - 1; i >= 0; i-- {
			if dispatchWheelAt(children[i], local, ev) {
				return true
			}
		}
	}
	switch sc := w.(type) {
	case *ScrollList:
		if !sc.Disabled && sc.bounds.Contains(local) {
			return sc.OnWheel(ev)
		}
	case *Scroll:
		if !sc.Disabled && sc.bounds.Contains(local) {
			return sc.OnWheel(ev)
		}
	case *SubViewport3D:
		if !sc.Disabled && sc.bounds.Contains(local) {
			return sc.OnWheel(ev)
		}
	case *Tree:
		if !sc.Disabled && sc.bounds.Contains(local) {
			return sc.OnWheel(ev)
		}
	case *SpinBox:
		if !sc.Disabled && sc.bounds.Contains(local) {
			return sc.OnWheel(ev)
		}
	}
	return false
}

func (r *Root) effectiveLocale() string {
	if r == nil {
		return ""
	}
	if r.Locale != "" {
		return r.Locale
	}
	if r.inputBridge != nil && r.inputBridge.cx != nil {
		return core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().Locale)
	}
	return ""
}

func (r *Root) shouldOpenOnScreenKeyboard() bool {
	if r == nil || r.DeviceTracker == nil {
		return false
	}
	dev := r.DeviceTracker.LastDeviceUntracked()
	if !dev.IsGamepad() {
		return false
	}
	if r.HasHardwareKeyboard != nil {
		return !r.HasHardwareKeyboard()
	}
	if dev == input.DeviceGamepadSteamDeck {
		return true
	}
	if r.inputBridge != nil && r.inputBridge.cx != nil {
		return !core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().Desktop)
	}
	return true
}

// OpenOnScreenKeyboard opens the modal on-screen keyboard targeting field and restores focus when it closes.
func (r *Root) OpenOnScreenKeyboard(field *TextField) {
	if r == nil || field == nil {
		return
	}
	r.openOSKFor(field)
}

// OpenOnScreenKeyboardForArea opens the modal on-screen keyboard targeting area and restores focus when it closes.
func (r *Root) OpenOnScreenKeyboardForArea(area *TextArea) {
	if r == nil || area == nil {
		return
	}
	r.openOSKFor(area)
}

func (r *Root) openOSKFor(target textInputWidget) {
	if r == nil || target == nil || target.isDisabled() || target.isReadonly() {
		return
	}
	if r.OnScreenKeyboard == nil {
		r.OnScreenKeyboard = NewOnScreenKeyboard(OSKLayoutAuto, r.Theme)
	}
	r.OnScreenKeyboard.openTarget(target, r, target)
}

// HandleGamepadButton routes a W3C standard gamepad button press to an open popup menu or OnScreenKeyboard.
// Returns true if the overlay consumed the button.
func (r *Root) HandleGamepadButton(btn gamepad.Button) bool {
	if r.popupOpen() {
		switch btn {
		case gamepad.ButtonDPadUp:
			return r.popup.handleAction(NavUp)
		case gamepad.ButtonDPadDown:
			return r.popup.handleAction(NavDown)
		case gamepad.ButtonDPadLeft:
			return r.popup.handleAction(NavLeft)
		case gamepad.ButtonDPadRight:
			return r.popup.handleAction(NavRight)
		case gamepad.ButtonSouth:
			return r.popup.handleAction(NavConfirm)
		case gamepad.ButtonEast:
			return r.popup.back()
		default:
			return r.popup.opts.Modal
		}
	}
	if r.colorPopupOpen() {
		p := r.colorPopup.Picker()
		switch btn {
		case gamepad.ButtonDPadUp:
			return p.adjustActive(0, -1, false)
		case gamepad.ButtonDPadDown:
			return p.adjustActive(0, 1, false)
		case gamepad.ButtonDPadLeft:
			return p.adjustActive(-1, 0, false)
		case gamepad.ButtonDPadRight:
			return p.adjustActive(1, 0, false)
		case gamepad.ButtonSouth:
			if p.editingHex {
				p.commitHexEdit()
			} else {
				p.cyclePart(1)
			}
			return true
		case gamepad.ButtonEast:
			if p.editingHex {
				p.cancelHexEdit()
			} else {
				r.closeColorPopup()
			}
			return true
		case gamepad.ButtonLB:
			p.cyclePart(-1)
			return true
		case gamepad.ButtonRB:
			p.cyclePart(1)
			return true
		default:
			return true
		}
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.HandleGamepadButton(btn)
	}
	switch btn {
	case gamepad.ButtonEast:
		if r.CancelDrag() {
			return true
		}
	case gamepad.ButtonLB:
		if r.tryCustomNav(NavPrevTab) {
			return true
		}
		if r.hasFocus {
			if cp, ok := r.focused.(*ColorPicker); ok && !cp.Disabled {
				cp.cyclePart(-1)
				return true
			}
		}
		return r.handleTabAction(NavPrevTab)
	case gamepad.ButtonRB:
		if r.tryCustomNav(NavNextTab) {
			return true
		}
		if r.hasFocus {
			if cp, ok := r.focused.(*ColorPicker); ok && !cp.Disabled {
				cp.cyclePart(1)
				return true
			}
		}
		return r.handleTabAction(NavNextTab)
	}
	return false
}

func (r *Root) handleTabAction(action NavAction) bool {
	if r == nil || r.Child == nil {
		return false
	}
	var target *Tabs
	if r.hasFocus && r.focused != nil {
		target = findTabsFor(r.Child, r.focused)
	}
	if target == nil {
		target = findFirstTabs(r.Child)
	}
	if target == nil {
		return false
	}
	target.attachedRoot = r
	switch action {
	case NavPrevTab:
		return target.PrevTab()
	case NavNextTab:
		return target.NextTab()
	default:
		return false
	}
}

func (r *Root) isFocusedTextOrInlineEdit() bool {
	if r == nil || r.focused == nil {
		return false
	}
	if _, isText := r.focused.(textInputWidget); isText {
		return true
	}
	if sb, ok := r.focused.(*SpinBox); ok && sb.editing {
		return true
	}
	if cp, ok := r.focused.(*ColorPicker); ok && cp.editingHex {
		return true
	}
	return false
}

func (r *Root) notifyFocusChange(prev, next Widget) {
	if prev == next {
		return
	}
	if prevTF, ok := prev.(textInputWidget); ok {
		prevTF.textFieldState().composition = core.Composition{}
		prevTF.fireBlur()
	}
	if prevSpin, ok := prev.(*SpinBox); ok && prevSpin.editing && !prevSpin.Disabled {
		prevSpin.commitEdit()
	}
	if prevCP, ok := prev.(*ColorPicker); ok && prevCP.editingHex && !prevCP.Disabled {
		prevCP.commitHexEdit()
	}
	if nextTF, ok := next.(textInputWidget); ok {
		nextTF.attachRoot(r)
		nextTF.fireFocus()
	}
	if prev != nil && r.Child != nil {
		clearFocusedChildInScrollLists(r.Child, prev)
	}
	if next != nil && r.Child != nil {
		if sl := findScrollListFor(r.Child, next); sl != nil {
			sl.attachedRoot = r
			if next == sl {
				sl.focusedChild = nil
				sl.onReceiveFocus(false)
			} else if slotIdx, ok := sl.slotForWidget(next); ok {
				idx := sl.active[slotIdx].logicalIdx
				sl.steppingFocus = true
				sl.focusedIndex = idx
				sl.hasFocusedIdx = true
				sl.focusedChild = next
				sl.ScrollTo(idx, ScrollNearest)
				sl.steppingFocus = false
			}
		}
		scrollVisibleFor(r.Child, next)
	}
	if r.dragState.Active() && r.dragMode == dragModeGamepad {
		r.updateGamepadDragTarget(next)
	} else if !r.focusFromPointer {
		r.updateFocusTooltip(next)
	}
	r.syncInputBridge()
}

type focusOrderWidget interface {
	focusOrder() int
}

type customHitTestWidget interface {
	hitTestPoint(p core.Point) bool
}

func widgetFocusOrder(w Widget) int {
	if fw, ok := w.(focusOrderWidget); ok {
		return fw.focusOrder()
	}
	return 0
}

func (r *Root) syncFocusables() {
	r.focusables = r.focusables[:0]
	if r.Child != nil {
		attachTabsRoot(r.Child, r)
		collectFocusables(r.Child, &r.focusables)
	}
	hasExplicitOrder := false
	for _, w := range r.focusables {
		if tf, ok := w.(textInputWidget); ok {
			tf.attachRoot(r)
		}
		if rw, ok := w.(rootAttachWidget); ok {
			rw.attachMenuRoot(r)
		}
		if cb, ok := w.(*ColorButton); ok && cb.open && !cb.Disabled && !cb.Hidden && r.colorPopup == nil {
			r.colorPopup = cb
		}
		if widgetFocusOrder(w) > 0 {
			hasExplicitOrder = true
		}
	}
	if hasExplicitOrder {
		slices.SortStableFunc(r.focusables, func(a, b Widget) int {
			oa, ob := widgetFocusOrder(a), widgetFocusOrder(b)
			switch {
			case oa > 0 && ob > 0:
				return oa - ob
			case oa > 0:
				return -1
			case ob > 0:
				return 1
			default:
				return 0
			}
		})
	}
	prevFocused := r.focused
	if !r.hasFocus || r.focused == nil {
		r.focusIdx = -1
		r.focused = nil
		r.hasFocus = false
	} else {
		idx := -1
		for i, w := range r.focusables {
			if w == r.focused {
				idx = i
				break
			}
		}
		if idx >= 0 {
			r.focusIdx = idx
		} else {
			r.focusIdx = -1
			r.focused = nil
			r.hasFocus = false
			r.notifyFocusChange(prevFocused, nil)
		}
	}
	if r.hovered != nil && !r.isInteractiveWidget(r.hovered) {
		r.hovered = nil
	}
	if r.pressed != nil && !r.isInteractiveWidget(r.pressed) {
		if _, ok := r.pressed.(*Custom); ok || r.capturedCustom == r.pressed {
			r.cancelCustomPointer()
		}
		if _, ok := r.pressed.(*SubViewport3D); ok || r.capturedViewport == r.pressed {
			r.cancelCustomPointer()
		}
		r.pressed = nil
	}
	if r.capturedCustom != nil && !r.isInteractiveWidget(r.capturedCustom) {
		r.cancelCustomPointer()
	}
	if r.capturedViewport != nil && !r.isInteractiveWidget(r.capturedViewport) {
		r.cancelCustomPointer()
	}
	if r.dragging != nil && !r.isInFocusables(r.dragging) {
		r.dragging = nil
	}
	if r.splitDrag != nil && (!r.isInFocusables(r.splitDrag) || !r.splitDrag.IsDraggable()) {
		r.splitDrag.cancelDrag()
		r.splitDrag = nil
	}
	if r.colorPopup != nil && !r.isInFocusables(r.colorPopup) {
		r.closeColorPopup()
	}
	if r.colorDrag != nil {
		inPopup := r.colorPopupOpen() && r.colorPopup.picker == r.colorDrag
		if !inPopup && !r.isInFocusables(r.colorDrag) {
			r.colorDrag.cancelDrag()
			r.colorDrag = nil
		}
	}
	if r.selectingRich != nil && !r.isInteractiveWidget(r.selectingRich) {
		r.clearSelectingRich()
	}
}

func (r *Root) isInteractiveWidget(target Widget) bool {
	if r.isInFocusables(target) {
		return true
	}
	if r.Child == nil || !visibleWidgetContainsTarget(r.Child, target) || isDisabled(target) {
		return false
	}
	return isPointerCustom(target) || isInteractiveSubViewport3D(target) || EffectivePointerFilter(target) != PointerIgnore
}

func visibleWidgetContainsTarget(root, target Widget) bool {
	if root == nil || target == nil || root.spec().Hidden {
		return false
	}
	if root == target {
		return true
	}
	for _, c := range root.childWidgets() {
		if visibleWidgetContainsTarget(c, target) {
			return true
		}
	}
	return false
}

func (r *Root) isInFocusables(target Widget) bool {
	for _, w := range r.focusables {
		if w == target {
			return true
		}
	}
	return false
}

func collectFocusables(w Widget, out *[]Widget) {
	if w == nil || w.spec().Hidden {
		return
	}
	if sl, ok := w.(*ScrollList); ok {
		sl.collectVisibleFocusables(out)
		return
	}
	if w.focusable() {
		*out = append(*out, w)
	}
	for _, c := range w.childWidgets() {
		collectFocusables(c, out)
	}
}

// FocusIndex returns the index of the focused widget in the current list of enabled, visible focusable widgets, or -1 if none is focused.
func (r *Root) FocusIndex() int {
	r.syncFocusables()
	return r.focusIdx
}

// Focused returns the currently focused widget, or nil if none is focused.
func (r *Root) Focused() Widget {
	r.syncFocusables()
	return r.focused
}

// Hovered returns the currently hovered interactive widget, or nil.
func (r *Root) Hovered() Widget {
	r.syncFocusables()
	return r.hovered
}

// Pressed returns the currently pressed interactive widget, or nil.
func (r *Root) Pressed() Widget {
	r.syncFocusables()
	return r.pressed
}

// ClearFocus removes keyboard/gamepad focus from the active widget.
func (r *Root) ClearFocus() {
	prev := r.focused
	r.focusIdx = -1
	r.focused = nil
	r.hasFocus = false
	r.notifyFocusChange(prev, nil)
}

// SetFocusIndex focuses the focusable widget at index, or clears focus when index < 0.
func (r *Root) SetFocusIndex(index int) bool {
	r.syncFocusables()
	if index < 0 {
		r.ClearFocus()
		return true
	}
	if index >= len(r.focusables) {
		return false
	}
	prev := r.focused
	r.focusIdx = index
	r.focused = r.focusables[index]
	r.hasFocus = true
	r.notifyFocusChange(prev, r.focused)
	return true
}

// SetFocus focuses w if it is visible and focusable in this tree.
func (r *Root) SetFocus(w Widget) bool {
	r.syncFocusables()
	if w == nil {
		r.ClearFocus()
		return true
	}
	for i, candidate := range r.focusables {
		if candidate == w {
			prev := r.focused
			r.focusIdx = i
			r.focused = candidate
			r.hasFocus = true
			r.notifyFocusChange(prev, r.focused)
			return true
		}
	}
	return false
}

// FocusNext moves focus to the next enabled, focusable widget, wrapping from the end to the beginning.
func (r *Root) FocusNext() bool {
	r.syncFocusables()
	if len(r.focusables) == 0 {
		r.ClearFocus()
		return false
	}
	if r.hasFocus && r.focused != nil {
		if rl, ok := r.focused.(*RichLabel); ok && len(rl.Links) > 1 {
			cur := rl.focusedLinkIndex()
			if cur+1 < len(rl.Links) {
				rl.FocusedLink = cur + 1
				return true
			}
		}
	}
	next := 0
	if r.hasFocus && r.focusIdx >= 0 {
		next = (r.focusIdx + 1) % len(r.focusables)
	}
	if rl, ok := r.focusables[next].(*RichLabel); ok && len(rl.Links) > 0 {
		rl.FocusedLink = 0
	}
	return r.SetFocusIndex(next)
}

// FocusPrev moves focus to the previous enabled, focusable widget, wrapping from the beginning to the end.
func (r *Root) FocusPrev() bool {
	r.syncFocusables()
	if len(r.focusables) == 0 {
		r.ClearFocus()
		return false
	}
	if r.hasFocus && r.focused != nil {
		if rl, ok := r.focused.(*RichLabel); ok && len(rl.Links) > 1 {
			cur := rl.focusedLinkIndex()
			if cur > 0 {
				rl.FocusedLink = cur - 1
				return true
			}
		}
	}
	prev := len(r.focusables) - 1
	if r.hasFocus && r.focusIdx >= 0 {
		prev = (r.focusIdx - 1 + len(r.focusables)) % len(r.focusables)
	}
	if rl, ok := r.focusables[prev].(*RichLabel); ok && len(rl.Links) > 0 {
		rl.FocusedLink = len(rl.Links) - 1
	}
	return r.SetFocusIndex(prev)
}

// MoveFocus moves focus geometrically in direction (dx, dy) (for arrow keys and gamepad D-pad/stick),
// checking explicit per-widget NavOverrides first, wrapping along the axis when reaching an edge,
// and falling back to linear order if layout has not run.
func (r *Root) MoveFocus(dx, dy int) bool {
	r.syncFocusables()
	if len(r.focusables) == 0 || (dx == 0 && dy == 0) {
		return false
	}
	if !r.hasFocus || r.focusIdx < 0 {
		if dy < 0 || (dy == 0 && dx < 0) {
			return r.SetFocusIndex(len(r.focusables) - 1)
		}
		return r.SetFocusIndex(0)
	}

	cur := r.focusables[r.focusIdx]
	if dir := dirToNavAction(dx, dy); dir != NavNone {
		if target := widgetNavOverrides(cur).For(dir); target != nil && target != cur && r.isInFocusables(target) {
			return r.SetFocus(target)
		}
	}
	if sl := findScrollListFor(r.Child, cur); sl != nil {
		if target, handled := sl.stepFocus(cur, dx, dy); handled {
			if target != nil {
				r.SetFocus(target)
			}
			return true
		}
	}
	if sc, ok := cur.(*Scroll); ok {
		if sc.stepFocus(dx, dy) {
			return true
		}
	}
	if tr, ok := cur.(*Tree); ok {
		if tr.stepFocus(dx, dy) {
			return true
		}
	}
	if cp, ok := cur.(*ColorPicker); ok {
		if cp.adjustActive(float32(dx), float32(dy), false) {
			return true
		}
	}
	if rl, ok := cur.(*RichLabel); ok && len(rl.Links) > 1 {
		curLink := rl.focusedLinkIndex()
		if (dx > 0 || (dx == 0 && dy > 0)) && curLink+1 < len(rl.Links) {
			rl.FocusedLink = curLink + 1
			return true
		}
		if (dx < 0 || (dx == 0 && dy < 0)) && curLink > 0 {
			rl.FocusedLink = curLink - 1
			return true
		}
	}

	cb := cur.Bounds()
	if cb.Size.Width <= 0 && cb.Size.Height <= 0 {
		if dy > 0 || (dy == 0 && dx > 0) {
			return r.FocusNext()
		}
		return r.FocusPrev()
	}

	nextIdx := spatialFindNext(r.focusables, r.focusIdx, dx, dy, true)
	if nextIdx >= 0 {
		return r.SetFocusIndex(nextIdx)
	}
	return false
}

// Activate triggers the currently focused widget (clicks a Button, flips a Toggle, opens a Dropdown/MenuButton, or begins text entry on a TextField/TextArea).
func (r *Root) Activate() bool {
	if r.popupOpen() {
		return r.popup.handleAction(NavConfirm)
	}
	if r.colorPopupOpen() {
		p := r.colorPopup.Picker()
		if p.editingHex {
			p.commitHexEdit()
		} else {
			p.cyclePart(1)
		}
		return true
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.HandleAction(NavConfirm)
	}
	r.syncFocusables()
	if r.dragState.Active() && r.dragMode == dragModeGamepad {
		return r.confirmGamepadDrag()
	}
	if !r.hasFocus || r.focused == nil {
		return false
	}
	if tf, ok := r.focused.(textInputWidget); ok {
		if tf.isDisabled() {
			return false
		}
		if !tf.isReadonly() && r.shouldOpenOnScreenKeyboard() {
			if !r.openSystemKeyboard(tf) {
				r.openOSKFor(tf)
			}
			return true
		}
		r.focusNativeInput()
		return true
	}
	if src := widgetDragSource(r.focused); src != nil && src.hasData() {
		return r.beginGamepadDrag(r.focused, src)
	}
	var ownerSL *ScrollList
	ownerIdx := -1
	if r.Child != nil {
		if sl := findScrollListFor(r.Child, r.focused); sl != nil && Widget(sl) != r.focused {
			if slotIdx, ok := sl.slotForWidget(r.focused); ok {
				ownerSL = sl
				ownerIdx = sl.active[slotIdx].logicalIdx
				sl.focusedIndex = ownerIdx
				sl.hasFocusedIdx = true
			}
		}
	}
	activated := activateWidget(r.focused)
	if ownerSL != nil && !ownerSL.Disabled && ownerIdx >= 0 && ownerIdx < ownerSL.ItemCount {
		if ownerSL.OnSelect != nil && ownerSL.Select(ownerIdx) {
			activated = true
		}
	}
	return activated
}

func activateWidget(w Widget) bool {
	switch v := w.(type) {
	case *Button:
		if v.Disabled {
			return false
		}
		if v.OnClick != nil {
			v.OnClick()
		}
		return true
	case *RichLabel:
		if len(v.Links) == 0 {
			return false
		}
		idx := v.focusedLinkIndex()
		v.FocusedLink = idx
		v.Activate(idx)
		return true
	case *TouchButton:
		if v.Disabled {
			return false
		}
		if v.OnClick != nil {
			v.OnClick()
		}
		return true
	case *Toggle:
		if v.Disabled {
			return false
		}
		v.Checked = !v.Checked
		if v.OnChange != nil {
			v.OnChange(v.Checked)
		}
		return true
	case *List:
		if v.Disabled || len(v.Items) == 0 {
			return false
		}
		idx := v.Selected
		if idx < 0 || idx >= len(v.Items) {
			idx = 0
		}
		return v.Select(idx)
	case *ScrollList:
		if v.Disabled || v.ItemCount <= 0 {
			return false
		}
		idx := v.FocusedIndex()
		if idx < 0 {
			idx = v.Selected
		}
		if idx < 0 || idx >= v.ItemCount {
			idx = 0
		}
		v.focusedIndex = idx
		v.hasFocusedIdx = true
		return v.Select(idx)
	case *Dropdown:
		return v.toggleOpen()
	case *MenuButton:
		return v.toggleOpen()
	case *Custom:
		if v.Disabled || v.Impl == nil {
			return false
		}
		if nh, ok := v.Impl.(NavHandler); ok {
			return nh.OnNav(NavConfirm)
		}
		return false
	case *SubViewport3D:
		if v.Disabled {
			return false
		}
		return v.OnNav(NavConfirm)
	case *Tree:
		return v.activateFocused()
	case *SpinBox:
		if v.Disabled {
			return false
		}
		if v.editing {
			v.commitEdit()
			return true
		}
		if v.IsEditable() {
			v.editing = true
			v.editBuf = strconv.FormatFloat(v.clampedValue(), 'f', v.effectivePrecision(), 64)
			return true
		}
		return false
	case *ColorPicker:
		if v.Disabled {
			return false
		}
		if v.editingHex {
			v.commitHexEdit()
			return true
		}
		v.cyclePart(1)
		return true
	case *ColorButton:
		return v.toggleOpen()
	default:
		return false
	}
}

func (r *Root) tryCustomNav(action NavAction) bool {
	if r == nil {
		return false
	}
	r.syncFocusables()
	if !r.hasFocus || r.focused == nil {
		return false
	}
	if vp, ok := r.focused.(*SubViewport3D); ok {
		if vp.Disabled {
			return false
		}
		return vp.OnNav(action)
	}
	c, ok := r.focused.(*Custom)
	if !ok || c.Disabled || c.Impl == nil {
		return false
	}
	if nh, ok := c.Impl.(NavHandler); ok {
		return nh.OnNav(action)
	}
	return false
}

// Adjust steps the currently focused adjustable widget by delta steps (e.g. -1 or +1).
// For a Slider, Value moves by delta * step within [Min, Max]. For a Toggle, delta > 0 checks it and delta < 0 unchecks it.
// For a List, Selected steps by delta clamped to the available items.
func (r *Root) Adjust(delta float32) bool {
	if r.colorPopupOpen() {
		if delta == 0 {
			return false
		}
		return r.colorPopup.Picker().adjustActive(delta, 0, false)
	}
	r.syncFocusables()
	if !r.hasFocus || r.focused == nil || delta == 0 {
		return false
	}
	switch v := r.focused.(type) {
	case *Slider:
		if v.Disabled {
			return false
		}
		step := v.effectiveStep()
		v.SetValue(v.Value + float32(delta*step))
		return true
	case *SplitContainer:
		return v.StepSplit(delta)
	case *SpinBox:
		if v.Disabled {
			return false
		}
		v.StepBy(float64(delta))
		return true
	case *Tree:
		if v.Disabled {
			return false
		}
		step := int(delta)
		if step == 0 {
			if delta > 0 {
				step = 1
			} else {
				step = -1
			}
		}
		return v.stepFocus(0, step)
	case *ColorPicker:
		if v.Disabled {
			return false
		}
		return v.adjustActive(delta, 0, false)
	case *Toggle:
		if v.Disabled {
			return false
		}
		want := delta > 0
		if v.Checked != want {
			v.Checked = want
			if v.OnChange != nil {
				v.OnChange(want)
			}
		}
		return true
	case *List:
		if v.Disabled || len(v.Items) == 0 {
			return false
		}
		step := int(delta)
		if step == 0 {
			if delta > 0 {
				step = 1
			} else {
				step = -1
			}
		}
		return v.Select(v.Selected + step)
	case *ScrollList:
		if v.Disabled || v.ItemCount <= 0 {
			return false
		}
		step := int(delta)
		if step == 0 {
			if delta > 0 {
				step = 1
			} else {
				step = -1
			}
		}
		cur := v.FocusedIndex()
		if cur < 0 {
			cur = v.Selected
		}
		if cur < 0 {
			cur = 0
		}
		next := cur + step
		if v.Loop {
			next = modInt(next, v.ItemCount)
		} else {
			if next < 0 {
				next = 0
			}
			if next >= v.ItemCount {
				next = v.ItemCount - 1
			}
		}
		v.SetFocusedIndex(next)
		return v.Select(v.FocusedIndex())
	default:
		return false
	}
}

// OnKeyDown handles keyboard navigation, activation, text entry, and slider adjustment.
// Returns true if the event was consumed by the UI.
func (r *Root) OnKeyDown(ev core.KeyEvent) bool {
	if r.popupOpen() {
		handled := r.popup.onKeyDown(ev)
		return handled || r.popup.opts.Modal
	}
	if r.colorPopupOpen() {
		p := r.colorPopup.Picker()
		key := strings.ToLower(strings.TrimSpace(ev.Key))
		if (key == "escape" || key == "esc") && !p.editingHex {
			r.closeColorPopup()
			return true
		}
		if p.handleKeyDown(ev) {
			return true
		}
		return true
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.OnKeyDown(ev)
	}
	r.syncFocusables()
	key := strings.ToLower(strings.TrimSpace(ev.Key))
	if key == "contextmenu" || key == "apps" || (key == "f10" && ev.Modifiers.Shift) {
		if r.hasFocus && r.focused != nil {
			wb := r.widgetWindowBounds(r.focused.Bounds())
			center := core.Point{X: wb.Origin.X + core.Points(float32(wb.Size.Width)/2), Y: wb.Origin.Y + core.Points(float32(wb.Size.Height)/2)}
			if r.OnContextMenu(center) {
				return true
			}
		}
	}
	if r.hasFocus {
		if rl, ok := r.focused.(*RichLabel); ok && rl.Selectable {
			mod := ev.Modifiers.Control || ev.Modifiers.Platform
			if mod {
				switch keyname.Latin(ev) {
				case "c":
					return rl.Copy(r.inputScope())
				case "a":
					rl.SelectAll()
					return true
				}
			}
			if (key == "escape" || key == "esc") && rl.hasSel {
				rl.ClearSelection()
				return true
			}
		}
		if tf, ok := r.focused.(textInputWidget); ok && !tf.isDisabled() {
			switch key {
			case "tab":
				if ev.Modifiers.Shift {
					return r.FocusPrev()
				}
				return r.FocusNext()
			case "escape", "esc":
				r.DismissKeyboard()
				return true
			default:
				if handleTextWidgetKeyDown(tf, ev, r.inputScope()) {
					return true
				}
			}
		}
		if sb, ok := r.focused.(*SpinBox); ok && !sb.Disabled {
			if key == "tab" {
				if ev.Modifiers.Shift {
					return r.FocusPrev()
				}
				return r.FocusNext()
			}
			if sb.handleKeyDown(ev) {
				return true
			}
		}
		if cp, ok := r.focused.(*ColorPicker); ok && !cp.Disabled {
			if key == "tab" {
				if ev.Modifiers.Shift {
					return r.FocusPrev()
				}
				return r.FocusNext()
			}
			if cp.handleKeyDown(ev) {
				return true
			}
		}
	}
	switch key {
	case "tab":
		if ev.Modifiers.Shift {
			return r.FocusPrev()
		}
		return r.FocusNext()
	case "up", "arrowup":
		if r.tryCustomNav(NavUp) {
			return true
		}
		if sc, ok := r.focused.(*SplitContainer); ok && r.hasFocus && sc.Orientation == SplitVertical && sc.IsDraggable() {
			return sc.StepSplit(-1)
		}
		return r.MoveFocus(0, -1)
	case "down", "arrowdown":
		if r.tryCustomNav(NavDown) {
			return true
		}
		if sc, ok := r.focused.(*SplitContainer); ok && r.hasFocus && sc.Orientation == SplitVertical && sc.IsDraggable() {
			return sc.StepSplit(1)
		}
		return r.MoveFocus(0, 1)
	case "left", "arrowleft":
		if r.tryCustomNav(NavLeft) {
			return true
		}
		if r.hasFocus {
			switch w := r.focused.(type) {
			case *Slider:
				return r.Adjust(-1)
			case *SplitContainer:
				if w.Orientation == SplitHorizontal && w.IsDraggable() {
					return w.StepSplit(-1)
				}
			}
		}
		return r.MoveFocus(-1, 0)
	case "right", "arrowright":
		if r.tryCustomNav(NavRight) {
			return true
		}
		if r.hasFocus {
			switch w := r.focused.(type) {
			case *Slider:
				return r.Adjust(1)
			case *SplitContainer:
				if w.Orientation == SplitHorizontal && w.IsDraggable() {
					return w.StepSplit(1)
				}
			}
		}
		return r.MoveFocus(1, 0)
	case "escape", "esc":
		if r.CancelDrag() {
			return true
		}
		return r.tryCustomNav(NavBack)
	case "home":
		if s, ok := r.focused.(*Slider); ok && r.hasFocus && !s.Disabled {
			minV, _ := s.boundsRange()
			s.SetValue(minV)
			return true
		}
		if sc, ok := r.focused.(*SplitContainer); ok && r.hasFocus && sc.IsDraggable() {
			sc.SetSplitRatio(0)
			return true
		}
		if tr, ok := r.focused.(*Tree); ok && r.hasFocus && !tr.Disabled {
			return tr.jumpEdge(false)
		}
		if len(r.focusables) > 0 {
			return r.SetFocusIndex(0)
		}
		return false
	case "end":
		if s, ok := r.focused.(*Slider); ok && r.hasFocus && !s.Disabled {
			_, maxV := s.boundsRange()
			s.SetValue(maxV)
			return true
		}
		if sc, ok := r.focused.(*SplitContainer); ok && r.hasFocus && sc.IsDraggable() {
			sc.SetSplitRatio(1)
			return true
		}
		if tr, ok := r.focused.(*Tree); ok && r.hasFocus && !tr.Disabled {
			return tr.jumpEdge(true)
		}
		if len(r.focusables) > 0 {
			return r.SetFocusIndex(len(r.focusables) - 1)
		}
		return false
	case "enter", "return", "space", " ":
		return r.Activate()
	case "[", "pageup":
		if key == "pageup" && r.hasFocus {
			if tr, ok := r.focused.(*Tree); ok && !tr.Disabled {
				return tr.pageStep(-1)
			}
		}
		if r.tryCustomNav(NavPrevTab) {
			return true
		}
		if r.hasFocus {
			if cp, ok := r.focused.(*ColorPicker); ok && !cp.Disabled {
				cp.cyclePart(-1)
				return true
			}
		}
		return r.handleTabAction(NavPrevTab)
	case "]", "pagedown":
		if key == "pagedown" && r.hasFocus {
			if tr, ok := r.focused.(*Tree); ok && !tr.Disabled {
				return tr.pageStep(1)
			}
		}
		if r.tryCustomNav(NavNextTab) {
			return true
		}
		if r.hasFocus {
			if cp, ok := r.focused.(*ColorPicker); ok && !cp.Disabled {
				cp.cyclePart(1)
				return true
			}
		}
		return r.handleTabAction(NavNextTab)
	case "+", "=":
		if vp, ok := r.focused.(*SubViewport3D); ok && r.hasFocus && !vp.Disabled {
			return vp.OnNav(NavNextTab)
		}
		return false
	case "-":
		if vp, ok := r.focused.(*SubViewport3D); ok && r.hasFocus && !vp.Disabled {
			return vp.OnNav(NavPrevTab)
		}
		return false
	default:
		return false
	}
}

func (r *Root) mapPoint(p core.Point) (core.Point, bool) {
	if shiftY := r.KeyboardOffset(); shiftY > 0 {
		p.Y += shiftY
	}
	vp, ok := p, true
	if r.Viewport != nil {
		vp, ok = r.Viewport.WindowToVirtual(p)
	}
	// The root's layout origin is a virtual-canvas offset, so subtract it after
	// converting the window point into virtual points. The converted point is
	// returned even when it falls outside the viewport, so an active drag keeps
	// tracking along the axis that stayed in bounds.
	return core.Point{X: vp.X - r.bounds.Origin.X, Y: vp.Y - r.bounds.Origin.Y}, ok
}

func clearListHover(w Widget) {
	if l, ok := w.(*List); ok {
		l.hoveredOne = 0
	}
	if rl, ok := w.(*RichLabel); ok {
		rl.setHoveredLink(-1)
	}
	if tr, ok := w.(*Tree); ok {
		tr.setHoveredRow(-1)
	}
	if sb, ok := w.(*SpinBox); ok {
		sb.hoveredPart = spinPartNone
	}
}

func clearListPress(w Widget) {
	if l, ok := w.(*List); ok {
		l.pressedOne = 0
	}
	if rl, ok := w.(*RichLabel); ok {
		rl.pressedLinkOne = 0
	}
	if tr, ok := w.(*Tree); ok {
		tr.clearPressedRow()
	}
	if sb, ok := w.(*SpinBox); ok {
		sb.pressedPart = spinPartNone
	}
}

func (r *Root) clearHover() {
	if r == nil {
		return
	}
	clearListHover(r.hovered)
	r.hovered = nil
	if r.tooltipSource == tooltipSourcePointer {
		r.DismissTooltip()
	}
}

func (r *Root) cancelCustomTarget(target *Custom) {
	if r == nil || target == nil || target.Impl == nil {
		return
	}
	if ph, ok := target.Impl.(PointerHandler); ok {
		ph.OnPointer(PointerEvent{Kind: PointerCancel, Position: r.lastCustomLocal})
	}
}

func (r *Root) cancelCustomPointer() {
	if r == nil {
		return
	}
	target := r.capturedCustom
	if target == nil {
		if c, ok := r.pressed.(*Custom); ok {
			target = c
		}
	}
	r.capturedCustom = nil
	r.cancelCustomTarget(target)

	vp := r.capturedViewport
	if vp == nil {
		if v, ok := r.pressed.(*SubViewport3D); ok {
			vp = v
		}
	}
	r.capturedViewport = nil
	if vp != nil {
		vp.OnPointer(PointerEvent{Kind: PointerCancel, Position: r.lastViewportLocal})
	}
}

func (r *Root) clearSelectingRich() {
	if r == nil || r.selectingRich == nil {
		return
	}
	r.selectingRich.selecting = false
	r.selectingRich = nil
}

func (r *Root) clearPointerState() {
	if r == nil {
		return
	}
	r.cancelCustomPointer()
	clearListHover(r.hovered)
	clearListPress(r.pressed)
	r.hovered = nil
	r.pressed = nil
	r.dragging = nil
	if r.splitDrag != nil {
		r.splitDrag.cancelDrag()
		r.splitDrag = nil
	}
	if r.colorDrag != nil {
		r.colorDrag.cancelDrag()
		r.colorDrag = nil
	}
	r.clearSelectingRich()
	if r.scrollDrag != nil {
		r.scrollDrag.cancelDrag()
		r.scrollDrag = nil
	}
	if r.scrollBoxDrag != nil {
		r.scrollBoxDrag.cancelDrag()
		r.scrollBoxDrag = nil
	}
	if r.dragMode == dragModePointer {
		if r.dragState.Active() {
			r.cancelActiveDrag(false)
		} else {
			r.clearPendingDrag()
		}
	}
}

// OnPointerCancel cancels any active pointer press, slider or scroll drag, drag-and-drop operation, or captured custom widget interaction.
// Returns true if an active interaction was cancelled.
func (r *Root) OnPointerCancel() bool {
	if r == nil {
		return false
	}
	hadDrag := r.dragState.Active() || r.dragState.Pending()
	had := r.pressed != nil || r.dragging != nil || r.splitDrag != nil || r.colorDrag != nil || r.selectingRich != nil || r.scrollDrag != nil || r.scrollBoxDrag != nil || r.capturedCustom != nil || r.capturedViewport != nil || r.hasActiveTouch || hadDrag
	r.hasActiveTouch = false
	r.touchLongPressed = false
	r.touchLongPressChecked = false
	r.touchMoved = false
	r.touchElapsed = 0
	if r.tooltipSource == tooltipSourcePointer || r.tooltipSource == tooltipSourceTouch {
		r.DismissTooltip()
	}
	if r.dragState.Active() {
		r.cancelActiveDrag(true)
	} else if r.dragState.Pending() {
		r.clearPendingDrag()
	}
	r.clearPointerState()
	return had
}

// HitTest returns the topmost enabled, focusable widget containing p, or nil.
// When Viewport is set, p is mapped from window coordinates into virtual coordinates and points inside letterbox bars return nil.
func (r *Root) HitTest(p core.Point) Widget {
	r.syncFocusables()
	vp, ok := r.mapPoint(p)
	if !ok {
		return nil
	}
	return r.hitTest(vp)
}

type passHit struct {
	widget Widget
	local  core.Point
}

func (r *Root) hitTest(p core.Point) Widget {
	w, _, pass := r.hitTestWithPass(p)
	if w != nil {
		return w
	}
	if len(pass) > 0 {
		return pass[0].widget
	}
	return nil
}

func (r *Root) hitTestAt(p core.Point) (Widget, core.Point) {
	if r.Child == nil {
		return nil, core.Point{}
	}
	return hitTestWidget(r.Child, p)
}

func (r *Root) hitTestWithPass(p core.Point) (Widget, core.Point, []passHit) {
	if r.Child == nil {
		return nil, core.Point{}, nil
	}
	var pass []passHit
	hit, pt := hitTestCollect(r.Child, p, &pass)
	return hit, pt, pass
}

func hitTestWidget(w Widget, p core.Point) (Widget, core.Point) {
	return hitTestCollect(w, p, nil)
}

func hitTestCollect(w Widget, p core.Point, pass *[]passHit) (Widget, core.Point) {
	if w == nil || w.spec().Hidden || !isFinitePoint(p) {
		return nil, core.Point{}
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return nil, core.Point{}
		}
		local = inv
	}
	children := w.childWidgets()
	skipChildren := false
	if cl, ok := w.(childClipper); ok {
		if cb, cr, want := cl.childClipBounds(); want && !pointInClipBounds(cb, cr, local) {
			skipChildren = true
		}
	}
	if !skipChildren {
		for i := len(children) - 1; i >= 0; i-- {
			if hit, pt := hitTestCollect(children[i], local, pass); hit != nil {
				return hit, pt
			}
		}
	}
	eff := EffectivePointerFilter(w)
	if eff == PointerIgnore {
		return nil, core.Point{}
	}
	matched := false
	if ht, ok := w.(customHitTestWidget); ok {
		matched = ht.hitTestPoint(local)
	} else {
		b := w.Bounds()
		matched = b.Size.Width > 0 && b.Size.Height > 0 && b.Contains(local)
	}
	if !matched {
		return nil, core.Point{}
	}
	if eff == PointerPass {
		if pass != nil {
			*pass = append(*pass, passHit{widget: w, local: local})
		}
		return nil, core.Point{}
	}
	return w, local
}

func dispatchPassPointer(pass []passHit, kind PointerKind) {
	for _, ph := range pass {
		if c, ok := ph.widget.(*Custom); ok && !c.Disabled && c.Impl != nil {
			if handler, isPH := c.Impl.(PointerHandler); isPH {
				handler.OnPointer(PointerEvent{Kind: kind, Position: c.localPoint(ph.local)})
			}
		} else if vp, ok := ph.widget.(*SubViewport3D); ok && !vp.Disabled {
			vp.OnPointer(PointerEvent{Kind: kind, Position: vp.localPoint(ph.local)})
		}
	}
}

func mapPointToWidget(root, target Widget, p core.Point) (core.Point, bool) {
	if root == nil || target == nil {
		return core.Point{}, false
	}
	local := p
	if tr := WidgetTransform(root); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(root.Bounds(), p)
		if !ok {
			return core.Point{}, false
		}
		local = inv
	}
	if root == target {
		return local, true
	}
	for _, c := range root.childWidgets() {
		if pt, ok := mapPointToWidget(c, target, local); ok {
			return pt, true
		}
	}
	return core.Point{}, false
}

// OnPointerMove updates hover state and smoothly drags any active Slider.
// Returns true if the pointer is over an interactive widget or dragging a Slider.
func (r *Root) OnPointerMove(p core.Point) bool {
	if r.popupOpen() {
		handled := r.popup.onPointerMove(p)
		return handled || r.popup.opts.Modal
	}
	if r.colorPopupOpen() {
		picker := r.colorPopup.Picker()
		if r.colorDrag == picker {
			picker.updateDrag(p)
			return true
		}
		return r.colorPopupBounds.Contains(p)
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.OnPointerMove(p)
	}
	r.syncFocusables()
	vp, ok := r.mapPoint(p)
	if r.handlePointerDragMove(p, vp, ok) {
		return true
	}
	if r.dragging != nil {
		r.hovered = r.dragging
		if pt, mapped := mapPointToWidget(r.Child, r.dragging, vp); mapped {
			r.dragging.setFromX(float32(pt.X))
		}
		return true
	}
	if r.splitDrag != nil {
		r.hovered = r.splitDrag
		if pt, mapped := mapPointToWidget(r.Child, r.splitDrag, vp); mapped {
			r.splitDrag.updateDrag(pt)
		}
		return true
	}
	if r.colorDrag != nil {
		r.hovered = r.colorDrag
		if pt, mapped := mapPointToWidget(r.Child, r.colorDrag, vp); mapped {
			r.colorDrag.updateDrag(pt)
		}
		return true
	}
	if r.selectingRich != nil {
		r.hovered = r.selectingRich
		if pt, mapped := mapPointToWidget(r.Child, r.selectingRich, vp); mapped {
			r.selectingRich.updateSelectionDrag(pt)
		}
		return true
	}
	if r.capturedCustom != nil {
		r.hovered = r.capturedCustom
		if pt, mapped := mapPointToWidget(r.Child, r.capturedCustom, vp); mapped {
			local := r.capturedCustom.localPoint(pt)
			r.lastCustomLocal = local
			if ph, ok := r.capturedCustom.Impl.(PointerHandler); ok && !r.capturedCustom.Disabled {
				ph.OnPointer(PointerEvent{Kind: PointerMove, Position: local})
			}
		}
		return true
	}
	if r.capturedViewport != nil {
		r.hovered = r.capturedViewport
		if pt, mapped := mapPointToWidget(r.Child, r.capturedViewport, vp); mapped {
			local := r.capturedViewport.localPoint(pt)
			r.lastViewportLocal = local
			if !r.capturedViewport.Disabled {
				r.capturedViewport.OnPointer(PointerEvent{Kind: PointerMove, Position: local})
			}
		}
		return true
	}
	if r.scrollDrag != nil {
		if pt, mapped := mapPointToWidget(r.Child, r.scrollDrag, vp); mapped {
			if r.scrollDrag.updateDrag(pt) {
				clearListPress(r.pressed)
				r.pressed = nil
				r.hovered = r.scrollDrag
				return true
			}
		}
	}
	if r.scrollBoxDrag != nil {
		if pt, mapped := mapPointToWidget(r.Child, r.scrollBoxDrag, vp); mapped {
			if r.scrollBoxDrag.updateDrag(pt) {
				clearListPress(r.pressed)
				r.pressed = nil
				r.hovered = r.scrollBoxDrag
				return true
			}
		}
	}
	if !ok {
		clearListHover(r.hovered)
		r.hovered = nil
		r.updatePointerTooltip(p, vp, false)
		return false
	}
	r.updatePointerTooltip(p, vp, true)
	hit, localPt, pass := r.hitTestWithPass(vp)
	dispatchPassPointer(pass, PointerMove)
	hovered := hit
	if hovered == nil && len(pass) > 0 {
		hovered = pass[0].widget
	}
	if r.hovered != hovered {
		clearListHover(r.hovered)
	}
	r.hovered = hovered
	if hit == nil {
		return false
	}
	if l, isList := hit.(*List); isList {
		if idx := l.ItemAt(localPt); idx >= 0 {
			l.hoveredOne = idx + 1
		} else {
			l.hoveredOne = 0
		}
	}
	if rl, isRich := hit.(*RichLabel); isRich {
		rl.setHoveredLink(rl.LinkAt(localPt))
	}
	if tr, isTree := hit.(*Tree); isTree {
		idx, _ := tr.rowIndexAt(localPt)
		tr.setHoveredRow(idx)
	}
	if sb, isSpin := hit.(*SpinBox); isSpin {
		sb.handlePointerMove(localPt)
	}
	if c, isCustom := hit.(*Custom); isCustom && !c.Disabled && c.Impl != nil {
		if ph, ok := c.Impl.(PointerHandler); ok {
			local := c.localPoint(localPt)
			r.lastCustomLocal = local
			ph.OnPointer(PointerEvent{Kind: PointerMove, Position: local})
		}
	}
	if sv, isVP := hit.(*SubViewport3D); isVP && !sv.Disabled {
		local := sv.localPoint(localPt)
		r.lastViewportLocal = local
		sv.OnPointer(PointerEvent{Kind: PointerMove, Position: local})
	}
	return true
}

// OnPointerDown focuses and presses the interactive widget under p, beginning a drag if it is a Slider.
// Returns true if an interactive widget was hit.
func (r *Root) OnPointerDown(p core.Point) bool {
	if r.popupOpen() {
		if r.popup.onPointerDown(p) {
			return true
		}
		modal := r.popup.opts.Modal
		r.closeLocalPopup()
		if modal {
			return true
		}
	}
	if r.colorPopupOpen() {
		picker := r.colorPopup.Picker()
		if r.colorPopupBounds.Contains(p) {
			if picker.beginPointer(p) {
				r.colorDrag = picker
			}
			return true
		}
		r.closeColorPopup()
		return true
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.OnPointerDown(p)
	}
	r.syncFocusables()
	r.DismissTooltip()
	if r.dragState.Active() && r.dragMode == dragModeGamepad {
		r.cancelActiveDrag(false)
	}
	vp, ok := r.mapPoint(p)
	r.cancelCustomPointer()
	clearListPress(r.pressed)
	r.clearSelectingRich()
	if r.splitDrag != nil {
		r.splitDrag.cancelDrag()
		r.splitDrag = nil
	}
	if r.colorDrag != nil {
		r.colorDrag.cancelDrag()
		r.colorDrag = nil
	}
	if r.scrollDrag != nil {
		r.scrollDrag.cancelDrag()
		r.scrollDrag = nil
	}
	if r.scrollBoxDrag != nil {
		r.scrollBoxDrag.cancelDrag()
		r.scrollBoxDrag = nil
	}
	if r.dragMode == dragModePointer {
		r.clearPendingDrag()
	}
	if !ok {
		clearListHover(r.hovered)
		r.hovered = nil
		r.pressed = nil
		r.dragging = nil
		if r.isFocusedTextOrInlineEdit() {
			r.ClearFocus()
		}
		return false
	}
	r.tryBeginPointerDrag(p, vp)
	hit, localPt, pass := r.hitTestWithPass(vp)
	dispatchPassPointer(pass, PointerDown)
	var sl *ScrollList
	var slLocal core.Point
	var sc *Scroll
	var scLocal core.Point
	if r.Child != nil {
		sl, slLocal = scrollListAt(r.Child, vp)
		sc, scLocal = scrollAt(r.Child, vp)
	}
	// Pick whichever scroll container is deeper in the tree when both match.
	if sl != nil && sc != nil {
		if widgetContainsTarget(sc, sl) {
			sc = nil
		} else if widgetContainsTarget(sl, sc) {
			sl = nil
		}
	}
	// Do not intercept hits on unrelated widgets layered above the scroll container.
	if sl != nil && hit != nil && hit != Widget(sl) && !widgetContainsTarget(sl, hit) {
		sl = nil
	}
	if sc != nil && hit != nil && hit != Widget(sc) && !widgetContainsTarget(sc, hit) {
		sc = nil
	}
	if sl != nil {
		sl.attachedRoot = r
		if _, isSlider := hit.(*Slider); !isSlider {
			sl.beginDrag(slLocal)
			r.scrollDrag = sl
		}
		if hit == nil && EffectivePointerFilter(sl) != PointerPass {
			hit = sl
			localPt = slLocal
		}
	} else if sc != nil {
		if _, isSlider := hit.(*Slider); !isSlider {
			sc.beginDrag(scLocal)
			r.scrollBoxDrag = sc
		}
		if hit == nil && sc.focusable() && EffectivePointerFilter(sc) != PointerPass {
			hit = sc
			localPt = scLocal
		}
	}
	hovered := hit
	if hovered == nil && len(pass) > 0 {
		hovered = pass[0].widget
	}
	if r.hovered != hovered {
		clearListHover(r.hovered)
	}
	r.hovered = hovered
	r.pressed = hit
	r.dragging = nil
	if hit == nil {
		if r.isFocusedTextOrInlineEdit() {
			r.ClearFocus()
		}
		return sc != nil && EffectivePointerFilter(sc) != PointerPass
	}
	if c, isCustom := hit.(*Custom); isCustom && !c.Disabled && c.Impl != nil {
		if ph, isPH := c.Impl.(PointerHandler); isPH {
			local := c.localPoint(localPt)
			r.lastCustomLocal = local
			if ph.OnPointer(PointerEvent{Kind: PointerDown, Position: local}) {
				r.capturedCustom = c
				if r.scrollDrag != nil {
					r.scrollDrag.cancelDrag()
					r.scrollDrag = nil
				}
				if r.scrollBoxDrag != nil {
					r.scrollBoxDrag.cancelDrag()
					r.scrollBoxDrag = nil
				}
			} else if !c.focusable() && c.PointerFilter != PointerStop && !r.hasPointerDrag() && sl == nil && sc == nil {
				r.hovered = nil
				r.pressed = nil
				return false
			}
		}
	}
	if sv, isVP := hit.(*SubViewport3D); isVP && !sv.Disabled {
		local := sv.localPoint(localPt)
		r.lastViewportLocal = local
		if sv.OnPointer(PointerEvent{Kind: PointerDown, Position: local}) {
			r.capturedViewport = sv
			if r.scrollDrag != nil {
				r.scrollDrag.cancelDrag()
				r.scrollDrag = nil
			}
			if r.scrollBoxDrag != nil {
				r.scrollBoxDrag.cancelDrag()
				r.scrollBoxDrag = nil
			}
		} else if !sv.focusable() && sv.PointerFilter != PointerStop && !r.hasPointerDrag() && sl == nil && sc == nil {
			r.hovered = nil
			r.pressed = nil
			return false
		}
	}
	if hit == sl {
		if idx := sl.ItemAt(slLocal); idx >= 0 {
			sl.focusedIndex = idx
			sl.hasFocusedIdx = true
		}
	}
	r.focusFromPointer = true
	r.SetFocus(hit)
	r.focusFromPointer = false
	switch w := hit.(type) {
	case *Slider:
		r.dragging = w
		w.setFromX(float32(localPt.X))
	case *SplitContainer:
		if w.beginDrag(localPt) {
			r.splitDrag = w
			if r.scrollDrag != nil {
				r.scrollDrag.cancelDrag()
				r.scrollDrag = nil
			}
			if r.scrollBoxDrag != nil {
				r.scrollBoxDrag.cancelDrag()
				r.scrollBoxDrag = nil
			}
		}
	case *ColorPicker:
		if w.beginPointer(localPt) {
			r.colorDrag = w
			if r.scrollDrag != nil {
				r.scrollDrag.cancelDrag()
				r.scrollDrag = nil
			}
			if r.scrollBoxDrag != nil {
				r.scrollBoxDrag.cancelDrag()
				r.scrollBoxDrag = nil
			}
		}
	case *Tree:
		w.handlePointerDown(localPt)
	case *SpinBox:
		w.handlePointerDown(localPt)
	case *List:
		if idx := w.ItemAt(localPt); idx >= 0 {
			w.hoveredOne = idx + 1
			w.pressedOne = idx + 1
		}
	case *RichLabel:
		linkIdx := w.LinkAt(localPt)
		w.setHoveredLink(linkIdx)
		w.pressedLinkOne = linkIdx + 1
		if linkIdx >= 0 {
			w.FocusedLink = linkIdx
		}
		if w.Selectable {
			w.beginSelectionDrag(localPt)
			r.selectingRich = w
			if r.scrollDrag != nil {
				r.scrollDrag.cancelDrag()
				r.scrollDrag = nil
			}
			if r.scrollBoxDrag != nil {
				r.scrollBoxDrag.cancelDrag()
				r.scrollBoxDrag = nil
			}
		}
	case textInputWidget:
		th := r.themeFor(hit)
		w.placeCaretAt(localPt, &th)
		r.focusNativeInput()
	}
	return true
}

// OnPointerUp finishes any active press or Slider drag, activating a Button, Toggle, or List item when released inside it.
// Returns true if a press or drag was handled.
func (r *Root) OnPointerUp(p core.Point) bool {
	if r.popupOpen() {
		handled := r.popup.onPointerUp(p)
		return handled || r.popup.opts.Modal
	}
	if r.colorPopupOpen() {
		picker := r.colorPopup.Picker()
		if r.colorDrag == picker {
			picker.updateDrag(p)
			picker.cancelDrag()
			r.colorDrag = nil
			return true
		}
		return r.colorPopupBounds.Contains(p)
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.OnPointerUp(p)
	}
	r.syncFocusables()
	vp, ok := r.mapPoint(p)
	if r.handlePointerDragUp(vp, ok) {
		r.cancelCustomPointer()
		r.pressed = nil
		r.dragging = nil
		if r.splitDrag != nil {
			r.splitDrag.cancelDrag()
			r.splitDrag = nil
		}
		if r.colorDrag != nil {
			r.colorDrag.cancelDrag()
			r.colorDrag = nil
		}
		r.clearSelectingRich()
		r.scrollDrag = nil
		r.scrollBoxDrag = nil
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
		} else {
			hit, _, pass := r.hitTestWithPass(vp)
			hovered := hit
			if hovered == nil && len(pass) > 0 {
				hovered = pass[0].widget
			}
			if r.hovered != hovered {
				clearListHover(r.hovered)
			}
			r.hovered = hovered
		}
		return true
	}
	wasPressed := r.pressed
	wasDragging := r.dragging
	wasSplitDrag := r.splitDrag
	wasColorDrag := r.colorDrag
	wasSelectingRich := r.selectingRich
	wasScrollDrag := r.scrollDrag
	wasScrollBoxDrag := r.scrollBoxDrag
	wasCapturedCustom := r.capturedCustom
	wasCapturedViewport := r.capturedViewport
	var pressedListIdx int
	if l, isList := wasPressed.(*List); isList {
		pressedListIdx = l.pressedOne - 1
		l.pressedOne = 0
	}
	pressedRichLink := -1
	if rl, isRich := wasPressed.(*RichLabel); isRich {
		pressedRichLink = rl.pressedLinkOne - 1
		rl.pressedLinkOne = 0
	}
	r.pressed = nil
	r.dragging = nil
	r.splitDrag = nil
	r.colorDrag = nil
	r.selectingRich = nil
	r.scrollDrag = nil
	r.scrollBoxDrag = nil
	r.capturedCustom = nil
	r.capturedViewport = nil

	if wasSplitDrag != nil {
		if pt, mapped := mapPointToWidget(r.Child, wasSplitDrag, vp); mapped {
			wasSplitDrag.updateDrag(pt)
		}
		wasSplitDrag.cancelDrag()
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
		} else {
			hit, _, pass := r.hitTestWithPass(vp)
			hovered := hit
			if hovered == nil && len(pass) > 0 {
				hovered = pass[0].widget
			}
			if r.hovered != hovered {
				clearListHover(r.hovered)
			}
			r.hovered = hovered
		}
		return true
	}

	if wasColorDrag != nil {
		if pt, mapped := mapPointToWidget(r.Child, wasColorDrag, vp); mapped {
			wasColorDrag.updateDrag(pt)
		}
		wasColorDrag.cancelDrag()
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
		} else {
			hit, _, pass := r.hitTestWithPass(vp)
			hovered := hit
			if hovered == nil && len(pass) > 0 {
				hovered = pass[0].widget
			}
			if r.hovered != hovered {
				clearListHover(r.hovered)
			}
			r.hovered = hovered
		}
		return true
	}

	if wasSelectingRich != nil {
		selPt := vp
		if pt, mapped := mapPointToWidget(r.Child, wasSelectingRich, vp); mapped {
			selPt = pt
		}
		dragged := wasSelectingRich.endSelectionDrag(selPt)
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
		} else {
			hit, localPt, pass := r.hitTestWithPass(vp)
			hovered := hit
			if hovered == nil && len(pass) > 0 {
				hovered = pass[0].widget
			}
			if r.hovered != hovered {
				clearListHover(r.hovered)
			}
			r.hovered = hovered
			if rl, isRich := hit.(*RichLabel); isRich {
				linkIdx := rl.LinkAt(localPt)
				rl.setHoveredLink(linkIdx)
				if !dragged && wasPressed == hit && linkIdx >= 0 && linkIdx == pressedRichLink {
					rl.FocusedLink = linkIdx
					rl.Activate(linkIdx)
				}
			}
		}
		return true
	}

	if wasCapturedCustom != nil {
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
		} else {
			hit, _ := r.hitTestAt(vp)
			if r.hovered != hit {
				clearListHover(r.hovered)
			}
			r.hovered = hit
		}
		local := r.lastCustomLocal
		if pt, mapped := mapPointToWidget(r.Child, wasCapturedCustom, vp); mapped {
			local = wasCapturedCustom.localPoint(pt)
		}
		if ph, isPH := wasCapturedCustom.Impl.(PointerHandler); isPH && !wasCapturedCustom.Disabled {
			ph.OnPointer(PointerEvent{Kind: PointerUp, Position: local})
		}
		return true
	}

	if wasCapturedViewport != nil {
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
		} else {
			hit, _ := r.hitTestAt(vp)
			if r.hovered != hit {
				clearListHover(r.hovered)
			}
			r.hovered = hit
		}
		local := r.lastViewportLocal
		if pt, mapped := mapPointToWidget(r.Child, wasCapturedViewport, vp); mapped {
			local = wasCapturedViewport.localPoint(pt)
		}
		if wasCapturedViewport.Disabled {
			wasCapturedViewport.OnPointer(PointerEvent{Kind: PointerCancel, Position: local})
		} else {
			wasCapturedViewport.OnPointer(PointerEvent{Kind: PointerUp, Position: local})
		}
		return true
	}

	if wasScrollDrag != nil {
		slLocal := vp
		if pt, mapped := mapPointToWidget(r.Child, wasScrollDrag, vp); mapped {
			slLocal = pt
		}
		wasDragged, tappedIdx := wasScrollDrag.endDrag(slLocal)
		if wasDragged {
			if c, isCustom := wasPressed.(*Custom); isCustom {
				if ph, isPH := c.Impl.(PointerHandler); isPH && !c.Disabled {
					ph.OnPointer(PointerEvent{Kind: PointerCancel, Position: r.lastCustomLocal})
				}
			}
			if !ok {
				clearListHover(r.hovered)
				r.hovered = nil
			}
			return true
		}
		if ok {
			hit, hitLocal := r.hitTestAt(vp)
			if r.hovered != hit {
				clearListHover(r.hovered)
			}
			r.hovered = hit
			if wasPressed != nil && wasPressed != Widget(wasScrollDrag) && wasPressed == hit {
				if tappedIdx >= 0 && tappedIdx < wasScrollDrag.ItemCount {
					wasScrollDrag.focusedIndex = tappedIdx
					wasScrollDrag.hasFocusedIdx = true
				}
				if c, isCustom := wasPressed.(*Custom); isCustom {
					if ph, isPH := c.Impl.(PointerHandler); isPH && !c.Disabled {
						local := c.localPoint(hitLocal)
						r.lastCustomLocal = local
						ph.OnPointer(PointerEvent{Kind: PointerUp, Position: local})
					}
				} else if rl, isRich := wasPressed.(*RichLabel); isRich {
					if idx := rl.LinkAt(hitLocal); idx >= 0 && idx == pressedRichLink {
						rl.FocusedLink = idx
						rl.Activate(idx)
					}
				} else {
					activateWidget(wasPressed)
				}
				if !wasScrollDrag.Disabled && tappedIdx >= 0 && tappedIdx < wasScrollDrag.ItemCount && wasScrollDrag.OnSelect != nil {
					wasScrollDrag.Select(tappedIdx)
				}
				return true
			}
			if tappedIdx >= 0 && tappedIdx < wasScrollDrag.ItemCount {
				wasScrollDrag.focusedIndex = tappedIdx
				wasScrollDrag.hasFocusedIdx = true
				wasScrollDrag.Select(tappedIdx)
				if c, isCustom := wasPressed.(*Custom); isCustom {
					r.cancelCustomTarget(c)
				}
				return true
			}
		}
		if c, isCustom := wasPressed.(*Custom); isCustom {
			r.cancelCustomTarget(c)
		}
		return true
	}

	if wasScrollBoxDrag != nil {
		scLocal := vp
		if pt, mapped := mapPointToWidget(r.Child, wasScrollBoxDrag, vp); mapped {
			scLocal = pt
		}
		if wasScrollBoxDrag.endDrag(scLocal) {
			if c, isCustom := wasPressed.(*Custom); isCustom {
				r.cancelCustomTarget(c)
			}
			if !ok {
				clearListHover(r.hovered)
				r.hovered = nil
			}
			return true
		}
		if !ok {
			clearListHover(r.hovered)
			r.hovered = nil
			if c, isCustom := wasPressed.(*Custom); isCustom {
				r.cancelCustomTarget(c)
			}
			return true
		}
	}

	if !ok {
		clearListHover(r.hovered)
		r.hovered = nil
		if wasDragging != nil {
			if pt, mapped := mapPointToWidget(r.Child, wasDragging, vp); mapped {
				wasDragging.setFromX(float32(pt.X))
			}
			return true
		}
		if c, isCustom := wasPressed.(*Custom); isCustom {
			r.cancelCustomTarget(c)
		}
		return wasPressed != nil
	}

	hit, localPt, pass := r.hitTestWithPass(vp)
	dispatchPassPointer(pass, PointerUp)
	hovered := hit
	if hovered == nil && len(pass) > 0 {
		hovered = pass[0].widget
	}
	if r.hovered != hovered {
		clearListHover(r.hovered)
	}
	r.hovered = hovered
	if l, isList := hit.(*List); isList {
		if idx := l.ItemAt(localPt); idx >= 0 {
			l.hoveredOne = idx + 1
		} else {
			l.hoveredOne = 0
		}
	}
	if rl, isRich := hit.(*RichLabel); isRich {
		rl.setHoveredLink(rl.LinkAt(localPt))
	}
	if tr, isTree := hit.(*Tree); isTree {
		idx, _ := tr.rowIndexAt(localPt)
		tr.setHoveredRow(idx)
	}
	if sb, isSpin := hit.(*SpinBox); isSpin {
		sb.handlePointerMove(localPt)
	}

	if wasDragging != nil {
		if pt, mapped := mapPointToWidget(r.Child, wasDragging, vp); mapped {
			wasDragging.setFromX(float32(pt.X))
		}
		return true
	}
	if wasPressed != nil && wasPressed == hit {
		if l, isList := wasPressed.(*List); isList {
			if idx := l.ItemAt(localPt); idx >= 0 && (pressedListIdx < 0 || pressedListIdx == idx) {
				l.Select(idx)
				return true
			}
			return true
		}
		if rl, isRich := wasPressed.(*RichLabel); isRich {
			if idx := rl.LinkAt(localPt); idx >= 0 && idx == pressedRichLink {
				rl.FocusedLink = idx
				rl.Activate(idx)
			}
			return true
		}
		if c, isCustom := wasPressed.(*Custom); isCustom {
			if ph, isPH := c.Impl.(PointerHandler); isPH && !c.Disabled {
				local := c.localPoint(localPt)
				r.lastCustomLocal = local
				ph.OnPointer(PointerEvent{Kind: PointerUp, Position: local})
			}
			return true
		}
		if tr, isTree := wasPressed.(*Tree); isTree {
			tr.handlePointerUp(localPt)
			return true
		}
		if sb, isSpin := wasPressed.(*SpinBox); isSpin {
			sb.handlePointerUp(localPt)
			return true
		}
		if _, isCP := wasPressed.(*ColorPicker); isCP {
			return true
		}
		activateWidget(wasPressed)
		return true
	}
	clearListPress(wasPressed)
	if c, isCustom := wasPressed.(*Custom); isCustom {
		r.cancelCustomTarget(c)
	}
	return wasPressed != nil
}

// OnPress handles a core.Canvas PressEvent directly (tapping/clicking a Button, Toggle, Slider, List, or TextField/TextArea, or activating the focused widget on keyboard press).
func (r *Root) OnPress(ev core.PressEvent) bool {
	if r.popupOpen() {
		if r.popup.onPress(ev) {
			return true
		}
		modal := r.popup.opts.Modal
		r.closeLocalPopup()
		if modal {
			return true
		}
	}
	if r.colorPopupOpen() {
		if ev.Keyboard {
			return r.Activate()
		}
		picker := r.colorPopup.Picker()
		if r.colorPopupBounds.Contains(ev.Position) {
			picker.beginPointer(ev.Position)
			picker.cancelDrag()
			return true
		}
		r.closeColorPopup()
		return true
	}
	if r.oskOpen() {
		return r.OnScreenKeyboard.OnPress(ev)
	}
	r.syncFocusables()
	r.DismissTooltip()
	if ev.Keyboard {
		return r.Activate()
	}
	vp, ok := r.mapPoint(ev.Position)
	if !ok {
		if r.isFocusedTextOrInlineEdit() {
			r.ClearFocus()
		}
		return false
	}
	hit, localPt, pass := r.hitTestWithPass(vp)
	dispatchPassPointer(pass, PointerDown)
	dispatchPassPointer(pass, PointerUp)
	var sl *ScrollList
	var slLocal core.Point
	var sc *Scroll
	var scLocal core.Point
	if r.Child != nil {
		sl, slLocal = scrollListAt(r.Child, vp)
		sc, scLocal = scrollAt(r.Child, vp)
	}
	if sl != nil && sc != nil {
		if widgetContainsTarget(sc, sl) {
			sc = nil
		} else if widgetContainsTarget(sl, sc) {
			sl = nil
		}
	}
	if sl != nil && hit != nil && hit != Widget(sl) && !widgetContainsTarget(sl, hit) {
		sl = nil
	}
	if sc != nil && hit != nil && hit != Widget(sc) && !widgetContainsTarget(sc, hit) {
		sc = nil
	}
	if sl != nil {
		sl.attachedRoot = r
	}
	if hit == nil && sl != nil && EffectivePointerFilter(sl) != PointerPass {
		hit = sl
		localPt = slLocal
	} else if hit == nil && sc != nil && sc.focusable() && EffectivePointerFilter(sc) != PointerPass {
		hit = sc
		localPt = scLocal
	}
	if hit == nil {
		if r.isFocusedTextOrInlineEdit() {
			r.ClearFocus()
		}
		if len(pass) > 0 {
			r.hovered = pass[0].widget
		}
		return false
	}
	r.focusFromPointer = true
	r.SetFocus(hit)
	r.focusFromPointer = false
	r.hovered = hit
	switch w := hit.(type) {
	case *Slider:
		w.setFromX(float32(localPt.X))
		return true
	case *Tree:
		w.handlePointerDown(localPt)
		w.handlePointerUp(localPt)
		return true
	case *SpinBox:
		w.handlePointerDown(localPt)
		w.handlePointerUp(localPt)
		return true
	case *ColorPicker:
		w.beginPointer(localPt)
		w.cancelDrag()
		return true
	case *SplitContainer:
		return true
	case *List:
		if idx := w.ItemAt(localPt); idx >= 0 {
			return w.Select(idx)
		}
		return activateWidget(w)
	case *RichLabel:
		if idx := w.LinkAt(localPt); idx >= 0 {
			w.FocusedLink = idx
			w.Activate(idx)
			return true
		}
		return w.Selectable || EffectivePointerFilter(w) == PointerStop
	case *ScrollList:
		if idx := w.ItemAt(localPt); idx >= 0 {
			w.focusedIndex = idx
			w.hasFocusedIdx = true
			return w.Select(idx)
		}
		return activateWidget(w)
	case *Scroll:
		return true
	case textInputWidget:
		th := r.themeFor(hit)
		w.placeCaretAt(localPt, &th)
		r.focusNativeInput()
		return true
	case *Custom:
		if !w.Disabled && w.Impl != nil {
			if ph, isPH := w.Impl.(PointerHandler); isPH {
				local := w.localPoint(localPt)
				r.lastCustomLocal = local
				down := ph.OnPointer(PointerEvent{Kind: PointerDown, Position: local})
				up := ph.OnPointer(PointerEvent{Kind: PointerUp, Position: local})
				if down || up || w.focusable() || w.PointerFilter == PointerStop {
					return true
				}
				r.hovered = nil
				return false
			}
		}
		if w.focusable() || w.PointerFilter == PointerStop {
			return true
		}
		r.hovered = nil
		return false
	case *SubViewport3D:
		if !w.Disabled {
			local := w.localPoint(localPt)
			r.lastViewportLocal = local
			down := w.OnPointer(PointerEvent{Kind: PointerDown, Position: local})
			up := w.OnPointer(PointerEvent{Kind: PointerUp, Position: local})
			if down || up || w.focusable() || w.PointerFilter == PointerStop {
				return true
			}
		}
		if w.focusable() || w.PointerFilter == PointerStop {
			return true
		}
		r.hovered = nil
		return false
	default:
		tappedIdx := -1
		if sl != nil && Widget(sl) != hit {
			tappedIdx = sl.ItemAt(slLocal)
			if tappedIdx >= 0 && tappedIdx < sl.ItemCount {
				sl.focusedIndex = tappedIdx
				sl.hasFocusedIdx = true
			}
		}
		activated := activateWidget(hit)
		if sl != nil && !sl.Disabled && tappedIdx >= 0 && tappedIdx < sl.ItemCount {
			if sl.OnSelect != nil && sl.Select(tappedIdx) {
				activated = true
			}
		}
		return activated || EffectivePointerFilter(hit) == PointerStop
	}
}
