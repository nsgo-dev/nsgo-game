# Agent Note: Validate dialogue <<jump>> targets at parse time and expose Script.Jumps

Status: implemented

## Problem

`dialogue.ParseYarn` previously checked only that `<<jump X>>` had a single target word and stored the target on an unexported `jumpStmt` without a line number. A typo such as `<<jump Farwell>>` in an unvisited branch passed `ParseYarn` and `game check`, failing with `ErrUnknownNode` only when a player reached that branch at runtime. Tools and tests also had no API on `Script` to inspect jumps for node-graph or reachability checks without re-scanning raw `.yarn` text (#3936).

## Decision

`jumpStmt` records the 1-based source `line` of each `<<jump>>`. `Script` exposes `JumpRef{From, Target string; Line int}` and `(*Script).Jumps() []JumpRef`, returning every jump in source order (node declaration order, then statement order, recursing into `<<if>>`/`<<elseif>>`/`<<else>>` branches and choice bodies) as a fresh slice so callers cannot mutate `Script` state.

`parseYarn` walks all jumps via the same internal walker after parsing every node (allowing forward, backward, and self-jumps) and returns a line-numbered `*loaderr.Error` wrapping `ErrUnknownNode` for the first `<<jump>>` whose target is not declared in the script. `assetcheck.checker.checkYarn` delegates to `dialogue.ParseYarn`, so `game check` automatically flags unknown jump targets in `.yarn` files with file and line whether or not `vars.yaml` is present.

## Alternatives considered

- Separate `Script.Validate()` or cross-file parse option: `pkg/dialogue` models each `.yarn` file as a self-contained `Script` with no multi-file merging API, so validating targets directly in `ParseYarn` prevents broken scripts from reaching any caller without extra opt-in boilerplate.
- Check jumps only in `assetcheck`: leaves direct `dialogue.ParseYarn` callers and tests exposed to silent typos in rarely visited branches.

## Consequences

- Typographical or deleted `<<jump>>` targets fail fast at parse time and in `game check` with exact file/line diagnostics and `errors.Is(err, dialogue.ErrUnknownNode)`.
- Valid single-file scripts (including forward jumps, backward jumps, and self-jumps) parse unchanged; scripts with unresolved jumps no longer construct a `Script` (existing `Runner.advance` keeps its defensive `ErrUnknownNode` check).
- Tools can build the full node graph from `Script.Jumps()` without regex scanning.
- Testing: `pkg/dialogue/jumps_test.go`, `pkg/dialogue/dialogue_test.go`, `pkg/tooling/assetcheck/vars_test.go`, and `internal/gamecli/check_test.go` cover parse-time rejection, line numbers across branches/choices/CRLF, source ordering, slice immutability, and `game check` reporting.
