//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// netConfig is a two-player room ticking at 50 Hz, with a two-second grace period, a five-tick revive within 15 units and a ten-tick respawn. Players move two units a tick in testConfig's arena, from spawn points within reach of each other, and the objective clears after five ticks held.
var netConfig = CoopConfig{
	Version: 1, TickRate: 50, MaxPlayers: 2, RejoinGrace: 2 * time.Second,
	ReviveTicks: 5, ReviveRadius: 15, RespawnTicks: 10, MoveSpeed: 100,
	Arena:     testConfig.Arena,
	Spawns:    testConfig.Spawns,
	Objective: Objective{At: Point{X: 50, Y: 50}, Radius: 5, HoldTicks: 5},
}

// testServer is a SessionServer on a real WebSocket listener, with the membership changes it reported.
type testServer struct {
	*SessionServer
	url string

	mu     sync.Mutex
	events []Membership
}

func startServer(t *testing.T, cfg CoopConfig) *testServer {
	t.Helper()
	ws, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{GracePeriod: cfg.RejoinGrace})
	if err != nil {
		t.Fatal(err)
	}
	ts := &testServer{url: "ws://" + ws.Addr().String() + "/coop"}
	ts.SessionServer, err = NewSessionServer(ws, cfg, func(m Membership) {
		ts.mu.Lock()
		ts.events = append(ts.events, m)
		ts.mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ts.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = ws.Close()
	})
	return ts
}

// saw reports whether the server reported m.
func (ts *testServer) saw(m Membership) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return slices.Contains(ts.events, m)
}

// roomOf returns the code of the room the server first seated a player in, and whether it seated one.
func (ts *testServer) roomOf() (string, bool) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, m := range ts.events {
		if m.Kind == MemberJoined {
			return m.Code, true
		}
	}
	return "", false
}

// sawKind reports whether the server reported a change of kind.
func (ts *testServer) sawKind(kind MembershipKind) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return slices.ContainsFunc(ts.events, func(m Membership) bool { return m.Kind == kind })
}

// proxy forwards TCP connections to a server, so a test can cut them the way a lost network does: without a WebSocket close frame.
type proxy struct {
	ln     net.Listener
	mu     sync.Mutex
	conns  []net.Conn
	target string
}

func startProxy(t *testing.T, serverURL string) (*proxy, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(serverURL, "ws://")
	host, path, _ := strings.Cut(host, "/")
	p := &proxy{ln: ln, target: host}
	go p.serve()
	t.Cleanup(func() { _ = ln.Close(); p.cut() })
	return p, "ws://" + ln.Addr().String() + "/" + path
}

func (p *proxy) serve() {
	for {
		in, err := p.ln.Accept()
		if err != nil {
			return
		}
		out, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = in.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, in, out)
		p.mu.Unlock()
		go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
		go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
	}
}

// cut closes every connection through the proxy; new ones still go through.
func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

// memStore is a ResumeStore in memory, as core.Storage is in a test.
type memStore map[string]string

func (m memStore) GetItem(k string) (string, bool) { v, ok := m[k]; return v, ok }
func (m memStore) SetItem(k, v string) error       { m[k] = v; return nil }
func (m memStore) RemoveItem(k string)             { delete(m, k) }

func open(t *testing.T, url, code string, store ResumeStore) *Session {
	t.Helper()
	saved, _ := LoadResume(store)
	s, err := OpenSession(url, code, saved, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.tr.Close() })
	return s
}

// until steps every session until cond holds, failing the test after five seconds.
func until(t *testing.T, what string, cond func() bool, sessions ...*Session) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		for _, s := range sessions {
			if err := s.Step(); err != nil {
				t.Fatalf("step: %v", err)
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitApp steps app's frames in real time until cond holds, failing after five seconds. The room's game loop asks for every frame, which nsgotest's WaitUntil counts as work to run at once, so it would spend its virtual time before the server, on other goroutines, answers.
func waitApp(t *testing.T, app *nsgotest.App, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the room screen\n%s", app.Dump())
		}
		app.Advance(time.Second / 60)
		time.Sleep(time.Millisecond)
	}
}

