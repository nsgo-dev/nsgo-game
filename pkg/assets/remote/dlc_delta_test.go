package remote_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
)

func buildDeterministicTestZip(t *testing.T, entries map[string]struct {
	data   []byte
	method uint16
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for k := range entries {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, name := range names {
		e := entries[name]
		method := e.method
		if method == 0 {
			method = zip.Deflate
		}
		h := &zip.FileHeader{
			Name:     name,
			Method:   method,
			Modified: time.Unix(0, 0).UTC(),
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatalf("CreateHeader(%s): %v", name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("Write(%s): %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close zip: %v", err)
	}
	return buf.Bytes()
}

func makePseudoRandomBytes(size int, seed byte) []byte {
	out := make([]byte, size)
	x := uint32(seed) + 1
	for i := range out {
		x = x*1664525 + 1013904223
		out[i] = byte(x >> 24)
	}
	return out
}

func TestDLCDeltaPatchEndToEndAndFallback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// Build a multi-file pack with large pre-compressed blobs and small text files.
	bigTex := makePseudoRandomBytes(64*1024, 1)
	bigAudio := makePseudoRandomBytes(64*1024, 2)
	bigModel := makePseudoRandomBytes(64*1024, 3)

	v1Files := map[string]struct {
		data   []byte
		method uint16
	}{
		"textures/forest.ktx2": {data: bigTex, method: zip.Store},
		"audio/theme.aac":      {data: bigAudio, method: zip.Store},
		"models/tree.glb":      {data: bigModel, method: zip.Store},
		"levels/balance.json":  {data: []byte(`{"hp":100}`), method: zip.Deflate},
		"levels/obsolete.txt":  {data: []byte("remove me"), method: zip.Deflate},
	}
	v2Files := map[string]struct {
		data   []byte
		method uint16
	}{
		"textures/forest.ktx2": {data: bigTex, method: zip.Store},
		"audio/theme.aac":      {data: bigAudio, method: zip.Store},
		"models/tree.glb":      {data: bigModel, method: zip.Store},
		"levels/balance.json":  {data: []byte(`{"hp":125,"patch":2}`), method: zip.Deflate},
		"levels/added.txt":     {data: []byte("new quest"), method: zip.Deflate},
	}

	v1Bytes := buildDeterministicTestZip(t, v1Files)
	v2Bytes := buildDeterministicTestZip(t, v2Files)
	v1Sum := sha256.Sum256(v1Bytes)
	v2Sum := sha256.Sum256(v2Bytes)
	v1SHA := hex.EncodeToString(v1Sum[:])
	v2SHA := hex.EncodeToString(v2Sum[:])

	var deltaBuf1, deltaBuf2 bytes.Buffer
	stats1, err := remote.BuildPackDelta(bytes.NewReader(v1Bytes), int64(len(v1Bytes)), bytes.NewReader(v2Bytes), int64(len(v2Bytes)), &deltaBuf1)
	if err != nil {
		t.Fatalf("BuildPackDelta: %v", err)
	}
	if _, err := remote.BuildPackDelta(bytes.NewReader(v1Bytes), int64(len(v1Bytes)), bytes.NewReader(v2Bytes), int64(len(v2Bytes)), &deltaBuf2); err != nil {
		t.Fatalf("second BuildPackDelta: %v", err)
	}
	if !bytes.Equal(deltaBuf1.Bytes(), deltaBuf2.Bytes()) {
		t.Fatal("BuildPackDelta is not deterministic")
	}
	deltaBytes := deltaBuf1.Bytes()
	if stats1.CopiedFiles != 3 || stats1.PutFiles != 2 {
		t.Fatalf("delta stats = copied %d put %d, want 3 and 2", stats1.CopiedFiles, stats1.PutFiles)
	}
	if len(deltaBytes) >= len(v2Bytes)/10 {
		t.Fatalf("delta size %d is too large compared to full pack %d", len(deltaBytes), len(v2Bytes))
	}
	deltaSum := sha256.Sum256(deltaBytes)
	deltaSHA := hex.EncodeToString(deltaSum[:])

	// Direct ApplyPackDelta produces byte-identical v2 archive.
	var directRebuilt bytes.Buffer
	if err := remote.ApplyPackDelta(bytes.NewReader(v1Bytes), int64(len(v1Bytes)), bytes.NewReader(deltaBytes), int64(len(deltaBytes)), &directRebuilt, remote.DefaultPackLimits()); err != nil {
		t.Fatalf("ApplyPackDelta: %v", err)
	}
	if !bytes.Equal(directRebuilt.Bytes(), v2Bytes) {
		t.Fatal("ApplyPackDelta did not produce byte-identical target archive")
	}

	var v1Hits, v2FullHits, deltaHits atomic.Int32
	var deltaMode atomic.Int32 // 0=ok, 1=404, 2=corrupt
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/forest-1.0.0.zip":
			v1Hits.Add(1)
			http.ServeContent(w, r, "forest-1.0.0.zip", time.Unix(0, 0), bytes.NewReader(v1Bytes))
		case "/forest-2.0.0.zip":
			v2FullHits.Add(1)
			http.ServeContent(w, r, "forest-2.0.0.zip", time.Unix(0, 0), bytes.NewReader(v2Bytes))
		case "/forest-1.0.0-to-2.0.0.delta.zip":
			deltaHits.Add(1)
			switch deltaMode.Load() {
			case 1:
				http.NotFound(w, r)
			case 2:
				bad := slices.Clone(deltaBytes)
				bad[len(bad)/2] ^= 0xff
				http.ServeContent(w, r, "delta.zip", time.Unix(0, 0), bytes.NewReader(bad))
			default:
				http.ServeContent(w, r, "delta.zip", time.Unix(0, 0), bytes.NewReader(deltaBytes))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, v1Sig := remote.SignPack(priv, v1Bytes)
	_, v2Sig := remote.SignPack(priv, v2Bytes)
	specV1 := remote.PackSpec{
		ID:        "forest",
		URL:       srv.URL + "/forest-1.0.0.zip",
		Version:   "1.0.0",
		Size:      int64(len(v1Bytes)),
		SHA256:    v1SHA,
		Signature: v1Sig,
	}
	specV2 := remote.PackSpec{
		ID:        "forest",
		URL:       srv.URL + "/forest-2.0.0.zip",
		Version:   "2.0.0",
		Size:      int64(len(v2Bytes)),
		SHA256:    v2SHA,
		Signature: v2Sig,
		Deltas: []remote.PackDelta{{
			BaseVersion: "1.0.0",
			BaseSHA256:  v1SHA,
			URL:         srv.URL + "/forest-1.0.0-to-2.0.0.delta.zip",
			Size:        int64(len(deltaBytes)),
			SHA256:      deltaSHA,
		}},
	}

	// Signed catalog covers PackDelta fields; tampering must fail VerifyCatalog.
	cat2 := &remote.Catalog{Version: remote.CatalogVersion, Serial: 2, Packs: []remote.PackSpec{specV2}}
	if _, err := remote.SignCatalog(priv, cat2); err != nil {
		t.Fatalf("SignCatalog: %v", err)
	}
	if err := remote.VerifyCatalog(pub, cat2); err != nil {
		t.Fatalf("VerifyCatalog with delta: %v", err)
	}
	tamperedCat := &remote.Catalog{
		Version:   cat2.Version,
		Serial:    cat2.Serial,
		Signature: cat2.Signature,
		Packs:     []remote.PackSpec{specV2},
	}
	tamperedCat.Packs[0].Deltas = slices.Clone(specV2.Deltas)
	tamperedCat.Packs[0].Deltas[0].URL = srv.URL + "/evil.delta.zip"
	if err := remote.VerifyCatalog(pub, tamperedCat); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("VerifyCatalog accepted tampered delta URL: %v", err)
	}

	t.Run("downloads_only_delta_and_reconstructs_byte_identical_pack", func(t *testing.T) {
		v1Hits.Store(0)
		v2FullHits.Store(0)
		deltaHits.Store(0)
		deltaMode.Store(0)

		cache := remote.NewDirPackCache(t.TempDir())
		mgr := remote.NewDLCManager(remote.DLCOptions{
			PublicKey:  pub,
			Cache:      cache,
			HTTPClient: srv.Client(),
		})
		fs1, err := mgr.Fetch(context.Background(), specV1, nil)
		if err != nil {
			t.Fatalf("Fetch v1: %v", err)
		}
		_ = fs1.(io.Closer).Close()

		// Updates() reports the delta size instead of the full pack size.
		updates := mgr.Updates(cat2)
		if len(updates) != 1 || updates[0].Cached || updates[0].Delta == nil || updates[0].DownloadBytes != int64(len(deltaBytes)) {
			t.Fatalf("Updates(cat2) = %+v, want Delta with DownloadBytes=%d", updates, len(deltaBytes))
		}

		fs2, err := mgr.Fetch(context.Background(), specV2, nil)
		if err != nil {
			t.Fatalf("Fetch v2 via delta: %v", err)
		}
		defer fs2.(io.Closer).Close()

		if deltaHits.Load() != 1 || v2FullHits.Load() != 0 {
			t.Fatalf("hits: delta=%d full=%d, want delta=1 full=0", deltaHits.Load(), v2FullHits.Load())
		}

		// Verify committed cache file is byte-identical to v2Bytes.
		r, sz, err := cache.Open(specV2.CacheKey())
		if err != nil {
			t.Fatalf("cache.Open v2: %v", err)
		}
		gotArchive := make([]byte, sz)
		if _, err := r.ReadAt(gotArchive, 0); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("ReadAt v2: %v", err)
		}
		_ = r.(io.Closer).Close()
		if !bytes.Equal(gotArchive, v2Bytes) {
			t.Fatal("cached reconstructed v2 pack is not byte-identical to target")
		}

		bal, err := fs.ReadFile(fs2, "levels/balance.json")
		if err != nil || string(bal) != `{"hp":125,"patch":2}` {
			t.Fatalf("balance.json = %q, %v", bal, err)
		}
		added, err := fs.ReadFile(fs2, "levels/added.txt")
		if err != nil || string(added) != "new quest" {
			t.Fatalf("added.txt = %q, %v", added, err)
		}
		if _, err := fs.ReadFile(fs2, "levels/obsolete.txt"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("obsolete.txt err = %v, want ErrNotExist", err)
		}
	})

	t.Run("fallback_when_base_missing", func(t *testing.T) {
		v2FullHits.Store(0)
		deltaHits.Store(0)
		deltaMode.Store(0)

		mgr := remote.NewDLCManager(remote.DLCOptions{
			PublicKey:  pub,
			Cache:      remote.NewMemoryPackCache(),
			HTTPClient: srv.Client(),
		})
		fs2, err := mgr.Fetch(context.Background(), specV2, nil)
		if err != nil {
			t.Fatalf("Fetch v2 without base: %v", err)
		}
		_ = fs2.(io.Closer).Close()
		if deltaHits.Load() != 0 || v2FullHits.Load() != 1 {
			t.Fatalf("hits: delta=%d full=%d, want delta=0 full=1", deltaHits.Load(), v2FullHits.Load())
		}
	})

	t.Run("fallback_when_base_corrupted", func(t *testing.T) {
		v2FullHits.Store(0)
		deltaHits.Store(0)
		deltaMode.Store(0)

		cache := remote.NewMemoryPackCache()
		w, _ := cache.OpenPartWriter(specV1.CacheKey(), false)
		corrupt := slices.Clone(v1Bytes)
		corrupt[len(corrupt)/2] ^= 0xff
		_, _ = w.Write(corrupt)
		_ = w.Close()
		_ = cache.CommitPart(specV1.CacheKey())

		mgr := remote.NewDLCManager(remote.DLCOptions{
			PublicKey:  pub,
			Cache:      cache,
			HTTPClient: srv.Client(),
		})
		fs2, err := mgr.Fetch(context.Background(), specV2, nil)
		if err != nil {
			t.Fatalf("Fetch v2 with corrupt base: %v", err)
		}
		_ = fs2.(io.Closer).Close()
		if deltaHits.Load() != 0 || v2FullHits.Load() != 1 {
			t.Fatalf("hits: delta=%d full=%d, want delta=0 full=1", deltaHits.Load(), v2FullHits.Load())
		}
	})

	t.Run("fallback_when_delta_404_or_corrupt", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			mode int32
		}{
			{"delta_404", 1},
			{"delta_corrupt", 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v2FullHits.Store(0)
				deltaHits.Store(0)
				deltaMode.Store(tc.mode)

				cache := remote.NewDirPackCache(filepath.Join(t.TempDir(), "packs"))
				mgr := remote.NewDLCManager(remote.DLCOptions{
					PublicKey:  pub,
					Cache:      cache,
					HTTPClient: srv.Client(),
				})
				fs1, err := mgr.Fetch(context.Background(), specV1, nil)
				if err != nil {
					t.Fatalf("Fetch v1: %v", err)
				}
				_ = fs1.(io.Closer).Close()

				fs2, err := mgr.Fetch(context.Background(), specV2, nil)
				if err != nil {
					t.Fatalf("Fetch v2 fallback (%s): %v", tc.name, err)
				}
				_ = fs2.(io.Closer).Close()
				if deltaHits.Load() != 1 || v2FullHits.Load() != 1 {
					t.Fatalf("hits: delta=%d full=%d, want delta=1 full=1", deltaHits.Load(), v2FullHits.Load())
				}
			})
		}
	})
}
