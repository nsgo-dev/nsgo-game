package ability

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"go.yaml.in/yaml/v3"
)

const fixAbility = "write the ability set as version: 2 YAML with valid ability definitions"

const (
	// MinVersion is the oldest ability set schema version this package reads and writes.
	MinVersion = 1
	// CurrentVersion is the newest ability set schema version this package reads and writes.
	// Version 2 replaces string conditions with tag queries (requires, blockedBy, cancels),
	// adds ability tags, and lets abilities declare stats effects applied to self or target.
	CurrentVersion = 2
)

// Limits on an ability set, checked by Validate so a crafted file cannot make a Caster allocate or loop without bound.
const (
	// MaxAbilities is the most abilities one Set holds.
	MaxAbilities = 1024
	// MaxCharges is the largest Def.Charges.
	MaxCharges = 99
	// MaxDuration is the longest cooldown, recharge, cast, channel or tick interval.
	MaxDuration = 24 * time.Hour
	// MaxNameLength is the longest ability ID, action, resource, condition or param name, in bytes.
	MaxNameLength = 64
	// MaxParams is the most entries one Def.Params map holds.
	MaxParams = 256
)

// Trigger says which input edge of an ability's action tries to activate it.
type Trigger string

const (
	// TriggerPress tries to activate the ability on the step its action is first pressed. It is the default when Def.Trigger is empty.
	TriggerPress Trigger = "press"
	// TriggerHold tries to activate the ability on every step its action is held, and cancels its cast or channel on the step the action is no longer held.
	TriggerHold Trigger = "hold"
)

// EffectTarget says which stats.Sheet an ability applies an effect to when it activates.
type EffectTarget string

const (
	// TargetSelf applies the effect to the Caster's own stats.Sheet.
	TargetSelf EffectTarget = "self"
	// TargetOther applies the effect to the target stats.Sheet passed to Caster.TryActivateOn.
	TargetOther EffectTarget = "target"
)

// Valid reports whether t is TargetSelf or TargetOther.
func (t EffectTarget) Valid() bool {
	return t == TargetSelf || t == TargetOther
}

// EffectRef names a stats.Effect that an ability applies when its cast completes.
type EffectRef struct {
	// Effect names the effect in Caster.Effects.
	Effect string `json:"effect" yaml:"effect"`
	// To is TargetSelf ("self") or TargetOther ("target").
	To EffectTarget `json:"to" yaml:"to"`
}

// Set is the root of a versioned YAML ability set: the abilities one kind of character, unit or item can use.
type Set struct {
	// Version is the schema version, from MinVersion (1) to CurrentVersion (2).
	Version int `json:"version" yaml:"version"`
	// Abilities are the set's abilities. Their order is the order a Caster advances them in, and the order it tries abilities that share an action.
	Abilities []Def `json:"abilities" yaml:"abilities"`
}

