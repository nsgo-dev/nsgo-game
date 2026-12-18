package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// stepTime is one fixed step of the game loop.
const stepTime = time.Second / stepRate

// launchGame starts the game as a player opens it, before dismissing the first-launch prompt.
func launchGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *gemGame) {
	t.Helper()
	var g *gemGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		g = newGemGame(cx)
		return g.view()
	}, append([]nsgotest.Option{nsgotest.Size(480, 760)}, opts...)...)
	app.Advance(stepTime)
	return app, g
}

// startGame starts the game in a phone-sized window, dismisses the first-launch prompt, and returns it with its state.
func startGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *gemGame) {
	t.Helper()
	app, g := launchGame(t, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * stepTime)
	}
	return app, g
}

// settled advances the app until the board's animation has ended and the dialog it leads to shows.
func settled(t *testing.T, app *nsgotest.App, g *gemGame) {
	t.Helper()
	for range 400 {
		if g.anim == nil {
			app.Advance(2 * stepTime)
			return
		}
		app.Advance(50 * time.Millisecond)
	}
	t.Fatal("the board's animation did not end")
}

func expectText(t *testing.T, app *nsgotest.App, id, want string) {
	t.Helper()
	if got := app.Find(id).Text; got != want {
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

// openFirstLevel presses level 1 on the map and Play on its start dialog.
func openFirstLevel(t *testing.T, app *nsgotest.App, g *gemGame) {
	t.Helper()
	app.Press("level-" + firstLevel)
	app.Advance(stepTime)
	expectText(t, app, "dialog-title", "Level 1")
	app.Press("play")
	app.Advance(stepTime)
	if g.screen.Get() != screenPlay || g.play == nil || g.play.id != firstLevel {
		t.Fatal("Play did not start level 1")
	}
}

// losingMove returns the valid move that does the least for the goals, looking one move ahead as the goal-first bot does, to lose on purpose.
func losingMove(b *match3.Board) match3.Move {
	var best match3.Move
	bestProg, bestScore := 2.0, 0
	for _, mv := range b.ValidMoves() {
		c := b.Clone()
		res := c.Swap(mv.A, mv.B)
		if p := c.GoalProgress(); p < bestProg || p == bestProg && res.TotalScore < bestScore {
			best, bestProg, bestScore = mv, p, res.TotalScore
		}
	}
	return best
}

// TestTouchWinsLevelOne plays level 1 to a win by touch, swiping the first move and tapping two gems for the rest, and checks the stars, the coins they pay, the life given back and the next level unlocked, also after a restart.
func TestTouchWinsLevelOne(t *testing.T) {
	app, g := startGame(t)
	expectText(t, app, "lives", "♥ 5  Full")
	expectText(t, app, "level-meadow-02-stars", "🔒")
	openFirstLevel(t, app, g)
	expectText(t, app, "level-name", "1. First Bloom")
	if g.meta.Get().Lives != 4 {
		t.Fatalf("starting a level left %d lives, want 4", g.meta.Get().Lives)
	}
	coins := g.player.coins
	b := g.play.board
	for i := 0; !b.Finished(); i++ {
		mv, ok := b.Hint()
		if !ok {
			t.Fatal("no move on the board")
		}
		l := layoutFor(g.viewSize, b.Width(), b.Height())
		from, to := l.center(mv.A), l.center(mv.B)
		moves := b.MovesLeft()
		if i == 0 {
			finger := app.Touch("board", from)
			app.Advance(stepTime)
			finger.Move(core.Point{X: from.X + (to.X-from.X)*1.2, Y: from.Y + (to.Y-from.Y)*1.2})
			app.Advance(stepTime)
			finger.Lift()
		} else {
			for _, at := range []core.Point{from, to} {
				finger := app.Touch("board", at)
				app.Advance(stepTime)
				finger.Lift()
				app.Advance(stepTime)
			}
		}
		app.Advance(stepTime)
		settled(t, app, g)
		if b.MovesLeft() != moves-1 {
			t.Fatalf("move %d by touch left %d moves, want %d", i+1, b.MovesLeft(), moves-1)
		}
	}
	expectText(t, app, "dialog-title", "Level clear")
	stars := g.player.progress.Stars(firstLevel)
	if stars < 1 {
		t.Fatal("the win was not recorded")
	}
	expectText(t, app, "result-stars", starText(stars))
	if want := coins + stars*Game.Economy.Coins.PerStar; g.player.coins != want {
		t.Fatalf("coins after a %d-star win = %d, want %d", stars, g.player.coins, want)
	}
	if g.meta.Get().Lives != 5 {
		t.Fatalf("a win left %d lives, want 5", g.meta.Get().Lives)
	}

	app.Press("map")
	app.Advance(stepTime)
	expectText(t, app, "level-meadow-01-stars", starText(stars))
	expectText(t, app, "level-meadow-02-stars", "☆☆☆")
	if g.mapCursor.Get() != 1 {
		t.Fatalf("the map highlights level %d after the win, want 2", g.mapCursor.Get()+1)
	}

	again, g2 := startGame(t, nsgotest.Storage(keep(app)), nsgotest.WallTime(app.Clock.WallTime()))
	expectText(t, again, "level-meadow-01-stars", starText(stars))
	if g2.player.coins != g.player.coins || g2.mapCursor.Get() != 1 {
		t.Fatalf("after a restart: %d coins, level %d highlighted", g2.player.coins, g2.mapCursor.Get()+1)
	}
}

// TestMouseLosesLevelOne plays level 1 to a loss with mouse clicks, making the move that does least for the goal each time, declines the offer of more moves, and checks the life stays spent.
func TestMouseLosesLevelOne(t *testing.T) {
	app, g := startGame(t)
	openFirstLevel(t, app, g)
	b := g.play.board
	for !b.Finished() {
		mv := losingMove(b)
		l := layoutFor(g.viewSize, b.Width(), b.Height())
		app.PressAt("board", l.center(mv.A))
		app.Advance(stepTime)
		app.PressAt("board", l.center(mv.B))
		app.Advance(stepTime)
		settled(t, app, g)
	}
	if b.Won() {
		t.Fatal("the losing moves won level 1; make its goal harder")
	}
	expectText(t, app, "dialog-title", "Out of moves")
	if !app.Enabled("buy-moves") {
		t.Fatal("the offer of more moves is not enabled with enough coins")
	}
	app.Press("give-up")
	app.Advance(stepTime)
	expectText(t, app, "dialog-title", "Level failed")
	if g.meta.Get().Lives != 4 || g.player.progress.Stars(firstLevel) != 0 {
		t.Fatalf("after a loss: %d lives, %d stars", g.meta.Get().Lives, g.player.progress.Stars(firstLevel))
	}
	app.Press("retry")
	app.Advance(stepTime)
	expectText(t, app, "dialog-title", "Level 1")
	app.Press("close")
	app.Advance(stepTime)
	if g.screen.Get() != screenMap || app.Exists("dialog") {
		t.Fatal("Map on the start dialog did not show the map")
	}
}

// TestGiveUpMidCascadeStaysLost pauses while a swap that spends the last move is still animating and gives up, checking the cascade never settles into the out-of-moves offer over the lost dialog.
func TestGiveUpMidCascadeStaysLost(t *testing.T) {
	app, g := startGame(t)
	openFirstLevel(t, app, g)
	b := g.play.board
	app.Post(func() {
		s := b.Snapshot()
		s.MovesLeft = 1
		if err := b.Restore(s); err != nil {
			t.Error(err)
		}
		mv, _ := b.Hint()
		g.trySwap(mv.A, mv.B)
	})
	app.Advance(stepTime)
	if g.anim == nil {
		t.Fatal("the swap did not start an animation")
	}
	app.Press("pause")
	app.Advance(stepTime)
	app.Press("give-up")
	app.Advance(stepTime)
	app.Advance(2 * time.Second)
	if g.anim != nil || g.dialog.Get() != dialogLost {
		t.Fatalf("after giving up mid-cascade: animating %v, dialog %d, want the lost dialog", g.anim != nil, g.dialog.Get())
	}
	expectText(t, app, "dialog-title", "Level failed")
	if g.player.progress.Stars(firstLevel) != 0 {
		t.Fatal("giving up recorded a win")
	}
}

// TestBoostersAndTheOfferSpendCoins buys the moves booster, runs out of moves and buys more, checking the coins each costs and that the offer is disabled once coins run short.
func TestBoostersAndTheOfferSpendCoins(t *testing.T) {
	app, g := startGame(t)
	e := Game.Economy
	app.Press("level-" + firstLevel)
	app.Advance(stepTime)
	app.Press("booster-" + boosterMoves)
	app.Advance(stepTime)
	app.Press("play")
	app.Advance(stepTime)
	coins := e.Coins.Start - g.boosterPrice(boosterMoves)
	if g.player.coins != coins {
		t.Fatalf("coins after the moves booster = %d, want %d", g.player.coins, coins)
	}
	expectText(t, app, "moves", "Moves "+strconv.Itoa(Game.Levels[firstLevel].Moves+3))

	runOut(t, g.play)
	app.Post(g.settle)
	app.Advance(stepTime)
	expectText(t, app, "dialog-title", "Out of moves")
	app.Press("buy-moves")
	app.Advance(stepTime)
	coins -= e.Continue.Price
	if g.player.coins != coins || app.Exists("dialog") {
		t.Fatalf("after buying moves: %d coins, want %d, dialog shown %v", g.player.coins, coins, app.Exists("dialog"))
	}
	expectText(t, app, "moves", "Moves "+strconv.Itoa(e.Continue.Moves))

	g.player.coins = e.Continue.Price - 1
	runOut(t, g.play)
	app.Post(g.settle)
	app.Advance(stepTime)
	if app.Enabled("buy-moves") {
		t.Fatal("the offer is enabled without the coins for it")
	}
}

// TestLivesRefillWhileClosed spends every life, checks Play is disabled with none, and starts the game again later to find lives refilled for the time it was closed, one per refill interval.
func TestLivesRefillWhileClosed(t *testing.T) {
	app, g := startGame(t)
	for range Game.Economy.Lives.Max {
		openFirstLevel(t, app, g)
		app.Key("escape")
		app.Advance(stepTime)
		expectText(t, app, "dialog-title", "Paused")
		app.Press("give-up")
		app.Advance(stepTime)
		app.Press("map")
		app.Advance(stepTime)
	}
	if !strings.HasPrefix(app.Find("lives").Text, "♥ 0  +1 in ") {
		t.Fatalf("lives = %q with none left", app.Find("lives").Text)
	}
	app.Press("level-" + firstLevel)
	app.Advance(stepTime)
	if app.Enabled("play") {
		t.Fatal("Play is enabled with no lives")
	}

	interval := Game.Economy.Lives.Interval()
	closed := app.Clock.WallTime()
	stored := keep(app)
	later, g2 := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(closed.Add(2*interval+interval/2)))
	if got := g2.meta.Get().Lives; got != 2 {
		t.Fatalf("lives after %v away = %d, want 2", 2*interval+interval/2, got)
	}
	if next := g2.meta.Get().NextLife; next > interval/2 || next < interval/2-2*time.Second {
		t.Fatalf("next life in %v after %v away, want about %v", next, 2*interval+interval/2, interval/2)
	}
	expectText(t, later, "lives", livesText(g2.meta.Get()))
	later.Press("level-" + firstLevel)
	later.Advance(stepTime)
	if !later.Enabled("play") {
		t.Fatal("Play is disabled with lives back")
	}

	full, g3 := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(closed.Add(10*interval)))
	if got := g3.meta.Get().Lives; got != Game.Economy.Lives.Max {
		t.Fatalf("lives after a long absence = %d, want %d", got, Game.Economy.Lives.Max)
	}
	expectText(t, full, "lives", "♥ 5  Full")

	// Setting the clock back grants nothing.
	_, g4 := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(closed.Add(-10*interval)))
	if got := g4.meta.Get().Lives; got != 0 {
		t.Fatalf("lives with the clock set back = %d, want 0", got)
	}
}

