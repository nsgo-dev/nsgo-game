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
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// The actions and axes game.yaml's input map declares. The game reads the movement axes, wait and restart itself; an ability's action is the one data/abilities.yaml names, which update looks up there, and controls.touch.yaml binds the touch controls to them.
const (
	axisMoveX      = "moveX"
	axisMoveY      = "moveY"
	actionWait     = "wait"
	actionQuaff    = "quaff"
	actionCleave   = "cleave"
	actionRestart  = "restart"
	actionPause    = "pause"
	actionSettings = "settings"
)

// Holding a direction steps once, then again after repeatDelay steps of the loop and every repeatEvery steps after that.
const (
	repeatDelay = 14
	repeatEvery = 6
)

// moveThreshold is how far an axis must be pushed to step, so a resting stick does not walk.
const moveThreshold = 0.5

// roguelikeGame is the running app: the current run, the input it is played with, the virtual screen it is drawn on, the save slots and the signals the native HUD reads.
type roguelikeGame struct {
	data                 *gameData
	run                  *run
	actions              *input.Actions
	touch                *input.TouchControls
	viewport             screen.Viewport
	env                  *core.Env
	store                *save.Store
	records              records
	runSave, recordsSave saveSlotState
	// newSeed picks each new run's seed.
	newSeed func() uint64

	// held is the direction being held and repeat the loop steps until it steps again.
	held   cell
	repeat int

	// turn changes after every turn and state when the run ends, so the HUD and the end panel redraw.
	turn            *core.Signal[int]
	state           *core.Signal[outcome]
	paused          *core.Signal[bool]
	frame           *core.Signal[uint64]
	quality         *quality.Selector
	canvasScale     *core.Signal[float32]
	canvasSampling  *core.Signal[core.ImageSampling]
	creditsView     *core.Signal[gameui.CreditsOverlayView]
	loop            *gameloop.Loop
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

// options are what the tests change about the game.
type options struct {
	// seed picks each new run's seed; nil seeds from the clock.
	seed func() uint64
	// hook receives the game once it is built.
	hook func(*roguelikeGame)
}

// Root is the game's root NSGo component: the run drawn on a full-window Canvas by a fixed-step gameloop.Loop, with a native HUD on top.
func Root(cx *core.Scope) core.Node {
	return newRoot(cx, options{})
}

// newRoot builds the root component with opts.
func newRoot(cx *core.Scope, opts options) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	// The 320x180 viewport is wide: a phone turns sideways while the game runs.
	cx.RequestOrientation(core.OrientationLandscape)
	viewport, _ := Project.Viewport()
	touch, err := input.NewTouchControls(cx, TouchLayout)
	if err != nil {
		// controls.touch.yaml is embedded and checked by the tests, so this only happens after an invalid edit.
		panic(err)
	}
	storage := cx.Storage()
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	g := &roguelikeGame{
		data:           mustLoadData(),
		actions:        input.NewActions(),
		touch:          touch,
		viewport:       viewport,
		env:            cx.Env(),
		store:          newSaveStore(storage),
		newSeed:        opts.seed,
		turn:           core.NewSignal(cx, 0),
		state:          core.NewSignal(cx, playing),
		paused:         core.NewSignal(cx, false),
		frame:          core.NewSignal(cx, uint64(0)),
		quality:        qual,
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qualityview.CanvasSampling(qual)),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		g.canvasScale.Set(scale)
		g.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}
	if g.newSeed == nil {
		g.newSeed = func() uint64 { return uint64(time.Now().UnixNano()) }
	}
	// Keyboard and controller bindings come from game.yaml's input map; touch drives the same actions through controls.touch.yaml.
	Project.BindInput(g.actions)
	g.touch.BindActions(g.actions)
	g.touch.Haptics = input.NewHaptics(cx)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)

	g.start(storage)

	loop := &gameloop.Loop{
		Rate:   60,
		Update: g.update,
		FrameTime: func(dt time.Duration) {
			if g.state.GetUntracked() == playing && !g.paused.GetUntracked() && !g.firstLaunchOpen.GetUntracked() && !g.settingsOpen.GetUntracked() {
				g.quality.Observe(dt)
			}
		},
		Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.loop = loop
	g.initSettings(cx)
	loop.Run(cx)
	if opts.hook != nil {
		opts.hook(g)
	}
	return g.view(cx)
}

