package gamewidget_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestScreenParseValidationAndRoundTrip(t *testing.T) {
	for _, name := range []string{"hud.screen.yaml", "pause.screen.yaml", "reconnect.screen.yaml"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := gamewidget.ParseScreen(data)
		if err != nil {
			t.Fatalf("%s: ParseScreen: %v", name, err)
		}
		encoded, err := gamewidget.EncodeScreen(doc)
		if err != nil {
			t.Fatalf("%s: EncodeScreen: %v", name, err)
		}
		if !bytes.Equal(encoded, data) {
			t.Fatalf("%s: round-trip mismatch:\ngot:\n%s\nwant:\n%s", name, encoded, data)
		}
	}

	invalid := []struct {
		name string
		yaml string
		want string
	}{
		{"empty", "", "empty"},
		{"missing version", "designWidth: 640\ndesignHeight: 360\n", "version"},
		{"zero version", "version: 0\ndesignWidth: 640\ndesignHeight: 360\n", "version"},
		{"future version", "version: 3\ndesignWidth: 640\ndesignHeight: 360\n", "version"},
		{"unknown field", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nextra: 1\n", "extra"},
		{"non-positive designWidth", "version: 1\ndesignWidth: 0\ndesignHeight: 360\n", "designWidth"},
		{"bad scaleMode", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nscaleMode: zoom\n", "scaleMode"},
		{"unknown node type", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: spinner\n", "unknown type"},
		{"unknown anchor", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    anchor: middle\n", "unknown anchor"},
		{"duplicate id", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: dup\n    type: label\n  - id: dup\n    type: button\n", "duplicate node id"},
		{"duplicate focusOrder", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: button\n    focusOrder: 1\n  - id: b\n    type: button\n    focusOrder: 1\n", "repeats focusOrder"},
		{"invalid deviceClass", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: container\n    deviceClasses: [watch]\n", "unknown deviceClass"},
		{"invalid color", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    background: notacolor\n", "invalid background"},
		{"children on leaf", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    children:\n      - id: b\n        type: label\n", "cannot have children"},
		{"yaml anchor", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nname: &n hud\n", "YAML anchors"},
		{"trailing doc", "version: 1\ndesignWidth: 640\ndesignHeight: 360\n---\nversion: 1\n", "trailing YAML document"},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("ParseScreen accepted invalid YAML:\n%s", tc.yaml)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
		})
	}
}

func TestScreenBindingRoundTrip(t *testing.T) {
	data := []byte(gamewidget.ScreenSchemaComment + "\nversion: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: score\n    type: label\n    bind:\n      text: player.score\n      visible: hud.showScore\n")
	doc, err := gamewidget.ParseScreen(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Nodes[0].Bind["text"]; got != "player.score" {
		t.Fatalf("binding = %q", got)
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil || !bytes.Equal(encoded, data) {
		t.Fatalf("encoded = %q, err=%v", encoded, err)
	}
}

// Acceptance: A HUD file with a top-left status box and a bottom-right touch button builds
// and places them in the safe area on a notched phone size and on desktop in a test.
func TestScreenBuildHUDNotchedPhoneAndDesktop(t *testing.T) {
	hudYAML := `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    anchor: top_left
    offset:
      x: 12
      "y": 12
    width: 52
    height: 38
    spacing: 4
    children:
      - id: hearts
        type: sprite_row
        width: 52
        height: 14
        spriteCount: 3
      - id: coins
        type: label
        width: 52
        height: 16
        textKey: hud.coins
  - id: jump
    type: touch_button
    anchor: bottom_right
    offset:
      x: 24
      "y": 28
    width: 52
    height: 52
    touchHitSize: 64
    textKey: hud.jump
  - id: mobile_stick
    type: touch_stick
    anchor: bottom_left
    offset:
      x: 24
      "y": 20
    width: 72
    height: 72
    touchHitSize: 96
    deviceClasses:
      - phone
      - tablet
`
	doc, err := gamewidget.ParseScreen([]byte(hudYAML))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}

	cat := l10n.NewCatalog("en")
	cat.Set("en", "hud.coins", "x 12")
	cat.Set("en", "hud.jump", "Jump")

	// 1. Notched phone: 780x360 with left/right 44 pt notch insets and 20 pt bottom home-indicator inset.
	phone := gamewidget.ReferenceDevices()[0]
	if phone.Class != gamewidget.DevicePhone {
		t.Fatalf("expected phone first in ReferenceDevices, got %+v", phone)
	}
	jumpClicks := 0
	phoneScreen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		SafeArea:       phone.SafeArea,
		DeviceClass:    phone.Class,
		ViewportWidth:  phone.Width,
		ViewportHeight: phone.Height,
		Catalog:        cat,
		Locale:         "en",
		OnClick:        map[string]func(){"jump": func() { jumpClicks++ }},
	})
	if err != nil {
		t.Fatalf("BuildScreen phone: %v", err)
	}
	phoneScreen.Layout(core.Bounds{Size: core.Size{Width: core.Points(phone.Width), Height: core.Points(phone.Height)}})

	statusB := phoneScreen.Widget("status").Bounds()
	// Safe left (44) + offset.x (12) = 56; Safe top (0) + offset.y (12) = 12.
	if statusB.Origin.X != 56 || statusB.Origin.Y != 12 {
		t.Fatalf("phone status origin = (%v, %v), want (56, 12)", statusB.Origin.X, statusB.Origin.Y)
	}
	// Verify status stays strictly inside safe area [44, 736] x [0, 340].
	if !(float32(statusB.Origin.X) >= float32(phone.SafeArea.Left)) ||
		!(float32(statusB.Origin.X+statusB.Size.Width) <= phone.Width-float32(phone.SafeArea.Right)) {
		t.Fatalf("phone status %+v violates horizontal safe area", statusB)
	}

	jumpB := phoneScreen.Widget("jump").Bounds()
	// Right edge 780 - safeRight(44) - offset.x(24) - width(52) = 660.
	// Bottom edge 360 - safeBottom(20) - offset.y(28) - height(52) = 260.
	if jumpB.Origin.X != 660 || jumpB.Origin.Y != 260 || jumpB.Size.Width != 52 || jumpB.Size.Height != 52 {
		t.Fatalf("phone jump bounds = %+v, want origin (660,260) size (52,52)", jumpB)
	}
	if !(float32(jumpB.Origin.X+jumpB.Size.Width) <= phone.Width-float32(phone.SafeArea.Right)) ||
		!(float32(jumpB.Origin.Y+jumpB.Size.Height) <= phone.Height-float32(phone.SafeArea.Bottom)) {
		t.Fatalf("phone jump %+v violates safe area", jumpB)
	}

	// Expanded touch hit size (64 pt diameter around center (686, 286), radius 32):
	// visual edge is at x=660 (26 pt from center), so tapping x=656 (30 pt from center) still hits!
	if !phoneScreen.Root.OnPress(core.PressEvent{Position: core.Point{X: 656, Y: 286}}) {
		t.Fatal("expected tap inside 64 pt expanded touchHitSize to hit jump button")
	}
	if jumpClicks != 1 {
		t.Fatalf("jumpClicks = %d, want 1", jumpClicks)
	}

	// Conditional mobile_stick is visible on phone.
	stickB := phoneScreen.Widget("mobile_stick").Bounds()
	if stickB.Size.Width != 72 || stickB.Origin.X != 68 { // 44 + 24 = 68
		t.Fatalf("phone mobile_stick bounds = %+v, want x=68 w=72", stickB)
	}

	// 2. Desktop: 640x360 with zero safe-area insets.
	desktop := gamewidget.ReferenceDevices()[2]
	if desktop.Class != gamewidget.DeviceDesktop {
		t.Fatalf("expected desktop third in ReferenceDevices, got %+v", desktop)
	}
	desktopScreen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		SafeArea:       desktop.SafeArea,
		DeviceClass:    desktop.Class,
		ViewportWidth:  desktop.Width,
		ViewportHeight: desktop.Height,
		Catalog:        cat,
		Locale:         "en",
	})
	if err != nil {
		t.Fatalf("BuildScreen desktop: %v", err)
	}
	desktopScreen.Layout(core.Bounds{Size: core.Size{Width: core.Points(desktop.Width), Height: core.Points(desktop.Height)}})

	dStatus := desktopScreen.Widget("status").Bounds()
	if dStatus.Origin.X != 12 || dStatus.Origin.Y != 12 {
		t.Fatalf("desktop status origin = (%v, %v), want (12, 12)", dStatus.Origin.X, dStatus.Origin.Y)
	}
	dJump := desktopScreen.Widget("jump").Bounds()
	// 640 - 24 - 52 = 564; 360 - 28 - 52 = 280.
	if dJump.Origin.X != 564 || dJump.Origin.Y != 280 {
		t.Fatalf("desktop jump origin = (%v, %v), want (564, 280)", dJump.Origin.X, dJump.Origin.Y)
	}
	// mobile_stick is restricted to [phone, tablet], so hidden on desktop.
	dStick := desktopScreen.Widget("mobile_stick").Bounds()
	if dStick.Size.Width != 0 || dStick.Size.Height != 0 {
		t.Fatalf("expected mobile_stick hidden on desktop, got bounds %+v", dStick)
	}
}

func TestScreenBuildFocusOrderAndLocaleSwitch(t *testing.T) {
	// Deliberately declare buttons in YAML out of focus order (3, 1, 2) to prove declared focusOrder controls navigation.
	src := `version: 1
name: menu
designWidth: 640
designHeight: 360
nodes:
  - id: third
    type: button
    anchor: center
    offset:
      "y": 40
    width: 120
    height: 26
    textKey: menu.third
    focusOrder: 3
  - id: first
    type: button
    anchor: center
    offset:
      "y": -40
    sizeMode: fit_text
    height: 26
    padding:
      left: 8
      right: 8
    textKey: menu.first
    focusOrder: 1
  - id: second
    type: button
    anchor: center
    width: 120
    height: 26
    textKey: menu.second
    focusOrder: 2
`
	doc, err := gamewidget.ParseScreen([]byte(src))
	if err != nil {
		t.Fatal(err)
	}

	cat := l10n.NewCatalog("en")
	cat.Set("en", "menu.first", "Play")
	cat.Set("en", "menu.second", "Options")
	cat.Set("en", "menu.third", "Quit")
	cat.Set("zh", "menu.first", "从上一个检查点重新开始")
	cat.Set("zh", "menu.second", "设置")
	cat.Set("zh", "menu.third", "退出")

	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Catalog: cat,
		Locale:  "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	first := built.Widget("first")
	second := built.Widget("second")
	third := built.Widget("third")

	// Tab / FocusNext traverses 1 -> 2 -> 3 -> 1.
	built.Root.FocusNext()
	if built.Root.Focused() != first {
		t.Fatalf("1st FocusNext focused %v, want first", built.Root.Focused())
	}
	built.Root.FocusNext()
	if built.Root.Focused() != second {
		t.Fatalf("2nd FocusNext focused %v, want second", built.Root.Focused())
	}
	built.Root.FocusNext()
	if built.Root.Focused() != third {
		t.Fatalf("3rd FocusNext focused %v, want third", built.Root.Focused())
	}
	built.Root.FocusNext()
	if built.Root.Focused() != first {
		t.Fatalf("4th FocusNext wrap focused %v, want first", built.Root.Focused())
	}

	// SpatialNavigator NavDown / NavUp follows declared focusOrder too.
	built.Navigator.Move(gamewidget.NavDown)
	if built.Navigator.Focused() != second {
		t.Fatalf("NavDown focused %v, want second", built.Navigator.Focused())
	}
	built.Navigator.Move(gamewidget.NavUp)
	if built.Navigator.Focused() != first {
		t.Fatalf("NavUp focused %v, want first", built.Navigator.Focused())
	}

	// Switching to zh expands the fit_text button horizontally.
	enWidth := first.Bounds().Size.Width
	built.ApplyCatalog(cat, "zh")
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	zhWidth := first.Bounds().Size.Width
	if !(zhWidth > enWidth) {
		t.Fatalf("expected fit_text width in zh (%v) > en (%v)", zhWidth, enWidth)
	}
}

func TestCheckScreenRules(t *testing.T) {
	src := `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: floor_label
    type: label
    anchor: top_center
    offset:
      "y": 12
    sizeMode: fit_text
    height: 18
    textKey: hud.floor
    textColor: '#8a7d62'
    background: '#1c2230'
  - id: hint
    type: label
    anchor: bottom_center
    offset:
      "y": 70
    width: 160
    height: 22
    padding:
      left: 6
      right: 6
    textKey: hud.hint
    textColor: '#ffffff'
    background: rgba(16,18,22,0.78)
  - id: missing_lbl
    type: label
    anchor: top_left
    sizeMode: fit_text
    height: 18
    textKey: hud.missing
  - id: attack
    type: touch_button
    anchor: bottom_right
    offset:
      x: 92
      "y": 20
    width: 36
    height: 36
    touchHitSize: 36
    deviceClasses:
      - phone
      - tablet
`
	doc, err := gamewidget.ParseScreen([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {
				"hud.floor":   "Floor 1",
				"hud.hint":    "Jump at levers to pull",
				"hud.missing": "Only English",
			},
			"zh": {
				"hud.floor": "第一层 · 地窖",
				"hud.hint":  "靠近拉杆时按下跳跃键即可拉动",
			},
		},
	})

	got := make(map[gamewidget.ScreenIssueCode]gamewidget.ScreenIssue)
	for _, iss := range issues {
		got[iss.Code] = iss
	}

	if iss, ok := got[gamewidget.IssueTouchAreaTooSmall]; !ok || iss.NodeID != "attack" {
		t.Fatalf("expected touch area issue for attack, got %+v", issues)
	}
	if iss, ok := got[gamewidget.IssueTextOverflow]; !ok || iss.NodeID != "hint" || iss.Locale != "zh" {
		t.Fatalf("expected zh overflow issue for hint, got %+v", issues)
	}
	if iss, ok := got[gamewidget.IssueMissingTextKey]; !ok || iss.NodeID != "missing_lbl" || iss.Locale != "zh" {
		t.Fatalf("expected missing textKey issue for missing_lbl in zh, got %+v", issues)
	}
	if iss, ok := got[gamewidget.IssueLowContrast]; !ok || iss.NodeID != "floor_label" {
		t.Fatalf("expected low contrast issue for floor_label, got %+v", issues)
	}
}

func TestScreenRenderInNSGoTestCanvas(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "hud.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gamewidget.ParseScreen(data)
	if err != nil {
		t.Fatal(err)
	}
	cat := l10n.NewCatalog("en")
	cat.Set("en", "hud.coins", "x 12")
	cat.Set("en", "hud.floor.1", "Floor 1")
	cat.Set("en", "hud.pause", "II")
	cat.Set("en", "hud.hint.lever", "Jump at levers")
	cat.Set("en", "hud.jump", "Jump")
	cat.Set("en", "hud.attack", "Hit")

	phone := gamewidget.ReferenceDevices()[0]
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		SafeArea:       phone.SafeArea,
		DeviceClass:    phone.Class,
		ViewportWidth:  phone.Width,
		ViewportHeight: phone.Height,
		Catalog:        cat,
		Locale:         "en",
	})
	if err != nil {
		t.Fatal(err)
	}

	drawn := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "hud-canvas",
			Style:  core.Style{Width: core.Pt(core.Points(phone.Width)), Height: core.Pt(core.Points(phone.Height))},
			Draw: func(d *core.Drawing, size core.Size) {
				built.Draw(d, core.Bounds{Size: size})
				drawn++
			},
		}
	})
	app.Settle()

	if drawn == 0 {
		t.Fatal("expected Canvas.Draw to render BuiltScreen")
	}
	if b := built.Widget("status").Bounds(); b.Origin.X != 56 || b.Origin.Y != 12 {
		t.Fatalf("rendered status bounds = %+v, want origin (56, 12)", b)
	}
	if b := built.Widget("jump").Bounds(); b.Origin.X != 660 || b.Origin.Y != 260 {
		t.Fatalf("rendered jump bounds = %+v, want origin (660, 260)", b)
	}
}

