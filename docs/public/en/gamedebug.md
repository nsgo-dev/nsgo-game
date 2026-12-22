---
title: gamedebug
description: Show colliders, graphs, a console and variables over the running game.
group: Tools & Workflow
order: 124
---

`game/pkg/tooling/gamedebug` provides development-only diagnostics for NSGo games: a key-toggled frame-time graph, a live scene/layer inspector, and world-space collision and sprite-bounds wireframes — all stripped to zero-cost no-ops with `-tags release`.

It is unrelated to NSGo DevTools (`nsgo dev -devtools`), the browser page the NSGo dev server serves for any NSGo app; this package draws inside the game's own window.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
```

## Logs and crashes

`go tool nsgo dev` writes the game's standard output and error to the terminal. Desktop builds use the terminal that launched the game. Browser builds expose `log.Print` and JavaScript errors in the browser's DevTools Console. Packaged Apple apps write the default Go logger and NSGo diagnostics to Apple's unified log under the app's bundle identifier. On macOS, filter Console by that identifier, or query it with `log show --predicate 'subsystem == "<bundle-id>"'`. Android output is available with `adb logcat` while the app is running.

For recovered in-game panics, use [`gamedebug.Recover`](https://pkg.go.dev/github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug) or `RecordPanic` so the overlay and `game_log_read` can retain the panic report. A panic that reaches the process still prints its stack to the target's normal output. The [NSGo running and debugging guide](https://nsgo.dev/docs/debugging/) covers `-target` Go debugger support, runtime profiles and additional platform details.

## Wiring the overlay and frame-time graph

Create an `*Overlay` with `gamedebug.New`, wrap your `gameloop.Loop` with `WrapLoop`, and mount `overlay.View(cx)` alongside your game canvas:

```go
overlay := gamedebug.New(gamedebug.Options{
	ToggleKey: "F3", // default when empty
	TargetFPS: 60,   // reference line on the frame graph
	LineWidth: 1,
	Console:   gamedebug.NewConsole(), // adds the pause, step and timescale commands
	Scenes: func() []gamedebug.SceneSnapshot {
		return []gamedebug.SceneSnapshot{
			{
				Name: "world",
				Layers: []gamedebug.LayerSnapshot{
					{Name: "terrain", Space: "world", Objects: 1},
					{Name: "actors", Space: "world", Objects: len(actorsBatch.Sprites)},
					{Name: "hud", Space: "screen", Objects: 3},
				},
			},
		}
	},
})

overlay.WrapLoop(loop)
loop.Run(cx)

