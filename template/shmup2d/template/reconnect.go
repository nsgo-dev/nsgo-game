package main

import (
	"embed"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed strings/*.yaml
var reconnectLocales embed.FS

var reconnectStrings = loadReconnectStrings()

func loadReconnectStrings() *l10n.Catalog {
	catalog := l10n.NewCatalog("en")
	for _, name := range []string{"strings/en.yaml", "strings/zh.yaml"} {
		data, err := reconnectLocales.ReadFile(name)
		if err != nil {
			panic(err)
		}
		if err := catalog.LoadYAML(data); err != nil {
			panic(fmt.Errorf("%s: %w", name, err))
		}
	}
	return catalog
}

// reconnectPanel shows the controller reconnect alert while waiting is set. A tap or click anywhere on it calls resume, as a touch-only phone has neither another controller nor a keyboard to recover with.
func reconnectPanel(cx *core.Scope, waiting *core.Signal[bool], resume func()) core.Node {
	strings := l10n.NewLocalizer(cx, reconnectStrings)
	prompts := input.NewPromptTable()
	prompts.Set("reconnect", input.DeviceGamepadGeneric, input.Prompt{Glyph: "🎮"})
	return core.Show{
		When: waiting.Get,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID:  "controller-reconnect-resume",
				NoFocus: true,
				OnPress: func(core.PressEvent) { resume() },
				Style:   core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
				Children: []core.Node{gameui.ControllerReconnectPanel(gameui.ControllerReconnectConfig{
					Title:   func() string { return strings.T("controller.disconnected") },
					Message: func() string { return strings.T("controller.reconnect") },
					Prompt:  func() input.Prompt { return prompts.Prompt("reconnect", input.DeviceGamepadGeneric) },
				})},
			}
		},
	}
}
