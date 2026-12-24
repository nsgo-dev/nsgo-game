package main

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/worldmap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

const frame = time.Second / 60

// launchGame starts the app as a player opens it, before dismissing the first-launch prompt.
func launchGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *metroidvaniaGame) {
	t.Helper()
	var g *metroidvaniaGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return newRoot(cx, func(mg *metroidvaniaGame) { g = mg })
	}, append([]nsgotest.Option{nsgotest.Size(960, 540), nsgotest.ManualFrames()}, opts...)...)
	app.Advance(3 * frame)
	if g == nil {
		t.Fatal("the game did not start")
	}
	return app, g
}

// startGame starts the app in a 960 by 540 window, three times the virtual screen, dismisses the first-launch prompt, and returns it with its game.
func startGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *metroidvaniaGame) {
	t.Helper()
	app, g := launchGame(t, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * frame)
	}
	return app, g
}

func TestNewGameStartsInTheEntry(t *testing.T) {
	app, g := startGame(t)
	app.Find("text:Health 3/3")
	app.Find("text:Sparks 0/8")
	if got := g.world.room(); got != "a_entry" {
		t.Fatalf("room %q, want a_entry", got)
	}
}

// controls is one way to play: a device that holds a direction, the jump button and the dash button.
type controls interface {
	move(dir int)
	jump(down bool)
	dash(down bool)
}

// keyboard plays with the arrow keys, space and X.
type keyboard struct {
	app            *nsgotest.App
	dir            int
	jumping, dashy bool
}

func (k *keyboard) move(dir int) {
	if dir == k.dir {
		return
	}
	names := map[int]string{-1: "left", 1: "right"}
	if k.dir != 0 {
		k.app.KeyUp(names[k.dir])
	}
	if dir != 0 {
		k.app.KeyDown(names[dir])
	}
	k.dir = dir
}

func (k *keyboard) jump(down bool) {
	if down != k.jumping {
		keyChange(k.app, "space", down)
		k.jumping = down
	}
}

func (k *keyboard) dash(down bool) {
	if down == k.dashy {
		return
	}
	if down {
		k.app.KeyCodeDown("KeyX")
	} else {
		k.app.KeyCodeUp("KeyX")
	}
	k.dashy = down
}

func keyChange(app *nsgotest.App, key string, down bool) {
	if down {
		app.KeyDown(key)
	} else {
		app.KeyUp(key)
	}
}

// controller plays with the left stick and the south and west buttons.
type controller struct{ app *nsgotest.App }

func (c controller) move(dir int)   { c.app.SetGamepadAxis(1, gamepad.AxisLeftX, float32(dir)) }
func (c controller) jump(down bool) { c.app.SetGamepadButton(1, gamepad.ButtonSouth, value(down)) }
func (c controller) dash(down bool) { c.app.SetGamepadButton(1, gamepad.ButtonWest, value(down)) }

func value(down bool) float32 {
	if down {
		return 1
	}
	return 0
}

// touchscreen holds fingers on the on-screen controls, one finger per control, as a player's thumbs do. It reports the touches with App.Report because App.Touch gives every finger the same ID, so two fingers it puts down would be one.
type touchscreen struct {
	t    *testing.T
	app  *nsgotest.App
	g    *metroidvaniaGame
	dir  int
	down map[int]core.Point
}

func newTouchscreen(t *testing.T, app *nsgotest.App, g *metroidvaniaGame) *touchscreen {
	return &touchscreen{t: t, app: app, g: g, down: map[int]core.Point{}}
}

