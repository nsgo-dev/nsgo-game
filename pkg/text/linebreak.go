package text

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/segmenter"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

// Wrap controls how text breaks into lines when MaxWidth > 0.
type Wrap uint8

const (
	// WrapDefault uses WrapWordSmart in pkg/text layouts when MaxWidth > 0, and
	// preserves single-line behavior on gameui Label and Button widgets unless a
	// wrapping mode is explicitly selected.
	WrapDefault Wrap = iota
	// WrapNone disables automatic line wrapping even when MaxWidth > 0; only explicit
	// line breaks split lines, and Overrun applies to lines exceeding MaxWidth.
	WrapNone
	// WrapWord wraps at Unicode UAX #14 line break opportunities (with CJK kinsoku
	// and Southeast Asian syllable breaking) without splitting oversized words.
	WrapWord
	// WrapWordSmart wraps at Unicode UAX #14 line break opportunities and falls back
	// to extended grapheme cluster breaking when a single unbreakable segment exceeds MaxWidth.
	WrapWordSmart
	// WrapArbitrary allows breaking at any extended grapheme cluster boundary to fit MaxWidth.
	WrapArbitrary
)

// String returns the canonical snake_case name of w ("none", "word", "word_smart", or "arbitrary").
func (w Wrap) String() string {
	switch w {
	case WrapNone:
		return "none"
	case WrapWord:
		return "word"
	case WrapWordSmart:
		return "word_smart"
	case WrapArbitrary:
		return "arbitrary"
	default:
		return "none"
	}
}

// ParseWrap parses a canonical wrap mode name (""/"none", "word", "word_smart", or "arbitrary").
func ParseWrap(s string) (Wrap, bool) {
	switch s {
	case "":
		return WrapDefault, true
	case "none":
		return WrapNone, true
	case "word":
		return WrapWord, true
	case "word_smart":
		return WrapWordSmart, true
	case "arbitrary":
		return WrapArbitrary, true
	default:
		return WrapDefault, false
	}
}

// LineBreakStyle controls CJK prohibited-character (kinsoku) strictness during UAX #14 line breaking.
type LineBreakStyle uint8

const (
	// LineBreakStrict follows Unicode UAX #14 default rules (CJ resolved to NS):
	// closing punctuation, Japanese small kana (っ, ゃ, ゅ, ょ, ...), prolonged sound mark (ー),
	// and iteration marks cannot start a line, and opening brackets cannot end a line.
	LineBreakStrict LineBreakStyle = iota
	// LineBreakNormal relaxes conditional Japanese starters (small kana and prolonged sound mark ー)
	// so breaks may occur before them, while still prohibiting closing punctuation at line start
	// and opening brackets at line end.
	LineBreakNormal
)

// LineLayoutOptions configures LayoutLines.
type LineLayoutOptions struct {
	// MaxWidth is the maximum line width in points; <= 0 disables width-based wrapping and clipping.
	MaxWidth float32
	// Wrap selects the line wrapping strategy when MaxWidth > 0 (WrapDefault resolves to WrapWordSmart).
	Wrap Wrap
	// LineBreak selects CJK kinsoku strictness (LineBreakStrict or LineBreakNormal).
	LineBreak LineBreakStyle
	// Overrun controls how text exceeding MaxWidth or MaxLines is truncated.
	Overrun Overrun
	// MaxLines caps the number of output lines when > 0.
	MaxLines int
	// Ellipsis overrides the ellipsis string appended for OverrunEllipsis and OverrunWordEllipsis.
	// Empty defaults to "…".
	Ellipsis string
}

// LineLayout is the result of LayoutLines.
type LineLayout struct {
	// Lines are the laid-out logical lines after wrapping, MaxLines capping, and Overrun handling.
	Lines []string
	// MaxLineWidth is the widest measured line width in Lines, in points.
	MaxLineWidth float32
	// Truncated reports whether Overrun cut any text (by clip or ellipsis).
	Truncated bool
	// Overflow reports whether the input text exceeded MaxWidth or MaxLines before overrun handling.
	Overflow bool

	// lineDirs holds the UAX #9 P2/P3 base direction of the paragraph each line in Lines came from.
	lineDirs []l10n.Direction
	// lineSoftBreak reports whether line i ended with a soft wrap break (eligible for AlignJustify).
	lineSoftBreak []bool
}

func (l LineLayout) lineDir(i int) l10n.Direction {
	if i >= 0 && i < len(l.lineDirs) {
		return l.lineDirs[i]
	}
	return l10n.DirLTR
}

