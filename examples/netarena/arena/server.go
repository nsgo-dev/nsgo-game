package arena

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// ServerConfig configures an arena Server backed by gameserver.Host.
type ServerConfig struct {
	// RoomCapacity is the maximum players per room; zero defaults to 4.
	RoomCapacity int
	// TickRate is each room match's fixed update rate in Hz; zero defaults to DefaultTickRate.
	TickRate int
	// IdleTimeout stops a room's match after it stays empty for this long; zero uses gameserver.DefaultIdleTimeout.
	IdleTimeout time.Duration
	// EmptyTimeout closes an empty room after this long; zero defaults to 2 minutes.
	EmptyTimeout time.Duration
	// HostStep is how often Host drains transport events and checks room lifecycles; zero uses Host's default (5ms).
	HostStep time.Duration
	// Guard enforces per-peer rate and message size limits; nil installs a sensible default guard.
	Guard *gameserver.Guard
	// Health, when non-nil, receives per-match tick histograms, overruns, guard counters, and transport inbox counters.
	Health *gameserver.Health
	// TransportName labels InboxCollector series when Health is set; empty defaults to "arena".
	TransportName string
	// OnMatchStart is called when a room's match is created by Host.NewMatch.
	OnMatchStart func(roomID uint64)
	// OnMatchStop is called from a room match's OnStop hook when the match ends.
	OnMatchStop func(roomID uint64)
}

// DefaultGuard returns the default per-peer guard used by Server when ServerConfig.Guard is nil.
func DefaultGuard() *gameserver.Guard {
	return &gameserver.Guard{
		Policy: gameserver.LimitDisconnect,
		Limits: gameserver.Limits{
			PacketsPerSecond: 240,
			BytesPerSecond:   32768,
			MaxMessageSize:   256,
		},
	}
}

// Server wires a gameserver.Host over any gameserver.Transport (WebSocket, UDP, or loopback)
// and runs one authoritative arena World match per active room.
type Server struct {
	Host  *gameserver.Host
	Rooms *gameserver.Rooms

	cfg          ServerConfig
	mu           sync.Mutex
	tagged       map[string]uint64
	roomTag      map[uint64]string
	stoppedEpoch map[uint64]uint64
	started      atomic.Int64
	stopped      atomic.Int64
	roomSent     atomic.Int64
	bytesIn      atomic.Uint64
	bytesOut     atomic.Uint64
}

// NewServer constructs a Server driving transport with cfg.
func NewServer(transport gameserver.Transport, cfg ServerConfig) *Server {
	if cfg.RoomCapacity <= 0 {
		cfg.RoomCapacity = 4
	}
	if cfg.TickRate <= 0 {
		cfg.TickRate = DefaultTickRate
	}
	if cfg.EmptyTimeout <= 0 {
		cfg.EmptyTimeout = 2 * time.Minute
	}
	guard := cfg.Guard
	if guard == nil {
		guard = DefaultGuard()
	}

	rooms := gameserver.NewRooms()
	rooms.EmptyTimeout = cfg.EmptyTimeout

	s := &Server{
		Rooms:        rooms,
		cfg:          cfg,
		tagged:       make(map[string]uint64),
		roomTag:      make(map[uint64]string),
		stoppedEpoch: make(map[uint64]uint64),
	}
	runner := &gameserver.Runner{}
	if cfg.Health != nil {
		runner.Health = cfg.Health
		runner.OnOverrun = cfg.Health.OnOverrun(nil)
		cfg.Health.AddCollector(gameserver.GuardCollector(guard))
		if rep, ok := transport.(netplay.InboxReporter); ok {
			name := cfg.TransportName
			if name == "" {
				name = "arena"
			}
			cfg.Health.AddCollector(gameserver.InboxCollector(name, rep))
		}
	}

	s.Host = &gameserver.Host{
		Transport:   transport,
		Guard:       guard,
		Rooms:       rooms,
		Runner:      runner,
		IdleTimeout: cfg.IdleTimeout,
		Step:        cfg.HostStep,
		OnEvent:     s.onEvent,
		Route:       s.route,
		NewMatch:    s.newMatch,
	}
	return s
}

// Metrics returns a live gameserver.Metrics snapshot for this server instance.
func (s *Server) Metrics() gameserver.Metrics {
	return gameserver.Metrics{
		Peers:    len(s.Host.Transport.Peers()),
		Rooms:    len(s.Rooms.List()),
		BytesIn:  s.bytesIn.Load(),
		BytesOut: s.bytesOut.Load(),
	}
}

// Run runs the underlying gameserver.Host until ctx is canceled.
func (s *Server) Run(ctx context.Context) error {
	return s.Host.Run(ctx)
}

// StartedMatches returns how many room matches Host has created.
func (s *Server) StartedMatches() int64 {
	return s.started.Load()
}

// StoppedMatches returns how many room matches have completed OnStop.
func (s *Server) StoppedMatches() int64 {
	return s.stopped.Load()
}

// SnapshotsSent returns the total number of snapshot packets transmitted to peers.
func (s *Server) SnapshotsSent() int64 {
	return s.roomSent.Load()
}

func (s *Server) onEvent(ev netplay.PeerEvent) {
	if ev.Kind == netplay.PeerLeft || ev.Kind == netplay.PeerDropped {
		s.pruneClosedTags()
	}
}

