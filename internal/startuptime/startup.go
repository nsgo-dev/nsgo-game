// Package startuptime shares startup milestones between the game loop, asset groups, and development tools.
package startuptime

import (
	"fmt"
	"strings"
	"time"
)

// Mark is the elapsed time to a recorded startup milestone.
//
// On native targets each milestone is measured from Go package initialization.
// On the web, when the browser exposes performance.timeOrigin and
// performance.now(), milestones are measured from navigation start so Wasm
// download and compilation are included, and Snapshot.GoInit records when Go
// package initialization ran.
type Mark struct {
	Elapsed  time.Duration
	Recorded bool
}

// Snapshot contains the first occurrence of each startup milestone.
type Snapshot struct {
	// GoInit is the elapsed time from navigation start to Go package
	// initialization. Recorded is false when no navigation origin is available.
	GoInit Mark
	// FirstUpdate is the elapsed time to the first completed gameloop.Loop.Update callback.
	FirstUpdate Mark
	// FirstDraw is the elapsed time to the first completed gameloop.Loop.Draw callback.
	FirstDraw Mark
	// Playable is the elapsed time to the first gamedebug.MarkPlayable call.
	Playable Mark
	// FirstGroup is the load duration of the first assets.Group that completed loading.
	FirstGroup Mark
	// FirstGroupName is the name of the first assets.Group that completed loading.
	FirstGroupName string
}

// HasMarks reports whether at least one startup milestone has been recorded.
func (s Snapshot) HasMarks() bool {
	return s.GoInit.Recorded || s.FirstUpdate.Recorded || s.FirstDraw.Recorded || s.Playable.Recorded || s.FirstGroup.Recorded
}

// Format renders the recorded milestones as a single compact summary string,
// or "" when no milestone has been recorded.
func (s Snapshot) Format() string {
	var parts []string
	appendMark := func(label string, m Mark) {
		if m.Recorded {
			parts = append(parts, fmt.Sprintf("%s %.2f ms", label, float64(m.Elapsed)/float64(time.Millisecond)))
		}
	}
	appendMark("go-init", s.GoInit)
	appendMark("update", s.FirstUpdate)
	appendMark("draw", s.FirstDraw)
	if s.FirstGroup.Recorded {
		label := "group"
		if s.FirstGroupName != "" {
			label = fmt.Sprintf("group(%s)", s.FirstGroupName)
		}
		appendMark(label, s.FirstGroup)
	}
	appendMark("playable", s.Playable)
	return strings.Join(parts, " · ")
}
