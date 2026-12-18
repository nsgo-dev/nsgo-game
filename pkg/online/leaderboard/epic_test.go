package leaderboard_test

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestEpicCatalogV3RoundTrip(t *testing.T) {
	data, err := os.ReadFile("testdata/leaderboards_v3.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := leaderboard.Parse(data)
	if err != nil {
		t.Fatalf("Parse v3: %v", err)
	}
	if cat.Version != 3 {
		t.Fatalf("Version = %d, want 3", cat.Version)
	}
	hs, ok := cat.Board("high-score")
	if !ok || hs.ID(leaderboard.ProviderEpic) != "high_score" || hs.Epic.EffectiveStat() != "high_score" {
		t.Fatalf("high-score = %+v", hs)
	}
	fr, ok := cat.Board("fastest-run")
	if !ok || fr.ID(leaderboard.ProviderEpic) != "fastest_run_board" || fr.Epic.EffectiveStat() != "fastest_run_ms" {
		t.Fatalf("fastest-run = %+v", fr)
	}
	out, err := cat.Encode()
	if err != nil {
		t.Fatalf("Encode v3: %v", err)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("v3 round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, data)
	}
	if leaderboard.ProviderEpic.String() != "epic" {
		t.Fatalf("ProviderEpic.String() = %q", leaderboard.ProviderEpic.String())
	}
}

func TestEOSLeaderboardSignInSubmitAndRanges(t *testing.T) {
	src := `version: 3
leaderboards:
  - name: high-score
    epic:
      id: high_score_board
      stat: high_score_stat
  - name: no-epic
    gameCenter: com.example.gc_only
`
	cat, err := leaderboard.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}

	fd := eos.NewFakeDriver()
	fd.Player = eos.Player{ProductUserID: "puid-lb-1", DisplayName: "TopPlayer"}
	fd.SeedLeaderboardDefinition("high_score_board", "high_score_stat")
	fd.SeedLeaderboard("high_score_board", false, []eos.LeaderboardEntry{
		{Rank: 1, UserID: "puid-rival", Display: "Rival", Score: 900},
		{Rank: 2, UserID: "puid-other", Display: "Other", Score: 400},
	})
	fd.SeedLeaderboard("high_score_board", true, []eos.LeaderboardEntry{
		{Rank: 1, UserID: "puid-friend", Display: "Friend", Score: 600},
	})

	cfg := eos.Config{
		ProductID:    "prod",
		SandboxID:    "sand",
		DeploymentID: "dep",
		ExchangeCode: "exch-lb",
	}

	var (
		platform *eos.Platform
		svc      *leaderboard.Service
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		platform, err = eos.Open(cx, cfg, eos.WithDriver(fd))
		if err != nil {
			t.Fatal(err)
		}
		svc, err = leaderboard.New(cx, cat, leaderboard.WithEOSPlatform(platform))
		if err != nil {
			t.Fatal(err)
		}
		if got := leaderboard.ProviderFor(cx.Env()); got != leaderboard.ProviderEpic {
			t.Errorf("ProviderFor = %v, want ProviderEpic", got)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux}))

	if svc.Provider() != leaderboard.ProviderEpic || !svc.Available() {
		t.Fatalf("Provider=%v Available=%v", svc.Provider(), svc.Available())
	}
	if !svc.Supports("high-score") || svc.Supports("no-epic") {
		t.Fatalf("Supports(high-score)=%v Supports(no-epic)=%v", svc.Supports("high-score"), svc.Supports("no-epic"))
	}
	if id, err := svc.ID("high-score"); err != nil || id != "high_score_board" {
		t.Fatalf("ID(high-score) = %q, %v", id, err)
	}
	if err := svc.Show("high-score"); !errors.Is(err, leaderboard.ErrUnsupported) {
		t.Fatalf("Show = %v, want ErrUnsupported", err)
	}
	if err := svc.Hide(); err != nil {
		t.Fatalf("Hide = %v", err)
	}

	// Submitting before SignIn yields ErrUnauthenticated.
	var preErr error
	svc.Submit("high-score", 100, func(err error) { preErr = err })
	app.Advance(16)
	app.Advance(0)
	if !errors.Is(preErr, leaderboard.ErrUnauthenticated) {
		t.Fatalf("Submit before SignIn = %v, want ErrUnauthenticated", preErr)
	}

	// Sign in via EOS.
	var (
		signedPlayer leaderboard.Player
		signErr      error
		signedDone   bool
	)
	svc.SignIn(func(p leaderboard.Player, err error) {
		signedPlayer, signErr, signedDone = p, err, true
	})
	app.Advance(16)
	app.Advance(0)
	if !signedDone || signErr != nil || !svc.SignedIn() || signedPlayer.ID != "puid-lb-1" || signedPlayer.DisplayName != "TopPlayer" {
		t.Fatalf("SignIn done=%v err=%v player=%+v", signedDone, signErr, signedPlayer)
	}

	// Submit score (submitted to backing stat high_score_stat).
	var submitErr error
	submitDone := false
	svc.Submit("high-score", 1200, func(err error) {
		submitErr, submitDone = err, true
	})
	app.Advance(16)
	app.Advance(0)
	if !submitDone || submitErr != nil {
		t.Fatalf("Submit done=%v err=%v", submitDone, submitErr)
	}
	if subs := fd.ScoreSubmissions(); len(subs) != 1 || subs[0].Board != "high_score_stat" || subs[0].Score != 1200 {
		t.Fatalf("ScoreSubmissions = %+v", subs)
	}

	// Query Global and Friends ranges.
	var (
		globalEntries  []leaderboard.Entry
		friendsEntries []leaderboard.Entry
		qErr1, qErr2   error
	)
	svc.Scores("high-score", leaderboard.Query{Players: leaderboard.Global, Limit: 2}, func(entries []leaderboard.Entry, err error) {
		globalEntries, qErr1 = entries, err
	})
	svc.Scores("high-score", leaderboard.Query{Players: leaderboard.Friends, Limit: 10}, func(entries []leaderboard.Entry, err error) {
		friendsEntries, qErr2 = entries, err
	})
	app.Advance(16)
	app.Advance(0)
	if qErr1 != nil || qErr2 != nil {
		t.Fatalf("Scores errs = %v, %v", qErr1, qErr2)
	}
	if len(globalEntries) != 2 || globalEntries[0].LeaderboardID != "high_score_board" || globalEntries[0].PlayerID != "puid-lb-1" || globalEntries[0].Score != 1200 || globalEntries[0].Rank != 1 {
		t.Fatalf("globalEntries = %+v", globalEntries)
	}
	if len(friendsEntries) != 2 || friendsEntries[0].PlayerID != "puid-lb-1" || friendsEntries[1].PlayerID != "puid-friend" {
		t.Fatalf("friendsEntries = %+v", friendsEntries)
	}

	// Board without epic ID fails with ErrNoPlatformID.
	var noIDErr error
	svc.Scores("no-epic", leaderboard.Query{}, func(_ []leaderboard.Entry, err error) { noIDErr = err })
	app.Advance(0)
	if !errors.Is(noIDErr, leaderboard.ErrNoPlatformID) {
		t.Fatalf("Scores(no-epic) = %v, want ErrNoPlatformID", noIDErr)
	}

	// Closing EOS platform makes Service unavailable.
	if err := platform.Close(); err != nil {
		t.Fatal(err)
	}
	if svc.Available() {
		t.Fatal("Service still Available after platform.Close")
	}
}

