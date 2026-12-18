package liveops_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/hostbridge"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type cgFakeSDK struct {
	mu       sync.Mutex
	events   []string
	reward   bool
	err      error
	muted    bool
	muteSubs []func(bool)
	gate     chan struct{}
	closed   bool
}

func (f *cgFakeSDK) record(ev string) {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
}

func (f *cgFakeSDK) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

func (f *cgFakeSDK) LoadingFinished(context.Context) error { f.record("loading"); return nil }
func (f *cgFakeSDK) GameplayStart(context.Context) error   { f.record("start"); return nil }
func (f *cgFakeSDK) GameplayStop(context.Context) error    { f.record("stop"); return nil }
func (f *cgFakeSDK) Happytime(context.Context) error       { f.record("happytime"); return nil }

func (f *cgFakeSDK) CommercialBreak(ctx context.Context) error {
	f.record("break")
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.err
}

func (f *cgFakeSDK) RewardedBreak(ctx context.Context) (bool, error) {
	f.record("rewarded")
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return f.reward, f.err
}

func (f *cgFakeSDK) AudioMuted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.muted
}

func (f *cgFakeSDK) OnAudioMuteChange(fn func(bool)) func() {
	f.mu.Lock()
	idx := len(f.muteSubs)
	f.muteSubs = append(f.muteSubs, fn)
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.muteSubs[idx] = nil
		f.mu.Unlock()
	}
}

func (f *cgFakeSDK) setMuted(muted bool) {
	f.mu.Lock()
	f.muted = muted
	subs := slices.Clone(f.muteSubs)
	f.mu.Unlock()
	for _, fn := range subs {
		if fn != nil {
			fn(muted)
		}
	}
}

