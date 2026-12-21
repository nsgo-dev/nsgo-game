package gamewidget

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// LayerClip is a playable animation clip used for optional layer open and close transitions.
// Both *animclip.Player and *tween.Timeline implement LayerClip.
type LayerClip interface {
	Restart()
	Update(dt time.Duration)
	Done() bool
}

// LayerOptions configures a layer pushed onto a Layers stack.
type LayerOptions struct {
	// Modal blocks pointer, touch, keyboard, gamepad, and navigation input from reaching layers below this one.
	Modal bool
	// Dim fills the full draw bounds behind this layer before drawing its Root (for example core.RGBA(0x000000, 0.5)).
	// Zero or core.Transparent disables dimming.
	Dim core.Color
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling across the full draw
	// bounds behind this layer. When OpenClip/CloseClip or BackdropFade is set, blur radius and opacity
	// animate smoothly on open and close.
	Backdrop *BackdropEffect
	// BackdropFade optionally sets a built-in fade duration for Backdrop when OpenClip or CloseClip is nil.
	// Zero opens and closes immediately unless OpenClip or CloseClip is configured.
	BackdropFade time.Duration
	// CloseOnBack pops this layer when NavBack, Escape, Back, or gamepad East is pressed while it is active.
	CloseOnBack bool
	// CloseOnTapOutside pops this layer when a pointer or touch press lands outside its content bounds.
	CloseOnTapOutside bool
	// OnClose is invoked once after the layer finishes closing (immediately when CloseClip is nil).
	OnClose func()
	// Navigator optionally supplies an existing SpatialNavigator for this layer.
	// When nil, Push creates a new SpatialNavigator attached to the layer's Root.
	Navigator *SpatialNavigator
	// InitialFocus optionally focuses a specific widget when this layer is pushed.
	InitialFocus Widget
	// ContentBounds optionally overrides the window-coordinate rectangle treated as inside the layer
	// for CloseOnTapOutside. When nil, Layers checks the visible widgets of the layer's Root.
	ContentBounds func() core.Bounds
	// OpenClip optionally plays when the layer is pushed. Nil opens immediately.
	OpenClip LayerClip
	// CloseClip optionally plays when the layer closes; the layer stays visible until CloseClip.Done()
	// returns true during Update. Nil closes immediately.
	CloseClip LayerClip
}

// Layer is a handle to a single UI layer inside a Layers stack.
type Layer struct {
	owner     *Layers
	root      *Root
	nav       *SpatialNavigator
	screen    *BuiltScreen
	settings  *SettingsMenu
	popupMenu *popupMenu
	opts      LayerOptions
	base      bool

	restoreTarget *Layer
	savedFocus    Widget

	opening          bool
	closing          bool
	closed           bool
	tooltipLayer     bool
	tooltipOwner     *Root
	backdropElapsed  time.Duration
	closeStartFactor float32
	closeStartSet    bool
}

// Root returns the gameui.Root drawn and interacted with by this layer.
func (layer *Layer) Root() *Root {
	if layer == nil {
		return nil
	}
	return layer.root
}

// Navigator returns the SpatialNavigator attached to this layer.
func (layer *Layer) Navigator() *SpatialNavigator {
	if layer == nil {
		return nil
	}
	return layer.nav
}

// Options returns a copy of the LayerOptions this layer was pushed with.
func (layer *Layer) Options() LayerOptions {
	if layer == nil {
		return LayerOptions{}
	}
	return layer.opts
}

// IsBase reports whether this layer is the base layer passed to NewLayers.
func (layer *Layer) IsBase() bool {
	return layer != nil && layer.base
}

// Closing reports whether this layer is currently playing its CloseClip before removal.
func (layer *Layer) Closing() bool {
	return layer != nil && layer.closing
}

// Closed reports whether this layer has been removed from its Layers stack.
func (layer *Layer) Closed() bool {
	return layer != nil && layer.closed
}

type layerProgressClip interface {
	Progress() float32
}

type layerDurationClip interface {
	Time() time.Duration
	Duration() time.Duration
}

type layerLengthClip interface {
	Time() time.Duration
	Length() time.Duration
}

func clipProgress(c LayerClip) (float32, bool) {
	if c == nil {
		return 1, false
	}
	if c.Done() {
		return 1, true
	}
	if pc, ok := c.(layerProgressClip); ok {
		return clampf(pc.Progress(), 0, 1), true
	}
	if dc, ok := c.(layerDurationClip); ok {
		if dur := dc.Duration(); dur > 0 {
			return clampf(float32(dc.Time())/float32(dur), 0, 1), true
		}
		return 1, true
	}
	if lc, ok := c.(layerLengthClip); ok {
		if dur := lc.Length(); dur > 0 {
			return clampf(float32(lc.Time())/float32(dur), 0, 1), true
		}
		return 1, true
	}
	return 1, false
}

// BackdropFactor returns the current animated intensity in [0, 1] for this layer's Backdrop
// during open and close transitions (1 when steady open, 0 when closed).
func (layer *Layer) BackdropFactor() float32 {
	if layer == nil || layer.closed {
		return 0
	}
	if layer.closing {
		start := layer.closeStartFactor
		if !layer.closeStartSet {
			start = 1
		}
		if start <= 0 {
			return 0
		}
		if layer.opts.CloseClip != nil {
			if p, ok := clipProgress(layer.opts.CloseClip); ok {
				return clampf(start*(1-p), 0, 1)
			}
		}
		if layer.opts.BackdropFade > 0 {
			p := clampf(float32(layer.backdropElapsed)/float32(layer.opts.BackdropFade), 0, 1)
			return clampf(start*(1-p), 0, 1)
		}
		return start
	}
	if layer.opening {
		if layer.opts.OpenClip != nil {
			if p, ok := clipProgress(layer.opts.OpenClip); ok {
				return p
			}
		}
		if layer.opts.BackdropFade > 0 {
			return clampf(float32(layer.backdropElapsed)/float32(layer.opts.BackdropFade), 0, 1)
		}
		return 1
	}
	return 1
}

// MenuBounds returns the laid-out bounds of the root popup panel when this layer was opened with Layers.OpenMenu.
func (layer *Layer) MenuBounds() core.Bounds {
	if layer == nil || layer.popupMenu == nil {
		return core.Bounds{}
	}
	return layer.popupMenu.rootBounds()
}

// SubmenuBounds returns the laid-out bounds of the active submenu panel when a submenu is open on this layer.
func (layer *Layer) SubmenuBounds() core.Bounds {
	if layer == nil || layer.popupMenu == nil {
		return core.Bounds{}
	}
	return layer.popupMenu.submenuBounds()
}

// MenuSheet reports whether this popup menu layer is placed as a bottom sheet.
func (layer *Layer) MenuSheet() bool {
	return layer != nil && layer.popupMenu != nil && layer.popupMenu.isSheet()
}

// MenuSelectedIndex returns the currently highlighted item index in the active popup menu panel, or -1 if none.
func (layer *Layer) MenuSelectedIndex() int {
	if layer == nil || layer.popupMenu == nil {
		return -1
	}
	if p := layer.popupMenu.activePanel(); p != nil {
		return p.selected
	}
	return -1
}

// MenuDepth returns the number of currently open menu panels on this layer (1 for root popup, 2+ when submenus are open, 0 if not a menu layer).
func (layer *Layer) MenuDepth() int {
	if layer == nil || layer.popupMenu == nil || layer.closed {
		return 0
	}
	return len(layer.popupMenu.panels)
}

// MenuItemBounds returns the laid-out rectangle of item index in the active (topmost) menu panel, or zero Bounds if out of range.
func (layer *Layer) MenuItemBounds(index int) core.Bounds {
	if layer == nil || layer.popupMenu == nil {
		return core.Bounds{}
	}
	p := layer.popupMenu.activePanel()
	if p == nil || index < 0 || index >= len(p.itemRects) {
		return core.Bounds{}
	}
	return p.itemRects[index]
}

