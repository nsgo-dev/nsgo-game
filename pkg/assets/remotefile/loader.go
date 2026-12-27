package remotefile

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/internal/remotecore"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultRetryBackoff is the initial wait before the first retry when
// Options.Retries > 0 and Options.RetryBackoff <= 0.
const DefaultRetryBackoff = remotecore.DefaultRetryBackoff

// Options configures loading loose asset files from a remote origin by
// content-hashed URL, verified against size and SHA-256 and cached under a
// byte quota.
type Options struct {
	// Manifest maps logical asset URIs to content-hashed paths, exact byte
	// sizes and SHA-256 digests. URIs not listed in Manifest fall through to
	// the Manager's local reader when the Loader is attached to one.
	Manifest *Manifest
	// Base is the remote origin URL prefix (for example "https://cdn.example.com/game/").
	// When empty, Manifest.Base is used.
	Base string
	// Fetch retrieves url and returns its response body and expected content
	// length (-1 if unknown). The caller closes the returned io.ReadCloser.
	// When nil, a GET is sent through net/http with http.DefaultClient on native targets and through the browser's fetch API on js/wasm.
	Fetch func(ctx context.Context, url string) (io.ReadCloser, int64, error)
	// Cache stores verified remote files keyed by SHA-256 and enforces a byte
	// quota with LRU eviction. When nil, a MemoryCache with DefaultCacheQuota
	// is used.
	Cache Cache
	// Retries is the number of additional attempts after a transient fetch
	// error (network failure, HTTP 429 or 5xx). Integrity mismatches and 4xx
	// responses are never retried. Zero disables retries.
	Retries int
	// RetryBackoff is the initial delay before the first retry (doubled on
	// each subsequent attempt). When <= 0, DefaultRetryBackoff is used.
	RetryBackoff time.Duration
	// BytesPerSecond caps download throughput in bytes per second using a
	// token bucket shared across downloads on this loader. Zero or negative
	// disables throttling.
	BytesPerSecond int64
	// PublicKey is an optional Ed25519 public key used to verify
	// Manifest.Signature over Manifest.CanonicalBytes(). When set, an unsigned
	// or tampered manifest is refused with ErrInvalidSignature.
	PublicKey ed25519.PublicKey
	// MinSerial is an optional lower bound for Manifest.Serial. When positive,
	// any manifest whose Serial is lower than MinSerial is refused with
	// ErrManifestRollback.
	MinSerial uint64
	// ManifestStore persists the last accepted remote manifest across launches
	// for monotonic Serial rollback protection. When nil and Storage is
	// non-zero, CoreManifestStore(Storage, ManifestKey) is used.
	ManifestStore ManifestStore
	// Storage is an optional NSGo core.Storage used to persist the last
	// accepted remote manifest when ManifestStore is nil.
	Storage core.Storage
	// ManifestKey is the core.Storage key used with Storage. When empty,
	// DefaultManifestStorageKey is used.
	ManifestKey string
}

// Loader fetches the files of a Manifest from a remote origin by content-hashed URL, verifies their size and SHA-256, and keeps them in a Cache. Concurrent Fetch calls for the same content share one download. It is safe for concurrent use.
//
// To load these files through an assets.Manager, as images, audio or groups, use remote.With in pkg/assets/remote, which attaches a Loader to the Manager.
type Loader struct {
	parentCtx    context.Context
	base         string
	fetch        func(ctx context.Context, url string) (io.ReadCloser, int64, error)
	cache        Cache
	retries      int
	retryBackoff time.Duration
	limiter      *remotecore.RateLimiter
	entries      map[string]Entry
	initErr      error

	mu       sync.Mutex
	inFlight map[string]*remoteCall
}

type remoteCall struct {
	done      chan struct{}
	cancel    context.CancelFunc
	waiters   int
	listeners map[int]func(int64)
	nextID    int
	data      []byte
	err       error
}

