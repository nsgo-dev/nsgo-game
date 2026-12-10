---
title: Farm2D template
description: A farming game with a calendar, crops and villagers.
group: Starter Templates
order: 180
---

Thistle Acre (`farm2d`) is a top-down farming and life sim. The player tills a field, plants seeds, waters them and sleeps to end the day; a crop grows one stage for each watered day, and ripe crops are cut with the sickle and shipped for coins that are paid out overnight. A shop keeps opening hours, a villager walks a daily schedule and takes one gift a day, and a workbench makes two recipes.

Create a project from it with `game new -template farm2d mygame`, then run it with `go tool nsgo dev` and test it with `go tool nsgo test ./...`.

## What it demonstrates

- A day clock with `gametime.Clock`: an in-game hour lasts `secondsPerHour` real seconds, the day starts at `wakeHour`, and a player still up at `passOutHour` collapses and wakes in bed the next morning. The farm is darker through the evening.
- Crops with `farming.Crop`: each crop in `data/crops.yaml` advances one stage per watered day, stays ripe until harvested, and withers when a season it does not grow in starts.
- Tools on the tile in front: the hoe tills soil, the watering can waters it and refills at the pond, seeds plant, and the sickle harvests and clears withered crops. The bed, the shipping bin, the workbench and the shop counter are used the same way.
- The bag and recipes with `inventory`: `data/items.yaml` holds tools, seeds with a `price`, produce and dishes with a `sell` value, and the watering can's `capacity`; the workbench applies `data/recipes.yaml` with `inventory.Craft`.
- Villagers from `data/schedules.yaml`: each walks to the cell of the latest stop of its schedule, the shopkeeper's shop opens only within its hours, and a villager's loved and liked gifts raise friendship by different amounts.
- The night: the shipping bin pays out, the watered crops grow, the date moves on, and an earnings screen lists what sold.
- A save every morning through `save.Store`. A save this build cannot read, such as one from a newer version, is kept, and that session does not write over it.
- Keyboard, gamepad and touch from one input map: `controls.touch.yaml` adds a floating stick and A and B buttons through `input.TouchControls`, a tap on a tile next to the player uses the held item there, and the hotbar's slots select items.

## Scene and data files

| File | What it holds |
| --- | --- |
| `scenes/farm.scene.yaml` | The autoloaded main [scene](scene.md) the editor opens: the `terrain` tile layer (`tilesets/farm.tileset.yaml`) and the `actors` layer holding `start`, `bed`, `bin`, `workbench` and `counter` objects. |
| `tilesets/farm.tileset.yaml`, `tilesets/farm.png` | The YAML [tileset](tilemap.md) and its image (grass, path, tillable soil, floor, fence, wall, pond, tree and fixtures). |
| `data/calendar.yaml` | `secondsPerHour`, `wakeHour`, `passOutHour`, `daysPerSeason` and the `seasons`, each an `id` and a `name`. |
| `data/crops.yaml` | Each crop's `seed` and `produce` items, `stages` (the first the seed, the last ripe), `daysPerStage` and the `seasons` it grows in. |
| `data/items.yaml` | The inventory catalog. |
| `data/recipes.yaml` | Each recipe's `inputs` and `outputs` as `{item, count}` lists. |
| `data/schedules.yaml` | Each villager's `schedule` of `at` times (`"HH:MM"`) and `cell`s, an optional `shop` with `opens`, `closes` and `sells`, and optional `gifts` with `loved` and `liked` items. |

Every file has a `version` field, unknown fields are refused, and the tests check that the farm scene, tileset and data files load, agree with each other, pass `game check` and are written in canonical form. Schedule stops must be in order of time and on walkable tiles.

## Tests

The playthrough tests till, plant and water a turnip, sleep until it is ripe, harvest it, ship it and read the earnings, once with the keyboard, once with a gamepad and once with the on-screen controls and taps. Rule tests check that crops advance only on watered days and wither at the season's end, that the villager is where its schedule says at given hours, the shop's hours, the night's payout, gifts, passing out and the save written every morning.

## Not included yet

The farm and town square share one scene rather than separate farm and town scenes. Chests, tool durability and item quality, placing fences, sprinklers and buildings, and dialogue through `flow` and Yarn are not part of the template yet.
