package main

import (
	"cmp"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// firstFrameBackground is the color behind the farm, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x14201a

// Root is the game's root component: the canvas the farm is drawn on, scaled from game.yaml's display to the window, with a native HUD, hotbar and menus over it.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	// The 480x270 viewport is wide: a phone turns sideways while the game runs.
	cx.RequestOrientation(core.OrientationLandscape)
	a, err := start(cx)
	if err != nil {
		// A data file that does not load is shown rather than crashing, so a designer editing it under go tool nsgo dev sees what to fix.
		return core.View{
			Style: core.Style{FlexGrow: 1, Padding: core.All(24), Background: core.RGB(firstFrameBackground)},
			Children: []core.Node{
				core.Text{TestID: "load-error", Content: err.Error(), Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 14}},
			},
		}
	}
	return a.node()
}

// start loads the data files and starts the game on the morning its save was made, or on the first morning, its save in the app's storage.
func start(cx *core.Scope) (*app, error) {
	c, err := loadContent()
	if err != nil {
		return nil, err
	}
	store := save.NewStorageStore(cx.Storage(), saveKeyPrefix, save.WithVersion(saveVersion))
	return newApp(cx, newGame(c, store)), nil
}

// hudState is what the HUD shows, compared every frame so the HUD only changes when it does.
type hudState struct {
	date, time    string
	coins, water  int
	held, message string
}

// app connects a Game to the window: it runs the fixed-step loop, reads the input map into intents and builds the native HUD, hotbar and menus.
type app struct {
	cx       *core.Scope
	g        *Game
	actions  *input.Actions
	touch    *input.TouchControls
	viewport screen.Viewport
	env      *core.Env
	loop     *gameloop.Loop
	// size is the stage's size in the window.
	size core.Size
	// prev is the direction read last step; tap is a tile tapped on the stage waiting for the next step.
	prev dir
	tap  *Cell
	// steps counts the fixed steps run.
	steps uint64

	frame           *core.Signal[uint64]
	hud             *core.Signal[hudState]
	rev             *core.Signal[uint64]
	paused          *core.Signal[bool]
	quality         *quality.Selector
	canvasScale     *core.Signal[float32]
	canvasSampling  *core.Signal[core.ImageSampling]
	creditsView     *core.Signal[gameui.CreditsOverlayView]
	credits         core.Node
	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]
}

// newApp binds game.yaml's input map and runs the game loop under cx.
func newApp(cx *core.Scope, g *Game) *app {
	touch, err := input.NewTouchControls(cx, TouchLayout)
	if err != nil {
		// controls.touch.yaml is embedded and checked by the tests, so this only happens after an invalid edit.
		panic(err)
	}
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, quality.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	a := &app{
		cx:             cx,
		g:              g,
		actions:        input.NewActions(),
		touch:          touch,
		env:            cx.Env(),
		frame:          core.NewSignal(cx, uint64(0)),
		rev:            core.NewSignal(cx, g.rev),
		paused:         core.NewSignal(cx, false),
		quality:        qual,
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qual.CanvasSampling()),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	a.credits = gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
		View:     a.creditsView.Get,
		OnChange: a.creditsView.Set,
		Credits:  a.appCredits(),
	})
	qual.OnCanvasChange = func(scale float32, sampling core.ImageSampling) {
		a.canvasScale.Set(scale)
		a.canvasSampling.Set(sampling)
	}
	a.hud = core.NewSignal(cx, a.hudState())
	a.viewport, _ = Project.Viewport()
	Project.BindInput(a.actions)
	a.touch.BindActions(a.actions)
	a.touch.Haptics = input.NewHaptics(cx)
	a.actions.WatchKeys(cx)
	a.actions.WatchGamepads(cx)
	a.actions.WatchLifecycle(cx)
	loop := &gameloop.Loop{
		Rate: 60, Update: a.update, Draw: a.draw,
		FrameTime: func(dt time.Duration) {
			if !a.paused.GetUntracked() && !a.firstLaunchOpen.GetUntracked() && !a.settingsOpen.GetUntracked() {
				a.quality.Observe(dt)
			}
		},
	}
	a.loop = loop
	a.initSettings(cx)
	loop.Run(cx)
	return a
}

