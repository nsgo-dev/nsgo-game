//go:build release

package assets_test

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMemoryTrackingIsAReleaseBuildNoOp(t *testing.T) {
	mem := gamedebug.NewMemoryTracker()
	var (
		group    *assets.Group
		warnings int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx,
			assets.WithMemoryTracker(mem),
			assets.WithOnBudget(func(string, error) { warnings++ }),
			assets.WithFS(fstest.MapFS{"data/value.txt": {Data: []byte("12345")}}),
		)
		group = mgr.Group("level1").AddBytes("value", "asset:data/value.txt")
		mgr.LoadGroup("level1", nil)
		return core.View{}
	})
	app.WaitUntil(time.Second, func() bool { return group.Done() })
	if got := mem.TotalBytes(); got != 0 {
		t.Fatalf("TotalBytes() in release build = %d, want 0", got)
	}
	if warnings != 0 {
		t.Fatalf("OnBudget calls in release build = %d, want 0", warnings)
	}
}
