package gamecli

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
)

func TestDLCBuildAndVerifyCatalog(t *testing.T) {
	root := t.TempDir()
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "map.txt"), []byte("forest"), 0o644); err != nil {
		t.Fatal(err)
	}
	defPath := filepath.Join(t.TempDir(), "forest.pack.yaml")
	if err := os.WriteFile(defPath, []byte("version: 1\nid: forest\ngroup: forest\npackVersion: 1.0.0\ninclude: ['**']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAME_PACK_KEY", hex.EncodeToString(priv))

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"dlc", "-root", root, "-out", out, "-url", "https://cdn.example.test/packs", "-serial", "5", "build", defPath}, a); code != 0 {
		t.Fatalf("dlc build exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "catalog.json") || !strings.Contains(stdout.String(), "manifest.json") {
		t.Fatalf("unexpected stdout: %q", stdout.String())
	}
	catBytes, err := os.ReadFile(filepath.Join(out, "catalog.json"))
	if err != nil {
		t.Fatalf("read catalog.json: %v", err)
	}
	cat, err := remote.ParseCatalog(catBytes)
	if err != nil {
		t.Fatalf("ParseCatalog: %v", err)
	}
	if cat.Serial != 5 {
		t.Fatalf("serial = %d, want 5", cat.Serial)
	}

	a, _, stderr = newTestApp(t)
	if code := run([]string{"dlc", "-key", hex.EncodeToString(pub), "verify", filepath.Join(out, "catalog.json")}, a); code != 0 {
		t.Fatalf("dlc verify catalog.json exit %d (stderr: %s)", code, stderr)
	}
}

func TestDLCDiffAndVerifyCommand(t *testing.T) {
	root := t.TempDir()
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bg.png"), []byte("png-unchanged-bytes-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "map.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	def1 := filepath.Join(t.TempDir(), "forest-v1.pack.yaml")
	if err := os.WriteFile(def1, []byte("version: 1\nid: forest\npackVersion: 1.0.0\ninclude: ['**']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	def2 := filepath.Join(t.TempDir(), "forest-v2.pack.yaml")
	if err := os.WriteFile(def2, []byte("version: 1\nid: forest\npackVersion: 1.1.0\ninclude: ['**']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAME_PACK_KEY", hex.EncodeToString(priv))

	a, _, stderr := newTestApp(t)
	if code := run([]string{"dlc", "-root", root, "-out", out, "-url", "https://cdn.example.test/packs", "build", def1}, a); code != 0 {
		t.Fatalf("dlc build v1 exit %d (stderr: %s)", code, stderr)
	}
	if err := os.WriteFile(filepath.Join(root, "map.txt"), []byte("v2-updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"dlc", "-root", root, "-out", out, "-url", "https://cdn.example.test/packs", "build", def2}, a); code != 0 {
		t.Fatalf("dlc build v2 exit %d (stderr: %s)", code, stderr)
	}

	baseZip := filepath.Join(out, "forest-1.0.0.zip")
	targetZip := filepath.Join(out, "forest-1.1.0.zip")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"dlc", "-out", out, "-url", "https://cdn.example.test/packs", "diff", baseZip, targetZip}, a); code != 0 {
		t.Fatalf("dlc diff exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "forest-1.0.0-to-1.1.0.delta.zip") {
		t.Fatalf("unexpected diff stdout: %q", stdout.String())
	}

	a, _, stderr = newTestApp(t)
	if code := run([]string{"dlc", "-key", hex.EncodeToString(pub), "verify", filepath.Join(out, "catalog.json")}, a); code != 0 {
		t.Fatalf("dlc verify with delta exit %d (stderr: %s)", code, stderr)
	}
}
