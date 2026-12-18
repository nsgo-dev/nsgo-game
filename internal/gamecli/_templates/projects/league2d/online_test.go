//go:build !js

package main

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// testServer is the game's server on a loopback port, keeping its data in a directory of the test's.
type testServer struct {
	*httptest.Server
	srv *leagueServer
}

// startServer starts the game's server on dir on a loopback port, stopping it when the test ends.
func startServer(t *testing.T, dir string) *testServer {
	t.Helper()
	srv, err := openServer(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ts := &testServer{Server: httptest.NewServer(srv.Handler()), srv: srv}
	t.Cleanup(ts.stop)
	return ts
}

// stop stops serving and closes the server's stores; calling it again does nothing.
func (ts *testServer) stop() {
	if ts.srv == nil {
		return
	}
	ts.Close()
	_ = ts.srv.Close()
	ts.srv = nil
}

// memorySecrets is a keychain in memory for accounts the tests drive without the game.
type memorySecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memorySecrets) Get(k string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok
}

func (s *memorySecrets) Set(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[k] = v
	return nil
}

func (s *memorySecrets) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}

// guest is a player other than the game's, signed in as a guest on the server at base with its session in secrets.
func guest(t *testing.T, base string, secrets liveops.SecretStore) (*liveops.Account, *client.Client) {
	t.Helper()
	acct := liveops.NewAccount(liveops.AccountOptions{URL: base + "/accounts", Audience: client.DefaultAudience, AutoGuest: true, Secrets: secrets, SecretsKey: "session"})
	c, err := client.New(client.Options{URL: base + "/leaderboard", Token: acct.Token})
	if err != nil {
		t.Fatal(err)
	}
	return acct, c
}

