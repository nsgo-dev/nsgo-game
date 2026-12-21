package gameui_test

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// A Root lays out a widget tree, moves focus between the focusable widgets and activates the focused one, as a pause menu driven by a gamepad does.
func ExampleRoot() {
	volume := &gameui.Slider{Label: "Volume", Min: 0, Max: 10, Value: 5, Step: 1, Height: 40}
	resume := &gameui.Button{Text: "Resume", Height: 40, OnClick: func() { fmt.Println("resume clicked") }}
	menu := &gameui.VBox{
		Spacing: 10,
		Padding: core.All(20),
		Children: []gameui.Widget{
			&gameui.Label{Text: "Paused", Height: 30},
			resume,
			volume,
		},
	}
	root := gameui.NewRoot(menu)
	root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 240}})
	fmt.Println(resume.Bounds().Origin, volume.Bounds().Origin)

	root.FocusNext()
	fmt.Println(root.Focused() == resume)
	root.Activate()
	root.FocusNext()
	root.Adjust(1)
	fmt.Println(volume.Value, volume.Fraction())
	// Output:
	// {20 60} {20 110}
	// true
	// resume clicked
	// 6 0.6
}

// A SpatialNavigator moves focus to the nearest widget in the pressed direction, so a grid of buttons works with a d-pad.
func ExampleSpatialNavigator() {
	buttons := make([]*gameui.Button, 4)
	row := func(a, b int) gameui.Widget {
		return &gameui.HBox{Spacing: 10, Children: []gameui.Widget{buttons[a], buttons[b]}}
	}
	for i := range buttons {
		buttons[i] = &gameui.Button{Text: fmt.Sprint("slot ", i), Width: 100, Height: 40}
	}
	root := gameui.NewRoot(&gameui.VBox{Spacing: 10, Children: []gameui.Widget{row(0, 1), row(2, 3)}})
	root.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})

	nav := gameui.NewSpatialNavigator(root)
	nav.OnConfirm = func(w gameui.Widget) { fmt.Println("confirm", w.(*gameui.Button).Text) }
	nav.SetFocus(buttons[0])
	for _, a := range []gameui.NavAction{gameui.NavRight, gameui.NavDown, gameui.NavLeft, gameui.NavConfirm} {
		nav.HandleAction(a)
		fmt.Println(a, nav.Focused().(*gameui.Button).Text)
	}
	// Output:
	// NavRight slot 1
	// NavDown slot 3
	// NavLeft slot 2
	// confirm slot 2
	// NavConfirm slot 2
}

// A Viewport fits a fixed virtual resolution into the window, adding bars on the sides that do not fit, and maps window points back to virtual ones.
func ExampleViewport() {
	vp := gameui.NewViewport(320, 180, gameui.ScaleFit).WithWindowSize(1280, 1024)
	fmt.Println(vp.Scale(), vp.Rect())
	fmt.Println(len(vp.LetterboxBars()))
	p, inside := vp.WindowToVirtual(core.Point{X: 640, Y: 512})
	fmt.Println(p, inside)
	// Output:
	// 4 {{0 152} {1280 720}}
	// 2
	// {160 90} true
}

// A Toggle flips when activated and reports the change through OnChange.
func ExampleToggle() {
	sound := &gameui.Toggle{Label: "Sound", Checked: true, Height: 40, OnChange: func(on bool) { fmt.Println("sound:", on) }}
	root := gameui.NewRoot(&gameui.VBox{Children: []gameui.Widget{sound}})
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 100}})
	root.SetFocus(sound)
	root.Activate()
	fmt.Println(sound.Checked)
	// Output:
	// sound: false
	// false
}

// A ProgressBar shows how far a value is between Min and Max, such as a loading screen's progress.
func ExampleProgressBar() {
	bar := &gameui.ProgressBar{Min: 0, Max: 200, Value: 50}
	fmt.Println(bar.Fraction())
	// Output:
	// 0.25
}

