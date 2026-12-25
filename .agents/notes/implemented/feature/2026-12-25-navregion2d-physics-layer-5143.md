# Agent Note: navregion2d reads a tileset physics layer

Status: implemented

## Problem

`subtractTileCollision` cut only the tiles' default collision out of the navigation mesh. Tiles of a version 2 tileset can hold their shapes on a named physics layer alone, and then nothing was cut, silently (#5143).

## Decision

`navregion2d` takes a `physicsLayer`, named as in `occluder2d`. Whole and rectangular tiles come from the `tileshape.View` of that layer; polygon shapes are read from `Tilemap.TileCellPhysics`. Empty keeps the default collision. Cell flag overrides apply only to the default collision, as in `tileshape`.

The component stays at version 1, like the `area`, `flags` and `tileSize` fields before it: an older engine refuses the unknown field either way.

## Alternatives considered

- **Read every physics layer when the tiles have no default shapes.** A water or trigger layer would block walking, and a map would change meaning when one tile gained a default shape.

## Consequences

On isometric, staggered and hexagonal maps only tiles that fill their cell are cut, with a physics layer as without one; partial shapes there are still ignored.

## Verification

`TestNavRegion2DPhysicsLayer` bakes the same map from default collision and from a `collision` physics layer, on orthogonal and isometric maps, and requires equal meshes; an empty or other layer must not carve them.
