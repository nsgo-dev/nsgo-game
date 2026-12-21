package text

import (
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

// Bitmap and SDF fonts draw one glyph per character, so an Arabic letter, whose shape depends on the letters it joins, draws joined only when the text is rewritten into the presentation forms Unicode encodes for it before layout. shapeArabicForms does that for one wrapped line, in logical order and before the bidirectional reordering, for the letters whose joined forms the font has; `game assets` bakes those forms into a font whose characters include Arabic letters. Platform text never needs it: the platform shapes whole runs.

// The order of a letter's forms in arabicPresentationForms.
const (
	formIsolated = iota
	formFinal
	formInitial
	formMedial
)

const (
	arabicLam              = 'ل'
	arabicTatweel          = 'ـ'
	zeroWidthNonJoinerRune = '\u200C'
	zeroWidthJoinerRune    = '\u200D'
)

// lamAlefLigature returns the isolated and final presentation forms for an alef
// that a lam right before it ligates with (Arabic Presentation Forms-B).
func lamAlefLigature(r rune) ([2]rune, bool) {
	switch r {
	case 0x0622:
		return [2]rune{0xFEF5, 0xFEF6}, true
	case 0x0623:
		return [2]rune{0xFEF7, 0xFEF8}, true
	case 0x0625:
		return [2]rune{0xFEF9, 0xFEFA}, true
	case 0x0627:
		return [2]rune{0xFEFB, 0xFEFC}, true
	default:
		return [2]rune{}, false
	}
}

const (
	arabicFormMinRune = 0x0621
	arabicFormMaxRune = 0x06D3
)

// arabicPresentationTable maps each letter in [0x0621, 0x06D3] Unicode encodes presentation forms for to its isolated, final, initial and medial forms, 0 where it has none: the <isolated>, <final>, <initial> and <medial> decompositions to a single character in UnicodeData.txt (Unicode 17). Storing this in a static array indexed by (r - 0x0621) avoids map initialization and heap allocations at package startup while making lookups O(1).
var arabicPresentationTable = [arabicFormMaxRune - arabicFormMinRune + 1][4]rune{
	0x0621 - arabicFormMinRune: {0xFE80, 0x0000, 0x0000, 0x0000}, // Hamza
	0x0622 - arabicFormMinRune: {0xFE81, 0xFE82, 0x0000, 0x0000}, // Alef With Madda Above
	0x0623 - arabicFormMinRune: {0xFE83, 0xFE84, 0x0000, 0x0000}, // Alef With Hamza Above
	0x0624 - arabicFormMinRune: {0xFE85, 0xFE86, 0x0000, 0x0000}, // Waw With Hamza Above
	0x0625 - arabicFormMinRune: {0xFE87, 0xFE88, 0x0000, 0x0000}, // Alef With Hamza Below
	0x0626 - arabicFormMinRune: {0xFE89, 0xFE8A, 0xFE8B, 0xFE8C}, // Yeh With Hamza Above
	0x0627 - arabicFormMinRune: {0xFE8D, 0xFE8E, 0x0000, 0x0000}, // Alef
	0x0628 - arabicFormMinRune: {0xFE8F, 0xFE90, 0xFE91, 0xFE92}, // Beh
	0x0629 - arabicFormMinRune: {0xFE93, 0xFE94, 0x0000, 0x0000}, // Teh Marbuta
	0x062A - arabicFormMinRune: {0xFE95, 0xFE96, 0xFE97, 0xFE98}, // Teh
	0x062B - arabicFormMinRune: {0xFE99, 0xFE9A, 0xFE9B, 0xFE9C}, // Theh
	0x062C - arabicFormMinRune: {0xFE9D, 0xFE9E, 0xFE9F, 0xFEA0}, // Jeem
	0x062D - arabicFormMinRune: {0xFEA1, 0xFEA2, 0xFEA3, 0xFEA4}, // Hah
	0x062E - arabicFormMinRune: {0xFEA5, 0xFEA6, 0xFEA7, 0xFEA8}, // Khah
	0x062F - arabicFormMinRune: {0xFEA9, 0xFEAA, 0x0000, 0x0000}, // Dal
	0x0630 - arabicFormMinRune: {0xFEAB, 0xFEAC, 0x0000, 0x0000}, // Thal
	0x0631 - arabicFormMinRune: {0xFEAD, 0xFEAE, 0x0000, 0x0000}, // Reh
	0x0632 - arabicFormMinRune: {0xFEAF, 0xFEB0, 0x0000, 0x0000}, // Zain
	0x0633 - arabicFormMinRune: {0xFEB1, 0xFEB2, 0xFEB3, 0xFEB4}, // Seen
	0x0634 - arabicFormMinRune: {0xFEB5, 0xFEB6, 0xFEB7, 0xFEB8}, // Sheen
	0x0635 - arabicFormMinRune: {0xFEB9, 0xFEBA, 0xFEBB, 0xFEBC}, // Sad
	0x0636 - arabicFormMinRune: {0xFEBD, 0xFEBE, 0xFEBF, 0xFEC0}, // Dad
	0x0637 - arabicFormMinRune: {0xFEC1, 0xFEC2, 0xFEC3, 0xFEC4}, // Tah
	0x0638 - arabicFormMinRune: {0xFEC5, 0xFEC6, 0xFEC7, 0xFEC8}, // Zah
	0x0639 - arabicFormMinRune: {0xFEC9, 0xFECA, 0xFECB, 0xFECC}, // Ain
	0x063A - arabicFormMinRune: {0xFECD, 0xFECE, 0xFECF, 0xFED0}, // Ghain
	0x0641 - arabicFormMinRune: {0xFED1, 0xFED2, 0xFED3, 0xFED4}, // Feh
	0x0642 - arabicFormMinRune: {0xFED5, 0xFED6, 0xFED7, 0xFED8}, // Qaf
	0x0643 - arabicFormMinRune: {0xFED9, 0xFEDA, 0xFEDB, 0xFEDC}, // Kaf
	0x0644 - arabicFormMinRune: {0xFEDD, 0xFEDE, 0xFEDF, 0xFEE0}, // Lam
	0x0645 - arabicFormMinRune: {0xFEE1, 0xFEE2, 0xFEE3, 0xFEE4}, // Meem
	0x0646 - arabicFormMinRune: {0xFEE5, 0xFEE6, 0xFEE7, 0xFEE8}, // Noon
	0x0647 - arabicFormMinRune: {0xFEE9, 0xFEEA, 0xFEEB, 0xFEEC}, // Heh
	0x0648 - arabicFormMinRune: {0xFEED, 0xFEEE, 0x0000, 0x0000}, // Waw
	0x0649 - arabicFormMinRune: {0xFEEF, 0xFEF0, 0xFBE8, 0xFBE9}, // Alef Maksura
	0x064A - arabicFormMinRune: {0xFEF1, 0xFEF2, 0xFEF3, 0xFEF4}, // Yeh
	0x0671 - arabicFormMinRune: {0xFB50, 0xFB51, 0x0000, 0x0000}, // Alef Wasla
	0x0677 - arabicFormMinRune: {0xFBDD, 0x0000, 0x0000, 0x0000}, // U With Hamza Above
	0x0679 - arabicFormMinRune: {0xFB66, 0xFB67, 0xFB68, 0xFB69}, // Tteh
	0x067A - arabicFormMinRune: {0xFB5E, 0xFB5F, 0xFB60, 0xFB61}, // Tteheh
	0x067B - arabicFormMinRune: {0xFB52, 0xFB53, 0xFB54, 0xFB55}, // Beeh
	0x067E - arabicFormMinRune: {0xFB56, 0xFB57, 0xFB58, 0xFB59}, // Peh
	0x067F - arabicFormMinRune: {0xFB62, 0xFB63, 0xFB64, 0xFB65}, // Teheh
	0x0680 - arabicFormMinRune: {0xFB5A, 0xFB5B, 0xFB5C, 0xFB5D}, // Beheh
	0x0683 - arabicFormMinRune: {0xFB76, 0xFB77, 0xFB78, 0xFB79}, // Nyeh
	0x0684 - arabicFormMinRune: {0xFB72, 0xFB73, 0xFB74, 0xFB75}, // Dyeh
	0x0686 - arabicFormMinRune: {0xFB7A, 0xFB7B, 0xFB7C, 0xFB7D}, // Tcheh
	0x0687 - arabicFormMinRune: {0xFB7E, 0xFB7F, 0xFB80, 0xFB81}, // Tcheheh
	0x0688 - arabicFormMinRune: {0xFB88, 0xFB89, 0x0000, 0x0000}, // Ddal
	0x068C - arabicFormMinRune: {0xFB84, 0xFB85, 0x0000, 0x0000}, // Dahal
	0x068D - arabicFormMinRune: {0xFB82, 0xFB83, 0x0000, 0x0000}, // Ddahal
	0x068E - arabicFormMinRune: {0xFB86, 0xFB87, 0x0000, 0x0000}, // Dul
	0x0691 - arabicFormMinRune: {0xFB8C, 0xFB8D, 0x0000, 0x0000}, // Rreh
	0x0698 - arabicFormMinRune: {0xFB8A, 0xFB8B, 0x0000, 0x0000}, // Jeh
	0x06A4 - arabicFormMinRune: {0xFB6A, 0xFB6B, 0xFB6C, 0xFB6D}, // Veh
	0x06A6 - arabicFormMinRune: {0xFB6E, 0xFB6F, 0xFB70, 0xFB71}, // Peheh
	0x06A9 - arabicFormMinRune: {0xFB8E, 0xFB8F, 0xFB90, 0xFB91}, // Keheh
	0x06AD - arabicFormMinRune: {0xFBD3, 0xFBD4, 0xFBD5, 0xFBD6}, // Ng
	0x06AF - arabicFormMinRune: {0xFB92, 0xFB93, 0xFB94, 0xFB95}, // Gaf
	0x06B1 - arabicFormMinRune: {0xFB9A, 0xFB9B, 0xFB9C, 0xFB9D}, // Ngoeh
	0x06B3 - arabicFormMinRune: {0xFB96, 0xFB97, 0xFB98, 0xFB99}, // Gueh
	0x06BA - arabicFormMinRune: {0xFB9E, 0xFB9F, 0x0000, 0x0000}, // Noon Ghunna
	0x06BB - arabicFormMinRune: {0xFBA0, 0xFBA1, 0xFBA2, 0xFBA3}, // Rnoon
	0x06BE - arabicFormMinRune: {0xFBAA, 0xFBAB, 0xFBAC, 0xFBAD}, // Heh Doachashmee
	0x06C0 - arabicFormMinRune: {0xFBA4, 0xFBA5, 0x0000, 0x0000}, // Heh With Yeh Above
	0x06C1 - arabicFormMinRune: {0xFBA6, 0xFBA7, 0xFBA8, 0xFBA9}, // Heh Goal
	0x06C5 - arabicFormMinRune: {0xFBE0, 0xFBE1, 0x0000, 0x0000}, // Kirghiz Oe
	0x06C6 - arabicFormMinRune: {0xFBD9, 0xFBDA, 0x0000, 0x0000}, // Oe
	0x06C7 - arabicFormMinRune: {0xFBD7, 0xFBD8, 0x0000, 0x0000}, // U
	0x06C8 - arabicFormMinRune: {0xFBDB, 0xFBDC, 0x0000, 0x0000}, // Yu
	0x06C9 - arabicFormMinRune: {0xFBE2, 0xFBE3, 0x0000, 0x0000}, // Kirghiz Yu
	0x06CB - arabicFormMinRune: {0xFBDE, 0xFBDF, 0x0000, 0x0000}, // Ve
	0x06CC - arabicFormMinRune: {0xFBFC, 0xFBFD, 0xFBFE, 0xFBFF}, // Farsi Yeh
	0x06D0 - arabicFormMinRune: {0xFBE4, 0xFBE5, 0xFBE6, 0xFBE7}, // E
	0x06D2 - arabicFormMinRune: {0xFBAE, 0xFBAF, 0x0000, 0x0000}, // Yeh Barree
	0x06D3 - arabicFormMinRune: {0xFBB0, 0xFBB1, 0x0000, 0x0000}, // Yeh Barree With Hamza Above
}

func lookupArabicForms(r rune) ([4]rune, bool) {
	if r < arabicFormMinRune || r > arabicFormMaxRune {
		return [4]rune{}, false
	}
	forms := arabicPresentationTable[r-arabicFormMinRune]
	return forms, forms[formIsolated] != 0
}

// ArabicForm is a presentation form that a bitmap or SDF font needs to draw Arabic letters joined.
type ArabicForm struct {
	// Rune is the form's character, in Arabic Presentation Forms-A or -B.
	Rune rune
	// Letters is what the form draws, in logical order: one letter, or a lam and an alef for a lam-alef ligature.
	Letters string
	// JoinsBefore and JoinsAfter report whether the form connects to the letter before Letters and to the one after them, in logical order: a final form joins before, an initial one after, a medial one both and an isolated one neither.
	JoinsBefore, JoinsAfter bool
}

// ArabicPresentationForms returns the presentation forms a bitmap or SDF font needs to draw the Arabic letters in chars joined: each letter's isolated, final, initial and medial forms that Unicode encodes, and the lam-alef ligatures when chars holds lam and the alef. It returns them sorted by Rune, each once, and none when chars has no letter with presentation forms.
func ArabicPresentationForms(chars string) []ArabicForm {
	seen := map[rune]bool{}
	var out []ArabicForm
	add := func(f ArabicForm) {
		if f.Rune != 0 && !seen[f.Rune] {
			seen[f.Rune] = true
			out = append(out, f)
		}
	}
	hasLam := strings.ContainsRune(chars, arabicLam)
	for _, r := range chars {
		forms, ok := lookupArabicForms(r)
		if !ok {
			continue
		}
		letter := string(r)
		add(ArabicForm{Rune: forms[formIsolated], Letters: letter})
		add(ArabicForm{Rune: forms[formFinal], Letters: letter, JoinsBefore: true})
		add(ArabicForm{Rune: forms[formInitial], Letters: letter, JoinsAfter: true})
		add(ArabicForm{Rune: forms[formMedial], Letters: letter, JoinsBefore: true, JoinsAfter: true})
		if lig, ok := lamAlefLigature(r); ok && hasLam {
			pair := string([]rune{arabicLam, r})
			add(ArabicForm{Rune: lig[0], Letters: pair})
			add(ArabicForm{Rune: lig[1], Letters: pair, JoinsBefore: true})
		}
	}
	slices.SortFunc(out, func(a, b ArabicForm) int { return int(a.Rune - b.Rune) })
	return out
}

// hasArabicFormLetters reports whether s holds a letter that has presentation forms.
func hasArabicFormLetters(s string) bool {
	for _, r := range s {
		if _, ok := lookupArabicForms(r); ok {
			return true
		}
	}
	return false
}

// arabicJoin is how a character takes part in joining as shapeArabicForms sees it.
type arabicJoin uint8

const (
	// joinNone breaks joining: a character of another script, a space, a non-joining letter, or a letter whose joined forms the font lacks.
	joinNone arabicJoin = iota
	// joinTransparent is a mark or format character, which joining skips over.
	joinTransparent
	// joinDual connects to the letters on both sides.
	joinDual
	// joinRight connects only to the letter before it.
	joinRight
	// joinCausing is the tatweel or a zero width joiner, which connects to both sides and has no forms of its own.
	joinCausing
)

func (j arabicJoin) joinsNext() bool { return j == joinDual || j == joinCausing }
func (j arabicJoin) joinsPrev() bool { return j == joinDual || j == joinRight || j == joinCausing }

// shapeArabicForms sets out[i] to the character drawn for runes[i], one wrapped line in logical order: an Arabic letter's presentation form for how it joins its neighbors, a lam-alef ligature in place of the lam with 0 for the alef it absorbs, and every other character unchanged. has reports whether the font that draws runes[i] has a glyph for r. A letter whose final, initial or medial forms the font lacks is left as it is and joins neither neighbor, so no letter draws a connection to one that does not connect back; a letter that joins neither keeps its base character when the font lacks its isolated form. out must be as long as runes.
func shapeArabicForms(runes []rune, has func(i int, r rune) bool, out []rune) {
	copy(out, runes)
	joins := make([]arabicJoin, len(runes))
	for i, r := range runes {
		joins[i] = arabicJoinOf(r, func(f rune) bool { return has(i, f) })
	}
	prevLinked := make([]bool, len(runes))
	nextLinked := make([]bool, len(runes))
	last := -1
	for i, j := range joins {
		if j == joinTransparent {
			continue
		}
		if last >= 0 && joins[last].joinsNext() && j.joinsPrev() {
			nextLinked[last] = true
			prevLinked[i] = true
		}
		last = i
	}
	for i, r := range runes {
		if joins[i] != joinDual && joins[i] != joinRight {
			continue
		}
		forms, _ := lookupArabicForms(r)
		if r == arabicLam && i+1 < len(runes) && joins[i+1] == joinRight {
			if lig, ok := lamAlefLigature(runes[i+1]); ok {
				form := lig[0]
				if prevLinked[i] {
					form = lig[1]
				}
				if has(i, form) {
					out[i], out[i+1] = form, 0
					continue
				}
			}
		}
		if out[i] == 0 {
			continue // an alef the lam before it absorbed
		}
		switch {
		case prevLinked[i] && nextLinked[i]:
			out[i] = forms[formMedial]
		case prevLinked[i]:
			out[i] = forms[formFinal]
		case nextLinked[i]:
			out[i] = forms[formInitial]
		case has(i, forms[formIsolated]):
			out[i] = forms[formIsolated]
		}
	}
}

// arabicJoinOf classifies r for shapeArabicForms; has reports whether the font has a glyph for a form of r.
func arabicJoinOf(r rune, has func(rune) bool) arabicJoin {
	switch {
	case r == zeroWidthJoinerRune || r == arabicTatweel:
		return joinCausing
	case r == zeroWidthNonJoinerRune:
		return joinNone
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return joinTransparent
	}
	forms, ok := lookupArabicForms(r)
	if !ok || forms[formFinal] == 0 {
		return joinNone
	}
	for _, f := range forms[formFinal:] {
		if f != 0 && !has(f) {
			return joinNone
		}
	}
	if forms[formInitial] != 0 {
		return joinDual
	}
	return joinRight
}

// shapeArabicLine returns line, one wrapped line in logical order, with its Arabic letters in the presentation forms f has for how they join, as shapeArabicForms describes.
func (f *Font) shapeArabicLine(line string) string {
	if f == nil || !hasArabicFormLetters(line) {
		return line
	}
	runes := []rune(line)
	out := make([]rune, len(runes))
	shapeArabicForms(runes, func(_ int, r rune) bool {
		_, ok := f.Glyphs[r]
		return ok
	}, out)
	var b strings.Builder
	b.Grow(len(line))
	for _, r := range out {
		if r != 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// measureLogicalLine measures line, one line in logical order, as it draws: with its Arabic letters joined.
func (f *Font) measureLogicalLine(line string, scale float32) float32 {
	return f.measureLogicalLineTabs(line, scale, tabConfig{})
}

func (f *Font) measureLogicalLineTabs(line string, scale float32, tc tabConfig) float32 {
	return f.measureLineTabs(f.shapeArabicLine(line), scale, tc)
}

// visualLineDir returns line, one wrapped line in logical order, as it draws: its Arabic letters joined, then in visual order for base.
func (f *Font) visualLineDir(line string, base l10n.Direction) string {
	return visualOrderLineDir(f.shapeArabicLine(line), base)
}

// shapeRichArabicLine returns line, one wrapped line of a bitmap rich layout in logical order, with its Arabic letters in the presentation forms that each token's font has, as shapeArabicForms describes: a token's Rune becomes the form it draws, and the alef a lam-alef ligature absorbs is marked ligated and draws nothing, keeping its reveal index. Letters join across style changes. It returns line itself when it has no letter with presentation forms.
func shapeRichArabicLine(font *Font, opts RichOptions, line []indexedRichToken) []indexedRichToken {
	found := false
	for _, it := range line {
		if it.token.Kind == TokenGlyph {
			if _, ok := lookupArabicForms(it.token.Rune); ok {
				found = true
				break
			}
		}
	}
	if !found {
		return line
	}
	runes := make([]rune, len(line))
	fonts := make([]*Font, len(line))
	for i, it := range line {
		runes[i] = '\uFFFC'
		if it.token.Kind == TokenGlyph {
			runes[i] = it.token.Rune
			fonts[i], _, _ = resolveBitmapStyleFont(font, it.token.Style, opts)
		}
	}
	out := make([]rune, len(line))
	shapeArabicForms(runes, func(i int, r rune) bool {
		if fonts[i] == nil {
			return false
		}
		_, ok := fonts[i].Glyphs[r]
		return ok
	}, out)
	shaped := slices.Clone(line)
	for i := range shaped {
		if shaped[i].token.Kind != TokenGlyph {
			continue
		}
		if out[i] == 0 {
			shaped[i].ligated = true
		} else {
			shaped[i].token.Rune = out[i]
		}
	}
	return shaped
}