func controlFrame(t *testing.T, g *metroidvaniaGame, id string) core.Bounds {
	t.Helper()
	for _, c := range g.touch.Controls() {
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

func (s *touchscreen) move(dir int) {
	if dir == s.dir {
		return
	}
	if s.dir != 0 {
		s.finger(1, core.Point{}, false)
	}
	if dir != 0 {
		f := controlFrame(s.t, s.g, "move")
		c := centerOf(f)
		r := min(f.Size.Width, f.Size.Height) / 2
		s.finger(1, core.Point{X: c.X + core.Points(dir)*r*0.65, Y: c.Y}, true)
	}
	s.dir = dir
}

func (s *touchscreen) jump(down bool) { s.finger(2, centerOf(controlFrame(s.t, s.g, "jump")), down) }
func (s *touchscreen) dash(down bool) { s.finger(3, centerOf(controlFrame(s.t, s.g, "dash")), down) }

// finger puts finger id down at at, or lifts it where it went down, and reports every finger that is down, as a touch screen does.
func (s *touchscreen) finger(id int, at core.Point, down bool) {
	was, held := s.down[id]
	if held == down {
		return
	}
	phase := core.GestureBegan
	if down {
		s.down[id] = at
	} else {
		phase = core.GestureEnded
		at = was
	}
	var touches []core.Touch
	for fid, p := range s.down {
		touches = append(touches, core.Touch{ID: fid, PagePosition: p, Changed: fid == id})
	}
	if !down {
		touches = append(touches, core.Touch{ID: id, PagePosition: at, Changed: true})
		delete(s.down, id)
	}
	s.app.Report(nsgotest.Event{Kind: nsgotest.EventTouch, ID: s.app.Find("game-view").ID, Phase: phase, Touches: touches})
}

// play drives c with p's decisions, one frame at a time, until p is done, the run is won or limit passes. A dash press is held for one frame.
func play(app *nsgotest.App, g *metroidvaniaGame, c controls, p *pilot, limit time.Duration) {
	for elapsed := time.Duration(0); elapsed < limit && !p.done() && g.world.state == running; elapsed += frame {
		p.decide(g.world)
		c.move(p.dir)
		c.jump(p.jump)
		c.dash(p.dash)
		app.Advance(frame)
	}
	c.move(0)
	c.jump(false)
	c.dash(false)
	app.Advance(2 * frame)
}

// checkWin checks that a run played with some device reached the heart lantern the long way: the double jump found, the gate it opens passed, the dash found and the cracked wall broken.
func checkWin(t *testing.T, app *nsgotest.App, g *metroidvaniaGame, p *pilot) {
	t.Helper()
	w := g.world
	if w.state != won {
		b := w.body.Bounds()
		t.Fatalf("the run is %v at waypoint %d of %d, the player at (%g, %g) in room %s with %q", w.state, p.next, len(p.route), b.X+b.W/2, b.Bottom(), w.room(), w.abilities)
	}
	app.Find("text:The heart lantern burns again")
	if !w.has("double_jump") || !w.has("dash") {
		t.Errorf("won holding %q, want both abilities", w.abilities)
	}
	if got := w.progress().Items.Broken; len(got) != 1 {
		t.Errorf("broken walls %q, want the crown's", got)
	}
	if got := w.room(); got != "b_core" {
		t.Errorf("the run ended in room %q, want b_core", got)
	}
	if visited, total := w.wmap.Explored("deep"); visited < 5 || total != 6 {
		t.Errorf("explored %d of %d deep rooms", visited, total)
	}
}

func TestKeyboardPlaythroughWins(t *testing.T) {
	app, g := startGame(t)
	p := newPilot(winRoute)
	play(app, g, &keyboard{app: app}, p, 4*time.Minute)
	checkWin(t, app, g, p)
}

func TestControllerPlaythroughWins(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Test Controller")
	p := newPilot(winRoute)
	play(app, g, controller{app: app}, p, 4*time.Minute)
	checkWin(t, app, g, p)
}

func TestTouchPlaythroughWins(t *testing.T) {
	app, g := startGame(t, nsgotest.Idiom(core.IdiomPhone))
	p := newPilot(winRoute)
	play(app, g, newTouchscreen(t, app, g), p, 4*time.Minute)
	checkWin(t, app, g, p)
}

// TestDeathReturnsToTheLastSavePoint rests at the entry's save point, walks on over the step into the hall's spikes until the health runs out, and checks that the run comes back at the save point with full health.
func TestDeathReturnsToTheLastSavePoint(t *testing.T) {
	app, g := startGame(t)
	k := &keyboard{app: app}
	play(app, g, k, newPilot([]waypoint{winRoute[0], {x: 360, y: 352}}), 30*time.Second)
	if g.world.savePoint != "entry_save" {
		t.Fatalf("rested at %q, want entry_save", g.world.savePoint)
	}
	k.move(1)
	died := false
	for i := 0; i < 60*30 && !died; i++ {
		before := g.world
		app.Advance(frame)
		died = g.world != before
	}
	k.move(0)
	app.Advance(frame)
	if !died {
		t.Fatalf("still alive with %d health after walking into the spikes for 30 seconds", g.world.health)
	}
	w := g.world
	b := w.body.Bounds()
	if w.savePoint != "entry_save" || w.health != w.maxHealth || !(b.X+b.W/2 <= 128) || !(b.X+b.W/2 >= 112) {
		t.Fatalf("after dying: save point %q, %d health, the player at %+v; want back at the entry's save point with full health", w.savePoint, w.health, b)
	}
	app.Find("text:Health 3/3")
}

// TestSaveRelaunchLoad plays to the save point past the gate, relaunches the app on the same storage and checks that it continues from there with the room, abilities, items and map discovery.
func TestSaveRelaunchLoad(t *testing.T) {
	app, g := startGame(t)
	play(app, g, &keyboard{app: app}, newPilot(winRoute[:11]), 3*time.Minute)
	w := g.world
	if w.savePoint != "ember_save" {
		t.Fatalf("the route stopped at save point %q", w.savePoint)
	}
	saved := w.progress()

	entries := map[string]string{}
	storage := app.Storage()
	for _, k := range storage.Keys() {
		entries[k], _ = storage.GetItem(k)
	}
	if len(entries) == 0 {
		t.Fatal("nothing was saved")
	}
	_, g2 := startGame(t, nsgotest.Storage(entries))
	w2 := g2.world
	if got := w2.progress(); !reflect.DeepEqual(got, saved) {
		t.Fatalf("after the relaunch the progress is %+v, want %+v", got, saved)
	}
	if w2.room() != "b_gate" || !w2.has("double_jump") || w2.wmap.Status("a_canopy") != worldmap.Visited {
		t.Errorf("relaunched in room %s holding %q with a_canopy %v", w2.room(), w2.abilities, w2.wmap.Status("a_canopy"))
	}

	// New game from the pause screen forgets the save.
	app3, g3 := startGame(t, nsgotest.Storage(entries))
	app3.Press("id:pause-button")
	app3.Advance(frame)
	app3.Find("id:explored-hollow")
	app3.Press("id:new-game")
	app3.Advance(2 * frame)
	if g3.world.room() != "a_entry" || len(g3.world.abilities) != 0 {
		t.Errorf("New game started in room %s holding %q", g3.world.room(), g3.world.abilities)
	}
	if keys := app3.Storage().Keys(); len(keys) != 0 {
		for _, k := range keys {
			if strings.HasPrefix(k, settingsKey) {
				continue
			}
			if v, _ := app3.Storage().GetItem(k); v != "" {
				t.Errorf("New game left %s in storage", k)
			}
		}
	}
}

// TestPauseShowsTheWorldMap opens the pause screen from the keyboard and checks the explored counts and abilities it lists.
func TestPauseShowsTheWorldMap(t *testing.T) {
	app, g := startGame(t)
	play(app, g, &keyboard{app: app}, newPilot(winRoute[:3]), time.Minute)
	app.Key("escape")
	app.Advance(frame)
	if !g.paused.GetUntracked() {
		t.Fatal("Escape did not pause")
	}
	app.Find("text:Mossy Hollow: 3 of 6 rooms")
	app.Find("text:Ember Deep: 0 of 6 rooms")
	app.Find("text:No abilities yet")
	app.Press("id:resume")
	app.Advance(frame)
	if g.paused.GetUntracked() {
		t.Error("Resume did not resume")
	}
}
