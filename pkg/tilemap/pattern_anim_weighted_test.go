package tilemap_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func allD4Flags() []uint32 {
	return []uint32{
		0,
		tilemap.FlipHorizontal,
		tilemap.FlipVertical,
		tilemap.FlipDiagonal,
		tilemap.FlipHorizontal | tilemap.FlipVertical,
		tilemap.FlipDiagonal | tilemap.FlipHorizontal,
		tilemap.FlipDiagonal | tilemap.FlipVertical,
		tilemap.FlipDiagonal | tilemap.FlipHorizontal | tilemap.FlipVertical,
	}
}

func patternsEqual(a, b *tilemap.TilePattern) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Name == b.Name && a.Width == b.Width && a.Height == b.Height && slices.Equal(a.Cells, b.Cells)
}

func applyPointD4(p core.Point, flags uint32, w, h float32) core.Point {
	x, y := float32(p.X), float32(p.Y)
	if flags&tilemap.FlipDiagonal != 0 {
		x, y = y, x
	}
	if flags&tilemap.FlipHorizontal != 0 {
		x = w - x
	}
	if flags&tilemap.FlipVertical != 0 {
		y = h - y
	}
	return core.Point{X: core.Points(x), Y: core.Points(y)}
}

func TestTilePatternD4GroupAxioms(t *testing.T) {
	// 4x2 sparse pattern covering all 8 D4 flip states and distinct GIDs + Alt IDs.
	orig := &tilemap.TilePattern{
		Name:   "all_d4",
		Width:  4,
		Height: 2,
	}
	for i, flags := range allD4Flags() {
		orig.Cells = append(orig.Cells, tilemap.TilePatternCell{
			X:   i % 4,
			Y:   i / 4,
			GID: uint32(10+i) | flags,
			Alt: i % 3,
		})
	}
	// Make it sparse by omitting one cell and testing a non-square 3x2 pattern too.
	sparse := &tilemap.TilePattern{
		Name:   "sparse_3x2",
		Width:  3,
		Height: 2,
		Cells: []tilemap.TilePatternCell{
			{X: 0, Y: 0, GID: 1 | tilemap.FlipDiagonal, Alt: 1},
			{X: 2, Y: 0, GID: 2 | tilemap.FlipDiagonal | tilemap.FlipHorizontal, Alt: 2},
			{X: 1, Y: 1, GID: 3 | tilemap.FlipDiagonal | tilemap.FlipVertical, Alt: 0},
			{X: 2, Y: 1, GID: 4 | tilemap.FlipDiagonal | tilemap.FlipHorizontal | tilemap.FlipVertical, Alt: 3},
		},
	}

	for _, pat := range []*tilemap.TilePattern{orig, sparse} {
		snap := pat.Clone()
		if !patternsEqual(pat.FlipH().FlipH(), snap) {
			t.Fatalf("%s: FlipH^2 != identity", pat.Name)
		}
		if !patternsEqual(pat.FlipV().FlipV(), snap) {
			t.Fatalf("%s: FlipV^2 != identity", pat.Name)
		}
		if !patternsEqual(pat.RotateCW().RotateCW().RotateCW().RotateCW(), snap) {
			t.Fatalf("%s: RotateCW^4 != identity", pat.Name)
		}
		if !patternsEqual(pat.RotateCCW().RotateCCW().RotateCCW().RotateCCW(), snap) {
			t.Fatalf("%s: RotateCCW^4 != identity", pat.Name)
		}
		if !patternsEqual(pat.RotateCW().RotateCCW(), snap) {
			t.Fatalf("%s: RotateCW*RotateCCW != identity", pat.Name)
		}
		if !patternsEqual(pat.RotateCCW().RotateCW(), snap) {
			t.Fatalf("%s: RotateCCW*RotateCW != identity", pat.Name)
		}
		if !patternsEqual(pat.FlipH().FlipV(), pat.RotateCW().RotateCW()) {
			t.Fatalf("%s: FlipH+FlipV != RotateCW^2", pat.Name)
		}
		if !patternsEqual(pat.FlipV().FlipH(), pat.RotateCW().RotateCW()) {
			t.Fatalf("%s: FlipV+FlipH != RotateCW^2", pat.Name)
		}
		if !patternsEqual(pat.FlipH().RotateCW(), pat.RotateCW().FlipV()) {
			t.Fatalf("%s: FlipH then RotateCW != RotateCW then FlipV", pat.Name)
		}
		if !patternsEqual(pat.RotateCW().FlipH(), pat.FlipV().RotateCW()) {
			t.Fatalf("%s: RotateCW then FlipH != FlipV then RotateCW", pat.Name)
		}
		// Original pattern must never be mutated.
		if !patternsEqual(pat, snap) {
			t.Fatalf("%s: transform mutated original pattern", pat.Name)
		}
	}

	// Verify geometric point-level D4 equivalence for every initial flag and every pattern transform.
	probe := core.Point{X: 3, Y: 5}
	const sz float32 = 16
	ops := []struct {
		name    string
		fn      func(*tilemap.TilePattern) *tilemap.TilePattern
		opFlags uint32
	}{
		{"FlipH", (*tilemap.TilePattern).FlipH, tilemap.FlipHorizontal},
		{"FlipV", (*tilemap.TilePattern).FlipV, tilemap.FlipVertical},
		{"RotateCW", (*tilemap.TilePattern).RotateCW, tilemap.FlipDiagonal | tilemap.FlipHorizontal},
		{"RotateCCW", (*tilemap.TilePattern).RotateCCW, tilemap.FlipDiagonal | tilemap.FlipVertical},
	}
	for _, initFlags := range allD4Flags() {
		single := &tilemap.TilePattern{
			Width:  1,
			Height: 1,
			Cells:  []tilemap.TilePatternCell{{X: 0, Y: 0, GID: 7 | initFlags, Alt: 2}},
		}
		for _, op := range ops {
			got := op.fn(single)
			if len(got.Cells) != 1 || got.Cells[0].GID&tilemap.TileIDMask != 7 || got.Cells[0].Alt != 2 {
				t.Fatalf("op=%s init=%#x corrupted tile/alt: %+v", op.name, initFlags, got.Cells)
			}
			gotFlags := got.Cells[0].GID & tilemap.FlipMask
			wantPt := applyPointD4(applyPointD4(probe, initFlags, sz, sz), op.opFlags, sz, sz)
			gotPt := applyPointD4(probe, gotFlags, sz, sz)
			if gotPt != wantPt {
				t.Fatalf("op=%s initFlags=%#x -> gotFlags=%#x: point %v != want %v", op.name, initFlags, gotFlags, gotPt, wantPt)
			}
		}
	}

	// Nil and empty pattern edge cases.
	var nilPat *tilemap.TilePattern
	if nilPat.FlipH() != nil || nilPat.FlipV() != nil || nilPat.RotateCW() != nil || nilPat.RotateCCW() != nil || nilPat.Clone() != nil || !nilPat.Empty() {
		t.Fatal("nil TilePattern methods did not return nil/empty")
	}
	empty := &tilemap.TilePattern{Name: "empty", Width: 3, Height: 2}
	if rot := empty.RotateCW(); rot.Width != 2 || rot.Height != 3 || !rot.Empty() {
		t.Fatalf("empty RotateCW = %+v, want 2x3 empty", rot)
	}
}

func makePatternTestTileset(t *testing.T) (*tilemap.Tileset, map[string]image.Image) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 16))
	for i := range 4 {
		c := color.RGBA{R: uint8(40 + i*50), G: uint8(200 - i*40), B: uint8(80 + i*30), A: 255}
		for y := range 16 {
			for x := range 16 {
				img.SetRGBA(i*16+x, y, c)
			}
		}
	}
	src := core.ImageSource{URI: "tiles.png", Pixels: img}
	ts := tilemap.NewGridTileset(1, src, 16, 16, 4, 4)
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: {
			1: {Alt: 1, FlipFlags: tilemap.FlipHorizontal},
			2: {Alt: 2, FlipFlags: tilemap.FlipVertical},
		},
		1: {
			1: {Alt: 1, FlipFlags: tilemap.FlipDiagonal},
		},
	}
	return ts, map[string]image.Image{"tiles.png": img}
}

