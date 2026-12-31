package expr_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
)

func BenchmarkEvalBuiltins(b *testing.B) {
	e, err := expr.Parse("clamp(round(hp * 1.25 + min(atk, def) * 2), 0, max_hp)", []string{"hp", "atk", "def", "max_hp"}, nil)
	if err != nil {
		b.Fatal(err)
	}
	env := &expr.Env{
		Vars: func(name string) (expr.Value, bool) {
			switch name {
			case "hp":
				return expr.Number(42.5), true
			case "atk":
				return expr.Number(18), true
			case "def":
				return expr.Number(12), true
			case "max_hp":
				return expr.Number(100), true
			default:
				return expr.Value{}, false
			}
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v, err := e.Number(env)
		if err != nil || !(v > 0) {
			b.Fatalf("unexpected result: %v, %v", v, err)
		}
	}
}
