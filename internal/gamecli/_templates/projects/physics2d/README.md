# Topple Yard

A 2D physics puzzle built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game), made from the `physics2d` template.

Pull back the slingshot and let go to launch a ball at stacks of wood, stone and glass. A block struck faster than its material can take breaks; a rope or hinge pulled harder than its break force snaps. Clear every target, by breaking it or knocking it off the stage, to win the level; spend the level's launches with a target still standing and it is lost once the stage comes to rest. A win in few launches earns three stars, a few more two, and any other win one; each win unlocks the next level, and the level select keeps the best stars of each.

It demonstrates:

- A `physics.RigidWorld` stepped at a fixed rate with substeps: boxes, wedges and balls from `NewRigidBox`, `NewRigidBody` and `NewRigidCircle`, a projectile launched with `ApplyImpulse` and swept as a `Bullet` so a full-power shot never passes through a thin block, and distance and revolute joints with a `BreakForce`.
- Breaking by impact through `ContactEvent.ApproachSpeed` against each material's break speed, and snapped joints through `JointBreakEvents`.
- A dotted trajectory preview computed with the world's own gravity and substeps.
- The world's materials and tuning in `physics.yaml` and twelve levels in two packs in `levels.yaml`, both read strictly (unknown fields refused) and kept in the canonical form their encoders write.
- A fixed-step `gameloop.Loop` that reads `input.Actions`, bound from the input map in `game.yaml`, with `tween` effects for the score and the stars. It runs `OnDemand` and idles while the stage rests and no input comes, so a phone's screen may sleep.
- Progress saved with `save.Store` in the app's storage on every platform.
- Native NSGo controls (`core.Text` and `base.Button`) for the level select, the counters, the buttons and the result, over a stage drawn on a `core.Canvas` with no image files.
- Headless tests that play levels through `nsgotest` to a win and to a loss with touch, the mouse, a game controller and the keyboard, a replay that steps to the same world checksum twice, and a playtest bot that checks every level can be won within its launches.

## Controls

| | Keyboard | Game controller | Touch and mouse |
| --- | --- | --- | --- |
| Aim higher or lower | Up and Down, or W and S | D-pad or left stick up and down | Drag the pouch back and down or up |
| Less or more power | Left and Right, or A and D | D-pad or left stick left and right | Drag the pouch nearer or further |
| Launch | Enter or Space | South | Let go of the pouch |
| Restart | R | North | Restart |
| Confirm (play the highlighted level, next level, retry) | Enter or Space | South | The level's button, Next, Retry |
| Back to the level select | Escape | East | Levels |

Holding an aim key or the stick turns the aim once and then repeatedly. A drag shorter than a fifth of the slingshot's stretch lets go of the pouch without launching. The keyboard and game controller bindings are the input map in `game.yaml`; edit them there.

The game's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

## Saving progress

Topple Yard saves the best stars earned on each level. If the stored progress came from a newer game version or cannot be recovered, the game keeps the existing save and lets you play for the current session. The notice stays visible on the level select and while playing. Update the game to open a newer save.

If a write fails, your stars remain available while the game is open. Free up space if storage is full, then choose **Retry save** to write your current progress. **Save details** shows the slot error, game version and build and lets you copy them for support. The English and Chinese text lives in `strings/`.

## Running and testing

Run with hot reload on your desktop (macOS, Windows or Linux):

```sh
go tool nsgo dev
```

Run on other targets:

```sh
go tool nsgo dev -target web
go tool nsgo dev -target ios_simulator
go tool nsgo dev -target android
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the tests, which play levels to a win and a loss, and the playtest bot, which checks that every level can be won within its launches and in its three-star launches, and that the stage comes to rest after every shot:

```sh
go tool nsgo test ./...
go tool game playtest
```

Vet and check across platforms:

```sh
go tool nsgo check -target macos,windows,linux,android,web
go tool nsgo check -target ios,ios_simulator   # on macOS with Xcode
```

Build release artifacts into `dist/` (`go tool game release` sets `GOFLAGS=-tags=release` automatically to strip debug code):

```sh
GOFLAGS=-tags=release go tool nsgo build -target macos_arm64,windows_x64,linux_x64,web
GOFLAGS=-tags=release go tool nsgo build -target ios,android_arm64
```

## Tuning the physics

`physics.yaml` holds the stage and its physics, in world units of a 1600×900 stage that the view scales to fit:

- `world`: the stage's size, the ground's height, the gravity, the step rate and substeps, and `settleSteps`, the most steps a shot may take before the next launch is allowed anyway.
- `slingshot`: where the pouch rests, how far it stretches (`maxPull`), the speed of a full-power launch and how near the pouch a drag must start.
- `projectile`: the ball's radius, density, friction and restitution.
- `materials`: each material's density, friction, restitution, the impact speed that breaks it (`breakSpeed`, 0 for never) and the points it scores. The shipped levels make their targets of the material named `target`.

## Adding a level

Each level in `levels.yaml` has an `id`, which the save file keys its stars by, so keep it when renaming or moving the level; a `name`; the `pack` it belongs to, one of `packs`; the `launches` allowed; `stars`, the most launches that earn three (`three`) and two (`two`) stars; its `bodies`; and its `joints`, if any.

A body has a `shape`, `box`, `wedge` (a triangle pointing up) or `ball`; `at`, its center as `[x, y]`; `size`, `[width, height]` (a ball's both its diameter); an optional `angle` in degrees; its `material`; `target: true` for a target, which must be a ball; `fixed: true` for a body that never moves, such as a hook to hang a rope from; and an `id` when a joint names it.

A joint has a `kind`, `distance` (a rope that keeps its two anchors apart) or `revolute` (a hinge); `a` and `b`, the bodies it ties; `at`, the anchor on `a` or the hinge's pivot; `to`, a rope's anchor on `b`; and `breakForce`, the force that snaps it (0 for never). Set a break force well above what the joint holds at rest, which `TestLevelsSettleUntouched` checks by settling every level and failing if anything breaks.

The levels are played in the order the file lists them, each pack's together. `TestPlaytest` fails until every level can be won within its launches, and within `stars.three`, by the bot's aims (`botAims` in `playtest_test.go`); `TestDataFilesAreCanonical` prints the canonical form of a file that is not in it.

## Layout

- `game.yaml`: the project file, with the game's name, id and version, its window, the input map and the export presets.
- `physics.yaml`, `tuning.go`: the stage, the slingshot, the projectile and the materials, with `ParseTuning`, `EncodeTuning` and their checks.
- `levels.yaml`, `levels.go`: the levels, with `ParseLevels`, `EncodeLevels` and the checks a level must pass.
- `sim.go`: the rules. `Sim` is a level being played: its world, the launches, what breaks and when the stage is at rest.
- `game.go`: the game: the loop, the input, aiming, moving between the level select and a level, and the effects.
- `draw.go`: how the stage is laid out and drawn on the Canvas.
- `ui.go`: the native views: the level select, the counters and buttons, and the result.
- `progress.go`: the saved stars and which levels are unlocked.
- `notice.go`, `strings/`: the game's English and Chinese text, and player guidance and support details for save failures.
- `project.go`, `main.go`: the parsed `game.yaml` and the entry point.
- `playtest.yaml`, `playtest_test.go`: the `puzzle-solver` playtest configuration and `TestPlaytest` adapter driven by `go tool game playtest`.
- `store/`: the store capture plan and the cover it captures, which `gallery_test.go` checks with `-tags gallery`.
- `*_test.go`: the tests. `game_test.go` plays the game through `nsgotest`; `sim_test.go` checks settling, determinism, joints and tunneling; `data_test.go` checks the data files.
- `nsgo.yaml`: NSGo app metadata and dev settings; its name, id, version and build output and targets follow `game.yaml`.

## Git setup

Each clone enables the object-by-object scene merge driver once (`.gitattributes` names it, while Git keeps driver config local to `.git/config`):

```sh
go tool game merge -setup
```
