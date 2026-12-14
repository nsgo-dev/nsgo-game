# Agent Note: Immediate single-room close and per-room EmptyTimeout in gameserver

Status: implemented

## Problem

`Room.End` transitions a room to `RoomEnded` while leaving it open so peers can see match results, and a room only left `Rooms` through `Rooms.Tick` after staying empty for the registry-wide `Rooms.EmptyTimeout`. Servers that mix long-lived hubs with short-lived match instances had no way to tear down a single room immediately or give an instance room a shorter empty timeout than a hub, leaving ended instances in `List()`, capacity accounting, and private code maps for the full global timeout (#3933).

## Decision

`pkg/online/gameserver` adds two orthogonal controls on `Rooms` and `RoomOptions`:

- `Rooms.Close(id uint64, reason LeaveReason) bool` removes one room immediately under the existing `rs.mu -> r.mu -> rs.admitMu` lock order. Under `r.mu` it sets `r.closed = true`, snapshots `r.order` in join order, decrements `rs.members` by `len(r.members)`, clears members, reservations, ready flags, host, and inbox queues, and deletes the room's ID and private code from `rs.rooms` and `rs.codes`. After releasing both locks it notifies state watchers (`rs.notifyStateChange`) so `Drain.Run` wakes immediately, and invokes `MatchHandler.Left(peer, reason)` in join order for each removed member. Because `rs.mu` serializes both `Close` and `Tick` across lookup, `r.closed = true`, and map deletion, double-close and concurrent `Close`/`Tick` cannot close the same room twice.
- `RoomOptions.EmptyTimeout *time.Duration` overrides `Rooms.EmptyTimeout` for rooms created via `Rooms.CreateWith`. `createRoom` copies the value onto immutable fields `hasEmptyTimeout` and `emptyTimeout` (clamping negative durations to `0`) so caller mutation after creation cannot race `Tick`. `nil` preserves the registry default; `0` (or negative) closes the room on the next `Tick` once empty; a positive duration keeps it open for at least that long even when `Rooms.EmptyTimeout` is shorter.
- `Host.lifecycle` already stops hosted matches for any room absent from `Rooms.List()` and drops stale in-flight starts when `room.closed` is true, so both `Rooms.Close` and per-room timeouts stop a room's match without extra `Host` hooks.
- In-flight `Reserve`, `Claim`, and post-`JoinAttempt` `join` paths check `r.closed` before `r.state == RoomEnded` or reservation presence so a room closed concurrently always fails with `ErrRoomNotFound`.

## Alternatives considered

- Adding only `RoomOptions.EmptyTimeout` without `Rooms.Close`: an occupied room whose match should be torn down immediately (admin close, forced match teardown, or drain acceleration) would still require kicking every peer individually and waiting for the next `Tick`.
- Representing per-room timeout with a plain `time.Duration` and using a sentinel negative value for immediate close: zero already means "close on the next `Tick`" on `Rooms.EmptyTimeout`, so a pointer cleanly separates "inherit registry default" (`nil`) from "close on next `Tick`" (`0`) without inverting the sign semantics of `EmptyTimeout`.
- Emitting `LobbyHostChanged` events while removing members inside `Rooms.Close`: the room itself is being removed with all members simultaneously, so intermediate host transfers to departing peers would be spurious.

## Consequences

- Existing callers using `Rooms.Create` or `Rooms.CreateWith` with `EmptyTimeout: nil` see unchanged behavior.
- `Rooms.Close` does not kick transport sessions on its own; callers that want network disconnection still kick peers on their transport, matching `Rooms.Leave` and `Rooms.LeaveWithReason`.
- Testing: `rooms_test.go` verifies empty and occupied `Close` (handler callbacks, capacity release, code reuse, idempotent double-close), per-room `EmptyTimeout` overrides (shorter, longer, zero, negative, and caller mutation isolation), and concurrent `Close`/`Join`/`JoinCode`/`Tick`/`List` under `-race`; `rooms_internal_test.go` drives deterministic `beforeJoin` and `JoinAttempt` interleavings; `host_internal_test.go` verifies `Host` stops matches on both `Close` and per-room `EmptyTimeout`; `drain_test.go` verifies `Drain.Run` wakes immediately when an active room closes.
