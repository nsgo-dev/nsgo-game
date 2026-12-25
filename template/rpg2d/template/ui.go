package main

import (
	"cmp"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// firstFrameBackground is the color behind the map, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x0b0d17

// Root is the game's root component: the canvas the game draws on, scaled from game.yaml's display to the window, with a native HUD and menus over it.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	// The 480x270 viewport is wide: a phone turns sideways while the game runs.
	cx.RequestOrientation(core.OrientationLandscape)
	return startOrExplain(cx, start)
}

// startOrExplain starts the game with startGame and, when it fails, shows the startup error screen in its place, whose Retry calls startGame again.
func startOrExplain(cx *core.Scope, startGame func(*core.Scope) (*app, error)) core.Node {
	attempt := core.NewSignal(cx, 0)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = attempt.Get()
		var node core.Node
		cx.Untrack(func() {
			a, err := startGame(cx)
			if err != nil {
				node = startupErrorNode(cx, err, func() { attempt.Update(func(n int) int { return n + 1 }) })
				return
			}
			node = a.node()
		})
		return node
	})
}

// start loads the data files and starts the game on its title screen, its saves in the app's storage.
func start(cx *core.Scope) (*app, error) {
	c, err := loadContent()
	if err != nil {
		return nil, err
	}
	store := save.NewStorageStore(cx.Storage(), saveKeyPrefix, save.WithVersion(saveVersion))
	return newApp(cx, newGame(c, store, Project.Title())), nil
}

// sceneOf returns the scene that shows mode m: the map stays up behind conversations and the pack.
func sceneOf(m mode) string {
	switch m {
	case modeTitle:
		return "title"
	case modeBattle:
		return "battle"
	case modeLost:
		return "lost"
	case modeWon:
		return "won"
	}
	return "field"
}

// hudState is what the HUD shows, compared every frame so the HUD only changes when it does.
type hudState struct {
	field         bool
	place         string
	hp, maxHP     int
	coins         int
	quest         string
	message       string
	messageHidden bool
}

// app connects a Game to the window: it runs the fixed-step loop, reads the input map into intents, switches scenes and builds the native HUD and menus.
type app struct {
	cx         *core.Scope
	g          *Game
	actions    *input.Actions
	touch      *input.TouchControls
	viewport   screen.Viewport
	assets     *assets.Manager
	fieldGroup *assets.Group
	scenes     *scene.Manager
	env        *core.Env
	loop       *gameloop.Loop
	// size is the stage's size in the window.
	size core.Size
	// prev is the direction read last step; tap is a press on the stage waiting for the next step.
	prev  dir
	tap   *core.Point
	shown string
	// prevMode tracks when the game returns to modeField so the touch controls wake at full opacity.
	prevMode mode
	// steps counts the fixed steps run.
	steps uint64

	frame          *core.Signal[uint64]
	hud            *core.Signal[hudState]
	notice         *core.Signal[saveNotice]
	rev            *core.Signal[uint64]
	sel            *core.Signal[int]
	quality        *quality.Selector
	canvasScale    *core.Signal[float32]
	canvasSampling *core.Signal[core.ImageSampling]
	creditsView    *core.Signal[gameui.CreditsOverlayView]
	credits        core.Node
	quit           core.Node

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

// newApp binds game.yaml's input map, starts the scenes on the title and runs the game loop under cx.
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
	assetsMgr := assets.NewManager(cx, assets.WithFS(sceneFS))
	fieldGroup := assetsMgr.Group("field").AddScene("town", "scenes/town.scene.yaml", nil)
	a := &app{
		cx:             cx,
		g:              g,
		actions:        input.NewActions(),
		touch:          touch,
		assets:         assetsMgr,
		fieldGroup:     fieldGroup,
		scenes:         scene.NewManager(cx),
		env:            cx.Env(),
		prevMode:       g.mode,
		frame:          core.NewSignal(cx, uint64(0)),
		rev:            core.NewSignal(cx, g.rev),
		notice:         core.NewSignal(cx, g.notice),
		sel:            core.NewSignal(cx, g.sel),
		quality:        qual,
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qual.CanvasSampling()),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	a.scenes.OnLoadError = func(err error) {
		g.say(fmt.Sprintf("Could not load area: %v", err))
	}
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
	a.shown = sceneOf(g.mode)
	a.scenes.Switch(a.controller(a.shown), nil)
	report := func(err error) {
		g.notify(failureNotice(autosaveSlot, true, err))
		// The quit question pauses the loop, whose draw would show the notice.
		a.notice.Set(g.notice)
	}
	loop := &gameloop.Loop{
		Rate: 60, Update: a.update, Draw: a.draw,
		FrameTime: func(dt time.Duration) { a.quality.Observe(dt) },
		OnLeave: func(background bool) {
			if background && g.canCheckpoint() && g.unsavedProgress() {
				if err := g.saveCheckpoint(); err != nil {
					report(err)
				}
			}
		},
	}
	pending := core.NewSignal(cx, false)
	var answer func(bool)
	gameui.GuardQuit(cx, gameui.QuitGuardOptions{
		Guard: save.QuitGuard{Unsaved: g.unsavedProgress, Save: g.saveCheckpoint},
		Ask:   func(reply func(bool)) { answer = reply },
		Pause: func(paused bool) {
			a.actions.OnGamepads(gamepad.Pads(cx))
			a.actions.Reset()
			a.touch.Reset()
			a.prev, a.tap = dirNone, nil
			loop.SetPaused(paused)
			pending.Set(paused)
		},
		Report: report,
	})
	a.quit = core.Group{
		core.Show{When: pending.Get, Then: func(cx *core.Scope) core.Node {
			gamepad.EnableFocusNavigation(cx)
			return core.Group{}
		}},
		gameui.QuitConfirmation{
			Open: pending.Get, OnAnswer: func(proceed bool) { answer(proceed) },
			Save: g.saveCheckpoint, CanSave: g.canCheckpoint,
			Report: report,
		},
	}
	a.credits = gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
		View:     a.creditsView.Get,
		OnChange: a.creditsView.Set,
		Credits:  a.appCredits(),
	})
	a.loop = loop
	a.initSettings(cx)
	loop.Run(cx)
	return a
}

