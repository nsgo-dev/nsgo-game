package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/internal/remotecore"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// CatalogVersion is the schema version of a signed DLC catalog document.
const CatalogVersion = 1

// DefaultCatalogStorageKey is the core.Storage key used when DLCOptions.Storage
// is set and DLCOptions.CatalogKey is empty.
const DefaultCatalogStorageKey = "assets.dlc.catalog"

// maxCatalogBytes bounds the size of a catalog document downloaded over HTTP.
const maxCatalogBytes = 4 << 20

// ErrCatalogRollback reports that a DLC catalog's Serial is lower than the
// highest Serial previously accepted by this manager or its CatalogStore.
var ErrCatalogRollback = errors.New("assets: dlc catalog serial is lower than last accepted serial")

// Catalog is a signed, monotonically versioned list of downloadable content packs.
//
// Its Ed25519 Signature covers CanonicalBytes — Version, Serial, and every
// pack's ID, Group, URL, Version, MinBuild, MaxBuild, Size, SHA256, and
// Deltas — so an attacker serving the catalog cannot reassign a pack archive to
// another ID or group, alter build bounds or delta URLs, or roll back to an
// older catalog once a higher Serial has been accepted. PackSpec.Signature
// remains supported for packs distributed standalone outside a signed Catalog.
type Catalog struct {
	// Version is the catalog schema version; must equal CatalogVersion (1).
	Version int `json:"version"`
	// Serial is a strictly positive, monotonically increasing revision number
	// enforced against rollback.
	Serial uint64 `json:"serial"`
	// Packs lists the downloadable packs offered by this catalog.
	Packs []PackSpec `json:"packs"`
	// Signature is the Ed25519 signature over CanonicalBytes(), encoded as hex
	// or base64. Required when DLCOptions.PublicKey is set or AllowUnsigned is
	// false.
	Signature string `json:"signature,omitempty"`
}

type canonicalCatalog struct {
	Version int             `json:"version"`
	Serial  uint64          `json:"serial"`
	Packs   []canonicalPack `json:"packs"`
}

type canonicalPack struct {
	ID       string           `json:"id"`
	Group    string           `json:"group,omitempty"`
	URL      string           `json:"url,omitempty"`
	Version  string           `json:"version"`
	MinBuild int              `json:"min_build,omitempty"`
	MaxBuild int              `json:"max_build,omitempty"`
	Size     int64            `json:"size,omitempty"`
	SHA256   string           `json:"sha256"`
	Deltas   []canonicalDelta `json:"deltas,omitempty"`
}

type canonicalDelta struct {
	BaseVersion string `json:"base_version"`
	BaseSHA256  string `json:"base_sha256"`
	URL         string `json:"url,omitempty"`
	Size        int64  `json:"size,omitempty"`
	SHA256      string `json:"sha256"`
}

func (a canonicalPack) equal(b canonicalPack) bool {
	return a.ID == b.ID &&
		a.Group == b.Group &&
		a.URL == b.URL &&
		a.Version == b.Version &&
		a.MinBuild == b.MinBuild &&
		a.MaxBuild == b.MaxBuild &&
		a.Size == b.Size &&
		a.SHA256 == b.SHA256 &&
		slices.Equal(a.Deltas, b.Deltas)
}

func toCanonicalPack(p PackSpec) canonicalPack {
	cp := canonicalPack{
		ID:       p.ID,
		Group:    p.Group,
		URL:      p.URL,
		Version:  p.Version,
		MinBuild: p.MinBuild,
		MaxBuild: p.MaxBuild,
		Size:     p.Size,
		SHA256:   strings.ToLower(strings.TrimSpace(p.SHA256)),
	}
	if len(p.Deltas) > 0 {
		cp.Deltas = make([]canonicalDelta, len(p.Deltas))
		for i, d := range p.Deltas {
			cp.Deltas[i] = canonicalDelta{
				BaseVersion: d.BaseVersion,
				BaseSHA256:  strings.ToLower(strings.TrimSpace(d.BaseSHA256)),
				URL:         d.URL,
				Size:        d.Size,
				SHA256:      strings.ToLower(strings.TrimSpace(d.SHA256)),
			}
		}
		slices.SortFunc(cp.Deltas, func(a, b canonicalDelta) int {
			if c := strings.Compare(a.BaseVersion, b.BaseVersion); c != 0 {
				return c
			}
			return strings.Compare(a.BaseSHA256, b.BaseSHA256)
		})
	}
	return cp
}

