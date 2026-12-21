package netplay_test

import (
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestSnapshotBroadcasterRingBoundsAndByteCap(t *testing.T) {
	b := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate: 60,
		MaxTicks: 10,
		MaxBytes: 1200,
		Epoch:    7,
	})

	// Single frame exceeding MaxBytes is refused without mutating buffer.
	huge := []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{Props: make([]byte, 2000)}}}
	if err := b.Record(1, huge); !errors.Is(err, netplay.ErrSnapshotTooLarge) {
		t.Fatalf("oversized Record = %v, want ErrSnapshotTooLarge", err)
	}
	if b.BufferedTicks() != 0 || b.BufferedBytes() != 0 {
		t.Fatalf("buffer mutated on oversized frame: ticks=%d bytes=%d", b.BufferedTicks(), b.BufferedBytes())
	}

	// Recording many frames respects BOTH MaxTicks and MaxBytes strictly.
	for tick := uint32(1); tick <= 30; tick++ {
		ents := []netplay.EntityState{{
			ID: 1,
			ComponentState: netplay.ComponentState{
				X:     float32(tick),
				Props: make([]byte, 128),
			},
		}}
		if err := b.Record(tick, ents); err != nil {
			t.Fatalf("Record(%d): %v", tick, err)
		}
		if b.BufferedTicks() > 10 {
			t.Fatalf("tick %d: BufferedTicks=%d exceeds MaxTicks=10", tick, b.BufferedTicks())
		}
		if b.BufferedBytes() > 1200 {
			t.Fatalf("tick %d: BufferedBytes=%d exceeds MaxBytes=1200", tick, b.BufferedBytes())
		}
	}
	if st := b.Stats(); st.EvictedTicks == 0 {
		t.Fatalf("expected evictions under byte cap, stats=%+v", st)
	}
}

func TestSnapshotBroadcasterAntiGhostingDelayAndClientWorld(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	delayedSpecTx := hub.AddPeer(20)
	liveSpecTx := hub.AddPeer(21)
	lateSpecTx := hub.AddPeer(22)

	sw := netplay.NewServerWorld(serverTx)
	sw.SetEpoch(42)
	entID := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 0}})

	delayedClient := netplay.NewClientWorld(delayedSpecTx, 1)
	liveClient := netplay.NewClientWorld(liveSpecTx, 1)
	lateClient := netplay.NewClientWorld(lateSpecTx, 1)

	// 10 ticks delay (e.g. anti-ghosting window).
	b := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:   60,
		MaxTicks:   120,
		DelayTicks: 10,
	})
	b.AddSpectator(20)                  // default 10-tick delay
	b.AddSpectatorWithDelayTicks(21, 0) // live observer

	// Run ticks 1..10: delayed spectator MUST NOT receive any snapshot (no live leak!).
	var delayedTicks []uint32
	for tick := uint32(1); tick <= 10; tick++ {
		sw.Update(entID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick * 10)}})
		if err := b.RecordWorld(sw, tick); err != nil {
			t.Fatal(err)
		}
		if err := b.StepSpectators(serverTx); err != nil {
			t.Fatal(err)
		}
		hub.Advance(0)
		if n := delayedClient.Poll(); n != 0 {
			t.Fatalf("tick %d: delayed spectator received %d snapshots before delay elapsed", tick, n)
		}
		if n := liveClient.Poll(); n != 1 {
			t.Fatalf("tick %d: live spectator received %d snapshots, want 1", tick, n)
		}
		if lt, ok := liveClient.LatestTick(); !ok || lt != tick {
			t.Fatalf("live spectator tick = (%d, %v), want %d", lt, ok, tick)
		}
	}

	// Run ticks 11..20: delayed spectator receives ticks 1..10 in strict ascending order.
	for tick := uint32(11); tick <= 20; tick++ {
		sw.Update(entID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick * 10)}})
		if err := b.RecordWorld(sw, tick); err != nil {
			t.Fatal(err)
		}
		if tick == 15 {
			// Late-joining spectator joins at live tick 15; must start at tick 5 (15-10), never leaking tick 15.
			b.AddSpectator(22)
		}
		if err := b.StepSpectators(serverTx); err != nil {
			t.Fatal(err)
		}
		hub.Advance(0)
		if delayedClient.Poll() > 0 {
			if lt, ok := delayedClient.LatestTick(); ok {
				delayedTicks = append(delayedTicks, lt)
				e, _ := delayedClient.Entity(entID)
				if e.X != float32(lt*10) {
					t.Fatalf("delayed entity X at tick %d = %v, want %v", lt, e.X, float32(lt*10))
				}
			}
		}
		if tick == 15 {
			if lateClient.Poll() != 1 {
				t.Fatal("late spectator did not receive initial delayed frame")
			}
			if lt, ok := lateClient.LatestTick(); !ok || lt != 5 {
				t.Fatalf("late spectator initial tick = (%d, %v), want 5", lt, ok)
			}
		}
	}

	wantDelayed := []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if !slices.Equal(delayedTicks, wantDelayed) {
		t.Fatalf("delayed ticks = %v, want %v", delayedTicks, wantDelayed)
	}
}