func TestScreenNestedDeviceClassesValidationAndSetDeviceClass(t *testing.T) {
	// 1. Disjoint parent/child deviceClasses are refused by ParseScreen, ValidateScreen, and BuildScreen.
	disjointCases := []struct {
		name     string
		yaml     string
		wantPath string
	}{
		{
			name: "direct disjoint child",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: phone_box
    type: vbox
    deviceClasses: [phone]
    children:
      - id: tablet_lbl
        type: label
        deviceClasses: [tablet]
`,
			wantPath: "nodes[0].children[0].deviceClasses",
		},
		{
			name: "three-level disjoint grandchild",
			yaml: `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: mobile
    type: container
    deviceClasses: [phone, tablet]
    children:
      - id: wide_touch
        type: vbox
        deviceClasses: [tablet, desktop]
        children:
          - id: phone_only
            type: label
            deviceClasses: [phone]
`,
			wantPath: "nodes[0].children[0].children[0].deviceClasses",
		},
	}

	for _, tc := range disjointCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("ParseScreen accepted disjoint deviceClasses:\n%s", tc.yaml)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if le.Field != tc.wantPath {
				t.Errorf("error Field = %q, want %q", le.Field, tc.wantPath)
			}
			if le.Line <= 0 {
				t.Errorf("expected positive Line in %+v", le)
			}
			if !strings.Contains(le.Problem, "do not overlap parent deviceClasses") {
				t.Errorf("error Problem = %q, want overlap message", le.Problem)
			}
			if le.Fix == "" {
				t.Errorf("expected non-empty Fix hint in %+v", le)
			}
		})
	}

	// ValidateScreen and BuildScreen also reject a programmatically constructed disjoint ScreenDoc.
	disjointDoc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:            "phone_box",
				Type:          gamewidget.NodeVBox,
				DeviceClasses: []gamewidget.DeviceClass{gamewidget.DevicePhone},
				Children: []gamewidget.ScreenNodeDoc{
					{
						ID:            "tablet_lbl",
						Type:          gamewidget.NodeLabel,
						DeviceClasses: []gamewidget.DeviceClass{gamewidget.DeviceTablet},
					},
				},
			},
		},
	}
	if err := gamewidget.ValidateScreen(disjointDoc); err == nil {
		t.Fatal("ValidateScreen accepted disjoint nested deviceClasses")
	}
	if _, err := gamewidget.BuildScreen(disjointDoc, gamewidget.ScreenBuildOptions{DeviceClass: gamewidget.DevicePhone}); err == nil {
		t.Fatal("BuildScreen accepted disjoint nested deviceClasses")
	}

	// CheckScreen must treat a hand-constructed disjoint touch node as visible on no device
	// (no spurious IssueTouchAreaTooSmall on phones/tablets).
	disjointTouchDoc := &gamewidget.ScreenDoc{
		Version:      gamewidget.ScreenFormatVersion,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []gamewidget.ScreenNodeDoc{
			{
				ID:            "desktop_group",
				Type:          gamewidget.NodeContainer,
				DeviceClasses: []gamewidget.DeviceClass{gamewidget.DeviceDesktop},
				Children: []gamewidget.ScreenNodeDoc{
					{
						ID:            "tiny_phone_btn",
						Type:          gamewidget.NodeTouchButton,
						Width:         20,
						Height:        20,
						TouchHitSize:  20,
						DeviceClasses: []gamewidget.DeviceClass{gamewidget.DevicePhone},
					},
				},
			},
		},
	}
	for _, iss := range gamewidget.CheckScreen(disjointTouchDoc, gamewidget.ScreenCheckOptions{}) {
		if iss.Code == gamewidget.IssueTouchAreaTooSmall && iss.NodeID == "tiny_phone_btn" {
			t.Fatalf("CheckScreen reported touch area issue on unreachable disjoint node: %+v", iss)
		}
	}

	// 2. Overlapping nested deviceClasses narrow visibility cleanly on every device class and under SetDeviceClass.
	overlapYAML := `version: 1
name: overlap
designWidth: 640
designHeight: 360
nodes:
  - id: mobile
    type: container
    deviceClasses: [phone, tablet]
    children:
      - id: tablet_only_box
        type: vbox
        anchor: top_left
        width: 120
        height: 40
        deviceClasses: [tablet, desktop]
        children:
          - id: inherited_lbl
            type: label
            width: 100
            height: 18
            textKey: hud.tablet_only
`
	doc, err := gamewidget.ParseScreen([]byte(overlapYAML))
	if err != nil {
		t.Fatalf("ParseScreen overlapping: %v", err)
	}
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	checkVisible := func(t *testing.T, built *gamewidget.BuiltScreen, dc gamewidget.DeviceClass) {
		t.Helper()
		built.Layout(bounds)
		wantMobile := dc == "" || dc == gamewidget.DevicePhone || dc == gamewidget.DeviceTablet
		wantTabletOnly := dc == "" || dc == gamewidget.DeviceTablet

		if got := built.Widget("mobile").Bounds().Size.Width > 0; got != wantMobile {
			t.Errorf("dc=%q: mobile visible=%v, want %v", dc, got, wantMobile)
		}
		if got := built.Widget("tablet_only_box").Bounds().Size.Width > 0; got != wantTabletOnly {
			t.Errorf("dc=%q: tablet_only_box visible=%v, want %v", dc, got, wantTabletOnly)
		}
		if got := built.Widget("inherited_lbl").Bounds().Size.Width > 0; got != wantTabletOnly {
			t.Errorf("dc=%q: inherited_lbl visible=%v, want %v", dc, got, wantTabletOnly)
		}
	}

	allClasses := []gamewidget.DeviceClass{
		gamewidget.DevicePhone,
		gamewidget.DeviceTablet,
		gamewidget.DeviceDesktop,
		gamewidget.DeviceUltrawide,
		"",
	}
	for _, dc := range allClasses {
		built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{DeviceClass: dc})
		if err != nil {
			t.Fatalf("BuildScreen(%q): %v", dc, err)
		}
		checkVisible(t, built, dc)
	}

	// Dynamically switching device class after build updates every nested node consistently.
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{DeviceClass: gamewidget.DevicePhone})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	for _, dc := range []gamewidget.DeviceClass{
		gamewidget.DeviceTablet,
		gamewidget.DeviceDesktop,
		gamewidget.DevicePhone,
		gamewidget.DeviceUltrawide,
		"",
		gamewidget.DeviceTablet,
	} {
		built.SetDeviceClass(dc)
		checkVisible(t, built, dc)
	}
}

func TestScreenNodeTypeFieldValidationMatrix(t *testing.T) {
	allTypes := []gamewidget.ScreenNodeType{
		gamewidget.NodeVBox,
		gamewidget.NodeHBox,
		gamewidget.NodeGrid,
		gamewidget.NodeFlow,
		gamewidget.NodeAspectBox,
		gamewidget.NodeScroll,
		gamewidget.NodeTabs,
		gamewidget.NodeContainer,
		gamewidget.NodeLabel,
		gamewidget.NodeButton,
		gamewidget.NodeSpriteRow,
		gamewidget.NodeColorRect,
		gamewidget.NodeTouchStick,
		gamewidget.NodeTouchButton,
		gamewidget.NodeImageProgress,
		gamewidget.NodeControllerReconnect,
		gamewidget.NodeTextField,
		gamewidget.NodeImage,
		gamewidget.NodeProgressBar,
		gamewidget.NodeSlider,
		gamewidget.NodeToggle,
	}

	requiredSnippet := map[gamewidget.ScreenNodeType]string{
		gamewidget.NodeTabs: "    tabs:\n      - textKey: ui.ok\n      - textKey: ui.cancel\n",
	}

	type fieldCase struct {
		field   string
		snippet string
		allowed map[gamewidget.ScreenNodeType]bool
	}

	fields := []fieldCase{
		{
			field:   "titleKey",
			snippet: "    titleKey: controller.disconnected\n",
			allowed: map[gamewidget.ScreenNodeType]bool{gamewidget.NodeControllerReconnect: true},
		},
		{
			field:   "messageKey",
			snippet: "    messageKey: controller.reconnect\n",
			allowed: map[gamewidget.ScreenNodeType]bool{gamewidget.NodeControllerReconnect: true},
		},
		{
			field:   "promptAction",
			snippet: "    promptAction: reconnect\n",
			allowed: map[gamewidget.ScreenNodeType]bool{gamewidget.NodeControllerReconnect: true},
		},
		{
			field:   "background",
			snippet: "    background: '#112233'\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeVBox:        true,
				gamewidget.NodeHBox:        true,
				gamewidget.NodeGrid:        true,
				gamewidget.NodeFlow:        true,
				gamewidget.NodeAspectBox:   true,
				gamewidget.NodeScroll:      true,
				gamewidget.NodeTabs:        true,
				gamewidget.NodeContainer:   true,
				gamewidget.NodeLabel:       true,
				gamewidget.NodeButton:      true,
				gamewidget.NodeSpriteRow:   true,
				gamewidget.NodeColorRect:   true,
				gamewidget.NodeTouchStick:  true,
				gamewidget.NodeTouchButton: true,
				gamewidget.NodeTextField:   true,
				gamewidget.NodeImage:       true,
				gamewidget.NodeProgressBar: true,
				gamewidget.NodeSlider:      true,
				gamewidget.NodeToggle:      true,
			},
		},
		{
			field:   "sizeMode",
			snippet: "    sizeMode: fit_text\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeLabel:  true,
				gamewidget.NodeButton: true,
			},
		},
		{
			field:   "padding",
			snippet: "    padding:\n      left: 6\n      right: 6\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeVBox:      true,
				gamewidget.NodeHBox:      true,
				gamewidget.NodeGrid:      true,
				gamewidget.NodeFlow:      true,
				gamewidget.NodeAspectBox: true,
				gamewidget.NodeScroll:    true,
				gamewidget.NodeTabs:      true,
				gamewidget.NodeLabel:     true,
				gamewidget.NodeButton:    true,
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "spacing",
			snippet: "    spacing: 4\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeVBox:      true,
				gamewidget.NodeHBox:      true,
				gamewidget.NodeGrid:      true,
				gamewidget.NodeFlow:      true,
				gamewidget.NodeTabs:      true,
				gamewidget.NodeSpriteRow: true,
			},
		},
		{
			field:   "hSpacing",
			snippet: "    hSpacing: 8\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeGrid: true,
			},
		},
		{
			field:   "vSpacing",
			snippet: "    vSpacing: 12\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeGrid: true,
			},
		},
		{
			field:   "columns",
			snippet: "    columns: 3\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeGrid: true,
			},
		},
		{
			field:   "direction",
			snippet: "    direction: vertical\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeFlow: true,
			},
		},
		{
			field:   "lineSpacing",
			snippet: "    lineSpacing: 6\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeFlow: true,
			},
		},
		{
			field:   "justify",
			snippet: "    justify: space_between\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeFlow: true,
			},
		},
		{
			field:   "ratio",
			snippet: "    ratio: 1.777\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeAspectBox: true,
			},
		},
		{
			field:   "stretch",
			snippet: "    stretch: cover\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeAspectBox: true,
			},
		},
		{
			field:   "vertical",
			snippet: "    vertical: true\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeScroll: true,
			},
		},
		{
			field:   "horizontal",
			snippet: "    horizontal: true\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeScroll: true,
			},
		},
		{
			field:   "inertia",
			snippet: "    inertia: false\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeScroll: true,
			},
		},
		{
			field:   "scrollbarVisible",
			snippet: "    scrollbarVisible: always\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeScroll: true,
			},
		},
		{
			field:   "tabHeight",
			snippet: "    tabHeight: 40\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTabs: true,
			},
		},
		{
			field:   "tabSpacing",
			snippet: "    tabSpacing: 8\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTabs: true,
			},
		},
		{
			field:   "selected",
			snippet: "    selected: 1\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTabs: true,
			},
		},
		{
			field:   "textKey",
			snippet: "    textKey: ui.ok\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeLabel:       true,
				gamewidget.NodeButton:      true,
				gamewidget.NodeTouchButton: true,
				gamewidget.NodeProgressBar: true,
				gamewidget.NodeSlider:      true,
				gamewidget.NodeToggle:      true,
			},
		},
		{
			field:   "placeholderKey",
			snippet: "    placeholderKey: new_game.name_hint\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "maxLength",
			snippet: "    maxLength: 16\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "keyboard",
			snippet: "    keyboard: number\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "secret",
			snippet: "    secret: true\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "onSubmit",
			snippet: "    onSubmit: start_game\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "fontSize",
			snippet: "    fontSize: 14\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeLabel:       true,
				gamewidget.NodeButton:      true,
				gamewidget.NodeTouchButton: true,
				gamewidget.NodeTextField:   true,
				gamewidget.NodeProgressBar: true,
				gamewidget.NodeSlider:      true,
				gamewidget.NodeToggle:      true,
			},
		},
		{
			field:   "textColor",
			snippet: "    textColor: '#ffffff'\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeLabel:       true,
				gamewidget.NodeButton:      true,
				gamewidget.NodeTouchButton: true,
				gamewidget.NodeTouchStick:  true,
				gamewidget.NodeTextField:   true,
				gamewidget.NodeProgressBar: true,
				gamewidget.NodeSlider:      true,
				gamewidget.NodeToggle:      true,
			},
		},
		{
			field:   "cornerRadius",
			snippet: "    cornerRadius: 6\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeVBox:      true,
				gamewidget.NodeHBox:      true,
				gamewidget.NodeGrid:      true,
				gamewidget.NodeFlow:      true,
				gamewidget.NodeAspectBox: true,
				gamewidget.NodeScroll:    true,
				gamewidget.NodeTabs:      true,
				gamewidget.NodeContainer: true,
				gamewidget.NodeLabel:     true,
				gamewidget.NodeButton:    true,
				gamewidget.NodeColorRect: true,
				gamewidget.NodeTextField: true,
			},
		},
		{
			field:   "focusOrder",
			snippet: "    focusOrder: 1\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeScroll:      true,
				gamewidget.NodeTabs:        true,
				gamewidget.NodeButton:      true,
				gamewidget.NodeTouchButton: true,
				gamewidget.NodeTextField:   true,
				gamewidget.NodeSlider:      true,
				gamewidget.NodeToggle:      true,
			},
		},
		{
			field:   "touchHitSize",
			snippet: "    touchHitSize: 48\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeButton:      true,
				gamewidget.NodeTouchStick:  true,
				gamewidget.NodeTouchButton: true,
				gamewidget.NodeSlider:      true,
				gamewidget.NodeToggle:      true,
			},
		},
		{
			field:   "sprite",
			snippet: "    sprite: art/ui/heart.png\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeSpriteRow: true,
				gamewidget.NodeImage:     true,
			},
		},
		{
			field:   "spriteFrame",
			snippet: "    sprite: art/ui/atlas.json\n    spriteFrame: heart\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeSpriteRow: true,
				gamewidget.NodeImage:     true,
			},
		},
		{
			field:   "scale",
			snippet: "    scale: tile\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImage: true,
			},
		},
		{
			field:   "spriteCount",
			snippet: "    spriteCount: 3\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeSpriteRow: true,
			},
		},
		{
			field:   "under",
			snippet: "    under: art/ui/bar_under.png\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
			},
		},
		{
			field:   "progress",
			snippet: "    progress: art/ui/bar_fill.png\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
			},
		},
		{
			field:   "over",
			snippet: "    over: art/ui/bar_over.png\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
			},
		},
		{
			field:   "fill",
			snippet: "    fill: clockwise\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
			},
		},
		{
			field:   "startAngle",
			snippet: "    startAngle: -90\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
			},
		},
		{
			field:   "span",
			snippet: "    span: 180\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
			},
		},
		{
			field:   "min",
			snippet: "    min: -10\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
				gamewidget.NodeProgressBar:   true,
				gamewidget.NodeSlider:        true,
			},
		},
		{
			field:   "max",
			snippet: "    max: 100\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
				gamewidget.NodeProgressBar:   true,
				gamewidget.NodeSlider:        true,
			},
		},
		{
			field:   "step",
			snippet: "    step: 0.1\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeSlider: true,
			},
		},
		{
			field:   "value",
			snippet: "    value: 0.4\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeImageProgress: true,
				gamewidget.NodeProgressBar:   true,
				gamewidget.NodeSlider:        true,
			},
		},
		{
			field:   "fillColor",
			snippet: "    fillColor: '#e04040'\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeProgressBar: true,
			},
		},
		{
			field:   "style",
			snippet: "    style: switch\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeToggle: true,
			},
		},
		{
			field:   "checked",
			snippet: "    checked: true\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeToggle: true,
			},
		},
		{
			field:   "group",
			snippet: "    group: difficulty\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeToggle: true,
			},
		},
		{
			field:   "child",
			snippet: "    child:\n      id: child\n      type: color_rect\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeAspectBox: true,
				gamewidget.NodeScroll:    true,
			},
		},
		{
			field:   "children",
			snippet: "    children:\n      - id: child\n        type: color_rect\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeVBox:      true,
				gamewidget.NodeHBox:      true,
				gamewidget.NodeGrid:      true,
				gamewidget.NodeFlow:      true,
				gamewidget.NodeContainer: true,
			},
		},
		{
			field:   "tabs",
			snippet: "    tabs:\n      - textKey: ui.ok\n",
			allowed: map[gamewidget.ScreenNodeType]bool{
				gamewidget.NodeTabs: true,
			},
		},
	}

	for _, nt := range allTypes {
		for _, fc := range fields {
			if nt == gamewidget.NodeTabs && fc.field == "selected" {
				// selected: 0 is non-negative and zero-value check only catches non-zero selected on other types;
				// use selected: 0 on tabs with 1 tab to test acceptance.
			}
			t.Run(string(nt)+"/"+fc.field, func(t *testing.T) {
				extra := ""
				if fc.field != "tabs" {
					extra = requiredSnippet[nt]
				}
				src := "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: n\n    type: " + string(nt) + "\n" + extra + fc.snippet
				doc, err := gamewidget.ParseScreen([]byte(src))
				if fc.allowed[nt] {
					if err != nil {
						t.Fatalf("ParseScreen rejected allowed field %s on %s: %v", fc.field, nt, err)
					}
					encoded, err := gamewidget.EncodeScreen(doc)
					if err != nil {
						t.Fatalf("EncodeScreen failed for %s/%s: %v", nt, fc.field, err)
					}
					if _, err := gamewidget.ParseScreen(encoded); err != nil {
						t.Fatalf("ParseScreen round-trip failed for %s/%s: %v", nt, fc.field, err)
					}
					return
				}

				if err == nil {
					t.Fatalf("ParseScreen accepted unsupported field %s on %s", fc.field, nt)
				}
				le, ok := loaderr.As(err)
				if !ok {
					t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
				}
				wantField := fc.field
				if fc.field == "spriteFrame" {
					// Snippet also sets sprite before spriteFrame, so sprite is caught first.
					wantField = "sprite"
				}
				if le.Field != "nodes[0]."+wantField {
					t.Errorf("Field = %q, want %q (err=%v)", le.Field, "nodes[0]."+wantField, err)
				}
				if le.Line <= 0 {
					t.Errorf("expected positive Line for %s/%s: %+v", nt, fc.field, le)
				}
				if le.Fix == "" {
					t.Errorf("expected non-empty Fix hint for %s/%s", nt, fc.field)
				}
			})
		}
	}

	// Also verify spriteFrame alone (without sprite) is refused on non-sprite_row nodes as unsupported.
	_, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: n\n    type: label\n    spriteFrame: heart\n"))
	if err == nil || !strings.Contains(err.Error(), "does not support spriteFrame") {
		t.Fatalf("expected unsupported spriteFrame error on label, got %v", err)
	}
}

func TestScreenAllAllowedStylingFieldsAppliedOnBuild(t *testing.T) {
	// Build a screen exercising every allowed styling/behavioral field on each of the 9 node types
	// and assert BuildScreen applies each field to the resulting widget.
	src := `version: 1
name: all_types
designWidth: 640
designHeight: 360
nodes:
  - id: v
    type: vbox
    anchor: top_left
    width: 140
    height: 90
    padding:
      top: 4
      right: 6
      bottom: 8
      left: 10
    spacing: 5
    background: '#112233'
    cornerRadius: 6
    children:
      - id: h
        type: hbox
        width: 120
        height: 30
        padding:
          top: 2
          right: 3
          bottom: 4
          left: 5
        spacing: 7
        background: '#223344'
        cornerRadius: 4
        children:
          - id: sr
            type: sprite_row
            width: 60
            height: 16
            spacing: 3
            sprite: art/ui/heart.png
            spriteFrame: full
            spriteCount: 4
            background: '#ff3344'
      - id: lbl
        type: label
        sizeMode: fit_text
        height: 20
        padding:
          left: 4
          right: 6
        textKey: ui.lbl
        fontSize: 15
        textColor: '#eeeeee'
        background: '#334455'
        cornerRadius: 3
  - id: cont
    type: container
    anchor: top_right
    width: 160
    height: 120
    background: '#101010'
    cornerRadius: 9
    children:
      - id: rect
        type: color_rect
        anchor: top_left
        width: 40
        height: 20
        background: '#445566'
        cornerRadius: 5
      - id: btn
        type: button
        anchor: bottom_left
        sizeMode: fit_text
        height: 28
        padding:
          top: 2
          right: 8
          bottom: 2
          left: 8
        textKey: ui.btn
        focusOrder: 1
        touchHitSize: 48
        fontSize: 13
        textColor: '#ffffff'
        background: '#243044'
        cornerRadius: 7
  - id: stick
    type: touch_stick
    anchor: bottom_left
    width: 72
    height: 72
    touchHitSize: 96
    textColor: '#aabbcc'
    background: '#112244'
  - id: tbtn
    type: touch_button
    anchor: bottom_right
    width: 52
    height: 52
    textKey: ui.jump
    focusOrder: 2
    touchHitSize: 64
    fontSize: 11
    textColor: '#ddeeff'
    background: '#334466'
  - id: hp_bar
    type: image_progress
    anchor: top_center
    width: 180
    height: 20
    under: art/ui/bar_under.png
    progress: art/ui/bar_fill.png
    over: art/ui/bar_over.png
    fill: clockwise
    startAngle: -90
    span: 270
    min: 5
    max: 50
    value: 25
`
	doc, err := gamewidget.ParseScreen([]byte(src))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Text: func(key string) string { return "T:" + key },
		Sprites: func(path, frame string) (core.ImageSource, core.Bounds, bool) {
			return core.Src("asset:" + path), core.Bounds{Size: core.Size{Width: 32, Height: 32}}, true
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	vbox := built.Widget("v").(*gamewidget.VBox)
	if vbox.Spacing != 5 || vbox.Padding != (core.Edges{Top: 4, Right: 6, Bottom: 8, Left: 10}) || vbox.DrawBackground == nil {
		t.Errorf("vbox fields not applied: spacing=%v padding=%+v hasBg=%v", vbox.Spacing, vbox.Padding, vbox.DrawBackground != nil)
	}

	hbox := built.Widget("h").(*gamewidget.HBox)
	if hbox.Spacing != 7 || hbox.Padding != (core.Edges{Top: 2, Right: 3, Bottom: 4, Left: 5}) || hbox.DrawBackground == nil {
		t.Errorf("hbox fields not applied: spacing=%v padding=%+v hasBg=%v", hbox.Spacing, hbox.Padding, hbox.DrawBackground != nil)
	}

	sr := built.Widget("sr").(*gamewidget.SpriteRow)
	if sr.Spacing != 3 || sr.SpritePath != "art/ui/heart.png" || sr.SpriteFrame != "full" || sr.Count != 4 || sr.Color == 0 {
		t.Errorf("sprite_row fields not applied: %+v", sr)
	}

	lbl := built.Widget("lbl").(*gamewidget.Label)
	if lbl.Text != "T:ui.lbl" || lbl.Font.Size != 15 || lbl.Color == 0 || lbl.Background == 0 || lbl.CornerRadius != 3 || lbl.Padding.Left != 4 || lbl.Padding.Right != 6 {
		t.Errorf("label fields not applied: %+v", lbl)
	}

	cont := built.Widget("cont").(*gamewidget.ScreenCanvas)
	if cont.Background == 0 || cont.CornerRadius != 9 {
		t.Errorf("container fields not applied: bg=%v cr=%v", cont.Background, cont.CornerRadius)
	}

	rect := built.Widget("rect").(*gamewidget.ColorRect)
	if rect.Color == 0 || rect.CornerRadius != 5 {
		t.Errorf("color_rect fields not applied: color=%v cr=%v", rect.Color, rect.CornerRadius)
	}

	btn := built.Widget("btn").(*gamewidget.Button)
	if btn.Text != "T:ui.btn" || btn.Font.Size != 13 || btn.TextColor == 0 || btn.Background == 0 || btn.CornerRadius != 7 || btn.Padding.Left != 8 || btn.FocusOrder != 1 || btn.TouchHitSize != 48 {
		t.Errorf("button fields not applied: %+v", btn)
	}

	stick := built.Widget("stick").(*gamewidget.TouchStick)
	if stick.HitSize != 96 || stick.BaseColor == 0 || stick.KnobColor == 0 {
		t.Errorf("touch_stick fields not applied: %+v", stick)
	}

	tbtn := built.Widget("tbtn").(*gamewidget.TouchButton)
	if tbtn.Text != "T:ui.jump" || tbtn.Font.Size != 11 || tbtn.TextColor == 0 || tbtn.Background == 0 || tbtn.FocusOrder != 2 || tbtn.HitSize != 64 {
		t.Errorf("touch_button fields not applied: %+v", tbtn)
	}

	hpBar := built.Widget("hp_bar").(*gamewidget.ImageProgress)
	if hpBar.Under == nil || hpBar.Progress == nil || hpBar.Over == nil || hpBar.Fill != gamewidget.FillClockwise || hpBar.StartAngle != -90 || hpBar.Span != 270 || hpBar.Min != 5 || hpBar.Max != 50 || hpBar.Value != 25 {
		t.Errorf("image_progress fields not applied: %+v", hpBar)
	}

	if len(built.FocusOrder) != 2 || built.FocusOrder[0] != btn || built.FocusOrder[1] != tbtn {
		t.Errorf("FocusOrder = %+v, want [btn, tbtn]", built.FocusOrder)
	}
}

func TestScreenTitleBarSafeAreaOrderingAndFullscreenClear(t *testing.T) {
	src := `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: backdrop
    type: color_rect
    anchor: fill
    safeArea: false
    background: '#101216'
  - id: status
    type: label
    anchor: top_left
    offset:
      x: 12
      "y": 12
    width: 80
    height: 20
    textKey: hud.status
  - id: pause
    type: button
    anchor: top_right
    offset:
      x: 12
      "y": 12
    width: 44
    height: 44
    textKey: hud.pause
  - id: center_menu
    type: vbox
    anchor: center
    width: 200
    height: 120
  - id: corner
    type: label
    anchor: bottom_right
    offset:
      x: 12
      "y": 12
    width: 60
    height: 20
    textKey: hud.corner
`
	doc, err := gamewidget.ParseScreen([]byte(src))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	winBounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	// Build with Windows-style title bar controls (top 32, right 138):
	// top HUD sits below 32, center menu stays horizontally centered, bottom_right stays flush, fill reaches y=0.
	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		TitleBar: core.Edges{Top: 32, Right: 138},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	screen.Layout(winBounds)

	if bg := screen.Widget("backdrop").Bounds(); bg.Origin.Y != 0 || bg.Size.Height != 360 {
		t.Fatalf("backdrop bounds = %+v, want full-bleed y=0 h=360", bg)
	}
	if st := screen.Widget("status").Bounds(); st.Origin.X != 12 || st.Origin.Y != 44 {
		t.Fatalf("windows status origin = (%v, %v), want (12, 44)", st.Origin.X, st.Origin.Y)
	}
	if pb := screen.Widget("pause").Bounds(); pb.Origin.X != 584 || pb.Origin.Y != 44 {
		t.Fatalf("windows pause origin = (%v, %v), want (584, 44)", pb.Origin.X, pb.Origin.Y)
	}
	if cm := screen.Widget("center_menu").Bounds(); cm.Origin.X != 220 {
		t.Fatalf("windows center_menu x = %v, want 220 (horizontally centered)", cm.Origin.X)
	}
	if br := screen.Widget("corner").Bounds(); br.Origin.X != 568 || br.Origin.Y != 328 {
		t.Fatalf("windows bottom_right origin = (%v, %v), want (568, 328)", br.Origin.X, br.Origin.Y)
	}

	// SetSafeArea after SetTitleBar preserves the active title bar and merges max(Top).
	screen.SetTitleBar(core.Edges{Top: 28, Left: 78})
	screen.SetSafeArea(core.Edges{Top: 10, Bottom: 16})
	screen.Layout(winBounds)
	if st := screen.Widget("status").Bounds(); st.Origin.X != 12 || st.Origin.Y != 40 {
		t.Fatalf("macOS status after SetSafeArea = (%v, %v), want (12, 40)", st.Origin.X, st.Origin.Y)
	}
	if br := screen.Widget("corner").Bounds(); br.Origin.Y != 312 { // 360 - 16 - 12 - 20 = 312
		t.Fatalf("bottom_right y after SetSafeArea = %v, want 312", br.Origin.Y)
	}

	// Entering full screen reports zero title-bar edges and clears the title-bar inset while retaining SafeArea.
	screen.SetTitleBar(core.Edges{})
	screen.Layout(winBounds)
	if st := screen.Widget("status").Bounds(); st.Origin.Y != 22 { // SafeArea.Top (10) + offset.y (12)
		t.Fatalf("fullscreen status y = %v, want 22", st.Origin.Y)
	}
	screen.SetSafeArea(core.Edges{})
	screen.Layout(winBounds)
	if st := screen.Widget("status").Bounds(); st.Origin.Y != 12 {
		t.Fatalf("fullscreen zero-safe-area status y = %v, want 12", st.Origin.Y)
	}
}

func TestCheckScreenTitleBarOverlap(t *testing.T) {
	// Clean HUD & pause screens with default safeArea=true pass with zero title_bar_overlap issues.
	for _, name := range []string{"hud.screen.yaml", "pause.screen.yaml"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := gamewidget.ParseScreen(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, iss := range gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{}) {
			if iss.Code == gamewidget.IssueTitleBarOverlap {
				t.Fatalf("%s unexpectedly reported title_bar_overlap: %+v", name, iss)
			}
		}
	}

	// Screen placing HUD/menu widgets under macOS top-left and Windows top-right window controls is flagged,
	// while a full-bleed anchor:fill backdrop is allowed.
	badYAML := `version: 1
name: overlap
designWidth: 640
designHeight: 360
nodes:
  - id: dim
    type: color_rect
    anchor: fill
    safeArea: false
    background: '#101216'
  - id: mac_hud
    type: label
    anchor: top_left
    safeArea: false
    offset:
      x: 8
      "y": 6
    width: 60
    height: 18
    textKey: hud.mac
  - id: win_menu
    type: button
    anchor: top_right
    safeArea: false
    offset:
      x: 8
      "y": 6
    width: 60
    height: 24
    textKey: hud.win
  - id: safe_hud
    type: label
    anchor: top_left
    offset:
      x: 8
      "y": 6
    width: 60
    height: 18
    textKey: hud.safe
`
	doc, err := gamewidget.ParseScreen([]byte(badYAML))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{})
	overlaps := make(map[string]gamewidget.ScreenIssue)
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueTitleBarOverlap {
			overlaps[iss.NodeID] = iss
		}
	}
	if _, ok := overlaps["dim"]; ok {
		t.Fatalf("full-bleed backdrop should not be flagged for title_bar_overlap: %+v", overlaps["dim"])
	}
	if _, ok := overlaps["safe_hud"]; ok {
		t.Fatalf("safeArea=true HUD should stay clear of title bar controls: %+v", overlaps["safe_hud"])
	}
	if iss, ok := overlaps["mac_hud"]; !ok || !strings.Contains(strings.Join(iss.Devices, ","), "macOS") {
		t.Fatalf("expected mac_hud overlap on macOS, got %+v", overlaps)
	}
	if iss, ok := overlaps["win_menu"]; !ok || !strings.Contains(strings.Join(iss.Devices, ","), "Windows") {
		t.Fatalf("expected win_menu overlap on Windows, got %+v", overlaps)
	}

	// Custom full-screen device profile (zero TitleBar) produces no overlap issues.
	fullIssues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Devices: []gamewidget.DeviceProfile{{
			ID:     "desktop-fullscreen",
			Name:   "Desktop Fullscreen",
			Class:  gamewidget.DeviceDesktop,
			Width:  640,
			Height: 360,
		}},
	})
	for _, iss := range fullIssues {
		if iss.Code == gamewidget.IssueTitleBarOverlap {
			t.Fatalf("fullscreen device with zero TitleBar reported overlap: %+v", iss)
		}
	}
}

func TestNineSliceTileCenter(t *testing.T) {
	img := core.ImageSource{URI: "asset:ui.png", Size: core.Size{Width: 64, Height: 64}}
	ns := gamewidget.NineSlice{
		Image:      img,
		Src:        core.Bounds{Origin: core.Point{X: 10, Y: 20}, Size: core.Size{Width: 24, Height: 20}},
		Left:       6,
		Top:        5,
		Right:      6,
		Bottom:     5,
		TileCenter: true,
	}
	// Center source is 12x10 (at 16,25). Destination 42x35 leaves center dst 30x25:
	// columns: 12, 12, 6 (3 cols); rows: 10, 10, 5 (3 rows) => 9 center tiles + 8 border/corner slices = 17 draw ops.
	var d core.Drawing
	ns.Draw(&d, core.Bounds{Origin: core.Point{X: 4, Y: 8}, Size: core.Size{Width: 42, Height: 35}})
	var imageOps []core.DrawOp
	for _, op := range d.Ops {
		if op.Kind == core.DrawImage {
			imageOps = append(imageOps, op)
		}
	}
	if len(imageOps) != 17 {
		t.Fatalf("TileCenter draw ops = %d, want 17 (8 corners/edges + 3x3 center tiles)", len(imageOps))
	}
	// Check the bottom-right cropped center tile: src (16, 25, 6, 5) -> dst (4+6+24, 8+5+20, 6, 5) = (34, 33, 6, 5).
	foundCropped := false
	for _, op := range imageOps {
		if op.X1 == 16 && op.Y1 == 25 && op.X2 == 6 && op.Y2 == 5 &&
			op.X == 34 && op.Y == 33 && op.W == 6 && op.H == 5 {
			foundCropped = true
			break
		}
	}
	if !foundCropped {
		t.Fatalf("missing cropped bottom-right center tile in ops: %+v", imageOps)
	}
}

func TestImageScreenNodeSimpleNineSliceAndTile(t *testing.T) {
	raw := []byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: icon
    type: image
    anchor: top_left
    sprite: art/ui/ui.atlas.json
    spriteFrame: icon.png
    width: 48
    height: 32
  - id: panel
    type: image
    anchor: center
    sprite: art/ui/ui.atlas.json
    spriteFrame: panel.png
    scale: nine_slice
    width: 320
    height: 200
  - id: bg_tile
    type: image
    anchor: top_left
    sprite: art/ui/ui.atlas.json
    spriteFrame: tile.png
    scale: tile
    width: 50
    height: 30
`)
	doc, err := gamewidget.ParseScreen(raw)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	enc1, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	doc2, err := gamewidget.ParseScreen(enc1)
	if err != nil {
		t.Fatalf("ParseScreen(EncodeScreen): %v", err)
	}
	enc2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("second EncodeScreen: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip differs:\n%s\nvs\n%s", enc1, enc2)
	}

	// Refuses unknown scale and nine_slice without sprite.
	for _, bad := range []struct {
		name, yaml, want string
	}{
		{"unknown scale", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: image\n    sprite: a.png\n    scale: stretch\n", "unknown scale"},
		{"nine_slice without sprite", "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: image\n    scale: nine_slice\n", "without sprite"},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if _, err := gamewidget.ParseScreen([]byte(bad.yaml)); err == nil || !strings.Contains(err.Error(), bad.want) {
				t.Fatalf("ParseScreen error = %v, want %q", err, bad.want)
			}
		})
	}

	atlasImg := core.ImageSource{URI: "asset:art/ui/ui.png", Size: core.Size{Width: 128, Height: 128}}
	frames := map[string]core.Bounds{
		"icon.png":  {Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 16, Height: 16}},
		"panel.png": {Origin: core.Point{X: 32, Y: 0}, Size: core.Size{Width: 32, Height: 24}},
		"tile.png":  {Origin: core.Point{X: 64, Y: 0}, Size: core.Size{Width: 20, Height: 20}},
	}
	insets := map[string]gamewidget.NineSliceInsets{
		"panel.png": {Left: 10, Top: 7, Right: 10, Bottom: 7},
	}

	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Sprites: func(p, frame string) (core.ImageSource, core.Bounds, bool) {
			if p != "art/ui/ui.atlas.json" {
				return core.ImageSource{}, core.Bounds{}, false
			}
			r, ok := frames[frame]
			return atlasImg, r, ok
		},
		SpriteInsets: func(p, frame string) (gamewidget.NineSliceInsets, bool) {
			if p != "art/ui/ui.atlas.json" {
				return gamewidget.NineSliceInsets{}, false
			}
			ins, ok := insets[frame]
			return ins, ok
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}

	panelW, ok := built.Widget("panel").(*gamewidget.Image)
	if !ok {
		t.Fatalf("panel widget = %T, want *gamewidget.Image", built.Widget("panel"))
	}
	if panelW.Scale != gamewidget.ImageScaleNineSlice || panelW.Insets != insets["panel.png"] {
		t.Fatalf("panel widget = %+v, want scale=nine_slice and insets %+v", panelW, insets["panel.png"])
	}

	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	built.Layout(bounds)

	// Draw all three nodes together and count per-frame DrawImage ops:
	// - icon (simple): 1 op stretched to 48x32
	// - panel (nine_slice): 9 ops (4 corners unscaled 10x7, edges and center stretched to 320x200)
	// - bg_tile (tile, 20x20 into 50x30): 3 cols (20,20,10) x 2 rows (20,10) = 6 ops
	var d core.Drawing
	built.Draw(&d, bounds)
	var iconOps, panelOps, tileOps []core.DrawOp
	for _, op := range d.Ops {
		if op.Kind != core.DrawImage {
			continue
		}
		switch {
		case op.X1 >= 0 && op.X1 < 32:
			iconOps = append(iconOps, op)
		case op.X1 >= 32 && op.X1 < 64:
			panelOps = append(panelOps, op)
		case op.X1 >= 64:
			tileOps = append(tileOps, op)
		}
	}
	if len(iconOps) != 1 || iconOps[0].W != 48 || iconOps[0].H != 32 {
		t.Fatalf("simple image ops = %+v, want 1 op sized 48x32", iconOps)
	}
	if len(panelOps) != 9 {
		t.Fatalf("nine_slice image ops = %d, want 9", len(panelOps))
	}
	// Top-left corner stays unscaled 10x7, center stretches to (320-20)x(200-14) = 300x186.
	if panelOps[0].W != 10 || panelOps[0].H != 7 {
		t.Fatalf("nine_slice top-left corner size = %gx%g, want 10x7", panelOps[0].W, panelOps[0].H)
	}
	if panelOps[4].W != 300 || panelOps[4].H != 186 {
		t.Fatalf("nine_slice center size = %gx%g, want 300x186", panelOps[4].W, panelOps[4].H)
	}
	if len(tileOps) != 6 {
		t.Fatalf("tile image ops = %d, want 6 (3x2 grid)", len(tileOps))
	}
	// Bottom-right tile is cropped to 10x10.
	lastTile := tileOps[len(tileOps)-1]
	if lastTile.X2 != 10 || lastTile.Y2 != 10 || lastTile.W != 10 || lastTile.H != 10 {
		t.Fatalf("bottom-right tile = %+v, want 10x10 cropped tile", lastTile)
	}

	// SetHidden toggles *Image visibility cleanly.
	built.SetHidden("panel", true)
	if !panelW.Hidden {
		t.Fatal("SetHidden(panel, true) did not hide *Image")
	}
	built.SetHidden("panel", false)
	if panelW.Hidden {
		t.Fatal("SetHidden(panel, false) did not unhide *Image")
	}
}

