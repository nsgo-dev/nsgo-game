package netplay_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestClientWorldServerTickConvergesOverLoopback(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  50 * time.Millisecond, // 3 ticks one-way at 60 Hz
		Jitter:   5 * time.Millisecond,
		LossRate: 0.05,
		Seed:     101,
	})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	// Wrap client transport in a Router to verify LinkReporter + LoopbackHub clock forwarding.
	srvRouter := netplay.NewRouter(srvTx)
	cliRouter := netplay.NewRouter(cliTx)
	sw := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	cw := netplay.NewClientWorld(cliRouter.Sub(netplay.KindReplication), 1)
	cw.SetTickRate(60)

	if cw.ServerTick() != 0 || cw.RenderTick(netplay.RenderTickOptions{}) != 0 {
		t.Fatal("expected 0 ServerTick and RenderTick before first snapshot")
	}

	hero := sw.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0, VX: 60},
	})

	const step = time.Second / 60
	prevServerTick := 0.0
	for tick := uint32(1); tick <= 120; tick++ {
		sw.Update(hero, netplay.EntityState{
			ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick), Y: 0, VX: 60},
		})
		_ = sw.Step(tick)
		srvRouter.Poll()
		hub.Advance(step)
		cliRouter.Poll()
		cw.Poll()

		est := cw.ServerTick()
		if math.IsNaN(est) || math.IsInf(est, 0) {
			t.Fatalf("tick %d: non-finite ServerTick %v", tick, est)
		}
		if !(est >= prevServerTick-1e-6) {
			t.Fatalf("tick %d: ServerTick moved backward from %v to %v", tick, prevServerTick, est)
		}
		prevServerTick = est
	}

	// After 120 ticks (2 seconds), estimated ServerTick should be close to true server tick 120 (within 1.5 ticks).
	got := cw.ServerTick()
	if !(math.Abs(got-120.0) <= 1.5) {
		t.Fatalf("ServerTick() = %.2f, want within 1.5 of 120.0", got)
	}
}

func TestClientWorldServerTickAutoEstimatesTickRate(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 50 * time.Millisecond, // 1 tick one-way at 20 Hz
		Seed:    7,
	})
	sw := netplay.NewServerWorld(hub.AddPeer(1))
	cw := netplay.NewClientWorld(hub.AddPeer(2), 1)
	// Do NOT call SetTickRate: let ClientWorld estimate 20 Hz from snapshot arrival intervals.

	hero := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}})
	const step = 50 * time.Millisecond // 20 Hz
	for tick := uint32(1); tick <= 80; tick++ {
		sw.Update(hero, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick)}})
		_ = sw.Step(tick)
		hub.Advance(step)
		cw.Poll()
	}

	got := cw.ServerTick()
	if !(math.Abs(got-80.0) <= 1.5) {
		t.Fatalf("auto-rate 20Hz ServerTick() = %.2f, want within 1.5 of 80.0", got)
	}
}

