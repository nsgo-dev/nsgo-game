// Package battle is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package battle resolves deterministic, presentation-independent turn-based battles between a party and a troop.
//
// # Turns and gauge mode
//
// New copies the party's and the troop's Fighters into a Runner. In turn mode (Rules.TurnMode == "" or ModeTurn), each call to Resolve is one round: the game supplies a Command per acting fighter from either side (or calls ResolveParty to plan enemy AI actions automatically), and the Runner orders them by priority, then effective Agility (highest first), breaking ties by side (party before troop) and fighter index. Commands whose actor is out of range or already defeated, including one defeated earlier in the same turn, are skipped.
//
// In time-progress mode (Rules.TurnMode == ModeGauge), Step(dt) advances each living fighter's ATB gauge on the fixed loop until GaugeMax, and Act (or Resolve) executes ready fighters one turn at a time.
//
// # Actions, formulas and scopes
//
// An Action's Scope picks its targets relative to the actor's side (self, one_enemy, all_enemies, random_enemies, one_ally, all_allies, one_dead_ally, all_dead_allies). Hostile actions evaluate pkg/expr formulas over a.* and b.* (or Power + Attack - Defense, at least 1), roll hit/evasion, element multipliers, damage variance, critical hits, drain/recover damage types, and rpgdata.SkillEffect entries (heal, add_state, remove_state, stat_change).
//
// # States, AI, troop events and rewards
//
// Status effects can be authored in versioned YAML (ParseStates/EncodeStates) or constructed as State values, supporting turn durations, stacking, per-turn HP/MP ticks, action restrictions (cannot_act, attack_enemy, attack_anyone, attack_ally), removal on damage chance or at battle end, and stats.Sheet modifiers.
//
// Enemy AI actions (rpgdata.EnemyAction), troop battle events executing pkg/flow.Commands scripts, escape attempts, and end-of-battle rewards (experience through rpgdata.Progression, gold, and loot.Roller drops) all run deterministically on the Runner's random.Stream.
//
// # Determinism and snapshots
//
// Every roll is drawn from the Runner's random.Stream, so a seed and the same commands replay the same events on every platform. Snapshot captures fighters, turn state, gauges, active states, fired troop events, flow command state, loot pity state, and the stream's state; Restore puts them back for mid-battle saves and rollback.
package battle

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

// SnapshotVersion is the schema version written by Runner.Snapshot and accepted by Runner.Restore.
const SnapshotVersion = 1

// Side names one of the two sides of a battle.
type Side int

const (
	// PartySide is the player's party.
	PartySide Side = iota
	// TroopSide is the enemy troop.
	TroopSide
)

// opponent returns the other side.
func (s Side) opponent() Side {
	if s == PartySide {
		return TroopSide
	}
	return PartySide
}

// Scope is which fighters an Action affects, relative to its actor's side.
type Scope string

const (
	// Self targets the actor.
	Self Scope = "self"
	// OneEnemy targets the living opponent at Command.Target.
	OneEnemy Scope = "one_enemy"
	// AllEnemies targets every living opponent.
	AllEnemies Scope = "all_enemies"
	// RandomEnemies targets Action.TargetCount randomly chosen living opponents.
	RandomEnemies Scope = "random_enemies"
	// OneAlly targets the living ally at Command.Target, which may be the actor.
	OneAlly Scope = "one_ally"
	// AllAllies targets every living ally, the actor included.
	AllAllies Scope = "all_allies"
	// OneDeadAlly targets the defeated ally at Command.Target (for revive skills/items).
	OneDeadAlly Scope = "one_dead_ally"
	// AllDeadAllies targets every defeated ally.
	AllDeadAllies Scope = "all_dead_allies"
)

// hostile reports whether s targets the actor's opponents.
func (s Scope) hostile() bool {
	return s == OneEnemy || s == AllEnemies || s == RandomEnemies
}

// deadOnly reports whether s targets defeated allies.
func (s Scope) deadOnly() bool {
	return s == OneDeadAlly || s == AllDeadAllies
}

// Fighter is one battler's stats, runtime pools, gauge, traits, AI and active status effects.
type Fighter struct {
	// ID identifies the fighter to the game.
	ID string `json:"id"`
	// Name is the fighter's display name.
	Name string `json:"name,omitempty"`
	// HP is the fighter's current hit points; a fighter starts the battle alive when HP is above 0.
	HP int `json:"hp"`
	// MaxHP caps healing; 0 means healing is not capped.
	MaxHP int `json:"max_hp,omitempty"`
	// MP is the fighter's current magic points, spent by an Action's Cost.
	MP int `json:"mp,omitempty"`
	// MaxMP caps MP recovery; 0 means MP recovery is not capped.
	MaxMP int `json:"max_mp,omitempty"`
	// TP is the fighter's tactical points, spent by ability.Cost entries with resource "tp".
	TP int `json:"tp,omitempty"`
	// MaxTP caps TP; 0 defaults to 100 when TP is gained.
	MaxTP int `json:"max_tp,omitempty"`
	// Attack is added to the Power of the fighter's hostile actions.
	Attack int `json:"attack,omitempty"`
	// Defense is subtracted from the damage the fighter takes.
	Defense int `json:"defense,omitempty"`
	// Agility orders the fighter's command within a turn (highest first) and drives gauge fill rate.
	Agility int `json:"agility,omitempty"`
	// Alive reports whether the fighter can still act and be targeted.
	Alive bool `json:"alive"`
	// States are the ordered status effects currently affecting the fighter.
	States []State `json:"states,omitempty"`
	// Stats holds additional named stats (such as "magic", "luck") available in pkg/expr formulas.
	Stats map[string]float64 `json:"stats,omitempty"`
	// Elements maps elemental names (such as "fire", "ice") to damage multipliers (e.g. 2.0 weakness, 0.5 resist, 0.0 immune).
	Elements map[string]float64 `json:"elements,omitempty"`
	// HitRate is the fighter's base hit probability for physical/magical actions; 0 defaults to 1.0.
	HitRate float64 `json:"hit_rate,omitempty"`
	// Evasion is the fighter's evasion probability in [0, 1] against physical/magical actions.
	Evasion float64 `json:"evasion,omitempty"`
	// CritRate is added to Rules.CriticalChance for this fighter's attacks.
	CritRate float64 `json:"crit_rate,omitempty"`
	// Gauge is the current ATB gauge value in ModeGauge.
	Gauge float64 `json:"gauge,omitempty"`
	// GaugeReady reports whether Gauge reached GaugeMax in ModeGauge and the fighter is ready to act.
	GaugeReady bool `json:"gauge_ready,omitempty"`
	// Experience is the EXP reward granted when this enemy fighter is defeated.
	Experience int `json:"experience,omitempty"`
	// Gold is the gold reward granted when this enemy fighter is defeated.
	Gold int `json:"gold,omitempty"`
	// Drops names a loot table ID in a pkg/loot Library.
	Drops string `json:"drops,omitempty"`
	// AI holds weighted conditional actions for enemy fighters.
	AI []rpgdata.EnemyAction `json:"ai,omitempty"`
	// SkillIDs lists the skill IDs known by this fighter.
	SkillIDs []string `json:"skill_ids,omitempty"`
	// StatBuffs holds active turn-based stat modifiers applied by skill effects.
	StatBuffs []StatBuff `json:"stat_buffs,omitempty"`
	// Sheet optionally links a live pkg/stats.Sheet for base stats, traits, and state effect modifiers.
	Sheet *stats.Sheet `json:"-"`
	// Progression optionally links a pkg/rpgdata.Progression for awarding EXP and level-ups on victory.
	Progression *rpgdata.Progression `json:"-"`
}

// HasState reports whether f currently has an active state with the given id.
func (f Fighter) HasState(id string) bool {
	for _, st := range f.States {
		if st.ID == id {
			return true
		}
	}
	return false
}

func (f Fighter) effectiveStat(name string, base float64) float64 {
	if f.Sheet != nil && f.Sheet.Has(name) {
		base = f.Sheet.Value(name)
	}
	var add float64
	ratio := 1.0
	for _, b := range f.StatBuffs {
		if b.Stat == name {
			add += b.Amount
			ratio += b.Ratio
		}
	}
	return (base + add) * max(ratio, 0)
}

