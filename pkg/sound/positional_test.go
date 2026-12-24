package sound_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

// camera hears effects from (100, 50), at full volume within 10 and silent from 110, panning fully 100 to a side.
var camera = sound.Listener2D{Position: math2d.V2(100, 50), Near: 10, Far: 110, PanWidth: 100}

func TestEffectLeftOfTheCameraPlaysPannedLeftAndQuieterWithDistance(t *testing.T) {
	m := startMixed(t)
	for _, x := range []float32{80, 40, 0} {
		if !m.click.PlayAt(camera, math2d.V2(x, 50), audio.Voice{}) {
			t.Fatalf("the click at x %v did not play", x)
		}
	}
	plays := m.plays()
	if len(plays) != 3 {
		t.Fatalf("plays %+v, want 3", plays)
	}
	for i, p := range plays {
		if !(p.Pan < 0) {
			t.Errorf("play %d pans %v, want left of center", i, p.Pan)
		}
		if i > 0 && !(p.Volume < plays[i-1].Volume && p.Pan <= plays[i-1].Pan) {
			t.Errorf("play %d at volume %v pan %v, want quieter and no further right than %v and %v", i, p.Volume, p.Pan, plays[i-1].Volume, plays[i-1].Pan)
		}
	}
	// 20 left: 10 of the 100 from Near to Far, and a fifth of PanWidth.
	if !near(plays[0].Volume, 0.9) || !near(plays[0].Pan, -0.2) {
		t.Errorf("the nearest plays at %v pan %v, want 0.9 and -0.2", plays[0].Volume, plays[0].Pan)
	}
	if !near(plays[2].Volume, 0.1) || plays[2].Pan != -1 {
		t.Errorf("the farthest plays at %v pan %v, want 0.1 and -1", plays[2].Volume, plays[2].Pan)
	}
}

func TestPlayAtAppliesTheVoiceAndTheMixer(t *testing.T) {
	m := startMixed(t)
	m.mixer.SetMaster(0.5)
	if !m.click.PlayAt(camera, math2d.V2(160, 50), audio.Voice{Volume: 0.5, Rate: 2, Pan: -1}) {
		t.Fatal("the click did not play")
	}
	plays := m.plays()
	// 60 right: 0.5 from distance, times the voice's 0.5 and the master's 0.5.
	if len(plays) != 1 || !near(plays[0].Volume, 0.125) || !near(plays[0].Pan, 0.6) || plays[0].Rate != 2 {
		t.Fatalf("plays %+v, want one at 0.125 panned 0.6 at 2 times", plays)
	}
}

func TestPlayAtPlaysNothingBeyondFar(t *testing.T) {
	m := startMixed(t)
	for _, pos := range []math2d.Vec2{math2d.V2(210, 50), math2d.V2(100, -500), math2d.V2(float32(math.NaN()), 0)} {
		if m.click.PlayAt(camera, pos, audio.Voice{}) {
			t.Errorf("the click at %v played", pos)
		}
	}
	if plays := m.plays(); len(plays) != 0 {
		t.Fatalf("plays %+v, want none", plays)
	}
	// Silent ones take none of the effect's limit of 4.
	for i := range 4 {
		if !m.click.PlayAt(camera, math2d.V2(100, 50), audio.Voice{}) {
			t.Fatalf("play %d did not play", i)
		}
	}
}

func TestListenerPan(t *testing.T) {
	for _, c := range []struct {
		name string
		l    sound.Listener2D
		pos  math2d.Vec2
		want float32
	}{
		{"centered on the listener", camera, math2d.V2(100, 50), 0},
		{"straight below", camera, math2d.V2(100, 90), 0},
		{"right", camera, math2d.V2(150, 0), 0.5},
		{"beyond PanWidth", camera, math2d.V2(-500, 50), -1},
		{"own PanWidth", sound.Listener2D{Far: 110, PanWidth: 20}, math2d.V2(-10, 0), -0.5},
		{"PanWidth without attenuation", sound.Listener2D{PanWidth: 20}, math2d.V2(30, 0), 1},
		{"no PanWidth nor Far", sound.Listener2D{}, math2d.V2(-30, 0), 0},
		// Turned a quarter clockwise, the view's right is the world's down.
		{"rotated", sound.Listener2D{Far: 100, Rotation: math.Pi / 2}, math2d.V2(0, -50), -0.5},
		{"NaN Rotation", sound.Listener2D{Far: 100, Rotation: float32(math.NaN())}, math2d.V2(-50, 0), -0.5},
		{"infinite Rotation", sound.Listener2D{Far: 100, Rotation: float32(math.Inf(1))}, math2d.V2(50, 0), 0.5},
		{"NaN", camera, math2d.V2(float32(math.NaN()), 0), 0},
		{"infinite", camera, math2d.V2(float32(math.Inf(1)), 0), 1},
		{"infinite PanWidth", sound.Listener2D{PanWidth: float32(math.Inf(1))}, math2d.V2(float32(math.Inf(1)), 0), 0},
	} {
		if got := c.l.Pan(c.pos); !near(got, c.want) {
			t.Errorf("%s: Pan(%v) = %v, want %v", c.name, c.pos, got, c.want)
		}
	}
}

