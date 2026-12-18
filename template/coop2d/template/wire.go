package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// The first byte of every message between a client and the server.
const (
	// msgCreate asks the server to open a room and seat the sender in it.
	msgCreate byte = 1
	// msgJoin asks the server to seat the sender in the room with a code, or to give a returning player their seat back.
	msgJoin byte = 2
	// msgWelcome tells a client the room it is seated in and its player ID.
	msgWelcome byte = 3
	// msgRefused tells a client why it was not seated.
	msgRefused byte = 4
	// msgView is one player's view of their room after a tick.
	msgView byte = 5
	// msgInput is the directions a seated client's player holds.
	msgInput byte = 6
)

// maxCodeLen is the longest room code the wire carries.
const maxCodeLen = 16

// errMalformed reports a message too short, too long or with a value out of range.
var errMalformed = errors.New("coop: malformed message")

// Refusal says why the server did not seat a client.
type Refusal byte

// The reasons the server refuses a client.
const (
	// RefusedUnknownRoom is a code no open room has.
	RefusedUnknownRoom Refusal = iota + 1
	// RefusedRoomFull is a room whose seats are all taken, counting those held for players who may rejoin.
	RefusedRoomFull
	// RefusedBusy is a server that cannot open or fill a room now.
	RefusedBusy
)

// Error returns the reason a person reads.
func (r Refusal) Error() string {
	switch r {
	case RefusedUnknownRoom:
		return "no room with that code"
	case RefusedRoomFull:
		return "the room is full"
	case RefusedBusy:
		return "the server is busy"
	}
	return fmt.Sprintf("refused (%d)", byte(r))
}

// hello is a client's request: msgCreate with no code, or msgJoin with one.
type hello struct {
	create bool
	code   string
}

func encodeHello(h hello) []byte {
	if h.create {
		return []byte{msgCreate}
	}
	return append([]byte{msgJoin, byte(len(h.code))}, h.code...)
}

func decodeHello(b []byte) (hello, error) {
	switch {
	case len(b) == 1 && b[0] == msgCreate:
		return hello{create: true}, nil
	case len(b) >= 2 && b[0] == msgJoin:
		n := int(b[1])
		if n == 0 || n > maxCodeLen || len(b) != 2+n {
			return hello{}, errMalformed
		}
		return hello{code: string(b[2:])}, nil
	}
	return hello{}, errMalformed
}

// welcome seats a client: the room's code and the player ID the server knows it by.
type welcome struct {
	code string
	you  netplay.PeerID
}

func encodeWelcome(w welcome) []byte {
	b := append([]byte{msgWelcome, byte(len(w.code))}, w.code...)
	return binary.BigEndian.AppendUint32(b, uint32(w.you))
}

func decodeWelcome(b []byte) (welcome, error) {
	if len(b) < 2 || b[0] != msgWelcome {
		return welcome{}, errMalformed
	}
	n := int(b[1])
	if n == 0 || n > maxCodeLen || len(b) != 2+n+4 {
		return welcome{}, errMalformed
	}
	return welcome{code: string(b[2 : 2+n]), you: netplay.PeerID(binary.BigEndian.Uint32(b[2+n:]))}, nil
}

func encodeRefused(r Refusal) []byte { return []byte{msgRefused, byte(r)} }

func decodeRefused(b []byte) (Refusal, error) {
	if len(b) != 2 || b[0] != msgRefused || b[1] == 0 {
		return 0, errMalformed
	}
	return Refusal(b[1]), nil
}

func encodeInput(in Input) []byte { return []byte{msgInput, byte(in)} }

func decodeInput(b []byte) (Input, error) {
	if len(b) != 2 || b[0] != msgInput || Input(b[1])&^inputMask != 0 {
		return 0, errMalformed
	}
	return Input(b[1]), nil
}

