package sound_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// kilnLikeBlend is an engine loop set laid out as kiln enginesound lays one out: per load, loops at RPM steps whose neighbours crossfade over the middle half of their pitch interval, played at rate rpm/loop rpm.
func kilnLikeBlend() sound.Blend {
	set := func(load string) sound.BlendSet {
		return sound.BlendSet{Name: load, Layers: []sound.BlendLayer{
			{Source: "engine/" + load + "-1000.wav", Value: 1000, Range: []float32{800, 1958}, FadeOut: 1958 - 1251},
			{Source: "engine/" + load + "-2449.wav", Value: 2449.49, Range: []float32{1251, 4796}, FadeIn: 1958 - 1251, FadeOut: 4796 - 3064.4},
			{Source: "engine/" + load + "-6000.wav", Value: 6000, Range: []float32{3064.4, 6000}, FadeIn: 4796 - 3064.4},
		}}
	}
	return sound.Blend{Name: "v8", Parameter: "rpm", CrossfadeParameter: "throttle", Pitch: true, Sets: []sound.BlendSet{set("off"), set("on")}}
}

func blendDurations(b sound.Blend) map[string]time.Duration {
	d := map[string]time.Duration{}
	for _, s := range b.Sets {
		for _, l := range s.Layers {
			d["asset:"+l.Source] = 2 * time.Second
		}
	}
	return d
}

// blendPlayback returns the one playback of the layer whose source is path.
func blendPlayback(t *testing.T, h *interactiveHarness, path string) *nsgotest.AudioPlayback {
	t.Helper()
	s := findSound(t, h.app, "asset:"+path)
	if len(s.Playbacks) != 1 {
		t.Fatalf("%s has %d playbacks, want 1", path, len(s.Playbacks))
	}
	return s.Playbacks[0]
}

