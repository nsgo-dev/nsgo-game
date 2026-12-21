package gamewidget

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// PointerFilter controls whether a widget consumes a pointer press, reports it while letting it propagate, or ignores it.
type PointerFilter uint8

const (
	// PointerDefault selects each widget's default pointer behavior:
	// interactive widgets, drag sources, and panels with an explicit background stop pointers;
	// layout-only containers and decorative widgets ignore pointers unless a filter is set.
	PointerDefault PointerFilter = iota
	// PointerStop reports a hit and stops it from reaching the widget's parents and the world.
	PointerStop
	// PointerPass reports a hit and lets it continue to the widget's parents and the world.
	PointerPass
	// PointerIgnore does not report a hit at all.
	PointerIgnore
)

// String returns the canonical lowercase name of f ("default", "stop", "pass", or "ignore").
func (f PointerFilter) String() string {
	switch f {
	case PointerStop:
		return "stop"
	case PointerPass:
		return "pass"
	case PointerIgnore:
		return "ignore"
	default:
		return "default"
	}
}

// ParsePointerFilter parses the screen-file spelling of a pointer filter.
// Empty values return PointerStop.
func ParsePointerFilter(value string) (PointerFilter, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "stop":
		return PointerStop, true
	case "pass":
		return PointerPass, true
	case "ignore":
		return PointerIgnore, true
	default:
		return PointerStop, false
	}
}

// parseStrictPointerFilter parses an authored screen-file pointerFilter value without trimming or case folding.
func parseStrictPointerFilter(value string) (PointerFilter, bool) {
	switch value {
	case "":
		return PointerDefault, true
	case "stop":
		return PointerStop, true
	case "pass":
		return PointerPass, true
	case "ignore":
		return PointerIgnore, true
	default:
		return PointerDefault, false
	}
}

// ShouldConsume reports whether a hit should stop propagation to the world, which only PointerStop does, matching ResolvePointerFilter.
func (f PointerFilter) ShouldConsume() bool { return f == PointerStop }

// PointerResult describes a widget hit and whether it should continue to its parent.
type PointerResult struct {
	Hit      bool
	Consumed bool
}

// ResolvePointerFilter applies a widget filter to a hit. Ignore does not claim
// the pointer, Pass reports the hit without consuming it, and Stop consumes it.
func ResolvePointerFilter(filter PointerFilter, hit bool) PointerResult {
	if !hit || filter == PointerIgnore {
		return PointerResult{}
	}
	return PointerResult{Hit: true, Consumed: filter == PointerStop}
}

type widgetInteraction struct {
	filter      *PointerFilter
	tooltip     **Tooltip
	tooltipText *string
	drag        **DragSource
	drop        **DropTarget
}

func widgetInteractionOf(w Widget) (widgetInteraction, bool) {
	switch v := w.(type) {
	case *Panel:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *VBox:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *HBox:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Label:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Button:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Toggle:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Slider:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ProgressBar:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ImageProgress:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Spacer:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *List:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Custom:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *CustomContainer:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Grid:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Flow:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *AspectBox:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Scroll:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ScrollList:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Tabs:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Dropdown:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *MenuButton:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *TextField:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *TextArea:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *RichLabel:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ColorRect:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *SpriteRow:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Image:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *TouchStick:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *TouchButton:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ScreenCanvas:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *LevelSelect:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *SubViewport3D:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *SplitContainer:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *Tree:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *SpinBox:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ColorPicker:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	case *ColorButton:
		return widgetInteraction{&v.PointerFilter, &v.Tooltip, &v.TooltipText, &v.Drag, &v.Drop}, true
	default:
		return widgetInteraction{}, false
	}
}

func rawPointerFilter(w Widget) PointerFilter {
	if meta, ok := widgetInteractionOf(w); ok && meta.filter != nil {
		return *meta.filter
	}
	return PointerDefault
}

func setWidgetPointerFilter(w Widget, pf PointerFilter) {
	if meta, ok := widgetInteractionOf(w); ok && meta.filter != nil {
		*meta.filter = pf
	}
}

func setWidgetTooltipText(w Widget, text string) {
	if meta, ok := widgetInteractionOf(w); ok && meta.tooltipText != nil {
		*meta.tooltipText = text
	}
}

func widgetDragSource(w Widget) *DragSource {
	if meta, ok := widgetInteractionOf(w); ok && meta.drag != nil {
		return *meta.drag
	}
	return nil
}

func widgetDropTarget(w Widget) *DropTarget {
	if meta, ok := widgetInteractionOf(w); ok && meta.drop != nil {
		return *meta.drop
	}
	return nil
}

func widgetTooltipSpec(w Widget) (Tooltip, bool) {
	meta, ok := widgetInteractionOf(w)
	if !ok {
		return Tooltip{}, false
	}
	if meta.tooltip != nil && *meta.tooltip != nil {
		tip := **meta.tooltip
		if tip.Content != nil || tip.Text != "" {
			return tip, true
		}
	}
	if meta.tooltipText != nil && *meta.tooltipText != "" {
		return Tooltip{Text: *meta.tooltipText}, true
	}
	return Tooltip{}, false
}

func panelHasExplicitBackground(p *Panel) bool {
	if p == nil {
		return false
	}
	if p.DrawBackground != nil || p.FrameDrawer != nil || p.NineSlice != nil || p.Backdrop.Active() {
		return true
	}
	return p.Background != 0 && p.Background != core.Transparent
}

// EffectivePointerFilter returns the resolved PointerFilter (PointerStop, PointerPass, or PointerIgnore) for w.
// Hidden or disabled widgets always resolve to PointerIgnore.
func EffectivePointerFilter(w Widget) PointerFilter {
	if w == nil || w.spec().Hidden || isDisabled(w) {
		return PointerIgnore
	}
	raw := rawPointerFilter(w)
	if raw != PointerDefault {
		return raw
	}
	if w.focusable() || isPointerCustom(w) || isInteractiveSubViewport3D(w) {
		return PointerStop
	}
	if src := widgetDragSource(w); src != nil && src.hasData() {
		return PointerStop
	}
	if p, ok := w.(*Panel); ok && panelHasExplicitBackground(p) {
		return PointerStop
	}
	return PointerIgnore
}
