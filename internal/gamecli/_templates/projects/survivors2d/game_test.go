package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// launch starts the game as a player opens it, with opts such as the storage a past session kept, and returns the app and the game.
func launch(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *survivors) {
	t.Helper()
	var g *survivors
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, func(s *survivors) { g = s })
	}, opts...)
	if g == nil {
		t.Fatal("the game did not start")
	}
	return app, g
}

// startGame starts the game with opts, continues past the first-launch accessibility prompt, and returns the app and the game on the title screen.
func startGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *survivors) {
	t.Helper()
	app, g := launch(t, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * step)
	}
	app.Find("id:title-menu")
	return app, g
}

// startPlaying starts a run from the title screen's button and lets the fade finish.
func startPlaying(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *survivors) {
	t.Helper()
	app, g := startGame(t, opts...)
	app.Press("id:start")
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying {
		t.Fatal("the Start button did not start a run")
	}
	return app, g
}

// play advances the app one frame at a time until the run ends or runLimit passes, calling each before every frame, and fails unless the end screen shows want.
func play(t *testing.T, app *nsgotest.App, g *survivors, want string, each func()) {
	t.Helper()
	for g.phase.GetUntracked() != phaseEnded {
		if g.run.elapsed > runLimit {
			t.Fatalf("the run had not ended after %v: level %d, hp %v, %d enemies", runLimit, g.run.level, g.run.hero.hp, len(g.run.enemies))
		}
		each()
		app.Advance(step)
	}
	app.Advance(2 * fadeTime)
	if got := app.Find("id:result").Text; got != want {
		t.Fatalf("the end screen says %q, want %q", got, want)
	}
}

// pressPad presses and releases button b on controller 1 across a few frames.
func pressPad(app *nsgotest.App, b gamepad.Button) {
	app.SetGamepadButton(1, b, 1)
	app.Advance(2 * step)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * step)
}

// offerUp gives the run a level's experience and steps until the level-up screen shows its cards.
func offerUp(t *testing.T, app *nsgotest.App, g *survivors) {
	t.Helper()
	g.run.xp += g.run.xpNeeded()
	app.Advance(2 * step)
	if !g.run.offering || !app.Exists("id:level-up") {
		t.Fatal("a level's experience did not show the level-up screen")
	}
}

// The part of TestControllerPlaythroughWins the controller plays: the opening minutes and the last of the horde before the boss, and the boss fight.
const (
	controllerOpening = 3 * time.Minute
	controllerFinale  = 9*time.Minute + 30*time.Second
)

