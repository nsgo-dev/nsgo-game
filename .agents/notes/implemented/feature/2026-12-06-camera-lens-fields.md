# Agent Note: Camera lens fields resolve against viewport aspect

Status: implemented

## Problem

Scene and cutscene cameras only accepted a vertical field of view. Authored focal lengths and physical sensor sizes could not preserve framing when the output aspect changed.

## Decision

The camera format accepts focal length, sensor dimensions, and sensor fit. A shared scene3d helper resolves those values to vertical FOV in radians. Auto fit uses the sensor width on the larger frame dimension, matching Blender's framing rule. Existing FOV scenes keep their previous defaults. Scene and timeline camera construction use the same resolver, while cutscene camera clips resolve and interpolate their lens values.

## Alternatives considered

Keeping focal-length conversion in sceneformat was rejected because scenemodel and cutscene would risk diverging math. Storing a precomputed FOV was rejected because it would lose aspect-dependent framing.

## Consequences

Camera YAML and cutscene YAML gain lens fields with validation and generated schema coverage. Merge logic and cloning include the new fields. Callers that need a projection at a known viewport aspect should use the resolved camera constructors.
