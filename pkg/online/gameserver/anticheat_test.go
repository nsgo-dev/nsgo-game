package gameserver_test

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestClockSkewMonitorTolerates80msJitterAndFlagsSpeedhack(t *testing.T) {
	base := time.Unix(1000, 0)
	mon := gameserver.NewClockSkewMonitor(gameserver.ClockSkewConfig{
		TickRate:        60,
		MaxSkewRatio:    0.05,
		JitterAllowance: 200 * time.Millisecond,
	})

	// 1. Legitimate 60 Hz client with deterministic ±80 ms arrival jitter over 10 seconds (600 ticks): 0 false positives.
	rng := rand.New(rand.NewPCG(42, 7))
	for tick := uint32(1); tick <= 600; tick++ {
		nominal := base.Add(time.Duration(float64(tick) / 60.0 * float64(time.Second)))
		jitter := time.Duration((rng.Float64()*2.0 - 1.0) * float64(80*time.Millisecond))
		res := mon.ObserveAt(1, tick, nominal.Add(jitter))
		if res.Flagged {
			t.Fatalf("false positive on legitimate jittery peer at tick %d: %+v", tick, res)
		}
	}

	// 2. +15% accelerated tick stream (69 Hz client ticks in real time): flagged cleanly.
	flagged := false
	for tick := uint32(1); tick <= 300; tick++ {
		arrival := base.Add(time.Duration(float64(tick) / (60.0 * 1.15) * float64(time.Second)))
		res := mon.ObserveAt(2, tick, arrival)
		if res.Flagged {
			flagged = true
			if !(res.SkewRatio >= 1.10) {
				t.Fatalf("expected skew ratio >= 1.10, got %.3f", res.SkewRatio)
			}
			break
		}
	}
	if !flagged {
		t.Fatal("ClockSkewMonitor failed to flag +15% accelerated tick stream")
	}

	// 3. Sudden tick injection (+60 ticks in 16ms) flags immediately.
	mon.ObserveAt(3, 100, base)
	if res := mon.ObserveAt(3, 160, base.Add(16*time.Millisecond)); !res.Flagged {
		t.Fatalf("tick injection was not flagged: %+v", res)
	}

	// 4. uint32 wraparound does not cause a false positive.
	startTick := uint32(math.MaxUint32 - 10)
	for i := range uint32(30) {
		at := base.Add(time.Duration(float64(i) / 60.0 * float64(time.Second)))
		if res := mon.ObserveAt(4, startTick+i, at); res.Flagged {
			t.Fatalf("false positive across uint32 wraparound at step %d: %+v", i, res)
		}
	}

	// 5. Idle pause cannot bank negative lead to hide a subsequent +15% speedhack.
	mon.ObserveAt(5, 1, base)
	afterPause := base.Add(5 * time.Second)
	mon.ObserveAt(5, 301, afterPause) // normal catch-up after 5s pause
	pauseFlagged := false
	for i := uint32(1); i <= 250; i++ {
		at := afterPause.Add(time.Duration(float64(i) / (60.0 * 1.15) * float64(time.Second)))
		if res := mon.ObserveAt(5, 301+i, at); res.Flagged {
			pauseFlagged = true
			break
		}
	}
	if !pauseFlagged {
		t.Fatal("speedhack after idle pause was not flagged")
	}
}

