package battle

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// RulesVersion is the schema version ParseRules reads and EncodeRules writes.
const RulesVersion = 1

// RulesSchemaURL is where the JSON Schema of version 1 battle rules files is published.
const RulesSchemaURL = "https://nsgo.games/schemas/battle-rules.v1.json"

// RulesSchemaComment is the optional yaml-language-server schema directive for battle rules YAML files.
const RulesSchemaComment = "# yaml-language-server: $schema=" + RulesSchemaURL

const fixRules = "write the battle rules file as version: 1 YAML with valid turnMode, formulas, and multipliers"

// TurnMode selects how turns advance in a battle.
type TurnMode string

const (
	// ModeTurn orders all submitted commands each round by priority, agility, side, and index.
	ModeTurn TurnMode = "turn"
	// ModeGauge fills each battler's ATB gauge continuously on Runner.Step(dt) and acts as gauges reach GaugeMax.
	ModeGauge TurnMode = "gauge"
)

// Valid reports whether m is ModeTurn, ModeGauge, or empty (which defaults to ModeTurn).
func (m TurnMode) Valid() bool {
	return m == "" || m == ModeTurn || m == ModeGauge
}

// Rules are the battle-wide tuning values and optional YAML-authored battle configuration.
type Rules struct {
	// Version is the schema version (RulesVersion = 1) when stored in YAML; zero in Go code defaults cleanly.
	Version int `yaml:"version" json:"version,omitempty" schema:"required"`
	// TurnMode selects "turn" (round-based agility order, default) or "gauge" (time progress stepped on the fixed loop).
	TurnMode TurnMode `yaml:"turnMode,omitempty" json:"turn_mode,omitempty" schema:"enum=|turn|gauge"`
	// GaugeMax is the gauge threshold at which a battler is ready to act in "gauge" mode; 0 defaults to 100.
	GaugeMax float64 `yaml:"gaugeMax,omitempty" json:"gauge_max,omitempty" schema:"minimum=0"`
	// GaugeBaseSpeed is added to agility when computing gauge fill rate per second in "gauge" mode; 0 defaults to 10.
	GaugeBaseSpeed float64 `yaml:"gaugeBaseSpeed,omitempty" json:"gauge_base_speed,omitempty" schema:"minimum=0"`
	// GaugeSpeedScale scales (agility + GaugeBaseSpeed) per second in "gauge" mode; 0 defaults to 1.
	GaugeSpeedScale float64 `yaml:"gaugeSpeedScale,omitempty" json:"gauge_speed_scale,omitempty" schema:"minimum=0"`
	// CriticalChance is the chance in [0, 1] that a hit is critical.
	CriticalChance float64 `yaml:"criticalChance,omitempty" json:"critical_chance,omitempty" schema:"minimum=0,maximum=1"`
	// CriticalMultiplier scales damage on a critical hit; 0 defaults to 2.
	CriticalMultiplier float64 `yaml:"criticalMultiplier,omitempty" json:"critical_multiplier,omitempty" schema:"minimum=0"`
	// HitFormula is an optional pkg/expr bool or probability [0, 1] formula over a.* and b.* for physical/magical hits.
	HitFormula string `yaml:"hitFormula,omitempty" json:"hit_formula,omitempty"`
	// EvasionFormula is an optional pkg/expr bool or probability [0, 1] formula over a.* and b.* for target evasion.
	EvasionFormula string `yaml:"evasionFormula,omitempty" json:"evasion_formula,omitempty"`
	// CritFormula is an optional pkg/expr bool or probability [0, 1] formula over a.* and b.* for critical hits.
	CritFormula string `yaml:"critFormula,omitempty" json:"crit_formula,omitempty"`
	// DisableEscape forbids fleeing from battle when true.
	DisableEscape bool `yaml:"disableEscape,omitempty" json:"disable_escape,omitempty"`
	// EscapeChance is the probability in [0, 1] that an escape attempt succeeds when EscapeFormula is empty; 0 defaults to 0.5.
	EscapeChance float64 `yaml:"escapeChance,omitempty" json:"escape_chance,omitempty" schema:"minimum=0,maximum=1"`
	// EscapeFormula is an optional pkg/expr bool or probability [0, 1] formula using party.agility, troop.agility, party.hp, troop.hp, party.count, troop.count, and turn.
	EscapeFormula string `yaml:"escapeFormula,omitempty" json:"escape_formula,omitempty"`
	// ElementChart maps attacker element -> target element -> damage multiplier (for example fire -> ice -> 1.5).
	ElementChart map[string]map[string]float64 `yaml:"elementChart,omitempty" json:"element_chart,omitempty"`
	// EmitActionEvents, when true, emits Acted and Hit lifecycle events in addition to Damaged/Healed/Missed.
	EmitActionEvents bool `yaml:"emitActionEvents,omitempty" json:"emit_action_events,omitempty"`
}

