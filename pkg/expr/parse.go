package expr

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Expr is one parsed and type-checked expression, safe to evaluate concurrently against different Envs.
type Expr struct {
	root *node
	src  string
}

// Source returns the expression source text passed to Parse or ParseVars.
func (e *Expr) Source() string {
	if e == nil {
		return ""
	}
	return e.src
}

// Kind returns the type the expression evaluates to.
func (e *Expr) Kind() Kind {
	if e == nil || e.root == nil {
		return KindNumber
	}
	return e.root.kind
}

type op uint8

const (
	opNumber op = iota
	opString
	opBool
	opVar
	opCall
	opNeg
	opNot
	opAdd
	opSub
	opMul
	opDiv
	opMod
	opEq
	opNe
	opLt
	opLe
	opGt
	opGe
	opAnd
	opOr
	opCond
)

type node struct {
	op      op
	kind    Kind
	pos     int
	num     float64
	str     string
	name    string
	fn      *Func
	builtin bool
	a       *node
	b       *node
	c       *node
	args    []*node
}

// builtins are the functions every expression may call; a funcs map passed to Parse may not redefine them.
func builtins() map[string]Func {
	one := []Kind{KindNumber}
	two := []Kind{KindNumber, KindNumber}
	return map[string]Func{
		"floor": {Params: one, Result: KindNumber, Call: func(a []Value) (Value, error) { return Number(floor(a[0].num)), nil }},
		"round": {Params: one, Result: KindNumber, Call: func(a []Value) (Value, error) { return Number(round(a[0].num)), nil }},
		"abs":   {Params: one, Result: KindNumber, Call: func(a []Value) (Value, error) { return Number(abs(a[0].num)), nil }},
		"min":   {Params: two, Result: KindNumber, Call: func(a []Value) (Value, error) { return Number(min(a[0].num, a[1].num)), nil }},
		"max":   {Params: two, Result: KindNumber, Call: func(a []Value) (Value, error) { return Number(max(a[0].num, a[1].num)), nil }},
		"clamp": {Params: []Kind{KindNumber, KindNumber, KindNumber}, Result: KindNumber, Call: func(a []Value) (Value, error) {
			if a[1].num > a[2].num {
				return Value{}, fmt.Errorf("expr: clamp low %v is above high %v", a[1].num, a[2].num)
			}
			return Number(min(max(a[0].num, a[1].num), a[2].num)), nil
		}},
	}
}

// Parse parses and type-checks src. names are the variables the expression may use, all numbers; funcs are the functions it may call beside the builtins floor, round, abs, min, max and clamp. A syntax or type error is a *ParseError with its column, and an expression over MaxNodes or MaxDepth is ErrCostLimit.
func Parse(src string, names []string, funcs map[string]Func) (*Expr, error) {
	vars := make(map[string]Kind, len(names))
	for _, name := range names {
		vars[name] = KindNumber
	}
	return parseExpr(src, vars, funcs, true)
}

// ParseVars parses and type-checks src with explicitly typed variables. Each entry in vars maps a variable name (which may include dots, such as "player.hp") to its Kind; funcs are the functions it may call beside the builtins floor, round, abs, min, max and clamp. A syntax or type error is a *ParseError with its column, and an expression over MaxNodes or MaxDepth is ErrCostLimit.
func ParseVars(src string, vars map[string]Kind, funcs map[string]Func) (*Expr, error) {
	copied := make(map[string]Kind, len(vars))
	for name, kind := range vars {
		copied[name] = kind
	}
	return parseExpr(src, copied, funcs, true)
}

// CheckSyntax validates src's grammar and enforces MaxNodes and MaxDepth without resolving variable or function names or checking types. Callers whose variable types or custom functions are bound later (such as dialogue scripts parsed before a runner is created) use CheckSyntax at load time and ParseVars at evaluation time.
func CheckSyntax(src string) error {
	_, err := parseExpr(src, nil, nil, false)
	return err
}

