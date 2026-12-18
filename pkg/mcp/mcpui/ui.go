// Package mcpui is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package mcpui attaches optional game UI widget tree inspection and activation tools to a running game's [*mcp.Bridge].
//
// Call [Attach] once alongside [mcp.Attach] on the engine goroutine:
//
//   - game_ui_tree: walk a [gameui.Root], [gameui.BuiltScreen], [gameui.SettingsMenu], or custom [Provider], returning deterministic widget paths, IDs, kinds, labels, virtual and game-space rectangles, visibility, enabled, focus, and value state.
//   - game_ui_activate: drive a widget by path, ID, or unique label (press/click, toggle, set_value/slider, select, focus) directly through the widget's own handlers so pressing "Play" runs the exact same code as a tap or click.
//
// Keeping this package separate from pkg/mcp lets games without UI avoid linking gameui into their MCP bridge. Under -tags release, [Attach] is a zero-cost no-op.
package mcpui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
)

// Tool names registered on an *mcp.Bridge by Attach.
const (
	// ToolUITree inspects the running game's UI widget tree.
	ToolUITree = "game_ui_tree"
	// ToolUIActivate activates, toggles, adjusts, selects, or focuses a UI widget through its own handler.
	ToolUIActivate = "game_ui_activate"
)

// ErrNotFound reports that no widget matches the requested path, ID, or label.
var ErrNotFound = errors.New("mcpui: widget not found")

// ErrDisabled reports that the matched widget is disabled and cannot be activated.
var ErrDisabled = errors.New("mcpui: widget disabled")

// ErrHidden reports that the matched widget (or an ancestor) is hidden and cannot be activated.
var ErrHidden = errors.New("mcpui: widget hidden")

// ErrAmbiguous reports that an ID or label matches more than one widget; address the widget by its path instead.
var ErrAmbiguous = errors.New("mcpui: label matches more than one widget")

// ErrUnsupportedAction reports that the requested action is not supported by the target widget kind.
var ErrUnsupportedAction = errors.New("mcpui: unsupported action for widget")

// Rect is a 2D axis-aligned rectangle in virtual or game/window coordinates.
type Rect struct {
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
}

// Widget is one widget in a UI snapshot. Path is unique within a snapshot; X, Y, Width and Height are the widget's rectangle in the game's virtual coordinates.
type Widget struct {
	Path      string   `json:"path"`
	Kind      string   `json:"kind,omitempty"`
	Label     string   `json:"label,omitempty"`
	X         float32  `json:"x"`
	Y         float32  `json:"y"`
	Width     float32  `json:"width"`
	Height    float32  `json:"height"`
	Enabled   bool     `json:"enabled"`
	Focused   bool     `json:"focused"`
	Value     string   `json:"value,omitempty"`
	ID        string   `json:"id,omitempty"`
	Parent    string   `json:"parent,omitempty"`
	Visible   bool     `json:"visible"`
	Focusable bool     `json:"focusable,omitempty"`
	Checked   *bool    `json:"checked,omitempty"`
	Min       *float32 `json:"min,omitempty"`
	Max       *float32 `json:"max,omitempty"`
	Selected  *int     `json:"selected,omitempty"`
	Items     []string `json:"items,omitempty"`
	GameRect  *Rect    `json:"gameRect,omitempty"`
}

// Snapshot is the game's UI tree flattened in traversal order.
type Snapshot struct {
	Widgets []Widget `json:"widgets"`
}

// Provider is implemented by a game over custom widgets when not using gameui directly. Activate must run the widget's own handlers, so the same code runs as for a tap or a key press.
type Provider interface {
	Snapshot() Snapshot
	Activate(path string, action Action) error
}

// Action is what to do to a widget, such as Kind "press", "click", "toggle", "focus", "select", or "set" / "set_value" / "slider" with Value holding the new value.
type Action struct {
	Kind  string
	Value string
}

// Config names the gameui (or custom Provider) source exposed over MCP by Attach. Every field is optional; *Func getters override the corresponding static pointer when returning non-nil.
type Config struct {
	// Root is the active gameui.Root for widget tree inspection and activation.
	Root *gameui.Root
	// RootFunc dynamically resolves the active gameui.Root on each tool call (for example when switching between title, gameplay HUD, and pause screens).
	RootFunc func() *gameui.Root

	// Screen is an active gameui.BuiltScreen built from a *.screen.yaml file; its Root, Navigator, and node IDs are inspected automatically.
	Screen *gameui.BuiltScreen
	// ScreenFunc dynamically resolves the active gameui.BuiltScreen on each tool call.
	ScreenFunc func() *gameui.BuiltScreen

	// Settings is an optional gameui.SettingsMenu whose Root and Navigator are exposed when active.
	Settings *gameui.SettingsMenu
	// SettingsFunc dynamically resolves the active gameui.SettingsMenu on each tool call.
	SettingsFunc func() *gameui.SettingsMenu

	// Navigator is an optional gameui.SpatialNavigator kept in sync when focusing widgets.
	Navigator *gameui.SpatialNavigator
	// NavigatorFunc dynamically resolves the active gameui.SpatialNavigator on each tool call.
	NavigatorFunc func() *gameui.SpatialNavigator

	// Viewport optionally maps virtual UI coordinates into game/window coordinates when Root.Viewport is nil. When nil, falls back to the attached Bridge's Viewport.
	Viewport *screen.Viewport
	// ViewportFunc dynamically resolves the active screen.Viewport on each tool call.
	ViewportFunc func() screen.Viewport

	// WidgetID optionally assigns stable IDs to widgets not built by BuiltScreen.
	WidgetID func(gameui.Widget) string

	// Provider optionally supplies a custom non-gameui UI tree and activation handler.
	Provider Provider
}

// Find returns the widget whose path equals pathOrLabel, else the single widget whose ID equals it, or else the single widget whose label equals it case-insensitively. A path match wins over an ID match, which wins over a label match; a shared ID or label returns ErrAmbiguous.
func Find(snapshot Snapshot, pathOrLabel string) (Widget, error) {
	if pathOrLabel == "" {
		return Widget{}, ErrNotFound
	}
	for _, w := range snapshot.Widgets {
		if w.Path == pathOrLabel {
			return w, nil
		}
	}
	var idMatch Widget
	idCount := 0
	for _, w := range snapshot.Widgets {
		if w.ID != "" && w.ID == pathOrLabel {
			idMatch = w
			idCount++
		}
	}
	switch {
	case idCount == 1:
		return idMatch, nil
	case idCount > 1:
		return Widget{}, fmt.Errorf("%w: id %q matches %d widgets", ErrAmbiguous, pathOrLabel, idCount)
	}

	var match Widget
	n := 0
	for _, w := range snapshot.Widgets {
		if strings.EqualFold(w.Label, pathOrLabel) {
			match = w
			n++
		}
	}
	switch n {
	case 0:
		return Widget{}, ErrNotFound
	case 1:
		return match, nil
	default:
		return Widget{}, fmt.Errorf("%w: %q matches %d widgets", ErrAmbiguous, pathOrLabel, n)
	}
}

// Activate resolves pathOrLabel against the provider's current snapshot and passes the matched widget's path and the action to the provider. It returns ErrNotFound for a nil provider or no match and ErrDisabled for a disabled widget.
func Activate(p Provider, pathOrLabel string, action Action) error {
	if p == nil {
		return ErrNotFound
	}
	w, err := Find(p.Snapshot(), pathOrLabel)
	if err != nil {
		return err
	}
	if !w.Enabled {
		return fmt.Errorf("%w: %s", ErrDisabled, w.Path)
	}
	return p.Activate(w.Path, action)
}
