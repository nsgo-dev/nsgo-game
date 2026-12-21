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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDLCTransientRetriesAndBackoff(t *testing.T) {
	packBytes := buildDeterministicTestZip(t, map[string]struct {
		data   []byte
		method uint16
	}{
		"data/level.txt": {data: bytes.Repeat([]byte("hello-dlc-"), 200)},
	})
	sum := sha256.Sum256(packBytes)
	packSHA := hex.EncodeToString(sum[:])

	t.Run("retries_503_and_429_then_succeeds", func(t *testing.T) {
		for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
			t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
				var calls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					n := calls.Add(1)
					if n <= 2 {
						w.WriteHeader(status)
						return
					}
					http.ServeContent(w, r, "pack.zip", time.Unix(0, 0), bytes.NewReader(packBytes))
				}))
				defer srv.Close()

				mgr := remote.NewDLCManager(remote.DLCOptions{
					AllowUnsigned: true,
					HTTPClient:    srv.Client(),
					Retries:       3,
					RetryBackoff:  5 * time.Millisecond,
				})
				spec := remote.PackSpec{
					ID:      "retry-pack",
					URL:     srv.URL + "/pack.zip",
					Version: "1.0.0",
					Size:    int64(len(packBytes)),
					SHA256:  packSHA,
				}
				fsys, err := mgr.Fetch(context.Background(), spec, nil)
				if err != nil {
					t.Fatalf("Fetch after %d retries failed: %v", status, err)
				}
				_ = fsys.(io.Closer).Close()
				if calls.Load() != 3 {
					t.Fatalf("requests = %d, want 3", calls.Load())
				}
			})
		}
	})

	t.Run("retries_mid_stream_disconnect_and_resumes_range", func(t *testing.T) {
		var calls atomic.Int32
		var sawRange atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			if n == 1 {
				// Advertise full length, write half, then hijack and close abruptly.
				hj, ok := w.(http.Hijacker)
				if !ok {
					http.Error(w, "no hijack", http.StatusInternalServerError)
					return
				}
				conn, rw, err := hj.Hijack()
				if err != nil {
					return
				}
				half := len(packBytes) / 2
				fmt.Fprintf(rw, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", len(packBytes))
				_, _ = rw.Write(packBytes[:half])
				_ = rw.Flush()
				_ = conn.Close()
				return
			}
			if r.Header.Get("Range") != "" {
				sawRange.Store(true)
			}
			http.ServeContent(w, r, "pack.zip", time.Unix(0, 0), bytes.NewReader(packBytes))
		}))
		defer srv.Close()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned: true,
			HTTPClient:    srv.Client(),
			Retries:       2,
			RetryBackoff:  5 * time.Millisecond,
		})
		spec := remote.PackSpec{
			ID:      "resume-retry",
			URL:     srv.URL + "/pack.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  packSHA,
		}
		fsys, err := mgr.Fetch(context.Background(), spec, nil)
		if err != nil {
			t.Fatalf("Fetch after mid-stream drop: %v", err)
		}
		_ = fsys.(io.Closer).Close()
		if calls.Load() != 2 || !sawRange.Load() {
			t.Fatalf("calls=%d sawRange=%v, want 2 and true", calls.Load(), sawRange.Load())
		}
	})

	t.Run("does_not_retry_404_or_hash_mismatch", func(t *testing.T) {
		var notFoundCalls atomic.Int32
		srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			notFoundCalls.Add(1)
			http.NotFound(w, r)
		}))
		defer srv404.Close()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned: true,
			HTTPClient:    srv404.Client(),
			Retries:       3,
			RetryBackoff:  2 * time.Millisecond,
		})
		_, err := mgr.Fetch(context.Background(), remote.PackSpec{
			ID:      "missing",
			URL:     srv404.URL + "/missing.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  packSHA,
		}, nil)
		if err == nil {
			t.Fatal("expected 404 error")
		}
		if notFoundCalls.Load() != 1 {
			t.Fatalf("404 calls = %d, want 1 (must not retry)", notFoundCalls.Load())
		}

		var badHashCalls atomic.Int32
		srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			badHashCalls.Add(1)
			http.ServeContent(w, r, "pack.zip", time.Unix(0, 0), bytes.NewReader(packBytes))
		}))
		defer srvBad.Close()

		mgr2 := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned: true,
			HTTPClient:    srvBad.Client(),
			Retries:       3,
			RetryBackoff:  2 * time.Millisecond,
		})
		_, err = mgr2.Fetch(context.Background(), remote.PackSpec{
			ID:      "bad-hash",
			URL:     srvBad.URL + "/pack.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  strings.Repeat("0", 64),
		}, nil)
		if !errors.Is(err, remote.ErrHashMismatch) {
			t.Fatalf("err = %v, want ErrHashMismatch", err)
		}
		if badHashCalls.Load() != 1 {
			t.Fatalf("hash mismatch calls = %d, want 1 (must not retry)", badHashCalls.Load())
		}
	})

	t.Run("catalog_fetch_retries_503", func(t *testing.T) {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cat := &remote.Catalog{
			Version: remote.CatalogVersion,
			Serial:  1,
			Packs:   []remote.PackSpec{{ID: "p", Version: "1.0.0", SHA256: packSHA}},
		}
		if _, err := remote.SignCatalog(priv, cat); err != nil {
			t.Fatal(err)
		}
		catBytes, err := remote.EncodeCatalog(cat)
		if err != nil {
			t.Fatal(err)
		}

		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(catBytes)
		}))
		defer srv.Close()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			PublicKey:    pub,
			HTTPClient:   srv.Client(),
			Retries:      3,
			RetryBackoff: 5 * time.Millisecond,
		})
		got, err := mgr.FetchCatalog(context.Background(), srv.URL+"/catalog.json")
		if err != nil {
			t.Fatalf("FetchCatalog with retries: %v", err)
		}
		if got.Serial != 1 || calls.Load() != 3 {
			t.Fatalf("serial=%d calls=%d, want 1 and 3", got.Serial, calls.Load())
		}
	})
}

