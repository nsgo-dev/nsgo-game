package gameserver_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRunnerLoadSlowUpdateFlipsBusyAndRecoversWithHysteresis(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slow atomic.Bool
		slow.Store(true)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: 0.10,
				ClearRatio:   0.05,
				Window:       2 * time.Second,
				Cooldown:     1 * time.Second,
			},
			Matches: []*gameserver.Match{{
				Name: "arena",
				Rate: 20, // 50ms step
				Update: func(time.Duration) {
					if slow.Load() {
						time.Sleep(80 * time.Millisecond)
					} else {
						time.Sleep(5 * time.Millisecond)
					}
				},
			}},
		}
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()

		// After the first slow tick (130ms), the warm-up window (2s) has not
		// elapsed yet so a single startup pause does not trip busy immediately.
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()
		if load := r.Load(); load.Busy {
			t.Fatalf("busy after single startup tick: %+v", load)
		}

		// After the 2s window of slow updates, busy flips on and p50/p99 reflect 80ms.
		time.Sleep(2 * time.Second)
		synctest.Wait()
		load := r.Load()
		if !load.Busy {
			t.Fatalf("expected Busy after slow window, got %+v", load)
		}
		if !(load.OverrunRatio >= 0.99) {
			t.Fatalf("OverrunRatio = %v, want ~1.0", load.OverrunRatio)
		}
		if load.P50 != 80*time.Millisecond || load.P99 != 80*time.Millisecond {
			t.Fatalf("p50=%v p99=%v, want 80ms/80ms", load.P50, load.P99)
		}
		if len(load.Matches) != 1 || load.Matches[0].Name != "arena" || load.Matches[0].P99 != 80*time.Millisecond {
			t.Fatalf("Matches = %+v, want 1 arena match with 80ms p99", load.Matches)
		}

		// Switch back to fast updates. Step forward until overrun ratio drops
		// below OverrunRatio (0.10) while remaining above ClearRatio (0.05):
		// ratio hysteresis keeps Busy true.
		slow.Store(false)
		sawRatioHysteresis := false
		for range 60 {
			time.Sleep(50 * time.Millisecond)
			synctest.Wait()
			l := r.Load()
			if l.OverrunRatio > 0.05 && l.OverrunRatio <= 0.10 {
				sawRatioHysteresis = true
				if !l.Busy {
					t.Fatalf("Busy cleared above ClearRatio (ratio=%v): %+v", l.OverrunRatio, l)
				}
			}
			if l.OverrunRatio == 0 {
				break
			}
		}
		if !sawRatioHysteresis {
			t.Fatal("never observed overrun ratio inside hysteresis band (0.05, 0.10]")
		}

		// Immediately after all overruns age out, Cooldown (1s) still holds Busy true.
		if l := r.Load(); !l.Busy {
			t.Fatalf("Busy cleared before Cooldown elapsed: %+v", l)
		}
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if l := r.Load(); !l.Busy {
			t.Fatalf("Busy cleared halfway through Cooldown: %+v", l)
		}

		// After Cooldown completes, Busy flips back to false and percentiles reflect 5ms.
		time.Sleep(700 * time.Millisecond)
		synctest.Wait()
		load = r.Load()
		if load.Busy {
			t.Fatalf("Busy did not clear after Cooldown: %+v", load)
		}
		if load.P50 != 5*time.Millisecond || load.P99 != 5*time.Millisecond {
			t.Fatalf("recovered p50=%v p99=%v, want 5ms/5ms", load.P50, load.P99)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestRunnerLoadRunningServerAndPerMatchStats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var betaSlow atomic.Bool
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: 0.05,
				Window:       2 * time.Second,
				Cooldown:     500 * time.Millisecond,
			},
			Matches: []*gameserver.Match{
				{
					Name: "beta",
					Rate: 20, // 50ms step
					Update: func(time.Duration) {
						if betaSlow.Load() {
							time.Sleep(80 * time.Millisecond)
						} else {
							time.Sleep(10 * time.Millisecond)
						}
					},
				},
				{
					Name: "alpha",
					Rate: 20,
					Update: func(time.Duration) {
						time.Sleep(2 * time.Millisecond)
					},
				},
			},
		}
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()

		// Warm up cleanly for a full window.
		time.Sleep(2100 * time.Millisecond)
		synctest.Wait()
		l := r.Load()
		if l.Busy || l.Overruns != 0 {
			t.Fatalf("healthy server load = %+v, want not busy and 0 overruns", l)
		}
		if len(l.Matches) != 2 || l.Matches[0].Name != "alpha" || l.Matches[1].Name != "beta" {
			t.Fatalf("Matches not sorted by name: %+v", l.Matches)
		}
		if l.Matches[0].P50 != 2*time.Millisecond || l.Matches[1].P50 != 10*time.Millisecond {
			t.Fatalf("per-match p50 = (%v, %v), want (2ms, 10ms)", l.Matches[0].P50, l.Matches[1].P50)
		}

		// Slow down beta: once combined overrun share passes 5% (without waiting
		// another full window), Busy flips true and P99 reflects the slow ticks.
		betaSlow.Store(true)
		time.Sleep(700 * time.Millisecond)
		synctest.Wait()
		l = r.Load()
		if !l.Busy {
			t.Fatalf("expected Busy after beta overruns passed 5%%, got %+v", l)
		}
		if l.P99 != 80*time.Millisecond {
			t.Fatalf("overall P99 = %v, want 80ms", l.P99)
		}
		if l.Matches[0].Overruns != 0 || l.Matches[1].Overruns == 0 {
			t.Fatalf("per-match overruns = (%d, %d), want alpha=0 beta>0", l.Matches[0].Overruns, l.Matches[1].Overruns)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestMatchMailboxWarningAndRunnerBusy(t *testing.T) {
	// Unit check of Match.MailboxBacklog half-threshold hysteresis and opt-out.
	m := &gameserver.Match{Mailbox: 10, MailboxWarning: 6}
	for range 5 {
		if err := m.Post(func() {}); err != nil {
			t.Fatal(err)
		}
	}
	if m.MailboxBacklog() {
		t.Fatal("MailboxBacklog true below warning threshold")
	}
	if err := m.Post(func() {}); err != nil {
		t.Fatal(err)
	}
	if !m.MailboxBacklog() {
		t.Fatal("MailboxBacklog false at warning threshold")
	}

	disabled := &gameserver.Match{Mailbox: 4, MailboxWarning: -1}
	for range 4 {
		if err := disabled.Post(func() {}); err != nil {
			t.Fatal(err)
		}
	}
	if disabled.MailboxBacklog() {
		t.Fatal("MailboxBacklog true when MailboxWarning < 0")
	}

	// Integration with Runner.Load under fake clock.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		match := &gameserver.Match{
			Name:           "mail",
			Rate:           2, // 500ms step, so posted callbacks queue until next tick
			Mailbox:        100,
			MailboxWarning: 6,
			Update:         func(time.Duration) {},
		}
		r := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: -1, // isolate mailbox warning path
				Window:       2 * time.Second,
				Cooldown:     500 * time.Millisecond,
			},
			Matches: []*gameserver.Match{match},
		}
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()

		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		if l := r.Load(); l.Busy || l.MailboxWarning {
			t.Fatalf("initial load = %+v, want not busy", l)
		}

		// Queue 70 callbacks (more than mailboxBudget=64, so 6 remain after 1 tick).
		for range 70 {
			if err := match.Post(func() {}); err != nil {
				t.Fatal(err)
			}
		}
		l := r.Load()
		if !l.MailboxWarning || !l.Busy {
			t.Fatalf("load with queued mailbox = %+v, want MailboxWarning and Busy", l)
		}
		if len(l.Matches) != 1 || !l.Matches[0].MailboxWarning || l.Matches[0].MailboxLen != 70 || l.Matches[0].MailboxCap != 100 {
			t.Fatalf("match mailbox load = %+v", l.Matches)
		}

		// First tick drains 64 -> 6 left (still >= warning 6), so still in warning.
		time.Sleep(450 * time.Millisecond)
		synctest.Wait()
		if l := r.Load(); !l.MailboxWarning || !l.Busy {
			t.Fatalf("after partial drain load = %+v, want still warning and busy", l)
		}

		// Second tick drains remaining 6 -> 0 left (warning clears, cooldown holds Busy).
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		l = r.Load()
		if l.MailboxWarning {
			t.Fatalf("MailboxWarning still true after full drain: %+v", l)
		}
		if !l.Busy {
			t.Fatalf("Busy cleared before cooldown after mailbox drain: %+v", l)
		}

		// After cooldown elapses, Busy clears.
		time.Sleep(600 * time.Millisecond)
		synctest.Wait()
		if l := r.Load(); l.Busy {
			t.Fatalf("Busy still true after cooldown: %+v", l)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestRoomsSetLoadRefusesNewAdmissionsAndAllowsResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slow atomic.Bool
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		runner := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: 0.05,
				Window:       time.Second,
				Cooldown:     500 * time.Millisecond,
			},
			Matches: []*gameserver.Match{{
				Name: "m1",
				Rate: 20,
				Update: func(time.Duration) {
					if slow.Load() {
						time.Sleep(80 * time.Millisecond)
					}
				},
			}},
		}
		done := make(chan error, 1)
		go func() { done <- runner.Run(ctx) }()

		rooms := gameserver.NewRooms()
		rooms.SetLoad(gameserver.Capacity{
			MaxRooms:     2,
			MaxMembers:   3,
			OverrunRatio: 0.05,
			Window:       time.Second,
		}, runner.Load)

		// Healthy: create room and admit two peers.
		r1, err := rooms.Create(4, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r1.ID(), 1); err != nil {
			t.Fatal(err)
		}
		if _, err := rooms.Join(r1.ID(), 2); err != nil {
			t.Fatal(err)
		}

		// Overload runner past the window.
		slow.Store(true)
		time.Sleep(1200 * time.Millisecond)
		synctest.Wait()
		if !runner.Busy() {
			t.Fatalf("expected runner busy, load = %+v", runner.Load())
		}

		// New rooms and new joins are refused with ErrServerBusy; resuming peer 1 succeeds.
		if _, err := rooms.Create(4, false); !errors.Is(err, gameserver.ErrServerBusy) {
			t.Fatalf("Create while busy = %v, want ErrServerBusy", err)
		}
		if _, err := rooms.Join(r1.ID(), 3); !errors.Is(err, gameserver.ErrServerBusy) {
			t.Fatalf("new Join while busy = %v, want ErrServerBusy", err)
		}
		if _, err := rooms.Join(r1.ID(), 1); err != nil {
			t.Fatalf("resume Join while busy = %v, want nil", err)
		}

		// Recover runner past window + cooldown.
		slow.Store(false)
		time.Sleep(1800 * time.Millisecond)
		synctest.Wait()
		if runner.Busy() {
			t.Fatalf("expected runner recovered, load = %+v", runner.Load())
		}

		// Admissions resume until MaxRooms and MaxMembers caps.
		r2, err := rooms.Create(4, false)
		if err != nil {
			t.Fatalf("Create after recovery = %v", err)
		}
		if _, err := rooms.Create(4, false); !errors.Is(err, gameserver.ErrServerBusy) {
			t.Fatalf("Create past MaxRooms = %v, want ErrServerBusy", err)
		}
		if _, err := rooms.Join(r2.ID(), 3); err != nil {
			t.Fatalf("Join within MaxMembers = %v", err)
		}
		if _, err := rooms.Join(r2.ID(), 4); !errors.Is(err, gameserver.ErrServerBusy) {
			t.Fatalf("Join past MaxMembers = %v, want ErrServerBusy", err)
		}
		if _, err := rooms.Join(r2.ID(), 3); err != nil {
			t.Fatalf("resume Join at MaxMembers = %v, want nil", err)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})

	// Also verify Capacity.OverrunRatio directly refuses when Load.OverrunRatio passes it.
	rooms := gameserver.NewRooms()
	load := gameserver.Load{OverrunRatio: 0.08, Busy: false}
	rooms.SetLoad(gameserver.Capacity{OverrunRatio: 0.05}, func() gameserver.Load { return load })
	if _, err := rooms.Create(2, false); !errors.Is(err, gameserver.ErrServerBusy) {
		t.Fatalf("Create past Capacity.OverrunRatio = %v, want ErrServerBusy", err)
	}
	load.OverrunRatio = 0.05
	if _, err := rooms.Create(2, false); err != nil {
		t.Fatalf("Create at Capacity.OverrunRatio = %v, want nil", err)
	}
}

