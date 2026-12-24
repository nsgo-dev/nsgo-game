package assets_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakeSubpackageHost struct {
	mu            sync.Mutex
	loaded        map[string]bool
	loadCalls     []string
	prefetchCalls []string

	onLoad     func(ctx context.Context, name string, onProgress func(assets.SubpackageProgress)) error
	onPrefetch func(ctx context.Context, name string) error
}

func newFakeSubpackageHost() *fakeSubpackageHost {
	return &fakeSubpackageHost{loaded: map[string]bool{}}
}

func (h *fakeSubpackageHost) LoadSubpackage(ctx context.Context, name string, onProgress func(assets.SubpackageProgress)) error {
	h.mu.Lock()
	h.loadCalls = append(h.loadCalls, name)
	fn := h.onLoad
	h.mu.Unlock()

	var err error
	if fn != nil {
		err = fn(ctx, name, onProgress)
	}
	if err == nil {
		h.mu.Lock()
		h.loaded[name] = true
		h.mu.Unlock()
	}
	return err
}

func (h *fakeSubpackageHost) PreDownloadSubpackage(ctx context.Context, name string) error {
	h.mu.Lock()
	h.prefetchCalls = append(h.prefetchCalls, name)
	fn := h.onPrefetch
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, name)
	}
	return nil
}

func (h *fakeSubpackageHost) isLoaded(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loaded[name]
}

func (h *fakeSubpackageHost) loadCount(name string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.loadCalls {
		if c == name {
			n++
		}
	}
	return n
}

func (h *fakeSubpackageHost) prefetchCount(name string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.prefetchCalls {
		if c == name {
			n++
		}
	}
	return n
}

