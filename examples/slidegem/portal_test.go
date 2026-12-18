package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakeSlideGemPortalSDK struct {
	mu          sync.Mutex
	events      []string
	breakGate   chan struct{}
	rewardGrant bool
	rewardErr   error
}

func (f *fakeSlideGemPortalSDK) record(ev string) {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
}

func (f *fakeSlideGemPortalSDK) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

func (f *fakeSlideGemPortalSDK) LoadingFinished(context.Context) error {
	f.record("loading")
	return nil
}
func (f *fakeSlideGemPortalSDK) GameplayStart(context.Context) error { f.record("start"); return nil }
func (f *fakeSlideGemPortalSDK) GameplayStop(context.Context) error  { f.record("stop"); return nil }
func (f *fakeSlideGemPortalSDK) Happytime(context.Context) error     { f.record("happytime"); return nil }

func (f *fakeSlideGemPortalSDK) CommercialBreak(ctx context.Context) error {
	f.record("break")
	f.mu.Lock()
	gate := f.breakGate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (f *fakeSlideGemPortalSDK) RewardedBreak(ctx context.Context) (bool, error) {
	f.record("rewarded")
	f.mu.Lock()
	grant := f.rewardGrant
	err := f.rewardErr
	f.mu.Unlock()
	return grant, err
}

func TestSlideGemPortalLifecycleBreakAndRewardedContinue(t *testing.T) {
	sdk := &fakeSlideGemPortalSDK{}
	var g *slideGemGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		g, node = newSlideGemWithPortal(cx, defaultSeed, liveops.PortalOptions{
			Provider: liveops.PortalPoki,
			SDK:      sdk,
			Timeout:  time.Second,
		})
		return node
	})

	// Initial load forwards Loaded + GameplayStarted to the portal SDK in order.
	app.WaitUntil(time.Second, func() bool {
		return len(sdk.snapshot()) >= 2
	})
	if got := sdk.snapshot()[:2]; !slices.Equal(got, []string{"loading", "start"}) {
		t.Fatalf("startup events = %v, want [loading start]", got)
	}

	// Triggering newGame runs a commercial break that pauses the loop, suspends
	// audio, and resets held input before resuming and resetting the board.
	gate := make(chan struct{})
	sdk.mu.Lock()
	sdk.breakGate = gate
	sdk.mu.Unlock()

	var (
		seedBefore uint64
		pausedMid  bool
		mutedMid   bool
		heldMid    bool
	)
	app.Post(func() {
		seedBefore = g.seed
		g.actions.Press(cellActionName(0, 0))
		g.newGame()
		pausedMid = g.loop.Paused
		mutedMid = g.mixer.Suspended()
		heldMid = g.actions.Pressed(cellActionName(0, 0))
	})
	app.Settle()
	if !pausedMid || !mutedMid || heldMid {
		t.Fatalf("during break: paused=%v muted=%v held=%v, want true/true/false", pausedMid, mutedMid, heldMid)
	}

	close(gate)
	app.WaitUntil(time.Second, func() bool {
		var restarted bool
		app.Post(func() {
			restarted = g.seed > seedBefore && !g.loop.Paused && !g.mixer.Suspended()
		})
		app.Settle()
		return restarted
	})

	// Enter game over state and verify denied rewarded break does NOT grant bonus moves.
	sdk.mu.Lock()
	sdk.breakGate = nil
	sdk.rewardGrant = false
	sdk.rewardErr = errors.New("ad dismissed")
	sdk.mu.Unlock()

	app.Post(func() {
		g.gameOverSig.Set(true)
		g.movesSig.Set(0)
		g.host.GameplayStopped()
		g.continueWithReward()
	})
	app.WaitUntil(time.Second, func() bool {
		return slices.Contains(sdk.snapshot(), "rewarded")
	})
	app.Settle()

	var (
		stillOver bool
		moves     int
	)
	app.Post(func() {
		stillOver = g.gameOverSig.GetUntracked()
		moves = g.movesSig.GetUntracked()
	})
	app.Settle()
	if !stillOver || moves != 0 {
		t.Fatalf("after denied rewarded break: gameOver=%v moves=%d, want true/0", stillOver, moves)
	}

	// Granted rewarded break revives with rewardedBonusMoves and resumes gameplay.
	sdk.mu.Lock()
	sdk.rewardGrant = true
	sdk.rewardErr = nil
	sdk.mu.Unlock()

	app.Post(func() {
		g.continueWithReward()
	})
	app.WaitUntil(time.Second, func() bool {
		var revived bool
		app.Post(func() {
			revived = !g.gameOverSig.GetUntracked() && g.movesSig.GetUntracked() == rewardedBonusMoves
		})
		app.Settle()
		return revived
	})
	if got := sdk.snapshot(); got[len(got)-1] != "start" {
		// Wait briefly for queued GameplayStarted after rewarded continue.
		app.WaitUntil(time.Second, func() bool {
			ev := sdk.snapshot()
			return len(ev) > 0 && ev[len(ev)-1] == "start"
		})
	}
}