// TestControllerPlaythroughWins plays the stage to the win with a controller: the bot steers with the left stick and picks each level-up's upgrade with the D-pad and South, until the boss falls and the summary shows the win. The middle of the run, from controllerOpening to controllerFinale, the bot plays on the world directly, which TestBotWinsTheStage covers, so the test spends its time on the controller rather than on drawing seven minutes of horde.
func TestControllerPlaythroughWins(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	pressPad(app, gamepad.ButtonSouth)
	if g.phase.GetUntracked() != phasePlaying {
		t.Fatal("South on the title screen did not start a run")
	}
	app.Advance(2 * fadeTime)

	var b bot
	picks, sawBoss, skipped := 0, false, false
	defer func() {
		if t.Failed() {
			t.Logf("outcome %d at %v: level %d, hp %.0f, %d kills, weapons %v", g.run.outcome, g.run.elapsed.Round(time.Second), g.run.level, g.run.hero.hp, g.run.kills, slotIDs(g.run))
		}
	}()
	play(t, app, g, "Victory", func() {
		if w := g.run; !skipped && w.elapsed >= controllerOpening {
			skipped = true
			for w.elapsed < controllerFinale && !w.done() {
				if w.offering {
					if err := w.choose(b.pick(w)); err != nil {
						t.Fatal(err)
					}
					continue
				}
				w.step(step, b.decide(w))
			}
		}
		if g.run.offering {
			app.SetGamepadAxis(1, gamepad.AxisLeftX, 0)
			app.SetGamepadAxis(1, gamepad.AxisLeftY, 0)
			for range b.pick(g.run) {
				pressPad(app, gamepad.ButtonDPadRight)
			}
			offers := g.run.offers
			pressPad(app, gamepad.ButtonSouth)
			if g.run.offering && g.run.offers == offers {
				t.Fatal("South on the level-up screen did not take the selected upgrade")
			}
			picks++
			return
		}
		c := b.decide(g.run)
		app.SetGamepadAxis(1, gamepad.AxisLeftX, c.MoveX)
		// The stick reports down as positive, and game.yaml inverts it into the up-positive moveY.
		app.SetGamepadAxis(1, gamepad.AxisLeftY, -c.MoveY)
		if boss := g.run.boss; boss != nil && !boss.dead && !sawBoss {
			sawBoss = app.Exists("id:boss-health") && app.Exists("text:"+boss.kind.Name)
		}
	})
	if !sawBoss {
		t.Error("the HUD did not show the boss's name and health while it fought")
	}
	if held := app.Find("id:held").Text; picks < 5 || !strings.Contains(held, "Thunder Staff 1") || strings.Contains(held, "Moon Wand") {
		t.Fatalf("the run ended after %d level-ups holding %q, want the evolution among many in place of the wand", picks, held)
	}
	if got, want := app.Find("id:final-level").Text, fmt.Sprintf("Level %d · %d kills", g.run.level, g.run.kills); got != want {
		t.Fatalf("the summary says %q, want %q", got, want)
	}
}

// TestKeyboardPlaythroughLoses starts a run with Return, takes a level-up with a number key and never moves, until the horde wins and the summary shows the loss; Play again then starts a fresh run.
func TestKeyboardPlaythroughLoses(t *testing.T) {
	app, g := startGame(t)
	app.Key("enter")
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying || !app.Exists("text:Level 1") {
		t.Fatal("Return on the title screen did not start a run")
	}
	offerUp(t, app, g)
	id := g.run.offer.Choices[1].ID
	app.Key("2")
	app.Advance(2 * step)
	if g.run.offering || g.run.drafter.Rank(id) == 0 || !app.Exists("text:Level 2") {
		t.Fatalf("the 2 key did not take the second upgrade, %q", id)
	}
	play(t, app, g, "Defeated", func() {
		if g.run.offering {
			app.Key("1")
		}
	})
	if g.run.outcome != lost || g.run.hero.hp != 0 {
		t.Fatalf("outcome %d with hp %v, want the run lost", g.run.outcome, g.run.hero.hp)
	}

	app.Press("id:retry")
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying || g.run.level != 1 || g.run.hero.hp != g.data.stage.Hero.HP || g.run.elapsed > time.Second {
		t.Fatalf("Play again did not start a fresh run: phase %d, level %d, hp %v, elapsed %v", g.phase.GetUntracked(), g.run.level, g.run.hero.hp, g.run.elapsed)
	}
}

// moveControl returns where the touch stick's region is centered in the game view.
func moveControl(t *testing.T, g *survivors) core.Point {
	t.Helper()
	for _, c := range g.touch.Controls() {
		if c.ID == "move" {
			b := c.Frame
			return core.Point{X: b.Origin.X + b.Size.Width/2, Y: b.Origin.Y + b.Size.Height/2}
		}
	}
	t.Fatal("touch control move not found")
	return core.Point{}
}

// tapCard puts a finger on level-up card i and lifts it.
func tapCard(app *nsgotest.App, i int) {
	f := app.Touch(fmt.Sprintf("id:choice-%d", i), core.Point{X: 24, Y: 24})
	app.Advance(2 * step)
	f.Lift()
	app.Advance(2 * step)
}

