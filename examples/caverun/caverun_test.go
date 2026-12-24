package main

import (
	"io/fs"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const testFrame = 16667 * time.Microsecond

func caveRunTestMediaOptions() nsgotest.Option {
	return func(a *nsgotest.App) {
		a.ImageSizes = map[string]core.Size{
			"asset:sprites.png": {Width: 128, Height: 64},
			"asset:tileset.png": {Width: 64, Height: 32},
		}
		a.AudioDurations = map[string]time.Duration{
			"asset:sfx_jump.wav":   180 * time.Millisecond,
			"asset:sfx_gem.wav":    330 * time.Millisecond,
			"asset:sfx_hurt.wav":   260 * time.Millisecond,
			"asset:sfx_win.wav":    940 * time.Millisecond,
			"asset:music_cave.wav": 6400 * time.Millisecond,
		}
	}
}

func startCaveRun(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *caveRun) {
	t.Helper()
	var g *caveRun
	baseOpts := []nsgotest.Option{nsgotest.Size(960, 540), nsgotest.ManualFrames(), caveRunTestMediaOptions()}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWithHook(cx, func(c *caveRun) { g = c })
	}, append(baseOpts, opts...)...)

	if g == nil {
		t.Fatal("caveRun instance was not initialized")
	}
	app.WaitUntil(2*time.Second, func() bool {
		return g.levelLoaded.Get() || g.levelErr.Get() != nil
	})
	if err := g.levelErr.Get(); err != nil {
		t.Fatalf("level group failed to load from resources: %v", err)
	}
	if !g.levelLoaded.Get() {
		t.Fatal("level group did not finish loading from resources")
	}
	app.Advance(3 * testFrame)
	return app, g
}

func startPlaying(t *testing.T, app *nsgotest.App, g *caveRun) {
	t.Helper()
	if !app.Exists("id:title-menu") {
		t.Fatal("expected title-menu before starting")
	}
	app.Press("id:start-btn")
	app.Advance(250 * time.Millisecond)
	if g.phase.Get() != phasePlaying {
		t.Fatalf("phase = %v, want phasePlaying", g.phase.Get())
	}
}

// TestDebugOverlayShowsWithLoopControls is #1498's Cave Run acceptance: a development build attaches the overlay and console, F3 shows them, and the panel carries the pause, step and time scale controls.
func TestDebugOverlayShowsWithLoopControls(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("release builds strip the debug overlay")
	}
	app, g := startCaveRun(t)
	if app.Exists("debug-overlay") {
		t.Fatal("debug overlay started visible, want it hidden until F3")
	}
	app.Key("F3")
	app.Find("debug-overlay")
	app.Find("debug-console")
	app.Find("debug-loop-controls")
	app.Find("debug-loop-state")
	app.Find("debug-draw-stats")
	if ds := g.debug.DrawStats(); ds.DrawCalls == 0 || ds.Sprites == 0 {
		t.Fatalf("Cave Run DrawStats() = %+v, want non-zero DrawCalls and Sprites", ds)
	}
	app.Key("F3")
	if app.Exists("debug-overlay") {
		t.Fatal("second F3 press did not hide the debug overlay")
	}
}

// controls is one way a player drives the explorer: move holds a direction (-1, 0 or 1) and jump holds or releases the jump input.
type controls interface {
	move(dir int)
	jump(held bool)
}

// touchControls holds fingers on the on-screen d-pad and jump button, as a player's thumbs do: it reports multi-touch events to the game view as a platform does, since nsgotest's Touch puts down one finger at a time. The move finger rocks between the d-pad's left and right without lifting.
type touchControls struct {
	t       testing.TB
	app     *nsgotest.App
	g       *caveRun
	fingers map[int]core.Point
	dir     int
}

const (
	moveFinger = 1
	jumpFinger = 2
)

// controlFrame returns where the touch control id is on screen.
func controlFrame(t testing.TB, g *caveRun, id string) core.Bounds {
	t.Helper()
	for _, c := range g.touch.Controls() {
		if c.ID == id {
			return c.Frame
		}
	}
	t.Fatalf("no touch control %q", id)
	return core.Bounds{}
}

