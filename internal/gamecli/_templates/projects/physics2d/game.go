package main

import (
	"cmp"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// The actions game.yaml binds to keys and controller buttons.
const (
	actionLeft     = "left"
	actionRight    = "right"
	actionUp       = "up"
	actionDown     = "down"
	actionLaunch   = "launch"
	actionRestart  = "restart"
	actionBack     = "back"
	actionPause    = "pause"
	actionSettings = "settings"
	captionTime    = 2 * time.Second
	// axisMoveX and axisMoveY are the left stick, which game.yaml gives a dead zone of half its travel so a push reads as one direction.
	axisMoveX = "moveX"
	axisMoveY = "moveY"
)

const (
	// repeatDelay is how many steps an aim key is held before it repeats, and repeatEvery how many steps apart it then repeats.
	repeatDelay = 18
	repeatEvery = 2
	// levelColumns is how many levels a row of the level select holds: one pack a row.
	levelColumns = 6
	// minPull is the shortest pull, as a share of the slingshot's stretch, that launches on release; a shorter one lets go of the pouch.
	minPull = 0.2
	// resultDelay is how many steps the stage keeps moving after a level ends before the result shows.
	resultDelay = 45
	// burstTime is how long a broken piece's burst shows.
	burstTime = 450 * time.Millisecond
	// previewDots is the most dots the trajectory preview draws.
	previewDots = 26
	// wakeSteps is how many steps the loop keeps stepping after input before it may idle, so each press and release that follows reaches a step of its own rather than waiting a frame for the loop to wake.
	wakeSteps = 60
)

// toppleScreen is which of the game's two screens shows.
type toppleScreen uint8

const (
	screenLevels toppleScreen = iota
	screenPlay
)

// hudState is what the native controls show about the level being played.
type hudState struct {
	Launches, LaunchesLeft int
	Targets, TargetsLeft   int
	Score                  int
	Aim                    Aim
	Status                 Status
	Stars                  int
	ResultShowing          bool
}

// burst is a Burst the view draws for burstTime.
type burst struct {
	Burst
	age time.Duration
}

// aimKey is one of the four aim adjustments, with the steps its key or stick has been held.
type aimKey struct {
	action string
	held   int
}

// toppleGame is the whole game: the levels and the player's progress, the level being played, the aim, and what the stage draws between steps.
type toppleGame struct {
	cx       *core.Scope
	levels   *LevelFile
	tuning   *Tuning
	actions  *input.Actions
	tweens   tween.Group
	store    *progressStore
	progress Progress
	text     func(key string, args ...l10n.Arg) string
	loop     *gameloop.Loop
	// awake counts down the steps left before the loop may idle after the last input.
	awake int

	level int
	sim   *Sim
	aim   Aim
	keys  [4]aimKey
	// stickDir is the level select direction the left stick was last pushed in, so holding it moves once.
	stickDir [2]int

	// dragging is set while a finger, or the mouse, which the desktops report as finger 0, holds the pouch.
	dragging bool
	dragID   int
	// pullShort is set while the drag is too short to launch.
	pullShort bool
	// pendingLaunch is a launch a released drag asked for, made on the next step.
	pendingLaunch bool
	// viewSize is the stage view's size, which touches are mapped through.
	viewSize core.Size

	bursts []burst
	// endSteps counts the steps since the level was won or lost; ended is set once it is.
	ended    bool
	endSteps int
	// shownScore and starScale are the result's score count-up and its stars' pop-in.
	shownScore float32
	starScale  [3]float32

	screen          *core.Signal[toppleScreen]
	paused          *core.Signal[bool]
	cursor          *core.Signal[int]
	hud             *core.Signal[hudState]
	saved           *core.Signal[int]
	frame           *core.Signal[uint64]
	saveNotice      *core.Signal[saveNotice]
	locale          *core.Signal[string]
	creditsView     *core.Signal[gameui.CreditsOverlayView]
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

func (g *toppleGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// Root is the game's root NSGo component: the level select, or a level on a full-screen Canvas driven by a fixed-step gameloop.Loop with native controls above it.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	return newToppleGame(cx).view()
}

func newToppleGame(cx *core.Scope) *toppleGame {
	desktop.SetTitle(cx, Project.Title())
	// The slingshot sits left of the stage and the targets right of it: a phone turns sideways while the game runs.
	cx.RequestOrientation(core.OrientationLandscape)
	locale := core.NewSignal(cx, l10n.TemplateLocale(cx.Env().Locale(), []string{"en", "zh"}))
	g := &toppleGame{
		cx:          cx,
		levels:      Levels,
		tuning:      Physics,
		actions:     input.NewActions(),
		store:       newProgressStore(cx.Storage()),
		locale:      locale,
		text:        func(key string, args ...l10n.Arg) string { return gameStrings.T(locale.Get(), key, args...) },
		aim:         defaultAim,
		screen:      core.NewSignal(cx, screenLevels),
		paused:      core.NewSignal(cx, false),
		cursor:      core.NewSignal(cx, 0),
		hud:         core.NewSignal(cx, hudState{}),
		saved:       core.NewSignal(cx, 0),
		frame:       core.NewSignal(cx, uint64(0)),
		saveNotice:  core.NewSignal(cx, saveNotice{}),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	for i, a := range []string{actionUp, actionDown, actionLeft, actionRight} {
		g.keys[i].action = a
	}
	var err error
	g.progress, err = g.store.Load()
	g.saveNotice.Set(progressNotice(err, true))
	g.cursor.Set(g.firstUnwon())

	// The loop steps only while something moves or a key is held, and input wakes it, so a resting stage, the result and the level select neither redraw nor keep a phone's screen awake.
	g.loop = &gameloop.Loop{
		Rate:     g.tuning.World.StepRate,
		OnDemand: true,
		Idle:     g.idle,
		Update:   g.update,
		Draw:     func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.actions.Wake = g.wake
	Project.BindInput(g.actions)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.initSettings(cx)
	g.loop.Run(cx)
	return g
}

// wake steps the loop on the next frame and keeps it stepping for wakeSteps, after input or a change made outside a step.
func (g *toppleGame) wake() {
	g.awake = wakeSteps
	g.loop.MarkDirty()
}

// idle reports whether nothing needs a step: no input came for wakeSteps, and the level select shows, or a level whose stage rests with no drag, launch, effect or held aim key under way and its result, if it ends, already showing.
func (g *toppleGame) idle() bool {
	if g.awake > 0 || len(g.captions.Active()) > 0 {
		return false
	}
	if g.screen.GetUntracked() == screenLevels {
		return true
	}
	if g.sim == nil || !g.sim.Resting() || g.dragging || g.pendingLaunch || g.tweens.Len() > 0 || len(g.bursts) > 0 {
		return false
	}
	if g.ended && g.endSteps < resultDelay {
		return false
	}
	for _, k := range g.keys {
		if k.held > 0 {
			return false
		}
	}
	return true
}

// defaultAim is the aim a level starts with.
var defaultAim = Aim{Angle: 35, Power: 80}

// firstUnwon returns the index of the first level not yet won, or the last level when all are.
func (g *toppleGame) firstUnwon() int {
	for i, l := range g.levels.Levels {
		if g.progress.Stars[l.ID] == 0 {
			return i
		}
	}
	return len(g.levels.Levels) - 1
}

// update is one fixed step: read the input, act on it, step the world and advance the effects.
func (g *toppleGame) update(dt time.Duration) {
	g.awake = max(g.awake-1, 0)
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
		case g.actions.JustPressed(actionLaunch), g.actions.JustPressed(actionPause):
			g.completeFirstLaunch()
		}
		return
	}
	if g.screen.Get() == screenPlay && !g.hud.GetUntracked().ResultShowing && g.actions.JustPressed(actionPause) {
		g.setPaused(!g.paused.GetUntracked())
		return
	}
	if g.paused.GetUntracked() {
		switch {
		case g.actions.JustPressed(actionBack):
			g.setPaused(false)
		case g.actions.JustPressed(actionSettings):
			g.openSettings()
		}
		return
	}
	if g.actions.JustPressed(actionSettings) {
		g.openSettings()
		return
	}
	g.captions.Update(dt)
	switch g.screen.Get() {
	case screenLevels:
		g.levelsInput()
	case screenPlay:
		g.playInput()
		if g.screen.GetUntracked() == screenPlay {
			g.stepWorld()
		}
	}
	g.tweens.Update(dt)
	kept := g.bursts[:0]
	for _, b := range g.bursts {
		if b.age += dt; b.age < burstTime {
			kept = append(kept, b)
		}
	}
	g.bursts = kept
}

func (g *toppleGame) setPaused(paused bool) {
	if g.paused.GetUntracked() == paused {
		return
	}
	g.actions.Reset()
	g.paused.Set(paused)
	g.wake()
}

// stickPush returns the direction the left stick is pushed in, -1, 0 or 1 on each axis, the stronger axis alone.
func (g *toppleGame) stickPush() (x, y int) {
	ax, ay := g.actions.Axis(axisMoveX), g.actions.Axis(axisMoveY)
	switch {
	case ax == 0 && ay == 0:
		return 0, 0
	case math.Abs(ax) >= math.Abs(ay):
		return int(math.Copysign(1, ax)), 0
	default:
		return 0, int(math.Copysign(1, ay))
	}
}

// levelsInput moves the level select's highlight and starts the highlighted level.
func (g *toppleGame) levelsInput() {
	a := g.actions
	dx, dy := 0, 0
	switch {
	case a.JustPressed(actionLeft):
		dx = -1
	case a.JustPressed(actionRight):
		dx = 1
	case a.JustPressed(actionUp):
		dy = -1
	case a.JustPressed(actionDown):
		dy = 1
	}
	sx, sy := g.stickPush()
	if [2]int{sx, sy} != g.stickDir && dx == 0 && dy == 0 {
		dx, dy = sx, sy
	}
	g.stickDir = [2]int{sx, sy}
	cur := g.cursor.Get() + dx + dy*levelColumns
	g.cursor.Set(min(max(cur, 0), len(g.levels.Levels)-1))
	if a.JustPressed(actionLaunch) {
		g.startLevel(g.cursor.Get())
	}
}

// playInput acts on the step's input while a level is played.
func (g *toppleGame) playInput() {
	a := g.actions
	switch {
	case a.JustPressed(actionBack):
		g.showLevels()
		return
	case a.JustPressed(actionRestart):
		g.restart()
		return
	}
	if g.hud.Get().ResultShowing {
		g.pendingLaunch = false
		if a.JustPressed(actionLaunch) {
			if g.sim.Status() == Won {
				g.next()
			} else {
				g.restart()
			}
		}
		return
	}
	g.adjustAim()
	if g.pendingLaunch || (a.JustPressed(actionLaunch) && !g.dragging) {
		g.pendingLaunch = false
		g.launch()
	}
}

// adjustAim turns the aim with the direction keys, the D-pad and the stick: up and down change the angle a degree, left and right the power a percent, once per press and then repeatedly while held.
func (g *toppleGame) adjustAim() {
	sx, sy := g.stickPush()
	stick := [4]bool{sy < 0, sy > 0, sx < 0, sx > 0}
	changed := false
	for i := range g.keys {
		k := &g.keys[i]
		if !g.actions.Pressed(k.action) && !stick[i] {
			k.held = 0
			continue
		}
		k.held++
		if k.held != 1 && (k.held <= repeatDelay || (k.held-repeatDelay)%repeatEvery != 0) {
			continue
		}
		switch k.action {
		case actionUp:
			g.aim.Angle++
		case actionDown:
			g.aim.Angle--
		case actionLeft:
			g.aim.Power--
		case actionRight:
			g.aim.Power++
		}
		changed = true
	}
	if changed {
		g.aim = g.aim.clamped()
		g.syncHUD()
	}
}

// launch fires at the aim, when the world is ready for it.
func (g *toppleGame) launch() {
	if g.sim.Launch(g.aim) {
		g.captions.ShowSFX("Slingshot launch", captionTime)
		g.syncHUD()
	}
}

// stepWorld steps the level's world once and handles a win or a loss.
func (g *toppleGame) stepWorld() {
	if g.sim == nil {
		return
	}
	g.sim.Step()
	for _, b := range g.sim.Bursts {
		if !g.assist.ReduceMotion() {
			g.bursts = append(g.bursts, burst{Burst: b})
		}
	}
	if g.sim.Status() != Playing {
		if !g.ended {
			g.endLevel()
		}
		g.endSteps++
		if g.endSteps == resultDelay {
			g.showResult()
		}
	}
	g.syncHUD()
}

// endLevel records a win's stars, saving them when they beat the best, as the stage finishes moving.
func (g *toppleGame) endLevel() {
	g.ended = true
	g.endSteps = 0
	g.dragging = false
	l := &g.levels.Levels[g.level]
	if g.sim.Status() == Won && g.progress.Record(l.ID, l.StarsFor(g.sim.Launched)) {
		g.saveProgress()
		g.saved.Update(func(n int) int { return n + 1 })
	}
}

// showResult shows the result card, counting the score up and popping in a win's stars.
func (g *toppleGame) showResult() {
	g.shownScore = 0
	g.starScale = [3]float32{}
	final := float32(g.sim.FinalScore())
	g.tweens.Add(tween.Float32(0, final, 800*time.Millisecond, core.EaseOut, func(v float32) { g.shownScore = v }))
	if g.sim.Status() == Won {
		stars := g.levels.Levels[g.level].StarsFor(g.sim.Launched)
		for i := range stars {
			g.tweens.Add(tween.Float32(0, 1, 300*time.Millisecond, core.EaseOut, func(v float32) { g.starScale[i] = v }).Delay(time.Duration(i) * 200 * time.Millisecond))
		}
	}
	g.syncHUD()
}

// saveProgress saves the best stars earned so far.
func (g *toppleGame) saveProgress() {
	if g.saveNotice.Get().blocked {
		return
	}
	g.saveNotice.Set(progressNotice(g.store.Save(g.progress), false))
}

// startLevel plays the level at index i from its start, if it is unlocked.
func (g *toppleGame) startLevel(i int) {
	if i < 0 || i >= len(g.levels.Levels) || !g.progress.Unlocked(g.levels.Levels, i) {
		return
	}
	g.level = i
	g.cursor.Set(i)
	g.sim = NewSim(&g.levels.Levels[i], g.tuning)
	g.aim = defaultAim
	g.dragging, g.pendingLaunch, g.pullShort = false, false, false
	g.ended, g.endSteps = false, 0
	g.bursts = g.bursts[:0]
	g.tweens.Clear()
	g.actions.Reset()
	g.syncHUD()
	g.screen.Set(screenPlay)
	g.wake()
}

// restart plays the current level again from its start.
func (g *toppleGame) restart() { g.startLevel(g.level) }

// next plays the level after the current one, or shows the level select after the last.
func (g *toppleGame) next() {
	if g.level+1 < len(g.levels.Levels) {
		g.startLevel(g.level + 1)
		return
	}
	g.showLevels()
}

// showLevels shows the level select with the current level highlighted.
func (g *toppleGame) showLevels() {
	g.tweens.Clear()
	g.dragging = false
	g.cursor.Set(g.level)
	g.actions.Reset()
	g.screen.Set(screenLevels)
	g.wake()
}

// syncHUD updates what the native controls show from the level, when it changed.
func (g *toppleGame) syncHUD() {
	s := g.sim
	l := s.Level
	st := s.Status()
	stars := 0
	if st == Won {
		stars = l.StarsFor(s.Launched)
	}
	h := hudState{
		Launches: l.Launches, LaunchesLeft: s.LaunchesLeft(),
		Targets: l.Targets(), TargetsLeft: s.TargetsLeft,
		Score:         s.Score,
		Aim:           g.aim,
		Status:        st,
		Stars:         stars,
		ResultShowing: g.ended && g.endSteps >= resultDelay,
	}
	if h != g.hud.GetUntracked() {
		g.hud.Set(h)
	}
}

// onTouch takes the pouch with a finger, or the mouse, that lands near it, aims as it moves and launches as it lifts.
func (g *toppleGame) onTouch(ev core.TouchEvent) {
	if g.screen.GetUntracked() != screenPlay || g.sim == nil {
		return
	}
	g.wake()
	for _, t := range ev.Touches {
		if !t.Changed {
			continue
		}
		p := layoutFor(g.viewSize, g.tuning).toWorld(t.Position)
		switch ev.Phase {
		case core.TouchStart:
			sl := g.tuning.Slingshot
			if !g.dragging && !g.ended && g.sim.CanLaunch() && math.Hypot(p.x-float64(sl.X), p.y-float64(sl.Y)) <= sl.GrabRadius {
				g.dragging, g.dragID = true, t.ID
				g.dragAim(p)
			}
		case core.TouchMove:
			if g.dragging && t.ID == g.dragID {
				g.dragAim(p)
			}
		case core.TouchEnd:
			if g.dragging && t.ID == g.dragID {
				g.dragAim(p)
				g.dragging = false
				g.pendingLaunch = !g.pullShort
			}
		case core.TouchCancel:
			if t.ID == g.dragID {
				g.dragging = false
			}
		}
	}
}

// dragAim aims from where the pouch is pulled to, p in the world: the launch goes the opposite way, at a power that grows with the pull up to the slingshot's stretch.
func (g *toppleGame) dragAim(p worldPoint) {
	sl := g.tuning.Slingshot
	dx, up := float64(sl.X)-p.x, p.y-float64(sl.Y)
	pull := math.Hypot(dx, up)
	g.pullShort = pull < minPull*sl.MaxPull
	g.aim = Aim{
		Angle: int(math.Round(math.Atan2(up, dx) * 180 / math.Pi)),
		Power: int(math.Round(pull / sl.MaxPull * 100)),
	}.clamped()
	g.syncHUD()
}
