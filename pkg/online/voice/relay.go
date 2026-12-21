package voice

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// ServerConfig configures an authoritative voice relay Server.
type ServerConfig struct {
	// Transport is the server-side netplay.Transport (typically router.Sub(netplay.KindVoice)
	// or a dedicated server transport).
	Transport netplay.Transport
	// ProximityRadius is the default maximum Euclidean distance for ChannelProximity2D and
	// ChannelProximity3D relaying. Zero or negative disables distance culling unless a peer
	// overrides its own radius via SetPeerProximityRadius.
	ProximityRadius float32
	// MaxPacketBytes caps incoming voice datagrams before decoding (default PacketHeaderSize + MaxPacketPayloadBytes).
	MaxPacketBytes int
}

// ServerStats reports packet routing and enforcement counters for Server.
type ServerStats struct {
	Received         uint64
	Relayed          uint64
	DroppedMalformed uint64
	DroppedMuted     uint64
	DroppedBanned    uint64
	DroppedChannel   uint64
	CulledProximity  uint64
	CulledDeafened   uint64
	CulledChannel    uint64
}

type serverPeerState struct {
	id              netplay.PeerID
	channelSet      bool
	channel         ChannelKind
	teamID          uint32
	partyID         uint32
	hasPos2D        bool
	pos2D           math2d.Vec2
	hasPos3D        bool
	pos3D           sound.Vec3
	proximityRadius float32
	muted           bool
	deafened        bool
	bannedMask      uint8
}

// Server is an authoritative voice relay enforcing channel isolation (Global, Team, Party,
// Proximity2D, Proximity3D), proximity radius culling, and server-side mute, deafen, and
// channel ban rules over netplay.ChannelUnreliable.
//
// Server always overwrites Packet.Speaker with the authenticated netplay.Packet.From peer ID
// and stamps Packet.GroupID from authoritative server team/party membership so clients cannot
// spoof identity or cross channel boundaries.
type Server struct {
	tx              netplay.Transport
	proximityRadius float32
	maxPacketBytes  int

	peers    map[netplay.PeerID]*serverPeerState
	peerList []*serverPeerState
	targets  []netplay.PeerID
	wireBuf  []byte
	stats    ServerStats
}

// NewServer creates an authoritative voice relay Server over cfg.Transport.
func NewServer(cfg ServerConfig) *Server {
	maxBytes := cfg.MaxPacketBytes
	if maxBytes <= 0 {
		maxBytes = PacketHeaderSize + MaxPacketPayloadBytes
	}
	radius := cfg.ProximityRadius
	if radius != radius || radius < 0 || math.IsInf(float64(radius), 0) {
		radius = 0
	}
	return &Server{
		tx:              cfg.Transport,
		proximityRadius: radius,
		maxPacketBytes:  maxBytes,
		peers:           make(map[netplay.PeerID]*serverPeerState),
		wireBuf:         make([]byte, maxBytes),
	}
}

