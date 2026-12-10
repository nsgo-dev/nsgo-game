//go:build !(js && wasm)

// Package workpool provides a bounded, reusable goroutine pool for deterministic
// parallel dispatch with zero steady-state allocations.
package workpool

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// Runner executes one indexed work item in [0, numTasks).
// Each task index is executed exactly once and never concurrently with itself.
type Runner interface {
	RunTask(task int)
}

type poolJob struct {
	runner    Runner
	numTasks  int32
	nextTask  atomic.Int32
	remaining atomic.Int32
	panicked  atomic.Bool
	done      chan struct{}
	workers   []*poolWorker
	panicMu   sync.Mutex
	panicVal  any
	panicTask int32
	hasPanic  bool
}

func (j *poolJob) work() {
	for {
		if j.panicked.Load() {
			return
		}
		task := j.nextTask.Add(1) - 1
		if task >= j.numTasks {
			return
		}
		j.runTaskSafe(task)
	}
}

func (j *poolJob) runTaskSafe(task int32) {
	defer func() {
		if r := recover(); r != nil {
			j.panicked.Store(true)
			j.panicMu.Lock()
			if !j.hasPanic || task < j.panicTask {
				j.hasPanic = true
				j.panicTask = task
				j.panicVal = r
			}
			j.panicMu.Unlock()
		}
	}()
	j.runner.RunTask(int(task))
}

type poolWorker struct {
	jobCh chan *poolJob
}

type pool struct {
	mu       sync.Mutex
	idle     []*poolWorker
	freeJobs []*poolJob
	spawned  int
}

var globalPool pool

func maxWorkers() int {
	return max(64, runtime.GOMAXPROCS(0)*2)
}

func (p *pool) acquireJob(wantHelpers int) *poolJob {
	maxHelpers := maxWorkers() - 1
	var job *poolJob

	p.mu.Lock()
	if n := len(p.freeJobs); n > 0 {
		job = p.freeJobs[n-1]
		p.freeJobs[n-1] = nil
		p.freeJobs = p.freeJobs[:n-1]
	}
	if job == nil {
		job = &poolJob{
			done:    make(chan struct{}, 1),
			workers: make([]*poolWorker, 0, max(wantHelpers, 8)),
		}
	} else {
		job.workers = job.workers[:0]
	}

	for len(job.workers) < wantHelpers && len(p.idle) > 0 {
		last := len(p.idle) - 1
		w := p.idle[last]
		p.idle[last] = nil
		p.idle = p.idle[:last]
		job.workers = append(job.workers, w)
	}

	need := wantHelpers - len(job.workers)
	canSpawn := 0
	if need > 0 && p.spawned < maxHelpers {
		canSpawn = min(need, maxHelpers-p.spawned)
		p.spawned += canSpawn
		if cap(p.idle) < p.spawned {
			grown := make([]*poolWorker, len(p.idle), p.spawned)
			copy(grown, p.idle)
			p.idle = grown
		}
	}
	p.mu.Unlock()

	for range canSpawn {
		w := &poolWorker{jobCh: make(chan *poolJob, 1)}
		go p.runWorker(w)
		job.workers = append(job.workers, w)
	}
	return job
}

func (p *pool) releaseWorker(w *poolWorker) {
	p.mu.Lock()
	p.idle = append(p.idle, w)
	p.mu.Unlock()
}

func (p *pool) releaseJob(job *poolJob) {
	job.runner = nil
	job.panicVal = nil
	job.hasPanic = false
	clear(job.workers)
	job.workers = job.workers[:0]

	limit := maxWorkers()
	p.mu.Lock()
	if len(p.freeJobs) < limit {
		if cap(p.freeJobs) < limit && len(p.freeJobs) == cap(p.freeJobs) {
			nextCap := min(limit, max(4, cap(p.freeJobs)*2))
			grown := make([]*poolJob, len(p.freeJobs), nextCap)
			copy(grown, p.freeJobs)
			p.freeJobs = grown
		}
		p.freeJobs = append(p.freeJobs, job)
	}
	p.mu.Unlock()
}

func (p *pool) runWorker(w *poolWorker) {
	for job := range w.jobCh {
		p.execWorkerJob(w, job)
	}
}

func (p *pool) execWorkerJob(w *poolWorker, job *poolJob) {
	completed := false
	defer func() {
		if completed {
			return
		}
		// Only reachable if a callback invoked runtime.Goexit().
		job.panicked.Store(true)
		p.mu.Lock()
		p.spawned--
		p.mu.Unlock()
		if job.remaining.Add(-1) == 0 {
			job.done <- struct{}{}
		}
	}()
	job.work()
	p.releaseWorker(w)
	completed = true
	if job.remaining.Add(-1) == 0 {
		job.done <- struct{}{}
	}
}

// Run executes r.RunTask(task) for every task in [0, numTasks) across up to
// workers goroutines (including the calling goroutine). Steady-state calls
// allocate nothing. Any panic in a worker is recovered and re-panicked on the
// calling goroutine.
func Run(workers, numTasks int, r Runner) {
	if numTasks <= 0 {
		return
	}
	if workers <= 1 || numTasks == 1 {
		for i := range numTasks {
			r.RunTask(i)
		}
		return
	}
	wantHelpers := min(workers, numTasks) - 1
	job := globalPool.acquireJob(wantHelpers)
	job.runner = r
	job.numTasks = int32(numTasks)
	job.nextTask.Store(0)
	job.panicked.Store(false)
	job.hasPanic = false
	job.panicVal = nil
	job.panicTask = int32(numTasks)

	helpers := len(job.workers)
	job.remaining.Store(int32(helpers + 1))
	for i := range helpers {
		job.workers[i].jobCh <- job
	}

	callerDone := false
	defer func() {
		if !callerDone {
			job.panicked.Store(true)
			if job.remaining.Add(-1) != 0 {
				<-job.done
			}
			globalPool.releaseJob(job)
		}
	}()

	job.work()
	if job.remaining.Add(-1) != 0 {
		<-job.done
	}
	callerDone = true

	hasPanic := job.hasPanic
	panicVal := job.panicVal
	globalPool.releaseJob(job)
	if hasPanic {
		panic(panicVal)
	}
}