func TestBlendStartsEveryLayerLoopingInLockstep(t *testing.T) {
	def := kilnLikeBlend()
	h := startInteractiveHarness(t, playsScheduledAudio, blendDurations(def))
	bc, err := h.mixer.Blend("engine", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bc.Play(0)
	if !bc.Playing() {
		t.Fatal("Playing = false right after Play while the layers load")
	}
	h.app.Settle()

	var start time.Time
	for i, s := range def.Sets {
		for _, l := range s.Layers {
			snd := findSound(t, h.app, "asset:"+l.Source)
			if len(snd.Plays) != 1 || !snd.Plays[0].Loop {
				t.Fatalf("%s plays = %+v, want one looping play", l.Source, snd.Plays)
			}
			if i == 0 && start.IsZero() {
				start = snd.Plays[0].StartAt
			}
			if start.IsZero() || !snd.Plays[0].StartAt.Equal(start) {
				t.Fatalf("%s starts at %v, want every layer at the same scheduled time %v", l.Source, snd.Plays[0].StartAt, start)
			}
		}
	}
	// The parameter starts at the lowest RPM any layer plays (800) and the crossfade at 0: only the off-load idle loop is heard, slowed to 800/1000.
	if bc.Parameter() != 800 || bc.Crossfade() != 0 {
		t.Fatalf("Parameter, Crossfade = %v, %v, want 800, 0", bc.Parameter(), bc.Crossfade())
	}
	if pb := blendPlayback(t, h, "engine/off-1000.wav"); !near(pb.Volume, 1) || !near(pb.Rate, 0.8) {
		t.Fatalf("off-1000 volume, rate = %v, %v, want 1, 0.8", pb.Volume, pb.Rate)
	}
	for _, p := range []string{"engine/off-2449.wav", "engine/off-6000.wav", "engine/on-1000.wav"} {
		if pb := blendPlayback(t, h, p); pb.Volume != 0 || pb.Ended {
			t.Fatalf("%s volume = %v, ended = %v, want playing silent", p, pb.Volume, pb.Ended)
		}
	}
}

func TestBlendSetParameterCrossfadesNeighboursAndPitchesByRPM(t *testing.T) {
	def := kilnLikeBlend()
	h := startInteractiveHarness(t, playsScheduledAudio, blendDurations(def))
	bc, err := h.mixer.Blend("engine", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bc.Play(0)
	h.app.Settle()

	// Halfway through the 1251..1958 crossfade, the equal-power curve gives both neighbours sin(π/4), and each plays at rpm over its own loop's.
	mid := float32(1251+1958) / 2
	bc.SetParameter(mid)
	h.app.Settle()
	bc.SetCrossfade(1)
	h.app.Settle()
	low, high := blendPlayback(t, h, "engine/on-1000.wav"), blendPlayback(t, h, "engine/on-2449.wav")
	want := float32(math.Sqrt2 / 2)
	if !near(low.Volume, want) || !near(high.Volume, want) {
		t.Fatalf("crossfade midpoint volumes = %v, %v, want %v each", low.Volume, high.Volume, want)
	}
	if !near(low.Rate, mid/1000) || !near(high.Rate, mid/2449.49) {
		t.Fatalf("rates = %v, %v, want %v, %v", low.Rate, high.Rate, mid/1000, mid/2449.49)
	}
	if v := blendPlayback(t, h, "engine/off-1000.wav").Volume; v != 0 {
		t.Fatalf("off-load loop volume at full throttle = %v, want 0", v)
	}

	// Half throttle splits every layer's gain between the loads with the same curve.
	bc.SetCrossfade(0.5)
	h.app.Settle()
	if on, off := blendPlayback(t, h, "engine/on-1000.wav").Volume, blendPlayback(t, h, "engine/off-1000.wav").Volume; !near(on, want*want) || !near(off, want*want) {
		t.Fatalf("half throttle volumes on, off = %v, %v, want %v each", on, off, want*want)
	}

	// Above every range the parameter is held to the top, where the 6000 RPM loop plays alone at rate 1; the 1000 RPM loop's rate stays within what audio.Playback accepts.
	bc.SetParameter(9000)
	h.app.Settle()
	if bc.Parameter() != 6000 {
		t.Fatalf("Parameter = %v, want 6000", bc.Parameter())
	}
	if top := blendPlayback(t, h, "engine/on-6000.wav"); !near(top.Volume, want) || !near(top.Rate, 1) {
		t.Fatalf("top loop volume, rate = %v, %v, want %v, 1", top.Volume, top.Rate, want)
	}
	if r := bc.LayerRate(1, 0); r != sound.BlendMaxRate {
		t.Fatalf("idle loop rate at 6000 RPM = %v, want %v", r, sound.BlendMaxRate)
	}
	bc.SetParameter(float32(math.NaN()))
	h.app.Settle()
	if bc.Parameter() != 6000 {
		t.Fatalf("NaN changed the parameter to %v", bc.Parameter())
	}
}

// TestBlendSweepIsContinuousAndKeepsPower sweeps the RPM across the whole range in small steps, as a game feeding a car's RPM each frame does, and checks that no layer starts, stops or jumps in volume, and that each load's layers keep their summed power.
func TestBlendSweepIsContinuousAndKeepsPower(t *testing.T) {
	def := kilnLikeBlend()
	h := startInteractiveHarness(t, playsScheduledAudio, blendDurations(def))
	bc, err := h.mixer.Blend("engine", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bc.Play(0)
	h.app.Settle()
	bc.SetCrossfade(1)
	h.app.Settle()

	var pbs []*nsgotest.AudioPlayback
	for _, l := range def.Sets[1].Layers {
		pbs = append(pbs, blendPlayback(t, h, l.Source))
	}
	prev := make([]float32, len(pbs))
	for i, pb := range pbs {
		prev[i] = pb.Volume
	}
	const step = 5 // RPM per frame
	for rpm := float32(800); rpm <= 6000; rpm += step {
		bc.SetParameter(rpm)
		h.app.Settle()
		var power float64
		for i, pb := range pbs {
			if pb.Ended {
				t.Fatalf("layer %d ended at %v RPM", i, rpm)
			}
			// The steepest slope of an equal-power fade over the narrowest crossfade (707 RPM) is π/2/707 per RPM.
			if d := math.Abs(float64(pb.Volume - prev[i])); !(d <= step*math.Pi/2/707+1e-4) {
				t.Fatalf("layer %d jumped by %v at %v RPM", i, d, rpm)
			}
			prev[i] = pb.Volume
			power += float64(pb.Volume) * float64(pb.Volume)
		}
		if !(math.Abs(power-1) <= 1e-3) {
			t.Fatalf("summed power at %v RPM = %v, want 1", rpm, power)
		}
	}
	for _, l := range def.Sets[1].Layers {
		if n := len(findSound(t, h.app, "asset:"+l.Source).Plays); n != 1 {
			t.Fatalf("%s was played %d times during the sweep, want once", l.Source, n)
		}
	}
}

func TestBlendPointLayersBlendBetweenNeighbours(t *testing.T) {
	def := sound.Blend{Curve: sound.BlendLinear, Sets: []sound.BlendSet{{Layers: []sound.BlendLayer{
		{Source: "wind/calm.wav", Value: 0},
		{Source: "wind/breeze.wav", Value: 10},
		{Source: "wind/gale.wav", Value: 30},
	}}}}
	h := startInteractiveHarness(t, playsScheduledAudio, blendDurations(def))
	bc, err := h.mixer.Blend("ambience", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bc.Play(0)
	h.app.Settle()
	for _, c := range []struct {
		speed float32
		want  [3]float32
	}{
		{0, [3]float32{1, 0, 0}},
		{2.5, [3]float32{0.75, 0.25, 0}},
		{10, [3]float32{0, 1, 0}},
		{25, [3]float32{0, 0.25, 0.75}},
		{50, [3]float32{0, 0, 1}},
	} {
		bc.SetParameter(c.speed)
		h.app.Settle()
		for i, p := range []string{"wind/calm.wav", "wind/breeze.wav", "wind/gale.wav"} {
			pb := blendPlayback(t, h, p)
			if !near(pb.Volume, c.want[i]) || pb.Rate != 1 {
				t.Errorf("speed %v: %s volume, rate = %v, %v, want %v, 1", c.speed, p, pb.Volume, pb.Rate, c.want[i])
			}
		}
	}
}

func TestBlendPlayAndStopFade(t *testing.T) {
	def := sound.Blend{Sets: []sound.BlendSet{{Layers: []sound.BlendLayer{{Source: "rain.wav", Value: 1}}}}}
	h := startInteractiveHarness(t, playsScheduledAudio, blendDurations(def))
	bc, err := h.mixer.Blend("ambience", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	bc.Play(time.Second)
	h.app.Settle()
	pb := blendPlayback(t, h, "rain.wav")
	if pb.Volume != 0 {
		t.Fatalf("volume as the fade-in starts = %v, want 0", pb.Volume)
	}
	h.app.Advance(500 * time.Millisecond)
	if !(pb.Volume > 0.3) || !(pb.Volume < 0.7) {
		t.Fatalf("volume halfway through the fade-in = %v, want about 0.5", pb.Volume)
	}
	h.app.Advance(time.Second)
	if pb.Volume != 1 {
		t.Fatalf("volume after the fade-in = %v, want 1", pb.Volume)
	}

	bc.Stop(time.Second)
	if bc.Playing() {
		t.Fatal("Playing = true after Stop")
	}
	h.app.Advance(500 * time.Millisecond)
	if pb.Ended || !(pb.Volume > 0.3) || !(pb.Volume < 0.7) {
		t.Fatalf("halfway through the fade-out: ended = %v, volume = %v, want playing at about 0.5", pb.Ended, pb.Volume)
	}
	h.app.Advance(time.Second)
	if !pb.Ended {
		t.Fatal("playback still running after the fade-out")
	}

	bc.Play(0)
	h.app.Settle()
	if s := findSound(t, h.app, "asset:rain.wav"); len(s.Playbacks) != 2 || s.Playbacks[1].Volume != 1 {
		t.Fatalf("Play after Stop: playbacks = %d, want a second one at full volume", len(s.Playbacks))
	}
	bc.Close()
	h.app.Settle()
	if s := findSound(t, h.app, "asset:rain.wav"); !s.Playbacks[1].Ended || !s.Unloaded {
		t.Fatalf("after Close: ended = %v, unloaded = %v, want both", s.Playbacks[1].Ended, s.Unloaded)
	}
}

func TestBlendFollowsGroupVolumeAndPausesInLockstep(t *testing.T) {
	def := kilnLikeBlend()
	h := startInteractiveHarness(t, playsScheduledAudio, blendDurations(def))
	bc, err := h.mixer.Blend("engine", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bc.Play(0)
	h.app.Settle()
	idle := blendPlayback(t, h, "engine/off-1000.wav")

	if err := h.mixer.SetVolume("engine", 0.5); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	if !near(idle.Volume, 0.5) {
		t.Fatalf("volume at group volume 0.5 = %v, want 0.5", idle.Volume)
	}

	h.mixer.SetPaused(true)
	h.app.Settle()
	for _, s := range def.Sets {
		for _, l := range s.Layers {
			if pb := blendPlayback(t, h, l.Source); !pb.Paused || pb.Ended {
				t.Fatalf("%s paused, ended = %v, %v while the mixer is paused, want paused", l.Source, pb.Paused, pb.Ended)
			}
		}
	}
	h.mixer.SetPaused(false)
	h.app.Settle()
	for _, s := range def.Sets {
		for _, l := range s.Layers {
			if pb := blendPlayback(t, h, l.Source); pb.Paused {
				t.Fatalf("%s still paused after the mixer resumed", l.Source)
			}
		}
	}
	if !near(idle.Volume, 0.5) {
		t.Fatalf("volume after resuming = %v, want 0.5", idle.Volume)
	}
}

func TestBlendReportsLayersThatFailToLoad(t *testing.T) {
	def := sound.Blend{Sets: []sound.BlendSet{{Layers: []sound.BlendLayer{{Source: "a.wav", Value: 1}, {Source: "missing.wav", Value: 2}}}}}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{"asset:a.wav": time.Second})
	bc, err := h.mixer.Blend("ambience", def, sound.BlendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var errs []error
	bc.OnError = func(err error) { errs = append(errs, err) }
	bc.Play(0)
	h.app.Settle()
	var be *sound.BlendError
	if len(errs) != 1 || !errors.As(errs[0], &be) || be.Source.URI != "asset:missing.wav" {
		t.Fatalf("OnError got %v, want one *BlendError for asset:missing.wav", errs)
	}
	if pb := blendPlayback(t, h, "a.wav"); pb.Ended || pb.Volume != 1 {
		t.Fatalf("the layer that loaded: ended = %v, volume = %v, want playing at 1", pb.Ended, pb.Volume)
	}
}

func TestBlendValidate(t *testing.T) {
	layer := func(v float32) sound.BlendLayer { return sound.BlendLayer{Source: "a.wav", Value: v} }
	ranged := func(lo, hi, in, out float32) sound.BlendLayer {
		return sound.BlendLayer{Source: "a.wav", Value: 1, Range: []float32{lo, hi}, FadeIn: in, FadeOut: out}
	}
	one := func(ls ...sound.BlendLayer) []sound.BlendSet { return []sound.BlendSet{{Layers: ls}} }
	nan := float32(math.NaN())
	for name, c := range map[string]struct {
		b     sound.Blend
		field string
	}{
		"curve":          {sound.Blend{Curve: "cubic", Sets: one(layer(1))}, "curve"},
		"no sets":        {sound.Blend{}, "sets"},
		"three sets":     {sound.Blend{Sets: append(one(layer(1)), append(one(layer(1)), one(layer(1))...)...)}, "sets"},
		"no layers":      {sound.Blend{Sets: []sound.BlendSet{{}}}, "sets[0].layers"},
		"no source":      {sound.Blend{Sets: one(sound.BlendLayer{Value: 1})}, "sets[0].layers[0].source"},
		"nan value":      {sound.Blend{Sets: one(layer(nan))}, "sets[0].layers[0].value"},
		"pitch value":    {sound.Blend{Pitch: true, Sets: one(layer(0))}, "sets[0].layers[0].value"},
		"falling points": {sound.Blend{Sets: one(layer(2), layer(2))}, "sets[0].layers[1].value"},
		"point fade":     {sound.Blend{Sets: one(sound.BlendLayer{Source: "a.wav", FadeIn: 1})}, "sets[0].layers[0].range"},
		"mixed":          {sound.Blend{Sets: one(ranged(0, 1, 0, 0), layer(2))}, "sets[0].layers[1].range"},
		"short range":    {sound.Blend{Sets: one(sound.BlendLayer{Source: "a.wav", Range: []float32{1}})}, "sets[0].layers[0].range"},
		"empty range":    {sound.Blend{Sets: one(ranged(2, 2, 0, 0))}, "sets[0].layers[0].range"},
		"negative fade":  {sound.Blend{Sets: one(ranged(0, 2, -1, 0))}, "sets[0].layers[0].fadeIn"},
		"wide fades":     {sound.Blend{Sets: one(ranged(0, 2, 1.5, 1))}, "sets[0].layers[0].fadeOut"},
	} {
		err := c.b.Validate()
		var fe *sound.BlendFieldError
		if !errors.As(err, &fe) || fe.Field != c.field || fe.Fix == "" {
			t.Errorf("%s: Validate = %v, want a *BlendFieldError at %s with a fix", name, err, c.field)
		}
	}
	if err := kilnLikeBlend().Validate(); err != nil {
		t.Fatalf("Validate refused the Kiln-like blend: %v", err)
	}
}

func TestMixerBlendRefusesInvalidBlend(t *testing.T) {
	h := startInteractiveHarness(t, core.Environment{Audio: true}, nil)
	if _, err := h.mixer.Blend("engine", sound.Blend{}, sound.BlendOptions{}); err == nil {
		t.Fatal("Mixer.Blend accepted a blend without sets")
	}
	if _, err := h.mixer.Blend("engine", nil, sound.BlendOptions{}); err == nil {
		t.Fatal("Mixer.Blend accepted a nil source")
	}
}
