package scene_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestManagerSwitchWhenLoadedAsyncAndLoadingView(t *testing.T) {
	gate := make(chan struct{})
	var (
		mgr        *scene.Manager
		am         *assets.Manager
		group      *assets.Group
		events     []string
		oldUpdates int
		nextCalled int
	)

	oldCtrl := &scene.Controller{
		Enter:  func(*core.Scope) { events = append(events, "old:enter") },
		Update: func(time.Duration) { oldUpdates++ },
		Exit:   func() { events = append(events, "old:exit") },
	}
	newCtrl := &scene.Controller{
		Enter: func(*core.Scope) { events = append(events, "new:enter") },
		Exit:  func() { events = append(events, "new:exit") },
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.LoadingView = func(cx *core.Scope, g scene.Loader) core.Node {
			return core.Text{TestID: "scene-loading", Content: "Loading " + g.Name()}
		}
		am = assets.NewManager(cx, assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
			select {
			case <-gate:
				return []byte("ok"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}))
		group = am.Group("level2").AddBytes("data", "level2.dat")
		mgr.Switch(oldCtrl, nil)
		return mgr.View(scene.HostOptions{})
	})

	app.Post(func() {
		mgr.SwitchWhenLoaded(group, func() *scene.Controller {
			nextCalled++
			return newCtrl
		}, scene.Fade(100*time.Millisecond, core.RGB(0x000000)))
	})
	app.Settle()

	if !mgr.Loading() || mgr.LoadingGroup() != group {
		t.Fatalf("Loading=%v LoadingGroup=%v, want true / group", mgr.Loading(), mgr.LoadingGroup())
	}
	if mgr.Current() != oldCtrl {
		t.Fatal("current scene changed before group finished loading")
	}
	if nextCalled != 0 {
		t.Fatalf("next called %d times while still loading", nextCalled)
	}
	if app.Find("id:scene-loading") == nil {
		t.Fatal("LoadingView not mounted while SwitchWhenLoaded is pending")
	}

	// Current scene keeps updating while loading.
	app.Post(func() {
		mgr.Update(16 * time.Millisecond)
	})
	app.Settle()
	if oldUpdates != 1 {
		t.Fatalf("oldUpdates = %d, want 1", oldUpdates)
	}

	// Finish loading: next is called, LoadingView unmounts, transition begins.
	close(gate)
	app.WaitUntil(2*time.Second, func() bool { return mgr.Current() == newCtrl })
	if mgr.Loading() || mgr.LoadingGroup() != nil {
		t.Fatalf("still loading after switch: Loading=%v", mgr.Loading())
	}
	if nextCalled != 1 {
		t.Fatalf("nextCalled = %d, want 1", nextCalled)
	}
	if app.Exists("id:scene-loading") {
		t.Fatal("LoadingView still mounted after switch")
	}
	if !mgr.Transitioning() {
		t.Fatal("expected Fade transition to be active")
	}

	// Finish the fade transition; old scene exits.
	app.Advance(150 * time.Millisecond)
	app.Settle()
	if mgr.Transitioning() {
		t.Fatal("transition did not finish")
	}
	want := "old:enter,new:enter,old:exit"
	if got := strings.Join(events, ","); got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestManagerSwitchWhenLoadedErrorKeepsCurrentScene(t *testing.T) {
	var (
		mgr        *scene.Manager
		am         *assets.Manager
		group      *assets.Group
		gotErr     error
		nextCalled int
		exited     bool
	)

	current := &scene.Controller{
		Exit: func() { exited = true },
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.OnLoadError = func(err error) { gotErr = err }
		am = assets.NewManager(cx,
			assets.WithRetry(0, 0),
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				return nil, errors.New("disk failure")
			}),
		)
		group = am.Group("broken").AddBytes("data", "missing.dat")
		mgr.Switch(current, nil)
		return core.View{}
	})

	app.Post(func() {
		mgr.SwitchWhenLoaded(group, func() *scene.Controller {
			nextCalled++
			return &scene.Controller{}
		}, nil)
	})

	app.WaitUntil(2*time.Second, func() bool { return gotErr != nil })
	if !strings.Contains(gotErr.Error(), "disk failure") {
		t.Fatalf("OnLoadError = %v, want disk failure", gotErr)
	}
	if mgr.LoadErr() == nil || !strings.Contains(mgr.LoadErr().Error(), "disk failure") {
		t.Fatalf("LoadErr = %v, want disk failure", mgr.LoadErr())
	}
	if mgr.Loading() || mgr.LoadingGroup() != nil {
		t.Fatalf("Loading=%v after error, want false", mgr.Loading())
	}
	if mgr.Current() != current || exited || nextCalled != 0 {
		t.Fatalf("current=%v exited=%v nextCalled=%d, want current scene preserved", mgr.Current() == current, exited, nextCalled)
	}
}

