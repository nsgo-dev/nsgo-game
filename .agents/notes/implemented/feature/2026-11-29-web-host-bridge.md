# Agent Note: Web host bridge contract

Status: implemented

## Problem

Embedding pages had no shared event names for pausing and muting a game or observing its loading and gameplay lifecycle, so each portal integration invented its own, and a host's loading bar stopped at the end of the module download while the first asset group was still loading.

## Decision

`pkg/hostbridge` owns the contract between a game and the page that embeds it.

Host to game:

- `pause` holds `gameloop.Loop.HoldPause()`. Holds compose with `Loop.SetPaused` (and direct `Loop.Paused` writes before the first hold), so a game paused before or during a host pause stays paused after `resume`, unpausing during a host pause waits until `resume`, and disposing the bridge's scope releases active host holds. See [Separate pause holds from game pause state in gameloop and hostbridge](../../implemented/bug-fix/2026-12-21-hostbridge-pause-hold.md).
- `mute` holds exactly one `sound.Mixer.Suspend` until `unmute`, so repeated mutes and a second unmute are harmless and a game-side suspension such as a cutscene keeps its own hold.

Game to host, delivered in the order made:

- `WatchGroup(*assets.Group)` posts `loadingProgress {loaded, total}` with the group's starting counts and every change, then `loaded` once the group finishes.
- `GameplayStarted()` and `GameplayStopped()` post `gameplayStart` and `gameplayStop`; templates call them around play.

`examples/caverun` wires the bridge to its loop, mixer, first asset group, and the play, pause, resume, win and lose transitions.

The JavaScript host module that forwards these to a portal SDK is an example in `docs/en/shipping.md` and `docs/zh/shipping.md`, not a shipped file. The loader's `web.host` module exports `createHost(player)`, sends host events through `player.hostEvent(name, payload)`, answers the app's calls through the returned host's `call(name, args)`, and receives the game's posts in its `post(name, data)`. The loader requires `call` on the returned host even when the game makes no calls.

Every listener registration and post is a no-op without an embedding host, so native targets and tests run the same code unchanged.

## Alternatives considered

- Having each template register ad-hoc host events would fragment portal integrations. Calling platform JavaScript directly would bypass NSGo's host abstraction and fail on non-web targets.
- The issue allowed `game.Host` in the root package. Keeping the contract in `pkg/hostbridge` instead leaves the root package free of `assets` and `sound` imports for this concern and makes the contract opt-in for a game.

## Consequences

Games expose one host contract to any portal or embedding page instead of inventing event names. The cost is that each game must call `WatchGroup` with its first group and call the gameplay methods at its own phase boundaries; the bridge follows one group for loading, so later groups need `LoadingProgress` posts if a host should hear them. Pausing through the bridge changes only the loop, not a game's own pause menu or music, which a host pairs with `mute` as needed.
