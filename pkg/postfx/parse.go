package postfx

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type effectSegKind uint8

const (
	segLiteral effectSegKind = iota
	segUniform
	segDecl
	segInput
	segInputSize
	segTexture
	segTextureSize
	segParam
)

type effectSegment struct {
	kind     effectSegKind
	text     string
	paramIdx int
}

type effectTemplate struct {
	uniforms    []string
	usesTexture bool
	segments    []effectSegment
}

type paramEffectTemplate struct {
	template *effectTemplate
	parts    []string
}

func (t *effectTemplate) render(i, slot int, params []string) string {
	var b strings.Builder
	for _, s := range t.segments {
		switch s.kind {
		case segLiteral:
			b.WriteString(s.text)
		case segUniform:
			b.WriteString(uniformPrefix(i))
			b.WriteString(s.text)
		case segDecl:
			b.WriteString(declPrefix(i))
			b.WriteString(s.text)
		case segInput:
			b.WriteString(inputOf(i))
		case segInputSize:
			b.WriteString("image0Size")
		case segTexture:
			switch {
			case slot > 0:
				fmt.Fprintf(&b, "image%dAt", slot)
			case slot < 0:
				b.WriteString(declPrefix(i))
				b.WriteString("emptyTexAt")
			default:
				b.WriteString(textureName)
			}
		case segTextureSize:
			switch {
			case slot > 0:
				fmt.Fprintf(&b, "image%dSize", slot)
			case slot < 0:
				b.WriteString(declPrefix(i))
				b.WriteString("emptyTexSize")
			default:
				b.WriteString(textureSizeName)
			}
		case segParam:
			b.WriteString(params[s.paramIdx])
		}
	}
	return strings.TrimSpace(b.String())
}

func (t *effectTemplate) uniformMap() map[string]bool {
	out := make(map[string]bool, len(t.uniforms))
	for _, name := range t.uniforms {
		out[name] = true
	}
	return out
}

// lookupBuiltinTemplate returns a pre-parsed built-in template for src (and any
// extracted numeric parameters for parameterized built-ins such as
// ColorVisionEffect), or (nil, nil) when src is a custom effect.
func lookupBuiltinTemplate(src string) (*effectTemplate, []string) {
	if t, ok := builtinTemplates[src]; ok {
		return t, nil
	}
	for i := range parameterizedBuiltinTemplates {
		pt := &parameterizedBuiltinTemplates[i]
		if params, ok := matchParamParts(src, pt.parts); ok {
			return pt.template, params
		}
	}
	return nil, nil
}

func matchParamParts(src string, parts []string) ([]string, bool) {
	if len(parts) < 2 || !strings.HasPrefix(src, parts[0]) || !strings.HasSuffix(src, parts[len(parts)-1]) {
		return nil, false
	}
	rest := src[len(parts[0]):]
	params := make([]string, 0, len(parts)-1)
	for i := 1; i < len(parts); i++ {
		sep := parts[i]
		var idx int
		if i == len(parts)-1 {
			if len(rest) < len(sep) || rest[len(rest)-len(sep):] != sep {
				return nil, false
			}
			idx = len(rest) - len(sep)
		} else {
			idx = strings.Index(rest, sep)
			if idx < 0 {
				return nil, false
			}
		}
		param := rest[:idx]
		if !isSimpleFloatLiteral(param) {
			return nil, false
		}
		params = append(params, param)
		rest = rest[idx+len(sep):]
	}
	if len(rest) != 0 {
		return nil, false
	}
	return params, true
}

func isSimpleFloatLiteral(s string) bool {
	if len(s) == 0 {
		return false
	}
	i := 0
	if s[i] == '-' || s[i] == '+' {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	return digits > 0 && i == len(s)
}

// --- Pure-Go Kage effect lexer & lexical-scope analyzer (zero go/parser) ---

type kageTokKind uint8

const (
	kTokEOF kageTokKind = iota
	kTokIdent
	kTokNumber
	kTokString
	kTokRune
	kTokSemi
	kTokOp // punctuation or operator
)

type srcPos struct {
	line int
	col  int
}

func (p srcPos) String() string {
	return fmt.Sprintf("%d:%d", p.line, p.col)
}

type kageToken struct {
	kind  kageTokKind
	lit   string
	start int
	end   int
	pos   srcPos
}

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true,
	"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
	"func": true, "go": true, "goto": true, "if": true, "import": true,
	"interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
}

func (t kageToken) isKw(kw string) bool {
	return t.kind == kTokIdent && t.lit == kw
}

func (t kageToken) isIdent() bool {
	return t.kind == kTokIdent && !goKeywords[t.lit]
}

func (t kageToken) isOp(op string) bool {
	return t.kind == kTokOp && t.lit == op
}

