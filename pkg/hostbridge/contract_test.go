package hostbridge_test

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/hostbridge"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// eventLog records the host events a test listener hears and the paused states loop.OnPause enters.
type eventLog struct {
	mu     sync.Mutex
	events []string
	pauses []bool
}

func (l *eventLog) heard(event string) {
	l.mu.Lock()
	l.events = append(l.events, event)
	l.mu.Unlock()
}

func (l *eventLog) paused(paused bool) {
	l.mu.Lock()
	l.pauses = append(l.pauses, paused)
	l.mu.Unlock()
}

func (l *eventLog) snapshot() (events []string, pauses []bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events), slices.Clone(l.pauses)
}

// postLog collects the posts the game sends a fake host.
type postLog struct {
	mu       sync.Mutex
	names    []string
	payloads []map[string]float64
}

func (l *postLog) handle(call *core.HostCall) {
	if !call.IsPost() {
		call.Resolve(nil)
		return
	}
	payload := map[string]float64{}
	if data, ok := call.Data.(map[string]any); ok {
		for name, value := range data {
			if number, ok := value.(float64); ok {
				payload[name] = number
			}
		}
	}
	l.mu.Lock()
	l.names = append(l.names, call.Name)
	l.payloads = append(l.payloads, payload)
	l.mu.Unlock()
}

func (l *postLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.names)
}

func (l *postLog) snapshot() (names []string, payloads []map[string]float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.names), slices.Clone(l.payloads)
}

// listen records the host events the embedding page sends.
func listen(cx *core.Scope, log *eventLog, names ...string) {
	for _, name := range names {
		event := name
		cx.OnHostEvent(event, func(any) { log.heard(event) })
	}
}

func TestHostPauseResumeRestoresGamePause(t *testing.T) {
	host := core.NewHost()
	log := &eventLog{}
	var loop *gameloop.Loop
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop = &gameloop.Loop{OnPause: log.paused}
		hostbridge.Attach(cx, loop, nil)
		listen(cx, log, hostbridge.EventPause, hostbridge.EventResume)
		return core.View{}
	}, nsgotest.Host(host))

	// A host pause pauses the loop and a host resume unpauses it again.
	host.Send(hostbridge.EventPause, nil)
	host.Send(hostbridge.EventResume, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 2
	})
	events, pauses := log.snapshot()
	if !slices.Equal(events, []string{hostbridge.EventPause, hostbridge.EventResume}) {
		t.Fatalf("events = %v, want pause then resume", events)
	}
	if !slices.Equal(pauses, []bool{true, false}) {
		t.Fatalf("pause states = %v, want true then false", pauses)
	}
	var paused bool
	app.Post(func() { paused = loop.Paused })
	app.Settle()
	if paused {
		t.Fatal("the loop stayed paused after a host resume")
	}

	// A game that had paused itself stays paused across a host pause and resume.
	app.Post(func() { loop.SetPaused(true) })
	app.Settle()
	if _, pauses := log.snapshot(); len(pauses) != 3 || !pauses[2] {
		t.Fatalf("pause states = %v, want the game's own pause appended", pauses)
	}
	host.Send(hostbridge.EventPause, nil)
	host.Send(hostbridge.EventResume, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 4
	})
	app.Post(func() { paused = loop.Paused })
	app.Settle()
	if !paused {
		t.Fatal("a host resume unpaused a game that had paused itself")
	}
}

func TestHostMuteHoldsOneSuspend(t *testing.T) {
	host := core.NewHost()
	log := &eventLog{}
	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "hostbridge.test")
		hostbridge.Attach(cx, nil, mixer)
		listen(cx, log, hostbridge.EventMute, hostbridge.EventUnmute)
		return core.View{}
	}, nsgotest.Host(host))

	// Two mute events hold one suspension, so one unmute releases it.
	host.Send(hostbridge.EventMute, nil)
	host.Send(hostbridge.EventMute, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 2
	})
	var suspended bool
	app.Post(func() { suspended = mixer.Suspended() })
	app.Settle()
	if !suspended {
		t.Fatal("the mixer did not suspend after a host mute")
	}
	host.Send(hostbridge.EventUnmute, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 3
	})
	app.Post(func() { suspended = mixer.Suspended() })
	app.Settle()
	if suspended {
		t.Fatal("one unmute released more than one host mute")
	}

	// Another unmute has nothing left to release.
	host.Send(hostbridge.EventUnmute, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 4
	})
	app.Post(func() { suspended = mixer.Suspended() })
	app.Settle()
	if suspended {
		t.Fatal("the mixer suspended without a mute")
	}
}

