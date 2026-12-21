package text_test

import (
	"encoding/binary"
	"math"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

type synthGlyphSpec struct {
	r    rune
	xMin int16
	yMin int16
	xMax int16
	yMax int16
	adv  uint16
}

type synthKernSpec struct {
	left, right rune
	val         int16
}

// buildTestTTF constructs a deterministic, minimal valid TrueType font in pure Go
// with arbitrary BMP Unicode glyphs (simple square/rectangle contours) and optional
// format-0 kerning pairs, so CJK, Arabic, fallback, kerning, and oversized-glyph
// tests never depend on host system fonts.
func buildTestTTF(t *testing.T, glyphs []synthGlyphSpec, kerns []synthKernSpec) []byte {
	t.Helper()
	const (
		unitsPerEm = 1000
		ascender   = 800
		descender  = -200
	)
	sorted := slices.Clone(glyphs)
	slices.SortFunc(sorted, func(a, b synthGlyphSpec) int { return int(a.r - b.r) })

	// Glyph 0 is .notdef; glyphs 1..N correspond to sorted[0..N-1].
	numGlyphs := 1 + len(sorted)
	gidOf := make(map[rune]uint16, len(sorted))
	for i, g := range sorted {
		gidOf[g.r] = uint16(i + 1)
	}

	// Build glyf and loca (format 1: uint32 offsets).
	var glyf []byte
	locaOffsets := make([]uint32, numGlyphs+1)
	appendRectGlyph := func(xMin, yMin, xMax, yMax int16) {
		if xMax <= xMin || yMax <= yMin {
			return
		}
		var b []byte
		b = binary.BigEndian.AppendUint16(b, 1) // numberOfContours = 1
		b = binary.BigEndian.AppendUint16(b, uint16(xMin))
		b = binary.BigEndian.AppendUint16(b, uint16(yMin))
		b = binary.BigEndian.AppendUint16(b, uint16(xMax))
		b = binary.BigEndian.AppendUint16(b, uint16(yMax))
		b = binary.BigEndian.AppendUint16(b, 3) // endPtsOfContours[0] = 3 (4 points)
		b = binary.BigEndian.AppendUint16(b, 0) // instructionLength = 0
		// 4 on-curve flags (0x01) with 16-bit signed delta coordinates.
		b = append(b, 0x01, 0x01, 0x01, 0x01)
		// X deltas: (xMin, yMin) -> (xMax, yMin) -> (xMax, yMax) -> (xMin, yMax)
		w := xMax - xMin
		h := yMax - yMin
		b = binary.BigEndian.AppendUint16(b, uint16(xMin))
		b = binary.BigEndian.AppendUint16(b, uint16(w))
		b = binary.BigEndian.AppendUint16(b, 0)
		b = binary.BigEndian.AppendUint16(b, uint16(-w))
		// Y deltas
		b = binary.BigEndian.AppendUint16(b, uint16(yMin))
		b = binary.BigEndian.AppendUint16(b, 0)
		b = binary.BigEndian.AppendUint16(b, uint16(h))
		b = binary.BigEndian.AppendUint16(b, 0)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		glyf = append(glyf, b...)
	}

	// Glyph 0: .notdef box.
	locaOffsets[0] = 0
	appendRectGlyph(80, 0, 520, 700)
	locaOffsets[1] = uint32(len(glyf))

	for i, g := range sorted {
		appendRectGlyph(g.xMin, g.yMin, g.xMax, g.yMax)
		locaOffsets[i+2] = uint32(len(glyf))
	}

	var loca []byte
	for _, off := range locaOffsets {
		loca = binary.BigEndian.AppendUint32(loca, off)
	}

	// Build hmtx.
	var hmtx []byte
	hmtx = binary.BigEndian.AppendUint16(hmtx, 600) // .notdef advance
	hmtx = binary.BigEndian.AppendUint16(hmtx, 80)  // .notdef lsb
	for _, g := range sorted {
		adv := g.adv
		if adv == 0 {
			adv = 600
		}
		hmtx = binary.BigEndian.AppendUint16(hmtx, adv)
		hmtx = binary.BigEndian.AppendUint16(hmtx, uint16(g.xMin))
	}

	// Build cmap (format 4, one segment per glyph + sentinel 0xFFFF).
	segCount := len(sorted) + 1
	segCountX2 := uint16(segCount * 2)
	searchRange := uint16(2)
	entrySelector := uint16(0)
	for searchRange*2 <= segCountX2 {
		searchRange *= 2
		entrySelector++
	}
	rangeShift := segCountX2 - searchRange

	var sub4 []byte
	sub4 = binary.BigEndian.AppendUint16(sub4, 4) // format
	sub4Len := 16 + segCount*8
	sub4 = binary.BigEndian.AppendUint16(sub4, uint16(sub4Len))
	sub4 = binary.BigEndian.AppendUint16(sub4, 0) // language
	sub4 = binary.BigEndian.AppendUint16(sub4, segCountX2)
	sub4 = binary.BigEndian.AppendUint16(sub4, searchRange)
	sub4 = binary.BigEndian.AppendUint16(sub4, entrySelector)
	sub4 = binary.BigEndian.AppendUint16(sub4, rangeShift)
	for _, g := range sorted {
		sub4 = binary.BigEndian.AppendUint16(sub4, uint16(g.r))
	}
	sub4 = binary.BigEndian.AppendUint16(sub4, 0xFFFF)
	sub4 = binary.BigEndian.AppendUint16(sub4, 0) // reservedPad
	for _, g := range sorted {
		sub4 = binary.BigEndian.AppendUint16(sub4, uint16(g.r))
	}
	sub4 = binary.BigEndian.AppendUint16(sub4, 0xFFFF)
	for i, g := range sorted {
		delta := int16(int32(i+1) - int32(g.r))
		sub4 = binary.BigEndian.AppendUint16(sub4, uint16(delta))
	}
	sub4 = binary.BigEndian.AppendUint16(sub4, 1) // sentinel delta -> glyph 0
	for range segCount {
		sub4 = binary.BigEndian.AppendUint16(sub4, 0) // idRangeOffset
	}

	var cmap []byte
	cmap = binary.BigEndian.AppendUint16(cmap, 0)  // version
	cmap = binary.BigEndian.AppendUint16(cmap, 1)  // numTables
	cmap = binary.BigEndian.AppendUint16(cmap, 3)  // platformID = Windows
	cmap = binary.BigEndian.AppendUint16(cmap, 1)  // encodingID = Unicode BMP
	cmap = binary.BigEndian.AppendUint32(cmap, 12) // offset
	cmap = append(cmap, sub4...)

	// Build head.
	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:4], 0x00010000)   // version
	binary.BigEndian.PutUint32(head[4:8], 0x00010000)   // fontRevision
	binary.BigEndian.PutUint32(head[12:16], 0x5F0F3CF5) // magicNumber
	binary.BigEndian.PutUint16(head[16:18], 0x000B)     // flags
	binary.BigEndian.PutUint16(head[18:20], unitsPerEm)
	binary.BigEndian.PutUint16(head[36:38], 0) // xMin
	binary.BigEndian.PutUint16(head[38:40], uint16(descender&0xFFFF))
	binary.BigEndian.PutUint16(head[40:42], 2000)             // xMax
	binary.BigEndian.PutUint16(head[42:44], uint16(ascender)) // yMax
	binary.BigEndian.PutUint16(head[46:48], 8)                // lowestRecPPEM
	binary.BigEndian.PutUint16(head[48:50], 2)                // fontDirectionHint
	binary.BigEndian.PutUint16(head[50:52], 1)                // indexToLocFormat = 1 (long)

	// Build hhea.
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:4], 0x00010000)
	binary.BigEndian.PutUint16(hhea[4:6], uint16(ascender))
	binary.BigEndian.PutUint16(hhea[6:8], uint16(descender&0xFFFF))
	binary.BigEndian.PutUint16(hhea[8:10], 0)     // lineGap
	binary.BigEndian.PutUint16(hhea[10:12], 2000) // advanceWidthMax
	binary.BigEndian.PutUint16(hhea[18:20], 1)    // caretSlopeRise
	binary.BigEndian.PutUint16(hhea[34:36], uint16(numGlyphs))

	// Build maxp (version 1.0).
	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp[0:4], 0x00010000)
	binary.BigEndian.PutUint16(maxp[4:6], uint16(numGlyphs))
	binary.BigEndian.PutUint16(maxp[6:8], 4)  // maxPoints
	binary.BigEndian.PutUint16(maxp[8:10], 1) // maxContours

	// Build OS/2 (version 1, 86 bytes).
	os2 := make([]byte, 86)
	binary.BigEndian.PutUint16(os2[0:2], 1)
	binary.BigEndian.PutUint16(os2[68:70], uint16(ascender))
	binary.BigEndian.PutUint16(os2[70:72], uint16(descender&0xFFFF))
	binary.BigEndian.PutUint16(os2[74:76], uint16(ascender))
	binary.BigEndian.PutUint16(os2[76:78], uint16(-descender))

	// Build name table (minimal valid empty name table).
	nameTbl := make([]byte, 6)

	// Build post table (version 3.0).
	post := make([]byte, 32)
	binary.BigEndian.PutUint32(post[0:4], 0x00030000)

	type tbl struct {
		tag  string
		data []byte
	}
	tables := []tbl{
		{"OS/2", os2},
		{"cmap", cmap},
		{"glyf", glyf},
		{"head", head},
		{"hhea", hhea},
		{"hmtx", hmtx},
		{"loca", loca},
		{"maxp", maxp},
		{"name", nameTbl},
		{"post", post},
	}

	if len(kerns) > 0 {
		type kpair struct {
			key uint32
			val int16
		}
		var pairs []kpair
		for _, k := range kerns {
			l, okL := gidOf[k.left]
			r, okR := gidOf[k.right]
			if !okL || !okR {
				continue
			}
			pairs = append(pairs, kpair{key: uint32(l)<<16 | uint32(r), val: k.val})
		}
		slices.SortFunc(pairs, func(a, b kpair) int {
			if a.key < b.key {
				return -1
			}
			if a.key > b.key {
				return 1
			}
			return 0
		})
		if len(pairs) > 0 {
			nPairs := uint16(len(pairs))
			sr := uint16(6)
			es := uint16(0)
			for sr*2 <= nPairs*6 {
				sr *= 2
				es++
			}
			rs := nPairs*6 - sr
			subLen := uint16(14 + len(pairs)*6)
			var kernTbl []byte
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, 0) // version 0
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, 1) // nTables = 1
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, 0) // subtable version
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, subLen)
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, 1) // horizontal coverage
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, nPairs)
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, sr)
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, es)
			kernTbl = binary.BigEndian.AppendUint16(kernTbl, rs)
			for _, p := range pairs {
				kernTbl = binary.BigEndian.AppendUint32(kernTbl, p.key)
				kernTbl = binary.BigEndian.AppendUint16(kernTbl, uint16(p.val))
			}
			tables = append(tables, tbl{"kern", kernTbl})
		}
	}

	slices.SortFunc(tables, func(a, b tbl) int {
		if a.tag < b.tag {
			return -1
		}
		if a.tag > b.tag {
			return 1
		}
		return 0
	})

	nTables := uint16(len(tables))
	sr := uint16(16)
	es := uint16(0)
	for sr*2 <= nTables*16 {
		sr *= 2
		es++
	}
	rs := nTables*16 - sr

	var out []byte
	out = binary.BigEndian.AppendUint32(out, 0x00010000) // sfntVersion
	out = binary.BigEndian.AppendUint16(out, nTables)
	out = binary.BigEndian.AppendUint16(out, sr)
	out = binary.BigEndian.AppendUint16(out, es)
	out = binary.BigEndian.AppendUint16(out, rs)

	offset := uint32(12 + len(tables)*16)
	for _, tb := range tables {
		out = append(out, tb.tag...)
		out = binary.BigEndian.AppendUint32(out, 0) // checksum
		out = binary.BigEndian.AppendUint32(out, offset)
		out = binary.BigEndian.AppendUint32(out, uint32(len(tb.data)))
		paddedLen := (len(tb.data) + 3) &^ 3
		offset += uint32(paddedLen)
	}
	for _, tb := range tables {
		out = append(out, tb.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

func TestDynamicSDFFontBasicASCIIAndLazyRasterization(t *testing.T) {
	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 48,
		Spread:    6,
		PageSize:  256,
		MaxPages:  4,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}
	if df.PageCount() != 0 || df.GlyphCount() != 0 {
		t.Fatalf("initial state pages=%d glyphs=%d, want 0, 0", df.PageCount(), df.GlyphCount())
	}
	if df.Size() != 48 || df.DistanceRange() != 12 {
		t.Fatalf("metrics Size=%v DistanceRange=%v, want 48, 12", df.Size(), df.DistanceRange())
	}

	sz := df.Measure("Hello", text.SDFOptions{Size: 24})
	if sz.Width <= 0 || sz.Height <= 0 {
		t.Fatalf("Measure(Hello) = %+v, want positive dimensions", sz)
	}
	if df.PageCount() != 1 {
		t.Fatalf("PageCount after Measure = %d, want 1", df.PageCount())
	}
	if !df.HasGlyph('H') || !df.HasGlyph('o') || df.HasGlyph('Z') {
		t.Fatalf("lazy glyph presence mismatch: H=%v o=%v Z=%v", df.HasGlyph('H'), df.HasGlyph('o'), df.HasGlyph('Z'))
	}

	// Drawing through the *SDFFont view lazily rasterizes unseen runes ('Z').
	d := &core.Drawing{}
	df.SDFFont().Draw(d, "Zoom", 10, 20, text.SDFOptions{Size: 32, Color: core.RGB(0xff8040)})
	if !df.HasGlyph('Z') {
		t.Fatal("expected SDFFont().Draw to lazily rasterize 'Z'")
	}
	imgs := glyphImages(d)
	if len(imgs) != 4 {
		t.Fatalf("Draw(Zoom) emitted %d glyph images, want 4", len(imgs))
	}
	nonEmptyPixels := 0
	for _, px := range imgs[0].Pixels.Pix {
		if px != 0 {
			nonEmptyPixels++
		}
	}
	if nonEmptyPixels == 0 {
		t.Fatal("drawn SDF glyph image has no non-zero pixels")
	}

	// PageImageSource and AppendWorldQuads work seamlessly.
	src, ok := df.PageImageSource(0)
	if !ok || src.Pixels == nil || src.Version == 0 {
		t.Fatalf("PageImageSource(0) = (%+v, %v), want valid pixels and version", src, ok)
	}
	if src.Pixels.Bounds().Dx() != 256 || src.Pixels.Bounds().Dy() != 256 {
		t.Fatalf("page image bounds = %v, want 256x256", src.Pixels.Bounds())
	}

	quads := df.AppendWorldQuads(nil, text.WorldView{}, text.WorldText{
		Text: "3D!",
		Pos:  math3d.Vec3{Y: 1},
		Size: 0.5,
	})
	if len(quads) != 3 {
		t.Fatalf("AppendWorldQuads(3D!) emitted %d quads, want 3", len(quads))
	}
	if !df.HasGlyph('3') || !df.HasGlyph('!') {
		t.Fatal("AppendWorldQuads did not lazily rasterize '3' and '!'")
	}
}

func TestDynamicSDFFontCJKUnicodeAndFallbackChain(t *testing.T) {
	cjkTTF := buildTestTTF(t, []synthGlyphSpec{
		{r: '中', xMin: 50, yMin: 50, xMax: 850, yMax: 750, adv: 900},
		{r: '文', xMin: 50, yMin: 50, xMax: 850, yMax: 750, adv: 900},
		{r: '日', xMin: 50, yMin: 50, xMax: 850, yMax: 750, adv: 900},
		{r: '本', xMin: 50, yMin: 50, xMax: 850, yMax: 750, adv: 900},
	}, nil)
	symbolTTF := buildTestTTF(t, []synthGlyphSpec{
		{r: '★', xMin: 100, yMin: 100, xMax: 700, yMax: 700, adv: 800},
	}, nil)

	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 32,
		Spread:    4,
		PageSize:  256,
		Fallbacks: [][]byte{cjkTTF},
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont with fallback: %v", err)
	}

	if miss := df.MissingRunes("Hi 中文★"); !slices.Equal(miss, []rune{'★'}) {
		t.Fatalf("MissingRunes before AddFallback = %q, want ['★']", miss)
	}

	// Invalid fallback must error without breaking existing state.
	if err := df.AddFallback([]byte("not a font")); err == nil {
		t.Fatal("AddFallback with invalid bytes succeeded, want error")
	}
	if err := df.AddFallback(symbolTTF); err != nil {
		t.Fatalf("AddFallback(symbolTTF): %v", err)
	}

	if miss := df.MissingRunes("Hi 中文★"); len(miss) != 0 {
		t.Fatalf("MissingRunes after AddFallback = %q, want empty", miss)
	}

	placements := df.Layout("Hi 中文★", 0, 0, text.SDFOptions{Size: 24})
	if len(placements) != 5 { // H, i, 中, 文, ★ (space has no ink frame)
		t.Fatalf("Layout(Hi 中文★) placements = %d, want 5", len(placements))
	}
	d := &core.Drawing{}
	df.Draw(d, "中文★", 0, 0, text.SDFOptions{Size: 24, Color: core.RGB(0xffffff)})
	if imgs := glyphImages(d); len(imgs) != 3 {
		t.Fatalf("Draw(中文★) emitted %d glyph images, want 3", len(imgs))
	}
}

