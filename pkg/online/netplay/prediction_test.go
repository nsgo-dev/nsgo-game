package netplay_test

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

type predMoveCmd struct {
	seq uint32
	dx  float32
	dy  float32
}

func encodePredMoveCmd(cmd predMoveCmd) []byte {
	buf := make([]byte, 1+4+4+4)
	buf[0] = 0xEE // distinct application tag outside replication nibbles
	binary.LittleEndian.PutUint32(buf[1:5], cmd.seq)
	binary.LittleEndian.PutUint32(buf[5:9], math.Float32bits(cmd.dx))
	binary.LittleEndian.PutUint32(buf[9:13], math.Float32bits(cmd.dy))
	return buf
}

func decodePredMoveCmd(b []byte) (predMoveCmd, bool) {
	if len(b) != 13 || b[0] != 0xEE {
		return predMoveCmd{}, false
	}
	return predMoveCmd{
		seq: binary.LittleEndian.Uint32(b[1:5]),
		dx:  math.Float32frombits(binary.LittleEndian.Uint32(b[5:9])),
		dy:  math.Float32frombits(binary.LittleEndian.Uint32(b[9:13])),
	}, true
}

func TestPredictionInputAckHandshakeUnder80msRTT20msJitter5PctLoss(t *testing.T) {
	// 40ms one-way latency = 80ms RTT, 20ms jitter, 5% packet loss.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  40 * time.Millisecond,
		Jitter:   20 * time.Millisecond,
		LossRate: 0.05,
		Seed:     4409,
	})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	// Separate input transport on the same hub impairment profile so ServerWorld's
	// drainAcks does not consume game input packets before the server sim reads them.
	srvInputTx := hub.AddPeer(10)
	cliInputTx := hub.AddPeer(20)

	srv := netplay.NewServerWorld(srvTx)
	cli := netplay.NewClientWorld(cliTx, 1)
	cli.SetTickRate(60)
	cli.SetReconciliationConfig(netplay.ReconciliationConfig{
		SmoothingRate:     15,
		MaxSmoothDistance: 10,
		SnapEpsilon:       1e-4,
		MaxPendingInputs:  128,
	})

	heroID := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0},
	})

	// Deliver initial full snapshot so client knows heroID.
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		hub.Advance(16 * time.Millisecond)
		if cli.Poll() > 0 {
			break
		}
	}
	if _, ok := cli.Entity(heroID); !ok {
		t.Fatal("hero entity did not arrive on client")
	}

	applyMove := func(st *netplay.EntityState, in any) {
		cmd := in.(predMoveCmd)
		st.X += cmd.dx
		st.Y += cmd.dy
	}

	const dt = float32(1.0 / 60.0)
	const stepDur = time.Second / 60

	var lastAppliedSeq uint32
	var totalExpectedDX float64
	var totalExpectedDY float64
	var maxSteadyReconcileErr float32

	// Phase 1: 120 ticks of normal movement under 80ms RTT + 20ms jitter + 5% loss.
	// Inputs are sent reliably ordered (or with redundancy) while snapshots stay unreliable.
	for tick := uint32(2); tick <= 121; tick++ {
		dx := float32(1.5)
		dy := float32(0.5)
		if tick%15 < 7 {
			dy = -0.5
		}
		totalExpectedDX += float64(dx)
		totalExpectedDY += float64(dy)

		seq := cli.PredictInput(heroID, 0, predMoveCmd{dx: dx, dy: dy}, applyMove)
		cmd := predMoveCmd{seq: seq, dx: dx, dy: dy}
		if err := cliInputTx.Send(10, netplay.ChannelReliableOrdered, encodePredMoveCmd(cmd)); err != nil {
			t.Fatal(err)
		}

		// Server drains arrived client inputs, simulates authoritatively, and echoes seq.
		for {
			pkt, ok := srvInputTx.Recv()
			if !ok {
				break
			}
			in, valid := decodePredMoveCmd(pkt.Payload)
			if !valid {
				continue
			}
			st, _ := srv.Entity(heroID)
			applyMove(&st, in)
			srv.Update(heroID, st)
			lastAppliedSeq = in.seq
			srv.SetPeerInputSeq(2, lastAppliedSeq)
		}

		if err := srv.Step(tick); err != nil {
			t.Fatalf("server step %d: %v", tick, err)
		}

		hub.Advance(stepDur)
		if cli.Poll() > 0 {
			if err := cli.LastReconcileError(); math.IsNaN(float64(err)) {
				t.Fatalf("tick %d: LastReconcileError = NaN", tick)
			} else if err > maxSteadyReconcileErr {
				maxSteadyReconcileErr = err
			}
		}
		cli.StepPredictionSmoothing(dt)
	}

	// Drain remaining in-flight inputs and snapshots.
	for tick := uint32(122); tick <= 145; tick++ {
		for {
			pkt, ok := srvInputTx.Recv()
			if !ok {
				break
			}
			in, valid := decodePredMoveCmd(pkt.Payload)
			if !valid {
				continue
			}
			st, _ := srv.Entity(heroID)
			applyMove(&st, in)
			srv.Update(heroID, st)
			lastAppliedSeq = in.seq
			srv.SetPeerInputSeq(2, lastAppliedSeq)
		}
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		cli.Poll()
		cli.StepPredictionSmoothing(dt)
	}

	if !(maxSteadyReconcileErr <= 1e-3) {
		t.Fatalf("expected zero reconciliation drift under matching physics with 80ms RTT + 20ms jitter + 5%% loss, got max error %f", maxSteadyReconcileErr)
	}
	if acked, ok := cli.LastProcessedInputSeq(); !ok || acked != 120 {
		t.Fatalf("LastProcessedInputSeq = (%d, %v), want (120, true)", acked, ok)
	}
	if cli.PendingPredictions(heroID) != 0 {
		t.Fatalf("pending predictions after drain = %d, want 0", cli.PendingPredictions(heroID))
	}
	srvHero, _ := srv.Entity(heroID)
	predHero, _ := cli.PredictedState(heroID)
	if !(math.Abs(float64(predHero.X)-totalExpectedDX) <= 1e-2) || !(math.Abs(float64(predHero.Y)-totalExpectedDY) <= 1e-2) {
		t.Fatalf("predicted hero = (%f, %f), want (%f, %f)", predHero.X, predHero.Y, totalExpectedDX, totalExpectedDY)
	}
	if !(math.Abs(float64(predHero.X-srvHero.X)) <= 1e-3) || !(math.Abs(float64(predHero.Y-srvHero.Y)) <= 1e-3) {
		t.Fatalf("client (%f,%f) diverged from server (%f,%f)", predHero.X, predHero.Y, srvHero.X, srvHero.Y)
	}

	// Phase 2: Server applies a small authoritative knockback (+3.0 X, within MaxSmoothDistance=10).
	// Exact PredictedState snaps immediately while PredictedRenderState decays smoothly without a jump.
	beforeRender, _ := cli.PredictedRenderState(heroID)
	srvHero.X += 3.0
	srv.Update(heroID, srvHero)
	reconciledAt := uint32(0)
	for tick := uint32(146); tick <= 165; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		if cli.Poll() > 0 && cli.LastReconcileError() > 1.0 {
			reconciledAt = tick
			break
		}
	}
	if reconciledAt == 0 {
		t.Fatal("knockback snapshot never reconciled on client")
	}

	exactAfter, _ := cli.PredictedState(heroID)
	renderImmediate, _ := cli.PredictedRenderState(heroID)
	if !(math.Abs(float64(exactAfter.X-srvHero.X)) <= 1e-3) {
		t.Fatalf("exact sim X = %f, want %f", exactAfter.X, srvHero.X)
	}
	// Immediately after reconciliation (before StepPredictionSmoothing), render state
	// should remain continuous with the pre-reconcile render pose (zero jarring pop).
	if !(math.Abs(float64(renderImmediate.X-beforeRender.X)) <= 1e-3) {
		t.Fatalf("jarring visual snap on small misprediction: immediate render X = %f, prev render X = %f", renderImmediate.X, beforeRender.X)
	}
	dxOff, _, _ := cli.PredictionErrorOffset(heroID)
	if !(math.Abs(float64(dxOff+3.0)) <= 1e-3) {
		t.Fatalf("initial visual offset dx = %f, want -3.0", dxOff)
	}

	// Decay smoothly over frames and verify monotonic convergence to exactAfter.X.
	prevDist := math.Abs(float64(renderImmediate.X - exactAfter.X))
	for range 45 {
		cli.StepPredictionSmoothing(dt)
		curRender, _ := cli.PredictedRenderState(heroID)
		dist := math.Abs(float64(curRender.X - exactAfter.X))
		if !(dist <= prevDist+1e-5) {
			t.Fatalf("visual error increased during decay: %f -> %f", prevDist, dist)
		}
		prevDist = dist
	}
	if !(prevDist <= 1e-3) {
		t.Fatalf("visual error did not converge after 750ms: remaining %f", prevDist)
	}

	// Phase 3: Server teleports hero +50.0 X (> MaxSmoothDistance=10) -> instant snap.
	srvHero.X += 50.0
	srv.Update(heroID, srvHero)
	teleported := false
	for tick := reconciledAt + 1; tick <= reconciledAt+25; tick++ {
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		if cli.Poll() > 0 && cli.LastReconcileError() > 25.0 {
			teleported = true
			break
		}
	}
	if !teleported {
		t.Fatal("teleport snapshot never reconciled on client")
	}
	renderAfterTeleport, _ := cli.PredictedRenderState(heroID)
	if !(math.Abs(float64(renderAfterTeleport.X-srvHero.X)) <= 1e-3) {
		t.Fatalf("teleport above MaxSmoothDistance did not snap immediately: render X = %f, want %f", renderAfterTeleport.X, srvHero.X)
	}
	if dx, dy, dr := cli.PredictionErrorOffset(heroID); dx != 0 || dy != 0 || dr != 0 {
		t.Fatalf("expected zero visual offset after teleport snap, got (%f, %f, %f)", dx, dy, dr)
	}
}

