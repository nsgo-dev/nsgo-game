package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestEnvironmentLensRoundTripAndDefaults(t *testing.T) {
	const src = `version: 4
environment:
  tonemapping: aces
  lens:
    distortion:
      k1: 0.08
      k2: 0.02
      scale: 0.94
    chromaticAberration: 0.004
    vignette:
      strength: 0.5
      radius: 0.55
      softness: 0.4
      color: "#000000"
    grain:
      strength: 0.06
      size: 1.5
      seed: 7
layers:
  - name: world
    objects:
      - id: sun
        rotX: -45
        rotY: 30
        light:
          kind: directional
          intensity: 3
      - id: cam
        posZ: 6
        y: 1
        camera:
          fov: 50
      - id: cube
        mesh: box
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse full lens scene: %v", err)
	}
	if doc.Environment == nil || doc.Environment.Lens == nil {
		t.Fatal("Environment.Lens is nil")
	}
	lens := doc.Environment.Lens
	if lens.Distortion == nil || lens.Distortion.K1 != 0.08 || lens.Distortion.K2 != 0.02 || lens.Distortion.EffectiveScale() != 0.94 {
		t.Fatalf("Distortion = %+v", lens.Distortion)
	}
	if lens.ChromaticAberration != 0.004 {
		t.Fatalf("ChromaticAberration = %v, want 0.004", lens.ChromaticAberration)
	}
	if lens.Vignette == nil || lens.Vignette.Strength != 0.5 || lens.Vignette.EffectiveRadius() != 0.55 || lens.Vignette.EffectiveSoftness() != 0.4 || lens.Vignette.EffectiveColor() != "#000000" {
		t.Fatalf("Vignette = %+v", lens.Vignette)
	}
	if lens.Grain == nil || lens.Grain.Strength != 0.06 || lens.Grain.EffectiveSize() != 1.5 || lens.Grain.Seed != 7 {
		t.Fatalf("Grain = %+v", lens.Grain)
	}

	// Deterministic round-trip.
	first, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode first: %v", err)
	}
	reparsed, err := sceneformat.Parse(first)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	second, err := sceneformat.Encode(reparsed)
	if err != nil {
		t.Fatalf("Encode second: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("round-trip mismatch:\nfirst:\n%s\nsecond:\n%s", first, second)
	}

	// Unknown fields inside environment.lens are refused.
	const unknownField = `version: 4
environment:
  lens:
    bogus: 1
`
	if _, err := sceneformat.Parse([]byte(unknownField)); err == nil {
		t.Fatal("Parse accepted unknown field inside environment.lens")
	}

	// Minimal repro scene from #3243 parses cleanly and defaults omitted scale/size/vignette values.
	const repro = `version: 4
environment:
  tonemapping: aces
  lens:
    distortion: { k1: 0.1 }
    chromaticAberration: 0.005
    grain: { strength: 0.08, seed: 1 }
layers:
  - name: world
    objects:
      - id: sun
        rotX: -45
        rotY: 30
        light:
          kind: directional
          intensity: 3
      - id: cam
        posZ: 6
        y: 1
        camera:
          fov: 50
      - id: cube
        mesh: box
`
	reproDoc, err := sceneformat.Parse([]byte(repro))
	if err != nil {
		t.Fatalf("Parse repro scene: %v", err)
	}
	if got := reproDoc.Environment.Lens.Distortion.EffectiveScale(); got != 1 {
		t.Fatalf("omitted distortion scale defaulted to %v, want 1", got)
	}
	if got := reproDoc.Environment.Lens.Grain.EffectiveSize(); got != 1 {
		t.Fatalf("omitted grain size defaulted to %v, want 1", got)
	}

	// Nil and explicit-zero defaults.
	var nilDist *sceneformat.LensDistortionDoc
	var nilVig *sceneformat.LensVignetteDoc
	var nilGrain *sceneformat.FilmGrainDoc
	if nilDist.EffectiveScale() != 1 || nilVig.EffectiveRadius() != 0.5 || nilVig.EffectiveSoftness() != 0.5 || nilVig.EffectiveColor() != "#000000" || nilGrain.EffectiveSize() != 1 {
		t.Fatal("unexpected nil Effective* defaults")
	}
	zero := float32(0)
	hardVig := &sceneformat.LensVignetteDoc{Strength: 0.8, Radius: &zero, Softness: &zero}
	if hardVig.EffectiveRadius() != 0 || hardVig.EffectiveSoftness() != 0 {
		t.Fatalf("explicit 0 vignette radius/softness = (%v, %v), want (0, 0)", hardVig.EffectiveRadius(), hardVig.EffectiveSoftness())
	}

	// Clone deep-copies all nested pointers.
	clone := doc.Clone()
	clone.Environment.Lens.Distortion.K1 = 0.5
	*clone.Environment.Lens.Distortion.Scale = 0.5
	clone.Environment.Lens.ChromaticAberration = 0.02
	clone.Environment.Lens.Vignette.Strength = 0.9
	*clone.Environment.Lens.Vignette.Radius = 0.1
	*clone.Environment.Lens.Vignette.Softness = 0.2
	clone.Environment.Lens.Grain.Strength = 0.5
	*clone.Environment.Lens.Grain.Size = 3
	if doc.Environment.Lens.Distortion.K1 != 0.08 || *doc.Environment.Lens.Distortion.Scale != 0.94 ||
		doc.Environment.Lens.ChromaticAberration != 0.004 ||
		doc.Environment.Lens.Vignette.Strength != 0.5 || *doc.Environment.Lens.Vignette.Radius != 0.55 || *doc.Environment.Lens.Vignette.Softness != 0.4 ||
		doc.Environment.Lens.Grain.Strength != 0.06 || *doc.Environment.Lens.Grain.Size != 1.5 {
		t.Fatal("mutating cloned Lens mutated original")
	}
}

func TestEnvironmentLensValidationRejectsInvalidValuesWithFieldPaths(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	zero := float32(0)
	neg := float32(-0.5)
	tiny := float32(0.06)
	huge := float32(16.5)

	cases := []struct {
		name string
		lens *sceneformat.LensDoc
		path []string
	}{
		{"k1 nan", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{K1: nan}}, []string{"environment", "lens", "distortion", "k1"}},
		{"k2 inf", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{K2: inf}}, []string{"environment", "lens", "distortion", "k2"}},
		{"scale zero", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &zero}}, []string{"environment", "lens", "distortion", "scale"}},
		{"scale negative", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &neg}}, []string{"environment", "lens", "distortion", "scale"}},
		{"scale nan", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &nan}}, []string{"environment", "lens", "distortion", "scale"}},
		{"scale inf", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &inf}}, []string{"environment", "lens", "distortion", "scale"}},
		{"scale below 1/16", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &tiny}}, []string{"environment", "lens", "distortion", "scale"}},
		{"scale above 16", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &huge}}, []string{"environment", "lens", "distortion", "scale"}},
		{"chromaticAberration nan", &sceneformat.LensDoc{ChromaticAberration: nan}, []string{"environment", "lens", "chromaticAberration"}},
		{"chromaticAberration inf", &sceneformat.LensDoc{ChromaticAberration: inf}, []string{"environment", "lens", "chromaticAberration"}},
		{"vignette strength negative", &sceneformat.LensDoc{Vignette: &sceneformat.LensVignetteDoc{Strength: -0.1}}, []string{"environment", "lens", "vignette", "strength"}},
		{"vignette strength > 1", &sceneformat.LensDoc{Vignette: &sceneformat.LensVignetteDoc{Strength: 1.1}}, []string{"environment", "lens", "vignette", "strength"}},
		{"vignette strength nan", &sceneformat.LensDoc{Vignette: &sceneformat.LensVignetteDoc{Strength: nan}}, []string{"environment", "lens", "vignette", "strength"}},
		{"vignette radius negative", &sceneformat.LensDoc{Vignette: &sceneformat.LensVignetteDoc{Radius: &neg}}, []string{"environment", "lens", "vignette", "radius"}},
		{"vignette softness nan", &sceneformat.LensDoc{Vignette: &sceneformat.LensVignetteDoc{Softness: &nan}}, []string{"environment", "lens", "vignette", "softness"}},
		{"vignette color invalid", &sceneformat.LensDoc{Vignette: &sceneformat.LensVignetteDoc{Color: "not-a-color"}}, []string{"environment", "lens", "vignette", "color"}},
		{"grain strength negative", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Strength: -0.01}}, []string{"environment", "lens", "grain", "strength"}},
		{"grain strength > 1", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Strength: 1.5}}, []string{"environment", "lens", "grain", "strength"}},
		{"grain size zero", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Size: &zero}}, []string{"environment", "lens", "grain", "size"}},
		{"grain size negative", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Size: &neg}}, []string{"environment", "lens", "grain", "size"}},
		{"grain size inf", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Size: &inf}}, []string{"environment", "lens", "grain", "size"}},
		{"grain seed negative", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Seed: -1}}, []string{"environment", "lens", "grain", "seed"}},
		{"grain seed 2^24", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Seed: 1 << 24}}, []string{"environment", "lens", "grain", "seed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version:     4,
				Environment: &sceneformat.EnvironmentDoc{Lens: tc.lens},
			}
			err := sceneformat.Validate(doc)
			if err == nil {
				t.Fatalf("Validate(%s) = nil, want error", tc.name)
			}
			fe, ok := errors.AsType[*sceneformat.FieldError](err)
			if !ok {
				t.Fatalf("Validate(%s) err = %T (%v), want *FieldError", tc.name, err, err)
			}
			if !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("FieldError.Path = %v, want %v", fe.Path, tc.path)
			}
		})
	}
}

// The bounds are the range postfx draws distinctly: LensDistortionEffect clamps Scale to [1/16, 16] and FilmGrainEffect resets a seed of 2^24 or more to 0.
func TestEnvironmentLensValidationAcceptsRangeBounds(t *testing.T) {
	minScale := float32(sceneformat.MinLensDistortionScale)
	maxScale := float32(sceneformat.MaxLensDistortionScale)
	cases := []struct {
		name string
		lens *sceneformat.LensDoc
	}{
		{"scale 1/16", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &minScale}}},
		{"scale 16", &sceneformat.LensDoc{Distortion: &sceneformat.LensDistortionDoc{Scale: &maxScale}}},
		{"grain seed 2^24-1", &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Seed: sceneformat.MaxFilmGrainSeed}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{Version: 4, Environment: &sceneformat.EnvironmentDoc{Lens: tc.lens}}
			if err := sceneformat.Validate(doc); err != nil {
				t.Fatalf("Validate(%s) = %v, want nil", tc.name, err)
			}
		})
	}
}

func TestEnvironmentLensMerge(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 4,
		Environment: &sceneformat.EnvironmentDoc{
			Lens: &sceneformat.LensDoc{
				Distortion:          &sceneformat.LensDistortionDoc{K1: 0.05},
				ChromaticAberration: 0.002,
				Vignette:            &sceneformat.LensVignetteDoc{Strength: 0.3},
				Grain:               &sceneformat.FilmGrainDoc{Strength: 0.05, Seed: 1},
			},
		},
	}
	ours := base.Clone()
	ours.Environment.Lens.Distortion.K1 = 0.1
	ours.Environment.Lens.Vignette.Color = "#101020"

	theirs := base.Clone()
	theirs.Environment.Lens.ChromaticAberration = 0.006
	theirs.Environment.Lens.Grain.Seed = 9

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	got := res.Doc.Environment.Lens
	if got.Distortion.K1 != 0.1 || got.Vignette.Color != "#101020" || got.ChromaticAberration != 0.006 || got.Grain.Seed != 9 {
		t.Fatalf("merged lens lost non-conflicting edits: %+v", got)
	}
}
