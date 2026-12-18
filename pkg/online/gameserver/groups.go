package gameserver

import (
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// Group is an ordered set of peers for a room, team or spectator list.
type Group struct {
	mu      sync.Mutex
	members map[netplay.PeerID]struct{}
	order   []netplay.PeerID
}

// Add inserts p once and reports whether the group changed.
func (g *Group) Add(p netplay.PeerID) bool {
	if g == nil || p == netplay.PeerBroadcast {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.members == nil {
		g.members = make(map[netplay.PeerID]struct{})
	}
	if _, ok := g.members[p]; ok {
		return false
	}
	g.members[p] = struct{}{}
	g.order = append(g.order, p)
	return true
}

// Remove deletes p and reports whether the group changed.
func (g *Group) Remove(p netplay.PeerID) bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.members[p]; !ok {
		return false
	}
	delete(g.members, p)
	for i, peer := range g.order {
		if peer == p {
			copy(g.order[i:], g.order[i+1:])
			g.order = g.order[:len(g.order)-1]
			break
		}
	}
	return true
}

// Members returns peers in join order.
func (g *Group) Members() []netplay.PeerID {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]netplay.PeerID(nil), g.order...)
}

// Broadcast sends payload to every member except the peers in except and returns the members whose send failed, in join order.
func (g *Group) Broadcast(tx netplay.Transport, ch netplay.Channel, payload []byte, except ...netplay.PeerID) []netplay.PeerID {
	return broadcastExcept(tx, g.Members(), ch, payload, except)
}

// broadcastExcept filters except out of peers in place, keeping their order, and sends payload to the rest through netplay.SendMany. peers must be a copy the caller owns.
func broadcastExcept(tx netplay.Transport, peers []netplay.PeerID, ch netplay.Channel, payload []byte, except []netplay.PeerID) []netplay.PeerID {
	if len(except) > 0 {
		out := peers[:0]
		for _, p := range peers {
			if !slices.Contains(except, p) {
				out = append(out, p)
			}
		}
		peers = out
	}
	if len(peers) == 0 {
		return nil
	}
	failed, _ := netplay.SendMany(tx, peers, ch, payload)
	return failed
}
