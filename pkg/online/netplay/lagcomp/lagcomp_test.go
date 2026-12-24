package lagcomp

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLagCompensatorRaycast2DRewindsAndExcludesShooter(t *testing.T) {
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 4})
	l.Record(10, []HitVolume2D{
		{Entity: 1, Shape: physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 1})},
		{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 5, Y: 0, R: 1})},
	}, nil)
	l.Record(11, []HitVolume2D{
		{Entity: 1, Shape: physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 1})},
		{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 7, Y: 0, R: 1})},
	}, nil)
	r, hits := l.Raycast2D(9, 10, 0.5, 1, core.Point{X: -10, Y: 0}, core.Point{X: 10, Y: 0})
	if r.Clamped || r.Tick != 10 || !(math.Abs(float64(r.Alpha)-0.5) <= 1e-6) || len(hits) != 1 || hits[0].Entity != 2 {
		t.Fatalf("rewound 2D ray = %+v, hits=%+v", r, hits)
	}
	// At tick 10.5 the circle center is at X=6, radius 1, so the ray from -10 to 10 enters at X=5 -> T = 15/20 = 0.75.
	if !(math.Abs(float64(hits[0].Hit.T)-0.75) <= 1e-4) {
		t.Fatalf("interpolated hit T = %v, want 0.75", hits[0].Hit.T)
	}
}

func TestLagCompensatorLoopback2DHitscanStrafingTarget(t *testing.T) {
	const (
		tickRate       = 60.0
		step           = time.Second / 60
		serverPeer     = netplay.PeerID(1)
		clientPeer     = netplay.PeerID(2)
		targetRadius   = float32(10.0)
		strafeSpeed    = float32(180.0) // px/s -> 3 px/tick; over ~230 ms round trip + interp the target moves ~41 px (> 2*radius)
		shooterX       = float32(0)
		targetX        = float32(200)
		actionKindByte = byte(0xA1)
	)

	// 100 ms one-way latency (200 ms RTT) with 10 ms jitter.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 100 * time.Millisecond,
		Jitter:  10 * time.Millisecond,
		Seed:    3122,
	})
	srvRouter := netplay.NewRouter(hub.AddPeer(serverPeer))
	cliRouter := netplay.NewRouter(hub.AddPeer(clientPeer))

	sw := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	cw := netplay.NewClientWorld(cliRouter.Sub(netplay.KindReplication), serverPeer)
	cw.SetTickRate(tickRate)

	srvActions := srvRouter.Sub(netplay.MessageID(16))
	cliActions := cliRouter.Sub(netplay.MessageID(16))

	shooterID := sw.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: shooterX, Y: 0},
	})
	targetID := sw.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 2, X: targetX, Y: 0, VY: strafeSpeed},
	})

	// 32 ticks at 60 Hz (~533 ms) easily spans 200 ms RTT + adaptive interpolation delay.
	history := NewLagCompensator(LagCompensationConfig{
		MaxTicks:  32,
		MaxWindow: 400 * time.Millisecond,
		TickRate:  tickRate,
	})

	type shotPacket struct {
		viewTick  uint32
		viewAlpha float32
		aimY      float32
	}
	encodeShot := func(s shotPacket) []byte {
		buf := make([]byte, 1+4+4+4)
		buf[0] = actionKindByte
		binary.LittleEndian.PutUint32(buf[1:5], s.viewTick)
		binary.LittleEndian.PutUint32(buf[5:9], math.Float32bits(s.viewAlpha))
		binary.LittleEndian.PutUint32(buf[9:13], math.Float32bits(s.aimY))
		return buf
	}
	decodeShot := func(b []byte) (shotPacket, bool) {
		if len(b) != 13 || b[0] != actionKindByte {
			return shotPacket{}, false
		}
		return shotPacket{
			viewTick:  binary.LittleEndian.Uint32(b[1:5]),
			viewAlpha: math.Float32frombits(binary.LittleEndian.Uint32(b[5:9])),
			aimY:      math.Float32frombits(binary.LittleEndian.Uint32(b[9:13])),
		}, true
	}

	renderOpts := netplay.RenderTickOptions{MinDelay: 2, MaxDelay: 10, JitterMultiplier: 2}
	var currentTargetY float32
	var hitsBuf []LagHit2D
	shotsSent := 0
	compensatedHits := 0
	uncompensatedHits := 0
	clampedCount := 0

	for tick := uint32(1); tick <= 160; tick++ {
		// Server advances strafing target and steps authoritative world.
		currentTargetY = strafeSpeed * float32(tick) / float32(tickRate)
		sw.Update(targetID, netplay.EntityState{
			ComponentState: netplay.ComponentState{Kind: 2, X: targetX, Y: currentTargetY, VY: strafeSpeed},
		})
		if err := sw.Step(tick); err != nil {
			t.Fatalf("Step(%d): %v", tick, err)
		}
		history.Record(tick, []HitVolume2D{
			{Entity: shooterID, Shape: physics.CircleShape(physics.Circle{X: shooterX, Y: 0, R: targetRadius})},
			{Entity: targetID, Shape: physics.CircleShape(physics.Circle{X: targetX, Y: currentTargetY, R: targetRadius})},
		}, nil)

		// Server updates peer's rewind limit from measured transport RTT + interpolation delay budget.
		if st, ok := sw.PeerLinkStats(clientPeer); ok {
			interpBudget := time.Duration(renderOpts.MaxDelay / tickRate * float64(time.Second))
			history.SetPeerRewindFromLink(clientPeer, st, interpBudget)
		}

		// Server processes arriving client shots.
		srvRouter.Poll()
		for {
			pkt, ok := srvActions.Recv()
			if !ok {
				break
			}
			shot, ok := decodeShot(pkt.Payload)
			if !ok {
				continue
			}
			from := core.Point{X: core.Points(shooterX), Y: core.Points(shot.aimY)}
			to := core.Point{X: core.Points(targetX + 50), Y: core.Points(shot.aimY)}

			// 1) With lag compensation at the client's rendered tick and alpha.
			hitsBuf = hitsBuf[:0]
			rewind, hits := history.Raycast2DInto(hitsBuf, pkt.From, shot.viewTick, shot.viewAlpha, shooterID, from, to)
			hitsBuf = hits
			if rewind.Clamped {
				clampedCount++
			}
			if len(hits) == 1 && hits[0].Entity == targetID {
				compensatedHits++
			}

			// 2) Same shot without lag compensation (against server's current authoritative pose).
			curShape := physics.CircleShape(physics.Circle{X: targetX, Y: currentTargetY, R: targetRadius})
			if _, hitNow := physics.RaycastShape(from, to, curShape); hitNow {
				uncompensatedHits++
			}
		}

		hub.Advance(step)
		cliRouter.Poll()
		cw.Poll()

		// Once clock and interpolation buffer have stabilized, fire 10 shots at the interpolated target under the crosshair.
		if tick >= 60 && tick <= 105 && tick%5 == 0 {
			rt := cw.RenderTick(renderOpts)
			viewTick, viewAlpha, ok := cw.RenderView(rt)
			if !ok {
				t.Fatalf("tick %d: RenderView returned ok=false", tick)
			}
			ents := cw.Interpolate(rt)
			var seenY float32
			foundTarget := false
			for _, e := range ents {
				if e.ID == targetID {
					seenY = e.Y
					foundTarget = true
					break
				}
			}
			if !foundTarget {
				t.Fatalf("tick %d: target not found in client Interpolate", tick)
			}
			if err := cliActions.Send(serverPeer, netplay.ChannelReliableOrdered, encodeShot(shotPacket{
				viewTick:  viewTick,
				viewAlpha: viewAlpha,
				aimY:      seenY,
			})); err != nil {
				t.Fatalf("tick %d: send shot: %v", tick, err)
			}
			shotsSent++
		}
	}

	if shotsSent != 10 {
		t.Fatalf("shotsSent = %d, want 10", shotsSent)
	}
	if clampedCount != 0 {
		t.Fatalf("clampedCount = %d, want 0 for honest client within RTT + interp window", clampedCount)
	}
	if compensatedHits != shotsSent {
		t.Fatalf("compensatedHits = %d/%d, want all shots to hit under 100ms latency + jitter", compensatedHits, shotsSent)
	}
	if uncompensatedHits != 0 {
		t.Fatalf("uncompensatedHits = %d/%d, want 0 misses without lag compensation", uncompensatedHits, shotsSent)
	}
}

