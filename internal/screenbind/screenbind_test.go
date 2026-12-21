package screenbind_test

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/screenbind"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
)

func TestScreenIdentAndFileName(t *testing.T) {
	cases := []struct {
		source   string
		wantGo   string
		wantFile string
	}{
		{"screens/hud.screen.yaml", "HUD", "hud_screen_gen.go"},
		{"screens/pause.screen.yml", "Pause", "pause_screen_gen.go"},
		{"screens/main_menu.screen.yaml", "MainMenu", "main_menu_screen_gen.go"},
		{"screens/ui-settings.screen.yaml", "UISettings", "ui_settings_screen_gen.go"},
		{"titleScreen.screen.yaml", "TitleScreen", "title_screen_screen_gen.go"},
	}
	for _, tc := range cases {
		goName, _, err := screenbind.ScreenIdent(tc.source)
		if err != nil {
			t.Fatalf("ScreenIdent(%q): %v", tc.source, err)
		}
		if goName != tc.wantGo {
			t.Errorf("ScreenIdent(%q) = %q, want %q", tc.source, goName, tc.wantGo)
		}
		fileName, err := screenbind.OutputFileName(tc.source)
		if err != nil {
			t.Fatalf("OutputFileName(%q): %v", tc.source, err)
		}
		if fileName != tc.wantFile {
			t.Errorf("OutputFileName(%q) = %q, want %q", tc.source, fileName, tc.wantFile)
		}
	}
	for _, bad := range []string{
		"",
		"screens/hud.yaml",
		"../hud.screen.yaml",
		"/abs/hud.screen.yaml",
		"C:/screens/hud.screen.yaml",
		`C:\screens\hud.screen.yaml`,
		"file:///screens/hud.screen.yaml",
		"https://example.com/hud.screen.yaml",
		"screens/hud.screen.yaml\n// injected",
		"screens/hud.screen.yaml\u2028x",
		"screens/1up.screen.yaml",
		"screens/___.screen.yaml",
	} {
		if _, _, err := screenbind.ScreenIdent(bad); err == nil {
			t.Errorf("ScreenIdent(%q) succeeded, want error", bad)
		}
	}
}

func TestGenerateHUDScreenAndDeterminism(t *testing.T) {
	doc, err := gameui.LoadScreenFS(os.DirFS("../../pkg/gameui/gamewidget/testdata"), "hud.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS: %v", err)
	}
	opts := screenbind.Options{Package: "main", Source: "screens/hud.screen.yaml"}
	first, err := screenbind.Generate(doc, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := screenbind.Generate(doc, opts)
	if err != nil {
		t.Fatalf("Generate second: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("Generate is not deterministic:\nfirst:\n%s\nsecond:\n%s", first, second)
	}

	if !screenbind.HasHeader(first) {
		t.Fatalf("missing generated header:\n%s", first)
	}
	src, ok := screenbind.ParseHeader(first)
	if !ok || src != "screens/hud.screen.yaml" {
		t.Fatalf("ParseHeader = (%q, %v), want (%q, true)", src, ok, "screens/hud.screen.yaml")
	}

	if _, err := parser.ParseFile(token.NewFileSet(), "hud_screen_gen.go", first, parser.AllErrors); err != nil {
		t.Fatalf("generated code failed Go parse: %v\n%s", err, first)
	}

	text := string(first)
	for _, want := range []string{
		"type HUDScreen struct {",
		"*gameui.BuiltScreen",
		"Status      *gameui.VBox",
		"Hearts      *gameui.SpriteRow",
		"Coins       *gameui.Label",
		"FloorLabel  *gameui.Label",
		"PauseButton *gameui.Button",
		"Hint        *gameui.Label",
		"Touch       *gameui.ScreenCanvas",
		"Stick       *gameui.TouchStick",
		"Jump        *gameui.TouchButton",
		"Attack      *gameui.TouchButton",
		"type HUDCallbacks struct {",
		"PauseButton func()",
		"Jump        func()",
		"Attack      func()",
		"func BuildHUDScreen(doc *gameui.ScreenDoc, opts gameui.ScreenBuildOptions, cb HUDCallbacks) (*HUDScreen, error)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated output missing %q:\n%s", want, text)
		}
	}
}