func TestDynamicSDFFontKerning(t *testing.T) {
	// Synthetic TTF with exact known kern pair: ('A', 'V') = -200 FUnits at 1000 UPM.
	// At GlyphSize = 50, expected kerning = -200 / 1000 * 50 = -10.0 atlas pixels.
	kernTTF := buildTestTTF(t, []synthGlyphSpec{
		{r: 'A', xMin: 50, yMin: 0, xMax: 550, yMax: 700, adv: 600},
		{r: 'V', xMin: 50, yMin: 0, xMax: 550, yMax: 700, adv: 600},
	}, []synthKernSpec{
		{left: 'A', right: 'V', val: -200},
	})

	df, err := text.NewDynamicSDFFont(kernTTF, text.DynamicSDFConfig{
		GlyphSize: 50,
		Spread:    4,
		PageSize:  256,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}
	gotK := df.Kerning('A', 'V')
	if math.Abs(float64(gotK-(-10))) > 0.05 {
		t.Fatalf("Kerning(A, V) = %v, want -10", gotK)
	}
	wA := df.Measure("A", text.SDFOptions{})
	wV := df.Measure("V", text.SDFOptions{})
	wAV := df.Measure("AV", text.SDFOptions{})
	wantW := float32(wA.Width) + float32(wV.Width) + gotK
	if math.Abs(float64(float32(wAV.Width)-wantW)) > 0.1 {
		t.Fatalf("Measure(AV).Width = %v, want %v (A=%v V=%v kern=%v)", wAV.Width, wantW, wA.Width, wV.Width, gotK)
	}

	// Verify kerning also resolves on a fallback added after an initial miss.
	baseOnly := buildTestTTF(t, []synthGlyphSpec{
		{r: 'X', xMin: 50, yMin: 0, xMax: 550, yMax: 700, adv: 600},
	}, nil)
	df2, err := text.NewDynamicSDFFont(baseOnly, text.DynamicSDFConfig{GlyphSize: 50, Spread: 4})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont(baseOnly): %v", err)
	}
	if k := df2.Kerning('A', 'V'); k != 0 {
		t.Fatalf("Kerning before fallback = %v, want 0", k)
	}
	if err := df2.AddFallback(kernTTF); err != nil {
		t.Fatalf("AddFallback: %v", err)
	}
	if k := df2.Kerning('A', 'V'); math.Abs(float64(k-(-10))) > 0.05 {
		t.Fatalf("Kerning after fallback = %v, want -10", k)
	}
}

