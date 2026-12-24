package resource_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

const busesHeader = "type: busLayout\nversion: 1\n"

func TestBusEffectAcceptsEveryNewEffect(t *testing.T) {
	for name, effect := range map[string]string{
		"bandPass":    "bandPass: {hz: 1000, q: 2}",
		"notch":       "notch: {hz: 1000, q: 3}",
		"peakingEq":   "peakingEq: {hz: 1200, gainDb: -4, q: 1}",
		"lowShelf":    "lowShelf: {hz: 400, gainDb: 6}",
		"highShelf":   "highShelf: {hz: 6000, gainDb: -3}",
		"eq":          "eq: {bands: [{hz: 200, gainDb: 3}, {hz: 4000, gainDb: -2, q: 0.9}]}",
		"compressor":  "compressor: {thresholdDb: -18, ratio: 3, attackMs: 5, releaseMs: 120}",
		"limiter":     "limiter: {ceilingDb: -0.5}",
		"distortion":  "distortion: {shape: tanh, driveDb: 12, mix: 0.8}",
		"chorus":      "chorus: {rateHz: 0.6, depthMs: 4, mix: 0.5}",
		"phaser":      "phaser: {rateHz: 0.4, mix: 1, feedback: 0.2}",
		"pitchShift":  "pitchShift: {semitones: 5}",
		"panner":      "panner: {pan: -0.5}",
		"stereoWidth": "stereoWidth: {width: 1.6}",
		"binaural":    "binaural: {azimuthDeg: 90, elevationDeg: 15}",
	} {
		doc := busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {" + effect + "}\n"
		res, err := resource.Parse([]byte(doc))
		if err != nil {
			t.Errorf("%s: Parse refused a valid effect: %v\n%s", name, err, doc)
			continue
		}
		layout, ok := res.(*resource.BusLayout)
		if !ok {
			t.Errorf("%s: Parse returned %T", name, res)
			continue
		}
		if got := layout.Buses[0].Effects[0].Effect(); got == nil {
			t.Errorf("%s: Effect() returned nil", name)
		}
	}
}

