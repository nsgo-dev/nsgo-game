package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fighting"
	"github.com/nsgo-dev/nsgo-game/pkg/framedata"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// dataFS holds the match rules, the shared move set and each fighter's frame data.
//
//go:embed data/*.yaml
var dataFS embed.FS

// sub is how many subpixels make one pixel. The simulation moves fighters in whole subpixels, so every peer computes the same positions bit for bit on every CPU.
const sub = 256

// VersusConfig is data/versus.yaml: the match rules, the netcode settings and the roster.
type VersusConfig struct {
	Version     int `yaml:"version"`
	TickRate    int `yaml:"tickRate"`
	RoundsToWin int `yaml:"roundsToWin"`
	// RoundSeconds is each round's timer; the fighter with more health left wins a round that runs out.
	RoundSeconds int `yaml:"roundSeconds"`
	IntroTicks   int `yaml:"introTicks"`
	OutroTicks   int `yaml:"outroTicks"`
	// InputDelay is how many ticks a local input waits before it applies, trading a little latency for fewer rollbacks.
	InputDelay int `yaml:"inputDelay"`
	// MaxRollback is the deepest rollback a session allows before it stalls and waits for the opponent's input.
	MaxRollback int `yaml:"maxRollback"`
	// ChecksumInterval is how many confirmed ticks pass between the checksums peers compare to detect a desync.
	ChecksumInterval int `yaml:"checksumInterval"`
	// DisconnectTimeout is how long the match waits for an opponent whose input stopped before they forfeit.
	DisconnectTimeout time.Duration `yaml:"disconnectTimeout"`
	Stage             Stage         `yaml:"stage"`
	StartGap          float64       `yaml:"startGap"`
	PushWidth         float64       `yaml:"pushWidth"`
	Gravity           float64       `yaml:"gravity"`
	Friction          float64       `yaml:"friction"`
	Hitstop           int           `yaml:"hitstop"`
	ChipDivisor       int           `yaml:"chipDivisor"`
	Fighters          []FighterSpec `yaml:"fighters"`
}

// Stage is the floor's height and the walls fighters cannot pass, in pixels.
type Stage struct {
	Left  float64 `yaml:"left"`
	Right float64 `yaml:"right"`
	Floor float64 `yaml:"floor"`
}

// FighterSpec is one fighter of the roster. Speeds are in pixels per tick.
type FighterSpec struct {
	ID      string  `yaml:"id"`
	Name    string  `yaml:"name"`
	Color   string  `yaml:"color"`
	Health  int     `yaml:"health"`
	Walk    float64 `yaml:"walk"`
	Back    float64 `yaml:"back"`
	Jump    float64 `yaml:"jump"`
	Drift   float64 `yaml:"drift"`
	Frames  string  `yaml:"frames"`
	Special Motion  `yaml:"special"`
}

// Motion moves a fighter by DX and DY pixels a tick on frames Start to End of its special move, DX toward the opponent.
type Motion struct {
	Start int     `yaml:"start"`
	End   int     `yaml:"end"`
	DX    float64 `yaml:"dx"`
	DY    float64 `yaml:"dy,omitempty"`
}

// fighterKit is a fighter with its rules in subpixels and its parsed frame data.
type fighterKit struct {
	spec                    FighterSpec
	color                   core.Color
	health                  int32
	walk, back, jump, drift int32
	specialDX, specialDY    int32
	frames                  *framedata.Doc
}

// rules is the loaded data: the config in subpixels, the move set and the roster.
type rules struct {
	cfg                VersusConfig
	left, right, floor int32
	startGap, push     int32
	gravity, friction  int32
	moves              *fighting.MoveSet
	// buttons are the move set's buttons, bit i of an input's held mask for buttons[i].
	buttons []string
	kits    []*fighterKit
}

// Rules is the game's data, loaded once at startup.
var Rules = mustLoadRules(dataFS)

func mustLoadRules(fsys fs.FS) *rules {
	r, err := loadRules(fsys)
	if err != nil {
		// The data is embedded and its tests load it, so this is a programming error.
		panic(fmt.Errorf("versus2d: %w", err))
	}
	return r
}

// toSub converts pixels to whole subpixels.
func toSub(px float64) int32 { return int32(math.Round(px * sub)) }

