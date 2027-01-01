# Agent Note: Modding game-loop step budgets, async fault isolation, telemetry, and Web iframe sandboxing

Status: implemented

## Problem

`pkg/modding` previously passed `tsx.DefaultLimits` (2 s per-call slice, unbounded `CallTotal`, 200 000 nodes, 10 000 timers, 64 MiB memory) directly into `tsx.Sandbox`, left `tsx.Sandbox.OnError` and `OnStop` unset, omitted runtime telemetry and kill-switch controls (`JSTime`, step durations, budget overruns, `Interrupt`, target capabilities), and unconditionally blocked script mods on `GOOS=js` with `ErrWebUnisolated` unless `WebUnisolated: true`. As a result, an infinite loop in `onStep` could freeze a 60 FPS loop for 2 seconds, uncaught throws or budget/memory faults inside `setTimeout`/`setInterval`/`requestAnimationFrame`/`queueMicrotask`/promise reactions never transitioned the mod to `StateFailed` or cleaned up its hooks and panels, hosts could not observe or preempt runaway mods, and Web builds could not use `nsgo-tsx`'s opaque-origin `<iframe sandbox="allow-scripts">` isolation.

## Decision

`pkg/modding` adopts game-loop defaults, wires `nsgo-tsx`'s async fault and lifecycle hooks, exposes runtime telemetry and interruption controls, and delegates Web isolation checks to `tsx.Load` (updating the Web fallback note in [modding disable storage](../bug-fix/2026-11-27-modding-disable-storage.md)).

### Limits and per-step budget enforcement

- `DefaultModLimits` replaces `tsx.DefaultLimits` when `ManagerOptions.Limits` is nil: `Load: 5s`, `Call: 100ms` (`DefaultCallLimit`, apart from the 10 ms `DefaultStepBudget` since [modding call limit](../bug-fix/2027-01-01-modding-call-limit.md)), `CallTotal: 1s`, `Harden: true`, `Nodes: 4_096`, `Timers: 256`, `Requests: 16`, `Sounds: 64`, `Body: 8 MiB`, `Storage: 1 MiB`, and `Memory: 32 MiB`. Editor script plugins (`pkg/editor/scriptplugin.New`) explicitly pass `tsx.DefaultLimits` when `Options.Limits` is nil so on-demand editor commands on large scenes are not cut off at 100 ms.
- `CallTotal` must stay comfortably larger than `Call` (`>= 10x`, by default and when `StepBudget` raises `Call` on default limits) so a per-slice `tsx.ErrBudget` interrupt is never misclassified as an expired total deadline (`cut == true`) in `tsx.runtime.call`, which would skip `OnError`. Near its end the total still does that, so `Step` counts a script's time between steps too. Because non-zero `CallTotal` also bounds timers scheduled at load (`Load`) and inside hooks (`CallTotal`), long-lived periodic mod work should run from `onStep` (or hosts can override `Limits.CallTotal` to `0`).
- `Manager.Step` measures each mod's hook execution with `monotonicNow`, adds the JavaScript the mod ran since the step before (native targets), stops dispatching remaining `onStep` hooks for that mod once `StepBudget` is exceeded in a tick, updates `ModInfo.LastStepDuration` and `ModInfo.BudgetOverruns`, tracks consecutive overrunning ticks (resetting the streak on any in-budget tick), and auto-faults repeat offenders at `ManagerOptions.StepOverrunLimit` (default `DefaultStepOverrunLimit = 3`) with `ErrStepBudgetExceeded` (wrapping `tsx.ErrBudget`).

### Async fault isolation and stopped-plugin guards

- `Manager.loadSingle` wires both `tsx.Sandbox.OnError` and `tsx.Sandbox.OnStop` to transition the mod via `failMod` on the engine goroutine. Both closures capture the load's `*ModAPI` instance and require `!m.closed && mod.api == api && mod.state == StateLoaded` so stale callbacks from an earlier load or intentional unloads (`tsx.ErrPluginClosed` / `tsx.ErrViewClosed`) never fault a reloaded or cleanly unloaded mod.
- Hook and call dispatch (`Step`, `runStepHook`, `dispatchEvent`, `runMod`, `Call`, `ProvideMod`, `Panels`, `PanelsView`, `API`) guard consistently via `failIfStopped` (which ignores `tsx.ErrPluginClosed` and `tsx.ErrViewClosed`). Checking `failIfStopped` after `runScope.Run` in `runStepHook` and `runMod` is mandatory because `tsx.runtime.call` suppresses `callbackError` when `r.interrupted` is set (such as concurrent `Manager.Interrupt`), so the post-run check transitions the mod to `StateFailed` immediately without waiting for a posted `OnStop`.