func TestPostsArriveInOrder(t *testing.T) {
	host := core.NewHost()
	posts := &postLog{}
	host.HandleDefault(posts.handle)
	var (
		bridge *hostbridge.Bridge
		group  *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		manager := assets.NewManager(cx, assets.WithReadAsset(func(context.Context, string) ([]byte, error) {
			return []byte("level"), nil
		}))
		group = manager.Group("first").AddBytes("level", "asset:first.level")
		bridge = hostbridge.Attach(cx, &gameloop.Loop{}, sound.NewMixer(cx, "hostbridge.test"))
		bridge.WatchGroup(group)
		return core.View{}
	}, nsgotest.Host(host))

	// The watcher posts the group's first counts, then its last counts and loaded.
	app.WaitUntil(time.Second, func() bool { return posts.count() >= 1 })
	app.Post(func() { group.Load(nil) })
	app.WaitUntil(time.Second, func() bool {
		names, _ := posts.snapshot()
		return len(names) > 0 && names[len(names)-1] == hostbridge.EventLoaded
	})

	// Gameplay events posted after loading keep their order behind it.
	app.Post(func() {
		bridge.GameplayStarted()
		bridge.GameplayStopped()
	})
	app.Settle()
	names, payloads := posts.snapshot()
	want := []string{
		hostbridge.EventLoadingProgress,
		hostbridge.EventLoadingProgress,
		hostbridge.EventLoaded,
		hostbridge.EventGameplayStart,
		hostbridge.EventGameplayStop,
	}
	if !slices.Equal(names, want) {
		t.Fatalf("posts = %v, want %v", names, want)
	}
	if payloads[0]["loaded"] != 0 || payloads[0]["total"] != 1 {
		t.Fatalf("first loadingProgress = %v, want loaded 0 of 1", payloads[0])
	}
	if payloads[1]["loaded"] != 1 || payloads[1]["total"] != 1 {
		t.Fatalf("last loadingProgress = %v, want loaded 1 of 1", payloads[1])
	}
}

// A nil group, whether a nil *assets.Group or a nil interface, is ignored rather than followed.
func TestWatchGroupIgnoresANilGroup(t *testing.T) {
	host := core.NewHost()
	posts := &postLog{}
	host.HandleDefault(posts.handle)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		bridge := hostbridge.Attach(cx, &gameloop.Loop{}, nil)
		var group *assets.Group
		bridge.WatchGroup(group)
		bridge.WatchGroup(nil)
		return core.View{}
	}, nsgotest.Host(host))
	app.Settle()
	if names, _ := posts.snapshot(); len(names) != 0 {
		t.Fatalf("posts = %v for a nil group, want none", names)
	}
}

func TestBridgeWithoutHostIsInert(t *testing.T) {
	log := &eventLog{}
	var (
		loop   *gameloop.Loop
		group  *assets.Group
		bridge *hostbridge.Bridge
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop = &gameloop.Loop{OnPause: log.paused}
		bridge = hostbridge.Attach(cx, loop, nil)
		manager := assets.NewManager(cx, assets.WithReadAsset(func(context.Context, string) ([]byte, error) {
			return []byte("level"), nil
		}))
		group = manager.Group("first").AddBytes("level", "asset:first.level")
		bridge.WatchGroup(group)
		return core.View{}
	})
	// Without a host the bridge still runs, but nothing it sends or listens for has an effect.
	loaded := false
	var loadErr error
	app.Post(func() {
		group.Load(func(err error) {
			loadErr = err
			loaded = true
		})
	})
	app.WaitUntil(2*time.Second, func() bool { return loaded })
	if loadErr != nil {
		t.Fatalf("the asset group failed to load: %v", loadErr)
	}
	app.Post(func() {
		bridge.GameplayStarted()
		bridge.GameplayStopped()
	})
	app.Settle()
	if events, _ := log.snapshot(); len(events) != 0 {
		t.Fatalf("events = %v without a host", events)
	}
	var paused bool
	app.Post(func() { paused = loop.Paused })
	app.Settle()
	if paused {
		t.Fatal("the loop paused without a host event")
	}
}