func TestSnapshotBroadcasterKillcamPlaybackControlAndLiveIsolation(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	playerLiveTx := hub.AddPeer(2)

	// Separate transport for killcam replay channel (or a separate Router kind in a real app).
	kcHub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	kcServerTx := kcHub.AddPeer(1)
	kcClientTx := kcHub.AddPeer(2)

	sw := netplay.NewServerWorld(serverTx)
	sw.SetEpoch(100)
	liveClient := netplay.NewClientWorld(playerLiveTx, 1)
	kcClient := netplay.NewClientWorld(kcClientTx, 1)

	entID := sw.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1}})
	b := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate: 10, // 10 ticks/sec so 5s = 50 ticks, 0.5s = 5 ticks
		MaxTicks: 100,
	})

	// Run 20 live ticks with player 2 acking and echoing input sequences.
	for tick := uint32(1); tick <= 20; tick++ {
		sw.SetPeerInputSeq(2, tick*3)
		sw.Update(entID, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: float32(tick)}})
		if err := sw.Step(tick); err != nil {
			t.Fatal(err)
		}
		hub.Advance(0)
		liveClient.Poll()
		hub.Advance(0)
		if err := b.RecordWorld(sw, tick); err != nil {
			t.Fatal(err)
		}
	}
	// Let server process player 2's latest ack.
	if err := sw.Step(21); err != nil {
		t.Fatal(err)
	}
	ackedBefore, hasAckBefore := sw.PeerAckedTick(2)
	inputBefore, hasInputBefore := sw.PeerInputSeq(2)

	// Start a 5-tick killcam (last 0.5s at 10Hz => ticks 16..20) at half speed (0.5).
	clip, err := b.StartKillcam(2, netplay.KillcamOptions{
		Duration: 500 * time.Millisecond,
		Speed:    0.5,
	})
	if err != nil {
		t.Fatalf("StartKillcam: %v", err)
	}
	if clip.Len() != 5 || clip.StartTick != 16 || clip.EndTick != 20 {
		t.Fatalf("clip = start:%d end:%d len:%d, want 16..20 (5)", clip.StartTick, clip.EndTick, clip.Len())
	}
	if clip.Epoch == sw.Epoch() {
		t.Fatalf("killcam epoch %d collided with live epoch %d", clip.Epoch, sw.Epoch())
	}
	if !b.KillcamActive(2) {
		t.Fatal("KillcamActive(2) = false")
	}

	// Pause stops frame emission while keeping the session active.
	if !b.SetKillcamPaused(2, true) {
		t.Fatal("SetKillcamPaused failed")
	}
	if _, ok, err := b.StepKillcam(2, kcServerTx); ok || err != nil {
		t.Fatalf("paused StepKillcam emitted=(%v, %v)", ok, err)
	}
	b.SetKillcamPaused(2, false)

	// Step through killcam at 0.5x speed: should emit 5 frames in ascending order (16..20) across ~9 steps.
	var played []uint32
	for step := range 20 {
		frame, ok, err := b.StepKillcam(2, kcServerTx)
		if err != nil {
			t.Fatalf("StepKillcam step %d: %v", step, err)
		}
		if ok {
			played = append(played, frame.Tick)
			kcHub.Advance(0)
			if kcClient.Poll() != 1 {
				t.Fatalf("killcam client did not apply frame tick %d", frame.Tick)
			}
			e, _ := kcClient.Entity(entID)
			if e.X != float32(frame.Tick) {
				t.Fatalf("killcam entity X = %v, want %v", e.X, float32(frame.Tick))
			}
			if frame.Done {
				break
			}
		}
	}
	if !slices.Equal(played, []uint32{16, 17, 18, 19, 20}) {
		t.Fatalf("played killcam ticks = %v, want [16 17 18 19 20]", played)
	}
	if b.KillcamActive(2) {
		t.Fatal("killcam session remained active after final frame")
	}

	// Live ServerWorld peer ack & input sequence state are 100% untouched.
	ackedAfter, hasAckAfter := sw.PeerAckedTick(2)
	inputAfter, hasInputAfter := sw.PeerInputSeq(2)
	if ackedBefore != ackedAfter || hasAckBefore != hasAckAfter || inputBefore != inputAfter || hasInputBefore != hasInputAfter {
		t.Fatalf("live peer state mutated by killcam: ack (%d,%v)->(%d,%v) seq (%d,%v)->(%d,%v)",
			ackedBefore, hasAckBefore, ackedAfter, hasAckAfter,
			inputBefore, hasInputBefore, inputAfter, hasInputAfter)
	}

	// Test seek & clean cancellation.
	if _, err := b.StartKillcam(2, netplay.KillcamOptions{Ticks: 5}); err != nil {
		t.Fatal(err)
	}
	if !b.SeekKillcam(2, 3) {
		t.Fatal("SeekKillcam(2, 3) failed")
	}
	frame, ok, err := b.StepKillcam(2, nil)
	if err != nil || !ok || frame.Tick != 19 {
		t.Fatalf("seeked frame = (%+v, %v, %v), want tick 19", frame, ok, err)
	}
	if !b.StopKillcam(2) || b.KillcamActive(2) {
		t.Fatal("StopKillcam did not cancel session")
	}
}

