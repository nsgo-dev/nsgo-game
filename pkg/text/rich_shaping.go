package text

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

// Platform rich text hands the platform whole runs to shape: on each wrapped line, the grapheme clusters that share a font and a bidirectional level, in logical order. The platform joins Arabic letters, forms Devanagari and Thai syllables and draws emoji sequences inside a run, and its direction marks keep a run's direction whatever the platform takes the paragraph's to be. Positions inside a run come from measuring its logical prefixes, so effects, the typewriter and link hit testing still have one placement per cluster.

const (
	leftToRightMark = "\u200E"
	rightToLeftMark = "\u200F"
	zeroWidthJoiner = "\u200D"
)

// platformRun is one stretch of a laid-out platform line that the platform shapes as a whole.
type platformRun struct {
	// x is the run's left edge relative to the layout's origin, and baselineY its line's baseline.
	x, baselineY float32
	width        float32
	font         core.Font
	// rtl is true at an odd bidirectional level: the logical start of the run is its right edge.
	rtl bool
	// marked wraps the drawn text in direction marks, on lines that mix directions.
	marked   bool
	clusters []platformCluster
}

// platformCluster is one grapheme cluster of a platformRun, in logical order.
type platformCluster struct {
	text       string
	index      int
	runeStart  int
	runeEnd    int
	linkIndex  int
	isEllipsis bool
	style      RichStyle
	// start and end are the advances of the run's logical prefixes before and through this cluster.
	start, end float32
	// placement is the cluster's index in RichLayout.Placements, or -1 for white space, which has none.
	placement int
}

// platformItem is one visual piece of a platform line: a run of glyph clusters or a single inline icon.
type platformItem struct {
	run   *platformRun
	icon  *indexedRichToken
	level uint8
	width float32
}

// shapePlatformLine splits one wrapped line, in logical order, into runs and inline icons, measures them and returns them in visual order from left to right. base is the paragraph's resolved base direction.
func shapePlatformLine(d *core.Drawing, line []indexedRichToken, base l10n.Direction, baseFont core.Font, baseScale float32, iconAdvance func(RichToken) (float32, bool)) []platformItem {
	if len(line) == 0 {
		return nil
	}
	logical := string(richRunes(line))
	levels := l10n.BidiLevels(logical, base)
	mixed := false
	for _, lvl := range levels {
		if lvl != 0 {
			mixed = true
			break
		}
	}

	var items []platformItem
	var cur *platformRun
	var curLevel uint8
	var buf strings.Builder
	pos := 0 // token offset of the cluster in line, which is its rune offset in logical
	for _, cl := range groupRichClusters(line) {
		lvl := levels[pos]
		pos += len(cl)
		tok := cl[0].token
		if tok.Kind == TokenIcon {
			cur = nil
			adv, ok := iconAdvance(tok)
			if !ok {
				continue
			}
			icon := cl[0]
			items = append(items, platformItem{icon: &icon, level: lvl, width: adv})
			continue
		}
		pf := resolveRichPlatformFont(baseFont, tok.Style, baseScale)
		if cur == nil || lvl != curLevel || !pf.Equal(cur.font) {
			cur = &platformRun{font: pf, rtl: lvl%2 == 1, marked: mixed}
			curLevel = lvl
			items = append(items, platformItem{run: cur, level: lvl})
		}
		buf.Reset()
		for _, it := range cl {
			buf.WriteRune(it.token.Rune)
		}
		runeStart := cl[0].runeStart
		runeEnd := runeStart
		if runeStart >= 0 {
			runeEnd = runeStart + len(cl)
		}
		cur.clusters = append(cur.clusters, platformCluster{
			text:       buf.String(),
			index:      cl[0].index,
			runeStart:  runeStart,
			runeEnd:    runeEnd,
			linkIndex:  cl[0].linkIndex,
			isEllipsis: cl[0].isEllipsis,
			style:      tok.Style,
			placement:  -1,
		})
	}

	for i := range items {
		if r := items[i].run; r != nil {
			measurePlatformRun(d, r)
			items[i].width = r.width
		}
	}
	levelsOfItems := make([]uint8, len(items))
	for i, it := range items {
		levelsOfItems[i] = it.level
	}
	order := l10n.ReorderLevels(levelsOfItems)
	visual := make([]platformItem, len(items))
	for p, i := range order {
		visual[p] = items[i]
	}
	return visual
}

// measurePlatformRun sets each cluster's prefix advances and the run's width by measuring the run's logical prefixes, so the platform's shaping and kerning across clusters count.
func measurePlatformRun(d *core.Drawing, r *platformRun) {
	if len(r.clusters) == 1 {
		w := d.MeasureText(r.clusters[0].text, r.font)
		r.clusters[0].end = w
		r.width = w
		return
	}
	var b strings.Builder
	var prev float32
	for i := range r.clusters {
		b.WriteString(r.clusters[i].text)
		w := d.MeasureText(b.String(), r.font)
		r.clusters[i].start = prev
		r.clusters[i].end = w
		prev = w
	}
	r.width = prev
}

// clusterX returns the left edge of cluster c of r relative to the run's left edge.
func (r *platformRun) clusterX(c platformCluster) float32 {
	if r.rtl {
		return r.width - c.end
	}
	return c.start
}

// spanText returns the text drawn for clusters [a, b) of r: their logical text, with a zero width joiner on a side where a cluster of r outside the span would join it, so a letter keeps its joined form while its neighbor is drawn apart (another color, an effect, or not yet revealed by a typewriter), and direction marks around it on lines that mix directions.
func (r *platformRun) spanText(a, b int) string {
	var sb strings.Builder
	if r.marked {
		sb.WriteString(r.mark())
	}
	if a > 0 && joinsClusters(r.clusters[a-1].text, r.clusters[a].text) {
		sb.WriteString(zeroWidthJoiner)
	}
	for i := a; i < b; i++ {
		sb.WriteString(r.clusters[i].text)
	}
	if b < len(r.clusters) && joinsClusters(r.clusters[b-1].text, r.clusters[b].text) {
		sb.WriteString(zeroWidthJoiner)
	}
	if r.marked {
		sb.WriteString(r.mark())
	}
	return sb.String()
}

