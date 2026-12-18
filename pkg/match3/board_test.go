package match3_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func makeLayoutLevel(w, h int, layout []string, blockers ...match3.BlockerDoc) match3.Level {
	return match3.Level{
		Version:  1,
		Width:    w,
		Height:   h,
		Colors:   []string{"a", "b", "c", "d", "e"},
		Moves:    20,
		Layout:   layout,
		Blockers: blockers,
		Goals:    []match3.GoalDoc{{Kind: match3.GoalScore, Target: 10000}},
	}
}

func TestMatchShapesDetection(t *testing.T) {
	cases := []struct {
		name      string
		layout    []string
		wantShape match3.Shape
		wantOri   match3.Orientation
		wantCells int
	}{
		{
			name: "horizontal line3",
			layout: []string{
				"a a a b c",
				"b c d e a",
				"c d e a b",
				"d e a b c",
				"e a b c d",
			},
			wantShape: match3.ShapeLine3,
			wantOri:   match3.OrientationHorizontal,
			wantCells: 3,
		},
		{
			name: "vertical line3",
			layout: []string{
				"a b c d e",
				"a c d e b",
				"a d e b c",
				"b e a c d",
				"c a b d e",
			},
			wantShape: match3.ShapeLine3,
			wantOri:   match3.OrientationVertical,
			wantCells: 3,
		},
		{
			name: "horizontal line4",
			layout: []string{
				"a a a a b",
				"b c d e a",
				"c d e a b",
				"d e a b c",
				"e a b c d",
			},
			wantShape: match3.ShapeLine4,
			wantOri:   match3.OrientationHorizontal,
			wantCells: 4,
		},
		{
			name: "vertical line4",
			layout: []string{
				"b a c d e",
				"c a d e b",
				"d a e b c",
				"e a b c d",
				"b c d e a",
			},
			wantShape: match3.ShapeLine4,
			wantOri:   match3.OrientationVertical,
			wantCells: 4,
		},
		{
			name: "horizontal line5",
			layout: []string{
				"a a a a a",
				"b c d e b",
				"c d e b c",
				"d e b c d",
				"e b c d e",
			},
			wantShape: match3.ShapeLine5,
			wantOri:   match3.OrientationHorizontal,
			wantCells: 5,
		},
		{
			name: "vertical line5",
			layout: []string{
				"b c a d e",
				"c d a e b",
				"d e a b c",
				"e b a c d",
				"b c a d e",
			},
			wantShape: match3.ShapeLine5,
			wantOri:   match3.OrientationVertical,
			wantCells: 5,
		},
		{
			name: "L top-left corner",
			layout: []string{
				"a a a b c",
				"a c d e b",
				"a d e b c",
				"b e c d a",
				"c b d a e",
			},
			wantShape: match3.ShapeL,
			wantOri:   match3.OrientationBoth,
			wantCells: 5,
		},
		{
			name: "L bottom-right corner",
			layout: []string{
				"b c d e b",
				"c d e b c",
				"d e b c a",
				"e b c d a",
				"b c a a a",
			},
			wantShape: match3.ShapeL,
			wantOri:   match3.OrientationBoth,
			wantCells: 5,
		},
		{
			name: "T top bar",
			layout: []string{
				"b a a a c",
				"c d a e b",
				"d e a b c",
				"e b c d a",
				"b c d a e",
			},
			wantShape: match3.ShapeT,
			wantOri:   match3.OrientationBoth,
			wantCells: 5,
		},
		{
			name: "T side stem",
			layout: []string{
				"b a c d e",
				"c a a a b",
				"d a e b c",
				"e b c d a",
				"b c d a e",
			},
			wantShape: match3.ShapeT,
			wantOri:   match3.OrientationBoth,
			wantCells: 5,
		},
		{
			name: "plus cross classified as T",
			layout: []string{
				"b c a d e",
				"c a a a b",
				"d e a b c",
				"e b c d a",
				"b c d a e",
			},
			wantShape: match3.ShapeT,
			wantOri:   match3.OrientationBoth,
			wantCells: 5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := match3.NewBoard(makeLayoutLevel(5, 5, tc.layout), random.New(1))
			if err != nil {
				t.Fatal(err)
			}
			ms := b.FindMatches()
			if len(ms) != 1 {
				t.Fatalf("got %d matches (%+v), want 1", len(ms), ms)
			}
			if ms[0].Shape != tc.wantShape || ms[0].Orientation != tc.wantOri || len(ms[0].Cells) != tc.wantCells {
				t.Fatalf("got shape=%s ori=%s cells=%d, want shape=%s ori=%s cells=%d",
					ms[0].Shape, ms[0].Orientation, len(ms[0].Cells), tc.wantShape, tc.wantOri, tc.wantCells)
			}
		})
	}
}

