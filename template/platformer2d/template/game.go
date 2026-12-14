package main

import (
	"cmp"
	"fmt"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/mcp"
	"github.com/nsgo-dev/game/pkg/platformer"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// The actions game.yaml's input map declares and this file reads.
const (
	actionMove     = "move"
	actionJump     = "jump"
	actionRestart  = "restart"
	actionPause    = "pause"
	actionSettings = "settings"
)

// firstFrameBackground is the color behind the level, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x10162b

// platformerGame is the running app: the current run of the level, the input it is played with, the virtual screen it is drawn on and the signals the native HUD shows.
type platformerGame struct {
	data     gameData
	world    *world
	painter  *painter
	actions  *input.Actions
	touch    *input.TouchControls
	viewport screen.Viewport
	env      *core.Env
	quality  *quality.Selector
	loop     *gameloop.Loop

	sparks            *core.Signal[int]
	lives             *core.Signal[int]
	state             *core.Signal[outcome]
	paused            *core.Signal[bool]
	controllerWaiting *core.Signal[bool]
	frame             *core.Signal[uint64]
	canvasScale       *core.Signal[float32]
	canvasSampling    *core.Signal[core.ImageSampling]
	creditsView       *core.Signal[gameui.CreditsOverlayView]
	settingsStore     *save.DefaultSettingsStore
	settingsMenu      *gameui.SettingsMenu
	firstLaunch       *gameui.FirstLaunchSettings
	assist            *a11y.Assist
	captions          *a11y.CaptionTrack
	video             *screen.Video
	firstLaunchOpen   *core.Signal[bool]
	settingsOpen      *core.Signal[bool]
	settingsTick      *core.Signal[uint64]
}

// Root is the game's root NSGo component: the level drawn on a full-window Canvas by a fixed-step gameloop.Loop, with a native HUD on top.
func Root(cx *core.Scope) core.Node {
	return newRoot(cx, nil)
}

// newRoot builds the root component and passes the game to hook, which the tests use to watch the run.
func newRoot(cx *core.Scope, hook func(*platformerGame)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	// The 320x180 playfield is wide: a phone turns sideways while the game runs.
	cx.RequestOrientation(core.OrientationLandscape)
	viewport, _ := Project.Viewport()
	touch, err := input.NewTouchControls(cx, TouchLayout)
	if err != nil {
		// controls.touch.yaml is embedded and checked by the tests, so this only happens after an invalid edit.
		panic(err)
	}
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	g := &platformerGame{
		data:              mustLoadData(),
		actions:           input.NewActions(),
		touch:             touch,
		viewport:          viewport,
		env:               cx.Env(),
		quality:           qual,
		sparks:            core.NewSignal(cx, 0),
		lives:             core.NewSignal(cx, 0),
		state:             core.NewSignal(cx, running),
		paused:            core.NewSignal(cx, false),
		controllerWaiting: core.NewSignal(cx, false),
		frame:             core.NewSignal(cx, uint64(0)),
		canvasScale:       core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling:    core.NewSignal(cx, qualityview.CanvasSampling(qual)),
		creditsView:       core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		g.canvasScale.Set(scale)
		g.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}
	// Keyboard and controller bindings come from game.yaml's input map; touch drives the same actions through controls.touch.yaml.
	Project.BindInput(g.actions)
	g.touch.BindActions(g.actions)
	g.touch.Haptics = input.NewHaptics(cx)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.actions.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true, AcceptOtherController: true, AcceptKeyboard: true})
	g.restart()

	loop := &gameloop.Loop{
		Rate:   60,
		Update: g.update,
		// Losing the window or sending the app to the background opens the same pause menu, and the run stays stopped until Resume.
		OnLeave: func(bool) {
			if g.world.state == running && !g.firstLaunchOpen.GetUntracked() && !g.settingsOpen.GetUntracked() {
				g.paused.Set(true)
				g.actions.Reset()
			}
		},
		FrameTime: func(dt time.Duration) {
			if g.world.state == running && !g.paused.GetUntracked() && !g.controllerWaiting.GetUntracked() && !g.firstLaunchOpen.GetUntracked() && !g.settingsOpen.GetUntracked() {
				g.quality.Observe(dt)
			}
		},
		Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.loop = loop
	g.initSettings(cx)
	loop.Run(cx)
	if hook != nil {
		hook(g)
	}
	return g.view(cx)
}

// restart starts a new run of the level.
func (g *platformerGame) restart() {
	w, err := newWorld(g.data, g.viewport.Width, g.viewport.Height)
	if err != nil {
		// The tests build the embedded level, so this only happens after an edit they would have caught.
		panic(err)
	}
	g.world = w
	g.paused.Set(false)
	g.painter = newPainter(w)
	g.actions.Reset()
	g.touch.Wake()
	g.syncHUD()
}

