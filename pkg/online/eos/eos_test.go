package eos_test

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// fake records requests and, like the EOS SDK, completes them only from Tick.
type fake struct {
	code    string
	unlocks []string
	percent float64
	scores  map[string]int64
	query   struct {
		board   string
		friends bool
		limit   int
	}
	presence [2]string
	pending  []func()
	closed   int
}

func (f *fake) later(fn func()) { f.pending = append(f.pending, fn) }

func (f *fake) Login(code string, done func(eos.Player, error)) {
	f.code = code
	f.later(func() { done(eos.Player{ProductUserID: "p1", DisplayName: "Player"}, nil) })
}

func (f *fake) UnlockAchievement(id string, done func(error)) {
	f.unlocks = append(f.unlocks, id)
	f.later(func() { done(nil) })
}

func (f *fake) ProgressAchievement(_ string, percent float64, done func(error)) {
	f.percent = percent
	f.later(func() { done(nil) })
}

func (f *fake) SubmitScore(board string, score int64, done func(error)) {
	if f.scores == nil {
		f.scores = map[string]int64{}
	}
	f.scores[board] = score
	f.later(func() { done(nil) })
}

func (f *fake) QueryLeaderboard(board string, friends bool, limit int, done func([]eos.LeaderboardEntry, error)) {
	f.query.board, f.query.friends, f.query.limit = board, friends, limit
	f.later(func() { done([]eos.LeaderboardEntry{{Rank: 1, UserID: "p1", Score: 42}}, nil) })
}

func (f *fake) SetPresence(details, status string, done func(error)) {
	f.presence = [2]string{details, status}
	f.later(func() { done(nil) })
}

func (f *fake) Tick() {
	pending := f.pending
	f.pending = nil
	for _, fn := range pending {
		fn()
	}
}

func (f *fake) Close() error { f.closed++; return nil }

func start(t *testing.T, f *fake, cfg eos.Config) (*nsgotest.App, *eos.Platform) {
	t.Helper()
	var platform *eos.Platform
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		platform, err = eos.New(cx, cfg, f)
		if err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})
	return app, platform
}

var cfg = eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d", ExchangeCode: "x"}

// step pumps the driver and then runs what the platform posted.
func step(app *nsgotest.App, p *eos.Platform) {
	p.Tick()
	app.Advance(0)
}

func TestPlatformLogsInAndReportsOnTheEngineGoroutine(t *testing.T) {
	f := &fake{}
	app, p := start(t, f, cfg)

	var loginErr error
	logged, inCall := false, true
	p.Login(func(player eos.Player, err error) {
		if inCall {
			t.Error("login done ran inside Login")
		}
		logged, loginErr = true, err
		if player.ProductUserID != "p1" {
			t.Errorf("player = %+v", player)
		}
	})
	inCall = false
	if f.code != "x" {
		t.Fatalf("exchange code = %q", f.code)
	}
	app.Advance(0)
	if logged || p.SignedIn() {
		t.Fatal("login completed before the driver ticked")
	}
	step(app, p)
	if !logged || loginErr != nil || !p.SignedIn() || p.Player().DisplayName != "Player" {
		t.Fatalf("logged=%v err=%v player=%+v", logged, loginErr, p.Player())
	}

	var errs []error
	collect := func(err error) { errs = append(errs, err) }
	p.UnlockAchievement("first", collect)
	p.ProgressAchievement("half", 50, collect)
	p.SubmitScore("time", 1234, collect)
	p.SetPresence("Level 2", "Playing", collect)
	var rows []eos.LeaderboardEntry
	p.QueryLeaderboard("time", true, 10, func(r []eos.LeaderboardEntry, err error) {
		rows = r
		collect(err)
	})
	if len(errs) != 0 {
		t.Fatalf("results ran inside the calls: %v", errs)
	}
	step(app, p)
	if len(errs) != 5 {
		t.Fatalf("results = %v, want 5", errs)
	}
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(f.unlocks) != 1 || f.unlocks[0] != "first" || f.percent != 50 || f.scores["time"] != 1234 {
		t.Fatalf("unlocks=%v percent=%v scores=%v", f.unlocks, f.percent, f.scores)
	}
	if f.query.board != "time" || !f.query.friends || f.query.limit != 10 || len(rows) != 1 || rows[0].Score != 42 {
		t.Fatalf("query=%+v rows=%v", f.query, rows)
	}
	if f.presence != [2]string{"Level 2", "Playing"} {
		t.Fatalf("presence = %v", f.presence)
	}
}

