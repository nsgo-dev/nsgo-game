# Agent Note: Farming calendar and crop rules

Status: implemented

## Problem

The farming template proposal needs a clock that rolls through seasons and crop growth that advances only after a watered day. No shared package expressed those rules independently of a UI or real wall clock.

## Decision

`pkg/farming` provides a validated calendar advanced by explicit durations and crop kinds advanced by explicit watering events. Season rollover and crop stage transitions are deterministic and return errors for malformed state.

## Alternatives considered

Using `time.Now` inside crop or calendar logic would make saves and tests depend on device clock timing. Embedding the rules in a template would prevent other farming games from sharing the same season and crop semantics.

## Consequences

Future farm templates can layer YAML loading, maps, tools, schedules, and persistence over a small deterministic rules core. Save formats and NPC schedules remain follow-up work. The calendar half is superseded by `gametime.Clock`; see [Drop the farming calendar in favor of gametime](../simplification/2026-12-20-farming-drop-calendar.md).
