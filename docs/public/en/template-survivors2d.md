---
title: The survivors2d template
description: A horde survival game with automatic weapons and upgrades.
group: Starter Templates
order: 171
---

`survivors2d` is one ten-minute stage of a survivors-like. The hero only walks; three weapons fire on their own: bolts from the Moon Wand at the nearest enemy, the Ember Ring's pulsing aura and the Spirit Blades' orbit. A horde that grows by the minute closes in from just off the screen, with elites at set times and the Slime King at ten minutes. Enemies drop experience gems; each level offers three upgrades to choose from, a new weapon or passive or the next of its five ranks, and an elite drops a chest that takes one without asking. With the wand at its last rank and Might held, the Thunder Staff can be offered, which replaces the wand. Defeating the boss is the win, falling to the horde the loss. It plays with the arrow keys or WASD, a controller's stick and D-pad, or a floating touch stick, and the level-up screen takes the arrows, the number keys, the D-pad or a tap.

- `data/stage.yaml` is the stage: the hero, the experience curve, how many gems the ground holds, and the spawn schedule in the [`spawn`](spawn.md) format, a horde curve whose rate and mix follow keyframes plus timed waves of elites and the boss. `data/enemies.yaml` holds the enemy kinds, `data/weapons.yaml` the weapons and passives with their ranks and the evolution, `data/upgrades.yaml` the level-up draft pool in the [`loot`](loot.md) format and `data/patterns.yaml` the bolts in the [`bullets`](bullets.md) format. Each format has a version, refuses unknown fields and encodes canonically, and `data.go` checks the files agree with each other.
- `world.go` is a run: it takes one step's controls and reports the events the game plays sounds for. Enemies come from a [`mempool`](mempool.md) pool, a [`spatial`](spatial.md) hash finds what each weapon hits and which enemies overlap, and enemies off the screen step less often through [`entities`](entities.md) LOD bands. When the ground holds the most gems it may, the gem farthest from the hero merges into each new one.
- `controls.go` and `controls.touch.yaml` turn the input map and the touch stick into those controls, `game.go` and `hud.go` hold the loop, the title, play and end screens, the native HUD, the level-up screen and the run summary.
- The sprites and sounds come from the [placeholder pack](placeholder.md); `CREDITS.md` lists them.
- The tests play the stage through `nsgotest`: a bot that keeps away from the horde, gathers gems and picks upgrades wins with a controller, playing the middle minutes on the world directly, and a hero left standing loses through the keyboard and through touch. A run is checked step by step for determinism with `random.CheckSteps`, and `bench_test.go` holds a late-game step with 1500 enemies to no allocations and to a time budget sized for a low-end Android phone.

Its `README.md` lists the controls and where to change the stage, the enemies, the weapons, the draft, the art and the sound.