func TestPlatformRejectsRequestsBeforeLoginAndBadArguments(t *testing.T) {
	f := &fake{}
	app, p := start(t, f, cfg)

	var errs []error
	collect := func(err error) { errs = append(errs, err) }
	p.UnlockAchievement("first", collect)
	app.Advance(0)
	if len(errs) != 1 || !errors.Is(errs[0], eos.ErrUnauthenticated) || len(f.unlocks) != 0 {
		t.Fatalf("before login: errs=%v unlocks=%v", errs, f.unlocks)
	}

	p.Login(nil)
	step(app, p)
	errs = nil
	p.ProgressAchievement("half", 101, collect)
	p.ProgressAchievement("half", -1, collect)
	p.UnlockAchievement(" ", collect)
	p.QueryLeaderboard("time", false, 0, func(_ []eos.LeaderboardEntry, err error) { collect(err) })
	app.Advance(0)
	if len(errs) != 4 {
		t.Fatalf("errs = %v, want 4", errs)
	}
	for _, err := range errs {
		if !errors.Is(err, eos.ErrInvalidArgument) {
			t.Fatalf("err = %v, want ErrInvalidArgument", err)
		}
	}
	if len(f.pending) != 0 {
		t.Fatalf("invalid requests reached the driver: %d pending", len(f.pending))
	}
}

func TestPlatformCloseDropsLateResults(t *testing.T) {
	f := &fake{}
	app, p := start(t, f, cfg)
	p.Login(nil)
	step(app, p)

	called := false
	p.UnlockAchievement("first", func(error) { called = true })
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil || f.closed != 1 {
		t.Fatalf("second Close: err=%v closed=%d", err, f.closed)
	}
	f.Tick()
	app.Advance(0)
	if called || p.SignedIn() {
		t.Fatalf("called=%v signedIn=%v after Close", called, p.SignedIn())
	}

	var loginErr error
	p.Login(func(_ eos.Player, err error) { loginErr = err })
	app.Advance(0)
	if !errors.Is(loginErr, eos.ErrClosed) {
		t.Fatalf("login after Close = %v", loginErr)
	}
}

func TestPlatformLoginWithoutExchangeCode(t *testing.T) {
	f := &fake{}
	c := cfg
	c.ExchangeCode = ""
	app, p := start(t, f, c)
	var loginErr error
	p.Login(func(_ eos.Player, err error) { loginErr = err })
	app.Advance(0)
	if !errors.Is(loginErr, eos.ErrUnauthenticated) || len(f.pending) != 0 {
		t.Fatalf("err=%v pending=%d", loginErr, len(f.pending))
	}
}

func TestNewRejectsMissingDriverAndConfig(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if _, err := eos.New(cx, cfg, nil); !errors.Is(err, eos.ErrUnavailable) {
			t.Errorf("nil driver: err=%v", err)
		}
		if _, err := eos.New(cx, eos.Config{ProductID: "p", SandboxID: " "}, &fake{}); !errors.Is(err, eos.ErrInvalidConfig) {
			t.Errorf("missing IDs: err=%v", err)
		}
		return core.View{}
	})
	app.Advance(0)
}

func TestExchangeCodeFromArgs(t *testing.T) {
	launcher := []string{"-AUTH_LOGIN=unused", "-AUTH_PASSWORD=abc123", "-AUTH_TYPE=exchangecode", "-epicapp=Game", "-EpicPortal"}
	if got := eos.ExchangeCodeFromArgs(launcher); got != "abc123" {
		t.Fatalf("launcher args = %q", got)
	}
	if got := eos.ExchangeCodeFromArgs([]string{"-AUTH_PASSWORD=abc123", "-AUTH_TYPE=developer"}); got != "" {
		t.Fatalf("developer auth = %q, want empty", got)
	}
	if got := eos.ExchangeCodeFromArgs(nil); got != "" {
		t.Fatalf("no args = %q", got)
	}
}

