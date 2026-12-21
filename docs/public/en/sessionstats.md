---
title: sessionstats
description: Measure frame times and memory over a play session.
group: Build & Release
order: 161
---

`github.com/nsgo-dev/nsgo-game/pkg/sessionstats` records release-safe frame pacing without the debug overlay. Feed completed frame durations to `Recorder.Observe`, then read `Summary` for p50/p95/p99, longest frame, frames at least twice the target interval, peak heap, runtime memory and GC cycles/pause observations. The recorder uses a fixed ring and can be sampled from a release build.

```go
recorder := sessionstats.New(time.Second / 60)
loop.FrameTime = func(dt time.Duration) { recorder.Observe(dt) }
cx.Effect(func() {
	recorder.SetPaused(cx.Env().Lifecycle() == core.LifecycleBackground)
})
```

`SetPaused(true)` excludes frames while the app is backgrounded, so a platform resume does not look like a gameplay stall. Cave Run and Starburst expose the recorder on their controllers and verify that a release-safe summary is populated in their headless tests. `Summary` has a versioned, deterministic JSON and YAML representation for a session-end analytics event or a local diagnostic report.

## Event log

`EventLog` is an opt-in JSON Lines log of gameplay events at world positions, for playtest heatmaps of where players die, pick things up, idle or get stuck. A nil `*EventLog` records nothing and does not allocate, so a game keeps its `Record` calls and creates a log only in playtest builds:

```go
var events *sessionstats.EventLog
if playtest {
	events, err = sessionstats.CreateEventLog(filepath.Join(cx.DataDir(), "playtests"), sessionstats.EventLogOptions{
		SampleEvery: time.Second / 2,
		Sample:      func() (math3d.Vec3, bool) { return player.Pos, player.Alive },
		OnError:     reportError,
	})
}
loop.FrameTime = func(dt time.Duration) { events.Step(dt) }
cx.OnQuit(func(context.Context) { events.Flush() })
cx.Cleanup(func() { events.Close() })

// Where the player dies:
_ = events.Record("death", player.Pos, map[string]any{"cause": "lava"})
```

`Step` advances the game time every line carries and, when `SampleEvery` and `Sample` are set, records a `position` event at that interval for path and idle analysis. The log buffers lines and writes them out at `FlushBytes` (64 KiB by default), on `Flush` and on `Close`. The first write error goes to `OnError` once and is returned by the call that hit it; the log then records nothing. On the web, where `DataDir` is empty, pass any `io.Writer` to `NewEventLog`. Each line is the documented [playtest event log](formats.md#playtest-event-log) format, which `ReadEvents` decodes and heatmap tools that read `x`, `y`, `z`, `type`, `session` and `t` columns read as is.
