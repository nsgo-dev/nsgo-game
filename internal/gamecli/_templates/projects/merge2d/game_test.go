package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// stepTime is one fixed step of the game loop.
const stepTime = time.Second / stepRate

// The cells of the starting board that the tests play: two seeds side by side, the basket and the mill.
var (
	seedA  = mergegame.Cell{X: 1, Y: 3}
	seedB  = mergegame.Cell{X: 2, Y: 3}
	basket = mergegame.Cell{X: 2, Y: 4}
	mill   = mergegame.Cell{X: 4, Y: 4}
)

var (
	flowerSeed   = mergegame.Item{Chain: "flower", Tier: "seed"}
	flowerSprout = mergegame.Item{Chain: "flower", Tier: "sprout"}
)

// launchGame starts the game as a player opens it, before dismissing the first-launch prompt.
func launchGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *marketGame) {
	t.Helper()
	var g *marketGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		g = newMarketGame(cx)
		return g.view()
	}, append([]nsgotest.Option{nsgotest.Size(480, 800)}, opts...)...)
	app.Advance(stepTime)
	return app, g
}

// startGame starts the game in a phone-sized window, dismisses the first-launch prompt, and returns it with its state.
func startGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *marketGame) {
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

// at returns the middle of cell c in the board view.
func at(g *marketGame, c mergegame.Cell) core.Point {
	b := g.garden.board
	return layoutFor(g.viewSize, b.Width(), b.Height()).center(c)
}

// touchDrag drags the item on from onto to with a finger, a few steps at a time.
func touchDrag(app *nsgotest.App, g *marketGame, from, to mergegame.Cell) {
	a, b := at(g, from), at(g, to)
	finger := app.Touch("id:board", a)
	app.Advance(stepTime)
	for i := 1; i <= 4; i++ {
		f := core.Points(i) / 4
		finger.Move(core.Point{X: a.X + (b.X-a.X)*f, Y: a.Y + (b.Y-a.Y)*f})
		app.Advance(stepTime)
	}
	finger.Lift()
	app.Advance(stepTime)
}

// touchTap taps cell c with a finger.
func touchTap(app *nsgotest.App, g *marketGame, c mergegame.Cell) {
	app.Touch("id:board", at(g, c)).Lift()
	app.Advance(stepTime)
}

// mouseDrag drags the item on from onto to with the mouse, which the desktops report as finger 0.
func mouseDrag(app *nsgotest.App, g *marketGame, from, to mergegame.Cell) {
	a, b := at(g, from), at(g, to)
	app.DragAt("id:board", a, core.Point{X: b.X - a.X, Y: b.Y - a.Y})
	app.Advance(stepTime)
}

// mouseClick clicks cell c.
func mouseClick(app *nsgotest.App, g *marketGame, c mergegame.Cell) {
	app.DragAt("id:board", at(g, c))
	app.Advance(stepTime)
}

// savedBoard returns the board the app's storage holds.
func savedBoard(t *testing.T, app *nsgotest.App) mergegame.BoardState {
	t.Helper()
	g, err := newGardenStore(app.Storage()).Load(Game, app.Clock.WallTime())
	if err != nil {
		t.Fatal(err)
	}
	return g.board.State()
}

// TestTouchMergesAndFillsAnOrder drags one seed onto the other by touch, delivers the order for the sprout it makes, and checks the coins, the XP, the next order and that the board was saved after each move.
func TestTouchMergesAndFillsAnOrder(t *testing.T) {
	app, g := startGame(t)
	expectText(t, app, "level", "Level 1")
	expectText(t, app, "energy", "⚡ 30/30")
	expectText(t, app, "coins", "● 0")
	expectText(t, app, "xp", "0/12 XP")
	if app.Enabled("id:deliver-0") {
		t.Fatal("the first order can be delivered before the board holds its sprout")
	}

	touchDrag(app, g, seedA, seedB)
	b := g.garden.board
	if got := b.At(seedB); got != flowerSprout || !b.At(seedA).IsZero() {
		t.Fatalf("after the drag: %v on %v and %v on %v, want a sprout and nothing", b.At(seedB), seedB, b.At(seedA), seedA)
	}
	if got := savedBoard(t, app); !reflect.DeepEqual(got, b.State()) {
		t.Fatal("the merge was not saved")
	}

	first, _ := Game.order(g.garden.orders[0])
	if first.ID != "first-sprout" || !app.Enabled("id:deliver-0") {
		t.Fatalf("the first order is %q, enabled %v", first.ID, app.Enabled("id:deliver-0"))
	}
	app.Press("id:deliver-0")
	app.Advance(stepTime)
	if !b.At(seedB).IsZero() {
		t.Fatal("delivering left the sprout on the board")
	}
	expectText(t, app, "coins", "● 5")
	expectText(t, app, "xp", "4/12 XP")
	if g.garden.orders[0] == "first-sprout" || g.garden.orders[0] == "" {
		t.Fatalf("slot 0 holds %q after delivering", g.garden.orders[0])
	}

	again, g2 := startGame(t, nsgotest.Storage(keep(app)), nsgotest.WallTime(app.Clock.WallTime()))
	expectText(t, again, "coins", "● 5")
	if g2.garden.orders != g.garden.orders || !reflect.DeepEqual(g2.garden.board.State(), b.State()) {
		t.Fatal("the delivery was not saved")
	}
}

// TestMouseTapsAGeneratorAndMerges plays a full session with the mouse: clicks the mill, merges the seeds into a sprout, delivers the order, spends the rest of its energy until a click is refused, and restores after a simulated absence to find energy refilled and a click dropping again.
func TestMouseTapsAGeneratorAndMerges(t *testing.T) {
	app, g := startGame(t)
	b := g.garden.board
	before := b.State()
	mouseClick(app, g, mill)
	if reflect.DeepEqual(before, b.State()) {
		t.Fatal("a click on the mill dropped nothing")
	}
	if got := g.garden.energy.Value(g.now()); got != 29 {
		t.Fatalf("energy after a tap = %d, want 29", got)
	}
	if got := g.garden.charges[mill].Value(g.now()); got != 11 {
		t.Fatalf("the mill's charges after a tap = %d, want 11", got)
	}
	expectText(t, app, "energy", "⚡ 29/30  +1 in 2:00")
	if got := savedBoard(t, app); !reflect.DeepEqual(got, b.State()) {
		t.Fatal("the mouse tap was not saved")
	}
	mouseDrag(app, g, seedA, seedB)
	if b.At(seedB) != flowerSprout || !b.At(seedA).IsZero() {
		t.Fatalf("after the mouse drag %v holds %v", seedB, b.At(seedB))
	}
	// A click on an item selects it without moving it.
	mouseClick(app, g, seedB)
	if g.cursor != seedB || b.At(seedB) != flowerSprout {
		t.Fatal("a click moved the item or did not select it")
	}
	expectText(t, app, "selected", "Sprout: sells for ● 2")

	// Deliver the first order and confirm coins, XP and save.
	if !app.Enabled("id:deliver-0") {
		t.Fatal("deliver-0 is not enabled after the mouse merge")
	}
	app.Press("id:deliver-0")
	app.Advance(stepTime)
	expectText(t, app, "coins", "● 5")
	expectText(t, app, "xp", "4/12 XP")
	if got := savedBoard(t, app); !reflect.DeepEqual(got, b.State()) {
		t.Fatal("the order delivery was not saved")
	}

	// Drain energy with mouse clicks until out of energy, then refill across a simulated absence.
	app.Post(func() { g.garden.energy.Spend(g.garden.energy.Value(g.now())-2, g.now()) })
	app.Advance(stepTime)
	mouseClick(app, g, basket)
	mouseClick(app, g, basket)
	if got := g.garden.energy.Value(g.now()); got != 0 {
		t.Fatalf("energy = %d after mouse clicks spent the last of it", got)
	}
	drained := b.State()
	mouseClick(app, g, basket)
	if !reflect.DeepEqual(drained, b.State()) {
		t.Fatal("a mouse click without energy dropped an item")
	}
	if got := app.Find("id:notice").Text; !strings.HasPrefix(got, "Out of energy: +1 in ") {
		t.Fatalf("notice = %q", got)
	}

	refill := Game.Levels.Energy.Refill
	later, g2 := startGame(t, nsgotest.Storage(keep(app)), nsgotest.WallTime(app.Clock.WallTime().Add(3*refill+refill/2)))
	if got := g2.hud.Get().Energy; got != 3 {
		t.Fatalf("energy after absence = %d, want 3", got)
	}
	mouseClick(later, g2, basket)
	if reflect.DeepEqual(drained, g2.garden.board.State()) {
		t.Fatal("a mouse click dropped nothing after energy refilled")
	}
}

// TestEnergyRunsOutAndRefillsWhileClosed taps the basket until the energy is spent, checks a tap without energy drops nothing and says when the next comes, and starts the game again later to find energy refilled for the time it was closed, one every two minutes.
func TestEnergyRunsOutAndRefillsWhileClosed(t *testing.T) {
	app, g := startGame(t)
	app.Post(func() { g.garden.energy.Spend(g.garden.energy.Value(g.now())-2, g.now()) })
	app.Advance(stepTime)
	touchTap(app, g, basket)
	touchTap(app, g, basket)
	if got := g.garden.energy.Value(g.now()); got != 0 {
		t.Fatalf("energy = %d after spending the last of it", got)
	}
	before := g.garden.board.State()
	touchTap(app, g, basket)
	if !reflect.DeepEqual(before, g.garden.board.State()) {
		t.Fatal("a tap without energy dropped an item")
	}
	if got := app.Find("id:notice").Text; !strings.HasPrefix(got, "Out of energy: +1 in ") {
		t.Fatalf("notice = %q", got)
	}
	if got := app.Find("id:energy").Text; !strings.HasPrefix(got, "⚡ 0/30  +1 in ") {
		t.Fatalf("energy = %q", got)
	}
	app.Advance(noticeTime)
	if app.Exists("id:notice") {
		t.Fatal("the notice did not go away")
	}

	refill := Game.Levels.Energy.Refill
	closed := app.Clock.WallTime()
	stored := keep(app)
	later, g2 := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(closed.Add(3*refill+refill/2)))
	if got := g2.hud.Get().Energy; got != 3 {
		t.Fatalf("energy after %v away = %d, want 3", 3*refill+refill/2, got)
	}
	// The notice's seconds passed between the last tap and the close.
	if next := g2.hud.Get().NextEnergy; next > refill/2 || next < refill/2-noticeTime-2*time.Second {
		t.Fatalf("next energy in %v, want about %v", next, refill/2)
	}
	expectText(t, later, "energy", energyText(g2.hud.Get()))
	touchTap(later, g2, basket)
	if reflect.DeepEqual(before, g2.garden.board.State()) {
		t.Fatal("the basket dropped nothing with energy back")
	}

	_, full := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(closed.Add(100*refill)))
	if got := full.hud.Get().Energy; got != 30 {
		t.Fatalf("energy after a long absence = %d, want 30", got)
	}
	// Setting the clock back grants nothing.
	_, back := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(closed.Add(-100*refill)))
	if got := back.hud.Get().Energy; got != 0 {
		t.Fatalf("energy with the clock set back = %d, want 0", got)
	}
}

