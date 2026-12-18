//go:build !release

package mcpui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	schemaUITree = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"include_hidden": {"type": "boolean", "description": "Include hidden widgets in the returned tree (default true)."}
		}
	}`)
	schemaUIActivate = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"required": ["target"],
		"properties": {
			"target": {"type": "string", "description": "Widget path, ID, or unique label to activate."},
			"action": {
				"type": "object",
				"additionalProperties": false,
				"required": ["kind"],
				"properties": {
					"kind": {"type": "string", "description": "Action kind: press, click, toggle, set, set_value, slider, select, or focus."},
					"value": {"type": "string", "description": "Optional value payload (number for slider, bool for toggle, index or item name for list/dropdown, text for text_field)."}
				}
			},
			"kind": {"type": "string", "description": "Shorthand action kind when action object is omitted."},
			"value": {"type": "string", "description": "Shorthand action value when action object is omitted."}
		}
	}`)
)

type binding struct {
	bridge *mcp.Bridge
	cfg    Config
}

// Attach registers game_ui_tree and game_ui_activate on bridge. Passing a nil
// bridge is a no-op returning nil. Call Attach on the engine goroutine
// alongside mcp.Attach.
func Attach(bridge *mcp.Bridge, cfg Config) error {
	if bridge == nil {
		return nil
	}
	b := &binding{bridge: bridge, cfg: cfg}
	return bridge.RegisterTools(
		automation.Tool{
			Name:        ToolUITree,
			Description: "Inspect the running game UI widget tree with stable paths, IDs, kinds, labels, virtual and game-space rectangles, visibility, enabled, focus, and value state.",
			InputSchema: schemaUITree,
			Handler:     b.handleUITree,
		},
		automation.Tool{
			Name:        ToolUIActivate,
			Description: "Drive a game UI widget by path, ID, or unique label (press/click, toggle, set_value/slider, select, focus) directly through the widget's own handlers.",
			InputSchema: schemaUIActivate,
			Handler:     b.handleUIActivate,
		},
	)
}

func (b *binding) resolveUI() (root *gameui.Root, built *gameui.BuiltScreen, nav *gameui.SpatialNavigator) {
	if b.cfg.ScreenFunc != nil {
		built = b.cfg.ScreenFunc()
	}
	if built == nil {
		built = b.cfg.Screen
	}

	var settings *gameui.SettingsMenu
	if b.cfg.SettingsFunc != nil {
		settings = b.cfg.SettingsFunc()
	}
	if settings == nil {
		settings = b.cfg.Settings
	}

	if b.cfg.RootFunc != nil {
		root = b.cfg.RootFunc()
	}
	if root == nil {
		root = b.cfg.Root
	}
	if root == nil && built != nil {
		root = built.Root
	}
	if root == nil && settings != nil {
		root = settings.Root()
	}

	if b.cfg.NavigatorFunc != nil {
		nav = b.cfg.NavigatorFunc()
	}
	if nav == nil {
		nav = b.cfg.Navigator
	}
	if nav == nil && built != nil {
		nav = built.Navigator
	}
	if nav == nil && settings != nil {
		nav = settings.Navigator()
	}
	return root, built, nav
}

func (b *binding) resolveScreenViewport() (screen.Viewport, bool) {
	if b.cfg.ViewportFunc != nil {
		vp := b.cfg.ViewportFunc()
		if vp.Width > 0 && vp.Height > 0 {
			return vp, true
		}
	}
	if b.cfg.Viewport != nil && b.cfg.Viewport.Width > 0 && b.cfg.Viewport.Height > 0 {
		return *b.cfg.Viewport, true
	}
	if b.bridge != nil {
		return b.bridge.Viewport()
	}
	return screen.Viewport{}, false
}

func (b *binding) handleUITree(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[struct {
		IncludeHidden *bool `json:"include_hidden"`
	}](raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ToolUITree, err)
	}
	includeHidden := true
	if args.IncludeHidden != nil {
		includeHidden = *args.IncludeHidden
	}

	root, built, _ := b.resolveUI()
	if root != nil {
		snap, _ := b.walkRoot(root, built, includeHidden)
		return snap, nil
	}
	if b.cfg.Provider != nil {
		snap := b.cfg.Provider.Snapshot()
		if !includeHidden {
			filtered := make([]Widget, 0, len(snap.Widgets))
			for _, w := range snap.Widgets {
				if w.Visible || w.Enabled {
					filtered = append(filtered, w)
				}
			}
			snap.Widgets = filtered
		}
		if snap.Widgets == nil {
			snap.Widgets = []Widget{}
		}
		return snap, nil
	}
	return nil, fmt.Errorf("%s: no gameui Root, BuiltScreen, SettingsMenu, or Provider configured", ToolUITree)
}

