package audioconv

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/nsgo-dev/nsgo-game/internal/oggvorbis"
)

// ReadFile reads and decodes a WAV or Ogg Vorbis file from disk, telling them apart by content as Decode does.
func ReadFile(path string) (*Buffer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Decode(f)
}

// Decode reads a WAV or Ogg Vorbis stream, telling them apart by its first bytes, and decodes it as DecodeWAV or DecodeOgg does.
func Decode(r io.Reader) (*Buffer, error) {
	br := bufio.NewReader(r)
	head, err := br.Peek(4)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if oggvorbis.IsOgg(head) {
		return DecodeOgg(br)
	}
	return DecodeWAV(br)
}

// DecodeOgg reads an Ogg Vorbis stream into a Buffer. Mono and stereo keep their channels; Vorbis layouts of three to eight channels fold down to stereo, centers and surrounds at -3 dB and the LFE dropped, scaled so the fold cannot clip. A chained file decodes as one when every link has the same sample rate and channel count. A stream that ends inside a page is an error rather than shorter audio.
func DecodeOgg(r io.Reader) (*Buffer, error) {
	rd, err := oggvorbis.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("audioconv: decode Ogg Vorbis: %w", err)
	}
	ch := rd.Channels()
	out := &Buffer{SampleRate: rd.SampleRate(), Channels: min(ch, 2)}
	chunk := make([]float32, 4096*ch)
	var stereo []float32
	if ch > 2 {
		stereo = make([]float32, 4096*2)
	}
	for {
		n, err := rd.Read(chunk)
		samples := chunk[:n]
		if ch > 2 {
			samples = stereo[:oggvorbis.Stereo(stereo, samples, ch)]
		}
		for _, v := range samples {
			out.Samples = append(out.Samples, float64(v))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("audioconv: decode Ogg Vorbis: %w", err)
		}
	}
	if err := out.Validate(); err != nil {
		return nil, err
	}
	return out, nil
}
