//go:build !js

package remote_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func signedCatalogBytes(t *testing.T, priv ed25519.PrivateKey, cat *remote.Catalog) []byte {
	t.Helper()
	if priv != nil {
		if _, err := remote.SignCatalog(priv, cat); err != nil {
			t.Fatalf("SignCatalog: %v", err)
		}
	}
	b, err := remote.EncodeCatalog(cat)
	if err != nil {
		t.Fatalf("EncodeCatalog: %v", err)
	}
	return b
}

func TestDLCCatalogFetchTamperAndRollbackProtection(t *testing.T) {
	pub, priv := newTestKeyPair(t)
	_, otherPriv := newTestKeyPair(t)

	packV1 := buildTestZip(t, map[string][]byte{"levels/forest.txt": []byte("forest v1")})
	packV2 := buildTestZip(t, map[string][]byte{"levels/forest.txt": []byte("forest v2")})
	shaV1 := sha256Hex(packV1)
	shaV2 := sha256Hex(packV2)

	var (
		mu          sync.RWMutex
		catalogBody []byte
		statusCode  = http.StatusOK
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			mu.RLock()
			code := statusCode
			body := append([]byte(nil), catalogBody...)
			mu.RUnlock()
			w.WriteHeader(code)
			_, _ = w.Write(body)
		case "/forest-1.0.0.zip":
			serveRangeBytes(packV1, nil)(w, r)
		case "/forest-2.0.0.zip":
			serveRangeBytes(packV2, nil)(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	setCatalog := func(body []byte, code int) {
		mu.Lock()
		catalogBody = body
		statusCode = code
		mu.Unlock()
	}

	catV1 := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  1,
		Packs: []remote.PackSpec{{
			ID:       "forest",
			Group:    "forest",
			URL:      srv.URL + "/forest-1.0.0.zip",
			Version:  "1.0.0",
			MinBuild: 10,
			MaxBuild: 20,
			Size:     int64(len(packV1)),
			SHA256:   shaV1,
			// Intentionally no per-pack Signature: covered by Catalog.Signature.
		}},
	}
	catV1Bytes := signedCatalogBytes(t, priv, catV1)

	catV2 := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  2,
		Packs: []remote.PackSpec{{
			ID:       "forest",
			Group:    "forest",
			URL:      srv.URL + "/forest-2.0.0.zip",
			Version:  "2.0.0",
			MinBuild: 10,
			MaxBuild: 20,
			Size:     int64(len(packV2)),
			SHA256:   shaV2,
		}},
	}
	catV2Bytes := signedCatalogBytes(t, priv, catV2)

	// Use NSGo core.Storage as the default CatalogStore backing.
	app := nsgotest.Start(t, func(*core.Scope) core.Node { return core.View{} })
	storage := app.Storage()

	cache := remote.NewDirPackCache(t.TempDir())
	dlc := remote.NewDLCManager(remote.DLCOptions{
		AppBuild:   15,
		PublicKey:  pub,
		Cache:      cache,
		Storage:    storage,
		HTTPClient: srv.Client(),
	})

	// 1. Tampered catalog (bad signature / wrong key / altered field) is refused.
	wrongKeyBytes := signedCatalogBytes(t, otherPriv, &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  1,
		Packs:   catV1.Packs,
	})
	setCatalog(wrongKeyBytes, http.StatusOK)
	if _, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("wrong-key catalog err = %v, want ErrInvalidSignature", err)
	}

	tamperedBytes := bytes.Replace(catV1Bytes, []byte(`"group": "forest"`), []byte(`"group": "evil!!"`), 1)
	if bytes.Equal(tamperedBytes, catV1Bytes) {
		t.Fatal("failed to construct tampered catalog")
	}
	setCatalog(tamperedBytes, http.StatusOK)
	if _, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("tampered catalog err = %v, want ErrInvalidSignature", err)
	}

	// Unsigned catalog is refused without AllowUnsigned.
	unsignedBytes := signedCatalogBytes(t, nil, &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  1,
		Packs:   catV1.Packs,
	})
	setCatalog(unsignedBytes, http.StatusOK)
	if _, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("unsigned catalog err = %v, want ErrInvalidSignature", err)
	}

	// 2. Valid catalog serial 1 is accepted and saved to core.Storage.
	setCatalog(catV1Bytes, http.StatusOK)
	got1, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil {
		t.Fatalf("FetchCatalog v1: %v", err)
	}
	if got1.Serial != 1 || len(got1.Packs) != 1 || got1.Packs[0].Version != "1.0.0" {
		t.Fatalf("unexpected v1 catalog: %+v", got1)
	}
	if _, ok := storage.GetItem(remote.DefaultCatalogStorageKey); !ok {
		t.Fatal("expected catalog to be persisted in core.Storage")
	}

	// Pack from the verified catalog can be fetched without a redundant per-pack signature.
	fs1, err := dlc.Fetch(context.Background(), got1.Packs[0], nil)
	if err != nil {
		t.Fatalf("Fetch pack from signed catalog: %v", err)
	}
	content, err := fs.ReadFile(fs1, "levels/forest.txt")
	if err != nil || string(content) != "forest v1" {
		t.Fatalf("read mounted pack = %q, %v", content, err)
	}
	_ = fs1.(io.Closer).Close()

	// Tampering a pack field locally before Fetch must fail closed.
	alteredSpec := got1.Packs[0]
	alteredSpec.Group = "hijacked"
	if _, err := dlc.Fetch(context.Background(), alteredSpec, nil); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("Fetch tampered catalog pack = %v, want ErrInvalidSignature", err)
	}

	// 3. Upgrade to serial 2 succeeds, and re-fetching serial 2 (equal serial) succeeds.
	setCatalog(catV2Bytes, http.StatusOK)
	got2, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil || got2.Serial != 2 {
		t.Fatalf("FetchCatalog v2 = %+v, %v", got2, err)
	}
	got2Again, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil || got2Again.Serial != 2 {
		t.Fatalf("FetchCatalog equal serial 2 = %+v, %v", got2Again, err)
	}

	// 4. Serving older signed catalog (serial 1 < 2) or a different catalog with
	// the same serial (serial 2 equivocation) is refused with ErrCatalogRollback.
	setCatalog(catV1Bytes, http.StatusOK)
	if _, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrCatalogRollback) {
		t.Fatalf("rollback FetchCatalog err = %v, want ErrCatalogRollback", err)
	}
	catV2Equiv := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  2,
		Packs:   catV1.Packs,
	}
	catV2EquivBytes := signedCatalogBytes(t, priv, catV2Equiv)
	setCatalog(catV2EquivBytes, http.StatusOK)
	if _, err := dlc.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrCatalogRollback) {
		t.Fatalf("same-serial equivocation FetchCatalog err = %v, want ErrCatalogRollback", err)
	}

	// 5. A fresh DLCManager backed by the same core.Storage still enforces serial >= 2
	// and refuses both lower serials and same-serial equivocation.
	freshDLC := remote.NewDLCManager(remote.DLCOptions{
		AppBuild:   15,
		PublicKey:  pub,
		Cache:      cache,
		Storage:    storage,
		HTTPClient: srv.Client(),
	})
	setCatalog(catV1Bytes, http.StatusOK)
	if _, err := freshDLC.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrCatalogRollback) {
		t.Fatalf("fresh manager rollback err = %v, want ErrCatalogRollback", err)
	}
	setCatalog(catV2EquivBytes, http.StatusOK)
	if _, err := freshDLC.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); !errors.Is(err, remote.ErrCatalogRollback) {
		t.Fatalf("fresh manager same-serial equivocation err = %v, want ErrCatalogRollback", err)
	}

	// 6. HTTP 500 error status must not silently return the cached catalog.
	setCatalog([]byte("internal error"), http.StatusInternalServerError)
	if _, err := freshDLC.FetchCatalog(context.Background(), srv.URL+"/catalog.json"); err == nil {
		t.Fatal("expected HTTP 500 error, got nil")
	}
}

