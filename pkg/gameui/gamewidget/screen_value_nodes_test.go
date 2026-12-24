package gamewidget_test

import (
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestParseToggleStyleRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		style gamewidget.ToggleStyle
		name  string
	}{
		{gamewidget.ToggleCheckbox, "checkbox"},
		{gamewidget.ToggleSwitch, "switch"},
	} {
		if got := tc.style.String(); got != tc.name {
			t.Fatalf("ToggleStyle(%d).String() = %q, want %q", tc.style, got, tc.name)
		}
		got, ok := gamewidget.ParseToggleStyle(tc.name)
		if !ok || got != tc.style {
			t.Fatalf("ParseToggleStyle(%q) = %v, %v; want %v, true", tc.name, got, ok, tc.style)
		}
	}
	if _, ok := gamewidget.ParseToggleStyle("radio"); ok {
		t.Fatal("ParseToggleStyle accepted unknown style")
	}
	if s := gamewidget.ToggleStyle(99).String(); s != "checkbox" {
		t.Fatalf("unknown ToggleStyle.String() = %q, want checkbox", s)
	}
}

func TestScreenValueNodesRoundTripAndBuild(t *testing.T) {
	canonical := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: options_and_hud
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    anchor: top_left
    offset:
      x: 16
      "y": 14
    width: 180
    height: 18
    textKey: hud.hp
    max: 100
    value: 75
    fillColor: '#e04040'
    textColor: '#ffffff'
    background: '#2a1416'
  - id: options
    type: vbox
    anchor: center
    width: 300
    height: 220
    padding:
      top: 14
      right: 16
      bottom: 14
      left: 16
    spacing: 8
    background: '#171a21'
    cornerRadius: 8
    children:
      - id: music
        type: slider
        height: 28
        textKey: options.music
        focusOrder: 1
        max: 1
        step: 0.1
        value: 0.5
        textColor: '#f0f4ff'
      - id: subtitles
        type: toggle
        height: 28
        textKey: options.subtitles
        focusOrder: 2
        style: switch
        checked: true
        textColor: '#f0f4ff'
      - id: diff_easy
        type: toggle
        height: 28
        textKey: options.easy
        focusOrder: 3
        style: checkbox
        group: difficulty
        textColor: '#f0f4ff'
      - id: diff_normal
        type: toggle
        height: 28
        textKey: options.normal
        focusOrder: 4
        checked: true
        group: difficulty
        textColor: '#f0f4ff'
      - id: close
        type: button
        height: 28
        textKey: options.close
        focusOrder: 5
        textColor: '#ffffff'
        background: '#243044'
`
	doc, err := gamewidget.ParseScreen([]byte(canonical))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	if string(encoded) != canonical {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, canonical)
	}

	var musicVals []float32
	var subtitleVals []bool
	var diffEvents []string
	var closeClicks int

	cat := l10n.NewCatalog("en")
	for k, v := range map[string]string{
		"hud.hp":            "HP",
		"options.music":     "Music",
		"options.subtitles": "Subtitles",
		"options.easy":      "Easy",
		"options.normal":    "Normal",
		"options.close":     "Close",
	} {
		cat.Set("en", k, v)
	}
	for k, v := range map[string]string{
		"hud.hp":            "生命值",
		"options.music":     "音乐",
		"options.subtitles": "字幕",
		"options.easy":      "简单",
		"options.normal":    "普通",
		"options.close":     "关闭",
	} {
		cat.Set("zh", k, v)
	}

	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Catalog: cat,
		Locale:  "en",
		OnChange: map[string]func(float32){
			"music": func(v float32) { musicVals = append(musicVals, v) },
		},
		OnToggle: map[string]func(bool){
			"subtitles":   func(on bool) { subtitleVals = append(subtitleVals, on) },
			"diff_easy":   func(on bool) { diffEvents = append(diffEvents, formatBoolEvent("easy", on)) },
			"diff_normal": func(on bool) { diffEvents = append(diffEvents, formatBoolEvent("normal", on)) },
		},
		OnClick: map[string]func(){
			"close": func() { closeClicks++ },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	screen.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	// Verify built widgets and initial values.
	hp, ok := screen.Widget("hp").(*gamewidget.ProgressBar)
	if !ok {
		t.Fatalf("hp widget = %T, want *gamewidget.ProgressBar", screen.Widget("hp"))
	}
	wantTrack, _ := core.ParseColor("#2a1416")
	wantFill, _ := core.ParseColor("#e04040")
	if hp.Min != 0 || hp.Max != 100 || hp.Value != 75 || hp.Label != "HP" || hp.TrackColor != wantTrack || hp.FillColor != wantFill {
		t.Fatalf("hp widget mismatch: %+v", hp)
	}

	music, ok := screen.Widget("music").(*gamewidget.Slider)
	if !ok {
		t.Fatalf("music widget = %T, want *gamewidget.Slider", screen.Widget("music"))
	}
	if music.Label != "Music" || music.Min != 0 || music.Max != 1 || music.Step != 0.1 || music.Value != 0.5 || music.FocusOrder != 1 {
		t.Fatalf("music slider mismatch: %+v", music)
	}

	sub, ok := screen.Widget("subtitles").(*gamewidget.Toggle)
	if !ok {
		t.Fatalf("subtitles widget = %T, want *gamewidget.Toggle", screen.Widget("subtitles"))
	}
	if sub.Label != "Subtitles" || sub.Style != gamewidget.ToggleSwitch || !sub.Checked || sub.FocusOrder != 2 {
		t.Fatalf("subtitles toggle mismatch: %+v", sub)
	}

	easy := screen.Widget("diff_easy").(*gamewidget.Toggle)
	normal := screen.Widget("diff_normal").(*gamewidget.Toggle)
	closeBtn := screen.Widget("close").(*gamewidget.Button)
	if easy.Style != gamewidget.ToggleCheckbox || easy.Checked || !normal.Checked {
		t.Fatalf("radio toggles initial state: easy=%v normal=%v", easy.Checked, normal.Checked)
	}

	// Verify FocusOrder includes slider, toggles, and button in order 1..5.
	wantFocus := []gamewidget.Widget{music, sub, easy, normal, closeBtn}
	if len(screen.FocusOrder) != len(wantFocus) {
		t.Fatalf("len(FocusOrder) = %d, want %d", len(screen.FocusOrder), len(wantFocus))
	}
	for i, w := range wantFocus {
		if screen.FocusOrder[i] != w {
			t.Fatalf("FocusOrder[%d] = %T, want %T", i, screen.FocusOrder[i], w)
		}
	}

	// Verify SetValue / Value on ProgressBar and Slider.
	if !screen.SetValue("hp", 42) {
		t.Fatal("SetValue(hp, 42) returned false")
	}
	if v, ok := screen.Value("hp"); !ok || v != 42 || hp.Value != 42 {
		t.Fatalf("hp after SetValue = %v (%v), widget=%v; want 42", v, ok, hp.Value)
	}
	// Clamps to [min, max] and rejects NaN/Inf and unknown/non-value IDs.
	screen.SetValue("hp", 250)
	if hp.Value != 100 {
		t.Fatalf("hp after clamp high = %v, want 100", hp.Value)
	}
	screen.SetValue("hp", -10)
	if hp.Value != 0 {
		t.Fatalf("hp after clamp low = %v, want 0", hp.Value)
	}
	if screen.SetValue("hp", float32(math.NaN())) || screen.SetValue("hp", float32(math.Inf(1))) {
		t.Fatal("SetValue accepted non-finite value")
	}
	if screen.SetValue("missing", 1) || screen.SetValue("close", 1) {
		t.Fatal("SetValue accepted unknown or non-value widget")
	}
	if _, ok := screen.Value("close"); ok {
		t.Fatal("Value returned true for button")
	}

	// 1. Keyboard interaction: Tab -> music slider -> ArrowRight; Down -> subtitles -> Space.
	if !screen.Root.OnKeyDown(core.KeyEvent{Key: "tab"}) || screen.Root.Focused() != music {
		t.Fatalf("Tab did not focus music slider, got %v", screen.Root.Focused())
	}
	if !screen.Root.OnKeyDown(core.KeyEvent{Key: "arrowright"}) {
		t.Fatal("ArrowRight on slider was not handled")
	}
	if !(math.Abs(float64(music.Value-0.6)) <= 1e-4) || len(musicVals) != 1 {
		t.Fatalf("slider after ArrowRight: value=%v events=%v, want 0.6", music.Value, musicVals)
	}
	if !screen.Navigator.HandleAction(gamewidget.NavDown) || screen.Root.Focused() != sub {
		t.Fatalf("NavDown did not move focus to subtitles toggle, got %v", screen.Root.Focused())
	}
	if !screen.Root.OnKeyDown(core.KeyEvent{Key: "space"}) {
		t.Fatal("Space on toggle was not handled")
	}
	if sub.Checked || len(subtitleVals) != 1 || subtitleVals[0] {
		t.Fatalf("subtitles after Space: checked=%v events=%v, want false", sub.Checked, subtitleVals)
	}

	// 2. Gamepad interaction via SpatialNavigator and Layers.StepGamepad.
	layers := gamewidget.NewLayers(gamewidget.NewRoot(&gamewidget.Panel{Width: 640, Height: 360}))
	layers.Push(screen.Root, gamewidget.LayerOptions{Navigator: screen.Navigator})
	layers.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	pressPad := func(btn gamepad.Button) {
		p := gamepad.Pad{ID: 1, Name: "Xbox", Family: gamepad.FamilyXbox}
		p.Buttons[btn] = 1
		layers.StepGamepad([]gamepad.Pad{p})
		layers.StepGamepad([]gamepad.Pad{{ID: 1, Name: "Xbox", Family: gamepad.FamilyXbox}})
	}
	// Focus is on subtitles; press South to toggle back on.
	pressPad(gamepad.ButtonSouth)
	if !sub.Checked || len(subtitleVals) != 2 || !subtitleVals[1] {
		t.Fatalf("subtitles after gamepad South: checked=%v events=%v, want true", sub.Checked, subtitleVals)
	}
	// DPadUp back to music slider, DPadLeft to decrement by step 0.1 (0.6 -> 0.5).
	pressPad(gamepad.ButtonDPadUp)
	if screen.Root.Focused() != music {
		t.Fatalf("DPadUp did not return to music slider, got %v", screen.Root.Focused())
	}
	pressPad(gamepad.ButtonDPadLeft)
	if !(math.Abs(float64(music.Value-0.5)) <= 1e-4) || len(musicVals) != 2 {
		t.Fatalf("slider after gamepad DPadLeft: value=%v events=%v, want 0.5", music.Value, musicVals)
	}

	// 3. Pointer interaction: drag slider and click toggle.
	tr := music.TrackBounds()
	midY := tr.Origin.Y + tr.Size.Height/2
	rightEnd := core.Point{X: tr.Origin.X + tr.Size.Width, Y: midY}
	if !screen.Root.OnPointerDown(rightEnd) || !screen.Root.OnPointerUp(rightEnd) {
		t.Fatal("pointer click on slider track failed")
	}
	if !(math.Abs(float64(music.Value-1.0)) <= 1e-4) {
		t.Fatalf("slider after pointer drag to right end = %v, want 1.0", music.Value)
	}
	subCenter := centerOf(sub.Bounds())
	if !screen.Root.OnPointerDown(subCenter) || !screen.Root.OnPointerUp(subCenter) {
		t.Fatal("pointer click on subtitles toggle failed")
	}
	if sub.Checked {
		t.Fatal("subtitles toggle did not flip off on pointer click")
	}

	// 4. Radio group interaction: clicking diff_easy turns off diff_normal first.
	easyCenter := centerOf(easy.Bounds())
	if !screen.Root.OnPress(core.PressEvent{Position: easyCenter}) {
		t.Fatal("OnPress on diff_easy failed")
	}
	if !easy.Checked || normal.Checked {
		t.Fatalf("after selecting easy: easy=%v normal=%v, want true/false", easy.Checked, normal.Checked)
	}
	if got := strings.Join(diffEvents, ","); got != "normal=false,easy=true" {
		t.Fatalf("radio events = %q, want normal=false,easy=true", got)
	}
	// Clicking already-checked radio toggle keeps it checked without firing false.
	if !screen.Root.OnPress(core.PressEvent{Position: easyCenter}) {
		t.Fatal("second OnPress on diff_easy failed")
	}
	if !easy.Checked || normal.Checked || len(diffEvents) != 2 {
		t.Fatalf("re-clicking active radio changed state: easy=%v normal=%v events=%v", easy.Checked, normal.Checked, diffEvents)
	}
	// Programmatic SetChecked switches back to normal and reports via Checked.
	if !screen.SetChecked("diff_normal", true) {
		t.Fatal("SetChecked(diff_normal, true) returned false")
	}
	if cEasy, ok := screen.Checked("diff_easy"); !ok || cEasy {
		t.Fatalf("Checked(diff_easy) = %v, %v; want false, true", cEasy, ok)
	}
	if cNorm, ok := screen.Checked("diff_normal"); !ok || !cNorm {
		t.Fatalf("Checked(diff_normal) = %v, %v; want true, true", cNorm, ok)
	}
	if screen.SetChecked("close", true) {
		t.Fatal("SetChecked succeeded on button")
	}
	if _, ok := screen.Checked("close"); ok {
		t.Fatal("Checked returned true for button")
	}

	// 5. Localization refresh updates ProgressBar, Slider, and Toggle labels.
	screen.ApplyCatalog(cat, "zh")
	if hp.Label != "生命值" || music.Label != "音乐" || sub.Label != "字幕" {
		t.Fatalf("ApplyCatalog(zh) labels = hp:%q music:%q sub:%q", hp.Label, music.Label, sub.Label)
	}

	// 6. Accessibility canvas nodes expose progress bar, slider, and toggles.
	a11yNodes := screen.CanvasNodes()
	seen := make(map[string]core.CanvasNode, len(a11yNodes))
	for _, cn := range a11yNodes {
		seen[cn.ID] = cn
	}
	if seen["hp"].Role != core.RoleProgressBar || seen["music"].Role != core.RoleAdjustable || seen["subtitles"].Role != core.RoleCheckbox {
		t.Fatalf("unexpected CanvasNodes roles: hp=%v music=%v sub=%v", seen["hp"].Role, seen["music"].Role, seen["subtitles"].Role)
	}
	_ = closeClicks
}

func TestScreenValueNodesValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		yaml     string
		wantSub  string
		wantLine int
	}{
		{
			name: "progress_bar value above max",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    min: 0
    max: 100
    value: 150
`,
			wantSub:  "out of range",
			wantLine: 9,
		},
		{
			name: "slider value below min",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    min: 10
    max: 100
    value: 5
`,
			wantSub:  "out of range",
			wantLine: 9,
		},
		{
			name: "slider value out of default 0..1 range",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    value: 1.5
`,
			wantSub:  "out of range [0, 1]",
			wantLine: 7,
		},
		{
			name: "progress_bar min greater than max",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    min: 100
    max: 50
    value: 75
`,
			wantSub:  "requires min < max",
			wantLine: 8,
		},
		{
			name: "slider equal min and max",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    min: 5
    max: 5
    value: 5
`,
			wantSub:  "requires min < max",
			wantLine: 8,
		},
		{
			name: "progress_bar explicit zero min and max",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    min: 0
    max: 0
`,
			wantSub:  "requires min < max",
			wantLine: 8,
		},
		{
			name: "slider negative step",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    step: -0.1
`,
			wantSub:  "step must be non-negative",
			wantLine: 7,
		},
		{
			name: "slider NaN value",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    value: .nan
`,
			wantSub:  "value must be finite",
			wantLine: 7,
		},
		{
			name: "slider Inf step",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    step: .inf
`,
			wantSub:  "step must be non-negative",
			wantLine: 7,
		},
		{
			name: "toggle unknown style",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: sub
    type: toggle
    style: radio
`,
			wantSub:  "unknown style",
			wantLine: 7,
		},
		{
			name: "progress_bar invalid fillColor",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    fillColor: notacolor
`,
			wantSub:  "invalid fillColor",
			wantLine: 7,
		},
		{
			name: "duplicate checked in same radio group",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: a
    type: toggle
    group: quality
    checked: true
  - id: b
    type: toggle
    group: quality
    checked: true
`,
			wantSub:  "cannot start checked",
			wantLine: 12,
		},
		{
			name: "explicit zero min on label refused with line",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: lbl
    type: label
    min: 0
`,
			wantSub:  "does not support min",
			wantLine: 7,
		},
		{
			name: "explicit zero step on progress_bar refused with line",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    step: 0
`,
			wantSub:  "does not support step",
			wantLine: 7,
		},
		{
			name: "explicit false checked on slider refused with line",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    checked: false
`,
			wantSub:  "does not support checked",
			wantLine: 7,
		},
		{
			name: "fillColor on slider refused with line",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: vol
    type: slider
    fillColor: '#ff0000'
`,
			wantSub:  "does not support fillColor",
			wantLine: 7,
		},
		{
			name: "focusOrder on progress_bar refused with line",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hp
    type: progress_bar
    focusOrder: 1
`,
			wantSub:  "does not support focusOrder",
			wantLine: 7,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("ParseScreen accepted invalid YAML:\n%s", tc.yaml)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
			if le.Line != tc.wantLine {
				t.Fatalf("error line = %d, want %d (%v)", le.Line, tc.wantLine, err)
			}
			if le.Fix == "" {
				t.Fatalf("error missing actionable Fix: %v", err)
			}
		})
	}
}

