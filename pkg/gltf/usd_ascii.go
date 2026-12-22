package gltf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// --- OpenUSD ASCII (.usda) Lexer & Parser ---

type usdaTokKind uint8

const (
	usdaTokEOF usdaTokKind = iota
	usdaTokIdent
	usdaTokString
	usdaTokAsset
	usdaTokPath
	usdaTokNumber
	usdaTokLParen   // (
	usdaTokRParen   // )
	usdaTokLBrace   // {
	usdaTokRBrace   // }
	usdaTokLBracket // [
	usdaTokRBracket // ]
	usdaTokEquals   // =
	usdaTokComma    // ,
	usdaTokColon    // :
	usdaTokSemi     // ;
	usdaTokDot      // .
)

type usdaToken struct {
	kind usdaTokKind
	text string
	line int
}

type usdaLexer struct {
	src  []byte
	pos  int
	line int
}

func newUSDALexer(data []byte) *usdaLexer {
	// Strip UTF-8 BOM if present.
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	return &usdaLexer{src: data, line: 1}
}

func (l *usdaLexer) skipSpaceAndComments() error {
	n := len(l.src)
	for l.pos < n {
		c := l.src[l.pos]
		if c == ' ' || c == '\t' || c == '\r' {
			l.pos++
			continue
		}
		if c == '\n' {
			l.pos++
			l.line++
			continue
		}
		if c == '#' {
			for l.pos < n && l.src[l.pos] != '\n' {
				l.pos++
			}
			continue
		}
		if c == '/' && l.pos+1 < n && l.src[l.pos+1] == '/' {
			for l.pos < n && l.src[l.pos] != '\n' {
				l.pos++
			}
			continue
		}
		if c == '/' && l.pos+1 < n && l.src[l.pos+1] == '*' {
			startLine := l.line
			l.pos += 2
			closed := false
			for l.pos+1 < n {
				if l.src[l.pos] == '\n' {
					l.line++
				}
				if l.src[l.pos] == '*' && l.src[l.pos+1] == '/' {
					l.pos += 2
					closed = true
					break
				}
				l.pos++
			}
			if !closed {
				return fmt.Errorf("line %d: unterminated block comment", startLine)
			}
			continue
		}
		break
	}
	return nil
}

func (l *usdaLexer) next() (usdaToken, error) {
	if err := l.skipSpaceAndComments(); err != nil {
		return usdaToken{}, err
	}
	if l.pos >= len(l.src) {
		return usdaToken{kind: usdaTokEOF, line: l.line}, nil
	}
	line := l.line
	c := l.src[l.pos]
	switch c {
	case '(':
		l.pos++
		return usdaToken{kind: usdaTokLParen, text: "(", line: line}, nil
	case ')':
		l.pos++
		return usdaToken{kind: usdaTokRParen, text: ")", line: line}, nil
	case '{':
		l.pos++
		return usdaToken{kind: usdaTokLBrace, text: "{", line: line}, nil
	case '}':
		l.pos++
		return usdaToken{kind: usdaTokRBrace, text: "}", line: line}, nil
	case '[':
		l.pos++
		return usdaToken{kind: usdaTokLBracket, text: "[", line: line}, nil
	case ']':
		l.pos++
		return usdaToken{kind: usdaTokRBracket, text: "]", line: line}, nil
	case '=':
		l.pos++
		return usdaToken{kind: usdaTokEquals, text: "=", line: line}, nil
	case ',':
		l.pos++
		return usdaToken{kind: usdaTokComma, text: ",", line: line}, nil
	case ':':
		l.pos++
		return usdaToken{kind: usdaTokColon, text: ":", line: line}, nil
	case ';':
		l.pos++
		return usdaToken{kind: usdaTokSemi, text: ";", line: line}, nil
	case '.':
		// Leading dot float like .5 vs property suffix .connect
		if l.pos+1 < len(l.src) && l.src[l.pos+1] >= '0' && l.src[l.pos+1] <= '9' {
			return l.readNumber()
		}
		l.pos++
		return usdaToken{kind: usdaTokDot, text: ".", line: line}, nil
	case '"', '\'':
		return l.readString(c)
	case '@':
		return l.readAsset()
	case '<':
		return l.readPath()
	}

	// Signed or unsigned number
	if (c >= '0' && c <= '9') ||
		((c == '-' || c == '+') && l.pos+1 < len(l.src) &&
			((l.src[l.pos+1] >= '0' && l.src[l.pos+1] <= '9') || l.src[l.pos+1] == '.' ||
				l.src[l.pos+1] == 'i' || l.src[l.pos+1] == 'I' || l.src[l.pos+1] == 'n' || l.src[l.pos+1] == 'N')) {
		return l.readNumber()
	}

	if isUSDAIdentStart(c) {
		return l.readIdent(), nil
	}

	return usdaToken{}, fmt.Errorf("line %d: unexpected character %q", line, c)
}

func isUSDAIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isUSDAIdentChar(c byte) bool {
	return isUSDAIdentStart(c) || (c >= '0' && c <= '9') || c == ':'
}

func (l *usdaLexer) readIdent() usdaToken {
	line := l.line
	start := l.pos
	for l.pos < len(l.src) && isUSDAIdentChar(l.src[l.pos]) {
		l.pos++
	}
	text := string(l.src[start:l.pos])
	// Handle bare inf / nan tokens as numbers so validation rejects them cleanly.
	lower := strings.ToLower(text)
	if lower == "inf" || lower == "infinity" || lower == "nan" {
		return usdaToken{kind: usdaTokNumber, text: text, line: line}
	}
	return usdaToken{kind: usdaTokIdent, text: text, line: line}
}

func (l *usdaLexer) readNumber() (usdaToken, error) {
	line := l.line
	start := l.pos
	n := len(l.src)
	if l.pos < n && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
		l.pos++
	}
	// Check for signed inf / nan.
	if l.pos < n && isUSDAIdentStart(l.src[l.pos]) {
		for l.pos < n && isUSDAIdentStart(l.src[l.pos]) {
			l.pos++
		}
		text := string(l.src[start:l.pos])
		return usdaToken{kind: usdaTokNumber, text: text, line: line}, nil
	}
	for l.pos < n && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
		l.pos++
	}
	if l.pos < n && l.src[l.pos] == '.' {
		l.pos++
		for l.pos < n && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
			l.pos++
		}
	}
	if l.pos < n && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		l.pos++
		if l.pos < n && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		expStart := l.pos
		for l.pos < n && l.src[l.pos] >= '0' && l.src[l.pos] <= '9' {
			l.pos++
		}
		if l.pos == expStart {
			return usdaToken{}, fmt.Errorf("line %d: malformed exponent in number %q", line, string(l.src[start:l.pos]))
		}
	}
	return usdaToken{kind: usdaTokNumber, text: string(l.src[start:l.pos]), line: line}, nil
}

func (l *usdaLexer) readString(quote byte) (usdaToken, error) {
	line := l.line
	n := len(l.src)
	triple := l.pos+2 < n && l.src[l.pos+1] == quote && l.src[l.pos+2] == quote
	if triple {
		l.pos += 3
	} else {
		l.pos++
	}
	var sb strings.Builder
	for l.pos < n {
		if sb.Len() > maxUSDStringBytes {
			return usdaToken{}, fmt.Errorf("line %d: string literal exceeds %d byte limit", line, maxUSDStringBytes)
		}
		c := l.src[l.pos]
		if triple {
			if c == quote && l.pos+2 < n && l.src[l.pos+1] == quote && l.src[l.pos+2] == quote {
				l.pos += 3
				return usdaToken{kind: usdaTokString, text: sb.String(), line: line}, nil
			}
			if c == '\n' {
				l.line++
			}
			if c == '\\' && l.pos+1 < n {
				l.pos++
				sb.WriteByte(unescapeUSDAByte(l.src[l.pos]))
				if l.src[l.pos] == '\n' {
					l.line++
				}
				l.pos++
				continue
			}
			sb.WriteByte(c)
			l.pos++
			continue
		}
		if c == quote {
			l.pos++
			return usdaToken{kind: usdaTokString, text: sb.String(), line: line}, nil
		}
		if c == '\n' {
			return usdaToken{}, fmt.Errorf("line %d: unterminated string literal", line)
		}
		if c == '\\' && l.pos+1 < n {
			l.pos++
			esc := l.src[l.pos]
			l.pos++
			if esc == 'x' && l.pos+1 < n {
				if v, err := strconv.ParseUint(string(l.src[l.pos:l.pos+2]), 16, 8); err == nil {
					sb.WriteByte(byte(v))
					l.pos += 2
					continue
				}
			}
			sb.WriteByte(unescapeUSDAByte(esc))
			continue
		}
		sb.WriteByte(c)
		l.pos++
	}
	return usdaToken{}, fmt.Errorf("line %d: unterminated string literal", line)
}

func unescapeUSDAByte(c byte) byte {
	switch c {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case '\\':
		return '\\'
	case '"':
		return '"'
	case '\'':
		return '\''
	default:
		return c
	}
}

