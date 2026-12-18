package dialogue

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
)

type exprEnv struct {
	store   *flow.Vars
	vars    map[string]any
	visited map[string]int
	funcs   map[string]expr.Func
}

func (e *exprEnv) lookup(name string) any {
	v, _ := e.lookupOK(name)
	return v
}

func (e *exprEnv) lookupOK(name string) (any, bool) {
	if e.store != nil {
		if v, ok := e.store.Get(name); ok {
			return normalizeDialogueValue(v), true
		}
		return nil, false
	}
	if e.vars == nil {
		return nil, false
	}
	v, ok := e.vars[name]
	return v, ok
}

func (e *exprEnv) exprFuncs() map[string]expr.Func {
	funcs := make(map[string]expr.Func, 2+len(e.funcs))
	funcs["visited"] = expr.Func{
		Params: []expr.Kind{expr.KindString},
		Result: expr.KindBool,
		Call: func(args []expr.Value) (expr.Value, error) {
			target, _ := args[0].AsString()
			return expr.Bool(e.visited != nil && e.visited[target] > 0), nil
		},
	}
	funcs["visited_count"] = expr.Func{
		Params: []expr.Kind{expr.KindString},
		Result: expr.KindNumber,
		Call: func(args []expr.Value) (expr.Value, error) {
			target, _ := args[0].AsString()
			count := 0
			if e.visited != nil {
				count = e.visited[target]
			}
			return expr.Number(float64(count)), nil
		},
	}
	for name, fn := range e.funcs {
		funcs[name] = fn
	}
	return funcs
}

type dialogueExpr struct {
	src      string
	vars     []string
	isSingle bool
}

func parseDialogueExpr(src string) (*dialogueExpr, error) {
	norm, vars, isSingle, err := normalizeYarnExpr(src)
	if err != nil {
		return nil, err
	}
	if err := expr.CheckSyntax(norm); err != nil {
		return nil, err
	}
	return &dialogueExpr{
		src:      norm,
		vars:     vars,
		isSingle: isSingle,
	}, nil
}

func (d *dialogueExpr) eval(env *exprEnv) (any, error) {
	return evalDialogueExpr(d, env, false)
}

func (d *dialogueExpr) evalCond(env *exprEnv) (bool, error) {
	v, err := evalDialogueExpr(d, env, true)
	if err != nil {
		return false, err
	}
	return toDialogueBool(v), nil
}

func evalDialogueExpr(d *dialogueExpr, env *exprEnv, preferBool bool) (any, error) {
	if d == nil {
		return nil, nil
	}
	varKinds := make(map[string]expr.Kind, len(d.vars))
	varVals := make(map[string]expr.Value, len(d.vars))
	var unset []string
	seen := make(map[string]struct{}, len(d.vars))

	for _, name := range d.vars {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		raw, ok := env.lookupOK(name)
		if !ok || raw == nil {
			unset = append(unset, name)
			continue
		}
		ev, err := exprValueFromDialogue(raw)
		if err != nil {
			return nil, err
		}
		varKinds[name] = ev.Kind
		varVals[name] = ev
	}

	if d.isSingle && len(unset) == 1 {
		return nil, nil
	}

	funcs := env.exprFuncs()

	tryEval := func() (any, error) {
		compiled, err := expr.ParseVars(d.src, varKinds, funcs)
		if err != nil {
			return nil, err
		}
		val, err := compiled.Eval(&expr.Env{
			Vars: func(name string) (expr.Value, bool) {
				v, ok := varVals[name]
				return v, ok
			},
			Funcs: funcs,
		})
		if err != nil {
			return nil, err
		}
		return dialogueValueFromExpr(val), nil
	}

	var firstErr error
	if len(unset) == 0 {
		val, err := tryEval()
		if err == nil {
			return val, nil
		}
		firstErr = err
	} else {
		order := []expr.Kind{expr.KindNumber, expr.KindBool, expr.KindString}
		if preferBool {
			order = []expr.Kind{expr.KindBool, expr.KindNumber, expr.KindString}
		}
		for _, k := range order {
			zero := zeroExprValue(k)
			for _, name := range unset {
				varKinds[name] = k
				varVals[name] = zero
			}
			val, err := tryEval()
			if err == nil {
				return val, nil
			}
			if firstErr == nil {
				firstErr = err
			}
		}
		// When multiple unset variables appear in the same expression with different
		// expected kinds (e.g. <<if $flag && $count > 0>>), search per-variable kinds
		// deterministically within a small bound.
		const maxMixedUnsetVars = 6
		if len(unset) > 1 && len(unset) <= maxMixedUnsetVars {
			var search func(idx int, uniform bool, firstKind expr.Kind) (any, bool)
			search = func(idx int, uniform bool, firstKind expr.Kind) (any, bool) {
				if idx == len(unset) {
					if uniform {
						return nil, false
					}
					val, err := tryEval()
					if err == nil {
						return val, true
					}
					return nil, false
				}
				name := unset[idx]
				for _, k := range order {
					varKinds[name] = k
					varVals[name] = zeroExprValue(k)
					nextUniform := uniform
					nextFirst := firstKind
					if idx == 0 {
						nextFirst = k
					} else if k != firstKind {
						nextUniform = false
					}
					if val, ok := search(idx+1, nextUniform, nextFirst); ok {
						return val, true
					}
				}
				return nil, false
			}
			if val, ok := search(0, true, 0); ok {
				return val, nil
			}
		}
	}

	// Yarn allows '+' to concatenate strings with any value (e.g. "Result=" + $c).
	// pkg/expr intentionally keeps '+' numeric, so fall back to top-level '+' concatenation
	// only when at least one part evaluates to a string.
	if parts := splitTopLevelPlus(d.src); len(parts) > 1 {
		var sb strings.Builder
		hasString := false
		concatOK := true
		for _, part := range parts {
			sub, err := parseDialogueExpr(part)
			if err != nil {
				concatOK = false
				break
			}
			v, err := evalDialogueExpr(sub, env, false)
			if err != nil {
				return nil, err
			}
			if _, ok := v.(string); ok {
				hasString = true
			}
			sb.WriteString(formatDialogueValue(v))
		}
		if concatOK && hasString {
			return sb.String(), nil
		}
	}

	return nil, firstErr
}