func TestCheckScreenValueNodesRules(t *testing.T) {
	src := `version: 1
name: options_check
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    type: vbox
    anchor: center
    width: 140
    height: 160
    background: '#171a21'
    children:
      - id: music
        type: slider
        width: 120
        height: 28
        textKey: options.music
        touchHitSize: 32
        textColor: '#222630'
      - id: subtitles
        type: toggle
        width: 100
        height: 28
        style: switch
        textKey: options.subtitles
        touchHitSize: 36
        textColor: '#ffffff'
      - id: hp
        type: progress_bar
        width: 120
        height: 18
        textKey: hud.missing_in_zh
        max: 100
        value: 80
        background: '#2a1416'
        fillColor: '#e04040'
        textColor: '#ffffff'
`
	doc, err := gamewidget.ParseScreen([]byte(src))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {
				"options.music":     "Music",
				"options.subtitles": "Subtitles",
				"hud.missing_in_zh": "HP",
			},
			"zh": {
				"options.music":     "背景音乐音量设置项",
				"options.subtitles": "启用完整辅助字幕显示",
			},
		},
	})

	has := func(code gamewidget.ScreenIssueCode, nodeID, locale string) bool {
		for _, iss := range issues {
			if iss.Code == code && iss.NodeID == nodeID && (locale == "" || iss.Locale == locale) {
				return true
			}
		}
		return false
	}

	if !has(gamewidget.IssueTouchAreaTooSmall, "music", "") {
		t.Errorf("expected touch_area_too_small on slider music; issues=%+v", issues)
	}
	if !has(gamewidget.IssueTouchAreaTooSmall, "subtitles", "") {
		t.Errorf("expected touch_area_too_small on toggle subtitles; issues=%+v", issues)
	}
	if !has(gamewidget.IssueLowContrast, "music", "") {
		t.Errorf("expected low_contrast on slider music; issues=%+v", issues)
	}
	if !has(gamewidget.IssueTextOverflow, "music", "zh") {
		t.Errorf("expected zh text_overflow on slider music; issues=%+v", issues)
	}
	if !has(gamewidget.IssueTextOverflow, "subtitles", "zh") {
		t.Errorf("expected zh text_overflow on toggle subtitles; issues=%+v", issues)
	}
	if !has(gamewidget.IssueMissingTextKey, "hp", "zh") {
		t.Errorf("expected missing_text_key on progress_bar hp in zh; issues=%+v", issues)
	}
}

