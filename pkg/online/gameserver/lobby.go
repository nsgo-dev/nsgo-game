package gameserver

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"golang.org/x/crypto/scrypt"
)

var (
	// ErrNotHost reports an action only the room's host may take.
	ErrNotHost = errors.New("gameserver: not the room host")
	// ErrNotReady reports a start before every non-host member was ready.
	ErrNotReady = errors.New("gameserver: not every member is ready")
	// ErrPasswordRequired reports a join to a password-protected room without JoinPassword.
	ErrPasswordRequired = errors.New("gameserver: room password required")
	// ErrWrongPassword reports a join with the wrong room password.
	ErrWrongPassword = errors.New("gameserver: wrong room password")
)

// scrypt parameters for room passwords: N=32768, r=8, p=1, a 16-byte salt and a 32-byte key, the standard interactive cost.
const (
	scryptN      = 1 << 15
	scryptR      = 8
	scryptP      = 1
	passwordSalt = 16
	passwordKey  = 32
)

// HostPolicy decides who a room's host is when no peer was named at creation.
type HostPolicy uint8

const (
	// HostOldest makes the earliest-joined member the host, so a transfer after the host leaves is deterministic rather than map-order dependent.
	HostOldest HostPolicy = iota
	// HostServer leaves the host to the server, so no player may change settings or start the room; StartBy(0) does.
	HostServer
)

// RoomOptions is what CreateWith opens a room with: its seats, spectator seats, privacy, display name, optional password, initial settings and optional per-room empty timeout.
type RoomOptions struct {
	// Capacity is the most player peers; 0 uses four.
	Capacity int
	// SpectatorCapacity is the most read-only spectator peers allowed alongside
	// players without consuming player Capacity. Zero or negative disables
	// spectators for the room.
	SpectatorCapacity int
	// Private rooms are hidden from Find unless it asks for them, and get a join code.
	Private bool
	// Name is the display name a lobby shows.
	Name string
	// Password protects the room: it is stored as a salted scrypt hash and compared in constant time, never kept in plain text. Empty means no password.
	Password string
	// Settings are the initial lobby settings, such as a mode or a map; the room copies them.
	Settings map[string]string
	// EmptyTimeout, when non-nil, overrides Rooms.EmptyTimeout for this room:
	// zero or negative closes it on the next Tick once empty, and a positive
	// duration keeps it open for at least that long while empty. Nil uses
	// Rooms.EmptyTimeout.
	EmptyTimeout *time.Duration
}

// RoomFilter narrows Find.
type RoomFilter struct {
	// Mode matches rooms whose "mode" setting equals it; empty matches every mode.
	Mode string
	// NotFull keeps rooms with a free seat.
	NotFull bool
	// Waiting keeps rooms whose match has not started.
	Waiting bool
	// IncludePrivate keeps private rooms in the result; they are left out otherwise.
	IncludePrivate bool
}

// LobbyEventKind is what changed in a room's lobby.
type LobbyEventKind uint8

const (
	// LobbyReadyChanged reports one member's ready flag.
	LobbyReadyChanged LobbyEventKind = iota + 1
	// LobbyHostChanged reports a room's host after a transfer.
	LobbyHostChanged
)

// LobbyEvent is one lobby change a game may broadcast; Rooms drains them with LobbyEvents.
type LobbyEvent struct {
	Kind  LobbyEventKind
	Room  uint64
	Peer  netplay.PeerID
	Ready bool
	Host  netplay.PeerID
}

// CreateWith opens a room with a lobby, naming host as its host. A host of 0 leaves the host to the Rooms.HostPolicy, which is the earliest-joined member by default.
func (rs *Rooms) CreateWith(host netplay.PeerID, o RoomOptions) (*Room, error) {
	return rs.createRoom(host, o)
}

// JoinPassword admits peer to room id after checking its password. A room without a password ignores the password and admits as Join does; a wrong password is ErrWrongPassword.
func (rs *Rooms) JoinPassword(id uint64, peer netplay.PeerID, password string) (Join, error) {
	return rs.JoinPasswordWithMeta(id, peer, password, "", nil)
}

// JoinPasswordWithMeta is JoinPassword passing the account and metadata the match handler sees, like JoinWithMeta.
func (rs *Rooms) JoinPasswordWithMeta(id uint64, peer netplay.PeerID, password, account string, meta []byte) (Join, error) {
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	rs.mu.Unlock()
	if !ok {
		return Join{}, ErrRoomNotFound
	}
	if ok, err := r.checkPassword(password); !ok {
		return Join{}, err
	}
	return rs.join(r, peer, account, meta, false)
}

// Find returns the open rooms matching f, in ID order. Private rooms are included only when f asks for them.
func (rs *Rooms) Find(f RoomFilter) []RoomInfo {
	all := rs.List()
	var out []RoomInfo
	for _, info := range all {
		if info.Private && !f.IncludePrivate {
			continue
		}
		if f.NotFull && info.Members >= info.Capacity {
			continue
		}
		if f.Waiting && info.State != RoomWaiting {
			continue
		}
		if f.Mode != "" && info.Settings["mode"] != f.Mode {
			continue
		}
		out = append(out, info)
	}
	return out
}

// LobbyEvents returns the lobby changes since the last call, in the order they happened, and clears the queue.
func (rs *Rooms) LobbyEvents() []LobbyEvent {
	rs.lobbyMu.Lock()
	defer rs.lobbyMu.Unlock()
	events := rs.lobbyEvents
	rs.lobbyEvents = nil
	return events
}