func TestSpecialCreationFromShapesAndSurvival(t *testing.T) {
	// Disable spawners so gravity doesn't trigger random cascades that obscure created specials.
	disableAll := func(l *match3.Level) {
		for x := range l.Width {
			l.Spawners = append(l.Spawners, match3.SpawnerDoc{Column: x, Disabled: true})
		}
	}

	t.Run("line4 creates line_h and survives step", func(t *testing.T) {
		lvl := makeLayoutLevel(5, 4, []string{
			"b c d e b",
			"c d e b c",
			"d e b a d",
			"a a a b e",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 3, Y: 2}, match3.Point{X: 3, Y: 3})
		if !res.Valid || len(res.Steps) == 0 {
			t.Fatalf("expected valid swap: %+v", res)
		}
		st := res.Steps[0]
		if len(st.SpecialsCreated) != 1 || st.SpecialsCreated[0].Piece.Special != match3.SpecialLineH {
			t.Fatalf("expected SpecialLineH created, got %+v", st.SpecialsCreated)
		}
		if got := b.PieceAt(match3.Point{X: 3, Y: 3}); got.Special != match3.SpecialLineH || got.Color != 1 {
			t.Fatalf("created special did not survive at (3,3): %+v", got)
		}
	})

	t.Run("L match creates area special", func(t *testing.T) {
		lvl := makeLayoutLevel(5, 5, []string{
			"b c d e b",
			"c d e b c",
			"a d e b d",
			"a e b c e",
			"b a a d c",
		})
		// Swapping (0,4) 'b' with (0,3)? No, put 'a' at (0,3) and (1,4),(2,4), need donor at (0,4) -> swap (0,4) with (0,3)?
		// Better: corner at (0,4): (0,2)=a, (0,3)=a, (1,4)=a, (2,4)=a; donor at (0,4)=b, (0,5)?
		// Put corner at (1,3): (1,1)=a, (1,2)=a, (2,3)=a, (3,3)=a; (0,3)=a, (1,3)=b -> swap (0,3) and (1,3)!
		lvl.Layout = []string{
			"b c d e b",
			"c a d e c",
			"d a e b d",
			"a b a a e",
			"e d c b a",
		}
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 0, Y: 3}, match3.Point{X: 1, Y: 3})
		if !res.Valid || len(res.Steps[0].SpecialsCreated) != 1 {
			t.Fatalf("expected L special created: %+v", res)
		}
		if res.Steps[0].Matches[0].Shape != match3.ShapeL || res.Steps[0].SpecialsCreated[0].Piece.Special != match3.SpecialArea {
			t.Fatalf("got match=%+v created=%+v", res.Steps[0].Matches[0], res.Steps[0].SpecialsCreated[0])
		}
	})

	t.Run("line5 creates colorless color clear special", func(t *testing.T) {
		lvl := makeLayoutLevel(5, 4, []string{
			"b c d e b",
			"c d e b c",
			"d e a c d",
			"a a b a a",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 2, Y: 2}, match3.Point{X: 2, Y: 3})
		if !res.Valid || len(res.Steps[0].SpecialsCreated) != 1 {
			t.Fatalf("expected line5 special created: %+v", res)
		}
		sp := res.Steps[0].SpecialsCreated[0].Piece
		if sp.Special != match3.SpecialColor || sp.Color != 0 {
			t.Fatalf("got special %+v, want colorless SpecialColor", sp)
		}
	})
}

