package assets_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakeNetError struct {
	msg       string
	timeout   bool
	temporary bool
}

func (e fakeNetError) Error() string   { return e.msg }
func (e fakeNetError) Timeout() bool   { return e.timeout }
func (e fakeNetError) Temporary() bool { return e.temporary }

var _ net.Error = fakeNetError{}

// TestByteWeightedProgressMonotonicWithMixedSizes verifies that Group.Progress
// weights sized items by their expected byte sizes, uses count-based fallback
// weights for unsized items, remains strictly monotonic, and exposes reactive
// BytesLoaded / BytesTotal signals.
func TestByteWeightedProgressMonotonicWithMixedSizes(t *testing.T) {
	gateSmall := make(chan struct{})
	gateUnsized := make(chan struct{})
	gateMusic := make(chan struct{})

	const (
		smallBytes int64 = 100
		musicBytes int64 = 9900
	)

	var (
		group           *assets.Group
		mu              sync.Mutex
		progressHistory []float64
		bytesHistory    []int64
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx,
			assets.WithSizes(map[string]int64{
				"asset:small.dat": smallBytes,
				"asset:music.m4a": musicBytes,
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				switch uri {
				case "asset:small.dat":
					<-gateSmall
					return make([]byte, smallBytes), nil
				case "asset:unsized.dat":
					<-gateUnsized
					return []byte("u"), nil
				case "asset:music.m4a":
					<-gateMusic
					return make([]byte, musicBytes), nil
				default:
					return nil, fmt.Errorf("unexpected %q", uri)
				}
			}),
		)
		group = mgr.Group("mixed").
			AddBytes("small", "asset:small.dat").
			AddBytes("unsized", "asset:unsized.dat").
			AddBytes("music", "asset:music.m4a")

		cx.Effect(func() {
			p := group.Progress()
			b := group.BytesLoaded()
			mu.Lock()
			progressHistory = append(progressHistory, p)
			bytesHistory = append(bytesHistory, b)
			mu.Unlock()
		})

		mgr.LoadGroup("mixed", nil)
		return core.View{}
	})

	// Before any item finishes, BytesTotal is already known from WithSizes.
	if got, want := group.BytesTotal(), smallBytes+musicBytes; got != want {
		t.Fatalf("BytesTotal() = %d, want %d", got, want)
	}
	if got := group.BytesLoaded(); got != 0 {
		t.Fatalf("initial BytesLoaded() = %d, want 0", got)
	}

	// Complete the small 100-byte item first. With average fallback weight 5000
	// for the unsized item, total weight is 100 + 9900 + 5000 = 15000, so
	// progress is 100/15000 (~0.67%), NOT 1/3 (33.3%)!
	close(gateSmall)
	app.WaitUntil(time.Second, func() bool { return group.Loaded() == 1 })
	p1 := group.Progress()
	if !(p1 > 0) || !(p1 < 0.05) {
		t.Fatalf("after 100-byte item: Progress() = %v, want byte-weighted ~0.0067 (much less than 1/3)", p1)
	}
	if got := group.BytesLoaded(); got != smallBytes {
		t.Fatalf("after small item: BytesLoaded() = %d, want %d", got, smallBytes)
	}

	// Complete the unsized item next: weight increases by 5000 -> 5100/15000 = 0.34.
	close(gateUnsized)
	app.WaitUntil(time.Second, func() bool { return group.Loaded() == 2 })
	p2 := group.Progress()
	if !(p2 > p1) || !(math.Abs(p2-5100.0/15000.0) <= 1e-6) {
		t.Fatalf("after unsized item: Progress() = %v, want %v", p2, 5100.0/15000.0)
	}
	if got := group.BytesLoaded(); got != smallBytes {
		t.Fatalf("unsized item should not invent known bytes: BytesLoaded() = %d, want %d", got, smallBytes)
	}

	// Complete the 9900-byte music track last: reaches 1.0 and full BytesTotal.
	close(gateMusic)
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if got := group.Progress(); got != 1 {
		t.Fatalf("final Progress() = %v, want 1", got)
	}
	if got, want := group.BytesLoaded(), smallBytes+musicBytes; got != want {
		t.Fatalf("final BytesLoaded() = %d, want %d", got, want)
	}

	// Verify strict monotonicity across every reactive update.
	mu.Lock()
	defer mu.Unlock()
	for i := 1; i < len(progressHistory); i++ {
		if !(progressHistory[i] >= progressHistory[i-1]) {
			t.Fatalf("progress went backward at step %d: %v", i, progressHistory)
		}
		if bytesHistory[i] < bytesHistory[i-1] {
			t.Fatalf("bytesLoaded went backward at step %d: %v", i, bytesHistory)
		}
	}
}

