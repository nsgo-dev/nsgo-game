package library

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/semver"
	pluginmanifest "github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/module"
)

// IndexFileName is the index's file name, which Open reads from a directory.
const IndexFileName = "index.yaml"

// IndexVersion is the newest index schema version, which a new index states: version 2 adds the plugins list, the publishers list, the packs' optional authors, homepage, icon and screenshots, and the packs' publisher, certificate, signature and review.
const IndexVersion = 2

// IndexMinVersion is the oldest index schema version ParseIndex reads; an index keeps the version it was read with, and EncodeIndex writes it back.
const IndexMinVersion = 1

// IndexSchemaURL is where the JSON Schema of version 1 library indexes is published. EncodeIndex names it, or IndexSchemaURLV2 for a version 2 index, in a yaml-language-server comment on the index's first line, so editors and AI tools validate and complete it as it is written.
const IndexSchemaURL = "https://nsgo.games/schemas/library.v1.json"

// IndexSchemaComment is the first line EncodeIndex writes for a version 1 index: a YAML comment that points a YAML language server at IndexSchemaURL. ParseIndex ignores it like any other comment.
const IndexSchemaComment = "# yaml-language-server: $schema=" + IndexSchemaURL

// IndexSchemaURLV2 is where the JSON Schema of version 2 library indexes is published.
const IndexSchemaURLV2 = "https://nsgo.games/schemas/library.v2.json"

// IndexSchemaCommentV2 is the first line EncodeIndex writes for a version 2 index, pointing a YAML language server at IndexSchemaURLV2.
const IndexSchemaCommentV2 = "# yaml-language-server: $schema=" + IndexSchemaURLV2

// DefaultIndex is the shared library's index, in this repository's library directory, which the game library command reads unless told otherwise.
const DefaultIndex = "https://raw.githubusercontent.com/nsgo-dev/nsgo-game/main/library/index.yaml"

// Index is a library's versioned index file.
type Index struct {
	// Version is the schema version: IndexMinVersion (1) or IndexVersion (2).
	Version int `yaml:"version" schema:"required"`
	// Publishers are the publishers whose root keys the signed entries are checked against, in the order the index lists them (version 2).
	Publishers []Publisher `yaml:"publishers,omitempty"`
	// Packs are the library's packs, in the order the index lists them.
	Packs []Entry `yaml:"packs,omitempty"`
	// Plugins are the Go plugins the library lists, in the order the index lists them (version 2). An entry holds a plugin's metadata only: its code stays in the author's Go module, which game plugin add fetches.
	Plugins []PluginEntry `yaml:"plugins,omitempty"`
}

// Entry is one pack of a library.
type Entry struct {
	// Name identifies the pack, as project.ValidatePackName accepts it; it is unique in the index and equals the name in the pack's manifest.
	Name string `yaml:"name" schema:"required"`
	// Kind is one of project.PackKinds and equals the manifest's.
	Kind string `yaml:"kind" schema:"required"`
	// PackVersion is the version the index offers, which equals the manifest's.
	PackVersion string `yaml:"packVersion" schema:"required"`
	// Description says in one line what the pack holds.
	Description string `yaml:"description" schema:"required"`
	// Tags are lower-case words a search also matches, such as 2d or tiles.
	Tags []string `yaml:"tags,omitempty,flow"`
	// License is the license of the pack's files, as an SPDX identifier such as CC0-1.0 or MIT.
	License string `yaml:"license" schema:"required"`
	// Authors name the people or organizations who made the pack (version 2).
	Authors []string `yaml:"authors,omitempty,flow"`
	// Homepage is an http or https URL of a page about the pack (version 2).
	Homepage string `yaml:"homepage,omitempty"`
	// Icon is an https URL of a square image that represents the pack (version 2).
	Icon string `yaml:"icon,omitempty"`
	// Screenshots are https URLs of images that show the pack (version 2).
	Screenshots []string `yaml:"screenshots,omitempty"`
	// Source is the directory holding the pack's pack.yaml: a slash-separated path relative to the index's directory that stays inside it, or an absolute https URL.
	Source string `yaml:"source" schema:"required"`
	// SHA256 is the pack's digest (Digest), 64 lower-case hexadecimal digits; a fetched pack whose digest differs is refused.
	SHA256 string `yaml:"sha256" schema:"required"`
	// Publisher is the ID of the publisher, listed under publishers, whose release key signed the entry (version 2). It is set together with certificate and signature, and all three are empty for an unsigned entry.
	Publisher string `yaml:"publisher,omitempty"`
	// Certificate is the base64 certificate in which the publisher's root certifies the release key that signed the entry, as game library keygen writes it (version 2).
	Certificate string `yaml:"certificate,omitempty"`
	// Signature is the base64 signature of the release key over the entry's publisher, name, kind, version and digest, as game library sign writes it (version 2). The display metadata (description, tags, license, authors, homepage, icon and screenshots) is not signed.
	Signature string `yaml:"signature,omitempty"`
	// Review is the entry's review tier, one of ReviewTiers (version 2). Only the official index's tier counts; Library.Review shows every other index's entries as community.
	Review string `yaml:"review,omitempty" schema:"enum=official|reviewed|community"`
}