type activateArgs struct {
	Target string `json:"target"`
	Action *struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"action"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

func (b *binding) handleUIActivate(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[activateArgs](raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ToolUIActivate, err)
	}
	if args.Target == "" {
		return nil, fmt.Errorf("%s: target is required", ToolUIActivate)
	}
	var action Action
	switch {
	case args.Action != nil && (args.Kind != "" || args.Value != ""):
		return nil, fmt.Errorf("%s: specify either action object or top-level kind/value, not both", ToolUIActivate)
	case args.Action != nil:
		action = Action{Kind: args.Action.Kind, Value: args.Action.Value}
	case args.Kind != "":
		action = Action{Kind: args.Kind, Value: args.Value}
	case args.Value != "":
		return nil, fmt.Errorf("%s: kind is required when value is specified", ToolUIActivate)
	default:
		action = Action{Kind: "press"}
	}
	if strings.TrimSpace(action.Kind) == "" {
		return nil, fmt.Errorf("%s: action.kind is required", ToolUIActivate)
	}

	root, built, nav := b.resolveUI()
	if root != nil {
		snap, widgetByPath := b.walkRoot(root, built, true)
		matched, err := Find(snap, args.Target)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ToolUIActivate, err)
		}
		w := widgetByPath[matched.Path]
		if w == nil {
			return nil, fmt.Errorf("%s: %w: %s", ToolUIActivate, ErrNotFound, matched.Path)
		}
		if !matched.Visible {
			return nil, fmt.Errorf("%s: %w: %s", ToolUIActivate, ErrHidden, matched.Path)
		}
		if !matched.Enabled {
			return nil, fmt.Errorf("%s: %w: %s", ToolUIActivate, ErrDisabled, matched.Path)
		}
		if err := activateGameUIWidget(root, nav, w, action); err != nil {
			return nil, fmt.Errorf("%s: %w", ToolUIActivate, err)
		}
		// Refresh the matched widget's post-action state only if the same widget instance remains at matched.Path.
		var updated *Widget
		if newRoot, newBuilt, _ := b.resolveUI(); newRoot == root {
			postSnap, postByPath := b.walkRoot(newRoot, newBuilt, true)
			if postByPath[matched.Path] == w {
				if post, err := Find(postSnap, matched.Path); err == nil {
					updated = &post
				}
			}
		}
		return struct {
			Activated string  `json:"activated"`
			Path      string  `json:"path"`
			Action    string  `json:"action"`
			Widget    *Widget `json:"widget,omitempty"`
		}{
			Activated: args.Target,
			Path:      matched.Path,
			Action:    strings.ToLower(strings.TrimSpace(action.Kind)),
			Widget:    updated,
		}, nil
	}

	if b.cfg.Provider != nil {
		if err := Activate(b.cfg.Provider, args.Target, action); err != nil {
			return nil, fmt.Errorf("%s: %w", ToolUIActivate, err)
		}
		return struct {
			Activated string `json:"activated"`
		}{Activated: args.Target}, nil
	}
	return nil, fmt.Errorf("%s: no gameui Root, BuiltScreen, SettingsMenu, or Provider configured", ToolUIActivate)
}

