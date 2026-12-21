package gamewidget

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

type tooltipTriggerSource uint8

const (
	tooltipSourceNone tooltipTriggerSource = iota
	tooltipSourcePointer
	tooltipSourceTouch
	tooltipSourceFocus
)

type dragInputMode uint8

const (
	dragModeNone dragInputMode = iota
	dragModePointer
	dragModeGamepad
)

type dragReturnAnim struct {
	preview  Widget
	from     core.Point
	to       core.Point
	elapsed  time.Duration
	duration time.Duration
}

func (a *dragReturnAnim) position() core.Point {
	if a == nil || a.duration <= 0 {
		if a != nil {
			return a.to
		}
		return core.Point{}
	}
	t := clampf(float32(a.elapsed)/float32(a.duration), 0, 1)
	// Smooth ease-out quadratic interpolation back to the source widget.
	eased := 1 - float32((1-t)*(1-t))
	return core.Point{
		X: core.Points(float32(a.from.X) + float32((float32(a.to.X)-float32(a.from.X))*eased)),
		Y: core.Points(float32(a.from.Y) + float32((float32(a.to.Y)-float32(a.from.Y))*eased)),
	}
}

// TooltipWidget returns the currently visible tooltip widget, or nil if no tooltip is open.
func (r *Root) TooltipWidget() Widget {
	if r == nil {
		return nil
	}
	return r.tooltipState.Visible()
}

// TooltipOwner returns the widget whose tooltip is currently visible, or nil.
func (r *Root) TooltipOwner() Widget {
	if r == nil || r.tooltipState.Visible() == nil {
		return nil
	}
	return r.tooltipOwner
}

// TooltipBounds returns the window-space rectangle of the currently visible tooltip, or zero bounds if none is open.
func (r *Root) TooltipBounds() core.Bounds {
	if r == nil || r.tooltipState.Visible() == nil {
		return core.Bounds{}
	}
	if r.tooltipBounds.Size.Width <= 0 && r.tooltipBounds.Size.Height <= 0 && r.bounds.Size.Width > 0 && r.bounds.Size.Height > 0 {
		r.layoutTooltip(r.bounds, r.lastDrawing)
	}
	return r.tooltipBounds
}

// DismissTooltip hides any visible tooltip and resets pending hover or focus tooltip timers.
func (r *Root) DismissTooltip() {
	if r == nil {
		return
	}
	hadVisible := r.tooltipState.Visible() != nil
	r.tooltipOwner = nil
	r.tooltipSpec = Tooltip{}
	r.tooltipSource = tooltipSourceNone
	r.tooltipBounds = core.Bounds{}
	r.tooltipState.Set(nil)
	if hadVisible && r.layers != nil {
		r.layers.syncTooltipLayer(r)
	}
}

// Dragging reports whether a pointer, touch, or gamepad drag is currently active.
func (r *Root) Dragging() bool {
	return r != nil && r.dragState.Active()
}

// DragData returns the payload of the active drag, or nil.
func (r *Root) DragData() any {
	if r == nil || !r.dragState.Active() {
		return nil
	}
	return r.dragState.Data()
}

// DragSourceWidget returns the widget being dragged while a drag is active, or nil.
func (r *Root) DragSourceWidget() Widget {
	if r == nil || !r.dragState.Active() {
		return nil
	}
	return r.dragSourceWidget
}

// DragTargetWidget returns the currently hovered or focused drop target widget during an active drag, or nil.
func (r *Root) DragTargetWidget() Widget {
	if r == nil || !r.dragState.Active() {
		return nil
	}
	return r.dragTargetWidget
}

// DragPreview returns the active drag preview widget (or the returning preview during a cancel animation), or nil.
func (r *Root) DragPreview() Widget {
	if r == nil {
		return nil
	}
	if r.dragState.Active() {
		return r.dragState.Preview()
	}
	if r.dragReturn != nil {
		return r.dragReturn.preview
	}
	return nil
}

// DragPreviewBounds returns the window-space bounds of the active or returning drag preview, or zero bounds if none.
func (r *Root) DragPreviewBounds() core.Bounds {
	if r == nil {
		return core.Bounds{}
	}
	if r.DragPreview() == nil {
		return core.Bounds{}
	}
	if r.dragPreviewBounds.Size.Width <= 0 && r.dragPreviewBounds.Size.Height <= 0 {
		r.layoutDragPreview(r.lastDrawing)
	}
	return r.dragPreviewBounds
}

