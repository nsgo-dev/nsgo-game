package remoteconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// FormatVersion is the remoteconfig.yaml schema version this package reads and writes.
const FormatVersion = 1

// SchemaURL is where the JSON Schema of version 1 remoteconfig.yaml files is published.
const SchemaURL = "https://nsgo.games/schemas/remoteconfig.v1.json"

// SchemaComment is the yaml-language-server comment written at the top of Marshal output.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

const (
	maxIdentifierLen = 128

	fixDocument        = "write remoteconfig.yaml starting with version: 1 and optional keys, rules and experiments"
	fixDocumentVersion = "set version: 1 at the top of remoteconfig.yaml"
	fixYAMLRef         = "write values directly without YAML anchors, aliases, merge keys or duplicate keys"
	fixVersion         = `write a semantic version such as "1.2.0"`
	fixStoreURL        = `write an https store URL such as "https://apps.apple.com/app/id123456"`
	fixDuration        = `write a non-negative Go duration such as "24h" or "168h0m0s"`
	fixTimestamp       = "write an RFC 3339 timestamp with an explicit time-zone offset such as 2026-10-24T04:00:00Z"
)

// ValueType is the declared scalar type of a remote config key.
type ValueType string

const (
	// TypeBool declares a boolean remote config key.
	TypeBool ValueType = "bool"
	// TypeInt declares a 64-bit signed integer remote config key.
	TypeInt ValueType = "int"
	// TypeFloat declares a finite 64-bit floating-point remote config key.
	TypeFloat ValueType = "float"
	// TypeString declares a UTF-8 string remote config key.
	TypeString ValueType = "string"
)

// Valid reports whether t is one of the supported ValueType values.
func (t ValueType) Valid() bool {
	switch t {
	case TypeBool, TypeInt, TypeFloat, TypeString:
		return true
	default:
		return false
	}
}

// PropertyOp is the comparison operator used by a PropertyCondition.
type PropertyOp string

const (
	// OpEq matches when the property equals Value (the default when Op is empty).
	OpEq PropertyOp = "eq"
	// OpNeq matches when the property is present and does not equal Value.
	OpNeq PropertyOp = "neq"
	// OpGt matches when a numeric property is strictly greater than Value.
	OpGt PropertyOp = "gt"
	// OpGte matches when a numeric property is greater than or equal to Value.
	OpGte PropertyOp = "gte"
	// OpLt matches when a numeric property is strictly less than Value.
	OpLt PropertyOp = "lt"
	// OpLte matches when a numeric property is less than or equal to Value.
	OpLte PropertyOp = "lte"
	// OpIn matches when the property equals any element of the Value list.
	OpIn PropertyOp = "in"
	// OpExists matches when the property key is present with any non-nil value.
	OpExists PropertyOp = "exists"
)

// Valid reports whether op is empty or one of the supported PropertyOp values.
func (op PropertyOp) Valid() bool {
	switch op {
	case "", OpEq, OpNeq, OpGt, OpGte, OpLt, OpLte, OpIn, OpExists:
		return true
	default:
		return false
	}
}

// Document is the root of a versioned remoteconfig.yaml file.
type Document struct {
	// Version is the schema version; it must equal FormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Serial is an optional monotonically increasing revision number for anti-rollback protection on clients.
	Serial int64 `yaml:"serial,omitempty" schema:"minimum=0"`
	// MinAppVersion optionally declares a forced-update minimum version and store links.
	MinAppVersion *MinAppVersion `yaml:"minAppVersion,omitempty"`
	// Keys lists every declared remote config key with its type and default value, in declaration order.
	Keys []Key `yaml:"keys,omitempty"`
	// Rules lists ordered targeting audiences and their key overrides; the first matching rule wins per key.
	Rules []Rule `yaml:"rules,omitempty"`
	// Experiments lists A/B experiments with deterministic bucketing, weighted variants and optional windows.
	Experiments []Experiment `yaml:"experiments,omitempty"`
	// Signature is an optional Ed25519 signature ("v1.<keyID>.<base64url>") over the canonical unsigned document.
	Signature string `yaml:"signature,omitempty"`
}

// MinAppVersion declares a forced-update floor and optional store links for games without a dedicated server.
type MinAppVersion struct {
	// Version is the default minimum semantic version required (for example "1.2.0").
	Version string `yaml:"version" schema:"required,minLength=1"`
	// StoreURL is the default HTTPS store link shown when an update is required.
	StoreURL string `yaml:"storeURL,omitempty"`
	// Platforms optionally overrides the minimum version and store link for specific platforms.
	Platforms []PlatformMinVersion `yaml:"platforms,omitempty"`
}

// PlatformMinVersion overrides MinAppVersion for one client platform.
type PlatformMinVersion struct {
	// Platform is the platform identifier (for example "ios", "android", "steam", "web").
	Platform string `yaml:"platform" schema:"required,minLength=1"`
	// Version is the minimum semantic version required on this platform.
	Version string `yaml:"version" schema:"required,minLength=1"`
	// StoreURL is the HTTPS store link for this platform.
	StoreURL string `yaml:"storeURL,omitempty"`
}

// Key declares one typed remote config key and its default value.
type Key struct {
	// Name uniquely identifies the key within the document.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Type is the scalar value type: bool, int, float or string.
	Type ValueType `yaml:"type" schema:"required,enum=bool|int|float|string"`
	// Default is the typed fallback value used when no experiment or rule overrides this key.
	Default any `yaml:"default" schema:"required"`
	// Description is an optional human-readable note explaining how the game uses this key.
	Description string `yaml:"description,omitempty"`
}