func (f Fighter) effectiveAttack() int {
	base := float64(f.Attack)
	if v, ok := f.Stats["attack"]; ok && f.Attack == 0 {
		base = v
	}
	return int(math.Round(f.effectiveStat("attack", base)))
}

func (f Fighter) effectiveDefense() int {
	base := float64(f.Defense)
	if v, ok := f.Stats["defense"]; ok && f.Defense == 0 {
		base = v
	}
	return int(math.Round(f.effectiveStat("defense", base)))
}

func (f Fighter) effectiveAgility() int {
	base := float64(f.Agility)
	if v, ok := f.Stats["agility"]; ok && f.Agility == 0 {
		base = v
	}
	return int(math.Round(f.effectiveStat("agility", base)))
}

func (f Fighter) effectiveMaxHP() int {
	if f.MaxHP > 0 {
		return max(int(math.Round(f.effectiveStat("maxHP", float64(f.MaxHP)))), 1)
	}
	if f.Sheet != nil && f.Sheet.Has("maxHP") {
		if v := int(math.Round(f.Sheet.Value("maxHP"))); v > 0 {
			return v
		}
	}
	return 0
}

func (f Fighter) effectiveMaxMP() int {
	if f.MaxMP > 0 {
		return max(int(math.Round(f.effectiveStat("maxMP", float64(f.MaxMP)))), 1)
	}
	if f.Sheet != nil && f.Sheet.Has("maxMP") {
		if v := int(math.Round(f.Sheet.Value("maxMP"))); v > 0 {
			return v
		}
	}
	return 0
}

// Action is a skill, an attack, a guard, an escape attempt or an item use.
type Action struct {
	// ID identifies the action to the game.
	ID string
	// Scope picks the action's targets.
	Scope Scope
	// TargetCount is how many random enemies RandomEnemies hits (0 defaults to 1).
	TargetCount int
	// Priority raises or lowers the command's turn order ahead of Agility sorting.
	Priority int
	// Power is the action's base damage for hostile scopes and its healing otherwise.
	Power int
	// Cost is the MP the actor spends to use the action.
	Cost int
	// Costs holds multi-resource costs (such as mp, tp, hp) reusing pkg/ability.Cost.
	Costs []ability.Cost
	// Accuracy is the chance in (0, 1] that a hostile action hits each target; 0 means it always hits (unless HitType/HitFormula overrides).
	Accuracy float64
	// HitType is "certain", "physical", or "magical"; empty uses Accuracy/HitFormula directly.
	HitType string
	// DamageType is "", "none", "hp_damage", "mp_damage", "hp_recover", "mp_recover", "hp_drain", or "mp_drain".
	DamageType string
	// Element names the action's elemental affinity (e.g. "fire", "ice").
	Element string
	// Variance is the percentage damage/heal variance in [0, 100].
	Variance int
	// NoCrit disables critical hit rolls for this action even when Rules.CriticalChance > 0.
	NoCrit bool
	// CritFormula is an optional pkg/expr bool or probability [0, 1] formula over a.* and b.* that decides this action's critical hits, overriding Rules.CritFormula and Rules.CriticalChance.
	CritFormula string
	// HitFormula optionally overrides hit probability with a pkg/expr expression over a.* and b.*.
	HitFormula string
	// AddState applies a copy of this state to each living target after a successful hit.
	AddState *State
	// Formula optionally replaces Power for damage or healing using pkg/expr over a.<stat> and b.<stat>.
	Formula string
	// Effects are structured skill effects (heal, add_state, remove_state, stat_change) from pkg/rpgdata.
	Effects []rpgdata.SkillEffect
	// ItemID, when non-empty, consumes 1 unit of this item from Runner.Bag before resolving.
	ItemID string
	// Escape, when true, attempts to flee the battle for the party. Only a party fighter can escape: ValidateCommand refuses an escape command from a troop fighter, and Resolve and Act skip one.
	Escape bool
	// Guard, when true, applies a 1-turn "guard" state halving incoming HP damage until next turn.
	Guard bool
}

// Ref names one fighter by side and index.
type Ref struct {
	// Side is the fighter's side.
	Side Side
	// Index is the fighter's index in its side's slice.
	Index int
}

// Command is one fighter's choice for a turn.
type Command struct {
	// Actor is the fighter using the action.
	Actor Ref
	// Action is the action used.
	Action Action
	// Target is the index of the target on the side the scope selects, for OneEnemy, OneAlly, and OneDeadAlly; other scopes ignore it.
	Target int
	// Priority optionally adjusts this command's turn order priority.
	Priority int
}

// EventKind names what happened in an Event.
type EventKind string

const (
	// Acted is emitted when a fighter begins executing an action (when Rules.EmitActionEvents is true).
	Acted EventKind = "acted"
	// Hit is emitted when an action connects with a target (when Rules.EmitActionEvents is true).
	Hit EventKind = "hit"
	// Missed is a hostile action missing or being evaded by its target.
	Missed EventKind = "missed"
	// Damaged is a target losing Amount HP (or MP when Resource is "mp"); Critical marks a critical hit.
	Damaged EventKind = "damaged"
	// Healed is a target gaining Amount HP (or MP when Resource is "mp").
	Healed EventKind = "healed"
	// Revived is a defeated fighter returning to life with HP > 0.
	Revived EventKind = "revived"
	// Defeated is a target falling to 0 HP.
	Defeated EventKind = "defeated"
	// NoMP is an actor lacking the MP or resource its action costs; the action does nothing.
	NoMP EventKind = "no_mp"
	// NoItem is an actor lacking the required item in Runner.Bag.
	NoItem EventKind = "no_item"
	// StateDamage is damage applied by a state at turn start.
	StateDamage EventKind = "state_damage"
	// StateAdded reports a state applied by an action or effect.
	StateAdded EventKind = "state_added"
	// StateRemoved reports a state removed by a skill, damage chance, or battle end.
	StateRemoved EventKind = "state_removed"
	// StateExpired reports a state whose turns reached zero.
	StateExpired EventKind = "state_expired"
	// StateBlocked reports a living actor that could not act because of a state.
	StateBlocked EventKind = "state_blocked"
	// StatChanged reports a turn-based stat buff or debuff applied to a target.
	StatChanged EventKind = "stat_changed"
	// TroopEventTriggered reports a troop battle event matching and running its script.
	TroopEventTriggered EventKind = "troop_event"
	// TroopEventFailed reports a matched troop event whose script could not be started on Runner.FlowCommands or failed on its first update; Event.Error holds the error.
	TroopEventFailed EventKind = "troop_event_failed"
	// Escaped reports the party successfully fleeing the battle.
	Escaped EventKind = "escaped"
	// EscapeFailed reports a failed attempt to flee the battle.
	EscapeFailed EventKind = "escape_failed"
	// Won is the last living troop member falling.
	Won EventKind = "won"
	// Lost is the last living party member falling.
	Lost EventKind = "lost"
)

// Event is one thing that happened while a turn resolved.
type Event struct {
	// Kind is what happened.
	Kind EventKind
	// Actor is the fighter whose command caused the event; it is the zero Ref for Won, Lost, Escaped, and TroopEventTriggered.
	Actor Ref
	// Target is the fighter affected; it is the zero Ref for NoMP, Won, Lost, and Escaped.
	Target Ref
	// Action names the Action.ID for Acted events.
	Action string
	// Amount is the HP/MP lost or gained, for Damaged, Healed, Revived, and StateDamage.
	Amount int
	// Resource names the resource affected ("hp", "mp", "tp") when non-default.
	Resource string
	// Element names the element of a Damaged event, if any.
	Element string
	// Critical reports whether a Damaged event was a critical hit.
	Critical bool
	// State names the state involved in a state event.
	State string
	// Stat names the stat changed in a StatChanged event.
	Stat string
	// EventID and Script identify a triggered TroopEvent for TroopEventTriggered and TroopEventFailed events.
	EventID string
	Script  string
	// Error is the script error of a TroopEventFailed event.
	Error string
}