return core.View{
	Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
	Children: []core.Node{
		gameCanvas,
		overlay.View(cx), // returns nil under -tags release
	},
}
```

- **`WrapLoop(l)`** wraps `l.Update` and `l.Draw` to time each frame and call `RecordFrame(total, update, draw)` into the fixed-size `FrameStats` ring buffer (`FrameHistory = 120` samples, zero per-frame heap allocations).
- **`overlay.Stats()`** exposes `FPS()`, `Average()`, `Latest()`, `MaxTotal()`, `Len()`, `At(i)`, `Samples(dst)`, `Reset()`, and `DrawGraph(d, size, targetFPS)` if you want to embed metrics elsewhere.
- **Toggling**: press `ToggleKey` (default `"F3"`) or call `overlay.Toggle()` / `overlay.SetVisible(true)`. Reading `overlay.Visible()` inside a reactive view or `Canvas.Draw` subscribes automatically.

## Pausing, stepping and scaling the loop

`WrapLoop` records the loop and gives it to the console attached through `Options.Console`. Mounting `overlay.View(cx)` then binds these default keys on the same scope:

| Key | Action |
| --- | --- |
| `F8`, or `Pause`/`Break` in a browser | Pause or resume the wrapped loop |
| `F10` | Run one fixed update while the loop is paused |
| `-` | Halve `TimeScale`, down to 1/8 |
| `=` or `Shift+=` | Double `TimeScale`, up to 4 |

Pass `Options.PauseKey`, `StepKey`, `SlowerKey` and `FasterKey` to rebind any of them. The keys wait for a wrapped loop: an overlay mounted before `WrapLoop` takes none of the game's keys, and the step key never queues a step while the loop runs. The pause control binds both `F8` and `Pause`/`Break` because NSGo names the Pause/Break key `pause` only in a browser; native macOS, Windows and Linux keymaps leave it unnamed, while `F8` is named on every target (on Macs whose top row acts as media keys, hold `Fn` or enable standard function keys). The faster control binds both `=` and `Shift+=` because a browser reports Shift+Equal as the `+` key with Shift held, which no binding can express, while the unshifted `=` is named on every target. Keyboards without a Pause/Break key, and Macs where `F10` is a media key, use the panel buttons or the console commands instead. The panel shows `Paused` or `Running` with the current scale and carries `Pause`/`Resume`, `Step`, `Slower` and `Faster` buttons, so a touch screen or the mouse drives the same controls; its rest accepts presses through to the game.

The console gets `pause`, `step` and `timescale` built-ins from the same `WrapLoop`:

```text
pause              pause or resume the loop
pause off          resume, and pause on pauses
step 3             queue three fixed updates while paused
timescale 0.5      set half speed; timescale prints the current scale and 0 resets to 1x
```

`pause` calls `Loop.SetPaused`, including `OnPause`; `step [n]` queues `Loop.Step(n)` for the next display frame and refuses while the loop runs; `timescale <x>` calls `Loop.SetTimeScale`. [#1498](https://github.com/nsgo-dev/nsgo-game/issues/1498) added the keys, buttons and commands, and Cave Run and the starter template attach the overlay and console.

## Console expressions

`Console` evaluates [expr](expr.md) expressions against all registered tunables (including dotted names such as `player.hp`) and any game functions registered with `Console.RegisterFunc`:

```text
eval player.hp * 2
eval clamp(speed * 1.5, 0, 50)
set speed base_speed * 1.5
set god_mode !god_mode
```

`eval <expression>` prints the evaluated number, bool or string, and `set <var> <expression>` checks the result's kind and tunable range before updating the variable. Syntax, type and unknown-name errors return `*expr.ParseError` with the offending column and leave tunables untouched. Under `-tags release`, `Console.RegisterFunc` and `Console.Exec` compile to no-ops.

## Startup timing

In development builds, `gameloop.Loop` records when its first update and draw callbacks complete, and `assets.Group` records the load duration of the first group that finishes loading. Call `gamedebug.MarkPlayable()` when the player's inputs can first change the game. Each milestone is recorded once per process:

- On native targets, milestones are measured from Go package initialization.
- On the web, when the browser exposes `performance.timeOrigin` and `performance.now()`, milestones are measured from navigation start so `.wasm` download and compilation are included; `GoInit` records when Go package initialization ran, and each milestone also emits a `nsgo:*` browser performance mark (`nsgo:go-init`, `nsgo:first-update`, `nsgo:first-draw`, `nsgo:first-group`, `nsgo:playable`).

Read the durations and whether each milestone has been recorded with `gamedebug.StartupTimings()`. The debug overlay displays the same durations in milliseconds, `game_perf_readout` includes them under `startup` (`origin`, `go_init_ms`, `first_update_ms`, `first_draw_ms`, `first_group_name`, `first_group_load_ms`, `playable_ms`), and a single `game startup: ...` summary line is written to the standard logger once both the first draw and `MarkPlayable()` have been recorded.

Startup timing compiles to no-ops under `-tags release`. For release web startup budget enforcement in CI, see [Startup time budgets](package-size-budgets.md#startup-time-budgets).

## Drawing collision and sprite-bounds wireframes

Draw world-space debug wireframes inside `core.Canvas.Draw` while your camera/viewport transform is active. `ShapeOverlay` automatically divides `LineWidth` by the drawing's active scale so wireframes stay crisp at any camera zoom:

```go
d.Save()
cam.Apply(d)
worldScene.Draw(d)

