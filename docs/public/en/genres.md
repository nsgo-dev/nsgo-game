---
title: Genres
description: Map a kind of game to its closest template, packages and examples.
group: Getting Started
order: 14
---

Start with the template closest to the game you want, then combine the packages named below. The templates are complete, tested projects. The examples show the same systems in a running game. A genre with no template is a contribution opportunity rather than a promise of a built-in kit.

## Platformer and metroidvania

Start with [platformer2d](template-platformer2d.md) or [Cave Run](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/caverun). Use [`platformer`](platformer.md) for coyote time and wall jumps, [`rooms`](rooms.md) for room transitions, [`worldmap`](worldmap.md) for discovery, [`save`](save.md) for checkpoints and [`undo`](undo.md) for reversible map interactions. For a metroidvania, start with [metroidvania2d](template-metroidvania2d.md): ability gates, a double jump and a dash, save points and a world map over two areas; combat is still the game's own.

## Top-down RPG

Start with [rpg2d](template-rpg2d.md). Combine [`scene`](scene.md), [`dialogue`](dialogue.md), [`inventory`](inventory.md), [`quest`](quest.md), [`fighting`](fighting.md), [`save`](save.md) and [`l10n`](l10n.md). The template is a starting slice, so party systems, shops and a larger content set remain game code.

## Roguelike

Start with [roguelike2d](template-roguelike2d.md). [`procgen`](procgen.md) makes seeded rooms and caves, [`loot`](loot.md) rolls drops, [`stats`](stats.md) applies modifiers, [`ability`](ability.md) handles cooldowns and [`replay`](replay.md) makes a run reproducible. Add your own encounters, meta-progression and run rules.

## Shooter and bullet hell

Start with [shmup2d](template-shmup2d.md) or [Starburst](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/starburst). [`bullets`](bullets.md), [`particles`](particles.md), [`pixelfx`](pixelfx.md), [`ai`](ai.md) and [`replay`](replay.md) cover projectile patterns, effects, enemies and deterministic tests. Multiplayer, authoring tools and a large stage library are outside the kit.

## Survivors-like

Start with [survivors2d](template-survivors2d.md), with [Starburst](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/starburst) as a small arena reference. [`spawn`](spawn.md) paces the horde, [`loot`](loot.md) drafts the level-up upgrades, [`spatial`](spatial.md), [`mempool`](mempool.md) and [`entities`](entities.md) keep 1500 enemies within a phone's frame, and [`bullets`](bullets.md) fires the weapons. Add [`stats`](stats.md), [`ability`](ability.md) and [`save`](save.md) for character builds and meta-progression, which remain project-specific.

## Tower defense

Start with [towerdefense2d](template-towerdefense2d.md). Use [`pathfind`](pathfind.md), [`rts`](rts.md), [`bullets`](bullets.md), [`stats`](stats.md) and [`procgen`](procgen.md) for routes, waves, attacks and maps. The template does not provide editor tooling for arbitrary tower catalogs or multiplayer.

## RTS

Start with [rts2d](template-rts2d.md). [`rts`](rts.md) supplies flow fields, crowds, formations and control groups, while [`fog`](fog.md), [`pathfind`](pathfind.md), [`worldmap`](worldmap.md) and [`save`](save.md) cover visibility, navigation, maps and persistence. Networking and economy simulation remain game code.

## Puzzle and match-3

Start with [puzzle2d](template-puzzle2d.md), [match3](template-match3.md) or [Slide Gem](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/slidegem). Combine [`undo`](undo.md), [`tween`](tween.md), [`input`](input.md), [`gameui`](gameui.md), [`save`](save.md) and [`datatable`](datatable.md). For match-3, [`match3`](match3.md) holds the board rules, specials, blockers, goals and a solver bot, with levels in its [level format](match3-levels.md), and [`progression`](progression.md) the packs, stars and unlocks. For a merge game, start with [merge2d](template-merge2d.md): [`mergegame`](mergegame.md) holds its chains, generators, orders and board, and [`idle`](idle.md) the energy and charges that refill while the game is closed. For a physics puzzle, start with [physics2d](template-physics2d.md): [`physics`](physics2d-rigid.md) holds its rigid bodies, joints that break and contact events, and [`playtest`](playtest.md)'s puzzle solver checks every level can be won.

## Cards and deckbuilders