func (l *usdaLexer) readAsset() (usdaToken, error) {
	line := l.line
	n := len(l.src)
	triple := l.pos+2 < n && l.src[l.pos+1] == '@' && l.src[l.pos+2] == '@'
	if triple {
		l.pos += 3
	} else {
		l.pos++
	}
	start := l.pos
	for l.pos < n {
		if l.pos-start > maxUSDStringBytes {
			return usdaToken{}, fmt.Errorf("line %d: asset path exceeds limit", line)
		}
		c := l.src[l.pos]
		if triple {
			if c == '@' && l.pos+2 < n && l.src[l.pos+1] == '@' && l.src[l.pos+2] == '@' {
				text := string(l.src[start:l.pos])
				l.pos += 3
				return usdaToken{kind: usdaTokAsset, text: text, line: line}, nil
			}
			if c == '\n' {
				l.line++
			}
			l.pos++
			continue
		}
		if c == '@' {
			text := string(l.src[start:l.pos])
			l.pos++
			return usdaToken{kind: usdaTokAsset, text: text, line: line}, nil
		}
		if c == '\n' {
			return usdaToken{}, fmt.Errorf("line %d: unterminated asset path", line)
		}
		l.pos++
	}
	return usdaToken{}, fmt.Errorf("line %d: unterminated asset path", line)
}

func (l *usdaLexer) readPath() (usdaToken, error) {
	line := l.line
	l.pos++ // skip '<'
	start := l.pos
	for l.pos < len(l.src) {
		if l.pos-start > maxUSDStringBytes {
			return usdaToken{}, fmt.Errorf("line %d: Sdf path exceeds limit", line)
		}
		c := l.src[l.pos]
		if c == '>' {
			text := string(l.src[start:l.pos])
			l.pos++
			return usdaToken{kind: usdaTokPath, text: text, line: line}, nil
		}
		if c == '\n' {
			return usdaToken{}, fmt.Errorf("line %d: unterminated Sdf path", line)
		}
		l.pos++
	}
	return usdaToken{}, fmt.Errorf("line %d: unterminated Sdf path", line)
}

// --- USDA Recursive-Descent Parser ---

type usdaParser struct {
	lex         *usdaLexer
	cur         usdaToken
	peeked      bool
	peekTok     usdaToken
	depth       int
	primCount   int
	propCount   int
	arrayElems  int
	timeSamples int
}

func parseUSDA(data []byte) (*usdLayer, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	firstLine := bytes.TrimSpace(trimmed)
	if !bytes.HasPrefix(firstLine, []byte("#usda")) {
		return nil, errors.New("missing #usda header")
	}
	p := &usdaParser{lex: newUSDALexer(data)}
	if err := p.advance(); err != nil {
		return nil, err
	}
	layer := newUSDLayer()
	// Optional stage metadata (...)
	if p.cur.kind == usdaTokLParen {
		if err := p.parseMetaBlock(layer.meta); err != nil {
			return nil, err
		}
	}
	for p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokSemi {
			if err := p.advance(); err != nil {
				return nil, err
			}
			continue
		}
		if err := p.parsePrim(layer.root, 0); err != nil {
			return nil, err
		}
	}
	return layer, nil
}

func (p *usdaParser) advance() error {
	if p.peeked {
		p.cur = p.peekTok
		p.peeked = false
		return nil
	}
	tok, err := p.lex.next()
	if err != nil {
		return err
	}
	p.cur = tok
	return nil
}

func (p *usdaParser) peek() (usdaToken, error) {
	if !p.peeked {
		tok, err := p.lex.next()
		if err != nil {
			return usdaToken{}, err
		}
		p.peekTok = tok
		p.peeked = true
	}
	return p.peekTok, nil
}

func (p *usdaParser) enterDepth() error {
	p.depth++
	if p.depth > maxUSDParseDepth {
		return fmt.Errorf("line %d: USDA nesting depth exceeds limit %d", p.cur.line, maxUSDParseDepth)
	}
	return nil
}

func (p *usdaParser) leaveDepth() {
	p.depth--
}