func (l LineLayout) lineCanJustify(i int) bool {
	if i >= 0 && i < len(l.lineSoftBreak) {
		return l.lineSoftBreak[i]
	}
	return false
}

// runeSegment is a [start, end) rune range in a paragraph representing one atomic break unit.
type runeSegment struct {
	start     int
	end       int
	mandatory bool
}

// LineBreakOpportunities returns the UTF-8 byte offsets in s where Unicode UAX #14
// (with CJK kinsoku per style and Southeast Asian syllable breaking) allows a line
// break, excluding offset 0 and including len(s) for non-empty input.
func LineBreakOpportunities(s string, style LineBreakStyle) []int {
	if s == "" {
		return nil
	}
	runes := []rune(s)
	segs := segmentRunes(runes, style)
	byteOffs := make([]int, len(runes)+1)
	off := 0
	for i, r := range runes {
		byteOffs[i] = off
		off += utf8.RuneLen(r)
	}
	byteOffs[len(runes)] = off

	out := make([]int, 0, len(segs))
	for _, seg := range segs {
		if seg.end > 0 {
			out = append(out, byteOffs[seg.end])
		}
	}
	return out
}

// segmentRunes splits runes into UAX #14 breakable segments using
// github.com/go-text/typesetting/segmenter, optionally relaxing CJ starters for
// LineBreakNormal and subdividing Southeast Asian (Thai, Lao, Khmer, Myanmar) SA runs
// along orthographic syllable boundaries.
func segmentRunes(runes []rune, style LineBreakStyle) []runeSegment {
	if len(runes) == 0 {
		return nil
	}
	var seg segmenter.Segmenter
	seg.Init(runes)
	iter := seg.LineIterator()

	var out []runeSegment
	for iter.Next() {
		ln := iter.Line()
		start := ln.Offset
		end := start + len(ln.Text)
		if end <= start {
			continue
		}
		if style == LineBreakNormal {
			out = appendSplitCJ(out, runes, start, end, ln.IsMandatoryBreak)
		} else {
			out = appendSplitSEA(out, runes, start, end, ln.IsMandatoryBreak)
		}
	}
	return out
}

// appendSplitCJ relaxes UAX #14 CJ (conditional Japanese starter) inside [start, end)
// when LineBreakNormal is selected, then applies SEA syllable splitting.
func appendSplitCJ(dst []runeSegment, runes []rune, start, end int, mandatory bool) []runeSegment {
	segStart := start
	for i := start + 1; i < end; i++ {
		if isConditionalJapaneseStarter(runes[i]) && !prohibitsBreakAfter(runes[i-1]) {
			dst = appendSplitSEA(dst, runes, segStart, i, false)
			segStart = i
		}
	}
	return appendSplitSEA(dst, runes, segStart, end, mandatory)
}

func isConditionalJapaneseStarter(r rune) bool {
	switch r {
	case 'ぁ', 'ぃ', 'ぅ', 'ぇ', 'ぉ', 'っ', 'ゃ', 'ゅ', 'ょ', 'ゎ', 'ゕ', 'ゖ',
		'ァ', 'ィ', 'ゥ', 'ェ', 'ォ', 'ッ', 'ャ', 'ュ', 'ョ', 'ヮ', 'ヵ', 'ヶ',
		'ー', '\uFF70',
		'\U0001B132', '\U0001B150', '\U0001B151', '\U0001B152', '\U0001B155',
		'\U0001B164', '\U0001B165', '\U0001B166', '\U0001B167':
		return true
	}
	return (r >= 0x31F0 && r <= 0x31FF) || (r >= 0xFF67 && r <= 0xFF6F)
}

func prohibitsBreakAfter(r rune) bool {
	switch r {
	case '\u00A0', '\u202F', '\u2060', '\uFEFF', '\u2011', '\u200D',
		'(', '[', '{', '「', '『', '（', '［', '｛', '【', '《', '〈', '〔', '〝', '‘', '“':
		return true
	}
	return unicode.Is(unicode.Ps, r) || unicode.Is(unicode.Pi, r)
}

