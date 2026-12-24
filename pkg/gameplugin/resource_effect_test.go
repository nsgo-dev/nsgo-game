package gameplugin

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

const testLootTableKind resource.Kind = "lootkit.table"

type testLootTable struct {
	resource.Header `yaml:",inline"`
	Drops           []string `yaml:"drops,omitempty"`
}

func (l *testLootTable) Kind() resource.Kind { return testLootTableKind }

func (l *testLootTable) Validate() error {
	if l == nil {
		return errors.New("lootkit: nil table")
	}
	return l.Header.Validate(testLootTableKind)
}

type testPluginGainFX struct{ scale float64 }

func (g testPluginGainFX) ProcessSamples(samples []float64, _, _ int) {
	for i := range samples {
		samples[i] *= g.scale
	}
}

func testAudioLootPlugin() Plugin {
	return Plugin{
		Name:   "lootkit",
		Module: "example.com/lootkit",
		API:    APIVersion,
		ResourceKinds: []resource.KindSpec{{
			Kind: testLootTableKind,
			New:  func(h resource.Header) resource.Resource { return &testLootTable{Header: h} },
		}},
		BusEffects: map[string]sound.EffectFactory{
			"lootkit.attenuate": func(params map[string]any) (sound.BusEffect, error) {
				raw, ok := params["scale"]
				if !ok {
					return nil, errors.New("scale is required")
				}
				var scale float64
				switch v := raw.(type) {
				case int:
					scale = float64(v)
				case float64:
					scale = v
				default:
					return nil, errors.New("scale must be numeric")
				}
				if !(scale >= 0) || !(scale <= 1) {
					return nil, errors.New("scale must be in [0, 1]")
				}
				return testPluginGainFX{scale: scale}, nil
			},
		},
	}
}

func TestInstallResourceKindAndBusEffectEndToEnd(t *testing.T) {
	h1 := newFullHost()
	if err := Install(h1, testAudioLootPlugin()); err != nil {
		t.Fatalf("Install: %v", err)
	}

	// Re-installing the same plugin on a fresh host is an idempotent no-op for global registries.
	h2 := newFullHost()
	if err := Install(h2, testAudioLootPlugin()); err != nil {
		t.Fatalf("second Install on fresh host: %v", err)
	}

	// Load and reload the plugin resource kind through resource.Library.
	raw := []byte("type: lootkit.table\nversion: 1\ndrops:\n  - potion\n  - coin\n")
	lib := resource.NewLibrary(fstest.MapFS{
		"loot/chest.table.yaml": &fstest.MapFile{Data: raw},
	})
	tbl, err := resource.LoadAs[*testLootTable](lib, "loot/chest.table.yaml")
	if err != nil {
		t.Fatalf("LoadAs[*testLootTable]: %v", err)
	}
	if len(tbl.Drops) != 2 || tbl.Drops[0] != "potion" {
		t.Fatalf("loaded drops = %v, want [potion coin]", tbl.Drops)
	}
	if _, err := lib.Reload("loot/chest.table.yaml", []byte("type: lootkit.table\nversion: 1\ndrops:\n  - gem\n")); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if len(tbl.Drops) != 1 || tbl.Drops[0] != "gem" {
		t.Fatalf("reloaded drops = %v, want [gem]", tbl.Drops)
	}

	// Load and run the plugin bus effect via resource.BusLayout.
	busDoc := []byte("type: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - custom:\n          type: lootkit.attenuate\n          params:\n            scale: 0.25\n")
	layout, err := resource.ParseAs[*resource.BusLayout](busDoc)
	if err != nil {
		t.Fatalf("ParseAs[*resource.BusLayout]: %v", err)
	}
	samples := []float64{0.8, -0.4}
	layout.Buses[0].Chain().ProcessSamples(samples, 48000, 2)
	if samples[0] != 0.2 || samples[1] != -0.1 {
		t.Fatalf("busLayout custom effect samples = %v, want [0.2 -0.1]", samples)
	}

	// Load and run the same plugin bus effect via game.yaml (project.Parse).
	projDoc := []byte(`version: 2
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
        - custom:
            type: lootkit.attenuate
            params:
              scale: 0.5
`)
	pf, err := project.Parse(projDoc)
	if err != nil {
		t.Fatalf("project.Parse: %v", err)
	}
	projSamples := []float64{0.6, -0.2}
	pf.Audio.Buses[0].Chain().ProcessSamples(projSamples, 48000, 2)
	if projSamples[0] != 0.3 || projSamples[1] != -0.1 {
		t.Fatalf("project custom effect samples = %v, want [0.3 -0.1]", projSamples)
	}
}

