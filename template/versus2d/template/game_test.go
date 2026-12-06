package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// withRules plays the test with r in place of the game's rules.
func withRules(t *testing.T, r *rules) {
	saved := Rules
	Rules = r
	t.Cleanup(func() { Rules = saved })
}

// launchGame starts the game as a player opens it, before dismissing the first-launch prompt.
func launchGame(t *testing.T, l Launch, opts ...nsgotest.Option) (*nsgotest.App, *versusGame) {
	t.Helper()
	var g *versusGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWithHook(cx, l, func(x *versusGame) { g = x })
	}, append([]nsgotest.Option{nsgotest.Size(960, 540)}, opts...)...)
	app.Advance(3 * tick)
	if g == nil {
		t.Fatal("the game did not start")
	}
	return app, g
}

// startGame starts the game for launch l, dismisses the first-launch prompt, and returns the app and the game on the title screen.
func startGame(t *testing.T, l Launch, opts ...nsgotest.Option) (*nsgotest.App, *versusGame) {
	t.Helper()
	app, g := launchGame(t, l, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * tick)
	}
	return app, g
}

// untilResult advances, calling each before every step, until the result screen shows, and returns its text.
func untilResult(t *testing.T, app *nsgotest.App, g *versusGame, each func(m *Match)) string {
	t.Helper()
	for range 30000 {
		if g.scr == screenResult {
			return app.Find("id:result").Text
		}
		if m := g.match(); m != nil && each != nil {
			each(m)
		}
		app.Advance(tick)
	}
	t.Fatal("the match did not end")
	return ""
}

// tapping holds a control on for six steps and off for six, so the fixed-step loop sees each press.
func tapping(m *Match) bool { return m.Tick/6%2 == 0 }

func TestKeyboardPlaysALocalMatchToAWin(t *testing.T) {
	withRules(t, quickRules(300, 2))
	app, g := startGame(t, Launch{Server: defaultServer})
	app.Press("id:local")
	if g.scr != screenFight || g.local == nil {
		t.Fatal("Local versus did not start a match")
	}
	app.Advance(tick)
	if got := app.Find("id:banner").Text; got != "Round 1" {
		t.Fatalf("banner %q, want Round 1", got)
	}
	app.KeyDown("d")
	held := false
	got := untilResult(t, app, g, func(m *Match) {
		if tapping(m) != held {
			held = !held
			if held {
				app.KeyDown("k")
			} else {
				app.KeyUp("k")
			}
		}
	})
	app.KeyUp("d")
	if held {
		app.KeyUp("k")
	}
	if want := Rules.kits[0].spec.Name + " wins"; got != want {
		t.Fatalf("result %q, want %q", got, want)
	}
	app.Press("id:rematch")
	if g.scr != screenFight || g.local.Tick > 1 {
		t.Fatal("Rematch did not start a new match")
	}
	app.Press("id:leave-match")
	if g.scr != screenTitle || g.local != nil || !app.Exists("id:title-menu") {
		t.Fatal("Leave did not go back to the title screen")
	}
}

func TestControllerPlaysPlayerTwoToAWin(t *testing.T) {
	withRules(t, quickRules(300, 1))
	app, g := startGame(t, Launch{Server: defaultServer})
	app.ConnectGamepad(1, "Pad one")
	app.ConnectGamepad(2, "Pad two")
	app.Advance(2 * tick)
	app.Press("id:local")
	// The second controller plays player 2, who walks left toward player 1 and strikes.
	app.SetGamepadButton(2, gamepad.ButtonDPadLeft, 1)
	got := untilResult(t, app, g, func(m *Match) {
		v := float32(0)
		if tapping(m) {
			v = 1
		}
		app.SetGamepadButton(2, gamepad.ButtonNorth, v)
	})
	if want := Rules.kits[1].spec.Name + " wins"; got != want {
		t.Fatalf("result %q, want %q", got, want)
	}
}

