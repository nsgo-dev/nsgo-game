# Agent Note: game check warns of an unknown tileset physicsLayer

Status: implemented

## Problem

`occluder2d` and `navregion2d` pass `physicsLayer` to `tileshape` unchecked. A misspelled or renamed layer gives no tile shapes, so light and agents pass through walls and nothing says why (#5154).

## Decision

`assetcheck` warns when none of the tilesets a component reads declares the layer. Both components go through one check, `checkTilePhysicsLayers`, on the resolved scene. It picks the target tilemaps by the rules `sceneformat` builds with, and takes the names from the files as the loaders do: a YAML tileset's `physicsLayers`, the types of a Tiled tile's collision objects, and none for LDtk.

- It warns only when every tilemap read loads and none has the name. An empty name, a component that reads no tilemap and a scene that does not resolve are silent.
- Alternative tiles need no rule: their shapes replace those of a physics layer their tile already has, and add no name.
- A fault an inherited scene or a sub-level holds unchanged is reported in that file only. One that appears only in the composed scene is reported at the override, the instance, the `inherits` or the data layer's `file`.
- A sub-level's component that reads every tilemap is judged only in the scene that composes it, which adds its own tilemaps.

## Alternatives considered

- **Refuse the scene at load.** A game may swap the map at run time, so an unknown name is not an error there.
- **Check each scene file alone.** It misses a prefab that names a layer of the scene instancing it, and an object placed on an inherited tilemap.
- **Warn when no placed tile uses the layer.** A declared layer without tiles is a normal state while a map is being drawn.

## Consequences

The target rules are repeated in `assetcheck`, because `sceneformat` applies them to a built scene. `TestTilePhysicsLayerNamesMatchRuntime` compares the names with the built tilemap; a change to the target rules in `sceneformat` must be made in `tilePhysicsTargets` too.

Scenes spawned at run time, by a tileset's scene tiles or by `Instantiate`, are checked only as their own files.

## Verification

`TestTilePhysicsLayerNamesMatchRuntime` covers layered, single-grid and streamed YAML tilesets, Tiled JSON and XML, and LDtk; `TestTilePhysicsLayerTargets` covers target choice, overrides, inheritance, sub-levels and the silent cases.
