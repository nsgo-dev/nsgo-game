package achievements_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/achievements"
	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const steamAchievementsYAML = `version: 2
achievements:
  - id: first-match
    title: First Match
    platforms:
      gameCenter: gc.first
      steam: ACH_FIRST
  - id: gem-collector
    title: Gem Collector
    steps: 500
    platforms:
      gameCenter: gc.gems
      steam:
        achievement: ACH_GEMS
        stat: gems
        thresholds:
          - 100
          - 250
          - 400
  - id: high-roller
    title: High Roller
    platforms:
      steam: ACH_HIGH_ROLLER
  - id: apple-only
    title: Apple Only
    platforms:
      gameCenter: gc.apple
`

func newSteamTracker(t *testing.T) *achievements.Tracker {
	t.Helper()
	set, err := achievements.Parse([]byte(steamAchievementsYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tr, err := achievements.NewTracker(set)
	if err != nil {
		t.Fatalf("NewTracker: %v", err)
	}
	return tr
}

func TestSteamServiceForSelection(t *testing.T) {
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
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))

	// Desktop OSes select Steam while client is open.
	for _, os := range []core.OS{core.OSWindows, core.OSLinux, core.OSMacOS} {
		if got := achievements.ServiceFor(os); got != achievements.Steam {
			t.Errorf("ServiceFor(%q) with Steam open = %q, want steam", os, got)
		}
	}
	// Mobile and web never select Steam.
	if got := achievements.ServiceFor(core.OSIOS); got != achievements.GameCenter {
		t.Errorf("ServiceFor(ios) = %q, want gameCenter", got)
	}
	if got := achievements.ServiceFor(core.OSAndroid); got != achievements.PlayGames {
		t.Errorf("ServiceFor(android) = %q, want playGames", got)
	}
	if got := achievements.ServiceFor(core.OSWeb); got != "" {
		t.Errorf("ServiceFor(web) = %q, want empty", got)
	}

	// Closing Steam restores normal selection.
	app.Post(func() { child.Dispose() })
	app.Settle()
	if got := achievements.ServiceFor(core.OSWindows); got != "" {
		t.Errorf("ServiceFor(windows) after Steam close = %q, want empty", got)
	}
	if got := achievements.ServiceFor(core.OSMacOS); got != achievements.GameCenter {
		t.Errorf("ServiceFor(macos) after Steam close = %q, want gameCenter", got)
	}
}

