package main

import (
	"math"
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// stepTime is one fixed step of the game loop.
var stepTime = Physics.stepTime()

// launchGame starts the game as a player opens it, before dismissing the first-launch prompt.
func launchGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *toppleGame) {
	t.Helper()
	var g *toppleGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		g = newToppleGame(cx)
		return g.view()
	}, append([]nsgotest.Option{nsgotest.Size(1280, 720)}, opts...)...)
	app.Advance(stepTime)
	return app, g
}

// startGame starts the game in a landscape window, dismisses the first-launch prompt, and returns it with its state.
func startGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *toppleGame) {
	t.Helper()
	app, g := launchGame(t, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * stepTime)
	}
	return app, g
}

func expectText(t *testing.T, app *nsgotest.App, id, want string) {
	t.Helper()
	if got := app.Find("id:" + id).Text; got != want {
		t.Fatalf("%s = %q, want %q", id, got, want)
	}
}

// keep returns the app's storage, to start the game again on it.
func keep(app *nsgotest.App) map[string]string {
	kept := map[string]string{}
	st := app.Storage()
	for _, k := range st.Keys() {
		kept[k], _ = st.GetItem(k)
	}
	return kept
}

// unlockAll records a one-star win of every level, as if played before.
func unlockAll(g *toppleGame) {
	for _, l := range g.levels.Levels {
		g.progress.Record(l.ID, 1)
	}
	g.saved.Update(func(n int) int { return n + 1 })
}

// waitUntil advances the app a step at a time until cond holds, failing once a level's worth of steps passes without it.
func waitUntil(t *testing.T, app *nsgotest.App, what string, cond func() bool) {
	t.Helper()
	for range 3*Physics.World.SettleSteps + resultDelay {
		if cond() {
			return
		}
		app.Advance(stepTime)
	}
	t.Fatalf("still waiting for %s", what)
}

// waitReady waits until the stage takes the next launch or shows the result.
func waitReady(t *testing.T, app *nsgotest.App, g *toppleGame) {
	t.Helper()
	waitUntil(t, app, "the next launch", func() bool { return g.sim.CanLaunch() || g.hud.Get().ResultShowing })
}

// waitResult waits until the result shows.
func waitResult(t *testing.T, app *nsgotest.App, g *toppleGame) {
	t.Helper()
	waitUntil(t, app, "the result", func() bool { return g.hud.Get().ResultShowing })
}

// slingPoint returns the pouch at rest in the stage view.
func slingPoint(g *toppleGame) core.Point {
	sl := g.tuning.Slingshot
	return layoutFor(g.viewSize, g.tuning).toView(worldPoint{float64(sl.X), float64(sl.Y)})
}

// pullPoint returns where in the stage view the pouch is pulled to for aim.
func pullPoint(g *toppleGame, aim Aim) core.Point {
	sl := g.tuning.Slingshot
	rad := float64(aim.Angle) * math.Pi / 180
	pull := sl.MaxPull * float64(aim.Power) / 100
	return layoutFor(g.viewSize, g.tuning).toView(worldPoint{float64(sl.X) - pull*math.Cos(rad), float64(sl.Y) + pull*math.Sin(rad)})
}

// touchLaunch takes the pouch with a finger, pulls it back for aim a few steps at a time and lets go.
func touchLaunch(t *testing.T, app *nsgotest.App, g *toppleGame, aim Aim) {
	t.Helper()
	a, b := slingPoint(g), pullPoint(g, aim)
	finger := app.Touch("id:stage", a)
	app.Advance(stepTime)
	for i := 1; i <= 4; i++ {
		f := core.Points(i) / 4
		finger.Move(core.Point{X: a.X + (b.X-a.X)*f, Y: a.Y + (b.Y-a.Y)*f})
		app.Advance(stepTime)
	}
	if g.aim != aim {
		t.Fatalf("the pull aims at %v, want %v", g.aim, aim)
	}
	finger.Lift()
	app.Advance(stepTime)
}

// mouseLaunch drags the pouch back for aim with the mouse, which the desktops report as finger 0, and lets go.
func mouseLaunch(t *testing.T, app *nsgotest.App, g *toppleGame, aim Aim) {
	t.Helper()
	a, b := slingPoint(g), pullPoint(g, aim)
	app.DragAt("id:stage", a, core.Point{X: b.X - a.X, Y: b.Y - a.Y})
	app.Advance(stepTime)
	if g.aim != aim {
		t.Fatalf("the drag aims at %v, want %v", g.aim, aim)
	}
}