func TestManagerSwitchWhenLoadedImmediateAndCancel(t *testing.T) {
	gate := make(chan struct{})
	var (
		mgr        *scene.Manager
		am         *assets.Manager
		slowGroup  *assets.Group
		readyGroup *assets.Group
		slowNext   int
	)
	a := &scene.Controller{}
	b := &scene.Controller{}
	c := &scene.Controller{}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		am = assets.NewManager(cx, assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
			if uri == "slow.dat" {
				select {
				case <-gate:
					return []byte("slow"), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return []byte("fast"), nil
		}))
		slowGroup = am.Group("slow").AddBytes("d", "slow.dat")
		readyGroup = am.Group("ready").AddBytes("d", "fast.dat")
		mgr.Switch(a, nil)
		return core.View{}
	})

	// Preload readyGroup, then SwitchWhenLoaded switches synchronously.
	app.Post(func() { readyGroup.Load(nil) })
	app.WaitUntil(2*time.Second, func() bool { return readyGroup.Done() })

	app.Post(func() {
		mgr.SwitchWhenLoaded(readyGroup, func() *scene.Controller { return b }, nil)
	})
	app.Settle()
	if mgr.Current() != b || mgr.Loading() {
		t.Fatalf("already-loaded group did not switch immediately: cur=%v loading=%v", mgr.Current() == b, mgr.Loading())
	}

	// Start slow load, then cancel it via ReleaseGroup -> Loading clears and current stays.
	app.Post(func() {
		mgr.SwitchWhenLoaded(slowGroup, func() *scene.Controller {
			slowNext++
			return c
		}, nil)
	})
	app.Settle()
	if !mgr.Loading() {
		t.Fatal("expected Loading() == true while slowGroup loads")
	}
	app.Post(func() {
		am.ReleaseGroup("slow")
	})
	app.Settle()
	if mgr.Loading() || mgr.Current() != b {
		t.Fatalf("after ReleaseGroup: Loading=%v Current==b:%v", mgr.Loading(), mgr.Current() == b)
	}

	// Start slow load again, then supersede it with Switch(c, nil) before gate closes.
	app.Post(func() {
		mgr.SwitchWhenLoaded(slowGroup, func() *scene.Controller {
			slowNext++
			return a
		}, nil)
	})
	app.Settle()
	app.Post(func() {
		mgr.Switch(c, nil)
	})
	app.Settle()
	close(gate)
	app.WaitUntil(2*time.Second, func() bool { return slowGroup.Done() })
	app.Settle()
	if mgr.Current() != c || slowNext != 0 {
		t.Fatalf("superseded SwitchWhenLoaded ran: cur==c:%v slowNext=%d", mgr.Current() == c, slowNext)
	}
}

func TestManagerReloadImmediateTransitionAndStack(t *testing.T) {
	var (
		mgr    *scene.Manager
		events []string
		enters int
	)

	base := &scene.Controller{
		Enter: func(*core.Scope) { events = append(events, "base:enter") },
		Exit:  func() { events = append(events, "base:exit") },
	}
	top := &scene.Controller{
		Enter: func(cx *core.Scope) {
			enters++
			id := enters
			events = append(events, "top:enter")
			cx.Cleanup(func() {
				if id == 1 {
					events = append(events, "top:cleanup1")
				} else {
					events = append(events, "top:cleanup")
				}
			})
		},
		Exit: func() { events = append(events, "top:exit") },
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		// Reload on empty stack is a safe no-op.
		mgr.Reload(nil)
		mgr.Switch(base, nil)
		mgr.Push(top)
		return mgr.View(scene.HostOptions{})
	})

	// Immediate reload exits old top (running its scope cleanup) and re-enters top; base stays alive.
	app.Post(func() {
		mgr.Reload(nil)
	})
	app.Settle()
	if mgr.Depth() != 2 || mgr.Current() != top {
		t.Fatalf("Depth=%d Current==top:%v", mgr.Depth(), mgr.Current() == top)
	}
	want1 := "base:enter,top:enter,top:exit,top:cleanup1,top:enter"
	if got := strings.Join(events, ","); got != want1 {
		t.Fatalf("after immediate Reload: events = %q, want %q", got, want1)
	}

	// Reload with transition enters fresh top immediately and exits previous top when transition completes; base still stays alive.
	events = nil
	app.Post(func() {
		mgr.Reload(scene.Fade(100*time.Millisecond, core.RGB(0x000000)))
	})
	app.Settle()
	if !mgr.Transitioning() {
		t.Fatal("expected transition to be active after Reload(Fade)")
	}
	if got := strings.Join(events, ","); got != "top:enter" {
		t.Fatalf("during transition: events = %q, want top:enter", got)
	}
	app.Advance(150 * time.Millisecond)
	app.Settle()
	if mgr.Transitioning() || mgr.Depth() != 2 || mgr.Current() != top {
		t.Fatalf("after transition: Transitioning=%v Depth=%d Current==top:%v", mgr.Transitioning(), mgr.Depth(), mgr.Current() == top)
	}
	want2 := "top:enter,top:exit,top:cleanup"
	if got := strings.Join(events, ","); got != want2 {
		t.Fatalf("after transition Reload: events = %q, want %q", got, want2)
	}
}

type idleLoader struct {
	name string
}

func (l *idleLoader) Name() string            { return l.name }
func (l *idleLoader) Load(onDone func(error)) {}
func (l *idleLoader) Progress() float64       { return 0 }
func (l *idleLoader) Loading() bool           { return false }
func (l *idleLoader) Done() bool              { return false }
func (l *idleLoader) Err() error              { return nil }

func TestManagerSwitchWhenLoadedIdleLoaderCancelsCleanly(t *testing.T) {
	var mgr *scene.Manager
	base := &scene.Controller{}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Switch(base, nil)
		return mgr.View(scene.HostOptions{})
	})

	app.Post(func() {
		mgr.SwitchWhenLoaded(&idleLoader{name: "idle"}, func() *scene.Controller {
			t.Error("next should not be called for idle loader")
			return &scene.Controller{}
		}, nil)
	})
	app.Settle()

	if mgr.Loading() || mgr.LoadingGroup() != nil {
		t.Fatalf("expected idle loader to cancel pending switch cleanly: Loading=%v", mgr.Loading())
	}
	if mgr.Current() != base {
		t.Fatal("current scene changed unexpectedly")
	}
}