func TestSpecialCombinationsAndChainReactions(t *testing.T) {
	disableAll := func(l *match3.Level) {
		for x := range l.Width {
			l.Spawners = append(l.Spawners, match3.SpawnerDoc{Column: x, Disabled: true})
		}
	}

	t.Run("line + line cross clears entire row and column", func(t *testing.T) {
		lvl := makeLayoutLevel(5, 5, []string{
			"b c d e b",
			"c d e b c",
			"d a:line_h b:line_v c d",
			"e b c d e",
			"b c d e b",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 1, Y: 2}, match3.Point{X: 2, Y: 2})
		if !res.Valid {
			t.Fatal("line+line swap rejected")
		}
		// Row 2 (5 cells) + Col 2 (5 cells) - intersection (1) = 9 cells cleared.
		if got := len(res.Steps[0].Cleared); got != 9 {
			t.Fatalf("line+line cleared %d cells, want 9", got)
		}
	})

	t.Run("line + area giant cross clears 3 rows and 3 columns", func(t *testing.T) {
		lvl := makeLayoutLevel(5, 5, []string{
			"b c d e b",
			"c d e b c",
			"d a:line_h b:area c d",
			"e b c d e",
			"b c d e b",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 1, Y: 2}, match3.Point{X: 2, Y: 2})
		if !res.Valid {
			t.Fatal("line+area swap rejected")
		}
		// 3 rows (15) + 3 cols (15) - 3x3 overlap (9) = 21 cells on a 5x5 board.
		if got := len(res.Steps[0].Cleared); got != 21 {
			t.Fatalf("line+area cleared %d cells, want 21", got)
		}
	})

	t.Run("area + area clears 5x5", func(t *testing.T) {
		lvl := makeLayoutLevel(5, 5, []string{
			"b c d e b",
			"c d e b c",
			"d a:area b:area c d",
			"e b c d e",
			"b c d e b",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 1, Y: 2}, match3.Point{X: 2, Y: 2})
		if !res.Valid || len(res.Steps[0].Cleared) != 25 {
			t.Fatalf("area+area cleared %d cells, want 25", len(res.Steps[0].Cleared))
		}
	})

	t.Run("color + normal clears all pieces of swapped color", func(t *testing.T) {
		lvl := makeLayoutLevel(4, 4, []string{
			"a b c d",
			"b special:color a c",
			"c d a b",
			"d b c a",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 1, Y: 1}, match3.Point{X: 2, Y: 1})
		if !res.Valid {
			t.Fatal("color+normal swap rejected")
		}
		// 4 'a' pieces + 1 special:color = 5 cleared.
		if got := len(res.Steps[0].Cleared); got != 5 {
			t.Fatalf("color+normal cleared %d, want 5", got)
		}
	})

	t.Run("color + line triggers line clears at every cell of partner color", func(t *testing.T) {
		lvl := makeLayoutLevel(4, 4, []string{
			"a b c d",
			"b special:color a:line_h c",
			"c d b e",
			"d e c a",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 1, Y: 1}, match3.Point{X: 2, Y: 1})
		if !res.Valid {
			t.Fatal("color+line swap rejected")
		}
		// 'a' sits on rows 0, 1 (swap), and 3 -> rows 0 and 3 get extra line_h triggers + swap cells!
		if len(res.Steps[0].SpecialsTriggered) < 3 {
			t.Fatalf("expected extra line_h triggers, got %+v", res.Steps[0].SpecialsTriggered)
		}
		// Rows 0 (4), 3 (4) + swapA (1,1) + swapB (2,1) = 10 cells cleared.
		if got := len(res.Steps[0].Cleared); got != 10 {
			t.Fatalf("color+line cleared %d cells, want 10", got)
		}
	})

	t.Run("color + color wipes entire board", func(t *testing.T) {
		lvl := makeLayoutLevel(4, 4, []string{
			"a b c d",
			"b special:color special:color c",
			"c d e a",
			"d e a b",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		res := b.Swap(match3.Point{X: 1, Y: 1}, match3.Point{X: 2, Y: 1})
		if !res.Valid || len(res.Steps[0].Cleared) != 16 {
			t.Fatalf("color+color cleared %d, want 16", len(res.Steps[0].Cleared))
		}
	})

	t.Run("special triggers another special in chain without infinite loop", func(t *testing.T) {
		// Row 0 has a:line_h at (0,0) and b:line_v at (3,0); column 3 has c:area at (3,3).
		// Triggering a:line_h via a match clears row 0 -> chains to b:line_v -> chains to c:area!
		lvl := makeLayoutLevel(5, 5, []string{
			"a:line_h a c b:line_v e",
			"b c a d b",
			"c d e b c",
			"d e b c:area d",
			"e b c d e",
		})
		disableAll(&lvl)
		b, err := match3.NewBoard(lvl, random.New(1))
		if err != nil {
			t.Fatal(err)
		}
		// Swap (2,0) 'c' and (2,1) 'a' -> row 0 (0..2) forms 3-'a' match containing a:line_h at (0,0).
		res := b.Swap(match3.Point{X: 2, Y: 0}, match3.Point{X: 2, Y: 1})
		if !res.Valid {
			t.Fatal("chain swap failed")
		}
		trigs := res.Steps[0].SpecialsTriggered
		if len(trigs) != 3 {
			t.Fatalf("expected 3 chained triggers (line_h -> line_v -> area), got %d: %+v", len(trigs), trigs)
		}
		if trigs[0].Kind != match3.SpecialLineH || trigs[1].Kind != match3.SpecialLineV || trigs[2].Kind != match3.SpecialArea {
			t.Fatalf("unexpected chain order: %+v", trigs)
		}
	})
}

func TestCustomRuleSetRegistration(t *testing.T) {
	const specialDiag match3.SpecialKind = "diag_x"

	rules := match3.DefaultRules()
	rules.RegisterCreation(match3.ShapeLine4, func(m match3.Match) (match3.Piece, bool) {
		return match3.Piece{Color: m.Color, Special: specialDiag}, true
	})
	rules.RegisterSpecial(specialDiag, func(ctx match3.TriggerContext) []match3.Point {
		out := []match3.Point{ctx.Origin}
		for d := 1; d < max(ctx.Board.Width(), ctx.Board.Height()); d++ {
			out = append(out,
				match3.Point{X: ctx.Origin.X + d, Y: ctx.Origin.Y + d},
				match3.Point{X: ctx.Origin.X - d, Y: ctx.Origin.Y - d},
				match3.Point{X: ctx.Origin.X + d, Y: ctx.Origin.Y - d},
				match3.Point{X: ctx.Origin.X - d, Y: ctx.Origin.Y + d},
			)
		}
		return out
	})
	rules.SetScoring(func(step match3.Step) int {
		return len(step.Cleared) * 100
	})

	lvl := makeLayoutLevel(4, 4, []string{
		"a:diag_x b c d",
		"b a d e",
		"c d a b",
		"d e b a",
	})
	// Swap a regular match including diag_x at (0,0): put 'a' at (1,0) and (2,1)->(2,0).
	lvl.Layout = []string{
		"a:diag_x a c d",
		"b c a e",
		"c d b a",
		"d e c b",
	}
	for x := range 4 {
		lvl.Spawners = append(lvl.Spawners, match3.SpawnerDoc{Column: x, Disabled: true})
	}
	b, err := match3.NewBoard(lvl, random.New(1), match3.WithRules(rules))
	if err != nil {
		t.Fatal(err)
	}
	res := b.Swap(match3.Point{X: 2, Y: 0}, match3.Point{X: 2, Y: 1})
	if !res.Valid {
		t.Fatal("custom special swap failed")
	}
	if len(res.Steps[0].SpecialsTriggered) != 1 || res.Steps[0].SpecialsTriggered[0].Kind != specialDiag {
		t.Fatalf("expected custom diag_x trigger, got %+v", res.Steps[0].SpecialsTriggered)
	}
	// Main diagonal (0,0),(1,1),(2,2),(3,3) + match cells (1,0),(2,0) = 6 cleared -> custom score 600.
	if res.Steps[0].Score != 600 {
		t.Fatalf("custom score = %d, want 600 (cleared=%d)", res.Steps[0].Score, len(res.Steps[0].Cleared))
	}
}

func TestBlockersJellyChainIceCrate(t *testing.T) {
	// Test all 4 blocker types in one controlled board:
	// - (1,1) has jelly (HP 2)
	// - (0,1) has chain (HP 1) on 'a' (matchable, not swappable, stays after 1st match with chain broken)
	// - (1,2) has ice (HP 1) on 'd' (adjacent to match at (1,1) -> breaks ice)
	// - (2,2) has crate (HP 2) (adjacent to match at (2,1) -> HP drops 2 -> 1)
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  4,
		Colors:  []string{"a", "b", "c", "d"},
		Moves:   10,
		Layout: []string{
			"b a c d",
			"a b a c",
			"c d . b",
			"d c b d",
		},
		Blockers: []match3.BlockerDoc{
			{X: 0, Y: 1, Kind: match3.BlockerChain, HP: 1},
			{X: 1, Y: 1, Kind: match3.BlockerJelly, HP: 2},
			{X: 1, Y: 2, Kind: match3.BlockerIce, HP: 1},
			{X: 2, Y: 2, Kind: match3.BlockerCrate, HP: 2},
		},
		Spawners: []match3.SpawnerDoc{
			{Column: 0, Disabled: true},
			{Column: 1, Disabled: true},
			{Column: 2, Disabled: true},
			{Column: 3, Disabled: true},
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalClearJelly}},
	}

	b, err := match3.NewBoard(lvl, random.New(1))
	if err != nil {
		t.Fatal(err)
	}

	// Chain, ice, and crate cells cannot be swapped.
	if b.CanSwap(match3.Point{X: 0, Y: 1}, match3.Point{X: 1, Y: 1}) {
		t.Fatal("chained cell should not be swappable")
	}
	if b.CanSwap(match3.Point{X: 1, Y: 2}, match3.Point{X: 1, Y: 1}) {
		t.Fatal("iced cell should not be swappable")
	}
	if b.CanSwap(match3.Point{X: 2, Y: 2}, match3.Point{X: 2, Y: 1}) {
		t.Fatal("crate cell should not be swappable")
	}

	// Swap (1,0) 'a' down with (1,1) 'b' -> row 1 (0..2) matches 'a' including chained (0,1)!
	res := b.Swap(match3.Point{X: 1, Y: 0}, match3.Point{X: 1, Y: 1})
	if !res.Valid {
		t.Fatal("expected valid match through chain")
	}
	st := res.Steps[0]

	// Chained piece at (0,1) should NOT be cleared, and its chain should be destroyed.
	if c := b.CellAt(match3.Point{X: 0, Y: 1}); c.Piece.Color != 1 || c.Blocker.HP != 0 {
		t.Fatalf("chained cell (0,1) = %+v, want piece color 1 with broken chain", c)
	}
	// Jelly at (1,1) drops from 2 -> 1.
	if j := b.CellAt(match3.Point{X: 1, Y: 1}).Jelly; j != 1 {
		t.Fatalf("jelly at (1,1) = %d, want 1", j)
	}
	// Ice at (1,2) broken by adjacent match at (1,1).
	if c := b.CellAt(match3.Point{X: 1, Y: 2}); c.Blocker.HP != 0 || c.Piece.Color != 4 {
		t.Fatalf("iced cell (1,2) = %+v, want broken ice with piece color 4 intact", c)
	}
	// Crate at (2,2) chipped from 2 -> 1 by adjacent match at (2,1).
	if c := b.CellAt(match3.Point{X: 2, Y: 2}); c.Blocker.Kind != match3.BlockerCrate || c.Blocker.HP != 1 {
		t.Fatalf("crate cell (2,2) = %+v, want crate hp 1", c)
	}
	if len(st.BlockerDamage) != 4 {
		t.Fatalf("expected 4 blocker damage records (chain, jelly, ice, crate), got %+v", st.BlockerDamage)
	}
}

