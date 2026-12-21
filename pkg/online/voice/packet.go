package voice

import (
	"encoding/binary"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	// PacketVersion is the wire format version for voice datagrams.
	PacketVersion uint8 = 1
	// PacketHeaderSize is the fixed 20-byte header size preceding a voice packet's codec payload.
	PacketHeaderSize = 20
	// MaxPacketPayloadBytes is the largest codec payload accepted in a single voice datagram.
	MaxPacketPayloadBytes = 4096

	// FlagEndOfTalk marks the final packet of a talkspurt (its payload may be empty) so
	// receivers can clear speaking indicators promptly without waiting for jitter underrun.
	FlagEndOfTalk uint8 = 1 << 0
)

// ChannelKind selects how voice packets are routed and isolated by Server and Client.
type ChannelKind uint8

const (
	// ChannelGlobal broadcasts voice to every non-deafened peer in the session.
	ChannelGlobal ChannelKind = iota
	// ChannelTeam isolates voice to peers sharing the sender's non-zero TeamID.
	ChannelTeam
	// ChannelParty isolates voice to peers sharing the sender's non-zero PartyID.
	ChannelParty
	// ChannelProximity2D relays voice only to peers within the configured 2D proximity radius
	// and renders it with 2D spatial attenuation, panning, and occlusion.
	ChannelProximity2D
	// ChannelProximity3D relays voice only to peers within the configured 3D proximity radius
	// and renders it with 3D spatial attenuation, panning/HRTF, and acoustic occlusion.
	ChannelProximity3D
)

// Valid reports whether k is a known ChannelKind value.
func (k ChannelKind) Valid() bool {
	return k <= ChannelProximity3D
}

// String returns a human-readable channel name.
func (k ChannelKind) String() string {
	switch k {
	case ChannelGlobal:
		return "global"
	case ChannelTeam:
		return "team"
	case ChannelParty:
		return "party"
	case ChannelProximity2D:
		return "proximity2d"
	case ChannelProximity3D:
		return "proximity3d"
	default:
		return "unknown"
	}
}

// Packet is one binary voice datagram transported over netplay.ChannelUnreliable
// (optionally multiplexed via netplay.Router under netplay.KindVoice).
//
// Wire layout (20-byte big-endian header + payload):
//
//	byte  0:      Version (PacketVersion = 1)
//	byte  1:      Codec (CodecID)
//	byte  2:      Channel (ChannelKind)
//	byte  3:      Flags (FlagEndOfTalk, etc.)
//	bytes 4..7:   Speaker (uint32 netplay.PeerID)
//	bytes 8..11:  Sequence (uint32)
//	bytes 12..15: Timestamp (uint32 sample clock)
//	bytes 16..19: GroupID (uint32 TeamID or PartyID)
//	bytes 20..N:  Payload (encoded codec frame)
type Packet struct {
	Version   uint8
	Codec     CodecID
	Channel   ChannelKind
	Flags     uint8
	Speaker   netplay.PeerID
	Sequence  uint32
	Timestamp uint32
	GroupID   uint32
	Payload   []byte
}

func validatePacket(pkt Packet) (uint8, error) {
	ver := pkt.Version
	if ver == 0 {
		ver = PacketVersion
	}
	if ver != PacketVersion || pkt.Codec == 0 || !pkt.Channel.Valid() {
		return 0, ErrInvalidPacket
	}
	if len(pkt.Payload) > MaxPacketPayloadBytes {
		return 0, ErrInvalidPacket
	}
	if len(pkt.Payload) == 0 && pkt.Flags&FlagEndOfTalk == 0 {
		return 0, ErrInvalidPacket
	}
	return ver, nil
}

// EncodePacket writes pkt into dst without allocating and returns the number of bytes written.
// If pkt.Version is 0, PacketVersion is written. Overlapping dst and pkt.Payload slices are safe.
func EncodePacket(dst []byte, pkt Packet) (int, error) {
	ver, err := validatePacket(pkt)
	if err != nil {
		return 0, err
	}
	total := PacketHeaderSize + len(pkt.Payload)
	if len(dst) < total {
		return 0, ErrShortBuffer
	}
	// Copy payload before writing header bytes so overlapping dst/pkt.Payload slices are preserved.
	copy(dst[PacketHeaderSize:total], pkt.Payload)
	dst[0] = ver
	dst[1] = byte(pkt.Codec)
	dst[2] = byte(pkt.Channel)
	dst[3] = pkt.Flags
	binary.BigEndian.PutUint32(dst[4:8], uint32(pkt.Speaker))
	binary.BigEndian.PutUint32(dst[8:12], pkt.Sequence)
	binary.BigEndian.PutUint32(dst[12:16], pkt.Timestamp)
	binary.BigEndian.PutUint32(dst[16:20], pkt.GroupID)
	return total, nil
}

// AppendPacket appends pkt's binary wire encoding onto dst, reusing dst's capacity when
// large enough so steady-state framing allocates zero bytes. Invalid or oversized packets
// are rejected before allocating.
func AppendPacket(dst []byte, pkt Packet) ([]byte, error) {
	if _, err := validatePacket(pkt); err != nil {
		return dst, err
	}
	total := PacketHeaderSize + len(pkt.Payload)
	start := len(dst)
	if cap(dst)-start < total {
		grown := make([]byte, start+total)
		copy(grown, dst)
		dst = grown
	} else {
		dst = dst[:start+total]
	}
	n, err := EncodePacket(dst[start:], pkt)
	if err != nil {
		return dst[:start], err
	}
	return dst[:start+n], nil
}

// DecodePacket validates and decodes a binary voice wire datagram from src with zero heap
// allocations. The returned Packet.Payload aliases src[PacketHeaderSize:].
func DecodePacket(src []byte) (Packet, error) {
	if len(src) < PacketHeaderSize {
		return Packet{}, ErrInvalidPacket
	}
	ver := src[0]
	if ver != PacketVersion {
		return Packet{}, ErrInvalidPacket
	}
	codec := CodecID(src[1])
	if codec == 0 {
		return Packet{}, ErrInvalidPacket
	}
	ch := ChannelKind(src[2])
	if !ch.Valid() {
		return Packet{}, ErrInvalidPacket
	}
	flags := src[3]
	payload := src[PacketHeaderSize:]
	if len(payload) > MaxPacketPayloadBytes {
		return Packet{}, ErrInvalidPacket
	}
	if len(payload) == 0 && flags&FlagEndOfTalk == 0 {
		return Packet{}, ErrInvalidPacket
	}
	return Packet{
		Version:   ver,
		Codec:     codec,
		Channel:   ch,
		Flags:     flags,
		Speaker:   netplay.PeerID(binary.BigEndian.Uint32(src[4:8])),
		Sequence:  binary.BigEndian.Uint32(src[8:12]),
		Timestamp: binary.BigEndian.Uint32(src[12:16]),
		GroupID:   binary.BigEndian.Uint32(src[16:20]),
		Payload:   payload,
	}, nil
}
