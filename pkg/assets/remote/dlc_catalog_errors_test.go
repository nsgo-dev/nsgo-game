package remote_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func testSHA(label string) string {
	sum := sha256.Sum256([]byte(label))
	return hex.EncodeToString(sum[:])
}

func TestParseCatalogRoundTripAndDeterminism(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cat := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  7,
		Packs: []remote.PackSpec{
			{
				ID:       "zebra",
				Group:    "grp-z",
				URL:      "https://cdn.example.test/packs/zebra-1.0.0.zip?a=1&b=2",
				Version:  "1.0.0",
				MinBuild: 10,
				MaxBuild: 25,
				Size:     2048,
				SHA256:   testSHA("zebra"),
			},
			{
				ID:      "alpha",
				URL:     "https://cdn.example.test/packs/alpha-2.1.0.zip",
				Version: "2.1.0",
				Size:    4096,
				SHA256:  testSHA("alpha"),
			},
		},
	}
	sig, err := remote.SignCatalog(priv, cat)
	if err != nil {
		t.Fatalf("SignCatalog: %v", err)
	}
	if sig == "" || cat.Signature != sig {
		t.Fatalf("unexpected signature: %q vs %q", sig, cat.Signature)
	}
	canonical, err := cat.CanonicalBytes()
	if err != nil {
		t.Fatalf("CanonicalBytes: %v", err)
	}
	if bytes.Contains(canonical, []byte(`\u0026`)) {
		t.Fatalf("CanonicalBytes escaped HTML ampersand: %s", canonical)
	}
	if !bytes.Contains(canonical, []byte(`?a=1&b=2`)) {
		t.Fatalf("CanonicalBytes lost URL query: %s", canonical)
	}

	encoded1, err := remote.EncodeCatalog(cat)
	if err != nil {
		t.Fatalf("EncodeCatalog: %v", err)
	}
	parsed1, err := remote.ParseCatalog(encoded1)
	if err != nil {
		t.Fatalf("ParseCatalog: %v", err)
	}
	if err := remote.VerifyCatalog(pub, parsed1); err != nil {
		t.Fatalf("VerifyCatalog after round-trip: %v", err)
	}
	if len(parsed1.Packs) != 2 || parsed1.Packs[0].ID != "alpha" || parsed1.Packs[1].ID != "zebra" {
		t.Fatalf("expected sorted packs [alpha zebra], got %+v", parsed1.Packs)
	}
	encoded2, err := remote.EncodeCatalog(parsed1)
	if err != nil {
		t.Fatalf("second EncodeCatalog: %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", encoded1, encoded2)
	}
	parsed2, err := remote.ParseCatalog(encoded2)
	if err != nil {
		t.Fatalf("second ParseCatalog: %v", err)
	}
	if !reflect.DeepEqual(parsed1, parsed2) {
		t.Fatalf("round-trip values differ: %+v vs %+v", parsed1, parsed2)
	}

	// Empty catalog round-trips with "packs": [] instead of null.
	empty := &remote.Catalog{Version: remote.CatalogVersion, Serial: 1}
	emptyBytes, err := remote.EncodeCatalog(empty)
	if err != nil {
		t.Fatalf("EncodeCatalog empty: %v", err)
	}
	if !bytes.Contains(emptyBytes, []byte(`"packs": []`)) {
		t.Fatalf("empty catalog did not encode empty array: %s", emptyBytes)
	}
	parsedEmpty, err := remote.ParseCatalog(emptyBytes)
	if err != nil {
		t.Fatalf("ParseCatalog empty: %v", err)
	}
	emptyBytes2, err := remote.EncodeCatalog(parsedEmpty)
	if err != nil {
		t.Fatalf("re-encode empty: %v", err)
	}
	if !bytes.Equal(emptyBytes, emptyBytes2) {
		t.Fatalf("empty round-trip changed bytes")
	}
}

