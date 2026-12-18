package gamewidget_test

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func TestWidgetAndThemeTextEffects(t *testing.T) {
	themeFX := text.TextEffects{
		Shadow:      core.Point{X: 1, Y: 2},
		ShadowColor: core.RGBA(0x000000, 0.5),
	}
	widgetFX := text.TextEffects{
		Outline:      2,
		OutlineColor: core.RGB(0x000000),
		Underline:    true,
	}

	var captured []gamewidget.TextDrawParams
	th := gamewidget.DefaultTheme()
	th.TextEffects = themeFX
	th.TextDrawer = func(_ *core.Drawing, p gamewidget.TextDrawParams) {
		captured = append(captured, p)
	}

	lbl := &gamewidget.Label{Text: "Score", Effects: widgetFX}
	btn := &gamewidget.Button{Text: "Play"}
	tog := &gamewidget.Toggle{Label: "Sound", Effects: text.TextEffects{Strike: true}}
	sld := &gamewidget.Slider{Label: "Volume"}
	bar := &gamewidget.ProgressBar{Label: "HP", Value: 0.5}
	lst := &gamewidget.List{Items: []string{"Sword"}}
	tb := &gamewidget.TouchButton{Text: "Jump", Effects: widgetFX}
	tf := &gamewidget.TextField{Text: "Hero"}

	root := gamewidget.NewRoot(&gamewidget.VBox{
		Spacing:  4,
		Children: []gamewidget.Widget{lbl, btn, tog, sld, bar, lst, tb, tf},
	})
	root.Theme = &th

	bounds := core.Bounds{Size: core.Size{Width: 320, Height: 480}}
	d := &core.Drawing{}
	root.Draw(d, bounds)

	if len(captured) < 8 {
		t.Fatalf("expected at least 8 text draw calls, got %d", len(captured))
	}
	byText := make(map[string]gamewidget.TextDrawParams, len(captured))
	for _, p := range captured {
		byText[p.Text] = p
	}
	// Label merges widget outline+underline onto theme shadow.
	if got := byText["Score"].Effects; got.Outline != 2 || got.OutlineColor != core.RGB(0x000000) || !got.Underline || got.Shadow != themeFX.Shadow {
		t.Fatalf("Label effects mismatch: %+v", got)
	}
	// Button inherits theme shadow.
	if got := byText["Play"].Effects; got != themeFX {
		t.Fatalf("Button effects = %+v, want theme default %+v", got, themeFX)
	}
	// Toggle merges strike onto theme shadow.
	if got := byText["Sound"].Effects; !got.Strike || got.Shadow != themeFX.Shadow {
		t.Fatalf("Toggle effects mismatch: %+v", got)
	}
	// Slider, ProgressBar, List, TextField inherit theme default.
	for _, name := range []string{"Volume", "HP", "Sword", "Hero"} {
		if got := byText[name].Effects; got != themeFX {
			t.Fatalf("%s effects = %+v, want %+v", name, got, themeFX)
		}
	}
	// TouchButton merges widget effects onto theme shadow.
	if got := byText["Jump"].Effects; got.Outline != 2 || !got.Underline || got.Shadow != themeFX.Shadow {
		t.Fatalf("TouchButton effects mismatch: %+v", got)
	}
}