func TestListenerGain(t *testing.T) {
	inverse := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse}
	for _, c := range []struct {
		name string
		l    sound.Listener2D
		pos  math2d.Vec2
		want float32
	}{
		{"within Near", camera, math2d.V2(105, 55), 1},
		{"halfway", camera, math2d.V2(100, 110), 0.5},
		{"at Far", camera, math2d.V2(210, 50), 0},
		{"beyond Far", camera, math2d.V2(1000, 50), 0},
		// Near over the distance, 10/20, less Near over Far, 1/11, over 1 less 1/11: 0.45.
		{"inverse", inverse, math2d.V2(20, 0), 0.45},
		{"inverse at Near", inverse, math2d.V2(0, 10), 1},
		{"inverse at Far", inverse, math2d.V2(0, 110), 0},
		{"inverse without Near falls linearly", sound.Listener2D{Far: 100, Rolloff: sound.RolloffInverse}, math2d.V2(25, 0), 0.75},
		{"no Far", sound.Listener2D{Near: 10}, math2d.V2(1e6, 0), 1},
		{"Far within Near", sound.Listener2D{Near: 10, Far: 5}, math2d.V2(1e6, 0), 1},
		{"infinite Far", sound.Listener2D{Far: float32(math.Inf(1))}, math2d.V2(1e6, 0), 1},
		{"negative Near", sound.Listener2D{Near: -10, Far: 100}, math2d.V2(50, 0), 0.5},
		{"rotation keeps distance", sound.Listener2D{Far: 100, Rotation: 1}, math2d.V2(30, 40), 0.5},
		{"NaN Rotation", sound.Listener2D{Far: 100, Rotation: float32(math.NaN())}, math2d.V2(30, 40), 0.5},
		{"infinite Rotation", sound.Listener2D{Far: 100, Rotation: float32(math.Inf(-1))}, math2d.V2(30, 40), 0.5},
		{"NaN", camera, math2d.V2(0, float32(math.NaN())), 0},
		{"infinite", camera, math2d.V2(0, float32(math.Inf(-1))), 0},
	} {
		if got := c.l.Gain(c.pos); !near(got, c.want) {
			t.Errorf("%s: Gain(%v) = %v, want %v", c.name, c.pos, got, c.want)
		}
	}
}

func TestListenerVoice(t *testing.T) {
	v := camera.Voice(math2d.V2(40, 50), audio.Voice{Rate: 1.5, Loop: true, Pan: 1})
	if !near(v.Volume, 0.5) || !near(v.Pan, -0.6) || v.Rate != 1.5 || !v.Loop {
		t.Fatalf("Voice = %+v, want volume 0.5, pan -0.6, rate 1.5 and looping", v)
	}
}

func TestListenerVoiceIsMutedWhereSilent(t *testing.T) {
	for _, c := range []struct {
		name string
		pos  math2d.Vec2
		v    audio.Voice
	}{
		{"beyond Far", math2d.V2(1000, 50), audio.Voice{}},
		{"NaN", math2d.V2(float32(math.NaN()), 50), audio.Voice{}},
		{"negative volume", math2d.V2(100, 50), audio.Voice{Volume: -1}},
	} {
		if v := camera.Voice(c.pos, c.v); v.Volume != 0 || !v.Muted {
			t.Errorf("%s: Voice = %+v, want volume 0 and muted", c.name, v)
		}
	}
	if v := camera.Voice(math2d.V2(100, 50), audio.Voice{}); v.Muted {
		t.Errorf("Voice = %+v at the listener, want not muted", v)
	}
}

func TestCuePlayAt(t *testing.T) {
	m := startMixed(t)
	cue := sound.NewCue(7, sound.CueOptions{Clips: []sound.Clip{sound.EffectClip(m.click)}, PitchMin: 1.5, PitchMax: 1.5, VolumeMin: 0.5, VolumeMax: 0.5})
	if pick, ok := cue.PlayAt(camera, math2d.V2(40, 50)); !ok || pick.Index != 0 {
		t.Fatalf("PlayAt = %+v, %v, want the click played", pick, ok)
	}
	if _, ok := cue.PlayAt(camera, math2d.V2(1000, 50)); ok {
		t.Error("the cue beyond Far played")
	}
	plays := m.plays()
	// 60 left: 0.5 from distance times the cue's 0.5, panned 0.6 left.
	if len(plays) != 1 || !near(plays[0].Volume, 0.25) || !near(plays[0].Pan, -0.6) || plays[0].Rate != 1.5 {
		t.Fatalf("plays %+v, want one at 0.25 panned -0.6 at 1.5 times", plays)
	}
	var none *sound.Cue
	if pick, ok := none.PlayAt(camera, math2d.V2(100, 50)); ok || pick.Index != -1 {
		t.Errorf("a nil cue's PlayAt = %+v, %v, want index -1 and not played", pick, ok)
	}
}