func TestBandwidthThrottlingDLCAndRemote(t *testing.T) {
	// 48 KiB at 160 KiB/s -> theoretical ~300ms (fast in tests, clearly throttled).
	const rate int64 = 160 * 1024
	payload := makePseudoRandomBytes(48*1024, 9)

	t.Run("dlc_throttled_download", func(t *testing.T) {
		packBytes := buildDeterministicTestZip(t, map[string]struct {
			data   []byte
			method uint16
		}{
			"blob.bin": {data: payload, method: zip.Store},
		})
		sum := sha256.Sum256(packBytes)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "pack.zip", time.Unix(0, 0), bytes.NewReader(packBytes))
		}))
		defer srv.Close()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned:  true,
			HTTPClient:     srv.Client(),
			BytesPerSecond: rate,
		})
		start := time.Now()
		fsys, err := mgr.Fetch(context.Background(), remote.PackSpec{
			ID:      "throttled",
			URL:     srv.URL + "/pack.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  hex.EncodeToString(sum[:]),
		}, nil)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Fetch throttled: %v", err)
		}
		_ = fsys.(io.Closer).Close()

		// Expected duration is len(packBytes)/rate (~300ms). Require at least
		// 60% of the theoretical minimum so throughput stays bounded within
		// tolerance while staying resilient to scheduler jitter.
		minExpected := time.Duration(float64(len(packBytes)) / float64(rate) * 0.6 * float64(time.Second))
		if elapsed < minExpected {
			t.Fatalf("throttled DLC download finished too fast: %v (want >= %v for %d bytes at %d B/s)", elapsed, minExpected, len(packBytes), rate)
		}
	})

	t.Run("remote_options_throttled_download", func(t *testing.T) {
		sum := sha256.Sum256(payload)
		shaHex := hex.EncodeToString(sum[:])
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files: []remote.Entry{{
				URI:    "asset:blob.bin",
				Path:   "blob.bin",
				Size:   int64(len(payload)),
				SHA256: shaHex,
			}},
		}
		var mgr *assets.Manager
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = assets.NewManager(cx, remote.With(remote.Options{
				Manifest:       manifest,
				BytesPerSecond: rate,
			}))
			mgr.Group("g").AddBytes("blob", "asset:blob.bin")
			return core.View{}
		})

		start := time.Now()
		done := make(chan error, 1)
		mgr.LoadGroup("g", func(err error) { done <- err })
		err := waitGroupDone(t, app, done)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("LoadGroup throttled: %v", err)
		}
		got, ok := mgr.Bytes("blob")
		if !ok || !bytes.Equal(got, payload) {
			t.Fatal("downloaded payload mismatch")
		}
		minExpected := time.Duration(float64(len(payload)) / float64(rate) * 0.6 * float64(time.Second))
		if elapsed < minExpected {
			t.Fatalf("throttled remote download finished too fast: %v (want >= %v for %d bytes at %d B/s)", elapsed, minExpected, len(payload), rate)
		}
	})
}