### Telemetry, cross-goroutine kill switch, and target capabilities

- `ModInfo` exposes `JSTime`, `LastStepDuration`, and `BudgetOverruns`. `unloadMod` snapshots `mod.plugin.JSTime()` before closing the plugin so faulted mods retain their accumulated `JSTime` for post-mortem inspection, and `loadSingle` resets telemetry on a fresh load or reload.
- `Manager.Interrupt(id, err)` is safe from any goroutine: `Manager` mirrors `closedFlag`, `knownIDs`, and `activePlugins` under `interruptMu` (`sync.RWMutex`), invokes `plugin.Interrupt(err)` (defaulting nil to `tsx.ErrInterrupted`) without touching engine-goroutine-only state, and lets `OnStop` or the next stopped-plugin guard finalize `failMod` on the engine goroutine.
- `SandboxCapabilities()` returns `SandboxCaps{CanInterrupt, MemoryQuota, WebIsolated}` via build-tagged `sandbox_caps_native.go` (`!js`: `true, true, false`) and `sandbox_caps_js.go` (`js`: `false, false, document && MessageChannel`).

### Opaque-origin Web iframe sandboxing

- `loadSingle` removes the unconditional `runtime.GOOS == "js"` refusal and passes `Sandbox.WebUnisolated` straight to `tsx.Load`. On browsers with DOM iframe and `MessageChannel` support, `tsx.Load` isolates the mod in an opaque-origin `<iframe sandbox="allow-scripts">` by default. Only when `tsx.Load` returns `tsx.ErrUnisolated` with `!m.opts.WebUnisolated` does `loadSingle` wrap it as `fmt.Errorf("%w: %w", ErrWebUnisolated, loadErr)`.

## Alternatives considered

- **Leaving `Manager.Interrupt` engine-goroutine-only**: Simpler without `interruptMu`, but useless for a host watchdog preempting a mod currently stuck inside a synchronous JS spin loop on the engine goroutine. Mirroring only the active plugin handles under `sync.RWMutex` keeps `Step` and `Emit` lock-free while making `Interrupt` race-free from any goroutine.
- **Keep `pageAuthorityTarget` pre-check in `pkg/modding` gated on `SandboxCapabilities().WebIsolated`**: Would duplicate `nsgo-tsx`'s isolation decision and drift if `nsgo-tsx` adds other isolation backends. Letting `tsx.Load` decide and translating `tsx.ErrUnisolated` keeps one source of truth.
- **Fault on the first `StepBudget` overrun by default**: Simpler than consecutive strikes, but a single OS scheduling hiccup or GC pause on a busy frame would permanently kill healthy community mods. A 3-strike consecutive window (`DefaultStepOverrunLimit`) tolerates transient jitter while still killing persistent offenders, whereas true infinite loops are cut immediately by `Limits.Call`.

## Consequences

- **Benefits**: Runaway `onStep` loops are preempted at `Limits.Call`, one 100 ms hitch by default; async timer, microtask, promise-reaction, and OOM faults cleanly fail the offending mod and unload its hooks and panels; hosts get per-mod CPU telemetry and a race-free kill switch; and Web builds gain opaque-origin iframe mod sandboxing out of the box.
- **Costs and limits**: On Web (`GOOS=js`), browser JS engines do not support preemptive slice interruption (`CanInterrupt == false`) or `Limits.Memory` (`MemoryQuota == false`), so `Manager.Step` can only account for elapsed step time after a hook returns; and `DefaultModLimits` tightens `Call` from 2 s to 100 ms, so hosts running intentionally heavy synchronous mod work must raise `ManagerOptions.Limits` or `StepBudget` explicitly.
