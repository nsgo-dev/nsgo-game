package main

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// MembershipKind is what happened to a player's seat in a room.
type MembershipKind uint8

// The membership changes a SessionServer reports.
const (
	// MemberJoined is a new player seated in a room.
	MemberJoined MembershipKind = iota + 1
	// MemberRejoined is a player who dropped getting their seat and state back within the grace period.
	MemberRejoined
	// MemberDropped is a player whose connection was lost; their seat is held for the grace period.
	MemberDropped
	// MemberLeft is a player who left on purpose, or whom the server removed; their seat is free at once.
	MemberLeft
	// MemberExpired is a dropped player whose grace period ran out; their seat is free.
	MemberExpired
)

// String returns the kind's name.
func (k MembershipKind) String() string {
	switch k {
	case MemberJoined:
		return "joined"
	case MemberRejoined:
		return "rejoined"
	case MemberDropped:
		return "dropped"
	case MemberLeft:
		return "left"
	case MemberExpired:
		return "expired"
	}
	return "unknown"
}

// Membership is one change to a room's players.
type Membership struct {
	Kind   MembershipKind
	Code   string
	Player netplay.PeerID
}

// roomLinger is how much longer than the grace period an empty room and its match are kept, so that the rules expire the last dropped player and close the room before the host would.
const roomLinger = 2 * time.Second

// SessionServer runs the co-op rules of Server over a network: a gameserver.Host admits clients over any server transport, seats them in rooms by code, and runs one match per room at the rules' tick rate, which advances the room and sends each player their own View.
//
// A player is known by the peer ID the transport gives them, which a client keeps across a dropped connection by resuming its session with a resume token. Give the transport an Auth.GracePeriod equal to the rules' RejoinGrace, so the transport keeps a dropped peer's ID exactly as long as the room keeps its seat.
type SessionServer struct {
	// Host admits clients, routes their requests and runs the rooms' matches; Run runs it.
	Host *gameserver.Host

	rules        *Server
	cfg          CoopConfig
	onMembership func(Membership)
	eventMu      sync.Mutex

	mu    sync.Mutex
	rooms map[string]*gameserver.Room
	seats map[netplay.PeerID]string
}

// NewSessionServer returns a server of the rules cfg over transport. onMembership, when not nil, receives every change to a room's players, one call at a time; it runs on the server's goroutines, so it must not block.
func NewSessionServer(transport gameserver.Transport, cfg CoopConfig, onMembership func(Membership)) (*SessionServer, error) {
	rules, err := NewServer(cfg)
	if err != nil {
		return nil, err
	}
	linger := cfg.RejoinGrace + roomLinger
	rooms := gameserver.NewRooms()
	rooms.EmptyTimeout = linger
	s := &SessionServer{
		rules:        rules,
		cfg:          cfg,
		onMembership: onMembership,
		rooms:        make(map[string]*gameserver.Room),
		seats:        make(map[netplay.PeerID]string),
	}
	s.Host = &gameserver.Host{
		Transport: transport,
		Guard: &gameserver.Guard{
			Policy: gameserver.LimitDisconnect,
			Limits: gameserver.Limits{PacketsPerSecond: 120, BytesPerSecond: 8192, MaxMessageSize: 2 + maxCodeLen},
		},
		Rooms:       rooms,
		Runner:      &gameserver.Runner{},
		IdleTimeout: linger,
		OnEvent:     s.onEvent,
		Route:       s.route,
		NewMatch:    s.newMatch,
	}
	return s, nil
}

// Rules returns the authoritative rules the server runs, through which the game's own rules act on players, such as Down when a player's health runs out. Their room codes are the codes clients join by, and their player IDs are PlayerID of the clients' peer IDs.
func (s *SessionServer) Rules() *Server { return s.rules }

// Run serves clients until ctx is canceled.
func (s *SessionServer) Run(ctx context.Context) error { return s.Host.Run(ctx) }

// PlayerID is the rules' ID of the player a client with peer ID is.
func PlayerID(peer netplay.PeerID) string { return strconv.FormatUint(uint64(peer), 10) }

