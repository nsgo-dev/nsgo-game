package gamewidget

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// CreditsFileVersion is the version of the credits.yaml format.
const CreditsFileVersion = 1

// CreditsSchemaURL is where the JSON Schema of version 1 credits files is published.
const CreditsSchemaURL = "https://nsgo.games/schemas/credits.v1.json"

// CreditsSchemaComment is the first line MarshalCreditsFile writes: a YAML comment pointing a YAML language server at CreditsSchemaURL. ParseCreditsFile ignores it like any other comment.
const CreditsSchemaComment = "# yaml-language-server: $schema=" + CreditsSchemaURL

const (
	fixCredits        = "write credits.yaml as version: 1 with title, appVersion, and optional build, team, and entries"
	fixCreditsVersion = "set version: 1"
)

// CreditPerson identifies a member of the game's team.
type CreditPerson struct {
	// Name is the person's displayed name.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Role is the optional role shown beside the name, such as "Design".
	Role string `yaml:"role,omitempty"`
}

// CreditsFile is the root of a versioned credits.yaml resource a game ships beside its assets. Team and Entries keep the order they are written in, so loading and saving a file changes nothing; Credits.Sorted gives the entries in name order for display.
type CreditsFile struct {
	// Version is the schema version; it must equal CreditsFileVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Title is the displayed game title.
	Title string `yaml:"title" schema:"required,minLength=1"`
	// AppVersion is the displayed app version, such as "1.2.3".
	AppVersion string `yaml:"appVersion" schema:"required,minLength=1"`
	// Build is an optional build identifier.
	Build string `yaml:"build,omitempty"`
	// Team lists the game's team in presentation order.
	Team []CreditPerson `yaml:"team,omitempty"`
	// Entries lists third-party assets and notices in the order they are written.
	Entries []CreditEntry `yaml:"entries,omitempty"`
}

// Valid reports whether f contains the required metadata for a credits file.
func (f CreditsFile) Valid() bool {
	return f.Version == CreditsFileVersion && f.Title != "" && f.AppVersion != ""
}

// ParseCreditsFile decodes and validates a versioned credits.yaml resource. Unknown fields, trailing YAML documents, missing or unsupported versions, and missing title, appVersion, or names are refused with *loaderr.Error line info.
func ParseCreditsFile(data []byte) (CreditsFile, error) {
	f, err := parseCreditsFile(data)
	if err != nil {
		return CreditsFile{}, loaderr.Locate(err, "", data, fixCredits)
	}
	return f, nil
}

func parseCreditsFile(data []byte) (CreditsFile, error) {
	var f CreditsFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return CreditsFile{}, loaderr.Errorf("", fixCredits, "gameui: empty credits document")
		}
		return CreditsFile{}, fmt.Errorf("gameui: decode credits: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return CreditsFile{}, loaderr.Errorf("", "keep one YAML document in credits.yaml", "gameui: unexpected trailing YAML document in credits file")
	} else if !errors.Is(err, io.EOF) {
		return CreditsFile{}, fmt.Errorf("gameui: decode credits: %w", err)
	}
	if err := validateCreditsFile(f); err != nil {
		return CreditsFile{}, err
	}
	return f, nil
}

// validateCreditsFile checks f against the version 1 credits schema.
func validateCreditsFile(f CreditsFile) error {
	switch f.Version {
	case CreditsFileVersion:
	case 0:
		return loaderr.Errorf("version", fixCreditsVersion, "gameui: credits is missing version (want %d)", CreditsFileVersion)
	default:
		return loaderr.Errorf("version", fixCreditsVersion, "gameui: unsupported credits version %d (want %d)", f.Version, CreditsFileVersion)
	}
	if f.Title == "" {
		return loaderr.Errorf("title", "set title to the displayed game title", "gameui: credits title is required")
	}
	if f.AppVersion == "" {
		return loaderr.Errorf("appVersion", "set appVersion to the displayed app version, such as \"1.0.0\"", "gameui: credits appVersion is required")
	}
	for i, p := range f.Team {
		if p.Name == "" {
			return loaderr.Errorf(loaderr.Path("team", i, "name"), "give each team member a name", "gameui: credits team member %d has no name", i)
		}
	}
	for i, e := range f.Entries {
		if e.Name == "" {
			return loaderr.Errorf(loaderr.Path("entries", i, "name"), "give each entry the name of the credited asset or notice", "gameui: credits entry %d has no name", i)
		}
	}
	return nil
}

// MarshalCreditsFile validates f and writes deterministic 2-space YAML prefixed with CreditsSchemaComment that ParseCreditsFile reads back unchanged. A zero Version is written as CreditsFileVersion; Team and Entries keep their order.
func MarshalCreditsFile(f CreditsFile) ([]byte, error) {
	if f.Version == 0 {
		f.Version = CreditsFileVersion
	}
	if err := validateCreditsFile(f); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(CreditsSchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, fmt.Errorf("gameui: encode credits: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("gameui: encode credits: %w", err)
	}
	return buf.Bytes(), nil
}

// Credits converts the file metadata and entries to the compact runtime model.
func (f CreditsFile) Credits() Credits {
	return Credits{Title: f.Title, Version: f.AppVersion, Build: f.Build, Team: append([]CreditPerson(nil), f.Team...), Entries: append([]CreditEntry(nil), f.Entries...)}
}
