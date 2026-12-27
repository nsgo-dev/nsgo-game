package remotefile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/internal/remotecore"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// ManifestVersion is the schema version of remote.yaml.
const ManifestVersion = 1

// ManifestFile is the canonical filename written beside content-hashed
// remote assets by `game assets`.
const ManifestFile = "remote.yaml"

// DefaultManifestStorageKey is the core.Storage key used when Options.Storage
// is set and Options.ManifestKey is empty.
const DefaultManifestStorageKey = "assets.remote.manifest"

// ErrManifestRollback reports that a remote.yaml manifest's Serial is lower
// than (or conflicts with) the highest Serial previously accepted.
var ErrManifestRollback = errors.New("assets: remote manifest serial is lower than last accepted serial")

// Manifest maps logical asset URIs (such as "asset:music/theme.m4a") to
// content-hashed paths on a remote origin, with each file's exact byte size
// and SHA-256 digest. It may optionally carry a monotonic Serial and an
// Ed25519 Signature over CanonicalBytes().
type Manifest struct {
	// Version is the schema version; must equal ManifestVersion (1).
	Version int `yaml:"version"`
	// Serial is an optional monotonically increasing revision number enforced
	// against rollback when rollback protection is configured.
	Serial uint64 `yaml:"serial,omitempty"`
	// Base is the default origin URL prefix (for example "https://cdn.example.com/game/")
	// joined with each entry's Path when Options.Base is empty.
	Base string `yaml:"base,omitempty"`
	// Files lists the remotely delivered assets, sorted by URI in canonical output.
	Files []Entry `yaml:"files,omitempty"`
	// Signature is an optional hex- or base64-encoded Ed25519 signature over
	// CanonicalBytes(). Required when Options.PublicKey is set.
	Signature string `yaml:"signature,omitempty"`
}

// Entry describes one loose asset file served from a remote origin.
type Entry struct {
	// URI is the logical asset URI (for example "asset:music/theme.m4a").
	URI string `yaml:"uri"`
	// Path is the content-hashed relative path under Base (for example "music/theme.9f86d081.m4a").
	Path string `yaml:"path"`
	// Size is the exact expected file size in bytes.
	Size int64 `yaml:"size"`
	// SHA256 is the lowercase 64-character hex-encoded SHA-256 digest of the file.
	SHA256 string `yaml:"sha256"`
}

// ParseManifest decodes a remote.yaml manifest, refusing unknown fields,
// trailing YAML documents, unsupported versions, duplicate URIs, invalid paths,
// negative sizes, and malformed SHA-256 digests.
func ParseManifest(data []byte) (*Manifest, error) {
	const fix = "regenerate remote.yaml with go tool game assets or start it with version: 1"
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fix, "assets: remote manifest: empty document"), "", data, "")
	}
	var m Manifest
	if err := decodeStrictYAML(data, &m); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("assets: remote manifest: %w", err), "", data, fix)
	}
	if err := validateManifest(&m); err != nil {
		return nil, loaderr.Locate(err, "", data, fix)
	}
	return &m, nil
}

// EncodeManifest encodes m as canonical 2-space YAML with Files sorted by URI
// so a round trip through ParseManifest and EncodeManifest changes nothing.
func EncodeManifest(m *Manifest) ([]byte, error) {
	if m == nil {
		return nil, errors.New("assets: remote manifest is nil")
	}
	if err := validateManifest(m); err != nil {
		return nil, err
	}
	out := Manifest{
		Version:   m.Version,
		Serial:    m.Serial,
		Base:      m.Base,
		Signature: m.Signature,
	}
	if len(m.Files) > 0 {
		out.Files = slices.Clone(m.Files)
		slices.SortFunc(out.Files, func(a, b Entry) int {
			return strings.Compare(a.URI, b.URI)
		})
	}
	return encodeYAML(&out)
}

// Lookup returns the manifest entry for uri (normalizing "asset:" paths), if
// present.
func (m *Manifest) Lookup(uri string) (Entry, bool) {
	if m == nil || len(m.Files) == 0 {
		return Entry{}, false
	}
	want := normalizeURI(uri)
	for _, f := range m.Files {
		if normalizeURI(f.URI) == want {
			return f, true
		}
	}
	return Entry{}, false
}

