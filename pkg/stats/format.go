package stats

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"go.yaml.in/yaml/v3"
)

const fixStats = "write the stats file as version: 2 YAML with valid stats and effects"

const (
	// MinVersion is the oldest stats file schema version this package reads and writes.
	MinVersion = 1
	// CurrentVersion is the newest stats file schema version this package reads and writes.
	// Version 2 adds full gameplay effect runtime rules: instant/timed/infinite kinds, periodic ticks
	// with tickOnApply, stacking policies, tag queries for require/ongoing/immuneTo, effect tags, and chance.
	CurrentVersion = 2
)

// Op is how a modifier changes a stat. Its YAML form is the constant's string.
type Op string

const (
	// OpAdd adds the modifier's value to the stat's base, before any multiplication.
	OpAdd Op = "add"
	// OpMul multiplies the stat by the modifier's value after all additions; several multiply together.
	OpMul Op = "mul"
	// OpOverride replaces the computed value with the modifier's value, ignoring every add and mul; among several, the highest Priority wins and the latest added breaks ties.
	OpOverride Op = "override"
)

// Valid reports whether o is OpAdd, OpMul or OpOverride.
func (o Op) Valid() bool {
	return o == OpAdd || o == OpMul || o == OpOverride
}

// EffectKind is an effect's duration policy.
type EffectKind string

const (
	// EffectInstant applies its modifiers once directly to stat base values and does not stay on the sheet.
	EffectInstant EffectKind = "instant"
	// EffectTimed stays on the sheet for Steps fixed steps, applying modifiers (or periodic base changes) and granting tags while active.
	EffectTimed EffectKind = "timed"
	// EffectInfinite stays on the sheet until explicitly removed, applying modifiers (or periodic base changes) and granting tags while active.
	EffectInfinite EffectKind = "infinite"
)

// Valid reports whether k is EffectInstant, EffectTimed or EffectInfinite.
func (k EffectKind) Valid() bool {
	return k == EffectInstant || k == EffectTimed || k == EffectInfinite
}

// StackBy says whether stacks of an effect are grouped per target or per source.
type StackBy string

const (
	// StackByTarget merges applications of the same effect name on a sheet regardless of source.
	StackByTarget StackBy = "target"
	// StackBySource keeps an independent stack count per (effect name, source) pair on a sheet.
	StackBySource StackBy = "source"
)

// Valid reports whether b is StackByTarget or StackBySource.
func (b StackBy) Valid() bool {
	return b == StackByTarget || b == StackBySource
}

// StackReapply says how reapplying a stacked effect handles duration or instance creation.
type StackReapply string

const (
	// ReapplyRefresh resets the active effect's remaining duration to a full Steps count.
	ReapplyRefresh StackReapply = "refresh"
	// ReapplyExtend adds Steps to the active effect's remaining duration.
	ReapplyExtend StackReapply = "extend"
	// ReapplyKeep leaves the active effect's remaining duration unchanged.
	ReapplyKeep StackReapply = "keep"
	// ReapplySeparate creates a separate independent instance up to Stacking.Limit instead of merging stacks.
	ReapplySeparate StackReapply = "separate"
)

// Valid reports whether r is a known reapply policy.
func (r StackReapply) Valid() bool {
	return r == ReapplyRefresh || r == ReapplyExtend || r == ReapplyKeep || r == ReapplySeparate
}

// StackAtLimit says what happens when applying an effect that has already reached Stacking.Limit.
type StackAtLimit string

const (
	// AtLimitRefuse refuses the application with EventEffectRefused (RefuseStackLimit).
	AtLimitRefuse StackAtLimit = "refuse"
	// AtLimitReapply keeps the stack or instance count at Limit, applies the OnReapply duration rule (refreshing the instance with the least remaining steps in ReapplySeparate mode), and emits EventEffectRefreshed.
	AtLimitReapply StackAtLimit = "reapply"
)

// Valid reports whether a is AtLimitRefuse or AtLimitReapply.
func (a StackAtLimit) Valid() bool {
	return a == AtLimitRefuse || a == AtLimitReapply
}

// StackPeriod says how reapplying a periodic effect affects its period countdown.
type StackPeriod string

const (
	// PeriodKeep keeps the active effect's current countdown to the next tick unchanged.
	PeriodKeep StackPeriod = "keep"
	// PeriodReset resets the countdown to a full Period steps.
	PeriodReset StackPeriod = "reset"
)

