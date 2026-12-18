package battle

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"go.yaml.in/yaml/v3"
)

// StatesVersion is the schema version ParseStates reads and EncodeStates writes.
const StatesVersion = 1

// StatesSchemaURL is where the JSON Schema of version 1 battle states files is published.
const StatesSchemaURL = "https://nsgo.games/schemas/battle-states.v1.json"

// StatesSchemaComment is the optional yaml-language-server schema directive for battle states YAML files.
const StatesSchemaComment = "# yaml-language-server: $schema=" + StatesSchemaURL

const fixStates = "write the battle states file as version: 1 YAML with valid state definitions"

// Restriction constrains or overrides what a fighter afflicted by a state does on its turn.
type Restriction string

const (
	// RestrictNone imposes no action restriction.
	RestrictNone Restriction = "none"
	// RestrictCannotAct prevents the fighter from acting on its turn (emitting StateBlocked).
	RestrictCannotAct Restriction = "cannot_act"
	// RestrictAttackEnemy forces the fighter to use a basic attack against a random living opponent.
	RestrictAttackEnemy Restriction = "attack_enemy"
	// RestrictAttackAnyone forces the fighter to use a basic attack against a random living battler on either side.
	RestrictAttackAnyone Restriction = "attack_anyone"
	// RestrictAttackAlly forces the fighter to use a basic attack against a random living ally.
	RestrictAttackAlly Restriction = "attack_ally"
)

// Valid reports whether r is a known state restriction (empty means no restriction).
func (r Restriction) Valid() bool {
	switch r {
	case "", RestrictNone, RestrictCannotAct, RestrictAttackEnemy, RestrictAttackAnyone, RestrictAttackAlly:
		return true
	}
	return false
}

// StatesFile is a versioned YAML catalog of status effect definitions read by ParseStates and written by EncodeStates.
type StatesFile struct {
	// Version is the schema version; it must equal StatesVersion (1).
	Version int `yaml:"version" schema:"required"`
	// States are the defined status effects.
	States []StateDef `yaml:"states,omitempty"`
}

// StateDef defines one status effect in YAML: its action restriction, duration, stacking limit, per-turn HP/MP ticks, removal rules and stats effects.
type StateDef struct {
	// ID uniquely identifies this state within the catalog.
	ID string `yaml:"id" schema:"required"`
	// Name is the display name or localization key.
	Name string `yaml:"name,omitempty"`
	// Restriction constrains or overrides what an affected battler does on its turn.
	Restriction Restriction `yaml:"restriction,omitempty" schema:"enum=|none|cannot_act|attack_enemy|attack_anyone|attack_ally"`
	// Priority resolves which active state's restriction wins when several apply (higher wins).
	Priority int `yaml:"priority,omitempty"`
	// Turns is the default duration in turns when applied; 0 means permanent until explicitly removed.
	Turns int `yaml:"turns,omitempty" schema:"minimum=0"`
	// MaxStacks is the maximum stack count on one battler; 0 or 1 means non-stacking (reapplying refreshes duration).
	MaxStacks int `yaml:"maxStacks,omitempty" schema:"minimum=0"`
	// HPTick is the flat HP change per turn (negative deals damage, positive heals).
	HPTick int `yaml:"hpTick,omitempty"`
	// MPTick is the flat MP change per turn (negative drains MP, positive restores MP).
	MPTick int `yaml:"mpTick,omitempty"`
	// HPRatioTick is a fractional change of MaxHP per turn (in [-1, 1], negative deals damage).
	HPRatioTick float64 `yaml:"hpRatioTick,omitempty" schema:"minimum=-1,maximum=1"`
	// MPRatioTick is a fractional change of MaxMP per turn (in [-1, 1], negative drains MP).
	MPRatioTick float64 `yaml:"mpRatioTick,omitempty" schema:"minimum=-1,maximum=1"`
	// RemoveOnDamageChance is the probability in [0, 1] that taking HP damage removes this state.
	RemoveOnDamageChance float64 `yaml:"removeOnDamageChance,omitempty" schema:"minimum=0,maximum=1"`
	// RemoveAtBattleEnd removes this state when the battle finishes.
	RemoveAtBattleEnd bool `yaml:"removeAtBattleEnd,omitempty"`
	// Effect names a gameplay effect in a stats.File applied to the battler's stats.Sheet while active.
	Effect string `yaml:"effect,omitempty"`
	// Modifiers are inline stat modifiers applied to the battler's stats.Sheet while this state is active.
	Modifiers []stats.Modifier `yaml:"modifiers,omitempty"`
}

