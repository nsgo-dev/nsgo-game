package releaseplan

import (
	"bytes"
	"context"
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
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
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

func TestPreparePresetBuildPlatformOverridesPreservesOtherTargetsAndSiblingSidecars(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte("name: MultiApp\nid: dev.nsgo.multiapp\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Atlas image + dual atlas/texture image (holding both slice and targets.ios)
	writePlatformTestPNG(t, filepath.Join(dir, "art/ui/btn.png"), 16, 16, color.NRGBA{R: 100, G: 100, B: 200, A: 255})
	writePlatformTestPNG(t, filepath.Join(dir, "art/ui/shared.png"), 32, 16, color.NRGBA{R: 200, G: 50, B: 50, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "art/ui/shared.png.import.yaml"), []byte(`version: 1
image:
  slice: {width: 16, height: 16}
  format: bc7
  maxSize: 16
  targets:
    ios:
      format: astc4x4
      maxSize: 8
credit: {author: Test, license: CC0-1.0}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Two textures in the same folder: plain.png (non-overridden with its own sidecar) and albedo.png (overridden).
	writePlatformTestPNG(t, filepath.Join(dir, "art/tex/plain.png"), 16, 16, color.NRGBA{R: 10, G: 200, B: 10, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "art/tex/plain.png.import.yaml"), []byte("version: 1\nimage:\n  format: rgba8\n  mipmaps: false\ncredit: {author: Test, license: CC0-1.0}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePlatformTestPNG(t, filepath.Join(dir, "art/tex/albedo.png"), 32, 16, color.NRGBA{R: 220, G: 120, B: 40, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "art/tex/albedo.png.import.yaml"), []byte(`version: 1
image:
  format: bc7
  maxSize: 16
  targets:
    ios:
      format: astc4x4
      maxSize: 8
credit: {author: Test, license: CC0-1.0}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	f := project.MustParse([]byte(`version: 2
name: MultiApp
id: dev.nsgo.multiapp
appVersion: 1.0.0
window: {width: 640, height: 360}
export:
  presets:
    - platform: ios
    - platform: windows
assets:
  atlases:
    - name: ui
      in: art/ui
      out: resources/atlases
  textures:
    - in: art/tex/plain.png
      out: resources/plain.ktx2
    - in: art/tex/albedo.png
      out: resources/albedo.ktx2
    - in: art/ui/shared.png
      out: resources/shared.ktx2
`))

	// Pre-build the full project to populate .game/assets-cache.yaml and every output.
	b := &assetbuild.Builder{Root: dir}
	if _, err := b.Build(context.Background(), f.Assets); err != nil {
		t.Fatalf("initial full Build: %v", err)
	}
	origCache, err := os.ReadFile(filepath.Join(dir, project.DefaultAssetsCache))
	if err != nil {
		t.Fatal(err)
	}
	origAlbedo, err := os.ReadFile(filepath.Join(dir, "resources/albedo.ktx2"))
	if err != nil {
		t.Fatal(err)
	}
	origPlain, err := os.ReadFile(filepath.Join(dir, "resources/plain.ktx2"))
	if err != nil {
		t.Fatal(err)
	}
	origAtlasPNG, err := os.ReadFile(filepath.Join(dir, "resources/atlases/ui.png"))
	if err != nil {
		t.Fatal(err)
	}

	pb := PresetBuild{Platform: "ios", Targets: []string{"ios"}}
	cleanup, err := PreparePresetBuild(dir, f.Assets, pb)
	if err != nil {
		t.Fatalf("PreparePresetBuild(ios): %v", err)
	}

	// Overridden textures (albedo and dual atlas+texture shared) were rebuilt for iOS (astc4x4, 8x4).
	for _, rel := range []string{"resources/albedo.ktx2", "resources/shared.ktx2"} {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s during ios prepare: %v", rel, err)
		}
		hdr, _, err := ktx2.DecodeHeader(raw)
		if err != nil {
			t.Fatal(err)
		}
		gotFmt, _, _ := ktx2.FormatFromVk(hdr.VkFormat)
		if gotFmt != ktx2.FormatASTC4x4 || hdr.PixelWidth != 8 || hdr.PixelHeight != 4 {
			t.Fatalf("%s during ios = (%s, %dx%d), want (astc4x4, 8x4)", rel, gotFmt, hdr.PixelWidth, hdr.PixelHeight)
		}
	}
	// Non-overridden atlas, sibling texture, and shared build cache must remain completely intact!
	if got, err := os.ReadFile(filepath.Join(dir, "resources/atlases/ui.png")); err != nil || !bytes.Equal(got, origAtlasPNG) {
		t.Fatalf("atlas ui.png was damaged or deleted during PreparePresetBuild: err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "resources/plain.ktx2")); err != nil || !bytes.Equal(got, origPlain) {
		t.Fatalf("plain.ktx2 was damaged or deleted during PreparePresetBuild: err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, project.DefaultAssetsCache)); err != nil || !bytes.Equal(got, origCache) {
		t.Fatalf("assets-cache.yaml was modified during PreparePresetBuild: err=%v", err)
	}

	if err := cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "resources/albedo.ktx2")); err != nil || !bytes.Equal(got, origAlbedo) {
		t.Fatalf("albedo.ktx2 was not restored after cleanup: err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "resources/atlases/ui.png")); err != nil || !bytes.Equal(got, origAtlasPNG) {
		t.Fatalf("atlas ui.png missing after cleanup: err=%v", err)
	}
}

func TestPreparePresetBuildCleanupRestoresOnFailureAndRemovesNewOutputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte("name: FailApp\nid: dev.nsgo.failapp\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePlatformTestPNG(t, filepath.Join(dir, "art/albedo.png"), 32, 16, color.NRGBA{R: 200, G: 80, B: 40, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "art/albedo.png.import.yaml"), []byte("version: 1\nimage:\n  format: bc7\n  targets:\n    ios:\n      format: astc4x4\n      maxSize: 8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets/keep.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	origManifest := []byte("// original manifest\n")
	if err := os.MkdirAll(filepath.Join(dir, "gen"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gen/manifest.go"), origManifest, 0o644); err != nil {
		t.Fatal(err)
	}
	assets := &project.Assets{
		Textures: []project.TextureTarget{{In: "art/albedo.png", Out: "resources/albedo.ktx2"}},
		Manifest: &project.ManifestTarget{In: "assets", Out: "gen/manifest.go", Package: "gen"},
	}

	// Case 1: Output file did NOT exist beforehand -> created during prepare, removed on cleanup.
	cleanup, err := PreparePresetBuild(dir, assets, PresetBuild{Platform: "ios"})
	if err != nil {
		t.Fatalf("PreparePresetBuild(new output): %v", err)
	}
	outAbs := filepath.Join(dir, "resources/albedo.ktx2")
	if _, err := os.Stat(outAbs); err != nil {
		t.Fatalf("expected %s to exist during prepare: %v", outAbs, err)
	}
	if err := cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(outAbs); !os.IsNotExist(err) {
		t.Fatalf("expected newly created %s to be removed on cleanup, stat err = %v", outAbs, err)
	}

	// Case 2: Midway failure during resource staging must roll back earlier platform outputs and manifest writes.
	_, err = PreparePresetBuild(dir, assets, PresetBuild{
		Platform:       "ios",
		ExcludedAssets: []string{"resources/does-not-exist.png"},
	})
	if err == nil {
		t.Fatal("expected midway staging error for missing excluded resource")
	}
	if _, statErr := os.Stat(outAbs); !os.IsNotExist(statErr) {
		t.Fatalf("midway failure left behind %s (stat err = %v)", outAbs, statErr)
	}
	if got, readErr := os.ReadFile(filepath.Join(dir, "gen/manifest.go")); readErr != nil || !bytes.Equal(got, origManifest) {
		t.Fatalf("midway failure did not restore manifest: got %q (%v)", got, readErr)
	}
}

func TestReleasePlanPruneUnusedExcludesFromDeliveryCapsAndLayout(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, body []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(project.NSGoFileName, []byte("name: CapApp\nid: dev.nsgo.capapp\nversion: 1.0.0\n"))
	write("scenes/main.scene.yaml", []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: hero\n        material: materials/hero.material.yaml\n"))
	write("materials/hero.material.yaml", []byte("type: material\nversion: 1\nname: Hero\ntexture: resources/used.png\n"))
	write("resources/used.png", bytes.Repeat([]byte("a"), 100))
	write("resources/unused_big.png", bytes.Repeat([]byte("b"), 4096))

	f := project.MustParse([]byte(`version: 2
name: CapApp
id: dev.nsgo.capapp
appVersion: 1.0.0
window: {width: 640, height: 360}
export:
  presets:
    - platform: web
      delivery:
        caps:
          main: 1024
          total: 1024
`))
	settings := SettingsFromProject(f)

	// Without pruning, unused_big.png (4096 B) blows the 1024 B main cap.
	if _, err := Build(dir, Options{Host: AllTargetsHost()}, settings); err == nil {
		t.Fatal("expected delivery cap failure without PruneUnused")
	}

	// With PruneUnused, unused_big.png is excluded from delivery measurement and the plan fits under cap.
	plan, err := Build(dir, Options{PruneUnused: true, Host: AllTargetsHost()}, settings)
	if err != nil {
		t.Fatalf("Build with PruneUnused failed: %v", err)
	}
	if len(plan.Deliveries) != 1 || plan.Deliveries[0].Report.Main.Bytes != 100 || plan.Deliveries[0].Report.TotalBytes != 100 {
		t.Fatalf("delivery report = %+v, want Main.Bytes=100 TotalBytes=100", plan.Deliveries)
	}
}