func (a *app) appCredits() gameui.Credits {
	info := core.App()
	return gameui.Credits{
		Title:   cmp.Or(info.Name, Project.Name),
		Version: cmp.Or(info.Version, Project.AppVersion),
		Build:   info.Build,
	}
}

// update runs one fixed step: it samples the input, moves the game on and shows the scene the game's mode calls for.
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
		case a.actions.JustPressed(actionConfirm), a.actions.JustPressed(actionMenu):
			a.completeFirstLaunch()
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
	a.g.update(dt, in)
	if a.g.mode == modeField && a.prevMode != modeField {
		a.touch.Wake()
	}
	a.prevMode = a.g.mode
	if s := sceneOf(a.g.mode); s != a.shown {
		a.shown = s
		fade := scene.Fade(250*time.Millisecond, core.RGB(0x0b0d17))
		if s == "field" {
			a.scenes.SwitchWhenLoaded(a.fieldGroup, func() *scene.Controller {
				return a.controller("field")
			}, fade)
		} else {
			a.scenes.Switch(a.controller(s), fade)
		}
	}
}

// draw publishes the step's results to the canvas, the HUD and the menus.
func (a *app) draw(float64) {
	a.frame.Update(func(n uint64) uint64 { return n + 1 })
	if h := a.hudState(); h != a.hud.Get() {
		a.hud.Set(h)
	}
	if a.notice.Get() != a.g.notice {
		a.notice.Set(a.g.notice)
	}
	if a.rev.Get() != a.g.rev {
		a.rev.Set(a.g.rev)
	}
	if a.sel.Get() != a.g.sel {
		a.sel.Set(a.g.sel)
	}
}

// hudState reads what the HUD shows from the game.
func (a *app) hudState() hudState {
	g := a.g
	return hudState{
		field:         g.mode == modeField || g.mode == modeTalk,
		place:         g.level.Name,
		hp:            g.hp,
		maxHP:         maxHP(&g.progress),
		coins:         g.bag.Count(itemCoin),
		quest:         g.questTracker(),
		message:       g.message,
		messageHidden: g.mode == modeBattle,
	}
}

// controller returns the scene called name, which draws one of the game's screens.
func (a *app) controller(name string) *scene.Controller {
	return &scene.Controller{Draw: func(d *core.Drawing, _ float64) {
		switch name {
		case "title":
			a.g.drawShade(d, core.RGBA(0x0b0d17, 0.55))
		case "battle":
			a.g.drawBattle(d)
		case "lost":
			a.g.drawShade(d, core.RGBA(0x3a0d12, 0.65))
		case "won":
			a.g.drawShade(d, core.RGBA(0xf2d14b, 0.25))
		default:
			a.g.drawField(d)
		}
	}}
}

