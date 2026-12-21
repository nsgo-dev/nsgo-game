package netplay

import (
	"errors"
	"net/netip"
	"slices"
	"sync"
)

const (
	reasonHostLeft = "host left"
	// ReasonHostMigrating is the kick reason sent to remote peers when a ListenHost closes via CloseWithReason(ReasonHostMigrating) during a graceful host handover.
	ReasonHostMigrating = "host migrating"
)

// localPeerReserver is implemented by server transports backed by sessionTable
// so ListenHost can claim a PeerID that remote handshakes will never reuse.
type localPeerReserver interface {
	reserveLocalPeer() PeerID
}

// peerKicker is implemented by server transports that can disconnect a peer
// with a reason (UDPServer, WebSocketServer).
type peerKicker interface {
	Kick(peer PeerID, reason string) error
}

// ListenHost wraps a server Transport so the hosting player participates in the
// session in-process alongside remote clients without opening a local socket.
//
// Server returns a Transport whose Peers include both the local player and
// every remote client connected to the wrapped server; pass it to
// NewServerWorld, NewRouter, NewLockstepSession, or NewRollbackSession. Local
// returns the matching client-side Transport for the hosting player; pass it to
// NewClientWorld or NewRouter using ServerID().
//
// Closing the host, its Server transport, or its Local transport ends the match
// cleanly: the local peer emits PeerLeft on Server().NextEvent, connected
// remote clients are disconnected with the reason "host left" when the wrapped
// server supports Kick, and the wrapped server is closed.
type ListenHost struct {
	srv      Transport
	serverID PeerID
	localID  PeerID

	serverView *ListenServerTransport
	localView  *ListenLocalTransport

	mu           sync.Mutex
	closed       bool
	localOpen    bool
	localState   ConnState
	localErr     error
	chCfg        ChannelConfig
	srvInbox     packetQueue
	localInbox   packetQueue
	srvEvents    fifo[PeerEvent]
	srvSeq       map[Channel]uint32
	localSeq     map[Channel]uint32
	preferRemote bool
}

// NewListenHost wraps server with an in-process local player peer.
//
// The local player receives a unique PeerID that does not collide with the
// server's LocalID or with remote peers admitted by UDPServer, WebSocketServer,
// or WebTransportServer. Server().NextEvent immediately queues a PeerJoined
// event for the local player.
//
// Passing a nil server returns a closed ListenHost whose sends return ErrClosed.
func NewListenHost(server Transport) *ListenHost {
	return NewListenHostWithLocalID(server, 0)
}

// NewListenHostWithLocalID wraps server with an in-process local player peer
// using localID (or allocating a fresh PeerID when localID is 0).
//
// Passing localID == server.LocalID() is supported for peer-to-peer and relay
// transports where the hosting player's gameplay PeerID matches its relay or
// transport PeerID across host migrations.
func NewListenHostWithLocalID(server Transport, localID PeerID) *ListenHost {
	h := &ListenHost{
		srv:      server,
		srvSeq:   make(map[Channel]uint32),
		localSeq: make(map[Channel]uint32),
	}
	h.serverView = &ListenServerTransport{host: h}
	h.localView = &ListenLocalTransport{host: h}

	if server == nil {
		h.closed = true
		h.localState = ConnClosed
		return h
	}

	h.serverID = server.LocalID()
	if localID != 0 {
		h.localID = localID
	} else {
		h.localID = allocateLocalPeerID(server, h.serverID)
	}
	h.chCfg = readServerChannelConfig(server)
	h.localOpen = true
	h.localState = ConnOpen
	h.srvEvents.push(PeerEvent{Kind: PeerJoined, Peer: h.localID})
	return h
}

func allocateLocalPeerID(srv Transport, serverID PeerID) PeerID {
	if r, ok := srv.(localPeerReserver); ok {
		return r.reserveLocalPeer()
	}
	used := make(map[PeerID]bool)
	used[0] = true
	used[serverID] = true
	for _, p := range srv.Peers() {
		used[p] = true
	}
	candidate := serverID + 1
	for used[candidate] {
		candidate++
	}
	return candidate
}