// VarNames checks src as CheckSyntax does and returns the distinct variable names it reads, sorted. Callers that bind variables lazily use it to learn which names to declare before ParseVars, and which values an expression depends on.
func VarNames(src string) ([]string, error) {
	e, err := parseExpr(src, nil, nil, false)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		if n.op == opVar {
			seen[n.name] = true
		}
		walk(n.a)
		walk(n.b)
		walk(n.c)
		for _, arg := range n.args {
			walk(arg)
		}
	}
	walk(e.root)
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func parseExpr(src string, vars map[string]Kind, funcs map[string]Func, checkTypes bool) (*Expr, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	builtinFuncs := builtins()
	known := make(map[string]Func, len(builtinFuncs)+len(funcs))
	for name, fn := range builtinFuncs {
		known[name] = fn
	}
	for name, fn := range funcs {
		if _, ok := known[name]; ok {
			return nil, &ParseError{Pos: 1, Msg: fmt.Sprintf("function %q is built in and cannot be replaced", name)}
		}
		known[name] = fn
	}
	p := &parser{toks: toks, funcs: known, builtinFuncs: builtinFuncs, vars: vars, checkTypes: checkTypes, depth: 0}
	n, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	if tok := p.peek(); tok.kind != tokEOF {
		return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("unexpected %q after the expression", tok.text)}
	}
	if p.nodes > MaxNodes {
		return nil, ErrCostLimit
	}
	return &Expr{root: n, src: src}, nil
}

// NodeCount returns how many syntax nodes the expression holds.
func (e *Expr) NodeCount() int {
	if e == nil {
		return 0
	}
	return countNodes(e.root)
}

func countNodes(n *node) int {
	if n == nil {
		return 0
	}
	c := 1 + countNodes(n.a) + countNodes(n.b) + countNodes(n.c)
	for _, arg := range n.args {
		c += countNodes(arg)
	}
	return c
}

type parser struct {
	toks         []token
	i            int
	funcs        map[string]Func
	builtinFuncs map[string]Func
	vars         map[string]Kind
	checkTypes   bool
	depth        int
	nodes        int
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tokEOF {
		p.i++
	}
	return t
}

func (p *parser) node(n *node) *node {
	p.nodes++
	return n
}

func (p *parser) enter(pos int) error {
	p.depth++
	if p.depth > MaxDepth {
		return ErrCostLimit
	}
	_ = pos
	return nil
}

func (p *parser) leave() { p.depth-- }

// parseTernary parses cond ? a : b, else the next precedence level up.
func (p *parser) parseTernary() (*node, error) {
	cond, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	tok := p.peek()
	if tok.kind != tokQuestion {
		return cond, nil
	}
	if err := p.enter(tok.pos); err != nil {
		return nil, err
	}
	defer p.leave()
	p.next()
	then, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokColon {
		return nil, &ParseError{Pos: p.peek().pos, Msg: "expected ':' in a ?: expression"}
	}
	p.next()
	otherwise, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	if p.checkTypes {
		if cond.kind != KindBool {
			return nil, &ParseError{Pos: cond.pos, Msg: fmt.Sprintf("the condition of ?: is %s, want bool", cond.kind)}
		}
		if then.kind != otherwise.kind {
			return nil, &ParseError{Pos: otherwise.pos, Msg: fmt.Sprintf("?: branches are %s and %s, want the same kind", then.kind, otherwise.kind)}
		}
	}
	return p.node(&node{op: opCond, kind: then.kind, pos: tok.pos, a: cond, b: then, c: otherwise}), nil
}

func (p *parser) parseOr() (*node, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		tok := p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		if p.checkTypes && (left.kind != KindBool || right.kind != KindBool) {
			return nil, &ParseError{Pos: tok.pos, Msg: "|| needs two bools"}
		}
		left = p.node(&node{op: opOr, kind: KindBool, pos: tok.pos, a: left, b: right})
	}
	return left, nil
}

func (p *parser) parseAnd() (*node, error) {
	left, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		tok := p.next()
		right, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		if p.checkTypes && (left.kind != KindBool || right.kind != KindBool) {
			return nil, &ParseError{Pos: tok.pos, Msg: "&& needs two bools"}
		}
		left = p.node(&node{op: opAnd, kind: KindBool, pos: tok.pos, a: left, b: right})
	}
	return left, nil
}

func (p *parser) parseEquality() (*node, error) {
	left, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for {
		tok := p.peek()
		if tok.kind != tokEq && tok.kind != tokNe {
			return left, nil
		}
		p.next()
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		if p.checkTypes && left.kind != right.kind {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("%s needs two values of the same kind, got %s and %s", tok.text, left.kind, right.kind)}
		}
		o := opEq
		if tok.kind == tokNe {
			o = opNe
		}
		left = p.node(&node{op: o, kind: KindBool, pos: tok.pos, a: left, b: right})
	}
}

func (p *parser) parseComparison() (*node, error) {
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	for {
		tok := p.peek()
		var o op
		switch tok.kind {
		case tokLt:
			o = opLt
		case tokLe:
			o = opLe
		case tokGt:
			o = opGt
		case tokGe:
			o = opGe
		default:
			return left, nil
		}
		p.next()
		right, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		if p.checkTypes && (left.kind != KindNumber || right.kind != KindNumber) {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("%s needs two numbers, got %s and %s", tok.text, left.kind, right.kind)}
		}
		left = p.node(&node{op: o, kind: KindBool, pos: tok.pos, a: left, b: right})
	}
}

