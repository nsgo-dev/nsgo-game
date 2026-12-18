package assets_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestManagerBudgetRejects(t *testing.T) {
	done := make(chan error, 1)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		m := assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) { return []byte("12345"), nil }))
		m.SetBudget(4, 4)
		m.Group("level").AddBytes("data", "asset:data")
		m.LoadGroup("level", func(err error) { done <- err })
		return nil
	})
	// The read finishes on a goroutine and posts its result to the app, so the callback runs only while the app is pumped.
	app.WaitUntil(time.Second, func() bool { return len(done) == 1 })
	err := <-done
	var budget *assets.MemoryBudgetError
	if !errors.As(err, &budget) {
		t.Fatalf("error = %v, want MemoryBudgetError", err)
	}
}

func TestMemoryPressureReleasesOnlyEvictableGroups(t *testing.T) {
	var m *assets.Manager
	done := make(chan error, 2)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		m = assets.NewManager(cx, assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) { return []byte("12345"), nil }))
		m.Group("keep").AddBytes("data", "asset:keep")
		m.Group("cache").AddBytes("data", "asset:cache").SetEvictable(true)
		m.LoadGroup("keep", func(err error) { done <- err })
		m.LoadGroup("cache", func(err error) { done <- err })
		return nil
	})
	app.WaitUntil(time.Second, func() bool { return len(done) == 2 })
	for range 2 {
		if err := <-done; err != nil {
			t.Fatalf("load: %v", err)
		}
	}
	var (
		over, overAfter bool
		released        int
		keep, cache     assets.GroupStats
	)
	app.Post(func() {
		m.SetBudget(6, 0)
		over = m.Over()
		released = m.MemoryPressure()
		overAfter = m.Over()
		keep, cache = m.Group("keep").Stats(), m.Group("cache").Stats()
	})
	app.Settle()
	if !over || released != 1 || overAfter {
		t.Fatalf("over before %v, released %d, over after %v; want true, 1, false", over, released, overAfter)
	}
	if keep.State != assets.StateLoaded || cache.State != assets.StateUnloaded {
		t.Fatalf("keep %s, cache %s; want the evictable cache group released and keep loaded", keep.State, cache.State)
	}
}