// update runs one fixed step: it samples the input and moves the game on.
func (a *app) update(dt time.Duration) {
	a.steps++
	a.actions.Step()
	if a.settingsOpen.GetUntracked() {
		if a.settingsMenu.StepGamepad(a.actions.Gamepads()) {
			a.bumpSettings()
		}
		return
	}
	if a.firstLaunchOpen.GetUntracked() {
		switch {
		case a.actions.JustPressed(actionSettings):
			if a.completeFirstLaunch() {
				a.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case a.actions.JustPressed(actionUse), a.actions.JustPressed(actionPause):
			a.completeFirstLaunch()
		}
		return
	}
	if a.g.mode == modeField && a.actions.JustPressed(actionPause) {
		a.paused.Set(!a.paused.GetUntracked())
		a.actions.Reset()
		a.prev, a.tap = dirNone, nil
		return
	}
	if a.paused.GetUntracked() {
		switch {
		case a.actions.JustPressed(actionCancel), a.actions.JustPressed(actionPause):
			a.paused.Set(false)
			a.actions.Reset()
		case a.actions.JustPressed(actionSettings):
			a.openSettings()
		}
		return
	}
	if a.actions.JustPressed(actionSettings) {
		a.openSettings()
		return
	}
	a.captions.Update(dt)
	a.touch.Update(dt)
	in := readIntent(a.actions, a.prev)
	a.prev = in.dir
	in.tap, a.tap = a.tap, nil
	wasField := a.g.mode == modeField
	a.g.update(dt, in)
	if a.g.mode == modeField && !wasField {
		a.touch.Wake()
	}
}

// draw publishes the step's results to the canvas, the HUD, the hotbar and the menus.
func (a *app) draw(float64) {
	a.frame.Update(func(n uint64) uint64 { return n + 1 })
	if h := a.hudState(); h != a.hud.Get() {
		a.hud.Set(h)
	}
	if a.rev.Get() != a.g.rev {
		a.rev.Set(a.g.rev)
	}
}

// hudState reads what the HUD shows from the game.
func (a *app) hudState() hudState {
	g := a.g
	held := "Empty hands"
	if s := g.held(); !s.Empty() {
		held = g.c.itemName(s.Item)
		if s.Count > 1 {
			held = fmt.Sprintf("%s ×%d", held, s.Count)
		}
	}
	return hudState{
		date:    g.dateLabel(),
		time:    TimeOfDay(g.clock.Minute).String(),
		coins:   g.coins,
		water:   g.water,
		held:    held,
		message: g.message,
	}
}

// onStage reports whether p, a point in the stage view, is clear of the on-screen touch controls.
func (a *app) onStage(p core.Point) bool {
	if !a.touch.Visible() {
		return true
	}
	for _, c := range a.touch.Controls() {
		if c.Frame.Contains(p) {
			return false
		}
	}
	return true
}

// node builds the window's content: the stage with the canvas, and the HUD with the hotbar and the menu over it.
func (a *app) node() core.Node {
	stage := core.View{
		TestID:  "stage",
		NoFocus: true,
		OnLayout: func(b core.Bounds) {
			a.size = b.Size
			a.touch.Resize(b.Size, a.env.SafeArea())
		},
		// A tap or click on a tile next to the player turns to it and uses the held item there. It is read from the finger, which the mouse is too, as a finger walking with the stick cancels the stage's presses.
		OnTouch: func(ev core.TouchEvent) {
			if ev.Phase != core.TouchStart || a.g.mode != modeField {
				return
			}
			for _, t := range ev.Touches {
				if !t.Changed || !a.onStage(t.Position) {
					continue
				}
				if p, ok := a.viewport.ViewToGame(a.size, t.Position); ok {
					if c, ok := a.g.c.farm.stageCell(p); ok {
						a.tap = &c
					}
				}
			}
		},
		Style: cover(),
		Children: []core.Node{
			core.Canvas{
				TestID:              "game-canvas",
				Label:               Project.Title(),
				ResolutionScaleFunc: a.canvasScale.Get,
				SamplingFunc:        a.canvasSampling.Get,
				Style:               cover(),
				Draw: func(d *core.Drawing, size core.Size) {
					_ = a.frame.Get()
					a.viewport.Draw(d, size, func(d *core.Drawing, _ core.Size) { a.g.draw(d) })
					a.touch.Resize(size, a.env.SafeArea())
					if a.g.mode == modeField {
						a.touch.Draw(d)
					}
				},
			},
		},
	}
	a.actions.Attach(&stage)
	// After Actions.Attach so a touch shows the on-screen controls before they hear it.
	a.touch.Attach(&stage)
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(firstFrameBackground)},
		Children: []core.Node{
			stage,
			a.hudNode(),
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = a.rev.Get()
				if a.g.mode == modeMenu {
					return a.menuNode(a.g.menu)
				}
				return core.Group{}
			}),
			core.Show{When: a.paused.Get, Then: func(*core.Scope) core.Node { return a.pauseNode() }},
			a.captionsView(a.cx),
			a.settingsView(),
			a.credits,
			core.Show{When: a.firstLaunchOpen.Get, Then: a.firstLaunch.View},
		},
	}
}

