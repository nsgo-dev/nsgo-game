package resource_test

import (
	"bytes"
	"github.com/nsgo-dev/game/pkg/gameui/uiassets"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func TestThemeTextEffectsRoundTripAndApply(t *testing.T) {
	const raw = `type: theme
version: 1
name: HUD Theme
outline: 2
outlineColor: '#000000'
shadow:
  x: 1
  "y": 2
shadowColor: '#00000088'
shadowBlur: 1.5
underline: true
strike: false
`
	th, err := resource.ParseAs[*resource.Theme]([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAs Theme: %v", err)
	}
	enc, err := resource.Encode(th)
	if err != nil {
		t.Fatalf("Encode Theme: %v", err)
	}
	if !bytes.Equal(enc, []byte(resource.SchemaComment+"\n"+raw)) {
		t.Fatalf("Theme text effects round-trip mismatch:\n--- want\n%s\n--- got\n%s", raw, enc)
	}

	base := gameui.DefaultTheme()
	applied := uiassets.ApplyTheme(th, base, nil)
	if applied.TextEffects.Outline != 2 || applied.TextEffects.OutlineColor != core.RGB(0x000000) ||
		applied.TextEffects.Shadow != (core.Point{X: 1, Y: 2}) || applied.TextEffects.ShadowColor != core.Color(0x00000088) ||
		applied.TextEffects.ShadowBlur != 1.5 || !applied.TextEffects.Underline || applied.TextEffects.Strike {
		t.Fatalf("Theme.Apply TextEffects mismatch: %+v", applied.TextEffects)
	}

	// Partial theme preserves existing base TextEffects.
	partial, err := resource.ParseAs[*resource.Theme]([]byte("type: theme\nversion: 1\nname: Partial\n"))
	if err != nil {
		t.Fatalf("ParseAs partial Theme: %v", err)
	}
	kept := uiassets.ApplyTheme(partial, applied, nil)
	if kept.TextEffects != applied.TextEffects {
		t.Fatalf("partial Theme.Apply overwrote TextEffects: got %+v, want %+v", kept.TextEffects, applied.TextEffects)
	}

	// Validation rejects invalid values.
	invalid := []string{
		"type: theme\nversion: 1\noutline: -1\n",
		"type: theme\nversion: 1\noutlineColor: badcolor\n",
		"type: theme\nversion: 1\nshadowColor: badcolor\n",
		"type: theme\nversion: 1\nshadowBlur: -1\n",
	}
	for _, doc := range invalid {
		if _, err := resource.Parse([]byte(doc)); err == nil {
			t.Fatalf("Parse accepted invalid theme:\n%s", doc)
		}
	}
}

func TestLabelStyleRoundTripApplyAndValidation(t *testing.T) {
	raw := readTestdata(t, "hud_title.labelstyle.yaml")
	ls, err := resource.ParseAs[*resource.LabelStyle](raw)
	if err != nil {
		t.Fatalf("ParseAs LabelStyle: %v", err)
	}
	if ls.Kind() != resource.KindLabelStyle {
		t.Fatalf("Kind = %q, want %q", ls.Kind(), resource.KindLabelStyle)
	}
	fx := ls.Effects()
	if fx.Outline != 2 || fx.OutlineColor != core.RGB(0x000000) ||
		fx.Shadow != (core.Point{X: 1, Y: 2}) || fx.ShadowColor != core.Color(0x00000088) ||
		fx.ShadowBlur != 1 || !fx.Underline || fx.Strike {
		t.Fatalf("LabelStyle.Effects mismatch: %+v", fx)
	}

	lbl := &gameui.Label{Text: "Score"}
	uiassets.ApplyLabelStyle(ls, lbl)
	if lbl.Font.Family != "Inter" || lbl.Font.Size != 20 || lbl.Font.Weight != core.FontWeightBold ||
		lbl.Color != core.RGB(0xffffff) || lbl.Effects != fx {
		t.Fatalf("ApplyLabel mismatch: font=%+v color=%#08x effects=%+v", lbl.Font, uint32(lbl.Color), lbl.Effects)
	}

	ps := ls.PlatformStyle(text.PlatformStyle{})
	if ps.Font.Family != "Inter" || ps.Font.Size != 20 || ps.Font.Weight != core.FontWeightBold ||
		ps.Color != core.RGB(0xffffff) || ps.Effects != fx {
		t.Fatalf("PlatformStyle mismatch: %+v", ps)
	}

	// Library sharing and in-place reload.
	lib := resource.NewLibrary(fstest.MapFS{
		"ui/hud.labelstyle.yaml": &fstest.MapFile{Data: raw},
	})
	shared1, err := lib.LabelStyle("ui/hud.labelstyle.yaml")
	if err != nil {
		t.Fatalf("Library.LabelStyle: %v", err)
	}
	shared2, err := lib.LabelStyle("ui/hud.labelstyle.yaml")
	if err != nil || shared1 != shared2 {
		t.Fatalf("Library.LabelStyle did not share pointer: %v", err)
	}
	updated := bytes.ReplaceAll(raw, []byte("size: 20"), []byte("size: 28"))
	if loaded, err := lib.Reload("ui/hud.labelstyle.yaml", updated); err != nil || !loaded {
		t.Fatalf("Library.Reload: loaded=%v err=%v", loaded, err)
	}
	if shared1.Size != 28 {
		t.Fatalf("shared pointer not updated in place: size=%v, want 28", shared1.Size)
	}

	// Reject invalid LabelStyle documents.
	invalid := []string{
		"type: labelStyle\nversion: 1\nsize: -4\n",
		"type: labelStyle\nversion: 1\nweight: heavy\n",
		"type: labelStyle\nversion: 1\ncolor: nope\n",
		"type: labelStyle\nversion: 1\noutline: -1\n",
		"type: labelStyle\nversion: 1\noutlineColor: nope\n",
		"type: labelStyle\nversion: 1\nshadowColor: nope\n",
		"type: labelStyle\nversion: 1\nshadowBlur: -1\n",
		"type: labelStyle\nversion: 1\nunknownField: 1\n",
		"type: labelStyle\nversion: 2\n",
	}
	for _, doc := range invalid {
		if _, err := resource.Parse([]byte(doc)); err == nil {
			t.Fatalf("Parse accepted invalid labelStyle:\n%s", doc)
		}
	}

	// Non-finite shadow offset rejected by Validate.
	bad := &resource.LabelStyle{
		Header: resource.NewHeader(resource.KindLabelStyle),
		Shadow: &resource.TextOffset{X: float32(math.NaN())},
	}
	if err := bad.Validate(); err == nil {
		t.Fatal("Validate accepted NaN shadow offset")
	}
}
