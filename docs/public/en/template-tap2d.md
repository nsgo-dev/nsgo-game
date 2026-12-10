---
title: Tap2D template
description: A one-touch endless game for phones and the web.
group: Starter Templates
order: 167
---

Tap2D is a portrait-first one-touch endless game for phones, web portals and mini-game shells. The player taps to move through lanes while obstacles move toward the player. Every placement triggers tactile feedback through `input.Haptics`, a localized game-over screen offers instant retry and an optional `liveops.Ads` rewarded continue and frequency-capped interstitial hook, and the best score persists through `save.Store`.

## What it demonstrates

- The full-screen arena takes touch and mouse presses without double-firing, and `input.Actions` binds the same tap to Space, Enter and a gamepad south button.
- `input.Haptics` plays a light impact on every tap, an error haptic on game over and a success haptic after a rewarded continue.
- `gameloop.Loop` advances deterministic run rules at a fixed rate.
- `resources/data/difficulty.yaml` keeps speed, score ramp, obstacle spacing and width in strict versioned YAML (unknown fields, non-finite numbers and trailing documents are refused).
- A localized game-over screen (`strings/`) offers instant retry and a continue hook backed by `liveops.Ads` when an ad host is attached (and a safe no-op otherwise), granting a continue only on `liveops.AdRewarded` and enforcing interstitial frequency caps on retry.
- `save.Store` persists the best score between sessions.
- Headless `nsgotest` playthroughs cover touch, mouse and Space to game over and retry, haptics, ad continue and frequency-capped interstitial hooks, difficulty validation, obstacle motion and canvas output.

## Saving the best score

Tap2D preserves the stored score if the save came from a newer version or cannot be recovered. New scores are tracked for the current session. Update the game to open a newer save.

If a write fails, choose **Retry save** to write the current best score. Free up space first if the notice says storage is full. **Save details** lets you copy the slot error, game version and build for support. The English and Chinese notices live in `strings/`.

Run it from `template/tap2d/template` with `go tool nsgo dev`, or run `go tool nsgo test ./...`. Replace the procedural rectangles in `game.go` with the game's art and pass a `liveops.AdHost` (such as a web portal or mini-game ad host) into `tapOptions` to enable rewarded continues and frequency-capped retry interstitials.

## Performance and CI budgets

Tap2D keeps its gameplay asset group small and uses procedural rectangles, so retry does not reload a scene or download another asset. Run the fixed-step benchmark from the template module with `go tool nsgo test -run '^$' -bench '^BenchmarkRunStep$' ./...`. The headless regression `TestRetryIsPlayableOnTheNextFixedFrame` advances one 60 Hz step after game over and verifies that a new tap reaches score one immediately.

Nightly CI enforces both the release WebAssembly size budget ([`tools/benchmarks/tap2d-web-budget.json`](../../../tools/benchmarks/tap2d-web-budget.json)) via `go tool game size` and the slow-4G web time-to-first-frame and first-playable budget ([`tools/benchmarks/tap2d-startup-budget.json`](../../../tools/benchmarks/tap2d-startup-budget.json)) via `tools/startupcheck`. See [Package Size Budgets](package-size-budgets.md) for the exact jobs and commands.
