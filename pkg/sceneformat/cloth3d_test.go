package sceneformat_test

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const clothDrapeReproYAML = `version: 4
name: ClothDrape
layers:
  - name: main
    objects:
      - id: cam
        "y": 1.6
        posZ: 3.2
        rotX: -0.35
        camera:
          fov: 45
          current: true
      - id: sun
        "y": 4
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          shadows: true
      - id: ground
        scaleX: 6
        scaleZ: 6
        mesh: plane
        components:
          collider3d:
            shape: box
            width: 6
            height: 0.02
            depth: 6
      - id: ball
        "y": 0.5
        mesh: sphere
        components:
          collider3d:
            shape: sphere
            radius: 0.5
      - id: sheet
        "y": 1.3
        material: materials/cloth.material.yaml
        components:
          cloth3d:
            width: 1.6
            height: 1.6
            cols: 24
            rows: 24
            mass: 0.6
            bendCompliance: 0.02
            friction: 0.4
`

func TestCloth3DComponentSchemaAndRegistry(t *testing.T) {
	if !sceneformat.IsPhysicsComponent(sceneformat.Cloth3DComponentName) {
		t.Fatal("IsPhysicsComponent(cloth3d) = false, want true")
	}
	if !slices.Contains(sceneformat.PhysicsComponentNames(), sceneformat.Cloth3DComponentName) {
		t.Fatalf("PhysicsComponentNames() missing %q", sceneformat.Cloth3DComponentName)
	}

	reg := sceneformat.PhysicsComponentRegistry()
	ct, ok := reg.Lookup(sceneformat.Cloth3DComponentName)
	if !ok {
		t.Fatal("PhysicsComponentRegistry() missing cloth3d")
	}

	s := sceneformat.ComponentTypeSchema(ct)
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("cloth3d schema must refuse unknown fields")
	}
	for _, name := range []string{"width", "height", "mass", "particleRadius", "rate"} {
		prop := s.Property(name)
		if prop == nil || prop.ExclusiveMinimum == nil || *prop.ExclusiveMinimum != 0 {
			t.Errorf("cloth3d.%s schema exclusiveMinimum = %v, want 0", name, prop)
		}
	}
	for _, name := range []string{"cols", "rows"} {
		prop := s.Property(name)
		if prop == nil || prop.Minimum == nil || *prop.Minimum != 1 || prop.Maximum == nil || *prop.Maximum != 128 {
			t.Errorf("cloth3d.%s schema bounds invalid: %+v", name, prop)
		}
	}
	pinsProp := s.Property("pins")
	if pinsProp == nil || pinsProp.Items == nil || len(pinsProp.Items.Enum) != 8 {
		t.Fatalf("cloth3d.pins schema items enum = %+v, want 8 pin names", pinsProp)
	}
	windProp := s.Property("wind")
	if windProp == nil || len(windProp.Types) != 1 || windProp.Types[0] != jsonschema.TypeArray || windProp.MinItems == nil || *windProp.MinItems != 3 || windProp.MaxItems == nil || *windProp.MaxItems != 3 {
		t.Fatalf("cloth3d.wind schema = %+v, want 3-element number array", windProp)
	}

	sceneSchema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	if err := sceneSchema.ValidateYAML([]byte(clothDrapeReproYAML)); err != nil {
		t.Fatalf("SceneSchema(nil) rejected valid cloth repro YAML: %v", err)
	}
}

