package voice

import (
	"encoding/binary"
	"errors"
	"math"
	"strconv"
)

const (
	// DefaultSampleRate is the default wideband speech sample rate in hertz (16 kHz).
	DefaultSampleRate = 16000
	// DefaultFrameSamples is the default mono samples per speech frame (20 ms at 16 kHz).
	DefaultFrameSamples = 320
	// MaxFrameSamples is the upper bound on samples per single encoded voice frame.
	MaxFrameSamples = 4096

	imaHeaderSize = 5
)

var (
	// ErrShortBuffer is returned when a caller-supplied destination slice cannot fit the encoded or decoded frame.
	ErrShortBuffer = errors.New("voice: destination buffer too short")
	// ErrInvalidFrame is returned when an encoded speech frame is malformed, truncated, or exceeds limits.
	ErrInvalidFrame = errors.New("voice: invalid speech frame")
	// ErrInvalidPacket is returned when a binary voice wire packet is malformed, truncated, or violates field bounds.
	ErrInvalidPacket = errors.New("voice: invalid voice packet")
	// ErrUnsupportedCodec is returned when a received packet names an unregistered CodecID.
	ErrUnsupportedCodec = errors.New("voice: unsupported codec")
)

// CodecID identifies a speech frame codec on the wire.
type CodecID uint8

const (
	// CodecIMAADPCM identifies the built-in self-contained 4-bit IMA-ADPCM speech codec.
	CodecIMAADPCM CodecID = 1
	// CodecPCM16 identifies the built-in uncompressed 16-bit little-endian PCM codec.
	CodecPCM16 CodecID = 2
	// CodecCustomBase is the lowest CodecID reserved for game-registered custom Codec implementations.
	CodecCustomBase CodecID = 128
)

// String returns a human-readable codec name.
func (id CodecID) String() string {
	switch id {
	case CodecIMAADPCM:
		return "ima-adpcm"
	case CodecPCM16:
		return "pcm16"
	default:
		return "codec(" + strconv.Itoa(int(id)) + ")"
	}
}

// Codec encodes and decodes fixed-size mono float32 PCM speech frames into caller-owned
// buffers so steady-state voice processing allocates zero heap memory.
type Codec interface {
	ID() CodecID
	SampleRate() int
	FrameSamples() int
	Encode(dst []byte, pcm []float32) (int, error)
	Decode(dst []float32, packet []byte) (int, error)
}

