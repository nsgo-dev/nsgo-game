package battle

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
)

// EvaluateFormula evaluates a deterministic pkg/expr battle formula against attacker a and defender b, truncating the result toward zero. It binds a.<stat> and b.<stat> for Fighter fields (hp, maxhp, max_hp, mp, maxmp, max_mp, tp, attack, defense, agility, hit_rate, evasion, crit_rate), Fighter.Stats entries, and Fighter.Sheet stats. It returns an error for an unknown value, a syntax error, a division by zero, or a result that is not a finite number in the int32 range.
func EvaluateFormula(formula string, a, b Fighter) (int, error) {
	val, err := evalFormulaNumber(formula, a, b, nil)
	if err != nil {
		return 0, fmt.Errorf("battle: formula %q: %w", formula, err)
	}
	// Converting a NaN, an infinity or an out-of-range float to int gives a different result on each architecture, which would break seeded replays.
	if math.IsNaN(val) || math.IsInf(val, 0) || val < math.MinInt32 || val > math.MaxInt32 {
		return 0, fmt.Errorf("battle: formula %q: result %v is out of range", formula, val)
	}
	return int(val), nil
}

func evalFormulaNumber(formula string, a, b Fighter, extra map[string]float64) (float64, error) {
	parsed, env, err := parseBattleExpr(formula, a, b, extra)
	if err != nil {
		return 0, err
	}
	if parsed.Kind() != expr.KindNumber {
		return 0, fmt.Errorf("must evaluate to number, got %s", parsed.Kind())
	}
	res, err := parsed.Number(env)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return 0, fmt.Errorf("produced non-finite value %v", res)
	}
	return res, nil
}

// evalBoolOrChance evaluates a formula that returns either a bool or a numeric probability in [0, 1].
func evalBoolOrChance(formula string, a, b Fighter, extra map[string]float64) (prob float64, isBool bool, flag bool, err error) {
	parsed, env, err := parseBattleExpr(formula, a, b, extra)
	if err != nil {
		return 0, false, false, err
	}
	switch parsed.Kind() {
	case expr.KindBool:
		v, err := parsed.Bool(env)
		if err != nil {
			return 0, true, false, err
		}
		return 0, true, v, nil
	case expr.KindNumber:
		v, err := parsed.Number(env)
		if err != nil {
			return 0, false, false, err
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false, false, fmt.Errorf("produced non-finite value %v", v)
		}
		return clamp01(v), false, false, nil
	default:
		return 0, false, false, fmt.Errorf("must evaluate to bool or number, got %s", parsed.Kind())
	}
}

func parseBattleExpr(formula string, a, b Fighter, extra map[string]float64) (*expr.Expr, *expr.Env, error) {
	if strings.TrimSpace(formula) == "" {
		return nil, nil, fmt.Errorf("empty formula")
	}
	vars := make(map[string]expr.Kind, 32)
	values := make(map[string]float64, 32)
	bindFighterVars("a.", a, vars, values)
	bindFighterVars("b.", b, vars, values)
	for k, v := range extra {
		vars[k] = expr.KindNumber
		values[k] = v
	}
	parsed, err := expr.ParseVars(formula, vars, nil)
	if err != nil {
		return nil, nil, err
	}
	env := &expr.Env{
		Vars: func(name string) (expr.Value, bool) {
			v, ok := values[name]
			if !ok {
				return expr.Value{}, false
			}
			return expr.Number(v), true
		},
	}
	return parsed, env, nil
}

func bindFighterVars(prefix string, f Fighter, vars map[string]expr.Kind, values map[string]float64) {
	set := func(name string, val float64) {
		key := prefix + name
		vars[key] = expr.KindNumber
		values[key] = val
	}
	for _, k := range slices.Sorted(maps.Keys(f.Stats)) {
		set(k, f.effectiveStat(k, f.Stats[k]))
	}
	if f.Sheet != nil {
		for _, name := range f.Sheet.Stats() {
			set(name, f.effectiveStat(name, f.Sheet.Value(name)))
		}
	}
	maxHP := f.effectiveMaxHP()
	maxMP := f.effectiveMaxMP()
	set("hp", float64(f.HP))
	set("maxhp", float64(maxHP))
	set("max_hp", float64(maxHP))
	set("mp", float64(f.MP))
	set("maxmp", float64(maxMP))
	set("max_mp", float64(maxMP))
	set("tp", float64(f.TP))
	set("attack", float64(f.effectiveAttack()))
	set("defense", float64(f.effectiveDefense()))
	set("agility", float64(f.effectiveAgility()))
	set("hit_rate", f.HitRate)
	set("evasion", f.Evasion)
	set("crit_rate", f.CritRate)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
