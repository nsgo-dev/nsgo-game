package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

// Message IDs on the router that shares the relay transport: msgControl carries the ready checks, and match n's rollback session runs on its own view, msgMatchBase+n, so a late packet of an earlier match never reaches a later one.
const (
	msgControl   netplay.MessageID = 16
	msgMatchBase netplay.MessageID = 64
)

// The control messages, each followed by a match number: controlReady says the sender is ready for that match, and controlForfeit that the sender won it by forfeit because the receiver's input stopped reaching it.
const (
	controlReady   byte = 1
	controlForfeit byte = 2
)

// OnlineState is where an online duel is.
type OnlineState int

const (
	// StateWaiting waits for an opponent to join the room.
	StateWaiting OnlineState = iota
	// StateLobby has both players in the room, before a match or between matches.
	StateLobby
	// StatePlaying runs a match.
	StatePlaying
	// StateResult shows how the last match ended, until a rematch starts.
	StateResult
)

// Online is one player's side of an online duel: the room's relay transport, the ready checks around each match and the rollback session that runs it. Its methods are called from one goroutine, the game loop's.
type Online struct {
	tx       netplay.Transport
	router   *netplay.Router
	r        *rules
	code     string
	opponent netplay.PeerID

	// ready is the match number the local player is ready for, and readyFrom each peer's, as their control messages said. Numbers count the matches against the current opponent, from 1.
	ready     int
	readyFrom map[netplay.PeerID]int
	match     int
	next      *netplay.SubTransport
	sub       *netplay.SubTransport
	// forfeitedMatch is the number of the match the opponent won by forfeit, as its control message said.
	forfeitedMatch int

	// Session runs the current match on Sim; both are nil before the first match.
	Session *netplay.RollbackSession
	Sim     *Match
	// stalled is how long the session has waited for the opponent's input.
	stalled time.Duration
	// Forfeit reports that the opponent stopped sending for longer than the disconnect timeout, so the local player won; the opponent hears of it, so both sides agree.
	Forfeit bool
	// Desync is the first checksum mismatch of the match, when one happened.
	Desync *netplay.DesyncEvent
	// opponentLeft reports that the opponent left the room after a match.
	opponentLeft bool
}

// NewOnline starts a duel in the room code over tx, a transport whose peers are the room's other members, such as a RelayTransport.
func NewOnline(tx netplay.Transport, r *rules, code string) *Online {
	o := &Online{tx: tx, r: r, code: code, readyFrom: map[netplay.PeerID]int{}}
	o.newRouter()
	return o
}

// newRouter starts a fresh router on the transport, for the first opponent and for each one after, so match numbers and their views start over with every opponent.
func (o *Online) newRouter() {
	if o.router != nil {
		_ = o.router.Close()
	}
	o.router = netplay.NewRouter(o.tx)
	o.router.HandleRaw(msgControl, func(_ netplay.MessageID, pkt netplay.Packet) error {
		if len(pkt.Payload) < 2 {
			return nil
		}
		n, k := binary.Uvarint(pkt.Payload[1:])
		if k <= 0 {
			return nil
		}
		switch pkt.Payload[0] {
		case controlReady:
			o.readyFrom[pkt.From] = max(o.readyFrom[pkt.From], int(n))
		case controlForfeit:
			o.forfeitedMatch = max(o.forfeitedMatch, int(n))
		}
		return nil
	})
}

// RelayConn is a room's relay transport together with the WebSocket under it, whose state tells this player's own lost connection apart from an opponent who went quiet.
type RelayConn struct {
	*netplay.RelayTransport
	ws *netplay.WebSocketTransport
}

// State is the state of the connection to the relay.
func (c *RelayConn) State() netplay.ConnState { return c.ws.State() }

// Err is why the connection to the relay dropped, or nil while it is open.
func (c *RelayConn) Err() error { return c.ws.Err() }

// connection is a transport that reports the state of its own connection, as RelayConn does.
type connection interface {
	State() netplay.ConnState
	Err() error
}