// Close pops this layer from its Layers stack (or begins its CloseClip if configured).
// Base layers cannot be closed. Calling Close on an already closing or closed layer is a no-op.
func (layer *Layer) Close() bool {
	if layer == nil || layer.owner == nil || layer.base || layer.closed || layer.closing {
		return false
	}
	return layer.owner.closeLayer(layer)
}

func (layer *Layer) layout(bounds core.Bounds) {
	if layer == nil {
		return
	}
	if layer.tooltipLayer {
		if layer.tooltipOwner != nil {
			layer.tooltipOwner.layoutTooltip(bounds, layer.tooltipOwner.lastDrawing)
		}
		return
	}
	if layer.popupMenu != nil {
		layer.popupMenu.layout(bounds)
		return
	}
	if layer.settings != nil {
		layer.settings.Layout(bounds)
		return
	}
	if layer.root != nil {
		layer.root.Layout(bounds)
	}
}

func (layer *Layer) draw(d *core.Drawing, bounds core.Bounds) {
	if layer == nil || d == nil {
		return
	}
	if layer.tooltipLayer {
		if layer.tooltipOwner != nil {
			layer.tooltipOwner.drawTooltipOverlay(d, bounds)
		}
		return
	}
	if layer.opts.Backdrop.Active() {
		factor := layer.BackdropFactor()
		if factor > 0 {
			var th Theme
			if layer.owner != nil {
				th.nativeBackdrop = layer.owner.BackdropOverlay != nil && !layer.owner.BackdropOverlay.Disabled
				th.backdropFallback = layer.owner.BackdropFallback
			}
			scaled := layer.opts.Backdrop.Scaled(factor)
			drawBackdropSurface(d, &th, bounds, CornerRadii{}, &scaled, factor)
		}
	}
	if layer.opts.Dim != 0 && layer.opts.Dim != core.Transparent {
		w := float32(bounds.Size.Width)
		h := float32(bounds.Size.Height)
		if w > 0 && h > 0 {
			d.Save()
			d.SetFillColor(layer.opts.Dim).FillPath(
				rectPath(float32(bounds.Origin.X), float32(bounds.Origin.Y), w, h, 0),
				core.NonZero,
			)
			d.Restore()
		}
	}
	if layer.popupMenu != nil {
		layer.popupMenu.draw(d, bounds)
		return
	}
	if layer.settings != nil {
		layer.settings.Draw(d, bounds)
		return
	}
	if layer.root != nil {
		layer.root.Draw(d, bounds)
	}
}

func (layer *Layer) onPointerMove(p core.Point) bool {
	if layer.popupMenu != nil {
		return layer.popupMenu.onPointerMove(p)
	}
	if layer.settings != nil {
		return layer.settings.OnPointerMove(p)
	}
	if layer.root != nil {
		return layer.root.OnPointerMove(p)
	}
	return false
}

func (layer *Layer) onPointerDown(p core.Point) bool {
	if layer.popupMenu != nil {
		return layer.popupMenu.onPointerDown(p)
	}
	if layer.settings != nil {
		return layer.settings.OnPointerDown(p)
	}
	if layer.root != nil {
		return layer.root.OnPointerDown(p)
	}
	return false
}

func (layer *Layer) onPointerUp(p core.Point) bool {
	if layer.popupMenu != nil {
		return layer.popupMenu.onPointerUp(p)
	}
	if layer.settings != nil {
		return layer.settings.OnPointerUp(p)
	}
	if layer.root != nil {
		return layer.root.OnPointerUp(p)
	}
	return false
}

func (layer *Layer) onPress(ev core.PressEvent) bool {
	if layer.popupMenu != nil {
		return layer.popupMenu.onPress(ev)
	}
	if layer.settings != nil {
		return layer.settings.OnPress(ev)
	}
	if layer.root != nil {
		return layer.root.OnPress(ev)
	}
	return false
}

func (layer *Layer) containsContent(p core.Point) bool {
	if layer == nil {
		return false
	}
	if layer.opts.ContentBounds != nil {
		b := layer.opts.ContentBounds()
		return b.Size.Width > 0 && b.Size.Height > 0 && b.Contains(p)
	}
	if layer.popupMenu != nil {
		return layer.popupMenu.containsPoint(p)
	}
	if layer.root == nil || layer.root.Child == nil {
		return false
	}
	vp, ok := layer.root.mapPoint(p)
	if !ok {
		return false
	}
	return widgetContainsContent(layer.root.Child, vp)
}

func (layer *Layer) hasFocusables() bool {
	if layer == nil || layer.root == nil {
		return false
	}
	layer.root.syncFocusables()
	return len(layer.root.focusables) > 0
}

func widgetContainsContent(w Widget, p core.Point) bool {
	if w == nil || w.spec().Hidden {
		return false
	}
	for _, c := range w.childWidgets() {
		if widgetContainsContent(c, p) {
			return true
		}
	}
	switch v := w.(type) {
	case *Panel:
		if !panelHasVisibleSurface(v) {
			return false
		}
		return boundsContainsNonEmpty(v.Bounds(), p)
	case *VBox:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil {
			return false
		}
		return boundsContainsNonEmpty(v.Bounds(), p)
	case *HBox:
		if v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil {
			return false
		}
		return boundsContainsNonEmpty(v.Bounds(), p)
	case *CustomContainer:
		if v.Draw == nil && v.DrawBackground == nil && v.FrameDrawer == nil && v.NineSlice == nil {
			return false
		}
		return boundsContainsNonEmpty(v.Bounds(), p)
	case *Custom:
		if v.Impl == nil {
			return false
		}
		if v.hitTestPoint(p) {
			return true
		}
		return false
	case *ScreenCanvas:
		if v.Background == 0 || v.Background == core.Transparent {
			return false
		}
		return boundsContainsNonEmpty(v.Bounds(), p)
	case *Spacer:
		return false
	case *ColorRect:
		if v.Color == 0 || v.Color == core.Transparent {
			return false
		}
		return boundsContainsNonEmpty(v.Bounds(), p)
	default:
		if ht, ok := w.(customHitTestWidget); ok && ht.hitTestPoint(p) {
			return true
		}
		return boundsContainsNonEmpty(w.Bounds(), p)
	}
}

func panelHasVisibleSurface(p *Panel) bool {
	if p == nil {
		return false
	}
	if p.DrawBackground != nil || p.FrameDrawer != nil || p.NineSlice != nil || p.Backdrop.Active() {
		return true
	}
	if p.Background != core.Transparent {
		return true
	}
	return p.Border != core.Transparent
}

func boundsContainsNonEmpty(b core.Bounds, p core.Point) bool {
	return b.Size.Width > 0 && b.Size.Height > 0 && b.Contains(p)
}

// Layers manages a stack of gameui.Root layers drawn bottom-to-top with modal input blocking,
// optional dimming, tap-outside and Back dismissal, per-layer SpatialNavigator instances,
// and automatic focus save and restore across push and pop.
type Layers struct {
	// LongPressDuration configures how long a stationary touch must be held in OnTouch + Update
	// before raising OnContextMenu. Zero uses DefaultLongPressDuration (500ms).
	LongPressDuration time.Duration
	// BackdropOverlay optionally receives synced BackdropRegions for all layers on Draw (and SyncBackdrops).
	// When set and not Disabled, native backdrop views render blur and tint behind the canvas while
	// layers and widgets skip their canvas fallback tint fill.
	BackdropOverlay *BackdropOverlay
	// BackdropFallback optionally provides CPU downsampled separable-blur rendering for single-canvas
	// compositions or targets without native backdrop filters.
	BackdropFallback *BackdropFallback
	// SubViewport3DOverlay optionally receives synced SubViewport3DRegion bounds for all layers on Draw
	// (and SyncSubViewports3D), mounting bounded native gpu.View surfaces aligned to visible GPU SubViewport3D widgets.
	SubViewport3DOverlay *SubViewport3DOverlay
	// DevicePixelRatio optionally sets the display scale factor for SubViewport3D DPR-aware sizing across layers.
	DevicePixelRatio float32

	stack        []*Layer
	bounds       core.Bounds
	tooltipLayer *Layer
	drawing      bool

	backdropLayerIDs  map[*Layer]string
	backdropWidgetIDs map[layerWidgetKey]string
	backdropSeq       int
	backdropBuf       []BackdropRegion

	subViewportWidgetIDs map[layerWidgetKey]string
	subViewportSeq       int
	subViewportBuf       []SubViewport3DRegion

	activeTouchID         int
	hasActiveTouch        bool
	touchStartPos         core.Point
	touchCurPos           core.Point
	touchStartTime        time.Duration
	touchElapsed          time.Duration
	touchMoved            bool
	touchLongPressed      bool
	touchLongPressChecked bool

	prevPadButtons map[int]uint32
	prevStickX     int
	prevStickY     int
}