func TestNineSlicePanelScreenScreenshots(t *testing.T) {
	// Synthesize a 48x48 ornate panel with 14px beveled corners and corner rivets.
	panelRGBA := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	goldLight := color.NRGBA{R: 0xe8, G: 0xc0, B: 0x66, A: 0xff}
	goldMid := color.NRGBA{R: 0xc7, G: 0x96, B: 0x3b, A: 0xff}
	goldDark := color.NRGBA{R: 0x7c, G: 0x56, B: 0x1c, A: 0xff}
	bronze := color.NRGBA{R: 0x35, G: 0x28, B: 0x1b, A: 0xff}
	rivet := color.NRGBA{R: 0xff, G: 0xea, B: 0xa4, A: 0xff}
	innerLine := color.NRGBA{R: 0x58, G: 0x69, B: 0x86, A: 0xff}
	slate := color.NRGBA{R: 0x1b, G: 0x24, B: 0x36, A: 0xff}

	for y := range 48 {
		for x := range 48 {
			dx := min(x, 47-x)
			dy := min(y, 47-y)
			if dx+dy < 3 {
				continue // chamfered transparent corner
			}
			c := slate
			switch {
			case dx == 0 || dy == 0 || dx+dy == 3:
				c = bronze
			case dx <= 3 || dy <= 3:
				if x < 44 && y < 44 && (x <= 3 || y <= 3) {
					c = goldLight
				} else {
					c = goldDark
				}
			case dx <= 5 || dy <= 5:
				c = goldMid
			case dx == 6 || dy == 6:
				c = bronze
			case dx == 12 || dy == 12:
				c = innerLine
			}
			// Decorative 5x5 corner rivets at (8,8), (39,8), (8,39), (39,39).
			for _, rc := range [][2]int{{8, 8}, {39, 8}, {8, 39}, {39, 39}} {
				adx := x - rc[0]
				if adx < 0 {
					adx = -adx
				}
				ady := y - rc[1]
				if ady < 0 {
					ady = -ady
				}
				if adx+ady <= 2 {
					c = rivet
				} else if adx+ady == 3 {
					c = goldDark
				}
			}
			panelRGBA.SetNRGBA(x, y, c)
		}
	}
	var panelBuf bytes.Buffer
	if err := png.Encode(&panelBuf, panelRGBA); err != nil {
		t.Fatal(err)
	}
	panelImg := core.ImageSource{Data: panelBuf.Bytes(), Size: core.Size{Width: 48, Height: 48}}

	// Synthesize a 24x24 subtle diagonal-grid tile background.
	tileRGBA := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	bgBase := color.NRGBA{R: 0x10, G: 0x15, B: 0x22, A: 0xff}
	bgLine := color.NRGBA{R: 0x17, G: 0x20, B: 0x33, A: 0xff}
	for y := range 24 {
		for x := range 24 {
			if (x+y)%12 == 0 || (x-y+24)%12 == 0 {
				tileRGBA.SetNRGBA(x, y, bgLine)
			} else {
				tileRGBA.SetNRGBA(x, y, bgBase)
			}
		}
	}
	var tileBuf bytes.Buffer
	if err := png.Encode(&tileBuf, tileRGBA); err != nil {
		t.Fatal(err)
	}
	tileImg := core.ImageSource{Data: tileBuf.Bytes(), Size: core.Size{Width: 24, Height: 24}}

	buildFor := func(scale gamewidget.ImageScale, title, subtitle string) *gamewidget.BuiltScreen {
		t.Helper()
		screenYAML := `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: backdrop
    type: image
    anchor: fill
    sprite: art/ui/ui.atlas.json
    spriteFrame: bg_tile.png
    scale: tile
  - id: panel
    type: image
    anchor: center
    sprite: art/ui/ui.atlas.json
    spriteFrame: panel.png
    scale: ` + string(scale) + `
    width: 460
    height: 210
  - id: content
    type: vbox
    anchor: center
    width: 400
    spacing: 14
    padding: {top: 10, right: 16, bottom: 10, left: 16}
    children:
      - id: title
        type: label
        textKey: panel.title
        fontSize: 20
        textColor: '#f7e6be'
        height: 28
      - id: body
        type: label
        textKey: panel.subtitle
        fontSize: 13
        textColor: '#cbd5e1'
        height: 22
      - id: actions
        type: hbox
        spacing: 12
        children:
          - id: confirm
            type: button
            textKey: panel.confirm
            width: 140
            height: 36
            background: '#2b4a7a'
            textColor: '#f8fafc'
            cornerRadius: 6
          - id: cancel
            type: button
            textKey: panel.cancel
            width: 120
            height: 36
            background: '#263043'
            textColor: '#e2e8f0'
            cornerRadius: 6
`
		doc, err := gamewidget.ParseScreen([]byte(screenYAML))
		if err != nil {
			t.Fatalf("ParseScreen(%s): %v", scale, err)
		}
		texts := map[string]string{
			"panel.title":    title,
			"panel.subtitle": subtitle,
			"panel.confirm":  "Continue",
			"panel.cancel":   "Close",
		}
		built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
			Text: func(k string) string { return texts[k] },
			Sprites: func(_, frame string) (core.ImageSource, core.Bounds, bool) {
				switch frame {
				case "panel.png":
					return panelImg, core.Bounds{Size: core.Size{Width: 48, Height: 48}}, true
				case "bg_tile.png":
					return tileImg, core.Bounds{Size: core.Size{Width: 24, Height: 24}}, true
				default:
					return core.ImageSource{}, core.Bounds{}, false
				}
			},
			SpriteInsets: func(_, frame string) (gamewidget.NineSliceInsets, bool) {
				if frame == "panel.png" {
					return gamewidget.NineSliceInsets{Left: 14, Top: 14, Right: 14, Bottom: 14}, true
				}
				return gamewidget.NineSliceInsets{}, false
			},
		})
		if err != nil {
			t.Fatalf("BuildScreen(%s): %v", scale, err)
		}
		return built
	}

	beforeScreen := buildFor(gamewidget.ImageScaleSimple, "Before: scale: simple", "48x48 panel stretched to 460x210 distorts corners")
	afterScreen := buildFor(gamewidget.ImageScaleNineSlice, "After: scale: nine_slice", "14px insets from sidecar keep corners crisp at 460x210")

	active := beforeScreen
	var redrawSig *core.Signal[int]
	const w, h = 640, 360
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "nine-slice-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				active.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("nine-slice/before")

	app.Post(func() {
		active = afterScreen
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("nine-slice/after")
}