// Valid reports whether p is PeriodKeep or PeriodReset.
func (p StackPeriod) Valid() bool {
	return p == PeriodKeep || p == PeriodReset
}

// StackExpire says what happens when a timed stacked effect's duration reaches zero.
type StackExpire string

const (
	// ExpireAll removes all stacks and expires the effect at once.
	ExpireAll StackExpire = "all"
	// ExpireOne removes one stack and resets the remaining duration to Steps, removing the effect when the last stack expires.
	ExpireOne StackExpire = "one"
)

// Valid reports whether e is ExpireAll or ExpireOne.
func (e StackExpire) Valid() bool {
	return e == ExpireAll || e == ExpireOne
}

// Stacking configures how repeated applications of an effect combine on a Sheet.
type Stacking struct {
	// Limit is the maximum number of stacks (or separate instances for ReapplySeparate). Must be >= 1.
	Limit int `json:"limit" yaml:"limit" schema:"required"`
	// By groups stacks by target (default) or by source.
	By StackBy `json:"by,omitempty" yaml:"by,omitempty"`
	// OnReapply controls duration handling or separate instances on reapply: refresh (default), extend, keep or separate.
	OnReapply StackReapply `json:"onReapply,omitempty" yaml:"onReapply,omitempty"`
	// AtLimit controls what happens when applying an effect that has already reached Limit: refuse (default) or reapply.
	AtLimit StackAtLimit `json:"atLimit,omitempty" yaml:"atLimit,omitempty"`
	// Period controls a periodic effect's period timer on merged reapply: keep (default) or reset.
	Period StackPeriod `json:"period,omitempty" yaml:"period,omitempty"`
	// OnExpire controls expiry of a timed stacked effect: all (default) or one.
	OnExpire StackExpire `json:"onExpire,omitempty" yaml:"onExpire,omitempty"`
}

// EffectiveBy returns By, or StackByTarget when empty.
func (s *Stacking) EffectiveBy() StackBy {
	if s == nil || s.By == "" {
		return StackByTarget
	}
	return s.By
}

// EffectiveOnReapply returns OnReapply, or ReapplyRefresh when empty.
func (s *Stacking) EffectiveOnReapply() StackReapply {
	if s == nil || s.OnReapply == "" {
		return ReapplyRefresh
	}
	return s.OnReapply
}

// EffectiveAtLimit returns AtLimit, or AtLimitRefuse when empty.
func (s *Stacking) EffectiveAtLimit() StackAtLimit {
	if s == nil || s.AtLimit == "" {
		return AtLimitRefuse
	}
	return s.AtLimit
}

// EffectivePeriod returns Period, or PeriodKeep when empty.
func (s *Stacking) EffectivePeriod() StackPeriod {
	if s == nil || s.Period == "" {
		return PeriodKeep
	}
	return s.Period
}

// EffectiveOnExpire returns OnExpire, or ExpireAll when empty.
func (s *Stacking) EffectiveOnExpire() StackExpire {
	if s == nil || s.OnExpire == "" {
		return ExpireAll
	}
	return s.OnExpire
}