func TestMovementValidatorCatchesNaNBoundsTeleportAndSpeedhack(t *testing.T) {
	now := time.Unix(1000, 0)
	var rubberbands []gameserver.MovementCorrection
	v := gameserver.NewMovementValidator(gameserver.MovementConfig{
		MaxSpeed:            10,
		MaxVelocity:         15,
		MaxTeleportDistance: 5,
		SpeedTolerance:      0.25,
		BurstDuration:       50 * time.Millisecond,
		MinY:                -5,
		MaxY:                20,
		HasVerticalBounds:   true,
		Now:                 func() time.Time { return now },
		OnRubberband: func(c gameserver.MovementCorrection) {
			rubberbands = append(rubberbands, c)
		},
	})

	// Initial valid position establishes baseline.
	if res := v.Check(1, 10, gameserver.Vec3{X: 0, Y: 0, Z: 0}, gameserver.Vec3{}); !res.Allowed {
		t.Fatalf("initial position rejected: %+v", res)
	}

	// Normal step: 100ms at 10 u/s => 1.0 unit allowed.
	now = now.Add(100 * time.Millisecond)
	if res := v.Check(1, 10, gameserver.Vec3{X: 1, Y: 0, Z: 0}, gameserver.Vec3{X: 10}); !res.Allowed {
		t.Fatalf("valid move rejected: %+v", res)
	}

	// NaN position rejected and rubberbands to (1, 0, 0).
	now = now.Add(100 * time.Millisecond)
	res := v.Check(1, 10, gameserver.Vec3{X: math.NaN(), Y: 0}, gameserver.Vec3{})
	if res.Allowed || res.Violation != gameserver.MovementNonFinite || res.Corrected.X != 1 {
		t.Fatalf("NaN move = %+v, want MovementNonFinite correcting to X=1", res)
	}

	// Vertical out-of-bounds rejected.
	now = now.Add(100 * time.Millisecond)
	res = v.Check(1, 10, gameserver.Vec3{X: 1, Y: 25}, gameserver.Vec3{})
	if res.Allowed || res.Violation != gameserver.MovementOutOfBounds {
		t.Fatalf("vertical OOB = %+v, want MovementOutOfBounds", res)
	}

	// Teleport past MaxTeleportDistance rejected.
	now = now.Add(100 * time.Millisecond)
	res = v.Check(1, 10, gameserver.Vec3{X: 50, Y: 0}, gameserver.Vec3{})
	if res.Allowed || res.Violation != gameserver.MovementTeleport || res.Corrected.X != 1 {
		t.Fatalf("teleport = %+v, want MovementTeleport correcting to X=1", res)
	}

	// Sustained speedhack (20 u/s when MaxSpeed=10) caught.
	caughtSpeed := false
	x := 1.0
	for range 5 {
		now = now.Add(100 * time.Millisecond)
		x += 2.0 // 20 u/s
		r := v.Check(1, 10, gameserver.Vec3{X: x, Y: 0}, gameserver.Vec3{X: 10})
		if !r.Allowed && r.Violation == gameserver.MovementSpeed {
			caughtSpeed = true
			break
		}
	}
	if !caughtSpeed {
		t.Fatal("MovementValidator did not catch 2x speedhack")
	}
	if len(rubberbands) < 4 {
		t.Fatalf("OnRubberband invoked %d times, want >= 4", len(rubberbands))
	}
}

func TestMovementValidatorOwnerUpdateIntegration(t *testing.T) {
	now := time.Unix(1000, 0)
	v := gameserver.NewMovementValidator(gameserver.MovementConfig{
		MaxSpeed:            10,
		MaxTeleportDistance: 5,
		Now:                 func() time.Time { return now },
	})

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srv.OnOwnerUpdate = v.OwnerUpdateHandler()

	hero := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0}}, netplay.Owner(2))
	v.SetPosition(hero, gameserver.Vec3{X: 0, Y: 0}, now)
	_ = srv.Step(1)
	cli.Poll()

	// Valid step accepted.
	now = now.Add(100 * time.Millisecond)
	cli.Publish(hero, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 0.9, Y: 0}})
	_ = srv.Step(2)
	if e, _ := srv.Entity(hero); !(math.Abs(float64(e.X)-0.9) <= 1e-4) {
		t.Fatalf("after valid owner update X = %v, want 0.9", e.X)
	}

	// Teleport rejected and authoritative state stays at 0.9.
	now = now.Add(100 * time.Millisecond)
	cli.Publish(hero, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 99, Y: 0}})
	_ = srv.Step(3)
	if e, _ := srv.Entity(hero); !(math.Abs(float64(e.X)-0.9) <= 1e-4) {
		t.Fatalf("after teleport attempt X = %v, want rubberbanded 0.9", e.X)
	}

	// NaN rotation rejected cleanly.
	now = now.Add(100 * time.Millisecond)
	cli.Publish(hero, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 1.0, Y: 0, Rotation: float32(math.NaN())}})
	_ = srv.Step(4)
	if e, _ := srv.Entity(hero); !(math.Abs(float64(e.X)-0.9) <= 1e-4) {
		t.Fatalf("after NaN rotation X = %v, want 0.9", e.X)
	}
}

