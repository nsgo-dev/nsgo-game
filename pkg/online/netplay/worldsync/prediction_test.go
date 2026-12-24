package worldsync_test

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)

type pos2D struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}

type transform3D struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
}

type kinematic3D struct {
	X  float32 `json:"x"`
	Y  float32 `json:"y"`
	Z  float32 `json:"z"`
	VX float32 `json:"vx"`
	VY float32 `json:"vy"`
	VZ float32 `json:"vz"`
}

type move3DCmd struct {
	seq uint32
	dx  float32
	dy  float32
	dz  float32
}

func encodeMove3DCmd(cmd move3DCmd) []byte {
	buf := make([]byte, 1+16)
	buf[0] = 0xED
	binary.LittleEndian.PutUint32(buf[1:5], cmd.seq)
	binary.LittleEndian.PutUint32(buf[5:9], math.Float32bits(cmd.dx))
	binary.LittleEndian.PutUint32(buf[9:13], math.Float32bits(cmd.dy))
	binary.LittleEndian.PutUint32(buf[13:17], math.Float32bits(cmd.dz))
	return buf
}

func decodeMove3DCmd(b []byte) (move3DCmd, bool) {
	if len(b) != 17 || b[0] != 0xED {
		return move3DCmd{}, false
	}
	return move3DCmd{
		seq: binary.LittleEndian.Uint32(b[1:5]),
		dx:  math.Float32frombits(binary.LittleEndian.Uint32(b[5:9])),
		dy:  math.Float32frombits(binary.LittleEndian.Uint32(b[9:13])),
		dz:  math.Float32frombits(binary.LittleEndian.Uint32(b[13:17])),
	}, true
}