// route handles what a client sends, a request for a seat or its player's input, and delivers nothing to a room's match.
func (s *SessionServer) route(_ *gameserver.Room, p netplay.Packet) *gameserver.Room {
	if len(p.Payload) > 0 && p.Payload[0] == msgInput {
		s.input(p.From, p.Payload)
		return nil
	}
	h, err := decodeHello(p.Payload)
	if err != nil {
		return nil
	}
	code, refusal := s.seat(p.From, h)
	if refusal != 0 {
		s.send(p.From, encodeRefused(refusal))
		return nil
	}
	s.send(p.From, encodeWelcome(welcome{code: code, you: p.From}))
	return nil
}

// input sets the directions a seated peer's player holds, and ignores a malformed message or one from a peer with no seat.
func (s *SessionServer) input(peer netplay.PeerID, payload []byte) {
	in, err := decodeInput(payload)
	if err != nil {
		return
	}
	s.mu.Lock()
	code, ok := s.seats[peer]
	s.mu.Unlock()
	if ok {
		_ = s.rules.SetInput(code, PlayerID(peer), in)
	}
}

// seat gives peer a seat in the room h asks for and returns the room's code, or why it gave none.
func (s *SessionServer) seat(peer netplay.PeerID, h hello) (string, Refusal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var room *gameserver.Room
	code := h.code
	if h.create {
		r, err := s.Host.Rooms.Create(s.cfg.MaxPlayers, true)
		if err != nil {
			return "", RefusedBusy
		}
		code = r.Code()
		if err := s.rules.CreateRoom(code); err != nil {
			r.End()
			return "", RefusedBusy
		}
		s.rooms[code], room = r, r
	} else if room = s.rooms[code]; room == nil {
		return "", RefusedUnknownRoom
	}

	// A client asking for another room gives up the seat it has.
	if old, ok := s.seats[peer]; ok && old != code {
		s.removeLocked(peer, old, MemberLeft)
	}

	id := PlayerID(peer)
	kind := MemberJoined
	err := s.rules.Join(code, id)
	switch {
	case errors.Is(err, ErrInRoom):
		switch err = s.rules.Rejoin(code, id); {
		case errors.Is(err, ErrConnected):
			// A repeated request from a seated player, as after a resumed connection that had not dropped yet.
			kind, err = 0, nil
		case err == nil:
			kind = MemberRejoined
		case errors.Is(err, ErrGraceOver):
			// The rules have not ticked the expiry yet: the old seat is gone, so the player joins anew.
			_ = s.rules.Remove(code, id)
			s.emit(Membership{Kind: MemberExpired, Code: code, Player: peer})
			err = s.rules.Join(code, id)
		}
	}
	switch {
	case errors.Is(err, ErrRoomFull):
		return "", RefusedRoomFull
	case errors.Is(err, ErrUnknownRoom):
		delete(s.rooms, code)
		room.End()
		return "", RefusedUnknownRoom
	case err != nil:
		return "", RefusedBusy
	}
	if _, err := s.Host.Rooms.Join(room.ID(), peer); err != nil {
		// The rules seated the player but the host cannot: give the seat back so the two agree.
		if kind == MemberRejoined {
			_ = s.rules.Leave(code, id)
		} else if kind == MemberJoined {
			_ = s.rules.Remove(code, id)
		}
		switch {
		case errors.Is(err, gameserver.ErrRoomFull):
			return "", RefusedRoomFull
		case errors.Is(err, gameserver.ErrRoomNotFound), errors.Is(err, gameserver.ErrRoomEnded):
			return "", RefusedUnknownRoom
		}
		return "", RefusedBusy
	}
	// A room's match starts with its first player, as a room cannot start empty; the host then runs it until the room ends.
	if room.State() == gameserver.RoomWaiting {
		if err := room.Start(); err != nil {
			s.Host.Rooms.Leave(room.ID(), peer)
			_ = s.rules.Remove(code, id)
			return "", RefusedBusy
		}
	}
	s.seats[peer] = code
	if kind != 0 {
		s.emit(Membership{Kind: kind, Code: code, Player: peer})
	}
	return code, 0
}