func TestLagCompensatorLoopback3DHitscanAndMelee(t *testing.T) {
	const (
		tickRate     = 60.0
		step         = time.Second / 60
		serverPeer   = netplay.PeerID(1)
		clientPeer   = netplay.PeerID(2)
		targetRadius = float32(0.5)
		strafeSpeed  = float32(8.0) // units/sec -> ~2.0 units displaced over round trip + interp (> 2*radius)
		targetZ      = float32(10.0)
	)

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency: 100 * time.Millisecond,
		Jitter:  10 * time.Millisecond,
		Seed:    77,
	})
	srvRouter := netplay.NewRouter(hub.AddPeer(serverPeer))
	cliRouter := netplay.NewRouter(hub.AddPeer(clientPeer))

	sw := netplay.NewServerWorld(srvRouter.Sub(netplay.KindReplication))
	cw := netplay.NewClientWorld(cliRouter.Sub(netplay.KindReplication), serverPeer)
	cw.SetTickRate(tickRate)

	srvActions := srvRouter.Sub(netplay.MessageID(16))
	cliActions := cliRouter.Sub(netplay.MessageID(16))

	shooterID := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}})
	targetID := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: 0, VX: strafeSpeed}})

	history := NewLagCompensator(LagCompensationConfig{
		MaxTicks:  32,
		MaxWindow: 400 * time.Millisecond,
		TickRate:  tickRate,
	})

	renderOpts := netplay.RenderTickOptions{MinDelay: 2, MaxDelay: 10, JitterMultiplier: 2}
	var currentX float32
	var rayHitsBuf []LagHit3D
	var castHitsBuf []LagShapeCast3D
	var overlapHitsBuf []LagOverlap3D

	rayCompHits, rayRawHits := 0, 0
	sphereCompHits, sphereRawHits := 0, 0
	meleeCompHits, meleeRawHits := 0, 0
	actionsSent, actionsProcessed := 0, 0

	for tick := uint32(1); tick <= 150; tick++ {
		currentX = strafeSpeed * float32(tick) / float32(tickRate)
		sw.Update(targetID, netplay.EntityState{
			ComponentState: netplay.ComponentState{Kind: 2, X: currentX, VX: strafeSpeed},
		})
		_ = sw.Step(tick)

		targetShape := physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{X: currentX, Y: 1, Z: targetZ}, targetRadius, 2.0))
		shooterShape := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 0, Y: 1, Z: 0}, Radius: 0.5})
		history.Record(tick, nil, []HitVolume3D{
			{Entity: shooterID, Shape: shooterShape},
			{Entity: targetID, Shape: targetShape},
		})

		if st, ok := sw.PeerLinkStats(clientPeer); ok {
			history.SetPeerRewindFromLink(clientPeer, st, time.Duration(renderOpts.MaxDelay/tickRate*float64(time.Second)))
		}

		srvRouter.Poll()
		for {
			pkt, ok := srvActions.Recv()
			if !ok {
				break
			}
			viewTick := binary.LittleEndian.Uint32(pkt.Payload[0:4])
			viewAlpha := math.Float32frombits(binary.LittleEndian.Uint32(pkt.Payload[4:8]))
			seenX := math.Float32frombits(binary.LittleEndian.Uint32(pkt.Payload[8:12]))

			view := history.Rewind(pkt.From, viewTick, viewAlpha)
			if view.Rewind().Clamped {
				t.Fatalf("tick %d: unexpected clamp %+v", tick, view.Rewind())
			}

			// 1) 3D hitscan ray aimed directly at seenX.
			ray := physics3d.Ray{
				Origin:  physics3d.Vec3{X: seenX, Y: 1, Z: 0},
				Dir:     physics3d.Vec3{Z: 1},
				MaxDist: 20,
			}
			rayHitsBuf = view.Raycast3DInto(rayHitsBuf[:0], shooterID, ray)
			if len(rayHitsBuf) == 1 && rayHitsBuf[0].Entity == targetID {
				rayCompHits++
			}
			if _, ok := physics3d.RaycastShape(ray, targetShape); ok {
				rayRawHits++
			}

			// 2) 3D melee sphere cast swept into the target's seen position.
			castHitsBuf = view.SphereCast3DInto(castHitsBuf[:0], shooterID, physics3d.Vec3{X: seenX, Y: 1, Z: targetZ - 2.0}, 0.3, physics3d.Vec3{Z: 3.0})
			if len(castHitsBuf) == 1 && castHitsBuf[0].Entity == targetID {
				sphereCompHits++
			}
			if _, ok := physics3d.ShapeCastShape(physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: seenX, Y: 1, Z: targetZ - 2.0}, Radius: 0.3}), physics3d.Vec3{Z: 3.0}, targetShape); ok {
				sphereRawHits++
			}

			// 3) 3D melee overlap volume placed at the target's seen position.
			meleeBox := physics3d.BoxShape(physics3d.Box{
				Center:      physics3d.Vec3{X: seenX, Y: 1, Z: targetZ},
				HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.5, Z: 0.4},
			})
			overlapHitsBuf = view.Overlap3DInto(overlapHitsBuf[:0], shooterID, meleeBox)
			if len(overlapHitsBuf) == 1 && overlapHitsBuf[0].Entity == targetID {
				meleeCompHits++
			}
			if c := physics3d.TestShapes(meleeBox, targetShape); c.Hit {
				meleeRawHits++
			}
			actionsProcessed++
		}

		hub.Advance(step)
		cliRouter.Poll()
		cw.Poll()

		if tick >= 65 && tick <= 100 && tick%7 == 0 {
			rt := cw.RenderTick(renderOpts)
			viewTick, viewAlpha, ok := cw.RenderView(rt)
			if !ok {
				t.Fatalf("tick %d: RenderView ok=false", tick)
			}
			var seenX float32
			for _, e := range cw.Interpolate(rt) {
				if e.ID == targetID {
					seenX = e.X
				}
			}
			buf := make([]byte, 12)
			binary.LittleEndian.PutUint32(buf[0:4], viewTick)
			binary.LittleEndian.PutUint32(buf[4:8], math.Float32bits(viewAlpha))
			binary.LittleEndian.PutUint32(buf[8:12], math.Float32bits(seenX))
			if err := cliActions.Send(serverPeer, netplay.ChannelReliableOrdered, buf); err != nil {
				t.Fatalf("send 3D action: %v", err)
			}
			actionsSent++
		}
	}

	if actionsSent != 5 || actionsProcessed != actionsSent {
		t.Fatalf("actionsSent=%d actionsProcessed=%d, want 5/5", actionsSent, actionsProcessed)
	}
	if rayCompHits != actionsProcessed || sphereCompHits != actionsProcessed || meleeCompHits != actionsProcessed {
		t.Fatalf("compensated hits ray=%d sphere=%d melee=%d, want all %d", rayCompHits, sphereCompHits, meleeCompHits, actionsProcessed)
	}
	if rayRawHits != 0 || sphereRawHits != 0 || meleeRawHits != 0 {
		t.Fatalf("uncompensated hits ray=%d sphere=%d melee=%d, want all 0", rayRawHits, sphereRawHits, meleeRawHits)
	}
}