func (p *usdaParser) parseMetaBlock(meta map[string]usdValue) error {
	if err := p.enterDepth(); err != nil {
		return err
	}
	defer p.leaveDepth()

	if p.cur.kind != usdaTokLParen {
		return fmt.Errorf("line %d: expected '('", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return err
	}
	for p.cur.kind != usdaTokRParen && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokSemi || p.cur.kind == usdaTokComma {
			if err := p.advance(); err != nil {
				return err
			}
			continue
		}
		// Standalone doc string in metadata block.
		if p.cur.kind == usdaTokString {
			meta["doc"] = usdValue{kind: usdValString, s: p.cur.text}
			if err := p.advance(); err != nil {
				return err
			}
			continue
		}
		if p.cur.kind != usdaTokIdent {
			return fmt.Errorf("line %d: unexpected token %q in metadata", p.cur.line, p.cur.text)
		}
		// Skip optional list-op qualifiers (prepend, append, add, delete, explicit, reorder).
		if isUSDAListOpQual(p.cur.text) {
			next, err := p.peek()
			if err != nil {
				return err
			}
			if next.kind == usdaTokIdent {
				if err := p.advance(); err != nil {
					return err
				}
			}
		}
		key := p.cur.text
		if err := p.advance(); err != nil {
			return err
		}
		// Handle typed array metadata like "string[] foo = [...]"
		if p.cur.kind == usdaTokLBracket {
			if err := p.advance(); err != nil {
				return err
			}
			if p.cur.kind != usdaTokRBracket {
				return fmt.Errorf("line %d: expected ']' in metadata array type", p.cur.line)
			}
			if err := p.advance(); err != nil {
				return err
			}
		}
		// Handle typed metadata like "dictionary customData = {...}" or "string doc = ..."
		if p.cur.kind == usdaTokIdent {
			key = p.cur.text
			if err := p.advance(); err != nil {
				return err
			}
		}
		if p.cur.kind == usdaTokEquals {
			if err := p.advance(); err != nil {
				return err
			}
			val, err := p.parseValue("")
			if err != nil {
				return err
			}
			// Optional trailing target prim path on asset references/payloads: @a.usd@</Prim>
			if val.kind == usdValAsset && p.cur.kind == usdaTokPath {
				if err := p.advance(); err != nil {
					return err
				}
			}
			meta[key] = val
		}
		// Consume optional trailing parenthesized metadata on metadata values (e.g. layer offsets).
		if p.cur.kind == usdaTokLParen {
			tmp := map[string]usdValue{}
			if err := p.parseMetaBlock(tmp); err != nil {
				return err
			}
		}
	}
	if p.cur.kind != usdaTokRParen {
		return fmt.Errorf("line %d: expected ')' to close metadata block", p.cur.line)
	}
	return p.advance()
}

func isUSDAListOpQual(s string) bool {
	switch s {
	case "prepend", "append", "add", "delete", "explicit", "reorder":
		return true
	default:
		return false
	}
}

func (p *usdaParser) parsePrim(parent *usdPrim, primDepth int) error {
	if primDepth > maxUSDPrimDepth {
		return fmt.Errorf("line %d: prim hierarchy exceeds depth limit %d", p.cur.line, maxUSDPrimDepth)
	}
	if err := p.enterDepth(); err != nil {
		return err
	}
	defer p.leaveDepth()

	if p.cur.kind != usdaTokIdent || (p.cur.text != "def" && p.cur.text != "over" && p.cur.text != "class") {
		return fmt.Errorf("line %d: expected prim specifier (def/over/class), got %q", p.cur.line, p.cur.text)
	}
	spec := p.cur.text
	if err := p.advance(); err != nil {
		return err
	}

	var typeName string
	if p.cur.kind == usdaTokIdent {
		typeName = p.cur.text
		if err := p.advance(); err != nil {
			return err
		}
	}
	if p.cur.kind != usdaTokString {
		return fmt.Errorf("line %d: expected prim name string, got %q", p.cur.line, p.cur.text)
	}
	primName := p.cur.text
	if primName == "" {
		return fmt.Errorf("line %d: empty prim name", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return err
	}

	prim, err := parent.ensureChild(primName, &p.primCount)
	if err != nil {
		return err
	}
	if prim.specifier == "" || spec == "def" {
		prim.specifier = spec
	}
	if typeName != "" {
		prim.typeName = typeName
	}

	if p.cur.kind == usdaTokLParen {
		if err := p.parseMetaBlock(prim.meta); err != nil {
			return err
		}
	}
	if p.cur.kind != usdaTokLBrace {
		return fmt.Errorf("line %d: expected '{' for prim %q, got %q", p.cur.line, primName, p.cur.text)
	}
	if err := p.advance(); err != nil {
		return err
	}

	for p.cur.kind != usdaTokRBrace && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokSemi {
			if err := p.advance(); err != nil {
				return err
			}
			continue
		}
		if p.cur.kind == usdaTokIdent && (p.cur.text == "def" || p.cur.text == "over" || p.cur.text == "class") {
			if err := p.parsePrim(prim, primDepth+1); err != nil {
				return err
			}
			continue
		}
		if p.cur.kind == usdaTokIdent && p.cur.text == "variantSet" {
			if err := p.skipVariantSet(); err != nil {
				return err
			}
			continue
		}
		if p.cur.kind == usdaTokIdent && (p.cur.text == "reorder" || p.cur.text == "inherits" || p.cur.text == "specializes") {
			if err := p.skipStatement(); err != nil {
				return err
			}
			continue
		}
		if err := p.parseProperty(prim); err != nil {
			return err
		}
	}

	if p.cur.kind != usdaTokRBrace {
		return fmt.Errorf("line %d: expected '}' to close prim %q", p.cur.line, primName)
	}
	return p.advance()
}