func (r *platformRun) mark() string {
	if r.rtl {
		return rightToLeftMark
	}
	return leftToRightMark
}

// joinsClusters reports whether two clusters that follow each other in logical order join: the first's base letter connects to the letter after it and the second's to the letter before it. Only letters of the scripts whose letters join (Arabic, Syriac, N'Ko, Mongolian, Mandaic and Adlam) do, and not every one of them on both sides: a right-joining letter such as alef or dal never connects to the letter after it, and a non-joining one such as hamza to neither, so a zero width joiner beside them would draw their neighbor in a connected form it does not have.
func joinsClusters(before, after string) bool {
	b, _ := utf8.DecodeRuneInString(before)
	a, _ := utf8.DecodeRuneInString(after)
	return joiningLetter(b) && !unicode.Is(rightJoiningLetters, b) && joiningLetter(a)
}

// joiningLetter reports whether r is a letter of a joining script that connects to the letter before it, which every one does except the non-joining ones.
func joiningLetter(r rune) bool {
	return unicode.IsLetter(r) && unicode.In(r, unicode.Arabic, unicode.Syriac, unicode.Nko, unicode.Mongolian, unicode.Mandaic, unicode.Adlam) && !unicode.Is(nonJoiningLetters, r)
}

// rightJoiningLetters are the letters of the joining scripts with Unicode joining type R (ArabicShaping.txt, Unicode 17), which connect to the letter before them but never to the one after.
var rightJoiningLetters = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x0622, Hi: 0x0625, Stride: 1},
		{Lo: 0x0627, Hi: 0x0629, Stride: 2},
		{Lo: 0x062F, Hi: 0x0632, Stride: 1},
		{Lo: 0x0648, Hi: 0x0648, Stride: 1},
		{Lo: 0x0671, Hi: 0x0673, Stride: 1},
		{Lo: 0x0675, Hi: 0x0677, Stride: 1},
		{Lo: 0x0688, Hi: 0x0699, Stride: 1},
		{Lo: 0x06C0, Hi: 0x06C0, Stride: 1},
		{Lo: 0x06C3, Hi: 0x06CB, Stride: 1},
		{Lo: 0x06CD, Hi: 0x06CF, Stride: 2},
		{Lo: 0x06D2, Hi: 0x06D3, Stride: 1},
		{Lo: 0x06D5, Hi: 0x06D5, Stride: 1},
		{Lo: 0x06EE, Hi: 0x06EF, Stride: 1},
		{Lo: 0x0710, Hi: 0x0710, Stride: 1},
		{Lo: 0x0715, Hi: 0x0719, Stride: 1},
		{Lo: 0x071E, Hi: 0x071E, Stride: 1},
		{Lo: 0x0728, Hi: 0x072C, Stride: 2},
		{Lo: 0x072F, Hi: 0x072F, Stride: 1},
		{Lo: 0x074D, Hi: 0x074D, Stride: 1},
		{Lo: 0x0759, Hi: 0x075B, Stride: 1},
		{Lo: 0x076B, Hi: 0x076C, Stride: 1},
		{Lo: 0x0771, Hi: 0x0771, Stride: 1},
		{Lo: 0x0773, Hi: 0x0774, Stride: 1},
		{Lo: 0x0778, Hi: 0x0779, Stride: 1},
		{Lo: 0x0840, Hi: 0x0840, Stride: 1},
		{Lo: 0x0846, Hi: 0x0847, Stride: 1},
		{Lo: 0x0849, Hi: 0x0849, Stride: 1},
		{Lo: 0x0854, Hi: 0x0854, Stride: 1},
		{Lo: 0x0856, Hi: 0x0858, Stride: 1},
		{Lo: 0x0867, Hi: 0x0867, Stride: 1},
		{Lo: 0x0869, Hi: 0x086A, Stride: 1},
		{Lo: 0x0870, Hi: 0x0882, Stride: 1},
		{Lo: 0x088E, Hi: 0x088E, Stride: 1},
		{Lo: 0x08AA, Hi: 0x08AC, Stride: 1},
		{Lo: 0x08AE, Hi: 0x08AE, Stride: 1},
		{Lo: 0x08B1, Hi: 0x08B2, Stride: 1},
		{Lo: 0x08B9, Hi: 0x08B9, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x10EC2, Hi: 0x10EC2, Stride: 1},
	},
}

// nonJoiningLetters are the letters of the joining scripts that connect to neither neighbor: joining type U in ArabicShaping.txt (Unicode 17), the small letters it leaves out, which default to U, and Adlam's nasalization mark, which is transparent.
var nonJoiningLetters = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x0621, Hi: 0x0621, Stride: 1},
		{Lo: 0x0674, Hi: 0x0674, Stride: 1},
		{Lo: 0x06E5, Hi: 0x06E6, Stride: 1},
		{Lo: 0x07F4, Hi: 0x07F5, Stride: 1},
		{Lo: 0x0861, Hi: 0x0866, Stride: 5},
		{Lo: 0x08AD, Hi: 0x08AD, Stride: 1},
		{Lo: 0x08C9, Hi: 0x08C9, Stride: 1},
		{Lo: 0x1880, Hi: 0x1884, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x10EC5, Hi: 0x10EC5, Stride: 1},
		{Lo: 0x1E94B, Hi: 0x1E94B, Stride: 1},
	},
}