func TestLagCompensatorClampsPeerHistoryWindowFutureAndAlpha(t *testing.T) {
	// 1) Ring capacity + explicit peer limit.
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 3})
	for tick := uint32(1); tick <= 5; tick++ {
		l.Record(tick, []HitVolume2D{{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: float32(tick), R: 1})}}, nil)
	}
	l.SetPeerMaxRewind(7, 1)
	if lim, ok := l.PeerMaxRewind(7); !ok || lim != 1 {
		t.Fatalf("PeerMaxRewind(7) = (%d, %v), want (1, true)", lim, ok)
	}
	r, hits := l.Raycast2D(7, 1, 0.8, 0, core.Point{X: 0, Y: 0}, core.Point{X: 10, Y: 0})
	if !r.Clamped || r.RequestedTick != 1 || r.RequestedAlpha != 0.8 || r.Tick != 4 || r.Alpha != 0 || len(hits) == 0 {
		t.Fatalf("peer-clamped rewind = %+v, hits=%v", r, hits)
	}

	// Removing peer falls back to ring oldest tick (3).
	l.RemovePeer(7)
	if _, ok := l.PeerMaxRewind(7); ok {
		t.Fatal("expected PeerMaxRewind(7) removed")
	}
	r, _ = l.Raycast2D(7, 1, 0.4, 0, core.Point{X: 0, Y: 0}, core.Point{X: 10, Y: 0})
	if !r.Clamped || r.Tick != 3 || r.Alpha != 0 {
		t.Fatalf("ring-clamped rewind = %+v, want Tick=3 Alpha=0 Clamped=true", r)
	}

	// Future tick and latest + alpha > 0 clamp to (latest=5, alpha=0).
	r = l.Rewind(7, 9, 0.3).Rewind()
	if !r.Clamped || r.Tick != 5 || r.Alpha != 0 {
		t.Fatalf("future rewind = %+v, want Tick=5 Alpha=0 Clamped=true", r)
	}
	r = l.Rewind(7, 5, 0.25).Rewind()
	if !r.Clamped || r.Tick != 5 || r.Alpha != 0 {
		t.Fatalf("past-latest alpha rewind = %+v, want Tick=5 Alpha=0 Clamped=true", r)
	}

	// Non-finite and out-of-range alpha are clamped and reported.
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -0.25, 1.5} {
		r = l.Rewind(7, 4, bad).Rewind()
		if !r.Clamped || !(r.Alpha >= 0) || !(r.Alpha < 1) {
			t.Fatalf("bad alpha %v produced %+v, want Clamped=true and Alpha in [0,1)", bad, r)
		}
	}

	// 2) Wall-clock MaxWindow (250 ms at 60 Hz = 15 ticks) clamps even when MaxTicks is larger (64).
	w := NewLagCompensator(LagCompensationConfig{
		MaxTicks:  64,
		MaxWindow: 250 * time.Millisecond,
		TickRate:  60,
	})
	if w.MaxWindow() != 250*time.Millisecond || w.TickRate() != 60 {
		t.Fatalf("MaxWindow=%v TickRate=%v", w.MaxWindow(), w.TickRate())
	}
	for tick := uint32(1); tick <= 40; tick++ {
		w.Record(tick, []HitVolume2D{{Entity: 1, Shape: physics.CircleShape(physics.Circle{X: float32(tick), R: 1})}}, nil)
	}
	// Latest is 40; 250 ms at 60 Hz allows rewinding at most 15 ticks (to tick 25).
	r = w.Rewind(1, 10, 0.5).Rewind()
	if !r.Clamped || r.Tick != 25 || r.Alpha != 0 {
		t.Fatalf("MaxWindow clamped rewind = %+v, want Tick=25 Alpha=0 Clamped=true", r)
	}
	// Tick 25 exact is allowed without clamping.
	r = w.Rewind(1, 25, 0).Rewind()
	if r.Clamped || r.Tick != 25 {
		t.Fatalf("boundary rewind = %+v, want Tick=25 Clamped=false", r)
	}

	// 3) SetPeerRewindFromLink clamps to RTT + 4*RTTVar + interpDelay (and caps at MaxWindow).
	capTicks := w.SetPeerRewindFromLink(2, netplay.LinkStats{
		RTT:    100 * time.Millisecond, // 6 ticks
		RTTVar: 0,
	}, 50*time.Millisecond) // 3 ticks -> total 9 ticks
	if capTicks != 9 {
		t.Fatalf("SetPeerRewindFromLink = %d, want 9", capTicks)
	}
	r = w.Rewind(2, 25, 0).Rewind()
	if !r.Clamped || r.Tick != 31 || r.Alpha != 0 {
		t.Fatalf("link-bounded rewind = %+v, want Tick=31 Clamped=true", r)
	}
	// Huge RTT is still capped by MaxWindow (15 ticks).
	hugeCap := w.SetPeerRewindFromLink(3, netplay.LinkStats{RTT: 5 * time.Second}, time.Second)
	if hugeCap != 15 {
		t.Fatalf("huge RTT cap = %d, want 15 (MaxWindow)", hugeCap)
	}
	// Zero / negative link stats still set at least 1 tick (never accidentally uncap).
	zeroCap := w.SetPeerRewindFromLink(4, netplay.LinkStats{RTT: -10 * time.Millisecond}, -5*time.Millisecond)
	if zeroCap != 1 {
		t.Fatalf("zero/negative link stats cap = %d, want 1", zeroCap)
	}

	// 4) DefaultMaxWindow derived when TickRate is set without MaxTicks or MaxWindow.
	d := NewLagCompensator(LagCompensationConfig{TickRate: 60})
	if d.MaxWindow() != DefaultMaxWindow || d.MaxTicks() != 16 {
		t.Fatalf("TickRate-only config: MaxWindow=%v MaxTicks=%d, want 250ms and 16", d.MaxWindow(), d.MaxTicks())
	}
}