// HashedPath inserts the first 8 lowercase hex characters of sha256Hex before
// the extension of relPath, producing "<name>.<hash8>.<ext>" (or
// "<name>.<hash8>" when relPath has no extension).
func HashedPath(relPath, sha256Hex string) string {
	clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(relPath, `\`, "/"), "/"))
	hash8 := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(hash8) > 8 {
		hash8 = hash8[:8]
	}
	dir := path.Dir(clean)
	base := path.Base(clean)
	ext := fileExt(base)
	stem := strings.TrimSuffix(base, ext)
	hashed := stem + "." + hash8 + ext
	if dir == "." || dir == "" {
		return hashed
	}
	return dir + "/" + hashed
}

// fileExt returns base's extension, treating a leading dot with no second dot
// (such as ".keep") as having no extension.
func fileExt(base string) string {
	ext := path.Ext(base)
	if ext == base {
		return ""
	}
	return ext
}

// URL joins an HTTP(S) base URL with a clean relative slash-separated asset
// path, escaping each path segment and refusing path traversal.
func URL(base, relPath string) (string, error) {
	u, err := parseRemoteBaseURL(base)
	if err != nil {
		return "", err
	}
	if err := validateRemoteRelPath(relPath); err != nil {
		return "", err
	}
	segments := strings.Split(relPath, "/")
	escaped := make([]string, len(segments))
	for i, seg := range segments {
		escaped[i] = url.PathEscape(seg)
	}
	basePath := u.EscapedPath()
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	joined := *u
	joined.Path = ""
	joined.RawPath = ""
	joined.RawQuery = ""
	joined.Fragment = ""
	return joined.Scheme + "://" + joined.Host + basePath + strings.Join(escaped, "/"), nil
}

func validateManifest(m *Manifest) error {
	if m.Version != ManifestVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d or regenerate remote.yaml with go tool game assets", ManifestVersion), "assets: remote manifest: unsupported version %d (want %d)", m.Version, ManifestVersion)
	}
	if m.Base != "" {
		if _, err := parseRemoteBaseURL(m.Base); err != nil {
			return loaderr.Errorf("base", "set base to an http:// or https:// URL without query or fragment", "assets: remote manifest: base: %w", err)
		}
	}
	if strings.TrimSpace(m.Signature) != "" {
		if _, err := remotecore.DecodeSignature(m.Signature); err != nil {
			return loaderr.Errorf("signature", "set signature to a hex- or base64-encoded 64-byte Ed25519 signature", "assets: remote manifest: signature: %v", err)
		}
	}
	seen := make(map[string]string, len(m.Files))
	for i, f := range m.Files {
		fieldPrefix := fmt.Sprintf("files[%d]", i)
		if strings.TrimSpace(f.URI) == "" {
			return loaderr.Errorf(fieldPrefix+".uri", "set a non-empty asset URI for every file entry", "assets: remote manifest: %s: uri is required", fieldPrefix)
		}
		norm := normalizeURI(f.URI)
		if prev, dup := seen[norm]; dup {
			return loaderr.Errorf(fieldPrefix+".uri", "list each normalized asset URI once in files", "assets: remote manifest: %s: duplicate uri %q (already listed as %q)", fieldPrefix, f.URI, prev)
		}
		seen[norm] = f.URI
		if err := validateRemoteRelPath(f.Path); err != nil {
			return loaderr.Errorf(fieldPrefix+".path", "set path to a clean slash-separated relative file path", "assets: remote manifest: %s (%s): path: %w", fieldPrefix, f.URI, err)
		}
		if f.Size < 0 {
			return loaderr.Errorf(fieldPrefix+".size", "set size to a non-negative byte count", "assets: remote manifest: %s (%s): negative size %d", fieldPrefix, f.URI, f.Size)
		}
		if err := validateLowerSHA256(f.SHA256); err != nil {
			return loaderr.Errorf(fieldPrefix+".sha256", "set sha256 to the 64-character lowercase hex SHA-256 digest", "assets: remote manifest: %s (%s): sha256: %w", fieldPrefix, f.URI, err)
		}
	}
	return nil
}

func parseRemoteBaseURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("base URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("URL %q must use http or https", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("URL %q must include a host", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("base URL %q must not contain a query or fragment", raw)
	}
	return u, nil
}

func validateRemoteRelPath(p string) error {
	switch {
	case p == "":
		return errors.New("path is required")
	case strings.Contains(p, `\`):
		return fmt.Errorf("path %q must use forward slashes", p)
	case p == "." || !fs.ValidPath(p):
		return fmt.Errorf("path %q must be a clean relative path", p)
	}
	return nil
}

func validateLowerSHA256(s string) error {
	if len(s) != sha256.Size*2 {
		return fmt.Errorf("expected %d lowercase hex characters, got %d", sha256.Size*2, len(s))
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return fmt.Errorf("must be lowercase hex, got %q", s)
		}
	}
	return nil
}

func normalizeURI(uri string) string {
	rel, ok := strings.CutPrefix(uri, "asset:")
	if !ok {
		return uri
	}
	return "asset:" + strings.TrimPrefix(path.Clean("/"+rel), "/")
}

func decodeStrictYAML(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing YAML document")
		}
		return err
	}
	return nil
}

func encodeYAML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type canonicalManifest struct {
	Version int              `json:"version"`
	Serial  uint64           `json:"serial,omitempty"`
	Base    string           `json:"base,omitempty"`
	Files   []canonicalEntry `json:"files"`
}

type canonicalEntry struct {
	URI    string `json:"uri"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// CanonicalBytes returns the deterministic JSON bytes covered by
// Manifest.Signature: Version, Serial, Base, and Files sorted by URI (excluding
// Signature).
func (m *Manifest) CanonicalBytes() ([]byte, error) {
	if m == nil {
		return nil, errors.New("assets: remote manifest is nil")
	}
	if err := validateManifest(m); err != nil {
		return nil, err
	}
	files := make([]canonicalEntry, len(m.Files))
	for i, f := range m.Files {
		files[i] = canonicalEntry(f)
	}
	slices.SortFunc(files, func(a, b canonicalEntry) int {
		return strings.Compare(a.URI, b.URI)
	})
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(canonicalManifest{
		Version: m.Version,
		Serial:  m.Serial,
		Base:    m.Base,
		Files:   files,
	}); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// SignManifest signs m.CanonicalBytes() with priv, stores the lowercase hex
// Ed25519 signature in m.Signature, and returns it.
func SignManifest(priv ed25519.PrivateKey, m *Manifest) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("assets: remote manifest: invalid ed25519 private key length %d", len(priv))
	}
	canonical, err := m.CanonicalBytes()
	if err != nil {
		return "", err
	}
	sigHex := hex.EncodeToString(ed25519.Sign(priv, canonical))
	m.Signature = sigHex
	return sigHex, nil
}

// VerifyManifest validates m and verifies m.Signature over m.CanonicalBytes()
// using pub. Failures return an error wrapping ErrInvalidSignature when the key
// or signature is missing, malformed, or invalid.
func VerifyManifest(pub ed25519.PublicKey, m *Manifest) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: public key missing or invalid length", ErrInvalidSignature)
	}
	if m == nil {
		return fmt.Errorf("%w: remote manifest is nil", ErrInvalidSignature)
	}
	canonical, err := m.CanonicalBytes()
	if err != nil {
		return err
	}
	sigBytes, err := remotecore.DecodeSignature(m.Signature)
	if err != nil {
		return fmt.Errorf("%w: remote manifest signature: %v", ErrInvalidSignature, err)
	}
	if !ed25519.Verify(pub, canonical, sigBytes) {
		return fmt.Errorf("%w: remote manifest signature verification failed", ErrInvalidSignature)
	}
	return nil
}

