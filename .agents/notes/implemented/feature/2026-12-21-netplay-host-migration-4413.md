# Agent Note: Deterministic host migration protocol for ListenHost and P2P sessions

Status: implemented

## Problem

Player-hosted `ListenHost` and `RelayTransport` matches terminated immediately whenever the hosting player left or disconnected: `ListenHost.Close` kicked remote clients with `"host left"`, `ServerWorld` and `ClientWorld` had no snapshot restore or server-rebinding hooks, `roomstate.Client` locked onto a fixed `serverID`, and `LockstepSession`/`RollbackSession` refused to change `host` mid-match. Games needed an authoritative handover protocol that survives both graceful host exits (zero ticks lost) and abrupt host drops (including chained and mid-election drops) without split-brain or stale-epoch regressions.

## Decision

Add a self-contained `HostMigrator` coordinator in `pkg/online/netplay/host_migration.go` multiplexed over reserved `Router` message ID `KindHostMigration` (`9`), paired with minimal state-restoration and rebinding primitives across `ListenHost`, `ServerWorld`, `ClientWorld`, `LockstepSession`, `RollbackSession`, and `pkg/online/netplay/roomstate`:

- **Bounded authoritative checkpoints (`MigrationCheckpoint`, `EncodeCheckpoint`, `DecodeCheckpoint`)**: The host periodically—and immediately on `CheckpointNow`, `LeaveGracefully`, or `TransferHost`—captures `ServerWorld` entities plus `NextEntityID`, optional `RoomState` and `SimState` bytes, replication epoch, tick, `HostLocalPeer`, and an ordered `RosterEntry` slice (carrying monotonic `JoinSeq`, host-observed `RTTMicros`, and optional direct-socket `Endpoint`). Payloads split across `ChannelReliableOrdered` chunks bounded by `MaxPartSize` (default `48000` bytes) and `MaxCheckpointSize` (default `4 MiB`), with strict version, length, uniqueness, ordering, and trailing-byte checks plus defensive byte copying on both encode and decode.
- **Deterministic split-brain-free election (`ElectNextHost`, `ElectionPolicy`)**: Surviving peers evaluate `ElectJoinOrder`, `ElectLowestPeerID`, or `ElectLowestRTT` against the identical checkpoint roster (host-observed `RTTMicros`, breaking ties by lowest `PeerID`) so every survivor picks the same successor. Mid-election candidate drops trigger immediate skip or `ElectionTimeout`-driven re-election at an incremented epoch (`electionBaseEpoch + electionRound`), higher epochs or higher deterministic priority within the same epoch force lower-priority hosts to step down, and stale old-epoch or non-host packets are dropped and counted.
- **Seamless promotion and rebinding**:
  - `ListenHost` adds `NewListenHostWithLocalID` (supporting `localID == server.LocalID()` on `RelayTransport` and `Router.Sub` views so client entity ownership survives promotion), `CloseWithReason(ReasonHostMigrating)`, and `Detach()` (for `TransferHost` when the former host remains as a client).
  - `ServerWorld` adds `NextEntityID`, `Restore(entities, nextID)`, and `Rebind(transport)`; `HostMigrator.RestoreServerWorld` applies `OwnershipPolicy` (`OwnershipReleaseToServer`, `OwnershipTransferToNewHost`, or `OwnershipDespawn`) to departed-host entities (covering both `Host` and `HostLocalPeer`) and increments the replication epoch.
  - `ClientWorld` and `roomstate.Client` add `ServerID`, `Rebind`, and `RetireEpoch` so surviving peers switch to the promoted host and reject stale old-epoch snapshots immediately without blanking rendered state before the new epoch's full snapshot arrives.
  - `roomstate.Server` adds `RestoreSnapshot(payload, newEpoch)`, `roomstate.State` adds strict JSON `MarshalSnapshot`/`UnmarshalSnapshot`, and `LockstepSession`/`RollbackSession` add `Host`/`SetHost`.

## Alternatives considered

- **Re-running peer-to-peer RTT probes during failover for `ElectLowestRTT`**: Probing live peer-to-peer RTTs after the host drops adds extra round-trips and lets peers observe slightly different latency rankings, risking split-brain elections. Recording host-observed `RTTMicros` in the authoritative checkpoint roster guarantees every survivor runs `ElectNextHost` over identical inputs while still favoring the best-connected candidate.
- **Integrating `roomstate` directly inside `pkg/online/netplay`**: `pkg/online/netplay/roomstate` already imports `pkg/online/netplay`, so importing `roomstate` from `netplay` would create a package cycle. Keeping `MigrationCheckpoint.RoomState` as opaque bytes in `netplay` and adding small `RestoreSnapshot`/`Rebind`/`RetireEpoch` helpers in `roomstate` preserves the existing acyclic package graph.
- **Calling `ClientWorld.Reset` during rebind**: Clearing the client's entity map immediately upon host change would fire `OnDespawn` for every entity and flash an empty frame until the new host's first snapshot arrives. `ClientWorld.Rebind` + `RetireEpoch` keeps rendered entities visible while immediately refusing old-epoch packets until the new epoch's full snapshot commits cleanly.

## Consequences

- **Benefits**: Player-hosted `ListenHost` and `RelayTransport` matches survive graceful exits, live host transfers, abrupt host crashes, simultaneous host+successor drops, and chained failovers down to a single survivor, while staying pure Go, `-race` clean, and `js/wasm` compatible with zero new dependencies.
- **Costs**: Host migration adds one reserved `Router` message ID (`KindHostMigration = 9`) and periodic reliable checkpoint bandwidth proportional to active entity/room/sim state size (configurable via `CheckpointInterval` and bounded by `MaxCheckpointSize`).
- **Verification**: Unit, loopback, split-brain, fragmented checkpoint, `roomstate`, and native 4-peer WebSocket/UDP `Relay` integration tests pass under `go tool nsgo test ./pkg/online/netplay/... -- -race`, `GOOS=js GOARCH=wasm go build ./pkg/online/netplay/...`, `go tool nsgo check`, `staticcheck`, `gameschema -check`, `internal/repocheck`, `changelog check`, and `verify-notes`.
