package gameui_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/core"
)

var styleBoxBackdrop = color.RGBA{R: 240, G: 240, B: 240, A: 255}

func renderStyleBox(t *testing.T, box gameui.StyleBox, w, h int, at core.Bounds) *image.RGBA {
	t.Helper()
	d := &core.Drawing{}
	box.Draw(d, at)
	return gametest.RenderOps(w, h, d, gametest.RenderOptions{Background: styleBoxBackdrop})
}

func assertPixel(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, what string) {
	t.Helper()
	if got := img.RGBAAt(x, y); got != want {
		t.Errorf("%s at (%d, %d) = %v, want %v", what, x, y, got, want)
	}
}

func TestStyleBoxFlatGolden(t *testing.T) {
	box := gameui.StyleBox{
		Kind:        gameui.StyleBoxFlat,
		Fill:        core.RGB(0x2b3a2e),
		BorderColor: core.RGB(0x86a874),
		BorderWidth: core.Edges{Top: 2, Right: 2, Bottom: 6, Left: 2},
		Radius:      gameui.CornerRadii{TopLeft: 10, TopRight: 10, BottomRight: 10},
		Shadow:      gameui.BoxShadow{Color: core.RGB(0x202020), Size: 2, Offset: core.Point{X: 3, Y: 4}},
		Expand:      core.Edges{Left: 4, Right: 4},
	}
	img := renderStyleBox(t, box, 96, 64, core.Bounds{Origin: core.Point{X: 16, Y: 12}, Size: core.Size{Width: 56, Height: 36}})
	assertPixel(t, img, 44, 30, color.RGBA{R: 0x2b, G: 0x3a, B: 0x2e, A: 255}, "fill")
	assertPixel(t, img, 44, 12, color.RGBA{R: 0x86, G: 0xa8, B: 0x74, A: 255}, "top border")
	assertPixel(t, img, 44, 45, color.RGBA{R: 0x86, G: 0xa8, B: 0x74, A: 255}, "wide bottom border")
	assertPixel(t, img, 13, 30, color.RGBA{R: 0x86, G: 0xa8, B: 0x74, A: 255}, "expanded left border")
	assertPixel(t, img, 13, 47, color.RGBA{R: 0x86, G: 0xa8, B: 0x74, A: 255}, "square bottom-left corner")
	assertPixel(t, img, 78, 30, color.RGBA{R: 0x20, G: 0x20, B: 0x20, A: 255}, "shadow right of the box")
	assertPixel(t, img, 44, 52, color.RGBA{R: 0x20, G: 0x20, B: 0x20, A: 255}, "shadow below the box")
	assertPixel(t, img, 44, 58, styleBoxBackdrop, "backdrop past the shadow")
	gametest.AssertGolden(t, "stylebox_flat", img)
}