func readServerChannelConfig(srv Transport) ChannelConfig {
	switch s := srv.(type) {
	case *LoopbackTransport:
		if s.hub != nil {
			return s.hub.Config().Channels
		}
		return ChannelConfig{}
	case interface{ ChannelConfig() ChannelConfig }:
		return s.ChannelConfig()
	case interface{ channelConfig() ChannelConfig }:
		return s.channelConfig()
	default:
		return ChannelConfig{}
	}
}

func (h *ListenHost) channels() ChannelConfig {
	h.mu.Lock()
	srv := h.srv
	cfg := h.chCfg
	h.mu.Unlock()
	if srv != nil {
		switch s := srv.(type) {
		case *LoopbackTransport:
			if s.hub != nil {
				return s.hub.Config().Channels
			}
		case interface{ ChannelConfig() ChannelConfig }:
			return s.ChannelConfig()
		case interface{ channelConfig() ChannelConfig }:
			return s.channelConfig()
		}
	}
	return cfg
}

// Server returns the server-side Transport whose Peers and Recv merge the local
// player with every remote client connected to the wrapped server.
func (h *ListenHost) Server() *ListenServerTransport {
	return h.serverView
}

// Local returns the client-side Transport for the hosting player.
func (h *ListenHost) Local() *ListenLocalTransport {
	return h.localView
}

// LocalID returns the PeerID assigned to the hosting player's in-process peer.
func (h *ListenHost) LocalID() PeerID {
	return h.localID
}

// ServerID returns the wrapped server's PeerID.
func (h *ListenHost) ServerID() PeerID {
	return h.serverID
}

// Close ends the listen host cleanly. It is safe to call more than once and
// from any goroutine. Connected remote clients are kicked with "host left"
// before the wrapped server closes so they observe the match ending without
// waiting for an idle timeout.
func (h *ListenHost) Close() error {
	return h.CloseWithReason(reasonHostLeft)
}

// CloseWithReason ends the listen host cleanly, kicking connected remote
// clients with reason (when non-empty and supported by the wrapped server)
// before closing the wrapped server. Use ReasonHostMigrating when closing after
// flushing a graceful host handover.
func (h *ListenHost) CloseWithReason(reason string) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	if h.localOpen {
		h.localOpen = false
		h.srvEvents.push(PeerEvent{Kind: PeerLeft, Peer: h.localID})
	}
	h.localState = ConnClosed
	srv := h.srv
	h.mu.Unlock()

	if srv == nil {
		return nil
	}
	if reason != "" {
		if kicker, ok := srv.(peerKicker); ok {
			for _, peer := range srv.Peers() {
				_ = kicker.Kick(peer, reason)
			}
		}
	}
	return srv.Close()
}

// Detach closes the in-process ListenHost wrapper without kicking remote peers
// or closing the wrapped server transport, returning the underlying Transport.
// Returns nil when the ListenHost was already closed or detached.
// Use Detach when transferring host authority to another peer while remaining
// in the session as a regular client over the same transport (for example on a
// RelayTransport or Router SubTransport).
func (h *ListenHost) Detach() Transport {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	if h.localOpen {
		h.localOpen = false
		h.srvEvents.push(PeerEvent{Kind: PeerLeft, Peer: h.localID})
	}
	h.localState = ConnClosed
	srv := h.srv
	h.srv = nil
	h.mu.Unlock()
	return srv
}

// ListenServerTransport is the server-side Transport view of a ListenHost. It
// implements Transport, Multicaster, PeerEvents, InboxReporter, and AddrReporter.
type ListenServerTransport struct {
	host *ListenHost
}

var _ AddrReporter = (*ListenServerTransport)(nil)

// LocalID returns the server's PeerID.
func (s *ListenServerTransport) LocalID() PeerID {
	return s.host.serverID
}