// Runner holds a battle's state and resolves its turns.
type Runner struct {
	// Party is the player's fighters.
	Party []Fighter
	// Troop is the enemy fighters.
	Troop []Fighter
	// Rules are the battle's tuning values.
	Rules Rules
	// RNG is the stream every roll is drawn from.
	RNG *random.Stream
	// Turn counts the turns resolved so far.
	Turn int
	// Elapsed tracks accumulated simulation time in ModeGauge.
	Elapsed time.Duration
	// Won reports whether the troop has been defeated.
	Won bool
	// Lost reports whether the party has been defeated.
	Lost bool
	// Escaped reports whether the party successfully fled the battle.
	Escaped bool
	// StateCatalog optionally resolves state IDs referenced by skill effects.
	StateCatalog *StatesFile
	// StatsFile optionally resolves stats.Effect names referenced by StateDef.Effect.
	StatsFile *stats.File
	// Database optionally provides skill and enemy records for AI planning and helpers.
	Database *rpgdata.Database
	// TroopEvents lists conditional battle scripts checked during combat.
	TroopEvents []rpgdata.TroopEvent
	// FiredTroopEvents records IDs of troop events that have already fired.
	FiredTroopEvents map[string]bool
	// FlowCommands optionally runs troop event command lists from pkg/flow.
	FlowCommands *flow.Commands
	// OnTroopEvent is optionally called whenever a troop event fires.
	OnTroopEvent func(rpgdata.TroopEvent)
	// Bag optionally provides party inventory for item actions.
	Bag *inventory.Container
	// LootRoller optionally rolls enemy Drops tables when claiming victory rewards.
	LootRoller *loot.Roller
	// LootLibrary optionally supplies drop tables if LootRoller is nil.
	LootLibrary *loot.Library
	// RewardsClaimed tracks whether ClaimRewards has already granted victory rewards.
	RewardsClaimed bool

	lastTroopEventTurn map[string]int
}

// New returns a Runner over copies of party and troop, marking each fighter alive when its HP is above 0. A nil rng is replaced with random.New(0).
func New(party, troop []Fighter, rules Rules, rng *random.Stream) *Runner {
	p, t := clone(party), clone(troop)
	for i := range p {
		p[i].Alive = p[i].HP > 0
	}
	for i := range t {
		t[i].Alive = t[i].HP > 0
	}
	if rng == nil {
		rng = random.New(0)
	}
	return &Runner{Party: p, Troop: t, Rules: rules, RNG: rng}
}

// Done reports whether the battle has ended in victory, defeat, or escape.
func (r *Runner) Done() bool {
	return r == nil || r.Won || r.Lost || r.Escaped
}

func clone(in []Fighter) []Fighter {
	if in == nil {
		return nil
	}
	out := make([]Fighter, len(in))
	copy(out, in)
	for i := range out {
		if in[i].States != nil {
			out[i].States = make([]State, len(in[i].States))
			for j, st := range in[i].States {
				out[i].States[j] = cloneState(st)
			}
		}
		if in[i].Stats != nil {
			m := make(map[string]float64, len(in[i].Stats))
			for k, v := range in[i].Stats {
				m[k] = v
			}
			out[i].Stats = m
		}
		if in[i].Elements != nil {
			m := make(map[string]float64, len(in[i].Elements))
			for k, v := range in[i].Elements {
				m[k] = v
			}
			out[i].Elements = m
		}
		if in[i].AI != nil {
			out[i].AI = slices.Clone(in[i].AI)
		}
		if in[i].SkillIDs != nil {
			out[i].SkillIDs = slices.Clone(in[i].SkillIDs)
		}
		if in[i].StatBuffs != nil {
			out[i].StatBuffs = slices.Clone(in[i].StatBuffs)
		}
	}
	return out
}

// side returns the fighters of s.
func (r *Runner) side(s Side) []Fighter {
	if s == PartySide {
		return r.Party
	}
	return r.Troop
}

// fighter returns the fighter ref names, or nil when it is out of range.
func (r *Runner) fighter(ref Ref) *Fighter {
	fs := r.side(ref.Side)
	if (ref.Side != PartySide && ref.Side != TroopSide) || ref.Index < 0 || ref.Index >= len(fs) {
		return nil
	}
	return &fs[ref.Index]
}

// ValidateCommand checks that cmd's actor exists and can target according to cmd.Action.Scope.
func (r *Runner) ValidateCommand(cmd Command) error {
	if r == nil {
		return errors.New("battle: nil runner")
	}
	actor := r.fighter(cmd.Actor)
	if actor == nil {
		return fmt.Errorf("battle: unknown actor %+v", cmd.Actor)
	}
	if !actor.Alive {
		return fmt.Errorf("battle: actor %+v is defeated", cmd.Actor)
	}
	if cmd.Action.Escape && cmd.Actor.Side != PartySide {
		return fmt.Errorf("battle: actor %+v is not a party fighter and cannot escape", cmd.Actor)
	}
	switch cmd.Action.Scope {
	case "", Self, AllEnemies, AllAllies, AllDeadAllies, RandomEnemies:
		return nil
	case OneEnemy:
		t := r.fighter(Ref{Side: cmd.Actor.Side.opponent(), Index: cmd.Target})
		if t == nil || !t.Alive {
			return fmt.Errorf("battle: invalid living enemy target %d", cmd.Target)
		}
		return nil
	case OneAlly:
		t := r.fighter(Ref{Side: cmd.Actor.Side, Index: cmd.Target})
		if t == nil || !t.Alive {
			return fmt.Errorf("battle: invalid living ally target %d", cmd.Target)
		}
		return nil
	case OneDeadAlly:
		t := r.fighter(Ref{Side: cmd.Actor.Side, Index: cmd.Target})
		if t == nil || t.Alive {
			return fmt.Errorf("battle: invalid defeated ally target %d", cmd.Target)
		}
		return nil
	default:
		return fmt.Errorf("battle: unknown scope %q", cmd.Action.Scope)
	}
}

// Order returns the commands whose actor exists, sorted into the order Resolve runs them: highest priority (Command.Priority + Action.Priority) first, then highest effective Agility, then PartySide before TroopSide, then lowest fighter index.
func (r *Runner) Order(commands []Command) []Command {
	out := make([]Command, 0, len(commands))
	for _, c := range commands {
		if r.fighter(c.Actor) != nil {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi := out[i].Priority + out[i].Action.Priority
		pj := out[j].Priority + out[j].Action.Priority
		if pi != pj {
			return pi > pj
		}
		a, b := out[i].Actor, out[j].Actor
		if ag, bg := r.fighter(a).effectiveAgility(), r.fighter(b).effectiveAgility(); ag != bg {
			return ag > bg
		}
		if a.Side != b.Side {
			return a.Side < b.Side
		}
		return a.Index < b.Index
	})
	return out
}

// Step advances ATB gauges by dt in ModeGauge and returns the refs of newly ready fighters in deterministic order. Returns nil when the battle is done or Rules.TurnMode is not ModeGauge.
func (r *Runner) Step(dt time.Duration) []Ref {
	if r.Done() || r.Rules.effectiveTurnMode() != ModeGauge || dt <= 0 {
		return nil
	}
	r.Elapsed += dt
	sec := dt.Seconds()
	gMax := r.Rules.effectiveGaugeMax()
	base := r.Rules.effectiveGaugeBaseSpeed()
	scale := r.Rules.effectiveGaugeSpeedScale()

	var newlyReady []Ref
	for _, side := range []Side{PartySide, TroopSide} {
		fs := r.side(side)
		for i := range fs {
			f := &fs[i]
			if !f.Alive || f.GaugeReady {
				continue
			}
			speed := max(float64(f.effectiveAgility())+base, 1) * scale
			f.Gauge += speed * sec
			if f.Gauge >= gMax {
				f.Gauge = gMax
				f.GaugeReady = true
				newlyReady = append(newlyReady, Ref{Side: side, Index: i})
			}
		}
	}
	return r.sortRefs(newlyReady)
}

