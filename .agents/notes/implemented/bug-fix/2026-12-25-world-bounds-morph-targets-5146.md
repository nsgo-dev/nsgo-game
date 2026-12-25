# Agent Note: WorldBounds measures morphed drawables

Status: implemented

## Problem

`Built.WorldBounds` applied morph weights only to skinned parts. A drawable without a skin, instanced or not, contributed its rest mesh, so the shape `Drawable.PosedMesh` returns could lie outside the box that callers frame cameras and size effects from (#5146).

## Decision

`Drawable.morphedPartBounds` blends a part at the drawable's weights under the same condition as `PosedMesh`, and `WorldBounds` uses it for every part that no skin moves: those of plain and instanced drawables, and, through `Drawable.posePart`, an unskinned part of a skinned drawable. A part with no active target still costs only its rest bounds.

An instanced drawable contributes only its morphed shape at every instance, which is what Renderer [draws](2026-12-25-instanced-morph-weights-5150.md).

## Alternatives considered

- **Use the node's `LocalBounds`, which `SetMorphWeights` refreshes.** A game may set those bounds itself, for picking or culling.

## Consequences

`WorldBounds` costs time in proportion to the vertices of morphed drawables, as it already did for skinned ones.

## Verification

`TestWorldBoundsHoldsMorphedVertices` compares the box with every vertex `PosedMesh` returns, at rest, at zero weight, at full weight and after a reset, for plain, instanced and skinned drawables and an unskinned part of a skinned one. `TestWorldBoundsHoldsOnlyMorphedInstances` moves every vertex of an instanced drawable and requires the box to leave the built shape.
