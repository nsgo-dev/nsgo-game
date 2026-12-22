package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const waterfallSceneYAML = `version: 4
name: waterfall
layers:
  - name: world
    objects:
      - id: pool-fill
        y: -0.25
        scaleX: 1.8
        scaleY: 0.4
        scaleZ: 1.2
      - id: spout
        x: -0.6
        y: 0.45
        scaleX: 0.25
        scaleY: 0.25
        scaleZ: 0.25
      - id: rock
        x: 0.2
        y: -0.2
        scaleX: 0.35
        scaleY: 0.35
        scaleZ: 0.35
        mesh: box
      - id: basin
        y: 0.5
        scaleX: 2
        scaleY: 1.5
        scaleZ: 1.5
        liquidDomain:
          resolution: 32
          stepRate: 24
          substeps: 2
          seed: 9
          gravity: [0, -9.81, 0]
          viscosity: 0.002
          surfaceTension: 0.03
          vorticity: 0.4
          picBlend: 0.05
          particlesPerAxis: 2
          pressureIterations: 150
          maxParticles: 65536
          fluidDensity: 1000
          color: '#2a7ab0'
          boundaries:
            maxX: open
            minY: closed
          whitewater:
            enabled: true
            maxParticles: 4096
            emitRate: 12
            minSpeed: 1.2
            minVorticity: 3.5
            lifetime: 1.8
            foamDrag: 5.0
            bubbleBuoyancy: 0.6
          sources:
            - object: pool-fill
              shape: box
              mode: fill
            - object: spout
              shape: sphere
              mode: inflow
              velocity: [1.5, -1.0, 0]
              start: 0
              end: 10
          obstacles:
            - rock
`

func TestLiquidDomainParseRoundTripCloneAndSchema(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(waterfallSceneYAML))
	if err != nil {
		t.Fatalf("Parse waterfall YAML: %v", err)
	}
	basin := doc.Layers[0].Objects[3]
	if basin.LiquidDomain == nil {
		t.Fatal("basin.LiquidDomain is nil")
	}
	ld := basin.LiquidDomain
	if ld.Resolution != 32 || ld.StepRate != 24 || ld.Substeps != 2 || ld.Seed != 9 {
		t.Fatalf("unexpected liquidDomain header: %+v", ld)
	}
	if ld.EffectiveGravity() != [3]float32{0, -9.81, 0} || ld.Viscosity != 0.002 || ld.SurfaceTension != 0.03 || ld.Vorticity != 0.4 {
		t.Fatalf("unexpected liquid physics: %+v", ld)
	}
	if ld.EffectivePICBlend() != 0.05 || ld.EffectiveFluidDensity() != 1000 || ld.EffectiveColor() != "#2a7ab0" {
		t.Fatalf("unexpected liquid defaults/density: %+v", ld)
	}
	if ld.Boundaries == nil || ld.Boundaries.MaxX != sceneformat.LiquidBoundaryOpen {
		t.Fatalf("unexpected boundaries: %+v", ld.Boundaries)
	}
	if ld.Whitewater == nil || !ld.Whitewater.Enabled || ld.Whitewater.MaxParticles != 4096 {
		t.Fatalf("unexpected whitewater: %+v", ld.Whitewater)
	}
	if len(ld.Sources) != 2 || ld.Sources[0].EffectiveMode() != sceneformat.LiquidSourceFill || ld.Sources[1].Velocity != [3]float32{1.5, -1.0, 0} {
		t.Fatalf("unexpected sources: %+v", ld.Sources)
	}
	if len(ld.Obstacles) != 1 || ld.Obstacles[0] != "rock" {
		t.Fatalf("unexpected obstacles: %+v", ld.Obstacles)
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

	// Validate YAML against JSON Schema.
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	if err := schema.ValidateYAML([]byte(waterfallSceneYAML)); err != nil {
		t.Fatalf("SceneSchema rejected valid liquidDomain YAML: %v", err)
	}

	// Deep clone independence.
	cloned := doc.Clone()
	(*cloned.Layers[0].Objects[3].LiquidDomain.Gravity)[1] = -1.0
	*cloned.Layers[0].Objects[3].LiquidDomain.PICBlend = 0.5
	cloned.Layers[0].Objects[3].LiquidDomain.Boundaries.MaxX = sceneformat.LiquidBoundaryClosed
	cloned.Layers[0].Objects[3].LiquidDomain.Whitewater.MaxParticles = 100
	cloned.Layers[0].Objects[3].LiquidDomain.Sources[0].Object = "other"
	cloned.Layers[0].Objects[3].LiquidDomain.Obstacles[0] = "other"
	if (*doc.Layers[0].Objects[3].LiquidDomain.Gravity)[1] != -9.81 {
		t.Fatal("Clone shared Gravity pointer")
	}
	if *doc.Layers[0].Objects[3].LiquidDomain.PICBlend != 0.05 {
		t.Fatal("Clone shared PICBlend pointer")
	}
	if doc.Layers[0].Objects[3].LiquidDomain.Boundaries.MaxX != sceneformat.LiquidBoundaryOpen {
		t.Fatal("Clone shared Boundaries pointer")
	}
	if doc.Layers[0].Objects[3].LiquidDomain.Whitewater.MaxParticles != 4096 {
		t.Fatal("Clone shared Whitewater pointer")
	}
	if doc.Layers[0].Objects[3].LiquidDomain.Sources[0].Object != "pool-fill" {
		t.Fatal("Clone shared Sources slice")
	}
	if doc.Layers[0].Objects[3].LiquidDomain.Obstacles[0] != "rock" {
		t.Fatal("Clone shared Obstacles slice")
	}
}