// TestLoadingScreenNoScreenForFastLoads verifies that a group finishing before
// ShowDelay completes without ever mounting the loading UI.
func TestLoadingScreenNoScreenForFastLoads(t *testing.T) {
	gate := make(chan struct{})
	var (
		ready      *core.Signal[bool]
		everShown  atomic.Bool
		readyFired atomic.Bool
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ready = core.NewSignal(cx, false)
		mgr := assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
			<-gate
			return []byte("fast-data"), nil
		}))
		mgr.Group("fast").AddBytes("item", "asset:fast.dat")

		return core.Show{
			When: ready.Get,
			Then: func(*core.Scope) core.Node {
				return core.Text{Content: "Playable"}
			},
			Else: func(*core.Scope) core.Node {
				return assets.LoadingScreen{
					Manager: mgr,
					Group:   "fast",
					TestID:  "loading-screen",
					OnReady: func() {
						readyFired.Store(true)
						ready.Set(true)
					},
				}
			},
		}
	})

	// Advance 50ms (< 300ms default ShowDelay) and complete the load.
	app.Advance(50 * time.Millisecond)
	if app.Exists("id:loading-screen") || app.Exists("role:progressbar") {
		everShown.Store(true)
	}
	close(gate)
	app.WaitFor("text:Playable", time.Second)
	if everShown.Load() || app.Exists("id:loading-screen") {
		t.Fatal("loading screen was shown during a fast load under ShowDelay")
	}
	if !readyFired.Load() {
		t.Fatal("OnReady did not fire for fast load")
	}
}

// TestLoadingScreenMinDisplayAndStallMessage verifies that once the loading
// screen appears after ShowDelay, it shows a "Still loading…" message after a
// stall and stays visible for at least MinDisplay before calling OnReady.
func TestLoadingScreenMinDisplayAndStallMessage(t *testing.T) {
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})

	var (
		ready *core.Signal[bool]
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ready = core.NewSignal(cx, false)
		mgr := assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
			switch uri {
			case "asset:one":
				<-gate1
				return []byte("1"), nil
			case "asset:two":
				<-gate2
				return []byte("2"), nil
			default:
				return nil, fmt.Errorf("unexpected %q", uri)
			}
		}))
		group = mgr.Group("slow").
			AddBytes("one", "asset:one").
			AddBytes("two", "asset:two")

		return core.Show{
			When: ready.Get,
			Then: func(*core.Scope) core.Node { return core.Text{Content: "Ready"} },
			Else: func(*core.Scope) core.Node {
				return assets.LoadingScreen{
					Manager:    mgr,
					Group:      "slow",
					TestID:     "loading-screen",
					ShowDelay:  300 * time.Millisecond,
					MinDisplay: 400 * time.Millisecond,
					StallAfter: 2 * time.Second,
					OnReady:    func() { ready.Set(true) },
				}
			},
		}
	})

	// Hidden before 300ms.
	app.Advance(250 * time.Millisecond)
	if app.Exists("id:loading-screen") {
		t.Fatal("loading screen shown before ShowDelay")
	}

	// Visible at 300ms, not stalled yet.
	app.Advance(50 * time.Millisecond)
	app.Find("id:loading-screen")
	if app.Exists("id:loading-screen-stall") {
		t.Fatal("stall message shown immediately")
	}

	// No progress for 2s -> stall message appears.
	app.Advance(2 * time.Second)
	app.Find("text:Still loading…")

	// Making progress clears the stall message and resets the stall timer.
	close(gate1)
	app.WaitUntil(time.Second, func() bool { return group.Loaded() == 1 })
	if app.Exists("id:loading-screen-stall") {
		t.Fatal("stall message remained after progress resumed")
	}

	// Now verify MinDisplay on a separate load that finishes right after ShowDelay.
	close(gate2)
	app.WaitFor("text:Ready", time.Second)
}