func TestGravityAcrossHolesAndPastBlockers(t *testing.T) {
	t.Run("pieces fall across holes and never rest inside holes", func(t *testing.T) {
		lvl := match3.Level{
			Version: 1,
			Width:   4,
			Height:  5,
			Colors:  []string{"a", "b", "c", "d"},
			Moves:   10,
			Mask: []string{
				"....",
				"....",
				".X..",
				"....",
				"....",
			},
			Layout: []string{
				"d c b d",
				"b d c a",
				"c . d b",
				"a b a c",
				"b a d b",
			},
			Goals: []match3.GoalDoc{{Kind: match3.GoalScore, Target: 5000}},
		}
		b, err := match3.NewBoard(lvl, random.New(11))
		if err != nil {
			t.Fatal(err)
		}
		// Swap (1,3) 'b' with (1,4) 'a' -> row 3 (0..2) forms 3-'a' match, clearing (1,3) right below hole (1,2)!
		// Piece 'd' at (1,1) must fall across hole (1,2) into (1,3).
		res := b.Swap(match3.Point{X: 1, Y: 3}, match3.Point{X: 1, Y: 4})
		if !res.Valid {
			t.Fatal("expected valid match below hole")
		}
		if !b.CellAt(match3.Point{X: 1, Y: 2}).Hole || !b.CellAt(match3.Point{X: 1, Y: 2}).Piece.Empty() {
			t.Fatal("hole cell (1,2) was filled")
		}
		sawCrossHoleFall := false
		for _, f := range res.Steps[0].Falls {
			if f.From == (match3.Point{X: 1, Y: 1}) && f.To == (match3.Point{X: 1, Y: 3}) {
				sawCrossHoleFall = true
			}
		}
		if !sawCrossHoleFall {
			t.Fatalf("expected piece at (1,1) to fall across hole (1,2) to (1,3); falls=%+v", res.Steps[0].Falls)
		}
	})

	t.Run("pieces slide diagonally past a crate blocker to refill cells underneath", func(t *testing.T) {
		lvl := match3.Level{
			Version: 1,
			Width:   4,
			Height:  4,
			Colors:  []string{"a", "b", "c", "d"},
			Moves:   10,
			Layout: []string{
				"d c b d",
				"b . c a",
				"a c a b",
				"c a d c",
			},
			Blockers: []match3.BlockerDoc{
				{X: 1, Y: 1, Kind: match3.BlockerCrate, HP: 3},
			},
			Goals: []match3.GoalDoc{{Kind: match3.GoalScore, Target: 5000}},
		}
		b, err := match3.NewBoard(lvl, random.New(5))
		if err != nil {
			t.Fatal(err)
		}
		// Swap (1,2) 'c' and (1,3) 'a' -> row 2 (0..2) matches 'a', clearing (1,2) directly beneath crate (1,1).
		// Crate (HP 3 -> 2) survives, so (1,2) must refill via diagonal slide from (0,1) or (2,1)!
		res := b.Swap(match3.Point{X: 1, Y: 2}, match3.Point{X: 1, Y: 3})
		if !res.Valid {
			t.Fatal("expected valid swap under crate")
		}
		if b.CellAt(match3.Point{X: 1, Y: 1}).Blocker.HP != 2 {
			t.Fatalf("expected crate HP 2, got %+v", b.CellAt(match3.Point{X: 1, Y: 1}).Blocker)
		}
		if b.PieceAt(match3.Point{X: 1, Y: 2}).Empty() {
			t.Fatal("cell (1,2) beneath crate remained empty after diagonal slide gravity")
		}
		sawDiagonal := false
		for _, f := range res.Steps[0].Falls {
			if f.From.X != f.To.X && f.To == (match3.Point{X: 1, Y: 2}) {
				sawDiagonal = true
			}
		}
		if !sawDiagonal {
			t.Fatalf("expected diagonal fall into (1,2); falls=%+v spawns=%+v", res.Steps[0].Falls, res.Steps[0].Spawns)
		}
	})
}

