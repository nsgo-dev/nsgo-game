# Agent Note: Sceneformat 3D physics schema contract

Status: implemented

## Problem

The 3D render-path physics work depends on `body3d` and `collider3d` fields that are easy to drop from the component registry because many are optional at runtime. A registry change can therefore make authored scenes fail only after they reach physics construction.

## Decision

The sceneformat contract test enumerates every runtime-consumed body and collider field, including both material aliases, local offsets and rotations, terrain resources, and convex hull limits. It also asserts unknown collider fields remain rejected. The test stays at the schema boundary so `sceneformat.BuildPhysics` and future `scenemodel.BuildPhysics` share the same validated input contract.

## Alternatives considered

None.

## Consequences

Future additions to 3D physics component fields must update this contract test. The test does not duplicate simulation behavior; existing BuildPhysics tests continue to cover shape construction and stepping.