func TestHealthReadyzFollowsBusyWithHysteresis(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ready := true
	busy := false

	h := gameserver.NewHealthWith(
		func() bool { return ready },
		nil,
		gameserver.WithBusyReadiness(func() bool { return busy }, 3*time.Second),
	)
	h.Now = func() time.Time { return now }

	if code := probeStatus(h, "/readyz"); code != http.StatusOK {
		t.Fatalf("initial /readyz = %d, want 200", code)
	}

	// Flip busy true -> /readyz immediately returns 503 while /healthz stays 200.
	busy = true
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("busy /readyz = %d, want 503", code)
	}
	if code := probeStatus(h, "/healthz"); code != http.StatusOK {
		t.Fatalf("busy /healthz = %d, want 200", code)
	}

	// Flip busy false -> hold starts; stays 503 before 3s elapses.
	busy = false
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("just-cleared /readyz = %d, want 503", code)
	}
	now = now.Add(2 * time.Second)
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("mid-hold /readyz = %d, want 503", code)
	}

	// A brief busy blip resets the 3s hold timer so readiness does not flap.
	busy = true
	now = now.Add(500 * time.Millisecond)
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("blip /readyz = %d, want 503", code)
	}
	busy = false
	now = now.Add(500 * time.Millisecond)
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("post-blip start /readyz = %d, want 503", code)
	}
	now = now.Add(2 * time.Second)
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("post-blip 2s /readyz = %d, want 503", code)
	}
	now = now.Add(1 * time.Second)
	if code := probeStatus(h, "/readyz"); code != http.StatusOK {
		t.Fatalf("after full 3s hold /readyz = %d, want 200", code)
	}

	// Ready callback is still ANDed with busy readiness.
	ready = false
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("Ready=false /readyz = %d, want 503", code)
	}
	ready = true
	if code := probeStatus(h, "/readyz"); code != http.StatusOK {
		t.Fatalf("Ready=true /readyz = %d, want 200", code)
	}

	// Draining overrides everything.
	h.SetDraining(true)
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("draining /readyz = %d, want 503", code)
	}
}