func TestBringDownItemGoalAndCascadeOrdering(t *testing.T) {
	// Item at (1,1) sits above a horizontal match on row 2; clearing row 2 drops item to exit (1,2) -> goal won!
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  3,
		Colors:  []string{"a", "b", "c", "d"},
		Moves:   5,
		Layout: []string{
			"b c d b",
			"c item a c",
			"a a b a",
		},
		Exits: []match3.PointDoc{{X: 1, Y: 2}},
		Goals: []match3.GoalDoc{{Kind: match3.GoalBringDown, Target: 1}},
	}
	// Make row 2 match on swap (2,1) 'a' and (2,2) 'b' -> row 2 becomes a a a a -> clears (1,2), item drops to (1,2) and exits!
	b, err := match3.NewBoard(lvl, random.New(3))
	if err != nil {
		t.Fatal(err)
	}
	res := b.Swap(match3.Point{X: 2, Y: 1}, match3.Point{X: 2, Y: 2})
	if !res.Valid {
		t.Fatal("swap failed")
	}
	if !slices.Contains(res.Steps[0].ItemsCollected, match3.Point{X: 1, Y: 2}) {
		t.Fatalf("expected item collected at (1,2), got %+v", res.Steps[0].ItemsCollected)
	}
	if b.ItemsCollected() != 1 || !b.Won() {
		t.Fatalf("expected bring_down goal won: items=%d won=%v", b.ItemsCollected(), b.Won())
	}
}

