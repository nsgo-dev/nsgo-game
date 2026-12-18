package main

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

// TestGameDataLoads checks the shape of the shipped data: two packs of ten levels, each in levels/<id>.level.yaml.
func TestGameDataLoads(t *testing.T) {
	if got := len(Game.Manifest.Packs); got != 2 {
		t.Fatalf("%d packs, want 2", got)
	}
	for _, p := range Game.Manifest.Packs {
		if len(p.Levels) != 10 {
			t.Errorf("pack %s has %d levels, want 10", p.ID, len(p.Levels))
		}
	}
	for _, id := range Game.Order {
		if got, want := Game.spec(id).File, levelFileName(id); got != want {
			t.Errorf("level %s is in %s, want %s", id, got, want)
		}
	}
	kinds := map[match3.GoalKind]bool{}
	blockers := map[match3.BlockerKind]bool{}
	for _, l := range Game.Levels {
		for _, g := range l.Goals {
			kinds[g.Kind] = true
		}
		for _, b := range l.Blockers {
			blockers[b.Kind] = true
		}
	}
	for _, k := range []match3.GoalKind{match3.GoalScore, match3.GoalCollect, match3.GoalClearJelly, match3.GoalClearBlocker} {
		if !kinds[k] {
			t.Errorf("no level has a %s goal", k)
		}
	}
	for _, k := range []match3.BlockerKind{match3.BlockerJelly, match3.BlockerIce, match3.BlockerCrate} {
		if !blockers[k] {
			t.Errorf("no level has %s", k)
		}
	}
}

// TestLevelFilesAreCanonical checks that the manifest, every level and economy.yaml are in the form their encoders write, so a tool that saves them changes nothing, and prints that form when one is not.
func TestLevelFilesAreCanonical(t *testing.T) {
	raw, err := levelFiles.ReadFile(packsFile)
	if err != nil {
		t.Fatal(err)
	}
	if enc, err := progression.EncodeManifest(Game.Manifest); err != nil || !bytes.Equal(enc, raw) {
		t.Errorf("%s is not canonical (%v); want:\n%s", packsFile, err, enc)
	}
	for _, id := range Game.Order {
		file := Game.spec(id).File
		raw, err := levelFiles.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if enc, err := match3.EncodeLevel(Game.Levels[id]); err != nil || !bytes.Equal(enc, raw) {
			t.Errorf("%s is not canonical (%v); want:\n%s", file, err, enc)
		}
	}
	if enc, err := EncodeEconomy(Game.Economy); err != nil || !bytes.Equal(enc, economyYAML) {
		t.Errorf("economy.yaml is not canonical (%v); want:\n%s", err, enc)
	}
}

// TestEveryLevelFileIsListed checks that no level file sits in levels/ without a manifest entry, where the game would never show it.
func TestEveryLevelFileIsListed(t *testing.T) {
	entries, err := fs.ReadDir(levelFiles, "levels")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".level.yaml")
		if !ok {
			continue
		}
		if _, listed := Game.Levels[name]; !listed {
			t.Errorf("levels/%s is not in %s", e.Name(), packsFile)
		}
	}
}

// files is a fileReader over a map, for loader tests.
type files map[string]string

func (f files) ReadFile(name string) ([]byte, error) {
	s, ok := f[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(s), nil
}

const testManifest = `version: 1
packs:
  - id: a
    levels:
      - id: a-1
        file: levels/a-1.level.yaml
        stars:
          metric: score
          two: 100
          three: 200
`

const testLevel = `version: 1
id: a-1
width: 3
height: 3
colors: [ruby, amber, emerald]
moves: 5
goals:
  - kind: score
    target: 100
`

// TestLoadGameDataRefusesMismatches checks that the loader refuses data the game cannot play: a level file that is missing or names another id, a level with no stars on the score, a time limit, or a bring-down goal.
func TestLoadGameDataRefusesMismatches(t *testing.T) {
	ok := files{packsFile: testManifest, "levels/a-1.level.yaml": testLevel}
	if _, err := loadGameData(ok, economyYAML); err != nil {
		t.Fatalf("a valid manifest and level: %v", err)
	}
	for name, f := range map[string]files{
		"missing file": {packsFile: testManifest},
		"other id":     {packsFile: testManifest, "levels/a-1.level.yaml": strings.Replace(testLevel, "id: a-1", "id: b-1", 1)},
		"moves stars":  {packsFile: strings.Replace(testManifest, "metric: score", "metric: moves", 1), "levels/a-1.level.yaml": testLevel},
		"time limit":   {packsFile: testManifest, "levels/a-1.level.yaml": strings.Replace(testLevel, "moves: 5", "timeLimit: 60s", 1)},
		"bring down":   {packsFile: testManifest, "levels/a-1.level.yaml": strings.Replace(testLevel, "  - kind: score\n    target: 100", "  - kind: bring_down\n    target: 1", 1)},
	} {
		if _, err := loadGameData(f, economyYAML); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

// TestEconomyRefusesBadFiles checks that economy.yaml is read strictly.
func TestEconomyRefusesBadFiles(t *testing.T) {
	good := string(economyYAML)
	for name, src := range map[string]string{
		"empty":             "",
		"unknown field":     good + "shop: true\n",
		"version":           strings.Replace(good, "version: 1", "version: 2", 1),
		"no lives":          strings.Replace(good, "max: 5", "max: 0", 1),
		"bad refill":        strings.Replace(good, "refill: 20m", "refill: soon", 1),
		"unknown booster":   strings.Replace(good, "id: line", "id: rocket", 1),
		"moves on a gem":    strings.Replace(good, "    price: 60\n", "    price: 60\n    moves: 2\n", 1),
		"free booster":      strings.Replace(good, "price: 60", "price: 0", 1),
		"two documents":     good + "---\nversion: 1\n",
		"no continue":       strings.Replace(good, "moves: 5", "moves: 0", 1),
		"negative coins":    strings.Replace(good, "start: 200", "start: -1", 1),
		"booster twice":     strings.Replace(good, "id: area", "id: line", 1),
		"booster unnamed":   strings.Replace(good, "name: Bomb gem", `name: ""`, 1),
		"moves no moves":    strings.Replace(good, "    moves: 3\n", "", 1),
		"refill negative":   strings.Replace(good, "refill: 20m", "refill: -1m", 1),
		"per star negative": strings.Replace(good, "perStar: 20", "perStar: -2", 1),
	} {
		if src == good {
			t.Fatalf("%s: the replacement did not apply", name)
		}
		if _, err := ParseEconomy([]byte(src)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	e, err := ParseEconomy(economyYAML)
	if err != nil {
		t.Fatal(err)
	}
	if e.Lives.Interval().Minutes() != 20 {
		t.Errorf("lives refill every %v, want 20m", e.Lives.Interval())
	}
	if _, err := EncodeEconomy(Economy{}); err == nil {
		t.Error("encoded an invalid economy")
	}
}

// FuzzParseEconomy checks that any input either parses to an economy that encodes and parses back the same, or fails without panicking.
func FuzzParseEconomy(f *testing.F) {
	f.Add(economyYAML)
	f.Add([]byte("version: 1\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		e, err := ParseEconomy(data)
		if err != nil {
			return
		}
		enc, err := EncodeEconomy(e)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ParseEconomy(enc)
		if err != nil {
			t.Fatal(err)
		}
		if enc2, _ := EncodeEconomy(again); !bytes.Equal(enc, enc2) {
			t.Fatal(errors.New("economy does not round-trip"))
		}
	})
}
