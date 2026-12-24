package audioconv_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

func TestDecodeOgg(t *testing.T) {
	data, err := os.ReadFile("testdata/chime.ogg")
	if err != nil {
		t.Fatal(err)
	}
	buf, err := audioconv.DecodeOgg(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if buf.SampleRate != 22050 || buf.Channels != 2 || buf.Frames() != 6615 {
		t.Fatalf("DecodeOgg = %d Hz, %d channels, %d frames; want 22050 Hz stereo, 6615 frames", buf.SampleRate, buf.Channels, buf.Frames())
	}
	if peak := buf.Peak(); !(peak >= 0.1) || !(peak <= 1) {
		t.Fatalf("peak %v, want an audible chime within [-1, 1]", peak)
	}

	sniffed, err := audioconv.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sniffed.Samples, buf.Samples) {
		t.Fatal("Decode of Ogg data differs from DecodeOgg")
	}

	if _, err := audioconv.DecodeOgg(bytes.NewReader(data[:len(data)/2])); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("DecodeOgg of a cut file = %v, want io.ErrUnexpectedEOF", err)
	}
	if _, err := audioconv.DecodeOgg(bytes.NewReader([]byte("RIFF"))); err == nil {
		t.Fatal("DecodeOgg accepted data that is not Ogg")
	}
}

func TestDecodeSniffsWAV(t *testing.T) {
	var wav bytes.Buffer
	want := sineBuffer(8000, 1, 440, 0.5, 400)
	if err := audioconv.EncodeWAV(&wav, want); err != nil {
		t.Fatal(err)
	}
	got, err := audioconv.Decode(bytes.NewReader(wav.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got.SampleRate != 8000 || got.Channels != 1 || got.Frames() != 400 {
		t.Fatalf("Decode of WAV = %d Hz, %d channels, %d frames", got.SampleRate, got.Channels, got.Frames())
	}
	if _, err := audioconv.Decode(bytes.NewReader(nil)); err == nil {
		t.Fatal("Decode accepted empty input")
	}
}

func TestConvertFileReadsOgg(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "chime.wav")
	if err := audioconv.ConvertFile(context.Background(), "testdata/chime.ogg", outPath, audioconv.FormatWAV, audioconv.Options{SampleRate: 11025, Channels: 1}); err != nil {
		t.Fatal(err)
	}
	got, err := audioconv.ReadWAVFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.SampleRate != 11025 || got.Channels != 1 {
		t.Fatalf("converted WAV is %d Hz, %d channels; want 11025 Hz mono", got.SampleRate, got.Channels)
	}
	if frames := got.Frames(); frames < 3300 || frames > 3315 {
		t.Fatalf("converted WAV holds %d frames, want about 0.3 s at 11025 Hz", frames)
	}
	if !(got.Peak() >= 0.05) {
		t.Fatalf("converted WAV peak %v, want audible", got.Peak())
	}
}

func FuzzDecodeOgg(f *testing.F) {
	data, err := os.ReadFile("testdata/chime.ogg")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add(data[:len(data)/3])
	f.Fuzz(func(t *testing.T, in []byte) {
		buf, err := audioconv.DecodeOgg(bytes.NewReader(in))
		if err != nil {
			return
		}
		if err := buf.Validate(); err != nil {
			t.Fatalf("DecodeOgg returned an invalid buffer: %v", err)
		}
	})
}
