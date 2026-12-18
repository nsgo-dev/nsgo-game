// Package rpgdata is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package rpgdata reads and writes the versioned YAML database an RPG's records live in: classes with experience and stat curves, learned skills and traits, actors with starting equipment, skills with scopes, costs, formulas and effects, enemies with drops and AI action patterns, and troops with positions and battle events. Records may live in one combined YAML file (Parse/Encode) or one versioned YAML file per category (LoadDir/LoadFS/SaveDir), with every ID and cross-reference checked on load. Progression tracks a character's level and experience, updates a stats.Sheet, reports level-up events and learned skills, and supports Snapshot/Restore.
package rpgdata

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"go.yaml.in/yaml/v3"
)

// CurrentVersion is the schema version Parse, Encode and the per-category file codecs read and write.
const CurrentVersion = 1

// fixDatabase is the fix a load error gets when no more specific one applies.
const fixDatabase = "write the RPG database as version: 1 YAML with classes, actors, skills, enemies and troops"

// Skill target scopes.
const (
	// ScopeSelf targets the user.
	ScopeSelf = "self"
	// ScopeOneEnemy targets one enemy.
	ScopeOneEnemy = "one_enemy"
	// ScopeAllEnemies targets every living enemy.
	ScopeAllEnemies = "all_enemies"
	// ScopeOneAlly targets one ally.
	ScopeOneAlly = "one_ally"
	// ScopeAllAllies targets every living ally.
	ScopeAllAllies = "all_allies"
	// ScopeRandomEnemies targets a number of random enemies (written as "random_enemies: n" or with TargetCount).
	ScopeRandomEnemies = "random_enemies"
)

// Skill hit types.
const (
	// HitCertain never misses due to evasion.
	HitCertain = "certain"
	// HitPhysical tests physical hit and evasion.
	HitPhysical = "physical"
	// HitMagical tests magical hit and evasion.
	HitMagical = "magical"
)

// Skill damage types.
const (
	// DamageNone deals no HP or MP damage (effects only).
	DamageNone = "none"
	// DamageHP deals HP damage.
	DamageHP = "hp_damage"
	// DamageMP deals MP damage.
	DamageMP = "mp_damage"
	// DamageHPRecover restores HP.
	DamageHPRecover = "hp_recover"
	// DamageMPRecover restores MP.
	DamageMPRecover = "mp_recover"
	// DamageHPDrain deals HP damage and restores the user's HP.
	DamageHPDrain = "hp_drain"
	// DamageMPDrain deals MP damage and restores the user's MP.
	DamageMPDrain = "mp_drain"
)

// Skill effect kinds.
const (
	// EffectHeal restores a pool (HP by default, or Stat) by Amount and/or Ratio.
	EffectHeal = "heal"
	// EffectAddState applies State for Turns (0 for permanent/default duration).
	EffectAddState = "add_state"
	// EffectRemoveState clears State from the target.
	EffectRemoveState = "remove_state"
	// EffectStatChange modifies Stat by Amount and/or Ratio for Turns turns.
	EffectStatChange = "stat_change"
)

// ActionCondition and TroopEvent condition kinds.
const (
	// ConditionAlways matches on every turn.
	ConditionAlways = "always"
	// ConditionTurn matches turns equal to TurnA + TurnB*k for k >= 0 (or exact TurnA when TurnB is 0).
	ConditionTurn = "turn"
	// ConditionHPRatio matches when current HP / max HP is in [MinRatio, MaxRatio].
	ConditionHPRatio = "hp_ratio"
	// ConditionState matches when State is active on the battler.
	ConditionState = "state"
)

// Database is one RPG database, either from a single file or combined from per-category files. IDs are unique within each category, and every reference names a record of the category it points at.
type Database struct {
	// Version is the schema version, CurrentVersion.
	Version int `yaml:"version"`
	// Classes are the classes actors belong to.
	Classes []Class `yaml:"classes,omitempty"`
	// Actors are the playable characters.
	Actors []Actor `yaml:"actors,omitempty"`
	// Skills are the skills classes teach and enemies use.
	Skills []Skill `yaml:"skills,omitempty"`
	// Enemies are the foes troops are made of.
	Enemies []Enemy `yaml:"enemies,omitempty"`
	// Troops are the groups of enemies a battle starts with.
	Troops []Troop `yaml:"troops,omitempty"`
}

// ExpCurve defines how much experience advancing from level n to n+1 requires, either as an explicit table or as a pkg/expr formula over "level".
type ExpCurve struct {
	// Table lists the experience needed to go from level 1 to 2, level 2 to 3, and so on. Each entry must be 1 or more; levels past the end repeat the last entry.
	Table []int `yaml:"table,omitempty"`
	// Formula is a numeric pkg/expr expression over "level" (the current level n >= 1) returning the experience needed to reach level n+1.
	Formula string `yaml:"formula,omitempty"`
}

// Class is a class: its level cap, experience rule, stat curves, learned skills and passive traits.
type Class struct {
	// ID identifies the class among the database's classes.
	ID string `yaml:"id"`
	// Name is the display name or its localization key.
	Name string `yaml:"name,omitempty"`
	// MaxLevel is the highest level, or 0 for no cap.
	MaxLevel int `yaml:"maxLevel,omitempty"`
	// LevelXP scales the linear experience rule: going from level n to n+1 takes n × LevelXP experience. 0 means the class never levels up from experience unless ExpCurve is set.
	LevelXP int `yaml:"levelXP,omitempty"`
	// ExpCurve optionally replaces the linear LevelXP rule with a lookup table or a pkg/expr formula over "level". Mutually exclusive with LevelXP.
	ExpCurve *ExpCurve `yaml:"expCurve,omitempty"`
	// Stats maps a stat name to its base value at each level, the first entry being level 1; levels past the end keep the last value.
	Stats map[string][]int `yaml:"stats,omitempty"`
	// StatCurves maps a stat name to a numeric pkg/expr formula over "level" producing the stat's base value. A stat may not appear in both Stats and StatCurves.
	StatCurves map[string]string `yaml:"statCurves,omitempty"`
	// Skills are the skills the class learns and the level each is learned at.
	Skills []LearnedSkill `yaml:"skills,omitempty"`
	// Traits are names of passive effects defined in a stats.File.
	Traits []string `yaml:"traits,omitempty"`
}

// LearnedSkill is a skill a class learns on reaching a level.
type LearnedSkill struct {
	// ID names a skill of the database.
	ID string `yaml:"id"`
	// Level is the level the skill is learned at, 1 or more.
	Level int `yaml:"level"`
}

// Actor is a playable character.
type Actor struct {
	// ID identifies the actor among the database's actors.
	ID string `yaml:"id"`
	// Name is the display name or its localization key.
	Name string `yaml:"name"`
	// Class names the actor's class.
	Class string `yaml:"class"`
	// Level is the initial level, 1 when 0, and at most the actor's effective max level when capped.
	Level int `yaml:"level,omitempty"`
	// MaxLevel optionally overrides the class's level cap, 0 to inherit the class's MaxLevel. When the class has a MaxLevel, an actor's MaxLevel may not exceed it.
	MaxLevel int `yaml:"maxLevel,omitempty"`
	// Equipment maps an inventory equipment slot name to an inventory item ID for the actor's starting gear.
	Equipment map[string]string `yaml:"equipment,omitempty"`
}