// TestGeneratorRechargesWhileClosed spends the basket's charges, checks it refuses a tap and says when it is ready, and finds a charge back after its recharge time away.
func TestGeneratorRechargesWhileClosed(t *testing.T) {
	app, g := startGame(t)
	app.Post(func() {
		g.garden.charges[basket].Spend(g.garden.charges[basket].Value(g.now()), g.now())
		g.save()
	})
	app.Advance(stepTime)
	energy := g.garden.energy.Value(g.now())
	touchTap(app, g, basket)
	if got := app.Find("id:notice").Text; got != "The basket is recharging: ready in 3:00" {
		t.Fatalf("notice = %q", got)
	}
	if g.garden.energy.Value(g.now()) != energy {
		t.Fatal("a refused tap spent energy")
	}
	gen, _ := Game.Generators.Generator(g.garden.board.At(basket))
	later, g2 := startGame(t, nsgotest.Storage(keep(app)), nsgotest.WallTime(app.Clock.WallTime().Add(gen.Recharge)))
	if got := g2.garden.charges[basket].Value(g2.now()); got != 1 {
		t.Fatalf("charges after %v away = %d, want 1", gen.Recharge, got)
	}
	before := g2.garden.board.State()
	touchTap(later, g2, basket)
	if reflect.DeepEqual(before, g2.garden.board.State()) {
		t.Fatal("the recharged basket dropped nothing")
	}
}