// Peers returns the sorted list of connected peers, including the local player
// while open and every connected remote client on the wrapped server.
func (s *ListenServerTransport) Peers() []PeerID {
	h := s.host
	h.mu.Lock()
	closed := h.closed
	localOpen := h.localOpen
	localID := h.localID
	srv := h.srv
	h.mu.Unlock()
	if closed || srv == nil {
		return nil
	}
	remote := srv.Peers()
	if !localOpen {
		return remote
	}
	out := make([]PeerID, 0, len(remote)+1)
	hasLocal := false
	for _, p := range remote {
		if p == localID {
			hasLocal = true
		}
		out = append(out, p)
	}
	if !hasLocal {
		out = append(out, localID)
	}
	slices.Sort(out)
	return out
}

// Send delivers payload to the local player in-process when to matches LocalID,
// to a remote peer via the wrapped server, or to both when to is PeerBroadcast.
func (s *ListenServerTransport) Send(to PeerID, ch Channel, payload []byte) error {
	h := s.host
	h.mu.Lock()
	if h.closed || h.srv == nil {
		h.mu.Unlock()
		return ErrClosed
	}
	localID := h.localID
	srv := h.srv
	h.mu.Unlock()

	if !h.channels().allowsChannel(ch) {
		return ErrInvalidPacket
	}

	if to == localID {
		return h.deliverToLocal(ch, payload)
	}
	if to == PeerBroadcast {
		remoteErr := srv.Send(PeerBroadcast, ch, payload)
		if errors.Is(remoteErr, ErrClosed) ||
			errors.Is(remoteErr, ErrPayloadTooLarge) ||
			errors.Is(remoteErr, ErrInvalidPacket) ||
			errors.Is(remoteErr, ErrUnsupportedChannel) {
			return remoteErr
		}
		localErr := h.deliverToLocal(ch, payload)
		if localErr != nil && !errors.Is(localErr, ErrUnknownPeer) {
			if remoteErr == nil {
				return localErr
			}
		}
		return remoteErr
	}
	return srv.Send(to, ch, payload)
}

func (h *ListenHost) deliverToLocal(ch Channel, payload []byte) error {
	cp := make([]byte, len(payload))
	copy(cp, payload)

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	if !h.localOpen {
		return ErrUnknownPeer
	}
	h.srvSeq[ch]++
	pkt := Packet{
		From:    h.serverID,
		Channel: ch,
		Payload: cp,
		Seq:     h.srvSeq[ch],
	}
	h.localInbox.push(pkt)
	return nil
}

// SendMany delivers one payload to each peer in peers in order, routing the
// local peer in-process and batching remote peers through the wrapped server.
func (s *ListenServerTransport) SendMany(peers []PeerID, ch Channel, payload []byte) (failed []PeerID, err error) {
	h := s.host
	h.mu.Lock()
	closed := h.closed
	localID := h.localID
	srv := h.srv
	h.mu.Unlock()

	if closed || srv == nil {
		return append([]PeerID(nil), peers...), ErrClosed
	}
	if !h.channels().allowsChannel(ch) {
		return append([]PeerID(nil), peers...), ErrInvalidPacket
	}

	remotePeers := make([]PeerID, 0, len(peers))
	for _, p := range peers {
		if p != localID && p != PeerBroadcast {
			remotePeers = append(remotePeers, p)
		}
	}

	var rf []PeerID
	var remoteErr error
	if len(remotePeers) > 0 {
		rf, remoteErr = SendMany(srv, remotePeers, ch, payload)
	}

	rfIdx := 0
	for _, p := range peers {
		switch p {
		case localID:
			if e := h.deliverToLocal(ch, payload); e != nil {
				failed = append(failed, p)
				if err == nil {
					err = e
				}
			}
		case PeerBroadcast:
			if e := s.Send(PeerBroadcast, ch, payload); e != nil {
				failed = append(failed, p)
				if err == nil {
					err = e
				}
			}
		default:
			if rfIdx < len(rf) && rf[rfIdx] == p {
				rfIdx++
				failed = append(failed, p)
				if err == nil {
					err = remoteErr
				}
			}
		}
	}
	return failed, err
}

