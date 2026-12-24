package gamewidget_test

import (
	"bytes"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

func TestPortraitReferenceDevicesAndScaling(t *testing.T) {
	devs := gamewidget.PortraitReferenceDevices()
	if len(devs) != 2 {
		t.Fatalf("PortraitReferenceDevices len = %d, want 2", len(devs))
	}
	portrait, browser := devs[0], devs[1]
	if portrait.ID != "phone-portrait" || portrait.Class != gamewidget.DevicePhone || !portrait.Touch {
		t.Fatalf("unexpected portrait profile: %+v", portrait)
	}
	if portrait.Width != 360 || portrait.Height != 780 {
		t.Fatalf("portrait size = %v×%v, want 360×780", portrait.Width, portrait.Height)
	}
	if !(portrait.SafeArea.Top > 0) || !(portrait.SafeArea.Bottom > 0) {
		t.Fatalf("portrait profile must have top and bottom insets, got %+v", portrait.SafeArea)
	}

	if browser.ID != "phone-portrait-browser" || browser.Class != gamewidget.DevicePhone || !browser.Touch {
		t.Fatalf("unexpected mobile-browser profile: %+v", browser)
	}
	if browser.Width != 360 || browser.Height != 780 {
		t.Fatalf("browser size = %v×%v, want 360×780", browser.Width, browser.Height)
	}
	if !(browser.SafeArea.Top > portrait.SafeArea.Top) || !(browser.SafeArea.Bottom > portrait.SafeArea.Bottom) {
		t.Fatalf("mobile-browser toolbar insets (%+v) should exceed native portrait insets (%+v)", browser.SafeArea, portrait.SafeArea)
	}

	// Both portrait (390×844) and landscape (844×390) designs share the same 390 pt short side.
	fromPortrait := gamewidget.PortraitReferenceDevicesFor(390, 844)
	fromLandscape := gamewidget.PortraitReferenceDevicesFor(844, 390)
	if !reflect.DeepEqual(fromPortrait, fromLandscape) {
		t.Fatalf("expected symmetric portrait profiles for 390×844 and 844×390:\n  portrait:  %+v\n  landscape: %+v", fromPortrait, fromLandscape)
	}
	if fromPortrait[0].Width != 390 {
		t.Fatalf("scaled portrait width = %v, want 390", fromPortrait[0].Width)
	}

	// Degenerate or non-finite inputs fall back to default 640×360 profiles.
	fallback := gamewidget.PortraitReferenceDevicesFor(float32(math.NaN()), float32(math.Inf(-1)))
	if !reflect.DeepEqual(fallback, devs) {
		t.Fatalf("non-finite PortraitReferenceDevicesFor = %+v, want %+v", fallback, devs)
	}
}

func TestScreenOrientationParseValidateAndRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want gamewidget.ScreenOrientation
	}{
		{
			name: "omitted defaults to any",
			raw:  "version: 1\ndesignWidth: 640\ndesignHeight: 360\n",
			want: gamewidget.ScreenOrientationAny,
		},
		{
			name: "explicit any",
			raw:  "version: 1\ndesignWidth: 640\ndesignHeight: 360\norientation: any\n",
			want: gamewidget.ScreenOrientationAny,
		},
		{
			name: "landscape",
			raw:  "version: 1\ndesignWidth: 640\ndesignHeight: 360\norientation: landscape\n",
			want: gamewidget.ScreenOrientationLandscape,
		},
		{
			name: "portrait",
			raw:  "version: 1\ndesignWidth: 390\ndesignHeight: 844\norientation: portrait\n",
			want: gamewidget.ScreenOrientationPortrait,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gamewidget.ParseScreen([]byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseScreen: %v", err)
			}
			if got := doc.EffectiveOrientation(); got != tc.want {
				t.Fatalf("EffectiveOrientation() = %q, want %q", got, tc.want)
			}
			enc1, err := gamewidget.EncodeScreen(doc)
			if err != nil {
				t.Fatalf("EncodeScreen 1: %v", err)
			}
			doc2, err := gamewidget.ParseScreen(enc1)
			if err != nil {
				t.Fatalf("ParseScreen round-trip: %v", err)
			}
			enc2, err := gamewidget.EncodeScreen(doc2)
			if err != nil {
				t.Fatalf("EncodeScreen 2: %v", err)
			}
			if !bytes.Equal(enc1, enc2) {
				t.Fatalf("round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
			}
			if doc.Orientation == "" && bytes.Contains(enc1, []byte("orientation:")) {
				t.Fatalf("omitted orientation should not serialize orientation key:\n%s", enc1)
			}
		})
	}

	// Unknown, differently cased, or whitespace-padded orientations are refused with field path "orientation".
	for _, bad := range []string{"diagonal", "Landscape", `" landscape "`, `"portrait\n"`} {
		_, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 640\ndesignHeight: 360\norientation: " + bad + "\n"))
		if err == nil {
			t.Fatalf("expected error for invalid orientation %s", bad)
		}
		le, ok := loaderr.As(err)
		if !ok || le.Field != "orientation" {
			t.Fatalf("orientation %s: expected loaderr on field orientation, got %T %v", bad, err, err)
		}
	}

	// Version 2 screens preserve orientation across ResolveScreen with fragments.
	v2Raw := `version: 2
name: pause_v2
designWidth: 640
designHeight: 360
orientation: landscape
nodes:
  - id: card
    screen: parts/card.screen.yaml
`
	v2Doc, err := gamewidget.ParseScreen([]byte(v2Raw))
	if err != nil {
		t.Fatalf("ParseScreen v2: %v", err)
	}
	resolved, err := gamewidget.ResolveScreen(v2Doc, fstest.MapFS{
		"parts/card.screen.yaml": {Data: []byte("version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: bg\n    type: color_rect\n    anchor: center\n    width: 506\n    height: 180\n    background: '#171a21'\n")},
	})
	if err != nil {
		t.Fatalf("ResolveScreen v2: %v", err)
	}
	if resolved.Orientation != gamewidget.ScreenOrientationLandscape {
		t.Fatalf("resolved.Orientation = %q, want landscape", resolved.Orientation)
	}
	if issues := gamewidget.CheckScreen(resolved, gamewidget.ScreenCheckOptions{}); len(issues) != 0 {
		t.Fatalf("resolved v2 landscape screen failed CheckScreen: %+v", issues)
	}
}

