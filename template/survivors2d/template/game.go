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
	"github.com/nsgo-dev/game/pkg/scene"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// phase is which screen the game is on.
type phase uint8

const (
	phaseTitle phase = iota
	phasePlaying
	phaseEnded
)

// firstFrameBackground is the color behind the arena, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = groundColor

// fadeTime is how long a screen takes to fade into the next.
const fadeTime = 250 * time.Millisecond

// Root is the game's root NSGo component: a full-screen Canvas drawing the arena through the viewport game.yaml sets, driven by a fixed-step gameloop.Loop, with the native HUD, level-up screen and menus over it.
func Root(cx *core.Scope) core.Node { return root(cx, nil) }

// root builds the game under cx and hands it to ready, when not nil, as the tests take it.
func root(cx *core.Scope, ready func(*survivors)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	g, err := newSurvivors(cx)
	if err != nil {
		return core.Text{
			Content: fmt.Sprintf("The game failed to load: %v", err),
			Style:   core.Style{Color: core.RGB(0xf87171), FontSize: 14, Padding: core.All(16)},
		}
	}
	if ready != nil {
		ready(g)
	}
	return g.view(cx)
}

// survivors is the running game: its data, the current run, the screens and the controls that feed it.
type survivors struct {
	cx      *core.Scope
	data    *gameData
	run     *world
	painter *painter
	scenes  *scene.Manager
	actions *input.Actions
	touch   *input.TouchControls
	sounds  *sounds
	loop    gameloop.Loop
	alpha   float64
	// viewBounds is the game view's laid-out size, which the canvas draws the arena into.
	viewBounds core.Size

	// Settings, first-launch accessibility prompt and live captions.
	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]

	// What the native HUD and menus show.
	phase          *core.Signal[phase]
	paused         *core.Signal[bool]
	hud            *core.Signal[hudState]
	offer          *core.Signal[uint64]
	selected       *core.Signal[int]
	frame          *core.Signal[uint64]
	quality        *quality.Selector
	canvasScale    *core.Signal[float32]
	canvasSampling *core.Signal[core.ImageSampling]
	creditsView    *core.Signal[gameui.CreditsOverlayView]
}

// newSurvivors loads the game's data, binds its controls and starts its loop on the title screen.
func newSurvivors(cx *core.Scope) (*survivors, error) {
	data, err := loadData()
	if err != nil {
		return nil, err
	}
	p, err := newPainter(data.art)
	if err != nil {
		return nil, err
	}
	touch, err := input.NewTouchControls(cx, TouchLayout)
	if err != nil {
		return nil, fmt.Errorf("controls.touch.yaml: %w", err)
	}
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		return nil, err
	}
	g := &survivors{
		cx:             cx,
		data:           data,
		painter:        p,
		scenes:         scene.NewManager(cx),
		actions:        input.NewActions(),
		touch:          touch,
		phase:          core.NewSignal(cx, phaseTitle),
		paused:         core.NewSignal(cx, false),
		hud:            core.NewSignal(cx, hudState{}),
		offer:          core.NewSignal(cx, uint64(0)),
		selected:       core.NewSignal(cx, 0),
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
	if err := g.newRun(); err != nil {
		return nil, err
	}
	g.sounds = newSounds(cx)
	Project.BindInput(g.actions)
	g.touch.BindActions(g.actions)
	g.touch.Haptics = input.NewHaptics(cx)
	// Keys count wherever the keyboard focus is, such as on a menu button, and every connected controller plays.
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.actions.WatchLifecycle(cx)

	g.loop = gameloop.Loop{
		Rate:      60,
		Immersive: true,
		// Leaving the app pauses the run, and Resume in the pause menu lifts it when the player returns.
		OnLeave: func(bool) { g.setPaused(true) },
		Update:  g.update,
		FrameTime: func(dt time.Duration) {
			if g.phase.GetUntracked() == phasePlaying && !g.paused.GetUntracked() {
				g.quality.Observe(dt)
			}
		},
		Draw: func(alpha float64) {
			g.alpha = alpha
			g.frame.Update(func(n uint64) uint64 { return n + 1 })
		},
	}
	g.scenes.Switch(g.titleScene(), nil)
	g.initSettings(cx)
	g.loop.Run(cx)
	return g, nil
}