// Rule targets a player audience and overrides one or more declared keys when its Condition matches.
type Rule struct {
	// ID uniquely identifies the rule within the document.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Description is an optional note describing the audience or intent of this rule.
	Description string `yaml:"description,omitempty"`
	// When defines the audience predicates (logical AND). An empty Condition matches every player.
	When Condition `yaml:"when,omitempty"`
	// Values overrides one or more declared keys with values matching each key's declared Type.
	Values map[string]any `yaml:"values" schema:"required"`
}

// Condition defines audience predicates evaluated against an Identity. All specified fields must match.
type Condition struct {
	// Platforms matches when Identity.Platform equals any listed platform (case-insensitive).
	Platforms []string `yaml:"platforms,omitempty"`
	// MinAppVersion matches when Identity.AppVersion is greater than or equal to this semantic version.
	MinAppVersion string `yaml:"minAppVersion,omitempty"`
	// MaxAppVersion matches when Identity.AppVersion is less than or equal to this semantic version.
	MaxAppVersion string `yaml:"maxAppVersion,omitempty"`
	// Locales matches when Identity.Locale equals or has a BCP 47 language prefix matching any listed tag (case-insensitive).
	Locales []string `yaml:"locales,omitempty"`
	// Countries matches when Identity.Country equals any listed ISO 3166-1 alpha-2 country code (case-insensitive).
	Countries []string `yaml:"countries,omitempty"`
	// MinAccountAge matches when now minus Identity.AccountCreated is at least this non-negative Go duration.
	MinAccountAge time.Duration `yaml:"minAccountAge,omitempty"`
	// MaxAccountAge matches when now minus Identity.AccountCreated is at most this non-negative Go duration.
	MaxAccountAge time.Duration `yaml:"maxAccountAge,omitempty"`
	// Properties matches custom per-account scalar properties (for example from analytics.AccountProfile.Properties).
	Properties []PropertyCondition `yaml:"properties,omitempty"`
	// Percentage restricts the match to players whose deterministic bucket in [0, 10000) falls in [Min, Max).
	Percentage *PercentageBucket `yaml:"percentage,omitempty"`
}

// PropertyCondition compares one custom per-account property against Value.
type PropertyCondition struct {
	// Key is the custom property name on Identity.Properties.
	Key string `yaml:"key" schema:"required,minLength=1"`
	// Op is the comparison operator: eq (default), neq, gt, gte, lt, lte, in or exists.
	Op PropertyOp `yaml:"op,omitempty" schema:"enum=eq|neq|gt|gte|lt|lte|in|exists"`
	// Value is the comparison scalar (or list of scalars for OpIn); omitted for OpExists.
	Value any `yaml:"value,omitempty"`
}

// PercentageBucket selects a half-open range [Min, Max) of the 10,000 deterministic buckets (basis points).
type PercentageBucket struct {
	// Salt separates this rollout's hash space from other rollouts and experiments.
	Salt string `yaml:"salt" schema:"required,minLength=1"`
	// Min is the inclusive lower bucket bound in [0, 9999].
	Min int `yaml:"min,omitempty" schema:"minimum=0,maximum=9999"`
	// Max is the exclusive upper bucket bound in [1, 10000]; it must be strictly greater than Min.
	Max int `yaml:"max" schema:"required,minimum=1,maximum=10000"`
}

// Experiment defines a deterministic A/B test with weighted variants and an optional schedule window.
type Experiment struct {
	// ID uniquely identifies the experiment within the document and in exposure events.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Description is an optional summary of the experiment's hypothesis.
	Description string `yaml:"description,omitempty"`
	// Salt hashes with the player's AccountID (or InstallID) to place them in a stable bucket in [0, 10000).
	Salt string `yaml:"salt" schema:"required,minLength=1"`
	// When optionally restricts eligibility to players matching the Condition.
	When *Condition `yaml:"when,omitempty"`
	// Start is an optional inclusive RFC 3339 timestamp when the experiment activates (mutually exclusive with Event).
	Start time.Time `yaml:"start,omitempty"`
	// End is an optional exclusive RFC 3339 timestamp when the experiment ends (mutually exclusive with Event).
	End time.Time `yaml:"end,omitempty"`
	// Event optionally binds the experiment window to an event ID in a schedule.Schedule (mutually exclusive with Start/End).
	Event string `yaml:"event,omitempty"`
	// Variants lists the experiment's variants and their weights in basis points (sum must be in 1..10000).
	Variants []Variant `yaml:"variants" schema:"required"`
}

// Variant is one arm of an Experiment.
type Variant struct {
	// ID uniquely identifies the variant within its Experiment.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Weight is the variant's traffic allocation in basis points (0..10000; 100 = 1%).
	Weight int `yaml:"weight" schema:"required,minimum=0,maximum=10000"`
	// Values overrides one or more declared keys when this variant is assigned; omitted for a pure control arm.
	Values map[string]any `yaml:"values,omitempty"`
}

// Wire structs for strict YAML decoding and canonical marshaling.

type documentWire struct {
	Version       int              `yaml:"version"`
	Serial        int64            `yaml:"serial,omitempty"`
	MinAppVersion *MinAppVersion   `yaml:"minAppVersion,omitempty"`
	Keys          []keyWire        `yaml:"keys,omitempty"`
	Rules         []ruleWire       `yaml:"rules,omitempty"`
	Experiments   []experimentWire `yaml:"experiments,omitempty"`
	Signature     string           `yaml:"signature,omitempty"`
}

type keyWire struct {
	Name        string    `yaml:"name"`
	Type        ValueType `yaml:"type"`
	Default     yaml.Node `yaml:"default"`
	Description string    `yaml:"description,omitempty"`
}

