package mcpui_test

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcpui"
)

// menu is a tiny in-memory Provider that records the actions it receives.
type menu struct{ widgets []mcpui.Widget }

func (m *menu) Snapshot() mcpui.Snapshot { return mcpui.Snapshot{Widgets: m.widgets} }

func (m *menu) Activate(path string, action mcpui.Action) error {
	fmt.Printf("activate %s: %s\n", path, action.Kind)
	return nil
}

// ExampleActivate finds and activates widgets by path or label.
func ExampleActivate() {
	m := &menu{widgets: []mcpui.Widget{
		{Path: "menu/play", Kind: "button", Label: "Play", Enabled: true},
		{Path: "menu/options", Kind: "button", Label: "Options", Enabled: true},
		{Path: "menu/continue", Kind: "button", Label: "Continue"},
	}}

	w, err := mcpui.Find(m.Snapshot(), "options")
	fmt.Println(w.Path, err)

	// Labels match case-insensitively; the provider receives the widget's path.
	fmt.Println(mcpui.Activate(m, "play", mcpui.Action{Kind: "press"}))

	err = mcpui.Activate(m, "Continue", mcpui.Action{Kind: "press"})
	fmt.Println(errors.Is(err, mcpui.ErrDisabled), err)

	err = mcpui.Activate(m, "Quit", mcpui.Action{Kind: "press"})
	fmt.Println(errors.Is(err, mcpui.ErrNotFound))
	// Output:
	// menu/options <nil>
	// activate menu/play: press
	// <nil>
	// true mcpui: widget disabled: menu/continue
	// true
}
