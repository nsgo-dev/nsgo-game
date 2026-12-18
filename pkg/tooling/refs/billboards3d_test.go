package refs_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// billboardProject names fonts/Sign.ttf in label3d.font and art/smoke.png in sprite3d.texture in an object, a child, an object's override, a scene's override and a prefab document.
func billboardProject() fstest.MapFS {
	return fstest.MapFS{
		"scenes/street.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sign
        label3d: {text: OPEN, font: fonts/Sign.ttf}
        children:
          - id: puff
            sprite3d: {texture: art/smoke.png, frames: [4, 1], fps: 8}
      - id: shop
        scene: scenes/shop.scene.yaml
        overrides:
          board:
            label3d: {text: SALE, font: fonts/Sign.ttf}
            sprite3d: {texture: art/smoke.png}
`)},
		"scenes/shop.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: board
        label3d: {text: SHOP}
`)},
		"scenes/night.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/street.scene.yaml
overrides:
  sign:
    label3d: {text: CLOSED, font: fonts/Sign.ttf}
    sprite3d: {texture: art/smoke.png}
layers: []
`)},
		"prefabs/lamp.prefab.yaml": {Data: []byte(`version: 1
label3d:
  text: LAMP
  font: fonts/Sign.ttf
sprite3d:
  texture: art/smoke.png
`)},
		"fonts/Sign.ttf": {Data: []byte("stub")},
		"art/smoke.png":  {Data: []byte("stub")},
	}
}

// TestSceneBillboardRefsScanAndMove pins that game mv follows the font a label3d names and the texture a sprite3d names, in objects, children, overrides and prefabs.
func TestSceneBillboardRefsScanAndMove(t *testing.T) {
	fsys := billboardProject()
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	type at struct {
		file  string
		line  int
		field string
	}
	want := map[at]bool{
		{"scenes/street.scene.yaml", 6, refs.FieldLabel3DFont}:      true,
		{"scenes/street.scene.yaml", 9, refs.FieldSprite3DTexture}:  true,
		{"scenes/street.scene.yaml", 14, refs.FieldLabel3DFont}:     true,
		{"scenes/street.scene.yaml", 15, refs.FieldSprite3DTexture}: true,
		{"scenes/night.scene.yaml", 5, refs.FieldLabel3DFont}:       true,
		{"scenes/night.scene.yaml", 6, refs.FieldSprite3DTexture}:   true,
		{"prefabs/lamp.prefab.yaml", 4, refs.FieldLabel3DFont}:      true,
		{"prefabs/lamp.prefab.yaml", 6, refs.FieldSprite3DTexture}:  true,
	}
	for _, r := range p.Refs {
		if r.Field == refs.FieldLabel3DFont || r.Field == refs.FieldSprite3DTexture {
			delete(want, at{r.File, r.Line, r.Field})
		}
	}
	if len(want) != 0 {
		t.Fatalf("Scan missed %v; refs: %+v", want, p.Refs)
	}

	dir := dirFS(t, fsys)
	move(t, dir, "fonts/Sign.ttf", "fonts/display/Sign.ttf")
	move(t, dir, "art/smoke.png", "fx/smoke.png")
	for f, n := range map[string]int{"scenes/street.scene.yaml": 2, "scenes/night.scene.yaml": 1, "prefabs/lamp.prefab.yaml": 1} {
		got := read(t, dir, f)
		if c := strings.Count(got, "fonts/display/Sign.ttf"); c != n {
			t.Errorf("%s names the moved font %d times, want %d:\n%s", f, c, n, got)
		}
		if c := strings.Count(got, "fx/smoke.png"); c != n {
			t.Errorf("%s names the moved texture %d times, want %d:\n%s", f, c, n, got)
		}
	}
	clean(t, dir)
}

// TestSceneBillboardRefsMissing pins that game check reports a missing label3d font and sprite3d texture at the line that names it.
func TestSceneBillboardRefsMissing(t *testing.T) {
	fsys := billboardProject()
	delete(fsys, "fonts/Sign.ttf")
	delete(fsys, "art/smoke.png")
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := map[string]bool{}
	for _, pr := range p.Check() {
		got[pr.File+":"+strconv.Itoa(pr.Line)+": "+pr.Message] = true
	}
	for _, w := range []string{
		`scenes/street.scene.yaml:6: label3d font "fonts/Sign.ttf": not found`,
		`scenes/street.scene.yaml:9: sprite3d texture "art/smoke.png": not found`,
		`scenes/street.scene.yaml:14: label3d font "fonts/Sign.ttf": not found`,
		`scenes/night.scene.yaml:6: sprite3d texture "art/smoke.png": not found`,
		`prefabs/lamp.prefab.yaml:4: label3d font "fonts/Sign.ttf": not found`,
	} {
		if !got[w] {
			t.Errorf("Check misses %q; got %v", w, got)
		}
	}
}
