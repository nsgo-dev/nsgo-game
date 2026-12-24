package main

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// testSeed seeds every run the tests start, so they play the same runs each time.
const testSeed = 3

// harness is the app under test with its shell and the play pages it mounted, the latest last.
type harness struct {
	t     *testing.T
	app   *nsgotest.App
	s     *shell
	plays []*play
	// mounted is each play page's run as the page mounted, before its loop stepped.
	mounted []snapshot
}

// onDesktop is a desktop environment, where controls take the keyboard focus for Tab, Return and Space and for a controller's focus navigation.
var onDesktop = nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true})

// rowValue is the text of the last text view inside the view selected, such as a form row's value.
func rowValue(t *testing.T, app *nsgotest.App, selector string) string {
	t.Helper()
	var last string
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		if v.Kind == nsgotest.KindText {
			last = v.Text
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(app.Find(selector))
	return last
}

// launch starts the app as a player opens it on a phone-sized screen, before dismissing the first-launch prompt.
func launch(t *testing.T, opts ...nsgotest.Option) *harness {
	t.Helper()
	h := &harness{t: t}
	h.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, func(s *shell) {
			h.s = s
			s.newSeed = func() uint64 { return testSeed }
			s.onPlay = func(p *play) {
				h.plays = append(h.plays, p)
				h.mounted = append(h.mounted, snap(p.run))
			}
		})
	}, append([]nsgotest.Option{nsgotest.Size(390, 780)}, opts...)...)
	h.app.Advance(step)
	return h
}

// start starts the app on a phone-sized screen and continues past the first-launch prompt onto Home.
func start(t *testing.T, opts ...nsgotest.Option) *harness {
	t.Helper()
	h := launch(t, opts...)
	if h.app.Exists("id:first-launch-continue") {
		h.app.Press("id:first-launch-continue")
		h.app.Advance(2 * step)
	}
	h.app.Find("id:home")
	return h
}

// game is the latest play page.
func (h *harness) game() *play {
	h.t.Helper()
	if len(h.plays) == 0 {
		h.t.Fatal("no play page mounted")
	}
	return h.plays[len(h.plays)-1]
}

// top reports which page is on top of the stack.
func (h *harness) top() page {
	routes := h.s.nav.Routes()
	return routes[len(routes)-1].page
}

func (h *harness) expectTop(want page, what string) {
	h.t.Helper()
	h.app.Advance(2 * step)
	if got := h.top(); got != want {
		h.t.Fatalf("%s: page %d is on top, want %d", what, got, want)
	}
}

// pressPad presses and lets go of a controller button.
func (h *harness) pressPad(b gamepad.Button) {
	h.app.SetGamepadButton(1, b, 1)
	h.app.Advance(2 * step)
	h.app.SetGamepadButton(1, b, 0)
	h.app.Advance(2 * step)
}

// playToTheEnd plays on until the run ends, failing after two minutes of play.
func (h *harness) playToTheEnd() {
	h.t.Helper()
	p := h.game()
	for range 120 {
		if p.over.GetUntracked() {
			return
		}
		h.app.Advance(time.Second)
	}
	h.t.Fatalf("the run had not ended after two minutes: score %d", p.run.Score)
}

// keep returns the app's storage, to start the app again on it.
func keep(app *nsgotest.App) map[string]string {
	kept := map[string]string{}
	st := app.Storage()
	for _, k := range st.Keys() {
		kept[k], _ = st.GetItem(k)
	}
	return kept
}

