//go:build !js

package netplay

import (
	"slices"
	"testing"
	"time"
)

type relayMigrationPeer struct {
	client     *relayClient
	id         PeerID
	router     *Router
	replSub    *SubTransport
	migSub     *SubTransport
	listenHost *ListenHost
	server     *ServerWorld
	worldCli   *ClientWorld
	migrator   *HostMigrator
	roomState  []byte
	simState   []byte
	closed     bool
}

func TestHostMigration4PeerRealRelayGracefulAbruptAndChained(t *testing.T) {
	for _, proto := range []string{"websocket", "udp"} {
		t.Run(proto, func(t *testing.T) {
			_, dial := startRelay(t, proto, RelayConfig{MaxSessionPeers: 8}, Auth{
				IdleTimeout: 5 * time.Second,
			})

			peers := make([]*relayMigrationPeer, 4)
			ids := make([]PeerID, 4)
			for i := range peers {
				rc, err := dial("coop-match/p", nil)
				if err != nil {
					t.Fatalf("dial peer %d: %v", i, err)
				}
				id := rc.LocalID()
				r := NewRouter(rc.RelayTransport)
				peers[i] = &relayMigrationPeer{
					client:  rc,
					id:      id,
					router:  r,
					replSub: r.Sub(KindReplication),
					migSub:  r.Sub(KindHostMigration),
				}
				ids[i] = id
			}

			// Wait until the relay announces all 4 peers to every peer.
			deadline := time.Now().Add(3 * time.Second)
			for {
				ready := true
				for _, p := range peers {
					p.router.Poll()
					if len(p.client.Peers()) != 3 {
						ready = false
					}
				}
				if ready {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("timed out waiting for 4-peer relay membership")
				}
				time.Sleep(5 * time.Millisecond)
			}

			hostID := ids[0]
			for i, p := range peers {
				p := p
				if i == 0 {
					p.listenHost = NewListenHostWithLocalID(p.replSub, p.id)
					p.server = NewServerWorld(p.listenHost.Server())
					p.server.SetEpoch(1)
					p.worldCli = NewClientWorld(p.listenHost.Local(), p.listenHost.ServerID())
				} else {
					p.worldCli = NewClientWorld(p.replSub, hostID)
				}
				p.migrator = NewHostMigrator(HostMigrationConfig{
					Transport:          p.migSub,
					LocalID:            p.id,
					InitialHost:        hostID,
					InitialEpoch:       1,
					InitialRoster:      ids,
					ElectionPolicy:     ElectJoinOrder,
					OwnershipPolicy:    OwnershipReleaseToServer,
					CheckpointInterval: 40 * time.Millisecond,
					HeartbeatInterval:  20 * time.Millisecond,
					HostTimeout:        250 * time.Millisecond,
					ElectionTimeout:    250 * time.Millisecond,
					ServerWorld:        p.server,
					CaptureRoomState:   func() []byte { return slices.Clone(p.roomState) },
					CaptureSimState:    func() []byte { return slices.Clone(p.simState) },
					OnPromote: func(promo MigrationPromotion) {
						p.listenHost = NewListenHostWithLocalID(p.replSub, p.id)
						p.server = NewServerWorld(p.listenHost.Server())
						if err := p.migrator.RestoreServerWorld(p.server, promo.Checkpoint); err != nil {
							t.Errorf("peer %d RestoreServerWorld: %v", p.id, err)
						}
						p.migrator.AttachServerWorld(p.server)
						p.roomState = slices.Clone(promo.Checkpoint.RoomState)
						p.simState = slices.Clone(promo.Checkpoint.SimState)
						if err := p.migrator.RebindClientWorld(p.worldCli, p.listenHost.Local()); err != nil {
							t.Errorf("peer %d RebindClientWorld(local): %v", p.id, err)
						}
					},
					OnHostChanged: func(h MigrationHandover) {
						if err := p.migrator.RebindClientWorld(p.worldCli, nil); err != nil {
							t.Errorf("peer %d RebindClientWorld: %v", p.id, err)
						}
					},
				})
			}

			pump := func(tick uint32) {
				for _, p := range peers {
					if p.closed {
						continue
					}
					p.router.Poll()
					if err := p.migrator.Step(tick); err != nil {
						t.Fatalf("peer %d migrator.Step(%d): %v", p.id, tick, err)
					}
				}
				for _, p := range peers {
					if p.closed || p.server == nil || !p.migrator.IsHost() {
						continue
					}
					if err := p.server.Step(tick); err != nil {
						t.Fatalf("peer %d server.Step(%d): %v", p.id, tick, err)
					}
				}
				for _, p := range peers {
					if p.closed {
						continue
					}
					p.router.Poll()
					p.worldCli.Poll()
				}
			}

			eHero := peers[0].server.Spawn(EntityState{ComponentState: ComponentState{Kind: 1, X: 10, Y: 20}}, Owner(ids[1]))
			peers[0].roomState = []byte("relay-round-1")
			peers[0].simState = []byte("relay-sim-1")

			tick := uint32(1)
			waitUntil := func(desc string, cond func() bool) {
				t.Helper()
				dl := time.Now().Add(4 * time.Second)
				for {
					pump(tick)
					tick++
					if cond() {
						return
					}
					if time.Now().After(dl) {
						t.Fatalf("timed out waiting for %s", desc)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}

			// Wait until all 4 peers have replicated eHero at epoch 1 and received a checkpoint.
			waitUntil("initial replication and checkpoint", func() bool {
				for _, p := range peers {
					if e, ok := p.worldCli.Entity(eHero); !ok || e.X != 10 {
						return false
					}
					if _, ok := p.migrator.LatestCheckpoint(); !ok {
						return false
					}
				}
				return true
			})

			// Phase 1: Graceful host leave from Peer 0 -> Peer 1 promotes at epoch 2 with zero ticks lost!
			peers[0].server.Update(eHero, EntityState{ComponentState: ComponentState{Kind: 1, X: 111, Y: 222}})
			peers[0].roomState = []byte("relay-round-2-graceful")
			peers[0].simState = []byte("relay-sim-2")
			next, err := peers[0].migrator.LeaveGracefully(tick)
			if err != nil || next != ids[1] {
				t.Fatalf("LeaveGracefully = (%d, %v), want (%d, nil)", next, err, ids[1])
			}
			// Closing Peer 0 drops what it has not sent yet, so it stays until every other peer has the handover.
			waitUntil("the handover to reach every peer", func() bool {
				for _, p := range peers[1:] {
					if p.migrator.HostID() != ids[1] {
						return false
					}
				}
				return true
			})
			_ = peers[0].listenHost.CloseWithReason(ReasonHostMigrating)
			_ = peers[0].client.Close()
			peers[0].closed = true

			waitUntil("graceful failover to peer 1 at epoch 2", func() bool {
				if !peers[1].migrator.IsHost() || peers[1].migrator.Epoch() != 2 {
					return false
				}
				for _, idx := range []int{1, 2, 3} {
					p := peers[idx]
					if p.migrator.HostID() != ids[1] || p.migrator.Epoch() != 2 {
						return false
					}
					if ep, ok := p.worldCli.Epoch(); !ok || ep != 2 {
						return false
					}
					if e, ok := p.worldCli.Entity(eHero); !ok || e.X != 111 || e.Y != 222 || e.Owner != ids[1] {
						return false
					}
				}
				return true
			})
			if string(peers[1].roomState) != "relay-round-2-graceful" || string(peers[1].simState) != "relay-sim-2" {
				t.Fatalf("peer 1 restored room=%q sim=%q", peers[1].roomState, peers[1].simState)
			}

			// Host 1 updates world & checkpoints before abrupt disconnect.
			peers[1].server.Update(eHero, EntityState{ComponentState: ComponentState{Kind: 1, X: 333, Y: 444}})
			eBonus := peers[1].server.Spawn(EntityState{ComponentState: ComponentState{Kind: 2, X: 500}})
			peers[1].roomState = []byte("relay-round-3-abrupt")
			peers[1].simState = []byte("relay-sim-3")
			if _, err := peers[1].migrator.CheckpointNow(tick); err != nil {
				t.Fatalf("peer 1 CheckpointNow: %v", err)
			}

			waitUntil("peer 2 and peer 3 receive epoch-2 checkpoint", func() bool {
				for _, idx := range []int{2, 3} {
					cp, ok := peers[idx].migrator.LatestCheckpoint()
					if !ok || cp.Epoch != 2 || string(cp.RoomState) != "relay-round-3-abrupt" {
						return false
					}
				}
				return true
			})

			// Phase 2: Abrupt disconnect of Host 1 (chained migration!) -> Peer 2 promotes at epoch 3!
			_ = peers[1].client.Close()
			peers[1].closed = true

			waitUntil("abrupt chained failover to peer 2 at epoch 3", func() bool {
				if !peers[2].migrator.IsHost() || peers[2].migrator.Epoch() != 3 {
					return false
				}
				for _, idx := range []int{2, 3} {
					p := peers[idx]
					if p.migrator.HostID() != ids[2] || p.migrator.Epoch() != 3 {
						return false
					}
					if ep, ok := p.worldCli.Epoch(); !ok || ep != 3 {
						return false
					}
					if e, ok := p.worldCli.Entity(eHero); !ok || e.X != 333 || e.Y != 444 || e.Owner != 0 {
						return false
					}
					if e, ok := p.worldCli.Entity(eBonus); !ok || e.X != 500 {
						return false
					}
				}
				return true
			})
			if string(peers[2].roomState) != "relay-round-3-abrupt" || string(peers[2].simState) != "relay-sim-3" {
				t.Fatalf("peer 2 restored room=%q sim=%q", peers[2].roomState, peers[2].simState)
			}
		})
	}
}