func cloneStacking(s *Stacking) *Stacking {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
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

func isEmptyQuery(q *tags.QueryDoc) bool {
	return q == nil || (len(q.All) == 0 && len(q.Any) == 0 && len(q.None) == 0)
}

// Def defines one stat: its name, base value and optional bounds.
type Def struct {
	// Name identifies the stat within a sheet; it must be non-empty and unique.
	Name string `json:"name" yaml:"name" schema:"required"`
	// Base is the stat's value before modifiers.
	Base float64 `json:"base" yaml:"base" schema:"required"`
	// Min, when set, is the lowest value the stat takes after modifiers.
	Min *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	// Max, when set, is the highest value the stat takes after modifiers; it must not be below Min.
	Max *float64 `json:"max,omitempty" yaml:"max,omitempty"`
}

// Modifier changes one stat.
type Modifier struct {
	// Stat names the stat the modifier changes.
	Stat string `json:"stat" yaml:"stat" schema:"required"`
	// Op is how the modifier changes it.
	Op Op `json:"op" yaml:"op" schema:"required"`
	// Value is the amount added, the factor multiplied by, or the value an override sets; it must be finite.
	Value float64 `json:"value" yaml:"value" schema:"required"`
	// Priority orders override modifiers on the same stat: the highest wins. Add and mul modifiers ignore it.
	Priority int `json:"priority,omitempty" yaml:"priority,omitempty"`
}

// Effect is a named gameplay effect applied from one source, such as instant damage,
// an item's bonuses, a stacking buff, a periodic poison, or an immunity ward.
type Effect struct {
	// Name identifies the effect within a file; it must be non-empty and unique.
	Name string `json:"name" yaml:"name" schema:"required"`
	// Kind is instant, timed or infinite. When empty, Steps > 0 behaves as timed and Steps == 0 as infinite.
	Kind EffectKind `json:"kind,omitempty" yaml:"kind,omitempty"`
	// Steps is how many fixed steps a timed effect lasts; 0 for instant and infinite effects.
	Steps int `json:"steps,omitempty" yaml:"steps,omitempty"`
	// Period is the interval in fixed steps between periodic ticks. When > 0, each tick applies Modifiers to stat base values.
	Period int `json:"period,omitempty" yaml:"period,omitempty"`
	// TickOnApply, when true on a periodic effect, runs one tick immediately on application (if not initially suppressed).
	TickOnApply bool `json:"tickOnApply,omitempty" yaml:"tickOnApply,omitempty"`
	// Chance, when set (in [0, 1]), is the probability the effect applies, drawn from Sheet.Random after immunity, require and stacking checks pass.
	Chance *float64 `json:"chance,omitempty" yaml:"chance,omitempty"`
	// Cue (version 2) names a gameplay cue tag (such as "cue.status.burning") fired while this effect is active or when it triggers.
	Cue string `json:"cue,omitempty" yaml:"cue,omitempty"`
	// Tags identify the effect itself (for example for immunity matching on instant effects and cue dispatch).
	Tags []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	// GrantTags are gameplay tags granted to the target Sheet while the effect is active and not suppressed.
	GrantTags []string `json:"grantTags,omitempty" yaml:"grantTags,omitempty"`
	// Require is a tag query checked once against the target Sheet on application; if false, the effect is refused.
	Require *tags.QueryDoc `json:"require,omitempty" yaml:"require,omitempty"`
	// Ongoing is a tag query evaluated every step; while false, the effect stays on the sheet and counts down its duration, but its modifiers, granted tags, immunity and period ticks are suppressed.
	Ongoing *tags.QueryDoc `json:"ongoing,omitempty" yaml:"ongoing,omitempty"`
	// ImmuneTo is a tag query matched against incoming effects' Tags and GrantTags while this effect is active and not suppressed.
	ImmuneTo *tags.QueryDoc `json:"immuneTo,omitempty" yaml:"immuneTo,omitempty"`
	// Stacking configures stack limits, grouping (by target or source), reapply duration/period handling, and expiry behavior.
	Stacking *Stacking `json:"stacking,omitempty" yaml:"stacking,omitempty"`
	// Modifiers are the effect's stat changes, applied in order.
	Modifiers []Modifier `json:"modifiers,omitempty" yaml:"modifiers,omitempty"`
}

// EffectiveKind returns Kind, or EffectTimed when Kind is empty and Steps > 0, or EffectInfinite otherwise.
func (e Effect) EffectiveKind() EffectKind {
	if e.Kind != "" {
		return e.Kind
	}
	if e.Steps > 0 {
		return EffectTimed
	}
	return EffectInfinite
}

// Clone returns a deep copy of e so caller mutations do not affect an active sheet.
func (e Effect) Clone() Effect {
	cp := e
	if e.Chance != nil {
		v := *e.Chance
		cp.Chance = &v
	}
	if len(e.Tags) > 0 {
		cp.Tags = append([]string(nil), e.Tags...)
	} else {
		cp.Tags = nil
	}
	if len(e.GrantTags) > 0 {
		cp.GrantTags = append([]string(nil), e.GrantTags...)
	} else {
		cp.GrantTags = nil
	}
	cp.Require = cloneQueryDoc(e.Require)
	cp.Ongoing = cloneQueryDoc(e.Ongoing)
	cp.ImmuneTo = cloneQueryDoc(e.ImmuneTo)
	cp.Stacking = cloneStacking(e.Stacking)
	if len(e.Modifiers) > 0 {
		cp.Modifiers = append([]Modifier(nil), e.Modifiers...)
	} else {
		cp.Modifiers = nil
	}
	return cp
}

// File is the root of a versioned YAML stats file: stat definitions and the effects that modify them.
type File struct {
	// Version is the schema version, from MinVersion (1) to CurrentVersion (2).
	Version int `yaml:"version" schema:"required"`
	// Stats are the stat definitions, in the order a sheet built from the file reports changes.
	Stats []Def `yaml:"stats" schema:"required"`
	// Effects are named gameplay effects on those stats.
	Effects []Effect `yaml:"effects,omitempty"`
}

// v1File and v1Effect preserve byte-for-byte lossless round trips for version 1 stats files,
// where immuneTo was a flat string list and v2 gameplay effect fields did not exist.
type v1File struct {
	Version int        `yaml:"version" schema:"required"`
	Stats   []Def      `yaml:"stats" schema:"required"`
	Effects []v1Effect `yaml:"effects,omitempty"`
}

// v1Effect is the version 1 shape of an Effect: a named group of modifiers with a flat immuneTo tag list and none of the version 2 gameplay fields.
type v1Effect struct {
	// Name identifies the effect within a file; it must be non-empty and unique.
	Name string `yaml:"name" schema:"required"`
	// Kind is instant, timed or infinite; empty means timed when Steps > 0 and infinite otherwise.
	Kind EffectKind `yaml:"kind,omitempty"`
	// Period is the interval in fixed steps between periodic ticks.
	Period int `yaml:"period,omitempty"`
	// GrantTags are gameplay tags granted to the target Sheet while the effect is active.
	GrantTags []string `yaml:"grantTags,omitempty"`
	// ImmuneTo lists the tags an effect refuses while active.
	ImmuneTo []string `yaml:"immuneTo,omitempty"`
	// Steps is how many fixed steps a timed effect lasts.
	Steps int `yaml:"steps,omitempty"`
	// Modifiers are the effect's stat changes, applied in order.
	Modifiers []Modifier `yaml:"modifiers" schema:"required"`
}

// Effect returns the effect with the given name.
func (f *File) Effect(name string) (Effect, bool) {
	if f == nil {
		return Effect{}, false
	}
	for _, e := range f.Effects {
		if e.Name == name {
			return e.Clone(), true
		}
	}
	return Effect{}, false
}

// NewSheet returns a sheet holding the file's stats at their base values, with no modifiers.
func (f *File) NewSheet() (*Sheet, error) {
	if f == nil {
		return nil, errors.New("stats: nil file")
	}
	return NewSheet(f.Stats...)
}

// Parse decodes a YAML stats file (version 1 or 2) and validates it. Unknown fields and trailing YAML documents are refused.
func Parse(data []byte) (*File, error) {
	f, err := parseFile(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixStats)
	}
	return f, nil
}