// TestTouchPlaythroughUpdatesStats plays from Home to a finished run by touch, steering with a finger held and slid on the arena, and checks that the run counts in Stats.
func TestTouchPlaythroughUpdatesStats(t *testing.T) {
	h := start(t)
	h.app.Press("id:play")
	h.expectTop(pagePlay, "tapping Play")
	p := h.game()

	arena := h.app.Find("id:arena").Frame
	finger := h.app.Touch("id:arena", core.Point{X: arena.Size.Width * 0.1, Y: arena.Size.Height / 2})
	h.app.Advance(time.Second / 2)
	if !(p.run.ShipX < gameTuning.Arena.Width/2) {
		t.Fatalf("a finger held on the arena's left did not steer the ship left before it lifted: x %v", p.run.ShipX)
	}
	x := p.run.ShipX
	finger.Move(core.Point{X: arena.Size.Width * 0.9, Y: arena.Size.Height / 2})
	h.app.Advance(time.Second / 2)
	if !(p.run.ShipX > x) {
		t.Fatalf("the ship did not follow the finger sliding right: x %v from %v", p.run.ShipX, x)
	}
	finger.Lift()
	h.playToTheEnd()
	h.app.Find("id:result")
	score, played := p.run.Score, p.run.elapsed(stepRate)
	if st := h.s.stats.GetUntracked(); st.Runs != 1 || st.Best != score || st.playTime() != played.Truncate(time.Millisecond) {
		t.Fatalf("stats after one run = %+v, want one run, best %d, %v played", st, score, played)
	}
	if h.s.hasRun.GetUntracked() {
		t.Fatal("a finished run was offered as Continue")
	}

	h.app.Press("id:result-home")
	h.expectTop(pageHome, "tapping Home on the result card")
	if h.app.Exists("id:continue") {
		t.Fatal("Home offers Continue after a finished run")
	}
	h.app.Press("id:open-stats")
	h.expectTop(pageStats, "tapping Stats")
	if got := rowValue(t, h.app, "id:stats-best"); got != fmt.Sprint(score) {
		t.Fatalf("Stats shows best %q, want %d", got, score)
	}
	if got := rowValue(t, h.app, "id:stats-runs"); got != "1" {
		t.Fatalf("Stats shows %q runs, want 1", got)
	}
	if got := rowValue(t, h.app, "id:stats-time"); got != formatPlayTime(played) {
		t.Fatalf("Stats shows %q played, want %s", got, formatPlayTime(played))
	}
}

// TestKeyboardSettingsOverTheGame opens Settings over a run with the keyboard, checks that the loop and the mixer pause under it, turns the master volume down and rebinds Move left, and checks both hold once the game is on top again.
func TestKeyboardSettingsOverTheGame(t *testing.T) {
	h := start(t, onDesktop)
	h.app.Focus("id:play")
	h.app.Key("enter")
	h.expectTop(pagePlay, "Return on Play")
	p := h.game()
	h.app.Advance(time.Second / 2)

	h.app.Key("o")
	h.expectTop(pageSettings, "O during a run")
	steps := p.run.Steps
	h.app.Advance(time.Second)
	if p.run.Steps != steps || !p.loop.Paused || !h.s.mixer.Paused() {
		t.Fatalf("under Settings the run stepped from %d to %d (loop paused %v, mixer paused %v)", steps, p.run.Steps, p.loop.Paused, h.s.mixer.Paused())
	}

	before := h.s.mixer.Master()
	h.app.Focus("id:volume-master")
	h.app.Key("left")
	h.app.Advance(step)
	if got := h.s.mixer.Master(); !(math.Abs(float64(got)-float64(before-0.05)) <= 1e-3) {
		t.Fatalf("master volume = %v after Left on its slider, want %v", got, before-0.05)
	}

	h.app.Press("id:tab-controls")
	h.app.Advance(step)
	h.app.Focus("id:bind-left-keyboard")
	h.app.Key("enter")
	h.app.Advance(2 * step)
	h.app.Find("text:Press a key")
	h.app.Key("j")
	h.app.Advance(step)
	if got := h.s.settings.GetUntracked().Bindings[actionLeft]; len(got) == 0 || got[0] != "key:j" {
		t.Fatalf("Move left's bindings = %q after pressing J, want key:j first", got)
	}

	h.app.Key("escape")
	h.expectTop(pagePlay, "Escape on Settings")
	if p.loop.Paused || h.s.mixer.Paused() {
		t.Fatal("the game stayed paused on top of the stack")
	}
	x := p.run.ShipX
	h.app.KeyDown("j")
	h.app.Advance(time.Second / 4)
	h.app.KeyUp("j")
	if !(p.run.ShipX < x) {
		t.Fatalf("J, rebound to Move left, did not steer left: x %v from %v", p.run.ShipX, x)
	}
	if p.run.Steps <= steps {
		t.Fatal("the run did not step again once on top")
	}
}