func TestCascadeComboOrderingAndWeightedSpawners(t *testing.T) {
	// Weighted spawner in column 0 spawns only color 'a', forcing a deterministic cascade!
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  4,
		Colors:  []string{"a", "b", "c", "d"},
		Moves:   10,
		Layout: []string{
			"b c d b",
			"c d b c",
			"d b a d",
			"a a c d",
		},
		Spawners: []match3.SpawnerDoc{
			{Column: 0, Weights: map[string]int{"a": 1}},
			{Column: 1, Weights: map[string]int{"a": 1}},
			{Column: 2, Weights: map[string]int{"a": 1}},
			{Column: 3, Weights: map[string]int{"d": 1}},
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalScore, Target: 50000}},
	}
	// Swap (2,2) 'a' and (2,3) 'c' -> row 3 (0..3) matches 'a', spawns 'a' across cols 0..2 at row 0 -> guaranteed step 2 cascade!
	b, err := match3.NewBoard(lvl, random.New(1))
	if err != nil {
		t.Fatal(err)
	}
	res := b.Swap(match3.Point{X: 2, Y: 2}, match3.Point{X: 2, Y: 3})
	if !res.Valid || len(res.Steps) < 2 {
		t.Fatalf("expected multi-step cascade, got %d steps", len(res.Steps))
	}
	for i, st := range res.Steps {
		if st.Combo != i+1 {
			t.Fatalf("step %d combo = %d, want %d", i, st.Combo, i+1)
		}
	}
	if b.MaxCombo() < 2 {
		t.Fatalf("maxCombo = %d, want >= 2", b.MaxCombo())
	}
}