func TestBridgeComposableHoldsAndEventObserver(t *testing.T) {
	host := core.NewHost()
	var (
		loop   *gameloop.Loop
		mixer  *sound.Mixer
		bridge *hostbridge.Bridge
		heard  []string
		mu     sync.Mutex
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop = &gameloop.Loop{}
		mixer = sound.NewMixer(cx, "hostbridge.holds")
		bridge = hostbridge.Attach(cx, loop, mixer)
		return core.View{}
	}, nsgotest.Host(host))

	var (
		unsub  func()
		p1, p2 func()
		m1, m2 func()
	)
	app.Post(func() {
		unsub = bridge.OnEvent(func(ev string) {
			mu.Lock()
			heard = append(heard, ev)
			mu.Unlock()
		})
		// Overlapping pause holds keep the loop paused until all holds release.
		p1 = bridge.HoldPause()
		p2 = bridge.HoldPause()
		m1 = bridge.SuspendAudio()
		m2 = bridge.SuspendAudio()
	})
	app.Settle()

	var paused, suspended bool
	app.Post(func() {
		paused = loop.Paused
		suspended = mixer.Suspended()
	})
	app.Settle()
	if !paused || !suspended {
		t.Fatalf("after holds: paused=%v suspended=%v, want true/true", paused, suspended)
	}

	// Releasing only one hold (and calling it twice) leaves the other active.
	app.Post(func() {
		p1()
		p1()
		m1()
		m1()
		paused = loop.Paused
		suspended = mixer.Suspended()
	})
	app.Settle()
	if !paused || !suspended {
		t.Fatalf("after releasing first hold: paused=%v suspended=%v, want true/true", paused, suspended)
	}

	// Releasing the second hold restores both.
	app.Post(func() {
		p2()
		m2()
		paused = loop.Paused
		suspended = mixer.Suspended()
	})
	app.Settle()
	if paused || suspended {
		t.Fatalf("after releasing all holds: paused=%v suspended=%v, want false/false", paused, suspended)
	}

	// Event observer receives Loaded/GameplayStarted/GameplayStopped in order until unsubscribed.
	app.Post(func() {
		bridge.Loaded()
		bridge.GameplayStarted()
		bridge.GameplayStopped()
		unsub()
		bridge.GameplayStarted()
	})
	app.Settle()
	mu.Lock()
	got := slices.Clone(heard)
	mu.Unlock()
	want := []string{hostbridge.EventLoaded, hostbridge.EventGameplayStart, hostbridge.EventGameplayStop}
	if !slices.Equal(got, want) {
		t.Fatalf("observed events = %v, want %v", got, want)
	}
}

func TestBridgeHostInterleavingAndSelfUnsubscribe(t *testing.T) {
	host := core.NewHost()
	log := &eventLog{}
	var (
		loop   *gameloop.Loop
		mixer  *sound.Mixer
		bridge *hostbridge.Bridge
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop = &gameloop.Loop{}
		mixer = sound.NewMixer(cx, "hostbridge.interleave")
		bridge = hostbridge.Attach(cx, loop, mixer)
		listen(cx, log, hostbridge.EventPause, hostbridge.EventResume, hostbridge.EventMute, hostbridge.EventUnmute)
		return core.View{}
	}, nsgotest.Host(host))

	// Host pause + portal HoldPause: host resume must not unpause until portal releases.
	host.Send(hostbridge.EventPause, nil)
	host.Send(hostbridge.EventMute, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 2
	})
	var portalPause, portalMute func()
	app.Post(func() {
		portalPause = bridge.HoldPause()
		portalMute = bridge.SuspendAudio()
	})
	app.Settle()

	host.Send(hostbridge.EventResume, nil)
	host.Send(hostbridge.EventUnmute, nil)
	app.WaitUntil(time.Second, func() bool {
		events, _ := log.snapshot()
		return len(events) == 4
	})
	var paused, suspended bool
	app.Post(func() {
		paused = loop.Paused
		suspended = mixer.Suspended()
	})
	app.Settle()
	if !paused || !suspended {
		t.Fatalf("after host resume while portal hold active: paused=%v suspended=%v, want true/true", paused, suspended)
	}

	// Releasing portal holds (twice, idempotently) now restores both.
	app.Post(func() {
		portalPause()
		portalPause()
		portalMute()
		portalMute()
		paused = loop.Paused
		suspended = mixer.Suspended()
	})
	app.Settle()
	if paused || suspended {
		t.Fatalf("after portal release: paused=%v suspended=%v, want false/false", paused, suspended)
	}

	// Re-entrant self-unsubscribe during OnEvent dispatch must not deadlock or panic.
	var (
		selfCalls  int
		otherCalls int
		selfUnsub  func()
	)
	app.Post(func() {
		selfUnsub = bridge.OnEvent(func(ev string) {
			selfCalls++
			if selfUnsub != nil {
				selfUnsub()
				selfUnsub() // idempotent second unsubscribe
			}
		})
		bridge.OnEvent(func(ev string) {
			otherCalls++
		})
		bridge.Loaded()
		bridge.GameplayStarted()
	})
	app.Settle()
	if selfCalls != 1 || otherCalls != 2 {
		t.Fatalf("re-entrant OnEvent calls: self=%d other=%d, want 1/2", selfCalls, otherCalls)
	}
}

