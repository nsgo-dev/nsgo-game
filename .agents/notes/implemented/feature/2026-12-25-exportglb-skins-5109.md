# Agent Note: ExportGLB can write skins no drawable uses

Status: implemented

## Problem

`ExportGLB` found skins through the drawables that use them, so an armature no mesh deforms was written as plain nodes, or pruned. glTF consumers recognise a skeleton by its skin, so such a rig could not be retargeted, bound to a mesh later, or read back with its bind pose (#5109).

## Decision

`ExportOptions.Skins` lists extra skins. They join the drawables' skins in the one list everything else is derived from: required joints, `KeepSkeleton`, the skeleton root and the inverse bind matrices. Skins are deduplicated by pointer and come after the drawables', so listing one a drawable uses leaves the output unchanged.

## Alternatives considered

### A skin list on the model, exported in full

Every existing export of a model with an unused skin would change, and a caller that builds an armature in code has no model to put it on.

## Consequences

- `Build` still makes a `Skin` only for a node that uses it, so a caller re-exporting a loaded file has to make the unused skins itself.
- Joints under a hidden node are written anyway, as a drawable's joints are.
