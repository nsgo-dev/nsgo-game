package editor_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const furVersion1Scene = "version: 1\nname: Old\nlayers:\n  - name: level\n    objects:\n      - id: post\n"

// Placing a mesh object with fur in a version 1 scene raises the scene to the current version, so the scene still saves, and Undo puts the version 1 scene back byte for byte.
func TestPlaceFurObjectRaisesVersion1(t *testing.T) {
	ed := editor.OpenCourtyard(t)
	if err := ed.OpenYAML([]byte(furVersion1Scene)); err != nil {
		t.Fatal(err)
	}
	before := saveYAML(t, ed)
	obj := sceneformat.ObjectDoc{ID: "ball", Mesh: "sphere", Fur: &sceneformat.FurDoc{Count: 10, Length: 0.1}}
	if _, err := ed.PlaceObject("level", obj); err != nil {
		t.Fatal(err)
	}
	if ed.Doc.Version != sceneformat.CurrentVersion {
		t.Fatalf("placing a fur object left the scene at version %d, want %d", ed.Doc.Version, sceneformat.CurrentVersion)
	}
	if out := saveYAML(t, ed); !bytes.Contains(out, []byte("fur:")) {
		t.Fatalf("the saved scene lost the fur:\n%s", out)
	}
	if !ed.Undo() || !bytes.Equal(saveYAML(t, ed), before) {
		t.Fatal("Undo did not put the version 1 scene back")
	}
}

// Pasting a mesh object with fur into a version 1 scene raises the scene to the current version, so the scene still saves.
func TestPasteFurObjectRaisesVersion1(t *testing.T) {
	ed := editor.OpenCourtyard(t)
	if err := ed.OpenYAML([]byte(furVersion1Scene)); err != nil {
		t.Fatal(err)
	}
	clip := "version: 2\nname: Clip\nlayers:\n  - name: level\n    objects:\n      - id: ball\n        mesh: sphere\n        fur:\n          count: 10\n          length: 0.1\n"
	if _, err := ed.PasteYAML([]byte(clip)); err != nil {
		t.Fatal(err)
	}
	if ed.Doc.Version != sceneformat.CurrentVersion {
		t.Fatalf("pasting a fur object left the scene at version %d, want %d", ed.Doc.Version, sceneformat.CurrentVersion)
	}
	if out := saveYAML(t, ed); !bytes.Contains(out, []byte("fur:")) {
		t.Fatalf("the saved scene lost the fur:\n%s", out)
	}
}
