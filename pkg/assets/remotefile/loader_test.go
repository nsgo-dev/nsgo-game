//go:build !js

package remotefile_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remotefile"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func entryFor(uri, path string, data []byte) remotefile.Entry {
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	return remotefile.Entry{URI: uri, Path: remotefile.HashedPath(path, digest), Size: int64(len(data)), SHA256: digest}
}

// A Loader works without an assets.Manager: it fetches, verifies and caches on its own.
func TestLoaderWithoutAManager(t *testing.T) {
	good, bad := []byte("level one"), []byte("level two")
	files := []remotefile.Entry{entryFor("asset:good.bin", "good.bin", good), entryFor("asset:bad.bin", "bad.bin", bad)}
	var urls []string
	l := remotefile.NewLoader(t.Context(), remotefile.Options{
		Manifest: &remotefile.Manifest{Version: remotefile.ManifestVersion, Files: files},
		Base:     "https://cdn.example.com/game/",
		Fetch: func(_ context.Context, url string) (io.ReadCloser, int64, error) {
			urls = append(urls, url)
			body := "level one"
			if strings.Contains(url, "bad") {
				body = "level 2.0"
			}
			return io.NopCloser(strings.NewReader(body)), -1, nil
		},
	})
	if err := l.InitErr(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var last int64
		data, err := l.Fetch(t.Context(), "asset:good.bin", func(n int64) { last = n })
		if err != nil || !bytes.Equal(data, good) || last != int64(len(good)) {
			t.Fatalf("Fetch = %q, %v with %d bytes reported", data, err, last)
		}
	}
	if len(urls) != 1 || urls[0] != "https://cdn.example.com/game/"+files[0].Path {
		t.Fatalf("fetched %q, want the hashed URL once", urls)
	}
	if u := l.Cache().Usage(); u.Files != 1 {
		t.Fatalf("cache holds %d files, want 1", u.Files)
	}
	if _, err := l.Fetch(t.Context(), "asset:bad.bin", nil); !errors.Is(err, remotefile.ErrHashMismatch) {
		t.Fatalf("Fetch of altered content = %v, want ErrHashMismatch", err)
	}
	if _, err := l.Fetch(t.Context(), "asset:none.bin", nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Fetch of an unlisted URI = %v, want fs.ErrNotExist", err)
	}
}

func TestLoaderReportsBadOptions(t *testing.T) {
	//lint:ignore SA1012 a nil context is documented to mean context.Background
	l := remotefile.NewLoader(nil, remotefile.Options{Manifest: &remotefile.Manifest{Version: 99}})
	if l.InitErr() == nil {
		t.Fatal("InitErr = nil for an unknown manifest version")
	}
	if _, err := l.Fetch(t.Context(), "asset:a", nil); !errors.Is(err, l.InitErr()) {
		t.Fatalf("Fetch = %v, want InitErr", err)
	}
}

func TestRemoteAssetsConcurrentDeduplicationAndSelectiveCancel(t *testing.T) {
	payload := []byte("shared-dedup-content-1234567890")
	entry := entryFor("asset:shared.bin", "shared.bin", payload)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var reqCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			_, _ = w.Write(payload)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	manifest := &remotefile.Manifest{
		Version: remotefile.ManifestVersion,
		Base:    srv.URL + "/",
		Files:   []remotefile.Entry{entry},
	}
	cache := remotefile.NewDirCache(t.TempDir())

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, remote.With(remote.Options{
			Manifest: manifest,
			Cache:    cache,
		}))
		mgr.Group("gCancel").AddBytes("shared", entry.URI)
		mgr.Group("gKeep").AddBytes("shared", entry.URI)
		return core.View{}
	})

	keepDone := make(chan error, 1)
	mgr.LoadGroup("gCancel", nil)
	mgr.LoadGroup("gKeep", func(err error) { keepDone <- err })

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for HTTP request to start")
	}
	loader := mgr.RemoteLoader().(*remotefile.Loader)
	// The request starts as soon as the first group's load joins; wait until the second has joined too, or releasing gCancel would leave the fetch with no waiters, cancel it, and make gKeep start a second, legitimate request.
	deadline := time.Now().Add(3 * time.Second)
	for remotefile.Waiters(loader, entry.SHA256) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for both groups to join the fetch: %d waiting", remotefile.Waiters(loader, entry.SHA256))
		}
		time.Sleep(time.Millisecond)
	}

	// Cancel gCancel while gKeep is still waiting: gKeep MUST still succeed without restarting the request.
	mgr.ReleaseGroup("gCancel")
	close(release)

	deadline = time.Now().Add(5 * time.Second)
	for done := false; !done; {
		app.Advance(16 * time.Millisecond)
		select {
		case err := <-keepDone:
			if err != nil {
				t.Fatalf("gKeep failed after sibling group cancelled: %v", err)
			}
			done = true
		default:
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for gKeep")
			}
			time.Sleep(time.Millisecond)
		}
	}
	if b, ok := mgr.Group("gKeep").Bytes("shared"); !ok || !bytes.Equal(b, payload) {
		t.Fatalf("gKeep bytes mismatch: ok=%v got=%q", ok, b)
	}
	if got := reqCount.Load(); got != 1 {
		t.Fatalf("expected exactly 1 deduplicated HTTP request, got %d", got)
	}
}