type keyOutWire struct {
	Name        string    `yaml:"name"`
	Type        ValueType `yaml:"type"`
	Default     any       `yaml:"default"`
	Description string    `yaml:"description,omitempty"`
}

type ruleWire struct {
	ID          string         `yaml:"id"`
	Description string         `yaml:"description,omitempty"`
	When        conditionWire  `yaml:"when,omitempty"`
	Values      map[string]any `yaml:"values"`
}

type conditionWire struct {
	Platforms     []string            `yaml:"platforms,omitempty"`
	MinAppVersion string              `yaml:"minAppVersion,omitempty"`
	MaxAppVersion string              `yaml:"maxAppVersion,omitempty"`
	Locales       []string            `yaml:"locales,omitempty"`
	Countries     []string            `yaml:"countries,omitempty"`
	MinAccountAge string              `yaml:"minAccountAge,omitempty"`
	MaxAccountAge string              `yaml:"maxAccountAge,omitempty"`
	Properties    []PropertyCondition `yaml:"properties,omitempty"`
	Percentage    *PercentageBucket   `yaml:"percentage,omitempty"`
}

type experimentWire struct {
	ID          string         `yaml:"id"`
	Description string         `yaml:"description,omitempty"`
	Salt        string         `yaml:"salt"`
	When        *conditionWire `yaml:"when,omitempty"`
	Start       yaml.Node      `yaml:"start,omitempty"`
	End         yaml.Node      `yaml:"end,omitempty"`
	Event       string         `yaml:"event,omitempty"`
	Variants    []Variant      `yaml:"variants"`
}

type documentOutWire struct {
	Version       int                 `yaml:"version"`
	Serial        int64               `yaml:"serial,omitempty"`
	MinAppVersion *MinAppVersion      `yaml:"minAppVersion,omitempty"`
	Keys          []keyOutWire        `yaml:"keys,omitempty"`
	Rules         []ruleOutWire       `yaml:"rules,omitempty"`
	Experiments   []experimentOutWire `yaml:"experiments,omitempty"`
	Signature     string              `yaml:"signature,omitempty"`
}

type ruleOutWire struct {
	ID          string         `yaml:"id"`
	Description string         `yaml:"description,omitempty"`
	When        *conditionWire `yaml:"when,omitempty"`
	Values      map[string]any `yaml:"values"`
}

type experimentOutWire struct {
	ID          string         `yaml:"id"`
	Description string         `yaml:"description,omitempty"`
	Salt        string         `yaml:"salt"`
	When        *conditionWire `yaml:"when,omitempty"`
	Start       string         `yaml:"start,omitempty"`
	End         string         `yaml:"end,omitempty"`
	Event       string         `yaml:"event,omitempty"`
	Variants    []Variant      `yaml:"variants"`
}

// Parse decodes and validates a strict version 1 remoteconfig.yaml document.
// Unknown fields, duplicate keys, YAML anchors/aliases/merge keys, trailing
// documents, unsupported versions, type mismatches, invalid semver ranges and
// invalid experiment weights are refused with a *loaderr.Error naming the line,
// field and fix.
func Parse(data []byte) (*Document, error) {
	doc, err := parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixDocument)
	}
	return doc, nil
}

func parse(data []byte) (*Document, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixDocument, "remoteconfig: empty remoteconfig.yaml")
	}
	if err := inspectYAMLTree(data); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var wire documentWire
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("remoteconfig: parse: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep a single YAML document in remoteconfig.yaml and remove any trailing --- separator", "remoteconfig: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("remoteconfig: parse: %w", err)
	}

	doc := &Document{
		Version:       wire.Version,
		Serial:        wire.Serial,
		MinAppVersion: wire.MinAppVersion,
		Signature:     wire.Signature,
	}

	if len(wire.Keys) > 0 {
		doc.Keys = make([]Key, len(wire.Keys))
		for i, kw := range wire.Keys {
			var defVal any
			if kw.Default.Kind != 0 {
				if err := kw.Default.Decode(&defVal); err != nil {
					return nil, loaderr.Errorf(fmt.Sprintf("keys[%d].default", i), "set default to a scalar matching the key's type", "remoteconfig: decode default: %v", err)
				}
			}
			doc.Keys[i] = Key{
				Name:        kw.Name,
				Type:        kw.Type,
				Default:     defVal,
				Description: kw.Description,
			}
		}
	}

	if len(wire.Rules) > 0 {
		doc.Rules = make([]Rule, len(wire.Rules))
		for i, rw := range wire.Rules {
			cond, err := decodeConditionWire(rw.When, fmt.Sprintf("rules[%d].when", i))
			if err != nil {
				return nil, err
			}
			doc.Rules[i] = Rule{
				ID:          rw.ID,
				Description: rw.Description,
				When:        cond,
				Values:      rw.Values,
			}
		}
	}

	if len(wire.Experiments) > 0 {
		doc.Experiments = make([]Experiment, len(wire.Experiments))
		for i, ew := range wire.Experiments {
			prefix := fmt.Sprintf("experiments[%d]", i)
			var cond *Condition
			if ew.When != nil {
				c, err := decodeConditionWire(*ew.When, prefix+".when")
				if err != nil {
					return nil, err
				}
				cond = &c
			}
			var start, end time.Time
			if ew.Start.Kind != 0 {
				var err error
				start, err = parseTimestampNode(ew.Start, prefix+".start", "start")
				if err != nil {
					return nil, err
				}
			}
			if ew.End.Kind != 0 {
				var err error
				end, err = parseTimestampNode(ew.End, prefix+".end", "end")
				if err != nil {
					return nil, err
				}
			}
			doc.Experiments[i] = Experiment{
				ID:          ew.ID,
				Description: ew.Description,
				Salt:        ew.Salt,
				When:        cond,
				Start:       start,
				End:         end,
				Event:       ew.Event,
				Variants:    ew.Variants,
			}
		}
	}

	if err := doc.normalizeAndValidate(); err != nil {
		return nil, err
	}
	return doc, nil
}

