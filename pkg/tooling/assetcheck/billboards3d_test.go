package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/image/font/gofont/goregular"
)

// TestBillboard3DRefs pins that game check reports a label3d font and a sprite3d texture that are missing at the scene line that names them, as scenemodel.Build would refuse them, and accepts them when they are there.
func TestBillboard3DRefs(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: sign
        label3d: {text: OPEN, font: fonts/Sign.ttf}
      - id: puff
        sprite3d: {texture: art/smoke.png}
`
	fsys := project(t)
	fsys["scenes/street.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
	fsys["fonts/Sign.ttf"] = &fstest.MapFile{Data: goregular.TTF}
	fsys["art/smoke.png"] = &fstest.MapFile{Data: pngBytes(t, 8, 8)}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("label3d and sprite3d with their files reported problems:\n%s", problems(r))
	}

	delete(fsys, "fonts/Sign.ttf")
	delete(fsys, "art/smoke.png")
	r := mustCheck(t, fsys)
	for _, want := range []struct {
		line int
		msg  string
	}{
		{6, `label3d font "fonts/Sign.ttf"`},
		{8, `sprite3d texture "art/smoke.png"`},
	} {
		found := false
		for _, p := range r.Problems {
			if p.File == "scenes/street.scene.yaml" && p.Line == want.line && strings.Contains(p.Message, want.msg) {
				found = true
			}
		}
		if !found {
			t.Errorf("want a problem at scenes/street.scene.yaml:%d mentioning %q, got:\n%s", want.line, want.msg, problems(r))
		}
	}
}