func TestCheckScreenPortraitWidePanelAndLandscapeOptOut(t *testing.T) {
	// A 506 pt wide panel fits landscape devices (640, 780, 840) but overflows portrait phones (360 pt wide).
	makeYAML := func(orientation string) string {
		var orientLine string
		if orientation != "" {
			orientLine = "orientation: " + orientation + "\n"
		}
		return `version: 1
name: cards_menu
designWidth: 640
designHeight: 360
` + orientLine + `nodes:
  - id: dim
    type: color_rect
    anchor: fill
    safeArea: false
    background: rgba(10,12,16,0.6)
  - id: cards_panel
    type: vbox
    anchor: center
    width: 506
    height: 220
    padding:
      top: 12
      right: 12
      bottom: 12
      left: 12
    spacing: 8
    background: '#171a21'
    children:
      - id: title
        type: label
        height: 20
        textKey: menu.title
        textColor: '#ffffff'
      - id: ok_btn
        type: button
        height: 28
        textKey: menu.ok
        textColor: '#ffffff'
        background: '#243044'
`
	}

	locales := map[string]map[string]string{
		"en": {"menu.title": "Choose a card", "menu.ok": "Confirm"},
		"zh": {"menu.title": "选择一张卡牌", "menu.ok": "确认"},
	}

	// 1. Default (omitted orientation == any): fails on both portrait phone profiles, reported per device,
	// with no per-locale duplicates and no redundant child-node spam, and never flagging the full-bleed dim backdrop.
	anyDoc, err := gamewidget.ParseScreen([]byte(makeYAML("")))
	if err != nil {
		t.Fatalf("ParseScreen(any): %v", err)
	}
	issues := gamewidget.CheckScreen(anyDoc, gamewidget.ScreenCheckOptions{Locales: locales})
	var safeIssues []gamewidget.ScreenIssue
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueOutsideSafeArea {
			safeIssues = append(safeIssues, iss)
		}
	}
	if len(safeIssues) != 2 {
		t.Fatalf("got %d IssueOutsideSafeArea issues, want 2 (one per portrait profile): %+v", len(safeIssues), safeIssues)
	}
	wantDevices := []string{"Phone 9:19.5 (portrait)", "Phone 9:19.5 (mobile browser)"}
	for i, iss := range safeIssues {
		if iss.NodeID != "cards_panel" {
			t.Errorf("issue[%d].NodeID = %q, want cards_panel", i, iss.NodeID)
		}
		if iss.Locale != "" {
			t.Errorf("issue[%d].Locale = %q, want empty (layout issue independent of locale)", i, iss.Locale)
		}
		if !slices.Equal(iss.Devices, []string{wantDevices[i]}) {
			t.Errorf("issue[%d].Devices = %v, want [%q]", i, iss.Devices, wantDevices[i])
		}
		if len(iss.NodePath) == 0 || iss.NodePath[len(iss.NodePath)-1] != "width" {
			t.Errorf("issue[%d].NodePath = %v, want trailing 'width'", i, iss.NodePath)
		}
		if !strings.Contains(iss.Message, "left by 73 pt") || !strings.Contains(iss.Message, "right by 73 pt") {
			t.Errorf("issue[%d].Message = %q, want left/right 73 pt overshoot", i, iss.Message)
		}
	}

	// Deterministic ordering across repeated checks.
	issues2 := gamewidget.CheckScreen(anyDoc, gamewidget.ScreenCheckOptions{Locales: locales})
	if !reflect.DeepEqual(issues, issues2) {
		t.Fatalf("CheckScreen output is not deterministic:\n1: %+v\n2: %+v", issues, issues2)
	}

	// 2. Landscape-only screen opts out of portrait checks and passes cleanly.
	landscapeDoc, err := gamewidget.ParseScreen([]byte(makeYAML("landscape")))
	if err != nil {
		t.Fatalf("ParseScreen(landscape): %v", err)
	}
	if got := gamewidget.CheckScreen(landscapeDoc, gamewidget.ScreenCheckOptions{Locales: locales}); len(got) != 0 {
		t.Fatalf("landscape-only screen unexpectedly failed CheckScreen: %+v", got)
	}

	// 3. Programmatic option override: ScreenCheckOptions.Orientation can opt out or force portrait checking.
	if got := gamewidget.CheckScreen(anyDoc, gamewidget.ScreenCheckOptions{
		Locales:     locales,
		Orientation: gamewidget.ScreenOrientationLandscape,
	}); len(got) != 0 {
		t.Fatalf("Orientation=landscape override unexpectedly failed: %+v", got)
	}
	forcedPortrait := gamewidget.CheckScreen(landscapeDoc, gamewidget.ScreenCheckOptions{
		Locales:     locales,
		Orientation: gamewidget.ScreenOrientationPortrait,
	})
	if len(forcedPortrait) != 2 || forcedPortrait[0].Code != gamewidget.IssueOutsideSafeArea {
		t.Fatalf("Orientation=portrait override on landscape doc = %+v, want 2 outside_safe_area issues", forcedPortrait)
	}
}

