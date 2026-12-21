package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const campfireSceneYAML = `version: 4
name: campfire
layers:
  - name: world
    objects:
      - id: cam
        y: 1.6
        posZ: 6
        rotX: -0.1
        camera:
          fov: 50
          near: 0.1
          far: 50
          current: true
      - id: sun
        rotX: -0.7
        rotY: -0.5
        light:
          kind: directional
          intensity: 1.5
      - id: ground
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        mesh: box
      - id: fire-source
        y: 0.15
        scaleX: 0.5
        scaleY: 0.3
        scaleZ: 0.5
      - id: plume
        y: 1.5
        scaleX: 2
        scaleY: 3
        scaleZ: 2
        smokeDomain:
          resolution: 64
          stepRate: 24
          seed: 7
          boundary: open
          buoyancy: 1.0
          heatBuoyancy: 2.0
          vorticity: 0.3
          dissipation: 0.2
          cooling: 1.5
          density: 4
          color: '#9a9a9a'
          fire:
            ignition: 0.6
            emissionRamp: ['#000000', '#ff5a10', '#ffd27a']
          sources:
            - object: fire-source
              shape: sphere
              rate: 2
              temperature: 1
              velocity: [0, 0.5, 0]
`

func TestSmokeDomainParseRoundTripAndClone(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireSceneYAML))
	if err != nil {
		t.Fatalf("Parse campfire YAML: %v", err)
	}
	plume := doc.Layers[0].Objects[4]
	if plume.SmokeDomain == nil {
		t.Fatal("plume.SmokeDomain is nil")
	}
	sd := plume.SmokeDomain
	if sd.Resolution != 64 || sd.StepRate != 24 || sd.Seed != 7 || sd.Boundary != sceneformat.SmokeBoundaryOpen {
		t.Fatalf("unexpected domain header: %+v", sd)
	}
	if sd.Buoyancy != 1.0 || sd.HeatBuoyancy != 2.0 || sd.Vorticity != 0.3 || sd.Dissipation != 0.2 || sd.Cooling != 1.5 {
		t.Fatalf("unexpected physics: %+v", sd)
	}
	if sd.EffectiveDensity() != 4 || sd.EffectiveColor() != "#9a9a9a" {
		t.Fatalf("unexpected shading: density=%v color=%q", sd.EffectiveDensity(), sd.EffectiveColor())
	}
	if sd.Fire == nil || sd.Fire.Ignition != 0.6 || len(sd.Fire.EmissionRamp) != 3 {
		t.Fatalf("unexpected fire: %+v", sd.Fire)
	}
	if len(sd.Sources) != 1 || sd.Sources[0].Object != "fire-source" || sd.Sources[0].Shape != sceneformat.SmokeSourceSphere || sd.Sources[0].Velocity != [3]float32{0, 0.5, 0} {
		t.Fatalf("unexpected sources: %+v", sd.Sources)
	}

	// Deterministic encode -> parse -> encode round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse 2: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip encode differs:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}

	// Deep clone independence.
	cloned := doc.Clone()
	*cloned.Layers[0].Objects[4].SmokeDomain.Density = 99
	cloned.Layers[0].Objects[4].SmokeDomain.Fire.EmissionRamp[0] = "#ffffff"
	cloned.Layers[0].Objects[4].SmokeDomain.Sources[0].Object = "other"
	if *doc.Layers[0].Objects[4].SmokeDomain.Density != 4 {
		t.Fatal("Clone shared Density pointer")
	}
	if doc.Layers[0].Objects[4].SmokeDomain.Fire.EmissionRamp[0] != "#000000" {
		t.Fatal("Clone shared EmissionRamp slice")
	}
	if doc.Layers[0].Objects[4].SmokeDomain.Sources[0].Object != "fire-source" {
		t.Fatal("Clone shared Sources slice")
	}
}