// Ready returns all living fighters whose ATB gauge is currently ready, ordered by Agility, side, and index.
func (r *Runner) Ready() []Ref {
	if r.Done() {
		return nil
	}
	var refs []Ref
	for _, side := range []Side{PartySide, TroopSide} {
		fs := r.side(side)
		for i := range fs {
			if fs[i].Alive && fs[i].GaugeReady {
				refs = append(refs, Ref{Side: side, Index: i})
			}
		}
	}
	return r.sortRefs(refs)
}

func (r *Runner) sortRefs(refs []Ref) []Ref {
	sort.SliceStable(refs, func(i, j int) bool {
		a, b := refs[i], refs[j]
		if ag, bg := r.fighter(a).effectiveAgility(), r.fighter(b).effectiveAgility(); ag != bg {
			return ag > bg
		}
		if a.Side != b.Side {
			return a.Side < b.Side
		}
		return a.Index < b.Index
	})
	return refs
}

// Act executes one ready fighter's command in ModeGauge, ticking only that fighter's states and resetting its gauge. Returns nil if the battle has ended, the actor does not exist, is defeated, or is not ready.
func (r *Runner) Act(cmd Command) []Event {
	if r.Done() {
		return nil
	}
	actor := r.fighter(cmd.Actor)
	if actor == nil || !actor.Alive {
		return nil
	}
	if r.Rules.effectiveTurnMode() == ModeGauge && !actor.GaugeReady {
		return nil
	}
	r.Turn++
	var events []Event
	restriction, evs := r.tickFighterStates(cmd.Actor)
	events = append(events, evs...)
	events = append(events, r.checkEndStates()...)
	if r.Done() {
		return events
	}
	if actor.Alive {
		actor.Gauge = 0
		actor.GaugeReady = false
		events = append(events, r.executeCommand(cmd, restriction)...)
		if !r.Done() {
			events = append(events, r.CheckTroopEvents()...)
		}
	}
	return events
}

// Resolve runs one turn of commands and returns its events. In ModeGauge it executes commands for ready fighters. It returns nil once the battle is won, lost, or escaped.
func (r *Runner) Resolve(commands []Command) []Event {
	if r.Done() {
		return nil
	}
	if r.Rules.effectiveTurnMode() == ModeGauge {
		var events []Event
		for _, c := range r.Order(commands) {
			events = append(events, r.Act(c)...)
			if r.Done() {
				return events
			}
		}
		return events
	}

	r.Turn++
	var events []Event
	restrictions := make(map[Ref]Restriction)
	for _, side := range []Side{PartySide, TroopSide} {
		fs := r.side(side)
		for i := range fs {
			if !fs[i].Alive {
				continue
			}
			ref := Ref{Side: side, Index: i}
			rest, evs := r.tickFighterStates(ref)
			events = append(events, evs...)
			if rest != "" && rest != RestrictNone {
				restrictions[ref] = rest
			}
		}
	}
	if endEvs := r.checkEndStates(); len(endEvs) > 0 {
		return append(events, endEvs...)
	}
	events = append(events, r.CheckTroopEvents()...)
	if r.Done() {
		return events
	}

	for _, c := range r.Order(commands) {
		actor := r.fighter(c.Actor)
		if !actor.Alive {
			continue
		}
		rest := restrictions[c.Actor]
		events = append(events, r.executeCommand(c, rest)...)
		if r.Done() {
			return events
		}
		events = append(events, r.CheckTroopEvents()...)
		if r.Done() {
			return events
		}
	}
	return events
}

// tickFighterStates ticks all active states and stat buffs on ref, returning the winning action restriction and emitted events.
func (r *Runner) tickFighterStates(ref Ref) (Restriction, []Event) {
	f := r.fighter(ref)
	if f == nil || !f.Alive {
		return RestrictNone, nil
	}
	var events []Event
	winRest := RestrictNone
	winPrio := math.MinInt

	var active []State
	for _, state := range f.States {
		// A fighter a state has just defeated takes no further state damage this turn.
		if f.Alive {
			hpDelta := state.effectiveHPTick(f.effectiveMaxHP())
			if hpDelta < 0 {
				damage := min(-hpDelta, f.HP)
				f.HP -= damage
				events = append(events, Event{Kind: StateDamage, Target: ref, Amount: damage, State: state.ID})
				if f.HP <= 0 {
					f.Alive = false
					f.Gauge = 0
					f.GaugeReady = false
					events = append(events, Event{Kind: Defeated, Target: ref, State: state.ID})
				}
			} else if hpDelta > 0 {
				heal := hpDelta
				if maxHP := f.effectiveMaxHP(); maxHP > 0 {
					heal = min(heal, max(maxHP-f.HP, 0))
				}
				f.HP += heal
				events = append(events, Event{Kind: Healed, Target: ref, Amount: heal, State: state.ID})
			}
		}
		if f.Alive {
			mpDelta := state.effectiveMPTick(f.effectiveMaxMP())
			if mpDelta < 0 {
				f.MP = max(f.MP+mpDelta, 0)
			} else if mpDelta > 0 {
				if maxMP := f.effectiveMaxMP(); maxMP > 0 {
					f.MP = min(f.MP+mpDelta, maxMP)
				} else {
					f.MP += mpDelta
				}
			}
		}
		if f.Alive {
			rest := state.effectiveRestriction()
			if rest != "" && rest != RestrictNone {
				if state.Priority > winPrio || (state.Priority == winPrio && rest == RestrictCannotAct) {
					winRest = rest
					winPrio = state.Priority
				}
			}
		}
		if state.Permanent {
			active = append(active, state)
			continue
		}
		state.Turns--
		if state.Turns > 0 {
			active = append(active, state)
		} else {
			removeStateFromSheet(f, state.ID)
			events = append(events, Event{Kind: StateExpired, Target: ref, State: state.ID})
		}
	}
	f.States = active

	if len(f.StatBuffs) > 0 {
		var keepBuffs []StatBuff
		for _, b := range f.StatBuffs {
			b.Turns--
			if b.Turns > 0 {
				keepBuffs = append(keepBuffs, b)
			}
		}
		f.StatBuffs = keepBuffs
	}

	return winRest, events
}

func (r *Runner) checkEndStates() []Event {
	switch {
	case !anyAlive(r.Troop):
		r.Won = true
		evs := r.clearBattleEndStates()
		return append(evs, Event{Kind: Won})
	case !anyAlive(r.Party):
		r.Lost = true
		evs := r.clearBattleEndStates()
		return append(evs, Event{Kind: Lost})
	}
	return nil
}

func (r *Runner) clearBattleEndStates() []Event {
	var events []Event
	for _, side := range []Side{PartySide, TroopSide} {
		fs := r.side(side)
		for i := range fs {
			f := &fs[i]
			if len(f.States) == 0 {
				continue
			}
			var keep []State
			for _, st := range f.States {
				if st.RemoveAtBattleEnd {
					removeStateFromSheet(f, st.ID)
					events = append(events, Event{Kind: StateRemoved, Target: Ref{Side: side, Index: i}, State: st.ID})
				} else {
					keep = append(keep, st)
				}
			}
			f.States = keep
		}
	}
	return events
}

func (r *Runner) executeCommand(c Command, rest Restriction) []Event {
	actor := r.fighter(c.Actor)
	if actor == nil || !actor.Alive {
		return nil
	}
	if rest == RestrictCannotAct {
		return []Event{{Kind: StateBlocked, Actor: c.Actor}}
	}

	var forcedTarget *Ref
	if rest == RestrictAttackEnemy || rest == RestrictAttackAnyone || rest == RestrictAttackAlly {
		picked, ok := r.pickRestrictedTarget(c.Actor, rest)
		if !ok {
			return nil
		}
		forcedTarget = &picked
		c.Action = Action{ID: "attack", Scope: OneEnemy}
		c.Target = picked.Index
	}

	if c.Action.Escape {
		if c.Actor.Side != PartySide {
			return nil
		}
		if r.Rules.EmitActionEvents {
			evs := []Event{{Kind: Acted, Actor: c.Actor, Action: c.Action.ID}}
			return append(evs, r.TryEscape()...)
		}
		return r.TryEscape()
	}

	if !r.payCommandCosts(&c) {
		return r.costFailureEvents(c)
	}

	var events []Event
	if r.Rules.EmitActionEvents {
		events = append(events, Event{Kind: Acted, Actor: c.Actor, Action: c.Action.ID})
	}

	if c.Action.Guard {
		guardState := State{ID: "guard", Turns: 1, RemoveAtBattleEnd: true}
		r.applyState(&events, c.Actor, c.Actor, guardState)
		return events
	}

	if forcedTarget != nil {
		events = r.resolveTarget(events, c, *actor, *forcedTarget)
		return events
	}

	if c.Action.Scope == RandomEnemies {
		count := max(c.Action.TargetCount, 1)
		oppSide := c.Actor.Side.opponent()
		for range count {
			living := r.livingIndices(oppSide)
			if len(living) == 0 {
				break
			}
			pick := living[r.RNG.Intn(len(living))]
			events = r.resolveTarget(events, c, *actor, Ref{Side: oppSide, Index: pick})
			if r.Done() {
				return events
			}
		}
		return events
	}

	for _, t := range r.targets(c) {
		events = r.resolveTarget(events, c, *actor, t)
		if r.Done() {
			return events
		}
	}
	return events
}