func (a *app) appCredits() gameui.Credits {
	info := core.App()
	return gameui.Credits{
		Title:   cmp.Or(info.Name, Project.Name),
		Version: cmp.Or(info.Version, Project.AppVersion),
		Build:   info.Build,
	}
}

// hudNode is the bar along the top of the farm, with the date, the time, the coins, the watering can and the held item, the hotbar below it on the farm, and the latest message.
func (a *app) hudNode() core.Node {
	badge := func(id string, color core.Color, content func(h hudState) string) core.Node {
		return core.Text{
			TestID:      id,
			ContentFunc: func() string { return content(a.hud.Get()) },
			Style:       core.Style{Color: color, FontSize: 13, FontWeight: core.FontWeightSemibold},
		}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(0),
			Left:       core.Pt(0),
			Right:      core.Pt(0),
			Padding:    core.All(8),
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
			Gap:        6,
			AlignItems: core.AlignStart,
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, AlignSelf: core.AlignStretch},
				Children: []core.Node{
					core.View{
						PointerEvents: core.PointerEventsNone,
						Style:         core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12, Background: core.RGBA(0x10131f, 0.8), CornerRadius: 8, Padding: core.Symmetric(6, 12)},
						Children: []core.Node{
							badge("hud-date", core.RGB(0xf8fafc), func(h hudState) string { return h.date }),
							badge("hud-time", core.RGB(0x9fd8ff), func(h hudState) string { return h.time }),
							badge("hud-coins", core.RGB(0xf2d14b), func(h hudState) string { return fmt.Sprintf("%dg", h.coins) }),
							badge("hud-water", core.RGB(0x60a5fa), func(h hudState) string { return fmt.Sprintf("Water %d", h.water) }),
							badge("hud-held", core.RGB(0xd9f99d), func(h hudState) string { return h.held }),
						},
					},
					core.View{Style: core.Style{FlexGrow: 1}, PointerEvents: core.PointerEventsNone},
					a.button("pause-button", "Pause", false, false, func() {
						if a.g.mode == modeField {
							a.paused.Set(true)
							a.actions.Reset()
						}
					}),
					a.button("title-settings", "Settings", false, false, a.openSettings),
					a.button("open-about", "About", false, false, func() { a.creditsView.Set(gameui.CreditsOverlayAbout) }),
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = a.rev.Get()
				if a.g.mode == modeField {
					return a.hotbarNode()
				}
				return core.Group{}
			}),
			core.Show{
				When: func() bool { return a.hud.Get().message != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						PointerEvents: core.PointerEventsNone,
						Style:         core.Style{Background: core.RGBA(0x10131f, 0.85), CornerRadius: 8, Padding: core.Symmetric(6, 12), AlignSelf: core.AlignCenter, MaxWidth: core.Pct(90)},
						Children: []core.Node{
							core.Text{TestID: "message", ContentFunc: func() string { return a.hud.Get().message }, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 13}},
						},
					}
				},
			},
		},
	}
}