// newRun starts a fresh run of the stage.
func (g *survivors) newRun() error {
	run, err := newWorld(g.data)
	if err != nil {
		return err
	}
	g.run = run
	g.syncHUD()
	return nil
}

// update runs one fixed step: it samples the controls once and moves the current screen on. While the settings menu is open, only the menu hears the controllers and the game underneath waits.
func (g *survivors) update(dt time.Duration) {
	g.actions.Step()
	g.touch.Update(dt)
	if g.settingsOpen.GetUntracked() {
		if g.settingsMenu.StepGamepad(g.actions.Gamepads()) {
			g.bumpSettings()
		}
		return
	}
	g.scenes.Update(dt)
}

// syncHUD copies what the HUD shows from the run, and opens the level-up screen when the run offers upgrades.
func (g *survivors) syncHUD() {
	if h := hudOf(g.run); h != g.hud.GetUntracked() {
		g.hud.Set(h)
	}
	switch {
	case g.run.offering && g.offer.GetUntracked() != g.run.offers:
		g.selected.Set(0)
		g.clearInput()
		g.offer.Set(g.run.offers)
	case !g.run.offering && g.offer.GetUntracked() != 0:
		g.offer.Set(0)
	}
}

// clearInput lets go of every held key, button and finger, so nothing held on one screen acts on the next.
func (g *survivors) clearInput() {
	g.actions.Reset()
	g.touch.Reset()
}

// start starts a new run from the title or end screen, or the pause menu.
func (g *survivors) start() {
	if err := g.newRun(); err != nil {
		return
	}
	g.clearInput()
	g.touch.Wake()
	g.paused.Set(false)
	g.sounds.pause(false)
	g.phase.Set(phasePlaying)
	g.scenes.Switch(g.playScene(), scene.Fade(fadeTime, core.RGB(firstFrameBackground)))
	g.sounds.startMusic()
}

// setPaused pauses or resumes a run.
func (g *survivors) setPaused(paused bool) {
	if g.phase.GetUntracked() != phasePlaying || g.paused.GetUntracked() == paused {
		return
	}
	g.clearInput()
	g.paused.Set(paused)
	g.sounds.pause(paused)
	if !paused {
		g.touch.Wake()
	}
}

// choose takes the level-up's i-th upgrade.
func (g *survivors) choose(i int) {
	if g.phase.GetUntracked() != phasePlaying || g.paused.GetUntracked() || !g.run.offering {
		return
	}
	if err := g.run.choose(i); err != nil {
		return
	}
	g.sounds.play(1 << eventChest)
	g.clearInput()
	g.touch.Wake()
	g.syncHUD()
}

// end shows the run's summary.
func (g *survivors) end() {
	g.clearInput()
	g.phase.Set(phaseEnded)
	g.sounds.stopMusic()
	g.scenes.Switch(g.endScene(), scene.Fade(fadeTime, core.RGB(firstFrameBackground)))
}

// titleScene shows the empty arena behind the title menu, closes the first-launch prompt in one action while it is up, and starts a run on confirm or opens settings.
func (g *survivors) titleScene() *scene.Controller {
	return &scene.Controller{
		Update: func(time.Duration) {
			if g.firstLaunchOpen.GetUntracked() {
				switch {
				case g.actions.JustPressed(actionSettings):
					if g.completeFirstLaunch() {
						g.openSettingsTab(gameui.SettingsTabAccessibility)
					}
				case g.actions.JustPressed(actionConfirm), g.actions.JustPressed(actionPause):
					g.completeFirstLaunch()
				}
				return
			}
			switch {
			case g.actions.JustPressed(actionSettings):
				g.openSettings()
			case g.actions.JustPressed(actionConfirm):
				g.start()
			}
		},
		Draw: g.drawArena,
	}
}