// Only executes when the overlay is visible; subscribes the canvas to toggles
overlay.DrawShapes(d, func(s *gamedebug.ShapeOverlay) {
	s.DrawBox(d, playerBounds, core.RGB(0x22c55e))
	s.DrawCircle(d, aggroX, aggroY, aggroRadius, core.RGB(0xf59e0b))
	s.DrawBatchBounds(d, actorsBatch, core.RGB(0x38bdf8))
})
d.Restore()
```

Convenience shortcuts `overlay.DrawBox`, `overlay.DrawCircle`, `overlay.DrawSpriteBounds`, and `overlay.DrawBatchBounds` are also available directly on `*Overlay`.

`DrawFighterBoxes(d, fighter, hurt, hit)` strokes the hurtboxes and hitboxes a [framedata](framedata.md) `Fighter` has active on its current frame, hitboxes on top, mirrored as the fighter faces:

```go
overlay.DrawFighterBoxes(d, p1, core.RGB(0x38bdf8), core.RGB(0xef4444))
```

## Draw statistics

Report each frame's draw submissions automatically with a `gamedebug.DrawCounter`, or manually via `Options.DrawStats` / `SetDrawStats`. The overlay shows them as a `Draw: N calls · N sprites · N batches` line, followed by `· N tris · N verts` once either count is non-zero; when a `DrawCounter` records batch breaks, a second `breaks: mirror 50, lone 3` line lists the reasons sorted by count:

1. **Automatic via `Options.DrawCounter`** (zero-allocation steady state, compiled to no-ops under `-tags release`): create a `gamedebug.DrawCounter` (an alias for `sprite.DrawCounter`), attach it to `sprite.Batch.Stats`, `tilemap.Tilemap.Stats`, `particles.Emitter.Stats`, or `scene.Scene.Stats` (which propagates to its tilemaps, sprite batches, and Y-sorted tiles), call `counter.Reset()` once at the start of each frame's draw callback, and pass `DrawCounter: &counter` to `gamedebug.Options`. Starburst and Cave Run wire this in development builds.
2. **Pull via `Options.DrawStats`**: a `func() gamedebug.DrawStats` called whenever the overlay refreshes.
3. **Push via `overlay.SetDrawStats(stats)`**: used when `Options.DrawStats` and `Options.DrawCounter` are nil; call it once per frame after drawing.

```go
var drawCounter gamedebug.DrawCounter
worldScene.Stats = &drawCounter
sparks.Stats = &drawCounter

overlay := gamedebug.New(gamedebug.Options{
	DrawCounter: &drawCounter,
})