func TestStyleBoxImageGolden(t *testing.T) {
	// A 9x9 frame: red corners, green edges, blue center, each 3x3.
	src := image.NewRGBA(image.Rect(0, 0, 9, 9))
	for y := range 9 {
		for x := range 9 {
			edgeX, edgeY := x < 3 || x >= 6, y < 3 || y >= 6
			c := color.RGBA{B: 255, A: 255}
			switch {
			case edgeX && edgeY:
				c = color.RGBA{R: 255, A: 255}
			case edgeX || edgeY:
				c = color.RGBA{G: 255, A: 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	box := gameui.StyleBox{
		Kind:   gameui.StyleBoxImage,
		Image:  gameui.NineSlice{Image: core.ImageSource{Pixels: src}, Src: core.Bounds{Size: core.Size{Width: 9, Height: 9}}, Left: 3, Top: 3, Right: 3, Bottom: 3},
		Expand: core.Edges{Top: 2, Bottom: 2},
	}
	img := renderStyleBox(t, box, 64, 40, core.Bounds{Origin: core.Point{X: 8, Y: 8}, Size: core.Size{Width: 48, Height: 24}})
	assertPixel(t, img, 9, 7, color.RGBA{R: 255, A: 255}, "top-left corner in the expanded area")
	assertPixel(t, img, 30, 7, color.RGBA{G: 255, A: 255}, "stretched top edge")
	assertPixel(t, img, 30, 20, color.RGBA{B: 255, A: 255}, "stretched center")
	assertPixel(t, img, 54, 32, color.RGBA{R: 255, A: 255}, "bottom-right corner in the expanded area")
	assertPixel(t, img, 30, 3, styleBoxBackdrop, "backdrop above the frame")
	gametest.AssertGolden(t, "stylebox_image", img)
}

func TestStyleBoxLineGolden(t *testing.T) {
	line := color.RGBA{R: 0x5d, G: 0x7a, B: 0x52, A: 255}
	horizontal := gameui.StyleBox{Kind: gameui.StyleBoxLine, Color: core.RGB(0x5d7a52), Thickness: 4, Expand: core.Edges{Left: 4, Right: 4}}
	img := renderStyleBox(t, horizontal, 64, 24, core.Bounds{Origin: core.Point{X: 8, Y: 4}, Size: core.Size{Width: 48, Height: 16}})
	assertPixel(t, img, 5, 11, line, "line in the expanded start")
	assertPixel(t, img, 32, 10, line, "line through the middle")
	assertPixel(t, img, 32, 6, styleBoxBackdrop, "above the line")
	gametest.AssertGolden(t, "stylebox_line", img)

	vertical := horizontal
	vertical.Vertical = true
	vertical.Expand = core.Edges{}
	img = renderStyleBox(t, vertical, 24, 64, core.Bounds{Origin: core.Point{X: 4, Y: 8}, Size: core.Size{Width: 16, Height: 48}})
	assertPixel(t, img, 11, 32, line, "vertical line through the middle")
	assertPixel(t, img, 5, 32, styleBoxBackdrop, "left of the vertical line")
	assertPixel(t, img, 11, 4, styleBoxBackdrop, "above the vertical line")
	gametest.AssertGolden(t, "stylebox_line_vertical", img)
}

func renderRoot(root *gameui.Root, w, h int) *image.RGBA {
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: core.Points(w), Height: core.Points(h)}})
	return gametest.RenderOps(w, h, d, gametest.RenderOptions{Background: styleBoxBackdrop})
}

func TestThemeStylesToggleSliderProgressBarTextField(t *testing.T) {
	normalBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x223344)}
	hoverBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x334455)}
	altBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x552233)}
	focusBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, BorderColor: core.RGB(0x11cc44), BorderWidth: core.All(3)}

	th := gameui.DefaultTheme()
	th.Styles = map[string]gameui.WidgetStyle{
		gameui.StyleTypeToggle: {
			Normal: gameui.StateStyle{Box: normalBox, TextColor: core.RGB(0xeeffee)},
			Hover:  gameui.StateStyle{Box: hoverBox},
			Focus:  gameui.StateStyle{Box: focusBox},
			Font:   core.Font{Size: 22},
		},
		"alt_toggle": {
			Base:   gameui.StyleTypeToggle,
			Normal: gameui.StateStyle{Box: altBox},
		},
		gameui.StyleTypeSlider: {
			Normal: gameui.StateStyle{Box: normalBox, TextColor: core.RGB(0xeeffee)},
			Hover:  gameui.StateStyle{Box: hoverBox},
			Focus:  gameui.StateStyle{Box: focusBox},
			Font:   core.Font{Size: 22},
		},
		gameui.StyleTypeProgressBar: {
			Normal: gameui.StateStyle{Box: normalBox, TextColor: core.RGB(0xffffff)},
			Font:   core.Font{Size: 20},
		},
		gameui.StyleTypeTextField: {
			Normal: gameui.StateStyle{Box: normalBox, TextColor: core.RGB(0xeeffee)},
			Hover:  gameui.StateStyle{Box: hoverBox},
			Focus:  gameui.StateStyle{Box: focusBox},
			Font:   core.Font{Size: 24},
		},
	}

	// Toggle: normal, variation, hover fallback from base, focus box, and style font in measure.
	tog := &gameui.Toggle{Label: "Music", Variation: "alt_toggle", Width: 120, Height: 36}
	root := gameui.NewRoot(tog)
	root.Theme = &th
	img := renderRoot(root, 120, 36)
	assertPixel(t, img, 110, 18, color.RGBA{R: 0x55, G: 0x22, B: 0x33, A: 255}, "toggle variation normal box")

	root.OnPointerMove(core.Point{X: 60, Y: 18})
	img = renderRoot(root, 120, 36)
	assertPixel(t, img, 110, 18, color.RGBA{R: 0x33, G: 0x44, B: 0x55, A: 255}, "toggle variation inherits base hover box")

	root.SetFocus(tog)
	img = renderRoot(root, 120, 36)
	assertPixel(t, img, 60, 1, color.RGBA{R: 0x11, G: 0xcc, B: 0x44, A: 255}, "toggle focus box")

	// Inline Background wins over style box.
	tog.Background = core.RGB(0x771122)
	root.OnPointerMove(core.Point{X: 200, Y: 200})
	root.ClearFocus()
	img = renderRoot(root, 120, 36)
	assertPixel(t, img, 110, 18, color.RGBA{R: 0x77, G: 0x11, B: 0x22, A: 255}, "toggle inline background overrides style box")

	// Slider: normal, hover, focus box.
	sl := &gameui.Slider{Label: "Vol", Value: 0.5, Width: 160, Height: 36}
	slRoot := gameui.NewRoot(sl)
	slRoot.Theme = &th
	img = renderRoot(slRoot, 160, 36)
	assertPixel(t, img, 155, 2, color.RGBA{R: 0x22, G: 0x33, B: 0x44, A: 255}, "slider normal box")
	slRoot.OnPointerMove(core.Point{X: 80, Y: 18})
	img = renderRoot(slRoot, 160, 36)
	assertPixel(t, img, 155, 2, color.RGBA{R: 0x33, G: 0x44, B: 0x55, A: 255}, "slider hover box")
	slRoot.SetFocus(sl)
	img = renderRoot(slRoot, 160, 36)
	assertPixel(t, img, 80, 1, color.RGBA{R: 0x11, G: 0xcc, B: 0x44, A: 255}, "slider focus box")

	// ProgressBar: style box replaces track when TrackColor == 0.
	pb := &gameui.ProgressBar{Value: 0.2, Width: 100, Height: 24}
	pbRoot := gameui.NewRoot(pb)
	pbRoot.Theme = &th
	img = renderRoot(pbRoot, 100, 24)
	assertPixel(t, img, 80, 12, color.RGBA{R: 0x22, G: 0x33, B: 0x44, A: 255}, "progress bar style box")

	// TextField and TextArea: normal, hover, focus box, and caret placement with styled font.
	tf := &gameui.TextField{Text: "Hello", Width: 140, Height: 40}
	tfRoot := gameui.NewRoot(tf)
	tfRoot.Theme = &th
	img = renderRoot(tfRoot, 140, 40)
	assertPixel(t, img, 130, 20, color.RGBA{R: 0x22, G: 0x33, B: 0x44, A: 255}, "text field normal box")
	tfRoot.OnPointerMove(core.Point{X: 70, Y: 20})
	img = renderRoot(tfRoot, 140, 40)
	assertPixel(t, img, 130, 20, color.RGBA{R: 0x33, G: 0x44, B: 0x55, A: 255}, "text field hover box")
	tfRoot.SetFocus(tf)
	img = renderRoot(tfRoot, 140, 40)
	assertPixel(t, img, 70, 1, color.RGBA{R: 0x11, G: 0xcc, B: 0x44, A: 255}, "text field focus box")

	ta := &gameui.TextArea{Text: "Note", Width: 140, Height: 60}
	taRoot := gameui.NewRoot(ta)
	taRoot.Theme = &th
	img = renderRoot(taRoot, 140, 60)
	assertPixel(t, img, 130, 50, color.RGBA{R: 0x22, G: 0x33, B: 0x44, A: 255}, "text area normal box")
}