// TestClosingMidDragKeepsTheBoard closes the app while a finger drags a seed over the other, and checks the save holds the board as it was, the lifted finger merges nothing, and the game restores with both seeds where they were.
func TestClosingMidDragKeepsTheBoard(t *testing.T) {
	app, g := startGame(t)
	start := g.garden.board.State()
	a, b := at(g, seedA), at(g, seedB)
	finger := app.Touch("id:board", a)
	app.Advance(stepTime)
	finger.Move(core.Point{X: (a.X + b.X) / 2, Y: a.Y})
	app.Advance(stepTime)
	finger.Move(b)
	app.Advance(stepTime)
	if g.drag == nil || !g.drag.moved {
		t.Fatal("the finger is not dragging the seed")
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(stepTime)
	stored := keep(app)
	// Nothing changed before the drag, so the slot only exists if leaving the foreground saved.
	if _, ok := stored[savePrefix+".slot."+saveSlot]; !ok {
		t.Fatal("leaving the foreground mid-drag did not save the garden")
	}
	if got := savedBoard(t, app); !reflect.DeepEqual(got, start) {
		t.Fatal("the save made while dragging is not the board before the drag")
	}
	finger.Lift()
	app.Advance(stepTime)
	if !reflect.DeepEqual(g.garden.board.State(), start) {
		t.Fatal("lifting the finger after the close moved the seed")
	}

	again, g2 := startGame(t, nsgotest.Storage(stored), nsgotest.WallTime(app.Clock.WallTime()))
	if g2.garden.board.At(seedA) != flowerSeed || g2.garden.board.At(seedB) != flowerSeed {
		t.Fatal("the restored board lost a seed")
	}
	touchDrag(again, g2, seedA, seedB)
	if g2.garden.board.At(seedB) != flowerSprout {
		t.Fatal("the restored seeds do not merge")
	}
}

// TestKeyboardMergesSellsAndDelivers merges the seeds through the cursor with the arrow keys and Enter, sells the sprout with X, takes the sale back with Z, and delivers the order with F.
func TestKeyboardMergesSellsAndDelivers(t *testing.T) {
	app, g := startGame(t)
	press := func(keys ...string) {
		for _, k := range keys {
			app.Key(k)
			app.Advance(2 * stepTime)
		}
	}
	if g.cursor != (mergegame.Cell{X: 3, Y: 4}) {
		t.Fatalf("the cursor starts on %v", g.cursor)
	}
	press("left", "left", "up", "enter")
	if g.held == nil || *g.held != seedA {
		t.Fatalf("Enter on %v held %v", seedA, g.held)
	}
	press("escape")
	if g.held != nil {
		t.Fatal("Escape did not put the seed down")
	}
	press("enter", "right", "enter")
	if g.garden.board.At(seedB) != flowerSprout {
		t.Fatal("the keyboard did not merge the seeds")
	}
	expectText(t, app, "selected", "Sprout: sells for ● 2")
	press("x")
	if !g.garden.board.At(seedB).IsZero() || g.garden.coins != 2 {
		t.Fatalf("after X: %v on the cell, %d coins", g.garden.board.At(seedB), g.garden.coins)
	}
	press("z")
	if g.garden.board.At(seedB) != flowerSprout || g.garden.coins != 0 {
		t.Fatal("Z did not take the sale back")
	}
	if app.Enabled("id:undo") {
		t.Fatal("Undo sell is enabled with no sale to take back")
	}
	press("f")
	if g.garden.coins != 5 || g.garden.xp != 4 {
		t.Fatalf("after F: %d coins, %d XP", g.garden.coins, g.garden.xp)
	}
}

// TestGamepadTapsAndMovesAGenerator taps the mill with a controller's South button, grabs it with West and moves it with the D-pad, checking it keeps its charges.
func TestGamepadTapsAndMovesAGenerator(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(stepTime)
	buttons := map[string]gamepad.Button{
		"left": gamepad.ButtonDPadLeft, "right": gamepad.ButtonDPadRight, "up": gamepad.ButtonDPadUp, "down": gamepad.ButtonDPadDown,
		"south": gamepad.ButtonSouth, "west": gamepad.ButtonWest, "east": gamepad.ButtonEast, "north": gamepad.ButtonNorth,
	}
	press := func(names ...string) {
		for _, name := range names {
			app.SetGamepadButton(1, buttons[name], 1)
			app.Advance(2 * stepTime)
			app.SetGamepadButton(1, buttons[name], 0)
			app.Advance(2 * stepTime)
		}
	}
	press("right", "south")
	if got := g.garden.charges[mill].Value(g.now()); got != 11 {
		t.Fatalf("the mill has %d charges after South, want 11", got)
	}
	press("west", "down", "south")
	moved := mergegame.Cell{X: mill.X, Y: mill.Y + 1}
	if g.garden.board.At(moved).Tier != "mill" {
		t.Fatalf("West, down and South left %v on %v", g.garden.board.At(moved), moved)
	}
	if m := g.garden.charges[moved]; m == nil || m.Value(g.now()) != 11 {
		t.Fatal("the moved mill lost its charges")
	}
	press("north")
	if g.garden.board.At(moved).IsZero() || app.Find("id:notice").Text != "Generators cannot be sold" {
		t.Fatal("North sold the mill")
	}
}

// fillSlot puts the items of the order in slot on free cells, as the player would make them.
func fillSlot(t *testing.T, g *marketGame, slot int) {
	t.Helper()
	o, _ := Game.order(g.garden.orders[slot])
	for _, req := range o.Items {
		for range req.Count {
			c, ok := g.garden.board.FreeCellNear(mergegame.Cell{})
			if !ok {
				t.Fatal("the board is full")
			}
			if err := g.garden.board.Place(c, req.Item); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestLevelsOpenTheBoard delivers orders that reach levels 2, 3 and 4 and checks each opens its row, adds its energy, and level 4 gives a second basket that merges with the first into a fully charged hamper.
func TestLevelsOpenTheBoard(t *testing.T) {
	app, g := startGame(t)
	b := g.garden.board
	row7, row1, row8 := mergegame.Cell{X: 0, Y: 7}, mergegame.Cell{X: 0, Y: 1}, mergegame.Cell{X: 0, Y: 8}
	if !b.IsLocked(row7) || !b.IsLocked(row1) || !b.IsLocked(row8) {
		t.Fatal("the later rows start open")
	}
	moved := mergegame.Cell{X: 6, Y: 3}
	touchDrag(app, g, seedA, moved)
	if b.At(moved) != flowerSeed {
		t.Fatal("the seed did not move to an empty cell")
	}
	touchDrag(app, g, moved, row7)
	if b.At(moved) != flowerSeed || !b.At(row7).IsZero() {
		t.Fatal("a seed dropped on a locked cell moved")
	}
	expectText(t, app, "notice", "That cell opens at level 2")

	app.Post(func() {
		g.garden.xp = 11
		fillSlot(t, g, 0)
		g.syncHUD()
	})
	app.Advance(stepTime)
	energy := g.garden.energy.Value(g.now())
	app.Press("id:deliver-0")
	app.Advance(stepTime)
	expectText(t, app, "level", "Level 2")
	expectText(t, app, "notice", "Level 2!")
	if b.IsLocked(row7) || !b.IsLocked(row1) {
		t.Fatal("level 2 did not open row 7 alone")
	}
	if got := g.garden.energy.Value(g.now()); got != energy+10 {
		t.Fatalf("energy after level 2 = %d, want %d", got, energy+10)
	}

	for _, step := range []struct{ xp, slot int }{{31, 1}, {59, 2}} {
		app.Post(func() {
			g.garden.xp = step.xp
			fillSlot(t, g, step.slot)
			g.syncHUD()
		})
		app.Advance(stepTime)
		app.Press(fmt.Sprintf("id:deliver-%d", step.slot))
		app.Advance(stepTime)
	}
	expectText(t, app, "level", "Level 4")
	if b.IsLocked(row1) || b.IsLocked(row8) || !b.IsLocked(mergegame.Cell{X: 0, Y: 0}) {
		t.Fatal("levels 3 and 4 did not open rows 1 and 8 alone")
	}
	if got := b.Count(mergegame.Item{Chain: "basket", Tier: "basket"}); got != 2 {
		t.Fatalf("%d baskets after level 4, want 2", got)
	}
	second := row8
	if b.At(second).Tier != "basket" {
		t.Fatalf("level 4's basket is not on %v", second)
	}
	app.Post(func() { g.garden.charges[basket].Spend(3, g.now()) })
	app.Advance(stepTime)
	touchDrag(app, g, second, basket)
	if b.At(basket).Tier != "hamper" {
		t.Fatalf("the baskets merged into %v", b.At(basket))
	}
	if m := g.garden.charges[basket]; m == nil || m.Value(g.now()) != 18 || len(g.garden.charges) != 2 {
		t.Fatal("the hamper is not fully charged, or the merged baskets' meters stayed")
	}
}

// TestSellAndUndoWithTheButtons selects a seed by touch, sells it with Sell and takes it back with Undo sell.
func TestSellAndUndoWithTheButtons(t *testing.T) {
	app, g := startGame(t)
	touchTap(app, g, seedA)
	expectText(t, app, "selected", "Seed: sells for ● 1")
	touchTap(app, g, basket)
	if app.Enabled("id:sell") {
		t.Fatal("Sell is enabled on the basket")
	}
	touchTap(app, g, seedA)
	app.Press("id:sell")
	app.Advance(stepTime)
	if !g.garden.board.At(seedA).IsZero() || g.garden.coins != 1 {
		t.Fatal("Sell did not sell the seed")
	}
	expectText(t, app, "coins", "● 1")
	app.Press("id:undo")
	app.Advance(stepTime)
	if g.garden.board.At(seedA) != flowerSeed || g.garden.coins != 0 {
		t.Fatal("Undo sell did not put the seed back")
	}
	if app.Enabled("id:undo") {
		t.Fatal("Undo sell is enabled twice")
	}
}

// TestUnreadableSaveIsNotOverwritten starts on a save that does not decode and checks the game runs, says so, and does not save over it.
func TestUnreadableSaveIsNotOverwritten(t *testing.T) {
	key := savePrefix + ".slot." + saveSlot
	app, g := startGame(t, nsgotest.Storage(map[string]string{key: "{not json"}))
	if !strings.HasPrefix(app.Find("id:notice").Text, "The save could not be read") {
		t.Fatalf("notice = %q", app.Find("id:notice").Text)
	}
	touchDrag(app, g, seedA, seedB)
	if got, _ := app.Storage().GetItem(key); got != "{not json" {
		t.Fatalf("the unreadable save was overwritten with %q", got)
	}
}

func TestRequestsOrientation(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(480, 800))
	if app.Orientation != core.OrientationPortrait {
		t.Fatalf("orientation = %v, want portrait (%v)", app.Orientation, core.OrientationPortrait)
	}
}

// assertSavedMatches checks that the storage slot holds the exact live board, hold area, coins, XP and orders.
func assertSavedMatches(t *testing.T, app *nsgotest.App, g *marketGame, step string) {
	t.Helper()
	got, err := newGardenStore(app.Storage()).Load(Game, app.Clock.WallTime())
	if err != nil {
		t.Fatalf("%s: load failed: %v", step, err)
	}
	if !reflect.DeepEqual(got.board.State(), g.garden.board.State()) {
		t.Fatalf("%s: saved board does not match live board", step)
	}
	if got.coins != g.garden.coins || got.xp != g.garden.xp || got.orders != g.garden.orders {
		t.Fatalf("%s: saved counters/orders differ", step)
	}
	if len(got.hold) != len(g.garden.hold) {
		t.Fatalf("%s: saved hold len = %d, want %d", step, len(got.hold), len(g.garden.hold))
	}
	for i := range got.hold {
		if got.hold[i].item != g.garden.hold[i].item {
			t.Fatalf("%s: saved hold[%d] = %v, want %v", step, i, got.hold[i].item, g.garden.hold[i].item)
		}
	}
}

// TestSaveAndRestoreAfterEveryMove checks that storage matches the garden after every state-changing action: tap, move, swap, merge, hold stash, hold retrieve, sell, undo sell, deliver, and closing while holding an item with the keyboard cursor.
func TestSaveAndRestoreAfterEveryMove(t *testing.T) {
	app, g := startGame(t)
	// Tap generator.
	touchTap(app, g, mill)
	assertSavedMatches(t, app, g, "tap")

	// Move to empty cell.
	empty := mergegame.Cell{X: 0, Y: 3}
	touchDrag(app, g, seedA, empty)
	assertSavedMatches(t, app, g, "move")

	// Swap two different items.
	grainCell := mergegame.Cell{X: 4, Y: 3}
	touchDrag(app, g, empty, grainCell)
	assertSavedMatches(t, app, g, "swap")

	// Merge two equal items (seed on grainCell onto seedB).
	touchDrag(app, g, grainCell, seedB)
	assertSavedMatches(t, app, g, "merge")

	// Stash into hold area and retrieve back.
	touchTap(app, g, seedB)
	app.Press("id:hold")
	app.Advance(stepTime)
	assertSavedMatches(t, app, g, "hold stash")

	app.Press("id:hold-0")
	app.Advance(stepTime)
	assertSavedMatches(t, app, g, "hold retrieve")

	// Sell and undo sell.
	app.Press("id:sell")
	app.Advance(stepTime)
	assertSavedMatches(t, app, g, "sell")

	app.Press("id:undo")
	app.Advance(stepTime)
	assertSavedMatches(t, app, g, "undo sell")

	// Deliver order.
	app.Press("id:deliver-0")
	app.Advance(stepTime)
	assertSavedMatches(t, app, g, "deliver")

	// Closing while an item is picked up with the keyboard cursor keeps it on its cell and saves.
	beforeHold := g.garden.board.State()
	g.cursor = empty
	app.Key("enter")
	app.Advance(2 * stepTime)
	if g.held == nil || *g.held != empty {
		t.Fatalf("keyboard did not pick up item on %v", empty)
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.Advance(stepTime)
	if g.held != nil {
		t.Fatal("leaving foreground did not drop cursor hold")
	}
	if !reflect.DeepEqual(savedBoard(t, app), beforeHold) {
		t.Fatal("closing mid-cursor-hold changed the saved board")
	}
}

// TestHoldAreaStashesRetrievesAndRecharges exercises stashing items and generators in the hold tray via buttons, keyboard and gamepad, generator recharging while held across a simulated absence, full-hold refusal and full-board retrieve refusal.
func TestHoldAreaStashesRetrievesAndRecharges(t *testing.T) {
	app, g := startGame(t)
	b := g.garden.board

	// Stash seedA via the Hold button into slot 0.
	touchTap(app, g, seedA)
	app.Press("id:hold")
	app.Advance(stepTime)
	if !b.At(seedA).IsZero() || g.garden.hold[0].item != flowerSeed {
		t.Fatalf("after Hold: board=%v hold[0]=%v", b.At(seedA), g.garden.hold[0].item)
	}

	// Spend a charge on basket, then stash it directly into hold slot 1.
	touchTap(app, g, basket)
	if got := g.garden.charges[basket].Value(g.now()); got != 11 {
		t.Fatalf("basket charges after tap = %d, want 11", got)
	}
	touchTap(app, g, basket)
	// Tapping a generator selects it and taps it (charges = 10); stash it in slot 1.
	app.Press("id:hold-1")
	app.Advance(stepTime)
	if !b.At(basket).IsZero() || g.garden.hold[1].item.Tier != "basket" || g.garden.charges[basket] != nil {
		t.Fatalf("basket did not move cleanly into hold slot 1")
	}
	if got := g.garden.hold[1].charges.Value(g.now()); got != 10 {
		t.Fatalf("held basket charges = %d, want 10", got)
	}

	// Reopen after the basket's recharge interval: the held generator recharged while closed.
	gen, _ := Game.Generators.Generator(mergegame.Item{Chain: "basket", Tier: "basket"})
	later, g2 := startGame(t, nsgotest.Storage(keep(app)), nsgotest.WallTime(app.Clock.WallTime().Add(gen.Recharge)))
	if g2.garden.hold[0].item != flowerSeed || g2.garden.hold[1].item.Tier != "basket" {
		t.Fatalf("reloaded hold slots = %v, %v", g2.garden.hold[0].item, g2.garden.hold[1].item)
	}
	if got := g2.garden.hold[1].charges.Value(g2.now()); got != 11 {
		t.Fatalf("held basket charges after %v away = %d, want 11", gen.Recharge, got)
	}

	// Retrieve basket back to board on empty cursor cell.
	g2.cursor = basket
	later.Press("id:hold-1")
	later.Advance(stepTime)
	if g2.garden.board.At(basket).Tier != "basket" || !g2.garden.hold[1].item.IsZero() {
		t.Fatal("hold-1 did not retrieve basket onto cursor cell")
	}
	if got := g2.garden.charges[basket].Value(g2.now()); got != 11 {
		t.Fatalf("retrieved basket charges = %d, want 11", got)
	}

	// Keyboard H stashes selected item and retrieves it onto an empty cell.
	later.Key("h")
	later.Advance(2 * stepTime)
	if !g2.garden.board.At(basket).IsZero() || g2.garden.hold[1].item.Tier != "basket" {
		t.Fatal("H did not stash the selected basket")
	}
	later.Key("h")
	later.Advance(2 * stepTime)
	// Cursor is on empty basket cell; H retrieves the first held item (slot 0: flowerSeed).
	if g2.garden.board.At(basket) != flowerSeed || !g2.garden.hold[0].item.IsZero() {
		t.Fatalf("H on empty cell retrieved %v, want flowerSeed", g2.garden.board.At(basket))
	}

	// Gamepad leftTrigger stashes the selected item.
	later.ConnectGamepad(1, "Xbox Wireless Controller")
	later.Advance(stepTime)
	later.SetGamepadButton(1, gamepad.ButtonLT, 1)
	later.Advance(2 * stepTime)
	later.SetGamepadButton(1, gamepad.ButtonLT, 0)
	later.Advance(2 * stepTime)
	if !g2.garden.board.At(basket).IsZero() || g2.garden.hold[0].item != flowerSeed {
		t.Fatal("gamepad leftTrigger did not stash the selected item")
	}

	// Fill remaining hold slots and verify a 5th stash is refused with a notice.
	later.Post(func() {
		for i := range g2.garden.hold {
			if g2.garden.hold[i].item.IsZero() {
				g2.garden.hold[i] = holdSlot{item: flowerSeed}
			}
		}
		g2.cursor = mill
		g2.syncHUD()
	})
	later.Advance(stepTime)
	if later.Enabled("id:hold") {
		t.Fatal("Hold button should be disabled when hold area is full")
	}
	later.Key("h")
	later.Advance(2 * stepTime)
	expectText(t, later, "notice", "Hold area is full")
	if g2.garden.board.At(mill).Tier != "mill" {
		t.Fatal("full-hold refusal removed the board item")
	}

	// Fill every unlocked cell and verify retrieving shows the full-board notice without losing the held item.
	later.Post(func() {
		for {
			c, ok := g2.garden.board.FreeCellNear(mergegame.Cell{})
			if !ok {
				break
			}
			_ = g2.garden.board.Place(c, flowerSeed)
		}
		g2.syncHUD()
	})
	later.Advance(stepTime)
	later.Press("id:hold-0")
	later.Advance(stepTime)
	expectText(t, later, "notice", "The board is full: merge, sell or deliver to make room")
	if g2.garden.hold[0].item != flowerSeed {
		t.Fatal("failed retrieve lost the held item")
	}
}