// DragReturning reports whether a cancelled drag is playing its return animation.
func (r *Root) DragReturning() bool {
	return r != nil && r.dragReturn != nil
}

// CancelDrag cancels any pending or active drag, playing a return animation when an active drag had a preview.
// Returns true if an active drag was cancelled.
func (r *Root) CancelDrag() bool {
	if r == nil {
		return false
	}
	if !r.dragState.Active() {
		if r.dragState.Pending() {
			r.clearPendingDrag()
		}
		return false
	}
	r.cancelActiveDrag(true)
	return true
}

func (r *Root) hasPointerDrag() bool {
	return r != nil && r.dragMode == dragModePointer && (r.dragState.Active() || r.dragState.Pending())
}

func (r *Root) clearPendingDrag() {
	r.dragState.Cancel()
	r.dragMode = dragModeNone
	r.dragSourceWidget = nil
	r.dragTargetWidget = nil
	r.dragTargetAccepted = false
	r.dragPreviewBounds = core.Bounds{}
}

func (r *Root) effectiveSafeBounds(bounds core.Bounds) core.Bounds {
	if r == nil {
		return bounds
	}
	if r.SafeArea.Size.Width > 0 && r.SafeArea.Size.Height > 0 {
		return r.SafeArea
	}
	if r.SafeInsets != (core.Edges{}) {
		return insetBounds(bounds, r.SafeInsets)
	}
	if sc, ok := r.Child.(*ScreenCanvas); ok && sc.SafeArea != (core.Edges{}) {
		insets := sc.SafeArea
		if r.Viewport != nil {
			sx, sy := r.Viewport.ScaleXY()
			insets = core.Edges{
				Top:    core.Points(float32(insets.Top) * sy),
				Right:  core.Points(float32(insets.Right) * sx),
				Bottom: core.Points(float32(insets.Bottom) * sy),
				Left:   core.Points(float32(insets.Left) * sx),
			}
		}
		return insetBounds(bounds, insets)
	}
	if r.inputBridge != nil && r.inputBridge.cx != nil {
		envSafe := core.Untracked(r.inputBridge.cx, r.inputBridge.cx.Env().SafeArea)
		if envSafe != (core.Edges{}) {
			return insetBounds(bounds, envSafe)
		}
	}
	return bounds
}

func (r *Root) updatePointerTooltip(windowPt, virtualPt core.Point, inViewport bool) {
	if r == nil || r.Child == nil || !inViewport || r.dragState.Active() {
		if r != nil && r.tooltipSource == tooltipSourcePointer {
			r.DismissTooltip()
		}
		return
	}
	owner, spec, _ := findTooltipWidget(r.Child, virtualPt)
	if owner == nil {
		if r.tooltipSource == tooltipSourcePointer {
			r.DismissTooltip()
		}
		return
	}
	if r.tooltipOwner == owner && r.tooltipSource == tooltipSourcePointer && sameTooltipSpec(r.tooltipSpec, spec) {
		r.tooltipPointer = windowPt
		if r.tooltipState.Visible() != nil && r.bounds.Size.Width > 0 && r.bounds.Size.Height > 0 {
			r.layoutTooltip(r.bounds, r.lastDrawing)
		}
		return
	}
	hadVisible := r.tooltipState.Visible() != nil
	r.tooltipOwner = owner
	r.tooltipSpec = spec
	r.tooltipSource = tooltipSourcePointer
	r.tooltipPointer = windowPt
	r.tooltipBounds = core.Bounds{}
	specCopy := spec
	r.tooltipState.Set(&specCopy)
	if hadVisible && r.layers != nil {
		r.layers.syncTooltipLayer(r)
	}
}

func (r *Root) triggerTouchTooltip(windowPt core.Point) bool {
	if r == nil || r.Child == nil || r.dragState.Active() {
		return false
	}
	vp, ok := r.mapPoint(windowPt)
	if !ok {
		return false
	}
	owner, spec, _ := findTooltipWidget(r.Child, vp)
	if owner == nil {
		return false
	}
	r.clearPointerState()
	r.tooltipOwner = owner
	r.tooltipSpec = spec
	r.tooltipSource = tooltipSourceTouch
	r.tooltipPointer = windowPt
	r.tooltipBounds = core.Bounds{}
	specCopy := spec
	r.tooltipState.Set(&specCopy)
	if r.tooltipState.ShowNow() == nil {
		r.DismissTooltip()
		return false
	}
	if r.bounds.Size.Width > 0 && r.bounds.Size.Height > 0 {
		r.layoutTooltip(r.bounds, r.lastDrawing)
	}
	if r.layers != nil {
		r.layers.syncTooltipLayer(r)
	}
	return true
}