// TestTouchPlaythroughLoses drives a run by touch on a phone: the floating stick walks the hero, a tap on a card takes an upgrade, and a hero left standing loses; a tap on Play again starts over.
func TestTouchPlaythroughLoses(t *testing.T) {
	app, g := startGame(t, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844))
	tap := app.Touch("id:start", core.Point{X: 12, Y: 12})
	app.Advance(2 * step)
	tap.Lift()
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying {
		t.Fatal("tapping Start did not start a run")
	}

	h := &g.run.hero
	x, y := h.x, h.y
	at := moveControl(t, g)
	finger := app.Touch("id:game-view", at)
	finger.Move(core.Point{X: at.X + 60, Y: at.Y - 60})
	finger.Hold(500 * time.Millisecond)
	if !app.Exists("id:touch-move") {
		t.Fatal("the stick did not show under the finger")
	}
	finger.Lift()
	if !(h.x > x+10) || !(h.y < y-10) {
		t.Fatalf("pushing the stick up and right walked the hero from (%.1f, %.1f) to (%.1f, %.1f)", x, y, h.x, h.y)
	}

	offerUp(t, app, g)
	id := g.run.offer.Choices[2].ID
	tapCard(app, 2)
	if g.run.offering || g.run.drafter.Rank(id) == 0 {
		t.Fatalf("tapping the third card did not take %q", id)
	}

	play(t, app, g, "Defeated", func() {
		if g.run.offering {
			tapCard(app, 0)
		}
	})
	retry := app.Touch("id:retry", core.Point{X: 12, Y: 12})
	app.Advance(2 * step)
	retry.Lift()
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying || g.run.elapsed > time.Second {
		t.Fatal("tapping Play again did not start a fresh run")
	}
}

// TestKeyboardMovesPicksAndPauses walks the hero with the arrows, moves the level-up screen's selection with them and takes it with Return, and pauses and resumes with Escape.
func TestKeyboardMovesPicksAndPauses(t *testing.T) {
	app, g := startPlaying(t)
	h := &g.run.hero
	x, y := h.x, h.y
	app.KeyDown("left")
	app.KeyDown("up")
	app.Advance(300 * time.Millisecond)
	app.KeyUp("left")
	app.KeyUp("up")
	if !(h.x < x) || !(h.y < y) {
		t.Fatalf("left and up walked the hero from (%.1f, %.1f) to (%.1f, %.1f)", x, y, h.x, h.y)
	}

	offerUp(t, app, g)
	elapsed := g.run.elapsed
	app.Key("right")
	app.Advance(2 * step)
	app.Key("right")
	app.Advance(2 * step)
	app.Key("left")
	app.Advance(2 * step)
	if g.selected.GetUntracked() != 1 {
		t.Fatalf("right, right, left selected card %d, want 1", g.selected.GetUntracked())
	}
	if g.run.elapsed != elapsed {
		t.Fatal("the run went on behind the level-up screen")
	}
	id := g.run.offer.Choices[1].ID
	app.Key("enter")
	app.Advance(2 * step)
	if g.run.offering || g.run.drafter.Rank(id) == 0 || app.Exists("id:level-up") {
		t.Fatalf("Return did not take the selected upgrade %q", id)
	}

	app.Key("escape")
	app.Advance(2 * step)
	if !app.Exists("id:pause-menu") || !g.sounds.mixer.Paused() {
		t.Fatal("Escape did not pause the run and its sound")
	}
	elapsed = g.run.elapsed
	app.Advance(500 * time.Millisecond)
	if g.run.elapsed != elapsed {
		t.Fatal("the run went on while paused")
	}
	app.Key("escape")
	app.Advance(2 * step)
	if app.Exists("id:pause-menu") || g.run.elapsed == elapsed {
		t.Fatal("Escape did not resume")
	}
}

func TestRestartFromThePauseMenuStartsANewRun(t *testing.T) {
	app, g := startPlaying(t)
	app.Advance(2 * time.Second)
	app.Press("id:pause")
	if !app.Exists("id:pause-menu") {
		t.Fatal("the HUD's pause button did not pause")
	}
	app.Press("id:restart")
	app.Advance(2 * fadeTime)
	if g.phase.GetUntracked() != phasePlaying || g.paused.GetUntracked() || g.run.elapsed > time.Second {
		t.Fatal("Restart did not start a new run")
	}
	if g.sounds.mixer.Paused() {
		t.Fatal("the new run after Restart has its sound still paused")
	}
}

