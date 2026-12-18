package steamworks_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func openFakeClient(t *testing.T, fake *steamworks.FakeDriver) (*nsgotest.App, *steamworks.Client) {
	t.Helper()
	var client *steamworks.Client
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		c, err := steamworks.Open(cx, steamworks.Options{
			AppID:  480,
			Args:   []string{},
			Driver: fake,
		})
		if err != nil {
			t.Fatalf("steamworks.Open: %v", err)
		}
		client = c
		return core.View{}
	})
	return app, client
}

func TestStatsIntFloatAndAvgRate(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	app, client := openFakeClient(t, fake)

	stats := client.Stats()
	if err := stats.SetInt("gems", 42); err != nil {
		t.Fatalf("SetInt: %v", err)
	}
	if err := stats.SetFloat("distance_km", 12.5); err != nil {
		t.Fatalf("SetFloat: %v", err)
	}
	if err := stats.UpdateAvgRate("points_per_sec", 600, 30.0); err != nil {
		t.Fatalf("UpdateAvgRate: %v", err)
	}

	if got, err := stats.GetInt("gems"); err != nil || got != 42 {
		t.Fatalf("GetInt(gems) = %d, %v", got, err)
	}
	if got, err := stats.GetFloat("distance_km"); err != nil || got != 12.5 {
		t.Fatalf("GetFloat(distance_km) = %v, %v", got, err)
	}

	// Not committed until Store runs.
	if fake.StoreStatsCount() != 0 || len(fake.IntStats()) != 0 {
		t.Fatalf("stats committed before Store: count=%d ints=%v", fake.StoreStatsCount(), fake.IntStats())
	}

	done := make(chan error, 1)
	stats.StoreAsync(func(err error) { done <- err })
	app.Advance(16 * time.Millisecond)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("StoreAsync: %v", err)
		}
	default:
		t.Fatal("StoreAsync did not complete on Pump")
	}

	if fake.StoreStatsCount() != 1 {
		t.Fatalf("StoreStatsCount = %d, want 1", fake.StoreStatsCount())
	}
	if got := fake.IntStats()["gems"]; got != 42 {
		t.Fatalf("committed gems = %d, want 42", got)
	}
	if got := fake.FloatStats()["distance_km"]; got != 12.5 {
		t.Fatalf("committed distance_km = %v, want 12.5", got)
	}
	avgs := fake.AvgRateUpdates()
	if len(avgs) != 1 || avgs[0].Stat != "points_per_sec" || avgs[0].CountThisSession != 600 || avgs[0].SessionLength != 30.0 {
		t.Fatalf("AvgRateUpdates = %+v", avgs)
	}

	// Validation errors.
	if err := stats.SetInt("", 1); err == nil {
		t.Fatal("SetInt accepted empty name")
	}
	if err := stats.SetFloat("x", float32(math.NaN())); err == nil {
		t.Fatal("SetFloat accepted NaN")
	}
	if err := stats.UpdateAvgRate("x", 10, 0); err == nil {
		t.Fatal("UpdateAvgRate accepted zero sessionLength")
	}
	if err := stats.UpdateAvgRate("x", 10, -1); err == nil {
		t.Fatal("UpdateAvgRate accepted negative sessionLength")
	}
}