func TestLagCompensatorWraparoundGapsAndRingOperations(t *testing.T) {
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 4})
	start := uint32(math.MaxUint32 - 1) // 0xFFFFFFFE, 0xFFFFFFFF, 0, 1, 2
	for i := uint32(0); i < 5; i++ {
		tick := start + i
		l.Record(tick, []HitVolume2D{{Entity: 1, Shape: physics.CircleShape(physics.Circle{X: float32(i * 10), R: 1})}}, nil)
	}
	if l.Len() != 4 {
		t.Fatalf("Len() = %d, want 4", l.Len())
	}
	oldest, latest, ok := l.TickRange()
	if !ok || oldest != math.MaxUint32 || latest != 2 {
		t.Fatalf("TickRange() = (%d, %d, %v), want (%d, 2, true)", oldest, latest, ok, uint32(math.MaxUint32))
	}

	// Query across the 0xFFFFFFFF -> 0 boundary at alpha=0.5 (midpoint between X=10 and X=20 -> X=15).
	view := l.Rewind(1, math.MaxUint32, 0.5)
	if view.Rewind().Clamped || view.Rewind().Tick != math.MaxUint32 {
		t.Fatalf("wraparound rewind = %+v", view.Rewind())
	}
	vols := view.Volumes2DInto(nil, 0)
	if len(vols) != 1 || !(math.Abs(float64(vols[0].Shape.Circle.X)-15.0) <= 1e-4) {
		t.Fatalf("wraparound volume = %+v, want X=15", vols)
	}

	// Tick older than full ring is ignored.
	l.Record(start, []HitVolume2D{{Entity: 99, Shape: physics.CircleShape(physics.Circle{X: 999, R: 1})}}, nil)
	if o2, _, _ := l.TickRange(); o2 != math.MaxUint32 {
		t.Fatalf("old tick corrupted ring oldest=%d", o2)
	}

	// Tick gap interpolation: record ticks 10 and 12 (skipping 11), query at 11.0 and 10.5.
	l.Clear()
	if l.Len() != 0 {
		t.Fatalf("Len() after Clear = %d, want 0", l.Len())
	}
	l.Record(10, []HitVolume2D{{Entity: 5, Shape: physics.CircleShape(physics.Circle{X: 0, R: 1})}}, nil)
	l.Record(12, []HitVolume2D{{Entity: 5, Shape: physics.CircleShape(physics.Circle{X: 20, R: 1})}}, nil)

	vMid := l.Rewind(1, 11, 0)
	midVols := vMid.Volumes2DInto(nil, 0)
	if vMid.Rewind().Clamped || len(midVols) != 1 || !(math.Abs(float64(midVols[0].Shape.Circle.X)-10.0) <= 1e-4) {
		t.Fatalf("gap tick 11.0 volume = %+v (rewind=%+v), want X=10", midVols, vMid.Rewind())
	}
	vQuarter := l.Rewind(1, 10, 0.5)
	qVols := vQuarter.Volumes2DInto(nil, 0)
	if vQuarter.Rewind().Clamped || len(qVols) != 1 || !(math.Abs(float64(qVols[0].Shape.Circle.X)-5.0) <= 1e-4) {
		t.Fatalf("gap tick 10.5 volume = %+v (rewind=%+v), want X=5", qVols, vQuarter.Rewind())
	}

	// Out-of-order insertion fills tick 11 cleanly.
	l.Record(11, []HitVolume2D{{Entity: 5, Shape: physics.CircleShape(physics.Circle{X: 8, R: 1})}}, nil)
	vFilled := l.Rewind(1, 11, 0).Volumes2DInto(nil, 0)
	if len(vFilled) != 1 || !(math.Abs(float64(vFilled[0].Shape.Circle.X)-8.0) <= 1e-4) {
		t.Fatalf("filled tick 11 volume = %+v, want X=8", vFilled)
	}

	// Re-recording tick 11 replaces it in place.
	l.Record(11, []HitVolume2D{{Entity: 5, Shape: physics.CircleShape(physics.Circle{X: 9, R: 1})}}, nil)
	vReplaced := l.Rewind(1, 11, 0).Volumes2DInto(nil, 0)
	if len(vReplaced) != 1 || !(math.Abs(float64(vReplaced[0].Shape.Circle.X)-9.0) <= 1e-4) {
		t.Fatalf("replaced tick 11 volume = %+v, want X=9", vReplaced)
	}

	// SetMaxTicks shrinks and drops oldest immediately.
	l.SetMaxTicks(2)
	o3, l3, ok3 := l.TickRange()
	if !ok3 || l.Len() != 2 || o3 != 11 || l3 != 12 {
		t.Fatalf("after SetMaxTicks(2): len=%d range=(%d,%d,%v), want len=2 range=(11,12,true)", l.Len(), o3, l3, ok3)
	}
}

