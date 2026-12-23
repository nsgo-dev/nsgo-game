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

func TestCheckReportsMissingParticles3DPointCache(t *testing.T) {
	const def = "version: 1\nshape:\n  kind: points\n  pointCache: fx/embers.pcache\n"
	const pcache = "pcache\nformat ascii 1.0\nelements 1\nproperty float position.x\nproperty float position.y\nproperty float position.z\nend_header\n0 1 0\n"

	report, err := assetcheck.Check(fstest.MapFS{
		"fx/embers.particles3d.yaml": &fstest.MapFile{Data: []byte(def)},
		"fx/embers.pcache":           &fstest.MapFile{Data: []byte(pcache)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK() {
		t.Fatalf("present point cache reported problems: %s", problems(report))
	}

	report, err = assetcheck.Check(fstest.MapFS{
		"fx/embers.particles3d.yaml": &fstest.MapFile{Data: []byte(def)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 {
		t.Fatalf("got %d problems, want one: %s", len(report.Problems), problems(report))
	}
	if p := report.Problems[0]; p.File != "fx/embers.particles3d.yaml" || p.Line != 4 || !strings.Contains(p.Message, "fx/embers.pcache") {
		t.Fatalf("problem = %+v, want the pointCache line naming the missing cache", p)
	}
}

func TestCheckReportsMissingParticles3DFieldFile(t *testing.T) {
	const def = "version: 1\nattractors:\n  - kind: vectorField\n    strength: 1\n    vectorField:\n      min: {x: -1, y: -1, z: -1}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      file: fx/wind.vf.bin\n"

	report, err := assetcheck.Check(fstest.MapFS{
		"fx/wind.particles3d.yaml": &fstest.MapFile{Data: []byte(def)},
		"fx/wind.vf.bin":           &fstest.MapFile{Data: make([]byte, 2*2*2*3*4)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK() {
		t.Fatalf("present field file reported problems: %s", problems(report))
	}

	report, err = assetcheck.Check(fstest.MapFS{
		"fx/wind.particles3d.yaml": &fstest.MapFile{Data: []byte(def)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 {
		t.Fatalf("got %d problems, want one: %s", len(report.Problems), problems(report))
	}
	if p := report.Problems[0]; p.File != "fx/wind.particles3d.yaml" || p.Line != 11 || !strings.Contains(p.Message, "fx/wind.vf.bin") {
		t.Fatalf("problem = %+v, want the file line naming the missing field file", p)
	}
}

// TestCheckParticles3DMeshShapeModel checks that a mesh emission shape's meshPath must name a model in the project that loads (#4135).
func TestCheckParticles3DMeshShapeModel(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: smoke
        particles3d:
          file: fx/smoke.particles3d.yaml
`
	fsys := fstest.MapFS{
		"scenes/fx.scene.yaml":      &fstest.MapFile{Data: []byte(scene)},
		"fx/smoke.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nshape:\n  kind: mesh\n  meshPath: models/robot.gltf\nrate: 5\n")},
		"models/robot.gltf":         &fstest.MapFile{Data: []byte(triangleGLTF())},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK() {
		t.Fatalf("mesh shape naming a model reported problems: %s", problems(report))
	}

	delete(fsys, "models/robot.gltf")
	report, err = assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 {
		t.Fatalf("got %d problems, want one: %s", len(report.Problems), problems(report))
	}
	p := report.Problems[0]
	if p.File != "scenes/fx.scene.yaml" || p.Line != 7 || !strings.Contains(p.Message, `"models/robot.gltf"`) || !strings.Contains(p.Message, "not found") {
		t.Fatalf("problem = %+v, want the missing model named at the scene's particles3d field", p)
	}
}
