package animclip_test

import (
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func mustClip(t *testing.T, src string) *resource.Animation {
	t.Helper()
	clip, err := resource.ParseAs[*resource.Animation]([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return clip
}

// A nested clip that runs past its parent's end keeps playing, and Done waits for it.
func TestNestedClipOutlivesParentAndHoldsDone(t *testing.T) {
	parent := mustClip(t, `type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
clips:
  - {time: 0.9, target: embers, clip: anims/burst.animation.yaml}
`)
	burst := mustClip(t, `type: animation
version: 1
length: 0.5
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 0.5, value: 50}
`)
	values := map[string]float64{}
	bind := func(target string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { values[target] = v }, nil
	}
	p, err := animclip.NewPlayer(parent, nil, bind)
	if err != nil {
		t.Fatal(err)
	}
	p.WithClips(animclip.ClipMap{"anims/burst.animation.yaml": burst})
	p.Play()

	p.Update(1200 * time.Millisecond)
	if got := values["embers"]; !(math.Abs(got-30) <= 1e-6) {
		t.Fatalf("embers x past parent end = %v, want 30 (0.3s into burst)", got)
	}
	if p.Done() {
		t.Fatal("Done = true while the nested clip is still playing")
	}

	p.Update(100 * time.Millisecond)
	if got := values["embers"]; !(math.Abs(got-40) <= 1e-6) {
		t.Fatalf("embers x after a further step = %v, want 40", got)
	}
	if p.Done() {
		t.Fatal("Done = true while the nested clip is still playing")
	}

	p.Update(200 * time.Millisecond)
	if got := values["embers"]; !(math.Abs(got-50) <= 1e-6) {
		t.Fatalf("embers x at burst end = %v, want 50", got)
	}
	if !p.Done() {
		t.Fatal("Done = false after the parent and its nested clip ended")
	}
}

// A looping parent whose nested key starts a looping clip keeps one sub-player per key, replacing it each cycle, rather than piling up a new one every pass.
func TestLoopingNestedClipReplacedPerKey(t *testing.T) {
	parent := mustClip(t, `type: animation
version: 1
length: 0.2
loop: true
clips:
  - {time: 0.05, target: sparkle, clip: anims/sparkle.animation.yaml}
`)
	sparkle := mustClip(t, `type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
`)
	writes := 0
	bind := func(target string, _ animclip.Property) (func(float64), error) {
		return func(float64) {
			if target == "sparkle" {
				writes++
			}
		}, nil
	}
	p, err := animclip.NewPlayer(parent, nil, bind)
	if err != nil {
		t.Fatal(err)
	}
	p.WithClips(animclip.ClipMap{"anims/sparkle.animation.yaml": sparkle})
	p.Play()

	// Settle into the first cycle, then count one step's writes.
	p.Update(100 * time.Millisecond)
	writes = 0
	p.Update(10 * time.Millisecond)
	first := writes
	if first == 0 {
		t.Fatal("nested looping clip wrote nothing")
	}

	// Run a hundred parent cycles; a step in the middle of a cycle must still write as often as in the first.
	for range 100 {
		p.Update(200 * time.Millisecond)
	}
	writes = 0
	p.Update(10 * time.Millisecond)
	if writes != first {
		t.Fatalf("one step writes %d after 100 cycles, want %d as in the first cycle (sub-players piled up)", writes, first)
	}
}

// A looping nested clip does not hold a non-looping parent's Done.
func TestLoopingNestedClipDoesNotHoldDone(t *testing.T) {
	parent := mustClip(t, `type: animation
version: 1
length: 0.5
clips:
  - {time: 0.1, clip: anims/idle.animation.yaml}
`)
	idle := mustClip(t, `type: animation
version: 1
length: 1
loop: true
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 1}
`)
	p, err := animclip.NewPlayer(parent, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithClips(animclip.ClipMap{"anims/idle.animation.yaml": idle})
	p.Play()
	p.Update(600 * time.Millisecond)
	if !p.Done() {
		t.Fatal("Done = false: a looping nested clip held its parent's Done")
	}
}

// Sound keys whose sound picks a pitch play the variant's one loaded effect at that pitch as the voice's rate, so repeated triggers load the sound once, and Close lets it go.
func TestPitchedSoundKeysLoadOnceAndCloseReleases(t *testing.T) {
	wav, err := sound.EncodeWAV([]float64{0, 0.25, -0.25, 0}, 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"sounds/step.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
pitch: [0.9, 1.1]
variants:
  - {source: sfx/step.wav}
`)},
		"sfx/step.wav": &fstest.MapFile{Data: wav},
	}
	clip := mustClip(t, `type: animation
version: 1
length: 0.2
loop: true
sounds:
  - {time: 0.05, sound: sounds/step.sound.yaml}
  - {time: 0.1, sound: sounds/step.sound.yaml}
`)

	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "test.animclip.pitch")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{string(wav): 10 * time.Millisecond}
	})

	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithMixer(mixer).WithSoundFS(fsys)
	p.Play()
	// Both keys fire in one step, before the first load has ended.
	app.Post(func() { p.Update(150 * time.Millisecond) })
	app.Settle()
	for range 5 {
		app.Post(func() { p.Update(200 * time.Millisecond) })
		app.Settle()
	}

	if len(app.Sounds) != 1 {
		t.Fatalf("loaded %d sounds, want 1 reused for every pitch", len(app.Sounds))
	}
	plays := app.Sounds[0].Plays
	if len(plays) != 12 {
		t.Fatalf("played %d times, want 12", len(plays))
	}
	for i, v := range plays {
		if !(v.Rate >= 0.9-1e-6) || !(v.Rate <= 1.1+1e-6) {
			t.Fatalf("play %d rate = %v, want within the sound's pitch range [0.9, 1.1]", i, v.Rate)
		}
	}

	app.Post(p.Close)
	app.Settle()
	if !app.Sounds[0].Unloaded {
		t.Fatal("Close left the loaded sound in memory")
	}
}

// A sound key whose *.sound.yaml carries a caption reports it to the mixer's caption handler on every play, including plays queued while the variant loads and offset plays of a trimmed copy; a sound without one reports nothing.
func TestSoundKeysCaptionFromSoundResource(t *testing.T) {
	samples := []float64{0, 0.25, -0.25, 0, 0, 0.25, -0.25, 0}
	wav, err := sound.EncodeWAV(samples, 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	trimmed, err := sound.EncodeWAV(samples[4:], 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"sounds/step.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
variants:
  - {source: sfx/step.wav}
caption: {key: caption.footstep, kind: important, minInterval: 250ms}
`)},
		"sounds/hum.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
variants:
  - {source: sfx/step.wav}
`)},
		"sfx/step.wav": &fstest.MapFile{Data: wav},
	}
	clip := mustClip(t, `type: animation
version: 1
length: 0.5
sounds:
  - {time: 0.05, sound: sounds/step.sound.yaml}
  - {time: 0.1, sound: sounds/hum.sound.yaml}
  - {time: 0.3, sound: sounds/step.sound.yaml}
  - {time: 0.4, sound: sounds/step.sound.yaml, offset: 0.0005}
`)

	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "test.animclip.caption")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{string(wav): 10 * time.Millisecond, string(trimmed): 5 * time.Millisecond}
	})
	var events []sound.CaptionEvent
	mixer.SetCaptionHandler(func(ev sound.CaptionEvent) { events = append(events, ev) })

	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithMixer(mixer).WithSoundFS(fsys)
	p.Play()
	// The first step crosses the first two keys before either load ends.
	app.Post(func() { p.Update(150 * time.Millisecond) })
	app.Settle()
	app.Post(func() { p.Update(200 * time.Millisecond) })
	app.Settle()
	// The offset key plays a trimmed copy loaded separately from the variant's full effect.
	app.Post(func() { p.Update(100 * time.Millisecond) })
	app.Settle()

	plays := 0
	for _, s := range app.Sounds {
		plays += len(s.Plays)
	}
	if plays != 4 {
		t.Fatalf("played %d times, want 4", plays)
	}
	want := sound.Caption{Key: "caption.footstep", Kind: sound.CaptionImportant, MinInterval: 250 * time.Millisecond}
	if len(events) != 3 {
		t.Fatalf("caption events = %+v, want 3 for the captioned sound only", events)
	}
	for i, ev := range events {
		if ev.Caption != want {
			t.Fatalf("caption event %d = %+v, want %+v", i, ev.Caption, want)
		}
	}
	app.Post(p.Close)
	app.Settle()
}