// Inside your Canvas.Draw callback:
drawCounter.Reset()
worldScene.Draw(d)
```

Break reasons recorded on `DrawCounter.Reasons` use the `sprite.Break*` names: `tint`, `blend`, `mask`, `effect`, `mirror`, `unevenScale`, `alphaChange`, `lone`, and `imageChange` (when a multi-tileset or image-collection tilemap switches images). Call `Atlas(n)`, `Single(reason)`, `Layer()`, or `Break(reason)` directly if custom draw code wants to contribute to the same counter.

`overlay.DrawStats()` returns the current summary counts, `overlay.DrawBreaks()` returns a snapshot of non-zero break reasons, `overlay.DrawCounter()` returns the attached counter, and `overlay.HasDrawStats()` reports whether any source is set; the section stays hidden until one is. [`game/mcp`](mcp.md)'s `game_perf_readout` reports the same counts and `draw_breaks` map.

## Named monitors

Use `Monitors` for counters that explain a long-running frame-time trend (entities that never despawn, particles piling up, active physics bodies, network bytes per second, or game-defined counters). Every `Overlay` owns a `Monitors` registry returned by `overlay.Monitors()` (or you can pass your own via `Options.Monitors`). `RecordFrame` samples every callback once per frame with zero steady-state allocations, and when a `Profiler` is recording, also appends each monitor's value as a Chrome/Perfetto counter (`"ph": "C"`) event:

```go
overlay := gamedebug.New(gamedebug.Options{})
monitors := overlay.Monitors()
gamedebug.MonitorEntities(monitors, world)
gamedebug.MonitorParticles(monitors, func() []*particles.Emitter { return emitters })
gamedebug.MonitorPhysics(monitors, physWorld)
netdebug.MonitorNet(monitors, serverWorld.Stats)
monitors.Add("game/enemies_alive", "count", func() float64 { return float64(enemiesAlive) })
```

Built-in registration helpers attach stable, prefix-grouped monitor names (also exported as `MonitorName*` constants). The three `net/` helpers live in `pkg/tooling/gamedebug/netdebug`, so games that never use netplay, and every release build, do not link it:

- **`MonitorEntities(m, world)`**: `entities/alive` (`count`)
- **`MonitorParticles(m, emitters)`**: `particles/active` (`count`), `particles/emitters` (`count`)
- **`MonitorPhysics(m, world)`**: `physics/bodies` (`count`), `physics/triggers` (`count`)
- **`MonitorRigidPhysics(m, world)`**: `physics/rigid_bodies` (`count`), `physics/rigid_awake` (`count`), `physics/joints` (`count`)
- **`MonitorPhysics3D(m, world)`**: `physics3d/bodies` (`count`), `physics3d/awake` (`count`)
- **`netdebug.MonitorNet(m, stats)`**: `net/bytes_sent` (`bytes`), `net/bytes_per_tick` (`bytes/tick`), `net/packets_sent` (`count`), `net/snapshots_sent` (`count`), `net/snapshots_deferred` (`count`)
- **`netdebug.MonitorNetBandwidth(m, netMon)`**: `net/bytes_out` (`bytes/s`), `net/bytes_in` (`bytes/s`), `net/packets_out` (`packets/s`), `net/packets_in` (`packets/s`)
- **`netdebug.MonitorRollback(m, stats)`**: `net/rollbacks` (`count`), `net/rollback_depth` (`frames`), `net/mispredictions` (`count`), `net/desyncs` (`count`)

`monitors.Series()` returns registration-ordered snapshots with the latest value and chronological samples, `monitors.Get(name)` fetches one series, and `monitors.Reset()` clears samples while preserving registrations. Monitor callbacks run once per recorded frame and should return a scalar without mutating game state or allocating. [`game/mcp`](mcp.md)'s `game_perf_readout` includes latest monitor values, `game_perf_monitor` returns one series' history, and the [editor's Profiler panel](editor.md#profiler-panel-and-frame-time-strip-912) charts them in its **Monitors** tab and exports them as counter events. The registry, built-in helpers, and sampling compile to no-ops under `-tags release`.

## Sound voices and concurrency

Pass `Sound: mixer` in `gamedebug.Options` to show live active/fading voice counts against the mixer's global voice budget, active counts per concurrency group, and any currently ducked buses in the overlay HUD. `overlay.Sound()` returns the attached `*sound.Mixer`, and [`game/mcp`](mcp.md)'s `game_sound_readout` reads the same snapshot.

## Resetting the readouts

- `overlay.ResetStats()` clears the frame-time ring buffer and any pushed draw statistics and refreshes the HUD. An `Options.DrawStats` callback keeps reporting.
- `GCMonitor.Reset()` clears the GC frame history, hitch count, pause peaks and per-frame allocation averages, and re-reads the runtime counters so the next frame is measured from that point (see [GC and frame allocations](gc-and-allocations.md)).
- `Profiler.Reset()` clears every timing scope's accumulated timings and history. Scope names keep their IDs, so a scope still open across the reset is charged to its own name, and a trace recording started with `StartRecording` keeps running and keeps its events.
- `Overlay.NoteFrameGPU(d)` attaches the frame's measured GPU execution duration (for example from [`render3d.GPUTimer.TotalDuration`](render3d.md#render-stats-gpu-timing-and-gpu-budgets)) to the next `RecordFrame` sample so `FrameSample.GPU` and `game_perf_readout` history entries report `gpu_ms` beside CPU timings. `Profiler.RecordGPUPass(label, dur)` and `RecordGPUPassWithDraws(label, dur, drawCalls)` append GPU render-pass spans to the live frame spans and, while recording, to a dedicated `"GPU"` track in `WriteChromeTrace`, with zero steady-state allocations. Both compile to no-ops under `-tags release`.
- `Profiler.FrameSpans(frame)` and `SpikeFrameSpans()` return one frame's nested CPU scopes and GPU passes on one time axis, for the latest frame (`frame <= 0`), a frame number listed in `FrameSpanSummaries()`, or the slowest retained frame. The last `FrameHistory` frames are kept without `StartRecording`, and an older frame returns a zero `Frame`; after `Reset` empties them, a `StartRecording` recording answers until the next frame ends. [`game/mcp`](mcp.md)'s `game_perf_frame_spans` and the editor's **Flamegraph** tab read them.
- `Monitors.Reset()` clears all sampled monitor histories while keeping registered series intact.

[`game/mcp`](mcp.md)'s `game_perf_reset` calls all four.

## Scene inspector

Supply live scene structure in either of two ways:

1. **Pull via `Options.Scenes`**: if the callback reads NSGo signals, the inspector updates reactively; otherwise it refreshes on recorded frames and whenever you call `overlay.RefreshScenes()`.
2. **Push via `overlay.SetScenes(snapshots)`**: updates the inspector immediately when `Options.Scenes` is nil.

## AI inspector and steering guides

Inspect a chosen agent's [`game/ai`](ai.md) behavior tree (with the running path highlighted) or [`game/flow`](flow.md) `Machine` state and bounded transition history inside the overlay panel:

```go
overlay := gamedebug.New(gamedebug.Options{
	AI: func() gamedebug.AISnapshot {
		return gamedebug.BehaviorTreeSnapshot("guard-1", guardInspector)
	},
})