func TestGenerateAllNodeTypesMatchBuildScreenRuntimeTypes(t *testing.T) {
	doc := &gameui.ScreenDoc{
		Version:      2,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gameui.ScreenNodeDoc{
			{ID: "n_vbox", Type: gameui.NodeVBox, Children: []gameui.ScreenNodeDoc{
				{ID: "n_label", Type: gameui.NodeLabel, TextKey: "a"},
				{ID: "n_button", Type: gameui.NodeButton, TextKey: "b"},
				{ID: "n_rich_label", Type: gameui.NodeRichLabel, TextKey: "c"},
			}},
			{ID: "n_hbox", Type: gameui.NodeHBox},
			{ID: "n_container", Type: gameui.NodeContainer},
			{ID: "n_sprite_row", Type: gameui.NodeSpriteRow, Sprite: "art/a.png"},
			{ID: "n_image", Type: gameui.NodeImage, Sprite: "art/b.png"},
			{ID: "n_color_rect", Type: gameui.NodeColorRect},
			{ID: "n_image_progress", Type: gameui.NodeImageProgress},
			{ID: "n_touch_stick", Type: gameui.NodeTouchStick},
			{ID: "n_touch_button", Type: gameui.NodeTouchButton},
			{ID: "n_prompt", Type: gameui.NodePrompt, Action: "jump"},
			{ID: "n_action_bar", Type: gameui.NodeActionBar, Actions: []string{"jump", "pause"}},
			{ID: "n_text_field", Type: gameui.NodeTextField, OnSubmit: "save_profile"},
			{ID: "n_text_field_default", Type: gameui.NodeTextField},
			{ID: "n_text_field_shared", Type: gameui.NodeTextField, OnSubmit: "save_profile"},
			{ID: "n_progress_bar", Type: gameui.NodeProgressBar},
			{ID: "n_slider", Type: gameui.NodeSlider},
			{ID: "n_toggle", Type: gameui.NodeToggle},
			{ID: "n_list", Type: gameui.NodeList, Item: "screens/parts/row.screen.yaml", ItemHeight: 32},
			{ID: "n_grid", Type: gameui.NodeGrid, Columns: 2},
			{ID: "n_flow", Type: gameui.NodeFlow},
			{ID: "n_aspect_box", Type: gameui.NodeAspectBox, Child: &gameui.ScreenNodeDoc{ID: "n_aspect_child", Type: gameui.NodeColorRect}},
			{ID: "n_scroll", Type: gameui.NodeScroll, Child: &gameui.ScreenNodeDoc{ID: "n_scroll_child", Type: gameui.NodeLabel}},
			{ID: "n_tabs", Type: gameui.NodeTabs, Tabs: []gameui.ScreenTabDoc{
				{TextKey: "t1", Child: &gameui.ScreenNodeDoc{ID: "n_tab_child", Type: gameui.NodeButton, TextKey: "b1"}},
			}},
			{ID: "n_custom", Type: gameui.NodeCustom, Kind: "minimap", Width: 64, Height: 64},
			{ID: "n_viewport3d", Type: gameui.NodeViewport3D, Width: 64, Height: 64},
			{ID: "n_reconnect", Type: gameui.NodeControllerReconnect},
		},
	}
	resolved, err := gameui.ResolveScreen(doc, fstest.MapFS{
		"screens/parts/row.screen.yaml": {Data: []byte("version: 1\ndesignWidth: 200\ndesignHeight: 32\nnodes:\n  - id: row_label\n    type: label\n")},
	})
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}

	built, err := gameui.BuildScreen(resolved, gameui.ScreenBuildOptions{
		Custom: map[string]func(gameui.ScreenNodeDoc) gameui.CustomWidget{
			"minimap": func(gameui.ScreenNodeDoc) gameui.CustomWidget { return nil },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	src, err := screenbind.Generate(doc, screenbind.Options{Package: "ui", Source: "screens/all_nodes.screen.yaml"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	code := string(src)
	if strings.Contains(code, "NReconnect") {
		t.Fatalf("controller_reconnect should not be emitted as a canvas widget field:\n%s", code)
	}

	// Verify every runtime widget type built by BuildScreen matches the type asserted in generated code. The widgets are defined in gamewidget, which gameui re-exports under the same names, and generated code names them through gameui.
	for id, w := range built.Nodes {
		wantAssert := fmt.Sprintf("built.Widget(%q).(%s)", id, strings.Replace(fmt.Sprintf("%T", w), "gamewidget.", "gameui.", 1))
		if !strings.Contains(code, wantAssert) {
			t.Errorf("missing runtime-matched assertion %q in generated code:\n%s", wantAssert, code)
		}
	}
	if strings.Count(code, "SaveProfile") != 4 { // struct field, nil check in if, nil check, assignment
		t.Errorf("unexpected occurrences of SaveProfile in generated code:\n%s", code)
	}
	for _, wantField := range []string{
		"SaveProfile       func(string)",
		"NTextFieldDefault func(string)",
		"NSlider           func(float32)",
		"NToggle           func(bool)",
		"NRichLabel        func(string)",
	} {
		if !strings.Contains(code, wantField) {
			t.Errorf("callback field %q missing from Callbacks struct:\n%s", wantField, code)
		}
	}
}

func TestGenerateEmptyScreenCompilesWithoutUnusedImports(t *testing.T) {
	doc := &gameui.ScreenDoc{
		Version:      1,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gameui.ScreenNodeDoc{
			{ID: "reconnect_only", Type: gameui.NodeControllerReconnect},
		},
	}
	src, err := screenbind.Generate(doc, screenbind.Options{Package: "main", Source: "screens/empty.screen.yaml"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	code := string(src)
	if strings.Contains(code, `"fmt"`) || strings.Contains(code, `"maps"`) {
		t.Fatalf("empty screen should not import fmt or maps:\n%s", code)
	}
	if !strings.Contains(code, "type EmptyCallbacks struct{}") {
		t.Fatalf("expected EmptyCallbacks struct{}:\n%s", code)
	}
}

func TestGenerateRefusesCollisionsAndInvalidIDs(t *testing.T) {
	t.Run("colliding node field names", func(t *testing.T) {
		doc := &gameui.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes: []gameui.ScreenNodeDoc{
				{ID: "pause_button", Type: gameui.NodeButton},
				{ID: "pause-button", Type: gameui.NodeButton},
			},
		}
		_, err := screenbind.Generate(doc, screenbind.Options{Package: "main", Source: "screens/hud.screen.yaml"})
		if err == nil {
			t.Fatal("expected collision error")
		}
		for _, want := range []string{"pause_button", "pause-button", "PauseButton"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("collision with embedded BuiltScreen", func(t *testing.T) {
		doc := &gameui.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes: []gameui.ScreenNodeDoc{
				{ID: "built_screen", Type: gameui.NodeVBox},
			},
		}
		_, err := screenbind.Generate(doc, screenbind.Options{Package: "main", Source: "screens/hud.screen.yaml"})
		if err == nil || !strings.Contains(err.Error(), "BuiltScreen") {
			t.Fatalf("err = %v, want BuiltScreen collision error", err)
		}
	})

	t.Run("colliding click and submit callback names", func(t *testing.T) {
		doc := &gameui.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes: []gameui.ScreenNodeDoc{
				{ID: "save_btn", Type: gameui.NodeButton},
				{ID: "name_input", Type: gameui.NodeTextField, OnSubmit: "save-btn"},
			},
		}
		_, err := screenbind.Generate(doc, screenbind.Options{Package: "main", Source: "screens/form.screen.yaml"})
		if err == nil || !strings.Contains(err.Error(), "SaveBtn") {
			t.Fatalf("err = %v, want callback collision error mentioning SaveBtn", err)
		}
	})

	t.Run("invalid node IDs", func(t *testing.T) {
		for _, id := range []string{"1up", "bad name", "___", "按钮", "foo*/bar", "a\nb"} {
			doc := &gameui.ScreenDoc{
				Version:      1,
				DesignWidth:  640,
				DesignHeight: 360,
				Nodes: []gameui.ScreenNodeDoc{
					{ID: id, Type: gameui.NodeLabel},
				},
			}
			if _, err := screenbind.Generate(doc, screenbind.Options{Package: "main", Source: "screens/hud.screen.yaml"}); err == nil {
				t.Errorf("Generate accepted invalid node ID %q", id)
			}
		}
	})

	t.Run("camelCase vs snake_case collision", func(t *testing.T) {
		doc := &gameui.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes: []gameui.ScreenNodeDoc{
				{ID: "foo_bar", Type: gameui.NodeLabel},
				{ID: "fooBar", Type: gameui.NodeLabel},
			},
		}
		if _, err := screenbind.Generate(doc, screenbind.Options{Package: "main", Source: "screens/hud.screen.yaml"}); err == nil {
			t.Fatal("expected collision error for foo_bar vs fooBar")
		}
	})

	t.Run("Go keywords and blank package name rejected", func(t *testing.T) {
		doc := &gameui.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes:        []gameui.ScreenNodeDoc{{ID: "ok", Type: gameui.NodeButton}},
		}
		for _, pkg := range []string{"", "_", "type", "func", "map", "select", "chan", "range", "default", "1pkg"} {
			if _, err := screenbind.Generate(doc, screenbind.Options{Package: pkg, Source: "screens/hud.screen.yaml"}); err == nil {
				t.Errorf("Generate accepted invalid package name %q", pkg)
			}
		}
	})

	t.Run("Go keywords as node IDs and screen name produce valid exported Go", func(t *testing.T) {
		doc := &gameui.ScreenDoc{
			Version:      1,
			DesignWidth:  640,
			DesignHeight: 360,
			Nodes: []gameui.ScreenNodeDoc{
				{ID: "type", Type: gameui.NodeLabel},
				{ID: "func", Type: gameui.NodeButton},
				{ID: "select", Type: gameui.NodeTouchButton},
				{ID: "default", Type: gameui.NodeTextField},
			},
		}
		src, err := screenbind.Generate(doc, screenbind.Options{Package: "ui", Source: "screens/select.screen.yaml"})
		if err != nil {
			t.Fatalf("Generate keyword IDs: %v", err)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "select_screen_gen.go", src, parser.AllErrors); err != nil {
			t.Fatalf("generated code failed Go parse: %v\n%s", err, src)
		}
	})
}