// PluginEntry is one Go plugin of a library (version 2): what a search shows of it, the module to fetch it from and the digest of the plugin.yaml that module must hold.
type PluginEntry struct {
	// Name is the plugin's name, as manifest.ValidateName accepts it; it is unique among the index's plugins and equals the name in the plugin's plugin.yaml.
	Name string `yaml:"name" schema:"required"`
	// Module is the plugin's Go module path, which equals the module in its plugin.yaml; it is unique among the index's plugins.
	Module string `yaml:"module" schema:"required"`
	// Version is the latest version of the module the index offers, a semantic version without a leading v, such as 1.2.0; the version a project builds with stays the one its go.mod requires.
	Version string `yaml:"version" schema:"required"`
	// Engine is the semantic version constraint on github.com/nsgo-dev/nsgo-game that the plugin's plugin.yaml states at Version, such as ">=0.4.0 <0.5.0".
	Engine string `yaml:"engine" schema:"required"`
	// Description says in one line what the plugin does.
	Description string `yaml:"description" schema:"required"`
	// Tags are lower-case words a search also matches, such as gameplay or editor.
	Tags []string `yaml:"tags,omitempty,flow"`
	// License is the plugin's license, as an SPDX expression such as MIT.
	License string `yaml:"license" schema:"required"`
	// Authors name the people or organizations who maintain the plugin.
	Authors []string `yaml:"authors,omitempty,flow"`
	// Homepage is an http or https URL of a page about the plugin.
	Homepage string `yaml:"homepage,omitempty"`
	// Icon is an https URL of a square image that represents the plugin.
	Icon string `yaml:"icon,omitempty"`
	// Screenshots are https URLs of images that show the plugin.
	Screenshots []string `yaml:"screenshots,omitempty"`
	// ManifestSHA256 is the SHA-256 of the plugin's plugin.yaml at Version, 64 lower-case hexadecimal digits, so a fetched module whose manifest differs is refused.
	ManifestSHA256 string `yaml:"manifestSHA256" schema:"required"`
}

// ParseIndex decodes a YAML index and validates it. Unknown fields and trailing YAML documents are refused.
func ParseIndex(data []byte) (*Index, error) {
	var idx Index
	if err := decodeStrict(data, &idx); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("library: index: %w", err), "", data, "check the YAML syntax and field names in the library index")
	}
	if err := ValidateIndex(&idx); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &idx, nil
}

// EncodeIndex validates idx and serializes it as deterministic 2-space YAML that ParseIndex reads back unchanged, in idx's own version, under the schema comment of that version.
func EncodeIndex(idx *Index) ([]byte, error) {
	if err := ValidateIndex(idx); err != nil {
		return nil, err
	}
	comment := IndexSchemaCommentV2
	if idx.Version == 1 {
		comment = IndexSchemaComment
	}
	return encode(comment, idx)
}

