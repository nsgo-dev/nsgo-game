package text_test

import (
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// TestUAX14ConformanceVectors checks LineBreakOpportunities against representative
// Unicode UAX #14 LineBreakTest.txt vectors (spaces, NBSP, WJ, ZWSP, soft hyphen,
// numeric sequences, brackets, CJK punctuation, regional indicator flags, and ZWJ emoji).
func TestUAX14ConformanceVectors(t *testing.T) {
	// Each vector uses Unicode's LineBreakTest.txt notation:
	//   "×" = no break allowed, "÷" = break allowed.
	// Expected breaks are byte offsets after each "÷" (excluding start-of-text).
	vectors := []struct {
		name string
		spec string
	}{
		{"ascii_space", "× 0041 × 0062 × 0020 ÷ 0043 × 0064 ÷"},
		{"nbsp_no_break", "× 0041 × 00A0 × 0042 ÷"},
		{"word_joiner_no_break", "× 0041 × 2060 × 0042 ÷"},
		{"zwsp_allows_break", "× 0041 × 200B ÷ 0042 ÷"},
		{"soft_hyphen_break_after", "× 0061 × 00AD ÷ 0062 ÷"},
		{"hyphen_minus_break_after", "× 0061 × 002D ÷ 0062 ÷"},
		{"non_breaking_hyphen", "× 0061 × 2011 × 0062 ÷"},
		{"number_with_comma_and_dot", "× 0031 × 002C × 0032 × 0033 × 0034 × 002E × 0035 × 0036 ÷"},
		{"currency_prefix_and_percent", "× 0024 × 0031 × 0030 × 0030 × 0025 ÷"},
		{"parentheses_stick_to_word", "× 0028 × 0061 × 0062 × 0029 ÷"},
		{"cjk_ideographs_break_between", "× 65E5 ÷ 672C ÷ 8A9E ÷"},
		{"cjk_full_stop_cl_no_line_start", "× 65E5 ÷ 672C × 3002 ÷ 8A9E ÷"},
		{"cjk_open_corner_bracket_op", "× 300C × 65E5 ÷ 672C × 300D ÷"},
		{"cjk_small_kana_cj_strict", "× 304D × 3087 ÷ 3046 ÷"},
		{"cjk_prolonged_sound_strict", "× 30B2 × 30FC ÷ 30E0 ÷"},
		{"cjk_exclamation_no_line_start", "× 52DD ÷ 5229 × FF01 ÷"},
		{"inseparable_ellipses", "× 2026 × 2026 ÷"},
		{"regional_indicator_flags", "× 1F1FA × 1F1F8 ÷ 1F1EF × 1F1F5 ÷"},
		{"combining_acute_stays_attached", "× 0065 × 0301 × 0020 ÷ 0061 ÷"},
		{"zwj_emoji_stays_intact", "× 1F469 × 200D × 1F680 ÷ 0041 ÷"},
		{"mandatory_lf", "× 0041 × 000A ÷ 0042 ÷"},
		{"mandatory_crlf", "× 0041 × 000D × 000A ÷ 0042 ÷"},
		{"mandatory_ls", "× 0041 × 2028 ÷ 0042 ÷"},
		{"non_starter_iteration_mark", "× 4EBA × 3005 ÷ 306E ÷"},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			input, want := parseUAX14Vector(t, tc.spec)
			got := text.LineBreakOpportunities(input, text.LineBreakStrict)
			if !slices.Equal(got, want) {
				t.Fatalf("LineBreakOpportunities(%q) = %v, want %v (spec: %s)", input, got, want, tc.spec)
			}
		})
	}
}

func parseUAX14Vector(t *testing.T, spec string) (string, []int) {
	t.Helper()
	fields := strings.Fields(spec)
	var b strings.Builder
	var breaks []int
	for i := 0; i < len(fields); i++ {
		tok := fields[i]
		switch tok {
		case "×":
			continue
		case "÷":
			if b.Len() > 0 {
				breaks = append(breaks, b.Len())
			}
		default:
			var cp rune
			for _, ch := range tok {
				cp <<= 4
				switch {
				case ch >= '0' && ch <= '9':
					cp |= ch - '0'
				case ch >= 'A' && ch <= 'F':
					cp |= ch - 'A' + 10
				case ch >= 'a' && ch <= 'f':
					cp |= ch - 'a' + 10
				default:
					t.Fatalf("invalid hex code point %q in %q", tok, spec)
				}
			}
			b.WriteRune(cp)
		}
	}
	return b.String(), breaks
}

