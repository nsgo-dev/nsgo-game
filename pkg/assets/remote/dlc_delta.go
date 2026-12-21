package remote

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"
)

const (
	deltaManifestVersion = 1
	deltaManifestName    = "delta.json"
	deltaEntryPrefix     = "entries/"
	maxDeltaManifestSize = 4 << 20
)

// PackDelta describes an incremental patch archive that reconstructs a pack
// from a previously cached base version of the same pack ID.
type PackDelta struct {
	// BaseVersion is the PackSpec.Version of the cached base pack this delta
	// applies to.
	BaseVersion string `json:"base_version"`
	// BaseSHA256 is the expected hex-encoded SHA-256 digest of the base pack
	// archive required before applying this delta.
	BaseSHA256 string `json:"base_sha256"`
	// URL is the HTTP(S) endpoint serving the delta patch archive.
	URL string `json:"url"`
	// Size is the expected delta patch archive size in bytes.
	Size int64 `json:"size,omitempty"`
	// SHA256 is the expected hex-encoded SHA-256 digest of the delta patch
	// archive itself.
	SHA256 string `json:"sha256"`
}

// PackDeltaStats reports summary metadata for a built or inspected delta patch.
type PackDeltaStats struct {
	BaseSHA256   string
	TargetSHA256 string
	TargetSize   int64
	CopiedFiles  int
	PutFiles     int
}

type deltaManifest struct {
	Version      int            `json:"version"`
	BaseSHA256   string         `json:"base_sha256"`
	TargetSHA256 string         `json:"target_sha256"`
	TargetSize   int64          `json:"target_size"`
	Comment      string         `json:"comment,omitempty"`
	Entries      []deltaEntryOp `json:"entries"`
}

type deltaEntryOp struct {
	Op   string `json:"op"`
	Name string `json:"name"`
}