// EffectiveMaxLevel returns the actor's MaxLevel if positive, otherwise c's MaxLevel (or 0 if uncapped).
func (a Actor) EffectiveMaxLevel(c *Class) int {
	if a.MaxLevel > 0 {
		return a.MaxLevel
	}
	if c != nil && c.MaxLevel > 0 {
		return c.MaxLevel
	}
	return 0
}

// Skill is a skill's record: target scope, resource costs, hit and damage rules, formula over a.* and b.* stats, and additional effects.
type Skill struct {
	// ID identifies the skill among the database's skills.
	ID string `yaml:"id"`
	// Name is the display name or its localization key.
	Name string `yaml:"name"`
	// Scope is who the skill targets: self, one_enemy, all_enemies, one_ally, all_allies, or random_enemies (optionally written "random_enemies: n").
	Scope string `yaml:"scope"`
	// TargetCount is the number of random enemies targeted when Scope is "random_enemies" without an inline ": n" count.
	TargetCount int `yaml:"targetCount,omitempty"`
	// Formula is a numeric pkg/expr damage or healing formula over a.<stat> (user) and b.<stat> (target), such as "a.attack * 2 - b.defense".
	Formula string `yaml:"formula,omitempty"`
	// Cost is a shorthand MP cost, 0 or more. For multi-resource costs reusing ability.Cost, use Costs.
	Cost int `yaml:"cost,omitempty"`
	// Costs are the resources spent on use, reusing ability.Cost (each resource at most once, finite positive amount).
	Costs []ability.Cost `yaml:"costs,omitempty"`
	// HitType is "certain", "physical" or "magical"; empty defaults to game rules.
	HitType string `yaml:"hitType,omitempty"`
	// DamageType is "none", "hp_damage", "mp_damage", "hp_recover", "mp_recover", "hp_drain" or "mp_drain".
	DamageType string `yaml:"damageType,omitempty"`
	// Element names the skill's element, such as "fire" or "ice".
	Element string `yaml:"element,omitempty"`
	// Variance is the percentage damage variance in [0, 100].
	Variance int `yaml:"variance,omitempty"`
	// Critical reports whether the skill can deal a critical hit.
	Critical bool `yaml:"critical,omitempty"`
	// Effects are non-damage effects applied on hit (heal, add_state, remove_state, stat_change).
	Effects []SkillEffect `yaml:"effects,omitempty"`
}

// SkillEffect is one non-damage effect a skill applies to a target.
type SkillEffect struct {
	// Kind is "heal", "add_state", "remove_state" or "stat_change".
	Kind string `yaml:"kind"`
	// State names the status state for "add_state" and "remove_state".
	State string `yaml:"state,omitempty"`
	// Stat names the stat for "stat_change" or the pool (such as "hp" or "mp") for "heal".
	Stat string `yaml:"stat,omitempty"`
	// Amount is the flat amount healed or stat delta applied.
	Amount float64 `yaml:"amount,omitempty"`
	// Ratio is a fractional heal ratio or stat multiplier.
	Ratio float64 `yaml:"ratio,omitempty"`
	// Chance is the probability in (0, 1] that the effect lands; 0 means always (1.0).
	Chance float64 `yaml:"chance,omitempty"`
	// Turns is how many turns a "stat_change" (1 or more) or "add_state" (0 or more) lasts.
	Turns int `yaml:"turns,omitempty"`
}

// Enemy is a foe's record.
type Enemy struct {
	// ID identifies the enemy among the database's enemies.
	ID string `yaml:"id"`
	// Name is the display name or its localization key.
	Name string `yaml:"name"`
	// HP is the enemy's hit points, 1 or more.
	HP int `yaml:"hp"`
	// Attack is the enemy's attack stat, 0 or more.
	Attack int `yaml:"attack,omitempty"`
	// Defense is the enemy's defense stat, 0 or more.
	Defense int `yaml:"defense,omitempty"`
	// Stats holds additional named enemy stats (such as "mp", "agility", "magic").
	Stats map[string]int `yaml:"stats,omitempty"`
	// Experience is the experience defeating it gives, 0 or more.
	Experience int `yaml:"experience,omitempty"`
	// Gold is the gold defeating it gives, 0 or more.
	Gold int `yaml:"gold,omitempty"`
	// Drops names a loot table ID in a pkg/loot Library.
	Drops string `yaml:"drops,omitempty"`
	// Traits are names of passive effects defined in a stats.File.
	Traits []string `yaml:"traits,omitempty"`
	// Actions are the enemy's battle AI action pattern entries, chosen by condition and weight.
	Actions []EnemyAction `yaml:"actions,omitempty"`
}

// Stat returns the enemy's value for name, checking Stats first and falling back to the shorthand fields ("hp", "attack", "defense").
func (e Enemy) Stat(name string) int {
	if v, ok := e.Stats[name]; ok {
		return v
	}
	switch name {
	case "hp":
		return e.HP
	case "attack":
		return e.Attack
	case "defense":
		return e.Defense
	default:
		return 0
	}
}

// EnemyAction is one weighted entry in an enemy's battle action pattern.
type EnemyAction struct {
	// Skill names a skill of the database.
	Skill string `yaml:"skill"`
	// Weight is the relative selection weight / rating, 1 or more.
	Weight int `yaml:"weight"`
	// Condition optionally restricts when this action is eligible. Nil means always eligible.
	Condition *ActionCondition `yaml:"condition,omitempty"`
}

// ActionCondition restricts when an enemy action or troop battle event is eligible.
type ActionCondition struct {
	// Kind is "always", "turn", "hp_ratio" or "state".
	Kind string `yaml:"kind"`
	// TurnA and TurnB match turn == TurnA + TurnB*k (k >= 0) for Kind "turn". TurnA is 1 or more; TurnB is 0 for an exact turn or positive for a repeating period.
	TurnA int `yaml:"turnA,omitempty"`
	TurnB int `yaml:"turnB,omitempty"`
	// MinRatio and MaxRatio define the inclusive HP ratio range [MinRatio, MaxRatio] in [0, 1] for Kind "hp_ratio".
	MinRatio float64 `yaml:"minRatio,omitempty"`
	MaxRatio float64 `yaml:"maxRatio,omitempty"`
	// State names the status state that must be active for Kind "state".
	State string `yaml:"state,omitempty"`
}

