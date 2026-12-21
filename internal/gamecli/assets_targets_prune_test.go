package gamecli

import (
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

func writeSizedPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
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
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAssetsPlatformPresetAndJobsFlags(t *testing.T) {
	root := t.TempDir()
	writeSizedPNG(t, filepath.Join(root, "art/albedo.png"), 32, 16, color.NRGBA{R: 220, G: 110, B: 40, A: 255})
	if err := os.WriteFile(filepath.Join(root, "art/albedo.png.import.yaml"), []byte(`version: 1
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
`), 0o644); err != nil {
		t.Fatal(err)
	}
	gameYAML := filepath.Join(root, "game.yaml")
	cfg := assetsProjectHead + `export:
  presets:
    - platform: ios
    - platform: web
    - platform: windows
assets:
  textures:
    - in: art/albedo.png
      out: assets/albedo.ktx2
`
	if err := os.WriteFile(gameYAML, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	readTex := func() (ktx2.Format, uint32, uint32) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, "assets/albedo.ktx2"))
		if err != nil {
			t.Fatal(err)
		}
		hdr, _, err := ktx2.DecodeHeader(raw)
		if err != nil {
			t.Fatal(err)
		}
		f, _, ok := ktx2.FormatFromVk(hdr.VkFormat)
		if !ok {
			t.Fatalf("unknown vkFormat %d", hdr.VkFormat)
		}
		return f, hdr.PixelWidth, hdr.PixelHeight
	}

	// -preset ios applies ios platform overrides.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "-in", gameYAML, "-preset", "ios", "-jobs", "2"}, a); code != 0 {
		t.Fatalf("-preset ios exit %d (stderr: %s)", code, stderr)
	}
	if f, w, h := readTex(); f != ktx2.FormatASTC4x4 || w != 8 || h != 4 {
		t.Fatalf("ios = (%s, %dx%d), want (astc4x4, 8x4)", f, w, h)
	}

	// -platform web switches platform and rebuilds ETC2 8x4.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", gameYAML, "-platform", "web", "-jobs", "1"}, a); code != 0 {
		t.Fatalf("-platform web exit %d (stderr: %s)", code, stderr)
	}
	if f, w, h := readTex(); f != ktx2.FormatETC2 || w != 8 || h != 4 {
		t.Fatalf("web = (%s, %dx%d), want (etc2, 8x4)", f, w, h)
	}

	// -preset windows uses base bc7 16x8.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "-in", gameYAML, "-preset", "windows"}, a); code != 0 {
		t.Fatalf("-preset windows exit %d (stderr: %s)", code, stderr)
	}
	if f, w, h := readTex(); f != ktx2.FormatBC7 || w != 16 || h != 8 {
		t.Fatalf("windows = (%s, %dx%d), want (bc7, 16x8)", f, w, h)
	}

	// Flag validation errors exit 2.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"assets", "-in", gameYAML, "-platform", "bogus"}, `-platform "bogus"`},
		{[]string{"assets", "-in", gameYAML, "-jobs", "-1"}, `-jobs -1 must not be negative`},
	} {
		a, _, stderr = newTestApp(t)
		if code := run(tc.args, a); code != 2 || !strings.Contains(stderr.String(), tc.want) {
			t.Fatalf("%v exit %d stderr=%q, want exit 2 containing %q", tc.args, code, stderr, tc.want)
		}
	}
}

func TestCheckUnusedReportsAndHonorsKeep(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"scenes/room.scene.yaml":       "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: hero\n        material: materials/hero.material.yaml\n",
		"materials/hero.material.yaml": "type: material\nversion: 1\nname: Hero\ntexture: art/used.png\n",
	})
	writeSizedPNG(t, filepath.Join(dir, "art/used.png"), 4, 4, color.NRGBA{R: 255, A: 255})
	writeSizedPNG(t, filepath.Join(dir, "art/orphan.png"), 4, 4, color.NRGBA{G: 255, A: 255})
	writeSizedPNG(t, filepath.Join(dir, "art/dynamic/card1.png"), 4, 4, color.NRGBA{B: 255, A: 255})

	// Without -unused, check passes cleanly.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("check without -unused exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "no problems") {
		t.Fatalf("stdout = %q", stdout)
	}

	// With -unused, both unreferenced assets are reported and exit 1.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "-unused", dir}, a); code != 1 {
		t.Fatalf("check -unused exit %d, want 1 (stderr: %s)", code, stderr)
	}
	for _, want := range []string{
		filepath.Join(dir, "art", "orphan.png") + ": unreferenced asset",
		filepath.Join(dir, "art", "dynamic", "card1.png") + ": unreferenced asset",
		"game check: 2 problems",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}

	// -keep exempts matching paths; keeping art/dynamic/** leaves only art/orphan.png.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "-unused", "-keep", "art/dynamic/**", dir}, a); code != 1 {
		t.Fatalf("check -unused -keep partial exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if strings.Contains(stderr.String(), "card1.png") || !strings.Contains(stderr.String(), "orphan.png") {
		t.Fatalf("stderr = %q, want only orphan.png", stderr)
	}

	// Keeping both passes with exit 0.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"check", "-unused", "-keep", "art/dynamic/**,art/orphan.png", dir}, a); code != 0 {
		t.Fatalf("check -unused -keep all exit %d, want 0 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "no problems") {
		t.Fatalf("stdout = %q", stdout)
	}

	// -keep without -unused exits 2.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "-keep", "art/**", dir}, a); code != 2 || !strings.Contains(stderr.String(), "-keep requires -unused") {
		t.Fatalf("-keep without -unused exit %d stderr=%q", code, stderr)
	}
}

