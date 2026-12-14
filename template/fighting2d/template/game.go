package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/mcp"
	"github.com/nsgo-dev/game/pkg/placeholder"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// screenKind is what the game shows.
type screenKind int

const (
	screenTitle screenKind = iota
	screenFight
	screenPaused
	screenReconnect
	screenResult
)

// mode is who the second fighter is.
type mode int

const (
	modeCPU mode = iota
	modeVersus
)

// sfx are the placeholder pack's sounds the game plays, by what it plays them for.
var sfx = map[eventKind]string{
	evRound: "select",
	evFight: "powerup",
	evHit:   "hit",
	evBlock: "click",
	evCombo: "coin",
	evKO:    "explosion",
}

// hudState is what the native HUD shows, kept in one signal that changes only when something on it does.
type hudState struct {
	health  [2]float32
	wins    [2]int
	seconds int
	banner  string
	// hits are each side's combo counter and combo its named combo, while they show.
	hits  [2]int
	combo [2]string
}

// fightingGame is the game: the roster, the input devices, the match being played and the CPU opponent, driven by a fixed-step gameloop.Loop and drawn into a Canvas under a native HUD.
type fightingGame struct {
	cx       *core.Scope
	roster   *roster
	controls *controls
	viewport screen.Viewport
	loop     *gameloop.Loop
	mixer    *sound.Mixer
	sounds   map[eventKind]*sound.Effect

	m    *match
	cpu  *cpu
	mode mode
	// scr mirrors screen for the loop, which reads it every step.
	scr      screenKind
	hitboxes bool
	// banner is the HUD's banner and bannerLeft how long it stays; comboName and comboLeft are each side's named combo caption.
	banner     string
	bannerLeft int
	comboName  [2]string
	comboLeft  [2]int

	screen *core.Signal[screenKind]
	// disconnected tracks which players' controllers are awaiting reconnect in versus.
	disconnected *core.Signal[[2]bool]
	// picks are the roster indexes of the two fighters.
	picks          *core.Signal[[2]int]
	hud            *core.Signal[hudState]
	result         *core.Signal[string]
	frame          *core.Signal[uint64]
	quality        *quality.Selector
	canvasScale    *core.Signal[float32]
	canvasSampling *core.Signal[core.ImageSampling]

	// The player's settings (settings.go): one store that the settings menu, the first-launch prompt and the assists share, and the captions they drive.
	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]
	firstLaunch     *gameui.FirstLaunchSettings
	firstLaunchOpen *core.Signal[bool]
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	creditsView     *core.Signal[gameui.CreditsOverlayView]
}

// Root is the game's root NSGo component.
func Root(cx *core.Scope) core.Node { return rootWithHook(cx, nil) }

// rootWithHook is Root, handing the game to hook first, for tests.
func rootWithHook(cx *core.Scope, hook func(*fightingGame)) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationLandscape)
	g := newFightingGame(cx)
	if hook != nil {
		hook(g)
	}
	return g.render(cx)
}

func newFightingGame(cx *core.Scope) *fightingGame {
	r, err := loadRoster(dataFS)
	if err != nil {
		// The data is embedded and its tests load it, so this is a programming error.
		panic(fmt.Errorf("fighting2d: %w", err))
	}
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(fmt.Errorf("fighting2d: %w", err))
	}
	g := &fightingGame{
		cx:             cx,
		roster:         r,
		picks:          core.NewSignal(cx, [2]int{0, 1 % len(r.fighters)}),
		screen:         core.NewSignal(cx, screenTitle),
		disconnected:   core.NewSignal(cx, [2]bool{}),
		hud:            core.NewSignal(cx, hudState{}),
		result:         core.NewSignal(cx, ""),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
		frame:          core.NewSignal(cx, uint64(0)),
		quality:        qual,
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qualityview.CanvasSampling(qual)),
		mixer:          sound.NewMixer(cx, "fighting2d.sound"),
		sounds:         map[eventKind]*sound.Effect{},
	}
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		g.canvasScale.Set(scale)
		g.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}
	g.viewport, _ = Project.Viewport()
	g.controls = newControls(cx, g.disconnectPolicy(false))
	Project.ConfigureMixer(g.mixer)
	for kind, name := range sfx {
		src, err := placeholder.Sound(name)
		if err != nil {
			panic(err)
		}
		audio.LoadSound(cx, src, func(s *audio.Sound, err error) {
			// A target without audio plays the game silently.
			if err == nil {
				g.sounds[kind] = g.mixer.Effect(s, "sfx", 4)
			}
		})
	}
	g.loop = &gameloop.Loop{
		Rate:   stepRate,
		Update: g.update,
		FrameTime: func(dt time.Duration) {
			if g.scr == screenFight {
				g.quality.Observe(dt)
			}
		},
		Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
		// The loop pauses in the background; the sound stays paused on return while a pause or reconnect menu is open.
		OnPause: func(paused bool) {
			g.mixer.SetPaused(paused || g.scr == screenPaused || g.scr == screenReconnect)
		},
	}
	// The settings apply to the loop's frame cap, so they load once the loop is set up and before it runs.
	g.initSettings(cx)
	g.loop.Run(cx)
	return g
}

