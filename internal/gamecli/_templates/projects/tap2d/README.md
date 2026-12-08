# Tap2D Template

Tap2D is a portrait one-touch endless game for phones, browsers and mini-game shells. Tap the arena to move the player to the next lane and keep clear of the moving obstacles. The run has no loading screen between attempts, and the best score is stored with `save.Store`.

## Controls

- Tap or click anywhere in the arena.
- Press Space or Enter.
- Press the south face button on a gamepad.
- Press Escape, P, or Start to pause; press O, Back, or the Settings button to open Settings.
- After a run ends, tap, press Space, Enter or the south button, or select Retry to start the next one.

## Saving the best score

Tap2D preserves the stored score if the save came from a newer version or cannot be recovered. New scores are tracked for the current session. Update the game to open a newer save.

If a write fails, choose **Retry save** to write the current best score. Free up space first if the notice says storage is full. **Save details** lets you copy the slot error, game version and build for support.

## Files

- `resources/data/difficulty.yaml` is versioned, strict YAML for the starting speed, score ramp, obstacle gap and obstacle width, loaded asynchronously at startup through `assets.Manager` and `assets.LoadingScreen`.
- `difficulty.go` loads and validates that data with unknown fields, non-finite numbers and trailing documents refused.
- `run.go` contains deterministic, clock-driven run rules (including one-shot continue danger clearing) that can be tested without a window.
- `game.go` binds the run to a fixed-step `gameloop.Loop`, a full-screen touch and mouse arena, `input.Actions`, `input.Haptics`, a localized game-over screen with retry and optional `liveops.Ads` rewarded continue and frequency-capped interstitial hooks, a native score HUD and `save.Store`.
- `notice.go` and `strings/` show English or Chinese game-over copy, save guidance and copyable details.
- `game_test.go` tests touch, mouse and Space playthroughs to game over and retry, haptics, rewarded continue and capped interstitial ad hooks, difficulty validation, obstacle motion and canvas output.

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the headless tests with `go tool nsgo test ./...`, or launch the template with `go tool nsgo dev`. Replace the procedural rectangles in `game.go` with the game's art and pass a `liveops.AdHost` (such as a web portal or mini-game ad host) into `tapOptions` to enable the rewarded Continue button and frequency-capped retry interstitials.

## Performance and retry budget

The fixed-step loop is benchmarked without a renderer:

```sh
go tool nsgo test -run '^$' -bench '^BenchmarkRunStep$' ./...
```

The benchmark resets the run at game over, so it includes the same in-memory retry path used by a player. `TestRetryIsPlayableOnTheNextFixedFrame` advances exactly one 60 Hz step after a game-over tap and verifies that the next tap is playable without a loading screen. Keep the web build small by retaining the procedural art and the single gameplay asset group. Compare the release WebAssembly artifact's size before and after adding a dependency; the repository enforces the release `.wasm` size and slow-4G startup budgets in CI (`benchmarks/tap2d-web-budget.json` and `benchmarks/tap2d-startup-budget.json`).
