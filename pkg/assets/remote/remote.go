package remote

import (
	"crypto/ed25519"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/assets/remotefile"
	"github.com/nsgo-dev/nsgo/core"
)

// With configures an assets.Manager to load any asset URI listed in opts.Manifest from a remote origin by its content-hashed URL, verifying exact size and SHA-256 and storing verified files in opts.Cache. URIs not present in opts.Manifest continue to load from the Manager's local source (WithReadAsset, WithFS, or packaged app resources).
func With(opts Options) assets.Option {
	return func(m *assets.Manager) {
		assets.WithRemoteLoader(remotefile.NewLoader(m.Context(), opts))(m)
	}
}

// CacheOf returns the Cache configured on m via With, or nil if no remote origin is configured on m. Callers can read Usage() for a settings screen.
func CacheOf(m *assets.Manager) Cache {
	if m == nil {
		return nil
	}
	if l, ok := m.RemoteLoader().(*remotefile.Loader); ok {
		return l.Cache()
	}
	return nil
}

var _ assets.RemoteLoader = (*remotefile.Loader)(nil)

// The loader, its manifest and its caches live in pkg/assets/remotefile, which a program can use without pkg/assets. The names below are the same types, values and functions.

const (
	// DefaultRetryBackoff is remotefile.DefaultRetryBackoff.
	DefaultRetryBackoff = remotefile.DefaultRetryBackoff
	// DefaultCacheQuota is remotefile.DefaultCacheQuota.
	DefaultCacheQuota = remotefile.DefaultCacheQuota
	// ManifestVersion is remotefile.ManifestVersion.
	ManifestVersion = remotefile.ManifestVersion
	// ManifestFile is remotefile.ManifestFile.
	ManifestFile = remotefile.ManifestFile
	// DefaultManifestStorageKey is remotefile.DefaultManifestStorageKey.
	DefaultManifestStorageKey = remotefile.DefaultManifestStorageKey
)

// ErrManifestRollback is remotefile.ErrManifestRollback.
var ErrManifestRollback = remotefile.ErrManifestRollback

type (
	// Options is remotefile.Options.
	Options = remotefile.Options
	// Manifest is remotefile.Manifest.
	Manifest = remotefile.Manifest
	// Entry is remotefile.Entry.
	Entry = remotefile.Entry
	// ManifestStore is remotefile.ManifestStore.
	ManifestStore = remotefile.ManifestStore
	// MemoryManifestStore is remotefile.MemoryManifestStore.
	MemoryManifestStore = remotefile.MemoryManifestStore
	// FileManifestStore is remotefile.FileManifestStore.
	FileManifestStore = remotefile.FileManifestStore
	// Cache is remotefile.Cache.
	Cache = remotefile.Cache
	// CacheUsage is remotefile.CacheUsage.
	CacheUsage = remotefile.CacheUsage
	// DirCache is remotefile.DirCache.
	DirCache = remotefile.DirCache
	// MemoryCache is remotefile.MemoryCache.
	MemoryCache = remotefile.MemoryCache
)

// NewDirCache is remotefile.NewDirCache.
func NewDirCache(dir string, quota ...int64) *DirCache { return remotefile.NewDirCache(dir, quota...) }

// NewMemoryCache is remotefile.NewMemoryCache.
func NewMemoryCache(quota ...int64) *MemoryCache { return remotefile.NewMemoryCache(quota...) }

// ParseManifest is remotefile.ParseManifest.
func ParseManifest(data []byte) (*Manifest, error) { return remotefile.ParseManifest(data) }

// EncodeManifest is remotefile.EncodeManifest.
func EncodeManifest(m *Manifest) ([]byte, error) { return remotefile.EncodeManifest(m) }

// HashedPath is remotefile.HashedPath.
func HashedPath(relPath, sha256Hex string) string { return remotefile.HashedPath(relPath, sha256Hex) }

// URL is remotefile.URL.
func URL(base, relPath string) (string, error) { return remotefile.URL(base, relPath) }

// SignManifest is remotefile.SignManifest.
func SignManifest(priv ed25519.PrivateKey, m *Manifest) (string, error) {
	return remotefile.SignManifest(priv, m)
}

// VerifyManifest is remotefile.VerifyManifest.
func VerifyManifest(pub ed25519.PublicKey, m *Manifest) error {
	return remotefile.VerifyManifest(pub, m)
}

// AcceptManifest is remotefile.AcceptManifest.
func AcceptManifest(m *Manifest, pub ed25519.PublicKey, minSerial uint64, store ManifestStore) error {
	return remotefile.AcceptManifest(m, pub, minSerial, store)
}

// CoreManifestStore is remotefile.CoreManifestStore.
func CoreManifestStore(store core.Storage, key string) ManifestStore {
	return remotefile.CoreManifestStore(store, key)
}

// NewMemoryManifestStore is remotefile.NewMemoryManifestStore.
func NewMemoryManifestStore() *MemoryManifestStore { return remotefile.NewMemoryManifestStore() }

// NewFileManifestStore is remotefile.NewFileManifestStore.
func NewFileManifestStore(path string) *FileManifestStore {
	return remotefile.NewFileManifestStore(path)
}
