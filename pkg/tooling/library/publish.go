package library

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	pluginmanifest "github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"golang.org/x/mod/modfile"
)

// PublishPackOptions configures BuildPackEntry and PublishPack. Source is required; each pointer metadata field sets or clears the corresponding optional field when non-nil and preserves an existing index entry's value when nil.
type PublishPackOptions struct {
	// Source is the pack's directory in the index: a slash-separated path relative to the index's directory that stays inside it, or an https URL without credentials, query or fragment.
	Source string
	// Tags, when non-nil, sets the pack entry's search tags (an empty slice clears them).
	Tags *[]string
	// Authors, when non-nil, sets the pack entry's authors (version 2; an empty slice clears them).
	Authors *[]string
	// Homepage, when non-nil, sets the pack entry's homepage URL (version 2; an empty string clears it).
	Homepage *string
	// Icon, when non-nil, sets the pack entry's icon URL (version 2; an empty string clears it).
	Icon *string
	// Screenshots, when non-nil, sets the pack entry's screenshot URLs (version 2; an empty slice clears them).
	Screenshots *[]string
}

// PublishPluginOptions configures BuildPluginEntry and PublishPlugin. Version is required; each pointer metadata field overrides plugin.yaml or an existing index entry when non-nil.
type PublishPluginOptions struct {
	// Version is the semantic version of the plugin's Go module to list, such as "1.2.0" (a leading "v" is stripped).
	Version string
	// Tags, when non-nil, sets the plugin entry's search tags (an empty slice clears them).
	Tags *[]string
	// Authors, when non-nil, overrides plugin.yaml's authors (an empty slice clears them).
	Authors *[]string
	// Homepage, when non-nil, overrides plugin.yaml's repository URL (an empty string clears it).
	Homepage *string
	// Icon, when non-nil, sets the plugin entry's icon URL (an empty string clears it).
	Icon *string
	// Screenshots, when non-nil, sets the plugin entry's screenshot URLs (an empty slice clears them).
	Screenshots *[]string
}

// PublishResult describes the entry PublishPack or PublishPlugin built and the resulting validated index.
type PublishResult struct {
	// Kind is "pack" or "plugin".
	Kind string
	// Name is the pack's or plugin's name.
	Name string
	// Version is the pack's packVersion or the plugin's version.
	Version string
	// Digest is the pack's sha256 or the plugin's manifestSHA256.
	Digest string
	// Target is the pack's source or the plugin's Go module path.
	Target string
	// Updated reports whether an existing entry was replaced rather than a new one inserted.
	Updated bool
	// SignatureCleared reports whether updating a signed pack's kind, version or digest cleared its existing publisher signature.
	SignatureCleared bool
	// Index is the updated index, validated with ValidateIndex.
	Index *Index
	// Encoded is EncodeIndex(Index), the deterministic YAML to write to the index file.
	Encoded []byte
}

