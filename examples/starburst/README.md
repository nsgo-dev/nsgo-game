# Starburst

**Starburst** is a crisp, high-energy top-down twin-stick / auto-aim arena shooter built with NSGo and the 2D Game SDK (`game`, `sprite`, `particles`, `physics`, `tilemap`, `screen`, `input`, `random`).

It demonstrates high-throughput 2D rendering (**1,000+ active moving sprites, bullets, orbs, and particles through a single `sprite.Batch`**), deterministic seeded simulation, procedural pixel-art assets with zero external files, camera shake and screen flashes, and a native NSGo HUD.

## Features

- **Zero external assets**: Builds a premultiplied procedural pixel-art RGBA atlas (`ship`, `drone`, `swarm`, `bullet`, `orb`, `spark`, `ring`) in memory at startup.
- **Single-batch 1000+ sprite pipeline**: Preallocated object pools (`enemies`, `bullets`, `orbs`), a zero-allocation intrusive spatial hash grid for `physics.TestCircleCircle` collisions, and three deterministic `particles.Emitter` instances (thruster trails, hit sparks, and explosions) rendered through one reusable `sprite.Batch`.
- **1000-Sprite Stress Mode**: Toggle **STRESS 1000** from the HUD (or press `T`) to spawn and maintain 1,000+ active moving swarmers, drones, plasma bolts, XP orbs, and particle bursts on the fixed 60 Hz `gameloop.Loop`.
- **Camera & Visual Effects**: `tilemap.Camera` smooth follow with world bounds clamping, `postfx.Over` wrapping the arena canvas (HUD excluded) with `ShakeEffect` and `FlashEffect` animated on the platform's frame clock, expanding Nova shockwave rings, and a letterboxed 480×270 `screen.Viewport`.
- **Quality presets (`quality`)**: Starts Android phones on Low at half canvas resolution with a quarter of the particles and without parallax, floor grid or screen flashes. Auto reduces canvas resolution before dropping a preset. The HUD stores the player's choice of Auto, Low, Medium or High. `BenchmarkArenaPresets` measures the simulation and draw recording at each level.
- **Cross-Platform Input & Gamepad Readiness**:
  - **Keyboard**: `WASD` or Arrow keys to move, `Space` for Nova pulse, `T` for Stress 1000, `P` to Pause/Resume, `R` to Restart.
  - **Mouse**: Aim at cursor, Left-Click to fire (auto-aims nearest enemy when cursor is idle), Right-Click for Nova pulse.
  - **Touch (`input.TouchControls`)**: On-screen controls loaded from `controls.touch.yaml`: a floating left-half move stick (`move_x` / `move_y`), a floating right-half aim-and-fire stick (`aim_x` / `aim_y`, holding fire past its dead zone and returning to nearest-enemy auto-aim when released), and a round **NOVA** button above the aim stick. Shown automatically on touch devices (or on first touch) and hidden on keyboard input.
  - **Gamepad readiness**: Hardware gamepad bindings await [`nsgo#1049`](https://github.com/nsgo-dev/nsgo/issues/1049). `Arena.Control` (`ControlInput`) already accepts normalized `MoveX`/`MoveY`, `AimStickX`/`AimStickY`, `Fire`, and `Nova` per fixed step so gamepad sticks and triggers drop straight in with zero simulation changes.

## Leaderboard

`leaderboards.yaml` declares a `high-score` board for the [`leaderboard`](../../docs/public/en/leaderboard.md) package. The game signs the player in at launch, submits the score when a run ends (stress mode excluded), and shows a **LEADERBOARD** button on the game-over screen that opens Game Center's board. A player who skipped the launch sign-in gets a **SIGN IN** button there instead, which signs in and submits that run. To ship it, register `dev.nsgo.game.examples.starburst.high_score` in App Store Connect; for Android, create the board in the Play Console and add its generated ID as `playGames`. Platforms without a game service show no leaderboard UI.

## Run, Test, and Benchmark

These browser captures show the same Low preset at [full canvas resolution](testdata/screenshots/quality-low-full-resolution.png) and [half canvas resolution](testdata/screenshots/quality-low-half-resolution.png). Reproduce the screenshots at a 640 × 360 point viewport with `go tool nsgo test -target web -run '^TestLowCanvasResolutionScreenshots$' ./...`.

Before/after captures of the `postfx.Over` canvas chain (`ShakeEffect` + `FlashEffect` on Nova) are in [`docs/screenshots/postfx-over-starburst/`](../../docs/screenshots/postfx-over-starburst/CREDITS.md) ([before](../../docs/screenshots/postfx-over-starburst/before.png), [after](../../docs/screenshots/postfx-over-starburst/after.png)), reproducible with `UPDATE_POSTFX_SCREENSHOTS=1 go tool nsgo test . -- -run '^TestArenaPostFXOverScreenshots$'`.

From `examples/starburst/`:

```sh
# Launch interactively
go tool nsgo dev

# Run headless tests
go tool nsgo test ./...

# Run the 1000-sprite benchmark
go tool nsgo test -bench BenchmarkArena1000Sprites ./...

# Cross-compile check across desktop, Android, iOS, and Web
go tool nsgo check -target macos,windows,linux,android,web,ios
```
