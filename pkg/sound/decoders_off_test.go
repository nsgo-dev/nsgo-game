//go:build nsgo_noflac && nsgo_noopus && nsgo_novorbis

package sound_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// TestLeftOutDecodersFallBackToThePlatform checks that a build without the FLAC, Ogg Opus and Ogg Vorbis decoders hands those sources to the platform decoder unchanged, on every path that would have decoded them.
func TestLeftOutDecodersFallBackToThePlatform(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		decode     func([]byte) (sound.PCM, error)
	}{
		{"flac", "fLaC\x00\x00\x00\x22", sound.DecodeFLAC},
		{"opus", "OggS\x00\x02" + strings.Repeat("\x00", 20) + "\x01\x13OpusHead", sound.DecodeOpus},
		{"vorbis", "OggS\x00\x02" + strings.Repeat("\x00", 20) + "\x01\x1e\x01vorbis", sound.DecodeOgg},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := audio.Source{Data: []byte(tc.data)}
			_, streamErr := sound.OpenStream(strings.NewReader(tc.data))
			_, decodeErr := tc.decode(src.Data)
			for _, err := range []error{streamErr, decodeErr} {
				if !errors.Is(err, sound.ErrUnsupportedFormat) || !errors.Is(err, audio.NotSupported) {
					t.Fatalf("err = %v, want one wrapping ErrUnsupportedFormat and audio.NotSupported", err)
				}
			}

			app, mixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: 48000, Channels: 2})
			app.AudioDurations = map[string]time.Duration{tc.data: time.Second}
			var fx *sound.Effect
			var loadErr error
			mixer.LoadEffect(src, "sfx", 1, func(e *sound.Effect, err error) { fx, loadErr = e, err })
			app.Settle()
			if fx == nil || loadErr != nil {
				t.Fatalf("LoadEffect = %v, %v", fx, loadErr)
			}
			if len(app.Sounds) != 1 || string(app.Sounds[0].Source.Data) != tc.data {
				t.Fatalf("the platform decoded %d sounds, want the source unchanged", len(app.Sounds))
			}

			mixer.Music("music").Play(src, 0)
			app.Settle()
			if len(app.Players) != 1 || string(app.Players[0].Source.Data) != tc.data {
				t.Fatalf("the platform opened %d players, want the source unchanged", len(app.Players))
			}
		})

		t.Run(tc.name+"/interactive", func(t *testing.T) {
			h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{tc.data: time.Second})
			if err := h.mixer.EnableSoftwareOutput(sound.SoftwareOutputOptions{
				OpenOutput: func(*core.Scope, audio.OutputConfig) (sound.PCMOutput, error) { return noopPCMOutput{}, nil },
			}); err != nil {
				t.Fatal(err)
			}
			im := h.mixer.InteractiveWith("music", sound.MusicPiece{
				Name: "piece", BPM: 120, BeatsPerBar: 4,
				Clips: []sound.MusicClip{{Name: "a", Source: "a", Loop: true}},
			}, sound.InteractiveOptions{ResolveSource: func(string) audio.Source { return audio.Source{Data: []byte(tc.data)} }})
			defer im.Close()
			if err := im.Play("a"); err != nil {
				t.Fatal(err)
			}
			h.app.Settle()
			// A clip the package cannot decode is loaded as a Sound, which starts on the beat; only a clip taken for a stream skips that.
			if len(h.app.Sounds) != 1 || string(h.app.Sounds[0].Source.Data) != tc.data {
				t.Fatalf("the platform decoded %d sounds, want the clip's source unchanged", len(h.app.Sounds))
			}
		})
	}
}
