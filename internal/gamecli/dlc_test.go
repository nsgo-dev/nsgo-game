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
