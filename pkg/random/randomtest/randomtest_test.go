package randomtest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/random/randomtest"
)

func TestAssertHelpersPassOnDeterministicRuns(t *testing.T) {
	randomtest.AssertDeterministic(t, 3, func() int { return 7 })
	randomtest.AssertDeterministicSteps(t, 10, func() func(step int) int {
		return func(step int) int { return step * step }
	}, nil)
}

// spyTB captures Fatalf messages without failing the enclosing test.
type spyTB struct {
	testing.TB
	failed string
}

func (s *spyTB) Helper() {}

func (s *spyTB) Fatalf(format string, args ...any) {
	s.failed = fmt.Sprintf(format, args...)
}

func TestAssertHelpersFormatDivergingStates(t *testing.T) {
	spy := &spyTB{TB: t}
	n := 0
	randomtest.AssertDeterministic(spy, 3, func() int {
		n++
		return n
	})
	if !strings.Contains(spy.failed, "run 1") || !strings.Contains(spy.failed, "1") || !strings.Contains(spy.failed, "2") {
		t.Fatalf("AssertDeterministic failure message = %q, want run index and both states", spy.failed)
	}

	spy2 := &spyTB{TB: t}
	runIdx := 0
	randomtest.AssertDeterministicSteps(spy2, 10, func() func(step int) string {
		id := runIdx
		runIdx++
		return func(step int) string {
			if step == 3 {
				return fmt.Sprintf("diverged-%d", id)
			}
			return "same"
		}
	}, nil)
	if !strings.Contains(spy2.failed, "step 3") || !strings.Contains(spy2.failed, "diverged-0") || !strings.Contains(spy2.failed, "diverged-1") {
		t.Fatalf("AssertDeterministicSteps failure message = %q, want step 3 and both states", spy2.failed)
	}
}
