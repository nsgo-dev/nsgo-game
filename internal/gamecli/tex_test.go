package gamecli

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func writeTestPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func makeTestImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(1, w-1)),
				G: uint8((y * 255) / max(1, h-1)),
				B: uint8(((x + y) * 127) / max(1, w+h-2)),
				A: 255,
			})
		}
	}
	return img
}

func TestTexEncodesPNGAndJPEG(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "albedo.png")
	jpgPath := filepath.Join(dir, "photo.jpg")

	img := makeTestImage(32, 16)
	f1, err := os.Create(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f1, img); err != nil {
		t.Fatal(err)
	}
	_ = f1.Close()

	f2, err := os.Create(jpgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f2, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	_ = f2.Close()

	cases := []struct {
		name     string
		args     []string
		outPath  string
		wantVk   uint32
		wantMips uint32
	}{
		{
			name:     "bc1 mipmaps srgb from png",
			args:     []string{"-format", "bc1", "-mipmaps", "-srgb", "-o", filepath.Join(dir, "out_bc1.ktx2"), pngPath},
			outPath:  filepath.Join(dir, "out_bc1.ktx2"),
			wantVk:   ktx2.VkFormatBC1RGBASRGBBlock,
			wantMips: 6, // 32->16->8->4->2->1
		},
		{
			name:     "bc3 linear from png",
			args:     []string{"-format", "bc3", "-o", filepath.Join(dir, "out_bc3.ktx2"), pngPath},
			outPath:  filepath.Join(dir, "out_bc3.ktx2"),
			wantVk:   ktx2.VkFormatBC3UnormBlock,
			wantMips: 1,
		},
		{
			name:     "etc2 mipmaps from jpg default -o",
			args:     []string{"-format", "etc2", "-mipmaps", jpgPath},
			outPath:  filepath.Join(dir, "photo.ktx2"),
			wantVk:   ktx2.VkFormatETC2R8G8B8UnormBlk,
			wantMips: 6,
		},
		{
			name:     "rgba8 via -in flag",
			args:     []string{"-format", "rgba8", "-in", pngPath, "-out", filepath.Join(dir, "out_rgba.ktx2")},
			outPath:  filepath.Join(dir, "out_rgba.ktx2"),
			wantVk:   ktx2.VkFormatR8G8B8A8Unorm,
			wantMips: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			if code := run(append([]string{"tex"}, tc.args...), a); code != 0 {
				t.Fatalf("exit=%d stderr=%s", code, stderr)
			}
			raw, err := os.ReadFile(tc.outPath)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if err := ktx2.Validate(raw); err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			h, levels, err := ktx2.DecodeHeader(raw)
			if err != nil {
				t.Fatalf("DecodeHeader failed: %v", err)
			}
			if h.VkFormat != tc.wantVk {
				t.Fatalf("VkFormat = %d, want %d", h.VkFormat, tc.wantVk)
			}
			if h.LevelCount != tc.wantMips || uint32(len(levels)) != tc.wantMips {
				t.Fatalf("LevelCount = %d (%d entries), want %d", h.LevelCount, len(levels), tc.wantMips)
			}
			if h.PixelWidth != 32 || h.PixelHeight != 16 {
				t.Fatalf("dimensions = %dx%d, want 32x16", h.PixelWidth, h.PixelHeight)
			}
		})
	}
}

func TestTexErrorCases(t *testing.T) {
	a, _, _ := newTestApp(t)
	if code := run([]string{"tex"}, a); code != 2 {
		t.Fatalf("missing input exit=%d, want 2", code)
	}
	a, _, _ = newTestApp(t)
	if code := run([]string{"tex", "-in", "a.png", "b.png"}, a); code != 2 {
		t.Fatalf("-in and positional input exit=%d, want 2", code)
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"tex", "-format", "astc", "a.png"}, a); code != 2 {
		t.Fatalf("unsupported format exit=%d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unsupported format") {
		t.Fatalf("stderr = %q, want unsupported format error", stderr)
	}
	a, _, _ = newTestApp(t)
	if code := run([]string{"tex", "-format", "bc1", filepath.Join(t.TempDir(), "missing.png")}, a); code != 1 {
		t.Fatalf("missing file exit=%d, want 1", code)
	}
}