// disconnectPolicy returns the controller disconnect rules: in versus, losing an assigned controller pauses the fight until it returns, a free controller presses a button, or the player continues on the keyboard.
func (g *fightingGame) disconnectPolicy(versus bool) input.DisconnectPolicy {
	return input.DisconnectPolicy{
		PauseOnDisconnect:    versus,
		AllowReassignOnPress: true,
		OnPause:              g.onDisconnectPause,
		OnDisconnect:         func(input.DisconnectEvent) { g.syncDisconnected() },
		OnReconnect:          func(input.ReconnectEvent) { g.syncDisconnected() },
	}
}

func (g *fightingGame) onDisconnectPause(paused bool) {
	g.syncDisconnected()
	if paused && g.scr == screenFight {
		g.setScreen(screenReconnect)
		g.mixer.SetPaused(true)
	} else if !paused && g.scr == screenReconnect {
		g.setScreen(screenFight)
		g.mixer.SetPaused(false)
	}
}

func (g *fightingGame) syncDisconnected() {
	d := g.controls.disconnected()
	if d != g.disconnected.GetUntracked() {
		g.disconnected.Set(d)
	}
}

// continueOnKeyboard unassigns every disconnected controller so those players keep fighting on the keyboard.
func (g *fightingGame) continueOnKeyboard() {
	g.controls.unassignDisconnected()
	g.syncDisconnected()
}

// continuePlayerOnKeyboard unassigns player i's disconnected controller so player i keeps fighting on the keyboard.
func (g *fightingGame) continuePlayerOnKeyboard(i int) {
	g.controls.unassignGamepad(i)
	g.syncDisconnected()
}

// setScreen switches what the game shows and releases the input held into it.
func (g *fightingGame) setScreen(s screenKind) {
	g.scr = s
	g.screen.Set(s)
	g.controls.reset()
}

// startMatch starts a match in mode with the picked fighters.
func (g *fightingGame) startMatch(md mode) {
	g.controls.setDisconnectPolicy(g.disconnectPolicy(false))
	g.controls.assignFreePads(true)
	g.mode = md
	g.controls.setVersus(md == modeVersus)
	picks := g.picks.GetUntracked()
	g.m = newMatch(g.roster, g.roster.fighters[picks[0]], g.roster.fighters[picks[1]])
	g.cpu = nil
	if md == modeCPU {
		g.cpu = newCPU(&g.roster.file.CPU)
	}
	g.bannerLeft, g.comboLeft = 0, [2]int{}
	g.captions.Clear()
	g.result.Set("")
	g.setScreen(screenFight)
	g.controls.setDisconnectPolicy(g.disconnectPolicy(md == modeVersus))
	g.syncDisconnected()
	g.handle(g.m.events)
	g.syncHUD()
}

// cycle moves player i's pick to the next fighter of the roster.
func (g *fightingGame) cycle(i, by int) {
	n := len(g.roster.fighters)
	picks := g.picks.GetUntracked()
	picks[i] = (picks[i] + by + n) % n
	g.picks.Set(picks)
}

// pause pauses or resumes the fight.
func (g *fightingGame) pause(paused bool) {
	if paused && g.scr == screenFight {
		g.setScreen(screenPaused)
		g.mixer.SetPaused(true)
	} else if !paused && g.scr == screenPaused {
		if g.controls.pausedByDisconnect() {
			g.syncDisconnected()
			g.setScreen(screenReconnect)
			return
		}
		g.setScreen(screenFight)
		g.mixer.SetPaused(false)
	}
}

// quit leaves the match for the title screen.
func (g *fightingGame) quit() {
	g.mixer.SetPaused(false)
	g.m, g.cpu = nil, nil
	g.captions.Clear()
	g.controls.setVersus(false)
	g.setScreen(screenTitle)
	g.controls.setDisconnectPolicy(g.disconnectPolicy(false))
	g.controls.assignFreePads(true)
	g.syncDisconnected()
	g.syncHUD()
}