func TestLagCompensator2DShapesShapeCastOverlapAndMultiHitbox(t *testing.T) {
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 4})
	polyA := physics.NewBoxPolygon(10, 0, 2, 2, 0)
	polyB := physics.NewBoxPolygon(14, 0, 2, 2, 0)
	chainA := physics.ChainShape([]core.Point{{X: 20, Y: -2}, {X: 20, Y: 2}}, false)
	chainB := physics.ChainShape([]core.Point{{X: 24, Y: -2}, {X: 24, Y: 2}}, false)

	// Unsorted input order plus multi-hitbox entity (Entity 2 has two volumes: head + torso).
	l.Record(1, []HitVolume2D{
		{Entity: 6, Shape: chainA},
		{Entity: 5, Shape: physics.SegmentShape(physics.Segment{X1: 16, Y1: -2, X2: 16, Y2: 2})},
		{Entity: 4, Shape: physics.CapsuleShape(physics.Capsule{X1: 12, Y1: -1, X2: 12, Y2: 1, R: 0.5})},
		{Entity: 3, Shape: physics.PolygonShape(polyA)},
		{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 4, Y: 0, R: 1})},
		{Entity: 2, Shape: physics.BoxShape(physics.Box{X: 3, Y: 2, W: 2, H: 2})},
		{Entity: 1, Shape: physics.BoxShape(physics.Box{X: -1, Y: -1, W: 2, H: 2})},
	}, nil)
	l.Record(2, []HitVolume2D{
		{Entity: 1, Shape: physics.BoxShape(physics.Box{X: -1, Y: -1, W: 2, H: 2})},
		{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 6, Y: 0, R: 1})},
		{Entity: 2, Shape: physics.BoxShape(physics.Box{X: 5, Y: 2, W: 2, H: 2})},
		{Entity: 3, Shape: physics.PolygonShape(polyB)},
		{Entity: 4, Shape: physics.CapsuleShape(physics.Capsule{X1: 14, Y1: -1, X2: 14, Y2: 1, R: 0.5})},
		{Entity: 5, Shape: physics.SegmentShape(physics.Segment{X1: 18, Y1: -2, X2: 18, Y2: 2})},
		{Entity: 6, Shape: chainB},
	}, nil)

	// Ray along Y=0 at tick 1.5 hits entities 2 (circle at X=5), 3 (poly at X=12), 4 (capsule at X=13), 5 (segment at X=17), 6 (chain at X=22), excluding shooter 1.
	r, hits := l.Raycast2D(1, 1, 0.5, 1, core.Point{X: 0, Y: 0}, core.Point{X: 30, Y: 0})
	if r.Clamped || len(hits) != 5 {
		t.Fatalf("2D multi-shape raycast: rewind=%+v len=%d hits=%+v", r, len(hits), hits)
	}
	wantOrder := []EntityID{2, 3, 4, 5, 6}
	for i, want := range wantOrder {
		if hits[i].Entity != want {
			t.Fatalf("hit[%d].Entity = %d, want %d (hits=%+v)", i, hits[i].Entity, want, hits)
		}
	}

	// Verify multi-hitbox entity's second volume (box at Y=2..4, X=4..6 at tick 1.5) also interpolated independently.
	_, torsoHits := l.Raycast2D(1, 1, 0.5, 1, core.Point{X: 0, Y: 3}, core.Point{X: 10, Y: 3})
	if len(torsoHits) != 1 || torsoHits[0].Entity != 2 || !(math.Abs(float64(torsoHits[0].Hit.T)-0.4) <= 1e-4) {
		t.Fatalf("multi-hitbox torso ray = %+v, want Entity=2 T=0.4", torsoHits)
	}

	// ShapeCast2D sweeps a circle (R=1 from X=0 by dx=10, reaching X=11) into Entity 2's
	// interpolated circle (center X=5, R=1 -> Fraction=0.3) and touches Entity 3's
	// interpolated box polygon (center X=12, W=2, left edge X=11 -> Fraction=1.0) at tick 1.5.
	_, scHits := l.ShapeCast2D(1, 1, 0.5, 1, physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 1}), 10, 0)
	if len(scHits) != 2 ||
		scHits[0].Entity != 2 || !(math.Abs(float64(scHits[0].Hit.Fraction)-0.3) <= 1e-4) ||
		scHits[1].Entity != 3 || !(math.Abs(float64(scHits[1].Hit.Fraction)-1.0) <= 1e-4) {
		t.Fatalf("ShapeCast2D = %+v, want [Entity=2 Fraction=0.3, Entity=3 Fraction=1.0]", scHits)
	}

	// Overlap2D melee swing hits interpolated Entity 2 (X=5, R=1).
	_, ovHits := l.Overlap2D(1, 1, 0.5, 1, physics.CircleShape(physics.Circle{X: 5.5, Y: 0, R: 1}))
	if len(ovHits) != 1 || ovHits[0].Entity != 2 || !ovHits[0].Contact.Hit {
		t.Fatalf("Overlap2D = %+v, want Entity=2 Hit=true", ovHits)
	}
}

func TestLagCompensator3DShapesOBBSlerpAndQueries(t *testing.T) {
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 4})

	// Rotated OBB (long thin slab along X at tick 1, rotated 90 deg around Y to align with Z at tick 2 -> 45 deg at tick 1.5).
	rot0 := physics3d.QuatIdentity()
	rot90 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/2))
	obbA := physics3d.Shape{
		Kind: physics3d.ShapeBox,
		Box:  physics3d.Box{Center: physics3d.Vec3{X: 0, Y: 0, Z: 0}, HalfExtents: physics3d.Vec3{X: 2, Y: 0.5, Z: 0.2}},
		Rot:  rot0,
	}
	obbB := physics3d.Shape{
		Kind: physics3d.ShapeBox,
		Box:  physics3d.Box{Center: physics3d.Vec3{X: 0, Y: 0, Z: 0}, HalfExtents: physics3d.Vec3{X: 2, Y: 0.5, Z: 0.2}},
		Rot:  rot90,
	}

	hullPts := []physics3d.Vec3{
		{X: -0.5, Y: -0.5, Z: -0.5}, {X: 0.5, Y: -0.5, Z: -0.5},
		{X: -0.5, Y: 0.5, Z: -0.5}, {X: 0.5, Y: 0.5, Z: -0.5},
		{X: -0.5, Y: -0.5, Z: 0.5}, {X: 0.5, Y: -0.5, Z: 0.5},
		{X: -0.5, Y: 0.5, Z: 0.5}, {X: 0.5, Y: 0.5, Z: 0.5},
	}
	hullA, err := physics3d.NewConvexHull(hullPts, 0)
	if err != nil {
		t.Fatalf("NewConvexHull failed: %v", err)
	}
	hullA = hullA.Translated(physics3d.Vec3{X: 12})
	hullB := hullA.Translated(physics3d.Vec3{X: 2})

	compA := physics3d.CompoundShape(physics3d.CompoundChild{
		Offset: physics3d.Vec3{X: 16},
		Shape:  physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}),
	})
	compB := physics3d.CompoundShape(physics3d.CompoundChild{
		Offset: physics3d.Vec3{X: 18},
		Shape:  physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}),
	})

	l.Record(1, nil, []HitVolume3D{
		{Entity: 1, Shape: obbA},
		{Entity: 2, Shape: physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 4}, Radius: 0.5})},
		{Entity: 3, Shape: physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{X: 7}, 0.5, 2.0))},
		{Entity: 4, Shape: physics3d.CylinderShape(physics3d.Cylinder{A: physics3d.Vec3{X: 9, Y: -1}, B: physics3d.Vec3{X: 9, Y: 1}, Radius: 0.5})},
		{Entity: 5, Shape: physics3d.ConvexHullShape(hullA)},
		{Entity: 6, Shape: compA},
	})
	l.Record(2, nil, []HitVolume3D{
		{Entity: 1, Shape: obbB},
		{Entity: 2, Shape: physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 6}, Radius: 0.5})},
		{Entity: 3, Shape: physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{X: 9}, 0.5, 2.0))},
		{Entity: 4, Shape: physics3d.CylinderShape(physics3d.Cylinder{A: physics3d.Vec3{X: 11, Y: -1}, B: physics3d.Vec3{X: 11, Y: 1}, Radius: 0.5})},
		{Entity: 5, Shape: physics3d.ConvexHullShape(hullB)},
		{Entity: 6, Shape: compB},
	})

	// At tick 1.5 the OBB is rotated 45 deg in XZ, so a point at (1.0, 0, -1.0) lies directly inside it!
	// Without Slerp (if it stayed at 0 deg), (1.0, 0, -1.0) would miss because HalfExtents.Z == 0.2.
	_, obbOv := l.Overlap3D(1, 1, 0.5, 99, physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 1.0, Y: 0, Z: -1.0}, Radius: 0.1}))
	if len(obbOv) != 1 || obbOv[0].Entity != 1 {
		t.Fatalf("OBB slerped overlap = %+v, want hit on Entity 1 at 45 deg", obbOv)
	}

	// Raycast3D along +X excluding entity 1 hits sphere(2), capsule(3), cylinder(4), hull(5), compound(6) in order.
	r, hits := l.Raycast3D(1, 1, 0.5, 1, physics3d.Ray{Origin: physics3d.Vec3{X: 2}, Dir: physics3d.Vec3{X: 1}, MaxDist: 25})
	if r.Clamped || len(hits) != 5 {
		t.Fatalf("3D multi-shape raycast: rewind=%+v len=%d hits=%+v", r, len(hits), hits)
	}
	for i, want := range []EntityID{2, 3, 4, 5, 6} {
		if hits[i].Entity != want {
			t.Fatalf("3D hit[%d].Entity = %d, want %d", i, hits[i].Entity, want)
		}
	}

	// ShapeCast3D & SphereCast3D hit interpolated sphere at X=5 (radius 0.5) when sweeping from X=2 with radius 0.5 -> distance 2.0 along delta=6.0 -> T=2/6=1/3.
	_, scHits := l.SphereCast3D(1, 1, 0.5, 1, physics3d.Vec3{X: 2}, 0.5, physics3d.Vec3{X: 6})
	if len(scHits) == 0 || scHits[0].Entity != 2 || !(math.Abs(float64(scHits[0].Hit.T)-(1.0/3.0)) <= 1e-3) {
		t.Fatalf("SphereCast3D = %+v, want Entity=2 T=0.333", scHits)
	}

	_, boxCastHits := l.ShapeCast3D(1, 1, 0.5, 1, physics3d.BoxShape(physics3d.Box{
		Center:      physics3d.Vec3{X: 2},
		HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
	}), physics3d.Vec3{X: 6})
	if len(boxCastHits) == 0 || boxCastHits[0].Entity != 2 {
		t.Fatalf("ShapeCast3D = %+v, want first hit Entity=2", boxCastHits)
	}

	// Volumes3DInto returns interpolated debug volumes excluding shooter.
	vols := l.Rewind(1, 1, 0.5).Volumes3DInto(nil, 1)
	if len(vols) != 5 || vols[0].Entity != 2 || !(math.Abs(float64(vols[0].Shape.Sphere.Center.X)-5.0) <= 1e-4) {
		t.Fatalf("Volumes3DInto = %+v, want 5 volumes starting with Entity 2 at X=5", vols)
	}
}

