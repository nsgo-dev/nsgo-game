package gamewidget

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

const (
	// DefaultPlaceholderSample is the default fixed-width sample text substituted for
	// an unsampled {placeholder} (or inline plural # count) when CheckScreen measures
	// localized text templates and ScreenCheckOptions.PlaceholderSample is empty.
	DefaultPlaceholderSample = "WWWWWW"

	// Template parsing and expansion bounds matching pkg/l10n/message.go.
	maxTemplateDepth         = 32
	maxTemplateRefDepth      = 16
	maxTemplateRefExpansions = 1024
	maxTemplateOutputBytes   = 1 << 20
)

type expandedPlaceholder struct {
	name      string
	value     string
	isDefault bool
}

type expandedTemplate struct {
	text         string
	placeholders []expandedPlaceholder
}

type templateExpander struct {
	samples   map[string]string
	fallback  string
	textMap   map[string]string
	pluralMap map[string]l10n.PluralForms
	fontSize  float32
}

type templateExpandState struct {
	refStack      []string
	refExpansions int
	totalBytes    int
}

func newTemplateExpandState(rootKey string) *templateExpandState {
	if rootKey == "" {
		return &templateExpandState{}
	}
	return &templateExpandState{refStack: []string{rootKey}}
}

func newTemplateExpander(
	samples map[string]string,
	placeholderSample string,
	textMap map[string]string,
	pluralMap map[string]l10n.PluralForms,
	fontSize float32,
) *templateExpander {
	fallback := placeholderSample
	if fallback == "" {
		fallback = DefaultPlaceholderSample
	}
	if fontSize <= 0 {
		fontSize = DefaultScreenFontSize
	}
	return &templateExpander{
		samples:   samples,
		fallback:  fallback,
		textMap:   textMap,
		pluralMap: pluralMap,
		fontSize:  fontSize,
	}
}

func (e *templateExpander) resolveSample(key, name string) (value string, isDefault bool) {
	if len(e.samples) > 0 {
		if key != "" {
			if v, ok := e.samples[key+"."+name]; ok {
				return v, false
			}
		}
		if v, ok := e.samples[name]; ok {
			return v, false
		}
	}
	return e.fallback, true
}

func (e *templateExpander) expand(key, tmpl string) expandedTemplate {
	if !strings.ContainsAny(tmpl, "{}") {
		return expandedTemplate{text: tmpl}
	}
	return e.expandWithState(key, tmpl, newTemplateExpandState(key))
}

func (e *templateExpander) expandWithState(key, tmpl string, state *templateExpandState) expandedTemplate {
	if !strings.ContainsAny(tmpl, "{}") {
		var out strings.Builder
		writeLeaf(&out, state, tmpl)
		return expandedTemplate{text: out.String()}
	}
	if parts, ok := parseScreenTemplate(tmpl); ok {
		return e.evalParts(key, parts, "", state)
	}
	return e.expandLenient(key, tmpl, state)
}

func (e *templateExpander) expandPluralForms(key string, pf l10n.PluralForms) expandedTemplate {
	return e.expandPluralFormsWithState(key, pf, newTemplateExpandState(key))
}

func (e *templateExpander) expandPluralFormsWithState(key string, pf l10n.PluralForms, state *templateExpandState) expandedTemplate {
	var best expandedTemplate
	var bestW float32 = -1
	for _, form := range []string{pf.Other, pf.Many, pf.Few, pf.Two, pf.One, pf.Zero} {
		if form == "" {
			continue
		}
		exp := e.expandWithState(key, form, state)
		w, _ := MeasureScreenText(exp.text, e.fontSize)
		if w > bestW {
			bestW = w
			best = exp
		}
	}
	return best
}

// --- Pass 1: strict single-pass AST parser mirroring pkg/l10n/message.go ---

type screenPartKind uint8

const (
	screenPartText screenPartKind = iota
	screenPartPound
	screenPartPlaceholder
	screenPartRef
	screenPartPlural
	screenPartSelect
)

type screenPart struct {
	kind     screenPartKind
	text     string // literal text, placeholder name, target key, or plural/select arg name
	branches [][]screenPart
}

type screenTemplateParser struct {
	src string
	pos int
}