func TestClientWorldRenderTickAdaptsToJitterAndStaysBounded(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 40 * time.Millisecond,
		Jitter:  0,
		Seed:    21,
	})
	sw := netplay.NewServerWorld(hub.AddPeer(1))
	clientTx := hub.AddPeer(2)
	cw := netplay.NewClientWorld(clientTx, 1)
	cw.SetTickRate(60)
	hero := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}})

	opts := netplay.RenderTickOptions{
		MinDelay:         2,
		MaxDelay:         10,
		JitterMultiplier: 2,
	}

	const step = time.Second / 60
	var tick uint32
	advanceTicks := func(n int) (lastDelay float64) {
		for range n {
			tick++
			sw.Update(hero, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick) * 2}})
			_ = sw.Step(tick)
			hub.Advance(step)
			cw.Poll()
			rt := cw.RenderTick(opts)
			if latest, ok := cw.LatestTick(); ok {
				ents := cw.Interpolate(rt)
				if len(ents) != 1 {
					t.Fatalf("tick %d: Interpolate returned %d entities, want 1", tick, len(ents))
				}
				// Snapshot stream tick is ServerTick - oneWayTicks.
				st, _ := clientTx.LinkStats(1)
				snapTick := cw.ServerTick() - 0.5*st.RTT.Seconds()*60.0
				lastDelay = snapTick - rt
				if !(lastDelay >= opts.MinDelay-1e-6) || !(lastDelay <= opts.MaxDelay+1e-6) {
					t.Fatalf("tick %d: delay %.3f outside [%.1f, %.1f] (latest=%d rt=%.2f)", tick, lastDelay, opts.MinDelay, opts.MaxDelay, latest, rt)
				}
			}
		}
		return lastDelay
	}

	// Phase 1: Zero jitter -> delay stays near MinDelay (2 ticks).
	calmDelay := advanceTicks(60)
	if !(calmDelay <= 2.5) {
		t.Fatalf("calm delay = %.2f, want <= 2.5", calmDelay)
	}

	// Phase 2: High jitter (35ms -> ~2.1 ticks) -> delay widens substantially within [MinDelay, MaxDelay].
	hub.SetConfig(netplay.LoopbackConfig{
		Latency: 40 * time.Millisecond,
		Jitter:  35 * time.Millisecond,
	})
	jitterDelay := advanceTicks(80)
	if !(jitterDelay > calmDelay+1.0) {
		t.Fatalf("jitter delay = %.2f did not widen over calm delay %.2f", jitterDelay, calmDelay)
	}

	// Phase 3: Extreme jitter (250ms) -> delay clamps cleanly at MaxDelay (10 ticks).
	hub.SetConfig(netplay.LoopbackConfig{
		Latency: 250 * time.Millisecond,
		Jitter:  200 * time.Millisecond,
	})
	extremeDelay := advanceTicks(60)
	if !(extremeDelay <= opts.MaxDelay+1e-6) {
		t.Fatalf("extreme delay = %.2f exceeded MaxDelay %.1f", extremeDelay, opts.MaxDelay)
	}

	// Phase 4: Return to zero jitter -> delay recovers smoothly back down.
	hub.SetConfig(netplay.LoopbackConfig{
		Latency: 40 * time.Millisecond,
		Jitter:  0,
	})
	recoveredDelay := advanceTicks(100)
	if !(recoveredDelay < jitterDelay) {
		t.Fatalf("recovered delay = %.2f did not decrease below jitter delay %.2f", recoveredDelay, jitterDelay)
	}
}

func TestClientWorldClockGuardsNaNRewindAndReset(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{Latency: 20 * time.Millisecond})
	sw := netplay.NewServerWorld(hub.AddPeer(1))
	cw := netplay.NewClientWorld(hub.AddPeer(2), 1)

	now := time.Unix(1_700_000_000, 0)
	cw.SetClock(func() time.Time { return now })
	cw.SetTickRate(math.NaN())
	cw.SetTickRate(math.Inf(1))
	cw.SetTickRate(-10)

	_ = sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}})
	_ = sw.Step(10)
	hub.Advance(30 * time.Millisecond)
	cw.Poll()

	t1 := cw.ServerTick()
	// Rewind clock backward by 5 seconds: ServerTick and RenderTick must stay finite and not go backward.
	now = now.Add(-5 * time.Second)
	t2 := cw.ServerTick()
	if math.IsNaN(t2) || math.IsInf(t2, 0) || !(t2 >= t1-1e-6) {
		t.Fatalf("clock rewind corrupted ServerTick: before=%v after=%v", t1, t2)
	}

	// NaN / Inf / negative / inverted RenderTickOptions must produce finite results.
	rt := cw.RenderTick(netplay.RenderTickOptions{
		MinDelay:         math.NaN(),
		MaxDelay:         math.Inf(-1),
		JitterMultiplier: -5,
		TickRate:         math.NaN(),
	})
	if math.IsNaN(rt) || math.IsInf(rt, 0) {
		t.Fatalf("bad RenderTickOptions produced non-finite RenderTick: %v", rt)
	}

	// TickRate override in RenderTickOptions without SetTickRate must still preserve [MinDelay, MaxDelay] behind snapshot arrival.
	rtOverride := cw.RenderTick(netplay.RenderTickOptions{
		MinDelay: 2,
		MaxDelay: 10,
		TickRate: 20,
	})
	if math.IsNaN(rtOverride) || math.IsInf(rtOverride, 0) || !(rtOverride <= 8.0+1e-6) || !(rtOverride >= 0) {
		t.Fatalf("RenderTick with TickRate override = %v, want <= 8.0 (at least MinDelay=2 behind tick 10)", rtOverride)
	}

	// Reset clears clock state cleanly.
	cw.Reset()
	if cw.ServerTick() != 0 || cw.RenderTick(netplay.RenderTickOptions{}) != 0 || cw.InterpolationDelay() != 0 {
		t.Fatal("expected 0 ServerTick, RenderTick, and InterpolationDelay after Reset")
	}
	if _, _, ok := cw.RenderView(10.5); ok {
		t.Fatal("expected RenderView ok=false after Reset")
	}
}

