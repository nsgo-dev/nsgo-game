# Agent Note: modding call limit apart from the step budget

Status: implemented

## Problem

About fifteen tests of `pkg/modding` and `pkg/modding/modstd` failed at random on loaded CI machines with `tsx: the script ran past its time budget`, a different few each time. Their scripts compute for well under a millisecond.

`DefaultModLimits.Call` was `DefaultStepBudget`, 10 ms. `nsgo-tsx` enforces it with a timer on the wall clock, and a call it cuts off fails the mod at once, until the player loads it again. So a process kept waiting for a processor for 10 ms in the middle of a call lost a healthy mod. Players' computers do the same under load. [The step budgets' note](../feature/2026-12-21-modding-step-budgets-async-isolation.md) had rejected exactly this, failing on the first overrun, in favour of three overruns in a row, but the cut came before a step could count as an overrun, so the three strikes never applied to a single hook on native targets.

## Decision

- The step budget and the call limit are two values. `DefaultStepBudget` stays 10 ms and only counts overruns. `DefaultCallLimit`, 100 ms, is where a call is cut off, and only has to end a script that would not end itself.
- 100 ms is what the waits measured call for. On Linux, in 30 s a thread that never sleeps was kept from its processor for up to 64 ms with four busy processes to a core (once over 50 ms) and up to 76 ms with eight (44 times over 50 ms), so 50 ms would still lose healthy mods.
- A positive `StepBudget` sets `Limits.Call` to itself or `DefaultCallLimit`, whichever is longer, when the host gives no call limit of its own. A game that asks for a 5 ms budget would otherwise meet the same failure sooner.
- Hosts that copy `DefaultModLimits` to change another field keep the 10 ms step budget: only a `Limits.Call` other than `DefaultCallLimit` becomes the budget when `StepBudget` is zero.
- `Manager` and `ScriptHost` resolve both through the same two functions.
- `CallTotal` stays ten times `Call`, so it goes from 250 ms to 1 s. A timer belongs to the call that set it, and `nsgo-tsx` cuts its slice off at the call limit or at the end of that call's total, whichever is first, but reports only the former. With 250 ms, `onStep(() => setTimeout(() => { while (true) {} }, 160))` was cut at the total: the mod stayed loaded and held the game up for 90 ms again with its next timers.
- No ratio closes the last `Call` of the total, so the JavaScript a mod runs between two steps counts toward the later step's budget. A timer that loops there is at most one call limit long and is an overrun like a slow hook: three steps in a row remove the mod. This covers a mod with no step hook as well. A step before which the mod ran nothing is within the budget, so slow events far apart do not add up. It does not apply on the web, where nothing is cut off and an isolated frame's JavaScript may not hold the game up.
- A gameplay script faults on the first timer that the call limit cuts off, as it does in a hook; the host only reported it before. A fault for time also stops the script's sandbox, as its waiting timers would run on, each for up to a call limit. A faulted script's state is not saved for a reload, so nothing is lost by that.

## Alternatives considered

### Count processor time instead of wall-clock time

It would measure the script and not the machine, but the timer is in `nsgo-tsx`, which would need the processor time of one thread from another on every platform, and the step budget is about the frame, which wall-clock time decides.

### Raise the limit in the tests only

Some tests already did, and the documented example of `modtest` with them. It hides what players meet.

### Let a cut call count as an overrun

The script stops wherever it was, with its state half changed, so the mod cannot go on.

### Have `nsgo-tsx` report a slice cut at the end of its total

A healthy interval that happens to run as its total ends is cut there too, and would fail its mod. Its `TestPluginCallTotalCutsATimerQuietly` holds it to the silence. Letting a slice that began before the end run for its whole call limit would tell the two apart, but changes what `CallTotal` means for every host of `nsgo-tsx`.

### No total limit

Every slice would then be reported, but timers and calls that never settle would live as long as the mod.

## Consequences

- A script that never returns holds the game up once for 100 ms instead of 10 before it is removed.
- A process held up for over 100 ms in the middle of a call, or for 10 ms in each of three steps in a row, still loses the mod.
- Timers set in a hook or call live for up to 1 s instead of 250 ms.
- A mod whose event handlers or panels take more than the step budget before each of three steps in a row is removed; only its step hooks counted before.
- A script that overruns less often than three steps in a row, in a hook or a timer, stays.

## Verification

`TestStalledCallIsAnOverrunNotAFault` holds up a step and a call for twice the step budget and finds the mod loaded with one overrun, and removed after three such steps in a row. It fails with the limits as they were. `TestRunawayTimersFailTheMod` and `TestRunawayTimersFaultTheScript` set timers that never return, cut by the call limit and by the end of the total. `TestStepInfiniteLoopInterruptedWithinBudgetAndSiblingContinues` holds the cut of an endless loop to the call limit and 150 ms. `TestSlowEventsApartKeepAModWithoutStepHook` and `TestSlowEventsApartKeepAScriptWithoutOnStep` overrun the budget in four events with idle steps between them.