func FuzzListener2D(f *testing.F) {
	f.Add(float32(100), float32(50), float32(0), float32(10), float32(110), float32(0), uint8(0), float32(0), float32(1), false, float32(0), float32(0), float32(1), float32(0), float32(1), float32(2), float32(0.2))
	f.Add(float32(0), float32(0), float32(1), float32(0), float32(1), float32(-3), uint8(2), float32(3), float32(0.5), true, float32(-0.5), float32(1e30), float32(0), float32(1), float32(0.5), float32(3.14), float32(0.1))
	f.Fuzz(func(t *testing.T, lx, ly, rot, nearD, farD, width float32, rolloff uint8, factor, panStrength float32, hasPanStrength bool, px, py, fx, fy, inner, outer, outerGain float32) {
		l := sound.Listener2D{
			Position:           math2d.V2(lx, ly),
			Rotation:           rot,
			Near:               nearD,
			Far:                farD,
			Rolloff:            sound.Rolloff(rolloff % 3),
			RolloffFactor:      factor,
			PanWidth:           width,
			HasPanningStrength: hasPanStrength,
			PanningStrength:    panStrength,
		}
		pos := math2d.V2(px, py)
		if p := l.Pan(pos); !(p >= -1 && p <= 1) {
			t.Fatalf("%+v: Pan(%v) = %v, want within -1 and 1", l, pos, p)
		}
		g := l.Gain(pos)
		if !(g >= 0 && g <= 1) {
			t.Fatalf("%+v: Gain(%v) = %v, want within 0 and 1", l, pos, g)
		}
		if v := l.Voice(pos, audio.Voice{}); v.Volume != g || v.Muted != (g == 0) {
			t.Fatalf("%+v: Voice(%v) volume %v muted %v, want Gain %v and muted only when silent", l, pos, v.Volume, v.Muted, g)
		}
		opts := sound.Spatial2DOptions{
			RolloffFactor:      factor,
			PanWidth:           width,
			HasPanningStrength: hasPanStrength,
			PanningStrength:    panStrength,
			SourceForward:      math2d.V2(fx, fy),
			InnerConeAngle:     inner,
			OuterConeAngle:     outer,
			OuterGain:          outerGain,
		}
		sp := l.Spatialize(pos, opts)
		if !(sp.Gain >= 0 && sp.Gain <= 1) {
			t.Fatalf("Spatialize Gain = %v, want in [0, 1]", sp.Gain)
		}
		if !(sp.Pan >= -1 && sp.Pan <= 1) {
			t.Fatalf("Spatialize Pan = %v, want in [-1, 1]", sp.Pan)
		}
		if math.IsNaN(float64(sp.Distance)) || math.IsInf(float64(sp.Distance), 0) || !(sp.Distance >= 0) {
			t.Fatalf("Spatialize Distance = %v, want finite >= 0", sp.Distance)
		}
		if vw := l.VoiceWithOptions(pos, audio.Voice{}, opts); vw.Volume != sp.Gain || vw.Muted != (sp.Gain == 0) || vw.Pan != sp.Pan {
			t.Fatalf("VoiceWithOptions = %+v, want matching Spatialize %+v", vw, sp)
		}
	})
}

func BenchmarkListener2DVoice(b *testing.B) {
	l := sound.Listener2D{Position: math2d.V2(100, 50), Rotation: 0.3, Near: 10, Far: 500, Rolloff: sound.RolloffInverse}
	pos := math2d.V2(-120, 300)
	b.ReportAllocs()
	var v audio.Voice
	for b.Loop() {
		v = l.Voice(pos, audio.Voice{})
	}
	if !(v.Volume > 0) {
		b.Fatalf("Voice = %+v, want audible", v)
	}
}

func TestListener2DRolloffFactorPanningStrengthAndPerSourcePanWidth(t *testing.T) {
	// RolloffFactor shapes RolloffInverse and RolloffExponential in Listener2D.Gain and Spatialize.
	invDefault := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse}
	invSteep := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, RolloffFactor: 3}
	pos := math2d.V2(30, 0)
	gDef := invDefault.Gain(pos)
	gSteep := invSteep.Gain(pos)
	if !(gSteep > 0 && gSteep < gDef) {
		t.Fatalf("inverse RolloffFactor=3 gain %v should be strictly less than default %v", gSteep, gDef)
	}

	expDefault := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffExponential}
	expSteep := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffExponential, RolloffFactor: 4}
	gExpDef := expDefault.Gain(pos)
	gExpSteep := expSteep.Gain(pos)
	if !(gExpSteep > 0 && gExpSteep < gExpDef) {
		t.Fatalf("exponential RolloffFactor=4 gain %v should be strictly less than default %v", gExpSteep, gExpDef)
	}

	// Spatial2DOptions.RolloffFactor overrides Listener2D.RolloffFactor.
	spOverride := invDefault.Spatialize(pos, sound.Spatial2DOptions{RolloffFactor: 3})
	if !near(spOverride.Gain, gSteep) {
		t.Fatalf("Spatial2DOptions.RolloffFactor override gain = %v, want %v", spOverride.Gain, gSteep)
	}

	// Non-finite or non-positive RolloffFactor falls back to default.
	invNaN := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, RolloffFactor: float32(math.NaN())}
	if !near(invNaN.Gain(pos), gDef) {
		t.Fatalf("NaN RolloffFactor gain = %v, want default %v", invNaN.Gain(pos), gDef)
	}

	// Zero-value PanningStrength defaults to 1 (full panning).
	lFull := sound.Listener2D{Far: 500, PanWidth: 100}
	if got := lFull.Pan(math2d.V2(250, 0)); !near(got, 1.0) {
		t.Fatalf("default PanningStrength off-screen pan = %v, want 1.0", got)
	}

	// PanningStrength = 0.5 caps off-screen pan at ±0.5 instead of hard-panning to ±1.0.
	lSoft := sound.Listener2D{Far: 500, PanWidth: 100, PanningStrength: 0.5}
	if got := lSoft.Pan(math2d.V2(50, 0)); !near(got, 0.25) {
		t.Fatalf("PanningStrength=0.5 mid pan = %v, want 0.25", got)
	}
	if got := lSoft.Pan(math2d.V2(400, 0)); !near(got, 0.5) {
		t.Fatalf("PanningStrength=0.5 off-screen pan = %v, want 0.5", got)
	}
	if got := lSoft.Pan(math2d.V2(-400, 0)); !near(got, -0.5) {
		t.Fatalf("PanningStrength=0.5 left off-screen pan = %v, want -0.5", got)
	}

	// Explicit 0 via HasPanningStrength centers every source while keeping distance gain.
	lMono := sound.Listener2D{Far: 500, PanWidth: 100, HasPanningStrength: true, PanningStrength: 0}
	if got := lMono.Pan(math2d.V2(200, 0)); got != 0 {
		t.Fatalf("explicit PanningStrength=0 pan = %v, want 0", got)
	}
	if got := lMono.Gain(math2d.V2(250, 0)); !near(got, 0.5) {
		t.Fatalf("explicit PanningStrength=0 gain = %v, want 0.5", got)
	}

	// Per-source PanningStrength (including explicit 0) and per-source PanWidth override listener defaults.
	if sp := lFull.Spatialize(math2d.V2(50, 0), sound.Spatial2DOptions{PanWidth: 200}); !near(sp.Pan, 0.25) {
		t.Fatalf("per-source PanWidth=200 pan = %v, want 0.25", sp.Pan)
	}
	if sp := lFull.Spatialize(math2d.V2(200, 0), sound.Spatial2DOptions{HasPanningStrength: true, PanningStrength: 0}); sp.Pan != 0 {
		t.Fatalf("per-source explicit PanningStrength=0 pan = %v, want 0", sp.Pan)
	}
	if sp := lMono.Spatialize(math2d.V2(200, 0), sound.Spatial2DOptions{PanningStrength: 0.75}); !near(sp.Pan, 0.75) {
		t.Fatalf("per-source PanningStrength=0.75 over mono listener pan = %v, want 0.75", sp.Pan)
	}

	// Live Playback2D reflects RolloffFactor, PanningStrength, and per-source PanWidth.
	m := startMixed(t)
	pb := m.click.Play2DOptions(lSoft, math2d.V2(30, 0), audio.Voice{Loop: true}, sound.Spatial2DOptions{
		Near:          10,
		Far:           110,
		HasRolloff:    true,
		Rolloff:       sound.RolloffInverse,
		RolloffFactor: 3,
		PanWidth:      60,
	}, sound.PlayOptions{})
	if !pb.Playing() {
		t.Fatal("Playback2D did not start")
	}
	// Pan: (30/60) * 0.5 = 0.25; Gain: matches invSteep at distance 30.
	if !near(pb.Gain(), gSteep) || !near(pb.Pan(), 0.25) {
		t.Fatalf("Playback2D gain=%v pan=%v, want gain=%v pan=0.25", pb.Gain(), pb.Pan(), gSteep)
	}
	pb.Stop()
}

