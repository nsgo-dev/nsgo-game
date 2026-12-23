package farming

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// CropsFormatVersion is the schema version of crops YAML documents read by [ParseCrops] and written by [EncodeCrops].
	CropsFormatVersion = 1

	// CropsSchemaURL is where the JSON Schema of version 1 crops documents is published.
	CropsSchemaURL = "https://nsgo.games/schemas/crops.v1.json"

	// CropsSchemaComment is the first line EncodeCrops writes, which points YAML editors at CropsSchemaURL; game check also recognizes a crops document by it.
	CropsSchemaComment = "# yaml-language-server: $schema=" + CropsSchemaURL

	fixCrops     = "write the crops document as version: 1 YAML with a crops list of {id, stages, daysPerStage} entries"
	fixReadCrops = "check that the crops file exists and is readable"
)

// CropBook is the root of a versioned crops YAML document, such as crops.yaml: the crop kinds a game can plant.
type CropBook struct {
	// Version is the schema version; it must equal CropsFormatVersion (1).
	Version int `yaml:"version" json:"version" schema:"required,const=1"`
	// Crops lists at least one crop kind, each with an ID unique within the document.
	Crops []CropKind `yaml:"crops" json:"crops" schema:"required,minItems=1"`
}

// ParseCrops decodes and validates one versioned crops YAML document. Unknown fields and trailing YAML documents are refused. Errors are *loaderr.Error values naming the field and line at fault; validation errors wrap [ErrInvalidCrop].
func ParseCrops(data []byte) (*CropBook, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var b CropBook
	if err := dec.Decode(&b); err != nil {
		if err == io.EOF {
			// A file of only blank lines and comments, such as just the schema modeline, holds no document.
			e := loaderr.Errorf("", fixCrops, "%w: empty crops document", ErrInvalidCrop)
			e.Line = 1
			return nil, e
		}
		return nil, loaderr.Locate(err, "", data, fixCrops)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return nil, loaderr.Locate(err, "", data, fixCrops)
		}
		return nil, loaderr.Errorf("", "keep one YAML document in the crops file; remove the trailing --- document", "%w: expected one crops YAML document", ErrInvalidCrop)
	}
	if err := b.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, fixCrops)
	}
	normalizeCropBook(&b)
	return &b, nil
}

// LoadCropsFS reads and parses the crops YAML document at name in fsys. Errors are *loaderr.Error values naming name.
func LoadCropsFS(fsys fs.FS, name string) (*CropBook, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("farming: read %s: %w", name, err), name, nil, fixReadCrops)
	}
	b, err := ParseCrops(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return b, nil
}

// EncodeCrops validates b and writes its canonical deterministic YAML after CropsSchemaComment: 2-space indentation, fixed field order, flow-style frames and seasons, and optional fields left out when empty.
func EncodeCrops(b *CropBook) ([]byte, error) {
	if b == nil {
		return nil, loaderr.Errorf("", fixCrops, "%w: nil crops document", ErrInvalidCrop)
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	cp := &CropBook{Version: b.Version, Crops: make([]CropKind, len(b.Crops))}
	for i, k := range b.Crops {
		k.Frames = slices.Clone(k.Frames)
		k.Seasons = slices.Clone(k.Seasons)
		cp.Crops[i] = k
	}
	normalizeCropBook(cp)
	var buf bytes.Buffer
	buf.WriteString(CropsSchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cp); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("farming: encode crops: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("farming: encode crops: %w", err)
	}
	return buf.Bytes(), nil
}

// normalizeCropBook turns empty frame and season lists into nil, so a document that writes frames: [] loads and saves like one that leaves frames out.
func normalizeCropBook(b *CropBook) {
	for i := range b.Crops {
		if len(b.Crops[i].Frames) == 0 {
			b.Crops[i].Frames = nil
		}
		if len(b.Crops[i].Seasons) == 0 {
			b.Crops[i].Seasons = nil
		}
	}
}

// Validate reports whether b has the supported version and at least one valid crop kind, with no ID repeated. Errors are *loaderr.Error values wrapping [ErrInvalidCrop] whose Field names the value at fault, such as crops[1].frames.
func (b *CropBook) Validate() error {
	if b == nil {
		return loaderr.Errorf("", fixCrops, "%w: nil crops document", ErrInvalidCrop)
	}
	if b.Version != CropsFormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", CropsFormatVersion), "%w: unsupported version %d (want %d)", ErrInvalidCrop, b.Version, CropsFormatVersion)
	}
	if len(b.Crops) == 0 {
		return loaderr.Errorf("crops", "list at least one crop", "%w: at least one crop is required", ErrInvalidCrop)
	}
	seen := make(map[string]bool, len(b.Crops))
	for i, k := range b.Crops {
		base := loaderr.Path("crops", i)
		if err := k.validate(base); err != nil {
			return err
		}
		if seen[k.ID] {
			return loaderr.Errorf(loaderr.Join(base, "id"), "give each crop its own id", "%w: duplicate crop %q", ErrInvalidCrop, k.ID)
		}
		seen[k.ID] = true
	}
	return nil
}

// Kind returns the crop kind named id. It reports false when b is nil or declares no such crop.
func (b *CropBook) Kind(id string) (CropKind, bool) {
	if b == nil {
		return CropKind{}, false
	}
	for _, k := range b.Crops {
		if k.ID == id {
			return k, true
		}
	}
	return CropKind{}, false
}