// Recv pops the next packet from either the local player or a remote client
// without blocking, alternating priority so neither side can starve the other.
func (s *ListenServerTransport) Recv() (Packet, bool) {
	h := s.host
	h.mu.Lock()
	preferRemote := h.preferRemote
	srv := h.srv
	h.mu.Unlock()

	if preferRemote {
		if srv != nil {
			if pkt, ok := srv.Recv(); ok {
				h.mu.Lock()
				h.preferRemote = false
				h.mu.Unlock()
				return pkt, true
			}
		}
		h.mu.Lock()
		pkt, ok := h.srvInbox.pop()
		if ok {
			h.preferRemote = true
		}
		h.mu.Unlock()
		return pkt, ok
	}

	h.mu.Lock()
	if pkt, ok := h.srvInbox.pop(); ok {
		h.preferRemote = true
		h.mu.Unlock()
		return pkt, true
	}
	h.mu.Unlock()

	if srv != nil {
		if pkt, ok := srv.Recv(); ok {
			h.mu.Lock()
			h.preferRemote = false
			h.mu.Unlock()
			return pkt, true
		}
	}
	return Packet{}, false
}

// NextEvent pops the next PeerEvent from the local player or the wrapped server
// without blocking.
func (s *ListenServerTransport) NextEvent() (PeerEvent, bool) {
	h := s.host
	h.mu.Lock()
	if ev, ok := h.srvEvents.pop(); ok {
		h.mu.Unlock()
		return ev, true
	}
	srv := h.srv
	h.mu.Unlock()

	if pe, ok := srv.(PeerEvents); ok {
		return pe.NextEvent()
	}
	return PeerEvent{}, false
}

// Kick disconnects peer with reason. Kicking the local player marks Local()
// disconnected with a KickError and emits PeerLeft on NextEvent; kicking a
// remote peer delegates to the wrapped server when it supports Kick.
func (s *ListenServerTransport) Kick(peer PeerID, reason string) error {
	h := s.host
	h.mu.Lock()
	if h.closed || h.srv == nil {
		h.mu.Unlock()
		return ErrClosed
	}
	if peer == h.localID {
		if !h.localOpen {
			h.mu.Unlock()
			return ErrUnknownPeer
		}
		reason = truncateReason(reason, hsMaxReason)
		h.localOpen = false
		h.localState = ConnDisconnected
		h.localErr = &KickError{Reason: reason}
		h.srvEvents.push(PeerEvent{Kind: PeerLeft, Peer: h.localID, Reason: reason})
		h.mu.Unlock()
		return nil
	}
	srv := h.srv
	h.mu.Unlock()

	if kicker, ok := srv.(peerKicker); ok {
		return kicker.Kick(peer, reason)
	}
	return ErrUnknownPeer
}

// SetInboxLimits applies inbox limits to both the local player's server-side
// queue and the wrapped server when it implements InboxReporter.
func (s *ListenServerTransport) SetInboxLimits(l InboxLimits) {
	h := s.host
	h.mu.Lock()
	h.srvInbox.setLimits(l)
	srv := h.srv
	h.mu.Unlock()

	if ir, ok := srv.(InboxReporter); ok {
		ir.SetInboxLimits(l)
	}
}

// InboxStats returns the combined server inbox statistics across the local
// player's queue and the wrapped server's inbox.
func (s *ListenServerTransport) InboxStats() InboxStats {
	h := s.host
	h.mu.Lock()
	st := h.srvInbox.stats()
	srv := h.srv
	h.mu.Unlock()

	if ir, ok := srv.(InboxReporter); ok {
		rst := ir.InboxStats()
		st.Unreliable += rst.Unreliable
		st.Reliable += rst.Reliable
		st.UnreliableDropped += rst.UnreliableDropped
		st.ReliableRefused += rst.ReliableRefused
		st.ReliableWarnings += rst.ReliableWarnings
		st.ReliableBacklog = st.ReliableBacklog || rst.ReliableBacklog
	}
	return st
}

// SetChannelConfig updates the accepted channel configuration on the listen
// host and on the wrapped server when it supports SetChannelConfig.
func (s *ListenServerTransport) SetChannelConfig(cfg ChannelConfig) {
	h := s.host
	h.mu.Lock()
	h.chCfg = cfg
	srv := h.srv
	h.mu.Unlock()

	switch st := srv.(type) {
	case *LoopbackTransport:
		if st.hub != nil {
			st.hub.SetChannelConfig(cfg)
		}
	case interface{ SetChannelConfig(ChannelConfig) }:
		st.SetChannelConfig(cfg)
	}
}