func TestTilePatternCopyAndSetDenseAndChunked(t *testing.T) {
	ts, imgs := makePatternTestTileset(t)

	// --- Dense layer ---
	dense := tilemap.New(8, 6, 16, 16, ts)
	dense.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("main", 8, 6, nil)}
	// Build an L-shaped 3x2 source pattern at (1, 1) leaving (2, 1) and (1, 2) empty.
	dense.SetTileAlt(0, 1, 1, 1|tilemap.FlipDiagonal, 1)
	dense.SetTileAlt(0, 3, 1, 2|tilemap.FlipHorizontal, 1)
	dense.SetTileAlt(0, 2, 2, 3|tilemap.FlipVertical, 0)
	dense.SetTileAlt(0, 3, 2, 4, 0)

	// Pre-populate target region with sentinel tile 4 to verify sparse gaps stay untouched.
	dense.SetTile(0, 5, 2, 4)
	dense.SetTile(0, 4, 3, 4)

	if _, _, err := dense.CacheStaticLayer(0, imgs); err != nil {
		t.Fatalf("CacheStaticLayer: %v", err)
	}
	cache := dense.LayerCache(0)
	if cache == nil || cache.Dirty {
		t.Fatal("fresh dense LayerCache should be present and clean")
	}

	type changeEv struct {
		layer, col, row  int
		oldCell, newCell tilemap.TileCell
	}
	var events []changeEv
	dense.OnTileChange(func(layerIndex, col, row int, oldCell, newCell tilemap.TileCell) {
		events = append(events, changeEv{layerIndex, col, row, oldCell, newCell})
	})

	rectPat := dense.CopyRect(0, 1, 1, 3, 2)
	if rectPat.Width != 3 || rectPat.Height != 2 || len(rectPat.Cells) != 4 {
		t.Fatalf("CopyRect = %+v", rectPat)
	}
	// CopyPattern with duplicates and an empty coordinate must yield the same normalized pattern.
	arbPat := dense.CopyPattern(0, [][2]int{
		{3, 2}, {1, 1}, {2, 1}, {1, 1}, {3, 1}, {2, 2},
	})
	if !patternsEqual(arbPat, rectPat) {
		t.Fatalf("CopyPattern = %+v, want %+v", arbPat, rectPat)
	}

	// Transform: FlipH -> RotateCW and stamp at (4, 1) (size becomes 2x3: cols 4..5, rows 1..3).
	xf := rectPat.FlipH().RotateCW()
	revBefore := dense.TileRevision()
	dense.SetPattern(0, 4, 1, xf)

	if !cache.Dirty {
		t.Fatal("SetPattern did not invalidate dense layer static cache")
	}
	if dense.TileRevision() == revBefore {
		t.Fatal("SetPattern did not advance TileRevision")
	}
	var edited [][2]int
	if _, ok := dense.TileChangesSince(revBefore, func(col, row int) {
		edited = append(edited, [2]int{col, row})
	}); !ok || len(edited) != len(xf.Cells) {
		t.Fatalf("TileChangesSince edited=%v ok=%v, want %d cells", edited, ok, len(xf.Cells))
	}
	if len(events) != len(xf.Cells) {
		t.Fatalf("OnTileChange fired %d times, want %d", len(events), len(xf.Cells))
	}
	for _, c := range xf.Cells {
		got := dense.TileCellAt(0, 4+c.X, 1+c.Y)
		want := tilemap.TileCell{GID: c.GID, Alt: c.Alt}
		if got != want {
			t.Fatalf("dense cell (%d,%d) = %+v, want %+v", 4+c.X, 1+c.Y, got, want)
		}
	}
	// Verify sparse gap cells still hold sentinel tile 4.
	if _, occupied := xf.CellAt(1, 1); !occupied {
		if got := dense.TileAt(0, 5, 2); got != 4 {
			t.Fatalf("sparse gap (5,2) overwritten with %d, want 4", got)
		}
	}

	// Re-stamping the exact same pattern must be a no-op (no OnTileChange, no TileRevision bump).
	events = events[:0]
	revSame := dense.TileRevision()
	dense.SetPattern(0, 4, 1, xf)
	if len(events) != 0 || dense.TileRevision() != revSame {
		t.Fatalf("idempotent SetPattern fired %d events and bumped rev %d->%d", len(events), revSame, dense.TileRevision())
	}

	// Out-of-bounds dense cells clip cleanly without panicking.
	dense.SetPattern(0, 7, 5, xf)

	// --- Chunked layer (including negative coordinates and per-chunk cache isolation) ---
	chunked := tilemap.NewInfinite(16, 16, ts)
	chunked.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
	chunked.SetTileAlt(0, -3, -2, 1|tilemap.FlipDiagonal, 1)
	chunked.SetTileAlt(0, -1, -2, 2|tilemap.FlipHorizontal, 1)
	chunked.SetTileAlt(0, -2, -1, 3|tilemap.FlipVertical, 0)
	// Populate an untouched chunk (2, 2) and cache both (0, 0) and (2, 2).
	chunked.SetTile(0, 0, 0, 1)
	chunked.SetTile(0, 8, 8, 2)
	cTarget, err := chunked.CacheStaticChunk(0, tilemap.ChunkCoord{X: 0, Y: 0}, imgs)
	if err != nil {
		t.Fatalf("CacheStaticChunk(0,0): %v", err)
	}
	cClean, err := chunked.CacheStaticChunk(0, tilemap.ChunkCoord{X: 2, Y: 2}, imgs)
	if err != nil {
		t.Fatalf("CacheStaticChunk(2,2): %v", err)
	}

	var chunkEvents []changeEv
	chunked.OnTileChange(func(layerIndex, col, row int, oldCell, newCell tilemap.TileCell) {
		chunkEvents = append(chunkEvents, changeEv{layerIndex, col, row, oldCell, newCell})
	})

	cPat := chunked.CopyRect(0, -3, -2, 3, 2)
	if len(cPat.Cells) != 3 {
		t.Fatalf("chunked CopyRect len = %d, want 3", len(cPat.Cells))
	}
	cRot := cPat.FlipV().RotateCW()
	cRev := chunked.TileRevision()
	// Stamp across chunk boundary into chunk (0, 0) and (-1, 0).
	chunked.SetPattern(0, -1, 0, cRot)

	if !cTarget.Dirty {
		t.Fatal("SetPattern did not invalidate affected chunk (0,0) cache")
	}
	if cClean.Dirty {
		t.Fatal("SetPattern wrongly dirtied untouched chunk (2,2) cache")
	}
	if chunked.TileRevision() == cRev {
		t.Fatal("chunked SetPattern did not advance TileRevision")
	}
	if len(chunkEvents) != len(cRot.Cells) {
		t.Fatalf("chunked OnTileChange count = %d, want %d", len(chunkEvents), len(cRot.Cells))
	}
	for _, c := range cRot.Cells {
		got := chunked.TileCellAt(0, -1+c.X, 0+c.Y)
		want := tilemap.TileCell{GID: c.GID, Alt: c.Alt}
		if got != want {
			t.Fatalf("chunked cell (%d,%d) = %+v, want %+v", -1+c.X, c.Y, got, want)
		}
	}

	// Alt-only change on chunked layer must also invalidate that chunk's cache.
	cTarget2, err := chunked.CacheStaticChunk(0, tilemap.ChunkCoord{X: 2, Y: 2}, imgs)
	if err != nil {
		t.Fatalf("recache (2,2): %v", err)
	}
	chunked.SetPattern(0, 8, 8, &tilemap.TilePattern{
		Width: 1, Height: 1,
		Cells: []tilemap.TilePatternCell{{X: 0, Y: 0, GID: 2, Alt: 1}},
	})
	if !cTarget2.Dirty {
		t.Fatal("alt-only SetPattern on chunked layer did not invalidate chunk cache")
	}
	if got := chunked.TileCellAt(0, 8, 8); got != (tilemap.TileCell{GID: 2, Alt: 1}) {
		t.Fatalf("alt-only chunked cell = %+v, want GID 2 Alt 1", got)
	}
}