// waitView is waitApp until selector matches a view.
func waitView(t *testing.T, app *nsgotest.App, selector string) {
	t.Helper()
	waitApp(t, app, func() bool { return app.Exists(selector) })
}

func seated(s *Session) func() bool {
	return func() bool { _, ok := s.Client().Seated(); return ok }
}

// viewOf returns how peer looks in s's latest view.
func viewOf(s *Session, peer netplay.PeerID) (ViewPlayer, bool) {
	v, ok := s.Client().View()
	if !ok {
		return ViewPlayer{}, false
	}
	for _, p := range v.Players {
		if p.ID == peer {
			return p, true
		}
	}
	return ViewPlayer{}, false
}

func you(s *Session) netplay.PeerID { id, _ := s.Client().Seated(); return id }

// steer sets s's input toward where target stands in s's view, and reports whether s's player is within reach of them.
func steer(s *Session, target netplay.PeerID, reach float32) bool {
	me, ok := viewOf(s, you(s))
	to, found := viewOf(s, target)
	if !ok || !found {
		return false
	}
	dx, dy := to.X-me.X, to.Y-me.Y
	var in Input
	switch {
	case dx > 1:
		in |= MoveRight
	case dx < -1:
		in |= MoveLeft
	}
	switch {
	case dy > 1:
		in |= MoveDown
	case dy < -1:
		in |= MoveUp
	}
	s.Client().SetInput(in)
	return dx*dx+dy*dy <= reach*reach
}

// rulesPlayer returns how the server's rules hold the player with peer in the room with code.
func rulesPlayer(srv *testServer, code string, peer netplay.PeerID) (Player, bool) {
	st, ok := srv.Rules().Room(code)
	if !ok {
		return Player{}, false
	}
	return st.Player(PlayerID(peer))
}

func TestTwoClientsJoinOneRoomByCode(t *testing.T) {
	srv := startServer(t, netConfig)
	a := open(t, srv.url, "", memStore{})
	until(t, "the host is seated", seated(a), a)
	code := a.Client().Code()
	if len(code) != 6 {
		t.Fatalf("room code %q, want six characters", code)
	}
	b := open(t, srv.url, code, memStore{})
	until(t, "the guest is seated", seated(b), a, b)
	until(t, "both views list both players", func() bool {
		va, oka := a.Client().View()
		vb, okb := b.Client().View()
		return oka && okb && len(va.Players) == 2 && len(vb.Players) == 2
	}, a, b)
	va, _ := a.Client().View()
	vb, _ := b.Client().View()
	if va.You != you(a) || vb.You != you(b) || va.You == vb.You {
		t.Fatalf("views are not per player: a sees You=%d (is %d), b sees You=%d (is %d)", va.You, you(a), vb.You, you(b))
	}
	for _, m := range []Membership{{MemberJoined, code, you(a)}, {MemberJoined, code, you(b)}} {
		if !srv.saw(m) {
			t.Errorf("server did not report %+v", m)
		}
	}

	full := open(t, srv.url, code, memStore{})
	until(t, "a third player is refused", func() bool { return full.Client().Refused() != nil }, full)
	if err := full.Client().Refused(); !errors.Is(err, RefusedRoomFull) {
		t.Errorf("third player: %v, want %v", err, RefusedRoomFull)
	}
	lost := open(t, srv.url, "NOROOM", memStore{})
	until(t, "an unknown code is refused", func() bool { return lost.Client().Refused() != nil }, lost)
	if err := lost.Client().Refused(); !errors.Is(err, RefusedUnknownRoom) {
		t.Errorf("unknown code: %v, want %v", err, RefusedUnknownRoom)
	}
}