func TestClientWorldRenderViewAndServerPeerInspectors(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 50 * time.Millisecond,
		Jitter:  5 * time.Millisecond,
		Seed:    42,
	})
	sw := netplay.NewServerWorld(hub.AddPeer(1))
	cw := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cw.SetTickRate(60)

	if _, _, ok := cw.RenderView(1.0); ok {
		t.Fatal("expected RenderView ok=false before snapshots")
	}
	if _, ok := sw.PeerAckedTick(2); ok {
		t.Fatal("expected PeerAckedTick ok=false before acks")
	}
	st, ok := sw.PeerLinkStats(2)
	if !ok || st.RTT != 100*time.Millisecond {
		t.Fatalf("PeerLinkStats(2) = (%+v, %v), want RTT=100ms", st, ok)
	}

	// Start near uint32 wraparound to verify RenderView handles tick rollover identically to Interpolate.
	const baseTick uint32 = math.MaxUint32 - 5
	hero := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}})
	const step = time.Second / 60
	for i := uint32(0); i < 30; i++ {
		tick := baseTick + i
		sw.Update(hero, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(i) * 10}})
		_ = sw.Step(tick)
		hub.Advance(step)
		cw.Poll()
	}

	if ack, ok := sw.PeerAckedTick(2); !ok || ack == 0 {
		t.Fatalf("PeerAckedTick(2) = (%d, %v), want acknowledged tick", ack, ok)
	}

	rt := cw.RenderTick(netplay.RenderTickOptions{MinDelay: 2, MaxDelay: 10})
	if delay := cw.InterpolationDelay(); !(delay >= 2) || !(delay <= 10) {
		t.Fatalf("InterpolationDelay() = %v, want in [2, 10]", delay)
	}
	tick, alpha, ok := cw.RenderView(rt)
	if !ok || !(alpha >= 0) || !(alpha < 1) {
		t.Fatalf("RenderView(%v) = (%d, %v, %v), want valid tick and alpha in [0,1)", rt, tick, alpha, ok)
	}

	// Verify RenderView on a fractional tick across the uint32 wrap boundary matches Interpolate.
	wrapRT := float64(uint32(math.MaxUint32)) + 0.25
	wt, wa, ok := cw.RenderView(wrapRT)
	if !ok {
		t.Fatal("expected ok=true for wraparound RenderView")
	}
	if wt != math.MaxUint32 || !(math.Abs(float64(wa)-0.25) <= 1e-5) {
		t.Fatalf("wraparound RenderView = (%d, %v), want (%d, 0.25)", wt, wa, uint32(math.MaxUint32))
	}

	// NaN renderTick falls back to latest snapshot with alpha 0.
	latest, _ := cw.LatestTick()
	nt, na, ok := cw.RenderView(math.NaN())
	if !ok || nt != latest || na != 0 {
		t.Fatalf("NaN RenderView = (%d, %v, %v), want (%d, 0, true)", nt, na, ok, latest)
	}
}