// inspectYAMLTree refuses duplicate keys, YAML anchors/aliases and merge keys so
// signed documents have an unambiguous single interpretation.
func inspectYAMLTree(data []byte) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("remoteconfig: parse: %w", err)
	}
	return walkYAMLNode(&root)
}

func walkYAMLNode(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: "remoteconfig: YAML anchors and aliases are not allowed",
			Fix:     fixYAMLRef,
		}
	}
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]struct{}, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			v := n.Content[i+1]
			if k.Tag == "!!merge" || k.Value == "<<" {
				return &loaderr.Error{
					Line:    k.Line,
					Column:  k.Column,
					Problem: "remoteconfig: YAML merge keys are not allowed",
					Fix:     fixYAMLRef,
				}
			}
			if k.Kind == yaml.ScalarNode {
				if _, dup := seen[k.Value]; dup {
					return &loaderr.Error{
						Line:    k.Line,
						Column:  k.Column,
						Field:   k.Value,
						Problem: fmt.Sprintf("remoteconfig: duplicate YAML key %q", k.Value),
						Fix:     "remove the duplicate key so each mapping key appears once",
					}
				}
				seen[k.Value] = struct{}{}
			}
			if err := walkYAMLNode(k); err != nil {
				return err
			}
			if err := walkYAMLNode(v); err != nil {
				return err
			}
		}
		return nil
	}
	for _, child := range n.Content {
		if err := walkYAMLNode(child); err != nil {
			return err
		}
	}
	return nil
}

func decodeConditionWire(w conditionWire, prefix string) (Condition, error) {
	var minAge, maxAge time.Duration
	if w.MinAccountAge != "" {
		d, err := time.ParseDuration(w.MinAccountAge)
		if err != nil || d < 0 {
			return Condition{}, loaderr.Errorf(prefix+".minAccountAge", fixDuration, "remoteconfig: invalid minAccountAge %q", w.MinAccountAge)
		}
		minAge = d
	}
	if w.MaxAccountAge != "" {
		d, err := time.ParseDuration(w.MaxAccountAge)
		if err != nil || d < 0 {
			return Condition{}, loaderr.Errorf(prefix+".maxAccountAge", fixDuration, "remoteconfig: invalid maxAccountAge %q", w.MaxAccountAge)
		}
		maxAge = d
	}
	return Condition{
		Platforms:     w.Platforms,
		MinAppVersion: w.MinAppVersion,
		MaxAppVersion: w.MaxAppVersion,
		Locales:       w.Locales,
		Countries:     w.Countries,
		MinAccountAge: minAge,
		MaxAccountAge: maxAge,
		Properties:    w.Properties,
		Percentage:    w.Percentage,
	}, nil
}

func parseTimestampNode(n yaml.Node, field, label string) (time.Time, error) {
	if n.Kind != yaml.ScalarNode || (n.ShortTag() != "!!timestamp" && n.ShortTag() != "!!str") {
		return time.Time{}, &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Field:   field,
			Problem: fmt.Sprintf("remoteconfig: invalid %s timestamp %q", label, n.Value),
			Fix:     fixTimestamp,
		}
	}
	t, err := time.Parse(time.RFC3339Nano, n.Value)
	if err != nil {
		return time.Time{}, &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Field:   field,
			Problem: fmt.Sprintf("remoteconfig: invalid %s timestamp %q: %v", label, n.Value, err),
			Fix:     fixTimestamp,
			Err:     err,
		}
	}
	return t, nil
}

// Validate checks that d is a valid version 1 remoteconfig document without mutating it.
func (d *Document) Validate() error {
	if d == nil {
		return loaderr.Errorf("", fixDocument, "remoteconfig: nil document")
	}
	cp := d.Clone()
	return cp.normalizeAndValidate()
}