// Matches reports whether c holds for the given 1-based turn number, HP ratio in [0, 1], and active state predicate. A nil condition always matches.
func (c *ActionCondition) Matches(turn int, hpRatio float64, hasState func(string) bool) bool {
	if c == nil {
		return true
	}
	switch c.Kind {
	case "", ConditionAlways:
		return true
	case ConditionTurn:
		if turn < c.TurnA {
			return false
		}
		if c.TurnB <= 0 {
			return turn == c.TurnA
		}
		return (turn-c.TurnA)%c.TurnB == 0
	case ConditionHPRatio:
		return hpRatio >= c.MinRatio && hpRatio <= c.MaxRatio
	case ConditionState:
		return hasState != nil && hasState(c.State)
	default:
		return false
	}
}

// Troop is a group of enemies a battle starts with, with optional battle events.
type Troop struct {
	// ID identifies the troop among the database's troops.
	ID string `yaml:"id"`
	// Name is the optional display name or localization key.
	Name string `yaml:"name,omitempty"`
	// Members are the troop's enemies and where they stand; a troop has at least one.
	Members []TroopMember `yaml:"members"`
	// Events are optional conditional battle events triggered during combat.
	Events []TroopEvent `yaml:"events,omitempty"`
}

// TroopMember is one enemy in a troop and its position.
type TroopMember struct {
	// Enemy names an enemy of the database.
	Enemy string `yaml:"enemy"`
	// X is the member's horizontal position.
	X int `yaml:"x"`
	// Y is the member's vertical position.
	Y int `yaml:"y"`
}

// TroopEvent triggers a named battle script or event when Condition holds during combat.
type TroopEvent struct {
	// ID uniquely identifies the event within its troop.
	ID string `yaml:"id"`
	// Condition determines when the event fires.
	Condition ActionCondition `yaml:"condition"`
	// Script names the cutscene, dialogue node or flow event to run.
	Script string `yaml:"script"`
	// Once restricts the event to firing at most once per battle.
	Once bool `yaml:"once,omitempty"`
}

// ExternalRefs holds optional catalogs from sibling packages checked by Database.ValidateRefs, LoadDirWithRefs and LoadFSWithRefs.
type ExternalRefs struct {
	// Stats, when non-nil, is checked for every class and enemy trait effect name.
	Stats *stats.File
	// Items, when non-nil, is checked for every actor starting equipment item ID.
	Items *inventory.Catalog
	// EquipSlots, when non-empty alongside Items, checks that every actor starting equipment slot name exists and matches the item's Equip kind.
	EquipSlots []inventory.EquipSlot
	// Loot, when non-nil, is checked for every enemy drops loot table ID.
	Loot *loot.Library
}

// ParseScope parses s.Scope (and s.TargetCount) into its canonical scope kind and target count.
// For "random_enemies" (written either as "random_enemies: n" / "random_enemies:n" or with TargetCount > 0),
// it returns (ScopeRandomEnemies, n, true). For other valid scopes it returns (scope, 1, true).
func (s Skill) ParseScope() (kind string, count int, ok bool) {
	switch s.Scope {
	case ScopeSelf, ScopeOneEnemy, ScopeAllEnemies, ScopeOneAlly, ScopeAllAllies:
		if s.TargetCount != 0 {
			return "", 0, false
		}
		return s.Scope, 1, true
	case ScopeRandomEnemies:
		if s.TargetCount < 1 {
			return "", 0, false
		}
		return ScopeRandomEnemies, s.TargetCount, true
	}
	if rest, found := strings.CutPrefix(s.Scope, ScopeRandomEnemies+":"); found {
		if s.TargetCount != 0 {
			return "", 0, false
		}
		rest = strings.TrimSpace(rest)
		n, err := strconv.Atoi(rest)
		if err != nil || n < 1 {
			return "", 0, false
		}
		return ScopeRandomEnemies, n, true
	}
	return "", 0, false
}

// EffectiveCosts returns s.Costs when non-empty, otherwise a single "mp" cost when s.Cost > 0, or nil when free.
func (s Skill) EffectiveCosts() []ability.Cost {
	if len(s.Costs) > 0 {
		return slices.Clone(s.Costs)
	}
	if s.Cost > 0 {
		return []ability.Cost{{Resource: "mp", Amount: float64(s.Cost)}}
	}
	return nil
}

// EvalFormula evaluates s.Formula using pkg/expr with a.<stat> bound from caster a and b.<stat> bound from target b.
// Returns 0 and nil if s.Formula is empty.
func (s Skill) EvalFormula(a, b *stats.Sheet) (float64, error) {
	if s.Formula == "" {
		return 0, nil
	}
	am := map[string]float64{}
	if a != nil {
		for _, name := range a.Stats() {
			am[name] = a.Value(name)
		}
	}
	bm := map[string]float64{}
	if b != nil {
		for _, name := range b.Stats() {
			bm[name] = b.Value(name)
		}
	}
	return EvalFormulaMap(s.Formula, am, bm)
}

// EvalFormulaMap evaluates a skill formula using pkg/expr with a.<stat> bound from map a and b.<stat> bound from map b.
func EvalFormulaMap(formula string, a, b map[string]float64) (float64, error) {
	if strings.TrimSpace(formula) == "" {
		return 0, nil
	}
	vars := make(map[string]expr.Kind, len(a)+len(b))
	values := make(map[string]float64, len(a)+len(b))
	for k, v := range a {
		name := "a." + k
		vars[name] = expr.KindNumber
		values[name] = v
	}
	for k, v := range b {
		name := "b." + k
		vars[name] = expr.KindNumber
		values[name] = v
	}
	parsed, err := expr.ParseVars(formula, vars, nil)
	if err != nil {
		return 0, fmt.Errorf("rpgdata: formula: %w", err)
	}
	if parsed.Kind() != expr.KindNumber {
		return 0, fmt.Errorf("rpgdata: formula must evaluate to number, got %s", parsed.Kind())
	}
	env := &expr.Env{
		Vars: func(name string) (expr.Value, bool) {
			v, ok := values[name]
			if !ok {
				return expr.Value{}, false
			}
			return expr.Number(v), true
		},
	}
	res, err := parsed.Number(env)
	if err != nil {
		return 0, fmt.Errorf("rpgdata: formula: %w", err)
	}
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return 0, fmt.Errorf("rpgdata: formula produced non-finite value %v", res)
	}
	return res, nil
}

// Parse decodes and validates one database document. It refuses unknown fields, a version other than CurrentVersion, a trailing document and any record Validate refuses, returning a *loaderr.Error with the field and line of the problem.
func Parse(data []byte) (*Database, error) {
	d, err := parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixDatabase)
	}
	return d, nil
}

func parse(data []byte) (*Database, error) {
	var d Database
	if err := decodeStrictYAML(data, &d, "database file", fixDatabase); err != nil {
		return nil, err
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return &d, nil
}

func decodeStrictYAML(data []byte, dst any, kind, fix string) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return loaderr.Errorf("", fix, "rpgdata: empty %s", kind)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("rpgdata: decode: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			e := loaderr.Errorf("", "keep one YAML document in the RPG database file; remove the trailing --- document", "rpgdata: unexpected trailing YAML document")
			e.Line, e.Column = documentStart(data, extra.Line), 1
			return e
		}
		return fmt.Errorf("rpgdata: decode: %w", err)
	}
	return nil
}

