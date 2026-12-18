package battle_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/battle"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

func TestAllScopesAndValidation(t *testing.T) {
	party := []battle.Fighter{
		{ID: "p0", HP: 10, MaxHP: 20, Agility: 5},
		{ID: "p1", HP: 0, MaxHP: 20, Agility: 4},
		{ID: "p2", HP: 0, MaxHP: 20, Agility: 3},
	}
	troop := []battle.Fighter{
		{ID: "t0", HP: 10, MaxHP: 10},
		{ID: "t1", HP: 10, MaxHP: 10},
		{ID: "t2", HP: 0, MaxHP: 10},
	}
	r := battle.New(party, troop, battle.Rules{}, random.New(11))

	// ValidateCommand checks living/dead targets per scope.
	if err := r.ValidateCommand(battle.Command{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.Action{Scope: battle.OneEnemy}, Target: 2}); err == nil {
		t.Fatal("ValidateCommand accepted dead enemy for OneEnemy")
	}
	if err := r.ValidateCommand(battle.Command{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.Action{Scope: battle.OneDeadAlly}, Target: 0}); err == nil {
		t.Fatal("ValidateCommand accepted living ally for OneDeadAlly")
	}
	if err := r.ValidateCommand(battle.Command{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.Action{Scope: battle.OneDeadAlly}, Target: 1}); err != nil {
		t.Fatalf("ValidateCommand rejected dead ally for OneDeadAlly: %v", err)
	}

	// RandomEnemies hits TargetCount living enemies deterministically.
	evs := r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "barrage", Scope: battle.RandomEnemies, TargetCount: 3, Power: 2},
	}})
	dmgCount := 0
	for _, ev := range evs {
		if ev.Kind == battle.Damaged {
			dmgCount++
			if ev.Target.Index == 2 {
				t.Fatal("RandomEnemies targeted a defeated enemy")
			}
		}
	}
	if dmgCount != 3 {
		t.Fatalf("RandomEnemies damaged %d times, want 3", dmgCount)
	}

	// OneDeadAlly revives target 1.
	revEvs := r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "raise", Scope: battle.OneDeadAlly, Power: 7},
		Target: 1,
	}})
	if !r.Party[1].Alive || r.Party[1].HP != 7 || revEvs[0].Kind != battle.Revived {
		t.Fatalf("OneDeadAlly failed: party[1]=%+v events=%+v", r.Party[1], revEvs)
	}

	// AllDeadAllies revives remaining dead ally (p2) without over-reviving p1.
	allDeadEvs := r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "mass-raise", Scope: battle.AllDeadAllies, Power: 5},
	}})
	if !r.Party[2].Alive || r.Party[2].HP != 5 || r.Party[1].HP != 7 {
		t.Fatalf("AllDeadAllies unexpected state: party=%+v events=%+v", r.Party, allDeadEvs)
	}
}

func TestTurnOrderPriorityAndTies(t *testing.T) {
	r := battle.New(
		[]battle.Fighter{
			{ID: "p0", HP: 10, Agility: 5},
			{ID: "p1", HP: 10, Agility: 5},
		},
		[]battle.Fighter{
			{ID: "t0", HP: 10, Agility: 20},
		},
		battle.Rules{}, nil,
	)
	ordered := r.Order([]battle.Command{
		{Actor: battle.Ref{Side: battle.TroopSide, Index: 0}, Action: battle.Action{ID: "slow-prio"}},
		{Actor: battle.Ref{Side: battle.PartySide, Index: 1}, Action: battle.Action{ID: "fast-prio", Priority: 1}},
		{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.Action{ID: "guard"}, Priority: 2},
	})
	got := []string{ordered[0].Action.ID, ordered[1].Action.ID, ordered[2].Action.ID}
	want := []string{"guard", "fast-prio", "slow-prio"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Order = %v, want %v", got, want)
	}
}