func TestLagCompensator3DTaperedShapesInterpolateAndQuery(t *testing.T) {
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 4})

	// A tapered limb swinging 90 degrees about the origin, from +Y at tick 1 to +X at tick 2, and a cone that grows and moves.
	limbA := physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{B: physics3d.Vec3{Y: 2}, RadiusA: 0.3, RadiusB: 0.15})
	limbB := physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{B: physics3d.Vec3{X: 2}, RadiusA: 0.3, RadiusB: 0.15})
	coneA := physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{X: 10}, 0.5, 1))
	coneB := physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{X: 12}, 1.5, 3))
	target := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 20}, Radius: 0.5})
	l.Record(1, nil, []HitVolume3D{{Entity: 1, Shape: limbA}, {Entity: 2, Shape: coneA}, {Entity: 3, Shape: target}})
	l.Record(2, nil, []HitVolume3D{{Entity: 1, Shape: limbB}, {Entity: 2, Shape: coneB}, {Entity: 3, Shape: target}})

	vols := l.Rewind(1, 1, 0.5).Volumes3DInto(nil, 0)
	if len(vols) != 3 {
		t.Fatalf("Volumes3DInto = %+v, want 3 volumes", vols)
	}
	limb := vols[0].Shape.TaperedCapsule
	if vols[0].Shape.Kind != physics3d.ShapeTaperedCapsule || !(math.Abs(float64(limb.B.X-1)) <= 1e-5) || !(math.Abs(float64(limb.B.Y-1)) <= 1e-5) {
		t.Fatalf("rewound limb = %+v, want tip at (1, 1, 0)", vols[0].Shape)
	}
	cone := vols[1].Shape.TaperedCylinder
	if vols[1].Shape.Kind != physics3d.ShapeTaperedCylinder || !(math.Abs(float64(cone.RadiusA-1)) <= 1e-5) || cone.RadiusB != 0 || !(math.Abs(float64(cone.A.X-11)) <= 1e-5) {
		t.Fatalf("rewound cone = %+v, want base radius 1 at X=11", vols[1].Shape)
	}

	// The limb at 45 degrees covers (0.9, 0.9, 0); translating the tick-1 pose would put it at X=0.5 and miss.
	_, ov := l.Overlap3D(1, 1, 0.5, 99, physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 0.9, Y: 0.9}, Radius: 0.05}))
	if len(ov) != 1 || ov[0].Entity != 1 {
		t.Fatalf("overlap at the swinging limb = %+v, want Entity 1", ov)
	}

	// Tapered shapes are valid query shapes, alone and inside a compound.
	meleeCone := physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{X: 20, Y: -0.2}, 0.5, 1))
	if _, ov := l.Overlap3D(1, 1, 0.5, 99, meleeCone); len(ov) != 1 || ov[0].Entity != 3 {
		t.Fatalf("cone overlap = %+v, want Entity 3", ov)
	}
	compound := physics3d.CompoundShape(physics3d.CompoundChild{Offset: physics3d.Vec3{X: 20}, Shape: physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.3, 0.1, 1))})
	if _, ov := l.Overlap3D(1, 1, 0.5, 99, compound); len(ov) != 1 || ov[0].Entity != 3 {
		t.Fatalf("compound tapered overlap = %+v, want Entity 3", ov)
	}
	projectile := physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{X: 16}, B: physics3d.Vec3{X: 16.5}, RadiusA: 0.2, RadiusB: 0.1})
	if _, hits := l.ShapeCast3D(1, 1, 0.5, 99, projectile, physics3d.Vec3{X: 6}); len(hits) == 0 || hits[0].Entity != 3 {
		t.Fatalf("tapered shape cast = %+v, want first hit Entity 3", hits)
	}
}

