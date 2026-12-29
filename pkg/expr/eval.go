package expr

import (
	"fmt"
	"math"
)

func floor(v float64) float64 { return math.Floor(v) }
func round(v float64) float64 { return math.Round(v) }
func abs(v float64) float64   { return math.Abs(v) }

// Eval evaluates the expression against env. A missing variable or function, a division by zero and an error from a called function are returned; a type error cannot happen because Parse checked the types.
func (e *Expr) Eval(env *Env) (Value, error) {
	if e == nil || e.root == nil {
		return Value{}, fmt.Errorf("expr: nil expression")
	}
	if env == nil {
		env = &Env{}
	}
	return evalNode(e.root, env)
}

// Number evaluates the expression and requires a number.
func (e *Expr) Number(env *Env) (float64, error) {
	v, err := e.Eval(env)
	if err != nil {
		return 0, err
	}
	n, ok := v.AsNumber()
	if !ok {
		return 0, fmt.Errorf("expr: result is %s, want number", v.Kind)
	}
	return n, nil
}

// Bool evaluates the expression and requires a bool.
func (e *Expr) Bool(env *Env) (bool, error) {
	v, err := e.Eval(env)
	if err != nil {
		return false, err
	}
	b, ok := v.AsBool()
	if !ok {
		return false, fmt.Errorf("expr: result is %s, want bool", v.Kind)
	}
	return b, nil
}

// String evaluates the expression and requires a string.
func (e *Expr) String(env *Env) (string, error) {
	v, err := e.Eval(env)
	if err != nil {
		return "", err
	}
	s, ok := v.AsString()
	if !ok {
		return "", fmt.Errorf("expr: result is %s, want string", v.Kind)
	}
	return s, nil
}