func TestLifecycleLossPausesTheRun(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lifecycle core.Lifecycle
	}{
		{"inactive", core.LifecycleInactive},
		{"background", core.LifecycleBackground},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, g := startPlaying(t)
			elapsed := g.run.elapsed
			app.SetEnvironment(core.Environment{Lifecycle: tc.lifecycle})
			app.Advance(time.Second)
			if !g.paused.GetUntracked() || !app.Exists("id:pause-menu") || g.run.elapsed != elapsed {
				t.Fatal("the run did not stop and show the pause menu on lifecycle loss")
			}
			app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
			app.Advance(2 * step)
			if !g.paused.GetUntracked() || g.run.elapsed != elapsed {
				t.Fatal("the run resumed on return to active")
			}
			app.Press("id:resume")
			app.Advance(2 * step)
			if g.paused.GetUntracked() || g.run.elapsed <= elapsed {
				t.Fatal("the Resume button did not restart the run")
			}
		})
	}
}

func TestGamepadPausesAndLetsGoOnDisconnect(t *testing.T) {
	app, g := startPlaying(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	pressPad(app, gamepad.ButtonStart)
	if !app.Exists("id:pause-menu") {
		t.Fatal("Start did not pause")
	}
	pressPad(app, gamepad.ButtonStart)
	if app.Exists("id:pause-menu") {
		t.Fatal("Start did not resume")
	}
	// The stick reports down as positive, which walks the hero down the arena, where y grows.
	y := g.run.hero.y
	app.SetGamepadAxis(1, gamepad.AxisLeftY, 1)
	app.Advance(200 * time.Millisecond)
	app.SetGamepadAxis(1, gamepad.AxisLeftY, 0)
	if !(g.run.hero.y > y) {
		t.Fatalf("the stick held down walked the hero from y %.1f to %.1f", y, g.run.hero.y)
	}
	app.SetGamepadAxis(1, gamepad.AxisLeftX, 1)
	app.Advance(200 * time.Millisecond)
	app.DisconnectGamepad(1)
	app.Advance(2 * step)
	x := g.run.hero.x
	app.Advance(200 * time.Millisecond)
	if g.run.hero.x != x {
		t.Fatal("the hero kept walking after its controller disconnected")
	}
}

func TestTouchControlsHideUntilTouched(t *testing.T) {
	app, g := startPlaying(t, nsgotest.Idiom(core.IdiomDesktop))
	if g.touch.Visible() || app.Exists("id:touch-move") {
		t.Fatal("the touch stick shows on a desktop before any touch")
	}
	at := moveControl(t, g)
	finger := app.Touch("id:game-view", at)
	finger.Move(core.Point{X: at.X + 40, Y: at.Y})
	finger.Hold(200 * time.Millisecond)
	if !app.Exists("id:touch-move") {
		t.Fatal("the touch stick did not show once the screen was touched")
	}
	finger.Lift()
}

func TestCanvasResolutionScaleFollowsDeviceQuality(t *testing.T) {
	lowApp := nsgotest.Start(t, Root, nsgotest.Environment(core.Environment{
		OS:          core.OSAndroid,
		Idiom:       core.IdiomPhone,
		DeviceModel: "Samsung SM-A045F",
		OSVersion:   core.OSVersion{Major: 33},
	}))
	if got := lowApp.Find("game-canvas").ResolutionScale; got != 0.5 {
		t.Fatalf("low-end Android canvas resolution scale = %v, want 0.5", got)
	}

	highApp := nsgotest.Start(t, Root, nsgotest.Environment(core.Environment{
		OS:          core.OSIOS,
		Idiom:       core.IdiomPhone,
		DeviceModel: "iPhone15,2",
	}))
	if got := highApp.Find("game-canvas").ResolutionScale; got != 1 {
		t.Fatalf("recent iPhone canvas resolution scale = %v, want 1", got)
	}
}