// appendSplitSEA subdivides continuous Thai, Lao, Khmer, and Myanmar SA runs along
// orthographic syllable boundaries so they wrap cleanly without splitting combining marks,
// subscript stacks, or leading vowels away from their base consonants.
func appendSplitSEA(dst []runeSegment, runes []rune, start, end int, mandatory bool) []runeSegment {
	hasSEA := false
	for i := start; i < end; i++ {
		if isSEAScript(runes[i]) {
			hasSEA = true
			break
		}
	}
	if !hasSEA || end-start <= 1 {
		return append(dst, runeSegment{start: start, end: end, mandatory: mandatory})
	}

	// Find break boundaries inside [start, end) at SEA syllable starts.
	cuts := make([]int, 0, 8)
	i := start
	for i < end {
		if !isSEAScript(runes[i]) {
			i++
			continue
		}
		// Consume one SEA orthographic syllable starting at i.
		sylStart := i
		if sylStart > start && !prohibitsBreakAfter(runes[sylStart-1]) && !isSEATrailingAttach(runes[sylStart]) && runes[sylStart] != 0x17D2 && runes[sylStart] != 0x1039 {
			// Only split before a new syllable if the previous rune allows a break after it
			// and the current rune is not a trailing/combining mark or subscript stack joiner.
			cuts = append(cuts, sylStart)
		}
		i = advanceSEASyllable(runes, i, end)
	}

	if len(cuts) == 0 {
		return append(dst, runeSegment{start: start, end: end, mandatory: mandatory})
	}
	prev := start
	for _, cut := range cuts {
		if cut > prev && cut < end {
			dst = append(dst, runeSegment{start: prev, end: cut})
			prev = cut
		}
	}
	return append(dst, runeSegment{start: prev, end: end, mandatory: mandatory})
}

func isSEAScript(r rune) bool {
	return (r >= 0x0E00 && r <= 0x0E7F) || // Thai
		(r >= 0x0E80 && r <= 0x0EFF) || // Lao
		(r >= 0x1000 && r <= 0x109F) || // Myanmar
		(r >= 0x1780 && r <= 0x17FF) // Khmer
}

func isThaiLaoLeadingVowel(r rune) bool {
	return (r >= 0x0E40 && r <= 0x0E44) || (r >= 0x0EC0 && r <= 0x0EC4)
}

func isSEATrailingAttach(r rune) bool {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) {
		return true
	}
	switch r {
	// Thai dependent vowels, signs, repetition, abbreviation, and sentence marks.
	case 0x0E2F, 0x0E30, 0x0E32, 0x0E33, 0x0E45, 0x0E46, 0x0E5A, 0x0E5B:
		return true
	// Lao dependent vowels and repetition/ellipsis marks.
	case 0x0EAF, 0x0EB0, 0x0EB2, 0x0EB3, 0x0EC6:
		return true
	// Khmer signs and punctuation that must not start a line.
	case 0x17D4, 0x17D5, 0x17D6, 0x17D7, 0x17D8, 0x17D9, 0x17DA:
		return true
	// Myanmar punctuation.
	case 0x104A, 0x104B:
		return true
	}
	return false
}

func advanceSEASyllable(runes []rune, i, end int) int {
	if i >= end {
		return end
	}
	// Leading Thai/Lao visual-order vowel attaches to the following base consonant.
	if isThaiLaoLeadingVowel(runes[i]) {
		i++
		if i < end && isSEAScript(runes[i]) {
			i++
		}
	} else {
		i++
	}
	for i < end {
		r := runes[i]
		// Khmer Coeng (U+17D2) and Myanmar Virama (U+1039) bind the following consonant into a stack.
		if (r == 0x17D2 || r == 0x1039) && i+1 < end {
			i += 2
			continue
		}
		if isSEATrailingAttach(r) {
			i++
			continue
		}
		break
	}
	return i
}

