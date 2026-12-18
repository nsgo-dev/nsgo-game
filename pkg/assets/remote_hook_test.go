//go:build !js

package assets_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type stubRemoteLoader struct{}

func (*stubRemoteLoader) InitErr() error                     { return nil }
func (*stubRemoteLoader) Has(string) bool                    { return false }
func (*stubRemoteLoader) Entry(string) (int64, string, bool) { return 0, "", false }
func (*stubRemoteLoader) ResolveImageURI(core.ImageSource, float32) (string, string, bool) {
	return "", "", false
}
func (*stubRemoteLoader) Fetch(context.Context, string, func(int64)) ([]byte, error) {
	return nil, context.Canceled
}
func (*stubRemoteLoader) RetriesConfigured() bool { return false }
func (*stubRemoteLoader) Pin(string)              {}
func (*stubRemoteLoader) Unpin(string)            {}
func (*stubRemoteLoader) Flush()                  {}

type closableMapFS struct {
	fstest.MapFS
	closes atomic.Int32
}

func (f *closableMapFS) Close() error {
	f.closes.Add(1)
	return nil
}

func TestManagerHooksAndMountFSLifecycle(t *testing.T) {
	// Nil receiver guards.
	var nilMgr *assets.Manager
	if nilMgr.Context().Err() == nil {
		t.Fatal("nil Manager.Context() should be cancelled")
	}
	if nilMgr.RemoteLoader() != nil {
		t.Fatal("nil Manager.RemoteLoader() should be nil")
	}
	var nilDisposed atomic.Bool
	nilMgr.Post(func() { t.Error("nil Manager.Post should not run fn") }, func() { nilDisposed.Store(true) })
	if !nilDisposed.Load() {
		t.Fatal("nil Manager.Post did not invoke onDisposed")
	}
	var nilGroup *assets.Group
	if nilGroup.MountFS(fstest.MapFS{}) != nil {
		t.Fatal("nil Group.MountFS should return nil")
	}

	// Typed-nil RemoteLoader and MemoryTracker guards.
	var typedNilLoader *stubRemoteLoader
	var typedNilTracker *gamedebug.MemoryTracker

	fs1 := &closableMapFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("one")}}}
	fs2 := &closableMapFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("two")}}}
	fs3 := &closableMapFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("three")}}}

	var (
		shown      *core.Signal[bool]
		mgr        *assets.Manager
		group      *assets.Group
		mgrCtx     context.Context
		postedRan  atomic.Bool
		nilFnCheck atomic.Bool
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shown = core.NewSignal(cx, true)
		return core.Show{
			When: shown.Get,
			Then: func(child *core.Scope) core.Node {
				mgr = assets.NewManager(child,
					assets.WithRemoteLoader(typedNilLoader),
					assets.WithMemoryTracker(typedNilTracker),
				)
				mgrCtx = mgr.Context()
				if mgr.RemoteLoader() != nil {
					t.Errorf("typed-nil WithRemoteLoader left non-nil RemoteLoader")
				}

				// Nil fn on active manager must not panic.
				mgr.Post(nil, func() { t.Error("unexpected onDisposed for active manager") })
				mgr.Post(func() { postedRan.Store(true) }, func() { t.Error("unexpected onDisposed") })

				group = mgr.Group("pack").MountFS(fs1).AddBytes("a", "asset:a.txt")
				// Release keeps owned FS open.
				group.Release()
				if fs1.closes.Load() != 0 {
					t.Errorf("Release closed MountFS early: closes=%d", fs1.closes.Load())
				}
				// SetFS with the same FS keeps ownership and stays open.
				group.SetFS(fs1)
				if fs1.closes.Load() != 0 {
					t.Errorf("SetFS(same) closed MountFS: closes=%d", fs1.closes.Load())
				}
				// MountFS with another FS closes fs1.
				group.MountFS(fs2)
				if fs1.closes.Load() != 1 {
					t.Errorf("MountFS replacement closes=%d, want 1", fs1.closes.Load())
				}
				// Reset closes fs2.
				group.Reset()
				if fs2.closes.Load() != 1 {
					t.Errorf("Reset closes=%d, want 1", fs2.closes.Load())
				}
				// Mount fs3 and verify Load works with typed-nil tracker and disposal closes fs3.
				group.MountFS(fs3).AddBytes("a", "asset:a.txt")
				group.Load(func(err error) {
					if err != nil {
						t.Errorf("Load with fs3 failed: %v", err)
					}
					nilFnCheck.Store(true)
				})
				return core.View{}
			},
		}
	})

	app.WaitUntil(time.Second, func() bool { return postedRan.Load() && nilFnCheck.Load() })
	if fs3.closes.Load() != 0 {
		t.Fatalf("fs3 closed before disposal: closes=%d", fs3.closes.Load())
	}

	app.Post(func() { shown.Set(false) })
	app.Settle()
	if mgrCtx.Err() == nil {
		t.Fatal("Manager.Context() was not cancelled on scope disposal")
	}

	if fs3.closes.Load() != 1 {
		t.Fatalf("scope disposal closes=%d, want 1", fs3.closes.Load())
	}

	// Post after disposal invokes onDisposed immediately.
	var postAfterDispose atomic.Bool
	mgr.Post(func() { t.Error("fn ran after disposal") }, func() { postAfterDispose.Store(true) })
	if !postAfterDispose.Load() {
		t.Fatal("Post after disposal did not invoke onDisposed")
	}
}
