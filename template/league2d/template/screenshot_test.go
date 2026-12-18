package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestScreenshots takes a round in play and its results, for store pages and reviews. It runs only on a target that has pixels, such as go tool nsgo test -target web -run '^TestScreenshots$' ., which saves the shots under .nsgo/test/screenshots/<target>. A browser cannot run the game's server, so the boards show standings the test makes up rather than a server's; online_test.go plays against a real one.
func TestScreenshots(t *testing.T) {
	if nsgotest.Target() == "" {
		t.Skip("headless runs have no pixels; run under nsgo test -target")
	}
	app, g := startGame(t, "http://127.0.0.1:1")
	// A target runs frames in real time, so the test places the marker in the zone for each hit rather than waiting for it.
	c := touch{app}
	c.press()
	for range 4 {
		g.round.Marker = g.round.ZoneCenter
		c.press()
	}
	app.Advance(frame)
	app.Screenshot("league2d-playing")

	// Run the clock to its last frame rather than through a minute of frames.
	g.round.Elapsed = g.round.cfg.Length - frame
	app.Advance(2 * frame)
	app.WaitUntil(syncWait, func() bool { return g.boards.Get() != boardsLoading })
	me := "f00d5eed"
	score := int64(g.round.Score)
	var top []client.Entry
	for i, s := range []int64{score + 140, score + 90, score + 40, score, score - 10, score - 20} {
		account := fmt.Sprintf("%x5eed", 0xa1+i*0x11)
		if s == score {
			account = me
		}
		top = append(top, client.Entry{Rank: i + 1, Account: account, Score: s, Achieved: time.Now()})
	}
	week := top[2:]
	weekly := make([]client.Entry, len(week))
	for i, e := range week {
		e.Rank = i + 1
		weekly[i] = e
	}
	g.synced(nil, syncResult{Account: me, Standings: []standing{
		{Top: top, Own: top[3], Ranked: true},
		{Top: weekly, Own: weekly[1], Ranked: true},
	}}, nil)
	app.Advance(frame)
	app.Find("id:global-rank-4")
	app.Screenshot("league2d-results")
}
