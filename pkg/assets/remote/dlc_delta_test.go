//go:build !js

package remote_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func makeRawTestZip(t *testing.T, entries []struct {
	name string
	data []byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name:     e.name,
			Method:   zip.Store,
			Modified: time.Unix(0, 0).UTC(),
		})
		if err != nil {
			t.Fatalf("CreateHeader(%s): %v", e.name, err)
		}
		if len(e.data) > 0 {
			if _, err := w.Write(e.data); err != nil {
				t.Fatalf("Write(%s): %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close zip: %v", err)
	}
	return buf.Bytes()
}

func makeCraftedDeltaZip(t *testing.T, manifest map[string]any, rawEntries []struct {
	name string
	data []byte
}) []byte {
	t.Helper()
	mBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal delta manifest: %v", err)
	}
	all := make([]struct {
		name string
		data []byte
	}, 0, len(rawEntries)+1)
	all = append(all, struct {
		name string
		data []byte
	}{name: "delta.json", data: mBytes})
	all = append(all, rawEntries...)
	return makeRawTestZip(t, all)
}

func TestDLCDeltaSecurityLimitsAndValidation(t *testing.T) {
	baseBytes := buildDeterministicTestZip(t, map[string]struct {
		data   []byte
		method uint16
	}{
		"a.txt": {data: bytes.Repeat([]byte("a"), 256), method: zip.Store},
		"b.txt": {data: bytes.Repeat([]byte("b"), 256), method: zip.Store},
	})
	baseSum := sha256.Sum256(baseBytes)
	baseSHA := hex.EncodeToString(baseSum[:])

	targetBytes := buildDeterministicTestZip(t, map[string]struct {
		data   []byte
		method uint16
	}{
		"a.txt": {data: bytes.Repeat([]byte("a"), 256), method: zip.Store},
		"b.txt": {data: bytes.Repeat([]byte("B"), 256), method: zip.Store},
	})
	targetSum := sha256.Sum256(targetBytes)
	targetSHA := hex.EncodeToString(targetSum[:])

	var validDelta bytes.Buffer
	if _, err := remote.BuildPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(targetBytes), int64(len(targetBytes)), &validDelta); err != nil {
		t.Fatalf("BuildPackDelta: %v", err)
	}

	// 1. ZIP slip names rejected by BuildPackDelta, InspectPackDelta, and ApplyPackDelta.
	for _, badName := range []string{"../escape.txt", "/abs.txt", `sub\win.txt`} {
		t.Run("zip_slip_"+badName, func(t *testing.T) {
			badTarget := makeRawTestZip(t, []struct {
				name string
				data []byte
			}{{name: badName, data: []byte("x")}})
			var out bytes.Buffer
			if _, err := remote.BuildPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(badTarget), int64(len(badTarget)), &out); err == nil {
				t.Fatalf("BuildPackDelta accepted unsafe name %q", badName)
			}

			crafted := makeCraftedDeltaZip(t, map[string]any{
				"version":       1,
				"base_sha256":   baseSHA,
				"target_sha256": targetSHA,
				"target_size":   len(targetBytes),
				"entries":       []map[string]string{{"op": "put", "name": badName}},
			}, []struct {
				name string
				data []byte
			}{{name: "entries/" + badName, data: []byte("x")}})
			if _, err := remote.InspectPackDelta(bytes.NewReader(crafted), int64(len(crafted)), remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
				t.Fatalf("InspectPackDelta(%q) = %v, want ErrCorruptPack", badName, err)
			}
			var rebuilt bytes.Buffer
			if err := remote.ApplyPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(crafted), int64(len(crafted)), &rebuilt, remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
				t.Fatalf("ApplyPackDelta(%q) = %v, want ErrCorruptPack", badName, err)
			}
		})
	}

	// 2. Duplicate target entry names rejected across Build, Inspect, and Apply.
	t.Run("duplicate_entries", func(t *testing.T) {
		dupTarget := makeRawTestZip(t, []struct {
			name string
			data []byte
		}{
			{name: "dup.txt", data: []byte("1")},
			{name: "dup.txt", data: []byte("2")},
		})
		var out bytes.Buffer
		if _, err := remote.BuildPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(dupTarget), int64(len(dupTarget)), &out); err == nil {
			t.Fatal("BuildPackDelta accepted duplicate target entry")
		}

		dupManifestDelta := makeCraftedDeltaZip(t, map[string]any{
			"version":       1,
			"base_sha256":   baseSHA,
			"target_sha256": targetSHA,
			"target_size":   len(targetBytes),
			"entries": []map[string]string{
				{"op": "copy", "name": "a.txt"},
				{"op": "copy", "name": "a.txt"},
			},
		}, nil)
		if _, err := remote.InspectPackDelta(bytes.NewReader(dupManifestDelta), int64(len(dupManifestDelta)), remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("InspectPackDelta duplicate op = %v, want ErrCorruptPack", err)
		}
		var rebuilt bytes.Buffer
		if err := remote.ApplyPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(dupManifestDelta), int64(len(dupManifestDelta)), &rebuilt, remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("ApplyPackDelta duplicate op = %v, want ErrCorruptPack", err)
		}

		dupZipDelta := makeCraftedDeltaZip(t, map[string]any{
			"version":       1,
			"base_sha256":   baseSHA,
			"target_sha256": targetSHA,
			"target_size":   len(targetBytes),
			"entries":       []map[string]string{{"op": "put", "name": "b.txt"}},
		}, []struct {
			name string
			data []byte
		}{
			{name: "entries/b.txt", data: []byte("1")},
			{name: "entries/b.txt", data: []byte("2")},
		})
		if _, err := remote.InspectPackDelta(bytes.NewReader(dupZipDelta), int64(len(dupZipDelta)), remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("InspectPackDelta duplicate zip entry = %v, want ErrCorruptPack", err)
		}
	})

	// 3. Unexpected entries outside entries/ rejected.
	t.Run("unexpected_entry_outside_entries_prefix", func(t *testing.T) {
		stray := makeCraftedDeltaZip(t, map[string]any{
			"version":       1,
			"base_sha256":   baseSHA,
			"target_sha256": targetSHA,
			"target_size":   len(targetBytes),
			"entries":       []map[string]string{{"op": "copy", "name": "a.txt"}},
		}, []struct {
			name string
			data []byte
		}{{name: "rogue.txt", data: []byte("nope")}})
		if _, err := remote.InspectPackDelta(bytes.NewReader(stray), int64(len(stray)), remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("InspectPackDelta stray entry = %v, want ErrCorruptPack", err)
		}
		var rebuilt bytes.Buffer
		if err := remote.ApplyPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(stray), int64(len(stray)), &rebuilt, remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("ApplyPackDelta stray entry = %v, want ErrCorruptPack", err)
		}
	})

	// 4. Directory entry claiming non-zero payload rejected with ErrCorruptPack.
	t.Run("directory_with_payload_rejected", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		mBytes, _ := json.Marshal(map[string]any{
			"version":       1,
			"base_sha256":   baseSHA,
			"target_sha256": targetSHA,
			"target_size":   len(targetBytes),
			"entries":       []map[string]string{{"op": "put", "name": "dir/"}},
		})
		mw, _ := zw.Create("delta.json")
		_, _ = mw.Write(mBytes)
		// Craft a raw header for "entries/dir/" with non-zero UncompressedSize64.
		fh := &zip.FileHeader{
			Name:               "entries/dir/",
			Method:             zip.Store,
			CompressedSize64:   4,
			UncompressedSize64: 4,
		}
		dw, _ := zw.CreateRaw(fh)
		_, _ = dw.Write([]byte("boom"))
		_ = zw.Close()

		if _, err := remote.InspectPackDelta(bytes.NewReader(buf.Bytes()), int64(buf.Len()), remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("InspectPackDelta dir payload = %v, want ErrCorruptPack", err)
		}
		var rebuilt bytes.Buffer
		if err := remote.ApplyPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(buf.Bytes()), int64(buf.Len()), &rebuilt, remote.DefaultPackLimits()); !errors.Is(err, remote.ErrCorruptPack) {
			t.Fatalf("ApplyPackDelta dir payload = %v, want ErrCorruptPack", err)
		}
	})

	// 5. PackLimits enforced across MaxEntries, MaxFileBytes, MaxTotalBytes, MaxPackBytes.
	t.Run("pack_limits", func(t *testing.T) {
		limitCases := []struct {
			name   string
			limits remote.PackLimits
			want   error
		}{
			{"MaxEntries", remote.PackLimits{MaxEntries: 1}, remote.ErrCorruptPack},
			{"MaxFileBytes", remote.PackLimits{MaxFileBytes: 128}, remote.ErrPackTooLarge},
			{"MaxTotalBytes", remote.PackLimits{MaxTotalBytes: 300}, remote.ErrPackTooLarge},
			{"MaxPackBytes", remote.PackLimits{MaxPackBytes: int64(len(targetBytes) - 1)}, remote.ErrPackTooLarge},
		}
		for _, tc := range limitCases {
			t.Run(tc.name, func(t *testing.T) {
				var rebuilt bytes.Buffer
				err := remote.ApplyPackDelta(bytes.NewReader(baseBytes), int64(len(baseBytes)), bytes.NewReader(validDelta.Bytes()), int64(validDelta.Len()), &rebuilt, tc.limits)
				if err == nil {
					t.Fatalf("ApplyPackDelta exceeded %s without error", tc.name)
				}
				if tc.name == "MaxEntries" {
					if _, iErr := remote.InspectPackDelta(bytes.NewReader(validDelta.Bytes()), int64(validDelta.Len()), tc.limits); !errors.Is(iErr, remote.ErrCorruptPack) {
						t.Fatalf("InspectPackDelta MaxEntries = %v, want ErrCorruptPack", iErr)
					}
				}
				if tc.name == "MaxPackBytes" && !errors.Is(err, remote.ErrPackTooLarge) {
					t.Fatalf("ApplyPackDelta MaxPackBytes = %v, want ErrPackTooLarge", err)
				}
			})
		}
	})
}

