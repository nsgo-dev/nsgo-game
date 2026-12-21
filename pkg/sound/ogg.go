package sound

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo-game/internal/oggvorbis"
)

// DecodeOgg decodes an Ogg Vorbis file into interleaved normalized PCM in [-1, 1], keeping every channel in Vorbis order (mono; left, right; then 3 to 8 channels as OggStream.Channels lists them). Chained files decode as one when every link has the same sample rate and channel count. Use OggStream to decode a long file without holding all of it in memory.
func DecodeOgg(data []byte) (PCM, error) {
	samples, rate, channels, err := oggvorbis.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return PCM{}, fmt.Errorf("sound: decode Ogg Vorbis: %w", err)
	}
	out := make([]float64, len(samples))
	for i, v := range samples {
		out[i] = float64(v)
	}
	return PCM{Samples: out, SampleRate: rate, Channels: channels}, nil
}

// OggStream decodes an Ogg Vorbis stream as it is read, holding about a page of compressed data and a few packets of PCM at a time, so a track of any length decodes in bounded memory. It reads the headers when made and refuses data that is not Ogg Vorbis.
type OggStream struct {
	r *oggvorbis.Reader
}

// NewOggStream reads the Vorbis headers from r and returns a stream positioned at the first sample.
func NewOggStream(r io.Reader) (*OggStream, error) {
	rd, err := oggvorbis.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("sound: open Ogg Vorbis: %w", err)
	}
	return &OggStream{r: rd}, nil
}

// SampleRate returns the stream's sample rate in hertz.
func (s *OggStream) SampleRate() int { return s.r.SampleRate() }

// Channels returns the stream's channel count. Vorbis orders channels as mono; left, right; left, center, right; front left, front right, rear left, rear right; front left, center, front right, rear left, rear right; that and LFE; front left, center, front right, side left, side right, rear center, LFE; and front left, center, front right, side left, side right, rear left, rear right, LFE.
func (s *OggStream) Channels() int { return s.r.Channels() }

// Read decodes the next interleaved samples into dst, normalized to [-1, 1], and returns how many it wrote, always a whole number of frames. It returns io.EOF after the last frame, io.ErrUnexpectedEOF when the data ends inside a page, and io.ErrShortBuffer when dst cannot hold one frame.
func (s *OggStream) Read(dst []float32) (int, error) { return s.r.Read(dst) }

// isOgg reports whether src holds in-memory Ogg data.
func isOgg(data []byte) bool { return oggvorbis.IsOgg(data) }

// decodeOggToRTPCM decodes an in-memory Ogg Vorbis file into software-mixer PCM, folding more than two channels to stereo.
func decodeOggToRTPCM(data []byte) (*rtPCM, error) {
	samples, rate, channels, err := oggvorbis.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("sound: decode Ogg Vorbis: %w", err)
	}
	frames := len(samples) / channels
	if frames == 0 {
		return nil, fmt.Errorf("sound: Ogg Vorbis file holds no audio")
	}
	if channels > 2 {
		stereo := make([]float32, frames*2)
		oggvorbis.Stereo(stereo, samples, channels)
		samples, channels = stereo, 2
	}
	return &rtPCM{samples: samples, frames: frames, sampleRate: rate, channels: channels}, nil
}

// oggToWAV decodes an in-memory Ogg Vorbis file to a 16-bit PCM WAV for the platform's players, which do not all decode Vorbis, folding more than two channels to stereo. It decodes as it writes, so it holds the WAV and a few packets of PCM rather than the whole file as floats.
func oggToWAV(data []byte) ([]byte, error) {
	rd, err := oggvorbis.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("sound: decode Ogg Vorbis: %w", err)
	}
	ch := rd.Channels()
	outCh := min(ch, 2)
	out := make([]byte, wavHeaderSize, wavHeaderSize+len(data)*8)
	chunk := make([]float32, 4096*ch)
	stereo := make([]float32, 4096*2)
	for {
		n, err := rd.Read(chunk)
		samples := chunk[:n]
		if ch > 2 {
			samples = stereo[:oggvorbis.Stereo(stereo, samples, ch)]
		}
		for _, v := range samples {
			out = binary.LittleEndian.AppendUint16(out, uint16(floatToPCM16(float64(v))))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("sound: decode Ogg Vorbis: %w", err)
		}
	}
	if err := putWAVHeader(out, len(out)-wavHeaderSize, rd.SampleRate(), outCh); err != nil {
		return nil, err
	}
	return out, nil
}