// Def defines one ability: what using it costs, how often it can be used, how long it takes, when it is allowed and what gameplay effects it applies.
//
// Durations are written as Go duration strings such as "500ms" or "1m30s". A Caster turns each into a whole number of its fixed steps, rounding up, so a duration that is not a multiple of the step still waits at least that long.
type Def struct {
	// ID uniquely names the ability within its Set. It is 1 to MaxNameLength bytes of ASCII letters, digits, '_', '-' and '.'.
	ID string `json:"id" yaml:"id"`
	// Name is an optional display name or localization key.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Action is the input action that activates the ability, as bound on an input.Actions. Empty means only code activates it, through Caster.TryActivate or TryActivateOn.
	Action string `json:"action,omitempty" yaml:"action,omitempty"`
	// Trigger is TriggerPress or TriggerHold; empty means TriggerPress. TriggerHold needs an Action.
	Trigger Trigger `json:"trigger,omitempty" yaml:"trigger,omitempty"`
	// Costs are the resources one use spends, each resource at most once. They are checked when activation starts and spent when the cast completes.
	Costs []Cost `json:"costs,omitempty" yaml:"costs,omitempty"`
	// Cooldown is the shortest time between two uses, counted from the step a use completes its cast. It applies even while charges remain.
	Cooldown time.Duration `json:"cooldown,omitempty" yaml:"cooldown,omitempty"`
	// Charges is how many uses the ability stores, 0 meaning 1. More than one charge needs a Recharge.
	Charges int `json:"charges,omitempty" yaml:"charges,omitempty"`
	// Recharge is how long one spent charge takes to come back. Spent charges come back one after another, not all at once. Zero means a use never spends a charge.
	Recharge time.Duration `json:"recharge,omitempty" yaml:"recharge,omitempty"`
	// CastTime is how long the ability casts before it takes effect. Zero takes effect on the step it is activated.
	CastTime time.Duration `json:"castTime,omitempty" yaml:"castTime,omitempty"`
	// ChannelTime is how long the ability channels after it takes effect. Zero means it does not channel.
	ChannelTime time.Duration `json:"channelTime,omitempty" yaml:"channelTime,omitempty"`
	// TickInterval is how often a channel ticks. Zero means the channel does not tick; otherwise it needs a ChannelTime and must not exceed it.
	TickInterval time.Duration `json:"tickInterval,omitempty" yaml:"tickInterval,omitempty"`
	// Conditions (version 1 only) are names that must all hold to start the ability and to keep casting or channeling it. A leading '!' means the named condition must not hold, such as "!stunned". Each condition appears at most once. Version 2 replaces Conditions with Requires and BlockedBy tag queries.
	Conditions []string `json:"conditions,omitempty" yaml:"conditions,omitempty,flow"`
	// Tags (version 2) are gameplay tags describing this ability while it is active, matched by other abilities' BlockedBy and Cancels queries.
	Tags []string `json:"tags,omitempty" yaml:"tags,omitempty,flow"`
	// Requires (version 2) is a tag query that must match the caster's tags to activate and keep casting or channeling this ability.
	Requires *tags.QueryDoc `json:"requires,omitempty" yaml:"requires,omitempty"`
	// BlockedBy (version 2) is a tag query that blocks activation (and interrupts an active cast or channel) when it matches the caster's tags (or an active ability's tags).
	BlockedBy *tags.QueryDoc `json:"blockedBy,omitempty" yaml:"blockedBy,omitempty"`
	// Cancels (version 2) is a tag query matched against another active ability's Tags; when it matches and this ability is otherwise allowed, activating this ability cancels the active one.
	Cancels *tags.QueryDoc `json:"cancels,omitempty" yaml:"cancels,omitempty"`
	// Effects (version 2) are named stats effects applied to self or target when the ability completes its cast.
	Effects []EffectRef `json:"effects,omitempty" yaml:"effects,omitempty"`
	// Cues (version 2) are gameplay cue tags (such as "cue.hit.fire") fired when this ability activates or while it casts or channels.
	Cues []string `json:"cues,omitempty" yaml:"cues,omitempty,flow"`
	// Params holds optional game-specific numeric tuning parameters (such as basePower, healAmount, scaling or threatMultiplier).
	// The package does not interpret Params, and preserves them through Parse, Validate, Encode, Clone and NewCaster in both version 1 and version 2 sets.
	// Keys must be valid names (1 to MaxNameLength bytes of ASCII letters, digits, '_', '-' and '.'), at most MaxParams entries, and values must be finite numbers.
	Params map[string]float64 `json:"params,omitempty" yaml:"params,omitempty"`
}

// Cost is one resource an ability spends.
type Cost struct {
	// Resource names the resource, such as "mana" or "stamina".
	Resource string `json:"resource" yaml:"resource"`
	// Amount is how much of Resource one use spends; it must be finite and positive.
	Amount float64 `json:"amount" yaml:"amount"`
}

// MaxChargesOrOne returns Charges, or 1 when Charges is 0.
func (d *Def) MaxChargesOrOne() int {
	if d.Charges <= 0 {
		return 1
	}
	return d.Charges
}

