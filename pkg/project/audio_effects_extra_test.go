package project_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func effectFile(effect project.Effect) *project.File {
	return &project.File{
		Version:    project.CurrentVersion,
		Name:       "Demo",
		ID:         "dev.nsgo.demo",
		AppVersion: "0.1.0",
		Window:     project.Window{Width: 640, Height: 360},
		Audio:      &project.Audio{Buses: []project.Bus{{Name: "sfx", Effects: []project.Effect{effect}}}},
	}
}

func TestProjectAcceptsEveryNewAudioEffect(t *testing.T) {
	for name, effect := range map[string]project.Effect{
		"bandPass":    {BandPass: &project.BandFilter{Hz: 1000, Q: 2}},
		"notch":       {Notch: &project.BandFilter{Hz: 1000, Q: 3}},
		"peakingEq":   {PeakingEQ: &project.GainFilter{Hz: 1200, GainDB: -4, Q: 1}},
		"lowShelf":    {LowShelf: &project.GainFilter{Hz: 400, GainDB: 6}},
		"highShelf":   {HighShelf: &project.GainFilter{Hz: 6000, GainDB: -3}},
		"eq":          {EQ: &project.EQ{Bands: []project.EQBand{{Hz: 200, GainDB: 3}, {Hz: 4000, GainDB: -2, Q: 0.9}}}},
		"compressor":  {Compressor: &project.Compressor{ThresholdDB: -18, Ratio: 3, AttackMs: 5, ReleaseMs: 120}},
		"limiter":     {Limiter: &project.Limiter{CeilingDB: -0.5}},
		"distortion":  {Distortion: &project.Distortion{Shape: "tanh", DriveDB: 12, Mix: 0.8}},
		"chorus":      {Chorus: &project.Chorus{RateHz: 0.6, DepthMs: 4, Mix: 0.5}},
		"phaser":      {Phaser: &project.Phaser{RateHz: 0.4, Mix: 1, Feedback: 0.2}},
		"pitchShift":  {PitchShift: &project.PitchShift{Semitones: 5}},
		"panner":      {Panner: &project.Panner{Pan: -0.5}},
		"stereoWidth": {StereoWidth: &project.StereoWidth{Width: 1.6}},
	} {
		if err := project.Validate(effectFile(effect)); err != nil {
			t.Errorf("%s: Validate refused a valid effect: %v", name, err)
			continue
		}
		if got := effect.BusEffect(); got == nil {
			t.Errorf("%s: BusEffect() returned nil", name)
		}
	}
}

func TestProjectRefusesBadNewAudioEffects(t *testing.T) {
	for name, tc := range map[string]struct {
		effect project.Effect
		field  string
	}{
		"ratio at one":      {project.Effect{Compressor: &project.Compressor{ThresholdDB: -10, Ratio: 1}}, "compressor.ratio"},
		"unknown shape":     {project.Effect{Distortion: &project.Distortion{Shape: "soft", Mix: 1}}, "distortion.shape"},
		"pan past one":      {project.Effect{Panner: &project.Panner{Pan: 2}}, "panner.pan"},
		"width past four":   {project.Effect{StereoWidth: &project.StereoWidth{Width: 9}}, "stereoWidth.width"},
		"empty eq":          {project.Effect{EQ: &project.EQ{}}, "eq.bands"},
		"semitones too far": {project.Effect{PitchShift: &project.PitchShift{Semitones: 100}}, "pitchShift.semitones"},
		"chorus at zero":    {project.Effect{Chorus: &project.Chorus{RateHz: 0, Mix: 1}}, "chorus"},
		"notch without hz":  {project.Effect{Notch: &project.BandFilter{Q: 2}}, "notch"},
		"neg limiter rel":   {project.Effect{Limiter: &project.Limiter{CeilingDB: -0.3, ReleaseMs: -1}}, "limiter.releaseMs"},
		"bad eq band kind":  {project.Effect{EQ: &project.EQ{Bands: []project.EQBand{{Hz: 100, GainDB: 3, Kind: "bell"}}}}, "eq.bands[0].kind"},
	} {
		err := project.Validate(effectFile(tc.effect))
		if err == nil {
			t.Errorf("%s: Validate accepted it", name)
			continue
		}
		if !strings.Contains(err.Error(), tc.field) {
			t.Errorf("%s: error %v does not name %s", name, err, tc.field)
		}
	}
}

