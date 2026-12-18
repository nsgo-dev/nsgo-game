package arena

import (
	"errors"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// Client drives one player's session over any netplay.Transport (WebSocket, UDP, or loopback).
type Client struct {
	transport  netplay.Transport
	serverPeer netplay.PeerID
	roomTag    string

	mu             sync.Mutex
	joinSent       bool
	unreliableJoin bool
	joinRetryTicks int
	roomID         uint64
	peerID         netplay.PeerID
	inputSeq       uint32
	hasSnapshot    bool
	snapshot       Snapshot
}

// NewClient wraps transport to join roomTag (empty for quick join) on serverPeer.
// For *netplay.WebSocketTransport and *netplay.UDPClient pass serverPeer = 0; for loopback pass the server's PeerID (1).
func NewClient(transport netplay.Transport, serverPeer netplay.PeerID, roomTag string) *Client {
	return &Client{
		transport:  transport,
		serverPeer: serverPeer,
		roomTag:    roomTag,
	}
}

// Step sends the initial MsgJoin once the transport has a LocalID, drains incoming packets,
// and transmits the player's current movement input once seated in a room.
func (c *Client) Step(moveX, moveY int8) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.roomID == 0 && c.transport.LocalID() != 0 {
		shouldSend := !c.joinSent
		if c.unreliableJoin {
			c.joinRetryTicks++
			if c.joinRetryTicks >= 5 {
				c.joinRetryTicks = 0
				shouldSend = true
			}
		}
		if shouldSend {
			payload := EncodeJoin(JoinRequest{Room: c.roomTag})
			err := c.transport.Send(c.serverPeer, netplay.ChannelReliableOrdered, payload)
			if errors.Is(err, netplay.ErrUnsupportedChannel) {
				c.unreliableJoin = true
				err = c.transport.Send(c.serverPeer, netplay.ChannelUnreliable, payload)
			}
			if err != nil {
				return err
			}
			c.joinSent = true
		}
	}

	for pkt, ok := c.transport.Recv(); ok; pkt, ok = c.transport.Recv() {
		if len(pkt.Payload) == 0 {
			continue
		}
		switch pkt.Payload[0] {
		case MsgWelcome:
			if w, err := DecodeWelcome(pkt.Payload); err == nil {
				c.roomID = w.RoomID
				c.peerID = w.PeerID
			}
		case MsgSnapshot:
			if snap, err := DecodeSnapshot(pkt.Payload); err == nil {
				if !c.hasSnapshot || snap.Tick >= c.snapshot.Tick || snap.RoomID != c.snapshot.RoomID {
					c.snapshot = snap
					c.hasSnapshot = true
				}
			}
		}
	}

	if c.roomID != 0 {
		c.inputSeq++
		in := Input{Seq: c.inputSeq, MoveX: clampAxis(moveX), MoveY: clampAxis(moveY)}
		return c.transport.Send(c.serverPeer, netplay.ChannelUnreliable, EncodeInput(in))
	}
	return nil
}

// SendRaw transmits an arbitrary payload directly to the server peer (useful for guard tests).
func (c *Client) SendRaw(ch netplay.Channel, payload []byte) error {
	return c.transport.Send(c.serverPeer, ch, payload)
}

// RoomID returns the room assigned by the server, or 0 before MsgWelcome arrives.
func (c *Client) RoomID() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.roomID
}

// PeerID returns this client's assigned PeerID from MsgWelcome (or transport.LocalID() if not yet welcomed).
func (c *Client) PeerID() netplay.PeerID {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.peerID != 0 {
		return c.peerID
	}
	return c.transport.LocalID()
}

// Snapshot returns the latest authoritative room snapshot received from the server.
func (c *Client) Snapshot() (Snapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasSnapshot {
		return Snapshot{}, false
	}
	cp := c.snapshot
	cp.Players = append([]PlayerState(nil), c.snapshot.Players...)
	return cp, true
}

// Close shuts down the underlying transport.
func (c *Client) Close() error {
	return c.transport.Close()
}