// NewLayers creates a layer stack with base as its bottom non-closable base layer.
// Passing nil starts an empty stack.
func NewLayers(base *Root) *Layers {
	l := &Layers{
		prevPadButtons: make(map[int]uint32),
	}
	if base != nil {
		base.layers = l
		l.stack = append(l.stack, &Layer{
			owner: l,
			root:  base,
			nav:   NewSpatialNavigator(base),
			base:  true,
		})
	}
	return l
}

// Base returns the base layer passed to NewLayers, or nil if created with nil.
func (l *Layers) Base() *Layer {
	if l == nil || len(l.stack) == 0 || !l.stack[0].base {
		return nil
	}
	return l.stack[0]
}

// Top returns the topmost layer in the stack (including a layer currently playing its CloseClip), or nil when empty.
func (l *Layers) Top() *Layer {
	if l == nil || len(l.stack) == 0 {
		return nil
	}
	return l.stack[len(l.stack)-1]
}

// Len returns the number of layers currently in the stack, including the base layer when present.
func (l *Layers) Len() int {
	if l == nil {
		return 0
	}
	return len(l.stack)
}

// Layers returns a bottom-to-top snapshot of all layers currently in the stack.
func (l *Layers) Layers() []*Layer {
	if l == nil || len(l.stack) == 0 {
		return nil
	}
	return slices.Clone(l.stack)
}

// HasModal reports whether any layer currently in the stack is modal.
func (l *Layers) HasModal() bool {
	return l.topModalIndex() >= 0
}

// TooltipLayer returns the active non-modal tooltip overlay layer, or nil when no tooltip is visible.
func (l *Layers) TooltipLayer() *Layer {
	if l == nil || l.tooltipLayer == nil || l.tooltipLayer.closed {
		return nil
	}
	return l.tooltipLayer
}

func (l *Layers) syncTooltipLayer(owner *Root) {
	if l == nil {
		return
	}
	if owner == nil || owner.tooltipState.Visible() == nil {
		if l.tooltipLayer != nil && (owner == nil || l.tooltipLayer.tooltipOwner == owner) {
			l.removeTooltipLayer()
		}
		return
	}
	if l.tooltipLayer != nil && l.tooltipLayer.tooltipOwner != owner {
		l.tooltipLayer.tooltipOwner.DismissTooltip()
	}
	if l.tooltipLayer == nil {
		tl := &Layer{
			owner:        l,
			opts:         LayerOptions{Modal: false},
			tooltipLayer: true,
			tooltipOwner: owner,
		}
		l.tooltipLayer = tl
		l.stack = append(l.stack, tl)
	} else {
		l.tooltipLayer.tooltipOwner = owner
		if idx := slices.Index(l.stack, l.tooltipLayer); idx >= 0 && idx != len(l.stack)-1 {
			l.stack = slices.Delete(l.stack, idx, idx+1)
			l.stack = append(l.stack, l.tooltipLayer)
		}
	}
	if l.bounds.Size.Width > 0 && l.bounds.Size.Height > 0 {
		l.tooltipLayer.layout(l.bounds)
	}
}

func (l *Layers) removeTooltipLayer() {
	if l == nil || l.tooltipLayer == nil {
		return
	}
	tl := l.tooltipLayer
	l.tooltipLayer = nil
	tl.closed = true
	if idx := slices.Index(l.stack, tl); idx >= 0 {
		l.stack = slices.Delete(l.stack, idx, idx+1)
	}
}

func (l *Layers) hasActiveDrag() bool {
	if l == nil {
		return false
	}
	for _, layer := range l.stack {
		if !layer.closed && !layer.closing && !layer.tooltipLayer && layer.root != nil && layer.root.Dragging() {
			return true
		}
	}
	return false
}

func (l *Layers) triggerTouchTooltip(p core.Point) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	snapshot := slices.Clone(l.stack)
	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal {
				return false
			}
			continue
		}
		if layer.root != nil && layer.root.triggerTouchTooltip(p) {
			return true
		}
		if layer.opts.Modal {
			return false
		}
	}
	return false
}

// Active returns the layer that currently receives keyboard, gamepad, and navigation input,
// or nil if the stack is empty. When a modal layer is present, Active returns the topmost
// modal layer unless an open popup menu sits above it.
func (l *Layers) Active() *Layer {
	if l == nil || len(l.stack) == 0 {
		return nil
	}
	modalIdx := l.topModalIndex()
	for i := len(l.stack) - 1; i > modalIdx; i-- {
		layer := l.stack[i]
		if !layer.closing && !layer.tooltipLayer && layer.popupMenu != nil {
			return layer
		}
	}
	if modalIdx >= 0 {
		return l.stack[modalIdx]
	}
	for i := len(l.stack) - 1; i >= 0; i-- {
		layer := l.stack[i]
		if layer.closing || layer.tooltipLayer {
			continue
		}
		if layer.popupMenu != nil || layer.settings != nil || layer.hasFocusables() {
			return layer
		}
	}
	for i := len(l.stack) - 1; i >= 0; i-- {
		if !l.stack[i].closing && !l.stack[i].tooltipLayer {
			return l.stack[i]
		}
	}
	return nil
}

func (l *Layers) topModalIndex() int {
	if l == nil {
		return -1
	}
	for i := len(l.stack) - 1; i >= 0; i-- {
		if l.stack[i].opts.Modal {
			return i
		}
	}
	return -1
}

// Push adds root on top of the stack configured by opts and returns its Layer handle.
// Pushing a modal layer saves and clears focus on the previously active layer so popping restores it.
// Returns nil when l or root is nil.
func (l *Layers) Push(root *Root, opts LayerOptions) *Layer {
	if l == nil || root == nil {
		return nil
	}
	nav := opts.Navigator
	if nav == nil {
		nav = NewSpatialNavigator(root)
	}
	return l.pushLayer(&Layer{
		owner: l,
		root:  root,
		nav:   nav,
		opts:  opts,
	})
}

// PushScreen pushes a built *.screen.yaml screen directly onto the stack, reusing built.Navigator
// (and its explicit focus-order overrides) unless opts.Navigator overrides it.
// Returns nil when l, built, or built.Root is nil.
func (l *Layers) PushScreen(built *BuiltScreen, opts LayerOptions) *Layer {
	if l == nil || built == nil || built.Root == nil {
		return nil
	}
	nav := opts.Navigator
	if nav == nil {
		nav = built.Navigator
	}
	if nav == nil {
		nav = NewSpatialNavigator(built.Root)
	}
	return l.pushLayer(&Layer{
		owner:  l,
		root:   built.Root,
		nav:    nav,
		screen: built,
		opts:   opts,
	})
}

// PushSettings pushes a SettingsMenu as a layer without modifying its API, delegating tab switching,
// control-rebinding capture, cycle options, and full-screen synchronization to menu while participating
// in modal input blocking, dimming, tap-outside dismissal, and focus save/restore.
// Returns nil when l, menu, or menu.Root() is nil.
func (l *Layers) PushSettings(menu *SettingsMenu, opts LayerOptions) *Layer {
	if l == nil || menu == nil || menu.Root() == nil {
		return nil
	}
	nav := opts.Navigator
	if nav == nil {
		nav = menu.Navigator()
	}
	if nav == nil {
		nav = NewSpatialNavigator(menu.Root())
	}
	return l.pushLayer(&Layer{
		owner:    l,
		root:     menu.Root(),
		nav:      nav,
		settings: menu,
		opts:     opts,
	})
}

