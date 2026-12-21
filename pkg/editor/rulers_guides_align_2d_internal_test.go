package editor

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestParseViewStateGuides2DRejectsNonFiniteCapAndDeduplicates(t *testing.T) {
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

	// Reject guide arrays exceeding MaxGuidesPerAxis2D on either axis.
	var many strings.Builder
	for i := range MaxGuidesPerAxis2D + 1 {
		if i > 0 {
			many.WriteString(", ")
		}
		fmt.Fprintf(&many, "%d", i)
	}
	overH := base + "    guides2D:\n      horizontal: [" + many.String() + "]\n"
	if _, err := parseViewState([]byte(overH)); err == nil || !strings.Contains(err.Error(), "horizontal") {
		t.Fatalf("parseViewState(>MaxGuidesPerAxis2D horizontal) err = %v, want error", err)
	}
	overV := base + "    guides2D:\n      vertical: [" + many.String() + "]\n"
	if _, err := parseViewState([]byte(overV)); err == nil || !strings.Contains(err.Error(), "vertical") {
		t.Fatalf("parseViewState(>MaxGuidesPerAxis2D vertical) err = %v, want error", err)
	}

	// Deterministic encoding sorts guides ascending, deduplicates identical coordinates, and normalizes -0.
	v, err := parseViewState([]byte(base + "    guides2D:\n      horizontal: [200, -10, 48, 48, 200]\n      vertical: [64, -0.0, 0, 64]\n"))
	if err != nil {
		t.Fatalf("parseViewState valid guides: %v", err)
	}
	enc, err := encodeViewState(v)
	if err != nil {
		t.Fatalf("encodeViewState: %v", err)
	}
	txt := string(enc)
	if !strings.Contains(txt, "horizontal: [-10, 48, 200]") || !strings.Contains(txt, "vertical: [0, 64]") {
		t.Fatalf("encoded guides not canonically sorted and deduplicated:\n%s", txt)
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

func TestRulerTicks2DEdgeCasesLabelOverflowRotationAndHistoryPreview(t *testing.T) {
	// Huge coordinate must not overflow int64 (which would format as -9223372036854775808).
	hugeLabel := formatRulerLabel2D(1e19, 1e18)
	if strings.Contains(hugeLabel, "9223372036854775808") || hugeLabel == "" {
		t.Fatalf("formatRulerLabel2D(1e19, 1e18) = %q, want non-overflow float label", hugeLabel)
	}
	negHugeLabel := formatRulerLabel2D(-5e20, 1e19)
	if strings.Contains(negHugeLabel, "9223372036854775808") || !strings.HasPrefix(negHugeLabel, "-") {
		t.Fatalf("formatRulerLabel2D(-5e20, 1e19) = %q, want negative non-overflow label", negHugeLabel)
	}

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.SetCanvasSize(640, 360)
	ed.SetShowRulers(true)
	ed.view2DFree = true

	// Extreme finite zooms produce bounded, non-empty tick slices.
	for _, z := range []float32{1e-4, 1e4} {
		ed.view2D = View2D{X: 0, Y: 0, Zoom: z}
		for _, axis := range []int{0, 1} {
			ticks := ed.RulerTicks2D(axis)
			if len(ticks) == 0 || len(ticks) > maxRulerTicksPerAxis+4 {
				t.Fatalf("RulerTicks2D(axis=%d, zoom=%v) len=%d, want 1..%d", axis, z, len(ticks), maxRulerTicksPerAxis+4)
			}
		}
	}

	// Zero and NaN zooms return nil cleanly without panicking.
	for _, z := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))} {
		ed.view2D = View2D{X: 0, Y: 0, Zoom: z}
		if ticks := ed.RulerTicks2D(0); ticks != nil {
			t.Fatalf("RulerTicks2D(zoom=%v) = %v, want nil", z, ticks)
		}
	}

	// Rotated View2D suppresses mismatched world X/Y ticks.
	ed.view2D = View2D{X: 0, Y: 0, Zoom: 1, Rotation: float32(math.Pi / 6)}
	if ticks := ed.RulerTicks2D(0); ticks != nil {
		t.Fatalf("rotated RulerTicks2D(0) = %d ticks, want nil", len(ticks))
	}
	if ticks := ed.RulerTicks2D(1); ticks != nil {
		t.Fatalf("rotated RulerTicks2D(1) = %d ticks, want nil", len(ticks))
	}

	// HistoryPreviewActive suppresses RulerCursor2D and pointInRulerChrome2D consistently with PickRuler2D/drawRulers2D.
	ed.view2D = View2D{X: 0, Y: 0, Zoom: 1}
	ed.SetViewportPointer2D(120, 120)
	if _, _, ok := ed.RulerCursor2D(); !ok {
		t.Fatal("expected RulerCursor2D ok=true before history preview")
	}
	if !ed.pointInRulerChrome2D(8, 8) {
		t.Fatal("expected pointInRulerChrome2D(8, 8)=true before history preview")
	}
	ed.historyPanel.preview = &historyPreviewState{}
	if _, _, ok := ed.RulerCursor2D(); ok {
		t.Fatal("RulerCursor2D returned ok=true during HistoryPreviewActive")
	}
	if ed.pointInRulerChrome2D(8, 8) {
		t.Fatal("pointInRulerChrome2D returned true during HistoryPreviewActive")
	}
	ed.historyPanel.preview = nil
}