func TestCloth3DReproParseResolveAndRoundTrip(t *testing.T) {
	for _, withReg := range []bool{false, true} {
		var reg *sceneformat.ComponentRegistry
		if withReg {
			reg = sceneformat.PhysicsComponentRegistry()
		}
		doc, err := sceneformat.ParseWith([]byte(clothDrapeReproYAML), sceneformat.ParseOptions{
			File:       "scenes/cloth.scene.yaml",
			Components: reg,
		})
		if err != nil {
			t.Fatalf("ParseWith(withReg=%v): %v", withReg, err)
		}
		out1, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatalf("Encode 1: %v", err)
		}
		doc2, err := sceneformat.ParseWith(out1, sceneformat.ParseOptions{
			File:       "scenes/cloth.scene.yaml",
			Components: reg,
		})
		if err != nil {
			t.Fatalf("ParseWith roundtrip: %v", err)
		}
		out2, err := sceneformat.Encode(doc2)
		if err != nil {
			t.Fatalf("Encode 2: %v", err)
		}
		if !bytes.Equal(out1, out2) {
			t.Fatalf("cloth3d round-trip is not deterministic:\n--- out1 ---\n%s\n--- out2 ---\n%s", out1, out2)
		}

		sheet := doc.Layers[0].Objects[4]
		cfg, err := sceneformat.ResolveCloth3D(sheet.ID, sheet.Components[sceneformat.Cloth3DComponentName], nil)
		if err != nil {
			t.Fatalf("ResolveCloth3D: %v", err)
		}
		if cfg.Width != 1.6 || cfg.Height != 1.6 || cfg.Cols != 24 || cfg.Rows != 24 {
			t.Fatalf("geometry = %+v", cfg)
		}
		if cfg.Mass != 0.6 || cfg.ParticleRadius != 0.04 || cfg.StretchCompliance != 0 || cfg.BendCompliance != 0.02 || cfg.DisableBending {
			t.Fatalf("material/solver = %+v", cfg)
		}
		if cfg.Friction != 0.4 || cfg.Substeps != physics3d.DefaultSoftSubsteps || cfg.Iterations != physics3d.DefaultSoftIterations || cfg.Rate != 60 {
			t.Fatalf("tuning = %+v", cfg)
		}
		if cfg.Damping != physics3d.NewSoftWorld().Damping || cfg.Drag != 0 || cfg.Lift != 0 || cfg.Turbulence != 0 || cfg.TurbulenceFrequency != 1 || cfg.Seed != 0 {
			t.Fatalf("wind and damping defaults = %+v", cfg)
		}
	}
}

func TestCloth3DAerodynamicFieldsResolveAndRoundTrip(t *testing.T) {
	src := strings.Replace(clothDrapeReproYAML, "            friction: 0.4\n", "            friction: 0.4\n            wind: [4, 0, -1]\n            drag: 1.1\n            lift: 0.3\n            turbulence: 2.5\n            turbulenceFrequency: 0.75\n            seed: 9\n            damping: 1.5\n", 1)
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{File: "scenes/flag.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, line := range []string{"drag: 1.1", "lift: 0.3", "turbulence: 2.5", "turbulenceFrequency: 0.75", "seed: 9", "damping: 1.5"} {
		if !bytes.Contains(out, []byte(line)) {
			t.Fatalf("encoded scene lost %q:\n%s", line, out)
		}
	}
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	if err := schema.ValidateYAML([]byte(src)); err != nil {
		t.Fatalf("SceneSchema rejected the aerodynamic cloth: %v", err)
	}
	sheet := doc.Layers[0].Objects[4]
	cfg, err := sceneformat.ResolveCloth3D(sheet.ID, sheet.Components[sceneformat.Cloth3DComponentName], nil)
	if err != nil {
		t.Fatalf("ResolveCloth3D: %v", err)
	}
	if cfg.Wind != (physics3d.Vec3{X: 4, Z: -1}) || cfg.Drag != 1.1 || cfg.Lift != 0.3 || cfg.Turbulence != 2.5 || cfg.TurbulenceFrequency != 0.75 || cfg.Seed != 9 || cfg.Damping != 1.5 {
		t.Fatalf("resolved = %+v", cfg)
	}
}

