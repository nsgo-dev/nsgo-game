package gamedebug

import "github.com/nsgo-dev/nsgo-game/internal/startuptime"

// StartupMark is the elapsed time to one startup milestone. Recorded is false until the milestone occurs.
type StartupMark = startuptime.Mark

// Startup contains the first update, first draw, and first playable milestones for the process.
type Startup = startuptime.Snapshot

// StartupTimings returns timings from Go package initialization in this process. In a release build every mark is unset.
func StartupTimings() Startup { return startuptime.Current() }

// MarkPlayable records when the game first accepts play. It has no effect in release builds.
func MarkPlayable() { startuptime.MarkPlayable() }
