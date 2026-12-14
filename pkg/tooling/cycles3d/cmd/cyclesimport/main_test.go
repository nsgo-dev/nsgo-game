package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/sceneformat"
)

func TestRunWritesProjectFiles(t *testing.T) {
	root := t.TempDir()
	var out, errOut bytes.Buffer
	args := []string{"-root", root, "-dir", "assets/room", "-bake", "-size", "8", "-samples", "1", "../../testdata/room.yaml"}
	if err := run(context.Background(), args, &out, &errOut); err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	for _, name := range []string{"room.glb", "room.scene.yaml", "room.lightmaps.yaml", "room.Floor.lightmap.png"} {
		if _, err := os.Stat(filepath.Join(root, "assets", "room", name)); err != nil {
			t.Error(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "assets", "room", "room.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Lightmaps != "assets/room/room.lightmaps.yaml" {
		t.Errorf("lightmaps %q", doc.Lightmaps)
	}
	if !strings.Contains(out.String(), "wrote assets/room/room.glb") || !strings.Contains(out.String(), "diffuse of Floor") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestRunNeedsOneScene(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(context.Background(), nil, &out, &errOut); err == nil {
		t.Error("no error")
	}
}