// Encode validates d and writes it as YAML with 2-space indentation: fields in declaration order, lists in their given order and map keys sorted, so Parse then Encode reproduces an encoded file byte for byte.
func Encode(d *Database) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(d)
}

func encodeYAML(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("rpgdata: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("rpgdata: encode: %w", err)
	}
	return b.Bytes(), nil
}

// Validate checks the version, that IDs are non-empty and unique within each category, that numbers, scopes, curves, formulas and conditions are valid, and that every class skill, actor class, enemy action skill and troop member names a record that exists. Its errors are *loaderr.Error values naming the field at fault.
func (d *Database) Validate() error {
	if d == nil {
		return loaderr.Errorf("", fixDatabase, "rpgdata: nil database")
	}
	if d.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "rpgdata: unsupported version %d (want %d)", d.Version, CurrentVersion)
	}
	skills, err := validateSkills(d.Skills)
	if err != nil {
		return err
	}
	classes, err := validateClasses(d.Classes, skills)
	if err != nil {
		return err
	}
	if err := validateActors(d.Actors, classes); err != nil {
		return err
	}
	enemies, err := validateEnemies(d.Enemies, skills)
	if err != nil {
		return err
	}
	if err := validateTroops(d.Troops, enemies); err != nil {
		return err
	}
	return nil
}

// ValidateRefs checks cross-file references from d to external catalogs in refs (stats traits, inventory starting equipment, and loot drop tables). Nil fields in refs are skipped.
func (d *Database) ValidateRefs(refs ExternalRefs) error {
	if d == nil {
		return loaderr.Errorf("", fixDatabase, "rpgdata: nil database")
	}
	if refs.Stats != nil {
		for i, c := range d.Classes {
			for j, tr := range c.Traits {
				if _, ok := refs.Stats.Effect(tr); !ok {
					return loaderr.Errorf(loaderr.Path("classes", i, "traits", j), "name an effect defined in the stats file", "rpgdata: class %q references unknown trait effect %q", c.ID, tr)
				}
			}
		}
	}
	if refs.Items != nil {
		slotKind := map[string]string{}
		for _, s := range refs.EquipSlots {
			slotKind[s.Name] = s.Kind
		}
		for i, a := range d.Actors {
			if len(a.Equipment) == 0 {
				continue
			}
			slots := sortedKeys(a.Equipment)
			for _, slot := range slots {
				itemID := a.Equipment[slot]
				field := loaderr.Path("actors", i, "equipment", slot)
				def, ok := refs.Items.Item(itemID)
				if !ok {
					return loaderr.Errorf(field, "name an item defined in the inventory catalog", "rpgdata: actor %q equipment slot %q references unknown item %q", a.ID, slot, itemID)
				}
				if len(slotKind) > 0 {
					wantKind, ok := slotKind[slot]
					if !ok {
						return loaderr.Errorf(field, "use a declared equipment slot name", "rpgdata: actor %q uses unknown equipment slot %q", a.ID, slot)
					}
					if def.Equip != wantKind {
						return loaderr.Errorf(field, fmt.Sprintf("equip an item with equip: %s in slot %s", wantKind, slot), "rpgdata: actor %q item %q (equip %q) does not fit slot %q (kind %q)", a.ID, itemID, def.Equip, slot, wantKind)
					}
				} else if def.Equip == "" {
					return loaderr.Errorf(field, "equip an item with a non-empty equip slot", "rpgdata: actor %q item %q in slot %q is not equippable", a.ID, itemID, slot)
				}
			}
		}
	}
	if refs.Loot != nil || refs.Stats != nil {
		for i, e := range d.Enemies {
			if refs.Loot != nil && e.Drops != "" && !refs.Loot.Has(e.Drops) {
				return loaderr.Errorf(loaderr.Path("enemies", i, "drops"), "name a table defined in the loot library", "rpgdata: enemy %q references unknown loot table %q", e.ID, e.Drops)
			}
			if refs.Stats != nil {
				for j, tr := range e.Traits {
					if _, ok := refs.Stats.Effect(tr); !ok {
						return loaderr.Errorf(loaderr.Path("enemies", i, "traits", j), "name an effect defined in the stats file", "rpgdata: enemy %q references unknown trait effect %q", e.ID, tr)
					}
				}
			}
		}
	}
	return nil
}

func validateSkills(list []Skill) (map[string]bool, error) {
	skills := map[string]bool{}
	for i, s := range list {
		at := loaderr.Path("skills", i)
		if err := uniqueID(at, "skill", s.ID, skills); err != nil {
			return nil, err
		}
		if s.Scope == "" {
			return nil, loaderr.Errorf(loaderr.Join(at, "scope"), "give the skill a scope, such as one_enemy", "rpgdata: skill %q has no scope", s.ID)
		}
		if _, _, ok := s.ParseScope(); !ok {
			if s.TargetCount != 0 && s.Scope != ScopeRandomEnemies {
				return nil, loaderr.Errorf(loaderr.Join(at, "targetCount"), "only set targetCount when scope is random_enemies", "rpgdata: skill %q sets targetCount with scope %q", s.ID, s.Scope)
			}
			return nil, loaderr.Errorf(loaderr.Join(at, "scope"), "use self, one_enemy, all_enemies, one_ally, all_allies, or random_enemies: n", "rpgdata: skill %q has invalid scope %q", s.ID, s.Scope)
		}
		if s.Formula != "" {
			if err := expr.CheckSyntax(s.Formula); err != nil {
				return nil, loaderr.Errorf(loaderr.Join(at, "formula"), "write a valid expression over a.<stat> and b.<stat>", "rpgdata: skill %q has invalid formula: %v", s.ID, err)
			}
		}
		if s.Cost < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "cost"), "set cost to 0 or more", "rpgdata: skill %q has negative cost %d", s.ID, s.Cost)
		}
		seenRes := map[string]bool{}
		for j, c := range s.Costs {
			cat := loaderr.Join(at, "costs", j)
			if strings.TrimSpace(c.Resource) == "" {
				return nil, loaderr.Errorf(loaderr.Join(cat, "resource"), "name the resource spent, such as mp or tp", "rpgdata: skill %q cost %d has an empty resource", s.ID, j)
			}
			if seenRes[c.Resource] {
				return nil, loaderr.Errorf(loaderr.Join(cat, "resource"), "list each resource at most once per skill", "rpgdata: skill %q lists cost resource %q more than once", s.ID, c.Resource)
			}
			seenRes[c.Resource] = true
			if math.IsNaN(c.Amount) || math.IsInf(c.Amount, 0) || c.Amount <= 0 {
				return nil, loaderr.Errorf(loaderr.Join(cat, "amount"), "set amount to a finite positive number", "rpgdata: skill %q cost %q has invalid amount %v", s.ID, c.Resource, c.Amount)
			}
		}
		switch s.HitType {
		case "", HitCertain, HitPhysical, HitMagical:
		default:
			return nil, loaderr.Errorf(loaderr.Join(at, "hitType"), "use certain, physical, or magical", "rpgdata: skill %q has unknown hitType %q", s.ID, s.HitType)
		}
		switch s.DamageType {
		case "", DamageNone, DamageHP, DamageMP, DamageHPRecover, DamageMPRecover, DamageHPDrain, DamageMPDrain:
		default:
			return nil, loaderr.Errorf(loaderr.Join(at, "damageType"), "use none, hp_damage, mp_damage, hp_recover, mp_recover, hp_drain, or mp_drain", "rpgdata: skill %q has unknown damageType %q", s.ID, s.DamageType)
		}
		if s.Variance < 0 || s.Variance > 100 {
			return nil, loaderr.Errorf(loaderr.Join(at, "variance"), "set variance between 0 and 100", "rpgdata: skill %q has out-of-range variance %d", s.ID, s.Variance)
		}
		for j, ef := range s.Effects {
			if err := validateSkillEffect(loaderr.Join(at, "effects", j), s.ID, ef); err != nil {
				return nil, err
			}
		}
	}
	return skills, nil
}