func TestAuthFromArgsAndConfigWithArgs(t *testing.T) {
	launcher := []string{"-AUTH_LOGIN=unused", "-AUTH_PASSWORD=exch-999", "-AUTH_TYPE=exchangecode", "-epicapp=Game", "-EpicPortal"}
	got := eos.AuthFromArgs(launcher)
	if got != (eos.AuthCredentials{Type: eos.AuthExchangeCode, Token: "exch-999"}) {
		t.Fatalf("launcher AuthFromArgs = %+v", got)
	}
	c := eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d"}.WithArgs(launcher)
	if c.AuthType != eos.AuthExchangeCode || c.ExchangeCode != "exch-999" {
		t.Fatalf("WithArgs(launcher) = %+v", c)
	}

	dev := []string{"--auth_type=developer", "-AUTH_LOGIN=localhost:6547", "-AUTH_PASSWORD=DevCred1"}
	gotDev := eos.AuthFromArgs(dev)
	if gotDev != (eos.AuthCredentials{Type: eos.AuthDeveloper, ID: "localhost:6547", Token: "DevCred1"}) {
		t.Fatalf("dev AuthFromArgs = %+v", gotDev)
	}
	cDev := eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d"}.WithArgs(dev)
	if cDev.AuthType != eos.AuthDeveloper || cDev.DevAuthHost != "localhost:6547" || cDev.DevAuthCredential != "DevCred1" {
		t.Fatalf("WithArgs(dev) = %+v", cDev)
	}

	if empty := eos.AuthFromArgs([]string{"-AUTH_TYPE=developer", "-AUTH_PASSWORD=onlypass"}); empty.Type != "" {
		t.Fatalf("dev without host = %+v, want empty", empty)
	}
	if empty := eos.AuthFromArgs([]string{"-AUTH_TYPE=exchangecode"}); empty.Type != "" {
		t.Fatalf("exchangecode without password = %+v, want empty", empty)
	}
	if empty := eos.AuthFromArgs([]string{"-AUTH_TYPE=exchangecode", "-AUTH_PASSWORD=   "}); empty.Type != "" {
		t.Fatalf("whitespace exchangecode = %+v, want empty", empty)
	}
	if empty := eos.AuthFromArgs([]string{"-AUTH_TYPE=developer", "-AUTH_LOGIN=localhost:6547", "-AUTH_PASSWORD=   "}); empty.Type != "" {
		t.Fatalf("whitespace dev password = %+v, want empty", empty)
	}

	// Separate-argument flag forms (-FLAG value) and malformed adjacent flags.
	sepLauncher := []string{"-AUTH_TYPE", "exchangecode", "-AUTH_PASSWORD", "sep-code-42"}
	if gotSep := eos.AuthFromArgs(sepLauncher); gotSep != (eos.AuthCredentials{Type: eos.AuthExchangeCode, Token: "sep-code-42"}) {
		t.Fatalf("separate-arg launcher AuthFromArgs = %+v", gotSep)
	}
	sepDev := []string{"--auth_type", "developer", "-AUTH_LOGIN", "localhost:6547", "-AUTH_PASSWORD", "DevSep"}
	if gotSepDev := eos.AuthFromArgs(sepDev); gotSepDev != (eos.AuthCredentials{Type: eos.AuthDeveloper, ID: "localhost:6547", Token: "DevSep"}) {
		t.Fatalf("separate-arg dev AuthFromArgs = %+v", gotSepDev)
	}
	if empty := eos.AuthFromArgs([]string{"-AUTH_TYPE", "-AUTH_PASSWORD=abc"}); empty.Type != "" {
		t.Fatalf("malformed missing flag value = %+v, want empty", empty)
	}
}

func TestNilPlatformAndClosedPrecedence(t *testing.T) {
	// Nil Platform methods must not panic.
	var nilP *eos.Platform
	nilP.Login(func(eos.Player, error) {})
	nilP.UnlockAchievement("a", func(error) {})
	nilP.ProgressAchievement("a", -1, func(error) {})
	nilP.QueryLeaderboard("b", false, 0, func([]eos.LeaderboardEntry, error) {})
	nilP.SetRichPresence(eos.PresenceUpdate{}, func(error) {})
	nilP.ClearPresence(func(error) {})

	// Closed Platform reports ErrClosed even when arguments are out of range.
	f := &fake{}
	app, p := start(t, f, cfg)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	var progErr, queryErr error
	p.ProgressAchievement("a", -1, func(err error) { progErr = err })
	p.QueryLeaderboard("b", false, 0, func(_ []eos.LeaderboardEntry, err error) { queryErr = err })
	app.Advance(0)
	if !errors.Is(progErr, eos.ErrClosed) {
		t.Fatalf("ProgressAchievement after Close = %v, want ErrClosed", progErr)
	}
	if !errors.Is(queryErr, eos.ErrClosed) {
		t.Fatalf("QueryLeaderboard after Close = %v, want ErrClosed", queryErr)
	}
}