func TestNewAudioEffectsRunInABusChain(t *testing.T) {
	f := effectFile(project.Effect{})
	f.Audio.Buses[0].Effects = []project.Effect{
		{Distortion: &project.Distortion{Shape: "clip", DriveDB: 18, Mix: 1}},
		{PitchShift: &project.PitchShift{Semitones: 12}},
		{Limiter: &project.Limiter{CeilingDB: -3}},
	}
	if err := project.Validate(f); err != nil {
		t.Fatal(err)
	}
	var chain sound.EffectChain
	for _, e := range f.Audio.Buses[0].Effects {
		chain = append(chain, e.BusEffect())
	}
	samples := make([]float64, 24000)
	for i := range samples {
		samples[i] = math.Sin(2 * math.Pi * 440 * float64(i) / 48000.0)
	}
	chain.ProcessSamples(samples, 48000, 1)
	for _, v := range samples {
		if !(math.Abs(v) <= 1.000001) {
			t.Fatalf("the chain left %v, want a bounded output", v)
		}
	}
}

func TestCloneKeepsNewAudioEffects(t *testing.T) {
	f := effectFile(project.Effect{Chorus: &project.Chorus{RateHz: 0.5, Mix: 1}})
	f.Audio.Buses[0].Effects = append(f.Audio.Buses[0].Effects,
		project.Effect{Panner: &project.Panner{Pan: -1}},
		project.Effect{Limiter: &project.Limiter{CeilingDB: -0.3, ReleaseMs: 50}},
		project.Effect{EQ: &project.EQ{Bands: []project.EQBand{{Hz: 100, GainDB: -3, Kind: "lowShelf"}, {Hz: 8000, GainDB: 2, Kind: "highShelf"}}}},
	)
	clone := f.Clone()
	if len(clone.Audio.Buses[0].Effects) != 4 || clone.Audio.Buses[0].Effects[0].Chorus == nil || clone.Audio.Buses[0].Effects[1].Panner == nil {
		t.Fatalf("clone kept %+v", clone.Audio.Buses[0].Effects)
	}
	if clone.Audio.Buses[0].Effects[0].Chorus == f.Audio.Buses[0].Effects[0].Chorus {
		t.Fatal("clone shared the chorus pointer")
	}
	if clone.Audio.Buses[0].Effects[2].Limiter.ReleaseMs != 50 {
		t.Fatalf("clone lost limiter releaseMs: %+v", clone.Audio.Buses[0].Effects[2].Limiter)
	}
	if clone.Audio.Buses[0].Effects[3].EQ.Bands[0].Kind != "lowShelf" {
		t.Fatalf("clone lost eq band kind: %+v", clone.Audio.Buses[0].Effects[3].EQ.Bands)
	}
	clone.Audio.Buses[0].Effects[3].EQ.Bands[0].Kind = "highShelf"
	if f.Audio.Buses[0].Effects[3].EQ.Bands[0].Kind != "lowShelf" {
		t.Fatal("clone shared EQ.Bands backing slice")
	}
}

