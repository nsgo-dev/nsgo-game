package battle_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/battle"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// newDuel returns a hero against a slime. Accuracy 0 always hits and a CriticalChance of 0 never crits, so the fight draws no random numbers.
func newDuel() (*battle.Runner, []battle.Command) {
	party := []battle.Fighter{{ID: "hero", HP: 30, MaxHP: 30, Attack: 5, Agility: 10}}
	troop := []battle.Fighter{{ID: "slime", HP: 12, Attack: 2, Defense: 1, Agility: 3}}
	r := battle.New(party, troop, battle.Rules{}, random.New(42))
	attack := battle.Action{ID: "attack", Scope: battle.OneEnemy, Power: 4}
	commands := []battle.Command{
		{Actor: battle.Ref{Side: battle.TroopSide}, Action: attack},
		{Actor: battle.Ref{Side: battle.PartySide}, Action: attack},
	}
	return r, commands
}

// Resolve runs one turn: the faster hero acts first whatever the order of the commands, and the turn stops as soon as the troop falls.
func ExampleRunner_Resolve() {
	r, commands := newDuel()
	for !r.Won && !r.Lost {
		for _, e := range r.Resolve(commands) {
			fmt.Println("turn", r.Turn, e.Kind, e.Amount)
		}
	}
	fmt.Println("hero hp", r.Party[0].HP, "won", r.Won)
	// Output:
	// turn 1 damaged 8
	// turn 1 damaged 6
	// turn 2 damaged 4
	// turn 2 defeated 0
	// turn 2 won 0
	// hero hp 24 won true
}

// Snapshot copies a battle mid-fight and Restore rolls it back, random stream included.
func ExampleRunner_Snapshot() {
	r, commands := newDuel()
	snap := r.Snapshot()
	r.Resolve(commands)
	fmt.Println("after turn", r.Turn, "slime hp", r.Troop[0].HP)
	if err := r.Restore(snap); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("restored turn", r.Turn, "slime hp", r.Troop[0].HP)
	// Output:
	// after turn 1 slime hp 4
	// restored turn 0 slime hp 12
}

// EvaluateFormula computes an Action's Formula against attacker a and defender b, truncating the result to an int.
func ExampleEvaluateFormula() {
	a := battle.Fighter{ID: "hero", Attack: 5}
	b := battle.Fighter{ID: "slime", Defense: 1}
	for _, formula := range []string{"a.attack * 2 - b.defense", "(a.attack + 1) / 4", "a.speed"} {
		v, err := battle.EvaluateFormula(formula, a, b)
		fmt.Println(formula, "=", v, err != nil)
	}
	// Output:
	// a.attack * 2 - b.defense = 9 false
	// (a.attack + 1) / 4 = 1 false
	// a.speed = 0 true
}
