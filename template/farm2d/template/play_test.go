package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// These tests play the game through the app as a player would, with the keyboard, a gamepad or the on-screen touch controls: each tills a tile, plants turnip seeds, waters them every day, sleeps until they are ripe, harvests them and ships them, and reads the earnings the next morning.

// controls is one input device.
type controls interface {
	// hold holds a direction down, releasing the one held before; dirNone releases it.
	hold(d dir)
	// down and up press and release use, cancel, next or prev.
	down(action string)
	up(action string)
}

// keyboard plays with the keys game.yaml binds: the arrows, Enter, Escape and the E key.
type keyboard struct {
	app  *nsgotest.App
	held string
}

func (k *keyboard) hold(d dir) {
	key := map[dir]string{dirUp: "up", dirDown: "down", dirLeft: "left", dirRight: "right"}[d]
	if key == k.held {
		return
	}
	if k.held != "" {
		k.app.KeyUp(k.held)
	}
	if key != "" {
		k.app.KeyDown(key)
	}
	k.held = key
}

var actionKeys = map[string]string{actionUse: "enter", actionCancel: "escape"}

// actionCodes are the actions bound to physical keys, which stay put across keyboard layouts.
var actionCodes = map[string]string{actionNext: "KeyE", actionPrev: "KeyQ"}

func (k *keyboard) down(action string) {
	if code, ok := actionCodes[action]; ok {
		k.app.KeyCodeDown(code)
		return
	}
	k.app.KeyDown(actionKeys[action])
}

func (k *keyboard) up(action string) {
	if code, ok := actionCodes[action]; ok {
		k.app.KeyCodeUp(code)
		return
	}
	k.app.KeyUp(actionKeys[action])
}

// pad plays with game controller 1: the left stick to walk, South to use, East to cancel and the shoulder buttons to switch items.
type pad struct{ app *nsgotest.App }

func (p *pad) hold(d dir) {
	dx, dy := d.delta()
	p.app.SetGamepadAxis(1, gamepad.AxisLeftX, float32(dx))
	p.app.SetGamepadAxis(1, gamepad.AxisLeftY, float32(dy))
}

var actionButtons = map[string]gamepad.Button{actionUse: gamepad.ButtonSouth, actionCancel: gamepad.ButtonEast, actionNext: gamepad.ButtonRB, actionPrev: gamepad.ButtonLB}

func (p *pad) down(action string) { p.app.SetGamepadButton(1, actionButtons[action], 1) }
func (p *pad) up(action string)   { p.app.SetGamepadButton(1, actionButtons[action], 0) }

// touch plays with fingers on the floating stick and the A and B buttons from controls.touch.yaml, and switches items on the hotbar.
type touch struct {
	t      *testing.T
	app    *nsgotest.App
	a      *app
	held   dir
	finger *nsgotest.Finger
	press  *nsgotest.Finger
}

func controlFrame(t *testing.T, a *app, id string) core.Bounds {
	t.Helper()
	for _, c := range a.touch.Controls() {
		if c.ID == id {
			return c.Frame
		}
	}
	t.Fatalf("no touch control %q", id)
	return core.Bounds{}
}

func centerOf(f core.Bounds) core.Point {
	return core.Point{X: f.Origin.X + f.Size.Width/2, Y: f.Origin.Y + f.Size.Height/2}
}

func (tc *touch) hold(d dir) {
	if d == tc.held {
		return
	}
	if d == dirNone {
		if tc.finger != nil {
			tc.finger.Lift()
			tc.finger = nil
		}
		tc.held = dirNone
		return
	}
	stick := tc.a.touch.Stick("move")
	center := stick.Center
	if tc.finger == nil {
		tc.finger = tc.app.Touch("id:stage", center)
	}
	dx, dy := d.delta()
	r := core.Points(stick.Radius)
	tc.finger.Move(core.Point{X: center.X + core.Points(dx)*r, Y: center.Y + core.Points(dy)*r})
	tc.held = d
}

func (tc *touch) down(action string) {
	tc.press = tc.app.Touch("id:stage", centerOf(controlFrame(tc.t, tc.a, action)))
}

func (tc *touch) up(string) { tc.press.Lift() }

// player drives the app through one input device and reads the game to decide what to do next.
type player struct {
	t   *testing.T
	app *nsgotest.App
	a   *app
	g   *Game
	ctl controls
}

