package text

// WritingMode controls the primary flow direction of laid-out text.
type WritingMode uint8

const (
	// WritingHorizontal lays out text in horizontal lines stacked top-to-bottom.
	// This is the zero value.
	WritingHorizontal WritingMode = iota
	// WritingVerticalRL lays out text in vertical columns flowing top-to-bottom,
	// with successive columns progressing right-to-left (traditional CJK vertical layout).
	WritingVerticalRL
)

// String returns the canonical snake_case name of m ("horizontal" or "vertical_rl").
func (m WritingMode) String() string {
	switch m {
	case WritingVerticalRL:
		return "vertical_rl"
	default:
		return "horizontal"
	}
}

// ParseWritingMode parses a canonical writing mode name (""/"horizontal" or "vertical_rl").
func ParseWritingMode(s string) (WritingMode, bool) {
	switch s {
	case "", "horizontal":
		return WritingHorizontal, true
	case "vertical_rl":
		return WritingVerticalRL, true
	default:
		return WritingHorizontal, false
	}
}

// verticalPresentationForm maps common CJK horizontal brackets and punctuation
// to their Unicode Vertical Forms (U+FE10-U+FE19, U+FE30-U+FE44). When a font
// contains the returned glyph, vertical layout renders it upright in place of
// rotating the horizontal glyph.
func verticalPresentationForm(r rune) (rune, bool) {
	switch r {
	case '「':
		return '﹁', true // U+FE41
	case '」':
		return '﹂', true // U+FE42
	case '『':
		return '﹃', true // U+FE43
	case '』':
		return '﹄', true // U+FE44
	case '（':
		return '︵', true // U+FE35
	case '）':
		return '︶', true // U+FE36
	case '【':
		return '︻', true // U+FE3B
	case '】':
		return '︼', true // U+FE3C
	case '《':
		return '︽', true // U+FE3D
	case '》':
		return '︾', true // U+FE3E
	case '〈':
		return '︿', true // U+FE3F
	case '〉':
		return '﹀', true // U+FE40
	case '〔':
		return '︹', true // U+FE39
	case '〕':
		return '︺', true // U+FE3A
	case '｛':
		return '︷', true // U+FE37
	case '｝':
		return '︸', true // U+FE38
	case '…':
		return '︙', true // U+FE19
	case '—':
		return '︱', true // U+FE31
	case '–':
		return '︲', true // U+FE32
	case '。':
		return '︒', true // U+FE12
	case '、':
		return '︑', true // U+FE11
	default:
		return 0, false
	}
}

// shouldRotateInVertical reports whether r should be rotated 90 degrees
// clockwise in WritingVerticalRL when no upright vertical presentation form
// is used.
func shouldRotateInVertical(r rune) bool {
	switch r {
	case '「', '」', '『', '』', '（', '）', '【', '】',
		'《', '》', '〈', '〉', '〔', '〕', '｛', '｝',
		'ー', '—', '–', '―', '…', '‥', '～', '〜',
		'(', ')', '[', ']', '{', '}', '-', '~', '=':
		return true
	default:
		return false
	}
}

// verticalColumnX returns the left X coordinate of column colIdx (0 = rightmost)
// out of numCols columns of width colW separated by colSpacing, placed inside
// [x, x+maxWidth] when maxWidth > 0 or [x, x+totalW] otherwise.
func verticalColumnX(x float32, colIdx, numCols int, colW, colSpacing, maxWidth float32) float32 {
	colStep := colW + colSpacing
	if maxWidth > 0 {
		return x + maxWidth - float32(colIdx+1)*colW - float32(colIdx)*colSpacing
	}
	return x + float32(numCols-1-colIdx)*colStep
}

// verticalTotalWidth returns the horizontal span of numCols columns of width
// colW separated by colSpacing.
func verticalTotalWidth(numCols int, colW, colSpacing float32) float32 {
	if numCols <= 0 {
		return 0
	}
	return float32(numCols)*colW + float32(numCols-1)*colSpacing
}
