package resource_test

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

const forestTheme = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: theme
version: 1
name: forest
styleBoxes:
  button_danger:
    kind: flat
    fill: '#7a2b2b'
    radius: 6
  button_hover:
    kind: flat
    fill: '#36493a'
    border:
      width: 2
      color: '#86a874'
    radius: 6
  button_normal:
    kind: flat
    fill: '#2b3a2e'
    border:
      width: 2
      color: '#5d7a52'
      bottom: 4
    radius: 6
    corners:
      bottomLeft: 0
    shadow:
      color: '#00000080'
      size: 2
      offset:
        "y": 3
    expand:
      right: 1
      left: 1
  dialog:
    kind: image
    image: ui/dialog.png
  focus:
    kind: flat
    border:
      width: 2
      color: '#fbbf24'
  rule:
    kind: line
    color: '#5d7a52'
    thickness: 2
types:
  button:
    normal:
      box: button_normal
      textColor: '#e8f0e0'
    hover:
      box: button_hover
    pressed:
      box: button_hover
      offset:
        "y": 1
    disabled:
      textColor: '#7a857a'
    focus:
      box: focus
    font:
      family: Forest Sans
      size: 18
  label:
    normal:
      textColor: '#e8f0e0'
  panel:
    normal:
      box: dialog
variations:
  danger_button:
    base: button
    normal:
      box: button_danger
  title:
    base: label
    font:
      size: 32
      weight: bold
  warning_title:
    base: title
    normal:
      textColor: '#fbbf24'