func TestCooldownValidatorToleratesJitterAndCatchesFireRateHack(t *testing.T) {
	base := time.Unix(1000, 0)
	cv := gameserver.NewCooldownValidator(nil)
	cv.Register("rifle", gameserver.CooldownRule{
		Interval:        100 * time.Millisecond,
		JitterTolerance: 45 * time.Millisecond, // absorbs full ±20ms (40ms peak-to-peak) arrival jitter
	})
	cv.Register("dash", gameserver.CooldownRule{
		Interval:   500 * time.Millisecond,
		MaxCharges: 3,
	})

	// 1. Legitimate firing at nominal 100ms with ±20ms jitter: 50 shots, 0 false positives.
	rng := rand.New(rand.NewPCG(99, 13))
	for i := range 50 {
		jitter := time.Duration((rng.Float64()*2.0 - 1.0) * float64(20*time.Millisecond))
		at := base.Add(time.Duration(i)*100*time.Millisecond + jitter)
		if res := cv.AllowAt(1, "rifle", at); !res.Allowed {
			t.Fatalf("legitimate jittery shot %d rejected: %+v", i, res)
		}
	}

	// 2. Sustained fire-rate hack (+15% faster = 87ms interval) is caught by GCRA despite 25ms jitter tolerance.
	rejected := false
	for i := range 10 {
		at := base.Add(time.Duration(i) * 87 * time.Millisecond)
		res := cv.AllowAt(2, "rifle", at)
		if !res.Allowed {
			rejected = true
			if res.RetryAfter <= 0 {
				t.Fatalf("expected RetryAfter > 0 on rejection, got %+v", res)
			}
			break
		}
	}
	if !rejected {
		t.Fatal("CooldownValidator failed to catch sustained +15% fire-rate hack")
	}

	// 3. Multi-charge burst allows 3 instant uses, rejects the 4th, then allows after 500ms.
	for i := range 3 {
		if res := cv.AllowAt(3, "dash", base); !res.Allowed {
			t.Fatalf("charge %d rejected: %+v", i, res)
		}
	}
	if res := cv.AllowAt(3, "dash", base); res.Allowed {
		t.Fatal("4th instant dash allowed, want rejection")
	}
	if res := cv.AllowAt(3, "dash", base.Add(500*time.Millisecond)); !res.Allowed {
		t.Fatalf("dash after recharge rejected: %+v", res)
	}
}