// Instance constructs a runtime State from d. When turnsOverride is provided with a positive value, it overrides d.Turns; if the resulting turn count is 0, Permanent is set so turn ticks do not expire it.
func (d StateDef) Instance(turnsOverride ...int) State {
	turns := d.Turns
	if len(turnsOverride) > 0 && turnsOverride[0] > 0 {
		turns = turnsOverride[0]
	}
	mods := make([]stats.Modifier, len(d.Modifiers))
	copy(mods, d.Modifiers)
	return State{
		ID:                   d.ID,
		Turns:                turns,
		Permanent:            turns == 0,
		Damage:               max(-d.HPTick, 0),
		CannotAct:            d.Restriction == RestrictCannotAct,
		Restriction:          d.Restriction,
		Priority:             d.Priority,
		Stacks:               1,
		MaxStacks:            d.MaxStacks,
		HPTick:               d.HPTick,
		MPTick:               d.MPTick,
		HPRatioTick:          d.HPRatioTick,
		MPRatioTick:          d.MPRatioTick,
		RemoveOnDamageChance: d.RemoveOnDamageChance,
		RemoveAtBattleEnd:    d.RemoveAtBattleEnd,
		Effect:               d.Effect,
		Modifiers:            mods,
	}
}

// State is a deterministic status effect instance on a Fighter. Turns counts remaining turns (unless Permanent is true), Damage/HPTick/MPTick apply each turn, and Restriction or CannotAct governs turn actions.
type State struct {
	ID                   string           `json:"id"`
	Turns                int              `json:"turns"`
	Damage               int              `json:"damage,omitempty"`
	CannotAct            bool             `json:"cannot_act,omitempty"`
	Permanent            bool             `json:"permanent,omitempty"`
	Restriction          Restriction      `json:"restriction,omitempty"`
	Priority             int              `json:"priority,omitempty"`
	Stacks               int              `json:"stacks,omitempty"`
	MaxStacks            int              `json:"max_stacks,omitempty"`
	HPTick               int              `json:"hp_tick,omitempty"`
	MPTick               int              `json:"mp_tick,omitempty"`
	HPRatioTick          float64          `json:"hp_ratio_tick,omitempty"`
	MPRatioTick          float64          `json:"mp_ratio_tick,omitempty"`
	RemoveOnDamageChance float64          `json:"remove_on_damage_chance,omitempty"`
	RemoveAtBattleEnd    bool             `json:"remove_at_battle_end,omitempty"`
	Effect               string           `json:"effect,omitempty"`
	Modifiers            []stats.Modifier `json:"modifiers,omitempty"`
}

func (s State) effectiveRestriction() Restriction {
	if s.Restriction != "" && s.Restriction != RestrictNone {
		return s.Restriction
	}
	if s.CannotAct {
		return RestrictCannotAct
	}
	return RestrictNone
}

func (s State) effectiveHPTick(maxHP int) int {
	delta := s.HPTick
	if delta == 0 && s.Damage > 0 {
		delta = -s.Damage
	}
	if s.HPRatioTick != 0 && maxHP > 0 {
		delta += int(math.Round(s.HPRatioTick * float64(maxHP)))
	}
	return delta * max(s.Stacks, 1)
}

func (s State) effectiveMPTick(maxMP int) int {
	delta := s.MPTick
	if s.MPRatioTick != 0 && maxMP > 0 {
		delta += int(math.Round(s.MPRatioTick * float64(maxMP)))
	}
	return delta * max(s.Stacks, 1)
}

