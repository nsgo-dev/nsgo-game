package refs_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/tooling/refs"
)

func TestGoEmbedDirectivesMarkAssetsUsedAndPreservePlanMove(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte(`version: 2
name: EmbedGame
id: dev.nsgo.embed
appVersion: 0.1.0
window:
  width: 640
  height: 360
`)},
		"art.go": {Data: []byte(`package main

import "embed"

//go:embed assets/art/*.jpg
var artFS embed.FS

var (
	//go:embed assets/models/*.glb "assets/models/my props/chair.glb"
	modelsFS embed.FS

	//go:embed assets/audio
	audioFS embed.FS

	//go:embed all:assets/hidden/*.png
	hiddenFS embed.FS
)

// Not attached to a var declaration: must be ignored.
//go:embed assets/orphan.png
func helper() string {
	return "//go:embed assets/orphan.png"
}
`)},
		"sub/ui.go": {Data: []byte(`package sub

import "embed"

//go:embed ` + "`icons/*.png`" + `
var iconsFS embed.FS
`)},
		"art_test.go": {Data: []byte(`package main

import "embed"

//go:embed assets/test_only.png
var testFS embed.FS
`)},
		"assets/art/hero.jpg":               {Data: []byte("jpg")},
		"assets/art/sword.jpg":              {Data: []byte("jpg")},
		"assets/art/_draft.jpg":             {Data: []byte("jpg")},
		"assets/models/hero.glb":            {Data: []byte("glb")},
		"assets/models/my props/chair.glb":  {Data: []byte("glb")},
		"assets/audio/sfx/hit.wav":          {Data: []byte("wav")},
		"assets/hidden/_secret.png":         {Data: []byte("png")},
		"sub/icons/bag.png":                 {Data: []byte("png")},
		"assets/orphan.png":                 {Data: []byte("png")},
		"assets/test_only.png":              {Data: []byte("png")},
		"renders/hub-raster.png":            {Data: []byte("png")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	// Only unreferenced assets: _draft.jpg (skipped by non-all glob), orphan.png (non-var), test_only.png (*_test.go), renders/hub-raster.png.
	gotUnused := proj.UnreferencedAssets()
	wantUnused := []string{
		"assets/art/_draft.jpg",
		"assets/orphan.png",
		"assets/test_only.png",
		"renders/hub-raster.png",
	}
	if !slices.Equal(gotUnused, wantUnused) {
		t.Fatalf("UnreferencedAssets() = %v, want %v", gotUnused, wantUnused)
	}

	// UsedBy reports the Go source file and FieldGoEmbed for file, glob, quoted, subdir, all:, and directory embeds.
	for _, tc := range []struct {
		target   string
		wantFile string
	}{
		{"assets/art/hero.jpg", "art.go"},
		{"assets/art/sword.jpg", "art.go"},
		{"assets/models/hero.glb", "art.go"},
		{"assets/models/my props/chair.glb", "art.go"},
		{"assets/audio/sfx/hit.wav", "art.go"},
		{"assets/hidden/_secret.png", "art.go"},
		{"sub/icons/bag.png", "sub/ui.go"},
	} {
		used := proj.UsedBy(tc.target)
		if len(used) != 1 || used[0].File != tc.wantFile || used[0].Field != refs.FieldGoEmbed {
			t.Errorf("UsedBy(%q) = %+v, want 1 FieldGoEmbed ref from %q", tc.target, used, tc.wantFile)
		}
	}

	// Check reports zero problems.
	if probs := proj.Check(); len(probs) != 0 {
		t.Fatalf("Check() = %v, want empty", probs)
	}

	// PlanMove on an embedded asset succeeds without failing to rewrite Go source files.
	plan, err := refs.PlanMove(fsys, "assets/art/hero.jpg", "assets/art/hero_v2.jpg")
	if err != nil {
		t.Fatalf("PlanMove on embedded asset failed: %v", err)
	}
	if len(plan.Moves) != 1 || plan.Moves[0].To != "assets/art/hero_v2.jpg" {
		t.Fatalf("PlanMove moves = %+v", plan.Moves)
	}
}
