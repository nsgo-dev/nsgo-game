package audioconv

import (
	"fmt"
	"math"
	"math/bits"
)

// MaxChannels is the largest channel count a Buffer may hold and DecodeWAV accepts, enough for 9.1.6 layouts and sixth-order ambisonics.
const MaxChannels = 64

// Speaker positions of a WAVE_FORMAT_EXTENSIBLE channel mask, as Buffer.ChannelMask holds them. The channels of a buffer take the positions set in its mask in increasing bit order.
const (
	SpeakerFrontLeft          uint32 = 0x1
	SpeakerFrontRight         uint32 = 0x2
	SpeakerFrontCenter        uint32 = 0x4
	SpeakerLowFrequency       uint32 = 0x8
	SpeakerBackLeft           uint32 = 0x10
	SpeakerBackRight          uint32 = 0x20
	SpeakerFrontLeftOfCenter  uint32 = 0x40
	SpeakerFrontRightOfCenter uint32 = 0x80
	SpeakerBackCenter         uint32 = 0x100
	SpeakerSideLeft           uint32 = 0x200
	SpeakerSideRight          uint32 = 0x400
	SpeakerTopCenter          uint32 = 0x800
	SpeakerTopFrontLeft       uint32 = 0x1000
	SpeakerTopFrontCenter     uint32 = 0x2000
	SpeakerTopFrontRight      uint32 = 0x4000
	SpeakerTopBackLeft        uint32 = 0x8000
	SpeakerTopBackCenter      uint32 = 0x10000
	SpeakerTopBackRight       uint32 = 0x20000
)

// speakerPositions is every defined speaker bit; the rest of a mask is reserved or, at bit 31, SPEAKER_ALL.
const speakerPositions uint32 = 0x3FFFF

// validateChannelMask checks that mask is usable for a buffer of the given channel count.
func validateChannelMask(mask uint32, channels int) error {
	if mask == 0 {
		return nil
	}
	if channels <= 2 {
		return fmt.Errorf("audioconv: channel mask %#x set on a %d-channel buffer (masks are for more than two channels)", mask, channels)
	}
	if mask&^speakerPositions != 0 {
		return fmt.Errorf("audioconv: channel mask %#x has bits outside the defined speaker positions", mask)
	}
	if n := bits.OnesCount32(mask); n > channels {
		return fmt.Errorf("audioconv: channel mask %#x names %d speakers for %d channels", mask, n, channels)
	}
	return nil
}

// fileChannelMask turns the channel mask of a WAV file's fmt chunk into a Buffer's: none for mono and stereo, whose order is fixed; otherwise the defined speaker bits only, keeping the lowest channels of them, as a file's surplus bits name no channel.
func fileChannelMask(mask uint32, channels int) uint32 {
	if channels <= 2 {
		return 0
	}
	var out uint32
	for m := mask & speakerPositions; m != 0 && bits.OnesCount32(out) < channels; m &= m - 1 {
		out |= m & -m
	}
	return out
}

// downmixGain is one channel's contribution to a mono downmix and to the left and right channels of a stereo one.
type downmixGain struct {
	mono, left, right float64
}

// bs775Gains holds the ITU-R BS.775 downmix gains of the speaker positions its 3/2 layout covers, with the back and side surrounds of 7.1 both taking the surround gains. The low-frequency channel is left out of a downmix, as BS.775 specifies.
var bs775Gains = map[uint32]downmixGain{
	SpeakerFrontLeft:    {mono: math.Sqrt2 / 2, left: 1},
	SpeakerFrontRight:   {mono: math.Sqrt2 / 2, right: 1},
	SpeakerFrontCenter:  {mono: 1, left: math.Sqrt2 / 2, right: math.Sqrt2 / 2},
	SpeakerLowFrequency: {},
	SpeakerBackLeft:     {mono: 0.5, left: math.Sqrt2 / 2},
	SpeakerBackRight:    {mono: 0.5, right: math.Sqrt2 / 2},
	SpeakerSideLeft:     {mono: 0.5, left: math.Sqrt2 / 2},
	SpeakerSideRight:    {mono: 0.5, right: math.Sqrt2 / 2},
}

// speakerDownmix returns the BS.775 gains of each channel of a buffer with more than two channels whose mask places every channel on a position bs775Gains covers, such as 5.1 or 7.1, or false for any other buffer.
func speakerDownmix(channels int, mask uint32) ([]downmixGain, bool) {
	if channels <= 2 || bits.OnesCount32(mask) != channels {
		return nil, false
	}
	gains := make([]downmixGain, 0, channels)
	for m := mask; m != 0; m &= m - 1 {
		g, ok := bs775Gains[m&-m]
		if !ok {
			return nil, false
		}
		gains = append(gains, g)
	}
	return gains, true
}