func TestScreenTextEffectsFormatRoundTripValidationAndBuild(t *testing.T) {
	const raw = `version: 1
name: styled-hud
designWidth: 640
designHeight: 360
nodes:
  - id: title
    type: label
    anchor: top_center
    offset:
      y: 12
    textKey: hud.title
    fontSize: 18
    textColor: "#ffffff"
    outline: 2
    outlineColor: "#000000"
    shadow:
      x: 1
      y: 2
    shadowColor: "#00000088"
    shadowBlur: 1.5
    underline: true
  - id: play
    type: button
    anchor: center
    width: 140
    height: 44
    textKey: hud.play
    textColor: "#ffffff"
    outline: 1.5
    outlineColor: "#111827"
    strike: true
`
	doc, err := gamewidget.ParseScreen([]byte(raw))
	if err != nil {
		t.Fatalf("ParseScreen failed: %v", err)
	}
	enc1, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	doc2, err := gamewidget.ParseScreen(enc1)
	if err != nil {
		t.Fatalf("ParseScreen(EncodeScreen) failed: %v", err)
	}
	enc2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("EncodeScreen second pass failed: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("screen round-trip not deterministic:\n--- first\n%s\n--- second\n%s", enc1, enc2)
	}

	built, err := gamewidget.BuildScreen(doc2, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return k },
	})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}
	lbl, ok := built.Widget("title").(*gamewidget.Label)
	if !ok {
		t.Fatalf("title widget = %T, want *gamewidget.Label", built.Widget("title"))
	}
	if lbl.Effects.Outline != 2 || lbl.Effects.OutlineColor != core.RGB(0x000000) ||
		lbl.Effects.Shadow != (core.Point{X: 1, Y: 2}) || lbl.Effects.ShadowColor != core.Color(0x00000088) ||
		lbl.Effects.ShadowBlur != 1.5 || !lbl.Effects.Underline || lbl.Effects.Strike {
		t.Fatalf("built label effects mismatch: %+v", lbl.Effects)
	}
	btn, ok := built.Widget("play").(*gamewidget.Button)
	if !ok {
		t.Fatalf("play widget = %T, want *gamewidget.Button", built.Widget("play"))
	}
	if btn.Effects.Outline != 1.5 || btn.Effects.OutlineColor != core.RGB(0x111827) || !btn.Effects.Strike {
		t.Fatalf("built button effects mismatch: %+v", btn.Effects)
	}

	// Refuse invalid effect fields and unsupported node types.
	invalidCases := []struct {
		name string
		yaml string
	}{
		{
			name: "outline on color_rect",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: bg\n    type: color_rect\n    outline: 2\n",
		},
		{
			name: "shadow on sprite_row",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: hearts\n    type: sprite_row\n    shadow:\n      x: 1\n      y: 1\n",
		},
		{
			name: "negative outline",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: lbl\n    type: label\n    outline: -1\n",
		},
		{
			name: "bad outlineColor",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: lbl\n    type: label\n    outlineColor: notacolor\n",
		},
		{
			name: "bad shadowColor",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: lbl\n    type: label\n    shadowColor: notacolor\n",
		},
		{
			name: "negative shadowBlur",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: lbl\n    type: label\n    shadowBlur: -2\n",
		},
		{
			name: "underline on color_rect",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: bg\n    type: color_rect\n    underline: true\n",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := gamewidget.ParseScreen([]byte(tc.yaml)); err == nil {
				t.Fatalf("ParseScreen accepted invalid %s", tc.name)
			}
		})
	}
}

func TestCheckScreenContrastUsesOutlineColorWhenSet(t *testing.T) {
	// 1. White text on a bright background fails without an outline.
	plainDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hud_score
    type: label
    anchor: top_left
    width: 140
    height: 24
    textKey: hud.score
    textColor: "#ffffff"
    background: "#eef4ff"
`))
	if err != nil {
		t.Fatalf("ParseScreen plain: %v", err)
	}
	plainIssues := gamewidget.CheckScreen(plainDoc, gamewidget.ScreenCheckOptions{})
	foundContrast := false
	for _, iss := range plainIssues {
		if iss.Code == gamewidget.IssueLowContrast && iss.NodeID == "hud_score" {
			foundContrast = true
		}
	}
	if !foundContrast {
		t.Fatalf("expected low_contrast issue without outline, got %+v", plainIssues)
	}

	// 2. Adding a high-contrast dark outline makes the same bright-background label pass.
	outlinedDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hud_score
    type: label
    anchor: top_left
    width: 140
    height: 24
    textKey: hud.score
    textColor: "#ffffff"
    background: "#eef4ff"
    outline: 2
    outlineColor: "#000000"
`))
	if err != nil {
		t.Fatalf("ParseScreen outlined: %v", err)
	}
	if issues := gamewidget.CheckScreen(outlinedDoc, gamewidget.ScreenCheckOptions{}); len(issues) != 0 {
		t.Fatalf("expected 0 issues with dark outline on bright background, got %+v", issues)
	}

	// 3. Low-contrast outline (dark text with dark outline on a white plate) must fail against outline.
	badOutlineDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hud_bad
    type: label
    anchor: top_left
    width: 140
    height: 24
    textKey: hud.bad
    textColor: "#222222"
    background: "#ffffff"
    outline: 2
    outlineColor: "#000000"