// ValidateIndex checks that idx conforms to the schema of its version: version 1 holds packs without the optional metadata version 2 added, and version 2 adds plugins and that metadata.
func ValidateIndex(idx *Index) error {
	if idx == nil {
		return loaderr.Errorf("", "pass a non-nil *library.Index to ValidateIndex", "library: nil index")
	}
	if idx.Version < IndexMinVersion || idx.Version > IndexVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the library index", IndexVersion), "library: index: unsupported version %d (want %d to %d)", idx.Version, IndexMinVersion, IndexVersion)
	}
	if idx.Version == 1 && len(idx.Publishers) > 0 {
		return loaderr.Errorf("publishers", "set version: 2 to list publishers", "library: index: version 1 has no publishers")
	}
	publishers := make(map[string]struct{}, len(idx.Publishers))
	for i := range idx.Publishers {
		p := &idx.Publishers[i]
		pPath := fmt.Sprintf("publishers[%d]", i)
		if err := validatePublisher(pPath, p); err != nil {
			return err
		}
		if _, dup := publishers[p.ID]; dup {
			return loaderr.Errorf(pPath+".id", "give each publisher in the index a unique id", "library: index: publisher %q is listed twice", p.ID)
		}
		publishers[p.ID] = struct{}{}
	}
	names := make(map[string]struct{}, len(idx.Packs))
	for i := range idx.Packs {
		e := &idx.Packs[i]
		pPath := fmt.Sprintf("packs[%d]", i)
		if err := validateEntry(pPath, i, e); err != nil {
			return err
		}
		if idx.Version == 1 {
			if field := entryV2Field(e); field != "" {
				return loaderr.Errorf(pPath+"."+field, "set version: 2 at the top of the library index, or remove "+field, "library: index: pack %d: %s: %s needs index version 2", i, e.Name, field)
			}
		}
		if err := validateEntryTrust(pPath, idx.Version, e, publishers); err != nil {
			return err
		}
		if _, dup := names[e.Name]; dup {
			return loaderr.Errorf(pPath+".name", "give each pack in the index a unique name", "library: index: pack %q is listed twice", e.Name)
		}
		names[e.Name] = struct{}{}
	}
	if idx.Version == 1 && len(idx.Plugins) > 0 {
		return loaderr.Errorf("plugins", "set version: 2 at the top of the library index, or remove plugins", "library: index: plugins needs index version 2")
	}
	pluginNames := make(map[string]struct{}, len(idx.Plugins))
	modules := make(map[string]struct{}, len(idx.Plugins))
	for i := range idx.Plugins {
		e := &idx.Plugins[i]
		pPath := fmt.Sprintf("plugins[%d]", i)
		if err := validatePluginEntry(pPath, i, e); err != nil {
			return err
		}
		if _, dup := pluginNames[e.Name]; dup {
			return loaderr.Errorf(pPath+".name", "give each plugin in the index a unique name", "library: index: plugin %q is listed twice", e.Name)
		}
		pluginNames[e.Name] = struct{}{}
		if _, dup := modules[e.Module]; dup {
			return loaderr.Errorf(pPath+".module", "list each Go module once among the index's plugins", "library: index: plugin %s: module %s is listed twice", e.Name, e.Module)
		}
		modules[e.Module] = struct{}{}
	}
	return nil
}

// entryV2Field names the first field version 2 added that e sets, or returns "".
func entryV2Field(e *Entry) string {
	switch {
	case len(e.Authors) > 0:
		return "authors"
	case e.Homepage != "":
		return "homepage"
	case e.Icon != "":
		return "icon"
	case len(e.Screenshots) > 0:
		return "screenshots"
	}
	return ""
}