func (r *Runner) pickRestrictedTarget(actor Ref, rest Restriction) (Ref, bool) {
	var pool []Ref
	switch rest {
	case RestrictAttackEnemy:
		opp := actor.Side.opponent()
		for _, idx := range r.livingIndices(opp) {
			pool = append(pool, Ref{Side: opp, Index: idx})
		}
	case RestrictAttackAlly:
		for _, idx := range r.livingIndices(actor.Side) {
			if idx != actor.Index {
				pool = append(pool, Ref{Side: actor.Side, Index: idx})
			}
		}
		if len(pool) == 0 {
			pool = append(pool, actor)
		}
	case RestrictAttackAnyone:
		for _, side := range []Side{PartySide, TroopSide} {
			for _, idx := range r.livingIndices(side) {
				if !(side == actor.Side && idx == actor.Index) {
					pool = append(pool, Ref{Side: side, Index: idx})
				}
			}
		}
		if len(pool) == 0 {
			pool = append(pool, actor)
		}
	}
	if len(pool) == 0 {
		return Ref{}, false
	}
	return pool[r.RNG.Intn(len(pool))], true
}

func (r *Runner) livingIndices(side Side) []int {
	var out []int
	for i, f := range r.side(side) {
		if f.Alive {
			out = append(out, i)
		}
	}
	return out
}

func unaffordableResource(actor *Fighter, act Action) (string, bool) {
	if actor == nil {
		return "mp", false
	}
	if len(act.Costs) > 0 {
		for _, cost := range act.Costs {
			if cost.Amount <= 0 {
				continue
			}
			need := int(math.Ceil(cost.Amount))
			switch cost.Resource {
			case "mp":
				if actor.MP < need {
					return "mp", false
				}
			case "tp":
				if actor.TP < need {
					return "tp", false
				}
			case "hp":
				if actor.HP <= need {
					return "hp", false
				}
			default:
				if actor.Stats[cost.Resource] < cost.Amount {
					return cost.Resource, false
				}
			}
		}
		return "", true
	}
	if act.Cost > 0 && actor.MP < act.Cost {
		return "mp", false
	}
	return "", true
}

func canAffordCosts(actor *Fighter, act Action) bool {
	_, ok := unaffordableResource(actor, act)
	return ok
}

func (r *Runner) payCommandCosts(c *Command) bool {
	actor := r.fighter(c.Actor)
	if !canAffordCosts(actor, c.Action) {
		return false
	}
	if c.Action.ItemID != "" {
		if r.Bag == nil || r.Bag.Count(c.Action.ItemID) < 1 {
			return false
		}
		if err := r.Bag.Remove(c.Action.ItemID, 1); err != nil {
			return false
		}
	}
	if len(c.Action.Costs) > 0 {
		for _, cost := range c.Action.Costs {
			if cost.Amount <= 0 {
				continue
			}
			need := int(math.Ceil(cost.Amount))
			switch cost.Resource {
			case "mp":
				actor.MP -= need
			case "tp":
				actor.TP -= need
			case "hp":
				actor.HP -= need
			default:
				if actor.Stats != nil {
					actor.Stats[cost.Resource] -= cost.Amount
				}
			}
		}
	} else if c.Action.Cost > 0 {
		actor.MP -= c.Action.Cost
	}
	return true
}

func (r *Runner) costFailureEvents(c Command) []Event {
	if c.Action.ItemID != "" && (r.Bag == nil || r.Bag.Count(c.Action.ItemID) < 1) {
		return []Event{{Kind: NoItem, Actor: c.Actor, Action: c.Action.ID}}
	}
	res, ok := unaffordableResource(r.fighter(c.Actor), c.Action)
	if ok || res == "" {
		res = "mp"
	}
	return []Event{{Kind: NoMP, Actor: c.Actor, Resource: res}}
}

func (r *Runner) resolveTarget(events []Event, c Command, actor Fighter, target Ref) []Event {
	f := r.fighter(target)
	if f == nil {
		return events
	}
	if c.Action.Scope.hostile() || c.Action.HitType == rpgdata.HitPhysical || c.Action.HitType == rpgdata.HitMagical || c.Action.Accuracy > 0 || c.Action.HitFormula != "" {
		if !r.checkHit(c, actor, *f) {
			return append(events, Event{Kind: Missed, Actor: c.Actor, Target: target})
		}
	}
	if r.Rules.EmitActionEvents {
		events = append(events, Event{Kind: Hit, Actor: c.Actor, Target: target, Action: c.Action.ID})
	}

	dmgType := c.Action.DamageType
	if dmgType == "" {
		if c.Action.Scope.hostile() {
			dmgType = rpgdata.DamageHP
		} else {
			dmgType = rpgdata.DamageHPRecover
		}
	}

	switch dmgType {
	case rpgdata.DamageNone:
		// Effects only.
	case rpgdata.DamageHP, rpgdata.DamageHPDrain:
		events = r.applyHPDamage(events, c, actor, target, dmgType == rpgdata.DamageHPDrain)
	case rpgdata.DamageMP, rpgdata.DamageMPDrain:
		events = r.applyMPDamage(events, c, actor, target, dmgType == rpgdata.DamageMPDrain)
	case rpgdata.DamageHPRecover:
		events = r.applyHPRecover(events, c, actor, target)
	case rpgdata.DamageMPRecover:
		events = r.applyMPRecover(events, c, actor, target)
	}
	if r.Done() {
		return events
	}

	// Apply structured effects and AddState on living targets (revive heals only on dead-ally scopes, or remove_state).
	f = r.fighter(target)
	for _, ef := range c.Action.Effects {
		if !f.Alive && !(ef.Kind == rpgdata.EffectHeal && c.Action.Scope.deadOnly()) && ef.Kind != rpgdata.EffectRemoveState {
			continue
		}
		events = r.applySkillEffect(events, c.Actor, target, ef)
		if r.Done() {
			return events
		}
	}
	if f.Alive && c.Action.AddState != nil {
		r.applyState(&events, c.Actor, target, *c.Action.AddState)
	}
	return events
}

func (r *Runner) checkHit(c Command, actor, target Fighter) bool {
	if c.Action.HitType == rpgdata.HitCertain {
		return true
	}
	hitChance := 1.0
	if c.Action.HitFormula != "" {
		prob, isBool, ok, err := evalBoolOrChance(c.Action.HitFormula, actor, target, nil)
		if err == nil {
			if isBool {
				if !ok {
					return false
				}
				hitChance = 1
			} else {
				hitChance = prob
			}
		}
	} else if c.Action.Accuracy > 0 && c.Action.Accuracy < 1 {
		hitChance = c.Action.Accuracy
	} else if r.Rules.HitFormula != "" && (c.Action.HitType == rpgdata.HitPhysical || c.Action.HitType == rpgdata.HitMagical) {
		prob, isBool, ok, err := evalBoolOrChance(r.Rules.HitFormula, actor, target, nil)
		if err == nil {
			if isBool {
				if !ok {
					return false
				}
			} else {
				hitChance = prob
			}
		}
	} else if (c.Action.HitType == rpgdata.HitPhysical || c.Action.HitType == rpgdata.HitMagical) && actor.HitRate > 0 && actor.HitRate < 1 {
		hitChance = actor.HitRate
	}

	if hitChance < 1 && !r.RNG.Chance(hitChance) {
		return false
	}

	if c.Action.HitType == rpgdata.HitPhysical || c.Action.HitType == rpgdata.HitMagical {
		eva := target.Evasion
		if r.Rules.EvasionFormula != "" {
			prob, isBool, evaded, err := evalBoolOrChance(r.Rules.EvasionFormula, actor, target, nil)
			if err == nil {
				if isBool {
					if evaded {
						return false
					}
					eva = 0
				} else {
					eva = prob
				}
			}
		}
		if eva > 0 && (eva >= 1 || r.RNG.Chance(eva)) {
			return false
		}
	}
	return true
}

