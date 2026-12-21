# Agent Note: Crops YAML format with per-stage frames

Status: implemented

## Problem

`farming.CropKind` was a plain Go struct with no tags, schema or loader (issue #4251), so crops could only be declared in Go and nothing tied a growth stage to the sprite frame that draws it. Designers tuning dozens of crops had to rebuild code, and asset tools such as `kiln cropset` had to emit generated Go plus JSON keyed by Go field names. This extends the crop half of [Farming calendar and crop rules](2026-11-29-farming-rules.md); [the calendar removal](../simplification/2026-12-20-farming-drop-calendar.md) left `pkg/farming` with crop rules only.

## Decision

`pkg/farming` gains a versioned crops document, `CropBook`, read by `ParseCrops` and `LoadCropsFS` and written by `EncodeCrops` after the `CropsSchemaComment` modeline, with the schema published at `https://nsgo.games/schemas/crops.v1.json` and registered as format `farming`. `CropKind` gets `yaml` and `json` tags with the same keys and the optional fields `frames`, `witheredFrame`, `seasons`, `regrows` and `yield`. `CropKind.Validate` returns `*loaderr.Error` values wrapping `ErrInvalidCrop`, refuses a `frames` list whose length is not `stages`, and is shared with `CropBook.Validate`, which prefixes each field path with `crops[i]`. `Crop.Frame(kind)` returns the frame of the current stage, and `CropKind.GrowsIn` treats an empty season list as every season. `WateredDay` ignores the new fields; `regrows`, `yield`, `witheredFrame` and `seasons` are data for the game's own harvest and withering rules.

`game check` (`pkg/tooling/assetcheck`) parses `*.crops.yaml` files and any other YAML file whose leading comment is the crops schema modeline, counting them as crops files and reporting each validation error at its line.

## Alternatives considered

- Recognize every file named `crops.yaml`, as `schedule.yaml` and `cues.yaml` are recognized. The farm2d template already ships its own `data/crops.yaml` with `name`, `seed` and `produce` fields, so `game check` would start failing on every farm2d project; the modeline that `EncodeCrops` writes marks a farming document without claiming a game's own file of that name.
- Add a harvest method that consumes `regrows` and `yield`. Regrowth time does not fit the `Stage`/`Days` state, whose `Days` must stay below `DaysPerStage`, and the issue only asks for the data, so the harvest rule stays with the game.

## Consequences

Crops can be declared, validated and schema-completed in YAML, and an asset tool's JSON decodes into `CropKind` directly; JSON keyed by the old Go field names still decodes because `encoding/json` matches keys case-insensitively. `CropKind.Validate` and `WateredDay` now refuse a kind whose frames do not match its stages, and their errors carry field paths; Go-declared kinds without frames behave as before. A crops file named `crops.yaml` without the modeline is not checked by `game check`.
