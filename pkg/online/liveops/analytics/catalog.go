package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// CatalogVersion is the schema version of an analytics event catalog YAML file.
const CatalogVersion = 1

const (
	fixCatalog        = "write catalog.yaml as version: 1 with optional unknownEvents (accept or refuse), limits and an events list"
	fixCatalogVersion = "set version: 1"
)

// UnknownEventPolicy controls how the collector handles events not listed in the catalog.
type UnknownEventPolicy string

const (
	// UnknownEventsAccept validates unknown events against the global limits and accepts them (default).
	UnknownEventsAccept UnknownEventPolicy = "accept"
	// UnknownEventsRefuse rejects any event whose name is not declared in Catalog.Events.
	UnknownEventsRefuse UnknownEventPolicy = "refuse"
)

// PropertyType restricts the JSON scalar kind accepted for a cataloged property.
type PropertyType string

const (
	// PropertyAny accepts any finite JSON scalar (default when omitted).
	PropertyAny PropertyType = "any"
	// PropertyString accepts only string values.
	PropertyString PropertyType = "string"
	// PropertyNumber accepts only finite numeric values.
	PropertyNumber PropertyType = "number"
	// PropertyBool accepts only boolean values.
	PropertyBool PropertyType = "bool"
)

// PropertySpec declares validation rules for one event property.
type PropertySpec struct {
	// Name is the property key (unique within its EventSpec, never a forbidden PII key).
	Name string `yaml:"name"`
	// Type restricts the scalar type: any, string, number or bool (defaults to any).
	Type PropertyType `yaml:"type,omitempty"`
	// Required requires the property to be present and non-nil on every matching event.
	Required bool `yaml:"required,omitempty"`
	// MaxLength caps string byte length for this property (0 uses the catalog default).
	MaxLength int `yaml:"maxLength,omitempty"`
}

// EventSpec declares validation rules for one named analytics event.
type EventSpec struct {
	// Name is the unique event name.
	Name string `yaml:"name"`
	// Description documents the event's meaning for analysts and reviewers.
	Description string `yaml:"description,omitempty"`
	// MaxProperties overrides the maximum number of properties for this event (0 uses the catalog default).
	MaxProperties int `yaml:"maxProperties,omitempty"`
	// MaxBytes overrides the maximum encoded size for this event (0 uses the catalog default).
	MaxBytes int `yaml:"maxBytes,omitempty"`
	// Properties declares typed or required properties for this event.
	Properties []PropertySpec `yaml:"properties,omitempty"`
}

// Catalog is a versioned YAML schema declaring valid analytics events and size caps.
type Catalog struct {
	// Version must equal CatalogVersion (1).
	Version int `yaml:"version"`
	// UnknownEvents controls whether unlisted event names are accepted ("accept", default) or refused ("refuse").
	UnknownEvents UnknownEventPolicy `yaml:"unknownEvents,omitempty"`
	// MaxProperties caps properties per event (0 uses DefaultMaxProperties).
	MaxProperties int `yaml:"maxProperties,omitempty"`
	// MaxPropertyLength caps string property byte length (0 uses DefaultMaxPropertyStringLength).
	MaxPropertyLength int `yaml:"maxPropertyLength,omitempty"`
	// MaxEventBytes caps encoded event size in bytes (0 uses DefaultMaxEventBytes).
	MaxEventBytes int `yaml:"maxEventBytes,omitempty"`
	// Events lists known events in declaration order.
	Events []EventSpec `yaml:"events,omitempty"`

	byName map[string]compiledEvent
}

type compiledEvent struct {
	spec  EventSpec
	props map[string]PropertySpec
}

// ParseCatalog parses and validates a strict versioned analytics catalog YAML document.
// Unknown fields, trailing YAML documents, unsupported versions, duplicate names and forbidden property keys are refused with a *loaderr.Error.
func ParseCatalog(data []byte) (*Catalog, error) {
	c, err := parseCatalog(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixCatalog)
	}
	return c, nil
}

