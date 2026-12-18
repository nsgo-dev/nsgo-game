package gamewidget_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestBuildScreenCallbackValidation(t *testing.T) {
	doc := &gamewidget.ScreenDoc{
		Version:      1,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{ID: "title", Type: gamewidget.NodeLabel, TextKey: "ui.title"},
			{ID: "pause_button", Type: gamewidget.NodeButton, TextKey: "ui.pause", Width: 60, Height: 30},
			{
				ID:            "touch",
				Type:          gamewidget.NodeContainer,
				DeviceClasses: []gamewidget.DeviceClass{gamewidget.DevicePhone},
				Children: []gamewidget.ScreenNodeDoc{
					{ID: "jump", Type: gamewidget.NodeTouchButton, TextKey: "ui.jump", Width: 52, Height: 52},
				},
			},
			{ID: "hero_name", Type: gamewidget.NodeTextField, OnSubmit: "start_game", Width: 180, Height: 28},
			{ID: "seed_input", Type: gamewidget.NodeTextField, Width: 180, Height: 28},
			{ID: "lost_controller", Type: gamewidget.NodeControllerReconnect},
		},
	}

	t.Run("unknown OnClick key returns loaderr listing valid IDs", func(t *testing.T) {
		_, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnClick: map[string]func(){
				"paws_button": func() {},
			},
		})
		if err == nil {
			t.Fatal("BuildScreen accepted unknown OnClick key")
		}
		le, ok := loaderr.As(err)
		if !ok {
			t.Fatalf("error type = %T, want *loaderr.Error (%v)", err, err)
		}
		if le.Field != "OnClick.paws_button" {
			t.Fatalf("Field = %q, want %q", le.Field, "OnClick.paws_button")
		}
		msg := err.Error()
		for _, want := range []string{`"paws_button"`, "names no node", `"jump"`, `"pause_button"`, "IgnoreUnknownCallbacks"} {
			if !strings.Contains(msg, want) {
				t.Errorf("error %q missing %q", msg, want)
			}
		}
	})

	t.Run("wrong-type OnClick key names node type and valid IDs", func(t *testing.T) {
		for _, tc := range []struct {
			id       string
			nodeType string
		}{
			{"title", "label"},
			{"touch", "container"},
			{"hero_name", "text_field"},
			{"lost_controller", "controller_reconnect"},
		} {
			_, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
				OnClick: map[string]func(){
					tc.id: func() {},
				},
			})
			if err == nil {
				t.Fatalf("BuildScreen accepted OnClick on %s (%s)", tc.id, tc.nodeType)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("%s: error type = %T, want *loaderr.Error", tc.id, err)
			}
			if !strings.Contains(le.Problem, tc.nodeType) {
				t.Errorf("%s: Problem %q should mention node type %q", tc.id, le.Problem, tc.nodeType)
			}
			if !strings.Contains(le.Expected, `"jump"`) || !strings.Contains(le.Expected, `"pause_button"`) {
				t.Errorf("%s: Expected %q should list valid click IDs", tc.id, le.Expected)
			}
		}
	})

	t.Run("OnClick accepts button hidden by DeviceClass", func(t *testing.T) {
		built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			DeviceClass: gamewidget.DeviceDesktop,
			OnClick: map[string]func(){
				"jump": func() {},
			},
		})
		if err != nil {
			t.Fatalf("BuildScreen rejected device-filtered touch_button callback: %v", err)
		}
		tb, ok := built.Widget("jump").(*gamewidget.TouchButton)
		if !ok || tb.OnClick == nil {
			t.Fatalf("expected jump TouchButton with wired OnClick, got %T", built.Widget("jump"))
		}
	})

	t.Run("unknown and wrong-type OnSubmit keys return loaderr", func(t *testing.T) {
		_, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnSubmit: map[string]func(string){
				"missing_submit": func(string) {},
			},
		})
		if err == nil {
			t.Fatal("BuildScreen accepted unknown OnSubmit key")
		}
		le, ok := loaderr.As(err)
		if !ok {
			t.Fatalf("error type = %T, want *loaderr.Error", err)
		}
		if le.Field != "OnSubmit.missing_submit" {
			t.Fatalf("Field = %q, want %q", le.Field, "OnSubmit.missing_submit")
		}
		for _, want := range []string{`"seed_input"`, `"start_game"`, "IgnoreUnknownCallbacks"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}

		_, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnSubmit: map[string]func(string){
				"pause_button": func(string) {},
			},
		})
		if err == nil {
			t.Fatal("BuildScreen accepted OnSubmit on button node")
		}
		le, ok = loaderr.As(err)
		if !ok || !strings.Contains(le.Problem, "button") {
			t.Fatalf("wrong-type OnSubmit error = %v, want *loaderr.Error mentioning button", err)
		}
	})

	t.Run("OnSubmit fallback node ID accepted alone and refused when shadowed", func(t *testing.T) {
		var got string
		built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnSubmit: map[string]func(string){
				"hero_name": func(s string) { got = s },
			},
		})
		if err != nil {
			t.Fatalf("BuildScreen rejected fallback node ID on text_field: %v", err)
		}
		tf := built.Widget("hero_name").(*gamewidget.TextField)
		tf.SetText("Ada")
		tf.Submit()
		if got != "Ada" {
			t.Fatalf("submitted = %q, want %q", got, "Ada")
		}

		_, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnSubmit: map[string]func(string){
				"start_game": func(string) {},
				"hero_name":  func(string) {},
			},
		})
		if err == nil {
			t.Fatal("BuildScreen accepted shadowed text_field node ID when explicit onSubmit was also bound")
		}
		if _, ok := loaderr.As(err); !ok {
			t.Fatalf("error type = %T, want *loaderr.Error", err)
		}
	})

	t.Run("screen with no interactive nodes reports empty valid set", func(t *testing.T) {
		plain := &gamewidget.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes:        []gamewidget.ScreenNodeDoc{{ID: "only_label", Type: gamewidget.NodeLabel}},
		}
		_, err := gamewidget.BuildScreen(plain, gamewidget.ScreenBuildOptions{
			OnClick: map[string]func(){"x": func() {}},
		})
		if err == nil {
			t.Fatal("expected error for OnClick on label-only screen")
		}
		if !strings.Contains(err.Error(), "no button or touch_button nodes") {
			t.Errorf("error = %q, want mention of no button or touch_button nodes", err.Error())
		}
		_, err = gamewidget.BuildScreen(plain, gamewidget.ScreenBuildOptions{
			OnSubmit: map[string]func(string){"x": func(string) {}},
		})
		if err == nil {
			t.Fatal("expected error for OnSubmit on label-only screen")
		}
		if !strings.Contains(err.Error(), "no text_field nodes") {
			t.Errorf("error = %q, want mention of no text_field nodes", err.Error())
		}
	})

	t.Run("unknown and wrong-type OnChange and OnToggle keys return loaderr", func(t *testing.T) {
		valDoc := &gamewidget.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes: []gamewidget.ScreenNodeDoc{
				{ID: "title", Type: gamewidget.NodeLabel, TextKey: "ui.title"},
				{ID: "music", Type: gamewidget.NodeSlider, Min: 0, Max: 1, Width: 140, Height: 24},
				{ID: "subtitles", Type: gamewidget.NodeToggle, Width: 120, Height: 24},
			},
		}

		_, err := gamewidget.BuildScreen(valDoc, gamewidget.ScreenBuildOptions{
			OnChange: map[string]func(float32){"subtitles": func(float32) {}},
		})
		le, ok := loaderr.As(err)
		if !ok || le.Field != "OnChange.subtitles" || !strings.Contains(le.Problem, "toggle") || !strings.Contains(le.Expected, `"music"`) {
			t.Fatalf("wrong-type OnChange err = %v", err)
		}

		_, err = gamewidget.BuildScreen(valDoc, gamewidget.ScreenBuildOptions{
			OnToggle: map[string]func(bool){"missing_tog": func(bool) {}},
		})
		le, ok = loaderr.As(err)
		if !ok || le.Field != "OnToggle.missing_tog" || !strings.Contains(le.Problem, "names no node") || !strings.Contains(le.Expected, `"subtitles"`) {
			t.Fatalf("unknown OnToggle err = %v", err)
		}

		var sliderGot float32
		var toggleGot bool
		built, err := gamewidget.BuildScreen(valDoc, gamewidget.ScreenBuildOptions{
			IgnoreUnknownCallbacks: true,
			OnChange: map[string]func(float32){
				"music": func(v float32) { sliderGot = v },
				"other": func(float32) {},
			},
			OnToggle: map[string]func(bool){
				"subtitles": func(v bool) { toggleGot = v },
				"other":     func(bool) {},
			},
		})
		if err != nil {
			t.Fatalf("BuildScreen with IgnoreUnknownCallbacks failed: %v", err)
		}
		built.SetValue("music", 0.75)
		built.SetChecked("subtitles", true)
		if sliderGot != 0.75 || !toggleGot {
			t.Fatalf("callbacks did not fire: slider=%v toggle=%v", sliderGot, toggleGot)
		}
	})

	t.Run("list item fragment instantiates when parent screen binds callbacks", func(t *testing.T) {
		fsys := fstest.MapFS{
			"screens/parts/row.screen.yaml": {Data: []byte("version: 1\ndesignWidth: 200\ndesignHeight: 32\nnodes:\n  - id: label\n    type: label\n    width: 160\n    height: 24\n")},
		}
		raw, err := gamewidget.ParseScreen([]byte("version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: items\n    type: list\n    item: screens/parts/row.screen.yaml\n    itemHeight: 32\n    width: 220\n    height: 160\n  - id: close\n    type: button\n    width: 80\n    height: 32\n"))
		if err != nil {
			t.Fatalf("ParseScreen: %v", err)
		}
		resolved, err := gamewidget.ResolveScreen(raw, fsys)
		if err != nil {
			t.Fatalf("ResolveScreen: %v", err)
		}
		built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{
			OnClick: map[string]func(){"close": func() {}},
		})
		if err != nil {
			t.Fatalf("BuildScreen: %v", err)
		}
		sl := built.Widget("items").(*gamewidget.ScrollList)
		row, ok := sl.NewItem().(*gamewidget.ScreenCanvas)
		if !ok || row == nil || row.Widget("label") == nil {
			t.Fatalf("sl.NewItem() = %T, expected non-nil *ScreenCanvas with label", row)
		}
	})

	t.Run("IgnoreUnknownCallbacks opts out while wiring valid callbacks", func(t *testing.T) {
		var clicked bool
		var submitted string
		built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			IgnoreUnknownCallbacks: true,
			OnClick: map[string]func(){
				"pause_button": func() { clicked = true },
				"other_screen": func() {},
				"title":        func() {},
			},
			OnSubmit: map[string]func(string){
				"start_game":   func(s string) { submitted = s },
				"other_submit": func(string) {},
				"pause_button": func(string) {},
			},
		})
		if err != nil {
			t.Fatalf("BuildScreen with IgnoreUnknownCallbacks failed: %v", err)
		}
		btn := built.Widget("pause_button").(*gamewidget.Button)
		if btn.OnClick == nil {
			t.Fatal("pause_button OnClick was not wired")
		}
		btn.OnClick()
		if !clicked {
			t.Fatal("pause_button OnClick did not run")
		}
		tf := built.Widget("hero_name").(*gamewidget.TextField)
		tf.SetText("Hero")
		tf.Submit()
		if submitted != "Hero" {
			t.Fatalf("submitted = %q, want %q", submitted, "Hero")
		}
	})

	t.Run("empty keys nil maps and nil callbacks on unknown keys", func(t *testing.T) {
		if _, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnClick:  map[string]func(){},
			OnSubmit: map[string]func(string){},
		}); err != nil {
			t.Fatalf("BuildScreen rejected empty callback maps: %v", err)
		}

		_, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnClick: map[string]func(){"": func() {}},
		})
		le, ok := loaderr.As(err)
		if !ok || le.Field != `OnClick[""]` {
			t.Fatalf("empty OnClick key err = %v (field %q), want *loaderr.Error with OnClick[\"\"]", err, le.Field)
		}

		_, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnSubmit: map[string]func(string){"": func(string) {}},
		})
		le, ok = loaderr.As(err)
		if !ok || le.Field != `OnSubmit[""]` {
			t.Fatalf("empty OnSubmit key err = %v (field %q), want *loaderr.Error with OnSubmit[\"\"]", err, le.Field)
		}

		_, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			OnClick: map[string]func(){"unknown_nil": nil},
		})
		if _, ok := loaderr.As(err); !ok {
			t.Fatalf("unknown OnClick key with nil func err = %v, want *loaderr.Error", err)
		}
	})

	t.Run("multiple invalid keys report deterministically in sorted order", func(t *testing.T) {
		var first string
		for range 10 {
			_, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
				OnClick: map[string]func(){
					"z_bad": func() {},
					"a_bad": func() {},
					"m_bad": func() {},
				},
			})
			if err == nil {
				t.Fatal("expected error")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T", err)
			}
			if le.Field != "OnClick.a_bad" {
				t.Fatalf("Field = %q, want OnClick.a_bad", le.Field)
			}
			if first == "" {
				first = err.Error()
			} else if err.Error() != first {
				t.Fatalf("non-deterministic error:\ngot:  %s\nwant: %s", err.Error(), first)
			}
		}
	})
}
