package inventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// ErrInvalidData reports per-stack data that names an undeclared field, uses the wrong value type, is non-finite, or falls outside a field's declared bounds.
var ErrInvalidData = errors.New("inventory: invalid stack data")

// DataKind names the value type of a per-stack data field declared on an ItemDef.
type DataKind string

const (
	// DataNumber is a finite numeric field (the default when DataField.Type is omitted).
	DataNumber DataKind = "number"
	// DataString is a UTF-8 string field.
	DataString DataKind = "string"
)

// DataField declares one per-stack data field on an ItemDef, such as durability, quality or a custom name.
// When Type is omitted, the field holds a finite number ("number").
type DataField struct {
	// Type is "number" (default when omitted) or "string".
	Type DataKind `yaml:"type,omitempty"`
	// Min is an optional finite lower bound for numeric fields.
	Min *float64 `yaml:"min,omitempty"`
	// Max is an optional finite upper bound for numeric fields.
	Max *float64 `yaml:"max,omitempty"`
	// Default is an optional default value applied when a stack is created without an explicit value for this field.
	Default *DataValue `yaml:"default,omitempty"`
}

// EffectiveType returns Type, or DataNumber when Type is empty.
func (f DataField) EffectiveType() DataKind {
	if f.Type == "" {
		return DataNumber
	}
	return f.Type
}

func (f DataField) clone() DataField {
	if f.Min != nil {
		v := normalizeFloat(*f.Min)
		f.Min = &v
	}
	if f.Max != nil {
		v := normalizeFloat(*f.Max)
		f.Max = &v
	}
	if f.Default != nil {
		v := f.Default.normalized()
		f.Default = &v
	}
	return f
}

func (f DataField) validate(path, itemID, fieldName string) error {
	if f.Type != "" && f.Type != DataNumber && f.Type != DataString {
		return loaderr.Errorf(loaderr.Join(path, "type"), `set type to "number" or "string", or omit it for "number"`, "inventory: item %q data field %q has invalid type %q", itemID, fieldName, f.Type)
	}
	kind := f.EffectiveType()
	if kind == DataString {
		if f.Min != nil {
			return loaderr.Errorf(loaderr.Join(path, "min"), "remove min from string data field", "inventory: item %q string data field %q cannot declare min", itemID, fieldName)
		}
		if f.Max != nil {
			return loaderr.Errorf(loaderr.Join(path, "max"), "remove max from string data field", "inventory: item %q string data field %q cannot declare max", itemID, fieldName)
		}
	} else {
		if f.Min != nil && (math.IsNaN(*f.Min) || math.IsInf(*f.Min, 0)) {
			return loaderr.Errorf(loaderr.Join(path, "min"), "set min to a finite number", "inventory: item %q data field %q min is not finite", itemID, fieldName)
		}
		if f.Max != nil && (math.IsNaN(*f.Max) || math.IsInf(*f.Max, 0)) {
			return loaderr.Errorf(loaderr.Join(path, "max"), "set max to a finite number", "inventory: item %q data field %q max is not finite", itemID, fieldName)
		}
		if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return loaderr.Errorf(loaderr.Join(path, "min"), "set min <= max", "inventory: item %q data field %q min %v exceeds max %v", itemID, fieldName, *f.Min, *f.Max)
		}
	}
	if f.Default != nil {
		if err := f.validateValue(itemID, fieldName, *f.Default); err != nil {
			return loaderr.Errorf(loaderr.Join(path, "default"), "set default to a valid value matching the field type and bounds", "%v", err)
		}
	}
	return nil
}

func (f DataField) validateValue(itemID, fieldName string, v DataValue) error {
	if err := v.Validate(); err != nil {
		return fmt.Errorf("%w: item %q field %q: %v", ErrInvalidData, itemID, fieldName, err)
	}
	want := f.EffectiveType()
	if v.Kind != want {
		return fmt.Errorf("%w: item %q field %q wants %s, got %s", ErrInvalidData, itemID, fieldName, want, v.Kind)
	}
	if want == DataNumber {
		n := normalizeFloat(v.Number)
		if f.Min != nil && n < *f.Min {
			return fmt.Errorf("%w: item %q field %q value %v is below min %v", ErrInvalidData, itemID, fieldName, n, *f.Min)
		}
		if f.Max != nil && n > *f.Max {
			return fmt.Errorf("%w: item %q field %q value %v exceeds max %v", ErrInvalidData, itemID, fieldName, n, *f.Max)
		}
	}
	return nil
}