// OpenMenu opens a popup or context menu on the layer stack, anchored or displayed as a bottom sheet
// according to opts. Focus moves into the menu and returns to the previously focused widget on close;
// Up/Down move across enabled items, Right opens submenus, Left and Back close submenus or the menu,
// Confirm selects, and printable keys type-ahead by first letter. Returns the pushed Layer handle.
func (l *Layers) OpenMenu(menu Menu, opts MenuOptions, onSelect func(id string)) *Layer {
	if l == nil || len(menu.Items) == 0 {
		return nil
	}
	var inheritedTheme *Theme
	if opts.Theme != nil {
		inheritedTheme = opts.Theme
	} else if active := l.Active(); active != nil && active.root != nil {
		inheritedTheme = active.root.Theme
	}
	layer := &Layer{
		owner: l,
		opts: LayerOptions{
			Modal:             opts.Modal,
			Dim:               opts.Dim,
			Backdrop:          opts.Backdrop,
			CloseOnBack:       true,
			CloseOnTapOutside: true,
			OnClose:           opts.OnClose,
			OpenClip:          opts.OpenClip,
			CloseClip:         opts.CloseClip,
		},
	}
	layer.popupMenu = newPopupMenu(menu, opts, inheritedTheme, onSelect, func() {
		layer.Close()
	})
	return l.pushLayer(layer)
}

func (l *Layers) pushLayer(layer *Layer) *Layer {
	if layer.root != nil {
		layer.root.layers = l
	}
	if layer.opts.Modal || layer.popupMenu != nil {
		prev := l.Active()
		if prev != nil {
			layer.restoreTarget = prev
			if !prev.closing && prev.root != nil {
				if prev.root.oskOpen() {
					prev.root.OnScreenKeyboard.Close(false)
				}
				layer.savedFocus = prev.root.Focused()
				prev.root.ClearFocus()
			}
		}
		for _, below := range slices.Clone(l.stack) {
			if below.root != nil {
				below.root.DismissTooltip()
				if below.root.dragState.Active() {
					below.root.cancelActiveDrag(false)
				}
				below.root.clearPointerState()
			}
			below.popupMenu.clearPointerState()
		}
	}

	l.stack = append(l.stack, layer)
	if l.tooltipLayer != nil {
		if idx := slices.Index(l.stack, l.tooltipLayer); idx >= 0 && idx != len(l.stack)-1 {
			l.stack = slices.Delete(l.stack, idx, idx+1)
			l.stack = append(l.stack, l.tooltipLayer)
		}
	}

	if l.bounds.Size.Width > 0 && l.bounds.Size.Height > 0 {
		layer.layout(l.bounds)
	}

	if layer.opts.InitialFocus != nil {
		layer.nav.SetFocus(layer.opts.InitialFocus)
	} else if layer.opts.Modal && layer.root != nil && layer.root.Focused() == nil {
		layer.root.FocusNext()
	}

	if layer.opts.OpenClip != nil {
		layer.opening = true
		layer.backdropElapsed = 0
		layer.opts.OpenClip.Restart()
		if layer.opts.OpenClip.Done() {
			layer.opening = false
		}
	} else if layer.opts.Backdrop.Active() && layer.opts.BackdropFade > 0 {
		layer.opening = true
		layer.backdropElapsed = 0
	}
	return layer
}

// Pop closes the topmost non-base layer and returns it, or nil if no closable layer is open.
// If the topmost non-base layer is already playing its CloseClip, Pop returns nil without
// disturbing layers underneath.
func (l *Layers) Pop() *Layer {
	if l == nil || len(l.stack) == 0 {
		return nil
	}
	for i := len(l.stack) - 1; i >= 0; i-- {
		top := l.stack[i]
		if top.tooltipLayer {
			continue
		}
		if top.base || top.closing || top.closed {
			return nil
		}
		if l.closeLayer(top) {
			return top
		}
		return nil
	}
	return nil
}

// PopAll closes every non-base layer from top to bottom and returns how many layers began closing or closed.
func (l *Layers) PopAll() int {
	if l == nil {
		return 0
	}
	snapshot := slices.Clone(l.stack)
	closed := 0
	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.base || layer.closing || layer.closed || layer.tooltipLayer {
			continue
		}
		if l.closeLayer(layer) {
			closed++
		}
	}
	return closed
}

func (l *Layers) closeLayer(target *Layer) bool {
	idx := slices.Index(l.stack, target)
	if idx < 0 || target.base || target.closed || target.closing {
		return false
	}
	target.closeStartFactor = target.BackdropFactor()
	target.closeStartSet = true
	target.opening = false
	target.backdropElapsed = 0
	if target.root != nil {
		target.root.DismissTooltip()
		if target.root.dragState.Active() {
			target.root.cancelActiveDrag(false)
		}
		target.root.DismissKeyboard()
	}
	if target.opts.CloseClip != nil {
		target.closing = true
		target.root.clearPointerState()
		target.opts.CloseClip.Restart()
		if target.opts.CloseClip.Done() {
			l.finishRemove(target)
		}
		return true
	}
	if target.opts.Backdrop.Active() && target.opts.BackdropFade > 0 && target.closeStartFactor > 0 {
		target.closing = true
		target.root.clearPointerState()
		return true
	}
	l.finishRemove(target)
	return true
}

func (l *Layers) finishRemove(target *Layer) {
	idx := slices.Index(l.stack, target)
	if idx < 0 {
		return
	}
	target.closing = false
	target.opening = false
	target.closed = true
	if target.root != nil {
		target.root.DismissTooltip()
		if target.root.dragState.Active() {
			target.root.cancelActiveDrag(false)
		}
		target.root.DismissKeyboard()
		target.root.clearPointerState()
	}
	if target.popupMenu != nil {
		target.popupMenu.clearPointerState()
	}

	// If another modal or popup layer above target was going to restore focus to target,
	// hand off target's saved restore state so focus still lands on the right layer
	// when that upper layer eventually closes.
	handedOff := false
	for i := idx + 1; i < len(l.stack); i++ {
		if l.stack[i].restoreTarget == target {
			l.stack[i].restoreTarget = target.restoreTarget
			l.stack[i].savedFocus = target.savedFocus
			handedOff = true
			break
		}
	}

	l.stack = slices.Delete(l.stack, idx, idx+1)

	if target.root != nil && target.root.layers == l {
		stillUsed := false
		for _, remaining := range l.stack {
			if remaining.root == target.root {
				stillUsed = true
				break
			}
		}
		if !stillUsed {
			target.root.layers = nil
		}
	}

	if !handedOff && target.restoreTarget != nil && !target.restoreTarget.closed && !target.restoreTarget.closing {
		restore := target.restoreTarget
		// Only restore focus immediately if restore is now the active layer (no modal sits above it).
		if l.Active() == restore && restore.root != nil {
			if target.savedFocus != nil {
				if !restore.root.SetFocus(target.savedFocus) {
					restore.root.FocusNext()
				}
			}
		}
	}

	target.restoreTarget = nil
	target.savedFocus = nil
	if l.backdropLayerIDs != nil {
		delete(l.backdropLayerIDs, target)
	}
	if l.backdropWidgetIDs != nil {
		for k := range l.backdropWidgetIDs {
			if k.layer == target {
				delete(l.backdropWidgetIDs, k)
			}
		}
	}

	if target.opts.OnClose != nil {
		target.opts.OnClose()
	}
}

