package editor

import (
	"bytes"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestViewStateBookmarksValidationAndRoundTrip(t *testing.T) {
	validYAML := []byte(`version: 1
scenes:
  - path: scenes/main.scene.yaml
    camera3D:
      target: [0, 0, 0]
      yaw: 0.5
      pitch: 0.3
      distance: 100
      fov: 1.0471976
      near: 0.5
      far: 5000
    bookmarks:
      - slot: 3
        camera3D:
          target: [1, 2, 3]
          yaw: 1.2
          pitch: 0.4
          distance: 50
          fov: 1
          near: 0.5
          far: 2000
      - slot: 1
        camera3D:
          target: [0, 0, 0]
          yaw: 0
          pitch: 1.5707964
          distance: 80
          fov: 1
          near: 0.5
          far: 2000
          orthographic: true
`)
	v, err := parseViewState(validYAML)
	if err != nil {
		t.Fatalf("parseViewState valid bookmarks: %v", err)
	}
	out1, err := encodeViewState(v)
	if err != nil {
		t.Fatalf("encodeViewState: %v", err)
	}
	v2, err := parseViewState(out1)
	if err != nil {
		t.Fatalf("re-parse encoded bookmarks: %v\n%s", err, out1)
	}
	if len(v2.Scenes) != 1 || len(v2.Scenes[0].Bookmarks) != 2 {
		t.Fatalf("expected 2 bookmarks after round trip, got %+v", v2.Scenes)
	}
	// Canonical output must sort slots ascending (1 before 3).
	if v2.Scenes[0].Bookmarks[0].Slot != 1 || v2.Scenes[0].Bookmarks[1].Slot != 3 {
		t.Fatalf("bookmarks not sorted by slot: %+v", v2.Scenes[0].Bookmarks)
	}
	out2, err := encodeViewState(v2)
	if err != nil || !bytes.Equal(out1, out2) {
		t.Fatalf("bookmark viewstate encode not deterministic:\n%s\nvs\n%s", out1, out2)
	}

	// Invalid bookmark inputs must be refused.
	baseScene := "version: 1\nscenes:\n  - path: a.yaml\n    camera3D:\n      target: [0, 0, 0]\n      yaw: 0\n      pitch: 0\n      distance: 100\n      fov: 1\n      near: 0.5\n      far: 1000\n    bookmarks:\n"
	badCases := map[string]string{
		"slot 0":     baseScene + "      - slot: 0\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"slot 10":    baseScene + "      - slot: 10\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"dup slot":   baseScene + "      - slot: 2\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n      - slot: 2\n        camera3D: {target: [1,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"nan camera": baseScene + "      - slot: 1\n        camera3D: {target: [0,0,0], yaw: .nan, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
		"extra key":  baseScene + "      - slot: 1\n        bogus: true\n        camera3D: {target: [0,0,0], yaw: 0, pitch: 0, distance: 10, fov: 1, near: 0.5, far: 100}\n",
	}
	for name, doc := range badCases {
		if _, err := parseViewState([]byte(doc)); err == nil {
			t.Errorf("%s: parseViewState accepted invalid YAML:\n%s", name, doc)
		}
	}
}

func TestViewport3DMultiPaneGPURendererLifecycleNoLeaks(t *testing.T) {
	ed := openCourtyard(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return EditorView(cx, ed) }, nsgotest.Size(820, 560))
	app.Advance(20 * time.Millisecond)

	if ed.gpuRenderers3D != 1 {
		t.Fatalf("Single layout active GPU renderers = %d, want 1", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutSplit) })
	app.Settle()
	app.Advance(20 * time.Millisecond)
	if ed.gpuRenderers3D != 2 {
		t.Fatalf("Split layout active GPU renderers = %d, want 2", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutQuad) })
	app.Settle()
	app.Advance(20 * time.Millisecond)
	if ed.gpuRenderers3D != 4 {
		t.Fatalf("Quad layout active GPU renderers = %d, want 4", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewport3DLayout(Viewport3DLayoutSingle) })
	app.Settle()
	app.Advance(20 * time.Millisecond)
	if ed.gpuRenderers3D != 1 {
		t.Fatalf("Back to Single layout active GPU renderers = %d, want 1", ed.gpuRenderers3D)
	}

	app.Post(func() { ed.SetViewMode(ViewMode2D) })
	app.Settle()
	if ed.gpuRenderers3D != 0 {
		t.Fatalf("2D mode active GPU renderers = %d, want 0 (leaked renderer)", ed.gpuRenderers3D)
	}
}