// NewLoader returns a Loader for opts. ctx bounds the downloads: when it ends, those in flight fail with its error; nil means context.Background. A manifest or base URL that opts makes invalid is reported by InitErr and by every Fetch.
func NewLoader(ctx context.Context, opts Options) *Loader {
	if ctx == nil {
		ctx = context.Background()
	}
	cache := opts.Cache
	if cache == nil {
		cache = NewMemoryCache()
	}
	fetchFn := opts.Fetch
	if fetchFn == nil {
		fetchFn = remotecore.DefaultFetch
	}
	backoff := opts.RetryBackoff
	if backoff <= 0 {
		backoff = DefaultRetryBackoff
	}
	retries := opts.Retries
	if retries < 0 {
		retries = 0
	}
	rl := &Loader{
		parentCtx:    ctx,
		fetch:        fetchFn,
		cache:        cache,
		retries:      retries,
		retryBackoff: backoff,
		limiter:      remotecore.NewRateLimiter(opts.BytesPerSecond),
		entries:      map[string]Entry{},
		inFlight:     map[string]*remoteCall{},
	}
	if opts.Manifest == nil {
		return rl
	}
	manifestStore := opts.ManifestStore
	if manifestStore == nil && opts.Storage != (core.Storage{}) {
		manifestStore = CoreManifestStore(opts.Storage, opts.ManifestKey)
	}
	if len(opts.PublicKey) > 0 || opts.MinSerial > 0 || manifestStore != nil {
		if err := AcceptManifest(opts.Manifest, opts.PublicKey, opts.MinSerial, manifestStore); err != nil {
			rl.initErr = err
			return rl
		}
	} else if err := validateManifest(opts.Manifest); err != nil {
		rl.initErr = err
		return rl
	}
	base := strings.TrimSpace(opts.Base)
	if base == "" {
		base = strings.TrimSpace(opts.Manifest.Base)
	}
	if base != "" {
		if _, err := parseRemoteBaseURL(base); err != nil {
			rl.initErr = fmt.Errorf("assets: remote base: %w", err)
		}
	}
	rl.base = base
	for _, f := range opts.Manifest.Files {
		rl.entries[normalizeURI(f.URI)] = f
	}
	return rl
}

// InitErr returns what is wrong with the options NewLoader was given, such as an invalid manifest or base URL, or nil.
func (r *Loader) InitErr() error {
	if r == nil {
		return nil
	}
	return r.initErr
}

// Cache returns the cache the loader keeps verified files in.
func (r *Loader) Cache() Cache {
	if r == nil {
		return nil
	}
	return r.cache
}

func (r *Loader) lookup(uri string) (Entry, bool) {
	if r == nil || len(r.entries) == 0 {
		return Entry{}, false
	}
	e, ok := r.entries[normalizeURI(uri)]
	return e, ok
}

// Has reports whether the manifest lists uri.
func (r *Loader) Has(uri string) bool {
	_, ok := r.lookup(uri)
	return ok
}

// Entry returns the expected byte size of uri and the key that pins it in the cache, its SHA-256, when the manifest lists it.
func (r *Loader) Entry(uri string) (size int64, pinKey string, ok bool) {
	e, found := r.lookup(uri)
	if !found {
		return 0, "", false
	}
	return e.Size, e.SHA256, true
}

// RetriesConfigured reports whether Fetch retries transient failures itself.
func (r *Loader) RetriesConfigured() bool {
	return r != nil && r.retries > 0
}

// Pin keeps the cached content with the given SHA-256 from being evicted until a matching Unpin.
func (r *Loader) Pin(key string) {
	if r == nil || r.cache == nil {
		return
	}
	r.cache.Pin(key)
}

// Unpin undoes one Pin.
func (r *Loader) Unpin(key string) {
	if r == nil || r.cache == nil {
		return
	}
	r.cache.Unpin(key)
}

func needsPrefetch(img core.ImageSource) bool {
	return img.URI != "" && len(img.Data) == 0 && img.Pixels == nil
}

// ResolveImageURI picks the remote URI and SHA-256 pin key for img at ratio,
// checking the density-selected variant first when Scales are configured and
// falling back to img.URI.
func (r *Loader) ResolveImageURI(img core.ImageSource, ratio float32) (string, string, bool) {
	if r == nil || !needsPrefetch(img) {
		return "", "", false
	}
	if img.Scales != 0 && ratio > 0 {
		picked := core.PickImageScale(img, ratio)
		if picked.URI != "" {
			if e, ok := r.lookup(picked.URI); ok {
				return picked.URI, e.SHA256, true
			}
		}
	}
	if e, ok := r.lookup(img.URI); ok {
		return img.URI, e.SHA256, true
	}
	return "", "", false
}

