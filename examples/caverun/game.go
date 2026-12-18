package main

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/hostbridge"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sessionstats"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

type gamePhase uint8

const (
	phaseTitle gamePhase = iota
	phasePlaying
	phaseVictory
	phaseGameOver
)

const (
	soundGroupSFX   = "sfx"
	soundGroupMusic = "music"

	sceneFadeDuration = 200 * time.Millisecond
)

// Action names bound by bindControls. left, right and jump drive the explorer; the rest drive the menus.
const (
	actionLeft     = "left"
	actionRight    = "right"
	actionJump     = "jump"
	actionMove     = "move"
	actionConfirm  = "confirm"
	actionPause    = "pause"
	actionRestart  = "restart"
	actionSwarm    = "swarm"
	actionSettings = "settings"
)

// stickDeadZone is the left stick deflection below which the explorer stands still.
const stickDeadZone = 0.3

type touchVisualState struct {
	visible bool
	alpha   float32
	dpad    input.DPadDirection
	jump    bool
}

type caveRun struct {
	cx       *core.Scope
	env      *core.Env
	assets   *gameAssets
	viewport screen.Viewport
	// viewSize is the game view's laid-out size, which the game canvas's resolution follows.
	viewSize *core.Signal[core.Size]
	gameRef  core.Ref

	loop gameloop.Loop
	// host is the embedding page's pause, mute, loading and gameplay bridge; it does nothing on targets without a host.
	host *hostbridge.Bridge
	// debug is the development overlay and console, F3 toggles it and release builds compile it out.
	debug       *gamedebug.Overlay
	drawCounter gamedebug.DrawCounter
	scenes      *scene.Manager
	actions     *input.Actions
	// touch is the on-screen d-pad and jump button, which drive the same left, right and jump actions as the keyboard and controllers.
	touch *input.TouchControls
	level *levelState

	// Audio mixer, effects, and music track.
	mixer       *sound.Mixer
	music       *sound.Music
	fxJump      *sound.Effect
	fxGem       *sound.Effect
	fxHurt      *sound.Effect
	fxWin       *sound.Effect
	savedMaster float32

	// Interpolation alpha for the current draw frame.
	alpha float64

	// Reactive signals consumed by the native HUD & menus.
	phase       *core.Signal[gamePhase]
	paused      *core.Signal[bool]
	levelLoaded *core.Signal[bool]
	levelErr    *core.Signal[error]
	pendingPlay bool
	hearts      *core.Signal[int]
	gems        *core.Signal[int]
	totalGems   *core.Signal[int]
	score       *core.Signal[int]
	frameTick   *core.Signal[int]
	touchState  *core.Signal[touchVisualState]
	touchDraws  int
	// Session records release-safe frame and runtime metrics for this play session.
	Session *sessionstats.Recorder
	// swarm is whether the 1000-firefly stress swarm is on; it stays on across restarts. sprites is how many sprites the level draws.
	swarm   *core.Signal[bool]
	sprites *core.Signal[int]

	// Ready settings menu and persisted player settings.
	settingsStore *save.DefaultSettingsStore
	settingsMenu  *gameui.SettingsMenu
	settingsOpen  *core.Signal[bool]
	settingsTick  *core.Signal[int]
	settingsRef   core.Ref
	video         *screen.Video
	quality       *quality.Selector
	catalog       *l10n.Catalog
	localizer     *l10n.Localizer
	locale        *core.Signal[string]
	assist        *a11y.Assist
	captions      *a11y.CaptionTrack
	a11y          save.AccessibilitySettings
	resolution    string
	reduceFlashes bool

	// mods hosts optional desktop script mods (compiled out on web/mobile).
	mods *modHost
}

