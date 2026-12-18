// Package templatemeta is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package templatemeta reads and writes template.yaml, the versioned manifest every project template ships beside its files. game new, the editor Start Screen and the editor's templates_list MCP tool read a template's title, summary, genre, dimension, orientation, players and inputs from it instead of keeping their own copies.
package templatemeta

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"go.yaml.in/yaml/v3"
)

// Version is the only manifest version Parse accepts and Encode writes.
const Version = 1

// SchemaURL is where the JSON Schema of version 1 is published.
const SchemaURL = "https://nsgo.games/schemas/template.v1.json"

// SchemaComment is the first line Encode writes, which points YAML editors at SchemaURL.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// File is the manifest's file name in a template's directory.
const File = "template.yaml"

const fixManifest = "write template.yaml as https://nsgo.games/docs/templates/ describes"

// Genres are the values a manifest's genre takes.
var Genres = []string{"action", "arcade", "card", "co-op", "farming", "fighting", "fps", "idle", "platformer", "puzzle", "racing", "rhythm", "roguelike", "rpg", "rts", "shmup", "starter", "tower-defense", "visual-novel"}

// Dimensions are the values a manifest's dimension takes.
var Dimensions = []string{"2d", "3d"}

// Orientations are the values a manifest's orientation takes.
var Orientations = []string{"landscape", "portrait", "any"}

// Inputs are the values a manifest's inputs list holds.
var Inputs = []string{"keyboard", "gamepad", "touch", "mouse"}

// Players says how many people play a template's game and how.
type Players struct {
	// Min is the fewest players the game runs with, at least 1.
	Min int `yaml:"min" json:"min" schema:"required,minimum=1"`
	// Max is the most players the game runs with, at least Min.
	Max int `yaml:"max" json:"max" schema:"required,minimum=1"`
	// Local reports whether several players share one device.
	Local bool `yaml:"local,omitempty" json:"local,omitempty"`
	// Online reports whether players join over the network.
	Online bool `yaml:"online,omitempty" json:"online,omitempty"`
}

// PreviewClip describes a template's hover preview clip, encoded outside the repository and pinned by its SHA-256 digest and byte size.
type PreviewClip struct {
	// Source is the HTTPS URL of the preview clip, an MP4 file.
	Source string `yaml:"source" json:"source" schema:"required"`
	// SHA256 is the clip's SHA-256 digest, 64 lower-case hexadecimal digits.
	SHA256 string `yaml:"sha256" json:"sha256" schema:"required"`
	// Size is the clip's size in bytes, at least 1.
	Size int64 `yaml:"size" json:"size" schema:"required,minimum=1"`
	// Width is the clip's pixel width, at most 864 for landscape/any or 486 for portrait.
	Width int `yaml:"width,omitempty" json:"width,omitempty" schema:"minimum=1"`
	// Height is the clip's pixel height, at most 486 for landscape/any or 864 for portrait.
	Height int `yaml:"height,omitempty" json:"height,omitempty" schema:"minimum=1"`
}