// dpadPoint returns the point on the d-pad that presses dir: -1 left, 1 right.
func dpadPoint(t testing.TB, g *caveRun, dir int) core.Point {
	f := controlFrame(t, g, "move")
	return core.Point{X: f.Origin.X + f.Size.Width/2 + core.Points(dir)*f.Size.Width*0.35, Y: f.Origin.Y + f.Size.Height/2}
}

func centerOf(f core.Bounds) core.Point {
	return core.Point{X: f.Origin.X + f.Size.Width/2, Y: f.Origin.Y + f.Size.Height/2}
}

// report sends the fingers down, with finger id the one that changed, in phase.
func (c *touchControls) report(phase core.GesturePhase, id int, at core.Point) {
	touches := []core.Touch{{ID: id, PagePosition: at, Changed: true}}
	for other, p := range c.fingers {
		if other != id {
			touches = append(touches, core.Touch{ID: other, PagePosition: p})
		}
	}
	c.app.Report(nsgotest.Event{Kind: nsgotest.EventTouch, Phase: phase, Touches: touches})
}

func (c *touchControls) down(id int, at core.Point) {
	if c.fingers == nil {
		c.fingers = map[int]core.Point{}
	}
	c.report(core.GestureBegan, id, at)
	c.fingers[id] = at
}

func (c *touchControls) moveTo(id int, at core.Point) {
	c.fingers[id] = at
	c.report(core.GestureChanged, id, at)
}

func (c *touchControls) up(id int) {
	at, ok := c.fingers[id]
	if !ok {
		return
	}
	c.report(core.GestureEnded, id, at)
	delete(c.fingers, id)
}

func (c *touchControls) move(dir int) {
	if dir == c.dir {
		return
	}
	switch {
	case dir == 0:
		c.up(moveFinger)
	case c.dir == 0:
		c.down(moveFinger, dpadPoint(c.t, c.g, dir))
	default:
		c.moveTo(moveFinger, dpadPoint(c.t, c.g, dir))
	}
	c.dir = dir
}

func (c *touchControls) jump(held bool) {
	if _, down := c.fingers[jumpFinger]; down == held {
		return
	}
	if held {
		c.down(jumpFinger, centerOf(controlFrame(c.t, c.g, "jump")))
	} else {
		c.up(jumpFinger)
	}
}

// keyControls holds keys on the keyboard, which input.Actions hears through WatchKeys.
type keyControls struct {
	app                  *nsgotest.App
	left, right, jumping bool
}

func (c *keyControls) hold(key string, held *bool, want bool) {
	if *held == want {
		return
	}
	if want {
		c.app.KeyDown(key)
	} else {
		c.app.KeyUp(key)
	}
	*held = want
}

func (c *keyControls) move(dir int) {
	c.hold("left", &c.left, dir < 0)
	c.hold("d", &c.right, dir > 0)
}

func (c *keyControls) jump(held bool) { c.hold("space", &c.jumping, held) }

// padControls pushes the left stick and presses South on game controller 1.
type padControls struct {
	app *nsgotest.App
}

func (c *padControls) move(dir int) {
	c.app.SetGamepadAxis(1, gamepad.AxisLeftX, float32(dir))
}

func (c *padControls) jump(held bool) {
	var v float32
	if held {
		v = 1
	}
	c.app.SetGamepadButton(1, gamepad.ButtonSouth, v)
}

func TestPlayLevelStartToEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		swarm bool
		start func(*testing.T, *nsgotest.App, *caveRun)
		ctl   func(*testing.T, *nsgotest.App, *caveRun) controls
	}{
		{name: "touch_controls", start: startPlaying, ctl: func(t *testing.T, app *nsgotest.App, g *caveRun) controls {
			return &touchControls{t: t, app: app, g: g}
		}},
		{name: "keyboard", start: startWithEnter, ctl: func(_ *testing.T, app *nsgotest.App, _ *caveRun) controls { return &keyControls{app: app} }},
		{name: "gamepad", start: startWithGamepad, ctl: func(_ *testing.T, app *nsgotest.App, _ *caveRun) controls { return &padControls{app: app} }},
		{name: "keyboard_1000_fireflies", swarm: true, start: startWithEnter, ctl: func(_ *testing.T, app *nsgotest.App, _ *caveRun) controls { return &keyControls{app: app} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, g := startCaveRun(t)

			// Title screen renders the cave backdrop into the Canvas.
			if len(app.Find("id:game-canvas").Ops) == 0 {
				t.Fatal("expected title screen canvas to record drawing operations")
			}
			if tc.swarm {
				app.Post(g.toggleSwarm)
				app.Settle()
			}
			tc.start(t, app, g)

			// Verify initial HUD readouts and level entity counts.
			if got := len(g.level.gems); got != 8 {
				t.Fatalf("level gems = %d, want 8", got)
			}
			if got := len(g.level.slimes); got != 2 {
				t.Fatalf("level slimes = %d, want 2", got)
			}
			if got := app.Find("id:hud-hearts").Text; got != "♥♥♥" {
				t.Fatalf("initial hud-hearts = %q, want %q", got, "♥♥♥")
			}
			if tc.swarm && g.level.swarm == nil {
				t.Fatal("the firefly swarm did not carry over from the title screen into the level")
			}

			driveLevel(t, app, g, tc.ctl(t, app, g))
			checkVictoryAndReplay(t, app, g, tc.swarm)
		})
	}
}

// startWithEnter starts the game from the title screen with the Enter key.
func startWithEnter(t *testing.T, app *nsgotest.App, g *caveRun) {
	t.Helper()
	app.Key("enter")
	app.Advance(250 * time.Millisecond)
	if g.phase.Get() != phasePlaying {
		t.Fatalf("phase after Enter = %v, want phasePlaying", g.phase.Get())
	}
}

// startWithGamepad connects controller 1 and starts the game from the title screen with its Start button.
func startWithGamepad(t *testing.T, app *nsgotest.App, g *caveRun) {
	t.Helper()
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(testFrame)
	app.SetGamepadButton(1, gamepad.ButtonStart, 1)
	app.Advance(2 * testFrame)
	app.SetGamepadButton(1, gamepad.ButtonStart, 0)
	app.Advance(250 * time.Millisecond)
	if g.phase.Get() != phasePlaying {
		t.Fatalf("phase after Start = %v, want phasePlaying", g.phase.Get())
	}
	if g.paused.Get() {
		t.Fatal("the Start press that began the game also paused it")
	}
}

