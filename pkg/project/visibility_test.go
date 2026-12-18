package project_test

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestVisibilityLayersRoundTripValidationAndResolver(t *testing.T) {
	raw := []byte(`version: 2
name: SplitView
id: dev.nsgo.test.splitview
appVersion: 0.1.0
window:
  width: 640
  height: 360
visibilityLayers:
  - name: p1
    bit: 0
  - name: p2
    bit: 1
  - name: minimap
    bit: 4
`)

	f, err := project.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(f.VisibilityLayers) != 3 {
		t.Fatalf("VisibilityLayers len = %d, want 3", len(f.VisibilityLayers))
	}
	enc, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(enc, raw) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", enc, raw)
	}

	cp := f.Clone()
	cp.VisibilityLayers[0].Name = "mutated"
	if f.VisibilityLayers[0].Name != "p1" {
		t.Fatal("Clone shared VisibilityLayers backing slice")
	}

	mask, err := f.VisibilityLayerMask("p1", "minimap")
	if err != nil || mask != (1<<0)|(1<<4) {
		t.Fatalf("VisibilityLayerMask = (%#x, %v), want (%#x, nil)", mask, err, uint32((1<<0)|(1<<4)))
	}
	if _, err := f.VisibilityLayerMask("unknown"); err == nil {
		t.Fatal("expected error for unknown visibility layer")
	}

	// Resolver supplies VisibilityLayers automatically to sceneformat.Build.
	fsys := fstest.MapFS{
		"game.yaml": {Data: raw},
	}
	resolver := project.NewResolver(fsys)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:             "p1_only",
			VisibilityLayers: []string{"p1"},
			Objects: []sceneformat.ObjectDoc{{
				ID:               "blip",
				VisibilityLayers: []string{"minimap"},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build with project.Resolver: %v", err)
	}
	if built.Layer("p1_only").VisibilityLayers != 1<<0 {
		t.Fatalf("built layer mask = %#x, want 0x1", built.Layer("p1_only").VisibilityLayers)
	}
	if built.Object("blip").VisibilityLayers != 1<<4 {
		t.Fatalf("built object mask = %#x, want 0x10", built.Object("blip").VisibilityLayers)
	}

	// Validation errors.
	badCases := []struct {
		name   string
		layers []project.VisibilityLayer
		want   string
	}{
		{"dup name", []project.VisibilityLayer{{Name: "p1", Bit: 0}, {Name: "p1", Bit: 1}}, "duplicate visibility layer"},
		{"dup bit", []project.VisibilityLayer{{Name: "p1", Bit: 0}, {Name: "p2", Bit: 0}}, "reuses bit 0"},
		{"bit negative", []project.VisibilityLayer{{Name: "p1", Bit: -1}}, "must be in [0, 31]"},
		{"bit too high", []project.VisibilityLayer{{Name: "p1", Bit: 32}}, "must be in [0, 31]"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			bad := f.Clone()
			bad.VisibilityLayers = tc.layers
			if err := project.Validate(bad); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want error containing %q", err, tc.want)
			}
		})
	}
}