// TestKeyboardPlaysThroughTheCursor opens level 1 and makes the hinted move with the arrow keys and Enter only.
func TestKeyboardPlaysThroughTheCursor(t *testing.T) {
	app, g := startGame(t)
	app.Key("enter")
	app.Advance(stepTime)
	expectText(t, app, "dialog-title", "Level 1")
	app.Key("enter")
	app.Advance(stepTime)
	if g.screen.Get() != screenPlay {
		t.Fatal("Enter on the start dialog did not play")
	}
	press := func(key string) {
		app.Key(key)
		app.Advance(2 * stepTime)
	}
	cursorMove(t, g, press, map[Dir]string{DirLeft: "left", DirRight: "right", DirUp: "up", DirDown: "down"}, "enter")
	settled(t, app, g)
	if got, want := g.play.board.MovesLeft(), Game.Levels[firstLevel].Moves-1; got != want {
		t.Fatalf("the keyboard move left %d moves, want %d", got, want)
	}
	press("escape")
	expectText(t, app, "dialog-title", "Paused")
	press("enter")
	if app.Exists("dialog") {
		t.Fatal("Enter on Resume did not close the pause dialog")
	}
}

// cursorMove makes the board's hinted move through the cursor: the directions to its first gem, select, and the direction of the swap.
func cursorMove(t *testing.T, g *gemGame, press func(string), keys map[Dir]string, selectKey string) {
	t.Helper()
	mv, ok := g.play.board.Hint()
	if !ok {
		t.Fatal("no move on the board")
	}
	for g.cursor.X < mv.A.X {
		press(keys[DirRight])
	}
	for g.cursor.X > mv.A.X {
		press(keys[DirLeft])
	}
	for g.cursor.Y < mv.A.Y {
		press(keys[DirDown])
	}
	for g.cursor.Y > mv.A.Y {
		press(keys[DirUp])
	}
	press(selectKey)
	if g.selected == nil || *g.selected != mv.A {
		t.Fatalf("selected %v, want %v", g.selected, mv.A)
	}
	switch {
	case mv.B.X > mv.A.X:
		press(keys[DirRight])
	case mv.B.X < mv.A.X:
		press(keys[DirLeft])
	case mv.B.Y > mv.A.Y:
		press(keys[DirDown])
	default:
		press(keys[DirUp])
	}
}