// Manifest is a template's template.yaml.
type Manifest struct {
	// Version is the manifest format version, 1.
	Version int `yaml:"version" json:"version" schema:"required"`
	// ID is the template's name, the value game new -template takes.
	ID string `yaml:"id" json:"id" schema:"required"`
	// Title is the template's display title per locale code; en is required.
	Title map[string]string `yaml:"title" json:"title" schema:"required"`
	// Summary is the one-line description per locale code that game new -list prints and the Start Screen shows; en is required.
	Summary map[string]string `yaml:"summary" json:"summary" schema:"required"`
	// Genre is one of Genres.
	Genre string `yaml:"genre" json:"genre" schema:"required,enum=action|arcade|card|co-op|farming|fighting|fps|idle|platformer|puzzle|racing|rhythm|roguelike|rpg|rts|shmup|starter|tower-defense|visual-novel"`
	// Dimension is 2d or 3d.
	Dimension string `yaml:"dimension" json:"dimension" schema:"required,enum=2d|3d"`
	// Orientation is the screen orientation the game is laid out for: landscape, portrait or any.
	Orientation string `yaml:"orientation" json:"orientation" schema:"required,enum=landscape|portrait|any"`
	// Players says how many people play and whether locally or online.
	Players Players `yaml:"players" json:"players" schema:"required"`
	// Inputs are the input devices the game supports, each one of keyboard, gamepad, touch and mouse.
	Inputs []string `yaml:"inputs,omitempty,flow" json:"inputs,omitempty"`
	// Platforms are the platforms the template targets, such as desktop, web and mobile.
	Platforms []string `yaml:"platforms,omitempty,flow" json:"platforms,omitempty"`
	// Controls describes the controls per locale code.
	Controls map[string]string `yaml:"controls,omitempty" json:"controls,omitempty"`
	// Tags are free-form search terms.
	Tags []string `yaml:"tags,omitempty,flow" json:"tags,omitempty"`
	// CompatiblePacks lists library pack names compatible with projects created from this template, such as cc0-adventurers.
	CompatiblePacks []string `yaml:"compatiblePacks,omitempty,flow" json:"compatiblePacks,omitempty"`
	// Cover is the path of the gallery cover, a PNG of CoverSize relative to the template's directory, in slash form.
	Cover string `yaml:"cover,omitempty" json:"cover,omitempty"`
	// Preview describes the template's hover preview clip, encoded outside the repository and pinned by SHA-256 and size.
	Preview *PreviewClip `yaml:"preview,omitempty" json:"preview,omitempty"`
	// Playtest names the playtest bot profile that plays the template.
	Playtest string `yaml:"playtest,omitempty" json:"playtest,omitempty"`
}

// Parse decodes a version 1 manifest and validates it. Unknown fields, a second YAML document, and values outside the closed vocabularies are refused with a *loaderr.Error that names the field and its line.
func Parse(data []byte) (Manifest, error) {
	m, err := parse(data)
	if err != nil {
		return Manifest{}, loaderr.Locate(err, "", data, fixManifest)
	}
	return m, nil
}

func parse(data []byte) (Manifest, error) {
	var m Manifest
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return m, loaderr.Errorf("", fixManifest, "templatemeta: empty manifest")
		}
		return m, err
	}
	var extra yaml.Node
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return m, err
		}
		return m, &loaderr.Error{Line: extra.Line, Column: extra.Column, Problem: "templatemeta: unexpected second YAML document", Fix: "keep one YAML document in template.yaml"}
	}
	return m, Validate(m)
}

