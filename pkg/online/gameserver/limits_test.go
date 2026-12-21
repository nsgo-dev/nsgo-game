package gameserver_test

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestGuardRateLimitDisconnectsOnePeerOnly(t *testing.T) {
	g := gameserver.NewGuard(gameserver.Limits{PacketsPerSecond: 10, BurstPackets: 10}, gameserver.LimitDisconnect)
	for i := 0; i < 10; i++ {
		if action, err := g.Check(1, netplay.Packet{Payload: make([]byte, 10)}); action != gameserver.GuardAllow || err != nil {
			t.Fatalf("packet %d = %v, %v", i, action, err)
		}
	}
	if action, err := g.Check(1, netplay.Packet{Payload: make([]byte, 10)}); action != gameserver.GuardDisconnect || err == nil {
		t.Fatalf("over-rate packet = %v, %v; want disconnect", action, err)
	}
	if action, err := g.Check(2, netplay.Packet{Payload: make([]byte, 10)}); action != gameserver.GuardAllow || err != nil {
		t.Fatalf("other peer = %v, %v; want allowed", action, err)
	}
	if g.Stats(1).Dropped == 0 {
		t.Fatal("over-rate peer has no dropped count")
	}
}

func TestGuardRejectsOversizedBeforeBuffering(t *testing.T) {
	g := gameserver.NewGuard(gameserver.Limits{MaxMessageSize: 100}, gameserver.LimitDisconnect)
	if action, err := g.Check(1, netplay.Packet{Payload: make([]byte, 100)}); action != gameserver.GuardAllow {
		t.Fatalf("100-byte packet = %v, %v", action, err)
	}
	action, err := g.Check(1, netplay.Packet{Payload: make([]byte, 101)})
	if action == gameserver.GuardAllow || !errors.Is(err, gameserver.ErrMessageTooLarge) {
		t.Fatalf("oversized packet = %v, %v", action, err)
	}
	stats := g.Stats(1)
	if stats.Bytes != 100 || stats.Dropped != 1 || stats.Violations != 1 {
		t.Fatalf("stats = %+v, want 100 bytes and one refused", stats)
	}
}

func TestGuardValidatorRejectsAndCountsPerPeer(t *testing.T) {
	// Under LimitThrottle, a Validate error rejects the bad packet while keeping the peer connected.
	gt := gameserver.NewGuard(gameserver.Limits{}, gameserver.LimitThrottle)
	gt.Validate = func(_ netplay.PeerID, p netplay.Packet) error {
		if string(p.Payload) == "bad" {
			return errors.New("speed hack")
		}
		return nil
	}
	if action, err := gt.Check(1, netplay.Packet{Payload: []byte("bad")}); action != gameserver.GuardThrottle || !errors.Is(err, gameserver.ErrInvalidInput) {
		t.Fatalf("throttle bad input = %v, %v", action, err)
	}
	if action, err := gt.Check(1, netplay.Packet{Payload: []byte("good")}); action != gameserver.GuardAllow || err != nil {
		t.Fatalf("throttle good input = %v, %v", action, err)
	}
	if gt.Stats(1).Violations != 1 {
		t.Fatalf("violations = %d, want 1", gt.Stats(1).Violations)
	}
	if gt.Stats(2).Violations != 0 {
		t.Fatal("violation leaked to another peer")
	}

	// Under LimitDisconnect (with MaxViolationScore == 0), Validate errors honor LimitDisconnect immediately.
	gd := gameserver.NewGuard(gameserver.Limits{}, gameserver.LimitDisconnect)
	gd.Validate = gt.Validate
	if action, err := gd.Check(1, netplay.Packet{Payload: []byte("bad")}); action != gameserver.GuardDisconnect || !errors.Is(err, gameserver.ErrInvalidInput) {
		t.Fatalf("disconnect bad input = %v, %v; want GuardDisconnect + ErrInvalidInput", action, err)
	}
	if action, err := gd.Check(1, netplay.Packet{Payload: []byte("good")}); action != gameserver.GuardDisconnect || !errors.Is(err, gameserver.ErrPeerDisconnected) {
		t.Fatalf("after disconnect = %v, %v; want GuardDisconnect + ErrPeerDisconnected", action, err)
	}
}