// BuildPackDelta writes a deterministic entry-level ZIP delta archive to dst
// that transforms base into target byte-for-byte. Unchanged entries whose ZIP
// header and raw compressed payload match base are referenced as copy
// operations without storing their bytes; added or changed entries are stored
// raw under entries/ so ApplyPackDelta reproduces target without recompressing.
func BuildPackDelta(base io.ReaderAt, baseSize int64, target io.ReaderAt, targetSize int64, dst io.Writer) (PackDeltaStats, error) {
	if base == nil || target == nil || dst == nil {
		return PackDeltaStats{}, errors.New("assets: dlc delta: base, target, and destination are required")
	}
	if baseSize < 0 || targetSize < 0 {
		return PackDeltaStats{}, errors.New("assets: dlc delta: negative archive size")
	}
	baseSHA, err := hashReaderAt(base, baseSize)
	if err != nil {
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: hash base: %w", err)
	}
	targetSHA, err := hashReaderAt(target, targetSize)
	if err != nil {
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: hash target: %w", err)
	}
	baseZR, err := zip.NewReader(base, baseSize)
	if err != nil {
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: read base zip: %w", err)
	}
	targetZR, err := zip.NewReader(target, targetSize)
	if err != nil {
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: read target zip: %w", err)
	}

	// Index base entries by name; mark duplicate names nil so they are never
	// copied ambiguously.
	baseFiles := make(map[string]*zip.File, len(baseZR.File))
	for _, f := range baseZR.File {
		if _, dup := baseFiles[f.Name]; dup {
			baseFiles[f.Name] = nil
			continue
		}
		baseFiles[f.Name] = f
	}

	zw := zip.NewWriter(dst)
	ops := make([]deltaEntryOp, 0, len(targetZR.File))
	seenTarget := make(map[string]struct{}, len(targetZR.File))
	stats := PackDeltaStats{
		BaseSHA256:   baseSHA,
		TargetSHA256: targetSHA,
		TargetSize:   targetSize,
	}

	for _, tf := range targetZR.File {
		if !validPackEntryName(tf.Name) {
			_ = zw.Close()
			return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: unsafe target entry %q", tf.Name)
		}
		if _, dup := seenTarget[tf.Name]; dup {
			_ = zw.Close()
			return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: duplicate target entry %q", tf.Name)
		}
		seenTarget[tf.Name] = struct{}{}

		if bf := baseFiles[tf.Name]; bf != nil {
			same, err := zipFilesIdenticalRaw(bf, tf)
			if err != nil {
				_ = zw.Close()
				return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: compare %q: %w", tf.Name, err)
			}
			if same {
				ops = append(ops, deltaEntryOp{Op: "copy", Name: tf.Name})
				stats.CopiedFiles++
				continue
			}
		}

		ops = append(ops, deltaEntryOp{Op: "put", Name: tf.Name})
		stats.PutFiles++

		fh := tf.FileHeader
		fh.Name = deltaEntryPrefix + tf.Name
		fh.Extra = slices.Clone(tf.Extra)
		fw, err := zw.CreateRaw(&fh)
		if err != nil {
			_ = zw.Close()
			return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: create %q: %w", tf.Name, err)
		}
		if !strings.HasSuffix(tf.Name, "/") {
			raw, err := tf.OpenRaw()
			if err != nil {
				_ = zw.Close()
				return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: open raw %q: %w", tf.Name, err)
			}
			if _, err := io.Copy(fw, raw); err != nil {
				_ = zw.Close()
				return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: copy raw %q: %w", tf.Name, err)
			}
		}
	}

	var manifestBuf bytes.Buffer
	enc := json.NewEncoder(&manifestBuf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(deltaManifest{
		Version:      deltaManifestVersion,
		BaseSHA256:   baseSHA,
		TargetSHA256: targetSHA,
		TargetSize:   targetSize,
		Comment:      targetZR.Comment,
		Entries:      ops,
	}); err != nil {
		_ = zw.Close()
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: encode manifest: %w", err)
	}
	mh := &zip.FileHeader{
		Name:     deltaManifestName,
		Method:   zip.Deflate,
		Modified: time.Unix(0, 0).UTC(),
	}
	mw, err := zw.CreateHeader(mh)
	if err != nil {
		_ = zw.Close()
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: create %s: %w", deltaManifestName, err)
	}
	if _, err := mw.Write(manifestBuf.Bytes()); err != nil {
		_ = zw.Close()
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: write %s: %w", deltaManifestName, err)
	}
	if err := zw.Close(); err != nil {
		return PackDeltaStats{}, fmt.Errorf("assets: dlc delta: close archive: %w", err)
	}
	return stats, nil
}

// InspectPackDelta validates a delta archive's ZIP structure, manifest, and
// limits, returning its declared base/target hashes and entry counts.
func InspectPackDelta(delta io.ReaderAt, deltaSize int64, limits PackLimits) (PackDeltaStats, error) {
	if delta == nil || deltaSize < 0 {
		return PackDeltaStats{}, fmt.Errorf("%w: invalid delta archive", ErrCorruptPack)
	}
	limits = limits.withDefaults()
	if deltaSize > limits.MaxPackBytes {
		return PackDeltaStats{}, fmt.Errorf("%w: delta archive is %d bytes, more than %d", ErrPackTooLarge, deltaSize, limits.MaxPackBytes)
	}
	deltaZR, err := zip.NewReader(delta, deltaSize)
	if err != nil {
		return PackDeltaStats{}, fmt.Errorf("%w: invalid delta zip: %v", ErrCorruptPack, err)
	}
	dm, deltaFiles, err := readDeltaManifest(deltaZR, limits)
	if err != nil {
		return PackDeltaStats{}, err
	}
	stats := PackDeltaStats{
		BaseSHA256:   strings.ToLower(strings.TrimSpace(dm.BaseSHA256)),
		TargetSHA256: strings.ToLower(strings.TrimSpace(dm.TargetSHA256)),
		TargetSize:   dm.TargetSize,
	}
	for _, op := range dm.Entries {
		switch op.Op {
		case "copy":
			stats.CopiedFiles++
		case "put":
			df := deltaFiles[deltaEntryPrefix+op.Name]
			if df == nil {
				return PackDeltaStats{}, fmt.Errorf("%w: delta missing entry %q", ErrCorruptPack, op.Name)
			}
			if strings.HasSuffix(op.Name, "/") && (df.CompressedSize64 != 0 || df.UncompressedSize64 != 0) {
				return PackDeltaStats{}, fmt.Errorf("%w: directory entry %q has non-zero payload", ErrCorruptPack, op.Name)
			}
			stats.PutFiles++
		default:
			return PackDeltaStats{}, fmt.Errorf("%w: unknown delta op %q", ErrCorruptPack, op.Op)
		}
	}
	return stats, nil
}

// ApplyPackDelta reconstructs the target pack archive into dst from base and
// delta, verifying base's SHA-256 before reading entries and verifying the
// reconstructed target's exact size and SHA-256 against the delta manifest.
func ApplyPackDelta(base io.ReaderAt, baseSize int64, delta io.ReaderAt, deltaSize int64, dst io.Writer, limits PackLimits) error {
	if base == nil || delta == nil || dst == nil {
		return errors.New("assets: dlc delta: base, delta, and destination are required")
	}
	if baseSize < 0 || deltaSize < 0 {
		return fmt.Errorf("%w: negative archive size", ErrCorruptPack)
	}
	limits = limits.withDefaults()
	if baseSize > limits.MaxPackBytes {
		return fmt.Errorf("%w: base pack is %d bytes, more than %d", ErrPackTooLarge, baseSize, limits.MaxPackBytes)
	}
	if deltaSize > limits.MaxPackBytes {
		return fmt.Errorf("%w: delta archive is %d bytes, more than %d", ErrPackTooLarge, deltaSize, limits.MaxPackBytes)
	}

	deltaZR, err := zip.NewReader(delta, deltaSize)
	if err != nil {
		return fmt.Errorf("%w: invalid delta zip: %v", ErrCorruptPack, err)
	}
	dm, deltaFiles, err := readDeltaManifest(deltaZR, limits)
	if err != nil {
		return err
	}

	wantBaseSHA, err := decodeSHA256(dm.BaseSHA256)
	if err != nil {
		return fmt.Errorf("%w: delta base sha256: %v", ErrCorruptPack, err)
	}
	wantTargetSHA, err := decodeSHA256(dm.TargetSHA256)
	if err != nil {
		return fmt.Errorf("%w: delta target sha256: %v", ErrCorruptPack, err)
	}

	actualBaseSHA, err := hashReaderAtBytes(base, baseSize)
	if err != nil {
		return fmt.Errorf("%w: read base pack: %v", ErrCorruptPack, err)
	}
	if subtle.ConstantTimeCompare(actualBaseSHA, wantBaseSHA) != 1 {
		return fmt.Errorf("%w: base pack sha256 mismatch", ErrHashMismatch)
	}

	baseZR, err := zip.NewReader(base, baseSize)
	if err != nil {
		return fmt.Errorf("%w: invalid base zip: %v", ErrCorruptPack, err)
	}
	if err := validatePackZip(baseZR, limits); err != nil {
		return err
	}
	baseFiles := make(map[string]*zip.File, len(baseZR.File))
	for _, f := range baseZR.File {
		if _, dup := baseFiles[f.Name]; dup {
			baseFiles[f.Name] = nil
			continue
		}
		baseFiles[f.Name] = f
	}

	outHash := sha256.New()
	lw := &limitedCountingWriter{
		w:     io.MultiWriter(dst, outHash),
		limit: limits.MaxPackBytes,
	}
	zw := zip.NewWriter(lw)
	var totalUnpacked uint64

	for _, op := range dm.Entries {
		switch op.Op {
		case "copy":
			bf := baseFiles[op.Name]
			if bf == nil {
				_ = zw.Close()
				return fmt.Errorf("%w: base pack missing entry %q", ErrCorruptPack, op.Name)
			}
			if strings.HasSuffix(op.Name, "/") && (bf.CompressedSize64 != 0 || bf.UncompressedSize64 != 0) {
				_ = zw.Close()
				return fmt.Errorf("%w: directory entry %q has non-zero payload", ErrCorruptPack, op.Name)
			}
			if bf.UncompressedSize64 > limits.MaxFileBytes {
				_ = zw.Close()
				return fmt.Errorf("%w: entry %q exceeds MaxFileBytes", ErrPackTooLarge, op.Name)
			}
			if bf.UncompressedSize64 > limits.MaxTotalBytes-totalUnpacked {
				_ = zw.Close()
				return fmt.Errorf("%w: reconstructed pack exceeds MaxTotalBytes", ErrPackTooLarge)
			}
			totalUnpacked += bf.UncompressedSize64
			if err := zw.Copy(bf); err != nil {
				_ = zw.Close()
				return fmt.Errorf("assets: dlc delta: copy %q: %w", op.Name, err)
			}

		case "put":
			df := deltaFiles[deltaEntryPrefix+op.Name]
			if df == nil {
				_ = zw.Close()
				return fmt.Errorf("%w: delta archive missing entry %q", ErrCorruptPack, op.Name)
			}
			if strings.HasSuffix(op.Name, "/") && (df.CompressedSize64 != 0 || df.UncompressedSize64 != 0) {
				_ = zw.Close()
				return fmt.Errorf("%w: directory entry %q has non-zero payload", ErrCorruptPack, op.Name)
			}
			if df.UncompressedSize64 > limits.MaxFileBytes {
				_ = zw.Close()
				return fmt.Errorf("%w: entry %q exceeds MaxFileBytes", ErrPackTooLarge, op.Name)
			}
			if df.UncompressedSize64 > limits.MaxTotalBytes-totalUnpacked {
				_ = zw.Close()
				return fmt.Errorf("%w: reconstructed pack exceeds MaxTotalBytes", ErrPackTooLarge)
			}
			totalUnpacked += df.UncompressedSize64
			fh := df.FileHeader
			fh.Name = op.Name
			fh.Extra = slices.Clone(df.Extra)
			fw, err := zw.CreateRaw(&fh)
			if err != nil {
				_ = zw.Close()
				return fmt.Errorf("assets: dlc delta: create %q: %w", op.Name, err)
			}
			if !strings.HasSuffix(op.Name, "/") {
				raw, err := df.OpenRaw()
				if err != nil {
					_ = zw.Close()
					return fmt.Errorf("assets: dlc delta: open raw %q: %w", op.Name, err)
				}
				n, err := io.Copy(fw, io.LimitReader(raw, int64(df.CompressedSize64)+1))
				if err != nil {
					_ = zw.Close()
					return fmt.Errorf("assets: dlc delta: copy raw %q: %w", op.Name, err)
				}
				if uint64(n) != df.CompressedSize64 {
					_ = zw.Close()
					return fmt.Errorf("%w: delta entry %q raw length mismatch", ErrCorruptPack, op.Name)
				}
			}

		default:
			_ = zw.Close()
			return fmt.Errorf("%w: unknown delta op %q", ErrCorruptPack, op.Op)
		}
	}

	if dm.Comment != "" {
		if err := zw.SetComment(dm.Comment); err != nil {
			_ = zw.Close()
			return fmt.Errorf("assets: dlc delta: set comment: %w", err)
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("assets: dlc delta: close output zip: %w", err)
	}

	if lw.written != dm.TargetSize {
		return fmt.Errorf("%w: reconstructed size %d != expected %d", ErrSizeMismatch, lw.written, dm.TargetSize)
	}
	actualTargetSHA := outHash.Sum(nil)
	if subtle.ConstantTimeCompare(actualTargetSHA, wantTargetSHA) != 1 {
		return fmt.Errorf("%w: reconstructed target sha256 %x != expected %x", ErrHashMismatch, actualTargetSHA, wantTargetSHA)
	}
	return nil
}

func readDeltaManifest(deltaZR *zip.Reader, limits PackLimits) (*deltaManifest, map[string]*zip.File, error) {
	if len(deltaZR.File) > limits.MaxEntries+1 {
		return nil, nil, fmt.Errorf("%w: delta archive has %d entries, more than %d", ErrCorruptPack, len(deltaZR.File), limits.MaxEntries+1)
	}
	var manifestFile *zip.File
	files := make(map[string]*zip.File, len(deltaZR.File))
	for _, f := range deltaZR.File {
		if f.Name == deltaManifestName {
			if manifestFile != nil {
				return nil, nil, fmt.Errorf("%w: duplicate %s in delta archive", ErrCorruptPack, deltaManifestName)
			}
			manifestFile = f
			continue
		}
		rel, ok := strings.CutPrefix(f.Name, deltaEntryPrefix)
		if !ok || !validPackEntryName(rel) {
			return nil, nil, fmt.Errorf("%w: unexpected entry %q in delta archive", ErrCorruptPack, f.Name)
		}
		if _, dup := files[f.Name]; dup {
			return nil, nil, fmt.Errorf("%w: duplicate entry %q in delta archive", ErrCorruptPack, f.Name)
		}
		files[f.Name] = f
	}
	if manifestFile == nil {
		return nil, nil, fmt.Errorf("%w: delta archive missing %s", ErrCorruptPack, deltaManifestName)
	}
	manifestCap := min(limits.MaxFileBytes, uint64(maxDeltaManifestSize))
	if manifestFile.UncompressedSize64 > manifestCap {
		return nil, nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrPackTooLarge, deltaManifestName, manifestCap)
	}
	rc, err := manifestFile.Open()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open %s: %v", ErrCorruptPack, deltaManifestName, err)
	}
	raw, err := io.ReadAll(io.LimitReader(rc, int64(manifestCap)+1))
	_ = rc.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: read %s: %v", ErrCorruptPack, deltaManifestName, err)
	}
	if uint64(len(raw)) > manifestCap {
		return nil, nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrPackTooLarge, deltaManifestName, manifestCap)
	}
	var dm deltaManifest
	if err := decodeStrictJSON(raw, &dm); err != nil {
		return nil, nil, fmt.Errorf("%w: parse %s: %v", ErrCorruptPack, deltaManifestName, err)
	}
	if dm.Version != deltaManifestVersion {
		return nil, nil, fmt.Errorf("%w: unsupported delta version %d", ErrCorruptPack, dm.Version)
	}
	if dm.TargetSize < 0 || dm.TargetSize > limits.MaxPackBytes {
		return nil, nil, fmt.Errorf("%w: invalid target size %d", ErrPackTooLarge, dm.TargetSize)
	}
	if _, err := decodeSHA256(dm.BaseSHA256); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid base_sha256: %v", ErrCorruptPack, err)
	}
	if _, err := decodeSHA256(dm.TargetSHA256); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid target_sha256: %v", ErrCorruptPack, err)
	}
	if len(dm.Entries) > limits.MaxEntries {
		return nil, nil, fmt.Errorf("%w: delta declares %d entries, more than %d", ErrCorruptPack, len(dm.Entries), limits.MaxEntries)
	}
	seen := make(map[string]struct{}, len(dm.Entries))
	for _, op := range dm.Entries {
		if !validPackEntryName(op.Name) {
			return nil, nil, fmt.Errorf("%w: unsafe delta entry name %q", ErrCorruptPack, op.Name)
		}
		if _, dup := seen[op.Name]; dup {
			return nil, nil, fmt.Errorf("%w: duplicate delta entry %q", ErrCorruptPack, op.Name)
		}
		seen[op.Name] = struct{}{}
	}
	return &dm, files, nil
}

