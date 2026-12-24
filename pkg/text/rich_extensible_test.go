package text_test

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func makeUniformBitmapFont(t *testing.T, runes string, adv, lineH float32) *text.Font {
	t.Helper()
	pix := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			pix.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	page := &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: pix,
			Size:   core.Size{Width: 16, Height: 16},
		},
	}
	glyphs := make(map[rune]text.Glyph)
	glyphs[' '] = text.Glyph{ID: ' ', XAdvance: adv, Page: 0}
	for _, r := range runes {
		if r == ' ' {
			continue
		}
		glyphs[r] = text.Glyph{
			ID:       r,
			Frame:    sprite.Frame{X: 0, Y: 0, W: adv - 2, H: lineH - 2},
			XOffset:  1,
			YOffset:  1,
			XAdvance: adv,
			Page:     0,
		}
	}
	return &text.Font{
		Face:       "Uniform",
		Size:       lineH,
		LineHeight: lineH,
		Base:       lineH * 0.8,
		Glyphs:     glyphs,
		Pages:      map[int]*sprite.Atlas{0: page},
	}
}

func TestParseRichWithCustomEffectsAndFallback(t *testing.T) {
	glow := func(eff text.GlyphEffect, idx int, elapsed float32) (float32, float32, *core.Color) {
		dx := eff.Amplitude * float32(idx+1)
		dy := eff.Speed * elapsed
		c := eff.Color
		if c == 0 {
			c = core.RGB(0x00ffaa)
		}
		return dx, dy, &c
	}
	opts := text.ParseRichOptions{
		CustomEffects: map[string]text.GlyphEffectFunc{
			"Glow":  glow,
			"color": glow, // Built-in tag must take precedence.
		},
	}

	rt := text.ParseRichWith("Hi [glow amp=2 speed=4 color=#ff8800 mode=soft]AB[/glow] [unknown]ok[/unknown] [color=red]R[/color]", opts)
	if got := rt.PlainText(); got != "Hi AB [unknown]ok[/unknown] R" {
		t.Fatalf("PlainText = %q", got)
	}

	// Verify tokens for "AB" carry EffectCustom with parsed fields and extra Params.
	var glowToks []text.RichToken
	for _, tok := range rt.Tokens {
		if tok.Style.Effect.Kind == text.EffectCustom {
			glowToks = append(glowToks, tok)
		}
	}
	if len(glowToks) != 2 || glowToks[0].Rune != 'A' || glowToks[1].Rune != 'B' {
		t.Fatalf("custom effect tokens = %+v, want A and B", glowToks)
	}
	eff := glowToks[0].Style.Effect
	if eff.Amplitude != 2 || eff.Speed != 4 || eff.Color != core.RGB(0xff8800) || eff.Params["mode"] != "soft" {
		t.Fatalf("parsed custom effect = %+v", eff)
	}

	// Deterministic evaluation.
	dx1, dy1, col1 := text.EvalGlyphTransform(eff, 1, 0.5)
	dx2, dy2, col2 := text.EvalGlyphTransform(eff, 1, 0.5)
	if dx1 != 4 || dy1 != 2 || col1 == nil || *col1 != core.RGB(0xff8800) || dx1 != dx2 || dy1 != dy2 || *col1 != *col2 {
		t.Fatalf("EvalGlyphTransform = (%v, %v, %v), want deterministic (4, 2, #ff8800)", dx1, dy1, col1)
	}

	// Built-in [color=red] was not shadowed by CustomEffects["color"].
	last := rt.Tokens[len(rt.Tokens)-1]
	if last.Rune != 'R' || last.Style.Color != core.RGB(0xff0000) || last.Style.Effect.Kind != text.EffectNone {
		t.Fatalf("built-in [color] shadowed: %+v", last)
	}

	// Unclosed or malformed custom tags fall back safely to literal text.
	for _, bad := range []string{
		"[glow]unclosed",
		"[glow badattr]x[/glow]",
		"[glow amp=notanumber]x[/glow]",
		"[glow][b]mismatch[/glow][/b]",
	} {
		parsed := text.ParseRichWith(bad, opts)
		if !strings.Contains(parsed.PlainText(), "[glow") {
			t.Errorf("malformed %q did not fall back to literal text: %q", bad, parsed.PlainText())
		}
	}

	// Drawing with platform & bitmap paths uses the custom effect without panicking.
	d := &core.Drawing{}
	text.DrawRichPlatform(d, rt, core.Point{}, text.PlatformStyle{Font: core.Font{Size: 12}}, text.RichOptions{Elapsed: 0.5})
	if len(d.Ops) == 0 {
		t.Fatal("expected drawing ops for custom effect platform render")
	}
}