func TestBusEffectsBuildTheSoundEffect(t *testing.T) {
	res, err := resource.Parse([]byte(busesHeader + "buses:\n  - name: master\n    effects:\n      - {distortion: {shape: clip, driveDb: 18, mix: 1}}\n      - {pitchShift: {semitones: 12}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	layout, ok := res.(*resource.BusLayout)
	if !ok || len(layout.Buses) != 1 {
		t.Fatalf("Parse returned %T", res)
	}
	var chain sound.EffectChain
	for _, e := range layout.Buses[0].Effects {
		if fx := e.Effect(); fx != nil {
			chain = append(chain, fx)
		}
	}
	samples := make([]float64, 2*24000)
	for i := range samples {
		samples[i] = math.Sin(2 * math.Pi * 440 * float64(i%12000) / 48000.0)
	}
	chain.ProcessSamples(samples, 48000, 1)
	for _, v := range samples {
		if !(math.Abs(v) <= 1.000001) {
			t.Fatalf("the chain left a peak of %v, want a bounded distortion output", v)
		}
	}
}

func TestBusEffectRefusesBadNewEffects(t *testing.T) {
	for name, effect := range map[string]string{
		"two effects":       "lowPass: {cutoffHz: 800}, gain: {factor: 1}",
		"bad shape":         "distortion: {shape: soft, driveDb: 3, mix: 1}",
		"ratio below one":   "compressor: {thresholdDb: -10, ratio: 1, attackMs: 0, releaseMs: 0}",
		"negative pan":      "panner: {pan: -2}",
		"rate at zero":      "chorus: {rateHz: 0, depthMs: 2, mix: 1}",
		"feedback too high": "phaser: {rateHz: 1, mix: 1, feedback: 1}",
		"semitones too far": "pitchShift: {semitones: 100}",
		"empty eq":          "eq: {bands: []}",
		"width too wide":    "stereoWidth: {width: 9}",
		"notch without hz":  "notch: {q: 2}",
		"neg limiter rel":   "limiter: {ceilingDb: -0.3, releaseMs: -5}",
		"bad eq band kind":  "eq: {bands: [{hz: 200, gainDb: 3, kind: bell}]}",
		"bad binaural az":   "binaural: {azimuthDeg: 200}",
		"bad binaural el":   "binaural: {elevationDeg: -95}",
	} {
		doc := busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {" + effect + "}\n"
		_, err := resource.Parse([]byte(doc))
		if err == nil {
			t.Errorf("%s: Parse accepted\n%s", name, doc)
			continue
		}
		if !strings.Contains(err.Error(), "resource: bus") {
			t.Errorf("%s: error %v does not name the bus and effect", name, err)
		}
	}
}

func TestBusLayoutSidechainValidationAndCycles(t *testing.T) {
	// Valid DAG: ambience -> music -> dialogue, plus sfx -> dialogue (diamond-like).
	valid := busesHeader + `buses:
  - name: dialogue
  - name: music
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, attackMs: 10, releaseMs: 200, sidechain: dialogue}
      - eq:
          bands:
            - {hz: 100, gainDb: -3, kind: lowShelf}
            - {hz: 3200, gainDb: 2, q: 1.2}
            - {hz: 8000, gainDb: 1.5, kind: highShelf}
  - name: ambience
    effects:
      - compressor: {thresholdDb: -18, ratio: 3, sidechain: music}
  - name: master
    effects:
      - limiter: {ceilingDb: -0.3, releaseMs: 50}
`
	res, err := resource.Parse([]byte(valid))
	if err != nil {
		t.Fatalf("Parse valid sidechain DAG: %v", err)
	}
	layout := res.(*resource.BusLayout)

	// Verify deterministic lossless round-trip.
	enc1, err := resource.Encode(layout)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	res2, err := resource.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := resource.Encode(res2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// End-to-end ApplySoftware sidechain ducking test.
	sm := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	layout.ApplySoftware(sm)
	const blockSamples = 256 * 2
	musicIn := make([]float32, blockSamples)
	dlgIn := make([]float32, blockSamples)
	for f := range 256 {
		m := float32(0.5 * math.Sin(2*math.Pi*220*float64(f)/48000))
		d := float32(0.9 * math.Sin(2*math.Pi*660*float64(f)/48000))
		musicIn[f*2], musicIn[f*2+1] = m, m
		dlgIn[f*2], dlgIn[f*2+1] = d, d
	}
	dst := make([]float32, blockSamples)
	var sumQuiet, sumDucked float64
	for range 15 {
		clear(dst)
		sm.MixBuses(dst, map[string][]float32{"music": musicIn})
	}
	for _, v := range dst {
		sumQuiet += float64(v) * float64(v)
	}
	for range 20 {
		clear(dst)
		sm.MixBuses(dst, map[string][]float32{"music": musicIn, "dialogue": dlgIn})
	}
	for i, v := range dst {
		mOnly := float64(v - dlgIn[i])
		sumDucked += mOnly * mOnly
	}
	if !(sumDucked < sumQuiet*0.4) {
		t.Fatalf("BusLayout.ApplySoftware did not duck music under dialogue: quiet=%v ducked=%v", sumQuiet, sumDucked)
	}

	// Invalid sidechain cases: missing bus, self-cycle, 2-cycle, 3-cycle.
	badCases := map[string]struct {
		doc   string
		field string
	}{
		"missing bus": {
			doc: busesHeader + `buses:
  - name: music
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: missing}
`,
			field: "buses[0].effects[0].compressor.sidechain",
		},
		"self sidechain": {
			doc: busesHeader + `buses:
  - name: music
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: music}
`,
			field: "buses[0].effects[0].compressor.sidechain",
		},
		"two bus cycle": {
			doc: busesHeader + `buses:
  - name: a
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: b}
  - name: b
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: a}
`,
			field: ".compressor.sidechain",
		},
		"three bus cycle": {
			doc: busesHeader + `buses:
  - name: a
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: b}
  - name: b
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: c}
  - name: c
    effects:
      - compressor: {thresholdDb: -20, ratio: 4, sidechain: a}
`,
			field: ".compressor.sidechain",
		},
	}
	for name, tc := range badCases {
		_, err := resource.Parse([]byte(tc.doc))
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
}

func TestBusLayoutRefusesUnknownEffectFields(t *testing.T) {
	docs := map[string]string{
		"unknown effect arm":       busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {flanger: {rateHz: 1}}\n",
		"unknown compressor field": busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {compressor: {thresholdDb: -20, ratio: 4, knee: 3}}\n",
		"unknown limiter field":    busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {limiter: {ceilingDb: -0.3, lookaheadMs: 5}}\n",
		"unknown eq band field":    busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {eq: {bands: [{hz: 100, gainDb: 3, slope: 12}]}}\n",
		"unknown distortion field": busesHeader + "buses:\n  - name: sfx\n    effects:\n      - {distortion: {shape: clip, tone: 0.5}}\n",
	}
	for name, doc := range docs {
		if _, err := resource.Parse([]byte(doc)); err == nil {
			t.Errorf("%s: Parse accepted unknown field", name)
		}
	}
}

func TestBusLayoutSpatialModeAndBinauralApply(t *testing.T) {
	doc := busesHeader + `spatialMode: hrtf
buses:
  - name: sfx
    effects:
      - binaural:
          azimuthDeg: 90
          elevationDeg: 15
`
	res, err := resource.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse HRTF busLayout: %v", err)
	}
	layout := res.(*resource.BusLayout)
	if layout.SpatialMode != "hrtf" {
		t.Fatalf("SpatialMode = %q, want hrtf", layout.SpatialMode)
	}
	enc1, err := resource.Encode(layout)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	res2, err := resource.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := resource.Encode(res2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	sm := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	layout.ApplySoftware(sm)
	if !sm.HeadphoneMode() || sm.SpatialMode() != sound.SpatialModeHRTF {
		t.Fatalf("ApplySoftware did not set SpatialModeHRTF: headphone=%v mode=%v", sm.HeadphoneMode(), sm.SpatialMode())
	}

	// Invalid spatialMode is rejected with field path "spatialMode".
	badDoc := busesHeader + "spatialMode: quad\n"
	_, err = resource.Parse([]byte(badDoc))
	if err == nil {
		t.Fatal("Parse accepted invalid spatialMode")
	}
	le, ok := loaderr.As(err)
	if !ok || le.Field != "spatialMode" {
		t.Fatalf("invalid spatialMode err = %v, want loaderr on spatialMode", err)
	}
}
