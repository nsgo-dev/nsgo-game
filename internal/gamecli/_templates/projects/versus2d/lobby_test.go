//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// stepPeer steps a client that is not on screen, readying it once it has an opponent, for use inside waitGame.
func stepPeer(t *testing.T, o *Online, ready bool) {
	t.Helper()
	if ready && o.Opponent() != 0 {
		o.Ready()
	}
	if err := o.Step(0, tick); err != nil {
		t.Fatal(err)
	}
}

// waitGame steps app's frames in real time until cond holds, failing after timeout. The game loop asks for every frame, which nsgotest's WaitUntil counts as work to run at once, so it would spend its virtual time before the relay, on other goroutines, answers.
func waitGame(t *testing.T, app *nsgotest.App, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("the condition did not hold after %v\n%s", timeout, app.Dump())
		}
		app.Advance(tick)
		time.Sleep(time.Millisecond)
	}
}

// waitView is waitGame until selector matches a view.
func waitView(t *testing.T, app *nsgotest.App, selector string, timeout time.Duration) {
	t.Helper()
	waitGame(t, app, timeout, func() bool { return app.Exists(selector) })
}

// TestLobbyCreatesARoomPlaysAndRematches creates a room on the title screen, has a second client join it by the code shown, readies both, wins the match with one heavy, and plays a rematch.
func TestLobbyCreatesARoomPlaysAndRematches(t *testing.T) {
	url := startRelay(t)
	withRules(t, quickRules(1, 1))
	app, g := startGame(t, Launch{Server: url})
	app.Press("id:create")
	waitView(t, app, "id:room-code", 5*time.Second)
	code := g.online.Code()
	if got := app.Find("id:room-code").Text; got != "Room "+code {
		t.Fatalf("room code %q, want Room %s", got, code)
	}
	guest := winOnlineMatch(t, app, g, url)
	app.Press("id:rematch")
	waitView(t, app, "text:Waiting for the opponent…", 5*time.Second)
	waitGame(t, app, 5*time.Second, func() bool { stepPeer(t, guest, true); return g.scr == screenFight })
	if g.online.Sim.Round != 1 || guest.State() != StatePlaying {
		t.Fatalf("the rematch did not start a new match on both sides: round %d, guest %v", g.online.Sim.Round, guest.State())
	}
}

// winOnlineMatch has a second client join the room on screen, readies both, wins the match with the keyboard and returns the client.
func winOnlineMatch(t *testing.T, app *nsgotest.App, g *versusGame, url string) *Online {
	t.Helper()
	guest := dial(t, url, g.online.Code(), Rules)
	waitGame(t, app, 5*time.Second, func() bool { stepPeer(t, guest, false); return app.Exists("id:ready") })
	app.Press("id:ready")
	waitGame(t, app, 5*time.Second, func() bool { stepPeer(t, guest, true); return g.scr == screenFight })
	app.KeyDown("d")
	held := false
	waitGame(t, app, 20*time.Second, func() bool {
		stepPeer(t, guest, false)
		if m := g.match(); m != nil && tapping(m) != held {
			held = !held
			if held {
				app.KeyDown("k")
			} else {
				app.KeyUp("k")
			}
		}
		return g.scr == screenResult
	})
	app.KeyUp("d")
	if held {
		app.KeyUp("k")
	}
	if got := app.Find("id:result").Text; got != "You win" {
		t.Fatalf("result %q, want You win", got)
	}
	return guest
}

// TestLobbyGreetsANewOpponentAfterAMatch has the opponent leave after a match and a third client join the room: the host shows the room with the newcomer, not the last match's result.
func TestLobbyGreetsANewOpponentAfterAMatch(t *testing.T) {
	url := startRelay(t)
	withRules(t, quickRules(1, 1))
	app, g := startGame(t, Launch{Server: url})
	app.Press("id:create")
	waitView(t, app, "id:room-code", 5*time.Second)
	guest := winOnlineMatch(t, app, g, url)
	_ = guest.Close()
	waitView(t, app, "text:Waiting for an opponent…", 5*time.Second)
	third := dial(t, url, g.online.Code(), Rules)
	waitGame(t, app, 5*time.Second, func() bool { stepPeer(t, third, false); return g.online.Opponent() == third.LocalID() })
	waitView(t, app, "text:/^Player \\d+ joined$/", 5*time.Second)
	if g.scr != screenRoom || g.online.State() != StateLobby || g.online.Sim != nil || app.Exists("id:result") {
		t.Fatalf("screen %v, state %v; want the room's lobby for the new opponent", g.scr, g.online.State())
	}
}

func TestLobbyJoinsARoomByItsCode(t *testing.T) {
	url := startRelay(t)
	host := dial(t, url, "HSTAB", Rules)
	app, g := startGame(t, Launch{Server: url})
	app.Type("id:code", "hstab")
	app.Press("id:join")
	waitView(t, app, "text:Room HSTAB", 5*time.Second)
	waitGame(t, app, 5*time.Second, func() bool { stepPeer(t, host, false); return host.Opponent() != 0 && g.online.Opponent() != 0 })
	waitView(t, app, "text:/^Player \\d+ joined$/", 5*time.Second)
	app.Press("id:leave")
	waitView(t, app, "id:title-menu", 5*time.Second)
}

func TestLobbyJoinsTheInviteLinksRoomOnStart(t *testing.T) {
	url := startRelay(t)
	host := dial(t, url, "LNKSB", Rules)
	app, g := startGame(t, Launch{Server: defaultServer}.withLink("https://play.example.com/?room=LNKSB&server="+url))
	waitView(t, app, "text:Room LNKSB", 5*time.Second)
	waitGame(t, app, 5*time.Second, func() bool { stepPeer(t, host, false); return host.Opponent() == g.online.LocalID() })
}

func TestLobbyReportsAFullRoom(t *testing.T) {
	url := startRelay(t)
	dial(t, url, "FULLR", Rules)
	dial(t, url, "FULLR", Rules)
	app, _ := startGame(t, Launch{Server: url, Room: "FULLR"})
	waitView(t, app, "text:/^Could not join room FULLR: .*session full/", 5*time.Second)
}