func TestDynamicSDFFontArabicPresentationFormShaping(t *testing.T) {
	// Build a synthetic Arabic TTF containing base letters for "سلام" (Seen, Lam, Alef, Meem)
	// plus all their Unicode Presentation Forms-B and lam-alef ligatures.
	const word = "سلام"
	var specs []synthGlyphSpec
	seen := map[rune]bool{}
	add := func(r rune) {
		if seen[r] {
			return
		}
		seen[r] = true
		specs = append(specs, synthGlyphSpec{r: r, xMin: 60, yMin: 60, xMax: 540, yMax: 640, adv: 600})
	}
	for _, r := range word {
		add(r)
	}
	for _, af := range text.ArabicPresentationForms(word) {
		add(af.Rune)
	}
	arabicTTF := buildTestTTF(t, specs, nil)

	// Test Arabic font as a fallback behind goregular.TTF (realistic multilingual chain).
	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 32,
		Spread:    4,
		PageSize:  512,
		Fallbacks: [][]byte{arabicTTF},
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}

	placements := df.Layout(word, 0, 0, text.SDFOptions{Size: 24, Direction: text.DirectionRTL})
	// "سلام" shapes to:
	//   س initial  (U+FEB3)
	//   لا final   (U+FEFC) — lam-alef ligature joining previous Seen!
	//   م isolated (U+FEE1) — follows right-joining alef
	// In visual RTL order (left-to-right on screen): [م isolated, لا final, س initial].
	wantRunes := []rune{0xFEE1, 0xFEFC, 0xFEB3}
	if len(placements) != len(wantRunes) {
		t.Fatalf("Arabic shaped placements = %d (%+v), want %d", len(placements), placements, len(wantRunes))
	}
	for i, want := range wantRunes {
		if placements[i].Rune != want {
			t.Fatalf("placement[%d].Rune = U+%04X, want U+%04X", i, placements[i].Rune, want)
		}
	}
}