func TestPredictionInputSeqWrapAround(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	hero := srv.Spawn(netplay.EntityState{})
	_ = srv.Step(1)
	cli.Poll()

	apply := func(st *netplay.EntityState, in any) { st.X += in.(float32) }

	// Submit commands across uint32 wrap boundary: 0xFFFFFFFE, 0xFFFFFFFF, then auto-assigned 1 and 2.
	s1 := cli.PredictInput(hero, 0xFFFFFFFE, float32(2), apply)
	s2 := cli.PredictInput(hero, 0xFFFFFFFF, float32(3), apply)
	s3 := cli.PredictInput(hero, 0, float32(5), apply)
	s4 := cli.PredictInput(hero, 0, float32(7), apply)
	if s1 != 0xFFFFFFFE || s2 != 0xFFFFFFFF || s3 != 1 || s4 != 2 {
		t.Fatalf("unexpected wrapped sequences: %#x %#x %#x %#x", s1, s2, s3, s4)
	}
	if got, _ := cli.PredictedState(hero); got.X != 17 {
		t.Fatalf("predicted X = %f, want 17", got.X)
	}

	// Server processes through 0xFFFFFFFF (X = 2 + 3 = 5).
	srv.Update(hero, netplay.EntityState{ComponentState: netplay.ComponentState{X: 5}})
	srv.SetPeerInputSeq(2, 0xFFFFFFFF)
	_ = srv.Step(2)
	cli.Poll()
	if acked, ok := cli.LastProcessedInputSeq(); !ok || acked != 0xFFFFFFFF {
		t.Fatalf("acked = (%#x, %v), want (0xffffffff, true)", acked, ok)
	}
	if cli.PendingPredictions(hero) != 2 {
		t.Fatalf("pending = %d, want 2 (seqs 1 and 2)", cli.PendingPredictions(hero))
	}
	if got, _ := cli.PredictedState(hero); got.X != 17 || cli.LastReconcileError() != 0 {
		t.Fatalf("reconciled at 0xffffffff: X=%f err=%f", got.X, cli.LastReconcileError())
	}

	// Server ignores stale pre-wrap sequence 0xFFFFFFFE and advances past wrap to 1 (X = 5 + 5 = 10).
	srv.SetPeerInputSeq(2, 0xFFFFFFFE)
	if got, _ := srv.PeerInputSeq(2); got != 0xFFFFFFFF {
		t.Fatalf("stale seq overwrote PeerInputSeq: got %#x", got)
	}
	srv.Update(hero, netplay.EntityState{ComponentState: netplay.ComponentState{X: 10}})
	srv.SetPeerInputSeq(2, 1)
	_ = srv.Step(3)
	cli.Poll()
	if acked, ok := cli.LastProcessedInputSeq(); !ok || acked != 1 {
		t.Fatalf("acked after wrap = (%d, %v), want (1, true)", acked, ok)
	}
	if cli.PendingPredictions(hero) != 1 {
		t.Fatalf("pending after wrap = %d, want 1 (seq 2)", cli.PendingPredictions(hero))
	}
	if got, _ := cli.PredictedState(hero); got.X != 17 || cli.LastReconcileError() != 0 {
		t.Fatalf("reconciled after wrap: X=%f err=%f", got.X, cli.LastReconcileError())
	}
}

