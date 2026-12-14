package main

import (
	"cmp"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/l10n"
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
	actionDash     = "dash"
	actionRestart  = "restart"
	actionPause    = "pause"
	actionSettings = "settings"
)

// firstFrameBackground is the color behind the world, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x0b1022

// noticeSteps is how long a notice, such as Saved, stays on screen.
const noticeSteps = 150

// metroidvaniaGame is the running app: the current run through the world, the save it rests into, the input it is played with, the virtual screen it is drawn on and the signals the native HUD shows.
type metroidvaniaGame struct {
	data     gameData
	world    *world
	painter  *painter
	saver    *saver
	actions  *input.Actions
	touch    *input.TouchControls
	viewport screen.Viewport
	env      *core.Env
	quality  *quality.Selector
	strings  *l10n.Localizer
	loop     *gameloop.Loop

	// lastSave is the progress of the last rest, which a death goes back to; nil before the first rest.
	lastSave *progress
	// noticeLeft counts down the steps the notice stays.
	noticeLeft int

	sparks            *core.Signal[int]
	health            *core.Signal[int]
	state             *core.Signal[outcome]
	paused            *core.Signal[bool]
	notice            *core.Signal[string]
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

// Root is the game's root NSGo component: the world drawn on a full-window Canvas by a fixed-step gameloop.Loop, with a native HUD on top.
func Root(cx *core.Scope) core.Node {
	return newRoot(cx, nil)
}

// newRoot builds the root component and passes the game to hook, which the tests use to watch the run.
func newRoot(cx *core.Scope, hook func(*metroidvaniaGame)) core.Node {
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
	g := &metroidvaniaGame{
		data:              mustLoadData(),
		saver:             newSaver(cx.Storage()),
		actions:           input.NewActions(),
		touch:             touch,
		viewport:          viewport,
		env:               cx.Env(),
		quality:           qual,
		strings:           l10n.NewLocalizer(cx, gameStrings),
		sparks:            core.NewSignal(cx, 0),
		health:            core.NewSignal(cx, 0),
		state:             core.NewSignal(cx, running),
		paused:            core.NewSignal(cx, false),
		notice:            core.NewSignal(cx, ""),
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
	g.continueOrStart()

	loop := &gameloop.Loop{
		Rate:   60,
		Update: g.update,
		// Losing the window or sending the app to the background opens the same pause screen, and the run stays stopped until Resume.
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

// continueOrStart continues from the save when there is one, and starts a new game otherwise or when the save cannot be read.
func (g *metroidvaniaGame) continueOrStart() {
	p, ok, err := g.saver.read()
	switch {
	case err != nil:
		g.newGame()
		g.show("notice.loadFailed")
	case ok:
		g.resume(&p)
	default:
		g.newGame()
	}
}

// newGame forgets the save and starts a new run at the start.
func (g *metroidvaniaGame) newGame() {
	// A save that cannot be deleted is overwritten at the first save point.
	_ = g.saver.erase()
	g.lastSave = nil
	g.setWorld(g.freshWorld())
}

// resume starts a run from p, the progress of a rest; a p the world refuses, such as one naming a room the map no longer has, starts a new game.
func (g *metroidvaniaGame) resume(p *progress) {
	w := g.freshWorld()
	if err := w.restore(*p); err != nil {
		g.newGame()
		g.show("notice.loadFailed")
		return
	}
	g.lastSave = p
	g.setWorld(w)
}

// freshWorld builds a new run of the embedded world.
func (g *metroidvaniaGame) freshWorld() *world {
	w, err := newWorld(g.data, g.viewport.Width, g.viewport.Height)
	if err != nil {
		// The tests build the embedded world, so this only happens after an edit they would have caught.
		panic(err)
	}
	return w
}

// setWorld makes w the run being played.
func (g *metroidvaniaGame) setWorld(w *world) {
	g.world = w
	g.paused.Set(false)
	g.painter = newPainter(w)
	g.actions.Reset()
	g.touch.Wake()
	g.syncHUD()
}

// show puts the notice with string key on screen for a while.
func (g *metroidvaniaGame) show(key string) {
	g.notice.Set(key)
	g.noticeLeft = noticeSteps
}

// update runs one fixed step: it samples the actions, steps the run, saves at a save point, goes back to the last save on a death and updates the HUD. Once the run is won, restart starts a new game.
func (g *metroidvaniaGame) update(dt time.Duration) {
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
		g.newGame()
		return
	}
	prevSparks := g.world.collected
	prevHealth := g.world.health
	prevState := g.world.state
	g.world.step(moveInput{
		Input: platformer.Input{
			Move:        float32(g.actions.Axis(actionMove)),
			JumpPressed: g.actions.JustPressed(actionJump),
			JumpHeld:    g.actions.Pressed(actionJump),
		},
		DashPressed: g.actions.JustPressed(actionDash),
	}, dt)
	w := g.world
	if g.noticeLeft > 0 {
		g.noticeLeft--
		if g.noticeLeft == 0 {
			g.notice.Set("")
		}
	}
	if w.found != "" {
		g.show(w.found)
		g.captions.ShowSFX("Discovery chime", captionTime)
	} else if w.state == won && prevState != won {
		g.captions.ShowSFX("Victory chime", captionTime)
	} else if w.collected > prevSparks {
		g.captions.ShowSFX("Spark collected", captionTime)
	} else if w.health < prevHealth {
		g.captions.ShowSFX("Took damage", captionTime)
	}
	if w.rested != "" {
		p := w.progress()
		g.lastSave = &p
		if err := g.saver.write(p); err != nil {
			g.show("notice.saveFailed")
		} else {
			g.captions.ShowSFX("Save chime", captionTime)
		}
	}
	if w.died {
		if g.lastSave != nil {
			g.resume(g.lastSave)
		} else {
			g.setWorld(g.freshWorld())
		}
		return
	}
	g.painter.update(w, dt)
	g.syncHUD()
}

// syncHUD copies the run's numbers into the signals the HUD shows.
func (g *metroidvaniaGame) syncHUD() {
	g.sparks.Set(g.world.collected)
	g.health.Set(g.world.health)
	g.state.Set(g.world.state)
}

// view lays out the game view, which hears the input and draws the world, under the HUD, the pause screen and the end-of-run panel.
func (g *metroidvaniaGame) view(cx *core.Scope) core.Node {
	gameView := core.View{
		TestID:    "game-view",
		Style:     fill(),
		Focusable: func() bool { return true },
		OnLayout:  func(b core.Bounds) { g.touch.Resize(b.Size, g.env.SafeArea()) },
		Children: []core.Node{
			core.Canvas{
				TestID:              "game-canvas",
				Label:               "Metroidvania world",
				ResolutionScaleFunc: g.canvasScale.Get,
				SamplingFunc:        g.canvasSampling.Get,
				Style:               fill(),
				Draw: func(d *core.Drawing, size core.Size) {
					_ = g.frame.Get()
					paused := g.paused.Get()
					g.viewport.Draw(d, size, func(d *core.Drawing, virtual core.Size) {
						g.painter.draw(d, g.world, virtual, paused, g.assist.ReduceMotion())
					})
					g.touch.Resize(size, g.env.SafeArea())
					if g.state.Get() == running && !paused {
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
			reconnectPanel(g.strings, g.controllerWaiting),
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

func (g *metroidvaniaGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// fill is the style of a view that covers its parent.
func fill() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}

var (
	hudText   = core.Style{Color: core.RGB(0xf8fafc), FontSize: 15, FontWeight: core.FontWeightBold}
	panelText = core.Style{Color: core.RGB(0xcbd5e1), FontSize: 14}
	button    = core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, Background: core.RGB(0x6d28d9), Active: &core.Style{Opacity: core.Alpha(0.8)}}
)

// textButton is a button showing label.
func textButton(id, label string, press func()) core.Node {
	return base.Button{TestID: id, Label: label, OnPress: func(core.PressEvent) { press() }, Style: button, Children: []core.Node{core.Text{Content: label, Style: hudText}}}
}

// hud shows the health and sparks in the top left corner with the map button, and the notice of the last thing found under them, letting touches through to the game.
func (g *metroidvaniaGame) hud() core.Node {
	t := g.strings.T
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(0),
			Left:       core.Pt(0),
			Padding:    core.All(12),
			PaddingEnv: core.EnvAll(core.EnvSafeArea),
			Gap:        8,
			AlignItems: core.AlignStart,
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style:         core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 14, Padding: core.Symmetric(6, 12), CornerRadius: 8, Background: core.RGBA(0x0f172a, 0.75)},
						Children: []core.Node{
							core.Text{
								TestID: "health",
								ContentFunc: func() string {
									return t("hud.health", l10n.Param("count", g.health.Get()), l10n.Param("max", g.world.maxHealth))
								},
								Style: hudText,
							},
							core.Text{
								TestID: "sparks",
								ContentFunc: func() string {
									return t("hud.sparks", l10n.Param("count", g.sparks.Get()), l10n.Param("total", g.world.sparksTotal()))
								},
								Style: hudText,
							},
						},
					},
					base.Button{
						TestID: "pause-button",
						Label:  t("hud.pause"),
						OnPress: func(core.PressEvent) {
							if g.state.Get() == running {
								g.paused.Set(true)
								g.actions.Reset()
							}
						},
						Style:    button,
						Children: []core.Node{core.Text{ContentFunc: func() string { return t("hud.pause") }, Style: hudText}},
					},
					base.Button{
						TestID:   "title-settings",
						Label:    t("hud.settings"),
						OnPress:  func(core.PressEvent) { g.openSettings() },
						Style:    core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, Background: core.RGB(0x1e293b), Active: &core.Style{Opacity: core.Alpha(0.8)}},
						Children: []core.Node{core.Text{ContentFunc: func() string { return t("hud.settings") }, Style: hudText}},
					},
				},
			},
			core.Show{
				When: func() bool { return g.notice.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 6, Background: core.RGBA(0x0f172a, 0.75)},
						Children: []core.Node{core.Text{
							TestID:      "notice",
							ContentFunc: func() string { return t(g.notice.Get()) },
							Style:       core.Style{Color: core.RGB(0xfde68a), FontSize: 13},
						}},
					}
				},
			},
		},
	}
}

