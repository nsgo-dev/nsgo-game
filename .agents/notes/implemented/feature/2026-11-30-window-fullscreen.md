# Agent Note: Optional project startup fullscreen policy

Status: implemented

## Problem

Steam Deck builds commonly target a 1280×800 fullscreen window, but `game.yaml` had no project-level field for expressing that startup policy. Games had to duplicate the choice in platform-specific startup code, while projects that prefer a platform or player-selected window mode had no way to leave the choice explicit.

## Decision

`project.Window` stores an optional `Fullscreen` boolean under `window.fullscreen`. An omitted field preserves the platform's existing default (windowed on desktop, fullscreen on a Steam Deck). `File.Fullscreen()` is nil-safe and reports whether the project explicitly requests fullscreen. For runtime Steam Deck detection (`steamworks.Client.RunningOnSteamDeck()`), `pkg/project` exposes `SteamDeckWidth` (`1280`), `SteamDeckHeight` (`800`), `File.WindowSizeFor(steamDeck)`, `File.WindowConstraintsFor(steamDeck)` (clearing `NoResize` and relaxing min/max bounds that conflict with `1280×800`), `File.FullscreenFor(steamDeck)` (honoring explicit `window.fullscreen` and defaulting to `steamDeck` when omitted), and `File.ApplyWindow(cx, steamDeck)` (applying relaxed constraints, `1280×800` size, and `cx.SetFullScreen(true)` on `cx` without importing `pkg/online`). `File.Clone()` deep-copies the pointer, and parsing, encoding, cloning, and `nsgotest.WindowRequests` tests cover both the field and the Steam Deck startup defaults.

## Alternatives considered

Making the field a plain boolean would make omitted configuration indistinguishable from an explicit windowed request and would overwrite platform defaults. Applying fullscreen directly inside `pkg/project` would couple configuration loading to a particular desktop runtime and make headless or non-desktop targets harder to configure. Both were rejected in favor of an optional policy and a runtime helper.

## Consequences

Projects can express an explicit fullscreen startup policy in `game.yaml`, while omitting `window.fullscreen` keeps desktop builds windowed and lets `ApplyWindow(cx, client.RunningOnSteamDeck())` (or `WindowSizeFor` / `FullscreenFor` with `screen.Video`) default to `1280×800` fullscreen on a Steam Deck. `pkg/project` remains free of `pkg/online` imports, and player settings loaded after launch can still override the startup default. Nil receivers report `false` off Deck and `1280×800` fullscreen on Deck.

## Verification

`go tool nsgo test ./pkg/project ./pkg/online/steamworks`, `git diff --check`, `go run ./tools/changelog check`, and `bun run verify-notes` cover the configuration round trip, `nsgotest.WindowRequests` assertions, and repository metadata.