// TestRebindingTakesThePositionToo rebinds Move right to A, which game.yaml binds to Move left by position (keycode:KeyA), and checks that A then moves the ship right alone.
func TestRebindingTakesThePositionToo(t *testing.T) {
	h := start(t, onDesktop)
	h.app.Focus("id:play")
	h.app.Key("enter")
	h.expectTop(pagePlay, "Return on Play")
	p := h.game()

	h.app.Key("o")
	h.expectTop(pageSettings, "O during a run")
	h.app.Press("id:tab-controls")
	h.app.Advance(step)
	h.app.Focus("id:bind-right-keyboard")
	h.app.Key("enter")
	h.app.Advance(2 * step)
	h.app.KeyCode("KeyA")
	h.app.Advance(step)
	bindings := h.s.settings.GetUntracked().Bindings
	if got := bindings[actionRight]; len(got) == 0 || got[0] != "key:a" {
		t.Fatalf("Move right's bindings = %q after pressing A, want key:a first", got)
	}
	if got := bindings[actionLeft]; slices.Contains(got, "keycode:KeyA") || slices.Contains(got, "key:a") {
		t.Fatalf("Move left kept A after it was bound to Move right: %q", got)
	}

	h.app.Key("escape")
	h.expectTop(pagePlay, "Escape on Settings")
	x := p.run.ShipX
	h.app.KeyCodeDown("KeyA")
	h.app.Advance(time.Second / 4)
	h.app.KeyCodeUp("KeyA")
	if !(p.run.ShipX > x) {
		t.Fatalf("A, rebound to Move right, did not steer right: x %v from %v", p.run.ShipX, x)
	}
}

// TestDisposedUnderSettingsLeavesTheMixerRunning pops back to Home while Settings covers the game, which disposes the paused play page, and checks the next run's sound is not left paused.
func TestDisposedUnderSettingsLeavesTheMixerRunning(t *testing.T) {
	h := start(t)
	h.app.Press("id:play")
	h.expectTop(pagePlay, "tapping Play")
	h.app.Press("id:game-settings")
	h.expectTop(pageSettings, "tapping Settings in the game's header")
	if !h.s.mixer.Paused() {
		t.Fatal("the mixer played on under Settings")
	}
	h.s.nav.PopToRoot()
	h.expectTop(pageHome, "popping to the root")
	if h.s.mixer.Paused() {
		t.Fatal("the mixer stayed paused after the covered play page was disposed")
	}
	h.app.Press("id:play")
	h.expectTop(pagePlay, "tapping Play again")
	if h.s.mixer.Paused() {
		t.Fatal("the next run's mixer is paused")
	}
}

// TestControllerLeavesAndContinues plays with a controller: it opens Play by focus navigation, rebinds Move left to West under Settings, steers with it, leaves the game with East, which stops its loop and keeps the run, and continues the run from Home.
func TestControllerLeavesAndContinues(t *testing.T) {
	h := start(t, onDesktop)
	h.app.ConnectGamepad(1, "Xbox Wireless Controller")
	h.app.Advance(2 * step)
	h.pressPad(gamepad.ButtonDPadDown)
	h.pressPad(gamepad.ButtonSouth)
	h.expectTop(pagePlay, "South on the first control of Home")
	p := h.game()

	h.pressPad(gamepad.ButtonStart)
	h.expectTop(pageSettings, "Start during a run")
	h.app.Press("id:tab-controls")
	h.app.Advance(step)
	h.app.Focus("id:bind-left-controller")
	h.pressPad(gamepad.ButtonSouth)
	h.app.Find("text:Press a button")
	h.pressPad(gamepad.ButtonWest)
	if got := h.s.settings.GetUntracked().Bindings[actionLeft]; len(got) == 0 || got[0] != "gamepad:west" {
		t.Fatalf("Move left's bindings = %q after pressing West, want gamepad:west first", got)
	}
	h.pressPad(gamepad.ButtonEast)
	h.expectTop(pagePlay, "East on Settings")

	x := p.run.ShipX
	h.app.SetGamepadButton(1, gamepad.ButtonWest, 1)
	h.app.Advance(time.Second / 4)
	h.app.SetGamepadButton(1, gamepad.ButtonWest, 0)
	if !(p.run.ShipX < x) {
		t.Fatalf("West, rebound to Move left, did not steer left: x %v from %v", p.run.ShipX, x)
	}

	h.app.Advance(time.Second)
	h.pressPad(gamepad.ButtonEast)
	h.expectTop(pageHome, "East during a run")
	if !p.cx.Disposed() {
		t.Fatal("the play page's scope outlived its route")
	}
	kept := snap(p.run)
	h.app.Advance(time.Second)
	if snap(p.run).Steps != kept.Steps {
		t.Fatal("the loop stepped after its page left")
	}
	h.app.Find("id:continue")

	h.app.Press("id:continue")
	h.expectTop(pagePlay, "tapping Continue")
	resumed := h.game()
	if resumed == p {
		t.Fatal("Continue did not mount a new play page")
	}
	if got := h.mounted[len(h.mounted)-1]; got.Steps != kept.Steps || got.Score != kept.Score || got.ShipX != kept.ShipX || got.RNG != kept.RNG {
		t.Fatalf("Continue restored %+v, want the run left at %+v", got, kept)
	}
}

