package releaseplan

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func writePlatformTestPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReleasePlanPlatformImageOverridesSplitAndPrepare(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte("name: TexApp\nid: dev.nsgo.texapp\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePlatformTestPNG(t, filepath.Join(dir, "art/albedo.png"), 32, 16, color.NRGBA{R: 200, G: 80, B: 40, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "art/albedo.png.import.yaml"), []byte(`version: 1
image:
  format: bc7
  maxSize: 16
  targets:
    ios:
      format: astc4x4
      maxSize: 8
    web:
      format: etc2
      maxSize: 8
credit:
  author: Test
  license: CC0-1.0
`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pre-populate a placeholder output to verify PreparePresetBuild restores it on cleanup.
	outRel := "resources/albedo.ktx2"
	outAbs := filepath.Join(dir, filepath.FromSlash(outRel))
	if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	origSentinel := []byte("original-ktx2-placeholder")
	if err := os.WriteFile(outAbs, origSentinel, 0o644); err != nil {
		t.Fatal(err)
	}

	f := project.MustParse([]byte(`version: 2
name: TexApp
id: dev.nsgo.texapp
appVersion: 1.0.0
window: {width: 640, height: 360}
export:
  presets:
    - platform: ios
    - platform: web
    - platform: windows
assets:
  textures:
    - in: art/albedo.png
      out: resources/albedo.ktx2
`))
	settings := SettingsFromProject(f)
	plan, err := Build(dir, Options{Host: AllTargetsHost()}, settings)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(plan.Builds) != 3 {
		t.Fatalf("len(plan.Builds) = %d, want 3 split per-platform builds", len(plan.Builds))
	}

	want := map[string]struct {
		fmt  ktx2.Format
		w, h uint32
	}{
		"ios":     {ktx2.FormatASTC4x4, 8, 4},
		"web":     {ktx2.FormatETC2, 8, 4},
		"windows": {ktx2.FormatBC7, 16, 8},
	}
	for _, pb := range plan.Builds {
		cleanup, err := PreparePresetBuild(dir, settings.Assets, pb)
		if err != nil {
			t.Fatalf("PreparePresetBuild(%s): %v", pb.Platform, err)
		}
		raw, err := os.ReadFile(outAbs)
		if err != nil {
			t.Fatalf("read %s during %s build: %v", outRel, pb.Platform, err)
		}
		hdr, _, err := ktx2.DecodeHeader(raw)
		if err != nil {
			t.Fatalf("DecodeHeader(%s): %v", pb.Platform, err)
		}
		gotFmt, _, ok := ktx2.FormatFromVk(hdr.VkFormat)
		if !ok {
			t.Fatalf("unknown vkFormat %d", hdr.VkFormat)
		}
		exp := want[pb.Platform]
		if gotFmt != exp.fmt || hdr.PixelWidth != exp.w || hdr.PixelHeight != exp.h {
			t.Fatalf("%s prepared texture = (%s, %dx%d), want (%s, %dx%d)", pb.Platform, gotFmt, hdr.PixelWidth, hdr.PixelHeight, exp.fmt, exp.w, exp.h)
		}
		if err := cleanup(); err != nil {
			t.Fatalf("cleanup(%s): %v", pb.Platform, err)
		}
		restored, err := os.ReadFile(outAbs)
		if err != nil || !bytes.Equal(restored, origSentinel) {
			t.Fatalf("%s cleanup did not restore original file: got %q (%v)", pb.Platform, restored, err)
		}
	}
}

func TestReleasePlanPruneUnusedHonorsKeepAndStagesResources(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(project.NSGoFileName, "name: PruneApp\nid: dev.nsgo.pruneapp\nversion: 1.0.0\n")
	write("scenes/main.scene.yaml", "version: 2\nlayers:\n  - name: world\n    objects:\n      - id: hero\n        material: materials/hero.material.yaml\n")
	write("materials/hero.material.yaml", "type: material\nversion: 1\nname: Hero\ntexture: resources/used.png\n")
	write("resources/used.png", "png-used")
	write("resources/dead.png", "png-dead")
	write("resources/dynamic/card.png", "png-card")
	write("assets/dead_embed.png", "png-embed-dead")
	write("assets/dead_embed.png.import.yaml", "version: 1\ncredit: {author: Test, license: CC0-1.0}\n")
	write("assets/used_embed.png", "png-embed-used")
	write("assets/used_embed.png.import.yaml", "version: 1\ncredit: {author: Test, license: CC0-1.0}\n")
	write("embed.go", "package main\nimport _ \"embed\"\n//go:embed assets/used_embed.png\nvar usedEmbed []byte\n")

	f := project.MustParse([]byte(`version: 2
name: PruneApp
id: dev.nsgo.pruneapp
appVersion: 1.0.0
window: {width: 640, height: 360}
export:
  presets:
    - platform: web
`))
	settings := SettingsFromProject(f)
	// Also attach a manifest target scanning assets/ to test manifest pruning.
	settings.Assets = &project.Assets{
		Manifest: &project.ManifestTarget{
			In:      "assets",
			Out:     "gen/assets_gen.go",
			Package: "gen",
			Embed:   true,
		},
	}

	// Invalid keep pattern fails with ErrInvalidKeepPattern.
	if _, err := Build(dir, Options{PruneUnused: true, Keep: []string{"../escape.png"}, Host: AllTargetsHost()}, settings); !errors.Is(err, ErrInvalidKeepPattern) {
		t.Fatalf("invalid keep err = %v, want ErrInvalidKeepPattern", err)
	}

	plan, err := Build(dir, Options{
		PruneUnused: true,
		Keep:        []string{"resources/dynamic/**"},
		Host:        AllTargetsHost(),
	}, settings)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	wantPruned := []string{"assets/dead_embed.png", "resources/dead.png"}
	if !slices.Equal(plan.PrunedAssets, wantPruned) {
		t.Fatalf("PrunedAssets = %v, want %v", plan.PrunedAssets, wantPruned)
	}
	if !slices.Equal(plan.ExcludedAssets, wantPruned) {
		t.Fatalf("ExcludedAssets = %v, want %v", plan.ExcludedAssets, wantPruned)
	}

	var dry bytes.Buffer
	WriteDryRun(&dry, plan)
	if !strings.Contains(dry.String(), "# prunes 2 unreferenced assets") {
		t.Fatalf("WriteDryRun missing prune line:\n%s", dry.String())
	}

	cleanup, err := PreparePresetBuild(dir, settings.Assets, plan.Builds[0])
	if err != nil {
		t.Fatalf("PreparePresetBuild: %v", err)
	}
	// Dead resource is staged out; used and kept resources remain present.
	if _, err := os.Stat(filepath.Join(dir, "resources/dead.png")); !os.IsNotExist(err) {
		t.Fatalf("resources/dead.png should be absent during build, stat err = %v", err)
	}
	for _, keepRel := range []string{"resources/used.png", "resources/dynamic/card.png"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(keepRel))); err != nil {
			t.Fatalf("%s should stay present during build: %v", keepRel, err)
		}
	}
	manifestSrc, err := os.ReadFile(filepath.Join(dir, "gen/assets_gen.go"))
	if err != nil {
		t.Fatalf("read generated manifest: %v", err)
	}
	if strings.Contains(string(manifestSrc), "dead_embed.png") || !strings.Contains(string(manifestSrc), "used_embed.png") {
		t.Fatalf("manifest did not prune dead_embed.png properly:\n%s", manifestSrc)
	}

	if err := cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "resources/dead.png")); err != nil || string(data) != "png-dead" {
		t.Fatalf("resources/dead.png after cleanup = (%q, %v), want (png-dead, nil)", data, err)
	}
}