func exprValueFromDialogue(val any) (expr.Value, error) {
	switch v := normalizeDialogueValue(val).(type) {
	case bool:
		return expr.Bool(v), nil
	case float64:
		return expr.Number(v), nil
	case string:
		return expr.String(v), nil
	default:
		return expr.Value{}, fmt.Errorf("dialogue: unsupported value %T", val)
	}
}

func dialogueValueFromExpr(v expr.Value) any {
	switch v.Kind {
	case expr.KindBool:
		b, _ := v.AsBool()
		return b
	case expr.KindNumber:
		n, _ := v.AsNumber()
		return n
	case expr.KindString:
		s, _ := v.AsString()
		return s
	default:
		return nil
	}
}

func zeroExprValue(k expr.Kind) expr.Value {
	switch k {
	case expr.KindBool:
		return expr.Bool(false)
	case expr.KindString:
		return expr.String("")
	default:
		return expr.Number(0)
	}
}

// normalizeYarnExpr translates Yarn Spinner surface syntax into pkg/expr syntax:
//   - $var -> var (collecting referenced variable names for Script.VarRefs)
//   - keyword operators: and -> &&, or -> ||, not -> !, is -> ==
//   - visited(Node) / visited_count(Node) with bare identifier -> visited("Node") / visited_count("Node")
//   - unary '+' -> omitted
func normalizeYarnExpr(src string) (string, []string, bool, error) {
	var out strings.Builder
	out.Grow(len(src))
	var vars []string
	tokenCount := 0
	singleVar := false
	expectOperand := true

	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			out.WriteByte(c)
			i++
			continue
		}

		// String literals: copy verbatim.
		if c == '"' || c == '\'' {
			quote := c
			start := i
			i++
			closed := false
			for i < n {
				if src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == quote {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return "", nil, false, fmt.Errorf("unterminated string literal at offset %d", start)
			}
			out.WriteString(src[start:i])
			tokenCount++
			expectOperand = false
			continue
		}

		// Yarn variable: $name
		if c == '$' {
			start := i
			i++
			nameStart := i
			for i < n {
				nr, nsize := utf8.DecodeRuneInString(src[i:])
				if i == nameStart {
					if !unicode.IsLetter(nr) && nr != '_' {
						break
					}
				} else if !unicode.IsLetter(nr) && !unicode.IsDigit(nr) && nr != '_' {
					break
				}
				i += nsize
			}
			if i == nameStart {
				return "", nil, false, fmt.Errorf("expected variable name after '$' at offset %d", start)
			}
			name := src[nameStart:i]
			out.WriteString(name)
			vars = append(vars, name)
			tokenCount++
			singleVar = tokenCount == 1
			expectOperand = false
			continue
		}

		// Numbers: copy verbatim.
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.') {
				i++
			}
			out.WriteString(src[start:i])
			tokenCount++
			expectOperand = false
			continue
		}

		// Identifiers, keywords, and function calls.
		r, size := utf8.DecodeRuneInString(src[i:])
		if unicode.IsLetter(r) || r == '_' {
			start := i
			i += size
			for i < n {
				nr, nsize := utf8.DecodeRuneInString(src[i:])
				if !unicode.IsLetter(nr) && !unicode.IsDigit(nr) && nr != '_' {
					break
				}
				i += nsize
			}
			word := src[start:i]
			switch word {
			case "true", "false":
				out.WriteString(word)
				tokenCount++
				expectOperand = false
			case "and":
				out.WriteString("&&")
				tokenCount++
				expectOperand = true
			case "or":
				out.WriteString("||")
				tokenCount++
				expectOperand = true
			case "not":
				out.WriteString("!")
				tokenCount++
				expectOperand = true
			case "is":
				out.WriteString("==")
				tokenCount++
				expectOperand = true
			default:
				// Check whether this identifier is a function call.
				j := i
				for j < n && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r') {
					j++
				}
				if j < n && src[j] == '(' {
					if word == "visited" || word == "visited_count" {
						if target, closeIdx, ok := matchBareNodeArg(src, j); ok {
							out.WriteString(word)
							out.WriteByte('(')
							out.WriteString(strconv.Quote(target))
							out.WriteByte(')')
							i = closeIdx + 1
							tokenCount++
							expectOperand = false
							continue
						}
					}
					out.WriteString(word)
					tokenCount++
					expectOperand = false
				} else {
					out.WriteString(word)
					vars = append(vars, word)
					tokenCount++
					singleVar = tokenCount == 1
					expectOperand = false
				}
			}
			continue
		}

		// Unary '+' is accepted in Yarn expressions; omit it for pkg/expr.
		if c == '+' && expectOperand {
			i++
			tokenCount++
			continue
		}

		// Two-character operators.
		if i+1 < n {
			two := src[i : i+2]
			switch two {
			case "==", "!=", "<=", ">=", "&&", "||":
				out.WriteString(two)
				i += 2
				tokenCount++
				expectOperand = true
				continue
			}
		}

		// Single-character punctuation / operators.
		out.WriteByte(c)
		i++
		tokenCount++
		switch c {
		case ')':
			expectOperand = false
		default:
			expectOperand = true
		}
	}

	if tokenCount != 1 {
		singleVar = false
	}
	return out.String(), vars, singleVar, nil
}