func TestSmokeDomainValidationErrors(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	baseDoc := func() *sceneformat.SceneDoc {
		doc, err := sceneformat.Parse([]byte(campfireSceneYAML))
		if err != nil {
			t.Fatalf("base Parse: %v", err)
		}
		return doc
	}
	cases := []struct {
		name     string
		mutate   func(*sceneformat.SceneDoc)
		wantPath string
	}{
		{
			name:     "version_3_rejected",
			mutate:   func(d *sceneformat.SceneDoc) { d.Version = 3; d.Layers[0].Objects = d.Layers[0].Objects[3:] },
			wantPath: "layers.0.objects.1.smokeDomain",
		},
		{
			name:     "resolution_too_small",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Resolution = 2 },
			wantPath: "layers.0.objects.4.smokeDomain.resolution",
		},
		{
			name:     "resolution_over_axis_cap",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Resolution = 200 },
			wantPath: "layers.0.objects.4.smokeDomain.resolution",
		},
		{
			name: "cell_count_over_cap",
			mutate: func(d *sceneformat.SceneDoc) {
				o := &d.Layers[0].Objects[4]
				o.ScaleX = sceneformat.Float32(1)
				o.ScaleY = sceneformat.Float32(1)
				o.ScaleZ = sceneformat.Float32(1)
				o.SmokeDomain.Resolution = 128 // 128^3 = 2,097,152 > MaxSmokeCells (1,048,576)
			},
			wantPath: "layers.0.objects.4.smokeDomain.resolution",
		},
		{
			name:     "inf_buoyancy",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Buoyancy = -inf },
			wantPath: "layers.0.objects.4.smokeDomain.buoyancy",
		},
		{
			name:     "nan_heat_buoyancy",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.HeatBuoyancy = nan },
			wantPath: "layers.0.objects.4.smokeDomain.heatBuoyancy",
		},
		{
			name:     "inf_vorticity",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Vorticity = inf },
			wantPath: "layers.0.objects.4.smokeDomain.vorticity",
		},
		{
			name:     "negative_dissipation",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Dissipation = -1 },
			wantPath: "layers.0.objects.4.smokeDomain.dissipation",
		},
		{
			name:     "negative_cooling",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Cooling = -0.5 },
			wantPath: "layers.0.objects.4.smokeDomain.cooling",
		},
		{
			name:     "negative_density",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Density = sceneformat.Float32(-1) },
			wantPath: "layers.0.objects.4.smokeDomain.density",
		},
		{
			name:     "bad_boundary",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Boundary = "periodic" },
			wantPath: "layers.0.objects.4.smokeDomain.boundary",
		},
		{
			name:     "bad_color",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Color = "not-a-color" },
			wantPath: "layers.0.objects.4.smokeDomain.color",
		},
		{
			name:     "anisotropy_out_of_range",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Anisotropy = 1.5 },
			wantPath: "layers.0.objects.4.smokeDomain.anisotropy",
		},
		{
			name: "ramp_too_short",
			mutate: func(d *sceneformat.SceneDoc) {
				d.Layers[0].Objects[4].SmokeDomain.Fire.EmissionRamp = []string{"#ff0000"}
			},
			wantPath: "layers.0.objects.4.smokeDomain.fire.emissionRamp",
		},
		{
			name:     "malformed_ramp_color",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Fire.EmissionRamp[1] = "#zzzzzz" },
			wantPath: "layers.0.objects.4.smokeDomain.fire.emissionRamp.1",
		},
		{
			name:     "unknown_source_object",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Object = "missing-obj" },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.object",
		},
		{
			name:     "unknown_source_shape",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Shape = "cone" },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.shape",
		},
		{
			name:     "negative_source_rate",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Rate = -2 },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.rate",
		},
		{
			name:     "non_finite_source_velocity",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Velocity[1] = nan },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.velocity.1",
		},
		{
			name:     "pressure_iterations_negative",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.PressureIterations = -1 },
			wantPath: "layers.0.objects.4.smokeDomain.pressureIterations",
		},
		{
			name:     "pressure_iterations_over_cap",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.PressureIterations = 129 },
			wantPath: "layers.0.objects.4.smokeDomain.pressureIterations",
		},
		{
			name:     "negative_reaction_speed",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Fire.ReactionSpeed = -1 },
			wantPath: "layers.0.objects.4.smokeDomain.fire.reactionSpeed",
		},
		{
			name: "nan_flame_heat",
			mutate: func(d *sceneformat.SceneDoc) {
				d.Layers[0].Objects[4].SmokeDomain.Fire.ReactionSpeed = 1
				d.Layers[0].Objects[4].SmokeDomain.Fire.FlameHeat = nan
			},
			wantPath: "layers.0.objects.4.smokeDomain.fire.flameHeat",
		},
		{
			name:     "flame_smoke_without_reaction",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Fire.FlameSmoke = 1 },
			wantPath: "layers.0.objects.4.smokeDomain.fire.flameSmoke",
		},
		{
			name:     "flame_heat_without_reaction",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Fire.FlameHeat = 1 },
			wantPath: "layers.0.objects.4.smokeDomain.fire.flameHeat",
		},
		{
			name:     "unknown_source_mode",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Mode = "set" },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.mode",
		},
		{
			name: "replace_source_with_rate",
			mutate: func(d *sceneformat.SceneDoc) {
				d.Layers[0].Objects[4].SmokeDomain.Sources[0].Mode = sceneformat.SmokeEmitReplace
			},
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.rate",
		},
		{
			name:     "add_source_with_density",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Density = 1 },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.density",
		},
		{
			name: "negative_replace_density",
			mutate: func(d *sceneformat.SceneDoc) {
				src := &d.Layers[0].Objects[4].SmokeDomain.Sources[0]
				src.Mode, src.Rate, src.Density = sceneformat.SmokeEmitReplace, 0, -1
			},
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.density",
		},
		{
			name: "negative_source_fuel",
			mutate: func(d *sceneformat.SceneDoc) {
				d.Layers[0].Objects[4].SmokeDomain.Fire.ReactionSpeed = 1
				d.Layers[0].Objects[4].SmokeDomain.Sources[0].Fuel = -1
			},
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.fuel",
		},
		{
			name:     "fuel_without_reaction",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[4].SmokeDomain.Sources[0].Fuel = 1 },
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.fuel",
		},
		{
			name: "fuel_without_fire",
			mutate: func(d *sceneformat.SceneDoc) {
				d.Layers[0].Objects[4].SmokeDomain.Fire = nil
				d.Layers[0].Objects[4].SmokeDomain.Sources[0].Fuel = 1
			},
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.fuel",
		},
		{
			name: "source_end_before_start",
			mutate: func(d *sceneformat.SceneDoc) {
				d.Layers[0].Objects[4].SmokeDomain.Sources[0].Start = 3
				d.Layers[0].Objects[4].SmokeDomain.Sources[0].End = 1
			},
			wantPath: "layers.0.objects.4.smokeDomain.sources.0.end",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := baseDoc()
			tc.mutate(doc)
			err := sceneformat.Validate(doc)
			if err == nil {
				t.Fatalf("Validate(%s) succeeded, want error at %s", tc.name, tc.wantPath)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Validate(%s) err %T (%v), want *FieldError", tc.name, err, err)
			}
			gotPath := strings.Join(fe.Path, ".")
			if gotPath != tc.wantPath {
				t.Fatalf("Validate(%s) FieldError path = %q, want %q (err=%v)", tc.name, gotPath, tc.wantPath, err)
			}
		})
	}

	// An unknown source object is reported with its ID, wherever the domain sits in document order.
	doc0 := baseDoc()
	objs := doc0.Layers[0].Objects
	objs[3], objs[4] = objs[4], objs[3]
	objs[3].SmokeDomain.Sources[0].Object = "ghost-emitter"
	if err := sceneformat.Validate(doc0); err == nil || !strings.Contains(err.Error(), `object "ghost-emitter" names no object of the scene`) {
		t.Fatalf("Validate(unknown source object) = %v, want it to name ghost-emitter", err)
	}
	objs[3].SmokeDomain.Sources[0].Object = "fire-source"
	if err := sceneformat.Validate(doc0); err != nil {
		t.Fatalf("Validate(domain listed before its source object) = %v, want nil", err)
	}

	// Negative buoyancy makes heavy smoke sink, so it validates.
	doc := baseDoc()
	doc.Layers[0].Objects[4].SmokeDomain.Buoyancy = -1
	doc.Layers[0].Objects[4].SmokeDomain.HeatBuoyancy = -0.5
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate(negative buoyancy) = %v, want nil", err)
	}
}