// TestGamepadPlaysThroughTheCursor opens level 1 and makes the hinted move with a game controller's D-pad and South button, then turns the map's pack with the shoulders.
func TestGamepadPlaysThroughTheCursor(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(stepTime)
	buttons := map[string]gamepad.Button{
		"left": gamepad.ButtonDPadLeft, "right": gamepad.ButtonDPadRight, "up": gamepad.ButtonDPadUp, "down": gamepad.ButtonDPadDown,
		"south": gamepad.ButtonSouth, "east": gamepad.ButtonEast, "rb": gamepad.ButtonRB, "lb": gamepad.ButtonLB,
	}
	press := func(name string) {
		app.SetGamepadButton(1, buttons[name], 1)
		app.Advance(2 * stepTime)
		app.SetGamepadButton(1, buttons[name], 0)
		app.Advance(2 * stepTime)
	}
	press("rb")
	if g.page.Get() != 1 || !app.Exists("level-grotto-01") {
		t.Fatal("the right shoulder did not turn to the second pack")
	}
	expectText(t, app, "level-grotto-01-stars", "🔒")
	press("south")
	if app.Exists("dialog") {
		t.Fatal("a locked level opened")
	}
	press("lb")
	if g.page.Get() != 0 || g.mapCursor.Get() != 0 {
		t.Fatal("the left shoulder did not turn back to level 1")
	}
	press("south")
	press("south")
	if g.screen.Get() != screenPlay {
		t.Fatal("South twice did not play level 1")
	}
	cursorMove(t, g, press, map[Dir]string{DirLeft: "left", DirRight: "right", DirUp: "up", DirDown: "down"}, "south")
	settled(t, app, g)
	if got, want := g.play.board.MovesLeft(), Game.Levels[firstLevel].Moves-1; got != want {
		t.Fatalf("the controller move left %d moves, want %d", got, want)
	}
	press("east")
	expectText(t, app, "dialog-title", "Paused")
}