func TestSnapshotBroadcasterWraparoundAndRace(t *testing.T) {
	b := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:   60,
		MaxTicks:   32,
		DelayTicks: 3,
		Epoch:      1,
	})
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	specTx := hub.AddPeer(2)
	client := netplay.NewClientWorld(specTx, 1)
	b.AddSpectator(2)

	start := uint32(math.MaxUint32 - 4)
	var got []uint32
	for i := uint32(0); i < 10; i++ {
		tick := start + i
		if err := b.Record(tick, []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{X: float32(i)}}}); err != nil {
			t.Fatal(err)
		}
		if err := b.StepSpectators(serverTx); err != nil {
			t.Fatal(err)
		}
		hub.Advance(0)
		if client.Poll() > 0 {
			lt, _ := client.LatestTick()
			got = append(got, lt)
		}
	}
	if len(got) != 7 || got[0] != start || got[len(got)-1] != start+6 {
		t.Fatalf("wraparound delayed ticks = %v, want 7 ticks from %d to %d", got, start, start+6)
	}

	// Concurrent stress test under -race.
	bRace := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:   60,
		MaxTicks:   64,
		DelayTicks: 2,
		Epoch:      9,
	})
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for tick := uint32(1); tick <= 100; tick++ {
			_ = bRace.Record(tick, []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{X: float32(tick)}}})
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 50 {
			p := netplay.PeerID(10 + i%4)
			bRace.AddSpectator(p)
			_ = bRace.StepSpectators(serverTx)
			if i%5 == 0 {
				bRace.RemoveSpectator(p)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 30 {
			p := netplay.PeerID(20 + i%3)
			_, _ = bRace.StartKillcam(p, netplay.KillcamOptions{Ticks: 4})
			_, _ = bRace.StepAllKillcams(nil)
			bRace.StopKillcam(p)
		}
	}()
	wg.Wait()
}

