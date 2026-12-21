package gamewidget

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// CanvasNodes returns the visible, screen-reader nodes in a built screen. Nodes use the widget ID as their stable CanvasNode ID, carry bounds in the canvas coordinates from the last Layout or Draw call, and are ordered from top to bottom, then left to right. Call it after Layout or Draw and add each node to the canvas drawing with Drawing.Node.
func (s *BuiltScreen) CanvasNodes() []core.CanvasNode {
	if s == nil {
		return nil
	}
	var visible map[Widget]struct{}
	if s.Root != nil && s.Root.Child != nil {
		visible = make(map[Widget]struct{}, len(s.records))
		collectVisibleWidgets(s.Root.Child, visible)
	}
	nodes := make([]core.CanvasNode, 0, len(s.records))
	for _, rec := range s.records {
		if rec.widget == nil || widgetHidden(rec.widget) {
			continue
		}
		if visible != nil {
			if _, ok := visible[rec.widget]; !ok {
				continue
			}
		}
		n, ok := canvasNodeForWidget(rec.widget)
		if !ok {
			continue
		}
		n.ID = rec.doc.ID
		n.Bounds = canvasBoundsForScreen(s, n.Bounds)
		nodes = append(nodes, n)
	}
	slices.SortStableFunc(nodes, func(a, b core.CanvasNode) int {
		ay, by := float32(a.Bounds.Origin.Y), float32(b.Bounds.Origin.Y)
		if ay != by {
			if ay < by {
				return -1
			}
			return 1
		}
		ax, bx := float32(a.Bounds.Origin.X), float32(b.Bounds.Origin.X)
		if ax < bx {
			return -1
		}
		if ax > bx {
			return 1
		}
		return 0
	})
	return nodes
}

func collectVisibleWidgets(w Widget, out map[Widget]struct{}) {
	if w == nil || w.spec().Hidden {
		return
	}
	out[w] = struct{}{}
	for _, c := range w.childWidgets() {
		collectVisibleWidgets(c, out)
	}
}

func canvasBoundsForScreen(s *BuiltScreen, b core.Bounds) core.Bounds {
	if s == nil || s.Root == nil || s.Root.Viewport == nil {
		return b
	}
	sx, sy := s.Root.Viewport.ScaleXY()
	if sx <= 0 || sy <= 0 {
		return b
	}
	origin := s.Root.Viewport.VirtualToWindow(b.Origin)
	rootOrigin := s.Root.Bounds().Origin
	return core.Bounds{
		Origin: core.Point{
			X: rootOrigin.X + origin.X,
			Y: rootOrigin.Y + origin.Y,
		},
		Size: core.Size{
			Width:  core.Points(float32(b.Size.Width) * sx),
			Height: core.Points(float32(b.Size.Height) * sy),
		},
	}
}

// HandleCanvasAccessibilityAction dispatches an assistive-technology action received from a Canvas to the matching widget. It returns false when the node is unknown, hidden, disabled, or does not support the action.
func (s *BuiltScreen) HandleCanvasAccessibilityAction(ev core.CanvasActionEvent) bool {
	if s == nil || s.Root == nil || ev.NodeID == "" {
		return false
	}
	for _, rec := range s.records {
		if rec.doc.ID != ev.NodeID || rec.widget == nil || widgetHidden(rec.widget) {
			continue
		}
		if !s.Root.SetFocus(rec.widget) {
			return false
		}
		switch ev.Action {
		case core.ActionActivate:
			return s.Root.Activate()
		case core.ActionIncrement:
			if ev.HasValue {
				if slider, ok := rec.widget.(*Slider); ok && !slider.Disabled {
					return slider.SetValue(ev.Value)
				}
				if spin, ok := rec.widget.(*SpinBox); ok && !spin.Disabled {
					return spin.SetValue(float64(ev.Value))
				}
			}
			return s.Root.Adjust(1)
		case core.ActionDecrement:
			if ev.HasValue {
				if slider, ok := rec.widget.(*Slider); ok && !slider.Disabled {
					return slider.SetValue(ev.Value)
				}
				if spin, ok := rec.widget.(*SpinBox); ok && !spin.Disabled {
					return spin.SetValue(float64(ev.Value))
				}
			}
			return s.Root.Adjust(-1)
		default:
			return false
		}
	}
	return false
}