// ViewPlayer is one player of a room as a client sees them.
type ViewPlayer struct {
	ID        netplay.PeerID
	Connected bool
	Downed    bool
	// X and Y are where the player is in the arena.
	X, Y float32
	// ReviveProgress and RespawnProgress count the consecutive ticks toward getting up, as Player's do.
	ReviveProgress  int
	RespawnProgress int
}

// View is one player's view of their room after a tick: the room's tick, who the viewer is, the shared objective's charge, and every player sorted by ID.
type View struct {
	Tick uint64
	You  netplay.PeerID
	// Charge and Cleared are the room's RoomState.Charge and RoomState.Cleared.
	Charge  int
	Cleared bool
	Players []ViewPlayer
}

// Me returns the viewer's own entry, and whether the room still holds it.
func (v View) Me() (ViewPlayer, bool) {
	for _, p := range v.Players {
		if p.ID == v.You {
			return p, true
		}
	}
	return ViewPlayer{}, false
}

const (
	viewHeader = 1 + 8 + 4 + 2 + 1 + 1
	viewPlayer = 4 + 1 + 2 + 2 + 4 + 4
	// The flags of a View on the wire.
	flagCleared = 1 << 0
	// The flags of a ViewPlayer on the wire.
	flagConnected = 1 << 0
	flagDowned    = 1 << 1
)

func encodeView(v View) []byte {
	b := make([]byte, 0, viewHeader+len(v.Players)*viewPlayer)
	b = append(b, msgView)
	b = binary.BigEndian.AppendUint64(b, v.Tick)
	b = binary.BigEndian.AppendUint32(b, uint32(v.You))
	b = binary.BigEndian.AppendUint16(b, clampUint16(v.Charge))
	var roomFlags byte
	if v.Cleared {
		roomFlags |= flagCleared
	}
	b = append(b, roomFlags, byte(len(v.Players)))
	for _, p := range v.Players {
		var flags byte
		if p.Connected {
			flags |= flagConnected
		}
		if p.Downed {
			flags |= flagDowned
		}
		b = binary.BigEndian.AppendUint32(b, uint32(p.ID))
		b = append(b, flags)
		b = binary.BigEndian.AppendUint16(b, clampUint16(p.ReviveProgress))
		b = binary.BigEndian.AppendUint16(b, clampUint16(p.RespawnProgress))
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(p.X))
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(p.Y))
	}
	return b
}

func decodeView(b []byte) (View, error) {
	if len(b) < viewHeader || b[0] != msgView {
		return View{}, errMalformed
	}
	v := View{Tick: binary.BigEndian.Uint64(b[1:]), You: netplay.PeerID(binary.BigEndian.Uint32(b[9:])), Charge: int(binary.BigEndian.Uint16(b[13:]))}
	roomFlags, n := b[15], int(b[16])
	if roomFlags&^flagCleared != 0 || len(b) != viewHeader+n*viewPlayer {
		return View{}, errMalformed
	}
	v.Cleared = roomFlags&flagCleared != 0
	v.Players = make([]ViewPlayer, n)
	for i := range v.Players {
		p := b[viewHeader+i*viewPlayer:]
		flags := p[4]
		x, y := math.Float32frombits(binary.BigEndian.Uint32(p[9:])), math.Float32frombits(binary.BigEndian.Uint32(p[13:]))
		if flags&^(flagConnected|flagDowned) != 0 || !finite(x) || !finite(y) {
			return View{}, errMalformed
		}
		v.Players[i] = ViewPlayer{
			ID:              netplay.PeerID(binary.BigEndian.Uint32(p)),
			Connected:       flags&flagConnected != 0,
			Downed:          flags&flagDowned != 0,
			ReviveProgress:  int(binary.BigEndian.Uint16(p[5:])),
			RespawnProgress: int(binary.BigEndian.Uint16(p[7:])),
			X:               x,
			Y:               y,
		}
	}
	return v, nil
}

func finite(f float32) bool { return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0) }

func clampUint16(n int) uint16 {
	return uint16(min(max(n, 0), 1<<16-1))
}