func validPackEntryName(name string) bool {
	if name == "" || strings.Contains(name, `\`) {
		return false
	}
	trimmed := strings.TrimSuffix(name, "/")
	return trimmed != "" && trimmed != "." && fs.ValidPath(trimmed)
}

func zipFilesIdenticalRaw(a, b *zip.File) (bool, error) {
	if a.Name != b.Name ||
		a.Method != b.Method ||
		a.Flags != b.Flags ||
		a.ModifiedTime != b.ModifiedTime ||
		a.ModifiedDate != b.ModifiedDate ||
		a.CRC32 != b.CRC32 ||
		a.CompressedSize64 != b.CompressedSize64 ||
		a.UncompressedSize64 != b.UncompressedSize64 ||
		a.CreatorVersion != b.CreatorVersion ||
		a.ReaderVersion != b.ReaderVersion ||
		a.ExternalAttrs != b.ExternalAttrs ||
		a.Comment != b.Comment ||
		!bytes.Equal(a.Extra, b.Extra) {
		return false, nil
	}
	if strings.HasSuffix(a.Name, "/") {
		return true, nil
	}
	ra, err := a.OpenRaw()
	if err != nil {
		return false, err
	}
	rb, err := b.OpenRaw()
	if err != nil {
		return false, err
	}
	return streamsEqual(ra, rb)
}

func streamsEqual(a, b io.Reader) (bool, error) {
	bufA := make([]byte, 32*1024)
	bufB := make([]byte, 32*1024)
	for {
		na, errA := io.ReadFull(a, bufA)
		nb, errB := io.ReadFull(b, bufB)
		if errA != nil && errA != io.EOF && errA != io.ErrUnexpectedEOF {
			return false, errA
		}
		if errB != nil && errB != io.EOF && errB != io.ErrUnexpectedEOF {
			return false, errB
		}
		if na != nb || !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		eofA := errA == io.EOF || errA == io.ErrUnexpectedEOF
		eofB := errB == io.EOF || errB == io.ErrUnexpectedEOF
		if eofA || eofB {
			return eofA && eofB, nil
		}
	}
}

func hashReaderAtBytes(r io.ReaderAt, size int64) ([]byte, error) {
	h := sha256.New()
	sr := io.NewSectionReader(r, 0, size)
	n, err := io.Copy(h, sr)
	if err != nil {
		return nil, err
	}
	if n != size {
		return nil, fmt.Errorf("%w: read %d bytes, want %d", ErrSizeMismatch, n, size)
	}
	return h.Sum(nil), nil
}

func hashReaderAt(r io.ReaderAt, size int64) (string, error) {
	sum, err := hashReaderAtBytes(r, size)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum), nil
}

type limitedCountingWriter struct {
	w       io.Writer
	limit   int64
	written int64
}

func (lw *limitedCountingWriter) Write(p []byte) (int, error) {
	if lw.written+int64(len(p)) > lw.limit {
		return 0, fmt.Errorf("%w: reconstructed pack exceeds %d bytes", ErrPackTooLarge, lw.limit)
	}
	n, err := lw.w.Write(p)
	lw.written += int64(n)
	return n, err
}