// Or push a snapshot on demand (behavior tree, state machine, or both):
overlay.SetAI(gamedebug.StateMachineSnapshot("boss", bossFSM))
```

- **Pull (`Options.AI`) or push (`SetAI` / `ClearAI` / `RefreshAI`)**: works just like `Scenes`, refreshing on recorded frames or reactively when `Options.AI` reads NSGo signals.
- **Several agents (`Options.AIs` or `SetAIs`)**: supply every agent's snapshot for [`game/mcp`](mcp.md)'s `game_ai_snapshot` and the editor's remote **AI** tab. Unless `Options.AI` or `SetAI` supplies its own, the overlay panel shows the first agent of the latest `SetAIs` call, and `SetAIs(nil)` clears it.
- **Blackboards**: `BlackboardSnapshot(bb)` captures an `ai.Blackboard`'s keys sorted by name, and `BehaviorTreeBlackboardSnapshot(agent, inspector, bb)` combines it with the behavior tree walk.
- **Steering guides**: inside `core.Canvas.Draw` while your camera transform is active, draw a 2D steering agent's body radius, velocity, desired velocity, target reticle, and waypoint path with `overlay.DrawSteering` (or `ShapeOverlay.DrawSteering`, `DrawVector`, `DrawPath`, `DrawTarget`):

```go
overlay.DrawSteering(d, gamedebug.SteeringDebug{
	Agent:           agent,
	DesiredVelocity: desiredVel,
	Target:          targetPos,
	HasTarget:       true,
	Path:            waypoints,
	WaypointIndex:   followState.Index,
	VelocityScale:   0.5,
})
```

All AI panel views and steering draw helpers compile to zero-cost no-ops under `-tags release`, so none of the inspection UI or drawing code is linked into release binaries.

## Gameplay debugger and categories

Register per-system `gamedebug.Category` providers on an `*Overlay` (via `Options.Categories` or `overlay.RegisterCategory`) to inspect the currently picked entity live inside the overlay panel and optionally draw world-space overlays via `gamedebug.CategoryDrawer`:

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/categories"
)

overlay := gamedebug.New(gamedebug.Options{
	VLog: vlog,
	PickedEntity: func() string { return pickedID },
	Categories: []gamedebug.Category{
		categories.Ability(lookupCaster),
		categories.Stats(lookupSheet),
		categories.Perception(lookupPerception),
		categories.NavAgent(lookupNavAgent),
	},
})

// On touch devices, WrapView listens for a three-finger tap to toggle the overlay
// (or call overlay.HandleTouch(ev) from your own OnTouch handler).
return overlay.WrapView(cx, gameCanvas)
```

- **Built-in categories (`pkg/tooling/gamedebug/categories`)**: `Ability` (`*ability.Caster`), `Stats` (`*stats.Sheet`), `Perception` (`*ai.Perception`, also draws sight cones, hearing circles and memories), `Perception3D` (`*perception3d.Perception`), `NavAgent` (`*pathfind.NavAgent`, also draws paths, body radius, velocity and target reticle), and `NavAgent3D` (`*pathfind3d.NavAgent`). Keeping them in a separate subpackage prevents `pkg/tooling/gamedebug` from pulling ability, stats or navigation packages into games that do not use them.
- **Custom categories**: implement `gamedebug.Category` (`Name() string`, `Snapshot(entity string) []Field`) and optionally `gamedebug.CategoryDrawer` (`Draw(entity string, d *core.Drawing)`), then call `overlay.RegisterCategory(cat)` and `overlay.DrawCategories(d)` inside your world canvas draw callback.
- **Opening on touch devices**: wrap your game view with `overlay.WrapView(cx, child)` (or forward touch events to `overlay.HandleTouch(ev)`) so a clean three-finger tap opens and closes the overlay in addition to `ToggleKey` (`F3`).

## Visual log

A `*VLog` keeps a history of what gameplay systems decided, so the reason an enemy took a path several seconds ago is still there after the frame that drew it. Every record carries the fixed step it was made at and the entity it is about:

```go
vlog := gamedebug.NewVLog(4096) // entries and shapes kept; the oldest is dropped once full

vlog.Logf(step, "enemy-3", "ai", gamedebug.VLogWarn, "path blocked, attempt %d", attempt)
vlog.Line(step, "enemy-3", a, b)
vlog.Arrow(step, "enemy-3", from, to)
vlog.Circle(step, "enemy-3", center, radius)
vlog.Box(step, "enemy-3", minPt, maxPt)
vlog.Path(step, "enemy-3", [][3]float32{{0, 0, 0}, {4, 0, 2}, {6, 0, 8}})
vlog.Text(step, "enemy-3", pos, "blocked")
vlog.Snapshot(step, "enemy-3", statsCategory) // any gamedebug.Category
```

- **`Category`** is the interface a system implements to describe one entity: `Name()` and `Snapshot(entity) []Field`. `Snapshot` records the fields as an `info` entry under the category's name.
- **Queries and drawing**: `Entries(entity, category, from, to)`, `FilterEntries(entity, category, level, from, to)`, `Shapes(entity, from, to)`, `Entities()`, `Categories()`, and `StepRange()` return records in recorded order; an empty filter matches any, and `to == 0` means no upper bound. `ShapeOverlay.DrawVLogShapes` and `Overlay.DrawVLog` render recorded shapes into a `*core.Drawing`.
- **JSON Lines save/load**: `WriteJSONL(w)` saves the log as deterministic JSON Lines with header `{"format":"gamedebug.vlog","version":1}`, followed by `{"type":"entry",...}` and `{"type":"shape",...}` records (with optional `category`, `radius`, `text`, and `color` shape fields). `ReadVLog(r)` and `VLog.LoadJSONL(r)` read it back and refuse a missing or unknown header, an unknown record type or level, and unknown fields.
- **Editor Visual Log panel and rolling replay**: Play mode's rolling replay (`SavePlayRollingReplay` / `AddPlayMark`) automatically saves a companion `<scene>-<frame>.vlog.jsonl` beside `<scene>-<frame>.replay.yaml` whenever `Editor.PlayVLog()` has recorded entries or shapes. Open the docked **Visual Log** panel (`CmdVisualLog`) to search entities, filter by category and level, and scrub the step timeline backward and forward to redraw each step's recorded shapes over the paused viewport. When connected over MCP, `game_vlog_read` reads live game logs and the editor MCP tools `visual_log_query` and `visual_log_scrub` query and scrub the panel.

A `VLog` is safe for concurrent use. Under `-tags release` every `VLog`, `categories`, and gameplay debugger method compiles to a zero-cost no-op, `Snapshot` does not call the category, `ReadVLog` and `LoadJSONL` return an error, and release binaries link no visual-log or overlay code.

## Stripping debug code in release builds

Release builds strip `pkg/mcp`, `pkg/tooling/gamedebug`, `pkg/tooling/hotreload`, `pkg/tooling/devstate`, and physics/AI debug drawing when built with the `release` Go build tag:

- **`game release` and the scene editor's Export / Build and Release screens** pass `GOFLAGS=-tags=release` to `nsgo build` automatically, and `game release` checks built desktop binaries afterwards to fail if the `release` tag is missing or a debug-only symbol was linked.
- **Direct `nsgo build -release` (and `-channel store` / `-channel steam`)** applies `build.release_tags: [release]` from `nsgo.yaml` (preconfigured in all project templates) without affecting `nsgo dev` or `nsgo test`. For projects without `build.release_tags` or plain `go build`, pass `-tags release` directly:

```sh
go tool nsgo build -release -target macos,windows,linux,web
GOFLAGS=-tags=release go tool nsgo build -target macos,windows,linux,web
go build -tags release ./...
```

Do not put `release` in `nsgo.yaml`'s `build.tags`: NSGo applies `build.tags` to every `go` command it runs, including `nsgo dev` and `nsgo test`, which would strip the overlay from development runs and tests as well.

Under `-tags release`, `gamedebug.Enabled()` returns `false`, `Overlay.View(cx)` returns `nil`, and every `Overlay`, `FrameStats`, and `ShapeOverlay` method compiles to an empty no-op — so none of the overlay UI, frame graph, or wireframe drawing code is linked into your shipping binary.

## Network inspector

Pass `Options.Net func() NetSnapshot` (or push snapshots with `Overlay.SetNet`) to show a live network panel inside the overlay. The panel displays per-channel and per-peer bytes/s and packets/s, per-peer RTT and packet loss from `netplay.LinkReporter` (`NetPeerStats.Link` when `HasLink` is true), the transport's inbox counters (`NetSnapshot.Inbox`, a copy of `netplay.InboxStats`) (highlighting dropped unreliable packets, refused reliable packets, or an active reliable backlog), and the most recent decoded wire message types.