// start loads both slots independently and resumes a usable run.
func (g *roguelikeGame) start(storage core.Storage) {
	info, err := g.store.LoadInfo(recordsSlot, &g.records, nil)
	g.recordsSave = startupSlot[records](recordsSlot, storage, info, err, nil)

	var saved runSave
	var resumed *run
	info, err = g.store.LoadInfo(runSlot, &saved, func() error {
		r, err := resumeRun(g.data, saved, g.saveRun)
		if err != nil {
			return fmt.Errorf("%w: %v", save.ErrCorrupt, err)
		}
		resumed = r
		return nil
	})
	data := g.data
	g.runSave = startupSlot(runSlot, storage, info, err, func(candidate runSave) error {
		_, err := resumeRun(data, candidate, nil)
		return err
	})
	if err == nil {
		g.setRun(resumed)
		return
	}
	// The new run saves as it enters the first floor, so the startup write guard is already set.
	g.newRun()
}

// newRun starts a new run with a new seed.
func (g *roguelikeGame) newRun() {
	r, err := newRun(g.data, g.newSeed(), g.saveRun)
	if err != nil {
		// The tests generate every floor of many seeds, so this only happens after an edit to the data they would have caught.
		panic(err)
	}
	g.setRun(r)
}

func (g *roguelikeGame) setRun(r *run) {
	g.run = r
	g.paused.Set(false)
	g.actions.Reset()
	g.touch.Wake()
	g.held, g.repeat = cell{}, 0
	g.state.Set(r.state)
	g.turn.Update(func(n int) int { return n + 1 })
}

// saveRun writes the run slot, which the run asks for as the player arrives on a floor and after every turn.
func (g *roguelikeGame) saveRun(s runSave) error {
	return g.runSave.write(g.store, s)
}

// finish ends the run: permadeath deletes its slot whether it was won or lost, and the records count it.
func (g *roguelikeGame) finish() {
	if !g.runSave.readOnly {
		if err := g.store.Delete(runSlot); err != nil {
			g.run.say("The run slot could not be deleted: " + err.Error())
		}
	}
	g.records.add(g.run.summarize())
	if err := g.recordsSave.write(g.store, g.records); err != nil {
		g.run.say("The records could not be saved: " + err.Error())
	}
	g.state.Set(g.run.state)
}

// update runs one fixed step: it samples the actions, turns them into at most one of the player's actions and plays it. Once the run has ended, restart starts another.
func (g *roguelikeGame) update(dt time.Duration) {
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
		case g.actions.JustPressed(actionWait), g.actions.JustPressed(actionPause), g.actions.JustPressed(actionRestart):
			g.completeFirstLaunch()
		}
		return
	}
	g.touch.Update(dt)
	if g.run.state == playing && g.actions.JustPressed(actionPause) {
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
	if g.run.state != playing {
		if g.actions.JustPressed(actionRestart) {
			g.newRun()
		}
		return
	}
	var a action
	var ok bool
	switch dir := g.direction(); {
	case dir != (cell{}):
		if dir != g.held {
			g.held, g.repeat = dir, repeatDelay
			a, ok = action{kind: actMove, dir: dir}, true
		} else if g.repeat--; g.repeat <= 0 {
			g.repeat = repeatEvery
			a, ok = action{kind: actMove, dir: dir}, true
		}
	default:
		g.held = cell{}
	}
	if !ok && g.actions.JustPressed(actionWait) {
		a, ok = action{kind: actWait}, true
	}
	// Each ability is used with the input action data/abilities.yaml gives it, so a new ability needs no case here.
	for i := range g.data.abilities.Abilities {
		if ok {
			break
		}
		if def := &g.data.abilities.Abilities[i]; def.Action != "" && g.actions.JustPressed(def.Action) {
			a, ok = action{kind: actAbility, ability: def.ID}, true
		}
	}
	if ok {
		g.play(a)
	}
}

