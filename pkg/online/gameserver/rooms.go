package gameserver

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

var (
	// ErrRoomNotFound reports a room ID or code that names no open room.
	ErrRoomNotFound = errors.New("gameserver: room not found")
	// ErrRoomFull reports a join to a room already at capacity.
	ErrRoomFull = errors.New("gameserver: room full")
	// ErrServerBusy reports that admission is capped or the server is overloaded.
	ErrServerBusy = errors.New("gameserver: server busy")
	// ErrRoomEnded reports an action on a room whose match has ended.
	ErrRoomEnded = errors.New("gameserver: room match ended")
	// ErrNotInRoom reports a packet from a peer that is not a room member.
	ErrNotInRoom = errors.New("gameserver: peer is not in this room")
	// ErrSpectatorsFull reports a spectator join when the room has no open spectator slots.
	ErrSpectatorsFull = errors.New("gameserver: spectator slots full")
	// ErrSpectatorReadOnly reports an inbound gameplay packet sent by a read-only spectator.
	ErrSpectatorReadOnly = errors.New("gameserver: spectators are read-only")
	// ErrAlreadyMember reports a spectator join by a peer already seated as a player in the room.
	ErrAlreadyMember = errors.New("gameserver: peer is already a player in this room")
)

// RoomState is a room's match lifecycle.
type RoomState uint8

const (
	RoomWaiting RoomState = iota // open, match not started
	RoomRunning                  // match in progress
	RoomEnded                    // match ended, next Start begins a new one
)

// String returns "waiting", "running", "ended", or "unknown" for an unrecognized state.
func (s RoomState) String() string {
	switch s {
	case RoomWaiting:
		return "waiting"
	case RoomRunning:
		return "running"
	case RoomEnded:
		return "ended"
	default:
		return "unknown"
	}
}

// RoomInfo is a snapshot of a room for listing.
type RoomInfo struct {
	ID                uint64
	Capacity          int
	SpectatorCapacity int
	State             RoomState
	Epoch             uint64
	Tick              uint64
	Members           int
	Spectators        int
	Private           bool
	Label             map[string]string
	Name              string
	Host              netplay.PeerID
	Ready             int
	HasPassword       bool
	Settings          map[string]string
}

// Join reports a peer's admission and, for a running match, the full snapshot
// it must apply before accepting deltas.
type Join struct {
	Room     *Room
	Epoch    uint64
	Tick     uint64
	Snapshot []byte
}

// Room groups peers for one match. A room owns its members and inbox: packets delivered through one room are never visible to another. The inbox is bounded per member by RoomLimits.
type Room struct {
	id                uint64
	code              string
	capacity          int
	spectatorCapacity int
	private           bool
	created           time.Time
	hasEmptyTimeout   bool
	emptyTimeout      time.Duration

	mu               sync.Mutex
	closed           bool
	emptyAt          time.Time // when the room became empty (created or last member left); zero while occupied
	state            RoomState
	epoch            uint64
	matchData        *datatable.Snapshot
	tick             uint64
	members          map[netplay.PeerID]struct{}
	reservations     map[string]time.Time
	order            []netplay.PeerID // members in join order
	inbox            map[netplay.PeerID][]netplay.Packet
	spectators       map[netplay.PeerID]struct{}
	spectatorOrder   []netplay.PeerID // spectators in join order
	spectatorDropped uint64

	perPeer  int // resolved RoomLimits.PerPeer, 0 for none
	warning  int // resolved RoomLimits.Warning, 0 for none
	queued   int
	dropped  uint64
	refused  uint64
	warnings uint64
	backlog  bool
	handler  MatchHandler
	label    map[string]string

	name         string
	host         netplay.PeerID
	hostPolicy   HostPolicy
	ready        map[netplay.PeerID]bool
	settings     map[string]string
	passwordSalt []byte
	passwordHash []byte
	owner        *Rooms
}

// Reservation is an opaque seat claim for one account until Expires.
type Reservation struct {
	Room    uint64
	Account string
	Expires time.Time
}