func (r *Runner) computeAmount(c Command, actor, target Fighter, isDamage bool) (int, bool) {
	power := c.Action.Power
	formulaApplied := false
	if c.Action.Formula != "" {
		if value, err := EvaluateFormula(c.Action.Formula, actor, target); err == nil {
			power = value
			formulaApplied = true
		}
	}
	var amount float64
	if !isDamage {
		amount = float64(max(power, 0))
	} else {
		if formulaApplied {
			amount = float64(max(power, 1))
		} else {
			amount = float64(max(power+actor.effectiveAttack()-target.effectiveDefense(), 1))
		}
	}

	if c.Action.Variance > 0 && amount > 0 {
		v := float64(min(c.Action.Variance, 100)) / 100.0
		factor := 1.0 + (r.RNG.Float64()*2.0-1.0)*v
		amount = math.Round(amount * factor)
		if isDamage {
			amount = max(amount, 1)
		} else {
			amount = max(amount, 0)
		}
	}

	if isDamage && c.Action.Element != "" {
		mult := r.elementMultiplier(c.Action.Element, target)
		amount = math.Round(amount * mult)
		if mult == 0 {
			return 0, false
		}
		if amount < 1 {
			amount = 1
		}
	}

	crit := false
	if isDamage && !c.Action.NoCrit {
		if c.Action.CritFormula != "" {
			prob, isBool, flag, err := evalBoolOrChance(c.Action.CritFormula, actor, target, nil)
			if err == nil {
				if isBool {
					crit = flag
				} else if prob > 0 && (prob >= 1 || r.RNG.Chance(prob)) {
					crit = true
				}
			}
		} else if r.Rules.CritFormula != "" {
			prob, isBool, flag, err := evalBoolOrChance(r.Rules.CritFormula, actor, target, nil)
			if err == nil {
				if isBool {
					crit = flag
				} else if prob > 0 && (prob >= 1 || r.RNG.Chance(prob)) {
					crit = true
				}
			}
		} else {
			critChance := clamp01(r.Rules.CriticalChance + actor.CritRate)
			if critChance > 0 && (critChance >= 1 || r.RNG.Chance(critChance)) {
				crit = true
			}
		}
		if crit {
			amount = math.Round(amount * r.Rules.effectiveCritMultiplier())
		}
	}
	return int(amount), crit
}

func (r *Runner) elementMultiplier(element string, target Fighter) float64 {
	if mult, ok := target.Elements[element]; ok {
		return max(mult, 0)
	}
	if chart, ok := r.Rules.ElementChart[element]; ok {
		best := 1.0
		found := false
		for _, targetElem := range slices.Sorted(maps.Keys(target.Elements)) {
			if m, ok := chart[targetElem]; ok {
				if !found {
					best = m
					found = true
				} else {
					best *= m
				}
			}
		}
		if found {
			return max(best, 0)
		}
	}
	return 1.0
}

func (r *Runner) applyHPDamage(events []Event, c Command, actor Fighter, target Ref, drain bool) []Event {
	f := r.fighter(target)
	d, crit := r.computeAmount(c, actor, *f, true)
	if d > 0 && f.HasState("guard") {
		d = max(d/2, 1)
	}
	dealt := min(d, f.HP)
	f.HP -= dealt
	events = append(events, Event{Kind: Damaged, Actor: c.Actor, Target: target, Amount: dealt, Element: c.Action.Element, Critical: crit})

	if drain && dealt > 0 {
		act := r.fighter(c.Actor)
		if act != nil && act.Alive {
			gain := dealt
			if maxHP := act.effectiveMaxHP(); maxHP > 0 {
				gain = min(gain, max(maxHP-act.HP, 0))
			}
			act.HP += gain
			events = append(events, Event{Kind: Healed, Actor: c.Actor, Target: c.Actor, Amount: gain})
		}
	}

	if f.HP > 0 {
		if dealt > 0 {
			events = r.checkRemoveOnDamage(events, target)
		}
		return events
	}
	f.Alive = false
	f.Gauge = 0
	f.GaugeReady = false
	events = append(events, Event{Kind: Defeated, Actor: c.Actor, Target: target})
	return append(events, r.checkEndStates()...)
}

func (r *Runner) applyMPDamage(events []Event, c Command, actor Fighter, target Ref, drain bool) []Event {
	f := r.fighter(target)
	d, crit := r.computeAmount(c, actor, *f, true)
	dealt := min(d, f.MP)
	f.MP -= dealt
	events = append(events, Event{Kind: Damaged, Actor: c.Actor, Target: target, Amount: dealt, Resource: "mp", Element: c.Action.Element, Critical: crit})
	if drain && dealt > 0 {
		act := r.fighter(c.Actor)
		if act != nil && act.Alive {
			gain := dealt
			if maxMP := act.effectiveMaxMP(); maxMP > 0 {
				gain = min(gain, max(maxMP-act.MP, 0))
			}
			act.MP += gain
			events = append(events, Event{Kind: Healed, Actor: c.Actor, Target: c.Actor, Amount: gain, Resource: "mp"})
		}
	}
	return events
}

func (r *Runner) applyHPRecover(events []Event, c Command, actor Fighter, target Ref) []Event {
	f := r.fighter(target)
	n, _ := r.computeAmount(c, actor, *f, false)
	wasDead := !f.Alive
	if maxHP := f.effectiveMaxHP(); maxHP > 0 {
		n = min(n, max(maxHP-f.HP, 0))
	}
	f.HP += n
	if wasDead && f.HP > 0 {
		f.Alive = true
		events = append(events, Event{Kind: Revived, Actor: c.Actor, Target: target, Amount: n})
	}
	return append(events, Event{Kind: Healed, Actor: c.Actor, Target: target, Amount: n})
}

func (r *Runner) applyMPRecover(events []Event, c Command, actor Fighter, target Ref) []Event {
	f := r.fighter(target)
	n, _ := r.computeAmount(c, actor, *f, false)
	if maxMP := f.effectiveMaxMP(); maxMP > 0 {
		n = min(n, max(maxMP-f.MP, 0))
	}
	f.MP += n
	return append(events, Event{Kind: Healed, Actor: c.Actor, Target: target, Amount: n, Resource: "mp"})
}

func (r *Runner) checkRemoveOnDamage(events []Event, target Ref) []Event {
	f := r.fighter(target)
	if f == nil || len(f.States) == 0 {
		return events
	}
	var keep []State
	for _, st := range f.States {
		if st.RemoveOnDamageChance > 0 && (st.RemoveOnDamageChance >= 1 || r.RNG.Chance(st.RemoveOnDamageChance)) {
			removeStateFromSheet(f, st.ID)
			events = append(events, Event{Kind: StateRemoved, Target: target, State: st.ID})
			continue
		}
		keep = append(keep, st)
	}
	f.States = keep
	return events
}

