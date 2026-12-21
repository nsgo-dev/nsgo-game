package gamecli

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
)

func writeSampleSurfaceFile(t *testing.T, dir string) string {
	t.Helper()
	surface := modding.Surface{
		Version:      modding.SurfaceVersion,
		Game:         "Star Cave",
		GameID:       "com.example.starcave",
		GameVersion:  "0.2.0",
		Capabilities: modding.CapReadState | modding.CapWriteState | modding.CapSpawnEntity | modding.CapEmitEvent | modding.CapUI,
		Events: []modding.EventSpec{
			{
				Name: "gem_collected",
				Doc:  "Fired when a gem is picked up.",
				Payload: []modding.FieldSpec{
					{Name: "value", Type: "number"},
				},
			},
		},
		Prefabs: []modding.PrefabSpec{
			{Name: "slime", Doc: "Cave slime."},
		},
		State: []modding.StateKeySpec{
			{Key: "score", Type: "number", Writable: true, Default: 0},
		},
	}
	raw, err := modding.EncodeSurface(surface)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, modding.KitManifestFile)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestModSDKNewCheckTestAndPackEndToEnd(t *testing.T) {
	work := t.TempDir()
	surfacePath := writeSampleSurfaceFile(t, work)
	kitDir := filepath.Join(work, "kit")

	// 1. game mod sdk -out <dir> -surface <modkit.yaml>
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mod", "sdk", "-out", kitDir, "-surface", surfacePath}, a); code != 0 {
		t.Fatalf("mod sdk exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, rel := range []string{"modkit.yaml", "game.d.ts", "mod.schema.json", "README.md", "sample-mod/mod.yaml", "sample-mod/mod.tsx", "sample-mod/mod.test.yaml"} {
		if _, err := os.Stat(filepath.Join(kitDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("mod sdk missing %s: %v", rel, err)
		}
	}

	// 2. game mod check on the generated sample-mod
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "check", "-kit", kitDir, filepath.Join(kitDir, "sample-mod")}, a); code != 0 {
		t.Fatalf("mod check sample-mod exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout.String(), "ok:") {
		t.Fatalf("mod check stdout = %q, want ok:", stdout.String())
	}

	// 3. game mod test on the generated sample-mod
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "test", "-kit", kitDir, filepath.Join(kitDir, "sample-mod")}, a); code != 0 {
		t.Fatalf("mod test sample-mod exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout.String(), "PASS") {
		t.Fatalf("mod test stdout = %q, want PASS", stdout.String())
	}

	// 4. game mod new -kit <kitDir> <newModDir>
	newModDir := filepath.Join(work, "my-cool-mod")
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "new", "-kit", kitDir, "-author", "Alex", newModDir}, a); code != 0 {
		t.Fatalf("mod new exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	for _, rel := range []string{"mod.yaml", "mod.tsx", "mod.test.yaml", "game.d.ts", "mod.schema.json", "README.md"} {
		if _, err := os.Stat(filepath.Join(newModDir, rel)); err != nil {
			t.Fatalf("mod new missing %s: %v", rel, err)
		}
	}
	// Newly scaffolded mod must pass check and test immediately.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "check", "-kit", kitDir, newModDir}, a); code != 0 {
		t.Fatalf("mod check new mod exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "test", "-kit", kitDir, newModDir}, a); code != 0 {
		t.Fatalf("mod test new mod exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	// Refuses to overwrite existing mod.yaml.
	a, _, _ = newTestApp(t)
	if code := run([]string{"mod", "new", newModDir}, a); code == 0 {
		t.Fatalf("mod new on existing mod should fail")
	}

	// 5. game mod pack -out <zip> <newModDir> (deterministic across two runs)
	zip1 := filepath.Join(work, "out1.zip")
	zip2 := filepath.Join(work, "out2.zip")
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "pack", "-out", zip1, newModDir}, a); code != 0 {
		t.Fatalf("mod pack(1) exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"mod", "pack", "-out", zip2, newModDir}, a); code != 0 {
		t.Fatalf("mod pack(2) exit %d\nstderr:\n%s", code, stderr)
	}
	b1, err := os.ReadFile(zip1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(zip2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("mod pack produced non-deterministic zip output")
	}
	zr, err := zip.OpenReader(zip1)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	hasManifest := false
	for _, f := range zr.File {
		if f.Name == modding.ManifestFile {
			hasManifest = true
		}
	}
	if !hasManifest {
		t.Fatalf("packed zip missing %s at archive root", modding.ManifestFile)
	}
}

func TestModSDKProjectHooks(t *testing.T) {
	t.Run("HandleSDKEnv hook", func(t *testing.T) {
		proj := t.TempDir()
		_ = os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\nimport \"github.com/nsgo-dev/nsgo-game/pkg/modding\"\nfunc main() { modding.HandleSDKEnv(modding.DefaultSurface(\"X\", \"0.1.0\")) }\n"), 0o644)
		outDir := filepath.Join(t.TempDir(), "sdk")

		var gotDir string
		var gotEnv, gotArgs []string
		a, _, stderr := newTestApp(t)
		a.goRunEnv = func(dir string, env []string, args []string, _, _ io.Writer) error {
			gotDir, gotEnv, gotArgs = dir, env, args
			return nil
		}
		if code := run([]string{"mod", "sdk", "-out", outDir, proj}, a); code != 0 {
			t.Fatalf("mod sdk exit %d: %s", code, stderr)
		}
		if gotDir != proj || !slices.Equal(gotArgs, []string{"run", "."}) {
			t.Fatalf("goRunEnv = (%q, %v), want (%q, [run .])", gotDir, gotArgs, proj)
		}
		if !slices.Contains(gotEnv, modding.EnvModSDKOut+"="+outDir) {
			t.Fatalf("goRunEnv env = %v, want %s=%s", gotEnv, modding.EnvModSDKOut, outDir)
		}
	})

	t.Run("missing -out returns usage exit 2", func(t *testing.T) {
		a, _, _ := newTestApp(t)
		if code := run([]string{"mod", "sdk"}, a); code != 2 {
			t.Fatalf("mod sdk without -out exit %d, want 2", code)
		}
	})
}