// Reserve holds one room seat for account until ttl elapses.
func (rs *Rooms) Reserve(id uint64, account string, ttl time.Duration) (Reservation, error) {
	if account == "" {
		return Reservation{}, errors.New("gameserver: empty reservation account")
	}
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	rs.mu.Lock()
	r := rs.rooms[id]
	rs.mu.Unlock()
	if r == nil {
		return Reservation{}, ErrRoomNotFound
	}
	now := rs.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return Reservation{}, ErrRoomNotFound
	}
	if r.state == RoomEnded {
		return Reservation{}, ErrRoomEnded
	}
	for a, exp := range r.reservations {
		if !now.Before(exp) {
			delete(r.reservations, a)
		}
	}
	if _, ok := r.reservations[account]; !ok && len(r.members)+len(r.reservations) >= r.capacity {
		return Reservation{}, ErrRoomFull
	}
	r.reservations[account] = now.Add(ttl)
	return Reservation{Room: id, Account: account, Expires: now.Add(ttl)}, nil
}

// Claim converts a live reservation into a connected room member, passing res.Account to the match handler's JoinAttempt. The reservation is consumed in the same locked step that admits the peer, so no other join can take the seat in between; a claim that fails for any other reason, such as a handler refusal or a busy server, keeps the reservation until it expires. A reservation that does not exist or has expired is ErrRoomFull.
func (rs *Rooms) Claim(res Reservation, peer netplay.PeerID) (Join, error) {
	rs.mu.Lock()
	r := rs.rooms[res.Room]
	rs.mu.Unlock()
	if r == nil {
		return Join{}, ErrRoomNotFound
	}
	// Refuse a missing or expired reservation before the match handler sees the claim; join checks it again under the same lock that admits the peer.
	now := rs.now()
	r.mu.Lock()
	closed := r.closed
	exp, ok := r.reservations[res.Account]
	r.mu.Unlock()
	if closed {
		return Join{}, ErrRoomNotFound
	}
	if !ok || !now.Before(exp) {
		return Join{}, ErrRoomFull
	}
	return rs.join(r, peer, res.Account, nil, true)
}

// ID returns the room's manager-assigned ID.
func (r *Room) ID() uint64 { return r.id }

// Code returns the join code of a private room, or "" for a public one.
func (r *Room) Code() string { return r.code }

// Capacity returns the maximum number of peers.
func (r *Room) Capacity() int { return r.capacity }

// State returns the match lifecycle state.
func (r *Room) State() RoomState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// Epoch returns the current match epoch. Every Start begins a new epoch.
func (r *Room) Epoch() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// MatchData returns the current epoch and its pinned data together. The
// snapshot stays available after End until the next Start.
func (r *Room) MatchData() (epoch uint64, data *datatable.Snapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch, r.matchData
}

// Tick returns the room's current fixed-step tick.
func (r *Room) Tick() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tick
}

// Advance increments the room's tick while a match runs.
func (r *Room) Advance() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == RoomRunning {
		r.tick++
	}
}

// Members returns the current peers in join order. A peer that leaves and joins again moves to the end.
func (r *Room) Members() []netplay.PeerID {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append(make([]netplay.PeerID, 0, len(r.order)), r.order...)
}

// Broadcast sends payload to the room's current members in join order, skipping the peers in except (such as the sender), and returns the members whose send failed in that order.
func (r *Room) Broadcast(tx netplay.Transport, ch netplay.Channel, payload []byte, except ...netplay.PeerID) []netplay.PeerID {
	if r == nil {
		return nil
	}
	return broadcastExcept(tx, r.Members(), ch, payload, except)
}

// Start begins a match, or starts the next one after End: the epoch advances
// and the tick resets to zero so every client can drop the previous match's
// tick state without waiting for the counter to wrap past it.
func (r *Room) Start() error {
	return r.StartWithData(nil)
}