func TestThemeStylesListAndScrollList(t *testing.T) {
	rowNormal := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x203040)}
	rowPressed := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x405020)}
	panelBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x101418)}
	focusBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, BorderColor: core.RGB(0xffaa00), BorderWidth: core.All(3)}

	th := gameui.DefaultTheme()
	th.Styles = map[string]gameui.WidgetStyle{
		gameui.StyleTypePanel: {Normal: gameui.StateStyle{Box: panelBox}},
		gameui.StyleTypeList: {
			Normal:  gameui.StateStyle{Box: rowNormal, TextColor: core.RGB(0xffffff)},
			Pressed: gameui.StateStyle{Box: rowPressed},
			Focus:   gameui.StateStyle{Box: focusBox},
		},
	}

	lst := &gameui.List{Items: []string{"Alpha", "Beta"}, Selected: 1, Width: 140, Height: 90}
	root := gameui.NewRoot(lst)
	root.Theme = &th
	img := renderRoot(root, 140, 90)
	r0 := lst.ItemBounds(0)
	r1 := lst.ItemBounds(1)
	assertPixel(t, img, int(r0.Origin.X+r0.Size.Width)-4, int(r0.Origin.Y+r0.Size.Height/2), color.RGBA{R: 0x20, G: 0x30, B: 0x40, A: 255}, "unselected list row normal box")
	assertPixel(t, img, int(r1.Origin.X+r1.Size.Width)-4, int(r1.Origin.Y+r1.Size.Height/2), color.RGBA{R: 0x40, G: 0x50, B: 0x20, A: 255}, "selected list row pressed box")
	root.SetFocus(lst)
	img = renderRoot(root, 140, 90)
	assertPixel(t, img, 70, 1, color.RGBA{R: 0xff, G: 0xaa, B: 0x00, A: 255}, "list focus box")

	sl := &gameui.ScrollList{ItemCount: 0, Width: 120, Height: 80}
	slRoot := gameui.NewRoot(sl)
	slRoot.Theme = &th
	img = renderRoot(slRoot, 120, 80)
	assertPixel(t, img, 60, 40, color.RGBA{R: 0x20, G: 0x30, B: 0x40, A: 255}, "scroll list style box")
	slRoot.SetFocus(sl)
	img = renderRoot(slRoot, 120, 80)
	assertPixel(t, img, 60, 1, color.RGBA{R: 0xff, G: 0xaa, B: 0x00, A: 255}, "scroll list focus box")
}