func (f *cgFakeSDK) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func TestPortalWithHostBridgeActionsAndCrazyGamesMuteAudio(t *testing.T) {
	sdk := &cgFakeSDK{reward: true, muted: true}

	var (
		rootCX  *core.Scope
		loop    *gameloop.Loop
		mixer   *sound.Mixer
		actions *input.Actions
		bridge  *hostbridge.Bridge
		portal  *liveops.Portal
		initErr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootCX = cx
		loop = &gameloop.Loop{}
		mixer = sound.NewMixer(cx, "liveops.portal.test")
		actions = input.NewActions()
		actions.Bind("jump", input.Key("Space"))
		bridge = hostbridge.Attach(cx, loop, mixer)
		portal, initErr = liveops.NewPortal(cx, liveops.PortalOptions{
			Provider: liveops.PortalCrazyGames,
			SDK:      sdk,
			Bridge:   bridge,
			Actions:  actions,
			Timeout:  time.Second,
		})
		return core.View{}
	})
	if initErr != nil {
		t.Fatalf("NewPortal: %v", initErr)
	}

	// CrazyGames initial muteAudio=true suspends mixer through hostbridge.
	var suspended bool
	app.Post(func() { suspended = mixer.Suspended() })
	app.Settle()
	if !suspended {
		t.Fatal("expected mixer suspended while CrazyGames muteAudio is true")
	}

	// Bridge lifecycle events forward to the portal SDK in FIFO order.
	app.Post(func() {
		bridge.Loaded()
		bridge.GameplayStarted()
		bridge.GameplayStopped()
	})
	app.WaitUntil(time.Second, func() bool {
		return len(sdk.snapshot()) == 3
	})
	if got := sdk.snapshot(); !slices.Equal(got, []string{"loading", "start", "stop"}) {
		t.Fatalf("lifecycle events = %v, want [loading start stop]", got)
	}

	// Hold jump key, start a gated BreakAsync, and verify loop paused, mixer
	// suspended, input reset, and overlapping BreakAsync rejected.
	gate := make(chan struct{})
	sdk.gate = gate

	var (
		breakDone bool
		breakErr  error
		busyDone  bool
		busyErr   error
		pausedMid bool
		heldMid   bool
		mutedMid  bool
		pausedEnd bool
		mutedEnd  bool
	)
	app.Post(func() {
		actions.Press("jump")
		portal.BreakAsync(rootCX, func(err error) {
			breakErr = err
			breakDone = true
		})
		// Overlapping break immediately reports ErrPortalBusy.
		portal.BreakAsync(rootCX, func(err error) {
			busyErr = err
			busyDone = true
		})
		pausedMid = loop.Paused
		mutedMid = mixer.Suspended()
		heldMid = actions.Pressed("jump")
	})
	app.WaitUntil(time.Second, func() bool { return busyDone })
	if !pausedMid || !mutedMid || heldMid {
		t.Fatalf("during break: paused=%v muted=%v held=%v, want true/true/false", pausedMid, mutedMid, heldMid)
	}
	if !errors.Is(busyErr, liveops.ErrPortalBusy) {
		t.Fatalf("overlapping BreakAsync err = %v, want ErrPortalBusy", busyErr)
	}

	close(gate)
	app.WaitUntil(time.Second, func() bool { return breakDone })
	if breakErr != nil {
		t.Fatalf("BreakAsync err = %v", breakErr)
	}

	// Loop resumes, while mixer stays suspended because CrazyGames muteAudio is still true!
	app.Post(func() {
		pausedEnd = loop.Paused
		mutedEnd = mixer.Suspended()
	})
	app.Settle()
	if pausedEnd {
		t.Fatal("loop stayed paused after BreakAsync")
	}
	if !mutedEnd {
		t.Fatal("mixer unmuted despite CrazyGames muteAudio still being true")
	}

	// Clearing CrazyGames muteAudio releases the portal mute hold.
	sdk.setMuted(false)
	app.WaitUntil(time.Second, func() bool {
		var s bool
		app.Post(func() { s = mixer.Suspended() })
		app.Settle()
		return !s
	})

	// Game-side pause is preserved across a portal ad break.
	sdk.gate = nil
	breakDone = false
	app.Post(func() {
		loop.SetPaused(true)
		portal.BreakAsync(rootCX, func(err error) {
			breakErr = err
			breakDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return breakDone })
	app.Post(func() {
		pausedEnd = loop.Paused
		loop.SetPaused(false)
	})
	app.Settle()
	if !pausedEnd {
		t.Fatal("BreakAsync unpaused a game that had paused itself")
	}

	// RewardedAsync grants on success, does not grant on error.
	sdk.reward = true
	sdk.err = nil
	var (
		rewDone    bool
		rewGranted bool
		rewErr     error
	)
	app.Post(func() {
		portal.RewardedAsync(rootCX, func(granted bool, err error) {
			rewGranted = granted
			rewErr = err
			rewDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return rewDone })
	if rewErr != nil || !rewGranted {
		t.Fatalf("RewardedAsync success = %v, %v; want true, nil", rewGranted, rewErr)
	}

	sdk.reward = true
	sdk.err = errors.New("adError")
	rewDone = false
	app.Post(func() {
		portal.RewardedAsync(rootCX, func(granted bool, err error) {
			rewGranted = granted
			rewErr = err
			rewDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return rewDone })
	if rewGranted || rewErr == nil {
		t.Fatalf("RewardedAsync error = %v, %v; want false, non-nil", rewGranted, rewErr)
	}
}

func TestAdsOverPortalWithHostBridgeAndActions(t *testing.T) {
	sdk := &cgFakeSDK{reward: true}
	provider := &funnelProvider{}
	an := liveops.NewMemoryAnalytics(provider)
	if err := an.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}

	var (
		loop    *gameloop.Loop
		mixer   *sound.Mixer
		actions *input.Actions
		ads     *liveops.Ads
		portal  *liveops.Portal
		initErr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop = &gameloop.Loop{}
		mixer = sound.NewMixer(cx, "liveops.ads.test")
		actions = input.NewActions()
		actions.Bind("jump", input.Key("Space"))
		bridge := hostbridge.Attach(cx, loop, mixer)
		portal, initErr = liveops.NewPortal(cx, liveops.PortalOptions{Provider: liveops.PortalPoki, SDK: sdk, Timeout: time.Second})
		if initErr == nil {
			ads = liveops.NewAds(liveops.AdsOptions{Host: portal.AdHost(cx), Bridge: bridge, Actions: actions, Analytics: an, NewShowID: func() string { return "show-1" }})
		}
		return core.View{}
	})
	if initErr != nil {
		t.Fatalf("NewPortal: %v", initErr)
	}

	gate := make(chan struct{})
	sdk.gate = gate
	var (
		show      liveops.AdShow
		showDone  bool
		busyErr   error
		pausedMid bool
		mutedMid  bool
		heldMid   bool
	)
	app.Post(func() {
		actions.Press("jump")
		if err := ads.ShowRewarded("revive", func(s liveops.AdShow) { show, showDone = s, true }); err != nil {
			t.Errorf("ShowRewarded: %v", err)
		}
		busyErr = portal.Break(context.Background())
		pausedMid = loop.Paused
		mutedMid = mixer.Suspended()
		heldMid = actions.Pressed("jump")
	})
	app.Settle()
	if !pausedMid || !mutedMid || heldMid {
		t.Fatalf("during the ad: paused=%v muted=%v held=%v, want true/true/false", pausedMid, mutedMid, heldMid)
	}
	if !errors.Is(busyErr, liveops.ErrPortalBusy) {
		t.Fatalf("portal break during the ad = %v, want ErrPortalBusy", busyErr)
	}

	close(gate)
	app.WaitUntil(time.Second, func() bool { return showDone })
	var pausedEnd, mutedEnd bool
	app.Post(func() {
		pausedEnd = loop.Paused
		mutedEnd = mixer.Suspended()
	})
	app.Settle()
	want := liveops.AdShow{ID: "show-1", Kind: liveops.Rewarded, Placement: "revive", Result: liveops.AdRewarded}
	if show != want || pausedEnd || mutedEnd {
		t.Fatalf("after the ad: show=%+v paused=%v muted=%v; want %+v, unpaused, unmuted", show, pausedEnd, mutedEnd, want)
	}
	events := provider.snapshot()
	if len(events) != 1 || events[0].Name != liveops.AdShowEvent || events[0].Properties["id"] != "show-1" || events[0].Properties["result"] != "rewarded" {
		t.Fatalf("analytics events = %+v", events)
	}
}
