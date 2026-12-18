---
title: The metroidvania2d template
description: Connected areas opened by new abilities, with a world map.
group: Starter Templates
order: 183
---

`metroidvania2d` is a small metroidvania: a cloaked wanderer explores twelve rooms in two areas, Mossy Hollow and Ember Deep, to light the heart lantern. A sealed gate and a high ledge need the Updraft Feather's double jump, and a spiked tunnel and a cracked wall need the Ember Dash, so the route doubles back through rooms already seen. Save points keep the room, the abilities, the items taken and the map in one save, and running out of health returns the run to the last save. It is built on [`platformer`](platformer.md), [`physics`](physics.md), [`tilemap`](tilemap.md), [`rooms`](rooms.md), [`worldmap`](worldmap.md), [`save`](save.md), [`input`](input.md) and [`screen`](screen.md).

Each area is a scene file, `scenes/hollow.scene.yaml` and `scenes/deep.scene.yaml`, both autoloaded by `game.yaml`, so a project made from the template opens in the [editor](editor.md) on the hollow and the game plays what the scenes hold.

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template metroidvania2d mygame
cd mygame
go tool nsgo dev
```

`nsgo init -template github.com/nsgo-dev/nsgo-game/template/metroidvania2d` writes the same project, as [Templates](templates.md) describes.

## What it shows

- A [`platformer.Controller`](platformer.md) for running and jumping, tuned by `data/player.yaml`, with air jumps and a dash added in `mover.go` and switched on by the abilities in `data/abilities.yaml`. Wall slides and wall jumps are off, since they would climb past the gates.
- Two areas in two scenes, the deep's tilemap offset with `offsetX` to sit beside the hollow, merged into one `physics.Grid`, one `tilemap.Tilemap` and `physics.Trigger` sensors.
- Twelve rooms with camera bounds in `data/rooms.yaml`, which a [`rooms.Director`](rooms.md) slides the camera between, and the same rooms in `data/worldmap.yaml` for a [`worldmap.Map`](worldmap.md): a HUD minimap drawn with `DrawMinimap`, a pause world map drawn with `DrawWorldMap` for each area with its `Explored` count, and map pickups that call `RevealArea`.
- Gates with the ability they `requires`, cracked walls a dash breaks, and save points that restore health and save.
- A [`save.Game`](save.md) in one slot, with a part each for the player's room and save point, the abilities, the items and the map state.
- One input map in `game.yaml` for the keyboard and controllers, paired with `input.TouchControls` from `controls.touch.yaml`.
- Tests that play the whole route with the keyboard, a controller and touch, die on spikes and come back at the save point, save, relaunch and load, check that each ability opens what it should and that the same input plays the same run with `random.CheckSteps`, and check that `data/rooms.yaml` and `data/worldmap.yaml` describe the same rooms.

## Controls

| | Keyboard | Controller | Touch |
| --- | --- | --- | --- |
| Run | Left and right arrows, A and D | Left stick, d-pad | The d-pad at the bottom left |
| Jump (again in the air with the feather) | Space, up arrow, W | South button | The JUMP button |
| Dash (with the ember) | X | West button, right shoulder | The DASH button |
| Map and pause | Escape, P or M | Start | The Map button in the HUD |
| Play again after the run ends | R, Enter | Start | The Play again button |

## How it is organised

| File | What it holds |
| --- | --- |
| `game.yaml` | The project file: the window, the virtual screen, the input map, the two autoloaded scenes and the export presets. |
| `scenes/hollow.scene.yaml`, `scenes/deep.scene.yaml` | The areas: their tiles and objects. |
| `data/rooms.yaml` | The rooms in world points and the camera transition between them, in the format of [`rooms`](rooms.md#room-maps). |
| `data/worldmap.yaml` | The same rooms with their areas, links and markers, in the format of [`worldmap`](worldmap.md). |
| `data/abilities.yaml` | Each ability, the object that grants it and the moves it enables. |
| `data/player.yaml` | The controller's tuning, in the format of [`platformer`](platformer.md). |
| `data.go`, `abilities.go`, `level.go` | Embedding, parsing and checking the scenes and data files against each other. |
| `mover.go` | The controller with the abilities' air jumps and dash. |
| `world.go` | One run, stepped once per fixed step without knowing about devices, drawing or saving. |
| `save.go` | The save slot and its parts. |
| `game.go` | The root component, the loop, input, saving and loading, the HUD, the pause screen and the end-of-run panel. |
| `draw.go`, `art.go` | Drawing a run, the minimap and the world map, and the player frames drawn by code. |
| `*_test.go` | The playthroughs, the abilities, saving, determinism, the scenes and the data files. |

Each object on a scene's `actors` layer has a `kind`: `player`, `save`, `spark`, `ability` (named by an ability's `pickup`), `map` (with the `area` it reveals), `gate` (with the ability it `requires` and its `height` in tiles), `crack` or `goal`. Every save point has a marker of kind `save` at its tile's center in `data/worldmap.yaml`; `TestDataAgree` reports a missing one.

## Abilities

```yaml
version: 1
abilities:
  - id: double_jump
    name: Updraft Feather
    pickup: feather
    enables:
      air_jumps: 1
      air_jump_speed: 270
  - id: dash
    name: Ember Dash
    pickup: ember
    enables:
      dash_speed: 340
      dash_time: 180ms
      dash_cooldown: 450ms
```

A gate opens once the player holds the ability it `requires`. An ability's name and notice come from `ability.<id>` and `found.<id>` in `strings/`.

## Saves and removed rooms

A save stores room IDs in the player part and the map part. When an edit removes or renames a room, a save naming it is refused by the map's state check, and the game starts a new run with a notice. To keep those saves, raise the parts' versions in `save.go` and register migrations that move the old ID to a room that still exists:

```go
// The cellar was folded into the hall in version 2 of the map and player parts.
func renameRoom(from, to string) save.Migration {
	return func(data json.RawMessage) (json.RawMessage, error) {
		var v map[string]any
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		if v["room"] == from {
			v["room"] = to
		}
		if v["current"] == from {
			v["current"] = to
		}
		visited := renamed(v["visited"], from, to)
		if visited != nil {
			v["visited"] = visited
		}
		if revealed := renamed(v["revealed"], from, to); revealed != nil {
			// A room both visited and revealed is visited.
			revealed = slices.DeleteFunc(revealed, func(id string) bool { return slices.Contains(visited, id) })
			if len(revealed) > 0 {
				v["revealed"] = revealed
			} else {
				delete(v, "revealed")
			}
		}
		return json.Marshal(v)
	}
}

// renamed returns the room IDs in list with from changed to to, sorted and without repeats, as the map's state keeps them, or nil when list is not a list.
func renamed(list any, from, to string) []string {
	items, ok := list.([]any)
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, id := range items {
		s, _ := id.(string)
		if s == from {
			s = to
		}
		ids = append(ids, s)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

g.Register(partPlayer, 2, save.ValuePart(&slot.Player), save.WithPartMigration(1, renameRoom("a_cellar", "a_hall")))
g.Register(partMap, 2, save.ValuePart(&slot.Map), save.WithPartMigration(1, renameRoom("a_cellar", "a_hall")))
```

`TestRestoreRefusesARemovedRoom` checks the refusal, and `TestRoomMigrationKeepsASave` checks this migration on a save that names the removed room as the player's, as visited or as revealed by a map.