func cloneState(s State) State {
	if len(s.Modifiers) > 0 {
		mods := make([]stats.Modifier, len(s.Modifiers))
		copy(mods, s.Modifiers)
		s.Modifiers = mods
	}
	return s
}

// StatBuff is a temporary turn-based stat modifier applied by a skill effect.
type StatBuff struct {
	Stat   string  `json:"stat"`
	Amount float64 `json:"amount,omitempty"`
	Ratio  float64 `json:"ratio,omitempty"`
	Turns  int     `json:"turns"`
}

// ParseStates decodes and validates a battle states YAML file. It refuses empty input, unknown fields, trailing documents and invalid state definitions, returning a *loaderr.Error pointing at the field and line.
func ParseStates(data []byte) (*StatesFile, error) {
	f, err := parseStates(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixStates)
	}
	return f, nil
}

func parseStates(data []byte) (*StatesFile, error) {
	var f StatesFile
	if err := decodeStrictYAML(data, &f, "states file", fixStates); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	if len(f.States) == 0 {
		f.States = nil
	}
	for i := range f.States {
		if len(f.States[i].Modifiers) == 0 {
			f.States[i].Modifiers = nil
		}
	}
	return &f, nil
}

// EncodeStates validates f and encodes it deterministically as 2-space YAML with StatesSchemaComment on its first line.
func EncodeStates(f *StatesFile) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return encodeYAMLWithHeader(StatesSchemaComment, f)
}

// Validate checks f's version and every state definition.
func (f *StatesFile) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixStates, "battle: nil states file")
	}
	if f.Version != StatesVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", StatesVersion), "battle: unsupported states version %d (want %d)", f.Version, StatesVersion)
	}
	seen := make(map[string]bool, len(f.States))
	for i, s := range f.States {
		at := loaderr.Path("states", i)
		if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.ID) != s.ID {
			return loaderr.Errorf(loaderr.Join(at, "id"), "give each state a non-empty id without surrounding spaces", "battle: states[%d] has an invalid id %q", i, s.ID)
		}
		if seen[s.ID] {
			return loaderr.Errorf(loaderr.Join(at, "id"), "give each state a unique id", "battle: duplicate state id %q", s.ID)
		}
		seen[s.ID] = true
		if !s.Restriction.Valid() {
			return loaderr.Errorf(loaderr.Join(at, "restriction"), "use none, cannot_act, attack_enemy, attack_anyone, or attack_ally", "battle: state %q has unknown restriction %q", s.ID, s.Restriction)
		}
		if s.Turns < 0 {
			return loaderr.Errorf(loaderr.Join(at, "turns"), "set turns to 0 (permanent) or more", "battle: state %q has negative turns %d", s.ID, s.Turns)
		}
		if s.MaxStacks < 0 {
			return loaderr.Errorf(loaderr.Join(at, "maxStacks"), "set maxStacks to 0 or more", "battle: state %q has negative maxStacks %d", s.ID, s.MaxStacks)
		}
		if math.IsNaN(s.HPRatioTick) || math.IsInf(s.HPRatioTick, 0) || s.HPRatioTick < -1 || s.HPRatioTick > 1 {
			return loaderr.Errorf(loaderr.Join(at, "hpRatioTick"), "set hpRatioTick between -1 and 1", "battle: state %q has invalid hpRatioTick %v", s.ID, s.HPRatioTick)
		}
		if math.IsNaN(s.MPRatioTick) || math.IsInf(s.MPRatioTick, 0) || s.MPRatioTick < -1 || s.MPRatioTick > 1 {
			return loaderr.Errorf(loaderr.Join(at, "mpRatioTick"), "set mpRatioTick between -1 and 1", "battle: state %q has invalid mpRatioTick %v", s.ID, s.MPRatioTick)
		}
		if math.IsNaN(s.RemoveOnDamageChance) || math.IsInf(s.RemoveOnDamageChance, 0) || s.RemoveOnDamageChance < 0 || s.RemoveOnDamageChance > 1 {
			return loaderr.Errorf(loaderr.Join(at, "removeOnDamageChance"), "set removeOnDamageChance between 0 and 1", "battle: state %q has invalid removeOnDamageChance %v", s.ID, s.RemoveOnDamageChance)
		}
		for j, m := range s.Modifiers {
			mat := loaderr.Join(at, "modifiers", j)
			if strings.TrimSpace(m.Stat) == "" {
				return loaderr.Errorf(loaderr.Join(mat, "stat"), "name the modified stat", "battle: state %q modifier %d has empty stat", s.ID, j)
			}
			if !m.Op.Valid() {
				return loaderr.Errorf(loaderr.Join(mat, "op"), "use add, mul, or override", "battle: state %q modifier %d has invalid op %q", s.ID, j, m.Op)
			}
			if math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
				return loaderr.Errorf(loaderr.Join(mat, "value"), "use a finite modifier value", "battle: state %q modifier %d has non-finite value", s.ID, j)
			}
		}
	}
	return nil
}