func parseScreenTemplate(tmpl string) ([]screenPart, bool) {
	p := &screenTemplateParser{src: tmpl}
	parts, ok := p.parseParts(false, false, 0)
	if !ok || p.pos != len(tmpl) {
		return nil, false
	}
	return parts, true
}

func (p *screenTemplateParser) parseParts(inBranch, inPlural bool, depth int) ([]screenPart, bool) {
	var parts []screenPart
	var textBuf strings.Builder

	flushText := func() {
		if textBuf.Len() > 0 {
			parts = append(parts, screenPart{kind: screenPartText, text: textBuf.String()})
			textBuf.Reset()
		}
	}

	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case '{':
			if !inBranch && p.pos+1 < len(p.src) && p.src[p.pos+1] == '{' {
				textBuf.WriteByte('{')
				p.pos += 2
				continue
			}
			flushText()
			part, ok := p.parseBraceExpr(inPlural, depth)
			if !ok {
				return nil, false
			}
			parts = append(parts, part)

		case '}':
			if inBranch {
				flushText()
				p.pos++
				return parts, true
			}
			if p.pos+1 < len(p.src) && p.src[p.pos+1] == '}' {
				textBuf.WriteByte('}')
				p.pos += 2
				continue
			}
			return nil, false

		case '#':
			if inPlural {
				flushText()
				p.pos++
				parts = append(parts, screenPart{kind: screenPartPound})
				continue
			}
			textBuf.WriteByte('#')
			p.pos++

		default:
			if p.src[p.pos] < utf8.RuneSelf {
				textBuf.WriteByte(p.src[p.pos])
				p.pos++
			} else {
				_, size := utf8.DecodeRuneInString(p.src[p.pos:])
				textBuf.WriteString(p.src[p.pos : p.pos+size])
				p.pos += size
			}
		}
	}

	if inBranch {
		return nil, false
	}
	flushText()
	return parts, true
}

func (p *screenTemplateParser) parseBraceExpr(inPlural bool, depth int) (screenPart, bool) {
	p.pos++ // skip '{'
	if p.pos >= len(p.src) {
		return screenPart{}, false
	}
	if p.src[p.pos] == '}' || p.src[p.pos] == '{' {
		return screenPart{}, false
	}
	if p.src[p.pos] == '@' {
		return p.parseKeyRef()
	}

	p.pos = skipTemplateSpace(p.src, p.pos)
	if p.pos >= len(p.src) || p.src[p.pos] == '}' {
		return screenPart{}, false
	}

	name, nextPos := readTemplateToken(p.src, p.pos)
	p.pos = nextPos
	if name == "" || strings.HasPrefix(name, "@") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return screenPart{}, false
	}

	p.pos = skipTemplateSpace(p.src, p.pos)
	if p.pos >= len(p.src) {
		return screenPart{}, false
	}

	switch p.src[p.pos] {
	case '}':
		p.pos++
		return screenPart{kind: screenPartPlaceholder, text: name}, true
	case ',':
		p.pos++
	default:
		return screenPart{}, false
	}

	p.pos = skipTemplateSpace(p.src, p.pos)
	if p.pos >= len(p.src) {
		return screenPart{}, false
	}
	style, nextPos := readTemplateToken(p.src, p.pos)
	p.pos = nextPos
	if style == "" {
		return screenPart{}, false
	}

	switch style {
	case "plural":
		p.pos = skipTemplateSpace(p.src, p.pos)
		if p.pos >= len(p.src) || p.src[p.pos] != ',' {
			return screenPart{}, false
		}
		p.pos++
		return p.parsePluralBody(name, depth)

	case "select":
		p.pos = skipTemplateSpace(p.src, p.pos)
		if p.pos >= len(p.src) || p.src[p.pos] != ',' {
			return screenPart{}, false
		}
		p.pos++
		return p.parseSelectBody(name, inPlural, depth)

	case "number", "integer", "percent", "compact", "list", "duration":
		p.pos = skipTemplateSpace(p.src, p.pos)
		if p.pos >= len(p.src) {
			return screenPart{}, false
		}
		if p.src[p.pos] == '}' {
			p.pos++
			return screenPart{kind: screenPartPlaceholder, text: name}, true
		}
		if p.src[p.pos] != ',' {
			return screenPart{}, false
		}
		p.pos++
		optStart := p.pos
		for p.pos < len(p.src) {
			ch := p.src[p.pos]
			if ch == '}' {
				opt := strings.TrimSpace(p.src[optStart:p.pos])
				p.pos++
				if !isValidPlaceholderStyleOption(style, opt) {
					return screenPart{}, false
				}
				return screenPart{kind: screenPartPlaceholder, text: name}, true
			}
			if ch == ',' || ch == '{' || ch == '\n' || ch == '\r' {
				return screenPart{}, false
			}
			_, size := utf8.DecodeRuneInString(p.src[p.pos:])
			p.pos += size
		}
		return screenPart{}, false

	default:
		return screenPart{}, false
	}
}