func TestScreenValueNodesRadioGroupReentrancy(t *testing.T) {
	doc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: grp
    type: vbox
    width: 200
    height: 120
    children:
      - id: a
        type: toggle
        height: 30
        checked: true
        group: mode
      - id: b
        type: toggle
        height: 30
        group: mode
      - id: c
        type: toggle
        height: 30
        group: mode
`))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}

	var events []string
	var screen *gamewidget.BuiltScreen
	screen, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		OnToggle: map[string]func(bool){
			"a": func(v bool) {
				events = append(events, formatBoolEvent("a", v))
				if !v {
					// Re-entrantly redirect selection to c while a is turning off.
					screen.SetChecked("c", true)
				}
			},
			"b": func(v bool) {
				events = append(events, formatBoolEvent("b", v))
			},
			"c": func(v bool) {
				events = append(events, formatBoolEvent("c", v))
				if v {
					// Re-entrantly setting c to true again must be a no-op (no recursion).
					screen.SetChecked("c", true)
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}

	if !screen.SetChecked("b", true) {
		t.Fatal("SetChecked(b, true) = false")
	}
	// b was unchecked by the re-entrant SetChecked("c", true), so b=true must NOT fire after c=true.
	got := strings.Join(events, ",")
	want := "a=false,b=false,c=true"
	if got != want {
		t.Fatalf("re-entrant radio events = %q, want %q", got, want)
	}
	if a, _ := screen.Checked("a"); a {
		t.Error("a should be unchecked")
	}
	if b, _ := screen.Checked("b"); b {
		t.Error("b should be unchecked")
	}
	if c, _ := screen.Checked("c"); !c {
		t.Error("c should be checked")
	}
}

func TestScreenValueNodesFragmentsAndOverrides(t *testing.T) {
	fsys := fstest.MapFS{
		"screens/parts/meter.screen.yaml": &fstest.MapFile{
			Data: []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: bar
    type: progress_bar
    width: 180
    height: 20
    min: 0
    max: 100
    value: 50
    background: '#222222'
    fillColor: '#e04040'
`),
		},
		"screens/parts/slider_row.screen.yaml": &fstest.MapFile{
			Data: []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: ctrl
    type: slider
    width: 240
    height: 28
    min: 0
    max: 1
    step: 0.1
    value: 0.5
`),
		},
		"screens/parts/radio_pair.screen.yaml": &fstest.MapFile{
			Data: []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: hbox
    width: 220
    height: 28
    children:
      - id: low
        type: toggle
        width: 100
        height: 28
        checked: true
        group: quality
      - id: high
        type: toggle
        width: 100
        height: 28
        group: quality
`),
		},
		"screens/parts/single_toggle.screen.yaml": &fstest.MapFile{
			Data: []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: tog
    type: toggle
    width: 120
    height: 28
    style: checkbox
`),
		},
	}

	mainYAML := []byte(`version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: root
    type: vbox
    width: 300
    height: 260
    children:
      - id: stamina
        screen: screens/parts/meter.screen.yaml
        overrides:
          bar:
            min: 0
            max: 50
            value: 40
            fillColor: '#38b764'
      - id: music
        screen: screens/parts/slider_row.screen.yaml
        overrides:
          ctrl:
            textKey: options.music
            min: 0
            max: 10
            step: 2
            value: 6
            focusOrder: 1
            touchHitSize: 48
      - id: p1
        screen: screens/parts/radio_pair.screen.yaml
      - id: p2
        screen: screens/parts/radio_pair.screen.yaml
      - id: mode_a
        screen: screens/parts/single_toggle.screen.yaml
        overrides:
          tog:
            style: switch
            checked: true
            group: shared_mode
            focusOrder: 2
      - id: mode_b
        screen: screens/parts/single_toggle.screen.yaml
        overrides:
          tog:
            style: switch
            checked: false
            group: shared_mode
            focusOrder: 3
`)
	raw, err := gamewidget.ParseScreen(mainYAML)
	if err != nil {
		t.Fatalf("ParseScreen(v2): %v", err)
	}
	encoded, err := gamewidget.EncodeScreen(raw)
	if err != nil {
		t.Fatalf("EncodeScreen(v2): %v", err)
	}
	reparsed, err := gamewidget.ParseScreen(encoded)
	if err != nil {
		t.Fatalf("re-parse v2: %v", err)
	}
	encoded2, err := gamewidget.EncodeScreen(reparsed)
	if err != nil {
		t.Fatalf("re-encode v2: %v", err)
	}
	if string(encoded) != string(encoded2) {
		t.Fatalf("v2 value-node override round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", encoded, encoded2)
	}

	resolved, err := gamewidget.ResolveScreen(raw, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}

	var sliderChanges []float32
	var toggleEvents []string
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return k },
		OnChange: map[string]func(float32){
			"music/ctrl": func(v float32) { sliderChanges = append(sliderChanges, v) },
		},
		OnToggle: map[string]func(bool){
			"p1/low":     func(v bool) { toggleEvents = append(toggleEvents, formatBoolEvent("p1/low", v)) },
			"p1/high":    func(v bool) { toggleEvents = append(toggleEvents, formatBoolEvent("p1/high", v)) },
			"p2/low":     func(v bool) { toggleEvents = append(toggleEvents, formatBoolEvent("p2/low", v)) },
			"mode_a/tog": func(v bool) { toggleEvents = append(toggleEvents, formatBoolEvent("mode_a", v)) },
			"mode_b/tog": func(v bool) { toggleEvents = append(toggleEvents, formatBoolEvent("mode_b", v)) },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen(resolved): %v", err)
	}

	// Verify progress bar overrides.
	if v, ok := built.Value("stamina/bar"); !ok || v != 40 {
		t.Fatalf("stamina/bar value = %v, %v; want 40, true", v, ok)
	}
	if !built.SetValue("stamina/bar", 999) {
		t.Fatal("SetValue(stamina/bar) = false")
	}
	if v, _ := built.Value("stamina/bar"); v != 50 {
		t.Fatalf("stamina/bar clamped = %v, want 50", v)
	}

	// Verify slider overrides and OnChange.
	sl, ok := built.Widget("music/ctrl").(*gamewidget.Slider)
	if !ok || sl.Min != 0 || sl.Max != 10 || sl.Step != 2 || sl.Value != 6 || sl.TouchHitSize != 48 {
		t.Fatalf("music/ctrl slider = %+v", sl)
	}
	if !built.SetValue("music/ctrl", 8) || len(sliderChanges) != 1 || sliderChanges[0] != 8 {
		t.Fatalf("music/ctrl SetValue changes = %v, want [8]", sliderChanges)
	}

	// Verify fragment-internal radio groups (p1/quality vs p2/quality) are isolated.
	if !built.SetChecked("p1/high", true) {
		t.Fatal("SetChecked(p1/high, true) = false")
	}
	if p1Low, _ := built.Checked("p1/low"); p1Low {
		t.Error("p1/low should turn off when p1/high turns on")
	}
	if p2Low, _ := built.Checked("p2/low"); !p2Low {
		t.Error("p2/low should remain checked; p1 and p2 radio groups must be isolated")
	}

	// Verify explicit group override joins separate fragment instances into one shared radio group.
	if !built.SetChecked("mode_b/tog", true) {
		t.Fatal("SetChecked(mode_b/tog, true) = false")
	}
	if modeA, _ := built.Checked("mode_a/tog"); modeA {
		t.Error("mode_a/tog should turn off when mode_b/tog turns on in shared_mode group")
	}
	wantEvents := "p1/low=false,p1/high=true,mode_a=false,mode_b=true"
	if got := strings.Join(toggleEvents, ","); got != wantEvents {
		t.Fatalf("toggleEvents = %q, want %q", got, wantEvents)
	}

	// Verify invalid value-node overrides are refused.
	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "step override on progress_bar",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: m\n    screen: screens/parts/meter.screen.yaml\n    overrides:\n      bar:\n        step: 5\n",
			want: "does not support step",
		},
		{
			name: "fillColor override on slider",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: s\n    screen: screens/parts/slider_row.screen.yaml\n    overrides:\n      ctrl:\n        fillColor: '#e04040'\n",
			want: "does not support fillColor",
		},
		{
			name: "checked override on slider",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: s\n    screen: screens/parts/slider_row.screen.yaml\n    overrides:\n      ctrl:\n        checked: true\n",
			want: "does not support checked",
		},
		{
			name: "max zero override collapses range",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: m\n    screen: screens/parts/meter.screen.yaml\n    overrides:\n      bar:\n        max: 0\n        value: 0\n",
			want: "requires min < max",
		},
		{
			name: "out-of-range value override",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: m\n    screen: screens/parts/meter.screen.yaml\n    overrides:\n      bar:\n        value: 200\n",
			want: "out of range",
		},
		{
			name: "duplicate checked in shared override group",
			yaml: "version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    screen: screens/parts/single_toggle.screen.yaml\n    overrides:\n      tog:\n        group: shared\n        checked: true\n  - id: b\n    screen: screens/parts/single_toggle.screen.yaml\n    overrides:\n      tog:\n        group: shared\n        checked: true\n",
			want: "already checked",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err != nil {
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("ParseScreen error = %q, want substring %q", err.Error(), tc.want)
				}
				return
			}
			_, err = gamewidget.ResolveScreen(doc, fsys)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ResolveScreen error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func formatBoolEvent(name string, v bool) string {
	if v {
		return name + "=true"
	}
	return name + "=false"
}

func TestScreenValueNodesScreenshots(t *testing.T) {
	screenYAML := []byte(`version: 1
name: hud_and_options
designWidth: 640
designHeight: 360
nodes:
  - id: bg
    type: color_rect
    anchor: fill
    safeArea: false
    background: '#0e1118'
  - id: hud_bars
    type: vbox
    anchor: top_left
    offset:
      x: 18
      "y": 16
    width: 200
    height: 50
    spacing: 6
    children:
      - id: hp
        type: progress_bar
        height: 22
        textKey: hud.hp
        min: 0
        max: 100
        value: 100
        background: '#2a1416'
        fillColor: '#e04040'
        textColor: '#ffffff'
      - id: stamina
        type: progress_bar
        height: 20
        textKey: hud.stamina
        min: 0
        max: 100
        value: 90
        background: '#13261b'
        fillColor: '#38b764'
        textColor: '#ffffff'
  - id: options_panel
    type: vbox
    anchor: center
    offset:
      "y": 24
    width: 340
    height: 224
    padding:
      top: 16
      right: 18
      bottom: 16
      left: 18
    spacing: 10
    background: '#171b24'
    cornerRadius: 8
    children:
      - id: title
        type: label
        height: 22
        textKey: options.title
        fontSize: 15
        textColor: '#ffffff'
      - id: music
        type: slider
        height: 28
        textKey: options.music
        min: 0
        max: 1
        step: 0.1
        value: 0.8
        focusOrder: 1
        textColor: '#e8eef8'
      - id: sfx
        type: slider
        height: 28
        textKey: options.sfx
        min: 0
        max: 1
        step: 0.1
        value: 0.6
        focusOrder: 2
        textColor: '#e8eef8'
      - id: subtitles
        type: toggle
        height: 28
        style: switch
        textKey: options.subtitles
        focusOrder: 3
        textColor: '#e8eef8'
      - id: difficulty_row
        type: hbox
        height: 28
        spacing: 12
        children:
          - id: diff_normal
            type: toggle
            width: 140
            height: 28
            style: checkbox
            checked: true
            group: difficulty
            textKey: options.normal
            focusOrder: 4
            textColor: '#e8eef8'
          - id: diff_hard
            type: toggle
            width: 140
            height: 28
            style: checkbox
            group: difficulty
            textKey: options.hard
            focusOrder: 5
            textColor: '#e8eef8'
`)
	doc, err := gamewidget.ParseScreen(screenYAML)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	texts := map[string]string{
		"hud.hp":            "HP",
		"hud.stamina":       "STAMINA",
		"options.title":     "Options",
		"options.music":     "Music",
		"options.sfx":       "Sound FX",
		"options.subtitles": "Subtitles",
		"options.normal":    "Normal",
		"options.hard":      "Hard",
	}
	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return texts[k] },
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	screen.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	screen.Root.SetFocus(screen.Widget("music"))

	var redrawSig *core.Signal[int]
	const w, h = 640, 360
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "value-nodes-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				screen.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("gameui-value-nodes/before")

	app.Post(func() {
		screen.SetValue("hp", 35)
		screen.SetValue("stamina", 45)
		screen.SetValue("music", 0.3)
		screen.SetValue("sfx", 0.9)
		screen.SetChecked("subtitles", true)
		screen.SetChecked("diff_hard", true)
		screen.Root.SetFocus(screen.Widget("diff_hard"))
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("gameui-value-nodes/after")
}
