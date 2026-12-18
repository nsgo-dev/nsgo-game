package l10n

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const (
	// maxMessageDepth caps nested plural/select block depth during parsing and evaluation.
	maxMessageDepth = 32
	// maxRefDepth caps transitive {@key} expansion depth at runtime.
	maxRefDepth = 16
	// maxRefExpansions caps total {@key} expansions in a single Format call to
	// prevent exponential DAG amplification (billion-laughs) without cycles.
	maxRefExpansions = 1024
	// maxRefOutputBytes stops expanding further {@key} references once the
	// formatted output reaches 1 MiB.
	maxRefOutputBytes = 1 << 20
	// maxSafeFloatInt64 is 2^63, the exact upper bound for int64 conversion
	// (float64(math.MaxInt64) rounds up to 2^63, so valid values satisfy < 2^63).
	maxSafeFloatInt64 = float64(1 << 63)
)

// TemplateError reports a syntax error in a localization message template at a
// 1-based rune Column within the template string.
type TemplateError struct {
	Column  int
	Message string
}

// Error returns the formatted template error including its 1-based column when known.
func (e *TemplateError) Error() string {
	if e.Column > 0 {
		return fmt.Sprintf("column %d: %s", e.Column, e.Message)
	}
	return e.Message
}

const (
	fixMessageTemplate = `use {name}, {name, style[, option]}, {n, plural, ... other {...}}, {g, select, ... other {...}}, or {@key}; escape literal braces at top level with {{ and }}`
	fixCyclicReference = `break the cycle between {@key} message references so references form an acyclic graph`
)

type msgPartKind uint8

const (
	partText msgPartKind = iota
	partPound
	partPlaceholder
	partRef
	partPlural
	partSelect
)

type msgPart struct {
	kind        msgPartKind
	text        string // literal text (partText), target key (partRef), or arg name (partPlural/partSelect)
	raw         string // original source token for partPlaceholder (preserves whitespace in PseudoLocale)
	placeholder Placeholder
	offset      int64
	branches    []msgBranch
	column      int
}

type msgBranch struct {
	selector string // "=0", "one", "other", "female", ...
	exact    bool   // true for =N branches in plural
	exactVal int64  // N for =N branches in plural
	parts    []msgPart
	column   int
}

type parsedMessage struct {
	raw   string
	parts []msgPart
}

type parsedPluralForms struct {
	zero, one, two, few, many, other *parsedMessage
}

// ValidateTemplate parses tmpl strictly as a localization message template and
// returns a *TemplateError with its 1-based rune column if tmpl is malformed.
func ValidateTemplate(tmpl string) error {
	if !strings.ContainsAny(tmpl, "{}") {
		return nil
	}
	_, err := parseMessage(tmpl)
	return err
}

// parseMessageIfComplex parses tmpl only when it contains brace syntax; plain
// literal strings return (nil, nil) so catalog entries avoid allocating an AST
// and []msgPart slice for literals.
func parseMessageIfComplex(tmpl string) (*parsedMessage, error) {
	if !strings.ContainsAny(tmpl, "{}") {
		return nil, nil
	}
	return parseMessage(tmpl)
}

func parseMessage(tmpl string) (*parsedMessage, error) {
	if !strings.ContainsAny(tmpl, "{}") {
		if tmpl == "" {
			return &parsedMessage{raw: tmpl}, nil
		}
		return &parsedMessage{
			raw:   tmpl,
			parts: []msgPart{{kind: partText, text: tmpl, column: 1}},
		}, nil
	}
	p := &msgParser{src: tmpl, pos: 0, col: 1}
	parts, err := p.parseParts(false, false, 0)
	if err != nil {
		return nil, err
	}
	return &parsedMessage{raw: tmpl, parts: parts}, nil
}