// launchApp starts the game as Root does, before dismissing the first-launch prompt.
func launchApp(t *testing.T, ctl func(*nsgotest.App, *app) controls, opts ...nsgotest.Option) *player {
	t.Helper()
	var a *app
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		if a, err = start(cx); err != nil {
			t.Fatal(err)
		}
		return a.node()
	}, opts...)
	p := &player{t: t, app: app, a: a, g: a.g}
	p.ctl = ctl(app, a)
	p.step()
	return p
}

// startApp starts the game as Root does, dismisses the first-launch prompt, and returns the player for the device ctl makes.
func startApp(t *testing.T, ctl func(*nsgotest.App, *app) controls, opts ...nsgotest.Option) *player {
	t.Helper()
	p := launchApp(t, ctl, opts...)
	if p.app.Exists("id:first-launch-continue") {
		p.app.Press("id:first-launch-continue")
		p.step()
		p.step()
	}
	return p
}

// step runs the app until the game has taken one more fixed step.
func (p *player) step() {
	p.t.Helper()
	for n := p.a.steps; p.a.steps == n; {
		p.app.Advance(time.Second / 60)
	}
}

// press presses and releases action, a step each.
func (p *player) press(action string) {
	p.t.Helper()
	p.ctl.down(action)
	p.step()
	p.ctl.up(action)
	p.step()
}

// face turns the player to d on the spot: a direction held for one step turns without walking.
func (p *player) face(d dir) {
	p.t.Helper()
	if p.g.facing == d {
		return
	}
	p.ctl.hold(d)
	p.step()
	p.ctl.hold(dirNone)
	p.step()
	if p.g.facing != d || p.g.walk != 0 {
		p.t.Fatalf("facing %v, walking %v after turning to %v", p.g.facing, p.g.walk, d)
	}
}

// walkTo walks to c along the shortest path.
func (p *player) walkTo(c Cell) {
	p.t.Helper()
	for range 2000 {
		if p.g.mode != modeField {
			p.t.Fatalf("mode %v while walking to %v", p.g.mode, c)
		}
		if p.g.pos == c {
			p.ctl.hold(dirNone)
			if p.g.walk == 0 {
				p.step()
				return
			}
		} else {
			next, ok := p.g.c.farm.nextStep(p.g.pos, c)
			if !ok {
				p.t.Fatalf("no path from %v to %v", p.g.pos, c)
			}
			p.ctl.hold(p.g.pos.dirTo(next))
		}
		p.step()
	}
	p.t.Fatalf("never reached %v; at %v", c, p.g.pos)
}

// holdItem switches to item with the device's next button, or on a touch screen by pressing its hotbar slot.
func (p *player) holdItem(item string) {
	p.t.Helper()
	if _, ok := p.ctl.(*touch); ok {
		for i := range p.g.bag.Len() {
			if p.g.bag.Slot(i).Item == item {
				p.app.Press(fmt.Sprintf("id:slot-%d", i))
				p.step()
				break
			}
		}
	} else {
		for range p.g.bag.Len() {
			if p.g.held().Item == item {
				break
			}
			p.press(actionNext)
		}
	}
	if p.g.held().Item != item {
		p.t.Fatalf("holding %q, want %q", p.g.held().Item, item)
	}
}

// useFacing uses the held item on the tile the player faces: on a touch screen by tapping that tile, otherwise with the use button.
func (p *player) useFacing() {
	p.t.Helper()
	if _, ok := p.ctl.(*touch); ok {
		at := p.tileInView(p.g.facingCell())
		if !p.a.onStage(at) {
			p.t.Fatalf("the tile %v lies under the touch controls", p.g.facingCell())
		}
		f := p.app.Touch("id:stage", at)
		p.step()
		f.Lift()
		p.step()
		return
	}
	p.press(actionUse)
}

// tileInView returns the center of c in the stage view.
func (p *player) tileInView(c Cell) core.Point {
	x, y := cellOrigin(c)
	return p.a.viewport.GameToView(p.a.size, core.Point{X: core.Points(x + tileSize/2), Y: core.Points(y + tileSize/2)})
}

