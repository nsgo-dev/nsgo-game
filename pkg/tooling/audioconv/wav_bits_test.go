package audioconv_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

// wavFmt holds the fmt chunk fields and data chunk size of a WAV file EncodeWAVBits wrote, which always starts with a 44-byte canonical header.
type wavFmt struct {
	riffSize, byteRate, dataSize  uint32
	format, channels, align, bits uint16
	sampleRate                    uint32
}

func readWAVFmt(t *testing.T, wav []byte) wavFmt {
	t.Helper()
	if len(wav) < 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("not a canonical 44-byte-header WAV: % x", wav[:min(len(wav), 44)])
	}
	le := binary.LittleEndian
	return wavFmt{
		riffSize:   le.Uint32(wav[4:8]),
		format:     le.Uint16(wav[20:22]),
		channels:   le.Uint16(wav[22:24]),
		sampleRate: le.Uint32(wav[24:28]),
		byteRate:   le.Uint32(wav[28:32]),
		align:      le.Uint16(wav[32:34]),
		bits:       le.Uint16(wav[34:36]),
		dataSize:   le.Uint32(wav[40:44]),
	}
}

func encodeBits(t *testing.T, buf *audioconv.Buffer, bits int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := audioconv.EncodeWAVBits(&out, buf, bits); err != nil {
		t.Fatalf("EncodeWAVBits(%d): %v", bits, err)
	}
	return out.Bytes()
}

func TestEncodeWAV8BitRoundTripsEveryByte(t *testing.T) {
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i)
	}
	for _, channels := range []uint16{1, 2} {
		src := buildRawWAV(1, channels, 11025, 8, data, false, nil)
		buf, err := audioconv.DecodeWAV(bytes.NewReader(src))
		if err != nil {
			t.Fatalf("%d channels: DecodeWAV: %v", channels, err)
		}
		if got := encodeBits(t, buf, 8); !bytes.Equal(got, src) {
			t.Errorf("%d channels: 8-bit round trip changed the file:\n got % x\nwant % x", channels, got, src)
		}
	}
}

func TestEncodeWAV8BitHeaderAndSamples(t *testing.T) {
	for _, channels := range []int{1, 2} {
		samples := make([]float64, 4*channels)
		buf := &audioconv.Buffer{SampleRate: 22050, Channels: channels, Samples: samples}
		wav := encodeBits(t, buf, 8)
		f := readWAVFmt(t, wav)
		want := wavFmt{
			riffSize:   uint32(36 + len(samples)),
			format:     1,
			channels:   uint16(channels),
			sampleRate: 22050,
			byteRate:   uint32(22050 * channels),
			align:      uint16(channels),
			bits:       8,
			dataSize:   uint32(len(samples)),
		}
		if f != want {
			t.Errorf("%d channels: header %+v, want %+v", channels, f, want)
		}
		for i, b := range wav[44:] {
			if b != 128 {
				t.Errorf("%d channels: silent sample %d = %d, want 128", channels, i, b)
			}
		}
	}
}

func TestEncodeWAVBitsClampsOutOfRange(t *testing.T) {
	in := []float64{2, -2, math.Inf(1), math.Inf(-1), 1, -1, math.NaN(), 0.5, -0.5}
	buf := &audioconv.Buffer{SampleRate: 8000, Channels: 1, Samples: in}

	got8 := encodeBits(t, buf, 8)[44 : 44+len(in)]
	want8 := []byte{255, 0, 255, 0, 255, 0, 128, 192, 64}
	if !bytes.Equal(got8, want8) {
		t.Errorf("8-bit samples = %v, want %v", got8, want8)
	}

	wav24 := encodeBits(t, buf, 24)[44:]
	want24 := []int32{8388607, -8388608, 8388607, -8388608, 8388607, -8388608, 0, 4194304, -4194304}
	for i, w := range want24 {
		u := uint32(wav24[i*3]) | uint32(wav24[i*3+1])<<8 | uint32(wav24[i*3+2])<<16
		if v := int32(u<<8) >> 8; v != w {
			t.Errorf("24-bit sample %d (%v) = %d, want %d", i, in[i], v, w)
		}
	}

	wav32 := encodeBits(t, buf, 32)[44:]
	want32 := []int32{math.MaxInt32, math.MinInt32, math.MaxInt32, math.MinInt32, math.MaxInt32, math.MinInt32, 0, 1 << 30, -(1 << 30)}
	for i, w := range want32 {
		if v := int32(binary.LittleEndian.Uint32(wav32[i*4:])); v != w {
			t.Errorf("32-bit sample %d (%v) = %d, want %d", i, in[i], v, w)
		}
	}
}

