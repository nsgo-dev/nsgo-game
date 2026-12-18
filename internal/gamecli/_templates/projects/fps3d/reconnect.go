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

func reconnectPanel(cx *core.Scope, waiting *core.Signal[bool]) core.Node {
	strings := l10n.NewLocalizer(cx, reconnectStrings)
	prompts := input.NewPromptTable()
	prompts.Set("reconnect", input.DeviceGamepadGeneric, input.Prompt{Glyph: "🎮"})
	return gameui.ControllerReconnectPanel(gameui.ControllerReconnectConfig{
		Visible: waiting.Get,
		Title:   func() string { return strings.T("controller.disconnected") },
		Message: func() string { return strings.T("controller.reconnect") },
		Prompt:  func() input.Prompt { return prompts.Prompt("reconnect", input.DeviceGamepadGeneric) },
	})
}