func TestProjectAudioEffectsRoundTripSidechainAndUnknownFields(t *testing.T) {
	const header = "version: 2\nname: Demo\nid: dev.nsgo.demo\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"
	validYAML := header + `audio:
  buses:
    - name: dialogue
    - name: music
      effects:
        - compressor: {thresholdDb: -20, ratio: 4, attackMs: 10, releaseMs: 200, sidechain: dialogue}
        - eq:
            bands:
              - {hz: 100, gainDb: -3, kind: lowShelf}
              - {hz: 3200, gainDb: 2, q: 1.2}
              - {hz: 8000, gainDb: 1.5, kind: highShelf}
        - bandPass: {hz: 1000, q: 2}
        - notch: {hz: 2400, q: 3}
        - chorus: {rateHz: 0.6, depthMs: 4, mix: 0.5}
        - phaser: {rateHz: 0.4, mix: 0.8, feedback: 0.2}
        - distortion: {shape: tanh, driveDb: 8, mix: 0.5}
        - pitchShift: {semitones: 3}
        - panner: {pan: -0.25}
        - stereoWidth: {width: 1.4}
    - name: master
      effects:
        - limiter: {ceilingDb: -0.3, releaseMs: 50}
`
	f, err := project.Parse([]byte(validYAML))
	if err != nil {
		t.Fatalf("Parse valid game.yaml: %v", err)
	}
	enc1, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	f2, err := project.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := project.Encode(f2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("game.yaml round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// End-to-end ConfigureSoftwareMixer sidechain ducking test.
	duckYAML := header + `audio:
  buses:
    - name: dialogue
    - name: music
      effects:
        - compressor: {thresholdDb: -24, ratio: 8, attackMs: 5, releaseMs: 60, sidechain: dialogue}
`
	df, err := project.Parse([]byte(duckYAML))
	if err != nil {
		t.Fatalf("Parse duckYAML: %v", err)
	}
	sm := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	df.ConfigureSoftwareMixer(sm)
	const blockSamples = 256 * 2
	musicIn := make([]float32, blockSamples)
	dlgIn := make([]float32, blockSamples)
	for i := range 256 {
		m := float32(0.5 * math.Sin(2*math.Pi*220*float64(i)/48000))
		d := float32(0.9 * math.Sin(2*math.Pi*660*float64(i)/48000))
		musicIn[i*2], musicIn[i*2+1] = m, m
		dlgIn[i*2], dlgIn[i*2+1] = d, d
	}
	dst := make([]float32, blockSamples)
	for range 10 {
		clear(dst)
		sm.MixBuses(dst, map[string][]float32{"music": musicIn})
	}
	var sumQuiet float64
	for _, v := range dst {
		sumQuiet += float64(v) * float64(v)
	}
	for range 20 {
		clear(dst)
		sm.MixBuses(dst, map[string][]float32{"music": musicIn, "dialogue": dlgIn})
	}
	var sumDucked float64
	for i, v := range dst {
		mOnly := float64(v - dlgIn[i])
		sumDucked += mOnly * mOnly
	}
	if !(sumDucked < sumQuiet*0.4) {
		t.Fatalf("ConfigureSoftwareMixer did not duck music under dialogue: quiet=%v ducked=%v", sumQuiet, sumDucked)
	}

	// Sidechain validation errors: missing bus, self-cycle, 2-bus cycle, 3-bus cycle.
	badSidechains := map[string]struct {
		yaml  string
		field string
	}{
		"missing bus": {
			yaml:  header + "audio:\n  buses:\n    - name: music\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: missing}\n",
			field: "audio.buses[0].effects[0].compressor.sidechain",
		},
		"self cycle": {
			yaml:  header + "audio:\n  buses:\n    - name: music\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: music}\n",
			field: "audio.buses[0].effects[0].compressor.sidechain",
		},
		"two bus cycle": {
			yaml:  header + "audio:\n  buses:\n    - name: a\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: b}\n    - name: b\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: a}\n",
			field: ".compressor.sidechain",
		},
		"three bus cycle": {
			yaml:  header + "audio:\n  buses:\n    - name: a\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: b}\n    - name: b\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: c}\n    - name: c\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, sidechain: a}\n",
			field: ".compressor.sidechain",
		},
	}
	for name, tc := range badSidechains {
		_, err := project.Parse([]byte(tc.yaml))
		if err == nil {
			t.Errorf("%s: Parse accepted invalid sidechain", name)
			continue
		}
		le, ok := loaderr.As(err)
		if !ok {
			t.Errorf("%s: expected *loaderr.Error, got %T: %v", name, err, err)
			continue
		}
		if !strings.Contains(le.Field, tc.field) {
			t.Errorf("%s: loaderr.Field = %q, want substring %q", name, le.Field, tc.field)
		}
	}

	// Unknown-field refusal tests on audio effects.
	unknownDocs := map[string]string{
		"unknown effect arm":       header + "audio:\n  buses:\n    - name: sfx\n      effects:\n        - flanger: {rateHz: 1}\n",
		"unknown compressor field": header + "audio:\n  buses:\n    - name: sfx\n      effects:\n        - compressor: {thresholdDb: -20, ratio: 4, knee: 3}\n",
		"unknown limiter field":    header + "audio:\n  buses:\n    - name: sfx\n      effects:\n        - limiter: {ceilingDb: -0.3, lookaheadMs: 5}\n",
		"unknown eq band field":    header + "audio:\n  buses:\n    - name: sfx\n      effects:\n        - eq: {bands: [{hz: 100, gainDb: 3, slope: 12}]}\n",
	}
	for name, doc := range unknownDocs {
		if _, err := project.Parse([]byte(doc)); err == nil {
			t.Errorf("%s: Parse accepted unknown field", name)
		}
	}
}
