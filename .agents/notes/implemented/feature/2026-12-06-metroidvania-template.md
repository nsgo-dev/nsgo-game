# Agent Note: Metroidvania starter template

Status: implemented

## Problem

Issue #3356 needs a discoverable, buildable starting point for multi-room metroidvania work while the full ability and map systems are developed separately.

## Decision

Add `template/metroidvania2d` as a separately registered project template, keeping the proven platformer2d project structure and data-driven room format as the baseline.

## Alternatives considered

A cross-cutting change to platformer physics and worldmap APIs was deferred because it would expand this registration slice beyond a buildable starter and require a separate compatibility review.

## Consequences

Generated projects gain a stable metroidvania-named starter, bilingual guidance, and the same deterministic template CI coverage as platformer2d. Future ability gates and map systems can evolve without changing existing templates.

## Verification

Template registry, embedded project copy, bilingual docs, and changelog are updated together; template CI checks remain the source of truth for byte-for-byte synchronization.