func validateSkillEffect(at, skillID string, ef SkillEffect) error {
	if math.IsNaN(ef.Chance) || math.IsInf(ef.Chance, 0) || ef.Chance < 0 || ef.Chance > 1 {
		return loaderr.Errorf(loaderr.Join(at, "chance"), "set chance between 0 (always) and 1", "rpgdata: skill %q effect has invalid chance %v", skillID, ef.Chance)
	}
	if math.IsNaN(ef.Amount) || math.IsInf(ef.Amount, 0) {
		return loaderr.Errorf(loaderr.Join(at, "amount"), "set amount to a finite number", "rpgdata: skill %q effect has non-finite amount", skillID)
	}
	if math.IsNaN(ef.Ratio) || math.IsInf(ef.Ratio, 0) {
		return loaderr.Errorf(loaderr.Join(at, "ratio"), "set ratio to a finite number", "rpgdata: skill %q effect has non-finite ratio", skillID)
	}
	switch ef.Kind {
	case EffectHeal:
		if ef.Amount == 0 && ef.Ratio == 0 {
			return loaderr.Errorf(at, "set amount or ratio for a heal effect", "rpgdata: skill %q heal effect has zero amount and ratio", skillID)
		}
		if ef.State != "" {
			return loaderr.Errorf(loaderr.Join(at, "state"), "omit state on a heal effect", "rpgdata: skill %q heal effect cannot set state", skillID)
		}
		if ef.Turns != 0 {
			return loaderr.Errorf(loaderr.Join(at, "turns"), "omit turns on a heal effect", "rpgdata: skill %q heal effect cannot set turns", skillID)
		}
	case EffectAddState:
		if ef.State == "" {
			return loaderr.Errorf(loaderr.Join(at, "state"), "name the state to add", "rpgdata: skill %q add_state effect has no state", skillID)
		}
		if ef.Turns < 0 {
			return loaderr.Errorf(loaderr.Join(at, "turns"), "set turns to 0 or more", "rpgdata: skill %q add_state effect has negative turns %d", skillID, ef.Turns)
		}
	case EffectRemoveState:
		if ef.State == "" {
			return loaderr.Errorf(loaderr.Join(at, "state"), "name the state to remove", "rpgdata: skill %q remove_state effect has no state", skillID)
		}
		if ef.Turns != 0 {
			return loaderr.Errorf(loaderr.Join(at, "turns"), "omit turns on a remove_state effect", "rpgdata: skill %q remove_state effect cannot set turns", skillID)
		}
	case EffectStatChange:
		if ef.Stat == "" {
			return loaderr.Errorf(loaderr.Join(at, "stat"), "name the stat to change", "rpgdata: skill %q stat_change effect has no stat", skillID)
		}
		if ef.Amount == 0 && ef.Ratio == 0 {
			return loaderr.Errorf(at, "set amount or ratio for a stat_change effect", "rpgdata: skill %q stat_change effect has zero amount and ratio", skillID)
		}
		if ef.Turns < 1 {
			return loaderr.Errorf(loaderr.Join(at, "turns"), "set turns to 1 or more for a stat_change effect", "rpgdata: skill %q stat_change effect has invalid turns %d", skillID, ef.Turns)
		}
		if ef.State != "" {
			return loaderr.Errorf(loaderr.Join(at, "state"), "omit state on a stat_change effect", "rpgdata: skill %q stat_change effect cannot set state", skillID)
		}
	default:
		return loaderr.Errorf(loaderr.Join(at, "kind"), "use heal, add_state, remove_state, or stat_change", "rpgdata: skill %q has unknown effect kind %q", skillID, ef.Kind)
	}
	return nil
}

// validateClasses checks every class record. When skills is non-nil, each learned skill ID is checked against skills.
func validateClasses(list []Class, skills map[string]bool) (map[string]Class, error) {
	classes := map[string]Class{}
	classIDs := map[string]bool{}
	for i, c := range list {
		at := loaderr.Path("classes", i)
		if err := uniqueID(at, "class", c.ID, classIDs); err != nil {
			return nil, err
		}
		classes[c.ID] = c
		if c.MaxLevel < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "maxLevel"), "set maxLevel to 0 for no cap or a positive level", "rpgdata: class %q has negative maxLevel %d", c.ID, c.MaxLevel)
		}
		if c.LevelXP < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "levelXP"), "set levelXP to 0 or more", "rpgdata: class %q has negative levelXP %d", c.ID, c.LevelXP)
		}
		if c.ExpCurve != nil {
			if c.LevelXP > 0 {
				return nil, loaderr.Errorf(loaderr.Join(at, "expCurve"), "set either levelXP or expCurve, not both", "rpgdata: class %q sets both levelXP and expCurve", c.ID)
			}
			if err := validateExpCurve(loaderr.Join(at, "expCurve"), c.ID, c.MaxLevel, c.ExpCurve); err != nil {
				return nil, err
			}
		}
		names := sortedKeys(c.Stats)
		for _, name := range names {
			if name == "" {
				return nil, loaderr.Errorf(loaderr.Join(at, "stats"), "give each stat curve a name", "rpgdata: class %q has a stat curve without a name", c.ID)
			}
			if len(c.Stats[name]) == 0 {
				return nil, loaderr.Errorf(loaderr.Join(at, "stats", name), "list the stat's value at level 1 and onward", "rpgdata: class %q stat %q has no values", c.ID, name)
			}
		}
		curveNames := sortedKeys(c.StatCurves)
		for _, name := range curveNames {
			if name == "" {
				return nil, loaderr.Errorf(loaderr.Join(at, "statCurves"), "give each stat formula a name", "rpgdata: class %q has a stat curve formula without a name", c.ID)
			}
			if _, dup := c.Stats[name]; dup {
				return nil, loaderr.Errorf(loaderr.Join(at, "statCurves", name), "define a stat in either stats or statCurves, not both", "rpgdata: class %q defines stat %q in both stats and statCurves", c.ID, name)
			}
			if _, err := compileLevelExpr(c.StatCurves[name], false, c.MaxLevel); err != nil {
				return nil, loaderr.Errorf(loaderr.Join(at, "statCurves", name), "write a numeric expression over level, such as 20 + (level - 1) * 6", "rpgdata: class %q statCurves.%s: %v", c.ID, name, err)
			}
		}
		for j, s := range c.Skills {
			sat := loaderr.Join(at, "skills", j)
			if s.ID == "" {
				return nil, loaderr.Errorf(loaderr.Join(sat, "id"), "name a skill listed under skills", "rpgdata: class %q has a learned skill with an empty id", c.ID)
			}
			if skills != nil && !skills[s.ID] {
				return nil, loaderr.Errorf(loaderr.Join(sat, "id"), "name a skill listed under skills", "rpgdata: class %q learns unknown skill %q", c.ID, s.ID)
			}
			if s.Level < 1 || c.MaxLevel > 0 && s.Level > c.MaxLevel {
				return nil, loaderr.Errorf(loaderr.Join(sat, "level"), "set level between 1 and the class's maxLevel", "rpgdata: class %q learns skill %q at invalid level %d", c.ID, s.ID, s.Level)
			}
		}
		seenTrait := map[string]bool{}
		for j, tr := range c.Traits {
			tat := loaderr.Join(at, "traits", j)
			if strings.TrimSpace(tr) == "" {
				return nil, loaderr.Errorf(tat, "name a stats effect for each trait", "rpgdata: class %q has an empty trait", c.ID)
			}
			if seenTrait[tr] {
				return nil, loaderr.Errorf(tat, "list each trait at most once per class", "rpgdata: class %q lists trait %q more than once", c.ID, tr)
			}
			seenTrait[tr] = true
		}
	}
	return classes, nil
}

