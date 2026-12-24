package audioconv_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

var guidPCM = [16]byte{
	0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00,
	0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71,
}

const (
	layout5Point1     = audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight | audioconv.SpeakerFrontCenter | audioconv.SpeakerLowFrequency | audioconv.SpeakerBackLeft | audioconv.SpeakerBackRight
	layout5Point1Side = audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight | audioconv.SpeakerFrontCenter | audioconv.SpeakerLowFrequency | audioconv.SpeakerSideLeft | audioconv.SpeakerSideRight
	layout7Point1     = layout5Point1 | audioconv.SpeakerSideLeft | audioconv.SpeakerSideRight
)

// extensibleWAV16 builds a 16-bit WAVE_FORMAT_EXTENSIBLE PCM stream with the given channel mask, laid out as EncodeWAV writes one.
func extensibleWAV16(channels uint16, mask uint32, samples []int16) []byte {
	var data bytes.Buffer
	for _, v := range samples {
		_ = binary.Write(&data, binary.LittleEndian, v)
	}
	wav := buildRawWAV(0xFFFE, channels, 48000, 16, data.Bytes(), false, &guidPCM)
	// RIFF header (12) + fmt chunk header (8) + 20 bytes of fmt fields precede the mask.
	binary.LittleEndian.PutUint32(wav[40:44], mask)
	return wav
}

func TestWAV16BitRoundTripIsBitExact(t *testing.T) {
	every := make([]int16, 0, 1<<16)
	for v := math.MinInt16; v <= math.MaxInt16; v++ {
		every = append(every, int16(v))
	}
	var data bytes.Buffer
	for _, v := range every {
		_ = binary.Write(&data, binary.LittleEndian, v)
	}
	for _, tc := range []struct {
		name string
		wav  []byte
	}{
		{"mono", buildRawWAV(1, 1, 44100, 16, data.Bytes(), false, nil)},
		{"stereo", buildRawWAV(1, 2, 44100, 16, data.Bytes(), false, nil)},
		{"5.1 extensible", extensibleWAV16(6, layout5Point1, every[:len(every)/6*6])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf, err := audioconv.DecodeWAV(bytes.NewReader(tc.wav))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := audioconv.EncodeWAV(&out, buf); err != nil {
				t.Fatal(err)
			}
			if got := out.Bytes(); !bytes.Equal(got, tc.wav) {
				for i := range min(len(got), len(tc.wav)) {
					if got[i] != tc.wav[i] {
						t.Fatalf("re-encoded WAV differs at byte %d of %d (got %#x, want %#x)", i, len(tc.wav), got[i], tc.wav[i])
					}
				}
				t.Fatalf("re-encoded WAV is %d bytes, want %d", len(got), len(tc.wav))
			}
		})
	}
}

func TestEncodeWAVFullScale(t *testing.T) {
	buf := &audioconv.Buffer{SampleRate: 8000, Channels: 1, Samples: []float64{1, -1, 2, -2, 0.5, -0.5, math.NaN(), math.Inf(1), math.Inf(-1)}}
	var out bytes.Buffer
	if err := audioconv.EncodeWAV(&out, buf); err != nil {
		t.Fatal(err)
	}
	want := []int16{32767, -32768, 32767, -32768, 16384, -16384, 0, 32767, -32768}
	for i, w := range want {
		if got := int16(binary.LittleEndian.Uint16(out.Bytes()[44+2*i:])); got != w {
			t.Errorf("sample %d (%v) = %d, want %d", i, buf.Samples[i], got, w)
		}
	}
}

// bs775 is a speaker position's ITU-R BS.775 downmix gain into mono and into the left and right stereo channels.
type bs775 struct{ mono, left, right float64 }