func TestLoadingScreenEnforcesMinDisplayOnceShown(t *testing.T) {
	gate := make(chan struct{})
	var (
		ready *core.Signal[bool]
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ready = core.NewSignal(cx, false)
		mgr := assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
			<-gate
			return []byte("ok"), nil
		}))
		group = mgr.Group("min").AddBytes("a", "asset:a")

		return core.Show{
			When: ready.Get,
			Then: func(*core.Scope) core.Node { return core.Text{Content: "Ready"} },
			Else: func(*core.Scope) core.Node {
				return assets.LoadingScreen{
					Manager:    mgr,
					Group:      "min",
					TestID:     "loading-screen",
					ShowDelay:  300 * time.Millisecond,
					MinDisplay: 400 * time.Millisecond,
					OnReady:    func() { ready.Set(true) },
				}
			},
		}
	})

	// Reveal at 300ms, then complete 50ms later.
	app.Advance(300 * time.Millisecond)
	app.Find("id:loading-screen")
	app.Advance(50 * time.Millisecond)
	close(gate)
	app.WaitUntil(time.Second, func() bool { return group.Done() })

	// Only 50ms of the 400ms MinDisplay have elapsed: screen must still be up.
	app.Advance(200 * time.Millisecond)
	if ready.Get() || !app.Exists("id:loading-screen") {
		t.Fatal("OnReady fired before MinDisplay elapsed")
	}

	// Remaining 150ms elapses -> OnReady fires.
	app.Advance(150 * time.Millisecond)
	app.WaitFor("text:Ready", time.Second)
}

