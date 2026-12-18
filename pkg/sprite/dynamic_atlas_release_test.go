//go:build release

package sprite_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDynamicAtlasMemoryTrackerReleaseNoOp(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize:    64,
			MaxFrame:    64,
			Memory:      mem,
			MemoryGroup: "icons",
		})
		if _, ok := pages.AddImage("a", makePatternRGBA(32, 32, 1)); !ok {
			t.Fatal("failed to add a")
		}
		if mem.TotalBytes() != 0 || len(mem.Groups()) != 0 {
			t.Fatalf("release MemoryTracker recorded bytes=%d groups=%v, want 0", mem.TotalBytes(), mem.Groups())
		}
		pages.Release()
		return core.View{}
	})
}