// driveLevel plays level1.tmj from spawn to the exit portal with c, one fixed step at a time:
//
//	Chamber 1: spawn (x=32) -> bridge (gem 1) -> step ledge (x=160)
//	Chamber 2: Lava Pit 1 bridge (gem 2) -> central island (over slime_1) -> Lava Pit 2 bridge (gem 5)
//	Chamber 3: slime_2 floor (gem 6) -> row 9 ascending bridge (gem 8) -> row 7 exit portal (x=592, y=96)
func driveLevel(t *testing.T, app *nsgotest.App, g *caveRun, c controls) {
	t.Helper()
	const (
		stateMoveRight = iota
		stateClimbToPortal
	)
	mode := stateMoveRight
	jumpHeld := false
	jumpCooldown := 0

	releaseJump := func() {
		if jumpHeld {
			c.jump(false)
			jumpHeld = false
		}
	}
	pressJump := func() {
		if !jumpHeld {
			c.jump(true)
			jumpHeld = true
			jumpCooldown = 14
		}
	}

	const maxFrames = 900 // 15 seconds of simulated 60 Hz gameplay
	for frame := 0; frame < maxFrames && g.phase.Get() == phasePlaying; frame++ {
		pb := g.level.playerBody.Bounds()
		px := pb.X + pb.W/2
		py := pb.Bottom()
		grounded := g.level.wasGrounded

		// Release jump once descending so subsequent jumps trigger cleanly on landing.
		if jumpHeld && ((!grounded && g.level.playerBody.VY >= 0) || jumpCooldown <= 0) {
			releaseJump()
		}
		if jumpCooldown > 0 {
			jumpCooldown--
		}

		// Determine if a slime is close ahead on our level so we hop cleanly over it.
		slimeAhead := false
		for i := range g.level.slimes {
			sx := g.level.slimes[i].x + 8
			sy := g.level.slimes[i].y + 16
			if math.Abs(float64(py-sy)) < 20 && sx > px-4 && sx-px < 34 {
				slimeAhead = true
			}
		}

		switch mode {
		case stateMoveRight:
			c.move(1)
			wantJump := false

			// 1. Jump onto Chamber 1 bridge (cols 5..8, x=80..144, y=160) to collect gem 1.
			if grounded && px >= 54 && px <= 76 && py >= 188 {
				wantJump = true
			}
			// 2. Jump onto row 11 step ledge (cols 10..11, x=160..192, y=176).
			if grounded && px >= 136 && px <= 156 && py >= 188 {
				wantJump = true
			}
			// 3. Jump from right edge of Chamber 1 step (x=180..192) onto Lava Pit 1 bridge (x=192..224, y=160) / central island.
			if grounded && px >= 180 && px <= 192 && py >= 170 {
				wantJump = true
			}
			// 4. Jump from Lava Pit 1 bridge (x=212..224, y=160) cleanly onto central island (x=256..368).
			if grounded && px >= 210 && px <= 226 && py <= 165 {
				wantJump = true
			}
			// 5. Jump over patrolling slimes when on the same floor.
			if grounded && slimeAhead {
				wantJump = true
			}
			// 6. Jump from right edge of central island (x=354..368, y=176) onto Lava Pit 2 bridge (x=384..416, y=160).
			if grounded && px >= 352 && px <= 368 && py >= 170 {
				wantJump = true
			}
			// 7. Jump from Lava Pit 2 bridge (x=402..416, y=160) onto Chamber 3 floor (x=432..544).
			if grounded && px >= 402 && px <= 418 && py <= 165 {
				wantJump = true
			}
			// 8. Approaching Chamber 3 ascending bridge (cols 32..34, x=512..560, y=144).
			if px >= 496 {
				mode = stateClimbToPortal
			}

			if wantJump {
				pressJump()
			}

		case stateClimbToPortal:
			// Ascend from Chamber 3 floor (y=176) -> row 9 bridge (cols 32..34, x=512..560, y=144) -> row 7 portal ledge (cols 35..38, x=560..624, y=112).
			if py > 152 {
				// Position near x=505..520 and jump onto the row 9 bridge.
				if px > 544 {
					c.move(-1)
				} else {
					c.move(1)
				}
				if grounded && px >= 494 && px <= 548 {
					pressJump()
				}
			} else if py > 120 {
				// On row 9 bridge (y=144): move right and jump onto row 7 portal ledge (y=112).
				c.move(1)
				if grounded && px >= 530 && px <= 562 {
					pressJump()
				}
			} else {
				// On row 7 portal ledge (y=112): run straight into exit portal at x=592!
				c.move(1)
			}
		}

		app.Advance(testFrame)
	}

	c.move(0)
	releaseJump()

	// Allow victory fade transition to settle.
	app.Advance(250 * time.Millisecond)

	if g.phase.Get() != phaseVictory {
		pb := g.level.playerBody.Bounds()
		t.Fatalf("did not reach victory within %d frames: phase=%v pos=(%.1f, %.1f) hearts=%d gems=%d score=%d",
			maxFrames, g.phase.Get(), pb.X, pb.Y, g.level.hearts, g.level.gemsCollected, g.level.score)
	}
}

