# Agent Note: Metroidvania template with ability gates, save points and a map of explored rooms

Status: implemented

## Problem

`pkg/rooms`, `pkg/worldmap` and `pkg/save` had no game that used them together: `platformer2d` is three rooms in a row with no backtracking, no abilities that open paths, no map and nothing kept between sessions, and no template used `pkg/worldmap` at all (#3356).

## Decision

The `template/metroidvania2d` module is a twelve-room metroidvania in two areas, Mossy Hollow and Ember Deep, built on `platformer2d`'s movement with the room, map, ability and save layers on top.

- **One grid from two scenes**: each area is a scene of its own under `scenes/`, and the deep scene sits beside the hollow through its tilemap `offsetX`, so the level loader merges both into one collision grid and one object list. Rooms of different areas can then share an edge, and `rooms.Director` slides the camera across it like any other.
- **Two room files that must agree**: `data/rooms.yaml` holds the camera rooms (`pkg/rooms`) and `data/worldmap.yaml` the discovery rooms, areas, links and one `save` marker per save point (`pkg/worldmap`). `TestDataAgree` refuses a room missing from either, rooms whose bounds differ, and a save point without its marker.
- **Abilities as data**: `data/abilities.yaml` names each ability, the pickup that grants it and the moves it `enables` (`air_jumps`, `air_jump_speed`, `dash_speed`, `dash_time`, `dash_cooldown`). Gates are scene objects with a `requires` property, and cracked walls open to a dash, so a designer places them without Go. Wall jumps are off in `data/player.yaml`, as they would climb past the gates.
- **Air jumps and the dash live in the template's `mover.go`** around a `platformer.Controller`, because the `game` version `go.mod.tmpl` pins predates [platformer air jumps and dash](2026-12-06-platformer-air-jumps-and-dash-3356.md), and CI tests every template against its pin with `GOWORK=off`. An air jump resets the controller to clear its jump buffer, which also drops the wall-jump window; that is harmless only while wall jumps are off.
- **One save slot of four parts**: resting at a save point writes the player (room and save point), abilities, items (pickups taken and walls broken) and the map's `worldmap.State` as parts of one `save.Game`. A restore checks every ID against the world first and changes nothing on a mismatch, so a save naming a removed room starts a new game with a notice; the guide shows the `save` migration that keeps such saves, and `TestRoomMigrationKeepsASave` runs it. A restore lets the sensors see the player inside the save point's trigger without firing it, so continuing or dying does not save again before the player moves.
- **Maps**: the HUD draws `DrawMinimap` of the current area, and the pause screen draws `DrawWorldMap` with each area's `Explored` count, areas in the order the player first entered them. A map pickup calls `RevealArea`.

## Alternatives considered

### Air jumps and the dash in `pkg/platformer` in the same change

The issue asks for them as `platformer.Config` fields with snapshot coverage. The template cannot use a package change before it is on `main` and the pin moves, so landing both here would ship two implementations of the same moves, one unused. They belong in a `pkg/platformer` change of their own, after which the template bumps its pin, turns the abilities into controller fields applied with `SetConfig` and drops `mover.go`.

### One scene for the whole world

A single scene would avoid the `offsetX` merge, but one area per scene keeps each file small enough to edit and lets an area be replaced on its own.

## Consequences

The repository has a metroidvania to copy or initialize as `github.com/nsgo-dev/game/template/metroidvania2d`, and `pkg/worldmap` has its first consumer. Tiles and sprites are placeholders with no sound. Verification: `go tool nsgo test ./template/metroidvania2d/template` plays to the win with the keyboard, a controller and touch, dies back to the last save point, saves and relaunches, checks each gate, the explored counts, the data files' agreement and canonical form, the room migration, and deterministic steps that must include air jumps and dashes.