func TestJapaneseKinsokuStrictAndNormal(t *testing.T) {
	// Monospace 10pt per rune measurement so line boundaries are exact.
	measure10 := func(s string) float32 {
		return float32(utf8.RuneCountInString(s)) * 10
	}

	t.Run("prohibits closing punctuation at line start", func(t *testing.T) {
		// 4 runes = 40pt: "こんにちは。" would put "。" at start of line 2 if naive.
		// Kinsoku must pull "は。" together onto line 2 instead of starting line 2 with "。".
		res := text.LayoutLines("こんにちは。世界", text.LineLayoutOptions{
			MaxWidth:  50,
			Wrap:      text.WrapWordSmart,
			LineBreak: text.LineBreakStrict,
		}, measure10)
		if len(res.Lines) < 2 {
			t.Fatalf("expected wrap into >=2 lines, got %q", res.Lines)
		}
		for i, line := range res.Lines {
			if strings.HasPrefix(line, "。") || strings.HasPrefix(line, "、") || strings.HasPrefix(line, "」") {
				t.Fatalf("line %d starts with prohibited punctuation: %q (all lines: %q)", i, line, res.Lines)
			}
		}
		if res.Lines[0] != "こんにち" || res.Lines[1] != "は。世界" {
			t.Fatalf("got %q, want [\"こんにち\" \"は。世界\"]", res.Lines)
		}
	})

	t.Run("prohibits opening bracket at line end and closing bracket at line start", func(t *testing.T) {
		res := text.LayoutLines("彼は「冒険」へ。", text.LineLayoutOptions{
			MaxWidth:  30,
			Wrap:      text.WrapWordSmart,
			LineBreak: text.LineBreakStrict,
		}, measure10)
		for i, line := range res.Lines {
			if strings.HasSuffix(line, "「") || strings.HasSuffix(line, "（") {
				t.Fatalf("line %d ends with prohibited opening bracket: %q (all: %q)", i, line, res.Lines)
			}
			if strings.HasPrefix(line, "」") || strings.HasPrefix(line, "。") {
				t.Fatalf("line %d starts with prohibited closing char: %q (all: %q)", i, line, res.Lines)
			}
		}
	})

	t.Run("strict prohibits small kana and prolonged sound at line start, normal relaxes CJ", func(t *testing.T) {
		// "きょうはゲーム。" at MaxWidth 40 (4 runes):
		// rune 4 (0-indexed) is 'ゲ', rune 5 is 'ー' (CJ).
		// At MaxWidth 50 (5 runes): "きょうはゲ" would leave "ー" at start of line 2.
		// Strict keeps "ゲー" together on line 2; normal allows breaking before "ー".
		strict := text.LayoutLines("きょうはゲーム", text.LineLayoutOptions{
			MaxWidth:  50,
			Wrap:      text.WrapWordSmart,
			LineBreak: text.LineBreakStrict,
		}, measure10)
		if len(strict.Lines) != 2 || strict.Lines[0] != "きょうは" || strict.Lines[1] != "ゲーム" {
			t.Fatalf("strict lines = %q, want [\"きょうは\" \"ゲーム\"]", strict.Lines)
		}
		normal := text.LayoutLines("きょうはゲーム", text.LineLayoutOptions{
			MaxWidth:  50,
			Wrap:      text.WrapWordSmart,
			LineBreak: text.LineBreakNormal,
		}, measure10)
		if len(normal.Lines) != 2 || normal.Lines[0] != "きょうはゲ" || normal.Lines[1] != "ーム" {
			t.Fatalf("normal lines = %q, want [\"きょうはゲ\" \"ーム\"]", normal.Lines)
		}
		// Even in normal mode, "。" must still never start a line.
		normalStop := text.LayoutLines("こんにちは。", text.LineLayoutOptions{
			MaxWidth:  50,
			Wrap:      text.WrapWordSmart,
			LineBreak: text.LineBreakNormal,
		}, measure10)
		for i, line := range normalStop.Lines {
			if strings.HasPrefix(line, "。") {
				t.Fatalf("normal mode started line %d with 。: %q", i, normalStop.Lines)
			}
		}
	})
}