func TestGaugeModeStepReadyActAndSnapshot(t *testing.T) {
	rules := battle.Rules{
		TurnMode:       battle.ModeGauge,
		GaugeMax:       100,
		GaugeBaseSpeed: 10,
	}
	r := battle.New(
		[]battle.Fighter{{ID: "fast", HP: 20, Attack: 6, Agility: 40}}, // speed = 50/s -> ready at 2.0s
		[]battle.Fighter{{ID: "slow", HP: 20, Attack: 4, Agility: 15}}, // speed = 25/s -> ready at 4.0s
		rules, random.New(5),
	)

	if ready := r.Step(1 * time.Second); len(ready) != 0 {
		t.Fatalf("ready at 1s = %+v, want empty", ready)
	}
	ready := r.Step(1 * time.Second)
	if !reflect.DeepEqual(ready, []battle.Ref{{Side: battle.PartySide, Index: 0}}) {
		t.Fatalf("ready at 2s = %+v, want party[0]", ready)
	}

	// Snapshot mid-battle in gauge mode, advance, then restore and replay identically.
	snap := r.Snapshot()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var loaded battle.Snapshot
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}

	runRest := func(runner *battle.Runner) [][]battle.Event {
		var out [][]battle.Event
		out = append(out, runner.Act(battle.Command{
			Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
			Action: battle.Action{ID: "slash", Scope: battle.OneEnemy, Power: 5, Variance: 15},
			Target: 0,
		}))
		runner.Step(2 * time.Second)
		out = append(out, runner.ResolveParty(nil))
		return out
	}

	other := battle.New(nil, nil, rules, random.New(99))
	if err := other.Restore(loaded); err != nil {
		t.Fatal(err)
	}
	evsA := runRest(r)
	evsB := runRest(other)
	if !reflect.DeepEqual(evsA, evsB) {
		t.Fatalf("gauge mode snapshot/restore diverged:\n%#v\n%#v", evsA, evsB)
	}
	if r.Troop[0].HP >= 20 || r.Party[0].HP >= 20 {
		t.Fatalf("expected mutual damage in gauge mode, got party=%+v troop=%+v", r.Party[0], r.Troop[0])
	}
}

