# Agent Note: Add spline IK track foundations

Status: implemented

## Problem

The repository had a deterministic spline IK solver but no cutscene format or Path3D adapter exposing the solver's arc-length contract. Authors could not describe a curve-driven scene-object chain in a timeline.

## Decision

The cutscene format adds `splineik` tracks with a direct-child `chain` and clips carrying `path`, `distance` and optional `toDistance`. The existing Path3D adapter implements `anim3d.SplineIKCurve` by exposing total length, distance sampling, tangents and closed-curve state. Format validation rejects malformed chains, missing paths, unsupported IK fields and non-finite distances.

## Alternatives considered

- Keeping spline IK as a game-registered custom track would avoid changing the built-in schema but would make authored cutscenes non-portable and prevent the shared Path3D validation.

## Consequences

Timeline parsing and tooling can now represent spline IK data, and the solver can consume the same world-space Path3D representation used by camera and actor tracks. Runtime pose evaluation remains a follow-up to wire the validated track into the timeline solve order.