func newCaveRun(cx *core.Scope) (*caveRun, error) {
	assets, err := loadTitleAssets(cx)
	if err != nil {
		return nil, err
	}

	g := &caveRun{
		cx:           cx,
		env:          cx.Env(),
		assets:       assets,
		viewport:     gameViewport,
		scenes:       scene.NewManager(cx),
		actions:      input.NewActions(),
		mixer:        sound.NewMixer(cx, "caverun.sound"),
		savedMaster:  1,
		phase:        core.NewSignal(cx, phaseTitle),
		paused:       core.NewSignal(cx, false),
		levelLoaded:  core.NewSignal(cx, false),
		levelErr:     core.NewSignalFunc[error](cx, nil, func(a, b error) bool { return a == nil && b == nil }),
		hearts:       core.NewSignal(cx, maxHearts),
		gems:         core.NewSignal(cx, 0),
		totalGems:    core.NewSignal(cx, 0),
		score:        core.NewSignal(cx, 0),
		frameTick:    core.NewSignal(cx, 0),
		touchState:   core.NewSignal(cx, touchVisualState{}),
		viewSize:     core.NewSignal(cx, core.Size{}),
		Session:      sessionstats.New(time.Second / 60),
		swarm:        core.NewSignal(cx, false),
		sprites:      core.NewSignal(cx, 0),
		settingsOpen: core.NewSignal(cx, false),
		settingsTick: core.NewSignal(cx, 0),
		locale:       core.NewSignal(cx, ""),
	}

	gameProject.ConfigureMixer(g.mixer)
	g.music = g.mixer.Music(soundGroupMusic)
	g.music.Loop = true
	g.loadAudio(cx)

	// Map view pointer coordinates into 320x180 virtual canvas coordinates.
	g.actions.MapPoint = func(p core.Point) (core.Point, bool) {
		size := g.currentViewSize()
		return g.effectiveViewport(size).ViewToGame(size, p)
	}
	bindControls(g.actions)
	touch, err := input.NewTouchControls(cx, touchLayout)
	if err != nil {
		return nil, err
	}
	touch.BindActions(g.actions)
	touch.Haptics = input.NewHaptics(cx)
	g.touch = touch
	// Keys count wherever the keyboard focus is, such as on a HUD button, and every connected controller drives the explorer.
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)

	// Fixed-step 60 Hz game loop driving updates and triggering Canvas redraws.
	g.loop = gameloop.Loop{
		Rate: 60,
		FrameTime: func(dt time.Duration) {
			if !g.paused.Get() {
				g.Session.Observe(dt)
			}
		},
		Update: g.update,
		Draw:   g.onLoopDraw,
	}
	// The development overlay times the loop, toggles with F3, shows automatic draw/break counts, and with a wrapped loop binds pause, step and time scale keys and the matching console commands. Release builds compile all of it out.
	debugConsole := gamedebug.NewConsole()
	g.debug = gamedebug.New(gamedebug.Options{
		Console:     debugConsole,
		DrawCounter: &g.drawCounter,
	})
	g.debug.WrapLoop(&g.loop)
	g.host = hostbridge.Attach(cx, &g.loop, g.mixer)

	g.initSettings(cx)
	g.captions = a11y.NewCaptionTrack(cx)
	a11y.BindSoundCaptions(g.mixer, g.captions, a11y.SoundCaptionOptions{
		Localizer: g.localizer,
	})
	g.initMods(cx)

	// Show the title screen immediately using the embedded title font, and
	// stream the level group from resources/ in the background.
	g.scenes.Switch(g.titleController(), nil)
	if g.assets.mgr != nil {
		g.host.WatchGroup(g.assets.mgr.Group("level1"))
	}
	g.assets.loadLevelGroup(func(err error) {
		if err != nil {
			g.levelErr.Set(err)
			return
		}
		if err := g.resetLevel(); err != nil {
			g.levelErr.Set(err)
			return
		}
		g.levelLoaded.Set(true)
		if g.pendingPlay {
			g.pendingPlay = false
			g.startGame()
		}
	})

	g.loop.Run(cx)

	return g, nil
}