Start with [cards2d](template-cards2d.md). [`cards`](cards.md) lays out and drags cards, [`random`](determinism.md#2-use-seeded-randomstream-per-purpose) supplies deterministic deals, [`stats`](stats.md) and [`ability`](ability.md) model effects, and [`save`](save.md) persists a run. Build the rules, deck economy and opponent logic in the game.

## Idle

Start with [idle](template-idle.md). Combine [`stats`](stats.md), [`save`](save.md), [`l10n`](l10n.md) and [`gameui`](gameui.md). The template demonstrates offline progress and prestige. Balancing, cloud sync and monetization are not built-in.

## Merge, farming and life sim

Start a farming or life sim with [farm2d](template-farm2d.md): a day clock with seasons through [`gametime`](gametime.md), crops through [`farming`](farming.md), tools, seeds and recipes through [`inventory`](inventory.md), villager schedules and a save every morning. A merge game has no dedicated template yet. Combine [`datatable`](datatable.md), [`dialogue`](dialogue.md), [`inventory`](inventory.md), [`quest`](quest.md), [`worldmap`](worldmap.md), [`save`](save.md) and [`gameui`](gameui.md), starting from [rpg2d](template-rpg2d.md) when a top-down view fits.

## Survival and crafting

There is no dedicated template yet. Start from [rpg2d](template-rpg2d.md), then combine [`inventory`](inventory.md), [`stats`](stats.md), [`procgen`](procgen.md), [`loot`](loot.md), [`worldmap`](worldmap.md) and [`save`](save.md). Craft recipes, gathering and persistence policy are project-specific.

## City builder

There is no dedicated template yet. [`rts`](rts.md), [`worldmap`](worldmap.md), [`pathfind`](pathfind.md), [`datatable`](datatable.md), [`fog`](fog.md) and [`undo`](undo.md) provide useful pieces. Construction rules, zoning and simulation scheduling need a project architecture.

## Racing

Start with [racing3d](template-racing3d.md). [`vehicle3d`](vehicle3d.md) provides raycast cars and ghost laps, [`physics3d`](physics3d.md) supplies collisions and [`scene3d`](scene3d.md) supplies cameras and world objects. Track authoring, opponents and online racing remain game code.

## Fighting

Start with [fighting2d](template-fighting2d.md). [`fighting`](fighting.md) recognizes motions and combos, [`framedata`](framedata.md) resolves hitboxes and frame data, and [`replay`](replay.md) supports deterministic input. The template is local; [versus2d](template-versus2d.md) plays online one-on-one with rollback netcode over [`netplay`](netplay.md). Neither includes a roster editor.

## Rhythm

Start with [rhythm](template-rhythm.md). [`rhythm`](rhythm.md) keeps charts on an audio clock, [`input`](input.md) reads lanes, [`save`](save.md) stores clears and [`l10n`](l10n.md) localizes the interface. Chart authoring, licensing and online leaderboards remain project work.

## Visual novel

Start with [visualnovel](template-visualnovel.md) or [Observatory](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/observatory). Combine [`vn`](vn.md), [`dialogue`](dialogue.md), [`l10n`](l10n.md), [`save`](save.md) and [`gameui`](gameui.md). Portrait and voice pipelines depend on the project's assets and content tools.

## Local party games

Start with [coop2d](template-coop2d.md) or [fighting2d](template-fighting2d.md). [`input`](input.md) and [`gameui`](gameui.md) handle shared controls and menus, [`rts`](rts.md) handles selection and groups, and [`save`](save.md) stores local progress. [versus2d](template-versus2d.md) shows online rooms, invite links and a relay over [`netplay`](netplay.md); matchmaking is not included.

## Hyper-casual

Start with [starter](templates.md) or [Slide Gem](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/slidegem) for a small touch-first loop. [`input`](input.md), [`gameui`](gameui.md), [`tween`](tween.md), [`save`](save.md) and [`screen`](screen.md) cover gestures, feedback, menus, persistence and phone layout. For a one-touch endless game, start with [tap2d](template-tap2d.md). For a score chase with online boards, start with [league2d](template-league2d.md), which adds guest [accounts](accounts.md) and a [self-hosted leaderboard](leaderboard-selfhost.md).

## A game inside an app

Start with [shell2d](template-shell2d.md) when the game is one page of a bigger app, such as a brand, learning or utility app. NSGo's `base.Nav` and `ui` controls make the app's pages, and the game runs on one route with [`gameloop.Loop`](loop.md), pausing under pushed pages. [`save`](save.md) keeps one settings store that the app's Settings page writes and the game's [`sound`](sound.md) mixer, [`input`](input.md) actions and [`a11y`](a11y.md) assists read.

## Next steps

Read [Templates](templates.md) for the complete list, then [Getting Started](getting-started.md) and [Getting Started](getting-started.md) for project setup and collaboration. Each package link above leads to its API and format guide.