func (d *Document) normalizeAndValidate() error {
	if d == nil {
		return loaderr.Errorf("", fixDocument, "remoteconfig: nil document")
	}
	if d.Version != FormatVersion {
		return loaderr.Errorf("version", fixDocumentVersion, "remoteconfig: unsupported version %d (want %d)", d.Version, FormatVersion)
	}
	if d.Serial < 0 {
		return loaderr.Errorf("serial", "set serial to a non-negative integer", "remoteconfig: negative serial %d", d.Serial)
	}
	if d.MinAppVersion != nil {
		if err := validateMinAppVersion(d.MinAppVersion); err != nil {
			return err
		}
	}

	keyTypes := make(map[string]ValueType, len(d.Keys))
	for i := range d.Keys {
		k := &d.Keys[i]
		prefix := fmt.Sprintf("keys[%d]", i)
		if !validIdentifier(k.Name) {
			return loaderr.Errorf(prefix+".name", "use ASCII letters, digits, '-', '_' or '.' (1..128 chars)", "remoteconfig: invalid key name %q", k.Name)
		}
		if _, dup := keyTypes[k.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each key a unique name", "remoteconfig: duplicate key %q", k.Name)
		}
		if !k.Type.Valid() {
			return loaderr.Errorf(prefix+".type", `set type to "bool", "int", "float" or "string"`, "remoteconfig: key %q has unsupported type %q", k.Name, k.Type)
		}
		norm, err := normalizeTypedValue(k.Type, k.Default)
		if err != nil {
			return loaderr.Errorf(prefix+".default", fmt.Sprintf("set default to a %s value", k.Type), "remoteconfig: key %q default: %v", k.Name, err)
		}
		k.Default = norm
		keyTypes[k.Name] = k.Type
	}

	seenRules := make(map[string]struct{}, len(d.Rules))
	for i := range d.Rules {
		r := &d.Rules[i]
		prefix := fmt.Sprintf("rules[%d]", i)
		if !validIdentifier(r.ID) {
			return loaderr.Errorf(prefix+".id", "use ASCII letters, digits, '-', '_' or '.' (1..128 chars)", "remoteconfig: invalid rule id %q", r.ID)
		}
		if _, dup := seenRules[r.ID]; dup {
			return loaderr.Errorf(prefix+".id", "give each rule a unique id", "remoteconfig: duplicate rule id %q", r.ID)
		}
		seenRules[r.ID] = struct{}{}
		if err := normalizeAndValidateCondition(&r.When, prefix+".when"); err != nil {
			return err
		}
		if len(r.Values) == 0 {
			return loaderr.Errorf(prefix+".values", "add at least one declared key override under values", "remoteconfig: rule %q has no values", r.ID)
		}
		if err := normalizeAndValidateOverrides(r.Values, keyTypes, prefix+".values"); err != nil {
			return err
		}
	}

	seenExps := make(map[string]struct{}, len(d.Experiments))
	for i := range d.Experiments {
		exp := &d.Experiments[i]
		prefix := fmt.Sprintf("experiments[%d]", i)
		if !validIdentifier(exp.ID) {
			return loaderr.Errorf(prefix+".id", "use ASCII letters, digits, '-', '_' or '.' (1..128 chars)", "remoteconfig: invalid experiment id %q", exp.ID)
		}
		if _, dup := seenExps[exp.ID]; dup {
			return loaderr.Errorf(prefix+".id", "give each experiment a unique id", "remoteconfig: duplicate experiment id %q", exp.ID)
		}
		seenExps[exp.ID] = struct{}{}
		if strings.TrimSpace(exp.Salt) == "" || strings.ContainsRune(exp.Salt, 0) {
			return loaderr.Errorf(prefix+".salt", "set salt to a non-empty string without NUL bytes", "remoteconfig: experiment %q requires a valid salt", exp.ID)
		}
		if exp.When != nil {
			if err := normalizeAndValidateCondition(exp.When, prefix+".when"); err != nil {
				return err
			}
		}
		if exp.Event != "" {
			if strings.TrimSpace(exp.Event) != exp.Event || strings.ContainsRune(exp.Event, 0) {
				return loaderr.Errorf(prefix+".event", "set event to a schedule event id without leading or trailing spaces", "remoteconfig: experiment %q has invalid event id %q", exp.ID, exp.Event)
			}
			if !exp.Start.IsZero() || !exp.End.IsZero() {
				return loaderr.Errorf(prefix+".event", "set either event or start/end, not both", "remoteconfig: experiment %q cannot set both event and start/end", exp.ID)
			}
		} else if !exp.Start.IsZero() && !exp.End.IsZero() && !exp.End.After(exp.Start) {
			return loaderr.Errorf(prefix+".end", "set end strictly after start", "remoteconfig: experiment %q end (%s) must be after start (%s)", exp.ID, exp.End.Format(time.RFC3339), exp.Start.Format(time.RFC3339))
		}
		if len(exp.Variants) == 0 {
			return loaderr.Errorf(prefix+".variants", "define at least one variant with a positive weight", "remoteconfig: experiment %q has no variants", exp.ID)
		}
		seenVars := make(map[string]struct{}, len(exp.Variants))
		totalWeight := 0
		for j := range exp.Variants {
			v := &exp.Variants[j]
			vPrefix := fmt.Sprintf("%s.variants[%d]", prefix, j)
			if !validIdentifier(v.ID) {
				return loaderr.Errorf(vPrefix+".id", "use ASCII letters, digits, '-', '_' or '.' (1..128 chars)", "remoteconfig: experiment %q invalid variant id %q", exp.ID, v.ID)
			}
			if _, dup := seenVars[v.ID]; dup {
				return loaderr.Errorf(vPrefix+".id", "give each variant in an experiment a unique id", "remoteconfig: experiment %q duplicate variant id %q", exp.ID, v.ID)
			}
			seenVars[v.ID] = struct{}{}
			if v.Weight < 0 || v.Weight > BucketCount {
				return loaderr.Errorf(vPrefix+".weight", "set weight between 0 and 10000 basis points", "remoteconfig: experiment %q variant %q weight %d out of range", exp.ID, v.ID, v.Weight)
			}
			totalWeight += v.Weight
			if len(v.Values) > 0 {
				if err := normalizeAndValidateOverrides(v.Values, keyTypes, vPrefix+".values"); err != nil {
					return err
				}
			}
		}
		if totalWeight <= 0 || totalWeight > BucketCount {
			return loaderr.Errorf(prefix+".variants", "keep total variant weights between 1 and 10000 basis points", "remoteconfig: experiment %q total weight %d must be in 1..%d", exp.ID, totalWeight, BucketCount)
		}
	}

	if d.Signature != "" {
		if _, _, err := parseSignature(d.Signature); err != nil {
			return &loaderr.Error{
				Field:   "signature",
				Problem: err.Error(),
				Fix:     `sign the document with "game remoteconfig sign" or remove the signature field`,
				Err:     err,
			}
		}
	}
	return nil
}

