package gameserver

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// ErrUnknownMode reports QuickJoin called for a mode the server does not configure.
var ErrUnknownMode = errors.New("gameserver: unknown mode")

// ErrNoCapacity reports QuickJoin with no room to join and no room to open, because Rooms.Capacity.MaxRooms is reached.
var ErrNoCapacity = errors.New("gameserver: no room capacity left")

// ModeConfig is what QuickJoin knows about one room mode.
type ModeConfig struct {
	// Capacity is the seats a room of this mode opens with; 0 uses four.
	Capacity int
	// AllowLateJoin lets QuickJoin place a peer in a room whose match is already running; the peer receives the room's Snapshot. Zero value false only offers rooms that have not started.
	AllowLateJoin bool
}

// QuickJoin places peer in the fullest public room of mode with a free seat, or opens one when every room is full. Rooms fill before new ones open: the fullest room wins and the lowest ID breaks ties, so the placement is deterministic. Concurrent QuickJoin calls are serialized, so a burst of players fills existing rooms instead of opening one room each. A mode the server does not configure is ErrUnknownMode; a server at Rooms.Capacity.MaxRooms with no free seat is ErrNoCapacity.
func (rs *Rooms) QuickJoin(mode string, peer netplay.PeerID) (Join, error) {
	if mode == "" {
		return Join{}, errors.New("gameserver: empty quick-join mode")
	}
	cfg, ok := rs.Modes[mode]
	if !ok {
		return Join{}, fmt.Errorf("%w: %q", ErrUnknownMode, mode)
	}
	rs.quickMu.Lock()
	defer rs.quickMu.Unlock()

	var pick RoomInfo
	for _, info := range rs.Find(RoomFilter{Mode: mode, NotFull: true}) {
		// QuickJoin has no password argument, so protected rooms are not eligible. Calling the internal join path would otherwise bypass the password check used by Join and JoinCode.
		if info.HasPassword {
			continue
		}
		if info.State != RoomWaiting && !(cfg.AllowLateJoin && info.State == RoomRunning) {
			continue
		}
		if pick.ID == 0 || info.Members > pick.Members || (info.Members == pick.Members && info.ID < pick.ID) {
			pick = info
		}
	}
	if pick.ID != 0 {
		rs.mu.Lock()
		room, ok := rs.rooms[pick.ID]
		rs.mu.Unlock()
		if ok {
			join, err := rs.join(room, peer, "", nil, false)
			if err == nil {
				return join, nil
			}
			if !errors.Is(err, ErrRoomFull) && !errors.Is(err, ErrRoomEnded) && !errors.Is(err, ErrRoomNotFound) {
				return Join{}, err
			}
			// The room filled or closed between the listing and the join; take the next one or open a fresh room below.
		}
	}
	capacity := cfg.Capacity
	if capacity <= 0 {
		capacity = 4
	}
	room, err := rs.CreateWith(0, RoomOptions{Capacity: capacity, Settings: map[string]string{"mode": mode}})
	if err != nil {
		if errors.Is(err, ErrServerBusy) {
			return Join{}, ErrNoCapacity
		}
		return Join{}, err
	}
	return rs.join(room, peer, "", nil, false)
}
