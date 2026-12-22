package gamewidget_test

import (
	"image/color"
	"slices"
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
)

func flatPart(rgb uint32) *gamewidget.StyleBox {
	return &gamewidget.StyleBox{Kind: gamewidget.StyleBoxFlat, Fill: core.RGB(rgb)}
}

func opaque(rgb uint32) color.RGBA {
	return color.RGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}
}

func TestStyleParts(t *testing.T) {
	for typ, want := range map[string][]string{
		gamewidget.StyleTypeSlider:      {gamewidget.StylePartTrack, gamewidget.StylePartFill, gamewidget.StylePartThumb},
		gamewidget.StyleTypeToggle:      {gamewidget.StylePartTrack, gamewidget.StylePartKnob, gamewidget.StylePartCheck},
		gamewidget.StyleTypeProgressBar: {gamewidget.StylePartFill},
		gamewidget.StyleTypeScrollbar:   {gamewidget.StylePartTrack, gamewidget.StylePartThumb},
		gamewidget.StyleTypeButton:      nil,
	} {
		if got := gamewidget.StyleParts(typ); !slices.Equal(got, want) {
			t.Errorf("StyleParts(%q) = %v, want %v", typ, got, want)
		}
	}
	if !slices.Contains(gamewidget.StyleTypes(), gamewidget.StyleTypeScrollbar) {
		t.Errorf("StyleTypes() = %v, want it to include %q", gamewidget.StyleTypes(), gamewidget.StyleTypeScrollbar)
	}
}

func TestThemeStylePartsSlider(t *testing.T) {
	const (
		frame      = 0x101820
		track      = 0x803030
		fill       = 0x308030
		thumb      = 0x303080
		thumbHover = 0x5050c0
		thumbOff   = 0x606060
	)
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeSlider: {
			Normal: gamewidget.StateStyle{Box: flatPart(frame)},
			Parts: map[string]gamewidget.PartStyle{
				gamewidget.StylePartTrack: {Normal: flatPart(track)},
				gamewidget.StylePartFill:  {Normal: flatPart(fill)},
				gamewidget.StylePartThumb: {Normal: flatPart(thumb), Hover: flatPart(thumbHover), Disabled: flatPart(thumbOff)},
			},
		},
	}
	sl := &gamewidget.Slider{Min: 0, Max: 1, Value: 0.25, Width: 200, Height: 40}
	root := gamewidget.NewRoot(sl)
	root.Theme = &th

	img := renderRoot(root, 200, 40)
	tr := sl.TrackBounds()
	tx, tw := float32(tr.Origin.X), float32(tr.Size.Width)
	knobAt := func(v float32) int { return int(tx + tw*v) }
	assertPixel(t, img, 2, 2, opaque(frame), "slider frame box")
	assertPixel(t, img, int(tx+tw*0.9), 20, opaque(track), "track box past the value")
	assertPixel(t, img, int(tx+tw*0.05), 20, opaque(fill), "fill box before the value")
	assertPixel(t, img, knobAt(0.25), 20, opaque(thumb), "thumb box at the value")
	assertPixel(t, img, knobAt(0.25), 10, opaque(thumb), "thumb box above the track")

	sl.Value = 0.75
	img = renderRoot(root, 200, 40)
	assertPixel(t, img, knobAt(0.75), 10, opaque(thumb), "thumb box follows the value")
	assertPixel(t, img, knobAt(0.25), 10, opaque(frame), "frame where the thumb was")
	assertPixel(t, img, knobAt(0.5), 20, opaque(fill), "fill box grows with the value")

	root.OnPointerMove(core.Point{X: 100, Y: 20})
	img = renderRoot(root, 200, 40)
	assertPixel(t, img, knobAt(0.75), 10, opaque(thumbHover), "hovered thumb box")
	assertPixel(t, img, int(tx+tw*0.9), 20, opaque(track), "hovered track falls back to normal")

	root.OnPointerMove(core.Point{X: 400, Y: 400})
	sl.Disabled = true
	img = renderRoot(root, 200, 40)
	assertPixel(t, img, knobAt(0.75), 10, opaque(thumbOff), "disabled thumb box")
}