func TestGuardProgressiveStrikesAndDecay(t *testing.T) {
	now := time.Unix(1000, 0)
	var events []gameserver.ViolationEvent
	g := gameserver.NewGuard(gameserver.Limits{
		MaxViolationScore: 5,
		ViolationDecay:    1, // 1 point per second
	}, gameserver.LimitDisconnect)
	g.Now = func() time.Time { return now }
	g.OnViolation = func(ev gameserver.ViolationEvent) {
		events = append(events, ev)
	}
	g.Validate = func(_ netplay.PeerID, p netplay.Packet) error {
		switch string(p.Payload) {
		case "minor":
			return gameserver.Strike(2, "minor anomaly")
		case "major":
			return gameserver.Strike(4, "major cheat")
		}
		return nil
	}

	// Strike 1: +2 -> score 2 < 5 => throttle, stays connected.
	if action, err := g.Check(7, netplay.Packet{Payload: []byte("minor")}); action != gameserver.GuardThrottle || !errors.Is(err, gameserver.ErrInvalidInput) {
		t.Fatalf("first strike = %v, %v; want GuardThrottle", action, err)
	}
	if got := g.Score(7); got != 2 {
		t.Fatalf("score after strike 1 = %v, want 2", got)
	}

	// Advance 1.5s => score decays to 0.5.
	now = now.Add(1500 * time.Millisecond)
	if got := g.Score(7); got != 0.5 {
		t.Fatalf("decayed score = %v, want 0.5", got)
	}

	// Strike 2: +4 -> score 4.5 < 5 => still throttle.
	if action, _ := g.Check(7, netplay.Packet{Payload: []byte("major")}); action != gameserver.GuardThrottle {
		t.Fatalf("second strike = %v, want GuardThrottle (score 4.5 < 5)", action)
	}

	// External RecordViolation: +1 -> score 5.5 >= 5 => escalates to GuardDisconnect!
	if action := g.RecordViolation(7, gameserver.ViolationClockSkew, 1, "clock +15%"); action != gameserver.GuardDisconnect {
		t.Fatalf("third strike via RecordViolation = %v, want GuardDisconnect", action)
	}
	if len(events) != 3 {
		t.Fatalf("OnViolation emitted %d events, want 3", len(events))
	}
	if events[2].Action != gameserver.GuardDisconnect || events[2].Kind != gameserver.ViolationClockSkew || events[2].Score < 5 {
		t.Fatalf("final ViolationEvent = %+v", events[2])
	}
}