func validateEntry(pPath string, idx int, e *Entry) error {
	if err := project.ValidatePackName(e.Name); err != nil {
		return loaderr.Errorf(pPath+".name", "set name to a valid lowercase pack name (letters, digits, hyphens)", "library: index: pack %d: %w", idx, err)
	}
	if err := validateKind(e.Kind); err != nil {
		return loaderr.Errorf(pPath+".kind", fmt.Sprintf("set kind to one of %s", strings.Join(project.PackKinds, ", ")), "library: index: pack %d: %s: %w", idx, e.Name, err)
	}
	if err := project.ValidatePackVersion(e.PackVersion); err != nil {
		return loaderr.Errorf(pPath+".packVersion", "set packVersion to a semantic version such as 1.0.0", "library: index: pack %d: %s: %w", idx, e.Name, err)
	}
	if err := validateLine("description", e.Description, true); err != nil {
		return loaderr.Errorf(pPath+".description", "set description to a non-empty single-line summary without surrounding spaces", "library: index: pack %d: %s: %w", idx, e.Name, err)
	}
	if err := validateLicense(e.License); err != nil {
		return loaderr.Errorf(pPath+".license", "set license to an SPDX license expression such as CC0-1.0 or MIT", "library: index: pack %d: %s: %w", idx, e.Name, err)
	}
	if err := validateMetadata(pPath, fmt.Sprintf("pack %d: %s", idx, e.Name), e.Tags, e.Authors, e.Homepage, e.Icon, e.Screenshots); err != nil {
		return err
	}
	if err := validateSource(e.Source); err != nil {
		return loaderr.Errorf(pPath+".source", "set source to a relative slash-separated directory inside the library or an https URL without query or fragment", "library: index: pack %d: %s: %w", idx, e.Name, err)
	}
	if !project.IsSHA256(e.SHA256) {
		return loaderr.Errorf(pPath+".sha256", "set sha256 to 64 lower-case hexadecimal digits (compute with game library digest)", "library: index: pack %d: %s: sha256 %q must be 64 lower-case hexadecimal digits", idx, e.Name, e.SHA256)
	}
	return nil
}

func validatePublisher(pPath string, p *Publisher) error {
	if err := validatePublisherID(p.ID); err != nil {
		return loaderr.Errorf(pPath+".id", "set id to a lowercase name (letters, digits, hyphens)", "library: index: %w", err)
	}
	if _, err := p.RootKey(); err != nil {
		return loaderr.Errorf(pPath+".root", "set root to the publisher's root public key as game library keygen prints it ("+PublicKeyPrefix+"<base64>)", "library: index: publisher %s: %w", p.ID, err)
	}
	if p.Revocations != "" {
		if !isSigned(p.Revocations) {
			return loaderr.Errorf(pPath+".revocations", "set revocations to the list game library revoke writes, or leave it out", "library: index: publisher %s: revocations is not a signed document game library writes", p.ID)
		}
	}
	return nil
}

// validateEntryTrust checks an entry's publisher, certificate, signature and review fields: none in a version 1 index, and publisher, certificate and signature all set or all empty, naming a listed publisher.
func validateEntryTrust(pPath string, version int, e *Entry, publishers map[string]struct{}) error {
	if version == 1 {
		for _, f := range [][2]string{{"publisher", e.Publisher}, {"certificate", e.Certificate}, {"signature", e.Signature}, {"review", e.Review}} {
			if field, v := f[0], f[1]; v != "" {
				return loaderr.Errorf(pPath+"."+field, "set version: 2 at the top of the library index", "library: index: pack %s: version 1 has no %s", e.Name, field)
			}
		}
		return nil
	}
	if e.Review != "" && !slices.Contains(ReviewTiers, e.Review) {
		return loaderr.Errorf(pPath+".review", "set review to one of "+strings.Join(ReviewTiers, ", "), "library: index: pack %s: review %q must be one of %s", e.Name, e.Review, strings.Join(ReviewTiers, ", "))
	}
	if e.Publisher == "" && e.Certificate == "" && e.Signature == "" {
		return nil
	}
	if e.Publisher == "" || e.Certificate == "" || e.Signature == "" {
		return loaderr.Errorf(pPath+".signature", "sign the entry with game library sign, which sets publisher, certificate and signature together", "library: index: pack %s: publisher, certificate and signature must all be set or all be empty", e.Name)
	}
	if _, ok := publishers[e.Publisher]; !ok {
		return loaderr.Errorf(pPath+".publisher", "list the publisher under publishers", "library: index: pack %s: publisher %q is not listed under publishers", e.Name, e.Publisher)
	}
	for _, f := range [][2]string{{"certificate", e.Certificate}, {"signature", e.Signature}} {
		if field, v := f[0], f[1]; !isSigned(v) {
			return loaderr.Errorf(pPath+"."+field, "set "+field+" as game library keygen and sign write it", "library: index: pack %s: %s is not a signed document game library writes", e.Name, field)
		}
	}
	return nil
}