// A SettingsMenu provides ready-to-use Audio, Video, Controls, Language, and Accessibility tabs driven by mouse, touch, keyboard, or gamepad alone.
func ExampleSettingsMenu() {
	menu := gameui.NewSettingsMenu(gameui.SettingsMenuConfig{})
	menu.Layout(core.Bounds{Size: core.Size{Width: 960, Height: 540}})

	// Switch to Video tab with RB and toggle Fullscreen with D-pad Right.
	menu.OnGamepadButton(gamepad.ButtonRB)
	menu.OnGamepadButton(gamepad.ButtonDPadRight)
	fmt.Println(menu.Tab(), menu.Settings().Display.Fullscreen)
	// Output:
	// video true
}

// Layers stacks modal dialogs and non-modal overlays over a base UI root, blocking input under modals and restoring focus on pop.
func ExampleLayers() {
	playBtn := &gameui.Button{Text: "Play", Height: 36}
	quitBtn := &gameui.Button{Text: "Quit", Height: 36}
	menuRoot := gameui.NewRoot(&gameui.VBox{Spacing: 8, Children: []gameui.Widget{playBtn, quitBtn}})

	cancelBtn := &gameui.Button{Text: "Cancel", Height: 36}
	confirmRoot := gameui.NewRoot(&gameui.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gameui.AlignCenter,
		Child:      &gameui.Panel{Width: 240, Height: 120, Child: cancelBtn},
	})

	layers := gameui.NewLayers(menuRoot)
	layers.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	menuRoot.SetFocus(quitBtn)

	dlg := layers.Push(confirmRoot, gameui.LayerOptions{
		Modal:       true,
		Dim:         core.RGBA(0x000000, 0.5),
		CloseOnBack: true,
		OnClose:     func() { fmt.Println("dialog closed") },
	})
	fmt.Println("depth:", layers.Len(), "menu focused:", menuRoot.Focused() == nil, "dialog focused:", dlg.Root().Focused() == cancelBtn)

	layers.HandleAction(gameui.NavBack)
	fmt.Println("depth:", layers.Len(), "restored:", menuRoot.Focused() == quitBtn)
	// Output:
	// depth: 2 menu focused: true dialog focused: true
	// dialog closed
	// depth: 1 restored: true
}

type exampleDial struct{ value int }

func (d *exampleDial) Measure(gameui.MeasureContext) core.Size {
	return core.Size{Width: 64, Height: 64}
}

func (d *exampleDial) Draw(_ *core.Drawing, _ core.Bounds, _ gameui.WidgetState, _ *gameui.Theme) {
}

func (d *exampleDial) OnPointer(ev gameui.PointerEvent) bool {
	if ev.Kind == gameui.PointerDown {
		fmt.Println("pointer", ev.Kind, ev.Position)
		return true
	}
	return false
}

func (d *exampleDial) OnNav(a gameui.NavAction) bool {
	switch a {
	case gameui.NavRight:
		d.value++
		return true
	case gameui.NavLeft:
		d.value--
		return true
	default:
		return false
	}
}

// Custom adapts a game-owned CustomWidget with optional Focusable, PointerHandler, NavHandler, and HitTester hooks into layout and focus.
func ExampleCustom() {
	dial := &exampleDial{}
	slot := &gameui.Custom{Impl: dial, Width: 64, Height: 64}
	root := gameui.NewRoot(&gameui.VBox{Padding: core.All(10), Align: gameui.AlignStart, Children: []gameui.Widget{slot}})
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}})

	nav := gameui.NewSpatialNavigator(root)
	nav.SetFocus(slot)
	nav.HandleAction(gameui.NavRight)
	root.OnPointerDown(core.Point{X: 25, Y: 30})
	fmt.Println("value:", dial.value, "focused:", nav.Focused() == slot)
	// Output:
	// pointer down {15 20}
	// value: 1 focused: true
}

// CustomContainer arranges children with a custom Layout hook while keeping Root focus navigation intact.
func ExampleCustomContainer() {
	b0 := &gameui.Button{Text: "East", Width: 40, Height: 24}
	b1 := &gameui.Button{Text: "West", Width: 40, Height: 24}
	radial := &gameui.CustomContainer{
		Width:    200,
		Height:   100,
		Children: []gameui.Widget{b0, b1},
		Layout: func(b core.Bounds, children []gameui.Widget) {
			gameui.SetWidgetBounds(children[0], core.Bounds{Origin: core.Point{X: b.Origin.X + 140, Y: b.Origin.Y + 38}, Size: core.Size{Width: 40, Height: 24}})
			gameui.SetWidgetBounds(children[1], core.Bounds{Origin: core.Point{X: b.Origin.X + 20, Y: b.Origin.Y + 38}, Size: core.Size{Width: 40, Height: 24}})
		},
	}
	root := gameui.NewRoot(radial)
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 100}})

	nav := gameui.NewSpatialNavigator(root)
	nav.SetFocus(b1)
	nav.HandleAction(gameui.NavRight)
	fmt.Println(nav.Focused().(*gameui.Button).Text)
	// Output:
	// East
}