func (p *parser) parseAdditive() (*node, error) {
	left, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for {
		tok := p.peek()
		if tok.kind != tokPlus && tok.kind != tokMinus {
			return left, nil
		}
		p.next()
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		if p.checkTypes && (left.kind != KindNumber || right.kind != KindNumber) {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("%s needs two numbers, got %s and %s", tok.text, left.kind, right.kind)}
		}
		o := opAdd
		if tok.kind == tokMinus {
			o = opSub
		}
		left = p.node(&node{op: o, kind: KindNumber, pos: tok.pos, a: left, b: right})
	}
}

func (p *parser) parseMultiplicative() (*node, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		tok := p.peek()
		if tok.kind != tokStar && tok.kind != tokSlash && tok.kind != tokPercent {
			return left, nil
		}
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		if p.checkTypes && (left.kind != KindNumber || right.kind != KindNumber) {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("%s needs two numbers, got %s and %s", tok.text, left.kind, right.kind)}
		}
		o := opMul
		switch tok.kind {
		case tokSlash:
			o = opDiv
		case tokPercent:
			o = opMod
		}
		left = p.node(&node{op: o, kind: KindNumber, pos: tok.pos, a: left, b: right})
	}
}

func (p *parser) parseUnary() (*node, error) {
	tok := p.peek()
	if tok.kind == tokMinus || tok.kind == tokBang {
		p.next()
		if err := p.enter(tok.pos); err != nil {
			return nil, err
		}
		defer p.leave()
		operand, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		if tok.kind == tokMinus {
			if p.checkTypes && operand.kind != KindNumber {
				return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("- needs a number, got %s", operand.kind)}
			}
			return p.node(&node{op: opNeg, kind: KindNumber, pos: tok.pos, a: operand}), nil
		}
		if p.checkTypes && operand.kind != KindBool {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("! needs a bool, got %s", operand.kind)}
		}
		return p.node(&node{op: opNot, kind: KindBool, pos: tok.pos, a: operand}), nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (*node, error) {
	tok := p.next()
	switch tok.kind {
	case tokNumber:
		v, err := strconv.ParseFloat(tok.text, 64)
		if err != nil {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("invalid number %q", tok.text)}
		}
		return p.node(&node{op: opNumber, kind: KindNumber, pos: tok.pos, num: v}), nil
	case tokString:
		return p.node(&node{op: opString, kind: KindString, pos: tok.pos, str: tok.str}), nil
	case tokTrue, tokFalse:
		return p.node(&node{op: opBool, kind: KindBool, pos: tok.pos, num: boolNumber(tok.kind == tokTrue)}), nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			return p.parseCall(tok)
		}
		if !p.checkTypes {
			return p.node(&node{op: opVar, kind: KindNumber, pos: tok.pos, name: tok.text}), nil
		}
		kind, ok := p.vars[tok.text]
		if !ok {
			return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("unknown variable %q", tok.text)}
		}
		return p.node(&node{op: opVar, kind: kind, pos: tok.pos, name: tok.text}), nil
	case tokLParen:
		if err := p.enter(tok.pos); err != nil {
			return nil, err
		}
		defer p.leave()
		n, err := p.parseTernary()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, &ParseError{Pos: p.peek().pos, Msg: "expected ')'"}
		}
		p.next()
		return n, nil
	default:
		return nil, &ParseError{Pos: tok.pos, Msg: fmt.Sprintf("unexpected %q", tok.text)}
	}
}

func (p *parser) parseCall(name token) (*node, error) {
	fn, ok := p.funcs[name.text]
	if p.checkTypes && !ok {
		return nil, &ParseError{Pos: name.pos, Msg: fmt.Sprintf("unknown function %q", name.text)}
	}
	if err := p.enter(name.pos); err != nil {
		return nil, err
	}
	defer p.leave()
	p.next() // (
	var args []*node
	if p.peek().kind != tokRParen {
		for {
			arg, err := p.parseTernary()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
			if p.peek().kind != tokComma {
				break
			}
			p.next()
		}
	}
	if p.peek().kind != tokRParen {
		return nil, &ParseError{Pos: p.peek().pos, Msg: "expected ')' after the arguments"}
	}
	p.next()
	if !p.checkTypes {
		return p.node(&node{op: opCall, kind: KindNumber, pos: name.pos, name: name.text, args: args}), nil
	}
	if len(args) != len(fn.Params) {
		return nil, &ParseError{Pos: name.pos, Msg: fmt.Sprintf("%s takes %d arguments, got %d", name.text, len(fn.Params), len(args))}
	}
	for i, param := range fn.Params {
		if args[i].kind != param {
			return nil, &ParseError{Pos: args[i].pos, Msg: fmt.Sprintf("%s argument %d is %s, want %s", name.text, i+1, args[i].kind, param)}
		}
	}
	_, builtin := p.builtinFuncs[name.text]
	return p.node(&node{op: opCall, kind: fn.Result, pos: name.pos, name: name.text, fn: &fn, builtin: builtin, args: args}), nil
}

