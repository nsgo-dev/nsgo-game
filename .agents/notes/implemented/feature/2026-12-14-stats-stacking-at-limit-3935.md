# Agent Note: Stacking duration refresh at limit in stats

Status: implemented

## Problem

In `Sheet.Apply` (`pkg/stats/effect.go`), the stacking limit check refused every application once an active effect reached `Stacking.Limit` (`EventEffectRefused` with `RefuseStackLimit`) before `OnReapply` was consulted. Games wanting the standard "stack up to N and refresh duration on further applications" rule had to catch the refusal, remove the effect, and reapply N stacks, which re-fired apply/remove cues, reset periodic tick phase, and triggered redundant stat recomputes.

## Decision

- Add `StackAtLimit` (`AtLimitRefuse = "refuse"`, `AtLimitReapply = "reapply"`) and `Stacking.AtLimit` (`atLimit` in v2 YAML, omitted by default, defaulting to `AtLimitRefuse` via `EffectiveAtLimit()`).
- Add `EventEffectRefreshed` at the end of `EffectEventKind` (preserving numeric values of existing kinds) with string name `"refreshed"`. It notifies `Sheet.OnEffect` and registered `EffectHook`s, and produces no `cues.Event` values from `EffectEvent.CueEvents`.
- When `AtLimitReapply` is active and an application hits `Stacking.Limit`:
  - Merged modes (`ReapplyRefresh`, `ReapplyExtend`, `ReapplyKeep`) target the existing merged instance; `ReapplySeparate` targets the matching instance with the smallest `remaining` steps (earliest applied breaks ties).
  - Chance rolls (`Effect.Chance`) still run before applying the refresh so stochastic procs do not turn into guaranteed refreshes at cap.
  - The target's stack count stays unchanged; duration updates per `OnReapply` (`ReapplySeparate` resets to `Steps`), attached modifier entries' `remaining` fields update in place without marking stats dirty (zero stat recompute or `OnChange`), and periodic countdown resets only when `!suppressed && Period == PeriodReset` (preserving periodic phase under the default `PeriodKeep`).
  - `Sheet.Apply` emits `EventEffectRefreshed` and returns `(target.handle, nil)`.
- Publish the `atLimit` enum in `docs/public/schemas/stats.v2.json` via `tools/gameschema` and document it in `docs/public/en/stats.md` and `docs/public/zh/stats.md`.

## Alternatives considered

- **Always refresh at `Stacking.Limit` when `onReapply` is `refresh` or `extend`**: simpler YAML without a new field, but silently changes documented refusal semantics (`RefuseStackLimit`) for existing effects that intentionally cap total duration or count refusals. Keeping `atLimit: refuse` as the default preserves backward compatibility.
- **Reuse `EventEffectStacked` when refreshing at cap**: avoids adding an `EffectEventKind`, but conflates stack count increases with duration-only refreshes for UI, hooks, and combat logs. A distinct `EventEffectRefreshed` makes both cases explicit.
- **Skip `Chance` when refreshing at cap**: avoids RNG draws at cap, but changes proc semantics once capped (a 25% bleed proc would become a 100% refresh at max stacks). Running `Chance` after the stacking target is resolved keeps proc probabilities consistent.

## Consequences

- Games can configure `stacking: {limit: N, onReapply: refresh, atLimit: reapply}` (or `extend`, `keep`, `separate`) with zero cue churn, preserved periodic phase, and zero stat recomputes at the stack cap.
- Existing YAML files and Go callers without `AtLimit` keep identical `refuse` behavior and byte-for-byte round-trips.
- `stats.v2.json`, `pkg/jsonschema/schemadocs/docs.json`, and `Snapshot`/`Restore` include and validate `atLimit`.