// LayoutLines splits s into lines using Unicode UAX #14 line breaking (with CJK
// kinsoku and Southeast Asian syllable breaking), applying Wrap, MaxLines, and
// Overrun against widths returned by measure.
func LayoutLines(s string, opts LineLayoutOptions, measure func(string) float32) LineLayout {
	if s == "" {
		return LineLayout{}
	}
	if !finite32(opts.MaxWidth) || opts.MaxWidth < 0 {
		opts.MaxWidth = 0
	}
	if measure == nil {
		measure = func(string) float32 { return 0 }
	}
	ellipsis := opts.Ellipsis
	if ellipsis == "" {
		ellipsis = "…"
	}

	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	paragraphs := strings.Split(s, "\n")

	effectiveWrap := opts.Wrap
	if effectiveWrap == WrapDefault {
		if opts.MaxWidth > 0 {
			effectiveWrap = WrapWordSmart
		} else {
			effectiveWrap = WrapNone
		}
	}

	var lines []string
	var lineDirs []l10n.Direction
	var lineSoftBreak []bool
	overflow := false

	for _, para := range paragraphs {
		paraDir := l10n.TextDirection(para)
		if para == "" {
			lines = append(lines, "")
			lineDirs = append(lineDirs, paraDir)
			lineSoftBreak = append(lineSoftBreak, false)
			continue
		}
		if opts.MaxWidth <= 0 || effectiveWrap == WrapNone {
			clean := stripSoftHyphens(para)
			if opts.MaxWidth > 0 && measure(clean) > opts.MaxWidth {
				overflow = true
			}
			lines = append(lines, clean)
			lineDirs = append(lineDirs, paraDir)
			lineSoftBreak = append(lineSoftBreak, false)
			continue
		}
		if effectiveWrap == WrapArbitrary {
			wrapped := wrapParagraphArbitrary(para, opts.MaxWidth, measure)
			lines = append(lines, wrapped...)
			for i := range wrapped {
				lineDirs = append(lineDirs, paraDir)
				lineSoftBreak = append(lineSoftBreak, i+1 < len(wrapped))
			}
			continue
		}
		wrapped, wrappedSoft, paraOver := wrapParagraphUAX14(para, opts.MaxWidth, effectiveWrap, opts.LineBreak, measure)
		if paraOver {
			overflow = true
		}
		lines = append(lines, wrapped...)
		lineSoftBreak = append(lineSoftBreak, wrappedSoft...)
		for range wrapped {
			lineDirs = append(lineDirs, paraDir)
		}
	}

	truncated := false
	hadMoreLines := false
	if opts.MaxLines > 0 && len(lines) > opts.MaxLines {
		lines = lines[:opts.MaxLines]
		lineDirs = lineDirs[:opts.MaxLines]
		lineSoftBreak = lineSoftBreak[:opts.MaxLines]
		overflow = true
		hadMoreLines = true
	}

	// Apply Overrun when lines were cut by MaxLines or any line exceeds MaxWidth.
	if opts.Overrun != OverrunNone {
		if hadMoreLines {
			switch opts.Overrun {
			case OverrunClip:
				truncated = true
			case OverrunEllipsis, OverrunWordEllipsis:
				truncated = true
				lastIdx := len(lines) - 1
				lines[lastIdx] = ellipsizeLine(lines[lastIdx], opts.MaxWidth, opts.Overrun, opts.LineBreak, ellipsis, true, measure)
				lineSoftBreak[lastIdx] = false
			}
		}
		if opts.MaxWidth > 0 {
			for i, line := range lines {
				if measure(line) > opts.MaxWidth {
					overflow = true
					truncated = true
					if opts.Overrun == OverrunClip {
						lines[i] = clipLine(line, opts.MaxWidth, measure)
					} else {
						lines[i] = ellipsizeLine(line, opts.MaxWidth, opts.Overrun, opts.LineBreak, ellipsis, false, measure)
					}
					lineSoftBreak[i] = false
				}
			}
		}
	}

	var maxW float32
	for _, line := range lines {
		if w := measure(line); w > maxW {
			maxW = w
		}
	}
	if opts.MaxWidth > 0 && maxW > opts.MaxWidth {
		overflow = true
	}
	return LineLayout{
		Lines:         lines,
		MaxLineWidth:  maxW,
		Truncated:     truncated,
		Overflow:      overflow,
		lineDirs:      lineDirs,
		lineSoftBreak: lineSoftBreak,
	}
}