func (p *screenTemplateParser) parseKeyRef() (screenPart, bool) {
	p.pos++ // skip '@'
	keyStart := p.pos
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if ch == '}' {
			target := p.src[keyStart:p.pos]
			p.pos++
			if target == "" || strings.TrimSpace(target) != target || strings.IndexFunc(target, unicode.IsControl) >= 0 {
				return screenPart{}, false
			}
			return screenPart{kind: screenPartRef, text: target}, true
		}
		if ch == '{' || ch == ',' || ch == '\n' || ch == '\r' {
			return screenPart{}, false
		}
		_, size := utf8.DecodeRuneInString(p.src[p.pos:])
		p.pos += size
	}
	return screenPart{}, false
}

func (p *screenTemplateParser) parsePluralBody(name string, depth int) (screenPart, bool) {
	if depth >= maxTemplateDepth {
		return screenPart{}, false
	}
	p.pos = skipTemplateSpace(p.src, p.pos)
	if strings.HasPrefix(p.src[p.pos:], "offset:") {
		tok, nextPos := readTemplateToken(p.src, p.pos)
		numStr := strings.TrimPrefix(tok, "offset:")
		if _, ok := parseNonNegativeInt64(numStr); !ok {
			return screenPart{}, false
		}
		p.pos = skipTemplateSpace(p.src, nextPos)
	}

	seenCat := make(map[string]bool)
	seenExact := make(map[int64]bool)
	hasOther := false
	var branches [][]screenPart

	for {
		p.pos = skipTemplateSpace(p.src, p.pos)
		if p.pos >= len(p.src) {
			return screenPart{}, false
		}
		if p.src[p.pos] == '}' {
			p.pos++
			break
		}
		sel, nextPos := readTemplateToken(p.src, p.pos)
		if sel == "" {
			return screenPart{}, false
		}
		if strings.HasPrefix(sel, "=") {
			n, ok := parseNonNegativeInt64(sel[1:])
			if !ok || seenExact[n] {
				return screenPart{}, false
			}
			seenExact[n] = true
		} else {
			switch sel {
			case "zero", "one", "two", "few", "many", "other":
			default:
				return screenPart{}, false
			}
			if seenCat[sel] {
				return screenPart{}, false
			}
			seenCat[sel] = true
			if sel == "other" {
				hasOther = true
			}
		}

		p.pos = skipTemplateSpace(p.src, nextPos)
		if p.pos >= len(p.src) || p.src[p.pos] != '{' {
			return screenPart{}, false
		}
		p.pos++ // skip branch '{'
		brParts, ok := p.parseParts(true, true, depth+1)
		if !ok {
			return screenPart{}, false
		}
		branches = append(branches, brParts)
	}

	if !hasOther {
		return screenPart{}, false
	}
	return screenPart{kind: screenPartPlural, text: name, branches: branches}, true
}

func (p *screenTemplateParser) parseSelectBody(name string, inPlural bool, depth int) (screenPart, bool) {
	if depth >= maxTemplateDepth {
		return screenPart{}, false
	}

	seen := make(map[string]bool)
	hasOther := false
	var branches [][]screenPart

	for {
		p.pos = skipTemplateSpace(p.src, p.pos)
		if p.pos >= len(p.src) {
			return screenPart{}, false
		}
		if p.src[p.pos] == '}' {
			p.pos++
			break
		}
		sel, nextPos := readTemplateToken(p.src, p.pos)
		if sel == "" || strings.IndexFunc(sel, unicode.IsControl) >= 0 || seen[sel] {
			return screenPart{}, false
		}
		seen[sel] = true
		if sel == "other" {
			hasOther = true
		}

		p.pos = skipTemplateSpace(p.src, nextPos)
		if p.pos >= len(p.src) || p.src[p.pos] != '{' {
			return screenPart{}, false
		}
		p.pos++ // skip branch '{'
		brParts, ok := p.parseParts(true, inPlural, depth+1)
		if !ok {
			return screenPart{}, false
		}
		branches = append(branches, brParts)
	}

	if !hasOther {
		return screenPart{}, false
	}
	return screenPart{kind: screenPartSelect, text: name, branches: branches}, true
}