// DataValue is one numeric or string value stored in a stack's per-instance Data map.
type DataValue struct {
	// Kind is DataNumber or DataString.
	Kind DataKind
	// Number holds the numeric value when Kind is DataNumber.
	Number float64
	// String holds the string value when Kind is DataString.
	String string
}

// NumberData returns a numeric DataValue.
func NumberData(n float64) DataValue {
	return DataValue{Kind: DataNumber, Number: normalizeFloat(n)}
}

// StringData returns a string DataValue.
func StringData(s string) DataValue {
	return DataValue{Kind: DataString, String: s}
}

func (v DataValue) normalized() DataValue {
	if v.Kind == DataNumber {
		v.Number = normalizeFloat(v.Number)
		v.String = ""
	} else if v.Kind == DataString {
		v.Number = 0
	}
	return v
}

// Equal reports whether v and other hold the same kind and value.
func (v DataValue) Equal(other DataValue) bool {
	if v.Kind != other.Kind {
		return false
	}
	switch v.Kind {
	case DataNumber:
		return normalizeFloat(v.Number) == normalizeFloat(other.Number)
	case DataString:
		return v.String == other.String
	default:
		return true
	}
}

// Validate reports whether v is a valid finite DataNumber or a DataString.
func (v DataValue) Validate() error {
	switch v.Kind {
	case DataNumber:
		if math.IsNaN(v.Number) || math.IsInf(v.Number, 0) {
			return fmt.Errorf("%w: non-finite number", ErrInvalidData)
		}
		return nil
	case DataString:
		return nil
	default:
		return fmt.Errorf("%w: unsupported value kind %q", ErrInvalidData, v.Kind)
	}
}

// MarshalJSON encodes v as a JSON number or string.
func (v DataValue) MarshalJSON() ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	switch v.Kind {
	case DataNumber:
		return json.Marshal(normalizeFloat(v.Number))
	case DataString:
		return json.Marshal(v.String)
	default:
		return nil, fmt.Errorf("%w: unsupported value kind %q", ErrInvalidData, v.Kind)
	}
}

// UnmarshalJSON decodes a finite JSON number or JSON string into v, refusing null, booleans, arrays and objects.
func (v *DataValue) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidData, err)
	}
	if _, extra := dec.Token(); extra != io.EOF {
		return fmt.Errorf("%w: unexpected trailing data", ErrInvalidData)
	}
	switch val := tok.(type) {
	case json.Number:
		f, err := val.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%w: invalid number %q", ErrInvalidData, val.String())
		}
		*v = NumberData(f)
		return nil
	case string:
		*v = StringData(val)
		return nil
	default:
		return fmt.Errorf("%w: data value must be a number or string, got %T", ErrInvalidData, tok)
	}
}

// MarshalYAML encodes v deterministically as a YAML number (integer scalar when an exact safe integer, float otherwise) or string.
func (v DataValue) MarshalYAML() (any, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	switch v.Kind {
	case DataNumber:
		n := normalizeFloat(v.Number)
		const maxExactInt = 1 << 53
		if math.Trunc(n) == n && n >= -maxExactInt && n <= maxExactInt {
			return int64(n), nil
		}
		return n, nil
	case DataString:
		return v.String, nil
	default:
		return nil, fmt.Errorf("%w: unsupported value kind %q", ErrInvalidData, v.Kind)
	}
}