func waitSubpkgDone(t *testing.T, app *nsgotest.App, ch <-chan error) error {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.Advance(16 * time.Millisecond)
		select {
		case err := <-ch:
			return err
		default:
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for subpackage load")
	return nil
}

func waitProgressAtLeast(t *testing.T, app *nsgotest.App, g *assets.Group, want float64) float64 {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.Advance(16 * time.Millisecond)
		got := g.Progress()
		if got >= want-1e-6 {
			return got
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for progress >= %v (got %v)", want, g.Progress())
	return g.Progress()
}

func TestSubpackageGroupLoadsThroughFakeHostWithFoldedProgress(t *testing.T) {
	host := newFakeSubpackageHost()
	stepProgress := make(chan struct{})
	finishSubpkg := make(chan struct{})
	finishAsset1 := make(chan struct{})
	finishAsset2 := make(chan struct{})

	host.onLoad = func(ctx context.Context, name string, onProgress func(assets.SubpackageProgress)) error {
		if name != "chapter1" {
			return fmt.Errorf("unexpected subpackage %q", name)
		}
		onProgress(assets.SubpackageProgress{LoadedBytes: 50, TotalBytes: 100})
		close(stepProgress)
		select {
		case <-finishSubpkg:
			onProgress(assets.SubpackageProgress{LoadedBytes: 100, TotalBytes: 100})
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host: host,
				Subpackages: map[string][]string{
					"chapter1": {"level1", "level2"},
				},
			}),
			assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
				switch uri {
				case "asset:boot/logo.bin":
					return []byte("boot-logo"), nil
				case "asset:level1/a.bin":
					if !host.isLoaded("chapter1") {
						return nil, errors.New("read asset before subpackage loaded")
					}
					<-finishAsset1
					return []byte("a-bytes"), nil
				case "asset:level1/b.bin":
					if !host.isLoaded("chapter1") {
						return nil, errors.New("read asset before subpackage loaded")
					}
					<-finishAsset2
					return []byte("b-bytes"), nil
				case "asset:level2/c.bin":
					if !host.isLoaded("chapter1") {
						return nil, errors.New("read asset before subpackage loaded")
					}
					return []byte("c-bytes"), nil
				default:
					return nil, fmt.Errorf("unexpected uri %q", uri)
				}
			}),
		)
		return core.View{}
	})

	// Check SubpackageForGroup mapping.
	if pkg, ok := mgr.SubpackageForGroup("level1"); !ok || pkg != "chapter1" {
		t.Fatalf("SubpackageForGroup(level1) = (%q, %v), want (chapter1, true)", pkg, ok)
	}
	if pkg, ok := mgr.SubpackageForGroup("boot"); ok || pkg != "" {
		t.Fatalf("SubpackageForGroup(boot) = (%q, %v), want (\"\", false)", pkg, ok)
	}

	// Main-package group loads without touching the subpackage host.
	bootDone := make(chan error, 1)
	mgr.Group("boot").AddBytes("logo", "asset:boot/logo.bin")
	mgr.LoadGroup("boot", func(err error) { bootDone <- err })
	if err := waitSubpkgDone(t, app, bootDone); err != nil {
		t.Fatalf("LoadGroup(boot): %v", err)
	}
	if host.loadCount("chapter1") != 0 {
		t.Fatalf("boot triggered subpackage load: %v", host.loadCalls)
	}

	// Subpackage group loads subpackage first with progress folded into Group.Progress.
	level1Done := make(chan error, 1)
	level1 := mgr.Group("level1").
		AddBytes("a", "asset:level1/a.bin").
		AddBytes("b", "asset:level1/b.bin")
	mgr.LoadGroup("level1", func(err error) { level1Done <- err })

	<-stepProgress
	// 50% of subpackage * 0.5 weight = 0.25.
	got := waitProgressAtLeast(t, app, level1, 0.25)
	if !(got <= 0.30) {
		t.Fatalf("mid-subpackage progress = %v, want ~0.25", got)
	}

	// Complete subpackage -> progress reaches 0.5 before assets finish.
	close(finishSubpkg)
	got = waitProgressAtLeast(t, app, level1, 0.50)
	if !(got <= 0.55) {
		t.Fatalf("post-subpackage progress = %v, want ~0.50", got)
	}

	// Complete first asset -> progress reaches 0.75.
	close(finishAsset1)
	got = waitProgressAtLeast(t, app, level1, 0.75)
	if !(got <= 0.80) {
		t.Fatalf("after 1/2 assets progress = %v, want ~0.75", got)
	}

	// Complete second asset -> group finishes at 1.0.
	close(finishAsset2)
	if err := waitSubpkgDone(t, app, level1Done); err != nil {
		t.Fatalf("LoadGroup(level1): %v", err)
	}
	if level1.Progress() != 1 || !level1.Done() {
		t.Fatalf("level1 progress=%v done=%v, want 1/true", level1.Progress(), level1.Done())
	}
	if b, ok := level1.Bytes("a"); !ok || string(b) != "a-bytes" {
		t.Fatalf("level1.Bytes(a) = (%q, %v)", b, ok)
	}
	if host.loadCount("chapter1") != 1 {
		t.Fatalf("chapter1 load count = %d, want 1", host.loadCount("chapter1"))
	}

	// Second group in the same subpackage reuses the loaded subpackage without calling LoadSubpackage again.
	level2Done := make(chan error, 1)
	mgr.Group("level2").AddBytes("c", "asset:level2/c.bin")
	mgr.LoadGroup("level2", func(err error) { level2Done <- err })
	if err := waitSubpkgDone(t, app, level2Done); err != nil {
		t.Fatalf("LoadGroup(level2): %v", err)
	}
	if host.loadCount("chapter1") != 1 {
		t.Fatalf("chapter1 loaded %d times, want 1", host.loadCount("chapter1"))
	}
}

func TestSubpackageConcurrentGroupsDeduplicateAndCancelOnlyLastWaiter(t *testing.T) {
	host := newFakeSubpackageHost()
	started := make(chan struct{})
	releaseHost := make(chan struct{})
	var ctxCancelled atomic.Bool

	host.onLoad = func(ctx context.Context, name string, onProgress func(assets.SubpackageProgress)) error {
		close(started)
		onProgress(assets.SubpackageProgress{Progress: 0.4})
		select {
		case <-releaseHost:
			return nil
		case <-ctx.Done():
			ctxCancelled.Store(true)
			return ctx.Err()
		}
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:        host,
				Subpackages: map[string][]string{"chapter1": {"level1", "level2"}},
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte(uri), nil
			}),
		)
		return core.View{}
	})

	done2 := make(chan error, 1)
	mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.Group("level2").AddBytes("b", "asset:level2/b.bin")
	mgr.LoadGroup("level1", nil)
	mgr.LoadGroup("level2", func(err error) { done2 <- err })

	<-started
	// Each group's ensure runs on its own goroutine, so wait until both have joined the shared call (the host's 0.4 progress reaches a group only through a registered listener) before releasing level1; otherwise level1 can be the only waiter, its release cancels the call, and level2 starts a second load.
	sharedProgress := 0.4 * assets.DefaultSubpackageProgressWeight
	waitProgressAtLeast(t, app, mgr.Group("level1"), sharedProgress)
	waitProgressAtLeast(t, app, mgr.Group("level2"), sharedProgress)
	// Releasing level1 while level2 is still waiting must not cancel the shared subpackage load.
	mgr.ReleaseGroup("level1")
	close(releaseHost)

	if err := waitSubpkgDone(t, app, done2); err != nil {
		t.Fatalf("LoadGroup(level2): %v", err)
	}
	if ctxCancelled.Load() {
		t.Fatal("shared subpackage load was cancelled while a sibling group was still waiting")
	}
	if host.loadCount("chapter1") != 1 {
		t.Fatalf("chapter1 load count = %d, want 1", host.loadCount("chapter1"))
	}
}

