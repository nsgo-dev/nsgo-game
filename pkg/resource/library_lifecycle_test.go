package resource_test

import (
	"io/fs"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestLibraryReleaseAndReloadAfterRelease(t *testing.T) {
	// Nil library and unloaded paths are safe no-ops.
	var nilLib *resource.Library
	nilLib.Retain("materials/stone.material.yaml")
	if nilLib.Release("materials/stone.material.yaml") {
		t.Fatal("nil Library.Release returned true")
	}

	fsys := fstest.MapFS{
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#111111'\n")},
	}
	lib := resource.NewLibrary(fsys)

	lib.Retain("materials/stone.material.yaml") // unloaded path: no-op
	if lib.Release("materials/stone.material.yaml") {
		t.Fatal("Release of unloaded path returned true")
	}

	first, err := lib.Material("materials/stone.material.yaml")
	if err != nil {
		t.Fatalf("Material: %v", err)
	}
	if !lib.Loaded("materials/stone.material.yaml") {
		t.Fatal("Loaded = false after Load")
	}
	if got := lib.Paths(); !slices.Equal(got, []string{"materials/stone.material.yaml"}) {
		t.Fatalf("Paths = %v, want [materials/stone.material.yaml]", got)
	}

	// Release drops a directly loaded entry immediately.
	if !lib.Release("materials/stone.material.yaml") {
		t.Fatal("Release returned false for directly loaded path")
	}
	if lib.Loaded("materials/stone.material.yaml") {
		t.Fatal("Loaded = true after Release")
	}
	if got := lib.Paths(); len(got) != 0 {
		t.Fatalf("Paths after Release = %v, want empty", got)
	}
	if lib.Release("materials/stone.material.yaml") {
		t.Fatal("second Release returned true")
	}

	// Hot reload of a released path is ignored and does not bump Revision or mutate old pointer.
	revBefore := lib.Revision()
	loaded, err := lib.Reload("materials/stone.material.yaml", []byte("type: material\nversion: 1\nbaseColor: '#222222'\n"))
	if loaded || err != nil {
		t.Fatalf("Reload after Release = (%v, %v), want (false, nil)", loaded, err)
	}
	if lib.Revision() != revBefore {
		t.Fatalf("Revision changed on released path reload: %d -> %d", revBefore, lib.Revision())
	}
	if first.BaseColor != "#111111" {
		t.Fatalf("released pointer was mutated: baseColor = %q", first.BaseColor)
	}
	if _, loadedFile, err := lib.ReloadFile("materials/stone.material.yaml"); loadedFile || err != nil {
		t.Fatalf("ReloadFile after Release = (%v, %v), want (false, nil)", loadedFile, err)
	}

	// Update file on disk and load again: must parse fresh value with new pointer.
	fsys["materials/stone.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#333333'\n")}
	second, err := lib.Material("materials/stone.material.yaml")
	if err != nil {
		t.Fatalf("second Material: %v", err)
	}
	if second == first {
		t.Fatal("Load after Release returned the old pointer")
	}
	if second.BaseColor != "#333333" {
		t.Fatalf("second.BaseColor = %q, want #333333", second.BaseColor)
	}
}

func TestLibraryRetainCountsReferences(t *testing.T) {
	fsys := fstest.MapFS{
		"curves/jump.curve.yaml": &fstest.MapFile{Data: []byte("type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n")},
	}
	lib := resource.NewLibrary(fsys)

	if _, err := lib.Load("curves/jump.curve.yaml"); err != nil {
		t.Fatalf("Load: %v", err)
	}
	lib.Retain("curves/jump.curve.yaml")
	lib.Retain("curves/jump.curve.yaml")

	// First two Releases drop the two Retain holds; direct Load still keeps it cached.
	if lib.Release("curves/jump.curve.yaml") {
		t.Fatal("1st Release evicted while still retained")
	}
	if !lib.Loaded("curves/jump.curve.yaml") {
		t.Fatal("evicted after 1st Release")
	}
	if lib.Release("curves/jump.curve.yaml") {
		t.Fatal("2nd Release evicted while direct Load still held it")
	}
	if !lib.Loaded("curves/jump.curve.yaml") {
		t.Fatal("evicted after 2nd Release")
	}

	// Third Release drops the direct Load hold and evicts the cache entry.
	if !lib.Release("curves/jump.curve.yaml") {
		t.Fatal("3rd Release did not evict")
	}
	if lib.Loaded("curves/jump.curve.yaml") {
		t.Fatal("still loaded after 3rd Release")
	}
}

type countingBlockingFS struct {
	base  fs.FS
	mu    sync.Mutex
	reads map[string]int
	gates map[string]chan struct{}
	enter map[string]chan struct{}
}

