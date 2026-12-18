package ai_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

func TestCoverPointHierarchicalTags(t *testing.T) {
	pts := []ai.CoverPoint{
		{ID: 1, Pos: math2d.V2(10, 0), Facing: math2d.V2(0, 1), Height: ai.CoverHalf, Tags: []string{"cover.half.crate"}},
		{ID: 2, Pos: math2d.V2(20, 0), Facing: math2d.V2(0, 1), Height: ai.CoverFull, Tags: []string{"cover.full.wall"}},
	}
	if !pts[0].HasTag("cover.half") || !pts[0].HasTag("cover") || !pts[0].HasExactTag("cover.half.crate") {
		t.Fatal("expected hierarchical parent match on cover point")
	}
	if pts[0].HasExactTag("cover.half") || pts[0].HasTag("cover.hal") {
		t.Fatal("unexpected cover point tag match")
	}

	gen := &ai.CoverPointGenerator{
		Points:      pts,
		RequiredTag: "cover.half",
	}
	cands := gen.Generate(ai.TacticalContext{}, nil)
	if len(cands) != 1 || cands[0].CoverID != 1 {
		t.Fatalf("CoverPointGenerator returned %+v, want only CoverID 1", cands)
	}
}