func TestCloth3DValidationReturnsLoadErrWithFileLineColumn(t *testing.T) {
	layers := sceneformat.MustPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
		{Name: "world", Bit: 0},
		{Name: "cloth", Bit: 1},
	})
	const file = "scenes/cloth.scene.yaml"

	cases := []struct {
		name     string
		yaml     string
		wantLine int
		wantSub  string
	}{
		{
			name:     "cols below min",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            cols: 0\n",
			wantLine: 8,
			wantSub:  "below the minimum 1",
		},
		{
			name:     "cols above max",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            cols: 129\n",
			wantLine: 8,
			wantSub:  "above the maximum 128",
		},
		{
			name:     "cols non-integer",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            cols: 4.5\n",
			wantLine: 8,
			wantSub:  "want int",
		},
		{
			name:     "rows below min",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            rows: 0\n",
			wantLine: 8,
			wantSub:  "below the minimum 1",
		},
		{
			name:     "rows above max",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            rows: 200\n",
			wantLine: 8,
			wantSub:  "above the maximum 128",
		},
		{
			name:     "width zero",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            width: 0\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "width negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            width: -2\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "height zero",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            height: 0\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "height negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            height: -0.5\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "width NaN",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            width: .nan\n",
			wantLine: 8,
			wantSub:  "must be finite",
		},
		{
			name:     "height Inf",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            height: .inf\n",
			wantLine: 8,
			wantSub:  "must be finite",
		},
		{
			name:     "mass non-positive",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mass: 0\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "particleRadius non-positive",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            particleRadius: -0.01\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "stretchCompliance negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            stretchCompliance: -0.1\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "bendCompliance negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            bendCompliance: -0.1\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "friction negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            friction: -0.2\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "drag negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            drag: -1\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "lift negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            lift: -0.5\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "turbulence negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            turbulence: -1\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "turbulenceFrequency zero",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            turbulenceFrequency: 0\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "seed negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            seed: -1\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "damping negative",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            damping: -0.1\n",
			wantLine: 8,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "drag overflows float32",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            drag: 1e300\n",
			wantLine: 8,
			wantSub:  "overflows float32",
		},
		{
			name:     "substeps below min",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            substeps: 0\n",
			wantLine: 8,
			wantSub:  "below the minimum 1",
		},
		{
			name:     "iterations below min",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            iterations: 0\n",
			wantLine: 8,
			wantSub:  "below the minimum 1",
		},
		{
			name:     "rate non-positive",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            rate: 0\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "unknown pin name",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            pins:\n              - top\n              - middle\n",
			wantLine: 10,
			wantSub:  `unknown pin "middle"`,
		},
		{
			name:     "wind wrong length",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            wind: [1, 2]\n",
			wantLine: 8,
			wantSub:  "3 numbers",
		},
		{
			name:     "wind NaN element",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            wind:\n              - 1\n              - .nan\n              - 0\n",
			wantLine: 10,
			wantSub:  "must be finite",
		},
		{
			name:     "width underflows float32",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            width: 1e-50\n",
			wantLine: 8,
			wantSub:  "underflows float32",
		},
		{
			name:     "width overflows float32",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            width: 1e300\n",
			wantLine: 8,
			wantSub:  "overflows float32",
		},
		{
			name:     "wind overflows float32",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            wind:\n              - 1e300\n              - 0\n              - 0\n",
			wantLine: 9,
			wantSub:  "overflows float32",
		},
		{
			name:     "unknown layer",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            layer: ghost\n",
			wantLine: 8,
			wantSub:  `unknown physics layer "ghost"`,
		},
		{
			name:     "unknown mask layer",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mask:\n              - world\n              - nope\n",
			wantLine: 10,
			wantSub:  `unknown physics layer "nope" in mask`,
		},
		{
			name:     "unknown cloth3d field",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            stiffness: 0.5\n",
			wantLine: 8,
			wantSub:  "unknown field",
		},
		{
			name:     "cloth3d non-mapping",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d: true\n",
			wantLine: 7,
			wantSub:  "must be a mapping",
		},
		{
			name:     "cloth3d combined with mesh",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        mesh: plane\n        components:\n          cloth3d:\n            width: 1\n",
			wantLine: 8,
			wantSub:  `both cloth3d and mesh "plane"`,
		},
		{
			name:     "cloth3d combined with model",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        model: models/a.glb\n        components:\n          cloth3d:\n            width: 1\n",
			wantLine: 8,
			wantSub:  `both cloth3d and model "models/a.glb"`,
		},
		{
			name:     "cloth3d combined with gridMap",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        gridMap: maps/a.gridmap.yaml\n        components:\n          cloth3d:\n            width: 1\n",
			wantLine: 8,
			wantSub:  `both cloth3d and gridMap "maps/a.gridmap.yaml"`,
		},
		{
			name:     "cloth3d combined with terrain",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        terrain: terrains/a.terrain.yaml\n        components:\n          cloth3d:\n            width: 1\n",
			wantLine: 8,
			wantSub:  `both cloth3d and terrain "terrains/a.terrain.yaml"`,
		},
		{
			name:     "grid field with mesh",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mesh: hero/Skirt\n            cols: 4\n",
			wantLine: 9,
			wantSub:  `field "cols": shapes a grid cloth and does not apply with mesh "hero/Skirt"`,
		},
		{
			name:     "mesh field without mesh",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            maxDistanceScale: 2\n",
			wantLine: 8,
			wantSub:  `field "maxDistanceScale": reads the vertices of a mesh cloth and needs mesh`,
		},
		{
			name:     "color attribute without channel",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mesh: hero/Skirt\n            maxDistanceAttribute: COLOR_0\n",
			wantLine: 9,
			wantSub:  "must name a COLOR_0 channel",
		},
		{
			name:     "standard attribute",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mesh: hero/Skirt\n            backstopAttribute: NORMAL.x\n",
			wantLine: 9,
			wantSub:  "must be COLOR_0.<r|g|b|a> or an underscore attribute",
		},
		{
			name:     "negative backstop scale",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mesh: hero/Skirt\n            backstopScale: -1\n",
			wantLine: 9,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "cloth3d combined with csg",
			yaml:     "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        csg:\n          shape: box\n          size: [1, 1, 1]\n        components:\n          cloth3d:\n            width: 1\n",
			wantLine: 10,
			wantSub:  "both cloth3d and csg",
		},
	}

	for _, tc := range cases {
		for _, withReg := range []bool{false, true} {
			suffix := "no_reg"
			var reg *sceneformat.ComponentRegistry
			if withReg {
				suffix = "with_reg"
				reg = sceneformat.PhysicsComponentRegistry()
			}
			t.Run(tc.name+"/"+suffix, func(t *testing.T) {
				_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{
					File:          file,
					Components:    reg,
					PhysicsLayers: layers,
				})
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSub)
				}
				var le *loaderr.Error
				if !errors.As(err, &le) {
					t.Fatalf("err type = %T (%v), want *loaderr.Error", err, err)
				}
				if le.File != file {
					t.Errorf("loaderr.File = %q, want %q", le.File, file)
				}
				if le.Line != tc.wantLine {
					t.Errorf("loaderr.Line = %d, want %d (err: %v)", le.Line, tc.wantLine, err)
				}
				if le.Column <= 0 {
					t.Errorf("loaderr.Column = %d, want > 0 (err: %v)", le.Column, err)
				}
			})
		}
	}
}