func TestRichRainbowAndPulseEffects(t *testing.T) {
	rt := text.ParseRich("[rainbow freq=0.25 speed=1 sat=1 val=1]AB[/rainbow] [color=red][pulse freq=1 amp=0.5]C[/pulse][/color] [pulse color=#00ff00]D[/pulse]")
	if got := rt.PlainText(); got != "AB C D" {
		t.Fatalf("PlainText = %q, want %q", got, "AB C D")
	}

	var rainbowEff, pulseNoCol, pulseWithCol text.GlyphEffect
	for _, tok := range rt.Tokens {
		switch tok.Rune {
		case 'A':
			rainbowEff = tok.Style.Effect
		case 'C':
			pulseNoCol = tok.Style.Effect
		case 'D':
			pulseWithCol = tok.Style.Effect
		}
	}
	if rainbowEff.Kind != text.EffectRainbow {
		t.Fatalf("rainbow Kind = %v", rainbowEff.Kind)
	}
	if pulseNoCol.Kind != text.EffectPulse || pulseWithCol.Kind != text.EffectPulse {
		t.Fatalf("pulse Kinds = %v, %v", pulseNoCol.Kind, pulseWithCol.Kind)
	}

	// Rainbow produces distinct deterministic colors for distinct glyph indices and times.
	_, _, c0 := text.EvalGlyphTransform(rainbowEff, 0, 0)
	_, _, c1 := text.EvalGlyphTransform(rainbowEff, 1, 0)
	_, _, c0Repeat := text.EvalGlyphTransform(rainbowEff, 0, 0)
	if c0 == nil || c1 == nil || *c0 == *c1 || *c0 != *c0Repeat {
		t.Fatalf("rainbow colors: c0=%v c1=%v repeat=%v", c0, c1, c0Repeat)
	}

	// Pulse modulates alpha deterministically over time.
	_, _, p0 := text.EvalGlyphTransform(pulseWithCol, 0, 0.25)
	_, _, p1 := text.EvalGlyphTransform(pulseWithCol, 0, 0.75)
	if p0 == nil || p1 == nil || (*p0&0xff) <= (*p1&0xff) {
		t.Fatalf("pulse peak alpha (%x) should exceed trough alpha (%x)", *p0, *p1)
	}
	if (*p0 >> 8) != (core.RGB(0x00ff00) >> 8) {
		t.Fatalf("pulse color RGB = %x, want 00ff00", *p0>>8)
	}

	// Verify [color=red][pulse] preserves red channel when drawn on platform text.
	d := &core.Drawing{}
	text.DrawRichPlatform(d, text.ParseRich("[color=#ff0000][pulse freq=1 amp=0.5]C[/pulse][/color]"), core.Point{}, text.PlatformStyle{Font: core.Font{Size: 12}}, text.RichOptions{Elapsed: 0.75})
	foundRedPulse := false
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillColor && (op.Color>>8) == 0xff0000 && (op.Color&0xff) < 0xff {
			foundRedPulse = true
			break
		}
	}
	if !foundRedPulse {
		t.Fatalf("expected pulsed red fill color op, got %+v", d.Ops)
	}

	// Malformed rainbow/pulse attributes fall back to literal text.
	if got := text.ParseRich("[rainbow sat=2]x[/rainbow]").PlainText(); got != "[rainbow sat=2]x[/rainbow]" {
		t.Fatalf("invalid rainbow sat = %q", got)
	}
	if got := text.ParseRich("[pulse amp=1.5]x[/pulse]").PlainText(); got != "[pulse amp=1.5]x[/pulse]" {
		t.Fatalf("invalid pulse amp = %q", got)
	}
}