func TestReloadedClientResumesItsSeatAndStateAndIsRevived(t *testing.T) {
	srv := startServer(t, netConfig)
	px, viaProxy := startProxy(t, srv.url)
	store := memStore{}
	a := open(t, viaProxy, "", store)
	until(t, "a is seated", seated(a), a)
	code, idA := a.Client().Code(), you(a)
	saved, ok := LoadResume(store)
	if !ok || saved.Room != code || saved.Server != viaProxy || saved.Token == "" {
		t.Fatalf("saved session %+v, %v", saved, ok)
	}

	// a goes down alone: with no one standing, it waits to respawn.
	if err := srv.Rules().Down(code, PlayerID(idA)); err != nil {
		t.Fatal(err)
	}
	until(t, "a's view shows its respawn timer", func() bool { p, _ := viewOf(a, idA); return p.Downed && p.RespawnProgress > 0 }, a)

	// The network drops and the page reloads: a new session from the same store resumes a's seat, still downed.
	px.cut()
	until(t, "the server notices the drop", func() bool { return srv.saw(Membership{MemberDropped, code, idA}) })
	a2 := open(t, viaProxy, "", store)
	until(t, "the reloaded client is seated", seated(a2), a2)
	if !a2.Resumed() || you(a2) != idA || a2.Client().Code() != code {
		t.Fatalf("reload: resumed=%v id=%d code=%s, want true %d %s", a2.Resumed(), you(a2), a2.Client().Code(), idA, code)
	}
	if !srv.saw(Membership{MemberRejoined, code, idA}) {
		t.Errorf("server did not report a's rejoin")
	}
	until(t, "a is still downed after rejoining", func() bool { p, ok := viewOf(a2, idA); return ok && p.Connected && p.Downed }, a2)

	// A teammate joins and stands by a: a is revived, not respawned.
	b := open(t, srv.url, code, memStore{})
	until(t, "b is seated", seated(b), a2, b)
	until(t, "b revives a", func() bool { p, ok := viewOf(b, idA); return ok && !p.Downed }, a2, b)
	if st, _ := srv.Rules().Room(code); st.Tick == 0 {
		t.Fatal("the room did not tick")
	}
}

func TestRefusedResumeTokenIsForgottenOnTheFirstStep(t *testing.T) {
	srv := startServer(t, netConfig)
	host := open(t, srv.url, "", memStore{})
	until(t, "host is seated", seated(host), host)
	code := host.Client().Code()
	stale := Resume{Server: srv.url, Room: code, Token: "not-a-token"}
	store := memStore{}
	if err := saveResume(store, stale); err != nil {
		t.Fatal(err)
	}

	// OpenSession runs off the UI goroutine, so it leaves store alone; the session's first Step, on the UI goroutine, forgets the refused token.
	a := open(t, srv.url, "", store)
	if saved, _ := LoadResume(store); saved != stale {
		t.Fatalf("OpenSession changed the saved session to %+v", saved)
	}
	if err := a.Step(); err != nil {
		t.Fatal(err)
	}
	if saved, ok := LoadResume(store); ok && saved.Token == stale.Token {
		t.Fatalf("the refused token is still saved after a step: %+v", saved)
	}
	until(t, "a joins the saved room afresh", seated(a), host, a)
	if a.Resumed() || a.Client().Code() != code {
		t.Fatalf("resumed=%v code=%s, want false %s", a.Resumed(), a.Client().Code(), code)
	}
}

func TestDownedPlayerRespawnsAloneOverTheNetwork(t *testing.T) {
	srv := startServer(t, netConfig)
	a := open(t, srv.url, "", memStore{})
	until(t, "a is seated", seated(a), a)
	code, id := a.Client().Code(), you(a)
	if err := srv.Rules().Down(code, PlayerID(id)); err != nil {
		t.Fatal(err)
	}
	until(t, "a is downed", func() bool { p, _ := viewOf(a, id); return p.Downed }, a)
	until(t, "a respawns alone", func() bool { p, ok := viewOf(a, id); return ok && !p.Downed && p.ReviveProgress == 0 }, a)
}