func (g *caveRun) loadAudio(_ *core.Scope) {
	loadFX := func(src audio.Source, cap sound.Caption, dest **sound.Effect) {
		g.assets.mgr.LoadSound(src, func(s *audio.Sound, err error) {
			if err != nil || s == nil {
				return
			}
			eff := g.mixer.Effect(s, soundGroupSFX, 4)
			eff.Caption = cap
			*dest = eff
		})
	}
	loadFX(g.assets.sfxJump, sound.Caption{Key: "sfx.jump", Kind: sound.CaptionSFX, MinInterval: 200 * time.Millisecond}, &g.fxJump)
	loadFX(g.assets.sfxGem, sound.Caption{Key: "sfx.gem", Kind: sound.CaptionSFX, MinInterval: 150 * time.Millisecond}, &g.fxGem)
	loadFX(g.assets.sfxHurt, sound.Caption{Key: "sfx.hurt", Kind: sound.CaptionImportant, MinInterval: 250 * time.Millisecond}, &g.fxHurt)
	loadFX(g.assets.sfxWin, sound.Caption{Key: "sfx.win", Kind: sound.CaptionImportant}, &g.fxWin)
}

func (g *caveRun) playFX(fx *sound.Effect) {
	if fx != nil {
		fx.Play(audio.Voice{Volume: 1, Rate: 1})
	}
}

func (g *caveRun) listener2D() sound.Listener2D {
	if g.level == nil {
		return sound.Listener2D{}
	}
	return sound.Listener2D{
		Position: math2d.V2(g.level.cam.X, g.level.cam.Y),
		Near:     32,
		Far:      260,
		PanWidth: virtualWidth / 2,
	}
}

func (g *caveRun) playFXAt(fx *sound.Effect, pos math2d.Vec2) {
	if fx == nil {
		return
	}
	if g.level == nil {
		fx.Play(audio.Voice{Volume: 1, Rate: 1})
		return
	}
	fx.PlayAt(g.listener2D(), pos, audio.Voice{Volume: 1, Rate: 1})
}

func (g *caveRun) playerWorldPos() math2d.Vec2 {
	if g.level == nil || g.level.playerBody == nil {
		return math2d.Vec2{}
	}
	pb := g.level.playerBody.Bounds()
	return math2d.V2(pb.X+playerBoxW/2, pb.Y+playerBoxH/2)
}

func (g *caveRun) currentViewSize() core.Size {
	if size := g.viewSize.Get(); size.Width > 0 && size.Height > 0 {
		return size
	}
	if g.env != nil {
		return g.env.Window()
	}
	return core.Size{Width: core.Points(virtualWidth), Height: core.Points(virtualHeight)}
}