func TestBridgeHoldPauseComposesWithGamePause(t *testing.T) {
	t.Run("game_set_paused_during_hold_survives_release", func(t *testing.T) {
		var pauses []bool
		loop := &gameloop.Loop{OnPause: func(p bool) { pauses = append(pauses, p) }}
		bridge := hostbridge.Attach(nil, loop, nil)

		rel := bridge.HoldPause()
		if !loop.Paused {
			t.Fatal("HoldPause did not pause loop")
		}
		loop.SetPaused(true)
		rel()
		if !loop.Paused {
			t.Fatal("releasing last hold canceled game pause set during the hold")
		}
		if !slices.Equal(pauses, []bool{true}) {
			t.Fatalf("OnPause = %v, want [true]", pauses)
		}
		loop.SetPaused(false)
		if loop.Paused {
			t.Fatal("game SetPaused(false) after release did not resume loop")
		}
		if !slices.Equal(pauses, []bool{true, false}) {
			t.Fatalf("OnPause = %v, want [true false]", pauses)
		}
	})

	t.Run("hold_without_game_pause_resumes", func(t *testing.T) {
		loop := &gameloop.Loop{}
		bridge := hostbridge.Attach(nil, loop, nil)
		rel := bridge.HoldPause()
		if !loop.Paused {
			t.Fatal("HoldPause did not pause loop")
		}
		rel()
		if loop.Paused {
			t.Fatal("releasing hold with no game pause did not resume loop")
		}
	})

	t.Run("game_paused_before_hold_survives_release", func(t *testing.T) {
		var pauses []bool
		loop := &gameloop.Loop{OnPause: func(p bool) { pauses = append(pauses, p) }}
		bridge := hostbridge.Attach(nil, loop, nil)
		loop.SetPaused(true)
		rel := bridge.HoldPause()
		rel()
		if !loop.Paused {
			t.Fatal("game pause set before hold did not survive release")
		}
		if !slices.Equal(pauses, []bool{true}) {
			t.Fatalf("OnPause before game unpause = %v, want [true]", pauses)
		}
		loop.SetPaused(false)
		if loop.Paused {
			t.Fatal("SetPaused(false) did not resume loop")
		}
		if !slices.Equal(pauses, []bool{true, false}) {
			t.Fatalf("OnPause after game unpause = %v, want [true false]", pauses)
		}
	})

	t.Run("game_unpauses_while_hold_active_waits_for_release", func(t *testing.T) {
		var pauses []bool
		loop := &gameloop.Loop{OnPause: func(p bool) { pauses = append(pauses, p) }}
		bridge := hostbridge.Attach(nil, loop, nil)

		loop.SetPaused(true)
		rel := bridge.HoldPause()
		loop.SetPaused(false)
		if !loop.Paused {
			t.Fatal("SetPaused(false) resumed loop while host hold was still active")
		}
		if !slices.Equal(pauses, []bool{true}) {
			t.Fatalf("OnPause while hold active = %v, want [true]", pauses)
		}
		rel()
		if loop.Paused {
			t.Fatal("releasing last hold did not resume after game unpaused")
		}
		if !slices.Equal(pauses, []bool{true, false}) {
			t.Fatalf("OnPause after release = %v, want [true false]", pauses)
		}
	})

	t.Run("nested_holds_double_release_toggle_and_direct_paused", func(t *testing.T) {
		// Backward compatibility: direct loop.Paused = true before first hold.
		loop := &gameloop.Loop{Paused: true}
		bridge := hostbridge.Attach(nil, loop, nil)
		r1 := bridge.HoldPause()
		r2 := bridge.HoldPause()
		r1()
		r1() // idempotent
		if !loop.Paused {
			t.Fatal("second hold did not keep loop paused")
		}
		r2()
		if !loop.Paused {
			t.Fatal("direct loop.Paused = true before first hold did not survive release")
		}
		loop.SetPaused(false)
		if loop.Paused {
			t.Fatal("SetPaused(false) did not resume loop")
		}

		// SetPaused(true) then SetPaused(false) during nested holds.
		r3 := bridge.HoldPause()
		r4 := bridge.HoldPause()
		loop.SetPaused(true)
		loop.SetPaused(false)
		if !loop.Paused {
			t.Fatal("SetPaused(false) cleared active holds")
		}
		r3()
		r3() // idempotent
		if !loop.Paused {
			t.Fatal("releasing one of two holds resumed loop early")
		}
		r4()
		if loop.Paused {
			t.Fatal("releasing last hold did not resume loop")
		}
	})

	t.Run("concurrent_holds_and_set_paused_under_race", func(t *testing.T) {
		var (
			active atomic.Int32
			mu     sync.Mutex
			pauses []bool
		)
		loop := &gameloop.Loop{
			OnPause: func(p bool) {
				if active.Add(1) != 1 {
					t.Errorf("concurrent OnPause invocation detected")
				}
				mu.Lock()
				pauses = append(pauses, p)
				mu.Unlock()
				active.Add(-1)
			},
		}
		bridge := hostbridge.Attach(nil, loop, nil)

		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 25 {
					rel := bridge.HoldPause()
					rel()
					rel()
				}
			}()
		}
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 25 {
					loop.SetPaused(true)
					loop.SetPaused(false)
				}
			}()
		}
		wg.Wait()
		loop.SetPaused(false)
		if loop.Paused {
			t.Fatal("loop stayed paused after all concurrent holds and game pauses cleared")
		}
		mu.Lock()
		got := slices.Clone(pauses)
		mu.Unlock()
		if len(got) == 0 {
			t.Fatal("expected OnPause transitions during concurrent holds")
		}
		for i := 1; i < len(got); i++ {
			if got[i] == got[i-1] {
				t.Fatalf("non-alternating OnPause sequence at %d: %v", i, got)
			}
		}
		if got[len(got)-1] != loop.Paused {
			t.Fatalf("last OnPause = %v, want final loop.Paused = %v", got[len(got)-1], loop.Paused)
		}
	})

	t.Run("concurrent_holds_against_running_loop_under_race", func(t *testing.T) {
		var (
			active atomic.Int32
			mu     sync.Mutex
			pauses []bool
			loop   *gameloop.Loop
			bridge *hostbridge.Bridge
		)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			loop = &gameloop.Loop{
				Rate: 60,
				OnPause: func(p bool) {
					if active.Add(1) != 1 {
						t.Errorf("concurrent OnPause invocation detected")
					}
					mu.Lock()
					pauses = append(pauses, p)
					mu.Unlock()
					active.Add(-1)
				},
				Update: func(time.Duration) {},
				Draw:   func(float64) {},
			}
			loop.Run(cx)
			bridge = hostbridge.Attach(cx, loop, nil)
			return core.View{}
		})

		done := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-done:
						return
					default:
						rel := bridge.HoldPause()
						loop.SetPaused(true)
						loop.SetPaused(false)
						rel()
						runtime.Gosched()
					}
				}
			}()
		}
		for range 15 {
			app.Advance(time.Second / 60)
		}
		close(done)
		wg.Wait()
		app.Post(func() { loop.SetPaused(false) })
		app.Settle()
		app.Advance(time.Second / 60)

		var finalPaused bool
		app.Post(func() { finalPaused = loop.Paused })
		app.Settle()
		if finalPaused {
			t.Fatal("loop stayed paused after concurrent bridge holds settled")
		}
		mu.Lock()
		got := slices.Clone(pauses)
		mu.Unlock()
		for i := 1; i < len(got); i++ {
			if got[i] == got[i-1] {
				t.Fatalf("non-alternating OnPause sequence at %d: %v", i, got)
			}
		}
		if len(got) > 0 && got[len(got)-1] != finalPaused {
			t.Fatalf("last OnPause = %v, want %v", got[len(got)-1], finalPaused)
		}
	})

	t.Run("host_events_and_scope_cleanup_preserve_game_pause", func(t *testing.T) {
		host := core.NewHost()
		log := &eventLog{}
		loop := &gameloop.Loop{OnPause: log.paused}
		var (
			shown  *core.Signal[bool]
			mixer  *sound.Mixer
			bridge *hostbridge.Bridge
		)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mixer = sound.NewMixer(cx, "hostbridge.cleanup")
			shown = core.NewSignal(cx, true)
			return core.Show{When: shown.Get, Then: func(sub *core.Scope) core.Node {
				bridge = hostbridge.Attach(sub, loop, mixer)
				listen(sub, log, hostbridge.EventPause, hostbridge.EventResume, hostbridge.EventMute)
				return core.View{}
			}}
		}, nsgotest.Host(host))

		// Host pauses; game pauses during the host pause; host resumes -> stays paused with [true].
		host.Send(hostbridge.EventPause, nil)
		app.WaitUntil(time.Second, func() bool {
			events, _ := log.snapshot()
			return len(events) == 1
		})
		app.Post(func() { loop.SetPaused(true) })
		app.Settle()
		host.Send(hostbridge.EventResume, nil)
		app.WaitUntil(time.Second, func() bool {
			events, _ := log.snapshot()
			return len(events) == 2
		})
		var paused bool
		app.Post(func() { paused = loop.Paused })
		app.Settle()
		if !paused {
			t.Fatal("host EventResume canceled game pause set during host pause")
		}
		if _, pauses := log.snapshot(); !slices.Equal(pauses, []bool{true}) {
			t.Fatalf("OnPause after host resume with game pause = %v, want [true]", pauses)
		}
		app.Post(func() { loop.SetPaused(false) })
		app.Settle()
		if _, pauses := log.snapshot(); !slices.Equal(pauses, []bool{true, false}) {
			t.Fatalf("OnPause after game unpause = %v, want [true false]", pauses)
		}

		// Disposing the bridge's scope releases only host-owned pause/mute holds,
		// preserving caller-owned HoldPause/SuspendAudio holds and game pause state.
		var callerPause, callerMute func()
		app.Post(func() {
			callerPause = bridge.HoldPause()
			callerMute = bridge.SuspendAudio()
			loop.SetPaused(true)
		})
		app.Settle()
		host.Send(hostbridge.EventPause, nil)
		host.Send(hostbridge.EventMute, nil)
		app.WaitUntil(time.Second, func() bool {
			events, _ := log.snapshot()
			return len(events) == 4
		})
		app.Post(func() { shown.Set(false) })
		app.Settle()
		var suspended bool
		app.Post(func() {
			paused = loop.Paused
			suspended = mixer.Suspended()
		})
		app.Settle()
		if !paused || !suspended {
			t.Fatalf("scope disposal cleared caller/game holds: paused=%v suspended=%v, want true/true", paused, suspended)
		}
		// Releasing caller holds leaves game pause active and clears audio suspension.
		app.Post(func() {
			callerPause()
			callerMute()
			paused = loop.Paused
			suspended = mixer.Suspended()
		})
		app.Settle()
		if !paused || suspended {
			t.Fatalf("after releasing caller holds: paused=%v suspended=%v, want true/false", paused, suspended)
		}
		// Clearing game pause now resumes the loop cleanly (proving host pause was released by cleanup).
		app.Post(func() {
			loop.SetPaused(false)
			paused = loop.Paused
		})
		app.Settle()
		if paused {
			t.Fatal("scope disposal leaked host pause hold after caller and game pauses cleared")
		}
	})
}