func (s *Server) ensurePeer(peer netplay.PeerID) *serverPeerState {
	p := s.peers[peer]
	if p != nil {
		return p
	}
	p = &serverPeerState{id: peer}
	s.peers[peer] = p
	s.peerList = append(s.peerList, p)
	slices.SortFunc(s.peerList, func(a, b *serverPeerState) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	return p
}

// RemovePeer deletes all routing, mute, and position state for peer.
func (s *Server) RemovePeer(peer netplay.PeerID) {
	if s == nil {
		return
	}
	if _, ok := s.peers[peer]; !ok {
		return
	}
	delete(s.peers, peer)
	idx := slices.IndexFunc(s.peerList, func(p *serverPeerState) bool { return p.id == peer })
	if idx >= 0 {
		s.peerList = slices.Delete(s.peerList, idx, idx+1)
	}
}

// SetProximityRadius updates the default proximity culling radius for 2D and 3D proximity channels.
func (s *Server) SetProximityRadius(radius float32) {
	if s == nil {
		return
	}
	if radius != radius || radius < 0 || math.IsInf(float64(radius), 0) {
		radius = 0
	}
	s.proximityRadius = radius
}

// SetPeerChannel assigns peer's authoritative active voice channel. Once set, packets from peer
// targeting a different channel are dropped, and peer only receives packets matching ch.
func (s *Server) SetPeerChannel(peer netplay.PeerID, ch ChannelKind) {
	if s == nil || peer == 0 || !ch.Valid() {
		return
	}
	p := s.ensurePeer(peer)
	p.channel = ch
	p.channelSet = true
}

// ClearPeerChannel removes peer's single-channel lock so peer may send and receive any
// non-banned channel whose team, party, or proximity rules it satisfies.
func (s *Server) ClearPeerChannel(peer netplay.PeerID) {
	if s == nil || peer == 0 {
		return
	}
	if p := s.peers[peer]; p != nil {
		p.channelSet = false
	}
}

// SetPeerTeam sets peer's authoritative team ID for ChannelTeam isolation (0 means no team).
func (s *Server) SetPeerTeam(peer netplay.PeerID, teamID uint32) {
	if s == nil || peer == 0 {
		return
	}
	s.ensurePeer(peer).teamID = teamID
}

// SetPeerParty sets peer's authoritative party ID for ChannelParty isolation (0 means no party).
func (s *Server) SetPeerParty(peer netplay.PeerID, partyID uint32) {
	if s == nil || peer == 0 {
		return
	}
	s.ensurePeer(peer).partyID = partyID
}

// SetPeerPosition2D updates peer's authoritative 2D world position used for ChannelProximity2D culling.
func (s *Server) SetPeerPosition2D(peer netplay.PeerID, pos math2d.Vec2) {
	if s == nil || peer == 0 {
		return
	}
	p := s.ensurePeer(peer)
	p.pos2D = pos
	p.hasPos2D = true
}

// SetPeerPosition3D updates peer's authoritative 3D world position used for ChannelProximity3D culling.
func (s *Server) SetPeerPosition3D(peer netplay.PeerID, pos sound.Vec3) {
	if s == nil || peer == 0 {
		return
	}
	p := s.ensurePeer(peer)
	p.pos3D = pos
	p.hasPos3D = true
}

// SetPeerProximityRadius sets a per-peer proximity culling radius override (<= 0 falls back
// to Server's default ProximityRadius).
func (s *Server) SetPeerProximityRadius(peer netplay.PeerID, radius float32) {
	if s == nil || peer == 0 {
		return
	}
	if radius != radius || radius < 0 || math.IsInf(float64(radius), 0) {
		radius = 0
	}
	s.ensurePeer(peer).proximityRadius = radius
}

// SetServerMuted enforces or clears an authoritative server-side mute on peer. While muted,
// all outgoing voice packets from peer are dropped by the relay.
func (s *Server) SetServerMuted(peer netplay.PeerID, muted bool) {
	if s == nil || peer == 0 {
		return
	}
	s.ensurePeer(peer).muted = muted
}

// IsServerMuted reports whether peer is currently server-muted.
func (s *Server) IsServerMuted(peer netplay.PeerID) bool {
	if s == nil {
		return false
	}
	if p := s.peers[peer]; p != nil {
		return p.muted
	}
	return false
}

// SetServerDeafened enforces or clears an authoritative server-side deafen on peer. While
// deafened, the relay stops forwarding incoming voice packets to peer.
func (s *Server) SetServerDeafened(peer netplay.PeerID, deafened bool) {
	if s == nil || peer == 0 {
		return
	}
	s.ensurePeer(peer).deafened = deafened
}

// IsServerDeafened reports whether peer is currently server-deafened.
func (s *Server) IsServerDeafened(peer netplay.PeerID) bool {
	if s == nil {
		return false
	}
	if p := s.peers[peer]; p != nil {
		return p.deafened
	}
	return false
}

// SetChannelBanned bans or unbans peer from transmitting or receiving on ch.
func (s *Server) SetChannelBanned(peer netplay.PeerID, ch ChannelKind, banned bool) {
	if s == nil || peer == 0 || !ch.Valid() {
		return
	}
	p := s.ensurePeer(peer)
	bit := uint8(1) << uint8(ch)
	if banned {
		p.bannedMask |= bit
	} else {
		p.bannedMask &^= bit
	}
}

// IsChannelBanned reports whether peer is banned from ch.
func (s *Server) IsChannelBanned(peer netplay.PeerID, ch ChannelKind) bool {
	if s == nil || !ch.Valid() {
		return false
	}
	if p := s.peers[peer]; p != nil {
		return p.bannedMask&(uint8(1)<<uint8(ch)) != 0
	}
	return false
}

// Stats returns a snapshot of s's packet processing and culling counters.
func (s *Server) Stats() ServerStats {
	if s == nil {
		return ServerStats{}
	}
	return s.stats
}

// Poll drains all waiting voice packets from the transport, enforces mute/ban/channel/proximity
// rules, and relays permitted packets to eligible recipients on netplay.ChannelUnreliable.
// It returns the number of incoming packets processed.
func (s *Server) Poll() int {
	if s == nil || s.tx == nil {
		return 0
	}
	processed := 0
	for {
		raw, ok := s.tx.Recv()
		if !ok {
			break
		}
		processed++
		s.handlePacket(raw)
	}
	return processed
}

func (s *Server) handlePacket(raw netplay.Packet) {
	s.stats.Received++
	if raw.From == 0 || len(raw.Payload) > s.maxPacketBytes {
		s.stats.DroppedMalformed++
		return
	}
	pkt, err := DecodePacket(raw.Payload)
	if err != nil {
		s.stats.DroppedMalformed++
		return
	}

	sender := s.ensurePeer(raw.From)
	if sender.muted {
		s.stats.DroppedMuted++
		return
	}

	ch := pkt.Channel
	if sender.channelSet && ch != sender.channel {
		s.stats.DroppedChannel++
		return
	}
	chBit := uint8(1) << uint8(ch)
	if sender.bannedMask&chBit != 0 {
		s.stats.DroppedBanned++
		return
	}

	// Enforce authoritative speaker ID and group membership.
	pkt.Speaker = raw.From
	switch ch {
	case ChannelTeam:
		if sender.teamID == 0 {
			s.stats.DroppedChannel++
			return
		}
		pkt.GroupID = sender.teamID
	case ChannelParty:
		if sender.partyID == 0 {
			s.stats.DroppedChannel++
			return
		}
		pkt.GroupID = sender.partyID
	default:
		pkt.GroupID = 0
	}

	// Ensure every currently connected peer on the transport has a state entry.
	for _, id := range s.tx.Peers() {
		if id != 0 {
			s.ensurePeer(id)
		}
	}

	radius := sender.proximityRadius
	if radius <= 0 {
		radius = s.proximityRadius
	}
	if radius > 0 {
		if ch == ChannelProximity2D && !sender.hasPos2D {
			s.stats.CulledProximity++
			return
		}
		if ch == ChannelProximity3D && !sender.hasPos3D {
			s.stats.CulledProximity++
			return
		}
	}
	radiusSq := float64(radius) * float64(radius)

	s.targets = s.targets[:0]
	for _, dst := range s.peerList {
		if dst.id == sender.id {
			continue
		}
		if dst.deafened {
			s.stats.CulledDeafened++
			continue
		}
		if dst.bannedMask&chBit != 0 {
			s.stats.CulledChannel++
			continue
		}
		if dst.channelSet && dst.channel != ch {
			s.stats.CulledChannel++
			continue
		}

		switch ch {
		case ChannelTeam:
			if dst.teamID == 0 || dst.teamID != sender.teamID {
				s.stats.CulledChannel++
				continue
			}
		case ChannelParty:
			if dst.partyID == 0 || dst.partyID != sender.partyID {
				s.stats.CulledChannel++
				continue
			}
		case ChannelProximity2D:
			if radius > 0 {
				if !dst.hasPos2D {
					s.stats.CulledProximity++
					continue
				}
				dx := float64(dst.pos2D.X) - float64(sender.pos2D.X)
				dy := float64(dst.pos2D.Y) - float64(sender.pos2D.Y)
				if math.IsNaN(dx) || math.IsNaN(dy) || dx*dx+dy*dy > radiusSq {
					s.stats.CulledProximity++
					continue
				}
			}
		case ChannelProximity3D:
			if radius > 0 {
				if !dst.hasPos3D {
					s.stats.CulledProximity++
					continue
				}
				dx := float64(dst.pos3D.X) - float64(sender.pos3D.X)
				dy := float64(dst.pos3D.Y) - float64(sender.pos3D.Y)
				dz := float64(dst.pos3D.Z) - float64(sender.pos3D.Z)
				if math.IsNaN(dx) || math.IsNaN(dy) || math.IsNaN(dz) || dx*dx+dy*dy+dz*dz > radiusSq {
					s.stats.CulledProximity++
					continue
				}
			}
		}

		s.targets = append(s.targets, dst.id)
	}

	if len(s.targets) == 0 {
		return
	}

	need := PacketHeaderSize + len(pkt.Payload)
	if len(s.wireBuf) < need {
		s.wireBuf = make([]byte, need)
	}
	n, err := EncodePacket(s.wireBuf, pkt)
	if err != nil {
		s.stats.DroppedMalformed++
		return
	}
	_, _ = netplay.SendMany(s.tx, s.targets, netplay.ChannelUnreliable, s.wireBuf[:n])
	s.stats.Relayed += uint64(len(s.targets))
}