func (g *caveRun) resetLevel() error {
	lvl, err := newLevelState(g.assets, levelCallbacks{
		onJump: func() {
			g.playFXAt(g.fxJump, g.playerWorldPos())
			var px, py float64
			if g.level != nil && g.level.playerBody != nil {
				pb := g.level.playerBody.Bounds()
				px = float64(pb.X)
				py = float64(pb.Y)
			}
			g.emitModEvent("jump", map[string]any{"x": px, "y": py})
		},
		onGem: func(value int) {
			g.playFXAt(g.fxGem, g.playerWorldPos())
			g.syncHUD()
			gems, score := 0, 0
			if g.level != nil {
				gems = g.level.gemsCollected
				score = g.level.score
			}
			g.emitModEvent("gem_collected", map[string]any{
				"value": value,
				"gems":  gems,
				"score": score,
			})
		},
		onHurt: func(hearts int) {
			g.playFXAt(g.fxHurt, g.playerWorldPos())
			g.syncHUD()
			g.emitModEvent("player_hurt", map[string]any{"hearts": hearts})
		},
		onWin: func(score, gems, hearts int) {
			g.playFX(g.fxWin)
			g.syncHUD()
			g.emitModEvent("level_victory", map[string]any{
				"score":  score,
				"gems":   gems,
				"hearts": hearts,
			})
			g.music.Stop(300 * time.Millisecond)
			g.phase.Set(phaseVictory)
			g.host.GameplayStopped()
			g.paused.Set(false)
			g.loop.Immersive = false
			g.clearHeldInputs()
			g.scenes.Switch(g.victoryController(), scene.Fade(sceneFadeDuration, core.RGB(0x0b0d17)))
		},
		onLose: func(score, gems int) {
			g.syncHUD()
			g.emitModEvent("game_over", map[string]any{
				"score": score,
				"gems":  gems,
			})
			g.music.Stop(250 * time.Millisecond)
			g.phase.Set(phaseGameOver)
			g.host.GameplayStopped()
			g.paused.Set(false)
			g.loop.Immersive = false
			g.clearHeldInputs()
			g.scenes.Switch(g.gameOverController(), scene.Fade(sceneFadeDuration, core.RGB(0x1a0810)))
		},
	})
	if err != nil {
		return err
	}
	lvl.setSwarm(g.swarm.GetUntracked())
	lvl.setDrawCounter(&g.drawCounter)
	g.level = lvl
	g.syncLevelAccessibility()
	g.syncHUD()
	return nil
}

func (g *caveRun) syncHUD() {
	if g.level == nil {
		return
	}
	g.hearts.Set(g.level.hearts)
	g.gems.Set(g.level.gemsCollected)
	g.totalGems.Set(len(g.level.gems))
	g.score.Set(g.level.score)
	g.sprites.Set(g.level.spriteCount())
}

// toggleSwarm turns the 1000-firefly stress swarm on or off.
func (g *caveRun) toggleSwarm() {
	on := !g.swarm.GetUntracked()
	g.swarm.Set(on)
	if g.level != nil {
		g.level.setSwarm(on)
	}
	g.syncHUD()
}

func (g *caveRun) clearHeldInputs() {
	// Reset also releases the touch controls, which are bound to the actions.
	g.actions.Reset()
	// Play starts, resumes or pauses here, and the controls are drawn only during play, so they return at full opacity rather than faded by the time spent on a menu.
	g.touch.Wake()
}

func (g *caveRun) startGame() {
	if !g.levelLoaded.GetUntracked() {
		g.pendingPlay = true
		return
	}
	if err := g.resetLevel(); err != nil {
		return
	}
	g.clearHeldInputs()
	g.paused.Set(false)
	g.loop.Immersive = true
	g.phase.Set(phasePlaying)
	g.host.GameplayStarted()
	g.scenes.Switch(g.playingController(), scene.Fade(sceneFadeDuration, core.RGB(0x0b0d17)))
	g.music.Play(g.assets.musicCave, 300*time.Millisecond)
	g.gameRef.Focus()
}

func (g *caveRun) restartGame() {
	if err := g.resetLevel(); err != nil {
		return
	}
	g.clearHeldInputs()
	g.paused.Set(false)
	g.loop.Immersive = true
	g.phase.Set(phasePlaying)
	g.host.GameplayStarted()
	g.scenes.Switch(g.playingController(), scene.Fade(sceneFadeDuration, core.RGB(0x0b0d17)))
	g.music.Play(g.assets.musicCave, 200*time.Millisecond)
	g.gameRef.Focus()
}

func (g *caveRun) pauseGame() {
	if g.phase.Get() != phasePlaying || g.paused.Get() {
		return
	}
	g.paused.Set(true)
	g.loop.Immersive = false
	g.host.GameplayStopped()
	g.clearHeldInputs()
	g.music.Stop(150 * time.Millisecond)
}

func (g *caveRun) resumeGame() {
	if g.phase.Get() != phasePlaying || !g.paused.Get() {
		return
	}
	g.paused.Set(false)
	g.host.GameplayStarted()
	g.clearHeldInputs()
	g.music.Play(g.assets.musicCave, 150*time.Millisecond)
	g.gameRef.Focus()
}