func TestRichBgColorLayoutAndDraw(t *testing.T) {
	rt := text.ParseRich("A [bgcolor=#ffff00]hi there[/bgcolor] B")
	if got := rt.PlainText(); got != "A hi there B" {
		t.Fatalf("PlainText = %q", got)
	}

	// Platform draw emits fill rect with yellow before text.
	d := &core.Drawing{}
	text.DrawRichPlatform(d, rt, core.Point{X: 10, Y: 20}, text.PlatformStyle{Font: core.Font{Size: 10}, Baseline: core.BaselineTop}, text.RichOptions{})
	bgRectIdx := -1
	firstTextIdx := -1
	var bgColor core.Color
	var curColor core.Color
	for i, op := range d.Ops {
		if op.Kind == core.DrawFillColor {
			curColor = op.Color
		}
		if op.Kind == core.DrawRect && bgRectIdx < 0 {
			bgRectIdx = i
			bgColor = curColor
		}
		if op.Kind == core.DrawFillText && firstTextIdx < 0 {
			firstTextIdx = i
		}
	}
	if bgRectIdx < 0 || bgColor != core.RGB(0xffff00) {
		t.Fatalf("expected yellow bg FillRect, idx=%d color=%x", bgRectIdx, bgColor)
	}
	if firstTextIdx >= 0 && bgRectIdx > firstTextIdx {
		t.Fatalf("expected bg FillRect (%d) before FillText (%d)", bgRectIdx, firstTextIdx)
	}

	// Bitmap draw also emits bg FillRect.
	bm := makeUniformBitmapFont(t, "ABhiter ", 8, 12)
	d2 := &core.Drawing{}
	text.DrawRich(d2, bm, rt, core.Point{}, text.RichOptions{})
	hasRect := false
	for _, op := range d2.Ops {
		if op.Kind == core.DrawRect {
			hasRect = true
			break
		}
	}
	if !hasRect {
		t.Fatal("expected bitmap DrawRich to draw [bgcolor] rect")
	}
}

func TestRichParagraphAlignmentIndentAndLists(t *testing.T) {
	src := "[left]L[/left]\n[center]C[/center]\n[right]R[/right]"
	rt := text.ParseRich(src)
	if got := rt.PlainText(); got != "L\nC\nR" {
		t.Fatalf("PlainText = %q, want %q", got, "L\nC\nR")
	}
	d := &core.Drawing{}
	layout := text.LayoutRichPlatform(d, rt, text.PlatformStyle{Font: core.Font{Size: 10}, MaxWidth: 100, Baseline: core.BaselineTop}, text.RichOptions{})
	if len(layout.Lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(layout.Lines))
	}
	if layout.Lines[0].X != 0 {
		t.Fatalf("left line X = %v, want 0", layout.Lines[0].X)
	}
	if !(layout.Lines[1].X > layout.Lines[0].X) || !(layout.Lines[2].X > layout.Lines[1].X) {
		t.Fatalf("expected left < center < right X: %+v", layout.Lines)
	}

	// Indentation shifts line X and narrows wrap width.
	indRT := text.ParseRich("Base\n[indent]Ind1[/indent]\n[indent=2]Ind2[/indent]")
	indLayout := text.LayoutRichPlatform(d, indRT, text.PlatformStyle{Font: core.Font{Size: 10}, MaxWidth: 200, Baseline: core.BaselineTop}, text.RichOptions{})
	if len(indLayout.Lines) != 3 {
		t.Fatalf("indent lines = %d, want 3", len(indLayout.Lines))
	}
	if !(indLayout.Lines[0].X < indLayout.Lines[1].X && indLayout.Lines[1].X < indLayout.Lines[2].X) {
		t.Fatalf("expected strictly increasing indent X: %+v", indLayout.Lines)
	}

	// Unordered and ordered lists with [li] and inline links.
	ulRT := text.ParseRich("[ul]\n  [li]First [link=a]item[/link][/li]\n  [li]Second[/li]\n[/ul]")
	if got := ulRT.PlainText(); got != "• First item\n• Second" {
		t.Fatalf("ul PlainText = %q", got)
	}
	if len(ulRT.Links) != 1 {
		t.Fatalf("ul Links = %+v, want 1", ulRT.Links)
	}
	ulRunes := []rune(ulRT.PlainText())
	if got := string(ulRunes[ulRT.Links[0].Start:ulRT.Links[0].End]); got != "item" {
		t.Fatalf("ul link text = %q, want %q", got, "item")
	}

	olRT := text.ParseRich("[ol][li]Alpha[/li][li]Beta[/li][/ol]")
	if got := olRT.PlainText(); got != "1. Alpha\n2. Beta" {
		t.Fatalf("ol PlainText = %q", got)
	}
	olLayout := text.LayoutRichPlatform(d, olRT, text.PlatformStyle{Font: core.Font{Size: 10}, MaxWidth: 60, Baseline: core.BaselineTop}, text.RichOptions{})
	if len(olLayout.Lines) < 2 || !(olLayout.Lines[0].X > 0) {
		t.Fatalf("expected indented ol lines, got %+v", olLayout.Lines)
	}

	// Stray [li] outside list falls back safely to literal text.
	if got := text.ParseRich("[li]stray[/li]").PlainText(); got != "[li]stray[/li]" {
		t.Fatalf("stray [li] = %q", got)
	}
}