func TestPredictionRingBufferCapAndGuards(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cli.SetReconciliationConfig(netplay.ReconciliationConfig{
		SmoothingRate:     float32(math.NaN()),
		MaxSmoothDistance: -5,
		SnapEpsilon:       float32(math.Inf(1)),
		MaxPendingInputs:  4,
	})
	cfg := cli.ReconciliationConfig()
	if cfg.SmoothingRate != 0 || cfg.MaxSmoothDistance != 0 || cfg.SnapEpsilon != 0 || cfg.MaxPendingInputs != 4 {
		t.Fatalf("config sanitization failed: %+v", cfg)
	}

	hero := srv.Spawn(netplay.EntityState{})
	_ = srv.Step(1)
	cli.Poll()

	apply := func(st *netplay.EntityState, in any) { st.X += in.(float32) }
	if seq := cli.PredictInput(hero, 0, float32(1), nil); seq != 0 {
		t.Fatalf("nil apply should return 0, got %d", seq)
	}
	for range 10 {
		cli.PredictInput(hero, 0, float32(1), apply)
	}
	if pending := cli.PendingPredictions(hero); pending != 4 {
		t.Fatalf("ring buffer pending = %d, want capped at 4", pending)
	}

	// Non-finite/zero dt guards must not corrupt or NaN offsets.
	cli.SetReconciliationConfig(netplay.ReconciliationConfig{SmoothingRate: 12, MaxPendingInputs: 4})
	cli.StepPredictionSmoothing(0)
	cli.StepPredictionSmoothing(-1)
	cli.StepPredictionSmoothing(float32(math.NaN()))
	cli.StepPredictionSmoothing(float32(math.Inf(1)))

	cli.ClearPrediction(hero)
	if cli.PendingPredictions(hero) != 0 {
		t.Fatalf("expected 0 pending after ClearPrediction, got %d", cli.PendingPredictions(hero))
	}
}