func TestLagCompensatorRewindsWithinRTTAndRejectsOccludedShots(t *testing.T) {
	base := time.Unix(1000, 0)
	lc := gameserver.NewLagCompensator(gameserver.LagCompensatorConfig{
		Capacity:     32,
		MaxRewind:    250 * time.Millisecond,
		JitterMargin: 20 * time.Millisecond,
	})

	// Target entity 2 moves along X from x=0 at t=0ms to x=10 at t=200ms (50 u/s).
	for i := range 11 {
		at := base.Add(time.Duration(i) * 20 * time.Millisecond)
		x := float64(i)
		lc.Record(at, uint32(i+1), []gameserver.Hitbox{
			{Entity: 1, Center: gameserver.Vec3{X: 0, Y: 0, Z: -10}, HalfExtents: gameserver.Vec3{X: 0.5, Y: 1, Z: 0.5}},
			{Entity: 2, Center: gameserver.Vec3{X: x, Y: 0, Z: 0}, HalfExtents: gameserver.Vec3{X: 0.5, Y: 1, Z: 0.5}},
		})
	}

	now := base.Add(200 * time.Millisecond) // target is currently at x=10

	// 1. Peer 1 has 100ms RTT and shoots at x=5 (where target was at t=100ms, i.e., now - 100ms).
	lc.SetPeerRTT(1, 100*time.Millisecond)
	res := lc.VerifyHitAt(gameserver.HitQuery{
		Peer:        1,
		Shooter:     1,
		Origin:      gameserver.Vec3{X: 5, Y: 0, Z: -10},
		Direction:   gameserver.Vec3{X: 0, Y: 0, Z: 1},
		MaxDistance: 50,
		ShotTime:    now.Add(-100 * time.Millisecond),
	}, now)
	if !res.Hit || res.Occluded || res.Entity != 2 || res.Clamped {
		t.Fatalf("valid rewound hit = %+v, want Hit=true Entity=2 Clamped=false", res)
	}

	// 2. Cheater (peer 2) has 20ms RTT (max rewind = 20ms + 20ms margin = 40ms -> x=8)
	//    but claims a shot from 200ms ago aiming at x=0: clamped to 40ms, so it misses!
	lc.SetPeerRTT(2, 20*time.Millisecond)
	res = lc.VerifyHitAt(gameserver.HitQuery{
		Peer:        2,
		Shooter:     1,
		Origin:      gameserver.Vec3{X: 0, Y: 0, Z: -10},
		Direction:   gameserver.Vec3{X: 0, Y: 0, Z: 1},
		MaxDistance: 50,
		ShotTime:    now.Add(-200 * time.Millisecond),
	}, now)
	if res.Hit || !res.Clamped {
		t.Fatalf("over-rewound shot = %+v, want Hit=false Clamped=true", res)
	}

	// 3. Place an occluding wall at z=-5 in front of the target at z=0: shot is rejected as occluded.
	lc.AddOccluder(gameserver.Occluder{
		Min: gameserver.Vec3{X: -20, Y: -5, Z: -6},
		Max: gameserver.Vec3{X: 20, Y: 5, Z: -4},
	})
	res = lc.VerifyHitAt(gameserver.HitQuery{
		Peer:        1,
		Shooter:     1,
		Origin:      gameserver.Vec3{X: 5, Y: 0, Z: -10},
		Direction:   gameserver.Vec3{X: 0, Y: 0, Z: 1},
		MaxDistance: 50,
		ShotTime:    now.Add(-100 * time.Millisecond),
	}, now)
	if res.Hit || !res.Occluded || res.Entity != 2 {
		t.Fatalf("occluded shot = %+v, want Hit=false Occluded=true Entity=2", res)
	}
	if lc.HasLineOfSight(gameserver.Vec3{X: 5, Y: 0, Z: -10}, gameserver.Vec3{X: 5, Y: 0, Z: 0}) {
		t.Fatal("HasLineOfSight returned true through wall")
	}
	if !lc.HasLineOfSight(gameserver.Vec3{X: 5, Y: 0, Z: -10}, gameserver.Vec3{X: 5, Y: 0, Z: -7}) {
		t.Fatal("HasLineOfSight returned false with clear path before wall")
	}

	// 4. Sphere hitbox works when wall is removed.
	lc.SetOccluders(nil)
	lc.Record(now.Add(20*time.Millisecond), 12, []gameserver.Hitbox{
		{Entity: 9, Center: gameserver.Vec3{X: 0, Y: 0, Z: 5}, Radius: 1.0},
	})
	res = lc.VerifyHitAt(gameserver.HitQuery{
		Peer:        1,
		Origin:      gameserver.Vec3{X: 0, Y: 0, Z: 0},
		Direction:   gameserver.Vec3{X: 0, Y: 0, Z: 1},
		MaxDistance: 20,
		ShotTime:    now.Add(20 * time.Millisecond),
	}, now.Add(20*time.Millisecond))
	if !res.Hit || res.Entity != 9 || !(math.Abs(res.Distance-4.0) <= 1e-6) {
		t.Fatalf("sphere hit = %+v, want Hit=true Entity=9 Distance=4", res)
	}
}

func TestClockSkewMonitorOverflowAndBackwardClock(t *testing.T) {
	base := time.Unix(1000, 0)

	// Huge dtTicks with low TickRate must saturate instead of overflowing int64 negative.
	lowRate := gameserver.NewClockSkewMonitor(gameserver.ClockSkewConfig{
		TickRate:        0.1,
		MaxSkewRatio:    0.05,
		JitterAllowance: 200 * time.Millisecond,
	})
	lowRate.ObserveAt(1, 1, base)
	res := lowRate.ObserveAt(1, 1+math.MaxInt32, base.Add(time.Second))
	if !res.Flagged {
		t.Fatalf("huge tick jump evaded detection due to int64 overflow: %+v", res)
	}

	// A backward timestamp must not shift lastTime backwards and grant free future budget.
	mon := gameserver.NewClockSkewMonitor(gameserver.ClockSkewConfig{
		TickRate:        60,
		MaxSkewRatio:    0.05,
		JitterAllowance: 100 * time.Millisecond,
	})
	mon.ObserveAt(2, 1, base)
	// Backward timestamp (-10s) must not reset lastTime to base-10s.
	mon.ObserveAt(2, 2, base.Add(-10*time.Second))
	// Immediately advancing +20 ticks at base+16ms must flag (would evade if lastTime moved to base-10s).
	if r := mon.ObserveAt(2, 22, base.Add(16*time.Millisecond)); !r.Flagged {
		t.Fatalf("backward timestamp inflated serverDelta and hid tick jump: %+v", r)
	}
}