// --- AST evaluator ---

func (e *templateExpander) evalParts(
	key string,
	parts []screenPart,
	pluralVar string,
	state *templateExpandState,
) expandedTemplate {
	var out strings.Builder
	var phs []expandedPlaceholder

	for i := range parts {
		pt := &parts[i]
		switch pt.kind {
		case screenPartText:
			writeLeaf(&out, state, pt.text)

		case screenPartPound:
			if pluralVar != "" {
				val, isDef := e.resolveSample(key, pluralVar)
				writeLeaf(&out, state, val)
				phs = appendPlaceholders(phs, expandedPlaceholder{
					name:      pluralVar,
					value:     val,
					isDefault: isDef,
				})
			} else {
				writeLeaf(&out, state, "#")
			}

		case screenPartPlaceholder:
			val, isDef := e.resolveSample(key, pt.text)
			writeLeaf(&out, state, val)
			phs = appendPlaceholders(phs, expandedPlaceholder{
				name:      pt.text,
				value:     val,
				isDefault: isDef,
			})

		case screenPartRef:
			if exp, ok := e.expandKeyRef(pt.text, state); ok {
				writeCombined(&out, exp.text)
				phs = appendPlaceholders(phs, exp.placeholders...)
			} else {
				writeLeaf(&out, state, "{@"+pt.text+"}")
			}

		case screenPartPlural:
			var best expandedTemplate
			var bestW float32 = -1
			for _, brParts := range pt.branches {
				br := e.evalParts(key, brParts, pt.text, state)
				w, _ := MeasureScreenText(br.text, e.fontSize)
				if w > bestW {
					bestW = w
					best = br
				}
			}
			writeCombined(&out, best.text)
			phs = appendPlaceholders(phs, best.placeholders...)

		case screenPartSelect:
			var best expandedTemplate
			var bestW float32 = -1
			for _, brParts := range pt.branches {
				br := e.evalParts(key, brParts, pluralVar, state)
				w, _ := MeasureScreenText(br.text, e.fontSize)
				if w > bestW {
					bestW = w
					best = br
				}
			}
			writeCombined(&out, best.text)
			phs = appendPlaceholders(phs, best.placeholders...)
		}
	}

	return expandedTemplate{text: out.String(), placeholders: phs}
}

func (e *templateExpander) expandKeyRef(target string, state *templateExpandState) (expandedTemplate, bool) {
	if len(state.refStack) >= maxTemplateRefDepth ||
		state.refExpansions >= maxTemplateRefExpansions ||
		state.totalBytes >= maxTemplateOutputBytes ||
		slices.Contains(state.refStack, target) {
		return expandedTemplate{}, false
	}
	if v, ok := e.textMap[target]; ok {
		state.refExpansions++
		state.refStack = append(state.refStack, target)
		exp := e.expandWithState(target, v, state)
		state.refStack = state.refStack[:len(state.refStack)-1]
		return exp, true
	}
	if pf, ok := e.pluralMap[target]; ok {
		state.refExpansions++
		state.refStack = append(state.refStack, target)
		exp := e.expandPluralFormsWithState(target, pf, state)
		state.refStack = state.refStack[:len(state.refStack)-1]
		return exp, true
	}
	return expandedTemplate{}, false
}

// --- Pass 2: linear O(n) lenient fallback when strict parsing fails ---

