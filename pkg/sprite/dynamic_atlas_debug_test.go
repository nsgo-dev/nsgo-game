//go:build !release

package sprite_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDynamicAtlasDrawCounterAndMemoryTracker(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	const pageSize = 64
	const pageBytes = int64(pageSize * pageSize * 4)

	budgetCrossings := 0
	mem.SetBudget("icons", pageBytes) // 1 page fits; 2nd page crosses budget.
	mem.OnBudget = func(g gamedebug.GroupMemory) {
		if g.Group == "icons" {
			budgetCrossings++
		}
	}

	var counter sprite.DrawCounter
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize:    pageSize,
			MaxFrame:    pageSize,
			Memory:      mem,
			MemoryGroup: "icons",
		})
		if mem.TotalBytes() != 0 {
			t.Fatalf("initial tracker bytes = %d, want 0", mem.TotalBytes())
		}

		// Allocate page 0.
		if _, ok := pages.AddImage("a", makePatternRGBA(64, 64, 1)); !ok {
			t.Fatal("failed to add a")
		}
		groups := mem.Groups()
		if len(groups) != 1 || groups[0].Group != "icons" || groups[0].Count != 1 || groups[0].ByKind[gamedebug.AssetAtlas] != pageBytes {
			t.Fatalf("tracker groups after 1 page = %+v", groups)
		}
		if budgetCrossings != 0 {
			t.Fatalf("budgetCrossings = %d after 1 page, want 0", budgetCrossings)
		}

		// Allocate page 1 -> crosses budget once.
		if _, ok := pages.AddImage("b", makePatternRGBA(64, 64, 2)); !ok {
			t.Fatal("failed to add b")
		}
		groups = mem.Groups()
		if len(groups) != 1 || groups[0].Count != 2 || groups[0].ByKind[gamedebug.AssetAtlas] != 2*pageBytes {
			t.Fatalf("tracker groups after 2 pages = %+v", groups)
		}
		if budgetCrossings != 1 {
			t.Fatalf("budgetCrossings = %d after 2 pages, want 1", budgetCrossings)
		}

		// Two DynamicAtlas instances sharing default group do not collide.
		other := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 32,
			MaxFrame: 32,
			Memory:   mem,
		})
		other2 := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 32,
			MaxFrame: 32,
			Memory:   mem,
		})
		other.AddImage("x", makePatternRGBA(16, 16, 4))
		other2.AddImage("y", makePatternRGBA(16, 16, 5))
		wantDefault := int64(2 * 32 * 32 * 4)
		if got := mem.GroupBytes("dynamic_atlas"); got != wantDefault {
			t.Fatalf("shared default group bytes = %d, want %d", got, wantDefault)
		}
		other.Release()
		if got := mem.GroupBytes("dynamic_atlas"); got != wantDefault/2 {
			t.Fatalf("after releasing one shared atlas: bytes = %d, want %d", got, wantDefault/2)
		}

		// Explicit Release untracks all pages.
		pages.Release()
		if mem.GroupBytes("icons") != 0 {
			t.Fatalf("after Release: tracker bytes = %d, want 0", mem.GroupBytes("icons"))
		}

		// Scope disposal untracks automatically.
		child := cx.Child()
		scoped := sprite.NewDynamicAtlas(child, sprite.DynamicAtlasOptions{
			PageSize:    32,
			MaxFrame:    32,
			Memory:      mem,
			MemoryGroup: "scoped",
		})
		scoped.AddImage("k", makePatternRGBA(16, 16, 1))
		if mem.GroupBytes("scoped") != 32*32*4 {
			t.Fatalf("scoped bytes = %d, want %d", mem.GroupBytes("scoped"), 32*32*4)
		}
		child.Dispose()
		if mem.GroupBytes("scoped") != 0 {
			t.Fatalf("after child.Dispose(): scoped bytes = %d, want 0", mem.GroupBytes("scoped"))
		}

		// DrawCounter records 50 packed icons in 1 DrawAtlas submission.
		batchPages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 1024,
			MaxFrame: 256,
			Padding:  1,
			Extrude:  1,
		})
		sprites := make([]*sprite.Sprite, 50)
		for i := range 50 {
			f, ok := batchPages.AddImage(fmt.Sprintf("ic_%d", i), makePatternRGBA(24, 24, i))
			if !ok {
				t.Fatalf("failed to add ic_%d", i)
			}
			s := sprite.NewSprite(f)
			s.X = float32((i % 10) * 24)
			s.Y = float32((i / 10) * 24)
			sprites[i] = &s
		}
		batch := &sprite.Batch{
			Stats:   &counter,
			Atlas:   batchPages.Atlas(0),
			Sprites: sprites,
		}
		return core.Canvas{
			TestID: "counted",
			Style:  core.Style{Width: core.Pt(240), Height: core.Pt(120)},
			Draw: func(d *core.Drawing, _ core.Size) {
				counter.Reset()
				batch.Draw(d)
			},
		}
	})

	if counter.AtlasCalls != 1 || counter.AtlasSprites != 50 || counter.SingleCalls != 0 || counter.DrawCalls() != 1 {
		t.Fatalf("DrawCounter = %+v, want AtlasCalls=1 AtlasSprites=50 SingleCalls=0", counter)
	}
}