func TestMovementValidatorNaNConfigCannotBypassSpeedCheck(t *testing.T) {
	now := time.Unix(1000, 0)
	v := gameserver.NewMovementValidator(gameserver.MovementConfig{
		MaxSpeed:       10,
		SpeedTolerance: math.NaN(),
		BurstDuration:  50 * time.Millisecond,
		Now:            func() time.Time { return now },
	})
	v.SetPosition(1, gameserver.Vec3{}, now)
	now = now.Add(100 * time.Millisecond)
	// Moving 5 units in 100ms (50 u/s vs MaxSpeed 10) must be rejected despite NaN SpeedTolerance.
	if res := v.Check(1, 1, gameserver.Vec3{X: 5}, gameserver.Vec3{}); res.Allowed || res.Violation != gameserver.MovementSpeed {
		t.Fatalf("NaN SpeedTolerance bypassed speed check: %+v", res)
	}

	// NaN vertical bound fails closed when HasVerticalBounds is enabled.
	vBounds := gameserver.NewMovementValidator(gameserver.MovementConfig{
		MinY:              math.NaN(),
		MaxY:              10,
		HasVerticalBounds: true,
	})
	if res := vBounds.Validate(1, 2, gameserver.Vec3{Y: 5}, gameserver.Vec3{}, now); res.Allowed || res.Violation != gameserver.MovementOutOfBounds {
		t.Fatalf("NaN MinY failed open: %+v", res)
	}
}

func TestLagCompensatorOverflowAndHugeCoords(t *testing.T) {
	base := time.Unix(1000, 0)
	lc := gameserver.NewLagCompensator(gameserver.LagCompensatorConfig{
		MaxRewind:    250 * time.Millisecond,
		JitterMargin: 50 * time.Millisecond,
	})
	lc.Record(base, 1, []gameserver.Hitbox{
		{Entity: 2, Center: gameserver.Vec3{X: 1e200, Y: 0, Z: 0}, Radius: 1},
	})
	now := base.Add(100 * time.Millisecond)

	// Extreme RTT/RTTVar/interpDelay must saturate to MaxRewind and never wrap targetTime into the future.
	lc.SetPeerLinkStats(1, netplay.LinkStats{
		RTT:    math.MaxInt64 / 2,
		RTTVar: math.MaxInt64 / 2,
	}, math.MaxInt64/2)
	res := lc.VerifyHitAt(gameserver.HitQuery{
		Peer:        1,
		Origin:      gameserver.Vec3{X: 0, Y: 0, Z: 0},
		Direction:   gameserver.Vec3{X: 1, Y: 0, Z: 0},
		MaxDistance: 100,
		ShotTime:    now.Add(-5 * time.Second),
	}, now)
	if res.RewindTime.After(now) || res.RewindAmount > 250*time.Millisecond || res.RewindAmount < 0 {
		t.Fatalf("overflowed rewind bounds: %+v", res)
	}

	// Large finite coordinates (1e200) must not cause rayIntersectSphere to return (NaN, true).
	hugeRes := lc.VerifyHitAt(gameserver.HitQuery{
		Peer:        1,
		Origin:      gameserver.Vec3{X: -1e200, Y: 0, Z: 0},
		Direction:   gameserver.Vec3{X: 1, Y: 0, Z: 0},
		MaxDistance: 1e201,
		ShotTime:    base,
	}, now)
	if hugeRes.Hit || math.IsNaN(hugeRes.Distance) {
		t.Fatalf("rayIntersectSphere returned NaN/false hit on 1e200 coords: %+v", hugeRes)
	}

	// HasLineOfSight with overflowing segment length (1e200) must fail closed (false).
	if lc.HasLineOfSight(gameserver.Vec3{X: -1e200}, gameserver.Vec3{X: 1e200}) {
		t.Fatal("HasLineOfSight returned true on overflowing 1e200 segment")
	}
}