func (c *countingBlockingFS) Open(name string) (fs.File, error) {
	c.mu.Lock()
	if c.reads == nil {
		c.reads = map[string]int{}
	}
	c.reads[name]++
	enter := c.enter[name]
	gate := c.gates[name]
	c.mu.Unlock()

	if enter != nil {
		select {
		case enter <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	return c.base.Open(name)
}

func TestLibraryConcurrentLoadsSamePathDeduplicateAndDifferentPathsRunInParallel(t *testing.T) {
	gateA := make(chan struct{})
	enterA := make(chan struct{}, 1)
	gateB := make(chan struct{})
	enterB := make(chan struct{}, 1)

	cfs := &countingBlockingFS{
		base: fstest.MapFS{
			"materials/a.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: A\n")},
			"materials/b.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: B\n")},
		},
		gates: map[string]chan struct{}{
			"materials/a.material.yaml": gateA,
			"materials/b.material.yaml": gateB,
		},
		enter: map[string]chan struct{}{
			"materials/a.material.yaml": enterA,
			"materials/b.material.yaml": enterB,
		},
	}
	lib := resource.NewLibrary(cfs)

	// Start concurrent loads of A and B: both must enter Open before either gate closes,
	// proving Load does not hold lib.mu across I/O and parsing.
	const callersPerPath = 8
	var wg sync.WaitGroup
	resultsA := make([]*resource.Material, callersPerPath)
	resultsB := make([]*resource.Material, callersPerPath)
	var loadErr atomic.Value

	for i := range callersPerPath {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			m, err := lib.Material("materials/a.material.yaml")
			if err != nil {
				loadErr.Store(err)
				return
			}
			resultsA[idx] = m
		}(i)
		go func(idx int) {
			defer wg.Done()
			m, err := lib.Material("materials/b.material.yaml")
			if err != nil {
				loadErr.Store(err)
				return
			}
			resultsB[idx] = m
		}(i)
	}

	<-enterA
	<-enterB
	close(gateA)
	close(gateB)
	wg.Wait()

	if err := loadErr.Load(); err != nil {
		t.Fatalf("concurrent Material failed: %v", err)
	}
	for i := 1; i < callersPerPath; i++ {
		if resultsA[i] != resultsA[0] {
			t.Fatalf("resultsA[%d] != resultsA[0]", i)
		}
		if resultsB[i] != resultsB[0] {
			t.Fatalf("resultsB[%d] != resultsB[0]", i)
		}
	}
	cfs.mu.Lock()
	readsA, readsB := cfs.reads["materials/a.material.yaml"], cfs.reads["materials/b.material.yaml"]
	cfs.mu.Unlock()
	if readsA != 1 || readsB != 1 {
		t.Fatalf("reads = (A:%d, B:%d), want (1, 1)", readsA, readsB)
	}
}

func TestLibraryConcurrentLoadRetainReleaseStress(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nopacity: 0.5\n")},
		"curves/ease.curve.yaml":        &fstest.MapFile{Data: []byte("type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n")},
	}
	lib := resource.NewLibrary(fsys)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if _, err := lib.Load("materials/stone.material.yaml"); err != nil {
					t.Errorf("Load stone: %v", err)
					return
				}
				lib.Retain("materials/stone.material.yaml")
				_ = lib.Loaded("materials/stone.material.yaml")
				_ = lib.Paths()
				lib.Release("materials/stone.material.yaml")
				lib.Release("materials/stone.material.yaml")
				if _, err := lib.Load("curves/ease.curve.yaml"); err != nil {
					t.Errorf("Load ease: %v", err)
					return
				}
				lib.Release("curves/ease.curve.yaml")
			}
		}()
	}
	wg.Wait()
}

type panicOnceFS struct {
	base    fs.FS
	entered chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func (p *panicOnceFS) Open(name string) (fs.File, error) {
	shouldPanic := false
	p.once.Do(func() {
		shouldPanic = true
		close(p.entered)
		<-p.gate
	})
	if shouldPanic {
		panic("boom in fs.Open")
	}
	return p.base.Open(name)
}

func TestLibraryLoadPanicCleansUpInflightAndUnblocksWaiters(t *testing.T) {
	pfs := &panicOnceFS{
		base: fstest.MapFS{
			"materials/stone.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Stone\n")},
		},
		entered: make(chan struct{}),
		gate:    make(chan struct{}),
	}
	lib := resource.NewLibrary(pfs)

	panicked := make(chan any, 1)
	go func() {
		defer func() {
			panicked <- recover()
		}()
		_, _ = lib.Load("materials/stone.material.yaml")
	}()

	<-pfs.entered
	waiterErr := make(chan error, 1)
	go func() {
		_, err := lib.Load("materials/stone.material.yaml")
		waiterErr <- err
	}()

	// Wait briefly for the waiter to attach to inflight, then release the panicking leader.
	close(pfs.gate)
	if r := <-panicked; r == nil {
		t.Fatal("leader did not panic")
	}
	// Waiter either observed the leader panic error or retried cleanly after cleanup; it must not deadlock.
	<-waiterErr

	// Subsequent Load must succeed instead of hanging on a stale inflight entry.
	mat, err := lib.Material("materials/stone.material.yaml")
	if err != nil {
		t.Fatalf("Material after panic recovery: %v", err)
	}
	if mat.Name != "Stone" {
		t.Fatalf("mat.Name = %q, want Stone", mat.Name)
	}
}

func TestLibrarySourceFollowsLoadAndRelease(t *testing.T) {
	const path = "materials/stone.material.yaml"
	data := []byte("type: material\nversion: 1\nbaseColor: '#111111'\n")
	lib := resource.NewLibrary(fstest.MapFS{path: &fstest.MapFile{Data: data}})

	if _, ok := lib.Source(path); ok {
		t.Fatal("Source reported bytes before Load")
	}
	if _, err := lib.Load(path); err != nil {
		t.Fatalf("Load: %v", err)
	}
	got, ok := lib.Source(path)
	if !ok || string(got) != string(data) {
		t.Fatalf("Source after Load = %q, %v; want %q, true", got, ok, data)
	}
	if !lib.Release(path) {
		t.Fatal("Release returned false for directly loaded path")
	}
	if got, ok := lib.Source(path); ok {
		t.Fatalf("Source after Release = %q, true; want released bytes dropped", got)
	}
}