`))
	if err != nil {
		t.Fatalf("ParseScreen bad outline: %v", err)
	}
	badIssues := gamewidget.CheckScreen(badOutlineDoc, gamewidget.ScreenCheckOptions{})
	sawBadOutline := false
	for _, iss := range badIssues {
		if iss.Code == gamewidget.IssueLowContrast && iss.NodeID == "hud_bad" && strings.Contains(iss.Message, "outline") {
			sawBadOutline = true
		}
	}
	if !sawBadOutline {
		t.Fatalf("expected low_contrast against outline, got %+v", badIssues)
	}

	// 4. Theme-inherited outline also satisfies contrast on a bright background.
	th := gamewidget.DefaultTheme()
	th.TextEffects = text.TextEffects{
		Outline:      2,
		OutlineColor: core.RGB(0x000000),
	}
	if issues := gamewidget.CheckScreen(plainDoc, gamewidget.ScreenCheckOptions{Theme: &th}); len(issues) != 0 {
		t.Fatalf("expected theme outline to satisfy contrast, got %+v", issues)
	}

	// 5. Transparent outlineColor on node suppresses theme outline, restoring fill contrast check.
	suppressedDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hud_suppressed
    type: label
    anchor: top_left
    width: 140
    height: 24
    textKey: hud.score
    textColor: "#ffffff"
    background: "#eef4ff"
    outlineColor: "transparent"
`))
	if err != nil {
		t.Fatalf("ParseScreen suppressed: %v", err)
	}
	suppressedIssues := gamewidget.CheckScreen(suppressedDoc, gamewidget.ScreenCheckOptions{Theme: &th})
	sawSuppressedFill := false
	for _, iss := range suppressedIssues {
		if iss.Code == gamewidget.IssueLowContrast && iss.NodeID == "hud_suppressed" && strings.Contains(iss.Message, "against fill") {
			sawSuppressedFill = true
		}
	}
	if !sawSuppressedFill {
		t.Fatalf("expected suppressed outline to check contrast against fill, got %+v", suppressedIssues)
	}
}

func TestHUDBrightBackgroundBeforeAfterGolden(t *testing.T) {
	renderHUD := func(withEffects bool) *core.Drawing {
		d := &core.Drawing{}
		// Bright daylight snow/sky gameplay backdrop.
		d.SetFillColor(core.RGB(0xE8F4FC)).FillRect(0, 0, 320, 120)
		d.SetFillColor(core.RGB(0xFFFBE6)).FillRect(0, 36, 320, 44)
		d.SetFillColor(core.RGB(0xD9F0FF)).FillRect(0, 80, 320, 40)

		var fx text.TextEffects
		var titleFX text.TextEffects
		if withEffects {
			fx = text.TextEffects{
				Outline:      1.5,
				OutlineColor: core.RGB(0x0F172A),
				Shadow:       core.Point{X: 2, Y: 2},
				ShadowColor:  core.RGBA(0x000000, 0.55),
			}
			titleFX = fx
			titleFX.Underline = true
		}

		score := &gamewidget.Label{
			Text:    "SCORE 12800",
			Color:   core.RGB(0xFFFFFF),
			Font:    core.Font{Size: 10},
			Effects: fx,
			Width:   120,
			Height:  24,
		}
		stage := &gamewidget.Label{
			Text:      "STAGE 3",
			Color:     core.RGB(0xFFFDF0),
			Font:      core.Font{Size: 10},
			Effects:   titleFX,
			TextAlign: core.TextAlignEnd,
			Width:     90,
			Height:    24,
		}
		caption := &gamewidget.Label{
			Text:      "COLLECT THE SUN SHARDS!",
			Color:     core.RGB(0xFFFFFF),
			Font:      core.Font{Size: 10},
			Effects:   fx,
			TextAlign: core.TextAlignCenter,
			Width:     280,
			Height:    24,
		}
		canvas := &gamewidget.ScreenCanvas{
			Items: []gamewidget.AnchoredItem{
				{ID: "score", Widget: score, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 12, Y: 10}},
				{ID: "stage", Widget: stage, Anchor: gamewidget.AnchorTopRight, Offset: gamewidget.ScreenOffsetDoc{X: 12, Y: 10}},
				{ID: "caption", Widget: caption, Anchor: gamewidget.AnchorBottomCenter, Offset: gamewidget.ScreenOffsetDoc{Y: 16}},
			},
		}
		root := gamewidget.NewRoot(canvas)
		root.Draw(d, core.Bounds{Size: core.Size{Width: 320, Height: 120}})
		return d
	}

	beforeImg := gametest.RenderOps(320, 120, renderHUD(false), gametest.RenderOptions{
		Background: color.RGBA{R: 232, G: 244, B: 252, A: 255},
	})
	afterImg := gametest.RenderOps(320, 120, renderHUD(true), gametest.RenderOptions{
		Background: color.RGBA{R: 232, G: 244, B: 252, A: 255},
	})

	// Count dark outline/shadow pixels: before has none, after has plenty for readability.
	countDark := func(img *image.RGBA) int {
		b := img.Bounds()
		n := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := img.RGBAAt(x, y)
				if c.R < 80 && c.G < 80 && c.B < 80 {
					n++
				}
			}
		}
		return n
	}
	if beforeDark := countDark(beforeImg); beforeDark != 0 {
		t.Fatalf("expected 0 dark outline pixels in before HUD, got %d", beforeDark)
	}
	if afterDark := countDark(afterImg); afterDark < 200 {
		t.Fatalf("expected strong dark outline/shadow contrast in after HUD, got only %d dark pixels", afterDark)
	}

	gametest.AssertGolden(t, "hud_bright_before", beforeImg)
	gametest.AssertGolden(t, "hud_bright_after", afterImg)
}