// ValidateRefs checks that every state Effect name exists in sf when sf is non-nil.
func (f *StatesFile) ValidateRefs(sf *stats.File) error {
	if f == nil || sf == nil {
		return nil
	}
	for i, s := range f.States {
		if s.Effect != "" {
			if _, ok := sf.Effect(s.Effect); !ok {
				return loaderr.Errorf(loaderr.Path("states", i, "effect"), "name an effect defined in the stats file", "battle: state %q references unknown stats effect %q", s.ID, s.Effect)
			}
		}
	}
	return nil
}

// State returns the StateDef with id, or nil if not found.
func (f *StatesFile) State(id string) *StateDef {
	if f == nil {
		return nil
	}
	for i := range f.States {
		if f.States[i].ID == id {
			return &f.States[i]
		}
	}
	return nil
}

func decodeStrictYAML(data []byte, dst any, kind, fix string) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return loaderr.Errorf("", fix, "battle: empty %s", kind)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("battle: decode: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			e := loaderr.Errorf("", "keep one YAML document in the file; remove the trailing --- document", "battle: unexpected trailing YAML document")
			e.Line, e.Column = documentStart(data, extra.Line), 1
			return e
		}
		return fmt.Errorf("battle: decode: %w", err)
	}
	return nil
}

func encodeYAMLWithHeader(header string, v any) ([]byte, error) {
	var b bytes.Buffer
	if header != "" {
		b.WriteString(header)
		b.WriteByte('\n')
	}
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("battle: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("battle: encode: %w", err)
	}
	return b.Bytes(), nil
}

func documentStart(data []byte, line int) int {
	lines := bytes.Split(data, []byte("\n"))
	for n := min(line, len(lines)); n >= 1; n-- {
		l := bytes.TrimRight(lines[n-1], "\r")
		if bytes.Equal(l, []byte("---")) || bytes.HasPrefix(l, []byte("--- ")) || bytes.HasPrefix(l, []byte("---\t")) {
			return n
		}
	}
	return line
}

func stateModifierSource(id string) string {
	return "battle:state:" + id
}

func applyStateToSheet(f *Fighter, s State, sf *stats.File) {
	if f == nil || f.Sheet == nil {
		return
	}
	src := stateModifierSource(s.ID)
	f.Sheet.RemoveSource(src)
	if s.Effect != "" && sf != nil {
		if eff, ok := sf.Effect(s.Effect); ok {
			_, _ = f.Sheet.Apply(src, eff)
		}
	}
	for _, m := range s.Modifiers {
		mod := m
		if s.Stacks > 1 && mod.Op == stats.OpAdd {
			mod.Value *= float64(s.Stacks)
		}
		_, _ = f.Sheet.Add(src, mod)
	}
}

func removeStateFromSheet(f *Fighter, stateID string) {
	if f == nil || f.Sheet == nil {
		return
	}
	f.Sheet.RemoveSource(stateModifierSource(stateID))
}
