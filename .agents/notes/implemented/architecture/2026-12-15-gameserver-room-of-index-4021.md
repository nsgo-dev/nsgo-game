# Agent Note: Index room membership for Host's per-packet room lookup

Status: implemented

## Problem

`Host.drain` calls `Host.roomOf` for every accepted packet before `Route`. `roomOf` called `Rooms.List`, which locks every room, clones labels and settings, builds a `RoomInfo` per room and sorts them, then copied each room's member slice until it found the sender. With many small rooms this sat on the serial packet path: a profile in #4021 attributed about 16% of sampled CPU to it, and a 100-room microbenchmark measured roughly 17 KB and 106 allocations per packet.

## Decision

`Rooms` keeps `seats`, a map from peer to the rooms it is a member of, and `Rooms.RoomOf(peer)` reads it:

- `seats` changes only where `Room.members` changes: `Rooms.join` (which also serves `Claim`, `JoinCode`, `JoinPassword*` and `QuickJoin`), `Rooms.LeaveWithReason`, and `Rooms.Close`. Each update runs while that room's `mu` is held, so the index and the member set move together and a closed room is never left in it. `Rooms.Tick` closes only empty rooms, so it has no seats to remove.
- `seatMu` guarding `seats` is a leaf lock, like `admitMu` and `stateMu`: it is taken under a room's `mu` and nothing is locked while it is held.
- `RoomOf` returns the lowest room ID when a peer holds several seats, which is the room the old ID-sorted scan found first. `Host.roomOf` is now a call to it; `Guard`, `Route` and disconnect handling are unchanged.
- `Host.leaveEveryRoom` still walks `Rooms.List`: it runs once per disconnect rather than per packet, and it also clears host and ready state that a non-member can hold.

## Alternatives considered

- **Have the game pass the room through `Route` and skip the lookup.** It needs no `Rooms` change, but every game would have to track seats itself, and `Host` would still do the scan before calling `Route`.
- **Keep one room per peer.** Simpler than a set, but a peer can be a member of several rooms (a lobby and a match), and the lowest-ID choice must survive leaving the lower room, so a set per peer is kept.
- **Cache the `List` result until membership changes.** It removes the sort but still copies member lists per packet and needs the same invalidation points as the index.

## Consequences

- A steady-state lookup takes one leaf lock and allocates nothing, independent of the number of rooms (`BenchmarkRoomsRoomOf`: about 60-70 ns and 0 allocations at 1, 10 and 100 rooms).
- Any new code path that adds or removes `Room.members` must call `Rooms.seat` or `Rooms.unseat` under the room's `mu`; `TestRoomsRoomOfMatchesScanUnderConcurrentChanges` compares the index with a full scan after concurrent joins, leaves and closes under the race detector.
- `Rooms.RoomOf` is public, so game code with its own routing can use the same lookup.