func TestModCheckFailuresAndRunCommand(t *testing.T) {
	modDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(modDir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.broken\nname: Broken\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: []\n"), 0o644)
	_ = os.WriteFile(filepath.Join(modDir, "mod.tsx"), []byte(`import { spawn } from "game"; spawn("slime", 0, 0);`), 0o644)

	// Check fails because spawnEntity is missing.
	a, _, stderr := newTestApp(t)
	if code := run([]string{"mod", "check", modDir}, a); code != 1 {
		t.Fatalf("mod check broken mod exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "spawnEntity") {
		t.Fatalf("stderr = %q, want mention of spawnEntity", stderr.String())
	}

	// Fix mod.yaml so it passes check.
	_ = os.WriteFile(filepath.Join(modDir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.ok\nname: OK\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: [spawnEntity]\n"), 0o644)

	// Run against a binary executable file.
	fakeBin := filepath.Join(t.TempDir(), "mygame")
	_ = os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755)
	var execBin string
	var execEnv []string
	a, _, stderr = newTestApp(t)
	a.execCmd = func(bin string, _ []string, env []string, _, _ io.Writer) error {
		execBin = bin
		execEnv = env
		return nil
	}
	if code := run([]string{"mod", "run", fakeBin, modDir}, a); code != 0 {
		t.Fatalf("mod run binary exit %d: %s", code, stderr)
	}
	if execBin != fakeBin {
		t.Fatalf("execBin = %q, want %q", execBin, fakeBin)
	}
	if !slices.Contains(execEnv, modding.EnvModDevDir+"="+modDir) || !slices.Contains(execEnv, modding.EnvModDevWatch+"=1") {
		t.Fatalf("execEnv = %v, want %s and %s=1", execEnv, modding.EnvModDevDir, modding.EnvModDevWatch)
	}

	// Run with -watch=false against a Go project directory.
	gameProj := t.TempDir()
	_ = os.WriteFile(filepath.Join(gameProj, "go.mod"), []byte("module example.com/g\n"), 0o644)
	var ranDir string
	var ranEnv []string
	a, _, stderr = newTestApp(t)
	a.goRunEnv = func(dir string, env []string, _ []string, _, _ io.Writer) error {
		ranDir = dir
		ranEnv = env
		return nil
	}
	if code := run([]string{"mod", "run", "-watch=false", gameProj, modDir}, a); code != 0 {
		t.Fatalf("mod run project exit %d: %s", code, stderr)
	}
	if ranDir != gameProj {
		t.Fatalf("ranDir = %q, want %q", ranDir, gameProj)
	}
	if slices.Contains(ranEnv, modding.EnvModDevWatch+"=1") {
		t.Fatalf("ranEnv should omit watch when -watch=false: %v", ranEnv)
	}
}

func TestModNewContentOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "texture-pack")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"mod", "new", "-content-only", dir}, a); code != 0 {
		t.Fatalf("mod new -content-only exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets")); err != nil {
		t.Fatalf("expected assets dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mod.tsx")); !os.IsNotExist(err) {
		t.Fatalf("content-only mod should not write mod.tsx")
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"mod", "check", dir}, a); code != 0 {
		t.Fatalf("mod check content-only exit %d: %s", code, stderr)
	}
}

