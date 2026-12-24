//go:build !release

package mcpui_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcpui"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestAttachNilBridgeIsNoOp(t *testing.T) {
	if err := mcpui.Attach(nil, mcpui.Config{}); err != nil {
		t.Fatalf("Attach(nil): %v", err)
	}
}

func TestAttachUIToolsAndActivatePlaySwitchesScene(t *testing.T) {
	var (
		rootScope   *core.Scope
		activeScene = "title"
		musicOn     = false
		volumeVal   = float32(50)
		difficulty  = ""
		disabledHit = false
		hiddenHit   = false
		mgr         *scene.Manager
		titleCtrl   *scene.Controller
		playCtrl    *scene.Controller
		playBtn     *gameui.Button
		uiRoot      *gameui.Root
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		mgr = scene.NewManager(cx)

		playCtrl = &scene.Controller{
			Enter: func(*core.Scope) { activeScene = "gameplay" },
		}
		titleCtrl = &scene.Controller{
			Enter: func(*core.Scope) { activeScene = "title" },
		}
		mgr.Switch(titleCtrl, nil)

		playBtn = &gameui.Button{
			Text: "Play",
			OnClick: func() {
				mgr.Switch(playCtrl, nil)
			},
		}
		continueBtn := &gameui.Button{
			Text:     "Continue",
			Disabled: true,
			OnClick:  func() { disabledHit = true },
		}
		secretBtn := &gameui.Button{
			Text:    "Secret",
			Hidden:  true,
			OnClick: func() { hiddenHit = true },
		}
		musicToggle := &gameui.Toggle{
			Label:   "Music",
			Checked: false,
			OnChange: func(checked bool) {
				musicOn = checked
			},
		}
		volumeSlider := &gameui.Slider{
			Label: "Volume",
			Min:   0,
			Max:   100,
			Value: 50,
			OnChange: func(v float32) {
				volumeVal = v
			},
		}
		loadingBar := &gameui.ProgressBar{
			Label: "Loading",
			Value: 0.75,
		}
		diffList := &gameui.List{
			Items:    []string{"Easy", "Normal", "Hard"},
			Selected: 1,
			OnSelect: func(_ int, item string) {
				difficulty = item
			},
		}

		uiRoot = gameui.NewRoot(&gameui.Panel{
			Child: &gameui.VBox{
				Spacing: 8,
				Children: []gameui.Widget{
					&gameui.Label{Text: "Main Menu"},
					playBtn,
					continueBtn,
					secretBtn,
					musicToggle,
					volumeSlider,
					loadingBar,
					diffList,
				},
			},
		})
		vp := gameui.NewViewport(640, 360, gameui.ScaleFit)
		uiRoot.Viewport = &vp
		uiRoot.Layout(core.Bounds{Size: core.Size{Width: 1280, Height: 720}})

		bridge, err := mcp.Attach(cx, mcp.Config{
			Scenes: mgr,
			SceneName: func(c *scene.Controller) string {
				if c == playCtrl {
					return "gameplay"
				}
				return "title"
			},
		})
		if err != nil {
			t.Errorf("mcp.Attach: %v", err)
			return core.View{}
		}
		if err := mcpui.Attach(bridge, mcpui.Config{
			RootFunc: func() *gameui.Root { return uiRoot },
		}); err != nil {
			t.Errorf("mcpui.Attach: %v", err)
		}
		return core.View{}
	})

	call := func(tool, args string) (json.RawMessage, error) {
		var raw json.RawMessage
		var err error
		app.Post(func() {
			var payload json.RawMessage
			if args != "" {
				payload = json.RawMessage(args)
			}
			raw, err = automation.Call(rootScope, t.Context(), tool, payload)
		})
		app.Settle()
		return raw, err
	}

	// 1. Inspect widget tree and verify virtual & 2x game-space rects.
	raw, err := call(mcpui.ToolUITree, `{}`)
	if err != nil {
		t.Fatalf("game_ui_tree: %v", err)
	}
	var snap mcpui.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("unmarshal tree: %v (%s)", err, raw)
	}
	playW, err := mcpui.Find(snap, "Play")
	if err != nil {
		t.Fatalf("Find(Play): %v", err)
	}
	if playW.Kind != "button" || !playW.Visible || !playW.Enabled || !(playW.Width > 0) || !(playW.Height > 0) {
		t.Fatalf("play widget = %+v", playW)
	}
	if playW.GameRect == nil || !(playW.GameRect.Width >= playW.Width*1.9) || !(playW.GameRect.Width <= playW.Width*2.1) {
		t.Fatalf("expected 2x game-space rect for 1280x720 window over 640x360 virtual, got virtual=%vx%v game=%+v", playW.Width, playW.Height, playW.GameRect)
	}

	// include_hidden: false excludes hidden Secret button.
	raw, err = call(mcpui.ToolUITree, `{"include_hidden":false}`)
	if err != nil {
		t.Fatalf("game_ui_tree(include_hidden=false): %v", err)
	}
	var visibleSnap mcpui.Snapshot
	if err := json.Unmarshal(raw, &visibleSnap); err != nil {
		t.Fatal(err)
	}
	if _, err := mcpui.Find(visibleSnap, "Secret"); !errors.Is(err, mcpui.ErrNotFound) {
		t.Fatalf("expected hidden widget omitted, Find err = %v", err)
	}

	// 2. Toggle Music switch via game_ui_activate.
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Music","action":{"kind":"toggle"}}`); err != nil {
		t.Fatalf("toggle Music: %v", err)
	}
	if !musicOn {
		t.Fatal("Music toggle OnChange did not fire")
	}

	// 3. Set Volume slider via game_ui_activate.
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Volume","action":{"kind":"set_value","value":"80"}}`); err != nil {
		t.Fatalf("set Volume: %v", err)
	}
	if volumeVal != 80 {
		t.Fatalf("Volume = %v, want 80", volumeVal)
	}

	// 4. Select list item via game_ui_activate.
	listPath := ""
	for _, w := range snap.Widgets {
		if w.Kind == "list" {
			listPath = w.Path
			break
		}
	}
	if listPath == "" {
		t.Fatal("list widget missing from tree")
	}
	if _, err := call(mcpui.ToolUIActivate, `{"target":"`+listPath+`","action":{"kind":"select","value":"Hard"}}`); err != nil {
		t.Fatalf("select list item: %v", err)
	}
	if difficulty != "Hard" {
		t.Fatalf("difficulty = %q, want Hard", difficulty)
	}

	// 5. Focus Play button and confirm game_ui_tree reports Focused=true.
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Play","action":{"kind":"focus"}}`); err != nil {
		t.Fatalf("focus Play: %v", err)
	}
	raw, err = call(mcpui.ToolUITree, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	playW, _ = mcpui.Find(snap, "Play")
	if !playW.Focused {
		t.Fatalf("expected Play button Focused=true after focus action, got %+v", playW)
	}

	// 6. Refuse disabled, hidden, and missing widgets without running handlers.
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Continue","action":{"kind":"press"}}`); !errors.Is(err, mcpui.ErrDisabled) {
		t.Fatalf("disabled widget err = %v, want ErrDisabled", err)
	}
	if disabledHit {
		t.Fatal("disabled button handler fired")
	}
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Secret","action":{"kind":"press"}}`); !errors.Is(err, mcpui.ErrHidden) {
		t.Fatalf("hidden widget err = %v, want ErrHidden", err)
	}
	if hiddenHit {
		t.Fatal("hidden button handler fired")
	}
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Nonexistent","action":{"kind":"press"}}`); !errors.Is(err, mcpui.ErrNotFound) {
		t.Fatalf("missing widget err = %v, want ErrNotFound", err)
	}

	// 7. Press Play through its own OnClick handler and verify scene switches from title -> gameplay!
	if activeScene != "title" {
		t.Fatalf("initial scene = %q, want title", activeScene)
	}
	if _, err := call(mcpui.ToolUIActivate, `{"target":"Play","action":{"kind":"press"}}`); err != nil {
		t.Fatalf("activate Play: %v", err)
	}
	if activeScene != "gameplay" {
		t.Fatalf("scene after pressing Play = %q, want gameplay", activeScene)
	}
}