func TestTexSeamlessCheckAndDerivedMaps(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "tile.png")
	f, err := os.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	flat := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			flat.SetNRGBA(x, y, color.NRGBA{R: 80, G: 100, B: 120, A: 255})
		}
	}
	if err := png.Encode(f, flat); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	for _, args := range [][]string{
		{"tex", "-seamless-check", in},
		{"tex", "-seamless-fix", in},
		{"tex", "-normal", "-out", filepath.Join(dir, "normal.png"), in},
		{"tex", "-normal", "-sprite", "-out", filepath.Join(dir, "sprite_normal.png"), in},
		{"tex", "-roughness", "-out", filepath.Join(dir, "rough.png"), in},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(args, a); code != 0 {
			t.Fatalf("run %v = %d (stderr=%s)", args, code, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "tile_seamless.png")); err != nil {
		t.Fatalf("default seamless output: %v", err)
	}
}

func TestTexSeamlessCheckFailsOnAVisibleSeam(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "seamed.png")
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			v := uint8(0)
			if x >= 4 {
				v = 255
			}
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	writeTestPNG(t, in, img)
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"tex", "-seamless-check", in}, a); code != 1 {
		t.Fatalf("exit=%d, want 1 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr.String(), "texture is not seamless") {
		t.Fatalf("stderr = %q, want a not-seamless error", stderr)
	}
}

func TestTexPowerOfTwoAndMaterialDraft(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "game.yaml"), []byte("name: tile-test\nid: dev.example.tiles\nversion: 0.1.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "assets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "brick.png")
	img := image.NewNRGBA(image.Rect(0, 0, 12, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 12; x++ {
			v := uint8(((x%5)*41 + (y%5)*23) % 256)
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	writeTestPNG(t, in, img)

	potA, potB := filepath.Join(dir, "pot_a.png"), filepath.Join(dir, "pot_b.png")
	for _, dest := range []string{potA, potB} {
		a, _, stderr := newTestApp(t)
		if code := run([]string{"tex", "-pot", "-out", dest, in}, a); code != 0 {
			t.Fatalf("-pot exit=%d stderr=%s", code, stderr)
		}
	}
	rawA, err := os.ReadFile(potA)
	if err != nil {
		t.Fatal(err)
	}
	rawB, err := os.ReadFile(potB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rawA, rawB) {
		t.Fatal("-pot output differs between runs")
	}
	scaled, err := png.Decode(bytes.NewReader(rawA))
	if err != nil {
		t.Fatal(err)
	}
	if got := scaled.Bounds(); got != image.Rect(0, 0, 16, 16) {
		t.Fatalf("power-of-two size = %v, want 16x16", got)
	}

	a, _, stderr := newTestApp(t)
	if code := run([]string{"tex", "-normal", in}, a); code != 0 {
		t.Fatalf("-normal exit=%d stderr=%s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "brick_normal.png")); err != nil {
		t.Fatalf("default normal output: %v", err)
	}

	a, _, stderr = newTestApp(t)
	if code := run([]string{"tex", "-material", in}, a); code != 0 {
		t.Fatalf("-material exit=%d stderr=%s", code, stderr)
	}
	draft := filepath.Join(dir, "brick.material.yaml")
	first, err := os.ReadFile(draft)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := resource.Parse(first)
	if err != nil {
		t.Fatalf("material draft does not parse: %v\n%s", err, first)
	}
	m, ok := parsed.(*resource.Material)
	if !ok {
		t.Fatalf("draft type = %T, want *resource.Material", parsed)
	}
	if m.Texture != "assets/brick.png" || m.NormalMap == nil || m.NormalMap.Texture != "assets/brick_normal.png" || m.RoughnessMap != "assets/brick_roughness.png" {
		t.Fatalf("draft names texture=%q normal=%v roughness=%q", m.Texture, m.NormalMap, m.RoughnessMap)
	}
	if m.Repeat == nil || !*m.Repeat {
		t.Fatal("draft does not set repeat")
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"tex", "-material", in}, a); code != 0 {
		t.Fatalf("-material rerun exit=%d stderr=%s", code, stderr)
	}
	second, err := os.ReadFile(draft)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("material draft differs between runs")
	}
}