// Update advances any playing OpenClip or CloseClip animations and steps one-switch scanning
// on the active layer's SpatialNavigator. Returns true if any animation finished or focus moved.
func (l *Layers) Update(dt time.Duration) bool {
	if l == nil || dt <= 0 {
		return false
	}
	changed := false
	snapshot := slices.Clone(l.stack)
	for _, layer := range snapshot {
		if layer.closed {
			continue
		}
		if layer.opening {
			if layer.opts.BackdropFade > 0 {
				layer.backdropElapsed += dt
			}
			if layer.opts.OpenClip != nil {
				layer.opts.OpenClip.Update(dt)
				if layer.opts.OpenClip.Done() {
					layer.opening = false
					changed = true
				} else if layer.opts.Backdrop.Active() {
					changed = true
				}
			} else if layer.opts.BackdropFade > 0 {
				changed = true
				if layer.backdropElapsed >= layer.opts.BackdropFade {
					layer.opening = false
				}
			}
		}
		if layer.closing {
			if layer.opts.BackdropFade > 0 {
				layer.backdropElapsed += dt
			}
			if layer.opts.CloseClip != nil {
				layer.opts.CloseClip.Update(dt)
				if layer.opts.CloseClip.Done() {
					l.finishRemove(layer)
					changed = true
				} else if layer.opts.Backdrop.Active() {
					changed = true
				}
			} else if layer.opts.BackdropFade > 0 {
				changed = true
				if layer.backdropElapsed >= layer.opts.BackdropFade {
					l.finishRemove(layer)
				}
			}
		}
	}
	if active := l.Active(); active != nil && !active.closing && active.nav != nil {
		if active.nav.Step(dt) {
			changed = true
		}
	}
	stopIdx := max(0, l.topModalIndex())
	if stopIdx < len(l.stack) {
		updateSnap := slices.Clone(l.stack[stopIdx:])
		for i := len(updateSnap) - 1; i >= 0; i-- {
			layer := updateSnap[i]
			if layer.closed || layer.closing || layer.tooltipLayer || layer.root == nil {
				continue
			}
			if layer.root.updateTooltipAndDrag(dt) {
				changed = true
			}
			if layer.root.Child != nil && updateScrollLists(layer.root.Child, dt) {
				changed = true
			}
			if layer.root.Child != nil && updateScrolls(layer.root.Child, dt) {
				changed = true
			}
			if layer.root.Child != nil && updateSubViewports3D(layer.root.Child, dt) {
				changed = true
			}
		}
	}
	if l.hasActiveTouch && !l.touchMoved && !l.touchLongPressChecked && !l.hasActiveDrag() {
		l.touchElapsed += dt
		if l.touchElapsed >= l.effectiveLongPressDuration() {
			l.touchLongPressChecked = true
			if _, invoked := l.dispatchContextMenu(l.touchCurPos); invoked {
				l.touchLongPressed = true
				clearPointerIn(l.stack)
				changed = true
			} else if l.triggerTouchTooltip(l.touchCurPos) {
				l.touchLongPressed = true
				clearPointerIn(l.stack)
				changed = true
			}
		}
	}
	return changed
}

// Layout lays out every layer in the stack into bounds from bottom to top.
func (l *Layers) Layout(bounds core.Bounds) {
	if l == nil {
		return
	}
	l.bounds = bounds
	for _, layer := range l.stack {
		layer.layout(bounds)
	}
}

// Draw lays out and draws every layer in the stack from bottom to top, rendering each layer's
// optional Backdrop and Dim immediately before its Root. When BackdropOverlay is set, Draw
// syncs all visible backdrop regions after laying out the stack. Caller drawing state is preserved.
func (l *Layers) Draw(d *core.Drawing, bounds core.Bounds) {
	if l == nil || d == nil {
		return
	}
	l.bounds = bounds
	l.drawing = true
	defer func() { l.drawing = false }()
	for _, layer := range l.stack {
		layer.draw(d, bounds)
	}
	for _, layer := range l.stack {
		if layer.root != nil && !layer.closed && !layer.tooltipLayer {
			layer.root.drawDragPreviewOverlay(d)
		}
	}
	if l.BackdropOverlay != nil {
		l.SyncBackdrops()
	}
	if l.SubViewport3DOverlay != nil {
		l.SyncSubViewports3D()
	}
}

type layerWidgetKey struct {
	layer  *Layer
	widget Widget
}

func (l *Layers) backdropIDForLayer(layer *Layer) string {
	if l.backdropLayerIDs == nil {
		l.backdropLayerIDs = make(map[*Layer]string)
	}
	if id, ok := l.backdropLayerIDs[layer]; ok {
		return id
	}
	id := "l" + strconv.Itoa(l.backdropSeq)
	l.backdropSeq++
	l.backdropLayerIDs[layer] = id
	return id
}

func (l *Layers) backdropIDForWidget(layer *Layer, w Widget) string {
	if l.backdropWidgetIDs == nil {
		l.backdropWidgetIDs = make(map[layerWidgetKey]string)
	}
	k := layerWidgetKey{layer: layer, widget: w}
	if id, ok := l.backdropWidgetIDs[k]; ok {
		return id
	}
	id := "lw" + strconv.Itoa(l.backdropSeq)
	l.backdropSeq++
	l.backdropWidgetIDs[k] = id
	return id
}

// BackdropRegions collects all visible BackdropRegions across the layer stack in bottom-to-top
// draw order (physical window coordinates). To avoid slice allocations across frames, reuse a
// buffer with AppendBackdrops instead.
func (l *Layers) BackdropRegions() []BackdropRegion {
	if l == nil {
		return nil
	}
	return l.AppendBackdrops(nil)
}

// SyncBackdrops collects visible BackdropRegions across all layers into an internal scratch buffer
// and syncs them to l.BackdropOverlay when set, with zero allocations when geometry is unchanged.
func (l *Layers) SyncBackdrops() {
	if l == nil || l.BackdropOverlay == nil {
		return
	}
	l.backdropBuf = l.AppendBackdrops(l.backdropBuf[:0])
	l.BackdropOverlay.Sync(l.backdropBuf)
}

// AppendBackdrops appends every visible BackdropRegion across l's stack (layer backdrops and
// per-widget backdrops in bottom-to-top stacking order) in physical window coordinates to dst.
func (l *Layers) AppendBackdrops(dst []BackdropRegion) []BackdropRegion {
	if l == nil {
		return dst
	}
	for _, layer := range l.stack {
		if layer == nil || layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.opts.Backdrop.Active() {
			factor := layer.BackdropFactor()
			if factor > 0 && l.bounds.Size.Width > 0 && l.bounds.Size.Height > 0 {
				dst = append(dst, BackdropRegion{
					ID:      l.backdropIDForLayer(layer),
					Bounds:  l.bounds,
					Opacity: factor,
					Effect:  layer.opts.Backdrop.Scaled(factor),
				})
			}
		}
		if layer.root != nil {
			dst = layer.root.appendBackdropsForLayer(dst, l, layer)
		}
	}
	return dst
}

// DrawFocusRing draws the active layer's SpatialNavigator focus ring into d.
func (l *Layers) DrawFocusRing(d *core.Drawing) {
	if l == nil || d == nil {
		return
	}
	if active := l.Active(); active != nil && !active.closing && active.nav != nil {
		active.nav.DrawFocusRing(d)
	}
}

func clearHoverIn(layers []*Layer) {
	for _, layer := range layers {
		layer.root.clearHover()
		if layer.popupMenu != nil {
			for _, p := range layer.popupMenu.panels {
				p.hovered = -1
			}
		}
	}
}

func clearPointerIn(layers []*Layer) {
	for _, layer := range layers {
		layer.root.clearPointerState()
		layer.popupMenu.clearPointerState()
	}
}

// OnPointerMove updates hover state and drags any active slider, stopping at the topmost modal layer.
// Returns true if the pointer hit an interactive widget, dragged a slider, or was blocked by a modal layer.
func (l *Layers) OnPointerMove(p core.Point) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	snapshot := slices.Clone(l.stack)
	stopIdx := max(0, l.topModalIndex())

	// Keep an active slider, ScrollList, or drag-and-drop operation smooth even if the pointer passes over a non-modal overlay.
	for i := len(snapshot) - 1; i >= stopIdx; i-- {
		layer := snapshot[i]
		if !layer.closed && !layer.closing && !layer.tooltipLayer && layer.root != nil && (layer.root.dragging != nil || layer.root.scrollDrag != nil || layer.root.capturedViewport != nil || layer.root.capturedCustom != nil || layer.root.hasPointerDrag()) {
			clearHoverIn(snapshot[:i])
			return layer.onPointerMove(p)
		}
	}

	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal {
				clearHoverIn(snapshot[:i])
				return true
			}
			continue
		}
		if layer.onPointerMove(p) {
			clearHoverIn(snapshot[:i])
			return true
		}
		if layer.opts.Modal {
			clearHoverIn(snapshot[:i])
			return true
		}
	}
	return false
}