func wrapParagraphArbitrary(para string, maxWidth float32, measure func(string) float32) []string {
	clean := stripSoftHyphens(para)
	clusters := GraphemeClusters(clean)
	if len(clusters) == 0 {
		return []string{""}
	}
	var lines []string
	var cur strings.Builder
	for _, cl := range clusters {
		if cur.Len() == 0 {
			cur.WriteString(cl)
			continue
		}
		cand := cur.String() + cl
		if measure(cand) <= maxWidth {
			cur.WriteString(cl)
		} else {
			lines = append(lines, trimRightCollapsibleSpace(cur.String()))
			cur.Reset()
			if cl != " " && cl != "\t" {
				cur.WriteString(cl)
			}
		}
	}
	if cur.Len() > 0 || len(lines) == 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

func wrapParagraphUAX14(para string, maxWidth float32, wrap Wrap, style LineBreakStyle, measure func(string) float32) ([]string, []bool, bool) {
	runes := []rune(para)
	segs := segmentRunes(runes, style)
	if len(segs) == 0 {
		return []string{""}, []bool{false}, false
	}

	var lines []string
	var softBreaks []bool
	var curRaw string
	overflow := false
	isFirstLine := true

	flushLine := func(softBreak bool) {
		vis := visibleLine(curRaw, softBreak)
		lines = append(lines, vis)
		softBreaks = append(softBreaks, softBreak)
		curRaw = ""
		isFirstLine = false
	}

	for idx, seg := range segs {
		segStr := string(runes[seg.start:seg.end])
		segIsForcedBreak := seg.mandatory && idx < len(segs)-1
		if segIsForcedBreak {
			segStr = trimTrailingLineBreak(segStr)
		}
		segHasVisible := trimRightCollapsibleSpace(segStr) != ""

		// Pure collapsible whitespace segment (e.g. leading spaces at paragraph start).
		if !segHasVisible {
			if curRaw != "" || isFirstLine {
				curRaw += segStr
			}
			if segIsForcedBreak {
				flushLine(false)
			}
			continue
		}

		// Candidate if we append segStr onto curRaw.
		if curRaw != "" {
			candRaw := curRaw + segStr
			candVis := visibleLine(candRaw, false)
			fits := measure(candVis) <= maxWidth
			// If candRaw ends with a soft hyphen and more segments follow, ensure either
			// breaking after it (with visible '-') fits, or continuing with the next segment fits.
			if fits && endsWithSoftHyphen(trimRightCollapsibleSpace(candRaw)) && idx < len(segs)-1 {
				if measure(visibleLine(candRaw, true)) > maxWidth {
					nextSeg := string(runes[segs[idx+1].start:segs[idx+1].end])
					if segs[idx+1].mandatory && idx+1 < len(segs)-1 {
						nextSeg = trimTrailingLineBreak(nextSeg)
					}
					if measure(visibleLine(candRaw+nextSeg, false)) > maxWidth {
						fits = false
					}
				}
			}
			if fits {
				curRaw = candRaw
				if segIsForcedBreak {
					flushLine(false)
				}
				continue
			}

			// If curRaw was only leading spaces on the first line, drop them instead of emitting a blank line.
			if trimRightCollapsibleSpace(curRaw) == "" {
				curRaw = ""
			} else {
				// Before flushing curRaw with a trailing soft hyphen, verify curRaw+"-" fits;
				// it already fit without '-' so emit it cleanly at this break opportunity.
				flushLine(true)
			}
		}

		// Place segStr onto a fresh line.
		segVis := visibleLine(segStr, false)
		segFits := measure(segVis) <= maxWidth
		if segFits && endsWithSoftHyphen(trimRightCollapsibleSpace(segStr)) && idx < len(segs)-1 {
			if measure(visibleLine(segStr, true)) > maxWidth {
				nextSeg := string(runes[segs[idx+1].start:segs[idx+1].end])
				if segs[idx+1].mandatory && idx+1 < len(segs)-1 {
					nextSeg = trimTrailingLineBreak(nextSeg)
				}
				if measure(visibleLine(segStr+nextSeg, false)) > maxWidth {
					segFits = false
				}
			}
		}
		if segFits {
			curRaw = segStr
		} else if wrap == WrapWord {
			// WrapWord never splits an oversized unbreakable word.
			overflow = true
			curRaw = segStr
		} else {
			// WrapWordSmart: fall back to grapheme-cluster splitting for oversized segment.
			trailing := extractTrailingCollapsibleSpace(segStr)
			body := strings.TrimSuffix(segStr, trailing)
			pieces := splitWordByGrapheme(body, maxWidth, measure)
			for i := 0; i < len(pieces)-1; i++ {
				lines = append(lines, pieces[i])
				softBreaks = append(softBreaks, true)
				isFirstLine = false
			}
			curRaw = pieces[len(pieces)-1] + trailing
		}

		if segIsForcedBreak {
			flushLine(false)
		}
	}

	if curRaw != "" || len(lines) == 0 {
		vis := visibleLine(curRaw, false)
		if vis != "" || len(lines) == 0 {
			lines = append(lines, vis)
			softBreaks = append(softBreaks, false)
		}
	}
	if len(softBreaks) > 0 {
		softBreaks[len(softBreaks)-1] = false
	}
	return lines, softBreaks, overflow
}

func splitWordByGrapheme(word string, maxWidth float32, measure func(string) float32) []string {
	clean := stripSoftHyphens(word)
	clusters := GraphemeClusters(clean)
	if len(clusters) == 0 {
		return []string{""}
	}
	var out []string
	var cur strings.Builder
	for _, cl := range clusters {
		if cur.Len() == 0 {
			cur.WriteString(cl)
			continue
		}
		cand := cur.String() + cl
		if measure(cand) <= maxWidth {
			cur.WriteString(cl)
		} else {
			out = append(out, cur.String())
			cur.Reset()
			cur.WriteString(cl)
		}
	}
	out = append(out, cur.String())
	return out
}

func clipLine(line string, maxWidth float32, measure func(string) float32) string {
	if !finite32(maxWidth) || maxWidth <= 0 {
		return ""
	}
	if measure(line) <= maxWidth {
		return line
	}
	clusters := GraphemeClusters(line)
	var cur strings.Builder
	for _, cl := range clusters {
		cand := cur.String() + cl
		if measure(cand) <= maxWidth {
			cur.WriteString(cl)
		} else {
			break
		}
	}
	return trimRightCollapsibleSpace(cur.String())
}

func ellipsizeLine(line string, maxWidth float32, mode Overrun, style LineBreakStyle, ellipsis string, forceEllipsis bool, measure func(string) float32) string {
	if !finite32(maxWidth) || maxWidth <= 0 {
		if forceEllipsis {
			return trimRightCollapsibleSpace(line) + ellipsis
		}
		return line
	}
	trimmed := trimRightCollapsibleSpace(line)
	if !forceEllipsis && measure(trimmed) <= maxWidth {
		return trimmed
	}
	if forceEllipsis && measure(trimmed+ellipsis) <= maxWidth {
		return trimmed + ellipsis
	}
	if measure(ellipsis) > maxWidth {
		return ""
	}

	if mode == OverrunWordEllipsis {
		runes := []rune(trimmed)
		segs := segmentRunes(runes, style)
		for i := len(segs) - 1; i > 0; i-- {
			cut := segs[i].start
			prefix := trimRightCollapsibleSpace(string(runes[:cut]))
			if prefix == "" {
				continue
			}
			if measure(prefix+ellipsis) <= maxWidth {
				return prefix + ellipsis
			}
		}
	}

	// Character/grapheme-cluster ellipsis fallback.
	clusters := GraphemeClusters(trimmed)
	for n := len(clusters); n > 0; n-- {
		prefix := trimRightCollapsibleSpace(strings.Join(clusters[:n], ""))
		if prefix == "" {
			continue
		}
		if measure(prefix+ellipsis) <= maxWidth {
			return prefix + ellipsis
		}
	}
	return ellipsis
}

func stripSoftHyphens(s string) string {
	if !strings.ContainsRune(s, '\u00AD') {
		return s
	}
	return strings.ReplaceAll(s, "\u00AD", "")
}

func endsWithSoftHyphen(s string) bool {
	return strings.HasSuffix(s, "\u00AD")
}

func visibleLine(raw string, softBreak bool) string {
	trimmed := trimRightCollapsibleSpace(raw)
	if softBreak && endsWithSoftHyphen(trimmed) {
		withoutLast := strings.TrimSuffix(trimmed, "\u00AD")
		return stripSoftHyphens(withoutLast) + "-"
	}
	return stripSoftHyphens(trimmed)
}

func trimRightCollapsibleSpace(s string) string {
	return strings.TrimRight(s, " \t")
}

func extractTrailingCollapsibleSpace(s string) string {
	trimmed := trimRightCollapsibleSpace(s)
	return s[len(trimmed):]
}

func trimTrailingLineBreak(s string) string {
	return strings.TrimRight(s, "\r\n\u0085\u2028\u2029")
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func visualOrderLineDir(line string, base l10n.Direction) string {
	if line == "" || (base == l10n.DirLTR && isPureASCII(line)) {
		return line
	}
	return l10n.VisualOrder(line, base)
}

func (f *Font) ellipsisString() string {
	if f != nil {
		if _, ok := f.Glyphs['…']; ok {
			return "…"
		}
	}
	return "..."
}

func (f *Font) lineLayoutOptions(opts Options) LineLayoutOptions {
	return LineLayoutOptions{
		MaxWidth:  opts.MaxWidth,
		Wrap:      opts.Wrap,
		LineBreak: opts.LineBreak,
		Overrun:   opts.Overrun,
		MaxLines:  opts.MaxLines,
		Ellipsis:  f.ellipsisString(),
	}
}