func TestRichTableLayoutWrappingBiDiAndLinks(t *testing.T) {
	src := "Stats\n[table=2][cell bgcolor=#222222][b]Key[/b][/cell][cell][b]Val[/b][/cell][cell][link=hp]Health[/link][/cell][cell]100 points total[/cell][/table]\nDone"
	rt := text.ParseRich(src)
	if got := rt.PlainText(); got != "Stats\nKey\tVal\nHealth\t100 points total\nDone" {
		t.Fatalf("table PlainText = %q", got)
	}
	if len(rt.Links) != 1 || rt.Links[0].ID != "hp" {
		t.Fatalf("table Links = %+v", rt.Links)
	}
	runes := []rune(rt.PlainText())
	if got := string(runes[rt.Links[0].Start:rt.Links[0].End]); got != "Health" {
		t.Fatalf("table link text = %q, want Health", got)
	}

	d := &core.Drawing{}
	layout := text.LayoutRichPlatform(d, rt, text.PlatformStyle{
		Font:     core.Font{Size: 10},
		MaxWidth: 100,
		Baseline: core.BaselineTop,
	}, text.RichOptions{})

	// "100 points total" should wrap inside column 1 when constrained to 100pt.
	if len(layout.Lines) < 5 {
		t.Fatalf("expected wrapped table lines (>=5), got %d: %+v", len(layout.Lines), layout.Lines)
	}
	// Link hit-testing inside the table cell works accurately.
	hpRects := layout.LinkBounds(0)
	if len(hpRects) != 1 {
		t.Fatalf("LinkBounds(0) = %+v, want 1 rect", hpRects)
	}
	center := core.Point{
		X: hpRects[0].Origin.X + hpRects[0].Size.Width/2,
		Y: hpRects[0].Origin.Y + hpRects[0].Size.Height/2,
	}
	idx, ok := layout.LinkAt(center)
	if !ok || idx != 0 {
		t.Fatalf("LinkAt(table link center) = (%d, %v), want (0, true)", idx, ok)
	}

	// RTL table places column 0 to the right of column 1.
	rtlTable := text.ParseRich("[table=2][cell]אב[/cell][cell]גד[/cell][/table]")
	rtlLayout := text.LayoutRichPlatform(d, rtlTable, text.PlatformStyle{
		Font:      core.Font{Size: 10},
		MaxWidth:  100,
		Direction: text.DirectionRTL,
		Baseline:  core.BaselineTop,
	}, text.RichOptions{})
	if len(rtlLayout.Lines) != 2 || !(rtlLayout.Lines[0].X > rtlLayout.Lines[1].X) {
		t.Fatalf("expected RTL column 0 X > column 1 X, got %+v", rtlLayout.Lines)
	}

	// Stray [cell] and invalid [table=0] fall back to literal text.
	if got := text.ParseRich("[cell]x[/cell]").PlainText(); got != "[cell]x[/cell]" {
		t.Fatalf("stray [cell] = %q", got)
	}
	if got := text.ParseRich("[table=0][cell]x[/cell][/table]").PlainText(); !strings.Contains(got, "[table=0]") {
		t.Fatalf("invalid [table=0] = %q", got)
	}
}