func TestHealthWithLoadReadinessFollowsRunnerAndExportsMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slow atomic.Bool
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		runner := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: 0.05,
				Window:       time.Second,
				Cooldown:     500 * time.Millisecond,
			},
			Matches: []*gameserver.Match{{
				Name: "match-a",
				Rate: 20,
				Update: func(time.Duration) {
					if slow.Load() {
						time.Sleep(80 * time.Millisecond)
					} else {
						time.Sleep(2 * time.Millisecond)
					}
				},
			}},
		}
		health := gameserver.NewHealthWith(
			func() bool { return true },
			nil,
			gameserver.WithLoadReadiness(runner.Load, time.Second),
		)
		runner.Health = health
		runner.OnOverrun = health.OnOverrun(nil)

		done := make(chan error, 1)
		go func() { done <- runner.Run(ctx) }()

		// Warm up cleanly: /readyz is 200 and /metrics reports busy=0.
		time.Sleep(1100 * time.Millisecond)
		synctest.Wait()
		if code := probeStatus(health, "/readyz"); code != http.StatusOK {
			t.Fatalf("healthy /readyz = %d, want 200", code)
		}
		body := scrapeMetrics(t, health)
		samples := parseExposition(t, body)
		if got := labeledValue(t, samples, "nsgo_server_load_busy", nil); got != 0 {
			t.Fatalf("healthy nsgo_server_load_busy = %v, want 0", got)
		}
		if got := labeledValue(t, samples, "nsgo_server_match_tick_p50_seconds", map[string]string{"match": "match-a"}); got != 0.002 {
			t.Fatalf("match-a p50 = %v, want 0.002", got)
		}

		// Slow updates flip /readyz to 503 and /metrics busy=1.
		slow.Store(true)
		time.Sleep(1200 * time.Millisecond)
		synctest.Wait()
		if code := probeStatus(health, "/readyz"); code != http.StatusServiceUnavailable {
			t.Fatalf("overloaded /readyz = %d, want 503", code)
		}
		if code := probeStatus(health, "/healthz"); code != http.StatusOK {
			t.Fatalf("overloaded /healthz = %d, want 200", code)
		}
		body = scrapeMetrics(t, health)
		samples = parseExposition(t, body)
		if got := labeledValue(t, samples, "nsgo_server_load_busy", nil); got != 1 {
			t.Fatalf("overloaded nsgo_server_load_busy = %v, want 1", got)
		}
		if got := labeledValue(t, samples, "nsgo_server_load_overrun_ratio", nil); !(got > 0.05) {
			t.Fatalf("overloaded nsgo_server_load_overrun_ratio = %v, want > 0.05", got)
		}
		if got := labeledValue(t, samples, "nsgo_server_match_tick_p99_seconds", map[string]string{"match": "match-a"}); got != 0.08 {
			t.Fatalf("overloaded match-a p99 = %v, want 0.08", got)
		}

		// Recover runner; /readyz stays 503 until both runner cooldown and health hold pass.
		slow.Store(false)
		time.Sleep(1600 * time.Millisecond)
		synctest.Wait()
		if runner.Busy() {
			t.Fatalf("runner still busy after recovery: %+v", runner.Load())
		}
		// First probe after runner clears starts Health's 1s hold.
		if code := probeStatus(health, "/readyz"); code != http.StatusServiceUnavailable {
			t.Fatalf("first probe after runner recovered = %d, want 503 (health hold)", code)
		}
		time.Sleep(1100 * time.Millisecond)
		synctest.Wait()
		if code := probeStatus(health, "/readyz"); code != http.StatusOK {
			t.Fatalf("after health hold /readyz = %d, want 200", code)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestRefuseWhenBusyHelpers(t *testing.T) {
	busy := true
	nextCalled := false
	nextErr := errors.New("bad token")

	verify := gameserver.RefuseWhenBusy(func() bool { return busy }, func(netplay.PeerID, []byte) error {
		nextCalled = true
		return nextErr
	})
	err := verify(2, []byte("tok"))
	var rej *netplay.RejectError
	if !errors.Is(err, netplay.ErrRejected) || !errors.As(err, &rej) || rej.Code != netplay.RejectServerFull || rej.Reason != "busy" {
		t.Fatalf("RefuseWhenBusy while busy = %v, want RejectError(RejectServerFull, busy)", err)
	}
	if nextCalled {
		t.Fatal("next was called while busy")
	}
	busy = false
	if err := verify(2, []byte("tok")); !errors.Is(err, nextErr) || !nextCalled {
		t.Fatalf("RefuseWhenBusy while not busy = %v (nextCalled=%v), want nextErr", err, nextCalled)
	}

	// RefuseHelloWhenBusy
	busy = true
	nextCalled = false
	verifyHello := gameserver.RefuseHelloWhenBusy(func() bool { return busy }, func(netplay.Hello) error {
		nextCalled = true
		return nil
	})
	err = verifyHello(netplay.Hello{Peer: 2, ClientVersion: "1.0.0"})
	if !errors.As(err, &rej) || rej.Code != netplay.RejectServerFull || rej.Reason != "busy" || nextCalled {
		t.Fatalf("RefuseHelloWhenBusy while busy = %v (nextCalled=%v)", err, nextCalled)
	}
	busy = false
	if err := verifyHello(netplay.Hello{Peer: 2}); err != nil || !nextCalled {
		t.Fatalf("RefuseHelloWhenBusy while not busy = %v (nextCalled=%v)", err, nextCalled)
	}

	// RefuseIdentifyWhenBusy
	busy = true
	nextCalled = false
	identify := gameserver.RefuseIdentifyWhenBusy(func() bool { return busy }, func(netplay.PeerID, []byte) (string, error) {
		nextCalled = true
		return "ada", nil
	})
	if acct, err := identify(2, nil); acct != "" || !errors.As(err, &rej) || rej.Code != netplay.RejectServerFull || rej.Reason != "busy" || nextCalled {
		t.Fatalf("RefuseIdentifyWhenBusy while busy = (%q, %v) nextCalled=%v", acct, err, nextCalled)
	}
	busy = false
	if acct, err := identify(2, nil); err != nil || acct != "ada" || !nextCalled {
		t.Fatalf("RefuseIdentifyWhenBusy while not busy = (%q, %v) nextCalled=%v", acct, err, nextCalled)
	}
}

func TestAdminRoomsCommandReportsLoad(t *testing.T) {
	rooms := gameserver.NewRooms()
	r, err := rooms.Create(4, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}

	reg := admin.NewRegistry()
	if err := gameserver.RegisterAdminCommands(reg, gameserver.AdminCommands{
		Rooms: rooms,
		Load: func() gameserver.Load {
			return gameserver.Load{
				Window:         10 * time.Second,
				Ticks:          200,
				Overruns:       12,
				OverrunRatio:   0.06,
				P50:            4 * time.Millisecond,
				P99:            22 * time.Millisecond,
				MailboxWarning: true,
				Busy:           true,
				Matches: []gameserver.MatchLoad{{
					Name:           "arena-1",
					Ticks:          200,
					Overruns:       12,
					OverrunRatio:   0.06,
					P50:            4 * time.Millisecond,
					P99:            22 * time.Millisecond,
					MailboxLen:     800,
					MailboxCap:     1024,
					MailboxWarning: true,
				}},
			}
		},
	}); err != nil {
		t.Fatal(err)
	}

	out, err := reg.Run(context.Background(), "rooms", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"room 1 state=waiting members=1/4",
		"load busy=true overrun=6.00% p50=4ms p99=22ms window=10s mailbox_warning=true",
		"match arena-1 ticks=200 overruns=12 overrun=6.00% p50=4ms p99=22ms mailbox=800/1024 warning",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rooms output missing %q:\n%s", want, out)
		}
	}
}

func TestRunnerLoadConcurrentAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runner := &gameserver.Runner{
		LoadPolicy: gameserver.LoadPolicy{
			OverrunRatio: 0.05,
			Window:       200 * time.Millisecond,
			Cooldown:     50 * time.Millisecond,
		},
		Matches: []*gameserver.Match{{
			Name:   "base",
			Rate:   100,
			Update: func(time.Duration) {},
		}},
	}
	health := gameserver.NewHealthWith(nil, nil, gameserver.WithLoadReadiness(runner.Load, 50*time.Millisecond))
	rooms := gameserver.NewRooms()
	rooms.SetLoad(gameserver.Capacity{MaxRooms: 16, MaxMembers: 64}, runner.Load)

	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()

	var wg sync.WaitGroup
	wg.Go(func() {
		for range 50 {
			_ = runner.Load()
			_ = runner.Busy()
			_ = probeStatus(health, "/readyz")
			_ = probeStatus(health, "/metrics")
			time.Sleep(time.Millisecond)
		}
	})
	wg.Go(func() {
		for i := range 20 {
			m := &gameserver.Match{Rate: 100, Update: func(time.Duration) {}}
			stop := runner.Start(m)
			_ = m.Post(func() {})
			time.Sleep(2 * time.Millisecond)
			stop()
			if i%2 == 0 {
				health.SetBusyReadiness(runner.Busy, 50*time.Millisecond)
			} else {
				health.SetBusyReadiness(nil, 0)
			}
			if r, err := rooms.Create(4, false); err == nil {
				_, _ = rooms.Join(r.ID(), netplay.PeerID(i+1))
				rooms.Leave(r.ID(), netplay.PeerID(i+1))
				rooms.Tick()
			}
		}
	})
	wg.Wait()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRunnerLoadMergesDuplicateMatchNamesAndEscapesMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: 0.05,
				Window:       5 * time.Second,
				Cooldown:     time.Second,
			},
		}
		health := gameserver.NewHealthWith(nil, nil, gameserver.WithLoadReadiness(r.Load, time.Second))
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		synctest.Wait()

		matchName := "arena \"1\"\\east\n"
		m1 := &gameserver.Match{
			Name:   matchName,
			Rate:   20,
			Update: func(time.Duration) { time.Sleep(2 * time.Millisecond) },
		}
		stop1 := r.Start(m1)
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()
		stop1()

		// Start a replacement match with the exact same name while m1's samples are still inside Window.
		m2 := &gameserver.Match{
			Name:   matchName,
			Rate:   20,
			Update: func(time.Duration) { time.Sleep(10 * time.Millisecond) },
		}
		stop2 := r.Start(m2)
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()

		load := r.Load()
		if len(load.Matches) != 1 {
			t.Fatalf("Matches len = %d, want 1 merged entry: %+v", len(load.Matches), load.Matches)
		}
		if load.Matches[0].Name != matchName || load.Matches[0].Ticks < 4 {
			t.Fatalf("merged MatchLoad = %+v", load.Matches[0])
		}

		// Prometheus scrape must parse cleanly with no duplicate series for the escaped label.
		body := scrapeMetrics(t, health)
		samples := parseExposition(t, body)
		if got := len(samples["nsgo_server_match_tick_p50_seconds"]); got != 1 {
			t.Fatalf("nsgo_server_match_tick_p50_seconds count = %d, want 1:\n%s", got, body)
		}
		if got := labeledValue(t, samples, "nsgo_server_match_tick_p99_seconds", map[string]string{"match": matchName}); got != 0.01 {
			t.Fatalf("p99 for escaped match = %v, want 0.01", got)
		}

		stop2()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestLoadClockRewindAndEdgePolicies(t *testing.T) {
	// Health /readyz clock rewind must clamp hold start instead of sticking at 503.
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	busy := true
	h := gameserver.NewHealthWith(nil, nil, gameserver.WithBusyReadiness(func() bool { return busy }, 3*time.Second))
	h.Now = func() time.Time { return now }

	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("busy /readyz = %d, want 503", code)
	}
	busy = false
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("hold start /readyz = %d, want 503", code)
	}
	// Rewind clock by 1 hour: hold timer clamps to rewound time and clears after 3s from there.
	now = now.Add(-time.Hour)
	if code := probeStatus(h, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("after clock rewind /readyz = %d, want 503", code)
	}
	now = now.Add(3 * time.Second)
	if code := probeStatus(h, "/readyz"); code != http.StatusOK {
		t.Fatalf("3s after clock rewind /readyz = %d, want 200", code)
	}

	// LoadPolicy NaN / ClearRatio > OverrunRatio / negative Window & Cooldown + nil guards.
	r := &gameserver.Runner{
		LoadPolicy: gameserver.LoadPolicy{
			OverrunRatio: math.NaN(),
			ClearRatio:   0.9,
			Window:       -time.Second,
			Cooldown:     -time.Second,
		},
	}
	if load := r.Load(); load.Window != gameserver.DefaultLoadWindow || load.Busy {
		t.Fatalf("unexpected load with edge policy: %+v", load)
	}

	rooms := gameserver.NewRooms()
	rooms.SetLoad(gameserver.Capacity{MaxRooms: 1, OverrunRatio: math.NaN()}, nil)
	if _, err := rooms.Create(2, false); err != nil {
		t.Fatalf("Create with nil load = %v", err)
	}
	if _, err := rooms.Create(2, false); !errors.Is(err, gameserver.ErrServerBusy) {
		t.Fatalf("Create past MaxRooms with nil load = %v, want ErrServerBusy", err)
	}

	if err := gameserver.RefuseWhenBusy(nil, nil)(1, nil); err != nil {
		t.Fatalf("RefuseWhenBusy(nil, nil) = %v", err)
	}
	if err := gameserver.RefuseHelloWhenBusy(nil, nil)(netplay.Hello{Peer: 1}); err != nil {
		t.Fatalf("RefuseHelloWhenBusy(nil, nil) = %v", err)
	}
	if acct, err := gameserver.RefuseIdentifyWhenBusy(nil, nil)(1, nil); acct != "" || err != nil {
		t.Fatalf("RefuseIdentifyWhenBusy(nil, nil) = (%q, %v)", acct, err)
	}
}