// DialRelay connects to the relay at server and joins the room code, which the relay creates when no one is in it. A full room refuses the connection.
func DialRelay(server, code string) (*RelayConn, error) {
	ws, err := netplay.DialWebSocket(server, []byte(code))
	if err != nil {
		return nil, err
	}
	return &RelayConn{RelayTransport: netplay.NewRelayTransport(ws, netplay.RelayTransportConfig{}), ws: ws}, nil
}

// Code is the room's code.
func (o *Online) Code() string { return o.code }

// LocalID is the ID the relay gave this player.
func (o *Online) LocalID() netplay.PeerID { return o.tx.LocalID() }

// Opponent is the other player's ID, or zero while the room waits for one.
func (o *Online) Opponent() netplay.PeerID { return o.opponent }

// Side is the local player's side of the match: 0 on the left for the lower ID, 1 on the right.
func (o *Online) Side() int {
	if o.opponent != 0 && o.opponent < o.tx.LocalID() {
		return 1
	}
	return 0
}

// State says where the duel is.
func (o *Online) State() OnlineState {
	switch {
	case o.Session != nil && !o.Finished():
		return StatePlaying
	case o.Session != nil && !o.opponentLeft:
		return StateResult
	case o.opponent == 0:
		return StateWaiting
	}
	return StateLobby
}

// Ready says the local player is ready for the next match, the first or a rematch. The match starts once the opponent is ready too.
func (o *Online) Ready() {
	n := o.match + 1
	if o.opponent == 0 || o.ready == n || o.State() == StatePlaying {
		return
	}
	// The match's view is registered before the opponent can hear that this player is ready, so none of the opponent's first inputs arrive before it.
	if o.next == nil {
		o.next = o.router.Sub(msgMatchBase + netplay.MessageID(n))
	}
	o.ready = n
	_ = o.router.SendRaw(o.opponent, netplay.ChannelReliableOrdered, msgControl, binary.AppendUvarint([]byte{controlReady}, uint64(n)))
}

// IsReady reports whether the local player and the opponent are ready for the next match.
func (o *Online) IsReady() (local, remote bool) {
	n := o.match + 1
	return o.ready >= n, o.opponent != 0 && o.readyFrom[o.opponent] >= n
}

// Finished reports whether the current match has ended: its last tick is confirmed by both players' inputs, a player forfeited, or a desync ended it.
func (o *Online) Finished() bool {
	if o.Session == nil {
		return false
	}
	return o.Forfeit || o.Forfeited() || o.Desync != nil && gamedebug.Enabled() || o.Sim.Over() && int64(o.Sim.OverTick) <= o.Session.ConfirmedTick()+1
}

// Forfeited reports that the opponent won the current match by forfeit, because the local player's input stopped reaching it for longer than the disconnect timeout. When Forfeit is set too, both timed out on each other and neither won.
func (o *Online) Forfeited() bool {
	return o.Session != nil && o.forfeitedMatch == o.match
}

// Waiting reports whether the match is held up waiting for the opponent's input.
func (o *Online) Waiting() bool {
	return o.State() == StatePlaying && o.stalled > 0
}

// SuggestedWait is how many ticks this player runs ahead of the opponent, which the game slows its loop for.
func (o *Online) SuggestedWait() int {
	if o.State() != StatePlaying {
		return 0
	}
	return o.Session.SuggestedWait()
}

// RTT is the round trip to the opponent through the relay, when the transport measures it.
func (o *Online) RTT() (time.Duration, bool) {
	lr, ok := o.tx.(interface {
		LinkStats(netplay.PeerID) (netplay.LinkStats, bool)
	})
	if !ok || o.opponent == 0 {
		return 0, false
	}
	s, ok := lr.LinkStats(o.opponent)
	return s.RTT, ok
}

// Stats is the current session's rollback statistics.
func (o *Online) Stats() netplay.RollbackStats {
	if o.Session == nil {
		return netplay.RollbackStats{}
	}
	return o.Session.Stats()
}