func TestDLCRemoveCleansDeltaPartAndUpdatesMatchesFetchWhenSizeZero(t *testing.T) {
	v1Bytes := buildDeterministicTestZip(t, map[string]struct {
		data   []byte
		method uint16
	}{
		"a.txt": {data: bytes.Repeat([]byte("a"), 1024), method: zip.Store},
		"b.txt": {data: []byte("v1"), method: zip.Deflate},
	})
	v2Bytes := buildDeterministicTestZip(t, map[string]struct {
		data   []byte
		method uint16
	}{
		"a.txt": {data: bytes.Repeat([]byte("a"), 1024), method: zip.Store},
		"b.txt": {data: []byte("v2"), method: zip.Deflate},
	})
	v1Sum := sha256.Sum256(v1Bytes)
	v2Sum := sha256.Sum256(v2Bytes)
	v1SHA := hex.EncodeToString(v1Sum[:])
	v2SHA := hex.EncodeToString(v2Sum[:])

	var deltaBuf bytes.Buffer
	if _, err := remote.BuildPackDelta(bytes.NewReader(v1Bytes), int64(len(v1Bytes)), bytes.NewReader(v2Bytes), int64(len(v2Bytes)), &deltaBuf); err != nil {
		t.Fatal(err)
	}
	deltaSum := sha256.Sum256(deltaBuf.Bytes())
	deltaSHA := hex.EncodeToString(deltaSum[:])

	cache := remote.NewMemoryPackCache()
	w, _ := cache.OpenPartWriter("forest@1.0.0", false)
	_, _ = w.Write(v1Bytes)
	_ = w.Close()
	_ = cache.CommitPart("forest@1.0.0")

	specV2 := remote.PackSpec{
		ID:      "forest",
		URL:     "https://cdn.example.test/forest-2.0.0.zip",
		Version: "2.0.0",
		Size:    0, // unspecified size
		SHA256:  v2SHA,
		Deltas: []remote.PackDelta{{
			BaseVersion: "1.0.0",
			BaseSHA256:  v1SHA,
			URL:         "https://cdn.example.test/forest-1.0.0-to-2.0.0.delta.zip",
			Size:        int64(deltaBuf.Len()),
			SHA256:      deltaSHA,
		}},
	}

	mgr := remote.NewDLCManager(remote.DLCOptions{
		AllowUnsigned: true,
		Cache:         cache,
	})

	// Seed an orphaned delta .part and verify Remove deletes it.
	dKey := specV2.CacheKey() + ".delta." + deltaSHA[:16]
	dw, _ := cache.OpenPartWriter(dKey, false)
	_, _ = dw.Write([]byte("partial-delta"))
	_ = dw.Close()
	if !cache.HasPart(dKey) {
		t.Fatal("expected delta .part to exist")
	}
	if err := mgr.Remove(specV2); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if cache.HasPart(dKey) {
		t.Fatal("Remove left orphaned delta .part in cache")
	}

	// When spec.Size == 0 and a target .part exists, Updates must align with Fetch
	// (no delta selected, PartialBytes reports existing target .part).
	pw, _ := cache.OpenPartWriter(specV2.CacheKey(), false)
	_, _ = pw.Write([]byte("partial-full-pack"))
	_ = pw.Close()

	cat := &remote.Catalog{Version: remote.CatalogVersion, Serial: 1, Packs: []remote.PackSpec{specV2}}
	updates := mgr.Updates(cat)
	if len(updates) != 1 {
		t.Fatalf("Updates len = %d, want 1", len(updates))
	}
	if updates[0].Delta != nil {
		t.Fatalf("Updates selected Delta despite existing target .part: %+v", updates[0].Delta)
	}
	if updates[0].PartialBytes != int64(len("partial-full-pack")) {
		t.Fatalf("Updates PartialBytes = %d, want %d", updates[0].PartialBytes, len("partial-full-pack"))
	}
}
