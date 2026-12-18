package assetbuild_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
)

func TestBuilderPresetIncludeExcludeFiltersManifestAndTargets(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{
		"assets/levels/act1/intro.tmj",
		"assets/levels/act2/boss/arena.tmj",
		"assets/ui/hud.png",
		"assets/debug/grid.png",
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	assetsCfg := &project.Assets{
		Manifest: &project.ManifestTarget{
			In:      "assets",
			Out:     "internal/genassets/manifest_gen.go",
			Package: "genassets",
			Embed:   true,
		},
	}

	b := &assetbuild.Builder{
		Root:    dir,
		Include: []string{"assets/levels/**", "assets/ui/*"},
		Exclude: []string{"assets/levels/act2/**"},
	}
	rep, err := b.Build(context.Background(), assetsCfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.Count(assetbuild.Built) != 1 {
		t.Fatalf("built = %d, want 1", rep.Count(assetbuild.Built))
	}

	gotBytes, err := os.ReadFile(filepath.Join(dir, "internal", "genassets", "manifest_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	if !strings.Contains(got, "levels/act1/intro.tmj") || !strings.Contains(got, "ui/hud.png") {
		t.Fatalf("manifest missing included assets:\n%s", got)
	}
	if strings.Contains(got, "act2") || strings.Contains(got, "debug/grid.png") {
		t.Fatalf("manifest kept excluded assets:\n%s", got)
	}
}