func TestInterpolateHermiteOutperformsLinearOnCurvedTrajectories(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	const tickRate = 20.0
	cli.SetTickRate(tickRate)

	// Entity 1: parabolic ballistic arc y(t) = 100*t - 0.5*98*t^2, x(t) = 40*t.
	// Entity 2: circular orbit (R*cos(wt), R*sin(wt)).
	const (
		radius = 50.0
		omega  = 3.0 // rad/s
		grav   = 98.0
	)
	parabolaAt := func(sec float64) (x, y, vx, vy float32) {
		return float32(40 * sec), float32(100*sec - 0.5*grav*sec*sec), 40, float32(100 - grav*sec)
	}
	circleAt := func(sec float64) (x, y, vx, vy float32) {
		c, s := math.Cos(omega*sec), math.Sin(omega*sec)
		return float32(radius * c), float32(radius * s), float32(-radius * omega * s), float32(radius * omega * c)
	}

	x0, y0, vx0, vy0 := parabolaAt(0)
	eParab := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: x0, Y: y0, VX: vx0, VY: vy0}})
	cx0, cy0, cvx0, cvy0 := circleAt(0)
	eCirc := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: cx0, Y: cy0, VX: cvx0, VY: cvy0}})

	// Send snapshots every 4 ticks (5 Hz snapshot rate) to accentuate curvature.
	for tick := uint32(0); tick <= 40; tick += 4 {
		sec := float64(tick) / tickRate
		px, py, pvx, pvy := parabolaAt(sec)
		srv.Update(eParab, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: px, Y: py, VX: pvx, VY: pvy}})
		cx, cy, cvx, cvy := circleAt(sec)
		srv.Update(eCirc, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 2, X: cx, Y: cy, VX: cvx, VY: cvy}})
		if err := srv.Step(tick); err != nil {
			t.Fatal(err)
		}
		cli.Poll()
	}

	var linParabErr, hermParabErr float64
	var linCircErr, hermCircErr float64
	samples := 0
	for tick := 2.0; tick < 38.0; tick += 1.0 {
		if int(tick)%4 == 0 {
			continue
		}
		sec := tick / tickRate
		wantPX, wantPY, _, _ := parabolaAt(sec)
		wantCX, wantCY, _, _ := circleAt(sec)

		lin := cli.Interpolate(tick)
		herm := cli.InterpolateHermite(tick)
		linParabErr += math.Hypot(float64(lin[0].X-wantPX), float64(lin[0].Y-wantPY))
		hermParabErr += math.Hypot(float64(herm[0].X-wantPX), float64(herm[0].Y-wantPY))
		linCircErr += math.Hypot(float64(lin[1].X-wantCX), float64(lin[1].Y-wantCY))
		hermCircErr += math.Hypot(float64(herm[1].X-wantCX), float64(herm[1].Y-wantCY))
		samples++
	}
	linParabErr /= float64(samples)
	hermParabErr /= float64(samples)
	linCircErr /= float64(samples)
	hermCircErr /= float64(samples)

	if !(hermParabErr <= 1e-4) {
		t.Fatalf("cubic Hermite should reproduce parabola exactly, got avg err %f (linear=%f)", hermParabErr, linParabErr)
	}
	if !(hermCircErr*10 < linCircErr) {
		t.Fatalf("expected cubic Hermite to outperform linear by >10x on circle: hermite=%f linear=%f", hermCircErr, linCircErr)
	}

	// Verify InterpolationConfig{Mode: SnapshotInterpolateHermite} switches Interpolate to Hermite.
	cli.SetInterpolationConfig(netplay.InterpolationConfig{Mode: netplay.SnapshotInterpolateHermite})
	viaConfig := cli.Interpolate(10.0)
	viaExplicit := cli.InterpolateHermite(10.0)
	if viaConfig[0].Y != viaExplicit[0].Y || viaConfig[1].X != viaExplicit[1].X {
		t.Fatalf("Interpolate with Hermite mode (%+v) != InterpolateHermite (%+v)", viaConfig, viaExplicit)
	}
}

