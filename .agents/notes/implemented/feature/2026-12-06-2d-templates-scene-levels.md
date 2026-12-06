# Agent Note: Remaining 2D template levels are scene files

Status: implemented

## Problem

Issue #1760 asks that every 2D game template opens in the editor on a real scene file with paintable tiles and selectable objects, and that the game plays what the scene holds rather than bespoke text grids or private data files. `platformer2d` ([platformer2d's level is its scene file](2026-12-03-platformer2d-scene-level.md)) and `rpg2d` ([rpg2d's maps are its scene files](2026-12-04-rpg2d-scene-maps.md)) established the pattern, and `metroidvania2d` already shipped with scene files. The remaining 2D level/map templates — `towerdefense2d`, `rts2d`, `shmup2d`, `roguelike2d` and `farm2d` — still kept their levels in private YAML formats (`data/level.yaml` map rows, `data/map.yaml` character grids, `data/stage.yaml` wave/boss placements, procedural-only `data/dungeon.yaml`, and `data/farm.yaml` character rows) with no autoloaded main scene.

## Decision

Port all five remaining 2D level/map templates to the same scene-file pattern `platformer2d` and `rpg2d` use, keeping balance data in `data/*.yaml` and every existing playthrough and rules test passing unchanged:

- **`towerdefense2d`**: `scenes/level1.scene.yaml` (autoloaded as `mainScene: level1` in `game.yaml`) holds the `terrain` tile layer (`tilesets/ground.tileset.yaml` over `tilesets/ground.png`, with `buildable: true`, `road: true` and `solid: true` tile flags) and an `actors` layer with `kind: spawn` and `kind: gate` objects on road tiles. `data/level.yaml` is bumped to version 2 and keeps only starting money, lives, enemies and waves. `applyLevelScene` loads the tilemap directly into `Level.terrain` and derives the A* route from the scene.
- **`rts2d`**: `scenes/skirmish.scene.yaml` (autoloaded as `mainScene: skirmish`) holds the `terrain` tile layer (`tilesets/terrain.tileset.yaml` over `tilesets/terrain.png`, `ground` and solid `rock`) and an `actors` layer with `kind: hq` (`side: player`/`opponent`), `kind: pad` (`side: player`/`opponent`) and `kind: crystal` objects. `data/map.yaml` is removed; `battleMapFromScene` builds `battleMap` and `terrain` from the scene, and `drawTerrain` draws `m.terrain`.
- **`shmup2d`**: `scenes/stage1.scene.yaml` (autoloaded as `mainScene: stage1`) holds the `actors` layer with `kind: player`, `kind: wave` (`at`, `enemy`, `count`, optional `every`, `stepX`, `drop`) and `kind: boss` (`at`) objects placed at their playfield coordinates. `data/stage.yaml` is bumped to version 2 and keeps scroll speed, seed, ship tuning, enemy definitions and boss stats/phases; `applyStageScene` merges the scene placements and arrival timeline into `stageFile`.
- **`roguelike2d`**: `tilesets/dungeon.tileset.yaml` over `tilesets/dungeon.png` provides lit and dimmed floor and wall tiles that `drawRun` renders on every floor and that populate the editor's tile palette. `data/dungeon.yaml` is bumped to version 2 and allows any floor entry to specify `scene: <path>.scene.yaml` instead of `generator`/`width`/`height`. Floor 5 (`The Sunken Vault`) uses `scenes/vault.scene.yaml` (autoloaded as `mainScene: vault`) with connected rooms, `start`, `exit` and `guardian` (`monster: vault-warden`) objects, while floors 1 to 4 stay procedural (`bsp`/`cave`) so seeded dungeon runs remain roguelike and floor-1 gallery/permadeath tests are untouched.
- **`farm2d`**: `scenes/farm.scene.yaml` (autoloaded as `mainScene: farm`) holds the `terrain` tile layer (`tilesets/farm.tileset.yaml` over `tilesets/farm.png`, marking tillable soil, water and solid tiles) and an `actors` layer with `kind: start`, `bed`, `bin`, `workbench` and `counter` objects. `data/farm.yaml` is removed; `farmFromScene` builds `FarmMap` and `terrain`, and `draw.go` draws `g.c.farm.terrain`.
- Every new tileset PNG is generated deterministically from the exact pixels each template previously painted in code, credited in `CREDITS.md` (CC0-1.0), and indexed alongside every scene in `game.index.yaml` via `game index`.
- Every template's `scene_file_test.go` checks canonical encoding of scenes and tilesets, strict refusal of broken scenes (inheritance, children, scene instances, missing/duplicate/offset tilemaps, out-of-range tiles, unknown kinds, bad placements), and `assetcheck.Check` (`game check`). `internal/gamecli` verifies every scene-backed 2D template opens in `pkg/editor` (`editor.OpenProject`) with its main scene loaded.

## Alternatives considered

- **Make floor 1 of `roguelike2d` static instead of floor 5**: opening the editor on floor 1 would match linear games, but making the first floor static on a roguelike removes procedural variation from the start of every run and changes `TestGalleryCover` and `TestDivingIsFatalAndPermanent` (`winSeed`/`loseSeed`). Putting the hand-authored boss vault on floor 5 (`scenes/vault.scene.yaml`) while supporting `scene:` on any floor and sharing `tilesets/dungeon.tileset.yaml` across all floors preserves procedural runs and teaches both approaches.
- **Keep private map files and generate scenes as sidecars**: rejected for the same reason recorded in `platformer2d` and `rpg2d` — the editor would edit a copy the game ignores.
- **Port game rules onto `ComponentRegistry` behaviors for play-in-editor**: deferred so each template's deterministic simulation and playthrough tests stay intact and reviewable; scene loading is the single source of truth first.

## Consequences

- Opening any of the eight level/map 2D templates (`platformer2d`, `rpg2d`, `metroidvania2d`, `towerdefense2d`, `rts2d`, `shmup2d`, `roguelike2d`, `farm2d`) in the editor opens its autoloaded main scene with paintable tiles (where applicable) and selectable objects, and what the editor saves is what the game plays.
- Embedded copies under `internal/gamecli/_templates/projects/` remain byte-identical with `template/*/template/`.
- Every template passes `assetcheck.Check` (`game check`), `TestExamplesUseCreditedAssets`, `TestExamplesIndexed` and `TestTemplatesMatchTemplateModules`.