func TestSubpackageCancelLastWaiterCancelsHostContext(t *testing.T) {
	host := newFakeSubpackageHost()
	started := make(chan struct{})
	cancelled := make(chan struct{})

	host.onLoad = func(ctx context.Context, name string, _ func(assets.SubpackageProgress)) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}

	var mgr *assets.Manager
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:        host,
				Subpackages: map[string][]string{"chapter1": {"level1"}},
			}),
		)
		return core.View{}
	})

	mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.LoadGroup("level1", nil)
	<-started
	mgr.ReleaseGroup("level1")

	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for subpackage load cancellation")
	}
}

func TestSubpackageErrorAndRetry(t *testing.T) {
	host := newFakeSubpackageHost()
	var attempts atomic.Int32
	boom := errors.New("network timeout")
	host.onLoad = func(_ context.Context, _ string, _ func(assets.SubpackageProgress)) error {
		if attempts.Add(1) == 1 {
			return boom
		}
		return nil
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:        host,
				Subpackages: map[string][]string{"chapter1": {"level1"}},
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte("ok"), nil
			}),
		)
		return core.View{}
	})

	first := make(chan error, 1)
	mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.LoadGroup("level1", func(err error) { first <- err })
	if err := waitSubpkgDone(t, app, first); !errors.Is(err, boom) {
		t.Fatalf("first LoadGroup err = %v, want %v", err, boom)
	}

	retry := make(chan error, 1)
	mgr.LoadGroup("level1", func(err error) { retry <- err })
	if err := waitSubpkgDone(t, app, retry); err != nil {
		t.Fatalf("retry LoadGroup err = %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2", attempts.Load())
	}
}

func TestSubpackagePrefetchMapsToHostPreDownload(t *testing.T) {
	host := newFakeSubpackageHost()
	started := make(chan struct{})
	finish := make(chan struct{})
	done := make(chan struct{})

	host.onPrefetch = func(ctx context.Context, name string) error {
		close(started)
		select {
		case <-finish:
			close(done)
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:        host,
				Subpackages: map[string][]string{"chapter1": {"level1", "level2"}},
			}),
			assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) { return []byte("x"), nil }),
		)
		return core.View{}
	})

	// Main-package group is ignored by Prefetch.
	mgr.Prefetch("boot")
	// Two groups in the same subpackage deduplicate to one pre-download.
	mgr.Prefetch("level1")
	mgr.Prefetch("level2")

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PreDownloadSubpackage")
	}
	close(finish)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PreDownloadSubpackage completion")
	}

	if host.prefetchCount("chapter1") != 1 {
		t.Fatalf("prefetch count for chapter1 = %d, want 1", host.prefetchCount("chapter1"))
	}
	if len(host.prefetchCalls) != 1 {
		t.Fatalf("prefetch calls = %v, want [chapter1]", host.prefetchCalls)
	}

	// After loading chapter1, Prefetch becomes a no-op.
	loadDone := make(chan error, 1)
	mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.LoadGroup("level1", func(err error) { loadDone <- err })
	if err := waitSubpkgDone(t, app, loadDone); err != nil {
		t.Fatalf("LoadGroup: %v", err)
	}
	mgr.Prefetch("level2")
	if host.prefetchCount("chapter1") != 1 {
		t.Fatalf("prefetch ran again after subpackage loaded: %d", host.prefetchCount("chapter1"))
	}
}

