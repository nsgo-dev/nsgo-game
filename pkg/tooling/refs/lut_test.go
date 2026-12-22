package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestSceneColorLUTRefScanAndMove(t *testing.T) {
	if !refs.IsAssetPath("luts/film.cube") {
		t.Fatal("IsAssetPath(\"luts/film.cube\") = false, want true")
	}
	scene := `version: 4
name: Graded
environment:
  adjustments:
    brightness: 1.05
    lut: luts/film.cube
    lutStrength: 0.8
layers:
  - name: world
`
	cube := "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"
	fsys := fstest.MapFS{
		"scenes/graded.scene.yaml": {Data: []byte(scene)},
		"luts/film.cube":           {Data: []byte(cube)},
	}
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	found := false
	for _, r := range p.Refs {
		if r.File == "scenes/graded.scene.yaml" && r.Field == refs.FieldColorLUT && r.Target == "luts/film.cube" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Scan did not record FieldColorLUT ref: %+v", p.Refs)
	}

	dir := dirFS(t, fsys)
	pl := move(t, dir, "luts/film.cube", "luts/looks/warm.cube")
	if len(pl.Updated) != 1 || pl.Updated[0].File != "scenes/graded.scene.yaml" {
		t.Fatalf("PlanMove updated = %+v, want 1 update on scenes/graded.scene.yaml", pl.Updated)
	}
	rewritten := read(t, dir, "scenes/graded.scene.yaml")
	if !strings.Contains(rewritten, "lut: luts/looks/warm.cube") {
		t.Fatalf("rewritten scene did not update lut path:\n%s", rewritten)
	}
	clean(t, dir)

	delete(fsys, "luts/film.cube")
	p2, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan missing: %v", err)
	}
	if missing := p2.MissingAssets(); len(missing) != 1 || missing[0] != "luts/film.cube" {
		t.Fatalf("MissingAssets = %v, want [luts/film.cube]", missing)
	}
}

func TestSceneColor3DLLUTRefScanAndMove(t *testing.T) {
	if !refs.IsAssetPath("luts/film.3dl") {
		t.Fatal("IsAssetPath(\"luts/film.3dl\") = false, want true")
	}
	scene := "version: 4\nname: Graded3DL\nenvironment:\n  adjustments:\n    lut: luts/film.3dl\nlayers:\n  - name: world\n"
	dl := "0 1023\n0 0 0\n0 0 1023\n0 1023 0\n0 1023 1023\n1023 0 0\n1023 0 1023\n1023 1023 0\n1023 1023 1023\n"
	fsys := fstest.MapFS{
		"scenes/graded.scene.yaml": {Data: []byte(scene)},
		"luts/film.3dl":            {Data: []byte(dl)},
	}
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	dir := dirFS(t, fsys)
	pl := move(t, dir, "luts/film.3dl", "luts/looks/warm.3dl")
	if len(pl.Updated) != 1 || pl.Updated[0].File != "scenes/graded.scene.yaml" {
		t.Fatalf("PlanMove updated = %+v, want 1 update on scenes/graded.scene.yaml", pl.Updated)
	}
	rewritten := read(t, dir, "scenes/graded.scene.yaml")
	if !strings.Contains(rewritten, "lut: luts/looks/warm.3dl") {
		t.Fatalf("rewritten scene did not update .3dl lut path:\n%s", rewritten)
	}
	clean(t, dir)
}