func canvasNodeForWidget(w Widget) (core.CanvasNode, bool) {
	if w == nil || w.spec().Hidden {
		return core.CanvasNode{}, false
	}
	n := core.CanvasNode{Bounds: w.Bounds()}
	switch v := w.(type) {
	case *Label:
		n.Role, n.Label = core.RoleText, v.Text
	case *Button:
		n.Role, n.Label, n.Disabled = core.RoleButton, v.Text, v.Disabled
	case *TouchButton:
		n.Role, n.Label, n.Disabled = core.RoleButton, v.Text, v.Disabled
	case *Toggle:
		n.Role, n.Label, n.Disabled = core.RoleCheckbox, v.Label, v.Disabled
		if v.Checked {
			n.Checked = core.CheckedTrue
		} else {
			n.Checked = core.CheckedFalse
		}
	case *Slider:
		n.Role, n.Label, n.Disabled = core.RoleAdjustable, v.Label, v.Disabled
		min, max := v.boundsRange()
		n.Value, n.Min, n.Max, n.Step = v.Value, min, max, v.effectiveStep()
	case *SpinBox:
		n.Role, n.Label, n.Disabled = core.RoleAdjustable, v.DisplayText(), v.Disabled
		minV, maxV := v.boundsRange()
		n.Value, n.Min, n.Max, n.Step = float32(v.clampedValue()), float32(minV), float32(maxV), float32(v.effectiveStep())
	case *ColorButton:
		n.Role, n.Label, n.Disabled = core.RoleButton, v.displayLabel(), v.Disabled
	case *ColorPicker:
		n.Role, n.Label, n.Disabled = core.RoleGroup, v.Hex(), v.Disabled
	case *Tree:
		n.Role, n.Disabled = core.RoleListbox, v.Disabled
		if sel := v.SelectedItem(); sel != nil {
			n.Label = sel.Text
		} else if len(v.ColumnTitles) > 0 {
			n.Label = v.ColumnTitles[0]
		}
	case *SplitContainer:
		n.Role, n.Disabled = core.RoleAdjustable, !v.IsDraggable()
		if gb := v.GrabberBounds(); gb.Size.Width > 0 && gb.Size.Height > 0 {
			n.Bounds = gb
		}
		n.Min, n.Max, n.Step = 0, 1, defaultSplitKeyStep
		n.Value = v.EffectiveRatio()
	case *ProgressBar:
		n.Role, n.Label = core.RoleProgressBar, v.Label
		n.Min, n.Max = progressBounds(v.Min, v.Max)
		n.Value = v.Value
	case *ImageProgress:
		n.Role = core.RoleProgressBar
		n.Min, n.Max = progressBounds(v.Min, v.Max)
		n.Value = v.Value
	case *TextField:
		n.Role, n.Disabled = core.RoleTextField, v.Disabled
		if v.Placeholder != "" {
			n.Label = v.Placeholder
		} else if !v.Secret {
			n.Label = v.Text
		}
	case *TextArea:
		n.Role, n.Disabled = core.RoleTextField, v.Disabled
		if v.Placeholder != "" {
			n.Label = v.Placeholder
		} else {
			n.Label = v.Text
		}
	default:
		return core.CanvasNode{}, false
	}
	if n.Label == "" && n.Role == core.RoleText {
		return core.CanvasNode{}, false
	}
	return n, true
}

func progressBounds(min, max float32) (float32, float32) {
	if min == 0 && max == 0 {
		return 0, 1
	}
	if max < min {
		return max, min
	}
	return min, max
}
