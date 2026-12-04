# Agent Note: Cutscene camera projection animation

Status: implemented

## Problem

3D camera animation tracks could only modify object transforms. Lens curves such as field of view, orthographic height, and clip planes silently became component lookups, so they had no effect and could not be restored across seeks.

## Decision

Animation tracks explicitly recognize `camera.fov`, `camera.orthoHeight`, `camera.near`, and `camera.far` on objects with a typed 3D camera. Values blend from effective defaults, are clamped to valid projection ranges, and synchronize both the scene document and the copied `scenemodel.Camera.Doc`. Camera fields are snapshotted with object state so each pose starts from rest values and `hold: false` restores them. Camera animation is evaluated before camera tracks, allowing a camera clip's `fov` override to retain precedence for its pose.

Objects with a component-map entry named `camera` retain the existing generic component behavior. Typed cameras reject unsupported properties, projection mismatches, non-finite values, and invalid key ranges during player construction.

## Alternatives considered

- Mutating only `sceneformat.ObjectDoc.Camera`: rejected because built scene cameras keep an independent `Doc` copy and `useCamera` or `SceneCamera` would otherwise retain stale projection fields.
- Adding new camera-track clip actions for every projection field: rejected because it cannot express multi-key resource curves and duplicates animation interpolation.

## Consequences

Camera lens curves now participate in deterministic `Seek`, clip blending, and reset behavior. Projection constraints are enforced during construction, while sampled overshoot is clamped to keep rendering valid. The cutscene and resource documentation and changelog describe the four properties.

Tests cover multi-key FOV evaluation, backward seek determinism, and orthographic/perspective validation.
