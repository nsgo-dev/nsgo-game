package steam_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steam"
	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestNewClientDriverBridgesSharedSteamworksClient(t *testing.T) {
	fake := steamworks.NewFakeDriver()
	fake.SteamIDValue = 76561198000000099
	fake.Persona = "Grace"
	fake.Friends = map[uint64]string{76561198000000010: "Linus"}
	fake.SeedLeaderboardScore("high_scores", 76561198000000010, "Linus", 900)

	var p *steam.Platform
	var client *steamworks.Client
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		client, err = steamworks.Open(cx, steamworks.Options{AppID: 480, Args: []string{}, Driver: fake})
		if err != nil {
			t.Fatalf("steamworks.Open: %v", err)
		}
		p, err = steam.New(cx, steam.NewClientDriver(client))
		if err != nil {
			t.Fatalf("steam.New: %v", err)
		}
		return core.View{}
	})

	var initErr error
	p.Init(func(_ steam.Player, err error) { initErr = err })
	app.Advance(0)
	if initErr != nil || !p.SignedIn() || p.Player().PersonaName != "Grace" || p.Player().SteamID != "76561198000000099" {
		t.Fatalf("Init: err=%v player=%+v", initErr, p.Player())
	}

	var err1, err2, err3, err4, err5 error
	p.Unlock("ACH_WIN", func(err error) { err1 = err })
	p.SetStatInt("wins", 7, func(err error) { err2 = err })
	p.SetStatFloat("accuracy", 0.95, func(err error) { err3 = err })
	p.UpdateAvgRateStat("score_rate", 250, 10, func(err error) { err4 = err })
	p.IndicateAchievementProgress("ACH_GEMS", 10, 50, func(err error) { err5 = err })
	app.Advance(0)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil {
		t.Fatalf("staging errors: %v %v %v %v %v", err1, err2, err3, err4, err5)
	}

	var gotInt int64
	var gotFloat float64
	p.GetStatInt("wins", func(v int64, err error) {
		if err != nil {
			t.Errorf("GetStatInt: %v", err)
		}
		gotInt = v
	})
	p.GetStatFloat("accuracy", func(v float64, err error) {
		if err != nil {
			t.Errorf("GetStatFloat: %v", err)
		}
		gotFloat = v
	})
	app.Advance(0)
	if gotInt != 7 || !(gotFloat >= 0.94) || !(gotFloat <= 0.96) {
		t.Fatalf("GetStatInt=%d GetStatFloat=%v", gotInt, gotFloat)
	}

	// StoreStats, UploadScore, and Scores run non-blockingly on the engine goroutine and complete when frames pump callbacks.
	storeDone := false
	var storeErr error
	p.StoreStats(func(err error) {
		storeDone = true
		storeErr = err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if !storeDone || storeErr != nil {
		t.Fatalf("StoreStats: done=%v err=%v", storeDone, storeErr)
	}
	if !fake.Achievements()["ACH_WIN"] || fake.IntStats()["wins"] != 7 {
		t.Fatalf("committed ach=%v stats=%v", fake.Achievements(), fake.IntStats())
	}

	// UploadScore over shared client (frame 1 resolves board, frame 2 completes upload).
	upDone := false
	var upErr error
	p.UploadScore("high_scores", 1200, true, func(err error) {
		upDone = true
		upErr = err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if !upDone || upErr != nil {
		t.Fatalf("UploadScore: done=%v err=%v", upDone, upErr)
	}

	// Scores over shared client (board handle cached -> single frame suffices).
	scoresDone := false
	var gotScores []steam.Entry
	var scoresErr error
	p.Scores("high_scores", false, 5, func(e []steam.Entry, err error) {
		scoresDone = true
		gotScores = e
		scoresErr = err
	})
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if !scoresDone || scoresErr != nil || len(gotScores) != 2 || gotScores[0].PersonaName != "Grace" || gotScores[0].Score != 1200 || gotScores[1].PersonaName != "Linus" {
		t.Fatalf("Scores: done=%v err=%v got=%+v", scoresDone, scoresErr, gotScores)
	}

	// Closing Platform cancels in-flight async calls without delivering callbacks.
	fake.DeferStoreCallback = true
	calledAfterClose := false
	p.StoreStats(func(error) { calledAfterClose = true })
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	fake.EmitUserStatsStored(1)
	app.Advance(16 * time.Millisecond)
	app.Settle()
	if calledAfterClose {
		t.Fatal("StoreStats callback ran after Platform.Close")
	}
}
