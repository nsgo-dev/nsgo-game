package gamewidget_test

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

func TestScreenPromptsRefreshDuringRootLayout(t *testing.T) {
	doc, err := gamewidget.LoadScreenFS(os.DirFS("testdata"), "prompts.screen.yaml")
	if err != nil {
		t.Fatal(err)
	}
	actions := input.NewActions()
	actions.Bind("jump", input.Key("space"), input.GamepadButton(gamepad.ButtonSouth))
	actions.Bind("pause", input.Key("escape"))
	tracker := input.NewDeviceTracker(nil, input.DeviceKeyboard)
	table := input.DefaultPromptTable()
	table.SetGlyphSet(&input.GlyphSet{Version: 1, Devices: map[string]map[string]input.Prompt{
		"keyboard": {
			"space": {Label: "[Space]", Icon: "space"},
			"k":     {Label: "[K]", Icon: "key_k"},
		},
		"playstation": {"south": {Label: "[Cross]", Icon: "ps_cross"}},
	}})
	frames := map[string]core.Bounds{
		"space":    {Size: core.Size{Width: 16, Height: 16}},
		"key_k":    {Origin: core.Point{X: 16}, Size: core.Size{Width: 16, Height: 16}},
		"ps_cross": {Origin: core.Point{X: 32}, Size: core.Size{Width: 16, Height: 16}},
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Actions:       actions,
		DeviceTracker: tracker,
		Prompts:       table,
		Text:          func(string) string { return "Jump" },
		PromptSprites: func(icon string) (core.ImageSource, core.Bounds, bool) {
			frame, ok := frames[icon]
			return core.Src("asset:prompts"), frame, ok
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	hint := built.Widget("hint").(*gamewidget.HBox)
	shortcut := built.Widget("shortcuts").(*gamewidget.HBox)
	pause := shortcut.Children[0].(*gamewidget.HBox)
	jump := shortcut.Children[1].(*gamewidget.HBox)
	assertPrompt := func(row *gamewidget.HBox, frame, text string) {
		t.Helper()
		icon, caption := row.Children[0].(*gamewidget.SpriteRow), row.Children[1].(*gamewidget.Label)
		if icon.Hidden != (frame == "") || (!icon.Hidden && icon.Src != frames[frame]) || caption.Text != text {
			t.Fatalf("prompt = visible %v, frame %+v, caption %q; want %q, %q", !icon.Hidden, icon.Src, caption.Text, frame, text)
		}
	}
	built.Root.Layout(bounds)
	assertPrompt(hint, "space", "Jump")
	assertPrompt(pause, "", "[Esc] pause")
	assertPrompt(jump, "space", "jump")

	actions.Unbind("jump")
	actions.Bind("jump", input.Key("k"), input.GamepadButton(gamepad.ButtonSouth))
	built.Root.Layout(bounds)
	assertPrompt(hint, "key_k", "Jump")
	assertPrompt(jump, "key_k", "jump")

	tracker.SetDevice(input.DeviceGamepadPlayStation)
	built.SetTextLookup(func(string) string { return "跳跃" })
	built.Root.Layout(bounds)
	assertPrompt(hint, "ps_cross", "跳跃")
	assertPrompt(jump, "ps_cross", "jump")
	delete(frames, "ps_cross")
	built.Root.Layout(bounds)
	assertPrompt(hint, "", "[Cross] 跳跃")
}

func TestScreenRejectsMalformedPromptNodes(t *testing.T) {
	const header = "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: hint\n    type: "
	for _, tc := range []struct{ node, field string }{
		{"prompt\n", "action"},
		{"prompt\n    action: 'two words'\n", "action"},
		{"action_bar\n", "actions"},
		{"action_bar\n    actions: [jump, jump]\n", "actions[1]"},
		{"label\n    action: jump\n", "action"},
		{"action_bar\n    action: jump\n", "action"},
	} {
		if _, err := gamewidget.ParseScreen([]byte(header + tc.node)); err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("ParseScreen(%q) = %v, want error naming %q", tc.node, err, tc.field)
		}
	}
}
