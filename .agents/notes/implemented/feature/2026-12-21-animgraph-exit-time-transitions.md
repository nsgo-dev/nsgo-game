# Agent Note: anim graph transitions leave on exit time

Status: implemented

## Problem

A 3D anim graph state could only be left by a `when` condition (#4167). `resource.AnimGraphTransition` had `from`, `to`, `when` and `xfade`, and the runtime `anim3d.Transition` had no way to say "leave when the current clip has played this fraction"; a transition without `When` was used only by `Travel`. The standard Unity and Godot character templates that Kiln exports are built on exit times: an attack returns to locomotion when its clip ends, jump goes to fall at 85%, an idle variation plays once and returns, and a combo window opens near the end of attack1. Without them a tool either turned each action into a `oneShot` layer, losing combos and state logic, or the game polled clip time and set a bool itself, as the action3d template's `ended` helper still does.

## Decision

- `resource.AnimGraphTransition.ExitTime` (`exitTime` in YAML) and `anim3d.Transition.ExitTime` are a float32 fraction of the source state's clip or blend cycle. 0 means no exit time: with `When` set it would add nothing, and without `When` it would be an unconditional jump on the next step, so no meaning is lost and `omitempty` keeps load and save lossless. Validation refuses negative and non-finite values at `transitions[i].exitTime`.
- `StateMachine` tracks `NormalizedTime`, the cycles of the current state's pose source played since it was entered. It does not wrap for looping states, so `exitTime: 2.5` waits for half of the third loop, keeps counting after a non-looping clip ends, counts backward clip playback as progress, and resets whenever `beginTransition` enters a state (including `Restart`). For a clip it is played time over `Clip.Duration`; for a blend space it is the synchronized phase advance `CycleSpeed * dt`; it looks through the `TimeScale` and `TimeSeek` nodes `Graph` wraps states in, so `timeScale: {scale: 2}` reaches an exit time twice as fast. A custom `Sampler` or a zero-length clip has no known length and stays at 0.
- `Update` follows a transition that has `When`, `ExitTime` or both. A positive `ExitTime` must be reached before `When` is even called, and once reached `When` is checked every step, which is the combo window. The comparison runs at float32 precision, which absorbs the rounding that summing fixed steps leaves (nine 100ms steps of a 1s clip sum to 0.8999999999999999).
- Transitions are still checked before dt is advanced, so a crossfade of D completes after exactly D of steps. In addition, when no transition started at the start of a step and the current state crosses an exit time during the step, only the crossed transitions are checked again at its end, so a state leaves on the step it reaches its exit time instead of stalling a step, as the 2D `animclip` player already does for `onEnd` (`states_player.go`). At most one automatic transition starts per step, and `Travel` still pauses them all.

## Alternatives considered

- **A `finished` keyword in the condition language**, which the issue lists as optional: `animclip.CompileCondition` is shared with the 2D state machine format, so the keyword would become a reserved name there too and break any graph with a parameter called `finished`, and the 2D format already says the same thing with `onEnd`. `exitTime: 1` on a non-looping state is exactly "the clip has finished", so the keyword is not added.
- **Unity's per-loop exit time, where an exit time below 1 on a looping state is checked once per loop at that fraction**: it needs a second flag to mean "after this many loops" and makes combined `when` windows depend on the loop phase. The issue asks for "above 1 counts loops", which a monotonic count since entry gives directly.
- **Checking exit times only at the start of a step**: simpler, but a state would always overstay its exit time by one step, so with coarse steps an attack at `exitTime: 0.9` would visibly play to its end.
- **A pointer `*float32` so `exitTime: 0` could be authored**: no distinct behavior exists for 0, so the pointer would only add nil checks.

## Consequences

- Kiln's `kiln animgraph -format nsgo` can emit action states with exit-time returns and combo chains inside the base machine instead of dropping them.
- Existing graphs and Go machines behave as before: a transition without `ExitTime` is evaluated exactly as it was, and one with neither field is still `Travel`-only.
- `Graph` clears triggers after every `Update`, so a trigger pulled before a combo window opens is not remembered into it; a game that wants input buffering keeps it as a bool or re-pulls the trigger.
- Related: the [anim graph resource note](../architecture/2026-11-29-animgraph-resource-1405.md) records the graph format and `Travel`.

## Verification

- `go tool nsgo test ./pkg/anim3d ./pkg/resource`: `TestExitTimeLeavesWithoutParameterChange`, `TestExitTimeWithWhenOpensWindow`, `TestExitTimeAboveOneCountsLoops`, `TestNormalizedTimeAcrossPoseSources`, `TestNormalizedTimeRestartsOnReentry` and the YAML-driven `TestGraphExitTimeTransitions` fail on main, where `ExitTime` does not exist; `TestTransitionWithoutWhenOrExitTimeIsTravelOnly` pins the old behavior. `TestAnimGraphRoundTrip` round-trips `exitTime` and `TestAnimGraphRefusesInconsistentGraphs` refuses negative and infinite values.
- `go run ./tools/gameschema -check` matches the regenerated `resource.v1.json` and `schemadocs/docs.json`.