// TestTouchWinsALevelAndSavesItsStars pulls the slingshot with a finger to win the first level with its first launch, and checks the result, the stars and that they outlive the app.
func TestTouchWinsALevelAndSavesItsStars(t *testing.T) {
	app, g := startGame(t)
	expectText(t, app, "level-1-stars", "☆☆☆")
	expectText(t, app, "level-2-stars", "Locked")

	app.Press("id:level-1")
	app.Advance(stepTime)
	expectText(t, app, "level-name", "1. "+Levels.Levels[0].Name)
	expectText(t, app, "launches", "Launches 3/3")

	// A pull too short to launch lets go of the pouch.
	finger := app.Touch("id:stage", slingPoint(g))
	app.Advance(stepTime)
	finger.Lift()
	app.Advance(stepTime)
	if g.sim.Launched != 0 {
		t.Fatal("a tap on the pouch launched")
	}

	aims := solveLevel(t, 0)
	if len(aims) != 1 {
		t.Fatalf("the first level's shortest win takes %v, want one launch", aims)
	}
	touchLaunch(t, app, g, aims[0])
	if g.sim.Launched != 1 {
		t.Fatal("letting go of the pouch did not launch")
	}
	expectText(t, app, "launches", "Launches 2/3")
	waitResult(t, app, g)
	expectText(t, app, "result-title", "Stage clear")
	if got := app.Find("id:result-stars").Props.Label; got != "3 of 3 stars" {
		t.Fatalf("result-stars reads %q, want 3 of 3 stars", got)
	}
	app.Advance(Physics.stepTime() * 60)
	expectText(t, app, "result-score", "Score "+strconv.Itoa(g.sim.FinalScore()))
	if got := g.progress.Stars[Levels.Levels[0].ID]; got != 3 {
		t.Fatalf("progress holds %d stars for level 1, want 3", got)
	}

	app.Press("role:button Next")
	app.Advance(stepTime)
	expectText(t, app, "level-name", "2. "+Levels.Levels[1].Name)

	again, _ := startGame(t, nsgotest.Storage(keep(app)))
	expectText(t, again, "level-1-stars", "★★★")
	expectText(t, again, "level-2-stars", "☆☆☆")
}

// TestMouseRunsOutOfLaunchesAndRetries drags the slingshot with the mouse to spend the first level's launches on a shot that falls short, and retries from the result.
func TestMouseRunsOutOfLaunchesAndRetries(t *testing.T) {
	app, g := startGame(t)
	app.Press("id:level-1")
	app.Advance(stepTime)
	l := &Levels.Levels[0]
	short := Aim{Angle: 60, Power: 60}
	for k := range l.Launches {
		waitReady(t, app, g)
		if g.hud.Get().ResultShowing {
			t.Fatalf("the result showed after %d of %d launches", k, l.Launches)
		}
		mouseLaunch(t, app, g, short)
		if g.sim.Launched != k+1 {
			t.Fatalf("drag %d launched %d times", k+1, g.sim.Launched)
		}
	}
	waitResult(t, app, g)
	expectText(t, app, "result-title", "Out of launches")
	expectText(t, app, "targets", "Targets "+strconv.Itoa(l.Targets()))
	if g.progress.Stars[l.ID] != 0 {
		t.Fatal("a loss recorded stars")
	}

	app.Press("role:button Retry")
	app.Advance(stepTime)
	if app.Exists("id:result-title") {
		t.Fatal("the result still shows after Retry")
	}
	expectText(t, app, "launches", "Launches 3/3")
}