func TestTilePatternBulkEditRectTracking(t *testing.T) {
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "t.png"}, 16, 16, 4, 4)
	m := tilemap.New(40, 40, 16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("bg", 40, 40, nil)}

	// Pattern with > 1024 cells triggers bulk rect edit tracking.
	big := &tilemap.TilePattern{Width: 35, Height: 35}
	for y := range 35 {
		for x := range 35 {
			big.Cells = append(big.Cells, tilemap.TilePatternCell{X: x, Y: y, GID: 1})
		}
	}
	rev := m.TileRevision()
	m.SetPattern(0, 2, 3, big)
	if _, ok := m.TileChangesSince(rev, nil); ok {
		t.Fatal("expected TileChangesSince ok=false after >1024-cell SetPattern")
	}
	var rects [][4]int
	if _, ok := m.TileRectChangesSince(rev, func(col, row, w, h int) {
		rects = append(rects, [4]int{col, row, w, h})
	}); !ok || len(rects) != 1 || rects[0] != ([4]int{2, 3, 35, 35}) {
		t.Fatalf("TileRectChangesSince = %v, ok=%v, want [[2 3 35 35]]", rects, ok)
	}
}

func TestTilePatternYAMLRoundTripAndErrors(t *testing.T) {
	// Deliberately provide unsorted cells; EncodePatternYAML must sort canonically without mutating input.
	pat := &tilemap.TilePattern{
		Name:   "room_stamp",
		Width:  3,
		Height: 2,
		Cells: []tilemap.TilePatternCell{
			{X: 2, Y: 1, GID: 9 | tilemap.FlipDiagonal | tilemap.FlipVertical, Alt: 2},
			{X: 0, Y: 0, GID: 5 | tilemap.FlipHorizontal, Alt: 1},
			{X: 1, Y: 0, GID: 6},
		},
	}
	enc1, err := tilemap.EncodePatternYAML(pat)
	if err != nil {
		t.Fatalf("EncodePatternYAML: %v", err)
	}
	if !strings.HasPrefix(string(enc1), tilemap.PatternSchemaComment+"\n") {
		t.Fatalf("missing schema comment header:\n%s", enc1)
	}
	// Original slice order must stay untouched.
	if pat.Cells[0].X != 2 || pat.Cells[0].Y != 1 {
		t.Fatal("EncodePatternYAML mutated caller's Cells slice")
	}
	dec, err := tilemap.DecodePatternYAML(enc1)
	if err != nil {
		t.Fatalf("DecodePatternYAML: %v", err)
	}
	enc2, err := tilemap.EncodePatternYAML(dec)
	if err != nil {
		t.Fatalf("re-EncodePatternYAML: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}
	// Check decoded cells are in canonical (Y, X) order and preserve all flags + Alt.
	wantCells := []tilemap.TilePatternCell{
		{X: 0, Y: 0, GID: 5 | tilemap.FlipHorizontal, Alt: 1},
		{X: 1, Y: 0, GID: 6},
		{X: 2, Y: 1, GID: 9 | tilemap.FlipDiagonal | tilemap.FlipVertical, Alt: 2},
	}
	if !slices.Equal(dec.Cells, wantCells) {
		t.Fatalf("decoded cells = %+v, want %+v", dec.Cells, wantCells)
	}

	// Empty 0x0 pattern round-trips cleanly.
	emptyEnc, err := tilemap.EncodePatternYAML(&tilemap.TilePattern{})
	if err != nil {
		t.Fatalf("EncodePatternYAML empty: %v", err)
	}
	emptyDec, err := tilemap.DecodePatternYAML(emptyEnc)
	if err != nil || emptyDec.Width != 0 || emptyDec.Height != 0 || len(emptyDec.Cells) != 0 {
		t.Fatalf("DecodePatternYAML empty = %+v, %v", emptyDec, err)
	}

	// Invalid YAML documents must fail with located *loaderr.Error.
	badCases := []struct {
		name      string
		yaml      string
		wantField string
		wantSub   string
	}{
		{"empty", "   \n", "", "empty document"},
		{"trailing doc", "version: 1\nwidth: 1\nheight: 1\n---\nversion: 1\n", "", "trailing"},
		{"unknown top field", "version: 1\nwidth: 1\nheight: 1\nbonus: true\n", "", "bonus"},
		{"unknown cell field", "version: 1\nwidth: 1\nheight: 1\ncells:\n  - x: 0\n    \"y\": 0\n    gid: 1\n    extra: 1\n", "", "extra"},
		{"wrong version", "version: 2\nwidth: 1\nheight: 1\n", "version", "unsupported version"},
		{"negative width", "version: 1\nwidth: -1\nheight: 1\n", "width", "negative"},
		{"negative height", "version: 1\nwidth: 1\nheight: -2\n", "height", "negative"},
		{"x out of bounds", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 2, \"y\": 0, gid: 1}\n", "cells[0].x", "outside width"},
		{"y out of bounds", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, \"y\": 2, gid: 1}\n", "cells[0].y", "outside height"},
		{"zero gid", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, \"y\": 0, gid: 0}\n", "cells[0].gid", "invalid gid"},
		{"gid above TileIDMask", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, \"y\": 0, gid: 268435456}\n", "cells[0].gid", "invalid gid"},
		{"gid with flip bits", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, \"y\": 0, gid: 2147483649}\n", "cells[0].gid", "invalid gid"},
		{"missing width", "version: 1\nheight: 2\n", "width", "missing required width"},
		{"null width", "version: 1\nwidth: null\nheight: 2\n", "width", "missing required width"},
		{"missing height", "version: 1\nwidth: 2\n", "height", "missing required height"},
		{"null height", "version: 1\nwidth: 2\nheight: null\n", "height", "missing required height"},
		{"missing cell x", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {\"y\": 0, gid: 1}\n", "cells[0].x", "missing required x"},
		{"null cell x", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: null, \"y\": 0, gid: 1}\n", "cells[0].x", "missing required x"},
		{"missing cell y", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, gid: 1}\n", "cells[0].y", "missing required y"},
		{"null cell y", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, \"y\": null, gid: 1}\n", "cells[0].y", "missing required y"},
		{"negative alt", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 0, \"y\": 0, gid: 1, alt: -1}\n", "cells[0].alt", "negative alt"},
		{"duplicate coord", "version: 1\nwidth: 2\nheight: 2\ncells:\n  - {x: 1, \"y\": 1, gid: 1}\n  - {x: 1, \"y\": 1, gid: 2}\n", "cells[1]", "duplicates"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := tilemap.DecodePatternYAML(data)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("DecodePatternYAML error = %v, want substring %q", err, tc.wantSub)
			}
			if tc.wantField != "" {
				loaderrtest.ExpectField(t, loaderr.WithFile(err, "sample.pattern.yaml"), "sample.pattern.yaml", data, tc.wantField)
			}
		})
	}
}

func TestTileAnimationPlaybackControls(t *testing.T) {
	frames := []tilemap.TileAnimFrame{
		{TileID: 10, Duration: 100 * time.Millisecond},
		{TileID: 11, Duration: 200 * time.Millisecond},
		{TileID: 12, Duration: 100 * time.Millisecond},
	}

	// Zero-value SpeedScale plays at 1.0x (backward compatibility).
	a := &tilemap.TileAnimation{Frames: frames}
	if a.Duration() != 400*time.Millisecond {
		t.Fatalf("Duration = %v, want 400ms", a.Duration())
	}
	if a.CurrentTileID() != 10 || a.TileIDAt(0) != 10 {
		t.Fatalf("initial tile = %d / %d, want 10", a.CurrentTileID(), a.TileIDAt(0))
	}
	a.Update(100 * time.Millisecond)
	if a.CurrentTileID() != 11 || a.Index() != 1 || a.TileIDAt(0) != 11 {
		t.Fatalf("after 100ms: id=%d idx=%d at0=%d, want 11/1/11", a.CurrentTileID(), a.Index(), a.TileIDAt(0))
	}
	if a.TileIDAt(200*time.Millisecond) != 12 || a.TileIDAt(-50*time.Millisecond) != 10 || a.TileIDAt(400*time.Millisecond) != 11 {
		t.Fatalf("TileIDAt offsets wrong: +200ms=%d -50ms=%d +400ms=%d", a.TileIDAt(200*time.Millisecond), a.TileIDAt(-50*time.Millisecond), a.TileIDAt(400*time.Millisecond))
	}

	// SpeedScale 2.0 advances twice as fast; 0.5 advances half as fast.
	fast := &tilemap.TileAnimation{Frames: frames, SpeedScale: 2.0}
	fast.Update(50 * time.Millisecond) // effective 100ms -> frame 1 (TileID 11)
	if fast.CurrentTileID() != 11 {
		t.Fatalf("SpeedScale=2 after 50ms: got %d, want 11", fast.CurrentTileID())
	}
	slow := &tilemap.TileAnimation{Frames: frames, SpeedScale: 0.5}
	slow.Update(150 * time.Millisecond) // effective 75ms -> still frame 0 (TileID 10)
	if slow.CurrentTileID() != 10 {
		t.Fatalf("SpeedScale=0.5 after 150ms: got %d, want 10", slow.CurrentTileID())
	}
	slow.Update(100 * time.Millisecond) // effective +50ms = 125ms -> frame 1 (TileID 11)
	if slow.CurrentTileID() != 11 {
		t.Fatalf("SpeedScale=0.5 after 250ms: got %d, want 11", slow.CurrentTileID())
	}

	// Paused halts Update, but Seek still works.
	p := &tilemap.TileAnimation{Frames: frames, Paused: true}
	p.Update(250 * time.Millisecond)
	if p.CurrentTileID() != 10 {
		t.Fatalf("Paused Update advanced to %d", p.CurrentTileID())
	}
	p.Seek(350 * time.Millisecond)
	if p.CurrentTileID() != 12 || p.Index() != 2 {
		t.Fatalf("Seek(350ms) while paused = (%d, %d), want (12, 2)", p.CurrentTileID(), p.Index())
	}
	p.Seek(-50 * time.Millisecond) // wraps to 350ms -> TileID 12
	if p.CurrentTileID() != 12 {
		t.Fatalf("Seek(-50ms) = %d, want 12", p.CurrentTileID())
	}
	p.Seek(950 * time.Millisecond) // 950 % 400 = 150ms -> TileID 11
	if p.CurrentTileID() != 11 {
		t.Fatalf("Seek(950ms) = %d, want 11", p.CurrentTileID())
	}
	p.Paused = false
	p.Update(150 * time.Millisecond) // 150 + 150 = 300ms -> TileID 12
	if p.CurrentTileID() != 12 {
		t.Fatalf("unpaused Update from Seek = %d, want 12", p.CurrentTileID())
	}

	// Edge cases: negative/zero/huge dt, negative/NaN/Inf SpeedScale, empty and zero-duration frames.
	for _, badScale := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		b := &tilemap.TileAnimation{Frames: frames, SpeedScale: badScale}
		b.Update(150 * time.Millisecond)
		if b.CurrentTileID() != 10 || b.Index() != 0 {
			t.Fatalf("bad SpeedScale=%v advanced animation to id=%d idx=%d", badScale, b.CurrentTileID(), b.Index())
		}
	}
	edge := &tilemap.TileAnimation{Frames: frames}
	edge.Update(-50 * time.Millisecond)
	edge.Update(0)
	if edge.CurrentTileID() != 10 {
		t.Fatalf("non-positive dt changed frame to %d", edge.CurrentTileID())
	}
	edge.Update(10000 * time.Hour) // huge dt must wrap cleanly
	if edge.CurrentTileID() != 10 && edge.CurrentTileID() != 11 && edge.CurrentTileID() != 12 {
		t.Fatalf("huge dt produced invalid TileID %d", edge.CurrentTileID())
	}

	empty := &tilemap.TileAnimation{}
	empty.Update(100 * time.Millisecond)
	empty.Seek(100 * time.Millisecond)
	if empty.Duration() != 0 || empty.CurrentTileID() != 0 || empty.TileIDAt(50*time.Millisecond) != 0 {
		t.Fatal("empty animation returned non-zero")
	}
	zeroDur := &tilemap.TileAnimation{Frames: []tilemap.TileAnimFrame{{TileID: 7, Duration: 0}}}
	zeroDur.Update(100 * time.Millisecond)
	zeroDur.Seek(100 * time.Millisecond)
	if zeroDur.Duration() != 0 || zeroDur.CurrentTileID() != 7 || zeroDur.TileIDAt(50*time.Millisecond) != 7 {
		t.Fatal("zero-duration animation failed")
	}

	// Zero-alloc check for TileAnimation hot methods.
	allocs := testing.AllocsPerRun(100, func() {
		a.Update(16 * time.Millisecond)
		_ = a.TileIDAt(123 * time.Millisecond)
		_ = a.Duration()
		a.Seek(50 * time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("TileAnimation methods allocated %v times/run, want 0", allocs)
	}
}

func extractOpFrameCols(d *core.Drawing) []int {
	var cols []int
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawImage:
			cols = append(cols, int(op.X1)/16)
		case core.DrawAtlas:
			for _, sp := range d.AtlasSprites(op) {
				cols = append(cols, int(sp.Rect.Origin.X)/16)
			}
		}
	}
	return cols
}