func TestThaiAndSoutheastAsianBreaking(t *testing.T) {
	// Measure base characters as 10pt, combining marks as 0pt (realistic Thai cluster width).
	measureThai := func(s string) float32 {
		var w float32
		for _, r := range s {
			switch {
			case r == 0x0E31 || (r >= 0x0E34 && r <= 0x0E3A) || (r >= 0x0E47 && r <= 0x0E4E):
				// Combining vowel / tone mark advances 0.
			default:
				w += 10
			}
		}
		return w
	}

	sentence := "สวัสดีครับยินดีต้อนรับสู่เกม"
	res := text.LayoutLines(sentence, text.LineLayoutOptions{
		MaxWidth: 80,
		Wrap:     text.WrapWord, // WrapWord only breaks at allowed break opportunities, never mid-unit.
	}, measureThai)

	if len(res.Lines) < 2 {
		t.Fatalf("expected Thai sentence without spaces to wrap into >=2 lines, got %q", res.Lines)
	}
	if strings.Join(res.Lines, "") != sentence {
		t.Fatalf("rejoined Thai lines = %q, want %q", strings.Join(res.Lines, ""), sentence)
	}
	for i, line := range res.Lines {
		if w := measureThai(line); !(w <= 80) {
			t.Fatalf("Thai line %d %q has width %v > 80", i, line, w)
		}
		first, _ := utf8.DecodeRuneInString(line)
		last, _ := utf8.DecodeLastRuneInString(line)
		// Never start a line with a Thai combining mark, tone mark, or trailing sign.
		if first == 0x0E31 || (first >= 0x0E34 && first <= 0x0E3A) || (first >= 0x0E47 && first <= 0x0E4E) || first == 'ๆ' || first == 'ฯ' {
			t.Fatalf("Thai line %d starts with combining/trailing mark %U: %q", i, first, res.Lines)
		}
		// Never end a line with a Thai leading vowel (เ แ โ ใ ไ).
		if last >= 0x0E40 && last <= 0x0E44 {
			t.Fatalf("Thai line %d ends with orphaned leading vowel %U: %q", i, last, res.Lines)
		}
	}

	// Explicit ZWSP still breaks cleanly.
	zwsp := "สวัสดี\u200Bครับ\u200Bเกม"
	zwRes := text.LayoutLines(zwsp, text.LineLayoutOptions{
		MaxWidth: 60,
		Wrap:     text.WrapWord,
	}, measureThai)
	if len(zwRes.Lines) < 2 {
		t.Fatalf("expected ZWSP Thai text to wrap, got %q", zwRes.Lines)
	}
}

func TestSoftHyphenAndNBSPWrapping(t *testing.T) {
	measure10 := func(s string) float32 {
		return float32(utf8.RuneCountInString(s)) * 10
	}

	// Soft hyphen hidden when unbroken.
	unbroken := text.LayoutLines("super\u00ADcali", text.LineLayoutOptions{
		MaxWidth: 200,
		Wrap:     text.WrapWordSmart,
	}, measure10)
	if !slices.Equal(unbroken.Lines, []string{"supercali"}) {
		t.Fatalf("unbroken soft hyphen = %q, want [\"supercali\"]", unbroken.Lines)
	}

	// Soft hyphen turns into visible '-' when broken after it.
	broken := text.LayoutLines("super\u00ADcali", text.LineLayoutOptions{
		MaxWidth: 60, // "super-" is 6 runes = 60pt
		Wrap:     text.WrapWordSmart,
	}, measure10)
	if !slices.Equal(broken.Lines, []string{"super-", "cali"}) {
		t.Fatalf("broken soft hyphen = %q, want [\"super-\" \"cali\"]", broken.Lines)
	}

	// NBSP keeps "100\u00A0km" together on the next line instead of splitting between "100" and "km".
	nbsp := text.LayoutLines("Walk 100\u00A0km", text.LineLayoutOptions{
		MaxWidth: 80, // "Walk 100" would be 80pt, but NBSP glues "100\u00A0km" (60pt) onto line 2
		Wrap:     text.WrapWordSmart,
	}, measure10)
	if !slices.Equal(nbsp.Lines, []string{"Walk", "100\u00A0km"}) {
		t.Fatalf("NBSP wrap = %q, want [\"Walk\" \"100\\u00A0km\"]", nbsp.Lines)
	}
}