func TestWorldMirrorECSPrediction2DAnd3DUnder80msRTT20msJitter5PctLoss(t *testing.T) {
	// 40ms one-way latency = 80ms RTT, 20ms jitter, 5% packet loss.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:  40 * time.Millisecond,
		Jitter:   20 * time.Millisecond,
		LossRate: 0.05,
		Seed:     4409,
	})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)
	srvInTx := hub.AddPeer(10)
	cliInTx := hub.AddPeer(20)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	for _, w := range []*entities.World{srvWorld, cliWorld} {
		_ = entities.RegisterCodec[pos2D](w, "pos2d")
		_ = entities.RegisterCodec[transform3D](w, "transform3d")
	}

	makePrefabs := func() map[uint16]*entities.Prefab {
		hero := entities.NewPrefab("hero")
		entities.With(hero, pos2D{})
		entities.With(hero, transform3D{})
		return map[uint16]*entities.Prefab{1: hero}
	}

	srvNet := netplay.NewServerWorld(srvTx)
	cliNet := netplay.NewClientWorld(cliTx, 1)
	cliNet.SetTickRate(60)

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{Prefabs: makePrefabs()})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	if err := worldsync.Sync[pos2D](rep, worldsync.Always); err != nil {
		t.Fatal(err)
	}
	if err := worldsync.Sync[transform3D](rep, worldsync.Always); err != nil {
		t.Fatal(err)
	}

	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: makePrefabs()})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()
	if err := worldsync.Sync[pos2D](mirror, worldsync.Always, worldsync.Interpolate[pos2D]()); err != nil {
		t.Fatal(err)
	}
	if err := worldsync.Sync[transform3D](mirror, worldsync.Always, worldsync.Interpolate[transform3D]()); err != nil {
		t.Fatal(err)
	}
	if err := worldsync.SmoothPredicted[pos2D](mirror); err != nil {
		t.Fatal(err)
	}
	if err := worldsync.SmoothPredicted[transform3D](mirror); err != nil {
		t.Fatal(err)
	}
	mirror.SetReconciliationConfig(worldsync.ReconciliationConfig{
		SmoothingRate:     15,
		MaxSmoothDistance: 8.0,
		SnapEpsilon:       1e-4,
		MaxPendingInputs:  128,
	})

	srvHero, heroNetID, err := rep.Spawn(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Spawn a remote NPC too so we verify Interpolate skips the predicted hero while moving the NPC.
	srvNPC, npcNetID, err := rep.Spawn(1, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := rep.Step(1); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		hub.Advance(16 * time.Millisecond)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
		if _, ok := mirror.Entity(heroNetID); ok {
			break
		}
	}
	cliHero, ok := mirror.Entity(heroNetID)
	if !ok {
		t.Fatal("hero entity never spawned on WorldMirror")
	}

	applyMove := func(w *entities.World, e entities.Entity, cmd move3DCmd) {
		p2, _ := entities.Get[pos2D](w, e)
		entities.Set(w, e, pos2D{X: p2.X + cmd.dx, Y: p2.Y + cmd.dy})
		t3, _ := entities.Get[transform3D](w, e)
		entities.Set(w, e, transform3D{X: t3.X + cmd.dx, Y: t3.Y + cmd.dy, Z: t3.Z + cmd.dz})
	}

	const dt = float32(1.0 / 60.0)
	const stepDur = time.Second / 60
	var wantX, wantY, wantZ float64
	var maxSteadyErr float32

	// Phase 1: 90 ticks of matching 2D+3D prediction under 80ms RTT + 20ms jitter + 5% loss.
	for tick := uint32(2); tick <= 91; tick++ {
		cmd := move3DCmd{dx: 0.5, dy: 0.25, dz: -0.75}
		wantX += float64(cmd.dx)
		wantY += float64(cmd.dy)
		wantZ += float64(cmd.dz)

		seq := worldsync.PredictInput(mirror, heroNetID, 0, cmd, applyMove)
		cmd.seq = seq
		if err := cliInTx.Send(10, netplay.ChannelReliableOrdered, encodeMove3DCmd(cmd)); err != nil {
			t.Fatal(err)
		}

		// Move NPC on server so Interpolate has work to do.
		entities.Set(srvWorld, srvNPC, transform3D{X: float32(tick), Y: 0, Z: 0})

		for {
			pkt, ok := srvInTx.Recv()
			if !ok {
				break
			}
			in, valid := decodeMove3DCmd(pkt.Payload)
			if !valid {
				continue
			}
			applyMove(srvWorld, srvHero, in)
			rep.SetPeerInputSeq(2, in.seq)
		}
		if err := rep.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
		if mirror.Applied() > 0 {
			if e := mirror.LastReconcileError(); math.IsNaN(float64(e)) {
				t.Fatalf("tick %d: LastReconcileError = NaN", tick)
			} else if e > maxSteadyErr {
				maxSteadyErr = e
			}
		}
		// Interpolating at a past tick must NOT overwrite the locally predicted hero!
		mirror.Interpolate(float64(tick) - 4)
		mirror.StepPredictionSmoothing(dt)
	}

	// Drain in-flight packets.
	for tick := uint32(92); tick <= 115; tick++ {
		for {
			pkt, ok := srvInTx.Recv()
			if !ok {
				break
			}
			in, valid := decodeMove3DCmd(pkt.Payload)
			if !valid {
				continue
			}
			applyMove(srvWorld, srvHero, in)
			rep.SetPeerInputSeq(2, in.seq)
		}
		if err := rep.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
		mirror.StepPredictionSmoothing(dt)
	}

	if !(maxSteadyErr <= 1e-3) {
		t.Fatalf("expected zero steady-state ECS reconciliation error, got %f", maxSteadyErr)
	}
	if acked, ok := mirror.LastProcessedInputSeq(); !ok || acked != 90 {
		t.Fatalf("mirror.LastProcessedInputSeq = (%d, %v), want (90, true)", acked, ok)
	}
	if mirror.PendingPredictions(heroNetID) != 0 {
		t.Fatalf("pending = %d, want 0", mirror.PendingPredictions(heroNetID))
	}
	got3D, _ := entities.Get[transform3D](cliWorld, cliHero)
	if !(math.Abs(float64(got3D.X)-wantX) <= 1e-2) || !(math.Abs(float64(got3D.Y)-wantY) <= 1e-2) || !(math.Abs(float64(got3D.Z)-wantZ) <= 1e-2) {
		t.Fatalf("client 3D sim = %+v, want (%f, %f, %f)", *got3D, wantX, wantY, wantZ)
	}
	// Verify remote NPC is alive and mirrored.
	if _, ok := mirror.Entity(npcNetID); !ok {
		t.Fatal("remote NPC missing on mirror")
	}

	// Phase 2: Wall collision (sameBytes on server) — client predicts moving forward,
	// server refuses to move hero (Props unchanged!), echoes seq. Client MUST snap
	// exact sim back to wall instead of skipping decode due to sameBytes.
	wallPos := *got3D
	seqWall := worldsync.PredictInput(mirror, heroNetID, 0, move3DCmd{dx: 2.0, dy: 0, dz: 0}, applyMove)
	beforeWallRender, _ := worldsync.PredictedRenderState[transform3D](mirror, heroNetID)
	rep.SetPeerInputSeq(2, seqWall)
	reconciledWall := false
	for tick := uint32(116); tick <= 135; tick++ {
		if err := rep.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
		if acked, ok := mirror.LastProcessedInputSeq(); ok && acked == seqWall {
			reconciledWall = true
			break
		}
	}
	if !reconciledWall {
		t.Fatal("wall collision ack never reached mirror")
	}
	exactAfterWall, _ := entities.Get[transform3D](cliWorld, cliHero)
	if !(math.Abs(float64(exactAfterWall.X-wallPos.X)) <= 1e-3) {
		t.Fatalf("exact sim did not reconcile back to wall (sameBytes bug): got X=%f, want %f", exactAfterWall.X, wallPos.X)
	}
	// Visual render state should remain continuous with beforeWallRender (error=2 <= MaxSmoothDistance=8).
	renderImmediate, _ := worldsync.PredictedRenderState[transform3D](mirror, heroNetID)
	if !(math.Abs(float64(renderImmediate.X-beforeWallRender.X)) <= 1e-3) {
		t.Fatalf("expected smooth visual continuity on 3D wall pushback: immediate=%f prev=%f", renderImmediate.X, beforeWallRender.X)
	}
	for range 45 {
		mirror.StepPredictionSmoothing(dt)
	}
	renderSettled, _ := worldsync.PredictedRenderState[transform3D](mirror, heroNetID)
	if !(math.Abs(float64(renderSettled.X-wallPos.X)) <= 1e-3) {
		t.Fatalf("3D visual render state did not settle to wall: got %f, want %f", renderSettled.X, wallPos.X)
	}

	// Phase 3: Server teleports hero +30 Z (> MaxSmoothDistance=8) -> immediate visual snap.
	entities.Set(srvWorld, srvHero, transform3D{X: wallPos.X, Y: wallPos.Y, Z: wallPos.Z + 30})
	teleported := false
	for tick := uint32(136); tick <= 160; tick++ {
		if err := rep.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(stepDur)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
		if mirror.LastReconcileError() > 15 {
			teleported = true
			break
		}
	}
	if !teleported {
		t.Fatal("3D teleport never reconciled")
	}
	renderAfterTele, _ := worldsync.PredictedRenderState[transform3D](mirror, heroNetID)
	if !(math.Abs(float64(renderAfterTele.Z-(wallPos.Z+30))) <= 1e-3) {
		t.Fatalf("3D teleport above MaxSmoothDistance did not snap: render Z=%f want %f", renderAfterTele.Z, wallPos.Z+30)
	}
}

