//go:build js && wasm

// Package workpool provides a bounded, reusable goroutine pool for deterministic
// parallel dispatch with zero steady-state allocations.
package workpool

// Runner executes one indexed work item in [0, numTasks).
type Runner interface {
	RunTask(task int)
}

// Run executes r.RunTask(task) sequentially on js/wasm where only a single thread exists.
func Run(_ int, numTasks int, r Runner) {
	for i := range numTasks {
		r.RunTask(i)
	}
}
