package sceneformat_test

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestGLTFAnimationComponentRoundTripAndResolve(t *testing.T) {
	const src = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Idle
            loop: true
      - id: npc
        model: models/npc.glb
        components:
          gltfAnimation:
            clip: [Idle, FaceBlink]
            loop: false
            speed: 1.5
            autoPlay: false
            startTime: 0.25
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	hero := &doc.Layers[0].Objects[0]
	cfg, ok, err := sceneformat.ResolveGLTFAnimationComponent(hero)
	if err != nil || !ok {
		t.Fatalf("ResolveGLTFAnimationComponent(hero) = (%+v, %v, %v)", cfg, ok, err)
	}
	if !slices.Equal(cfg.Clips, []string{"Idle"}) {
		t.Fatalf("hero Clips = %v, want [Idle]", cfg.Clips)
	}
	if !cfg.Loop || cfg.Speed != 1 || !cfg.AutoPlay || cfg.StartTime != 0 || cfg.HasStartTime {
		t.Fatalf("hero defaults = %+v, want loop=true speed=1 autoPlay=true startTime=0 hasStartTime=false", cfg)
	}

	npc := &doc.Layers[0].Objects[1]
	cfg, ok, err = sceneformat.ResolveGLTFAnimationComponent(npc)
	if err != nil || !ok {
		t.Fatalf("ResolveGLTFAnimationComponent(npc) = (%+v, %v, %v)", cfg, ok, err)
	}
	if !slices.Equal(cfg.Clips, []string{"Idle", "FaceBlink"}) {
		t.Fatalf("npc Clips = %v, want [Idle FaceBlink]", cfg.Clips)
	}
	if cfg.Loop || cfg.Speed != 1.5 || cfg.AutoPlay || cfg.StartTime != 0.25 || !cfg.HasStartTime {
		t.Fatalf("npc config = %+v, want loop=false speed=1.5 autoPlay=false startTime=0.25 hasStartTime=true", cfg)
	}

	// YAML encode round-trip preserves both single-string and list forms.
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	cfg2, ok, err := sceneformat.ResolveGLTFAnimationComponent(&doc2.Layers[0].Objects[1])
	if err != nil || !ok {
		t.Fatalf("ResolveGLTFAnimationComponent(npc after round-trip) = (%+v, %v, %v)", cfg2, ok, err)
	}
	if !slices.Equal(cfg2.Clips, []string{"Idle", "FaceBlink"}) || cfg2.Loop || cfg2.Speed != 1.5 || cfg2.AutoPlay || cfg2.StartTime != 0.25 {
		t.Fatalf("npc round-trip mismatch: %+v", cfg2)
	}
}

func TestGLTFAnimationComponentRegistryAndValidation(t *testing.T) {
	if !sceneformat.IsGLTFAnimationComponent(sceneformat.GLTFAnimationComponentName) {
		t.Fatal("IsGLTFAnimationComponent returned false for gltfAnimation")
	}

	reg := sceneformat.GLTFAnimationComponentRegistry()
	if _, ok := reg.Lookup(sceneformat.GLTFAnimationComponentName); !ok {
		t.Fatal("registry missing gltfAnimation")
	}

	// Negative speed (reverse playback) is finite and accepted.
	const validReverse = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Walk
            speed: -0.5
`
	if _, err := sceneformat.ParseWith([]byte(validReverse), sceneformat.ParseOptions{Components: reg}); err != nil {
		t.Fatalf("valid reverse speed rejected: %v", err)
	}

	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown field",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Idle
            unknownField: true
`,
			want: "unknown field",
		},
		{
			name: "negative startTime",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Idle
            startTime: -0.1
`,
			want: "below the minimum",
		},
		{
			name: "empty clip string",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: ""
`,
			want: "non-empty",
		},
		{
			name: "empty clip in list",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: [Idle, ""]
`,
			want: "non-empty",
		},
		{
			name: "non-string clip value",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: 42
`,
			want: "want string or list of strings",
		},
		{
			name: "non-mapping component",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation: Idle
`,
			want: "must be a mapping",
		},
		{
			name: "null clip",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: null
`,
			want: "got null",
		},
		{
			name: "empty clip list",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: []
`,
			want: "must not be empty",
		},
		{
			name: "duplicate clip names",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: [Idle, Idle]
`,
			want: "duplicate clip name",
		},
		{
			name: "speed exceeds float32 range",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Idle
            speed: 1e39
`,
			want: "exceeds float32 range",
		},
		{
			name: "non-finite speed",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Idle
            speed: .inf
`,
			want: "must be finite",
		},
		{
			name: "non-finite startTime",
			yaml: `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            clip: Idle
            startTime: .nan
`,
			want: "must be finite",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
			if _, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith error = %v, want substring %q", err, tc.want)
			}
		})
	}

	// Missing clip is refused on concrete ObjectDoc, but allowed in an override mapping.
	const missingClipObj = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.glb
        components:
          gltfAnimation:
            loop: false
`
	if _, err := sceneformat.Parse([]byte(missingClipObj)); err == nil || !strings.Contains(err.Error(), `requires a "clip" field`) {
		t.Fatalf("missing clip on object error = %v, want requires a \"clip\" field", err)
	}

	const partialOverride = `version: 4
inherits: scenes/base.scene.yaml
overrides:
  hero:
    components:
      gltfAnimation:
        speed: 2.0
`
	if _, err := sceneformat.Parse([]byte(partialOverride)); err != nil {
		t.Fatalf("partial gltfAnimation override should be allowed: %v", err)
	}

	// Non-finite speed via Go API (NaN / Inf) and float32 overflow via CheckField.
	for _, badSpeed := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat32 * 2} {
		if _, err := reg.CheckField(sceneformat.GLTFAnimationComponentName, "speed", badSpeed); err == nil {
			t.Fatalf("CheckField(speed, %v) succeeded, want error", badSpeed)
		}
	}
}

func TestGLTFAnimationComponentSchema(t *testing.T) {
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	comps := s.Definitions["Components"]
	if comps == nil {
		t.Fatal("Components definition missing from SceneSchema")
	}
	ga := comps.Property(sceneformat.GLTFAnimationComponentName)
	if ga == nil {
		t.Fatalf("Components schema missing %q", sceneformat.GLTFAnimationComponentName)
	}
	clipProp := ga.Property("clip")
	if clipProp == nil || len(clipProp.OneOf) != 2 {
		t.Fatalf("gltfAnimation.clip schema should have oneOf [string, array], got %+v", clipProp)
	}
	if clipProp.OneOf[1].MinItems == nil || *clipProp.OneOf[1].MinItems != 1 {
		t.Fatalf("gltfAnimation.clip array schema MinItems = %v, want 1", clipProp.OneOf[1].MinItems)
	}
	for _, field := range []string{"loop", "speed", "autoPlay", "startTime"} {
		if ga.Property(field) == nil {
			t.Fatalf("gltfAnimation schema missing field %q", field)
		}
	}
}
