# Agent Note: Scene physics collider shapes

Status: implemented

## Problem

Scene `collider2d` and `trigger2d` components could only describe boxes, circles and sprite polygons, while `physics.Shape` already had capsules and segments. The first version of this change (#2247) taught only `buildShape2D` the new shapes: a `body2d` with a capsule got a zero-sized rigid box, the body-to-object sync placed capsules and segments at the world origin because `shapeCenter2D` returned (0, 0) for them, the endpoints ignored `offsetX` and `offsetY`, and the enum also accepted `chain`, which the builder silently turned into a box.

## Decision

Capsule and segment endpoints are relative to the object's origin plus `offsetX` and `offsetY` and scale with the object. Every binding places a shape by its center, so for these shapes the offset a binding keeps is from the object's origin to the shape's centroid, and the sync helpers translate capsules and segments by their centroid as they already did polygons. Rigid bodies for any shape other than a box or circle come from `physics.NewRigidBody`, which computes mass properties from the shape. A zero-length segment and a segment on a `dynamic` body are refused, since a segment has no area and `NewRigidBody` would silently make the body static.

## Alternatives considered

- Keeping `chain` in the enum and building it from `x1`/`y1`/`x2`/`y2` would give a one-segment chain, which is a segment; a real chain needs a point list, which the component does not have yet, so `chain` was removed until it does.
- Storing the endpoints in world space at build time and not syncing them was rejected: objects with moving bodies and motion behaviors already rely on the sync helpers, and a shape that stays behind would silently desynchronize physics from the scene.

## Consequences

Capsule and segment colliders and triggers build, collide and follow their objects like boxes and circles. Polygon and chain shapes from #1379 landed with #4116; see [2026-12-21-scene-collider2d-polygon-chain-4116.md](2026-12-21-scene-collider2d-polygon-chain-4116.md).