// hotbarNode is the row of bag slots under the HUD's bar, clear of the on-screen controls in the bottom corners: pressing one selects it.
func (a *app) hotbarNode() core.Node {
	g := a.g
	var slots []core.Node
	for i := range g.bag.Len() {
		s := g.bag.Slot(i)
		label := ""
		if !s.Empty() {
			label = g.c.itemName(s.Item)
			if s.Count > 1 {
				label = fmt.Sprintf("%s %d", label, s.Count)
			}
		}
		selected := i == g.selected
		slots = append(slots, core.View{
			TestID:   fmt.Sprintf("slot-%d", i),
			Role:     core.RoleButton,
			Label:    label,
			NoFocus:  true,
			Selected: func() bool { return selected },
			OnPress:  func(core.PressEvent) { g.selectSlot(i) },
			Style:    slotStyle(selected),
			Children: []core.Node{
				core.Text{Content: label, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 9, FontWeight: core.FontWeightSemibold}},
			},
		})
	}
	return core.View{
		TestID:   "hotbar",
		Style:    core.Style{Direction: core.Row, Gap: 4, Background: core.RGBA(0x10131f, 0.8), CornerRadius: 8, Padding: core.All(4)},
		Children: slots,
	}
}

// slotStyle is a hotbar slot's look, outlined while selected.
func slotStyle(selected bool) core.Style {
	st := core.Style{Width: core.Pt(40), Height: core.Pt(32), Background: core.RGB(0x2a3150), CornerRadius: 6, BorderWidth: 2, BorderColor: core.RGBA(0x000000, 0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(2)}
	if selected {
		st.BorderColor = core.RGB(0xf2d14b)
	}
	return st
}

// menuNode builds a menu: its title, its lines and a button per entry, the selected one outlined for keyboard and gamepad players. The buttons take no keyboard focus, since the input map's keys already move through them.
func (a *app) menuNode(m *menu) core.Node {
	children := []core.Node{
		core.Text{Content: m.title, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 18, FontWeight: core.FontWeightBold}},
	}
	for _, line := range m.lines {
		children = append(children, core.Text{Content: line, Style: core.Style{Color: core.RGB(0xc7cde0), FontSize: 13}})
	}
	for i, item := range m.items {
		children = append(children, a.button("menu-"+item.id, item.label, item.disabled, i == m.sel, func() { a.g.pick(item.id) }))
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Padding:        core.All(16),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.View{
				TestID:   "menu",
				Style:    core.Style{Background: core.RGBA(0x10131f, 0.94), CornerRadius: 12, Padding: core.All(16), Gap: 8, MinWidth: core.Pt(280), MaxWidth: core.Pct(100)},
				Children: children,
			},
		},
	}
}

// button is a pressable menu entry that takes no keyboard focus, outlined while selected.
func (a *app) button(id, label string, disabled, selected bool, press func()) core.Node {
	return core.View{
		TestID:   id,
		Role:     core.RoleButton,
		Label:    label,
		NoFocus:  true,
		Disabled: func() bool { return disabled },
		Selected: func() bool { return selected },
		OnPress:  func(core.PressEvent) { press() },
		StyleFunc: func() core.Style {
			st := core.Style{Background: core.RGB(0x2a3150), CornerRadius: 8, Padding: core.Symmetric(8, 14), BorderWidth: 2, BorderColor: core.RGBA(0x000000, 0)}
			if selected {
				st.BorderColor = core.RGB(0xf2d14b)
			}
			if disabled {
				st.Opacity = core.Alpha(0.45)
			}
			return st
		},
		Children: []core.Node{
			core.Text{Content: label, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 14, FontWeight: core.FontWeightSemibold}},
		},
	}
}

// pauseNode overlays the farm while paused.
func (a *app) pauseNode() core.Node {
	return core.View{
		TestID: "pause-menu",
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Padding:        core.All(16),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     core.RGBA(0x020617, 0.55),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Background: core.RGBA(0x10131f, 0.94), CornerRadius: 12, Padding: core.All(16), Gap: 8, MinWidth: core.Pt(240), AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.Text{TestID: "pause-title", Content: "Paused", Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 18, FontWeight: core.FontWeightBold}},
					a.button("resume", "Resume", false, false, func() { a.paused.Set(false); a.actions.Reset() }),
					a.button("pause-settings", "Settings", false, false, a.openSettings),
				},
			},
		},
	}
}

// cover is a style that covers the parent.
func cover() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}
