package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckParsesSceneParticles3DFile(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/fx.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: smoke
        particles3d:
          file: fx/smoke.particles3d.yaml
`)},
		"fx/smoke.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nrate: 5\n")},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK() {
		t.Fatalf("valid particles3d reference reported problems: %s", problems(report))
	}
}

func TestCheckReportsInvalidSceneParticles3DAtReference(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: smoke
        particles3d:
          file: fx/smoke.particles3d.yaml
`
	report, err := assetcheck.Check(fstest.MapFS{
		"scenes/fx.scene.yaml":      &fstest.MapFile{Data: []byte(scene)},
		"fx/smoke.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nblend: invalid\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 {
		t.Fatalf("got %d problems, want one: %s", len(report.Problems), problems(report))
	}
	p := report.Problems[0]
	if p.File != "scenes/fx.scene.yaml" || p.Line != 7 || !strings.Contains(p.Message, "particles3d file") {
		t.Fatalf("problem = %+v, want scene particles3d field", p)
	}
}

func TestCheckReportsMissingNestedParticles3DAtReference(t *testing.T) {
	report, err := assetcheck.Check(fstest.MapFS{
		"scenes/fx.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: torch
        children:
          - id: smoke
            particles3d:
              file: fx/missing.particles3d.yaml
`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 {
		t.Fatalf("got %d problems, want one: %s", len(report.Problems), problems(report))
	}
	if p := report.Problems[0]; p.File != "scenes/fx.scene.yaml" || p.Line != 9 || !strings.Contains(p.Message, "fx/missing.particles3d.yaml") {
		t.Fatalf("problem = %+v, want the nested particles3d file line", p)
	}
}
