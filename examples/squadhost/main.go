// Command squadhost runs an end-to-end multiplayer entities.World replication demo
// backed by gameserver.Host, worldsync.WorldReplicator, worldsync.WorldMirror, and
// net/replication.yaml.
package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)

//go:embed net/replication.yaml
var replicationYAML []byte

const (
	kindSoldier uint16 = 1
	kindCrate   uint16 = 2
)

// Transform3D is replicated every tick with linear client interpolation.
type Transform3D struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
}

// Health is replicated on change and remains server-owned.
type Health struct {
	HP  int `json:"hp"`
	Max int `json:"max"`
}

// Aim is client-owned on each player's soldier and clamped by the server.
type Aim struct {
	Yaw   float32 `json:"yaw"`
	Pitch float32 `json:"pitch"`
}

// Team is replicated once at spawn (and in full snapshots for late joiners).
type Team struct {
	ID uint8 `json:"id"`
}

// LocalVFX is intentionally not registered for replication and stays local to each world.
type LocalVFX struct {
	Tag string
}

func registerCodecs(w *entities.World) error {
	for _, err := range []error{
		entities.RegisterCodec[Transform3D](w, "transform"),
		entities.RegisterCodec[Health](w, "health"),
		entities.RegisterCodec[Aim](w, "aim"),
		entities.RegisterCodec[Team](w, "team"),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}

func buildPrefabs() map[string]*entities.Prefab {
	soldier := entities.NewPrefab("soldier")
	entities.With(soldier, Transform3D{})
	entities.With(soldier, Health{HP: 100, Max: 100})
	entities.With(soldier, Aim{})
	entities.With(soldier, Team{ID: 1})
	entities.With(soldier, LocalVFX{Tag: "local-idle"})

	crate := entities.NewPrefab("crate")
	entities.With(crate, Transform3D{X: 10, Y: 0, Z: 5})
	entities.With(crate, Health{HP: 50, Max: 50})
	entities.With(crate, LocalVFX{Tag: "crate-wood"})

	return map[string]*entities.Prefab{
		"soldier": soldier,
		"crate":   crate,
	}
}

func wireSyncedComponents(target worldsync.SyncTarget) error {
	if err := worldsync.Sync[Transform3D](target, ""); err != nil {
		return err
	}
	if err := worldsync.Sync[Aim](target, ""); err != nil {
		return err
	}
	return worldsync.SyncFromDocument(target)
}

// loopbackHostTransport adapts netplay.LoopbackHub to gameserver.Transport so Host runs
// identically on every target (native and web) without opening sockets.
type loopbackHostTransport struct {
	hub      *netplay.LoopbackHub
	server   *netplay.LoopbackTransport
	mu       sync.Mutex
	events   []netplay.PeerEvent
	clients  map[netplay.PeerID]*netplay.LoopbackTransport
	nextPeer netplay.PeerID
}

func newLoopbackHostTransport() *loopbackHostTransport {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srv := hub.AddPeer(1)
	return &loopbackHostTransport{
		hub:      hub,
		server:   srv,
		clients:  make(map[netplay.PeerID]*netplay.LoopbackTransport),
		nextPeer: 2,
	}
}

func (l *loopbackHostTransport) dial() *netplay.LoopbackTransport {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := l.nextPeer
	l.nextPeer++
	tx := l.hub.AddPeer(id)
	l.clients[id] = tx
	l.events = append(l.events, netplay.PeerEvent{Kind: netplay.PeerJoined, Peer: id})
	return tx
}

func (l *loopbackHostTransport) disconnect(peer netplay.PeerID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.clients[peer]; !ok {
		return
	}
	delete(l.clients, peer)
	l.hub.RemovePeer(peer)
	l.events = append(l.events, netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: peer})
}

func (l *loopbackHostTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	return l.server.Send(to, ch, payload)
}

func (l *loopbackHostTransport) Recv() (netplay.Packet, bool) {
	return l.server.Recv()
}