func TestCheckScreenSafeAreaInsetsNotchAndMobileBrowserToolbar(t *testing.T) {
	// Test safeArea:false nodes intruding into top notch (44 pt), top mobile-browser toolbar (92 pt),
	// and bottom home indicator (34 pt) / bottom browser toolbar (68 pt), plus a full-bleed backdrop that must pass.
	src := `version: 1
name: inset_probe
designWidth: 640
designHeight: 360
nodes:
  - id: bg
    type: color_rect
    anchor: fill
    background: '#101216'
  - id: under_notch
    type: label
    anchor: top_center
    safeArea: false
    offset:
      "y": 10
    width: 120
    height: 20
    textKey: ui.notch
    textColor: '#ffffff'
  - id: under_browser_bar
    type: label
    anchor: top_center
    safeArea: false
    offset:
      "y": 60
    width: 120
    height: 20
    textKey: ui.browser
    textColor: '#ffffff'
  - id: under_home_bar
    type: label
    anchor: bottom_center
    safeArea: false
    offset:
      "y": 10
    width: 120
    height: 20
    textKey: ui.bottom
    textColor: '#ffffff'
  - id: safe_label
    type: label
    anchor: top_center
    offset:
      "y": 10
    width: 120
    height: 20
    textKey: ui.safe
    textColor: '#ffffff'
  - id: desktop_only_wide
    type: vbox
    anchor: center
    width: 506
    height: 120
    deviceClasses:
      - desktop
      - ultrawide
    background: '#171a21'
`
	doc, err := gamewidget.ParseScreen([]byte(src))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{})

	byNode := make(map[string][]gamewidget.ScreenIssue)
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueOutsideSafeArea {
			byNode[iss.NodeID] = append(byNode[iss.NodeID], iss)
		}
	}

	if len(byNode["bg"]) != 0 {
		t.Errorf("full-bleed anchor:fill backdrop must not trigger outside_safe_area: %+v", byNode["bg"])
	}
	if len(byNode["safe_label"]) != 0 {
		t.Errorf("safeArea:true label must stay inside safe area: %+v", byNode["safe_label"])
	}
	if len(byNode["desktop_only_wide"]) != 0 {
		t.Errorf("desktop/ultrawide-only wide vbox must not trigger outside_safe_area on phones: %+v", byNode["desktop_only_wide"])
	}

	// under_notch (y=10): inside Tablet top (20), Phone portrait top (44), and Phone mobile browser top (92).
	notchDevs := collectIssueDevices(byNode["under_notch"])
	for _, want := range []string{"Tablet 4:3", "Phone 9:19.5 (portrait)", "Phone 9:19.5 (mobile browser)"} {
		if !slices.Contains(notchDevs, want) {
			t.Errorf("under_notch devices = %v, missing %q", notchDevs, want)
		}
	}
	if len(byNode["under_notch"]) == 0 || byNode["under_notch"][0].NodePath[len(byNode["under_notch"][0].NodePath)-1] != "safeArea" {
		t.Errorf("under_notch NodePath should point at safeArea, got %+v", byNode["under_notch"])
	}

	// under_browser_bar (y=60): clears Tablet (20) and native portrait phone (44), fails ONLY on mobile browser (92).
	browserDevs := collectIssueDevices(byNode["under_browser_bar"])
	if !slices.Equal(browserDevs, []string{"Phone 9:19.5 (mobile browser)"}) {
		t.Errorf("under_browser_bar devices = %v, want [Phone 9:19.5 (mobile browser)]", browserDevs)
	}

	// under_home_bar (bottom offset 10): inside landscape phone (20), tablet (20), portrait phone (34), mobile browser (68).
	bottomDevs := collectIssueDevices(byNode["under_home_bar"])
	for _, want := range []string{"Phone 19.5:9 (notch)", "Tablet 4:3", "Phone 9:19.5 (portrait)", "Phone 9:19.5 (mobile browser)"} {
		if !slices.Contains(bottomDevs, want) {
			t.Errorf("under_home_bar devices = %v, missing %q", bottomDevs, want)
		}
	}
}

