package gameserver

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// SpectatorCapacity returns the maximum number of read-only spectators allowed
// in the room without consuming player Capacity.
func (r *Room) SpectatorCapacity() int {
	if r == nil {
		return 0
	}
	return r.spectatorCapacity
}

// Spectators returns the current spectator peers in join order. A spectator
// that leaves and joins again moves to the end.
func (r *Room) Spectators() []netplay.PeerID {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append(make([]netplay.PeerID, 0, len(r.spectatorOrder)), r.spectatorOrder...)
}

// IsSpectator reports whether peer is currently seated as a read-only spectator in r.
func (r *Room) IsSpectator(peer netplay.PeerID) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.spectators[peer]
	return ok
}

// SpectatorCount returns the number of spectators currently seated in r.
func (r *Room) SpectatorCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.spectators)
}

// SpectatorDroppedPackets returns how many inbound packets Room.Deliver
// rejected from read-only spectators.
func (r *Room) SpectatorDroppedPackets() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.spectatorDropped
}

// BroadcastSpectators sends payload to the room's current spectators in join
// order, skipping peers in except, and returns the spectators whose send failed
// in that order.
func (r *Room) BroadcastSpectators(tx netplay.Transport, ch netplay.Channel, payload []byte, except ...netplay.PeerID) []netplay.PeerID {
	if r == nil {
		return nil
	}
	return broadcastExcept(tx, r.Spectators(), ch, payload, except)
}

// SpectatorCount returns the total number of spectators across all open rooms.
func (rs *Rooms) SpectatorCount() int {
	if rs == nil {
		return 0
	}
	rs.admitMu.Lock()
	defer rs.admitMu.Unlock()
	return rs.spectators
}

// SpectatorRoomOf returns the open room peer is spectating, choosing the lowest
// room ID when peer is spectating several.
func (rs *Rooms) SpectatorRoomOf(peer netplay.PeerID) (*Room, bool) {
	if rs == nil {
		return nil, false
	}
	rs.seatMu.Lock()
	defer rs.seatMu.Unlock()
	var found *Room
	for id, r := range rs.spectatorSeats[peer] {
		if found == nil || id < found.id {
			found = r
		}
	}
	return found, found != nil
}

// JoinSpectator admits peer as a read-only spectator in room id without
// consuming player Capacity or Capacity.MaxMembers. Spectators cannot inject
// gameplay packets into Room.Deliver, cannot ready up, and never become host.
func (rs *Rooms) JoinSpectator(id uint64, peer netplay.PeerID) (Join, error) {
	if rs == nil {
		return Join{}, ErrRoomNotFound
	}
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	rs.mu.Unlock()
	if !ok {
		return Join{}, ErrRoomNotFound
	}
	if r.HasPassword() {
		return Join{}, ErrPasswordRequired
	}
	return rs.joinSpectator(r, peer)
}

// JoinSpectatorPassword admits peer as a read-only spectator in room id after
// checking its password, mirroring JoinPassword.
func (rs *Rooms) JoinSpectatorPassword(id uint64, peer netplay.PeerID, password string) (Join, error) {
	if rs == nil {
		return Join{}, ErrRoomNotFound
	}
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	rs.mu.Unlock()
	if !ok {
		return Join{}, ErrRoomNotFound
	}
	if ok, err := r.checkPassword(password); !ok {
		return Join{}, err
	}
	return rs.joinSpectator(r, peer)
}

// JoinSpectatorCode admits peer as a read-only spectator to the private room
// with code.
func (rs *Rooms) JoinSpectatorCode(code string, peer netplay.PeerID) (Join, error) {
	if rs == nil {
		return Join{}, ErrRoomNotFound
	}
	rs.mu.Lock()
	r, ok := rs.codes[code]
	rs.mu.Unlock()
	if !ok {
		return Join{}, ErrRoomNotFound
	}
	if r.HasPassword() {
		return Join{}, ErrPasswordRequired
	}
	return rs.joinSpectator(r, peer)
}