// Validate reports the first field of m that a version 1 manifest does not allow, as a *loaderr.Error naming the field.
func Validate(m Manifest) error {
	if m.Version != Version {
		return loaderr.Errorf("version", "", "templatemeta: version is %d, want %d", m.Version, Version)
	}
	if strings.TrimSpace(m.ID) == "" {
		return loaderr.Errorf("id", "", "templatemeta: id is required")
	}
	if strings.TrimSpace(m.Title["en"]) == "" {
		return loaderr.Errorf("title.en", "", "templatemeta: title.en is required")
	}
	if strings.TrimSpace(m.Summary["en"]) == "" {
		return loaderr.Errorf("summary.en", "", "templatemeta: summary.en is required")
	}
	if !slices.Contains(Genres, m.Genre) {
		return loaderr.Errorf("genre", "use one of "+strings.Join(Genres, ", "), "templatemeta: unknown genre %q", m.Genre)
	}
	if !slices.Contains(Dimensions, m.Dimension) {
		return loaderr.Errorf("dimension", "use 2d or 3d", "templatemeta: unknown dimension %q", m.Dimension)
	}
	if !slices.Contains(Orientations, m.Orientation) {
		return loaderr.Errorf("orientation", "use landscape, portrait or any", "templatemeta: unknown orientation %q", m.Orientation)
	}
	if m.Players.Min < 1 {
		return loaderr.Errorf("players.min", "", "templatemeta: players.min is %d, want at least 1", m.Players.Min)
	}
	if m.Players.Max < m.Players.Min {
		return loaderr.Errorf("players.max", "", "templatemeta: players.max %d is below players.min %d", m.Players.Max, m.Players.Min)
	}
	for i, in := range m.Inputs {
		if !slices.Contains(Inputs, in) {
			return loaderr.Errorf(loaderr.Path("inputs", i), "use keyboard, gamepad, touch or mouse", "templatemeta: unknown input %q", in)
		}
	}
	seenPacks := make(map[string]struct{}, len(m.CompatiblePacks))
	for i, pk := range m.CompatiblePacks {
		if err := project.ValidatePackName(pk); err != nil {
			return loaderr.Errorf(loaderr.Path("compatiblePacks", i), "name a lowercase library pack such as cc0-adventurers", "templatemeta: compatiblePacks[%d]: %w", i, err)
		}
		if _, dup := seenPacks[pk]; dup {
			return loaderr.Errorf(loaderr.Path("compatiblePacks", i), "list each compatible pack once", "templatemeta: compatiblePacks[%d]: duplicate pack %q", i, pk)
		}
		seenPacks[pk] = struct{}{}
	}
	if m.Cover != "" && (!fs.ValidPath(m.Cover) || strings.ContainsAny(m.Cover, `\:`) || path.Ext(m.Cover) != ".png") {
		return loaderr.Errorf("cover", "name a .png file by its slash-separated path inside the template's directory", "templatemeta: cover %q is not a PNG inside the template", m.Cover)
	}
	if m.Preview != nil {
		if err := validatePreview(m, *m.Preview); err != nil {
			return err
		}
	}
	return nil
}