func TestOpenWithFakeDriverDevAuthStatsLeaderboardsPresenceAndClose(t *testing.T) {
	fd := eos.NewFakeDriver()
	fd.Player = eos.Player{
		ProductUserID: "puid-dev-1",
		DisplayName:   "DevPlayer",
		EpicAccountID: "eaid-dev-1",
	}
	fd.SeedLeaderboardDefinition("high_score_board", "high_score_stat")
	fd.SeedLeaderboard("high_score_board", false, []eos.LeaderboardEntry{
		{Rank: 1, UserID: "puid-other", Display: "Rival", Score: 500},
	})
	fd.SeedLeaderboard("high_score_board", true, []eos.LeaderboardEntry{
		{Rank: 1, UserID: "puid-friend", Display: "Friend", Score: 300},
	})

	devCfg := eos.Config{
		ProductID:    "prod",
		SandboxID:    "sand",
		DeploymentID: "dep",
	}.WithArgs([]string{"-AUTH_TYPE=developer", "-AUTH_LOGIN=localhost:6547", "-AUTH_PASSWORD=local-cred"})

	var platform *eos.Platform
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		platform, err = eos.Open(cx, devCfg, eos.WithDriver(fd))
		if err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	if eos.Current() != platform {
		t.Fatalf("Current() = %v, want %v", eos.Current(), platform)
	}

	var closeNotified int
	stopClose := platform.OnClose(func() { closeNotified++ })
	defer stopClose()

	var (
		gotPlayer eos.Player
		loginErr  error
	)
	platform.Login(func(p eos.Player, err error) {
		gotPlayer, loginErr = p, err
	})
	// Open hooks OnDisplayFrame so advancing a frame ticks EOS automatically.
	app.Advance(16)
	app.Advance(0)
	if loginErr != nil || !platform.SignedIn() || gotPlayer.ProductUserID != "puid-dev-1" || gotPlayer.EpicAccountID != "eaid-dev-1" {
		t.Fatalf("login player=%+v err=%v", gotPlayer, loginErr)
	}
	if auth := fd.LastAuth(); auth.Type != eos.AuthDeveloper || auth.ID != "localhost:6547" || auth.Token != "local-cred" {
		t.Fatalf("LastAuth = %+v", auth)
	}

	// Achievements, stats ingestion, leaderboard submit/query (global & friends), rich presence & clear.
	var (
		errs        []error
		globalRows  []eos.LeaderboardEntry
		friendsRows []eos.LeaderboardEntry
	)
	collect := func(err error) { errs = append(errs, err) }

	platform.UnlockAchievement("ACH_WIN", collect)
	platform.IngestStat("gems_collected", 25, collect)
	platform.SubmitScore("high_score_stat", 750, collect)
	platform.QueryLeaderboard("high_score_board", false, 10, func(rows []eos.LeaderboardEntry, err error) {
		globalRows = rows
		collect(err)
	})
	platform.QueryLeaderboard("high_score_board", true, 10, func(rows []eos.LeaderboardEntry, err error) {
		friendsRows = rows
		collect(err)
	})
	platform.SetRichPresence(eos.PresenceUpdate{
		RichText: "Forest 1-2",
		JoinInfo: "join:lobby-42",
		Data:     map[string]string{"mode": "coop"},
	}, collect)
	platform.ClearPresence(collect)

	app.Advance(16)
	app.Advance(0)

	if len(errs) != 7 {
		t.Fatalf("got %d results (%v), want 7", len(errs), errs)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("op %d err = %v", i, err)
		}
	}
	if unlocks := fd.Unlocks(); len(unlocks) != 1 || unlocks[0] != "ACH_WIN" {
		t.Fatalf("unlocks = %v", unlocks)
	}
	if fd.StatTotal("gems_collected") != 25 {
		t.Fatalf("StatTotal = %d, want 25", fd.StatTotal("gems_collected"))
	}
	if len(globalRows) != 2 || globalRows[0].UserID != "puid-dev-1" || globalRows[0].Score != 750 || globalRows[0].Rank != 1 {
		t.Fatalf("globalRows = %+v", globalRows)
	}
	if len(friendsRows) != 2 || friendsRows[0].UserID != "puid-dev-1" || friendsRows[1].UserID != "puid-friend" {
		t.Fatalf("friendsRows = %+v", friendsRows)
	}
	if ps := fd.Presences(); len(ps) != 1 || ps[0].RichText != "Forest 1-2" || ps[0].JoinInfo != "join:lobby-42" || ps[0].Data["mode"] != "coop" {
		t.Fatalf("presences = %+v", ps)
	}
	if fd.ClearPresenceCount() != 1 {
		t.Fatalf("ClearPresenceCount = %d, want 1", fd.ClearPresenceCount())
	}

	if err := platform.Close(); err != nil {
		t.Fatal(err)
	}
	if !platform.Closed() || eos.Current() != nil || closeNotified != 1 {
		t.Fatalf("closed=%v current=%v closeNotified=%d", platform.Closed(), eos.Current(), closeNotified)
	}
}