func TestSpatial2DSourceConeAttenuationAndGuards(t *testing.T) {
	// Source at (0, 0) emitting toward +X (1, 0), inner 60 deg (pi/3), outer 120 deg (2*pi/3), outerGain 0.2.
	opts := sound.Spatial2DOptions{
		SourceForward:  math2d.V2(2, 0), // non-unit forward must normalize
		InnerConeAngle: float32(math.Pi / 3),
		OuterConeAngle: float32(2 * math.Pi / 3),
		OuterGain:      0.2,
	}
	src := math2d.V2(0, 0)
	evalAt := func(lx, ly float32, o sound.Spatial2DOptions) float32 {
		l := sound.Listener2D{Position: math2d.V2(lx, ly)}
		return sound.Spatialize2D(l, src, o).Gain
	}

	// Directly in front (+X): angle 0 <= 30 deg -> full gain 1.
	if got := evalAt(10, 0, opts); !near(got, 1.0) {
		t.Fatalf("inside inner cone gain = %v, want 1.0", got)
	}
	// At inner boundary (30 deg): gain = 1.
	if got := evalAt(float32(10*math.Cos(math.Pi/6)), float32(10*math.Sin(math.Pi/6)), opts); !near(got, 1.0) {
		t.Fatalf("inner cone edge gain = %v, want 1.0", got)
	}
	// Midpoint of transition band (45 deg, halfway between 30 deg and 60 deg): gain = 0.6.
	if got := evalAt(float32(10*math.Cos(math.Pi/4)), float32(10*math.Sin(math.Pi/4)), opts); !near(got, 0.6) {
		t.Fatalf("transition band midpoint gain = %v, want 0.6", got)
	}
	// Outside outer cone (90 deg and 180 deg behind): gain = OuterGain = 0.2.
	if got := evalAt(0, 10, opts); !near(got, 0.2) {
		t.Fatalf("90 deg outside outer cone gain = %v, want 0.2", got)
	}
	if got := evalAt(-10, 0, opts); !near(got, 0.2) {
		t.Fatalf("directly behind source gain = %v, want 0.2", got)
	}

	// Guards: zero forward, non-finite forward, invalid outer angle, inner > outer, out-of-range outerGain.
	for _, tc := range []struct {
		name string
		o    sound.Spatial2DOptions
		want float32
	}{
		{"zero forward is omni", sound.Spatial2DOptions{InnerConeAngle: 0.5, OuterConeAngle: 1.0, OuterGain: 0.1}, 1.0},
		{"NaN forward is omni", sound.Spatial2DOptions{SourceForward: math2d.V2(float32(math.NaN()), 0), OuterConeAngle: 1.0, OuterGain: 0.1}, 1.0},
		{"Inf forward is omni", sound.Spatial2DOptions{SourceForward: math2d.V2(float32(math.Inf(1)), 0), OuterConeAngle: 1.0, OuterGain: 0.1}, 1.0},
		{"zero outer angle is omni", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), OuterConeAngle: 0, OuterGain: 0.1}, 1.0},
		{"NaN outer angle is omni", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), OuterConeAngle: float32(math.NaN()), OuterGain: 0.1}, 1.0},
		{"Inf outer angle is omni", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), OuterConeAngle: float32(math.Inf(1)), OuterGain: 0.1}, 1.0},
		{"inner > outer clamps inner to outer", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), InnerConeAngle: 3.0, OuterConeAngle: float32(math.Pi / 2), OuterGain: 0.25}, 0.25},
		{"outerGain < 0 clamps to 0", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), OuterConeAngle: float32(math.Pi / 2), OuterGain: -0.5}, 0.0},
		{"outerGain > 1 clamps to 1", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), OuterConeAngle: float32(math.Pi / 2), OuterGain: 2.0}, 1.0},
		{"NaN outerGain clamps to 0", sound.Spatial2DOptions{SourceForward: math2d.V2(1, 0), OuterConeAngle: float32(math.Pi / 2), OuterGain: float32(math.NaN())}, 0.0},
	} {
		// Listener directly behind (-10, 0) tests outer gain or omni bypass.
		if got := evalAt(-10, 0, tc.o); !near(got, tc.want) {
			t.Errorf("%s: gain = %v, want %v", tc.name, got, tc.want)
		}
	}

	// VoiceWithOptions mutes when cone gain is 0.
	lBehind := sound.Listener2D{Position: math2d.V2(-10, 0)}
	vZero := lBehind.VoiceWithOptions(src, audio.Voice{Volume: 1}, sound.Spatial2DOptions{
		SourceForward:  math2d.V2(1, 0),
		OuterConeAngle: float32(math.Pi / 2),
		OuterGain:      0,
	})
	if vZero.Volume != 0 || !vZero.Muted {
		t.Fatalf("VoiceWithOptions outside zero-gain cone = %+v, want muted zero volume", vZero)
	}

	// Live Playback2D updates gain when rotating SourceForward via SetOptions.
	m := startMixed(t)
	l := sound.Listener2D{Position: math2d.V2(10, 0), Far: 100}
	pb := m.click.Play2DOptions(l, src, audio.Voice{Loop: true}, opts, sound.PlayOptions{})
	if !pb.Playing() {
		t.Fatal("Playback2D did not start")
	}
	frontGain := pb.Gain()
	rotated := opts
	rotated.SourceForward = math2d.V2(-1, 0) // now pointing away from listener
	pb.SetOptions(rotated)
	backGain := pb.Gain()
	if !near(backGain, frontGain*0.2) {
		t.Fatalf("rotated cone gain = %v, want %v (0.2x front gain %v)", backGain, frontGain*0.2, frontGain)
	}
	pb.Stop()
}