// seedScores posts each of scores to both boards from a guest of its own.
func seedScores(t *testing.T, base string, scores ...int64) {
	t.Helper()
	ctx := context.Background()
	for _, s := range scores {
		_, c := guest(t, base, &memorySecrets{})
		for _, b := range boards {
			if _, err := c.Submit(ctx, b, client.Submission{Score: s}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// playRound starts a round with c and scores hits hits with it, pressing only with the marker well inside the zone, then lets the round run out and returns its score.
func playRound(t *testing.T, app *nsgotest.App, g *leagueGame, c controls, hits int) int {
	t.Helper()
	c.press()
	app.Advance(frame)
	if !g.round.Started {
		t.Fatal("the first press did not start the round")
	}
	for g.round.Hits < hits {
		if g.round.Over {
			t.Fatalf("the round ended after %d of %d hits", g.round.Hits, hits)
		}
		if insideBy(g.round, 3*g.round.Speed*frame.Seconds()) {
			before := g.round.Hits
			c.press()
			app.Advance(frame)
			if g.round.Hits == before {
				t.Fatalf("a press with the marker in the zone did not hit: %+v", g.round.roundState)
			}
			continue
		}
		app.Advance(frame)
	}
	app.Advance(g.round.Remaining() + frame)
	if !g.round.Over {
		t.Fatal("the round did not end")
	}
	return g.round.Score
}

// waitForBoards waits until the results screen's boards leave their loading state, and returns that state.
func waitForBoards(t *testing.T, app *nsgotest.App, g *leagueGame) boardsState {
	t.Helper()
	app.Find("id:results")
	app.WaitUntil(syncWait, func() bool { return g.boards.Get() != boardsLoading })
	return g.boards.Get()
}

// textOf is the text of the view selector matches and every text inside it, joined by spaces.
func textOf(app *nsgotest.App, selector string) string {
	var parts []string
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		if v.Text != "" {
			parts = append(parts, v.Text)
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(app.Find(selector))
	return strings.Join(parts, " ")
}

func TestPlaythroughsPostToBothBoards(t *testing.T) {
	for _, tc := range []struct {
		name     string
		controls func(*nsgotest.App) controls
	}{
		{"touch", func(app *nsgotest.App) controls { return touch{app} }},
		{"keyboard", func(app *nsgotest.App) controls { return keys{app} }},
		{"controller", func(app *nsgotest.App) controls {
			app.ConnectGamepad(1, "Test Controller")
			app.Advance(frame)
			return pad{app}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := startServer(t, t.TempDir())
			seedScores(t, ts.URL, 5)
			app, g := startGame(t, ts.URL)
			score := playRound(t, app, g, tc.controls(app), 3)
			// A tap that lands on Play again as the results appear leaves them up. It is checked before the boards load, as waiting for them in real time advances the game's clock by a frame for each millisecond of the wait.
			app.Find("id:results")
			app.Press("id:play-again")
			if !app.Exists("id:results") {
				t.Fatal("Play again skipped the results before resultsGuard")
			}
			if state := waitForBoards(t, app, g); state != boardsReady {
				t.Fatalf("boards = %v, want ready", state)
			}
			if g.league.account.ProfileID() == "" {
				t.Fatal("no guest account was created")
			}
			app.Find("text:" + g.text("results.newBest"))
			for _, b := range boards {
				row := textOf(app, "id:"+b+"-rank-1")
				if want := fmt.Sprintf("1. %s %d", g.text("board.you"), score); row != want {
					t.Errorf("%s board's first row = %q, want %q", b, row, want)
				}
				if app.Exists("id:" + b + "-own") {
					t.Errorf("%s board shows an own-rank row while the player is in the top %d", b, topSize)
				}
				app.Find("id:" + b + "-rank-2")
			}
			if len(g.saved.Pending) != 0 {
				t.Errorf("pending scores = %+v after the server took them", g.saved.Pending)
			}
			// Advance by one extra 60 Hz step: 45 truncated 16.666666ms steps total 749.99997ms, 30ns shy of resultsGuard when waitForBoards returns without ticking an extra frame.
			app.Advance(resultsGuard + frame)
			app.Press("id:play-again")
			if app.Exists("id:results") || g.round.Started {
				t.Fatal("Play again did not start a new round")
			}
		})
	}
}

func TestOwnRankShowsBelowTheTopTen(t *testing.T) {
	ts := startServer(t, t.TempDir())
	seedScores(t, ts.URL, 1000, 990, 980, 970, 960, 950, 940, 930, 920, 910, 900)
	app, g := startGame(t, ts.URL)
	score := playRound(t, app, g, touch{app}, 2)
	if state := waitForBoards(t, app, g); state != boardsReady {
		t.Fatalf("boards = %v, want ready", state)
	}
	for _, b := range boards {
		app.Find("id:" + b + "-rank-10")
		if app.Exists("id:" + b + "-rank-11") {
			t.Errorf("%s board lists more than %d entries", b, topSize)
		}
		if row, want := textOf(app, "id:"+b+"-own"), fmt.Sprintf("12. %s %d", g.text("board.you"), score); row != want {
			t.Errorf("%s board's own row = %q, want %q", b, row, want)
		}
	}
}

func TestNoOwnRowWithoutAScore(t *testing.T) {
	ts := startServer(t, t.TempDir())
	seedScores(t, ts.URL, 50, 40)
	app, g := startGame(t, ts.URL)
	if score := playRound(t, app, g, keys{app}, 0); score != 0 {
		t.Fatalf("a round without hits scored %d", score)
	}
	if state := waitForBoards(t, app, g); state != boardsReady {
		t.Fatalf("boards = %v, want ready", state)
	}
	for _, s := range g.standings.Get().Standings {
		if s.Ranked {
			t.Errorf("the player is ranked without a score: %+v", s.Own)
		}
	}
	for _, b := range boards {
		app.Find("id:" + b + "-rank-2")
		if app.Exists("id:" + b + "-own") {
			t.Errorf("%s board shows an own-rank row for a player with no score", b)
		}
	}
}

func TestOfflineRoundKeepsItsBestForTheServer(t *testing.T) {
	addr := closedAddr(t)
	app, g := startGame(t, "http://"+addr)
	score := playRound(t, app, g, touch{app}, 2)
	if state := waitForBoards(t, app, g); state != boardsRetry {
		t.Fatalf("boards = %v with no server, want retry", state)
	}
	app.Find("id:global-status")
	app.Find("id:retry")
	if g.saved.Best != score || len(g.saved.Pending) != 1 || g.saved.Pending[0].Score != score {
		t.Fatalf("saved = %+v, want best and pending %d", g.saved, score)
	}
	if got, want := textOf(app, "id:best"), g.text("hud.best", l10n.Param("best", score)); got != want {
		t.Errorf("HUD best = %q, want %q", got, want)
	}

	srv, err := openServer(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the loopback port %s was taken before the server came up: %v", addr, err)
	}
	ts := &testServer{Server: httptest.NewUnstartedServer(srv.Handler()), srv: srv}
	ts.Listener = ln
	ts.Start()
	t.Cleanup(ts.stop)

	app.Press("id:retry")
	if state := waitForBoards(t, app, g); state != boardsReady {
		t.Fatalf("boards = %v after the server came up, want ready: %v", state, g.syncErr)
	}
	if len(g.saved.Pending) != 0 {
		t.Errorf("pending scores = %+v after the server took them", g.saved.Pending)
	}
	for _, b := range boards {
		if row, want := textOf(app, "id:"+b+"-rank-1"), fmt.Sprintf("1. %s %d", g.text("board.you"), score); row != want {
			t.Errorf("%s board's first row = %q, want %q", b, row, want)
		}
	}
}

// closedAddr is a loopback address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestPendingBestPostsOnTheNextStart(t *testing.T) {
	app, g := startGame(t, "http://"+closedAddr(t))
	score := playRound(t, app, g, touch{app}, 1)
	if state := waitForBoards(t, app, g); state != boardsRetry {
		t.Fatalf("boards = %v with no server, want retry", state)
	}
	entries := map[string]string{}
	for _, k := range app.Storage().Keys() {
		entries[k], _ = app.Storage().GetItem(k)
	}

	ts := startServer(t, t.TempDir())
	app, g = startGame(t, ts.URL, nsgotest.Storage(entries))
	if g.boards.Get() != boardsReady && (len(g.saved.Pending) != 1 || g.saved.Pending[0].Score != score) {
		t.Fatalf("the next start loaded pending %+v (boards %v), want %d", g.saved.Pending, g.boards.Get(), score)
	}
	app.WaitUntil(syncWait, func() bool { return g.boards.Get() != boardsLoading })
	if g.boards.Get() != boardsReady || len(g.saved.Pending) != 0 {
		t.Fatalf("boards %v, pending %+v: the pending best did not post", g.boards.Get(), g.saved.Pending)
	}
	_, c := guest(t, ts.URL, &memorySecrets{})
	page, err := c.Top(context.Background(), globalBoard, client.TopOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 1 || page.Entries[0].Score != int64(score) || page.Entries[0].Account != g.league.account.ProfileID() {
		t.Fatalf("global board = %+v, want the player's %d", page.Entries, score)
	}
}

func TestWeeklyBoardSkipsABestFromAnEarlierWeek(t *testing.T) {
	ts := startServer(t, t.TempDir())
	app, g := startGame(t, ts.URL)
	g.saved.Pending = []pending{{Score: 30, At: time.Now().AddDate(0, 0, -8)}}
	g.sync()
	app.WaitUntil(syncWait, func() bool { return g.boards.Get() != boardsLoading })
	res := g.standings.Get()
	if g.boards.Get() != boardsReady || len(res.Standings) != len(boards) {
		t.Fatalf("boards %v, standings %+v", g.boards.Get(), res)
	}
	if !res.Standings[0].Ranked || res.Standings[0].Own.Score != 30 {
		t.Errorf("global standing = %+v, want the player's 30", res.Standings[0])
	}
	if res.Standings[1].Ranked {
		t.Errorf("weekly standing = %+v, want no score from an earlier week", res.Standings[1])
	}
}

func TestEachBoardTakesTheBestOfItsOwnPeriod(t *testing.T) {
	ts := startServer(t, t.TempDir())
	app, g := startGame(t, ts.URL)
	// A best made offline last week, then a lower score this week: the all-time board takes the first, this week's board the second.
	g.saved.Pending = addPending(nil, pending{Score: 500, At: time.Now().AddDate(0, 0, -8)})
	g.saved.Pending = addPending(g.saved.Pending, pending{Score: 300, At: time.Now()})
	if len(g.saved.Pending) != 2 {
		t.Fatalf("pending = %+v, want both scores", g.saved.Pending)
	}
	g.sync()
	app.WaitUntil(syncWait, func() bool { return g.boards.Get() != boardsLoading })
	res := g.standings.Get()
	if g.boards.Get() != boardsReady || len(res.Standings) != len(boards) {
		t.Fatalf("boards %v, standings %+v: %v", g.boards.Get(), res, g.syncErr)
	}
	for i, want := range []int64{500, 300} {
		if s := res.Standings[i]; !s.Ranked || s.Own.Score != want {
			t.Errorf("%s standing = %+v, want the player's %d", boards[i], s, want)
		}
	}
	if len(g.saved.Pending) != 0 {
		t.Errorf("pending scores = %+v after the server took them", g.saved.Pending)
	}
}

func TestAddPendingDropsScoresALaterOneBeats(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC) }
	var list []pending
	for i, s := range []int{100, 300, 200, 50, 250} {
		list = addPending(list, pending{Score: s, At: at(i + 1)})
	}
	want := []pending{{Score: 300, At: at(2)}, {Score: 250, At: at(5)}}
	if len(list) != len(want) {
		t.Fatalf("pending = %+v, want %+v", list, want)
	}
	for i := range want {
		if list[i].Score != want[i].Score || !list[i].At.Equal(want[i].At) {
			t.Fatalf("pending = %+v, want %+v", list, want)
		}
	}
	if got := removePending(list, want[:1]); len(got) != 1 || got[0].Score != 250 {
		t.Errorf("removePending = %+v, want only 250", got)
	}
}

func TestAnotherServerLeavesTheSessionAlone(t *testing.T) {
	home, other := startServer(t, t.TempDir()), startServer(t, t.TempDir())
	secrets := &memorySecrets{}
	acct, _ := guest(t, home.URL, secrets)
	if _, err := acct.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	session, _ := secrets.Get("session")
	// A link names another server, which does not know the home server's session.
	app, g := startGame(t, other.URL, nsgotest.Secrets(map[string]string{sessionKey(home.URL): session}))
	g.sync()
	app.WaitUntil(syncWait, func() bool { return g.boards.Get() != boardsLoading })
	if g.boards.Get() != boardsReady {
		t.Fatalf("boards = %v against the other server: %v", g.boards.Get(), g.syncErr)
	}
	if g.league.account.ProfileID() == acct.ProfileID() {
		t.Error("the other server signed in as the home server's guest")
	}
	if kept, ok, err := g.cx.Secrets().Get(sessionKey(home.URL)); err != nil || !ok || kept != session {
		t.Errorf("home server's session = %q, %v, %v after playing against another server; want it kept", kept, ok, err)
	}
}

func TestRestartKeepsSessionsAndRanks(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	ts := startServer(t, dir)
	seedScores(t, ts.URL, 500)
	secrets := &memorySecrets{}
	acct, c := guest(t, ts.URL, secrets)
	if _, err := c.Submit(ctx, globalBoard, client.Submission{Score: 400}); err != nil {
		t.Fatal(err)
	}
	id := acct.ProfileID()
	ts.stop()

	ts = startServer(t, dir)
	// A new client with the same keychain holds only the session, so its first token is a refresh the restarted server must still accept.
	acct, c = guest(t, ts.URL, secrets)
	entry, err := c.Rank(ctx, globalBoard, "")
	if err != nil {
		t.Fatal(err)
	}
	if acct.ProfileID() != id || entry.Account != id || entry.Rank != 2 || entry.Score != 400 {
		t.Fatalf("after a restart: account %q, entry %+v; want %q ranked 2 with 400", acct.ProfileID(), entry, id)
	}
}