func validateExpCurve(at, classID string, maxLevel int, curve *ExpCurve) error {
	hasTable := len(curve.Table) > 0
	hasFormula := strings.TrimSpace(curve.Formula) != ""
	if hasTable == hasFormula {
		return loaderr.Errorf(at, "set either table or formula on expCurve", "rpgdata: class %q expCurve must set exactly one of table or formula", classID)
	}
	if hasTable {
		for j, v := range curve.Table {
			if v < 1 {
				return loaderr.Errorf(loaderr.Join(at, "table", j), "set every experience table entry to 1 or more", "rpgdata: class %q expCurve.table[%d] is %d (want >= 1)", classID, j, v)
			}
		}
		return nil
	}
	if _, err := compileLevelExpr(curve.Formula, true, maxLevel); err != nil {
		return loaderr.Errorf(loaderr.Join(at, "formula"), "write a positive numeric expression over level, such as level * level * 25", "rpgdata: class %q expCurve.formula: %v", classID, err)
	}
	return nil
}

func compileLevelExpr(src string, requirePositive bool, maxLevel int) (*expr.Expr, error) {
	if strings.TrimSpace(src) == "" {
		return nil, fmt.Errorf("empty formula")
	}
	e, err := expr.Parse(src, []string{"level"}, nil)
	if err != nil {
		return nil, err
	}
	if e.Kind() != expr.KindNumber {
		return nil, fmt.Errorf("formula must evaluate to number, got %s", e.Kind())
	}
	sampleLevels := []int{1}
	if maxLevel > 1 {
		sampleLevels = append(sampleLevels, maxLevel-1)
		if !requirePositive {
			sampleLevels = append(sampleLevels, maxLevel)
		}
	}
	for _, lvl := range sampleLevels {
		v, err := evalLevelExpr(e, lvl)
		if err != nil {
			return nil, fmt.Errorf("at level %d: %w", lvl, err)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("at level %d: non-finite result %v", lvl, v)
		}
		n, ok := roundToInt(v)
		if !ok {
			return nil, fmt.Errorf("at level %d: result %v overflows int", lvl, v)
		}
		if requirePositive && n < 1 {
			return nil, fmt.Errorf("at level %d: result %v rounds below 1", lvl, v)
		}
	}
	return e, nil
}

func evalLevelExpr(e *expr.Expr, level int) (float64, error) {
	env := &expr.Env{
		Vars: func(name string) (expr.Value, bool) {
			if name == "level" {
				return expr.Number(float64(level)), true
			}
			return expr.Value{}, false
		},
	}
	return e.Number(env)
}

// validateActors checks every actor record. When classes is non-nil, each actor's class and level cap are verified against classes.
func validateActors(list []Actor, classes map[string]Class) error {
	actors := map[string]bool{}
	for i, a := range list {
		at := loaderr.Path("actors", i)
		if err := uniqueID(at, "actor", a.ID, actors); err != nil {
			return err
		}
		if a.Class == "" {
			return loaderr.Errorf(loaderr.Join(at, "class"), "name a class listed under classes", "rpgdata: actor %q has no class", a.ID)
		}
		if a.MaxLevel < 0 {
			return loaderr.Errorf(loaderr.Join(at, "maxLevel"), "set maxLevel to 0 to inherit the class cap or a positive level", "rpgdata: actor %q has negative maxLevel %d", a.ID, a.MaxLevel)
		}
		if classes != nil {
			c, ok := classes[a.Class]
			if !ok {
				return loaderr.Errorf(loaderr.Join(at, "class"), "name a class listed under classes", "rpgdata: actor %q references unknown class %q", a.ID, a.Class)
			}
			if c.MaxLevel > 0 && a.MaxLevel > c.MaxLevel {
				return loaderr.Errorf(loaderr.Join(at, "maxLevel"), "set maxLevel at or below the class's maxLevel", "rpgdata: actor %q maxLevel %d exceeds class %q maxLevel %d", a.ID, a.MaxLevel, c.ID, c.MaxLevel)
			}
			effMax := a.EffectiveMaxLevel(&c)
			if a.Level < 0 || effMax > 0 && a.Level > effMax {
				return loaderr.Errorf(loaderr.Join(at, "level"), "set level between 1 and the class's maxLevel, or omit it for 1", "rpgdata: actor %q has invalid level %d", a.ID, a.Level)
			}
		} else {
			if a.Level < 0 || a.MaxLevel > 0 && a.Level > a.MaxLevel {
				return loaderr.Errorf(loaderr.Join(at, "level"), "set level between 1 and maxLevel, or omit it for 1", "rpgdata: actor %q has invalid level %d", a.ID, a.Level)
			}
		}
		for _, slot := range sortedKeys(a.Equipment) {
			if strings.TrimSpace(slot) == "" {
				return loaderr.Errorf(loaderr.Join(at, "equipment"), "give each equipment slot a non-empty name", "rpgdata: actor %q has an equipment entry with an empty slot name", a.ID)
			}
			if strings.TrimSpace(a.Equipment[slot]) == "" {
				return loaderr.Errorf(loaderr.Join(at, "equipment", slot), "name an item ID from the inventory catalog", "rpgdata: actor %q equipment slot %q has an empty item ID", a.ID, slot)
			}
		}
	}
	return nil
}