func TestCombatMathElementsCostsItemsGuardAndEscape(t *testing.T) {
	cat, err := inventory.Parse([]byte(`version: 1
items:
  - id: potion
    name: Potion
    maxStack: 9
    stats:
      heal: 10
`))
	if err != nil {
		t.Fatal(err)
	}
	bag, err := inventory.NewContainer(cat, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("potion", 1); err != nil {
		t.Fatal(err)
	}

	rules := battle.Rules{
		EmitActionEvents:   true,
		CriticalMultiplier: 2,
		ElementChart: map[string]map[string]float64{
			"fire": {"ice": 2.0, "water": 0.5},
		},
		EscapeFormula: "party.agility > troop.agility",
	}
	r := battle.New(
		[]battle.Fighter{{ID: "mage", HP: 15, MaxHP: 20, MP: 10, MaxMP: 10, TP: 30, MaxTP: 100, Attack: 4, Agility: 8, Stats: map[string]float64{"magic": 10}}},
		[]battle.Fighter{
			{ID: "yeti", HP: 40, MaxHP: 40, Defense: 2, Agility: 3, Elements: map[string]float64{"ice": 1.0}},
			{ID: "pyro", HP: 20, MaxHP: 20, Elements: map[string]float64{"fire": 0.0}},
		},
		rules, random.New(3),
	)
	r.Bag = bag

	// Fire vs ice enemy via ElementChart + formula + TP/MP multi-cost + EmitActionEvents.
	evs := r.Resolve([]battle.Command{{
		Actor: battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{
			ID:      "fireball",
			Scope:   battle.OneEnemy,
			Formula: "a.magic * 2 - b.defense",
			Element: "fire",
			Costs: []ability.Cost{
				{Resource: "mp", Amount: 4},
				{Resource: "tp", Amount: 10},
			},
			NoCrit: true,
		},
		Target: 0,
	}})
	// Base: 10*2 - 2 = 18; fire->ice chart = 2.0 -> 36 damage.
	if r.Troop[0].HP != 4 || r.Party[0].MP != 6 || r.Party[0].TP != 20 {
		t.Fatalf("unexpected fireball result: troop0=%+v party0=%+v evs=%+v", r.Troop[0], r.Party[0], evs)
	}
	if evs[0].Kind != battle.Acted || evs[1].Kind != battle.Hit {
		t.Fatalf("expected Acted then Hit lifecycle events, got %+v", evs)
	}

	// Immune target deals 0 damage.
	r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "spark", Scope: battle.OneEnemy, Formula: "10", Element: "fire"},
		Target: 1,
	}})
	if r.Troop[1].HP != 20 {
		t.Fatalf("immune target took damage: %+v", r.Troop[1])
	}

	// Drain HP and MP.
	r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "siphon", Scope: battle.OneEnemy, Formula: "4", DamageType: rpgdata.DamageHPDrain, NoCrit: true},
		Target: 0,
	}})
	if r.Troop[0].Alive || r.Party[0].HP != 19 {
		t.Fatalf("hp_drain unexpected state: party0=%+v troop0=%+v", r.Party[0], r.Troop[0])
	}

	// Potion item succeeds once, then emits NoItem when bag is empty.
	potionDef, _ := cat.Item("potion")
	r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.ActionFromItem(potionDef, battle.Self),
	}})
	if r.Party[0].HP != 20 || bag.Count("potion") != 0 {
		t.Fatalf("potion item failed: hp=%d bag=%d", r.Party[0].HP, bag.Count("potion"))
	}
	noItemEvs := r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.ActionFromItem(potionDef, battle.Self),
	}})
	if len(noItemEvs) != 1 || noItemEvs[0].Kind != battle.NoItem {
		t.Fatalf("expected NoItem, got %+v", noItemEvs)
	}

	// Guard halves incoming damage on the same round because GuardAction has high priority.
	r.Resolve([]battle.Command{
		{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.GuardAction()},
		{Actor: battle.Ref{Side: battle.TroopSide, Index: 0}, Action: battle.Action{Scope: battle.OneEnemy, Power: 10}, Target: 0},
	})
	// Troop[0] is defeated, so let's test Guard against Troop[1] (Attack: 0, Power: 10 -> 10 dmg / 2 = 5).
	r.Resolve([]battle.Command{
		{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.GuardAction()},
		{Actor: battle.Ref{Side: battle.TroopSide, Index: 1}, Action: battle.Action{Scope: battle.OneEnemy, Power: 10}, Target: 0},
	})
	if r.Party[0].HP != 15 {
		t.Fatalf("guard did not halve damage: party0 HP = %d, want 15", r.Party[0].HP)
	}

	// Escape succeeds using EscapeFormula (party.agility > troop.agility) and removes battle-end states.
	escEvs := r.Resolve([]battle.Command{{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.EscapeAction()}})
	if !r.Escaped || !r.Done() || escEvs[len(escEvs)-1].Kind != battle.Escaped {
		t.Fatalf("escape failed: escaped=%v events=%+v", r.Escaped, escEvs)
	}
}