func TestClientReconnectsOnItsOwnAndRejoins(t *testing.T) {
	srv := startServer(t, netConfig)
	px, viaProxy := startProxy(t, srv.url)
	a := open(t, viaProxy, "", memStore{})
	until(t, "a is seated", seated(a), a)
	code, id := a.Client().Code(), you(a)
	// a holds a direction: the server lets go of it when a drops, and a sends it again once it is seated again.
	a.Client().SetInput(MoveDown)
	until(t, "the server has a's input", func() bool { p, _ := rulesPlayer(srv, code, id); return p.Input == MoveDown }, a)
	px.cut()
	until(t, "the session reconnects and rejoins", func() bool { return srv.saw(Membership{MemberRejoined, code, id}) }, a)
	until(t, "the server has a's input again", func() bool { p, _ := rulesPlayer(srv, code, id); return p.Connected && p.Input == MoveDown }, a)
	until(t, "a sees itself connected again", func() bool { p, ok := viewOf(a, id); return ok && p.Connected }, a)
	if you(a) != id {
		t.Fatalf("reconnected as %d, want %d", you(a), id)
	}
}

func TestPlayersMoveReviveAndClearTheObjectiveOverTheNetwork(t *testing.T) {
	srv := startServer(t, netConfig)
	a := open(t, srv.url, "", memStore{})
	until(t, "a is seated", seated(a), a)
	code, idA := a.Client().Code(), you(a)
	b := open(t, srv.url, code, memStore{})
	until(t, "b is seated", seated(b), a, b)
	idB := you(b)
	if pa, ok := viewOf(b, idA); ok && (pa.X != 10 || pa.Y != 50) {
		t.Fatalf("b sees a at %g, %g, want a's spawn point", pa.X, pa.Y)
	}

	// b walks down, out of a's reach, and a walks right through the objective, which both see charged and cleared.
	b.Client().SetInput(MoveDown)
	until(t, "a sees b out of reach", func() bool { p, ok := viewOf(a, idB); return ok && p.Y >= 80 }, a, b)
	b.Client().SetInput(0)
	a.Client().SetInput(MoveRight)
	until(t, "a charges the objective", func() bool { v, ok := a.Client().View(); return ok && v.Charge > 0 }, a, b)
	until(t, "both views show the objective cleared", func() bool {
		va, oka := a.Client().View()
		vb, okb := b.Client().View()
		return oka && okb && va.Cleared && vb.Cleared && va.Charge == netConfig.Objective.HoldTicks
	}, a, b)
	a.Client().SetInput(0)

	// a goes down with b standing out of reach: a neither gets up alone nor is revived, however long it waits.
	if err := srv.Rules().Down(code, PlayerID(idA)); err != nil {
		t.Fatal(err)
	}
	until(t, "b sees a downed", func() bool { p, _ := viewOf(b, idA); return p.Downed }, a, b)
	downedAt, _ := b.Client().View()
	until(t, "a respawn's worth of ticks passes", func() bool {
		v, _ := b.Client().View()
		return v.Tick > downedAt.Tick+uint64(2*netConfig.RespawnTicks)
	}, a, b)
	if p, _ := viewOf(b, idA); !p.Downed || p.ReviveProgress != 0 || p.RespawnProgress != 0 {
		t.Fatalf("a downed with b out of reach: %+v, want waiting", p)
	}

	// b walks over to a and revives them where they fell.
	until(t, "b reaches a", func() bool { return steer(b, idA, float32(netConfig.ReviveRadius)-2) }, a, b)
	b.Client().SetInput(0)
	until(t, "b revives a", func() bool { p, ok := viewOf(b, idA); return ok && !p.Downed }, a, b)
	if p, _ := viewOf(b, idA); !(p.X >= 40) {
		t.Fatalf("a got up at %g, %g, want where it fell", p.X, p.Y)
	}
}

func TestExpiredAndDepartedPlayersFreeTheirSeats(t *testing.T) {
	cfg := netConfig
	cfg.RejoinGrace = 200 * time.Millisecond
	srv := startServer(t, cfg)
	px, viaProxy := startProxy(t, srv.url)
	a := open(t, viaProxy, "", memStore{})
	until(t, "a is seated", seated(a), a)
	code, idA := a.Client().Code(), you(a)
	b := open(t, srv.url, code, memStore{})
	until(t, "b is seated", seated(b), a, b)

	// a's connection is lost and its grace period runs out: its seat is free for someone new.
	px.cut()
	until(t, "a's session expires", func() bool { return srv.saw(Membership{MemberExpired, code, idA}) }, b)
	c := open(t, srv.url, code, memStore{})
	until(t, "c takes a's seat", seated(c), b, c)

	// b leaves on purpose: its seat is free at once, with no grace period.
	idB := you(b)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	until(t, "b leaves", func() bool { return srv.saw(Membership{MemberLeft, code, idB}) }, c)
	until(t, "c's view no longer lists b", func() bool {
		_, ok := viewOf(c, idB)
		v, has := c.Client().View()
		return has && !ok && len(v.Players) == 1
	}, c)
}

