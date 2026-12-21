//go:build !js

package dlc

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
)

func TestBuildIsDeterministicAndVerifies(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "levels", "forest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "levels", "forest", "map.txt"), []byte("map"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.psd"), []byte("omit"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &Definition{Version: 1, ID: "forest", PackVersion: "1.2.0", Include: []string{"levels/forest/**", "**/*.psd"}, Exclude: []string{"**/*.psd"}}
	out := filepath.Join(t.TempDir(), "packs")
	first, err := Build(d, BuildOptions{Root: root, OutputDir: out, BaseURL: "https://cdn.example.test/packs", PrivateKey: private})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(first.PackPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Build(d, BuildOptions{Root: root, OutputDir: filepath.Join(t.TempDir(), "packs"), BaseURL: "https://cdn.example.test/packs", PrivateKey: private})
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(second.PackPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("same inputs produced different ZIP bytes")
	}
	if err := Verify(first.ManifestPath, private.Public().(ed25519.PublicKey)); err != nil {
		t.Fatal(err)
	}
	if err := Verify(first.CatalogPath, private.Public().(ed25519.PublicKey)); err != nil {
		t.Fatalf("Verify catalog: %v", err)
	}
	if first.Catalog == nil || first.Catalog.Serial != 1 || first.Catalog.Signature == "" {
		t.Fatalf("unexpected built catalog: %+v", first.Catalog)
	}
	cat1, err := os.ReadFile(first.CatalogPath)
	if err != nil {
		t.Fatal(err)
	}
	cat2, err := os.ReadFile(second.CatalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cat1, cat2) {
		t.Fatalf("same inputs produced different catalog.json bytes:\n%s\nvs\n%s", cat1, cat2)
	}
}

func TestParseDefinitionRejectsUnknownFields(t *testing.T) {
	if _, err := ParseDefinition([]byte("version: 1\nid: x\npackVersion: 1\nunknown: true\n")); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestVerifyRejectsTamperedPackAndWrongKey(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "map.txt"), []byte("map"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &Definition{Version: 1, ID: "forest", PackVersion: "1.2.0", Include: []string{"**"}}
	r, err := Build(d, BuildOptions{Root: root, OutputDir: t.TempDir(), PrivateKey: private})
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(r.ManifestPath, other); err == nil {
		t.Fatal("Verify accepted a pack signed by another key")
	}
	data, err := os.ReadFile(r.PackPath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(r.PackPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(r.ManifestPath, private.Public().(ed25519.PublicKey)); err == nil {
		t.Fatal("Verify accepted a tampered pack")
	}
}

func TestIDAndPackVersionMustNameAFile(t *testing.T) {
	for _, field := range []string{"id: ../escape\npackVersion: 1.0.0", "id: forest\npackVersion: 1/0", "id: .hidden\npackVersion: 1.0.0", "id: forest\npackVersion: 'a\\b'"} {
		if _, err := ParseDefinition([]byte("version: 1\n" + field + "\n")); err == nil {
			t.Errorf("ParseDefinition accepted %q", field)
		}
	}
	d := &Definition{Version: 1, ID: "../escape", PackVersion: "1.0.0", Include: []string{"**"}}
	out := filepath.Join(t.TempDir(), "packs")
	if _, err := Build(d, BuildOptions{Root: t.TempDir(), OutputDir: out}); err == nil {
		t.Fatal("Build accepted an id that leaves the output directory")
	}
}

func TestBuildCatalogSerialAndTamperRejection(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "map.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	out := t.TempDir()
	r1, err := Build(&Definition{Version: 1, ID: "forest", Group: "forest", PackVersion: "1.0.0", MinBuild: 10, Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    "https://cdn.example.test/packs",
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("first Build: %v", err)
	}
	if r1.Catalog.Serial != 1 {
		t.Fatalf("first serial = %d, want 1", r1.Catalog.Serial)
	}

	// Second build in the same OutputDir auto-increments serial and merges packs.
	r2, err := Build(&Definition{Version: 1, ID: "desert", PackVersion: "1.0.0", Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    "https://cdn.example.test/packs",
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("second Build: %v", err)
	}
	if r2.Catalog.Serial != 2 || len(r2.Catalog.Packs) != 2 {
		t.Fatalf("second catalog = serial %d, packs %d; want 2, 2", r2.Catalog.Serial, len(r2.Catalog.Packs))
	}

	// Explicit lower serial is refused.
	if _, err := Build(&Definition{Version: 1, ID: "desert", PackVersion: "1.0.1", Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		PrivateKey: priv,
		Serial:     1,
	}); err == nil {
		t.Fatal("Build accepted a serial lower than existing catalog.json")
	}

	// Explicit higher serial is accepted.
	r3, err := Build(&Definition{Version: 1, ID: "forest", Group: "forest", PackVersion: "1.1.0", MinBuild: 10, Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    "https://cdn.example.test/packs",
		PrivateKey: priv,
		Serial:     10,
	})
	if err != nil {
		t.Fatalf("third Build: %v", err)
	}
	if r3.Catalog.Serial != 10 {
		t.Fatalf("third serial = %d, want 10", r3.Catalog.Serial)
	}
	if err := Verify(r3.CatalogPath, pub); err != nil {
		t.Fatalf("Verify valid catalog: %v", err)
	}
	if err := Verify(r3.CatalogPath, otherPub); err == nil {
		t.Fatal("Verify accepted catalog signed by another key")
	}

	// Tampering metadata inside catalog.json (min_build) must fail Verify even when ZIP is intact.
	raw, err := os.ReadFile(r3.CatalogPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(raw, []byte(`"min_build": 10`), []byte(`"min_build": 1`), 1)
	if bytes.Equal(tampered, raw) {
		t.Fatal("failed to tamper min_build in catalog.json")
	}
	if err := os.WriteFile(r3.CatalogPath, tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(r3.CatalogPath, pub); err == nil {
		t.Fatal("Verify accepted a tampered catalog.json")
	}
}

func TestBuildCatalogEndToEndWithDLCManager(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "level.txt"), []byte("forest-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	out := t.TempDir()
	srv := httptest.NewServer(http.FileServer(http.Dir(out)))
	defer srv.Close()

	// Build v1 (serial 1).
	r1, err := Build(&Definition{Version: 1, ID: "forest", Group: "forest", PackVersion: "1.0.0", Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    srv.URL,
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("Build v1: %v", err)
	}
	if err := Verify(r1.CatalogPath, pub); err != nil {
		t.Fatalf("Verify v1: %v", err)
	}

	cache := remote.NewDirPackCache(t.TempDir())
	dlcMgr := remote.NewDLCManager(remote.DLCOptions{
		AppBuild:     1,
		PublicKey:    pub,
		Cache:        cache,
		CatalogStore: remote.NewFileCatalogStore(filepath.Join(t.TempDir(), "catalog.json")),
		HTTPClient:   srv.Client(),
	})

	cat1, err := dlcMgr.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil {
		t.Fatalf("FetchCatalog v1: %v", err)
	}
	updates1 := dlcMgr.Updates(cat1)
	if len(updates1) != 1 || updates1[0].Cached || updates1[0].DownloadBytes != r1.Spec.Size {
		t.Fatalf("Updates v1 = %+v, want uncached size %d", updates1, r1.Spec.Size)
	}
	fs1, err := dlcMgr.Fetch(context.Background(), cat1.Packs[0], nil)
	if err != nil {
		t.Fatalf("Fetch v1: %v", err)
	}
	got1, err := fs.ReadFile(fs1, "level.txt")
	if err != nil || string(got1) != "forest-v1" {
		t.Fatalf("v1 level.txt = %q, %v", got1, err)
	}
	_ = fs1.(io.Closer).Close()

	// Build v2 (serial 2), fetch updated catalog, fetch v2, prune v1.
	if err := os.WriteFile(filepath.Join(root, "level.txt"), []byte("forest-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(&Definition{Version: 1, ID: "forest", Group: "forest", PackVersion: "1.1.0", Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    srv.URL,
		PrivateKey: priv,
	}); err != nil {
		t.Fatalf("Build v2: %v", err)
	}
	cat2, err := dlcMgr.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil || cat2.Serial != 2 {
		t.Fatalf("FetchCatalog v2 = %+v, %v", cat2, err)
	}
	fs2, err := dlcMgr.Fetch(context.Background(), cat2.Packs[0], nil)
	if err != nil {
		t.Fatalf("Fetch v2: %v", err)
	}
	got2, err := fs.ReadFile(fs2, "level.txt")
	if err != nil || string(got2) != "forest-v2" {
		t.Fatalf("v2 level.txt = %q, %v", got2, err)
	}
	_ = fs2.(io.Closer).Close()

	pruned, err := dlcMgr.Prune(cat2)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if len(pruned) != 1 || pruned[0] != "forest@1.0.0" {
		t.Fatalf("pruned = %v, want [forest@1.0.0]", pruned)
	}
}

func TestBuildUsesStoreForPreCompressedMedia(t *testing.T) {
	root := t.TempDir()
	files := map[string]uint16{
		"textures/sky.ktx2": zip.Store,
		"sprites/hero.png":  zip.Store,
		"audio/theme.aac":   zip.Store,
		"audio/sfx.mp3":     zip.Store,
		"models/tree.glb":   zip.Store,
		"levels/map.json":   zip.Deflate,
		"levels/notes.txt":  zip.Deflate,
	}
	for rel := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, bytes.Repeat([]byte("abc123"), 64), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Build(&Definition{Version: 1, ID: "media", PackVersion: "1.0.0", Include: []string{"**"}}, BuildOptions{
		Root:      root,
		OutputDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := os.ReadFile(res.PackPath)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		want, ok := files[f.Name]
		if !ok {
			t.Fatalf("unexpected entry %q", f.Name)
		}
		if f.Method != want {
			t.Errorf("%s: method = %d, want %d", f.Name, f.Method, want)
		}
	}
}

func TestBuildDeltaAndVerifyEndToEnd(t *testing.T) {
	root := t.TempDir()
	// Large pre-compressed media plus small text files.
	bigTex := make([]byte, 64*1024)
	for i := range bigTex {
		bigTex[i] = byte((i*31 + 7) & 0xff)
	}
	if err := os.MkdirAll(filepath.Join(root, "textures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "textures", "ground.ktx2"), bigTex, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "balance.json"), []byte(`{"damage":10}`), 0o644); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	out := t.TempDir()
	var fullV2Hits, deltaHits atomic.Int32
	fileSrv := http.FileServer(http.Dir(out))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "forest-1.1.0.zip"):
			fullV2Hits.Add(1)
		case strings.HasSuffix(r.URL.Path, ".delta.zip"):
			deltaHits.Add(1)
		}
		fileSrv.ServeHTTP(w, r)
	}))
	defer srv.Close()

	r1, err := Build(&Definition{Version: 1, ID: "forest", PackVersion: "1.0.0", Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    srv.URL,
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("Build v1: %v", err)
	}

	// Modify 1 small file, keep the large .ktx2 unchanged.
	if err := os.WriteFile(filepath.Join(root, "balance.json"), []byte(`{"damage":15}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r2, err := Build(&Definition{Version: 1, ID: "forest", PackVersion: "1.1.0", Include: []string{"**"}}, BuildOptions{
		Root:       root,
		OutputDir:  out,
		BaseURL:    srv.URL,
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("Build v2: %v", err)
	}

	dr, err := BuildDelta(r1.PackPath, r2.PackPath, DeltaOptions{
		OutputDir:  out,
		BaseURL:    srv.URL,
		PrivateKey: priv,
	})
	if err != nil {
		t.Fatalf("BuildDelta: %v", err)
	}
	if dr.CopiedFiles != 1 || dr.PutFiles != 1 {
		t.Fatalf("delta counts = copied %d put %d, want 1 and 1", dr.CopiedFiles, dr.PutFiles)
	}
	if dr.Delta.Size >= r2.Spec.Size/10 {
		t.Fatalf("delta size %d not much smaller than full pack %d", dr.Delta.Size, r2.Spec.Size)
	}
	if dr.Catalog == nil || dr.Catalog.Serial != 3 || len(dr.Catalog.Packs[0].Deltas) != 1 {
		t.Fatalf("unexpected updated catalog: %+v", dr.Catalog)
	}
	if err := Verify(dr.CatalogPath, pub); err != nil {
		t.Fatalf("Verify catalog with delta: %v", err)
	}

	// End-to-end client update fetches only the delta patch.
	cache := remote.NewDirPackCache(t.TempDir())
	mgr := remote.NewDLCManager(remote.DLCOptions{
		PublicKey:    pub,
		Cache:        cache,
		CatalogStore: remote.NewMemoryCatalogStore(),
		HTTPClient:   srv.Client(),
	})
	fs1, err := mgr.Fetch(context.Background(), r1.Spec, nil)
	if err != nil {
		t.Fatalf("Fetch v1: %v", err)
	}
	_ = fs1.(io.Closer).Close()

	cat, err := mgr.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	fs2, err := mgr.Fetch(context.Background(), cat.Packs[0], nil)
	if err != nil {
		t.Fatalf("Fetch v2 via delta: %v", err)
	}
	defer fs2.(io.Closer).Close()

	if deltaHits.Load() != 1 || fullV2Hits.Load() != 0 {
		t.Fatalf("deltaHits=%d fullV2Hits=%d, want 1 and 0", deltaHits.Load(), fullV2Hits.Load())
	}
	bal, err := fs.ReadFile(fs2, "balance.json")
	if err != nil || string(bal) != `{"damage":15}` {
		t.Fatalf("balance.json = %q, %v", bal, err)
	}

	// Tampering the delta file must fail Verify.
	dRaw, err := os.ReadFile(dr.DeltaPath)
	if err != nil {
		t.Fatal(err)
	}
	dRaw[len(dRaw)/2] ^= 0xff
	if err := os.WriteFile(dr.DeltaPath, dRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(dr.CatalogPath, pub); err == nil {
		t.Fatal("Verify accepted tampered delta archive")
	}
}
