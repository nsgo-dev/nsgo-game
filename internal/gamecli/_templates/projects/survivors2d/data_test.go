package main

import (
	"bytes"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/bullets"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
)

// update makes TestDataFilesAreCanonical rewrite the data files in the form their encoders write: go tool nsgo test . -- -run TestDataFilesAreCanonical -update.
var update = flag.Bool("update", false, "rewrite data/*.yaml in their canonical form")

// TestDataFilesAreCanonical checks that every data file loads and is in the form its encoder writes, so an edit that a tool saves back changes nothing else in review.
func TestDataFilesAreCanonical(t *testing.T) {
	d, err := loadData()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		encode func() ([]byte, error)
	}{
		{"stage.yaml", func() ([]byte, error) { return encodeStage(d.stage) }},
		{"enemies.yaml", func() ([]byte, error) { return encodeEnemies(d.enemies) }},
		{"weapons.yaml", func() ([]byte, error) { return encodeWeapons(d.weapons) }},
		{"upgrades.yaml", func() ([]byte, error) { return loot.EncodePool(d.upgrades) }},
		{"patterns.yaml", func() ([]byte, error) { return bullets.Encode(d.patterns) }},
	} {
		raw, err := dataFS.ReadFile("data/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		canonical, err := c.encode()
		if err != nil {
			t.Errorf("data/%s: %v", c.name, err)
			continue
		}
		if *update && !bytes.Equal(raw, canonical) {
			if err := os.WriteFile("data/"+c.name, canonical, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if !bytes.Equal(raw, canonical) {
			t.Errorf("data/%s is not canonical; its encoder writes:\n%s", c.name, canonical)
		}
	}
}

// edit returns data/name with old replaced by new, failing when old is not in it.
func edit(t *testing.T, name, old, new string) []byte {
	t.Helper()
	raw, err := dataFS.ReadFile("data/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(old)) {
		t.Fatalf("data/%s has no %q", name, old)
	}
	return bytes.Replace(raw, []byte(old), []byte(new), 1)
}

func TestBadDataFilesAreRefused(t *testing.T) {
	for _, c := range []struct {
		name, file, old, new, want string
	}{
		{"unknown field", "stage.yaml", "seed: 1525", "seed: 1525\nspeed: 3", "field speed not found"},
		{"wrong version", "stage.yaml", "version: 1\nname", "version: 2\nname", "version 2"},
		{"no hero weapon", "stage.yaml", "weapon: wand", "weapon: ''", "no weapon"},
		{"bad spawns", "stage.yaml", "maxLive: 1500", "maxLive: 0", "spawns"},
		{"too many enemies", "stage.yaml", "maxLive: 1500", "maxLive: 5000", "the most enemies a run holds"},
		{"bad role", "enemies.yaml", "role: elite", "role: captain", "not minion, elite or boss"},
		{"bad tint", "enemies.yaml", "tint: '#c4b5fd'", "tint: purplish", "tint"},
		{"duplicate enemy", "enemies.yaml", "id: slime", "id: bat", "defined twice"},
		{"bolt rank with radius", "weapons.yaml", "damage: 10\n        pattern: wand-1", "damage: 10\n        pattern: wand-1\n        radius: 3", "pattern and damage only"},
		{"aura without every", "weapons.yaml", "        every: 600ms\n", "", "every above 0"},
		{"evolution of nothing", "weapons.yaml", "evolves: wand", "evolves: wands", "not a weapon"},
		{"bad stat", "weapons.yaml", "stat: speed", "stat: luck", "not damage, speed or pickup"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw := edit(t, c.file, c.old, c.new)
			var err error
			switch c.file {
			case "stage.yaml":
				_, err = parseStage(raw)
			case "enemies.yaml":
				_, err = parseEnemies(raw)
			case "weapons.yaml":
				_, err = parseWeapons(raw)
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error mentioning %q", err, c.want)
			}
		})
	}
}

// TestDataFilesMustAgree checks the checks loadData makes across files.
func TestDataFilesMustAgree(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(d *gameData)
		want   string
	}{
		{"spawned enemy missing", func(d *gameData) { d.enemies.Enemies = d.enemies.Enemies[1:] }, `spawns enemy "bat"`},
		{"no boss", func(d *gameData) {
			for i := range d.enemies.Enemies {
				d.enemies.Enemies[i].Role = roleMinion
			}
		}, "no enemy whose role is boss"},
		{"maxRank disagrees", func(d *gameData) { d.upgrades.Options[0].MaxRank = 4 }, "maxRank 4"},
		{"weapon not pooled", func(d *gameData) { d.upgrades.Options = d.upgrades.Options[1:] }, `weapon "wand" is not in the pool`},
		{"evolution too early", func(d *gameData) { d.upgrades.Options[3].Requires[0].Rank = 4 }, "does not require"},
		{"missing pattern", func(d *gameData) { d.weapons.Weapons[0].Ranks[0].Pattern = "nope" }, `pattern "nope"`},
		{"hero holds an evolution", func(d *gameData) { d.stage.Hero.Weapon = "storm" }, "evolves nothing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := loadData()
			if err != nil {
				t.Fatal(err)
			}
			c.change(d)
			if err := d.check(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error mentioning %q", err, c.want)
			}
		})
	}
}

// FuzzParseStage checks that the stage parser never panics and that whatever it accepts encodes to a form it reads back to the same bytes.
func FuzzParseStage(f *testing.F) {
	raw, err := dataFS.ReadFile("data/stage.yaml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(raw)
	f.Add([]byte("version: 1\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := parseStage(data)
		if err != nil {
			return
		}
		out, err := encodeStage(s)
		if err != nil {
			t.Fatalf("an accepted stage does not encode: %v", err)
		}
		again, err := parseStage(out)
		if err != nil {
			t.Fatalf("an encoded stage does not parse: %v\n%s", err, out)
		}
		if out2, err := encodeStage(again); err != nil || !bytes.Equal(out, out2) {
			t.Fatalf("a stage does not round-trip (%v):\n%s\n---\n%s", err, out, out2)
		}
	})
}