func TestInstallResourceKindAndBusEffectConflictsAndAtomicity(t *testing.T) {
	// Ensure lootkit is installed first.
	hBase := newFullHost()
	if err := Install(hBase, testAudioLootPlugin()); err != nil {
		t.Fatalf("base Install: %v", err)
	}

	t.Run("cross-plugin resource kind conflict leaves nothing registered", func(t *testing.T) {
		h := newFullHost()
		p := Plugin{
			Name:   "rival-res",
			Module: "example.com/rival-res",
			API:    APIVersion,
			ResourceKinds: []resource.KindSpec{
				{Kind: "rival-res.unique", New: func(h resource.Header) resource.Resource { return &rivalUniqueRes{Header: h} }},
				{Kind: testLootTableKind, New: func(h resource.Header) resource.Resource { return &testLootTable{Header: h} }},
			},
			BusEffects: map[string]sound.EffectFactory{
				"rival-res.unique": func(map[string]any) (sound.BusEffect, error) { return sound.Gain(1), nil },
			},
		}
		if err := Install(h, p); !errors.Is(err, ErrConflict) {
			t.Fatalf("Install = %v, want ErrConflict", err)
		}
		assertHostEmpty(t, h)
		if _, exists := resource.LookupKind("rival-res.unique"); exists {
			t.Fatal("rival-res.unique resource kind registered despite conflict")
		}
		if _, exists := sound.LookupEffect("rival-res.unique"); exists {
			t.Fatal("rival-res.unique bus effect registered despite conflict")
		}
	})

	t.Run("cross-plugin bus effect conflict does not register sibling resource kind", func(t *testing.T) {
		h := newFullHost()
		p := Plugin{
			Name:   "rival-fx",
			Module: "example.com/rival-fx",
			API:    APIVersion,
			ResourceKinds: []resource.KindSpec{{
				Kind: "atomickit.res",
				New:  func(h resource.Header) resource.Resource { return &atomicPluginRes{Header: h} },
			}},
			BusEffects: map[string]sound.EffectFactory{
				"lootkit.attenuate": func(map[string]any) (sound.BusEffect, error) { return sound.Gain(1), nil },
			},
		}
		if err := Install(h, p); !errors.Is(err, ErrConflict) {
			t.Fatalf("Install = %v, want ErrConflict", err)
		}
		assertHostEmpty(t, h)
		if _, exists := resource.LookupKind("atomickit.res"); exists {
			t.Fatal("atomickit.res registered despite bus effect conflict")
		}
	})

	t.Run("direct registration outside Install causes conflict", func(t *testing.T) {
		if err := sound.RegisterEffect("directfx.gain", func(map[string]any) (sound.BusEffect, error) {
			return sound.Gain(1), nil
		}); err != nil {
			t.Fatalf("direct sound.RegisterEffect: %v", err)
		}
		h := newFullHost()
		p := Plugin{
			Name:   "directfx",
			Module: "example.com/directfx",
			API:    APIVersion,
			BusEffects: map[string]sound.EffectFactory{
				"directfx.gain": func(map[string]any) (sound.BusEffect, error) { return sound.Gain(1), nil },
			},
		}
		if err := Install(h, p); !errors.Is(err, ErrConflict) {
			t.Fatalf("Install = %v, want ErrConflict", err)
		}
		assertHostEmpty(t, h)
	})

	t.Run("invalid resource kind and bus effect specs fail pre-flight", func(t *testing.T) {
		cases := []struct {
			name string
			p    Plugin
		}{
			{"non-namespaced resource kind", Plugin{
				Name: "badres", API: APIVersion,
				ResourceKinds: []resource.KindSpec{{Kind: "plain", New: func(h resource.Header) resource.Resource { return &testLootTable{Header: h} }}},
			}},
			{"built-in resource kind", Plugin{
				Name: "badres2", API: APIVersion,
				ResourceKinds: []resource.KindSpec{{Kind: resource.KindMaterial, New: func(h resource.Header) resource.Resource { return &testLootTable{Header: h} }}},
			}},
			{"nil resource constructor", Plugin{
				Name: "badres3", API: APIVersion,
				ResourceKinds: []resource.KindSpec{{Kind: "badres3.item", New: nil}},
			}},
			{"non-namespaced bus effect", Plugin{
				Name: "badfx", API: APIVersion,
				BusEffects: map[string]sound.EffectFactory{"plain": func(map[string]any) (sound.BusEffect, error) { return sound.Gain(1), nil }},
			}},
			{"built-in bus effect", Plugin{
				Name: "badfx2", API: APIVersion,
				BusEffects: map[string]sound.EffectFactory{"lowPass": func(map[string]any) (sound.BusEffect, error) { return sound.Gain(1), nil }},
			}},
			{"nil bus effect factory", Plugin{
				Name: "badfx3", API: APIVersion,
				BusEffects: map[string]sound.EffectFactory{"badfx3.comp": nil},
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := newFullHost()
				if err := Install(h, tc.p); !errors.Is(err, ErrInvalidPlugin) {
					t.Fatalf("Install = %v, want ErrInvalidPlugin", err)
				}
				assertHostEmpty(t, h)
			})
		}
	})
}

type atomicPluginRes struct {
	resource.Header `yaml:",inline"`
}

func (a *atomicPluginRes) Kind() resource.Kind { return "atomickit.res" }
func (a *atomicPluginRes) Validate() error     { return a.Header.Validate("atomickit.res") }

type rivalUniqueRes struct {
	resource.Header `yaml:",inline"`
}

func (r *rivalUniqueRes) Kind() resource.Kind { return "rival-res.unique" }
func (r *rivalUniqueRes) Validate() error     { return r.Header.Validate("rival-res.unique") }