// Lookup returns the PackSpec with the given ID, if present.
func (c *Catalog) Lookup(id string) (PackSpec, bool) {
	if c == nil {
		return PackSpec{}, false
	}
	for _, p := range c.Packs {
		if p.ID == id {
			return p, true
		}
	}
	return PackSpec{}, false
}

// CanonicalBytes returns the deterministic JSON bytes covered by Catalog.Signature:
// Version, Serial, and Packs sorted by ID with each pack's ID, Group, URL,
// Version, MinBuild, MaxBuild, Size, lowercase SHA256, and sorted Deltas
// (excluding Signature).
func (c *Catalog) CanonicalBytes() ([]byte, error) {
	if err := validateCatalog(c); err != nil {
		return nil, err
	}
	packs := make([]canonicalPack, len(c.Packs))
	for i, p := range c.Packs {
		packs[i] = toCanonicalPack(p)
	}
	slices.SortFunc(packs, func(a, b canonicalPack) int {
		return strings.Compare(a.ID, b.ID)
	})
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(canonicalCatalog{
		Version: c.Version,
		Serial:  c.Serial,
		Packs:   packs,
	}); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// ParseCatalog decodes a strict, versioned JSON DLC catalog, refusing unknown
// fields, duplicate keys, trailing data, unsupported versions, a zero serial,
// duplicate pack IDs, invalid build ranges, negative sizes, and malformed
// SHA-256 digests or signatures.
//
// Its errors are *loaderr.Error values that give the line, field, and fix.
func ParseCatalog(data []byte) (*Catalog, error) {
	const fix = `write the catalog as {"version": 1, "serial": 1, "packs": [...], "signature": "..."}`
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "empty catalog", Fix: fix}
	}
	var c Catalog
	if err := decodeStrictJSON(data, &c); err != nil {
		return nil, loaderr.Locate(err, "", data, fix)
	}
	if c.Packs == nil {
		c.Packs = []PackSpec{}
	}
	if err := validateCatalog(&c); err != nil {
		return nil, loaderr.Locate(err, "", data, fix)
	}
	return &c, nil
}

// EncodeCatalog encodes c as canonical 2-space indented JSON with Packs sorted
// by ID and a trailing newline, so a round trip through ParseCatalog and
// EncodeCatalog changes nothing.
func EncodeCatalog(c *Catalog) ([]byte, error) {
	if err := validateCatalog(c); err != nil {
		return nil, err
	}
	packs := make([]PackSpec, len(c.Packs))
	for i, p := range c.Packs {
		if len(p.Deltas) > 0 {
			p.Deltas = slices.Clone(p.Deltas)
			slices.SortFunc(p.Deltas, func(a, b PackDelta) int {
				if cmp := strings.Compare(a.BaseVersion, b.BaseVersion); cmp != 0 {
					return cmp
				}
				return strings.Compare(a.BaseSHA256, b.BaseSHA256)
			})
		}
		packs[i] = p
	}
	slices.SortFunc(packs, func(a, b PackSpec) int {
		return strings.Compare(a.ID, b.ID)
	})
	out := Catalog{
		Version:   c.Version,
		Serial:    c.Serial,
		Packs:     packs,
		Signature: c.Signature,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SignCatalog signs c.CanonicalBytes() with priv, stores the lowercase hex
// Ed25519 signature in c.Signature, and returns it.
func SignCatalog(priv ed25519.PrivateKey, c *Catalog) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("assets: dlc catalog: invalid ed25519 private key length %d", len(priv))
	}
	canonical, err := c.CanonicalBytes()
	if err != nil {
		return "", err
	}
	sigHex := hex.EncodeToString(ed25519.Sign(priv, canonical))
	c.Signature = sigHex
	return sigHex, nil
}