func TestDLCCatalogOfflineStartFromCache(t *testing.T) {
	pub, priv := newTestKeyPair(t)
	packBytes := buildTestZip(t, map[string][]byte{"story.txt": []byte("offline chapter")})
	sha := sha256Hex(packBytes)

	var catBytes []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(catBytes)
		case "/chapter-1.0.0.zip":
			serveRangeBytes(packBytes, nil)(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	cat := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  4,
		Packs: []remote.PackSpec{{
			ID:      "chapter",
			URL:     srv.URL + "/chapter-1.0.0.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  sha,
		}},
	}
	catBytes = signedCatalogBytes(t, priv, cat)

	cacheDir := t.TempDir()
	catalogFile := filepath.Join(t.TempDir(), "state", "catalog.json")

	// Launch 1 (online): fetch catalog and pack.
	launch1 := remote.NewDLCManager(remote.DLCOptions{
		PublicKey:    pub,
		Cache:        remote.NewDirPackCache(cacheDir),
		CatalogStore: remote.NewFileCatalogStore(catalogFile),
		HTTPClient:   srv.Client(),
	})
	fetched, err := launch1.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
	if err != nil {
		t.Fatalf("online FetchCatalog: %v", err)
	}
	packFS, err := launch1.Fetch(context.Background(), fetched.Packs[0], nil)
	if err != nil {
		t.Fatalf("online Fetch pack: %v", err)
	}
	_ = packFS.(io.Closer).Close()

	// Go offline by closing the server.
	catalogURL := srv.URL + "/catalog.json"
	srv.Close()

	// Launch 2 (offline): fresh DLCManager starts from verified cached catalog and cached pack.
	launch2 := remote.NewDLCManager(remote.DLCOptions{
		PublicKey:    pub,
		Cache:        remote.NewDirPackCache(cacheDir),
		CatalogStore: remote.NewFileCatalogStore(catalogFile),
		HTTPClient:   srv.Client(),
	})
	offlineCat, err := launch2.FetchCatalog(context.Background(), catalogURL)
	if err != nil {
		t.Fatalf("offline FetchCatalog: %v", err)
	}
	if offlineCat.Serial != 4 || len(offlineCat.Packs) != 1 {
		t.Fatalf("unexpected offline catalog: %+v", offlineCat)
	}
	cachedCat, err := launch2.CachedCatalog()
	if err != nil || cachedCat.Serial != 4 {
		t.Fatalf("CachedCatalog = %+v, %v", cachedCat, err)
	}
	offlineFS, err := launch2.Fetch(context.Background(), offlineCat.Packs[0], nil)
	if err != nil {
		t.Fatalf("offline Fetch pack: %v", err)
	}
	got, err := fs.ReadFile(offlineFS, "story.txt")
	if err != nil || string(got) != "offline chapter" {
		t.Fatalf("offline pack read = %q, %v", got, err)
	}
	_ = offlineFS.(io.Closer).Close()

	// Tampering the cached catalog on disk must fail closed offline.
	diskData, err := os.ReadFile(catalogFile)
	if err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(diskData, []byte(`"serial": 4`), []byte(`"serial": 99`), 1)
	if err := os.WriteFile(catalogFile, tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	launch3 := remote.NewDLCManager(remote.DLCOptions{
		PublicKey:    pub,
		Cache:        remote.NewDirPackCache(cacheDir),
		CatalogStore: remote.NewFileCatalogStore(catalogFile),
		HTTPClient:   srv.Client(),
	})
	if _, err := launch3.FetchCatalog(context.Background(), catalogURL); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("tampered offline FetchCatalog = %v, want ErrInvalidSignature", err)
	}
	if _, err := launch3.CachedCatalog(); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("tampered CachedCatalog = %v, want ErrInvalidSignature", err)
	}

	// Empty cache offline returns the network error rather than nil.
	emptyLaunch := remote.NewDLCManager(remote.DLCOptions{
		PublicKey:    pub,
		CatalogStore: remote.NewMemoryCatalogStore(),
		HTTPClient:   srv.Client(),
	})
	if _, err := emptyLaunch.FetchCatalog(context.Background(), catalogURL); err == nil {
		t.Fatal("expected error when offline with empty catalog store")
	}
}