func TestThemeStylesContainersAndDropdown(t *testing.T) {
	panelBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x182838)}
	cardBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x382818)}
	btnBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x283828)}
	lblBox := &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: core.RGB(0x281838)}

	th := gameui.DefaultTheme()
	th.Styles = map[string]gameui.WidgetStyle{
		gameui.StyleTypePanel:  {Normal: gameui.StateStyle{Box: panelBox}},
		"card":                 {Base: gameui.StyleTypePanel, Normal: gameui.StateStyle{Box: cardBox}},
		gameui.StyleTypeButton: {Normal: gameui.StateStyle{Box: btnBox, TextColor: core.RGB(0xffffff)}},
		gameui.StyleTypeLabel:  {Normal: gameui.StateStyle{Box: lblBox, TextColor: core.RGB(0xffffff)}},
	}

	// Plain VBox with no Variation remains transparent even when StyleTypePanel is defined.
	plain := &gameui.VBox{Width: 60, Height: 40}
	root := gameui.NewRoot(plain)
	root.Theme = &th
	img := renderRoot(root, 60, 40)
	assertPixel(t, img, 30, 20, styleBoxBackdrop, "plain vbox remains transparent")

	// Containers with Variation draw the panel variation's box.
	for name, w := range map[string]gameui.Widget{
		"vbox":         &gameui.VBox{Variation: "card", Width: 60, Height: 40},
		"hbox":         &gameui.HBox{Variation: "card", Width: 60, Height: 40},
		"grid":         &gameui.Grid{Variation: "card", Columns: 1, Width: 60, Height: 40},
		"flow":         &gameui.Flow{Variation: "card", Width: 60, Height: 40},
		"aspect_box":   &gameui.AspectBox{Variation: "card", Ratio: 1.5, Width: 60, Height: 40},
		"scroll":       &gameui.Scroll{Variation: "card", Width: 60, Height: 40},
		"screenCanvas": &gameui.ScreenCanvas{Variation: "card", Width: 60, Height: 40},
	} {
		r := gameui.NewRoot(w)
		r.Theme = &th
		got := renderRoot(r, 60, 40)
		assertPixel(t, got, 30, 20, color.RGBA{R: 0x38, G: 0x28, B: 0x18, A: 255}, name+" card variation")
	}

	// Tabs content area uses StyleTypePanel / Variation.
	tabs := &gameui.Tabs{Variation: "card", Width: 100, Height: 80, Tabs: []gameui.Tab{{Text: "One"}}}
	tabs.Refresh()
	tRoot := gameui.NewRoot(tabs)
	tRoot.Theme = &th
	img = renderRoot(tRoot, 100, 80)
	assertPixel(t, img, 50, 65, color.RGBA{R: 0x38, G: 0x28, B: 0x18, A: 255}, "tabs content panel variation")

	// Dropdown, MenuButton, and RichLabel draw through StyleTypeButton / StyleTypeLabel.
	dd := &gameui.Dropdown{Items: []gameui.MenuItem{{ID: "a", Text: "A"}}, Selected: 0, Width: 100, Height: 32}
	dRoot := gameui.NewRoot(dd)
	dRoot.Theme = &th
	img = renderRoot(dRoot, 100, 32)
	assertPixel(t, img, 50, 4, color.RGBA{R: 0x28, G: 0x38, B: 0x28, A: 255}, "dropdown button style box")

	mb := &gameui.MenuButton{Text: "Menu", Width: 100, Height: 32}
	mRoot := gameui.NewRoot(mb)
	mRoot.Theme = &th
	img = renderRoot(mRoot, 100, 32)
	assertPixel(t, img, 50, 4, color.RGBA{R: 0x28, G: 0x38, B: 0x28, A: 255}, "menu button style box")

	rl := &gameui.RichLabel{Markup: "Hi", Width: 80, Height: 24}
	rl.Parse()
	rRoot := gameui.NewRoot(rl)
	rRoot.Theme = &th
	img = renderRoot(rRoot, 80, 24)
	assertPixel(t, img, 70, 12, color.RGBA{R: 0x28, G: 0x18, B: 0x38, A: 255}, "rich label style box")
}