// VerifyCatalog validates c and verifies c.Signature over c.CanonicalBytes()
// using pub. Failures return an error wrapping ErrInvalidSignature when the key
// or signature is missing, malformed, or invalid.
func VerifyCatalog(pub ed25519.PublicKey, c *Catalog) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: public key missing or invalid length", ErrInvalidSignature)
	}
	if c == nil {
		return fmt.Errorf("%w: catalog is nil", ErrInvalidSignature)
	}
	canonical, err := c.CanonicalBytes()
	if err != nil {
		return err
	}
	sigBytes, err := remotecore.DecodeSignature(c.Signature)
	if err != nil {
		return fmt.Errorf("%w: catalog signature: %v", ErrInvalidSignature, err)
	}
	if !ed25519.Verify(pub, canonical, sigBytes) {
		return fmt.Errorf("%w: catalog signature verification failed", ErrInvalidSignature)
	}
	return nil
}

func validateCatalog(c *Catalog) error {
	if c == nil {
		return errors.New("assets: dlc catalog is nil")
	}
	if c.Version != CatalogVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CatalogVersion), "assets: dlc catalog: unsupported version %d (want %d)", c.Version, CatalogVersion)
	}
	if c.Serial == 0 {
		return loaderr.Errorf("serial", "set serial to a positive integer that increases on every update", "assets: dlc catalog: serial must be greater than 0")
	}
	if strings.TrimSpace(c.Signature) != "" {
		if _, err := remotecore.DecodeSignature(c.Signature); err != nil {
			return loaderr.Errorf("signature", "set signature to a hex- or base64-encoded 64-byte Ed25519 signature", "assets: dlc catalog: signature: %v", err)
		}
	}
	seen := make(map[string]struct{}, len(c.Packs))
	for i, p := range c.Packs {
		prefix := fmt.Sprintf("packs[%d]", i)
		if strings.TrimSpace(p.ID) == "" {
			return loaderr.Errorf(prefix+".id", "set a non-empty pack id", "assets: dlc catalog: %s: id is required", prefix)
		}
		if _, dup := seen[p.ID]; dup {
			return loaderr.Errorf(prefix+".id", "list each pack id once in the catalog", "assets: dlc catalog: %s: duplicate pack id %q", prefix, p.ID)
		}
		seen[p.ID] = struct{}{}
		if p.MinBuild < 0 {
			return loaderr.Errorf(prefix+".min_build", "set min_build to a non-negative integer", "assets: dlc catalog: %s (%s): negative min_build %d", prefix, p.ID, p.MinBuild)
		}
		if p.MaxBuild < 0 {
			return loaderr.Errorf(prefix+".max_build", "set max_build to a non-negative integer", "assets: dlc catalog: %s (%s): negative max_build %d", prefix, p.ID, p.MaxBuild)
		}
		if p.MinBuild > 0 && p.MaxBuild > 0 && p.MinBuild > p.MaxBuild {
			return loaderr.Errorf(prefix+".min_build", "make min_build at most max_build", "assets: dlc catalog: %s (%s): min_build %d exceeds max_build %d", prefix, p.ID, p.MinBuild, p.MaxBuild)
		}
		if p.Size < 0 {
			return loaderr.Errorf(prefix+".size", "set size to a non-negative byte count", "assets: dlc catalog: %s (%s): negative size %d", prefix, p.ID, p.Size)
		}
		if _, err := decodeSHA256(p.SHA256); err != nil {
			return loaderr.Errorf(prefix+".sha256", "set sha256 to the 64-character hex SHA-256 digest of the pack archive", "assets: dlc catalog: %s (%s): %v", prefix, p.ID, err)
		}
		if strings.TrimSpace(p.Signature) != "" {
			if _, err := remotecore.DecodeSignature(p.Signature); err != nil {
				return loaderr.Errorf(prefix+".signature", "set signature to a hex- or base64-encoded 64-byte Ed25519 signature", "assets: dlc catalog: %s (%s): %v", prefix, p.ID, err)
			}
		}
		seenDeltas := make(map[string]struct{}, len(p.Deltas))
		for j, delta := range p.Deltas {
			dPrefix := fmt.Sprintf("%s.deltas[%d]", prefix, j)
			if strings.TrimSpace(delta.BaseVersion) == "" {
				return loaderr.Errorf(dPrefix+".base_version", "set base_version to the cached base pack version", "assets: dlc catalog: %s (%s): base_version is required", dPrefix, p.ID)
			}
			if _, dup := seenDeltas[delta.BaseVersion]; dup {
				return loaderr.Errorf(dPrefix+".base_version", "list each delta base_version once per pack", "assets: dlc catalog: %s (%s): duplicate base_version %q", dPrefix, p.ID, delta.BaseVersion)
			}
			seenDeltas[delta.BaseVersion] = struct{}{}
			if delta.Size < 0 {
				return loaderr.Errorf(dPrefix+".size", "set size to a non-negative byte count", "assets: dlc catalog: %s (%s): negative delta size %d", dPrefix, p.ID, delta.Size)
			}
			if _, err := decodeSHA256(delta.BaseSHA256); err != nil {
				return loaderr.Errorf(dPrefix+".base_sha256", "set base_sha256 to the 64-character hex SHA-256 digest of the base pack archive", "assets: dlc catalog: %s (%s): base_sha256: %v", dPrefix, p.ID, err)
			}
			if _, err := decodeSHA256(delta.SHA256); err != nil {
				return loaderr.Errorf(dPrefix+".sha256", "set sha256 to the 64-character hex SHA-256 digest of the delta patch archive", "assets: dlc catalog: %s (%s): sha256: %v", dPrefix, p.ID, err)
			}
		}
	}
	return nil
}