func TestInterpolateBoundedExtrapolationAndSmoothConvergence(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	const tickRate = 60.0
	cli.SetTickRate(tickRate)

	// Entity moves right at VX=60 units/sec (1 unit/tick).
	id := srv.Spawn(netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 0, Y: 0, VX: 60, VY: 0},
	})
	for tick := uint32(1); tick <= 10; tick++ {
		srv.Update(id, netplay.EntityState{
			ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick), Y: 0, VX: 60, VY: 0},
		})
		_ = srv.Step(tick)
		cli.Poll()
	}

	// Default (MaxExtrapolationTicks == 0): clamps at tick 10 (X=10).
	clamped := cli.Interpolate(13.0)
	if clamped[0].X != 10 {
		t.Fatalf("default Interpolate past latest = %f, want clamped 10", clamped[0].X)
	}

	// Enable bounded extrapolation up to 4 ticks with 3-tick convergence.
	cli.SetInterpolationConfig(netplay.InterpolationConfig{
		MaxExtrapolationTicks: 4,
		ConvergenceTicks:      3,
	})
	ex2 := cli.Interpolate(12.0)
	if !(math.Abs(float64(ex2[0].X-12.0)) <= 1e-4) {
		t.Fatalf("extrapolated X at +2 ticks = %f, want 12", ex2[0].X)
	}
	// Beyond MaxExtrapolationTicks=4, dead-reckoning must stay bounded at 10+4=14.
	ex10 := cli.Interpolate(20.0)
	if !(math.Abs(float64(ex10[0].X-14.0)) <= 1e-4) {
		t.Fatalf("bounded extrapolated X at +10 ticks = %f, want capped at 14", ex10[0].X)
	}

	// Snapshots resume after packet loss, and the entity turned onto Y=+4 while X stopped at 12.
	srv.Update(id, netplay.EntityState{
		ComponentState: netplay.ComponentState{Kind: 1, X: 12, Y: 4, VX: 0, VY: 60},
	})
	_ = srv.Step(16)
	cli.Poll()

	// Render tick 13.0 is back inside [10, 16]: linear authoritative target is (11, 2).
	// On the first recovery frame (u=0), convergence holds the extrapolated pose (14, 0)
	// with zero discontinuity, then smoothly converges to exact authoritative interpolation by 16.0.
	rec0 := cli.Interpolate(13.0)
	if !(math.Abs(float64(rec0[0].X-14.0)) <= 1e-3) || !(math.Abs(float64(rec0[0].Y-0.0)) <= 1e-3) {
		t.Fatalf("expected C0 continuity at convergence start (14, 0), got (%f, %f)", rec0[0].X, rec0[0].Y)
	}
	recMid := cli.Interpolate(14.5) // u = 0.5 -> smoothstep weight 0.5
	// Authoritative linear at 14.5 is X=11.5, Y=3.0; halfway blend from offset (+3, -2) -> X=13.0, Y=2.0.
	if !(math.Abs(float64(recMid[0].X-13.0)) <= 1e-2) || !(math.Abs(float64(recMid[0].Y-2.0)) <= 1e-2) {
		t.Fatalf("expected smooth midpoint convergence ~(13, 2), got (%f, %f)", recMid[0].X, recMid[0].Y)
	}
	recDone := cli.Interpolate(16.0) // u = 1.0 -> fully converged to (12, 4).
	if !(math.Abs(float64(recDone[0].X-12.0)) <= 1e-3) || !(math.Abs(float64(recDone[0].Y-4.0)) <= 1e-3) {
		t.Fatalf("expected full convergence to (12, 4), got (%f, %f)", recDone[0].X, recDone[0].Y)
	}
}