// Step runs one tick: it reads the network, follows the opponent joining and leaving, starts a match both players are ready for and steps it with the local input, counting dt toward a forfeit while the opponent's input stays missing. It fails once the local player's own connection to the relay is lost, which is never the opponent's forfeit.
func (o *Online) Step(bits uint64, dt time.Duration) error {
	if c, ok := o.tx.(connection); ok && c.State() != netplay.ConnOpen {
		err := c.Err()
		if err == nil {
			err = netplay.ErrDisconnected
		}
		return fmt.Errorf("versus: lost the relay: %w", err)
	}
	o.router.Poll()
	o.syncOpponent()
	if local, remote := o.IsReady(); local && remote && o.State() != StatePlaying {
		o.start()
	}
	if o.State() != StatePlaying {
		return nil
	}
	err := o.Session.Step(netplay.InputFrame{Bits: bits})
	switch {
	case errors.Is(err, netplay.ErrRollbackStalled):
		o.stalled += dt
		if o.stalled >= o.r.cfg.DisconnectTimeout {
			o.Forfeit = true
			_ = o.router.SendRaw(o.opponent, netplay.ChannelReliableOrdered, msgControl, binary.AppendUvarint([]byte{controlForfeit}, uint64(o.match)))
		}
		return nil
	case err != nil:
		return err
	}
	o.stalled = 0
	if o.Finished() && o.sub != nil {
		_ = o.sub.Close()
	}
	return nil
}

// syncOpponent takes the first other member of the room as the opponent, and forgets one who left between matches so another can join.
func (o *Online) syncOpponent() {
	peers := o.tx.Peers()
	if o.opponent != 0 && !slices.Contains(peers, o.opponent) && o.State() != StatePlaying {
		delete(o.readyFrom, o.opponent)
		o.opponent, o.opponentLeft = 0, o.Session != nil
	}
	if o.opponent != 0 {
		return
	}
	for _, p := range peers {
		if p != o.tx.LocalID() {
			o.opponent, o.opponentLeft = p, false
			if o.match > 0 || o.next != nil {
				// A new opponent counts matches from 1 again, on views of a new router, and starts in the lobby rather than on the last opponent's result.
				o.newRouter()
				o.match, o.ready, o.next, o.sub, o.forfeitedMatch = 0, 0, nil, nil, 0
				o.Session, o.Sim, o.Forfeit, o.Desync, o.stalled = nil, nil, false, nil, 0
			}
			return
		}
	}
}

// start begins match number match+1 on its own view of the router, with the lower ID as the session's host.
func (o *Online) start() {
	if o.sub != nil {
		_ = o.sub.Close()
	}
	o.match++
	o.sub, o.next = o.next, nil
	if o.sub == nil {
		o.sub = o.router.Sub(msgMatchBase + netplay.MessageID(o.match))
	}
	local := o.tx.LocalID()
	peers := []netplay.PeerID{local, o.opponent}
	slices.Sort(peers)
	o.Sim = NewMatch(o.r)
	o.stalled, o.Forfeit, o.Desync = 0, false, nil
	o.Session = netplay.NewRollbackSession(netplay.RollbackConfig{
		Transport:        o.sub,
		Sim:              o.Sim,
		Peers:            peers,
		MaxRollback:      o.r.cfg.MaxRollback,
		InputDelay:       o.r.cfg.InputDelay,
		ChecksumInterval: o.r.cfg.ChecksumInterval,
		Host:             peers[0],
		OnDesync: func(ev netplay.DesyncEvent) {
			log.Printf("versus2d: desync at tick %d: local %016x, peer %d %016x", ev.Tick, ev.LocalChecksum, ev.RemotePeer, ev.RemoteChecksum)
			if o.Desync == nil {
				o.Desync = &ev
			}
		},
	})
}

// Close leaves the room.
func (o *Online) Close() error {
	_ = o.router.Close()
	return o.tx.Close()
}