// TestInvalidSwapAndPressesOffTheBoardCostNothing swaps two gems that make no match, which swap back, and presses beside the board and on the counters, none of which costs a move.
func TestInvalidSwapAndPressesOffTheBoardCostNothing(t *testing.T) {
	app, g := startGame(t)
	openFirstLevel(t, app, g)
	b := g.play.board
	moves := b.MovesLeft()
	var a, c match3.Point
	found := false
	for y := range b.Height() {
		for x := range b.Width() - 1 {
			p, q := match3.Point{X: x, Y: y}, match3.Point{X: x + 1, Y: y}
			if !b.CanSwap(p, q) && b.PieceAt(p).Color != b.PieceAt(q).Color {
				a, c, found = p, q, true
			}
		}
	}
	if !found {
		t.Fatal("no swap without a match on the board")
	}
	l := layoutFor(g.viewSize, b.Width(), b.Height())
	app.PressAt("board", l.center(a))
	app.Advance(stepTime)
	app.PressAt("board", l.center(c))
	app.Advance(stepTime)
	if g.anim == nil {
		t.Fatal("an invalid swap did not animate")
	}
	settled(t, app, g)
	for _, at := range []core.Point{{X: 4, Y: 30}, {X: g.viewSize.Width / 2, Y: 8}, {X: 4, Y: g.viewSize.Height - 30}} {
		app.PressAt("board", at)
		app.Advance(stepTime)
	}
	if b.MovesLeft() != moves || g.selected != nil {
		t.Fatalf("after an invalid swap and presses off the board: %d moves, selected %v", b.MovesLeft(), g.selected)
	}
}

