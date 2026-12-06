# Agent Note: Path orientation modes for 3D timeline clips

Status: implemented

## Problem

3D timeline `move3d` and `dolly` clips followed a `Path3D` position but did not expose the path's full tangent or authored tilt. Actors only changed yaw, while camera dollies used a level tangent frame. This made climbing, banking and flying paths require hand-authored rotations and left `Path3DPoint.Tilt` unused by timeline clips.

## Decision

`Clip.Orient` accepts `yaw`, `level` and `tangent` for path-following `move3d` clips. The empty value keeps the existing yaw behavior. `level` aligns local -Z to the full 3D tangent with world up. `tangent` evaluates a `camera.Path3D` rotation-minimizing frame built from the transformed scene path, including interpolated point tilt, and keys the complete actor rotation.

Dolly clips accept `level` and `tangent`. Empty and `level` preserve the existing level tangent behavior. `tangent` uses the same rotation-minimizing frame. Orientation modes are mutually exclusive with actor yaw or rotation fields, and dolly orientation cannot be combined with `target` or `lookAt`.

The path adapter wraps `camera.Path3D` directly so position, tangent, distance and frame evaluation share one arc-length curve built from the transformed control points, matching scene-file vcam dollies. Validation, generated schema, English and Chinese cutscene docs, and timeline tests describe the contract.

## Alternatives considered

- Keep hand-authored rotations only. This leaves path pitch and tilt unavailable to text-authored cutscenes.
- Add a new path follower type. The existing timeline clips already own path sampling, so a separate runtime would duplicate validation and seeking behavior.

## Consequences

Path-following actors can pitch and bank with a path while existing files remain byte-compatible because the default is unchanged. Full-frame orientation replaces clip yaw and rotation fields, which validation reports as an error when mixed. The camera package remains the source of truth for rotation-minimizing frames and tilt interpolation.