func TestStateCatalogRestrictionsStacksAndStatsSheet(t *testing.T) {
	sf, err := stats.Parse([]byte(`version: 1
stats:
  - name: attack
    base: 10
effects:
  - name: frenzy
    modifiers:
      - stat: attack
        op: add
        value: 5
`))
	if err != nil {
		t.Fatal(err)
	}
	statesDoc, err := battle.ParseStates([]byte(`version: 1
states:
  - id: poison
    turns: 3
    maxStacks: 2
    hpTick: -2
    removeAtBattleEnd: true
  - id: sleep
    restriction: cannot_act
    priority: 10
    turns: 2
    removeOnDamageChance: 1.0
  - id: confuse
    restriction: attack_ally
    priority: 5
    turns: 2
    effect: frenzy
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := statesDoc.ValidateRefs(sf); err != nil {
		t.Fatal(err)
	}

	sheet, err := sf.NewSheet()
	if err != nil {
		t.Fatal(err)
	}
	r := battle.New(
		[]battle.Fighter{
			{ID: "hero", HP: 30, MaxHP: 30, Attack: 10, Agility: 10, Sheet: sheet},
			{ID: "ally", HP: 30, MaxHP: 30, Agility: 5},
		},
		[]battle.Fighter{{ID: "slime", HP: 40, MaxHP: 40, Agility: 1}},
		battle.Rules{}, random.New(7),
	)
	r.StateCatalog = statesDoc
	r.StatsFile = sf

	// Apply poison twice to stack to 2, plus confuse (which grants frenzy effect +5 attack on Sheet).
	r.Resolve([]battle.Command{{
		Actor: battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{
			Scope:      battle.OneAlly,
			DamageType: rpgdata.DamageNone,
			Effects: []rpgdata.SkillEffect{
				{Kind: rpgdata.EffectAddState, State: "poison"},
				{Kind: rpgdata.EffectAddState, State: "poison"},
				{Kind: rpgdata.EffectAddState, State: "confuse"},
			},
		},
		Target: 0,
	}})
	if got := sheet.Value("attack"); got != 15 {
		t.Fatalf("sheet attack with frenzy state = %v, want 15", got)
	}

	// Next turn: 2 stacks of poison deal 4 damage; confuse (attack_ally) forces hero to attack ally[1].
	evs := r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{Scope: battle.OneEnemy, Power: 5},
		Target: 0,
	}})
	if r.Party[0].HP != 26 || r.Party[1].HP >= 30 || r.Troop[0].HP != 40 {
		t.Fatalf("expected poison stack dmg (4) and confused attack on ally: party=%+v troop=%+v evs=%+v", r.Party, r.Troop, evs)
	}

	// Add sleep (priority 10 > confuse priority 5): hero is blocked; then enemy hits hero and wakes sleep (RemoveOnDamageChance=1).
	r.Resolve([]battle.Command{
		{
			Actor:  battle.Ref{Side: battle.TroopSide, Index: 0},
			Action: battle.Action{Scope: battle.OneEnemy, Power: 2, Effects: []rpgdata.SkillEffect{{Kind: rpgdata.EffectAddState, State: "sleep"}}},
			Target: 0,
		},
	})
	blockedEvs := r.Resolve([]battle.Command{
		{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: battle.Action{Scope: battle.OneEnemy, Power: 5}, Target: 0},
		{Actor: battle.Ref{Side: battle.TroopSide, Index: 0}, Action: battle.Action{Scope: battle.OneEnemy, Power: 2}, Target: 0},
	})
	if !hasBattleEvent(blockedEvs, battle.StateBlocked) || !hasBattleEvent(blockedEvs, battle.StateRemoved) {
		t.Fatalf("expected StateBlocked and wake StateRemoved, got %+v", blockedEvs)
	}
	if r.Party[0].HasState("sleep") {
		t.Fatal("sleep should have been removed on damage")
	}
}

func TestAITroopEventsFlowCommandsRewardsAndRPGDataHelpers(t *testing.T) {
	db, err := rpgdata.Parse([]byte(`version: 1
classes:
  - id: hero
    name: Hero
    maxLevel: 5
    levelXP: 10
    stats:
      maxHP: [25, 35]
      mp: [10, 14]
      attack: [8, 12]
      defense: [3, 5]
      agility: [7, 9]
    skills:
      - id: slash
        level: 1
      - id: nova
        level: 2
actors:
  - id: ren
    name: Ren
    class: hero
    level: 1
skills:
  - id: slash
    name: Slash
    scope: one_enemy
    formula: a.attack * 2 - b.defense
    critical: true
  - id: nova
    name: Nova
    scope: all_enemies
    formula: a.attack * 3
    cost: 4
  - id: sting
    name: Sting
    scope: one_enemy
    formula: a.attack - b.defense
enemies:
  - id: boss
    name: Boss
    hp: 30
    attack: 6
    defense: 2
    experience: 15
    gold: 25
    drops: boss-drops
    stats:
      agility: 4
    actions:
      - skill: sting
        weight: 10
        condition:
          kind: always
troops:
  - id: boss-fight
    members:
      - enemy: boss
        x: 0
        y: 0
    events:
      - id: half-hp
        once: true
        condition:
          kind: hp_ratio
          minRatio: 0
          maxRatio: 0.6
        script: boss-taunt
`))
	if err != nil {
		t.Fatal(err)
	}

	lootDoc, err := loot.Parse([]byte(`version: 1
tables:
  - name: boss-drops
    guaranteed:
      - item: fang
        count: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	lootLib, err := loot.New(lootDoc)
	if err != nil {
		t.Fatal(err)
	}

	sf, err := stats.Parse([]byte(`version: 1
stats:
  - name: maxHP
    base: 25
  - name: mp
    base: 10
  - name: attack
    base: 8
  - name: defense
    base: 3
  - name: agility
    base: 7
`))
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := sf.NewSheet()
	if err != nil {
		t.Fatal(err)
	}

	hero, err := battle.FighterFromActor(db, "ren", nil, sheet)
	if err != nil {
		t.Fatal(err)
	}
	troop, troopEvents, err := battle.TroopFromRecord(db, "boss-fight")
	if err != nil {
		t.Fatal(err)
	}

	varsDoc, err := flow.ParseVars([]byte("version: 1\nvars:\n  - name: taunted\n    kind: bool\n"))
	if err != nil {
		t.Fatal(err)
	}
	vars, err := flow.NewVars(varsDoc)
	if err != nil {
		t.Fatal(err)
	}
	setTaunted, err := flow.NewSetCommand("taunted", true)
	if err != nil {
		t.Fatal(err)
	}
	tauntList := []flow.EventCommand{
		{Set: &setTaunted},
		{Say: &flow.SayCommand{Text: "Enough!"}},
	}
	var said []string
	cmds := flow.NewCommands(flow.CommandsOptions{
		Vars: vars,
		Lists: map[string][]flow.EventCommand{
			"boss-taunt": tauntList,
		},
		OnSay: func(s flow.SayCommand) bool {
			said = append(said, s.Text)
			return false
		},
	})

	r := battle.New([]battle.Fighter{hero}, troop, battle.Rules{}, random.New(19))
	r.Database = db
	r.TroopEvents = troopEvents
	r.FlowCommands = cmds
	r.LootLibrary = lootLib

	slash := battle.ActionFromSkill(*db.Skill("slash"))

	// Turn 1: Hero deals ~14 dmg (Boss HP -> 16, ratio 16/30 = 0.533 <= 0.6), firing troop event mid-battle!
	evs1 := r.ResolveParty([]battle.Command{{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: slash, Target: 0}})
	taunted, _ := vars.Bool("taunted")
	if !hasBattleEvent(evs1, battle.TroopEventTriggered) || !taunted || len(said) != 1 {
		t.Fatalf("troop event did not run flow commands: evs=%+v taunted=%v said=%v", evs1, taunted, said)
	}
	if !cmds.Running() || cmds.Waiting() != flow.WaitSay {
		t.Fatalf("expected FlowCommands paused on WaitSay, running=%v wait=%v", cmds.Running(), cmds.Waiting())
	}

	// Snapshot mid-battle with active FlowCommands wait, then restore into a second Runner.
	snap := r.Snapshot()
	otherCmds := flow.NewCommands(flow.CommandsOptions{
		Vars: vars,
		Lists: map[string][]flow.EventCommand{
			"boss-taunt": tauntList,
		},
	})
	other := battle.New([]battle.Fighter{{Sheet: sheet, Progression: hero.Progression}}, nil, battle.Rules{}, random.New(1))
	other.FlowCommands = otherCmds
	if err := other.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if !otherCmds.Running() || otherCmds.Waiting() != flow.WaitSay || !other.FiredTroopEvents["half-hp"] {
		t.Fatalf("restored flow command or fired event state lost: running=%v wait=%v fired=%v", otherCmds.Running(), otherCmds.Waiting(), other.FiredTroopEvents)
	}

	if err := cmds.Continue(); err != nil {
		t.Fatal(err)
	}
	_, _ = cmds.Update(0)

	// Turn 2+: Finish off the boss and claim rewards.
	for !r.Done() {
		r.ResolveParty([]battle.Command{{Actor: battle.Ref{Side: battle.PartySide, Index: 0}, Action: slash, Target: 0}})
	}
	if !r.Won {
		t.Fatalf("expected victory, runner=%+v", r)
	}

	rw, err := r.ClaimRewards()
	if err != nil {
		t.Fatal(err)
	}
	if rw.Experience != 15 || rw.Gold != 25 || len(rw.Drops) != 1 || rw.Drops[0].Item != "fang" {
		t.Fatalf("unexpected rewards: %+v", rw)
	}
	if len(rw.LevelUps) != 1 || rw.LevelUps[0].Level != 2 || !reflect.DeepEqual(rw.LevelUps[0].SkillsLearned, []string{"nova"}) {
		t.Fatalf("unexpected level-ups: %+v", rw.LevelUps)
	}
	if sheet.Value("attack") != 12 {
		t.Fatalf("sheet attack after level up = %v, want 12", sheet.Value("attack"))
	}
	// Claiming rewards a second time is a no-op.
	rw2, err := r.ClaimRewards()
	if err != nil || rw2.Experience != 0 || rw2.Gold != 0 || len(rw2.Drops) != 0 {
		t.Fatalf("second ClaimRewards should be empty, got %+v, %v", rw2, err)
	}
}

func TestRegressionEdgeCases(t *testing.T) {
	// 1. Live HP/MP in formulas are not overwritten by initial f.Stats["hp"]/["mp"].
	en := rpgdata.Enemy{ID: "orc", Name: "Orc", HP: 30, Attack: 5, Defense: 0}
	r := battle.New(
		[]battle.Fighter{{ID: "hero", HP: 20, MaxHP: 20, MP: 10, MaxMP: 10, Stats: map[string]float64{"hp": 999, "mp": 999}}},
		[]battle.Fighter{battle.FighterFromEnemy(en)},
		battle.Rules{}, random.New(1),
	)
	r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "chip", Scope: battle.OneEnemy, Formula: "10"},
		Target: 0,
	}})
	// Troop[0] HP is now 20, even though FighterFromEnemy populated Stats["hp"] = 30.
	r.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "execute", Scope: battle.OneEnemy, Formula: "b.hp - 5"},
		Target: 0,
	}})
	if r.Troop[0].HP != 5 {
		t.Fatalf("formula b.hp used stale Stats[hp]: troop0.HP = %d, want 5", r.Troop[0].HP)
	}

	// 2. Snapshot/Restore preserves per-turn troop event deduplication and resets FlowCommands when snap.Commands == nil.
	var fires int
	cmds := flow.NewCommands(flow.CommandsOptions{
		Lists: map[string][]flow.EventCommand{
			"taunt": {{Say: &flow.SayCommand{Text: "Hold!"}}},
		},
		OnSay: func(flow.SayCommand) bool { return false },
	})
	tr := battle.New(
		[]battle.Fighter{{ID: "h", HP: 20}},
		[]battle.Fighter{{ID: "e", HP: 20}},
		battle.Rules{TurnMode: battle.ModeGauge}, random.New(2),
	)
	tr.TroopEvents = []rpgdata.TroopEvent{{
		ID:        "turn1-repeat",
		Once:      false,
		Condition: rpgdata.ActionCondition{Kind: rpgdata.ConditionHPRatio, MinRatio: 0, MaxRatio: 1},
		Script:    "taunt",
	}}
	tr.FlowCommands = cmds
	preSnap := tr.Snapshot()
	tr.Step(10 * time.Second)
	evs := tr.Act(battle.Command{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "tap", Scope: battle.OneEnemy, Power: 1},
		Target: 0,
	})
	for _, ev := range evs {
		if ev.Kind == battle.TroopEventTriggered {
			fires++
		}
	}
	if fires != 1 || !cmds.Running() {
		t.Fatalf("expected 1 troop event fire and running FlowCommands, fires=%d running=%v", fires, cmds.Running())
	}
	midSnap := tr.Snapshot()
	if err := tr.Restore(midSnap); err != nil {
		t.Fatal(err)
	}
	if extra := tr.CheckTroopEvents(); len(extra) != 0 {
		t.Fatalf("non-Once troop event refired in the same turn after Restore: %+v", extra)
	}
	if err := tr.Restore(preSnap); err != nil {
		t.Fatal(err)
	}
	if cmds.Running() {
		t.Fatal("Restore with nil Commands left future FlowCommands running")
	}

	// 3. NoMP reports the actual unaffordable resource; dead enemies are not revived by EffectHeal;
	//    ready gauge is cleared on defeat; and extreme negative StatBuff ratio keeps MaxHP capped >= 1.
	r2 := battle.New(
		[]battle.Fighter{{ID: "h", HP: 20, MaxHP: 20, MP: 10, TP: 5, Agility: 20}},
		[]battle.Fighter{{ID: "e", HP: 5, MaxHP: 20, Agility: 1, Gauge: 100, GaugeReady: true}},
		battle.Rules{TurnMode: battle.ModeGauge}, random.New(3),
	)
	r2.Step(10 * time.Second)
	costEvs := r2.Act(battle.Command{
		Actor: battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{
			ID:    "combo",
			Scope: battle.OneEnemy,
			Power: 1,
			Costs: []ability.Cost{{Resource: "mp", Amount: 5}, {Resource: "tp", Amount: 20}},
		},
		Target: 0,
	})
	if len(costEvs) != 1 || costEvs[0].Kind != battle.NoMP || costEvs[0].Resource != "tp" {
		t.Fatalf("expected NoMP for tp, got %+v", costEvs)
	}
	r2.Step(10 * time.Second)
	r2.Act(battle.Command{
		Actor: battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{
			ID:      "finisher",
			Scope:   battle.OneEnemy,
			Power:   10,
			Effects: []rpgdata.SkillEffect{{Kind: rpgdata.EffectHeal, Amount: 10}},
		},
		Target: 0,
	})
	if r2.Troop[0].Alive || r2.Troop[0].GaugeReady || r2.Troop[0].Gauge != 0 {
		t.Fatalf("killed enemy should stay dead with cleared gauge, got %+v", r2.Troop[0])
	}

	// 4. MaxStacks is preserved when reapplying without repeating MaxStacks, and negative StatBuff ratio does not uncap MaxHP.
	r3 := battle.New(
		[]battle.Fighter{{ID: "h", HP: 5, MaxHP: 20, States: []battle.State{{ID: "poison", Turns: 3, MaxStacks: 3, HPTick: -1}}, StatBuffs: []battle.StatBuff{{Stat: "maxHP", Ratio: -2.0, Turns: 3}}}},
		[]battle.Fighter{{ID: "e", HP: 20, MaxHP: 20}},
		battle.Rules{}, random.New(4),
	)
	r3.Resolve([]battle.Command{{
		Actor:  battle.Ref{Side: battle.PartySide, Index: 0},
		Action: battle.Action{ID: "heal-self", Scope: battle.Self, Power: 100, AddState: &battle.State{ID: "poison", Turns: 2}},
	}})
	if r3.Party[0].HP > 20 || r3.Party[0].States[0].Stacks != 2 || r3.Party[0].States[0].MaxStacks != 3 {
		t.Fatalf("unexpected HP cap or state stack behavior: party0=%+v", r3.Party[0])
	}
}