// Err returns the wrapped server's fatal receive error, if it reports one.
func (s *ListenServerTransport) Err() error {
	h := s.host
	h.mu.Lock()
	srv := h.srv
	h.mu.Unlock()
	if er, ok := srv.(interface{ Err() error }); ok {
		return er.Err()
	}
	return nil
}

// RemoteAddr forwards peer's remote address from the wrapped server when it implements AddrReporter.
// The local in-process hosting peer has no network address and returns (netip.AddrPort{}, false).
func (s *ListenServerTransport) RemoteAddr(peer PeerID) (netip.AddrPort, bool) {
	h := s.host
	h.mu.Lock()
	closed := h.closed
	localID := h.localID
	srv := h.srv
	h.mu.Unlock()
	if closed || srv == nil || peer == localID {
		return netip.AddrPort{}, false
	}
	if ar, ok := srv.(AddrReporter); ok {
		return ar.RemoteAddr(peer)
	}
	return netip.AddrPort{}, false
}

// Close ends the listen host, kicking connected remote peers and closing the
// wrapped server.
func (s *ListenServerTransport) Close() error {
	return s.host.Close()
}

// ListenLocalTransport is the client-side Transport view for the hosting player
// of a ListenHost. It implements Transport and InboxReporter without opening a
// network socket.
type ListenLocalTransport struct {
	host *ListenHost
}

// LocalID returns the local player's PeerID.
func (l *ListenLocalTransport) LocalID() PeerID {
	return l.host.localID
}

// Peers returns a slice containing the server's PeerID while connected, or nil
// once closed or disconnected.
func (l *ListenLocalTransport) Peers() []PeerID {
	h := l.host
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !h.localOpen {
		return nil
	}
	return []PeerID{h.serverID}
}

// Send delivers payload in-process to the server on ch. Only ServerID() and
// PeerBroadcast are valid targets; any other target returns ErrUnknownPeer.
func (l *ListenLocalTransport) Send(to PeerID, ch Channel, payload []byte) error {
	h := l.host
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ErrClosed
	}
	if !h.localOpen {
		h.mu.Unlock()
		return ErrDisconnected
	}
	serverID := h.serverID
	h.mu.Unlock()

	if to != PeerBroadcast && to != serverID {
		return ErrUnknownPeer
	}
	if !h.channels().allowsChannel(ch) {
		return ErrInvalidPacket
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ErrClosed
	}
	if !h.localOpen {
		return ErrDisconnected
	}
	h.localSeq[ch]++
	pkt := Packet{
		From:    h.localID,
		Channel: ch,
		Payload: cp,
		Seq:     h.localSeq[ch],
	}
	h.srvInbox.push(pkt)
	return nil
}

// Recv pops the next packet sent by the server to the local player without
// blocking.
func (l *ListenLocalTransport) Recv() (Packet, bool) {
	h := l.host
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.localInbox.pop()
}

// SetInboxLimits bounds the packets queued for the local player until Recv
// takes them.
func (l *ListenLocalTransport) SetInboxLimits(lim InboxLimits) {
	h := l.host
	h.mu.Lock()
	defer h.mu.Unlock()
	h.localInbox.setLimits(lim)
}

// InboxStats reports what the local player's inbox holds and what its limits
// dropped or warned about.
func (l *ListenLocalTransport) InboxStats() InboxStats {
	h := l.host
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.localInbox.stats()
}

// State returns the local player's connection state (ConnOpen while active,
// ConnDisconnected if kicked, or ConnClosed after Close).
func (l *ListenLocalTransport) State() ConnState {
	h := l.host
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.localState
}

// Err returns why the local peer was disconnected (for example a *KickError
// after Kick), or nil while open or after a clean Close.
func (l *ListenLocalTransport) Err() error {
	h := l.host
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.localErr
}

// Close closes the local player and ends the listen host cleanly so remote
// clients see the match end immediately.
func (l *ListenLocalTransport) Close() error {
	return l.host.Close()
}