func (r *Runner) applySkillEffect(events []Event, actor, target Ref, ef rpgdata.SkillEffect) []Event {
	if ef.Chance > 0 && ef.Chance < 1 && !r.RNG.Chance(ef.Chance) {
		return events
	}
	f := r.fighter(target)
	if f == nil {
		return events
	}
	switch ef.Kind {
	case rpgdata.EffectHeal:
		pool := ef.Stat
		if pool == "" || pool == "hp" {
			wasDead := !f.Alive
			maxHP := f.effectiveMaxHP()
			gain := int(math.Round(ef.Amount + ef.Ratio*float64(maxHP)))
			gain = max(gain, 0)
			if maxHP > 0 {
				gain = min(gain, max(maxHP-f.HP, 0))
			}
			f.HP += gain
			if wasDead && f.HP > 0 {
				f.Alive = true
				events = append(events, Event{Kind: Revived, Actor: actor, Target: target, Amount: gain})
			}
			events = append(events, Event{Kind: Healed, Actor: actor, Target: target, Amount: gain})
		} else if pool == "mp" {
			maxMP := f.effectiveMaxMP()
			gain := int(math.Round(ef.Amount + ef.Ratio*float64(maxMP)))
			gain = max(gain, 0)
			if maxMP > 0 {
				gain = min(gain, max(maxMP-f.MP, 0))
			}
			f.MP += gain
			events = append(events, Event{Kind: Healed, Actor: actor, Target: target, Amount: gain, Resource: "mp"})
		} else if pool == "tp" {
			maxTP := f.MaxTP
			if maxTP <= 0 {
				maxTP = 100
			}
			gain := int(math.Round(ef.Amount + ef.Ratio*float64(maxTP)))
			gain = min(max(gain, 0), max(maxTP-f.TP, 0))
			f.TP += gain
			events = append(events, Event{Kind: Healed, Actor: actor, Target: target, Amount: gain, Resource: "tp"})
		}
	case rpgdata.EffectAddState:
		var st State
		if r.StateCatalog != nil {
			if def := r.StateCatalog.State(ef.State); def != nil {
				st = def.Instance(ef.Turns)
			}
		}
		if st.ID == "" {
			st = State{ID: ef.State, Turns: ef.Turns, Permanent: ef.Turns == 0}
		}
		r.applyState(&events, actor, target, st)
	case rpgdata.EffectRemoveState:
		if r.removeState(f, ef.State) {
			events = append(events, Event{Kind: StateRemoved, Actor: actor, Target: target, State: ef.State})
		}
	case rpgdata.EffectStatChange:
		turns := max(ef.Turns, 1)
		f.StatBuffs = append(f.StatBuffs, StatBuff{Stat: ef.Stat, Amount: ef.Amount, Ratio: ef.Ratio, Turns: turns})
		events = append(events, Event{Kind: StatChanged, Actor: actor, Target: target, Stat: ef.Stat, Amount: int(math.Round(ef.Amount))})
	}
	return events
}

func (r *Runner) applyState(events *[]Event, actor, target Ref, incoming State) {
	if incoming.ID == "" || (!incoming.Permanent && incoming.Turns <= 0) {
		return
	}
	f := r.fighter(target)
	if f == nil {
		return
	}
	st := cloneState(incoming)
	if st.Stacks <= 0 {
		st.Stacks = 1
	}
	for i := range f.States {
		if f.States[i].ID == st.ID {
			if f.States[i].Stacks <= 0 {
				f.States[i].Stacks = 1
			}
			maxStacks := max(f.States[i].MaxStacks, st.MaxStacks, 1)
			if maxStacks > 1 {
				f.States[i].MaxStacks = maxStacks
			}
			if st.Permanent {
				f.States[i].Permanent = true
				f.States[i].Turns = 0
			} else if !f.States[i].Permanent {
				f.States[i].Turns = max(f.States[i].Turns, st.Turns)
			}
			if f.States[i].Stacks < maxStacks {
				f.States[i].Stacks++
			}
			applyStateToSheet(f, f.States[i], r.StatsFile)
			*events = append(*events, Event{Kind: StateAdded, Actor: actor, Target: target, State: st.ID})
			return
		}
	}
	f.States = append(f.States, st)
	applyStateToSheet(f, st, r.StatsFile)
	*events = append(*events, Event{Kind: StateAdded, Actor: actor, Target: target, State: st.ID})
}

func (r *Runner) removeState(f *Fighter, stateID string) bool {
	if f == nil || len(f.States) == 0 {
		return false
	}
	removed := false
	var keep []State
	for _, st := range f.States {
		if st.ID == stateID {
			removed = true
			removeStateFromSheet(f, st.ID)
			continue
		}
		keep = append(keep, st)
	}
	f.States = keep
	return removed
}

// targets returns the fighters c's scope selects.
func (r *Runner) targets(c Command) []Ref {
	switch c.Action.Scope {
	case Self:
		return []Ref{c.Actor}
	case OneEnemy, OneAlly:
		side := c.Actor.Side
		if c.Action.Scope == OneEnemy {
			side = side.opponent()
		}
		ref := Ref{Side: side, Index: c.Target}
		if f := r.fighter(ref); f != nil && f.Alive {
			return []Ref{ref}
		}
		return nil
	case AllEnemies, AllAllies:
		side := c.Actor.Side
		if c.Action.Scope == AllEnemies {
			side = side.opponent()
		}
		var out []Ref
		for i, f := range r.side(side) {
			if f.Alive {
				out = append(out, Ref{Side: side, Index: i})
			}
		}
		return out
	case OneDeadAlly:
		ref := Ref{Side: c.Actor.Side, Index: c.Target}
		if f := r.fighter(ref); f != nil && !f.Alive {
			return []Ref{ref}
		}
		return nil
	case AllDeadAllies:
		var out []Ref
		for i, f := range r.side(c.Actor.Side) {
			if !f.Alive {
				out = append(out, Ref{Side: c.Actor.Side, Index: i})
			}
		}
		return out
	}
	return nil
}

// TryEscape attempts to flee the battle. On success, Escaped is set to true, battle-end states are cleared, and Escaped is emitted.
func (r *Runner) TryEscape() []Event {
	if r.Done() {
		return nil
	}
	if r.Rules.DisableEscape {
		return []Event{{Kind: EscapeFailed}}
	}
	var succeeded bool
	if r.Rules.EscapeFormula != "" {
		prob, isBool, flag, ok := r.evalEscapeFormula()
		if ok {
			if isBool {
				succeeded = flag
			} else if prob >= 1 {
				succeeded = true
			} else if prob <= 0 {
				succeeded = false
			} else {
				succeeded = r.RNG.Chance(prob)
			}
		} else {
			chance := r.Rules.effectiveEscapeChance()
			succeeded = chance >= 1 || (chance > 0 && r.RNG.Chance(chance))
		}
	} else {
		chance := r.Rules.effectiveEscapeChance()
		succeeded = chance >= 1 || (chance > 0 && r.RNG.Chance(chance))
	}
	if !succeeded {
		return []Event{{Kind: EscapeFailed}}
	}
	r.Escaped = true
	evs := r.clearBattleEndStates()
	return append(evs, Event{Kind: Escaped})
}

func (r *Runner) evalEscapeFormula() (prob float64, isBool bool, flag bool, ok bool) {
	extra := r.partyTroopVars()
	var a, b Fighter
	if len(r.Party) > 0 {
		a = r.Party[0]
	}
	if len(r.Troop) > 0 {
		b = r.Troop[0]
	}
	p, ib, fl, err := evalBoolOrChance(r.Rules.EscapeFormula, a, b, extra)
	if err != nil {
		return 0, false, false, false
	}
	return p, ib, fl, true
}

func (r *Runner) partyTroopVars() map[string]float64 {
	var pAgi, pHP, pCnt, tAgi, tHP, tCnt float64
	for _, f := range r.Party {
		if f.Alive {
			pAgi += float64(f.effectiveAgility())
			pHP += float64(f.HP)
			pCnt++
		}
	}
	for _, f := range r.Troop {
		if f.Alive {
			tAgi += float64(f.effectiveAgility())
			tHP += float64(f.HP)
			tCnt++
		}
	}
	avg := func(sum, cnt float64) float64 {
		if cnt == 0 {
			return 0
		}
		return sum / cnt
	}
	return map[string]float64{
		"party.agility": avg(pAgi, pCnt),
		"party.hp":      pHP,
		"party.count":   pCnt,
		"troop.agility": avg(tAgi, tCnt),
		"troop.hp":      tHP,
		"troop.count":   tCnt,
		"turn":          float64(r.Turn),
	}
}