func TestTileAnimationRandomStartAllDrawPathsAndZeroAllocs(t *testing.T) {
	makeAnimTS := func(randomStart bool) *tilemap.Tileset {
		ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "anim.png"}, 16, 16, 4, 4)
		ts.Animations = map[uint32]*tilemap.TileAnimation{
			0: {
				RandomStart: randomStart,
				Frames: []tilemap.TileAnimFrame{
					{TileID: 0, Duration: 100 * time.Millisecond},
					{TileID: 1, Duration: 100 * time.Millisecond},
					{TileID: 2, Duration: 100 * time.Millisecond},
					{TileID: 3, Duration: 100 * time.Millisecond},
				},
			},
		}
		return ts
	}

	checkStaggered := func(t *testing.T, label string, frames []int) {
		t.Helper()
		if len(frames) < 16 {
			t.Fatalf("%s drew only %d tiles", label, len(frames))
		}
		seen := map[int]bool{}
		for _, f := range frames {
			seen[f] = true
		}
		if len(seen) < 2 {
			t.Fatalf("%s rendered all %d tiles on identical frame %v; expected staggered frames", label, len(frames), frames)
		}
	}

	// 1. Dense orthogonal DrawLayer (unbatched & atlas-batched).
	dense := tilemap.New(8, 8, 16, 16, makeAnimTS(true))
	data := make([]uint32, 64)
	for i := range data {
		data[i] = 1
	}
	dense.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("water", 8, 8, data)}
	cam := &tilemap.Camera{X: 64, Y: 64, Width: 128, Height: 128, Zoom: 1}
	d := core.Drawing{Ops: make([]core.DrawOp, 0, 128)}
	dense.DrawLayer(&d, &dense.Layers[0], cam)
	frames1 := extractOpFrameCols(&d)
	checkStaggered(t, "dense DrawLayer", frames1)
	// Deterministic repeat at same timestamp.
	d.Ops = d.Ops[:0]
	dense.DrawLayer(&d, &dense.Layers[0], cam)
	if !slices.Equal(frames1, extractOpFrameCols(&d)) {
		t.Fatal("dense DrawLayer RandomStart was not deterministic")
	}
	// Advancing time shifts every cell's frame by 1 step.
	dense.Update(100 * time.Millisecond)
	d.Ops = d.Ops[:0]
	dense.DrawLayer(&d, &dense.Layers[0], cam)
	framesAfter := extractOpFrameCols(&d)
	for i := range frames1 {
		if framesAfter[i] != (frames1[i]+1)%4 {
			t.Fatalf("dense cell %d after 100ms: frame %d, want %d", i, framesAfter[i], (frames1[i]+1)%4)
		}
	}

	// Atlas-batched dense DrawLayer matches unbatched frames and adds 0 allocs vs lockstep.
	dense.SetAtlasBatching(true)
	d.Ops = d.Ops[:0]
	dense.DrawLayer(&d, &dense.Layers[0], cam)
	if !slices.Equal(framesAfter, extractOpFrameCols(&d)) {
		t.Fatal("atlas-batched dense DrawLayer frames diverged from unbatched")
	}
	denseLock := tilemap.New(8, 8, 16, 16, makeAnimTS(false))
	denseLock.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("water", 8, 8, data)}
	denseLock.SetAtlasBatching(true)
	d.Ops = d.Ops[:0]
	denseLock.DrawLayer(&d, &denseLock.Layers[0], cam)
	allocRand := testing.AllocsPerRun(50, func() {
		d.Ops = d.Ops[:0]
		dense.DrawLayer(&d, &dense.Layers[0], cam)
	})
	allocLock := testing.AllocsPerRun(50, func() {
		d.Ops = d.Ops[:0]
		denseLock.DrawLayer(&d, &denseLock.Layers[0], cam)
	})
	if allocRand != allocLock {
		t.Fatalf("dense DrawLayer RandomStart allocs=%v != lockstep allocs=%v", allocRand, allocLock)
	}

	// 2. Chunked orthogonal drawChunkedLayer (including negative coordinates, batched & unbatched).
	chunked := tilemap.NewInfinite(16, 16, makeAnimTS(true))
	chunked.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("water", 4)}
	chunkedLock := tilemap.NewInfinite(16, 16, makeAnimTS(false))
	chunkedLock.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("water", 4)}
	for r := -4; r < 4; r++ {
		for c := -4; c < 4; c++ {
			chunked.SetTile(0, c, r, 1)
			chunkedLock.SetTile(0, c, r, 1)
		}
	}
	cCam := &tilemap.Camera{X: 0, Y: 0, Width: 128, Height: 128, Zoom: 1}
	d.Ops = d.Ops[:0]
	chunked.DrawLayer(&d, &chunked.Layers[0], cCam)
	cFrames := extractOpFrameCols(&d)
	checkStaggered(t, "drawChunkedLayer", cFrames)
	chunked.SetAtlasBatching(true)
	chunkedLock.SetAtlasBatching(true)
	d.Ops = d.Ops[:0]
	chunked.DrawLayer(&d, &chunked.Layers[0], cCam)
	if !slices.Equal(cFrames, extractOpFrameCols(&d)) {
		t.Fatal("atlas-batched drawChunkedLayer frames diverged from unbatched")
	}
	d.Ops = d.Ops[:0]
	chunkedLock.DrawLayer(&d, &chunkedLock.Layers[0], cCam)
	cAllocRand := testing.AllocsPerRun(50, func() {
		d.Ops = d.Ops[:0]
		chunked.DrawLayer(&d, &chunked.Layers[0], cCam)
	})
	cAllocLock := testing.AllocsPerRun(50, func() {
		d.Ops = d.Ops[:0]
		chunkedLock.DrawLayer(&d, &chunkedLock.Layers[0], cCam)
	})
	if cAllocRand != cAllocLock {
		t.Fatalf("drawChunkedLayer RandomStart allocs=%v != lockstep allocs=%v", cAllocRand, cAllocLock)
	}

	// 3. Projected (isometric) drawProjectedLayer.
	iso := tilemap.New(8, 8, 16, 8, makeAnimTS(true))
	iso.Orientation = tilemap.OrientationIsometric
	iso.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("water", 8, 8, data)}
	isoLock := tilemap.New(8, 8, 16, 8, makeAnimTS(false))
	isoLock.Orientation = tilemap.OrientationIsometric
	isoLock.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("water", 8, 8, data)}
	isoCam := &tilemap.Camera{X: 0, Y: 32, Width: 200, Height: 120, Zoom: 1}
	d.Ops = d.Ops[:0]
	iso.DrawLayer(&d, &iso.Layers[0], isoCam)
	isoFrames := extractOpFrameCols(&d)
	checkStaggered(t, "drawProjectedLayer", isoFrames)
	iso.SetAtlasBatching(true)
	isoLock.SetAtlasBatching(true)
	d.Ops = d.Ops[:0]
	iso.DrawLayer(&d, &iso.Layers[0], isoCam)
	if !slices.Equal(isoFrames, extractOpFrameCols(&d)) {
		t.Fatal("atlas-batched drawProjectedLayer frames diverged from unbatched")
	}
	d.Ops = d.Ops[:0]
	isoLock.DrawLayer(&d, &isoLock.Layers[0], isoCam)
	isoAllocRand := testing.AllocsPerRun(50, func() {
		d.Ops = d.Ops[:0]
		iso.DrawLayer(&d, &iso.Layers[0], isoCam)
	})
	isoAllocLock := testing.AllocsPerRun(50, func() {
		d.Ops = d.Ops[:0]
		isoLock.DrawLayer(&d, &isoLock.Layers[0], isoCam)
	})
	if isoAllocRand != isoAllocLock {
		t.Fatalf("drawProjectedLayer RandomStart allocs=%v != lockstep allocs=%v", isoAllocRand, isoAllocLock)
	}

	// 4. AppendYSortTiles: strictly 0 allocs/op and matches DrawLayer frames.
	buf := make([]tilemap.YSortTile, 0, 64)
	buf = dense.AppendYSortTiles(buf[:0], &dense.Layers[0], cam)
	if len(buf) != 64 {
		t.Fatalf("AppendYSortTiles len = %d, want 64", len(buf))
	}
	d.Ops = d.Ops[:0]
	for i := range buf {
		buf[i].Draw(&d)
	}
	if !slices.Equal(framesAfter, extractOpFrameCols(&d)) {
		t.Fatal("AppendYSortTiles RandomStart frames diverged from DrawLayer")
	}
	ysortAllocs := testing.AllocsPerRun(50, func() {
		buf = dense.AppendYSortTiles(buf[:0], &dense.Layers[0], cam)
	})
	if ysortAllocs != 0 {
		t.Fatalf("AppendYSortTiles with RandomStart allocated %v times/run, want 0", ysortAllocs)
	}
}

