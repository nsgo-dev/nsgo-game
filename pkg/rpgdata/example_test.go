package rpgdata_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
)

// meadow is a small database: one class with a level curve and two skills, an actor of that class and a troop of one enemy.
const meadow = `version: 1
classes:
  - id: warrior
    name: Warrior
    maxLevel: 5
    levelXP: 10
    stats:
      attack: [5, 7, 9]
    skills:
      - id: slash
        level: 1
      - id: power_strike
        level: 3
actors:
  - id: aria
    name: Aria
    class: warrior
skills:
  - id: slash
    name: Slash
    scope: one_enemy
    formula: a.attack * 2 - b.defense
  - id: power_strike
    name: Power Strike
    scope: one_enemy
    formula: a.attack * 3 - b.defense
    cost: 4
enemies:
  - id: slime
    name: Slime
    hp: 12
    experience: 35
troops:
  - id: slimes
    members:
      - enemy: slime
        x: 0
        y: 0
`

// Parse checks every ID and cross-reference; an actor then levels up from the experience an enemy gives, learning its class's skills.
func ExampleParse() {
	db, err := rpgdata.Parse([]byte(meadow))
	if err != nil {
		fmt.Println(err)
		return
	}
	actor := db.Actors[0]
	class := db.Class(actor.Class)
	p := rpgdata.NewProgression(actor.Level, class.MaxLevel, class.LevelXP)
	fmt.Println(actor.Name, "level", p.Level, "attack", class.StatAt("attack", p.Level), "skills", class.SkillsLearnedAt(1))
	for _, level := range p.AddExperience(db.Enemy("slime").Experience) {
		fmt.Println("reached level", level, "attack", class.StatAt("attack", level), "learned", class.SkillsLearnedAt(level))
	}
	fmt.Println("experience", p.Experience, "of", p.NeedForNext())
	// Output:
	// Aria level 1 attack 5 skills [slash]
	// reached level 2 attack 7 learned []
	// reached level 3 attack 9 learned [power_strike]
	// experience 5 of 30
}

// Parse refuses a database whose references name records that do not exist.
func ExampleParse_unknownReference() {
	_, err := rpgdata.Parse([]byte("version: 1\nenemies:\n  - id: slime\n    name: Slime\n    hp: 12\ntroops:\n  - id: pair\n    members:\n      - enemy: bat\n        x: 0\n        y: 0\n"))
	fmt.Println("refused:", err != nil)
	// Output:
	// refused: true
}

// At the level cap a Progression stops leveling and keeps the experience it gathers.
func ExampleProgression_AddExperience() {
	p := rpgdata.NewProgression(4, 5, 10)
	fmt.Println("levels", p.AddExperience(100))
	fmt.Println("level", p.Level, "experience", p.Experience, "need", p.NeedForNext())
	// Output:
	// levels [5]
	// level 5 experience 60 need 0
}