func scanKage(src string) ([]kageToken, error) {
	var toks []kageToken
	var delimStack []kageToken

	line := 1
	lineStart := 0
	i := 0
	n := len(src)

	posAt := func(off int) srcPos {
		return srcPos{line: line, col: off - lineStart + 1}
	}
	insertSemi := false
	emitSemi := func(off int, p srcPos) {
		toks = append(toks, kageToken{kind: kTokSemi, lit: ";", start: off, end: off, pos: p})
		insertSemi = false
	}

	for i < n {
		c := src[i]
		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '\n' {
			if insertSemi {
				emitSemi(i, posAt(i))
			}
			i++
			line++
			lineStart = i
			continue
		}
		// Comments
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			startPos := posAt(i)
			startOff := i
			i += 2
			hasNL := false
			closed := false
			for i+1 < n {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				if src[i] == '\n' {
					hasNL = true
					i++
					line++
					lineStart = i
					continue
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%s: comment not terminated", startPos)
			}
			if hasNL && insertSemi {
				emitSemi(startOff, startPos)
			}
			continue
		}

		start := i
		p := posAt(start)

		// String literals
		if c == '"' {
			i++
			closed := false
			for i < n {
				if src[i] == '\\' {
					if i+1 >= n || src[i+1] == '\n' {
						return nil, fmt.Errorf("%s: string literal not terminated", p)
					}
					i += 2
					continue
				}
				if src[i] == '"' {
					i++
					closed = true
					break
				}
				if src[i] == '\n' {
					return nil, fmt.Errorf("%s: string literal not terminated", p)
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%s: string literal not terminated", p)
			}
			toks = append(toks, kageToken{kind: kTokString, lit: src[start:i], start: start, end: i, pos: p})
			insertSemi = true
			continue
		}
		if c == '`' {
			i++
			closed := false
			for i < n {
				if src[i] == '`' {
					i++
					closed = true
					break
				}
				if src[i] == '\n' {
					i++
					line++
					lineStart = i
					continue
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%s: raw string literal not terminated", p)
			}
			toks = append(toks, kageToken{kind: kTokString, lit: src[start:i], start: start, end: i, pos: p})
			insertSemi = true
			continue
		}
		if c == '\'' {
			i++
			closed := false
			for i < n {
				if src[i] == '\\' {
					if i+1 >= n || src[i+1] == '\n' {
						return nil, fmt.Errorf("%s: rune literal not terminated", p)
					}
					i += 2
					continue
				}
				if src[i] == '\'' {
					i++
					closed = true
					break
				}
				if src[i] == '\n' {
					return nil, fmt.Errorf("%s: rune literal not terminated", p)
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%s: rune literal not terminated", p)
			}
			toks = append(toks, kageToken{kind: kTokRune, lit: src[start:i], start: start, end: i, pos: p})
			insertSemi = true
			continue
		}

		// Numbers (including leading '.' followed by a digit)
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			i = scanNumber(src, i)
			toks = append(toks, kageToken{kind: kTokNumber, lit: src[start:i], start: start, end: i, pos: p})
			insertSemi = true
			continue
		}

		// Identifiers and keywords
		r, w := utf8.DecodeRuneInString(src[i:])
		if r == '_' || unicode.IsLetter(r) {
			i += w
			for i < n {
				r2, w2 := utf8.DecodeRuneInString(src[i:])
				if r2 == '_' || unicode.IsLetter(r2) || unicode.IsDigit(r2) {
					i += w2
				} else {
					break
				}
			}
			lit := src[start:i]
			toks = append(toks, kageToken{kind: kTokIdent, lit: lit, start: start, end: i, pos: p})
			if !goKeywords[lit] || lit == "break" || lit == "continue" || lit == "fallthrough" || lit == "return" {
				insertSemi = true
			} else {
				insertSemi = false
			}
			continue
		}

		// Multi-char operators and punctuation
		op := scanOperator(src, i)
		if op == "" {
			return nil, fmt.Errorf("%s: illegal character %q", p, r)
		}
		i += len(op)
		if op == ";" {
			toks = append(toks, kageToken{kind: kTokSemi, lit: ";", start: start, end: i, pos: p})
			insertSemi = false
			continue
		}
		tok := kageToken{kind: kTokOp, lit: op, start: start, end: i, pos: p}
		switch op {
		case "(", "[", "{":
			delimStack = append(delimStack, tok)
		case ")", "]", "}":
			if len(delimStack) == 0 {
				return nil, fmt.Errorf("%s: expected operand, found '%s'", p, op)
			}
			open := delimStack[len(delimStack)-1]
			want := matchingClose(open.lit)
			if op != want {
				return nil, fmt.Errorf("%s: expected operand, found '%s'", p, op)
			}
			delimStack = delimStack[:len(delimStack)-1]
		}
		toks = append(toks, tok)
		insertSemi = op == "++" || op == "--" || op == ")" || op == "]" || op == "}"
	}

	eofPos := posAt(n)
	if insertSemi {
		emitSemi(n, eofPos)
	}
	if len(delimStack) > 0 {
		open := delimStack[len(delimStack)-1]
		return nil, fmt.Errorf("%s: expected '%s', found 'EOF'", eofPos, matchingClose(open.lit))
	}
	toks = append(toks, kageToken{kind: kTokEOF, start: n, end: n, pos: eofPos})
	return toks, nil
}

func matchingClose(open string) string {
	switch open {
	case "(":
		return ")"
	case "[":
		return "]"
	case "{":
		return "}"
	default:
		return ""
	}
}

func scanNumber(src string, i int) int {
	n := len(src)
	isHex := false
	if src[i] == '0' && i+1 < n {
		switch src[i+1] {
		case 'x', 'X':
			isHex = true
			i += 2
		case 'b', 'B', 'o', 'O':
			i += 2
		}
	}
	for i < n {
		c := src[i]
		if (c >= '0' && c <= '9') || c == '_' || (isHex && ((c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'))) {
			i++
			continue
		}
		if c == '.' {
			i++
			continue
		}
		if (!isHex && (c == 'e' || c == 'E')) || (isHex && (c == 'p' || c == 'P')) {
			i++
			if i < n && (src[i] == '+' || src[i] == '-') {
				i++
			}
			continue
		}
		if c == 'i' {
			i++
		}
		break
	}
	return i
}

func scanOperator(src string, i int) string {
	rem := src[i:]
	for _, op := range []string{
		"...", "<<=", ">>=", "&^=",
		":=", "==", "!=", "<=", ">=", "&&", "||", "<-", "++", "--",
		"<<", ">>", "&^", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
	} {
		if strings.HasPrefix(rem, op) {
			return op
		}
	}
	switch src[i] {
	case '+', '-', '*', '/', '%', '&', '|', '^', '<', '>', '=', '!', '~',
		'(', ')', '[', ']', '{', '}', ',', '.', ';', ':':
		return src[i : i+1]
	}
	return ""
}

type pkgDeclKind uint8

const (
	declVar pkgDeclKind = iota + 1
	declConst
	declType
	declFunc
)

type pkgDecl struct {
	kind pkgDeclKind
	pos  srcPos
}

type effectEdit struct {
	at, end int
	kind    effectSegKind
	text    string
}

// parseEffect parses a custom Kage effect source without go/parser, validating
// chain rules and building an effectTemplate for deterministic renaming.
func parseEffect(src string) (*effectTemplate, error) {
	toks, err := scanKage(src)
	if err != nil {
		return nil, err
	}
	if len(toks) < 2 || !toks[0].isKw("package") || !toks[1].isIdent() {
		pos := srcPos{line: 1, col: 1}
		if len(toks) > 0 {
			pos = toks[0].pos
		}
		return nil, fmt.Errorf("%s: expected 'package'", pos)
	}
	pkgNameEnd := toks[1].end
	idx := 2
	if toks[idx].kind == kTokSemi {
		idx++
	}

	// Pass 1: check imports and collect package-level declarations.
	pkgDecls := map[string]pkgDecl{}
	if err := collectPkgDecls(toks, idx, pkgDecls); err != nil {
		return nil, err
	}
	for _, name := range []string{inputName, inputSizeName, textureName, textureSizeName, fragmentName} {
		if d, ok := pkgDecls[name]; ok {
			return nil, fmt.Errorf("%s: %s is the chain's, which an effect does not declare", d.pos, name)
		}
	}
	if d, ok := pkgDecls[entryName]; !ok || d.kind != declFunc {
		return nil, fmt.Errorf("an effect declares func %s(pos vec2) vec4", entryName)
	}

	// Pass 2: walk all declarations with lexical scoping, validate identifiers, and record rename edits.
	a := &effectAnalyzer{
		toks:     toks,
		pkgDecls: pkgDecls,
	}
	if err := a.walkTopLevel(idx); err != nil {
		return nil, err
	}

	var uniforms []string
	for name, d := range pkgDecls {
		if d.kind == declVar {
			uniforms = append(uniforms, name)
		}
	}
	slices.Sort(uniforms)
	slices.SortFunc(a.edits, func(x, y effectEdit) int { return x.at - y.at })

	var segs []effectSegment
	at := pkgNameEnd
	for _, e := range a.edits {
		if e.at > at {
			segs = append(segs, effectSegment{kind: segLiteral, text: src[at:e.at]})
		}
		segs = append(segs, effectSegment{kind: e.kind, text: e.text})
		at = e.end
	}
	if at < len(src) {
		segs = append(segs, effectSegment{kind: segLiteral, text: src[at:]})
	}
	if len(segs) > 0 && segs[0].kind == segLiteral {
		segs[0].text = strings.TrimLeft(segs[0].text, " \t\r\n")
		if segs[0].text == "" {
			segs = segs[1:]
		}
	}
	if len(segs) > 0 && segs[len(segs)-1].kind == segLiteral {
		segs[len(segs)-1].text = strings.TrimRight(segs[len(segs)-1].text, " \t\r\n")
		if segs[len(segs)-1].text == "" {
			segs = segs[:len(segs)-1]
		}
	}
	return &effectTemplate{
		uniforms:    uniforms,
		usesTexture: a.usesTexture,
		segments:    segs,
	}, nil
}

func skipGroup(toks []kageToken, i int) int {
	depth := 0
	for i < len(toks) && toks[i].kind != kTokEOF {
		if toks[i].isOp("(") || toks[i].isOp("[") || toks[i].isOp("{") {
			depth++
		} else if toks[i].isOp(")") || toks[i].isOp("]") || toks[i].isOp("}") {
			depth--
			if depth <= 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

func skipToSpecEnd(toks []kageToken, i, limit int) int {
	depth := 0
	for i < limit && i < len(toks) && toks[i].kind != kTokEOF {
		if toks[i].isOp("(") || toks[i].isOp("[") || toks[i].isOp("{") {
			depth++
		} else if toks[i].isOp(")") || toks[i].isOp("]") || toks[i].isOp("}") {
			if depth == 0 {
				return i
			}
			depth--
		} else if depth == 0 && toks[i].kind == kTokSemi {
			return i + 1
		}
		i++
	}
	return i
}

func collectPkgDecls(toks []kageToken, i int, decls map[string]pkgDecl) error {
	record := func(tok kageToken, kind pkgDeclKind) {
		if tok.lit == "_" {
			return
		}
		if _, exists := decls[tok.lit]; !exists {
			decls[tok.lit] = pkgDecl{kind: kind, pos: tok.pos}
		}
	}
	for i < len(toks) && toks[i].kind != kTokEOF {
		if toks[i].kind == kTokSemi {
			i++
			continue
		}
		switch {
		case toks[i].isKw("import"):
			i++
			if toks[i].isOp("(") {
				i++
				for i < len(toks) && toks[i].kind == kTokSemi {
					i++
				}
				if i < len(toks) && !toks[i].isOp(")") && toks[i].kind != kTokEOF {
					return fmt.Errorf("%s: an effect imports nothing", toks[i].pos)
				}
				if i < len(toks) && toks[i].isOp(")") {
					i++
				}
			} else if toks[i].kind != kTokEOF && toks[i].kind != kTokSemi {
				return fmt.Errorf("%s: an effect imports nothing", toks[i].pos)
			}
		case toks[i].isKw("func"):
			i++
			// Optional method receiver: methods are not in file scope.
			isMethod := false
			if toks[i].isOp("(") {
				isMethod = true
				i = skipGroup(toks, i)
			}
			if !isMethod && toks[i].isIdent() {
				record(toks[i], declFunc)
				i++
			}
			// Skip signature (including struct/interface return types) and body up to ';'.
			for i < len(toks) && toks[i].kind != kTokEOF && toks[i].kind != kTokSemi {
				if toks[i].isOp("{") || toks[i].isOp("(") || toks[i].isOp("[") {
					i = skipGroup(toks, i)
					continue
				}
				i++
			}
		case toks[i].isKw("var"), toks[i].isKw("const"):
			kind := declVar
			if toks[i].isKw("const") {
				kind = declConst
			}
			i++
			if toks[i].isOp("(") {
				i++
				for i < len(toks) && !toks[i].isOp(")") && toks[i].kind != kTokEOF {
					if toks[i].kind == kTokSemi {
						i++
						continue
					}
					for toks[i].isIdent() {
						record(toks[i], kind)
						i++
						if toks[i].isOp(",") {
							i++
							continue
						}
						break
					}
					i = skipToSpecEnd(toks, i, len(toks))
				}
				if i < len(toks) && toks[i].isOp(")") {
					i++
				}
			} else {
				for toks[i].isIdent() {
					record(toks[i], kind)
					i++
					if toks[i].isOp(",") {
						i++
						continue
					}
					break
				}
				i = skipToSpecEnd(toks, i, len(toks))
			}
		case toks[i].isKw("type"):
			i++
			if toks[i].isOp("(") {
				i++
				for i < len(toks) && !toks[i].isOp(")") && toks[i].kind != kTokEOF {
					if toks[i].kind == kTokSemi {
						i++
						continue
					}
					if toks[i].isIdent() {
						record(toks[i], declType)
						i++
					}
					i = skipToSpecEnd(toks, i, len(toks))
				}
				if i < len(toks) && toks[i].isOp(")") {
					i++
				}
			} else {
				if toks[i].isIdent() {
					record(toks[i], declType)
					i++
				}
				i = skipToSpecEnd(toks, i, len(toks))
			}
		default:
			if toks[i].isOp("{") || toks[i].isOp("(") || toks[i].isOp("[") {
				i = skipGroup(toks, i)
			} else {
				i++
			}
		}
	}
	return nil
}

type effectAnalyzer struct {
	toks        []kageToken
	pkgDecls    map[string]pkgDecl
	scopes      []map[string]bool
	edits       []effectEdit
	usesTexture bool
}

func (a *effectAnalyzer) pushScope() {
	a.scopes = append(a.scopes, map[string]bool{})
}

func (a *effectAnalyzer) popScope() {
	a.scopes = a.scopes[:len(a.scopes)-1]
}

func (a *effectAnalyzer) bindLocal(name string) {
	if name == "_" || len(a.scopes) == 0 {
		return
	}
	a.scopes[len(a.scopes)-1][name] = true
}

func (a *effectAnalyzer) isLocal(name string) bool {
	for i := len(a.scopes) - 1; i >= 0; i-- {
		if a.scopes[i][name] {
			return true
		}
	}
	return false
}

func (a *effectAnalyzer) checkIdent(tok kageToken, isSelector, isLocalDecl bool) error {
	if reservedName.MatchString(tok.lit) {
		return fmt.Errorf("%s: %s: names starting with p or P, digits and _ are the chain's", tok.pos, tok.lit)
	}
	if strings.HasPrefix(tok.lit, "__") {
		return fmt.Errorf("%s: %s: names starting with __ are the shader compiler's", tok.pos, tok.lit)
	}
	if isLocalDecl {
		return nil
	}
	if !isSelector && a.isLocal(tok.lit) {
		return nil
	}
	if !isSelector {
		if d, ok := a.pkgDecls[tok.lit]; ok {
			kind := segDecl
			if d.kind == declVar {
				kind = segUniform
			}
			a.edits = append(a.edits, effectEdit{at: tok.start, end: tok.end, kind: kind, text: tok.lit})
			return nil
		}
	}
	if imageName.MatchString(tok.lit) {
		return fmt.Errorf("%s: an effect reads the frame with %s and %s, not %s", tok.pos, inputName, inputSizeName, tok.lit)
	}
	if viewNames[tok.lit] {
		return fmt.Errorf("%s: an effect works in the frame's pixels, which %s measures, not the view's %s", tok.pos, inputSizeName, tok.lit)
	}
	if isSelector {
		return nil
	}
	switch tok.lit {
	case inputName:
		a.edits = append(a.edits, effectEdit{at: tok.start, end: tok.end, kind: segInput})
	case inputSizeName:
		a.edits = append(a.edits, effectEdit{at: tok.start, end: tok.end, kind: segInputSize})
	case textureName:
		a.usesTexture = true
		a.edits = append(a.edits, effectEdit{at: tok.start, end: tok.end, kind: segTexture})
	case textureSizeName:
		a.usesTexture = true
		a.edits = append(a.edits, effectEdit{at: tok.start, end: tok.end, kind: segTextureSize})
	}
	return nil
}

func (a *effectAnalyzer) walkTopLevel(i int) error {
	limit := len(a.toks)
	for i < limit && a.toks[i].kind != kTokEOF {
		if a.toks[i].kind == kTokSemi {
			i++
			continue
		}
		var err error
		switch {
		case a.toks[i].isKw("func"):
			i, err = a.walkFuncDecl(i, limit, false)
		case a.toks[i].isKw("var"), a.toks[i].isKw("const"):
			i, err = a.walkValueDecl(i, limit, false)
		case a.toks[i].isKw("type"):
			i, err = a.walkTypeDecl(i, limit, false)
		default:
			i, err = a.walkExprRange(i, i+1)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *effectAnalyzer) walkFuncDecl(i, limit int, isLit bool) (int, error) {
	// Skip 'func'.
	i++
	// Parameter, receiver, and named-result types resolve in the enclosing scope;
	// their declared names are bound only inside the function body.
	var bound []string

	if !isLit {
		// Optional receiver (method).
		isMethod := false
		if i < limit && a.toks[i].isOp("(") {
			isMethod = true
			var names []string
			var err error
			i, names, err = a.walkParamList(i)
			if err != nil {
				return i, err
			}
			bound = append(bound, names...)
		}
		// Function name.
		if i < limit && a.toks[i].isIdent() {
			if err := a.checkIdent(a.toks[i], false, isMethod); err != nil {
				return i, err
			}
			i++
		}
	}
	// Parameters.
	if i < limit && a.toks[i].isOp("(") {
		var names []string
		var err error
		i, names, err = a.walkParamList(i)
		if err != nil {
			return i, err
		}
		bound = append(bound, names...)
	}
	// Result list or single result type up to body '{' or ';'.
	if i < limit && a.toks[i].isOp("(") {
		var names []string
		var err error
		i, names, err = a.walkParamList(i)
		if err != nil {
			return i, err
		}
		bound = append(bound, names...)
	} else if i < limit {
		end := findFuncBodyBrace(a.toks, i, limit)
		if _, err := a.walkExprRange(i, end); err != nil {
			return end, err
		}
		i = end
	}
	if i < limit && a.toks[i].isOp("{") {
		a.pushScope()
		defer a.popScope()
		for _, name := range bound {
			a.bindLocal(name)
		}
		return a.walkBlock(i)
	}
	return i, nil
}

func findFuncBodyBrace(toks []kageToken, lo, limit int) int {
	j := lo
	depth := 0
	for j < limit && toks[j].kind != kTokEOF {
		if depth == 0 && (toks[j].isKw("struct") || toks[j].isKw("interface")) && j+1 < limit && toks[j+1].isOp("{") {
			j = skipGroup(toks, j+1)
			continue
		}
		if toks[j].isOp("(") || toks[j].isOp("[") {
			depth++
		} else if toks[j].isOp(")") || toks[j].isOp("]") {
			depth--
		} else if depth == 0 && (toks[j].isOp("{") || toks[j].kind == kTokSemi) {
			return j
		}
		j++
	}
	return j
}

func (a *effectAnalyzer) walkParamList(openIdx int) (int, []string, error) {
	closeIdx := skipGroup(a.toks, openIdx) - 1
	// Split openIdx+1..closeIdx by top-level ','.
	type span struct{ lo, hi int }
	var items []span
	cur := openIdx + 1
	depth := 0
	for j := openIdx + 1; j < closeIdx; j++ {
		if a.toks[j].isOp("(") || a.toks[j].isOp("[") || a.toks[j].isOp("{") {
			depth++
		} else if a.toks[j].isOp(")") || a.toks[j].isOp("]") || a.toks[j].isOp("}") {
			depth--
		} else if depth == 0 && a.toks[j].isOp(",") {
			if cur < j {
				items = append(items, span{cur, j})
			}
			cur = j + 1
		}
	}
	if cur < closeIdx {
		items = append(items, span{cur, closeIdx})
	}

	// In Go, a parameter list is named iff at least one comma-separated item has
	// the form `ident <type>` (an ident followed by tokens starting a type, not `.`).
	named := false
	for _, it := range items {
		if it.hi-it.lo >= 2 && a.toks[it.lo].isIdent() && !a.toks[it.lo+1].isOp(".") {
			named = true
			break
		}
	}

	var bound []string
	for _, it := range items {
		if named && a.toks[it.lo].isIdent() {
			if err := a.checkIdent(a.toks[it.lo], false, true); err != nil {
				return closeIdx + 1, nil, err
			}
			bound = append(bound, a.toks[it.lo].lit)
			if it.lo+1 < it.hi {
				if _, err := a.walkExprRange(it.lo+1, it.hi); err != nil {
					return closeIdx + 1, nil, err
				}
			}
		} else {
			if _, err := a.walkExprRange(it.lo, it.hi); err != nil {
				return closeIdx + 1, nil, err
			}
		}
	}
	return closeIdx + 1, bound, nil
}

func (a *effectAnalyzer) walkValueDecl(i, limit int, local bool) (int, error) {
	// Skip 'var' or 'const'.
	i++
	walkSpec := func(lo, hi int) error {
		var names []kageToken
		j := lo
		for j < hi && a.toks[j].isIdent() {
			names = append(names, a.toks[j])
			j++
			if j < hi && a.toks[j].isOp(",") {
				j++
				continue
			}
			break
		}
		for _, tok := range names {
			if err := a.checkIdent(tok, false, local); err != nil {
				return err
			}
		}
		if j < hi {
			if _, err := a.walkExprRange(j, hi); err != nil {
				return err
			}
		}
		if local {
			for _, tok := range names {
				a.bindLocal(tok.lit)
			}
		}
		return nil
	}
	if i < limit && a.toks[i].isOp("(") {
		i++
		for i < limit && i < len(a.toks) && !a.toks[i].isOp(")") && a.toks[i].kind != kTokEOF {
			if a.toks[i].kind == kTokSemi {
				i++
				continue
			}
			end := skipToSpecEnd(a.toks, i, limit)
			specHi := end
			if specHi > i && a.toks[specHi-1].kind == kTokSemi {
				specHi--
			}
			if err := walkSpec(i, specHi); err != nil {
				return end, err
			}
			i = end
		}
		if i < limit && i < len(a.toks) && a.toks[i].isOp(")") {
			i++
		}
		return i, nil
	}
	end := skipToSpecEnd(a.toks, i, limit)
	specHi := end
	if specHi > i && a.toks[specHi-1].kind == kTokSemi {
		specHi--
	}
	if err := walkSpec(i, specHi); err != nil {
		return end, err
	}
	return end, nil
}

func (a *effectAnalyzer) walkTypeDecl(i, limit int, local bool) (int, error) {
	// Skip 'type'.
	i++
	walkSpec := func(lo, hi int) error {
		j := lo
		var nameTok kageToken
		hasName := false
		if j < hi && a.toks[j].isIdent() {
			nameTok = a.toks[j]
			hasName = true
			if err := a.checkIdent(nameTok, false, local); err != nil {
				return err
			}
			j++
		}
		if local && hasName {
			a.bindLocal(nameTok.lit)
		}
		if j < hi {
			if _, err := a.walkExprRange(j, hi); err != nil {
				return err
			}
		}
		return nil
	}
	if i < limit && a.toks[i].isOp("(") {
		i++
		for i < limit && i < len(a.toks) && !a.toks[i].isOp(")") && a.toks[i].kind != kTokEOF {
			if a.toks[i].kind == kTokSemi {
				i++
				continue
			}
			end := skipToSpecEnd(a.toks, i, limit)
			specHi := end
			if specHi > i && a.toks[specHi-1].kind == kTokSemi {
				specHi--
			}
			if err := walkSpec(i, specHi); err != nil {
				return end, err
			}
			i = end
		}
		if i < limit && i < len(a.toks) && a.toks[i].isOp(")") {
			i++
		}
		return i, nil
	}
	end := skipToSpecEnd(a.toks, i, limit)
	specHi := end
	if specHi > i && a.toks[specHi-1].kind == kTokSemi {
		specHi--
	}
	if err := walkSpec(i, specHi); err != nil {
		return end, err
	}
	return end, nil
}

func (a *effectAnalyzer) walkBlock(openIdx int) (int, error) {
	closeIdx := skipGroup(a.toks, openIdx) - 1
	a.pushScope()
	defer a.popScope()

	i := openIdx + 1
	for i < closeIdx {
		var err error
		i, err = a.walkStmt(i, closeIdx)
		if err != nil {
			return closeIdx + 1, err
		}
	}
	return closeIdx + 1, nil
}

func (a *effectAnalyzer) walkStmt(i, limit int) (int, error) {
	if i >= limit || a.toks[i].kind == kTokSemi {
		return i + 1, nil
	}
	// Label statement: `Ident: ...`
	if a.toks[i].isIdent() && i+1 < limit && a.toks[i+1].isOp(":") {
		if err := a.checkIdent(a.toks[i], false, true); err != nil {
			return i + 2, err
		}
		return i + 2, nil
	}
	switch {
	case a.toks[i].isKw("var"), a.toks[i].isKw("const"):
		return a.walkValueDecl(i, limit, true)
	case a.toks[i].isKw("type"):
		return a.walkTypeDecl(i, limit, true)
	case a.toks[i].isKw("if"):
		return a.walkIfStmt(i, limit)
	case a.toks[i].isKw("for"):
		return a.walkHeaderBlockStmt(i, limit)
	case a.toks[i].isKw("switch"):
		return a.walkSwitchStmt(i, limit)
	case a.toks[i].isOp("{"):
		return a.walkBlock(i)
	case a.toks[i].isKw("break"), a.toks[i].isKw("continue"), a.toks[i].isKw("goto"):
		i++
		if i < limit && a.toks[i].isIdent() {
			if err := a.checkIdent(a.toks[i], false, true); err != nil {
				return i + 1, err
			}
			i++
		}
		if i < limit && a.toks[i].kind == kTokSemi {
			i++
		}
		return i, nil
	case a.toks[i].isKw("case"):
		// Visit case expressions up to ':'.
		colon := findColonAtDepth0(a.toks, i+1, limit)
		if _, err := a.walkExprRange(i+1, colon); err != nil {
			return colon + 1, err
		}
		if colon < limit {
			return colon + 1, nil
		}
		return colon, nil
	case a.toks[i].isKw("default"):
		if i+1 < limit && a.toks[i+1].isOp(":") {
			return i + 2, nil
		}
		return i + 1, nil
	default:
		end := findStmtEnd(a.toks, i, limit)
		if err := a.walkSimpleStmt(i, end); err != nil {
			return end, err
		}
		if end < limit && a.toks[end].kind == kTokSemi {
			return end + 1, nil
		}
		return end, nil
	}
}

func (a *effectAnalyzer) walkIfStmt(i, limit int) (int, error) {
	a.pushScope()
	defer a.popScope()

	// Skip 'if'.
	i++
	brace := findHeaderBrace(a.toks, i, limit)
	if err := a.walkHeaderClauses(i, brace); err != nil {
		return brace, err
	}
	if brace >= limit || !a.toks[brace].isOp("{") {
		return brace, nil
	}
	var err error
	i, err = a.walkBlock(brace)
	if err != nil {
		return i, err
	}
	if i < limit && a.toks[i].isKw("else") {
		i++
		if i < limit && a.toks[i].isKw("if") {
			return a.walkIfStmt(i, limit)
		}
		if i < limit && a.toks[i].isOp("{") {
			return a.walkBlock(i)
		}
	}
	return i, nil
}

func (a *effectAnalyzer) walkHeaderBlockStmt(i, limit int) (int, error) {
	a.pushScope()
	defer a.popScope()

	// Skip 'for'.
	i++
	brace := findHeaderBrace(a.toks, i, limit)
	if err := a.walkHeaderClauses(i, brace); err != nil {
		return brace, err
	}
	if brace >= limit || !a.toks[brace].isOp("{") {
		return brace, nil
	}
	return a.walkBlock(brace)
}

func (a *effectAnalyzer) walkSwitchStmt(i, limit int) (int, error) {
	a.pushScope()
	defer a.popScope()

	// Skip 'switch'.
	i++
	brace := findHeaderBrace(a.toks, i, limit)
	if err := a.walkHeaderClauses(i, brace); err != nil {
		return brace, err
	}
	if brace >= limit || !a.toks[brace].isOp("{") {
		return brace, nil
	}
	return a.walkSwitchBlock(brace)
}

func (a *effectAnalyzer) walkSwitchBlock(openIdx int) (int, error) {
	closeIdx := skipGroup(a.toks, openIdx) - 1
	inClause := false
	defer func() {
		if inClause {
			a.popScope()
		}
	}()

	i := openIdx + 1
	for i < closeIdx {
		if a.toks[i].kind == kTokSemi {
			i++
			continue
		}
		if a.toks[i].isKw("case") {
			if inClause {
				a.popScope()
				inClause = false
			}
			colon := findColonAtDepth0(a.toks, i+1, closeIdx)
			if _, err := a.walkExprRange(i+1, colon); err != nil {
				return closeIdx + 1, err
			}
			a.pushScope()
			inClause = true
			if colon < closeIdx {
				i = colon + 1
			} else {
				i = colon
			}
			continue
		}
		if a.toks[i].isKw("default") {
			if inClause {
				a.popScope()
				inClause = false
			}
			a.pushScope()
			inClause = true
			if i+1 < closeIdx && a.toks[i+1].isOp(":") {
				i += 2
			} else {
				i++
			}
			continue
		}
		var err error
		i, err = a.walkStmt(i, closeIdx)
		if err != nil {
			return closeIdx + 1, err
		}
	}
	return closeIdx + 1, nil
}

func (a *effectAnalyzer) walkHeaderClauses(lo, hi int) error {
	cur := lo
	depth := 0
	for j := lo; j < hi; j++ {
		if a.toks[j].isOp("(") || a.toks[j].isOp("[") || a.toks[j].isOp("{") {
			depth++
		} else if a.toks[j].isOp(")") || a.toks[j].isOp("]") || a.toks[j].isOp("}") {
			depth--
		} else if depth == 0 && a.toks[j].kind == kTokSemi {
			if err := a.walkSimpleStmt(cur, j); err != nil {
				return err
			}
			cur = j + 1
		}
	}
	if cur < hi {
		return a.walkSimpleStmt(cur, hi)
	}
	return nil
}

func (a *effectAnalyzer) walkSimpleStmt(lo, hi int) error {
	if lo >= hi {
		return nil
	}
	// Check for short variable declaration `<ident-list> := <rhs>`.
	if lhs, colonEq, ok := matchShortVarDecl(a.toks, lo, hi); ok {
		for _, tok := range lhs {
			if err := a.checkIdent(tok, false, true); err != nil {
				return err
			}
		}
		if _, err := a.walkExprRange(colonEq+1, hi); err != nil {
			return err
		}
		for _, tok := range lhs {
			a.bindLocal(tok.lit)
		}
		return nil
	}
	_, err := a.walkExprRange(lo, hi)
	return err
}

func matchShortVarDecl(toks []kageToken, lo, hi int) ([]kageToken, int, bool) {
	var lhs []kageToken
	j := lo
	for j < hi {
		if !toks[j].isIdent() {
			return nil, 0, false
		}
		lhs = append(lhs, toks[j])
		j++
		if j < hi && toks[j].isOp(",") {
			j++
			continue
		}
		if j < hi && toks[j].isOp(":=") {
			return lhs, j, true
		}
		return nil, 0, false
	}
	return nil, 0, false
}

func (a *effectAnalyzer) walkStructType(openIdx int) (int, error) {
	closeIdx := skipGroup(a.toks, openIdx) - 1
	i := openIdx + 1
	for i < closeIdx {
		if a.toks[i].kind == kTokSemi {
			i++
			continue
		}
		end := findStmtEnd(a.toks, i, closeIdx)
		hi := end
		// Strip optional struct tag literal.
		if hi > i && a.toks[hi-1].kind == kTokString {
			hi--
		}
		j := i
		var names []kageToken
		for j < hi && a.toks[j].isIdent() {
			names = append(names, a.toks[j])
			j++
			if j < hi && a.toks[j].isOp(",") {
				j++
				continue
			}
			break
		}
		if len(names) > 0 && j < hi && !(len(names) == 1 && a.toks[j].isOp(".")) {
			for _, nameTok := range names {
				if err := a.checkIdent(nameTok, false, true); err != nil {
					return closeIdx + 1, err
				}
			}
			if _, err := a.walkExprRange(j, hi); err != nil {
				return closeIdx + 1, err
			}
		} else {
			if _, err := a.walkExprRange(i, hi); err != nil {
				return closeIdx + 1, err
			}
		}
		if end < closeIdx && a.toks[end].kind == kTokSemi {
			i = end + 1
		} else {
			i = end
		}
	}
	return closeIdx + 1, nil
}

func (a *effectAnalyzer) walkExprRange(lo, hi int) (int, error) {
	i := lo
	for i < hi {
		tok := a.toks[i]
		if tok.isKw("func") {
			var err error
			i, err = a.walkFuncDecl(i, hi, true)
			if err != nil {
				return i, err
			}
			continue
		}
		if tok.isKw("struct") && i+1 < hi && a.toks[i+1].isOp("{") {
			var err error
			i, err = a.walkStructType(i + 1)
			if err != nil {
				return i, err
			}
			continue
		}
		if tok.isIdent() {
			isSel := i > 0 && a.toks[i-1].isOp(".")
			isCompKey := i+1 < hi && a.toks[i+1].isOp(":") && i > 0 && (a.toks[i-1].isOp("{") || a.toks[i-1].isOp(","))
			if err := a.checkIdent(tok, isSel || isCompKey, false); err != nil {
				return i, err
			}
		}
		i++
	}
	return i, nil
}

func findHeaderBrace(toks []kageToken, lo, limit int) int {
	depth := 0
	for j := lo; j < limit; j++ {
		if toks[j].isOp("(") || toks[j].isOp("[") {
			depth++
		} else if toks[j].isOp(")") || toks[j].isOp("]") {
			depth--
		} else if depth == 0 && toks[j].isOp("{") {
			return j
		}
	}
	return limit
}

func findColonAtDepth0(toks []kageToken, lo, limit int) int {
	depth := 0
	for j := lo; j < limit; j++ {
		if toks[j].isOp("(") || toks[j].isOp("[") || toks[j].isOp("{") {
			depth++
		} else if toks[j].isOp(")") || toks[j].isOp("]") || toks[j].isOp("}") {
			depth--
		} else if depth == 0 && toks[j].isOp(":") {
			return j
		}
	}
	return limit
}

func findStmtEnd(toks []kageToken, lo, limit int) int {
	depth := 0
	for j := lo; j < limit; j++ {
		if toks[j].isOp("(") || toks[j].isOp("[") || toks[j].isOp("{") {
			depth++
		} else if toks[j].isOp(")") || toks[j].isOp("]") || toks[j].isOp("}") {
			depth--
		} else if depth == 0 && toks[j].kind == kTokSemi {
			return j
		}
	}
	return limit
}
