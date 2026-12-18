package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
)

func TestScreenBindingsApplyAndUpdate(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: score\n    type: label\n    bind:\n      visible: hud.visible\n  - id: hp\n    type: progress_bar\n    bind:\n      value: player.hp\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := gamewidget.NewBindings()
	if err := b.Set("hud.visible", false); err != nil {
		t.Fatal(err)
	}
	if err := b.Set("player.hp", float32(0.25)); err != nil {
		t.Fatal(err)
	}
	s, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Bindings: b})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Widget("score").(*gamewidget.Label).Hidden {
		t.Fatal("visible binding was not applied")
	}
	if got := s.Widget("hp").(*gamewidget.ProgressBar).Value; got != 0.25 {
		t.Fatalf("value = %v", got)
	}
	if err := b.Set("hud.visible", true); err != nil {
		t.Fatal(err)
	}
	if s.Widget("score").(*gamewidget.Label).Hidden {
		t.Fatal("visible subscription did not update")
	}
}

func TestScreenBindingsDisposeStopsUpdates(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: score\n    type: label\n    bind: {text: player.score}\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := gamewidget.NewBindings()
	if err := b.Set("player.score", "10"); err != nil {
		t.Fatal(err)
	}
	s, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Bindings: b})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Widget("score").(*gamewidget.Label).Text; got != "10" {
		t.Fatalf("initial text = %q", got)
	}
	s.Dispose()
	if err := b.Set("player.score", "20"); err != nil {
		t.Fatal(err)
	}
	if got := s.Widget("score").(*gamewidget.Label).Text; got != "10" {
		t.Fatalf("disposed screen updated to %q", got)
	}
}

func TestValidateBindingsRejectsUnregisteredSource(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: score\n    type: label\n    bind: {visible: hud.visible}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := gamewidget.ValidateBindings(doc, gamewidget.NewBindings()); err == nil {
		t.Fatal("missing binding accepted")
	}
}

func TestScreenBindingsRejectUnsupportedProperties(t *testing.T) {
	for name, source := range map[string]string{
		"unknown property":      "bind: {nope: player.value}",
		"invalid path":          "bind: {visible: player..value}",
		"args property":         "bind: {args: player.value}",
		"enabled on label":      "bind: {enabled: player.value}",
		"textKey and bind.text": "textKey: hud.score\n    bind: {text: player.value}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: score\n    type: label\n    " + source + "\n"))
			if err == nil {
				t.Fatal("invalid binding accepted")
			}
		})
	}
}

func TestScreenVisibleBindingKeepsDeviceClassFilter(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: stick\n    type: label\n    deviceClasses: [phone]\n    bind: {visible: hud.show}\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := gamewidget.NewBindings()
	if err := b.Set("hud.show", true); err != nil {
		t.Fatal(err)
	}
	s, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Bindings: b, DeviceClass: gamewidget.DeviceDesktop})
	if err != nil {
		t.Fatal(err)
	}
	label := s.Widget("stick").(*gamewidget.Label)
	if !label.Hidden {
		t.Fatal("phone-only node visible on desktop after initial binding")
	}
	if err := b.Set("hud.show", true); err != nil {
		t.Fatal(err)
	}
	if !label.Hidden {
		t.Fatal("visible binding revealed a node filtered out by deviceClasses")
	}
	s.SetDeviceClass(gamewidget.DevicePhone)
	if label.Hidden {
		t.Fatal("bound node hidden after its device class matched")
	}
	if err := b.Set("hud.show", false); err != nil {
		t.Fatal(err)
	}
	s.SetDeviceClass(gamewidget.DeviceDesktop)
	s.SetDeviceClass(gamewidget.DevicePhone)
	if !label.Hidden {
		t.Fatal("bound hidden state lost across a device class change")
	}
}

func TestScreenBindingsFuncUpdateEvaluatesSource(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 320\ndesignHeight: 180\nnodes:\n  - id: score\n    type: label\n    bind: {text: player.score}\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := gamewidget.NewBindings()
	if err := b.Set("player.score", 1); err != nil {
		t.Fatal(err)
	}
	s, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{Bindings: b})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Func("player.score", func() any { return 5 }); err != nil {
		t.Fatal(err)
	}
	if got := s.Widget("score").(*gamewidget.Label).Text; got != "5" {
		t.Fatalf("text after Func = %q, want 5", got)
	}
}