// expandLenient mirrors pkg/l10n's interpolateLocale fallback for strings that
// are not valid full message templates (for example unmatched braces, empty {},
// non-template prose like "{A or B}", or malformed plural/select blocks). It runs
// in a single linear pass with zero recursion or backtracking, and preserves
// malformed plural/select blocks verbatim without extracting branch bodies as
// bogus placeholders.
func (e *templateExpander) expandLenient(key, src string, state *templateExpandState) expandedTemplate {
	var out strings.Builder
	var phs []expandedPlaceholder

	for pos := 0; pos < len(src); {
		switch src[pos] {
		case '{':
			if pos+1 < len(src) && src[pos+1] == '{' {
				writeLeaf(&out, state, "{")
				pos += 2
				continue
			}
			if name, nextPos, ok := parseSimplePlaceholder(src, pos); ok {
				val, isDef := e.resolveSample(key, name)
				writeLeaf(&out, state, val)
				phs = appendPlaceholders(phs, expandedPlaceholder{
					name:      name,
					value:     val,
					isDefault: isDef,
				})
				pos = nextPos
				continue
			}
			if endPos, ok := skipMalformedBlock(src, pos); ok {
				writeLeaf(&out, state, src[pos:endPos])
				pos = endPos
				continue
			}
			writeLeaf(&out, state, "{")
			pos++

		case '}':
			if pos+1 < len(src) && src[pos+1] == '}' {
				writeLeaf(&out, state, "}")
				pos += 2
				continue
			}
			writeLeaf(&out, state, "}")
			pos++

		default:
			if src[pos] < utf8.RuneSelf {
				writeLeaf(&out, state, src[pos:pos+1])
				pos++
			} else {
				_, size := utf8.DecodeRuneInString(src[pos:])
				writeLeaf(&out, state, src[pos:pos+size])
				pos += size
			}
		}
	}

	return expandedTemplate{text: out.String(), placeholders: phs}
}

// parseSimplePlaceholder matches a plain {name} or styled {name, style[, option]}
// placeholder starting at openPos.
func parseSimplePlaceholder(src string, openPos int) (string, int, bool) {
	pos := openPos + 1
	if pos >= len(src) || src[pos] == '}' || src[pos] == '{' || src[pos] == '@' {
		return "", openPos, false
	}
	pos = skipTemplateSpace(src, pos)
	if pos >= len(src) || src[pos] == '}' {
		return "", openPos, false
	}
	name, pos := readTemplateToken(src, pos)
	if name == "" || strings.HasPrefix(name, "@") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", openPos, false
	}
	pos = skipTemplateSpace(src, pos)
	if pos >= len(src) {
		return "", openPos, false
	}
	if src[pos] == '}' {
		return name, pos + 1, true
	}
	if src[pos] != ',' {
		return "", openPos, false
	}
	pos = skipTemplateSpace(src, pos+1)
	if pos >= len(src) {
		return "", openPos, false
	}
	style, pos := readTemplateToken(src, pos)
	switch style {
	case "number", "integer", "percent", "compact", "list", "duration":
	default:
		return "", openPos, false
	}
	pos = skipTemplateSpace(src, pos)
	if pos >= len(src) {
		return "", openPos, false
	}
	if src[pos] == '}' {
		return name, pos + 1, true
	}
	if src[pos] != ',' {
		return "", openPos, false
	}
	pos++
	optStart := pos
	for pos < len(src) {
		ch := src[pos]
		if ch == '}' {
			opt := strings.TrimSpace(src[optStart:pos])
			if !isValidPlaceholderStyleOption(style, opt) {
				return "", openPos, false
			}
			return name, pos + 1, true
		}
		if ch == ',' || ch == '{' || ch == '\n' || ch == '\r' {
			return "", openPos, false
		}
		_, size := utf8.DecodeRuneInString(src[pos:])
		pos += size
	}
	return "", openPos, false
}

// skipMalformedBlock detects a malformed "{name, plural, ..." or "{name, select, ..."
// header at openPos and advances linearly past its balanced brace block (or to EOF
// if unclosed) so branch bodies like "{Hello}" are not misread as placeholders.
func skipMalformedBlock(src string, openPos int) (int, bool) {
	pos := skipTemplateSpace(src, openPos+1)
	if pos >= len(src) {
		return openPos, false
	}
	name, pos := readTemplateToken(src, pos)
	if name == "" || strings.HasPrefix(name, "@") {
		return openPos, false
	}
	pos = skipTemplateSpace(src, pos)
	if pos >= len(src) || src[pos] != ',' {
		return openPos, false
	}
	pos = skipTemplateSpace(src, pos+1)
	if pos >= len(src) {
		return openPos, false
	}
	style, pos := readTemplateToken(src, pos)
	if style != "plural" && style != "select" {
		return openPos, false
	}
	pos = skipTemplateSpace(src, pos)
	if pos >= len(src) || src[pos] != ',' {
		return openPos, false
	}

	depth := 1
	for pos < len(src) && depth > 0 {
		switch src[pos] {
		case '{':
			depth++
			pos++
		case '}':
			depth--
			pos++
		default:
			if src[pos] < utf8.RuneSelf {
				pos++
			} else {
				_, size := utf8.DecodeRuneInString(src[pos:])
				pos += size
			}
		}
	}
	return pos, true
}