func TestPredictionZeroSentinelDoesNotCorruptWrapAround(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)
	srv := netplay.NewServerWorld(srvTx)
	srv.SetEpoch(7)
	cli := netplay.NewClientWorld(cliTx, 1)

	hero := srv.Spawn(netplay.EntityState{})
	srv.SetPeerInputSeq(2, 0xFFFFFFFF)
	// Sequence 0 is the unset sentinel and must never overwrite 0xFFFFFFFF.
	srv.SetPeerInputSeq(2, 0)
	if got, ok := srv.PeerInputSeq(2); !ok || got != 0xFFFFFFFF {
		t.Fatalf("ServerWorld.PeerInputSeq after 0 sentinel = (%#x, %v), want (0xffffffff, true)", got, ok)
	}
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if got, ok := cli.LastProcessedInputSeq(); !ok || got != 0xFFFFFFFF {
		t.Fatalf("ClientWorld.LastProcessedInputSeq = (%#x, %v), want (0xffffffff, true)", got, ok)
	}

	apply := func(st *netplay.EntityState, in any) { st.X += in.(float32) }
	seqPostWrap := cli.PredictInput(hero, 0, float32(5), apply)
	if seqPostWrap != 1 {
		t.Fatalf("expected auto-assigned post-wrap seq 1, got %d", seqPostWrap)
	}

	// Inject a raw v4 snapshot carrying lastInputSeq == 0 while client is at 0xFFFFFFFF:
	// 0 must be treated as unset and must not advance past 0xFFFFFFFF.
	raw := wire.AppendReplicationMessage(nil, &wire.ReplicationMessage{
		Tag:     wire.ReplicationMessageTagFull,
		Version: netplay.ReplicationVersion,
		Full: wire.SnapshotFull{
			Epoch:        7,
			Tick:         2,
			LastInputSeq: 0,
			Entities:     []wire.EntityRecord{{ID: uint32(hero)}},
		},
	})
	if err := srvTx.Send(2, netplay.ChannelUnreliable, raw); err != nil {
		t.Fatal(err)
	}
	if n := cli.Poll(); n != 1 {
		t.Fatalf("Poll applied %d snapshots, want 1", n)
	}
	if got, ok := cli.LastProcessedInputSeq(); !ok || got != 0xFFFFFFFF {
		t.Fatalf("0 sentinel corrupted LastProcessedInputSeq: got (%#x, %v), want (0xffffffff, true)", got, ok)
	}
	if cli.PendingPredictions(hero) != 1 {
		t.Fatalf("post-wrap pending prediction lost: got %d, want 1", cli.PendingPredictions(hero))
	}
}

