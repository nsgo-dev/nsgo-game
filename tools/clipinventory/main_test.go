package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestInventoryMatchesCC0Adventurers(t *testing.T) {
	root := filepath.Join("..", "..", "library", "packs", "cc0-adventurers")
	models := make([]model, 0, 2)
	for _, name := range []string{"knight", "mage"} {
		m, err := readModel(filepath.Join(root, name+".gltf"))
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Clips) != 12 {
			t.Fatalf("%s has %d clips, want 12", name, len(m.Clips))
		}
		if m.Triangles == 0 {
			t.Fatalf("%s has 0 triangles", name)
		}
		if m.Bones != 12 {
			t.Fatalf("%s has %d bones, want 12", name, m.Bones)
		}
		models = append(models, m)
	}
	want := render(models)
	if !strings.Contains(want, "| Triangles |") {
		t.Fatalf("rendered README lacks Triangles row:\n%s", want)
	}
	if err := checkOutput(filepath.Join(root, "README.md"), []byte(want)); err != nil {
		t.Fatal(err)
	}
}

func TestCheckOutput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "README.md")
	want := []byte("# Test\n")
	if err := checkOutput(path, want); err == nil {
		t.Fatal("checkOutput succeeded on missing file")
	}
	if err := os.WriteFile(path, []byte("# Stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkOutput(path, want); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("checkOutput on stale file = %v, want stale error", err)
	}
	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkOutput(path, want); err != nil {
		t.Fatalf("checkOutput on fresh file = %v", err)
	}
}

func TestPrimitiveTriangles(t *testing.T) {
	pos := make([]math3d.Vec3, 6)
	cases := []struct {
		name string
		prim gltf.Primitive
		want int
	}{
		{"indexed triangles", gltf.Primitive{Mode: gltf.ModeTriangles, Positions: pos, Indices: make([]uint32, 12)}, 4},
		{"non-indexed triangles", gltf.Primitive{Mode: gltf.ModeTriangles, Positions: pos}, 2},
		{"triangle strip", gltf.Primitive{Mode: gltf.ModeTriangleStrip, Positions: pos}, 4},
		{"triangle fan", gltf.Primitive{Mode: gltf.ModeTriangleFan, Positions: pos[:4]}, 2},
		{"points", gltf.Primitive{Mode: gltf.ModePoints, Positions: pos}, 0},
	}
	for _, tc := range cases {
		if got := primitiveTriangles(tc.prim); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}