// A RichLabel parses rich markup with multiple clickable links and steps focus across each link before moving to the next widget.
func ExampleRichLabel() {
	rl := &gameui.RichLabel{
		Markup: "See [link=burn]Burn[/link] or [link=ice]Ice[/link]",
		Font:   core.Font{Size: 12},
		Width:  200,
		OnLink: func(id string) { fmt.Println("link:", id) },
	}
	rl.Parse()
	root := gameui.NewRoot(&gameui.VBox{Children: []gameui.Widget{rl}})
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 60}})

	root.FocusNext()
	root.Activate()
	root.FocusNext()
	root.Activate()
	// Output:
	// link: burn
	// link: ice
}

// A UIMaterial attaches a built-in Kage shader preset to a widget or StyleBoxShader and falls back cleanly when disabled.
func ExampleUIMaterial() {
	box := &gameui.StyleBox{
		Kind:     gameui.StyleBoxShader,
		Fill:     core.RGB(0x182436),
		Radius:   gameui.UniformCorners(8),
		Material: gameui.NeonGlowBorder(core.Uniforms{"Time": 0.5}),
	}
	d := &core.Drawing{}
	box.Draw(d, core.Bounds{Size: core.Size{Width: 120, Height: 48}})
	_, err := box.Material.ResolveProgram()
	fmt.Println("ready:", d.Shaded() || errors.Is(err, errors.ErrUnsupported), "presets:", len(gameui.UIMaterialPresets()))

	box.Material.Disabled = true
	fallback := &core.Drawing{}
	box.Draw(fallback, core.Bounds{Size: core.Size{Width: 120, Height: 48}})
	fmt.Println("fallback shaded:", fallback.Shaded())
	// Output:
	// ready: true presets: 5
	// fallback shaded: false
}

// SheenSweep creates an animated holographic sheen material that can be attached directly to HUD buttons or cards.
func ExampleSheenSweep() {
	btn := &gameui.Button{
		Text:     "Equip",
		Width:    120,
		Height:   40,
		Material: gameui.SheenSweep(core.Uniforms{"Time": 0.25, "Intensity": 0.8}),
	}
	root := gameui.NewRoot(btn)
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 120, Height: 40}})
	mat := gameui.WidgetMaterial(btn)
	_, err := mat.ResolveProgram()
	fmt.Println("preset:", mat.Preset, "ready:", d.Shaded() || errors.Is(err, errors.ErrUnsupported))
	// Output:
	// preset: sheen_sweep ready: true
}

// BackdropEffect configures real-time frosted-glass surfaces on HUD widgets and modal layers,
// collecting physical-window BackdropRegions for BackdropOverlay or degrading to Tint when blur is unavailable.
func ExampleBackdropEffect() {
	panel := &gameui.Panel{
		Width:        180,
		Height:       64,
		CornerRadius: 12,
		Backdrop: &gameui.BackdropEffect{
			BlurRadius:  14,
			Saturation:  1.3,
			Tint:        core.RGBA(0x0f172a, 0.45),
			Material:    core.BackdropRegular,
			GlassEffect: true,
		},
	}
	root := gameui.NewRoot(panel)
	bounds := core.Bounds{Size: core.Size{Width: 320, Height: 180}}
	root.Layout(bounds)

	regions := root.BackdropRegions()
	fmt.Println("regions:", len(regions), "blur:", regions[0].Effect.BlurRadius, "material:", gameui.FormatBackdropMaterial(regions[0].Effect.Material))

	// Without BackdropOverlay or BackdropFallback, drawing degrades cleanly to Tint.
	d := &core.Drawing{}
	root.Draw(d, bounds)
	fmt.Println("fallback ops:", len(d.Ops) > 0)
	// Output:
	// regions: 1 blur: 14 material: regular
	// fallback ops: true
}
