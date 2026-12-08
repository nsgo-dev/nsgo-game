# Hitstop

**Hitstop** demonstrates process modes across `gameloop.Loop`, `entities.Scheduler`, and `flow.Timers` in one live scene:

- **Hit-stop impact freeze** (`Space` or `H`): pauses `gameloop.Loop` while `camera_shake` (`entities.ProcessAlways`) keeps running in `PausedUpdate` and a `flow.ClockReal` timer in `RealUpdate` resumes gameplay after 150 ms without changing `Loop.Steps()` or `Loop.Elapsed()`.
- **Pause overlay over the live scene** (`P` or `Escape`): pauses gameplay while `pause_overlay` (`entities.ProcessWhenPaused`) animates a pulsing overlay drawn directly over the frozen arena canvas.
- **Slow-motion with a real-time clock** (`S`): switches `Loop.TimeScale` to `0.25`, slowing `flow.ClockGame` timers while `flow.ClockReal` continues at display speed.
- **Switching systems off in place** (`M`): calls `Scheduler.SetEnabled("move", ...)` to freeze entity movement without pausing the loop or changing the resolved system order.

## Run and test

From `examples/hitstop/`:

```sh
go tool nsgo dev
go tool nsgo test ./...
go tool nsgo check -target macos,windows,linux,android,web
```
