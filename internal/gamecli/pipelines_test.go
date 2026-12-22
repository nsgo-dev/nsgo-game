package gamecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestCheckValidatesPipelineManifests(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"scenes/level.pipelines.yaml": "version: 1\nvariants:\n  - kind: mesh\n    shading: lit\n    cull: back\n",
	})
	a, _, stderr := newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("valid manifest check exit %d, want 0 (stderr: %s)", code, stderr)
	}

	// Unknown field in *.pipelines.yaml must fail `game check` with file and line.
	writeFiles(t, dir, map[string]string{
		"scenes/bad.pipelines.yaml": "version: 1\nvariants:\n  - kind: mesh\n    unknownKey: 123\n",
	})
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 1 {
		t.Fatalf("invalid manifest check exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "bad.pipelines.yaml:4:") {
		t.Fatalf("stderr = %q, want bad.pipelines.yaml:4: diagnostic", stderr)
	}
	if !strings.Contains(stderr.String(), "unknownKey") {
		t.Fatalf("stderr = %q, want unknownKey mention", stderr)
	}
}

func TestAssetsPipelinesDerivesAndChecksManifest(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml": assetsProjectHead,
		"scenes/main.scene.yaml": `version: 4
name: Main
layers:
  - name: world
    objects:
      - id: glass
        mesh: sphere
        material: materials/glass.material.yaml
      - id: title
        label3d: {text: "Hi", size: 16}
`,
		"materials/glass.material.yaml": "type: material\nversion: 1\nname: Glass\nbaseColor: '#d0f0ff'\ntransmission: 0.9\n",
		"materials/custom.material.yaml": "version: 1\nname: CustomFX\nshader: shaders/fx.wgsl\nblend: additive\ncull: none\ndepthCompare: lessEqual\n",
	})

	outPath := filepath.Join(dir, "scenes", "main.pipelines.yaml")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath}, a); code != 0 {
		t.Fatalf("assets pipelines exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "wrote ") {
		t.Fatalf("stdout = %q, want wrote summary", stdout)
	}

	m, err := render3d.LoadPipelineManifest(outPath)
	if err != nil {
		t.Fatalf("LoadPipelineManifest: %v", err)
	}
	if m.AppKey != "0.1.0" {
		t.Fatalf("AppKey = %q, want 0.1.0", m.AppKey)
	}
	var hasTrans, hasBillboard, hasAdditive bool
	for _, v := range m.Variants {
		if v.Kind == render3d.PipelineKindTransmission {
			hasTrans = true
		}
		if v.Kind == render3d.PipelineKindBillboard {
			hasBillboard = true
		}
		if v.Kind == render3d.PipelineKindMesh && v.Blend == "additive" {
			hasAdditive = true
		}
	}
	if !hasTrans || !hasBillboard || !hasAdditive {
		t.Fatalf("derived variants missing expected entries: trans=%v billboard=%v additive=%v (variants=%+v)",
			hasTrans, hasBillboard, hasAdditive, m.Variants)
	}

	// -check passes when manifest is up to date.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath, "-check"}, a); code != 0 {
		t.Fatalf("assets pipelines -check exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "up to date") {
		t.Fatalf("stdout = %q, want up to date", stdout)
	}

	// -check fails when manifest is stale.
	if err := os.WriteFile(outPath, []byte("version: 1\nvariants: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath, "-check"}, a); code != 1 {
		t.Fatalf("stale -check exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "out of date") {
		t.Fatalf("stderr = %q, want out of date", stderr)
	}
}