func TestReleasePruneUnusedExcludesDeadResourcesAndHonorsKeep(t *testing.T) {
	dir := newGameDir(t, assetsProjectHead+"export:\n  presets:\n    - platform: web\n")
	writeFiles(t, dir, map[string]string{
		"scenes/main.scene.yaml":       "version: 2\nlayers:\n  - name: world\n    objects:\n      - id: hero\n        material: materials/hero.material.yaml\n",
		"materials/hero.material.yaml": "type: material\nversion: 1\nname: Hero\ntexture: resources/used.png\n",
		"resources/used.png":           "used-bytes",
		"resources/dead.png":           "dead-bytes",
		"resources/dynamic/card.png":   "card-bytes",
	})

	// -keep without -prune-unused exits 2.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"release", "-keep", "resources/dynamic/**", dir}, a); code != 2 || !strings.Contains(stderr.String(), "-keep requires -prune-unused") {
		t.Fatalf("-keep without -prune-unused exit %d stderr=%q", code, stderr)
	}

	// Dry run reports pruned asset count.
	savedHost := releaseHost
	releaseHost = releaseplan.AllTargetsHost
	t.Cleanup(func() { releaseHost = savedHost })
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"release", "-dry-run", "-prune-unused", "-keep", "resources/dynamic/**", dir}, a); code != 0 {
		t.Fatalf("dry-run exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "# prunes 1 unreferenced assets") {
		t.Fatalf("dry-run stdout = %q, want prune count", stdout)
	}

	// During actual release build, dead.png is staged out while used.png and kept dynamic/card.png remain present; dead.png is restored afterward.
	savedRun := runNSGo
	savedVerify := verifyRelease
	var deadPresentDuringBuild, usedPresentDuringBuild, keptPresentDuringBuild bool
	runNSGo = func(args, env []string, stdout, stderr io.Writer) error {
		_, errDead := os.Stat(filepath.Join(dir, "resources/dead.png"))
		deadPresentDuringBuild = errDead == nil
		_, errUsed := os.Stat(filepath.Join(dir, "resources/used.png"))
		usedPresentDuringBuild = errUsed == nil
		_, errKept := os.Stat(filepath.Join(dir, "resources/dynamic/card.png"))
		keptPresentDuringBuild = errKept == nil
		return nil
	}
	verifyRelease = func(*releaseplan.Plan) error { return nil }
	t.Cleanup(func() {
		runNSGo = savedRun
		verifyRelease = savedVerify
	})

	a, _, stderr = newTestApp(t)
	if code := run([]string{"release", "-prune-unused", "-keep", "resources/dynamic/**", dir}, a); code != 0 {
		t.Fatalf("release -prune-unused exit %d (stderr: %s)", code, stderr)
	}
	if deadPresentDuringBuild {
		t.Fatal("resources/dead.png was still present during nsgo build")
	}
	if !usedPresentDuringBuild || !keptPresentDuringBuild {
		t.Fatalf("used (%v) or kept (%v) resource was missing during nsgo build", usedPresentDuringBuild, keptPresentDuringBuild)
	}
	if _, err := os.Stat(filepath.Join(dir, "resources/dead.png")); err != nil {
		t.Fatalf("resources/dead.png was not restored after release cleanup: %v", err)
	}
}

func TestAssetsDataTablesRefusesPlatformAndPreset(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data/items.yaml"), []byte("version: 1\nrows: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gameYAML := filepath.Join(root, "game.yaml")
	cfg := assetsProjectHead + `export:
  presets:
    - platform: ios
assets:
  dataTables:
    - in: data
      out: build/client/data
      side: client
`
	if err := os.WriteFile(gameYAML, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"assets", "-in", gameYAML, "-platform", "ios"},
		{"assets", "-in", gameYAML, "-preset", "ios"},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(args, a); code != 1 || !strings.Contains(stderr.String(), "-preset and -platform cannot be combined with dataTables") {
			t.Fatalf("%v exit %d stderr=%q, want error refusing dataTables combination", args, code, stderr)
		}
	}
}