func TestOpenWithoutNativeLibraryReturnsErrUnavailable(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		c := eos.Config{
			ProductID:    "prod",
			SandboxID:    "sand",
			DeploymentID: "dep",
			LibraryPath:  "/nonexistent/path/to/libEOSSDK-missing",
		}
		if _, err := eos.Open(cx, c); !errors.Is(err, eos.ErrUnavailable) {
			t.Errorf("Open missing lib = %v, want ErrUnavailable", err)
		}
		return core.View{}
	})
	app.Advance(0)
	if eos.Current() != nil {
		t.Fatalf("Current() = %v after failed Open, want nil", eos.Current())
	}
}

// asyncGoroutineDriver completes callbacks on a background goroutine to test race-free engine-goroutine marshaling.
type asyncGoroutineDriver struct {
	fake
	// fired receives once a background goroutine has returned from a done callback, so the test waits for the off-goroutine completion itself rather than guessing how many frames the scheduler needs to run it.
	fired chan struct{}
}

func (d *asyncGoroutineDriver) Login(code string, done func(eos.Player, error)) {
	go func() {
		done(eos.Player{ProductUserID: "p-async", DisplayName: "Async"}, nil)
		d.fired <- struct{}{}
	}()
}

func (d *asyncGoroutineDriver) UnlockAchievement(id string, done func(error)) {
	go func() {
		done(nil)
		d.fired <- struct{}{}
	}()
}

// waitFired blocks until the driver's background goroutine has completed its callback, which has by then posted the result to the engine goroutine.
func (d *asyncGoroutineDriver) waitFired(t *testing.T, what string) {
	t.Helper()
	select {
	case <-d.fired:
	case <-time.After(10 * time.Second):
		t.Fatalf("driver never completed the async %s callback", what)
	}
}

func TestOffGoroutineCallbackMarshalingRaceSafe(t *testing.T) {
	d := &asyncGoroutineDriver{fired: make(chan struct{}, 1)}
	var platform *eos.Platform
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		platform, err = eos.New(cx, cfg, d)
		if err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	loggedCh := make(chan eos.Player, 1)
	platform.Login(func(p eos.Player, err error) {
		if err != nil {
			t.Errorf("login err = %v", err)
		}
		loggedCh <- p
	})
	d.waitFired(t, "login")
	for i := 0; i < 100; i++ {
		app.Advance(1)
		select {
		case p := <-loggedCh:
			if p.ProductUserID != "p-async" {
				t.Fatalf("player = %+v", p)
			}
			goto loggedIn
		default:
		}
	}
	t.Fatal("timed out waiting for async login callback")

loggedIn:
	doneCh := make(chan error, 1)
	platform.UnlockAchievement("ACH_ASYNC", func(err error) {
		doneCh <- err
	})
	d.waitFired(t, "unlock")
	for i := 0; i < 100; i++ {
		app.Advance(1)
		select {
		case err := <-doneCh:
			if err != nil {
				t.Fatalf("unlock err = %v", err)
			}
			return
		default:
		}
	}
	t.Fatal("timed out waiting for async unlock callback")
}