func TestConvertChannelsBS775Downmix(t *testing.T) {
	const r = 0.7071
	front := map[uint32]bs775{
		audioconv.SpeakerFrontLeft:    {r, 1, 0},
		audioconv.SpeakerFrontRight:   {r, 0, 1},
		audioconv.SpeakerFrontCenter:  {1, r, r},
		audioconv.SpeakerLowFrequency: {0, 0, 0},
		audioconv.SpeakerBackLeft:     {0.5, r, 0},
		audioconv.SpeakerBackRight:    {0.5, 0, r},
		audioconv.SpeakerSideLeft:     {0.5, r, 0},
		audioconv.SpeakerSideRight:    {0.5, 0, r},
	}
	for _, tc := range []struct {
		name     string
		channels uint16
		mask     uint32
	}{
		{"5.1", 6, layout5Point1},
		{"5.1 side", 6, layout5Point1Side},
		{"7.1", 8, layout7Point1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Two frames: a distinct level per channel, then the same levels negated.
			levels := []int16{1200, -3400, 5600, 30000, -700, 2100, 900, -1300}[:tc.channels]
			samples := append(append([]int16(nil), levels...), make([]int16, tc.channels)...)
			for i, v := range levels {
				samples[int(tc.channels)+i] = -v
			}
			buf, err := audioconv.DecodeWAV(bytes.NewReader(extensibleWAV16(tc.channels, tc.mask, samples)))
			if err != nil {
				t.Fatal(err)
			}
			if buf.Channels != int(tc.channels) || buf.ChannelMask != tc.mask || buf.Frames() != 2 {
				t.Fatalf("decoded ch=%d mask=%#x frames=%d, want %d, %#x, 2", buf.Channels, buf.ChannelMask, buf.Frames(), tc.channels, tc.mask)
			}

			var want bs775
			ch := 0
			for bit := uint32(1); bit != 0; bit <<= 1 {
				if tc.mask&bit == 0 {
					continue
				}
				g := front[bit]
				s := float64(levels[ch]) / 32768
				want.mono += g.mono * s
				want.left += g.left * s
				want.right += g.right * s
				ch++
			}

			mono, err := buf.ConvertChannels(1)
			if err != nil {
				t.Fatal(err)
			}
			stereo, err := buf.ConvertChannels(2)
			if err != nil {
				t.Fatal(err)
			}
			if mono.Channels != 1 || mono.ChannelMask != 0 || stereo.Channels != 2 || stereo.ChannelMask != 0 {
				t.Fatalf("downmix layouts: mono %d/%#x, stereo %d/%#x", mono.Channels, mono.ChannelMask, stereo.Channels, stereo.ChannelMask)
			}
			const tol = 1e-4
			for frame, sign := range []float64{1, -1} {
				if got := mono.Samples[frame]; !(math.Abs(got-sign*want.mono) <= tol) {
					t.Errorf("frame %d mono = %v, want %v", frame, got, sign*want.mono)
				}
				if got := stereo.Samples[2*frame]; !(math.Abs(got-sign*want.left) <= tol) {
					t.Errorf("frame %d left = %v, want %v", frame, got, sign*want.left)
				}
				if got := stereo.Samples[2*frame+1]; !(math.Abs(got-sign*want.right) <= tol) {
					t.Errorf("frame %d right = %v, want %v", frame, got, sign*want.right)
				}
			}
		})
	}
}

func TestConvertChannelsWithoutSpeakerLayout(t *testing.T) {
	// Four channels of first-order ambisonics carry no speaker positions.
	buf := &audioconv.Buffer{SampleRate: 48000, Channels: 4, Samples: []float64{0.8, 0.4, -0.2, 0.2, -0.4, 0, 0, 0}}
	mono, err := buf.ConvertChannels(1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []float64{0.3, -0.1}; !(math.Abs(mono.Samples[0]-want[0]) <= 1e-12) || !(math.Abs(mono.Samples[1]-want[1]) <= 1e-12) {
		t.Fatalf("mono = %v, want %v", mono.Samples, want)
	}
	if _, err := buf.ConvertChannels(2); err == nil {
		t.Fatal("stereo downmix of 4 unpositioned channels succeeded, want an error")
	}
	// A layout with a position BS.775 does not cover also falls back to the mean.
	buf.ChannelMask = audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight | audioconv.SpeakerFrontCenter | audioconv.SpeakerBackCenter
	if mono, err = buf.ConvertChannels(1); err != nil || !(math.Abs(mono.Samples[0]-0.3) <= 1e-12) {
		t.Fatalf("mono with a back centre = %v, %v, want mean 0.3", mono, err)
	}
}

func TestDecodeWAVChannelMask(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channels uint16
		mask     uint32
		want     uint32
	}{
		{"stereo drops its mask", 2, audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight, 0},
		{"surplus speakers are dropped", 6, 0xFF, layout5Point1},
		{"SPEAKER_ALL and reserved bits are dropped", 6, 0x80000000 | 0x40000 | layout5Point1, layout5Point1},
		{"fewer speakers than channels", 6, audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight, audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf, err := audioconv.DecodeWAV(bytes.NewReader(extensibleWAV16(tc.channels, tc.mask, make([]int16, tc.channels))))
			if err != nil {
				t.Fatal(err)
			}
			if buf.ChannelMask != tc.want {
				t.Fatalf("ChannelMask = %#x, want %#x", buf.ChannelMask, tc.want)
			}
			if err := buf.Validate(); err != nil {
				t.Fatalf("decoded buffer does not validate: %v", err)
			}
		})
	}
}

