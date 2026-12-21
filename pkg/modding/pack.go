package modding

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// SignatureFile is the archive-root file carrying a deterministic Ed25519 signature over every
	// packed mod file when [PackDirWithOptions] signs a zip archive.
	SignatureFile = "mod.sig.json"

	// DefaultMaxZipFiles is the default maximum number of entries permitted in a mod zip archive.
	DefaultMaxZipFiles = 1024
	// DefaultMaxZipBytes is the default maximum total uncompressed bytes permitted across all files
	// in a mod zip archive (64 MiB).
	DefaultMaxZipBytes int64 = 64 << 20
	// DefaultMaxZipFileBytes is the default maximum uncompressed size of a single file in a mod zip
	// archive (16 MiB).
	DefaultMaxZipFileBytes int64 = 16 << 20

	modZipSignatureVersion = 1
	modZipSignatureDomain  = "nsgo-mod-zip-v1"
)

// PackOptions configures [PackDirWithOptions].
type PackOptions struct {
	// PrivateKey, when non-nil, signs the packed archive with Ed25519 and writes [SignatureFile]
	// at the archive root covering every regular file in the archive.
	PrivateKey ed25519.PrivateKey
}

// InstallZipOptions configures signature verification, zip-bomb bounds, and optional extraction
// for [Manager.InstallZip], [Manager.InstallZipReader], [VerifyZip], and [VerifyZipReader].
type InstallZipOptions struct {
	// TrustedKeys lists Ed25519 public keys trusted to sign the archive. When non-empty, the
	// archive must carry a valid [SignatureFile] signed by one of these keys.
	TrustedKeys []ed25519.PublicKey
	// RequireSignature refuses unsigned archives with [ErrUnsignedArchive]. When true and
	// TrustedKeys is empty, signed archives are also refused with [ErrInvalidSignature] because
	// no trusted key is configured.
	RequireSignature bool
	// MaxFiles caps the total number of entries in the zip archive (defaults to [DefaultMaxZipFiles] when <= 0).
	MaxFiles int
	// MaxBytes caps the total uncompressed bytes read across all entries (defaults to [DefaultMaxZipBytes] when <= 0).
	MaxBytes int64
	// MaxFileBytes caps the uncompressed size of any single file entry (defaults to [DefaultMaxZipFileBytes] when <= 0).
	MaxFileBytes int64
	// DestDir, when non-empty, stages verified mod files into a sibling temporary directory using
	// [os.OpenRoot] and atomically swaps it into DestDir (removing stale files on upgrade and
	// rolling back on failure). When empty, the mod is installed from an in-memory [fs.FS].
	DestDir string
}

type modZipSignature struct {
	Version    int               `json:"version"`
	Algorithm  string            `json:"algorithm"`
	ModID      string            `json:"modId"`
	ModVersion string            `json:"modVersion"`
	PublicKey  string            `json:"publicKey"`
	Files      map[string]string `json:"files"`
	Signature  string            `json:"signature"`
}

func validateEd25519PrivateKey(priv ed25519.PrivateKey) error {
	if len(priv) != ed25519.PrivateKeySize {
		return fmt.Errorf("%w: invalid Ed25519 private key length %d", ErrInvalidSignature, len(priv))
	}
	expected := ed25519.NewKeyFromSeed(priv[:ed25519.SeedSize])
	if !bytes.Equal(priv, expected) {
		return fmt.Errorf("%w: Ed25519 private key public half does not match seed", ErrInvalidSignature)
	}
	return nil
}

// PackDir validates mod.yaml and writes a deterministic zip containing every
// regular non-hidden file below src with mod.yaml at the archive root. Files
// are sorted in byte order and timestamps are zeroed. Any symlink inside src
// or any output path inside src is refused with [ErrUnsafePath].
func PackDir(src, dst string) error {
	return PackDirWithOptions(src, dst, PackOptions{})
}