// update runs one fixed step: it samples the actions, steps the run and updates the HUD. Once the run has ended, restart starts another.
func (g *platformerGame) update(dt time.Duration) {
	wasWaiting := g.controllerWaiting.GetUntracked()
	g.actions.Step()
	if g.settingsOpen.GetUntracked() {
		if g.settingsMenu.StepGamepad(g.actions.Gamepads()) {
			g.bumpSettings()
		}
		return
	}
	if g.firstLaunchOpen.GetUntracked() {
		switch {
		case g.actions.JustPressed(actionSettings):
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case g.actions.JustPressed(actionJump), g.actions.JustPressed(actionPause), g.actions.JustPressed(actionRestart):
			g.completeFirstLaunch()
		}
		return
	}
	waiting := g.world.state == running && g.actions.PausedByControllerLoss()
	g.controllerWaiting.Set(waiting)
	// The input that clears the reconnect alert also ends this step.
	if waiting || wasWaiting {
		return
	}
	g.touch.Update(dt)
	if g.actions.JustPressed(actionPause) && g.world.state == running {
		g.paused.Set(!g.paused.GetUntracked())
		g.actions.Reset()
		return
	}
	if g.paused.GetUntracked() {
		if g.actions.JustPressed(actionSettings) {
			g.openSettings()
		}
		return
	}
	if g.actions.JustPressed(actionSettings) {
		g.openSettings()
		return
	}
	g.captions.Update(dt)
	if g.world.state != running && g.actions.JustPressed(actionRestart) {
		g.restart()
		return
	}
	prevSparks := g.world.collected
	prevLives := g.world.lives
	prevState := g.world.state
	prevLit := 0
	for _, cp := range g.world.checkpoints {
		if cp.lit {
			prevLit++
		}
	}
	g.world.step(platformer.Input{
		Move:        float32(g.actions.Axis(actionMove)),
		JumpPressed: g.actions.JustPressed(actionJump),
		JumpHeld:    g.actions.Pressed(actionJump),
	}, dt)
	lit := 0
	for _, cp := range g.world.checkpoints {
		if cp.lit {
			lit++
		}
	}
	switch {
	case g.world.state == won && prevState != won:
		g.captions.ShowSFX("Victory chime", captionTime)
	case g.world.state == lost && prevState != lost:
		g.captions.ShowSFX("Run lost", captionTime)
	case g.world.lives < prevLives:
		g.captions.ShowSFX("Fell in hazard", captionTime)
	case lit > prevLit:
		g.captions.ShowSFX("Checkpoint lit", captionTime)
	case g.world.collected > prevSparks:
		g.captions.ShowSFX("Spark collected", captionTime)
	}
	g.painter.update(g.world, dt)
	g.syncHUD()
}

// syncHUD copies the run's score into the signals the HUD shows.
func (g *platformerGame) syncHUD() {
	g.sparks.Set(g.world.collected)
	g.lives.Set(g.world.lives)
	g.state.Set(g.world.state)
}

// view lays out the game view, which hears the input and draws the level, under the HUD and the end-of-run panel.
func (g *platformerGame) view(cx *core.Scope) core.Node {
	gameView := core.View{
		TestID: "game-view",
		Style: core.Style{
			Position: core.Absolute,
			Top:      core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
			Left:     core.Pt(0),
		},
		Focusable: func() bool { return true },
		OnLayout:  func(b core.Bounds) { g.touch.Resize(b.Size, g.env.SafeArea()) },
		Children: []core.Node{
			core.Canvas{
				TestID:              "game-canvas",
				Label:               "Platformer level",
				ResolutionScaleFunc: g.canvasScale.Get,
				SamplingFunc:        g.canvasSampling.Get,
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(0),
					Right:    core.Pt(0),
					Bottom:   core.Pt(0),
					Left:     core.Pt(0),
				},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = g.frame.Get()
					g.viewport.Draw(d, size, func(d *core.Drawing, virtual core.Size) {
						g.painter.draw(d, g.world, virtual, g.assist.ReduceMotion())
					})
					g.touch.Resize(size, g.env.SafeArea())
					if g.state.Get() == running {
						g.touch.Draw(d)
					}
				},
			},
		},
	}
	g.actions.Attach(&gameView)
	// After Actions.Attach so a touch shows the on-screen controls before they hear it.
	g.touch.Attach(&gameView)

	return core.View{
		Style: core.Style{FlexGrow: 1, Background: core.RGB(firstFrameBackground)},
		Children: []core.Node{
			gameView,
			g.hud(),
			core.Show{When: func() bool { return g.paused.Get() }, Then: func(*core.Scope) core.Node { return g.pausePanel() }},
			core.Show{
				When: func() bool { return g.state.Get() != running && !g.paused.Get() },
				Then: func(*core.Scope) core.Node { return g.endPanel() },
			},
			reconnectPanel(cx, g.controllerWaiting),
			g.captionsView(cx),
			g.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     g.creditsView.Get,
				OnChange: g.creditsView.Set,
				Credits:  g.appCredits(),
			}),
			core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
		},
	}
}

