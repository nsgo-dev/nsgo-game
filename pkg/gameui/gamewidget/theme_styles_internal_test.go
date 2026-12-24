package gamewidget

import (
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func styledTestTheme() (Theme, map[string]*StyleBox) {
	boxes := map[string]*StyleBox{
		"normal":   {Fill: core.RGB(0x2b3a2e)},
		"hover":    {Fill: core.RGB(0x36493a)},
		"pressed":  {Fill: core.RGB(0x1f2a21)},
		"danger":   {Fill: core.RGB(0x7a2b2b)},
		"focus":    {BorderColor: core.RGB(0xfbbf24), BorderWidth: core.All(2)},
		"panel":    {Fill: core.RGB(0x101810)},
		"alt":      {Fill: core.RGB(0x404080)},
		"altPanel": {Fill: core.RGB(0x202040)},
	}
	th := DefaultTheme()
	th.Styles = map[string]WidgetStyle{
		StyleTypeButton: {
			Normal:   StateStyle{Box: boxes["normal"], TextColor: core.RGB(0xe8f0e0)},
			Hover:    StateStyle{Box: boxes["hover"]},
			Disabled: StateStyle{TextColor: core.RGB(0x7a857a)},
			Focus:    StateStyle{Box: boxes["focus"]},
			Font:     core.Font{Family: "Forest Sans", Size: 18},
		},
		StyleTypeLabel:  {Normal: StateStyle{TextColor: core.RGB(0xe8f0e0)}},
		StyleTypePanel:  {Normal: StateStyle{Box: boxes["panel"]}},
		"danger_button": {Base: StyleTypeButton, Normal: StateStyle{Box: boxes["danger"]}, Pressed: StateStyle{Offset: core.Point{Y: 1}}},
		"title":         {Base: StyleTypeLabel, Font: core.Font{Size: 32, Weight: core.FontWeightBold}},
		"warning_title": {Base: "title", Normal: StateStyle{TextColor: core.RGB(0xfbbf24)}, Font: core.Font{Italic: true}},
		"loop_a":        {Base: "loop_b", Normal: StateStyle{TextColor: core.RGB(0x010101)}},
		"loop_b":        {Base: "loop_a"},
	}
	return th, boxes
}

func TestWidgetStyleResolution(t *testing.T) {
	th, boxes := styledTestTheme()
	for _, tc := range []struct {
		name          string
		typ, vari     string
		state         WidgetState
		box           *StyleBox
		text          core.Color
		offset        core.Point
		focus         *StyleBox
		wantNoStyling bool
	}{
		{name: "TypeNormal", typ: StyleTypeButton, box: boxes["normal"], text: core.RGB(0xe8f0e0)},
		{name: "HoverFallsBackToNormalForText", typ: StyleTypeButton, state: WidgetState{Hovered: true}, box: boxes["hover"], text: core.RGB(0xe8f0e0)},
		{name: "PressedFallsBackToHover", typ: StyleTypeButton, state: WidgetState{Pressed: true, Hovered: true}, box: boxes["hover"], text: core.RGB(0xe8f0e0)},
		{name: "DisabledFallsBackToNormalBox", typ: StyleTypeButton, state: WidgetState{Disabled: true}, box: boxes["normal"], text: core.RGB(0x7a857a)},
		{name: "FocusOverlay", typ: StyleTypeButton, state: WidgetState{Focused: true}, box: boxes["normal"], text: core.RGB(0xe8f0e0), focus: boxes["focus"]},
		{name: "NoFocusOverlayWhenDisabled", typ: StyleTypeButton, state: WidgetState{Focused: true, Disabled: true}, box: boxes["normal"], text: core.RGB(0x7a857a)},
		{name: "VariationOverBase", typ: StyleTypeButton, vari: "danger_button", box: boxes["danger"], text: core.RGB(0xe8f0e0)},
		{name: "BaseStateBeforeVariationFallback", typ: StyleTypeButton, vari: "danger_button", state: WidgetState{Hovered: true}, box: boxes["hover"], text: core.RGB(0xe8f0e0)},
		{name: "VariationPressedOffset", typ: StyleTypeButton, vari: "danger_button", state: WidgetState{Pressed: true}, box: boxes["hover"], text: core.RGB(0xe8f0e0), offset: core.Point{Y: 1}},
		{name: "VariationChain", typ: StyleTypeLabel, vari: "warning_title", text: core.RGB(0xfbbf24)},
		{name: "UnknownVariationUsesType", typ: StyleTypeButton, vari: "missing", box: boxes["normal"], text: core.RGB(0xe8f0e0)},
		{name: "VariationOfAnotherTypeStillTakesWidgetType", typ: StyleTypeButton, vari: "title", box: boxes["normal"], text: core.RGB(0xe8f0e0)},
		{name: "CycleEnds", typ: StyleTypeLabel, vari: "loop_a", text: core.RGB(0x010101)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := th.widgetStyle(tc.typ, tc.vari, tc.state)
			if got.box != tc.box || got.textColor != tc.text || got.offset != tc.offset || got.focusBox != tc.focus {
				t.Fatalf("widgetStyle = %+v, want box %p text %v offset %v focus %p", got, tc.box, tc.text, tc.offset, tc.focus)
			}
		})
	}

	plain := DefaultTheme()
	if got := plain.widgetStyle(StyleTypeButton, "danger_button", WidgetState{Pressed: true}); got != (resolvedStyle{}) {
		t.Fatalf("a theme without Styles resolved %+v", got)
	}
}

