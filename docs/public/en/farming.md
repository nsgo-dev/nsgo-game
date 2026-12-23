---
title: Farming rules
description: Crops that grow when watered.
group: UI & Gameplay
order: 89
---

`pkg/farming` contains deterministic crop rules for farming and life-sim projects. `CropKind` and `Crop` model staged growth. A crop advances only when `WateredDay` is called, so an unwatered day cannot silently mature it, and nothing reads `time.Now`, which keeps saves, replays and headless tests reproducible.

The day clock, seasons and calendar file come from [`gametime`](gametime.md): call `WateredDay` from a `gametime.Clock` day rollover, such as `Clock.Every(1, ...)`.

Designers declare crop kinds in a versioned crops file instead of Go: `farming.ParseCrops` or `farming.LoadCropsFS` reads it (see [the format](formats.md#crops)), `CropBook.Kind` looks a kind up by ID, and `game check` validates `*.crops.yaml` files and any YAML file whose leading comment names the crops schema. Each kind can name one sprite frame per stage in `frames`, and `Crop.Frame(kind)` returns the frame for the crop's current stage, so drawing growth needs no mapping code of its own. `witheredFrame`, `seasons` (read by `CropKind.GrowsIn`), `regrows` and `yield` are data for the game's own withering and harvest rules; `WateredDay` reads none of them. `CropKind` carries `yaml` and `json` tags with the same keys, so an asset tool's JSON decodes into it directly.