func TestCheckScreenSafeAreaEdgeCasesAndPortraitOnlyScreen(t *testing.T) {
	// 1. Portrait-only screen skips landscape and desktop title-bar checks.
	portraitOnlyYAML := `version: 1
name: vertical_menu
designWidth: 390
designHeight: 844
orientation: portrait
nodes:
  - id: header
    type: label
    anchor: top_center
    offset:
      "y": 12
    width: 300
    height: 24
    textKey: ui.header
    textColor: '#ffffff'
    background: '#171a21'
  - id: body
    type: vbox
    anchor: center
    width: 340
    height: 500
    background: '#171a21'
`
	portraitDoc, err := gamewidget.ParseScreen([]byte(portraitOnlyYAML))
	if err != nil {
		t.Fatalf("ParseScreen portraitOnly: %v", err)
	}
	if issues := gamewidget.CheckScreen(portraitDoc, gamewidget.ScreenCheckOptions{}); len(issues) != 0 {
		t.Fatalf("valid portrait-only screen (height 500 fits 390×845 portrait & mobile browser) failed CheckScreen: %+v", issues)
	}

	// 2. Pass-through container does not mask a child extending outside the safe area.
	passThroughYAML := `version: 1
name: touch_overflow
designWidth: 640
designHeight: 360
nodes:
  - id: touch
    type: container
    deviceClasses:
      - phone
    children:
      - id: wide_btn
        type: touch_button
        anchor: bottom_center
        width: 400
        height: 48
        touchHitSize: 48
        textKey: hud.go
        textColor: '#ffffff'
        background: '#1c2638'
`
	ptDoc, err := gamewidget.ParseScreen([]byte(passThroughYAML))
	if err != nil {
		t.Fatalf("ParseScreen passThrough: %v", err)
	}
	var ptSafe []gamewidget.ScreenIssue
	for _, iss := range gamewidget.CheckScreen(ptDoc, gamewidget.ScreenCheckOptions{}) {
		if iss.Code == gamewidget.IssueOutsideSafeArea {
			ptSafe = append(ptSafe, iss)
		}
	}
	if len(ptSafe) != 2 || ptSafe[0].NodeID != "wide_btn" || ptSafe[1].NodeID != "wide_btn" {
		t.Fatalf("expected 2 outside_safe_area issues on child wide_btn (not pass-through container), got %+v", ptSafe)
	}

	// 3. Locale-specific overflow of an hbox of fit_text buttons reports Locale only for the offending locale.
	localeHBoxYAML := `version: 1
name: actions
designWidth: 640
designHeight: 360
nodes:
  - id: row
    type: hbox
    anchor: bottom_center
    offset:
      "y": 16
    spacing: 12
    children:
      - id: btn_a
        type: button
        sizeMode: fit_text
        height: 28
        padding:
          left: 8
          right: 8
        textKey: ui.a
        textColor: '#ffffff'
        background: '#243044'
      - id: btn_b
        type: button
        sizeMode: fit_text
        height: 28
        padding:
          left: 8
          right: 8
        textKey: ui.b
        textColor: '#ffffff'
        background: '#243044'
`
	hboxDoc, err := gamewidget.ParseScreen([]byte(localeHBoxYAML))
	if err != nil {
		t.Fatalf("ParseScreen localeHBox: %v", err)
	}
	hboxIssues := gamewidget.CheckScreen(hboxDoc, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {"ui.a": "Back", "ui.b": "Save"},
			"de": {"ui.a": "Zurück zum Hauptmenü gehen", "ui.b": "Alle Änderungen speichern und fortfahren"},
		},
	})
	var deSafe []gamewidget.ScreenIssue
	for _, iss := range hboxIssues {
		if iss.Code == gamewidget.IssueOutsideSafeArea {
			deSafe = append(deSafe, iss)
		}
	}
	if len(deSafe) != 2 {
		t.Fatalf("expected 2 German-only outside_safe_area issues on portrait phones, got %+v", deSafe)
	}
	for _, iss := range deSafe {
		if iss.NodeID != "row" || iss.Locale != "de" {
			t.Errorf("expected row / locale de, got %+v", iss)
		}
	}

	// 4. Epsilon boundary (<=0.5 pt passes, >0.5 pt fails) and degenerate / NaN / Inf custom DeviceProfiles.
	exactFitYAML := `version: 1
name: exact
designWidth: 640
designHeight: 360
nodes:
  - id: exact_box
    type: color_rect
    anchor: center
    width: 360.4
    height: 100
    background: '#171a21'
`
	exactDoc, err := gamewidget.ParseScreen([]byte(exactFitYAML))
	if err != nil {
		t.Fatalf("ParseScreen exactFit: %v", err)
	}
	cleanPortrait := gamewidget.DeviceProfile{
		ID:     "clean-portrait",
		Name:   "Clean Portrait",
		Class:  gamewidget.DevicePhone,
		Width:  360,
		Height: 780,
		SafeArea: core.Edges{
			Top:    core.Points(44),
			Bottom: core.Points(34),
		},
	}
	nonFiniteInsetPortrait := gamewidget.DeviceProfile{
		ID:     "nan-inset-portrait",
		Name:   "NaN Inset Portrait",
		Class:  gamewidget.DevicePhone,
		Width:  360,
		Height: 780,
		SafeArea: core.Edges{
			Top:    core.Points(44),
			Bottom: core.Points(34),
			Left:   core.Points(float32(math.NaN())),
			Right:  core.Points(-10),
		},
	}
	degenerateIssues := gamewidget.CheckScreen(exactDoc, gamewidget.ScreenCheckOptions{
		Devices: []gamewidget.DeviceProfile{
			{ID: "nan", Name: "NaN", Class: gamewidget.DevicePhone, Width: float32(math.NaN()), Height: 780},
			{ID: "inf", Name: "Inf", Class: gamewidget.DevicePhone, Width: 360, Height: float32(math.Inf(1))},
			{ID: "zero", Name: "Zero", Class: gamewidget.DevicePhone, Width: 0, Height: 0},
			cleanPortrait,
			nonFiniteInsetPortrait,
		},
	})
	if len(degenerateIssues) != 0 {
		t.Fatalf("expected 0 issues for degenerate profiles and <=0.5pt rounding fit, got %+v", degenerateIssues)
	}

	// Just over 0.5 pt per side (width 361.2 -> 0.6 pt left and right) must fail on both clean and non-finite-inset profiles
	// (NaN/negative safe-area insets must clamp to 0 rather than poisoning widget bounds to NaN and skipping the violation).
	overEpsDoc := exactDoc.Clone()
	overEpsDoc.Nodes[0].Width = 361.2
	overEpsIssues := gamewidget.CheckScreen(overEpsDoc, gamewidget.ScreenCheckOptions{
		Devices: []gamewidget.DeviceProfile{cleanPortrait, nonFiniteInsetPortrait},
	})
	if len(overEpsIssues) != 2 || overEpsIssues[0].Code != gamewidget.IssueOutsideSafeArea || overEpsIssues[1].Code != gamewidget.IssueOutsideSafeArea {
		t.Fatalf("expected 2 outside_safe_area issues for 0.6pt overshoot (including NaN-inset profile), got %+v", overEpsIssues)
	}
}

func collectIssueDevices(issues []gamewidget.ScreenIssue) []string {
	var out []string
	for _, iss := range issues {
		out = append(out, iss.Devices...)
	}
	return out
}