func TestEncodeWAVMultichannel(t *testing.T) {
	buf := &audioconv.Buffer{SampleRate: 48000, Channels: 6, ChannelMask: layout5Point1, Samples: make([]float64, 6*3), Loop: &audioconv.Loop{Start: 1, End: 3}}
	for i := range buf.Samples {
		buf.Samples[i] = float64(i-9) / 16
	}
	var out bytes.Buffer
	if err := audioconv.EncodeWAV(&out, buf); err != nil {
		t.Fatal(err)
	}
	raw := out.Bytes()
	if got := binary.LittleEndian.Uint32(raw[4:8]); got != uint32(len(raw)-8) {
		t.Fatalf("RIFF size = %d, want %d", got, len(raw)-8)
	}
	if size, tag := binary.LittleEndian.Uint32(raw[16:20]), binary.LittleEndian.Uint16(raw[20:22]); size != 40 || tag != 0xFFFE {
		t.Fatalf("fmt chunk size %d tag %#x, want 40 and WAVE_FORMAT_EXTENSIBLE", size, tag)
	}
	if align := binary.LittleEndian.Uint16(raw[32:34]); align != 12 {
		t.Fatalf("block align = %d, want 12", align)
	}
	if string(raw[60:64]) != "data" || binary.LittleEndian.Uint32(raw[64:68]) != 36 {
		t.Fatalf("data chunk header = %q %d, want \"data\" 36", raw[60:64], binary.LittleEndian.Uint32(raw[64:68]))
	}
	back, err := audioconv.DecodeWAV(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if back.Channels != 6 || back.ChannelMask != layout5Point1 || back.SampleRate != 48000 || *back.Loop != *buf.Loop {
		t.Fatalf("decoded ch=%d mask=%#x rate=%d loop=%v", back.Channels, back.ChannelMask, back.SampleRate, back.Loop)
	}
	for i, s := range buf.Samples {
		if back.Samples[i] != s {
			t.Fatalf("sample %d = %v, want %v", i, back.Samples[i], s)
		}
	}
}

func TestValidateChannels(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channels int
		mask     uint32
		ok       bool
	}{
		{"64 channels", audioconv.MaxChannels, 0, true},
		{"65 channels", audioconv.MaxChannels + 1, 0, false},
		{"5.1", 6, layout5Point1, true},
		{"mask on stereo", 2, audioconv.SpeakerFrontLeft | audioconv.SpeakerFrontRight, false},
		{"reserved bit", 6, layout5Point1 | 0x40000, false},
		{"more speakers than channels", 3, layout5Point1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := &audioconv.Buffer{SampleRate: 48000, Channels: tc.channels, ChannelMask: tc.mask, Samples: make([]float64, tc.channels)}
			if err := buf.Validate(); (err == nil) != tc.ok {
				t.Fatalf("Validate = %v, want ok %v", err, tc.ok)
			}
		})
	}
}

func TestProcessMultichannel(t *testing.T) {
	src := &audioconv.Buffer{SampleRate: 48000, Channels: 6, ChannelMask: layout5Point1, Samples: make([]float64, 6*480)}
	for i := range 480 {
		copy(src.Samples[i*6:], []float64{0.1, 0.2, 0.3, 0.9, -0.1, 0.05})
	}
	kept, err := audioconv.Process(src, audioconv.Options{SampleRate: 24000})
	if err != nil {
		t.Fatal(err)
	}
	if kept.Channels != 6 || kept.ChannelMask != layout5Point1 || kept.Frames() != 240 {
		t.Fatalf("resampled ch=%d mask=%#x frames=%d", kept.Channels, kept.ChannelMask, kept.Frames())
	}
	for ch, want := range []float64{0.1, 0.2, 0.3, 0.9, -0.1, 0.05} {
		if got := kept.Samples[120*6+ch]; !(math.Abs(got-want) <= 1e-9) {
			t.Fatalf("resampled channel %d = %v, want %v", ch, got, want)
		}
	}
	mono, err := audioconv.Process(src, audioconv.Options{SampleRate: 24000, Channels: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := math.Sqrt2/2*(0.1+0.2) + 0.3 + 0.5*(-0.1+0.05)
	if mono.Channels != 1 || !(math.Abs(mono.Samples[120]-want) <= 1e-9) {
		t.Fatalf("mono ch=%d sample=%v, want 1 and %v", mono.Channels, mono.Samples[120], want)
	}
}