func TestTouchPlaysALocalMatchToAWin(t *testing.T) {
	withRules(t, quickRules(300, 1))
	app, g := startGame(t, Launch{Server: defaultServer}, nsgotest.Idiom(core.IdiomPhone))
	app.Press("id:local")
	app.Advance(2 * tick)
	frame := func(id string) core.Point {
		for _, c := range g.touch[0].Controls() {
			if c.ID == id {
				return core.Point{X: c.Frame.Origin.X + c.Frame.Size.Width/2, Y: c.Frame.Origin.Y + c.Frame.Size.Height/2}
			}
		}
		t.Fatalf("no touch control %s", id)
		return core.Point{}
	}
	stick := frame("p1-move")
	move := app.Touch("id:arena", stick)
	move.Move(core.Point{X: stick.X + 45, Y: stick.Y})
	heavy := frame("p1-heavy")
	var finger *nsgotest.Finger
	got := untilResult(t, app, g, func(m *Match) {
		switch {
		case tapping(m) && finger == nil:
			finger = app.Touch("id:arena", heavy)
		case !tapping(m) && finger != nil:
			finger.Lift()
			finger = nil
		}
	})
	move.Lift()
	if want := Rules.kits[0].spec.Name + " wins"; got != want {
		t.Fatalf("result %q, want %q", got, want)
	}
}

func TestNetcodePanelToggles(t *testing.T) {
	app, _ := startGame(t, Launch{Server: defaultServer})
	app.Press("id:local")
	if app.Exists("id:netcode") {
		t.Fatal("the netcode panel shows before F3")
	}
	app.KeyDown("f3")
	app.Advance(2 * tick)
	app.KeyUp("f3")
	app.Advance(2 * tick)
	if got := app.Find("id:netcode").Text; got != "Local match: no netcode" {
		t.Fatalf("netcode panel %q", got)
	}
}

func TestNetcodePanelTogglesByTouchAndController(t *testing.T) {
	app, _ := startGame(t, Launch{Server: defaultServer}, nsgotest.Idiom(core.IdiomPhone))
	app.ConnectGamepad(1, "Pad one")
	app.Advance(2 * tick)
	app.Press("id:local")
	app.Press("id:netcode-toggle")
	app.Advance(2 * tick)
	if !app.Exists("id:netcode") {
		t.Fatal("the Netcode button did not show the panel")
	}
	app.SetGamepadButton(1, gamepad.ButtonBack, 1)
	app.Advance(2 * tick)
	app.SetGamepadButton(1, gamepad.ButtonBack, 0)
	app.Advance(2 * tick)
	if app.Exists("id:netcode") {
		t.Fatal("the controller's Back button did not hide the panel")
	}
}

func TestParseLaunchAndInviteLinks(t *testing.T) {
	l := parseLaunch([]string{"-server", "ws://example.com/versus", "-room", "abcde"})
	if l.Server != "ws://example.com/versus" || l.Room != "ABCDE" || l.Serve != "" {
		t.Fatalf("parseLaunch = %+v", l)
	}
	if l := parseLaunch([]string{"-test.v"}); l.Server != defaultServer || l.Room != "" {
		t.Fatalf("an unreadable command line gave %+v, want the defaults", l)
	}
	link, err := InviteLink("https://play.example.com/game/?server=wss://relay.example.com", "QW3RT")
	if err != nil {
		t.Fatal(err)
	}
	if code, ok := RoomFromInvite(link); !ok || code != "QW3RT" {
		t.Fatalf("RoomFromInvite(%q) = %q, %v", link, code, ok)
	}
	if l := (Launch{Server: defaultServer}).withLink(link); l.Room != "QW3RT" || l.Server != "wss://relay.example.com" {
		t.Fatalf("withLink = %+v", l)
	}
	for range 20 {
		if c := NewRoomCode(); len(c) != codeLen || NormalizeCode(c) != c {
			t.Fatalf("NewRoomCode = %q", c)
		}
	}
}