// onEvent keeps the rules in step with the transport's sessions. The host has already taken a dropped or departed peer out of its rooms.
func (s *SessionServer) onEvent(ev netplay.PeerEvent) {
	if ev.Kind == netplay.PeerResumed {
		s.resume(ev.Peer)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	code, ok := s.seats[ev.Peer]
	if !ok {
		return
	}
	switch ev.Kind {
	case netplay.PeerDropped:
		if s.rules.Leave(code, PlayerID(ev.Peer)) == nil {
			s.emit(Membership{Kind: MemberDropped, Code: code, Player: ev.Peer})
		}
	case netplay.PeerLeft:
		// A dropped peer cannot say goodbye, so a PeerLeft for one is its grace period running out on the transport, which may come a tick before the rules see it.
		kind := MemberLeft
		if st, ok := s.rules.Room(code); ok {
			if p, ok := st.Player(PlayerID(ev.Peer)); ok && !p.Connected {
				kind = MemberExpired
			}
		}
		s.removeLocked(ev.Peer, code, kind)
	}
}

// resume gives a peer whose session the transport resumed its held seat back at once, rather than waiting for the client to ask. The host drains a drop, the resume and the client's request in whatever passes they arrive in, so the request can come before the drop: it then finds the player still connected and changes nothing, and only this keeps the drop from holding a reconnected player out of the room until their grace period runs out. It welcomes the peer again, as the drop let go of the input the client may have sent after its request was answered, and a welcome makes the client send it again.
func (s *SessionServer) resume(peer netplay.PeerID) {
	s.mu.Lock()
	code, ok := s.seats[peer]
	s.mu.Unlock()
	if !ok {
		return
	}
	if code, refusal := s.seat(peer, hello{code: code}); refusal == 0 {
		s.send(peer, encodeWelcome(welcome{code: code, you: peer}))
	}
}

// removeLocked frees peer's seat in the room with code at once; s.mu is held.
func (s *SessionServer) removeLocked(peer netplay.PeerID, code string, kind MembershipKind) {
	delete(s.seats, peer)
	if room := s.rooms[code]; room != nil {
		s.Host.Rooms.Leave(room.ID(), peer)
	}
	if s.rules.Remove(code, PlayerID(peer)) == nil {
		s.emit(Membership{Kind: kind, Code: code, Player: peer})
	}
}

// newMatch runs the room's rules one fixed tick at a time and sends every connected player their view. The match ends with the rules' room, once its last player has left or expired.
func (s *SessionServer) newMatch(room *gameserver.Room) *gameserver.Match {
	code := room.Code()
	return &gameserver.Match{
		Name: "coop-" + code,
		Rate: s.cfg.TickRate,
		Update: func(time.Duration) {
			expired, err := s.rules.Tick(code)
			if err != nil {
				s.closeRoom(code, room)
				return
			}
			room.Advance()
			if len(expired) > 0 {
				s.mu.Lock()
				for _, id := range expired {
					peer := peerOf(id)
					if s.seats[peer] == code {
						delete(s.seats, peer)
					}
					s.emit(Membership{Kind: MemberExpired, Code: code, Player: peer})
				}
				s.mu.Unlock()
			}
			st, ok := s.rules.Room(code)
			if !ok {
				return
			}
			v := View{Tick: st.Tick, Charge: st.Charge, Cleared: st.Cleared, Players: make([]ViewPlayer, len(st.Players))}
			for i, p := range st.Players {
				v.Players[i] = ViewPlayer{ID: peerOf(p.ID), Connected: p.Connected, Downed: p.Downed, ReviveProgress: p.ReviveProgress, RespawnProgress: p.RespawnProgress, X: float32(p.Pos.X), Y: float32(p.Pos.Y)}
			}
			for _, m := range room.Members() {
				v.You = m
				_ = s.Host.Transport.Send(m, netplay.ChannelUnreliable, encodeView(v))
			}
		},
	}
}

// closeRoom forgets a room the rules have closed and ends its match.
func (s *SessionServer) closeRoom(code string, room *gameserver.Room) {
	s.mu.Lock()
	if s.rooms[code] == room {
		delete(s.rooms, code)
	}
	s.mu.Unlock()
	room.End()
}

// send sends a reply on the reliable channel where the transport has one.
func (s *SessionServer) send(to netplay.PeerID, payload []byte) {
	err := s.Host.Transport.Send(to, netplay.ChannelReliableOrdered, payload)
	if errors.Is(err, netplay.ErrUnsupportedChannel) {
		_ = s.Host.Transport.Send(to, netplay.ChannelUnreliable, payload)
	}
}

// emit reports m to onMembership, one call at a time.
func (s *SessionServer) emit(m Membership) {
	if s.onMembership == nil {
		return
	}
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	s.onMembership(m)
}

// peerOf is the peer ID of a player ID PlayerID made.
func peerOf(id string) netplay.PeerID {
	n, _ := strconv.ParseUint(id, 10, 32)
	return netplay.PeerID(n)
}