// StartWithData starts a match and pins data as part of the same epoch change.
// Use a snapshot from the data set when starting a new match, or the original
// snapshot when replaying one.
func (r *Room) StartWithData(data *datatable.Snapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.startLocked(data)
}

func (r *Room) startLocked(data *datatable.Snapshot) error {
	if r.closed || len(r.members) == 0 {
		return ErrRoomNotFound
	}
	r.state = RoomRunning
	r.epoch++
	r.matchData = data
	r.tick = 0
	clear(r.ready)
	return nil
}

// End ends the running match and discards the packets still queued in the room's inbox. The room stays open so its peers can see the result; a later Start begins the next epoch.
func (r *Room) End() {
	r.mu.Lock()
	r.state = RoomEnded
	r.clearInboxLocked()
	owner := r.owner
	r.mu.Unlock()
	owner.notifyStateChange()
}

// Deliver routes a packet from a member into this room's inbox. A peer outside the room cannot inject packets, and read-only spectators are refused with ErrSpectatorReadOnly, so one room's traffic never reaches another and spectators cannot inject gameplay input. The member's queue is bounded by RoomLimits.PerPeer: past it an unreliable packet drops the member's oldest unreliable one, and a reliable packet that has none to evict is refused with ErrRoomInboxFull.
func (r *Room) Deliver(from netplay.PeerID, p netplay.Packet) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == RoomEnded {
		return ErrRoomEnded
	}
	if _, isSpec := r.spectators[from]; isSpec {
		r.spectatorDropped++
		return ErrSpectatorReadOnly
	}
	if _, ok := r.members[from]; !ok {
		return ErrNotInRoom
	}
	return r.enqueueLocked(from, p)
}

// Recv pops the next packet delivered by peer. Non-members and empty inboxes report false. To read every member fairly, use Drain.
func (r *Room) Recv(peer netplay.PeerID) (netplay.Packet, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.popLocked(peer)
}

// Rooms manages the rooms of one server process.
type Rooms struct {
	// EmptyTimeout is how long an empty room stays open before Tick closes it.
	EmptyTimeout time.Duration
	// Snapshot, when set, returns the full state a late joiner needs before
	// deltas. It is called for a join to a running match.
	Snapshot func(*Room) []byte
	// CodeGenerator makes private room codes; nil uses six random letters.
	CodeGenerator func() string
	// Now is the clock for empty-room timeouts; nil uses time.Now.
	Now func() time.Time

	// beforeJoin is a test-only hook invoked between lookup and locking r.mu.
	beforeJoin func(*Room)

	// joinOrCreateMu serializes the select-and-admit operation so concurrent callers do not all create rooms for the same waiting seats.
	joinOrCreateMu sync.Mutex

	mu     sync.Mutex
	nextID uint64
	limits RoomLimits
	rooms  map[uint64]*Room
	codes  map[string]*Room

	// HostPolicy decides who a room's host is when no peer was named at creation; the zero value is HostOldest.
	HostPolicy HostPolicy
	// Modes are the modes QuickJoin may place peers in, keyed by the mode name a room carries in its "mode" setting.
	Modes map[string]ModeConfig
	// quickMu serializes QuickJoin, so concurrent calls fill existing rooms instead of each opening one.
	quickMu sync.Mutex

	// lobbyMu guards the lobby events, which are appended while a room's mu is held and drained by the game.
	lobbyMu     sync.Mutex
	lobbyEvents []LobbyEvent

	// admitMu guards the process-wide admission state. It is a leaf lock: it may be taken while holding rs.mu or a room's mu, and nothing else is locked while it is held.
	admitMu    sync.Mutex
	capacity   Capacity
	busy       func() bool
	members    int
	spectators int

	// seatMu is a leaf lock guarding seats and spectatorSeats, the index of every room each peer is seated in. It is taken while a room's mu is held, so seats change together with that room's membership.
	seatMu         sync.Mutex
	seats          map[netplay.PeerID]map[uint64]*Room
	spectatorSeats map[netplay.PeerID]map[uint64]*Room

	// stateMu is a leaf lock guarding stateCh, which closes whenever a room ends, closes, or becomes empty so Drain.Run wakes without polling.
	stateMu sync.Mutex
	stateCh chan struct{}
}