func TestRichLayoutLinkBoundsLinkAtGlyphAtAndSelection(t *testing.T) {
	// Multi-link with wrapped second link and combining grapheme cluster.
	src := "Click [link=first]here now[/link] or [link=second]wrap across lines[/link] cafe\u0301"
	rt := text.ParseRich(src)
	if len(rt.Links) != 2 {
		t.Fatalf("Links = %+v, want 2", rt.Links)
	}

	// Platform layout at narrow width so link 1 wraps across 2 lines.
	d := &core.Drawing{}
	layout := text.LayoutRichPlatform(d, rt, text.PlatformStyle{
		Font:     core.Font{Size: 10},
		MaxWidth: 96,
		Baseline: core.BaselineTop,
	}, text.RichOptions{})

	b0 := layout.LinkBounds(0)
	b1 := layout.LinkBounds(1)
	if len(b0) == 0 || len(b1) < 2 {
		t.Fatalf("LinkBounds: b0=%+v b1=%+v (expected b1 wrapped across >=2 lines)", b0, b1)
	}
	if layout.LinkBounds(-1) != nil || layout.LinkBounds(2) != nil {
		t.Fatal("out-of-range LinkBounds must return nil")
	}

	// Hit-testing every rect of link 0 and link 1 returns the exact index.
	for _, r := range b0 {
		pt := core.Point{X: r.Origin.X + r.Size.Width/2, Y: r.Origin.Y + r.Size.Height/2}
		if idx, ok := layout.LinkAt(pt); !ok || idx != 0 {
			t.Fatalf("LinkAt(b0 %v) = (%d, %v), want (0, true)", pt, idx, ok)
		}
	}
	for _, r := range b1 {
		pt := core.Point{X: r.Origin.X + r.Size.Width/2, Y: r.Origin.Y + r.Size.Height/2}
		if idx, ok := layout.LinkAt(pt); !ok || idx != 1 {
			t.Fatalf("LinkAt(b1 %v) = (%d, %v), want (1, true)", pt, idx, ok)
		}
	}

	// Point on non-link "Click" returns (-1, false) for LinkAt, and rune 0 for GlyphAt.
	clickPt := core.Point{X: 2, Y: 4}
	if idx, ok := layout.LinkAt(clickPt); ok || idx != -1 {
		t.Fatalf("LinkAt(non-link) = (%d, %v), want (-1, false)", idx, ok)
	}
	if rIdx, ok := layout.GlyphAt(clickPt); !ok || rIdx != 0 {
		t.Fatalf("GlyphAt(first char) = (%d, %v), want (0, true)", rIdx, ok)
	}

	// Grapheme cluster "e\u0301" at the end snaps CaretAt to cluster boundaries (never splitting e and combining mark).
	plainRunes := []rune(rt.PlainText())
	eOffset := len(plainRunes) - 2
	lastP := layout.Placements[len(layout.Placements)-1]
	leftHalf := core.Point{X: core.Points(lastP.X + 0.5), Y: core.Points(lastP.Y + lastP.H/2)}
	rightHalf := core.Point{X: core.Points(lastP.X + lastP.W - 0.5), Y: core.Points(lastP.Y + lastP.H/2)}
	if got := layout.CaretAt(leftHalf); got != eOffset {
		t.Fatalf("CaretAt(left of e+acute) = %d, want %d", got, eOffset)
	}
	if got := layout.CaretAt(rightHalf); got != len(plainRunes) {
		t.Fatalf("CaretAt(right of e+acute) = %d, want %d", got, len(plainRunes))
	}

	// SelectionBounds across multiple lines returns multiple rects.
	selRects := layout.SelectionBounds(0, len(plainRunes))
	if len(selRects) < 2 {
		t.Fatalf("SelectionBounds = %+v, want >=2 line rects", selRects)
	}

	// Bitmap and SDF layouts also populate LinkBounds / LinkAt / GlyphAt identically.
	bm := makeUniformBitmapFont(t, "ABCDEabcde ", 10, 14)
	bmRT := text.ParseRich("AB [link=one]CD[/link] [link=two]EF[/link]")
	bmLayout := text.LayoutRich(bm, bmRT, text.RichOptions{})
	if r0 := bmLayout.LinkBounds(0); len(r0) != 1 {
		t.Fatalf("bitmap LinkBounds(0) = %+v", r0)
	} else if idx, ok := bmLayout.LinkAt(core.Point{X: r0[0].Origin.X + 2, Y: r0[0].Origin.Y + 2}); !ok || idx != 0 {
		t.Fatalf("bitmap LinkAt = (%d, %v), want (0, true)", idx, ok)
	}
	sdf := loadTestSDF(t)
	sdfRT := text.ParseRich("[link=a]I[/link] [link=b]O[/link]")
	sdfLayout := text.LayoutRichSDF(sdf, sdfRT, text.RichOptions{Scale: 1})
	if r1 := sdfLayout.LinkBounds(1); len(r1) != 1 {
		t.Fatalf("sdf LinkBounds(1) = %+v", r1)
	} else if idx, ok := sdfLayout.LinkAt(core.Point{X: r1[0].Origin.X + 1, Y: r1[0].Origin.Y + 1}); !ok || idx != 1 {
		t.Fatalf("sdf LinkAt = (%d, %v), want (1, true)", idx, ok)
	}
	dSDF := &core.Drawing{}
	text.DrawRichSDF(dSDF, sdf, sdfRT, core.Point{}, text.RichOptions{Color: core.RGB(0xffffff)})
	if len(dSDF.Ops) == 0 {
		t.Fatal("DrawRichSDF emitted no draw ops")
	}
}