func anyAlive(fs []Fighter) bool {
	for _, f := range fs {
		if f.Alive {
			return true
		}
	}
	return false
}

// Snapshot is a copy of a battle's mutable state, from Runner.Snapshot.
type Snapshot struct {
	// Version is SnapshotVersion (1).
	Version int `json:"version,omitempty" yaml:"version,omitempty"`
	// Party is the party's fighters.
	Party []Fighter `json:"party" yaml:"party"`
	// Troop is the troop's fighters.
	Troop []Fighter `json:"troop" yaml:"troop"`
	// Turn is the number of turns resolved.
	Turn int `json:"turn" yaml:"turn"`
	// Elapsed is the accumulated ATB time in ModeGauge.
	Elapsed time.Duration `json:"elapsed,omitempty" yaml:"elapsed,omitempty"`
	// Won reports whether the battle was won.
	Won bool `json:"won,omitempty" yaml:"won,omitempty"`
	// Lost reports whether the battle was lost.
	Lost bool `json:"lost,omitempty" yaml:"lost,omitempty"`
	// Escaped reports whether the party escaped.
	Escaped bool `json:"escaped,omitempty" yaml:"escaped,omitempty"`
	// RewardsClaimed reports whether victory rewards have been claimed.
	RewardsClaimed bool `json:"rewards_claimed,omitempty" yaml:"rewards_claimed,omitempty"`
	// FiredTroopEvents lists IDs of fired troop events in sorted order.
	FiredTroopEvents []string `json:"fired_troop_events,omitempty" yaml:"fired_troop_events,omitempty"`
	// LastTroopEventTurn records the most recent turn number each troop event fired.
	LastTroopEventTurn map[string]int `json:"last_troop_event_turn,omitempty" yaml:"last_troop_event_turn,omitempty"`
	// PartySheets captures stats.Sheet state for party members that have a Sheet attached.
	PartySheets []stats.Snapshot `json:"party_sheets,omitempty" yaml:"party_sheets,omitempty"`
	// TroopSheets captures stats.Sheet state for troop members that have a Sheet attached.
	TroopSheets []stats.Snapshot `json:"troop_sheets,omitempty" yaml:"troop_sheets,omitempty"`
	// PartyProgressions captures rpgdata.Progression state for party members that have Progression attached.
	PartyProgressions []rpgdata.ProgressionSnapshot `json:"party_progressions,omitempty" yaml:"party_progressions,omitempty"`
	// Commands captures FlowCommands state when an attached command list is running.
	Commands *flow.CommandsSnapshot `json:"commands,omitempty" yaml:"commands,omitempty"`
	// LootState captures LootRoller pity counters when a LootRoller is attached.
	LootState *loot.State `json:"loot_state,omitempty" yaml:"loot_state,omitempty"`
	// RNG is the state of the battle's stream.
	RNG random.State `json:"rng" yaml:"rng"`
}

// Snapshot returns a copy of r's mutable state.
func (r *Runner) Snapshot() Snapshot {
	snap := Snapshot{
		Version:        SnapshotVersion,
		Party:          clone(r.Party),
		Troop:          clone(r.Troop),
		Turn:           r.Turn,
		Elapsed:        r.Elapsed,
		Won:            r.Won,
		Lost:           r.Lost,
		Escaped:        r.Escaped,
		RewardsClaimed: r.RewardsClaimed,
		RNG:            r.RNG.State(),
	}
	if len(r.FiredTroopEvents) > 0 {
		fired := make([]string, 0, len(r.FiredTroopEvents))
		for k, v := range r.FiredTroopEvents {
			if v {
				fired = append(fired, k)
			}
		}
		slices.Sort(fired)
		if len(fired) > 0 {
			snap.FiredTroopEvents = fired
		}
	}
	if len(r.lastTroopEventTurn) > 0 {
		snap.LastTroopEventTurn = maps.Clone(r.lastTroopEventTurn)
	}
	snap.PartySheets = snapshotSheets(r.Party)
	snap.TroopSheets = snapshotSheets(r.Troop)
	snap.PartyProgressions = snapshotProgressions(r.Party)
	if r.FlowCommands != nil && r.FlowCommands.Running() {
		cs := r.FlowCommands.Snapshot()
		snap.Commands = &cs
	}
	if r.LootRoller != nil {
		ls := r.LootRoller.State()
		snap.LootState = &ls
	}
	return snap
}

func snapshotSheets(fs []Fighter) []stats.Snapshot {
	has := false
	for _, f := range fs {
		if f.Sheet != nil {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	out := make([]stats.Snapshot, len(fs))
	for i, f := range fs {
		if f.Sheet != nil {
			out[i] = f.Sheet.Snapshot()
		}
	}
	return out
}

func snapshotProgressions(fs []Fighter) []rpgdata.ProgressionSnapshot {
	has := false
	for _, f := range fs {
		if f.Progression != nil {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	out := make([]rpgdata.ProgressionSnapshot, len(fs))
	for i, f := range fs {
		if f.Progression != nil {
			out[i] = f.Progression.Snapshot()
		}
	}
	return out
}

// Restore replaces r's mutable state with a copy of s. It returns an error for a nil Runner, a Runner without a stream, or an unsupported snapshot version.
func (r *Runner) Restore(s Snapshot) error {
	if r == nil || r.RNG == nil {
		return errors.New("battle: Restore on a nil Runner or a Runner without a stream")
	}
	if s.Version != 0 && s.Version != SnapshotVersion {
		return fmt.Errorf("battle: unsupported snapshot version %d (want %d)", s.Version, SnapshotVersion)
	}
	prevParty := r.Party
	prevTroop := r.Troop
	r.Party = clone(s.Party)
	r.Troop = clone(s.Troop)
	for i := range r.Party {
		if i < len(prevParty) {
			r.Party[i].Sheet = prevParty[i].Sheet
			r.Party[i].Progression = prevParty[i].Progression
		}
		if i < len(s.PartySheets) && r.Party[i].Sheet != nil {
			if err := r.Party[i].Sheet.Restore(s.PartySheets[i]); err != nil {
				return fmt.Errorf("battle: restore party[%d] sheet: %w", i, err)
			}
		}
		if i < len(s.PartyProgressions) && r.Party[i].Progression != nil {
			if err := r.Party[i].Progression.Restore(s.PartyProgressions[i]); err != nil {
				return fmt.Errorf("battle: restore party[%d] progression: %w", i, err)
			}
		}
	}
	for i := range r.Troop {
		if i < len(prevTroop) {
			r.Troop[i].Sheet = prevTroop[i].Sheet
		}
		if i < len(s.TroopSheets) && r.Troop[i].Sheet != nil {
			if err := r.Troop[i].Sheet.Restore(s.TroopSheets[i]); err != nil {
				return fmt.Errorf("battle: restore troop[%d] sheet: %w", i, err)
			}
		}
	}
	r.Turn = s.Turn
	r.Elapsed = s.Elapsed
	r.Won = s.Won
	r.Lost = s.Lost
	r.Escaped = s.Escaped
	r.RewardsClaimed = s.RewardsClaimed
	if len(s.FiredTroopEvents) > 0 {
		r.FiredTroopEvents = make(map[string]bool, len(s.FiredTroopEvents))
		for _, id := range s.FiredTroopEvents {
			r.FiredTroopEvents[id] = true
		}
	} else {
		r.FiredTroopEvents = nil
	}
	if len(s.LastTroopEventTurn) > 0 {
		r.lastTroopEventTurn = maps.Clone(s.LastTroopEventTurn)
	} else {
		r.lastTroopEventTurn = nil
	}
	if r.FlowCommands != nil {
		cs := flow.CommandsSnapshot{Version: flow.CommandsSnapshotVersion}
		if s.Commands != nil {
			cs = *s.Commands
		}
		if err := r.FlowCommands.Restore(cs, nil); err != nil {
			return fmt.Errorf("battle: restore commands: %w", err)
		}
	}
	if s.LootState != nil && r.LootRoller != nil {
		if err := r.LootRoller.SetState(*s.LootState); err != nil {
			return fmt.Errorf("battle: restore loot state: %w", err)
		}
	}
	r.RNG.SetState(s.RNG)
	return nil
}