func TestThemeWithReload(t *testing.T) {
	var rev uint64
	var loads int
	boxColor := core.RGB(0x224466)
	makeTheme := func() gameui.Theme {
		th := gameui.DefaultTheme()
		th.Styles = map[string]gameui.WidgetStyle{
			gameui.StyleTypeButton: {Normal: gameui.StateStyle{Box: &gameui.StyleBox{Kind: gameui.StyleBoxFlat, Fill: boxColor}}},
		}
		return th
	}
	live := makeTheme().WithReload(func() uint64 { return rev }, func() (gameui.Theme, bool) {
		loads++
		return makeTheme(), true
	})

	btn := &gameui.Button{Text: "Go", Width: 80, Height: 30}
	root := gameui.NewRoot(btn)
	root.Theme = &live

	img := renderRoot(root, 80, 30)
	assertPixel(t, img, 4, 15, color.RGBA{R: 0x22, G: 0x44, B: 0x66, A: 255}, "initial live theme")
	if loads != 0 {
		t.Fatalf("loads = %d before revision change, want 0", loads)
	}

	boxColor = core.RGB(0x883322)
	rev++
	img = renderRoot(root, 80, 30)
	assertPixel(t, img, 4, 15, color.RGBA{R: 0x88, G: 0x33, B: 0x22, A: 255}, "reloaded live theme")
	if loads != 1 {
		t.Fatalf("loads = %d after 1 revision change, want 1", loads)
	}

	// Subsequent draws at the same revision do not reload again.
	img = renderRoot(root, 80, 30)
	assertPixel(t, img, 4, 15, color.RGBA{R: 0x88, G: 0x33, B: 0x22, A: 255}, "cached reloaded theme")
	if loads != 1 {
		t.Fatalf("loads = %d after steady draw, want 1", loads)
	}

	// A failed later reload keeps the last good theme and does not retry until the revision advances again.
	var failReload bool
	liveKeep := makeTheme().WithReload(func() uint64 { return rev }, func() (gameui.Theme, bool) {
		loads++
		if failReload {
			return gameui.Theme{}, false
		}
		return makeTheme(), true
	})
	root.Theme = &liveKeep
	boxColor = core.RGB(0x11aa44)
	rev++
	img = renderRoot(root, 80, 30)
	assertPixel(t, img, 4, 15, color.RGBA{R: 0x11, G: 0xaa, B: 0x44, A: 255}, "first reload on liveKeep")
	failReload = true
	boxColor = core.RGB(0xff00ff)
	rev++
	img = renderRoot(root, 80, 30)
	assertPixel(t, img, 4, 15, color.RGBA{R: 0x11, G: 0xaa, B: 0x44, A: 255}, "failed reload preserves last good theme")
	loadsAfterFail := loads
	_ = renderRoot(root, 80, 30)
	if loads != loadsAfterFail {
		t.Fatalf("loads = %d after steady draw post-failure, want %d", loads, loadsAfterFail)
	}
}