func TestPlayback2DSetOcclusionAndRealtimeLowPass(t *testing.T) {
	const sr = 48000
	_, mixer, fakeOut := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	// High-frequency 6 kHz tone so a 500 Hz low-pass filter sharply attenuates it.
	pcm := makeSinePCM(6000, 0.8, sr, sr, 2)
	fx := mixer.PCMEffect(pcm, "sfx", 4)

	l := sound.Listener2D{Position: math2d.V2(0, 0), Near: 10, Far: 110, PanWidth: 100}
	mixer.SetListener2D(l)
	pb := fx.Play2DOptions(l, math2d.V2(10, 0), audio.Voice{Volume: 1, Loop: true}, sound.Spatial2DOptions{
		FarCutoffHz: 2000,
	}, sound.PlayOptions{})
	if !pb.Playing() {
		t.Fatal("Playback2D did not start on realtime mixer")
	}
	if !near(pb.Gain(), 1.0) || pb.CutoffHz() != 0 || pb.Occlusion() != 0 {
		t.Fatalf("initial unobstructed state: gain=%v cutoff=%v occ=%v", pb.Gain(), pb.CutoffHz(), pb.Occlusion())
	}

	rms := func(buf []float32) float64 {
		var sum float64
		for _, v := range buf {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(buf)))
	}

	// Render unobstructed reference block.
	bufClear := make([]float32, 1024*2)
	fakeOut.render(bufClear)
	fakeOut.render(bufClear)
	rmsClear := rms(bufClear)
	if !(rmsClear >= 0.3) {
		t.Fatalf("unobstructed 6 kHz RMS = %v, want > 0.3", rmsClear)
	}

	// Apply 2D occlusion: factor 0.5 (0.5x gain) + 500 Hz low-pass cutoff (heavy HF attenuation).
	pb.SetOcclusion(0.5, 500)
	if !near(pb.Occlusion(), 0.5) || !near(pb.OcclusionCutoffHz(), 500) || !near(pb.Gain(), 0.5) || !near(pb.CutoffHz(), 500) {
		t.Fatalf("occluded state: occ=%v occCutoff=%v gain=%v cutoff=%v", pb.Occlusion(), pb.OcclusionCutoffHz(), pb.Gain(), pb.CutoffHz())
	}
	bufOcc := make([]float32, 1024*2)
	fakeOut.render(bufOcc)
	fakeOut.render(bufOcc)
	rmsOcc := rms(bufOcc)
	// With 0.5x gain AND a 2nd-order 500 Hz low-pass on a 6 kHz tone, energy drops far below 0.1 * rmsClear.
	if !(rmsOcc < rmsClear*0.05) {
		t.Fatalf("occluded 6 kHz RMS = %v, want < 5%% of clear RMS %v (low-pass filter did not apply live)", rmsOcc, rmsClear)
	}

	// Moving listener farther where distance cutoff is lower than occlusion cutoff selects the minimum positive cutoff,
	// while preserving occlusion gain attenuation.
	lFar := l
	lFar.Position = math2d.V2(-80, 0) // distance 90 -> distCutoff between 20000 and 2000
	pb.SetOcclusion(0.5, 8000)
	mixer.SetListener2D(lFar)
	if !(pb.CutoffHz() > 2000 && pb.CutoffHz() < 8000) {
		t.Fatalf("expected distance cutoff < occlusion cutoff 8000 to win, got %v", pb.CutoffHz())
	}
	if !near(pb.Occlusion(), 0.5) {
		t.Fatalf("SetListener2D clobbered occlusion: got %v", pb.Occlusion())
	}

	// Clamping and sanitization guards: NaN/negative/over-1 factor and invalid cutoff.
	pb.SetOcclusion(2.5, float32(math.NaN()))
	if pb.Occlusion() != 1 || pb.Gain() != 0 || pb.OcclusionCutoffHz() != 0 {
		t.Fatalf("clamped factor=2.5 NaN cutoff: occ=%v gain=%v occCutoff=%v", pb.Occlusion(), pb.Gain(), pb.OcclusionCutoffHz())
	}
	pb.SetOcclusion(float32(math.NaN()), -100)
	if pb.Occlusion() != 0 || pb.OcclusionCutoffHz() != 0 {
		t.Fatalf("sanitized NaN factor / negative cutoff: occ=%v occCutoff=%v", pb.Occlusion(), pb.OcclusionCutoffHz())
	}

	// Restore unobstructed near position and verify full HF signal returns.
	mixer.SetListener2D(l)
	pb.SetOcclusion(0, 0)
	bufRestored := make([]float32, 1024*2)
	fakeOut.render(bufRestored)
	fakeOut.render(bufRestored)
	if rmsRestored := rms(bufRestored); !(rmsRestored >= rmsClear*0.8) {
		t.Fatalf("restored RMS = %v, want close to clear RMS %v", rmsRestored, rmsClear)
	}
	pb.Stop()
}