func TestNoInitialMatchesAndDeterminismAcrossSeeds(t *testing.T) {
	lvl := match3.Level{
		Version: 1,
		Width:   6,
		Height:  6,
		Colors:  []string{"ruby", "sapphire", "emerald", "amber", "amethyst", "pearl"},
		Moves:   25,
		Mask: []string{
			"X....X",
			"......",
			"......",
			"......",
			"......",
			"X....X",
		},
		Blockers: []match3.BlockerDoc{
			{X: 2, Y: 2, Kind: match3.BlockerCrate, HP: 1},
			{X: 3, Y: 3, Kind: match3.BlockerJelly, HP: 1},
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalClearJelly}},
	}

	for seed := uint64(1); seed <= 100; seed++ {
		b, err := match3.NewBoard(lvl, random.New(seed))
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if ms := b.FindMatches(); len(ms) != 0 {
			t.Fatalf("seed %d produced initial matches: %+v", seed, ms)
		}
		if b.Dead() {
			t.Fatalf("seed %d produced a dead initial board", seed)
		}
	}

	// Identical seeds produce identical resolutions across multiple moves.
	a, _ := match3.NewBoard(lvl, random.New(2026))
	c, _ := match3.NewBoard(lvl, random.New(2026))
	for step := range 5 {
		mva, oka := a.Hint()
		mvc, okc := c.Hint()
		if oka != okc || mva != mvc {
			t.Fatalf("step %d hints diverged: %+v vs %+v", step, mva, mvc)
		}
		ra := a.Swap(mva.A, mva.B)
		rc := c.Swap(mvc.A, mvc.B)
		if ra.TotalScore != rc.TotalScore || len(ra.Steps) != len(rc.Steps) {
			t.Fatalf("step %d resolutions diverged: %+v vs %+v", step, ra, rc)
		}
		if a.StateKey() != c.StateKey() {
			t.Fatalf("step %d state keys diverged", step)
		}
	}
}

func TestHintRankedByScore(t *testing.T) {
	// Board has BOTH a 3-match swap and a 4-match swap; Hint() must pick the higher-scoring 4-match!
	lvl := makeLayoutLevel(5, 5, []string{
		"a a b a a",
		"d e a c d",
		"c d e b c",
		"b c d e b",
		"e b c b c",
	})
	// Row 0 has a a b a a with 'a' directly below at (2,1) -> swapping (2,0)-(2,1) creates a 5-match!
	// Also put a simple 3-match in row 4: c c d c -> (0,4)=c,(1,4)=c,(2,4)=d,(3,4)=c with (2,3)=c.
	lvl.Layout = []string{
		"a a b a a",
		"d e a c d",
		"e b d e b",
		"b d c e c",
		"c c d c e",
	}
	b, err := match3.NewBoard(lvl, random.New(1))
	if err != nil {
		t.Fatal(err)
	}
	moves := b.ValidMoves()
	if len(moves) < 2 {
		t.Fatalf("expected at least 2 valid moves, got %+v", moves)
	}
	best, ok := b.Hint()
	if !ok {
		t.Fatal("expected hint")
	}
	if best.MaxShape != match3.ShapeLine5 {
		t.Fatalf("expected Hint to rank 5-match first, got %+v (all moves: %+v)", best, moves)
	}
	for i := 1; i < len(moves); i++ {
		if moves[i].Score > moves[i-1].Score {
			t.Fatalf("ValidMoves not sorted descending by score: %+v", moves)
		}
	}
}

func TestDeadlockAndSeededReshuffleKeepsBlockersInPlace(t *testing.T) {
	// 5x5 deadlock layout with all 4 blockers + a hole + a bring-down item.
	lvl := match3.Level{
		Version: 1,
		Width:   5,
		Height:  5,
		Colors:  []string{"a", "b", "c", "d", "e"},
		Moves:   10,
		Mask: []string{
			"X....",
			".....",
			".....",
			".....",
			".....",
		},
		Layout: []string{
			". b c d e",
			"c d e a b",
			"e a . c d",
			"b c d e a",
			"d item a b c",
		},
		Blockers: []match3.BlockerDoc{
			{X: 2, Y: 2, Kind: match3.BlockerCrate, HP: 2},
			{X: 3, Y: 1, Kind: match3.BlockerIce, HP: 1},
			{X: 4, Y: 3, Kind: match3.BlockerChain, HP: 2},
			{X: 1, Y: 1, Kind: match3.BlockerJelly, HP: 2},
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalScore, Target: 1000}},
	}

	b1, err := match3.NewBoard(lvl, random.New(77))
	if err != nil {
		t.Fatal(err)
	}
	b2, err := match3.NewBoard(lvl, random.New(77))
	if err != nil {
		t.Fatal(err)
	}

	if !b1.Dead() {
		t.Fatalf("expected constructed board to be dead, got moves: %+v", b1.ValidMoves())
	}
	if !b1.Reshuffle() || !b2.Reshuffle() {
		t.Fatal("Reshuffle failed on dead board")
	}
	if b1.Dead() {
		t.Fatal("board still dead after Reshuffle")
	}
	if ms := b1.FindMatches(); len(ms) != 0 {
		t.Fatalf("reshuffled board has immediate matches: %+v", ms)
	}
	if b1.StateKey() != b2.StateKey() {
		t.Fatal("same seed produced different reshuffle results")
	}
	if b1.Reshuffles() != 1 {
		t.Fatalf("Reshuffles() = %d, want 1", b1.Reshuffles())
	}

	// Verify hole, all 4 blockers, immovable pieces, and item stayed in place untouched.
	if !b1.CellAt(match3.Point{X: 0, Y: 0}).Hole {
		t.Fatal("hole moved")
	}
	if c := b1.CellAt(match3.Point{X: 2, Y: 2}); c.Blocker.Kind != match3.BlockerCrate || c.Blocker.HP != 2 {
		t.Fatalf("crate altered during reshuffle: %+v", c)
	}
	if c := b1.CellAt(match3.Point{X: 3, Y: 1}); c.Blocker.Kind != match3.BlockerIce || c.Blocker.HP != 1 || c.Piece.Color != 1 {
		t.Fatalf("ice altered during reshuffle: %+v", c)
	}
	if c := b1.CellAt(match3.Point{X: 4, Y: 3}); c.Blocker.Kind != match3.BlockerChain || c.Blocker.HP != 2 || c.Piece.Color != 1 {
		t.Fatalf("chain altered during reshuffle: %+v", c)
	}
	if c := b1.CellAt(match3.Point{X: 1, Y: 1}); c.Jelly != 2 {
		t.Fatalf("jelly altered during reshuffle: %+v", c)
	}
	if c := b1.CellAt(match3.Point{X: 1, Y: 4}); !c.Piece.Item {
		t.Fatalf("bring-down item moved during reshuffle: %+v", c)
	}
}