func TestTilesetDocV2AnimationAndWeightedAltYAML(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v2.json
version: 2
name: animated_and_weighted
tileWidth: 16
tileHeight: 16
image: tiles/meadow.png
columns: 4
tileCount: 8
tiles:
  - id: 0
    weight: 1.5
    alternatives:
      - alt: 1
        flipH: true
        weight: 3.5
      - alt: 2
        flipV: true
        weight: 0
      - alt: 3
        flipD: true
    animation:
      - tile: 0
        duration: 100ms
      - tile: 1
        duration: 100ms
    animationSpeed: 2
    animationMode: random_start
  - id: 2
    animation:
      - tile: 2
        duration: 150ms
      - tile: 3
        duration: 150ms
    animationSpeed: 0
    animationMode: default
`
	doc, err := tilemap.ParseTileset([]byte(raw))
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	enc1, err := tilemap.EncodeTileset(doc)
	if err != nil {
		t.Fatalf("EncodeTileset: %v", err)
	}
	doc2, err := tilemap.ParseTileset(enc1)
	if err != nil {
		t.Fatalf("re-ParseTileset: %v", err)
	}
	enc2, err := tilemap.EncodeTileset(doc2)
	if err != nil {
		t.Fatalf("re-EncodeTileset: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("TilesetDoc v2 round-trip changed bytes:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}

	// Clone deep-copies AnimationSpeed and alternative Weight.
	cp := doc.Clone()
	*cp.Tiles[0].AnimationSpeed = 99
	*cp.Tiles[0].Alternatives[0].Weight = 99
	if *doc.Tiles[0].AnimationSpeed != 2 || *doc.Tiles[0].Alternatives[0].Weight != 3.5 {
		t.Fatal("TilesetDoc.Clone did not deep-copy AnimationSpeed / alternative Weight")
	}

	// AddTilesetDoc populates runtime TileAnimation and TileAlternative weights cleanly.
	m := tilemap.New(4, 4, 16, 16)
	ts, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{})
	if err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	a0 := ts.Animations[0]
	if a0 == nil || a0.SpeedScale != 2 || a0.Paused || !a0.RandomStart {
		t.Fatalf("tile 0 anim = %+v, want SpeedScale=2 Paused=false RandomStart=true", a0)
	}
	a2 := ts.Animations[2]
	if a2 == nil || !a2.Paused || a2.RandomStart {
		t.Fatalf("tile 2 anim = %+v, want Paused=true RandomStart=false", a2)
	}
	alt1 := ts.TileAlternatives[0][1]
	alt2 := ts.TileAlternatives[0][2]
	alt3 := ts.TileAlternatives[0][3]
	if !alt1.HasProbability || alt1.Probability != 3.5 {
		t.Fatalf("alt 1 weight = (%v, %v), want (3.5, true)", alt1.Probability, alt1.HasProbability)
	}
	if !alt2.HasProbability || alt2.Probability != 0 {
		t.Fatalf("alt 2 weight = (%v, %v), want (0, true)", alt2.Probability, alt2.HasProbability)
	}
	if alt3.HasProbability || alt3.Probability != 0 {
		t.Fatalf("alt 3 omitted weight = (%v, %v), want (0, false)", alt3.Probability, alt3.HasProbability)
	}

	// Validation errors.
	badCases := []struct {
		name      string
		yaml      string
		wantField string
		wantSub   string
	}{
		{
			name:      "v1 refuses animationSpeed",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 2\ntileCount: 2\ntiles:\n  - id: 0\n    animation: [{tile: 0, duration: 100ms}]\n    animationSpeed: 1.5\n",
			wantField: "tiles[0].animationSpeed",
			wantSub:   "version 2",
		},
		{
			name:      "v1 refuses animationMode",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 2\ntileCount: 2\ntiles:\n  - id: 0\n    animation: [{tile: 0, duration: 100ms}]\n    animationMode: random_start\n",
			wantField: "tiles[0].animationMode",
			wantSub:   "version 2",
		},
		{
			name:      "animationSpeed without animation",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    animationSpeed: 1.5\n",
			wantField: "tiles[0].animationSpeed",
			wantSub:   "without animation",
		},
		{
			name:      "animationMode without animation",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    animationMode: random_start\n",
			wantField: "tiles[0].animationMode",
			wantSub:   "without animation",
		},
		{
			name:      "negative animationSpeed",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    animation: [{tile: 0, duration: 100ms}]\n    animationSpeed: -0.5\n",
			wantField: "tiles[0].animationSpeed",
			wantSub:   "non-negative",
		},
		{
			name:      "NaN animationSpeed",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    animation: [{tile: 0, duration: 100ms}]\n    animationSpeed: .nan\n",
			wantField: "tiles[0].animationSpeed",
			wantSub:   "finite",
		},
		{
			name:      "Inf animationSpeed",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    animation: [{tile: 0, duration: 100ms}]\n    animationSpeed: .inf\n",
			wantField: "tiles[0].animationSpeed",
			wantSub:   "finite",
		},
		{
			name:      "unknown animationMode",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    animation: [{tile: 0, duration: 100ms}]\n    animationMode: ping_pong\n",
			wantField: "tiles[0].animationMode",
			wantSub:   "unknown animationMode",
		},
		{
			name:      "negative alternative weight",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    alternatives: [{alt: 1, weight: -1}]\n",
			wantField: "tiles[0].alternatives[0].weight",
			wantSub:   "non-negative",
		},
		{
			name:      "NaN alternative weight",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    alternatives: [{alt: 1, weight: .nan}]\n",
			wantField: "tiles[0].alternatives[0].weight",
			wantSub:   "finite",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := tilemap.ParseTileset(data)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("ParseTileset error = %v, want substring %q", err, tc.wantSub)
			}
			loaderrtest.ExpectField(t, loaderr.WithFile(err, "test.tileset.yaml"), "test.tileset.yaml", data, tc.wantField)
		})
	}
}

type fixedRand float64

func (f fixedRand) Float64() float64 { return float64(f) }

func TestTilesetPickWeightedAltAndTile(t *testing.T) {
	ts := tilemap.NewGridTileset(10, core.ImageSource{URI: "w.png"}, 16, 16, 4, 4)
	ts.TileProbabilities = map[uint32]float64{
		0: 1.0, // base weight 1
		1: 0.0, // base excluded
		2: 0.0, // all-zero test
	}
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: {
			1: {Alt: 1, Probability: 3.0, HasProbability: true}, // 3/5 = 60%
			2: {Alt: 2, Probability: 0.0, HasProbability: true}, // excluded (0%)
			3: {Alt: 3},                                         // omitted -> default 1.0 (1/5 = 20%)
		},
		1: {
			1: {Alt: 1, Probability: 2.0, HasProbability: true},
			2: {Alt: 2, Probability: 2.0, HasProbability: true},
		},
		2: {
			1: {Alt: 1, Probability: 0.0, HasProbability: true},
			2: {Alt: 2, Probability: 0.0, HasProbability: true},
		},
	}

	// Deterministic repeatability with random.Stream (satisfies TerrainRand).
	r1 := random.New(12345)
	r2 := random.New(12345)
	counts := map[int]int{}
	const samples = 2000
	for range samples {
		a1 := ts.PickWeightedAlt(0, r1)
		a2 := ts.PickWeightedAlt(0, r2)
		if a1 != a2 {
			t.Fatalf("non-deterministic PickWeightedAlt: %d vs %d", a1, a2)
		}
		counts[a1]++
	}
	if counts[2] != 0 {
		t.Fatalf("weight-0 alt 2 was picked %d times, want 0", counts[2])
	}
	// Expected ratios: alt 0 ~ 20% (400), alt 1 ~ 60% (1200), alt 3 ~ 20% (400).
	if counts[0] < 300 || counts[0] > 500 || counts[1] < 1050 || counts[1] > 1350 || counts[3] < 300 || counts[3] > 500 {
		t.Fatalf("unexpected weighted distribution over %d samples: %v", samples, counts)
	}

	// Base weight 0 excludes alt 0 completely.
	rBase0 := random.New(99)
	for range 200 {
		cell := ts.PickWeightedTile(1, rBase0)
		if cell.GID != 11 || (cell.Alt != 1 && cell.Alt != 2) {
			t.Fatalf("base-0 PickWeightedTile = %+v, want GID 11 Alt 1 or 2", cell)
		}
	}

	// nil rng deterministically selects lowest-ID positive-weight candidate.
	if got := ts.PickWeightedAlt(0, nil); got != 0 {
		t.Fatalf("nil rng tile 0 = %d, want 0", got)
	}
	if got := ts.PickWeightedAlt(1, nil); got != 1 {
		t.Fatalf("nil rng tile 1 (base=0) = %d, want 1", got)
	}

	// All-zero weights fall back deterministically to base tile (alt 0).
	if got := ts.PickWeightedAlt(2, random.New(7)); got != 0 {
		t.Fatalf("all-zero PickWeightedAlt = %d, want 0", got)
	}
	if got := ts.PickWeightedTile(2, random.New(7)); got != (tilemap.TileCell{GID: 12, Alt: 0}) {
		t.Fatalf("all-zero PickWeightedTile = %+v, want GID 12 Alt 0", got)
	}

	// Tile with no alternatives returns alt 0 and base TileCell.
	if got := ts.PickWeightedAlt(3, random.New(7)); got != 0 {
		t.Fatalf("no-alts PickWeightedAlt = %d, want 0", got)
	}
	if got := ts.PickWeightedTile(3, random.New(7)); got != (tilemap.TileCell{GID: 13, Alt: 0}) {
		t.Fatalf("no-alts PickWeightedTile = %+v, want GID 13 Alt 0", got)
	}

	// Unknown tile ID and nil Tileset.
	if got := ts.PickWeightedAlt(99, random.New(7)); got != 0 {
		t.Fatalf("unknown tile PickWeightedAlt = %d, want 0", got)
	}
	if got := ts.PickWeightedTile(99, random.New(7)); got != (tilemap.TileCell{}) {
		t.Fatalf("unknown tile PickWeightedTile = %+v, want empty", got)
	}
	var nilTS *tilemap.Tileset
	if nilTS.PickWeightedAlt(0, random.New(7)) != 0 || nilTS.PickWeightedTile(0, random.New(7)) != (tilemap.TileCell{}) {
		t.Fatal("nil Tileset pickers did not return zero values")
	}

	// Degenerate rng outputs (negative, >= 1, NaN) never panic and stay in range.
	for _, u := range []fixedRand{-0.5, 0, 0.9999999999999999, 1.0, 2.0, fixedRand(math.NaN())} {
		alt := ts.PickWeightedAlt(0, u)
		if alt != 0 && alt != 1 && alt != 3 {
			t.Fatalf("PickWeightedAlt(u=%v) = %d, want one of {0, 1, 3}", u, alt)
		}
	}

	// Steady-state 0 allocations for <= 16 alternatives.
	rng := random.New(42)
	allocs := testing.AllocsPerRun(100, func() {
		_ = ts.PickWeightedAlt(0, rng)
		_ = ts.PickWeightedTile(0, rng)
	})
	if allocs != 0 {
		t.Fatalf("PickWeightedAlt + PickWeightedTile allocated %v times/run, want 0", allocs)
	}
}

func TestTilePatternOverflowClearingCacheOrderAndHugeRects(t *testing.T) {
	ts, imgs := makePatternTestTileset(t)

	// 1. Dense SetPattern: cache must be invalidated BEFORE OnTileChange fires; clearing GID==0 / flip-only GID and negative Alt.
	dense := tilemap.New(6, 6, 16, 16, ts)
	dense.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("main", 6, 6, nil)}
	dense.SetTileAlt(0, 1, 1, 1, 1)
	dense.SetTileAlt(0, 2, 1, 2, 1)
	dense.SetTileAlt(0, 3, 1, 3, 0)
	if _, _, err := dense.CacheStaticLayer(0, imgs); err != nil {
		t.Fatalf("CacheStaticLayer: %v", err)
	}
	cache := dense.LayerCache(0)
	var sawDirtyInHook []bool
	dense.OnTileChange(func(layerIndex, col, row int, oldCell, newCell tilemap.TileCell) {
		sawDirtyInHook = append(sawDirtyInHook, cache.Dirty)
	})
	dense.SetPattern(0, 1, 1, &tilemap.TilePattern{
		Width: 3, Height: 1,
		Cells: []tilemap.TilePatternCell{
			{X: 0, Y: 0, GID: 0, Alt: 2},                      // clears cell and alt
			{X: 1, Y: 0, GID: tilemap.FlipHorizontal, Alt: 1}, // flip-only GID clears cell and alt
			{X: 2, Y: 0, GID: 4, Alt: -5},                     // negative Alt clamped to 0
		},
	})
	if len(sawDirtyInHook) != 3 {
		t.Fatalf("OnTileChange count = %d, want 3", len(sawDirtyInHook))
	}
	for i, dirty := range sawDirtyInHook {
		if !dirty {
			t.Fatalf("dense LayerCache was still clean during OnTileChange call %d", i)
		}
	}
	if got := dense.TileCellAt(0, 1, 1); got != (tilemap.TileCell{}) {
		t.Fatalf("GID==0 cell = %+v, want empty", got)
	}
	if got := dense.TileCellAt(0, 2, 1); got != (tilemap.TileCell{}) {
		t.Fatalf("flip-only GID cell = %+v, want empty", got)
	}
	if got := dense.TileCellAt(0, 3, 1); got != (tilemap.TileCell{GID: 4, Alt: 0}) {
		t.Fatalf("negative Alt cell = %+v, want GID 4 Alt 0", got)
	}

	// 2. Dense CopyRect with huge out-of-bounds rectangle completes instantly and captures overlapping cells at right offsets.
	dense.SetTileAlt(0, 0, 0, 1, 1)
	dense.SetTileAlt(0, 5, 5, 2, 0)
	huge := dense.CopyRect(0, -1_000_000_000, -1_000_000_000, 2_000_000_000, 2_000_000_000)
	if huge.Width != 2_000_000_000 || huge.Height != 2_000_000_000 {
		t.Fatalf("huge CopyRect dims = %dx%d", huge.Width, huge.Height)
	}
	if got, ok := huge.CellAt(1_000_000_000, 1_000_000_000); !ok || got != (tilemap.TileCell{GID: 1, Alt: 1}) {
		t.Fatalf("huge CopyRect cell (0,0) = %+v, %v", got, ok)
	}
	if got, ok := huge.CellAt(1_000_000_005, 1_000_000_005); !ok || got != (tilemap.TileCell{GID: 2, Alt: 0}) {
		t.Fatalf("huge CopyRect cell (5,5) = %+v, %v", got, ok)
	}
	// Completely disjoint huge rect and invalid inputs.
	if dis := dense.CopyRect(0, math.MinInt, math.MinInt, 1_000_000_000, 1_000_000_000); !dis.Empty() {
		t.Fatalf("disjoint minInt CopyRect = %+v, want empty cells", dis)
	}
	if bad := dense.CopyRect(-1, 0, 0, 2, 2); !bad.Empty() || bad.Width != 0 {
		t.Fatalf("invalid layer CopyRect = %+v", bad)
	}
	if bad := dense.CopyRect(0, 0, 0, 0, 2); !bad.Empty() || bad.Width != 0 {
		t.Fatalf("non-positive CopyRect = %+v", bad)
	}
	if bad := dense.CopyPattern(0, nil); !bad.Empty() {
		t.Fatalf("empty CopyPattern = %+v", bad)
	}

	// 3. Coordinate overflow in SetPattern skips overflowing cells without corrupting live cells.
	chunked := tilemap.NewInfinite(16, 16, ts)
	chunked.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
	chunked.SetTile(0, 0, 0, 1)
	chunked.SetTile(0, math.MinInt, 0, 2)
	chunked.SetPattern(0, math.MaxInt, 0, &tilemap.TilePattern{
		Width: 2, Height: 1,
		Cells: []tilemap.TilePatternCell{
			{X: 0, Y: 0, GID: 3},
			{X: 1, Y: 0, GID: 4}, // math.MaxInt + 1 overflows -> must be skipped, not wrap to math.MinInt!
		},
	})
	if got := chunked.TileAt(0, math.MaxInt, 0); got != 3 {
		t.Fatalf("chunked (MaxInt, 0) = %d, want 3", got)
	}
	if got := chunked.TileAt(0, math.MinInt, 0); got != 2 {
		t.Fatalf("overflow wrapped and corrupted (MinInt, 0) to %d, want 2", got)
	}
	if got := chunked.TileAt(0, 0, 0); got != 1 {
		t.Fatalf("(0, 0) corrupted to %d, want 1", got)
	}

	// CopyPattern with extreme span (> math.MaxInt) returns empty pattern safely.
	if ext := chunked.CopyPattern(0, [][2]int{{math.MinInt, 0}, {math.MaxInt, 0}}); !ext.Empty() || ext.Width != 0 {
		t.Fatalf("extreme span CopyPattern = %+v, want empty", ext)
	}

	// 4. Chunked bulk SetPattern (> 1024 cells) with extreme span falls back to recordBulkTileEdit and increments TileRevision.
	bulk := &tilemap.TilePattern{Width: 1, Height: 1}
	for i := range 1030 {
		bulk.Cells = append(bulk.Cells, tilemap.TilePatternCell{X: i, Y: 0, GID: 1})
	}
	bulk.Cells = append(bulk.Cells, tilemap.TilePatternCell{X: math.MaxInt, Y: 0, GID: 2})
	bulk.Cells = append(bulk.Cells, tilemap.TilePatternCell{X: math.MinInt, Y: 0, GID: 3})
	revBefore := chunked.TileRevision()
	chunked.SetPattern(0, 0, 0, bulk)
	if chunked.TileRevision() <= revBefore {
		t.Fatalf("extreme-span bulk chunked SetPattern did not advance TileRevision (%d -> %d)", revBefore, chunked.TileRevision())
	}
	if _, ok := chunked.TileRectChangesSince(revBefore, nil); ok {
		t.Fatal("extreme-span bulk chunked SetPattern should fall back to full rebuild (ok=false)")
	}
}

func TestTileAnimationEdgeCasesAndCacheRejection(t *testing.T) {
	frames := []tilemap.TileAnimFrame{
		{TileID: 1, Duration: 100 * time.Millisecond},
		{TileID: 2, Duration: 100 * time.Millisecond},
	}

	// Large finite SpeedScale = 1e20 does not panic or corrupt state.
	fast := &tilemap.TileAnimation{Frames: frames, SpeedScale: 1e20}
	fast.Update(16 * time.Millisecond)
	if got := fast.CurrentTileID(); got != 1 && got != 2 {
		t.Fatalf("SpeedScale=1e20 produced invalid TileID %d", got)
	}

	// Duration() overflow saturation.
	huge := &tilemap.TileAnimation{
		Frames: []tilemap.TileAnimFrame{
			{TileID: 1, Duration: math.MaxInt64 - 10},
			{TileID: 2, Duration: 100},
		},
	}
	if got := huge.Duration(); got != math.MaxInt64 {
		t.Fatalf("saturated Duration = %v, want MaxInt64", got)
	}

	// Seek(math.MinInt64) and TileIDAt(math.MinInt64) wrap cleanly without overflow.
	a := &tilemap.TileAnimation{Frames: frames}
	a.Seek(math.MinInt64)
	if got := a.CurrentTileID(); got != 1 && got != 2 {
		t.Fatalf("Seek(MinInt64) TileID = %d", got)
	}
	if got := a.TileIDAt(math.MinInt64); got != 1 && got != 2 {
		t.Fatalf("TileIDAt(MinInt64) = %d", got)
	}
	if a.TileIDAt(0) != a.CurrentTileID() {
		t.Fatalf("TileIDAt(0)=%d != CurrentTileID()=%d", a.TileIDAt(0), a.CurrentTileID())
	}

	// Leading Duration <= 0 frame: CurrentTileID(), Index(), and TileIDAt(0) agree before any Update/Seek.
	leadZero := &tilemap.TileAnimation{
		Frames: []tilemap.TileAnimFrame{
			{TileID: 10, Duration: 0},
			{TileID: 11, Duration: -5 * time.Millisecond},
			{TileID: 12, Duration: 100 * time.Millisecond},
		},
	}
	if leadZero.CurrentTileID() != 12 || leadZero.Index() != 2 || leadZero.TileIDAt(0) != 12 {
		t.Fatalf("leading zero-dur anim: CurrentTileID=%d Index=%d TileIDAt(0)=%d, want 12/2/12",
			leadZero.CurrentTileID(), leadZero.Index(), leadZero.TileIDAt(0))
	}

	// CacheStaticLayer and CacheStaticChunk must reject RandomStart animated tiles.
	ts, imgs := makePatternTestTileset(t)
	ts.Animations = map[uint32]*tilemap.TileAnimation{
		0: {RandomStart: true, Frames: frames},
	}
	dense := tilemap.New(2, 2, 16, 16, ts)
	dense.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("anim", 2, 2, []uint32{1, 0, 0, 0})}
	if _, _, err := dense.CacheStaticLayer(0, imgs); err == nil || !strings.Contains(err.Error(), "animated tile") {
		t.Fatalf("CacheStaticLayer on RandomStart animated tile err = %v, want animated tile error", err)
	}
	chunked := tilemap.NewInfinite(16, 16, ts)
	chunked.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("anim", 4)}
	chunked.SetTile(0, 0, 0, 1)
	if _, err := chunked.CacheStaticChunk(0, tilemap.ChunkCoord{X: 0, Y: 0}, imgs); err == nil || !strings.Contains(err.Error(), "animated tile") {
		t.Fatalf("CacheStaticChunk on RandomStart animated tile err = %v, want animated tile error", err)
	}
}

func TestPickWeightedAltEdgeCasesOverflowManyAltsAndSceneOnly(t *testing.T) {
	// 1. > 16 alternatives (exceeds stack fast buffer).
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "m.png"}, 16, 16, 4, 4)
	ts.TileProbabilities = map[uint32]float64{
		0: 0, // exclude base tile
		1: 0, // exclude base tile for huge weight test
		2: 0, // exclude base tile for invalid weight test
	}
	many := make(map[int]tilemap.TileAlternative, 24)
	for i := 1; i <= 24; i++ {
		many[i] = tilemap.TileAlternative{Alt: i, Probability: 1, HasProbability: true}
	}
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: many,
		// 2. Huge finite weights that overflow float64 sum to +Inf with excluded base tile 0.
		1: {
			1: {Alt: 1, Probability: 1e308, HasProbability: true},
			2: {Alt: 2, Probability: 1e308, HasProbability: true},
		},
		// 3. Invalid manual Probability values (-1, NaN, +Inf, -Inf) must be safely excluded.
		2: {
			1: {Alt: 1, Probability: -5, HasProbability: true},
			2: {Alt: 2, Probability: math.NaN(), HasProbability: true},
			3: {Alt: 3, Probability: math.Inf(1), HasProbability: true},
			4: {Alt: 4, Probability: math.Inf(-1), HasProbability: true},
			5: {Alt: 5, Probability: 2, HasProbability: true},
		},
	}

	seenMany := map[int]bool{}
	rng := random.New(77)
	for range 500 {
		alt := ts.PickWeightedAlt(0, rng)
		if alt < 1 || alt > 24 {
			t.Fatalf(">16 alts picked out-of-range alt %d", alt)
		}
		seenMany[alt] = true
	}
	if len(seenMany) < 20 {
		t.Fatalf(">16 alts poor coverage: only %d/24 alts seen", len(seenMany))
	}

	// Huge weights: must never return excluded base tile 0, and must pick both 1 and 2 ~50/50.
	c1, c2 := 0, 0
	rngHuge := random.New(42)
	for range 1000 {
		alt := ts.PickWeightedAlt(1, rngHuge)
		switch alt {
		case 1:
			c1++
		case 2:
			c2++
		default:
			t.Fatalf("huge-weight PickWeightedAlt returned excluded alt %d", alt)
		}
	}
	if c1 < 400 || c1 > 600 || c2 < 400 || c2 > 600 {
		t.Fatalf("huge-weight split = (%d, %d), want ~500/500", c1, c2)
	}
	// Also check math.MaxFloat64 exact rescaling.
	ts.TileAlternatives[1][1] = tilemap.TileAlternative{Alt: 1, Probability: math.MaxFloat64, HasProbability: true}
	ts.TileAlternatives[1][2] = tilemap.TileAlternative{Alt: 2, Probability: math.MaxFloat64, HasProbability: true}
	if got := ts.PickWeightedAlt(1, fixedRand(0.25)); got != 1 {
		t.Fatalf("MaxFloat64 u=0.25 -> %d, want 1", got)
	}
	if got := ts.PickWeightedAlt(1, fixedRand(0.75)); got != 2 {
		t.Fatalf("MaxFloat64 u=0.75 -> %d, want 2", got)
	}

	// Invalid manual probabilities excluded; only alt 5 is pickable.
	for range 50 {
		if got := ts.PickWeightedAlt(2, rng); got != 5 {
			t.Fatalf("invalid-prob PickWeightedAlt = %d, want 5", got)
		}
	}

	// 4. Scene-tiles-only v2 tileset must reject unknown localIDs and accept declared scene tiles.
	sceneYAML := []byte("version: 2\ntileWidth: 16\ntileHeight: 16\nscenes:\n  - id: 5\n    scene: scenes/torch.scene.yaml\n")
	doc, err := tilemap.ParseTileset(sceneYAML)
	if err != nil {
		t.Fatalf("ParseTileset scene-only: %v", err)
	}
	m := tilemap.New(2, 2, 16, 16)
	sceneTS, err := m.AddTilesetDoc(doc, 10, tilemap.TilesetAssets{})
	if err != nil {
		t.Fatalf("AddTilesetDoc scene-only: %v", err)
	}
	if got := sceneTS.PickWeightedTile(5, rng); got != (tilemap.TileCell{GID: 15, Alt: 0}) {
		t.Fatalf("scene-only known tile 5 = %+v, want GID 15 Alt 0", got)
	}
	if got := sceneTS.PickWeightedTile(0, rng); got != (tilemap.TileCell{}) {
		t.Fatalf("scene-only unknown tile 0 = %+v, want empty TileCell", got)
	}
	if got := sceneTS.PickWeightedTile(99, rng); got != (tilemap.TileCell{}) {
		t.Fatalf("scene-only unknown tile 99 = %+v, want empty TileCell", got)
	}
}