func (g *caveRun) togglePause() {
	if g.paused.Get() {
		g.resumeGame()
	} else {
		g.pauseGame()
	}
}

func (g *caveRun) isMuted() bool {
	return g.mixer.Master() <= 0
}

func (g *caveRun) toggleMute() {
	cur := g.mixer.Master()
	if cur > 0 {
		g.savedMaster = cur
		_ = g.mixer.SetMaster(0)
	} else {
		restore := g.savedMaster
		if restore <= 0 {
			restore = 1
		}
		_ = g.mixer.SetMaster(restore)
	}
}

// bindControls binds Cave Run's actions as game.yaml's input map declares them, and to the keyboard and game controllers, which game.yaml cannot bind. Touch drives the same actions through the on-screen controls in controls.touch.yaml, the game's one touch and pointer path.
func bindControls(a *input.Actions) {
	gameProject.BindInput(a)
	a.Bind(actionLeft, append(a.Bindings(actionLeft),
		input.Key("a"), input.Key("left"),
		input.GamepadButton(gamepad.ButtonDPadLeft),
	)...)
	a.Bind(actionRight, append(a.Bindings(actionRight),
		input.Key("d"), input.Key("right"),
		input.GamepadButton(gamepad.ButtonDPadRight),
	)...)
	a.Bind(actionJump, append(a.Bindings(actionJump),
		input.Key("space"), input.Key("w"), input.Key("up"), input.Key("z"),
		input.GamepadButton(gamepad.ButtonSouth),
	)...)
	a.BindGamepadAxis(actionMove, gamepad.AxisLeftX, input.GamepadAxisOptions{DeadZone: stickDeadZone, Axial: true})

	a.Bind(actionConfirm, input.Key("enter"), input.GamepadButton(gamepad.ButtonStart))
	a.Bind(actionPause, input.Key("escape"), input.Key("p"), input.GamepadButton(gamepad.ButtonStart))
	a.Bind(actionRestart, input.Key("r"), input.GamepadButton(gamepad.ButtonBack))
	a.Bind(actionSwarm, input.Key("f"), input.GamepadButton(gamepad.ButtonNorth))
	a.Bind(actionSettings, input.GamepadButton(gamepad.ButtonWest))
}

// handleMenuActions acts on the step's menu actions: start from the title, pause, restart, toggle the firefly swarm, open settings, and play again from an end screen.
func (g *caveRun) handleMenuActions() {
	a := g.actions
	switch g.phase.Get() {
	case phaseTitle:
		switch {
		case a.JustPressed(actionSettings):
			g.openSettings()
		case a.JustPressed(actionConfirm) || a.JustPressed(actionJump):
			g.startGame()
		case a.JustPressed(actionSwarm):
			g.toggleSwarm()
		}
	case phasePlaying:
		switch {
		case g.paused.Get() && a.JustPressed(actionSettings):
			g.openSettings()
		case a.JustPressed(actionRestart):
			g.restartGame()
		case a.JustPressed(actionPause):
			g.togglePause()
		case a.JustPressed(actionSwarm):
			g.toggleSwarm()
		}
	case phaseVictory, phaseGameOver:
		if a.JustPressed(actionConfirm) || a.JustPressed(actionRestart) {
			g.restartGame()
		}
	}
}

// sampleInput reads the step's actions, from the keyboard, controllers and touch controls alike, into the explorer's input.
func (g *caveRun) sampleInput() stepInput {
	a := g.actions
	return stepInput{
		moveAxis:     float32(a.Axis(actionMove)),
		jumpPressed:  a.JustPressed(actionJump),
		jumpHeld:     a.Pressed(actionJump),
		jumpReleased: a.JustReleased(actionJump),
	}
}