// OnWheel routes a mouse wheel or touchpad scroll event from top to bottom, stopping at the topmost modal layer.
// Returns true if a ScrollList consumed the event or a modal layer blocked it.
func (l *Layers) OnWheel(ev core.WheelEvent) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	snapshot := slices.Clone(l.stack)
	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal {
				return true
			}
			continue
		}
		if layer.root != nil && layer.root.OnWheel(ev) {
			return true
		}
		if layer.opts.Modal {
			return true
		}
	}
	return false
}

// OnPointerDown routes a pointer press start from top to bottom, stopping at the topmost modal layer.
// If the press lands outside a layer with CloseOnTapOutside set, that layer is closed.
// Returns true if an interactive widget was hit or a modal layer blocked the press.
func (l *Layers) OnPointerDown(p core.Point) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	if l.tooltipLayer != nil && l.tooltipLayer.tooltipOwner != nil {
		l.tooltipLayer.tooltipOwner.DismissTooltip()
	}
	snapshot := slices.Clone(l.stack)
	dismissedTapOutside := false
	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal {
				return true
			}
			continue
		}
		if layer.onPointerDown(p) {
			clearPointerIn(snapshot[:i])
			return true
		}
		if layer.opts.Modal {
			if !dismissedTapOutside && layer.opts.CloseOnTapOutside && !layer.containsContent(p) {
				l.closeLayer(layer)
			}
			return true
		}
		if !dismissedTapOutside && layer.opts.CloseOnTapOutside && !layer.containsContent(p) {
			l.closeLayer(layer)
			dismissedTapOutside = true
		}
	}
	return false
}

// OnPointerUp finishes any active press or slider drag, stopping at the topmost modal layer.
// Returns true if a press/drag was handled or blocked by a modal layer.
func (l *Layers) OnPointerUp(p core.Point) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	snapshot := slices.Clone(l.stack)
	stopIdx := max(0, l.topModalIndex())

	// Finish an active press or drag on an unblocked layer even if the pointer moved over a non-modal overlay.
	for i := len(snapshot) - 1; i >= stopIdx; i-- {
		layer := snapshot[i]
		if !layer.closed && !layer.closing && !layer.tooltipLayer && layer.root != nil && (layer.root.pressed != nil || layer.root.dragging != nil || layer.root.capturedViewport != nil || layer.root.capturedCustom != nil || layer.root.hasPointerDrag()) {
			return layer.onPointerUp(p)
		}
	}

	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal {
				return true
			}
			continue
		}
		if layer.onPointerUp(p) {
			return true
		}
		if layer.opts.Modal {
			return true
		}
	}
	return false
}

// OnPress routes a core.Canvas PressEvent to the active layer (for keyboard presses) or top-to-bottom
// (for pointer/touch presses), respecting Modal blocking and CloseOnTapOutside.
func (l *Layers) OnPress(ev core.PressEvent) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	if ev.Keyboard {
		return l.HandleAction(NavConfirm)
	}
	if !ev.Keyboard && l.tooltipLayer != nil && l.tooltipLayer.tooltipOwner != nil {
		l.tooltipLayer.tooltipOwner.DismissTooltip()
	}
	snapshot := slices.Clone(l.stack)
	dismissedTapOutside := false
	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal {
				return true
			}
			continue
		}
		if layer.onPress(ev) {
			clearPointerIn(snapshot[:i])
			return true
		}
		if layer.opts.Modal {
			if !dismissedTapOutside && layer.opts.CloseOnTapOutside && !layer.containsContent(ev.Position) {
				l.closeLayer(layer)
			}
			return true
		}
		if !dismissedTapOutside && layer.opts.CloseOnTapOutside && !layer.containsContent(ev.Position) {
			l.closeLayer(layer)
			dismissedTapOutside = true
		}
	}
	return false
}

func (l *Layers) effectiveLongPressDuration() time.Duration {
	if l != nil && l.LongPressDuration > 0 {
		return l.LongPressDuration
	}
	return DefaultLongPressDuration
}

// OnContextMenu dispatches a context menu request (such as a desktop right-click or touch long-press)
// at window point p top-to-bottom through the layer stack, stopping at the topmost non-menu modal layer.
// Right-clicking outside an open popup menu closes that popup first so the click can immediately open a
// new context menu on the layer underneath.
func (l *Layers) OnContextMenu(p core.Point) bool {
	handled, _ := l.dispatchContextMenu(p)
	return handled
}

func (l *Layers) dispatchContextMenu(p core.Point) (handled, invoked bool) {
	if l == nil || len(l.stack) == 0 {
		return false, false
	}
	snapshot := slices.Clone(l.stack)
	for i := len(snapshot) - 1; i >= 0; i-- {
		layer := snapshot[i]
		if layer.closed || layer.tooltipLayer {
			continue
		}
		if layer.closing {
			if layer.opts.Modal && layer.popupMenu == nil {
				return true, false
			}
			continue
		}
		if layer.popupMenu != nil {
			if layer.popupMenu.containsPoint(p) {
				return true, false
			}
			if layer.opts.CloseOnTapOutside {
				l.closeLayer(layer)
				continue
			}
			if layer.opts.Modal {
				return true, false
			}
			continue
		}
		if layer.root != nil && layer.root.OnContextMenu(p) {
			return true, true
		}
		if layer.opts.Modal {
			return true, false
		}
	}
	return false, false
}

// OnMouseDown routes a mouse button press: right-click to OnContextMenu and left-click to OnPointerDown.
func (l *Layers) OnMouseDown(ev core.MouseButtonEvent) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	switch ev.Button {
	case core.MouseButtonRight:
		return l.OnContextMenu(ev.Position)
	case core.MouseButtonLeft, core.MouseButtonNone:
		return l.OnPointerDown(ev.Position)
	default:
		return l.HasModal()
	}
}

// OnMouseUp routes a primary mouse button release to OnPointerUp.
func (l *Layers) OnMouseUp(ev core.MouseButtonEvent) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	switch ev.Button {
	case core.MouseButtonLeft, core.MouseButtonNone:
		return l.OnPointerUp(ev.Position)
	default:
		return l.HasModal()
	}
}

// OnTouch routes touch start, move, end, and cancel events through the layer stack and detects
// stationary long-presses (via Update(dt) or advancing TouchEvent.Time) to raise OnContextMenu.
func (l *Layers) OnTouch(ev core.TouchEvent) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	switch ev.Phase {
	case core.TouchStart:
		if l.hasActiveTouch || len(ev.Touches) == 0 {
			return l.HasModal()
		}
		picked := ev.Touches[0]
		for _, t := range ev.Touches {
			if t.Changed {
				picked = t
				break
			}
		}
		l.activeTouchID = picked.ID
		l.hasActiveTouch = true
		l.touchStartPos = picked.Position
		l.touchCurPos = picked.Position
		l.touchStartTime = ev.Time
		l.touchElapsed = 0
		l.touchMoved = false
		l.touchLongPressed = false
		l.touchLongPressChecked = false
		return l.OnPointerDown(picked.Position)

	case core.TouchMove:
		if !l.hasActiveTouch {
			return l.HasModal()
		}
		for _, t := range ev.Touches {
			if t.ID == l.activeTouchID {
				l.touchCurPos = t.Position
				dx := float64(t.Position.X - l.touchStartPos.X)
				dy := float64(t.Position.Y - l.touchStartPos.Y)
				if math.Hypot(dx, dy) > float64(DefaultLongPressMoveSlop) {
					l.touchMoved = true
				}
				if !l.touchMoved && !l.touchLongPressChecked && !l.hasActiveDrag() && ev.Time > l.touchStartTime && ev.Time-l.touchStartTime >= l.effectiveLongPressDuration() {
					l.touchLongPressChecked = true
					if handled, invoked := l.dispatchContextMenu(l.touchCurPos); invoked {
						l.touchLongPressed = true
						clearPointerIn(l.stack)
						return handled || l.HasModal()
					}
					if l.triggerTouchTooltip(l.touchCurPos) {
						l.touchLongPressed = true
						clearPointerIn(l.stack)
						return true
					}
				}
				if l.touchLongPressed {
					return true
				}
				return l.OnPointerMove(t.Position)
			}
		}
		return l.HasModal()

	case core.TouchEnd:
		if !l.hasActiveTouch {
			return l.HasModal()
		}
		hasChanged := false
		for _, t := range ev.Touches {
			if t.Changed {
				hasChanged = true
				break
			}
		}
		for _, t := range ev.Touches {
			if t.ID == l.activeTouchID && (t.Changed || !hasChanged) {
				wasLong := l.touchLongPressed
				l.hasActiveTouch = false
				l.touchLongPressed = false
				l.touchLongPressChecked = false
				l.touchMoved = false
				l.touchElapsed = 0
				if wasLong {
					return true
				}
				return l.OnPointerUp(t.Position)
			}
		}
		return l.HasModal()

	case core.TouchCancel:
		if !l.hasActiveTouch {
			return l.HasModal()
		}
		l.hasActiveTouch = false
		l.touchLongPressed = false
		l.touchLongPressChecked = false
		l.touchMoved = false
		l.touchElapsed = 0
		for _, layer := range slices.Clone(l.stack) {
			if layer.root != nil {
				layer.root.DismissTooltip()
				layer.root.CancelDrag()
			}
		}
		clearPointerIn(l.stack)
		return true

	default:
		return false
	}
}