func parsePluralFormsIfComplex(forms PluralForms) (parsedPluralForms, error) {
	var out parsedPluralForms
	var err error
	if forms.Zero != "" {
		if out.zero, err = parseMessageIfComplex(forms.Zero); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.One != "" {
		if out.one, err = parseMessageIfComplex(forms.One); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Two != "" {
		if out.two, err = parseMessageIfComplex(forms.Two); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Few != "" {
		if out.few, err = parseMessageIfComplex(forms.Few); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Many != "" {
		if out.many, err = parseMessageIfComplex(forms.Many); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Other != "" {
		if out.other, err = parseMessageIfComplex(forms.Other); err != nil {
			return parsedPluralForms{}, err
		}
	}
	return out, nil
}

func parsePluralForms(forms PluralForms) (parsedPluralForms, error) {
	var out parsedPluralForms
	var err error
	if forms.Zero != "" {
		if out.zero, err = parseMessage(forms.Zero); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.One != "" {
		if out.one, err = parseMessage(forms.One); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Two != "" {
		if out.two, err = parseMessage(forms.Two); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Few != "" {
		if out.few, err = parseMessage(forms.Few); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Many != "" {
		if out.many, err = parseMessage(forms.Many); err != nil {
			return parsedPluralForms{}, err
		}
	}
	if forms.Other != "" {
		if out.other, err = parseMessage(forms.Other); err != nil {
			return parsedPluralForms{}, err
		}
	}
	return out, nil
}

func parsePluralFormsBestEffort(forms PluralForms) parsedPluralForms {
	var out parsedPluralForms
	if forms.Zero != "" {
		out.zero, _ = parseMessage(forms.Zero)
	}
	if forms.One != "" {
		out.one, _ = parseMessage(forms.One)
	}
	if forms.Two != "" {
		out.two, _ = parseMessage(forms.Two)
	}
	if forms.Few != "" {
		out.few, _ = parseMessage(forms.Few)
	}
	if forms.Many != "" {
		out.many, _ = parseMessage(forms.Many)
	}
	if forms.Other != "" {
		out.other, _ = parseMessage(forms.Other)
	}
	return out
}

type msgParser struct {
	src string
	pos int
	col int // 1-based rune column
}

func (p *msgParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *msgParser) peek() byte {
	return p.src[p.pos]
}

func (p *msgParser) advanceByte() byte {
	b := p.src[p.pos]
	p.pos++
	p.col++
	return b
}

func (p *msgParser) advanceRune() (rune, int) {
	b := p.src[p.pos]
	if b < utf8.RuneSelf {
		p.pos++
		p.col++
		return rune(b), 1
	}
	r, size := utf8.DecodeRuneInString(p.src[p.pos:])
	p.pos += size
	p.col++
	return r, size
}

func (p *msgParser) skipSpace() {
	for !p.eof() {
		switch p.peek() {
		case ' ', '\t', '\n', '\r':
			p.advanceByte()
		default:
			return
		}
	}
}

func (p *msgParser) errAt(col int, format string, args ...any) error {
	return &TemplateError{
		Column:  col,
		Message: fmt.Sprintf(format, args...),
	}
}

func (p *msgParser) parseParts(inBranch, inPlural bool, depth int) ([]msgPart, error) {
	var parts []msgPart
	var textBuf strings.Builder
	textCol := 0

	flushText := func() {
		if textBuf.Len() > 0 {
			parts = append(parts, msgPart{
				kind:   partText,
				text:   textBuf.String(),
				column: textCol,
			})
			textBuf.Reset()
			textCol = 0
		}
	}
	writeTextByte := func(b byte, col int) {
		if textCol == 0 {
			textCol = col
		}
		textBuf.WriteByte(b)
	}
	writeTextRune := func(r rune, col int) {
		if textCol == 0 {
			textCol = col
		}
		textBuf.WriteRune(r)
	}

	for !p.eof() {
		b := p.peek()
		switch b {
		case '{':
			if !inBranch && p.pos+1 < len(p.src) && p.src[p.pos+1] == '{' {
				col := p.col
				p.advanceByte()
				p.advanceByte()
				writeTextByte('{', col)
				continue
			}
			flushText()
			part, err := p.parseBraceExpr(inPlural, depth)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		case '}':
			if inBranch {
				flushText()
				p.advanceByte() // consume branch-closing '}'
				return parts, nil
			}
			if p.pos+1 < len(p.src) && p.src[p.pos+1] == '}' {
				col := p.col
				p.advanceByte()
				p.advanceByte()
				writeTextByte('}', col)
				continue
			}
			return nil, p.errAt(p.col, "unexpected '}' (use '}}' for a literal brace)")
		case '#':
			if inPlural {
				flushText()
				col := p.col
				p.advanceByte()
				parts = append(parts, msgPart{kind: partPound, column: col})
				continue
			}
			col := p.col
			p.advanceByte()
			writeTextByte('#', col)
		default:
			col := p.col
			r, _ := p.advanceRune()
			writeTextRune(r, col)
		}
	}

	if inBranch {
		return nil, p.errAt(p.col, "unclosed '{' in branch")
	}
	flushText()
	return parts, nil
}

func (p *msgParser) parseBraceExpr(inPlural bool, depth int) (msgPart, error) {
	openPos := p.pos
	openCol := p.col
	p.advanceByte() // consume '{'

	if p.eof() {
		return msgPart{}, p.errAt(openCol, "unclosed '{' (use '{{' for a literal brace)")
	}
	if p.peek() == '}' {
		return msgPart{}, p.errAt(openCol, "empty placeholder '{}'")
	}
	if p.peek() == '{' {
		return msgPart{}, p.errAt(p.col, "unexpected '{' inside placeholder")
	}

	// Reference to another key: {@key}
	if p.peek() == '@' {
		return p.parseKeyRef(openCol)
	}

	p.skipSpace()
	if p.eof() {
		return msgPart{}, p.errAt(openCol, "unclosed '{'")
	}
	if p.peek() == '}' {
		return msgPart{}, p.errAt(openCol, "empty placeholder name")
	}

	nameCol := p.col
	name := p.readToken()
	if name == "" {
		if p.peek() == ',' {
			return msgPart{}, p.errAt(nameCol, "placeholder has an empty parameter name")
		}
		return msgPart{}, p.errAt(p.col, "invalid character %q in placeholder", p.peek())
	}
	if strings.HasPrefix(name, "@") {
		return msgPart{}, p.errAt(nameCol, "unexpected whitespace before '@' in key reference (write {@key})")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return msgPart{}, p.errAt(nameCol, "placeholder name %q must not contain control characters", name)
	}

	p.skipSpace()
	if p.eof() {
		return msgPart{}, p.errAt(openCol, "unclosed '{' for placeholder %q", name)
	}

	switch p.peek() {
	case '}':
		p.advanceByte()
		return msgPart{
			kind:        partPlaceholder,
			raw:         p.src[openPos:p.pos],
			placeholder: Placeholder{Name: name},
			column:      openCol,
		}, nil
	case ',':
		p.advanceByte()
	default:
		return msgPart{}, p.errAt(p.col, "expected ',' or '}' after placeholder name %q", name)
	}

	p.skipSpace()
	if p.eof() {
		return msgPart{}, p.errAt(openCol, "unclosed '{' for placeholder %q", name)
	}
	styleCol := p.col
	style := p.readToken()
	if style == "" {
		return msgPart{}, p.errAt(styleCol, "missing style after ',' in placeholder %q", name)
	}

	switch style {
	case "plural":
		p.skipSpace()
		if p.eof() || p.peek() != ',' {
			return msgPart{}, p.errAt(p.col, "expected ',' after 'plural' for placeholder %q", name)
		}
		p.advanceByte()
		return p.parsePluralBody(name, openCol, depth)

	case "select":
		p.skipSpace()
		if p.eof() || p.peek() != ',' {
			return msgPart{}, p.errAt(p.col, "expected ',' after 'select' for placeholder %q", name)
		}
		p.advanceByte()
		return p.parseSelectBody(name, openCol, inPlural, depth)

	case "number", "integer", "percent", "compact", "list", "duration":
		p.skipSpace()
		if p.eof() {
			return msgPart{}, p.errAt(openCol, "unclosed '{' for placeholder %q", name)
		}
		if p.peek() == '}' {
			p.advanceByte()
			return msgPart{
				kind:        partPlaceholder,
				raw:         p.src[openPos:p.pos],
				placeholder: Placeholder{Name: name, Style: style},
				column:      openCol,
			}, nil
		}
		if p.peek() != ',' {
			return msgPart{}, p.errAt(p.col, "expected ',' or '}' after style %q in placeholder %q", style, name)
		}
		p.advanceByte() // consume ','
		optStartPos := p.pos
		optCol := p.col
		for !p.eof() {
			ch := p.peek()
			if ch == '}' {
				rawInner := p.src[openPos+1 : p.pos]
				opt := strings.TrimSpace(p.src[optStartPos:p.pos])
				p.advanceByte()
				if opt == "" {
					return msgPart{}, p.errAt(optCol, "placeholder {%s} has an empty style option", rawInner)
				}
				normOpt, err := validatePlaceholderOption(rawInner, style, opt)
				if err != nil {
					return msgPart{}, p.errAt(optCol, "%s", err.Error())
				}
				return msgPart{
					kind:        partPlaceholder,
					raw:         p.src[openPos:p.pos],
					placeholder: Placeholder{Name: name, Style: style, Option: normOpt},
					column:      openCol,
				}, nil
			}
			if ch == ',' {
				return msgPart{}, p.errAt(p.col, "placeholder {%s} has too many comma-separated parts", name+", "+style)
			}
			if ch == '{' || ch == '\n' || ch == '\r' {
				return msgPart{}, p.errAt(p.col, "unexpected %q in placeholder option for %q", ch, name)
			}
			p.advanceRune()
		}
		return msgPart{}, p.errAt(openCol, "unclosed '{' for placeholder %q", name)

	default:
		return msgPart{}, p.errAt(styleCol, "placeholder {%s, %s} has unknown style %q (want number, integer, percent, compact, list, duration, plural, or select)", name, style, style)
	}
}

func (p *msgParser) parseKeyRef(openCol int) (msgPart, error) {
	p.advanceByte() // consume '@'
	keyStart := p.pos
	keyCol := p.col
	for !p.eof() {
		ch := p.peek()
		if ch == '}' {
			key := p.src[keyStart:p.pos]
			p.advanceByte()
			if key == "" {
				return msgPart{}, p.errAt(openCol, "empty key reference '{@}'")
			}
			if err := checkStringTableKey(key); err != nil {
				return msgPart{}, p.errAt(keyCol, "invalid key reference {@%s}: %v", key, err)
			}
			return msgPart{
				kind:   partRef,
				text:   key,
				column: openCol,
			}, nil
		}
		if ch == '{' || ch == ',' || ch == '\n' || ch == '\r' {
			return msgPart{}, p.errAt(p.col, "unexpected %q in key reference", ch)
		}
		p.advanceRune()
	}
	return msgPart{}, p.errAt(openCol, "unclosed key reference '{@%s'", p.src[keyStart:])
}

func (p *msgParser) parsePluralBody(name string, openCol, depth int) (msgPart, error) {
	if depth >= maxMessageDepth {
		return msgPart{}, p.errAt(openCol, "message nesting exceeds maximum depth of %d", maxMessageDepth)
	}
	p.skipSpace()

	var offset int64
	if strings.HasPrefix(p.src[p.pos:], "offset:") {
		offCol := p.col
		tok := p.readToken()
		numStr := strings.TrimPrefix(tok, "offset:")
		if numStr == "" || !isASCIIDigits(numStr) {
			return msgPart{}, p.errAt(offCol, "invalid plural offset %q (want non-negative integer like offset:1)", tok)
		}
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil || n < 0 {
			return msgPart{}, p.errAt(offCol, "invalid plural offset %q", tok)
		}
		offset = n
		p.skipSpace()
	}

	var branches []msgBranch
	seenCat := make(map[string]bool)
	seenExact := make(map[int64]bool)
	hasOther := false

	for {
		p.skipSpace()
		if p.eof() {
			return msgPart{}, p.errAt(openCol, "unclosed plural block {%s}", name)
		}
		if p.peek() == '}' {
			p.advanceByte()
			break
		}
		selCol := p.col
		sel := p.readToken()
		if sel == "" {
			return msgPart{}, p.errAt(selCol, "expected plural branch selector in {%s}", name)
		}

		var br msgBranch
		br.selector = sel
		br.column = selCol
		if strings.HasPrefix(sel, "=") {
			numStr := sel[1:]
			if numStr == "" || !isASCIIDigits(numStr) {
				return msgPart{}, p.errAt(selCol, "invalid exact plural selector %q (want =N with non-negative integer)", sel)
			}
			n, err := strconv.ParseInt(numStr, 10, 64)
			if err != nil || n < 0 {
				return msgPart{}, p.errAt(selCol, "invalid exact plural selector %q", sel)
			}
			if seenExact[n] {
				return msgPart{}, p.errAt(selCol, "duplicate plural selector %q in {%s}", sel, name)
			}
			seenExact[n] = true
			br.exact = true
			br.exactVal = n
		} else {
			switch sel {
			case "zero", "one", "two", "few", "many", "other":
			default:
				return msgPart{}, p.errAt(selCol, "unknown plural selector %q in {%s} (want =N, zero, one, two, few, many, or other)", sel, name)
			}
			if seenCat[sel] {
				return msgPart{}, p.errAt(selCol, "duplicate plural selector %q in {%s}", sel, name)
			}
			seenCat[sel] = true
			if sel == "other" {
				hasOther = true
			}
		}

		p.skipSpace()
		if p.eof() || p.peek() != '{' {
			return msgPart{}, p.errAt(p.col, "expected '{' after plural selector %q in {%s}", sel, name)
		}
		branchOpenCol := p.col
		p.advanceByte() // consume '{'
		branchParts, err := p.parseParts(true, true, depth+1)
		if err != nil {
			if te, ok := err.(*TemplateError); ok && te.Message == "unclosed '{' in branch" {
				return msgPart{}, p.errAt(branchOpenCol, "unclosed '{' in plural branch %q of {%s}", sel, name)
			}
			return msgPart{}, err
		}
		br.parts = branchParts
		branches = append(branches, br)
	}

	if !hasOther {
		return msgPart{}, p.errAt(openCol, "plural {%s} is missing required \"other\" branch", name)
	}
	return msgPart{
		kind:     partPlural,
		text:     name,
		offset:   offset,
		branches: branches,
		column:   openCol,
	}, nil
}

func (p *msgParser) parseSelectBody(name string, openCol int, inPlural bool, depth int) (msgPart, error) {
	if depth >= maxMessageDepth {
		return msgPart{}, p.errAt(openCol, "message nesting exceeds maximum depth of %d", maxMessageDepth)
	}
	var branches []msgBranch
	seen := make(map[string]bool)
	hasOther := false

	for {
		p.skipSpace()
		if p.eof() {
			return msgPart{}, p.errAt(openCol, "unclosed select block {%s}", name)
		}
		if p.peek() == '}' {
			p.advanceByte()
			break
		}
		selCol := p.col
		sel := p.readToken()
		if sel == "" {
			return msgPart{}, p.errAt(selCol, "expected select branch key in {%s}", name)
		}
		if strings.IndexFunc(sel, unicode.IsControl) >= 0 {
			return msgPart{}, p.errAt(selCol, "select key %q must not contain control characters", sel)
		}
		if seen[sel] {
			return msgPart{}, p.errAt(selCol, "duplicate select key %q in {%s}", sel, name)
		}
		seen[sel] = true
		if sel == "other" {
			hasOther = true
		}

		p.skipSpace()
		if p.eof() || p.peek() != '{' {
			return msgPart{}, p.errAt(p.col, "expected '{' after select key %q in {%s}", sel, name)
		}
		branchOpenCol := p.col
		p.advanceByte() // consume '{'
		branchParts, err := p.parseParts(true, inPlural, depth+1)
		if err != nil {
			if te, ok := err.(*TemplateError); ok && te.Message == "unclosed '{' in branch" {
				return msgPart{}, p.errAt(branchOpenCol, "unclosed '{' in select branch %q of {%s}", sel, name)
			}
			return msgPart{}, err
		}
		branches = append(branches, msgBranch{
			selector: sel,
			parts:    branchParts,
			column:   selCol,
		})
	}

	if !hasOther {
		return msgPart{}, p.errAt(openCol, "select {%s} is missing required \"other\" branch", name)
	}
	return msgPart{
		kind:     partSelect,
		text:     name,
		branches: branches,
		column:   openCol,
	}, nil
}

// readToken reads a non-empty run of characters stopping before whitespace, '{', '}', or ','.
func (p *msgParser) readToken() string {
	start := p.pos
	for !p.eof() {
		ch := p.peek()
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '{' || ch == '}' || ch == ',' {
			break
		}
		p.advanceRune()
	}
	return p.src[start:p.pos]
}

// --- Evaluation ---

type evalState struct {
	refStack      []string
	refExpansions int
}

func (c *Catalog) evalPartsLocked(
	locale, matchedLoc, fmtLoc string,
	parts []msgPart,
	args []Arg,
	defaultLatin bool,
	hasPlural bool,
	pluralVal any,
	state *evalState,
	out *strings.Builder,
) {
	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case partText:
			out.WriteString(pt.text)

		case partPound:
			if hasPlural {
				out.WriteString(formatStyledArg(fmtLoc, Placeholder{Style: "number"}, pluralVal, defaultLatin))
			} else {
				out.WriteByte('#')
			}

		case partPlaceholder:
			if val, ok := findArg(args, pt.placeholder.Name); ok {
				out.WriteString(formatStyledArg(fmtLoc, pt.placeholder, val, defaultLatin))
			} else {
				out.WriteString(pt.raw)
			}

		case partRef:
			target := pt.text
			if len(state.refStack) >= maxRefDepth ||
				state.refExpansions >= maxRefExpansions ||
				out.Len() >= maxRefOutputBytes ||
				slices.Contains(state.refStack, target) {
				out.WriteString("{@")
				out.WriteString(target)
				out.WriteByte('}')
				continue
			}
			refEntry, refMatchedLoc, ok := c.lookupLocked(locale, target)
			if !ok {
				out.WriteString("{@")
				out.WriteString(target)
				out.WriteByte('}')
				continue
			}
			pm, raw := selectEntryTemplate(refMatchedLoc, refEntry, nil, args)
			state.refExpansions++
			state.refStack = append(state.refStack, target)
			if pm != nil {
				c.evalPartsLocked(locale, refMatchedLoc, fmtLoc, pm.parts, args, defaultLatin, false, nil, state, out)
			} else {
				out.WriteString(interpolateLocale(fmtLoc, raw, args, defaultLatin))
			}
			state.refStack = state.refStack[:len(state.refStack)-1]

		case partPlural:
			br, adjVal, okNum := selectInlinePluralBranch(matchedLoc, pt, args)
			if br != nil {
				c.evalPartsLocked(locale, matchedLoc, fmtLoc, br.parts, args, defaultLatin, okNum, adjVal, state, out)
			}

		case partSelect:
			br := selectInlineSelectBranch(pt, args)
			if br != nil {
				c.evalPartsLocked(locale, matchedLoc, fmtLoc, br.parts, args, defaultLatin, hasPlural, pluralVal, state, out)
			}
		}
	}
}

func selectInlinePluralBranch(matchedLoc string, pt *msgPart, args []Arg) (*msgBranch, any, bool) {
	var otherBr *msgBranch
	for i := range pt.branches {
		if !pt.branches[i].exact && pt.branches[i].selector == "other" {
			otherBr = &pt.branches[i]
			break
		}
	}

	val, ok := findArg(args, pt.text)
	if !ok {
		return otherBr, nil, false
	}

	if iv, isInt := asInt64(val); isInt {
		// Exact matches (=N) test against the raw value before subtracting offset.
		var adjVal any
		var adjInt int64
		underflow := pt.offset > 0 && iv < math.MinInt64+pt.offset
		if underflow {
			adjVal = float64(iv) - float64(pt.offset)
		} else {
			adjInt = iv - pt.offset
			adjVal = adjInt
		}
		for i := range pt.branches {
			if pt.branches[i].exact && pt.branches[i].exactVal == iv {
				return &pt.branches[i], adjVal, true
			}
		}
		var catName string
		if underflow {
			catName = PluralOther.String()
		} else {
			catName = pluralCategoryForInt64(matchedLoc, adjInt).String()
		}
		for i := range pt.branches {
			if !pt.branches[i].exact && pt.branches[i].selector == catName {
				return &pt.branches[i], adjVal, true
			}
		}
		return otherBr, adjVal, true
	}

	if fv, isFloat := asFloat64(val); isFloat && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
		if fv == math.Trunc(fv) && fv >= -maxSafeFloatInt64 && fv < maxSafeFloatInt64 {
			iv := int64(fv)
			for i := range pt.branches {
				if pt.branches[i].exact && pt.branches[i].exactVal == iv {
					return &pt.branches[i], fv - float64(pt.offset), true
				}
			}
		}
		adj := fv - float64(pt.offset)
		var catName string
		if !math.IsInf(adj, 0) && adj == math.Trunc(adj) && adj >= -maxSafeFloatInt64 && adj < maxSafeFloatInt64 {
			catName = pluralCategoryForInt64(matchedLoc, int64(adj)).String()
		} else {
			catName = PluralOther.String()
		}
		for i := range pt.branches {
			if !pt.branches[i].exact && pt.branches[i].selector == catName {
				return &pt.branches[i], adj, true
			}
		}
		return otherBr, adj, true
	}

	return otherBr, val, true
}

func selectInlineSelectBranch(pt *msgPart, args []Arg) *msgBranch {
	var otherBr *msgBranch
	for i := range pt.branches {
		if pt.branches[i].selector == "other" {
			otherBr = &pt.branches[i]
			break
		}
	}
	val, ok := findArg(args, pt.text)
	if !ok {
		return otherBr
	}
	sel := formatArgValue(val)
	for i := range pt.branches {
		if pt.branches[i].selector == sel {
			return &pt.branches[i]
		}
	}
	return otherBr
}

func pluralCategoryForInt64(locale string, count int64) PluralCategory {
	var n uint64
	if count < 0 {
		n = uint64(-(count + 1)) + 1
	} else {
		n = uint64(count)
	}
	return evalCLDRPluralRule(pluralRuleID(locale), n)
}

// --- AST inspection helpers ---

func collectMessageRefs(parts []msgPart, out *[]string) {
	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case partRef:
			if !slices.Contains(*out, pt.text) {
				*out = append(*out, pt.text)
			}
		case partPlural, partSelect:
			for j := range pt.branches {
				collectMessageRefs(pt.branches[j].parts, out)
			}
		}
	}
}

func collectEntryRefs(e entry) []string {
	var refs []string
	if e.plural != nil {
		for _, pm := range []*parsedMessage{
			e.plural.parsed.zero,
			e.plural.parsed.one,
			e.plural.parsed.two,
			e.plural.parsed.few,
			e.plural.parsed.many,
			e.plural.parsed.other,
		} {
			if pm != nil {
				collectMessageRefs(pm.parts, &refs)
			}
		}
	} else if e.parsed != nil {
		collectMessageRefs(e.parsed.parts, &refs)
	}
	return refs
}

func collectFormattingPlaceholders(parts []msgPart, out *[]Placeholder) {
	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case partPlaceholder:
			*out = append(*out, pt.placeholder)
		case partPlural, partSelect:
			for j := range pt.branches {
				collectFormattingPlaceholders(pt.branches[j].parts, out)
			}
		}
	}
}

type messageSignature struct {
	placeholders map[string]struct{}
	selectKeys   map[string]map[string]struct{}
	hasBranching bool
}

func newMessageSignature() *messageSignature {
	return &messageSignature{
		placeholders: make(map[string]struct{}),
		selectKeys:   make(map[string]map[string]struct{}),
	}
}

func (s *messageSignature) addParts(parts []msgPart) {
	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case partPlaceholder:
			s.placeholders[pt.placeholder.Name] = struct{}{}
		case partPlural:
			s.hasBranching = true
			s.placeholders[pt.text] = struct{}{}
			for j := range pt.branches {
				s.addParts(pt.branches[j].parts)
			}
		case partSelect:
			s.hasBranching = true
			s.placeholders[pt.text] = struct{}{}
			keys := s.selectKeys[pt.text]
			if keys == nil {
				keys = make(map[string]struct{})
				s.selectKeys[pt.text] = keys
			}
			for j := range pt.branches {
				keys[pt.branches[j].selector] = struct{}{}
				s.addParts(pt.branches[j].parts)
			}
		}
	}
}

