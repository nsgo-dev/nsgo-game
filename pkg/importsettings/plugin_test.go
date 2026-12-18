package importsettings_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
)

func TestPluginSidecarRoundTripAndKeyOrder(t *testing.T) {
	in := &importsettings.File{
		Version: importsettings.CurrentVersion,
		Plugin: &importsettings.Plugin{
			Importer: "skelkit.skeleton",
			Settings: map[string]any{
				"scale":         0.5,
				"premultiplied": true,
				"bones":         16,
				"wholeFloat":    2.0,
				"mode":          "baked",
				"tags":          []any{"hero", "rig"},
				"origin":        map[string]any{"x": 0.0, "y": -1.5},
			},
		},
		Credit: &importsettings.Credit{
			Author:  "Kenney",
			License: "CC0-1.0",
		},
	}

	data, err := importsettings.Encode(in)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	want := importsettings.SchemaCommentV2 + `
version: 2
plugin:
  importer: skelkit.skeleton
  settings:
    bones: 16
    mode: baked
    origin:
      x: 0.0
      "y": -1.5
    premultiplied: true
    scale: 0.5
    tags:
      - hero
      - rig
    wholeFloat: 2.0
credit:
  author: Kenney
  license: CC0-1.0
`
	if string(data) != want {
		t.Fatalf("Encode =\n%s\nwant\n%s", data, want)
	}

	parsed, err := importsettings.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !reflect.DeepEqual(parsed, in) {
		t.Fatalf("round trip = %#v\nwant %#v", parsed, in)
	}

	again, err := importsettings.Encode(parsed)
	if err != nil {
		t.Fatalf("second Encode: %v", err)
	}
	if !bytes.Equal(again, data) {
		t.Fatalf("second Encode differs:\n%s\nwant\n%s", again, data)
	}
}

func TestPluginSidecarVersion1UnchangedAndRefusesPlugin(t *testing.T) {
	v1 := &importsettings.File{
		Version: importsettings.MinVersion,
		Image:   &importsettings.Image{Filter: "nearest"},
	}
	data, err := importsettings.Encode(v1)
	if err != nil {
		t.Fatalf("Encode v1: %v", err)
	}
	want := importsettings.SchemaComment + "\nversion: 1\nimage:\n  filter: nearest\n"
	if string(data) != want {
		t.Fatalf("v1 Encode =\n%s\nwant\n%s", data, want)
	}

	if _, err := importsettings.Parse([]byte("version: 1\nplugin:\n  importer: skelkit.skeleton\n")); err == nil || !strings.Contains(err.Error(), "requires version 2") {
		t.Fatalf("Parse v1 with plugin = %v, want version 2 requirement error", err)
	}
}

func TestPluginSidecarRefusesInvalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown plugin key", "version: 2\nplugin:\n  importer: skelkit.skeleton\n  extra: true\n", "extra"},
		{"missing importer", "version: 2\nplugin:\n  settings:\n    scale: 1\n", "importer"},
		{"importer without dot", "version: 2\nplugin:\n  importer: skeleton\n", "importer"},
		{"importer trailing dot", "version: 2\nplugin:\n  importer: skelkit.\n", "importer"},
		{"importer leading dot", "version: 2\nplugin:\n  importer: .skeleton\n", "importer"},
		{"importer double dot", "version: 2\nplugin:\n  importer: skelkit..skeleton\n", "importer"},
		{"importer with space", "version: 2\nplugin:\n  importer: skel kit.skeleton\n", "importer"},
		{"plugin with image", "version: 2\nimage: {}\nplugin:\n  importer: skelkit.skeleton\n", "not image and plugin"},
		{"null setting value", "version: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    scale: null\n", "null"},
		{"nan setting value", "version: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    scale: .nan\n", "finite"},
		{"inf setting value", "version: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    scale: .inf\n", "finite"},
		{"timestamp value", "version: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    date: 2026-01-01\n", "unsupported value type"},
		{"version 3 refused", "version: 3\nplugin:\n  importer: skelkit.skeleton\n", "version 3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := importsettings.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%s) = %v, want substring %q", tc.name, err, tc.want)
			}
		})
	}

	// Negative zero normalizes to positive zero cleanly and NaN is rejected by Encode.
	negZero := math.Copysign(0, -1)
	enc, err := importsettings.Encode(&importsettings.File{
		Version: 2,
		Plugin: &importsettings.Plugin{
			Importer: "skelkit.skeleton",
			Settings: map[string]any{"offset": negZero},
		},
	})
	if err != nil {
		t.Fatalf("Encode -0.0: %v", err)
	}
	if strings.Contains(string(enc), "-0") {
		t.Fatalf("Encode kept negative zero:\n%s", enc)
	}
	if _, err := importsettings.Encode(&importsettings.File{
		Version: 2,
		Plugin: &importsettings.Plugin{
			Importer: "skelkit.skeleton",
			Settings: map[string]any{"bad": math.NaN()},
		},
	}); err == nil {
		t.Fatal("Encode accepted NaN in plugin.settings")
	}
}

func TestSplitImporter(t *testing.T) {
	for _, tc := range []struct {
		in         string
		plugin, id string
		ok         bool
	}{
		{"skelkit.skeleton", "skelkit", "skeleton", true},
		{"org.skelkit.skeleton", "org.skelkit", "skeleton", true},
		{"", "", "", false},
		{"skeleton", "", "", false},
		{".skeleton", "", "", false},
		{"skelkit.", "", "", false},
		{"skelkit..skeleton", "", "", false},
		{"org..skelkit.skeleton", "", "", false},
		{"skel kit.skeleton", "", "", false},
		{"skel/kit.skeleton", "", "", false},
		{"skel\\kit.skeleton", "", "", false},
		{"skelkit.skele/ton", "", "", false},
		{"skelkit.skele\nton", "", "", false},
	} {
		p, id, ok := importsettings.SplitImporter(tc.in)
		if p != tc.plugin || id != tc.id || ok != tc.ok {
			t.Errorf("SplitImporter(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.in, p, id, ok, tc.plugin, tc.id, tc.ok)
		}
	}
}

func TestPluginSidecarEmptyNestedMapRoundTrip(t *testing.T) {
	in := &importsettings.File{
		Version: importsettings.CurrentVersion,
		Plugin: &importsettings.Plugin{
			Importer: "skelkit.skeleton",
			Settings: map[string]any{
				"nested": map[string]any{},
			},
		},
	}
	data, err := importsettings.Encode(in)
	if err != nil {
		t.Fatalf("Encode empty nested map: %v", err)
	}
	parsed, err := importsettings.Parse(data)
	if err != nil {
		t.Fatalf("Parse empty nested map: %v\n%s", err, data)
	}
	if !reflect.DeepEqual(parsed, in) {
		t.Fatalf("round trip = %#v, want %#v", parsed, in)
	}
	again, err := importsettings.Encode(parsed)
	if err != nil {
		t.Fatalf("second Encode: %v", err)
	}
	if !bytes.Equal(again, data) {
		t.Fatalf("second Encode differs:\n%s\nwant\n%s", again, data)
	}
}