func TestThemeStylePartsToggle(t *testing.T) {
	const (
		track     = 0x804020
		check     = 0x20a040
		knob      = 0xe0e0e0
		knobHover = 0xffd040
		altCheck  = 0xa020a0
	)
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeToggle: {
			Parts: map[string]gamewidget.PartStyle{
				gamewidget.StylePartTrack: {Normal: flatPart(track)},
				gamewidget.StylePartCheck: {Normal: flatPart(check)},
				gamewidget.StylePartKnob:  {Normal: flatPart(knob), Hover: flatPart(knobHover)},
			},
		},
		"alt_toggle": {
			Base:  gamewidget.StyleTypeToggle,
			Parts: map[string]gamewidget.PartStyle{gamewidget.StylePartCheck: {Normal: flatPart(altCheck)}},
		},
	}

	// Default theme: padding 12 and font size 16 put an 18.4-point indicator 6 points from the left edge, centered on y 20.
	box := &gamewidget.Toggle{Width: 160, Height: 40}
	root := gamewidget.NewRoot(box)
	root.Theme = &th
	img := renderRoot(root, 160, 40)
	assertPixel(t, img, 15, 20, opaque(track), "unchecked checkbox track box")
	box.Checked = true
	img = renderRoot(root, 160, 40)
	assertPixel(t, img, 15, 20, opaque(check), "checked checkbox check box")
	box.Variation = "alt_toggle"
	img = renderRoot(root, 160, 40)
	assertPixel(t, img, 15, 20, opaque(altCheck), "variation overrides the check part")

	// The switch's track spans x 6 to 39.1 with a 6.7-point knob centered at x 15.2 unchecked and 29.9 checked.
	sw := &gamewidget.Toggle{Style: gamewidget.ToggleSwitch, Width: 160, Height: 40}
	swRoot := gamewidget.NewRoot(sw)
	swRoot.Theme = &th
	img = renderRoot(swRoot, 160, 40)
	assertPixel(t, img, 15, 20, opaque(knob), "unchecked switch knob box")
	assertPixel(t, img, 35, 20, opaque(track), "unchecked switch track box")
	sw.Checked = true
	img = renderRoot(swRoot, 160, 40)
	assertPixel(t, img, 30, 20, opaque(knob), "checked switch knob box at the end")
	assertPixel(t, img, 9, 20, opaque(check), "checked switch check box over the track")
	swRoot.OnPointerMove(core.Point{X: 80, Y: 20})
	img = renderRoot(swRoot, 160, 40)
	assertPixel(t, img, 30, 20, opaque(knobHover), "hovered switch knob box")
}

func TestThemeStylePartsProgressBar(t *testing.T) {
	const fill = 0x40a0d0
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeProgressBar: {Parts: map[string]gamewidget.PartStyle{gamewidget.StylePartFill: {Normal: flatPart(fill)}}},
	}
	pb := &gamewidget.ProgressBar{Value: 0.5, Width: 100, Height: 24}
	root := gamewidget.NewRoot(pb)
	root.Theme = &th
	img := renderRoot(root, 100, 24)
	assertPixel(t, img, 10, 12, opaque(fill), "progress fill box")
	if got := img.RGBAAt(80, 12); got == opaque(fill) {
		t.Errorf("fill box drawn past the value at (80, 12)")
	}

	pb.FillColor = core.RGB(0xc04040)
	img = renderRoot(root, 100, 24)
	assertPixel(t, img, 10, 12, opaque(0xc04040), "widget FillColor wins over the fill part")
}

func TestThemeStylePartsScrollbar(t *testing.T) {
	const (
		track      = 0x302030
		thumb      = 0xc0a030
		thumbDrag  = 0xf0d060
		altThumb   = 0x30c0a0
		viewWidth  = 100
		viewHeight = 80
	)
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeScrollbar: {
			Parts: map[string]gamewidget.PartStyle{
				gamewidget.StylePartTrack: {Normal: flatPart(track)},
				gamewidget.StylePartThumb: {Normal: flatPart(thumb), Pressed: flatPart(thumbDrag)},
			},
		},
		"alt_scrollbar": {
			Base:  gamewidget.StyleTypeScrollbar,
			Parts: map[string]gamewidget.PartStyle{gamewidget.StylePartThumb: {Normal: flatPart(altThumb)}},
		},
	}
	sc := &gamewidget.Scroll{
		Vertical:         true,
		ScrollbarVisible: gamewidget.ScrollbarAlways,
		Width:            viewWidth,
		Height:           viewHeight,
		Child:            &gamewidget.VBox{Height: 400},
	}
	root := gamewidget.NewRoot(sc)
	root.Theme = &th

	// The vertical track runs at x 92 to 98 from y 2 to 78; 80 of 400 points visible gives the 18-point minimum thumb.
	img := renderRoot(root, viewWidth, viewHeight)
	assertPixel(t, img, 95, 10, opaque(thumb), "thumb box at the top")
	assertPixel(t, img, 95, 60, opaque(track), "track box below the thumb")

	sc.SetScrollOffset(0, sc.MaxScrollY())
	img = renderRoot(root, viewWidth, viewHeight)
	assertPixel(t, img, 95, 70, opaque(thumb), "thumb box follows the offset")
	assertPixel(t, img, 95, 10, opaque(track), "track box where the thumb was")

	root.OnPointerDown(core.Point{X: 40, Y: 40})
	img = renderRoot(root, viewWidth, viewHeight)
	assertPixel(t, img, 95, 70, opaque(thumbDrag), "pressed thumb box while the content is dragged")
	assertPixel(t, img, 95, 10, opaque(track), "pressed track falls back to normal")
	root.OnPointerUp(core.Point{X: 40, Y: 40})
	img = renderRoot(root, viewWidth, viewHeight)
	assertPixel(t, img, 95, 70, opaque(thumb), "thumb box after the drag ends")

	sc.ScrollbarVariation = "alt_scrollbar"
	img = renderRoot(root, viewWidth, viewHeight)
	assertPixel(t, img, 95, 70, opaque(altThumb), "scrollbar variation thumb")
	assertPixel(t, img, 95, 10, opaque(track), "scrollbar variation inherits the track")
}