func stripMessageParts(parts []msgPart, b *strings.Builder) {
	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case partText:
			b.WriteString(pt.text)
		case partPlural, partSelect:
			for j := range pt.branches {
				stripMessageParts(pt.branches[j].parts, b)
			}
		}
	}
}

func pseudoMessageParts(parts []msgPart, inBranch bool, b *strings.Builder) {
	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case partText:
			pseudoWriteText(pt.text, !inBranch, b)
		case partPound:
			b.WriteByte('#')
		case partPlaceholder:
			b.WriteString(pt.raw)
		case partRef:
			b.WriteString("{@")
			b.WriteString(pt.text)
			b.WriteByte('}')
		case partPlural:
			b.WriteByte('{')
			b.WriteString(pt.text)
			b.WriteString(", plural,")
			if pt.offset > 0 {
				b.WriteString(" offset:")
				b.WriteString(strconv.FormatInt(pt.offset, 10))
			}
			for j := range pt.branches {
				br := &pt.branches[j]
				b.WriteByte(' ')
				b.WriteString(br.selector)
				b.WriteString(" {")
				pseudoMessageParts(br.parts, true, b)
				b.WriteByte('}')
			}
			b.WriteByte('}')
		case partSelect:
			b.WriteByte('{')
			b.WriteString(pt.text)
			b.WriteString(", select,")
			for j := range pt.branches {
				br := &pt.branches[j]
				b.WriteByte(' ')
				b.WriteString(br.selector)
				b.WriteString(" {")
				pseudoMessageParts(br.parts, true, b)
				b.WriteByte('}')
			}
			b.WriteByte('}')
		}
	}
}