func TestDynamicSDFFontMultiPageAndDeterministicLRUEviction(t *testing.T) {
	// Small pages (128x128) with MaxPages=2 so filling ASCII letters forces deterministic growth + LRU eviction.
	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 48,
		Spread:    6,
		PageSize:  128,
		MaxPages:  2,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}

	// Fill page 0 until page 1 is allocated.
	var page0Rune, page1Rune rune
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	idx := 0
	for ; idx < len(alphabet); idx++ {
		r := rune(alphabet[idx])
		df.EnsureRunes(r)
		if df.PageCount() == 1 && page0Rune == 0 {
			page0Rune = r
		}
		if df.PageCount() == 2 {
			page1Rune = r
			idx++
			break
		}
	}
	if df.PageCount() != 2 || page0Rune == 0 || page1Rune == 0 {
		t.Fatalf("failed to grow to 2 pages: pages=%d p0=%q p1=%q", df.PageCount(), page0Rune, page1Rune)
	}
	if df.EvictionCount() != 0 {
		t.Fatalf("unexpected early eviction: %d", df.EvictionCount())
	}

	// Fill page 1 further (still without evicting), then touch page0Rune so page 0 is MRU and page 1 is LRU.
	p1RevBefore := df.PageRevision(1)
	p1SrcBefore, ok := df.PageImageSource(1)
	if !ok {
		t.Fatal("PageImageSource(1) failed")
	}

	// Keep adding runes while refreshing page0Rune before each step until an eviction occurs.
	evicted := false
	for ; idx < len(alphabet); idx++ {
		// Touch page 0 so page 1 is strictly the LRU victim when eviction triggers.
		df.Measure(string(page0Rune), text.SDFOptions{Size: 24})
		before := df.EvictionCount()
		df.EnsureRunes(rune(alphabet[idx]))
		if df.EvictionCount() > before {
			evicted = true
			break
		}
	}
	if !evicted {
		t.Fatal("expected LRU page eviction once 2 pages filled")
	}
	if df.PageCount() != 2 {
		t.Fatalf("PageCount after eviction = %d, want bounded at 2", df.PageCount())
	}
	// Page 0 was MRU, so page0Rune must still be resident while page1Rune was evicted from page 1.
	if !df.HasGlyph(page0Rune) {
		t.Fatalf("MRU page 0 rune %q was unexpectedly evicted", page0Rune)
	}
	if df.HasGlyph(page1Rune) {
		t.Fatalf("LRU page 1 rune %q should have been evicted", page1Rune)
	}
	if revAfter := df.PageRevision(1); revAfter <= p1RevBefore {
		t.Fatalf("PageRevision(1) did not advance after eviction: before=%d after=%d", p1RevBefore, revAfter)
	}
	p1SrcAfter, ok := df.PageImageSource(1)
	if !ok || p1SrcAfter.Version <= p1SrcBefore.Version {
		t.Fatalf("PageImageSource(1).Version did not advance: before=%d after=%d ok=%v", p1SrcBefore.Version, p1SrcAfter.Version, ok)
	}

	// Re-rasterizing the evicted rune on demand must succeed seamlessly and draw valid pixels.
	d := &core.Drawing{}
	df.Draw(d, string(page1Rune), 0, 0, text.SDFOptions{Size: 24, Color: core.RGB(0xffffff)})
	if !df.HasGlyph(page1Rune) {
		t.Fatalf("evicted rune %q was not re-rasterized on Draw", page1Rune)
	}
	if len(glyphImages(d)) != 1 {
		t.Fatalf("Draw(re-rasterized %q) emitted %d images, want 1", page1Rune, len(glyphImages(d)))
	}
}

