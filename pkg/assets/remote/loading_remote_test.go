//go:build !js

package remote_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestRemoteStreamingBytesAdvanceProgress verifies that remote assets with
// manifest sizes automatically report BytesTotal/BytesLoaded and advance
// monotonically while streaming.
func TestRemoteStreamingBytesAdvanceProgress(t *testing.T) {
	payload := make([]byte, 128*1024)
	for i := range payload {
		payload[i] = byte(i)
	}
	entry := makeRemoteEntry("asset:music/theme.m4a", "music/theme.m4a", payload)
	manifest := &remote.Manifest{
		Version: remote.ManifestVersion,
		Base:    "https://cdn.example.com/game/",
		Files:   []remote.Entry{entry},
	}

	midGate := make(chan struct{})
	firstChunkSent := make(chan struct{})
	fetchFn := func(ctx context.Context, _ string) (io.ReadCloser, int64, error) {
		pr, pw := io.Pipe()
		go func() {
			defer pw.Close()
			half := len(payload) / 2
			_, _ = pw.Write(payload[:half])
			close(firstChunkSent)
			select {
			case <-midGate:
				_, _ = pw.Write(payload[half:])
			case <-ctx.Done():
				_ = pw.CloseWithError(ctx.Err())
			}
		}()
		return pr, int64(len(payload)), nil
	}

	var group *assets.Group
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, remote.With(remote.Options{
			Manifest: manifest,
			Fetch:    fetchFn,
		}))
		group = mgr.Group("audio").AddBytes("theme", entry.URI)
		mgr.LoadGroup("audio", nil)
		return core.View{}
	})

	<-firstChunkSent
	app.WaitUntil(time.Second, func() bool { return group.BytesLoaded() > 0 })
	midBytes := group.BytesLoaded()
	midProg := group.Progress()
	if group.BytesTotal() != int64(len(payload)) {
		t.Fatalf("BytesTotal() = %d, want %d", group.BytesTotal(), len(payload))
	}
	if midBytes <= 0 || midBytes >= int64(len(payload)) || !(midProg > 0) || !(midProg < 1) {
		t.Fatalf("mid-stream progress = %v (%d/%d), want strictly between 0 and 1", midProg, midBytes, len(payload))
	}

	close(midGate)
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if group.BytesLoaded() != int64(len(payload)) || group.Progress() != 1 {
		t.Fatalf("final = %v (%d/%d), want 1.0 full", group.Progress(), group.BytesLoaded(), group.BytesTotal())
	}
}