// TestSettingsAndStatsSurviveARelaunch changes settings, finishes a run and starts the app again on its storage: the settings hold in the store, the mixer and the assists, and the stats hold.
func TestSettingsAndStatsSurviveARelaunch(t *testing.T) {
	h := start(t)
	h.app.Press("id:open-settings")
	h.expectTop(pageSettings, "tapping Settings")
	h.app.Press("id:mute")
	h.app.Press("id:tab-language")
	h.app.Advance(step)
	h.app.Press("id:language-zh")
	h.app.Advance(step)
	h.app.Find("text:设置")
	h.s.nav.Pop(1)
	h.expectTop(pageHome, "going back from Settings")
	h.app.Press("id:play")
	h.expectTop(pagePlay, "tapping Play")
	h.playToTheEnd()
	want := h.s.stats.GetUntracked()

	h = start(t, nsgotest.Storage(keep(h.app)))
	st := h.s.settings.GetUntracked()
	if !st.Audio.Muted || st.Locale != "zh" || !h.s.assist.CaptionsEnabled() {
		t.Fatalf("relaunched settings: muted %v, locale %q, captions %v", st.Audio.Muted, st.Locale, h.s.assist.CaptionsEnabled())
	}
	if got := h.s.mixer.Master(); got != 0 || st.Audio.Master != 1 {
		t.Fatalf("muted, the mixer plays at master %v and the settings keep %v, want 0 and the level to unmute to, 1", got, st.Audio.Master)
	}
	if got := h.app.Find("id:home-title").Text; got != "彗星捕手" {
		t.Fatalf("relaunched Home's title = %q, want it in Chinese", got)
	}
	if got := h.s.stats.GetUntracked(); got != want || got.Runs != 1 {
		t.Fatalf("relaunched stats = %+v, want %+v", got, want)
	}
}

// TestCaptionsAndReducedMotionReachTheGame turns motion down in Settings and checks the game captions a caught star (with captions on from first launch) and does not shake on a crash.
func TestCaptionsAndReducedMotionReachTheGame(t *testing.T) {
	h := start(t)
	h.app.Press("id:open-settings")
	h.expectTop(pageSettings, "tapping Settings")
	h.app.Press("id:tab-accessibility")
	h.app.Advance(step)
	h.app.Press("id:reduce-motion")
	h.s.nav.Pop(1)
	h.expectTop(pageHome, "going back from Settings")
	h.app.Press("id:play")
	h.expectTop(pagePlay, "tapping Play")
	p := h.game()
	p.run.NextSpawn = 1e9
	p.run.Items = []item{{X: p.run.ShipX, Y: gameTuning.Ship.Line - 1, Speed: 1, Star: true}}
	h.app.Advance(2 * step)
	h.app.Find("text:Star caught")
	p.run.Items = []item{{X: p.run.ShipX, Y: gameTuning.Ship.Line - 1, Speed: 1}}
	h.app.Advance(2 * step)
	if !p.over.GetUntracked() || p.shake != 0 {
		t.Fatalf("a crash with reduced motion: over %v, shake %d", p.over.GetUntracked(), p.shake)
	}
	h.app.Find("text:Comet hit")
}

// TestBackLeavesTheResultCard ends a run and leaves its result card with Backspace, as Back leaves during a run, and with a controller's East, which leaves once.
func TestBackLeavesTheResultCard(t *testing.T) {
	h := start(t, onDesktop)
	h.app.ConnectGamepad(1, "Xbox Wireless Controller")
	for _, leave := range []struct {
		what string
		do   func()
	}{
		{"Backspace on the result card", func() { h.app.Key("backspace") }},
		{"East on the result card", func() { h.pressPad(gamepad.ButtonEast) }},
	} {
		h.app.Press("id:play")
		h.expectTop(pagePlay, "tapping Play")
		p := h.game()
		p.run.NextSpawn = 1e9
		p.run.Items = []item{{X: p.run.ShipX, Y: gameTuning.Ship.Line - 1, Speed: 1}}
		h.app.Advance(2 * step)
		h.app.Find("id:result")
		leave.do()
		h.expectTop(pageHome, leave.what)
		if got := len(h.s.nav.Routes()); got != 1 {
			t.Fatalf("%s left %d routes, want Home alone", leave.what, got)
		}
	}
}