// Flush writes cache metadata that the Cache buffers, when it buffers any.
func (r *Loader) Flush() {
	if r == nil || r.cache == nil {
		return
	}
	if flusher, ok := r.cache.(interface{ Flush() error }); ok {
		_ = flusher.Flush()
	}
}

// Fetch returns the verified content of uri, from the cache when it is there. onProgress, when not nil, receives the bytes downloaded so far. When ctx ends, Fetch returns its error, and the download stops unless another Fetch waits for it. A uri the manifest does not list gives an error matching fs.ErrNotExist.
func (r *Loader) Fetch(ctx context.Context, uri string, onProgress func(int64)) ([]byte, error) {
	if r.initErr != nil {
		return nil, r.initErr
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry, ok := r.lookup(uri)
	if !ok {
		return nil, fmt.Errorf("assets: remote: %q not in manifest: %w", uri, fs.ErrNotExist)
	}

	// 1. Check cache first; verify exact size and SHA-256 so a corrupted or
	// truncated cache entry is purged and re-fetched automatically.
	if cached, err := r.cache.Get(entry.SHA256); err == nil {
		if verifyRemoteBytes(cached, entry) == nil {
			if onProgress != nil {
				onProgress(entry.Size)
			}
			return cached, nil
		}
		_ = r.cache.Remove(entry.SHA256)
	} else if !errors.Is(err, fs.ErrNotExist) {
		// On unexpected cache read errors, fall through to network fetch after
		// attempting to drop the unreadable entry.
		_ = r.cache.Remove(entry.SHA256)
	}

	// 2. Deduplicate concurrent fetches for the same content digest.
	r.mu.Lock()
	call, exists := r.inFlight[entry.SHA256]
	if !exists {
		fetchCtx, cancel := context.WithCancel(r.parentCtx)
		call = &remoteCall{
			done:      make(chan struct{}),
			cancel:    cancel,
			waiters:   1,
			listeners: map[int]func(int64){},
		}
		r.inFlight[entry.SHA256] = call
		go r.runCall(fetchCtx, call, entry)
	} else {
		call.waiters++
	}
	listenerID := -1
	if onProgress != nil {
		call.nextID++
		listenerID = call.nextID
		call.listeners[listenerID] = onProgress
	}
	r.mu.Unlock()

	removeListener := func() {
		if listenerID < 0 {
			return
		}
		r.mu.Lock()
		delete(call.listeners, listenerID)
		r.mu.Unlock()
	}

	select {
	case <-call.done:
		removeListener()
		if call.err != nil {
			return nil, call.err
		}
		return slices.Clone(call.data), nil
	case <-ctx.Done():
		r.mu.Lock()
		if listenerID >= 0 {
			delete(call.listeners, listenerID)
		}
		call.waiters--
		shouldCancel := call.waiters == 0
		if shouldCancel && r.inFlight[entry.SHA256] == call {
			// Detach the abandoned call so a load that starts after this cancellation begins a fresh fetch instead of joining one that is about to fail with context.Canceled.
			delete(r.inFlight, entry.SHA256)
		}
		r.mu.Unlock()
		if shouldCancel {
			call.cancel()
		}
		return nil, ctx.Err()
	}
}

func (r *Loader) notifyProgress(call *remoteCall, loaded int64) {
	r.mu.Lock()
	if len(call.listeners) == 0 {
		r.mu.Unlock()
		return
	}
	cbs := make([]func(int64), 0, len(call.listeners))
	for _, fn := range call.listeners {
		cbs = append(cbs, fn)
	}
	r.mu.Unlock()
	for _, fn := range cbs {
		fn(loaded)
	}
}

func (r *Loader) runCall(ctx context.Context, call *remoteCall, entry Entry) {
	defer func() {
		call.cancel()
		r.mu.Lock()
		if r.inFlight[entry.SHA256] == call {
			delete(r.inFlight, entry.SHA256)
		}
		r.mu.Unlock()
		close(call.done)
	}()

	// Re-check cache in case a racing fetch committed right before we entered.
	if cached, err := r.cache.Get(entry.SHA256); err == nil {
		if verifyRemoteBytes(cached, entry) == nil {
			call.data = cached
			return
		}
		_ = r.cache.Remove(entry.SHA256)
	}

	fullURL, err := URL(r.base, entry.Path)
	if err != nil {
		call.err = fmt.Errorf("assets: remote %q: %w", entry.URI, err)
		return
	}

	var (
		data    []byte
		lastErr error
	)
	for attempt := 0; attempt <= r.retries; attempt++ {
		if attempt > 0 {
			delay := remotecore.RetryDelay(r.retryBackoff, attempt, remotecore.RetryAfterFromError(lastErr))
			if err := remotecore.SleepWithContext(ctx, delay); err != nil {
				call.err = err
				return
			}
		}
		data, lastErr = r.fetchAndVerifyOnce(ctx, call, fullURL, entry)
		if lastErr == nil {
			break
		}
		if !remotecore.IsTransient(lastErr, ErrHashMismatch, ErrSizeMismatch, ErrInvalidSignature) || attempt == r.retries {
			call.err = lastErr
			return
		}
	}

	if err := r.cache.Put(entry.SHA256, data); err != nil {
		call.err = fmt.Errorf("assets: remote %q: cache store: %w", entry.URI, err)
		return
	}
	call.data = data
}

func (r *Loader) fetchAndVerifyOnce(ctx context.Context, call *remoteCall, fullURL string, entry Entry) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, contentLen, err := r.fetch(ctx, fullURL)
	if err != nil {
		return nil, fmt.Errorf("assets: remote %q: fetch %s: %w", entry.URI, fullURL, err)
	}
	defer body.Close()

	if contentLen >= 0 && contentLen != entry.Size {
		return nil, fmt.Errorf("assets: remote %q: %w: server content-length %d != manifest size %d",
			entry.URI, ErrSizeMismatch, contentLen, entry.Size)
	}

	var buf bytes.Buffer
	if entry.Size > 0 && entry.Size <= 4<<20 {
		buf.Grow(int(entry.Size))
	}
	h := sha256.New()
	chunk := make([]byte, 32*1024)
	limited := io.LimitReader(body, entry.Size+1)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		readCap := r.limiter.ReadChunkSize(len(chunk))
		n, readErr := limited.Read(chunk[:readCap])
		if n > 0 {
			total += int64(n)
			if total > entry.Size {
				return nil, fmt.Errorf("assets: remote %q: %w: response exceeded expected size %d",
					entry.URI, ErrSizeMismatch, entry.Size)
			}
			_, _ = buf.Write(chunk[:n])
			_, _ = h.Write(chunk[:n])
			r.notifyProgress(call, total)
			if err := r.limiter.Wait(ctx, n); err != nil {
				return nil, err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("assets: remote %q: read body: %w", entry.URI, readErr)
		}
	}

	if total != entry.Size {
		return nil, fmt.Errorf("assets: remote %q: %w: got %d bytes, want %d",
			entry.URI, ErrSizeMismatch, total, entry.Size)
	}
	expectedHash, err := hex.DecodeString(entry.SHA256)
	if err != nil {
		return nil, fmt.Errorf("assets: remote %q: %w: %v", entry.URI, ErrHashMismatch, err)
	}
	actualHash := h.Sum(nil)
	if subtle.ConstantTimeCompare(actualHash, expectedHash) != 1 {
		return nil, fmt.Errorf("assets: remote %q: %w: got %x, want %s",
			entry.URI, ErrHashMismatch, actualHash, entry.SHA256)
	}
	return buf.Bytes(), nil
}

func verifyRemoteBytes(data []byte, entry Entry) error {
	if int64(len(data)) != entry.Size {
		return fmt.Errorf("%w: got %d bytes, want %d", ErrSizeMismatch, len(data), entry.Size)
	}
	expectedHash, err := hex.DecodeString(entry.SHA256)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrHashMismatch, err)
	}
	actualHash := sha256.Sum256(data)
	if subtle.ConstantTimeCompare(actualHash[:], expectedHash) != 1 {
		return fmt.Errorf("%w: got %x, want %s", ErrHashMismatch, actualHash, entry.SHA256)
	}
	return nil
}