// sleep goes to bed and starts the next morning from the earnings screen, returning the earnings' lines.
func (p *player) sleep() []string {
	p.t.Helper()
	day := p.g.day
	p.walkTo(p.g.c.farm.Start)
	p.face(p.g.pos.dirTo(p.g.c.farm.find(tileBed)))
	p.press(actionUse)
	if p.g.mode != modeMenu || p.g.menu.kind != menuEarnings {
		p.t.Fatalf("mode %v after using the bed", p.g.mode)
	}
	lines := p.g.menu.lines
	p.app.Find("text:Earnings")
	if _, ok := p.ctl.(*touch); ok {
		p.app.Press("id:menu-continue")
		p.step()
	} else {
		p.press(actionUse)
	}
	if p.g.mode != modeField || p.g.day != day+1 {
		p.t.Fatalf("mode %v on day %d after sleeping on day %d", p.g.mode, p.g.day, day)
	}
	return lines
}

// field is the tile the playthroughs farm, and stand the tile above it they work it from. On a phone the field's tile lies right of the floating stick's area, so a tap on it reaches the farm.
var (
	field = Cell{12, 7}
	stand = Cell{12, 6}
)

// work walks to the field's tile and faces it.
func (p *player) work() {
	p.t.Helper()
	p.walkTo(stand)
	p.face(dirDown)
}

// playthrough tills, plants and waters a turnip, waters it until it is ripe, harvests it, ships it and checks the earnings.
func playthrough(t *testing.T, p *player) {
	t.Helper()
	p.app.Find("text:Spring 1")
	p.app.Find("text:06:00")
	p.work()
	p.holdItem(itemHoe)
	p.useFacing()
	if p.g.plots[field] == nil {
		t.Fatal("the hoe did not till the field")
	}
	p.holdItem("turnip-seeds")
	p.useFacing()
	if pl := p.g.plots[field]; pl.crop == nil || pl.crop.Kind != "turnip" || p.g.bag.Count("turnip-seeds") != 5 {
		t.Fatalf("after planting: %+v and %d seeds", pl, p.g.bag.Count("turnip-seeds"))
	}
	for day := 1; ; day++ {
		if day > 1 {
			p.work()
		}
		if pl := p.g.plots[field]; ripe(pl.crop, p.g.c.crop("turnip")) {
			if day != 4 {
				t.Fatalf("the turnip ripened on day %d, want 4", day)
			}
			break
		}
		p.holdItem(itemWateringCan)
		p.useFacing()
		if !p.g.plots[field].watered {
			t.Fatalf("day %d: the field is not watered", day)
		}
		p.sleep()
		p.app.Find(fmt.Sprintf("text:Spring %d", day+1))
	}
	p.holdItem(itemSickle)
	p.useFacing()
	if p.g.plots[field].crop != nil || p.g.bag.Count("turnip") != 1 {
		t.Fatalf("after harvesting: %+v and %d turnips", p.g.plots[field], p.g.bag.Count("turnip"))
	}
	bin := p.g.c.farm.find(tileBin)
	p.walkTo(bin.step(dirDown))
	p.face(dirUp)
	p.holdItem("turnip")
	p.press(actionUse)
	if p.g.bag.Count("turnip") != 0 || len(p.g.shipped) != 1 {
		t.Fatalf("after shipping: %d turnips in the bag, %v in the bin", p.g.bag.Count("turnip"), p.g.shipped)
	}
	lines := p.sleep()
	if lines[0] != "1 × Turnip: 35g" || p.g.coins != startCoins+35 {
		t.Fatalf("earnings %q, %d coins", lines, p.g.coins)
	}
	p.app.Find(fmt.Sprintf("text:%dg", startCoins+35))
}

// TestPlayWithKeyboard plays the farm with the arrow keys, Enter and E.
func TestPlayWithKeyboard(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} })
	playthrough(t, p)
}

// TestPlayWithGamepad plays the farm with the left stick, South and the right shoulder button.
func TestPlayWithGamepad(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls {
		app.ConnectGamepad(1, "Standard Pad")
		return &pad{app: app}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Gamepads: true}))
	playthrough(t, p)
}

// TestPlayWithTouch plays the farm with the floating stick, taps on the tile in front, the A button and the hotbar.
func TestPlayWithTouch(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, a *app) controls { return &touch{t: t, app: app, a: a} },
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, SafeArea: core.Edges{Left: 47, Right: 47, Bottom: 21}}))
	for _, id := range []string{"touch-move", "touch-use", "touch-cancel"} {
		if !p.app.Exists("id:" + id) {
			t.Fatalf("%s is not visible on a phone", id)
		}
	}
	playthrough(t, p)
}