// EffectiveTrigger returns Trigger, or TriggerPress when Trigger is empty.
func (d *Def) EffectiveTrigger() Trigger {
	if d.Trigger == "" {
		return TriggerPress
	}
	return d.Trigger
}

// Param returns the named numeric parameter from d.Params and whether it was present.
func (d *Def) Param(name string) (float64, bool) {
	if d == nil || len(d.Params) == 0 {
		return 0, false
	}
	v, ok := d.Params[name]
	return v, ok
}

// Clone returns a deep copy of d so mutations to slices, tag queries or Params do not affect the original.
func (d Def) Clone() Def {
	cp := d
	if len(d.Costs) > 0 {
		cp.Costs = slices.Clone(d.Costs)
	} else {
		cp.Costs = nil
	}
	if len(d.Conditions) > 0 {
		cp.Conditions = slices.Clone(d.Conditions)
	} else {
		cp.Conditions = nil
	}
	if len(d.Tags) > 0 {
		cp.Tags = slices.Clone(d.Tags)
	} else {
		cp.Tags = nil
	}
	cp.Requires = cloneQueryDoc(d.Requires)
	cp.BlockedBy = cloneQueryDoc(d.BlockedBy)
	cp.Cancels = cloneQueryDoc(d.Cancels)
	if len(d.Effects) > 0 {
		cp.Effects = slices.Clone(d.Effects)
	} else {
		cp.Effects = nil
	}
	if len(d.Cues) > 0 {
		cp.Cues = slices.Clone(d.Cues)
	} else {
		cp.Cues = nil
	}
	if len(d.Params) > 0 {
		cp.Params = maps.Clone(d.Params)
	} else {
		cp.Params = nil
	}
	return cp
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *Set) Clone() *Set {
	if s == nil {
		return nil
	}
	cp := &Set{Version: s.Version}
	if s.Abilities != nil {
		cp.Abilities = make([]Def, len(s.Abilities))
		for i := range s.Abilities {
			cp.Abilities[i] = s.Abilities[i].Clone()
		}
	}
	return cp
}

// Parse decodes a YAML ability set (version 1 or 2) and validates it. Unknown fields, duplicate keys and trailing YAML documents are refused.
func Parse(data []byte) (*Set, error) {
	set, err := parseSet(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixAbility)
	}
	return set, nil
}

func parseSet(data []byte) (*Set, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixAbility, "ability: empty ability set")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var set Set
	if err := dec.Decode(&set); err != nil {
		return nil, fmt.Errorf("ability: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the ability set; remove the trailing --- document", "ability: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("ability: decode: %w", err)
	}
	if err := Validate(&set); err != nil {
		return nil, err
	}
	// Encode writes no abilities as "abilities: []" and omits empty slices, so read them that way; a Set then equals the one its own encoding parses to.
	if set.Abilities == nil {
		set.Abilities = []Def{}
	}
	for i := range set.Abilities {
		d := &set.Abilities[i]
		if len(d.Costs) == 0 {
			d.Costs = nil
		}
		if len(d.Conditions) == 0 {
			d.Conditions = nil
		}
		if len(d.Tags) == 0 {
			d.Tags = nil
		}
		if len(d.Effects) == 0 {
			d.Effects = nil
		}
		if len(d.Cues) == 0 {
			d.Cues = nil
		}
		if len(d.Params) == 0 {
			d.Params = nil
		}
	}
	yamlzero.Normalize(&set)
	return &set, nil
}

