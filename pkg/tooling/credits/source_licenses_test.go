package credits_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/credits"
)

func TestCheckGeneratedLicensesBlocksUnknown(t *testing.T) {
	root, a := newProject(t)
	for _, rel := range wantAssets {
		writeFile(t, root, importsettings.Path(rel), []byte("version: 1\ncredit: {author: Studio, license: CC0-1.0}\n"))
	}
	writeFile(t, root, "audio/sfx/torch_flicker.wav", []byte("RIFF"))
	writeFile(t, root, "audio/sfx/torch_flicker.wav.source.yaml", []byte("version: 1\ngenerator: sfx-gen\nprompt: torch flicker\nlicense: unknown\ncommercialUse: false\n"))

	_, err := credits.Collect(root, a)
	var unk *credits.UnknownLicenseError
	if !errors.As(err, &unk) {
		t.Fatalf("Collect error = %v, want *UnknownLicenseError", err)
	}
	if !slices.Equal(unk.Assets, []string{"audio/sfx/torch_flicker.wav"}) {
		t.Fatalf("UnknownLicenseError.Assets = %v, want [audio/sfx/torch_flicker.wav]", unk.Assets)
	}
	if !strings.Contains(err.Error(), "audio/sfx/torch_flicker.wav") {
		t.Fatalf("error %q does not name blocked asset path", err.Error())
	}

	// Empty license also blocks release.
	writeFile(t, root, "audio/sfx/torch_flicker.wav.source.yaml", []byte("version: 1\ngenerator: sfx-gen\nprompt: torch flicker\ncommercialUse: false\n"))
	if _, err := credits.CheckGeneratedLicenses(root); !errors.As(err, &unk) || !strings.Contains(err.Error(), "audio/sfx/torch_flicker.wav") {
		t.Fatalf("CheckGeneratedLicenses(empty) = %v, want *UnknownLicenseError naming audio/sfx/torch_flicker.wav", err)
	}

	// Setting a known license unblocks Collect.
	writeFile(t, root, "audio/sfx/torch_flicker.wav.source.yaml", []byte("version: 1\ngenerator: sfx-gen\nmodel: sfx-v1\nprompt: torch flicker\nlicense: CC0-1.0\ncommercialUse: true\napprovedBy: kim\n"))
	if _, err := credits.Collect(root, a); err != nil {
		t.Fatalf("Collect after setting license: %v", err)
	}
}

func TestCollectUsesKnownSourceSidecarCredit(t *testing.T) {
	root, a := newProject(t)
	for _, rel := range wantAssets {
		if rel == "art/sky.png" {
			writeFile(t, root, importsettings.AssetSourcePath(rel), []byte("version: 1\ngenerator: pixel-gen\nmodel: pixflux-1\nprompt: night sky\nlicense: pixellab-commercial-1.2\ncommercialUse: true\napprovedBy: kim\n"))
			continue
		}
		writeFile(t, root, importsettings.Path(rel), []byte("version: 1\ncredit: {author: Studio, license: CC0-1.0}\n"))
	}
	entries, err := credits.Collect(root, a)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var found bool
	for _, e := range entries {
		if e.Asset == "art/sky.png" {
			found = true
			if e.Credit.License != "pixellab-commercial-1.2" || e.Credit.Author != "pixel-gen" {
				t.Fatalf("art/sky.png credit = %+v", e.Credit)
			}
		}
	}
	if !found {
		t.Fatal("art/sky.png missing from collected credits")
	}
}

func TestScanGeneratedLicensesRejectsSymlinkAndOversizedFile(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "leak.source.yaml")
	if err := os.WriteFile(outsideFile, []byte("version: 1\ngenerator: pixel-gen\nprompt: test\nlicense: CC0-1.0\ncommercialUse: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "escape.png.source.yaml")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := credits.ScanGeneratedLicenses(root); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("ScanGeneratedLicenses on symlink = %v, want symlink error", err)
	}
	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}

	// Oversized .source.yaml (> 1 MiB) must be refused without OOM.
	big := append([]byte("version: 1\ngenerator: pixel-gen\nprompt: "), bytes.Repeat([]byte("a"), (1<<20)+1024)...)
	if err := os.WriteFile(filepath.Join(root, "huge.png.source.yaml"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := credits.ScanGeneratedLicenses(root); err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("ScanGeneratedLicenses on >1MiB file = %v, want size limit error", err)
	}
}

func TestScanGeneratedLicensesDetectsEditedAsset(t *testing.T) {
	root := t.TempDir()
	asset := []byte("picked bytes")
	digest := fmt.Sprintf("%x", sha256.Sum256(asset))
	writeFile(t, root, "art/hero.png", asset)
	writeFile(t, root, "art/hero.png.source.yaml", []byte("version: 1\ngenerator: pixel-gen\nprompt: hero\nlicense: CC0-1.0\nsha256: "+digest+"\n"))
	items, err := credits.ScanGeneratedLicenses(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].EditedAfterGeneration {
		t.Fatalf("matching asset scan = %+v, want one unedited asset", items)
	}
	writeFile(t, root, "art/hero.png", []byte("edited bytes"))
	items, err = credits.ScanGeneratedLicenses(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].EditedAfterGeneration {
		t.Fatalf("edited asset scan = %+v, want EditedAfterGeneration", items)
	}
}

func TestMultiFileSidecarCreditsAndGeneratedContentSummary(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "art/textures/stone.png", []byte("png"))
	writeFile(t, root, "art/textures/stone_normal.png", []byte("norm"))
	writeFile(t, root, "art/textures/stone_roughness.png", []byte("rough"))
	writeFile(t, root, "art/textures/stone.material.yaml", []byte("type: material\nversion: 1\n"))
	writeFile(t, root, "art/textures/stone.png.source.yaml", []byte("version: 2\nkind: textures\nfiles:\n  - art/textures/stone.png\n  - art/textures/stone_normal.png\n  - art/textures/stone_roughness.png\n  - art/textures/stone.material.yaml\ngenerator: tex-gen\nmodel: pbr-v1\nprompt: stone bricks\nlicense: CC0-1.0\ncommercialUse: true\napprovedBy: kim\n"))

	assets := &project.Assets{
		Textures: []project.TextureTarget{
			{In: "art/textures/stone.png", Out: "dist/stone.ktx2"},
			{In: "art/textures/stone_normal.png", Out: "dist/stone_normal.ktx2"},
			{In: "art/textures/stone_roughness.png", Out: "dist/stone_roughness.ktx2"},
		},
	}
	entries, err := credits.Collect(root, assets)
	if err != nil {
		t.Fatalf("Collect multi-file generated texture set: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %+v, want 3 credited texture files", entries)
	}
	items, err := credits.ScanGeneratedLicenses(root)
	if err != nil {
		t.Fatal(err)
	}
	md1 := credits.GeneratedContentMarkdown(items)
	md2 := credits.GeneratedContentMarkdown(items)
	if !bytes.Equal(md1, md2) {
		t.Fatal("GeneratedContentMarkdown is not deterministic")
	}
	got := string(md1)
	for _, want := range []string{
		"# Generated Content Disclosure",
		"`art/textures/stone.png`",
		"`art/textures/stone_normal.png`",
		"`art/textures/stone_roughness.png`",
		"`art/textures/stone.material.yaml`",
		"textures",
		"tex-gen",
		"pbr-v1",
		"CC0-1.0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("GeneratedContentMarkdown missing %q:\n%s", want, got)
		}
	}
}