func TestRoomScreenCreatesARoomAndLeavesIt(t *testing.T) {
	srv := startServer(t, netConfig)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return roomScreen(cx, Launch{Server: srv.url}) })
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Press("create")
	waitView(t, app, "room-code")
	waitView(t, app, "text:/\\(you\\): standing/")
	app.Press("leave")
	waitView(t, app, "create")
	until(t, "the server frees the seat", func() bool { return srv.sawKind(MemberLeft) })
}

func TestRoomScreenMovesThePlayerWithTheKeys(t *testing.T) {
	srv := startServer(t, netConfig)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return roomScreen(cx, Launch{Server: srv.url}) })
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Press("create")
	waitView(t, app, "arena")
	waitView(t, app, "text:/^Objective \\d+\\/\\d+$/")
	code, ok := srv.roomOf()
	if !ok {
		t.Fatal("the server seated no one")
	}
	start := netConfig.Spawns[0]
	app.KeyDown("right")
	waitApp(t, app, func() bool {
		st, ok := srv.Rules().Room(code)
		return ok && len(st.Players) == 1 && st.Players[0].Pos.X > start.X && st.Players[0].Pos.Y == start.Y
	})
	app.KeyUp("right")
	waitApp(t, app, func() bool {
		st, ok := srv.Rules().Room(code)
		return ok && len(st.Players) == 1 && st.Players[0].Input == 0
	})
}

func TestRoomScreenMovesThePlayerWithTouch(t *testing.T) {
	srv := startServer(t, netConfig)
	var client *roomClient
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return roomScreenWithHook(cx, Launch{Server: srv.url}, func(rc *roomClient) { client = rc })
	}, nsgotest.Idiom(core.IdiomDesktop))
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Press("create")
	waitView(t, app, "room-view")
	code, ok := srv.roomOf()
	if !ok {
		t.Fatal("the server seated no one")
	}
	var moveFrame core.Bounds
	waitApp(t, app, func() bool {
		if client == nil {
			return false
		}
		for _, ctl := range client.touch.Controls() {
			if ctl.ID == "move" && ctl.Frame.Size.Width > 0 && ctl.Frame.Size.Height > 0 {
				moveFrame = ctl.Frame
				return true
			}
		}
		return false
	})
	if client.touch.Visible() {
		t.Fatal("touch controls should stay hidden on desktop until touched")
	}
	rightOfPad := core.Point{
		X: moveFrame.Origin.X + moveFrame.Size.Width*0.85,
		Y: moveFrame.Origin.Y + moveFrame.Size.Height/2,
	}
	start := netConfig.Spawns[0]
	finger := app.Touch("id:room-view", rightOfPad)
	waitApp(t, app, func() bool {
		st, ok := srv.Rules().Room(code)
		return ok && len(st.Players) == 1 && st.Players[0].Pos.X > start.X
	})
	if !client.touch.Visible() {
		t.Fatal("touch controls did not show after touch")
	}
	finger.Lift()
	waitApp(t, app, func() bool {
		st, ok := srv.Rules().Room(code)
		return ok && len(st.Players) == 1 && st.Players[0].Input == 0
	})
}

