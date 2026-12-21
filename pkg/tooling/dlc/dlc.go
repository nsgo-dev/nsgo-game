// Package dlc is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package dlc builds and verifies deterministic downloadable-content packs.
package dlc

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// Definition is the versioned YAML input for a DLC pack.
type Definition struct {
	Version     int      `yaml:"version"`
	ID          string   `yaml:"id"`
	Group       string   `yaml:"group,omitempty"`
	PackVersion string   `yaml:"packVersion"`
	MinBuild    int      `yaml:"minBuild,omitempty"`
	MaxBuild    int      `yaml:"maxBuild,omitempty"`
	Include     []string `yaml:"include,omitempty,flow"`
	Exclude     []string `yaml:"exclude,omitempty,flow"`
}

// CurrentDefinitionVersion is the supported pack definition schema version.
const CurrentDefinitionVersion = 1

// fixDefinition is the fix a definition load error gets when no more specific one applies.
const fixDefinition = "write the pack definition as version: 1 YAML with an id, a packVersion and include globs"

// fixFileComponent is the fix for an id or packVersion that cannot be part of the archive's file name.
const fixFileComponent = "use only letters, digits, '.', '_' and '-', not starting with '.'"

// validFileComponent reports whether s can be part of the archive's file name "<id>-<packVersion>.zip": Build joins it to the output directory, so a separator or a leading dot would write outside it or hide the file.
func validFileComponent(s string) bool {
	if s == "" || s[0] == '.' {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// ParseDefinition parses one strict, versioned YAML pack definition, refusing unknown fields and a second document. An empty include list selects every file ("**"). Its errors are *loaderr.Error values with the line and field at fault.
func ParseDefinition(data []byte) (*Definition, error) {
	d, err := parseDefinition(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixDefinition)
	}
	return d, nil
}

func parseDefinition(data []byte) (*Definition, error) {
	var d Definition
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, loaderr.Errorf("", fixDefinition, "dlc definition: empty document")
		}
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, &loaderr.Error{Line: extra.Line, Column: extra.Column, Problem: "dlc definition: more than one YAML document", Fix: "keep one YAML document in the pack definition"}
	}
	if d.Version != CurrentDefinitionVersion {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version: %d", CurrentDefinitionVersion), "dlc definition: unsupported version %d", d.Version)
	}
	if d.ID == "" {
		return nil, loaderr.Errorf("id", "set id to the pack's identifier", "dlc definition: id is required")
	}
	if d.PackVersion == "" {
		return nil, loaderr.Errorf("packVersion", "set packVersion to the pack's release version", "dlc definition: packVersion is required")
	}
	if !validFileComponent(d.ID) {
		return nil, loaderr.Errorf("id", fixFileComponent, "dlc definition: id %q cannot name the pack archive", d.ID)
	}
	if !validFileComponent(d.PackVersion) {
		return nil, loaderr.Errorf("packVersion", fixFileComponent, "dlc definition: packVersion %q cannot name the pack archive", d.PackVersion)
	}
	if d.MinBuild > 0 && d.MaxBuild > 0 && d.MinBuild > d.MaxBuild {
		return nil, loaderr.Errorf("minBuild", "make minBuild at most maxBuild", "dlc definition: minBuild exceeds maxBuild")
	}
	if len(d.Include) == 0 {
		d.Include = []string{"**"}
	}
	return &d, nil
}

