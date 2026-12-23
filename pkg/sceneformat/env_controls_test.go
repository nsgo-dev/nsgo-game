package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestEnvironmentBackgroundControlsAndGroundProjectionRoundTrip(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Showcase",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind: sceneformat.SkyStudio,
				GroundProjection: &sceneformat.GroundProjectionDoc{
					Height: 1.5,
					Radius: 50,
					Center: [3]float32{2, 0, -3},
				},
			},
			BackgroundBlurriness: 0.4,
			BackgroundIntensity:  sceneformat.Float32(0.75),
		},
	}

	raw1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(string(raw1), "backgroundBlurriness: 0.4") {
		t.Errorf("missing backgroundBlurriness in YAML:\n%s", raw1)
	}
	if !strings.Contains(string(raw1), "backgroundIntensity: 0.75") {
		t.Errorf("missing backgroundIntensity in YAML:\n%s", raw1)
	}
	if !strings.Contains(string(raw1), "groundProjection:") || !strings.Contains(string(raw1), "center: [2, 0, -3]") {
		t.Errorf("missing groundProjection flow center in YAML:\n%s", raw1)
	}

	parsed, err := sceneformat.Parse(raw1)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	raw2, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", raw1, raw2)
	}
	if parsed.Environment.BackgroundBlurriness != 0.4 {
		t.Errorf("BackgroundBlurriness = %v, want 0.4", parsed.Environment.BackgroundBlurriness)
	}
	if parsed.Environment.EffectiveBackgroundIntensity() != 0.75 {
		t.Errorf("EffectiveBackgroundIntensity = %v, want 0.75", parsed.Environment.EffectiveBackgroundIntensity())
	}
	gp := parsed.Environment.Sky.GroundProjection
	if gp == nil || gp.Height != 1.5 || gp.Radius != 50 || gp.Center != ([3]float32{2, 0, -3}) {
		t.Fatalf("GroundProjection = %+v", gp)
	}

	// Explicit zero BackgroundIntensity is preserved; zero GroundProjection.Center is omitted.
	docZero := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind: sceneformat.SkyGradient,
				GroundProjection: &sceneformat.GroundProjectionDoc{
					Height: 2,
					Radius: 25,
				},
			},
			BackgroundIntensity: sceneformat.Float32(0),
		},
	}
	rawZero, err := sceneformat.Encode(docZero)
	if err != nil {
		t.Fatalf("Encode zero: %v", err)
	}
	if strings.Contains(string(rawZero), "center:") {
		t.Errorf("zero groundProjection.center should be omitted:\n%s", rawZero)
	}
	parsedZero, err := sceneformat.Parse(rawZero)
	if err != nil {
		t.Fatalf("Parse zero: %v", err)
	}
	if parsedZero.Environment.BackgroundIntensity == nil || parsedZero.Environment.EffectiveBackgroundIntensity() != 0 {
		t.Fatalf("explicit 0 BackgroundIntensity not preserved: %v", parsedZero.Environment.BackgroundIntensity)
	}

	// Nil EnvironmentDoc defaults EffectiveBackgroundIntensity to 1.
	var nilEnv *sceneformat.EnvironmentDoc
	if got := nilEnv.EffectiveBackgroundIntensity(); got != 1 {
		t.Errorf("nil EnvironmentDoc.EffectiveBackgroundIntensity() = %v, want 1", got)
	}
}

func TestEnvironmentBackgroundControlsValidationAndUnknownFields(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	badDocs := map[string]*sceneformat.SceneDoc{
		"blur_negative": {
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{BackgroundBlurriness: -0.1},
		},
		"blur_over_one": {
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{BackgroundBlurriness: 1.1},
		},
		"blur_nan": {
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{BackgroundBlurriness: nan},
		},
		"bg_intensity_negative": {
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{BackgroundIntensity: sceneformat.Float32(-0.5)},
		},
		"bg_intensity_inf": {
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{BackgroundIntensity: &inf},
		},
		"gp_zero_height": {
			Version: sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{
				Sky: &sceneformat.SkyDoc{
					Kind:             sceneformat.SkyStudio,
					GroundProjection: &sceneformat.GroundProjectionDoc{Height: 0, Radius: 20},
				},
			},
		},
		"gp_negative_radius": {
			Version: sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{
				Sky: &sceneformat.SkyDoc{
					Kind:             sceneformat.SkyStudio,
					GroundProjection: &sceneformat.GroundProjectionDoc{Height: 1.5, Radius: -5},
				},
			},
		},
		"gp_nan_center": {
			Version: sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{
				Sky: &sceneformat.SkyDoc{
					Kind:             sceneformat.SkyStudio,
					GroundProjection: &sceneformat.GroundProjectionDoc{Height: 1.5, Radius: 20, Center: [3]float32{nan, 0, 0}},
				},
			},
		},
	}
	for name, doc := range badDocs {
		if err := sceneformat.Validate(doc); err == nil {
			t.Errorf("%s: expected validation error, got nil", name)
		}
	}

	// Unknown field inside groundProjection must be rejected strictly.
	unknownYAML := `version: 4
environment:
  sky:
    kind: studio
    groundProjection:
      height: 1.5
      radius: 30
      unknownField: 123
`
	if _, err := sceneformat.Parse([]byte(unknownYAML)); err == nil {
		t.Fatal("expected unknown field inside sky.groundProjection to be rejected")
	}
}

func TestMergeEnvironmentBackgroundAndGroundProjection(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind: sceneformat.SkyStudio,
				GroundProjection: &sceneformat.GroundProjectionDoc{
					Height: 1.5,
					Radius: 40,
				},
			},
			BackgroundBlurriness: 0.1,
			BackgroundIntensity:  sceneformat.Float32(1.0),
		},
	}
	ours := base.Clone()
	theirs := base.Clone()

	ours.Environment.BackgroundBlurriness = 0.5
	ours.Environment.Sky.GroundProjection.Height = 2.0

	theirs.Environment.BackgroundIntensity = sceneformat.Float32(0.6)
	theirs.Environment.Sky.GroundProjection.Radius = 80

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Environment.BackgroundBlurriness != 0.5 {
		t.Errorf("merged BackgroundBlurriness = %v, want 0.5", res.Doc.Environment.BackgroundBlurriness)
	}
	if res.Doc.Environment.EffectiveBackgroundIntensity() != 0.6 {
		t.Errorf("merged BackgroundIntensity = %v, want 0.6", res.Doc.Environment.EffectiveBackgroundIntensity())
	}
	gp := res.Doc.Environment.Sky.GroundProjection
	if gp == nil || gp.Height != 2.0 || gp.Radius != 80 {
		t.Errorf("merged GroundProjection = %+v, want Height=2 Radius=80", gp)
	}

	// Conflicting edits on GroundProjection.Height produce a field conflict.
	theirsConflict := base.Clone()
	theirsConflict.Environment.Sky.GroundProjection.Height = 3.5
	resC, err := sceneformat.Merge(base, ours, theirsConflict)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if !resC.HasConflicts() {
		t.Fatal("expected conflict on groundProjection.height")
	}
}