func (s *Server) route(room *gameserver.Room, packet netplay.Packet) *gameserver.Room {
	if len(packet.Payload) == 0 {
		return nil
	}
	s.bytesIn.Add(uint64(len(packet.Payload)))
	switch packet.Payload[0] {
	case MsgJoin:
		req, err := DecodeJoin(packet.Payload)
		if err != nil {
			return nil
		}
		joined, err := s.seatPeer(packet.From, req.Room, room)
		if err != nil {
			return nil
		}
		welcome := EncodeWelcome(Welcome{
			RoomID: joined.ID(),
			PeerID: packet.From,
		})
		if err := sendControl(s.Host.Transport, packet.From, welcome); err == nil {
			s.bytesOut.Add(uint64(len(welcome)))
		}
		// MsgJoin is handled by the host router, not queued as a simulation input.
		return nil
	case MsgInput:
		if _, err := DecodeInput(packet.Payload); err != nil {
			return nil
		}
		return room
	default:
		return nil
	}
}

func (s *Server) seatPeer(peer netplay.PeerID, tag string, current *gameserver.Room) (*gameserver.Room, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if current != nil {
		curTag := s.roomTag[current.ID()]
		// Already seated in the matching room.
		if curTag == tag {
			_ = s.ensureRunningLocked(current)
			return current, nil
		}
		s.Rooms.Leave(current.ID(), peer)
	}

	var room *gameserver.Room
	var err error
	if tag != "" {
		room, err = s.joinTaggedLocked(tag, peer)
	} else {
		room, err = s.joinQuickLocked(peer)
	}
	if err != nil {
		return nil, err
	}
	if err := s.ensureRunningLocked(room); err != nil {
		return nil, err
	}
	return room, nil
}

// ensureRunningLocked starts room's match when the room is waiting or when Host
// previously idle-stopped the match for the room's current epoch.
func (s *Server) ensureRunningLocked(room *gameserver.Room) error {
	state := room.State()
	if state == gameserver.RoomWaiting {
		return room.Start()
	}
	if state == gameserver.RoomRunning {
		if stopped, ok := s.stoppedEpoch[room.ID()]; ok && stopped == room.Epoch() {
			return room.Start()
		}
	}
	return nil
}

func (s *Server) joinTaggedLocked(tag string, peer netplay.PeerID) (*gameserver.Room, error) {
	if id, ok := s.tagged[tag]; ok {
		existing, exists := s.Rooms.Get(id)
		if exists && existing.State() != gameserver.RoomEnded {
			join, err := s.Rooms.Join(id, peer)
			if err == nil {
				return join.Room, nil
			}
		} else {
			delete(s.roomTag, id)
		}
		delete(s.tagged, tag)
	}
	room, err := s.Rooms.Create(s.cfg.RoomCapacity, false)
	if err != nil {
		return nil, err
	}
	room.SetLabel(map[string]string{"tag": tag})
	s.tagged[tag] = room.ID()
	s.roomTag[room.ID()] = tag
	join, err := s.Rooms.Join(room.ID(), peer)
	if err != nil {
		return nil, err
	}
	return join.Room, nil
}

func (s *Server) joinQuickLocked(peer netplay.PeerID) (*gameserver.Room, error) {
	for _, info := range s.Rooms.List() {
		if info.Private || info.HasPassword || info.State == gameserver.RoomEnded {
			continue
		}
		if info.Label["tag"] != "" {
			continue
		}
		if info.Members >= info.Capacity {
			continue
		}
		join, err := s.Rooms.Join(info.ID, peer)
		if err == nil {
			return join.Room, nil
		}
	}
	room, err := s.Rooms.Create(s.cfg.RoomCapacity, false)
	if err != nil {
		return nil, err
	}
	join, err := s.Rooms.Join(room.ID(), peer)
	if err != nil {
		return nil, err
	}
	return join.Room, nil
}

func sendControl(tr netplay.Transport, to netplay.PeerID, payload []byte) error {
	err := tr.Send(to, netplay.ChannelReliableOrdered, payload)
	if errors.Is(err, netplay.ErrUnsupportedChannel) {
		return tr.Send(to, netplay.ChannelUnreliable, payload)
	}
	return err
}

func (s *Server) pruneClosedTags() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tag, id := range s.tagged {
		if _, ok := s.Rooms.Get(id); !ok {
			delete(s.tagged, tag)
		}
	}
	for id := range s.roomTag {
		if _, ok := s.Rooms.Get(id); !ok {
			delete(s.roomTag, id)
		}
	}
	for id := range s.stoppedEpoch {
		if _, ok := s.Rooms.Get(id); !ok {
			delete(s.stoppedEpoch, id)
		}
	}
}

func (s *Server) newMatch(room *gameserver.Room) *gameserver.Match {
	world := NewWorld(room.ID())
	roomID := room.ID()
	epoch := room.Epoch()
	s.started.Add(1)
	if s.cfg.OnMatchStart != nil {
		s.cfg.OnMatchStart(roomID)
	}
	return &gameserver.Match{
		Name: fmt.Sprintf("room-%d", roomID),
		Rate: s.cfg.TickRate,
		Update: func(dt time.Duration) {
			members := room.Members()
			world.SyncMembers(members)
			for _, member := range members {
				for {
					pkt, ok := room.Recv(member)
					if !ok {
						break
					}
					if in, err := DecodeInput(pkt.Payload); err == nil {
						world.SetInput(member, in)
					}
				}
			}
			world.Step(dt)
			room.Advance()
			if len(members) == 0 {
				return
			}
			payload := EncodeSnapshot(world.Snapshot())
			for _, member := range members {
				if err := s.Host.Transport.Send(member, netplay.ChannelUnreliable, payload); err == nil {
					s.roomSent.Add(1)
					s.bytesOut.Add(uint64(len(payload)))
				}
			}
		},
		OnStop: func() {
			s.mu.Lock()
			s.stoppedEpoch[roomID] = epoch
			s.mu.Unlock()
			s.stopped.Add(1)
			if s.cfg.OnMatchStop != nil {
				s.cfg.OnMatchStop(roomID)
			}
		},
	}
}