func (g *platformerGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

var (
	hudText   = core.Style{Color: core.RGB(0xf8fafc), FontSize: 15, FontWeight: core.FontWeightBold}
	panelText = core.Style{Color: core.RGB(0xcbd5e1), FontSize: 14}
)

// hud shows the sparks collected and the lives left in the top left corner, letting touches through to the game.
func (g *platformerGame) hud() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(0),
			Left:       core.Pt(0),
			Padding:    core.All(12),
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:    core.Row,
					Gap:          14,
					Padding:      core.Symmetric(6, 12),
					CornerRadius: 8,
					Background:   core.RGBA(0x0f172a, 0.75),
				},
				Children: []core.Node{
					core.Text{
						TestID:      "sparks",
						ContentFunc: func() string { return fmt.Sprintf("Sparks %d/%d", g.sparks.Get(), g.world.sparksTotal()) },
						Style:       hudText,
					},
					core.Text{
						TestID:      "lives",
						ContentFunc: func() string { return fmt.Sprintf("Lives %d", g.lives.Get()) },
						Style:       hudText,
					},
				},
			},
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, Gap: 8},
				Children: []core.Node{
					base.Button{
						TestID: "pause-button",
						Label:  "Pause",
						OnPress: func(core.PressEvent) {
							if g.state.Get() == running {
								g.paused.Set(true)
								g.actions.Reset()
							}
						},
						Style:    core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, Background: core.RGB(0x2563eb), Active: &core.Style{Opacity: core.Alpha(0.8)}},
						Children: []core.Node{core.Text{Content: "Pause", Style: hudText}},
					},
					base.Button{
						TestID:   "title-settings",
						Label:    "Settings",
						OnPress:  func(core.PressEvent) { g.openSettings() },
						Style:    core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, Background: core.RGB(0x1e293b), Active: &core.Style{Opacity: core.Alpha(0.8)}},
						Children: []core.Node{core.Text{Content: "Settings", Style: hudText}},
					},
				},
			},
		},
	}
}

// pausePanel overlays the level while the run is paused.
func (g *platformerGame) pausePanel() core.Node {
	button := func(id, label string, press func()) core.Node {
		return base.Button{TestID: id, Label: label, OnPress: func(core.PressEvent) { press() }, Style: core.Style{Padding: core.Symmetric(8, 18), CornerRadius: 8, Background: core.RGB(0x2563eb)}, Children: []core.Node{core.Text{Content: label, Style: hudText}}}
	}
	return core.View{TestID: "pause-menu", Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x020617, 0.55)}, Children: []core.Node{core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(18, 28), CornerRadius: 12, Background: core.RGBA(0x0f172a, 0.92)}, Children: []core.Node{
		core.Text{TestID: "pause-title", Content: "Paused", Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 24, FontWeight: core.FontWeightBold}},
		button("resume", "Resume", func() { g.paused.Set(false); g.actions.Reset() }),
		button("pause-settings", "Settings", g.openSettings),
		button("restart", "Restart", g.restart),
		button("open-about", "About", func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
	}}}}
}

// endPanel says how the run ended and offers another.
func (g *platformerGame) endPanel() core.Node {
	return core.View{
		TestID: "end-panel",
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Right:          core.Pt(0),
			Bottom:         core.Pt(0),
			Left:           core.Pt(0),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Background:     core.RGBA(0x020617, 0.55),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Symmetric(18, 28),
					CornerRadius: 12,
					Background:   core.RGBA(0x0f172a, 0.92),
				},
				Children: []core.Node{
					core.Text{
						TestID:  "level-name",
						Content: g.data.level.Name,
						Style:   core.Style{Color: core.RGB(0x94a3b8), FontSize: 12},
					},
					core.Text{
						TestID: "end-title",
						ContentFunc: func() string {
							if g.state.Get() == won {
								return "Beacon lit!"
							}
							return "Out of lives"
						},
						Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 24, FontWeight: core.FontWeightBold},
					},
					core.Text{
						ContentFunc: func() string {
							return fmt.Sprintf("%d of %d sparks", g.sparks.Get(), g.world.sparksTotal())
						},
						Style: panelText,
					},
					base.Button{
						TestID:  "play-again",
						Label:   "Play again",
						OnPress: func(core.PressEvent) { g.restart() },
						Style: core.Style{
							Padding:      core.Symmetric(8, 18),
							CornerRadius: 8,
							Background:   core.RGB(0x2563eb),
							Active:       &core.Style{Opacity: core.Alpha(0.8)},
						},
						Children: []core.Node{
							core.Text{Content: "Play again", Style: hudText},
						},
					},
					core.Text{Content: "R, Enter or Start", Style: core.Style{Color: core.RGB(0x94a3b8), FontSize: 12}},
				},
			},
		},
	}
}