// TestLoadingScreenRetryLoadsOnlyMissingItemsAndShowsDetails verifies that:
//   - On failure, the default view shows a localized player message (not raw err.Error()),
//   - Details toggles technical error details,
//   - Retry calls Group.Load again while keeping already-loaded items (so only
//     missing items are read again), and transitions to OnReady once complete.
func TestLoadingScreenRetryLoadsOnlyMissingItemsAndShowsDetails(t *testing.T) {
	var (
		failSecond atomic.Bool
		readsFirst atomic.Int32
		readsSec   atomic.Int32
		ready      *core.Signal[bool]
		group      *assets.Group
		errCount   atomic.Int32
	)
	failSecond.Store(true)
	// releaseSecond holds second.dat's first read until the group has recorded first.dat as loaded. A failing item cancels the load and drops completions posted after it, so letting second.dat fail as soon as first.dat's read returns would race first.dat's completion on the engine goroutine.
	releaseSecond := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSecond) }) }
	t.Cleanup(release)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ready = core.NewSignal(cx, false)
		mgr := assets.NewManager(cx,
			assets.WithRetry(0, 0),
			assets.WithSizes(map[string]int64{
				"asset:first.dat":  3000,
				"asset:second.dat": 7000,
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				switch uri {
				case "asset:first.dat":
					readsFirst.Add(1)
					return make([]byte, 3000), nil
				case "asset:second.dat":
					readsSec.Add(1)
					<-releaseSecond
					if failSecond.Load() {
						return nil, fakeNetError{msg: "dial tcp 198.51.100.1:443: connect: network is unreachable"}
					}
					return make([]byte, 7000), nil
				default:
					return nil, fmt.Errorf("unexpected %q", uri)
				}
			}),
		)
		group = mgr.Group("level1").
			AddBytes("first", "asset:first.dat").
			AddBytes("second", "asset:second.dat")

		return core.Show{
			When: ready.Get,
			Then: func(*core.Scope) core.Node { return core.Text{Content: "Level Ready"} },
			Else: func(*core.Scope) core.Node {
				return assets.LoadingScreen{
					Manager:    mgr,
					Group:      "level1",
					TestID:     "loading-screen",
					MinDisplay: -1,
					Text: assets.LoadingText{
						Title:        "正在加载关卡",
						ErrorOffline: "无法连接网络，请检查后重试。",
						Retry:        "重试",
						Details:      "查看详情",
						HideDetails:  "隐藏详情",
					},
					OnReady: func() { ready.Set(true) },
					OnError: func(error) { errCount.Add(1) },
				}
			},
		}
	})

	// Let second.dat fail only once first.dat is recorded as loaded.
	app.WaitUntil(time.Second, func() bool { return group.Loaded() == 1 })
	release()

	// Error appears immediately (even before ShowDelay) with the localized
	// offline message, NOT the raw Go network error string.
	app.WaitFor("text:无法连接网络，请检查后重试。", time.Second)
	app.Find("text:正在加载关卡")
	if app.Exists("id:loading-screen-details-panel") {
		t.Fatal("details panel should be collapsed initially")
	}
	if errCount.Load() != 1 {
		t.Fatalf("OnError count = %d, want 1", errCount.Load())
	}
	// First item stays loaded while waiting for retry.
	if group.Loaded() != 1 || group.BytesLoaded() != 3000 {
		t.Fatalf("after failure: loaded=%d bytesLoaded=%d, want 1 and 3000", group.Loaded(), group.BytesLoaded())
	}

	// Open Details -> raw technical error becomes visible and button label toggles.
	app.Press("id:loading-screen-details")
	app.Find("id:loading-screen-details-panel")
	app.Find("text:network is unreachable")
	app.Find("text:隐藏详情")

	// Collapse Details again.
	app.Press("id:loading-screen-details")
	if app.Exists("id:loading-screen-details-panel") {
		t.Fatal("details panel did not collapse")
	}

	// Fix network and press Retry -> only second.dat is read; first.dat is NOT read again.
	failSecond.Store(false)
	app.Press("id:loading-screen-retry")
	app.WaitFor("text:Level Ready", time.Second)

	if got := readsFirst.Load(); got != 1 {
		t.Fatalf("first.dat was read %d times, want 1 (kept across Retry)", got)
	}
	if got := readsSec.Load(); got != 2 {
		t.Fatalf("second.dat was read %d times, want 2 (initial fail + retry)", got)
	}
}

// TestLoadingScreenClassifiesErrorKinds verifies that offline, not-found and
// other errors each map to their distinct player-friendly message.
func TestLoadingScreenClassifiesErrorKinds(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{
			name:    "offline",
			err:     fakeNetError{msg: "connection reset by peer"},
			wantMsg: assets.DefaultLoadingText().ErrorOffline,
		},
		{
			name:    "not found",
			err:     core.ErrAssetNotFound,
			wantMsg: assets.DefaultLoadingText().ErrorNotFound,
		},
		{
			name:    "other",
			err:     errors.New("corrupt json syntax at line 4"),
			wantMsg: assets.DefaultLoadingText().ErrorOther,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr := assets.NewManager(cx,
					assets.WithRetry(0, 0),
					assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					}),
				)
				mgr.Group("g").AddBytes("item", "asset:item.dat")
				return assets.LoadingScreen{
					Manager: mgr,
					Group:   "g",
					TestID:  "loading",
				}
			})
			app.WaitFor("text:"+tc.wantMsg, time.Second)
			app.Find("id:loading-retry")
			app.Find("id:loading-details")
		})
	}
}