func TestSpatial2DEdgeCasesInitialOcclusionAndBatchUpdate(t *testing.T) {
	// 1. Spatialize2D at zero distance with active cone returns Gain=1 and Distance=0.
	l0 := sound.Listener2D{Position: math2d.V2(10, 20), Near: 5, Far: 100, PanWidth: 100}
	spZero := sound.Spatialize2D(l0, math2d.V2(10, 20), sound.Spatial2DOptions{
		SourceForward:  math2d.V2(1, 0),
		InnerConeAngle: float32(math.Pi / 4),
		OuterConeAngle: float32(math.Pi / 2),
		OuterGain:      0.1,
	})
	if !near(spZero.Gain, 1) || spZero.Distance != 0 || spZero.Pan != 0 {
		t.Fatalf("zero-distance Spatialize2D = %+v, want Gain=1 Distance=0 Pan=0", spZero)
	}

	// 2. +Inf PanningStrength with HasPanningStrength=false does NOT override listener PanningStrength.
	lSoft := sound.Listener2D{Far: 500, PanWidth: 100, PanningStrength: 0.4}
	spInfPan := lSoft.Spatialize(math2d.V2(300, 0), sound.Spatial2DOptions{
		PanningStrength: float32(math.Inf(1)),
	})
	if !near(spInfPan.Pan, 0.4) {
		t.Fatalf("HasPanningStrength=false +Inf PanningStrength overrode listener: pan=%v, want 0.4", spInfPan.Pan)
	}

	// 3. InnerConeAngle=+Inf clamps to OuterConeAngle (matching 3D positional cone), so inside outer is 1.0 and outside is OuterGain.
	coneInfInner := sound.Spatial2DOptions{
		SourceForward:  math2d.V2(1, 0),
		InnerConeAngle: float32(math.Inf(1)),
		OuterConeAngle: float32(math.Pi / 2), // +/- 45 deg
		OuterGain:      0.25,
	}
	lInside := sound.Listener2D{Position: math2d.V2(10, 5)} // ~26.6 deg < 45 deg
	if got := lInside.Spatialize(math2d.V2(0, 0), coneInfInner).Gain; !near(got, 1.0) {
		t.Fatalf("InnerConeAngle=+Inf inside outer cone gain = %v, want 1.0", got)
	}
	lOutside := sound.Listener2D{Position: math2d.V2(-10, 0)} // 180 deg > 45 deg
	if got := lOutside.Spatialize(math2d.V2(0, 0), coneInfInner).Gain; !near(got, 0.25) {
		t.Fatalf("InnerConeAngle=+Inf outside outer cone gain = %v, want 0.25", got)
	}

	// 4. Large finite coordinates that overflow float32 Euclidean distance clamp Distance to 0 (never +Inf).
	lHuge := sound.Listener2D{Position: math2d.V2(-math.MaxFloat32, -math.MaxFloat32)}
	spHuge := lHuge.Spatialize(math2d.V2(math.MaxFloat32, math.MaxFloat32), sound.Spatial2DOptions{})
	if math.IsInf(float64(spHuge.Distance), 0) || math.IsNaN(float64(spHuge.Distance)) || spHuge.Distance != 0 {
		t.Fatalf("overflow distance = %v, want finite 0", spHuge.Distance)
	}

	// 5. Initial occlusion via Spatial2DOptions starts occluded & filtered from sample 0 (no 1-block pop),
	//    scales CaptionEvent loudness on start, rejects fully occluded non-looping one-shots, and admits looping voices.
	const sr = 48000
	_, mixer, fakeOut := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})
	var captions []sound.CaptionEvent
	mixer.SetCaptionHandler(func(ev sound.CaptionEvent) {
		captions = append(captions, ev)
	})
	fx := mixer.PCMEffect(makeSinePCM(6000, 0.8, sr, sr, 2), "sfx", 4)
	fx.Caption = sound.Caption{Key: "sfx.tone"}

	rms := func(buf []float32) float64 {
		var sum float64
		for _, v := range buf {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(buf)))
	}

	l := sound.Listener2D{Position: math2d.V2(0, 0), Near: 10, Far: 200, PanWidth: 100}
	mixer.SetListener2D(l)

	// Measure unobstructed first-block RMS and caption loudness.
	pbClear := fx.Play2DOptions(l, math2d.V2(10, 0), audio.Voice{Volume: 1, Loop: true}, sound.Spatial2DOptions{}, sound.PlayOptions{})
	bufClear := make([]float32, 512*2)
	fakeOut.render(bufClear)
	rmsClearFirst := rms(bufClear)
	if len(captions) != 1 || !near(captions[0].Loudness, 1.0) {
		t.Fatalf("clear caption events = %+v, want 1 event with loudness 1.0", captions)
	}
	pbClear.Stop()

	// Start partially occluded + 500 Hz low-pass: VERY FIRST rendered block must already be heavily attenuated!
	captions = nil
	pbOccStart := fx.Play2DOptions(l, math2d.V2(10, 0), audio.Voice{Volume: 1, Loop: true}, sound.Spatial2DOptions{
		Occlusion:         0.5,
		OcclusionCutoffHz: 500,
	}, sound.PlayOptions{})
	if !pbOccStart.Playing() || !near(pbOccStart.Gain(), 0.5) || !near(pbOccStart.CutoffHz(), 500) {
		t.Fatalf("initial occluded playback state: playing=%v gain=%v cutoff=%v", pbOccStart.Playing(), pbOccStart.Gain(), pbOccStart.CutoffHz())
	}
	bufOccFirst := make([]float32, 512*2)
	fakeOut.render(bufOccFirst)
	if rmsOccFirst := rms(bufOccFirst); !(rmsOccFirst < rmsClearFirst*0.1) {
		t.Fatalf("first block RMS when started occluded = %v, want < 10%% of clear %v (unoccluded start pop)", rmsOccFirst, rmsClearFirst)
	}
	if len(captions) != 1 || !near(captions[0].Loudness, 0.5) {
		t.Fatalf("occluded start caption events = %+v, want loudness 0.5", captions)
	}
	pbOccStart.Stop()

	// Fully occluded (factor=1) non-looping one-shot must NOT start, steal a voice, or emit a caption.
	captions = nil
	pbOneShot := fx.Play2DOptions(l, math2d.V2(10, 0), audio.Voice{Volume: 1, Loop: false}, sound.Spatial2DOptions{
		Occlusion: 1.0,
	}, sound.PlayOptions{})
	if pbOneShot.Playing() {
		t.Fatal("fully occluded non-looping one-shot should not start")
	}
	if len(captions) != 0 {
		t.Fatalf("fully occluded one-shot emitted captions: %+v", captions)
	}

	// Fully occluded (factor=1) looping voice within range stays admitted muted so clearing occlusion makes it audible.
	pbLoopOcc := fx.Play2DOptions(l, math2d.V2(10, 0), audio.Voice{Volume: 1, Loop: true}, sound.Spatial2DOptions{
		Occlusion:         1.0,
		OcclusionCutoffHz: 500,
	}, sound.PlayOptions{})
	if !pbLoopOcc.Playing() || pbLoopOcc.Gain() != 0 {
		t.Fatalf("fully occluded looping voice should stay admitted muted: playing=%v gain=%v", pbLoopOcc.Playing(), pbLoopOcc.Gain())
	}
	// Batch Update clears occlusion, moves source, and toggles Doppler in a single pass.
	pbLoopOcc.Update(l, math2d.V2(50, 0), math2d.V2(20, 0), sound.Spatial2DOptions{
		Doppler: true,
	}, 0, 0)
	if !near(pbLoopOcc.Pan(), 0.5) || pbLoopOcc.Occlusion() != 0 || !(pbLoopOcc.Gain() > 0) || pbLoopOcc.Rate() == 1.0 {
		t.Fatalf("after Playback2D.Update: pan=%v occ=%v gain=%v rate=%v", pbLoopOcc.Pan(), pbLoopOcc.Occlusion(), pbLoopOcc.Gain(), pbLoopOcc.Rate())
	}
	// Calling Update again with identical args is an idempotent no-op, and disabling Doppler resets Rate to 1.
	pbLoopOcc.Update(l, math2d.V2(50, 0), math2d.V2(20, 0), sound.Spatial2DOptions{Doppler: true}, 0, 0)
	pbLoopOcc.Update(l, math2d.V2(50, 0), math2d.V2(20, 0), sound.Spatial2DOptions{Doppler: false}, 0, 0)
	if !near(pbLoopOcc.Rate(), 1.0) {
		t.Fatalf("after disabling Doppler via Update: rate=%v, want 1.0", pbLoopOcc.Rate())
	}
	pbLoopOcc.Stop()
}