func TestSmokeDomainResolveOverridesAndMerge(t *testing.T) {
	base, err := sceneformat.Parse([]byte(campfireSceneYAML))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	// Resolve an inheriting scene overriding smokeDomain.
	child := &sceneformat.SceneDoc{
		Version:  4,
		Inherits: "base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"plume": {
				SmokeDomain: &sceneformat.SmokeDomainDoc{
					Resolution: 32,
					Boundary:   sceneformat.SmokeBoundaryClosed,
					Buoyancy:   0.5,
					Density:    sceneformat.Float32(2),
					Sources: []sceneformat.SmokeSourceDoc{
						{Object: "fire-source", Shape: sceneformat.SmokeSourceBox, Rate: 1.5},
					},
				},
			},
		},
	}
	resolved, err := sceneformat.Resolve(child, smokeMapScenes{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve override: %v", err)
	}
	sd := resolved.Layers[0].Objects[4].SmokeDomain
	if sd == nil || sd.Resolution != 32 || sd.Boundary != sceneformat.SmokeBoundaryClosed || sd.Sources[0].Shape != sceneformat.SmokeSourceBox {
		t.Fatalf("override not applied: %+v", sd)
	}

	// Instancing prefixes internal smokeDomain source object IDs.
	host := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "camp_a", Scene: "base.scene.yaml"},
			},
		}},
	}
	instResolved, err := sceneformat.Resolve(host, smokeMapScenes{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve instance: %v", err)
	}
	instPlume := instResolved.Layers[0].Objects[0].Children[4]
	if instPlume.SmokeDomain == nil || instPlume.SmokeDomain.Sources[0].Object != "camp_a/fire-source" {
		t.Fatalf("instanced source object = %+v, want camp_a/fire-source", instPlume.SmokeDomain)
	}

	// 3-way merge of independent edits on smokeDomain merges cleanly.
	ours := base.Clone()
	theirs := base.Clone()
	ours.Layers[0].Objects[4].SmokeDomain.Vorticity = 0.6
	theirs.Layers[0].Objects[4].SmokeDomain.Dissipation = 0.4
	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	msd := merged.Doc.Layers[0].Objects[4].SmokeDomain
	if msd.Vorticity != 0.6 || msd.Dissipation != 0.4 {
		t.Fatalf("merged smokeDomain = %+v, want vorticity=0.6 dissipation=0.4", msd)
	}
}