func TestWrapModesWordWordSmartArbitraryNone(t *testing.T) {
	measure10 := func(s string) float32 {
		return float32(utf8.RuneCountInString(s)) * 10
	}

	// WrapWord keeps oversized word whole and flags Overflow.
	word := text.LayoutLines("Hi superlongword", text.LineLayoutOptions{MaxWidth: 60, Wrap: text.WrapWord}, measure10)
	if !slices.Equal(word.Lines, []string{"Hi", "superlongword"}) || !word.Overflow {
		t.Fatalf("WrapWord = %+v, want [Hi superlongword] overflow=true", word)
	}

	// WrapWordSmart breaks words at boundaries first and splits only the oversized word.
	smart := text.LayoutLines("Hi superlong", text.LineLayoutOptions{MaxWidth: 60, Wrap: text.WrapWordSmart}, measure10)
	if !slices.Equal(smart.Lines, []string{"Hi", "superl", "ong"}) {
		t.Fatalf("WrapWordSmart = %q, want [Hi superl ong]", smart.Lines)
	}

	// WrapArbitrary packs up to MaxWidth regardless of word boundaries.
	arb := text.LayoutLines("Hi world", text.LineLayoutOptions{MaxWidth: 50, Wrap: text.WrapArbitrary}, measure10)
	if !slices.Equal(arb.Lines, []string{"Hi wo", "rld"}) {
		t.Fatalf("WrapArbitrary = %q, want [\"Hi wo\" \"rld\"]", arb.Lines)
	}

	// WrapNone keeps a single line and flags Overflow.
	none := text.LayoutLines("Hi world", text.LineLayoutOptions{MaxWidth: 50, Wrap: text.WrapNone}, measure10)
	if !slices.Equal(none.Lines, []string{"Hi world"}) || !none.Overflow {
		t.Fatalf("WrapNone = %+v, want [\"Hi world\"] overflow=true", none)
	}
}

func makeUnicodeTestFont(includeEllipsis bool) *text.Font {
	img := core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 16, 16))}
	atlas := &sprite.Atlas{Image: img}
	glyphs := make(map[rune]text.Glyph)
	add := func(r rune, adv float32) {
		glyphs[r] = text.Glyph{
			Page:     0,
			Frame:    sprite.Frame{X: 0, Y: 0, W: adv, H: 10},
			XAdvance: adv,
		}
	}
	for r := rune(' '); r <= '~'; r++ {
		adv := float32(10)
		if r == ' ' {
			adv = 5
		} else if r == '.' {
			adv = 4
		}
		add(r, adv)
	}
	if includeEllipsis {
		add('…', 10)
	}
	// Hebrew and Arabic letters for RTL tests.
	for _, r := range "שלוםעולםגדולمرحبابالعالمالكبير" {
		add(r, 10)
	}
	// Japanese sample runes.
	for _, r := range "こんにちは。世界「冒険」ゲーム" {
		add(r, 10)
	}
	return &text.Font{
		Face:       "test-unicode",
		Size:       16,
		LineHeight: 16,
		Base:       12,
		Pages:      map[int]*sprite.Atlas{0: atlas},
		Glyphs:     glyphs,
	}
}

func placementsToRunes(ps []text.GlyphPlacement) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteRune(p.Rune)
	}
	return b.String()
}