func TestThemeStylePartsTreeScrollbar(t *testing.T) {
	const (
		track    = 0x283040
		thumb    = 0xd07030
		altThumb = 0x70d030
	)
	th := gamewidget.DefaultTheme()
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeScrollbar: {Parts: map[string]gamewidget.PartStyle{
			gamewidget.StylePartTrack: {Normal: flatPart(track)},
			gamewidget.StylePartThumb: {Normal: flatPart(thumb)},
		}},
		"alt_scrollbar": {Base: gamewidget.StyleTypeScrollbar, Parts: map[string]gamewidget.PartStyle{gamewidget.StylePartThumb: {Normal: flatPart(altThumb)}}},
	}
	items := make([]*gamewidget.TreeItem, 40)
	for i := range items {
		items[i] = &gamewidget.TreeItem{ID: "row" + strconv.Itoa(i), Text: "row"}
	}
	tree := gamewidget.NewTree(items...)
	tree.Width, tree.Height, tree.RowHeight, tree.Padding = 120, 100, 20, core.All(4)
	root := gamewidget.NewRoot(tree)
	root.Theme = &th

	// The viewport spans x 4 to 116 and y 4 to 96, so the bar runs at x 108 to 114 with an 18-point minimum thumb at the top.
	img := renderRoot(root, 120, 100)
	assertPixel(t, img, 111, 10, opaque(thumb), "tree scrollbar thumb box")
	assertPixel(t, img, 111, 80, opaque(track), "tree scrollbar track box")

	tree.ScrollbarVariation = "alt_scrollbar"
	img = renderRoot(root, 120, 100)
	assertPixel(t, img, 111, 10, opaque(altThumb), "tree scrollbar variation thumb")
}

func TestThemeStylePartsDrawWithTheTheme(t *testing.T) {
	const fallback = 0x40c080
	th := gamewidget.DefaultTheme()
	th.DisableShaders = true
	th.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeSlider: {Parts: map[string]gamewidget.PartStyle{
			gamewidget.StylePartThumb: {Normal: &gamewidget.StyleBox{Kind: gamewidget.StyleBoxShader, Fill: core.RGB(fallback), Material: gamewidget.Dissolve(core.Uniforms{"Progress": 0.4})}},
		}},
	}
	sl := &gamewidget.Slider{Min: 0, Max: 1, Value: 0.5, Width: 200, Height: 40}
	root := gamewidget.NewRoot(sl)
	root.Theme = &th
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 200, Height: 40}})
	if d.Shaded() {
		t.Fatal("a shader thumb part drew a shader under Theme.DisableShaders")
	}
	img := gametest.RenderOps(200, 40, d, gametest.RenderOptions{Background: styleBoxBackdrop})
	tr := sl.TrackBounds()
	assertPixel(t, img, int(float32(tr.Origin.X)+float32(tr.Size.Width)*0.5), 10, opaque(fallback), "shader thumb part's flat fallback")
}

func TestThemeWithoutPartsDrawsColors(t *testing.T) {
	styled := gamewidget.DefaultTheme()
	styled.Styles = map[string]gamewidget.WidgetStyle{
		gamewidget.StyleTypeSlider: {Parts: map[string]gamewidget.PartStyle{}},
		gamewidget.StyleTypeToggle: {Parts: map[string]gamewidget.PartStyle{gamewidget.StylePartKnob: {}}},
	}
	plain := gamewidget.DefaultTheme()
	for _, mk := range []func() gamewidget.Widget{
		func() gamewidget.Widget {
			return &gamewidget.Slider{Min: 0, Max: 1, Value: 0.4, Width: 160, Height: 36}
		},
		func() gamewidget.Widget {
			return &gamewidget.Toggle{Style: gamewidget.ToggleSwitch, Checked: true, Label: "On", Width: 160, Height: 36}
		},
	} {
		a, b := gamewidget.NewRoot(mk()), gamewidget.NewRoot(mk())
		a.Theme, b.Theme = &plain, &styled
		want, got := renderRoot(a, 160, 36), renderRoot(b, 160, 36)
		if !slices.Equal(want.Pix, got.Pix) {
			t.Errorf("%T with empty parts drew differently from the plain theme", mk())
		}
	}
}