func boolNumber(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

// Lexer.

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokNumber
	tokString
	tokIdent
	tokTrue
	tokFalse
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokPercent
	tokEq
	tokNe
	tokLt
	tokLe
	tokGt
	tokGe
	tokAnd
	tokOr
	tokBang
	tokQuestion
	tokColon
	tokLParen
	tokRParen
	tokComma
)

type token struct {
	kind tokKind
	text string
	str  string
	pos  int
}

func lex(src string) ([]token, error) {
	var toks []token
	i := 0
	for {
		for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
			i++
		}
		if i >= len(src) {
			toks = append(toks, token{kind: tokEOF, pos: i + 1})
			return toks, nil
		}
		start := i + 1
		c := src[i]
		switch {
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
			begin := i
			for i < len(src) && (src[i] >= '0' && src[i] <= '9' || src[i] == '.') {
				i++
			}
			toks = append(toks, token{kind: tokNumber, text: src[begin:i], pos: start})
		case c == '"' || c == '\'':
			quote := c
			i++
			var b strings.Builder
			for {
				if i >= len(src) {
					return nil, &ParseError{Pos: start, Msg: "unterminated string"}
				}
				if src[i] == quote {
					i++
					break
				}
				if src[i] == '\\' && i+1 < len(src) {
					i++
					switch src[i] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case '\\':
						b.WriteByte('\\')
					case '"':
						b.WriteByte('"')
					case '\'':
						b.WriteByte('\'')
					default:
						b.WriteByte(src[i])
					}
					i++
					continue
				}
				b.WriteByte(src[i])
				i++
			}
			toks = append(toks, token{kind: tokString, str: b.String(), text: src[start-1 : i], pos: start})
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			begin := i
			for i < len(src) {
				ch := src[i]
				if ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' {
					i++
					continue
				}
				if ch == '.' && i+1 < len(src) {
					next := src[i+1]
					if next == '_' || next >= 'a' && next <= 'z' || next >= 'A' && next <= 'Z' || next >= '0' && next <= '9' {
						i += 2
						continue
					}
				}
				break
			}
			word := src[begin:i]
			kind := tokIdent
			switch word {
			case "true":
				kind = tokTrue
			case "false":
				kind = tokFalse
			}
			toks = append(toks, token{kind: kind, text: word, pos: start})
		default:
			begin := i
			kind := tokEOF
			switch c {
			case '+':
				kind = tokPlus
			case '-':
				kind = tokMinus
			case '*':
				kind = tokStar
			case '/':
				kind = tokSlash
			case '%':
				kind = tokPercent
			case '(':
				kind = tokLParen
			case ')':
				kind = tokRParen
			case ',':
				kind = tokComma
			case '?':
				kind = tokQuestion
			case ':':
				kind = tokColon
			case '!':
				if i+1 < len(src) && src[i+1] == '=' {
					i++
					kind = tokNe
				} else {
					kind = tokBang
				}
			case '=':
				if i+1 < len(src) && src[i+1] == '=' {
					i++
					kind = tokEq
				} else {
					return nil, &ParseError{Pos: start, Msg: "expected '=='"}
				}
			case '<':
				if i+1 < len(src) && src[i+1] == '=' {
					i++
					kind = tokLe
				} else {
					kind = tokLt
				}
			case '>':
				if i+1 < len(src) && src[i+1] == '=' {
					i++
					kind = tokGe
				} else {
					kind = tokGt
				}
			case '&':
				if i+1 < len(src) && src[i+1] == '&' {
					i++
					kind = tokAnd
				} else {
					return nil, &ParseError{Pos: start, Msg: "expected '&&'"}
				}
			case '|':
				if i+1 < len(src) && src[i+1] == '|' {
					i++
					kind = tokOr
				} else {
					return nil, &ParseError{Pos: start, Msg: "expected '||'"}
				}
			}
			if kind == tokEOF {
				return nil, &ParseError{Pos: start, Msg: fmt.Sprintf("unexpected character %q", c)}
			}
			i++
			toks = append(toks, token{kind: kind, text: src[begin:i], pos: start})
		}
	}
}