// play plays a and, when it ends the run, finishes it.
func (g *roguelikeGame) play(a action) {
	prevMsg := g.run.lastMessage()
	g.run.act(a)
	if msg := g.run.lastMessage(); msg != "" && msg != prevMsg && g.captions != nil {
		g.captions.ShowSFX(msg, captionTime)
	}
	if g.run.state != playing {
		g.finish()
	}
	g.turn.Update(func(n int) int { return n + 1 })
}

// direction returns the step the movement axes ask for: the axis pushed furthest past moveThreshold, horizontal on a tie.
func (g *roguelikeGame) direction() cell {
	x, y := g.actions.Axis(axisMoveX), g.actions.Axis(axisMoveY)
	ax, ay := x, y
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	switch {
	case ax >= moveThreshold && ax >= ay:
		return cell{X: int(sign64(x))}
	case ay >= moveThreshold:
		return cell{Y: int(sign64(y))}
	}
	return cell{}
}

func sign64(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// view lays out the game view, which hears the input and draws the run, under the HUD and the end-of-run panel.
func (g *roguelikeGame) view(cx *core.Scope) core.Node {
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
				Label:               "Dungeon floor",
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
						drawRun(d, g.run, virtual)
					})
					g.touch.Resize(size, g.env.SafeArea())
					if g.state.Get() == playing {
						g.touch.Draw(d)
					}
				},
			},
		},
	}
	g.actions.Attach(&gameView)
	// After Actions.Attach so a touch shows the on-screen controls before they hear it.
	g.touch.Attach(&gameView)

	children := []core.Node{
		gameView,
		g.hud(),
		core.Show{When: g.paused.Get, Then: func(*core.Scope) core.Node { return g.pausePanel() }},
		core.Show{
			When: func() bool { return g.state.Get() != playing && !g.paused.Get() },
			Then: func(*core.Scope) core.Node { return g.endPanel() },
		},
	}
	if g.runSave.diagnostic.Code != "" || g.recordsSave.diagnostic.Code != "" {
		children = append(children, g.saveNoticeView(cx))
	}
	children = append(children,
		g.captionsView(cx),
		g.settingsView(),
		gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
			View:     g.creditsView.Get,
			OnChange: g.creditsView.Set,
			Credits:  g.appCredits(),
		}),
		core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
	)
	return core.View{Style: core.Style{FlexGrow: 1, Background: core.RGB(colorVoid)}, Children: children}
}