func (b *binding) walkRoot(root *gameui.Root, built *gameui.BuiltScreen, includeHidden bool) (Snapshot, map[string]gameui.Widget) {
	if root == nil || root.Child == nil {
		return Snapshot{Widgets: []Widget{}}, nil
	}
	idByWidget := make(map[gameui.Widget]string)
	if built != nil {
		for id, w := range built.Nodes {
			if w != nil && id != "" {
				idByWidget[w] = id
			}
		}
	}
	vp, hasVP := b.resolveScreenViewport()
	var winSize core.Size
	if b.bridge != nil {
		winSize = b.bridge.ViewSize()
	}
	if (winSize.Width <= 0 || winSize.Height <= 0) && root.Bounds().Size.Width > 0 && root.Bounds().Size.Height > 0 {
		winSize = root.Bounds().Size
	}

	widgetByPath := make(map[string]gameui.Widget)
	visited := make(map[gameui.Widget]bool)
	widgets := make([]Widget, 0, 16)
	focused := root.Focused()

	var walk func(w gameui.Widget, parentPath, seg string, parentHidden bool)
	walk = func(w gameui.Widget, parentPath, seg string, parentHidden bool) {
		if w == nil || visited[w] {
			return
		}
		visited[w] = true
		fullPath := seg
		if parentPath != "" {
			fullPath = parentPath + "/" + seg
		}
		if _, dup := widgetByPath[fullPath]; dup {
			for suffix := 2; ; suffix++ {
				cand := fmt.Sprintf("%s#%d", fullPath, suffix)
				if _, exists := widgetByPath[cand]; !exists {
					fullPath = cand
					break
				}
			}
		}
		info := inspectWidget(w, idByWidget, b.cfg.WidgetID)
		visible := !parentHidden && !info.hidden
		enabled := visible && !info.disabled
		bounds := w.Bounds()
		gameRect := mapRectToGameSpace(bounds, root.Viewport, vp, hasVP, winSize)

		rec := Widget{
			Path:      fullPath,
			ID:        info.id,
			Parent:    parentPath,
			Kind:      info.kind,
			Label:     info.label,
			X:         float32(bounds.Origin.X),
			Y:         float32(bounds.Origin.Y),
			Width:     float32(bounds.Size.Width),
			Height:    float32(bounds.Size.Height),
			Visible:   visible,
			Enabled:   enabled,
			Focused:   focused != nil && focused == w,
			Focusable: info.focusable && enabled,
			Value:     info.value,
			Checked:   info.checked,
			Min:       info.minVal,
			Max:       info.maxVal,
			Selected:  info.selected,
			Items:     info.items,
			GameRect:  &gameRect,
		}
		widgetByPath[fullPath] = w
		if includeHidden || visible {
			widgets = append(widgets, rec)
		}

		rawChildren := directChildren(w)
		if len(rawChildren) == 0 {
			return
		}
		children := make([]gameui.Widget, 0, len(rawChildren))
		for _, ch := range rawChildren {
			if ch != nil {
				children = append(children, ch)
			}
		}
		if len(children) == 0 {
			return
		}
		// Count sibling base segments so duplicate unnamed siblings receive stable #1/#2 suffixes.
		counts := make(map[string]int, len(children))
		bases := make([]string, len(children))
		for i, ch := range children {
			ci := inspectWidget(ch, idByWidget, b.cfg.WidgetID)
			base := ci.id
			if base == "" {
				base = ci.kind
			}
			bases[i] = base
			counts[base]++
		}
		seen := make(map[string]int, len(children))
		for i, ch := range children {
			base := bases[i]
			seen[base]++
			childSeg := base
			if counts[base] > 1 {
				childSeg = fmt.Sprintf("%s#%d", base, seen[base])
			}
			walk(ch, fullPath, childSeg, !visible)
		}
	}

	rootInfo := inspectWidget(root.Child, idByWidget, b.cfg.WidgetID)
	rootSeg := rootInfo.id
	if rootSeg == "" {
		rootSeg = rootInfo.kind
	}
	walk(root.Child, "", rootSeg, false)

	return Snapshot{Widgets: widgets}, widgetByPath
}

func mapRectToGameSpace(b core.Bounds, uiVP *gameui.Viewport, screenVP screen.Viewport, hasScreenVP bool, winSize core.Size) Rect {
	if uiVP != nil && uiVP.WindowWidth > 0 && uiVP.WindowHeight > 0 {
		tl := uiVP.VirtualToWindow(b.Origin)
		br := uiVP.VirtualToWindow(core.Point{
			X: b.Origin.X + b.Size.Width,
			Y: b.Origin.Y + b.Size.Height,
		})
		return Rect{
			X:      float32(tl.X),
			Y:      float32(tl.Y),
			Width:  float32(br.X - tl.X),
			Height: float32(br.Y - tl.Y),
		}
	}
	if hasScreenVP && winSize.Width > 0 && winSize.Height > 0 {
		tl := screenVP.GameToView(winSize, b.Origin)
		br := screenVP.GameToView(winSize, core.Point{
			X: b.Origin.X + b.Size.Width,
			Y: b.Origin.Y + b.Size.Height,
		})
		return Rect{
			X:      float32(tl.X),
			Y:      float32(tl.Y),
			Width:  float32(br.X - tl.X),
			Height: float32(br.Y - tl.Y),
		}
	}
	return Rect{
		X:      float32(b.Origin.X),
		Y:      float32(b.Origin.Y),
		Width:  float32(b.Size.Width),
		Height: float32(b.Size.Height),
	}
}

