//go:build !js

package remote_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remotefile"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// The names moved to pkg/assets/remotefile stay the same types and values here, so errors.Is, type assertions and conversions keep working across both packages.
func TestMovedNamesAreTheSameTypesAndValues(t *testing.T) {
	for _, e := range []struct{ here, there error }{
		{remote.ErrHashMismatch, remotefile.ErrHashMismatch},
		{remote.ErrSizeMismatch, remotefile.ErrSizeMismatch},
		{remote.ErrInvalidSignature, remotefile.ErrInvalidSignature},
		{remote.ErrManifestRollback, remotefile.ErrManifestRollback},
	} {
		if !errors.Is(fmt.Errorf("wrapped: %w", e.there), e.here) || !errors.Is(fmt.Errorf("wrapped: %w", e.here), e.there) {
			t.Errorf("%v is not the same error in both packages", e.here)
		}
	}

	var cache remotefile.Cache = remote.NewMemoryCache()
	if _, ok := cache.(*remote.MemoryCache); !ok {
		t.Errorf("a *remotefile.MemoryCache is not a *remote.MemoryCache: %T", cache)
	}
	cache = remote.NewDirCache(t.TempDir())
	if _, ok := cache.(*remote.DirCache); !ok {
		t.Errorf("a *remotefile.DirCache is not a *remote.DirCache: %T", cache)
	}
	var store remote.ManifestStore = remotefile.NewMemoryManifestStore()
	if _, ok := store.(*remote.MemoryManifestStore); !ok {
		t.Errorf("a *remotefile.MemoryManifestStore is not a *remote.MemoryManifestStore: %T", store)
	}
}

// With attaches a remotefile.Loader, whose errors match this package's and whose cache CacheOf returns.
func TestWithAttachesARemotefileLoader(t *testing.T) {
	cache := remote.NewMemoryCache()
	entry := makeRemoteEntry("asset:a.bin", "a.bin", []byte("expected"))
	var mgr *assets.Manager
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, remote.With(remote.Options{
			Manifest: &remote.Manifest{Version: remote.ManifestVersion, Base: "https://cdn.example.com/", Files: []remote.Entry{entry}},
			Cache:    cache,
			Fetch: func(context.Context, string) (io.ReadCloser, int64, error) {
				return io.NopCloser(strings.NewReader("tampered")), -1, nil
			},
		}))
		return core.View{}
	})
	loader, ok := mgr.RemoteLoader().(*remotefile.Loader)
	if !ok {
		t.Fatalf("RemoteLoader() = %T, want *remotefile.Loader", mgr.RemoteLoader())
	}
	if remote.CacheOf(mgr) != remote.Cache(cache) {
		t.Fatal("CacheOf did not return the configured cache")
	}
	if _, err := loader.Fetch(t.Context(), entry.URI, nil); !errors.Is(err, remote.ErrHashMismatch) {
		t.Fatalf("Fetch of altered content = %v, want remote.ErrHashMismatch", err)
	}
}