func TestSubpackageCollapsesToMainWithoutHost(t *testing.T) {
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:        nil,
				Subpackages: map[string][]string{"chapter1": {"level1"}},
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte("main:" + uri), nil
			}),
		)
		return core.View{}
	})

	if pkg, ok := mgr.SubpackageForGroup("level1"); ok || pkg != "" {
		t.Fatalf("SubpackageForGroup without host = (%q, %v), want (\"\", false)", pkg, ok)
	}
	done := make(chan error, 1)
	mgr.Prefetch("level1") // no-op without host
	mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.LoadGroup("level1", func(err error) { done <- err })
	if err := waitSubpkgDone(t, app, done); err != nil {
		t.Fatalf("LoadGroup without host: %v", err)
	}
	if b, ok := mgr.Group("level1").Bytes("a"); !ok || string(b) != "main:asset:level1/a.bin" {
		t.Fatalf("bytes = (%q, %v)", b, ok)
	}
}

func TestSubpackageInvalidConfigFailsLoadCleanly(t *testing.T) {
	host := newFakeSubpackageHost()
	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host: host,
				Subpackages: map[string][]string{
					"a": {"lvl"},
					"b": {"lvl"},
				},
			}),
		)
		return core.View{}
	})

	done := make(chan error, 1)
	mgr.LoadGroup("lvl", func(err error) { done <- err })
	err := waitSubpkgDone(t, app, done)
	if err == nil {
		t.Fatal("expected error for duplicate group across subpackages")
	}
}

func TestSubpackageRetryImmediatelyAfterCancelDoesNotJoinCancelledCall(t *testing.T) {
	host := newFakeSubpackageHost()
	firstStarted := make(chan struct{})
	firstCtxCancelled := make(chan struct{})
	releaseFirstCleanup := make(chan struct{})
	var calls atomic.Int32

	host.onLoad = func(ctx context.Context, name string, _ func(assets.SubpackageProgress)) error {
		n := calls.Add(1)
		if n == 1 {
			close(firstStarted)
			<-ctx.Done()
			close(firstCtxCancelled)
			// Hold the first call open while the caller immediately starts a fresh load.
			<-releaseFirstCleanup
			return ctx.Err()
		}
		return nil
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:        host,
				Subpackages: map[string][]string{"chapter1": {"level1"}},
			}),
			assets.WithReadAsset(func(_ context.Context, uri string) ([]byte, error) {
				return []byte("ok:" + uri), nil
			}),
		)
		return core.View{}
	})

	mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.LoadGroup("level1", nil)
	<-firstStarted
	mgr.ReleaseGroup("level1")
	<-firstCtxCancelled

	// While the cancelled first host call has not returned yet, starting a new LoadGroup
	// must open a fresh call rather than attaching to the doomed in-flight call.
	retryDone := make(chan error, 1)
	mgr.LoadGroup("level1", func(err error) { retryDone <- err })
	if err := waitSubpkgDone(t, app, retryDone); err != nil {
		close(releaseFirstCleanup)
		t.Fatalf("retry LoadGroup after cancel failed: %v", err)
	}
	close(releaseFirstCleanup)
	if calls.Load() != 2 {
		t.Fatalf("host LoadSubpackage calls = %d, want 2", calls.Load())
	}
}

func TestSubpackageNaNProgressAndWeightIgnored(t *testing.T) {
	host := newFakeSubpackageHost()
	host.onLoad = func(_ context.Context, _ string, onProgress func(assets.SubpackageProgress)) error {
		onProgress(assets.SubpackageProgress{Progress: math.NaN()})
		onProgress(assets.SubpackageProgress{Progress: 0.5})
		return nil
	}

	var mgr *assets.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx,
			assets.WithSubpackages(assets.SubpackageOptions{
				Host:           host,
				Subpackages:    map[string][]string{"chapter1": {"level1"}},
				ProgressWeight: math.NaN(),
			}),
			assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) {
				return []byte("ok"), nil
			}),
		)
		return core.View{}
	})

	done := make(chan error, 1)
	g := mgr.Group("level1").AddBytes("a", "asset:level1/a.bin")
	mgr.LoadGroup("level1", func(err error) { done <- err })
	if err := waitSubpkgDone(t, app, done); err != nil {
		t.Fatalf("LoadGroup: %v", err)
	}
	if p := g.Progress(); math.IsNaN(p) || p != 1 {
		t.Fatalf("progress = %v, want 1", p)
	}
}
