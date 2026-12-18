package refs_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// scenePrefabProject has a prefab file shaped like a scene, instanced by a level with scene:, whose environment and overrides name files.
func scenePrefabProject() fstest.MapFS {
	return fstest.MapFS{
		"scenes/base.scene.yaml": {Data: []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: box\n")},
		"prefabs/room.prefab.yaml": {Data: []byte(`version: 4
inherits: scenes/base.scene.yaml
environment:
  sky: {kind: hdr, hdr: sky/room.hdr}
overrides:
  box:
    reflectionProbe: {cubemap: probes/room.hdr}
    lightProbeGrid: {data: probes/room.probes.yaml}
    material: materials/box.material.yaml
layers: []
`)},
		"prefabs/lamp.prefab.yaml":    {Data: []byte("version: 1\nmaterial: materials/box.material.yaml\nlayers: 3\n")},
		"scenes/level.scene.yaml":     {Data: []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: r\n        scene: prefabs/room.prefab.yaml\n")},
		"sky/room.hdr":                {Data: []byte("stub")},
		"probes/room.hdr":             {Data: []byte("stub")},
		"probes/room.probes.yaml":     {Data: []byte("stub: true\n")},
		"materials/box.material.yaml": {Data: []byte("version: 1\ntype: material\n")},
	}
}

// TestScenePrefabRefs pins that a prefab file shaped like a scene has its scene-level references scanned, reported when missing and rewritten by a move, while an object-shaped prefab is scanned as before.
func TestScenePrefabRefs(t *testing.T) {
	fsys := scenePrefabProject()
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	for _, f := range p.Files {
		switch f.Path {
		case "prefabs/room.prefab.yaml":
			if f.Kind != refs.KindPrefab || !f.SceneShaped {
				t.Errorf("room prefab Kind %q SceneShaped %v, want prefab and true", f.Kind, f.SceneShaped)
			}
		case "prefabs/lamp.prefab.yaml":
			if f.Kind != refs.KindPrefab || f.SceneShaped {
				t.Errorf("lamp prefab Kind %q SceneShaped %v, want prefab and false", f.Kind, f.SceneShaped)
			}
		}
	}
	want := map[string]string{
		"prefabs/room.prefab.yaml:2": refs.FieldInherits,
		"prefabs/room.prefab.yaml:4": refs.FieldSkyHDR,
		"prefabs/room.prefab.yaml:7": refs.FieldReflectionProbe,
		"prefabs/room.prefab.yaml:8": refs.FieldLightProbeGrid,
		"prefabs/room.prefab.yaml:9": refs.FieldMaterial,
		"prefabs/lamp.prefab.yaml:2": refs.FieldMaterial,
	}
	for _, r := range p.Refs {
		k := r.File + ":" + strconv.Itoa(r.Line)
		if want[k] == r.Field {
			delete(want, k)
		}
	}
	if len(want) != 0 {
		t.Fatalf("Scan missed %v; refs: %+v", want, p.Refs)
	}

	missing := scenePrefabProject()
	for _, f := range []string{"sky/room.hdr", "probes/room.hdr", "probes/room.probes.yaml", "materials/box.material.yaml"} {
		delete(missing, f)
	}
	mp, err := refs.Scan(missing)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := map[string]bool{}
	for _, pr := range mp.Check() {
		got[pr.File+":"+strconv.Itoa(pr.Line)] = true
	}
	for _, w := range []string{"prefabs/room.prefab.yaml:4", "prefabs/room.prefab.yaml:7", "prefabs/room.prefab.yaml:8", "prefabs/room.prefab.yaml:9", "prefabs/lamp.prefab.yaml:2"} {
		if !got[w] {
			t.Errorf("Check misses a problem at %s; got %v", w, got)
		}
	}

	dir := dirFS(t, fsys)
	move(t, dir, "probes/room.hdr", "probes/cubemaps/room.hdr")
	move(t, dir, "sky/room.hdr", "sky/hdr/room.hdr")
	got2 := read(t, dir, "prefabs/room.prefab.yaml")
	for _, w := range []string{"cubemap: probes/cubemaps/room.hdr", "hdr: sky/hdr/room.hdr"} {
		if !strings.Contains(got2, w) {
			t.Errorf("room prefab lacks %q after the moves:\n%s", w, got2)
		}
	}
	clean(t, dir)
}