func TestThemeWithReloadPreservesTextScaleAndStyleOffsetInTextFieldCaret(t *testing.T) {
	var rev uint64
	makeTheme := func(offsetX core.Points) gameui.Theme {
		th := gameui.DefaultTheme()
		th.Padding = 10
		th.TextMeasurer = func(s string, f core.Font) (float32, float32) {
			return float32(len([]rune(s))) * float32(f.Size), float32(f.Size)
		}
		th.Styles = map[string]gameui.WidgetStyle{
			gameui.StyleTypeTextField: {
				Normal: gameui.StateStyle{Offset: core.Point{X: offsetX}},
				Font:   core.Font{Size: 10},
			},
		}
		return th
	}
	offsetX := core.Points(0)
	live := makeTheme(offsetX).WithReload(func() uint64 { return rev }, func() (gameui.Theme, bool) {
		return makeTheme(offsetX), true
	})

	tf := &gameui.TextField{Text: "abcdef", Width: 240, Height: 40}
	root := gameui.NewRoot(tf)
	root.Theme = &live
	root.SetTextScale(2) // effective rune advance = 20pt

	offsetX = 20
	rev++
	_ = renderRoot(root, 240, 40)

	// padL = max(10*0.75, 8) = 8; style.offset.X = 20; at TextScale=2 each rune is 20pt wide.
	// Clicking at x = 8 + 20 + 20 = 48 lands at the boundary after 1 rune (without TextScale or offset it would land at rune 2 or 4).
	root.OnPointerDown(core.Point{X: 48, Y: 20})
	if start, end := tf.Selection(); start != 1 || end != 1 {
		t.Fatalf("selection after click with reloaded theme, TextScale=2 and offsetX=20 = (%d, %d), want (1, 1)", start, end)
	}
}