func TestBuiltScreenNodeIDAndCustomProvider(t *testing.T) {
	started := false
	doc := &gameui.ScreenDoc{
		Version:      1,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gameui.ScreenNodeDoc{
			{
				ID:      "play_btn",
				Type:    gameui.NodeButton,
				TextKey: "Start",
				Anchor:  gameui.AnchorCenter,
				Width:   120,
				Height:  40,
			},
		},
	}
	built, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{
		OnClick: map[string]func(){
			"play_btn": func() { started = true },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	b := mcp.New(mcp.Config{})
	if err := mcpui.Attach(b, mcpui.Config{Screen: built}); err != nil {
		t.Fatalf("mcpui.Attach: %v", err)
	}
	raw, err := b.CallTool(context.Background(), mcpui.ToolUITree, nil)
	if err != nil {
		t.Fatalf("game_ui_tree: %v", err)
	}
	var snap mcpui.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	w, err := mcpui.Find(snap, "play_btn")
	if err != nil || w.ID != "play_btn" {
		t.Fatalf("Find(play_btn) = %+v, %v", w, err)
	}
	if _, err := b.CallTool(context.Background(), mcpui.ToolUIActivate, json.RawMessage(`{"target":"play_btn","kind":"press"}`)); err != nil {
		t.Fatalf("activate by ID: %v", err)
	}
	if !started {
		t.Fatal("BuiltScreen button OnClick did not run")
	}
}

func TestUIEdgeCasesAmbiguousReentrantNaNAndSettingsMenu(t *testing.T) {
	ctx := context.Background()

	// 1. Ambiguous labels, nil children, colliding IDs, NaN/Inf slider values, re-entrant root.Child swap, screen.Viewport fallback.
	var (
		ok1Clicked bool
		ok2Clicked bool
		swapped    bool
		root       *gameui.Root
	)
	btnOK1 := &gameui.Button{Text: "OK", OnClick: func() { ok1Clicked = true }}
	btnOK2 := &gameui.Button{Text: "OK", OnClick: func() { ok2Clicked = true }}
	btnCollide := &gameui.Button{Text: "Collide"}
	slider := &gameui.Slider{Label: "Gain", Min: 0, Max: 10, Value: 5}
	swapBtn := &gameui.Button{
		Text: "Go Gameplay",
		OnClick: func() {
			swapped = true
			// Mutate root.Child in place on the same *gameui.Root with a new widget tree that has the exact same path shape!
			root.Child = &gameui.VBox{
				Children: []gameui.Widget{
					&gameui.Button{Text: "Replacement A"},
					&gameui.Button{Text: "Replacement B"},
					&gameui.Button{Text: "Replacement C"},
					&gameui.Button{Text: "Replacement D"},
				},
			}
			root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
		},
	}

	root = gameui.NewRoot(&gameui.VBox{
		Children: []gameui.Widget{
			nil,
			btnOK1,
			btnOK2,
			btnCollide,
			swapBtn,
			slider,
		},
	})
	root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	vp := screen.Viewport{Width: 640, Height: 360, Mode: screen.ModeFit}
	b := mcp.New(mcp.Config{
		Viewport: &vp,
		ViewSizeFunc: func() core.Size {
			return core.Size{Width: 1280, Height: 720}
		},
	})
	if err := mcpui.Attach(b, mcpui.Config{
		Root: root,
		WidgetID: func(w gameui.Widget) string {
			if w == btnCollide {
				return "button#1"
			}
			return ""
		},
	}); err != nil {
		t.Fatalf("mcpui.Attach: %v", err)
	}

	raw, err := b.CallTool(ctx, mcpui.ToolUITree, nil)
	if err != nil {
		t.Fatalf("game_ui_tree: %v", err)
	}
	var snap mcpui.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	seenPaths := make(map[string]bool, len(snap.Widgets))
	var ok2Path string
	for _, w := range snap.Widgets {
		if seenPaths[w.Path] {
			t.Fatalf("duplicate widget path %q", w.Path)
		}
		seenPaths[w.Path] = true
		if w.Label == "OK" && ok2Path == "" && w.Path != "vbox/button#1" {
			ok2Path = w.Path
		}
		if w.Label == "Go Gameplay" {
			if w.GameRect == nil || !(w.GameRect.Width >= w.Width*1.9) || !(w.GameRect.Width <= w.Width*2.1) {
				t.Fatalf("expected 2x screen.Viewport fallback GameRect, got virtual=%vx%v game=%+v", w.Width, w.Height, w.GameRect)
			}
		}
	}

	// Ambiguous label "OK" must be refused without running either handler.
	if _, err := b.CallTool(ctx, mcpui.ToolUIActivate, json.RawMessage(`{"target":"OK","kind":"press"}`)); !errors.Is(err, mcpui.ErrAmbiguous) {
		t.Fatalf("ambiguous OK err = %v, want ErrAmbiguous", err)
	}
	if ok1Clicked || ok2Clicked {
		t.Fatal("ambiguous activation fired a handler")
	}
	// Disambiguated by unique path succeeds.
	if _, err := b.CallTool(ctx, mcpui.ToolUIActivate, json.RawMessage(`{"target":"`+ok2Path+`","kind":"press"}`)); err != nil {
		t.Fatalf("disambiguated path activate: %v", err)
	}
	if !ok2Clicked || ok1Clicked {
		t.Fatalf("expected only ok2Clicked, got ok1=%v ok2=%v", ok1Clicked, ok2Clicked)
	}

	// NaN / Inf / non-numeric slider values and top-level value without kind must be refused.
	for _, bad := range []string{
		`{"target":"Gain","kind":"slider","value":"NaN"}`,
		`{"target":"Gain","kind":"slider","value":"Inf"}`,
		`{"target":"Gain","kind":"slider","value":"-Inf"}`,
		`{"target":"Gain","kind":"slider","value":"notanumber"}`,
		`{"target":"Gain","value":"5"}`,
	} {
		if _, err := b.CallTool(ctx, mcpui.ToolUIActivate, json.RawMessage(bad)); err == nil {
			t.Errorf("game_ui_activate accepted invalid payload: %s", bad)
		}
	}

	// Re-entrant handler mutating root.Child in place must not report an unrelated replacement widget.
	raw, err = b.CallTool(ctx, mcpui.ToolUIActivate, json.RawMessage(`{"target":"Go Gameplay","kind":"press"}`))
	if err != nil {
		t.Fatalf("re-entrant activate: %v", err)
	}
	if !swapped {
		t.Fatal("re-entrant OnClick did not run")
	}
	var actRes struct {
		Widget *mcpui.Widget `json:"widget"`
	}
	if err := json.Unmarshal(raw, &actRes); err != nil {
		t.Fatal(err)
	}
	if actRes.Widget != nil {
		t.Fatalf("re-entrant root.Child swap returned stale/unrelated widget: %+v", actRes.Widget)
	}

	// 2. SettingsMenu inspection and Back activation.
	backCalled := false
	settings := gameui.NewSettingsMenu(gameui.SettingsMenuConfig{
		OnBack: func() { backCalled = true },
	})
	settings.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 480}})

	bSettings := mcp.New(mcp.Config{})
	if err := mcpui.Attach(bSettings, mcpui.Config{Settings: settings}); err != nil {
		t.Fatalf("mcpui.Attach(Settings): %v", err)
	}
	raw, err = bSettings.CallTool(ctx, mcpui.ToolUITree, nil)
	if err != nil {
		t.Fatalf("settings game_ui_tree: %v", err)
	}
	var settingsSnap mcpui.Snapshot
	if err := json.Unmarshal(raw, &settingsSnap); err != nil {
		t.Fatal(err)
	}
	if len(settingsSnap.Widgets) == 0 {
		t.Fatal("SettingsMenu produced empty UI tree")
	}
	if _, err := bSettings.CallTool(ctx, mcpui.ToolUIActivate, json.RawMessage(`{"target":"Back","kind":"press"}`)); err != nil {
		t.Fatalf("activate SettingsMenu Back: %v", err)
	}
	if !backCalled {
		t.Fatal("SettingsMenu Back OnBack did not fire")
	}
}
