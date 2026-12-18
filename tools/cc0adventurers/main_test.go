package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func TestGeneratedModelsMatchDiskAndLoad(t *testing.T) {
	files, err := generateAll()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..", "library", "packs", "cc0-adventurers")
	fsys := os.DirFS(root)
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s is out of date; run `go run ./tools/cc0adventurers` from the repository root", name)
		}
		doc, err := gltf.LoadFS(fsys, name)
		if err != nil {
			t.Fatalf("gltf.LoadFS(%s): %v", name, err)
		}
		if len(doc.Skins) != 1 || len(doc.Skins[0].Joints) != len(humanoidJoints) {
			t.Fatalf("%s skins = %+v, want 1 skin with %d joints", name, doc.Skins, len(humanoidJoints))
		}
		if len(doc.Animations) != 12 {
			t.Fatalf("%s has %d animations, want 12", name, len(doc.Animations))
		}
		rig, err := anim3d.NewRig(doc, 0)
		if err != nil {
			t.Fatalf("%s NewRig: %v", name, err)
		}
		if rig.JointCount() != len(doc.Nodes) {
			t.Fatalf("%s rig joints = %d, want %d", name, rig.JointCount(), len(doc.Nodes))
		}
		for _, j := range humanoidJoints {
			if _, ok := rig.BoneIndex(j.name); !ok {
				t.Fatalf("%s rig missing bone %q", name, j.name)
			}
		}
		for i := range doc.Animations {
			if _, err := anim3d.ClipFromGLTF(doc, i); err != nil {
				t.Fatalf("%s ClipFromGLTF(%d %q): %v", name, i, doc.Animations[i].Name, err)
			}
		}
	}
}