func directChildren(w gameui.Widget) []gameui.Widget {
	if c, ok := w.(gameui.Container); ok {
		return c.ChildWidgets()
	}
	return nil
}

type widgetInfo struct {
	id        string
	kind      string
	label     string
	value     string
	hidden    bool
	disabled  bool
	focusable bool
	checked   *bool
	minVal    *float32
	maxVal    *float32
	selected  *int
	items     []string
}

func inspectWidget(w gameui.Widget, idByWidget map[gameui.Widget]string, customID func(gameui.Widget) string) widgetInfo {
	var info widgetInfo
	if w != nil {
		if id, ok := idByWidget[w]; ok {
			info.id = id
		} else if customID != nil {
			info.id = customID(w)
		}
	}

	switch v := w.(type) {
	case *gameui.Panel:
		info.kind = "panel"
		info.hidden = v.Hidden
	case *gameui.VBox:
		info.kind = "vbox"
		info.hidden = v.Hidden
	case *gameui.HBox:
		info.kind = "hbox"
		info.hidden = v.Hidden
	case *gameui.Grid:
		info.kind = "grid"
		info.hidden = v.Hidden
	case *gameui.Flow:
		info.kind = "flow"
		info.hidden = v.Hidden
	case *gameui.AspectBox:
		info.kind = "aspect_box"
		info.hidden = v.Hidden
	case *gameui.Scroll:
		info.kind = "scroll"
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = !v.Disabled && !v.Hidden
	case *gameui.Tabs:
		info.kind = "tabs"
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = !v.Disabled && !v.Hidden
		sel := v.Selected
		info.selected = &sel
		if count := v.TabCount(); count > 0 {
			info.items = make([]string, 0, count)
			for i := range count {
				info.items = append(info.items, v.Tabs[i].Text)
			}
			if v.Selected >= 0 && v.Selected < count {
				info.value = v.Tabs[v.Selected].Text
			}
		}
	case *gameui.ScreenCanvas:
		info.kind = "screen_canvas"
		info.hidden = v.Hidden
	case *gameui.Label:
		info.kind = "label"
		info.label = v.Text
		info.value = v.Text
		info.hidden = v.Hidden
	case *gameui.Button:
		info.kind = "button"
		info.label = v.Text
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
	case *gameui.TouchButton:
		info.kind = "touch_button"
		info.label = v.Text
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
	case *gameui.Toggle:
		info.kind = "toggle"
		info.label = v.Label
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
		checked := v.Checked
		info.checked = &checked
		info.value = strconv.FormatBool(v.Checked)
	case *gameui.Slider:
		info.kind = "slider"
		info.label = v.Label
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
		minV, maxV := v.Min, v.Max
		if minV == 0 && maxV == 0 {
			minV, maxV = 0, 1
		}
		info.minVal = &minV
		info.maxVal = &maxV
		info.value = strconv.FormatFloat(float64(v.Value), 'f', -1, 32)
	case *gameui.ProgressBar:
		info.kind = "progress_bar"
		info.label = v.Label
		info.hidden = v.Hidden
		minV, maxV := v.Min, v.Max
		if minV == 0 && maxV == 0 {
			minV, maxV = 0, 1
		}
		info.minVal = &minV
		info.maxVal = &maxV
		info.value = strconv.FormatFloat(float64(v.Value), 'f', -1, 32)
	case *gameui.ImageProgress:
		info.kind = "image_progress"
		info.hidden = v.Hidden
		minV, maxV := v.Min, v.Max
		if minV == 0 && maxV == 0 {
			minV, maxV = 0, 1
		}
		info.minVal = &minV
		info.maxVal = &maxV
		info.value = strconv.FormatFloat(float64(v.Value), 'f', -1, 32)
	case *gameui.List:
		info.kind = "list"
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
		sel := v.Selected
		info.selected = &sel
		if len(v.Items) > 0 {
			info.items = append([]string(nil), v.Items...)
			if v.Selected >= 0 && v.Selected < len(v.Items) {
				info.value = v.Items[v.Selected]
			}
		}
	case *gameui.Dropdown:
		info.kind = "dropdown"
		info.label = v.Label
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
		sel := v.Selected
		info.selected = &sel
		info.value = v.SelectedText()
		if len(v.Items) > 0 {
			info.items = make([]string, 0, len(v.Items))
			for _, it := range v.Items {
				if it.Text != "" {
					info.items = append(info.items, it.Text)
				} else {
					info.items = append(info.items, it.ID)
				}
			}
		}
	case *gameui.MenuButton:
		info.kind = "menu_button"
		info.label = v.Text
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
	case *gameui.TextField:
		info.kind = "text_field"
		info.label = v.Placeholder
		if info.id == "" && v.TestID != "" {
			info.id = v.TestID
		}
		if !v.Secret {
			info.value = v.Text
		}
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
	case *gameui.TextArea:
		info.kind = "text_area"
		info.label = v.Placeholder
		if info.id == "" && v.TestID != "" {
			info.id = v.TestID
		}
		info.value = v.Text
		info.hidden = v.Hidden
		info.disabled = v.Disabled
		info.focusable = true
	case *gameui.Spacer:
		info.kind = "spacer"
		info.hidden = v.Hidden
	case *gameui.ColorRect:
		info.kind = "color_rect"
		info.hidden = v.Hidden
	case *gameui.Image:
		info.kind = "image"
		info.hidden = v.Hidden
	case *gameui.SpriteRow:
		info.kind = "sprite_row"
		info.hidden = v.Hidden
	case *gameui.TouchStick:
		info.kind = "touch_stick"
		info.hidden = v.Hidden
	case *gameui.Custom:
		info.kind = "custom"
		info.hidden = v.Hidden
	default:
		info.kind = "widget"
	}
	return info
}