func TestEllipsisAndMaxLinesBitmapSDFRichAndPlatformIncludingRTL(t *testing.T) {
	t.Run("bitmap font with ellipsis glyph and ASCII fallback", func(t *testing.T) {
		fWith := makeUnicodeTestFont(true)
		ps := fWith.Layout("Hello world friend", 0, 0, text.Options{
			MaxWidth: 80,
			MaxLines: 1,
			Overrun:  text.OverrunEllipsis,
		})
		got := placementsToRunes(ps)
		if !strings.HasSuffix(got, "…") {
			t.Fatalf("bitmap with ellipsis glyph = %q, want trailing …", got)
		}
		if sz := fWith.Measure("Hello world friend", text.Options{MaxWidth: 80, MaxLines: 1, Overrun: text.OverrunEllipsis}); !(float32(sz.Width) <= 80) {
			t.Fatalf("ellipsized bitmap width = %v > 80", sz.Width)
		}

		// WordEllipsis cuts on word boundary before appending "…".
		psWord := fWith.Layout("Hello world friend", 0, 0, text.Options{
			MaxWidth: 90, // "Hello" (50) + " " (5) + "world" (50) = 105 > 90 => "Hello…" (60)
			Wrap:     text.WrapNone,
			Overrun:  text.OverrunWordEllipsis,
		})
		if gotWord := placementsToRunes(psWord); gotWord != "Hello…" {
			t.Fatalf("bitmap OverrunWordEllipsis = %q, want %q", gotWord, "Hello…")
		}

		// Font without U+2026 falls back to "...".
		fNoEll := makeUnicodeTestFont(false)
		psFall := fNoEll.Layout("Hello world friend", 0, 0, text.Options{
			MaxWidth: 80,
			MaxLines: 1,
			Overrun:  text.OverrunEllipsis,
		})
		if gotFall := placementsToRunes(psFall); !strings.HasSuffix(gotFall, "...") {
			t.Fatalf("bitmap without ellipsis glyph = %q, want trailing ...", gotFall)
		}

		// Multi-line MaxLines: 2 with OverrunEllipsis truncates line 2.
		psML := fWith.Layout("one two three four", 0, 0, text.Options{
			MaxWidth: 45,
			MaxLines: 2,
			Overrun:  text.OverrunEllipsis,
		})
		maxLine := 0
		for _, p := range psML {
			if p.Line > maxLine {
				maxLine = p.Line
			}
		}
		if maxLine != 1 {
			t.Fatalf("MaxLines=2 produced max line index %d, want 1", maxLine)
		}
		if gotML := placementsToRunes(psML); !strings.HasSuffix(gotML, "…") {
			t.Fatalf("MaxLines=2 bitmap = %q, want trailing …", gotML)
		}
	})

	t.Run("bitmap RTL places ellipsis at visual left edge", func(t *testing.T) {
		f := makeUnicodeTestFont(true)
		// Logical Hebrew: "שלום עולם גדול" -> truncated to "שלום…" -> visual order "…םולש" (ellipsis leftmost).
		ps := f.Layout("שלום עולם גדול", 10, 0, text.Options{
			MaxWidth:  60,
			MaxLines:  1,
			Overrun:   text.OverrunEllipsis,
			Direction: text.DirectionRTL,
		})
		if len(ps) < 2 {
			t.Fatalf("expected RTL placements, got %+v", ps)
		}
		if ps[0].Rune != '…' {
			t.Fatalf("expected leftmost visual glyph in RTL bitmap to be '…', got %q (all: %q)", ps[0].Rune, placementsToRunes(ps))
		}
		for i := 1; i < len(ps); i++ {
			if !(ps[i].X >= ps[0].X) {
				t.Fatalf("glyph %d (%q) at X=%v is left of ellipsis at X=%v", i, ps[i].Rune, ps[i].X, ps[0].X)
			}
		}
	})

	t.Run("SDFFont ellipsis, fallback, MaxLines, and RTL", func(t *testing.T) {
		fWith := makeUnicodeTestFont(true)
		sdfWith := &text.SDFFont{
			Face:       fWith.Face,
			Size:       fWith.Size,
			LineHeight: fWith.LineHeight,
			Base:       fWith.Base,
			Glyphs:     fWith.Glyphs,
		}
		ps := sdfWith.Layout("Hello world friend", 0, 0, text.SDFOptions{
			MaxWidth: 80,
			Wrap:     text.WrapNone,
			Overrun:  text.OverrunWordEllipsis,
		})
		if got := placementsToRunes(ps); got != "Hello…" {
			t.Fatalf("SDF OverrunWordEllipsis = %q, want %q", got, "Hello…")
		}

		// RTL SDF places ellipsis at visual left edge.
		rtlPS := sdfWith.Layout("שלום עולם גדול", 0, 0, text.SDFOptions{
			MaxWidth:  60,
			MaxLines:  1,
			Overrun:   text.OverrunEllipsis,
			Direction: text.DirectionAuto,
		})
		if len(rtlPS) < 2 || rtlPS[0].Rune != '…' {
			t.Fatalf("SDF RTL placements = %q, want leading visual '…'", placementsToRunes(rtlPS))
		}

		// SDF without '…' falls back to "...".
		fNoEll := makeUnicodeTestFont(false)
		sdfNoEll := &text.SDFFont{
			Face:       fNoEll.Face,
			Size:       fNoEll.Size,
			LineHeight: fNoEll.LineHeight,
			Base:       fNoEll.Base,
			Glyphs:     fNoEll.Glyphs,
		}
		psFall := sdfNoEll.Layout("Hello world friend", 0, 0, text.SDFOptions{
			MaxWidth: 80,
			MaxLines: 1,
			Overrun:  text.OverrunEllipsis,
		})
		if got := placementsToRunes(psFall); !strings.HasSuffix(got, "...") {
			t.Fatalf("SDF fallback ellipsis = %q, want trailing ...", got)
		}
	})

	t.Run("RichText bitmap and platform ellipsis, MaxLines, and RTL", func(t *testing.T) {
		f := makeUnicodeTestFont(true)
		rt := text.ParseRich("[color=#ff0000]Hello[/color] [b]world friend[/b]")
		lay := text.LayoutRich(f, rt, text.RichOptions{
			Options: text.Options{
				MaxWidth: 90,
				Wrap:     text.WrapNone,
				Overrun:  text.OverrunWordEllipsis,
			},
		})
		var got strings.Builder
		for _, p := range lay.Placements {
			got.WriteRune(p.Rune)
		}
		if got.String() != "Hello…" {
			t.Fatalf("RichText bitmap OverrunWordEllipsis = %q, want %q", got.String(), "Hello…")
		}
		// Ellipsis inherits the color of the last surviving token ("Hello" -> #ff0000).
		last := lay.Placements[len(lay.Placements)-1]
		if last.Style.Color != core.RGB(0xff0000) {
			t.Fatalf("RichText ellipsis color = %#x, want #ff0000", last.Style.Color)
		}

		// RTL rich bitmap layout places ellipsis at visual leftmost X.
		rtlRT := text.ParseRich("[color=#38bdf8]שלום עולם גדול[/color]")
		rtlLay := text.LayoutRich(f, rtlRT, text.RichOptions{
			Options: text.Options{
				MaxWidth: 60,
				MaxLines: 1,
				Overrun:  text.OverrunEllipsis,
			},
			Direction: text.DirectionRTL,
		})
		if len(rtlLay.Placements) < 2 || rtlLay.Placements[0].Rune != '…' {
			var s strings.Builder
			for _, p := range rtlLay.Placements {
				s.WriteRune(p.Rune)
			}
			t.Fatalf("RichText RTL bitmap = %q, want visual leftmost '…'", s.String())
		}

		// RichText platform layout with MaxLines + OverrunEllipsis + RTL.
		d := &core.Drawing{}
		platLay := text.LayoutRichPlatform(d, rtlRT, text.PlatformStyle{
			Font:     core.Font{Size: 10},
			MaxWidth: 40,
			MaxLines: 1,
			Overrun:  text.OverrunEllipsis,
		}, text.RichOptions{Direction: text.DirectionRTL})
		if len(platLay.Placements) < 2 || platLay.Placements[0].Rune != '…' {
			var s strings.Builder
			for _, p := range platLay.Placements {
				s.WriteRune(p.Rune)
			}
			t.Fatalf("RichText RTL platform = %q, want visual leftmost '…'", s.String())
		}
	})

	t.Run("Platform DrawPlatform and MeasurePlatform ellipsis, MaxLines, and RTL", func(t *testing.T) {
		d := &core.Drawing{}
		style := text.PlatformStyle{
			Font:     core.Font{Size: 10},
			MaxWidth: 50,
			MaxLines: 1,
			Overrun:  text.OverrunEllipsis,
		}
		text.DrawPlatform(d, "Hello world friend", 0, 0, style)
		var drawn []string
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText {
				drawn = append(drawn, d.OpText(&op))
			}
		}
		if len(drawn) != 1 || !strings.HasSuffix(drawn[0], "…") {
			t.Fatalf("DrawPlatform ellipsis ops = %q, want 1 line ending with …", drawn)
		}
		if sz := text.MeasurePlatform(d, "Hello world friend", style); !(float32(sz.Width) <= 50) {
			t.Fatalf("MeasurePlatform ellipsized width = %v > 50", sz.Width)
		}

		// Platform RTL ellipsis preserves logical order ending with '…' for native shaping.
		dRTL := &core.Drawing{}
		rtlStyle := text.PlatformStyle{
			Font:      core.Font{Size: 10},
			MaxWidth:  40,
			MaxLines:  1,
			Overrun:   text.OverrunEllipsis,
			Direction: text.DirectionRTL,
		}
		text.DrawPlatform(dRTL, "مرحبا بالعالم الكبير", 0, 0, rtlStyle)
		var rtlDrawn []string
		for _, op := range dRTL.Ops {
			if op.Kind == core.DrawFillText {
				rtlDrawn = append(rtlDrawn, dRTL.OpText(&op))
			}
		}
		if len(rtlDrawn) != 1 || !strings.HasSuffix(rtlDrawn[0], "…") {
			t.Fatalf("DrawPlatform RTL ellipsis ops = %q, want 1 logical RTL line ending with …", rtlDrawn)
		}
		if !strings.HasPrefix(rtlDrawn[0], "مرحب") {
			t.Fatalf("DrawPlatform RTL truncated unexpectedly: %q", rtlDrawn[0])
		}
	})
}