func peekVersion(data []byte) (int, bool, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return 0, false, fmt.Errorf("stats: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return 0, false, loaderr.Errorf("", "keep one YAML document in the stats file; remove the trailing --- document", "stats: unexpected trailing YAML document")
		}
		return 0, false, fmt.Errorf("stats: decode: %w", err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return 0, false, nil
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode {
		return 0, false, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Kind == yaml.ScalarNode && m.Content[i].Value == "version" {
			vNode := m.Content[i+1]
			if vNode.Kind == yaml.ScalarNode {
				v, err := strconv.Atoi(vNode.Value)
				if err != nil {
					return 0, true, loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "stats: version %q is not an integer", vNode.Value)
				}
				return v, true, nil
			}
			return 0, true, loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "stats: version must be an integer")
		}
	}
	return 0, false, nil
}

func parseFile(data []byte) (*File, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixStats, "stats: empty stats file")
	}
	ver, hasVer, err := peekVersion(data)
	if err != nil {
		return nil, err
	}
	if !hasVer || ver < MinVersion || ver > CurrentVersion {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "stats: unsupported version %d (want %d..%d)", ver, MinVersion, CurrentVersion)
	}

	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if ver == MinVersion {
		var v1 v1File
		if err := dec.Decode(&v1); err != nil {
			return nil, fmt.Errorf("stats: decode: %w", err)
		}
		f = v1.toFile()
	} else {
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("stats: decode: %w", err)
		}
	}
	if err := Validate(&f); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&f)
	return &f, nil
}

func (v1 *v1File) toFile() File {
	f := File{
		Version: v1.Version,
		Stats:   v1.Stats,
	}
	if len(v1.Effects) > 0 {
		f.Effects = make([]Effect, len(v1.Effects))
		for i, e := range v1.Effects {
			var imm *tags.QueryDoc
			if len(e.ImmuneTo) > 0 {
				terms := make([]tags.QueryTerm, len(e.ImmuneTo))
				for j, t := range e.ImmuneTo {
					terms[j] = tags.TagTerm(t)
				}
				imm = &tags.QueryDoc{Any: terms}
			}
			f.Effects[i] = Effect{
				Name:      e.Name,
				Kind:      e.Kind,
				Period:    e.Period,
				GrantTags: e.GrantTags,
				ImmuneTo:  imm,
				Steps:     e.Steps,
				Modifiers: e.Modifiers,
			}
		}
	}
	return f
}