func (l *loopbackHostTransport) LocalID() netplay.PeerID {
	return l.server.LocalID()
}

func (l *loopbackHostTransport) Peers() []netplay.PeerID {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]netplay.PeerID, 0, len(l.clients))
	for id := range l.clients {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func (l *loopbackHostTransport) Close() error { return l.server.Close() }

func (l *loopbackHostTransport) NextEvent() (netplay.PeerEvent, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) == 0 {
		return netplay.PeerEvent{}, false
	}
	ev := l.events[0]
	l.events = l.events[1:]
	return ev, true
}

func (l *loopbackHostTransport) Kick(peer netplay.PeerID, _ string) error {
	l.disconnect(peer)
	return nil
}

// roomTransport scopes a gameserver.Room's inbox and membership to a netplay.Transport
// so ServerWorld and WorldReplicator run directly inside Host.NewMatch.
type roomTransport struct {
	room *gameserver.Room
	base gameserver.Transport
}

func (rt *roomTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	return rt.base.Send(to, ch, payload)
}

func (rt *roomTransport) Recv() (netplay.Packet, bool) {
	var pkt netplay.Packet
	var ok bool
	rt.room.Drain(1, func(p netplay.Packet) {
		pkt = p
		ok = true
	})
	return pkt, ok
}

func (rt *roomTransport) LocalID() netplay.PeerID { return rt.base.LocalID() }
func (rt *roomTransport) Peers() []netplay.PeerID { return rt.room.Members() }
func (rt *roomTransport) Close() error            { return nil }

// squadHost runs a single-room gameserver.Host backed by an authoritative entities.World
// and worldsync.WorldReplicator.
type squadHost struct {
	host  *gameserver.Host
	rooms *gameserver.Rooms
	room  *gameserver.Room
}

func newSquadHost(transport gameserver.Transport, doc *netplay.ReplicationDocument, tickRate int) (*squadHost, error) {
	rooms := gameserver.NewRooms()
	room, err := rooms.Create(8, false)
	if err != nil {
		return nil, err
	}

	sh := &squadHost{rooms: rooms, room: room}
	sh.host = &gameserver.Host{
		Transport: transport,
		Rooms:     rooms,
		Runner:    &gameserver.Runner{},
		Step:      2 * time.Millisecond,
		OnEvent: func(ev netplay.PeerEvent) {
			if ev.Kind == netplay.PeerJoined {
				if _, err := rooms.Join(room.ID(), ev.Peer); err == nil {
					if room.State() == gameserver.RoomWaiting {
						_ = room.Start()
					}
				}
			}
		},
		NewMatch: func(r *gameserver.Room) *gameserver.Match {
			world := entities.NewWorld()
			if err := registerCodecs(world); err != nil {
				return nil
			}
			cfg, err := worldsync.PrefabsFromDocument(doc, buildPrefabs())
			if err != nil {
				return nil
			}
			cfg.OnOwnerComponent = func(_ netplay.PeerID, _ netplay.EntityID, e entities.Entity, comp string) bool {
				if comp != "aim" {
					return false
				}
				if aim, ok := entities.Get[Aim](world, e); ok {
					if aim.Pitch > 1.5 {
						aim.Pitch = 1.5
					} else if aim.Pitch < -1.5 {
						aim.Pitch = -1.5
					}
				}
				return true
			}

			srvNet := netplay.NewServerWorld(&roomTransport{room: r, base: transport})
			rep, err := worldsync.NewWorldReplicator(srvNet, world, cfg)
			if err != nil {
				return nil
			}
			if err := wireSyncedComponents(rep); err != nil {
				rep.Close()
				return nil
			}

			// Spawn one shared supply crate at room start.
			crate, _, _ := rep.Spawn(kindCrate, []byte("supply-drop"))
			soldiers := make(map[netplay.PeerID]entities.Entity)
			var tick uint32

			return &gameserver.Match{
				Name: fmt.Sprintf("squad-room-%d", r.ID()),
				Rate: tickRate,
				Update: func(dt time.Duration) {
					tick++
					members := r.Members()
					present := make(map[netplay.PeerID]struct{}, len(members))
					for _, p := range members {
						present[p] = struct{}{}
						if _, exists := soldiers[p]; !exists {
							e, _, err := rep.Spawn(
								kindSoldier,
								[]byte(fmt.Sprintf("peer-%d", p)),
								worldsync.WithOwnerPeer(p),
								worldsync.WithSetup(func(w *entities.World, ent entities.Entity) {
									entities.Set(w, ent, Transform3D{X: float32(p) * 4, Y: 0, Z: 0})
									entities.Set(w, ent, Team{ID: uint8(p % 2)})
								}),
							)
							if err == nil {
								soldiers[p] = e
							}
						}
					}
					for p, e := range soldiers {
						if _, ok := present[p]; !ok {
							rep.Despawn(e)
							delete(soldiers, p)
						}
					}

					// Advance simulation deterministically.
					if tr, ok := entities.Get[Transform3D](world, crate); ok {
						tr.X += float32(dt.Seconds()) * 2.0
					}
					for _, e := range soldiers {
						if tr, ok := entities.Get[Transform3D](world, e); ok {
							tr.Z += float32(dt.Seconds()) * 1.5
						}
					}
					_ = rep.Step(tick)
				},
				OnStop: func() {
					rep.Close()
				},
			}
		},
	}
	return sh, nil
}