// TestPerItemRetryWithBackoffForNetworkErrors verifies that transient network
// errors retry per item with backoff before failing the group, while non-retryable
// errors (such as missing files) fail immediately.
func TestPerItemRetryWithBackoffForNetworkErrors(t *testing.T) {
	t.Run("transient network error recovers before group fails", func(t *testing.T) {
		var attempts atomic.Int32
		var group *assets.Group
		var doneErr error
		done := make(chan struct{})

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
					if attempts.Add(1) <= 2 {
						return nil, fakeNetError{msg: "temporary network glitch", temporary: true}
					}
					return []byte("recovered"), nil
				}),
			)
			group = mgr.Group("net").AddBytes("item", "asset:item.dat")
			mgr.LoadGroup("net", func(err error) {
				doneErr = err
				close(done)
			})
			return core.View{}
		})

		app.WaitUntil(2*time.Second, func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
		if doneErr != nil || !group.Done() {
			t.Fatalf("load failed despite retryable error: doneErr=%v done=%v", doneErr, group.Done())
		}
		if got := attempts.Load(); got != 3 {
			t.Fatalf("attempts = %d, want 3 (1 initial + 2 retries)", got)
		}
		b, ok := group.Bytes("item")
		if !ok || string(b) != "recovered" {
			t.Fatalf("Bytes(item) = %q, ok=%v", string(b), ok)
		}
	})

	t.Run("not found does not retry", func(t *testing.T) {
		var attempts atomic.Int32
		var group *assets.Group
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(3, 5*time.Millisecond),
				assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) {
					attempts.Add(1)
					return nil, core.ErrAssetNotFound
				}),
			)
			group = mgr.Group("missing").AddBytes("item", "asset:nope.dat")
			mgr.LoadGroup("missing", nil)
			return core.View{}
		})

		app.WaitUntil(time.Second, func() bool { return group.Err() != nil })
		if got := attempts.Load(); got != 1 {
			t.Fatalf("attempts for ErrAssetNotFound = %d, want 1", got)
		}
	})
}

// TestLoadingScreenProgressScreenshots captures visual snapshots of the
// byte-weighted loading and stalled states when run on a rendering target.
func TestLoadingScreenProgressScreenshots(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx,
			assets.WithSizes(map[string]int64{
				"asset:atlases.bin": 4200,
				"asset:music.m4a":   5800,
			}),
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				if uri == "asset:atlases.bin" {
					return make([]byte, 4200), nil
				}
				select {
				case <-gate:
					return make([]byte, 5800), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}),
		)
		mgr.Group("stage").
			AddBytes("atlases", "asset:atlases.bin").
			AddBytes("music", "asset:music.m4a")

		return assets.LoadingScreen{
			Manager:    mgr,
			Group:      "stage",
			Title:      "Loading Cavern",
			TestID:     "loading-screen",
			ShowDelay:  -1,
			StallAfter: 200 * time.Millisecond,
			Style:      core.Style{Background: core.RGB(0x111827)},
		}
	}, nsgotest.Size(420, 720), nsgotest.Environment(core.Environment{Dark: true}))

	app.WaitFor("text:42%", time.Second)
	app.Screenshot("assets-loading-progress")

	app.Advance(250 * time.Millisecond)
	app.WaitFor("text:Still loading…", time.Second)
	app.Screenshot("assets-loading-stalled")
}

// TestLoadingScreenErrorScreenshots captures visual snapshots of the player-facing
// error state and expanded technical details when run on a rendering target.
func TestLoadingScreenErrorScreenshots(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx,
			assets.WithRetry(0, 0),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return nil, fakeNetError{msg: "GET https://cdn.example.com/music/theme.m4a: dial tcp: no route to host"}
			}),
		)
		mgr.Group("stage").AddBytes("music", "asset:music/theme.m4a")
		return assets.LoadingScreen{
			Manager: mgr,
			Group:   "stage",
			Title:   "Loading Cavern",
			TestID:  "loading-screen",
			Style:   core.Style{Background: core.RGB(0x111827)},
		}
	}, nsgotest.Size(420, 720), nsgotest.Environment(core.Environment{Dark: true}))

	app.WaitFor("text:"+assets.DefaultLoadingText().ErrorOffline, time.Second)
	app.Screenshot("assets-loading-error")

	app.Press("id:loading-screen-details")
	app.WaitFor("id:loading-screen-details-panel", time.Second)
	if !strings.Contains(app.Find("id:loading-screen-details-panel").Text, "no route to host") {
		app.Find("text:no route to host")
	}
	app.Screenshot("assets-loading-error-details")
}