func TestSteamUnlockProgressThresholdsAndStoreStatsBatching(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	fake.SteamIDValue = 76561198000000042
	fake.Persona = "Ada"

	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		if _, err := steamworks.Open(cx, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake}); err != nil {
			t.Fatalf("steamworks.Open: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux}))

	tr := newSteamTracker(t)
	var player gameservices.Player
	var signErr error
	achievements.SignIn(scope, tr, func(p gameservices.Player, err error) {
		player, signErr = p, err
	})
	app.Settle()
	if signErr != nil || !player.Authenticated || player.ID != "76561198000000042" || player.DisplayName != "Ada" {
		t.Fatalf("SignIn = %+v, err=%v", player, signErr)
	}
	if tr.Service() != achievements.Steam {
		t.Fatalf("Tracker.Service() = %q, want steam", tr.Service())
	}

	// Multiple updates in one turn batch into a single StoreStats call.
	mustOK(t, tr.Unlock("first-match"))
	mustOK(t, tr.Unlock("high-roller"))
	mustOK(t, tr.Add("gem-collector", 50))
	mustOK(t, tr.Unlock("apple-only")) // no Steam ID, ignored on Steam

	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()

	if fake.StoreStatsCount() != 1 {
		t.Fatalf("StoreStatsCount after batched turn = %d, want 1", fake.StoreStatsCount())
	}
	if !fake.Achievements()["ACH_FIRST"] || !fake.Achievements()["ACH_HIGH_ROLLER"] || fake.Achievements()["ACH_GEMS"] {
		t.Fatalf("committed achievements = %+v", fake.Achievements())
	}
	if got := fake.IntStats()["gems"]; got != 50 {
		t.Fatalf("committed stat gems = %d, want 50", got)
	}
	// Step 50 is below first threshold (100), so no progress toast yet.
	if len(fake.ProgressToasts()) != 0 {
		t.Fatalf("unexpected progress toasts at 50/500: %+v", fake.ProgressToasts())
	}
	if pending := tr.Pending(achievements.Steam); len(pending) != 0 {
		t.Fatalf("pending = %v, want empty", pending)
	}

	// Cross threshold 100 -> 110/500 toast.
	mustOK(t, tr.Add("gem-collector", 60))
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()

	wantToasts := []steamworks.FakeProgressToast{{Achievement: "ACH_GEMS", Current: 110, Max: 500}}
	if got := fake.ProgressToasts(); !slices.Equal(got, wantToasts) {
		t.Fatalf("toasts after 110/500 = %+v, want %+v", got, wantToasts)
	}
	if fake.IntStats()["gems"] != 110 || fake.StoreStatsCount() != 2 {
		t.Fatalf("gems=%d storeCount=%d", fake.IntStats()["gems"], fake.StoreStatsCount())
	}

	// Jump across both 250 and 400 in one step -> single toast at 410/500.
	mustOK(t, tr.Add("gem-collector", 300))
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()

	wantToasts = append(wantToasts, steamworks.FakeProgressToast{Achievement: "ACH_GEMS", Current: 410, Max: 500})
	if got := fake.ProgressToasts(); !slices.Equal(got, wantToasts) {
		t.Fatalf("toasts after 410/500 = %+v, want %+v", got, wantToasts)
	}

	// Complete achievement (500/500) -> sets stat=500 + unlocks ACH_GEMS, no extra progress toast.
	mustOK(t, tr.Add("gem-collector", 90))
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()

	if !fake.Achievements()["ACH_GEMS"] || fake.IntStats()["gems"] != 500 {
		t.Fatalf("final state: ach=%v gems=%d", fake.Achievements(), fake.IntStats()["gems"])
	}
	if got := fake.ProgressToasts(); !slices.Equal(got, wantToasts) {
		t.Fatalf("unexpected toast on unlock: got %+v, want %+v", got, wantToasts)
	}
}

func TestSteamOfflinePendingProgressReportedOnReconnect(t *testing.T) {
	storage := map[string]string{}
	fake := steamworks.NewFakeDriver()

	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}), nsgotest.Storage(storage))

	// Phase 1: Play offline before Steamworks is open; progress persists in storage.
	tr := newSteamTracker(t)
	mustOK(t, tr.Persist(scope.Storage(), "game.achievements"))
	mustOK(t, tr.Unlock("first-match"))
	mustOK(t, tr.Add("gem-collector", 120))
	if got := tr.Pending(achievements.Steam); !slices.Equal(got, []string{"first-match", "gem-collector"}) {
		t.Fatalf("offline pending = %v", got)
	}

	// Phase 2: Open Steamworks and sign in; all offline pending progress batches into one StoreStats.
	app.Post(func() {
		if _, err := steamworks.Open(scope, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake}); err != nil {
			t.Errorf("steamworks.Open: %v", err)
		}
	})
	app.Settle()

	var signErr error
	achievements.SignIn(scope, tr, func(_ gameservices.Player, err error) { signErr = err })
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if signErr != nil {
		t.Fatalf("SignIn: %v", signErr)
	}
	if fake.StoreStatsCount() != 1 {
		t.Fatalf("reconnect StoreStatsCount = %d, want 1", fake.StoreStatsCount())
	}
	if !fake.Achievements()["ACH_FIRST"] || fake.IntStats()["gems"] != 120 {
		t.Fatalf("after reconnect: ach=%v stats=%v", fake.Achievements(), fake.IntStats())
	}
	if len(tr.Pending(achievements.Steam)) != 0 {
		t.Fatalf("pending after reconnect = %v", tr.Pending(achievements.Steam))
	}

	// Phase 3: Steam goes offline mid-session; progress fails and stays pending, then succeeds on Flush after reconnect.
	var errs []error
	tr.OnError(func(_ achievements.Definition, err error) { errs = append(errs, err) })

	fake.Offline = true
	mustOK(t, tr.Unlock("high-roller"))
	app.Settle()
	if len(errs) == 0 {
		t.Fatal("expected OnError while Steam offline")
	}
	if got := tr.Pending(achievements.Steam); !slices.Equal(got, []string{"high-roller"}) {
		t.Fatalf("pending after offline unlock = %v", got)
	}
	if fake.Achievements()["ACH_HIGH_ROLLER"] {
		t.Fatal("ACH_HIGH_ROLLER committed while offline")
	}

	// Back online -> Flush reports pending progress.
	fake.Offline = false
	tr.Flush()
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()

	if !fake.Achievements()["ACH_HIGH_ROLLER"] {
		t.Fatal("ACH_HIGH_ROLLER not committed after Flush")
	}
	if len(tr.Pending(achievements.Steam)) != 0 {
		t.Fatalf("pending after Flush = %v", tr.Pending(achievements.Steam))
	}
}

func TestSteamSignInUnauthenticatedWhenSteamIDZero(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	fake.SteamIDValue = 0

	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		if _, err := steamworks.Open(cx, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake}); err != nil {
			t.Fatalf("steamworks.Open: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))

	tr := newSteamTracker(t)
	var signErr error
	achievements.SignIn(scope, tr, func(_ gameservices.Player, err error) { signErr = err })
	app.Settle()
	if !errors.Is(signErr, gameservices.ErrUnauthenticated) {
		t.Fatalf("SignIn with SteamID=0 err = %v, want ErrUnauthenticated", signErr)
	}
	if tr.Service() != "" {
		t.Fatalf("connected despite unauthenticated Steam user: %q", tr.Service())
	}
}

func TestSteamReporterDirectNilCallbackStillStoresStats(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	var (
		scope  *core.Scope
		client *steamworks.Client
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		var err error
		client, err = steamworks.Open(cx, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake})
		if err != nil {
			t.Fatalf("steamworks.Open: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))

	r := achievements.Steamworks(scope, client)
	r.ReportAchievement("ACH_DIRECT", 100, nil)
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()

	if fake.StoreStatsCount() != 1 || !fake.Achievements()["ACH_DIRECT"] {
		t.Fatalf("direct ReportAchievement with nil done did not commit: count=%d ach=%v", fake.StoreStatsCount(), fake.Achievements())
	}
}