func activateGameUIWidget(root *gameui.Root, nav *gameui.SpatialNavigator, w gameui.Widget, action Action) error {
	kind := strings.ToLower(strings.TrimSpace(action.Kind))
	switch kind {
	case "focus":
		if !root.SetFocus(w) {
			return fmt.Errorf("%w: widget is not focusable", ErrUnsupportedAction)
		}
		_ = nav // SpatialNavigator reads focus from Root.
		return nil

	case "press", "click", "activate":
		switch v := w.(type) {
		case *gameui.Button:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			if v.OnClick != nil {
				v.OnClick()
			}
			return nil
		case *gameui.TouchButton:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			if v.OnClick != nil {
				v.OnClick()
			}
			return nil
		case *gameui.Toggle:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			v.Checked = !v.Checked
			if v.OnChange != nil {
				v.OnChange(v.Checked)
			}
			return nil
		case *gameui.List:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			if action.Value != "" {
				return selectListItem(v, action.Value)
			}
			idx := v.Selected
			if idx < 0 || idx >= len(v.Items) {
				idx = 0
			}
			if !v.Select(idx) {
				return fmt.Errorf("%w: list has no items to select", ErrUnsupportedAction)
			}
			return nil
		case *gameui.Dropdown:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			if action.Value != "" {
				return selectDropdownItem(v, action.Value)
			}
			if !root.Activate() {
				return fmt.Errorf("%w: dropdown could not be activated", ErrUnsupportedAction)
			}
			return nil
		case *gameui.MenuButton:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			if !root.Activate() {
				return fmt.Errorf("%w: menu_button could not be activated", ErrUnsupportedAction)
			}
			return nil
		case *gameui.TextField:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			root.Activate()
			return nil
		case *gameui.TextArea:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			root.Activate()
			return nil
		default:
			return fmt.Errorf("%w: %q does not support %q", ErrUnsupportedAction, inspectWidget(w, nil, nil).kind, action.Kind)
		}

	case "toggle":
		t, ok := w.(*gameui.Toggle)
		if !ok {
			return fmt.Errorf("%w: %q is not a toggle", ErrUnsupportedAction, inspectWidget(w, nil, nil).kind)
		}
		if t.Disabled {
			return ErrDisabled
		}
		root.SetFocus(t)
		next := !t.Checked
		if strings.TrimSpace(action.Value) != "" {
			parsed, err := parseBoolValue(action.Value)
			if err != nil {
				return err
			}
			next = parsed
		}
		if next != t.Checked {
			t.Checked = next
			if t.OnChange != nil {
				t.OnChange(t.Checked)
			}
		}
		return nil

	case "set", "set_value", "slider":
		switch v := w.(type) {
		case *gameui.Slider:
			if v.Disabled {
				return ErrDisabled
			}
			f, err := strconv.ParseFloat(strings.TrimSpace(action.Value), 32)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("mcpui: slider value %q must be a finite number", action.Value)
			}
			root.SetFocus(v)
			v.SetValue(float32(f))
			return nil
		case *gameui.Toggle:
			if v.Disabled {
				return ErrDisabled
			}
			parsed, err := parseBoolValue(action.Value)
			if err != nil {
				return err
			}
			root.SetFocus(v)
			if v.Checked != parsed {
				v.Checked = parsed
				if v.OnChange != nil {
					v.OnChange(v.Checked)
				}
			}
			return nil
		case *gameui.List:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			return selectListItem(v, action.Value)
		case *gameui.Dropdown:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			return selectDropdownItem(v, action.Value)
		case *gameui.TextField:
			if v.Disabled || v.Readonly {
				return ErrDisabled
			}
			root.SetFocus(v)
			if v.Text != action.Value {
				v.Text = action.Value
				if v.OnChange != nil {
					v.OnChange(v.Text)
				}
			}
			return nil
		case *gameui.TextArea:
			if v.Disabled || v.Readonly {
				return ErrDisabled
			}
			root.SetFocus(v)
			if v.Text != action.Value {
				v.Text = action.Value
				if v.OnChange != nil {
					v.OnChange(v.Text)
				}
			}
			return nil
		default:
			return fmt.Errorf("%w: %q does not support %q", ErrUnsupportedAction, inspectWidget(w, nil, nil).kind, action.Kind)
		}

	case "select":
		switch v := w.(type) {
		case *gameui.List:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			return selectListItem(v, action.Value)
		case *gameui.Dropdown:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			return selectDropdownItem(v, action.Value)
		case *gameui.Tabs:
			if v.Disabled {
				return ErrDisabled
			}
			root.SetFocus(v)
			return selectTabItem(v, action.Value)
		default:
			return fmt.Errorf("%w: %q does not support %q", ErrUnsupportedAction, inspectWidget(w, nil, nil).kind, action.Kind)
		}

	default:
		return fmt.Errorf("%w: unknown action %q", ErrUnsupportedAction, action.Kind)
	}
}