func (p *usdaParser) skipVariantSet() error {
	// variantSet "name" = { "v1" { ... } }
	if err := p.advance(); err != nil {
		return err
	}
	if p.cur.kind == usdaTokString {
		if err := p.advance(); err != nil {
			return err
		}
	}
	if p.cur.kind == usdaTokEquals {
		if err := p.advance(); err != nil {
			return err
		}
	}
	if p.cur.kind != usdaTokLBrace {
		return nil
	}
	return p.skipBracedBlock()
}

func (p *usdaParser) skipBracedBlock() error {
	if err := p.enterDepth(); err != nil {
		return err
	}
	defer p.leaveDepth()
	if p.cur.kind != usdaTokLBrace {
		return nil
	}
	if err := p.advance(); err != nil {
		return err
	}
	for p.cur.kind != usdaTokRBrace && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokLBrace {
			if err := p.skipBracedBlock(); err != nil {
				return err
			}
			continue
		}
		if err := p.advance(); err != nil {
			return err
		}
	}
	if p.cur.kind != usdaTokRBrace {
		return fmt.Errorf("line %d: unterminated '{' block", p.cur.line)
	}
	return p.advance()
}

func (p *usdaParser) skipStatement() error {
	// Skip tokens until next '=' value completes or ';' or '}'
	for p.cur.kind != usdaTokEOF && p.cur.kind != usdaTokRBrace && p.cur.kind != usdaTokSemi {
		if p.cur.kind == usdaTokEquals {
			if err := p.advance(); err != nil {
				return err
			}
			_, err := p.parseValue("")
			return err
		}
		if err := p.advance(); err != nil {
			return err
		}
	}
	return nil
}

func (p *usdaParser) parseProperty(prim *usdPrim) error {
	// Optional qualifiers: custom, uniform, varying, prepend/append/add/delete/explicit
	isRel := false
	isDelete := false
	for p.cur.kind == usdaTokIdent {
		switch p.cur.text {
		case "delete":
			isDelete = true
			if err := p.advance(); err != nil {
				return err
			}
			continue
		case "custom", "uniform", "varying", "prepend", "append", "add", "explicit":
			if err := p.advance(); err != nil {
				return err
			}
			continue
		case "rel":
			isRel = true
			if err := p.advance(); err != nil {
				return err
			}
			continue
		}
		break
	}

	var typeName string
	if !isRel {
		if p.cur.kind != usdaTokIdent {
			return fmt.Errorf("line %d: expected property type, got %q", p.cur.line, p.cur.text)
		}
		typeName = p.cur.text
		if err := p.advance(); err != nil {
			return err
		}
		if p.cur.kind == usdaTokLBracket {
			if err := p.advance(); err != nil {
				return err
			}
			if p.cur.kind != usdaTokRBracket {
				return fmt.Errorf("line %d: expected ']' in array type %s[]", p.cur.line, typeName)
			}
			typeName += "[]"
			if err := p.advance(); err != nil {
				return err
			}
		}
	}

	if p.cur.kind != usdaTokIdent {
		return fmt.Errorf("line %d: expected property name, got %q", p.cur.line, p.cur.text)
	}
	propName := p.cur.text
	if err := p.advance(); err != nil {
		return err
	}

	// Optional suffix: .connect or .timeSamples (or .spline, etc.)
	var suffix string
	if p.cur.kind == usdaTokDot {
		if err := p.advance(); err != nil {
			return err
		}
		if p.cur.kind != usdaTokIdent {
			return fmt.Errorf("line %d: expected property suffix after '.'", p.cur.line)
		}
		suffix = p.cur.text
		if err := p.advance(); err != nil {
			return err
		}
	}

	prop, err := prim.ensureProp(propName, &p.propCount)
	if err != nil {
		return err
	}
	if typeName != "" {
		prop.typeName = typeName
	}
	if isRel {
		prop.isRel = true
	}

	// Optional pre-'=' metadata block (...)
	if p.cur.kind == usdaTokLParen {
		if err := p.parseMetaBlock(prop.meta); err != nil {
			return err
		}
	}

	if p.cur.kind == usdaTokEquals {
		if err := p.advance(); err != nil {
			return err
		}
		switch {
		case suffix == "timeSamples":
			samples, err := p.parseTimeSamples(typeName)
			if err != nil {
				return err
			}
			if !isDelete {
				prop.timeSamples = samples
			}
		case suffix == "connect":
			val, err := p.parseValue("path")
			if err != nil {
				return err
			}
			if !isDelete {
				prop.connections = append(prop.connections, val.asStrings()...)
			}
		case isRel:
			val, err := p.parseValue("path")
			if err != nil {
				return err
			}
			if !isDelete {
				prop.targets = append(prop.targets, val.asStrings()...)
			}
		default:
			val, err := p.parseValue(typeName)
			if err != nil {
				return err
			}
			if !isDelete && val.kind != usdValNone {
				prop.hasValue = true
				prop.value = val
			}
		}
	}

	// Optional trailing metadata block (...) after value!
	if p.cur.kind == usdaTokLParen {
		if err := p.parseMetaBlock(prop.meta); err != nil {
			return err
		}
	}
	return nil
}

