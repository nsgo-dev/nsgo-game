# Agent Note: Per-key FlushKey and shared read-your-writes SaveQueue for gameserver Autosave

Status: implemented

## Problem

`gameserver.Autosave` previously embedded its own private write queue tied to one `Match`: `Flush(ctx)` could not be called from inside `Match.Update` without deadlocking on the match goroutine, and there was no read-your-writes layer across matches or offline writers. In multi-room MMO-style servers, removing a character on logout or room transfer happens inside `Match.Update`, and another match or offline writer (such as mail delivery) must immediately observe the latest pending snapshot and serialize writes per key without racing or reordering.

## Decision

Extract the write-behind queue from `Autosave` into an exported, store-wrapping `gameserver.SaveQueue` (`NewSaveQueue(store)`) in `pkg/online/gameserver/autosave.go`, and add `Autosave.FlushKey(key)` and `Autosave.Load(ctx, key)`.

### Shared `SaveQueue` contract

- `SaveQueue` wraps a backing `Store` and implements `Store` (`Read` delegates to `Load`, `Write` enqueues and waits for completion or `ctx.Done()`), so multiple `Match`es can assign the same `*SaveQueue` to `Autosave.Store` while offline writers use `Load`, `Enqueue`, `Write`, `FlushKey`, and `Flush` directly.
- `Enqueue(key, data)` clones `data`, coalesces over any unwritten pending entry for `key`, spawns the on-demand background writer goroutine if idle (which exits when the queue empties, requiring no `Close`), and returns a buffered-1 `<-chan error` that resolves once that write or a superseding write for `key` completes.
- `Load(ctx, key)` and `Read(ctx, key)` return a clone of `pending[key]` if queued, otherwise a clone of `inFlight[key]` while `Store.Write` is running, and fall back to `Store.Read(ctx, key)` only when no write is pending or in flight. This guarantees linearizable read-your-writes with no gap between dequeue and `Store.Write` completion.
- A single on-demand writer goroutine drains queued keys in order, ensuring writes for any key are never concurrent or reordered. Per-key completion hooks run before `inFlight[key]` is cleared and before waiters wake, maintaining strict lock ordering (`Autosave.snapMu -> Autosave.mu -> SaveQueue.mu`) while guaranteeing `Autosave` retry state is visible as soon as `Flush` returns.

### `Autosave.FlushKey` and `Autosave.Load`

- When `Autosave.Store` is a `*SaveQueue`, `Autosave` enqueues directly into that shared queue under `SaveQueue.mu` instead of buffering in a private layer, so a key flushed in one match is immediately visible to `Load` in every other match and offline writer on the very next instruction. Standalone `Autosave` instances backed by a plain `Store` lazily create an internal `*SaveQueue`.
- `Autosave.FlushKey(key)` acquires `snapMu`, clears `key`'s dirty mark, calls `Snapshot(key)` synchronously on the calling goroutine (safe inside `Match.Update` right before removing the character from local match state), enqueues the cloned bytes without blocking on I/O, and returns a buffered-1 `<-chan error`. Failed `FlushKey` snapshots or writes report on the returned channel and `OnError` without re-marking `key` dirty, preventing ghost retries for characters already removed from the match.
- Each `Autosave` tracks the highest queue sequence it enqueued per key (`tracked`) so `Autosave.Flush(ctx)` waits for all writes belonging to that `Autosave` (including `FlushKey` writes) without blocking a clean match on unrelated writes queued by another match on the same `SaveQueue`.

Related: [Write-behind autosave for persistent server worlds](2026-12-01-gameserver-write-behind-autosave.md) established `Autosave`, `Store`, and `FileStore`.

## Alternatives considered

- **Add `Load` and per-key flush directly to `Autosave` without a shared `SaveQueue`**: keeps the type count smaller, but still binds one `Autosave` (and its `Snapshot` callback) to one `Match`, leaving separate matches and offline writers with separate queues that can write the same key concurrently or out of order.
- **Let `Autosave` keep its own private queue and call `SaveQueue.Write` from `Autosave.runWriter`**: avoids refactoring `Autosave`'s writer loop, but introduces a two-layer buffering gap where a snapshot queued in `Autosave` is invisible to `SaveQueue.Load` in another match until `Autosave`'s background goroutine runs.
- **Re-mark `key` dirty on `FlushKey` failure**: matches periodic autosave retry behavior, but breaks logout and room-transfer flows where `Match.Update` removes the character from local state right after `FlushKey`, causing infinite failing `Snapshot` retries on the departed key.

## Consequences

- **Benefits**: `Match.Update` can flush a single key synchronously before removing state without deadlocking or stalling the tick on I/O; other matches and offline writers immediately observe pending and in-flight writes via `Load`/`Read`; per-key writes across matches and offline writers are strictly serialized and ordered; standalone `Autosave` behavior and all existing tests remain intact.
- **Costs**: callers must invoke `Autosave.FlushKey` on the match goroutine (or after the match stops) unless `Snapshot` is concurrency-safe with `Update`; `SaveQueue` uses one on-demand writer goroutine per queue, so a slow `Store.Write` on one key delays other keys queued behind it on the same `SaveQueue`.