func TestGuardOnViolationEmitsBeforeHostDrainResetAndAuditsJSONL(t *testing.T) {
	dir := t.TempDir()
	aw, err := audit.Open(audit.Options{Dir: dir})
	if err != nil {
		t.Fatalf("audit.Open: %v", err)
	}

	var mu sync.Mutex
	var events []gameserver.ViolationEvent
	var statsDuringCallback gameserver.PeerStats

	g := gameserver.NewGuard(gameserver.Limits{
		MaxMessageSize: 8,
	}, gameserver.LimitDisconnect)
	auditHook := gameserver.ViolationAuditLogger(aw, func(p netplay.PeerID) string {
		return "acct-bad-peer"
	})
	g.OnViolation = func(ev gameserver.ViolationEvent) {
		mu.Lock()
		events = append(events, ev)
		statsDuringCallback = g.Stats(ev.Peer)
		mu.Unlock()
		auditHook(ev)
	}

	srv, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatalf("ListenWebSocket: %v", err)
	}
	defer func() { _ = srv.Close() }()

	rooms := gameserver.NewRooms()
	runner := &gameserver.Runner{}
	host := &gameserver.Host{
		Transport: srv,
		Guard:     g,
		Rooms:     rooms,
		Runner:    runner,
		Step:      5 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	hostDone := make(chan error, 1)
	go func() { hostDone <- host.Run(ctx) }()

	cli, err := netplay.DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		cancel()
		t.Fatalf("DialWebSocket: %v", err)
	}
	defer func() { _ = cli.Close() }()
	peerID := cli.LocalID()

	// Send an oversized packet so Guard triggers GuardDisconnect and Host.drain kicks + resets the peer.
	if err := cli.Send(1, netplay.ChannelReliableOrdered, make([]byte, 32)); err != nil {
		cancel()
		t.Fatalf("Send: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n > 0 && g.Stats(peerID).Violations == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-hostDone
	if err := aw.Close(); err != nil {
		t.Fatalf("audit.Close: %v", err)
	}

	mu.Lock()
	gotEvents := append([]gameserver.ViolationEvent(nil), events...)
	cbStats := statsDuringCallback
	mu.Unlock()

	if len(gotEvents) == 0 {
		t.Fatal("OnViolation never fired before Host.drain reset peer")
	}
	ev := gotEvents[0]
	if ev.Peer != peerID || ev.Action != gameserver.GuardDisconnect || ev.Kind != gameserver.ViolationMessageTooLarge {
		t.Fatalf("ViolationEvent = %+v", ev)
	}
	if ev.Stats.Violations != 1 || cbStats.Violations != 1 {
		t.Fatalf("OnViolation saw wiped stats: ev.Stats=%+v cbStats=%+v", ev.Stats, cbStats)
	}
	if after := g.Stats(peerID); after.Violations != 0 {
		t.Fatalf("Host.drain did not reset peer stats after disconnect: %+v", after)
	}

	// Verify the JSONL audit file recorded the disconnect violation.
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("audit files = %v, err=%v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if !strings.Contains(string(raw), `"action":"guard.disconnect"`) || !strings.Contains(string(raw), `"subject":"acct-bad-peer"`) {
		t.Fatalf("audit log missing guard.disconnect record:\n%s", raw)
	}
}

func TestGuardValidateReentrancyAndPanicSafety(t *testing.T) {
	now := time.Unix(1000, 0)
	g := gameserver.NewGuard(gameserver.Limits{
		MaxViolationScore: 5,
		ViolationDecay:    1,
	}, gameserver.LimitDisconnect)
	g.Now = func() time.Time { return now }

	var seenScore float64
	g.Validate = func(peer netplay.PeerID, p netplay.Packet) error {
		// Re-entering Guard methods from Validate must not deadlock.
		seenScore = g.Score(peer)
		_ = g.Stats(peer)
		switch string(p.Payload) {
		case "strike":
			return gameserver.Strike(2, "minor")
		case "panic":
			panic("boom inside validate")
		}
		return nil
	}

	if action, _ := g.Check(1, netplay.Packet{Payload: []byte("strike")}); action != gameserver.GuardThrottle {
		t.Fatalf("strike = %v, want GuardThrottle", action)
	}
	if action, err := g.Check(1, netplay.Packet{Payload: []byte("ok")}); action != gameserver.GuardAllow || err != nil {
		t.Fatalf("ok = %v, %v", action, err)
	}
	if seenScore != 2 {
		t.Fatalf("reentrant Score inside Validate = %v, want 2", seenScore)
	}

	// A panic inside Validate must not leave Guard's mutex permanently locked.
	didPanic := false
	func() {
		defer func() {
			if recover() != nil {
				didPanic = true
			}
		}()
		_, _ = g.Check(1, netplay.Packet{Payload: []byte("panic")})
	}()
	if !didPanic {
		t.Fatal("expected panic from Validate")
	}
	if action, err := g.Check(1, netplay.Packet{Payload: []byte("ok")}); action != gameserver.GuardAllow || err != nil {
		t.Fatalf("Check after Validate panic = %v, %v; want GuardAllow", action, err)
	}
}

func TestGuardNaNAndInfThresholdsCannotBypassDisconnect(t *testing.T) {
	now := time.Unix(1000, 0)
	for name, lim := range map[string]gameserver.Limits{
		"nan max score":   {MaxViolationScore: math.NaN(), MaxMessageSize: 4},
		"inf max score":   {MaxViolationScore: math.Inf(1), MaxMessageSize: 4},
		"nan decay":       {MaxViolationScore: 2, ViolationDecay: math.NaN(), MaxMessageSize: 4},
		"inf decay":       {MaxViolationScore: 2, ViolationDecay: math.Inf(1), MaxMessageSize: 4},
		"nan packet rate": {PacketsPerSecond: math.NaN(), BurstPackets: math.NaN(), MaxMessageSize: 4},
	} {
		t.Run(name, func(t *testing.T) {
			g := gameserver.NewGuard(lim, gameserver.LimitDisconnect)
			g.Now = func() time.Time { return now }
			action, err := g.Check(1, netplay.Packet{Payload: make([]byte, 16)})
			if action != gameserver.GuardDisconnect || !errors.Is(err, gameserver.ErrMessageTooLarge) {
				t.Fatalf("action=%v err=%v, want GuardDisconnect + ErrMessageTooLarge", action, err)
			}
			if score := g.Score(1); math.IsNaN(score) || math.IsInf(score, 0) || score <= 0 {
				t.Fatalf("score = %v, want finite positive score", score)
			}
		})
	}
}

func TestGuardThrottleRefills(t *testing.T) {
	now := time.Unix(0, 0)
	g := gameserver.NewGuard(gameserver.Limits{PacketsPerSecond: 1, BurstPackets: 1}, gameserver.LimitThrottle)
	g.Now = func() time.Time { return now }
	if action, _ := g.Check(1, netplay.Packet{}); action != gameserver.GuardAllow {
		t.Fatalf("first packet = %v", action)
	}
	if action, _ := g.Check(1, netplay.Packet{}); action != gameserver.GuardThrottle {
		t.Fatalf("second packet = %v, want throttle", action)
	}
	now = now.Add(time.Second)
	if action, err := g.Check(1, netplay.Packet{}); action != gameserver.GuardAllow || err != nil {
		t.Fatalf("packet after refill = %v, %v", action, err)
	}
}

func TestGuardPendingReliableLimit(t *testing.T) {
	g := gameserver.NewGuard(gameserver.Limits{MaxPendingReliable: 100}, gameserver.LimitDisconnect)
	if err := g.ReserveReliable(1, 60); err != nil {
		t.Fatal(err)
	}
	if err := g.ReserveReliable(1, 60); !errors.Is(err, gameserver.ErrPendingLimit) {
		t.Fatalf("second reserve = %v, want ErrPendingLimit", err)
	}
	g.ReleaseReliable(1, 60)
	if err := g.ReserveReliable(1, 60); err != nil {
		t.Fatal(err)
	}
}

func TestGuardRandomPacketsDoNotPanic(t *testing.T) {
	g := gameserver.NewGuard(gameserver.Limits{PacketsPerSecond: 100, BytesPerSecond: 1000, MaxMessageSize: 64}, gameserver.LimitDrop)
	for i := 0; i < 5000; i++ {
		peer := netplay.PeerID(i%7 + 1)
		_, _ = g.Check(peer, netplay.Packet{Payload: make([]byte, (i*37)%200)})
	}
}

func TestGuardRateLimitsOwnerUpdates(t *testing.T) {
	now := time.Unix(1000, 0)
	guard := gameserver.NewGuard(gameserver.Limits{
		OwnerUpdatesPerSecond: 2,
		BurstOwnerUpdates:     2,
	}, gameserver.LimitThrottle)
	guard.Now = func() time.Time { return now }

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvT := guard.WrapTransport(hub.AddPeer(1))
	cli2T := hub.AddPeer(2)
	cli3T := hub.AddPeer(3)

	srv := netplay.NewServerWorld(srvT)
	cli2 := netplay.NewClientWorld(cli2T, 1)
	cli3 := netplay.NewClientWorld(cli3T, 1)

	e2 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 0}}, netplay.Owner(2))
	e3 := srv.Spawn(netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 0}}, netplay.Owner(3))

	if err := srv.Step(1); err != nil {
		t.Fatal(err)
	}
	cli2.Poll()
	cli3.Poll()

	// Peer 2 sends 4 owner updates at the same timestamp; burst is 2 so the 3rd and 4th are rate-limited.
	// SnapshotAcks from cli2.Poll() do not consume the owner-update bucket.
	cli2.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 10}})
	cli2.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 20}})
	cli2.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 30}})
	cli2.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 40}})

	// Peer 3's owner update uses its own bucket and is unaffected.
	cli3.Publish(e3, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 77}})

	if err := srv.Step(2); err != nil {
		t.Fatal(err)
	}
	if e, _ := srv.Entity(e2); e.X != 20 {
		t.Fatalf("peer 2 entity X = %v, want 20 (3rd and 4th owner updates rate-limited)", e.X)
	}
	if e, _ := srv.Entity(e3); e.X != 77 {
		t.Fatalf("peer 3 entity X = %v, want 77", e.X)
	}
	if st := guard.Stats(2); st.Dropped != 2 {
		t.Fatalf("peer 2 dropped = %d, want 2", st.Dropped)
	}
	if st := guard.Stats(3); st.Dropped != 0 {
		t.Fatalf("peer 3 dropped = %d, want 0", st.Dropped)
	}

	// Advancing the clock by 1 second refills peer 2's bucket so the next owner update goes through.
	now = now.Add(time.Second)
	cli2.Publish(e2, netplay.EntityState{ComponentState: netplay.ComponentState{Kind: 1, X: 55}})
	if err := srv.Step(3); err != nil {
		t.Fatal(err)
	}
	if e, _ := srv.Entity(e2); e.X != 55 {
		t.Fatalf("peer 2 entity X after refill = %v, want 55", e.X)
	}
}