// playScene steps the run with the player's controls until it ends, pauses and resumes it, opens settings from the pause menu, and moves the level-up screen's selection.
func (g *survivors) playScene() *scene.Controller {
	return &scene.Controller{
		Update: func(dt time.Duration) {
			if g.actions.JustPressed(actionPause) {
				g.setPaused(!g.paused.GetUntracked())
			}
			if g.paused.GetUntracked() {
				if g.actions.JustPressed(actionSettings) {
					g.openSettings()
				}
				return
			}
			if g.run.offering {
				g.pick()
				return
			}
			g.run.reduceFlashes = g.assist.ReduceFlashes()
			g.run.step(dt, sample(g.actions))
			g.sounds.play(g.run.events)
			g.captions.Update(dt)
			g.syncHUD()
			if g.run.done() {
				g.end()
			}
		},
		Draw: g.drawArena,
	}
}

// pick moves the level-up screen's selection with the arrows, WASD or the D-pad, and takes it on confirm or a number key.
func (g *survivors) pick() {
	n := len(g.run.offer.Choices)
	sel := g.selected.GetUntracked()
	switch {
	case g.actions.JustPressed(actionLeft) || g.actions.JustPressed(actionUp):
		g.selected.Set((sel + n - 1) % n)
	case g.actions.JustPressed(actionRight) || g.actions.JustPressed(actionDown):
		g.selected.Set((sel + 1) % n)
	case g.actions.JustPressed(actionConfirm):
		g.choose(sel)
	default:
		for i, a := range choiceActions {
			if i < n && g.actions.JustPressed(a) {
				g.choose(i)
				return
			}
		}
	}
}

// endScene keeps the arena behind the summary, lets any last caption run out, and starts a new run on confirm.
func (g *survivors) endScene() *scene.Controller {
	return &scene.Controller{
		Update: func(dt time.Duration) {
			g.captions.Update(dt)
			if g.actions.JustPressed(actionConfirm) {
				g.start()
			}
		},
		Draw: g.drawArena,
	}
}

func (g *survivors) drawArena(d *core.Drawing, alpha float64) {
	g.painter.draw(d, g.run, g.arenaSize(), float32(alpha))
}

// arenaSize is the size of the arena the viewport shows in the game view: 360 points on the short side and more on the long one.
func (g *survivors) arenaSize() core.Size {
	size := g.viewBounds
	if size.Width <= 0 || size.Height <= 0 {
		size = g.cx.Env().Window()
	}
	return viewport.Layout(size).VirtualSize
}

// view is the game's view tree: the arena canvas, which hears the touch stick, the HUD, captions, level-up screen and menus over it, and the settings menu and first-launch prompt over everything.
func (g *survivors) view(cx *core.Scope) core.Node {
	gameView := core.View{
		TestID:  "game-view",
		NoFocus: true,
		Style:   core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(firstFrameBackground)},
		OnLayout: func(b core.Bounds) {
			if b.Size.Width > 0 && b.Size.Height > 0 {
				g.viewBounds = b.Size
				g.touch.Resize(b.Size, g.cx.Env().SafeArea())
			}
		},
		Children: []core.Node{
			core.Canvas{
				TestID:              "game-canvas",
				Label:               "Arena",
				ResolutionScaleFunc: g.canvasScale.Get,
				SamplingFunc:        g.canvasSampling.Get,
				Style:               fill(),
				Draw: func(d *core.Drawing, size core.Size) {
					_ = g.frame.Get()
					viewport.Draw(d, size, func(d *core.Drawing, vsize core.Size) {
						g.scenes.Draw(d, vsize, g.alpha)
					})
					g.touch.Resize(size, g.cx.Env().SafeArea())
					if g.phase.GetUntracked() == phasePlaying && !g.paused.GetUntracked() && !g.run.offering {
						g.touch.Draw(d)
					}
				},
			},
		},
	}
	g.actions.Attach(&gameView)
	// After Actions.Attach so a touch shows the on-screen stick before it hears the touch.
	g.touch.Attach(&gameView)
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
		Children: []core.Node{
			gameView,
			g.hudView(),
			g.captionsView(cx),
			g.levelUpView(),
			g.menus(),
			g.settingsView(),
			gameui.CreditsOverlay(g.cx, gameui.CreditsOverlayConfig{
				View:     g.creditsView.Get,
				OnChange: g.creditsView.Set,
				Credits:  g.appCredits(),
			}),
			g.firstLaunch.View(cx),
		},
	}
}

func (g *survivors) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}
