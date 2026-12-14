# Agent Note: Reject stale host match epochs

Status: implemented

## Problem

`Host.start` captured a room epoch before calling `NewMatch`. A concurrent `Room.End` followed by `Room.Start` could advance the room while the match was being built. The host then attached the old match to the new epoch, so the lifecycle loop saw a match already hosted and never started the new epoch's simulation.

## Decision

`Host.start` rechecks that the room remains open and running at the captured epoch after `NewMatch` returns (now executed off the routing goroutine in `Host.buildMatch`; see [async match builds](./2026-12-14-host-async-match-build-3937.md)). It holds the room lock through that check and `Runner.Start`, preventing an external lifecycle transition from interleaving between validation and attachment. A stale match is discarded and the next lifecycle pass starts the current epoch.

## Alternatives considered

- Check the room state without holding the lock through `Runner.Start`. This still allows `End` or `Start` between validation and attachment, leaving the stale-match race intact.
- Stop and replace any match found at the next lifecycle pass. This can lose the stale match's stop handle when the current epoch overwrites the hosted entry, so it cannot reliably stop the old simulation.

## Consequences

A room transition during `NewMatch` no longer leaks a match into the next epoch, and every accepted epoch receives at most one hosted simulation. `Runner.Start` executes while the room lock is held, so callbacks that need the room lock wait until registration completes.

## Verification

`go tool nsgo test ./pkg/online/gameserver -run 'TestHost|TestRunnerStart' -count=1` passes, including `TestHostDropsMatchBuiltForStaleRoomEpoch`.