// pausePanel shows, under the world map the canvas draws, how much of each area the player has explored, the abilities they hold, and Resume and New game.
func (g *metroidvaniaGame) pausePanel() core.Node {
	t := g.strings.T
	w := g.world
	var explored []core.Node
	for _, area := range w.areas() {
		visited, total := w.wmap.Explored(area)
		explored = append(explored, core.Text{
			TestID:  "explored-" + area,
			Content: t("pause.explored", l10n.Param("area", t("area."+area)), l10n.Param("visited", visited), l10n.Param("total", total)),
			Style:   panelText,
		})
	}
	held := t("pause.noAbilities")
	if len(w.abilities) > 0 {
		names := make([]string, len(w.abilities))
		for i, id := range w.abilities {
			names[i] = t("ability." + id)
		}
		held = t("pause.abilities", l10n.Param("list", strings.Join(names, ", ")))
	}
	return core.View{
		TestID: "pause-menu",
		Style:  core.Style{Position: core.Absolute, Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), AlignItems: core.AlignCenter, Padding: core.All(12), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
		Children: []core.Node{core.View{
			Style: core.Style{AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(12, 24), CornerRadius: 12, Background: core.RGBA(0x0f172a, 0.92)},
			Children: []core.Node{
				core.Text{TestID: "pause-title", Content: t("pause.title"), Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 20, FontWeight: core.FontWeightBold}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 18}, Children: explored},
				core.Text{TestID: "abilities", Content: held, Style: panelText},
				core.View{Style: core.Style{Direction: core.Row, Gap: 10}, Children: []core.Node{
					textButton("resume", t("pause.resume"), func() { g.paused.Set(false); g.actions.Reset() }),
					textButton("pause-settings", t("pause.settings"), g.openSettings),
					textButton("new-game", t("pause.newGame"), g.newGame),
					textButton("open-about", "About", func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }),
				}},
			},
		}},
	}
}

// endPanel says the run is won and offers a new game.
func (g *metroidvaniaGame) endPanel() core.Node {
	t := g.strings.T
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
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(18, 28), CornerRadius: 12, Background: core.RGBA(0x0f172a, 0.92)},
				Children: []core.Node{
					core.Text{TestID: "end-title", Content: t("end.title"), Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 22, FontWeight: core.FontWeightBold}},
					core.Text{
						ContentFunc: func() string {
							return t("end.sparks", l10n.Param("count", g.sparks.Get()), l10n.Param("total", g.world.sparksTotal()))
						},
						Style: panelText,
					},
					textButton("play-again", t("end.playAgain"), g.newGame),
					core.Text{Content: t("end.hint"), Style: core.Style{Color: core.RGB(0x94a3b8), FontSize: 12}},
				},
			},
		},
	}
}
