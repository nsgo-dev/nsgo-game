---
title: gameserver
description: Run the game's simulation on a server with no window, with rooms and matchmaking.
group: Multiplayer & Online
order: 133
---

`github.com/nsgo-dev/nsgo-game/pkg/online/gameserver` runs a game's fixed-step updates in a plain Go process, without an NSGo app, window, [`core.Scope`](loop.md) or cgo.

The `Update` function a game hands to [`gameloop.Loop`](loop.md) runs unchanged on the server: both step it with the same fixed `1/Rate` duration, so a dedicated server and the client share one simulation.

## server.yaml

`dedicatedserver init -config server.yaml` writes the default configuration, and `dedicatedserver serve -config server.yaml` starts the listeners, the match and the health endpoint it names. `gameserver.ParseConfig` reads the file, `Config.Marshal` writes it back, `DefaultConfig` returns what `init` writes, and `Config.Validate` checks every value. The file is strict: unknown fields, a second YAML document and a version other than 1 are refused with a `*loaderr.Error` naming the field, and durations are strings such as `15s`.

| Key | Default | Meaning |
| --- | --- | --- |
| `listen.websocket.addr` | `:8443` | The WebSocket listener's host:port. |
| `listen.websocket.origins` | none | Browser origins allowed to upgrade, such as `https://play.example.com`. Only the TLS listener filters origins, so naming any requires `tls`. |
| `listen.udp.addr` | `:8444` | The plain UDP listener's host:port. An address outside `listen` is not read; set at least one listener. |
| `tls.certFile`, `tls.keyFile` | none | The server's own certificate and key, so a page on HTTPS connects with `wss://` without a reverse proxy. Both or neither. |
| `auth.gracePeriod` | `15s` | How long a dropped peer keeps its ID and session. |
| `auth.idleTimeout` | `10s` | How long a peer may stay silent before it counts as dropped. |
| `auth.maxPeers` | `1024` | The most sessions held at once, peers inside their grace period included. |
| `limits.policy` | `disconnect` | What the guard does past a limit: `throttle`, `drop` or `disconnect`. |
| `limits.packetsPerSecond`, `limits.bytesPerSecond` | `120`, `65536` | Per-peer sustained rates; zero disables that bound. |
| `limits.burstPackets`, `limits.burstBytes` | none | A short burst on top of the sustained rate, one second's rate when omitted. |
| `limits.maxMessageSize` | `4096` | The largest single message, in bytes. |
| `limits.maxPendingReliable` | none | Reliable bytes reserved but not yet released per peer. |
| `rooms.defaultCapacity` | `4` | The seats a room `serve` opens gets. |
| `rooms.emptyTimeout` | `2m0s` | How long an empty room stays open before it is closed. |
| `rooms.maxRooms`, `rooms.maxMembers` | none | Process-wide room and member caps; zero leaves that cap off. |
| `match.rate` | `60` | Steps per second of the match `serve` runs. |
| `health.addr` | `:9090` | The `/healthz`, `/readyz` and `/metrics` endpoint; empty serves none. |

The file holds addresses and file paths, never credentials: a client is admitted by `netplay.Auth.Verify` in code, not by a secret in `server.yaml`. The example's serve loop seats each peer in a room, enforces the per-peer limits, relays accepted packets within the room and exposes health; a real server replaces the relay with its own packet handling.

## Runner

```go
r := &gameserver.Runner{
	Matches: []*gameserver.Match{
		{Name: "match-1", Rate: 60, Update: update},
		{Name: "match-2", Rate: 30, Update: update},
	},
	OnOverrun: func(m *gameserver.Match, lag time.Duration, missed int) {
		log.Printf("%s overran by %v (%d ticks missed)", m.Name, lag, missed)
	},
}
if err := r.Run(ctx); err != nil { ... }
```

`Runner.Run` blocks until its context is canceled, then waits for each match's in-flight tick and runs its `OnStop` before returning. Each match runs on its own goroutine at its own rate.

## A host that runs a match per room

`Host` is the one entry point a room-based game needs. It drains the transport in the order the server requires, enforces the guard, routes an accepted packet inside its sender's room, and starts and stops one match for every room that runs, so a game no longer has to order `NextEvent`, `Recv`, `Guard.Check`, `Room.Deliver` and `Runner.Start` itself.

```go
h := &gameserver.Host{
	Transport:   ws,                       // *netplay.WebSocketServer or *netplay.UDPServer
	Guard:       guard,
	Rooms:       rooms,
	Runner:      runner,
	NewMatch:    func(room *gameserver.Room) *gameserver.Match { return newMatch(room) },
	IdleTimeout: 2 * time.Minute,
}
if err := h.Run(ctx); err != nil { ... }
```

The loop each `Step` (5ms by default) applies this order:

1. `Transport.NextEvent`: a `PeerLeft` or `PeerDropped` leaves every room and resets the peer's guard state, then `OnEvent` (when set) receives the event.
2. `Transport.Recv`: each packet goes through `Guard.Check`; `GuardDisconnect` kicks the peer, leaves its rooms and resets its guard state, and a throttled packet is dropped.
3. The packet is delivered into `Room.Deliver` for the room its sender is in, or through `Route` when that is set.
4. Queued `Host.Do` and `Host.Call` callbacks run in FIFO order (up to 64 per drain), followed by `OnDrain` when set.
5. `Rooms.Tick` closes empty rooms, `Host` records the drain timestamp (`LastDrain`), and then each room's lifecycle is checked.

Use `Host.Do(fn)` (non-blocking, bounded by `QueueSize`, 1024 by default; returns `ErrHostQueueFull` or `ErrHostStopped`) or `Host.Call(ctx, fn)` to run game code on the Host goroutine serialized with membership sweeps. Because disconnects (`PeerLeft`, `PeerDropped`, and `GuardDisconnect`) sweep rooms before queued callbacks run in the same drain, a scheduled room transfer such as moving a party from a hub into a dungeon cannot resurrect a peer that just disconnected. Do not invoke `Host.Call` from inside a Host callback or with an uncanceled context from a match callback that `Host` may be stopping.

To detect a stalled Host loop without wrapping the transport, read `Host.LastDrain()` or `Host.Alive(maxAge)` (which defaults to `DefaultHostLivenessTimeout`, 5s, or `3*Step` when `maxAge <= 0`), or wire `WithHostReadiness(host, maxAge)` / `Health.AddHostReadiness` into `/readyz`. When `Runner.Health` is set, `Host.Run` automatically exports `nsgo_server_host_*` metrics labeled by `Host.Name` (defaulting to `host_<index>`).

A room that enters `RoomRunning` builds `NewMatch(room)` off `Host`'s packet-routing goroutine on a bounded worker pool and starts the returned match through `Runner.Start`, so slow world construction does not stall packet routing or other rooms. `NewMatch` may run concurrently across rooms, packets arriving while a match builds stay queued in the room's inbox until the match starts, a build whose room ended, closed, or advanced its epoch before completion is discarded, and a panic in `NewMatch` is recovered through `Runner.OnPanic`. A room that leaves `RoomRunning`, closes, or holds no members for `IdleTimeout` has its match stopped; a room never runs two matches, and `Host.Run` waits for in-flight match builds and stops every hosted match when it returns. `Host` waits for the asynchronous `Runner.Run` setup before starting a room match, so the first lifecycle tick cannot lose a match to `Runner.Start`'s pre-run no-op. `Route` may return another room to move a packet across rooms, which is how a lobby forwards a joining peer; a nil return drops it.

`Runner` also gained `Start`, so a match can be added while `Run` is running: it returns a stop function that ends that match alone and waits for its current tick, and it is a no-op before `Run` and after it returns. `Runner.Run` no longer refuses an empty `Matches` list, since a host may start every match at run time.

### Networked example (`examples/netarena`)

[`examples/netarena`](../../../examples/netarena/README.md) wires a full client and dedicated server through `gameserver.Host` and `netplay`:

- `arena/` holds the NSGo-free simulation, wire protocol, client session, `LoopbackServerTransport`, and `Server` (`Host` + `Rooms` + `Runner` + `Guard`).
- `cmd/server/` runs a dedicated server over WebSocket (`netplay.ListenWebSocket`) and/or UDP (`netplay.ListenUDPServer`), one `Host` per transport.
- The root package is a playable NSGo client that connects with `-ws ws://127.0.0.1:8443` or starts an embedded loopback `Host` when `-ws` is omitted.

```sh
# Dedicated server
cd examples/netarena && go run ./cmd/server -ws :8443 -udp :8444

# Client (or omit -- -ws ... to play against the embedded loopback Host)
cd examples/netarena && go tool nsgo dev -- -ws ws://127.0.0.1:8443

# Loopback, real WebSocket, real UDP, 16-client multi-room load and headless client tests
cd examples/netarena && go tool nsgo test ./...
```

## Asynchronous jobs