func TestAchievementsAndStoreFailure(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	app, client := openFakeClient(t, fake)

	if err := client.IndicateAchievementProgress("ACH_GEMS", 100, 500); err != nil {
		t.Fatalf("IndicateAchievementProgress: %v", err)
	}
	if err := client.SetAchievement("ACH_FIRST"); err != nil {
		t.Fatalf("SetAchievement: %v", err)
	}
	if got, err := client.GetAchievement("ACH_FIRST"); err != nil || !got {
		t.Fatalf("GetAchievement = %v, %v", got, err)
	}

	// Simulate non-OK EResult from UserStatsStored_t.
	fake.StoreStatsResult = 2
	var storeErr error
	client.StoreStatsAsync(func(err error) { storeErr = err })
	app.Advance(16 * time.Millisecond)
	if !errors.Is(storeErr, steamworks.ErrStoreStats) {
		t.Fatalf("expected ErrStoreStats for non-OK UserStatsStored_t, got %v", storeErr)
	}
	if fake.Achievements()["ACH_FIRST"] {
		t.Fatal("achievement committed despite failed StoreStats")
	}

	// Retry after clearing failure.
	fake.StoreStatsResult = 1
	storeErr = errors.New("not called")
	client.StoreStatsAsync(func(err error) { storeErr = err })
	app.Advance(16 * time.Millisecond)
	if storeErr != nil {
		t.Fatalf("retry StoreStatsAsync: %v", storeErr)
	}
	if !fake.Achievements()["ACH_FIRST"] {
		t.Fatal("ACH_FIRST not committed after successful StoreStats")
	}
	toasts := fake.ProgressToasts()
	if len(toasts) != 1 || toasts[0] != (steamworks.FakeProgressToast{Achievement: "ACH_GEMS", Current: 100, Max: 500}) {
		t.Fatalf("ProgressToasts = %+v", toasts)
	}

	// ClearAchievement and blocking StoreStats via goroutine + Pump.
	if err := client.ClearAchievement("ACH_FIRST"); err != nil {
		t.Fatalf("ClearAchievement: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.StoreStats(ctx)
	}()
	// Give goroutine a moment to invoke StoreStatsAsync before pumping.
	for fake.StoreStatsCount() < 3 {
		time.Sleep(time.Millisecond)
	}
	app.Advance(16 * time.Millisecond)
	if err := <-errCh; err != nil {
		t.Fatalf("blocking StoreStats: %v", err)
	}
	if fake.Achievements()["ACH_FIRST"] {
		t.Fatal("ACH_FIRST still set after ClearAchievement + StoreStats")
	}
}

func TestLeaderboardsAndPacking(t *testing.T) {
	for _, pack := range []int{4, 8} {
		t.Run("pack_"+string(rune('0'+pack)), func(t *testing.T) {
			fake := steamworks.NewFakeDriver()
			fake.Pack = pack
			fake.SteamIDValue = 1003
			fake.Persona = "Ada"
			fake.Friends = map[uint64]string{
				1001: "Alice",
				1002: "Bob",
				1004: "Cara",
				1005: "Dan",
			}
			fake.FriendIDs = []uint64{1002, 1004}
			fake.SeedLeaderboardScore("high_score", 1001, "Alice", 5000)
			fake.SeedLeaderboardScore("high_score", 1002, "Bob", 4000)
			fake.SeedLeaderboardScore("high_score", 1004, "Cara", 2000)
			fake.SeedLeaderboardScore("high_score", 1005, "Dan", 1000)

			app, client := openFakeClient(t, fake)

			var board steamworks.LeaderboardHandle
			var findErr error
			client.FindOrCreateLeaderboardAsync("high_score", steamworks.LeaderboardSortDescending, steamworks.LeaderboardDisplayNumeric, func(h steamworks.LeaderboardHandle, err error) {
				board, findErr = h, err
			})
			app.Advance(16 * time.Millisecond)
			if findErr != nil || board == 0 {
				t.Fatalf("FindOrCreateLeaderboard: handle=%d err=%v", board, findErr)
			}

			var upRes steamworks.LeaderboardUploadResult
			var upErr error
			client.UploadLeaderboardScoreAsync(board, steamworks.LeaderboardUploadKeepBest, 3000, []int32{7, 9}, func(r steamworks.LeaderboardUploadResult, err error) {
				upRes, upErr = r, err
			})
			app.Advance(16 * time.Millisecond)
			if upErr != nil || !upRes.Success || !upRes.ScoreChanged || upRes.Board != board || upRes.Score != 3000 || upRes.GlobalRank != 3 {
				t.Fatalf("UploadLeaderboardScore (pack %d) = %+v, err=%v", pack, upRes, upErr)
			}

			// Global range 1..3
			var global []steamworks.LeaderboardEntry
			var dlErr error
			client.DownloadLeaderboardEntriesAsync(board, steamworks.LeaderboardDataRequestGlobal, 1, 3, func(e []steamworks.LeaderboardEntry, err error) {
				global, dlErr = e, err
			})
			app.Advance(16 * time.Millisecond)
			if dlErr != nil || len(global) != 3 {
				t.Fatalf("Global download: len=%d err=%v", len(global), dlErr)
			}
			if global[0].PersonaName != "Alice" || global[0].GlobalRank != 1 || global[2].PersonaName != "Ada" || !slices.Equal(global[2].Details, []int32{7, 9}) {
				t.Fatalf("Global entries = %+v", global)
			}

			// Around user (-1..+1 -> Bob, Ada, Cara)
			var around []steamworks.LeaderboardEntry
			client.DownloadLeaderboardEntriesAsync(board, steamworks.LeaderboardDataRequestGlobalAroundUser, -1, 1, func(e []steamworks.LeaderboardEntry, err error) {
				around, dlErr = e, err
			})
			app.Advance(16 * time.Millisecond)
			if dlErr != nil || len(around) != 3 || around[0].PersonaName != "Bob" || around[1].PersonaName != "Ada" || around[2].PersonaName != "Cara" {
				t.Fatalf("Around user = %+v, err=%v", around, dlErr)
			}

			// Friends (Bob, Ada, Cara — Alice and Dan excluded)
			var friends []steamworks.LeaderboardEntry
			client.DownloadLeaderboardEntriesAsync(board, steamworks.LeaderboardDataRequestFriends, 1, 10, func(e []steamworks.LeaderboardEntry, err error) {
				friends, dlErr = e, err
			})
			app.Advance(16 * time.Millisecond)
			if dlErr != nil || len(friends) != 3 || friends[0].PersonaName != "Bob" || friends[1].PersonaName != "Ada" || friends[2].PersonaName != "Cara" {
				t.Fatalf("Friends = %+v, err=%v", friends, dlErr)
			}
		})
	}
}