func validatePluginEntry(pPath string, idx int, e *PluginEntry) error {
	if err := pluginmanifest.ValidateName(e.Name); err != nil {
		return loaderr.Errorf(pPath+".name", "set name to the plugin's name in its plugin.yaml (lower-case letters, digits and '-')", "library: index: plugin %d: %w", idx, err)
	}
	if err := pluginmanifest.ValidateModulePath(e.Module); err != nil {
		return loaderr.Errorf(pPath+".module", "set module to the plugin's Go module path, such as example.com/healthkit", "library: index: plugin %d: %s: %w", idx, e.Name, err)
	}
	if _, err := semver.Parse(e.Version); err != nil || strings.HasPrefix(e.Version, "v") {
		return loaderr.Errorf(pPath+".version", "set version to the module version without its leading v, such as 1.2.0", "library: index: plugin %d: %s: version %q must be a semantic version without a leading \"v\", such as 1.2.0", idx, e.Name, e.Version)
	}
	// Go ties a module's major version to its path: v0 and v1 for a path without a /vN suffix, N for a path ending in /vN, so an entry whose version its module cannot have is refused before go get fails on it.
	if _, pathMajor, ok := module.SplitPathVersion(e.Module); ok {
		if err := module.CheckPathMajor("v"+e.Version, pathMajor); err != nil {
			return loaderr.Errorf(pPath+".version", "set version to a version of the module's major version, or module to the path of that major version (such as example.com/healthkit/v2 for 2.x)", "library: index: plugin %d: %s: version %s does not belong to module %s: %w", idx, e.Name, e.Version, e.Module, err)
		}
	}
	if err := validateLine("engine", e.Engine, true); err != nil {
		return loaderr.Errorf(pPath+".engine", "set engine to the constraint in the plugin's plugin.yaml, such as \">=0.4.0 <0.5.0\"", "library: index: plugin %d: %s: %w", idx, e.Name, err)
	}
	if _, err := semver.ParseConstraint(e.Engine); err != nil {
		return loaderr.Errorf(pPath+".engine", "set engine to the constraint in the plugin's plugin.yaml, such as \">=0.4.0 <0.5.0\"", "library: index: plugin %d: %s: engine: %w", idx, e.Name, err)
	}
	if err := validateLine("description", e.Description, true); err != nil {
		return loaderr.Errorf(pPath+".description", "set description to a non-empty single-line summary without surrounding spaces", "library: index: plugin %d: %s: %w", idx, e.Name, err)
	}
	if err := validateLicense(e.License); err != nil {
		return loaderr.Errorf(pPath+".license", "set license to an SPDX license expression such as MIT", "library: index: plugin %d: %s: %w", idx, e.Name, err)
	}
	if err := validateMetadata(pPath, fmt.Sprintf("plugin %d: %s", idx, e.Name), e.Tags, e.Authors, e.Homepage, e.Icon, e.Screenshots); err != nil {
		return err
	}
	if !project.IsSHA256(e.ManifestSHA256) {
		return loaderr.Errorf(pPath+".manifestSHA256", "set manifestSHA256 to the SHA-256 of the plugin's plugin.yaml at version, 64 lower-case hexadecimal digits", "library: index: plugin %d: %s: manifestSHA256 %q must be 64 lower-case hexadecimal digits", idx, e.Name, e.ManifestSHA256)
	}
	return nil
}

