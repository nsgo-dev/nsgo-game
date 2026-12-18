package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"go.yaml.in/yaml/v3"
)

// packsFile is the level manifest: the packs in map order, each level's name, file and score thresholds for two and three stars, and what unlocks it.
const packsFile = "levels/packs.yaml"

// levelFiles holds the manifest and every level it names, levels/*.level.yaml in the match3 level format.
//
//go:embed levels/packs.yaml levels/*.level.yaml
var levelFiles embed.FS

//go:embed economy.yaml
var economyYAML []byte

// Game is everything the game reads from its data files: the level manifest, the levels it names and the economy.
var Game = mustLoadGameData()

// gameData is the game's parsed data files.
type gameData struct {
	// Manifest is levels/packs.yaml.
	Manifest progression.Manifest
	// Levels holds each level of the manifest by its ID.
	Levels map[string]match3.Level
	// Order lists every level ID in map order: the first pack's levels, then the next pack's.
	Order []string
	// Economy is economy.yaml.
	Economy Economy
}

func mustLoadGameData() *gameData {
	d, err := loadGameData(levelFiles, economyYAML)
	if err != nil {
		panic(err)
	}
	return d
}

// loadGameData reads the manifest from fsys, every level file it names, and the economy, and checks that they agree: each manifest level has a file whose id is the level's, and the levels use only the moves, goals and blockers the game draws.
func loadGameData(fsys fileReader, economy []byte) (*gameData, error) {
	raw, err := fsys.ReadFile(packsFile)
	if err != nil {
		return nil, err
	}
	m, err := progression.ParseManifest(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", packsFile, err)
	}
	d := &gameData{Manifest: m, Levels: map[string]match3.Level{}}
	for _, spec := range m.AllLevels() {
		if spec.File == "" {
			return nil, fmt.Errorf("%s: level %s names no file", packsFile, spec.ID)
		}
		if spec.Stars == nil || spec.Stars.Metric != metricScore || spec.Stars.EffectiveDirection() != progression.HigherIsBetter {
			return nil, fmt.Errorf("%s: level %s: give stars on the %q metric, higher is better", packsFile, spec.ID, metricScore)
		}
		data, err := fsys.ReadFile(spec.File)
		if err != nil {
			return nil, fmt.Errorf("%s: level %s: %w", packsFile, spec.ID, err)
		}
		l, err := match3.ParseLevelWith(data, spec.File)
		if err != nil {
			return nil, err
		}
		if l.ID != spec.ID {
			return nil, fmt.Errorf("%s: id %q, want %q as %s names it", spec.File, l.ID, spec.ID, packsFile)
		}
		if l.Moves <= 0 || l.TimeLimit > 0 {
			return nil, fmt.Errorf("%s: give the level a move budget and no time limit", spec.File)
		}
		if len(l.Colors) > len(gemColors) {
			return nil, fmt.Errorf("%s: %d colors, the game draws at most %d", spec.File, len(l.Colors), len(gemColors))
		}
		for _, g := range l.Goals {
			if g.Kind == match3.GoalBringDown {
				return nil, fmt.Errorf("%s: the game has no bring-down items; use score, collect, clear_jelly or clear_blocker goals", spec.File)
			}
		}
		d.Levels[spec.ID] = l
		d.Order = append(d.Order, spec.ID)
	}
	d.Economy, err = ParseEconomy(economy)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// fileReader is the part of embed.FS the loader reads, so tests can hand it other files.
type fileReader interface {
	ReadFile(name string) ([]byte, error)
}

// metricScore is the manifest's star metric: a level's final score.
const metricScore = "score"

// index returns the position of level id in map order, or -1.
func (d *gameData) index(id string) int { return slices.Index(d.Order, id) }

// spec returns the manifest's entry for level id.
func (d *gameData) spec(id string) progression.LevelSpec {
	_, s, _ := d.Manifest.Level(id)
	return s
}

// packOf returns the index of the pack that holds level id.
func (d *gameData) packOf(id string) int {
	for i, p := range d.Manifest.Packs {
		if _, ok := p.Level(id); ok {
			return i
		}
	}
	return 0
}

// EconomyVersion is the version of economy.yaml's format.
const EconomyVersion = 1

// Booster kinds a player can buy before a level.
const (
	// boosterLine starts the level with a line gem on the board.
	boosterLine = "line"
	// boosterArea starts the level with a bomb gem, which clears the cells around it.
	boosterArea = "area"
	// boosterMoves starts the level with extra moves.
	boosterMoves = "moves"
)

// Economy is economy.yaml: lives and how they refill, the coins a player starts with and earns, what continuing after running out of moves costs, and the boosters sold before a level. The template has no real-money purchases: coins come only from stars.
type Economy struct {
	// Version is EconomyVersion.
	Version int `yaml:"version"`
	// Lives are how many attempts a player holds and how fast they come back.
	Lives Lives `yaml:"lives"`
	// Coins are the soft currency boosters and continues cost.
	Coins Coins `yaml:"coins"`
	// Continue is the offer shown when a level runs out of moves.
	Continue Continue `yaml:"continue"`
	// Boosters are sold on the screen before a level, in the order shown.
	Boosters []Booster `yaml:"boosters"`
}

// Lives are attempts: starting a level takes one, winning gives it back, and one comes back every Refill while below Max, also while the app is closed.
type Lives struct {
	// Max is how many lives a full meter holds.
	Max int `yaml:"max"`
	// Refill is how long one life takes to come back, as a Go duration such as 20m.
	Refill string `yaml:"refill"`
}

// Interval returns Refill as a duration; Validate has checked it parses.
func (l Lives) Interval() time.Duration {
	d, _ := time.ParseDuration(l.Refill)
	return d
}

// Coins are the soft currency.
type Coins struct {
	// Start is what a new player holds.
	Start int `yaml:"start"`
	// PerStar is paid for each star the first time it is earned on a level.
	PerStar int `yaml:"perStar"`
}

// Continue is the out-of-moves offer.
type Continue struct {
	// Price is its cost in coins.
	Price int `yaml:"price"`
	// Moves is how many moves it adds.
	Moves int `yaml:"moves"`
}

// Booster is one pre-level booster.
type Booster struct {
	// ID is the booster's kind: line, area or moves.
	ID string `yaml:"id"`
	// Name is the label the game shows.
	Name string `yaml:"name"`
	// Price is its cost in coins.
	Price int `yaml:"price"`
	// Moves is how many moves a moves booster adds; other boosters leave it out.
	Moves int `yaml:"moves,omitempty"`
}

// ParseEconomy decodes and validates economy.yaml, refusing unknown fields, more than one document and any version but EconomyVersion.
func ParseEconomy(data []byte) (Economy, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var e Economy
	if err := dec.Decode(&e); err != nil {
		if errors.Is(err, io.EOF) {
			return Economy{}, errors.New("economy.yaml: the file is empty")
		}
		return Economy{}, fmt.Errorf("economy.yaml: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Economy{}, errors.New("economy.yaml: the file holds more than one document")
	}
	if err := e.Validate(); err != nil {
		return Economy{}, err
	}
	return e, nil
}

// EncodeEconomy writes e in the canonical form economy.yaml is kept in: fields in declaration order, two-space indents, no comments.
func EncodeEconomy(e Economy) ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(e); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Validate reports the first problem with e.
func (e Economy) Validate() error {
	if e.Version != EconomyVersion {
		return fmt.Errorf("economy.yaml: version %d, want %d", e.Version, EconomyVersion)
	}
	if e.Lives.Max < 1 {
		return fmt.Errorf("economy.yaml: lives.max %d, want at least 1", e.Lives.Max)
	}
	if d, err := time.ParseDuration(e.Lives.Refill); err != nil || d <= 0 {
		return fmt.Errorf("economy.yaml: lives.refill %q, want a positive duration such as 20m", e.Lives.Refill)
	}
	if e.Coins.Start < 0 || e.Coins.PerStar < 0 {
		return errors.New("economy.yaml: coins.start and coins.perStar must not be negative")
	}
	if e.Continue.Price < 1 || e.Continue.Moves < 1 {
		return errors.New("economy.yaml: continue.price and continue.moves must be at least 1")
	}
	seen := map[string]bool{}
	for i, b := range e.Boosters {
		at := fmt.Sprintf("economy.yaml: boosters[%d]", i)
		switch b.ID {
		case boosterLine, boosterArea:
			if b.Moves != 0 {
				return fmt.Errorf("%s: a %s booster adds no moves", at, b.ID)
			}
		case boosterMoves:
			if b.Moves < 1 {
				return fmt.Errorf("%s: a moves booster adds at least 1 move", at)
			}
		default:
			return fmt.Errorf("%s: id %q, want line, area or moves", at, b.ID)
		}
		if seen[b.ID] {
			return fmt.Errorf("%s: %s is sold twice", at, b.ID)
		}
		seen[b.ID] = true
		if b.Name == "" {
			return fmt.Errorf("%s: no name", at)
		}
		if b.Price < 1 {
			return fmt.Errorf("%s: price %d, want at least 1", at, b.Price)
		}
	}
	return nil
}

// levelFileName returns the conventional file of a level: levels/<id>.level.yaml.
func levelFileName(id string) string { return path.Join("levels", id+".level.yaml") }