const fuelFireSceneYAML = `version: 4
name: torch
layers:
  - name: world
    objects:
      - id: flame
        y: 1
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        smokeDomain:
          resolution: 16
          pressureIterations: 40
          fire:
            ignition: 0.5
            reactionSpeed: 2
            flameSmoke: 0.8
            flameHeat: 1.5
          sources:
            - object: wick
              mode: replace
              density: 0.5
              temperature: 1
              fuel: 3
            - object: wick
              mode: add
              rate: 1
      - id: wick
        y: 0.2
        scaleX: 0.4
        scaleY: 0.4
        scaleZ: 0.4
`

func TestSmokeDomainCombustionFieldsRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(fuelFireSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sd := doc.Layers[0].Objects[0].SmokeDomain
	if sd.PressureIterations != 40 || sd.EffectivePressureIterations() != 40 {
		t.Fatalf("pressureIterations = %d (effective %d), want 40", sd.PressureIterations, sd.EffectivePressureIterations())
	}
	if f := sd.Fire; f.ReactionSpeed != 2 || f.FlameSmoke != 0.8 || f.FlameHeat != 1.5 {
		t.Fatalf("fire = %+v, want reactionSpeed 2, flameSmoke 0.8, flameHeat 1.5", f)
	}
	want := []sceneformat.SmokeSourceDoc{
		{Object: "wick", Mode: sceneformat.SmokeEmitReplace, Density: 0.5, Temperature: 1, Fuel: 3},
		{Object: "wick", Mode: sceneformat.SmokeEmitAdd, Rate: 1},
	}
	if len(sd.Sources) != len(want) || sd.Sources[0] != want[0] || sd.Sources[1] != want[1] {
		t.Fatalf("sources = %+v, want %+v", sd.Sources, want)
	}
	if (sceneformat.SmokeSourceDoc{}).EffectiveMode() != sceneformat.SmokeEmitAdd {
		t.Fatal("empty mode does not default to add")
	}
	if (&sceneformat.SmokeDomainDoc{}).EffectivePressureIterations() != sceneformat.DefaultSmokePressureIterations {
		t.Fatal("zero pressureIterations does not default to 24")
	}

	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	for _, key := range []string{"pressureIterations: 40", "reactionSpeed: 2", "flameSmoke: 0.8", "flameHeat: 1.5", "mode: replace", "density: 0.5", "fuel: 3"} {
		if !bytes.Contains(enc1, []byte(key)) {
			t.Fatalf("Encode output lacks %q:\n%s", key, enc1)
		}
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse 2: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip encode differs:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}

	// Independent edits to the new fields merge cleanly, and conflicting edits are reported per field.
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.Layers[0].Objects[0].SmokeDomain.PressureIterations = 60
	theirs.Layers[0].Objects[0].SmokeDomain.Fire.FlameHeat = 2.5
	merged, err := sceneformat.Merge(doc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	msd := merged.Doc.Layers[0].Objects[0].SmokeDomain
	if msd.PressureIterations != 60 || msd.Fire.FlameHeat != 2.5 {
		t.Fatalf("merged smokeDomain = %+v fire %+v, want pressureIterations 60 and flameHeat 2.5", msd, msd.Fire)
	}
	ours = doc.Clone()
	theirs = doc.Clone()
	ours.Layers[0].Objects[0].SmokeDomain.Fire.ReactionSpeed = 3
	theirs.Layers[0].Objects[0].SmokeDomain.Fire.ReactionSpeed = 4
	merged, err = sceneformat.Merge(doc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge conflicting: %v", err)
	}
	if len(merged.Conflicts) != 1 || !strings.HasSuffix(merged.Conflicts[0].Field, "fire.reactionSpeed") {
		t.Fatalf("conflicts = %+v, want one on fire.reactionSpeed", merged.Conflicts)
	}
}

type smokeMapScenes map[string]*sceneformat.SceneDoc

func (m smokeMapScenes) Scene(path string) (*sceneformat.SceneDoc, error) {
	d, ok := m[path]
	if !ok {
		return nil, errors.New("scene not found: " + path)
	}
	return d, nil
}