// validateMetadata checks the fields packs and plugins share for a search and a listing: tags, authors, homepage, icon and screenshots. what names the entry in errors.
func validateMetadata(pPath, what string, tags, authors []string, homepage, icon string, screenshots []string) error {
	seen := make(map[string]struct{}, len(tags))
	for j, tag := range tags {
		tPath := fmt.Sprintf("%s.tags[%d]", pPath, j)
		if tag == "" || strings.IndexFunc(tag, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.IsUpper(r) }) >= 0 {
			return loaderr.Errorf(tPath, "use a lowercase single word without spaces or control characters for each tag", "library: index: %s: tag %q must be a lower-case word without spaces", what, tag)
		}
		if _, dup := seen[tag]; dup {
			return loaderr.Errorf(tPath, "remove the duplicate tag", "library: index: %s: tag %q is listed twice", what, tag)
		}
		seen[tag] = struct{}{}
	}
	seen = make(map[string]struct{}, len(authors))
	for j, author := range authors {
		aPath := fmt.Sprintf("%s.authors[%d]", pPath, j)
		if err := validateLine("author", author, true); err != nil {
			return loaderr.Errorf(aPath, "name each author on one line without surrounding spaces", "library: index: %s: %w", what, err)
		}
		if _, dup := seen[author]; dup {
			return loaderr.Errorf(aPath, "remove the duplicate author", "library: index: %s: author %q is listed twice", what, author)
		}
		seen[author] = struct{}{}
	}
	if homepage != "" {
		if err := validatePageURL(homepage); err != nil {
			return loaderr.Errorf(pPath+".homepage", "set homepage to an http or https URL without credentials", "library: index: %s: homepage: %w", what, err)
		}
	}
	if icon != "" {
		if err := validateImageURL(icon); err != nil {
			return loaderr.Errorf(pPath+".icon", "set icon to an https URL of an image, without credentials or fragment", "library: index: %s: icon: %w", what, err)
		}
	}
	seen = make(map[string]struct{}, len(screenshots))
	for j, shot := range screenshots {
		sPath := fmt.Sprintf("%s.screenshots[%d]", pPath, j)
		if err := validateImageURL(shot); err != nil {
			return loaderr.Errorf(sPath, "set each screenshot to an https URL of an image, without credentials or fragment", "library: index: %s: screenshot: %w", what, err)
		}
		if _, dup := seen[shot]; dup {
			return loaderr.Errorf(sPath, "remove the duplicate screenshot", "library: index: %s: screenshot %q is listed twice", what, shot)
		}
		seen[shot] = struct{}{}
	}
	return nil
}

// validatePageURL accepts an http or https URL with a host and without credentials, spaces or control characters: a page a person opens in a browser.
func validatePageURL(raw string) error {
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("%q must not contain spaces or control characters", raw)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("%q must be an http or https URL with a host and without credentials", raw)
	}
	return nil
}

// validateImageURL accepts a URL a tool may fetch an image from, as parseFetchURL does (https, or http to a loopback host), without credentials, fragment, spaces or control characters.
func validateImageURL(raw string) error {
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("%q must not contain spaces or control characters", raw)
	}
	u, err := parseFetchURL(raw)
	if err != nil || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("%q must be an https URL, or http to a loopback host, without credentials or fragment", raw)
	}
	return nil
}

func validateKind(kind string) error {
	if !slices.Contains(project.PackKinds, kind) {
		return fmt.Errorf("kind %q must be one of %s", kind, strings.Join(project.PackKinds, ", "))
	}
	return nil
}

