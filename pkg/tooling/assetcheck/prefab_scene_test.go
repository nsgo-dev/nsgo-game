package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

// TestScenePrefabChecked pins that game check checks a prefab file shaped like a scene as a scene: a missing file its overrides or environment name and a field sceneformat refuses are reported at their lines, while an object-shaped prefab is not parsed as a scene.
func TestScenePrefabChecked(t *testing.T) {
	const room = `version: 4
inherits: scenes/base.scene.yaml
environment:
  sky: {kind: hdr, hdr: sky/missing.hdr}
overrides:
  box:
    reflectionProbe: {cubemap: probes/missing.hdr}
    material: materials/missing.material.yaml
layers: []
`
	fsys := project(t)
	fsys["scenes/base.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: box\n")}
	fsys["prefabs/room.prefab.yaml"] = &fstest.MapFile{Data: []byte(room)}
	fsys["prefabs/lamp.prefab.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nname: lamp\ncomponents: {}\n")}
	fsys["scenes/level.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: r\n        scene: prefabs/room.prefab.yaml\n")}
	r := mustCheck(t, fsys)
	for _, want := range []struct {
		line int
		msg  string
	}{
		{4, "sky/missing.hdr"},
		{7, "probes/missing.hdr"},
		{8, "materials/missing.material.yaml"},
	} {
		found := false
		for _, p := range r.Problems {
			if p.File == "prefabs/room.prefab.yaml" && p.Line == want.line && strings.Contains(p.Message, want.msg) {
				found = true
			}
		}
		if !found {
			t.Errorf("want a problem at prefabs/room.prefab.yaml:%d mentioning %q, got:\n%s", want.line, want.msg, problems(r))
		}
	}
	for _, p := range r.Problems {
		if p.File == "prefabs/lamp.prefab.yaml" {
			t.Errorf("object-shaped prefab reported: %s", p.String())
		}
	}

	fsys["prefabs/room.prefab.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(room, "kind: hdr", "kind: sunset", 1))}
	r = mustCheck(t, fsys)
	found := false
	for _, p := range r.Problems {
		if p.File == "prefabs/room.prefab.yaml" && strings.Contains(p.Message, "sky kind") {
			found = true
		}
	}
	if !found {
		t.Errorf("want the invalid sky kind reported in the prefab, got:\n%s", problems(r))
	}
}
