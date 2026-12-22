//go:build !(js && wasm)

package main

import (
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestCompareSoftwareReferencesPassesAndRejectsBlank(t *testing.T) {
	refDir := t.TempDir()
	diffDir := t.TempDir()

	// Dump references at a compact size so unit tests stay sub-second.
	if err := run([]string{"-dump-refs", refDir, "-width", "64", "-height", "48"}); err != nil {
		t.Fatalf("dump-refs: %v", err)
	}

	metaBytes, err := json.Marshal(captureMeta{
		API:     gpu.APIWebGPU,
		Adapter: "unit-test-adapter",
		Width:   64,
		Height:  48,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refDir, "meta.json"), metaBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Exact software references must pass under WebGPU tolerances.
	if err := run([]string{"-compare", refDir, "-diff-dir", diffDir, "-require-api", "webgpu", "-width", "64", "-height", "48"}); err != nil {
		t.Fatalf("compare identical references failed: %v", err)
	}

	// Wrong required API must fail loudly.
	if err := run([]string{"-compare", refDir, "-require-api", "webgl2", "-width", "64", "-height", "48"}); err == nil {
		t.Fatal("compare with mismatched -require-api succeeded, want error")
	}

	// Overwriting one scene with a solid black PNG must fail and emit diff artifacts.
	black := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			black.SetRGBA(x, y, color.RGBA{A: 255})
		}
	}
	corpus, err := scenemodel.BackendParityCorpus(64, 48)
	if err != nil {
		t.Fatal(err)
	}
	if err := gametest.WritePNG(filepath.Join(refDir, corpus[0].Name+".png"), black); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-compare", refDir, "-diff-dir", diffDir, "-width", "64", "-height", "48"}); err == nil {
		t.Fatal("compare with black frame succeeded, want failure")
	}
	if _, err := os.Stat(filepath.Join(diffDir, corpus[0].Name+"_webgpu.parity.png")); err != nil {
		t.Fatalf("expected diff PNG in %s: %v", diffDir, err)
	}
}
