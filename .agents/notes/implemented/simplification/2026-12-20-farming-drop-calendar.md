# Agent Note: Drop the farming calendar in favor of gametime

Status: implemented

## Problem

`pkg/farming` shipped its own `Calendar` and `Season` next to the crop rules, while `pkg/gametime` already owns the day clock, seasons and the versioned calendar format that farm2d uses. The farming calendar had no version or file format and accumulated hours in a `float32`, so stepping it once per 60 Hz frame drifted by about 6% per game day (issue #4195). Two contracts for one engine concept left authors and agents with no signal to pick `gametime`, and the farming guide advertised the calendar as versioned.

## Decision

`pkg/farming` holds crop rules only: `CropKind`, `Crop` and `Crop.WateredDay`. `Calendar`, `Season`, `Calendar.Validate` and `Calendar.Advance` are removed. Games advance days and seasons with `gametime.Clock` and call `WateredDay` from a day rollover such as `Clock.Every(1, ...)`; the package doc, the example and the farming guides point there. This narrows the farming rules introduced in [Farming calendar and crop rules](../feature/2026-11-29-farming-rules.md), whose crop half still holds.

## Alternatives considered

- Fix the drift by switching `Calendar.Hour` to integer minutes plus a `time.Duration` remainder. This keeps the API, but it would still be a second, unversioned calendar beside `gametime`, without snapshots, schema or editor tooling.
- Deprecate `Calendar` and keep it for a release. That is the path for a stable package; `farming` is experimental and nothing outside its own tests used the calendar, so a deprecation period only keeps the drifting clock reachable.

## Consequences

There is one calendar contract in the engine, and farming games get gametime's exact fixed-step accounting, snapshots and YAML format. Code that used `farming.Calendar` must move to `gametime.Clock`; the changelog records the removal as breaking. farm2d's game-owned `calendar.yaml` is unchanged because it already loads through `gametime`.
