package gameserver_test

import (
	"errors"
	"testing"
	"time"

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
	g := gameserver.NewGuard(gameserver.Limits{}, gameserver.LimitDisconnect)
	g.Validate = func(_ netplay.PeerID, p netplay.Packet) error {
		if string(p.Payload) == "bad" {
			return errors.New("speed hack")
		}
		return nil
	}
	if _, err := g.Check(1, netplay.Packet{Payload: []byte("bad")}); !errors.Is(err, gameserver.ErrInvalidInput) {
		t.Fatalf("bad input = %v", err)
	}
	if action, err := g.Check(1, netplay.Packet{Payload: []byte("good")}); action != gameserver.GuardAllow || err != nil {
		t.Fatalf("good input = %v, %v", action, err)
	}
	if g.Stats(1).Violations != 1 {
		t.Fatalf("violations = %d, want 1", g.Stats(1).Violations)
	}
	if g.Stats(2).Violations != 0 {
		t.Fatal("violation leaked to another peer")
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