// TestRoomScreenTakesATapOnMenuWhileMoving holds the on-screen pad with one finger and taps Menu with another.
func TestRoomScreenTakesATapOnMenuWhileMoving(t *testing.T) {
	srv := startServer(t, netConfig)
	var client *roomClient
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return roomScreenWithHook(cx, Launch{Server: srv.url}, func(rc *roomClient) { client = rc })
	}, nsgotest.Size(844, 390), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Press("create")
	waitView(t, app, "room-view")
	pad := client.touch.Controls()[0].Frame
	finger := app.Touch("id:room-view", core.Point{X: pad.Origin.X + pad.Size.Width*0.85, Y: pad.Origin.Y + pad.Size.Height/2})
	if client.touch.DPad("move").Direction() == 0 {
		t.Fatal("the finger does not hold the pad")
	}
	button := app.Find("id:pause-button").Frame.Size
	app.Touch("id:pause-button", core.Point{X: button.Width / 2, Y: button.Height / 2}).Lift()
	finger.Lift()
	if !client.paused.Get() {
		t.Fatal("a tap on Menu did nothing while another finger held the pad")
	}
}

// validateLaunchRoomJoin checks that root joins the room named by the ?room= parameter of its launch link on start. When savedRoom is non-empty, it seeds core.Storage with a saved session for that other room on the same server, verifying the launch link takes precedence. It returns a non-nil error if the client fails to join the link's room and appear in the host's view within timeout.
func validateLaunchRoomJoin(t *testing.T, root func(*core.Scope) core.Node, timeout time.Duration, savedRoom string) error {
	t.Helper()
	srv := startServer(t, netConfig)
	host := open(t, srv.url, "", memStore{})
	until(t, "the host is seated", seated(host), host)
	code := host.Client().Code()

	q := url.Values{}
	q.Set("room", code)
	q.Set("server", srv.url)
	pageURL := "https://play.example.com/?" + q.Encode()

	opts := []nsgotest.Option{nsgotest.Environment(core.Environment{OS: core.OSWeb, PageURL: pageURL})}
	if savedRoom != "" {
		stale := memStore{}
		if err := saveResume(stale, Resume{Server: srv.url, Room: savedRoom, Token: "stale"}); err != nil {
			return err
		}
		opts = append(opts, nsgotest.Storage(stale))
	}
	app := nsgotest.Start(t, root, opts...)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := host.Step(); err != nil {
			return fmt.Errorf("host step: %w", err)
		}
		app.Advance(20 * time.Millisecond)
		v, ok := host.Client().View()
		if ok && len(v.Players) == 2 && app.Exists("text:Room "+code) {
			if !app.Exists("invite") {
				return fmt.Errorf("room %s joined, but no invite link is shown on web", code)
			}
			gotLink := app.Find("invite").Text
			if gotCode, has := RoomFromInvite(gotLink); !has || gotCode != code {
				return fmt.Errorf("invite link %q carries room %q, want %q", gotLink, gotCode, code)
			}
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return fmt.Errorf("client started with %s did not join room %s within %v", pageURL, code, timeout)
}

func TestRoomScreenJoinsTheInviteLinksRoomOnStart(t *testing.T) {
	t.Run("fresh", func(t *testing.T) {
		if err := validateLaunchRoomJoin(t, Root, 5*time.Second, ""); err != nil {
			t.Fatal(err)
		}
	})
	// A ?room= invite link overrides a previously saved session for another room on the same server.
	t.Run("overrides saved room", func(t *testing.T) {
		if err := validateLaunchRoomJoin(t, Root, 5*time.Second, "OLD001"); err != nil {
			t.Fatalf("with stale saved room on the same server: %v", err)
		}
	})
}

func TestLaunchLinkValidationFailsWhenClientIgnoresRoom(t *testing.T) {
	// A multiplayer client that ignores its launch link's ?room= parameter on start must fail validation.
	ignoringRoot := func(cx *core.Scope) core.Node {
		l := launch.withLink(cx.AppURL())
		l.Room = ""
		return roomScreen(cx, l)
	}
	if err := validateLaunchRoomJoin(t, ignoringRoot, 300*time.Millisecond, ""); err == nil {
		t.Fatal("validation passed for a client that ignored the ?room= launch parameter")
	}
}

func TestResumedPeerGetsItsSeatBackWhateverTheOrderOfEvents(t *testing.T) {
	var events []Membership
	tr := &sentTransport{}
	srv, err := NewSessionServer(tr, netConfig, func(m Membership) { events = append(events, m) })
	if err != nil {
		t.Fatal(err)
	}
	const peer netplay.PeerID = 2
	code, refusal := srv.seat(peer, hello{create: true})
	if refusal != 0 {
		t.Fatalf("create: %v", refusal)
	}
	room := srv.rooms[code]

	// The resumed client's request is drained before the drop that preceded it: it finds the player connected and changes nothing, and the input the client sends once welcomed arrives before the drop too.
	if _, refusal := srv.seat(peer, hello{code: code}); refusal != 0 {
		t.Fatalf("repeated request: %v", refusal)
	}
	srv.route(nil, netplay.Packet{From: peer, Payload: encodeInput(MoveRight)})
	if st, _ := srv.Rules().Room(code); st.Players[0].Input != MoveRight {
		t.Fatalf("input before the drop: %v, want %v", st.Players[0].Input, MoveRight)
	}
	// The host then takes the dropped peer out of its room, and the rules hold the seat, before the resume arrives.
	srv.Host.Rooms.Leave(room.ID(), peer)
	srv.onEvent(netplay.PeerEvent{Kind: netplay.PeerDropped, Peer: peer})
	srv.onEvent(netplay.PeerEvent{Kind: netplay.PeerResumed, Peer: peer})

	if !slices.Contains(room.Members(), peer) {
		t.Errorf("room members %v, want the resumed peer %d", room.Members(), peer)
	}
	st, _ := srv.Rules().Room(code)
	if p, ok := st.Player(PlayerID(peer)); !ok || !p.Connected {
		t.Errorf("rules hold the resumed player as %+v, %v; want connected", p, ok)
	}
	want := []Membership{{MemberJoined, code, peer}, {MemberDropped, code, peer}, {MemberRejoined, code, peer}}
	if !slices.Equal(events, want) {
		t.Errorf("memberships %v, want %v", events, want)
	}
	// The drop let go of that input, so the resume welcomes the client again, which makes it send its input again.
	if w, err := decodeWelcome(tr.last(peer)); err != nil || w.code != code || w.you != peer {
		t.Errorf("last message to the resumed peer is %v (%v), want a welcome to %s", tr.last(peer), err, code)
	}
}

// sentTransport is a server transport that keeps what was sent to each peer and receives nothing.
type sentTransport struct {
	mu   sync.Mutex
	sent map[netplay.PeerID][][]byte
}

func (t *sentTransport) Send(to netplay.PeerID, _ netplay.Channel, payload []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sent == nil {
		t.sent = map[netplay.PeerID][][]byte{}
	}
	t.sent[to] = append(t.sent[to], slices.Clone(payload))
	return nil
}

// last returns the last message sent to peer, or nil.
func (t *sentTransport) last(peer netplay.PeerID) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := t.sent[peer]; len(s) > 0 {
		return s[len(s)-1]
	}
	return nil
}