// --- Helpers matching pkg/l10n validation rules ---

func isValidPlaceholderStyleOption(style, opt string) bool {
	if opt == "" {
		return false
	}
	switch style {
	case "number", "percent", "compact":
		tokens := strings.Fields(opt)
		if len(tokens) == 0 {
			return false
		}
		hasDecimals := false
		latin := false
		for _, tok := range tokens {
			if tok == "latin" {
				if latin {
					return false
				}
				latin = true
				continue
			}
			if !isValidDecimalCount(tok) || hasDecimals {
				return false
			}
			hasDecimals = true
		}
		return hasDecimals || latin

	case "integer", "duration":
		return opt == "latin"

	case "list":
		return opt == "and" || opt == "or"

	default:
		return false
	}
}

func isValidDecimalCount(tok string) bool {
	if !isASCIIUnsignedDigits(tok) {
		return false
	}
	n, err := strconv.Atoi(tok)
	return err == nil && n >= 0 && n <= 15
}

func parseNonNegativeInt64(s string) (int64, bool) {
	if !isASCIIUnsignedDigits(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func writeLeaf(out *strings.Builder, state *templateExpandState, s string) {
	if s == "" || state.totalBytes >= maxTemplateOutputBytes {
		return
	}
	rem := maxTemplateOutputBytes - state.totalBytes
	if outRem := maxTemplateOutputBytes - out.Len(); outRem < rem {
		rem = outRem
	}
	if rem <= 0 {
		return
	}
	if len(s) > rem {
		s = truncateUTF8Bytes(s, rem)
	}
	out.WriteString(s)
	state.totalBytes += len(s)
}

func writeCombined(out *strings.Builder, s string) {
	if s == "" || out.Len() >= maxTemplateOutputBytes {
		return
	}
	rem := maxTemplateOutputBytes - out.Len()
	if len(s) > rem {
		s = truncateUTF8Bytes(s, rem)
	}
	out.WriteString(s)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	// Walk back at most utf8.UTFMax bytes to avoid splitting a multi-byte UTF-8 rune.
	i := maxBytes
	for i > 0 && maxBytes-i < utf8.UTFMax && !utf8.RuneStart(s[i]) {
		i--
	}
	if i > 0 && !utf8.RuneStart(s[i]) {
		return s[:maxBytes]
	}
	return s[:i]
}

func skipTemplateSpace(src string, pos int) int {
	for pos < len(src) {
		switch src[pos] {
		case ' ', '\t', '\n', '\r':
			pos++
		default:
			return pos
		}
	}
	return pos
}

func readTemplateToken(src string, pos int) (string, int) {
	start := pos
	for pos < len(src) {
		ch := src[pos]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '{' || ch == '}' || ch == ',' {
			break
		}
		if ch < utf8.RuneSelf {
			pos++
		} else {
			_, size := utf8.DecodeRuneInString(src[pos:])
			pos += size
		}
	}
	return src[start:pos], pos
}

func isASCIIUnsignedDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func appendPlaceholders(dst []expandedPlaceholder, src ...expandedPlaceholder) []expandedPlaceholder {
	for _, p := range src {
		dup := false
		for _, existing := range dst {
			if existing.name == p.name && existing.value == p.value && existing.isDefault == p.isDefault {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, p)
		}
	}
	return dst
}

func formatExpandedPlaceholders(phs []expandedPlaceholder) string {
	var b strings.Builder
	if len(phs) == 1 {
		b.WriteString("placeholder ")
	} else {
		b.WriteString("placeholders ")
	}
	for i, p := range phs {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "{%s}=%q", p.name, p.value)
		if p.isDefault {
			b.WriteString(" (default)")
		}
	}
	return b.String()
}