func parseCatalog(data []byte) (*Catalog, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixCatalog, "analytics: empty catalog YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Catalog
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("analytics: parse catalog YAML: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the catalog; remove the trailing --- document", "analytics: catalog has trailing YAML documents")
		}
		return nil, fmt.Errorf("analytics: parse catalog YAML: %w", err)
	}
	if err := c.compile(); err != nil {
		return nil, err
	}
	return &c, nil
}

// EncodeCatalog writes deterministic YAML for c after validating it.
func EncodeCatalog(c *Catalog) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Validate checks the catalog's version, policy, limits and event/property declarations.
func (c *Catalog) Validate() error {
	if c == nil {
		return loaderr.Errorf("", fixCatalog, "analytics: nil catalog")
	}
	return c.compile()
}

func (c *Catalog) compile() error {
	byName, err := c.compileMap()
	if err != nil {
		return err
	}
	c.byName = byName
	return nil
}

func (c *Catalog) compileMap() (map[string]compiledEvent, error) {
	if c.Version != CatalogVersion {
		return nil, loaderr.Errorf("version", fixCatalogVersion, "analytics: catalog version must be %d, got %d", CatalogVersion, c.Version)
	}
	switch c.UnknownEvents {
	case "", UnknownEventsAccept, UnknownEventsRefuse:
	default:
		return nil, loaderr.Errorf("unknownEvents", `set unknownEvents to "accept" or "refuse"`, "analytics: invalid unknownEvents %q", c.UnknownEvents)
	}
	if c.MaxProperties < 0 {
		return nil, loaderr.Errorf("maxProperties", "set maxProperties to a non-negative integer", "analytics: negative maxProperties %d", c.MaxProperties)
	}
	if c.MaxPropertyLength < 0 {
		return nil, loaderr.Errorf("maxPropertyLength", "set maxPropertyLength to a non-negative integer", "analytics: negative maxPropertyLength %d", c.MaxPropertyLength)
	}
	if c.MaxEventBytes < 0 {
		return nil, loaderr.Errorf("maxEventBytes", "set maxEventBytes to a non-negative integer", "analytics: negative maxEventBytes %d", c.MaxEventBytes)
	}
	byName := make(map[string]compiledEvent, len(c.Events))
	for i, ev := range c.Events {
		field := fmt.Sprintf("events[%d]", i)
		if err := ValidateEventName(ev.Name, DefaultMaxEventNameLength); err != nil {
			return nil, loaderr.Errorf(field+".name", "use an ASCII identifier starting with a letter (letters, digits, '_', '.' or '-')", "analytics: %v", err)
		}
		if _, dup := byName[ev.Name]; dup {
			return nil, loaderr.Errorf(field+".name", "give each event in the catalog a unique name", "analytics: duplicate event %q", ev.Name)
		}
		if ev.MaxProperties < 0 {
			return nil, loaderr.Errorf(field+".maxProperties", "set maxProperties to a non-negative integer", "analytics: event %q has negative maxProperties %d", ev.Name, ev.MaxProperties)
		}
		if ev.MaxBytes < 0 {
			return nil, loaderr.Errorf(field+".maxBytes", "set maxBytes to a non-negative integer", "analytics: event %q has negative maxBytes %d", ev.Name, ev.MaxBytes)
		}
		propMap := make(map[string]PropertySpec, len(ev.Properties))
		for j, p := range ev.Properties {
			pfield := fmt.Sprintf("%s.properties[%d]", field, j)
			if err := ValidatePropertyKey(p.Name, DefaultMaxPropertyKeyLength); err != nil {
				return nil, loaderr.Errorf(pfield+".name", "use a non-PII ASCII identifier starting with a letter", "analytics: event %q: %v", ev.Name, err)
			}
			if _, dup := propMap[p.Name]; dup {
				return nil, loaderr.Errorf(pfield+".name", "declare each property name once per event", "analytics: event %q has duplicate property %q", ev.Name, p.Name)
			}
			switch p.Type {
			case "", PropertyAny, PropertyString, PropertyNumber, PropertyBool:
			default:
				return nil, loaderr.Errorf(pfield+".type", `set property type to "any", "string", "number" or "bool"`, "analytics: event %q property %q has invalid type %q", ev.Name, p.Name, p.Type)
			}
			if p.MaxLength < 0 {
				return nil, loaderr.Errorf(pfield+".maxLength", "set maxLength to a non-negative integer", "analytics: event %q property %q has negative maxLength %d", ev.Name, p.Name, p.MaxLength)
			}
			propMap[p.Name] = p
		}
		byName[ev.Name] = compiledEvent{spec: ev, props: propMap}
	}
	return byName, nil
}