func TestWorldMirrorHermiteAndExtrapolation3D(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	for _, w := range []*entities.World{srvWorld, cliWorld} {
		_ = entities.RegisterCodec[transform3D](w, "t3")
		_ = entities.RegisterCodec[kinematic3D](w, "k3")
	}
	makePrefabs := func() map[uint16]*entities.Prefab {
		drone := entities.NewPrefab("drone")
		entities.With(drone, transform3D{})
		entities.With(drone, kinematic3D{})
		return map[uint16]*entities.Prefab{1: drone}
	}

	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	const tickRate = 20.0
	cliNet.SetTickRate(tickRate)

	rep, _ := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{Prefabs: makePrefabs()})
	defer rep.Close()
	_ = worldsync.Sync[transform3D](rep, worldsync.Always)
	_ = worldsync.Sync[kinematic3D](rep, worldsync.Always)

	mirror, _ := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: makePrefabs()})
	defer mirror.Close()
	_ = worldsync.Sync[transform3D](mirror, worldsync.Always, worldsync.Interpolate[transform3D]())
	_ = worldsync.Sync[kinematic3D](mirror, worldsync.Always,
		worldsync.WithHermite(func(a, b kinematic3D, dtSec float64, alpha float32) kinematic3D {
			u := float64(alpha)
			u2 := u * u
			u3 := u2 * u
			h00 := 2*u3 - 3*u2 + 1
			h10 := u3 - 2*u2 + u
			h01 := -2*u3 + 3*u2
			h11 := u3 - u2
			return kinematic3D{
				X:  float32(h00*float64(a.X) + h10*dtSec*float64(a.VX) + h01*float64(b.X) + h11*dtSec*float64(b.VX)),
				Y:  float32(h00*float64(a.Y) + h10*dtSec*float64(a.VY) + h01*float64(b.Y) + h11*dtSec*float64(b.VY)),
				Z:  float32(h00*float64(a.Z) + h10*dtSec*float64(a.VZ) + h01*float64(b.Z) + h11*dtSec*float64(b.VZ)),
				VX: a.VX + (b.VX-a.VX)*alpha,
				VY: a.VY + (b.VY-a.VY)*alpha,
				VZ: a.VZ + (b.VZ-a.VZ)*alpha,
			}
		}),
		worldsync.WithExtrapolate(func(latest kinematic3D, dtSec float64) kinematic3D {
			latest.X += latest.VX * float32(dtSec)
			latest.Y += latest.VY * float32(dtSec)
			latest.Z += latest.VZ * float32(dtSec)
			return latest
		}),
	)

	srvE, netID, err := rep.Spawn(1, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Curved 3D helix trajectory: (R*cos(wt), 10*t, R*sin(wt)).
	const (
		radius = 40.0
		omega  = 2.5
	)
	helixAt := func(sec float64) (transform3D, kinematic3D) {
		c, s := math.Cos(omega*sec), math.Sin(omega*sec)
		x, y, z := float32(radius*c), float32(10*sec), float32(radius*s)
		vx, vy, vz := float32(-radius*omega*s), float32(10), float32(radius*omega*c)
		return transform3D{X: x, Y: y, Z: z}, kinematic3D{X: x, Y: y, Z: z, VX: vx, VY: vy, VZ: vz}
	}

	for tick := uint32(0); tick <= 36; tick += 4 {
		t3, k3 := helixAt(float64(tick) / tickRate)
		entities.Set(srvWorld, srvE, t3)
		entities.Set(srvWorld, srvE, k3)
		_ = rep.Step(tick)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
	}
	cliE, _ := mirror.Entity(netID)

	var linErr, catmullErr, hermErr float64
	count := 0
	for rt := 5.0; rt < 31.0; rt += 1.0 {
		if int(rt)%4 == 0 {
			continue
		}
		want, _ := helixAt(rt / tickRate)
		mirror.Interpolate(rt)
		gotLin, _ := entities.Get[transform3D](cliWorld, cliE)
		linErr += math.Sqrt(float64((gotLin.X-want.X)*(gotLin.X-want.X) + (gotLin.Y-want.Y)*(gotLin.Y-want.Y) + (gotLin.Z-want.Z)*(gotLin.Z-want.Z)))

		mirror.InterpolateHermite(rt)
		gotCatmull, _ := entities.Get[transform3D](cliWorld, cliE)
		gotHerm, _ := entities.Get[kinematic3D](cliWorld, cliE)
		catmullErr += math.Sqrt(float64((gotCatmull.X-want.X)*(gotCatmull.X-want.X) + (gotCatmull.Y-want.Y)*(gotCatmull.Y-want.Y) + (gotCatmull.Z-want.Z)*(gotCatmull.Z-want.Z)))
		hermErr += math.Sqrt(float64((gotHerm.X-want.X)*(gotHerm.X-want.X) + (gotHerm.Y-want.Y)*(gotHerm.Y-want.Y) + (gotHerm.Z-want.Z)*(gotHerm.Z-want.Z)))
		count++
	}
	linErr /= float64(count)
	catmullErr /= float64(count)
	hermErr /= float64(count)

	if !(catmullErr*3 < linErr) {
		t.Fatalf("expected Catmull-Rom Hermite on Transform3D to beat linear by >3x: catmull=%f linear=%f", catmullErr, linErr)
	}
	if !(hermErr*10 < linErr) {
		t.Fatalf("expected velocity Hermite on Kinematic3D to beat linear by >10x: hermite=%f linear=%f", hermErr, linErr)
	}

	// Bounded extrapolation + smooth convergence on 3D entity through a packet-loss gap.
	mirror.SetInterpolationConfig(worldsync.InterpolationConfig{
		MaxExtrapolationTicks: 4,
		ConvergenceTicks:      4,
	})
	lastT3, lastK3 := helixAt(36.0 / tickRate)
	mirror.Interpolate(38.0) // +2 ticks = 0.1s
	exK, _ := entities.Get[kinematic3D](cliWorld, cliE)
	wantExX := lastK3.X + lastK3.VX*0.1
	if !(math.Abs(float64(exK.X-wantExX)) <= 1e-3) {
		t.Fatalf("3D custom extrapolated X = %f, want %f", exK.X, wantExX)
	}
	// Extrapolating far past MaxExtrapolationTicks=4 caps at 4 ticks (0.2s).
	mirror.Interpolate(50.0)
	exCapK, _ := entities.Get[kinematic3D](cliWorld, cliE)
	wantCapX := lastK3.X + lastK3.VX*0.2
	if !(math.Abs(float64(exCapK.X-wantCapX)) <= 1e-3) {
		t.Fatalf("3D bounded extrapolated X = %f, want capped %f", exCapK.X, wantCapX)
	}
	exCapT3, _ := entities.Get[transform3D](cliWorld, cliE)
	if !(exCapT3.Y > lastT3.Y) {
		t.Fatalf("3D auto-extrapolated Transform3D.Y did not advance: got %f, last %f", exCapT3.Y, lastT3.Y)
	}

	// Resume snapshots at tick 44 with a sudden course change, verify smooth convergence.
	entities.Set(srvWorld, srvE, transform3D{X: 0, Y: lastT3.Y + 4, Z: 0})
	entities.Set(srvWorld, srvE, kinematic3D{X: 0, Y: lastT3.Y + 4, Z: 0})
	_ = rep.Step(44)
	_ = mirror.Poll()

	mirror.Interpolate(40.0) // start of convergence -> should remain continuous at extrapolated pose
	conv0, _ := entities.Get[kinematic3D](cliWorld, cliE)
	if !(math.Abs(float64(conv0.X-exCapK.X)) <= 1e-2) {
		t.Fatalf("expected C0 continuity at 3D convergence start: got %f, want %f", conv0.X, exCapK.X)
	}
	mirror.Interpolate(44.0) // elapsed = 4 ticks == ConvergenceTicks -> fully converged to (0, lastY+4, 0)
	convDone, _ := entities.Get[kinematic3D](cliWorld, cliE)
	if !(math.Abs(float64(convDone.X)) <= 1e-3) || !(math.Abs(float64(convDone.Z)) <= 1e-3) {
		t.Fatalf("expected full 3D convergence to (0, _, 0), got %+v", *convDone)
	}
}

