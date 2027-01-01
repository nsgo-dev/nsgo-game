//go:build !nsgo_novorbis

package sound_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

func TestDecodeOgg(t *testing.T) {
	data, err := os.ReadFile("testdata/chime.ogg")
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := sound.DecodeOgg(data)
	if err != nil {
		t.Fatal(err)
	}
	if pcm.SampleRate != 22050 || pcm.Channels != 2 {
		t.Fatalf("DecodeOgg = %d Hz %d channels, want 22050 Hz stereo", pcm.SampleRate, pcm.Channels)
	}
	// The fixture is 0.3 s long.
	if frames := len(pcm.Samples) / pcm.Channels; frames != 6615 {
		t.Fatalf("DecodeOgg decoded %d frames, want 6615", frames)
	}
	var peak float64
	for _, v := range pcm.Samples {
		if !(v >= -1) || !(v <= 1) {
			t.Fatalf("sample %v outside [-1, 1]", v)
		}
		peak = max(peak, v, -v)
	}
	if !(peak >= 0.1) {
		t.Fatalf("peak %v, want an audible chime", peak)
	}

	if _, err := sound.DecodeOgg([]byte("RIFF....WAVE")); err == nil {
		t.Fatal("DecodeOgg accepted WAV data")
	}
	if _, err := sound.DecodeOgg(data[:len(data)/2]); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("DecodeOgg of a cut file = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestOggStreamMatchesDecodeOgg(t *testing.T) {
	data, err := os.ReadFile("testdata/music.ogg")
	if err != nil {
		t.Fatal(err)
	}
	want, err := sound.DecodeOgg(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := sound.NewOggStream(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if s.SampleRate() != want.SampleRate || s.Channels() != want.Channels {
		t.Fatalf("stream format %d Hz %d channels, want %d Hz %d channels", s.SampleRate(), s.Channels(), want.SampleRate, want.Channels)
	}
	if n, err := s.Read(make([]float32, 1)); n != 0 || !errors.Is(err, io.ErrShortBuffer) {
		t.Fatalf("Read into half a frame = %d, %v, want io.ErrShortBuffer", n, err)
	}
	// An odd buffer length reads whole frames only.
	dst := make([]float32, 777)
	var got []float32
	for {
		n, err := s.Read(dst)
		if n%2 != 0 {
			t.Fatalf("Read returned %d samples, not whole stereo frames", n)
		}
		got = append(got, dst[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != len(want.Samples) {
		t.Fatalf("stream read %d samples, DecodeOgg %d", len(got), len(want.Samples))
	}
	for i, v := range got {
		if float64(v) != want.Samples[i] {
			t.Fatalf("sample %d = %v, DecodeOgg %v", i, v, want.Samples[i])
		}
	}

	if _, err := sound.NewOggStream(bytes.NewReader([]byte("not ogg"))); err == nil {
		t.Fatal("NewOggStream accepted data that is not Ogg")
	}
}

func TestRealtimeMixerLoadEffectDecodesOgg(t *testing.T) {
	data, err := os.ReadFile("testdata/chime.ogg")
	if err != nil {
		t.Fatal(err)
	}
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: 22050, Channels: 2})
	var fx *sound.Effect
	var loadErr error
	mixer.LoadEffect(audio.Source{Data: data}, "sfx", 2, func(e *sound.Effect, err error) {
		fx, loadErr = e, err
	})
	if loadErr != nil || fx == nil {
		t.Fatalf("LoadEffect = %v, %v", fx, loadErr)
	}
	if !fx.Play(audio.Voice{Volume: 1}) {
		t.Fatal("Ogg effect did not play")
	}
	if rms := rmsFloat32(renderBlocks(out, 8, 256, 2)); !(rms > 0.01) {
		t.Fatalf("Ogg effect rendered RMS %v, want audible", rms)
	}
}

func TestPlatformMusicPlaysOggAsWAV(t *testing.T) {
	data, err := os.ReadFile("testdata/chime.ogg")
	if err != nil {
		t.Fatal(err)
	}
	m := startMixed(t)
	m.music.Play(audio.Source{URI: "chime.ogg", Data: data}, 0)
	m.app.Settle()
	if len(m.app.Players) != 1 {
		t.Fatalf("%d players, want 1", len(m.app.Players))
	}
	src := m.app.Players[0].Source
	if src.URI != "chime.ogg" {
		t.Fatalf("player URI = %q, want chime.ogg", src.URI)
	}
	// Not every platform player decodes Vorbis, so the mixer hands it the decoded audio as WAV.
	_, rate, channels, err := sound.DecodeWAV(src.Data)
	if err != nil || rate != 22050 || channels != 2 {
		t.Fatalf("player data decodes as WAV %d Hz %d channels, %v; want 22050 Hz stereo", rate, channels, err)
	}
}