func toV1File(f *File) v1File {
	v1 := v1File{
		Version: f.Version,
		Stats:   f.Stats,
	}
	if len(f.Effects) > 0 {
		v1.Effects = make([]v1Effect, len(f.Effects))
		for i, e := range f.Effects {
			var imm []string
			if e.ImmuneTo != nil && len(e.ImmuneTo.Any) > 0 {
				imm = make([]string, len(e.ImmuneTo.Any))
				for j, term := range e.ImmuneTo.Any {
					imm[j] = term.Tag
				}
			}
			v1.Effects[i] = v1Effect{
				Name:      e.Name,
				Kind:      e.Kind,
				Period:    e.Period,
				GrantTags: e.GrantTags,
				ImmuneTo:  imm,
				Steps:     e.Steps,
				Modifiers: e.Modifiers,
			}
		}
	}
	return v1
}

// Encode validates f and writes it as deterministic YAML, SchemaComment for its version on the first line, with 2-space indentation: fields in declaration order and lists in their given order, so Parse then Encode reproduces an encoded file byte for byte.
func Encode(f *File) ([]byte, error) {
	if err := Validate(f); err != nil {
		return nil, err
	}
	cleaned := yamlzero.Clean(f)
	var buf bytes.Buffer
	buf.WriteString(SchemaComment(cleaned.Version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	var target any = cleaned
	if cleaned.Version == MinVersion {
		v1 := toV1File(cleaned)
		target = &v1
	}
	if err := enc.Encode(target); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("stats: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("stats: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks f against its schema version (MinVersion..CurrentVersion): the version, unique non-empty names, finite numbers, Min not above Max, valid effect kinds, periods, stacking policies, tag queries, chances, known ops, and modifiers that name defined stats.
func Validate(f *File) error {
	if f == nil {
		return loaderr.Errorf("", fixStats, "stats: nil file")
	}
	if f.Version < MinVersion || f.Version > CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "stats: unsupported version %d (want %d..%d)", f.Version, MinVersion, CurrentVersion)
	}
	defined := make(map[string]bool, len(f.Stats))
	for i, d := range f.Stats {
		if err := validateDefAt(loaderr.Path("stats", i), d); err != nil {
			return err
		}
		if defined[d.Name] {
			return loaderr.Errorf(loaderr.Path("stats", i, "name"), "give each stat a unique name", "stats: stats[%d]: %w %q", i, ErrDuplicateStat, d.Name)
		}
		defined[d.Name] = true
	}
	effects := make(map[string]bool, len(f.Effects))
	for i, e := range f.Effects {
		ePath := loaderr.Path("effects", i)
		where := fmt.Sprintf("stats: effects[%d]", i)
		if e.Name == "" {
			return loaderr.Errorf(loaderr.Join(ePath, "name"), "give the effect a non-empty name", "%s: empty name", where)
		}
		if effects[e.Name] {
			return loaderr.Errorf(loaderr.Join(ePath, "name"), "give each effect a unique name", "%s: duplicate effect %q", where, e.Name)
		}
		effects[e.Name] = true
		if err := validateEffectAt(ePath, where, f.Version, e, defined); err != nil {
			return err
		}
	}
	return nil
}

func validateEffectAt(ePath, where string, version int, e Effect, defined map[string]bool) error {
	if e.Kind != "" && !e.Kind.Valid() {
		return loaderr.Errorf(loaderr.Join(ePath, "kind"), "choose instant, timed or infinite", "%s (%s): unknown kind %q", where, e.Name, e.Kind)
	}
	if e.Period < 0 {
		return loaderr.Errorf(loaderr.Join(ePath, "period"), "set a non-negative fixed-step period", "%s (%s): negative period", where, e.Name)
	}
	if e.Steps < 0 {
		return loaderr.Errorf(loaderr.Join(ePath, "steps"), "set steps to a non-negative integer, or omit it for permanent", "%s (%s): %w %d", where, e.Name, ErrInvalidSteps, e.Steps)
	}
	switch {
	case e.Kind == EffectTimed && e.Steps == 0:
		return loaderr.Errorf(loaderr.Join(ePath, "steps"), "give a timed effect a positive steps count, or make it infinite", "%s (%s): timed effect without steps", where, e.Name)
	case (e.Kind == EffectInfinite || e.Kind == EffectInstant) && e.Steps > 0:
		return loaderr.Errorf(loaderr.Join(ePath, "steps"), "remove steps, or make the effect timed", "%s (%s): %s effect with steps %d", where, e.Name, e.Kind, e.Steps)
	case e.Kind == EffectInstant && e.Period > 0:
		return loaderr.Errorf(loaderr.Join(ePath, "period"), "remove period, or make the effect timed or infinite", "%s (%s): instant effect with a period", where, e.Name)
	}

	if version == MinVersion {
		if e.TickOnApply {
			return loaderr.Errorf(loaderr.Join(ePath, "tickOnApply"), "set version to 2 to use tickOnApply, or remove it", "%s (%s): version 1 does not support tickOnApply", where, e.Name)
		}
		if e.Chance != nil {
			return loaderr.Errorf(loaderr.Join(ePath, "chance"), "set version to 2 to use chance, or remove it", "%s (%s): version 1 does not support chance", where, e.Name)
		}
		if e.Cue != "" {
			return loaderr.Errorf(loaderr.Join(ePath, "cue"), "set version to 2 to use cue, or remove it", "%s (%s): version 1 does not support cue", where, e.Name)
		}
		if len(e.Tags) > 0 {
			return loaderr.Errorf(loaderr.Join(ePath, "tags"), "set version to 2 to use tags, or remove it", "%s (%s): version 1 does not support tags", where, e.Name)
		}
		if e.Require != nil {
			return loaderr.Errorf(loaderr.Join(ePath, "require"), "set version to 2 to use require, or remove it", "%s (%s): version 1 does not support require", where, e.Name)
		}
		if e.Ongoing != nil {
			return loaderr.Errorf(loaderr.Join(ePath, "ongoing"), "set version to 2 to use ongoing, or remove it", "%s (%s): version 1 does not support ongoing", where, e.Name)
		}
		if e.Stacking != nil {
			return loaderr.Errorf(loaderr.Join(ePath, "stacking"), "set version to 2 to use stacking, or remove it", "%s (%s): version 1 does not support stacking", where, e.Name)
		}
		seenGrant := map[string]bool{}
		for k, tag := range e.GrantTags {
			if tag == "" || seenGrant[tag] {
				return loaderr.Errorf(loaderr.Join(ePath, "grantTags", k), "list each tag once, as a non-empty name", "%s (%s): empty or duplicate tag %q in grantTags", where, e.Name, tag)
			}
			seenGrant[tag] = true
		}
		if e.ImmuneTo != nil {
			if len(e.ImmuneTo.All) > 0 || len(e.ImmuneTo.None) > 0 || len(e.ImmuneTo.Any) == 0 {
				return loaderr.Errorf(loaderr.Join(ePath, "immuneTo"), "set version to 2 to use immuneTo tag queries, or list tag names", "%s (%s): version 1 immuneTo only supports a list of tag names", where, e.Name)
			}
			seenImm := map[string]bool{}
			for k, term := range e.ImmuneTo.Any {
				if term.Query != nil || term.Tag == "" || seenImm[term.Tag] {
					return loaderr.Errorf(loaderr.Join(ePath, "immuneTo", k), "list each tag once, as a non-empty name", "%s (%s): empty or duplicate tag %q in immuneTo", where, e.Name, term.Tag)
				}
				seenImm[term.Tag] = true
			}
		}
		if len(e.Modifiers) == 0 {
			return loaderr.Errorf(loaderr.Join(ePath, "modifiers"), "add at least one modifier to the effect", "%s (%s): no modifiers", where, e.Name)
		}
	} else {
		// Version 2 validation.
		if e.TickOnApply && e.Period == 0 {
			return loaderr.Errorf(loaderr.Join(ePath, "tickOnApply"), "set a positive period alongside tickOnApply, or remove tickOnApply", "%s (%s): tickOnApply requires period > 0", where, e.Name)
		}
		if e.Chance != nil {
			c := *e.Chance
			if !finite(c) || c < 0 || c > 1 {
				return loaderr.Errorf(loaderr.Join(ePath, "chance"), "set chance to a finite number between 0 and 1", "%s (%s): chance %v is outside 0..1", where, e.Name, c)
			}
		}
		if e.Cue != "" && !tags.ValidName(e.Cue) {
			return loaderr.Errorf(loaderr.Join(ePath, "cue"), "set cue to a valid dotted gameplay tag name such as cue.status.burning", "%s (%s): invalid cue tag %q", where, e.Name, e.Cue)
		}
		for _, list := range []struct {
			field string
			list  []string
		}{{"tags", e.Tags}, {"grantTags", e.GrantTags}} {
			seen := map[string]bool{}
			for k, tag := range list.list {
				if !tags.ValidName(tag) || seen[tag] {
					return loaderr.Errorf(loaderr.Join(ePath, list.field, k), "list each tag once as a valid dotted tag name", "%s (%s): invalid or duplicate tag %q in %s", where, e.Name, tag, list.field)
				}
				seen[tag] = true
			}
		}
		if e.EffectiveKind() == EffectInstant {
			if len(e.GrantTags) > 0 {
				return loaderr.Errorf(loaderr.Join(ePath, "grantTags"), "use tags on instant effects, or make the effect timed or infinite", "%s (%s): instant effect cannot grant persistent tags", where, e.Name)
			}
			if e.Ongoing != nil {
				return loaderr.Errorf(loaderr.Join(ePath, "ongoing"), "remove ongoing from an instant effect, or use require", "%s (%s): instant effect cannot have ongoing query", where, e.Name)
			}
			if e.ImmuneTo != nil {
				return loaderr.Errorf(loaderr.Join(ePath, "immuneTo"), "remove immuneTo from an instant effect, or make it timed or infinite", "%s (%s): instant effect cannot grant immunity", where, e.Name)
			}
			if e.Stacking != nil {
				return loaderr.Errorf(loaderr.Join(ePath, "stacking"), "remove stacking from an instant effect, or make it timed or infinite", "%s (%s): instant effect cannot stack", where, e.Name)
			}
		}
		for _, qf := range []struct {
			field string
			doc   *tags.QueryDoc
		}{{"require", e.Require}, {"ongoing", e.Ongoing}, {"immuneTo", e.ImmuneTo}} {
			if qf.doc == nil {
				continue
			}
			if isEmptyQuery(qf.doc) {
				return loaderr.Errorf(loaderr.Join(ePath, qf.field), "add at least one all, any or none term, or omit the query", "%s (%s): empty %s query", where, e.Name, qf.field)
			}
			if err := qf.doc.Validate(); err != nil {
				return loaderr.Errorf(loaderr.Join(ePath, qf.field), "write a valid {all, any, none} tag query", "%s (%s): %s: %w", where, e.Name, qf.field, err)
			}
		}
		if e.Stacking != nil {
			sPath := loaderr.Join(ePath, "stacking")
			if e.Stacking.Limit < 1 {
				return loaderr.Errorf(loaderr.Join(sPath, "limit"), "set stacking.limit to at least 1", "%s (%s): stacking limit %d must be >= 1", where, e.Name, e.Stacking.Limit)
			}
			if e.Stacking.By != "" && !e.Stacking.By.Valid() {
				return loaderr.Errorf(loaderr.Join(sPath, "by"), "choose target or source", "%s (%s): unknown stacking.by %q", where, e.Name, e.Stacking.By)
			}
			if e.Stacking.OnReapply != "" && !e.Stacking.OnReapply.Valid() {
				return loaderr.Errorf(loaderr.Join(sPath, "onReapply"), "choose refresh, extend, keep or separate", "%s (%s): unknown stacking.onReapply %q", where, e.Name, e.Stacking.OnReapply)
			}
			if e.Stacking.AtLimit != "" && !e.Stacking.AtLimit.Valid() {
				return loaderr.Errorf(loaderr.Join(sPath, "atLimit"), "choose refuse or reapply", "%s (%s): unknown stacking.atLimit %q", where, e.Name, e.Stacking.AtLimit)
			}
			if e.Stacking.Period != "" {
				if !e.Stacking.Period.Valid() {
					return loaderr.Errorf(loaderr.Join(sPath, "period"), "choose keep or reset", "%s (%s): unknown stacking.period %q", where, e.Name, e.Stacking.Period)
				}
				if e.Period == 0 {
					return loaderr.Errorf(loaderr.Join(sPath, "period"), "set a positive effect period or omit stacking.period", "%s (%s): stacking.period requires period > 0", where, e.Name)
				}
			}
			if e.Stacking.OnExpire != "" {
				if !e.Stacking.OnExpire.Valid() {
					return loaderr.Errorf(loaderr.Join(sPath, "onExpire"), "choose all or one", "%s (%s): unknown stacking.onExpire %q", where, e.Name, e.Stacking.OnExpire)
				}
				if e.Stacking.OnExpire == ExpireOne && e.EffectiveKind() != EffectTimed {
					return loaderr.Errorf(loaderr.Join(sPath, "onExpire"), "use onExpire: one only on timed effects", "%s (%s): stacking.onExpire one requires a timed effect", where, e.Name)
				}
			}
		}
		if len(e.Modifiers) == 0 && len(e.GrantTags) == 0 && e.ImmuneTo == nil && e.Period == 0 && len(e.Tags) == 0 && e.Cue == "" {
			return loaderr.Errorf(loaderr.Join(ePath, "modifiers"), "add at least one modifier, grantTags, immuneTo, tags, cue or period to the effect", "%s (%s): empty effect", where, e.Name)
		}
	}

	for j, m := range e.Modifiers {
		mPath := loaderr.Join(ePath, "modifiers", j)
		if err := validateModifierAt(mPath, fmt.Sprintf("%s (%s): modifiers[%d]", where, e.Name, j), m); err != nil {
			return err
		}
		if defined != nil && !defined[m.Stat] {
			return loaderr.Errorf(loaderr.Join(mPath, "stat"), "name a stat declared under stats", "%s (%s): modifiers[%d]: %w %q", where, e.Name, j, ErrUnknownStat, m.Stat)
		}
	}
	return nil
}

func validateDefAt(base string, d Def) error {
	if d.Name == "" {
		return loaderr.Errorf(loaderr.Join(base, "name"), "give the stat a non-empty name", "stats: %s: empty name", base)
	}
	if !finite(d.Base) {
		return loaderr.Errorf(loaderr.Join(base, "base"), "set base to a finite number", "stats: %s: stat %q: base: %w: %v", base, d.Name, ErrInvalidValue, d.Base)
	}
	if d.Min != nil && !finite(*d.Min) {
		return loaderr.Errorf(loaderr.Join(base, "min"), "set min to a finite number", "stats: %s: stat %q: min: %w: %v", base, d.Name, ErrInvalidValue, *d.Min)
	}
	if d.Max != nil && !finite(*d.Max) {
		return loaderr.Errorf(loaderr.Join(base, "max"), "set max to a finite number", "stats: %s: stat %q: max: %w: %v", base, d.Name, ErrInvalidValue, *d.Max)
	}
	if d.Min != nil && d.Max != nil && *d.Min > *d.Max {
		return loaderr.Errorf(loaderr.Join(base, "max"), "set max to at least min", "stats: %s: stat %q: min %v is above max %v", base, d.Name, *d.Min, *d.Max)
	}
	return nil
}

func validateModifierAt(base, where string, m Modifier) error {
	if m.Stat == "" {
		return loaderr.Errorf(loaderr.Join(base, "stat"), "set stat to a defined stat name", "%s: empty stat", where)
	}
	if !m.Op.Valid() {
		return loaderr.Errorf(loaderr.Join(base, "op"), "set op to add, mul or override", "%s: %w %q", where, ErrInvalidOp, m.Op)
	}
	if !finite(m.Value) {
		return loaderr.Errorf(loaderr.Join(base, "value"), "set value to a finite number", "%s: %w: %v", where, ErrInvalidValue, m.Value)
	}
	return nil
}

func validateDef(d Def) error {
	if d.Name == "" {
		return errors.New("empty name")
	}
	if !finite(d.Base) {
		return fmt.Errorf("stat %q: base: %w: %v", d.Name, ErrInvalidValue, d.Base)
	}
	if d.Min != nil && !finite(*d.Min) {
		return fmt.Errorf("stat %q: min: %w: %v", d.Name, ErrInvalidValue, *d.Min)
	}
	if d.Max != nil && !finite(*d.Max) {
		return fmt.Errorf("stat %q: max: %w: %v", d.Name, ErrInvalidValue, *d.Max)
	}
	if d.Min != nil && d.Max != nil && *d.Min > *d.Max {
		return fmt.Errorf("stat %q: min %v is above max %v", d.Name, *d.Min, *d.Max)
	}
	return nil
}

func validateModifier(m Modifier) error {
	if m.Stat == "" {
		return errors.New("empty stat")
	}
	if !m.Op.Valid() {
		return fmt.Errorf("%w %q", ErrInvalidOp, m.Op)
	}
	if !finite(m.Value) {
		return fmt.Errorf("%w: %v", ErrInvalidValue, m.Value)
	}
	return nil
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Float returns a pointer to v, for Def's optional Min and Max or Effect's Chance.
func Float(v float64) *float64 { return &v }
