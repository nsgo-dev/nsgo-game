package arena

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	// Width and Height are the authoritative arena dimensions in world units.
	Width  float32 = 640
	Height float32 = 400

	// PlayerRadius and OrbRadius determine movement clamping and pickup overlap.
	PlayerRadius float32 = 14
	OrbRadius    float32 = 10

	// MoveSpeed is the player speed in arena units per second.
	MoveSpeed float32 = 220

	// DefaultTickRate is the fixed simulation rate in Hz.
	DefaultTickRate = 60
)

type playerEntity struct {
	state PlayerState
	input Input
}

// World is the deterministic authoritative state for one room's match.
type World struct {
	roomID   uint64
	tick     uint32
	orbIndex uint32
	orbX     float32
	orbY     float32
	players  map[netplay.PeerID]*playerEntity
}

// NewWorld creates a fresh arena world seeded by roomID.
func NewWorld(roomID uint64) *World {
	w := &World{
		roomID:  roomID,
		players: make(map[netplay.PeerID]*playerEntity),
	}
	w.orbX, w.orbY = orbPosition(roomID, 0)
	return w
}

// SyncMembers adds any newly joined peers at deterministic spawn slots and removes departed peers.
func (w *World) SyncMembers(members []netplay.PeerID) {
	present := make(map[netplay.PeerID]struct{}, len(members))
	for _, peer := range members {
		present[peer] = struct{}{}
		if _, ok := w.players[peer]; !ok {
			x, y := spawnPosition(peer)
			w.players[peer] = &playerEntity{
				state: PlayerState{Peer: peer, X: x, Y: y},
			}
		}
	}
	for peer := range w.players {
		if _, ok := present[peer]; !ok {
			delete(w.players, peer)
		}
	}
}

// SetInput records the latest input for peer when its sequence is newer.
func (w *World) SetInput(peer netplay.PeerID, in Input) {
	p, ok := w.players[peer]
	if !ok {
		return
	}
	if in.Seq >= p.input.Seq {
		p.input = in
	}
}

// Step advances the simulation by dt, clamping players to the arena and awarding orb pickups.
func (w *World) Step(dt time.Duration) {
	w.tick++
	sec := float32(dt.Seconds())
	pickupDistSq := (PlayerRadius + OrbRadius) * (PlayerRadius + OrbRadius)

	ids := w.sortedPeers()
	for _, id := range ids {
		p := w.players[id]
		dx := float32(p.input.MoveX)
		dy := float32(p.input.MoveY)
		if dx != 0 && dy != 0 {
			// Normalize diagonal movement using a fixed constant so every target agrees.
			const invSqrt2 float32 = 0.70710677
			dx *= invSqrt2
			dy *= invSqrt2
		}
		p.state.X = clampCoord(p.state.X+dx*MoveSpeed*sec, PlayerRadius, Width-PlayerRadius)
		p.state.Y = clampCoord(p.state.Y+dy*MoveSpeed*sec, PlayerRadius, Height-PlayerRadius)
	}

	// Deterministic tie-break: lowest PeerID overlapping the orb collects it.
	for _, id := range ids {
		p := w.players[id]
		ox := p.state.X - w.orbX
		oy := p.state.Y - w.orbY
		if ox*ox+oy*oy <= pickupDistSq {
			p.state.Score++
			w.orbIndex++
			w.orbX, w.orbY = orbPosition(w.roomID, w.orbIndex)
			break
		}
	}
}

// Snapshot returns an immutable copy of the current room state, sorted by PeerID.
func (w *World) Snapshot() Snapshot {
	ids := w.sortedPeers()
	players := make([]PlayerState, len(ids))
	for i, id := range ids {
		players[i] = w.players[id].state
	}
	return Snapshot{
		RoomID:  w.roomID,
		Tick:    w.tick,
		OrbX:    w.orbX,
		OrbY:    w.orbY,
		Players: players,
	}
}

func (w *World) sortedPeers() []netplay.PeerID {
	ids := make([]netplay.PeerID, 0, len(w.players))
	for id := range w.players {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func spawnPosition(peer netplay.PeerID) (float32, float32) {
	slot := uint32(peer) % 4
	switch slot {
	case 0:
		return 140, 120
	case 1:
		return Width - 140, 120
	case 2:
		return 140, Height - 120
	default:
		return Width - 140, Height - 120
	}
}

func orbPosition(roomID uint64, index uint32) (float32, float32) {
	// Deterministic integer hash so clients and tests can predict orb coordinates without rand state.
	h := roomID*0x9e3779b97f4a7c15 + uint64(index+1)*0xbf58476d1ce4e5b9
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	x := float32(80 + (h % uint64(Width-160)))
	y := float32(80 + ((h >> 16) % uint64(Height-160)))
	return x, y
}

func clampCoord(v, minV, maxV float32) float32 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}