`

func TestThemeStylesRoundTripUnchanged(t *testing.T) {
	th, err := resource.ParseAs[*resource.Theme]([]byte(forestTheme))
	if err != nil {
		t.Fatal(err)
	}
	out, err := resource.Encode(th)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != forestTheme {
		t.Fatalf("Encode(Parse(file)) changed the file:\n%s", out)
	}
}

func TestThemeStylesApply(t *testing.T) {
	th, err := resource.ParseAs[*resource.Theme]([]byte(forestTheme))
	if err != nil {
		t.Fatal(err)
	}
	keep := gameui.WidgetStyle{Normal: gameui.StateStyle{TextColor: core.RGB(0x123456)}}
	base := gameui.DefaultTheme()
	base.Styles = map[string]gameui.WidgetStyle{"kept": keep}
	dialog := gameui.NineSlice{Src: core.Bounds{Size: core.Size{Width: 48, Height: 48}}, Left: 12, Top: 12, Right: 12, Bottom: 12}
	var loaded []string
	got := th.ApplyWithImages(base, func(path string) (gameui.NineSlice, bool) {
		loaded = append(loaded, path)
		return dialog, path == "ui/dialog.png"
	})
	if len(base.Styles) != 1 {
		t.Fatalf("ApplyWithImages changed base's Styles: %v", base.Styles)
	}
	if !reflect.DeepEqual(got.Styles["kept"], keep) {
		t.Fatalf("base style not kept: %+v", got.Styles["kept"])
	}
	if len(loaded) != 1 || loaded[0] != "ui/dialog.png" {
		t.Fatalf("images loaded %v, want [ui/dialog.png]", loaded)
	}
	btn := got.Styles["button"]
	nb := btn.Normal.Box
	if nb == nil || nb.Kind != gameui.StyleBoxFlat || nb.Fill != core.RGB(0x2b3a2e) || nb.BorderColor != core.RGB(0x5d7a52) {
		t.Fatalf("button normal box = %+v", nb)
	}
	if nb.BorderWidth != (core.Edges{Top: 2, Right: 2, Bottom: 4, Left: 2}) {
		t.Fatalf("border widths = %+v", nb.BorderWidth)
	}
	if nb.Radius != (gameui.CornerRadii{TopLeft: 6, TopRight: 6, BottomRight: 6, BottomLeft: 0}) {
		t.Fatalf("radii = %+v", nb.Radius)
	}
	if nb.Shadow.Size != 2 || nb.Shadow.Offset != (core.Point{Y: 3}) || nb.Shadow.Color == 0 {
		t.Fatalf("shadow = %+v", nb.Shadow)
	}
	if nb.Expand != (core.Edges{Left: 1, Right: 1}) {
		t.Fatalf("expand = %+v", nb.Expand)
	}
	if btn.Pressed.Offset != (core.Point{Y: 1}) || btn.Hover.Box != btn.Pressed.Box || btn.Focus.Box == nil {
		t.Fatalf("button states = %+v", btn)
	}
	if btn.Font.Family != "Forest Sans" || btn.Font.Size != 18 {
		t.Fatalf("button font = %+v", btn.Font)
	}
	if p := got.Styles["panel"].Normal.Box; p == nil || p.Kind != gameui.StyleBoxImage || !reflect.DeepEqual(p.Image, dialog) {
		t.Fatalf("panel box = %+v", p)
	}
	if v := got.Styles["danger_button"]; v.Base != "button" || v.Normal.Box == nil || v.Normal.Box.Fill != core.RGB(0x7a2b2b) {
		t.Fatalf("danger_button = %+v", v)
	}
	if v := got.Styles["title"]; v.Base != "label" || v.Font.Size != 32 || v.Font.Weight != core.FontWeightBold {
		t.Fatalf("title = %+v", v)
	}
	if v := got.Styles["warning_title"]; v.Base != "title" {
		t.Fatalf("warning_title = %+v", v)
	}

	// Without an image loader the image box is left out and the panel keeps the theme's flat look.
	if p := th.Apply(gameui.DefaultTheme()).Styles["panel"].Normal.Box; p != nil {
		t.Fatalf("Apply kept an image box it cannot load: %+v", p)
	}
}

func TestThemeWithoutStylesLeavesStylesAlone(t *testing.T) {
	th, err := resource.ParseAs[*resource.Theme]([]byte("type: theme\nversion: 1\ncolors:\n  accent: '#f97316'\n"))
	if err != nil {
		t.Fatal(err)
	}
	base := gameui.DefaultTheme()
	if got := th.Apply(base); got.Styles != nil {
		t.Fatalf("Styles = %v, want nil", got.Styles)
	}
}

func TestThemeStylesRefuseInvalidStyles(t *testing.T) {
	const head = "type: theme\nversion: 1\n"
	const box = "styleBoxes:\n  b: {kind: flat}\n"
	for _, tc := range []struct{ name, body, field string }{
		{"UnknownKind", "styleBoxes:\n  b: {kind: gradient}\n", "styleBoxes.b.kind"},
		{"BadFill", "styleBoxes:\n  b: {kind: flat, fill: notacolor}\n", "styleBoxes.b.fill"},
		{"BadBorderColor", "styleBoxes:\n  b: {kind: flat, border: {width: 1, color: notacolor}}\n", "styleBoxes.b.border.color"},
		{"NegativeBorderSide", "styleBoxes:\n  b: {kind: flat, border: {left: -1}}\n", "styleBoxes.b.border.left"},
		{"NegativeRadius", "styleBoxes:\n  b: {kind: flat, radius: -1}\n", "styleBoxes.b.radius"},
		{"NegativeCorner", "styleBoxes:\n  b: {kind: flat, corners: {topRight: -2}}\n", "styleBoxes.b.corners.topRight"},
		{"ShadowWithoutColor", "styleBoxes:\n  b: {kind: flat, shadow: {size: 2}}\n", "styleBoxes.b.shadow.color"},
		{"NegativeExpand", "styleBoxes:\n  b: {kind: image, image: ui/a.png, expand: {top: -1}}\n", "styleBoxes.b.expand.top"},
		{"ImageWithoutPath", "styleBoxes:\n  b: {kind: image}\n", "styleBoxes.b.image"},
		{"FlatWithImage", "styleBoxes:\n  b: {kind: flat, image: ui/a.png}\n", "styleBoxes.b.image"},
		{"ImageWithFill", "styleBoxes:\n  b: {kind: image, image: ui/a.png, fill: '#fff'}\n", "styleBoxes.b.fill"},
		{"LineWithoutColor", "styleBoxes:\n  b: {kind: line}\n", "styleBoxes.b.color"},
		{"FlatWithThickness", "styleBoxes:\n  b: {kind: flat, thickness: 2}\n", "styleBoxes.b.thickness"},
		{"UnknownType", "types:\n  knob: {normal: {textColor: '#fff'}}\n", "types.knob"},
		{"UnknownBox", "types:\n  button: {hover: {box: missing}}\n", "types.button.hover.box"},
		{"BadTextColor", "types:\n  label: {normal: {textColor: nope}}\n", "types.label.normal.textColor"},
		{"FocusTextColor", box + "types:\n  button: {focus: {box: b, textColor: '#fff'}}\n", "types.button.focus"},
		{"TypeFontWeight", "types:\n  button: {font: {weight: heavy}}\n", "types.button.font.weight"},
		{"VariationWithoutBase", "variations:\n  danger: {normal: {textColor: '#f00'}}\n", "variations.danger.base"},
		{"VariationUnknownBase", "variations:\n  danger: {base: knob}\n", "variations.danger.base"},
		{"VariationCycle", "variations:\n  a: {base: b}\n  b: {base: a}\n", "variations.a.base"},
		{"VariationNamedAsType", "variations:\n  label: {base: button}\n", "variations.label"},
		{"VariationUnknownBox", "variations:\n  danger: {base: button, pressed: {box: missing}}\n", "variations.danger.pressed.box"},
		{"UnknownPart", box + "types:\n  slider: {parts: {knob: {normal: b}}}\n", "types.slider.parts.knob"},
		{"PartsOnPartlessType", box + "types:\n  button: {parts: {fill: {normal: b}}}\n", "types.button.parts"},
		{"PartUnknownBox", box + "types:\n  slider: {parts: {thumb: {normal: b, hover: missing}}}\n", "types.slider.parts.thumb.hover"},
		{"VariationPartOfItsType", box + "variations:\n  v: {base: toggle, parts: {fill: {normal: b}}}\n", "variations.v.parts.fill"},
		{"VariationOfVariationPart", box + "variations:\n  a: {base: progress_bar}\n  b: {base: a, parts: {thumb: {normal: b}}}\n", "variations.b.parts.thumb"},
		{"ScrollbarState", box + "types:\n  scrollbar: {normal: {box: b}}\n", "types.scrollbar.normal"},
		{"ScrollbarVariationFont", "variations:\n  thin: {base: scrollbar, font: {size: 12}}\n", "variations.thin.font"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(head + tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want a *loaderr.Error at %s", err, tc.field)
			}
		})
	}
}

func TestThemeStylesRefuseUnknownFields(t *testing.T) {
	for _, body := range []string{
		"styleBoxes:\n  b: {kind: flat, gradient: '#fff'}\n",
		"types:\n  button: {normal: {fill: '#fff'}}\n",
		"types:\n  button: {active: {textColor: '#fff'}}\n",
		"styleBoxes:\n  b: {kind: flat, shadow: {color: '#000', blur: 3}}\n",
		"styleBoxes:\n  b: {kind: flat}\ntypes:\n  slider: {parts: {thumb: {focus: b}}}\n",
		"styleBoxes:\n  b: {kind: flat}\ntypes:\n  slider: {parts: {thumb: {normal: {box: b}}}}\n",
	} {
		if _, err := resource.Parse([]byte("type: theme\nversion: 1\n" + body)); err == nil {
			t.Errorf("Parse accepted an unknown field:\n%s", body)
		}
	}
}

func TestThemeStylesAllWidgetTypes(t *testing.T) {
	const raw = `type: theme