func (r *Root) updateFocusTooltip(next Widget) {
	if r == nil || r.dragState.Active() {
		return
	}
	if next == nil {
		if r.tooltipSource == tooltipSourceFocus {
			r.DismissTooltip()
		}
		return
	}
	spec, ok := widgetTooltipSpec(next)
	if !ok {
		if r.tooltipSource == tooltipSourceFocus {
			r.DismissTooltip()
		}
		return
	}
	if r.tooltipOwner == next && r.tooltipSource == tooltipSourceFocus && sameTooltipSpec(r.tooltipSpec, spec) {
		return
	}
	hadVisible := r.tooltipState.Visible() != nil
	r.tooltipOwner = next
	r.tooltipSpec = spec
	r.tooltipSource = tooltipSourceFocus
	r.tooltipPointer = core.Point{}
	r.tooltipBounds = core.Bounds{}
	specCopy := spec
	r.tooltipState.Set(&specCopy)
	if hadVisible && r.layers != nil {
		r.layers.syncTooltipLayer(r)
	}
}

func sameTooltipSpec(a, b Tooltip) bool {
	return a.Text == b.Text &&
		a.Delay == b.Delay &&
		a.Placement == b.Placement &&
		a.Offset == b.Offset &&
		(a.Content == nil) == (b.Content == nil)
}

func (r *Root) updateTooltipAndDrag(dt time.Duration) bool {
	if r == nil || dt <= 0 {
		return false
	}
	changed := false
	if r.tooltipOwner != nil && !r.dragState.Active() {
		if !r.isTooltipOwnerValid(r.tooltipOwner) {
			r.DismissTooltip()
			changed = true
		} else if r.tooltipState.Visible() == nil {
			if r.tooltipState.Tick(dt) != nil {
				if r.bounds.Size.Width > 0 && r.bounds.Size.Height > 0 {
					r.layoutTooltip(r.bounds, r.lastDrawing)
				}
				if r.layers != nil {
					r.layers.syncTooltipLayer(r)
				}
				changed = true
			}
		}
	}
	if r.dragReturn != nil {
		r.dragReturn.elapsed += dt
		if r.dragReturn.elapsed >= r.dragReturn.duration {
			r.dragReturn = nil
			r.dragPreviewBounds = core.Bounds{}
		} else {
			r.layoutDragPreview(r.lastDrawing)
		}
		changed = true
	}
	return changed
}

func (r *Root) isTooltipOwnerValid(owner Widget) bool {
	if r == nil || owner == nil || r.Child == nil || owner.spec().Hidden || isDisabled(owner) {
		return false
	}
	if rawPointerFilter(owner) == PointerIgnore {
		return false
	}
	if !visibleWidgetContainsTarget(r.Child, owner) {
		return false
	}
	_, ok := widgetTooltipSpec(owner)
	return ok
}

func (r *Root) layoutTooltip(bounds core.Bounds, d *core.Drawing) {
	tipWidget := r.tooltipState.Visible()
	if tipWidget == nil || r.tooltipOwner == nil || bounds.Size.Width <= 0 || bounds.Size.Height <= 0 {
		r.tooltipBounds = core.Bounds{}
		return
	}
	th := r.themeWithDrawing(d)
	safe := r.effectiveSafeBounds(bounds)
	// Constrain default text tooltips to a readable width inside safe bounds before measuring wrapped lines.
	if p, ok := tipWidget.(*Panel); ok && r.tooltipSpec.Content == nil {
		maxW := float32(320)
		if sw := float32(safe.Size.Width); sw > 0 && sw < maxW {
			maxW = sw
		}
		sz := tipWidget.measure(&th)
		if float32(sz.Width) > maxW && maxW > 0 {
			p.Width = maxW
		} else {
			p.Width = 0
		}
	}
	sz := tipWidget.measure(&th)
	anchor := r.widgetWindowBounds(r.tooltipOwner.Bounds())
	placement := r.tooltipSpec.Placement
	if r.tooltipSource == tooltipSourceTouch || r.tooltipSource == tooltipSourceFocus {
		placement = TooltipAnchorWidget
	}
	res := PlaceTooltip(sz, anchor, r.tooltipPointer, placement, r.tooltipSpec.Offset, safe)
	tipWidget.layout(res.Bounds, &th)
	r.tooltipBounds = res.Bounds
}