// JoinOrCreate admits peer to the lowest-numbered public waiting room without a password that has a free seat, or creates a new public room with capacity seats. It retries when a separate direct Join fills or closes the selected room between the selection and admission. A non-positive capacity uses the default room capacity.
func (rs *Rooms) JoinOrCreate(capacity int, peer netplay.PeerID) (Join, error) {
	if rs == nil {
		return Join{}, ErrRoomNotFound
	}
	rs.joinOrCreateMu.Lock()
	defer rs.joinOrCreateMu.Unlock()

	for {
		var pick uint64
		for _, info := range rs.List() {
			// JoinOrCreate has no password argument, and Join refuses a protected room, so password rooms are not eligible.
			if info.Private || info.HasPassword || info.State != RoomWaiting || info.Members >= info.Capacity {
				continue
			}
			if pick == 0 || info.ID < pick {
				pick = info.ID
			}
		}
		if pick != 0 {
			join, err := rs.Join(pick, peer)
			if errors.Is(err, ErrRoomFull) || errors.Is(err, ErrRoomNotFound) {
				continue
			}
			return join, err
		}
		room, err := rs.Create(capacity, false)
		if err != nil {
			return Join{}, err
		}
		join, err := rs.Join(room.ID(), peer)
		if errors.Is(err, ErrRoomFull) {
			continue
		}
		return join, err
	}
}

// Capacity limits process-wide admission across all rooms. A zero field leaves that limit off.
type Capacity struct {
	// MaxRooms caps the number of open rooms; Create past it returns ErrServerBusy.
	MaxRooms int
	// MaxMembers caps the number of player members across all rooms; a join of a new member past it returns ErrServerBusy. Spectators do not count against MaxMembers.
	MaxMembers int
	// MaxSpectators caps the number of spectators across all rooms; a spectator join past it returns ErrServerBusy. Zero leaves the process-wide spectator cap off.
	MaxSpectators int
	// OverrunRatio, when positive with SetLoad, also marks admission busy when
	// Load.OverrunRatio passes it even if Load.Busy is false (for example 0.05
	// for 5%). Zero relies on Load.Busy and Load.MailboxWarning.
	OverrunRatio float64
	// Window is the load measurement window associated with OverrunRatio.
	// Configure Runner.LoadPolicy.Window to control the window Runner.Load aggregates.
	Window time.Duration
}

// SetCapacity sets the process-wide admission limits and an optional busy callback. While busy reports true, Create and the join of a new member return ErrServerBusy; members already in a room keep resuming and leaving. busy runs without any Rooms or Room lock held, so it may call back into Rooms; a nil busy is never busy.
func (rs *Rooms) SetCapacity(c Capacity, busy func() bool) {
	rs.admitMu.Lock()
	rs.capacity, rs.busy = c, busy
	rs.admitMu.Unlock()
}

// SetLoad sets the process-wide admission limits and a Runner.Load callback.
// While load reports Busy, MailboxWarning, or an OverrunRatio past
// c.OverrunRatio (when positive), Create and the join of a new member return
// ErrServerBusy; members already in a room keep resuming and leaving. load
// runs without any Rooms or Room lock held; a nil load checks only room and
// member caps.
func (rs *Rooms) SetLoad(c Capacity, load func() Load) {
	var busy func() bool
	if load != nil {
		overrunRatio := c.OverrunRatio
		busy = func() bool {
			l := load()
			return l.Busy || l.MailboxWarning || (overrunRatio > 0 && l.OverrunRatio > overrunRatio)
		}
	}
	rs.SetCapacity(c, busy)
}

// MemberCount returns the number of members across all open rooms, the count MaxMembers caps.
func (rs *Rooms) MemberCount() int {
	rs.admitMu.Lock()
	defer rs.admitMu.Unlock()
	return rs.members
}