To feed the panel without per-frame heap allocations, wrap your `netplay.Transport` with `netdebug.NewNetMonitor` from `pkg/tooling/gamedebug/netdebug` and call `SampleFrame(dt)` once per frame:

```go
netMon := netdebug.NewNetMonitor(12)
transport = netMon.Wrap(transport)

overlay := gamedebug.New(gamedebug.Options{
	Net: netMon.Snapshot,
})
```

`NetMonitor` decodes sent and received packets using the generated `pkg/online/netplay/wire` codecs into reused struct buffers, so steady-state packet observation, rate sampling, and `Overlay.RecordFrame` perform zero heap allocations. Under `-tags release`, `NewNetMonitor` returns a no-op stub and `Wrap` returns the inner transport unchanged. The snapshot types (`NetChannel`, `NetPeer`, `NetLinkStats`, `NetInboxStats`) mirror their netplay counterparts so `gamedebug` itself never imports netplay. `NetMonitor` leaves `NetPeerStats.State` (such as `"connected"`) and `NetSnapshot.Replication` (`NetReplicationStats`: entities, snapshots, deltas, bytes and rollback counters) empty; fill them from your session and replication code to show them in [`game/mcp`](mcp.md)'s `game_net_snapshot` and the editor's remote **Network** tab.

The overlay's own pause, step and time scale controls are in [Pausing, stepping and scaling the loop](#pausing-stepping-and-scaling-the-loop).

## Tracking asset memory

`MemoryTracker.OnBudget` optionally receives one snapshot when a group or total crosses its configured budget. The callback fires again after usage returns below the limit and crosses it later, so overlays and telemetry can report each pressure episode without refusing the load.

`MemoryTracker.Assets()` lists every tracked asset across groups, largest first, with its `MemoryDomain` (`"vram"` for images, atlases and GPU-side files such as `.glb` or `.ktx2`, otherwise `"ram"`). [`game/mcp`](mcp.md)'s `game_perf_memory_assets` and the editor's per-asset memory table read it.

## Deterministic movie frames

`RecordMovie(cx, loop, opts)` (and `StartMovie`, which returns a `*MovieSession` with `Wait`, `Stop`, `Done` and `Status`) pauses `loop`'s real-time clock, advances `loop.StepRate() / opts.FPS` fixed updates per output frame (refusing rates that do not divide cleanly), waits for each frame capture and disk write to finish before starting the next frame, and writes `frame-000001.png` files plus a deterministic `movie.yaml` manifest into `opts.Dir` through `os.Root`. Even when rendering is slower than real time, no frame is dropped and the loop's prior `Paused` state is restored when capture finishes or `stop()` is called.

```go
if opts, ok, err := gamedebug.DevMovieOptions(); err == nil && ok {
	opts.Seed = seed
	stop, err := gamedebug.RecordMovie(cx, loop, opts)
	if err != nil {
		return err
	}
	cx.Cleanup(func() { _ = stop() })
}
```

- **Capture source**: set `MovieOptions.Capture` to supply an `*image.RGBA` per frame (optionally pairing `MovieOptions.BeforeCapture` to snapshot engine-owned state before off-thread rasterization), or leave it nil with a live `*core.Scope` to capture `MovieOptions.Target` (or the owning surface) via `cx.Capture`.
- **Audio**: supply `MovieOptions.Audio` (for example pulling from [`sound.SoftwareMixer`](sound.md)) with `AudioSampleRate` and `AudioChannels` to pull the exact sample count per frame offline and write `audio.wav` beside the frames (`audio: audio.wav`). When `Audio` is nil, movie mode writes video only and records `audio: video-only` in `movie.yaml`.
- **Manifest (`movie.yaml`)**: version 1 deterministic YAML validated with unknown fields refused (`ParseMovieManifest`, `EncodeMovieManifest`, `LoadMovieManifest`), recording `version`, `fps`, `rate`, `frames`, `steps`, `size` (`width`, `height`), `seed`, optional `replay`, and `audio` (plus `audioSampleRate` and `audioChannels` when `audio.wav` is written).
- **CLI, MCP and editor**: launch from the terminal with `go tool game dev -movie out/ -fps 60 [-frames 600] [-replay run.replay.yaml]` (read via `DevMovieOptions`), drive remotely with [`game_movie_start` / `game_movie_stop`](mcp.md), or click **Movie** in the editor's Play bar.
- **Encoding to MP4**: encoding is left to external tools such as `ffmpeg`:

