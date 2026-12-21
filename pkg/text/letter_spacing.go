package text

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

// cursiveScripts are the scripts whose letters join their neighbors. Letter spacing leaves the gap between two of their letters alone so a word stays connected, as CSS Text 3 recommends for cursive scripts.
var cursiveScripts = []*unicode.RangeTable{
	unicode.Arabic,
	unicode.Syriac,
	unicode.Nko,
	unicode.Mongolian,
	unicode.Mandaic,
	unicode.Manichaean,
	unicode.Psalter_Pahlavi,
	unicode.Phags_Pa,
	unicode.Adlam,
	unicode.Hanifi_Rohingya,
	unicode.Sogdian,
	unicode.Old_Uyghur,
}

// isCursiveLetterCluster reports whether cl starts with a letter of a cursive script.
func isCursiveLetterCluster(cl string) bool {
	r, _ := utf8.DecodeRuneInString(cl)
	return unicode.IsLetter(r) && unicode.In(r, cursiveScripts...)
}

// letterSpacingJoins reports whether letter spacing leaves the gap between adjacent clusters a and b alone: one of them is a tab, which advances to a tab stop instead, or both are cursive letters.
func letterSpacingJoins(a, b string) bool {
	if a == "\t" || b == "\t" {
		return true
	}
	return isCursiveLetterCluster(a) && isCursiveLetterCluster(b)
}

// LetterSpacingGaps returns how many gaps between adjacent grapheme clusters of one horizontal line PlatformStyle.LetterSpacing widens: every adjacent pair except one touching a tab and one between two letters of a cursive script such as Arabic, which stay joined. A custom measurer adds LetterSpacing times this count to a line's width to match DrawPlatform.
func LetterSpacingGaps(line string) int {
	gaps := 0
	prev := ""
	for i, cl := range GraphemeClusters(line) {
		if i > 0 && !letterSpacingJoins(prev, cl) {
			gaps++
		}
		prev = cl
	}
	return gaps
}

// spacedUnit is a piece of a tab-free run that letter spacing draws on its own: one grapheme cluster, or a stretch of joined cursive letters, with the bidi level of its first character.
type spacedUnit struct {
	text  string
	level uint8
}

// splitSpacedUnits splits a tab-free run into spaced units in logical order. With withLevels it resolves each unit's bidi level against baseDir and reports whether any level is right-to-left or embedded (mixed); measuring needs neither.
func splitSpacedUnits(run string, baseDir l10n.Direction, withLevels bool) (units []spacedUnit, mixed bool) {
	var levels []uint8
	if withLevels {
		levels = l10n.BidiLevels(run, baseDir)
		for _, lvl := range levels {
			if lvl != 0 {
				mixed = true
				break
			}
		}
	}
	runePos := 0
	var b strings.Builder
	prev := ""
	for i, cl := range GraphemeClusters(run) {
		if i > 0 && !letterSpacingJoins(prev, cl) {
			units[len(units)-1].text = b.String()
			b.Reset()
		}
		if b.Len() == 0 {
			var lvl uint8
			if runePos < len(levels) {
				lvl = levels[runePos]
			}
			units = append(units, spacedUnit{level: lvl})
		}
		b.WriteString(cl)
		prev = cl
		runePos += utf8.RuneCountInString(cl)
	}
	if len(units) > 0 {
		units[len(units)-1].text = b.String()
	}
	return units, mixed
}

// measureSpacedRun returns the advance of a tab-free run drawn with letterSpacing points added between its spaced units; with no spacing it is the platform's measurement of the whole run.
func measureSpacedRun(d *core.Drawing, run string, font core.Font, letterSpacing float32) float32 {
	if letterSpacing == 0 || run == "" {
		return d.MeasureText(run, font)
	}
	units, _ := splitSpacedUnits(run, l10n.DirLTR, false)
	var w float32
	for _, u := range units {
		w += d.MeasureText(u.text, font)
	}
	return w + letterSpacing*float32(len(units)-1)
}

// appendSpacedSegments appends the segments that draw a tab-free run starting x0 points from the line's left edge, and returns the pen position after it. With letter spacing each spaced unit becomes its own segment in visual order, marked with its bidi direction when the run is not plain left-to-right so the platform shapes and mirrors it as part of that run.
func appendSpacedSegments(segs []platformDrawSegment, d *core.Drawing, run string, font core.Font, baseDir l10n.Direction, letterSpacing, x0 float32) ([]platformDrawSegment, float32) {
	if run == "" {
		return segs, x0
	}
	if letterSpacing == 0 {
		return append(segs, platformDrawSegment{text: run, x: x0}), x0 + d.MeasureText(run, font)
	}
	units, mixed := splitSpacedUnits(run, baseDir, true)
	levels := make([]uint8, len(units))
	for i, u := range units {
		levels[i] = u.level
	}
	pen := x0
	for p, idx := range l10n.ReorderLevels(levels) {
		if p > 0 {
			pen += letterSpacing
		}
		u := units[idx]
		text := u.text
		if mixed {
			if u.level%2 == 1 {
				text = rightToLeftMark + text + rightToLeftMark
			} else {
				text = leftToRightMark + text + leftToRightMark
			}
		}
		segs = append(segs, platformDrawSegment{text: text, x: pen})
		pen += d.MeasureText(u.text, font)
	}
	return segs, pen
}