func TestRichTableNestedRejectedGapZeroAutoRTLAndMaxLines(t *testing.T) {
	// Nested [table=...] inside a table falls back safely to literal text.
	nested := "[table=2][cell]A [table=1][cell]in[/cell][/table][/cell][cell]B[/cell][/table]"
	nRT := text.ParseRich(nested)
	if !strings.Contains(nRT.PlainText(), "[table=1]") {
		t.Fatalf("nested table should stay literal, PlainText = %q", nRT.PlainText())
	}
	d := &core.Drawing{}
	nLay := text.LayoutRichPlatform(d, nRT, text.PlatformStyle{Font: core.Font{Size: 10}, MaxWidth: 200, Baseline: core.BaselineTop}, text.RichOptions{})
	if len(nLay.Lines) < 2 {
		t.Fatalf("nested table layout lines = %d, want >=2", len(nLay.Lines))
	}

	// Explicit gap=0 places column 1 immediately after column 0 (no default gap).
	gap0RT := text.ParseRich("[table=2 gap=0][cell]AA[/cell][cell]BB[/cell][/table]")
	gap0Lay := text.LayoutRichPlatform(d, gap0RT, text.PlatformStyle{Font: core.Font{Size: 10}, Baseline: core.BaselineTop}, text.RichOptions{})
	if len(gap0Lay.Lines) != 2 {
		t.Fatalf("gap=0 lines = %d, want 2", len(gap0Lay.Lines))
	}
	if gap0Lay.Lines[1].X != gap0Lay.Lines[0].Width {
		t.Fatalf("gap=0 col1.X = %v, want col0.Width (%v)", gap0Lay.Lines[1].X, gap0Lay.Lines[0].Width)
	}

	// DirectionAuto detects RTL table direction from first strong cell character.
	autoRTL := text.ParseRich("[table=2][cell]אב[/cell][cell]גד[/cell][/table]")
	autoRTLLay := text.LayoutRichPlatform(d, autoRTL, text.PlatformStyle{
		Font:      core.Font{Size: 10},
		MaxWidth:  100,
		Direction: text.DirectionAuto,
		Baseline:  core.BaselineTop,
	}, text.RichOptions{})
	if len(autoRTLLay.Lines) != 2 || !(autoRTLLay.Lines[0].X > autoRTLLay.Lines[1].X) {
		t.Fatalf("DirectionAuto RTL table should put col 0 right of col 1, got %+v", autoRTLLay.Lines)
	}

	// MaxLines counts visual table rows rather than per-cell RichLine entries.
	threeRows := text.ParseRich("[table=2][cell]R1A[/cell][cell]R1B[/cell][cell]R2A[/cell][cell]R2B[/cell][cell]R3A[/cell][cell]R3B[/cell][/table]")
	capped := text.LayoutRichPlatform(d, threeRows, text.PlatformStyle{
		Font:     core.Font{Size: 10},
		MaxWidth: 200,
		MaxLines: 2,
		Baseline: core.BaselineTop,
	}, text.RichOptions{})
	if len(capped.Lines) != 4 {
		t.Fatalf("MaxLines=2 on 3x2 table should lay out 2 rows (4 cell lines), got %d: %+v", len(capped.Lines), capped.Lines)
	}
	for _, p := range capped.Placements {
		if p.Rune == '3' {
			t.Fatalf("row 3 should have been omitted by MaxLines=2, found placement %+v", p)
		}
	}
}