// validateEnemies checks every enemy record. When skills is non-nil, each action skill ID is checked against skills.
func validateEnemies(list []Enemy, skills map[string]bool) (map[string]bool, error) {
	enemies := map[string]bool{}
	for i, e := range list {
		at := loaderr.Path("enemies", i)
		if err := uniqueID(at, "enemy", e.ID, enemies); err != nil {
			return nil, err
		}
		if e.HP < 1 {
			return nil, loaderr.Errorf(loaderr.Join(at, "hp"), "set hp to 1 or more", "rpgdata: enemy %q has non-positive hp %d", e.ID, e.HP)
		}
		if e.Attack < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "attack"), "set attack to 0 or more", "rpgdata: enemy %q has negative attack %d", e.ID, e.Attack)
		}
		if e.Defense < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "defense"), "set defense to 0 or more", "rpgdata: enemy %q has negative defense %d", e.ID, e.Defense)
		}
		for _, name := range sortedKeys(e.Stats) {
			if strings.TrimSpace(name) == "" {
				return nil, loaderr.Errorf(loaderr.Join(at, "stats"), "give each enemy stat a non-empty name", "rpgdata: enemy %q has a stat without a name", e.ID)
			}
		}
		if e.Experience < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "experience"), "set experience to 0 or more", "rpgdata: enemy %q has negative experience %d", e.ID, e.Experience)
		}
		if e.Gold < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "gold"), "set gold to 0 or more", "rpgdata: enemy %q has negative gold %d", e.ID, e.Gold)
		}
		seenTrait := map[string]bool{}
		for j, tr := range e.Traits {
			tat := loaderr.Join(at, "traits", j)
			if strings.TrimSpace(tr) == "" {
				return nil, loaderr.Errorf(tat, "name a stats effect for each trait", "rpgdata: enemy %q has an empty trait", e.ID)
			}
			if seenTrait[tr] {
				return nil, loaderr.Errorf(tat, "list each trait at most once per enemy", "rpgdata: enemy %q lists trait %q more than once", e.ID, tr)
			}
			seenTrait[tr] = true
		}
		for j, act := range e.Actions {
			aat := loaderr.Join(at, "actions", j)
			if act.Skill == "" {
				return nil, loaderr.Errorf(loaderr.Join(aat, "skill"), "name a skill listed under skills", "rpgdata: enemy %q action %d has no skill", e.ID, j)
			}
			if skills != nil && !skills[act.Skill] {
				return nil, loaderr.Errorf(loaderr.Join(aat, "skill"), "name a skill listed under skills", "rpgdata: enemy %q action %d references unknown skill %q", e.ID, j, act.Skill)
			}
			if act.Weight < 1 {
				return nil, loaderr.Errorf(loaderr.Join(aat, "weight"), "set action weight to 1 or more", "rpgdata: enemy %q action %d has non-positive weight %d", e.ID, j, act.Weight)
			}
			if act.Condition != nil {
				if err := validateActionCondition(loaderr.Join(aat, "condition"), fmt.Sprintf("enemy %q action %d", e.ID, j), act.Condition); err != nil {
					return nil, err
				}
			}
		}
	}
	return enemies, nil
}

func validateActionCondition(at, owner string, c *ActionCondition) error {
	switch c.Kind {
	case ConditionAlways:
		return nil
	case ConditionTurn:
		if c.TurnA < 1 {
			return loaderr.Errorf(loaderr.Join(at, "turnA"), "set turnA to 1 or more", "rpgdata: %s condition has invalid turnA %d", owner, c.TurnA)
		}
		if c.TurnB < 0 {
			return loaderr.Errorf(loaderr.Join(at, "turnB"), "set turnB to 0 or more", "rpgdata: %s condition has negative turnB %d", owner, c.TurnB)
		}
		return nil
	case ConditionHPRatio:
		if math.IsNaN(c.MinRatio) || math.IsInf(c.MinRatio, 0) || c.MinRatio < 0 || c.MinRatio > 1 {
			return loaderr.Errorf(loaderr.Join(at, "minRatio"), "set minRatio between 0 and 1", "rpgdata: %s condition has invalid minRatio %v", owner, c.MinRatio)
		}
		if math.IsNaN(c.MaxRatio) || math.IsInf(c.MaxRatio, 0) || c.MaxRatio < 0 || c.MaxRatio > 1 {
			return loaderr.Errorf(loaderr.Join(at, "maxRatio"), "set maxRatio between 0 and 1", "rpgdata: %s condition has invalid maxRatio %v", owner, c.MaxRatio)
		}
		if c.MinRatio > c.MaxRatio {
			return loaderr.Errorf(loaderr.Join(at, "minRatio"), "set minRatio at or below maxRatio", "rpgdata: %s condition has minRatio %v above maxRatio %v", owner, c.MinRatio, c.MaxRatio)
		}
		return nil
	case ConditionState:
		if strings.TrimSpace(c.State) == "" {
			return loaderr.Errorf(loaderr.Join(at, "state"), "name the required state", "rpgdata: %s state condition has no state", owner)
		}
		return nil
	default:
		return loaderr.Errorf(loaderr.Join(at, "kind"), "use always, turn, hp_ratio, or state", "rpgdata: %s has unknown condition kind %q", owner, c.Kind)
	}
}

// validateTroops checks every troop record. When enemies is non-nil, each member enemy ID is checked against enemies.
func validateTroops(list []Troop, enemies map[string]bool) error {
	troops := map[string]bool{}
	for i, t := range list {
		at := loaderr.Path("troops", i)
		if err := uniqueID(at, "troop", t.ID, troops); err != nil {
			return err
		}
		if len(t.Members) == 0 {
			return loaderr.Errorf(loaderr.Join(at, "members"), "add at least one enemy to the troop", "rpgdata: troop %q has no members", t.ID)
		}
		for j, m := range t.Members {
			if m.Enemy == "" {
				return loaderr.Errorf(loaderr.Join(at, "members", j, "enemy"), "name an enemy listed under enemies", "rpgdata: troop %q member %d has an empty enemy", t.ID, j)
			}
			if enemies != nil && !enemies[m.Enemy] {
				return loaderr.Errorf(loaderr.Join(at, "members", j, "enemy"), "name an enemy listed under enemies", "rpgdata: troop %q references unknown enemy %q", t.ID, m.Enemy)
			}
		}
		seenEvent := map[string]bool{}
		for j, ev := range t.Events {
			eat := loaderr.Join(at, "events", j)
			if err := uniqueID(eat, "troop event", ev.ID, seenEvent); err != nil {
				return err
			}
			if err := validateActionCondition(loaderr.Join(eat, "condition"), fmt.Sprintf("troop %q event %q", t.ID, ev.ID), &ev.Condition); err != nil {
				return err
			}
			if strings.TrimSpace(ev.Script) == "" {
				return loaderr.Errorf(loaderr.Join(eat, "script"), "name the cutscene, dialogue node, or event script to run", "rpgdata: troop %q event %q has no script", t.ID, ev.ID)
			}
		}
	}
	return nil
}