// ParseVersusConfig reads data/versus.yaml, refusing unknown fields and values the match cannot run with.
func ParseVersusConfig(data []byte) (VersusConfig, error) {
	var cfg VersusConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("versus.yaml: %w", err)
	}
	var problems []error
	check := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf("versus.yaml: "+format, args...))
		}
	}
	check(cfg.Version == 1, "version %d, want 1", cfg.Version)
	check(cfg.TickRate >= 10 && cfg.TickRate <= 240, "tickRate %d is outside 10 to 240", cfg.TickRate)
	check(cfg.RoundsToWin >= 1 && cfg.RoundsToWin <= 9, "roundsToWin %d is outside 1 to 9", cfg.RoundsToWin)
	check(cfg.RoundSeconds >= 5 && cfg.RoundSeconds <= 600, "roundSeconds %d is outside 5 to 600", cfg.RoundSeconds)
	check(cfg.IntroTicks >= 0 && cfg.OutroTicks >= 1, "introTicks must not be negative and outroTicks must be positive")
	check(cfg.InputDelay >= 0 && cfg.InputDelay <= 10, "inputDelay %d is outside 0 to 10", cfg.InputDelay)
	check(cfg.MaxRollback >= 1 && cfg.MaxRollback <= 30, "maxRollback %d is outside 1 to 30", cfg.MaxRollback)
	check(cfg.ChecksumInterval >= 1, "checksumInterval must be positive")
	check(cfg.DisconnectTimeout >= time.Second, "disconnectTimeout %v is under a second", cfg.DisconnectTimeout)
	check(cfg.Stage.Left >= 0 && cfg.Stage.Right-cfg.Stage.Left > 2*cfg.StartGap && cfg.Stage.Floor > 0 && cfg.Stage.Right < 4096 && cfg.Stage.Floor < 4096, "stage does not fit the start gap within 4096 pixels")
	check(cfg.StartGap > cfg.PushWidth && cfg.PushWidth > 0, "startGap must be wider than a positive pushWidth")
	check(cfg.Gravity > 0 && cfg.Gravity < 10 && cfg.Friction > 0 && cfg.Friction < 10, "gravity and friction must be between 0 and 10")
	check(cfg.Hitstop >= 0 && cfg.Hitstop <= 30 && cfg.ChipDivisor >= 1, "hitstop must be 0 to 30 and chipDivisor positive")
	check(len(cfg.Fighters) == 2, "%d fighters, want 2", len(cfg.Fighters))
	for i, f := range cfg.Fighters {
		check(f.ID != "" && f.Name != "" && f.Frames != "", "fighters[%d] needs an id, a name and frames", i)
		check(f.Health > 0 && f.Health <= 100000, "fighters[%d] health %d is outside 1 to 100000", i, f.Health)
		for _, v := range []float64{f.Walk, f.Back, f.Jump, f.Drift} {
			check(v > 0 && v < 64, "fighters[%d] speeds must be between 0 and 64 pixels a tick", i)
		}
		check(f.Special.Start >= 1 && f.Special.End >= f.Special.Start && math.Abs(f.Special.DX) < 64 && math.Abs(f.Special.DY) < 64, "fighters[%d] special motion is invalid", i)
		if _, err := core.ParseColor(f.Color); err != nil {
			check(false, "fighters[%d] color: %v", i, err)
		}
	}
	return cfg, errors.Join(problems...)
}

// loadRules reads versus.yaml, moves.yaml and each fighter's frame data from fsys's data directory.
func loadRules(fsys fs.FS) (*rules, error) {
	raw, err := fs.ReadFile(fsys, "data/versus.yaml")
	if err != nil {
		return nil, err
	}
	cfg, err := ParseVersusConfig(raw)
	if err != nil {
		return nil, err
	}
	raw, err = fs.ReadFile(fsys, "data/moves.yaml")
	if err != nil {
		return nil, err
	}
	moves, err := fighting.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("moves.yaml: %w", err)
	}
	r := &rules{
		cfg: cfg, left: toSub(cfg.Stage.Left), right: toSub(cfg.Stage.Right), floor: toSub(cfg.Stage.Floor),
		startGap: toSub(cfg.StartGap), push: toSub(cfg.PushWidth), gravity: toSub(cfg.Gravity), friction: toSub(cfg.Friction),
		moves: moves, buttons: moves.Buttons(),
	}
	for _, f := range cfg.Fighters {
		raw, err := fs.ReadFile(fsys, "data/"+f.Frames)
		if err != nil {
			return nil, err
		}
		doc, err := framedata.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Frames, err)
		}
		for _, name := range moveNames {
			if _, ok := doc.Move(name); !ok {
				return nil, fmt.Errorf("%s: no %s move", f.Frames, name)
			}
		}
		color, _ := core.ParseColor(f.Color)
		r.kits = append(r.kits, &fighterKit{
			spec: f, color: color, health: int32(f.Health),
			walk: toSub(f.Walk), back: toSub(f.Back), jump: toSub(f.Jump), drift: toSub(f.Drift),
			specialDX: toSub(f.Special.DX), specialDY: toSub(f.Special.DY), frames: doc,
		})
	}
	return r, nil
}

// moveNames are the moves every fighter's frame data must have: the stances the simulation switches between and the attacks the move set recognizes.
var moveNames = []string{moveIdle, moveWalk, moveJump, moveLight, moveHeavy, moveSpecial, moveThrow}

const (
	moveIdle    = "idle"
	moveWalk    = "walk"
	moveJump    = "jump"
	moveLight   = "light"
	moveHeavy   = "heavy"
	moveSpecial = "special"
	moveThrow   = "throw"
)
