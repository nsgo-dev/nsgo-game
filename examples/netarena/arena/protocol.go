// Package arena holds the shared simulation, wire protocol, client session, and
// room-hosted server for the netarena multiplayer example. It has no NSGo view
// dependency so the dedicated server and headless integration tests run in plain Go.
package arena

import (
	"encoding/binary"
	"errors"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	// MsgJoin is sent by a client to request a room. An empty Room tag asks for quick join.
	MsgJoin byte = 0x01
	// MsgInput is sent by a client with its latest movement axes.
	MsgInput byte = 0x02
	// MsgWelcome is sent by the server once a peer is seated in a room.
	MsgWelcome byte = 0x11
	// MsgSnapshot is broadcast by a room's match to its members each simulation step.
	MsgSnapshot byte = 0x12
)

const maxRoomTagLen = 32

var (
	// ErrInvalidPacket reports a malformed or truncated wire message.
	ErrInvalidPacket = errors.New("arena: invalid packet")
)

// JoinRequest selects an optional named room; an empty Room uses quick join.
type JoinRequest struct {
	Room string
}

// Input is one player's quantized movement intent in [-1, 1] per axis.
type Input struct {
	Seq   uint32
	MoveX int8
	MoveY int8
}

// Welcome confirms the peer's assigned room and peer ID.
type Welcome struct {
	RoomID uint64
	PeerID netplay.PeerID
}

// PlayerState is one player's authoritative position and score inside a room.
type PlayerState struct {
	Peer  netplay.PeerID
	X     float32
	Y     float32
	Score uint32
}

// Snapshot is one authoritative tick of a room's arena.
type Snapshot struct {
	RoomID  uint64
	Tick    uint32
	OrbX    float32
	OrbY    float32
	Players []PlayerState
}

// EncodeJoin serializes a JoinRequest into a wire payload.
func EncodeJoin(req JoinRequest) []byte {
	tag := req.Room
	if len(tag) > maxRoomTagLen {
		tag = tag[:maxRoomTagLen]
	}
	buf := make([]byte, 2+len(tag))
	buf[0] = MsgJoin
	buf[1] = byte(len(tag))
	copy(buf[2:], tag)
	return buf
}

// DecodeJoin parses a MsgJoin payload.
func DecodeJoin(data []byte) (JoinRequest, error) {
	if len(data) < 2 || data[0] != MsgJoin {
		return JoinRequest{}, ErrInvalidPacket
	}
	n := int(data[1])
	if n > maxRoomTagLen || len(data) != 2+n {
		return JoinRequest{}, ErrInvalidPacket
	}
	return JoinRequest{Room: string(data[2:])}, nil
}

// EncodeInput serializes an Input into a fixed 7-byte payload.
func EncodeInput(in Input) []byte {
	buf := make([]byte, 7)
	buf[0] = MsgInput
	binary.LittleEndian.PutUint32(buf[1:5], in.Seq)
	buf[5] = byte(clampAxis(in.MoveX))
	buf[6] = byte(clampAxis(in.MoveY))
	return buf
}

// DecodeInput parses a MsgInput payload.
func DecodeInput(data []byte) (Input, error) {
	if len(data) != 7 || data[0] != MsgInput {
		return Input{}, ErrInvalidPacket
	}
	return Input{
		Seq:   binary.LittleEndian.Uint32(data[1:5]),
		MoveX: clampAxis(int8(data[5])),
		MoveY: clampAxis(int8(data[6])),
	}, nil
}

// EncodeWelcome serializes a Welcome message.
func EncodeWelcome(w Welcome) []byte {
	buf := make([]byte, 13)
	buf[0] = MsgWelcome
	binary.LittleEndian.PutUint64(buf[1:9], w.RoomID)
	binary.LittleEndian.PutUint32(buf[9:13], uint32(w.PeerID))
	return buf
}

// DecodeWelcome parses a MsgWelcome payload.
func DecodeWelcome(data []byte) (Welcome, error) {
	if len(data) != 13 || data[0] != MsgWelcome {
		return Welcome{}, ErrInvalidPacket
	}
	return Welcome{
		RoomID: binary.LittleEndian.Uint64(data[1:9]),
		PeerID: netplay.PeerID(binary.LittleEndian.Uint32(data[9:13])),
	}, nil
}

// EncodeSnapshot serializes a room Snapshot.
func EncodeSnapshot(s Snapshot) []byte {
	n := len(s.Players)
	buf := make([]byte, 23+n*16)
	buf[0] = MsgSnapshot
	binary.LittleEndian.PutUint64(buf[1:9], s.RoomID)
	binary.LittleEndian.PutUint32(buf[9:13], s.Tick)
	binary.LittleEndian.PutUint32(buf[13:17], math.Float32bits(s.OrbX))
	binary.LittleEndian.PutUint32(buf[17:21], math.Float32bits(s.OrbY))
	binary.LittleEndian.PutUint16(buf[21:23], uint16(n))
	off := 23
	for _, p := range s.Players {
		binary.LittleEndian.PutUint32(buf[off:off+4], uint32(p.Peer))
		binary.LittleEndian.PutUint32(buf[off+4:off+8], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(buf[off+8:off+12], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(buf[off+12:off+16], p.Score)
		off += 16
	}
	return buf
}

// DecodeSnapshot parses a MsgSnapshot payload.
func DecodeSnapshot(data []byte) (Snapshot, error) {
	if len(data) < 23 || data[0] != MsgSnapshot {
		return Snapshot{}, ErrInvalidPacket
	}
	n := int(binary.LittleEndian.Uint16(data[21:23]))
	if len(data) != 23+n*16 {
		return Snapshot{}, ErrInvalidPacket
	}
	s := Snapshot{
		RoomID:  binary.LittleEndian.Uint64(data[1:9]),
		Tick:    binary.LittleEndian.Uint32(data[9:13]),
		OrbX:    math.Float32frombits(binary.LittleEndian.Uint32(data[13:17])),
		OrbY:    math.Float32frombits(binary.LittleEndian.Uint32(data[17:21])),
		Players: make([]PlayerState, n),
	}
	off := 23
	for i := range s.Players {
		s.Players[i] = PlayerState{
			Peer:  netplay.PeerID(binary.LittleEndian.Uint32(data[off : off+4])),
			X:     math.Float32frombits(binary.LittleEndian.Uint32(data[off+4 : off+8])),
			Y:     math.Float32frombits(binary.LittleEndian.Uint32(data[off+8 : off+12])),
			Score: binary.LittleEndian.Uint32(data[off+12 : off+16]),
		}
		off += 16
	}
	return s, nil
}

func clampAxis(v int8) int8 {
	if v < -1 {
		return -1
	}
	if v > 1 {
		return 1
	}
	return v
}