// EncodeDefinition writes a canonical YAML definition.
func EncodeDefinition(d *Definition) ([]byte, error) {
	if d == nil {
		return nil, errors.New("dlc definition: nil definition")
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(d); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// BuildOptions controls Build. Root contains the already-built asset files.
type BuildOptions struct {
	Root       string
	OutputDir  string
	BaseURL    string
	PrivateKey ed25519.PrivateKey
	// Serial sets the monotonic serial written to catalog.json. When zero,
	// Build increments the existing catalog.json serial in OutputDir (starting
	// at 1).
	Serial uint64
}

// BuildResult describes the generated archive, manifest entry, and catalog.
type BuildResult struct {
	PackPath     string
	ManifestPath string
	CatalogPath  string
	Spec         remote.PackSpec
	Catalog      *remote.Catalog
}

// Build creates a deterministic ZIP, merges its entry into manifest.json, and
// writes (and signs when PrivateKey is set) catalog.json in OutputDir.
func Build(d *Definition, opts BuildOptions) (BuildResult, error) {
	if d == nil {
		return BuildResult{}, errors.New("dlc build: nil definition")
	}
	if opts.Root == "" {
		return BuildResult{}, errors.New("dlc build: root is required")
	}
	if opts.OutputDir == "" {
		return BuildResult{}, errors.New("dlc build: output directory is required")
	}
	if !validFileComponent(d.ID) || !validFileComponent(d.PackVersion) {
		return BuildResult{}, fmt.Errorf("dlc build: id %q and packVersion %q must be file name components: %s", d.ID, d.PackVersion, fixFileComponent)
	}
	entries, err := files(opts.Root, d.Include, d.Exclude)
	if err != nil {
		return BuildResult{}, err
	}
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for _, name := range entries {
		data, err := os.ReadFile(filepath.Join(opts.Root, filepath.FromSlash(name)))
		if err != nil {
			return BuildResult{}, fmt.Errorf("read %s: %w", name, err)
		}
		h := &zip.FileHeader{Name: name, Method: zipMethodForEntry(name), Modified: epoch()}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return BuildResult{}, err
		}
		if _, err := w.Write(data); err != nil {
			return BuildResult{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return BuildResult{}, err
	}
	digest := sha256.Sum256(archive.Bytes())
	name := d.ID + "-" + d.PackVersion + ".zip"
	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		return BuildResult{}, err
	}
	packPath := path.Join(opts.OutputDir, name)
	if err := os.WriteFile(filepathFromSlash(packPath), archive.Bytes(), 0o644); err != nil {
		return BuildResult{}, err
	}
	spec := remote.PackSpec{ID: d.ID, Group: d.Group, Version: d.PackVersion, MinBuild: d.MinBuild, MaxBuild: d.MaxBuild, Size: int64(len(archive.Bytes())), SHA256: hex.EncodeToString(digest[:])}
	if len(opts.PrivateKey) != 0 {
		if len(opts.PrivateKey) != ed25519.PrivateKeySize {
			return BuildResult{}, errors.New("dlc build: private key has wrong length")
		}
		spec.Signature = base64.RawStdEncoding.EncodeToString(ed25519.Sign(opts.PrivateKey, digest[:]))
	}
	spec.URL = name
	if opts.BaseURL != "" {
		spec.URL = strings.TrimRight(opts.BaseURL, "/") + "/" + name
	}
	manifestPath := path.Join(opts.OutputDir, "manifest.json")
	catalogPath := path.Join(opts.OutputDir, "catalog.json")
	var (
		packs          []remote.PackSpec
		existingSerial uint64
	)
	if oldCatBytes, err := os.ReadFile(filepathFromSlash(catalogPath)); err == nil {
		oldCat, err := remote.ParseCatalog(oldCatBytes)
		if err != nil {
			return BuildResult{}, fmt.Errorf("read %s: %w", catalogPath, err)
		}
		packs = oldCat.Packs
		existingSerial = oldCat.Serial
	} else if !errors.Is(err, os.ErrNotExist) {
		return BuildResult{}, fmt.Errorf("read %s: %w", catalogPath, err)
	} else if old, err := os.ReadFile(filepathFromSlash(manifestPath)); err == nil {
		packs, err = remote.ParsePackManifest(old)
		if err != nil {
			return BuildResult{}, fmt.Errorf("read %s: %w", manifestPath, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return BuildResult{}, fmt.Errorf("read %s: %w", manifestPath, err)
	}
	serial := opts.Serial
	if serial == 0 {
		if existingSerial == math.MaxUint64 {
			return BuildResult{}, errors.New("dlc build: catalog serial overflow")
		}
		serial = existingSerial + 1
	} else if existingSerial > 0 && serial < existingSerial {
		return BuildResult{}, fmt.Errorf("dlc build: serial %d is lower than existing catalog serial %d", serial, existingSerial)
	}
	filtered := make([]remote.PackSpec, 0, len(packs)+1)
	for _, p := range packs {
		if p.ID != spec.ID {
			filtered = append(filtered, p)
		}
	}
	filtered = append(filtered, spec)
	slices.SortFunc(filtered, func(a, b remote.PackSpec) int { return strings.Compare(a.ID, b.ID) })
	manifest, err := json.MarshalIndent(remote.PackManifest{Packs: filtered}, "", "  ")
	if err != nil {
		return BuildResult{}, err
	}
	manifest = append(manifest, '\n')
	if err := os.WriteFile(filepathFromSlash(manifestPath), manifest, 0o644); err != nil {
		return BuildResult{}, err
	}
	cat := &remote.Catalog{
		Version: remote.CatalogVersion,
		Serial:  serial,
		Packs:   filtered,
	}
	if len(opts.PrivateKey) != 0 {
		if _, err := remote.SignCatalog(opts.PrivateKey, cat); err != nil {
			return BuildResult{}, err
		}
	}
	catalogBytes, err := remote.EncodeCatalog(cat)
	if err != nil {
		return BuildResult{}, err
	}
	if err := os.WriteFile(filepathFromSlash(catalogPath), catalogBytes, 0o644); err != nil {
		return BuildResult{}, err
	}
	return BuildResult{
		PackPath:     packPath,
		ManifestPath: manifestPath,
		CatalogPath:  catalogPath,
		Spec:         spec,
		Catalog:      cat,
	}, nil
}

// Verify checks a catalog.json or manifest.json file and every archive it lists.
// When publicKey is non-empty, Verify checks the catalog's Ed25519 signature (for
// catalogs) and per-pack signatures (for manifests, and for catalog entries that
// include one). publicKey may be nil to skip signature verification.
func Verify(manifestPath string, publicKey ed25519.PublicKey) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var (
		packs     []remote.PackSpec
		isCatalog = isCatalogDocument(manifestPath, data)
	)
	if isCatalog {
		cat, err := remote.ParseCatalog(data)
		if err != nil {
			return err
		}
		if len(publicKey) > 0 {
			if err := remote.VerifyCatalog(publicKey, cat); err != nil {
				return err
			}
		}
		packs = cat.Packs
	} else {
		packs, err = remote.ParsePackManifest(data)
		if err != nil {
			return err
		}
	}
	base := filepath.Dir(manifestPath)
	for _, spec := range packs {
		if spec.URL == "" {
			return fmt.Errorf("pack %q has no url", spec.ID)
		}
		name := path.Base(spec.URL)
		if name == ".." || strings.Contains(name, "\\") {
			return fmt.Errorf("pack %q: url %q does not end in an archive file name", spec.ID, spec.URL)
		}
		archive, err := os.ReadFile(filepath.Join(base, name))
		if err != nil {
			return fmt.Errorf("pack %q: %w", spec.ID, err)
		}
		if spec.Size > 0 && int64(len(archive)) != spec.Size {
			return fmt.Errorf("pack %q: size mismatch", spec.ID)
		}
		digest := sha256.Sum256(archive)
		want, err := hex.DecodeString(spec.SHA256)
		if err != nil || len(want) != sha256.Size || !bytes.Equal(want, digest[:]) {
			return fmt.Errorf("pack %q: sha256 mismatch", spec.ID)
		}
		if len(publicKey) > 0 && (!isCatalog || strings.TrimSpace(spec.Signature) != "") {
			sig, err := decodeKey(spec.Signature)
			if err != nil || !ed25519.Verify(publicKey, digest[:], sig) {
				return fmt.Errorf("pack %q: signature invalid", spec.ID)
			}
		}
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return fmt.Errorf("pack %q: archive corrupt", spec.ID)
		}
		for _, f := range zr.File {
			// A directory entry ends in a slash; any name with an empty, "." or ".." element, a leading slash or a backslash could escape the mount.
			if name := strings.TrimSuffix(f.Name, "/"); !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") {
				return fmt.Errorf("pack %q: unsafe entry %q", spec.ID, f.Name)
			}
		}
		for _, delta := range spec.Deltas {
			if delta.URL == "" {
				return fmt.Errorf("pack %q delta %q has no url", spec.ID, delta.BaseVersion)
			}
			dName := path.Base(delta.URL)
			if dName == ".." || strings.Contains(dName, "\\") {
				return fmt.Errorf("pack %q delta %q: url %q does not end in an archive file name", spec.ID, delta.BaseVersion, delta.URL)
			}
			deltaBytes, err := os.ReadFile(filepath.Join(base, dName))
			if err != nil {
				return fmt.Errorf("pack %q delta %q: %w", spec.ID, delta.BaseVersion, err)
			}
			if delta.Size > 0 && int64(len(deltaBytes)) != delta.Size {
				return fmt.Errorf("pack %q delta %q: size mismatch", spec.ID, delta.BaseVersion)
			}
			dDigest := sha256.Sum256(deltaBytes)
			dWant, err := hex.DecodeString(delta.SHA256)
			if err != nil || len(dWant) != sha256.Size || !bytes.Equal(dWant, dDigest[:]) {
				return fmt.Errorf("pack %q delta %q: sha256 mismatch", spec.ID, delta.BaseVersion)
			}
			stats, err := remote.InspectPackDelta(bytes.NewReader(deltaBytes), int64(len(deltaBytes)), remote.DefaultPackLimits())
			if err != nil {
				return fmt.Errorf("pack %q delta %q: %w", spec.ID, delta.BaseVersion, err)
			}
			if !strings.EqualFold(stats.BaseSHA256, strings.TrimSpace(delta.BaseSHA256)) {
				return fmt.Errorf("pack %q delta %q: base_sha256 mismatch", spec.ID, delta.BaseVersion)
			}
			if !strings.EqualFold(stats.TargetSHA256, strings.TrimSpace(spec.SHA256)) {
				return fmt.Errorf("pack %q delta %q: target_sha256 mismatch", spec.ID, delta.BaseVersion)
			}
			if spec.Size > 0 && stats.TargetSize != spec.Size {
				return fmt.Errorf("pack %q delta %q: target size mismatch", spec.ID, delta.BaseVersion)
			}
		}
	}
	return nil
}

func isCatalogDocument(filePath string, data []byte) bool {
	if strings.EqualFold(filepath.Base(filePath), "catalog.json") {
		return true
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return false
	}
	if _, ok := obj["serial"]; ok {
		return true
	}
	if _, ok := obj["version"]; ok {
		return true
	}
	if _, ok := obj["signature"]; ok {
		return true
	}
	return false
}

func decodeKey(s string) ([]byte, error) {
	if b, err := hex.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func files(root string, include, exclude []string) ([]string, error) {
	var out []string
	err := fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if matches(name, include) && !matches(name, exclude) {
			out = append(out, path.Clean(name))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func matches(name string, patterns []string) bool {
	for _, p := range patterns {
		if glob(p, name) {
			return true
		}
	}
	return false
}
func glob(pattern, name string) bool {
	var b strings.Builder
	b.WriteByte('^')
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '*' && i+2 < len(pattern) && pattern[i+1] == '*' && pattern[i+2] == '/' {
			i += 2
			b.WriteString("(?:.*/)?")
			continue
		}
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				b.WriteString(".*")
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteByte('.')
		default:
			b.WriteString(regexp.QuoteMeta(string(pattern[i])))
		}
	}
	b.WriteByte('$')
	ok, _ := regexp.MatchString(b.String(), name)
	return ok
}
func filepathFromSlash(s string) string { return strings.ReplaceAll(s, "/", string(os.PathSeparator)) }
func epoch() (t time.Time)              { return time.Unix(0, 0).UTC() }

// zipMethodForEntry chooses zip.Store for already-compressed media and archive
// extensions so Build avoids wasting CPU and inflating pre-compressed assets.
func zipMethodForEntry(name string) uint16 {
	switch strings.ToLower(path.Ext(name)) {
	case ".ktx2", ".png", ".jpg", ".jpeg", ".webp", ".avif", ".dds", ".gif",
		".aac", ".m4a", ".mp3", ".ogg", ".opus", ".flac", ".mp4", ".webm",
		".glb", ".gz", ".zst", ".br", ".zip":
		return zip.Store
	default:
		return zip.Deflate
	}
}
