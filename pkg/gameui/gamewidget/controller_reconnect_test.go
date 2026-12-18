package gamewidget

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestControllerReconnectPanelDefaultCopy(t *testing.T) {
	app := nsgotest.Start(t, func(*core.Scope) core.Node {
		return core.View{
			Style:    core.Style{FlexGrow: 1},
			Children: []core.Node{ControllerReconnectPanel(ControllerReconnectConfig{})},
		}
	}, nsgotest.Size(290, 220))
	panel := app.Find("id:controller-reconnect-panel")
	if !panel.Props.Focusable || panel.Props.Role != core.RoleAlert || panel.Props.LiveRegion != core.LiveRegionAssertive {
		t.Fatalf("reconnect panel props = %+v, want focusable alert", panel.Props)
	}
	if panel.Props.Label != "Controller disconnected" || panel.Props.Description != "Reconnect your controller to continue." {
		t.Fatalf("accessible label and description = %q, %q", panel.Props.Label, panel.Props.Description)
	}
	if got := app.Find("id:controller-reconnect-title").Text; got != "Controller disconnected" {
		t.Fatalf("title = %q", got)
	}
	if got := app.Find("id:controller-reconnect-message").Text; got != "Reconnect your controller to continue." {
		t.Fatalf("message = %q", got)
	}
	if app.Exists("id:controller-reconnect-glyph") {
		t.Fatal("found a glyph without a prompt")
	}
}

func TestControllerReconnectPanelFollowsRecoveryState(t *testing.T) {
	actions := input.NewActions()
	actions.Bind("resume", input.Key("k"))
	prompts := input.NewPromptTable()
	prompts.Set("reconnect", input.DeviceGamepadXbox, input.Prompt{Glyph: "A"})
	prompts.Set("reconnect", input.DeviceGamepadPlayStation, input.Prompt{Glyph: "Cross"})
	var waiting *core.Signal[bool]
	var device *core.Signal[input.DeviceKind]
	var title *core.Signal[string]
	var message *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		waiting = core.NewSignal(cx, false)
		device = core.NewSignal(cx, input.DeviceGamepadXbox)
		title = core.NewSignal(cx, "Controller missing")
		message = core.NewSignal(cx, "Reconnect it or press any permitted button to continue.")
		actions.OnControllerLost = func(int) { waiting.Set(true) }
		actions.OnControllerRestored = func(int) { waiting.Set(false) }
		actions.WatchKeys(cx)
		actions.WatchGamepads(cx)
		return core.View{
			Style: core.Style{FlexGrow: 1},
			Children: []core.Node{ControllerReconnectPanel(ControllerReconnectConfig{
				Visible: waiting.Get,
				Title:   title.Get,
				Message: message.Get,
				Prompt:  func() input.Prompt { return prompts.Prompt("reconnect", device.Get()) },
			})},
		}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Gamepads: true}))
	step := func() {
		app.Post(actions.Step)
		app.Settle()
	}
	app.ConnectGamepad(7, "Xbox Wireless Controller")
	step()
	if app.Exists("id:controller-reconnect-panel") {
		t.Fatal("panel visible while controller is connected")
	}
	app.DisconnectGamepad(7)
	step()
	app.Find("id:controller-reconnect-panel")
	if got := app.Find("id:controller-reconnect-message").Text; got != "Reconnect it or press any permitted button to continue." {
		t.Fatalf("custom message = %q", got)
	}
	if got := app.Find("id:controller-reconnect-glyph").Text; got != "A" {
		t.Fatalf("Xbox glyph = %q, want A", got)
	}

	app.Post(func() {
		title.Set("手柄已断开")
		message.Set("请重新连接手柄。")
		device.Set(input.DeviceGamepadPlayStation)
	})
	app.Settle()
	panel := app.Find("id:controller-reconnect-panel")
	if panel.Props.Label != "手柄已断开" || panel.Props.Description != "请重新连接手柄。" {
		t.Fatalf("accessible label and description after localization change = %q, %q", panel.Props.Label, panel.Props.Description)
	}
	if got := app.Find("id:controller-reconnect-title").Text; got != "手柄已断开" {
		t.Fatalf("title after localization change = %q", got)
	}
	if got := app.Find("id:controller-reconnect-glyph").Text; got != "Cross" {
		t.Fatalf("PlayStation glyph = %q, want Cross", got)
	}

	app.Focus("id:controller-reconnect-panel")
	if !app.Find("id:controller-reconnect-panel").Focused {
		t.Fatal("panel did not take keyboard focus")
	}
	app.KeyDown("k")
	var keySeen bool
	app.Post(func() {
		actions.Step()
		keySeen = actions.Pressed("resume")
	})
	app.Settle()
	if !keySeen {
		t.Fatal("focused panel blocked the game's watched keyboard input")
	}
	app.Find("id:controller-reconnect-panel")
	app.KeyUp("k")

	app.ConnectGamepad(7, "Xbox Wireless Controller")
	step()
	if app.Exists("id:controller-reconnect-panel") {
		t.Fatal("panel stayed visible after the game accepted the reconnect")
	}
}