// node builds the window's content: the stage with the canvas, the HUD and the menu over it.
func (a *app) node() core.Node {
	stage := core.View{
		TestID:  "stage",
		NoFocus: true,
		OnLayout: func(b core.Bounds) {
			a.size = b.Size
			a.touch.Resize(b.Size, a.env.SafeArea())
		},
		// A tap or click picks a conversation's option or moves the conversation on. It is read from the finger, which the mouse is too, as the touch controls claim the ones in their frames even while a conversation hides them, which cancels the stage's press.
		OnTouch: func(ev core.TouchEvent) {
			if ev.Phase != core.TouchStart || a.g.mode != modeTalk {
				return
			}
			for _, t := range ev.Touches {
				if !t.Changed {
					continue
				}
				if p, ok := a.viewport.ViewToGame(a.size, t.Position); ok {
					a.tap = &p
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
					a.viewport.Draw(d, size, func(d *core.Drawing, vsize core.Size) {
						a.scenes.Draw(d, vsize, 0)
					})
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
				if v, ok := a.g.menuView(); ok {
					return a.menuNode(v)
				}
				return core.Group{}
			}),
			core.Show{
				When: func() bool { return a.scenes.LoadingGroup() != nil },
				Then: func(*core.Scope) core.Node {
					grp := a.scenes.LoadingGroup()
					if grp == nil {
						return core.Group{}
					}
					return assets.LoadingScreen{
						Manager: a.assets,
						Group:   grp.Name(),
						Title:   "Loading area…",
						TestID:  "loading-screen",
						Style: core.Style{
							Position:   core.Absolute,
							Top:        core.Pt(0),
							Right:      core.Pt(0),
							Bottom:     core.Pt(0),
							Left:       core.Pt(0),
							Background: core.RGB(firstFrameBackground),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return a.notice.Get().kind != noticeNone },
				Then: a.noticeNode,
			},
			a.captionsView(a.cx),
			a.settingsView(),
			a.credits,
			core.Show{When: a.firstLaunchOpen.Get, Then: a.firstLaunch.View},
			a.quit,
		},
	}
}

// hudNode is the bar along the top of the map, with the place, HP, coins, the quest's next step and the button that opens the pack, and the latest message below it.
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
			Padding:    core.All(10),
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
			Gap:        6,
			AlignItems: core.AlignStart,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return a.hud.Get().field },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						PointerEvents: core.PointerEventsBoxNone,
						Style:         core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, AlignSelf: core.AlignStretch},
						Children: []core.Node{
							core.View{
								PointerEvents: core.PointerEventsNone,
								Style:         core.Style{Direction: core.Row, Gap: 12, Background: core.RGBA(0x10131f, 0.8), CornerRadius: 8, Padding: core.Symmetric(6, 12)},
								Children: []core.Node{
									badge("hud-place", core.RGB(0xf8fafc), func(h hudState) string { return h.place }),
									badge("hud-hp", core.RGB(0xf27074), func(h hudState) string { return fmt.Sprintf("HP %d/%d", h.hp, h.maxHP) }),
									badge("hud-coins", core.RGB(0xf2d14b), func(h hudState) string { return fmt.Sprintf("Coins %d", h.coins) }),
									badge("hud-quest", core.RGB(0x9fd8ff), func(h hudState) string { return h.quest }),
								},
							},
							core.View{Style: core.Style{FlexGrow: 1}, PointerEvents: core.PointerEventsNone},
							a.button("hud-pack", "Pack", false, func() bool { return false }, func() {
								if a.g.mode == modeField {
									a.g.showMenu(modeMenu, pagePack)
								}
							}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { h := a.hud.Get(); return h.message != "" && !h.messageHidden },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						PointerEvents: core.PointerEventsNone,
						Style:         core.Style{Background: core.RGBA(0x10131f, 0.85), CornerRadius: 8, Padding: core.Symmetric(6, 12), AlignSelf: core.AlignCenter},
						Children: []core.Node{
							core.Text{TestID: "message", ContentFunc: func() string { return a.hud.Get().message }, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 13}},
						},
					}
				},
			},
		},
	}
}

// menuNode builds a menu: its title, its lines and a button per entry, the selected one outlined for keyboard and gamepad players. The buttons take no keyboard focus, since the input map's keys already move through them.
func (a *app) menuNode(v menuView) core.Node {
	children := []core.Node{
		core.Text{Content: v.title, Style: core.Style{Color: core.RGB(0xf8fafc), FontSize: 18, FontWeight: core.FontWeightBold}},
	}
	for _, line := range v.lines {
		children = append(children, core.Text{Content: line, Style: core.Style{Color: core.RGB(0xc7cde0), FontSize: 13}})
	}
	for i, item := range v.items {
		children = append(children, a.button("menu-"+item.id, item.label, item.disabled, func() bool { return a.sel.Get() == i }, func() { a.g.pick(item.id) }))
	}
	if a.g.mode == modeTitle || a.g.mode == modeMenu {
		children = append(children, a.button("open-about", "About", false, func() bool { return false }, func() { a.creditsView.Set(gameui.CreditsOverlayAbout) }))
	}
	justify := core.JustifyCenter
	if v.bottom {
		justify = core.JustifyEnd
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
			JustifyContent: justify,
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

// button is a pressable entry that takes no keyboard focus, outlined while selected returns true.
func (a *app) button(id, label string, disabled bool, selected func() bool, press func()) core.Node {
	return core.View{
		TestID:   id,
		Role:     core.RoleButton,
		Label:    label,
		NoFocus:  true,
		Disabled: func() bool { return disabled },
		Selected: selected,
		OnPress:  func(core.PressEvent) { press() },
		StyleFunc: func() core.Style {
			st := core.Style{Background: core.RGB(0x2a3150), CornerRadius: 8, Padding: core.Symmetric(8, 14), BorderWidth: 2, BorderColor: core.RGBA(0x000000, 0)}
			if selected() {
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

// cover is a style that covers the parent.
func cover() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}