// LeaveSpectator removes peer from room id's spectator set and reports whether
// it was spectating. Player members are not affected; use Leave to remove
// either a player or a spectator.
func (rs *Rooms) LeaveSpectator(id uint64, peer netplay.PeerID) bool {
	if rs == nil {
		return false
	}
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	rs.mu.Unlock()
	if !ok {
		return false
	}
	r.mu.Lock()
	_, isSpec := r.spectators[peer]
	if isSpec {
		delete(r.spectators, peer)
		if i := slices.Index(r.spectatorOrder, peer); i >= 0 {
			r.spectatorOrder = slices.Delete(r.spectatorOrder, i, i+1)
		}
		if r.host == peer {
			r.host = 0
			r.emitLocked(LobbyEvent{Kind: LobbyHostChanged, Room: r.id, Host: r.hostLocked()})
		}
		rs.admitMu.Lock()
		rs.spectators--
		rs.admitMu.Unlock()
		rs.unseatSpectator(peer, r.id)
	}
	r.mu.Unlock()
	return isSpec
}

func (rs *Rooms) joinSpectator(r *Room, peer netplay.PeerID) (Join, error) {
	if rs.beforeJoin != nil {
		rs.beforeJoin(r)
	}
	overloaded := rs.overloaded()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return Join{}, ErrRoomNotFound
	}
	if r.state == RoomEnded {
		r.mu.Unlock()
		return Join{}, ErrRoomEnded
	}
	if _, isMember := r.members[peer]; isMember {
		r.mu.Unlock()
		return Join{}, ErrAlreadyMember
	}
	if _, exists := r.spectators[peer]; !exists {
		if overloaded {
			r.mu.Unlock()
			return Join{}, ErrServerBusy
		}
		if r.spectatorCapacity <= 0 || len(r.spectators) >= r.spectatorCapacity {
			r.mu.Unlock()
			return Join{}, ErrSpectatorsFull
		}
		rs.admitMu.Lock()
		maxSpecs := rs.capacity.MaxSpectators
		full := maxSpecs > 0 && rs.spectators >= maxSpecs
		if !full {
			rs.spectators++
		}
		rs.admitMu.Unlock()
		if full {
			r.mu.Unlock()
			return Join{}, fmt.Errorf("%w: %d spectators admitted", ErrServerBusy, maxSpecs)
		}
		if r.spectators == nil {
			r.spectators = make(map[netplay.PeerID]struct{})
		}
		r.spectators[peer] = struct{}{}
		r.spectatorOrder = append(r.spectatorOrder, peer)
		if r.host == peer {
			r.host = 0
			r.emitLocked(LobbyEvent{Kind: LobbyHostChanged, Room: r.id, Host: r.hostLocked()})
		}
		rs.seatSpectator(peer, r)
	}
	state, epoch, tick := r.state, r.epoch, r.tick
	r.mu.Unlock()

	join := Join{Room: r, Epoch: epoch, Tick: tick}
	if state == RoomRunning && rs.Snapshot != nil {
		join.Snapshot = rs.Snapshot(r)
	}
	return join, nil
}

// seatSpectator records that peer is spectating r. The caller holds r.mu.
func (rs *Rooms) seatSpectator(peer netplay.PeerID, r *Room) {
	rs.seatMu.Lock()
	defer rs.seatMu.Unlock()
	if rs.spectatorSeats == nil {
		rs.spectatorSeats = make(map[netplay.PeerID]map[uint64]*Room)
	}
	rooms := rs.spectatorSeats[peer]
	if rooms == nil {
		rooms = make(map[uint64]*Room, 1)
		rs.spectatorSeats[peer] = rooms
	}
	rooms[r.id] = r
}

// unseatSpectator records that peer stopped spectating room id. The caller holds that room's mu.
func (rs *Rooms) unseatSpectator(peer netplay.PeerID, id uint64) {
	rs.seatMu.Lock()
	defer rs.seatMu.Unlock()
	rooms := rs.spectatorSeats[peer]
	delete(rooms, id)
	if len(rooms) == 0 {
		delete(rs.spectatorSeats, peer)
	}
}

// clearSpectatorsLocked releases every spectator in r. The caller holds r.mu.
func (r *Room) clearSpectatorsLocked(rs *Rooms) {
	count := len(r.spectators)
	if count == 0 {
		r.spectatorOrder = nil
		return
	}
	if rs != nil {
		rs.admitMu.Lock()
		rs.spectators -= count
		rs.admitMu.Unlock()
		for peer := range r.spectators {
			rs.unseatSpectator(peer, r.id)
		}
	}
	clear(r.spectators)
	r.spectatorOrder = nil
}