func (r *Root) drawTooltipOverlay(d *core.Drawing, bounds core.Bounds) {
	if r == nil || d == nil {
		return
	}
	tipWidget := r.tooltipState.Visible()
	if tipWidget == nil || r.tooltipOwner == nil {
		return
	}
	r.layoutTooltip(bounds, d)
	if r.tooltipBounds.Size.Width <= 0 || r.tooltipBounds.Size.Height <= 0 {
		return
	}
	th := r.themeWithDrawing(d)
	d.Save()
	r.drawWidget(d, tipWidget, &th, 1)
	d.Restore()
}

func (r *Root) widgetCenterWindow(w Widget) core.Point {
	if r == nil || w == nil {
		return core.Point{}
	}
	wb := r.widgetWindowBounds(w.Bounds())
	return core.Point{
		X: wb.Origin.X + core.Points(float32(wb.Size.Width)/2),
		Y: wb.Origin.Y + core.Points(float32(wb.Size.Height)/2),
	}
}

func (r *Root) tryBeginPointerDrag(windowPt, virtualPt core.Point) bool {
	if r == nil || r.Child == nil {
		return false
	}
	srcWidget, src := findDragSourceWidget(r.Child, virtualPt)
	if srcWidget == nil || src == nil || !src.hasData() {
		return false
	}
	r.dragReturn = nil
	r.dragSourceWidget = srcWidget
	r.dragTargetWidget = nil
	r.dragTargetAccepted = false
	r.dragMode = dragModePointer
	r.dragState.Begin(src, windowPt)
	return true
}

func (r *Root) handlePointerDragMove(windowPt, virtualPt core.Point, inViewport bool) (handled bool) {
	if !r.hasPointerDrag() {
		return false
	}
	wasActive := r.dragState.Active()
	nowActive := r.dragState.Move(windowPt)
	if !nowActive {
		return false
	}
	if !wasActive {
		// Drag just crossed slop: cancel pending click/scroll/custom capture and dismiss tooltip.
		r.touchMoved = true
		r.DismissTooltip()
		r.cancelCustomPointer()
		clearListPress(r.pressed)
		r.pressed = nil
		r.dragging = nil
		r.clearSelectingRich()
		if r.scrollDrag != nil {
			r.scrollDrag.cancelDrag()
			r.scrollDrag = nil
		}
		if r.scrollBoxDrag != nil {
			r.scrollBoxDrag.cancelDrag()
			r.scrollBoxDrag = nil
		}
		if r.splitDrag != nil {
			r.splitDrag.cancelDrag()
			r.splitDrag = nil
		}
		if r.colorDrag != nil {
			r.colorDrag.cancelDrag()
			r.colorDrag = nil
		}
		if src := r.dragState.Source(); src != nil && src.OnDragStart != nil {
			src.OnDragStart(r.dragState.Data())
		}
	}
	r.updatePointerDropTarget(virtualPt, inViewport)
	r.layoutDragPreview(r.lastDrawing)
	return true
}

func (r *Root) updatePointerDropTarget(virtualPt core.Point, inViewport bool) {
	if !inViewport || r.Child == nil {
		r.dragTargetWidget = nil
		r.dragTargetAccepted = r.dragState.SetTarget(nil)
		return
	}
	targetWidget, target := findDropTargetWidget(r.Child, virtualPt)
	r.dragTargetWidget = targetWidget
	r.dragTargetAccepted = r.dragState.SetTarget(target)
}

func (r *Root) handlePointerDragUp(virtualPt core.Point, inViewport bool) bool {
	if !r.hasPointerDrag() {
		return false
	}
	if !r.dragState.Active() {
		// Released inside slop: not a drag, allow normal click handling to finish.
		r.clearPendingDrag()
		return false
	}
	r.updatePointerDropTarget(virtualPt, inViewport)
	r.finishActiveDrag()
	return true
}