func validateMinAppVersion(m *MinAppVersion) error {
	if !ValidVersion(m.Version) {
		return loaderr.Errorf("minAppVersion.version", fixVersion, "remoteconfig: invalid minAppVersion.version %q", m.Version)
	}
	if m.StoreURL != "" {
		if err := validateHTTPSURL(m.StoreURL); err != nil {
			return loaderr.Errorf("minAppVersion.storeURL", fixStoreURL, "remoteconfig: invalid minAppVersion.storeURL: %v", err)
		}
	}
	seen := make(map[string]struct{}, len(m.Platforms))
	for i, p := range m.Platforms {
		prefix := fmt.Sprintf("minAppVersion.platforms[%d]", i)
		if strings.TrimSpace(p.Platform) == "" || strings.TrimSpace(p.Platform) != p.Platform {
			return loaderr.Errorf(prefix+".platform", `set platform to a non-empty name such as "ios" or "android"`, "remoteconfig: invalid platform %q", p.Platform)
		}
		key := strings.ToLower(p.Platform)
		if _, dup := seen[key]; dup {
			return loaderr.Errorf(prefix+".platform", "list each platform at most once", "remoteconfig: duplicate platform %q in minAppVersion", p.Platform)
		}
		seen[key] = struct{}{}
		if !ValidVersion(p.Version) {
			return loaderr.Errorf(prefix+".version", fixVersion, "remoteconfig: invalid platform %q version %q", p.Platform, p.Version)
		}
		if p.StoreURL != "" {
			if err := validateHTTPSURL(p.StoreURL); err != nil {
				return loaderr.Errorf(prefix+".storeURL", fixStoreURL, "remoteconfig: invalid platform %q storeURL: %v", p.Platform, err)
			}
		}
	}
	return nil
}

func validateHTTPSURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("URL %q must use https with a host", raw)
	}
	return nil
}

func normalizeAndValidateCondition(c *Condition, prefix string) error {
	for i, p := range c.Platforms {
		if strings.TrimSpace(p) == "" {
			return loaderr.Errorf(fmt.Sprintf("%s.platforms[%d]", prefix, i), "remove empty platform entries", "remoteconfig: empty platform in condition")
		}
	}
	for i, loc := range c.Locales {
		if strings.TrimSpace(loc) == "" {
			return loaderr.Errorf(fmt.Sprintf("%s.locales[%d]", prefix, i), "remove empty locale entries", "remoteconfig: empty locale in condition")
		}
	}
	for i, cc := range c.Countries {
		if len(cc) != 2 || !isASCIIAlpha(cc[0]) || !isASCIIAlpha(cc[1]) {
			return loaderr.Errorf(fmt.Sprintf("%s.countries[%d]", prefix, i), `write a 2-letter ISO 3166-1 country code such as "US" or "JP"`, "remoteconfig: invalid country code %q", cc)
		}
	}
	if c.MinAppVersion != "" && !ValidVersion(c.MinAppVersion) {
		return loaderr.Errorf(prefix+".minAppVersion", fixVersion, "remoteconfig: invalid minAppVersion %q", c.MinAppVersion)
	}
	if c.MaxAppVersion != "" && !ValidVersion(c.MaxAppVersion) {
		return loaderr.Errorf(prefix+".maxAppVersion", fixVersion, "remoteconfig: invalid maxAppVersion %q", c.MaxAppVersion)
	}
	if c.MinAppVersion != "" && c.MaxAppVersion != "" {
		cmp, err := CompareVersion(c.MinAppVersion, c.MaxAppVersion)
		if err != nil {
			return loaderr.Errorf(prefix+".maxAppVersion", fixVersion, "%v", err)
		}
		if cmp > 0 {
			return loaderr.Errorf(prefix+".maxAppVersion", "set maxAppVersion greater than or equal to minAppVersion", "remoteconfig: minAppVersion %q exceeds maxAppVersion %q", c.MinAppVersion, c.MaxAppVersion)
		}
	}
	if c.MinAccountAge < 0 {
		return loaderr.Errorf(prefix+".minAccountAge", fixDuration, "remoteconfig: negative minAccountAge %s", c.MinAccountAge)
	}
	if c.MaxAccountAge < 0 {
		return loaderr.Errorf(prefix+".maxAccountAge", fixDuration, "remoteconfig: negative maxAccountAge %s", c.MaxAccountAge)
	}
	if c.MinAccountAge > 0 && c.MaxAccountAge > 0 && c.MinAccountAge > c.MaxAccountAge {
		return loaderr.Errorf(prefix+".maxAccountAge", "set maxAccountAge greater than or equal to minAccountAge", "remoteconfig: minAccountAge %s exceeds maxAccountAge %s", c.MinAccountAge, c.MaxAccountAge)
	}
	for i := range c.Properties {
		pc := &c.Properties[i]
		pPrefix := fmt.Sprintf("%s.properties[%d]", prefix, i)
		if !validIdentifier(pc.Key) {
			return loaderr.Errorf(pPrefix+".key", "use ASCII letters, digits, '-', '_' or '.' (1..128 chars)", "remoteconfig: invalid property key %q", pc.Key)
		}
		if !pc.Op.Valid() {
			return loaderr.Errorf(pPrefix+".op", `set op to one of eq, neq, gt, gte, lt, lte, in or exists`, "remoteconfig: unsupported property op %q", pc.Op)
		}
		op := pc.Op
		if op == "" {
			op = OpEq
		}
		switch op {
		case OpExists:
			if pc.Value != nil {
				return loaderr.Errorf(pPrefix+".value", "omit value when op is exists", "remoteconfig: property %q with op exists must not set value", pc.Key)
			}
		case OpIn:
			list, ok := pc.Value.([]any)
			if !ok || len(list) == 0 {
				return loaderr.Errorf(pPrefix+".value", "provide a non-empty list of scalar values for op in", "remoteconfig: property %q with op in requires a non-empty list", pc.Key)
			}
			normList := make([]any, len(list))
			for j, elem := range list {
				ns, err := normalizeScalar(elem)
				if err != nil {
					return loaderr.Errorf(pPrefix+".value", "use bool, number or string scalars inside the list", "remoteconfig: property %q list[%d]: %v", pc.Key, j, err)
				}
				normList[j] = ns
			}
			pc.Value = normList
		case OpGt, OpGte, OpLt, OpLte:
			ns, err := normalizeScalar(pc.Value)
			if err != nil {
				return loaderr.Errorf(pPrefix+".value", "provide a finite number for numeric comparison", "remoteconfig: property %q: %v", pc.Key, err)
			}
			if _, ok := asFloat64(ns); !ok {
				return loaderr.Errorf(pPrefix+".value", "provide a finite number for numeric comparison", "remoteconfig: property %q op %q requires a numeric value", pc.Key, op)
			}
			pc.Value = ns
		default: // eq, neq
			ns, err := normalizeScalar(pc.Value)
			if err != nil {
				return loaderr.Errorf(pPrefix+".value", "provide a bool, number or string scalar value", "remoteconfig: property %q: %v", pc.Key, err)
			}
			pc.Value = ns
		}
	}
	if c.Percentage != nil {
		if strings.TrimSpace(c.Percentage.Salt) == "" || strings.ContainsRune(c.Percentage.Salt, 0) {
			return loaderr.Errorf(prefix+".percentage.salt", "set percentage.salt to a non-empty string without NUL bytes", "remoteconfig: percentage condition requires a valid salt")
		}
		if c.Percentage.Min < 0 || c.Percentage.Min >= BucketCount {
			return loaderr.Errorf(prefix+".percentage.min", "set min between 0 and 9999", "remoteconfig: percentage.min %d out of range", c.Percentage.Min)
		}
		if c.Percentage.Max <= 0 || c.Percentage.Max > BucketCount {
			return loaderr.Errorf(prefix+".percentage.max", "set max between 1 and 10000", "remoteconfig: percentage.max %d out of range", c.Percentage.Max)
		}
		if c.Percentage.Min >= c.Percentage.Max {
			return loaderr.Errorf(prefix+".percentage.max", "set percentage.max strictly greater than percentage.min", "remoteconfig: percentage min %d must be less than max %d", c.Percentage.Min, c.Percentage.Max)
		}
	}
	return nil
}