Use `gameserver.Go` for blocking work that must report back to a match. The function runs on a worker goroutine, while its callback runs on the match goroutine before a later `Update`, so the callback can safely mutate match state. A worker panic is recovered as `*gameserver.PanicError`.

```go
gameserver.Go(match,
	func(ctx context.Context) (PlayerRecord, error) {
		return loadRecord(ctx, playerID)
	},
	func(record PlayerRecord, err error) {
		if err == nil { match.Apply(record) }
	})
```

`match.Serial(key)` returns a queue whose jobs run in submission order, which is useful for writes belonging to one player. `MaxPending` bounds accepted jobs per match and defaults to 256; a rejected job calls its callback with `gameserver.ErrBusy`. On shutdown, `Runner` stops accepting jobs, waits up to `PendingTimeout` (five seconds when zero), and invokes unfinished callbacks with `context.DeadlineExceeded` before `OnStop`.

## Persistent world autosave

Use `gameserver.Autosave` to save a long-running world (a survival map, shared town or sandbox) periodically and on shutdown without stalling `Match.Update` on disk or database I/O:

```go
as := &gameserver.Autosave{
	Every: 30 * time.Second,
	Store: gameserver.FileStore("world-data"),
	Snapshot: func(key string) ([]byte, error) {
		return encodeWorldYAML(key) // YAML or JSON text, never gob
	},
	OnError: func(key string, err error) {
		log.Printf("autosave %s failed: %v", key, err)
	},
}
as.Attach(match)

// Inside match.Update, whenever a chunk or world key changes:
as.MarkDirty("overworld.yaml")

// Inside match.OnStop (or during a graceful drain):
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
if err := as.Flush(ctx); err != nil {
	log.Printf("final autosave flush: %v", err)
}
```

