---
title: The physics2d template
description: A slingshot game with stacks, ropes and hinges.
group: Starter Templates
order: 173
---

`physics2d` is Topple Yard, a 2D physics puzzle on a landscape stage: drag back a slingshot to launch a ball at stacks of wood, stone and glass, snap the ropes and hinges that hold them, and clear every target within a level's launches. Create a project from it with:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template physics2d mygame
```

or with NSGo's own command, `nsgo init -template github.com/nsgo-dev/nsgo-game/template/physics2d -module example.com/mygame mygame`. [Templates](templates.md) lists the others.

## What it shows

- **A rigid-body world from [`physics`](physics2d-rigid.md).** Each level is a `physics.RigidWorld` of boxes, wedges and balls on a static ground, stepped by a fixed-step `gameloop.Loop` with the world's substeps, which idles while the stage rests and no input comes, so a phone's screen may sleep. The projectile is a `NewRigidCircle` launched with `ApplyImpulse` and swept as a `Bullet` in flight, so a full-power shot stops at a thin block rather than passing through it.
- **Breaking by impact and by force.** A block breaks when a contact begins faster than its material's break speed, read from `ContactEvent.ApproachSpeed`; a distance joint (a rope) or a revolute joint (a hinge) snaps when its reaction force passes its `BreakForce`, read from `JointBreakEvents`. A target is cleared by breaking it or knocking it off the stage.
- **A trajectory preview.** The dotted arc from the pouch steps the launch with the world's own gravity and substeps, so it lies on the path the ball takes until it hits something.
- **Data as versioned YAML.** `physics.yaml` holds the stage, the slingshot, the projectile and four materials with their density, friction, restitution, break speed and points; `levels.yaml` holds twelve levels in two packs, each with its launches, its star counts, its bodies and its joints. Both refuse unknown fields and stay in the canonical form their encoders write.
- **Stars and progress.** A level is won when every target is cleared and lost when its launches are spent and the stage has come to rest with a target standing. Stars count the launches a win took; the best stars of each level are kept with [`save.Store`](save.md), and each win unlocks the next level.
- **Effects.** Broken pieces and snapped joints burst into fading shards, and the result card counts the score up and pops its stars in with `tween`.
- **Every input.** A finger or the mouse drags the pouch back and lets go to launch; the keyboard and game controllers aim a degree or a percent at a time, repeating while held, and launch through actions bound in [`game.yaml`](project.md). The level select, the counters and the result are native NSGo controls over a stage drawn on a `core.Canvas` with no image files, in English and Simplified Chinese. The root scope requests landscape orientation on phones.

| | Keyboard | Controller | Touch and mouse |
| --- | --- | --- | --- |
| Aim higher or lower | Up, Down, W, S | D-pad, left stick | Drag the pouch down or up |
| Less or more power | Left, Right, A, D | D-pad, left stick | Drag the pouch nearer or further |
| Launch | Enter, Space | South | Let go of the pouch |
| Restart | R | North | Restart |
| Back to the level select | Escape | East | Levels |

## How it is organised

| File | What it holds |
| --- | --- |
| `physics.yaml`, `tuning.go` | The stage, slingshot, projectile and materials, and their checks. |
| `levels.yaml`, `levels.go` | The packs and levels, and their checks. |
| `sim.go` | `Sim`, a level being played: its world, the launches, what breaks, when the stage rests, the result and the preview. |
| `game.go` | The fixed-step loop, aiming by drag, keys and controller, moving between screens, and the effects. |
| `draw.go`, `ui.go` | The stage drawn on the canvas, and the level select, counters, buttons and result. |
| `progress.go`, `notice.go`, `strings/` | The saved stars, the game's text and the notices for saves it cannot read or write. |
| `game_test.go` | Wins and losses by touch, the mouse, a controller and the keyboard, a rope snapped on the way to a win, and stars kept across a relaunch. |
| `sim_test.go` | Every level settling untouched, every winning shot coming to rest, a replay stepping to the same checksum twice, a joint snapping, a loss, a full-power shot that does not tunnel, and the preview following the flight. |
| `playtest.yaml`, `playtest_test.go` | The `puzzle-solver` bot, which checks that every level can be won within its launches and its three-star launches, and that the stage rests within the settle steps after every shot. |
| `data_test.go`, `project_test.go` | The data files and their refusals, and the project file. |

## Where to change it

- **Levels.** Add or edit levels in `levels.yaml`; the template's README describes each field. `TestLevelsSettleUntouched` fails when a level breaks or does not rest before the first launch, and `TestPlaytest` when the bot's aims cannot win it within its launches and `stars.three`.
- **Physics.** Edit `physics.yaml`: gravity and substeps, the launch speed and stretch of the slingshot, and each material's break speed and points. A new material needs a color in `materialColors` in `draw.go`.
- **Feel.** `ballLinearDamping` and `ballAngularDamping` in `sim.go` set how soon a rolling ball stops, and `calmSpeed` and `calmTime` when the stage counts as at rest.
- **Look.** `draw.go` sets the colors and how each body, joint, the slingshot and the bursts are drawn.

## Saving progress

Topple Yard saves the best stars earned on each level. If the stored progress came from a newer game version or cannot be recovered, the game keeps the existing save and lets you play for the current session, with a notice on the level select and while playing. If a write fails, your stars remain available while the game is open; free up space if storage is full, then choose **Retry save**. **Save details** shows the slot error, game version and build and lets you copy them for support.
