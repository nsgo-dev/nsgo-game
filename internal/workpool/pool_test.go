package workpool_test

import (
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/workpool"
)

type countRunner struct {
	seen []atomic.Int32
}

func (r *countRunner) RunTask(task int) {
	r.seen[task].Add(1)
}

func TestRunExecutesEveryTaskOnceZeroAllocs(t *testing.T) {
	r := &countRunner{seen: make([]atomic.Int32, 32)}
	// Warm pool once.
	workpool.Run(8, len(r.seen), r)
	for i := range r.seen {
		if got := r.seen[i].Swap(0); got != 1 {
			t.Fatalf("warmup task %d ran %d times, want 1", i, got)
		}
	}

	// testing.AllocsPerRun executes fn once for warmup plus N measured runs.
	allocs := testing.AllocsPerRun(50, func() {
		workpool.Run(8, len(r.seen), r)
	})
	if allocs != 0 {
		t.Fatalf("workpool.Run allocated %.2f times/run, want 0", allocs)
	}
	for i := range r.seen {
		if got := r.seen[i].Load(); got != 51 {
			t.Fatalf("task %d ran %d times, want 51", i, got)
		}
	}
}

type panicRunner struct{}

func (panicRunner) RunTask(task int) {
	if task == 3 {
		panic("boom")
	}
}

func TestRunRecoversAndRepanicsWithoutWedgingPool(t *testing.T) {
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		workpool.Run(4, 8, panicRunner{})
	}()
	if recovered != "boom" {
		t.Fatalf("recovered = %v, want boom", recovered)
	}
	// Pool must remain healthy after a panic.
	r := &countRunner{seen: make([]atomic.Int32, 8)}
	workpool.Run(4, 8, r)
	for i := range r.seen {
		if got := r.seen[i].Load(); got != 1 {
			t.Fatalf("post-panic task %d ran %d times, want 1", i, got)
		}
	}
}