func (p *usdaParser) parseTimeSamples(typeName string) ([]usdTimeSample, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()

	if p.cur.kind != usdaTokLBrace {
		return nil, fmt.Errorf("line %d: expected '{' for timeSamples", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return nil, err
	}
	var samples []usdTimeSample
	for p.cur.kind != usdaTokRBrace && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokComma || p.cur.kind == usdaTokSemi {
			if err := p.advance(); err != nil {
				return nil, err
			}
			continue
		}
		if p.cur.kind != usdaTokNumber {
			return nil, fmt.Errorf("line %d: expected numeric timeCode in timeSamples, got %q", p.cur.line, p.cur.text)
		}
		t, err := parseUSDAFloat(p.cur.text)
		if err != nil {
			return nil, fmt.Errorf("line %d: invalid timeCode %q: %w", p.cur.line, p.cur.text, err)
		}
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.cur.kind != usdaTokColon {
			return nil, fmt.Errorf("line %d: expected ':' after timeCode", p.cur.line)
		}
		if err := p.advance(); err != nil {
			return nil, err
		}
		p.timeSamples++
		if p.timeSamples > maxUSDTimeSamples {
			return nil, fmt.Errorf("line %d: timeSamples count exceeds limit %d", p.cur.line, maxUSDTimeSamples)
		}
		val, err := p.parseValue(typeName)
		if err != nil {
			return nil, err
		}
		samples = append(samples, usdTimeSample{time: t, value: val})
		if p.cur.kind == usdaTokComma {
			if err := p.advance(); err != nil {
				return nil, err
			}
		}
	}
	if p.cur.kind != usdaTokRBrace {
		return nil, fmt.Errorf("line %d: expected '}' to close timeSamples", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return nil, err
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].time < samples[j].time })
	return samples, nil
}

func parseUSDAFloat(s string) (float64, error) {
	lower := strings.ToLower(s)
	switch lower {
	case "inf", "+inf", "infinity", "+infinity":
		return math.Inf(1), nil
	case "-inf", "-infinity":
		return math.Inf(-1), nil
	case "nan", "+nan", "-nan":
		return math.NaN(), nil
	}
	return strconv.ParseFloat(s, 64)
}

func (p *usdaParser) parseValue(typeHint string) (usdValue, error) {
	if err := p.enterDepth(); err != nil {
		return usdValue{}, err
	}
	defer p.leaveDepth()

	switch p.cur.kind {
	case usdaTokString:
		s := p.cur.text
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		return usdValue{kind: usdValString, s: s}, nil

	case usdaTokAsset:
		s := p.cur.text
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		return usdValue{kind: usdValAsset, s: s}, nil

	case usdaTokPath:
		s := p.cur.text
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		return usdValue{kind: usdValPath, s: s}, nil

	case usdaTokIdent:
		txt := p.cur.text
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		switch txt {
		case "true":
			return usdValue{kind: usdValBool, b: true}, nil
		case "false":
			return usdValue{kind: usdValBool, b: false}, nil
		case "None":
			return usdValue{kind: usdValNone}, nil
		default:
			return usdValue{kind: usdValString, s: txt}, nil
		}

	case usdaTokNumber:
		txt := p.cur.text
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		if typeHint == "bool" {
			return usdValue{kind: usdValBool, b: txt != "0"}, nil
		}
		if !strings.ContainsAny(txt, ".eE") && !strings.EqualFold(txt, "inf") && !strings.EqualFold(txt, "-inf") && !strings.EqualFold(txt, "nan") {
			if iv, err := strconv.ParseInt(txt, 10, 64); err == nil {
				if strings.HasPrefix(typeHint, "float") || strings.HasPrefix(typeHint, "double") || strings.HasPrefix(typeHint, "half") {
					return usdValue{kind: usdValFloat, f: float64(iv)}, nil
				}
				return usdValue{kind: usdValInt, i: iv}, nil
			}
		}
		fv, err := parseUSDAFloat(txt)
		if err != nil {
			return usdValue{}, fmt.Errorf("line %d: invalid number %q", p.cur.line, txt)
		}
		return usdValue{kind: usdValFloat, f: fv}, nil

	case usdaTokLParen:
		return p.parseTuple(typeHint)

	case usdaTokLBracket:
		return p.parseArray(typeHint)

	case usdaTokLBrace:
		return p.parseDict()

	default:
		return usdValue{}, fmt.Errorf("line %d: unexpected token %q in value", p.cur.line, p.cur.text)
	}
}