func TestWorldMirrorSmoothPredictedValidationAndWrapAround(t *testing.T) {
	type noFloat struct{ Tag int }

	if err := worldsync.SmoothPredicted[pos2D](nil); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("nil mirror err = %v, want ErrInvalidConfig", err)
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[pos2D](srvWorld, "p")
	_ = entities.RegisterCodec[pos2D](cliWorld, "p")
	prefab := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, pos2D{})
		return map[uint16]*entities.Prefab{1: p}
	}
	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefab()})
	defer rep.Close()
	_ = worldsync.Sync[pos2D](rep, worldsync.Always)
	mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: prefab()})
	defer mirror.Close()
	_ = worldsync.Sync[pos2D](mirror, worldsync.Always)

	if err := worldsync.SmoothPredicted[noFloat](mirror); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("no-float component err = %v, want ErrInvalidConfig", err)
	}
	if err := worldsync.SmoothPredicted[noFloat](mirror, worldsync.WithSmoothOps(worldsync.SmoothOps[noFloat]{})); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("empty SmoothOps err = %v, want ErrInvalidConfig", err)
	}
	if err := worldsync.SmoothPredicted[pos2D](mirror); err != nil {
		t.Fatal(err)
	}
	if err := worldsync.SmoothPredicted[pos2D](mirror); !errors.Is(err, worldsync.ErrDuplicateComponent) {
		t.Fatalf("duplicate SmoothPredicted err = %v, want ErrDuplicateComponent", err)
	}

	srvE, netID, _ := rep.Spawn(1, nil)
	_ = rep.Step(1)
	_ = mirror.Poll()

	apply := func(w *entities.World, e entities.Entity, dx float32) {
		p, _ := entities.Get[pos2D](w, e)
		entities.Set(w, e, pos2D{X: p.X + dx, Y: p.Y})
	}
	// Wrap-around sequences: 0xFFFFFFFF -> auto 1 -> auto 2.
	s1 := worldsync.PredictInput(mirror, netID, 0xFFFFFFFF, float32(4), apply)
	s2 := worldsync.PredictInput(mirror, netID, 0, float32(6), apply)
	if s1 != 0xFFFFFFFF || s2 != 1 {
		t.Fatalf("wrap sequences = (%#x, %#x), want (0xffffffff, 1)", s1, s2)
	}
	entities.Set(srvWorld, srvE, pos2D{X: 4})
	rep.SetPeerInputSeq(2, 0xFFFFFFFF)
	_ = rep.Step(2)
	_ = mirror.Poll()
	if mirror.PendingPredictions(netID) != 1 {
		t.Fatalf("pending at 0xffffffff = %d, want 1", mirror.PendingPredictions(netID))
	}
	entities.Set(srvWorld, srvE, pos2D{X: 10})
	rep.SetPeerInputSeq(2, 1)
	_ = rep.Step(3)
	_ = mirror.Poll()
	if mirror.PendingPredictions(netID) != 0 {
		t.Fatalf("pending after wrap = %d, want 0", mirror.PendingPredictions(netID))
	}

	// Non-finite dt guards.
	mirror.StepPredictionSmoothing(0)
	mirror.StepPredictionSmoothing(-1)
	mirror.StepPredictionSmoothing(float32(math.NaN()))
	mirror.StepPredictionSmoothing(float32(math.Inf(1)))

	mirror.ClearPrediction(netID)
	if mirror.PendingPredictions(netID) != 0 {
		t.Fatalf("expected 0 pending after ClearPrediction")
	}
}