func (r *Root) beginGamepadDrag(w Widget, src *DragSource) bool {
	if r == nil || w == nil || src == nil || !src.hasData() {
		return false
	}
	r.DismissTooltip()
	r.dragReturn = nil
	pos := r.widgetCenterWindow(w)
	if !r.dragState.BeginActive(src, pos) {
		return false
	}
	r.dragMode = dragModeGamepad
	r.dragSourceWidget = w
	r.updateGamepadDragTarget(w)
	if src.OnDragStart != nil {
		src.OnDragStart(r.dragState.Data())
	}
	r.layoutDragPreview(r.lastDrawing)
	return true
}

func (r *Root) updateGamepadDragTarget(focused Widget) {
	if r == nil || !r.dragState.Active() || r.dragMode != dragModeGamepad {
		return
	}
	if focused != nil {
		pos := r.widgetCenterWindow(focused)
		r.dragState.Move(pos)
		drop := widgetDropTarget(focused)
		r.dragTargetWidget = focused
		if drop == nil {
			r.dragTargetWidget = nil
		}
		r.dragTargetAccepted = r.dragState.SetTarget(drop)
	} else {
		r.dragTargetWidget = nil
		r.dragTargetAccepted = r.dragState.SetTarget(nil)
	}
	r.layoutDragPreview(r.lastDrawing)
}

func (r *Root) confirmGamepadDrag() bool {
	if r == nil || !r.dragState.Active() || r.dragMode != dragModeGamepad {
		return false
	}
	r.updateGamepadDragTarget(r.focused)
	r.finishActiveDrag()
	return true
}

func (r *Root) finishActiveDrag() {
	src := r.dragState.Source()
	data := r.dragState.Data()
	preview := r.dragState.Preview()
	fromPos := r.dragState.Position()
	toPos := r.dragState.StartPosition()
	if r.dragSourceWidget != nil {
		toPos = r.widgetCenterWindow(r.dragSourceWidget)
	}
	accepted := r.dragTargetWidget != nil && r.dragTargetAccepted && r.dragState.End()
	if !accepted {
		r.dragState.Cancel()
	}
	r.dragMode = dragModeNone
	r.dragSourceWidget = nil
	r.dragTargetWidget = nil
	r.dragTargetAccepted = false
	r.dragPreviewBounds = core.Bounds{}
	if accepted {
		if src != nil && src.OnDragComplete != nil {
			src.OnDragComplete(data)
		}
		return
	}
	r.startDragReturn(src, preview, fromPos, toPos)
	if src != nil && src.OnDragCancel != nil {
		src.OnDragCancel(data)
	}
}

func (r *Root) cancelActiveDrag(animate bool) {
	src := r.dragState.Source()
	data := r.dragState.Data()
	preview := r.dragState.Preview()
	fromPos := r.dragState.Position()
	toPos := r.dragState.StartPosition()
	if r.dragSourceWidget != nil {
		toPos = r.widgetCenterWindow(r.dragSourceWidget)
	}
	r.dragState.Cancel()
	r.dragMode = dragModeNone
	r.dragSourceWidget = nil
	r.dragTargetWidget = nil
	r.dragTargetAccepted = false
	r.dragPreviewBounds = core.Bounds{}
	if animate {
		r.startDragReturn(src, preview, fromPos, toPos)
	} else {
		r.dragReturn = nil
	}
	if src != nil && src.OnDragCancel != nil {
		src.OnDragCancel(data)
	}
}

func (r *Root) startDragReturn(src *DragSource, preview Widget, from, to core.Point) {
	if preview == nil {
		r.dragReturn = nil
		return
	}
	dur := DefaultDragReturnDuration
	if src != nil {
		dur = src.effectiveReturnDuration()
	}
	r.dragReturn = &dragReturnAnim{
		preview:  preview,
		from:     from,
		to:       to,
		duration: dur,
	}
	r.layoutDragPreview(r.lastDrawing)
}