func TestParseCloth3DVertexAttribute(t *testing.T) {
	for _, tc := range []struct {
		sel  string
		name string
		comp int
	}{
		{"COLOR_0.r", "COLOR_0", 0},
		{"COLOR_0.a", "COLOR_0", 3},
		{"_MAX_DISTANCE", "_MAX_DISTANCE", 0},
		{"_CLOTH.z", "_CLOTH", 2},
	} {
		name, comp, err := sceneformat.ParseCloth3DVertexAttribute(tc.sel)
		if err != nil || name != tc.name || comp != tc.comp {
			t.Errorf("ParseCloth3DVertexAttribute(%q) = %q, %d, %v, want %q, %d", tc.sel, name, comp, err, tc.name, tc.comp)
		}
	}
	for _, sel := range []string{"", "COLOR_0", "COLOR_0.x", "COLOR_1.r", "_", "_A.", "_A.r", "_A.xy", "TEXCOORD_0.x"} {
		if _, _, err := sceneformat.ParseCloth3DVertexAttribute(sel); err == nil {
			t.Errorf("ParseCloth3DVertexAttribute(%q) accepted an invalid selector", sel)
		}
	}
}

func TestResolveCloth3DMesh(t *testing.T) {
	raw := map[string]any{
		"mesh":                 "hero/Skirt",
		"maxDistanceAttribute": "COLOR_0.g",
		"maxDistanceScale":     0.25,
		"backstopAttribute":    "_BACKSTOP",
	}
	cfg, err := sceneformat.ResolveCloth3D("skirt", raw, nil)
	if err != nil {
		t.Fatalf("ResolveCloth3D: %v", err)
	}
	if cfg.Mesh != "hero/Skirt" || cfg.MaxDistanceAttribute != "COLOR_0.g" || cfg.MaxDistanceScale != 0.25 || cfg.BackstopAttribute != "_BACKSTOP" || cfg.BackstopScale != 1 {
		t.Fatalf("mesh cloth config = %+v", cfg)
	}
	raw["rows"] = 4
	if _, err := sceneformat.ResolveCloth3D("skirt", raw, nil); err == nil || !strings.Contains(err.Error(), `field "rows"`) {
		t.Fatalf("ResolveCloth3D with rows and mesh: err = %v, want the rows field refused", err)
	}
}