version: 1
name: complete
styleBoxes:
  box: {kind: flat, fill: "#203040", radius: 4}
  focus_ring: {kind: flat, border: {width: 2, color: "#fbbf24"}, radius: 4}
types:
  button: {normal: {box: box, textColor: "#ffffff"}}
  label: {normal: {textColor: "#f0f4f8"}}
  panel: {normal: {box: box}}
  toggle: {normal: {box: box, textColor: "#e2e8f0"}, focus: {box: focus_ring}}
  slider: {normal: {box: box, textColor: "#e2e8f0"}, focus: {box: focus_ring}}
  list: {normal: {box: box, textColor: "#e2e8f0"}, focus: {box: focus_ring}}
  progress_bar: {normal: {box: box, textColor: "#ffffff"}}
  text_field: {normal: {box: box, textColor: "#ffffff"}, focus: {box: focus_ring}}
  scrollbar: {parts: {track: {normal: box}, thumb: {normal: focus_ring}}}
variations:
  compact_toggle: {base: toggle, font: {size: 13}}
  volume_slider: {base: slider, normal: {textColor: "#fde68a"}}
  inventory_list: {base: list, normal: {box: box}}
  health_bar: {base: progress_bar, normal: {textColor: "#fef08a"}}
  search_input: {base: text_field, font: {size: 15}}
  dialog_panel: {base: panel, normal: {box: box}}
  thin_scrollbar: {base: scrollbar, parts: {thumb: {normal: box}}}
`
	th, err := resource.ParseAs[*resource.Theme]([]byte(raw))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	encoded, err := resource.Encode(th)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := resource.ParseAs[*resource.Theme](encoded)
	if err != nil {
		t.Fatalf("ParseAs(encoded): %v", err)
	}
	encoded2, err := resource.Encode(again)
	if err != nil {
		t.Fatalf("Encode(again): %v", err)
	}
	if string(encoded) != string(encoded2) {
		t.Fatalf("round trip changed output:\n%s\n---\n%s", encoded, encoded2)
	}
	applied := th.Apply(gameui.DefaultTheme())
	for _, typ := range gameui.StyleTypes() {
		if _, ok := applied.Styles[typ]; !ok {
			t.Errorf("Apply missing style type %q", typ)
		}
	}
	for _, v := range []string{"compact_toggle", "volume_slider", "inventory_list", "health_bar", "search_input", "dialog_panel", "thin_scrollbar"} {
		if _, ok := applied.Styles[v]; !ok {
			t.Errorf("Apply missing variation %q", v)
		}
	}
}