func hasBattleEvent(events []battle.Event, kind battle.EventKind) bool {
	for _, ev := range events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

func TestClaimRewardsUnknownDropTableChangesNothing(t *testing.T) {
	lootDoc, err := loot.Parse([]byte("version: 1\ntables:\n  - name: chest\n    entries:\n      - item: coin\n        weight: 1\n      - item: gem\n        weight: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	lootLib, err := loot.New(lootDoc)
	if err != nil {
		t.Fatal(err)
	}
	r := battle.New(
		[]battle.Fighter{{ID: "hero", HP: 10}},
		[]battle.Fighter{{ID: "a", HP: 0, Experience: 5, Drops: "chest"}, {ID: "b", HP: 0, Experience: 5, Drops: "missing"}},
		battle.Rules{}, random.New(4),
	)
	r.Won = true
	r.LootLibrary = lootLib
	before := r.RNG.State()
	if _, err := r.ClaimRewards(); !errors.Is(err, loot.ErrUnknownTable) {
		t.Fatalf("ClaimRewards error = %v, want loot.ErrUnknownTable", err)
	}
	if r.RewardsClaimed || r.RNG.State() != before {
		t.Fatalf("a failed ClaimRewards changed state: claimed=%v rng moved=%v", r.RewardsClaimed, r.RNG.State() != before)
	}
}

func TestTroopEscapeIsRefused(t *testing.T) {
	r := battle.New([]battle.Fighter{{ID: "hero", HP: 10}}, []battle.Fighter{{ID: "slime", HP: 10}}, battle.Rules{EscapeChance: 1}, random.New(5))
	cmd := battle.Command{Actor: battle.Ref{Side: battle.TroopSide, Index: 0}, Action: battle.EscapeAction()}
	if err := r.ValidateCommand(cmd); err == nil {
		t.Fatal("ValidateCommand accepted an escape command from a troop fighter")
	}
	r.Resolve([]battle.Command{cmd})
	if r.Escaped || r.Done() {
		t.Fatalf("a troop escape command ended the battle: escaped=%v", r.Escaped)
	}
}

func TestTroopEventsRunOneScriptAtATimeAndReportErrors(t *testing.T) {
	var said []string
	cmds := flow.NewCommands(flow.CommandsOptions{
		Lists: map[string][]flow.EventCommand{
			"first":  {{Say: &flow.SayCommand{Text: "first"}}},
			"second": {{Say: &flow.SayCommand{Text: "second"}}},
		},
		OnSay: func(s flow.SayCommand) bool {
			said = append(said, s.Text)
			return false
		},
	})
	always := rpgdata.ActionCondition{Kind: rpgdata.ConditionHPRatio, MinRatio: 0, MaxRatio: 1}
	r := battle.New([]battle.Fighter{{ID: "hero", HP: 10}}, []battle.Fighter{{ID: "slime", HP: 10, MaxHP: 10}}, battle.Rules{}, random.New(6))
	r.FlowCommands = cmds
	r.TroopEvents = []rpgdata.TroopEvent{
		{ID: "e1", Once: true, Condition: always, Script: "first"},
		{ID: "e2", Once: true, Condition: always, Script: "second"},
		{ID: "bad", Once: true, Condition: always, Script: "missing"},
	}

	evs := r.CheckTroopEvents()
	if len(evs) != 1 || evs[0].Kind != battle.TroopEventTriggered || evs[0].EventID != "e1" {
		t.Fatalf("first check events = %+v, want only e1 triggered", evs)
	}
	if !reflect.DeepEqual(said, []string{"first"}) || r.FiredTroopEvents["e2"] {
		t.Fatalf("e2 replaced the running e1 script: said=%v fired=%v", said, r.FiredTroopEvents)
	}

	if err := cmds.Continue(); err != nil {
		t.Fatal(err)
	}
	if _, err := cmds.Update(0); err != nil {
		t.Fatal(err)
	}
	r.Turn++
	evs = r.CheckTroopEvents()
	if len(evs) != 1 || evs[0].EventID != "e2" || !reflect.DeepEqual(said, []string{"first", "second"}) {
		t.Fatalf("second check events = %+v said=%v, want e2 triggered after e1 finished", evs, said)
	}

	if err := cmds.Continue(); err != nil {
		t.Fatal(err)
	}
	if _, err := cmds.Update(0); err != nil {
		t.Fatal(err)
	}
	r.Turn++
	evs = r.CheckTroopEvents()
	if len(evs) != 1 || evs[0].Kind != battle.TroopEventFailed || evs[0].EventID != "bad" || evs[0].Error == "" || !r.FiredTroopEvents["bad"] {
		t.Fatalf("third check events = %+v, want a TroopEventFailed for the unknown list", evs)
	}
}