func (g *roguelikeGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

var (
	hudText   = core.Style{Color: core.RGB(0xf8fafc), FontSize: 14, FontWeight: core.FontWeightBold}
	hudDim    = core.Style{Color: core.RGB(0xcbd5e1), FontSize: 12}
	panelText = core.Style{Color: core.RGB(0xcbd5e1), FontSize: 14}
)

// hud shows the player's health, floor, level, shards, draughts and cleave in the top left corner and the newest message under them, letting touches through to the game.
func (g *roguelikeGame) hud() core.Node {
	line := func(id string, style core.Style, text func(r *run) string) core.Node {
		return core.Text{
			TestID: id,
			ContentFunc: func() string {
				_ = g.turn.Get()
				return text(g.run)
			},
			Style: style,
		}
	}
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position:       core.Absolute,
			Top:            core.Pt(0),
			Left:           core.Pt(0),
			Right:          core.Pt(0),
			Padding:        core.All(10),
			PaddingEnv:     core.EnvAll(core.EnvSafeArea),
			Direction:      core.Row,
			Wrap:           core.Wrap,
			Gap:            8,
			JustifyContent: core.JustifySpaceBetween,
			AlignItems:     core.AlignStart,
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Gap:          3,
					Padding:      core.Symmetric(6, 10),
					CornerRadius: 8,
					Background:   core.RGBA(0x0b1020, 0.78),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{
							line("health", hudText, func(r *run) string { return fmt.Sprintf("HP %d/%d", r.health, r.maxHealth()) }),
							line("floor", hudText, func(r *run) string {
								return fmt.Sprintf("Floor %d/%d", r.floor.index+1, len(r.data.dungeon.Floors))
							}),
							line("level", hudText, func(r *run) string { return fmt.Sprintf("Lv %d", r.prog.Level) }),
							line("shards", hudText, func(r *run) string { return fmt.Sprintf("Shards %d", r.shards) }),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 12},
						Children: []core.Node{
							line("draughts", hudDim, func(r *run) string { return fmt.Sprintf("Draughts %d", r.draughts) }),
							line("cleave", hudDim, func(r *run) string {
								st, _ := r.caster.Status(abilityCleave)
								if st.Cooldown > 0 {
									return fmt.Sprintf("Cleave in %d", st.Cooldown)
								}
								return "Cleave ready"
							}),
						},
					},
					line("message", hudDim, func(r *run) string { return r.lastMessage() }),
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
							if g.state.Get() == playing {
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
					base.Button{
						TestID:   "open-about",
						Label:    "About",
						OnPress:  func(core.PressEvent) { g.creditsView.Set(gameui.CreditsOverlayAbout) },
						Style:    core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, Background: core.RGBA(0x1e293b, 0.85), Active: &core.Style{Opacity: core.Alpha(0.8)}},
						Children: []core.Node{core.Text{Content: "About", Style: hudText}},
					},
				},
			},
		},
	}
}

// pausePanel overlays the floor while the run is paused.
func (g *roguelikeGame) pausePanel() core.Node {
	button := func(id, label string, press func()) core.Node {
		return base.Button{TestID: id, Label: label, OnPress: func(core.PressEvent) { press() }, Style: core.Style{Padding: core.Symmetric(8, 18), CornerRadius: 8, Background: core.RGB(0x2563eb)}, Children: []core.Node{core.Text{Content: label, Style: hudText}}}
	}
	return core.View{
		TestID: "pause-menu",
		Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(0x020617, 0.6)},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(18, 28), CornerRadius: 12, Background: core.RGBA(0x0f172a, 0.94)},
				Children: []core.Node{
					core.Text{TestID: "pause-title", Content: "Paused", Style: core.Style{Color: core.RGB(0xfde68a), FontSize: 22, FontWeight: core.FontWeightBold}},
					button("resume", "Resume", func() { g.paused.Set(false); g.actions.Reset() }),
					button("pause-settings", "Settings", g.openSettings),
					button("restart", "New run", g.newRun),
				},
			},
		},
	}
}

// endPanel shows the run summary and the records, and offers another run.
func (g *roguelikeGame) endPanel() core.Node {
	s := g.run.summarize()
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
			Background:     core.RGBA(0x020617, 0.6),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(18, 28),
					CornerRadius: 12,
					Background:   core.RGBA(0x0f172a, 0.94),
				},
				Children: []core.Node{
					core.Text{
						TestID:  "end-title",
						Content: s.headline(),
						Style:   core.Style{Color: core.RGB(0xfde68a), FontSize: 24, FontWeight: core.FontWeightBold},
					},
					core.Text{TestID: "end-cause", Content: s.cause(), Style: panelText},
					core.Text{TestID: "end-tally", Content: s.tally(), Style: panelText},
					core.Text{TestID: "end-records", Content: g.records.line(), Style: core.Style{Color: core.RGB(0x94a3b8), FontSize: 12}},
					base.Button{
						TestID:  "play-again",
						Label:   "Play again",
						OnPress: func(core.PressEvent) { g.newRun() },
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