func (l *Layers) handleBack() bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	modalIdx := l.topModalIndex()
	// Check non-modal layers above the topmost modal (if any) for popup menus, active drags, or CloseOnBack.
	for i := len(l.stack) - 1; i > modalIdx; i-- {
		layer := l.stack[i]
		if layer.closing || layer.tooltipLayer {
			continue
		}
		if layer.popupMenu != nil {
			return layer.popupMenu.back()
		}
		if layer.root != nil && layer.root.CancelDrag() {
			return true
		}
		if layer.opts.CloseOnBack && !layer.base {
			l.closeLayer(layer)
			return true
		}
	}

	target := l.Active()
	if target == nil {
		return false
	}
	if target.closing {
		return target.opts.Modal
	}
	if target.popupMenu != nil {
		return target.popupMenu.back()
	}
	if target.root != nil && target.root.oskOpen() {
		target.root.OnScreenKeyboard.Close(false)
		return true
	}
	if target.root != nil && target.root.CancelDrag() {
		return true
	}
	if target.settings != nil {
		if target.settings.CapturingAction() != "" {
			target.settings.CancelCapture()
			return true
		}
		if target.opts.CloseOnBack && !target.base {
			l.closeLayer(target)
			return true
		}
		target.settings.HandleAction(NavBack)
		return true
	}
	if target.opts.CloseOnBack && !target.base {
		l.closeLayer(target)
		return true
	}
	if target.nav != nil && target.nav.Back() {
		return true
	}
	return target.opts.Modal
}

// OnKeyDown routes keyboard navigation, confirmation, and Escape/Back dismissal to the active layer.
// When a modal layer is present, keys never reach layers underneath and OnKeyDown returns true.
func (l *Layers) OnKeyDown(ev core.KeyEvent) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(ev.Key))
	active := l.Active()
	if active == nil {
		return false
	}
	if active.closing {
		return active.opts.Modal
	}

	if active.popupMenu != nil {
		handled := active.popupMenu.onKeyDown(ev)
		return handled || active.opts.Modal
	}

	// SettingsMenu control-rebinding capture consumes Escape (to cancel) and any other key (to bind)
	// before CloseOnBack can pop the settings layer.
	if active.settings != nil && active.settings.CapturingAction() != "" {
		handled := active.settings.OnKeyDown(ev)
		return handled || active.opts.Modal
	}

	switch key {
	case "escape", "esc", "back":
		return l.handleBack()
	case "contextmenu", "apps":
		if active.root != nil {
			if focused := active.root.Focused(); focused != nil {
				wb := active.root.widgetWindowBounds(focused.Bounds())
				center := core.Point{X: wb.Origin.X + core.Points(float32(wb.Size.Width)/2), Y: wb.Origin.Y + core.Points(float32(wb.Size.Height)/2)}
				if l.OnContextMenu(center) {
					return true
				}
			}
		}
	case "f10":
		if ev.Modifiers.Shift && active.root != nil {
			if focused := active.root.Focused(); focused != nil {
				wb := active.root.widgetWindowBounds(focused.Bounds())
				center := core.Point{X: wb.Origin.X + core.Points(float32(wb.Size.Width)/2), Y: wb.Origin.Y + core.Points(float32(wb.Size.Height)/2)}
				if l.OnContextMenu(center) {
					return true
				}
			}
		}
	}

	if active.settings != nil {
		handled := active.settings.OnKeyDown(ev)
		return handled || active.opts.Modal
	}

	if active.root != nil && (active.root.oskOpen() || active.root.hasFocusedTextInput()) {
		prev := active.root.Focused()
		if active.root.OnKeyDown(ev) {
			if active.nav != nil && active.nav.OnFocusChange != nil {
				if next := active.root.Focused(); next != prev {
					active.nav.OnFocusChange(prev, next)
				}
			}
			return true
		}
	}

	var handled bool
	switch key {
	case "up", "arrowup":
		handled = active.nav.HandleAction(NavUp)
	case "down", "arrowdown":
		handled = active.nav.HandleAction(NavDown)
	case "left", "arrowleft":
		handled = active.nav.HandleAction(NavLeft)
	case "right", "arrowright":
		handled = active.nav.HandleAction(NavRight)
	case "enter", "return", "space", " ":
		handled = active.nav.HandleAction(NavConfirm)
	case "[", "pageup":
		handled = active.nav.HandleAction(NavPrevTab)
	case "]", "pagedown":
		handled = active.nav.HandleAction(NavNextTab)
	default:
		if active.root != nil {
			prev := active.root.Focused()
			handled = active.root.OnKeyDown(ev)
			if handled && active.nav != nil && active.nav.OnFocusChange != nil {
				if next := active.root.Focused(); next != prev {
					active.nav.OnFocusChange(prev, next)
				}
			}
		}
	}
	return handled || active.opts.Modal
}

// HandleAction dispatches a logical NavAction to the active layer.
// NavBack closes the top layer when CloseOnBack is set; modal layers block navigation from reaching layers below.
func (l *Layers) HandleAction(action NavAction) bool {
	if l == nil || len(l.stack) == 0 || action == NavNone {
		return false
	}
	if action == NavBack {
		return l.handleBack()
	}
	active := l.Active()
	if active == nil {
		return false
	}
	if active.closing {
		return active.opts.Modal
	}
	var handled bool
	if active.popupMenu != nil {
		handled = active.popupMenu.handleAction(action)
	} else if active.settings != nil {
		handled = active.settings.HandleAction(action)
	} else if active.nav != nil {
		handled = active.nav.HandleAction(action)
	}
	return handled || active.opts.Modal
}

// StepActions polls logical UI navigation actions using pressed (for example wrapping input.Actions.JustPressed)
// and dispatches triggered actions in deterministic order to the active layer. If an action pushes or pops
// a layer, remaining actions in the same tick are skipped so input does not leak into the newly active layer.
func (l *Layers) StepActions(pressed func(NavAction) bool) bool {
	if l == nil || pressed == nil || len(l.stack) == 0 {
		return false
	}
	order := [8]NavAction{NavUp, NavDown, NavLeft, NavRight, NavConfirm, NavBack, NavPrevTab, NavNextTab}
	handled := false
	startActive := l.Active()
	for _, act := range order {
		if l.Active() != startActive {
			break
		}
		if pressed(act) && l.HandleAction(act) {
			handled = true
		}
	}
	if startActive != nil && l.Active() == startActive && !startActive.closing && startActive.nav != nil {
		scan := startActive.nav.Scan
		if scan.Enabled && scan.Select != NavNone && scan.Select != NavConfirm && pressed(scan.Select) {
			if startActive.nav.ScanSelect() {
				handled = true
			}
		}
	}
	return handled
}