// TestGamepadSnapsARopeAndWins plays the joint level with a game controller: the D-pad picks it and aims, South launches, a rope snaps on the way, and South goes on from the result.
func TestGamepadSnapsARopeAndWins(t *testing.T) {
	app, g := startGame(t)
	unlockAll(g)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(stepTime)
	button := func(b gamepad.Button) {
		app.SetGamepadButton(1, b, 1)
		app.Advance(2 * stepTime)
		app.SetGamepadButton(1, b, 0)
		app.Advance(stepTime)
	}

	i := levelIndex(t, "hanging-gardens")
	button(gamepad.ButtonDPadDown)
	for range i - levelColumns {
		button(gamepad.ButtonDPadRight)
	}
	if g.cursor.Get() != i {
		t.Fatalf("the D-pad highlighted level %d, want %d", g.cursor.Get()+1, i+1)
	}
	button(gamepad.ButtonSouth)
	expectText(t, app, "level-name", strconv.Itoa(i+1)+". "+Levels.Levels[i].Name)

	for _, aim := range solveLevel(t, i) {
		waitReady(t, app, g)
		for g.aim.Angle < aim.Angle {
			button(gamepad.ButtonDPadUp)
		}
		for g.aim.Angle > aim.Angle {
			button(gamepad.ButtonDPadDown)
		}
		for g.aim.Power < aim.Power {
			button(gamepad.ButtonDPadRight)
		}
		for g.aim.Power > aim.Power {
			button(gamepad.ButtonDPadLeft)
		}
		if g.aim != aim {
			t.Fatalf("the D-pad aims at %v, want %v", g.aim, aim)
		}
		launched := g.sim.Launched
		button(gamepad.ButtonSouth)
		if g.sim.Launched != launched+1 {
			t.Fatal("South did not launch")
		}
	}
	waitResult(t, app, g)
	expectText(t, app, "result-title", "Stage clear")
	if g.sim.JointsBroken == 0 {
		t.Fatal("the win snapped no rope")
	}

	button(gamepad.ButtonSouth)
	expectText(t, app, "level-name", strconv.Itoa(i+2)+". "+Levels.Levels[i+1].Name)
	button(gamepad.ButtonEast)
	if g.screen.Get() != screenLevels {
		t.Fatal("East did not show the level select")
	}
}

// TestGamepadStickAimsAndRepeats checks that holding the left stick up turns the aim a degree at once and then repeatedly, and that letting it go stops it.
func TestGamepadStickAimsAndRepeats(t *testing.T) {
	app, g := startGame(t)
	app.Press("id:level-1")
	app.Advance(stepTime)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(stepTime)

	app.SetGamepadAxis(1, gamepad.AxisLeftY, -1)
	app.Advance(stepTime)
	if g.aim.Angle != defaultAim.Angle+1 {
		t.Fatalf("pushing the stick up aims at %d°, want %d°", g.aim.Angle, defaultAim.Angle+1)
	}
	app.Advance(stepTime * (repeatDelay + repeatEvery))
	if g.aim.Angle <= defaultAim.Angle+1 {
		t.Fatalf("holding the stick up did not repeat: %d°", g.aim.Angle)
	}
	app.SetGamepadAxis(1, gamepad.AxisLeftY, 0)
	app.Advance(stepTime)
	held := g.aim.Angle
	app.Advance(stepTime * repeatDelay)
	if g.aim.Angle != held {
		t.Fatalf("the aim kept turning after the stick was let go: %d° to %d°", held, g.aim.Angle)
	}
}

// TestKeyboardAimsLaunchesAndLeaves aims the first level with the arrow keys, launches with Enter, restarts with R and leaves with Escape.
func TestKeyboardAimsLaunchesAndLeaves(t *testing.T) {
	app, g := startGame(t)
	app.Key("enter")
	app.Advance(stepTime)
	expectText(t, app, "level-name", "1. "+Levels.Levels[0].Name)

	app.Key("up")
	app.Key("right")
	app.Advance(stepTime)
	want := Aim{Angle: defaultAim.Angle + 1, Power: defaultAim.Power + 1}
	if g.aim != want {
		t.Fatalf("the arrows aim at %v, want %v", g.aim, want)
	}
	expectText(t, app, "aim", strconv.Itoa(want.Angle)+"° · "+strconv.Itoa(want.Power)+"%")

	app.Key("enter")
	app.Advance(stepTime)
	if g.sim.Launched != 1 {
		t.Fatal("Enter did not launch")
	}
	app.Key("r")
	app.Advance(stepTime)
	expectText(t, app, "launches", "Launches 3/3")

	app.Key("escape")
	app.Advance(stepTime)
	if g.screen.Get() != screenLevels || !app.Exists("id:level-1") {
		t.Fatal("Escape did not show the level select")
	}
}

// TestARestingStageIdlesUntilInput checks that the loop stops stepping once a level's stage rests and no input comes, so the screen may sleep, and that a key wakes it.
func TestARestingStageIdlesUntilInput(t *testing.T) {
	app, g := startGame(t)
	app.Press("id:level-1")
	app.Advance(stepTime)
	waitUntil(t, app, "the loop to idle", g.idle)
	steps := g.loop.Steps()
	app.Advance(30 * stepTime)
	if g.loop.Steps() != steps {
		t.Fatalf("the idle loop took %d steps", g.loop.Steps()-steps)
	}
	app.Key("up")
	app.Advance(2 * stepTime)
	if g.aim.Angle != defaultAim.Angle+1 || g.idle() {
		t.Fatalf("after a key the aim is %d° and idle %v, want %d° and awake", g.aim.Angle, g.idle(), defaultAim.Angle+1)
	}
}