func evalNode(n *node, env *Env) (Value, error) {
	switch n.op {
	case opNumber:
		return Number(n.num), nil
	case opString:
		return String(n.str), nil
	case opBool:
		return Bool(n.num != 0), nil
	case opVar:
		if env.Vars == nil {
			return Value{}, fmt.Errorf("expr: column %d: %w: %q", n.pos, ErrUnknownVariable, n.name)
		}
		v, ok := env.Vars(n.name)
		if !ok {
			return Value{}, fmt.Errorf("expr: column %d: %w: %q", n.pos, ErrUnknownVariable, n.name)
		}
		if v.Kind != n.kind {
			return Value{}, fmt.Errorf("expr: column %d: variable %q is %s, want %s", n.pos, n.name, v.Kind, n.kind)
		}
		return v, nil
	case opCall:
		if n.builtin {
			switch n.name {
			case "floor":
				a0, err := evalNode(n.args[0], env)
				if err != nil {
					return Value{}, err
				}
				return Number(floor(a0.num)), nil
			case "round":
				a0, err := evalNode(n.args[0], env)
				if err != nil {
					return Value{}, err
				}
				return Number(round(a0.num)), nil
			case "abs":
				a0, err := evalNode(n.args[0], env)
				if err != nil {
					return Value{}, err
				}
				return Number(abs(a0.num)), nil
			case "min":
				a0, err := evalNode(n.args[0], env)
				if err != nil {
					return Value{}, err
				}
				a1, err := evalNode(n.args[1], env)
				if err != nil {
					return Value{}, err
				}
				return Number(min(a0.num, a1.num)), nil
			case "max":
				a0, err := evalNode(n.args[0], env)
				if err != nil {
					return Value{}, err
				}
				a1, err := evalNode(n.args[1], env)
				if err != nil {
					return Value{}, err
				}
				return Number(max(a0.num, a1.num)), nil
			case "clamp":
				a0, err := evalNode(n.args[0], env)
				if err != nil {
					return Value{}, err
				}
				a1, err := evalNode(n.args[1], env)
				if err != nil {
					return Value{}, err
				}
				a2, err := evalNode(n.args[2], env)
				if err != nil {
					return Value{}, err
				}
				if a1.num > a2.num {
					return Value{}, fmt.Errorf("expr: column %d: %s: expr: clamp low %v is above high %v", n.pos, n.name, a1.num, a2.num)
				}
				return Number(min(max(a0.num, a1.num), a2.num)), nil
			}
		}
		var fn Func
		ok := n.fn != nil
		if ok {
			fn = *n.fn
		}
		if !n.builtin {
			if override, found := env.Funcs[n.name]; found {
				fn = override
				ok = true
			}
		}
		if !ok {
			return Value{}, fmt.Errorf("expr: column %d: %w: %q", n.pos, ErrUnknownFunction, n.name)
		}
		if fn.Call == nil {
			return Value{}, fmt.Errorf("expr: column %d: %w: %q", n.pos, ErrUnknownFunction, n.name)
		}
		args := make([]Value, len(n.args))
		for i, arg := range n.args {
			v, err := evalNode(arg, env)
			if err != nil {
				return Value{}, err
			}
			args[i] = v
		}
		v, err := fn.Call(args)
		if err != nil {
			return Value{}, fmt.Errorf("expr: column %d: %s: %w", n.pos, n.name, err)
		}
		if v.Kind != n.kind {
			return Value{}, fmt.Errorf("expr: column %d: %s returned %s, want %s", n.pos, n.name, v.Kind, n.kind)
		}
		return v, nil
	case opNeg:
		v, err := evalNode(n.a, env)
		if err != nil {
			return Value{}, err
		}
		return Number(-v.num), nil
	case opNot:
		v, err := evalNode(n.a, env)
		if err != nil {
			return Value{}, err
		}
		return Bool(!v.bool_), nil
	case opAnd:
		v, err := evalNode(n.a, env)
		if err != nil {
			return Value{}, err
		}
		if !v.bool_ {
			return Bool(false), nil
		}
		w, err := evalNode(n.b, env)
		if err != nil {
			return Value{}, err
		}
		return Bool(w.bool_), nil
	case opOr:
		v, err := evalNode(n.a, env)
		if err != nil {
			return Value{}, err
		}
		if v.bool_ {
			return Bool(true), nil
		}
		w, err := evalNode(n.b, env)
		if err != nil {
			return Value{}, err
		}
		return Bool(w.bool_), nil
	case opCond:
		v, err := evalNode(n.a, env)
		if err != nil {
			return Value{}, err
		}
		if v.bool_ {
			return evalNode(n.b, env)
		}
		return evalNode(n.c, env)
	}
	a, err := evalNode(n.a, env)
	if err != nil {
		return Value{}, err
	}
	b, err := evalNode(n.b, env)
	if err != nil {
		return Value{}, err
	}
	switch n.op {
	case opAdd:
		return Number(a.num + b.num), nil
	case opSub:
		return Number(a.num - b.num), nil
	case opMul:
		return Number(a.num * b.num), nil
	case opDiv:
		if b.num == 0 {
			return Value{}, fmt.Errorf("expr: column %d: %w", n.pos, ErrDivisionByZero)
		}
		return Number(a.num / b.num), nil
	case opMod:
		if b.num == 0 {
			return Value{}, fmt.Errorf("expr: column %d: %w", n.pos, ErrDivisionByZero)
		}
		return Number(math.Mod(a.num, b.num)), nil
	case opEq:
		return Bool(valuesEqual(a, b)), nil
	case opNe:
		return Bool(!valuesEqual(a, b)), nil
	case opLt:
		return Bool(a.num < b.num), nil
	case opLe:
		return Bool(a.num <= b.num), nil
	case opGt:
		return Bool(a.num > b.num), nil
	case opGe:
		return Bool(a.num >= b.num), nil
	}
	return Value{}, fmt.Errorf("expr: column %d: unknown operator", n.pos)
}

// valuesEqual compares two values of the same kind, which Parse guaranteed.
func valuesEqual(a, b Value) bool {
	switch a.Kind {
	case KindNumber:
		return a.num == b.num
	case KindBool:
		return a.bool_ == b.bool_
	default:
		return a.str == b.str
	}
}