func TestServerWorldDisablingInterestPreservesPeerInputSeq(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}})
	srv.SetInterest(func(peer netplay.PeerID, e netplay.EntityState) bool { return true })
	srv.SetPeerInputSeq(2, 42)
	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli.Poll()

	// Disabling interest calls resetFilteredPeerBaselines() and must preserve PeerInputSeq.
	srv.SetInterest(nil)
	if got, ok := srv.PeerInputSeq(2); !ok || got != 42 {
		t.Fatalf("PeerInputSeq after SetInterest(nil) = (%d, %v), want (42, true)", got, ok)
	}
	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	cli.Poll()
	if got, ok := cli.LastProcessedInputSeq(); !ok || got != 42 {
		t.Fatalf("ClientWorld.LastProcessedInputSeq after interest toggle = (%d, %v), want (42, true)", got, ok)
	}
}

func TestPredictInputRejectsDuplicateStaleAndOutOfOrderSeq(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)

	hero := srv.Spawn(netplay.EntityState{})
	srv.SetPeerInputSeq(2, 5)
	_ = srv.Step(1)
	cli.Poll()

	apply := func(st *netplay.EntityState, in any) { st.X += in.(float32) }

	// Already-acked sequences (<= 5) must be rejected without mutating state.
	if got := cli.PredictInput(hero, 5, float32(10), apply); got != 0 {
		t.Fatalf("acked seq 5 accepted: got %d", got)
	}
	if got := cli.PredictInput(hero, 4, float32(10), apply); got != 0 {
		t.Fatalf("stale seq 4 accepted: got %d", got)
	}
	if st, _ := cli.PredictedState(hero); st.X != 0 || cli.PendingPredictions(hero) != 0 {
		t.Fatalf("state mutated on rejected stale seq: X=%f pending=%d", st.X, cli.PendingPredictions(hero))
	}

	// Accept valid monotonic explicit sequences 6 and 8.
	if got := cli.PredictInput(hero, 6, float32(2), apply); got != 6 {
		t.Fatalf("valid seq 6 returned %d", got)
	}
	if got := cli.PredictInput(hero, 8, float32(3), apply); got != 8 {
		t.Fatalf("valid seq 8 returned %d", got)
	}
	// Duplicate (8) and out-of-order (7) must be rejected without mutating state.
	if got := cli.PredictInput(hero, 8, float32(100), apply); got != 0 {
		t.Fatalf("duplicate seq 8 accepted: got %d", got)
	}
	if got := cli.PredictInput(hero, 7, float32(100), apply); got != 0 {
		t.Fatalf("out-of-order seq 7 accepted: got %d", got)
	}
	if st, _ := cli.PredictedState(hero); st.X != 5 || cli.PendingPredictions(hero) != 2 {
		t.Fatalf("state mutated on duplicate/out-of-order seq: X=%f pending=%d", st.X, cli.PendingPredictions(hero))
	}
}