func TestWorldMirrorPredictInputRejectsDuplicateStaleAndOutOfOrderSeq(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[pos2D](srvWorld, "p")
	_ = entities.RegisterCodec[pos2D](cliWorld, "p")
	prefabs := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, pos2D{})
		return map[uint16]*entities.Prefab{1: p}
	}
	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer rep.Close()
	_ = worldsync.Sync[pos2D](rep, worldsync.Always)
	mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer mirror.Close()
	_ = worldsync.Sync[pos2D](mirror, worldsync.Always)

	_, netID, _ := rep.Spawn(1, nil)
	rep.SetPeerInputSeq(2, 10)
	_ = rep.Step(1)
	_ = mirror.Poll()

	cliE, _ := mirror.Entity(netID)
	apply := func(w *entities.World, e entities.Entity, dx float32) {
		p, _ := entities.Get[pos2D](w, e)
		entities.Set(w, e, pos2D{X: p.X + dx, Y: p.Y})
	}

	if got := worldsync.PredictInput(mirror, netID, 10, float32(99), apply); got != 0 {
		t.Fatalf("already-acked seq 10 accepted: got %d", got)
	}
	if got := worldsync.PredictInput(mirror, netID, 9, float32(99), apply); got != 0 {
		t.Fatalf("stale seq 9 accepted: got %d", got)
	}
	if got := worldsync.PredictInput(mirror, netID, 11, float32(3), apply); got != 11 {
		t.Fatalf("valid seq 11 returned %d", got)
	}
	if got := worldsync.PredictInput(mirror, netID, 13, float32(4), apply); got != 13 {
		t.Fatalf("valid seq 13 returned %d", got)
	}
	if got := worldsync.PredictInput(mirror, netID, 13, float32(99), apply); got != 0 {
		t.Fatalf("duplicate seq 13 accepted: got %d", got)
	}
	if got := worldsync.PredictInput(mirror, netID, 12, float32(99), apply); got != 0 {
		t.Fatalf("out-of-order seq 12 accepted: got %d", got)
	}
	p, _ := entities.Get[pos2D](cliWorld, cliE)
	if p.X != 7 || mirror.PendingPredictions(netID) != 2 {
		t.Fatalf("world mutated on rejected sequences: X=%f pending=%d", p.X, mirror.PendingPredictions(netID))
	}
}

