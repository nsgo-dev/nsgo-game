# Agent Note: local shadow caster slots in large scenes

Status: implemented

## Problem

The renderer sizes its spot and point shadow atlases for twice the drawables of the scene, but `render3d` allows a local atlas at most `MaxLocalShadowCasters` (4,096) slots. A scene of more than 2,048 drawables with one shadowed point or spot light therefore failed in `NewRenderer` (#5347).

## Decision

- The slots of both local atlases are clamped to `MaxLocalShadowCasters`. The directional map keeps its own size, since its limit is another one.
- A slot is taken for each caster drawn into a tile or cube face, so a scene of any size fits as long as no light has more than 4,096 casters in one view. `crowdedOut` counts them only when the scene has more casters than slots, and then leaves out those the light sees smallest: their extent divided by their distance along the light's axis. Terrain chunks and fur, which are drawn after the casters, have their slots set aside first. Casters that are never culled count as the largest.
- The casters that stay are drawn in the order they always were, so a scene within the limit records the same commands as before.

## Alternatives considered

### Raising `MaxLocalShadowCasters`

Each slot is 256 bytes of uniform buffer per tile and face, so the limit keeps the buffer of a point atlas with several lights small. A higher one moves the failure to a larger scene and costs memory in every scene that reaches it.

### Letting the atlas refuse the casters that do not fit

`DrawCaster` returns false once the slots are taken. The casters lost would then be the last in the document, which may be the building that should shade everything else.

## Consequences

A scene with more than 4,096 casters in one view of a light loses shadows a few texels wide. Sorting them costs time in each such tile and face, which a scene within the limit does not pay.