func TestStyleFontMergesBaseFirst(t *testing.T) {
	th, _ := styledTestTheme()
	f := th.styleFont(StyleTypeLabel, "warning_title")
	if f.Size != 32 || f.Weight != core.FontWeightBold || !f.Italic {
		t.Fatalf("warning_title font = %+v, want size 32 bold italic", f)
	}
	if f := th.styleFont(StyleTypeButton, ""); f.Family != "Forest Sans" || f.Size != 18 || f.Weight != th.Font.Weight {
		t.Fatalf("button font = %+v, want Forest Sans 18 over the theme font", f)
	}
	if f := th.styleFont(StyleTypePanel, ""); !reflect.DeepEqual(f, th.Font) {
		t.Fatalf("panel font = %+v, want the theme font %+v", f, th.Font)
	}
}

func fillColors(d *core.Drawing) []core.Color {
	var out []core.Color
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillColor {
			out = append(out, op.Color)
		}
	}
	return out
}

func TestStyledWidgetsDraw(t *testing.T) {
	th, boxes := styledTestTheme()
	quit := &Button{Text: "Quit", Variation: "danger_button", Width: 120, Height: 40}
	ok := &Button{Text: "OK", Width: 120, Height: 40}
	inline := &Button{Text: "Inline", Background: core.RGB(0x00ff00), Width: 120, Height: 40}
	root := &Root{Theme: &th, Child: &VBox{Children: []Widget{quit, ok, inline}}}
	bounds := core.Bounds{Size: core.Size{Width: 200, Height: 200}}

	d := &core.Drawing{}
	root.Draw(d, bounds)
	fills := fillColors(d)
	for _, want := range []core.Color{boxes["danger"].Fill, boxes["normal"].Fill, core.RGB(0x00ff00)} {
		if !slices.Contains(fills, want) {
			t.Fatalf("fills %v lack %v", fills, want)
		}
	}
	if slices.Contains(fills, th.Background) {
		t.Fatalf("a styled button drew the theme's flat background")
	}

	root.hovered = ok
	d = &core.Drawing{}
	root.Draw(d, bounds)
	if !slices.Contains(fillColors(d), boxes["hover"].Fill) {
		t.Fatalf("hovered button did not draw the hover box")
	}

	root.hovered = nil
	root.hasFocus, root.focused = true, ok
	d = &core.Drawing{}
	root.Draw(d, bounds)
	if !slices.Contains(fillColors(d), boxes["focus"].BorderColor) {
		t.Fatalf("focused button did not draw the focus box")
	}
}

func TestPanelThemeStylesSubtree(t *testing.T) {
	outer, boxes := styledTestTheme()
	inner := DefaultTheme()
	inner.Font.Size = 30
	inner.Styles = map[string]WidgetStyle{
		StyleTypeButton: {Normal: StateStyle{Box: boxes["alt"]}},
		StyleTypePanel:  {Normal: StateStyle{Box: boxes["altPanel"]}},
	}
	outsideLabel := &Label{Text: "Wide text"}
	insideLabel := &Label{Text: "Wide text"}
	insideButton := &Button{Text: "Go", Width: 80, Height: 32}
	themed := &Panel{Theme: &inner, Child: &VBox{Children: []Widget{insideLabel, insideButton}}}
	root := &Root{Theme: &outer, TextScale: 1.5, Child: &VBox{Children: []Widget{outsideLabel, themed}}}

	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	fills := fillColors(d)
	if !slices.Contains(fills, boxes["alt"].Fill) || !slices.Contains(fills, boxes["altPanel"].Fill) {
		t.Fatalf("subtree did not draw with the panel's theme: %v", fills)
	}
	if slices.Contains(fills, boxes["normal"].Fill) || slices.Contains(fills, boxes["panel"].Fill) {
		t.Fatalf("subtree drew with the inherited theme's styles: %v", fills)
	}
	if !(insideLabel.Bounds().Size.Height > outsideLabel.Bounds().Size.Height) {
		t.Fatalf("inside label height %v not larger than outside %v: the panel's font did not reach layout", insideLabel.Bounds().Size.Height, outsideLabel.Bounds().Size.Height)
	}

	parent := root.theme()
	scoped := scopeTheme(themed.Theme, &parent)
	if scoped.TextScale != 1.5 || scoped.measureCache != parent.measureCache {
		t.Fatalf("scoped theme TextScale %v cache shared %v, want the inherited scale and cache", scoped.TextScale, scoped.measureCache == parent.measureCache)
	}
	if scopeTheme(nil, &parent) != &parent {
		t.Fatalf("a panel without Theme did not keep the inherited theme")
	}
}

