package editor_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestMoveFileRewritesParticles3D(t *testing.T) {
	dir := writeEditorProject(t)
	doc := testSceneDoc()
	doc.Layers[1].Objects[0].Particles3D = &sceneformat.Particles3DRef{File: "fx/smoke.particles3d.yaml", Autostart: true}
	doc.Layers[1].Objects = append(doc.Layers[1].Objects, sceneformat.ObjectDoc{ID: "pen", Scene: "scenes/pen.scene.yaml", Overrides: map[string]sceneformat.ObjectOverride{"post": {Particles3D: &sceneformat.Particles3DRef{File: "fx/smoke.particles3d.yaml"}}}})
	scene, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"scenes/room.yaml":          string(scene),
		"scenes/pen.scene.yaml":     "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: post\n        particles3d:\n          file: fx/smoke.particles3d.yaml\n",
		"fx/smoke.particles3d.yaml": "version: 1\nrate: 5\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.ScenePath = "scenes/room.yaml"

	const moved = "vfx/smoke.particles3d.yaml"
	if err := ed.MoveFile("fx/smoke.particles3d.yaml", moved); err != nil {
		t.Fatal(err)
	}
	// The open scene's object and override name the emitter where it went, as the files on disk do, so the next save does not write the old path back.
	hero, _, _ := ed.FindObject("hero")
	pen, _, _ := ed.FindObject("pen")
	if hero == nil || hero.Particles3D == nil || hero.Particles3D.File != moved || !hero.Particles3D.Autostart {
		t.Fatalf("hero particles3d = %+v", hero)
	}
	if pen == nil || pen.Overrides["post"].Particles3D == nil || pen.Overrides["post"].Particles3D.File != moved {
		t.Fatalf("pen overrides = %+v", pen)
	}
	saved, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "file: fx/smoke.particles3d.yaml") || !strings.Contains(string(saved), "file: "+moved) {
		t.Fatalf("saved scene:\n%s", saved)
	}
	for _, name := range []string{"scenes/room.yaml", "scenes/pen.scene.yaml"} {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "file: fx/smoke.particles3d.yaml") || !strings.Contains(string(data), "file: "+moved) {
			t.Fatalf("%s:\n%s", name, data)
		}
	}
}
