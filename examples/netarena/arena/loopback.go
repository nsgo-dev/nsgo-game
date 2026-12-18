package arena

import (
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// LoopbackServerTransport adapts a netplay.LoopbackHub endpoint into a gameserver.Transport
// so gameserver.Host can run identically over deterministic in-memory loopback, WebSocket, or UDP.
type LoopbackServerTransport struct {
	hub      *netplay.LoopbackHub
	server   *netplay.LoopbackTransport
	mu       sync.Mutex
	events   []netplay.PeerEvent
	kicked   map[netplay.PeerID]string
	clients  map[netplay.PeerID]*netplay.LoopbackTransport
	nextPeer netplay.PeerID
}

// NewLoopbackServerTransport creates a hub and server transport ready for gameserver.Host.
// The server itself holds PeerID 1; clients added via Dial receive IDs starting at 2.
func NewLoopbackServerTransport(cfg netplay.LoopbackConfig) *LoopbackServerTransport {
	hub := netplay.NewLoopbackHub(cfg)
	srv := hub.AddPeer(1)
	return &LoopbackServerTransport{
		hub:      hub,
		server:   srv,
		kicked:   make(map[netplay.PeerID]string),
		clients:  make(map[netplay.PeerID]*netplay.LoopbackTransport),
		nextPeer: 2,
	}
}

// Hub returns the underlying LoopbackHub (for advancing virtual latency in tests).
func (l *LoopbackServerTransport) Hub() *netplay.LoopbackHub {
	return l.hub
}

// Dial adds a new loopback client peer to the hub and queues a PeerJoined event for Host.
func (l *LoopbackServerTransport) Dial() *netplay.LoopbackTransport {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := l.nextPeer
	l.nextPeer++
	tr := l.hub.AddPeer(id)
	l.clients[id] = tr
	l.events = append(l.events, netplay.PeerEvent{Kind: netplay.PeerJoined, Peer: id})
	return tr
}

// Disconnect removes a client peer from the hub and queues a PeerLeft event for Host.
func (l *LoopbackServerTransport) Disconnect(peer netplay.PeerID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.clients[peer]; !ok {
		return
	}
	delete(l.clients, peer)
	l.hub.RemovePeer(peer)
	l.events = append(l.events, netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: peer})
}

// KickReason reports whether peer was kicked by Host and the reason string.
func (l *LoopbackServerTransport) KickReason(peer netplay.PeerID) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.kicked[peer]
	return r, ok
}

// Send implements netplay.Transport.
func (l *LoopbackServerTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	return l.server.Send(to, ch, payload)
}

// Recv implements netplay.Transport.
func (l *LoopbackServerTransport) Recv() (netplay.Packet, bool) {
	return l.server.Recv()
}

// LocalID implements netplay.Transport.
func (l *LoopbackServerTransport) LocalID() netplay.PeerID {
	return l.server.LocalID()
}

// Peers implements netplay.Transport.
func (l *LoopbackServerTransport) Peers() []netplay.PeerID {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]netplay.PeerID, 0, len(l.clients))
	for id := range l.clients {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// Close implements netplay.Transport.
func (l *LoopbackServerTransport) Close() error {
	return l.server.Close()
}

// NextEvent implements gameserver.Transport.
func (l *LoopbackServerTransport) NextEvent() (netplay.PeerEvent, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) == 0 {
		return netplay.PeerEvent{}, false
	}
	ev := l.events[0]
	l.events = l.events[1:]
	return ev, true
}

// Kick implements gameserver.Transport.
func (l *LoopbackServerTransport) Kick(peer netplay.PeerID, reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kicked[peer] = reason
	if _, ok := l.clients[peer]; !ok {
		return netplay.ErrUnknownPeer
	}
	delete(l.clients, peer)
	l.hub.RemovePeer(peer)
	l.events = append(l.events, netplay.PeerEvent{Kind: netplay.PeerLeft, Peer: peer, Reason: reason})
	return nil
}

var _ gameserver.Transport = (*LoopbackServerTransport)(nil)
