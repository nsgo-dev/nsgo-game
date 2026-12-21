package netplay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// LayoutVersion is the version of the external entity layout schema.
const LayoutVersion = 1

// LayoutSyncMode is when a layout field is sent: every snapshot, when it changes, only when the entity spawns, or never.
type LayoutSyncMode string

// SyncMode is the short public name used by generated layout metadata.
type SyncMode = LayoutSyncMode

const (
	SyncAlways   LayoutSyncMode = "always"
	SyncOnChange LayoutSyncMode = "on_change"
	SyncSpawn    LayoutSyncMode = "spawn"
	SyncNever    LayoutSyncMode = "never"
)

// LayoutInterpolation is how a client blends a layout field between two snapshots.
type LayoutInterpolation string

// InterpolationMode is the short public name used by generated layout metadata.
type InterpolationMode = LayoutInterpolation

const (
	InterpolateNone    LayoutInterpolation = "none"
	InterpolateLinear  LayoutInterpolation = "linear"
	InterpolateSlerp   LayoutInterpolation = "slerp"
	InterpolateAngle   LayoutInterpolation = "angle"
	InterpolateStep    LayoutInterpolation = "step"
	InterpolateHermite LayoutInterpolation = "hermite"
)

// LayoutFieldOwner specifies which side may author a layout field: the server (default) or the entity's owning client.
type LayoutFieldOwner string

// FieldOwner is the short public name used by layout metadata.
type FieldOwner = LayoutFieldOwner

const (
	OwnerServer LayoutFieldOwner = "server"
	OwnerClient LayoutFieldOwner = "client"
)

// LayoutQuantization packs a number field into Bits bits (1 to 32) over the range from Min to Max.
type LayoutQuantization struct {
	Min  *float64 `yaml:"min,omitempty"`
	Max  *float64 `yaml:"max,omitempty"`
	Bits int      `yaml:"bits,omitempty"`
}

// LayoutField is one replicated field of an entity layout: its name and wire type, its quantization, when it is sent, how it is interpolated, the snapshot interval at which it is sent when Every is non-zero, and which side may author it (server by default, or client).
type LayoutField struct {
	Name        string              `yaml:"name"`
	Type        string              `yaml:"type"`
	Quant       *LayoutQuantization `yaml:"quant,omitempty"`
	Sync        LayoutSyncMode      `yaml:"sync,omitempty"`
	Interpolate LayoutInterpolation `yaml:"interpolate,omitempty"`
	Every       uint32              `yaml:"every,omitempty"`
	Owner       LayoutFieldOwner    `yaml:"owner,omitempty"`
}

// FieldLayout is the public name used by generated layout metadata.
type FieldLayout = LayoutField

// EntityLayout is the replicated fields of one kind of entity, by its non-zero kind number and its name.
type EntityLayout struct {
	Kind   uint32        `yaml:"kind"`
	Name   string        `yaml:"name"`
	Fields []LayoutField `yaml:"fields"`
}

// LayoutDocument is an entity layout file: the layouts of a game's replicated entity kinds, at version LayoutVersion.
type LayoutDocument struct {
	Version int            `yaml:"version"`
	Layouts []EntityLayout `yaml:"layouts"`
}

// fixLayout is the fix a layout load error gets when no more specific one applies.
const fixLayout = "write the entity layouts as version: 1 YAML with a layouts list of kinds, names and fields"