func TestPanelThemeCaretPlacement(t *testing.T) {
	outer := DefaultTheme()
	outer.TextMeasurer = func(s string, f core.Font) (float32, float32) {
		return float32(len(s)) * float32(f.Size) / 2, float32(f.Size)
	}
	inner := DefaultTheme()
	inner.Font.Size = 40
	field := &TextField{Text: "abcdef", Width: 400}
	root := &Root{Theme: &outer, Child: &Panel{Theme: &inner, Child: field}}
	root.Draw(&core.Drawing{}, core.Bounds{Size: core.Size{Width: 600, Height: 400}})

	th := root.themeFor(field)
	if th.Font.Size != 40 {
		t.Fatalf("themeFor font size %v, want the panel's 40", th.Font.Size)
	}
	padL, _, padT, _ := resolveTextFieldPadding(field.Padding, &th)
	b := field.Bounds()
	// Each rune is 20 points wide at the panel's size, so 45 points in lands after the second rune; the inherited 16-point font would put it after the sixth.
	p := core.Point{X: b.Origin.X + core.Points(padL+45), Y: b.Origin.Y + core.Points(padT+5)}
	if !root.OnPointerDown(p) {
		t.Fatalf("pointer down at %v missed the field %v", p, b)
	}
	if start, end := field.Selection(); start != 2 || end != 2 {
		t.Fatalf("caret at %d-%d, want 2: placed with the inherited theme's font instead of the panel's", start, end)
	}
}

func TestRGBAColor(t *testing.T) {
	cases := []struct {
		name  string
		hex   uint32
		alpha float32
		want  core.Color
	}{
		{"negative_alpha_clamps_to_0", 0x112233, -0.5, core.Color(0x11223300)},
		{"zero_alpha", 0x112233, 0, core.Color(0x11223300)},
		{"fractional_0_08", 0xffffff, 0.08, core.Color(0xffffff14)},
		{"fractional_0_5", 0x112233, 0.5, core.Color(0x11223380)},
		{"fractional_0_92", 0x161b26, 0.92, core.Color(0x161b26eb)},
		{"full_alpha", 0x112233, 1, core.Color(0x112233ff)},
		{"above_one_clamps_to_1", 0x112233, 1.5, core.Color(0x112233ff)},
		{"high_hex_bits_shifted_like_core_RGBA", 0x12345678, 0.5, core.Color(0x34567880)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rgbaColor(tc.hex, tc.alpha); got != tc.want {
				t.Fatalf("rgbaColor(0x%x, %g) = 0x%08x, want 0x%08x", tc.hex, tc.alpha, uint32(got), uint32(tc.want))
			}
		})
	}
}

func TestPartBoxResolution(t *testing.T) {
	boxes := map[string]*StyleBox{
		"thumb":      {Fill: core.RGB(0x101010)},
		"thumbHover": {Fill: core.RGB(0x202020)},
		"thumbOff":   {Fill: core.RGB(0x303030)},
		"bigThumb":   {Fill: core.RGB(0x404040)},
		"track":      {Fill: core.RGB(0x505050)},
	}
	th := DefaultTheme()
	th.Styles = map[string]WidgetStyle{
		StyleTypeSlider: {Parts: map[string]PartStyle{
			StylePartThumb: {Normal: boxes["thumb"], Hover: boxes["thumbHover"], Disabled: boxes["thumbOff"]},
			StylePartTrack: {Normal: boxes["track"]},
		}},
		"big_slider": {Base: StyleTypeSlider, Parts: map[string]PartStyle{StylePartThumb: {Normal: boxes["bigThumb"]}}},
	}
	for _, tc := range []struct {
		name, vari, part string
		state            WidgetState
		want             *StyleBox
	}{
		{name: "Normal", part: StylePartThumb, want: boxes["thumb"]},
		{name: "Hover", part: StylePartThumb, state: WidgetState{Hovered: true}, want: boxes["thumbHover"]},
		{name: "PressedFallsBackToHover", part: StylePartThumb, state: WidgetState{Pressed: true}, want: boxes["thumbHover"]},
		{name: "Disabled", part: StylePartThumb, state: WidgetState{Disabled: true, Hovered: true}, want: boxes["thumbOff"]},
		{name: "VariationOverBase", vari: "big_slider", part: StylePartThumb, want: boxes["bigThumb"]},
		{name: "BaseStateBeforeVariationFallback", vari: "big_slider", part: StylePartThumb, state: WidgetState{Hovered: true}, want: boxes["thumbHover"]},
		{name: "VariationInheritsPart", vari: "big_slider", part: StylePartTrack, state: WidgetState{Pressed: true}, want: boxes["track"]},
		{name: "UnsetPart", part: StylePartFill},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := th.partBox(StyleTypeSlider, tc.vari, tc.part, tc.state); got != tc.want {
				t.Fatalf("partBox = %p, want %p", got, tc.want)
			}
		})
	}
	var nilTheme *Theme
	if got := nilTheme.partBox(StyleTypeScrollbar, "", StylePartThumb, WidgetState{}); got != nil {
		t.Fatalf("nil theme partBox = %p, want nil", got)
	}
}