// validateLine refuses control characters and surrounding spaces, and an empty value when required.
func validateLine(field, s string, required bool) error {
	if s == "" {
		if required {
			return fmt.Errorf("%s is required", field)
		}
		return nil
	}
	if strings.TrimSpace(s) != s || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s %q must have no surrounding spaces or control characters", field, s)
	}
	return nil
}

// validateLicense accepts an SPDX license expression's characters: letters, digits, '.', '-', '+', parentheses and single spaces between words, such as "MIT OR Apache-2.0".
func validateLicense(license string) error {
	if license == "" {
		return errors.New("license is required, as an SPDX identifier such as CC0-1.0")
	}
	for word := range strings.SplitSeq(license, " ") {
		if word == "" || strings.IndexFunc(word, func(r rune) bool {
			return r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(".-+():", r))
		}) >= 0 {
			return fmt.Errorf("license %q must be an SPDX license expression such as CC0-1.0", license)
		}
	}
	return nil
}

// validateSource accepts an absolute URL Open would read (https, or http to a loopback host, as parseFetchURL accepts) without credentials, query or fragment, or a slash-separated path that stays inside the index's directory.
func validateSource(source string) error {
	if isURL(source) {
		u, err := parseFetchURL(source)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("source %q must be an https URL, or http to a loopback host, without credentials, query or fragment, or a path inside the library", source)
		}
		return nil
	}
	if !isPackPath(source) {
		return fmt.Errorf("source %q must be a slash-separated directory inside the library, or an https URL", source)
	}
	return nil
}

// isURL reports whether s is written as an http or https URL rather than a path.
func isURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// Search returns the packs of kind, or of every kind when kind is empty, whose name, description or tags contain every word of query, ignoring case, sorted by name. An empty query matches every pack. SearchPlugins searches the plugins the same way.
func (idx *Index) Search(kind, query string) []Entry {
	words := strings.Fields(strings.ToLower(query))
	var out []Entry
	for _, e := range idx.Packs {
		if kind != "" && e.Kind != kind {
			continue
		}
		if matches(words, e.Name, e.Description, e.Tags) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// SearchPlugins returns the plugins whose name, module, description or tags contain every word of query, ignoring case, sorted by name. An empty query matches every plugin.
func (idx *Index) SearchPlugins(query string) []PluginEntry {
	words := strings.Fields(strings.ToLower(query))
	var out []PluginEntry
	for _, e := range idx.Plugins {
		if matches(words, e.Name+" "+e.Module, e.Description, e.Tags) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b PluginEntry) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// matches reports whether name, description and tags together contain every one of the lower-case words.
func matches(words []string, name, description string, tags []string) bool {
	text := strings.ToLower(name + " " + description + " " + strings.Join(tags, " "))
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}

// Find returns the pack called name, or false.
func (idx *Index) Find(name string) (Entry, bool) {
	i := slices.IndexFunc(idx.Packs, func(e Entry) bool { return e.Name == name })
	if i < 0 {
		return Entry{}, false
	}
	return idx.Packs[i], true
}

// FindPublisher returns the publisher with ID id, or false.
func (idx *Index) FindPublisher(id string) (*Publisher, bool) {
	i := slices.IndexFunc(idx.Publishers, func(p Publisher) bool { return p.ID == id })
	if i < 0 {
		return nil, false
	}
	return &idx.Publishers[i], true
}

// FindPlugin returns the plugin called name, or false.
func (idx *Index) FindPlugin(name string) (PluginEntry, bool) {
	i := slices.IndexFunc(idx.Plugins, func(e PluginEntry) bool { return e.Name == name })
	if i < 0 {
		return PluginEntry{}, false
	}
	return idx.Plugins[i], true
}

// decodeStrict decodes one YAML document into v, refusing unknown fields, an empty input and a trailing document.
func decodeStrict(data []byte, v any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty file")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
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

// encode writes v as 2-space YAML, comment on its first line, so every document states the schema a language server validates it against.
func encode(comment string, v any) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(comment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("library: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("library: encode: %w", err)
	}
	return buf.Bytes(), nil
}