func TestWorldMirrorCustomWithLerpNotBypassedByHermiteOrExtrapolation(t *testing.T) {
	type quat4 struct {
		X float32 `json:"x"`
		Y float32 `json:"y"`
		Z float32 `json:"z"`
		W float32 `json:"w"`
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[quat4](srvWorld, "q")
	_ = entities.RegisterCodec[quat4](cliWorld, "q")
	prefabs := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, quat4{W: 1})
		return map[uint16]*entities.Prefab{1: p}
	}

	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer rep.Close()
	_ = worldsync.Sync[quat4](rep, worldsync.Always)

	mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer mirror.Close()

	slerpCalls := 0
	customSlerp := func(a, b quat4, alpha float32) quat4 {
		slerpCalls++
		dot := float64(a.X*b.X + a.Y*b.Y + a.Z*b.Z + a.W*b.W)
		if dot < 0 {
			dot = -dot
			b = quat4{-b.X, -b.Y, -b.Z, -b.W}
		}
		if dot > 1 {
			dot = 1
		}
		x := a.X + (b.X-a.X)*alpha
		y := a.Y + (b.Y-a.Y)*alpha
		z := a.Z + (b.Z-a.Z)*alpha
		w := a.W + (b.W-a.W)*alpha
		n := float32(math.Sqrt(float64(x*x + y*y + z*z + w*w)))
		return quat4{x / n, y / n, z / n, w / n}
	}
	if err := worldsync.Sync[quat4](mirror, worldsync.Always, worldsync.WithLerp(customSlerp)); err != nil {
		t.Fatal(err)
	}

	srvE, netID, _ := rep.Spawn(1, nil)
	angles := []float64{0, math.Pi / 4, math.Pi / 2, 3 * math.Pi / 4}
	for i, ang := range angles {
		entities.Set(srvWorld, srvE, quat4{Y: float32(math.Sin(ang / 2)), W: float32(math.Cos(ang / 2))})
		_ = rep.Step(uint32(i + 1))
		_ = mirror.Poll()
	}
	cliE, _ := mirror.Entity(netID)

	// Under InterpolateHermite, custom WithLerp must be called (not Euclidean Catmull-Rom).
	mirror.InterpolateHermite(2.5)
	if slerpCalls == 0 {
		t.Fatal("custom WithLerp was bypassed by auto-generated Catmull-Rom under InterpolateHermite")
	}
	qHerm, _ := entities.Get[quat4](cliWorld, cliE)
	norm := math.Sqrt(float64(qHerm.X*qHerm.X + qHerm.Y*qHerm.Y + qHerm.Z*qHerm.Z + qHerm.W*qHerm.W))
	if !(math.Abs(norm-1.0) <= 1e-4) {
		t.Fatalf("quaternion under InterpolateHermite not unit length: norm=%f (%+v)", norm, *qHerm)
	}

	// Under MaxExtrapolationTicks > 0, custom WithLerp without WithExtrapolate must hold latest (not Euclidean extrapolate).
	mirror.SetInterpolationConfig(worldsync.InterpolationConfig{MaxExtrapolationTicks: 4})
	wantLatest := quat4{Y: float32(math.Sin(3 * math.Pi / 8)), W: float32(math.Cos(3 * math.Pi / 8))}
	mirror.Interpolate(7.0)
	qEx, _ := entities.Get[quat4](cliWorld, cliE)
	if !(math.Abs(float64(qEx.Y-wantLatest.Y)) <= 1e-4) || !(math.Abs(float64(qEx.W-wantLatest.W)) <= 1e-4) {
		t.Fatalf("custom WithLerp quaternion was Euclidean-extrapolated: got %+v, want held latest %+v", *qEx, wantLatest)
	}
}