func TestDynamicSDFFontConcurrentRaceSafety(t *testing.T) {
	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 32,
		Spread:    4,
		PageSize:  128,
		MaxPages:  2,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}

	samples := []string{
		"Alpha Beta Gamma",
		"Delta Epsilon Zeta",
		"0123456789 !@#$%",
		"AV WA To LT VY",
		"Quick brown fox jumps",
		"Lazy dog 987654",
	}

	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for iter := range 25 {
				s := samples[(id+iter)%len(samples)]
				_ = df.Measure(s, text.SDFOptions{Size: 18})
				_ = df.Layout(s, 0, 0, text.SDFOptions{Size: 18, MaxWidth: 120})
				d := &core.Drawing{}
				df.Draw(d, s, 0, 0, text.SDFOptions{Size: 18, Color: core.RGB(0xffffff)})
				_ = df.AppendWorldQuads(nil, text.WorldView{}, text.WorldText{Text: s, Size: 0.4})
				_ = df.Kerning('A', 'V')
				if df.PageCount() > 0 {
					_ = df.PageRevision(0)
					_ = df.PageImage(0)
					_, _ = df.PageImageSource(0)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestDynamicSDFFontGuardsAndEdgeCases(t *testing.T) {
	// Invalid / empty font bytes.
	if _, err := text.NewDynamicSDFFont(nil, text.DynamicSDFConfig{}); err == nil {
		t.Fatal("nil font bytes succeeded, want error")
	}
	if _, err := text.NewDynamicSDFFont([]byte("garbage"), text.DynamicSDFConfig{}); err == nil {
		t.Fatal("invalid font bytes succeeded, want error")
	}
	if _, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{Fallbacks: [][]byte{[]byte("bad")}}); err == nil {
		t.Fatal("invalid fallback bytes succeeded, want error")
	}

	// Zero/negative defaults and huge OOM clamps.
	dfDefault, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: -10,
		Spread:    0,
		PageSize:  -5,
		MaxPages:  0,
	})
	if err != nil {
		t.Fatalf("defaults config failed: %v", err)
	}
	cfg := dfDefault.Config()
	if cfg.GlyphSize != text.DefaultDynamicSDFGlyphSize || cfg.Spread != text.DefaultDynamicSDFSpread ||
		cfg.PageSize != text.DefaultDynamicSDFPageSize || cfg.MaxPages != text.DefaultDynamicSDFMaxPages {
		t.Fatalf("defaulted config = %+v", cfg)
	}

	dfClamped, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 1 << 20,
		Spread:    1 << 20,
		PageSize:  1 << 30,
		MaxPages:  1 << 20,
	})
	if err != nil {
		t.Fatalf("clamped config failed: %v", err)
	}
	cl := dfClamped.Config()
	if cl.GlyphSize != text.MaxDynamicSDFGlyphSize || cl.Spread != text.MaxDynamicSDFSpread ||
		cl.PageSize != text.MaxDynamicSDFPageSize || cl.MaxPages != text.MaxDynamicSDFMaxPages {
		t.Fatalf("clamped config = %+v", cl)
	}

	// NaN / Inf / negative sizes and alphas must not panic or draw.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, bad := range []text.SDFOptions{
		{Size: nan},
		{Size: inf},
		{Size: -1},
		{Alpha: nan},
		{Alpha: -0.5},
	} {
		d := &core.Drawing{}
		dfDefault.Draw(d, "Hi", 0, 0, bad)
		if len(d.Ops) != 0 {
			t.Fatalf("Draw with bad opts %+v emitted %d ops, want 0", bad, len(d.Ops))
		}
	}
	if sz := dfDefault.Measure("Hi", text.SDFOptions{Size: nan}); sz != (core.Size{}) {
		t.Fatalf("Measure(NaN) = %+v, want zero", sz)
	}

	// FallbackNotdef renders .notdef for missing runes and upgrades cleanly after AddFallback.
	dfNotdef, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize:      32,
		Spread:         4,
		PageSize:       256,
		FallbackNotdef: true,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont(notdef): %v", err)
	}
	pl := dfNotdef.Layout("★☆", 0, 0, text.SDFOptions{Size: 24})
	if len(pl) != 2 {
		t.Fatalf("FallbackNotdef placements for 2 missing runes = %d, want 2", len(pl))
	}
	// Shared .notdef cell: both missing runes reuse the same atlas rectangle!
	if pl[0].Glyph.Frame.X != pl[1].Glyph.Frame.X || pl[0].Glyph.Frame.Y != pl[1].Glyph.Frame.Y {
		t.Fatalf("expected shared .notdef atlas frame, got %+v vs %+v", pl[0].Glyph.Frame, pl[1].Glyph.Frame)
	}
	starTTF := buildTestTTF(t, []synthGlyphSpec{{r: '★', xMin: 50, yMin: 50, xMax: 650, yMax: 650, adv: 700}}, nil)
	if err := dfNotdef.AddFallback(starTTF); err != nil {
		t.Fatalf("AddFallback(starTTF): %v", err)
	}
	plAfter := dfNotdef.Layout("★", 0, 0, text.SDFOptions{Size: 24})
	if len(plAfter) != 1 || (plAfter[0].Glyph.Frame.X == pl[0].Glyph.Frame.X && plAfter[0].Glyph.Frame.Y == pl[0].Glyph.Frame.Y) {
		t.Fatalf("expected '★' to upgrade from .notdef to fallback glyph after AddFallback")
	}

	// Oversized glyph larger than PageSize must scale down or skip cleanly without infinite eviction loop.
	hugeTTF := buildTestTTF(t, []synthGlyphSpec{
		{r: 'G', xMin: 0, yMin: 0, xMax: 3000, yMax: 3000, adv: 3100},
	}, nil)
	dfScaleDown, err := text.NewDynamicSDFFont(hugeTTF, text.DynamicSDFConfig{
		GlyphSize: 64,
		Spread:    4,
		PageSize:  48,
		MaxPages:  1,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont(hugeTTF scale down): %v", err)
	}
	if got := dfScaleDown.EnsureRunes('G'); got != 1 {
		t.Fatalf("EnsureRunes(oversized 'G') = %d, want 1", got)
	}
	if dfScaleDown.EvictionCount() != 0 {
		t.Fatalf("oversized glyph caused %d evictions, want 0", dfScaleDown.EvictionCount())
	}

	// Extreme case where 2*Spread >= PageSize (impossible to fit even 1px ink): must skip ink cleanly with 0 evictions.
	dfSkipInk, err := text.NewDynamicSDFFont(gobold.TTF, text.DynamicSDFConfig{
		GlyphSize: 48,
		Spread:    8,
		PageSize:  12,
		MaxPages:  1,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont(skip ink): %v", err)
	}
	sz := dfSkipInk.Measure("AB", text.SDFOptions{Size: 24})
	if sz.Width <= 0 {
		t.Fatalf("expected positive advance width even when ink is skipped, got %+v", sz)
	}
	if dfSkipInk.EvictionCount() != 0 {
		t.Fatalf("impossible page size caused %d evictions, want 0", dfSkipInk.EvictionCount())
	}
}