// checkVictoryAndReplay checks the victory screen after driveLevel, then plays again from it.
func checkVictoryAndReplay(t *testing.T, app *nsgotest.App, g *caveRun, swarm bool) {
	t.Helper()
	if g.level.gemsCollected < 2 {
		t.Fatalf("gemsCollected = %d, want at least 2 collected along the route", g.level.gemsCollected)
	}
	if g.level.score <= 0 {
		t.Fatalf("score = %d, want > 0", g.level.score)
	}

	// Verify native Victory overlay is displayed with score summary.
	if !app.Exists("id:victory-overlay") {
		t.Fatal("expected id:victory-overlay to be visible on victory")
	}
	finalText := app.Find("id:final-score").Text
	if !strings.Contains(finalText, "Score:") {
		t.Fatalf("unexpected final-score text: %q", finalText)
	}

	// Verify canvas recorded tilemap/sprite draw ops throughout gameplay.
	canvas := app.Find("id:game-canvas")
	if len(canvas.Ops) < 10 {
		t.Fatalf("expected rich canvas drawing ops, got %d", len(canvas.Ops))
	}
	if drawn := len(gametest.ImageDraws(canvas.Drawing)); swarm && drawn < swarmSize {
		t.Fatalf("victory frame drew %d images, want at least the %d fireflies", drawn, swarmSize)
	}

	// Pressing Play Again resets cleanly back into active gameplay.
	app.Press("id:replay-btn")
	app.Advance(250 * time.Millisecond)
	if g.phase.Get() != phasePlaying {
		t.Fatalf("after replay-btn phase = %v, want phasePlaying", g.phase.Get())
	}
	if g.level.score != 0 || g.level.gemsCollected != 0 || g.level.hearts != maxHearts {
		t.Fatalf("after replay: score=%d gems=%d hearts=%d, want 0, 0, %d",
			g.level.score, g.level.gemsCollected, g.level.hearts, maxHearts)
	}
	if swarm != (g.level.swarm != nil) {
		t.Fatalf("after replay swarm on = %v, want %v", g.level.swarm != nil, swarm)
	}
}

func TestHUDAndPauseMenu(t *testing.T) {
	app, g := startCaveRun(t)
	startPlaying(t, app, g)

	// The on-screen d-pad and jump button are drawn over the game, named for screen readers.
	for _, id := range []string{"id:touch-move", "id:touch-jump"} {
		if !app.Exists(id) {
			t.Fatalf("expected %s on the game canvas while playing", id)
		}
	}
	if got := app.Find("id:touch-jump").Props.Label; got != "Jump" {
		t.Fatalf("jump control label = %q, want %q", got, "Jump")
	}

	// A finger on the d-pad's right arrow runs right.
	startX := g.level.playerBody.Bounds().X
	finger := app.Touch("id:game-view", dpadPoint(t, g, 1))
	app.Advance(350 * time.Millisecond)
	finger.Lift()
	app.Advance(2 * testFrame)

	movedX := g.level.playerBody.Bounds().X
	if !(movedX > startX+15) {
		t.Fatalf("expected the d-pad's right arrow to move the player: startX=%.1f movedX=%.1f", startX, movedX)
	}

	// Press Pause button -> pause menu appears and gameplay stops stepping.
	app.Press("id:pause-btn")
	app.Settle()
	if !app.Exists("id:pause-menu") {
		t.Fatal("expected id:pause-menu after pressing pause-btn")
	}
	if !g.paused.Get() {
		t.Fatal("expected paused signal to be true")
	}

	pausedX := g.level.playerBody.Bounds().X
	pausedSteps := g.level.steps
	app.Advance(500 * time.Millisecond)
	if g.level.steps != pausedSteps || g.level.playerBody.Bounds().X != pausedX {
		t.Fatalf("simulation advanced while paused: steps %d->%d, x %.1f->%.1f",
			pausedSteps, g.level.steps, pausedX, g.level.playerBody.Bounds().X)
	}

	// Toggle Mute via pause menu button and verify sound.Mixer master volume updates.
	if g.mixer.Master() != 1 {
		t.Fatalf("initial mixer.Master() = %v, want 1", g.mixer.Master())
	}
	app.Press("id:mute-btn")
	app.Settle()
	if g.mixer.Master() != 0 {
		t.Fatalf("after mute-btn mixer.Master() = %v, want 0", g.mixer.Master())
	}
	app.Press("id:mute-btn")
	app.Settle()
	if g.mixer.Master() != 1 {
		t.Fatalf("after second mute-btn mixer.Master() = %v, want 1", g.mixer.Master())
	}

	// Verify SFX and music mixer groups can be tuned independently.
	app.Post(func() {
		_ = g.mixer.SetVolume(soundGroupSFX, 0.5)
		_ = g.mixer.SetVolume(soundGroupMusic, 0.25)
	})
	app.Settle()
	if got := g.mixer.Volume(soundGroupSFX); got != 0.5 {
		t.Fatalf("sfx volume = %v, want 0.5", got)
	}
	if got := g.mixer.Volume(soundGroupMusic); got != 0.25 {
		t.Fatalf("music volume = %v, want 0.25", got)
	}

	// Resume via Resume button -> pause menu closes and simulation ticks again.
	app.Press("id:resume-btn")
	app.Settle()
	if app.Exists("id:pause-menu") {
		t.Fatal("expected pause-menu to close after resume-btn")
	}
	app.Advance(100 * time.Millisecond)
	if g.level.steps <= pausedSteps {
		t.Fatalf("expected simulation steps to resume after unpause: %d <= %d", g.level.steps, pausedSteps)
	}

	// Keyboard pause & resume via Escape and P, which the next fixed step reads.
	app.Key("escape")
	app.Advance(2 * testFrame)
	if !app.Exists("id:pause-menu") {
		t.Fatal("expected Escape key to open pause-menu")
	}
	app.Key("p")
	app.Advance(2 * testFrame)
	if app.Exists("id:pause-menu") {
		t.Fatal("expected P key to resume from pause-menu")
	}

	// Open pause menu and press Restart -> resets player position & score.
	app.Press("id:pause-btn")
	app.Settle()
	app.Press("id:restart-btn")
	app.Advance(250 * time.Millisecond)
	if app.Exists("id:pause-menu") {
		t.Fatal("expected pause-menu to close after restart-btn")
	}
	resetX := g.level.playerBody.Bounds().X
	wantSpawnX := g.level.spawnX - playerSpriteOX
	if !(math.Abs(float64(resetX-wantSpawnX)) <= 2) {
		t.Fatalf("after restart player X = %.1f, want near spawn %.1f", resetX, wantSpawnX)
	}
	if g.level.score != 0 || g.level.hearts != maxHearts {
		t.Fatalf("after restart: score=%d hearts=%d, want 0, %d", g.level.score, g.level.hearts, maxHearts)
	}
}

