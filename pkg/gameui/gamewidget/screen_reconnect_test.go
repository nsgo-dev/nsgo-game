package gamewidget_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestScreenReconnectPanel(t *testing.T) {
	doc, err := gamewidget.LoadScreenFS(os.DirFS("testdata"), "reconnect.screen.yaml")
	if err != nil {
		t.Fatal(err)
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Canvas.Items) != 0 || built.Widget("lost_controller") != nil {
		t.Fatal("the native overlay was added to the canvas")
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{"en": {"controller.disconnected": "Controller disconnected"}},
	})
	if len(issues) != 1 || issues[0].Code != gamewidget.IssueMissingTextKey || !slices.Equal(issues[0].NodePath, []string{"nodes", "0", "messageKey"}) {
		t.Fatalf("localization diagnostics = %+v, want missing messageKey", issues)
	}

	catalog := l10n.NewCatalog("en")
	catalog.Set("en", "controller.disconnected", "Controller disconnected")
	catalog.Set("en", "controller.reconnect", "Reconnect your controller.")
	catalog.Set("zh", "controller.disconnected", "手柄已断开")
	catalog.Set("zh", "controller.reconnect", "请重新连接手柄。")
	prompts := input.NewPromptTable()
	prompts.Set("reconnect", input.DeviceGamepadXbox, input.Prompt{Glyph: "A"})
	var waiting *core.Signal[bool]
	var locale *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		waiting = core.NewSignal(cx, false)
		locale = core.NewSignal(cx, "en")
		return core.View{
			Style: core.Style{FlexGrow: 1},
			Children: []core.Node{built.Doc.ControllerReconnectPanel(gamewidget.ScreenReconnectOptions{
				Visible: waiting.Get,
				Text:    func(key string) string { return catalog.T(locale.Get(), key) },
				Prompt:  func(action string) input.Prompt { return prompts.Prompt(action, input.DeviceGamepadXbox) },
			})},
		}
	})
	const panelID = "id:lost_controller"
	if app.Exists(panelID) {
		t.Fatal("overlay appeared before controller loss")
	}
	app.Post(func() { waiting.Set(true) })
	app.Settle()
	panel := app.Find(panelID)
	if !panel.Props.Focusable || panel.Props.Label != "Controller disconnected" || panel.Props.Description != "Reconnect your controller." {
		t.Fatalf("reconnect alert props = %+v", panel.Props)
	}
	app.Find("text:A")
	app.Post(func() { locale.Set("zh") })
	app.Settle()
	panel = app.Find(panelID)
	if panel.Props.Label != "手柄已断开" || panel.Props.Description != "请重新连接手柄。" {
		t.Fatalf("reconnect alert did not update to Chinese: %+v", panel.Props)
	}
	app.Post(func() { waiting.Set(false) })
	app.Settle()
	if app.Exists(panelID) {
		t.Fatal("overlay remained visible after recovery")
	}
}

func TestScreenReconnectPanelLayoutValidation(t *testing.T) {
	const header = "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n"
	const overlay = "  - id: reconnect\n    type: controller_reconnect\n"
	for _, tc := range []struct{ name, nodes, want string }{
		{"nested", "  - id: group\n    type: container\n    children:\n      - id: reconnect\n        type: controller_reconnect\n", "must be top-level"},
		{"duplicate", overlay + "  - id: another\n    type: controller_reconnect\n", "second controller_reconnect"},
		{"anchor", overlay + "    anchor: fill\n", "does not support anchor"},
		{"invalid message key", overlay + "    messageKey: ' controller.reconnect'\n", "invalid messageKey"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(header + tc.nodes))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseScreen = %v, want %q", err, tc.want)
			}
		})
	}
}
