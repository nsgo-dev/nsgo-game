# Agent Note: Reference-counted asset handles over a Manager-level cache

Status: implemented

## Problem

`Manager.LoadAtlas`, `LoadSound`, `LoadBytes` and `LoadCustom` hand back a value and forget it, so two systems that load the same file get two copies and neither can tell when the file may be closed. Issue #1630 asks for one copy of an asset however many users it has, released by reference count, as the foundation for groups that share assets and for a YAML groups file.

## Decision

`pkg/assets/handle.go` adds a cache on `Manager` (`assetCache`) of `cacheEntry` values, each counting the handles that hold it. `Manager.AcquireAtlas`, `AcquireSound`, `AcquireBytes` and the generic `AcquireCustom[T]` return a `*Handle[T]` with `Value`, `Done`, `Err` and `Release`:

- An entry is shared by `cacheKey{kind, id, typ}`: the resolved (locale-overridden) URI, plus for atlases the image source (URI, `Scales`, `Variants`, `Version` and `Size`, since the atlas keeps the source it was loaded with) and the atlas scale in effect, and for custom assets the Go type `T`. Sources with inline image or sound data have no stable identity and get an unshared entry.
- Every acquire of a key while its entry is live increments the count; the load runs once. Each handle's `done` callback runs on the engine goroutine after the acquire returns (queued on the load, or posted when the entry is already finished) and never after that handle's `Release`.
- The last `Release` removes the entry, cancels its load context (`loadAtlas`, `loadBytes` and `loadCustom` now take a context; the public `Load*` pass `m.ctx`), and closes a loaded value: `Sound.Close` for sounds, the caller's `release` for custom assets. A result arriving after that is closed instead of stored.
- A failed entry leaves the shared index at once, so the next acquire loads again; the failed handles keep their error.
- Manager disposal closes every live entry; acquiring from a disposed Manager returns a handle whose `Err` is `ErrManagerDisposed`.

Entries live only on the engine goroutine, like groups, so the cache has no lock; `Done` and `Err` are `core.Signal`s for reactive reads.

## Not yet built on this

Groups built in code still keep their own maps and load an asset listed in two groups twice; the public `Load*` still return owned copies; `Manager` stats per shared asset are not implemented. Groups registered from `assets/groups.yaml` hold their files through this cache and load by label ([asset groups manifest loading](../feature/2026-12-21-asset-groups-manifest-loading-4169.md)).

## Alternatives considered

- Making `LoadAtlas`, `LoadSound` and `LoadCustom` thin wrappers over the cache, as the issue suggests. Their callers own the value they get (a sound they may `Close`, a custom value whose `closeFn` runs only on disposal), so sharing it behind them would let one caller close another's sound. They stay as owned loads; handles are the shared path.
- One generic `Acquire` function parameterized by the value type and dispatching on it, as the issue sketches. An atlas needs its image source and a custom asset its parser, neither of which a URI carries, so per-kind methods keep each signature honest; only custom assets, whose value type is the caller's, use a generic function.
- Keying custom assets by URI alone. Two systems parsing one file into different types would get each other's value, so the key includes `T`; two parsers into the same type share the first one's result, which the documentation states.

## Consequences

Systems that use the same file can now share one decoded copy and release it safely in any order. The cost is a second loading path beside groups until groups move onto the cache, and a cache entry allocates two signals per live asset. Tests in `pkg/assets/handle_test.go` cover sharing, release order, release before completion with both a cancellable and a context-ignoring reader, failure and retry, keying by type, and disposal.