// TestImmersiveBarsOnlyWhilePlaying checks that Cave Run asks its loop to hide the phone's system bars (Loop.Immersive) only while a run plays, and shows them on the title screen and under the pause menu, where the player needs the system's own controls.
func TestImmersiveBarsOnlyWhilePlaying(t *testing.T) {
	app, g := startCaveRun(t)
	if g.loop.Immersive {
		t.Fatal("Immersive on the title screen, want the system bars shown")
	}
	startPlaying(t, app, g)
	if !g.loop.Immersive {
		t.Fatal("Immersive off while playing, want the system bars hidden")
	}

	app.Press("id:pause-btn")
	app.Settle()
	if !g.paused.Get() || g.loop.Immersive {
		t.Fatalf("paused %v, Immersive %v; want paused with the system bars shown", g.paused.Get(), g.loop.Immersive)
	}
	app.Press("id:resume-btn")
	app.Advance(2 * testFrame)
	if g.paused.Get() || !g.loop.Immersive {
		t.Fatalf("paused %v, Immersive %v after resuming; want playing with the system bars hidden", g.paused.Get(), g.loop.Immersive)
	}
}

func TestHazardDamageAndGameOver(t *testing.T) {
	t.Run("lava_damage_shake_and_gameover", func(t *testing.T) {
		app, g := startCaveRun(t)
		startPlaying(t, app, g)

		// Walk right over the Chamber 1 step ledge and straight into Lava Pit 1 (cols 12..15).
		// Hop once onto the row 11 ledge (cols 10..11), then walk off into lava!
		touch := &touchControls{t: t, app: app, g: g}
		touch.move(1)
		var sawShake bool
		jumpedStep := false

		for i := 0; i < 600 && g.phase.Get() == phasePlaying; i++ {
			pb := g.level.playerBody.Bounds()
			if !jumpedStep && pb.X >= 132 && g.level.wasGrounded {
				touch.jump(true)
				app.Advance(3 * testFrame)
				touch.jump(false)
				jumpedStep = true
				continue
			}
			// After getting hurt on lava, pause briefly to let invulnerability wear off before walking back in.
			if g.level.invulnTimer > 0 {
				off := g.level.cam.ShakeOffset()
				if off.X != 0 || off.Y != 0 {
					sawShake = true
				}
				touch.move(0)
				app.Advance(g.level.invulnTimer + 2*testFrame)
				if g.phase.Get() == phasePlaying {
					touch.move(1)
				}
				continue
			}
			app.Advance(testFrame)
		}
		touch.move(0)
		app.Advance(250 * time.Millisecond)

		if !sawShake {
			t.Fatal("expected camera shake offset on hazard damage")
		}
		if g.level.hearts != 0 {
			t.Fatalf("hearts = %d, want 0 after repeated lava hazards", g.level.hearts)
		}
		if g.phase.Get() != phaseGameOver {
			t.Fatalf("phase = %v, want phaseGameOver", g.phase.Get())
		}
		if !app.Exists("id:gameover-overlay") {
			t.Fatal("expected id:gameover-overlay on game over")
		}

		// Play Again recovers cleanly from Game Over.
		app.Press("id:replay-btn")
		app.Advance(250 * time.Millisecond)
		if g.phase.Get() != phasePlaying || g.level.hearts != maxHearts {
			t.Fatalf("after replay: phase=%v hearts=%d, want phasePlaying and %d",
				g.phase.Get(), g.level.hearts, maxHearts)
		}
	})

	t.Run("slime_contact_damage_and_knockback", func(t *testing.T) {
		app, g := startCaveRun(t)
		startPlaying(t, app, g)

		// Place explorer on Chamber 2 island directly in slime_1's patrol path to verify slime collision deterministically.
		app.Post(func() {
			s := g.level.slimes[0]
			g.level.playerBody.Shape = g.level.playerBody.Shape.Translated(
				(s.x+16)-g.level.playerBody.Bounds().X,
				(s.y+2)-g.level.playerBody.Bounds().Y,
			)
		})
		app.Settle()

		hitDetected := false
		shakeDetected := false
		for i := 0; i < 120; i++ {
			app.Advance(testFrame)
			if g.level.hearts < maxHearts {
				hitDetected = true
				off := g.level.cam.ShakeOffset()
				if off.X != 0 || off.Y != 0 {
					shakeDetected = true
				}
				break
			}
		}
		if !hitDetected {
			t.Fatalf("expected slime contact to reduce hearts (hearts=%d)", g.level.hearts)
		}
		if !shakeDetected {
			t.Fatal("expected camera shake when damaged by slime")
		}
		if got := app.Find("id:hud-hearts").Text; got != "♥♥♡" {
			t.Fatalf("hud-hearts after slime hit = %q, want %q", got, "♥♥♡")
		}
	})
}