func TestRichBitmapMixedBiDiCaretAt(t *testing.T) {
	bm := makeUniformBitmapFont(t, "abc אבג", 10, 14)
	rt := text.ParseRich("abc אבג")
	layout := text.LayoutRich(bm, rt, text.RichOptions{Direction: text.DirectionLTR})

	// Find placements for 'a' (rune 0, LTR) and 'א' (rune 4, RTL).
	var pA, pAlef text.RichPlacement
	foundA, foundAlef := false, false
	for _, p := range layout.Placements {
		if p.Rune == 'a' {
			pA = p
			foundA = true
		}
		if p.Rune == 'א' {
			pAlef = p
			foundAlef = true
		}
	}
	if !foundA || !foundAlef {
		t.Fatalf("missing expected placements: a=%v alef=%v", foundA, foundAlef)
	}
	// On LTR 'a' (rune 0), left half -> 0, right half -> 1.
	if got := layout.CaretAt(core.Point{X: core.Points(pA.X + 1), Y: core.Points(pA.Y + 2)}); got != 0 {
		t.Fatalf("LTR left half of 'a' = %d, want 0", got)
	}
	if got := layout.CaretAt(core.Point{X: core.Points(pA.X + pA.W - 0.5), Y: core.Points(pA.Y + 2)}); got != 1 {
		t.Fatalf("LTR right half of 'a' = %d, want 1", got)
	}
	// On RTL 'א' (rune 4), right half -> 4 (logical start), left half -> 5 (logical end).
	if got := layout.CaretAt(core.Point{X: core.Points(pAlef.X + pAlef.W - 0.5), Y: core.Points(pAlef.Y + 2)}); got != 4 {
		t.Fatalf("RTL right half of alef = %d, want 4", got)
	}
	if got := layout.CaretAt(core.Point{X: core.Points(pAlef.X + 0.5), Y: core.Points(pAlef.Y + 2)}); got != 5 {
		t.Fatalf("RTL left half of alef = %d, want 5", got)
	}
}

func TestRichBlockFollowedByEmptyInlineTags(t *testing.T) {
	rt := text.ParseRich("[center]Title[/center][b][i][/i][/b]Body")
	if got := rt.PlainText(); got != "Title\nBody" {
		t.Fatalf("PlainText = %q, want %q", got, "Title\nBody")
	}
}

func TestRichSDFClearsBitmapVariantsAndDrawsDecorationEffects(t *testing.T) {
	sdf := loadTestSDF(t)
	bmBold := makeUniformBitmapFont(t, "IO", 20, 20)
	rt := text.ParseRich("[b][u][s][outline=1 color=#000000][shadow=1,1 color=#00000080]IO[/shadow][/outline][/s][/u][/b]")
	lay := text.LayoutRichSDF(sdf, rt, text.RichOptions{BoldFont: bmBold})
	if len(lay.Placements) != 2 {
		t.Fatalf("SDF placements = %d, want 2", len(lay.Placements))
	}
	// BoldFont must have been cleared so FauxBold is used with SDF metrics rather than bmBold's metrics.
	if !lay.Placements[0].FauxBold {
		t.Fatal("expected SDF [b] to use FauxBold rather than bitmap BoldFont")
	}
	d := &core.Drawing{}
	text.DrawRichLayout(d, lay, core.Point{}, text.RichOptions{Color: core.RGB(0xffffff)})
	rectCount := 0
	for _, op := range d.Ops {
		if op.Kind == core.DrawRect {
			rectCount++
		}
	}
	// 2 glyphs * (underline + strike) * 3 passes (shadow, outline, fill) = 12 rects.
	if rectCount != 12 {
		t.Fatalf("SDF decoration rect count = %d, want 12 (shadow + outline + fill passes)", rectCount)
	}
}