func TestWorldMirrorWithExtrapolateAloneAndNilValidation(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[pos2D](srvWorld, "p")
	_ = entities.RegisterCodec[pos2D](cliWorld, "p")
	prefabs := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, pos2D{})
		return map[uint16]*entities.Prefab{1: p}
	}

	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer rep.Close()
	_ = worldsync.Sync[pos2D](rep, worldsync.Always)

	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	cliNet.SetTickRate(10)
	mirror, _ := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer mirror.Close()

	if err := worldsync.Sync[pos2D](mirror, worldsync.Always, worldsync.WithExtrapolate[pos2D](nil)); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("WithExtrapolate(nil) err = %v, want ErrInvalidConfig", err)
	}
	if err := worldsync.Sync[pos2D](mirror, worldsync.Always, worldsync.WithHermite[pos2D](nil)); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("WithHermite(nil) err = %v, want ErrInvalidConfig", err)
	}

	// Register WithExtrapolate alone (without Interpolate() or WithInterpolation()):
	// it must enable sample tracking and invoke the custom extrapolator.
	if err := worldsync.Sync[pos2D](mirror, worldsync.Always, worldsync.WithExtrapolate(func(latest pos2D, dtSec float64) pos2D {
		return pos2D{X: latest.X + float32(20*dtSec), Y: latest.Y}
	})); err != nil {
		t.Fatal(err)
	}
	mirror.SetInterpolationConfig(worldsync.InterpolationConfig{MaxExtrapolationTicks: 3})

	srvE, netID, _ := rep.Spawn(1, nil)
	entities.Set(srvWorld, srvE, pos2D{X: 10})
	_ = rep.Step(1)
	_ = mirror.Poll()

	mirror.Interpolate(3.0) // +2 ticks at 10Hz = 0.2s -> +4.0 X
	cliE, _ := mirror.Entity(netID)
	got, _ := entities.Get[pos2D](cliWorld, cliE)
	if !(math.Abs(float64(got.X-14.0)) <= 1e-4) {
		t.Fatalf("WithExtrapolate alone got X=%f, want 14.0", got.X)
	}
}

