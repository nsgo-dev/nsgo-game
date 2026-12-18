package gamewidget

import (
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

// ControllerReconnectConfig configures a native controller-reconnect panel.
type ControllerReconnectConfig struct {
	// Visible follows the game's controller-loss state. A nil function shows
	// the panel whenever it is mounted.
	Visible func() bool
	// Title and Message read localized strings. Nil functions use English copy
	// that asks the player to reconnect the original controller.
	Title   func() string
	Message func() string
	// Prompt supplies an optional glyph from the game's input prompt table.
	Prompt func() input.Prompt
	// Theme styles the panel. Nil uses DefaultTheme.
	Theme *Theme
}

// ControllerReconnectPanel shows a focusable alert over the game view. Mount it
// after the game canvas and drive Visible from the game's recovery state. The
// game continues to sample input and decides when to hide the panel.
func ControllerReconnectPanel(cfg ControllerReconnectConfig) core.Node {
	return controllerReconnectPanel(cfg, "controller-reconnect-panel")
}

func controllerReconnectPanel(cfg ControllerReconnectConfig, id string) core.Node {
	if cfg.Visible == nil {
		return controllerReconnectView(cfg, id)
	}
	return core.Show{
		When: cfg.Visible,
		Then: func(*core.Scope) core.Node { return controllerReconnectView(cfg, id) },
	}
}

func controllerReconnectView(cfg ControllerReconnectConfig, id string) core.Node {
	theme := resolveTheme(cfg.Theme)
	font := resolveFont(core.Font{}, theme.Font, theme.TextScale)
	textStyle := core.Style{
		Color: theme.Text, FontFamily: font.Family, FontSize: font.Size,
		FontWeight: font.Weight, TextAlign: core.TextAlignCenter, Width: core.Pct(100),
	}
	titleStyle := textStyle
	titleStyle.FontSize *= 1.25
	titleStyle.FontWeight = core.FontWeightBold
	title := core.Text{TestID: "controller-reconnect-title", ContentFunc: cfg.Title, Style: titleStyle}
	if cfg.Title == nil {
		title.Content = "Controller disconnected"
	}
	message := core.Text{TestID: "controller-reconnect-message", ContentFunc: cfg.Message, Style: textStyle}
	if cfg.Message == nil {
		message.Content = "Reconnect your controller to continue."
	}
	children := []core.Node{title, message}
	if cfg.Prompt != nil {
		children = append(children, core.Dynamic(func(*core.Scope) core.Node {
			glyph := cfg.Prompt().Glyph
			if glyph == "" {
				return nil
			}
			return core.Text{
				TestID: "controller-reconnect-glyph", Content: glyph,
				Style: core.Style{
					Color: theme.Accent, FontFamily: font.Family, FontSize: font.Size, FontWeight: core.FontWeightBold,
					Padding: core.Symmetric(4, 10), BorderWidth: core.Points(theme.BorderWidth),
					BorderColor: theme.PanelBorder, CornerRadius: core.Points(theme.CornerRadius),
				},
			}
		}))
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxOnly,
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			Background: core.RGBA(0x0b1220, 0.72), Padding: core.All(16),
			JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{core.View{
			TestID:                       id,
			Focusable:                    func() bool { return true },
			Accessible:                   true,
			Role:                         core.RoleAlert,
			LiveRegion:                   core.LiveRegionAssertive,
			Label:                        title.Content,
			LabelFunc:                    title.ContentFunc,
			AccessibilityDescription:     message.Content,
			AccessibilityDescriptionFunc: message.ContentFunc,
			Style: core.Style{
				Width: core.Pct(100), MaxWidth: core.Pt(420),
				Background: theme.PanelBackground, AlignItems: core.AlignCenter,
				Padding: core.All(core.Points(theme.Padding * 2)), Gap: core.Points(theme.Padding),
				BorderWidth: core.Points(theme.BorderWidth), BorderColor: theme.PanelBorder,
				CornerRadius: core.Points(max(0, theme.CornerRadius)),
				FocusVisible: &core.Style{BorderColor: theme.FocusedBorder},
			},
			Children: children,
		}},
	}
}