// update runs one fixed step: it samples input once, acts on the menu actions, and advances the current scene.
func (g *caveRun) update(dt time.Duration) {
	defer g.syncImmersive()
	g.actions.Step()
	g.touch.Update(dt)
	if g.settingsOpen.Get() {
		if g.settingsMenu != nil && g.settingsMenu.StepGamepad(g.actions.Gamepads()) {
			g.bumpSettingsTick()
		}
		return
	}
	g.handleMenuActions()
	g.scenes.Update(dt)
	if g.captions != nil && !g.paused.Get() {
		g.captions.Update(dt)
	}
	g.stepMods(dt)
}

// syncImmersive keeps the phone system bars hidden only during active play.
// Menus, pause and the end screens leave them visible for their controls.
func (g *caveRun) syncImmersive() {
	g.loop.Immersive = g.phase.Get() == phasePlaying && !g.paused.Get() && !g.settingsOpen.Get()
}

func (g *caveRun) currentTouchVisual() touchVisualState {
	if g.touch == nil {
		return touchVisualState{}
	}
	var dpad input.DPadDirection
	if p := g.touch.DPad("move"); p != nil {
		dpad = p.Direction()
	}
	var jump bool
	if b := g.touch.Button("jump"); b != nil {
		jump = b.Held() || b.Pressed()
	}
	return touchVisualState{
		visible: g.touch.Visible(),
		alpha:   g.touch.Alpha(),
		dpad:    dpad,
		jump:    jump,
	}
}

func (g *caveRun) onLoopDraw(alpha float64) {
	g.alpha = alpha
	g.frameTick.Update(func(n int) int { return n + 1 })
	g.touchState.Set(g.currentTouchVisual())
}

// effectiveViewport returns the viewport used to render and hit-test a view of size. On touch-first devices (phones or coarse pointers) or whenever whole-integer scaling would drop below 2x (such as a landscape phone browser whose height is under 360 pt), it relaxes IntegerScale to fractional ModeFit so the playfield fills the view height instead of shrinking to 1x; drawCanvas disables image smoothing so pixel art stays crisp.
func (g *caveRun) effectiveViewport(size core.Size) screen.Viewport {
	vp := g.viewport
	if !vp.IntegerScale || vp.Width <= 0 || vp.Height <= 0 || size.Width <= 0 || size.Height <= 0 {
		return vp
	}
	touchFirst := g.env != nil && (g.env.Idiom() == core.IdiomPhone || g.env.Pointer() == core.PointerCoarse)
	sx := float64(size.Width) / float64(vp.Width)
	sy := float64(size.Height) / float64(vp.Height)
	if touchFirst || min(sx, sy) < 2 {
		vp.IntegerScale = false
	}
	return vp
}

func (g *caveRun) drawCanvas(d *core.Drawing, size core.Size) {
	// Subscribe canvas redraws to the fixed-step game loop frames.
	_ = g.frameTick.Get()
	g.drawCounter.Reset()
	vp := g.effectiveViewport(size)
	vp.Draw(d, size, func(d *core.Drawing, vsize core.Size) {
		// Nearest-neighbor sampling keeps pixel-art tiles, sprites and bitmap text sharp at both integer and fractional scales, and avoids atlas edge bleeding.
		d.SetImageSmoothing(false)
		// Clear background to deep cave indigo.
		d.SetFillColor(core.RGB(0x131628)).FillRect(0, 0, float32(vsize.Width), float32(vsize.Height))
		g.scenes.Draw(d, vsize, g.alpha)
	})
}

// canvasPixelsPerGamePixel is how many canvas pixels per side the game canvas draws each virtual pixel with. One would do for the tiles and sprites, which snap to whole virtual pixels; two keeps what does not, such as particles, and evens out the uneven pixels a phone's fractional scale stretches them to.
const canvasPixelsPerGamePixel = 2