func TestLiquidDomainValidationErrors(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	baseDoc := func() *sceneformat.SceneDoc {
		doc, err := sceneformat.Parse([]byte(waterfallSceneYAML))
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
			mutate:   func(d *sceneformat.SceneDoc) { d.Version = 3 },
			wantPath: "layers.0.objects.3.liquidDomain",
		},
		{
			name:     "resolution_too_small",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Resolution = 2 },
			wantPath: "layers.0.objects.3.liquidDomain.resolution",
		},
		{
			name:     "non_finite_gravity",
			mutate:   func(d *sceneformat.SceneDoc) { (*d.Layers[0].Objects[3].LiquidDomain.Gravity)[1] = nan },
			wantPath: "layers.0.objects.3.liquidDomain.gravity.1",
		},
		{
			name:     "negative_surface_tension",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.SurfaceTension = -0.1 },
			wantPath: "layers.0.objects.3.liquidDomain.surfaceTension",
		},
		{
			name:     "inf_vorticity",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Vorticity = inf },
			wantPath: "layers.0.objects.3.liquidDomain.vorticity",
		},
		{
			name:     "pic_blend_out_of_range",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.PICBlend = sceneformat.Float32(1.5) },
			wantPath: "layers.0.objects.3.liquidDomain.picBlend",
		},
		{
			name:     "bad_boundary_mode",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Boundaries.MinY = "periodic" },
			wantPath: "layers.0.objects.3.liquidDomain.boundaries.minY",
		},
		{
			name:     "whitewater_negative_emit_rate",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Whitewater.EmitRate = -2 },
			wantPath: "layers.0.objects.3.liquidDomain.whitewater.emitRate",
		},
		{
			name:     "bad_source_mode",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Sources[0].Mode = "spray" },
			wantPath: "layers.0.objects.3.liquidDomain.sources.0.mode",
		},
		{
			name:     "unknown_source_object",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Sources[0].Object = "missing" },
			wantPath: "layers.0.objects.3.liquidDomain.sources.0.object",
		},
		{
			name:     "unknown_obstacle_object",
			mutate:   func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[3].LiquidDomain.Obstacles[0] = "missing-rock" },
			wantPath: "layers.0.objects.3.liquidDomain.obstacles.0",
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
			if got := strings.Join(fe.Path, "."); got != tc.wantPath {
				t.Fatalf("Validate(%s) path = %q, want %q (err=%v)", tc.name, got, tc.wantPath, err)
			}
		})
	}
}

func TestLiquidDomainResolveOverridesAndMerge(t *testing.T) {
	base, err := sceneformat.Parse([]byte(waterfallSceneYAML))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}

	// Override liquidDomain via scene inheritance.
	child := &sceneformat.SceneDoc{
		Version:  4,
		Inherits: "base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"basin": {
				LiquidDomain: &sceneformat.LiquidDomainDoc{
					Resolution:     20,
					SurfaceTension: 0.08,
					Boundaries:     &sceneformat.LiquidBoundariesDoc{MinY: sceneformat.LiquidBoundaryOpen},
					Sources: []sceneformat.LiquidSourceDoc{
						{Object: "pool-fill", Shape: sceneformat.LiquidSourceBox, Mode: sceneformat.LiquidSourceFill},
					},
					Obstacles: []string{"rock"},
				},
			},
		},
	}
	resolved, err := sceneformat.Resolve(child, smokeMapScenes{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve override: %v", err)
	}
	ld := resolved.Layers[0].Objects[3].LiquidDomain
	if ld == nil || ld.Resolution != 20 || ld.SurfaceTension != 0.08 || ld.Boundaries.MinY != sceneformat.LiquidBoundaryOpen {
		t.Fatalf("override not applied: %+v", ld)
	}

	// Instancing prefixes internal source and obstacle object IDs.
	host := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "falls_a", Scene: "base.scene.yaml"}},
		}},
	}
	inst, err := sceneformat.Resolve(host, smokeMapScenes{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve instance: %v", err)
	}
	instBasin := inst.Layers[0].Objects[0].Children[3].LiquidDomain
	if instBasin == nil || instBasin.Sources[0].Object != "falls_a/pool-fill" || instBasin.Obstacles[0] != "falls_a/rock" {
		t.Fatalf("instanced refs not prefixed: %+v", instBasin)
	}

	// 3-way merge of independent edits merges cleanly.
	ours := base.Clone()
	theirs := base.Clone()
	ours.Layers[0].Objects[3].LiquidDomain.SurfaceTension = 0.06
	ours.Layers[0].Objects[3].LiquidDomain.Boundaries.MinZ = sceneformat.LiquidBoundaryOpen
	theirs.Layers[0].Objects[3].LiquidDomain.Vorticity = 0.9
	theirs.Layers[0].Objects[3].LiquidDomain.Whitewater.MaxParticles = 8192
	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	mld := merged.Doc.Layers[0].Objects[3].LiquidDomain
	if mld.SurfaceTension != 0.06 || mld.Vorticity != 0.9 || mld.Boundaries.MinZ != sceneformat.LiquidBoundaryOpen || mld.Whitewater.MaxParticles != 8192 {
		t.Fatalf("merged liquidDomain = %+v", mld)
	}
}