func TestLagCompensatorNilZeroAndInvalidInputs(t *testing.T) {
	// Nil receiver must never panic.
	var nilComp *LagCompensator
	nilComp.Record(1, nil, nil)
	nilComp.SetMaxTicks(10)
	nilComp.SetPeerMaxRewind(1, 5)
	nilComp.RemovePeer(1)
	nilComp.Clear()
	if nilComp.MaxTicks() != DefaultLagCompensationTicks || nilComp.Len() != 0 {
		t.Fatal("unexpected nil compensator getters")
	}
	if nilComp.SetPeerRewindFromLink(1, netplay.LinkStats{}, 0) != 0 {
		t.Fatal("expected 0 from nil SetPeerRewindFromLink")
	}
	if _, _, ok := nilComp.TickRange(); ok {
		t.Fatal("expected ok=false from nil TickRange")
	}
	if nilComp.Rewind(1, 1, 0).Valid() {
		t.Fatal("expected Valid=false from nil Rewind")
	}

	// Zero-value struct works lazily.
	var zeroComp LagCompensator
	zeroComp.Record(1, []HitVolume2D{{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 5, R: 1})}},
		[]HitVolume3D{{Entity: 2, Shape: physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 5}, Radius: 1})}})

	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))

	// Invalid 2D/3D query inputs must return zero hits without panicking.
	if _, h := zeroComp.Raycast2D(1, 1, 0, 0, core.Point{X: core.Points(nan32)}, core.Point{X: 10}); len(h) != 0 {
		t.Fatalf("NaN Raycast2D = %+v", h)
	}
	if _, h := zeroComp.ShapeCast2D(1, 1, 0, 0, physics.CircleShape(physics.Circle{R: 1}), inf32, 0); len(h) != 0 {
		t.Fatalf("Inf ShapeCast2D = %+v", h)
	}
	if _, h := zeroComp.Overlap2D(1, 1, 0, 0, physics.CircleShape(physics.Circle{X: nan32, R: 1})); len(h) != 0 {
		t.Fatalf("NaN Overlap2D = %+v", h)
	}
	if _, h := zeroComp.Raycast3D(1, 1, 0, 0, physics3d.Ray{Origin: physics3d.Vec3{X: nan32}, Dir: physics3d.Vec3{X: 1}, MaxDist: 10}); len(h) != 0 {
		t.Fatalf("NaN Raycast3D = %+v", h)
	}
	if _, h := zeroComp.Raycast3D(1, 1, 0, 0, physics3d.Ray{Origin: physics3d.Vec3{}, Dir: physics3d.Vec3{X: 1}, MaxDist: -5}); len(h) != 0 {
		t.Fatalf("negative MaxDist Raycast3D = %+v", h)
	}
	if _, h := zeroComp.SphereCast3D(1, 1, 0, 0, physics3d.Vec3{}, -1, physics3d.Vec3{X: 10}); len(h) != 0 {
		t.Fatalf("negative radius SphereCast3D = %+v", h)
	}
	if _, h := zeroComp.ShapeCast3D(1, 1, 0, 0, physics3d.SphereShape(physics3d.Sphere{Radius: 1}), physics3d.Vec3{X: inf32}); len(h) != 0 {
		t.Fatalf("Inf ShapeCast3D = %+v", h)
	}
	if _, h := zeroComp.Overlap3D(1, 1, 0, 0, physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: nan32}, Radius: 1})); len(h) != 0 {
		t.Fatalf("NaN Overlap3D = %+v", h)
	}

	// Bad config values do not panic.
	badCfg := NewLagCompensator(LagCompensationConfig{
		MaxTicks:  -5,
		MaxWindow: -1 * time.Second,
		TickRate:  math.NaN(),
	})
	if badCfg.MaxTicks() != DefaultLagCompensationTicks || badCfg.TickRate() != 0 || badCfg.MaxWindow() != 0 {
		t.Fatalf("bad config normalized to maxTicks=%d rate=%v window=%v", badCfg.MaxTicks(), badCfg.TickRate(), badCfg.MaxWindow())
	}
}

func makeBenchCompensator() (*LagCompensator, []HitVolume2D, []HitVolume3D) {
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 32})
	vols2 := make([]HitVolume2D, 64)
	vols3 := make([]HitVolume3D, 64)
	for tick := uint32(1); tick <= 32; tick++ {
		for i := range 64 {
			x := float32(i+2) + float32(tick)*0.1
			vols2[i] = HitVolume2D{Entity: EntityID(i + 1), Shape: physics.CircleShape(physics.Circle{X: x, Y: 0, R: 0.4})}
			vols3[i] = HitVolume3D{Entity: EntityID(i + 1), Shape: physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: x, Y: 0, Z: 0}, Radius: 0.4})}
		}
		l.Record(tick, vols2, vols3)
	}
	return l, vols2, vols3
}

func TestLagCompensatorZeroAllocations(t *testing.T) {
	l, vols2, vols3 := makeBenchCompensator()

	hit2 := make([]LagHit2D, 0, 64)
	sc2 := make([]LagShapeCast2D, 0, 64)
	ov2 := make([]LagOverlap2D, 0, 64)
	dbg2 := make([]HitVolume2D, 0, 64)

	hit3 := make([]LagHit3D, 0, 64)
	sc3 := make([]LagShapeCast3D, 0, 64)
	ov3 := make([]LagOverlap3D, 0, 64)
	dbg3 := make([]HitVolume3D, 0, 64)

	checkZero := func(name string, fn func()) {
		t.Helper()
		allocs := testing.AllocsPerRun(100, fn)
		if allocs != 0 {
			t.Errorf("%s allocated %.1f times per run, want 0", name, allocs)
		}
	}

	// All queries tested at alpha=0.5 so full shape interpolation runs every call.
	checkZero("Raycast2DInto", func() {
		_, hit2 = l.Raycast2DInto(hit2[:0], 1, 20, 0.5, 1, core.Point{}, core.Point{X: 100})
	})
	checkZero("ShapeCast2DInto", func() {
		_, sc2 = l.ShapeCast2DInto(sc2[:0], 1, 20, 0.5, 1, physics.CircleShape(physics.Circle{R: 0.25}), 100, 0)
	})
	checkZero("Overlap2DInto", func() {
		_, ov2 = l.Overlap2DInto(ov2[:0], 1, 20, 0.5, 1, physics.CircleShape(physics.Circle{X: 10, R: 2}))
	})
	checkZero("Volumes2DInto", func() {
		dbg2 = l.Rewind(1, 20, 0.5).Volumes2DInto(dbg2[:0], 1)
	})

	ray := physics3d.Ray{Origin: physics3d.Vec3{}, Dir: physics3d.Vec3{X: 1}, MaxDist: 100}
	checkZero("Raycast3DInto", func() {
		_, hit3 = l.Raycast3DInto(hit3[:0], 1, 20, 0.5, 1, ray)
	})
	checkZero("ShapeCast3DInto", func() {
		_, sc3 = l.ShapeCast3DInto(sc3[:0], 1, 20, 0.5, 1, physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}), physics3d.Vec3{X: 100})
	})
	checkZero("SphereCast3DInto", func() {
		_, sc3 = l.SphereCast3DInto(sc3[:0], 1, 20, 0.5, 1, physics3d.Vec3{}, 0.25, physics3d.Vec3{X: 100})
	})
	checkZero("Overlap3DInto", func() {
		_, ov3 = l.Overlap3DInto(ov3[:0], 1, 20, 0.5, 1, physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 10}, Radius: 2}))
	})
	checkZero("Volumes3DInto", func() {
		dbg3 = l.Rewind(1, 20, 0.5).Volumes3DInto(dbg3[:0], 1)
	})

	// Steady-state Record reuses ring slots with 0 allocations.
	nextTick := uint32(33)
	checkZero("Record(steady-state)", func() {
		l.Record(nextTick, vols2, vols3)
		nextTick++
	})
}