// UnmarshalYAML decodes a YAML number or string scalar into v, refusing null, booleans, sequences and mappings.
func (v *DataValue) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("%w: data value must be a number or string", ErrInvalidData)
	}
	switch n.ShortTag() {
	case "!!int":
		if iv, err := strconv.ParseInt(n.Value, 0, 64); err == nil {
			*v = NumberData(float64(iv))
			return nil
		}
		f, err := strconv.ParseFloat(n.Value, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%w: invalid integer %q", ErrInvalidData, n.Value)
		}
		*v = NumberData(f)
		return nil
	case "!!float":
		var f float64
		if err := n.Decode(&f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%w: invalid number %q", ErrInvalidData, n.Value)
		}
		*v = NumberData(f)
		return nil
	case "!!str":
		*v = StringData(n.Value)
		return nil
	default:
		return fmt.Errorf("%w: data value must be a number or string, got %s", ErrInvalidData, n.ShortTag())
	}
}

// StackData holds per-stack instance fields declared on an item's ItemDef, such as durability, quality or a custom name.
// A nil and an empty StackData are equivalent.
type StackData map[string]DataValue

// Clone returns an independent copy of d, or nil when d is empty.
func (d StackData) Clone() StackData {
	if len(d) == 0 {
		return nil
	}
	out := make(StackData, len(d))
	for k, v := range d {
		out[k] = v.normalized()
	}
	return out
}

// Equal reports whether d and other contain the exact same keys and equal values.
func (d StackData) Equal(other StackData) bool {
	if len(d) != len(other) {
		return false
	}
	for k, v := range d {
		ov, ok := other[k]
		if !ok || !v.Equal(ov) {
			return false
		}
	}
	return true
}

// Number returns the numeric value stored under key and whether it exists with DataNumber kind.
func (d StackData) Number(key string) (float64, bool) {
	v, ok := d[key]
	if !ok || v.Kind != DataNumber {
		return 0, false
	}
	return normalizeFloat(v.Number), true
}

// String returns the string value stored under key and whether it exists with DataString kind.
func (d StackData) String(key string) (string, bool) {
	v, ok := d[key]
	if !ok || v.Kind != DataString {
		return "", false
	}
	return v.String, true
}

// validateStackData checks data against def.Data and returns a normalized copy.
// When applyDefaults is true, declared fields with a Default not present in data are filled in.
func validateStackData(itemID string, fields map[string]DataField, data StackData, applyDefaults bool) (StackData, error) {
	if len(data) == 0 && !applyDefaults {
		return nil, nil
	}
	var out StackData
	if len(data) > 0 {
		keys := make([]string, 0, len(data))
		for k := range data {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out = make(StackData, len(data))
		for _, k := range keys {
			spec, ok := fields[k]
			if !ok {
				return nil, fmt.Errorf("%w: item %q has no declared data field %q", ErrInvalidData, itemID, k)
			}
			v := data[k].normalized()
			if err := spec.validateValue(itemID, k, v); err != nil {
				return nil, err
			}
			out[k] = v
		}
	}
	if applyDefaults && len(fields) > 0 {
		for k, spec := range fields {
			if spec.Default == nil {
				continue
			}
			if _, present := out[k]; present {
				continue
			}
			if out == nil {
				out = make(StackData)
			}
			out[k] = spec.Default.normalized()
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// filterMigratedData retains only fields declared on target item's Data schema and valid for it when migrating a saved stack to a different item ID.
func filterMigratedData(itemID string, fields map[string]DataField, data StackData) StackData {
	if len(data) == 0 || len(fields) == 0 {
		return nil
	}
	var out StackData
	for k, v := range data {
		spec, ok := fields[k]
		if !ok {
			continue
		}
		nv := v.normalized()
		if err := spec.validateValue(itemID, k, nv); err != nil {
			continue
		}
		if out == nil {
			out = make(StackData)
		}
		out[k] = nv
	}
	return out
}

func validateRawStackData(path string, data StackData) error {
	if len(data) == 0 {
		return nil
	}
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if strings.TrimSpace(k) == "" || !validName(k) {
			return loaderr.Errorf(loaderr.Join(path, k), "give each data field a non-empty identifier without whitespace or control characters", "inventory: invalid data field name %q", k)
		}
		if err := data[k].Validate(); err != nil {
			return loaderr.Errorf(loaderr.Join(path, k), "set the data field to a finite number or string", "%v", err)
		}
	}
	return nil
}

func normalizeFloat(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}