// ManifestStore persists the last accepted remote.yaml manifest across launches
// for monotonic Serial rollback protection. Implementations must be safe for
// concurrent use.
type ManifestStore interface {
	// LoadManifest returns the persisted manifest bytes, or (nil, fs.ErrNotExist)
	// when no manifest has been saved yet.
	LoadManifest() ([]byte, error)
	// SaveManifest atomically persists manifest bytes.
	SaveManifest(data []byte) error
}

type coreManifestStore struct {
	mu    sync.Mutex
	store core.Storage
	key   string
}

// CoreManifestStore adapts an NSGo core.Storage to ManifestStore under key
// (DefaultManifestStorageKey when empty). It returns nil for a zero core.Storage.
func CoreManifestStore(store core.Storage, key string) ManifestStore {
	if store == (core.Storage{}) {
		return nil
	}
	if strings.TrimSpace(key) == "" {
		key = DefaultManifestStorageKey
	}
	return &coreManifestStore{store: store, key: key}
}

func (s *coreManifestStore) LoadManifest() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.store.GetItem(s.key)
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(v), nil
}

func (s *coreManifestStore) SaveManifest(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.SetItem(s.key, string(data))
}

// MemoryManifestStore is an in-memory ManifestStore safe for concurrent use.
type MemoryManifestStore struct {
	mu   sync.RWMutex
	data []byte
	ok   bool
}