func TestLocksLandscape(t *testing.T) {
	app, g := startCaveRun(t)
	if app.Orientation != core.OrientationLandscape {
		t.Fatalf("orientation on the title screen = %v, want landscape (%v)", app.Orientation, core.OrientationLandscape)
	}
	startPlaying(t, app, g)
	app.Advance(10 * testFrame)
	if app.Orientation != core.OrientationLandscape {
		t.Fatalf("orientation while playing = %v, want landscape (%v)", app.Orientation, core.OrientationLandscape)
	}
}

func TestLevelGroupLoadsFromResourcesWithoutEmbedding(t *testing.T) {
	var embedded []string
	if err := fs.WalkDir(titleAssets, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		embedded = append(embedded, p)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(embedded)
	if want := []string{"assets/font.fnt", "assets/font.png"}; !slices.Equal(embedded, want) {
		t.Fatalf("embedded title assets = %v, want only %v", embedded, want)
	}

	var g *caveRun
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWithHook(cx, func(c *caveRun) { g = c })
	}, nsgotest.Size(960, 540), caveRunTestMediaOptions())
	if g == nil {
		t.Fatal("caveRun instance was not initialized")
	}
	app.WaitUntil(5*time.Second, func() bool {
		return g.levelLoaded.Get() || g.levelErr.Get() != nil
	})
	if err := g.levelErr.Get(); err != nil {
		t.Fatalf("level group failed to load from resources: %v", err)
	}
	grp := g.assets.mgr.Group("level1")
	if !grp.Done() || grp.Progress() != 1 {
		t.Fatalf("level1 group: done=%v progress=%v err=%v", grp.Done(), grp.Progress(), grp.Err())
	}
	if g.assets.atlas == nil || g.assets.atlas.Image.URI != "asset:sprites.png" || len(g.assets.atlas.Image.Data) != 0 {
		t.Fatalf("atlas image = %+v, want URI-backed asset:sprites.png with no embedded Data", g.assets.atlas)
	}
	if g.assets.tilesetImg.URI != "asset:tileset.png" || len(g.assets.tilesetImg.Data) != 0 {
		t.Fatalf("tileset image = %+v, want URI-backed asset:tileset.png with no embedded Data", g.assets.tilesetImg)
	}
	if len(g.assets.levelJSON) == 0 {
		t.Fatal("levelJSON was not loaded from resources/level1.tmj")
	}
	for _, s := range []struct {
		name string
		uri  string
		data []byte
	}{
		{"sfxJump", g.assets.sfxJump.URI, g.assets.sfxJump.Data},
		{"sfxGem", g.assets.sfxGem.URI, g.assets.sfxGem.Data},
		{"sfxHurt", g.assets.sfxHurt.URI, g.assets.sfxHurt.Data},
		{"sfxWin", g.assets.sfxWin.URI, g.assets.sfxWin.Data},
		{"musicCave", g.assets.musicCave.URI, g.assets.musicCave.Data},
	} {
		if !strings.HasPrefix(s.uri, "asset:") || len(s.data) != 0 {
			t.Fatalf("%s = uri:%q data:%d, want URI-backed asset with no embedded Data", s.name, s.uri, len(s.data))
		}
	}
}