func (p *usdaParser) parseTuple(typeHint string) (usdValue, error) {
	if err := p.enterDepth(); err != nil {
		return usdValue{}, err
	}
	defer p.leaveDepth()

	// '(' a, b [, c [, d]] ')' OR matrix4d '( (r0), (r1), (r2), (r3) )'
	if err := p.advance(); err != nil {
		return usdValue{}, err
	}
	if p.cur.kind == usdaTokLParen {
		// Nested tuple (matrix2d/3d/4d).
		var rows [][]float64
		for p.cur.kind != usdaTokRParen && p.cur.kind != usdaTokEOF {
			if p.cur.kind == usdaTokComma {
				if err := p.advance(); err != nil {
					return usdValue{}, err
				}
				continue
			}
			rowVal, err := p.parseTuple("")
			if err != nil {
				return usdValue{}, err
			}
			switch rowVal.kind {
			case usdValVec2:
				rows = append(rows, []float64{rowVal.v2[0], rowVal.v2[1]})
			case usdValVec3:
				rows = append(rows, []float64{rowVal.v3[0], rowVal.v3[1], rowVal.v3[2]})
			case usdValVec4, usdValQuat:
				rows = append(rows, []float64{rowVal.v4[0], rowVal.v4[1], rowVal.v4[2], rowVal.v4[3]})
			default:
				return usdValue{}, fmt.Errorf("line %d: invalid matrix row", p.cur.line)
			}
			if len(rows) > 4 {
				return usdValue{}, fmt.Errorf("line %d: matrix has too many rows", p.cur.line)
			}
		}
		if p.cur.kind != usdaTokRParen {
			return usdValue{}, fmt.Errorf("line %d: expected ')' to close matrix", p.cur.line)
		}
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		if len(rows) == 4 && len(rows[0]) == 4 && len(rows[1]) == 4 && len(rows[2]) == 4 && len(rows[3]) == 4 {
			var m [16]float64
			for r := range 4 {
				for c := range 4 {
					m[r*4+c] = rows[r][c]
				}
			}
			return usdValue{kind: usdValMat4, m4: m}, nil
		}
		return usdValue{kind: usdValNone}, nil
	}

	var nums [4]float64
	count := 0
	for p.cur.kind != usdaTokRParen && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokComma {
			if err := p.advance(); err != nil {
				return usdValue{}, err
			}
			continue
		}
		if p.cur.kind != usdaTokNumber {
			return usdValue{}, fmt.Errorf("line %d: expected number in tuple, got %q", p.cur.line, p.cur.text)
		}
		fv, err := parseUSDAFloat(p.cur.text)
		if err != nil {
			return usdValue{}, fmt.Errorf("line %d: invalid number %q in tuple", p.cur.line, p.cur.text)
		}
		if count < 4 {
			nums[count] = fv
		}
		count++
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
	}
	if p.cur.kind != usdaTokRParen {
		return usdValue{}, fmt.Errorf("line %d: expected ')' to close tuple", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return usdValue{}, err
	}
	switch count {
	case 2:
		return usdValue{kind: usdValVec2, v2: [2]float64{nums[0], nums[1]}}, nil
	case 3:
		return usdValue{kind: usdValVec3, v3: [3]float64{nums[0], nums[1], nums[2]}}, nil
	case 4:
		if strings.HasPrefix(typeHint, "quat") {
			return usdValue{kind: usdValQuat, v4: nums}, nil
		}
		return usdValue{kind: usdValVec4, v4: nums}, nil
	default:
		return usdValue{kind: usdValNone}, nil
	}
}

