# Agent Note: loot roll traces report each pick and whether pity forced it

Status: implemented

## Problem

`loot.Roller.Roll` and `AppendRoll` return only the drops. Which entry each weighted pick chose, and whether a hard pity rule forced it, is decided inside the private `pick` and was never exposed (#4254). Drop-rate simulators, debug overlays, "pity triggered" UI and telemetry had to rewrite each table into a probe document whose entries drop marker items and read `Misses` before every roll; entries that drop nothing, or two entries that drop the same item, could not be told apart from the drops alone.

## Decision

- `Roller.AppendRollTrace(dst []Drop, trace []Pick, table string) ([]Drop, []Pick, error)` rolls exactly as `AppendRoll` does and appends one `Pick{Table, Entry, Forced, Rule}` per weighted pick. `Entry` is the index into the table's `Entries` in document order, the same index `Library.Chances` uses. `Forced` is true, and `Rule` names the rule, only when a hard rule (`GuaranteeAt`) chose the entry; when several are due, the rule that fired is the first in the list, as `pick` already resolves it.
- Picks are listed in the order they happen, which is depth-first visit order: a pick that selects a nested table precedes the picks of that nested roll, and nested tables rolled by guaranteed entries contribute their picks where they are rolled. Guaranteed entries are not picks and add none, so a table with only guaranteed entries adds nothing itself.
- The trace path is the same code as the untraced one: `roll` and `emit` take a `*[]Pick` that `AppendRoll` passes as nil, and `pick` returns the index of the forcing rule beside the entry index. The trace never draws from the stream or touches the counters, so both entry points produce the same drops, stream state and pity counters for the same starting state, and neither allocates when the caller reuses its slices.
- A soft rule only raises its target's weight, so a pick it favoured still reports `Forced: false`; whether a ramp was active is already readable from `Misses` and the rule's `SoftFrom`.
- `Pick` carries JSON and YAML tags, with `forced` and `rule` omitted when unset, so traces can be written to telemetry or test fixtures as program-written text.

## Alternatives considered

- **A per-pick callback on the Roller (`OnPick func(Pick)`)**: it fits streaming telemetry, but it adds mutable configuration to a Roller that is otherwise only counters, a closure call on every pick of every roll, and an aliasing question when the callback rolls again. An appended slice mirrors `AppendRoll`, keeps the zero-allocation reuse pattern and leaves the Roller stateless apart from its counters.
- **Storing the trace on the Roller and reading it back after `Roll`**: it would need no new roll method, but the trace would be state that a forgotten reset leaks into the next roll, and `Roll` and `AppendRoll` would pay for recording it.
- **`Library.ExpectedRates(table)` with pity-aware stationary rates**, the issue's optional second part, is not included. With one pity target per table the rate follows from renewal analysis of the target's hit-interval distribution, but rules that target different entries of one table move their counters jointly: each pick resets one counter and advances the others, so the stationary rates are those of a Markov chain over the product of the counters' ranges, up to `MaxGuaranteeAt` per hard rule and unbounded for soft-only rules. A partial API that answers only for single-target tables, or a truncated product chain with an error past a state budget, would be a separate decision; a simulator can measure the rates with `AppendRollTrace` today.

## Consequences

- Kiln's `loottable -simulate` and similar tools can count picks per entry and forced picks directly, without probe documents, including `nothing` entries.
- `Pick` and `AppendRollTrace` are new public surface in an experimental package; a later `ExpectedRates` would sit beside `Chances` without changing either.
- `roll`, `emit` and `pick` carry one extra argument or result on the hot path; `TestAppendRollDoesNotAllocate` and `TestAppendRollTraceDoesNotAllocate` keep both entry points allocation-free.

## Verification

- `pkg/loot/roller_trace_test.go`: `TestAppendRollTraceMatchesAppendRoll` rolls one seed with and without a trace across nested tables, `rolls` and `count` ranges, `nothing` entries and hard and soft rules, and compares drops, stream state and `State` after every roll. `TestRollTraceReportsHardPity` is a table test over `GuaranteeAt` 1, 2, 5 and 10 that checks `Forced` equals `Misses+1 >= GuaranteeAt` on every pull and that natural hits of the target are unforced. `TestRollTraceSoftRampAndOverlappingHardRules` checks that soft picks are never forced and that, when two hard rules are due at once, the first forces the pick and the second forces the next one. `TestRollTraceVisitOrder` checks depth-first order, guaranteed nested tables, and two `nothing` entries told apart.
