//go:build !js || !wasm

package remote

import (
	"crypto/ed25519"
	"net/http"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/internal/remotecore"
	"github.com/nsgo-dev/nsgo/core"
)

// DLCOptions configures a DLCManager created by NewDLCManager.
type DLCOptions struct {
	// AppBuild is the running application's build number, checked against each
	// PackSpec's MinBuild and MaxBuild range.
	AppBuild int
	// PublicKey is the Ed25519 public key used to verify pack signatures over
	// each pack's 32-byte SHA-256 digest. Without it every pack is refused with ErrInvalidSignature unless AllowUnsigned is set.
	PublicKey ed25519.PublicKey
	// AllowUnsigned accepts packs without a signature when PublicKey is empty, checking only their size and SHA-256 from the PackSpec. Whoever supplies the PackSpec then chooses what is mounted, so set it only for development or when the specs ship inside the app (#546).
	AllowUnsigned bool
	// Cache stores completed packs and resumable .part downloads. When nil, a
	// new MemoryPackCache is used.
	Cache PackCache
	// HTTPClient performs catalog fetches and pack downloads. When nil, http.DefaultClient is used. It exists only on native targets: on js/wasm the manager uses the browser's fetch API, so a web build does not link net/http.
	HTTPClient *http.Client
	// ChunkSize sets the buffer size for streaming reads and progress updates.
	// When <= 0, DefaultDLCChunkSize (32 KiB) is used.
	ChunkSize int
	// Limits caps how large a pack may be and what it may contain; zero fields use DefaultPackLimits. A pack over any limit is refused before it is mounted, a download stops as soon as it would pass MaxPackBytes, and a mounted pack reads each file as it decompresses, failing with ErrPackTooLarge past MaxFileBytes, so the caps also bound what reading an asset can allocate.
	Limits PackLimits
	// CatalogStore persists the last accepted signed DLC catalog for rollback
	// protection and offline starts. When nil and Storage is non-zero,
	// CoreCatalogStore(Storage, CatalogKey) is used; when both are unset, an
	// in-memory CatalogStore is used.
	CatalogStore CatalogStore
	// Storage is an optional NSGo core.Storage used to persist the last
	// accepted DLC catalog when CatalogStore is nil.
	Storage core.Storage
	// CatalogKey is the core.Storage key used with Storage. When empty,
	// DefaultCatalogStorageKey is used.
	CatalogKey string
	// BytesPerSecond caps download throughput in bytes per second using a
	// token bucket shared across downloads on this manager. Zero or negative
	// disables throttling.
	BytesPerSecond int64
	// Retries is the number of additional attempts after a transient download
	// error (network failure, HTTP 429 or 5xx). Integrity mismatches and other
	// 4xx responses are never retried. Zero disables retries.
	Retries int
	// RetryBackoff is the initial delay before the first retry (doubled on
	// each subsequent attempt, honoring HTTP Retry-After when present). When
	// <= 0, DefaultRetryBackoff is used.
	RetryBackoff time.Duration
}

// get returns how the manager sends its GETs: through HTTPClient, or http.DefaultClient when it is nil.
func (o DLCOptions) get() remotecore.GetFunc {
	c := o.HTTPClient
	if c == nil {
		c = http.DefaultClient
	}
	return remotecore.ClientGet(c)
}