func TestMailboxWarningCooldownNotBypassedByStaleOverrun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r := &gameserver.Runner{
			LoadPolicy: gameserver.LoadPolicy{
				OverrunRatio: 0.05,
				Window:       time.Second,
				Cooldown:     500 * time.Millisecond,
			},
		}
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		synctest.Wait()

		// Episode 1: record an overrun and let it completely recover and age out.
		slowMatch := &gameserver.Match{
			Name:   "slow",
			Rate:   20,
			Update: func(time.Duration) { time.Sleep(80 * time.Millisecond) },
		}
		stopSlow := r.Start(slowMatch)
		time.Sleep(1200 * time.Millisecond)
		synctest.Wait()
		if !r.Busy() {
			t.Fatalf("expected busy during slow episode: %+v", r.Load())
		}
		stopSlow()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if l := r.Load(); l.Busy || l.Ticks != 0 {
			t.Fatalf("expected recovered idle runner after slow episode, got %+v", l)
		}

		// Episode 2: start a slow-rate match that triggers MailboxWarning with 0 ticks,
		// then stop it immediately. Cooldown must still hold Busy true for 500ms.
		mailMatch := &gameserver.Match{
			Name:           "mail",
			Rate:           1, // 1s step -> 0 ticks before stop
			Mailbox:        16,
			MailboxWarning: 4,
			Update:         func(time.Duration) {},
		}
		stopMail := r.Start(mailMatch)
		for range 4 {
			if err := mailMatch.Post(func() {}); err != nil {
				t.Fatal(err)
			}
		}
		if l := r.Load(); !l.Busy || !l.MailboxWarning {
			t.Fatalf("expected mailbox busy, got %+v", l)
		}
		stopMail()
		if l := r.Load(); !l.Busy {
			t.Fatalf("Busy cleared immediately after mailbox stop, bypassing Cooldown: %+v", l)
		}
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if l := r.Load(); !l.Busy {
			t.Fatalf("Busy cleared halfway through Cooldown: %+v", l)
		}
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		if l := r.Load(); l.Busy {
			t.Fatalf("Busy did not clear after Cooldown: %+v", l)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
