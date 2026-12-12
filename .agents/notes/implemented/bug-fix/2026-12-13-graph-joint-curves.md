# Agent Note: Sample authored joint curves inside animation graphs

Status: implemented

## Problem

The model graph extracted joint keys without interpolation metadata. A hold started moving before the next key and two identical endpoint rotations erased motion carried by the tangents.

## Decision

Private graph clips snapshot non-linear joint channels during import. Their joint tracks still register the node for masks and supply the other components. Both full-pose and single-joint evaluation use the Player interpolator with a local cursor so independent states can share source data.

## Alternatives considered

Baking fixed-rate keys on import would introduce timing error and allocate memory proportional to duration. Attaching hidden curves to editable public tracks would silently override edits.

## Consequences

Standalone ClipFromGLTF and library keyframe editing retain their existing interpolation contract. TestGraphJointCurvesMatchPlayer compares three joint components at holds, boundaries and intermediate samples while changing source buffers after binding.
