package battle

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

// GuardAction returns the standard defensive Action that halves incoming HP damage for one turn.
func GuardAction() Action {
	return Action{
		ID:       "guard",
		Scope:    Self,
		Priority: 1000,
		Guard:    true,
	}
}

// EscapeAction returns an Action that attempts to flee the battle.
func EscapeAction() Action {
	return Action{
		ID:     "escape",
		Scope:  Self,
		Escape: true,
	}
}

// ActionFromSkill builds a battle Action from an rpgdata.Skill record.
func ActionFromSkill(s rpgdata.Skill) Action {
	scope, count, ok := s.ParseScope()
	actScope := Scope(s.Scope)
	targetCount := s.TargetCount
	if ok {
		actScope = Scope(scope)
		if scope == rpgdata.ScopeRandomEnemies {
			targetCount = count
		}
	}
	return Action{
		ID:          s.ID,
		Scope:       actScope,
		TargetCount: targetCount,
		Cost:        s.Cost,
		Costs:       s.EffectiveCosts(),
		HitType:     s.HitType,
		DamageType:  s.DamageType,
		Element:     s.Element,
		Variance:    s.Variance,
		NoCrit:      !s.Critical,
		Formula:     s.Formula,
		Effects:     slices.Clone(s.Effects),
	}
}

// ActionFromItem builds a battle Action that consumes one unit of item from Runner.Bag. When scope is empty, it defaults to OneEnemy for damage items, OneDeadAlly for revive items, and OneAlly for healing or recovery items.
func ActionFromItem(item inventory.ItemDef, scope Scope) Action {
	act := Action{
		ID:     item.ID,
		ItemID: item.ID,
		Scope:  scope,
	}
	switch {
	case item.Stats["damage"] > 0 || item.Stats["power"] > 0:
		act.DamageType = rpgdata.DamageHP
		act.Power = int(math.Round(max(item.Stats["damage"], item.Stats["power"])))
		if act.Scope == "" {
			act.Scope = OneEnemy
		}
	case item.Stats["mp_recover"] > 0:
		act.DamageType = rpgdata.DamageMPRecover
		act.Power = int(math.Round(item.Stats["mp_recover"]))
		if act.Scope == "" {
			act.Scope = OneAlly
		}
	case item.Stats["revive"] > 0:
		act.DamageType = rpgdata.DamageHPRecover
		act.Power = int(math.Round(item.Stats["revive"]))
		if act.Scope == "" {
			act.Scope = OneDeadAlly
		}
	case item.Stats["heal"] > 0:
		act.DamageType = rpgdata.DamageHPRecover
		act.Power = int(math.Round(item.Stats["heal"]))
		if act.Scope == "" {
			act.Scope = OneAlly
		}
	default:
		if act.Scope == "" {
			act.Scope = OneAlly
		}
	}
	return act
}

// FighterFromEnemy constructs a battle Fighter from an rpgdata.Enemy record.
func FighterFromEnemy(e rpgdata.Enemy) Fighter {
	st := make(map[string]float64, len(e.Stats)+3)
	for k, v := range e.Stats {
		st[k] = float64(v)
	}
	st["hp"] = float64(e.HP)
	if _, ok := st["attack"]; !ok {
		st["attack"] = float64(e.Attack)
	}
	if _, ok := st["defense"]; !ok {
		st["defense"] = float64(e.Defense)
	}
	mp := e.Stat("mp")
	return Fighter{
		ID:         e.ID,
		Name:       e.Name,
		HP:         e.HP,
		MaxHP:      e.HP,
		MP:         mp,
		MaxMP:      mp,
		Attack:     e.Stat("attack"),
		Defense:    e.Stat("defense"),
		Agility:    e.Stat("agility"),
		Alive:      e.HP > 0,
		Stats:      st,
		Experience: e.Experience,
		Gold:       e.Gold,
		Drops:      e.Drops,
		AI:         slices.Clone(e.Actions),
	}
}

// FighterFromActor constructs a battle Fighter for actorID in db using prog (or a new actor Progression when nil) and optional live stats.Sheet.
func FighterFromActor(db *rpgdata.Database, actorID string, prog *rpgdata.Progression, sheet *stats.Sheet) (Fighter, error) {
	if db == nil {
		return Fighter{}, errors.New("battle: nil rpgdata database")
	}
	actor := db.Actor(actorID)
	if actor == nil {
		return Fighter{}, fmt.Errorf("battle: unknown actor %q", actorID)
	}
	class := db.Class(actor.Class)
	if class == nil {
		return Fighter{}, fmt.Errorf("battle: actor %q references unknown class %q", actor.ID, actor.Class)
	}
	if prog == nil {
		var err error
		prog, err = rpgdata.NewActorProgression(db, actorID)
		if err != nil {
			return Fighter{}, err
		}
	}

	statMap := make(map[string]float64)
	for _, name := range class.StatNames() {
		statMap[name] = float64(class.StatAt(name, prog.Level))
	}
	if sheet != nil {
		for _, name := range sheet.Stats() {
			statMap[name] = sheet.Value(name)
		}
	}

	readStat := func(names ...string) int {
		for _, n := range names {
			if v, ok := statMap[n]; ok {
				return int(math.Round(v))
			}
		}
		return 0
	}

	maxHP := readStat("maxHP", "max_hp", "hp")
	maxMP := readStat("maxMP", "max_mp", "mp")
	var skills []string
	for _, learned := range class.Skills {
		if learned.Level <= prog.Level && !slices.Contains(skills, learned.ID) {
			skills = append(skills, learned.ID)
		}
	}

	return Fighter{
		ID:          actor.ID,
		Name:        actor.Name,
		HP:          maxHP,
		MaxHP:       maxHP,
		MP:          maxMP,
		MaxMP:       maxMP,
		Attack:      readStat("attack"),
		Defense:     readStat("defense"),
		Agility:     readStat("agility"),
		Alive:       maxHP > 0,
		Stats:       statMap,
		SkillIDs:    skills,
		Sheet:       sheet,
		Progression: prog,
	}, nil
}

// TroopFromRecord constructs the troop Fighter slice and cloned TroopEvent slice for troopID in db.
func TroopFromRecord(db *rpgdata.Database, troopID string) ([]Fighter, []rpgdata.TroopEvent, error) {
	if db == nil {
		return nil, nil, errors.New("battle: nil rpgdata database")
	}
	troop := db.Troop(troopID)
	if troop == nil {
		return nil, nil, fmt.Errorf("battle: unknown troop %q", troopID)
	}
	fighters := make([]Fighter, 0, len(troop.Members))
	for _, m := range troop.Members {
		en := db.Enemy(m.Enemy)
		if en == nil {
			return nil, nil, fmt.Errorf("battle: troop %q references unknown enemy %q", troopID, m.Enemy)
		}
		fighters = append(fighters, FighterFromEnemy(*en))
	}
	return fighters, slices.Clone(troop.Events), nil
}