// matchBareNodeArg reports whether src[openParen:] begins with "(Ident)" where Ident is a
// single bare identifier (not $var, true, false, or a nested expression).
func matchBareNodeArg(src string, openParen int) (string, int, bool) {
	i := openParen + 1
	n := len(src)
	for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	if i >= n {
		return "", 0, false
	}
	r, size := utf8.DecodeRuneInString(src[i:])
	if !unicode.IsLetter(r) && r != '_' {
		return "", 0, false
	}
	start := i
	i += size
	for i < n {
		nr, nsize := utf8.DecodeRuneInString(src[i:])
		if !unicode.IsLetter(nr) && !unicode.IsDigit(nr) && nr != '_' {
			break
		}
		i += nsize
	}
	word := src[start:i]
	if word == "true" || word == "false" {
		return "", 0, false
	}
	for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	if i >= n || src[i] != ')' {
		return "", 0, false
	}
	return word, i, true
}

// splitTopLevelPlus splits src at top-level '+' tokens outside parentheses and string literals.
// It returns nil if a lower-precedence operator appears at top level so precedence is never broken.
func splitTopLevelPlus(src string) []string {
	var parts []string
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(src) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '?', ':', '|', '&', '=', '<', '>':
			if depth == 0 {
				return nil
			}
		case '+':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(src[start:i]))
				start = i + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(src[start:]))
	return parts
}