func TestWorldMirrorClearsPredictionOnOwnershipLossAndPreservesServerOwned(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[pos2D](srvWorld, "p")
	_ = entities.RegisterCodec[pos2D](cliWorld, "p")
	prefabs := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, pos2D{})
		return map[uint16]*entities.Prefab{1: p}
	}

	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer rep.Close()
	_ = worldsync.Sync[pos2D](rep, worldsync.Always)
	mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: prefabs()})
	defer mirror.Close()
	_ = worldsync.Sync[pos2D](mirror, worldsync.Always)
	_ = hub.AddPeer(3)

	_, serverOwnedID, _ := rep.Spawn(1, nil)
	_, toPeerID, _ := rep.Spawn(1, nil, worldsync.WithOwnerPeer(2))
	_, toServerID, _ := rep.Spawn(1, nil, worldsync.WithOwnerPeer(2))
	_ = rep.Step(1)
	_ = mirror.Poll()

	apply := func(w *entities.World, e entities.Entity, dx float32) {
		p, _ := entities.Get[pos2D](w, e)
		entities.Set(w, e, pos2D{X: p.X + dx, Y: p.Y})
	}
	worldsync.PredictInput(mirror, serverOwnedID, 0, float32(5), apply)
	worldsync.PredictInput(mirror, toPeerID, 0, float32(5), apply)
	worldsync.PredictInput(mirror, toServerID, 0, float32(5), apply)

	rep.SetOwner(toPeerID, 3)
	rep.SetOwner(toServerID, 0)
	_ = rep.Step(2)
	_ = mirror.Poll()

	if mirror.PendingPredictions(serverOwnedID) != 1 {
		t.Fatalf("server-owned ECS prediction should be preserved, pending=%d", mirror.PendingPredictions(serverOwnedID))
	}
	if mirror.PendingPredictions(toPeerID) != 0 {
		t.Fatalf("ECS prediction not cleared after transfer to peer 3, pending=%d", mirror.PendingPredictions(toPeerID))
	}
	if mirror.PendingPredictions(toServerID) != 0 {
		t.Fatalf("ECS prediction not cleared after ownership returned to server, pending=%d", mirror.PendingPredictions(toServerID))
	}
}

func TestWorldMirrorClearPredictionRestoresAuthoritativeNonInterpolatedComponent(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[pos2D](srvWorld, "p")
	_ = entities.RegisterCodec[pos2D](cliWorld, "p")
	prefab := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, pos2D{})
		return map[uint16]*entities.Prefab{1: p}
	}
	rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefab()})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	if err := worldsync.Sync[pos2D](rep, worldsync.Always); err != nil {
		t.Fatal(err)
	}
	mirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: prefab()})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()
	if err := worldsync.Sync[pos2D](mirror, worldsync.Always); err != nil {
		t.Fatal(err)
	}

	_, netID, err := rep.Spawn(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.Step(1); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	cliE, ok := mirror.Entity(netID)
	if !ok {
		t.Fatal("entity never spawned on WorldMirror")
	}

	apply := func(w *entities.World, e entities.Entity, dx float32) {
		p, _ := entities.Get[pos2D](w, e)
		entities.Set(w, e, pos2D{X: p.X + dx, Y: p.Y})
	}
	worldsync.PredictInput(mirror, netID, 0, float32(4), apply)
	// The server never processes the input, so its bytes stay at X=0 while the client replays the pending input on top.
	if err := rep.Step(2); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	if p, _ := entities.Get[pos2D](cliWorld, cliE); p.X != 4 {
		t.Fatalf("predicted X = %f, want 4", p.X)
	}

	mirror.ClearPrediction(netID)
	if err := rep.Step(3); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	if p, _ := entities.Get[pos2D](cliWorld, cliE); p.X != 0 {
		t.Fatalf("X after ClearPrediction = %f, want authoritative 0", p.X)
	}
}

func TestWorldMirrorLostOwnershipDropRestoresAuthoritativeNonInterpolatedComponent(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[pos2D](srvWorld, "p")
	_ = entities.RegisterCodec[pos2D](cliWorld, "p")
	prefab := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("p")
		entities.With(p, pos2D{})
		return map[uint16]*entities.Prefab{1: p}
	}
	rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: prefab()})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	if err := worldsync.Sync[pos2D](rep, worldsync.Always); err != nil {
		t.Fatal(err)
	}
	mirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: prefab()})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()
	if err := worldsync.Sync[pos2D](mirror, worldsync.Always); err != nil {
		t.Fatal(err)
	}

	// Another peer owns the entity, so Poll drops any prediction this client starts on it without an owner change.
	_, netID, err := rep.Spawn(1, nil, worldsync.WithOwnerPeer(3))
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.Step(1); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	cliE, ok := mirror.Entity(netID)
	if !ok {
		t.Fatal("entity never spawned on WorldMirror")
	}

	worldsync.PredictInput(mirror, netID, 0, float32(4), func(w *entities.World, e entities.Entity, dx float32) {
		p, _ := entities.Get[pos2D](w, e)
		entities.Set(w, e, pos2D{X: p.X + dx, Y: p.Y})
	})
	if p, _ := entities.Get[pos2D](cliWorld, cliE); p.X != 4 {
		t.Fatalf("predicted X = %f, want 4", p.X)
	}
	if err := rep.Step(2); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	if p, _ := entities.Get[pos2D](cliWorld, cliE); p.X != 0 {
		t.Fatalf("X after Poll dropped the unowned prediction = %f, want authoritative 0", p.X)
	}
}
