package main

import (
	"embed"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

// stringFiles holds the game's words in every language it speaks, one file per locale.
//
//go:embed strings/*.yaml
var stringFiles embed.FS

// locales are the languages strings/ holds, English first as the fallback.
var locales = []string{"en", "zh"}

// gameStrings is the catalog of strings/.
var gameStrings = loadStrings()

func loadStrings() *l10n.Catalog {
	catalog := l10n.NewCatalog("en")
	for _, locale := range locales {
		name := "strings/" + locale + ".yaml"
		data, err := stringFiles.ReadFile(name)
		if err != nil {
			panic(err)
		}
		if err := catalog.LoadYAML(data); err != nil {
			panic(fmt.Errorf("%s: %w", name, err))
		}
	}
	return catalog
}

// reconnectPanel asks the player to reconnect a controller that was lost while waiting is true.
func reconnectPanel(strings *l10n.Localizer, waiting *core.Signal[bool]) core.Node {
	prompts := input.NewPromptTable()
	prompts.Set("reconnect", input.DeviceGamepadGeneric, input.Prompt{Glyph: "🎮"})
	return gameui.ControllerReconnectPanel(gameui.ControllerReconnectConfig{
		Visible: waiting.Get,
		Title:   func() string { return strings.T("controller.disconnected") },
		Message: func() string { return strings.T("controller.reconnect") },
		Prompt:  func() input.Prompt { return prompts.Prompt("reconnect", input.DeviceGamepadGeneric) },
	})
}