// TestRemote503RetriesWithDefaultGroupRetryPolicy verifies that HTTP 503
// responses from remote.With retry automatically through assets.Group's
// per-item retry loop when remote.Options.Retries is 0, and that HTTP 404
// classifies as not-found in LoadingScreen without retrying.
func TestRemote503RetriesWithDefaultGroupRetryPolicy(t *testing.T) {
	t.Run("503 retries", func(t *testing.T) {
		payload := []byte("cdn-recovered")
		entry := makeRemoteEntry("asset:cdn.bin", "cdn.bin", payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) <= 2 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files:   []remote.Entry{entry},
		}

		var group *assets.Group
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				remote.With(remote.Options{Manifest: manifest}),
			)
			group = mgr.Group("cdn").AddBytes("cdn", entry.URI)
			mgr.LoadGroup("cdn", nil)
			return core.View{}
		})

		app.WaitUntil(2*time.Second, func() bool { return group.Done() })
		if got := hits.Load(); got != 3 {
			t.Fatalf("HTTP hits = %d, want 3", got)
		}
	})

	t.Run("404 does not retry and renders ErrorNotFound", func(t *testing.T) {
		payload := []byte("missing")
		entry := makeRemoteEntry("asset:missing.bin", "missing.bin", payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files:   []remote.Entry{entry},
		}

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				remote.With(remote.Options{Manifest: manifest}),
			)
			mgr.Group("cdn").AddBytes("missing", entry.URI)
			return assets.LoadingScreen{
				Manager: mgr,
				Group:   "cdn",
				TestID:  "loading",
			}
		})

		app.WaitFor("text:"+assets.DefaultLoadingText().ErrorNotFound, time.Second)
		if got := hits.Load(); got != 1 {
			t.Fatalf("HTTP hits for 404 = %d, want 1", got)
		}
	})

	t.Run("429 retries and recovers", func(t *testing.T) {
		payload := []byte("rate-limit-recovered")
		entry := makeRemoteEntry("asset:rate.bin", "rate.bin", payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				http.Error(w, "slow down", http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files:   []remote.Entry{entry},
		}

		var group *assets.Group
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				remote.With(remote.Options{Manifest: manifest}),
			)
			group = mgr.Group("cdn").AddBytes("rate", entry.URI)
			mgr.LoadGroup("cdn", nil)
			return core.View{}
		})

		app.WaitUntil(2*time.Second, func() bool { return group.Done() })
		if got := hits.Load(); got != 2 {
			t.Fatalf("HTTP hits for 429 = %d, want 2", got)
		}
	})

	t.Run("403 does not retry", func(t *testing.T) {
		payload := []byte("forbidden")
		entry := makeRemoteEntry("asset:forbidden.bin", "forbidden.bin", payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.Error(w, "forbidden", http.StatusForbidden)
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files:   []remote.Entry{entry},
		}

		var done atomic.Bool
		var loadErr error
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				remote.With(remote.Options{Manifest: manifest}),
			)
			mgr.Group("cdn").AddBytes("forbidden", entry.URI)
			mgr.LoadGroup("cdn", func(err error) {
				loadErr = err
				done.Store(true)
			})
			return core.View{}
		})

		app.WaitUntil(2*time.Second, func() bool { return done.Load() })
		if loadErr == nil {
			t.Fatal("expected error for HTTP 403, got nil")
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("HTTP hits for 403 = %d, want 1", got)
		}
	})

	t.Run("hash mismatch does not retry through group retry loop", func(t *testing.T) {
		payload := []byte("expected-payload")
		tampered := []byte("tampered-payload") // same length as payload
		entry := makeRemoteEntry("asset:tampered.bin", "tampered.bin", payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = w.Write(tampered)
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files:   []remote.Entry{entry},
		}

		var done atomic.Bool
		var loadErr error
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				remote.With(remote.Options{Manifest: manifest}),
			)
			mgr.Group("cdn").AddBytes("tampered", entry.URI)
			mgr.LoadGroup("cdn", func(err error) {
				loadErr = err
				done.Store(true)
			})
			return core.View{}
		})

		app.WaitUntil(2*time.Second, func() bool { return done.Load() })
		if loadErr == nil {
			t.Fatal("expected hash mismatch error, got nil")
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("HTTP hits for hash mismatch = %d, want 1", got)
		}
	})

	t.Run("size mismatch does not retry through group retry loop", func(t *testing.T) {
		payload := []byte("expected-payload")
		entry := makeRemoteEntry("asset:wrongsize.bin", "wrongsize.bin", payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = w.Write([]byte("short"))
		}))
		defer srv.Close()

		manifest := &remote.Manifest{
			Version: remote.ManifestVersion,
			Base:    srv.URL + "/",
			Files:   []remote.Entry{entry},
		}

		var done atomic.Bool
		var loadErr error
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithRetry(2, 5*time.Millisecond),
				remote.With(remote.Options{Manifest: manifest}),
			)
			mgr.Group("cdn").AddBytes("wrongsize", entry.URI)
			mgr.LoadGroup("cdn", func(err error) {
				loadErr = err
				done.Store(true)
			})
			return core.View{}
		})

		app.WaitUntil(2*time.Second, func() bool { return done.Load() })
		if loadErr == nil {
			t.Fatal("expected size mismatch error, got nil")
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("HTTP hits for size mismatch = %d, want 1", got)
		}
	})
}