func TestDLCCatalogUpdatesAndDownloadSizes(t *testing.T) {
	pub, priv := newTestKeyPair(t)
	cachedZip := buildTestZip(t, map[string][]byte{"a.txt": bytes.Repeat([]byte("a"), 512)})
	partialZip := buildTestZip(t, map[string][]byte{"b.txt": randomBytes(t, 4096)})
	freshZip := buildTestZip(t, map[string][]byte{"c.txt": randomBytes(t, 2048)})
	futureZip := buildTestZip(t, map[string][]byte{"d.txt": []byte("future")})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cached.zip":
			serveRangeBytes(cachedZip, nil)(w, r)
		case "/partial.zip":
			serveRangeBytes(partialZip, nil)(w, r)
		case "/fresh.zip":
			serveRangeBytes(freshZip, nil)(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cachedSHA, cachedSig := remote.SignPack(priv, cachedZip)
	partialSHA, partialSig := remote.SignPack(priv, partialZip)
	freshSHA, freshSig := remote.SignPack(priv, freshZip)
	futureSHA, futureSig := remote.SignPack(priv, futureZip)

	cat := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  1,
		Packs: []remote.PackSpec{
			{ID: "cached", URL: srv.URL + "/cached.zip", Version: "1.0.0", Size: int64(len(cachedZip)), SHA256: cachedSHA, Signature: cachedSig},
			{ID: "partial", URL: srv.URL + "/partial.zip", Version: "1.0.0", Size: int64(len(partialZip)), SHA256: partialSHA, Signature: partialSig},
			{ID: "fresh", URL: srv.URL + "/fresh.zip", Version: "1.0.0", Size: int64(len(freshZip)), SHA256: freshSHA, Signature: freshSig},
			{ID: "future", URL: srv.URL + "/future.zip", Version: "1.0.0", MinBuild: 99, Size: int64(len(futureZip)), SHA256: futureSHA, Signature: futureSig},
		},
	}

	cacheDir := t.TempDir()
	cache := remote.NewDirPackCache(cacheDir)
	dlc := remote.NewDLCManager(remote.DLCOptions{
		AppBuild:   10,
		PublicKey:  pub,
		Cache:      cache,
		HTTPClient: srv.Client(),
	})

	// Download "cached" pack completely.
	fsCached, err := dlc.Fetch(context.Background(), cat.Packs[0], nil)
	if err != nil {
		t.Fatalf("Fetch cached: %v", err)
	}
	_ = fsCached.(io.Closer).Close()

	// Seed a resumable partial download of 1000 bytes for "partial".
	const partialSeed int64 = 1000
	pw, err := cache.OpenPartWriter(cat.Packs[1].CacheKey(), false)
	if err != nil {
		t.Fatalf("OpenPartWriter: %v", err)
	}
	if _, err := pw.Write(partialZip[:partialSeed]); err != nil {
		t.Fatalf("write partial: %v", err)
	}
	_ = pw.Close()

	updates := dlc.Updates(cat)
	if len(updates) != 3 {
		t.Fatalf("len(Updates) = %d, want 3 (incompatible future pack skipped): %+v", len(updates), updates)
	}

	// cached
	if updates[0].Spec.ID != "cached" || !updates[0].Cached || updates[0].DownloadBytes != 0 || updates[0].PartialBytes != 0 {
		t.Fatalf("updates[0] = %+v, want cached with 0 download bytes", updates[0])
	}
	// partial
	wantRemaining := int64(len(partialZip)) - partialSeed
	if updates[1].Spec.ID != "partial" || updates[1].Cached || updates[1].PartialBytes != partialSeed || updates[1].DownloadBytes != wantRemaining {
		t.Fatalf("updates[1] = %+v, want partial=%d remaining=%d", updates[1], partialSeed, wantRemaining)
	}
	// fresh
	if updates[2].Spec.ID != "fresh" || updates[2].Cached || updates[2].PartialBytes != 0 || updates[2].DownloadBytes != int64(len(freshZip)) {
		t.Fatalf("updates[2] = %+v, want fresh remaining=%d", updates[2], len(freshZip))
	}

	// Corrupting a cached file causes Updates to report it as needing download again.
	packPath := filepath.Join(cacheDir, cat.Packs[0].CacheKey()+".pack")
	b, err := os.ReadFile(packPath)
	if err != nil {
		t.Fatal(err)
	}
	b[0] ^= 0xff
	if err := os.WriteFile(packPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	afterCorrupt := dlc.Updates(cat)
	if afterCorrupt[0].Cached || afterCorrupt[0].DownloadBytes != int64(len(cachedZip)) {
		t.Fatalf("after corrupting cached pack, updates[0] = %+v, want Cached=false DownloadBytes=%d", afterCorrupt[0], len(cachedZip))
	}

	// An oversized .part file (> spec.Size) is ignored so DownloadBytes is full size.
	overW, err := cache.OpenPartWriter(cat.Packs[2].CacheKey(), false)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = overW.Write(make([]byte, len(freshZip)+100))
	_ = overW.Close()
	afterOversized := dlc.Updates(cat)
	if afterOversized[2].PartialBytes != 0 || afterOversized[2].DownloadBytes != int64(len(freshZip)) {
		t.Fatalf("oversized part updates[2] = %+v, want PartialBytes=0 DownloadBytes=%d", afterOversized[2], len(freshZip))
	}
}

func TestDLCCatalogPruneSkipsMountedPack(t *testing.T) {
	runPruneTest := func(t *testing.T, newCache func(t *testing.T) remote.PackCache) {
		t.Helper()
		forestV1 := buildTestZip(t, map[string][]byte{"map.txt": []byte("forest v1")})
		forestV2 := buildTestZip(t, map[string][]byte{"map.txt": []byte("forest v2")})
		desertV1 := buildTestZip(t, map[string][]byte{"map.txt": []byte("desert v1")})

		var reqCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqCount.Add(1)
			switch r.URL.Path {
			case "/forest-1.0.0.zip":
				serveRangeBytes(forestV1, nil)(w, r)
			case "/forest-2.0.0.zip":
				serveRangeBytes(forestV2, nil)(w, r)
			case "/desert-1.0.0.zip":
				serveRangeBytes(desertV1, nil)(w, r)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		specForestV1 := remote.PackSpec{ID: "forest", URL: srv.URL + "/forest-1.0.0.zip", Version: "1.0.0", Size: int64(len(forestV1)), SHA256: sha256Hex(forestV1)}
		specForestV2 := remote.PackSpec{ID: "forest", URL: srv.URL + "/forest-2.0.0.zip", Version: "2.0.0", Size: int64(len(forestV2)), SHA256: sha256Hex(forestV2)}
		specDesertV1 := remote.PackSpec{ID: "desert", URL: srv.URL + "/desert-1.0.0.zip", Version: "1.0.0", Size: int64(len(desertV1)), SHA256: sha256Hex(desertV1)}

		cache := newCache(t)
		dlc := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned: true,
			Cache:         cache,
			HTTPClient:    srv.Client(),
		})

		// Keep forest@1.0.0 mounted; close desert@1.0.0 and forest@2.0.0.
		mountedForestV1, err := dlc.Fetch(context.Background(), specForestV1, nil)
		if err != nil {
			t.Fatalf("Fetch forest v1: %v", err)
		}
		fsDesert, err := dlc.Fetch(context.Background(), specDesertV1, nil)
		if err != nil {
			t.Fatalf("Fetch desert v1: %v", err)
		}
		_ = fsDesert.(io.Closer).Close()
		fsForestV2, err := dlc.Fetch(context.Background(), specForestV2, nil)
		if err != nil {
			t.Fatalf("Fetch forest v2: %v", err)
		}
		_ = fsForestV2.(io.Closer).Close()

		// Prune(nil) refuses without deleting anything.
		if _, err := dlc.Prune(nil); err == nil {
			t.Fatal("Prune(nil) succeeded, want error")
		}

		// New catalog only lists forest@2.0.0.
		catV2 := &remote.Catalog{
			Version: remote.CatalogVersion,
			Serial:  2,
			Packs:   []remote.PackSpec{specForestV2},
		}
		pruned, err := dlc.Prune(catV2)
		if err != nil {
			t.Fatalf("Prune: %v", err)
		}
		if !reflect.DeepEqual(pruned, []string{"desert@1.0.0"}) {
			t.Fatalf("pruned = %v, want [desert@1.0.0]", pruned)
		}

		// Mounted forest@1.0.0 was skipped and remains readable and present in cache.
		keys, err := cache.Keys()
		if err != nil {
			t.Fatalf("Keys after Prune: %v", err)
		}
		if !reflect.DeepEqual(keys, []string{"forest@1.0.0", "forest@2.0.0"}) {
			t.Fatalf("Keys while mounted = %v, want [forest@1.0.0 forest@2.0.0]", keys)
		}
		got, err := fs.ReadFile(mountedForestV1, "map.txt")
		if err != nil || string(got) != "forest v1" {
			t.Fatalf("read mounted forest v1 after Prune = %q, %v", got, err)
		}

		// Releasing the last mount deletes the deferred superseded pack automatically.
		if err := mountedForestV1.(io.Closer).Close(); err != nil {
			t.Fatalf("Close mounted forest v1: %v", err)
		}
		keys, err = cache.Keys()
		if err != nil {
			t.Fatalf("Keys after Close: %v", err)
		}
		if !reflect.DeepEqual(keys, []string{"forest@2.0.0"}) {
			t.Fatalf("Keys after unmount = %v, want [forest@2.0.0]", keys)
		}
	}

	t.Run("DirPackCache", func(t *testing.T) {
		runPruneTest(t, func(t *testing.T) remote.PackCache {
			return remote.NewDirPackCache(t.TempDir())
		})
	})
	t.Run("MemoryPackCache", func(t *testing.T) {
		runPruneTest(t, func(*testing.T) remote.PackCache {
			return remote.NewMemoryPackCache()
		})
	})
}