func validatePreview(m Manifest, p PreviewClip) error {
	u, err := url.Parse(p.Source)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || !strings.HasSuffix(strings.ToLower(u.Path), ".mp4") {
		return loaderr.Errorf("preview.source", "set preview.source to an https URL of an .mp4 clip", "templatemeta: preview.source %q is not an https .mp4 URL", p.Source)
	}
	if !isLowerHex64(p.SHA256) {
		return loaderr.Errorf("preview.sha256", "set preview.sha256 to 64 lower-case hexadecimal digits", "templatemeta: preview.sha256 %q is not a 64-digit lower-case hex SHA-256 digest", p.SHA256)
	}
	if p.Size <= 0 {
		return loaderr.Errorf("preview.size", "set preview.size to the clip's size in bytes", "templatemeta: preview.size %d must be positive", p.Size)
	}
	if (p.Width != 0) != (p.Height != 0) {
		return loaderr.Errorf("preview.width", "set both preview.width and preview.height, or leave both unset", "templatemeta: preview sets only one of width (%d) and height (%d)", p.Width, p.Height)
	}
	if p.Width != 0 || p.Height != 0 {
		if p.Width <= 0 || p.Height <= 0 {
			return loaderr.Errorf("preview.width", "set positive preview.width and preview.height", "templatemeta: preview size %dx%d must be positive", p.Width, p.Height)
		}
		maxSize := PreviewMaxSize(m)
		if p.Width > maxSize.Width || p.Height > maxSize.Height {
			return loaderr.Errorf("preview.width", fmt.Sprintf("keep preview within %dx%d for %s orientation", maxSize.Width, maxSize.Height, m.Orientation), "templatemeta: preview size %dx%d exceeds %dx%d for %s orientation", p.Width, p.Height, maxSize.Width, maxSize.Height, m.Orientation)
		}
	}
	return nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// CoverSize returns the size m's gallery cover must have: 720x1280 for a portrait template, and 1280x720 for one laid out for landscape or any orientation.
func CoverSize(m Manifest) storecapture.Size {
	if m.Orientation == "portrait" {
		return storecapture.GalleryPortrait
	}
	return storecapture.GalleryLandscape
}

// PreviewMaxSize returns the maximum size m's hover preview clip may have: 486x864 for a portrait template, and 864x486 for one laid out for landscape or any orientation.
func PreviewMaxSize(m Manifest) storecapture.Size {
	if m.Orientation == "portrait" {
		return storecapture.PreviewMaxPortrait
	}
	return storecapture.PreviewMaxLandscape
}

// ReadCover returns the gallery cover m declares, read from files, the template's directory, after checking that it is a PNG of CoverSize(m) that is not blank. It returns nil and no error when m declares no cover.
func ReadCover(m Manifest, files fs.FS) ([]byte, error) {
	if m.Cover == "" {
		return nil, nil
	}
	data, err := fs.ReadFile(files, m.Cover)
	if err != nil {
		return nil, fmt.Errorf("templatemeta: cover: %w", err)
	}
	if err := storecapture.CheckGalleryPNG(data, m.Cover); err != nil {
		return nil, fmt.Errorf("templatemeta: cover: %w", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("templatemeta: cover: %w", err)
	}
	if want := CoverSize(m); cfg.Width != want.Width || cfg.Height != want.Height {
		return nil, fmt.Errorf("templatemeta: cover: %s is %dx%d, want %dx%d for a template with %s orientation", m.Cover, cfg.Width, cfg.Height, want.Width, want.Height, m.Orientation)
	}
	return data, nil
}

// Encode validates m and writes it as canonical YAML: SchemaComment, then the fields in the order of Manifest with map keys sorted, so that Parse followed by Encode gives back the bytes of a canonical file.
func Encode(m Manifest) ([]byte, error) {
	if err := Validate(m); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString(SchemaComment + "\n")
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(m); err != nil {
		_ = e.Close()
		return nil, fmt.Errorf("templatemeta: encode: %w", err)
	}
	if err := e.Close(); err != nil {
		return nil, fmt.Errorf("templatemeta: encode: %w", err)
	}
	return b.Bytes(), nil
}

// TitleFor returns the title for locale lang (matching exact tag, lowercase tag, or primary language subtag), or the en title when the manifest has none for lang.
func (m Manifest) TitleFor(lang string) string {
	return localizedValue(m.Title, lang)
}

// SummaryFor returns the summary for locale lang (matching exact tag, lowercase tag, or primary language subtag), or the en summary when the manifest has none for lang.
func (m Manifest) SummaryFor(lang string) string {
	return localizedValue(m.Summary, lang)
}

// ControlsFor returns the controls text for locale lang (matching exact tag, lowercase tag, or primary language subtag), or the en controls text when the manifest has none for lang.
func (m Manifest) ControlsFor(lang string) string {
	return localizedValue(m.Controls, lang)
}

func localizedValue(values map[string]string, lang string) string {
	if len(values) == 0 {
		return ""
	}
	if v := values[lang]; strings.TrimSpace(v) != "" {
		return v
	}
	norm := normalizeLocaleTag(lang)
	for candidate := norm; candidate != ""; {
		if v := lookupNormalizedLocale(values, candidate); v != "" {
			return v
		}
		idx := strings.LastIndexByte(candidate, '-')
		if idx < 0 {
			break
		}
		candidate = candidate[:idx]
	}
	return lookupNormalizedLocale(values, "en")
}

func normalizeLocaleTag(lang string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(lang), "_", "-"))
}

func lookupNormalizedLocale(values map[string]string, norm string) string {
	if v := values[norm]; strings.TrimSpace(v) != "" {
		return v
	}
	bestKey := ""
	bestVal := ""
	for k, v := range values {
		if strings.TrimSpace(v) == "" || normalizeLocaleTag(k) != norm {
			continue
		}
		if bestKey == "" || k < bestKey {
			bestKey = k
			bestVal = v
		}
	}
	return bestVal
}
