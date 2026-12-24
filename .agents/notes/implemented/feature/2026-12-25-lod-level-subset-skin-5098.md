# Agent Note: a coarser LOD level can use a subset of its drawable's joints

Status: implemented

## Problem

Bone LOD gives far levels a smaller skeleton. `matchLODSkins` accepted such a level but rewrote its joints to the base skin and forgot the subset, so `ExportGLB` gave every level the full skin and a loaded bone LOD chain lost its saving on the way out (#5098).

## Decision

`PartLOD.SkinJoints` lists the drawable's joints a level uses. `PartLOD.Skin` keeps indexing the drawable's `Skin.Joints`, as it always has, so no reader of level geometry changes. The subset is used in two places: the CPU skinning path ignores the other joints when it decides whether a level must be skinned again, and `ExportGLB` writes a skin with only those joints, their inverse bind matrices, and joint indices rewritten to them.

A weight on an unlisted joint is an error in `NewRenderer`, `Renderer.Add` and `ExportGLB`, since it would draw or export a wrong pose.

## Alternatives considered

### Joint indices into the subset

#5098 suggests that a level's indices point into `SkinJoints`. Existing levels index the drawable's joints, so every reader would need both cases, and a tool that fills levels by hand could mix them up unnoticed.

### A bone texture of its own for the level on the GPU path

All levels of a part share one bone texture, and shadows draw level 0 from it whatever level the camera draws, so the full pose is uploaded anyway. A second texture would add an upload, not save one.

## Consequences

- On the GPU skinning path a level's vertices read only the matrices of its own joints, but the part still uploads its whole pose.
- When the parts of a level list different joints, the exported skin has their union; if any part lists none, the level keeps the full skin.
- A level whose skin has all of the base's joints in another order is remapped as before and lists none.
