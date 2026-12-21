package editor

import (
	"strings"
	"testing"
)

func TestParseViewStateGuides2DRejectsNonFiniteAndSortsDeterministically(t *testing.T) {
	base := "version: 1\nscenes:\n  - path: scenes/main.yaml\n    camera3D:\n      target: [0, 0, 0]\n      yaw: 0\n      pitch: 0\n      distance: 10\n      fov: 60\n      near: 0.1\n      far: 100\n"

	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{"horiz-nan", base + "    guides2D:\n      horizontal: [.nan]\n", "horizontal[0]"},
		{"horiz-posinf", base + "    guides2D:\n      horizontal: [.inf]\n", "horizontal[0]"},
		{"horiz-neginf", base + "    guides2D:\n      horizontal: [-.inf]\n", "horizontal[0]"},
		{"vert-nan", base + "    guides2D:\n      vertical: [10, .nan]\n", "vertical[1]"},
		{"vert-posinf", base + "    guides2D:\n      vertical: [.inf]\n", "vertical[0]"},
		{"vert-neginf", base + "    guides2D:\n      vertical: [-.inf]\n", "vertical[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseViewState([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parseViewState(%s) err = %v, want substring %q", tc.name, err, tc.want)
			}
		})
	}

	// Deterministic encoding sorts guides ascending and omits empty guides2D.
	v, err := parseViewState([]byte(base + "    guides2D:\n      horizontal: [200, -10, 48]\n      vertical: [64, 0]\n"))
	if err != nil {
		t.Fatalf("parseViewState valid guides: %v", err)
	}
	enc, err := encodeViewState(v)
	if err != nil {
		t.Fatalf("encodeViewState: %v", err)
	}
	txt := string(enc)
	if !strings.Contains(txt, "horizontal: [-10, 48, 200]") || !strings.Contains(txt, "vertical: [0, 64]") {
		t.Fatalf("encoded guides not canonically sorted:\n%s", txt)
	}
	v2, err := parseViewState(enc)
	if err != nil {
		t.Fatalf("round-trip parseViewState: %v", err)
	}
	enc2, err := encodeViewState(v2)
	if err != nil {
		t.Fatalf("round-trip encodeViewState: %v", err)
	}
	if string(enc) != string(enc2) {
		t.Fatalf("encodeViewState not deterministic:\n%s\nvs\n%s", enc, enc2)
	}
}