func (*sentTransport) Recv() (netplay.Packet, bool)         { return netplay.Packet{}, false }
func (*sentTransport) LocalID() netplay.PeerID              { return 1 }
func (*sentTransport) Peers() []netplay.PeerID              { return nil }
func (*sentTransport) Close() error                         { return nil }
func (*sentTransport) NextEvent() (netplay.PeerEvent, bool) { return netplay.PeerEvent{}, false }
func (*sentTransport) Kick(netplay.PeerID, string) error    { return nil }

func TestRoomScreenResumesTheSavedSessionOnStart(t *testing.T) {
	srv := startServer(t, netConfig)
	px, viaProxy := startProxy(t, srv.url)
	store := memStore{}
	a := open(t, viaProxy, "", store)
	until(t, "a is seated", seated(a), a)
	code, id := a.Client().Code(), you(a)

	// The game closes without leaving, and starts again with no room in its launch.
	px.cut()
	until(t, "the server notices the drop", func() bool { return srv.saw(Membership{MemberDropped, code, id}) })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return roomScreen(cx, Launch{Server: viaProxy}) }, nsgotest.Storage(store))
	waitView(t, app, "text:Room "+code)
	until(t, "the server gives the seat back", func() bool { return srv.saw(Membership{MemberRejoined, code, id}) })
}
