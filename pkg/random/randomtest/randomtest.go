// Package randomtest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package randomtest provides test helpers that fail a test when independent runs of a simulation diverge, built on random.CompareRuns and random.CheckSteps. They replace random's deprecated AssertDeterministic and AssertDeterministicSteps, which go away in the next minor release so that a program importing random no longer links package testing.
package randomtest

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// AssertDeterministic runs run runs times from scratch and fails t with both
// diverging states if any run produces a different result from the first.
func AssertDeterministic[S any](t testing.TB, runs int, run func() S) {
	t.Helper()
	if m, ok := random.CompareRuns(runs, run, nil); !ok {
		t.Fatalf("non-deterministic result on run %d:\nrun 0: %#v\nrun %d: %#v", m.Run, m.First, m.Run, m.Other)
	}
}

// AssertDeterministicSteps fails t if independent runs of makeSim diverge on
// any of the first steps steps, reporting the first divergent step and both states.
func AssertDeterministicSteps[S any](t testing.TB, steps int, makeSim func() func(step int) S, equal func(a, b S) bool) {
	t.Helper()
	if step, a, b, ok := random.CheckSteps(steps, makeSim, equal); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", step, a, b)
	}
}