func TestPredictionClearedOnOwnershipLossAndPreservedOnServerOwned(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	_ = hub.AddPeer(3)

	serverOwned := srv.Spawn(netplay.EntityState{})
	clientOwnedToPeer := srv.Spawn(netplay.EntityState{}, netplay.Owner(2))
	clientOwnedToServer := srv.Spawn(netplay.EntityState{}, netplay.Owner(2))
	_ = srv.Step(1)
	cli.Poll()

	apply := func(st *netplay.EntityState, in any) { st.X += in.(float32) }
	cli.PredictInput(serverOwned, 0, float32(5), apply)
	cli.PredictInput(clientOwnedToPeer, 0, float32(5), apply)
	cli.PredictInput(clientOwnedToServer, 0, float32(5), apply)

	// Transfer clientOwnedToPeer to peer 3, return clientOwnedToServer to server (0),
	// keep serverOwned at Owner 0.
	srv.SetOwner(clientOwnedToPeer, 3)
	srv.SetOwner(clientOwnedToServer, 0)
	_ = srv.Step(2)
	cli.Poll()

	if cli.PendingPredictions(serverOwned) != 1 {
		t.Fatalf("server-owned prediction should be preserved, got pending=%d", cli.PendingPredictions(serverOwned))
	}
	if cli.PendingPredictions(clientOwnedToPeer) != 0 {
		t.Fatalf("prediction not cleared after transfer to peer 3, pending=%d", cli.PendingPredictions(clientOwnedToPeer))
	}
	if cli.PendingPredictions(clientOwnedToServer) != 0 {
		t.Fatalf("prediction not cleared after losing ownership to server, pending=%d", cli.PendingPredictions(clientOwnedToServer))
	}
}

func TestHermiteNonFiniteVelocityAndSmallDampingPrecision(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := netplay.NewServerWorld(hub.AddPeer(1))
	cli := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cli.SetTickRate(60)

	id := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{X: 0, VX: float32(math.NaN()), VY: float32(math.Inf(1))}})
	_ = srv.Step(1)
	cli.Poll()
	srv.Update(id, netplay.EntityState{ComponentState: netplay.ComponentState{X: 10, VX: 20, VY: float32(math.NaN())}})
	_ = srv.Step(2)
	cli.Poll()

	got := cli.InterpolateHermite(1.5)
	if math.IsNaN(float64(got[0].X)) || math.IsNaN(float64(got[0].VX)) || math.IsNaN(float64(got[0].VY)) || math.IsInf(float64(got[0].VY), 0) {
		t.Fatalf("non-finite velocity leaked through InterpolateHermite: %+v", got[0])
	}

	// Tiny damping should closely match undamped dead-reckoning via -Expm1(-d*dt)/d.
	srv.Update(id, netplay.EntityState{ComponentState: netplay.ComponentState{X: 100, VX: 60, VY: 0}})
	_ = srv.Step(3)
	cli.Poll()
	cli.SetInterpolationConfig(netplay.InterpolationConfig{
		MaxExtrapolationTicks:        4,
		ExtrapolationVelocityDamping: 1e-12,
	})
	ex := cli.Interpolate(5.0) // +2 ticks = 2/60s -> +2.0 units
	if !(math.Abs(float64(ex[0].X-102.0)) <= 1e-4) {
		t.Fatalf("small damping lost precision: got X=%f, want ~102.0", ex[0].X)
	}
}
