package leaderboard_test

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const steamCatalogYAML = `version: 2
leaderboards:
  - name: high-score
    gameCenter: dev.nsgo.game.example.high_score
    steam: global_high
  - name: fastest-run
    steam:
      name: fastest_run
      sort: asc
      display: milliseconds
  - name: weekly-overwrite
    steam:
      name: weekly_overwrite
      sort: desc
      display: seconds
      upload: forceUpdate
  - name: ios-only
    gameCenter: dev.nsgo.game.example.ios_only
`

func parseSteamCatalog(t *testing.T) *leaderboard.Catalog {
	t.Helper()
	c, err := leaderboard.Parse([]byte(steamCatalogYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func TestSteamProviderSelectionAndFallback(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	var child *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		child = cx.Child()
		child.Run(func() {
			if _, err := steamworks.Open(child, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake}); err != nil {
				t.Fatalf("steamworks.Open: %v", err)
			}
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux}))

	// Desktop OSes select ProviderSteam when client is open.
	for _, env := range []core.Environment{
		{OS: core.OSWindows},
		{OS: core.OSLinux},
		{OS: core.OSMacOS, CanUseGameServices: true},
	} {
		var got leaderboard.Provider
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			got = leaderboard.ProviderFor(cx.Env())
			return core.View{}
		}, nsgotest.Environment(env))
		if got != leaderboard.ProviderSteam {
			t.Errorf("ProviderFor(%+v) with Steam open = %v, want steam", env, got)
		}
	}

	// Simulated and mini-program never select ProviderSteam.
	var simGot, mpGot leaderboard.Provider
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		simGot = leaderboard.ProviderFor(cx.Env())
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Simulated: true}))
	if simGot != leaderboard.ProviderNone {
		t.Errorf("simulated macOS = %v, want none", simGot)
	}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mpGot = leaderboard.ProviderFor(cx.Env())
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows, MiniProgramSignIn: true}))
	if mpGot != leaderboard.ProviderMiniGame {
		t.Errorf("mini program = %v, want miniGame", mpGot)
	}

	// Closing Steam restores normal selection.
	app.Post(func() { child.Dispose() })
	app.Settle()
	var afterWin leaderboard.Provider
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		afterWin = leaderboard.ProviderFor(cx.Env())
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))
	if afterWin != leaderboard.ProviderNone {
		t.Errorf("ProviderFor(windows) after Steam close = %v, want none", afterWin)
	}
}

