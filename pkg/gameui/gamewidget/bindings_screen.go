package gamewidget

import (
	"fmt"
	"maps"
	"slices"
)

// ApplyBindings applies registered screen bindings and subscribes to future changes.
// Calling it again first removes subscriptions installed by the previous call.
func (s *BuiltScreen) ApplyBindings(bindings *Bindings) error {
	if s == nil {
		return nil
	}
	for _, stop := range s.bindingStops {
		stop()
	}
	s.bindingStops = nil
	if bindings == nil {
		return nil
	}
	// Validate the built records rather than s.Doc so bindings that come from expanded prefab instances are checked too.
	for i := range s.records {
		if err := validateNodeBindings(s.records[i].doc, bindings); err != nil {
			return err
		}
	}
	for i := range s.records {
		rec := &s.records[i]
		for _, property := range slices.Sorted(maps.Keys(rec.doc.Bind)) {
			path := rec.doc.Bind[property]
			apply := func(value any) { applyBindingValue(rec, property, value) }
			if value, ok := bindings.Get(path); ok {
				apply(value)
			}
			stop, err := bindings.Subscribe(path, apply)
			if err != nil {
				return err
			}
			s.bindingStops = append(s.bindingStops, stop)
		}
	}
	return nil
}

// Dispose releases subscriptions owned by the screen. It is safe to call more than once and leaves the widgets at their current values.
func (s *BuiltScreen) Dispose() {
	if s == nil {
		return
	}
	for _, stop := range s.bindingStops {
		stop()
	}
	s.bindingStops = nil
}

func applyBindingValue(rec *builtNodeRecord, property string, value any) {
	w := rec.widget
	switch property {
	case "text":
		valueText := fmt.Sprint(value)
		switch x := w.(type) {
		case *Label:
			x.Text = valueText
		case *Button:
			x.Text = valueText
		case *TouchButton:
			x.Text = valueText
		case *ColorButton:
			x.Text = valueText
		}
	case "visible":
		if visible, ok := value.(bool); ok {
			// Same bookkeeping as SetHidden: a node filtered out by deviceClasses stays hidden until its class matches again.
			rec.appHidden = !visible
			setWidgetHidden(w, rec.appHidden || rec.deviceHidden)
		}
	case "count":
		if n, ok := bindingInt(value); ok {
			if sr, ok := w.(*SpriteRow); ok && n >= 0 {
				sr.Count = n
			}
		}
	case "value":
		if n, ok := bindingFloat(value); ok {
			switch x := w.(type) {
			case *ImageProgress:
				x.Value = n
			case *ProgressBar:
				x.Value = n
			case *Slider:
				x.SetValue(n)
			case *SpinBox:
				x.SetValue(float64(n))
			}
		}
	case "enabled":
		if enabled, ok := value.(bool); ok {
			setWidgetDisabled(w, !enabled)
		}
	case "state":
		if checked, ok := value.(bool); ok {
			if toggle, ok := w.(*Toggle); ok {
				toggle.Checked = checked
			}
		}
	}
}

func bindingInt(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		return n, true
	case int8:
		return int(n), true
	case int16:
		return int(n), true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint:
		return int(n), true
	case uint8:
		return int(n), true
	case uint16:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		return int(n), true
	}
	return 0, false
}

func bindingFloat(value any) (float32, bool) {
	switch n := value.(type) {
	case float32:
		return n, true
	case float64:
		return float32(n), true
	case int:
		return float32(n), true
	case int64:
		return float32(n), true
	}
	return 0, false
}

func setWidgetDisabled(w Widget, disabled bool) {
	switch x := w.(type) {
	case *Button:
		x.Disabled = disabled
	case *TouchButton:
		x.Disabled = disabled
	case *Slider:
		x.Disabled = disabled
	case *Toggle:
		x.Disabled = disabled
	case *TextField:
		x.Disabled = disabled
	case *TextArea:
		x.Disabled = disabled
	case *SubViewport3D:
		x.Disabled = disabled
	case *SplitContainer:
		x.Disabled = disabled
	case *Tree:
		x.Disabled = disabled
	case *SpinBox:
		x.Disabled = disabled
	case *ColorPicker:
		x.Disabled = disabled
	case *ColorButton:
		x.Disabled = disabled
	}
}
