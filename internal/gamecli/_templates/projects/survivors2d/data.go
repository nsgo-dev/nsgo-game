package main

import (
	"embed"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/bullets"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/placeholder"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

// dataFS holds the game's data files, each YAML that a designer edits without touching Go: the stage and its spawn schedule (stage.yaml), the enemy kinds (enemies.yaml), the weapons and passives (weapons.yaml), the level-up draft pool (upgrades.yaml) and the bolt weapons' bullet patterns (patterns.yaml).
//
//go:embed data/*.yaml
var dataFS embed.FS

// Limits that keep a typo in a data file from making a run hold millions of things.
const (
	// maxEnemies is the most enemies alive at once; the stage's spawns maxLive may not exceed it.
	maxEnemies = 2000
	// maxGems is the most a stage's gems max may be.
	maxGems = 1000
	// maxEnemyRadius is the largest hit radius an enemy kind may have.
	maxEnemyRadius = 48
	// maxBlades is the most blades an orbit weapon may spin.
	maxBlades = 8
)

// gameData is everything the game loads once at startup to start runs.
type gameData struct {
	stage    *stageFile
	enemies  *enemiesFile
	weapons  *weaponsFile
	upgrades *loot.Pool
	patterns *bullets.File
	art      *art
}

// loadData reads every data file and checks that they agree with each other: the spawns name enemy kinds that exist and include a boss, every weapon and passive is in the draft pool with as many ranks as it has, an evolution requires its weapon at its last rank, and every bolt pattern exists and draws a frame the art has.
func loadData() (*gameData, error) {
	read := func(name string) ([]byte, error) { return dataFS.ReadFile("data/" + name) }
	d := &gameData{}
	var err error
	var raw []byte
	if raw, err = read("stage.yaml"); err == nil {
		d.stage, err = parseStage(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("data/stage.yaml: %w", err)
	}
	if raw, err = read("enemies.yaml"); err == nil {
		d.enemies, err = parseEnemies(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("data/enemies.yaml: %w", err)
	}
	if raw, err = read("weapons.yaml"); err == nil {
		d.weapons, err = parseWeapons(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("data/weapons.yaml: %w", err)
	}
	if raw, err = read("upgrades.yaml"); err == nil {
		d.upgrades, err = loot.ParsePool(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("data/upgrades.yaml: %w", err)
	}
	if raw, err = read("patterns.yaml"); err == nil {
		d.patterns, err = bullets.Parse(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("data/patterns.yaml: %w", err)
	}
	if d.art, err = loadArt(); err != nil {
		return nil, err
	}
	if err := d.check(); err != nil {
		return nil, err
	}
	return d, nil
}

// check checks what no single file can: that the files agree with each other.
func (d *gameData) check() error {
	boss := false
	for _, id := range d.stage.spawnedEnemies() {
		k, ok := d.enemies.kind(id)
		if !ok {
			return fmt.Errorf("data/stage.yaml: spawns enemy %q, which data/enemies.yaml does not define", id)
		}
		boss = boss || k.Role == roleBoss
	}
	if !boss {
		return fmt.Errorf("data/stage.yaml: spawns no enemy whose role is boss, so a run cannot be won")
	}
	start, ok := d.weapons.weapon(d.stage.Hero.Weapon)
	if !ok || start.Evolves != "" {
		return fmt.Errorf("data/stage.yaml: the hero's weapon %q is not a weapon of data/weapons.yaml that evolves nothing", d.stage.Hero.Weapon)
	}
	var pooled []string
	for _, o := range d.upgrades.Options {
		ranks, ok := d.weapons.ranks(o.ID)
		if !ok {
			return fmt.Errorf("data/upgrades.yaml: option %q is not a weapon or passive of data/weapons.yaml", o.ID)
		}
		if o.MaxRank != ranks {
			return fmt.Errorf("data/upgrades.yaml: option %q has maxRank %d, but data/weapons.yaml gives it %d ranks", o.ID, o.MaxRank, ranks)
		}
		pooled = append(pooled, o.ID)
		w, ok := d.weapons.weapon(o.ID)
		if !ok || w.Evolves == "" {
			continue
		}
		base, _ := d.weapons.weapon(w.Evolves)
		if !slices.ContainsFunc(o.Requires, func(r loot.Requirement) bool { return r.ID == base.ID && r.Rank == len(base.Ranks) }) {
			return fmt.Errorf("data/upgrades.yaml: evolution %q does not require %q at its last rank, %d", o.ID, base.ID, len(base.Ranks))
		}
	}
	for _, w := range d.weapons.Weapons {
		if !slices.Contains(pooled, w.ID) {
			return fmt.Errorf("data/upgrades.yaml: weapon %q is not in the pool", w.ID)
		}
		for i, r := range w.Ranks {
			if r.Pattern == "" {
				continue
			}
			p, ok := d.patterns.Pattern(r.Pattern)
			if !ok {
				return fmt.Errorf("data/weapons.yaml: weapon %q rank %d fires pattern %q, which data/patterns.yaml does not define", w.ID, i+1, r.Pattern)
			}
			if _, ok := d.art.effects.Frames[p.Frame]; p.Frame != "" && !ok {
				return fmt.Errorf("data/patterns.yaml: pattern %q draws frame %q, which the effects sheet does not have", p.Name, p.Frame)
			}
		}
	}
	for _, p := range d.weapons.Passives {
		if !slices.Contains(pooled, p.ID) {
			return fmt.Errorf("data/upgrades.yaml: passive %q is not in the pool", p.ID)
		}
	}
	return nil
}

// art is the sprite sheets of the placeholder pack the game draws with.
type art struct {
	hero, bat, slime, items, effects *sprite.Atlas
}

// loadArt loads the placeholder pack's sheets. Replace them with your own atlases (sprite.LoadAtlas), keeping the frame names the game uses, when you add art.
func loadArt() (*art, error) {
	a := &art{}
	for _, s := range []struct {
		name string
		dst  **sprite.Atlas
	}{{"player", &a.hero}, {"bat", &a.bat}, {"slime", &a.slime}, {"items", &a.items}, {"effects", &a.effects}} {
		atlas, err := placeholder.Sheet(s.name)
		if err != nil {
			return nil, fmt.Errorf("placeholder sheet %s: %w", s.name, err)
		}
		*s.dst = atlas
	}
	return a, nil
}
