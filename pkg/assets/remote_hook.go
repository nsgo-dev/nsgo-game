package assets

import (
	"context"
	"reflect"

	"github.com/nsgo-dev/nsgo/core"
)

// RemoteLoader resolves, fetches, pins, and caches remote asset URIs for a
// Manager. Most games attach one via pkg/assets/remote's With option rather
// than implementing RemoteLoader directly.
type RemoteLoader interface {
	// InitErr returns any configuration error detected when constructing the
	// loader (such as an invalid manifest or base URL), or nil.
	InitErr() error
	// Has reports whether uri is managed by this remote loader.
	Has(uri string) bool
	// Entry returns the expected byte size and pin key (such as a SHA-256
	// digest) for uri, if uri is managed by this remote loader.
	Entry(uri string) (size int64, pinKey string, ok bool)
	// ResolveImageURI picks the remote URI and pin key for img at display
	// pixel ratio, checking density-selected variants when img.Scales is set.
	ResolveImageURI(img core.ImageSource, ratio float32) (uri string, pinKey string, ok bool)
	// Fetch retrieves verified bytes for uri. When onProgress is non-nil, it
	// receives monotonically increasing downloaded byte counts during transfer.
	Fetch(ctx context.Context, uri string, onProgress func(loaded int64)) ([]byte, error)
	// RetriesConfigured reports whether the loader already performs its own
	// per-URI retries so Group does not double-retry transient failures.
	RetriesConfigured() bool
	// Pin increments the eviction-protection pin count for pinKey.
	Pin(pinKey string)
	// Unpin decrements the eviction-protection pin count for pinKey.
	Unpin(pinKey string)
	// Flush persists any buffered cache metadata when the Manager is disposed.
	Flush()
}

// WithRemoteLoader attaches a RemoteLoader to a Manager. Most games should
// import github.com/nsgo-dev/nsgo-game/pkg/assets/remote and pass
// remote.With(remote.Options{...}) instead.
func WithRemoteLoader(loader RemoteLoader) Option {
	return func(m *Manager) {
		if m == nil {
			return
		}
		if loader == nil {
			m.remote = nil
			return
		}
		if v := reflect.ValueOf(loader); v.Kind() == reflect.Pointer && v.IsNil() {
			m.remote = nil
			return
		}
		m.remote = loader
	}
}

// RemoteLoader returns the RemoteLoader attached to m, or nil if none is
// configured.
func (m *Manager) RemoteLoader() RemoteLoader {
	if m == nil {
		return nil
	}
	return m.remote
}

func (m *Manager) resolveRemoteImageURI(img core.ImageSource, ratio float32) (uri string, pinKey string, ok bool) {
	if m == nil || m.remote == nil {
		return "", "", false
	}
	return m.remote.ResolveImageURI(img, ratio)
}
