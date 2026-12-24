package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

func TestPromptOverflowProbe(t *testing.T) {
	doc := &gamewidget.ScreenDoc{Version: 1, DesignWidth: 640, DesignHeight: 360, Nodes: []gamewidget.ScreenNodeDoc{{ID: "hint", Type: gamewidget.NodePrompt, Width: 40, Action: "jump", Label: "hud.jump"}}}
	actions := input.NewActions()
	actions.Bind("jump", input.Key("space"))
	table := input.NewPromptTable()
	table.SetGlyphSet(&input.GlyphSet{Version: 1, Devices: map[string]map[string]input.Prompt{"keyboard": {"space": {Label: "[Space]"}}}})
	iconIssues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{Locales: map[string]map[string]string{"en": {"hud.jump": "Go"}}})
	for _, issue := range iconIssues {
		if issue.Code == gamewidget.IssueTextOverflow {
			t.Fatal("checker reported an icon prompt as overflowing")
		}
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales:        map[string]map[string]string{"en": {"hud.jump": "Go"}},
		PromptFallback: func(string) string { return "[Space] " },
	})
	found := false
	for _, issue := range issues {
		if issue.Code == gamewidget.IssueTextOverflow {
			found = true
		}
	}
	if !found {
		t.Fatal("checker missed the runtime prompt fallback overflow")
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Actions: actions, Prompts: table, Text: func(string) string { return "Go" }})
	if err != nil {
		t.Fatal(err)
	}
	built.Root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	if got := built.Widget("hint").(*gamewidget.HBox).Children[1].(*gamewidget.Label).Text; got != "[Space] Go" {
		t.Fatalf("runtime prompt text = %q", got)
	}
	hint := built.Widget("hint").(*gamewidget.HBox)
	label := hint.Children[1].(*gamewidget.Label)
	needed, _ := gamewidget.MeasureScreenText(label.Text, 14)
	if !(needed > float32(hint.Bounds().Size.Width)) {
		t.Fatalf("runtime text width %v fits prompt width %v", needed, hint.Bounds().Size.Width)
	}
}