func pseudoWriteText(text string, escapeBraces bool, b *strings.Builder) {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch r {
		case '{':
			if escapeBraces {
				b.WriteString("{{")
			} else {
				b.WriteByte('{')
			}
		case '}':
			if escapeBraces {
				b.WriteString("}}")
			} else {
				b.WriteByte('}')
			}
		case 'a', 'A':
			b.WriteRune('Å')
		case 'e', 'E':
			b.WriteRune('Ë')
		case 'i', 'I':
			b.WriteRune('Ï')
		case 'o', 'O':
			b.WriteRune('Ö')
		case 'u', 'U':
			b.WriteRune('Ü')
		default:
			b.WriteString(text[i : i+size])
		}
		i += size
	}
}

// --- Static reference cycle detection ---

// findRefCycle returns the first deterministic cycle (e.g. ["a", "b", "a"]) in
// refsByKey using 3-color DFS in sorted key order, or nil if acyclic.
func findRefCycle(refsByKey map[string][]string) []string {
	keys := make([]string, 0, len(refsByKey))
	for k := range refsByKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := make(map[string]uint8, len(refsByKey))
	var stack []string

	var dfs func(k string) []string
	dfs = func(k string) []string {
		color[k] = gray
		stack = append(stack, k)
		for _, target := range refsByKey[k] {
			if _, exists := refsByKey[target]; !exists {
				continue
			}
			switch color[target] {
			case gray:
				idx := slices.Index(stack, target)
				cycle := make([]string, 0, len(stack)-idx+1)
				cycle = append(cycle, stack[idx:]...)
				cycle = append(cycle, target)
				return cycle
			case white:
				if cyc := dfs(target); cyc != nil {
					return cyc
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[k] = black
		return nil
	}

	for _, k := range keys {
		if color[k] == white {
			if cyc := dfs(k); cyc != nil {
				return cyc
			}
		}
	}
	return nil
}

func checkStringTableRefCycles(t *StringTable) error {
	var refsByKey map[string][]string
	var isPluralKey map[string]bool
	for k, v := range t.Strings {
		if !strings.Contains(v, "{@") {
			continue
		}
		pm, err := parseMessage(v)
		if err != nil {
			continue
		}
		var refs []string
		collectMessageRefs(pm.parts, &refs)
		if len(refs) > 0 {
			if refsByKey == nil {
				refsByKey = make(map[string][]string)
			}
			refsByKey[k] = refs
		}
	}
	for k, forms := range t.Plurals {
		var refs []string
		forms.EachForm(func(_ PluralCategory, tmpl string) {
			if !strings.Contains(tmpl, "{@") {
				return
			}
			if pm, err := parseMessage(tmpl); err == nil {
				collectMessageRefs(pm.parts, &refs)
			}
		})
		if len(refs) > 0 {
			if refsByKey == nil {
				refsByKey = make(map[string][]string)
			}
			if isPluralKey == nil {
				isPluralKey = make(map[string]bool)
			}
			isPluralKey[k] = true
			refsByKey[k] = refs
		}
	}
	if len(refsByKey) == 0 {
		return nil
	}
	if cyc := findRefCycle(refsByKey); len(cyc) > 0 {
		section := "strings"
		if isPluralKey[cyc[0]] {
			section = "plurals"
		}
		return loaderr.Errorf(
			loaderr.Path(section, cyc[0]),
			fixCyclicReference,
			"l10n: cyclic message reference: %s",
			strings.Join(cyc, " -> "),
		)
	}
	return nil
}

func checkMergedEntriesRefCycles(existing, incoming map[string]entry, fieldForKey func(key string, isPlural bool) string) error {
	var refsByKey map[string][]string
	var isPluralKey map[string]bool
	for k, e := range existing {
		if _, overwritten := incoming[k]; overwritten {
			continue
		}
		refs := collectEntryRefs(e)
		if len(refs) == 0 {
			continue
		}
		if refsByKey == nil {
			refsByKey = make(map[string][]string)
		}
		refsByKey[k] = refs
		if e.plural != nil {
			if isPluralKey == nil {
				isPluralKey = make(map[string]bool)
			}
			isPluralKey[k] = true
		}
	}
	for k, e := range incoming {
		refs := collectEntryRefs(e)
		if len(refs) == 0 {
			continue
		}
		if refsByKey == nil {
			refsByKey = make(map[string][]string)
		}
		refsByKey[k] = refs
		if e.plural != nil {
			if isPluralKey == nil {
				isPluralKey = make(map[string]bool)
			}
			isPluralKey[k] = true
		}
	}
	if len(refsByKey) == 0 {
		return nil
	}
	if cyc := findRefCycle(refsByKey); len(cyc) > 0 {
		// Prefer pointing at an incoming key participating in the cycle so the
		// error locates the file currently being loaded.
		reportKey := cyc[0]
		for _, k := range cyc {
			if _, ok := incoming[k]; ok {
				reportKey = k
				break
			}
		}
		field := ""
		if fieldForKey != nil {
			field = fieldForKey(reportKey, isPluralKey[reportKey])
		}
		return loaderr.Errorf(
			field,
			fixCyclicReference,
			"l10n: cyclic message reference: %s",
			strings.Join(cyc, " -> "),
		)
	}
	return nil
}

// --- Cross-locale placeholder and select-key parity auditing ---

// MessageMismatchKind classifies a cross-locale placeholder or select-key
// mismatch reported by CheckMessages.
type MessageMismatchKind string

const (
	// MismatchMissingPlaceholder reports a placeholder present in BaseLocale
	// that is missing from Locale.
	MismatchMissingPlaceholder MessageMismatchKind = "missing_placeholder"
	// MismatchExtraPlaceholder reports a placeholder present in Locale that is
	// absent from BaseLocale.
	MismatchExtraPlaceholder MessageMismatchKind = "extra_placeholder"
	// MismatchMissingSelectKey reports a select branch key present in BaseLocale
	// that is missing from Locale.
	MismatchMissingSelectKey MessageMismatchKind = "missing_select_key"
	// MismatchExtraSelectKey reports a select branch key present in Locale that
	// is absent from BaseLocale.
	MismatchExtraSelectKey MessageMismatchKind = "extra_select_key"
)

// MessageMismatch reports one placeholder or select-key difference between
// Locale and BaseLocale for a message key.
type MessageMismatch struct {
	Kind        MessageMismatchKind
	Key         string
	IsPlural    bool
	BaseLocale  string
	Locale      string
	Placeholder string
	SelectKey   string
}

// CheckMessages compares every locale's placeholders and select branch keys
// against the base locale ("en" when present, otherwise the first locale in
// sorted order) across all string and plural keys defined in both locales.
//
// Results are sorted deterministically by Locale, Key, IsPlural, Kind,
// Placeholder, and SelectKey.
func CheckMessages(tables ...*StringTable) []MessageMismatch {
	type mergedLocale struct {
		strings map[string]string
		plurals map[string]PluralForms
	}
	byLocale := make(map[string]*mergedLocale)
	for _, t := range tables {
		if t == nil {
			continue
		}
		loc := NormalizeLocale(t.Locale)
		if loc == "" {
			continue
		}
		ml := byLocale[loc]
		if ml == nil {
			ml = &mergedLocale{
				strings: make(map[string]string),
				plurals: make(map[string]PluralForms),
			}
			byLocale[loc] = ml
		}
		for k, v := range t.Strings {
			ml.strings[k] = v
			delete(ml.plurals, k)
		}
		for k, pf := range t.Plurals {
			ml.plurals[k] = pf
			delete(ml.strings, k)
		}
	}
	if len(byLocale) < 2 {
		return nil
	}

	locales := make([]string, 0, len(byLocale))
	for loc := range byLocale {
		locales = append(locales, loc)
	}
	slices.Sort(locales)
	baseLocale := locales[0]
	if slices.Contains(locales, "en") {
		baseLocale = "en"
	}

	base := byLocale[baseLocale]
	var mismatches []MessageMismatch

	compareSigs := func(loc, key string, isPlural bool, baseSig, locSig *messageSignature) {
		for _, ph := range sortedKeys(baseSig.placeholders) {
			if _, ok := locSig.placeholders[ph]; !ok {
				mismatches = append(mismatches, MessageMismatch{
					Kind:        MismatchMissingPlaceholder,
					Key:         key,
					IsPlural:    isPlural,
					BaseLocale:  baseLocale,
					Locale:      loc,
					Placeholder: ph,
				})
			}
		}
		for _, ph := range sortedKeys(locSig.placeholders) {
			if _, ok := baseSig.placeholders[ph]; !ok {
				mismatches = append(mismatches, MessageMismatch{
					Kind:        MismatchExtraPlaceholder,
					Key:         key,
					IsPlural:    isPlural,
					BaseLocale:  baseLocale,
					Locale:      loc,
					Placeholder: ph,
				})
			}
		}

		// Compare select branch keys for variables present in both locales.
		selectVars := make(map[string]struct{})
		for v := range baseSig.selectKeys {
			if _, ok := locSig.placeholders[v]; ok {
				selectVars[v] = struct{}{}
			}
		}
		for v := range locSig.selectKeys {
			if _, ok := baseSig.placeholders[v]; ok {
				selectVars[v] = struct{}{}
			}
		}
		for _, v := range sortedKeys(selectVars) {
			baseKeys := baseSig.selectKeys[v]
			locKeys := locSig.selectKeys[v]
			for _, sk := range sortedKeys(baseKeys) {
				if _, ok := locKeys[sk]; !ok {
					mismatches = append(mismatches, MessageMismatch{
						Kind:        MismatchMissingSelectKey,
						Key:         key,
						IsPlural:    isPlural,
						BaseLocale:  baseLocale,
						Locale:      loc,
						Placeholder: v,
						SelectKey:   sk,
					})
				}
			}
			for _, sk := range sortedKeys(locKeys) {
				if _, ok := baseKeys[sk]; !ok {
					mismatches = append(mismatches, MessageMismatch{
						Kind:        MismatchExtraSelectKey,
						Key:         key,
						IsPlural:    isPlural,
						BaseLocale:  baseLocale,
						Locale:      loc,
						Placeholder: v,
						SelectKey:   sk,
					})
				}
			}
		}
	}

	for _, loc := range locales {
		if loc == baseLocale {
			continue
		}
		cur := byLocale[loc]
		for _, key := range sortedKeys(base.strings) {
			locTmpl, ok := cur.strings[key]
			if !ok {
				continue
			}
			basePM, err1 := parseMessage(base.strings[key])
			locPM, err2 := parseMessage(locTmpl)
			if err1 != nil || err2 != nil {
				continue
			}
			baseSig := newMessageSignature()
			baseSig.addParts(basePM.parts)
			locSig := newMessageSignature()
			locSig.addParts(locPM.parts)
			compareSigs(loc, key, false, baseSig, locSig)
		}

		for _, key := range sortedKeys(base.plurals) {
			locPF, ok := cur.plurals[key]
			if !ok {
				continue
			}
			baseSig := newMessageSignature()
			baseOK := true
			base.plurals[key].EachForm(func(_ PluralCategory, tmpl string) {
				pm, err := parseMessage(tmpl)
				if err != nil {
					baseOK = false
					return
				}
				baseSig.addParts(pm.parts)
			})
			locSig := newMessageSignature()
			locOK := true
			locPF.EachForm(func(_ PluralCategory, tmpl string) {
				pm, err := parseMessage(tmpl)
				if err != nil {
					locOK = false
					return
				}
				locSig.addParts(pm.parts)
			})
			if !baseOK || !locOK {
				continue
			}
			compareSigs(loc, key, true, baseSig, locSig)
		}
	}

	slices.SortFunc(mismatches, func(a, b MessageMismatch) int {
		return cmp.Or(
			cmp.Compare(a.Locale, b.Locale),
			cmp.Compare(a.Key, b.Key),
			cmp.Compare(boolInt(a.IsPlural), boolInt(b.IsPlural)),
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(a.Placeholder, b.Placeholder),
			cmp.Compare(a.SelectKey, b.SelectKey),
		)
	})
	return mismatches
}

// RefIssueKind classifies a {@key} message reference problem reported by
// CheckMessageRefs.
type RefIssueKind string

const (
	// RefIssueMissingTarget reports a {@key} reference whose target key does not
	// exist in the locale or any locale along its fallback chain.
	RefIssueMissingTarget RefIssueKind = "missing_target"
	// RefIssueCycle reports a cycle among {@key} references (including cycles
	// spanning multiple string-table files or fallback locales).
	RefIssueCycle RefIssueKind = "cycle"
)

// RefIssue reports a broken or cyclic {@key} reference found across string tables.
type RefIssue struct {
	Kind     RefIssueKind
	Locale   string
	Key      string
	IsPlural bool
	Target   string   // referenced key for RefIssueMissingTarget
	Cycle    []string // cycle path for RefIssueCycle (e.g. ["a", "b", "a"])
}

// CheckMessageRefs audits {@key} references across tables, reporting missing
// reference targets (not present in the locale or its fallback chain to base)
// and reference cycles (including across multiple files in the same locale).
func CheckMessageRefs(tables ...*StringTable) []RefIssue {
	type localeEntries struct {
		refs     map[string][]string
		isPlural map[string]bool
	}
	byLocale := make(map[string]*localeEntries)
	for _, t := range tables {
		if t == nil {
			continue
		}
		loc := NormalizeLocale(t.Locale)
		if loc == "" {
			continue
		}
		le := byLocale[loc]
		if le == nil {
			le = &localeEntries{
				refs:     make(map[string][]string),
				isPlural: make(map[string]bool),
			}
			byLocale[loc] = le
		}
		for k, tmpl := range t.Strings {
			pm, err := parseMessage(tmpl)
			if err != nil {
				continue
			}
			var refs []string
			collectMessageRefs(pm.parts, &refs)
			le.refs[k] = refs
			delete(le.isPlural, k)
		}
		for k, pf := range t.Plurals {
			var refs []string
			pf.EachForm(func(_ PluralCategory, tmpl string) {
				if pm, err := parseMessage(tmpl); err == nil {
					collectMessageRefs(pm.parts, &refs)
				}
			})
			le.refs[k] = refs
			le.isPlural[k] = true
		}
	}
	if len(byLocale) == 0 {
		return nil
	}
	locales := make([]string, 0, len(byLocale))
	for loc := range byLocale {
		locales = append(locales, loc)
	}
	slices.Sort(locales)
	baseLocale := locales[0]
	if slices.Contains(locales, "en") {
		baseLocale = "en"
	}

	hasInChain := func(loc, target string) bool {
		for _, cand := range localeFallbackChain(loc, baseLocale) {
			if le, ok := byLocale[cand]; ok {
				if _, exists := le.refs[target]; exists {
					return true
				}
			}
		}
		return false
	}

	var issues []RefIssue
	for _, loc := range locales {
		le := byLocale[loc]
		// Check missing targets.
		for _, key := range sortedKeys(le.refs) {
			for _, target := range le.refs[key] {
				if !hasInChain(loc, target) {
					issues = append(issues, RefIssue{
						Kind:     RefIssueMissingTarget,
						Locale:   loc,
						Key:      key,
						IsPlural: le.isPlural[key],
						Target:   target,
					})
				}
			}
		}
		// Check cycles within the effective lookup graph for loc.
		effectiveRefs := make(map[string][]string)
		for _, cand := range localeFallbackChain(loc, baseLocale) {
			if cle, ok := byLocale[cand]; ok {
				for k, refs := range cle.refs {
					if _, already := effectiveRefs[k]; !already {
						effectiveRefs[k] = refs
					}
				}
			}
		}
		if cyc := findRefCycle(effectiveRefs); len(cyc) > 0 {
			// Report only if at least one key in the cycle belongs to loc
			// (avoid reporting a baseLocale cycle again for every child locale).
			reportKey := ""
			for _, k := range cyc {
				if _, owned := le.refs[k]; owned {
					reportKey = k
					break
				}
			}
			if reportKey != "" {
				issues = append(issues, RefIssue{
					Kind:     RefIssueCycle,
					Locale:   loc,
					Key:      reportKey,
					IsPlural: le.isPlural[reportKey],
					Cycle:    cyc,
				})
			}
		}
	}

	slices.SortFunc(issues, func(a, b RefIssue) int {
		return cmp.Or(
			cmp.Compare(a.Locale, b.Locale),
			cmp.Compare(a.Key, b.Key),
			cmp.Compare(boolInt(a.IsPlural), boolInt(b.IsPlural)),
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(a.Target, b.Target),
		)
	})
	return issues
}