func TestSteamSubmitRangesAndOverlay(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	fake.SteamIDValue = 1003
	fake.Persona = "Ada"
	fake.Friends = map[uint64]string{
		1001: "Alice",
		1002: "Bob",
		1004: "Cara",
		1005: "Dan",
	}
	fake.FriendIDs = []uint64{1002, 1004}
	fake.SeedLeaderboardScore("global_high", 1001, "Alice", 5000)
	fake.SeedLeaderboardScore("global_high", 1002, "Bob", 4000)
	fake.SeedLeaderboardScore("global_high", 1004, "Cara", 2000)
	fake.SeedLeaderboardScore("global_high", 1005, "Dan", 1000)

	var svc *leaderboard.Service
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if _, err := steamworks.Open(cx, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake}); err != nil {
			t.Fatalf("steamworks.Open: %v", err)
		}
		var err error
		svc, err = leaderboard.New(cx, parseSteamCatalog(t))
		if err != nil {
			t.Fatalf("leaderboard.New: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))

	if svc.Provider() != leaderboard.ProviderSteam || !svc.Available() {
		t.Fatalf("Provider=%v Available=%v", svc.Provider(), svc.Available())
	}
	if !svc.Supports("high-score") || !svc.Supports("fastest-run") || svc.Supports("ios-only") {
		t.Fatalf("Supports mismatch: high=%v fastest=%v ios=%v", svc.Supports("high-score"), svc.Supports("fastest-run"), svc.Supports("ios-only"))
	}

	// SignIn populates Player with SteamID and PersonaName.
	var signedIn leaderboard.Player
	var signErr error
	svc.SignIn(func(p leaderboard.Player, err error) { signedIn, signErr = p, err })
	app.Settle()
	if signErr != nil || !signedIn.Authenticated || signedIn.ID != "1003" || signedIn.DisplayName != "Ada" || !svc.SignedIn() {
		t.Fatalf("SignIn = %+v, err=%v", signedIn, signErr)
	}

	pumpTwo := func() {
		// Step 1: FindOrCreateLeaderboard completes; Step 2: Upload/Download completes.
		app.Advance(16 * time.Millisecond)
		app.Settle()
		app.Advance(16 * time.Millisecond)
		app.Settle()
	}

	// Submit high-score (keepBest by default, desc, numeric) with details.
	submitErr := errors.New("not called")
	svc.SubmitWithDetails("high-score", 3000, []int32{11, 22}, func(err error) { submitErr = err })
	pumpTwo()
	if submitErr != nil {
		t.Fatalf("SubmitWithDetails(high-score): %v", submitErr)
	}
	info, ok := fake.LeaderboardInfo("global_high")
	if !ok || info.Sort != steamworks.LeaderboardSortDescending || info.Display != steamworks.LeaderboardDisplayNumeric {
		t.Fatalf("global_high info = %+v, %v", info, ok)
	}
	// Worse score with keepBest should not replace 3000.
	svc.Submit("high-score", 1500, func(err error) { submitErr = err })
	app.Advance(16 * time.Millisecond) // board handle cached, single pump suffices
	app.Settle()
	if submitErr != nil {
		t.Fatalf("second Submit(high-score): %v", submitErr)
	}

	// Submit fastest-run (asc, milliseconds, keepBest).
	svc.Submit("fastest-run", 12500, func(err error) { submitErr = err })
	pumpTwo()
	if submitErr != nil {
		t.Fatalf("Submit(fastest-run): %v", submitErr)
	}
	fastInfo, ok := fake.LeaderboardInfo("fastest_run")
	if !ok || fastInfo.Sort != steamworks.LeaderboardSortAscending || fastInfo.Display != steamworks.LeaderboardDisplayTimeMilliSeconds {
		t.Fatalf("fastest_run info = %+v, %v", fastInfo, ok)
	}

	// Submit weekly-overwrite (forceUpdate, seconds).
	svc.Submit("weekly-overwrite", 900, func(err error) { submitErr = err })
	pumpTwo()
	if submitErr != nil {
		t.Fatalf("Submit(weekly-overwrite 900): %v", submitErr)
	}
	svc.Submit("weekly-overwrite", 400, func(err error) { submitErr = err })
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if submitErr != nil {
		t.Fatalf("Submit(weekly-overwrite 400): %v", submitErr)
	}
	uploads := fake.UploadedScores()
	if len(uploads) != 5 {
		t.Fatalf("uploads count = %d, want 5: %+v", len(uploads), uploads)
	}
	if uploads[0].Method != steamworks.LeaderboardUploadKeepBest || !slices.Equal(uploads[0].Details, []int32{11, 22}) {
		t.Fatalf("first upload = %+v", uploads[0])
	}
	if uploads[4].Method != steamworks.LeaderboardUploadForceUpdate || uploads[4].Score != 400 {
		t.Fatalf("last upload = %+v", uploads[4])
	}

	// Verify Scores: Global, AroundPlayer, and Friends.
	var entries []leaderboard.Entry
	var scoresErr error
	svc.Scores("high-score", leaderboard.Query{Players: leaderboard.Global, Limit: 3}, func(e []leaderboard.Entry, err error) {
		entries, scoresErr = e, err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	wantGlobal := []leaderboard.Entry{
		{LeaderboardID: "global_high", PlayerID: "1001", DisplayName: "Alice", Score: 5000, Rank: 1},
		{LeaderboardID: "global_high", PlayerID: "1002", DisplayName: "Bob", Score: 4000, Rank: 2},
		{LeaderboardID: "global_high", PlayerID: "1003", DisplayName: "Ada", Score: 3000, Rank: 3},
	}
	if scoresErr != nil || !slices.Equal(entries, wantGlobal) {
		t.Fatalf("Global Scores:\ngot  %+v (err=%v)\nwant %+v", entries, scoresErr, wantGlobal)
	}

	svc.Scores("high-score", leaderboard.Query{AroundPlayer: true, Limit: 3}, func(e []leaderboard.Entry, err error) {
		entries, scoresErr = e, err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	wantAround := []leaderboard.Entry{
		{LeaderboardID: "global_high", PlayerID: "1002", DisplayName: "Bob", Score: 4000, Rank: 2},
		{LeaderboardID: "global_high", PlayerID: "1003", DisplayName: "Ada", Score: 3000, Rank: 3},
		{LeaderboardID: "global_high", PlayerID: "1004", DisplayName: "Cara", Score: 2000, Rank: 4},
	}
	if scoresErr != nil || !slices.Equal(entries, wantAround) {
		t.Fatalf("AroundPlayer Scores:\ngot  %+v (err=%v)\nwant %+v", entries, scoresErr, wantAround)
	}

	svc.Scores("high-score", leaderboard.Query{Players: leaderboard.Friends, Limit: 10}, func(e []leaderboard.Entry, err error) {
		entries, scoresErr = e, err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if scoresErr != nil || !slices.Equal(entries, wantAround) {
		t.Fatalf("Friends Scores:\ngot  %+v (err=%v)\nwant %+v", entries, scoresErr, wantAround)
	}

	// ForceUpdate board should have Ada's overwritten score 400.
	svc.Scores("weekly-overwrite", leaderboard.Query{Limit: 5}, func(e []leaderboard.Entry, err error) {
		entries, scoresErr = e, err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if scoresErr != nil || len(entries) != 1 || entries[0].Score != 400 || entries[0].DisplayName != "Ada" {
		t.Fatalf("weekly-overwrite Scores = %+v, err=%v", entries, scoresErr)
	}

	// Show opens Steam Overlay "stats" dialog; Hide succeeds.
	if err := svc.Show("high-score"); err != nil {
		t.Fatalf("Show: %v", err)
	}
	if err := svc.Hide(); err != nil {
		t.Fatalf("Hide: %v", err)
	}
	if got := fake.OverlayDialogs(); !slices.Equal(got, []string{"stats"}) {
		t.Fatalf("OverlayDialogs = %v, want [stats]", got)
	}

	// Error paths: missing Steam ID, out-of-range int32 score.
	svc.Submit("ios-only", 10, func(err error) { submitErr = err })
	app.Settle()
	if !errors.Is(submitErr, leaderboard.ErrNoPlatformID) {
		t.Fatalf("Submit(ios-only) = %v, want ErrNoPlatformID", submitErr)
	}
	svc.Submit("high-score", int64(math.MaxInt32)+1, func(err error) { submitErr = err })
	app.Settle()
	if submitErr == nil {
		t.Fatal("Submit accepted score > MaxInt32 on Steam")
	}
}