// TestCloth3DDefaultFieldsDoNotConflict checks the component as the editor adds it, every field at its default: it resolves as a grid cloth, and as a mesh cloth once mesh is set, while a grid field changed with mesh, or a mesh field changed without it, is still refused.
func TestCloth3DDefaultFieldsDoNotConflict(t *testing.T) {
	ct := sceneformat.Cloth3DComponent()
	raw := map[string]any{}
	for _, f := range ct.Fields {
		raw[f.Name] = f.Default
	}
	if cfg, err := sceneformat.ResolveCloth3D("c", raw, nil); err != nil || cfg.Mesh != "" || cfg.Cols != 8 {
		t.Fatalf("ResolveCloth3D with every field at its default = %+v, %v, want a grid cloth", cfg, err)
	}
	raw["mesh"] = "hero/Skirt"
	if cfg, err := sceneformat.ResolveCloth3D("c", raw, nil); err != nil || cfg.Mesh != "hero/Skirt" {
		t.Fatalf("ResolveCloth3D with mesh and every other field at its default = %+v, %v, want a mesh cloth", cfg, err)
	}
	for _, tc := range []struct {
		field string
		value any
		mesh  string
	}{
		{"width", 2.0, "hero/Skirt"},
		{"cols", 4, "hero/Skirt"},
		{"pins", []any{"top"}, "hero/Skirt"},
		{"maxDistanceAttribute", "_MAX_DISTANCE", ""},
		{"backstopScale", 0.5, ""},
	} {
		changed := maps.Clone(raw)
		changed["mesh"] = tc.mesh
		changed[tc.field] = tc.value
		if _, err := sceneformat.ResolveCloth3D("c", changed, nil); err == nil || !strings.Contains(err.Error(), `field "`+tc.field+`"`) {
			t.Errorf("ResolveCloth3D with %s %v and mesh %q: err = %v, want the field refused", tc.field, tc.value, tc.mesh, err)
		}
	}

	src := "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: s\n        components:\n          cloth3d:\n            mesh: hero/Skirt\n            width: 1\n            cols: 8\n            pins: []\n"
	if _, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{File: "scenes/s.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()}); err != nil {
		t.Fatalf("ParseWith mesh cloth with grid fields at their defaults: %v", err)
	}
}

// clothMeshOf returns the cloth3d mesh of object id among layers, or fails t.
func clothMeshOf(t *testing.T, layers []sceneformat.LayerDoc, id string) string {
	t.Helper()
	var mesh string
	found := false
	for li := range layers {
		sceneformat.WalkObjects(layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.ID != id {
				return true
			}
			found = true
			m, _ := o.Components[sceneformat.Cloth3DComponentName].(map[string]any)
			mesh, _ = m["mesh"].(string)
			return false
		})
	}
	if !found {
		t.Fatalf("no object %q", id)
	}
	return mesh
}

func TestCloth3DMeshPrefixedInResolvedInstance(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"prefabs/body.scene.yaml": `version: 4
layers:
  - name: main
    objects:
      - id: body
        mesh: capsule
`,
		"prefabs/character.scene.yaml": `version: 4
layers:
  - name: main
    objects:
      - id: body
        mesh: capsule
      - id: rig
        scene: prefabs/body.scene.yaml
      - id: skirt
        components:
          cloth3d:
            mesh: body/Skirt
            maxDistanceAttribute: COLOR_0.r
      - id: cape
        components:
          cloth3d:
            mesh: body
      - id: sleeve
        components:
          cloth3d:
            mesh: rig/body/Sleeve
      - id: banner
        components:
          cloth3d:
            mesh: lamp/Flag
`,
	})
	host := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "lamp", Mesh: "capsule"},
				{ID: "hero", Scene: "prefabs/character.scene.yaml"},
			},
		}},
	}
	resolved, err := sceneformat.Resolve(host, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	for id, want := range map[string]string{
		"hero/skirt":  "hero/body/Skirt",
		"hero/cape":   "hero/body",
		"hero/sleeve": "hero/rig/body/Sleeve",
		"hero/banner": "lamp/Flag",
	} {
		if got := clothMeshOf(t, resolved.Layers, id); got != want {
			t.Errorf("%s cloth3d mesh = %q, want %q", id, got, want)
		}
	}
}

func TestCloth3DMeshPrefixedInRuntimeInstance(t *testing.T) {
	levelDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: lamp
        mesh: capsule
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(levelDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	kitDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: body
        mesh: capsule
      - id: skirt
        components:
          cloth3d:
            mesh: body/Skirt
      - id: banner
        components:
          cloth3d:
            mesh: lamp/Flag
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := built.Instantiate(kitDoc, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "hero"}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := clothMeshOf(t, built.Doc.Layers, "hero/skirt"); got != "hero/body/Skirt" {
		t.Errorf("hero/skirt cloth3d mesh = %q, want %q", got, "hero/body/Skirt")
	}
	if got := clothMeshOf(t, built.Doc.Layers, "hero/banner"); got != "lamp/Flag" {
		t.Errorf("hero/banner cloth3d mesh = %q, want %q", got, "lamp/Flag")
	}
	if got := clothMeshOf(t, kitDoc.Layers, "skirt"); got != "body/Skirt" {
		t.Errorf("instanced doc cloth3d mesh changed to %q", got)
	}
}