// canvasResolution is the game canvas's ResolutionScale: the fraction of the screen's density that draws canvasPixelsPerGamePixel canvas pixels per virtual pixel at the viewport's scale, or 1 where the screen has no more pixels than that. The scene is pixel art sampled to the nearest pixel, so drawing fewer pixels and stretching them to the screen with nearest sampling shows the same picture while filling a fraction of the pixels; filling them is what costs the most on NSGo's Apple backends, which draw the canvas on the CPU.
func (g *caveRun) canvasResolution() float32 {
	ratio := g.env.PixelRatio()
	size := g.currentViewSize()
	pl := g.effectiveViewport(size).Layout(size)
	pixels := max(pl.ScaleX, pl.ScaleY) * ratio
	if pixels <= canvasPixelsPerGamePixel {
		return 1
	}
	return canvasPixelsPerGamePixel / pixels
}

// drawTouchControls draws the on-screen controls in the view's points, over the letterbox, while the game is played. They have a canvas of their own at the screen's density, as they are vector shapes that the game canvas's reduced resolution would make blocky.
func (g *caveRun) drawTouchControls(d *core.Drawing, size core.Size) {
	// Subscribe only to visual touch state so the full-density overlay canvas does not re-rasterize or rebuild accessibility nodes on idle frames (see https://github.com/nsgo-dev/nsgo/issues/3319).
	_ = g.touchState.Get()
	_ = g.viewSize.Get()
	g.touchDraws++
	g.touch.Resize(size, g.env.SafeArea())
	if g.phase.Get() == phasePlaying && !g.paused.Get() {
		g.touch.Draw(d)
	}
}

func (g *caveRun) titleController() *scene.Controller {
	return &scene.Controller{
		Update: func(dt time.Duration) {
			if g.level != nil {
				g.level.updateDemo(dt)
			}
		},
		Draw: func(d *core.Drawing, alpha float64) {
			if g.level != nil {
				g.level.draw(d, alpha, g.viewport)
			}
			// Render retro bitmap-font title banner directly on the virtual canvas.
			if g.assets.font != nil {
				g.assets.font.Draw(d, "CAVE RUN", virtualWidth/2, 20, text.Options{
					Align: text.AlignCenter,
					Scale: 2,
				})
			}
		},
	}
}

func (g *caveRun) playingController() *scene.Controller {
	return &scene.Controller{
		Update: func(dt time.Duration) {
			if g.paused.Get() || g.level == nil {
				return
			}
			stepDT := dt
			if speed := g.a11y.GameSpeed; speed > 0 && speed != 1.0 {
				stepDT = time.Duration(float64(dt) * speed)
			}
			g.level.update(stepDT, g.sampleInput())
		},
		Draw: func(d *core.Drawing, alpha float64) {
			if g.level != nil {
				g.level.draw(d, alpha, g.viewport)
			}
		},
	}
}

func (g *caveRun) victoryController() *scene.Controller {
	return &scene.Controller{
		Update: func(dt time.Duration) {
			if g.level != nil {
				g.level.updateEffects(dt)
			}
		},
		Draw: func(d *core.Drawing, alpha float64) {
			if g.level != nil {
				g.level.draw(d, alpha, g.viewport)
			}
			if g.assets.font != nil {
				g.assets.font.Draw(d, "CLEAR!", virtualWidth/2, 22, text.Options{
					Align: text.AlignCenter,
					Scale: 2,
				})
			}
		},
	}
}

func (g *caveRun) gameOverController() *scene.Controller {
	return &scene.Controller{
		Update: func(dt time.Duration) {
			if g.level != nil {
				g.level.updateEffects(dt)
			}
		},
		Draw: func(d *core.Drawing, alpha float64) {
			if g.level != nil {
				g.level.draw(d, alpha, g.viewport)
			}
			if g.assets.font != nil {
				g.assets.font.Draw(d, "GAME OVER", virtualWidth/2, 22, text.Options{
					Align: text.AlignCenter,
					Scale: 2,
				})
			}
		},
	}
}