// TestPolylineRampIsTerrain checks that the Tiled level's hidden collision layer holds a sloped polyline, that the game turns it into static collision with ObjectLayer.PhysicsBodies, and that a body dropped over the ramp rests on it instead of falling into the first lava pit the tile layers leave open.
func TestPolylineRampIsTerrain(t *testing.T) {
	assets, err := loadGameAssetsFromFS(os.DirFS("resources"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := newLevelState(assets, levelCallbacks{})
	if err != nil {
		t.Fatal(err)
	}

	coll := l.tm.ObjectLayer("collision")
	if coll == nil || len(coll.Objects) != 1 || coll.Objects[0].Shape != tilemap.ObjectPolyline {
		t.Fatalf("collision layer objects = %+v, want one Tiled polyline", coll)
	}
	if l.world == nil || l.world.RigidWorld == nil || len(l.world.RigidWorld.Bodies) != 1 {
		t.Fatalf("world = %+v, want the collision layer's one static body", l.world)
	}
	if kind := l.world.RigidWorld.Bodies[0].Shape.Kind; kind != physics.ShapeChain {
		t.Fatalf("ramp collider kind = %v, want a chain", kind)
	}

	// Drop the player's box over the ramp's landing, its last point, which is flush with the island top at y 176; the tile layers leave x 240..256 open above the lava.
	l.playerBody = physics.NewBoxBody(243, 150, playerBoxW, playerBoxH)
	l.prevPlayerX, l.prevPlayerY = 243, 150
	l.wasGrounded = false
	for range 120 {
		l.update(time.Second/60, stepInput{})
	}
	pb := l.playerBody.Bounds()
	if !l.playerBody.Grounded || !(math.Abs(float64(pb.Bottom()-176)) <= 0.5) {
		t.Fatalf("the body rests at bottom %v (grounded %v), want the ramp's landing at y 176", pb.Bottom(), l.playerBody.Grounded)
	}
	if l.hearts != maxHearts {
		t.Fatalf("hearts = %d after landing on the ramp, want %d", l.hearts, maxHearts)
	}
}
