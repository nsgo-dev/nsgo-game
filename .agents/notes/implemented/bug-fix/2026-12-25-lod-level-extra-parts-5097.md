# Agent Note: a coarser LOD level keeps the parts beyond its base's count

Status: implemented

## Problem

LOD levels live on a drawable's parts, and `attachPartLODs` paired coarser part i with base part i, so a level with more parts than level 0 (an impostor of several quads, a level split under a vertex limit) lost the rest without a report, on load and on export (#5097).

## Decision

`PartLOD.Extra` on the drawable's first part holds the further parts of a level. Drawing them needs nothing new: a level with its own material was already an item of its own, hidden at every other level and switched together with the drawable ([level materials](../feature/2026-12-21-lod-level-materials-4076.md)), and an extra part is the same thing. `Part.lodItem` and `ownLODItems` walk both, so `Renderer`, `AppendDrawItems`, material tracks, pointers, deforms and `ExportGLB` treat them alike. The record of an extra part gets a copy of the chain with itself at its level, since code that reads `LODs[LODIndex]` of a record expects that level's geometry.

An extra part always has a `Material`, even when it equals the base part's, because it has no part to inherit one from.

## Alternatives considered

### Parts with an empty level 0

Adding real `Drawable.Parts` with an empty `Mesh` reuses the hidden-level rule, but every reader of `Parts` (picking, bounds, export, HLOD, lightmaps, the editor, games) would have to expect a part without geometry.

### A list of levels on the drawable

`Drawable.LODLevels` describes the data better, but it replaces a public field that games and tools read and write.

### Only report the dropped parts

The geometry would still be missing.

## Consequences

- `Part.LODMaterial` names only the level's paired part; code that maps an `AppendDrawItems` item back to its geometry matches `MeshID` to find an extra part.
- An extra part's morph targets have accessors of their own, `Drawable.LODExtraMorphTargets` and `SetLODExtraMorphTargets` ([level morph targets](../feature/2026-12-21-scenemodel-lod-morph-targets-4080.md)).
- A `model` occluder takes the coarsest level's extra parts as well as its paired part, each as an occluder of its own.
