# Agent Note: Keep multiple simulation tracks deterministic

Status: implemented

## Problem

`TimelinePlayer` accepted more than one `simulation` track, but `evalSimulations` stored only one `targetClip`. The loop over tracks overwrote that selection, so the last track silently replaced earlier simulation tracks even when an earlier track's clip was still active.

## Decision

Each simulation track computes its active or held clip independently. The shared physics runtime selects the active state with the greatest clip-local fixed-step count, using clip ID order as a deterministic tie-break. This preserves the furthest simulation state when tracks share one physics world and prevents a later short track from rewinding or masking an earlier long track.

## Alternatives considered

- Rejecting timelines with multiple simulation tracks would avoid ambiguous runtime state, but it would make a previously accepted timeline fail at parse time and would unnecessarily narrow the track format. Merging the active states preserves compatibility while making the existing shared-world behavior explicit.
- Running each track in an independent physics world would require separate `Scene3DTarget.Physics` bindings and change the public target contract. The current target exposes one world, so selecting the furthest active state keeps the fix within that contract.

## Consequences

Multiple simulation tracks now produce the same world state as the furthest active track. Tracks remain deterministic across `Seek` and stepped `Update`.

## Verification

`pkg/cutscene/timeline_simulation_test.go` compares a two-track timeline with its furthest active single-track equivalent at an in-clip timestamp.
