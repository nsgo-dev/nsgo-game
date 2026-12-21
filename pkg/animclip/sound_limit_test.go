package animclip_test

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// A sound file's limit caps the voices of all its variants together when sound keys play it, as resource.Sound.NewCue builds the cue.
func TestSoundKeysLimitTheWholeSound(t *testing.T) {
	wavs := make([][]byte, 3)
	for i := range wavs {
		w, err := sound.EncodeWAV([]float64{0, 0.1 * float64(i+1), 0}, 8000, 1)
		if err != nil {
			t.Fatal(err)
		}
		wavs[i] = w
	}
	fsys := fstest.MapFS{
		"sounds/hit.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
limit: 2
mode: sequential
variants:
  - {source: sfx/hit1.wav}
  - {source: sfx/hit2.wav}
  - {source: sfx/hit3.wav}
`)},
		"sfx/hit1.wav": &fstest.MapFile{Data: wavs[0]},
		"sfx/hit2.wav": &fstest.MapFile{Data: wavs[1]},
		"sfx/hit3.wav": &fstest.MapFile{Data: wavs[2]},
	}
	clip := mustClip(t, `type: animation
version: 1
length: 1
sounds:
  - {time: 0.1, sound: sounds/hit.sound.yaml}
  - {time: 0.2, sound: sounds/hit.sound.yaml}
  - {time: 0.3, sound: sounds/hit.sound.yaml}
  - {time: 0.4, sound: sounds/hit.sound.yaml}
  - {time: 0.5, sound: sounds/hit.sound.yaml}
  - {time: 0.6, sound: sounds/hit.sound.yaml}
`)

	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "test.animclip.soundlimit")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{}
		for _, w := range wavs {
			a.AudioDurations[string(w)] = 2 * time.Second
		}
	})

	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithMixer(mixer).WithSoundFS(fsys)
	p.Play()
	for step := range 8 {
		app.Post(func() { p.Update(100 * time.Millisecond) })
		app.Settle()
		live := 0
		for _, s := range app.Sounds {
			for _, pb := range s.Playbacks {
				if !pb.Ended {
					live++
				}
			}
		}
		if live > 2 {
			t.Fatalf("after step %d, %d voices of the sound play, want at most 2", step, live)
		}
	}
	plays := 0
	for _, s := range app.Sounds {
		plays += len(s.Plays)
	}
	if len(app.Sounds) != 3 || plays != 6 {
		t.Fatalf("loaded %d sounds with %d plays, want 3 sounds and 6 plays", len(app.Sounds), plays)
	}
	app.Post(p.Close)
	app.Settle()
}