// Limits returns the global event Limits derived from the catalog.
func (c *Catalog) Limits() Limits {
	if c == nil {
		return DefaultLimits()
	}
	return Limits{
		MaxProperties:           c.MaxProperties,
		MaxPropertyStringLength: c.MaxPropertyLength,
		MaxEventBytes:           c.MaxEventBytes,
	}.normalized()
}

// ValidateEvent validates ev against the catalog's global caps, unknown-event
// policy and per-event property specifications.
func (c *Catalog) ValidateEvent(ev Event) error {
	if c == nil {
		return ValidateEvent(ev, DefaultLimits())
	}
	byName := c.byName
	if byName == nil && len(c.Events) > 0 {
		var err error
		byName, err = c.compileMap()
		if err != nil {
			return err
		}
	}
	lim := c.Limits()
	if err := ValidateEvent(ev, lim); err != nil {
		return err
	}
	compiled, known := byName[ev.Name]
	if !known {
		if c.UnknownEvents == UnknownEventsRefuse {
			return fmt.Errorf("%w: %q", ErrUnknownEvent, ev.Name)
		}
		return nil
	}
	if compiled.spec.MaxProperties > 0 && len(ev.Properties) > compiled.spec.MaxProperties {
		return fmt.Errorf("%w: event %q has %d properties, max %d", ErrTooManyProperties, ev.Name, len(ev.Properties), compiled.spec.MaxProperties)
	}
	if compiled.spec.MaxBytes > 0 && approxEventBytes(ev) > compiled.spec.MaxBytes {
		return fmt.Errorf("%w: event %q exceeds %d bytes", ErrEventTooLarge, ev.Name, compiled.spec.MaxBytes)
	}
	for _, spec := range compiled.spec.Properties {
		val, ok := ev.Properties[spec.Name]
		if !ok || val == nil {
			if spec.Required {
				return fmt.Errorf("%w: event %q requires %q", ErrMissingProperty, ev.Name, spec.Name)
			}
			continue
		}
		if err := checkPropertyType(val, spec.Type); err != nil {
			return fmt.Errorf("event %q property %q: %w", ev.Name, spec.Name, err)
		}
		if spec.MaxLength > 0 {
			if s, isStr := val.(string); isStr && len(s) > spec.MaxLength {
				return fmt.Errorf("%w: event %q property %q length %d exceeds %d", ErrPropertyTooLarge, ev.Name, spec.Name, len(s), spec.MaxLength)
			}
		}
	}
	return nil
}

func checkPropertyType(v any, want PropertyType) error {
	switch want {
	case "", PropertyAny:
		return nil
	case PropertyString:
		if _, ok := v.(string); !ok {
			return fmt.Errorf("%w: want string, got %T", ErrPropertyTypeMismatch, v)
		}
	case PropertyBool:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%w: want bool, got %T", ErrPropertyTypeMismatch, v)
		}
	case PropertyNumber:
		switch v.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
			return nil
		default:
			return fmt.Errorf("%w: want number, got %T", ErrPropertyTypeMismatch, v)
		}
	}
	return nil
}