// documentStart returns the line of the "---" that opens the document whose content starts at line, or line itself when no marker precedes it.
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

// Class returns the class with the id, or nil when d has none. The pointer points into d.Classes and is invalidated when d.Classes changes.
func (d *Database) Class(id string) *Class {
	if d == nil {
		return nil
	}
	for i := range d.Classes {
		if d.Classes[i].ID == id {
			return &d.Classes[i]
		}
	}
	return nil
}

// Actor returns the actor with the id, or nil when d has none. The pointer points into d.Actors and is invalidated when d.Actors changes.
func (d *Database) Actor(id string) *Actor {
	if d == nil {
		return nil
	}
	for i := range d.Actors {
		if d.Actors[i].ID == id {
			return &d.Actors[i]
		}
	}
	return nil
}

// Skill returns the skill with the id, or nil when d has none. The pointer points into d.Skills and is invalidated when d.Skills changes.
func (d *Database) Skill(id string) *Skill {
	if d == nil {
		return nil
	}
	for i := range d.Skills {
		if d.Skills[i].ID == id {
			return &d.Skills[i]
		}
	}
	return nil
}

// Enemy returns the enemy with the id, or nil when d has none. The pointer points into d.Enemies and is invalidated when d.Enemies changes.
func (d *Database) Enemy(id string) *Enemy {
	if d == nil {
		return nil
	}
	for i := range d.Enemies {
		if d.Enemies[i].ID == id {
			return &d.Enemies[i]
		}
	}
	return nil
}

// Troop returns the troop with the id, or nil when d has none. The pointer points into d.Troops and is invalidated when d.Troops changes.
func (d *Database) Troop(id string) *Troop {
	if d == nil {
		return nil
	}
	for i := range d.Troops {
		if d.Troops[i].ID == id {
			return &d.Troops[i]
		}
	}
	return nil
}

// uniqueID checks that id, the ID of the record of kind at path at, is non-empty and not in seen, and adds it.
func uniqueID(at, kind, id string, seen map[string]bool) error {
	field := loaderr.Join(at, "id")
	if id == "" {
		return loaderr.Errorf(field, "give the "+kind+" a non-empty id", "rpgdata: %s has an empty id", kind)
	}
	if seen[id] {
		return loaderr.Errorf(field, "give each "+kind+" a unique id", "rpgdata: duplicate %s id %q", kind, id)
	}
	seen[id] = true
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// StatNames returns the sorted names of every stat defined in c.Stats and c.StatCurves.
func (c Class) StatNames() []string {
	seen := make(map[string]struct{}, len(c.Stats)+len(c.StatCurves))
	for k := range c.Stats {
		seen[k] = struct{}{}
	}
	for k := range c.StatCurves {
		seen[k] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// StatAt returns the class's value of the named stat at level: for Stats, the table entry for that level (clamped to [1, len]); for StatCurves, the evaluated pkg/expr formula rounded to the nearest integer (with level clamped to at least 1); and 0 for a stat the class has no curve for.
func (c Class) StatAt(name string, level int) int {
	if values := c.Stats[name]; len(values) > 0 {
		level = max(level, 1)
		level = min(level, len(values))
		return values[level-1]
	}
	if formula := c.StatCurves[name]; strings.TrimSpace(formula) != "" {
		level = max(level, 1)
		e, err := expr.Parse(formula, []string{"level"}, nil)
		if err != nil || e.Kind() != expr.KindNumber {
			return 0
		}
		v, err := evalLevelExpr(e, level)
		if err != nil {
			return 0
		}
		n, ok := roundToInt(v)
		if !ok {
			return 0
		}
		return n
	}
	return 0
}

// ExperienceForNext returns the experience required to advance from level to level+1 according to c.ExpCurve (table or formula) or c.LevelXP, or 0 if capped or no experience rule is configured.
func (c Class) ExperienceForNext(level int) int {
	if level < 1 || (c.MaxLevel > 0 && level >= c.MaxLevel) {
		return 0
	}
	if c.ExpCurve != nil {
		if len(c.ExpCurve.Table) > 0 {
			idx := min(level-1, len(c.ExpCurve.Table)-1)
			if c.ExpCurve.Table[idx] <= 0 {
				return 0
			}
			return c.ExpCurve.Table[idx]
		}
		if strings.TrimSpace(c.ExpCurve.Formula) != "" {
			e, err := expr.Parse(c.ExpCurve.Formula, []string{"level"}, nil)
			if err != nil || e.Kind() != expr.KindNumber {
				return 0
			}
			return evalExpFormula(e, level)
		}
		return 0
	}
	if c.LevelXP <= 0 {
		return 0
	}
	if level > math.MaxInt/c.LevelXP {
		return math.MaxInt
	}
	return level * c.LevelXP
}

// TotalExperienceFor returns the cumulative experience required to reach level from level 1 (0 for level <= 1).
func (c Class) TotalExperienceFor(level int) int {
	if level <= 1 {
		return 0
	}
	total := 0
	for l := 1; l < level; l++ {
		need := c.ExperienceForNext(l)
		if need <= 0 {
			break
		}
		if need > math.MaxInt-total {
			return math.MaxInt
		}
		total += need
	}
	return total
}

func evalExpFormula(e *expr.Expr, level int) int {
	v, err := evalLevelExpr(e, level)
	if err != nil {
		return 0
	}
	n, ok := roundToInt(v)
	if !ok || n < 1 {
		return 0
	}
	return n
}

func roundToInt(v float64) (int, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	r := math.Round(v)
	const maxIntPlusOne = float64(math.MaxInt/2+1) * 2
	if r < float64(math.MinInt) || r >= maxIntPlusOne {
		return 0, false
	}
	return int(r), true
}

// SkillsLearnedAt returns the IDs of the skills the class learns on reaching level, in the order the class lists them.
func (c Class) SkillsLearnedAt(level int) []string {
	var out []string
	for _, s := range c.Skills {
		if s.Level == level {
			out = append(out, s.ID)
		}
	}
	return out
}

func cloneClass(c *Class) *Class {
	if c == nil {
		return nil
	}
	cp := *c
	if c.ExpCurve != nil {
		ec := *c.ExpCurve
		ec.Table = slices.Clone(c.ExpCurve.Table)
		cp.ExpCurve = &ec
	}
	if c.Stats != nil {
		cp.Stats = make(map[string][]int, len(c.Stats))
		for k, v := range c.Stats {
			cp.Stats[k] = slices.Clone(v)
		}
	}
	if c.StatCurves != nil {
		cp.StatCurves = make(map[string]string, len(c.StatCurves))
		for k, v := range c.StatCurves {
			cp.StatCurves[k] = v
		}
	}
	cp.Skills = slices.Clone(c.Skills)
	cp.Traits = slices.Clone(c.Traits)
	return &cp
}