func TestListener2DFarModeClampAndCull(t *testing.T) {
	// Inverse: near / (near + factor*(far-near))
	// near=10, far=110, factor=1 => 10 / 110
	invWantFar := float32(10.0 / 110.0)
	// near=10, far=110, factor=2 => 10 / (10 + 200) = 10/210
	invSteepWantFar := float32(10.0 / 210.0)
	// Exponential: (near / far)^factor
	// near=10, far=110, factor=2 => (10/110)^2
	expWantFar := float32(math.Pow(10.0/110.0, 2))
	// near=10, far=110, factor=1.5 => (10/110)^1.5
	exp15WantFar := float32(math.Pow(10.0/110.0, 1.5))
	// Linear: 1 - factor*(d-near)/(far-near), factor=0.5 => 0.5 at far and beyond
	linHalfWantFar := float32(0.5)

	cases := []struct {
		name    string
		l       sound.Listener2D
		wantFar float32
	}{
		{
			name:    "inverse default factor",
			l:       sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, FarMode: sound.FarModeClamp},
			wantFar: invWantFar,
		},
		{
			name:    "inverse factor 2",
			l:       sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, RolloffFactor: 2, FarMode: sound.FarModeClamp},
			wantFar: invSteepWantFar,
		},
		{
			name:    "exponential default factor",
			l:       sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffExponential, FarMode: sound.FarModeClamp},
			wantFar: expWantFar,
		},
		{
			name:    "exponential factor 1.5",
			l:       sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffExponential, RolloffFactor: 1.5, FarMode: sound.FarModeClamp},
			wantFar: exp15WantFar,
		},
		{
			name:    "linear factor 0.5",
			l:       sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffLinear, RolloffFactor: 0.5, FarMode: sound.FarModeClamp},
			wantFar: linHalfWantFar,
		},
		{
			name:    "linear default factor reaches 0",
			l:       sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffLinear, FarMode: sound.FarModeClamp},
			wantFar: 0,
		},
		{
			name:    "inverse near=0 falls back to linear with factor",
			l:       sound.Listener2D{Near: 0, Far: 100, Rolloff: sound.RolloffInverse, RolloffFactor: 0.4, FarMode: sound.FarModeClamp},
			wantFar: 0.6,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.l.Gain(math2d.V2(tc.l.Near*0.5, 0)); !near(got, 1) {
				t.Errorf("within Near: Gain = %v, want 1", got)
			}
			atFar := tc.l.Gain(math2d.V2(tc.l.Far, 0))
			if !near(atFar, tc.wantFar) {
				t.Errorf("at Far: Gain = %v, want %v", atFar, tc.wantFar)
			}
			for _, d := range []float32{tc.l.Far + 1, tc.l.Far * 5, float32(math.Inf(1))} {
				pos := math2d.V2(d, 0)
				if got := tc.l.Gain(pos); !near(got, tc.wantFar) {
					t.Errorf("d=%v: Gain = %v, want %v", d, got, tc.wantFar)
				}
				if sp := tc.l.Spatialize(pos, sound.Spatial2DOptions{}); !near(sp.Gain, tc.wantFar) {
					t.Errorf("d=%v: Spatialize.Gain = %v, want %v", d, sp.Gain, tc.wantFar)
				}
			}
			if got := tc.l.Gain(math2d.V2(float32(math.NaN()), 0)); got != 0 {
				t.Errorf("NaN pos: Gain = %v, want 0", got)
			}
		})
	}

	// Per-source Spatial2DOptions FarMode override in both directions.
	cullL := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, FarMode: sound.FarModeCull}
	farPos := math2d.V2(500, 0)
	if got := cullL.Spatialize(farPos, sound.Spatial2DOptions{}).Gain; got != 0 {
		t.Fatalf("cull listener default beyond far = %v, want 0", got)
	}
	if got := cullL.Spatialize(farPos, sound.Spatial2DOptions{FarMode: sound.FarModeClamp}).Gain; !near(got, invWantFar) {
		t.Fatalf("cull listener + Spatial2DOptions{FarMode: Clamp} = %v, want %v", got, invWantFar)
	}
	clampL := sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, FarMode: sound.FarModeClamp}
	if got := clampL.Spatialize(farPos, sound.Spatial2DOptions{HasFarMode: true, FarMode: sound.FarModeCull}).Gain; got != 0 {
		t.Fatalf("clamp listener + HasFarMode: true, FarMode: Cull = %v, want 0", got)
	}

	// Live Playback2D keeps playing beyond far at the exact far attenuation volume.
	m := startMixed(t)
	pb := m.click.Play2DOptions(cullL, farPos, audio.Voice{Loop: true, Volume: 1}, sound.Spatial2DOptions{
		FarMode: sound.FarModeClamp,
	}, sound.PlayOptions{})
	if !pb.Playing() {
		t.Fatal("Play2DOptions with FarModeClamp beyond Far did not start")
	}
	if !near(pb.Gain(), invWantFar) {
		t.Fatalf("Play2DOptions FarModeClamp beyond Far gain = %v, want %v", pb.Gain(), invWantFar)
	}
	// Moving even further keeps the exact same clamped gain.
	pb.SetPosition(math2d.V2(2000, 0))
	if !pb.Playing() || !near(pb.Gain(), invWantFar) {
		t.Fatalf("after moving farther: playing=%v gain=%v, want true and %v", pb.Playing(), pb.Gain(), invWantFar)
	}
	pb.Stop()

	// Default FarModeCull beyond Far does not start a voice.
	pbCull := m.click.Play2DOptions(cullL, farPos, audio.Voice{Loop: true, Volume: 1}, sound.Spatial2DOptions{}, sound.PlayOptions{})
	if pbCull.Playing() {
		t.Fatal("Play2DOptions with default FarModeCull beyond Far should not play")
	}
}