func TestModPackSignedAndCheckContentConflicts(t *testing.T) {
	work := t.TempDir()
	modsDir := filepath.Join(work, "mods")
	modA := filepath.Join(modsDir, "mod-a")
	modB := filepath.Join(modsDir, "mod-b")
	if err := os.MkdirAll(filepath.Join(modA, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(modB, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modA, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.a\nname: Mod A\nversion: 1.0.0\ncontributes:\n  assets: assets\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modA, "assets", "hero.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modB, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.b\nname: Mod B\nversion: 1.0.0\ncontributes:\n  assets: assets\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modB, "assets", "hero.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	// game mod check -mods-dir reports content-override conflict warning.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mod", "check", "-mods-dir", modsDir, modA}, a); code != 0 {
		t.Fatalf("mod check -mods-dir exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout.String(), "content conflict") || !strings.Contains(stdout.String(), "assets/hero.txt") {
		t.Fatalf("stdout = %q, want content conflict warning for assets/hero.txt", stdout.String())
	}

	// game mod pack -sign produces a validly signed zip verified by modding.VerifyZip.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(work, "author.key")
	if err := os.WriteFile(keyPath, []byte("ed25519-secret:"+base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outZip := filepath.Join(work, "mod-a-signed.zip")
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"mod", "pack", "-sign", keyPath, "-out", outZip, modA}, a); code != 0 {
		t.Fatalf("mod pack -sign exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout.String(), "packed and signed") {
		t.Fatalf("stdout = %q, want packed and signed", stdout.String())
	}
	manifest, err := modding.VerifyZip(outZip, modding.InstallZipOptions{
		TrustedKeys: []ed25519.PublicKey{pub},
	})
	if err != nil {
		t.Fatalf("VerifyZip(signed cli pack): %v", err)
	}
	if manifest.ID != "com.example.a" {
		t.Fatalf("verified manifest ID = %q, want com.example.a", manifest.ID)
	}

	// game mod pack -sign must refuse a private key stored inside modDir so the secret key is never bundled.
	insideKey := filepath.Join(modA, "secret.key")
	if err := os.WriteFile(insideKey, []byte("ed25519-secret:"+base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"mod", "pack", "-sign", insideKey, "-out", filepath.Join(work, "refused.zip"), modA}, a); code == 0 {
		t.Fatalf("mod pack -sign with key inside modDir should fail")
	}
	if !strings.Contains(stderr.String(), "cannot be inside mod directory") {
		t.Fatalf("stderr = %q, want key-inside-mod-dir refusal", stderr.String())
	}
}