type squadClient struct {
	peerID    netplay.PeerID
	world     *entities.World
	clientNet *netplay.ClientWorld
	mirror    *worldsync.WorldMirror
	spawnTags map[netplay.EntityID]string
}

func newSquadClient(tx netplay.Transport, serverID netplay.PeerID, doc *netplay.ReplicationDocument) (*squadClient, error) {
	w := entities.NewWorld()
	if err := registerCodecs(w); err != nil {
		return nil, err
	}
	cfg, err := worldsync.PrefabsFromDocument(doc, buildPrefabs())
	if err != nil {
		return nil, err
	}
	tags := make(map[netplay.EntityID]string)
	cfg.OnSpawnData = func(_ uint16, _ entities.Entity, id netplay.EntityID, data []byte) error {
		tags[id] = string(data)
		return nil
	}
	cliNet := netplay.NewClientWorld(tx, serverID)
	mirror, err := worldsync.NewWorldMirror(cliNet, w, cfg)
	if err != nil {
		return nil, err
	}
	if err := wireSyncedComponents(mirror); err != nil {
		mirror.Close()
		return nil, err
	}
	return &squadClient{
		peerID:    tx.LocalID(),
		world:     w,
		clientNet: cliNet,
		mirror:    mirror,
		spawnTags: tags,
	}, nil
}

func main() {
	doc, err := netplay.ParseReplicationYAML(replicationYAML)
	if err != nil {
		log.Fatalf("parse replication.yaml: %v", err)
	}
	tr := newLoopbackHostTransport()
	sh, err := newSquadHost(tr, doc, 60)
	if err != nil {
		log.Fatalf("newSquadHost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- sh.host.Run(ctx) }()

	c1, err := newSquadClient(tr.dial(), 1, doc)
	if err != nil {
		log.Fatalf("client 1: %v", err)
	}
	defer c1.mirror.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && c1.mirror.Count() < 2 {
		tr.hub.Advance(10 * time.Millisecond)
		if err := c1.mirror.Poll(); err != nil {
			log.Fatalf("poll: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	fmt.Printf("squadhost: client %d mirrored %d entities (tags=%v)\n", c1.peerID, c1.mirror.Count(), c1.spawnTags)
	cancel()
	if err := <-done; err != nil {
		log.Fatalf("host run: %v", err)
	}
}