func TestLayoutLinesEdgeCasesNonFiniteSoftHyphenAndSEATrailingMarks(t *testing.T) {
	measure10 := func(s string) float32 {
		return float32(utf8.RuneCountInString(s)) * 10
	}

	t.Run("non-finite and non-positive MaxWidth degrade safely without splitting", func(t *testing.T) {
		for _, mw := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0, -50} {
			res := text.LayoutLines("Hello world", text.LineLayoutOptions{
				MaxWidth: mw,
				Wrap:     text.WrapWordSmart,
				Overrun:  text.OverrunEllipsis,
			}, measure10)
			if !slices.Equal(res.Lines, []string{"Hello world"}) {
				t.Fatalf("MaxWidth=%v: got %q, want [\"Hello world\"]", mw, res.Lines)
			}
			if res.Overflow || res.Truncated {
				t.Fatalf("MaxWidth=%v: unexpected overflow/truncated in %+v", mw, res)
			}
		}

		// Bitmap and platform alignment with NaN/+Inf MaxWidth must stay finite.
		f := makeUnicodeTestFont(true)
		for _, mw := range []float32{float32(math.NaN()), float32(math.Inf(1))} {
			ps := f.Layout("Hi", 10, 0, text.Options{MaxWidth: mw, Align: text.AlignCenter, Wrap: text.WrapWordSmart})
			if len(ps) != 2 {
				t.Fatalf("bitmap Layout(MaxWidth=%v) placements = %d, want 2", mw, len(ps))
			}
			for _, p := range ps {
				if math.IsNaN(float64(p.X)) || math.IsInf(float64(p.X), 0) {
					t.Fatalf("bitmap Layout(MaxWidth=%v) produced non-finite X=%v", mw, p.X)
				}
			}
		}
	})

	t.Run("tight soft hyphen never overflows WrapWordSmart and flags WrapWord overflow", func(t *testing.T) {
		// "super" is 50pt, "super-" is 60pt > MaxWidth(50).
		smart := text.LayoutLines("super\u00ADcali", text.LineLayoutOptions{
			MaxWidth: 50,
			Wrap:     text.WrapWordSmart,
		}, measure10)
		if !(smart.MaxLineWidth <= 50) {
			t.Fatalf("WrapWordSmart soft hyphen overflowed MaxWidth=50: %+v", smart)
		}
		if !slices.Equal(smart.Lines, []string{"super", "cali"}) {
			t.Fatalf("WrapWordSmart tight soft hyphen = %q, want [\"super\" \"cali\"]", smart.Lines)
		}

		word := text.LayoutLines("super\u00ADcali", text.LineLayoutOptions{
			MaxWidth: 50,
			Wrap:     text.WrapWord,
		}, measure10)
		if !word.Overflow {
			t.Fatalf("WrapWord tight soft hyphen must flag Overflow when emitted hyphenated line exceeds MaxWidth: %+v", word)
		}
	})

	t.Run("WrapArbitrary flags Overflow when single cluster exceeds MaxWidth", func(t *testing.T) {
		res := text.LayoutLines("AB", text.LineLayoutOptions{
			MaxWidth: 5,
			Wrap:     text.WrapArbitrary,
		}, measure10)
		if !res.Overflow {
			t.Fatalf("expected Overflow=true when single rune (10pt) > MaxWidth (5pt), got %+v", res)
		}
	})

	t.Run("SEA trailing signs and combining marks after non-SEA runes stay attached", func(t *testing.T) {
		for _, sample := range []string{"100ๆ", "abc\u0E31"} {
			res := text.LayoutLines(sample, text.LineLayoutOptions{
				MaxWidth: 30,
				Wrap:     text.WrapWord,
			}, measure10)
			if len(res.Lines) != 1 || res.Lines[0] != sample {
				t.Fatalf("SEA trailing mark detached in %q: got %q", sample, res.Lines)
			}
		}
	})
}