func normalizeDialogueValue(val any) any {
	switch v := val.(type) {
	case nil:
		return nil
	case bool:
		return v
	case string:
		return v
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int8:
		return float64(v)
	case int16:
		return float64(v)
	case int32:
		return float64(v)
	case int64:
		return float64(v)
	case uint:
		return float64(v)
	case uint8:
		return float64(v)
	case uint16:
		return float64(v)
	case uint32:
		return float64(v)
	case uint64:
		return float64(v)
	default:
		return v
	}
}

func toDialogueBool(val any) bool {
	switch v := normalizeDialogueValue(val).(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0 && !math.IsNaN(v)
	case string:
		return v != ""
	default:
		return true
	}
}

func toDialogueNumber(val any) (float64, error) {
	switch v := normalizeDialogueValue(val).(type) {
	case nil:
		return 0, nil
	case float64:
		return v, nil
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, fmt.Errorf("dialogue: cannot convert %q to number", v)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("dialogue: unsupported numeric value %T", val)
	}
}

func formatDialogueValue(val any) string {
	switch v := normalizeDialogueValue(val).(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return strconv.FormatFloat(v, 'g', -1, 64)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// validateInterpolations verifies that every unescaped {expr} placeholder in raw parses cleanly.
func validateInterpolations(raw string) error {
	_, err := interpolateText(raw, nil)
	return err
}

// interpolateText evaluates unescaped {expr} placeholders in raw. When env is nil, expressions are parsed and validated without evaluating.
func interpolateText(raw string, env *exprEnv) (string, error) {
	var sb strings.Builder
	sb.Grow(len(raw))
	i := 0
	n := len(raw)
	for i < n {
		if raw[i] == '\\' && i+1 < n {
			next := raw[i+1]
			if next == '{' || next == '}' || next == '\\' {
				sb.WriteByte(next)
				i += 2
				continue
			}
		}
		if raw[i] != '{' {
			sb.WriteByte(raw[i])
			i++
			continue
		}
		// Find matching '}' respecting quoted strings inside the expression.
		j := i + 1
		inQuote := byte(0)
		found := false
		for j < n {
			c := raw[j]
			if inQuote != 0 {
				if c == '\\' && j+1 < n {
					j += 2
					continue
				}
				if c == inQuote {
					inQuote = 0
				}
				j++
				continue
			}
			if c == '"' || c == '\'' {
				inQuote = c
				j++
				continue
			}
			if c == '}' {
				found = true
				break
			}
			j++
		}
		if !found {
			return "", fmt.Errorf("unclosed '{' interpolation")
		}
		exprSrc := strings.TrimSpace(raw[i+1 : j])
		if exprSrc == "" {
			return "", fmt.Errorf("empty '{}' interpolation")
		}
		dexpr, err := parseDialogueExpr(exprSrc)
		if err != nil {
			return "", fmt.Errorf("invalid interpolation {%s}: %w", exprSrc, err)
		}
		if env != nil {
			val, err := dexpr.eval(env)
			if err != nil {
				return "", err
			}
			sb.WriteString(formatDialogueValue(val))
		}
		i = j + 1
	}
	return sb.String(), nil
}

// collectExprVars appends every variable name referenced by e to out.
func collectExprVars(e *dialogueExpr, out *[]string) {
	if e == nil {
		return
	}
	*out = append(*out, e.vars...)
}

// collectInterpolationVars appends every variable name referenced inside unescaped {expr} placeholders in raw.
func collectInterpolationVars(raw string, out *[]string) {
	i := 0
	n := len(raw)
	for i < n {
		if raw[i] == '\\' && i+1 < n {
			next := raw[i+1]
			if next == '{' || next == '}' || next == '\\' {
				i += 2
				continue
			}
		}
		if raw[i] != '{' {
			i++
			continue
		}
		j := i + 1
		inQuote := byte(0)
		found := false
		for j < n {
			c := raw[j]
			if inQuote != 0 {
				if c == '\\' && j+1 < n {
					j += 2
					continue
				}
				if c == inQuote {
					inQuote = 0
				}
				j++
				continue
			}
			if c == '"' || c == '\'' {
				inQuote = c
				j++
				continue
			}
			if c == '}' {
				found = true
				break
			}
			j++
		}
		if !found {
			return
		}
		exprSrc := strings.TrimSpace(raw[i+1 : j])
		if dexpr, err := parseDialogueExpr(exprSrc); err == nil {
			collectExprVars(dexpr, out)
		}
		i = j + 1
	}
}