func TestLagCompensator3DTaperedShapesValidationAndInterpolation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	validShapes := []physics3d.Shape{
		physics3d.TaperedCapsuleShape(physics3d.VerticalTaperedCapsule(physics3d.Vec3{}, 0.6, 0.2, 2.0)),
		physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.5, RadiusB: 0}),
		physics3d.TaperedCylinderShape(physics3d.VerticalTaperedCylinder(physics3d.Vec3{}, 0.7, 0.3, 2.0)),
		physics3d.TaperedCylinderShape(physics3d.VerticalCone(physics3d.Vec3{}, 0.7, 2.0)),
	}
	for i, s := range validShapes {
		if !isValidQuery3D(s) {
			t.Errorf("validShapes[%d] unexpectedly failed isValidQuery3D", i)
		}
	}

	invalidShapes := []physics3d.Shape{
		physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: 0, RadiusB: 0}),
		physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: -0.1, RadiusB: 0.5}),
		physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{X: nan}, B: physics3d.Vec3{Y: 1}, RadiusA: 0.5, RadiusB: 0.2}),
		physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: inf, RadiusB: 0.2}),
		physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{A: physics3d.Vec3{}, B: physics3d.Vec3{}, RadiusA: 0.5, RadiusB: 0.2}),
		physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: 0, RadiusB: 0}),
		physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: 1}, RadiusA: -0.2, RadiusB: 0.5}),
		physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{A: physics3d.Vec3{}, B: physics3d.Vec3{Y: nan}, RadiusA: 0.5, RadiusB: 0.2}),
	}
	for i, s := range invalidShapes {
		if isValidQuery3D(s) {
			t.Errorf("invalidShapes[%d] unexpectedly passed isValidQuery3D", i)
		}
	}

	// Interpolation of TaperedCapsule and TaperedCylinder across ticks.
	tc0 := physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{X: 2, Y: -1}, B: physics3d.Vec3{X: 2, Y: 1}, RadiusA: 0.4, RadiusB: 0.2})
	tc1 := physics3d.TaperedCapsuleShape(physics3d.TaperedCapsule{A: physics3d.Vec3{X: 6, Y: -1}, B: physics3d.Vec3{X: 6, Y: 1}, RadiusA: 0.8, RadiusB: 0.4})
	midCap := lerpShape3D(&tc0, &tc1, 0.5)
	if midCap.Kind != physics3d.ShapeTaperedCapsule ||
		!(math.Abs(float64(midCap.TaperedCapsule.A.X-4)) <= 1e-5) ||
		!(math.Abs(float64(midCap.TaperedCapsule.RadiusA-0.6)) <= 1e-5) ||
		!(math.Abs(float64(midCap.TaperedCapsule.RadiusB-0.3)) <= 1e-5) {
		t.Fatalf("lerpShape3D taperedCapsule = %+v", midCap.TaperedCapsule)
	}

	cyl0 := physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{A: physics3d.Vec3{X: 2, Y: -1}, B: physics3d.Vec3{X: 2, Y: 1}, RadiusA: 0.6, RadiusB: 0.0})
	cyl1 := physics3d.TaperedCylinderShape(physics3d.TaperedCylinder{A: physics3d.Vec3{X: 6, Y: -1}, B: physics3d.Vec3{X: 6, Y: 1}, RadiusA: 1.0, RadiusB: 0.4})
	midCyl := lerpShape3D(&cyl0, &cyl1, 0.5)
	if midCyl.Kind != physics3d.ShapeTaperedCylinder ||
		!(math.Abs(float64(midCyl.TaperedCylinder.A.X-4)) <= 1e-5) ||
		!(math.Abs(float64(midCyl.TaperedCylinder.RadiusA-0.8)) <= 1e-5) ||
		!(math.Abs(float64(midCyl.TaperedCylinder.RadiusB-0.2)) <= 1e-5) {
		t.Fatalf("lerpShape3D taperedCylinder = %+v", midCyl.TaperedCylinder)
	}

	// End-to-end rewound Raycast3D and Overlap3D with tapered shapes.
	l := NewLagCompensator(LagCompensationConfig{MaxTicks: 4})
	l.Record(10, nil, []HitVolume3D{{Entity: 2, Shape: tc0}, {Entity: 3, Shape: cyl0.Translated(physics3d.Vec3{Z: 5})}})
	l.Record(11, nil, []HitVolume3D{{Entity: 2, Shape: tc1}, {Entity: 3, Shape: cyl1.Translated(physics3d.Vec3{Z: 5})}})
	ray := physics3d.Ray{Origin: physics3d.Vec3{X: 0, Y: -1, Z: 0}, Dir: physics3d.Vec3{X: 1}, MaxDist: 20}
	_, hits := l.Raycast3D(9, 10, 0.5, 1, ray)
	if len(hits) != 1 || hits[0].Entity != 2 || !(math.Abs(float64(hits[0].Hit.Distance-3.4)) <= 1e-3) {
		t.Fatalf("rewound taperedCapsule raycast = %+v, want entity 2 dist ~3.4", hits)
	}
	_, ov := l.Overlap3D(9, 10, 0.5, 1, midCyl.Translated(physics3d.Vec3{Z: 5}))
	if len(ov) != 1 || ov[0].Entity != 3 {
		t.Fatalf("rewound taperedCylinder overlap = %+v, want entity 3", ov)
	}
}

func BenchmarkLagCompensatorRaycast2D_64Entities_32Ticks(b *testing.B) {
	l, _, _ := makeBenchCompensator()
	dst := make([]LagHit2D, 0, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, dst = l.Raycast2DInto(dst[:0], 1, 20, 0.5, 1, core.Point{}, core.Point{X: 100})
	}
}

func BenchmarkLagCompensatorRaycast3D_64Entities_32Ticks(b *testing.B) {
	l, _, _ := makeBenchCompensator()
	dst := make([]LagHit3D, 0, 64)
	ray := physics3d.Ray{Origin: physics3d.Vec3{}, Dir: physics3d.Vec3{X: 1}, MaxDist: 100}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, dst = l.Raycast3DInto(dst[:0], 1, 20, 0.5, 1, ray)
	}
}

func BenchmarkLagCompensatorShapeCast2D_64Entities_32Ticks(b *testing.B) {
	l, _, _ := makeBenchCompensator()
	dst := make([]LagShapeCast2D, 0, 64)
	moving := physics.CircleShape(physics.Circle{R: 0.25})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, dst = l.ShapeCast2DInto(dst[:0], 1, 20, 0.5, 1, moving, 100, 0)
	}
}

func BenchmarkLagCompensatorSphereCast3D_64Entities_32Ticks(b *testing.B) {
	l, _, _ := makeBenchCompensator()
	dst := make([]LagShapeCast3D, 0, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, dst = l.SphereCast3DInto(dst[:0], 1, 20, 0.5, 1, physics3d.Vec3{}, 0.25, physics3d.Vec3{X: 100})
	}
}

func BenchmarkLagCompensatorOverlap2D_64Entities_32Ticks(b *testing.B) {
	l, _, _ := makeBenchCompensator()
	dst := make([]LagOverlap2D, 0, 64)
	q := physics.CircleShape(physics.Circle{X: 10, R: 2})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, dst = l.Overlap2DInto(dst[:0], 1, 20, 0.5, 1, q)
	}
}

func BenchmarkLagCompensatorOverlap3D_64Entities_32Ticks(b *testing.B) {
	l, _, _ := makeBenchCompensator()
	dst := make([]LagOverlap3D, 0, 64)
	q := physics3d.SphereShape(physics3d.Sphere{Center: physics3d.Vec3{X: 10}, Radius: 2})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, dst = l.Overlap3DInto(dst[:0], 1, 20, 0.5, 1, q)
	}
}

func BenchmarkLagCompensatorRecord_64Entities_32Ticks(b *testing.B) {
	l, vols2, vols3 := makeBenchCompensator()
	tick := uint32(33)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		l.Record(tick, vols2, vols3)
		tick++
	}
}