// PackDirWithOptions validates mod.yaml and writes a deterministic zip archive
// containing every regular non-hidden file below src (plus explicit directory
// entries for any empty declared contributes directories) with mod.yaml at the
// archive root. When opts.PrivateKey is set, it also signs all packed files with
// Ed25519 and writes [SignatureFile] at the archive root deterministically. Any
// symlink inside src or any output path inside src is refused with [ErrUnsafePath].
func PackDirWithOptions(src, dst string, opts PackOptions) error {
	if len(opts.PrivateKey) != 0 {
		if err := validateEd25519PrivateKey(opts.PrivateKey); err != nil {
			return err
		}
	}

	absSrc, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if relDst, err := filepath.Rel(absSrc, absDst); err == nil && relDst != ".." && !strings.HasPrefix(relDst, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: output archive %q cannot be inside mod directory %q", ErrUnsafePath, dst, src)
	}
	if realSrc, err := filepath.EvalSymlinks(absSrc); err == nil {
		if realParent, err := filepath.EvalSymlinks(filepath.Dir(absDst)); err == nil {
			realDst := filepath.Join(realParent, filepath.Base(absDst))
			if relDst, err := filepath.Rel(realSrc, realDst); err == nil && relDst != ".." && !strings.HasPrefix(relDst, ".."+string(filepath.Separator)) {
				return fmt.Errorf("%w: output archive %q cannot be inside mod directory %q", ErrUnsafePath, dst, src)
			}
		}
	}

	root, err := os.OpenRoot(absSrc)
	if err != nil {
		return err
	}
	defer root.Close()

	data, err := root.ReadFile(ManifestFile)
	if err != nil {
		return err
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return err
	}
	if err := validateModFiles(root.FS(), manifest, ManifestFile, data); err != nil {
		return err
	}

	var names []string
	err = filepath.WalkDir(absSrc, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return ErrUnsafePath
		}
		if d.IsDir() {
			if p != absSrc && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, e := filepath.Rel(absSrc, p)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if !fs.ValidPath(rel) || strings.HasPrefix(rel, ".") || rel == SignatureFile {
			return nil
		}
		names = append(names, rel)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(names)

	// Emit explicit directory entries for declared contributes directories that have
	// no regular files underneath them, so content-only mods with empty scaffolded
	// directories round-trip cleanly through PackDir -> VerifyZip/InstallZip.
	var emptyDirs []string
	seenEmpty := map[string]struct{}{}
	for _, rawDir := range []string{
		manifest.Contributes.Assets,
		manifest.Contributes.Scenes,
		manifest.Contributes.L10n,
		manifest.Contributes.DataTables,
	} {
		if rawDir == "" {
			continue
		}
		dir := path.Clean(rawDir)
		if _, dup := seenEmpty[dir]; dup {
			continue
		}
		prefix := dir + "/"
		hasChild := false
		for _, n := range names {
			if strings.HasPrefix(n, prefix) {
				hasChild = true
				break
			}
		}
		if !hasChild {
			seenEmpty[dir] = struct{}{}
			emptyDirs = append(emptyDirs, prefix)
		}
	}
	sort.Strings(emptyDirs)

	payloads := make(map[string][]byte, len(names)+1)
	digests := make(map[string]string, len(names))
	for _, name := range names {
		b, e := root.ReadFile(name)
		if e != nil {
			return e
		}
		payloads[name] = b
		if len(opts.PrivateKey) != 0 {
			sum := sha256.Sum256(b)
			digests[name] = hex.EncodeToString(sum[:])
		}
	}
	if len(opts.PrivateKey) != 0 {
		sigBytes, err := buildModZipSignature(manifest, digests, opts.PrivateKey)
		if err != nil {
			return err
		}
		payloads[SignatureFile] = sigBytes
		names = append(names, SignatureFile)
		sort.Strings(names)
	}

	allEntries := make([]string, 0, len(names)+len(emptyDirs))
	allEntries = append(allEntries, names...)
	allEntries = append(allEntries, emptyDirs...)
	sort.Strings(allEntries)

	if parent := filepath.Dir(absDst); parent != "." && parent != "" {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(absDst)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, name := range allEntries {
		if strings.HasSuffix(name, "/") {
			h := &zip.FileHeader{Name: name, Method: zip.Store, Modified: zeroTime}
			h.SetMode(fs.ModeDir | 0o755)
			if _, e := zw.CreateHeader(h); e != nil {
				_ = zw.Close()
				_ = f.Close()
				return e
			}
			continue
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zeroTime}
		w, e := zw.CreateHeader(h)
		if e != nil {
			_ = zw.Close()
			_ = f.Close()
			return e
		}
		if _, e = w.Write(payloads[name]); e != nil {
			_ = zw.Close()
			_ = f.Close()
			return e
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func buildModZipSignature(manifest ModManifest, digests map[string]string, priv ed25519.PrivateKey) ([]byte, error) {
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid Ed25519 private key", ErrInvalidSignature)
	}
	msg := canonicalZipSignaturePayload(manifest.ID, manifest.Version, digests)
	sig := ed25519.Sign(priv, msg)
	doc := modZipSignature{
		Version:    modZipSignatureVersion,
		Algorithm:  "ed25519",
		ModID:      manifest.ID,
		ModVersion: manifest.Version,
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		Files:      digests,
		Signature:  base64.StdEncoding.EncodeToString(sig),
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func canonicalZipSignaturePayload(modID, modVersion string, digests map[string]string) []byte {
	var buf bytes.Buffer
	buf.WriteString(modZipSignatureDomain)
	buf.WriteByte('\n')
	buf.WriteString(modID)
	buf.WriteByte('\n')
	buf.WriteString(modVersion)
	buf.WriteByte('\n')
	for _, name := range slices.Sorted(maps.Keys(digests)) {
		buf.WriteString(name)
		buf.WriteByte(0)
		buf.WriteString(digests[name])
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// ParsePrivateKey parses an Ed25519 private key from PKCS#8 PEM, "ed25519-secret:<base64>",
// hex, or base64 (accepting either a 32-byte seed or a 64-byte Ed25519 private key whose
// public half matches its seed).
func ParsePrivateKey(data []byte) (ed25519.PrivateKey, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, errors.New("modding: empty private key")
	}
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		block, rest := pem.Decode([]byte(trimmed))
		if block == nil {
			return nil, errors.New("modding: invalid PEM private key")
		}
		if len(bytes.TrimSpace(rest)) != 0 {
			return nil, errors.New("modding: trailing data after PEM private key")
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("modding: parse PEM private key: %w", err)
		}
		priv, ok := parsed.(ed25519.PrivateKey)
		if !ok {
			return nil, errors.New("modding: PEM key is not an Ed25519 private key")
		}
		if err := validateEd25519PrivateKey(priv); err != nil {
			return nil, err
		}
		return priv, nil
	}
	rawStr := strings.TrimPrefix(trimmed, "ed25519-secret:")
	raw, err := decodeKeyBytes(rawStr)
	if err != nil {
		return nil, fmt.Errorf("modding: decode Ed25519 private key: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		priv := ed25519.PrivateKey(raw)
		if err := validateEd25519PrivateKey(priv); err != nil {
			return nil, err
		}
		return priv, nil
	default:
		return nil, fmt.Errorf("modding: Ed25519 private key must be %d-byte seed or %d-byte key, got %d bytes", ed25519.SeedSize, ed25519.PrivateKeySize, len(raw))
	}
}

// ParsePublicKey parses an Ed25519 public key from PKIX PEM, "ed25519:<base64>",
// hex, or base64 (32 bytes).
func ParsePublicKey(data []byte) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, errors.New("modding: empty public key")
	}
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		block, rest := pem.Decode([]byte(trimmed))
		if block == nil {
			return nil, errors.New("modding: invalid PEM public key")
		}
		if len(bytes.TrimSpace(rest)) != 0 {
			return nil, errors.New("modding: trailing data after PEM public key")
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("modding: parse PEM public key: %w", err)
		}
		pub, ok := parsed.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("modding: PEM key is not an Ed25519 public key")
		}
		return pub, nil
	}
	rawStr := strings.TrimPrefix(trimmed, "ed25519:")
	raw, err := decodeKeyBytes(rawStr)
	if err != nil {
		return nil, fmt.Errorf("modding: decode Ed25519 public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("modding: Ed25519 public key must be %d bytes, got %d bytes", ed25519.PublicKeySize, len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

func decodeKeyBytes(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if b, err := hex.DecodeString(s); err == nil && (len(b) == ed25519.SeedSize || len(b) == ed25519.PrivateKeySize) {
		return b, nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("expected PEM, hex, or base64")
}

// VerifyZip opens zipPath and verifies its zip-slip confinement, zip-bomb bounds,
// optional or required Ed25519 signature, and mod.yaml manifest and file structure.
func VerifyZip(zipPath string, opts InstallZipOptions) (ModManifest, error) {
	f, err := os.Open(zipPath)
	if err != nil {
		return ModManifest{}, fmt.Errorf("modding: open zip %q: %w", zipPath, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ModManifest{}, fmt.Errorf("modding: stat zip %q: %w", zipPath, err)
	}
	return VerifyZipReader(f, info.Size(), opts)
}

// VerifyZipReader verifies a zip archive from r (of byte length size) against zip-slip
// confinement, zip-bomb bounds, Ed25519 signature requirements, and mod.yaml validation.
func VerifyZipReader(r io.ReaderAt, size int64, opts InstallZipOptions) (ModManifest, error) {
	manifest, _, _, err := readAndVerifyModZip(r, size, opts)
	return manifest, err
}

// InstallZip verifies and installs a packaged .zip mod into m without disturbing unrelated mods.
// It rejects path traversal entries, symlinks, duplicate or case-colliding entries, oversized
// archives (zip bombs), and missing or invalid Ed25519 signatures according to opts before
// touching disk or mutating m. Call [Manager.Load] or [Manager.LoadAll] to start the installed mod.
func (m *Manager) InstallZip(zipPath string, opts InstallZipOptions) (ModManifest, error) {
	if m.closed {
		return ModManifest{}, errors.New("modding: manager is closed")
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return ModManifest{}, fmt.Errorf("modding: install zip %q: %w", zipPath, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ModManifest{}, fmt.Errorf("modding: install zip %q: %w", zipPath, err)
	}
	return m.installZipReaderWithName(f, info.Size(), filepath.Base(filepath.Clean(zipPath)), opts)
}

// InstallZipReader verifies and installs a packaged .zip mod from r (of byte length size)
// without requiring a file on disk, making it suitable for in-memory or WebAssembly hosts.
func (m *Manager) InstallZipReader(r io.ReaderAt, size int64, opts InstallZipOptions) (ModManifest, error) {
	if m.closed {
		return ModManifest{}, errors.New("modding: manager is closed")
	}
	return m.installZipReaderWithName(r, size, "", opts)
}

func (m *Manager) installZipReaderWithName(r io.ReaderAt, size int64, dirName string, opts InstallZipOptions) (ModManifest, error) {
	manifest, files, dirs, err := readAndVerifyModZip(r, size, opts)
	if err != nil {
		return ModManifest{}, err
	}
	if dirName == "" {
		dirName = manifest.ID
	}
	memFS := newZipMemFS(files, dirs)
	validated, err := m.validateModFS(memFS, dirName)
	if err != nil {
		return ModManifest{}, err
	}

	// Verify dependency/conflict order against existing mods before extracting anything to DestDir.
	if err := m.checkInstallOrder(validated); err != nil {
		return ModManifest{}, err
	}

	installFS := fs.FS(memFS)
	if strings.TrimSpace(opts.DestDir) != "" {
		if err := extractVerifiedZipFiles(opts.DestDir, files, dirs); err != nil {
			return ModManifest{}, err
		}
		installFS = os.DirFS(opts.DestDir)
		dirName = filepath.Base(filepath.Clean(opts.DestDir))
	}

	if err := m.installValidated([]validatedMod{{
		manifest: validated,
		fsys:     installFS,
		dir:      dirName,
	}}); err != nil {
		return ModManifest{}, err
	}
	return validated, nil
}

func (m *Manager) checkInstallOrder(incoming ModManifest) error {
	manifests := make([]ModManifest, 0, len(m.mods)+1)
	for id, existing := range m.mods {
		if existing.discoveryErr != nil || id == incoming.ID {
			continue
		}
		manifests = append(manifests, existing.manifest)
	}
	manifests = append(manifests, incoming)
	_, err := resolveOrderWithPreference(manifests, m.loadOrderPref)
	return err
}

// extractVerifiedZipFiles writes verified archive directories and files into a fresh sibling
// staging directory via os.OpenRoot, then atomically swaps it into destDir (with backup and
// rollback if destDir already exists) so stale files from older versions never persist and
// failures never leave destDir half-written.
func extractVerifiedZipFiles(destDir string, files map[string][]byte, dirs map[string]struct{}) error {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("modding: resolve extract dir %q: %w", destDir, err)
	}
	parent := filepath.Dir(absDest)
	if parent == absDest {
		return fmt.Errorf("%w: cannot extract directly into filesystem root %q", ErrUnsafePath, destDir)
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("modding: create extract parent %q: %w", parent, err)
	}

	stageDir, err := os.MkdirTemp(parent, ".mod-stage-*")
	if err != nil {
		return fmt.Errorf("modding: create staging dir in %q: %w", parent, err)
	}
	swapped := false
	defer func() {
		if !swapped {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := writeStagedZipContents(stageDir, files, dirs); err != nil {
		return err
	}

	if _, statErr := os.Lstat(absDest); errors.Is(statErr, os.ErrNotExist) {
		if err := os.Rename(stageDir, absDest); err != nil {
			return fmt.Errorf("modding: finalize extract dir %q: %w", destDir, err)
		}
		swapped = true
		return nil
	} else if statErr != nil {
		return fmt.Errorf("modding: stat extract dir %q: %w", destDir, statErr)
	}

	// Destination already exists: move it into a private sibling backup holder, swap stageDir
	// into place, and roll back if the second rename fails.
	backupHolder, err := os.MkdirTemp(parent, ".mod-backup-*")
	if err != nil {
		return fmt.Errorf("modding: create backup dir in %q: %w", parent, err)
	}
	backupPath := filepath.Join(backupHolder, "prev")
	if err := os.Rename(absDest, backupPath); err != nil {
		_ = os.RemoveAll(backupHolder)
		return fmt.Errorf("modding: back up existing extract dir %q: %w", destDir, err)
	}
	if err := os.Rename(stageDir, absDest); err != nil {
		_ = os.Rename(backupPath, absDest)
		_ = os.RemoveAll(backupHolder)
		return fmt.Errorf("modding: replace extract dir %q: %w", destDir, err)
	}
	swapped = true
	_ = os.RemoveAll(backupHolder)
	return nil
}

func writeStagedZipContents(stageDir string, files map[string][]byte, dirs map[string]struct{}) error {
	root, err := os.OpenRoot(stageDir)
	if err != nil {
		return fmt.Errorf("modding: open staging dir: %w", err)
	}
	defer root.Close()
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("modding: extract dir %q: %w", dir, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if parent := path.Dir(name); parent != "." && parent != "" {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return fmt.Errorf("modding: extract %q: %w", name, err)
			}
		}
		if err := root.WriteFile(name, files[name], 0o644); err != nil {
			return fmt.Errorf("modding: extract %q: %w", name, err)
		}
	}
	return nil
}

func readAndVerifyModZip(r io.ReaderAt, size int64, opts InstallZipOptions) (ModManifest, map[string][]byte, map[string]struct{}, error) {
	maxFiles := opts.MaxFiles
	if maxFiles <= 0 {
		maxFiles = DefaultMaxZipFiles
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxZipBytes
	}
	maxFileBytes := opts.MaxFileBytes
	if maxFileBytes <= 0 {
		maxFileBytes = DefaultMaxZipFileBytes
	}
	if maxFileBytes > maxBytes {
		maxFileBytes = maxBytes
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return ModManifest{}, nil, nil, fmt.Errorf("modding: open zip: %w", err)
	}
	if len(zr.File) > maxFiles {
		return ModManifest{}, nil, nil, fmt.Errorf("%w: archive has %d entries (max %d)", ErrArchiveTooLarge, len(zr.File), maxFiles)
	}

	files := make(map[string][]byte, len(zr.File))
	dirs := make(map[string]struct{})
	seenFolded := make(map[string]string, len(zr.File))
	foldedFiles := make(map[string]string, len(zr.File))
	var totalBytes int64

	for _, f := range zr.File {
		cleanName, isTrailingSlash, err := validateZipEntryPath(f.Name)
		if err != nil {
			return ModManifest{}, nil, nil, err
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: zip entry %q is a symlink", ErrUnsafePath, f.Name)
		}
		if mode&(os.ModeType&^os.ModeDir) != 0 {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: zip entry %q has special file mode %v", ErrUnsafePath, f.Name, mode)
		}
		isDir := isTrailingSlash || mode.IsDir()
		if !isDir && !mode.IsRegular() {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: zip entry %q has non-regular mode %v", ErrUnsafePath, f.Name, mode)
		}
		folded := strings.ToLower(cleanName)
		if prev, dup := seenFolded[folded]; dup {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: duplicate or case-colliding zip entry %q (conflicts with %q)", ErrUnsafePath, cleanName, prev)
		}
		seenFolded[folded] = cleanName

		if isDir {
			if f.UncompressedSize64 > 0 {
				return ModManifest{}, nil, nil, fmt.Errorf("%w: directory entry %q has non-zero size", ErrUnsafePath, f.Name)
			}
			dirs[cleanName] = struct{}{}
			continue
		}

		if f.UncompressedSize64 > uint64(maxFileBytes) {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: zip entry %q declares %d bytes (max %d)", ErrArchiveTooLarge, cleanName, f.UncompressedSize64, maxFileBytes)
		}
		remaining := maxBytes - totalBytes
		if remaining < 0 {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: uncompressed archive exceeds %d bytes", ErrArchiveTooLarge, maxBytes)
		}
		readCap := min(maxFileBytes, remaining)
		if readCap == math.MaxInt64 {
			readCap--
		}

		rc, err := f.Open()
		if err != nil {
			return ModManifest{}, nil, nil, fmt.Errorf("modding: read zip entry %q: %w", cleanName, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, readCap+1))
		closeErr := rc.Close()
		if int64(len(data)) > readCap {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: zip entry %q exceeds size limit (max file %d, max total %d)", ErrArchiveTooLarge, cleanName, maxFileBytes, maxBytes)
		}
		if readErr != nil {
			return ModManifest{}, nil, nil, fmt.Errorf("modding: read zip entry %q: %w", cleanName, readErr)
		}
		if closeErr != nil {
			return ModManifest{}, nil, nil, fmt.Errorf("modding: close zip entry %q: %w", cleanName, closeErr)
		}
		totalBytes += int64(len(data))
		files[cleanName] = data
		foldedFiles[folded] = cleanName
	}

	// Refuse file-vs-directory collisions (including case-folded collisions on case-insensitive filesystems).
	for name := range files {
		for dir := path.Dir(name); dir != "." && dir != ""; dir = path.Dir(dir) {
			if conflict, isFile := foldedFiles[strings.ToLower(dir)]; isFile {
				return ModManifest{}, nil, nil, fmt.Errorf("%w: zip entry %q collides with parent file %q", ErrUnsafePath, name, conflict)
			}
			dirs[dir] = struct{}{}
		}
	}
	for d := range dirs {
		if conflict, isFile := foldedFiles[strings.ToLower(d)]; isFile {
			return ModManifest{}, nil, nil, fmt.Errorf("%w: zip directory %q collides with file %q", ErrUnsafePath, d, conflict)
		}
	}

	manifestBytes, ok := files[ManifestFile]
	if !ok {
		return ModManifest{}, nil, nil, fmt.Errorf("%w: archive missing %s at root", ErrInvalidManifest, ManifestFile)
	}
	manifest, err := ParseManifest(manifestBytes)
	if err != nil {
		return ModManifest{}, nil, nil, err
	}

	if err := verifyZipSignature(files, manifest, opts); err != nil {
		return ModManifest{}, nil, nil, err
	}

	memFS := newZipMemFS(files, dirs)
	if err := validateModFiles(memFS, manifest, ManifestFile, manifestBytes); err != nil {
		return ModManifest{}, nil, nil, err
	}
	return manifest, files, dirs, nil
}

func validateZipEntryPath(name string) (clean string, trailingSlash bool, err error) {
	if name == "" {
		return "", false, fmt.Errorf("%w: empty zip entry name", ErrUnsafePath)
	}
	if !utf8.ValidString(name) {
		return "", false, fmt.Errorf("%w: zip entry %q is not valid UTF-8", ErrUnsafePath, name)
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return "", false, fmt.Errorf("%w: zip entry %q contains control character", ErrUnsafePath, name)
		}
	}
	if strings.Contains(name, "\\") {
		return "", false, fmt.Errorf("%w: zip entry %q contains backslash", ErrUnsafePath, name)
	}
	if strings.HasPrefix(name, "/") {
		return "", false, fmt.Errorf("%w: zip entry %q is absolute", ErrUnsafePath, name)
	}
	if len(name) >= 2 && name[1] == ':' && ((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) {
		return "", false, fmt.Errorf("%w: zip entry %q contains drive prefix", ErrUnsafePath, name)
	}
	trimmed := name
	if strings.HasSuffix(trimmed, "/") {
		trailingSlash = true
		trimmed = strings.TrimSuffix(trimmed, "/")
		if trimmed == "" || strings.HasSuffix(trimmed, "/") {
			return "", false, fmt.Errorf("%w: zip entry %q has empty path segment", ErrUnsafePath, name)
		}
	}
	for seg := range strings.SplitSeq(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false, fmt.Errorf("%w: zip entry %q has unsafe path segment %q", ErrUnsafePath, name, seg)
		}
	}
	if !fs.ValidPath(trimmed) {
		return "", false, fmt.Errorf("%w: zip entry %q is not a valid fs path", ErrUnsafePath, name)
	}
	return trimmed, trailingSlash, nil
}

func verifyZipSignature(files map[string][]byte, manifest ModManifest, opts InstallZipOptions) error {
	sigBytes, hasSig := files[SignatureFile]
	requireSig := opts.RequireSignature || len(opts.TrustedKeys) > 0
	if !hasSig {
		if requireSig {
			return fmt.Errorf("%w: missing %s", ErrUnsignedArchive, SignatureFile)
		}
		return nil
	}

	var sig modZipSignature
	dec := json.NewDecoder(bytes.NewReader(sigBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sig); err != nil {
		return fmt.Errorf("%w: parse %s: %v", ErrInvalidSignature, SignatureFile, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data in %s", ErrInvalidSignature, SignatureFile)
	}
	if sig.Version != modZipSignatureVersion {
		return fmt.Errorf("%w: unsupported signature version %d", ErrInvalidSignature, sig.Version)
	}
	if sig.Algorithm != "ed25519" {
		return fmt.Errorf("%w: unsupported signature algorithm %q", ErrInvalidSignature, sig.Algorithm)
	}
	pubRaw, err := base64.StdEncoding.DecodeString(sig.PublicKey)
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid signer public key", ErrInvalidSignature)
	}
	pub := ed25519.PublicKey(pubRaw)
	sigRaw, err := base64.StdEncoding.DecodeString(sig.Signature)
	if err != nil || len(sigRaw) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid Ed25519 signature encoding", ErrInvalidSignature)
	}

	if len(opts.TrustedKeys) > 0 {
		trusted := false
		for _, k := range opts.TrustedKeys {
			if len(k) == ed25519.PublicKeySize && k.Equal(pub) {
				trusted = true
				break
			}
		}
		if !trusted {
			return fmt.Errorf("%w: archive signed by untrusted key", ErrInvalidSignature)
		}
	} else if opts.RequireSignature {
		return fmt.Errorf("%w: signature required but no trusted keys configured", ErrInvalidSignature)
	}

	if sig.ModID != manifest.ID || sig.ModVersion != manifest.Version {
		return fmt.Errorf("%w: signature binds %s@%s, manifest is %s@%s", ErrInvalidSignature, sig.ModID, sig.ModVersion, manifest.ID, manifest.Version)
	}

	// Verify exact file coverage and SHA-256 digest of every non-signature file in the archive.
	expectedCount := len(files) - 1
	if len(sig.Files) != expectedCount {
		return fmt.Errorf("%w: signed file count %d does not match archive file count %d", ErrInvalidSignature, len(sig.Files), expectedCount)
	}
	for name, data := range files {
		if name == SignatureFile {
			continue
		}
		wantHex, ok := sig.Files[name]
		if !ok {
			return fmt.Errorf("%w: unsigned file %q present in archive", ErrInvalidSignature, name)
		}
		sum := sha256.Sum256(data)
		gotHex := hex.EncodeToString(sum[:])
		if !strings.EqualFold(wantHex, gotHex) {
			return fmt.Errorf("%w: file %q digest mismatch", ErrInvalidSignature, name)
		}
	}

	payload := canonicalZipSignaturePayload(sig.ModID, sig.ModVersion, sig.Files)
	if !ed25519.Verify(pub, payload, sigRaw) {
		return fmt.Errorf("%w: Ed25519 signature verification failed", ErrInvalidSignature)
	}
	return nil
}

// zipMemFS is a lightweight, concurrency-safe, read-only in-memory fs.FS backed by
// verified zip file contents and explicit directory entries.
type zipMemFS struct {
	files map[string][]byte
	dirs  map[string][]string // dir path ("." for root) -> sorted child basenames
}

var (
	_ fs.FS        = (*zipMemFS)(nil)
	_ fs.StatFS    = (*zipMemFS)(nil)
	_ fs.ReadDirFS = (*zipMemFS)(nil)
)

func newZipMemFS(files map[string][]byte, explicitDirs map[string]struct{}) *zipMemFS {
	copied := make(map[string][]byte, len(files))
	dirChildren := map[string]map[string]struct{}{".": {}}
	registerPath := func(p string) {
		cur := p
		for {
			parent := path.Dir(cur)
			base := path.Base(cur)
			if dirChildren[parent] == nil {
				dirChildren[parent] = map[string]struct{}{}
			}
			dirChildren[parent][base] = struct{}{}
			if parent == "." {
				break
			}
			cur = parent
		}
	}
	for dir := range explicitDirs {
		if dir == "" || dir == "." {
			continue
		}
		if dirChildren[dir] == nil {
			dirChildren[dir] = map[string]struct{}{}
		}
		registerPath(dir)
	}
	for name, data := range files {
		copied[name] = slices.Clone(data)
		registerPath(name)
	}
	dirs := make(map[string][]string, len(dirChildren))
	for dir, children := range dirChildren {
		dirs[dir] = slices.Sorted(maps.Keys(children))
	}
	return &zipMemFS{files: copied, dirs: dirs}
}

func (z *zipMemFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := z.files[name]; ok {
		return &mergedBytesFile{
			info:   virtualFileInfo{name: path.Base(name), size: int64(len(data))},
			reader: bytes.NewReader(data),
		}, nil
	}
	if _, ok := z.dirs[name]; ok {
		entries, err := z.ReadDir(name)
		if err != nil {
			return nil, err
		}
		base := "."
		if name != "." {
			base = path.Base(name)
		}
		return &virtualDirFile{
			info:    virtualDirInfo{name: base},
			entries: entries,
		}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (z *zipMemFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := z.files[name]; ok {
		return virtualFileInfo{name: path.Base(name), size: int64(len(data))}, nil
	}
	if _, ok := z.dirs[name]; ok {
		base := "."
		if name != "." {
			base = path.Base(name)
		}
		return virtualDirInfo{name: base}, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

func (z *zipMemFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	if _, ok := z.files[name]; ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	children, ok := z.dirs[name]
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]fs.DirEntry, 0, len(children))
	for _, child := range children {
		childPath := child
		if name != "." {
			childPath = name + "/" + child
		}
		if data, isFile := z.files[childPath]; isFile {
			out = append(out, fs.FileInfoToDirEntry(virtualFileInfo{name: child, size: int64(len(data))}))
		} else {
			out = append(out, fs.FileInfoToDirEntry(virtualDirInfo{name: child}))
		}
	}
	return out, nil
}

var zeroTime = time.Unix(0, 0).UTC()