// update is one fixed step: it moves the current screen on, or steps the settings menu with the controllers while it is open over the title or pause screen.
func (g *fightingGame) update(dt time.Duration) {
	c := g.controls
	was := g.scr
	c.step(dt, was == screenTitle)
	if g.settingsOpen.GetUntracked() {
		if g.settingsMenu.StepGamepad(c.players.Gamepads()) {
			g.bumpSettings()
		}
		return
	}
	// Captions run out on the result screen too, so one shown as the match ends does not stay there; they wait only while the fight is paused.
	if g.scr != screenPaused && g.scr != screenReconnect {
		g.captions.Update(dt)
	}
	if c.justPressed("hitboxes") {
		g.hitboxes = !g.hitboxes
	}
	if was == screenReconnect && g.scr == screenFight {
		return
	}
	switch g.scr {
	case screenTitle:
		g.titleStep()
	case screenFight:
		if c.justPressed("pause") || c.playerJustPressed(0, "start") || c.playerJustPressed(1, "start") {
			g.pause(true)
			return
		}
		g.fightStep()
	case screenPaused:
		switch {
		case c.justPressed(actionSettings):
			g.openSettings()
		case c.justPressed("pause") || c.playerJustPressed(0, "start") || c.playerJustPressed(1, "start"):
			g.pause(false)
		}
	case screenReconnect:
		for i := range 2 {
			if c.playerDisconnected(i) && c.playerJustPressed(i, "start") {
				g.continuePlayerOnKeyboard(i)
			}
		}
	case screenResult:
		switch {
		case c.playerJustPressed(0, "start"):
			g.startMatch(g.mode)
		case c.justPressed("pause"):
			g.quit()
		}
	}
}

// titleStep lets each player pick a fighter with left and right and start: the first player's start fights the CPU, the second's starts a versus match, and settings opens the settings. On the first launch, it closes the accessibility prompt over the title screen instead.
func (g *fightingGame) titleStep() {
	if g.firstLaunchStep() {
		return
	}
	c := g.controls
	if c.justPressed(actionSettings) {
		g.openSettings()
		return
	}
	for i := range 2 {
		switch {
		case c.playerJustPressed(i, "left"):
			g.cycle(i, -1)
		case c.playerJustPressed(i, "right"):
			g.cycle(i, 1)
		}
	}
	switch {
	case c.playerJustPressed(0, "start"):
		g.startMatch(modeCPU)
	case c.playerJustPressed(1, "start"):
		g.startMatch(modeVersus)
	}
}

// fightStep feeds the players' input to the match and reacts to what happened.
func (g *fightingGame) fightStep() {
	m := g.m
	split := g.mode == modeVersus
	var in [2]control
	in[0] = read(m.players[0], g.controls.source(0, split))
	if g.cpu != nil {
		in[1] = g.cpu.control(m, m.players[1])
	} else {
		in[1] = read(m.players[1], g.controls.source(1, split))
	}
	g.handle(m.step(in))
	if g.bannerLeft > 0 {
		g.bannerLeft--
	}
	for i := range g.comboLeft {
		if g.comboLeft[i] > 0 {
			g.comboLeft[i]--
		}
	}
	g.syncHUD()
}

// handle plays the sounds of a step's events, shows their captions and puts their banners up.
func (g *fightingGame) handle(events []event) {
	for _, e := range events {
		if s := g.sounds[e.kind]; s != nil {
			s.Play(audio.Voice{Volume: 0.8})
		}
		g.showCaption(e.kind)
		switch e.kind {
		case evRound:
			g.showBanner(fmt.Sprintf("Round %d", g.m.round), g.roster.file.Rules.IntroSteps)
		case evFight:
			g.showBanner("Fight!", 40)
		case evCombo:
			g.comboName[e.player] = comboTitle(e.name)
			g.comboLeft[e.player] = 90
		case evKO:
			g.showBanner("K.O.", g.roster.file.Rules.OutroSteps)
		case evTimeUp:
			g.showBanner("Time", g.roster.file.Rules.OutroSteps)
		case evMatchOver:
			g.result.Set(g.resultText(e.player))
			g.setScreen(screenResult)
			g.controls.setDisconnectPolicy(g.disconnectPolicy(false))
			g.syncDisconnected()
		}
	}
}

// showBanner shows text across the middle of the screen for steps.
func (g *fightingGame) showBanner(text string, steps int) {
	g.banner, g.bannerLeft = text, steps
}

// comboTitle turns a move set combo's name, such as "squall", into the caption the HUD shows.
func comboTitle(name string) string {
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "_", " ")
}

// resultText says who won the match.
func (g *fightingGame) resultText(winner int) string {
	switch {
	case winner < 0:
		return "Draw"
	case g.mode == modeCPU && winner == 0:
		return "You win"
	case g.mode == modeCPU:
		return "You lose"
	}
	return fmt.Sprintf("Player %d wins", winner+1)
}

// syncHUD sets the HUD's signal when what it shows changed.
func (g *fightingGame) syncHUD() {
	var h hudState
	if m := g.m; m != nil {
		for i, p := range m.players {
			h.health[i] = float32(p.health) / float32(p.fighter.def.Health)
			h.wins[i] = p.wins
			if p.combo >= 2 {
				h.hits[i] = p.combo
			}
			if g.comboLeft[i] > 0 {
				h.combo[i] = g.comboName[i]
			}
		}
		h.seconds = m.seconds()
		if g.bannerLeft > 0 {
			h.banner = g.banner
		}
	}
	if h != g.hud.GetUntracked() {
		g.hud.Set(h)
	}
}