// NewMemoryManifestStore returns an empty in-memory ManifestStore.
func NewMemoryManifestStore() *MemoryManifestStore {
	return &MemoryManifestStore{}
}

// LoadManifest implements ManifestStore.
func (s *MemoryManifestStore) LoadManifest() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.ok {
		return nil, fs.ErrNotExist
	}
	return slices.Clone(s.data), nil
}

// SaveManifest implements ManifestStore.
func (s *MemoryManifestStore) SaveManifest(data []byte) error {
	s.mu.Lock()
	s.data = slices.Clone(data)
	s.ok = true
	s.mu.Unlock()
	return nil
}

// FileManifestStore persists the last accepted remote.yaml manifest as a file
// using atomic temp-file writes and os.Rename.
type FileManifestStore struct {
	path string
	mu   sync.Mutex
}

// NewFileManifestStore returns a filesystem-backed ManifestStore that reads and
// writes path. Parent directories are created lazily on first save.
func NewFileManifestStore(path string) *FileManifestStore {
	return &FileManifestStore{path: path}
}

// LoadManifest implements ManifestStore.
func (s *FileManifestStore) LoadManifest() ([]byte, error) {
	if strings.TrimSpace(s.path) == "" {
		return nil, errors.New("assets: remote: manifest store path is empty")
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

// SaveManifest implements ManifestStore.
func (s *FileManifestStore) SaveManifest(data []byte) error {
	if strings.TrimSpace(s.path) == "" {
		return errors.New("assets: remote: manifest store path is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".remote-manifest-*.tmp")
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

// AcceptManifest validates m, verifies its Ed25519 signature when pub is
// non-empty, enforces monotonic Serial rollback protection against minSerial
// and any verified manifest previously persisted in store, and saves m to store
// when store is non-nil.
func AcceptManifest(m *Manifest, pub ed25519.PublicKey, minSerial uint64, store ManifestStore) error {
	if m == nil {
		return errors.New("assets: remote manifest is nil")
	}
	if len(pub) > 0 {
		if err := VerifyManifest(pub, m); err != nil {
			return err
		}
	} else if err := validateManifest(m); err != nil {
		return err
	}

	floor := minSerial
	var refCanonical []byte
	if store != nil {
		if m.Serial == 0 {
			return fmt.Errorf("%w: serial must be greater than 0 when rollback protection is enabled", ErrManifestRollback)
		}
		if raw, err := store.LoadManifest(); err == nil {
			if stored, parseErr := ParseManifest(raw); parseErr == nil {
				validStored := len(pub) == 0 || VerifyManifest(pub, stored) == nil
				if validStored {
					if stored.Serial > floor {
						floor = stored.Serial
						refCanonical, _ = stored.CanonicalBytes()
					} else if stored.Serial == floor && floor > 0 && len(refCanonical) == 0 {
						refCanonical, _ = stored.CanonicalBytes()
					}
				}
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("assets: remote manifest: load stored manifest: %w", err)
		}
	}

	if floor > 0 {
		if m.Serial < floor {
			return fmt.Errorf("%w: got serial %d, last accepted %d", ErrManifestRollback, m.Serial, floor)
		}
		if m.Serial == floor && len(refCanonical) > 0 {
			curCanonical, err := m.CanonicalBytes()
			if err != nil {
				return err
			}
			if !bytes.Equal(curCanonical, refCanonical) {
				return fmt.Errorf("%w: serial %d differs from previously accepted manifest", ErrManifestRollback, m.Serial)
			}
		}
	}

	if store != nil {
		encoded, err := EncodeManifest(m)
		if err != nil {
			return fmt.Errorf("assets: remote manifest: encode: %w", err)
		}
		if err := store.SaveManifest(encoded); err != nil {
			return fmt.Errorf("assets: remote manifest: save stored manifest: %w", err)
		}
	}
	return nil
}