// TestHintShowsAfterAWait checks that the board shows a move after hintDelay without input, and the Hint button shows it at once.
func TestHintShowsAfterAWait(t *testing.T) {
	app, g := startGame(t)
	openFirstLevel(t, app, g)
	if g.hint != nil {
		t.Fatal("a hint shows at once")
	}
	app.Advance(hintDelay + 10*stepTime)
	if g.hint == nil {
		t.Fatal("no hint after the wait")
	}
	g.idleReset()
	app.Press("id:hint")
	app.Advance(2 * stepTime)
	if g.hint == nil {
		t.Fatal("the Hint button showed no hint")
	}
}

// TestUnreadableSaveIsNotOverwritten starts on a save that does not decode and checks the game runs, says so, and does not save over it.
func TestUnreadableSaveIsNotOverwritten(t *testing.T) {
	key := savePrefix + ".slot." + saveSlot
	app, g := startGame(t, nsgotest.Storage(map[string]string{key: "{not json"}))
	if !strings.HasPrefix(app.Find("notice").Text, "The save could not be read") {
		t.Fatalf("notice = %q", app.Find("notice").Text)
	}
	openFirstLevel(t, app, g)
	g.save()
	if got, _ := app.Storage().GetItem(key); got != "{not json" {
		t.Fatalf("the unreadable save was overwritten with %q", got)
	}
}

func TestRequestsOrientation(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(480, 760))
	if app.Orientation != core.OrientationPortrait {
		t.Fatalf("orientation = %v, want portrait (%v)", app.Orientation, core.OrientationPortrait)
	}
}

func TestCanvasResolutionScaleFollowsDeviceQuality(t *testing.T) {
	lowApp, lowGame := startGame(t, nsgotest.Environment(core.Environment{
		OS:          core.OSAndroid,
		Idiom:       core.IdiomPhone,
		DeviceModel: "Samsung SM-A045F",
		OSVersion:   core.OSVersion{Major: 33},
	}))
	openFirstLevel(t, lowApp, lowGame)
	if got := lowApp.Find("board-canvas").ResolutionScale; got != 0.5 {
		t.Fatalf("low-end Android canvas resolution scale = %v, want 0.5", got)
	}

	highApp, highGame := startGame(t, nsgotest.Environment(core.Environment{
		OS:          core.OSIOS,
		Idiom:       core.IdiomPhone,
		DeviceModel: "iPhone15,2",
	}))
	openFirstLevel(t, highApp, highGame)
	if got := highApp.Find("board-canvas").ResolutionScale; got != 1 {
		t.Fatalf("recent iPhone canvas resolution scale = %v, want 1", got)
	}
}