// CatalogStore persists the last accepted signed DLC catalog across launches
// for rollback protection and offline starts. Implementations must be safe for
// concurrent use.
type CatalogStore interface {
	// LoadCatalog returns the persisted catalog bytes, or (nil, fs.ErrNotExist)
	// when no catalog has been saved yet.
	LoadCatalog() ([]byte, error)
	// SaveCatalog atomically persists catalog bytes.
	SaveCatalog(data []byte) error
}

type coreCatalogStore struct {
	mu    sync.Mutex
	store core.Storage
	key   string
}

// CoreCatalogStore adapts an NSGo core.Storage to CatalogStore under key
// (DefaultCatalogStorageKey when empty). It returns nil for a zero core.Storage.
func CoreCatalogStore(store core.Storage, key string) CatalogStore {
	if store == (core.Storage{}) {
		return nil
	}
	if strings.TrimSpace(key) == "" {
		key = DefaultCatalogStorageKey
	}
	return &coreCatalogStore{store: store, key: key}
}

func (s *coreCatalogStore) LoadCatalog() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.store.GetItem(s.key)
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(v), nil
}

func (s *coreCatalogStore) SaveCatalog(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.SetItem(s.key, string(data))
}

// MemoryCatalogStore is an in-memory CatalogStore safe for concurrent use.
type MemoryCatalogStore struct {
	mu   sync.RWMutex
	data []byte
	ok   bool
}

// NewMemoryCatalogStore returns an empty in-memory CatalogStore.
func NewMemoryCatalogStore() *MemoryCatalogStore {
	return &MemoryCatalogStore{}
}

// LoadCatalog implements CatalogStore.
func (s *MemoryCatalogStore) LoadCatalog() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.ok {
		return nil, fs.ErrNotExist
	}
	return slices.Clone(s.data), nil
}

// SaveCatalog implements CatalogStore.
func (s *MemoryCatalogStore) SaveCatalog(data []byte) error {
	s.mu.Lock()
	s.data = slices.Clone(data)
	s.ok = true
	s.mu.Unlock()
	return nil
}

// FileCatalogStore persists the signed DLC catalog as a JSON file using atomic
// temp-file writes and os.Rename.
type FileCatalogStore struct {
	path string
	mu   sync.Mutex
}

// NewFileCatalogStore returns a filesystem-backed CatalogStore that reads and
// writes path. Parent directories are created lazily on first save.
func NewFileCatalogStore(path string) *FileCatalogStore {
	return &FileCatalogStore{path: path}
}