func normalizeAndValidateOverrides(values map[string]any, keyTypes map[string]ValueType, prefix string) error {
	for k, v := range values {
		kt, ok := keyTypes[k]
		if !ok {
			return loaderr.Errorf(prefix+"."+k, "declare the key under keys before overriding it", "remoteconfig: override references undeclared key %q", k)
		}
		norm, err := normalizeTypedValue(kt, v)
		if err != nil {
			return loaderr.Errorf(prefix+"."+k, fmt.Sprintf("set %s to a %s value", k, kt), "remoteconfig: override for key %q: %v", k, err)
		}
		values[k] = norm
	}
	return nil
}

func normalizeTypedValue(t ValueType, v any) (any, error) {
	if v == nil {
		return nil, fmt.Errorf("value is required")
	}
	switch t {
	case TypeBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected bool, got %T", v)
		}
		return b, nil
	case TypeInt:
		n, ok := toInt64Exact(v)
		if !ok {
			return nil, fmt.Errorf("expected integer, got %T (%v)", v, v)
		}
		return n, nil
	case TypeFloat:
		f, ok := toFiniteFloat64(v)
		if !ok {
			return nil, fmt.Errorf("expected finite number, got %T (%v)", v, v)
		}
		return f, nil
	case TypeString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		return s, nil
	default:
		return nil, fmt.Errorf("unsupported type %q", t)
	}
}

func normalizeScalar(v any) (any, error) {
	if v == nil {
		return nil, fmt.Errorf("nil scalar")
	}
	switch x := v.(type) {
	case bool:
		return x, nil
	case string:
		return x, nil
	case int:
		return int64(x), nil
	case int64:
		return x, nil
	case uint64:
		if x > math.MaxInt64 {
			return nil, fmt.Errorf("integer %d overflows int64", x)
		}
		return int64(x), nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, fmt.Errorf("non-finite float %v", x)
		}
		return x, nil
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, nil
		}
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("invalid number %q", x)
		}
		return f, nil
	default:
		return nil, fmt.Errorf("unsupported scalar type %T", v)
	}
}