```sh
# Video only
ffmpeg -framerate 60 -i out/frame-%06d.png -c:v libx264 -pix_fmt yuv420p trailer.mp4

# With audio.wav when MovieOptions.Audio was configured
ffmpeg -framerate 60 -i out/frame-%06d.png -i out/audio.wav -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest trailer.mp4
```

Under `-tags release`, `RecordMovie` and `StartMovie` return an unavailable error and `DevMovieOptions` returns `false`.

## Runtime profiles

`StartCPUProfile`, `StopCPUProfile`, `ProfileCPU`, `WriteHeapProfile`, `ProfileHeap`, and `Summarize` expose Go's sampled CPU and heap profiler (`runtime/pprof`) without requiring manual scope instrumentation:

- **`StartCPUProfile(w)` / `StopCPUProfile()`** stream Go's sampled CPU profile into `w` until stopped; **`ProfileCPU(duration)`** samples for a bounded duration and returns the raw pprof bytes. Only one CPU profile runs in a process at a time, so a second concurrent call returns `ErrCPUProfileActive`.
- **`WriteHeapProfile(w)` / `ProfileHeap()`** run `runtime.GC()` first so live in-use counts are current, then write the standard heap profile containing both `inuse_*` and `alloc_*` sample types.
- **`Summarize(profile, top)`** parses raw CPU or heap pprof bytes through `github.com/google/pprof/profile` into a deterministic `ProfileSummary` of top functions with `Flat`, `FlatPct`, `Cum`, `CumPct`, and `File`/`Line`/`Location` (`file:line`), plus `InuseBytes` and `AllocBytes` breakdowns for heap profiles.
- **WebAssembly (`js`, `wasip1`)**: `StartCPUProfile` and `ProfileCPU` return `ErrCPUProfileUnsupported` ("CPU profiling is unavailable in WebAssembly") instead of failing silently.
- **Release builds (`-tags release`)**: all runtime profiling functions compile to zero-cost no-ops and link neither `runtime/pprof` sampling hooks nor `github.com/google/pprof/profile`.

## 3D frame debugger

`render3d.FrameCapture` and `render3d.Resources()` complement the timing and memory counters with a pass-by-pass, draw-by-draw 3D frame debugger:

- **GPU debug groups**: `render3d` and `scenemodel` label every pass and draw group through NSGo `gpu`'s `PushDebugGroup`/`PopDebugGroup` (`render3d.shadows`, `render3d.sky`, `render3d.opaque`, `render3d.transparent`, `render3d.post.*`, `render3d.viewport`) so external tools such as Xcode and RenderDoc show readable hierarchies at zero runtime cost in release builds.
- **One-shot capture (`render3d.FrameCapture`)**: attach a `*render3d.FrameCapture` to `ViewportRenderer`, `PostStack3D`, or `scenemodel.Renderer` and call `Arm(opts)` to capture the next rendered frame. After submission, `FinishFrame(dev)` reads back downsampled pass target PNG thumbnails via `Device.ReadTexture` (bounded to `MaxThumbnailWidth` × `MaxThumbnailHeight`, default `256 × 144`, capped at `512 × 512`), attaches live GPU resources from `render3d.Resources()`, and disarms automatically. Setting `FrameCaptureOptions.MaxDraws` stops issuing GPU draw calls after draw `N` ("draw up to here" scrubbing) while recording skipped draws in the tree.
- **Live GPU resources (`render3d.Resources()`)**: lists live GPU textures, buffers, and pipelines sorted deterministically by size descending with `Label`, `Kind` (`texture`, `buffer`, or `pipeline`; pipelines report `Bytes` 0 and no `Format`), `Bytes`, `Format`, and `Owner` (`mesh`, `material`, `texture`, `shadow_map`, `shadow_atlas`, `post_target`, `render_target`, etc.), whose texture and buffer sums match `RenderStats.TextureBytes` and `RenderStats.BufferBytes`.
- **Editor Profiler Frame Debug tab and MCP**: open the Profiler panel's **Frame Debug** tab to inspect the pass and draw tree, preview each pass's render target, scrub draw calls with **Draw up to here**, and audit GPU memory by size. Agents can capture the same JSON plus pass PNG thumbnails through the editor MCP tool [`game_frame_capture`](mcp.md).
- **Release builds (`-tags release`)**: `render3d.FrameCapture` compiles to zero-cost no-ops (`render3d.FrameCaptureEnabled() == false`) and skips PNG readback entirely.