func (r Rules) effectiveTurnMode() TurnMode {
	if r.TurnMode == "" {
		return ModeTurn
	}
	return r.TurnMode
}

func (r Rules) effectiveGaugeMax() float64 {
	if r.GaugeMax <= 0 {
		return 100
	}
	return r.GaugeMax
}

func (r Rules) effectiveGaugeBaseSpeed() float64 {
	if r.GaugeBaseSpeed <= 0 {
		return 10
	}
	return r.GaugeBaseSpeed
}

func (r Rules) effectiveGaugeSpeedScale() float64 {
	if r.GaugeSpeedScale <= 0 {
		return 1
	}
	return r.GaugeSpeedScale
}

func (r Rules) effectiveCritMultiplier() float64 {
	if r.CriticalMultiplier <= 0 {
		return 2
	}
	return r.CriticalMultiplier
}

func (r Rules) effectiveEscapeChance() float64 {
	if r.EscapeChance <= 0 {
		return 0.5
	}
	return r.EscapeChance
}

// ParseRules decodes and validates a battle rules YAML file. It refuses empty input, unknown fields, trailing documents, unsupported versions, invalid expressions and out-of-range numbers, returning a *loaderr.Error pointing at the field and line.
func ParseRules(data []byte) (*Rules, error) {
	r, err := parseRules(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixRules)
	}
	return r, nil
}

func parseRules(data []byte) (*Rules, error) {
	var r Rules
	if err := decodeStrictYAML(data, &r, "rules file", fixRules); err != nil {
		return nil, err
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if len(r.ElementChart) == 0 {
		r.ElementChart = nil
	}
	return &r, nil
}

// EncodeRules validates r and encodes it deterministically as 2-space YAML with RulesSchemaComment on its first line.
func EncodeRules(r *Rules) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return encodeYAMLWithHeader(RulesSchemaComment, r)
}

// Validate checks r's version, turn mode, bounds and formula syntax.
func (r *Rules) Validate() error {
	if r == nil {
		return loaderr.Errorf("", fixRules, "battle: nil rules")
	}
	if r.Version != RulesVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", RulesVersion), "battle: unsupported rules version %d (want %d)", r.Version, RulesVersion)
	}
	return r.validateFields()
}

func (r *Rules) validateFields() error {
	if !r.TurnMode.Valid() {
		return loaderr.Errorf("turnMode", "set turnMode to turn or gauge", "battle: unknown turnMode %q", r.TurnMode)
	}
	for _, check := range []struct {
		field string
		val   float64
		max   float64
	}{
		{"gaugeMax", r.GaugeMax, math.MaxFloat64},
		{"gaugeBaseSpeed", r.GaugeBaseSpeed, math.MaxFloat64},
		{"gaugeSpeedScale", r.GaugeSpeedScale, math.MaxFloat64},
		{"criticalChance", r.CriticalChance, 1},
		{"criticalMultiplier", r.CriticalMultiplier, math.MaxFloat64},
		{"escapeChance", r.EscapeChance, 1},
	} {
		if math.IsNaN(check.val) || math.IsInf(check.val, 0) || check.val < 0 || check.val > check.max {
			return loaderr.Errorf(check.field, fmt.Sprintf("set %s to a finite number in range", check.field), "battle: invalid %s %v", check.field, check.val)
		}
	}
	for _, f := range []struct {
		field string
		src   string
	}{
		{"hitFormula", r.HitFormula},
		{"evasionFormula", r.EvasionFormula},
		{"critFormula", r.CritFormula},
		{"escapeFormula", r.EscapeFormula},
	} {
		if strings.TrimSpace(f.src) != "" {
			if err := expr.CheckSyntax(f.src); err != nil {
				return loaderr.Errorf(f.field, "write a valid pkg/expr expression", "battle: invalid %s: %v", f.field, err)
			}
		}
	}
	elems := make([]string, 0, len(r.ElementChart))
	for k := range r.ElementChart {
		elems = append(elems, k)
	}
	slices.Sort(elems)
	for _, atk := range elems {
		if strings.TrimSpace(atk) == "" {
			return loaderr.Errorf("elementChart", "use non-empty element names", "battle: elementChart has empty attacker element")
		}
		targets := r.ElementChart[atk]
		tkeys := make([]string, 0, len(targets))
		for tk := range targets {
			tkeys = append(tkeys, tk)
		}
		slices.Sort(tkeys)
		for _, def := range tkeys {
			if strings.TrimSpace(def) == "" {
				return loaderr.Errorf(loaderr.Path("elementChart", atk), "use non-empty element names", "battle: elementChart[%q] has empty target element", atk)
			}
			v := targets[def]
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return loaderr.Errorf(loaderr.Path("elementChart", atk, def), "set element multiplier to 0 or more", "battle: elementChart[%q][%q] = %v must be finite and >= 0", atk, def, v)
			}
		}
	}
	return nil
}