func (r *Root) layoutDragPreview(d *core.Drawing) {
	var preview Widget
	var pos core.Point
	switch {
	case r.dragState.Active():
		preview = r.dragState.Preview()
		pos = r.dragState.Position()
	case r.dragReturn != nil:
		preview = r.dragReturn.preview
		pos = r.dragReturn.position()
	default:
		r.dragPreviewBounds = core.Bounds{}
		return
	}
	if preview == nil {
		r.dragPreviewBounds = core.Bounds{}
		return
	}
	th := r.themeWithDrawing(d)
	sz := preview.measure(&th)
	w := sanitizeNonNeg32(float32(sz.Width))
	h := sanitizeNonNeg32(float32(sz.Height))
	if w <= 0 {
		w = 40
	}
	if h <= 0 {
		h = 40
	}
	b := core.Bounds{
		Origin: core.Point{
			X: core.Points(float32(pos.X) - float32(w/2)),
			Y: core.Points(float32(pos.Y) - float32(h/2)),
		},
		Size: core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
	preview.layout(b, &th)
	r.dragPreviewBounds = b
}

func (r *Root) drawDragPreviewOverlay(d *core.Drawing) {
	if r == nil || d == nil {
		return
	}
	preview := r.DragPreview()
	if preview == nil {
		return
	}
	r.layoutDragPreview(d)
	if r.dragPreviewBounds.Size.Width <= 0 || r.dragPreviewBounds.Size.Height <= 0 {
		return
	}
	th := r.themeWithDrawing(d)
	d.Save()
	r.drawWidget(d, preview, &th, 0.92)
	d.Restore()
}

func widgetPointMatch(w Widget, local core.Point) bool {
	if ht, ok := w.(customHitTestWidget); ok {
		return ht.hitTestPoint(local)
	}
	b := w.Bounds()
	return b.Size.Width > 0 && b.Size.Height > 0 && b.Contains(local)
}

func findTooltipWidget(w Widget, p core.Point) (owner Widget, spec Tooltip, blocked bool) {
	if w == nil || w.spec().Hidden || !isFinitePoint(p) {
		return nil, Tooltip{}, false
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return nil, Tooltip{}, false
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
			if ow, sp, blk := findTooltipWidget(children[i], local); ow != nil || blk {
				return ow, sp, blk
			}
		}
	}
	if isDisabled(w) || rawPointerFilter(w) == PointerIgnore {
		return nil, Tooltip{}, false
	}
	if !widgetPointMatch(w, local) {
		return nil, Tooltip{}, false
	}
	if sp, ok := widgetTooltipSpec(w); ok {
		return w, sp, true
	}
	if EffectivePointerFilter(w) == PointerStop {
		return nil, Tooltip{}, true
	}
	return nil, Tooltip{}, false
}

func findDragSourceWidget(w Widget, p core.Point) (Widget, *DragSource) {
	srcW, src, _ := findDragSourceWalk(w, p)
	return srcW, src
}

func findDragSourceWalk(w Widget, p core.Point) (Widget, *DragSource, bool) {
	if w == nil || w.spec().Hidden || !isFinitePoint(p) {
		return nil, nil, false
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return nil, nil, false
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
			if sw, src, blk := findDragSourceWalk(children[i], local); sw != nil || blk {
				return sw, src, blk
			}
		}
	}
	if isDisabled(w) || rawPointerFilter(w) == PointerIgnore {
		return nil, nil, false
	}
	if !widgetPointMatch(w, local) {
		return nil, nil, false
	}
	if src := widgetDragSource(w); src != nil && src.hasData() && rawPointerFilter(w) != PointerPass {
		return w, src, true
	}
	if EffectivePointerFilter(w) == PointerStop {
		return nil, nil, true
	}
	return nil, nil, false
}

func findDropTargetWidget(w Widget, p core.Point) (Widget, *DropTarget) {
	tw, dt, _ := findDropTargetWalk(w, p)
	return tw, dt
}

func findDropTargetWalk(w Widget, p core.Point) (Widget, *DropTarget, bool) {
	if w == nil || w.spec().Hidden || !isFinitePoint(p) {
		return nil, nil, false
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return nil, nil, false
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
			if tw, dt, blk := findDropTargetWalk(children[i], local); tw != nil || blk {
				return tw, dt, blk
			}
		}
	}
	if isDisabled(w) || rawPointerFilter(w) == PointerIgnore {
		return nil, nil, false
	}
	if !widgetPointMatch(w, local) {
		return nil, nil, false
	}
	if dt := widgetDropTarget(w); dt != nil {
		return w, dt, true
	}
	if EffectivePointerFilter(w) == PointerStop {
		return nil, nil, true
	}
	return nil, nil, false
}