// BuildPackEntry reads and validates the pack in dir of fsys, computes its digest, and builds a validated index Entry from its pack.yaml and opts.
func BuildPackEntry(fsys fs.FS, dir string, opts PublishPackOptions) (Entry, error) {
	if fsys == nil {
		return Entry{}, loaderr.Errorf("", "pass a non-nil fs.FS to BuildPackEntry", "library: nil filesystem")
	}
	p, err := ReadPack(fsys, dir)
	if err != nil {
		return Entry{}, err
	}
	m := p.Manifest
	e := Entry{
		Name:        m.Name,
		Kind:        m.Kind,
		PackVersion: m.PackVersion,
		Description: m.Description,
		License:     m.License,
		Source:      opts.Source,
		SHA256:      p.Digest(),
	}
	if opts.Tags != nil {
		e.Tags = slices.Clone(*opts.Tags)
	}
	if opts.Authors != nil {
		e.Authors = slices.Clone(*opts.Authors)
	}
	if opts.Homepage != nil {
		e.Homepage = *opts.Homepage
	}
	if opts.Icon != nil {
		e.Icon = *opts.Icon
	}
	if opts.Screenshots != nil {
		e.Screenshots = slices.Clone(*opts.Screenshots)
	}
	if err := validateEntry("packs[0]", 0, &e); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// BuildPluginEntry reads and validates the Go plugin module in dir of fsys (its plugin.yaml, its go.mod module path and its declared entry directories), hashes the raw plugin.yaml bytes, and builds a validated PluginEntry from the manifest and opts.
func BuildPluginEntry(fsys fs.FS, dir string, opts PublishPluginOptions) (PluginEntry, error) {
	if fsys == nil {
		return PluginEntry{}, loaderr.Errorf("", "pass a non-nil fs.FS to BuildPluginEntry", "library: nil filesystem")
	}
	manifestPath := pluginmanifest.FileName
	if dir != "" && dir != "." {
		manifestPath = path.Join(dir, pluginmanifest.FileName)
	}
	raw, err := readLimited(fsys, manifestPath)
	if err != nil {
		return PluginEntry{}, fmt.Errorf("library: %w", err)
	}
	m, err := pluginmanifest.Parse(raw)
	if err != nil {
		return PluginEntry{}, loaderr.WithFile(err, manifestPath)
	}
	if err := checkPluginGoMod(fsys, dir, m.Module); err != nil {
		return PluginEntry{}, err
	}
	if err := checkPluginEntryDirs(fsys, dir, m); err != nil {
		return PluginEntry{}, err
	}
	if m.Description == "" {
		return PluginEntry{}, loaderr.Errorf("description", "set description in plugin.yaml before publishing to a library index", "library: %s: description is required to publish plugin %q", manifestPath, m.Name)
	}
	if m.License == "" {
		return PluginEntry{}, loaderr.Errorf("license", "set license in plugin.yaml to an SPDX expression such as MIT before publishing to a library index", "library: %s: license is required to publish plugin %q", manifestPath, m.Name)
	}
	ver := strings.TrimPrefix(opts.Version, "v")
	if ver == "" {
		return PluginEntry{}, loaderr.Errorf("version", "set version to the plugin module version, such as 1.2.0", "library: plugin %s: version is required", m.Name)
	}
	sum := sha256.Sum256(raw)
	e := PluginEntry{
		Name:           m.Name,
		Module:         m.Module,
		Version:        ver,
		Engine:         m.Engine,
		Description:    m.Description,
		License:        m.License,
		Authors:        slices.Clone(m.Authors),
		Homepage:       m.Repository,
		ManifestSHA256: hex.EncodeToString(sum[:]),
	}
	if opts.Tags != nil {
		e.Tags = slices.Clone(*opts.Tags)
	}
	if opts.Authors != nil {
		e.Authors = slices.Clone(*opts.Authors)
	}
	if opts.Homepage != nil {
		e.Homepage = *opts.Homepage
	}
	if opts.Icon != nil {
		e.Icon = *opts.Icon
	}
	if opts.Screenshots != nil {
		e.Screenshots = slices.Clone(*opts.Screenshots)
	}
	if err := validatePluginEntry("plugins[0]", 0, &e); err != nil {
		return PluginEntry{}, err
	}
	return e, nil
}

// PublishPack builds a pack entry from dir in fsys and inserts or updates it in a copy of idx without mutating idx. An existing entry with the same name is replaced in place, preserving any optional metadata fields left nil in opts and keeping an existing publisher signature when the signed fields (name, kind, packVersion, sha256) did not change; a new entry is inserted in sorted name order. If the entry uses version 2 fields, the returned index's version is raised to IndexVersion.
func PublishPack(idx *Index, fsys fs.FS, dir string, opts PublishPackOptions) (*PublishResult, error) {
	entry, err := BuildPackEntry(fsys, dir, opts)
	if err != nil {
		return nil, err
	}
	next := cloneIndex(idx)
	existingIdx := slices.IndexFunc(next.Packs, func(e Entry) bool { return e.Name == entry.Name })
	var updated, sigCleared bool
	if existingIdx >= 0 {
		prev := next.Packs[existingIdx]
		if opts.Tags == nil {
			entry.Tags = slices.Clone(prev.Tags)
		}
		if opts.Authors == nil {
			entry.Authors = slices.Clone(prev.Authors)
		}
		if opts.Homepage == nil {
			entry.Homepage = prev.Homepage
		}
		if opts.Icon == nil {
			entry.Icon = prev.Icon
		}
		if opts.Screenshots == nil {
			entry.Screenshots = slices.Clone(prev.Screenshots)
		}
		entry.Review = prev.Review
		if prev.Publisher != "" || prev.Certificate != "" || prev.Signature != "" {
			if prev.Kind == entry.Kind && prev.PackVersion == entry.PackVersion && prev.SHA256 == entry.SHA256 {
				entry.Publisher = prev.Publisher
				entry.Certificate = prev.Certificate
				entry.Signature = prev.Signature
			} else {
				sigCleared = true
			}
		}
		next.Packs[existingIdx] = entry
		updated = true
	} else {
		pos := len(next.Packs)
		for i, existing := range next.Packs {
			if existing.Name > entry.Name {
				pos = i
				break
			}
		}
		next.Packs = slices.Insert(next.Packs, pos, entry)
	}
	if next.Version < IndexVersion && packNeedsV2(&entry) {
		next.Version = IndexVersion
	}
	encoded, err := EncodeIndex(next)
	if err != nil {
		return nil, err
	}
	return &PublishResult{
		Kind:             "pack",
		Name:             entry.Name,
		Version:          entry.PackVersion,
		Digest:           entry.SHA256,
		Target:           entry.Source,
		Updated:          updated,
		SignatureCleared: sigCleared,
		Index:            next,
		Encoded:          encoded,
	}, nil
}

// PublishPlugin builds a plugin entry from dir in fsys and inserts or updates it in a copy of idx without mutating idx, setting the returned index's version to IndexVersion. An existing plugin entry with the same name is replaced in place, preserving any optional metadata fields not set by plugin.yaml or opts; a new entry is inserted in sorted name order.
func PublishPlugin(idx *Index, fsys fs.FS, dir string, opts PublishPluginOptions) (*PublishResult, error) {
	entry, err := BuildPluginEntry(fsys, dir, opts)
	if err != nil {
		return nil, err
	}
	next := cloneIndex(idx)
	next.Version = IndexVersion
	existingIdx := slices.IndexFunc(next.Plugins, func(e PluginEntry) bool { return e.Name == entry.Name })
	var updated bool
	if existingIdx >= 0 {
		prev := next.Plugins[existingIdx]
		if opts.Tags == nil {
			entry.Tags = slices.Clone(prev.Tags)
		}
		if opts.Authors == nil && len(entry.Authors) == 0 {
			entry.Authors = slices.Clone(prev.Authors)
		}
		if opts.Homepage == nil && entry.Homepage == "" {
			entry.Homepage = prev.Homepage
		}
		if opts.Icon == nil {
			entry.Icon = prev.Icon
		}
		if opts.Screenshots == nil {
			entry.Screenshots = slices.Clone(prev.Screenshots)
		}
		next.Plugins[existingIdx] = entry
		updated = true
	} else {
		pos := len(next.Plugins)
		for i, existing := range next.Plugins {
			if existing.Name > entry.Name {
				pos = i
				break
			}
		}
		next.Plugins = slices.Insert(next.Plugins, pos, entry)
	}
	encoded, err := EncodeIndex(next)
	if err != nil {
		return nil, err
	}
	return &PublishResult{
		Kind:    "plugin",
		Name:    entry.Name,
		Version: entry.Version,
		Digest:  entry.ManifestSHA256,
		Target:  entry.Module,
		Updated: updated,
		Index:   next,
		Encoded: encoded,
	}, nil
}

// checkPluginGoMod verifies that dir in fsys contains a go.mod whose module path matches wantModule.
func checkPluginGoMod(fsys fs.FS, dir, wantModule string) error {
	goModPath := "go.mod"
	if dir != "" && dir != "." {
		goModPath = path.Join(dir, "go.mod")
	}
	data, err := readLimited(fsys, goModPath)
	if err != nil {
		return fmt.Errorf("library: plugin module %s: %w", wantModule, err)
	}
	f, err := modfile.ParseLax(goModPath, data, nil)
	if err != nil {
		return fmt.Errorf("library: %s: %w", goModPath, err)
	}
	if f.Module == nil || f.Module.Mod.Path == "" {
		return fmt.Errorf("library: %s has no module directive", goModPath)
	}
	if f.Module.Mod.Path != wantModule {
		return fmt.Errorf("library: %s declares module %q, but %s declares %q", goModPath, f.Module.Mod.Path, pluginmanifest.FileName, wantModule)
	}
	return nil
}

// checkPluginEntryDirs verifies that every Go entry package named in m.Entries has a directory inside dir in fsys.
func checkPluginEntryDirs(fsys fs.FS, dir string, m pluginmanifest.Manifest) error {
	var pkgs []string
	if m.Entries.Runtime != "" {
		pkgs = append(pkgs, m.Entries.Runtime)
	}
	if m.Entries.Editor != "" {
		pkgs = append(pkgs, m.Entries.Editor)
	}
	for _, cli := range m.Entries.CLI {
		pkgs = append(pkgs, cli.Package)
	}
	for _, pkg := range pkgs {
		rel := strings.TrimPrefix(pkg, m.Module)
		rel = strings.TrimPrefix(rel, "/")
		target := dir
		if target == "" {
			target = "."
		}
		if rel != "" {
			target = path.Join(target, rel)
		}
		info, err := fs.Stat(fsys, target)
		if err != nil {
			return fmt.Errorf("library: plugin %s: entry package %s directory %s: %w", m.Name, pkg, target, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("library: plugin %s: entry package %s path %s is not a directory", m.Name, pkg, target)
		}
	}
	return nil
}

// packNeedsV2 reports whether e sets any field that requires index version 2.
func packNeedsV2(e *Entry) bool {
	return entryV2Field(e) != "" || e.Publisher != "" || e.Certificate != "" || e.Signature != "" || e.Review != ""
}

// cloneIndex returns a deep copy of idx, or a fresh version 2 Index when idx is nil.
func cloneIndex(idx *Index) *Index {
	if idx == nil {
		return &Index{Version: IndexVersion}
	}
	cp := &Index{
		Version:    idx.Version,
		Publishers: slices.Clone(idx.Publishers),
		Packs:      make([]Entry, len(idx.Packs)),
		Plugins:    make([]PluginEntry, len(idx.Plugins)),
	}
	if cp.Version == 0 {
		cp.Version = IndexVersion
	}
	for i, p := range idx.Packs {
		p.Tags = slices.Clone(p.Tags)
		p.Authors = slices.Clone(p.Authors)
		p.Screenshots = slices.Clone(p.Screenshots)
		cp.Packs[i] = p
	}
	for i, p := range idx.Plugins {
		p.Tags = slices.Clone(p.Tags)
		p.Authors = slices.Clone(p.Authors)
		p.Screenshots = slices.Clone(p.Screenshots)
		cp.Plugins[i] = p
	}
	return cp
}
