package sceneformat_test

import (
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
	if !cfg.Loop || cfg.Speed != 1 || !cfg.AutoPlay || cfg.StartTime != 0 {
		t.Fatalf("hero defaults = %+v, want loop=true speed=1 autoPlay=true startTime=0", cfg)
	}

	npc := &doc.Layers[0].Objects[1]
	cfg, ok, err = sceneformat.ResolveGLTFAnimationComponent(npc)
	if err != nil || !ok {
		t.Fatalf("ResolveGLTFAnimationComponent(npc) = (%+v, %v, %v)", cfg, ok, err)
	}
	if !slices.Equal(cfg.Clips, []string{"Idle", "FaceBlink"}) {
		t.Fatalf("npc Clips = %v, want [Idle FaceBlink]", cfg.Clips)
	}
	if cfg.Loop || cfg.Speed != 1.5 || cfg.AutoPlay || cfg.StartTime != 0.25 {
		t.Fatalf("npc config = %+v, want loop=false speed=1.5 autoPlay=false startTime=0.25", cfg)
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
	for _, field := range []string{"loop", "speed", "autoPlay", "startTime"} {
		if ga.Property(field) == nil {
			t.Fatalf("gltfAnimation schema missing field %q", field)
		}
	}
}