// TestTapAwayFromThePlayerDoesNothing checks that only a tap on a tile next to the player uses the held item.
func TestTapAwayFromThePlayerDoesNothing(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, a *app) controls { return &touch{t: t, app: app, a: a} },
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	p.work()
	f := p.app.Touch("id:stage", p.tileInView(field.step(dirRight).step(dirRight)))
	p.step()
	f.Lift()
	p.step()
	if len(p.g.plots) != 0 {
		t.Fatalf("a tap far from the player tilled %v", p.g.plots)
	}
}

// TestTapATileWhileAFingerRestsOnTheStick taps the tile in front with a second finger.
func TestTapATileWhileAFingerRestsOnTheStick(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, a *app) controls { return &touch{t: t, app: app, a: a} },
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	p.work()
	finger := p.app.Touch("id:stage", p.a.touch.Stick("move").Center)
	if !p.a.touch.Stick("move").Active() {
		t.Fatal("the finger does not hold the stick")
	}
	p.useFacing()
	finger.Lift()
	if len(p.g.plots) != 1 {
		t.Fatalf("a tap on the tile in front tilled %v", p.g.plots)
	}
}

// TestShopAndWorkbenchThroughMenus buys seeds at the shop once it opens and makes a recipe at the workbench, with the keyboard.
func TestShopAndWorkbenchThroughMenus(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} })
	counter := p.g.c.farm.find(tileCounter)
	p.walkTo(counter.step(dirDown))
	p.face(dirUp)
	p.press(actionUse)
	if p.g.mode != modeField {
		t.Fatal("the shop opened before its hours")
	}
	p.app.Find("text:The shop is closed. Mira keeps it open from 09:00 to 17:00.")
	p.g.clock.Minute = 9 * 60
	p.press(actionUse)
	p.app.Find("text:Mira's Shop")
	p.press(actionUse)
	if p.g.coins != startCoins-20 || p.g.bag.Count("turnip-seeds") != 7 {
		t.Fatalf("after buying: %d coins, %d turnip seeds", p.g.coins, p.g.bag.Count("turnip-seeds"))
	}
	p.press(actionCancel)
	if p.g.mode != modeField {
		t.Fatal("cancel did not close the shop")
	}

	check(p.g.bag.AddAll("turnip", 3))
	bench := p.g.c.farm.find(tileBench)
	p.walkTo(bench.step(dirDown))
	p.face(dirUp)
	p.press(actionUse)
	p.app.Find("text:Workbench")
	// Garden Salad needs a potato, so the selection moves down to Turnip Pickles.
	p.ctl.hold(dirDown)
	p.step()
	p.ctl.hold(dirNone)
	p.step()
	p.press(actionUse)
	if p.g.bag.Count("pickles") != 1 || p.g.bag.Count("turnip") != 0 {
		t.Fatalf("after crafting: %d pickles, %d turnips", p.g.bag.Count("pickles"), p.g.bag.Count("turnip"))
	}
}

// TestFarmSavesEachMorning sleeps once and starts the game again from the save the night wrote.
func TestFarmSavesEachMorning(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} })
	p.work()
	p.holdItem(itemHoe)
	p.useFacing()
	p.holdItem("turnip-seeds")
	p.useFacing()
	p.holdItem(itemWateringCan)
	p.useFacing()
	p.sleep()
	raw, ok := p.app.Storage().GetItem(saveKeyPrefix + ".slot." + saveSlot)
	if !ok {
		t.Fatal("sleeping did not save the farm")
	}
	again := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} },
		nsgotest.Storage(map[string]string{saveKeyPrefix + ".slot." + saveSlot: raw}))
	g := again.g
	pl := g.plots[field]
	if g.day != 2 || g.saveBlocked || pl == nil || pl.crop == nil || pl.crop.Stage != 1 || g.water != g.c.canCapacity()-1 || g.held().Item != itemWateringCan {
		t.Fatalf("restored day %d, blocked %v, plot %+v, water %d, holding %q", g.day, g.saveBlocked, pl, g.water, g.held().Item)
	}
	again.app.Find("text:Spring 2")
}

// TestUnreadableSaveIsKept starts on a save this build cannot read and checks that the new farm does not write over it.
func TestUnreadableSaveIsKept(t *testing.T) {
	key := saveKeyPrefix + ".slot." + saveSlot
	newer := `{"version":2,"data":{}}`
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} },
		nsgotest.Storage(map[string]string{key: newer}))
	if !p.g.saveBlocked {
		t.Fatal("a newer save did not block saving")
	}
	p.sleep()
	if got, _ := p.app.Storage().GetItem(key); got != newer {
		t.Fatalf("the save became %q", got)
	}
}