type closeNotifyReader struct {
	io.Reader
	onClose func()
}

func (c *closeNotifyReader) Close() error {
	if c.onClose != nil {
		c.onClose()
	}
	return nil
}

func TestCancelDuringRetryBackoffAndSlowThrottle(t *testing.T) {
	packBytes := buildDeterministicTestZip(t, map[string]struct {
		data   []byte
		method uint16
	}{
		"blob.bin": {data: makePseudoRandomBytes(16*1024, 5), method: zip.Store},
	})
	sum := sha256.Sum256(packBytes)
	packSHA := hex.EncodeToString(sum[:])

	t.Run("dlc_cancel_during_retry_after_sleep", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "999999999")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned: true,
			HTTPClient:    srv.Client(),
			Retries:       3,
			RetryBackoff:  5 * time.Second,
		})
		start := time.Now()
		_, err := mgr.Fetch(ctx, remote.PackSpec{
			ID:      "cancel-retry",
			URL:     srv.URL + "/pack.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  packSHA,
		}, nil)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Fetch err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed > time.Second {
			t.Fatalf("Fetch did not abort Retry-After sleep promptly: %v", elapsed)
		}
		if calls.Load() != 1 {
			t.Fatalf("calls = %d, want 1", calls.Load())
		}
	})

	t.Run("catalog_cancel_during_retry_after_sleep", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "999999999")
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned: true,
			HTTPClient:    srv.Client(),
			Retries:       3,
			RetryBackoff:  5 * time.Second,
		})
		start := time.Now()
		_, err := mgr.FetchCatalog(ctx, srv.URL+"/catalog.json")
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("FetchCatalog err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed > time.Second {
			t.Fatalf("FetchCatalog did not abort Retry-After sleep promptly: %v", elapsed)
		}
	})

	t.Run("dlc_cancel_during_slow_throttle", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "pack.zip", time.Unix(0, 0), bytes.NewReader(packBytes))
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()

		mgr := remote.NewDLCManager(remote.DLCOptions{
			AllowUnsigned:  true,
			HTTPClient:     srv.Client(),
			BytesPerSecond: 1024, // 1 KiB/s -> 16 KiB would take ~16s
		})
		start := time.Now()
		_, err := mgr.Fetch(ctx, remote.PackSpec{
			ID:      "cancel-throttle",
			URL:     srv.URL + "/pack.zip",
			Version: "1.0.0",
			Size:    int64(len(packBytes)),
			SHA256:  packSHA,
		}, nil)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Fetch err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed > time.Second {
			t.Fatalf("throttled Fetch did not cancel promptly: %v", elapsed)
		}
	})

	t.Run("remote_cancel_during_slow_throttle", func(t *testing.T) {
		payload := makePseudoRandomBytes(16*1024, 7)
		pSum := sha256.Sum256(payload)
		started := make(chan struct{}, 1)
		closed := make(chan struct{}, 1)

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    "https://cdn.example.test/",
			Files: []remote.Entry{{
				URI:    "asset:slow.bin",
				Path:   "slow.bin",
				Size:   int64(len(payload)),
				SHA256: hex.EncodeToString(pSum[:]),
			}},
		}
		var mgr *assets.Manager
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = assets.NewManager(cx, remote.With(remote.Options{
				Manifest:       manifest,
				BytesPerSecond: 1024, // 1 KiB/s -> 16 KiB would take ~16s
				Fetch: func(_ context.Context, _ string) (io.ReadCloser, int64, error) {
					select {
					case started <- struct{}{}:
					default:
					}
					return &closeNotifyReader{
						Reader: bytes.NewReader(payload),
						onClose: func() {
							select {
							case closed <- struct{}{}:
							default:
							}
						},
					}, int64(len(payload)), nil
				},
			}))
			mgr.Group("slow").AddBytes("blob", "asset:slow.bin")
			return core.View{}
		})

		mgr.LoadGroup("slow", nil)
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("throttled remote fetch did not start")
		}
		start := time.Now()
		mgr.ReleaseGroup("slow")
		select {
		case <-closed:
		case <-time.After(time.Second):
			t.Fatal("throttled remote fetch did not cancel promptly after ReleaseGroup")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("throttled remote cancel took too long: %v", elapsed)
		}
	})
}