func TestParseCatalogRefusesInvalidAndReportsLoadErr(t *testing.T) {
	validSHA := testSHA("pack")
	cases := []struct {
		name string
		json string
		line int
	}{
		{"empty", "  \n", 0},
		{"unknown top-level field", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [],\n  \"unknown\": true\n}", 5},
		{"unknown pack field", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [\n    {\"id\": \"a\", \"sha256\": \"" + validSHA + "\", \"sha265\": \"x\"}\n  ]\n}", 5},
		{"duplicate top-level key", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"serial\": 2,\n  \"packs\": []\n}", 4},
		{"duplicate case-folded key", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"signature\": \"a\",\n  \"Signature\": \"b\",\n  \"packs\": []\n}", 5},
		{"trailing data", "{\"version\": 1, \"serial\": 1, \"packs\": []}\n{\"version\": 1}\n", 2},
		{"unsupported version", "{\n  \"version\": 2,\n  \"serial\": 1,\n  \"packs\": []\n}", 2},
		{"zero serial", "{\n  \"version\": 1,\n  \"serial\": 0,\n  \"packs\": []\n}", 3},
		{"duplicate pack id", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [\n    {\"id\": \"a\", \"sha256\": \"" + validSHA + "\"},\n    {\"id\": \"a\", \"sha256\": \"" + validSHA + "\"}\n  ]\n}", 6},
		{"bad build range", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [\n    {\"id\": \"a\", \"min_build\": 10, \"max_build\": 5, \"sha256\": \"" + validSHA + "\"}\n  ]\n}", 5},
		{"negative size", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [\n    {\"id\": \"a\", \"size\": -1, \"sha256\": \"" + validSHA + "\"}\n  ]\n}", 5},
		{"bad sha256", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [\n    {\"id\": \"a\", \"sha256\": \"not-hex\"}\n  ]\n}", 5},
		{"bad catalog signature", "{\n  \"version\": 1,\n  \"serial\": 1,\n  \"packs\": [],\n  \"signature\": \"%%%\"\n}", 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := remote.ParseCatalog([]byte(tc.json))
			loaderrtest.Expect(t, loaderr.WithFile(err, "catalog.json"), "catalog.json", tc.line)
		})
	}
}

func TestVerifyCatalogSignatureScope(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	base := remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  3,
		Packs: []remote.PackSpec{{
			ID:       "chapter-2",
			Group:    "levels",
			URL:      "https://cdn.example.test/packs/chapter-2-1.0.0.zip",
			Version:  "1.0.0",
			MinBuild: 10,
			MaxBuild: 20,
			Size:     1234,
			SHA256:   testSHA("chapter-2"),
		}},
	}
	if _, err := remote.SignCatalog(priv, &base); err != nil {
		t.Fatalf("SignCatalog: %v", err)
	}
	if err := remote.VerifyCatalog(pub, &base); err != nil {
		t.Fatalf("VerifyCatalog valid: %v", err)
	}
	if err := remote.VerifyCatalog(otherPub, &base); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("VerifyCatalog wrong key = %v, want ErrInvalidSignature", err)
	}

	clone := func() remote.Catalog {
		c := base
		c.Packs = append([]remote.PackSpec(nil), base.Packs...)
		return c
	}

	mutations := []struct {
		name   string
		mutate func(*remote.Catalog)
	}{
		{"serial", func(c *remote.Catalog) { c.Serial = 4 }},
		{"pack id", func(c *remote.Catalog) { c.Packs[0].ID = "chapter-3" }},
		{"pack group", func(c *remote.Catalog) { c.Packs[0].Group = "other-group" }},
		{"pack url", func(c *remote.Catalog) { c.Packs[0].URL = "https://evil.example.test/pack.zip" }},
		{"pack version", func(c *remote.Catalog) { c.Packs[0].Version = "1.0.1" }},
		{"pack min_build", func(c *remote.Catalog) { c.Packs[0].MinBuild = 1 }},
		{"pack max_build", func(c *remote.Catalog) { c.Packs[0].MaxBuild = 99 }},
		{"pack size", func(c *remote.Catalog) { c.Packs[0].Size = 9999 }},
		{"pack sha256", func(c *remote.Catalog) { c.Packs[0].SHA256 = testSHA("other") }},
		{"extra pack", func(c *remote.Catalog) {
			c.Packs = append(c.Packs, remote.PackSpec{ID: "extra", Version: "1.0.0", SHA256: testSHA("extra")})
		}},
		{"removed pack", func(c *remote.Catalog) { c.Packs = []remote.PackSpec{} }},
		{"missing signature", func(c *remote.Catalog) { c.Signature = "" }},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			c := clone()
			tc.mutate(&c)
			if err := remote.VerifyCatalog(pub, &c); !errors.Is(err, remote.ErrInvalidSignature) {
				t.Fatalf("VerifyCatalog after mutating %s = %v, want ErrInvalidSignature", tc.name, err)
			}
		})
	}
}

func TestPackCacheKeys(t *testing.T) {
	testCache := func(t *testing.T, cache remote.PackCache) {
		t.Helper()
		keys, err := cache.Keys()
		if err != nil {
			t.Fatalf("initial Keys: %v", err)
		}
		if len(keys) != 0 {
			t.Fatalf("initial Keys = %v, want empty", keys)
		}

		// Partial-only entry must not appear in Keys.
		pw, err := cache.OpenPartWriter("in-progress@1.0.0", false)
		if err != nil {
			t.Fatalf("OpenPartWriter: %v", err)
		}
		_, _ = pw.Write([]byte("partial"))
		_ = pw.Close()

		keys, err = cache.Keys()
		if err != nil || len(keys) != 0 {
			t.Fatalf("Keys with only .part = %v, %v; want empty", keys, err)
		}

		for _, k := range []string{"zeta@2.0.0", "alpha@1.0.0", "forest@1.2.0"} {
			w, err := cache.OpenPartWriter(k, false)
			if err != nil {
				t.Fatalf("OpenPartWriter(%s): %v", k, err)
			}
			_, _ = w.Write([]byte("pack-" + k))
			_ = w.Close()
			if err := cache.CommitPart(k); err != nil {
				t.Fatalf("CommitPart(%s): %v", k, err)
			}
		}

		keys, err = cache.Keys()
		if err != nil {
			t.Fatalf("Keys: %v", err)
		}
		want := []string{"alpha@1.0.0", "forest@1.2.0", "zeta@2.0.0"}
		if !reflect.DeepEqual(keys, want) {
			t.Fatalf("Keys = %v, want %v", keys, want)
		}

		if err := cache.Remove("forest@1.2.0"); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		keys, err = cache.Keys()
		if err != nil {
			t.Fatalf("Keys after Remove: %v", err)
		}
		wantAfter := []string{"alpha@1.0.0", "zeta@2.0.0"}
		if !reflect.DeepEqual(keys, wantAfter) {
			t.Fatalf("Keys after Remove = %v, want %v", keys, wantAfter)
		}
	}

	t.Run("MemoryPackCache", func(t *testing.T) {
		testCache(t, remote.NewMemoryPackCache())
	})
	t.Run("DirPackCache", func(t *testing.T) {
		// Pass a non-existent subdirectory to confirm Keys handles lazy dir creation.
		dir := filepath.Join(t.TempDir(), "nested-cache")
		cache := remote.NewDirPackCache(dir)
		testCache(t, cache)
		// Stray non-.pack files, dotfiles/traversal-like names, and subdirectories must be ignored by Keys.
		for _, stray := range []string{"readme.txt", "..pack", ".hidden.pack", "a..b.pack"} {
			if err := os.WriteFile(filepath.Join(dir, stray), []byte("hi"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Join(dir, "subdir.pack"), 0o755); err != nil {
			t.Fatal(err)
		}
		keys, err := cache.Keys()
		if err != nil {
			t.Fatalf("Keys with stray entries: %v", err)
		}
		want := []string{"alpha@1.0.0", "zeta@2.0.0"}
		if !reflect.DeepEqual(keys, want) {
			t.Fatalf("Keys with stray entries = %v, want %v", keys, want)
		}
	})
}