// OnGamepadButton processes a single rising-edge gamepad button press on the active layer.
// When the active layer is a SettingsMenu, LB/RB switch tabs and capture mode binds any button.
func (l *Layers) OnGamepadButton(btn gamepad.Button) bool {
	if l == nil || len(l.stack) == 0 || int(btn) >= gamepad.ButtonCount {
		return false
	}
	active := l.Active()
	if active == nil {
		return false
	}
	if active.closing {
		return active.opts.Modal
	}
	if active.settings != nil {
		if active.settings.CapturingAction() != "" {
			return active.settings.OnGamepadButton(btn) || active.opts.Modal
		}
		if btn == gamepad.ButtonEast {
			return l.handleBack()
		}
		return active.settings.OnGamepadButton(btn) || active.opts.Modal
	}
	if active.root != nil && active.root.oskOpen() {
		return active.root.HandleGamepadButton(btn) || active.opts.Modal
	}
	switch btn {
	case gamepad.ButtonDPadUp:
		return l.HandleAction(NavUp)
	case gamepad.ButtonDPadDown:
		return l.HandleAction(NavDown)
	case gamepad.ButtonDPadLeft:
		return l.HandleAction(NavLeft)
	case gamepad.ButtonDPadRight:
		return l.HandleAction(NavRight)
	case gamepad.ButtonSouth:
		return l.HandleAction(NavConfirm)
	case gamepad.ButtonEast:
		return l.HandleAction(NavBack)
	case gamepad.ButtonLB:
		return l.HandleAction(NavPrevTab)
	case gamepad.ButtonRB:
		return l.HandleAction(NavNextTab)
	default:
		return active.opts.Modal
	}
}

// SyncGamepad records the currently held gamepad buttons and left-stick position as the baseline
// without triggering any actions, so buttons held when opening a layer do not fire immediately.
func (l *Layers) SyncGamepad(pads []gamepad.Pad) {
	if l == nil {
		return
	}
	if l.prevPadButtons == nil {
		l.prevPadButtons = make(map[int]uint32)
	}
	clear(l.prevPadButtons)
	var stickX, stickY float32
	for i := range pads {
		p := &pads[i]
		var mask uint32
		for b := range gamepad.ButtonCount {
			if p.Pressed(gamepad.Button(b)) {
				mask |= 1 << uint(b)
			}
		}
		l.prevPadButtons[p.ID] = mask
		if ax := p.Axes[gamepad.AxisLeftX]; absf(ax) > absf(stickX) {
			stickX = ax
		}
		if ay := p.Axes[gamepad.AxisLeftY]; absf(ay) > absf(stickY) {
			stickY = ay
		}
	}
	l.prevStickX = stickDir(stickX, 0)
	l.prevStickY = stickDir(stickY, 0)
}

// StepGamepad polls connected gamepads once per frame, driving navigation, confirmation, Back dismissal,
// and SettingsMenu tab switching / control capture on button and left-stick rising edges.
func (l *Layers) StepGamepad(pads []gamepad.Pad) bool {
	if l == nil || len(l.stack) == 0 {
		return false
	}
	if l.prevPadButtons == nil {
		l.prevPadButtons = make(map[int]uint32)
	}
	if len(pads) == 0 {
		clear(l.prevPadButtons)
		l.prevStickX = 0
		l.prevStickY = 0
		return false
	}

	sorted := slices.Clone(pads)
	slices.SortStableFunc(sorted, func(a, b gamepad.Pad) int { return cmp.Compare(a.ID, b.ID) })
	for id := range l.prevPadButtons {
		stillConnected := false
		for i := range sorted {
			if sorted[i].ID == id {
				stillConnected = true
				break
			}
		}
		if !stillConnected {
			delete(l.prevPadButtons, id)
		}
	}

	var risingMask uint32
	var stickX, stickY float32
	activeDevice := input.DeviceUnknown
	for i := range sorted {
		p := &sorted[i]
		var mask uint32
		for b := range gamepad.ButtonCount {
			if p.Pressed(gamepad.Button(b)) {
				mask |= 1 << uint(b)
			}
		}
		prev := l.prevPadButtons[p.ID]
		rising := mask &^ prev
		risingMask |= rising
		l.prevPadButtons[p.ID] = mask
		if activeDevice == input.DeviceUnknown && (rising != 0 || absf(p.Axes[gamepad.AxisLeftX]) >= 0.5 || absf(p.Axes[gamepad.AxisLeftY]) >= 0.5) {
			activeDevice = gamepadDeviceKind(*p)
		}
		if ax := p.Axes[gamepad.AxisLeftX]; absf(ax) > absf(stickX) {
			stickX = ax
		}
		if ay := p.Axes[gamepad.AxisLeftY]; absf(ay) > absf(stickY) {
			stickY = ay
		}
	}

	startActive := l.Active()
	if startActive == nil {
		l.prevStickX = stickDir(stickX, l.prevStickX)
		l.prevStickY = stickDir(stickY, l.prevStickY)
		return false
	}
	if startActive.settings != nil && startActive.settings.deviceTracker != nil && activeDevice != input.DeviceUnknown {
		startActive.settings.deviceTracker.OnGamepad(activeDevice)
	}
	if startActive.root != nil && startActive.root.DeviceTracker != nil && activeDevice != input.DeviceUnknown {
		startActive.root.DeviceTracker.OnGamepad(activeDevice)
	}
	if startActive.closing {
		l.prevStickX = stickDir(stickX, l.prevStickX)
		l.prevStickY = stickDir(stickY, l.prevStickY)
		return startActive.opts.Modal && (risingMask != 0)
	}

	// SettingsMenu capture mode consumes the first newly pressed button and ignores stick drift.
	if startActive.settings != nil && startActive.settings.CapturingAction() != "" {
		l.prevStickX = stickDir(stickX, l.prevStickX)
		l.prevStickY = stickDir(stickY, l.prevStickY)
		if risingMask != 0 {
			for b := range gamepad.ButtonCount {
				if risingMask&(1<<uint(b)) != 0 {
					return startActive.settings.CaptureBinding(GamepadButtonToken(gamepad.Button(b))) || startActive.opts.Modal
				}
			}
		}
		return false
	}

	handled := false

	nextSX := stickDir(stickX, l.prevStickX)
	nextSY := stickDir(stickY, l.prevStickY)
	if nextSY != l.prevStickY && l.Active() == startActive {
		if nextSY < 0 && l.HandleAction(NavUp) {
			handled = true
		} else if nextSY > 0 && l.HandleAction(NavDown) {
			handled = true
		}
	}
	if nextSX != l.prevStickX && l.Active() == startActive {
		if nextSX < 0 && l.HandleAction(NavLeft) {
			handled = true
		} else if nextSX > 0 && l.HandleAction(NavRight) {
			handled = true
		}
	}
	l.prevStickX = nextSX
	l.prevStickY = nextSY

	btnOrder := []gamepad.Button{
		gamepad.ButtonLB,
		gamepad.ButtonRB,
		gamepad.ButtonDPadUp,
		gamepad.ButtonDPadDown,
		gamepad.ButtonDPadLeft,
		gamepad.ButtonDPadRight,
		gamepad.ButtonSouth,
		gamepad.ButtonEast,
	}
	if startActive.root != nil && startActive.root.oskOpen() {
		btnOrder = append(btnOrder,
			gamepad.ButtonWest,
			gamepad.ButtonNorth,
			gamepad.ButtonLeftStick,
			gamepad.ButtonStart,
		)
	}
	for _, btn := range btnOrder {
		if l.Active() != startActive {
			break
		}
		if risingMask&(1<<uint(btn)) != 0 {
			if l.OnGamepadButton(btn) {
				handled = true
				if startActive.settings != nil && startActive.settings.CapturingAction() != "" {
					break
				}
			}
		}
	}
	return handled
}