func TestSnapshotBroadcasterSplitPartsEpochResetAndUnderrun(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	specTx := hub.AddPeer(2)
	kcHub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	kcServerTx := kcHub.AddPeer(1)
	kcClientTx := kcHub.AddPeer(2)

	specClient := netplay.NewClientWorld(specTx, 1)
	kcClient := netplay.NewClientWorld(kcClientTx, 1)

	// Force multi-part splitting with a small MaxSnapshotSize (256B minimum).
	b := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:        60,
		MaxTicks:        8,
		MaxBytes:        1 << 20,
		DelayTicks:      2,
		MaxSnapshotSize: 256,
		Epoch:           10,
	})
	b.AddSpectator(2)

	makeBigWorld := func(tick uint32) []netplay.EntityState {
		ents := make([]netplay.EntityState, 12)
		for i := range ents {
			ents[i] = netplay.EntityState{
				ID: netplay.EntityID(i + 1),
				ComponentState: netplay.ComponentState{
					Kind:  1,
					X:     float32(tick + uint32(i)),
					Props: make([]byte, 40),
				},
			}
		}
		return ents
	}

	for tick := uint32(1); tick <= 5; tick++ {
		if err := b.Record(tick, makeBigWorld(tick)); err != nil {
			t.Fatalf("Record(%d): %v", tick, err)
		}
	}
	if err := b.StepSpectators(serverTx); err != nil {
		t.Fatal(err)
	}
	hub.Advance(0)
	if n := specClient.Poll(); n != 1 {
		t.Fatalf("multi-part delayed spectator Poll = %d, want 1", n)
	}
	if lt, ok := specClient.LatestTick(); !ok || lt != 3 {
		t.Fatalf("multi-part delayed spectator tick = (%d, %v), want 3", lt, ok)
	}

	// Start killcam, then switch broadcaster epoch: in-flight killcam must keep playing its captured multi-part frames.
	if _, err := b.StartKillcam(2, netplay.KillcamOptions{Ticks: 3}); err != nil {
		t.Fatal(err)
	}
	b.SetEpoch(11)
	if b.BufferedTicks() != 0 {
		t.Fatalf("BufferedTicks after SetEpoch = %d, want 0", b.BufferedTicks())
	}
	var kcTicks []uint32
	for {
		f, ok, err := b.StepKillcam(2, kcServerTx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		kcTicks = append(kcTicks, f.Tick)
		kcHub.Advance(0)
		if kcClient.Poll() != 1 {
			t.Fatalf("killcam client failed to reassemble multi-part tick %d", f.Tick)
		}
		if f.Done {
			break
		}
	}
	if !slices.Equal(kcTicks, []uint32{3, 4, 5}) {
		t.Fatalf("killcam ticks across epoch change = %v, want [3 4 5]", kcTicks)
	}

	// Anti-ghosting underrun: if ring capacity < delayTicks, never leak a newer tick.
	bShort := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:   60,
		MaxTicks:   2,
		DelayTicks: 5,
		Epoch:      1,
	})
	for tick := uint32(1); tick <= 10; tick++ {
		if err := bShort.Record(tick, []netplay.EntityState{{ID: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	bShort.AddSpectator(2)
	if _, sent, err := bShort.StepSpectator(2, serverTx); err != nil || sent {
		t.Fatalf("underrun leaked live tick: sent=%v err=%v", sent, err)
	}
	if st := bShort.Stats(); st.SpectatorUnderruns != 1 {
		t.Fatalf("SpectatorUnderruns = %d, want 1", st.SpectatorUnderruns)
	}
}

func TestSnapshotBroadcasterReviewRegressions(t *testing.T) {
	// 1. Extreme finite Speed (1e19, MaxFloat64) must never overflow int conversion or panic.
	b := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:        60,
		MaxTicks:        128,
		MaxSnapshotSize: -100, // negative falls back to DefaultMaxSnapshotSize
		Epoch:           5,
	})
	props := []byte("original")
	for tick := uint32(1); tick <= 10; tick++ {
		if err := b.Record(tick, []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{X: float32(tick), Props: props}}}); err != nil {
			t.Fatal(err)
		}
	}
	// Mutating caller's Props slice after Record must not affect buffered frames.
	props[0] = 'X'
	clipCheck, err := b.CaptureKillcam(netplay.KillcamOptions{Ticks: 2})
	if err != nil {
		t.Fatal(err)
	}
	if string(clipCheck.Frames[0].Entities[0].Props) != "original" {
		t.Fatalf("caller Props mutation leaked into broadcaster: %q", clipCheck.Frames[0].Entities[0].Props)
	}

	for _, spd := range []float64{1e19, math.MaxFloat64} {
		if _, err := b.StartKillcam(2, netplay.KillcamOptions{Ticks: 5, Speed: spd}); err != nil {
			t.Fatalf("StartKillcam speed=%g: %v", spd, err)
		}
		frame, ok, err := b.StepKillcam(2, nil)
		if err != nil || !ok || !frame.Done {
			t.Fatalf("extreme speed %g StepKillcam = (done=%v, ok=%v, err=%v), want done=true ok=true err=nil", spd, frame.Done, ok, err)
		}
		if b.KillcamActive(2) {
			t.Fatalf("extreme speed %g left killcam active", spd)
		}
	}

	// StartKillcam & SetKillcamSpeed & SeekKillcam input validation.
	if _, err := b.StartKillcam(0, netplay.KillcamOptions{Ticks: 3}); !errors.Is(err, netplay.ErrInvalidKillcam) {
		t.Fatalf("peer=0 StartKillcam = %v, want ErrInvalidKillcam", err)
	}
	for _, bad := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := b.StartKillcam(2, netplay.KillcamOptions{Ticks: 3, Speed: bad}); !errors.Is(err, netplay.ErrInvalidKillcam) {
			t.Fatalf("bad speed %v StartKillcam = %v, want ErrInvalidKillcam", bad, err)
		}
	}
	returnedClip, err := b.StartKillcam(3, netplay.KillcamOptions{Ticks: 5, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []float64{0, -0.5, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if b.SetKillcamSpeed(3, bad) {
			t.Fatalf("SetKillcamSpeed accepted invalid speed %v", bad)
		}
	}
	if b.SeekKillcam(3, -1) || b.SeekKillcam(3, 5) || b.SeekKillcam(999, 0) {
		t.Fatal("SeekKillcam accepted out-of-range index or unknown peer")
	}

	// Mutating the returned *KillcamClip concurrently with StepKillcam must not race or corrupt playback.
	var kcWg sync.WaitGroup
	kcWg.Add(1)
	go func() {
		defer kcWg.Done()
		for i := range returnedClip.Frames {
			returnedClip.Frames[i].Tick = 999999
			if len(returnedClip.Frames[i].Payloads) > 0 && len(returnedClip.Frames[i].Payloads[0]) > 0 {
				returnedClip.Frames[i].Payloads[0][0] = 0xFF
			}
			if len(returnedClip.Frames[i].Entities) > 0 {
				returnedClip.Frames[i].Entities[0].X = -1
			}
		}
		returnedClip.Frames = nil
	}()
	var gotTicks []uint32
	for {
		f, ok, err := b.StepKillcam(3, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		gotTicks = append(gotTicks, f.Tick)
		if f.Done {
			break
		}
	}
	kcWg.Wait()
	if !slices.Equal(gotTicks, []uint32{6, 7, 8, 9, 10}) {
		t.Fatalf("mutated returned clip affected playback: got %v, want [6 7 8 9 10]", gotTicks)
	}

	// CaptureKillcam with opts.Ticks > math.MaxUint32/2 must return all buffered frames without wrapping.
	hugeClip, err := b.CaptureKillcam(netplay.KillcamOptions{Ticks: int(math.MaxUint32)})
	if err != nil {
		t.Fatal(err)
	}
	if hugeClip.Len() != 10 || hugeClip.StartTick != 1 || hugeClip.EndTick != 10 {
		t.Fatalf("huge opts.Ticks clip = start:%d end:%d len:%d, want 1..10 (10)", hugeClip.StartTick, hugeClip.EndTick, hugeClip.Len())
	}

	// Extreme BufferDuration / DelayTicks must clamp maxTicks cleanly without OOM.
	bHuge := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:       60,
		BufferDuration: 100000 * time.Hour,
		DelayTicks:     math.MaxUint32 / 2,
		MaxBytes:       4096,
	})
	if err := bHuge.Record(1, []netplay.EntityState{{ID: 1}}); err != nil {
		t.Fatalf("bHuge Record: %v", err)
	}

	// Bounded catch-up when a spectator falls far behind + concurrent StepSpectator serialization.
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	serverTx := hub.AddPeer(1)
	specTx := hub.AddPeer(2)
	bCatch := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:   60,
		MaxTicks:   200,
		DelayTicks: 5,
		Epoch:      1,
	})
	bCatch.AddSpectator(2)
	for tick := uint32(1); tick <= 10; tick++ {
		_ = bCatch.Record(tick, []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{X: float32(tick)}}})
	}
	// First step delivers tick 5.
	if tick, sent, err := bCatch.StepSpectator(2, serverTx); err != nil || !sent || tick != 5 {
		t.Fatalf("initial StepSpectator = (%d, %v, %v), want (5, true, nil)", tick, sent, err)
	}
	hub.Advance(0)
	for _, ok := specTx.Recv(); ok; _, ok = specTx.Recv() {
	}

	// Advance 60 ticks without stepping spectator 2: must fast-forward in 1 frame (tick 65) instead of bursting 60 frames.
	for tick := uint32(11); tick <= 70; tick++ {
		_ = bCatch.Record(tick, []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{X: float32(tick)}}})
	}
	beforeFrames := bCatch.Stats().SpectatorFramesSent
	if tick, sent, err := bCatch.StepSpectator(2, serverTx); err != nil || !sent || tick != 65 {
		t.Fatalf("far-behind StepSpectator = (%d, %v, %v), want (65, true, nil)", tick, sent, err)
	}
	if sentDelta := bCatch.Stats().SpectatorFramesSent - beforeFrames; sentDelta != 1 {
		t.Fatalf("far-behind StepSpectator sent %d frames, want 1 fast-forward frame", sentDelta)
	}

	// Concurrent StepSpectator on the same peer must never send duplicate ticks or regress cursor.
	var stepWg sync.WaitGroup
	var tickMu sync.Mutex
	seenTicks := make(map[uint32]int)
	for tick := uint32(71); tick <= 90; tick++ {
		_ = bCatch.Record(tick, []netplay.EntityState{{ID: 1, ComponentState: netplay.ComponentState{X: float32(tick)}}})
		for range 4 {
			stepWg.Add(1)
			go func() {
				defer stepWg.Done()
				if last, ok, err := bCatch.StepSpectator(2, serverTx); err == nil && ok {
					tickMu.Lock()
					seenTicks[last]++
					tickMu.Unlock()
				}
			}()
		}
		stepWg.Wait()
	}
	for tick, count := range seenTicks {
		if count != 1 {
			t.Fatalf("concurrent StepSpectator sent tick %d %d times, want 1", tick, count)
		}
	}

	// Active spectator underrun increments SpectatorUnderruns when eviction drops frames past cutoffTick.
	bUnderrun := netplay.NewSnapshotBroadcaster(netplay.SnapshotBroadcasterConfig{
		TickRate:   60,
		MaxTicks:   2,
		DelayTicks: 1,
		Epoch:      1,
	})
	bUnderrun.AddSpectator(2)
	_ = bUnderrun.Record(1, []netplay.EntityState{{ID: 1}})
	_ = bUnderrun.Record(2, []netplay.EntityState{{ID: 1}})
	if tick, sent, err := bUnderrun.StepSpectator(2, serverTx); err != nil || !sent || tick != 1 {
		t.Fatalf("active spectator initial step = (%d, %v, %v)", tick, sent, err)
	}
	// Raise spectator delay past MaxTicks so eviction leaves no frame <= cutoffTick.
	bUnderrun.AddSpectatorWithDelayTicks(2, 5)
	for tick := uint32(3); tick <= 10; tick++ {
		_ = bUnderrun.Record(tick, []netplay.EntityState{{ID: 1}})
	}
	if _, sent, err := bUnderrun.StepSpectator(2, serverTx); err != nil || sent {
		t.Fatalf("active spectator underrun leaked live tick: sent=%v err=%v", sent, err)
	}
	if st := bUnderrun.Stats(); st.SpectatorUnderruns != 1 {
		t.Fatalf("active SpectatorUnderruns = %d, want 1", st.SpectatorUnderruns)
	}
}
