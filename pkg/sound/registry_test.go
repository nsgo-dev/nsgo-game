package sound_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

type scaleEffect struct {
	factor float64
}

func (s scaleEffect) ProcessSamples(samples []float64, _, _ int) {
	for i := range samples {
		samples[i] *= s.factor
	}
}

func TestRegisterEffectAndBuild(t *testing.T) {
	const name = "testfxkit.scale"
	err := sound.RegisterEffect(name, func(params map[string]any) (sound.BusEffect, error) {
		raw, ok := params["factor"]
		if !ok {
			return nil, errors.New("missing factor")
		}
		var factor float64
		switch v := raw.(type) {
		case int:
			factor = float64(v)
		case float64:
			factor = v
		default:
			return nil, errors.New("factor must be numeric")
		}
		if !(factor >= 0) {
			return nil, errors.New("factor must be non-negative")
		}
		// Mutate the map received by the factory to verify callers' maps are isolated.
		params["mutated"] = true
		return scaleEffect{factor: factor}, nil
	})
	if err != nil {
		t.Fatalf("RegisterEffect(%q): %v", name, err)
	}

	if _, ok := sound.LookupEffect(name); !ok {
		t.Fatalf("LookupEffect(%q) = false, want true", name)
	}
	if !slices.Contains(sound.RegisteredEffects(), name) {
		t.Fatalf("RegisteredEffects() = %v, missing %q", sound.RegisteredEffects(), name)
	}

	// Duplicate registration fails.
	if err := sound.RegisterEffect(name, func(map[string]any) (sound.BusEffect, error) { return scaleEffect{factor: 1}, nil }); err == nil {
		t.Fatalf("duplicate RegisterEffect(%q) succeeded, want error", name)
	}

	params := map[string]any{"factor": 0.5}
	fx, err := sound.BuildEffect(name, params)
	if err != nil {
		t.Fatalf("BuildEffect(%q): %v", name, err)
	}
	if _, leaked := params["mutated"]; leaked {
		t.Fatal("factory mutation leaked into caller params map")
	}

	samples := []float64{0.8, -0.4}
	fx.ProcessSamples(samples, 48000, 2)
	if samples[0] != 0.4 || samples[1] != -0.2 {
		t.Fatalf("ProcessSamples = %v, want [0.4 -0.2]", samples)
	}

	// Bad params fail via factory.
	if _, err := sound.BuildEffect(name, map[string]any{"factor": -1}); err == nil || !strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("BuildEffect bad params = %v, want non-negative error", err)
	}
}

func TestRegisterEffectValidation(t *testing.T) {
	noopFactory := func(map[string]any) (sound.BusEffect, error) { return sound.Gain(1), nil }
	cases := []struct {
		name    string
		id      string
		factory sound.EffectFactory
		want    string
	}{
		{"empty name", "", noopFactory, "namespaced"},
		{"no dot", "compressor", noopFactory, "built-in"},
		{"built-in lowPass", "lowPass", noopFactory, "built-in"},
		{"built-in custom", "custom", noopFactory, "built-in"},
		{"unqualified custom name", "myeffect", noopFactory, "namespaced"},
		{"empty prefix", ".comp", noopFactory, "plugin prefix"},
		{"uppercase prefix", "DynaKit.comp", noopFactory, "plugin prefix"},
		{"leading dash prefix", "-dyna.comp", noopFactory, "plugin prefix"},
		{"empty local", "dynakit.", noopFactory, "local name"},
		{"double dot", "dynakit..comp", noopFactory, "local name"},
		{"space in local", "dynakit.bad name", noopFactory, "local name"},
		{"nil factory", "dynakit.nilfact", nil, "nil"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sound.RegisterEffect(tc.id, tc.factory)
			if err == nil {
				t.Fatalf("RegisterEffect(%q) succeeded, want error containing %q", tc.id, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RegisterEffect(%q) = %q, want substring %q", tc.id, err.Error(), tc.want)
			}
		})
	}
}

func TestBuildEffectMissingNamesPlugin(t *testing.T) {
	_, err := sound.BuildEffect("missingkit.saturation", nil)
	if err == nil {
		t.Fatal("BuildEffect succeeded for unregistered effect")
	}
	if !strings.Contains(err.Error(), "missingkit.saturation") || !strings.Contains(err.Error(), "missingkit") {
		t.Fatalf("BuildEffect error = %q, want effect name and plugin prefix", err.Error())
	}

	// Nil-returning factory is refused.
	if err := sound.RegisterEffect("testnilfx.returnsNil", func(map[string]any) (sound.BusEffect, error) { return nil, nil }); err != nil {
		t.Fatalf("RegisterEffect: %v", err)
	}
	if _, err := sound.BuildEffect("testnilfx.returnsNil", nil); err == nil || !strings.Contains(err.Error(), "returned nil") {
		t.Fatalf("BuildEffect nil factory return = %v, want returned nil error", err)
	}
}

func TestEffectRegistryConcurrentReads(t *testing.T) {
	const name = "testracefx.gain"
	if err := sound.RegisterEffect(name, func(map[string]any) (sound.BusEffect, error) {
		return sound.Gain(0.5), nil
	}); err != nil {
		t.Fatalf("RegisterEffect: %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if _, ok := sound.LookupEffect(name); !ok {
					t.Errorf("LookupEffect(%q) = false", name)
				}
				if _, err := sound.BuildEffect(name, map[string]any{"k": 1}); err != nil {
					t.Errorf("BuildEffect(%q): %v", name, err)
				}
				_ = sound.RegisteredEffects()
			}
		}()
	}
	wg.Wait()
}