// emit appends one lobby event; callers may hold a room's mu.
func (rs *Rooms) emit(e LobbyEvent) {
	if rs == nil {
		return
	}
	rs.lobbyMu.Lock()
	rs.lobbyEvents = append(rs.lobbyEvents, e)
	rs.lobbyMu.Unlock()
}

// Name returns the room's display name.
func (r *Room) Name() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.name
}

// HasPassword reports whether the room needs a password to join.
func (r *Room) HasPassword() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.passwordHash) > 0
}

// Host returns the room's host: the peer named at creation while it is the host, otherwise the earliest-joined member, or 0 for a room under HostServer or with no members.
func (r *Room) Host() netplay.PeerID {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hostLocked()
}

func (r *Room) hostLocked() netplay.PeerID {
	if r.hostPolicy == HostServer {
		return 0
	}
	if r.host != 0 {
		if _, isSpec := r.spectators[r.host]; !isSpec {
			return r.host
		}
	}
	if len(r.order) > 0 {
		return r.order[0]
	}
	return 0
}

// SetReady sets one member's ready flag and reports the change. A peer outside the room is ErrNotInRoom.
func (r *Room) SetReady(peer netplay.PeerID, ready bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrRoomNotFound
	}
	if _, ok := r.members[peer]; !ok {
		return ErrNotInRoom
	}
	if r.ready[peer] == ready {
		return nil
	}
	r.ready[peer] = ready
	r.emitLocked(LobbyEvent{Kind: LobbyReadyChanged, Room: r.id, Peer: peer, Ready: ready})
	return nil
}

// Ready reports whether peer is ready; false for a peer outside the room.
func (r *Room) Ready(peer netplay.PeerID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ready[peer]
}

// AllReady reports whether the room can start: it needs at least two members and every member except the host ready, since the host starts the match. A HostServer room needs both members ready.
func (r *Room) AllReady() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.allReadyLocked()
}

func (r *Room) allReadyLocked() bool {
	if len(r.members) < 2 {
		return false
	}
	host := r.hostLocked()
	for _, peer := range r.order {
		if peer == host {
			continue
		}
		if !r.ready[peer] {
			return false
		}
	}
	return true
}

func (r *Room) readyCountLocked() int {
	n := 0
	for _, ready := range r.ready {
		if ready {
			n++
		}
	}
	return n
}

// Settings returns a copy of the room's lobby settings.
func (r *Room) Settings() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneSettings(r.settings)
}

// Setting returns one lobby setting and whether it is set.
func (r *Room) Setting(key string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.settings[key]
	return v, ok
}

// SetSetting changes one lobby setting for the host and clears every ready flag so members ready again against the new rules. A peer other than the host is ErrNotHost; setting a value the room already holds changes nothing.
func (r *Room) SetSetting(by netplay.PeerID, key, value string) error {
	if key == "" {
		return errors.New("gameserver: empty setting key")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrRoomNotFound
	}
	if _, isSpec := r.spectators[by]; isSpec {
		return ErrNotHost
	}
	if by != r.hostLocked() {
		return ErrNotHost
	}
	if old, ok := r.settings[key]; ok && old == value {
		return nil
	}
	if r.settings == nil {
		r.settings = make(map[string]string)
	}
	r.settings[key] = value
	for _, peer := range r.order {
		if r.ready[peer] {
			r.emitLocked(LobbyEvent{Kind: LobbyReadyChanged, Room: r.id, Peer: peer, Ready: false})
		}
	}
	clear(r.ready)
	return nil
}

// StartBy starts the room's match through its host once every other member is ready. A peer other than the host is ErrNotHost; a peer of a HostServer room passes 0. A lobby that is not all ready is ErrNotReady.
func (r *Room) StartBy(peer netplay.PeerID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(r.members) == 0 {
		return ErrRoomNotFound
	}
	if _, isSpec := r.spectators[peer]; isSpec {
		return ErrNotHost
	}
	if peer != r.hostLocked() {
		return ErrNotHost
	}
	if !r.allReadyLocked() {
		return ErrNotReady
	}
	return r.startLocked(nil)
}

// checkPassword reports whether password opens the room and, when it does not, ErrPasswordRequired for a protected room joined without JoinPassword or ErrWrongPassword otherwise.
func (r *Room) checkPassword(password string) (bool, error) {
	r.mu.Lock()
	salt, hash := r.passwordSalt, r.passwordHash
	r.mu.Unlock()
	if len(hash) == 0 {
		return true, nil
	}
	key, err := scrypt.Key([]byte(password), salt, scryptN, scryptR, scryptP, len(hash))
	if err != nil {
		return false, ErrWrongPassword
	}
	if subtle.ConstantTimeCompare(key, hash) != 1 {
		return false, ErrWrongPassword
	}
	return true, nil
}

// emitLocked appends an event on the room's owner; the caller holds r.mu.
func (r *Room) emitLocked(e LobbyEvent) {
	if r.owner != nil {
		r.owner.emit(e)
	}
}

// hashPassword returns the salt and hash for password, or nils for an empty one.
func hashPassword(password string) (salt, hash []byte, err error) {
	if password == "" {
		return nil, nil, nil
	}
	salt = make([]byte, passwordSalt)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	hash, err = scrypt.Key([]byte(password), salt, scryptN, scryptR, scryptP, passwordKey)
	if err != nil {
		return nil, nil, err
	}
	return salt, hash, nil
}

// cloneSettings copies a settings map, sorted for deterministic output.
func cloneSettings(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = in[k]
	}
	return out
}