func TestEncodeWAV24And32BitRoundTrip(t *testing.T) {
	for _, bits := range []int{24, 32} {
		width := bits / 8
		// The extremes, values near zero, and a spread across the range, as raw little-endian signed samples.
		values := []int64{-(1 << (bits - 1)), (1 << (bits - 1)) - 1, -1, 0, 1, 12345, -54321, 1 << (bits - 2), -(1 << (bits - 3)) + 7}
		data := make([]byte, 0, len(values)*width+width)
		for _, v := range values {
			for b := range width {
				data = append(data, byte(v>>(8*b)))
			}
		}
		// An extra sample keeps the stereo frame count whole.
		data = append(data, make([]byte, width)...)
		for _, channels := range []uint16{1, 2} {
			src := buildRawWAV(1, channels, 48000, uint16(bits), data, false, nil)
			buf, err := audioconv.DecodeWAV(bytes.NewReader(src))
			if err != nil {
				t.Fatalf("%d-bit %d channels: DecodeWAV: %v", bits, channels, err)
			}
			got := encodeBits(t, buf, bits)
			if !bytes.Equal(got, src) {
				t.Errorf("%d-bit %d channels: round trip changed the file:\n got % x\nwant % x", bits, channels, got, src)
			}
			f := readWAVFmt(t, got)
			if int(f.bits) != bits || int(f.align) != int(channels)*width || f.byteRate != 48000*uint32(channels)*uint32(width) {
				t.Errorf("%d-bit %d channels: header %+v", bits, channels, f)
			}
		}
	}
}

func TestEncodeWAVBits16MatchesEncodeWAV(t *testing.T) {
	buf := sineBuffer(44100, 2, 440, 0.9, 1000)
	buf.Loop = &audioconv.Loop{Start: 10, End: 900}
	var want bytes.Buffer
	if err := audioconv.EncodeWAV(&want, buf); err != nil {
		t.Fatal(err)
	}
	if got := encodeBits(t, buf, 16); !bytes.Equal(got, want.Bytes()) {
		t.Error("EncodeWAVBits(16) differs from EncodeWAV")
	}
}

func TestEncodeWAVBitsPadsOddDataChunk(t *testing.T) {
	for _, bits := range []int{8, 24} {
		buf := &audioconv.Buffer{SampleRate: 8000, Channels: 1, Samples: []float64{0.25, -0.25, 0.5}, Loop: &audioconv.Loop{Start: 1, End: 3}}
		wav := encodeBits(t, buf, bits)
		f := readWAVFmt(t, wav)
		dataSize := uint32(3 * bits / 8)
		if f.dataSize != dataSize {
			t.Fatalf("%d-bit: data size %d, want %d", bits, f.dataSize, dataSize)
		}
		if int(f.riffSize) != len(wav)-8 {
			t.Errorf("%d-bit: RIFF size %d, file holds %d bytes after the RIFF header", bits, f.riffSize, len(wav)-8)
		}
		if pad := wav[44+dataSize]; pad != 0 || string(wav[45+dataSize:49+dataSize]) != "smpl" {
			t.Errorf("%d-bit: data chunk not followed by a zero pad byte and the smpl chunk: % x", bits, wav[44+dataSize:])
		}
		got, err := audioconv.DecodeWAV(bytes.NewReader(wav))
		if err != nil {
			t.Fatalf("%d-bit: DecodeWAV: %v", bits, err)
		}
		if got.Loop == nil || *got.Loop != *buf.Loop {
			t.Errorf("%d-bit: loop = %v, want %v", bits, got.Loop, *buf.Loop)
		}
		for i, s := range buf.Samples {
			if got.Samples[i] != s {
				t.Errorf("%d-bit: sample %d = %v, want %v", bits, i, got.Samples[i], s)
			}
		}
	}
}

func TestEncodeWAVBitsRejectsUnsupportedWidth(t *testing.T) {
	buf := &audioconv.Buffer{SampleRate: 8000, Channels: 1, Samples: []float64{0}}
	for _, bits := range []int{0, 4, 12, 20, 64, -16} {
		var out bytes.Buffer
		if err := audioconv.EncodeWAVBits(&out, buf, bits); err == nil {
			t.Errorf("EncodeWAVBits(%d) succeeded", bits)
		}
		if out.Len() != 0 {
			t.Errorf("EncodeWAVBits(%d) wrote %d bytes before failing", bits, out.Len())
		}
	}
}