func selectListItem(l *gameui.List, value string) error {
	if len(l.Items) == 0 {
		return fmt.Errorf("%w: list has no items", ErrUnsupportedAction)
	}
	if idx, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
		if idx < 0 || idx >= len(l.Items) {
			return fmt.Errorf("mcpui: list index %d out of range [0, %d)", idx, len(l.Items))
		}
		if !l.Select(idx) {
			return ErrDisabled
		}
		return nil
	}
	for i, item := range l.Items {
		if strings.EqualFold(item, value) {
			if !l.Select(i) {
				return ErrDisabled
			}
			return nil
		}
	}
	return fmt.Errorf("%w: list item %q", ErrNotFound, value)
}

func selectTabItem(tabs *gameui.Tabs, value string) error {
	if tabs.TabCount() == 0 {
		return fmt.Errorf("%w: tabs has no pages", ErrUnsupportedAction)
	}
	if idx, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
		if idx < 0 || idx >= tabs.TabCount() {
			return fmt.Errorf("mcpui: tab index %d out of range [0, %d)", idx, tabs.TabCount())
		}
		if !tabs.Select(idx) {
			return ErrDisabled
		}
		return nil
	}
	for i, tab := range tabs.Tabs {
		if strings.EqualFold(tab.Text, value) {
			if !tabs.Select(i) {
				return ErrDisabled
			}
			return nil
		}
	}
	return fmt.Errorf("%w: tab %q", ErrNotFound, value)
}

func selectDropdownItem(dd *gameui.Dropdown, value string) error {
	if len(dd.Items) == 0 {
		return fmt.Errorf("%w: dropdown has no items", ErrUnsupportedAction)
	}
	if dd.SelectID(value) {
		return nil
	}
	if idx, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
		if idx < 0 || idx >= len(dd.Items) {
			return fmt.Errorf("mcpui: dropdown index %d out of range [0, %d)", idx, len(dd.Items))
		}
		if !dd.Select(idx) {
			return ErrDisabled
		}
		return nil
	}
	for i, it := range dd.Items {
		if strings.EqualFold(it.Text, value) {
			if !dd.Select(i) {
				return ErrDisabled
			}
			return nil
		}
	}
	return fmt.Errorf("%w: dropdown item %q", ErrNotFound, value)
}

func parseBoolValue(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "on", "yes":
		return true, nil
	case "false", "0", "off", "no":
		return false, nil
	default:
		return false, fmt.Errorf("mcpui: invalid boolean value %q", raw)
	}
}

func decodeArgs[T any](raw json.RawMessage) (T, error) {
	var zero T
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return zero, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&zero); err != nil {
		return zero, fmt.Errorf("invalid arguments: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return zero, errors.New("invalid arguments: unexpected trailing data")
	}
	return zero, nil
}
