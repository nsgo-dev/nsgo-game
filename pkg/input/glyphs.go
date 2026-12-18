package input

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// GlyphSetVersion is the only glyph-set format version ParseGlyphSet accepts.
const GlyphSetVersion = 1

// GlyphSet is a strict versioned YAML map from device family and input token to prompt glyphs.
//
// Each Prompt is written with the lowercase keys label, icon and glyph.
type GlyphSet struct {
	Version int                          `yaml:"version"`
	Devices map[string]map[string]Prompt `yaml:"devices"`
}

const fixGlyphSet = "correct the field as the glyph set format describes (version 1: devices, each mapping input tokens to a label, icon and glyph)"

// ParseGlyphSet decodes a version-1 glyph-set YAML document, refusing unknown fields, trailing documents and empty entries.
//
// Errors are *loaderr.Error values carrying the line, column, field path and a fix; a caller that read the set from a file names it with loaderr.WithFile.
func ParseGlyphSet(data []byte) (*GlyphSet, error) {
	g, err := parseGlyphSet(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixGlyphSet)
	}
	return g, nil
}

func parseGlyphSet(data []byte) (*GlyphSet, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "empty glyph set", Fix: "write a document with version: 1 and its devices"}
	}
	var g GlyphSet
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&g); err != nil {
		return nil, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{Problem: "a second YAML document follows the glyph set", Fix: "keep one document in the file; remove what follows the first"}
		}
		return nil, err
	}
	if err := ValidateGlyphSet(&g); err != nil {
		return nil, err
	}
	return &g, nil
}

// ValidateGlyphSet checks the version, device names, tokens and prompt fields, visiting devices and tokens in sorted order so the error for a set with several problems is always the same.
//
// Errors are *loaderr.Error values naming the field.
func ValidateGlyphSet(g *GlyphSet) error {
	if g == nil {
		return &loaderr.Error{Problem: "no glyph set", Fix: "pass a glyph set with version: 1 and its devices"}
	}
	if g.Version != GlyphSetVersion {
		problem := fmt.Sprintf("unsupported version %d", g.Version)
		if g.Version == 0 {
			problem = "missing version"
		}
		return &loaderr.Error{Field: "version", Problem: problem, Expected: fmt.Sprint(GlyphSetVersion), Fix: fmt.Sprintf("write version: %d, the glyph set version this build reads", GlyphSetVersion)}
	}
	if len(g.Devices) == 0 {
		return loaderr.Errorf("devices", "add at least one device family, such as keyboard or xbox, with its entries", "the glyph set has no devices")
	}
	for _, d := range slices.Sorted(maps.Keys(g.Devices)) {
		m := g.Devices[d]
		if d == "" {
			return loaderr.Errorf(loaderr.Path("devices", d), "name the device family", "a device has an empty name")
		}
		if len(m) == 0 {
			return loaderr.Errorf(loaderr.Path("devices", d), "add at least one input token with its prompt, or remove the device", "device %s has no entries", d)
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if k == "" {
				return loaderr.Errorf(loaderr.Path("devices", d, k), "name the input token, such as Space or A", "device %s has an entry with an empty token", d)
			}
			if p := m[k]; p.Label == "" && p.Glyph == "" && p.Icon == "" {
				return loaderr.Errorf(loaderr.Path("devices", d, k), "give the entry a label, icon or glyph", "glyph %s/%s is empty", d, k)
			}
		}
	}
	return nil
}

// Lookup returns a prompt for a device family and input token without applying a fallback chain.
func (g *GlyphSet) Lookup(device DeviceKind, token string) (Prompt, bool) {
	if g == nil || token == "" {
		return Prompt{}, false
	}
	prompts := g.Devices[device.String()]
	if prompts == nil {
		return Prompt{}, false
	}
	p, ok := prompts[token]
	return p, ok
}

// EncodeGlyphSet writes deterministic two-space YAML with map keys sorted.
func EncodeGlyphSet(g *GlyphSet) ([]byte, error) {
	if err := ValidateGlyphSet(g); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(g); err != nil {
		return nil, err
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
