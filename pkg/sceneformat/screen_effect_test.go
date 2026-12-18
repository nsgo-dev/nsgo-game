package sceneformat_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestScreenEffectsRoundTripAndValidation(t *testing.T) {
	raw := []byte("version: 4\nname: fx\nenvironment:\n  lens:\n    chromaticAberration: 0.004\n  screenEffects:\n    - effect: vignette\n      uniforms: {strength: 0.8, radius: 0.3, softness: 0.6, color: '#112233'}\nlayers: []\n")
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), "screenEffects:") {
		t.Fatalf("encoded scene omitted screenEffects: %s", encoded)
	}
	if !strings.Contains(string(encoded), "lens:") {
		t.Fatalf("encoded scene omitted lens: %s", encoded)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("re-parse encoded scene: %v", err)
	}
	encoded2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("re-encode scene: %v", err)
	}
	if !bytes.Equal(encoded, encoded2) {
		t.Fatalf("screenEffects round-trip not deterministic:\nfirst:\n%s\nsecond:\n%s", encoded, encoded2)
	}

	// Clone must deep-copy Uniforms so mutating the clone does not affect the original.
	cloned := doc.Clone()
	cloned.Environment.ScreenEffects[0].Uniforms["strength"] = 0.1
	if doc.Environment.ScreenEffects[0].Uniforms["strength"] != 0.8 {
		t.Fatalf("Clone shared ScreenEffects uniforms map: original strength = %v", doc.Environment.ScreenEffects[0].Uniforms["strength"])
	}

	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown effect",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: scanline}]\nlayers: []\n",
			want: "screenEffects",
		},
		{
			name: "empty effect",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: ''}]\nlayers: []\n",
			want: "effect",
		},
		{
			name: "unknown uniform",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: vignette, uniforms: {bogus: 1}}]\nlayers: []\n",
			want: "uniforms",
		},
		{
			name: "NaN uniform",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: vignette, uniforms: {strength: .nan}}]\nlayers: []\n",
			want: "strength",
		},
		{
			name: "Inf uniform",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: vignette, uniforms: {radius: .inf}}]\nlayers: []\n",
			want: "radius",
		},
		{
			name: "non-numeric uniform",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: vignette, uniforms: {softness: 'wide'}}]\nlayers: []\n",
			want: "softness",
		},
		{
			name: "bad color",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: vignette, uniforms: {color: 'not-a-color'}}]\nlayers: []\n",
			want: "color",
		},
		{
			name: "non-string color",
			yaml: "version: 4\nenvironment:\n  screenEffects: [{effect: vignette, uniforms: {color: 123}}]\nlayers: []\n",
			want: "color",
		},
		{
			name: "version below 4",
			yaml: "version: 3\nenvironment:\n  screenEffects: [{effect: vignette}]\nlayers: []\n",
			want: "version",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestMergeScreenEffectsAndLens(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{Tonemapping: sceneformat.TonemapACES},
		Layers:      []sceneformat.LayerDoc{},
	}
	ours := base.Clone()
	ours.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{{
		Effect:   "vignette",
		Uniforms: map[string]any{"strength": 0.6},
	}}
	theirs := base.Clone()
	theirs.Environment.Lens = &sceneformat.LensDoc{ChromaticAberration: 0.005}

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean merge of disjoint screenEffects and lens, got %+v", res.Conflicts)
	}
	if len(res.Doc.Environment.ScreenEffects) != 1 || res.Doc.Environment.Lens == nil {
		t.Fatalf("merged environment missing screenEffects or lens: %+v", res.Doc.Environment)
	}

	// Merged result must deep-copy Uniforms away from ours.
	res.Doc.Environment.ScreenEffects[0].Uniforms["strength"] = 0.2
	if ours.Environment.ScreenEffects[0].Uniforms["strength"] != 0.6 {
		t.Fatalf("Merge shared ScreenEffects uniforms with ours: %v", ours.Environment.ScreenEffects[0].Uniforms["strength"])
	}

	// nil vs empty slice should not conflict.
	emptyOurs := base.Clone()
	emptyOurs.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{}
	resNilEmpty, err := sceneformat.Merge(base, emptyOurs, theirs)
	if err != nil {
		t.Fatalf("Merge nil vs empty: %v", err)
	}
	if resNilEmpty.HasConflicts() {
		t.Fatalf("nil vs empty ScreenEffects caused conflict: %+v", resNilEmpty.Conflicts)
	}

	// Both sides modifying screenEffects differently should conflict on environment.screenEffects.
	theirsFX := base.Clone()
	theirsFX.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{{
		Effect:   "vignette",
		Uniforms: map[string]any{"strength": 0.9},
	}}
	resConflict, err := sceneformat.Merge(base, ours, theirsFX)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if len(resConflict.Conflicts) != 1 || resConflict.Conflicts[0].Field != "environment.screenEffects" {
		t.Fatalf("conflicts = %+v, want single environment.screenEffects conflict", resConflict.Conflicts)
	}
}