func toInt64Exact(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case uint64:
		if x > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

func toFiniteFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func asFloat64(v any) (float64, bool) {
	return toFiniteFloat64(v)
}

func validIdentifier(s string) bool {
	if len(s) == 0 || len(s) > maxIdentifierLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// Marshal validates d and encodes it as deterministic 2-space YAML prefixed
// with SchemaComment, preserving d.Signature when set so signed documents
// round-trip losslessly.
func Marshal(d *Document) ([]byte, error) {
	body, err := marshalBody(d, true)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(SchemaComment)+1+len(body))
	out = append(out, SchemaComment...)
	out = append(out, '\n')
	out = append(out, body...)
	return out, nil
}

// CanonicalBytes validates d and returns the deterministic 2-space YAML bytes
// of d with Signature omitted. Sign and Verify compute Ed25519 signatures over
// these bytes (prefixed with a domain separator).
func CanonicalBytes(d *Document) ([]byte, error) {
	return marshalBody(d, false)
}

func marshalBody(d *Document, includeSignature bool) ([]byte, error) {
	if d == nil {
		return nil, loaderr.Errorf("", fixDocument, "remoteconfig: nil document")
	}
	clean := d.Clone()
	if !includeSignature {
		clean.Signature = ""
	}
	if err := clean.normalizeAndValidate(); err != nil {
		return nil, err
	}
	wire := documentOutWire{
		Version:       clean.Version,
		Serial:        clean.Serial,
		MinAppVersion: clean.MinAppVersion,
	}
	if includeSignature {
		wire.Signature = clean.Signature
	}
	if len(clean.Keys) > 0 {
		wire.Keys = make([]keyOutWire, len(clean.Keys))
		for i, k := range clean.Keys {
			wire.Keys[i] = keyOutWire(k)
		}
	}
	if len(clean.Rules) > 0 {
		wire.Rules = make([]ruleOutWire, len(clean.Rules))
		for i, r := range clean.Rules {
			cw := encodeConditionWire(r.When)
			wire.Rules[i] = ruleOutWire{
				ID:          r.ID,
				Description: r.Description,
				When:        cw,
				Values:      r.Values,
			}
		}
	}
	if len(clean.Experiments) > 0 {
		wire.Experiments = make([]experimentOutWire, len(clean.Experiments))
		for i, exp := range clean.Experiments {
			var cw *conditionWire
			if exp.When != nil {
				cw = encodeConditionWire(*exp.When)
			}
			var startStr, endStr string
			if !exp.Start.IsZero() {
				startStr = exp.Start.Round(0).Format(time.RFC3339Nano)
			}
			if !exp.End.IsZero() {
				endStr = exp.End.Round(0).Format(time.RFC3339Nano)
			}
			wire.Experiments[i] = experimentOutWire{
				ID:          exp.ID,
				Description: exp.Description,
				Salt:        exp.Salt,
				When:        cw,
				Start:       startStr,
				End:         endStr,
				Event:       exp.Event,
				Variants:    exp.Variants,
			}
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(wire); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("remoteconfig: marshal: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("remoteconfig: marshal: %w", err)
	}
	return buf.Bytes(), nil
}

func encodeConditionWire(c Condition) *conditionWire {
	cw := &conditionWire{
		Platforms:     c.Platforms,
		MinAppVersion: c.MinAppVersion,
		MaxAppVersion: c.MaxAppVersion,
		Locales:       c.Locales,
		Countries:     c.Countries,
		Properties:    c.Properties,
		Percentage:    c.Percentage,
	}
	if c.MinAccountAge > 0 {
		cw.MinAccountAge = c.MinAccountAge.String()
	}
	if c.MaxAccountAge > 0 {
		cw.MaxAccountAge = c.MaxAccountAge.String()
	}
	if len(cw.Platforms) == 0 && cw.MinAppVersion == "" && cw.MaxAppVersion == "" &&
		len(cw.Locales) == 0 && len(cw.Countries) == 0 &&
		cw.MinAccountAge == "" && cw.MaxAccountAge == "" &&
		len(cw.Properties) == 0 && cw.Percentage == nil {
		return nil
	}
	return cw
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *Document) Clone() *Document {
	if d == nil {
		return nil
	}
	cp := &Document{
		Version:   d.Version,
		Serial:    d.Serial,
		Signature: d.Signature,
	}
	if d.MinAppVersion != nil {
		m := *d.MinAppVersion
		if len(d.MinAppVersion.Platforms) > 0 {
			m.Platforms = append([]PlatformMinVersion(nil), d.MinAppVersion.Platforms...)
		}
		cp.MinAppVersion = &m
	}
	if len(d.Keys) > 0 {
		cp.Keys = append([]Key(nil), d.Keys...)
	}
	if len(d.Rules) > 0 {
		cp.Rules = make([]Rule, len(d.Rules))
		for i, r := range d.Rules {
			cp.Rules[i] = Rule{
				ID:          r.ID,
				Description: r.Description,
				When:        cloneCondition(r.When),
				Values:      cloneAnyMap(r.Values),
			}
		}
	}
	if len(d.Experiments) > 0 {
		cp.Experiments = make([]Experiment, len(d.Experiments))
		for i, exp := range d.Experiments {
			e := Experiment{
				ID:          exp.ID,
				Description: exp.Description,
				Salt:        exp.Salt,
				Start:       exp.Start,
				End:         exp.End,
				Event:       exp.Event,
			}
			if exp.When != nil {
				c := cloneCondition(*exp.When)
				e.When = &c
			}
			if len(exp.Variants) > 0 {
				e.Variants = make([]Variant, len(exp.Variants))
				for j, v := range exp.Variants {
					e.Variants[j] = Variant{
						ID:     v.ID,
						Weight: v.Weight,
						Values: cloneAnyMap(v.Values),
					}
				}
			}
			cp.Experiments[i] = e
		}
	}
	return cp
}

func cloneCondition(c Condition) Condition {
	out := c
	if len(c.Platforms) > 0 {
		out.Platforms = append([]string(nil), c.Platforms...)
	}
	if len(c.Locales) > 0 {
		out.Locales = append([]string(nil), c.Locales...)
	}
	if len(c.Countries) > 0 {
		out.Countries = append([]string(nil), c.Countries...)
	}
	if len(c.Properties) > 0 {
		out.Properties = make([]PropertyCondition, len(c.Properties))
		for i, p := range c.Properties {
			pc := p
			if list, ok := p.Value.([]any); ok {
				pc.Value = append([]any(nil), list...)
			}
			out.Properties[i] = pc
		}
	}
	if c.Percentage != nil {
		pb := *c.Percentage
		out.Percentage = &pb
	}
	return out
}

func cloneAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
