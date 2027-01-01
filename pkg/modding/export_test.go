package modding

import (
	"testing"
	"time"
)

// SetMonotonicNow replaces the clock that measures step durations until t ends.
func SetMonotonicNow(t *testing.T, now func() time.Time) {
	saved := monotonicNow
	monotonicNow = now
	t.Cleanup(func() { monotonicNow = saved })
}

// ScriptOverruns is how many steps the script at path has exceeded its budget in.
func ScriptOverruns(h *ScriptHost, path string) int { return h.scripts[path].budgetOverruns }
