package gamewidget

import (
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

// ScreenReconnectOptions binds a screen's controller_reconnect node to the game.
type ScreenReconnectOptions struct {
	// Visible follows the game's controller-loss state. Nil shows the panel whenever mounted.
	Visible func() bool
	// Text resolves the titleKey and messageKey. It may read a locale signal.
	// Nil shows the keys themselves.
	Text func(key string) string
	// Prompt resolves promptAction to the current device's prompt. Nil omits the glyph.
	Prompt func(action string) input.Prompt
	// Theme styles the panel. Nil uses DefaultTheme.
	Theme *Theme
}

// ControllerReconnectPanel returns the native overlay declared by the screen,
// or nil if there is no controller_reconnect node. Mount it after the canvas
// in the view it should cover. A screen node without a titleKey or messageKey
// uses the corresponding default text.
func (d *ScreenDoc) ControllerReconnectPanel(opts ScreenReconnectOptions) core.Node {
	if d == nil {
		return nil
	}
	for _, node := range d.Nodes {
		if node.Type != NodeControllerReconnect {
			continue
		}
		text := func(key string) func() string {
			if key == "" {
				return nil
			}
			if opts.Text == nil {
				return func() string { return key }
			}
			return func() string { return opts.Text(key) }
		}
		cfg := ControllerReconnectConfig{
			Visible: opts.Visible,
			Title:   text(node.TitleKey),
			Message: text(node.MessageKey),
			Theme:   opts.Theme,
		}
		if node.PromptAction != "" && opts.Prompt != nil {
			cfg.Prompt = func() input.Prompt { return opts.Prompt(node.PromptAction) }
		}
		return controllerReconnectPanel(cfg, node.ID)
	}
	return nil
}
