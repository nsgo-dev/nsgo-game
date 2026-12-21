package resource_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const footsteps = `type: sound
version: 1
bus: footsteps
limit: 4
mode: random
pitch: [0.9, 1.1]
volume: [0.5, 0.75]
variants:
  - {source: sfx/step1.wav, weight: 3}
  - {source: sfx/step2.wav}
  - {source: sfx/step3.wav}
  - {source: sfx/step4.wav}
caption:
  key: sfx.step
`

func parseSound(t *testing.T, src string) *resource.Sound {
	t.Helper()
	s, err := resource.ParseAs[*resource.Sound]([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pickSequence(cue *sound.Cue, n int) []int {
	seq := make([]int, n)
	for i := range seq {
		seq[i] = cue.Pick().Index
	}
	return seq
}

func TestSoundCueOptionsMapsTheFile(t *testing.T) {
	s := parseSound(t, footsteps)
	opts := s.CueOptions()
	if len(opts.Clips) != 4 || opts.Clips[0].Name != "sfx/step1.wav" || opts.Clips[3].Name != "sfx/step4.wav" {
		t.Fatalf("clips = %+v, want one per variant named by source", opts.Clips)
	}
	if !slices.Equal(opts.Weights, []float64{3, 1, 1, 1}) {
		t.Fatalf("weights = %v, want [3 1 1 1]", opts.Weights)
	}
	if opts.PitchMin != float64(float32(0.9)) || opts.PitchMax != float64(float32(1.1)) || opts.VolumeMin != 0.5 || opts.VolumeMax != 0.75 {
		t.Fatalf("ranges = pitch [%v, %v] volume [%v, %v]", opts.PitchMin, opts.PitchMax, opts.VolumeMin, opts.VolumeMax)
	}
	if opts.Limit != 4 || !opts.AllowRepeat || opts.Sequential || opts.Caption.Key != "sfx.step" || opts.Caption.Kind != sound.CaptionSFX {
		t.Fatalf("options = %+v", opts)
	}
	if s.BusName() != "footsteps" {
		t.Fatalf("BusName = %q", s.BusName())
	}

	plain := parseSound(t, "type: sound\nversion: 1\nvariants:\n  - {source: a.wav}\n  - {source: b.wav}\n")
	popts := plain.CueOptions()
	if popts.Weights != nil || popts.AllowRepeat || popts.Sequential || popts.Limit != 0 || popts.Caption.Key != "" {
		t.Fatalf("defaults = %+v, want unweighted randomNoRepeat with no limit", popts)
	}
	if plain.BusName() != resource.DefaultSoundBus {
		t.Fatalf("BusName = %q, want %q", plain.BusName(), resource.DefaultSoundBus)
	}

	seq := parseSound(t, "type: sound\nversion: 1\nmode: sequential\nvariants:\n  - {source: a.wav}\n  - {source: b.wav}\n  - {source: c.wav}\n")
	if got := pickSequence(seq.NewCue(0), 5); !slices.Equal(got, []int{0, 1, 2, 0, 1}) {
		t.Fatalf("sequential picks = %v, want [0 1 2 0 1]", got)
	}
}

func TestSoundCueSeeds(t *testing.T) {
	s := parseSound(t, footsteps)
	// Without a seed, each cue plays a sequence of its own.
	a, b := pickSequence(s.NewCue(0), 64), pickSequence(s.NewCue(0), 64)
	if slices.Equal(a, b) {
		t.Fatalf("two unseeded cues picked the same sequence %v", a)
	}
	if s.CueSeed(0) == 0 {
		t.Fatal("CueSeed(0) = 0, want a random non-zero seed")
	}
	// A caller's seed reproduces the sequence.
	if a, b := pickSequence(s.NewCue(42), 64), pickSequence(s.NewCue(42), 64); !slices.Equal(a, b) {
		t.Fatalf("seed 42 sequences differ: %v and %v", a, b)
	}

	// The file's seed reproduces it too, and round-trips; a caller's seed overrides it.
	seeded := parseSound(t, strings.Replace(footsteps, "mode: random\n", "mode: random\nseed: 7\n", 1))
	if seeded.Seed != 7 || seeded.CueSeed(0) != 7 || seeded.CueSeed(9) != 9 {
		t.Fatalf("Seed = %d, CueSeed(0) = %d, CueSeed(9) = %d", seeded.Seed, seeded.CueSeed(0), seeded.CueSeed(9))
	}
	if a, b := pickSequence(seeded.NewCue(0), 64), pickSequence(seeded.NewCue(0), 64); !slices.Equal(a, b) {
		t.Fatalf("file seed sequences differ: %v and %v", a, b)
	}
	out, err := resource.Encode(seeded)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\nseed: 7\n") {
		t.Fatalf("encoded sound lost its seed:\n%s", out)
	}
}

// A file with 4 variants and limit: 4 plays at most 4 voices at once, through the one call that loads it.
func TestSoundLoadCueLimitsTheWholeSound(t *testing.T) {
	s := parseSound(t, footsteps)
	var (
		cue     *sound.Cue
		loadErr error
		opened  []string
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer := sound.NewMixer(cx, "resource.soundcue")
		s.LoadCue(mixer, func(source string) audio.Source {
			opened = append(opened, source)
			return audio.Source{URI: source}
		}, 0, func(c *sound.Cue, err error) {
			cue, loadErr = c, err
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{}
		for _, v := range s.Variants {
			a.AudioDurations[v.Source] = time.Second
		}
	})
	app.Settle()
	if loadErr != nil || cue == nil {
		t.Fatalf("LoadCue = %v, %v", cue, loadErr)
	}
	if !slices.Equal(opened, []string{"sfx/step1.wav", "sfx/step2.wav", "sfx/step3.wav", "sfx/step4.wav"}) {
		t.Fatalf("opened %v", opened)
	}
	if cue.Limit() != 4 || cue.Len() != 4 {
		t.Fatalf("cue Limit = %d Len = %d, want 4 and 4", cue.Limit(), cue.Len())
	}
	for i := range 32 {
		if _, ok := cue.Play(); !ok {
			t.Fatalf("play %d did not play", i)
		}
		app.Settle()
		live := 0
		for _, snd := range app.Sounds {
			for _, p := range snd.Playbacks {
				if !p.Ended {
					live++
				}
			}
		}
		if live > 4 {
			t.Fatalf("after play %d, %d voices play, want at most 4", i, live)
		}
	}

	cue.Close()
	app.Settle()
	for _, snd := range app.Sounds {
		if !snd.Unloaded {
			t.Fatalf("%s still loaded after Close", snd.Source.URI)
		}
	}
}

func TestSoundLoadCueReportsAFailedVariant(t *testing.T) {
	s := parseSound(t, footsteps)
	var (
		cue   *sound.Cue
		err   error
		calls int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer := sound.NewMixer(cx, "resource.soundcue.fail")
		s.LoadCue(mixer, func(source string) audio.Source { return audio.Source{URI: source} }, 0, func(c *sound.Cue, e error) {
			cue, err = c, e
			calls++
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		// step3.wav is missing, so the platform fails to decode it.
		a.AudioDurations = map[string]time.Duration{
			"sfx/step1.wav": time.Second,
			"sfx/step2.wav": time.Second,
			"sfx/step4.wav": time.Second,
		}
	})
	app.Settle()
	if calls != 1 || cue != nil || err == nil {
		t.Fatalf("done called %d times with %v, %v; want once with an error", calls, cue, err)
	}
	if !strings.Contains(err.Error(), "variant 2 (sfx/step3.wav)") || !errors.Is(err, audio.Decode) {
		t.Fatalf("err = %v, want it to name variant 2 and wrap audio.Decode", err)
	}
	for _, snd := range app.Sounds {
		if !snd.Unloaded {
			t.Fatalf("%s left loaded after the cue failed to load", snd.Source.URI)
		}
	}
}