// Standard IMA-ADPCM step size table (89 entries) and 4-bit nibble index delta table.
var imaStepTable = [89]int32{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17,
	19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
	50, 55, 60, 66, 73, 80, 88, 97, 107, 118,
	130, 143, 157, 173, 190, 209, 230, 253, 279, 307,
	337, 371, 408, 449, 494, 544, 598, 658, 724, 796,
	876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358,
	5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
	15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

var imaIndexTable = [16]int32{
	-1, -1, -1, -1, 2, 4, 6, 8,
	-1, -1, -1, -1, 2, 4, 6, 8,
}

// IMAADPCMCodec implements stateless per-frame 4-bit IMA-ADPCM speech compression with an
// embedded 5-byte predictor, step-index, and sample-count header in every frame so each
// datagram decodes independently even after arbitrary packet loss.
type IMAADPCMCodec struct {
	sampleRate   int
	frameSamples int
}

// NewIMAADPCMCodec creates an IMA-ADPCM codec for mono speech frames. Zero or negative
// values default to DefaultSampleRate (16000 Hz) and DefaultFrameSamples (320 samples, 20 ms).
func NewIMAADPCMCodec(sampleRate, frameSamples int) *IMAADPCMCodec {
	if sampleRate <= 0 {
		sampleRate = DefaultSampleRate
	}
	if frameSamples <= 0 {
		frameSamples = DefaultFrameSamples
	}
	if frameSamples > MaxFrameSamples {
		frameSamples = MaxFrameSamples
	}
	return &IMAADPCMCodec{
		sampleRate:   sampleRate,
		frameSamples: frameSamples,
	}
}

// ID returns CodecIMAADPCM.
func (c *IMAADPCMCodec) ID() CodecID { return CodecIMAADPCM }

// SampleRate returns the codec's sample rate in hertz.
func (c *IMAADPCMCodec) SampleRate() int {
	if c == nil {
		return DefaultSampleRate
	}
	return c.sampleRate
}

// FrameSamples returns the nominal mono sample count per frame.
func (c *IMAADPCMCodec) FrameSamples() int {
	if c == nil {
		return DefaultFrameSamples
	}
	return c.frameSamples
}

// MaxEncodedSize returns the exact encoded byte length for a frame of sampleCount samples.
func (c *IMAADPCMCodec) MaxEncodedSize(sampleCount int) int {
	if sampleCount <= 0 {
		return imaHeaderSize
	}
	return imaHeaderSize + sampleCount/2
}

// Encode compresses mono float32 PCM samples into dst using 4-bit IMA-ADPCM with an embedded
// predictor and step-index header. It performs zero heap allocations.
func (c *IMAADPCMCodec) Encode(dst []byte, pcm []float32) (int, error) {
	n := len(pcm)
	if n == 0 || n > MaxFrameSamples {
		return 0, ErrInvalidFrame
	}
	need := imaHeaderSize + n/2
	if len(dst) < need {
		return 0, ErrShortBuffer
	}

	pred := float32ToInt16(pcm[0])
	stepIdx := int32(0)
	if n > 1 {
		s1 := float32ToInt16(pcm[1])
		d := s1 - pred
		if d < 0 {
			d = -d
		}
		stepIdx = initialIMAStepIndex(d)
	}

	binary.LittleEndian.PutUint16(dst[0:2], uint16(int16(pred)))
	dst[2] = byte(stepIdx)
	binary.LittleEndian.PutUint16(dst[3:5], uint16(n))

	outPos := imaHeaderSize
	lowNibble := true
	var curByte byte

	for i := 1; i < n; i++ {
		sample := float32ToInt16(pcm[i])
		step := imaStepTable[stepIdx]
		diff := sample - pred

		var nibble byte
		if diff < 0 {
			nibble = 8
			diff = -diff
		}

		vpdiff := step >> 3
		if diff >= step {
			nibble |= 4
			diff -= step
			vpdiff += step
		}
		step >>= 1
		if diff >= step {
			nibble |= 2
			diff -= step
			vpdiff += step
		}
		step >>= 1
		if diff >= step {
			nibble |= 1
			vpdiff += step
		}

		if nibble&8 != 0 {
			pred -= vpdiff
		} else {
			pred += vpdiff
		}
		if pred > 32767 {
			pred = 32767
		} else if pred < -32768 {
			pred = -32768
		}

		stepIdx += imaIndexTable[nibble]
		if stepIdx < 0 {
			stepIdx = 0
		} else if stepIdx > 88 {
			stepIdx = 88
		}

		if lowNibble {
			curByte = nibble
			lowNibble = false
		} else {
			dst[outPos] = curByte | (nibble << 4)
			outPos++
			lowNibble = true
		}
	}
	if !lowNibble {
		dst[outPos] = curByte
		outPos++
	}
	return outPos, nil
}

// Decode decompresses one self-contained IMA-ADPCM frame into dst, returning the number of
// decoded mono samples. It validates every header and length bound and performs zero heap allocations.
func (c *IMAADPCMCodec) Decode(dst []float32, packet []byte) (int, error) {
	if len(packet) < imaHeaderSize {
		return 0, ErrInvalidFrame
	}
	pred := int32(int16(binary.LittleEndian.Uint16(packet[0:2])))
	stepIdx := int32(packet[2])
	if stepIdx > 88 {
		return 0, ErrInvalidFrame
	}
	count := int(binary.LittleEndian.Uint16(packet[3:5]))
	if count == 0 || count > MaxFrameSamples {
		return 0, ErrInvalidFrame
	}
	expectedBytes := imaHeaderSize + count/2
	if len(packet) != expectedBytes {
		return 0, ErrInvalidFrame
	}
	if len(dst) < count {
		return 0, ErrShortBuffer
	}

	const invScale = 1.0 / 32768.0
	dst[0] = float32(pred) * invScale

	inPos := imaHeaderSize
	lowNibble := true
	var curByte byte

	for i := 1; i < count; i++ {
		var nibble byte
		if lowNibble {
			curByte = packet[inPos]
			inPos++
			nibble = curByte & 0x0F
			lowNibble = false
		} else {
			nibble = (curByte >> 4) & 0x0F
			lowNibble = true
		}

		step := imaStepTable[stepIdx]
		vpdiff := step >> 3
		if nibble&4 != 0 {
			vpdiff += step
		}
		if nibble&2 != 0 {
			vpdiff += step >> 1
		}
		if nibble&1 != 0 {
			vpdiff += step >> 2
		}

		if nibble&8 != 0 {
			pred -= vpdiff
		} else {
			pred += vpdiff
		}
		if pred > 32767 {
			pred = 32767
		} else if pred < -32768 {
			pred = -32768
		}

		stepIdx += imaIndexTable[nibble]
		if stepIdx < 0 {
			stepIdx = 0
		} else if stepIdx > 88 {
			stepIdx = 88
		}
		dst[i] = float32(pred) * invScale
	}
	return count, nil
}

func initialIMAStepIndex(absDelta int32) int32 {
	if absDelta <= imaStepTable[0] {
		return 0
	}
	// Binary search for the smallest step >= absDelta/2 so the first nibble encodes cleanly.
	target := absDelta / 2
	lo, hi := int32(0), int32(88)
	for lo < hi {
		mid := (lo + hi) / 2
		if imaStepTable[mid] < target {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func float32ToInt16(v float32) int32 {
	if v != v || math.IsInf(float64(v), 0) {
		return 0
	}
	if v >= 1 {
		return 32767
	}
	if v <= -1 {
		return -32768
	}
	s := int32(math.Round(float64(v) * 32767.0))
	if s > 32767 {
		return 32767
	}
	if s < -32768 {
		return -32768
	}
	return s
}

// PCM16Codec is an uncompressed 16-bit little-endian PCM Codec intended for LAN, loopback
// testing, and reference debugging.
type PCM16Codec struct {
	sampleRate   int
	frameSamples int
}

// NewPCM16Codec creates an uncompressed 16-bit PCM codec for mono speech frames.
// FrameSamples is capped at MaxPacketPayloadBytes/2 (2048) so encoded frames always fit in a single Packet.
func NewPCM16Codec(sampleRate, frameSamples int) *PCM16Codec {
	if sampleRate <= 0 {
		sampleRate = DefaultSampleRate
	}
	if frameSamples <= 0 {
		frameSamples = DefaultFrameSamples
	}
	maxPCM16Samples := MaxPacketPayloadBytes / 2
	if frameSamples > maxPCM16Samples {
		frameSamples = maxPCM16Samples
	}
	return &PCM16Codec{
		sampleRate:   sampleRate,
		frameSamples: frameSamples,
	}
}

// ID returns CodecPCM16.
func (c *PCM16Codec) ID() CodecID { return CodecPCM16 }

// SampleRate returns the codec's sample rate in hertz.
func (c *PCM16Codec) SampleRate() int {
	if c == nil {
		return DefaultSampleRate
	}
	return c.sampleRate
}

// FrameSamples returns the nominal mono sample count per frame.
func (c *PCM16Codec) FrameSamples() int {
	if c == nil {
		return DefaultFrameSamples
	}
	return c.frameSamples
}

// Encode writes pcm as little-endian signed 16-bit samples into dst with zero heap allocations.
func (c *PCM16Codec) Encode(dst []byte, pcm []float32) (int, error) {
	n := len(pcm)
	if n == 0 || n > MaxFrameSamples {
		return 0, ErrInvalidFrame
	}
	need := n * 2
	if len(dst) < need {
		return 0, ErrShortBuffer
	}
	for i, s := range pcm {
		v := uint16(int16(float32ToInt16(s)))
		binary.LittleEndian.PutUint16(dst[i*2:i*2+2], v)
	}
	return need, nil
}

// Decode converts little-endian signed 16-bit PCM bytes into float32 samples in dst with
// zero heap allocations.
func (c *PCM16Codec) Decode(dst []float32, packet []byte) (int, error) {
	if len(packet) == 0 || len(packet)%2 != 0 {
		return 0, ErrInvalidFrame
	}
	count := len(packet) / 2
	if count > MaxFrameSamples {
		return 0, ErrInvalidFrame
	}
	if len(dst) < count {
		return 0, ErrShortBuffer
	}
	const invScale = 1.0 / 32768.0
	for i := range count {
		v := int16(binary.LittleEndian.Uint16(packet[i*2 : i*2+2]))
		dst[i] = float32(v) * invScale
	}
	return count, nil
}