// Encode validates set and writes it as deterministic 2-space YAML: fields in a fixed order, abilities in set order, durations as Go duration strings. Parse reads the result back to an equal Set.
func Encode(set *Set) ([]byte, error) {
	if err := Validate(set); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(set)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("ability: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("ability: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks set against its schema version (MinVersion..CurrentVersion) and the package limits.
func Validate(set *Set) error {
	if set == nil {
		return loaderr.Errorf("", fixAbility, "ability: nil ability set")
	}
	if set.Version < MinVersion || set.Version > CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "ability: unsupported version %d (want %d..%d)", set.Version, MinVersion, CurrentVersion)
	}
	if len(set.Abilities) > MaxAbilities {
		return loaderr.Errorf("abilities", fmt.Sprintf("reduce abilities to at most %d entries", MaxAbilities), "ability: %d abilities, more than %d", len(set.Abilities), MaxAbilities)
	}
	ids := make(map[string]struct{}, len(set.Abilities))
	for i := range set.Abilities {
		d := &set.Abilities[i]
		if err := checkName(d.ID); err != nil {
			return loaderr.Errorf(loaderr.Path("abilities", i, "id"), "give the ability a valid id of ASCII letters, digits, '_', '-' and '.'", "ability: ability %d id: %w", i, err)
		}
		if _, dup := ids[d.ID]; dup {
			return loaderr.Errorf(loaderr.Path("abilities", i, "id"), "give each ability a unique id", "ability: duplicate ability id %q", d.ID)
		}
		ids[d.ID] = struct{}{}
		if err := validateDef(i, set.Version, d); err != nil {
			return err
		}
	}
	return nil
}