// overloaded calls the busy callback with no lock held.
func (rs *Rooms) overloaded() bool {
	rs.admitMu.Lock()
	busy := rs.busy
	rs.admitMu.Unlock()
	return busy != nil && busy()
}

// NewRooms returns an empty room manager.
func NewRooms() *Rooms {
	return &Rooms{rooms: make(map[uint64]*Room), codes: make(map[string]*Room)}
}

// Get returns the open room with id, or false once it is closed or was never opened.
func (rs *Rooms) Get(id uint64) (*Room, bool) {
	if rs == nil {
		return nil, false
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	r, ok := rs.rooms[id]
	return r, ok
}

// Create opens a room. capacity <= 0 uses four players. A private room gets a
// code that JoinCode accepts.
func (rs *Rooms) Create(capacity int, private bool) (*Room, error) {
	return rs.createRoom(0, RoomOptions{Capacity: capacity, Private: private})
}

// createRoom opens a room with a lobby, the common path of Create and CreateWith.
func (rs *Rooms) createRoom(host netplay.PeerID, o RoomOptions) (*Room, error) {
	capacity := o.Capacity
	if capacity <= 0 {
		capacity = 4
	}
	spectatorCapacity := max(o.SpectatorCapacity, 0)
	passwordSalt, passwordHash, err := hashPassword(o.Password)
	if err != nil {
		return nil, err
	}
	if rs.overloaded() {
		return nil, ErrServerBusy
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.admitMu.Lock()
	maxRooms := rs.capacity.MaxRooms
	rs.admitMu.Unlock()
	if maxRooms > 0 && len(rs.rooms) >= maxRooms {
		return nil, fmt.Errorf("%w: %d rooms open", ErrServerBusy, maxRooms)
	}
	if rs.rooms == nil {
		rs.rooms = make(map[uint64]*Room)
		rs.codes = make(map[string]*Room)
	}
	rs.nextID++
	now := rs.now()
	var (
		hasEmptyTimeout bool
		emptyTimeout    time.Duration
	)
	if o.EmptyTimeout != nil {
		hasEmptyTimeout = true
		emptyTimeout = max(*o.EmptyTimeout, 0)
	}
	r := &Room{
		id:                rs.nextID,
		capacity:          capacity,
		spectatorCapacity: spectatorCapacity,
		private:           o.Private,
		created:           now,
		hasEmptyTimeout:   hasEmptyTimeout,
		emptyTimeout:      emptyTimeout,
		emptyAt:           now,
		state:             RoomWaiting,
		members:           make(map[netplay.PeerID]struct{}),
		reservations:      make(map[string]time.Time),
		inbox:             make(map[netplay.PeerID][]netplay.Packet),
		spectators:        make(map[netplay.PeerID]struct{}),
		ready:             make(map[netplay.PeerID]bool),
		name:              o.Name,
		host:              host,
		hostPolicy:        rs.HostPolicy,
		settings:          cloneSettings(o.Settings),
		passwordSalt:      passwordSalt,
		passwordHash:      passwordHash,
		owner:             rs,
	}
	r.applyLimits(rs.limits)
	if r.private {
		for attempt := 0; attempt < 8; attempt++ {
			code := rs.code()
			if code == "" {
				return nil, errors.New("gameserver: empty room code")
			}
			if _, exists := rs.codes[code]; !exists {
				r.code = code
				break
			}
		}
		if r.code == "" {
			return nil, errors.New("gameserver: could not allocate a room code")
		}
	}
	rs.rooms[r.id] = r
	if r.code != "" {
		rs.codes[r.code] = r
	}
	return r, nil
}

// Join admits peer to room id. A join to a running match carries the full
// snapshot from Snapshot, so the joiner applies it before any delta.
func (rs *Rooms) Join(id uint64, peer netplay.PeerID) (Join, error) {
	return rs.JoinWithMeta(id, peer, "", nil)
}

// JoinWithMeta admits a peer after the match handler approves account and metadata.
func (rs *Rooms) JoinWithMeta(id uint64, peer netplay.PeerID, account string, meta []byte) (Join, error) {
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	rs.mu.Unlock()
	if !ok {
		return Join{}, ErrRoomNotFound
	}
	if r.HasPassword() {
		return Join{}, ErrPasswordRequired
	}
	return rs.join(r, peer, account, meta, false)
}

// JoinCode admits peer to the private room with code.
func (rs *Rooms) JoinCode(code string, peer netplay.PeerID) (Join, error) {
	rs.mu.Lock()
	r, ok := rs.codes[code]
	rs.mu.Unlock()
	if !ok {
		return Join{}, ErrRoomNotFound
	}
	if r.HasPassword() {
		return Join{}, ErrPasswordRequired
	}
	return rs.join(r, peer, "", nil, false)
}

// join admits peer to r. With claim set, account must hold a live reservation in r, which the admission consumes: its seat is the one the peer takes, so it does not count against capacity.
func (rs *Rooms) join(r *Room, peer netplay.PeerID, account string, meta []byte, claim bool) (Join, error) {
	if rs.beforeJoin != nil {
		rs.beforeJoin(r)
	}
	// The busy callback runs before r.mu is taken so it can call back into Rooms; it only refuses new members below.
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
	h := r.handler
	if h != nil {
		r.mu.Unlock()
		if ok, reason := h.JoinAttempt(peer, account, append([]byte(nil), meta...)); !ok {
			if reason == "" {
				reason = "join rejected"
			}
			return Join{}, fmt.Errorf("gameserver: join rejected: %s", reason)
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return Join{}, ErrRoomNotFound
		}
		if r.state == RoomEnded {
			r.mu.Unlock()
			return Join{}, ErrRoomEnded
		}
	}
	if _, exists := r.members[peer]; !exists {
		if overloaded {
			r.mu.Unlock()
			return Join{}, ErrServerBusy
		}
		now := rs.now()
		for a, exp := range r.reservations {
			if !now.Before(exp) {
				delete(r.reservations, a)
			}
		}
		held := len(r.reservations)
		if claim {
			if _, ok := r.reservations[account]; !ok {
				r.mu.Unlock()
				return Join{}, ErrRoomFull
			}
			held--
		}
		if len(r.members)+held >= r.capacity {
			r.mu.Unlock()
			return Join{}, ErrRoomFull
		}
		rs.admitMu.Lock()
		maxMembers := rs.capacity.MaxMembers
		full := maxMembers > 0 && rs.members >= maxMembers
		if !full {
			rs.members++
		}
		rs.admitMu.Unlock()
		if full {
			r.mu.Unlock()
			return Join{}, fmt.Errorf("%w: %d members admitted", ErrServerBusy, maxMembers)
		}
		r.members[peer] = struct{}{}
		r.order = append(r.order, peer)
		rs.seat(peer, r)
		// If the peer was previously spectating this room, release its spectator seat so it never holds both roles.
		if _, wasSpec := r.spectators[peer]; wasSpec {
			delete(r.spectators, peer)
			if i := slices.Index(r.spectatorOrder, peer); i >= 0 {
				r.spectatorOrder = slices.Delete(r.spectatorOrder, i, i+1)
			}
			rs.admitMu.Lock()
			rs.spectators--
			rs.admitMu.Unlock()
			rs.unseatSpectator(peer, r.id)
		}
	}
	if claim {
		delete(r.reservations, account)
	}
	r.emptyAt = time.Time{}
	state, epoch, tick := r.state, r.epoch, r.tick
	r.mu.Unlock()
	if h != nil {
		h.Joined(peer)
	}

	join := Join{Room: r, Epoch: epoch, Tick: tick}
	if state == RoomRunning && rs.Snapshot != nil {
		join.Snapshot = rs.Snapshot(r)
	}
	return join, nil
}

// Leave removes peer from room id and reports whether it was a member. The
// room closes after EmptyTimeout once its last member leaves.
func (rs *Rooms) Leave(id uint64, peer netplay.PeerID) bool {
	return rs.LeaveWithReason(id, peer, LeaveQuit)
}

// LeaveWithReason removes a player or spectator peer from room id and notifies the match handler when a player member leaves.
func (rs *Rooms) LeaveWithReason(id uint64, peer netplay.PeerID, reason LeaveReason) bool {
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	rs.mu.Unlock()
	if !ok {
		return false
	}
	r.mu.Lock()
	_, member := r.members[peer]
	delete(r.members, peer)
	if member {
		rs.admitMu.Lock()
		rs.members--
		rs.admitMu.Unlock()
		rs.unseat(peer, r.id)
	}
	_, spectator := r.spectators[peer]
	if spectator {
		delete(r.spectators, peer)
		if i := slices.Index(r.spectatorOrder, peer); i >= 0 {
			r.spectatorOrder = slices.Delete(r.spectatorOrder, i, i+1)
		}
		rs.admitMu.Lock()
		rs.spectators--
		rs.admitMu.Unlock()
		rs.unseatSpectator(peer, r.id)
	}
	if i := slices.Index(r.order, peer); i >= 0 {
		r.order = slices.Delete(r.order, i, i+1)
	}
	delete(r.ready, peer)
	if r.host == peer {
		r.host = 0
		r.emitLocked(LobbyEvent{Kind: LobbyHostChanged, Room: r.id, Host: r.hostLocked()})
	}
	r.dropQueueLocked(peer)
	h := r.handler
	becameEmpty := member && len(r.members) == 0
	if becameEmpty {
		r.emptyAt = rs.now()
	}
	r.mu.Unlock()
	if becameEmpty {
		rs.notifyStateChange()
	}
	if member && h != nil {
		h.Left(peer, reason)
	}
	return member || spectator
}

// Close removes room id from the registry immediately and reports whether it was open.
// Any remaining members are removed in join order, their admission counts and queued
// packets are cleared, and the room's MatchHandler receives Left with reason for each
// removed member. The room's ID and private join code are released, state watchers are
// notified, and a running Host stops the room's match on its next lifecycle pass.
func (rs *Rooms) Close(id uint64, reason LeaveReason) bool {
	if rs == nil {
		return false
	}
	rs.mu.Lock()
	r, ok := rs.rooms[id]
	if !ok {
		rs.mu.Unlock()
		return false
	}
	now := rs.now()
	r.mu.Lock()
	r.closed = true
	members := append([]netplay.PeerID(nil), r.order...)
	memberCount := len(r.members)
	if memberCount > 0 {
		rs.admitMu.Lock()
		rs.members -= memberCount
		rs.admitMu.Unlock()
	}
	for peer := range r.members {
		rs.unseat(peer, r.id)
	}
	clear(r.members)
	r.order = nil
	r.clearSpectatorsLocked(rs)
	clear(r.reservations)
	clear(r.ready)
	r.host = 0
	r.clearInboxLocked()
	r.emptyAt = now
	h := r.handler
	r.mu.Unlock()

	delete(rs.rooms, id)
	if r.code != "" {
		delete(rs.codes, r.code)
	}
	rs.mu.Unlock()

	rs.notifyStateChange()
	if h != nil {
		for _, peer := range members {
			h.Left(peer, reason)
		}
	}
	return true
}

// stateChanged returns a channel closed the next time any room ends, closes, or loses its last member.
func (rs *Rooms) stateChanged() <-chan struct{} {
	rs.stateMu.Lock()
	defer rs.stateMu.Unlock()
	if rs.stateCh == nil {
		rs.stateCh = make(chan struct{})
	}
	return rs.stateCh
}

// notifyStateChange wakes all waiters registered via stateChanged.
func (rs *Rooms) notifyStateChange() {
	if rs == nil {
		return
	}
	rs.stateMu.Lock()
	if rs.stateCh != nil {
		close(rs.stateCh)
		rs.stateCh = nil
	}
	rs.stateMu.Unlock()
}

// RoomOf returns the open room peer is a member of, choosing the lowest room ID when peer is seated in several. It reads an index that joins, claims, leaves and closes keep current, so it neither locks every room nor copies member lists.
func (rs *Rooms) RoomOf(peer netplay.PeerID) (*Room, bool) {
	if rs == nil {
		return nil, false
	}
	rs.seatMu.Lock()
	defer rs.seatMu.Unlock()
	var found *Room
	for id, r := range rs.seats[peer] {
		if found == nil || id < found.id {
			found = r
		}
	}
	return found, found != nil
}

// seat records that peer joined r. The caller holds r.mu.
func (rs *Rooms) seat(peer netplay.PeerID, r *Room) {
	rs.seatMu.Lock()
	defer rs.seatMu.Unlock()
	if rs.seats == nil {
		rs.seats = make(map[netplay.PeerID]map[uint64]*Room)
	}
	rooms := rs.seats[peer]
	if rooms == nil {
		rooms = make(map[uint64]*Room, 1)
		rs.seats[peer] = rooms
	}
	rooms[r.id] = r
}

// unseat records that peer left room id. The caller holds that room's mu.
func (rs *Rooms) unseat(peer netplay.PeerID, id uint64) {
	rs.seatMu.Lock()
	defer rs.seatMu.Unlock()
	rooms := rs.seats[peer]
	delete(rooms, id)
	if len(rooms) == 0 {
		delete(rs.seats, peer)
	}
}

// List returns open rooms ordered by ID.
func (rs *Rooms) List() []RoomInfo {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]RoomInfo, 0, len(rs.rooms))
	for _, r := range rs.rooms {
		r.mu.Lock()
		label := make(map[string]string, len(r.label))
		for k, v := range r.label {
			label[k] = v
		}
		out = append(out, RoomInfo{
			ID: r.id, Capacity: r.capacity, SpectatorCapacity: r.spectatorCapacity,
			State: r.state, Epoch: r.epoch, Tick: r.tick,
			Members: len(r.members), Spectators: len(r.spectators),
			Private: r.private, Label: label,
			Name: r.name, Host: r.hostLocked(), Ready: r.readyCountLocked(),
			HasPassword: len(r.passwordHash) > 0, Settings: cloneSettings(r.settings),
		})
		r.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Tick closes rooms that have been empty for at least their effective empty
// timeout (RoomOptions.EmptyTimeout when set, otherwise Rooms.EmptyTimeout) and
// returns their IDs. A zero timeout closes them as soon as Tick next runs.
func (rs *Rooms) Tick() []uint64 {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	now := rs.now()
	var closed []uint64
	for id, r := range rs.rooms {
		timeout := rs.EmptyTimeout
		if r.hasEmptyTimeout {
			timeout = r.emptyTimeout
		}
		r.mu.Lock()
		empty := len(r.members) == 0 && now.Sub(r.emptyAt) >= timeout
		if empty {
			r.closed = true
			r.clearSpectatorsLocked(rs)
			clear(r.reservations)
			r.clearInboxLocked()
		}
		r.mu.Unlock()
		if !empty {
			continue
		}
		delete(rs.rooms, id)
		if r.code != "" {
			delete(rs.codes, r.code)
		}
		closed = append(closed, id)
	}
	return closed
}

func (rs *Rooms) now() time.Time {
	if rs.Now != nil {
		return rs.Now()
	}
	return time.Now()
}

func (rs *Rooms) code() string {
	if rs.CodeGenerator != nil {
		return rs.CodeGenerator()
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	const letters = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	out := make([]byte, len(b))
	for i := range b {
		out[i] = letters[int(b[i])%len(letters)]
	}
	return string(out)
}

// SetLabel replaces the searchable metadata copied into RoomInfo snapshots.
func (r *Room) SetLabel(label map[string]string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.label = make(map[string]string, len(label))
	for k, v := range label {
		if k != "" {
			r.label[k] = v
		}
	}
}