func TestEOSLeaderboardDropsCallbacksAfterChildScopeDisposed(t *testing.T) {
	cat, err := leaderboard.Parse([]byte("version: 3\nleaderboards:\n  - name: high-score\n    epic: high_score_board\n"))
	if err != nil {
		t.Fatal(err)
	}
	fd := eos.NewFakeDriver()
	cfg := eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d", ExchangeCode: "x"}

	var (
		showChild *core.Signal[bool]
		called    int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		platform, err := eos.Open(cx, cfg, eos.WithDriver(fd))
		if err != nil {
			t.Fatal(err)
		}
		showChild = core.NewSignal(cx, true)
		return core.Show{
			When: showChild.Get,
			Then: func(child *core.Scope) core.Node {
				svc, err := leaderboard.New(child, cat, leaderboard.WithEOSPlatform(platform))
				if err != nil {
					t.Fatal(err)
				}
				svc.SignIn(func(leaderboard.Player, error) { called++ })
				return core.View{}
			},
		}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux}))

	// Dispose the child scope while EOS Login is still queued.
	showChild.Set(false)
	app.Advance(0)

	// Pump the still-open root EOS platform; the disposed Service must not deliver the callback.
	app.Advance(16)
	app.Advance(0)
	if called != 0 {
		t.Fatalf("disposed Service delivered %d callbacks, want 0", called)
	}
}