// Validate reports an error unless the version is LayoutVersion and every layout has a unique non-zero kind and name and fields with unique names, a type, quantization bits from 1 to 32, and a known sync mode and interpolation. Its errors are *loaderr.Error values naming the field at fault.
func (d *LayoutDocument) Validate() error {
	if d == nil {
		return loaderr.Errorf("", fixLayout, "netplay: nil layout document")
	}
	if d.Version != LayoutVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", LayoutVersion), "netplay: layout version must be %d", LayoutVersion)
	}
	kinds := make(map[uint32]struct{}, len(d.Layouts))
	names := make(map[string]struct{}, len(d.Layouts))
	for i, layout := range d.Layouts {
		at := loaderr.Path("layouts", i)
		switch {
		case layout.Kind == 0:
			return loaderr.Errorf(loaderr.Join(at, "kind"), "give the layout a non-zero kind number", "netplay: layout requires non-zero kind, name, and fields")
		case layout.Name == "":
			return loaderr.Errorf(loaderr.Join(at, "name"), "name the layout", "netplay: layout requires non-zero kind, name, and fields")
		case len(layout.Fields) == 0:
			return loaderr.Errorf(loaderr.Join(at, "fields"), "list at least one field", "netplay: layout requires non-zero kind, name, and fields")
		}
		if _, ok := kinds[layout.Kind]; ok {
			return loaderr.Errorf(loaderr.Join(at, "kind"), "give each layout its own kind number", "netplay: duplicate layout kind %d", layout.Kind)
		}
		if _, ok := names[layout.Name]; ok {
			return loaderr.Errorf(loaderr.Join(at, "name"), "give each layout its own name", "netplay: duplicate layout name %q", layout.Name)
		}
		kinds[layout.Kind], names[layout.Name] = struct{}{}, struct{}{}
		fields := make(map[string]struct{}, len(layout.Fields))
		for j, field := range layout.Fields {
			fat := loaderr.Join(at, "fields", j)
			if field.Name == "" {
				return loaderr.Errorf(loaderr.Join(fat, "name"), "name the field", "netplay: layout field requires name and type")
			}
			if field.Type == "" {
				return loaderr.Errorf(loaderr.Join(fat, "type"), "give the field a wire type", "netplay: layout field requires name and type")
			}
			if _, ok := fields[field.Name]; ok {
				return loaderr.Errorf(loaderr.Join(fat, "name"), "give each field of a layout its own name", "netplay: duplicate field %q in layout %q", field.Name, layout.Name)
			}
			fields[field.Name] = struct{}{}
			if field.Quant != nil && (field.Quant.Bits < 1 || field.Quant.Bits > 32) {
				return loaderr.Errorf(loaderr.Join(fat, "quant", "bits"), "set bits from 1 to 32", "netplay: field %q quant bits must be in 1..32", field.Name)
			}
			switch field.Sync {
			case "", SyncAlways, SyncOnChange, SyncSpawn, SyncNever:
			default:
				return loaderr.Errorf(loaderr.Join(fat, "sync"), "set sync to always, on_change, spawn or never", "netplay: field %q has unknown sync mode %q", field.Name, field.Sync)
			}
			switch field.Interpolate {
			case "", InterpolateNone, InterpolateLinear, InterpolateSlerp, InterpolateAngle, InterpolateStep, InterpolateHermite:
			default:
				return loaderr.Errorf(loaderr.Join(fat, "interpolate"), "set interpolate to none, linear, slerp, angle, step or hermite", "netplay: field %q has unknown interpolation %q", field.Name, field.Interpolate)
			}
			switch field.Owner {
			case "", OwnerServer, OwnerClient:
			default:
				return loaderr.Errorf(loaderr.Join(fat, "owner"), "set owner to server or client", "netplay: field %q has unknown owner %q", field.Name, field.Owner)
			}
		}
	}
	return nil
}

// ParseLayoutYAML reads a layout document from YAML, refusing unknown fields and a second document, and validates it. Its errors are *loaderr.Error values with the line and field at fault.
func ParseLayoutYAML(data []byte) (*LayoutDocument, error) {
	doc, err := parseLayoutYAML(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixLayout)
	}
	return doc, nil
}

func parseLayoutYAML(data []byte) (*LayoutDocument, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc LayoutDocument
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, loaderr.Errorf("", fixLayout, "netplay: empty layout document")
		}
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, &loaderr.Error{Line: extra.Line, Column: extra.Column, Problem: "netplay: unexpected second YAML document", Fix: "keep one YAML document in the layout file"}
	}
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	return &doc, nil
}

// EncodeLayoutYAML validates doc and writes it as YAML with two-space indentation, fields in declaration order.
func EncodeLayoutYAML(doc *LayoutDocument) ([]byte, error) {
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Layout returns the layout of entity kind, and false when the document has none.
func (d *LayoutDocument) Layout(kind uint32) (EntityLayout, bool) {
	if d == nil {
		return EntityLayout{}, false
	}
	i := slices.IndexFunc(d.Layouts, func(layout EntityLayout) bool { return layout.Kind == kind })
	if i < 0 {
		return EntityLayout{}, false
	}
	return d.Layouts[i], true
}

// ClientOwnedFields returns the names of fields marked owner: client in declaration order.
func (l EntityLayout) ClientOwnedFields() []string {
	var out []string
	for _, f := range l.Fields {
		if f.Owner == OwnerClient {
			out = append(out, f.Name)
		}
	}
	return out
}