func validateDef(idx, version int, d *Def) error {
	base := loaderr.Path("abilities", idx)
	if d.Action != "" {
		if err := checkName(d.Action); err != nil {
			return loaderr.Errorf(loaderr.Join(base, "action"), "set action to ASCII letters, digits, '_', '-' and '.', or omit it", "ability: ability %q: action: %w", d.ID, err)
		}
	}
	switch d.Trigger {
	case "", TriggerPress:
	case TriggerHold:
		if d.Action == "" {
			return loaderr.Errorf(loaderr.Join(base, "trigger"), "set an action for a hold trigger, or change trigger to press", "ability: ability %q: trigger hold needs an action", d.ID)
		}
	default:
		return loaderr.Errorf(loaderr.Join(base, "trigger"), fmt.Sprintf("set trigger to %q or %q, or omit it for %q", TriggerPress, TriggerHold, TriggerPress), "ability: ability %q: trigger %q is not %q or %q", d.ID, d.Trigger, TriggerPress, TriggerHold)
	}
	resources := make(map[string]struct{}, len(d.Costs))
	for i, c := range d.Costs {
		cPath := loaderr.Join(base, "costs", i)
		if err := checkName(c.Resource); err != nil {
			return loaderr.Errorf(loaderr.Join(cPath, "resource"), "set resource to ASCII letters, digits, '_', '-' and '.'", "ability: ability %q: cost %d resource: %w", d.ID, i, err)
		}
		if _, dup := resources[c.Resource]; dup {
			return loaderr.Errorf(loaderr.Join(cPath, "resource"), "combine duplicate resource costs into one entry", "ability: ability %q: resource %q is costed twice", d.ID, c.Resource)
		}
		resources[c.Resource] = struct{}{}
		if math.IsNaN(c.Amount) || math.IsInf(c.Amount, 0) || c.Amount <= 0 {
			return loaderr.Errorf(loaderr.Join(cPath, "amount"), "set amount to a finite positive number", "ability: ability %q: cost of %q is %v, want a finite positive amount", d.ID, c.Resource, c.Amount)
		}
	}
	if d.Charges < 0 || d.Charges > MaxCharges {
		return loaderr.Errorf(loaderr.Join(base, "charges"), fmt.Sprintf("set charges to an integer in 0..%d", MaxCharges), "ability: ability %q: charges %d is outside 0..%d", d.ID, d.Charges, MaxCharges)
	}
	for _, f := range []struct {
		name string
		d    time.Duration
	}{
		{"cooldown", d.Cooldown},
		{"recharge", d.Recharge},
		{"castTime", d.CastTime},
		{"channelTime", d.ChannelTime},
		{"tickInterval", d.TickInterval},
	} {
		if f.d < 0 || f.d > MaxDuration {
			return loaderr.Errorf(loaderr.Join(base, f.name), fmt.Sprintf("set %s to a duration in 0..%v", f.name, MaxDuration), "ability: ability %q: %s %v is outside 0..%v", d.ID, f.name, f.d, MaxDuration)
		}
	}
	if d.Charges > 1 && d.Recharge == 0 {
		return loaderr.Errorf(loaderr.Join(base, "recharge"), "set a positive recharge duration when charges > 1", "ability: ability %q: %d charges need a recharge", d.ID, d.Charges)
	}
	if d.TickInterval > 0 {
		if d.ChannelTime == 0 {
			return loaderr.Errorf(loaderr.Join(base, "tickInterval"), "set channelTime alongside tickInterval, or remove tickInterval", "ability: ability %q: tickInterval needs a channelTime", d.ID)
		}
		if d.TickInterval > d.ChannelTime {
			return loaderr.Errorf(loaderr.Join(base, "tickInterval"), "set tickInterval to at most channelTime", "ability: ability %q: tickInterval %v is longer than channelTime %v", d.ID, d.TickInterval, d.ChannelTime)
		}
	}
	if len(d.Params) > MaxParams {
		return loaderr.Errorf(loaderr.Join(base, "params"), fmt.Sprintf("reduce params to at most %d entries", MaxParams), "ability: ability %q: %d params, more than %d", d.ID, len(d.Params), MaxParams)
	}
	if len(d.Params) > 0 {
		keys := make([]string, 0, len(d.Params))
		for k := range d.Params {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if err := checkName(k); err != nil {
				return loaderr.Errorf(loaderr.Join(base, "params", k), "name each param with ASCII letters, digits, '_', '-' and '.'", "ability: ability %q: param %q: %w", d.ID, k, err)
			}
			v := d.Params[k]
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return loaderr.Errorf(loaderr.Join(base, "params", k), "set param value to a finite number", "ability: ability %q: param %q is %v, want a finite number", d.ID, k, v)
			}
		}
	}

	if version == MinVersion {
		if len(d.Tags) > 0 {
			return loaderr.Errorf(loaderr.Join(base, "tags"), "set version to 2 to use tags, or remove tags", "ability: ability %q: version 1 does not support tags", d.ID)
		}
		if d.Requires != nil {
			return loaderr.Errorf(loaderr.Join(base, "requires"), "set version to 2 to use requires, or remove requires", "ability: ability %q: version 1 does not support requires", d.ID)
		}
		if d.BlockedBy != nil {
			return loaderr.Errorf(loaderr.Join(base, "blockedBy"), "set version to 2 to use blockedBy, or remove blockedBy", "ability: ability %q: version 1 does not support blockedBy", d.ID)
		}
		if d.Cancels != nil {
			return loaderr.Errorf(loaderr.Join(base, "cancels"), "set version to 2 to use cancels, or remove cancels", "ability: ability %q: version 1 does not support cancels", d.ID)
		}
		if len(d.Effects) > 0 {
			return loaderr.Errorf(loaderr.Join(base, "effects"), "set version to 2 to use effects, or remove effects", "ability: ability %q: version 1 does not support effects", d.ID)
		}
		if len(d.Cues) > 0 {
			return loaderr.Errorf(loaderr.Join(base, "cues"), "set version to 2 to use cues, or remove cues", "ability: ability %q: version 1 does not support cues", d.ID)
		}
		seen := make(map[string]struct{}, len(d.Conditions))
		for j, cond := range d.Conditions {
			name, _ := splitCondition(cond)
			if err := checkName(name); err != nil {
				return loaderr.Errorf(loaderr.Join(base, "conditions", j), "write each condition as an optional '!' followed by ASCII letters, digits, '_', '-' and '.'", "ability: ability %q: condition %q: %w", d.ID, cond, err)
			}
			if _, dup := seen[name]; dup {
				return loaderr.Errorf(loaderr.Join(base, "conditions", j), "remove the duplicate condition", "ability: ability %q: condition %q appears twice", d.ID, name)
			}
			seen[name] = struct{}{}
		}
		return nil
	}

	// Version 2 validation.
	if len(d.Conditions) > 0 {
		return loaderr.Errorf(loaderr.Join(base, "conditions"), "replace conditions with requires and blockedBy tag queries in version 2", "ability: ability %q: version 2 does not support conditions", d.ID)
	}
	seenTags := make(map[string]struct{}, len(d.Tags))
	for j, tag := range d.Tags {
		if !tags.ValidName(tag) {
			return loaderr.Errorf(loaderr.Join(base, "tags", j), "write each tag as a valid dotted gameplay tag name", "ability: ability %q: invalid tag %q", d.ID, tag)
		}
		if _, dup := seenTags[tag]; dup {
			return loaderr.Errorf(loaderr.Join(base, "tags", j), "list each tag at most once", "ability: ability %q: duplicate tag %q", d.ID, tag)
		}
		seenTags[tag] = struct{}{}
	}
	for _, qf := range []struct {
		field string
		doc   *tags.QueryDoc
	}{
		{"requires", d.Requires},
		{"blockedBy", d.BlockedBy},
		{"cancels", d.Cancels},
	} {
		if qf.doc == nil {
			continue
		}
		if len(qf.doc.All) == 0 && len(qf.doc.Any) == 0 && len(qf.doc.None) == 0 {
			return loaderr.Errorf(loaderr.Join(base, qf.field), "add at least one all, any or none term, or omit the query", "ability: ability %q: empty %s query", d.ID, qf.field)
		}
		if err := qf.doc.Validate(); err != nil {
			return loaderr.Errorf(loaderr.Join(base, qf.field), "write a valid {all, any, none} tag query", "ability: ability %q: %s: %w", d.ID, qf.field, err)
		}
	}
	for j, ref := range d.Effects {
		ePath := loaderr.Join(base, "effects", j)
		if ref.Effect == "" {
			return loaderr.Errorf(loaderr.Join(ePath, "effect"), "name the stats effect to apply", "ability: ability %q: effects[%d]: empty effect name", d.ID, j)
		}
		if !ref.To.Valid() {
			return loaderr.Errorf(loaderr.Join(ePath, "to"), fmt.Sprintf("set to to %q or %q", TargetSelf, TargetOther), "ability: ability %q: effects[%d]: unknown target %q", d.ID, j, ref.To)
		}
	}
	seenCues := make(map[string]struct{}, len(d.Cues))
	for j, cueTag := range d.Cues {
		if !tags.ValidName(cueTag) {
			return loaderr.Errorf(loaderr.Join(base, "cues", j), "write each cue as a valid dotted gameplay tag name such as cue.hit.fire", "ability: ability %q: invalid cue tag %q", d.ID, cueTag)
		}
		if _, dup := seenCues[cueTag]; dup {
			return loaderr.Errorf(loaderr.Join(base, "cues", j), "list each cue tag at most once", "ability: ability %q: duplicate cue tag %q", d.ID, cueTag)
		}
		seenCues[cueTag] = struct{}{}
	}
	return nil
}

// splitCondition returns cond's name and whether it is negated with a leading '!'.
func splitCondition(cond string) (name string, negated bool) {
	if len(cond) > 0 && cond[0] == '!' {
		return cond[1:], true
	}
	return cond, false
}

func checkName(s string) error {
	if s == "" {
		return errors.New("is empty")
	}
	if len(s) > MaxNameLength {
		return fmt.Errorf("is %d bytes, more than %d", len(s), MaxNameLength)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-', c == '.':
		default:
			return fmt.Errorf("%q has %q; use ASCII letters, digits, '_', '-' and '.'", s, c)
		}
	}
	return nil
}

func cloneQueryDoc(q *tags.QueryDoc) *tags.QueryDoc {
	if q == nil {
		return nil
	}
	cloneTerms := func(in []tags.QueryTerm) []tags.QueryTerm {
		if len(in) == 0 {
			return nil
		}
		out := make([]tags.QueryTerm, len(in))
		for i, t := range in {
			out[i] = tags.QueryTerm{Tag: t.Tag, Query: cloneQueryDoc(t.Query)}
		}
		return out
	}
	return &tags.QueryDoc{
		All:  cloneTerms(q.All),
		Any:  cloneTerms(q.Any),
		None: cloneTerms(q.None),
	}
}