func (p *usdaParser) parseArray(typeHint string) (usdValue, error) {
	if err := p.advance(); err != nil {
		return usdValue{}, err
	}
	if p.cur.kind == usdaTokRBracket {
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		return usdValue{kind: usdValNone}, nil
	}

	elemHint := strings.TrimSuffix(typeHint, "[]")
	var (
		ints    []int64
		floats  []float64
		vec2s   [][2]float64
		vec3s   [][3]float64
		vec4s   [][4]float64
		strs    []string
		outKind usdValueKind
	)

	for p.cur.kind != usdaTokRBracket && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokComma {
			if err := p.advance(); err != nil {
				return usdValue{}, err
			}
			continue
		}
		p.arrayElems++
		if p.arrayElems > maxUSDArrayElems {
			return usdValue{}, fmt.Errorf("line %d: total array element count exceeds limit %d", p.cur.line, maxUSDArrayElems)
		}
		elem, err := p.parseValue(elemHint)
		if err != nil {
			return usdValue{}, err
		}
		switch elem.kind {
		case usdValInt:
			if outKind == usdValFloats {
				floats = append(floats, float64(elem.i))
			} else {
				outKind = usdValInts
				ints = append(ints, elem.i)
			}
		case usdValFloat:
			if outKind == usdValInts {
				floats = make([]float64, len(ints), len(ints)+1)
				for i, iv := range ints {
					floats[i] = float64(iv)
				}
				ints = nil
			}
			outKind = usdValFloats
			floats = append(floats, elem.f)
		case usdValVec2:
			outKind = usdValVec2s
			vec2s = append(vec2s, elem.v2)
		case usdValVec3:
			outKind = usdValVec3s
			vec3s = append(vec3s, elem.v3)
		case usdValVec4:
			outKind = usdValVec4s
			vec4s = append(vec4s, elem.v4)
		case usdValQuat:
			outKind = usdValQuats
			vec4s = append(vec4s, elem.v4)
		case usdValString:
			outKind = usdValStrings
			strs = append(strs, elem.s)
		case usdValPath:
			outKind = usdValPaths
			strs = append(strs, elem.s)
		case usdValAsset:
			outKind = usdValAssets
			strs = append(strs, elem.s)
			// Optional trailing target prim path on references/payloads: @asset.usd@</Prim>
			if p.cur.kind == usdaTokPath {
				if err := p.advance(); err != nil {
					return usdValue{}, err
				}
			}
			// Optional trailing layer-offset/metadata block on subLayers/references: @layer.usda@ (offset = 10)
			if p.cur.kind == usdaTokLParen {
				tmp := map[string]usdValue{}
				if err := p.parseMetaBlock(tmp); err != nil {
					return usdValue{}, err
				}
			}
		}
		if p.cur.kind == usdaTokComma {
			if err := p.advance(); err != nil {
				return usdValue{}, err
			}
		}
	}
	if p.cur.kind != usdaTokRBracket {
		return usdValue{}, fmt.Errorf("line %d: expected ']' to close array", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return usdValue{}, err
	}

	switch outKind {
	case usdValInts:
		return usdValue{kind: usdValInts, ints: ints}, nil
	case usdValFloats:
		return usdValue{kind: usdValFloats, floats: floats}, nil
	case usdValVec2s:
		return usdValue{kind: usdValVec2s, vec2s: vec2s}, nil
	case usdValVec3s:
		return usdValue{kind: usdValVec3s, vec3s: vec3s}, nil
	case usdValVec4s, usdValQuats:
		return usdValue{kind: outKind, vec4s: vec4s}, nil
	case usdValStrings, usdValPaths, usdValAssets:
		return usdValue{kind: outKind, strings: strs}, nil
	default:
		return usdValue{kind: usdValNone}, nil
	}
}

func (p *usdaParser) parseDict() (usdValue, error) {
	if err := p.advance(); err != nil {
		return usdValue{}, err
	}
	dict := map[string]usdValue{}
	for p.cur.kind != usdaTokRBrace && p.cur.kind != usdaTokEOF {
		if p.cur.kind == usdaTokSemi || p.cur.kind == usdaTokComma {
			if err := p.advance(); err != nil {
				return usdValue{}, err
			}
			continue
		}
		// Dictionary entry: [type] key = value
		var key string
		var typeHint string
		if p.cur.kind == usdaTokIdent {
			first := p.cur.text
			if err := p.advance(); err != nil {
				return usdValue{}, err
			}
			// Optional array brackets on type
			if p.cur.kind == usdaTokLBracket {
				if err := p.advance(); err != nil {
					return usdValue{}, err
				}
				if p.cur.kind == usdaTokRBracket {
					first += "[]"
					if err := p.advance(); err != nil {
						return usdValue{}, err
					}
				}
			}
			if p.cur.kind == usdaTokIdent || p.cur.kind == usdaTokString {
				typeHint = first
				key = p.cur.text
				if err := p.advance(); err != nil {
					return usdValue{}, err
				}
			} else {
				key = first
			}
		} else if p.cur.kind == usdaTokString || p.cur.kind == usdaTokPath {
			key = p.cur.text
			if err := p.advance(); err != nil {
				return usdValue{}, err
			}
		} else {
			return usdValue{}, fmt.Errorf("line %d: unexpected token %q in dictionary", p.cur.line, p.cur.text)
		}
		if p.cur.kind != usdaTokEquals && p.cur.kind != usdaTokColon {
			return usdValue{}, fmt.Errorf("line %d: expected '=' in dictionary entry %q", p.cur.line, key)
		}
		if err := p.advance(); err != nil {
			return usdValue{}, err
		}
		val, err := p.parseValue(typeHint)
		if err != nil {
			return usdValue{}, err
		}
		dict[key] = val
	}
	if p.cur.kind != usdaTokRBrace {
		return usdValue{}, fmt.Errorf("line %d: expected '}' to close dictionary", p.cur.line)
	}
	if err := p.advance(); err != nil {
		return usdValue{}, err
	}
	return usdValue{kind: usdValDict, dict: dict}, nil
}