// LoadCatalog implements CatalogStore.
func (s *FileCatalogStore) LoadCatalog() ([]byte, error) {
	if strings.TrimSpace(s.path) == "" {
		return nil, errors.New("assets: dlc: catalog store path is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	return data, nil
}

// SaveCatalog implements CatalogStore.
func (s *FileCatalogStore) SaveCatalog(data []byte) error {
	if strings.TrimSpace(s.path) == "" {
		return errors.New("assets: dlc: catalog store path is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".catalog-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// PackUpdate describes the local cache and download state of one compatible
// pack in a Catalog.
type PackUpdate struct {
	// Spec is the pack entry from the catalog.
	Spec PackSpec
	// Cached reports whether a pack matching Spec's cache key, size, and SHA-256
	// is already committed in the cache.
	Cached bool
	// DownloadBytes is the number of bytes remaining to download for Spec.
	// It is 0 when Cached is true or Spec.Size is 0; otherwise it is
	// Spec.Size minus resumable PartialBytes (clamped at 0).
	DownloadBytes int64
	// PartialBytes is the number of resumable .part bytes currently cached for
	// Spec (0 when Cached is true or no valid partial download exists).
	PartialBytes int64
	// Delta is non-nil when a locally cached base pack matches one of
	// Spec.Deltas and Fetch can download the smaller delta patch instead of
	// the full archive. DownloadBytes and PartialBytes then reflect the delta.
	Delta *PackDelta
}

// CachedCatalog returns the last accepted catalog from CatalogStore after
// re-verifying its signature against DLCOptions.PublicKey (unless AllowUnsigned
// is set) and checking rollback protection. It returns fs.ErrNotExist when no
// catalog has been cached yet.
func (d *DLCManager) CachedCatalog() (*Catalog, error) {
	d.catalogMu.Lock()
	defer d.catalogMu.Unlock()
	return d.loadVerifiedStoredCatalogLocked()
}

// FetchCatalog downloads a signed DLC catalog from catalogURL, verifies its
// Ed25519 signature with DLCOptions.PublicKey (unless AllowUnsigned is set),
// refuses any catalog whose Serial is lower than the last accepted serial
// (ErrCatalogRollback), and persists the accepted catalog in CatalogStore for
// rollback protection and offline starts.
//
// When the server is unreachable due to a network/transport error (and ctx has
// not been cancelled), FetchCatalog falls back to the cached catalog in
// CatalogStore after re-verifying its signature. Tampered catalogs, rollback
// responses, and HTTP error statuses never fall back to the cache.
func (d *DLCManager) FetchCatalog(ctx context.Context, catalogURL string) (*Catalog, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(catalogURL) == "" {
		return nil, errors.New("assets: dlc: catalog URL is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var (
		body    []byte
		lastErr error
	)
	for attempt := 0; attempt <= d.retries; attempt++ {
		if attempt > 0 {
			delay := remotecore.RetryDelay(d.retryBackoff, attempt, remotecore.RetryAfterFromError(lastErr))
			if err := remotecore.SleepWithContext(ctx, delay); err != nil {
				return nil, err
			}
		}
		resp, err := d.get(ctx, catalogURL, 0)
		if err != nil {
			if reqErr := (*remotecore.RequestError)(nil); errors.As(err, &reqErr) {
				return nil, fmt.Errorf("assets: dlc: build catalog request: %w", reqErr.Err)
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("assets: dlc: fetch catalog: %w", err)
			if attempt < d.retries {
				continue
			}
			return d.offlineCatalogFallback(lastErr)
		}
		if resp.StatusCode != remotecore.StatusOK {
			statusErr := remotecore.NewHTTPStatusError(resp)
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("assets: dlc: fetch catalog: %w", statusErr)
			if statusErr.Transient() && attempt < d.retries {
				continue
			}
			return nil, lastErr
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
		_ = resp.Body.Close()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("assets: dlc: read catalog body: %w", err)
			if attempt < d.retries {
				continue
			}
			return d.offlineCatalogFallback(lastErr)
		}
		break
	}
	if len(body) > maxCatalogBytes {
		return nil, fmt.Errorf("%w: catalog exceeds %d bytes", ErrPackTooLarge, maxCatalogBytes)
	}

	cat, err := ParseCatalog(body)
	if err != nil {
		return nil, err
	}
	if err := d.verifyCatalog(cat); err != nil {
		return nil, err
	}
	catCanonical, err := cat.CanonicalBytes()
	if err != nil {
		return nil, err
	}

	d.catalogMu.Lock()
	defer d.catalogMu.Unlock()

	floor := d.lastSerial
	refCanonical := d.lastCanonical
	if stored, err := d.tryLoadValidStoredCatalogLocked(); err == nil && stored != nil {
		if stored.Serial > floor {
			floor = stored.Serial
			refCanonical, _ = stored.CanonicalBytes()
		} else if stored.Serial == floor && len(refCanonical) == 0 {
			refCanonical, _ = stored.CanonicalBytes()
		}
	}
	if cat.Serial < floor {
		return nil, fmt.Errorf("%w: got serial %d, last accepted %d", ErrCatalogRollback, cat.Serial, floor)
	}
	if cat.Serial == floor && len(refCanonical) > 0 && !bytes.Equal(catCanonical, refCanonical) {
		return nil, fmt.Errorf("%w: serial %d differs from previously accepted catalog", ErrCatalogRollback, cat.Serial)
	}

	encoded, err := EncodeCatalog(cat)
	if err != nil {
		return nil, fmt.Errorf("assets: dlc: encode catalog: %w", err)
	}
	if err := d.catalogStore.SaveCatalog(encoded); err != nil {
		return nil, fmt.Errorf("assets: dlc: save catalog: %w", err)
	}
	d.lastSerial = cat.Serial
	d.lastCanonical = catCanonical
	d.recordVerifiedCatalogLocked(cat)
	return cat, nil
}

// Updates compares each pack in c that is compatible with DLCOptions.AppBuild
// against the local PackCache and reports whether it is already cached and how
// many bytes remain to download (subtracting resumable .part bytes).
//
// Updates is read-only and never modifies the cache.
func (d *DLCManager) Updates(c *Catalog) []PackUpdate {
	if c == nil || len(c.Packs) == 0 {
		return nil
	}
	updates := make([]PackUpdate, 0, len(c.Packs))
	for _, spec := range c.Packs {
		if strings.TrimSpace(spec.ID) == "" || !spec.Compatible(d.appBuild) {
			continue
		}
		key := spec.CacheKey()
		if d.isPackCached(key, spec) {
			updates = append(updates, PackUpdate{
				Spec:          spec,
				Cached:        true,
				DownloadBytes: 0,
				PartialBytes:  0,
			})
			continue
		}
		var (
			partial       int64
			remaining     int64
			chosen        *PackDelta
			hasTargetPart bool
		)
		if p, err := d.cache.PartSize(key); err == nil && p > 0 {
			if spec.Size > 0 {
				if p <= spec.Size {
					partial = p
					hasTargetPart = true
				}
			} else if p <= d.limits.MaxPackBytes {
				partial = p
				hasTargetPart = true
			}
		}
		if !hasTargetPart && len(spec.Deltas) > 0 {
			if delta, baseR, _, ok := d.findMatchingDelta(spec); ok {
				closeReader(baseR)
				dCopy := delta
				chosen = &dCopy
				if delta.Size > 0 {
					dKey := deltaCacheKey(key, delta)
					if p, err := d.cache.PartSize(dKey); err == nil && p > 0 && p <= delta.Size {
						partial = p
					}
					remaining = delta.Size - partial
				}
			}
		}
		if chosen == nil && spec.Size > 0 {
			remaining = spec.Size - partial
		}
		updates = append(updates, PackUpdate{
			Spec:          spec,
			Cached:        false,
			DownloadBytes: remaining,
			PartialBytes:  partial,
			Delta:         chosen,
		})
	}
	return updates
}

// Prune removes completed cached packs whose cache keys are no longer listed in
// c, returning the sorted keys removed immediately.
//
// Any superseded pack that is currently mounted is skipped rather than deleted
// under its readers, and marked for deferred removal when its last mount is
// released — matching Remove. A nil catalog is refused so a caller error never
// wipes the cache.
func (d *DLCManager) Prune(c *Catalog) ([]string, error) {
	if c == nil {
		return nil, errors.New("assets: dlc: catalog is nil")
	}
	keep := make(map[string]struct{}, len(c.Packs)*2)
	for _, spec := range c.Packs {
		if strings.TrimSpace(spec.ID) == "" {
			continue
		}
		key := spec.CacheKey()
		keep[key] = struct{}{}
		if safe := safePackFilename(key); safe != key {
			keep[safe] = struct{}{}
		}
	}
	keys, err := d.cache.Keys()
	if err != nil {
		return nil, fmt.Errorf("assets: dlc: list cached packs: %w", err)
	}
	var pruned []string
	var errs []error
	for _, key := range keys {
		if _, ok := keep[key]; ok {
			continue
		}
		unlock := d.lockKey(key)
		if errPart := d.cache.RemovePart(key); errPart != nil {
			errs = append(errs, errPart)
		}
		d.mountsMu.Lock()
		isMounted := d.markMountedRemovePendingLocked(key)
		d.mountsMu.Unlock()
		if isMounted {
			unlock()
			continue
		}
		if err := d.cache.Remove(key); err != nil {
			errs = append(errs, err)
		} else {
			pruned = append(pruned, key)
		}
		unlock()
	}
	slices.Sort(pruned)
	return pruned, errors.Join(errs...)
}

func (d *DLCManager) markMountedRemovePendingLocked(key string) bool {
	if m := d.mounts[key]; m != nil {
		m.removePending = true
		return true
	}
	for mKey, m := range d.mounts {
		if safePackFilename(mKey) == key {
			m.removePending = true
			return true
		}
	}
	return false
}

func (d *DLCManager) verifyCatalog(c *Catalog) error {
	if len(d.publicKey) > 0 || strings.TrimSpace(c.Signature) != "" || !d.allowUnsigned {
		if len(d.publicKey) != ed25519.PublicKeySize {
			return fmt.Errorf("%w: public key missing or invalid length (set DLCOptions.AllowUnsigned to accept unsigned catalogs)", ErrInvalidSignature)
		}
		return VerifyCatalog(d.publicKey, c)
	}
	return validateCatalog(c)
}

func (d *DLCManager) offlineCatalogFallback(netErr error) (*Catalog, error) {
	d.catalogMu.Lock()
	defer d.catalogMu.Unlock()
	cat, err := d.loadVerifiedStoredCatalogLocked()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, netErr
		}
		return nil, err
	}
	return cat, nil
}

func (d *DLCManager) loadVerifiedStoredCatalogLocked() (*Catalog, error) {
	raw, err := d.catalogStore.LoadCatalog()
	if err != nil {
		return nil, err
	}
	cat, err := ParseCatalog(raw)
	if err != nil {
		return nil, err
	}
	if err := d.verifyCatalog(cat); err != nil {
		return nil, err
	}
	catCanonical, err := cat.CanonicalBytes()
	if err != nil {
		return nil, err
	}
	if cat.Serial < d.lastSerial {
		return nil, fmt.Errorf("%w: cached serial %d is lower than last accepted %d", ErrCatalogRollback, cat.Serial, d.lastSerial)
	}
	if cat.Serial == d.lastSerial && len(d.lastCanonical) > 0 && !bytes.Equal(catCanonical, d.lastCanonical) {
		return nil, fmt.Errorf("%w: cached serial %d differs from last accepted catalog", ErrCatalogRollback, cat.Serial)
	}
	d.lastSerial = cat.Serial
	d.lastCanonical = catCanonical
	d.recordVerifiedCatalogLocked(cat)
	return cat, nil
}

func (d *DLCManager) tryLoadValidStoredCatalogLocked() (*Catalog, error) {
	raw, err := d.catalogStore.LoadCatalog()
	if err != nil {
		return nil, err
	}
	cat, err := ParseCatalog(raw)
	if err != nil {
		return nil, err
	}
	if err := d.verifyCatalog(cat); err != nil {
		return nil, err
	}
	return cat, nil
}

func (d *DLCManager) recordVerifiedCatalogLocked(c *Catalog) {
	if len(d.publicKey) != ed25519.PublicKeySize {
		return
	}
	verified := make(map[string]canonicalPack, len(c.Packs))
	for _, p := range c.Packs {
		verified[p.ID] = toCanonicalPack(p)
	}
	d.verifiedCatalogPacks = verified
}

func (d *DLCManager) isCatalogVerified(spec PackSpec) bool {
	d.catalogMu.Lock()
	cp, ok := d.verifiedCatalogPacks[spec.ID]
	d.catalogMu.Unlock()
	if !ok {
		return false
	}
	return cp.equal(toCanonicalPack(spec))
}

func (d *DLCManager) isPackCached(key string, spec PackSpec) bool {
	if spec.Size < 0 {
		return false
	}
	r, size, err := d.cache.Open(key)
	if err != nil {
		return false
	}
	defer closeReader(r)
	if spec.Size > 0 && size != spec.Size {
		return false
	}
	if size > d.limits.MaxPackBytes {
		return false
	}
	expectedHash, err := decodeSHA256(spec.SHA256)
	if err != nil {
		return false
	}
	h := sha256.New()
	sr := io.NewSectionReader(r, 0, size)
	buf := make([]byte, d.chunkSize)
	n, err := io.CopyBuffer(h, sr, buf)
	if err != nil || n != size {
		return false
	}
	return subtle.ConstantTimeCompare(h.Sum(nil), expectedHash) == 1
}