- `MarkDirty(key)` is cheap and coalesces repeated marks for the same key. At each `Every` interval (`DefaultAutosaveInterval`, 30 seconds when zero), `Runner` calls `Snapshot(key)` on the match goroutine between ticks so the snapshot sees consistent simulation state, then hands a copy of the encoded bytes to a background writer goroutine so `Update` never waits for disk.
- A newer snapshot for a queued key replaces the unwritten older one, and a failed write reports to `OnError`, keeps the key dirty, and retries with exponential backoff so the latest snapshot wins.
- `FlushKey(key)` snapshots `key` synchronously on the calling goroutine, clears its dirty mark, hands the cloned bytes to the background writer without blocking on I/O, and returns a buffered `<-chan error` that delivers the write outcome. Call it from `Match.Update` on logout or room transfer before removing the key from the match; a failed `FlushKey` reports on the channel and `OnError` without re-marking the key dirty.
- `Flush(ctx)` snapshots every dirty key immediately (ignoring `Every` and backoff) and waits for those writes and any in-flight writes from this `Autosave` until they finish or `ctx` ends. While the match is ticking, `Flush` takes its snapshots on the match goroutine between ticks; once the match has stopped (such as inside `OnStop`), it snapshots directly. Do not call `Flush` from inside `Update`; use `FlushKey` instead.
- `gameserver.NewSaveQueue(store)` wraps any `Store` with a shared write-behind queue that implements `Store` and can be assigned to `Autosave.Store` across multiple matches and offline writers. Writes for the same key are strictly serialized and ordered (never concurrent or reordered), `Load` and `Read` serve pending and in-flight writes before falling back to `Store.Read` (read-your-writes), `Enqueue` schedules an async write returning `<-chan error`, `Write` enqueues and waits for completion, and `FlushKey`/`Flush` wait for pending writes. `Autosave.Load` reads through the `Autosave`'s own queue or shared `SaveQueue`.
- `gameserver.FileStore(dir)` stores each key as plain-text YAML or JSON in `dir`, reusing [`save.FileBackend`](save.md#atomic-writes-and-backup-recovery)'s core-free atomic temp-file staging, `<key>.bak` rotation, directory sync, and stale `.save-*.tmp` cleanup without pulling NSGo into a dedicated server. `Write` refuses empty, binary (such as `encoding/gob`), or invalid YAML/JSON payloads without touching existing files, and `Read` falls back to `<key>.bak` if the primary file is missing or corrupt.
- Headless simulation and gameplay packages guarded by CI against NSGo imports include `pkg/world3d`, `pkg/physics3d`, `pkg/quality/qualitylevel`, `pkg/stats`, `pkg/inventory`, `pkg/ability`, `pkg/save/savepart`, `pkg/datatable`, `pkg/spatial/index`, `pkg/cues`, `pkg/jsonschema`, `pkg/expr`, `pkg/loot`, and `pkg/rpgdata`. Stable packages whose public APIs take NSGo types (`pkg/save`, `pkg/math2d`, `pkg/physics`, `pkg/tilemap`) keep those signatures for compatibility; server code should import their NSGo-free peers (`pkg/save/savepart`, `pkg/spatial/index`, `pkg/math3d`, `pkg/physics3d`, `pkg/world3d`) instead. `pkg/flow`, `pkg/dialogue`, `pkg/quest`, and `pkg/battle` still link NSGo through the deprecated `flow` and `dialogue` `SavePart` methods until those methods are removed, so call `Part` instead to keep working after the removal.

## Ticks and overruns

A match's step is `1/Rate` seconds (60 Hz when `Rate` is zero or negative). `Runner` schedules each tick against a fixed deadline (`next += step`), so `Update`'s own runtime and minor timer jitter come out of the remaining step budget rather than slowing the tick rate. When an update finishes past the next tick's deadline, `Runner` calls `OnOverrun` with the lateness and the number of whole steps it covers (at least 1). Missed ticks are **not** caught up: the deadline resets to one step from the moment the slow update returns, so a slow update slows the match rather than producing a burst.

## Stopping

Use `gameserver.Drain` on `SIGTERM`/`SIGINT` so a server stops in a fixed, bounded order instead of dropping active matches mid-tick:

```go
drain := &gameserver.Drain{
	Health:     health,                                // /readyz turns 503 at step 1
	Transports: []gameserver.DrainTransport{ws, udp},  // refuse new handshakes with "draining"
	Rooms:      rooms,                                 // wait until every room has ended or is empty
	Deadline:   30 * time.Second,                      // whole sequence; 30s when zero
	Notice:     func(remaining time.Duration) { notifyRestart(remaining) },
	OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
		log.Printf("drain %s (%v): %v", step, took, err)
	},
}
err := drain.Run(drainCtx, func() {
	cancelRunner()
	<-runnerDone
})
```

`Drain.Run` executes seven steps in order and reports each step's duration and error to `OnStep`:

1. `DrainStepNotReady` — calls `Health.SetDraining(true)` so `/readyz` returns `503` (even when `Health.Ready` is nil or returns true) while `/healthz` stays `200`.
2. `DrainStepRefuseSessions` — calls `SetDraining("draining", remaining)` on each transport (`*netplay.WebSocketServer`, `*netplay.UDPServer`). New handshakes are refused with `netplay.RejectMaintenance`, reason `"draining"`, and `RetryAfter`; already-connected peers keep playing and dropped peers may still resume within their grace period.
3. `DrainStepNotice` — calls `Notice(remaining)` so the game can warn connected peers before the room wait starts (skipped when `drainCtx` is already canceled).
4. `DrainStepWaitRooms` — waits until every room in `Rooms` is either empty or `RoomEnded`, until `Deadline` (`DefaultDrainDeadline`, 30s when zero) elapses from the start of `Run`, or until `drainCtx` is canceled.
5. `DrainStepCancelRunner` — invokes `cancelRunner`. Wrap canceling the runner's context with waiting for `Runner.Run` to return so in-flight ticks, pending async jobs (`Match.PendingTimeout`) and every match's `OnStop` finish before peers are disconnected.
6. `DrainStepKickPeers` — kicks every remaining connected peer on each transport with reason `"shutdown"`, ignoring `netplay.ErrUnknownPeer` for peers that left concurrently.
7. `DrainStepCloseTransports` — closes every transport (flushing queued frames and WebSocket kick close frames before closing listeners).

Steps 5 through 7 always run even when step 4 hits `Deadline` (`context.DeadlineExceeded`) or `drainCtx` is canceled (`context.Canceled`), so `OnStop` flushes state and sockets do not leak. Wire a second `SIGTERM`/`SIGINT` to cancel `drainCtx` so an operator can skip the room wait and jump straight to canceling the runner, kicking remaining peers and closing transports. `examples/dedicatedserver` implements this two-signal pattern.

A panic in one match's `Update` never takes down the process. The runner recovers it, reports it through `OnPanic`, and — with the default `StopMatch` action — ends only that match: it never ticks again (its state may be half-updated), its `OnStop` runs once, and every other match keeps ticking. Returning `Crash` instead stops every match, runs every `OnStop`, then re-panics from `Run` once they have all returned. A panic inside `OnStop` is recovered and reported the same way, with `Tick` 0.

```go
r := &gameserver.Runner{
	Matches: matches,
	OnPanic: func(p gameserver.Panic) gameserver.PanicAction {
		save(p.Report()) // crashreport.CrashReport: the client's crash schema
		return server.StopMatch
	},
}
```

`Panic` carries the match, the recovered value, the goroutine stack, the 1-based tick and the time. `Panic.Report()` builds a [`crashreport.CrashReport`](liveops.md#crash-reports), so server panic files and client crash files share one JSON schema.

The runnable example is `examples/dedicatedserver`:

```sh
go build ./examples/dedicatedserver
```

It builds with the plain Go toolchain and no NSGo runtime.

## Data tables

Servers can load item and enemy tables through [`pkg/datatable`](datatable.md), which has no NSGo dependency. For one table, take a [`Table.View`](datatable.md#immutable-views) at the start of the match. For several tables, register and load a [`datatable.Set`](datatable.md#reloading-a-set-of-tables), then assign it to `Runner.Data`. Before stepping the matches, the runner captures the latest published snapshot for each match whose `Match.Data` is unset. You can supply an earlier snapshot in `Match.Data` when replaying a match.

Read the rows from `Match.Data` and record `Match.Data.Version()` alongside the game's replay or result. After a successful reload, a match added with `Runner.Start`, such as the one `Host` starts for a room, pins the new generation while the active matches keep their pinned data.


## Matchmaking

`Matchmaker` queues `Ticket`s by mode and region and fills rooms of `RoomSize` players:

```go
mm := gameserver.NewMatchmaker(4)
mm.BaseWindow = 100       // rating difference allowed at enqueue time
mm.WindowGrowthPerSecond = 10
mm.MaxWindow = 400
mm.Enqueue(gameserver.Ticket{ID: 7, Mode: "coop", Region: "eu", Rating: 1200, Party: []string{"ada", "lin"}})
rooms := mm.Match()       // []gameserver.Matchup with TicketIDs and Players
```

A ticket's party is placed whole or not at all. The default rule fills rooms oldest-first and adds a ticket only when its rating difference from the room's oldest ticket fits within **both** tickets' current windows: `BaseWindow + WindowGrowthPerSecond * waited`, capped by `MaxWindow`. Matches never mix beyond the newer ticket's window, and an old ticket's window widening lets it meet a later arrival. `Cancel(id)` removes a waiting ticket without disturbing the rest; `Waiting` lists the queue oldest-first. Set `TicketTTL` to give new tickets a deadline. `Expire` removes expired tickets in deterministic order, and `Match` skips them. Set `Teams` to a value greater than one to split a room into balanced teams while keeping each party together. The split is deterministic by party size, rating and ticket ID, and is exposed as `Matchup.Teams`. `Enqueue` refuses a party larger than one team and a `Teams` count that does not divide `RoomSize`, the default rule only adds a party the teams can still hold, and a room a custom `Rule` returns that cannot be split with every party whole is not formed, so its tickets stay queued.

Set `Rule` to replace the matching function; it receives a group of tickets with the same mode and region, the room size and a `window` function, and returns `Matchup`s. The matchmaker removes the tickets listed in each returned room.

### Ticket properties and count bounds

`gameserver.Ticket` accepts copied string and numeric properties plus a typed `Query`. `Must` and `MustNot` terms must hold both ways between every pair of tickets in a match, while `Should` terms can contribute a deterministic score for queue rules. Numeric terms use inclusive `NumericRange` values, which is suitable for latency properties such as `Numbers["ping.eu"]`.

`MinCount`, `MaxCount` and `CountMultiple` let a queue start with fewer players and fill only valid party-preserving sizes. Zero values retain the previous exact `RoomSize` behavior. Matchmaker queue operations are safe for concurrent enqueue, cancel, listing and matching.

### Parties

Instead of assembling `Ticket.Party` manually before each queue, wire `Matchmaker` into [`social.PartyService`](social.md#parties) (`PartyOptions{Matchmaker: mm, Realtime: rt}`). The party leader's `Queue` builds one `Ticket` with all current members and `QueueProperties`, refuses duplicate queues while one is pending, cancels the ticket automatically on any membership change or disconnect timeout, and pushes match results or signed seat reservations (`DeliverMatch`) to every member while keeping the party together between matches.

### Matchmaker backfill

Call `Matchmaker.EnqueueBackfill(BackfillRequest{...})` to advertise vacant seats of an in-progress match alongside the normal ticket queue, and call `MatchBackfill()` to place compatible waiting tickets into those seats oldest-request-first. Backfill enforces mode/region equality, the mutual time-expanded skill window (`BaseWindow` + `WindowGrowthPerSecond` capped by `MaxWindow`), bidirectional `Query` filters (`Must`, `MustNot`, `Should`), whole-party placement, and per-team capacity and headcount/rating balance when `BackfillRequest.Teams` is set. Matched tickets are removed from the queue atomically so neither later backfill passes nor `Match()` can assign them twice, and completed requests are removed automatically once `RemainingSeats` reaches zero. Use `CancelBackfill`, `WaitingBackfill`, `BackfillLen`, and `ExpireBackfill` to inspect and manage pending requests.

### Elo and Glicko-2 ratings

Pair `ResultsBackend` with the pure-Go rating helpers in `gameserver`: `EloExpectedScore`, `UpdateElo`, `UpdateEloSeries`, `UpdateEloTeams`, and `UpdateEloMultiplayer` for Elo updates, and `DefaultGlicko2` / `UpdateGlicko2` (`Glicko2Rating`, `Glicko2Match`, `Glicko2Config`) for Mark Glickman's Glicko-2 rating periods using the bounded Illinois root-finder. Non-finite inputs, scores outside `[0, 1]`, and invalid bounds return `ErrInvalidRating`.

## Rooms

`Rooms` groups peers into independent rooms with a per-match lifecycle and its own packet inboxes. `JoinOrCreate(capacity, peer)` admits a peer to the lowest-numbered public waiting room without a password that has a free seat, or opens a room when none is available. The select-and-admit operation is serialized for concurrent callers, and a room that fills between selection and admission is retried. It ignores room modes; a server that configures `Rooms.Modes` uses `QuickJoin` below. `Rooms.RoomOf(peer)` returns the room a peer is seated in, the lowest ID when it holds several seats, from an index that joins, claims, leaves and closes keep current; `Host` uses it for every packet.

```go
rs := gameserver.NewRooms()
rs.EmptyTimeout = 30 * time.Second
rs.Snapshot = func(r *gameserver.Room) []byte { return encodeWorldState(r) }
room, _ := rs.Create(4, true)             // capacity 4, private with a code
join, _ := rs.JoinCode(room.Code(), peer) // or rs.Join(room.ID(), peer)
room.Start()                              // epoch 1, tick 0
room.Advance()                            // tick 1 while running
room.End()
room.Start()                              // epoch 2, tick 0: a fresh match
rs.Leave(room.ID(), peer)
rs.Tick()                                 // close rooms empty for EmptyTimeout
```

To bind data tables to a room match, call `room.StartWithData(set.Current())`. Get the epoch and snapshot together with `room.MatchData()`, then give that snapshot to `Match.Data` and record its version with the epoch for replays or results. The ended room keeps the pair until the next start.

- A room's `Deliver`/`Recv` only accept and expose packets of its own members, so two rooms never see each other's traffic.
- `Join` on a running match calls `Snapshot` and returns it with the current epoch and tick; the joiner applies that full state before deltas.
- `Start` after `End` advances the epoch and resets the tick, so clients can drop the old match's tick state without waiting for the counter to wrap.
- A private room's `Code` is accepted by `JoinCode`; a full room returns `ErrRoomFull`, an unknown code `ErrRoomNotFound`.
- An empty room — whether nobody joined it or its last member left — closes after `EmptyTimeout` (or its per-room `RoomOptions.EmptyTimeout` when set, with zero or negative closing on the next `Tick`) when `Tick` runs, releasing its ID and private code.
- `Rooms.Close(id, reason)` closes one room immediately without waiting for `EmptyTimeout`, removes any remaining members in join order with `reason` (notifying `MatchHandler.Left` and freeing admission counts), releases its ID and private code, wakes state watchers such as `Drain`, and lets `Host` stop its match on the next lifecycle pass.
- Set `RoomOptions.SpectatorCapacity` (and optionally `Capacity.MaxSpectators`) to allow read-only spectators to join via `Rooms.JoinSpectator`, `JoinSpectatorPassword`, or `JoinSpectatorCode` without consuming player `Capacity` or `Capacity.MaxMembers`. Spectators are listed with `Room.Spectators()` / `SpectatorCount()` / `IsSpectator(peer)` and targeted with `Room.BroadcastSpectators`; `Room.Deliver` rejects spectator packets with `ErrSpectatorReadOnly` (counted in `SpectatorDroppedPackets()`), `SetReady`/`SetSetting`/`StartBy` refuse spectators, and `LeaveSpectator`, unified `Leave`, `Close`, and `Tick` clean up spectators on disconnect or room close.

Each room's inbox is bounded per member, like the transports' inboxes, so a match that falls behind its packet loop holds a fixed amount of memory:

```go
rs.SetLimits(gameserver.RoomLimits{PerPeer: 256, Warning: 1024}) // the defaults; applies to open and future rooms
if err := room.Deliver(peer, pkt); errors.Is(err, gameserver.ErrRoomInboxFull) {
	wsServer.Kick(peer, "room inbox full")
}
room.Drain(4, func(p netplay.Packet) { apply(p) }) // up to 4 per member, round robin in join order
stats := room.InboxStats()                          // Queued, Dropped, Refused, Warnings, Backlog
```

- A member's queue holds at most `PerPeer` packets (zero uses `DefaultRoomInboxPerPeer`, 256; negative removes the cap). A packet that arrives at a full queue evicts that member's oldest unreliable packet; when the queue holds only reliable packets, an arriving unreliable packet is dropped and a reliable one is refused with `ErrRoomInboxFull`, so the packet loop should disconnect that peer. One member's flood evicts only its own packets.
- `Drain` reads every member fairly: each member's oldest packet, then each member's next, up to the budget per member, so a peer that floods the room does not delay the others. Its callback runs without the room's lock held. `Members` returns peers in join order.
- `InboxStats().Warnings` counts once when the room's whole backlog passes `Warning` and again only after it has fallen to half of it (zero uses `DefaultRoomInboxWarning`, 1024; negative turns it off).
- `End`, `Leave` (for the leaving member), `Close` and `Tick` closing a room discard the packets still queued.
### Lobby
`Rooms.CreateWith(host, RoomOptions{...})` opens a room with a lobby: a display name, an optional password, initial settings such as a mode or a map, and an optional per-room `EmptyTimeout` override. `Create(capacity, private)` keeps its old behavior and opens a lobby without a name, password, settings or per-room timeout.

```go
room, _ := rs.CreateWith(0, gameserver.RoomOptions{
	Capacity: 4,
	Name:     "Friday night",
	Password: "secret",                    // stored as a salted scrypt hash, never in plain text
	Settings: map[string]string{"mode": "ctf"},
})
join, err := rs.JoinPassword(room.ID(), peer, "secret") // ErrPasswordRequired or ErrWrongPassword otherwise
ready, err := rs.Find(gameserver.RoomFilter{Mode: "ctf", NotFull: true}) // private rooms only with IncludePrivate
```

- `Room.Host` is the peer named at creation while it is the host, otherwise the earliest-joined member. On the default `HostOldest` policy a host that leaves hands the room to the next member in join order, so the transfer is deterministic; `HostServer` leaves the host at 0 and lets only the server start the room.
- `Room.SetReady(peer, ready)` and `Room.AllReady()` require every member except the host to be ready, with at least two members, so the host starts the room rather than marking itself ready. `Room.StartBy(peer)` refuses a non-host with `ErrNotHost` and a lobby that is not all ready with `ErrNotReady`.
- `Room.SetSetting(by, key, value)` is host-only and clears every ready flag, so members ready again against the new rules; an unchanged value changes nothing. `Room.Settings` returns a copy.
- A password-protected room refuses `Join` and `JoinCode` with `ErrPasswordRequired`; `JoinPassword` compares the password in constant time and admits on a match. A room without a password ignores the argument.
- `Rooms.List` and `Find` report the name, host, ready count, whether a password is set and the settings beside the old fields; `Find` filters by mode, free seats, waiting state and private rooms.
- `Rooms.LobbyEvents` drains the ready and host changes a game should broadcast.

`Rooms.QuickJoin(mode, peer)` places a peer in the fullest public room of `mode` with a free seat and opens one when every room is full, so rooms fill before new ones appear; the fullest room wins and the lowest ID breaks ties, so the result is deterministic. `Rooms.Modes` configures each mode's capacity and whether QuickJoin may place a peer in a room whose match already runs (that peer receives the room's Snapshot). Concurrent calls are serialized, so a burst of players fills rooms instead of opening one room each. An unconfigured mode is `ErrUnknownMode`, and a server at `Capacity.MaxRooms` with no free seat is `ErrNoCapacity`.
### Capacity and load shedding

The per-room capacity and inbox limits above protect one match. Process-wide load shedding caps rooms and members and flips the host busy when ticks fall behind or a match mailbox backs up, so new matches and handshakes are refused quickly and placed elsewhere instead of slowing down every match already running:

```go
runner := &gameserver.Runner{
	Matches: matches,
	LoadPolicy: gameserver.LoadPolicy{
		OverrunRatio: 0.05,             // busy past 5% overrunning ticks in Window (default)
		Window:       10 * time.Second, // sliding window for p50/p99 and overrun ratio (default)
		// ClearRatio defaults to OverrunRatio/2 (0.025); Cooldown defaults to Window/2 (5s).
	},
}

rs.SetLoad(gameserver.Capacity{
	MaxRooms:     200,
	MaxMembers:   800,
	OverrunRatio: 0.05,
	Window:       10 * time.Second,
}, runner.Load)
if _, err := rs.Create(4, false); errors.Is(err, gameserver.ErrServerBusy) {
	// tell the matchmaker to place this match on another host
}

auth := netplay.Auth{
	Verify:      gameserver.RefuseWhenBusy(runner.Busy, verifyToken),
	GracePeriod: 15 * time.Second,
}

health := gameserver.NewHealthWith(worldReady, metrics,
	gameserver.WithLoadReadiness(runner.Load, 5*time.Second),
)
```

- `Runner.Load()` computes per-match and overall tick `P50`, `P99` and `OverrunRatio` over `LoadPolicy.Window` (10s by default), checks every active match's mailbox backlog (`Match.MailboxWarning`, defaulting to three-quarters of `Match.Mailbox` capacity with half-threshold hysteresis; negative disables it), and exposes a hysteresis-filtered `Busy` flag (`Runner.Busy()`).
- Once the runner has run for `Window`, `Busy` flips true when the overrun share passes `OverrunRatio` (default `0.05`, negative disables overrun triggers) or immediately when any match mailbox enters backlog warning. To avoid flapping, `Busy` stays true until every mailbox warning clears, the overrun share falls to `ClearRatio` (default `OverrunRatio/2`) or below, and that healthy state holds for `Cooldown` (default `Window/2`, negative disables time cooldown).
- `Rooms.SetLoad` (or `Rooms.SetCapacity` with a custom `busy func() bool`) enforces `MaxRooms` on `Create`, `MaxMembers` (`MemberCount`) on new joins, and the busy/load check on both, returning `ErrServerBusy`. Members already in a room keep resuming through `Join`, and `Leave` and `Tick` work unchanged so running matches drain normally. Both callbacks run with no `Rooms` or `Room` lock held, so they may call `List` or `MemberCount`.
- `gameserver.RefuseWhenBusy`, `RefuseHelloWhenBusy` and `RefuseIdentifyWhenBusy` wrap `netplay.Auth.Verify`, `VerifyHello` and `Identify` so new handshakes fail fast with `*netplay.RejectError{Code: netplay.RejectServerFull, Reason: "busy"}` before token verification runs. Resuming peers bypass `Verify` in `netplay` and keep reconnecting within their grace period.
- `gameserver.NewHealthWith` with `WithLoadReadiness(runner.Load, hold)` (or `WithBusyReadiness` / `Health.SetBusyReadiness`) ANDs `!busy` into `/readyz` while keeping `/healthz` at `200`: `/readyz` flips to `503` immediately on busy and returns to `200` only after busy stays false for `hold` (`DefaultReadyHold`, 5s when zero). `WithLoadReadiness` also registers `LoadCollector(runner.Load)` on `/metrics`.
- Passing `Load: runner.Load` to `AdminCommands` appends the runner's busy state, overrun ratio, tick p50/p99 and per-match mailbox counts to the `rooms` operator command.

### Broadcast groups

`Room.Broadcast` sends one payload to the room's current members, and `Group` is an ordered peer set for anything else that receives the same message, such as a team or a match's spectators:

```go
failed := room.Broadcast(tx, netplay.ChannelReliableOrdered, msg, sender) // everyone but the sender
var red gameserver.Group
red.Add(peer)                                                           // false if already a member
failed = red.Broadcast(tx, netplay.ChannelUnreliable, state)
red.Remove(peer)                                                        // on PeerLeft
```

- Both send in join order through `netplay.SendMany` and return the peers whose send failed, in that order, so the caller can kick or remove exactly those peers; a nil result means every send was accepted.
- `except` skips peers such as the sender. `Group.Add` ignores `PeerBroadcast` and peers already in the group; `Group` is safe for concurrent use.
- A `Group` does not follow the transport's membership: remove a peer when `NextEvent` reports it left.

### Match lifecycle handlers

A room may attach a `gameserver.MatchHandler` before admitting peers. `JoinWithMeta` calls `JoinAttempt` before taking a seat, then calls `Joined` after admission. Returning false leaves the room unchanged and returns the handler's reason. `LeaveWithReason` reports quit, dropped, kicked or replaced departures through `Left`. `Room.Signal` invokes the handler with a copied message, while `Room.Terminate` calls `Terminate(grace)` before ending the room. `Room.SetLabel` replaces searchable metadata copied into `RoomInfo.Label`.

The legacy `Join` and `Leave` methods remain valid and use empty metadata and the `quit` reason. Callbacks should finish quickly and coordinate any longer work through the server's match mailbox.

## Rate limits and input validation

`Guard` enforces a per-peer policy before packets reach a room or simulation:

```go
g := gameserver.NewGuard(gameserver.Limits{
	PacketsPerSecond:   60,
	BytesPerSecond:     64 << 10,
	MaxMessageSize:     8 << 10,
	MaxPendingReliable: 256 << 10,
}, gameserver.LimitDisconnect)
g.Validate = func(peer netplay.PeerID, p netplay.Packet) error { return checkInput(p) }
action, err := g.Check(peer, packet)
if action == server.GuardDisconnect {
	_ = srv.Kick(peer, err.Error()) // end the transport session for good
}
```

- Token buckets for packets and bytes with optional bursts; `LimitThrottle`/`LimitDrop` refuse the packet and keep the peer connected, `LimitDisconnect` refuses the peer from then on (`GuardDisconnect`). `GuardDisconnect` only flips the guard's own flag, so act on it with `Kick` on the `WebSocketServer` or `UDPServer`, which removes the session for good and tells the client why (see [the netplay guide](netplay.md#connection-handshake-and-reconnect)).
- `MaxMessageSize` rejects an oversized packet before it is buffered; `ReserveReliable`/`ReleaseReliable` bound reserved reliable bytes.
- `Validate` runs only for an admitted packet; a non-nil error drops it with `ErrInvalidInput`, increments that peer's `Violations`, and never reaches the simulation.
- `Stats(peer)` reports packets, bytes, dropped, violations and pending reliable bytes per peer; `Reset` forgets a reconnecting peer. Per-peer state and O(1) checks leave other peers' ticks unaffected.

The guard is transport-agnostic: call `Check` at the packet loop and act on the returned `GuardAction`.

## Audit log

`audit` keeps an append-only record of the server's administrative and security-relevant events — kicks, replaced sessions, operator commands, destructive routes — as JSON Lines, one file per UTC day:

```go
log, err := audit.Open(audit.Options{Dir: "audit", Retain: 30})
log.Log(audit.Record{Actor: "admin:ada", Action: "peer.kick", Subject: "peer:42", Data: map[string]any{"reason": "cheating"}})
// on shutdown, after the runner drains:
log.Close()
```

- Each line is one record: `{"v":1,"time":"2026-11-28T09:15:02.500Z","actor":"admin:ada","action":"peer.kick","subject":"peer:42","data":{"reason":"cheating"}}`; the schema, versioned by each line's `v`, is on [File Formats](formats.md). `Log` fills in `v`, the current `time` and an empty `actor` as `"system"`, and a record lands in the file of its own UTC day, so a replayed batch lands in the files of the days it happened.
- Files are `<Dir>/<yyyy-mm-dd>.jsonl`, opened append-only and never rewritten, rolled at UTC midnight: greppable, diffable and shippable to a log store, with no database.
- `Log` never blocks the tick: records buffer in a queue of `Queue` (4096 by default), and a full queue drops and counts. `Dropped()` reports the total, worth exporting on `/metrics`. One background goroutine appends and fsyncs in batches; `Close` flushes what remains and returns the first write failure.
- `Retain` keeps that many days of files, counting back from the day being written, and deletes older ones as the log rolls; 0 keeps everything.

## Peer-to-peer relay

Lockstep and rollback sessions are peer-to-peer, but players behind NAT or in a browser cannot reach each other. `netplay.Relay` forwards their packets: each player connects to the relay with a `netplay.RelayTransport`, and the relay passes each frame to the member of the player's session it is addressed to.

```go
relay, err := netplay.NewRelay(netplay.RelayConfig{
	// Check the player's token and name the match it joins; the error text is the rejection reason.
	Join: func(peer netplay.PeerID, token []byte) (string, error) {
		return matchOf(token)
	},
	MaxSessionPeers: 2,
})
auth := relay.Auth(netplay.Auth{GracePeriod: 15 * time.Second})
srv, err := netplay.ListenWebSocketTLSFiles(":443", 1, auth, "cert.pem", "key.pem", nil) // or netplay.ListenUDPServer(":7777", 1, auth)
go relay.Serve(ctx, srv)
```

```go
cli, err := netplay.DialWebSocket("wss://relay.example.com/", token) // or netplay.DialUDP(addr, serverPubKey, token)
peerTx := netplay.NewRelayTransport(cli, netplay.RelayTransportConfig{})
// Once peerTx.Peers() lists the opponent:
session := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: peerTx, Sim: sim})
```

- The relay runs on a `WebSocketServer`, `WebTransportServer`, or `UDPServer`, so every player passes [the connection handshake](netplay.md#connection-handshake-and-reconnect) first. `relay.Auth` runs the base `Auth.Verify`, when set, and then `Join`; an empty session name is rejected with `no session`, and a session that already holds `MaxSessionPeers` (8 by default) with `session full`.
- Frames go only between members of one session. A frame addressed to another session's peer, to the relay, to its sender, or malformed is dropped and counted in `Stats().Dropped`; `RelayTransport.Send` refuses an ID outside the session with `ErrUnknownPeer`.
- `Peers` lists the other members, including members inside the grace period, so a session does not lose a player who is reconnecting. The relay sends the membership again every second, so a client whose update was lost on UDP catches up.
- A player who joins the relay session while a match runs takes part once the match's host admits them with `AddPeer`, and one who leaves is no longer waited for once the host calls `RemovePeer` (see [the netplay guide](netplay.md#players-joining-and-leaving-mid-match)).
- `ChannelReliableOrdered` is reliable end to end: each message is numbered per peer, the receiver acknowledges it (with a selective acknowledgement of the next 64), and the sender resends what is missing after a timeout adapted to the measured round trip. It works over UDP, and a message the relay could not deliver while a player reconnected with the inner transport's `Reconnect` arrives once the player is back. At most 1024 messages may wait for acknowledgement per peer; past that `Send` returns `ErrRelayBacklog`. A receiver holds at most 4 MB of one peer's messages that arrived ahead of a missing one and drops the rest until they are resent. `ChannelUnreliable` packets are sent once.
- When the inner transport's `Reconnect` admits the player as a new peer instead of resuming, because the grace period passed or the relay restarted, the `RelayTransport` starts over: it forgets the old members and unacknowledged messages, even when the relay hands out the same ID again, and waits for the new session's membership.
- Acknowledgements and resends happen inside `Recv`, which the sessions call every tick through `Poll`.
- The relay never reads payloads. It writes to each member on that member's own goroutine through a queue of `QueueSize` frames (256 by default), so a slow player delays only itself; frames past the queue are dropped, and reliable ones are resent by their sender.
- A relay serves one server for its lifetime, so WebSocket and UDP players cannot share a session; run one relay per protocol. `Serve` may be called again on the same server after it returns, and the players still connected keep their sessions. A payload is at most `MaxRelayPayload` bytes.
- Client-to-relay UDP links are encrypted and authenticated with Noise NK and ChaCha20-Poly1305 (see [the netplay guide](netplay.md#connection-handshake-and-reconnect)); use `wss://` for WebSocket links. The relay itself still sees forwarded payloads, as end-to-end encryption between relay peers is out of scope.

### Relay latency

`BenchmarkRelayRoundTrip` in `game/online/netplay` measures the round trip of a 48-byte message on one machine over the loopback interface. "Direct" is a client and its server, one hop each way; "relay" is two `RelayTransport`s through a local relay, two hops each way, sending reliably as rollback does:

| Path | Linux x86-64, 24 cores | macOS arm64, 10 cores |
| --- | --- | --- |
| UDP direct | 63 µs | 34 µs |
| UDP through the relay | 188 µs | 94 µs |
| WebSocket direct | 44 µs | 33 µs |
| WebSocket through the relay | 187 µs | 87 µs |

A local relay adds roughly 55 to 145 µs to a round trip, well under a millisecond and under a tenth of a 60 Hz tick. Over the internet the relay's cost is the extra network distance of the detour, so run relays in the regions where players are. Reproduce the numbers with:

```sh
go tool nsgo test ./pkg/online/netplay -run '^$' -bench BenchmarkRelayRoundTrip
```

### Direct hosting with portmap and relay fallback

For player-hosted servers on desktop or mobile (`netplay.NewListenHost`, `netplay.ListenUDPServer`, or `netplay.ListenWebSocket`), try [`portmap.Open`](portmap.md) before routing traffic through the relay. `portmap` attempts PCP, NAT-PMP, and UPnP IGD v2/v1 with a short timeout, rejects private or carrier-grade NAT external addresses with `portmap.ErrDoubleNAT`, renews the lease in the background, and deletes the mapping on `Close`. Whenever `portmap.Open` returns `ErrNoGateway`, `ErrRefused`, `ErrDoubleNAT`, or `ErrUnsupported` (including all web builds), fall back to `netplay.RelayTransport` so the relay stays the reliable default when direct connectivity is unavailable:

```go
var relayURL string
var token []byte

m, err := portmap.Open(ctx, portmap.Request{
	Protocol:     portmap.UDP,
	InternalPort: 7777,
	Description:  "Player Host",
	Lifetime:     time.Hour,
})
if err == nil {
	defer m.Close()
	fmt.Println("Direct host:", m.External())
} else {
	// ErrNoGateway, ErrRefused, ErrDoubleNAT, or ErrUnsupported: fall back to the relay.
	cli, dialErr := netplay.DialWebSocket(relayURL, token)
	if dialErr == nil {
		peerTx := netplay.NewRelayTransport(cli, netplay.RelayTransportConfig{})
		defer peerTx.Close()
	}
}
```

### WebRTC data channels

Decision: `game/online/netplay` does not build WebRTC data channels with STUN now; the relay is the path for every peer-to-peer session.

- WebRTC needs ICE with STUN and TURN, DTLS and SCTP. Browsers provide them through `RTCPeerConnection`, but native targets would need all of them in Go; NSGo does not expose a platform WebRTC stack, and the only complete Go implementation is a large third-party stack that every native build would carry.
- A relay is needed anyway: STUN fails behind symmetric NATs, common on mobile carriers, and TURN is itself a relay. Signaling also needs a server.
- Rollback traffic is small, and a nearby relay adds little latency (see above).

Revisit it when measurements show players near each other but far from every relay region, or when NSGo exposes WebRTC on native targets. The design then is a WebRTC transport behind the same `Transport` interface that tries a direct path with STUN and falls back to `RelayTransport`, so sessions do not change.

## TLS, origins, health and metrics

A browser on an HTTPS page needs `wss://` (WebSocket) or `https://` over HTTP/3 QUIC (WebTransport). `netplay.ListenWebSocketTLS` wraps the WebSocket listener in TLS and checks the browser Origin during the upgrade, `ListenWebSocketTLSFiles` loads a PEM certificate and key, and `ListenWebTransport` / `ListenWebTransportFiles` expose the same Origin policy over QUIC/HTTP/3. All take the same `Auth` as `ListenWebSocket` (see [the connection handshake](netplay.md#connection-handshake-and-reconnect)):

```go
srv, err := netplay.ListenWebSocketTLSFiles(":443", 1, auth, "cert.pem", "key.pem",
	[]string{"https://game.example.com"})
```

An `Origin` outside the allow-list is refused with `403` before the WebSocket handshake; an empty allow-list accepts any Origin and `"*"` accepts all, while an empty Origin (native game clients) is allowed. Each entry is a `scheme://host` Origin such as `https://game.example.com`; a trailing slash is ignored, and an entry that names a path or query makes the listener fail at start-up.

`gameserver.Health` serves deployment endpoints:

```go
health := gameserver.NewHealth(func() bool { return worldReady() }, func() gameserver.Metrics {
	return gameserver.Metrics{Peers: peers, Rooms: rooms, BytesIn: in, BytesOut: out}
})
http.ListenAndServe(":8080", health)
```

- `GET /healthz` — process liveness;
- `GET /readyz` — 200 while `Ready` returns true, else 503;
- `GET /metrics` — Prometheus text metrics (see the table below).

Observe each server tick with `health.ObserveTick(time.Since(start))`. For per-match detail, set the runner's `Health` field and it records every match's tick durations itself, and wrap its overrun callback with `health.OnOverrun` to count overruns and missed ticks per match; an unnamed match is reported as `match_<index>`. When `Runner.Health` is set (or `WithHostReadiness` / `Health.AddHostReadiness` is used), `Host.Run` also exports `nsgo_server_host_*` liveness and work-queue series automatically and `WithHostReadiness(host, maxAge)` fails `/readyz` with `503` whenever the Host loop is stopped or stalled past `maxAge`. `health.AddCollector` appends more series on every scrape: `gameserver.GuardCollector(guard)` exports a guard's totals across every peer it has seen (`Guard.Totals` keeps a peer's counters after `Reset`), `gameserver.InboxCollector(name, transport)` exports a transport's inbox drops and refusals, `gameserver.LoadCollector(runner.Load)` (also added automatically by `WithLoadReadiness`) exports sliding-window load, per-match tick p50/p99 and mailbox backlog gauges, `gameserver.HostCollector(name, host)` exports a Host's liveness and queue series when not already attached through `Runner.Health`, `gameserver.LinkCollector(name, transport)` exports per-peer RTT, jitter, loss and byte/packet totals from any `netplay.LinkReporter`, and any `func(io.Writer)` adds raw exposition text. For structured game-level counters and gauges without hand-formatting Prometheus text, pass `gameserver.WithExtraMetrics(func() []gameserver.Metric)` to `NewHealthWith` or call `health.AddExtraMetrics`: each `Metric` (`Name`, `Help`, `Type`, `Value`, `Labels`) is validated against Prometheus name and label rules, grouped by family, escaped and emitted in deterministic name and label order after the built-in series.

| Series | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `nsgo_server_peers` | gauge | | Peers connected to this server |
| `nsgo_server_rooms` | gauge | | Open rooms |
| `nsgo_server_tick_duration_seconds` | gauge | | Last fixed-step duration |
| `nsgo_server_bytes_in_total`, `nsgo_server_bytes_out_total` | counter | | Bytes received and sent |
| `nsgo_server_match_tick_seconds` | histogram | `match` | Per-match tick durations, 0.5 ms to 100 ms buckets |
| `nsgo_server_match_overruns_total` | counter | `match` | Ticks that finished past the next tick's deadline |
| `nsgo_server_match_missed_ticks_total` | counter | `match` | Whole tick intervals those overruns covered |
| `nsgo_server_host_running`, `nsgo_server_host_last_drain_timestamp_seconds`, `nsgo_server_host_queue_len` | gauge | `host` | Whether `Host.Run` is running, Unix timestamp of its last drain, and queued `Do`/`Call` callbacks |
| `nsgo_server_host_drains_total` | counter | `host` | Completed Host drain cycles |
| `nsgo_server_load_busy`, `nsgo_server_load_overrun_ratio`, `nsgo_server_load_mailbox_warning` | gauge | | Runner load shedding flag, sliding-window overrun share and mailbox warning flag (`LoadCollector`) |
| `nsgo_server_match_tick_p50_seconds`, `nsgo_server_match_tick_p99_seconds`, `nsgo_server_match_overrun_ratio`, `nsgo_server_match_mailbox_len`, `nsgo_server_match_mailbox_warning` | gauge | `match` | Per-match sliding-window tick p50/p99, overrun share and mailbox backlog (`LoadCollector`) |
| `nsgo_server_guard_packets_total`, `nsgo_server_guard_bytes_total`, `nsgo_server_guard_dropped_total`, `nsgo_server_guard_violations_total` | counter | | Guard totals across all peers, including forgotten ones |
| `nsgo_net_inbox_unreliable_dropped_total`, `nsgo_net_inbox_reliable_refused_total`, `nsgo_net_inbox_reliable_warnings_total` | counter | `transport` | Transport inbox drops, refusals and backlog warnings |
| `nsgo_net_link_rtt_seconds`, `nsgo_net_link_rttvar_seconds`, `nsgo_net_link_loss_ratio` | gauge | `transport`, `peer` | Per-peer smoothed RTT, RTT variance and packet loss ratio (`LinkCollector`) |
| `nsgo_net_link_bytes_sent_total`, `nsgo_net_link_bytes_recv_total`, `nsgo_net_link_packets_sent_total`, `nsgo_net_link_packets_recv_total` | counter | `transport`, `peer` | Per-peer byte and packet counters (`LinkCollector`) |
| `nsgo_net_link_send_rate_bytes_per_second`, `nsgo_net_link_queued_bytes`, `nsgo_net_link_drain_seconds` | gauge | `transport`, `peer` | Per-peer paced send rate, queued outbound bytes, and estimated queue drain time (`LinkCollector`) |

`Health` answers the three endpoints through package `servicehealth`, which the account, cloud save and leaderboard daemons serve theirs with too (see [Health and metrics](backend-deploy.md#health-and-metrics)), so every service answers its probes, methods and unknown paths the same way.

### Container and draining

Build the example as a static, cgo-free binary and run it as a small container:

```dockerfile
FROM golang:1.27 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go -C examples/dedicatedserver build -o /out/server .

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/server /server
ENTRYPOINT ["/server"]
```

Run it with `SIGTERM` as the stop signal (`docker stop` and Kubernetes send `SIGTERM` by default). On the first `SIGTERM`, `examples/dedicatedserver` runs `gameserver.Drain`: `/readyz` flips to `503` while `/healthz` stays `200`, the WebSocket and UDP listeners refuse new handshakes with `RejectMaintenance` (`"draining"`), active rooms are awaited up to `Drain.Deadline` (30s by default), the runner is canceled so in-flight ticks, pending async jobs and `OnStop` finish, remaining peers are kicked with `"shutdown"`, and the transports and health endpoint close. A second `SIGTERM` cancels the drain context and skips the room wait.

When deploying on Kubernetes, set `terminationGracePeriodSeconds` strictly higher than `Drain.Deadline` plus the shutdown tail (`Match.PendingTimeout`, `OnStop` state flush, and up to 1s for WebSocket close frames) — and leave room if your readiness probe or load balancer lags `/readyz`:

```yaml
spec:
  terminationGracePeriodSeconds: 60 # > Drain.Deadline (30s) + PendingTimeout (5s) + OnStop + flush
  containers:
    - name: gameserver
      readinessProbe:
        httpGet: { path: /readyz, port: 9090 }
      livenessProbe:
        httpGet: { path: /healthz, port: 9090 }
```

If `terminationGracePeriodSeconds` is shorter than `Drain.Deadline` plus `OnStop`, Kubernetes sends `SIGKILL` before `OnStop` finishes flushing state or peers receive their `"shutdown"` kick. Keep the health server listening until `Drain.Run` returns so probes observe `503` on `/readyz` and `200` on `/healthz` throughout the drain.

### Zero-downtime restarts

On a single VM or bare-metal host, `gameserver.Handoff` and `gameserver.Inherited` let a Unix dedicated server replace its binary without a port-rebinding gap in which new WebSocket players are refused:

1. **Startup (`Inherited` + `ServeWebSocketWith` + `SignalReady`)**: before calling `net.Listen`, ask `gameserver.Inherited("ws")` (and `gameserver.Inherited("health")` if the health endpoint stays on the same port). Pass the raw `*net.TCPListener` to `netplay.ServeWebSocket` or `netplay.ServeWebSocketWith` (passing `TLS` and `AllowedOrigins` in `netplay.WebSocketOptions` so you keep the raw listener for later upgrades), start the match runner, and call `handoff.SignalReady(ctx)` once `Handoff.Ready` reports true.
2. **Upgrade (`SIGUSR2` -> `Handoff.Upgrade`)**: when an operator sends `SIGUSR2`, the old process calls `handoff.Upgrade(ctx)`. `Upgrade` duplicates every listener in `Handoff.Listeners` without clearing `O_NONBLOCK`, spawns the replacement process with those descriptors and a ready pipe, and waits for the child's ready signal. If the child exits early or fails to signal ready before `ctx` expires, `Upgrade` returns an error and leaves the old process accepting and serving untouched.
3. **Stop accepting and drain (`StopAccepting` + `Drain.Run`)**: once `Upgrade` returns `nil`, the old process calls `wsSrv.StopAccepting()` (and closes its copy of the health listener) so every new connection goes exclusively to the replacement process, while already-connected WebSocket clients keep playing in their rooms until `gameserver.Drain.Run` finishes waiting for rooms or reaches `Drain.Deadline`, then exits.

```go
wsLn, ok := gameserver.Inherited("ws")
if !ok {
	wsLn, err = net.Listen("tcp", ":8443")
}
wsSrv, err := netplay.ServeWebSocketWith(wsLn, 1, auth, netplay.WebSocketOptions{
	TLS:            tlsConfig,
	AllowedOrigins: []string{"https://game.example.com"},
})

handoff := &gameserver.Handoff{
	Listeners: map[string]net.Listener{"ws": wsLn},
	Ready:     func() bool { return worldReady() },
}
if err := handoff.SignalReady(ctx); err != nil {
	return err
}

// On SIGUSR2:
if err := handoff.Upgrade(upCtx); err == nil {
	_ = wsSrv.StopAccepting()
	// Run gameserver.Drain.Run so active rooms finish before exit.
}
```

`examples/dedicatedserver` wires this full sequence to `SIGUSR2` on Unix: send `kill -USR2 <pid>` after replacing the binary on disk to hand off both the `"ws"` and `"health"` listeners, stop accepting on the old process once the replacement signals ready, and drain active rooms before exit. A failed upgrade is logged and keeps the current process serving.

#### Systemd socket activation

`gameserver.Inherited` also reads systemd socket activation (`LISTEN_PID`, `LISTEN_FDS`, and `LISTEN_FDNAMES`), verifying `LISTEN_PID == os.Getpid()` and setting `FD_CLOEXEC` on every inherited descriptor. Name the socket with `FileDescriptorName=ws` so `Inherited("ws")` claims it (for a single unnamed socket with `LISTEN_FDS=1` and empty `LISTEN_FDNAMES`, `Inherited("")` claims fd 3):

```ini
# /etc/systemd/system/gameserver.socket
[Unit]
Description=Game server WebSocket socket

[Socket]
ListenStream=0.0.0.0:8443
FileDescriptorName=ws

[Install]
WantedBy=sockets.target
```

```ini
# /etc/systemd/system/gameserver.service
[Unit]
Description=Dedicated game server
Requires=gameserver.socket
After=network.target

[Service]
ExecStart=/usr/local/bin/dedicatedserver serve -config /etc/gameserver/server.yaml
ExecReload=/bin/kill -USR2 $MAINPID
Restart=on-failure
```

#### Caveats and platform support

- **Session resume**: session secrets live in process memory, so a client of the old process cannot resume into the new one. Already-connected clients keep playing on the old process until their room ends; a client that reconnects to the new process joins as a new peer and detects the reset through the replication epoch.
- **UDP transports**: UDP sockets are never shared across processes, because two processes reading one datagram socket split incoming datagrams at random. For UDP servers (bound with `netplay.ListenUDPServer` or `netplay.NewUDPServer` on a caller-opened `net.PacketConn`), start the replacement process on a new UDP port, advertise that port through your matchmaker or `gameserver.ServerDirectory` so new rooms go there, and drain the old process on its original port.
- **Windows and WebAssembly**: descriptor-passing upgrades and systemd socket activation are Unix-only. On Windows and WebAssembly, `gameserver.Inherited` always returns `(nil, false)`, `Handoff.Upgrade` returns `gameserver.ErrUpgradeUnsupported`, and `examples/dedicatedserver` ignores upgrade signals.

## Player tokens

A dedicated server learns who a player is from a token the player's device got from the [account service](accounts.md). It loads the service's key set file once and verifies each token offline with `accounts/authtoken`, which links none of the account service's password hashing or database drivers. Wire the verifier into `netplay.Auth.Identify` so each session is bound to `claims.Subject` and one account holds at most one live session (`pkg/online/netplay` stays decoupled from `accounts/authtoken`):

```go
ks, err := authtoken.ParseKeySet(keysYAML)
v, err := authtoken.NewVerifier(ks)
auth := netplay.Auth{
	Identify: func(_ netplay.PeerID, tok []byte) (string, error) {
		claims, err := v.Verify(string(tok)) // claims.Subject is the account ID
		if err != nil {
			return "", err
		}
		return claims.Subject, nil
	},
	DuplicateLogin: netplay.ReplaceOld, // kick the old session with reason "replaced", or use netplay.RejectNew
	GracePeriod:    15 * time.Second,
}
srv, err := netplay.ListenWebSocket(":8080", 1, auth)
// Look up the player later with srv.Account(peer), srv.PeerByAccount(account), or PeerEvent.Account.
```

The token a player sends is for the game's servers, the key set's audience, and whoever runs a server can replay it until it expires; cloud save, the leaderboard and the account service refuse it, so a server cannot reach the player's saves, scores or account with it (see [Token audiences](accounts.md#token-audiences)). Never forward a player's token to another service, and never ask a player for a token for another audience or for their session.

## Seat reservations and server directories

`Rooms.Reserve` holds a named account seat until its TTL (15 seconds when zero) and counts it against the room's capacity. `Rooms.Claim` converts a live reservation into a connected member in the same locked step that checks capacity, so no other join can take the seat in between, and a claim the match handler refuses keeps the reservation. `SignReservation` and `SignedReservation.Verify` wrap a reservation in an Ed25519 signature for offline verification. `MemoryDirectory` tracks process heartbeats, removes expired servers, and chooses the least-loaded live server for a region. Postgres-backed directory and matchmaker wiring remain deployment-specific.

## Idempotent match results

`gameserver.ResultsBackend` provides the result-commit boundary for finished matches. `Commit` validates the grants, then applies record grants, wallet grants and best-score grants under one lock keyed by `MatchID`. Retrying the same result is a no-op that returns a receipt with `Applied` false, while a different payload for the same match ID, or a record grant whose `Version` is not the stored record's version (0 for a record that does not exist yet), is `ErrResultConflict` and applies nothing. A committed record grant stores the record at `Version+1`, so a second match that read the same version conflicts. An empty match ID, record key, wallet account or currency, score board or account, or a record key granted twice is `ErrResultInvalid`, refused before anything changes. Score grants stay in an outbox until `DeliverScores` hands them to a `ScoreSink`; a failed delivery leaves that grant and the ones after it queued for the next call, so a leaderboard outage is retried. `Record`, `Balance` and `BestScore` read the committed state, and `PendingScores` lists the queued score grants. The backend keeps everything in memory, so a process crash loses the outbox; a persistent adapter maps the same contract to one database transaction.

For a room match, set `ResultCommit.Epoch` and `ResultCommit.DataVersion` from the pair returned by `Room.MatchData()`. Receipts repeat those values. A retry for the same match ID must use the original epoch and version along with the original grants.

## Match mailbox and one-writer state

A `Match` owns its game state on its runner goroutine. Use `Post` for bounded FIFO work that should run before a future `Update`, and `Call` when an outside goroutine needs a result. `Post` never blocks. It returns `ErrMailboxFull` when the configured capacity is reached (`1024` by default), and `ErrMatchStopped` after shutdown. The runner drains at most 64 callbacks per tick, so a burst spreads across ticks. When the match stops, queued work is dropped and a pending `Call` returns `ErrMatchStopped`. A panic in a queued callback is handled like a panic in `Update`: `Runner.OnPanic` chooses between stopping the match and crashing, and the `Call` that queued it returns `ErrMatchStopped`. Keep callbacks short, never `Call` a match from its own goroutine (it blocks until the context ends), and route room-scoped handlers through this mailbox instead of touching match state directly. The mailbox does not make UDP or HTTP handlers safe to read game state synchronously.

## Live inspection and pprof

Mount `gameserver.NewInspector(authorize)` only on an authenticated admin listener; a nil callback refuses every request with 401, and the handler answers only `GET`. It never registers on `http.DefaultServeMux`, and a player-facing listener has no inspection endpoint unless you mount the handler there yourself. The callback owns authentication and should not hold a match lock while it runs. Each request reads its view afresh:

- `/admin/v1/runtime`: the process's JSON runtime view (`goroutines`, `heapBytes`, `heapInUse`, `numGC`, `gcPauseTotalNs`).
- `/admin/v1/matches`, `/admin/v1/rooms` and `/admin/v1/peers`, when `Inspector.Provider` is set: JSON lists of `InspectMatch` (`name`, `rate`, `ticks`, `overruns`), `InspectRoom` (`id`, `state`, `members`, `created`) and `InspectPeer` (`id`, `room`, `inbox`) from an `InspectProvider` the application implements over its own state. Return snapshots; never hold a match lock across the response.
- `/admin/v1/pprof/<name>`, when `Inspector.Pprof` is true: any profile `runtime/pprof` knows by name, such as `goroutine`, `heap` or `mutex`, and `/admin/v1/pprof/profile?seconds=N` for an N-second CPU profile (default 30, at most 300; 409 while another CPU profile runs). A profile comes in the protobuf form `go tool pprof` reads, or as text with `?debug=1`. Profiling is off by default, so a handler mounted for its JSON views serves no profiles.

For operators listed in an operators file, build the inspector with `gameserver.NewOperatorInspector(srv)` from an [`admin.Server`](admin.md) and mount it on that server with `srv.Mount`: a request without a session or an `admin` bearer token gets 401, and an operator without `server.read` (`server.pprof` for the profiles) gets 403, which the server records in its audit log.

The `Inspect` state dump of one match and a `game server inspect` subcommand remain to be added.

## Admin commands

Use `gameserver.RegisterAdminCommands` to register a dedicated server's built-in operator commands on an [`admin.Registry`](admin.md#command-registry), served over `GET /admin/v1/commands` and `POST /admin/v1/run` on the server's admin listener (`Options.Commands`, `ListenOptions.Commands`, or `admin.CommandHandler`):

| Command | Permission | Behavior |
| --- | --- | --- |
| `rooms` | `server.read` | Lists open rooms sorted by ID (`state`, `members/capacity`, `epoch`, `tick`, `private`, `name`) and, when `AdminCommands.Load` is set, the runner's load summary and per-match tick/mailbox metrics. |
| `kick <peer> [reason]` | `server.kick` | Disconnects a peer via `AdminCommands.Kick` or `AdminCommands.Transports` (`*netplay.WebSocketServer`, `*netplay.UDPServer`). |
| `broadcast <text>` | `server.broadcast` | Sends an operator message through `AdminCommands.Broadcast`. |
| `drain` | `server.drain` | Starts an ordered server drain through `AdminCommands.Drain`. |
| `tables reload` | `server.reload` | Reloads `AdminCommands.Data` (`*datatable.Set`) and prints the new snapshot version. |
| `version` | `server.read` | Prints `AdminCommands.Version` or the binary's build info and Go runtime version. |

Only commands whose corresponding field in `AdminCommands` is set are registered (`version` is always registered). Every call and refusal is authenticated by `admin.Authorizer` and written to `pkg/online/audit` (`admin.run` / `admin.denied`). `server.yaml` (`gameserver.Config`) accepts an optional `admin:` block (`admin.Config`), whose `addr` must differ from `listen.websocket.addr`, `listen.udp.addr` and `health.addr`; `examples/dedicatedserver` starts `admin.Listen` with these built-ins and `gameserver.NewOperatorInspector` whenever `admin:` is configured.

## Network load testing

`github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest` opens concurrent real WebSocket (`ws://`, `wss://`) or Noise NK encrypted UDP (`udp://`) sessions against a running server, drives the game's real wire protocol through `netplay.Transport`, samples the server's `/metrics` endpoint, and emits a deterministic YAML report.

```yaml
# loadtest.yaml
version: 1
target: ws://127.0.0.1:8443/game   # or udp://127.0.0.1:8444
clients: 16
rampUp: 500ms
duration: 2s
stepInterval: 50ms
script: arena
metricsURL: http://127.0.0.1:8081/metrics
metricsInterval: 1s
```

| Key | Default | Meaning |
| --- | --- | --- |
| `version` | required (`1`) | Schema version; unknown fields and trailing documents are refused with `*loaderr.Error`. |
| `target` | required | Server URL: `ws://`, `wss://`, or `udp://host:port` (with optional `?pubkey=<hex>`). |
| `udpPublicKey` | none | Hex-encoded 32-byte X25519 server public key for `udp://` targets (can also be supplied via `?pubkey=` or `-udp-pubkey`). |
| `clients` | required | Number of concurrent bots to launch (`>= 1`). |
| `rampUp` | `0s` | Window over which bots start evenly before holding steady for `duration` (total active window `rampUp + duration`). |
| `duration` | required | Steady-state duration after ramp-up (`> 0`). |
| `stepInterval` | `50ms` | Period between `Client.Step` ticks for each bot. |
| `script` | required | Bot script name registered by the project's `cmd/loadtest`. |
| `metricsURL` | none | Optional `http://` or `https://` `/metrics` URL scraped periodically and once at peak load before shutdown. |
| `metricsInterval` | `5s` | Scrape period for `metricsURL`. |
| `clientVersion` | none | Optional build version reported in `netplay.DialOptions.ClientVersion`. |

Implement `loadtest.Client` (`Step(ctx, tx, now) error`) in a plain Go `cmd/loadtest` package and hand your script map to `loadtest.Main`:

```go
func main() {
	loadtest.Main(map[string]func(int) loadtest.Client{
		"arena": newArenaBot,
	}, loadtest.Options{
		Token: func(i int) []byte { return fmt.Appendf(nil, "bot-%d", i) },
	})
}
```

Bots dial with real tokens through `Options.Token`, exercising `netplay.Auth.Verify`, `MaxPeers`, and per-peer guards on the live path. Scripts may call `loadtest.RecordRTT(tx, d)` for exact application-level round-trip samples and `loadtest.RecordLoss(tx, ch, n)` for protocol-level loss; otherwise `RunWith` records automatic send-to-receive latency and harvests transport `InboxStats` drops.

Run a scenario from a project root with `go tool game loadtest`:

```sh
go tool game loadtest check loadtest.yaml
go tool game loadtest run -out loadtest.report.yaml loadtest.yaml
```

The report (`loadtest.report.yaml`, `version: 1`) records configured/connected/rejected/dial-error/disconnect counts, handshake and RTT `min`/`p50`/`p95`/`p99`/`max`, per-channel packets and bytes sent/received/lost, server rejections grouped by reason, and sampled server metrics (`peers`, `rooms`, `tickDuration`, guard and inbox totals, and per-match tick histograms and overruns). Channels, rejection reasons, and matches are sorted deterministically with no wall-clock timestamps so reports diff cleanly in review.

`examples/netarena` ships a runnable bot in `cmd/loadtest` alongside `loadtest.yaml`, `loadtest-udp.yaml`, and recorded 16-client WebSocket and UDP reports under `examples/netarena/reports/`.
See [Deploying backend services](backend-deploy.md) for production store and daemon topology.