func TestDLCCatalogConcurrentFetchAndPruneUnsafeKey(t *testing.T) {
	packBytes := buildTestZip(t, map[string][]byte{"level.txt": []byte("unsafe-key-pack")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveRangeBytes(packBytes, nil)(w, r)
	}))
	defer srv.Close()

	spec := remote.PackSpec{
		ID:      "dlc/chapter 1",
		URL:     srv.URL + "/chapter.zip",
		Version: "1.0.0",
		Size:    int64(len(packBytes)),
		SHA256:  sha256Hex(packBytes),
	}
	emptyCat := &remote.Catalog{Version: remote.CatalogVersion, Serial: 1}
	dlc := remote.NewDLCManager(remote.DLCOptions{
		AllowUnsigned: true,
		Cache:         remote.NewDirPackCache(t.TempDir()),
		HTTPClient:    srv.Client(),
	})

	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 8 {
				f, err := dlc.Fetch(context.Background(), spec, nil)
				if err != nil {
					errCh <- err
					return
				}
				if data, err := fs.ReadFile(f, "level.txt"); err != nil || string(data) != "unsafe-key-pack" {
					_ = f.(io.Closer).Close()
					errCh <- errors.New("unexpected mounted pack contents")
					return
				}
				if err := f.(io.Closer).Close(); err != nil {
					errCh <- err
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 8 {
				if _, err := dlc.Prune(emptyCat); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Fetch/Prune error: %v", err)
	}
}
