package project_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

type projCustomGain struct{ gain float64 }

func (g projCustomGain) ProcessSamples(samples []float64, _, _ int) {
	for i := range samples {
		samples[i] *= g.gain
	}
}

func TestProjectCustomBusEffectParseEncodeAndRuntime(t *testing.T) {
	const fxName = "projdynakit.compressor"
	if err := sound.RegisterEffect(fxName, func(params map[string]any) (sound.BusEffect, error) {
		raw, ok := params["ratio"]
		if !ok {
			return nil, loaderr.Errorf("ratio", "set ratio above 1", "ratio is required")
		}
		var ratio float64
		switch v := raw.(type) {
		case int:
			ratio = float64(v)
		case float64:
			ratio = v
		default:
			return nil, loaderr.Errorf("ratio", "set ratio to a number above 1", "ratio must be numeric")
		}
		if ratio <= 1 {
			return nil, loaderr.Errorf("ratio", "set ratio above 1", "ratio %v must be above 1", ratio)
		}
		return projCustomGain{gain: 1 / ratio}, nil
	}); err != nil {
		t.Fatalf("RegisterEffect: %v", err)
	}

	input := []byte(`version: 2
name: Demo
id: dev.nsgo.demo
appVersion: 0.1.0
window:
  width: 640
  height: 360
audio:
  buses:
    - name: sfx
      effects:
        - lowPass: {cutoffHz: 800}
        - custom:
            type: projdynakit.compressor
            params:
              thresholdDb: -18
              ratio: 4
              nested:
                z: 1
                a: 2
`)
	f, err := project.Parse(input)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// BusEffect and Chain build and run the custom effect.
	chain := f.Audio.Buses[0].Chain()
	if len(chain) != 2 {
		t.Fatalf("len(Chain) = %d, want 2", len(chain))
	}
	samples := []float64{0.8, -0.4}
	chain[1].ProcessSamples(samples, 48000, 2)
	if samples[0] != 0.2 || samples[1] != -0.1 {
		t.Fatalf("custom effect ProcessSamples = %v, want [0.2 -0.1]", samples)
	}

	// Deterministic encoding sorts params keys (including nested maps) and round-trips identically.
	encoded, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	wantSub := "        - custom:\n            type: projdynakit.compressor\n            params:\n              nested:\n                a: 2\n                z: 1\n              ratio: 4\n              thresholdDb: -18\n"
	if !strings.Contains(string(encoded), wantSub) {
		t.Fatalf("Encode did not sort custom params deterministically:\n%s", encoded)
	}
	reparsed, err := project.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	reencoded, err := project.Encode(reparsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(reencoded, encoded) {
		t.Fatalf("round-trip mismatch:\n--- first\n%s\n--- second\n%s", encoded, reencoded)
	}

	// Clone deep-copies CustomEffect and its nested Params.
	clone := f.Clone()
	clone.Audio.Buses[0].Effects[1].Custom.Params["ratio"] = 8
	clone.Audio.Buses[0].Effects[1].Custom.Params["nested"].(map[string]any)["a"] = 99
	if f.Audio.Buses[0].Effects[1].Custom.Params["ratio"] != 4 {
		t.Fatal("Clone shared Custom.Params map")
	}
	if f.Audio.Buses[0].Effects[1].Custom.Params["nested"].(map[string]any)["a"] != 2 {
		t.Fatal("Clone shared nested Custom.Params map")
	}
}

func TestProjectCustomBusEffectValidationErrors(t *testing.T) {
	base := `version: 2
name: Demo
id: dev.nsgo.demo
appVersion: 0.1.0
window:
  width: 640
  height: 360
audio:
  buses:
    - name: sfx
      effects:
`
	t.Run("bad params report field path", func(t *testing.T) {
		doc := []byte(base + "        - custom:\n            type: projdynakit.compressor\n            params:\n              ratio: 0.5\n")
		_, err := project.Parse(doc)
		if err == nil {
			t.Fatal("Parse accepted bad custom params")
		}
		loaderrtest.ExpectField(t, err, "", doc, "audio.buses[0].effects[0].custom.params.ratio")
	})

	t.Run("unregistered effect names plugin prefix", func(t *testing.T) {
		doc := []byte(base + "        - custom:\n            type: absentkit.shaper\n")
		_, err := project.Parse(doc)
		if err == nil {
			t.Fatal("Parse accepted unregistered custom effect")
		}
		if !strings.Contains(err.Error(), "absentkit.shaper") || !strings.Contains(err.Error(), "absentkit") {
			t.Fatalf("error = %q, want effect name and plugin prefix", err.Error())
		}
		loaderrtest.ExpectField(t, err, "", doc, "audio.buses[0].effects[0].custom.type")
	})

	t.Run("empty custom type", func(t *testing.T) {
		doc := []byte(base + "        - custom:\n            params: {ratio: 2}\n")
		_, err := project.Parse(doc)
		if err == nil {
			t.Fatal("Parse accepted empty custom type")
		}
		loaderrtest.ExpectField(t, err, "", doc, "audio.buses[0].effects[0].custom.type")
	})
}