func TestTimeLimitExpiration(t *testing.T) {
	lvl := match3.Level{
		Version:   1,
		Width:     4,
		Height:    4,
		Colors:    []string{"a", "b", "c"},
		TimeLimit: 10 * time.Second,
		Goals:     []match3.GoalDoc{{Kind: match3.GoalScore, Target: 99999}},
	}
	b, err := match3.NewBoard(lvl, random.New(1))
	if err != nil {
		t.Fatal(err)
	}
	b.AdvanceTime(6 * time.Second)
	if b.Lost() || b.TimeLeft() != 4*time.Second {
		t.Fatalf("after 6s: lost=%v left=%v", b.Lost(), b.TimeLeft())
	}
	b.AdvanceTime(5 * time.Second)
	if !b.Lost() || b.TimeLeft() != 0 {
		t.Fatalf("after 11s: lost=%v left=%v", b.Lost(), b.TimeLeft())
	}
	mv, ok := b.Hint()
	if ok || mv != (match3.Move{}) {
		t.Fatalf("expected no hint on finished board, got %+v", mv)
	}
}

func TestReshufflePreservesItemsInConstructiveFallbackAndNilSafety(t *testing.T) {
	// Tight board where only a single 1x4 row of free regular pieces exists alongside an item,
	// forcing Reshuffle's constructive fallback (plantPlayablePattern) to run while preserving the item.
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  3,
		Colors:  []string{"a", "b", "c", "d"},
		Moves:   10,
		Mask: []string{
			"....",
			".XXX",
			"XXXX",
		},
		Layout: []string{
			"a b c d",
			"item . . .",
			". . . .",
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalBringDown, Target: 1}},
	}
	b, err := match3.NewBoard(lvl, random.New(9))
	if err != nil {
		t.Fatal(err)
	}
	if !b.Dead() {
		t.Fatalf("expected dead board, got moves: %+v", b.ValidMoves())
	}
	if !b.Reshuffle() {
		t.Fatal("expected Reshuffle to plant a straight 4-cell playable pattern")
	}
	if !b.CellAt(match3.Point{X: 0, Y: 1}).Piece.Item {
		t.Fatalf("bring-down item at (0,1) was lost during constructive reshuffle: %+v", b.CellAt(match3.Point{X: 0, Y: 1}))
	}
	if b.Dead() || len(b.FindMatches()) != 0 {
		t.Fatalf("reshuffled board invalid: dead=%v matches=%+v", b.Dead(), b.FindMatches())
	}

	// Nil receiver guards and zero-value RuleSet safety.
	var nilBoard *match3.Board
	if nilBoard.Clone() != nil || nilBoard.Snapshot().Version != 0 || !nilBoard.Dead() || nilBoard.Reshuffle() {
		t.Fatal("nil Board methods did not return safe zero values")
	}
	if mv, ok := match3.PolicyGoalFirst(nil, nil, nil); ok || mv != (match3.Move{}) {
		t.Fatal("PolicyGoalFirst(nil) should return false")
	}
	var zeroRules match3.RuleSet
	zeroRules.RegisterCreation(match3.ShapeLine4, nil)
	zeroRules.RegisterSpecial(match3.SpecialLineH, nil)
	zeroRules.RegisterCombo(match3.SpecialLineH, match3.SpecialLineV, nil)
	zeroRules.SetScoring(nil)
}
